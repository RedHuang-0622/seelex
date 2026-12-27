package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// ledgerLocks 是**进程内**按账本路径串行的锁（与 store/board 的 Mutex 同一姿势）。
//
// 跨进程不在这里管：全局作用域落在 agent 数据根，那里已有数据根独占锁（单写者）；
// 项目作用域的 `<项目根>/.seelex/memory/` 不在数据根里，多进程同时写同一项目记忆
// 由人的使用纪律约束（账本是追加式的，最坏结果是两行同 ID 改动，折叠按文件顺序取后一条）。
var ledgerLocks sync.Map

func lockFor(path string) *sync.Mutex {
	if value, ok := ledgerLocks.Load(path); ok {
		return value.(*sync.Mutex)
	}
	actual, _ := ledgerLocks.LoadOrStore(path, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// Load 读取一个作用域的账本并折叠成条目表。
//
// 账本不存在不是错误：新项目/新装的 agent 第一次就是"零条记忆"，返回空 State。
// 读面**不落盘**（不会因为读一次就凭空造出 `memory/` 目录）：残尾行在读时当未提交，
// 由下一次写入负责截掉。
func Load(baseDir, scope string) (State, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return State{}, err
	}
	ledger := LedgerPath(baseDir, normalized)
	info, statErr := os.Stat(ledger)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			readCache.invalidate(ledger)
			return State{Scope: normalized}, nil
		}
		return State{}, fmt.Errorf("memory: 检查账本 %s 失败: %w", ledger, statErr)
	}
	mtime := info.ModTime().UnixNano()
	size := info.Size()
	if state, _, ok := readCache.get(ledger, mtime, size, false); ok {
		return state, nil
	}
	rows, err := readRows(ledger)
	if err != nil {
		return State{}, err
	}
	entries, err := Fold(rows)
	if err != nil {
		return State{}, err
	}
	state := State{Scope: normalized, Entries: entries, Rows: len(rows)}
	readCache.put(ledger, mtime, size, state, nil)
	return state, nil
}

// readRows 以只读方式读取账本（文件不存在 → nil）。
func readRows(path string) ([]Row, error) {
	handle, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []Row{}, nil
		}
		return nil, fmt.Errorf("memory: 打开账本 %s 失败: %w", path, err)
	}
	defer handle.Close()
	data, err := io.ReadAll(handle)
	if err != nil {
		return nil, fmt.Errorf("memory: 读账本 %s 失败: %w", path, err)
	}
	return decodeRows(path, data)
}

// readRowsForAppend 以读写方式打开账本、**先截崩溃残尾**再读全量（口径同
// store/board 的 readRowsForAppend）：追加必须从完整行边界开始，否则会把新行
// 拼到半行后面，造出一行谁都解析不动的垃圾。
func readRowsForAppend(path string) ([]Row, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("memory: 建记忆目录失败: %w", err)
	}
	handle, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("memory: 打开账本 %s 失败: %w", path, err)
	}
	defer handle.Close()
	if err := storeroot.TruncateCrashTail(handle); err != nil {
		return nil, fmt.Errorf("memory: 截账本残尾失败: %w", err)
	}
	if _, err := handle.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("memory: 回绕账本 %s 失败: %w", path, err)
	}
	data, err := io.ReadAll(handle)
	if err != nil {
		return nil, fmt.Errorf("memory: 读账本 %s 失败: %w", path, err)
	}
	return decodeRows(path, data)
}

