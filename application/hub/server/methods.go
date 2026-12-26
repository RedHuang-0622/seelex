package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// methodHandler 是一个方法的处理器。第二个返回值非 nil 即显式拒绝——
// 「没有副作用地返回空 result」在这个类型里写不出来，这样才谈得上「不得静默成功」。
type methodHandler func(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError)

// methodHandlers 是本里程碑真正接了线的方法。这个表是**白名单**：
// 不在这里的契约方法一律回 METHOD_NOT_IMPLEMENTED（见 dispatch）。
var methodHandlers = map[string]methodHandler{
	contracthub.MethodSessionList:   handleSessionList,
	contracthub.MethodSessionCreate: handleSessionCreate,
	contracthub.MethodBoardState:    handleBoardState,

	// 板级收工（v7，P2 residency-cascade）：驱动 → 板，回执**不等**收尾，
	// 收完事实由推送面 + `--exit-when-drained` 的进程退出告知。
	contracthub.MethodBoardShutdown: handleBoardShutdown,

	// 会话挂接（v23，B3）：一次原子 Attach = 基线 + 水位 + 补读页 + 宿主期号，
	// 编排既有读面（见 attach_rpc.go），不新增第二份读形状。
	contracthub.MethodSessionAttach: handleSessionAttach,

	// 宿主面（wi-p1-lease）：写权申请 / 续租 / 写闸门 / 交还。
	// 接的是 application/hub.LeaseArbiter，epoch 真相仍在 store（D9）。
	contracthub.MethodHostRegister:     handleHostRegister,
	contracthub.MethodHostHeartbeat:    handleHostHeartbeat,
	contracthub.MethodHostAppend:       handleHostAppend,
	contracthub.MethodHostEventPublish: handleHostEventPublish,
	contracthub.MethodHostDeregister:   handleHostDeregister,

	// 观察者面（wi-p1-push-rpc）：注册 + 逐连接推送循环 / 推进游标 / 幂等注销。
	// 接的是 application/hub.Fanout（扇出器），推送帧由连接自己的循环写出去。
	contracthub.MethodObserverRegister: handleObserverRegister,
	contracthub.MethodObserverAck:      handleObserverAck,
	contracthub.MethodObserverUnreg:    handleObserverUnregister,

	// 泛化通信拓扑、按行并发日志拉取与 UI 视图租约（docs/arch/agent-topology-messaging.md）。
	contracthub.MethodTopologyEdgeUpsert:         handleTopologyEdgeUpsert,
	contracthub.MethodTopologyEdgeRemove:         handleTopologyEdgeRemove,
	contracthub.MethodTopologyEgo:                handleTopologyEgo,
	contracthub.MethodTopologyNotify:             handleTopologyNotify,
	contracthub.MethodTopologyLogRead:            handleTopologyLogRead,
	contracthub.MethodTopologyDomainUpsert:       handleTopologyDomainUpsert,
	contracthub.MethodTopologyDomainBreakthrough: handleTopologyDomainBreakthrough,
	contracthub.MethodViewAttach:                 handleViewAttach,
	contracthub.MethodViewDetach:                 handleViewDetach,
	contracthub.MethodCursorAck:                  handleCursorAck,

	// 驱动命令面（wi-p2-host）：turn.on/turn.off 只受理 + 翻译成宿主下行，
	// 真实起止由宿主 append 的 turn.* 事件决定（D16）。
	contracthub.MethodTurnOn:  handleTurnOn,
	contracthub.MethodTurnOff: handleTurnOff,

	// LRU 淘汰 / 唤醒 / pin（wi-p3-lru）：判定在 application/hub，执行在这里。
	contracthub.MethodSessionEvict:  handleSessionEvict,
	contracthub.MethodSessionPin:    handleSessionPin,
	contracthub.MethodSessionUnpin:  handleSessionUnpin,
	contracthub.MethodSessionResume: handleSessionResume,

	// 五条"不可淘汰"理由的上报口（宿主面）。
	contracthub.MethodHostApprovalOpen:   handleHostApprovalOpen,
	contracthub.MethodHostApprovalClosed: handleHostApprovalClosed,
	contracthub.MethodHostSubsessionExit: handleHostSubsessionExited,

	// 宿主收尾语义：先 drained 再 deregister（判据 6 的顺序证据）。
	contracthub.MethodHostDrained: handleHostDrained,

	// 驱动读子代理列表（wi-m3-list，纯读幂等）：数据源 = 索引投影
	// `SessionEntry.Subsessions`，与 board.state 的 `sessions[].subsessions` 同源同形
	// ——不自建第二份索引、不向 worker 现场问、不扫事件库（§6.3/§6.4）。
	contracthub.MethodExecutionSubagentList: handleExecutionSubagentList,

	// v9 goal pull-channel writes: board routes to the sessiond owner.
	contracthub.MethodGoalPause:    handleGoalPause,
	contracthub.MethodGoalContinue: handleGoalContinue,

	// v10 P1 pure reads routed through host.invoke.
	contracthub.MethodToolRecordBoard: handleToolRecordBoard,
	contracthub.MethodReferenceResult: handleReferenceResult,
	contracthub.MethodRoleSessionRead: handleRoleSessionRead,
	contracthub.MethodAccountList:     handleAccountList,
	contracthub.MethodAccountSelect:   handleAccountSelect,
	contracthub.MethodAccountBalance:  handleAccountBalance,
	contracthub.MethodWorkspaceRead:   handleWorkspaceRead,
	contracthub.MethodQueueReorder:    handleQueueReorder,
	contracthub.MethodQueueRecall:     handleQueueRecall,
	// 就绪队列整批提交（两段队列的第二段入口）：板只做路由与形状校验，
	// 真正的追加/幂等/保序在归属宿主的应用层（就绪队列是服务端权威事实）。
	contracthub.MethodQueueCommit:         handleQueueCommit,
	contracthub.MethodMessageEdit:         handleMessageEdit,
	contracthub.MethodHistorySearch:       handleHistorySearch,
	contracthub.MethodConversationView:    handleConversationView,
	contracthub.MethodConversationChat:    handleConversationChat,
	contracthub.MethodConversationRecover: handleConversationRecover,
	contracthub.MethodPolicyRead:          handlePolicyRead,
	contracthub.MethodPolicyWrite:         handlePolicyWrite,
	contracthub.MethodWorkspaceWrite:      handleWorkspaceWrite,
	contracthub.MethodMediaAttach:         handleMediaAttach,
	contracthub.MethodMediaResolve:        handleMediaResolve,
	contracthub.MethodMediaRead:           handleMediaRead,
	// 输入框文档附件（v31）：与图片同一隧道（host.invoke），但形状/上限/落盘种类独立。
	// handler 落地后才进这张表——hello.implemented 直接由它派生，不做第二份广告清单。
	contracthub.MethodMediaAttachDocument:  handleMediaAttachDocument,
	contracthub.MethodMediaResolveDocument: handleMediaResolveDocument,
	contracthub.MethodMediaReadDocument:    handleMediaReadDocument,
	contracthub.MethodWorkItemBoard:        handleWorkItemBoard,
	contracthub.MethodWorkItemWrite:        handleWorkItemWrite,
	contracthub.MethodScheduleList:         handleScheduleList,
	contracthub.MethodScheduleEdit:         handleScheduleEdit,
	contracthub.MethodDotList:              handleDotList,
	contracthub.MethodDotEdit:              handleDotEdit,
	contracthub.MethodDotSessionList:       handleDotSessionList,
	contracthub.MethodDotSessionContinue:   handleDotSessionContinue,
	contracthub.MethodDotSessionEnd:        handleDotSessionEnd,
	contracthub.MethodDotSessionDelete:     handleDotSessionDelete,
	contracthub.MethodDotShare:             handleDotShare,
	contracthub.MethodDotRevoke:            handleDotRevoke,
	// 会话中心聊天面（v30 D4/S03/S08）：六格写读。
	contracthub.MethodDotChatList:   handleDotChatList,
	contracthub.MethodDotChatCreate: handleDotChatCreate,
	contracthub.MethodDotChatInvite: handleDotChatInvite,
	contracthub.MethodDotChatSummon: handleDotChatSummon,
	contracthub.MethodDotChatLeave:  handleDotChatLeave,
	contracthub.MethodDotChatDelete: handleDotChatDelete,
	// 任务派发 KV 账本（v30 M3，裁决 8/11/13/14）：看板读面 + 派发/刹停/续跑。
	contracthub.MethodDotDispatchList:   handleDotDispatchList,
	contracthub.MethodDotDispatchCreate: handleDotDispatchCreate,
	contracthub.MethodDotCancelDispatch: handleDotCancelDispatch,
	contracthub.MethodDotResumeWorker:   handleDotResumeWorker,
	// 提示词优化（v30 M4/D11）：板侧纯 host.invoke 隧道翻译。
	contracthub.MethodPromptOptimize: handlePromptOptimize,
	contracthub.MethodAccountDetails: handleAccountDetails,
	contracthub.MethodAccountUpsert:  handleAccountUpsert,
	contracthub.MethodAccountDelete:  handleAccountDelete,
	contracthub.MethodAccountWindow:  handleAccountWindow,
	contracthub.MethodSessionFork:    handleSessionFork,
	contracthub.MethodSessionDelete:  handleSessionDelete,
	contracthub.MethodSessionArchive: handleSessionArchive,
	contracthub.MethodSessionMeta:    handleSessionMeta,

	// 驱动只读面（wi-p4-driver-read，ProtoVersion=2）：快照 / 向前翻页 / 裁决。
	// 前两个只读会话内容端口；interaction.answer 只路由到宿主（板不解释业务）。
	contracthub.MethodSessionSnapshot:   handleSessionSnapshot,
	contracthub.MethodSessionHistory:    handleSessionHistory,
	contracthub.MethodSessionInputIndex: handleSessionInputIndex,
	contracthub.MethodSessionEvents:     handleSessionEvents,
	contracthub.MethodFrontendClose:     handleFrontendClose,
	contracthub.MethodInteractionAnswer: handleInteractionAnswer,

	// 孤儿审批的人工处置口（wi-p5-orphan，ProtoVersion=5）：列出 + 处置。
	// list 只读盘面事实与活宿主表（不写任何东西）；dispose 必须**先入账再改状态**
	// ——没账本的处置等于替人拍板（见 orphan_rpc.go 的顺序说明）。
	contracthub.MethodOrphanList:    handleOrphanList,
	contracthub.MethodOrphanDispose: handleOrphanDispose,

	// 外挂监控（Telemetry Sidecar）：配置启停与状态查询。
	contracthub.MethodTelemetryConfigure: handleTelemetryConfigure,
	contracthub.MethodTelemetryStatus:    handleTelemetryStatus,

	// 工具族开关与受控浏览器控制面。
	contracthub.MethodToolCapabilitiesGet: handleToolCapabilitiesGet,
	contracthub.MethodToolCapabilitiesSet: handleToolCapabilitiesSet,
	contracthub.MethodBrowserAction:       handleBrowserAction,

	// 记忆系统 v2（方案 E+）：异步收敛队列控制面与输入框交互心跳。
	contracthub.MethodMemoryEnqueue:           handleMemoryDispatch,
	contracthub.MethodMemoryStatus:            handleMemoryDispatch,
	contracthub.MethodMemoryRollback:          handleMemoryDispatch,
	contracthub.MethodMemoryPause:             handleMemoryDispatch,
	contracthub.MethodMemoryResume:            handleMemoryDispatch,
	contracthub.MethodSessionComposerActivity: handleMemoryDispatch,
}

