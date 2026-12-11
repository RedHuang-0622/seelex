package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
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

// handleDotDispatchCreate 是 dot.dispatch.create：管家把一条聊天指令（K）派发为
// 复数 Worker 任务会话（S13）。流程 = 账本落盘（派发即订阅）→ 逐 Worker 建档
// （dormant 索引行 + 工作区绑定）→ Wake 拉起 seelex-sessiond → 投任务首回合。
// 个别 Worker spawn 失败不回滚整单：失败者标 interrupted（诚实落账），整单照常
// 返回——管家看板可见、可 dot_cancel_dispatch 收尾。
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
	workerIDs := make([]string, len(params.Workers))
	specs := make([]apphub.DispatchWorkerSpec, len(params.Workers))
	for i := range params.Workers {
		id, genErr := newSessionID()
		if genErr != nil {
			return nil, protocolError(LocalCodeBadFrame, "生成 worker 会话号失败: "+genErr.Error(),
				"这台机器的 crypto/rand 不可用；这不是可重试的错误")
		}
		workerIDs[i] = id
		specs[i] = apphub.DispatchWorkerSpec{
			RoleID:            params.Workers[i].RoleID,
			TargetWorkspaceID: params.Workers[i].TargetWorkspaceID,
			TaskPrompt:        params.Workers[i].TaskPrompt,
		}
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
	// 从属关系（v33）：Worker 的所属对象是派活管家本回合所在的会话
	// （OwnerSessionID）；旧调用方不带它时回退 K 锚点（指令聊天会话），
	// 两者都不在索引里就不写父（不编一个不存在的父会话）。
	ownerSessionID := s.resolveDispatchOwnerSession(ctx, params.OwnerSessionID, params.KeySessionID)
	// 逐 Worker 建档 + 拉宿主 + 投首回合。建档判据与 session.create 同源
	// （dormant 索引行 + 工作区绑定，不在这里造第二种建会话形状）。
	for i, worker := range record.Workers {
		if spawnErr := s.spawnDispatchWorker(ctx, worker.WorkerSessionID, ownerSessionID,
			worker.TargetWorkspaceID, record.InstructionSummary, specs[i].TaskPrompt); spawnErr != nil {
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
	s.logf("dot.dispatch.create: dispatch=%s owner=%s workers=%d", record.DispatchID, params.OwnerDotID, len(record.Workers))
	return &contracthub.DotDispatchCreateResult{Record: record}, nil
}

// resolveDispatchOwnerSession 选出 Worker 的父会话（所属对象）：按候选顺序取
// 第一个**真的在索引里**的会话，避免写下悬空的父子关系（父会话不存在时，从属
// 判据永远判不出来，配额也无处落）。全都不在时返回空（顶层 Worker，行为与旧版
// 一致），并留一行日志说明为什么少了这一格。
func (s *Server) resolveDispatchOwnerSession(ctx context.Context, candidates ...string) string {
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if _, err := s.opts.Index.Get(ctx, candidate); err == nil {
			return candidate
		}
		s.logf("dot.dispatch.create: 候选父会话 %q 不在索引里，改试下一个候选", candidate)
	}
	s.logf("dot.dispatch.create: 没有可用的父会话，Worker 不带 parent_session_id")
	return ""
}

// spawnDispatchWorker 建档 + Wake + 投任务首回合（与 session.create/dot.chat.summon
// 同源的机械，不造第二种形状）。
//
// ownerSessionID 非空时写进索引行的 ParentSessionID（Dot master → Worker 的从属
// 关系）；其余机械逐字不变，投递仍是 fire-and-forget。
func (s *Server) spawnDispatchWorker(ctx context.Context, sessionID, ownerSessionID, workspaceID, title, taskPrompt string) error {
	workspaceID = strings.TrimSpace(workspaceID)
	if s.opts.WorkspaceBinder == nil {
		return fmt.Errorf("hub 未装配 WorkspaceBinder（无法绑定 worker 工作区）")
	}
	if err := s.opts.WorkspaceBinder.BindSessionWorkspace(ctx, sessionID, workspaceID); err != nil {
		return fmt.Errorf("绑定工作区失败: %w", err)
	}
	now := s.opts.Now().UTC()
	if err := s.opts.Index.Put(ctx, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateDormant,
		Title: strings.TrimSpace(title), ParentSessionID: strings.TrimSpace(ownerSessionID),
		UpdatedAt: now, LastActiveAt: now,
	}); err != nil {
		return fmt.Errorf("写会话索引失败: %w", err)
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
	s.publishBoardEvent("dot.board.cancelled", "", map[string]any{
		"dot_id": params.ActorDotID, "dispatch_id": params.DispatchID,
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
	return &contracthub.DotResumeWorkerResult{Resumed: true}, nil
}