// decodeRows 把账本字节解成行。
//
// JSON 编码会把正文里的换行转义，因此裸 `\n` 只可能是行分隔符——按它切是安全的。
// 只有**最后一行**解析失败才当崩溃残尾丢弃；中间行坏掉说明账本被改过，必须显式
// 报错（静默跳过会让模型读到一份"看起来完整"的错记忆）。
func decodeRows(path string, data []byte) ([]Row, error) {
	if len(data) == 0 {
		return []Row{}, nil
	}
	lines := strings.Split(string(data), "\n")
	rows := make([]Row, 0, len(lines))
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var row Row
		if err := json.Unmarshal([]byte(trimmed), &row); err != nil {
			if index == len(lines)-1 {
				break // 崩溃残尾：未提交，丢弃
			}
			return nil, fmt.Errorf("memory: 账本 %s 第 %d 行不是合法 JSON: %w", path, index+1, err)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// Apply 把一次改动落到账本上，并刷新确定性渲染件与派生索引。
//
// 顺序是"先校验、再裁决、后落盘"：参数不合规、目标不存在、条目数超限，全部在
// 碰磁盘之前显式报错——不会出现"写了一半才发现不该写"。
func Apply(baseDir string, change Change) (Receipt, error) {
	receipts, err := ApplyBatch(context.Background(), baseDir, change.Scope, []Change{change})
	if err != nil {
		return Receipt{}, err
	}
	return receipts[0], nil
}

// ApplyBatch 在进程内互斥锁 + OS 短排他文件锁（~2ms）保护下原子追加一批改动，
// 同步刷新 MEMORY.md 与 memory_index.json。
func ApplyBatch(ctx context.Context, baseDir, scope string, changes []Change) ([]Receipt, error) {
	receipts, _, err := ApplyBatchWithCursors(ctx, baseDir, scope, changes, nil)
	return receipts, err
}

// ApplyBatchWithCursors 在 OS 短排他文件锁保护下原子追加账本行、按并半格 max 合并 left_cursors、
// 重建派生索引 memory_index.json 并刷新确定性 MEMORY.md。
func ApplyBatchWithCursors(
	ctx context.Context,
	baseDir, scope string,
	changes []Change,
	incomingCursors map[string]uint64,
) ([]Receipt, ScopeState, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return nil, ScopeState{}, err
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		return nil, ScopeState{}, fmt.Errorf("memory: %s 记忆缺少落点目录", normalized)
	}

	validated := make([]Change, len(changes))
	for i := range changes {
		c := changes[i]
		if strings.TrimSpace(c.Scope) == "" {
			c.Scope = normalized
		}
		if err := c.Validate(); err != nil {
			return nil, ScopeState{}, err
		}
		if c.Scope != normalized {
			return nil, ScopeState{}, fmt.Errorf("memory: 批量改动第 %d 条 scope=%q 与目标 %q 不一致", i, c.Scope, normalized)
		}
		validated[i] = c
	}

	ledger := LedgerPath(base, normalized)
	markdown := MarkdownPath(base, normalized)
	mutex := lockFor(ledger)
	mutex.Lock()
	defer mutex.Unlock()

	var (
		receipts   []Receipt
		scopeState ScopeState
	)
	lockErr := storeroot.WithFileLock(ctx, LockPath(base, normalized), func() error {
		rows, err := readRowsForAppend(ledger)
		if err != nil {
			return err
		}
		entries, err := Fold(rows)
		if err != nil {
			return err
		}

		// 先在内存演练整批改动，保证任何一条违规都不会落半批脏行。
		simEntries := make(map[string]Entry, len(entries))
		var maxLineTo uint64
		for _, e := range entries {
			simEntries[e.ID] = e
			if e.LineTo > maxLineTo {
				maxLineTo = e.LineTo
			}
		}

		highest := uint64(0)
		for _, row := range rows {
			if row.Seq > highest {
				highest = row.Seq
			}
		}

		now := time.Now().UTC()
		newRows := make([]Row, 0, len(validated))
		var lastConsolidationID string
		for _, change := range validated {
			existing, exists := simEntries[change.ID]
			switch change.Action {
			case ActionAdd:
				if exists {
					return fmt.Errorf("memory: 条目 %q 已存在；要改内容请用 action=update", change.ID)
				}
				if len(simEntries) >= MaxEntries {
					return fmt.Errorf("memory: %s 记忆已有 %d 条（上限 %d）；请先 remove 过时条目，不要靠丢弃新记忆",
						change.Scope, len(simEntries), MaxEntries)
				}
			case ActionUpdate, ActionRemove:
				if !exists {
					return fmt.Errorf("%w: %s（%s 作用域）", ErrNotFound, change.ID, change.Scope)
				}
			}

			highest++
			seq := highest
			rowTime := change.Time
			if rowTime.IsZero() {
				rowTime = now
			}
			lineFrom, lineTo := change.LineFrom, change.LineTo
			switch change.Action {
			case ActionAdd:
				if lineFrom == 0 && lineTo == 0 {
					lineFrom = maxLineTo + 1
					span := entryLineSpan(change.Body)
					lineTo = lineFrom + span - 1
				}
				if lineTo > maxLineTo {
					maxLineTo = lineTo
				}
			case ActionUpdate:
				if lineFrom == 0 && lineTo == 0 {
					lineFrom = existing.LineFrom
					lineTo = existing.LineTo
				}
				if lineTo > maxLineTo {
					maxLineTo = lineTo
				}
			}

			var evidence []Evidence
			if len(change.Evidence) > 0 {
				evidence = append([]Evidence(nil), change.Evidence...)
			}
			row := Row{
				Seq:             seq,
				ID:              change.ID,
				Action:          change.Action,
				Title:           change.Title,
				Body:            change.Body,
				Tags:            append([]string(nil), change.Tags...),
				Source:          change.Source,
				CreatedAt:       now,
				Origin:          change.Origin,
				DreamID:         change.DreamID,
				ConsolidationID: change.ConsolidationID,
				Kind:            change.Kind,
				Confidence:      change.Confidence,
				Evidence:        evidence,
				Time:            rowTime,
				LineFrom:        lineFrom,
				LineTo:          lineTo,
				SourceRef:       change.SourceRef,
				Revision:        change.Revision,
				RevisedBy:       change.RevisedBy,
				RevisionReason:  change.RevisionReason,
				SourceKind:      change.SourceKind,
				OrderKey:        change.OrderKey,
				TermMask:        change.TermMask,
				MinHash:         change.MinHash,
				Activation:      change.Activation,
				Refs:            append([]string(nil), change.Refs...),
				NeedsRecheck:    change.NeedsRecheck,
			}
			if row.Action != ActionRemove {
				if row.TermMask == 0 {
					row.TermMask = ComputeEntryTermMask(row.Title, row.Body, row.ID, row.Tags)
				}
				if isZeroMinHash(row.MinHash) {
					row.MinHash = ComputeEntryMinHash(row.Title, row.Body)
				}
			}
			if row.ConsolidationID != "" {
				lastConsolidationID = row.ConsolidationID
			} else if row.DreamID != "" {
				lastConsolidationID = row.DreamID
			}
			newRows = append(newRows, row)

			switch change.Action {
			case ActionRemove:
				delete(simEntries, change.ID)
			default:
				simEntries[change.ID] = Entry{
					ID:       row.ID,
					LineFrom: row.LineFrom,
					LineTo:   row.LineTo,
				}
			}
		}

		// 追加全部新行到账本
		for _, row := range newRows {
			encoded, err := json.Marshal(row)
			if err != nil {
				return fmt.Errorf("memory: 编码账本行失败: %w", err)
			}
			if err := appendRow(ledger, encoded); err != nil {
				return err
			}
			rows = append(rows, row)
		}

		entries, err = Fold(rows)
		if err != nil {
			return fmt.Errorf("memory: 追加后折叠失败（账本 %s）: %w", ledger, err)
		}
		if len(rows) >= autoCompactThreshold(len(entries)) {
			compactedRows, cErr := autoCompactLedgerUnlocked(ledger, rows, entries, lastConsolidationID)
			if cErr != nil {
				readCache.invalidate(ledger)
				return cErr
			}
			rows = compactedRows
		}
		rendered := Render(normalized, entries)
		if err := storeroot.WriteAtomic(markdown, []byte(rendered), 0o600); err != nil {
			readCache.invalidate(ledger)
			return fmt.Errorf("memory: 账本已追加，但渲染件 %s 写失败: %w", markdown, err)
		}
		idx, err := writeIndexAtomic(base, normalized, entries)
		if err != nil {
			readCache.invalidate(ledger)
			return fmt.Errorf("memory: 账本已追加，但派生索引写失败: %w", err)
		}
		refreshLedgerCache(ledger, State{Scope: normalized, Entries: entries, Rows: len(rows)}, idx)

		// 若传入了水位指针或有收敛 ID，则推进并半格 ScopeState
		curState, err := loadScopeStateUnlocked(base, normalized)
		if err != nil {
			return err
		}
		if len(incomingCursors) > 0 || lastConsolidationID != "" {
			if len(incomingCursors) > 0 {
				curState.LeftCursors = JoinCursors(curState.LeftCursors, incomingCursors)
			}
			if lastConsolidationID != "" {
				curState.LastConsolidationID = lastConsolidationID
			}
			curState.UpdatedAt = now
			if err := saveScopeStateUnlocked(base, normalized, curState); err != nil {
				return err
			}
		}
		scopeState = curState

		receipts = make([]Receipt, 0, len(newRows))
		for _, row := range newRows {
			receipts = append(receipts, Receipt{
				Scope:    normalized,
				ID:       row.ID,
				Action:   row.Action,
				Seq:      row.Seq,
				Entries:  len(entries),
				Bytes:    len(rendered),
				Ledger:   ledger,
				Markdown: markdown,
			})
		}
		return nil
	})
	if lockErr != nil {
		return nil, ScopeState{}, lockErr
	}
	return receipts, scopeState, nil
}

// AppendRefOnly 为既有条目仅追加一条跨层引用 ref（供 L2 MinHash ≥0.85 0-LLM 去重合并来源），
// 若该 ref 已存在则幂等返回当前回执。
func AppendRefOnly(ctx context.Context, baseDir, scope, targetID, ref string) (Receipt, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return Receipt{}, err
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		return Receipt{}, fmt.Errorf("memory: %s 记忆缺少落点目录", normalized)
	}
	id, err := NormalizeID(targetID)
	if err != nil {
		return Receipt{}, err
	}
	trimmedRef := strings.TrimSpace(ref)
	if trimmedRef == "" {
		return Receipt{}, errors.New("memory: ref 不能为空")
	}

	ledger := LedgerPath(base, normalized)
	markdown := MarkdownPath(base, normalized)
	mutex := lockFor(ledger)
	mutex.Lock()
	defer mutex.Unlock()

	var receipt Receipt
	lockErr := storeroot.WithFileLock(ctx, LockPath(base, normalized), func() error {
		rows, err := readRowsForAppend(ledger)
		if err != nil {
			return err
		}
		entries, err := Fold(rows)
		if err != nil {
			return err
		}
		target := findEntry(entries, id)
		if target == nil {
			return fmt.Errorf("%w: %s（%s 作用域）", ErrNotFound, id, normalized)
		}
		alreadyHasRef := false
		for _, existingRef := range target.Refs {
			if existingRef == trimmedRef {
				alreadyHasRef = true
				break
			}
		}
		if alreadyHasRef || len(target.Refs) >= MaxRefsPerEntry {
			rendered := Render(normalized, entries)
			receipt = Receipt{
				Scope:    normalized,
				ID:       id,
				Action:   ActionUpdate,
				Seq:      target.Seq,
				Entries:  len(entries),
				Bytes:    len(rendered),
				Ledger:   ledger,
				Markdown: markdown,
			}
			return nil
		}
		highest := uint64(0)
		for _, row := range rows {
			if row.Seq > highest {
				highest = row.Seq
			}
		}
		seq := highest + 1
		newRefs := normalizeEntryRefs(append(append([]string(nil), target.Refs...), trimmedRef))
		row := entryToUpdateRow(*target, seq, time.Now().UTC(), "append_ref_only")
		row.Refs = newRefs

		encoded, err := json.Marshal(row)
		if err != nil {
			return fmt.Errorf("memory: 编码追加 ref 行失败: %w", err)
		}
		if err := appendRow(ledger, encoded); err != nil {
			return err
		}
		rows = append(rows, row)
		entries, err = Fold(rows)
		if err != nil {
			return err
		}
		if len(rows) >= autoCompactRefOnlyThreshold(len(entries)) {
			compactedRows, cErr := autoCompactLedgerUnlocked(ledger, rows, entries, "")
			if cErr != nil {
				readCache.invalidate(ledger)
				return cErr
			}
			rows = compactedRows
		}
		rendered := Render(normalized, entries)
		if err := storeroot.WriteAtomic(markdown, []byte(rendered), 0o600); err != nil {
			readCache.invalidate(ledger)
			return err
		}
		idx, err := writeIndexAtomic(base, normalized, entries)
		if err != nil {
			readCache.invalidate(ledger)
			return err
		}
		refreshLedgerCache(ledger, State{Scope: normalized, Entries: entries, Rows: len(rows)}, idx)
		receipt = Receipt{
			Scope:    normalized,
			ID:       id,
			Action:   ActionUpdate,
			Seq:      seq,
			Entries:  len(entries),
			Bytes:    len(rendered),
			Ledger:   ledger,
			Markdown: markdown,
		}
		return nil
	})
	if lockErr != nil {
		return Receipt{}, lockErr
	}
	return receipt, nil
}

