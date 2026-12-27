package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 P5（`wi-p5-orphan`）的**孤儿审批人工处置口**在板侧的实现：
//
//	orphan.list     盘上未结案、而开它的宿主已经不在的审批（带判定依据）
//	orphan.dispose  人对其中一笔的处置：作废（void）/ 重新挂上（reattach）
//
// 三条纪律（判据直接测它们）：
//
//  1. **不替人拍板**：作废写 `approval.voided` + 账本 `orphan_dispose{void}`，
//     绝不写 `approval.closed{approve|deny}`。人说的是"这张卡我不等了"，
//     不是"同意"。
//  2. **不静默过期**：本文件里没有任何"开了多久就作废"的分支。list 用的
//     `OrphanApprovals` 只看两条事实（盘上未结案 + 开卡宿主不在），时间只进读数。
//  3. **先入账、再改状态**：账本写失败就整个处置失败（不改内存、不写盘面事实）。
//     反过来（先改状态、账本再说）会出现"人以为自己处置过了，账本里查不到"，
//     而账本是 append-only 的：那种缺口补不回来。
//
// 另外一条边界：**处置口不是裁决口的旁路**。开卡宿主还活着时这里显式拒绝，
// 并把人送回 `interaction.answer`——否则"作废"就成了绕过正常审批的后门。

// LocalCodeLedgerFailed 表示决策账本写失败（不是协议错误，不进 13 个码）。
//
// 为什么不复用 READ_FAILED：读失败重试可能有救；"人的处置没记进账本"是
// 必须让人看见的事——它不是"稍后再试"的问题，是"这次处置没发生"。
const LocalCodeLedgerFailed = "LEDGER_FAILED"

// handleOrphanList 列出孤儿审批。
//
// 它只读两处事实：每个会话的事件库（盘面）与板的路由表（活宿主）。不读内存
// 记账——内存里那张卡可能是本进程刚收到的 open，重启后要能给出同样的答案。
func handleOrphanList(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	if s.opts.EventHistory == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			fmt.Sprintf("orphan.list 需要事件库来判断“盘上还有没有未结案的审批”（%v）", apphub.ErrOrphanLedgerNotWired),
			"hub 需要以数据根启动（--store-path 装配事件库）；没有盘面事实就无法回答“谁是孤儿”")
	}
	entries, err := s.opts.Index.List(ctx)
	if err != nil {
		return nil, protocolError(LocalCodeReadFailed, "orphan.list 读会话索引失败: "+err.Error(),
			"索引是派生数据，可以从 store 重建；持续失败看 hub 日志")
	}
	live := s.liveHostUPIDs()
	now := s.opts.Now().UTC()
	result := contracthub.OrphanListResult{
		Approvals:   []contracthub.OrphanApproval{},
		GeneratedAt: now,
	}
	sessions := make([]contracthub.SessionApprovals, 0, len(entries))
	for _, entry := range entries {
		events, tailErr := s.opts.EventHistory.Tail(ctx, entry.SessionID)
		if tailErr != nil {
			// 单条会话读不出来不影响其余会话，但必须如实报出来：
			// 一块"看起来没有孤儿"的板子，和一块"读不出来"的板子，差别很大。
			result.Failures = append(result.Failures,
				fmt.Sprintf("会话 %s 的时间线读不出来：%v", entry.SessionID, tailErr))
			continue
		}
		facts := contracthub.OpenBusyFacts(events)
		dispositions, dispositionErr := s.orphanDispositions(ctx, entry.SessionID)
		if dispositionErr != nil {
			result.Failures = append(result.Failures,
				fmt.Sprintf("会话 %s 的处置账本读不出来：%v", entry.SessionID, dispositionErr))
			continue
		}
		facts.OpenApprovals = applyOrphanDispositions(facts.OpenApprovals, dispositions)
		if len(facts.OpenApprovals) == 0 {
			continue
		}
		sessions = append(sessions, contracthub.SessionApprovals{
			SessionID: entry.SessionID,
			Approvals: facts.OpenApprovals,
		})
	}
	for _, approval := range contracthub.OrphanApprovals(sessions, live, now) {
		if approval.Reattached {
			// 人已经认领过：它继续挂着等人拍板，但不再算无主。
			result.Claimed = append(result.Claimed, approval)
			continue
		}
		result.Approvals = append(result.Approvals, approval)
	}
	s.logf("orphan.list: 待处置 %d 笔、已认领 %d 笔、活宿主 %d 个、读失败 %d 条",
		len(result.Approvals), len(result.Claimed), len(live), len(result.Failures))
	return &result, nil
}

