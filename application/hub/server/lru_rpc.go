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

// 线上形状集中在 `contract/hub/session.go`（W4/M2 把驱动面接上后，同一份 JSON
// 有了第二个读者）——这里只留 handler。

// handleSessionEvict 是驱动显式淘汰（§4.2 `session.evict`）。
//
// busy → `SESSION_BUSY{reasons}`（错误体里带原因词表）：这是**唯一**允许
// 打断"我自己不想淘汰"的语义——人想腾内存，但板子不能因此杀掉正在跑的回合。
func handleSessionEvict(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionRefParams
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
		return &contracthub.SessionEvictResult{Evicted: true, State: string(contracthub.SessionStateDormant)}, nil
	}
	return &contracthub.SessionEvictResult{Evicted: true, Epoch: upid.Epoch, State: string(contracthub.SessionStateDormant)}, nil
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
// sessionPinParams / sessionPinResult 见 `contract/hub/session.go`。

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
	var params contracthub.SessionPinParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, frame.Method+" 参数无法解析: "+err.Error(),
			"参数形如 {\"session_id\":\"s-…\",\"reason\":\"…\"}")
	}
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound, frame.Method+" 缺少 session_id",
			"pin/unpin 必须指名会话")
	}
	// 存在性先行（与改动前逐字同码）：pin 一个不存在的会话要回 SESSION_NOT_FOUND，
	// 让驱动能区分「路到了业务」与「路没通」。
	if _, err := s.opts.Index.Get(ctx, sessionID); err != nil {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound,
			fmt.Sprintf("会话 %q 不在索引里", sessionID),
			"先用 session.list 确认会话 ID")
	}
	if err := s.applyUserPinned(ctx, sessionID, pinned); err != nil {
		return nil, protocolError(LocalCodeBadFrame, frame.Method+" 失败: "+err.Error(),
			"索引实现拒绝了这一行；看错误里的校验项")
	}
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound,
			fmt.Sprintf("会话 %q 不在索引里", sessionID),
			"先用 session.list 确认会话 ID")
	}
	return &contracthub.SessionPinResult{Session: entry, Pinned: pinned}, nil
}

// applyUserPinned 是 user_pinned 记账的**唯一**写入口：读行 → 增删
// PinReasonUserPinned → 写回。三个调用方共用这一份（驱动 session.pin/unpin、
// 宿主 host.register 的自我钉住 v26——判据与顺序只有这一份实现）。
func (s *Server) applyUserPinned(ctx context.Context, sessionID string, pinned bool) error {
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return err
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
	return s.opts.Index.Put(ctx, entry)
}

// sessionResumeResult 见 `contract/hub/session.go`。

// handleSessionResume 是驱动显式唤醒（§4.2 `session.resume`）。
//
// 它和 turn.on 的唤醒走**同一条**路径（s.Wake）：两条路各写一遍拉起逻辑，
// 迟早会出现"一条会等注册、另一条不等"的分叉。
func handleSessionResume(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionRefParams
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
	return &contracthub.SessionResumeResult{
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
	case errors.Is(err, ErrLaunchFailed):
		return protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 拉起宿主失败: %v", sessionID, err),
			"检查该 Dot 绑定的身份包（Plugin）是否已安装，或在联系人运维卡里重选有效身份包后保存")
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
	// Durable is asserted by the producing sessiond after it has written the
	// local session fact. The hub mirrors residency state and never writes a
	// second approval event.
	Durable bool `json:"durable,omitempty"`
	// Interaction 是待决项的线上投影（question/options/risk/tool/preview/timeout）。
	// 可选：旧宿主只带 decision_id 时板子仍记"决策点开着"，但驱动渲染不出选项表，
	// 于是无法裁决——所以新宿主必须带（见 boot/sessiond_host.go 的 ReportApprovalOpen）。
	Interaction *contracthub.InteractionView `json:"interaction,omitempty"`
	// 关闭时带选了哪个选项（板不解释业务，只记"这个决策点结案了"）。
	OptionID string `json:"option_id,omitempty"`
}

