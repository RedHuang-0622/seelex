package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 本文件是 P4（`wi-p4-driver-read`）的驱动只读面在板侧的实现：
//
//	session.snapshot   读会话的一屏（最新 limit 行 + 元信息 + 待决项）
//	session.history    向前翻一页（含接缝行，相邻页必然重叠）
//	interaction.answer 把人做的裁决转给持有该决策点的宿主
//
// 四条纪律：
//   - 只读：三个方法都不申请租约、不推进 epoch、不改索引——读不该改变写权；
//   - 窗口口径只有一处：limit 一律过 `contracthub.NormalizeReadLimit`，
//     回执里如实报 `window_size`（= `Options.HistoryWindow`，来自 limits.history_window）；
//   - 读的执行体不在板里（W4）：`Reads` 缺省是宿主隧道（`host_reads.go`），板只做
//     「查归属 → 转发 → 翻译」（C6）。注入的 `Reads` 是测试/装配接缝，不是生产默认；
//   - 失败不假装：没有宿主 / 宿主没回 / 宿主说它失败了，各是各的事实（`readFailure`），
//     一条都不折叠成空页——空页会被驱动显示成"这个会话没有历史"，而那是假事实。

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
	entry, protocolErr := s.sessionEntry(ctx, params.SessionID, "session.snapshot")
	if protocolErr != nil {
		return nil, protocolErr
	}
	limit := contracthub.NormalizeReadLimit(params.Limit, s.opts.HistoryWindow)
	if s.isUnmaterializedEmptyDraft(entry) {
		return &contracthub.SessionSnapshotResult{
			SessionID:   params.SessionID,
			State:       entry.State,
			Title:       entry.Title,
			Rows:        []contracthub.ConversationRow{},
			Window:      readWindow(apphub.SessionContent{}, limit, s.opts.HistoryWindow),
			Interaction: s.residency.PendingPrompt(params.SessionID),
			GeneratedAt: s.opts.Now().UTC(),
			View:        s.draftSnapshotView(),
		}, nil
	}
	reads := s.sessionReads()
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
		Interaction: s.residency.PendingPrompt(params.SessionID),
		GeneratedAt: s.opts.Now().UTC(),
		View:        content.View,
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
	entry, protocol := s.sessionEntry(ctx, params.SessionID, "session.history")
	if protocol != nil {
		return nil, protocol
	}
	limit := contracthub.NormalizeReadLimit(params.Limit, s.opts.HistoryWindow)
	if s.isUnmaterializedEmptyDraft(entry) {
		return &contracthub.SessionHistoryResult{
			SessionID: params.SessionID,
			Rows:      []contracthub.ConversationRow{},
			Window:    readWindow(apphub.SessionContent{SeamFound: params.BeforeSeq == 0}, limit, s.opts.HistoryWindow),
		}, nil
	}
	reads := s.sessionReads()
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

// handleSessionInputIndex 返回整会话的全量用户输入索引（含尚未加载的早期轮次）。
//
// 回执直接复用 `protocol.SessionInputIndex`：索引的摘要长度、window/loaded 语义
// 都在 application 层（`InputIndexApplication` + `BuildInputIndex`），板子只负责
// 路由，不重算、不截断。旧宿主没有这个隧道方法时显式回 METHOD_NOT_IMPLEMENTED，
// 不回空索引——空索引会被前端画成"这个会话没有用户输入"。
func handleSessionInputIndex(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionInputIndexParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.input_index 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-..."}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), `参数形如 {"session_id":"s-..."}`)
	}
	entry, protocolErr := s.sessionEntry(ctx, params.SessionID, "session.input_index")
	if protocolErr != nil {
		return nil, protocolErr
	}
	if s.isUnmaterializedEmptyDraft(entry) {
		return &protocol.SessionInputIndex{SessionID: params.SessionID}, nil
	}
	reader, ok := s.sessionReads().(apphub.SessionInputIndexReader)
	if !ok {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			"当前读面不支持 session.input_index",
			"宿主必须注册 session.input_index；旧宿主应先升级")
	}
	index, err := reader.InputIndex(ctx, params.SessionID)
	if err != nil {
		return nil, s.readFailure("session.input_index", err)
	}
	return &index, nil
}

