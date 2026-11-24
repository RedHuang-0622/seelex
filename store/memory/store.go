package memory

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	rows, err := readRows(LedgerPath(baseDir, normalized))
	if err != nil {
		return State{}, err
	}
	entries, err := Fold(rows)
	if err != nil {
		return State{}, err
	}
	return State{Scope: normalized, Entries: entries, Rows: len(rows)}, nil
}

// readRows 以只读方式读取账本（文件不存在 → nil）。
func readRows(path string) ([]Row, error) {
	handle, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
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
		return nil, nil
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

// Apply 把一次改动落到账本上，并刷新确定性渲染件。
//
// 顺序是"先校验、再裁决、后落盘"：参数不合规、目标不存在、条目数超限，全部在
// 碰磁盘之前显式报错——不会出现"写了一半才发现不该写"。
func Apply(baseDir string, change Change) (Receipt, error) {
	if err := change.Validate(); err != nil {
		return Receipt{}, err
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		return Receipt{}, fmt.Errorf("memory: %s 记忆缺少落点目录", change.Scope)
	}
	ledger := LedgerPath(base, change.Scope)
	mutex := lockFor(ledger)
	mutex.Lock()
	defer mutex.Unlock()

	rows, err := readRowsForAppend(ledger)
	if err != nil {
		return Receipt{}, err
	}
	entries, err := Fold(rows)
	if err != nil {
		return Receipt{}, err
	}
	exists := findEntry(entries, change.ID) != nil
	switch change.Action {
	case ActionAdd:
		if exists {
			return Receipt{}, fmt.Errorf("memory: 条目 %q 已存在；要改内容请用 action=update", change.ID)
		}
		if len(entries) >= MaxEntries {
			return Receipt{}, fmt.Errorf("memory: %s 记忆已有 %d 条（上限 %d）；请先 remove 过时条目，不要靠丢弃新记忆",
				change.Scope, len(entries), MaxEntries)
		}
	case ActionUpdate, ActionRemove:
		if !exists {
			return Receipt{}, fmt.Errorf("%w: %s（%s 作用域）", ErrNotFound, change.ID, change.Scope)
		}
	}

	highest := uint64(0)
	for _, row := range rows {
		if row.Seq > highest {
			highest = row.Seq
		}
	}
	seq := highest + 1
	var evidence []Evidence
	if len(change.Evidence) > 0 {
		evidence = append([]Evidence(nil), change.Evidence...)
	}
	row := Row{
		Seq:        seq,
		ID:         change.ID,
		Action:     change.Action,
		Title:      change.Title,
		Body:       change.Body,
		Tags:       change.Tags,
		Source:     change.Source,
		CreatedAt:  time.Now().UTC(),
		Origin:     change.Origin,
		DreamID:    change.DreamID,
		Kind:       change.Kind,
		Confidence: change.Confidence,
		Evidence:   evidence,
	}
	encoded, err := json.Marshal(row)
	if err != nil {
		return Receipt{}, fmt.Errorf("memory: 编码账本行失败: %w", err)
	}
	if err := appendRow(ledger, encoded); err != nil {
		return Receipt{}, err
	}
	rows = append(rows, row)
	entries, err = Fold(rows)
	if err != nil {
		// 刚写进去的行自己读不回来：账本已被这行污染，显式报错让人看见。
		return Receipt{}, fmt.Errorf("memory: 追加后折叠失败（账本 %s 已写入 seq=%d）: %w", ledger, seq, err)
	}
	rendered := Render(change.Scope, entries)
	markdown := MarkdownPath(base, change.Scope)
	if err := storeroot.WriteAtomic(markdown, []byte(rendered), 0o600); err != nil {
		return Receipt{}, fmt.Errorf("memory: 账本已追加 seq=%d，但渲染件 %s 写失败: %w", seq, markdown, err)
	}
	return Receipt{
		Scope:    change.Scope,
		ID:       change.ID,
		Action:   change.Action,
		Seq:      seq,
		Entries:  len(entries),
		Bytes:    len(rendered),
		Ledger:   ledger,
		Markdown: markdown,
	}, nil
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
