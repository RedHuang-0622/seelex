package dot

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// dispatch_kv.go —— 任务派发 KV 账本（v30 M3，裁决 8/11/12，
// docs/arch/dots-v2-session-centric-im.md §1.4 伪代码 5/5b/5c/6、§2.4）。
//
//   - K（用户关键指令锚点：聊天会话 + 消息）→ V（复数 WorkerAssignment），
//     归属派活 Dot 本体：账本物理落在 `dots/<owner_dot_id>/` 下——同 Dot 跨
//     窗口共享直读（读面无窗口参数），跨 Dot 物理隔离（他 Dot 账本里没有这行；
//     "cannot_read_other_dot_tasks" 拒绝码在板/工具层依据这一物理事实落判据）。
//   - 派发即订阅（裁决 11）：Worker 终态经反向索引定位订阅看板置 unread，
//     管家消费后转 read；写序与 session_ownership 同一口径：追加 .jsonl Sync →
//     原子替换 .json 折叠表，崩溃截断半行可从账本自愈。
//   - 禁止纯内存订阅（裁决 12）：反向索引 worker_session → (owner, dispatch)
//     直接由磁盘账本折叠派生；hub 冷启动 RecoverInflightDispatches 扫描全部
//     账本，把"仍标 running 但宿主已死"的 Worker 置 interrupted + unread
//     （T-RESUME，通知绝不丢）。

const (
	// DispatchLedgerFile 是派发追加账本（一行一条 TaskDispatch，JSONL）。
	DispatchLedgerFile = "task_dispatch_kv.jsonl"
	// DispatchFoldFile 是原子折叠表（按 DispatchID last-wins）。
	DispatchFoldFile = "task_dispatch_kv.json"
	// DispatchIDPrefix 是派发号前缀（store 自动生成时使用）。
	DispatchIDPrefix = "dsp-"
)

// Worker 状态词表（封闭）。
const (
	WorkerRunning           = "running"
	WorkerDone              = "done"
	WorkerFailed            = "failed"
	WorkerCancelled         = "cancelled"
	WorkerBlockedPermission = "blocked_permission"
	WorkerInterrupted       = "interrupted"
)

// 交付读态词表（封闭）：S13 双路广播的状态机。
const (
	ReadStateNone   = "none"
	ReadStateUnread = "unread"
	ReadStateRead   = "read"
)

// 整单聚合态词表（封闭）。
const (
	AggregateRunning       = "running"
	AggregateReview        = "review"
	AggregateSettled       = "settled"
	AggregatePartialFailed = "partial_failed"
	AggregateCancelled     = "cancelled"
)

// workerStatuses / readStates 是两张封闭词表（判据一处，写入与恢复共用）。
var workerStatuses = map[string]struct{}{
	WorkerRunning: {}, WorkerDone: {}, WorkerFailed: {},
	WorkerCancelled: {}, WorkerBlockedPermission: {}, WorkerInterrupted: {},
}

var readStates = map[string]struct{}{
	ReadStateNone: {}, ReadStateUnread: {}, ReadStateRead: {},
}

// DispatchKey 是 K 锚点：指令来源聊天会话 + 指令消息。
type DispatchKey struct {
	SessionID string `json:"session_id"`
	MessageID string `json:"message_id"`
	EventSeq  uint64 `json:"event_seq,omitempty"`
}