// handleSessionEvents reads a bounded durable event page from the owning
// sessiond. The hub remains a router and never keeps a second event journal.
func handleSessionEvents(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionEventsParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.events 参数无法解析: "+err.Error(),
			"参数形如 {session_id, after_seq?, limit?, kinds?}")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(),
			"参数形如 {session_id, after_seq?, limit?, kinds?}")
	}
	if _, protocol := s.sessionEntry(ctx, params.SessionID, "session.events"); protocol != nil {
		return nil, protocol
	}
	reader, ok := s.sessionReads().(apphub.SessionEventReader)
	if !ok {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			"当前读面不支持 session.events",
			"宿主必须注册 session.events；旧宿主应先升级")
	}
	limit := contracthub.NormalizeReadLimit(params.Limit, s.opts.HistoryWindow)
	result, err := reader.Events(ctx, params.SessionID, params.AfterSeq, limit, params.Kinds)
	if err != nil {
		return nil, s.readFailure("session.events", err)
	}
	if result.Events == nil {
		result.Events = []contracthub.SessionEventRow{}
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
	prompt := s.residency.Prompt(params.SessionID, params.InteractionID)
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

// sessionReads 取会话只读端口的**唯一装配接缝**（W4）。
//
// 两条来源，只选一条：
//   - 显式注入（测试夹具 / 装配方）——原样用；
//   - 否则走宿主隧道（`host_reads.go`）：读的执行体在 sessiond，板只做路由。
//
// 这里不再有"未装配 → METHOD_NOT_IMPLEMENTED"这一支：板永远有一条读路由
// （`host.invoke` 是 v8 的既有通道）。真正的失败是"这个会话现在没有宿主"，
// 由 `readFailure` 映射成 HOST_UNREACHABLE——那是一件会发生、也能重试的事实，
// 比一个恒回"未实现"的方法诚实得多。
func (s *Server) sessionReads() apphub.SessionReads {
	if s.opts.Reads != nil {
		return s.opts.Reads
	}
	return hostSessionReads{server: s}
}

// readFailure 把端口错误映射成协议错误。
//
// W4 起端口在宿主进程里（隧道），所以这里要分成三种**不同的事实**，一种都不许
// 折叠成"读到了空内容"：
//   - 会话不存在（端口自己说的）→ SESSION_NOT_FOUND；
//   - 没有宿主绑定 / 宿主没回（超时、写不进去）→ HOST_UNREACHABLE（可重试，
//     remedy 指向"等宿主回来"）；
//   - 宿主认领了但这次失败（`INVOKE_FAILED`）或宿主没注册这个方法
//     （`METHOD_NOT_IMPLEMENTED`）→ **原样上抛宿主那一条**：那是宿主的结论，
//     板子转述它，不替它改口径（改了就变成板子在猜宿主的能力）。
//
// 其余（存储侧 I/O 故障等）→ READ_FAILED（可重试）。
func (s *Server) readFailure(method string, err error) *contracthub.ProtocolError {
	if errors.Is(err, apphub.ErrSessionNotFound) {
		return notFoundSession(strings.TrimSpace(err.Error()))
	}
	var hostErr *contracthub.ProtocolError
	if errors.As(err, &hostErr) {
		// 宿主回的协议级结论（METHOD_NOT_IMPLEMENTED / INVOKE_FAILED）：原样转述。
		return hostErr
	}
	if errors.Is(err, apphub.ErrHostNotBound) {
		return protocolError(contracthub.ErrCodeHostUnreachable,
			method+" 要读会话内容，但 sessiond 未能激活（读的执行体在 sessiond）: "+err.Error(),
			"检查 hub 的 SEELEX_SESSIOND_BIN / sessiond 启动日志；激活超时后重试")
	}
	if hostUnavailableError(err) {
		return protocolError(contracthub.ErrCodeHostUnreachable,
			method+" 的 sessiond 未能激活或没有回执: "+err.Error(),
			"检查 hub 的 SEELEX_SESSIOND_BIN / sessiond 启动日志；激活超时后重试")
	}
	if errors.Is(err, ErrHostNoReply) {
		return protocolError(contracthub.ErrCodeHostUnreachable,
			method+" 的读请求已经发给宿主，但宿主没回: "+err.Error(),
			"宿主卡住或连接半死：重试；持续这样看宿主的 stderr（它可能卡在一个长回合里）")
	}
	return protocolError(LocalCodeReadFailed, method+" 读会话内容失败: "+err.Error(),
		"这是存储侧事实，可以重试；持续失败看 hub 日志与宿主日志（读的执行体在 sessiond）")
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

// draftSnapshotView 为 split 模式冷启动空草稿（尚未唤醒 sessiond）构造静态插件与 Role 目录投影，
// 供 session.snapshot 与 session.attach 共享（唯一判据，避免前端冷启动显示 0 / 暂无插件或硬编码 Role）。
func (s *Server) draftSnapshotView() json.RawMessage {
	if s == nil {
		return nil
	}
	var plugins []protocol.PluginInfo
	if s.opts.DraftPluginCatalog != nil {
		plugins = s.opts.DraftPluginCatalog()
	}
	var profiles []dto.AgentProfile
	if s.opts.DraftAgentProfileCatalog != nil {
		profiles = s.opts.DraftAgentProfileCatalog()
	}
	if len(plugins) == 0 && len(profiles) == 0 {
		return nil
	}
	raw, err := json.Marshal(protocol.Snapshot{
		Runtime: protocol.RuntimeState{
			Plugins:       plugins,
			AgentProfiles: profiles,
		},
	})
	if err != nil {
		return nil
	}
	return raw
}

// isUnmaterializedEmptyDraft 判断会话是否处于「未物化空草稿」状态（I5 + M3 lazy spawn）：
// 生产形态（s.opts.Reads == nil，读走宿主隧道）且无活宿主、dormant 且 last_seq==0。
// 此时读面与空草稿改绑都不拉起 sessiond，直接回空页或更新绑定表。
func (s *Server) isUnmaterializedEmptyDraft(entry contracthub.SessionEntry) bool {
	if s.opts.Reads != nil {
		return false
	}
	if entry.State != contracthub.SessionStateDormant || entry.LastSeq != 0 {
		return false
	}
	_, _, bound := s.hostConn(entry.SessionID)
	return !bound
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
