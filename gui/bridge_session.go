package gui

import (
	"context"
	"errors"
	"log"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func (bridge *Bridge) Submit(text string) error {
	// 提交前先把订阅对齐到权威视图会话：异步冷恢复失败回退后，Bridge 的
	// 订阅键可能仍钉在失败目标上（会话级事件流已沉默），若用户此刻成功发
	// 出消息，运行结果将永远不回显。
	bridge.syncSubscriptionToView()
	return bridge.deps.Submission.Submit(bridge.requestContext(), text)
}

type workspaceDraftStarter interface {
	BeginInWorkspace(ctx context.Context, workspaceID string) error
}

func (bridge *Bridge) BeginNewSession() error {
	return bridge.BeginNewSessionInWorkspace("")
}

// BeginNewSessionInWorkspace 一步成型新建会话（I3）：携带 workspaceID 时在
// session.create 当场写绑定表，不走 Begin → BindWorkspace 两步序列。
func (bridge *Bridge) BeginNewSessionInWorkspace(workspaceID string) error {
	bridge.switchMu.Lock()
	defer bridge.switchMu.Unlock()
	ctx := bridge.requestContext()
	if workspaceID != "" {
		if wsDraft, ok := bridge.deps.Draft.(workspaceDraftStarter); ok {
			if err := wsDraft.BeginInWorkspace(ctx, workspaceID); err != nil {
				return err
			}
		} else {
			if err := bridge.deps.Draft.Begin(ctx); err != nil {
				return err
			}
			if err := bridge.deps.WorkspaceActions.BindWorkspace(ctx, workspaceID); err != nil {
				return err
			}
		}
	} else {
		if err := bridge.deps.Draft.Begin(ctx); err != nil {
			return err
		}
	}
	bridge.settleCatalog()
	// 对齐而非"前后会话不同才重订阅"：应用可能已在此前异步回退过视图
	// （冷恢复失败），订阅键与权威视图会话一致才是硬不变量。
	bridge.syncSubscriptionToView()
	return nil
}

func (bridge *Bridge) ResumeSession(sessionID string) error {
	bridge.switchMu.Lock()
	defer bridge.switchMu.Unlock()
	if err := bridge.deps.Resume.Resume(bridge.requestContext(), sessionID); err != nil {
		return err
	}
	bridge.syncSubscriptionToView()
	return nil
}

// ForkSessionLatest 从会话最新完整轮次分支出新会话并切换（Wails 前端会话
// 树「分支」按钮数据源；返回子会话 ID）。
func (bridge *Bridge) ForkSessionLatest(sessionID string) (string, error) {
	bridge.switchMu.Lock()
	defer bridge.switchMu.Unlock()
	childID, err := bridge.deps.Fork.ForkLatest(bridge.requestContext(), sessionID)
	if err != nil {
		return "", err
	}
	bridge.settleCatalog()
	bridge.syncSubscriptionToView()
	return childID, nil
}

// EditUserMessageAndFork 是最小 GUI 写面：一次 RPC 内完成编辑源消息的分叉与
// 修改后输入提交。请求里的 operation_id 由前端稳定生成，后端负责双击幂等。
func (bridge *Bridge) EditUserMessageAndFork(parentSessionID string, request protocol.EditUserMessageForkRequest) (protocol.EditUserMessageForkResult, error) {
	bridge.switchMu.Lock()
	defer bridge.switchMu.Unlock()
	if bridge.deps.MessageEdit == nil {
		return protocol.EditUserMessageForkResult{}, errors.New("gui: MessageEdit 未装配")
	}
	result, err := bridge.deps.MessageEdit.EditUserMessageAndFork(bridge.requestContext(), parentSessionID, request)
	if err != nil {
		return protocol.EditUserMessageForkResult{}, err
	}
	bridge.settleCatalog()
	bridge.syncSubscriptionToView()
	return result, nil
}

// SubmitToSession 向指定会话提交输入（会话级保护 API；与视图会话无关）。
// 会话作用域的解析与保护在 owner 里，桥面只补 request context。
//
// imageRefs 是输入框里挂着的那几张图（`AttachComposerImage` 返回的 ref）。它们属于
// **这一条输入**：这里把它们解析成展示元数据随提交一起下发，图片因此落进这条用户
// 消息（前端在消息下面画缩略图），而不是"发出去之后谁也看不见"的旁路状态。
// 解析失败（ref 不在本会话媒体分区）就整条失败——宁可让用户重拍，也不写一条指着
// 打不开的图的消息。
func (bridge *Bridge) SubmitToSession(sessionID, text string, imageRefs []string) error {
	ctx := bridge.requestContext()
	images, err := bridge.resolveComposerImages(ctx, sessionID, imageRefs)
	if err != nil {
		return err
	}
	return bridge.deps.SessionSubmit.SubmitToSessionWithImages(ctx, sessionID, text, images)
}

// SubmitToSessionWithReceipt submits one input with a stable client identity
// and returns the owner's acceptance receipt. Owners that only implement the
// historical submit port still work through a minimal accepted receipt.
func (bridge *Bridge) SubmitToSessionWithReceipt(
	sessionID, text string,
	imageRefs []string,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	ctx := bridge.requestContext()
	images, err := bridge.resolveComposerImages(ctx, sessionID, imageRefs)
	if err != nil {
		return dto.ChatReceipt{}, err
	}
	return bridge.submitWithAttachments(ctx, sessionID, text, images, nil, clientMsgID)
}

// SessionAttachmentSubmitter 是会话提交口的附件扩展（owner：`application/session`
// 的 SubmitApplication）。它比 SessionReceiptSubmitter 多携带文档附件；桥面只在
// owner 真的实现了它时才把文档交出去。
type SessionAttachmentSubmitter interface {
	SubmitToSessionWithAttachmentsReceipt(
		ctx context.Context,
		sessionID, text string,
		images []dto.ComposerImage,
		documents []dto.ComposerDocument,
		clientMsgID string,
	) (dto.ChatReceipt, error)
}

// SubmitToSessionWithAttachments 提交一条带图片与文档附件的输入。
//
// imageRefs / documentRefs 都是输入框里挂着的附件 ref（AttachComposerImage /
// AttachComposerDocument 返回）。它们属于**这一条输入**：桥面先按该会话媒体分区
// 解析成展示元数据，再随提交一起交给 owner，附件因此落进这条用户消息。任一 ref
// 解析失败（不在本会话媒体分区）就整条失败——与纯图片提交同口径，宁可让用户重选，
// 也不写一条指着打不开的附件的消息。
//
// 文档字节与图片字节一样不过桥、不进 provider 请求：这里只传 ref + 展示元数据。
func (bridge *Bridge) SubmitToSessionWithAttachments(
	sessionID, text string,
	imageRefs, documentRefs []string,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	ctx := bridge.requestContext()
	images, err := bridge.resolveComposerImages(ctx, sessionID, imageRefs)
	if err != nil {
		return dto.ChatReceipt{}, err
	}
	documents, err := bridge.resolveComposerDocuments(ctx, sessionID, documentRefs)
	if err != nil {
		return dto.ChatReceipt{}, err
	}
	return bridge.submitWithAttachments(ctx, sessionID, text, images, documents, clientMsgID)
}

// submitWithAttachments 是桥面提交分发的唯一实现：附件感知 owner 优先；只有
// 旧 owner 时纯图/纯文本仍按旧路径提交，带文档则显式失败（不静默丢文档）。
func (bridge *Bridge) submitWithAttachments(
	ctx context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	if submitter, ok := bridge.deps.SessionSubmit.(SessionAttachmentSubmitter); ok {
		return submitter.SubmitToSessionWithAttachmentsReceipt(ctx, sessionID, text, images, documents, clientMsgID)
	}
	if len(documents) > 0 {
		return dto.ChatReceipt{}, errors.New("文档附件提交面未装配（当前宿主不支持）")
	}
	if submitter, ok := bridge.deps.SessionSubmit.(SessionReceiptSubmitter); ok {
		return submitter.SubmitToSessionWithImagesReceipt(ctx, sessionID, text, images, clientMsgID)
	}
	if err := bridge.deps.SessionSubmit.SubmitToSessionWithImages(ctx, sessionID, text, images); err != nil {
		return dto.ChatReceipt{}, err
	}
	return dto.ChatReceipt{
		Accepted: true, SessionID: sessionID, ClientMsgID: clientMsgID,
		State: dto.RecoveryLive,
	}, nil
}

// QueueCommit 整批提交到目标会话的**就绪队列**（两段队列的第二段入口）。
//
// items 是编辑队列整批送来的条目：服务端权威、append-only、保留顺序——同
// client_msg_id 重复提交只入队一次（幂等），条目一旦入队就只读（无排序/撤回）。
//
// 附件 ref 的解析纪律照 SubmitToSessionWithAttachments 的既有做法：**任一条** ref
// 不在本会话媒体分区 → 整批失败（不入队任何一条），错误原样回前端。解析发生在
// 目标宿主（它拥有会话媒体分区；M1 冻结的 wire 形状只带 ref），桥面因此不重复
// 解析一遍——同一份附件被解析两次，失败点也会散成两处判据。
//
// 回执是权威回执（接受 / 实际入队条数 / 幂等跳过条数）。
func (bridge *Bridge) QueueCommit(
	sessionID string,
	items []protocol.QueueCommitItem,
) (protocol.QueueCommitReceipt, error) {
	return bridge.deps.Queue.QueueCommit(bridge.requestContext(), sessionID, items)
}

// ReorderQueuedInput 调换目标会话排队输入的顺序（队列条目的 ↑/↓ 操作）。
// 只作用于排队中的输入；越界/非运行态/会话不存在由 application 层给出明确
// 错误，Bridge 只做透传（空 sessionID = 当前视图会话）。
//
// **已登记的废弃入口（别名壳）**：行为逐字不变，但就绪队列是 append-only——排序
// 属于前端那一段（编辑队列）。
//
//   - 旧面：queue.reorder（Bridge + hub + driver port）；
//   - 新面：QueueCommit 整批提交（就绪队列只读，不再排序）；
//   - 调用方：gui/frontend（待 M3 停用）、driver/hubclient；
//   - 删除里程碑：M3 前端停用旧端口后删除；
//   - 归零验证命令：go test ./gui ./application/hub/server ./driver/... -count=1。
func (bridge *Bridge) ReorderQueuedInput(sessionID string, from, to int) error {
	log.Printf("gui: ReorderQueuedInput 已废弃（就绪队列 append-only，排序属于前端编辑队列）；新面 = QueueCommit")
	return bridge.deps.Queue.ReorderQueuedInput(bridge.requestContext(), sessionID, from, to)
}

// RecallQueuedInput 撤回目标会话的一条排队输入，返回其展示原文（渲染层把
// 原文写回 composer 重新编辑）。只作用于排队中的输入；越界/非运行态/会话
// 不存在由 application 层给出明确错误，Bridge 只做透传。
//
// **已登记的废弃入口（别名壳）**：行为逐字不变，但就绪队列是 append-only——撤回
// 属于前端那一段（编辑队列：退回输入框继续编辑）。
//
//   - 旧面：queue.recall（Bridge + hub + driver port）；
//   - 新面：QueueCommit 整批提交（就绪队列只读，不再撤回）；
//   - 调用方：gui/frontend（待 M3 停用）、driver/hubclient；
//   - 删除里程碑：M3 前端停用旧端口后删除；
//   - 归零验证命令：go test ./gui ./application/hub/server ./driver/... -count=1。
func (bridge *Bridge) RecallQueuedInput(sessionID string, index int) (string, error) {
	log.Printf("gui: RecallQueuedInput 已废弃（就绪队列 append-only，撤回属于前端编辑队列）；新面 = QueueCommit")
	return bridge.deps.Queue.RecallQueuedInput(bridge.requestContext(), sessionID, index)
}

// SnapshotOf 返回指定会话的权威会话快照（G3：SessionSnapshot，进程级目录
// 与能力清单不在其中；经 capabilities.session_snapshot 声明）。
func (bridge *Bridge) SnapshotOf(sessionID string) (protocol.SessionSnapshot, error) {
	return bridge.deps.SessionCatalog.SnapshotOf(bridge.requestContext(), sessionID)
}

// ListSessions 返回权威会话目录（C1 冷读宿主面；与会话树同一数据源）。
func (bridge *Bridge) ListSessions() []protocol.SessionInfo {
	return bridge.deps.SessionCatalog.ListSessions(bridge.requestContext())
}

// SessionInputIndex 返回指定会话的全量用户输入索引（对话区右侧索引数据源：
// 只索引用户输入，覆盖整会话含尚未加载到前端的早期轮次；只带摘要不带正文）。
// 索引语义由 owner 给出（未驻留会话同样可用），桥面只做透传。
func (bridge *Bridge) SessionInputIndex(sessionID string) (protocol.SessionInputIndex, error) {
	return bridge.deps.SessionCatalog.SessionInputIndex(bridge.requestContext(), sessionID)
}

// GetSessionTranscript 按 Seq 区间读取会话事件日志（C1；未驻留会话同样
// 可用，(0,0) = 全量）。
func (bridge *Bridge) GetSessionTranscript(sessionID string, fromSeq, toSeq uint64) ([]protocol.TranscriptEvent, error) {
	return bridge.deps.SessionCatalog.GetSessionTranscript(bridge.requestContext(), sessionID, fromSeq, toSeq)
}

func (bridge *Bridge) ResolveInteraction(id, optionID string) error {
	return bridge.deps.Interaction.Resolve(bridge.requestContext(), id, optionID)
}

// GoalPause 下发目标面板的 ⏸（`data-goal-pause`）：**pull 通道**，只写暂停位。
//
// 与"打断这一轮"是两件事：当前正在跑的回合照常跑完，只是轮边界不再自动续
// （要停主会话这一轮是 composer 的停止键，走 CancelChat）。返回 error = 没写成功
// （无 active goal / 续跑能力未装配 / 该目标自己关掉了续跑），前端据此提示，
// 状态刷新由既有 Snapshot 事件做——桥面不回视图。
func (bridge *Bridge) GoalPause() error {
	return bridge.deps.Goals.GoalPause(bridge.requestContext())
}

// GoalContinue 下发 ⟳（`data-goal-continue`）：只把层二清回 continue 位，
// **不**立即起一轮；真正的续跑由下一次轮边界决定（退避/上限照旧生效）。
func (bridge *Bridge) GoalContinue() error {
	return bridge.deps.Goals.GoalContinue(bridge.requestContext())
}

// SetSessionReleaseWindow 改「受保护集之外最多保留几个已加载会话」（设置弹窗 →
// 会话驻留），返回**真正生效**的窗口。
//
// 窗口是**现读**的进程级 limits（释放面每次决策读一次），所以这一步之后即刻生效：
// 不重启、不重建任何 LRU 结构。落盘由后端自己的 ReleaseWindowStore 负责（宿主没
// 装配时只本次运行有效）；写盘失败时后端整步不改内存，返回值因此只是错误，前端把
// 控件回滚到最后一份权威值是诚实的。
func (bridge *Bridge) SetSessionReleaseWindow(window int) (int, error) {
	return bridge.deps.Switches.SetSessionReleaseWindow(bridge.requestContext(), window)
}

// SessionReleaseWindow 读当前生效的会话驻留窗口（弹窗打开时读一次；与
// SetSessionReleaseWindow 同一份权威，前端不另存一份"我以为的值"）。
func (bridge *Bridge) SessionReleaseWindow() int {
	return bridge.deps.Switches.SessionReleaseWindow(bridge.requestContext())
}

func (bridge *Bridge) LoadMoreHistory(limit int) error {
	return bridge.deps.History.LoadMoreHistory(bridge.requestContext(), limit)
}

func (bridge *Bridge) LoadLatestHistory() error {
	return bridge.deps.History.LoadLatestHistory(bridge.requestContext())
}

func (bridge *Bridge) DeleteSession(sessionID string) error {
	if err := bridge.deps.Delete.Delete(bridge.requestContext(), sessionID); err != nil {
		return err
	}
	bridge.settleCatalog()
	return nil
}

// ArchiveSession 归档指定会话（C2）：转发 application 门控，成功后等目录
// 收敛再返回，使 renderer 重拉的快照已过滤归档行。
func (bridge *Bridge) ArchiveSession(sessionID string) error {
	if err := bridge.deps.Archive.Archive(bridge.requestContext(), sessionID); err != nil {
		return err
	}
	bridge.settleCatalog()
	return nil
}

// SetSessionMeta 写会话展示元数据（置顶/别名/排序位）。参数保持扁平供 renderer
// 调用；写成功后由 application 唤醒目录刷新，并在返回前等一轮收敛，使前端
// 重拉的快照已按新排序与别名呈现。
func (bridge *Bridge) SetSessionMeta(sessionID string, pinned bool, alias string, sortOrder int) error {
	if err := bridge.deps.Meta.SetSessionMeta(bridge.requestContext(), sessionID, protocol.SessionMeta{
		Pinned: pinned, Alias: alias, SortOrder: sortOrder,
	}); err != nil {
		return err
	}
	bridge.settleCatalog()
	return nil
}

func (bridge *Bridge) ConversationView(ref dto.ConversationSessionRef, offset, limit int) (dto.SessionRecordPage, error) {
	if bridge.deps.Conversation == nil {
		return dto.SessionRecordPage{}, errors.New("当前 Application 未装配统一会话读面")
	}
	return bridge.deps.Conversation.View(bridge.requestContext(), ref, dto.ConversationViewRequest{Offset: offset, Limit: limit})
}

func (bridge *Bridge) ConversationChat(ref dto.ConversationSessionRef, message string, waitMS int) (dto.ChatReceipt, error) {
	if bridge.deps.Conversation == nil {
		return dto.ChatReceipt{}, errors.New("当前 Application 未装配统一会话写面")
	}
	return bridge.deps.Conversation.Chat(bridge.requestContext(), ref, dto.ConversationChatRequest{Message: message, WaitMS: waitMS})
}

func (bridge *Bridge) RecoverConversation(ref dto.ConversationSessionRef) (dto.SessionRecovery, error) {
	if bridge.deps.Conversation == nil {
		return dto.SessionRecovery{}, errors.New("当前 Application 未装配统一会话恢复面")
	}
	return bridge.deps.Conversation.Recover(bridge.requestContext(), ref)
}

// ── Agent Team 装配面已退场（2026-10-12 J-1a）
//
// 这一段原本是团队库 / 员工库 / 全局母本 / 员工提示词的窄转发（GUI「团队库」「员工库」
// 两张表与「普及搭配到全局」的数据源），随 Agent Team 用户面整条删除。
// 会话角色基座（RoleSessionID / 角色 draft / floor / RoleSnapshot）与团队看板
// （teamwork）**不在**这一段，它们仍在。
// SearchHistory 检索会话历史聊天记录（压缩栈索引 → 真实记录；
// Wails 前端历史检索面板数据源，返回门面再导出的 `dto.SearchResult`）。
func (bridge *Bridge) SearchHistory(query string, limit int) (dto.SearchResult, error) {
	return bridge.deps.HistorySearch.SearchHistory(bridge.requestContext(), query, limit)
}