// ImplementedMethods 返回真会执行的方法名（升序）。
//
// 它同时是 hello 的回执字段与测试判据：表变了，握手回执就跟着变，
// 驱动不必靠「试一下会不会报未实现」来探测能力。
func ImplementedMethods() []string {
	methods := make([]string, 0, len(methodHandlers)+1)
	methods = append(methods, contracthub.MethodHello)
	for method := range methodHandlers {
		methods = append(methods, method)
	}
	sort.Strings(methods)
	return methods
}

// sessionListResult 是 session.list 的回执。
type sessionListResult struct {
	Sessions []contracthub.SessionEntry `json:"sessions"`
	Count    int                        `json:"count"`
}

func handleSessionList(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	entries, err := s.opts.Index.List(ctx)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "读索引失败: "+err.Error(),
			"索引是本进程的派生数据；读不出来说明装配坏了，重启 hub")
	}
	if entries == nil {
		entries = []contracthub.SessionEntry{}
	}
	entries = rootSessionEntries(entries)
	// 先修补"索引说空草稿、lane 上已有水位"的行（session.create 不写 LastSeq，
	// 本进程内没有第二处回写；见 draft_watermark.go）：不修补的话，真有内容的
	// 会话会被下面的空草稿裁剪隐藏，GUI 重开后从侧栏消失。
	entries = s.repairDraftWatermarks(ctx, entries)
	// 这里**不写** LastActiveAt：session.list 是轮询口，摸新活动时间会让空闲会话
	// 永远不被 LRU 淘汰（D13/§4.5 第 5 条，判据 2 测的就是这条）。
	// 先 enrich（补齐实时 busy_reasons，避免正在跑首回合的新会话被误判为空草稿），
	// 再经 apphub 唯一判据裁剪多余空草稿（含已唤醒但 LastSeq==0 的空会话），
	// 并优先保留已被前端显式 attach 的空草稿。
	entries = s.enrich(entries)
	entries = apphub.VisibleCatalogEntries(entries, s.attachedSessionIDs(ctx))
	// 状态事实是目录行的**最后一道读时投影**：可见行裁剪之后再算，避免为被隐藏的
	// 空草稿读账本。事实不写回索引（与 Busy/Pin 理由同一范式）。
	entries = s.enrichStatusFacts(entries)
	return &sessionListResult{Sessions: entries, Count: len(entries)}, nil
}

