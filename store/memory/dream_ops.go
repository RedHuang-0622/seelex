package memory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// RollbackReceipt 是整批回滚 Dream 改动的回执。
type RollbackReceipt struct {
	Scope         string
	DreamID       string
	RolledBackIDs []string
	AppendedRows  int
	Entries       int
	Bytes         int
	Ledger        string
	Markdown      string
}

// CompactReceipt 是账本压实的回执。
type CompactReceipt struct {
	Scope       string
	BeforeRows  int
	AfterRows   int
	ArchivePath string
	Ledger      string
	Markdown    string
	Bytes       int
}

// RollbackDream 按 dreamID 整批回滚该次 Dream 写入的全部记忆改动。
//
// 只追加反向行（恢复上一有效态或追加 ActionRemove），绝不物理删除账本任何一行；
// 回滚后重折叠并原子刷新 MEMORY.md。
func RollbackDream(baseDir, scope, dreamID string) (RollbackReceipt, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return RollbackReceipt{}, err
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		return RollbackReceipt{}, fmt.Errorf("memory: %s 记忆缺少落点目录", normalized)
	}
	targetDreamID := strings.TrimSpace(dreamID)
	if targetDreamID == "" {
		return RollbackReceipt{}, errors.New("memory: dreamID 不能为空")
	}

	ledger := LedgerPath(base, normalized)
	markdown := MarkdownPath(base, normalized)
	mutex := lockFor(ledger)
	mutex.Lock()
	defer mutex.Unlock()

	rows, err := readRowsForAppend(ledger)
	if err != nil {
		return RollbackReceipt{}, err
	}
	firstIdx := make(map[string]int)
	for idx, row := range rows {
		if row.DreamID != targetDreamID {
			continue
		}
		if _, seen := firstIdx[row.ID]; !seen {
			firstIdx[row.ID] = idx
		}
	}
	if len(firstIdx) == 0 {
		currentEntries, err := Fold(rows)
		if err != nil {
			return RollbackReceipt{}, err
		}
		rendered := Render(normalized, currentEntries)
		return RollbackReceipt{
			Scope:    normalized,
			DreamID:  targetDreamID,
			Entries:  len(currentEntries),
			Bytes:    len(rendered),
			Ledger:   ledger,
			Markdown: markdown,
		}, nil
	}

	affectedIDs := make([]string, 0, len(firstIdx))
	for id := range firstIdx {
		affectedIDs = append(affectedIDs, id)
	}
	sort.Strings(affectedIDs)

	currentEntries, err := Fold(rows)
	if err != nil {
		return RollbackReceipt{}, err
	}
	highest := uint64(0)
	for _, row := range rows {
		if row.Seq > highest {
			highest = row.Seq
		}
	}

	rollbackSource := "rollback:" + targetDreamID
	now := time.Now().UTC()
	var appended int
	rolledIDs := make([]string, 0, len(affectedIDs))

	for _, id := range affectedIDs {
		prev := lastStateBefore(rows[:firstIdx[id]], id)
		cur := findEntry(currentEntries, id)

		var rbRow Row
		switch {
		case prev == nil:
			if cur == nil {
				continue
			}
			highest++
			rbRow = Row{
				Seq:       highest,
				ID:        id,
				Action:    ActionRemove,
				Source:    rollbackSource,
				CreatedAt: now,
			}
		default:
			action := ActionUpdate
			if cur == nil {
				action = ActionAdd
			}
			highest++
			var ev []Evidence
			if len(prev.Evidence) > 0 {
				ev = append([]Evidence(nil), prev.Evidence...)
			}
			rbRow = Row{
				Seq:        highest,
				ID:         id,
				Action:     action,
				Title:      prev.Title,
				Body:       prev.Body,
				Tags:       append([]string(nil), prev.Tags...),
				Source:     rollbackSource,
				CreatedAt:  now,
				Origin:     prev.Origin,
				DreamID:    prev.DreamID,
				Kind:       prev.Kind,
				Confidence: prev.Confidence,
				Evidence:   ev,
			}
		}

		encoded, err := json.Marshal(rbRow)
		if err != nil {
			return RollbackReceipt{}, fmt.Errorf("memory: 编码回滚行失败: %w", err)
		}
		if err := appendRow(ledger, encoded); err != nil {
			return RollbackReceipt{}, err
		}
		rows = append(rows, rbRow)
		appended++
		rolledIDs = append(rolledIDs, id)
	}

	entries, err := Fold(rows)
	if err != nil {
		return RollbackReceipt{}, fmt.Errorf("memory: 回滚后折叠失败: %w", err)
	}
	rendered := Render(normalized, entries)
	if err := storeroot.WriteAtomic(markdown, []byte(rendered), 0o600); err != nil {
		return RollbackReceipt{}, fmt.Errorf("memory: 回滚账本已追加，但渲染件 %s 写失败: %w", markdown, err)
	}

	return RollbackReceipt{
		Scope:         normalized,
		DreamID:       targetDreamID,
		RolledBackIDs: rolledIDs,
		AppendedRows:  appended,
		Entries:       len(entries),
		Bytes:         len(rendered),
		Ledger:        ledger,
		Markdown:      markdown,
	}, nil
}

