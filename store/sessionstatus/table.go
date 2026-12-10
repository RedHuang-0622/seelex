// Package sessionstatus 承载**逐会话展示状态事实**（未读标记 + 模型原因失败分类）的
// 全局账本：一个路径、一条 append-only JSONL、一行一变更、墓碑行删除。
//
// 为什么是"全局一份"而不是按会话分片：这两格事实只服务**侧栏那一排状态点**
// （"哪个会话跑完了我没看""哪个会话是模型挂了"）。它们是跨项目的**观察面事实**，
// 与任务定义（`store/schedule`）同类的全局资产；写它的人（回合终态）和读它的人
// （目录投影）都不关心项目分区。落盘形状照抄 `store/schedule` 的既有范式：追加整行、
// 残尾丢弃、墓碑删除——**不新增第二套持久化机制**。
//
// 内存 L1 + 串行落表（用户口径）：
//   - 写面 `NoteChat` / `MarkViewed` / `Forget` 只改内存（`rows`）并登记一条待落表，
//     调用方可以在**任何锁内**调用它（不在这里做 IO）；
//   - 落表面 `Flush` 是**单写者**：一次把待落表按登记顺序拼成若干行、一次追加、
//     一次 sync；失败保留待落表等下一次。串行、可重试、不丢。
//
// 拥有者与写者（2026-12-11 F4）：本包是**机制**，不是 owner。账本由 `boot/hubapp`
// 装配成 hub 驻留的一个实例，`application/hub/server` 是唯一调用方（宿主上报
// `session.status*` 与删除时写）；sessiond 不再构造本表、不写这个文件。
// 结构门禁见 `e2e/session_status_single_writer_test.go`。
//
// 刻意不做：不推断"这一轮跑完了没有"（`running` 由调用方从权威 ChatState 喂进来）、
// 不清理历史会话行（墓碑即删除），也不在这里做目录投影。
package sessionstatus

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Record 是一行变更（也是 L1 里一格的全部内容）。
//
// `Running` 刻意**不落盘**：它是"上一刻是否在跑"的运行期事实，只用于识别
// running → idle 这一次真转换（未读只在该转换上打标），重启后由第一次观察到的事实
// 重新建立，不构成第二份持久状态。
type Record struct {
	SessionID   string    `json:"session_id"`
	Unread      bool      `json:"unread,omitempty"`
	FailureKind string    `json:"failure_kind,omitempty"`
	Deleted     bool      `json:"deleted,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// FileName 是账本的文件名（`<store>/session-status.jsonl`，与 scheduled-tasks.jsonl
// 同级）。**唯一一份**：hub 装配（唯一写者）与文档都引用这个常量，不再各自拼字面量。
const FileName = "session-status.jsonl"

// Table 是全局账本：内存 L1（`rows`）+ 串行落表队列（`order`）。
type Table struct {
	mu      sync.Mutex
	path    string
	rows    map[string]Record
	order   []string
	dirty   map[string]struct{}
	running map[string]bool
}

// NewTable 构造全局账本；path 为空 = 只读内存（不落盘）。
func NewTable(path string) *Table {
	return &Table{
		path:    strings.TrimSpace(path),
		rows:    make(map[string]Record),
		dirty:   make(map[string]struct{}),
		running: make(map[string]bool),
	}
}

// Path 返回落盘路径（空 = 未绑定文件）。
func (table *Table) Path() string {
	if table == nil {
		return ""
	}
	return table.path
}

// Load 读回账本（启动时调一次，幂等）：逐行解码、后写覆盖先写、墓碑删除。
// 文件不存在 = 空表（不是错误）；没有收尾换行的残尾按未提交丢弃。
func (table *Table) Load() error {
	if table == nil || table.path == "" {
		return nil
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	data, err := os.ReadFile(table.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		if cut := bytes.LastIndexByte(data, '\n'); cut >= 0 {
			data = data[:cut+1]
		} else {
			data = nil
		}
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var record Record
		if err := json.Unmarshal(line, &record); err != nil {
			continue // 读不动的行（残尾/手改）不进表
		}
		id := strings.TrimSpace(record.SessionID)
		if id == "" {
			continue
		}
		if record.Deleted {
			delete(table.rows, id)
			continue
		}
		record.SessionID = id
		table.rows[id] = record
	}
	// 读回来的账本与磁盘一致：没有待落表项。
	table.order = table.order[:0]
	clear(table.dirty)
	return nil
}

// Get 读一格（读穿 L1）。
func (table *Table) Get(sessionID string) (Record, bool) {
	if table == nil {
		return Record{}, false
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	record, ok := table.rows[strings.TrimSpace(sessionID)]
	return record, ok
}

// Facts 是 `Get` 的端口形状投影（未读、失败分类、是否存在）：板侧账本端口
// （`application/hub.SessionStatusLedger`）由 `*Table` 结构满足，不在装配点再写
// 一层适配器（AGENTS §8-4）。判据仍只有 `Get` 一份。
func (table *Table) Facts(sessionID string) (unread bool, failureKind string, ok bool) {
	record, ok := table.Get(sessionID)
	if !ok {
		return false, "", false
	}
	return record.Unread, record.FailureKind, true
}

// Snapshot 交一份 L1 副本（投影用；调用方不得持有内部 map）。
func (table *Table) Snapshot() map[string]Record {
	if table == nil {
		return nil
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	out := make(map[string]Record, len(table.rows))
	for id, record := range table.rows {
		out[id] = record
	}
	return out
}

// Running 读运行期事实（不落盘）。
func (table *Table) Running(sessionID string) bool {
	if table == nil {
		return false
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	return table.running[strings.TrimSpace(sessionID)]
}

// ResetRunning 清掉某会话的运行期事实（宿主换代时调用）。
//
// 为什么需要它：`running` 只用于识别"真终态转换"。它不落盘，但 hub 的账本比单个
// 宿主进程活得久——上一任宿主在回合中途退出后，账本若仍记着 running=true，新宿主
// 第一次观察到的空闲会被误判成"跑完了"（假绿点）。新宿主注册 = 上一任的运行期
// 事实作废；新宿主会用自己的第一次观察重建。
func (table *Table) ResetRunning(sessionID string) {
	if table == nil {
		return
	}
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return
	}
	table.mu.Lock()
	delete(table.running, id)
	table.mu.Unlock()
}

// markLocked 是 `Table` 的**唯一**登记点（调用方持有 table.mu）：按 id 去重，
// 保持首次登记顺序（落表顺序 = 登记顺序）。
func (table *Table) markLocked(sessionID string) {
	if _, queued := table.dirty[sessionID]; queued {
		return
	}
	table.dirty[sessionID] = struct{}{}
	table.order = append(table.order, sessionID)
}

// NoteChat 是"一次会话聊天态观察"的**唯一入口**：把 running 转换与终态事实对齐到账本。
//
// 规则（用户口径，逐条对应）：
//   - running → idle 的**真转换**且该会话不是视图会话：`unread = true`（完成但未读）；
//   - 同一个转换上带 `failureKind`：记下它（红点；分类由调用方注入，本包不判）；
//   - `running = true`（新回合开始 = 用户重试/又发了一条）：**立刻清掉** failureKind；
//   - 视图会话不因转换被标未读（人就在看它）。
//
// 返回是否改了账本（调用方据此决定要不要推显示面）。
func (table *Table) NoteChat(sessionID string, running, active bool, failureKind string) bool {
	return table.noteChat(sessionID, running, active, failureKind)
}

func (table *Table) noteChat(sessionID string, running, active bool, failureKind string) bool {
	if table == nil {
		return false
	}
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return false
	}
	kind := strings.TrimSpace(failureKind)
	table.mu.Lock()
	defer table.mu.Unlock()
	wasRunning := table.running[id]
	table.running[id] = running
	record := table.rows[id]
	record.SessionID = id
	changed := false
	switch {
	case running:
		// 新一轮开始 = 用户重试/又发了一条：红点立刻消失（不必等这一轮跑完）。
		if record.FailureKind != "" {
			record.FailureKind = ""
			changed = true
		}
	case wasRunning:
		// 真终态转换（running → idle）：这才是"刚跑完"的证据。
		if !active && !record.Unread {
			record.Unread = true
			changed = true
		}
		if record.FailureKind != kind {
			record.FailureKind = kind
			changed = true
		}
	default:
		// 首次观察到空闲（冷启动 / 刚打开）：只对齐已有失败事实，不凭它标未读。
		if kind != "" && record.FailureKind != kind {
			record.FailureKind = kind
			changed = true
		}
	}
	if !changed {
		return false
	}
	if record.UpdatedAt.IsZero() || changed {
		record.UpdatedAt = time.Now().UTC()
	}
	table.rows[id] = record
	table.markLocked(id)
	return true
}

// MarkViewed 清未读（会话成为视图会话时）。**不动** failureKind：红点只按
// "用户重试 / 删除"两种动作消失（用户裁决），打开会话不算。
func (table *Table) MarkViewed(sessionID string) bool {
	if table == nil {
		return false
	}
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return false
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	record, ok := table.rows[id]
	if !ok || !record.Unread {
		return false
	}
	record.Unread = false
	record.UpdatedAt = time.Now().UTC()
	table.rows[id] = record
	table.markLocked(id)
	return true
}

// Forget 删除一格（会话被删除）：墓碑行 + 内存里移除。
//
// 幂等：该 id 既没有账本行也没有运行期记账时返回 false（不写第二份墓碑）。
// 删除路径可能被 hub 与宿主各上报一次，重复墓碑只会让 JSONL 变胖，没有语义价值。
func (table *Table) Forget(sessionID string) bool {
	if table == nil {
		return false
	}
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return false
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	_, hadRow := table.rows[id]
	hadRunning := table.running[id]
	if !hadRow && !hadRunning {
		return false
	}
	delete(table.rows, id)
	delete(table.running, id)
	table.markLocked(id) // 落表时该 id 已无行 → 写墓碑
	return true
}

// Flush 是**串行落表**：把待落表项按登记顺序拼成整行、一次追加、一次 sync。
// 未绑定文件时只清队列（纯内存模式）。失败返回错误并保留待落表（下次重试）。
func (table *Table) Flush() error {
	if table == nil {
		return nil
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	if len(table.order) == 0 {
		return nil
	}
	lines := make([][]byte, 0, len(table.order))
	for _, id := range table.order {
		record, ok := table.rows[id]
		if !ok {
			// 已删除：墓碑行（读侧按 deleted 丢弃该 id）。
			record = Record{SessionID: id, Deleted: true, UpdatedAt: time.Now().UTC()}
		} else if record.UpdatedAt.IsZero() {
			record.UpdatedAt = time.Now().UTC()
		}
		line, err := json.Marshal(record)
		if err != nil {
			return err
		}
		lines = append(lines, line)
	}
	if table.path != "" {
		if err := appendLines(table.path, lines); err != nil {
			return err
		}
	}
	table.order = table.order[:0]
	clear(table.dirty)
	return nil
}

// appendLines 一次性追加若干整行并 sync（调用方持有 table.mu：单写者）。
func appendLines(path string, lines [][]byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	var buf bytes.Buffer
	for _, line := range lines {
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if buf.Len() == 0 {
		return errors.New("sessionstatus: nothing to flush")
	}
	if _, err := file.Write(buf.Bytes()); err != nil {
		return err
	}
	return file.Sync()
}