// handleOrphanDispose 处置一笔孤儿审批（作废 / 重新挂上）。
func handleOrphanDispose(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.OrphanDisposeParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "orphan.dispose 参数无法解析: "+err.Error(),
			`参数形如 {session_id, decision_id, action: "void"|"reattach", reason?, actor?, surface?}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(),
			`action 只能是 void（作废）或 reattach（仍有效、重新挂上）；params 形如 {session_id, decision_id, action, reason?}`)
	}
	if s.opts.EventHistory == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			"orphan.dispose 需要事件库来核对这笔审批的盘面事实（本进程没装配事件库）",
			"hub 需要以数据根启动（--store-path 装配事件库）")
	}
	if s.opts.OrphanLedger == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			fmt.Sprintf("orphan.dispose 需要决策账本落点（%v）", apphub.ErrOrphanLedgerNotWired),
			"处置必须入账；没有账本就不许改状态（否则重启后这张卡会复活，而人以为自己处理过了）")
	}

	// ① 盘面事实：这笔到底还开着吗？开卡的是谁？
	approval, protocol := s.openApproval(ctx, params.SessionID, params.DecisionID)
	if protocol != nil {
		return nil, protocol
	}
	// ② 孤儿判定：宿主还活着的卡不许从这里处置（那不是孤儿，是还在等的决策点）。
	live := s.liveHostUPIDs()
	orphans := contracthub.OrphanApprovals([]contracthub.SessionApprovals{{
		SessionID: params.SessionID,
		Approvals: []contracthub.OpenApproval{*approval},
	}}, live, s.opts.Now().UTC())
	if len(orphans) == 0 {
		return nil, protocolError(LocalCodeBadFrame,
			fmt.Sprintf("会话 %q 的决策点 %q 不是孤儿：开它的宿主仍在活宿主表里（当前活宿主 %d 个）",
				params.SessionID, params.DecisionID, len(live)),
			"这张卡有人管：请走 interaction.answer 正常裁决；只有“开卡宿主已经不在”的卡才走 orphan.dispose")
	}
	basis := orphans[0].Basis

	// ③ 先入账：人拍的这个板必须落成事实，否则整件事不算发生。
	ledgerID, ledgerErr := s.opts.OrphanLedger.RecordOrphanDispose(ctx, apphub.OrphanDisposeRequest{
		SessionID:   params.SessionID,
		DecisionID:  params.DecisionID,
		Action:      params.Action,
		Reason:      params.Reason,
		Actor:       firstNonEmpty(params.Actor, params.Surface, "user"),
		Surface:     params.Surface,
		OpenedAt:    approval.OpenedAt,
		OpenedSeq:   approval.OpenedSeq,
		HostUPID:    basis.OpenerHost,
		Interaction: approval.Interaction,
		At:          s.opts.Now().UTC(),
	})
	if ledgerErr != nil {
		return nil, protocolError(LocalCodeLedgerFailed,
			fmt.Sprintf("决策账本写入失败，本次处置未生效: %v", ledgerErr),
			"日志/审计必须能回答“谁在什么信息下拍了什么板”；账本写不进去时板子不改状态，请修好账本落点后重试")
	}

	// ④ 再落盘面事实（重启后作废不复活、认领不重复问人），最后推给观察者。
	kind := contracthub.HostEventApprovalVoided
	if params.Action == contracthub.OrphanActionReattach {
		kind = contracthub.HostEventApprovalReattached
	}
	payload := contracthub.ApprovalDispositionPayload{
		DecisionID: params.DecisionID,
		Action:     params.Action,
		Actor:      firstNonEmpty(params.Actor, params.Surface, "user"),
		Reason:     params.Reason,
		LedgerID:   ledgerID,
	}
	durable := true // The decision ledger is the durable write for this fact.
	delivered := s.publishHostFactLive(ctx, params.SessionID, kind, payload)

	// ⑤ 内存记账与投影：作废要让它彻底消失；重新挂上要保证它还在卡片上。
	note := ""
	rewoken := false
	if params.Action == contracthub.OrphanActionVoid {
		s.residency.NoteApproval(params.SessionID, params.DecisionID, false)
		s.residency.ClearPrompt(params.SessionID, params.DecisionID)
		note = "已作废：这张卡不再算数，会话不再被它挡住（结论只在账本 orphan_dispose 行里，没有替人写同意/拒绝）"
	} else {
		s.residency.NoteApproval(params.SessionID, params.DecisionID, true)
		if approval.Interaction != nil {
			s.residency.NotePrompt(params.SessionID, params.DecisionID, approval.Interaction)
		}
		note = "已重新挂上：卡片继续等人拍板（会话仍被 awaiting_approval 挡着，这是人明确要求的结果）"
		if s.opts.Launcher != nil {
			if _, wakeErr := s.Wake(ctx, params.SessionID, "orphan.reattach"); wakeErr != nil {
				note += fmt.Sprintf("；拉起宿主失败：%v（卡片保持挂着，宿主重连后仍可裁决）", wakeErr)
			} else {
				rewoken = true
				note += "；已为该会话申请拉起新宿主"
			}
		} else {
			note += "；本板没有装配宿主启动器，卡片保持挂着等人（宿主重连后可裁决）"
		}
	}
	if !durable {
		note += "；**盘面事实没写进去**（durable=false）：账本里已有这次处置，但重启后这张卡会再出现"
	}
	if !delivered {
		note += "；实时处置事件未送到当前观察者（账本已落，重启/重连后按账本收敛）"
	}
	s.logf("orphan.dispose: session=%s decision=%s action=%s ledger=%s durable=%v rewoken=%v（依据：%s）",
		params.SessionID, params.DecisionID, params.Action, ledgerID, durable, rewoken, basis.Reason())
	return &contracthub.OrphanDisposeResult{
		Accepted:   true,
		SessionID:  params.SessionID,
		DecisionID: params.DecisionID,
		Action:     params.Action,
		LedgerID:   ledgerID,
		Durable:    durable,
		Rewoken:    rewoken,
		Note:       note,
	}, nil
}

// openApproval 从盘面折出指定决策点的**未结案**事实。
//
// 找不到就显式拒绝（已结案 / 已作废 / 从没开过，三者对人是同一件事：这张卡没了），
// 绝不"当成已处置、静默回 accepted"——那会让人以为自己刚刚点了什么。
func (s *Server) openApproval(ctx context.Context, sessionID, decisionID string) (*contracthub.OpenApproval, *contracthub.ProtocolError) {
	events, err := s.opts.EventHistory.Tail(ctx, sessionID)
	if err != nil {
		return nil, protocolError(LocalCodeReadFailed,
			fmt.Sprintf("orphan.dispose 读会话 %q 的时间线失败: %v", sessionID, err),
			"盘面读不出来就无法判断这张卡还在不在；可重试，持续失败看 hub 日志与数据根")
	}
	target := strings.TrimSpace(decisionID)
	dispositions, err := s.orphanDispositions(ctx, sessionID)
	if err != nil {
		return nil, protocolError(LocalCodeReadFailed,
			fmt.Sprintf("orphan.dispose 读处置账本失败: %v", err),
			"账本是处置事实的唯一写入口；读不出来就无法判断这张卡是否已被处理")
	}
	for _, approval := range applyOrphanDispositions(
		contracthub.OpenBusyFacts(events).OpenApprovals, dispositions,
	) {
		if approval.DecisionID == target {
			found := approval
			return &found, nil
		}
	}
	return nil, protocolError(contracthub.ErrCodeSessionNotFound,
		fmt.Sprintf("会话 %q 的盘面上没有未结案的决策点 %q（已经结案、已作废，或从未开过）", sessionID, decisionID),
		"先 orphan.list 取最新的孤儿清单；已处置过的决策点不能重复处置（账本 append-only，不能改历史）")
}

func (s *Server) orphanDispositions(ctx context.Context, sessionID string) ([]apphub.OrphanDisposition, error) {
	if s == nil || s.opts.OrphanLedger == nil {
		return []apphub.OrphanDisposition{}, nil
	}
	return s.opts.OrphanLedger.ListOrphanDispositions(ctx, sessionID)
}

func applyOrphanDispositions(
	approvals []contracthub.OpenApproval,
	dispositions []apphub.OrphanDisposition,
) []contracthub.OpenApproval {
	if len(approvals) == 0 || len(dispositions) == 0 {
		return approvals
	}
	byID := make(map[string]*contracthub.OpenApproval, len(approvals)*2)
	out := append([]contracthub.OpenApproval(nil), approvals...)
	for index := range out {
		byID[out[index].DecisionID] = &out[index]
		byID["approval-"+out[index].DecisionID] = &out[index]
	}
	for _, disposition := range dispositions {
		approval := byID[disposition.DecisionID]
		if approval == nil {
			continue
		}
		switch disposition.Action {
		case contracthub.OrphanActionVoid:
			delete(byID, disposition.DecisionID)
			if approval != nil {
				delete(byID, approval.DecisionID)
				delete(byID, "approval-"+approval.DecisionID)
			}
		case contracthub.OrphanActionReattach:
			approval.Reattached = true
		}
	}
	filtered := make([]contracthub.OpenApproval, 0, len(byID))
	for _, approval := range approvals {
		current, open := byID[approval.DecisionID]
		if open {
			filtered = append(filtered, *current)
		}
	}
	return filtered
}

func (s *Server) publishHostFactLive(ctx context.Context, sessionID, kind string, payload any) bool {
	if s == nil || s.opts.Push == nil {
		return false
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		s.logf("host fact encode failed (session=%s kind=%s): %v", sessionID, kind, err)
		return false
	}
	result, err := apphub.PublishHostLiveEvents(ctx, s.opts.Push,
		contracthub.UPID{SessionID: sessionID}.Normalize(),
		[]contracthub.HostLiveEvent{{Kind: kind, At: s.opts.Now().UTC(), Payload: raw}},
		s.opts.Now().UTC(),
	)
	if err != nil || result.Accepted != 1 {
		s.logf("host fact publish failed (session=%s kind=%s): %v", sessionID, kind, err)
		return false
	}
	return true
}

// liveHostUPIDs 取板上当前登记的活宿主（含同一会话的多条连接）。
//
// 口径：路由表里还有一条连接就算它活着。宁可选"活着"——判错的方向必须是
// "不把有主的卡当孤儿"，因为相反的错会让人作废一张其实还能裁的卡。
func (s *Server) liveHostUPIDs() []contracthub.UPID {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	out := make([]contracthub.UPID, 0, len(s.hosts))
	for _, bindings := range s.hosts {
		for conn, binding := range bindings {
			if conn == nil {
				continue
			}
			out = append(out, binding.upid.Normalize())
		}
	}
	return out
}