// rootSessionEntries 投影会话目录的**服务端**口径。
//
// v34/B4 起 hub 不再剔除下级会话（E11）：subagent 对 hub 是需要管理的会话，
// 显示由客户端自己按 `is_subsession` 过滤。这里仍剔除派生 ID（chat/a2a 会话），
// 它们不是用户会话目录的一行。
func rootSessionEntries(entries []contracthub.SessionEntry) []contracthub.SessionEntry {
	kept := make([]contracthub.SessionEntry, 0, len(entries))
	for _, entry := range entries {
		if !contracthub.IsDerivedSessionID(entry.SessionID) {
			kept = append(kept, entry)
		}
	}
	return kept
}

const (
	emptyDraftMaxAge   = 30 * 24 * time.Hour
	emptyDraftMaxCount = 32
)

// pruneEmptyDrafts 按 30 天 / 32 条上限回收过期的静默空草稿（M4）。
func (s *Server) pruneEmptyDrafts(ctx context.Context, now time.Time) {
	entries, err := s.opts.Index.List(ctx)
	if err != nil {
		return
	}
	var drafts []contracthub.SessionEntry
	// 与 session.list 同一道修补：有 lane 水位的行不是空草稿，不得删行/解绑
	// （判据唯一在 apphub.IsPrunableEmptyDraft，这里只补事实）。
	for _, entry := range s.enrich(s.repairDraftWatermarks(ctx, rootSessionEntries(entries))) {
		_, _, bound := s.hostConn(entry.SessionID)
		if apphub.IsPrunableEmptyDraft(entry, bound) {
			drafts = append(drafts, entry)
		}
	}
	if len(drafts) == 0 {
		return
	}
	sort.Slice(drafts, func(i, j int) bool { return apphub.EntryNewer(drafts[i], drafts[j]) })
	cutoff := now.Add(-emptyDraftMaxAge)
	for i, draft := range drafts {
		ts := draft.LastActiveAt
		if ts.IsZero() {
			ts = draft.UpdatedAt
		}
		expired := !ts.IsZero() && ts.Before(cutoff)
		overCap := i >= emptyDraftMaxCount
		if !expired && !overCap {
			continue
		}
		_ = s.opts.Index.Remove(ctx, draft.SessionID)
		if s.opts.WorkspaceBinder != nil {
			_ = s.opts.WorkspaceBinder.BindSessionWorkspace(ctx, draft.SessionID, "")
		}
	}
}

