// Package conversation owns queue editing and chat-state application use
// cases. SessionUnit remains the authoritative state owner.
package conversation

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/application/prompt"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	switching "github.com/RedHuang-0622/seelex/kernel/sessionpolicy"
)

// QueueUnit is the minimal SessionUnit surface used by queue edits.
type QueueUnit interface {
	Enqueue(sessioncase.QueuedRequest)
	// EnqueueBatch 批量追加（就绪队列整批提交的落点）。
	EnqueueBatch(requests []sessioncase.QueuedRequest) int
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
	ViewMu      *sync.RWMutex
	Lifecycle   func() (closed, draining bool)
	ResolveUnit func(sessionID string) (resolvedID string, unit QueueUnit, err error)
	// ResolveCommitTarget 解析就绪队列**整批提交**的目标会话。
	//
	// 与队列编辑面（ResolveUnit）刻意不同：提交**不要求**会话正在跑回合。回合
	// 恰好在用户点发送前结束时，那批输入仍必须能落进就绪队列（下一轮起跑时由
	// DrainLocked 合并）；按编辑面的口径拒绝，用户的整批输入会凭空消失。
	// nil = 退回 ResolveUnit（口径更严：要求运行态）。
	ResolveCommitTarget func(sessionID string) (resolvedID string, unit QueueUnit, err error)
	IsActive            func(sessionID string) bool
	MirrorChatState     func(sessionID string, chat model.ChatState)
	BumpRevision        func() uint64
	PublishSnapshot     func(revision uint64, sessionID string)
	PublishChatState    func(sessionID string)
	// WakeIdle 在会话处于空闲态收到 QueueCommit 时被调用（锁外，位于发布之后），
	// 用于立刻提升就绪队列并起轮，避免提交到空闲会话后无人消费。nil = 不主动唤醒。
	WakeIdle       func(sessionID string)
	DurableEnqueue func(sessionID, input string, clientMsgIDs []string) error
	// DurableEnqueueBatch 把整批就绪输入按**同一顺序**镜像到 durable 队列
	// （崩溃兜底：一次锁、一次提交）。nil = 未装配批量落盘面 → 整批提交响亮失败
	// （装配遗漏必须响亮失败：静默跳过会让崩溃后整批输入丢失）。
	DurableEnqueueBatch func(sessionID string, items []dto.QueueCommitItem) error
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

// ResolveQueueEditTarget 解析队列**编辑**面的目标会话：空 = 当前视图会话；
// 目标必须已注册且**正在跑回合**（编辑只在运行态有意义）。
//
// 判据只有一份（kernel/sessionpolicy.QueueTargetError）：会话不在注册表 →
// ErrQueueSessionNotFound；没有回合在跑 → ErrQueueNotRunning。
//
// 它住在队列用例所在的包里（而不是装配层）：「编辑只在运行态有意义」是队列的
// 业务规则，装配层只负责把会话查法与视图会话 id 递进来。
func ResolveQueueEditTarget(
	sessionID, viewSessionID string,
	unit func(sessionID string) *sessioncase.SessionUnit,
) (string, QueueUnit, error) {
	resolvedID := switching.QueueTargetSession(sessionID, viewSessionID)
	session := unit(resolvedID)
	running := session != nil && session.ChatState().Running
	if err := switching.QueueTargetError(resolvedID, viewSessionID, session != nil, running); err != nil {
		return "", nil, err
	}
	return resolvedID, session, nil
}

// ResolveQueueCommitTarget 解析就绪队列**整批提交**的目标会话：会话必须已注册
// （不存在 → ErrQueueSessionNotFound）。
//
// 与编辑面刻意不同：提交**不要求**会话正在跑回合——回合恰好在用户点发送前结束
// 时，那批输入仍必须能落进就绪队列（下一轮起跑时由 DrainLocked 合并）；按编辑面
// 的口径拒绝，用户的整批输入会凭空消失。
func ResolveQueueCommitTarget(
	sessionID string,
	unit func(sessionID string) *sessioncase.SessionUnit,
) (string, QueueUnit, error) {
	session := unit(strings.TrimSpace(sessionID))
	if session == nil {
		return "", nil, fmt.Errorf("%w: session %q", switching.ErrQueueSessionNotFound, sessionID)
	}
	return strings.TrimSpace(sessionID), session, nil
}

// QueueAttachmentResolver 按会话媒体分区把附件 ref 解析成展示元数据。
//
// 唯一实现（backend/tool/io/media.SessionMedia 的 ResolveUserImages /
// ResolveUserDocuments）：ref 不在本会话媒体分区时返回错误——宁可让用户重选，
// 也不写一条指着打不开的附件的消息。
type QueueAttachmentResolver func(
	sessionID string,
	imageRefs, documentRefs []string,
) (images []dto.ComposerImage, documents []dto.ComposerDocument, err error)

// ResolveQueueCommitBatch 把一批传输形状的条目解析成宿主内条目。
//
// 附件 ref 逐条解析：**任一条失败 → 整批失败**（返回错误，不返回半批）。半批入队
// 会让用户以为这一批都进去了，剩下那几条凭空消失。
//
// 没有附件的条目不做任何媒体调用（绝大多数提交）。
func ResolveQueueCommitBatch(
	sessionID string,
	items []model.QueueCommitItem,
	resolver QueueAttachmentResolver,
) ([]dto.QueueCommitItem, error) {
	resolved := make([]dto.QueueCommitItem, 0, len(items))
	for index, item := range items {
		content := strings.TrimSpace(item.Content)
		clientMsgID := strings.TrimSpace(item.ClientMsgID)
		if clientMsgID == "" || content == "" {
			return nil, fmt.Errorf("queue commit item %d requires client_msg_id and content", index)
		}
		entry := dto.QueueCommitItem{ClientMsgID: clientMsgID, Content: content}
		if len(item.ImageRefs) > 0 || len(item.DocumentRefs) > 0 {
			if resolver == nil {
				return nil, fmt.Errorf("queue commit item %d requires an attachment resolver", index)
			}
			images, documents, err := resolver(sessionID, item.ImageRefs, item.DocumentRefs)
			if err != nil {
				return nil, fmt.Errorf("queue commit item %d attachment resolution failed: %w", index, err)
			}
			entry.Images = images
			entry.Documents = documents
		}
		resolved = append(resolved, entry)
	}
	return resolved, nil
}

// QueueCommit 整批提交到就绪队列（服务端权威、append-only、保留顺序）。
//
// 语义（设计稿 §1.4 的伪代码）：
//   - 同 client_msg_id 已在就绪队列 → 幂等跳过（重复提交不重复入队）；
//   - 其余条目按入参顺序追加到队尾（append-only：不换序、不撤回）；
//   - durable 镜像按同一顺序批量落盘；
//   - 只投影就绪队列（编辑队列对后端完全不可见）。
//
// 整批失败口径：批次形状非法（同批重复 client_msg_id / 空正文 / 空批）→ 整批
// 失败，不入队任何一条。半批入队会让用户以为这一批都进去了。
//
// 锁纪律与 ReorderQueuedInput 一致：追加 + 投影 + 镜像顺序取样都在 ViewMu 内
// 完成，事件与 durable 落盘在锁外做。
func (application *QueueApplication) QueueCommit(
	sessionID string,
	items []dto.QueueCommitItem,
) (model.QueueCommitReceipt, error) {
	if application == nil {
		return model.QueueCommitReceipt{}, errors.New("application is not available")
	}
	application.deps.ViewMu.Lock()
	if err := application.guardLocked(); err != nil {
		application.deps.ViewMu.Unlock()
		return model.QueueCommitReceipt{}, err
	}
	resolvedID, unit, err := application.resolveCommitTargetLocked(sessionID)
	if err != nil {
		application.deps.ViewMu.Unlock()
		return model.QueueCommitReceipt{}, err
	}
	// 批次形状判据只有一份（contract/hub.QueueCommitParams.Validate）：会话非空、
	// 批次非空、每条 client_msg_id 与正文非空、同一批内 client_msg_id 唯一。
	params := contracthub.QueueCommitParams{SessionID: resolvedID}
	for _, item := range items {
		params.Items = append(params.Items, model.QueueCommitItem{
			ClientMsgID: item.ClientMsgID, Content: item.Content,
		})
	}
	if err := params.Validate(); err != nil {
		application.deps.ViewMu.Unlock()
		return model.QueueCommitReceipt{}, fmt.Errorf("queue commit rejected: %w", err)
	}
	if application.deps.NewRequest == nil {
		application.deps.ViewMu.Unlock()
		return model.QueueCommitReceipt{}, errors.New("queue commit requires a request factory")
	}
	if application.deps.DurableEnqueueBatch == nil {
		application.deps.ViewMu.Unlock()
		return model.QueueCommitReceipt{}, errors.New("queue commit requires the durable batch mirror")
	}
	// 幂等：同 client_msg_id 已在就绪队列 → 跳过（不重复入队）。
	queued := queuedClientMsgIDSet(unit.PendingRequests())
	accepted := make([]dto.QueueCommitItem, 0, len(items))
	skipped := 0
	for _, item := range items {
		clientMsgID := strings.TrimSpace(item.ClientMsgID)
		if _, exists := queued[clientMsgID]; exists {
			skipped++
			continue
		}
		queued[clientMsgID] = struct{}{}
		accepted = append(accepted, item)
	}
	receipt := model.QueueCommitReceipt{Accepted: true, SessionID: resolvedID, Skipped: skipped}
	if len(accepted) == 0 {
		// 整批都被幂等跳过：不追加、不落盘（重复提交不重复入队）。
		application.deps.ViewMu.Unlock()
		return receipt, nil
	}
	requests := make([]sessioncase.QueuedRequest, 0, len(accepted))
	for _, item := range accepted {
		content := strings.TrimSpace(item.Content)
		request := application.deps.NewRequest(content, nil)
		request.Images = normalizeRequestAttachments(item.Images, func(image *dto.ComposerImage) *string { return &image.Ref })
		request.Documents = normalizeRequestAttachments(item.Documents, func(document *dto.ComposerDocument) *string { return &document.Ref })
		request = request.WithClientMsgIDs(strings.TrimSpace(item.ClientMsgID))
		requests = append(requests, sessioncase.QueuedRequest{
			DisplayInput: content,
			ClientMsgIDs: []string{strings.TrimSpace(item.ClientMsgID)},
			Payload:      request,
		})
	}
	// 追加 + 投影（锁内）：就绪队列是 append-only，只有 commit 入口追加。
	unit.EnqueueBatch(requests)
	application.deps.TurnState.ProjectQueueLocked(unit)
	// 镜像顺序在锁内取（与 ReorderQueuedInput 的取样纪律一致）：durable 镜像
	// 按就绪队列的同一顺序追加。
	mirror := commitMirrorItems(accepted, orderedClientMsgIDs(unit.PendingRequests()))
	wasRunning := unit.ChatState().Running
	revision := uint64(0)
	if application.deps.IsActive(resolvedID) {
		application.deps.MirrorChatState(resolvedID, unit.ChatState())
		revision = application.deps.BumpRevision()
	}
	application.deps.ViewMu.Unlock()
	// durable 批量落盘（同一顺序）：失败只记诊断，内存队列是权威。
	if err := application.deps.DurableEnqueueBatch(resolvedID, mirror); err != nil && application.deps.Debug != nil {
		application.deps.Debug("durable queue commit session=%s err=%v", resolvedID, err)
	}
	application.deps.PublishSnapshot(revision, resolvedID)
	application.deps.PublishChatState(resolvedID)
	if !wasRunning && application.deps.WakeIdle != nil {
		application.deps.WakeIdle(resolvedID)
	}
	receipt.Enqueued = len(accepted)
	return receipt, nil
}

// resolveCommitTargetLocked 解析就绪队列整批提交的目标会话。
//
// 与队列编辑面（ResolveUnit）不同：提交不要求会话正在跑回合——回合恰好在用户
// 点发送前结束时，那批输入仍必须能落进就绪队列。
func (application *QueueApplication) resolveCommitTargetLocked(sessionID string) (string, QueueUnit, error) {
	if application.deps.ResolveCommitTarget != nil {
		return application.deps.ResolveCommitTarget(sessionID)
	}
	return application.deps.ResolveUnit(sessionID)
}

// queuedClientMsgIDSet 收集就绪队列里已有的提交身份（幂等判据的唯一来源）。
func queuedClientMsgIDSet(requests []sessioncase.QueuedRequest) map[string]struct{} {
	ids := make(map[string]struct{}, len(requests))
	for _, request := range requests {
		for _, candidate := range request.ClientMsgIDs {
			if candidate = strings.TrimSpace(candidate); candidate != "" {
				ids[candidate] = struct{}{}
			}
		}
	}
	return ids
}

// commitMirrorItems 把本批入队条目按就绪队列的身份顺序排列（落盘顺序 = 队列
// 顺序）。取样为空或与本批对不上时退回本批入参顺序：宁可不做这次排序，也不
// 把 durable 镜像的顺序写成另一套。
func commitMirrorItems(accepted []dto.QueueCommitItem, ordered []string) []dto.QueueCommitItem {
	if len(accepted) == 0 {
		return nil
	}
	if len(ordered) < len(accepted) {
		return accepted
	}
	tail := ordered[len(ordered)-len(accepted):]
	byID := make(map[string]dto.QueueCommitItem, len(accepted))
	for _, item := range accepted {
		byID[strings.TrimSpace(item.ClientMsgID)] = item
	}
	out := make([]dto.QueueCommitItem, 0, len(tail))
	for _, id := range tail {
		item, ok := byID[id]
		if !ok {
			return accepted
		}
		out = append(out, item)
	}
	return out
}

// ReorderQueuedInput moves one queued input between projection indexes.
//
// **已登记的废弃入口（别名壳）**：行为逐字不变，但就绪队列是 append-only——
// 排序属于前端那一段（编辑队列）。
//
//   - 旧面：queue.reorder（gui.Bridge / hub queue.reorder / driver port）；
//   - 新面：queue.commit 整批提交（就绪队列只读，不再排序）；
//   - 调用方：gui.Bridge.ReorderQueuedInput、driver/hubclient.Client；
//   - 删除里程碑：M3 前端停用旧端口后删除本方法与 sessionpolicy 的换序判据；
//   - 归零验证命令：go test ./application/conversation ./gui ./application/hub/server ./driver/... -count=1。
func (application *QueueApplication) ReorderQueuedInput(sessionID string, from, to int) error {
	if application == nil {
		return errors.New("application is not available")
	}
	application.deps.ViewMu.Lock()
	if err := application.guardLocked(); err != nil {
		application.deps.ViewMu.Unlock()
		return err
	}
	if application.deps.ResolveUnit == nil {
		application.deps.ViewMu.Unlock()
		return errors.New("application is not available")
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
//
// **已登记的废弃入口（别名壳）**：行为逐字不变，但就绪队列是 append-only——
// 撤回属于前端那一段（编辑队列：退回输入框继续编辑）。
//
//   - 旧面：queue.recall（gui.Bridge / hub queue.recall / driver port）；
//   - 新面：queue.commit 整批提交（就绪队列只读，不再撤回）；
//   - 调用方：gui.Bridge.RecallQueuedInput、driver/hubclient.Client；
//   - 删除里程碑：M3 前端停用旧端口后删除本方法与 sessionpolicy 的撤回判据；
//   - 归零验证命令：go test ./application/conversation ./gui ./application/hub/server ./driver/... -count=1。
func (application *QueueApplication) RecallQueuedInput(sessionID string, index int) (string, error) {
	if application == nil {
		return "", errors.New("application is not available")
	}
	application.deps.ViewMu.Lock()
	if err := application.guardLocked(); err != nil {
		application.deps.ViewMu.Unlock()
		return "", err
	}
	if application.deps.ResolveUnit == nil {
		application.deps.ViewMu.Unlock()
		return "", errors.New("application is not available")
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
	if application == nil || application.deps.ViewMu == nil || application.deps.Lifecycle == nil {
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
