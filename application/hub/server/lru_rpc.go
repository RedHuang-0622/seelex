package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-p3-lru 的**方法面**：session.evict / pin / unpin / resume 与
// 宿主侧的四个"不可淘汰理由"上报口（approval.open/closed、subsession.spawned/exited）。
//
// 每个处理器都必须显式拒绝而不是静默成功（与 P1 的取向一致）：淘汰一个 busy 的
// 会话、pin 一个不存在的会话，都要让驱动看见"没做"，而不是给一个 ok。

// sweepTrigger 判断某方法在处理前是否顺手做一次 LRU 收尾。
//
// 只列**驱动面**方法：宿主的心跳/append 不触发（那会让一个繁忙会话把别的会话
// 反复扫一遍，而且宿主侧本来就有自己的生命周期）。
func sweepTrigger(method string) bool {
	switch method {
	case contracthub.MethodSessionList, contracthub.MethodBoardState,
		contracthub.MethodSessionCreate, contracthub.MethodSessionResume,
		contracthub.MethodSessionEvict, contracthub.MethodSessionPin,
		contracthub.MethodSessionUnpin, contracthub.MethodTurnOn, contracthub.MethodTurnOff:
		return true
	}
	return false
}

// sessionRefParams 是只带一个会话 ID 的参数形状（evict / resume）。
type sessionRefParams struct {
	SessionID string `json:"session_id"`
}

// sessionEvictResult 是 session.evict 的回执。
type sessionEvictResult struct {
	Evicted bool   `json:"evicted"`
	Epoch   uint64 `json:"epoch"`
	State   string `json:"state"`
}

// handleSessionEvict 是驱动显式淘汰（§4.2 `session.evict`）。
//
// busy → `SESSION_BUSY{reasons}`（错误体里带原因词表）：这是**唯一**允许
// 打断"我自己不想淘汰"的语义——人想腾内存，但板子不能因此杀掉正在跑的回合。
func handleSessionEvict(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params sessionRefParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.evict 参数无法解析: "+err.Error(),
			"参数形如 {\"session_id\":\"s-…\"}")
	}
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound, "session.evict 缺少 session_id",
			"淘汰必须指名会话：板不会替你猜一个")
	}
	upid, _, bound := s.hostBindingOf(sessionID)
	if err := s.evict(ctx, sessionID, apphub.EvictionRequested); err != nil {
		var busy *SessionBusyError
		if errors.As(err, &busy) {
			return nil, protocolError(contracthub.ErrCodeSessionBusy,
				busy.Error(),
				busyRemedy(busy.Reasons))
		}
		if errors.Is(err, apphub.ErrSessionNotFound) {
			return nil, protocolError(contracthub.ErrCodeSessionNotFound,
				fmt.Sprintf("会话 %q 不在索引里", sessionID),
				"先用 session.list 看现有会话；索引是派生数据，重启后由冷启动扫盘重建")
		}
		return nil, protocolError(contracthub.ErrCodeHostUnreachable, "淘汰失败: "+err.Error(),
			"宿主可能已经退出：稍后重试；失败不影响写权（租约到期由 TTL 兜底）")
	}
	if !bound {
		// 本来就没有活宿主：这是幂等成功（"已经不在内存里"就是淘汰想要的结果），
		// 但回执里如实说明 epoch=0（没有哪一任被结束）。
		return &sessionEvictResult{Evicted: true, State: string(contracthub.SessionStateDormant)}, nil
	}
	return &sessionEvictResult{Evicted: true, Epoch: upid.Epoch, State: string(contracthub.SessionStateDormant)}, nil
}

// busyRemedy 把 busy 理由翻成"人下一步该做什么"。
func busyRemedy(reasons []contracthub.BusyReason) string {
	names := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		names = append(names, string(reason))
	}
	return "会话正忙（" + strings.Join(names, ",") + "）：等回合结束 / 收掉后台作业 / 答复审批 / 等子会话退出，或 session.unpin 后再试"
}

