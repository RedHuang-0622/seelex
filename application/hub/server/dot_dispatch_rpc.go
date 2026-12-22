package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// dot_dispatch_rpc.go —— 任务派发 KV 账本的板侧处理器（v30 M3，裁决 8/11/13/14，
// docs/arch/dots-v2-session-centric-im.md §1.4 伪代码 5/5b/5c/6）：
// dot.dispatch.{list,create}、dot.cancel.dispatch、dot.resume.worker。
//
// 分工：账本不变式在 store/dot/dispatch_kv.go；管辖权（S14 知人必问 / 刹停与续跑
// 只认派活管家本人 / 续跑必须带真实人类锚点）与磁盘反向索引在 boot 端口实现；
// 本文件做协议翻译 + spawn/interrupt/deliver 的 hub 机械（Wake/DeliverTurn/
// InterruptHost/WorkspaceBinder——管家不私拉会话，板是唯一派发咽喉）。

// dispatchPort 取装配的派发账本端口；未装配时给出可读的拒绝。
func (s *Server) dispatchPort() (apphub.DispatchBoardManager, *contracthub.ProtocolError) {
	if s.opts.DispatchBoard == nil {
		return nil, protocolError(contracthub.ErrCodeCapabilityMissing, "本板未装配任务派发账本（dot.dispatch.*）",
			"dot.dispatch.* 需要数据根上的 dots/<owner>/task_dispatch_kv 账本；确认 hub 以带 store 的方式启动")
	}
	return s.opts.DispatchBoard, nil
}