// sessionCreateParams 是 session.create 的参数。
//
// P1 的 create 只落索引行（state=dormant）：真起宿主进程属于 P2（wi-p2-host）。
// 因此回执里带 created=true + 完整索引行，驱动能立刻在 UI 上看到它。
// 形状见 `contract/hub/session.go`（SessionCreateParams / SessionCreateResult）。

func handleSessionCreate(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionCreateParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.create 参数无法解析: "+err.Error(),
			"参数形如 {session_id?, title?, state?}")
	}
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" {
		generated, genErr := newSessionID()
		if genErr != nil {
			return nil, protocolError(LocalCodeBadFrame, "生成 session_id 失败: "+genErr.Error(),
				"这台机器的 crypto/rand 不可用；这不是可重试的错误")
		}
		sessionID = generated
	}
	state := contracthub.SessionStateDormant
	if trimmed := strings.TrimSpace(params.State); trimmed != "" {
		state = contracthub.SessionState(trimmed)
	}
	if !state.IsKnown() {
		return nil, protocolError(LocalCodeBadFrame, fmt.Sprintf("state=%q 不在状态机词表内", params.State),
			"合法取值见 contract/hub.SessionStates()（dormant/starting/active/idle/crashed/stopping）")
	}
	// 下级建档（params.Child 非空，v34/B4）：上级**从连接身份取**，不从参数自报。
	// 判据顺序：调用方必须是顶层宿主连接（嵌套闸门）→ 父会话粒度锁 → 每父在册配额 → 图无环。
	parentID := ""
	if params.Child != nil {
		requester, isSub, isHost := s.hostRequesterOf(conn)
		if !isHost {
			return nil, protocolError(contracthub.ErrCodeSessionNotFound,
				"session.create 带 child 只能由会话宿主发起",
				"下级会话由上级宿主经 session.create{child} 建档；驱动/前端不能直接建档")
		}
		if isSub {
			return nil, protocolError(contracthub.ErrCodeSessionNotFound,
				"下级会话不能再派发下级",
				"嵌套闸门：subsession 不装配下级管理工具，也不接受 child 建档")
		}
		parentID = requester
		if parentID == "" {
			return nil, protocolError(LocalCodeBadFrame, "宿主连接没有归属会话，无法建档下级",
				"先完成 host.register 再派发下级")
		}
		if s.opts.Graph == nil {
			return nil, protocolError(LocalCodeMethodNotImplemented,
				"hub 未装配会话指针图，不能建档下级",
				"给 hub 传入 --store-path，或注入 hubsrv.Options.Graph")
		}
		// 父会话粒度锁覆盖「配额计数 → 查环 → 写索引 → 建图边」整段，防并发超卖（plan §5.3）。
		unlockParent := s.lockParentSpawn(parentID)
		defer unlockParent()
		if limit := s.childSpawnLimit(); limit >= 0 {
			active := 0
			for _, edge := range s.opts.Graph.ChildrenOf(parentID) {
				if edge.Active && edge.ChildID != sessionID {
					active++
				}
			}
			if active >= limit {
				return nil, protocolError(contracthub.ErrCodeSessionBusy,
					fmt.Sprintf("上级会话 %q 的在册下级已达上限 %d", parentID, limit),
					"先收掉已结束的下级（job_close），或把会话拆到另一个上级下")
			}
		}
		if s.opts.Graph.WouldCycle(parentID, sessionID) {
			return nil, protocolError(LocalCodeBadFrame,
				fmt.Sprintf("把 %q 接成 %q 的下级会成环", sessionID, parentID),
				"会话指针图必须无环；检查这次建档的 id 是否与某个上级相同")
		}
	}
	if _, err := s.opts.Index.Get(ctx, sessionID); err == nil {
		// 不做 upsert：静默覆盖会抹掉别人（或上一个里程碑）写的行。
		return nil, protocolError(contracthub.ErrCodeSessionBusy,
			fmt.Sprintf("会话 %q 已存在于索引", sessionID),
			"session.create 不做覆盖；先用 session.list 查现有行，或换一个 session_id")
	}
	workspaceID := strings.TrimSpace(params.WorkspaceID)
	// 下级建档未显式传 workspace_id 时，自动继承父会话已绑定的工作区（E1 / P1-4）。
	if workspaceID == "" && parentID != "" && s.opts.WorkspaceBinder != nil {
		if inherited, ok := s.opts.WorkspaceBinder.SessionWorkspace(ctx, parentID); ok {
			workspaceID = strings.TrimSpace(inherited)
		}
	}
	entry, workspaceID, regErr := s.registerSessionRecord(ctx, sessionRegistration{
		SessionID:    sessionID,
		State:        state,
		Title:        params.Title,
		WorkspaceID:  workspaceID,
		IsSubsession: parentID != "",
	})
	if regErr != nil {
		return nil, regErr
	}
	now := entry.UpdatedAt
	// 建档成功即把边记进内存图（两侧落盘由上级/下级进程各自完成，hub 不写会话目录）：
	// 边先生效，turn.on 才会按图先把上级叫齐、并按图判归属。
	if parentID != "" {
		launch := &dto.SessionLaunch{Kind: params.Child.Kind, Profile: params.Child.Profile, ToolsPolicy: params.Child.ToolsPolicy, Workspace: params.Child.Workspace, ParentCap: params.Child.ParentCap, Persistence: params.Child.Persistence}
		s.opts.Graph.PutEdge(dto.SessionPointerEdge{
			ParentID: parentID, ChildID: sessionID, Active: true,
			MilestoneID: strings.TrimSpace(params.Child.MilestoneID),
		})
		s.opts.Graph.PutProvenance(sessionID, dto.SessionProvenance{Parents: []string{parentID}, Launch: launch})
	}
	// 新建会话是**真实活动**（有人真的开了它）：LastActiveAt 从这里起算。
	// 这是"活动时间只在真实活动时更新"的白名单里唯一一个非回合来源。
	s.noteActivity(ctx, sessionID)
	s.pruneEmptyDrafts(ctx, now)
	if created, getErr := s.opts.Index.Get(ctx, sessionID); getErr == nil {
		entry = created
	}
	return &contracthub.SessionCreateResult{
		Session:     entry,
		Created:     true,
		WorkspaceID: workspaceID,
	}, nil
}