// sessionPinParams 是 session.pin / unpin 的参数。
type sessionPinParams struct {
	SessionID string `json:"session_id"`
	Reason    string `json:"reason,omitempty"`
}

// sessionPinResult 是 pin / unpin 的回执（把结果行交回去，驱动不必再问一次）。
type sessionPinResult struct {
	Session contracthub.SessionEntry `json:"session"`
	Pinned  bool                     `json:"pinned"`
}

// handleSessionPin 把会话钉住（user_pinned：不因 LRU 退场）。
//
// 注意：pin **不改** LastActiveAt。它是"人给的决定"，不是"会话在被使用"——
// 混在一起会让一个钉住但没人看的会话永远排在最前，淘汰顺序失去意义。
func handleSessionPin(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	return s.setPinned(ctx, frame, true)
}

// handleSessionUnpin 去掉用户 pin（其它 pin 来源如 awaiting_approval 不受影响）。
func handleSessionUnpin(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	return s.setPinned(ctx, frame, false)
}

func (s *Server) setPinned(ctx context.Context, frame contracthub.Frame, pinned bool) (any, *contracthub.ProtocolError) {
	var params sessionPinParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, frame.Method+" 参数无法解析: "+err.Error(),
			"参数形如 {\"session_id\":\"s-…\",\"reason\":\"…\"}")
	}
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound, frame.Method+" 缺少 session_id",
			"pin/unpin 必须指名会话")
	}
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound,
			fmt.Sprintf("会话 %q 不在索引里", sessionID),
			"先用 session.list 确认会话 ID")
	}
	entry = entry.Clone()
	reasons := make([]contracthub.PinReason, 0, len(entry.PinReasons)+1)
	for _, reason := range entry.PinReasons {
		if reason == contracthub.PinReasonUserPinned {
			continue
		}
		reasons = append(reasons, reason)
	}
	if pinned {
		reasons = append(reasons, contracthub.PinReasonUserPinned)
	}
	entry.PinReasons = reasons
	entry.UpdatedAt = s.opts.Now().UTC()
	if putErr := s.opts.Index.Put(ctx, entry); putErr != nil {
		return nil, protocolError(LocalCodeBadFrame, "写索引失败: "+putErr.Error(),
			"索引实现拒绝了这一行；看错误里的校验项")
	}
	return &sessionPinResult{Session: entry, Pinned: pinned}, nil
}

// sessionResumeResult 是 session.resume 的回执。
type sessionResumeResult struct {
	SessionID string           `json:"session_id"`
	UPID      contracthub.UPID `json:"upid"`
	State     string           `json:"state"`
	Epoch     uint64           `json:"epoch"`
}

// handleSessionResume 是驱动显式唤醒（§4.2 `session.resume`）。
//
// 它和 turn.on 的唤醒走**同一条**路径（s.Wake）：两条路各写一遍拉起逻辑，
// 迟早会出现"一条会等注册、另一条不等"的分叉。
func handleSessionResume(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params sessionRefParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.resume 参数无法解析: "+err.Error(),
			"参数形如 {\"session_id\":\"s-…\"}")
	}
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound, "session.resume 缺少 session_id",
			"唤醒必须指名会话")
	}
	upid, err := s.Wake(ctx, sessionID, "session.resume")
	if err != nil {
		return nil, wakeFailure(err, sessionID)
	}
	return &sessionResumeResult{
		SessionID: sessionID, UPID: upid,
		State: string(contracthub.SessionStateActive), Epoch: upid.Epoch,
	}, nil
}