// handleDotDispatchList 是 dot.dispatch.list：某 Dot 的任务 KV 看板（S13/S14）。
// 同 Dot 跨窗口共享直读；TargetDotID 非空且 ≠ DotID 时结构性拒绝
// cannot_read_other_dot_tasks（判据在端口实现，本层只翻译拒绝码）。
func handleDotDispatchList(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	board, refused := s.dispatchPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotDispatchListParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.dispatch.list 参数无法解析: "+err.Error(),
			`参数形如 {"dot_id":"…","target_dot_id":"…","mark_read":false}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.dispatch.list 参数非法: "+err.Error(), "dot_id 必填")
	}
	records, err := board.List(ctx, strings.TrimSpace(params.DotID), strings.TrimSpace(params.TargetDotID), params.MarkRead)
	if err != nil {
		if strings.Contains(err.Error(), contracthub.DotChatRefusalCannotReadOtherDotTasks) {
			return nil, protocolError(LocalCodeBadFrame,
				"dot.dispatch.list 被拒绝: "+err.Error(),
				"不能直读其它 Dot 的任务看板；请在共享群聊里 @ 对方，或用 dot_summon 发起会话询问")
		}
		return nil, protocolError(LocalCodeBadFrame, "读任务看板失败: "+err.Error(), "账本损坏按 store/dot/dispatch_kv 诊断处置")
	}
	return &contracthub.DotDispatchListResult{Records: records}, nil
}

// dispatchWorkerPlan 是一个通过派发期角色校验的 Worker 的派发计划。
type dispatchWorkerPlan struct {
	// Index 是它在请求 workers 数组里的序号（0 起；对外文案用 1 起）。
	Index int
	// SessionID 是板侧预生成的 Worker 会话号（只给通过校验的 Worker 派号）。
	SessionID string
	// Spec 是落进派发账本的 Worker 规格（RoleID = 判据给出的生效角色）。
	Spec apphub.DispatchWorkerSpec
}

// dispatchWorkerRejectionKind 区分派发前拒绝的两类判据（role / plugin），只用于文案。
type dispatchWorkerRejectionKind string

const (
	dispatchRejectRole   dispatchWorkerRejectionKind = "role"
	dispatchRejectPlugin dispatchWorkerRejectionKind = "plugin"
)

// dispatchWorkerRejection 是一个在**派发前**被拒绝的 Worker：显式点名的 role 或
// plugin 不成立。
type dispatchWorkerRejection struct {
	// Index 是它在请求 workers 数组里的序号（0 起；对外文案用 1 起）。
	Index int
	// Kind 是拒绝判据类别（role / plugin）。
	Kind dispatchWorkerRejectionKind
	// RoleID 是管家点名的角色（空 = 没点名角色，不会走到角色拒绝这一支）。
	RoleID string
	// Plugin 是该 Worker 的生效插件名（plugin 拒绝时点名用）。
	Plugin string
	// TargetWorkspaceID 是该 Worker 本来要挂载的项目工作区（报错点名用）。
	TargetWorkspaceID string
	// Reason 是判据给出的原样理由（角色：语法非法/目录查不到/不可派发；插件：未安装 + 已装列表）。
	Reason string
}

// planDispatchWorkers 把一批 Worker 请求拆成「照常派发」与「派发前拒绝」两拨。
//
// 判据只有一份：
//   - 角色：注入的 ResolveSubagentRole 端口（组合根接到 Agent Profile 目录 +
//     backend/tool/registry 的 checkSubagentRole，工具路径 session_spawn 同一条）；
//   - 插件：注入的 WorkerPluginCatalog 端口（组合根接到已安装插件目录的唯一解析
//     实现）。批量只读一次目录，逐 worker 做精确名字查询（区分大小写，不模糊回退）。
//
// 本文件不自建角色名单、插件名单、正则或词表，只做**策略**：
//   - 端口给出 fault（角色不成立）→ 该 Worker **派发前拒绝**：不派会话号、不建会话、
//     不落账；理由原样交回调用方（不存在 / 存在但不可派发 / 语法非法由判据自己区分，
//     这里不二次归类、不二次翻译）。
//   - 插件生效名（空→default，唯一 helper dto.EffectiveWorkerPlugin）不在已装目录 →
//     同样**派发前拒绝**（不派会话号、不建会话、不落账），理由点名可用插件列表。
//   - 端口给出 effective（角色成立；没点名角色时是通用子代理 general-purpose）→ 照常派发。
//   - 端口未装配（nil）→ 无可比对目录，如实按请求原样落账：不编造，也不误拒。
//
// 为什么不回退（2026-12-18 用户裁决，插件同口径）：显式点名了查不到的角色/插件是
// "之前的决策失误"——回退会把错误藏进回执；未知插件也不得静默落到 default。
func planDispatchWorkers(workers []contracthub.DotDispatchWorkerSpec,
	resolve func(string) (string, string),
	plugins apphub.WorkerPluginCatalog) (plans []dispatchWorkerPlan, rejections []dispatchWorkerRejection, err error) {
	var installed map[string]struct{}
	var available []string
	if plugins != nil {
		names, listErr := plugins.InstalledWorkerPlugins()
		if listErr != nil {
			return nil, nil, fmt.Errorf("读取已安装插件目录失败: %w", listErr)
		}
		available = make([]string, 0, len(names))
		installed = make(map[string]struct{}, len(names))
		for _, raw := range names {
			name := strings.TrimSpace(raw)
			if name == "" {
				continue
			}
			if _, seen := installed[name]; seen {
				continue
			}
			installed[name] = struct{}{}
			available = append(available, name)
		}
		sort.Strings(available)
	}
	for i, worker := range workers {
		roleID := strings.TrimSpace(worker.RoleID)
		effective, fault := roleID, ""
		if resolve != nil {
			effective, fault = resolve(roleID)
		}
		if fault != "" {
			rejections = append(rejections, dispatchWorkerRejection{
				Index:             i,
				Kind:              dispatchRejectRole,
				RoleID:            roleID,
				TargetWorkspaceID: worker.TargetWorkspaceID,
				Reason:            fault,
			})
			continue
		}
		if strings.TrimSpace(effective) == "" {
			effective = roleID
		}
		plugin := dto.EffectiveWorkerPlugin(worker.Plugin)
		if installed != nil {
			if _, ok := installed[plugin]; !ok {
				rejections = append(rejections, dispatchWorkerRejection{
					Index:             i,
					Kind:              dispatchRejectPlugin,
					Plugin:            plugin,
					TargetWorkspaceID: worker.TargetWorkspaceID,
					Reason: fmt.Sprintf("plugin %q 未安装；可用插件: %s；请用已安装插件重派（或省略 plugin 使用 default）",
						plugin, strings.Join(available, ", ")),
				})
				continue
			}
		}
		sessionID, genErr := newSessionID()
		if genErr != nil {
			return nil, nil, fmt.Errorf("生成 worker 会话号失败: %w", genErr)
		}
		plans = append(plans, dispatchWorkerPlan{
			Index:     i,
			SessionID: sessionID,
			Spec: apphub.DispatchWorkerSpec{
				RoleID:            effective,
				Plugin:            plugin,
				TargetWorkspaceID: worker.TargetWorkspaceID,
				TaskPrompt:        worker.TaskPrompt,
			},
		})
	}
	return plans, rejections, nil
}

// dispatchRoleRejectionError 把被拒的 Worker 汇总成一条明确报错：点名是哪个 Worker
// （序号 + 目标工作区 + 点名的 role 或生效 plugin）、为什么不成立（判据给的理由原样
// 带上，不二次翻译），并说明同批其它 Worker 的下场（已照常派发的给出派发单号）。
//
// 错误不藏进回执：回执结构逐字不变（批次回执 = 派发单投影），所以"这一批里有人
// 没派出去"这件事必须走错误通道说清楚，而不是让管家对着少了一行的看板猜。
func dispatchWorkerRejectionError(rejections []dispatchWorkerRejection, dispatched int, dispatchID string) *contracthub.ProtocolError {
	parts := make([]string, 0, len(rejections))
	pluginRejected := false
	for _, rejection := range rejections {
		if rejection.Kind == dispatchRejectPlugin {
			pluginRejected = true
			parts = append(parts, fmt.Sprintf("第 %d 个 Worker（目标工作区 %s，plugin=%q）插件不成立：%s",
				rejection.Index+1, strings.TrimSpace(rejection.TargetWorkspaceID), rejection.Plugin, rejection.Reason))
			continue
		}
		parts = append(parts, fmt.Sprintf("第 %d 个 Worker（目标工作区 %s，role_id=%q）角色不成立：%s",
			rejection.Index+1, strings.TrimSpace(rejection.TargetWorkspaceID), rejection.RoleID, rejection.Reason))
	}
	message := "dot.dispatch.create: " + strings.Join(parts, "；") + "；这些 Worker 未派发（未建会话、未落账）"
	if dispatched > 0 {
		message += fmt.Sprintf("；同批其余 %d 个 Worker 已照常派发（派发单 %s）",
			dispatched, strings.TrimSpace(dispatchID))
	} else {
		message += "；同批没有可派发的 Worker，本次未创建任何会话、未落账"
	}
	remedy := "改用已存在的角色 id（Agent Profile 目录里的真实工种），或省略 role_id 使用通用子代理 general-purpose；" +
		"已照常派发的 Worker 不用重发（用 dot_task_board 看派发单）"
	if pluginRejected {
		remedy = "按错误里的可用插件列表重派被拒的 Worker（可先调用 plugins_list 查已安装插件；" +
			"或省略 plugin 使用 default）；role_id 必须是已存在的工种；" +
			"已照常派发的 Worker 不用重发（用 dot_task_board 看派发单）"
	}
	return protocolError(LocalCodeBadFrame, message, remedy)
}

// handleDotDispatchCreate 是 dot.dispatch.create：管家把一条聊天指令（K）派发为
// 复数 Worker 任务会话（S13）。流程 = 派发期角色校验（判据在注入端口那一侧）→
// 账本落盘（派发即订阅）→ 逐 Worker 建档（dormant 索引行 + 工作区绑定）→
// Wake 拉起 seelex-sessiond → 投任务首回合。
//
// 两条"一个失败不阻断整单"的语义，各有各的落点：
//   - 个别 Worker spawn 失败不回滚整单：失败者标 interrupted（诚实落账），整单照常
//     返回——管家看板可见、可 dot_cancel_dispatch 收尾；
//   - 个别 Worker 的 role 或 plugin 不成立更早一步：**派发前**就把它剔出这一单（不建会话、
//     不落账），同批其它 Worker 照常派发，剔掉谁、为什么剔，事后用一条明确报错
//     说清楚（见 dispatchWorkerRejectionError）。
func handleDotDispatchCreate(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	board, refused := s.dispatchPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotDispatchCreateParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.dispatch.create 参数无法解析: "+err.Error(),
			`参数形如 {"owner_dot_id":"…","key_session_id":"…","key_message_id":"…","workers":[{"target_workspace_id":"…","task_prompt":"…"}]}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.dispatch.create 参数非法: "+err.Error(), err.Error())
	}
	// 派发期角色/插件校验：显式点名的 role 必须真的存在且可派发、生效 plugin 必须在
	// 已安装插件目录里，否则这个 Worker **派发前**被剔出这一单（不派会话号、不建会话、
	// 不落账）；同批其它 Worker 照常派发。判据只有一份（注入端口 → Agent Profile 目录 /
	// 已安装插件目录，本层不建角色或插件名单）。
	plans, rejections, planErr := planDispatchWorkers(params.Workers, s.opts.ResolveSubagentRole, s.opts.WorkerPlugins)
	if planErr != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.dispatch.create "+planErr.Error(),
			"检查已安装插件目录或会话号生成是否可用；这不是可重试的错误")
	}
	if len(plans) == 0 {
		// 一个都派不出去：整单不落账、不建会话，直接报错（不给"派发成功"的假象）。
		return nil, dispatchWorkerRejectionError(rejections, 0, "")
	}
	workerIDs := make([]string, len(plans))
	specs := make([]apphub.DispatchWorkerSpec, len(plans))
	prompts := make(map[string]string, len(plans))
	for i, plan := range plans {
		workerIDs[i] = plan.SessionID
		specs[i] = plan.Spec
		prompts[plan.SessionID] = plan.Spec.TaskPrompt
	}
	record, err := board.Create(ctx, apphub.DispatchCreateInput{
		OwnerDotID:         params.OwnerDotID,
		KeySessionID:       params.KeySessionID,
		KeyMessageID:       params.KeyMessageID,
		KeyEventSeq:        params.KeyEventSeq,
		InstructionSummary: params.InstructionSummary,
		WorkerSessionIDs:   workerIDs,
		Workers:            specs,
	})
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.dispatch.create 落账失败: "+err.Error(),
			"账本不变式见 store/dot/dispatch_kv")
	}
	// 逐 Worker 建档 + 拉宿主 + 投首回合。建档判据与 session.create 同源
	// （dormant 索引行 + 工作区绑定，不在这里造第二种建会话形状）。
	// Worker 与 Dot master 的关系落在派工账本；v33 的自报 `owner_session_id`
	// 已随契约 v34 删除，这里不再往索引行写父会话。
	for _, worker := range record.Workers {
		prompt, known := prompts[worker.WorkerSessionID]
		if !known {
			// 账本里出现了计划外的 Worker：不猜它要什么，如实跳过投递（不编造首回合）。
			s.logf("dot.dispatch.create: 账本里有计划外的 worker %s，跳过投递首回合", worker.WorkerSessionID)
			continue
		}
		if spawnErr := s.spawnDispatchWorker(ctx, worker.WorkerSessionID,
			worker.TargetWorkspaceID, record.InstructionSummary, prompt); spawnErr != nil {
			// 个别 Worker spawn 失败不回滚整单：诚实落账 interrupted（看板可见、
			// 可刹停收尾），其余 Worker 照常开工。
			s.logf("dot.dispatch.create: worker %s spawn 失败: %v", worker.WorkerSessionID, spawnErr)
			if markErr := board.MarkSpawnFailed(ctx, record.OwnerDotID, record.DispatchID,
				worker.WorkerSessionID, spawnErr.Error()); markErr != nil {
				s.logf("dot.dispatch.create: 失败落账也失败（%s）: %v", worker.WorkerSessionID, markErr)
			}
		}
	}
	final, listErr := board.List(ctx, params.OwnerDotID, "", false)
	if listErr != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.dispatch.create 回读失败: "+listErr.Error(), "")
	}
	for _, item := range final {
		if item.DispatchID == record.DispatchID {
			record = item
			break
		}
	}
	s.logf("dot.dispatch.create: dispatch=%s owner=%s workers=%d rejected=%d",
		record.DispatchID, params.OwnerDotID, len(record.Workers), len(rejections))
	// 新派发单立即广播给打开着该 Dot 的前端，右栏看板与任务列表无需刷新即可出现 running Worker；
	// 同批部分 Worker 被拒时，已照常派发的那部分同样需要广播。
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind": "dot.board.dispatched", "dot_id": params.OwnerDotID, "dispatch_id": record.DispatchID,
	})
	if len(rejections) > 0 {
		// 这一批里有人没派出去：明确报错（点名 Worker / role 或 plugin / 原因），并说明同批
		// 其它 Worker 已经照常派发——一个失败不阻断整批，但错误绝不藏进回执。
		return nil, dispatchWorkerRejectionError(rejections, len(plans), record.DispatchID)
	}
	return &contracthub.DotDispatchCreateResult{Record: record}, nil
}

