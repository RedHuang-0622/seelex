package conversation

import (
	"context"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"strings"

	"github.com/RedHuang-0622/seelex/application/prompt"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/react"
	task_context "github.com/RedHuang-0622/seelex/kernel/task"
)

// TurnUnit is the SessionUnit surface used by turn start.
type TurnUnit interface {
	ChatStateUnit
	SetCancel(context.CancelFunc)
	SetStream(sessioncase.VisibleOutputSink)
}

// PromotionUnit extends TurnUnit with pending queue access.
type PromotionUnit interface {
	TurnUnit
	PendingRequests() []sessioncase.QueuedRequest
	SetRequests([]sessioncase.QueuedRequest)
	// QueueHeld 报告队列被急停暂停：暂停时回合收尾**不得**提升 pending。
	QueueHeld() bool
}

// TurnStatePort supplies request and ChatState operations.
type TurnStatePort interface {
	BeginLocked(ChatStateUnit, string)
	FinishLocked(ChatStateUnit)
	ProjectQueueLocked(QueueProjectionUnit) ([]string, int)
	QueuedRequests([]sessioncase.QueuedRequest) []Request
	Combine([]Request) Request
}

// TurnProcessDeps supplies task, request identity and busy/idle callbacks.
type TurnProcessDeps struct {
	Tasks          *task_context.Coordinator
	TurnState      TurnStatePort
	NextRequestID  func() string
	EffortFor      func(sessionID string) string
	FallbackBudget func(effort string) prompt.ReActBudget
	MarkBusy       func()
	MarkIdle       func()
	AnyChatRunning func() bool
	SetSessionChat func(sessionID string, chat model.ChatState)
	// EnsureToolsetSentinel runs before the user event so the append-only
	// declaration lands at the correct wire position.
	EnsureToolsetSentinel func(sessionID string)
}

// StartOptions controls task-progress ordering.
type StartOptions struct {
	MarkBusy                 bool
	TaskProgressBeforeMirror bool
	TaskProgressAfterMirror  bool
}

// Promotion is one promoted queued batch.
type Promotion struct {
	Promoted  bool
	Context   context.Context
	RequestID string
	Request   Request
	UserEvent model.TranscriptEvent
}

// TurnProcessApplication owns the start-side transaction.
type TurnProcessApplication struct {
	deps TurnProcessDeps
}

// NewTurnProcess constructs the turn-process application.
func NewTurnProcess(deps TurnProcessDeps) *TurnProcessApplication {
	return &TurnProcessApplication{deps: deps}
}

// BeginLocked starts one turn under the caller's view lock.
func (application *TurnProcessApplication) BeginLocked(
	parent context.Context,
	sessionID string,
	unit TurnUnit,
	request Request,
	options StartOptions,
) (context.Context, string, model.TranscriptEvent) {
	return application.BeginWithRequestIDLocked(parent, sessionID, unit, request, options, "")
}