// wakeFailure 把唤醒错误翻成协议码 + remedy。
func wakeFailure(err error, sessionID string) *contracthub.ProtocolError {
	switch {
	case errors.Is(err, apphub.ErrSessionNotFound):
		return protocolError(contracthub.ErrCodeSessionNotFound,
			fmt.Sprintf("会话 %q 不在索引里", sessionID),
			"先用 session.list 看现有会话；索引是派生数据，冷启动会从盘上重建")
	case errors.Is(err, ErrNoLauncher):
		return protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 没有活宿主，且本板不能拉起宿主: %v", sessionID, err),
			"hub 未装配启动器（HostLauncher）：用能拉起 seelex-sessiond 的 hub 启动方式，或手工起一个宿主")
	case errors.Is(err, ErrWakeTimeout):
		return protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 的宿主没有在期限内注册: %v", sessionID, err),
			"看 seelex-sessiond 的 stderr（装配失败最常见）；会话仍是 dormant，可重试")
	default:
		return protocolError(contracthub.ErrCodeHostUnreachable, "唤醒失败: "+err.Error(),
			"看 hub 日志里这一会话的 Launch 记录")
	}
}

// ---- 宿主侧：四条 busy 理由的上报口 ----------------------------------------

// hostApprovalParams 是 host.approval.open / closed 的参数（板只关心谁、哪个决策）。
type hostApprovalParams struct {
	UPID       contracthub.UPID `json:"upid"`
	DecisionID string           `json:"decision_id"`
	// Interaction 是待决项的线上投影（question/options/risk/tool/preview/timeout）。
	// 可选：旧宿主只带 decision_id 时板子仍记"决策点开着"，但驱动渲染不出选项表，
	// 于是无法裁决——所以新宿主必须带（见 boot/sessiond_host.go 的 ReportApprovalOpen）。
	Interaction *contracthub.InteractionView `json:"interaction,omitempty"`
	// 关闭时带选了哪个选项（板不解释业务，只记"这个决策点结案了"）。
	OptionID string `json:"option_id,omitempty"`
}

// handleHostApprovalOpen 把会话钉成 awaiting_approval（淘汰会让决策点消失）。
//
// 同一笔事实还会**补写一条 approval.opened 进会话事件库**（wi-p4-busy-durable）：
// 只在内存里记一下，hub/宿主重启后这笔待批就凭空消失，LRU 会把其实还在等人的会话
// 当空闲淘汰。回执里的 `durable` 位如实说"这次有没有真的落盘"。
func handleHostApprovalOpen(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params hostApprovalParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.approval.open 参数无法解析: "+err.Error(),
			`参数形如 {"upid":{...},"decision_id":"d-…"}`)
	}
	upid := params.UPID.Normalize()
	if err := upid.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.approval.open 的 upid 非法: "+err.Error(),
			"审批必须带完整 UPID（板要把它记到那一任宿主名下）")
	}
	durable := s.emitApprovalFact(ctx, upid.SessionID, contracthub.HostEventApprovalOpened,
		contracthub.ApprovalEventPayload{
			DecisionID: params.DecisionID, Epoch: upid.Epoch,
			// 投影随事实一起落盘：没有它，重启后只剩"有一笔审批在等人"，
			// 问题和选项都丢了（v3 新增字段，老宿主留空）。
			Interaction: params.Interaction,
			// v4：把**开这张卡的那一任宿主**身份也记上。孤儿判定要能指名
			// "谁的卡"：只有 epoch 时，判断"那一任宿主还在不在"得拿会话当期号
			// 去推；带上完整 UPID（含 pid + started_at）就是机械比对。
			HostUPID: &upid,
		})
	s.noteApproval(upid.SessionID, params.DecisionID, true)
	// 待决项的可读投影：没有它，驱动只能显示"等你审批"四个字，
	// interaction.answer 也就没有合法选项可传（人拍不了板）。
	s.noteInteractionPrompt(upid.SessionID, params.DecisionID, params.Interaction)
	s.logf("approval.open: session=%s decision=%s durable=%v", upid.SessionID, params.DecisionID, durable)
	return map[string]any{
		"pinned": true, "reason": string(contracthub.BusyReasonAwaitingApproval), "durable": durable,
	}, nil
}