type sessionRegistration struct {
	SessionID        string
	State            contracthub.SessionState
	Title            string
	WorkspaceID      string
	RequireWorkspace bool
	IsSubsession     bool
}

// registerSessionRecord 是 hub 侧「工作区绑定 + 写入会话索引行」的单一建档原语（D10 / plan §4.6 #6）。
// handleSessionCreate 与 spawnDispatchWorker 共用此原语，不维护第二份建档实现。
func (s *Server) registerSessionRecord(ctx context.Context, req sessionRegistration) (contracthub.SessionEntry, string, *contracthub.ProtocolError) {
	workspaceID := strings.TrimSpace(req.WorkspaceID)
	if workspaceID != "" || req.RequireWorkspace {
		if s.opts.WorkspaceBinder == nil {
			return contracthub.SessionEntry{}, "", protocolError(LocalCodeMethodNotImplemented,
				"session.create 携带 workspace_id 但 hub 未装配 WorkspaceBinder",
				"给 hub 传入 --store-path 或在 hubsrv.Options 注入 WorkspaceBinder")
		}
		if err := s.opts.WorkspaceBinder.BindSessionWorkspace(ctx, req.SessionID, workspaceID); err != nil {
			return contracthub.SessionEntry{}, "", protocolError(LocalCodeBadFrame,
				"绑定会话工作区失败: "+err.Error(),
				"检查 workspace_id 是否合法以及存储是否可写")
		}
	}
	state := req.State
	if state == "" {
		state = contracthub.SessionStateDormant
	}
	now := s.opts.Now().UTC()
	entry := contracthub.SessionEntry{
		SessionID:    req.SessionID,
		State:        state,
		Title:        strings.TrimSpace(req.Title),
		UpdatedAt:    now,
		LastActiveAt: now,
		IsSubsession: req.IsSubsession,
	}
	if err := s.opts.Index.Put(ctx, entry); err != nil {
		return contracthub.SessionEntry{}, "", protocolError(LocalCodeBadFrame, "写索引失败: "+err.Error(),
			"索引实现拒绝了这一行；看错误里的校验项（state/busy 理由/subsession 计数）")
	}
	return entry, workspaceID, nil
}

