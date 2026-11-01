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

// 本文件是 P4（`wi-p4-driver-read`）的驱动只读面在板侧的实现：
//
//	session.snapshot   读会话的一屏（最新 limit 行 + 元信息 + 待决项）
//	session.history    向前翻一页（含接缝行，相邻页必然重叠）
//	interaction.answer 把人做的裁决转给持有该决策点的宿主
//
// 三条纪律：
//   - 只读：三个方法都不申请租约、不推进 epoch、不改索引——读不该改变写权；
//   - 窗口口径只有一处：limit 一律过 `contracthub.NormalizeReadLimit`，
//     回执里如实报 `window_size`（= `Options.HistoryWindow`，来自 limits.history_window）；
//   - 没装配就不假装：`Reads == nil` 时显式回 METHOD_NOT_IMPLEMENTED 并给 remedy，
//     绝不回空页（空页会被驱动显示成"这个会话没有历史"——那是假事实）。

// LocalCodeReadFailed 表示"读存储失败"（不是协议错误，不进 13 个码）。
//
// 为什么不复用 BAD_FRAME：读不出来是**存储侧**的事实，驱动重试可能有救；
// 把它说成"你写错了"会让驱动连重试都不敢。
const LocalCodeReadFailed = "READ_FAILED"

// handleSessionSnapshot 读会话的当前一屏。
func handleSessionSnapshot(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionSnapshotParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.snapshot 参数无法解析: "+err.Error(),
			"参数形如 {session_id, limit?}")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(),
			"参数形如 {session_id, limit?}；limit<=0 表示用板子的窗口大小")
	}
	entry, protocol := s.sessionEntry(ctx, params.SessionID, "session.snapshot")
	if protocol != nil {
		return nil, protocol
	}
	reads, protocol := s.sessionReads("session.snapshot")
	if protocol != nil {
		return nil, protocol
	}
	limit := contracthub.NormalizeReadLimit(params.Limit, s.opts.HistoryWindow)
	content, err := reads.Snapshot(ctx, params.SessionID, limit)
	if err != nil {
		return nil, s.readFailure("session.snapshot", err)
	}
	result := contracthub.SessionSnapshotResult{
		SessionID:   params.SessionID,
		State:       entry.State,
		Title:       firstNonEmpty(content.Title, entry.Title),
		Rows:        nonNilRows(content.Rows),
		Window:      readWindow(content, limit, s.opts.HistoryWindow),
		Interaction: s.pendingInteraction(params.SessionID),
		GeneratedAt: s.opts.Now().UTC(),
	}
	return &result, nil
}

// handleSessionHistory 向前翻一页（含接缝行）。
func handleSessionHistory(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionHistoryParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.history 参数无法解析: "+err.Error(),
			"参数形如 {session_id, before_seq?, limit?}")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(),
			"参数形如 {session_id, before_seq?, limit?}；before_seq=0 表示最新一页")
	}
	if _, protocol := s.sessionEntry(ctx, params.SessionID, "session.history"); protocol != nil {
		return nil, protocol
	}
	reads, protocol := s.sessionReads("session.history")
	if protocol != nil {
		return nil, protocol
	}
	limit := contracthub.NormalizeReadLimit(params.Limit, s.opts.HistoryWindow)
	content, err := reads.History(ctx, params.SessionID, params.BeforeSeq, limit)
	if err != nil {
		return nil, s.readFailure("session.history", err)
	}
	result := contracthub.SessionHistoryResult{
		SessionID: params.SessionID,
		Rows:      nonNilRows(content.Rows),
		Window:    readWindow(content, limit, s.opts.HistoryWindow),
	}
	return &result, nil
}

// handleInteractionAnswer 把人做的一次裁决转给持有该决策点的宿主。
//
// 板子不解释业务：它只核对"这个会话确实有这个待决项""这个选项确实在选项表里"，
// 然后把 `host.resolve` 投给宿主。真实生效的证据是随后的 `host.approval.closed`。
func handleInteractionAnswer(_ context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.InteractionAnswerParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "interaction.answer 参数无法解析: "+err.Error(),
			"参数形如 {session_id, interaction_id, option_id, client_msg_id?}")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(),
			"参数形如 {session_id, interaction_id, option_id, client_msg_id?}")
	}
	if _, err := s.opts.Index.Get(context.Background(), params.SessionID); err != nil {
		return nil, notFoundSession(params.SessionID)
	}
	prompt := s.interactionPrompt(params.SessionID, params.InteractionID)
	if prompt == nil {
		// 没有这个待决项 = 它已经结案（或从未开过）。这条必须显式拒绝：
		// 静默 Accepted 会让人以为"我点了同意"，而工具其实一次都没跑。
		return nil, protocolError(contracthub.ErrCodeSessionNotFound,
			fmt.Sprintf("会话 %q 没有待决项 %q（可能已经结案）", params.SessionID, params.InteractionID),
			"重新 session.snapshot 取最新待决项；结案后的决策点不可再裁决")
	}
	if !optionInPrompt(*prompt, params.OptionID) {
		return nil, protocolError(LocalCodeBadFrame,
			fmt.Sprintf("option_id=%q 不在待决项 %q 的选项表里", params.OptionID, params.InteractionID),
			"选项 ID 必须逐字取 session.snapshot 的 interaction.options[].id（不认标签、不做模糊匹配）")
	}
	conn, upid, ok := s.hostConn(params.SessionID)
	if !ok || conn == nil || conn.writer == nil {
		return nil, protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 当前没有已注册的宿主连接", params.SessionID),
			"宿主进程可能已经退出；等它重连（租约 TTL 兜底）后重新 snapshot 再裁决")
	}
	resolve := contracthub.HostResolveParams{
		UPID:        upid,
		DecisionID:  params.InteractionID,
		OptionID:    params.OptionID,
		ClientMsgID: params.ClientMsgID,
	}
	if err := resolve.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "本进程拼的下行参数非法，请上报")
	}
	if protocol := s.sendHostFrame(params.SessionID, contracthub.MethodHostResolve, resolve); protocol != nil {
		return nil, protocol
	}
	s.logf("interaction.answer: session=%s decision=%s option=%s client_msg=%s",
		params.SessionID, params.InteractionID, params.OptionID, params.ClientMsgID)
	return &contracthub.InteractionAnswerResult{
		Accepted:      true,
		InteractionID: params.InteractionID,
		OptionID:      params.OptionID,
	}, nil
}