// lastStateBefore 扫描 prefix 中属于 id 的最后一条有效状态（remove 置空）。
func lastStateBefore(prefix []Row, id string) *Row {
	var last *Row
	for idx := range prefix {
		row := prefix[idx]
		if row.ID != id {
			continue
		}
		switch row.Action {
		case ActionAdd, ActionUpdate:
			copied := row
			last = &copied
		case ActionRemove:
			last = nil
		}
	}
	return last
}

// CompactLedger 归档旧账本为 memory.jsonl.<ts>.archive 后重写紧凑终态，
// 并断言压实前后 Render() 逐字节完全一致，不等则回退报错。
func CompactLedger(baseDir, scope string) (CompactReceipt, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return CompactReceipt{}, err
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		return CompactReceipt{}, fmt.Errorf("memory: %s 记忆缺少落点目录", normalized)
	}

	ledger := LedgerPath(base, normalized)
	markdown := MarkdownPath(base, normalized)
	mutex := lockFor(ledger)
	mutex.Lock()
	defer mutex.Unlock()

	rows, err := readRowsForAppend(ledger)
	if err != nil {
		return CompactReceipt{}, err
	}
	entries, err := Fold(rows)
	if err != nil {
		return CompactReceipt{}, err
	}
	beforeMD := Render(normalized, entries)
	if len(rows) == 0 {
		return CompactReceipt{
			Scope:    normalized,
			Ledger:   ledger,
			Markdown: markdown,
			Bytes:    len(beforeMD),
		}, nil
	}

	oldBytes, err := os.ReadFile(ledger)
	if err != nil {
		return CompactReceipt{}, fmt.Errorf("memory: 读取旧账本 %s 失败: %w", ledger, err)
	}

	var compactBuf bytes.Buffer
	for idx, entry := range entries {
		var ev []Evidence
		if len(entry.Evidence) > 0 {
			ev = append([]Evidence(nil), entry.Evidence...)
		}
		compactRow := Row{
			Seq:        uint64(idx + 1),
			ID:         entry.ID,
			Action:     ActionAdd,
			Title:      entry.Title,
			Body:       entry.Body,
			Tags:       append([]string(nil), entry.Tags...),
			Source:     entry.Source,
			CreatedAt:  entry.CreatedAt,
			Origin:     entry.Origin,
			DreamID:    entry.DreamID,
			Kind:       entry.Kind,
			Confidence: entry.Confidence,
			Evidence:   ev,
		}
		encoded, err := json.Marshal(compactRow)
		if err != nil {
			return CompactReceipt{}, fmt.Errorf("memory: 编码压实账本行失败: %w", err)
		}
		compactBuf.Write(encoded)
		compactBuf.WriteByte('\n')
	}

	// 压实前后 Render() 逐字节恒等守门（落盘前先校验）
	reRows, err := decodeRows(ledger, compactBuf.Bytes())
	if err != nil {
		return CompactReceipt{}, fmt.Errorf("memory: 压实产物解码失败: %w", err)
	}
	reEntries, err := Fold(reRows)
	if err != nil {
		return CompactReceipt{}, fmt.Errorf("memory: 压实产物折叠失败: %w", err)
	}
	afterMD := Render(normalized, reEntries)
	if afterMD != beforeMD {
		return CompactReceipt{}, errors.New("memory: 账本压实后 Render() 输出与压实前不一致，已中止写入")
	}

	ts := time.Now().UTC().Format("20060102-150405")
	archivePath := filepath.Join(filepath.Dir(ledger), fmt.Sprintf("%s.%s.archive", LedgerFile, ts))
	if _, statErr := os.Stat(archivePath); statErr == nil {
		archivePath = filepath.Join(filepath.Dir(ledger), fmt.Sprintf("%s.%s-%d.archive", LedgerFile, ts, time.Now().UTC().UnixNano()))
	}
	if err := storeroot.WriteAtomic(archivePath, oldBytes, 0o600); err != nil {
		return CompactReceipt{}, fmt.Errorf("memory: 写归档文件 %s 失败: %w", archivePath, err)
	}

	if err := storeroot.WriteAtomic(ledger, compactBuf.Bytes(), 0o600); err != nil {
		_ = storeroot.WriteAtomic(ledger, oldBytes, 0o600)
		return CompactReceipt{}, fmt.Errorf("memory: 写压实账本 %s 失败（已回退）: %w", ledger, err)
	}
	if err := storeroot.WriteAtomic(markdown, []byte(afterMD), 0o600); err != nil {
		return CompactReceipt{}, fmt.Errorf("memory: 压实账本已写入，但刷新渲染件 %s 失败: %w", markdown, err)
	}

	return CompactReceipt{
		Scope:       normalized,
		BeforeRows:  len(rows),
		AfterRows:   len(reRows),
		ArchivePath: archivePath,
		Ledger:      ledger,
		Markdown:    markdown,
		Bytes:       len(afterMD),
	}, nil
}