// handleHostApprovalOpen 把会话钉成 awaiting_approval（淘汰会让决策点消失）。
//
// approval.opened 的持久事实由 sessiond 先写进自己的会话日志；hub 这里只镜像
// 派生驻留状态，不再替宿主写第二份审批事件。回执里的 `durable` 来自生产者断言。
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
	durable := params.Durable
	s.residency.NoteApproval(upid.SessionID, params.DecisionID, true)
	// 待决项的可读投影：没有它，驱动只能显示"等你审批"四个字，
	// interaction.answer 也就没有合法选项可传（人拍不了板）。
	s.residency.NotePrompt(upid.SessionID, params.DecisionID, params.Interaction)
	// 目录行的 approval_count/status 变了：通知显示面重读（同一份合并窗口，
	// 与状态事实共用；不新增第二种广播）。
	s.scheduleStatusBroadcast(upid.SessionID)
	s.logf("approval.open: session=%s decision=%s durable=%v", upid.SessionID, params.DecisionID, durable)
	return map[string]any{
		"pinned": true, "reason": string(contracthub.BusyReasonAwaitingApproval), "durable": durable,
	}, nil
}

// handleHostApprovalClosed 结案（解 pin）。
//
// approval.closed 的持久事实由 sessiond 负责；hub 只解派生驻留状态。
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
	durable := params.Durable
	s.residency.NoteApproval(upid.SessionID, params.DecisionID, false)
	// 结案：待决项的投影必须一起消失，否则驱动会拿到一条已经无效的决策点。
	s.residency.ClearPrompt(upid.SessionID, params.DecisionID)
	s.scheduleStatusBroadcast(upid.SessionID)
	s.logf("approval.closed: session=%s decision=%s option=%s durable=%v",
		upid.SessionID, params.DecisionID, params.OptionID, durable)
	return map[string]any{"pinned": false, "durable": durable}, nil
}

// hostSubsessionParams 是 host.subsession.spawned / exited 的参数：**直接用契约里的那一份**。
//
// 这个别名是 m0 文档 §3.1「消除两端各写一遍的形状」的落点：改动前这里是匿名 struct
// （`Sub{SubID,PID,Epoch}`），宿主侧另有一份自由 map，同一个载荷形状写在两处就是
// 这类字段最典型的漂移源。现在形状只在 `contract/hub/subsession.go` 有一份定义：
// `git grep "sub_id,omitempty"` 只命中契约里的那一处（`SubsessionIdentity.SubID`）。
type hostSubsessionParams = contracthub.HostSubsessionParams

// handleHostSubsessionSpawned 让父会话进入 subsession_alive（淘汰会连坐子会话），
// 并把这条子进程的身份写进索引投影（m0 §6.3）。
//
// 三条口径（m0 §3.4 逐字，实现时不许"顺手"改坏）：
//  1. `sub` 整段缺席 = 老宿主：只记账不登记，**不报参数错**，与改动前逐字等价；
//  2. `SubsessionCount` 仍由 ±delta 维护，**身份字段不参与计数**；
//  3. 同一 `(session_id, sub_id)` 重复上报只更新身份、不再 +1（否则重投会放大计数）。
func handleHostSubsessionSpawned(_ context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	upid, identity, refused := decodeSubsessionParams(frame, "host.subsession.spawned")
	if refused != nil {
		return nil, refused
	}
	ctx := context.Background()
	if err := identity.Validate(); err != nil {
		// 形状非法的身份段**不报错**，只降级成"未上报身份"：整条事实（连同计数）
		// 因为一个 pid=-1 被拒，比丢几个身份字段更坏，也与 §3.2 的兼容取向相反。
		s.logf("subsession.spawned: session=%s 身份段形状非法，按未上报处理（只计数）: %v",
			upid.SessionID, err)
		identity = contracthub.SubsessionIdentity{}
	}
	if strings.TrimSpace(identity.SubID) == "" {
		// 老宿主口径（§3.2 兼容表第一行）：照旧 noteSubsession + 计数 +1。
		s.residency.NoteSubsession(upid.SessionID, true)
		s.bumpSubsessionCount(ctx, upid.SessionID, 1)
		s.logf("subsession.spawned: session=%s sub=(未上报)", upid.SessionID)
		return map[string]any{"accepted": true}, nil
	}
	added := s.upsertSubsession(ctx, upid.SessionID, identity)
	// 进程内的 busy 记账同样按 sub_id 去重：索引写失败时 busy 判定也不能被重投放大。
	s.residency.NoteSubsessionIdentified(upid.SessionID, identity.SubID, true)
	s.logf("subsession.spawned: session=%s sub=%s pid=%d epoch=%d role=%s kind=%s new=%v",
		upid.SessionID, identity.SubID, identity.PID, identity.Epoch, identity.Role, identity.Kind, added)
	return map[string]any{"accepted": true}, nil
}