// boardStateResult 是 board.state 的回执：板自己的身份 + 会话行 + 汇总。
//
// 为什么把 hub 身份放进每个 board.state：调试时最常见的一句是「你看的是哪个板」。
// 带着身份，抓一份 board.state 就能自证。
//
// IndexErrors/Reindex 是**索引重建**的读面（wi-p3-reindex）：一条目录读不出来时
// 会话列表会少一行，光看列表分不清"没有这个会话"与"这条没索引上"。所以坏目录
// 必须在此处可见（含原因），重建摘要也一并给出。
type boardStateResult struct {
	Hub          contracthub.HubUPID        `json:"hub"`
	ProtoVersion int                        `json:"proto_version"`
	Sessions     []contracthub.SessionEntry `json:"sessions"`
	BusyCount    int                        `json:"busy_count"`
	// LiveHosts / MaxLiveHosts / Evictable 是 LRU 的三个读数（§4.2 board.state）：
	// 一眼看出"还塞得下吗"。它们不参与判定，只解释判定。
	LiveHosts    int                     `json:"live_hosts"`
	MaxLiveHosts int                     `json:"max_live_hosts"`
	Evictable    int                     `json:"evictable"`
	GeneratedAt  string                  `json:"generated_at"`
	IndexErrors  []apphub.ReindexFailure `json:"index_errors,omitempty"`
	Reindex      *reindexSummary         `json:"reindex,omitempty"`
	// BusyRestore 是**冷启动 busy 重建**的读数（wi-p4-busy-durable）：
	// "这次重启从盘上把几笔未结案审批/几个未收口作业捡了回来"。
	// 它必须出现在 board.state：一份"看起来没有待批"的板子，与一份"根本没接事件库、
	// 重建无从谈起"的板子，对读的人意义完全不同（journal:false 说的就是后者）。
	BusyRestore *busyRestoreSummary `json:"busy_restore,omitempty"`
	// Hosts / Frontends 是**承载可观测**（P0）：哪个会话由哪个 pid 承载、什么阶段；
	// 哪些前端在线、各自 ack 到哪个 seq。
	//
	// 两块都 omitempty：P0 的回滚承诺是"老读侧零影响"——一个只认识旧回执的驱动，
	// 看到的就是原来那份 JSON（多出来的键被忽略，缺的键不会被当成零值语义）。
	// 它们的来源见 presence.go（不新增方法名，也不新增第二份真相）。
	Hosts     []contracthub.HostEntry     `json:"hosts,omitempty"`
	Frontends []contracthub.FrontendEntry `json:"frontends,omitempty"`
}