// spawnDispatchWorker 建档 + Wake + 投任务首回合（复用 registerSessionRecord 单一建档原语，D10）。
func (s *Server) spawnDispatchWorker(ctx context.Context, sessionID, workspaceID, title, taskPrompt string) error {
	if _, _, regErr := s.registerSessionRecord(ctx, sessionRegistration{
		SessionID:        sessionID,
		State:            contracthub.SessionStateDormant,
		Title:            title,
		WorkspaceID:      workspaceID,
		RequireWorkspace: true,
	}); regErr != nil {
		return fmt.Errorf("%s", regErr.Message)
	}
	if _, wakeErr := s.Wake(ctx, sessionID, "dot.dispatch.create"); wakeErr != nil {
		return fmt.Errorf("拉起 worker 宿主失败: %w", wakeErr)
	}
	turnID := s.nextTurnID(sessionID)
	if err := s.DeliverTurn(sessionID, turnID, "", contracthub.HostInput{Text: taskPrompt}); err != nil {
		return fmt.Errorf("投递任务首回合失败: %w", err)
	}
	return nil
}

// handleDotCancelDispatch 是 dot.cancel.dispatch：派活管家级联刹停（裁决 13/S22）。
// 账本先落 cancelled + read（防完工竞态误发通知），再逐在途 Worker 下发
// turn.off(interrupt) 并回收未合并现场；worktree 回收失败不吞（回执带错误）。
func handleDotCancelDispatch(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	board, refused := s.dispatchPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotCancelDispatchParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.cancel.dispatch 参数无法解析: "+err.Error(),
			`参数形如 {"actor_dot_id":"…","dispatch_id":"…"}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.cancel.dispatch 参数非法: "+err.Error(), err.Error())
	}
	active, alreadyFinished, err := board.BeginCancel(ctx, params.ActorDotID, params.DispatchID)
	if err != nil {
		if strings.Contains(err.Error(), apphub.ChatRefusalNotInJurisdiction) {
			return nil, protocolError(LocalCodeBadFrame,
				"dot.cancel.dispatch 被拒绝: "+err.Error(),
				"只有派活管家本人能刹停自己的派发单")
		}
		return nil, protocolError(LocalCodeBadFrame, "dot.cancel.dispatch 失败: "+err.Error(), "")
	}
	result := &contracthub.DotCancelDispatchResult{AlreadyFinished: alreadyFinished}
	if alreadyFinished {
		return result, nil
	}
	for _, worker := range active {
		if interruptErr := s.InterruptHost(worker.WorkerSessionID, "", false); interruptErr != nil {
			s.logf("dot.cancel.dispatch: 中断 %s 失败（宿主可能已退出）: %v", worker.WorkerSessionID, interruptErr)
		} else {
			result.Interrupted = append(result.Interrupted, worker.WorkerSessionID)
		}
		if worker.WorktreePath != "" {
			if discardErr := board.DiscardWorkerWorktree(ctx, worker.WorktreePath); discardErr != nil {
				s.logf("dot.cancel.dispatch: 回收现场 %s 失败: %v", worker.WorktreePath, discardErr)
				continue
			}
			result.Discarded = append(result.Discarded, worker.WorktreePath)
		}
	}
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind": "dot.board.cancelled", "dot_id": params.ActorDotID, "dispatch_id": params.DispatchID,
	})
	s.logf("dot.cancel.dispatch: dispatch=%s actor=%s interrupted=%d discarded=%d",
		params.DispatchID, params.ActorDotID, len(result.Interrupted), len(result.Discarded))
	return result, nil
}

// handleDotResumeWorker 是 dot.resume.worker：管家携真实人类确认锚点提权续跑
// （裁决 14/S23）。锚点校验（存在 + 是人类消息）与 blocked_permission 前置态都在
// 端口实现；通过后 Wake + 投续跑回合（提权事实随回合首行交代给 Worker）。
func handleDotResumeWorker(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	board, refused := s.dispatchPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotResumeWorkerParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.resume.worker 参数无法解析: "+err.Error(),
			`参数形如 {"actor_dot_id":"…","worker_session_id":"…","consent_message_id":"…","mandate_upgrade":"…"}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.resume.worker 参数非法: "+err.Error(), err.Error())
	}
	if _, err := board.Resume(ctx, params.ActorDotID, params.WorkerSessionID,
		params.ConsentMessageID, params.MandateUpgrade); err != nil {
		switch {
		case strings.Contains(err.Error(), contracthub.DotChatRefusalMissingHumanConsentAnchor):
			return nil, protocolError(LocalCodeBadFrame,
				"dot.resume.worker 被拒绝: "+err.Error(),
				"必须携带该任务指令会话里一条真实人类同意消息的 message id（模型自批不算数）")
		case strings.Contains(err.Error(), apphub.ChatRefusalNotInJurisdiction):
			return nil, protocolError(LocalCodeBadFrame,
				"dot.resume.worker 被拒绝: "+err.Error(),
				"只有派活管家本人能续跑自己的 Worker")
		default:
			return nil, protocolError(LocalCodeBadFrame, "dot.resume.worker 失败: "+err.Error(),
				"Worker 必须处于 blocked_permission 态才能提权续跑")
		}
	}
	resumeText := "人类已在你撞权限墙的请求上给出同意（锚点 " + strings.TrimSpace(params.ConsentMessageID) + "）。"
	if mandate := strings.TrimSpace(params.MandateUpgrade); mandate != "" {
		resumeText += "本次提权内容：" + mandate + "。"
	}
	resumeText += "\n请继续被中断的任务；仍然越界时再次如实报 blocked_permission，不要硬闯。"
	if _, wakeErr := s.Wake(ctx, params.WorkerSessionID, "dot.resume.worker"); wakeErr != nil {
		return nil, wakeFailure(wakeErr, params.WorkerSessionID)
	}
	turnID := s.nextTurnID(params.WorkerSessionID)
	if err := s.DeliverTurn(params.WorkerSessionID, turnID, "", contracthub.HostInput{Text: resumeText}); err != nil {
		return nil, protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("Worker %q 的宿主不可达: %v", params.WorkerSessionID, err),
			"账本已置回 running；可重试 dot.resume_worker（锚点仍有效）")
	}
	s.logf("dot.resume.worker: worker=%s actor=%s consent=%s", params.WorkerSessionID, params.ActorDotID, params.ConsentMessageID)
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind": "dot.board.dispatched", "dot_id": params.ActorDotID, "worker_session_id": params.WorkerSessionID,
	})
	return &contracthub.DotResumeWorkerResult{Resumed: true}, nil
}