// BeginWithRequestIDLocked starts a turn with a caller-owned request ID. The
// host direct path uses the hub turn_id so snapshots, events and persistence all
// share one identity.
func (application *TurnProcessApplication) BeginWithRequestIDLocked(
	parent context.Context,
	sessionID string,
	unit TurnUnit,
	request Request,
	options StartOptions,
	requestID string,
) (context.Context, string, model.TranscriptEvent) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		requestID = application.deps.NextRequestID()
	}
	// 新回合只清"用户按过停止"：goal 的 ⏸ 暂停位**不清**——2026-12-03 用户裁决，
	// 暂停只能由 goal 的“继续/恢复”清除；用户发消息只跑这一句，不等于恢复自动续跑。
	// 续跑账同样不清（跨回合的幂等/计数事实）。docs/arch/goal-auto-continue.md §2.8.4。
	application.deps.Tasks.ClearStopIntentFor(sessionID)
	effort := application.deps.EffortFor(sessionID)
	budget := request.Budget
	if budget.MaxToolRounds <= 0 && budget.MaxToolCalls <= 0 {
		budget = application.deps.FallbackBudget(effort)
	}
	turnContext, cancel := context.WithCancel(parent)
	unit.SetCancel(cancel)
	application.deps.Tasks.StartReActBudgetForLocked(sessionID, requestID, budget)
	previousTask := application.deps.Tasks.CurrentTaskExecutionFor(sessionID)
	previousCheckpoint := model.TaskCheckpoint{}
	if previousTask != nil && task_context.IsContinuableStatus(previousTask.Status) {
		previousCheckpoint = application.deps.Tasks.BuildTaskCheckpointLocked(previousTask)
	}
	taskState := application.deps.Tasks.BeginTaskFor(
		sessionID, requestID, request.DisplayInput, effort, previousTask, previousCheckpoint,
	)
	application.deps.Tasks.ActivateTaskSkillsLocked(taskState, request.Skills)
	if application.deps.EnsureToolsetSentinel != nil {
		application.deps.EnsureToolsetSentinel(sessionID)
	}
	// 发言者归属（v30 M2 尾巴）：Dot 渠道上下文在 ctx（host.deliver 边界注入）
	// 时，人类发送者的展示名随行落盘——共享会话的视角投影据此给人类行带
	// [发言人: X] 标注。缺席 = RoleNameUser（旧行为逐字不变）。
	sender := ""
	if dot := contracthub.TurnDotContextFromContext(parent); dot != nil {
		sender = strings.TrimSpace(dot.SenderName)
	}
	if sender == "" {
		sender = model.RoleNameUser
	}
	userEvent := application.deps.Tasks.AppendTranscriptEventLocked(model.TranscriptEvent{
		TaskID: requestID, Role: "user", RoleName: sender, Content: request.DisplayInput,
		ClientMsgIDs: append([]string(nil), request.ClientMsgIDs...),
		// 图片/文档随这条 user 行落盘：它们是这句话的一部分（用户发了"这句 +
		// 这些附件"），冷恢复/回读据此才能把它们重新摆在用户消息下面。
		Images:    request.Images,
		Documents: request.Documents,
	})
	unit.SetStream(chat.NewVisibleOutputStream(requestID))
	if options.MarkBusy {
		application.deps.MarkBusy()
	}
	application.deps.TurnState.BeginLocked(unit, requestID)
	if options.TaskProgressBeforeMirror {
		application.deps.Tasks.SetTaskStateLocked(requestID, model.TurnProgressing, "Task is in progress.")
	}
	application.deps.SetSessionChat(sessionID, unit.ChatState())
	if options.TaskProgressAfterMirror {
		application.deps.Tasks.SetTaskStateLocked(requestID, model.TurnProgressing, "Task is in progress.")
	}
	return turnContext, requestID, userEvent
}

// PromoteLocked is the single queue decision point after persistence.
//
// 急停的"队列暂停"判据也**只在这里**：queueHeld 为真时，本轮结束就只
// Finish/Idle，pending 原样留着、不进下一轮（第二次停止才丢弃队列）。顺序上
// 暂停位必须先于取消本轮写入——反过来会在轮边界把 pending 提升成"继续跑"。
func (application *TurnProcessApplication) PromoteLocked(sessionID string, unit PromotionUnit) Promotion {
	pending := application.deps.TurnState.QueuedRequests(unit.PendingRequests())
	if len(pending) == 0 || unit.QueueHeld() {
		application.deps.TurnState.FinishLocked(unit)
		unit.SetCancel(nil)
		if !application.deps.AnyChatRunning() {
			application.deps.MarkIdle()
		}
		return Promotion{}
	}

	request := application.deps.TurnState.Combine(pending)
	unit.SetRequests(nil)
	application.deps.TurnState.ProjectQueueLocked(unit)
	turnContext, requestID, userEvent := application.BeginLocked(
		context.Background(), sessionID, unit, request, StartOptions{
			TaskProgressBeforeMirror: true,
		},
	)
	return Promotion{
		Promoted: true, Context: turnContext, RequestID: requestID,
		Request: request, UserEvent: userEvent,
	}
}