// busyRestoreSummary 是 busy 重建的线上形状（时长用毫秒整数，不给 Duration 的字符串）。
type busyRestoreSummary struct {
	Ran       bool `json:"ran"`
	Journal   bool `json:"journal"`
	Sessions  int  `json:"sessions"`
	Approvals int  `json:"approvals"`
	Jobs      int  `json:"jobs"`
	// Prompts 是其中**连待批卡投影（question/options）一起重建**的笔数。
	// 它小于 approvals 说明盘上有 v3 之前的老数据：那些卡重启后可见但渲染不出选项。
	Prompts  int      `json:"prompts,omitempty"`
	Failures []string `json:"failures,omitempty"`
	At       string   `json:"at,omitempty"`
}

// reindexSummary 是重建结果的线上形状（时长用毫秒整数，不给 Duration 的字符串）。
type reindexSummary struct {
	Scanned   int    `json:"scanned"`
	Indexed   int    `json:"indexed"`
	Seeded    int    `json:"seeded"`
	Failed    int    `json:"failed"`
	Root      string `json:"root,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms"`
	At        string `json:"at,omitempty"`
}

func handleBoardState(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	entries, err := s.opts.Index.List(ctx)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "读索引失败: "+err.Error(),
			"索引是本进程的派生数据；读不出来说明装配坏了，重启 hub")
	}
	if entries == nil {
		entries = []contracthub.SessionEntry{}
	}
	// 与 session.list 同一纪律：读面不写 LastActiveAt（轮询不得算活动）。
	entries = s.enrich(entries)
	// board.state 与 session.list 共用同一份读时投影（状态事实不写回索引）。
	entries = s.enrichStatusFacts(entries)
	busy := 0
	for _, entry := range entries {
		if entry.Busy() {
			busy++
		}
	}
	result := &boardStateResult{
		Hub:          s.opts.Hub,
		ProtoVersion: s.opts.Hub.ProtoVersion,
		Sessions:     entries,
		BusyCount:    busy,
		LiveHosts:    len(s.liveSessionIDs()),
		MaxLiveHosts: s.limits().MaxLiveHosts,
		Evictable:    s.evictableCount(entries),
		GeneratedAt:  s.opts.Now().UTC().Format(time.RFC3339Nano),
		Hosts:        s.hostEntries(),
		Frontends:    s.frontendEntries(),
	}
	if status, ok := s.opts.Index.(apphub.IndexStatus); ok {
		if report, ran := status.ReindexReport(); ran {
			result.IndexErrors = report.Failures
			result.Reindex = &reindexSummary{
				Scanned: report.Scanned, Indexed: report.Indexed, Seeded: report.Seeded,
				Failed: len(report.Failures), Root: report.Root,
				ElapsedMS: report.Elapsed.Milliseconds(),
			}
			if !report.At.IsZero() {
				result.Reindex.At = report.At.UTC().Format(time.RFC3339Nano)
			}
		}
	}
	if restore := s.residency.Report(); restore.Ran {
		summary := &busyRestoreSummary{
			Ran: restore.Ran, Journal: restore.Journal, Sessions: restore.Sessions,
			Approvals: restore.Approvals, Jobs: restore.Jobs, Prompts: restore.Prompts,
			Failures: restore.Failures,
		}
		if !restore.At.IsZero() {
			summary.At = restore.At.UTC().Format(time.RFC3339Nano)
		}
		result.BusyRestore = summary
	}
	return result, nil
}

// paramsOrEmpty 解参数的统一入口：没有 params 时给一个空对象，
// 让「缺参数」与「字段为零值」在处理器里是同一条路径。
func paramsOrEmpty(frame contracthub.Frame) json.RawMessage {
	if len(strings.TrimSpace(string(frame.Params))) == 0 {
		return json.RawMessage("{}")
	}
	return frame.Params
}

// newSessionID 生成 16 字节随机 hex 的会话 ID（不需要全局唯一性证明：
// 索引是派生数据，重复了 session.create 会显式拒绝）。
func newSessionID() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return "s-" + hex.EncodeToString(buffer), nil
}