// handleHostApprovalClosed 结案（解 pin）。
//
// 先落"结案"事实再解内存记账：顺序反过来（先解后落）时，落盘失败会让盘上留下一笔
// 永远开着的审批，而人已经答过了。
func handleHostApprovalClosed(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params hostApprovalParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.approval.closed 参数无法解析: "+err.Error(),
			`参数形如 {"upid":{...},"decision_id":"d-…","option_id":"…"}`)
	}
	upid := params.UPID.Normalize()
	if err := upid.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.approval.closed 的 upid 非法: "+err.Error(),
			"审批结案也要带完整 UPID（分不清是哪一任宿主开的这个决策点）")
	}
	durable := s.emitApprovalFact(ctx, upid.SessionID, contracthub.HostEventApprovalClosed,
		contracthub.ApprovalEventPayload{
			DecisionID: params.DecisionID, OptionID: params.OptionID, Epoch: upid.Epoch,
		})
	s.noteApproval(upid.SessionID, params.DecisionID, false)
	// 结案：待决项的投影必须一起消失，否则驱动会拿到一条已经无效的决策点。
	s.clearInteractionPrompt(upid.SessionID, params.DecisionID)
	s.logf("approval.closed: session=%s decision=%s option=%s durable=%v",
		upid.SessionID, params.DecisionID, params.OptionID, durable)
	return map[string]any{"pinned": false, "durable": durable}, nil
}

// hostSubsessionParams 是 host.subsession.spawned / exited 的参数。
type hostSubsessionParams struct {
	UPID contracthub.UPID `json:"upid"`
	Sub  struct {
		SubID string `json:"sub_id,omitempty"`
		PID   int    `json:"pid,omitempty"`
		Epoch uint64 `json:"epoch,omitempty"`
	} `json:"sub,omitempty"`
}

// handleHostSubsessionSpawned 让父会话进入 subsession_alive（淘汰会连坐子会话）。
func handleHostSubsessionSpawned(_ context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	upid, subID, refused := decodeSubsessionParams(frame, "host.subsession.spawned")
	if refused != nil {
		return nil, refused
	}
	s.noteSubsession(upid.SessionID, true)
	// 索引里的 subsession_count 也抬一格：它是派生读数，读面（session.list）用它
	// 给人看"这个会话有几个子会话"，而 busy 判定用进程内计数（不依赖索引是否写成功）。
	s.bumpSubsessionCount(context.Background(), upid.SessionID, 1)
	s.logf("subsession.spawned: session=%s sub=%s", upid.SessionID, subID)
	return map[string]any{"accepted": true}, nil
}

// handleHostSubsessionExited 子会话退出（计数减一，降到 0 才不再 busy）。
func handleHostSubsessionExited(_ context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	upid, _, refused := decodeSubsessionParams(frame, "host.subsession.exited")
	if refused != nil {
		return nil, refused
	}
	s.noteSubsession(upid.SessionID, false)
	s.bumpSubsessionCount(context.Background(), upid.SessionID, -1)
	return map[string]any{"accepted": true}, nil
}

func decodeSubsessionParams(frame contracthub.Frame, method string) (contracthub.UPID, string, *contracthub.ProtocolError) {
	var params hostSubsessionParams
	if err := frame.DecodeParams(&params); err != nil {
		return contracthub.UPID{}, "", protocolError(LocalCodeBadFrame, method+" 参数无法解析: "+err.Error(),
			`参数形如 {"upid":{...},"sub":{"sub_id":"…"}}`)
	}
	upid := params.UPID.Normalize()
	if err := upid.Validate(); err != nil {
		return contracthub.UPID{}, "", protocolError(LocalCodeBadFrame, method+" 的 upid 非法: "+err.Error(),
			"子会话是父会话的活，必须带父宿主完整 UPID（子会话不单独领租约，D6）")
	}
	return upid, params.Sub.SubID, nil
}

// bumpSubsessionCount 在索引行上加减子会话计数（读面用；失败只记日志）。
func (s *Server) bumpSubsessionCount(ctx context.Context, sessionID string, delta int) {
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return
	}
	next := entry.SubsessionCount + delta
	if next < 0 {
		next = 0
	}
	entry.SubsessionCount = next
	if putErr := s.opts.Index.Put(ctx, entry); putErr != nil {
		s.logf("subsession_count 写入失败（session=%s）：%v", sessionID, putErr)
	}
}