// handleHostSubsessionExited 子会话退出（计数减一，降到 0 才不再 busy）。
//
// `sub` 缺席（老宿主）依然合法：只按 ±delta 减一，与改动前逐字等价；
// 带 `sub_id` 时按它移除那条投影（§3.4 末行：exited 不要求带身份）。
func handleHostSubsessionExited(_ context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	upid, identity, refused := decodeSubsessionParams(frame, "host.subsession.exited")
	if refused != nil {
		return nil, refused
	}
	ctx := context.Background()
	subID := strings.TrimSpace(identity.SubID)
	if subID == "" {
		s.residency.NoteSubsession(upid.SessionID, false)
		s.bumpSubsessionCount(ctx, upid.SessionID, -1)
		s.logf("subsession.exited: session=%s sub=(未上报)", upid.SessionID)
		return map[string]any{"accepted": true}, nil
	}
	s.residency.NoteSubsessionIdentified(upid.SessionID, subID, false)
	removed := s.removeSubsession(ctx, upid.SessionID, subID)
	if !removed {
		// 投影里找不到这一条（重投的 exited，或索引那一行当时不在）：仍按老口径减一。
		// 失效方向选"能归零"——计数卡在 >0 会让一个其实没有子会话的会话永远 busy、
		// 永远躲过 LRU，比偶发少一个读数更坏。
		s.bumpSubsessionCount(ctx, upid.SessionID, -1)
	}
	s.logf("subsession.exited: session=%s sub=%s removed=%v", upid.SessionID, subID, removed)
	return map[string]any{"accepted": true}, nil
}

// decodeSubsessionParams 只校验**父宿主身份**：`sub` 整段为空是合法的老宿主形状
// （§3.2 兼容表第一行），因此这里不对它报参数错。
func decodeSubsessionParams(frame contracthub.Frame, method string) (contracthub.UPID, contracthub.SubsessionIdentity, *contracthub.ProtocolError) {
	var params hostSubsessionParams
	if err := frame.DecodeParams(&params); err != nil {
		return contracthub.UPID{}, contracthub.SubsessionIdentity{},
			protocolError(LocalCodeBadFrame, method+" 参数无法解析: "+err.Error(),
				`参数形如 {"upid":{...},"sub":{"sub_id":"…","pid":…,"role":"…","kind":"…"}}`)
	}
	upid := params.UPID.Normalize()
	if err := upid.Validate(); err != nil {
		return contracthub.UPID{}, contracthub.SubsessionIdentity{},
			protocolError(LocalCodeBadFrame, method+" 的 upid 非法: "+err.Error(),
				"子会话是父会话的活，必须带父宿主完整 UPID（身份段 sub 可整段缺席，父宿主身份不行）")
	}
	return upid, params.Sub, nil
}

// ---- 索引投影：子进程身份的登记与移除（m0 §6.3） ---------------------------

// upsertSubsession 把一条子进程身份写进父会话的索引投影，返回"是不是新的一条"。
//
// 一次 Get/Put 里同时办三件事：身份更新、`SubsessionCount` +1（仅新增）、摘要追加。
// 拆成两次读写会留下"计数已加、身份没落"这个可观察的中间态。
func (s *Server) upsertSubsession(ctx context.Context, sessionID string, incoming contracthub.SubsessionIdentity) bool {
	return s.upsertSubsessionWith(ctx, sessionID, incoming, true, nil)
}