// ---- 共用小件 --------------------------------------------------------------

// sessionEntry 取索引行；读面方法都要先确认这个会话在本板上存在。
func (s *Server) sessionEntry(ctx context.Context, sessionID, method string) (contracthub.SessionEntry, *contracthub.ProtocolError) {
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return contracthub.SessionEntry{}, notFoundSession(sessionID)
	}
	return entry, nil
}

func notFoundSession(sessionID string) *contracthub.ProtocolError {
	return protocolError(contracthub.ErrCodeSessionNotFound,
		fmt.Sprintf("会话 %q 不在本板索引里", sessionID),
		"先 session.list 看这块板到底有哪些会话；换安装或换板子会表现为同一个 ID 找不到")
}

// sessionReads 取会话只读端口；没装配就显式回"未实现"。
func (s *Server) sessionReads(method string) (apphub.SessionReads, *contracthub.ProtocolError) {
	if s.opts.Reads == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			fmt.Sprintf("%s 需要板子装配会话只读端口，本进程没有（%v）", method, apphub.ErrSessionReadsNotWired),
			"hub 需要以数据根启动（store 读面接线见 docs/2026-11-02-driver-remote-ports/README.md §7）")
	}
	return s.opts.Reads, nil
}

// readFailure 把端口错误映射成协议错误。
func (s *Server) readFailure(method string, err error) *contracthub.ProtocolError {
	if errors.Is(err, apphub.ErrSessionNotFound) {
		return notFoundSession(strings.TrimSpace(err.Error()))
	}
	return protocolError(LocalCodeReadFailed, method+" 读会话内容失败: "+err.Error(),
		"这是存储侧事实，可以重试；持续失败看 hub 日志与数据根是否可读")
}

// readWindow 组装回执的窗口事实。
func readWindow(content apphub.SessionContent, limit, windowSize int) contracthub.ReadWindow {
	window := contracthub.ReadWindow{
		Limit:         content.Limit,
		WindowSize:    content.WindowSize,
		HasMore:       content.HasMore,
		SeamFound:     content.SeamFound,
		NextBeforeSeq: 0,
	}
	if window.Limit <= 0 {
		window.Limit = limit
	}
	if window.WindowSize <= 0 {
		window.WindowSize = windowSize
	}
	// 下一页的接缝 = 本页最老一行（含接缝行语义：下一页会把这一行再给一次）。
	if len(content.Rows) > 0 {
		window.NextBeforeSeq = content.Rows[0].RowSeq
	}
	return window
}

func nonNilRows(rows []contracthub.ConversationRow) []contracthub.ConversationRow {
	if rows == nil {
		return []contracthub.ConversationRow{}
	}
	return rows
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func optionInPrompt(prompt contracthub.InteractionView, optionID string) bool {
	// 选项表为空 = 旧宿主只报了 decision_id：此时不拦（板子没有依据判断
	// 哪些选项合法），但整条链路仍然只转发一次，不会因为"没得比"就放宽成
	// "随便传什么都受理"——校验交给宿主的审批 broker（它是决策点的所有者）。
	if len(prompt.Options) == 0 {
		return true
	}
	for _, option := range prompt.Options {
		if option.ID == optionID {
			return true
		}
	}
	return false
}

// noteInteractionPrompt 记下一个待决项的线上投影（host.approval.open 带来）。
func (s *Server) noteInteractionPrompt(sessionID, decisionID string, view *contracthub.InteractionView) {
	if view == nil {
		return
	}
	prompt := *view
	if strings.TrimSpace(prompt.ID) == "" {
		prompt.ID = decisionID
	}
	state := s.busyState(sessionID)
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	if state.prompts == nil {
		state.prompts = make(map[string]contracthub.InteractionView)
	}
	state.prompts[prompt.ID] = prompt
}

// clearInteractionPrompt 结案一个待决项。
func (s *Server) clearInteractionPrompt(sessionID, decisionID string) {
	state := s.busyState(sessionID)
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	delete(state.prompts, decisionID)
}

// pendingInteraction 取会话当前待决项（驱动渲染审批面的唯一来源）。
//
// 多个待决项时按 ID 字典序取第一个：**不确定**比"随便挑一个让人拍板"更危险，
// 所以顺序是稳定的、可复现的（不是 map 迭代顺序）。
func (s *Server) pendingInteraction(sessionID string) *contracthub.InteractionView {
	state := s.busyState(sessionID)
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	var chosen string
	for id := range state.prompts {
		if chosen == "" || id < chosen {
			chosen = id
		}
	}
	if chosen == "" {
		return nil
	}
	prompt := state.prompts[chosen]
	return &prompt
}

// interactionPrompt 取指定待决项；不存在返回 nil。
func (s *Server) interactionPrompt(sessionID, decisionID string) *contracthub.InteractionView {
	state := s.busyState(sessionID)
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	prompt, ok := state.prompts[decisionID]
	if !ok {
		return nil
	}
	return &prompt
}
