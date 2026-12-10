// Package conversation owns queue editing and chat-state application use
// cases. SessionUnit remains the authoritative state owner.
package conversation

import (
	"errors"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/application/prompt"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	switching "github.com/RedHuang-0622/seelex/kernel/sessionpolicy"
)

// QueueUnit is the minimal SessionUnit surface used by queue edits.
type QueueUnit interface {
	Enqueue(sessioncase.QueuedRequest)
	PendingRequests() []sessioncase.QueuedRequest
	SetRequests([]sessioncase.QueuedRequest)
	QueueProjection() ([]string, int)
	RecallRequest(index int) (sessioncase.QueuedRequest, bool)
	ReorderRequests(from, to int) bool
	ChatState() model.ChatState
	UpdateChat(func(*model.ChatState), *sessioncase.View)
}

// QueueProjectionUnit is the narrower queue projection surface.
type QueueProjectionUnit interface {
	QueueProjection() ([]string, int)
	UpdateChat(func(*model.ChatState), *sessioncase.View)
}

// QueueProjectionPort projects queue state into ChatState.
type QueueProjectionPort interface {
	ProjectQueueLocked(QueueProjectionUnit) ([]string, int)
}

// QueueRequestPort restores and combines accepted request payloads.
type QueueRequestPort interface {
	QueuedRequests([]sessioncase.QueuedRequest) []Request
	Combine([]Request) Request
}

// QueueDeps supplies view lock, lifecycle and publication callbacks.
type QueueDeps struct {
	ViewMu           *sync.RWMutex
	Lifecycle        func() (closed, draining bool)
	ResolveUnit      func(sessionID string) (resolvedID string, unit QueueUnit, err error)
	IsActive         func(sessionID string) bool
	MirrorChatState  func(sessionID string, chat model.ChatState)
	BumpRevision     func() uint64
	PublishSnapshot  func(revision uint64, sessionID string)
	PublishChatState func(sessionID string)
	DurableEnqueue   func(sessionID, input string, clientMsgIDs []string) error
	// DurableRecall / DurableReorder 把队列编辑同步落盘。内存队列仍是权威，
	// durable 只是崩溃兜底：写失败不回滚内存，只记诊断。
	DurableRecall  func(sessionID string, clientMsgIDs []string) error
	DurableReorder func(sessionID string, orderedClientMsgIDs []string) error
	Debug          func(format string, args ...any)
	NewRequest     func(input string, layers []prompt.PromptLayer) Request
	SessionUnit    func(sessionID string) QueueUnit
	TurnState      QueueProjectionPort
	Requests       QueueRequestPort
	DrainingError  error
}

// QueueApplication owns queue edit orchestration.
type QueueApplication struct {
	deps QueueDeps
}

// NewQueue constructs the queue application.
func NewQueue(deps QueueDeps) *QueueApplication {
	return &QueueApplication{deps: deps}
}

// ReorderQueuedInput moves one queued input between projection indexes.
func (application *QueueApplication) ReorderQueuedInput(sessionID string, from, to int) error {
	if application == nil {
		return errors.New("application is not available")
	}
	application.deps.ViewMu.Lock()
	if err := application.guardLocked(); err != nil {
		application.deps.ViewMu.Unlock()
		return err
	}
	resolvedID, unit, err := application.deps.ResolveUnit(sessionID)
	if err != nil {
		application.deps.ViewMu.Unlock()
		return err
	}
	if !unit.ReorderRequests(from, to) {
		application.deps.ViewMu.Unlock()
		return switching.ReorderIndexError(from, to)
	}
	// 顺序在锁内取：内存队列是权威，durable 镜像按同一顺序落盘。
	ordered := orderedClientMsgIDs(unit.PendingRequests())
	application.applyEditLocked(resolvedID, unit)
	application.mirrorReorder(resolvedID, ordered)
	return nil
}

// RecallQueuedInput removes one queued input and returns its text.
func (application *QueueApplication) RecallQueuedInput(sessionID string, index int) (string, error) {
	if application == nil {
		return "", errors.New("application is not available")
	}
	application.deps.ViewMu.Lock()
	if err := application.guardLocked(); err != nil {
		application.deps.ViewMu.Unlock()
		return "", err
	}
	resolvedID, unit, err := application.deps.ResolveUnit(sessionID)
	if err != nil {
		application.deps.ViewMu.Unlock()
		return "", err
	}
	request, ok := unit.RecallRequest(index)
	if !ok {
		application.deps.ViewMu.Unlock()
		return "", switching.RecallIndexError(index)
	}
	recalledIDs := append([]string(nil), request.ClientMsgIDs...)
	application.applyEditLocked(resolvedID, unit)
	application.mirrorRecall(resolvedID, recalledIDs)
	return request.DisplayInput, nil
}

