package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// JournalEntry is a legacy host-event row used only by migration tests and
// read-compatibility fixtures. Production hub code no longer appends it.
//
// 它是**事实**（回合真的发生过什么），所以先落盘再扇出：
//   - 落盘成功 → 分配推送 seq 并 Publish；
//   - 落盘失败 → 整个 append 显式失败，一条都不推。
//
// 顺序反过来（先推后落）在网络抖动时会造成"驱动看到了、盘上没有"，
// 恢复后时间线少一条且无法补——那正是验收判据 4 要拦的形态。
type JournalEntry struct {
	SessionID string
	Kind      string
	At        time.Time
	Payload   json.RawMessage
}

// Validate 校验一条待落盘事件的形状。
func (e JournalEntry) Validate() error {
	if strings.TrimSpace(e.SessionID) == "" {
		return fmt.Errorf("hub: journal entry: %w", contractMissingSessionID)
	}
	if strings.TrimSpace(e.Kind) == "" {
		return fmt.Errorf("hub: journal entry kind 为空（session=%s）", e.SessionID)
	}
	if len(e.Payload) > 0 && !json.Valid(e.Payload) {
		return fmt.Errorf("hub: journal entry payload 不是合法 JSON（session=%s kind=%s）", e.SessionID, e.Kind)
	}
	return nil
}

var contractMissingSessionID = fmt.Errorf("missing session_id")

// EventLogReader is the read-only compatibility view over legacy host events.
// It exists for historical migration and orphan-approval reconstruction; it is
// not an event writer and the hub never appends through it.
type EventLogReader interface {
	// Tail returns legacy host events for one session in durable seq order.
	Tail(ctx context.Context, sessionID string) ([]contracthub.JournalEvent, error)
}

// MemoryJournal is an in-memory legacy reader plus test seeding helper.
//
// 生态位：**只给测试与本地自检用**，不是生产落盘。生产由 boot 装配
// store 事件库实现（见 boot/hub.go）。它仍然严格实现"返回错误则一条都不接受"
// 的语义，这样基于它的判据（推/落顺序）对生产实现同样成立。
type MemoryJournal struct {
	mu     sync.Mutex
	seqs   map[string]uint64
	rows   map[string][]JournalEntry
	orders []string // 调用顺序（"落盘"事件流，测试断言用）
	// FailNext 让接下来的 N 次 Append 失败（判据 4 的注入点）。
	FailNext int
}

// NewMemoryJournal 装配一个内存事件库。
func NewMemoryJournal() *MemoryJournal {
	return &MemoryJournal{seqs: make(map[string]uint64), rows: make(map[string][]JournalEntry)}
}

// Append is retained only for legacy-fixture setup.
func (m *MemoryJournal) Append(_ context.Context, entries []JournalEntry) ([]uint64, error) {
	if len(entries) == 0 {
		return []uint64{}, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FailNext > 0 {
		m.FailNext--
		return nil, fmt.Errorf("hub: memory journal 注入的落盘失败（%d 条）", len(entries))
	}
	// 先全部校验再提交：一批里有一条不合法就整批不落（不做"落一半"）。
	for _, entry := range entries {
		if err := entry.Validate(); err != nil {
			return nil, err
		}
	}
	assigned := make([]uint64, 0, len(entries))
	for _, entry := range entries {
		m.seqs[entry.SessionID]++
		assigned = append(assigned, m.seqs[entry.SessionID])
		m.rows[entry.SessionID] = append(m.rows[entry.SessionID], entry)
		m.orders = append(m.orders, entry.SessionID+"|"+entry.Kind)
	}
	return assigned, nil
}

// LastSeq 实现 EventJournal。
func (m *MemoryJournal) LastSeq(_ context.Context, sessionID string) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seqs[sessionID], nil
}

// Tail 实现 EventJournal：按落盘顺序交出该会话的宿主事件。
//
// seq 由 `Append` 按"每会话从 1 起、逐条 +1"分配，所以行下标 +1 就是它的 seq；
// 不额外存一份 seq 切片，也就不会出现"切片与行不对齐"这种自造故障。
func (m *MemoryJournal) Tail(_ context.Context, sessionID string) ([]contracthub.JournalEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.rows[sessionID]
	out := make([]contracthub.JournalEvent, 0, len(rows))
	for index, row := range rows {
		out = append(out, contracthub.JournalEvent{
			Seq: uint64(index + 1), Kind: row.Kind, At: row.At, Payload: row.Payload,
		})
	}
	return out, nil
}

// LastSeqOf 返回某会话最后一条落盘序号（测试断言的便捷读法）。
func (m *MemoryJournal) LastSeqOf(sessionID string) uint64 {
	seq, _ := m.LastSeq(context.Background(), sessionID)
	return seq
}

// Rows 返回某会话已落盘的事件（副本，测试断言用）。
func (m *MemoryJournal) Rows(sessionID string) []JournalEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rows, ok := m.rows[sessionID]; ok {
		out := make([]JournalEntry, len(rows))
		copy(out, rows)
		return out
	}
	return nil
}

// Order 返回全部"落盘"事件的 `session|kind` 序列（测试断言落盘先于推送时用）。
func (m *MemoryJournal) Order() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.orders))
	copy(out, m.orders)
	return out
}