// MarkNeedsRecheck 按条目 ID 或跨层 refs 前缀批量标脏 needs_recheck=true，
// 返回本次新标脏的条目 ID 列表（升序）。
func MarkNeedsRecheck(ctx context.Context, baseDir, scope string, refPrefixOrIDs []string) ([]string, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		return nil, fmt.Errorf("memory: %s 记忆缺少落点目录", normalized)
	}
	patterns := normalizeRefs(refPrefixOrIDs)
	if len(patterns) == 0 {
		return []string{}, nil
	}

	ledger := LedgerPath(base, normalized)
	markdown := MarkdownPath(base, normalized)
	mutex := lockFor(ledger)
	mutex.Lock()
	defer mutex.Unlock()

	var marked []string
	lockErr := storeroot.WithFileLock(ctx, LockPath(base, normalized), func() error {
		rows, err := readRowsForAppend(ledger)
		if err != nil {
			return err
		}
		entries, err := Fold(rows)
		if err != nil {
			return err
		}

		matched := make([]Entry, 0)
		for _, e := range entries {
			if e.NeedsRecheck {
				continue
			}
			if entryMatchesRefOrID(e, patterns) {
				matched = append(matched, e)
			}
		}
		if len(matched) == 0 {
			return nil
		}
		sort.Slice(matched, func(i, j int) bool { return matched[i].ID < matched[j].ID })

		highest := uint64(0)
		for _, row := range rows {
			if row.Seq > highest {
				highest = row.Seq
			}
		}
		now := time.Now().UTC()
		for _, e := range matched {
			highest++
			row := entryToUpdateRow(e, highest, now, "mark_needs_recheck")
			row.NeedsRecheck = true
			encoded, err := json.Marshal(row)
			if err != nil {
				return fmt.Errorf("memory: 编码标脏行失败: %w", err)
			}
			if err := appendRow(ledger, encoded); err != nil {
				return err
			}
			rows = append(rows, row)
			marked = append(marked, e.ID)
		}

		entries, err = Fold(rows)
		if err != nil {
			return err
		}
		rendered := Render(normalized, entries)
		if err := storeroot.WriteAtomic(markdown, []byte(rendered), 0o600); err != nil {
			readCache.invalidate(ledger)
			return err
		}
		idx, err := writeIndexAtomic(base, normalized, entries)
		if err != nil {
			readCache.invalidate(ledger)
			return err
		}
		refreshLedgerCache(ledger, State{Scope: normalized, Entries: entries, Rows: len(rows)}, idx)
		return nil
	})
	if lockErr != nil {
		return nil, lockErr
	}
	return marked, nil
}