// EnqueueLocked projects one accepted request into the session queue. The
// caller holds the view transition lock.
func (application *QueueApplication) EnqueueLocked(sessionID string, unit QueueUnit, request Request, active bool) uint64 {
	unit.Enqueue(sessioncase.QueuedRequest{
		DisplayInput: request.DisplayInput,
		ClientMsgIDs: append([]string(nil), request.ClientMsgIDs...),
		Payload:      request,
	})
	application.deps.TurnState.ProjectQueueLocked(unit)
	application.deps.MirrorChatState(sessionID, unit.ChatState())
	if !active {
		return 0
	}
	return application.deps.BumpRevision()
}

// AfterEnqueue publishes the in-memory queue projection and mirrors it to the
// durable crash-recovery queue. Durable failures never roll back the
// authoritative in-memory queue.
func (application *QueueApplication) AfterEnqueue(sessionID string, revision uint64, request Request) {
	application.deps.PublishSnapshot(revision, sessionID)
	application.deps.PublishChatState(sessionID)
	if application.deps.DurableEnqueue == nil {
		return
	}
	if err := application.deps.DurableEnqueue(sessionID, request.DisplayInput, request.ClientMsgIDs); err != nil && application.deps.Debug != nil {
		application.deps.Debug("durable queue enqueue session=%s err=%v", sessionID, err)
	}
}

// DrainLocked merges recovered pending rows with the current request. The
// caller holds the view transition lock.
func (application *QueueApplication) DrainLocked(unit QueueUnit, request Request) (Request, bool) {
	pending := application.deps.Requests.QueuedRequests(unit.PendingRequests())
	if len(pending) == 0 {
		return request, false
	}
	unit.SetRequests(nil)
	application.deps.TurnState.ProjectQueueLocked(unit)
	return application.deps.Requests.Combine(append(pending, request)), true
}

// StopOutcome 是一次急停对会话队列做了什么（两阶段判据的唯一产物）。
type StopOutcome struct {
	// Held 表示这是第一次停止：队列被暂停，pending 原样保留，回合收尾
	// 不再把它提升成下一轮。
	Held bool
	// Dropped 表示这是第二次停止（或明确要求清空）：pending 已丢弃。
	Dropped bool
	// Pending 是判定时队列里的待发条数（给回执与日志用）。
	Pending int
}

// StopQueueLocked 是急停"队列半段"的唯一实现：**调用方须持 ViewMu**。
//
// 两阶段判据（2026-12-03 急停语义重构）：
//  1. 队列未被暂停 → 置 hold，pending 原样留着：在飞回合照常停，但回合收尾
//     不得把队列提升成下一轮（用户第一次按停止只想要"先停下来"）；
//  2. 队列已被暂停（或 clearQueue 明确要求）→ 丢弃 pending，hold 保持：
//     第二次按停止才是"连队列一起扔"。
//
// 两种阶段都置会话 paused 位：暂停是**可读事实**，释放面据此把会话当忙，
// 不被 LRU 淘汰（保留上下文与进程）。位只由开新回合（用户显式提交）清除。
//
// 返回值 (outcome, revision)：revision 非零表示可见投影变了，调用方在释放
// ViewMu 之后调 AfterStop 发布。
func (application *QueueApplication) StopQueueLocked(
	sessionID string,
	unit *sessioncase.SessionUnit,
	clearQueue bool,
) (StopOutcome, uint64) {
	if application == nil || unit == nil {
		return StopOutcome{}, 0
	}
	pending := len(unit.PendingRequests())
	running := unit.ChatState().Running
	held := unit.QueueHeld()
	outcome := StopOutcome{Pending: pending}
	projectionChanged := false
	if clearQueue || held {
		// 第二次停止（或明确要求清空）：丢弃待发输入，暂停位保持。
		// 队列本来就空时什么也不做——"没有可丢的东西"不是一次停止动作。
		if pending > 0 {
			unit.SetRequests(nil)
			projectionChanged = true
			outcome.Dropped = true
		}
		if held || outcome.Dropped {
			unit.SetQueueHeld(true)
			unit.SetPaused(true)
		}
	} else if running || pending > 0 {
		// 第一次停止：队列暂停（pending 原样保留，回合收尾不再提升）。
		unit.SetQueueHeld(true)
		unit.SetPaused(true)
		outcome.Held = true
	}
	if projectionChanged {
		application.deps.TurnState.ProjectQueueLocked(unit)
	}
	revision := uint64(0)
	if projectionChanged && application.deps.IsActive(sessionID) {
		application.deps.MirrorChatState(sessionID, unit.ChatState())
		revision = application.deps.BumpRevision()
	}
	return outcome, revision
}

// AfterStop 在调用方释放 ViewMu 之后发布急停带来的可见投影变化。
// 只有"丢弃"会改变队列投影；第一次停止的 hold 位不是可见状态。
func (application *QueueApplication) AfterStop(sessionID string, revision uint64, outcome StopOutcome) {
	if application == nil || !outcome.Dropped {
		return
	}
	application.deps.PublishSnapshot(revision, sessionID)
	application.deps.PublishChatState(sessionID)
}

