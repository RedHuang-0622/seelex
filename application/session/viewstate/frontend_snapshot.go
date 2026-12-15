package view_state

import (
	"encoding/json"
	"errors"
	"time"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// snapshotEnrichBudget 是快照收尾阶段（会话注解、看板读面）的预算。
//
// 为什么要有：`view.ViewMu` 是进程级读锁，GUI 的每一次读面都要拿它。
// 旧实现在持锁时调 Annotate 与 Boards——前者读 transcript，后者等 board actor
// 的邮箱；任一慢下来（长流、锁竞争、actor 排队）就把**整个会话进程的读面**
// 一起挂住。现在这两步挪到锁外并各自有预算，超时返回降级快照。
//
// 取值 800ms：小于 host.invoke 的读面预算（2s，见 boot/sessiondapp 的预算表），
// 保证快照整体仍能在收件循环预算内回一条结果，而不是先被 HOST_TIMEOUT 切断。
const snapshotEnrichBudget = 800 * time.Millisecond

// SnapshotDeps supplies the application-owned enrichment that is not part of
// the raw view projection.
//
// 锁纪律：以 Locked 结尾的依赖（Status / ProjectDraftWorkspace / WithLiveRows /
// EnrichRows）必须由 Snapshot 在 ViewMu 读锁内调用；Annotate 与 Boards 在锁外
// 调用（它们可能做 IO / 等 actor，不能押住进程级视图锁）。
type SnapshotDeps struct {
	Status                func(string) protocol.SessionStatus
	DraftRow              func() *protocol.SessionInfo
	Annotate              func(string, []protocol.Message, bool) []protocol.Message
	LatestTranscriptSeq   func(string) uint64
	ProjectDraftWorkspace func(*protocol.Snapshot)
	WithLiveRows          func([]protocol.SessionInfo) []protocol.SessionInfo
	EnrichRows            func([]protocol.SessionInfo) []protocol.SessionInfo
	Boards                func(string) []protocol.BoardSnapshot
}

// SnapshotApplication owns the frontend snapshot composition. The raw snapshot
// and all message/revision mutation remain in Coordinator.
type SnapshotApplication struct {
	view        *Coordinator
	deps        SnapshotDeps
	toolResults *ToolResultBudgetApplication
	// enrichBudget 是收尾阶段预算（零值取 snapshotEnrichBudget；测试可注入短预算）。
	enrichBudget time.Duration
}

func NewSnapshotApplication(view *Coordinator, deps SnapshotDeps) *SnapshotApplication {
	return &SnapshotApplication{view: view, deps: deps}
}

// BindToolResultBudget installs the visible tool-result boundary owner.
func (application *SnapshotApplication) BindToolResultBudget(budget *ToolResultBudgetApplication) {
	application.toolResults = budget
}

// ToolResultBudget returns the visible tool-result boundary owner.
func (application *SnapshotApplication) ToolResultBudget() *ToolResultBudgetApplication {
	return application.toolResults
}

func (application *SnapshotApplication) budget() time.Duration {
	if application.enrichBudget > 0 {
		return application.enrichBudget
	}
	return snapshotEnrichBudget
}

// Snapshot returns a deep-copied projection with session status, the retained
// draft row, conversation annotations and directory enrichment applied.
//
// 锁边界（2026-12 读面挂死）：锁内只做"从视图事实派生的内存投影"；可能做 IO
// 或等待 board actor 的 Annotate / Boards 放到锁外，并带预算——超时返回降级快照
// （board/todo 留空 + degraded 标记），不让一个慢阶段把 ViewMu 连同 GUI 读面
// 一起挂住。
//
// 返回 error（D21）：视图没装配（`application == nil || view == nil`）时旧实现
// **静默返回零值快照**——前端收到一份"空会话"并把它当成真事实画出来（C10 禁止的
// "边缘失败不说"）。现在这条失败是显式的，调用方要么上报，要么在确实没有上报口
// 的位置留痕后退化成空壳。
var errSnapshotUnavailable = errors.New("viewstate: snapshot needs the view coordinator")

func (application *SnapshotApplication) Snapshot() (protocol.Snapshot, error) {
	if application == nil || application.view == nil {
		return protocol.Snapshot{}, errSnapshotUnavailable
	}
	snapshot := application.view.SnapshotView()
	application.projectLocked(&snapshot)
	snapshot.Conversation = application.annotateConversation(
		snapshot.Session.ID, snapshot.Conversation, snapshot.Chat.Running,
	)
	// Annotation is allowed to build its result from typed nils. Keep the
	// frontend wire contract at this composition boundary: an empty session
	// (draft, new, or restoring shell) must serialize as [] rather than null.
	if snapshot.Conversation == nil {
		snapshot.Conversation = []protocol.Message{}
	}
	snapshot.Runtime.Boards = application.boardSnapshots(snapshot.Session.ID)
	return snapshot, nil
}

// RuntimeView 返回 revision 与 runtime 投影（含 board 快照），不深拷贝会话
// 正文与目录行、不跑注释阶段。live 事件发布只有 revision/runtime 时用它替代
// 整份 Snapshot（P1-3 只读投影复用）；与 Snapshot 的 Runtime/Revision 值同源。
func (application *SnapshotApplication) RuntimeView() (uint64, protocol.RuntimeState, error) {
	if application == nil || application.view == nil {
		return 0, protocol.RuntimeState{}, errSnapshotUnavailable
	}
	view := application.view
	view.ViewMu.RLock()
	revision := view.Snapshot.Revision
	sessionID := view.Snapshot.Session.ID
	runtime := protocol.CloneRuntimeState(view.Snapshot.Runtime)
	view.ViewMu.RUnlock()
	runtime.Boards = application.boardSnapshots(sessionID)
	return revision, runtime, nil
}

// projectLocked 是锁内的内存投影：只调用要求 ViewMu 的 *Locked 依赖。
func (application *SnapshotApplication) projectLocked(snapshot *protocol.Snapshot) {
	application.view.ViewMu.RLock()
	defer application.view.ViewMu.RUnlock()

	if snapshot.Session.Draft {
		snapshot.Session.Status = protocol.SessionStatusDraft
	} else if application.deps.Status != nil {
		snapshot.Session.Status = application.deps.Status(snapshot.Session.ID)
	}

	if application.deps.DraftRow != nil {
		if draft := application.deps.DraftRow(); draft != nil && draft.ID != "" {
			alreadyListed := false
			for _, item := range snapshot.Sessions {
				if item.ID == draft.ID {
					alreadyListed = true
					break
				}
			}
			if !alreadyListed {
				row := *draft
				snapshot.Sessions = append([]protocol.SessionInfo{row}, snapshot.Sessions...)
			}
		}
	}

	if application.deps.LatestTranscriptSeq != nil {
		snapshot.ConversationRevision = application.deps.LatestTranscriptSeq(snapshot.Session.ID)
	}
	if application.deps.ProjectDraftWorkspace != nil {
		application.deps.ProjectDraftWorkspace(snapshot)
	}
	if application.deps.WithLiveRows != nil {
		snapshot.Sessions = application.deps.WithLiveRows(snapshot.Sessions)
	}
	if application.deps.EnrichRows != nil {
		snapshot.Sessions = application.deps.EnrichRows(snapshot.Sessions)
	}
}

// annotateConversation 在锁外跑注解；超时返回未注解的原始消息（降级），
// 不把会话读面挂在 transcript 读取上。
func (application *SnapshotApplication) annotateConversation(
	sessionID string,
	messages []protocol.Message,
	running bool,
) []protocol.Message {
	if application.deps.Annotate == nil {
		return messages
	}
	// 交给锁外 goroutine 的是一份浅拷贝：注解超时后它再改自己的入参，
	// 也不会碰到已经返回给调用方的快照切片（迟到结果零影响）。
	input := append([]protocol.Message(nil), messages...)
	annotated, ok := runSnapshotStage(application.budget(), func() []protocol.Message {
		return application.deps.Annotate(sessionID, input, running)
	})
	if !ok {
		return messages
	}
	return annotated
}

// boardSnapshots 在锁外读看板；超时/失败返回降级快照。
func (application *SnapshotApplication) boardSnapshots(sessionID string) []protocol.BoardSnapshot {
	if application.deps.Boards == nil {
		return nil
	}
	boards, ok := runSnapshotStage(application.budget(), func() []protocol.BoardSnapshot {
		return application.deps.Boards(sessionID)
	})
	// 空集合 = 看板不可用：生产实现成功时总会给四张域看板（允许行空），
	// 所以 nil/空 只可能是 actor 忙、runtime 未装配或阶段失败——如实降级。
	if !ok || (len(boards) == 0 && sessionID != "") {
		return degradedBoardSnapshots(sessionID, "board snapshot stage unavailable")
	}
	return protocol.CloneBoardSnapshots(boards)
}

// degradedBoardSnapshots 用**现有可选 wire 字段**表达降级：todo 看板留空行，
// payload 带 degraded/reason。不新增前端字段、不改 contract 的 wire 形状——
// 旧前端读不到 payload 时看到的就是"看板为空"，与今天 board 未装配的表现一致。
func degradedBoardSnapshots(sessionID, reason string) []protocol.BoardSnapshot {
	payload, err := json.Marshal(map[string]any{"degraded": true, "reason": reason})
	if err != nil {
		payload = nil
	}
	return []protocol.BoardSnapshot{{
		SessionID: sessionID,
		Board:     protocol.BoardTodo,
		Payload:   payload,
	}}
}

// runSnapshotStage 是快照收尾阶段的唯一"预算判定"：跑 stage，最多等 budget。
//
// stage 在自己的 goroutine 里跑；超时直接返回 zero/false，迟到结果写进 1 格
// 缓冲通道后被丢弃（不会写回已返回的降级快照）。goroutine 的退出路径由 stage
// 自身的上限保证（Annotate 是内存遍历；Boards 经 board actor 的带预算 Send，
// 见 application/execution/board/foundation）。
func runSnapshotStage[T any](budget time.Duration, stage func() T) (T, bool) {
	done := make(chan T, 1)
	go func() { done <- stage() }()
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case value := <-done:
		return value, true
	case <-timer.C:
		var zero T
		return zero, false
	}
}