func entryMatchesRefOrID(e Entry, patterns []string) bool {
	for _, p := range patterns {
		if e.ID == p {
			return true
		}
		for _, ref := range e.Refs {
			if ref == p || strings.HasPrefix(ref, p) {
				return true
			}
		}
	}
	return false
}

func entryToUpdateRow(e Entry, seq uint64, now time.Time, source string) Row {
	var ev []Evidence
	if len(e.Evidence) > 0 {
		ev = append([]Evidence(nil), e.Evidence...)
	}
	return Row{
		Seq:             seq,
		ID:              e.ID,
		Action:          ActionUpdate,
		Title:           e.Title,
		Body:            e.Body,
		Tags:            append([]string(nil), e.Tags...),
		Source:          source,
		CreatedAt:       now,
		Origin:          e.Origin,
		DreamID:         e.DreamID,
		ConsolidationID: e.ConsolidationID,
		Kind:            e.Kind,
		Confidence:      e.Confidence,
		Evidence:        ev,
		Time:            e.Time,
		LineFrom:        e.LineFrom,
		LineTo:          e.LineTo,
		SourceRef:       e.SourceRef,
		Revision:        e.Revision,
		RevisedBy:       e.RevisedBy,
		RevisionReason:  e.RevisionReason,
		SourceKind:      e.SourceKind,
		OrderKey:        e.OrderKey,
		TermMask:        e.TermMask,
		MinHash:         e.MinHash,
		Activation:      e.Activation,
		Refs:            append([]string(nil), e.Refs...),
		NeedsRecheck:    e.NeedsRecheck,
	}
}