// RecoverInputs projects durable "sent but unconfirmed" rows back into the
// in-memory queue without starting a turn.
func (application *QueueApplication) RecoverInputs(
	sessionID string,
	resent []dto.QueueItem,
	layers []prompt.PromptLayer,
) {
	if len(resent) == 0 {
		return
	}
	application.deps.ViewMu.Lock()
	unit := application.deps.SessionUnit(sessionID)
	if unit == nil {
		application.deps.ViewMu.Unlock()
		return
	}
	enqueued := 0
	for _, item := range resent {
		content := strings.TrimSpace(item.Content)
		if content == "" {
			continue
		}
		// 身份随行：落盘行带的 client_msg_id 幂等键原样挂回请求。旧数据无身份
		// 时 WithClientMsgIDs 收到空切片 = no-op，读端退化为现状（前端一对一
		// 正文认领），不在这里造第二判据。
		unit.Enqueue(sessioncase.QueuedRequest{
			DisplayInput: content,
			ClientMsgIDs: append([]string(nil), item.ClientMsgIDs...),
			Payload:      application.deps.NewRequest(content, layers).WithClientMsgIDs(item.ClientMsgIDs...),
		})
		enqueued++
	}
	if enqueued == 0 {
		application.deps.ViewMu.Unlock()
		return
	}
	application.deps.TurnState.ProjectQueueLocked(unit)
	revision := uint64(0)
	if application.deps.IsActive(sessionID) {
		application.deps.MirrorChatState(sessionID, unit.ChatState())
		revision = application.deps.BumpRevision()
	}
	application.deps.ViewMu.Unlock()
	application.deps.PublishSnapshot(revision, sessionID)
	application.deps.PublishChatState(sessionID)
}

func (application *QueueApplication) guardLocked() error {
	if application == nil || application.deps.ViewMu == nil || application.deps.Lifecycle == nil || application.deps.ResolveUnit == nil {
		return errors.New("application is not available")
	}
	closed, draining := application.deps.Lifecycle()
	drainingError := application.deps.DrainingError
	if drainingError == nil {
		drainingError = errors.New("application is draining")
	}
	return switching.QueueEditGate(closed, draining, switching.QueueGateErrors{
		Closed:   errors.New("application is shut down"),
		Draining: drainingError,
	})
}

func (application *QueueApplication) applyEditLocked(sessionID string, unit QueueUnit) {
	application.deps.TurnState.ProjectQueueLocked(unit)
	active := application.deps.IsActive(sessionID)
	revision := uint64(0)
	if active {
		application.deps.MirrorChatState(sessionID, unit.ChatState())
		revision = application.deps.BumpRevision()
	}
	application.deps.ViewMu.Unlock()
	application.deps.PublishSnapshot(revision, sessionID)
	application.deps.PublishChatState(sessionID)
}

// orderedClientMsgIDs 从内存队列导出 durable 重排所需的身份顺序。任一条目
// 缺少提交身份时返回 nil：无法可靠表达整段顺序，就不做部分重排（读端保持
// 现状，胜于把队列搬乱）。
func orderedClientMsgIDs(requests []sessioncase.QueuedRequest) []string {
	if len(requests) == 0 {
		return nil
	}
	ordered := make([]string, 0, len(requests))
	for _, request := range requests {
		id := ""
		for _, candidate := range request.ClientMsgIDs {
			if candidate != "" {
				id = candidate
				break
			}
		}
		if id == "" {
			return nil
		}
		ordered = append(ordered, id)
	}
	return ordered
}

// mirrorRecall 把撤回同步到 durable 镜像；失败只记诊断（内存权威，durable 兜底）。
func (application *QueueApplication) mirrorRecall(sessionID string, clientMsgIDs []string) {
	if application == nil || application.deps.DurableRecall == nil || len(clientMsgIDs) == 0 {
		return
	}
	if err := application.deps.DurableRecall(sessionID, clientMsgIDs); err != nil && application.deps.Debug != nil {
		application.deps.Debug("durable queue recall session=%s err=%v", sessionID, err)
	}
}

// mirrorReorder 把换序同步到 durable 镜像；失败只记诊断（内存权威，durable 兜底）。
func (application *QueueApplication) mirrorReorder(sessionID string, orderedClientMsgIDs []string) {
	if application == nil || application.deps.DurableReorder == nil || len(orderedClientMsgIDs) == 0 {
		return
	}
	if err := application.deps.DurableReorder(sessionID, orderedClientMsgIDs); err != nil && application.deps.Debug != nil {
		application.deps.Debug("durable queue reorder session=%s err=%v", sessionID, err)
	}
}