// WorkerAssignment 是 V 里一个 Worker 的执行与交付状态行。
type WorkerAssignment struct {
	WorkerSessionID string `json:"worker_session_id"`
	RoleID          string `json:"role_id,omitempty"`
	// Plugin 是该 Worker 的生效插件名（空输入落账为 default；旧账本缺字段读出按 default）。
	Plugin            string `json:"plugin,omitempty"`
	TargetWorkspaceID string `json:"target_workspace_id,omitempty"`
	WorktreePath      string `json:"worktree_path,omitempty"`
	Status            string `json:"status"`
	DeliveryReadState string `json:"delivery_read_state"`
	// OutputRef 是完工产物的引用锚（worktree 分支 / 产物路径；正文不落账本）。
	OutputRef string    `json:"output_ref,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	SettledAt time.Time `json:"settled_at,omitempty"`
}

// TaskDispatch 是一条派发记录（K → []Workers；账本一整行，last-wins）。
type TaskDispatch struct {
	DispatchID string      `json:"dispatch_id"`
	OwnerDotID string      `json:"owner_dot_id"`
	Key        DispatchKey `json:"key"`
	// InstructionSummary 是 K 指令的人话摘要（看板展示；原文留在聊天会话）。
	InstructionSummary string             `json:"instruction_summary,omitempty"`
	Workers            []WorkerAssignment `json:"workers"`
	BoardReadState     string             `json:"board_read_state"`
	Cancelled          bool               `json:"cancelled,omitempty"`
	UpdatedAt          time.Time          `json:"updated_at,omitempty"`
}

// DispatchLookup 是反向索引命中结果（worker_session → 派发记录 + 命中的行）。
type DispatchLookup struct {
	Dispatch TaskDispatch
	Worker   WorkerAssignment
}

// NewDispatchID 生成一个派发号（dsp-<16 hex>；crypto 随机，进程内不重复）。
func NewDispatchID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return DispatchIDPrefix + hex.EncodeToString([]byte(time.Now().UTC().Format("150405.000000000")))
	}
	return DispatchIDPrefix + hex.EncodeToString(buf)
}

// normalizeDispatch 校验整行：必填齐、词表封闭、Worker 会话号单行内唯一。
func normalizeDispatch(rec TaskDispatch) (TaskDispatch, error) {
	rec.DispatchID = strings.TrimSpace(rec.DispatchID)
	rec.OwnerDotID = strings.TrimSpace(rec.OwnerDotID)
	rec.Key.SessionID = strings.TrimSpace(rec.Key.SessionID)
	rec.Key.MessageID = strings.TrimSpace(rec.Key.MessageID)
	rec.InstructionSummary = strings.TrimSpace(rec.InstructionSummary)
	rec.BoardReadState = strings.TrimSpace(rec.BoardReadState)
	if rec.OwnerDotID == "" {
		return TaskDispatch{}, errors.New("store/dot: dispatch 缺 owner_dot_id")
	}
	if rec.Key.SessionID == "" || rec.Key.MessageID == "" {
		return TaskDispatch{}, errors.New("store/dot: dispatch K 锚点缺 session_id/message_id")
	}
	if len(rec.Workers) == 0 {
		return TaskDispatch{}, errors.New("store/dot: dispatch 必须至少带一个 Worker")
	}
	if rec.DispatchID == "" {
		rec.DispatchID = NewDispatchID()
	}
	if !strings.HasPrefix(rec.DispatchID, DispatchIDPrefix) {
		return TaskDispatch{}, fmt.Errorf("store/dot: dispatch id %q 必须以 %s 开头", rec.DispatchID, DispatchIDPrefix)
	}
	if rec.BoardReadState == "" {
		rec.BoardReadState = ReadStateNone
	} else if _, ok := readStates[rec.BoardReadState]; !ok {
		return TaskDispatch{}, fmt.Errorf("store/dot: board_read_state %q 不在词表内（none|unread|read）", rec.BoardReadState)
	}
	seen := map[string]struct{}{}
	for i := range rec.Workers {
		worker := &rec.Workers[i]
		worker.WorkerSessionID = strings.TrimSpace(worker.WorkerSessionID)
		worker.Plugin = dto.EffectiveWorkerPlugin(worker.Plugin)
		worker.Status = strings.TrimSpace(worker.Status)
		worker.DeliveryReadState = strings.TrimSpace(worker.DeliveryReadState)
		if worker.WorkerSessionID == "" {
			return TaskDispatch{}, errors.New("store/dot: worker 缺 worker_session_id")
		}
		if _, ok := seen[worker.WorkerSessionID]; ok {
			return TaskDispatch{}, fmt.Errorf("store/dot: worker %q 在同单内重复", worker.WorkerSessionID)
		}
		seen[worker.WorkerSessionID] = struct{}{}
		if _, ok := workerStatuses[worker.Status]; !ok {
			return TaskDispatch{}, fmt.Errorf("store/dot: worker status %q 不在词表内（running|done|failed|cancelled|blocked_permission|interrupted）", worker.Status)
		}
		if worker.DeliveryReadState == "" {
			worker.DeliveryReadState = ReadStateNone
		} else if _, ok := readStates[worker.DeliveryReadState]; !ok {
			return TaskDispatch{}, fmt.Errorf("store/dot: delivery_read_state %q 不在词表内（none|unread|read）", worker.DeliveryReadState)
		}
	}
	rec.UpdatedAt = time.Now().UTC()
	return rec, nil
}

// DispatchLedgerPath / DispatchFoldPath 返回 `dots/<owner_dot_id>/` 下的物理路径。
func DispatchLedgerPath(dataRoot, ownerDotID string) string {
	return filepath.Join(dataRoot, storeroot.DotsDirName, strings.TrimSpace(ownerDotID), DispatchLedgerFile)
}

func DispatchFoldPath(dataRoot, ownerDotID string) string {
	return filepath.Join(dataRoot, storeroot.DotsDirName, strings.TrimSpace(ownerDotID), DispatchFoldFile)
}

// AppendDispatch 落一条派发记录（追加账本 + 折叠表 last-wins 原子替换）。
// 同 DispatchID 重复落 = 覆盖更新，不报错。
func (s *Store) AppendDispatch(dataRoot string, rec TaskDispatch) error {
	rec, err := normalizeDispatch(rec)
	if err != nil {
		return err
	}
	path := DispatchFoldPath(dataRoot, rec.OwnerDotID)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()
	if err := appendDispatchLocked(dataRoot, rec); err != nil {
		return err
	}
	return writeDispatchFold(dataRoot, rec.OwnerDotID)
}

// Dispatch 读某 Dot 名下一条派发记录（物理隔离的第一道边界：只能读自己名下）。
func (s *Store) Dispatch(dataRoot, ownerDotID, dispatchID string) (TaskDispatch, bool, error) {
	records, err := s.ListDispatches(dataRoot, ownerDotID)
	if err != nil {
		return TaskDispatch{}, false, err
	}
	for _, rec := range records {
		if rec.DispatchID == strings.TrimSpace(dispatchID) {
			return rec, true, nil
		}
	}
	return TaskDispatch{}, false, nil
}

// ListDispatches 读某 Dot 名下全部派发记录（同 Dot 跨窗口共享直读的唯一读面；
// 读面没有窗口参数——归属 Dot 本体而非聊天窗口，D7 判据的物理实现）。
func (s *Store) ListDispatches(dataRoot, ownerDotID string) ([]TaskDispatch, error) {
	fold, err := readDispatchFold(dataRoot, ownerDotID)
	if err != nil {
		return nil, err
	}
	out := make([]TaskDispatch, 0, len(fold))
	for _, rec := range fold {
		out = append(out, rec)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].DispatchID < out[j].DispatchID
		}
		return out[i].UpdatedAt.Before(out[j].UpdatedAt)
	})
	return out, nil
}

// FindDispatchByWorker 是磁盘反向索引（裁决 12）：扫全部 Dot 账本折叠表，
// worker_session → (owner, dispatch)。订阅关系只在磁盘上，hub 重启不丢。
func (s *Store) FindDispatchByWorker(dataRoot, workerSessionID string) (DispatchLookup, bool, error) {
	workerSessionID = strings.TrimSpace(workerSessionID)
	if workerSessionID == "" {
		return DispatchLookup{}, false, errors.New("store/dot: 反查缺 worker_session_id")
	}
	dotsDir := filepath.Join(dataRoot, storeroot.DotsDirName)
	entries, err := os.ReadDir(dotsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DispatchLookup{}, false, nil
		}
		return DispatchLookup{}, false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), "_") {
			continue
		}
		fold, err := readDispatchFold(dataRoot, entry.Name())
		if err != nil {
			return DispatchLookup{}, false, fmt.Errorf("store/dot: 读 %s 账本: %w", entry.Name(), err)
		}
		for _, rec := range fold {
			for _, worker := range rec.Workers {
				if worker.WorkerSessionID != workerSessionID {
					continue
				}
				return DispatchLookup{Dispatch: rec, Worker: worker}, true, nil
			}
		}
	}
	return DispatchLookup{}, false, nil
}

// SetWorkerTerminal 写一个 Worker 的终态（done|failed|cancelled 之外的合法终态
// 由词表判；blocked_permission/interrupted 也走这里）：状态 + 置 unread（S13
// 双路广播的看板侧）。cancelled 派发拒绝一切后续完工写（S22 防误发）。
func (s *Store) SetWorkerTerminal(dataRoot, ownerDotID, dispatchID, workerSessionID, status, detail, outputRef string) error {
	if _, ok := workerStatuses[status]; !ok {
		return fmt.Errorf("store/dot: worker status %q 不在词表内", status)
	}
	path := DispatchFoldPath(dataRoot, ownerDotID)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()
	fold, err := readDispatchFold(dataRoot, ownerDotID)
	if err != nil {
		return err
	}
	rec, ok := fold[dispatchID]
	if !ok {
		return fmt.Errorf("store/dot: dot %q 名下没有派发 %q", ownerDotID, dispatchID)
	}
	if rec.Cancelled {
		return fmt.Errorf("store/dot: 派发 %q 已刹停（cancelled），不再收完工通知", dispatchID)
	}
	hit := false
	for i := range rec.Workers {
		if rec.Workers[i].WorkerSessionID != workerSessionID {
			continue
		}
		hit = true
		rec.Workers[i].Status = status
		rec.Workers[i].Detail = strings.TrimSpace(detail)
		rec.Workers[i].OutputRef = strings.TrimSpace(outputRef)
		rec.Workers[i].DeliveryReadState = ReadStateUnread
		rec.Workers[i].SettledAt = time.Now().UTC()
	}
	if !hit {
		return fmt.Errorf("store/dot: 派发 %q 里没有 worker %q", dispatchID, workerSessionID)
	}
	rec.BoardReadState = ReadStateUnread
	rec, err = normalizeDispatch(rec)
	if err != nil {
		return err
	}
	if err := appendDispatchLocked(dataRoot, rec); err != nil {
		return err
	}
	return writeDispatchFold(dataRoot, ownerDotID)
}

// MarkWorkerResumed 是提权续跑的唯一写入口（S23）：blocked_permission → running。
func (s *Store) MarkWorkerResumed(dataRoot, ownerDotID, dispatchID, workerSessionID string) error {
	path := DispatchFoldPath(dataRoot, ownerDotID)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()
	fold, err := readDispatchFold(dataRoot, ownerDotID)
	if err != nil {
		return err
	}
	rec, ok := fold[dispatchID]
	if !ok {
		return fmt.Errorf("store/dot: dot %q 名下没有派发 %q", ownerDotID, dispatchID)
	}
	if rec.Cancelled {
		return fmt.Errorf("store/dot: 派发 %q 已刹停，不能续跑", dispatchID)
	}
	hit := false
	for i := range rec.Workers {
		if rec.Workers[i].WorkerSessionID != workerSessionID {
			continue
		}
		if rec.Workers[i].Status != WorkerBlockedPermission {
			return fmt.Errorf("store/dot: worker %q 不在 blocked_permission 态（%s），不能提权续跑", workerSessionID, rec.Workers[i].Status)
		}
		hit = true
		rec.Workers[i].Status = WorkerRunning
		rec.Workers[i].Detail = ""
	}
	if !hit {
		return fmt.Errorf("store/dot: 派发 %q 里没有 worker %q", dispatchID, workerSessionID)
	}
	rec, err = normalizeDispatch(rec)
	if err != nil {
		return err
	}
	if err := appendDispatchLocked(dataRoot, rec); err != nil {
		return err
	}
	return writeDispatchFold(dataRoot, ownerDotID)
}

// MarkDispatchRead 是消费交付的唯一写入口（S13）：单内全部 unread → read，
// 看板态转 read（管家消费汇报或用户看板点阅后调用）。
func (s *Store) MarkDispatchRead(dataRoot, ownerDotID, dispatchID string) error {
	path := DispatchFoldPath(dataRoot, ownerDotID)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()
	fold, err := readDispatchFold(dataRoot, ownerDotID)
	if err != nil {
		return err
	}
	rec, ok := fold[dispatchID]
	if !ok {
		return fmt.Errorf("store/dot: dot %q 名下没有派发 %q", ownerDotID, dispatchID)
	}
	changed := false
	for i := range rec.Workers {
		if rec.Workers[i].DeliveryReadState == ReadStateUnread {
			rec.Workers[i].DeliveryReadState = ReadStateRead
			changed = true
		}
	}
	if !changed && rec.BoardReadState == ReadStateRead {
		return nil
	}
	rec.BoardReadState = ReadStateRead
	rec, err = normalizeDispatch(rec)
	if err != nil {
		return err
	}
	if err := appendDispatchLocked(dataRoot, rec); err != nil {
		return err
	}
	return writeDispatchFold(dataRoot, ownerDotID)
}

// CancelledActiveWorkers 返回刹停前仍在途的 Worker 快照（hub 据此级联中断）。
func CancelledActiveWorkers(rec TaskDispatch) []WorkerAssignment {
	active := make([]WorkerAssignment, 0, len(rec.Workers))
	for _, worker := range rec.Workers {
		switch worker.Status {
		case WorkerRunning, WorkerBlockedPermission:
			active = append(active, worker)
		}
	}
	return active
}

// MarkDispatchCancelledAndRead 是级联刹停的账本落点（S22）：全部在途 Worker 置
// cancelled、交付态与看板态转 read（不再误发完工通知）。返回刹停前的在途快照。
func (s *Store) MarkDispatchCancelledAndRead(dataRoot, ownerDotID, dispatchID string) ([]WorkerAssignment, error) {
	path := DispatchFoldPath(dataRoot, ownerDotID)
	mu := s.lock(path)
	mu.Lock()
	defer mu.Unlock()
	fold, err := readDispatchFold(dataRoot, ownerDotID)
	if err != nil {
		return nil, err
	}
	rec, ok := fold[dispatchID]
	if !ok {
		return nil, fmt.Errorf("store/dot: dot %q 名下没有派发 %q", ownerDotID, dispatchID)
	}
	if rec.Cancelled {
		return CancelledActiveWorkers(rec), nil // 幂等：已刹停直接返回空快照
	}
	active := CancelledActiveWorkers(rec)
	for i := range rec.Workers {
		switch rec.Workers[i].Status {
		case WorkerRunning, WorkerBlockedPermission:
			rec.Workers[i].Status = WorkerCancelled
			rec.Workers[i].DeliveryReadState = ReadStateRead
			rec.Workers[i].SettledAt = time.Now().UTC()
		case WorkerDone, WorkerFailed, WorkerInterrupted:
			// 已终态的保持原状，但未读的交付一并转 read（刹车后看板归零静默）。
			if rec.Workers[i].DeliveryReadState == ReadStateUnread {
				rec.Workers[i].DeliveryReadState = ReadStateRead
			}
		}
	}
	rec.Cancelled = true
	rec.BoardReadState = ReadStateRead
	rec, err = normalizeDispatch(rec)
	if err != nil {
		return nil, err
	}
	if err := appendDispatchLocked(dataRoot, rec); err != nil {
		return nil, err
	}
	return active, writeDispatchFold(dataRoot, ownerDotID)
}

// RecoverInflightDispatches 是 T-RESUME 自愈（裁决 12/S21）：扫全部 Dot 账本，
// 把仍标 running 但宿主已死（isAlive 返回 false）的 Worker 置 interrupted +
// unread；存活的与已终态的不动。返回被标记的 Worker 会话号（hub 据此广播）。
// 幂等：interrupted 行再次扫描不再命中。
func (s *Store) RecoverInflightDispatches(dataRoot string, isAlive func(workerSessionID string) bool) ([]string, error) {
	if isAlive == nil {
		return nil, errors.New("store/dot: T-RESUME 缺存活探针")
	}
	dotsDir := filepath.Join(dataRoot, storeroot.DotsDirName)
	entries, err := os.ReadDir(dotsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}
	marked := make([]string, 0, 4)
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), "_") {
			continue
		}
		owner := entry.Name()
		fold, err := readDispatchFold(dataRoot, owner)
		if err != nil {
			return nil, fmt.Errorf("store/dot: 读 %s 账本: %w", owner, err)
		}
		for _, rec := range fold {
			if rec.Cancelled {
				continue
			}
			changed := false
			for i := range rec.Workers {
				if rec.Workers[i].Status != WorkerRunning || isAlive(rec.Workers[i].WorkerSessionID) {
					continue
				}
				rec.Workers[i].Status = WorkerInterrupted
				rec.Workers[i].DeliveryReadState = ReadStateUnread
				rec.Workers[i].Detail = "hub 重启时宿主已退出（T-RESUME 自愈）"
				rec.Workers[i].SettledAt = time.Now().UTC()
				changed = true
				marked = append(marked, rec.Workers[i].WorkerSessionID)
			}
			if !changed {
				continue
			}
			rec.BoardReadState = ReadStateUnread
			rec, err = normalizeDispatch(rec)
			if err != nil {
				return nil, err
			}
			path := DispatchFoldPath(dataRoot, owner)
			mu := s.lock(path)
			mu.Lock()
			if err := appendDispatchLocked(dataRoot, rec); err != nil {
				mu.Unlock()
				return nil, err
			}
			if err := writeDispatchFold(dataRoot, owner); err != nil {
				mu.Unlock()
				return nil, err
			}
			mu.Unlock()
		}
	}
	return marked, nil
}

// DeriveAggregateState 是整单聚合态的唯一判据（读面投影与存储内部共用）：
// cancelled > 有在途（running/blocked）→ running > 有未读交付或权限待批 → review
// > 全终态有失败/中断 → partial_failed > 齐套 → settled。
func DeriveAggregateState(rec TaskDispatch) string {
	if rec.Cancelled {
		return AggregateCancelled
	}
	running, unread, failed := 0, 0, 0
	for _, worker := range rec.Workers {
		switch worker.Status {
		case WorkerRunning, WorkerBlockedPermission:
			running++
		}
		if worker.DeliveryReadState == ReadStateUnread {
			unread++
		}
		if worker.Status == WorkerFailed || worker.Status == WorkerInterrupted {
			failed++
		}
	}
	if running > 0 {
		return AggregateRunning
	}
	if unread > 0 {
		return AggregateReview
	}
	if failed > 0 {
		return AggregatePartialFailed
	}
	return AggregateSettled
}

// UnreadCount 是看板未读交付数（S13 前端徽标的判据源）。
func UnreadCount(rec TaskDispatch) int {
	count := 0
	for _, worker := range rec.Workers {
		if worker.DeliveryReadState == ReadStateUnread {
			count++
		}
	}
	return count
}

// appendDispatchLocked 追加一行账本（调用方持路径锁）。
func appendDispatchLocked(dataRoot string, rec TaskDispatch) error {
	path := DispatchLedgerPath(dataRoot, rec.OwnerDotID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(append(line, '\n')); err != nil {
		return err
	}
	return file.Sync()
}

// writeDispatchFold 从账本重建折叠表并原子替换（调用方持锁）。
func writeDispatchFold(dataRoot, ownerDotID string) error {
	fold, err := readDispatchFold(dataRoot, ownerDotID)
	if err != nil {
		return err
	}
	list := make([]TaskDispatch, 0, len(fold))
	for _, rec := range fold {
		list = append(list, rec)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].DispatchID < list[j].DispatchID })
	payload, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return storeroot.WriteAtomic(DispatchFoldPath(dataRoot, ownerDotID), payload, 0o600)
}

// readDispatchFold 读账本并折叠（末尾半行 = 崩溃残尾，跳过；中间行坏显式报错）。
func readDispatchFold(dataRoot, ownerDotID string) (map[string]TaskDispatch, error) {
	data, err := os.ReadFile(DispatchLedgerPath(dataRoot, ownerDotID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]TaskDispatch{}, nil
		}
		return nil, err
	}
	fold := map[string]TaskDispatch{}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	for index, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec TaskDispatch
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			if index == len(lines)-1 {
				break
			}
			return nil, fmt.Errorf("store/dot: decode dispatch row: %w", err)
		}
		// 旧账本行没有 plugin 字段：读面按共享 helper 落到 default（不失败、不回退别名）。
		for i := range rec.Workers {
			rec.Workers[i].Plugin = dto.EffectiveWorkerPlugin(rec.Workers[i].Plugin)
		}
		fold[rec.DispatchID] = rec
	}
	return fold, nil
}