// entryLineSpan 计算条目的确定性逻辑行跨度（至少 1 行）。
func entryLineSpan(body string) uint64 {
	trimmed := strings.TrimRight(body, "\n")
	if trimmed == "" {
		return 1
	}
	return uint64(strings.Count(trimmed, "\n") + 1)
}

// appendRow 追加一行账本（残尾已在 readRowsForAppend 里截掉，这里只负责写）。
func appendRow(path string, encoded []byte) error {
	handle, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("memory: 打开账本 %s 失败: %w", path, err)
	}
	line := append(encoded, '\n')
	if _, err := handle.Write(line); err != nil {
		handle.Close()
		return fmt.Errorf("memory: 追加账本 %s 失败: %w", path, err)
	}
	if err := handle.Sync(); err != nil {
		handle.Close()
		return fmt.Errorf("memory: 落账本 %s 失败: %w", path, err)
	}
	if err := handle.Close(); err != nil {
		return fmt.Errorf("memory: 关闭账本 %s 失败: %w", path, err)
	}
	return nil
}

// findEntry 在条目表里按 ID 找一条（找不到 → nil）。
func findEntry(entries []Entry, id string) *Entry {
	for index := range entries {
		if entries[index].ID == id {
			return &entries[index]
		}
	}
	return nil
}