// upsertSubsessionWith 是 upsertSubsession 的**同一份**读改写骨架，多两格开关：
//   - createIfMissing：找不到那条摘要时要不要新建一条。`spawned` / 子进程 register
//     建（它们是"这个子进程存在"的第一手事实）；`host.subsession.progress` **不建**
//     ——进度只是既有子进程的一格状态，凭空造一行会让 `SubsessionCount` 与投影对不上
//     （新建那一支按口径要 +1，而进度**不许参与计数**）；
//   - apply：写盘前对目标摘要再做一次就地修改，返回 false 表示"这一帧没有新事实"，
//     此时**一个字节都不写**（progress 的 (sub_id, seq) 去重就落在这里）。
//
// 为什么不让调用方各写一遍 Get/改/Put：那样就有第二条"往投影里写子进程"的路径，
// 而一致的那个不变量（身份只并、计数只由 ±delta 走）会分散在两处维护。
func (s *Server) upsertSubsessionWith(ctx context.Context, sessionID string,
	incoming contracthub.SubsessionIdentity, createIfMissing bool,
	apply func(*contracthub.SubsessionSummary) bool) bool {
	if s.opts.Index == nil || strings.TrimSpace(incoming.SubID) == "" {
		return false
	}
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		// 索引里没有这一行（尚未索引 / 已被淘汰）：投影无处可落，busy 记账仍在进程内。
		return false
	}
	entry = entry.Clone()
	now := s.opts.Now().UTC()
	for index := range entry.Subsessions {
		if entry.Subsessions[index].SubID != incoming.SubID {
			continue
		}
		summary := &entry.Subsessions[index]
		summary.SubsessionIdentity = mergeSubsessionIdentity(summary.SubsessionIdentity, incoming)
		if apply != nil && !apply(summary) {
			// 重投的同一份事实（progress 的 (sub_id, seq) 重复 / seq 倒退）：
			// **不写盘**——投影与计数逐字不变，才谈得上幂等。
			return false
		}
		summary.UpdatedAt = &now
		if putErr := s.opts.Index.Put(ctx, entry); putErr != nil {
			s.logf("子进程身份写入失败（session=%s sub=%s）：%v", sessionID, incoming.SubID, putErr)
		}
		return false
	}
	if !createIfMissing {
		return false
	}
	created := contracthub.SubsessionSummary{SubsessionIdentity: incoming, UpdatedAt: &now}
	if apply != nil {
		apply(&created)
	}
	entry.Subsessions = append(entry.Subsessions, created)
	entry.SubsessionCount++
	if putErr := s.opts.Index.Put(ctx, entry); putErr != nil {
		s.logf("子进程身份写入失败（session=%s sub=%s）：%v", sessionID, incoming.SubID, putErr)
	}
	return true
}

// mergeSubsessionIdentity 把后来的身份段并到已有那一条上：**非空才覆盖**。
//
// 同一格有两个来源：父宿主的 `spawned` 上报（role/kind/work_item_id 齐全）与子进程
// 自己的 `host.register`（pid/epoch 才是权威）。先到先得的字段不许被一个空值抹掉，
// 否则同一条投影会在两次上报之间来回抖。
func mergeSubsessionIdentity(existing, incoming contracthub.SubsessionIdentity) contracthub.SubsessionIdentity {
	merged := existing
	if incoming.SubID != "" {
		merged.SubID = incoming.SubID
	}
	if incoming.PID > 0 {
		merged.PID = incoming.PID
	}
	if incoming.Epoch > 0 {
		merged.Epoch = incoming.Epoch
	}
	if incoming.Role != "" {
		merged.Role = incoming.Role
	}
	if incoming.Kind != "" {
		merged.Kind = incoming.Kind
	}
	if incoming.ParentUPID != "" {
		merged.ParentUPID = incoming.ParentUPID
	}
	if incoming.WorkItemID != "" {
		merged.WorkItemID = incoming.WorkItemID
	}
	return merged
}

// removeSubsession 按 sub_id 从索引投影里移除一条，返回"是否真的移除了一条"。
func (s *Server) removeSubsession(ctx context.Context, sessionID, subID string) bool {
	if s.opts.Index == nil {
		return false
	}
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return false
	}
	entry = entry.Clone()
	kept := make([]contracthub.SubsessionSummary, 0, len(entry.Subsessions))
	removed := false
	for _, summary := range entry.Subsessions {
		if summary.SubID == subID {
			removed = true
			continue
		}
		kept = append(kept, summary)
	}
	if !removed {
		return false
	}
	entry.Subsessions = kept
	if entry.SubsessionCount > 0 {
		entry.SubsessionCount--
	}
	if putErr := s.opts.Index.Put(ctx, entry); putErr != nil {
		s.logf("子进程身份移除失败（session=%s sub=%s）：%v", sessionID, subID, putErr)
	}
	return true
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
