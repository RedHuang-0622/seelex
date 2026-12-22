package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 P2（`wi-p2-host`）的宿主连接面：
//   - 板 → 宿主的三个下行语义（host.deliver / host.interrupt / host.drain、host.kill）；
//   - 驱动 `turn.on` / `turn.off` 翻译成上面两条（板上不做业务，只路由）；
//   - `host.event.publish` 只进 live lane；`host.append` 在 v20 显式退役。
//
// 依赖方向：application/hub/server → application/hub（端口）→ contract/hub。

// LocalCodeJournalFailed 表示事件落盘失败（不是协议错误，不进 13 个码）。
//
// 为什么不复用 BAD_FRAME：落盘失败是**存储侧**的事实，和"驱动发来了坏帧"是
// 两件事；给驱动一个"重试可能有救"的码（LOCAL），比给一个"你写错了"的码有用。
const LocalCodeJournalFailed = "JOURNAL_FAILED"

// LocalCodePublishFailed 表示实时事件未成功进入会话 lane。
const LocalCodePublishFailed = "PUBLISH_FAILED"

// hostConn 返回某会话当前该往哪条连接写。
//
// 它读的是路由表（哪条连接被告知持有租约），**不是** epoch 真相：
// 写权判定一律走 fenceWrite 问 store（D9）。路由表为空 = 板不知道该往哪发，
// 这时回 HOST_UNREACHABLE 而不是"假装已投递"。
//
// "这条连接能不能当这个会话键的宿主"这一格由 hostsSession 判（见其注释）：
// 子进程可以为**自己**的 session 键当宿主，不得为**父会话**的键当宿主。
// HasLiveHost 报告某会话当前是否挂着活宿主（T-RESUME 存活探针的数据源，
// v30 M3/S21；判定与投递路由同源——hostConn 表就是唯一事实）。
func (s *Server) HasLiveHost(sessionID string) bool {
	_, _, bound := s.hostConn(sessionID)
	return bound
}

func (s *Server) hostConn(sessionID string) (*connState, contracthub.UPID, bool) {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	for conn, binding := range s.hosts[sessionID] {
		if conn != nil && binding.hostsSession(sessionID) {
			return conn, binding.upid, true
		}
	}
	return nil, contracthub.UPID{}, false
}

// hostsSession 判定"这条连接能不能当 sessionID 这个会话键的宿主"。
//
// 规则的本意只有一条：**子进程连接不得冒充它父会话的主宿主**——否则板上发给
// 父会话的 `host.deliver` 会被孩子吃掉（写进别人的会话）。但"子进程当**自己**
// 那个 session 键的宿主"是合法且必需的：板要能把一轮投给子会话自己
// （wi-m2-deliver-self；此前的实现一刀切排除所有带 parent 的连接，于是子会话
// 永远收不到投给自己的那一轮，turn.on → HOST_UNREACHABLE）。
//
// 所以这里按"键是不是我自己的"判，不按"我是不是子进程"判：
//   - 主宿主连接（parent == nil）：它就是自己那条会话的宿主；
//   - 子进程连接：**自己**的键（`upid.SessionID`）可以，**父会话**的键
//     （`parent.sessionID`）一律拒绝。
//
// 父会话键上没有父活宿主时，仍然回 HOST_UNREACHABLE，**不许**回落到子连接：
// 那正是本规则要挡住的"冒充"。归属解析入口仍然只有 hostConn / sendHostFrame
// 这一族，本方法不新建任何会话→进程查找。
func (b hostBinding) hostsSession(sessionID string) bool {
	if b.parent == nil {
		return true
	}
	if sessionID == b.parent.sessionID {
		return false
	}
	return sessionID == b.upid.SessionID
}

// hostConnFor 按"父会话 + 子进程 sub_id"找那条子进程连接（m0 §6.5 的唯一解析链）。
//
// 它是**同一个文件同一条链**上的第二跳：先按 `sessionID` 取该会话的连接集合，
// 再按 `parent_upid + sub_id` 命中子进程连接。这里不新建"子进程 → 连接"的独立
// 查找表——子进程进入这张表的唯一方式是自己 `host.register` 且带 Parent 块
// （见 lease.go handleHostRegister 的租约设计注记），与老宿主的注册路径同一条。
//
// 本阶段只把结构留好并测到（query 路由属阶段 3，那时这里才是它的入口）。
func (s *Server) hostConnFor(sessionID, subID string) (*connState, contracthub.UPID, bool) {
	if strings.TrimSpace(subID) == "" {
		return nil, contracthub.UPID{}, false
	}
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	for _, bindings := range s.hosts {
		for conn, binding := range bindings {
			if conn == nil || binding.parent == nil {
				continue
			}
			if binding.parent.sessionID == sessionID && binding.parent.subID == subID {
				return conn, binding.upid, true
			}
		}
	}
	return nil, contracthub.UPID{}, false
}

// hostOrigin 反查"这条连接在自己那张路由表里是谁"，是归属解析链的第三跳：
// 连接 → 路由项 → （父会话, sub_id）。
//
// 它**不新建任何查找表**：progress 这类载荷里没有 `session_id` 的上行帧，只能按
// 发送连接的身份定归属，而连接的身份本来就只登记在 `s.hosts` 里。两种来源：
//   - 主宿主连接（binding.parent == nil）：归属 = 它自己那条会话；
//   - 子进程连接（binding.parent != nil）：归属 = 父会话（`parent.sessionID`），
//     子进程自己的会话 ID 只是它拿写权用的，不是投影落点。
func (s *Server) hostOrigin(conn *connState) (sessionID string, parent *subsessionParent, ok bool) {
	if conn == nil {
		return "", nil, false
	}
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	for hostSessionID, bindings := range s.hosts {
		binding, found := bindings[conn]
		if !found {
			continue
		}
		if binding.parent != nil {
			return binding.parent.sessionID, binding.parent, true
		}
		return hostSessionID, nil, true
	}
	return "", nil, false
}

// subsessionBinding 是"某会话下有哪些子进程连接"的一行读面（运维与测试共用）。
type subsessionBinding struct {
	SubID      string
	ParentUPID string
	UPID       contracthub.UPID
}

// subsessionBindingsOf 列出父会话下已登记的子进程连接（返回副本；读面/测试用）。
func (s *Server) subsessionBindingsOf(sessionID string) []subsessionBinding {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	out := make([]subsessionBinding, 0, 4)
	for _, bindings := range s.hosts {
		for conn, binding := range bindings {
			if conn == nil || binding.parent == nil || binding.parent.sessionID != sessionID {
				continue
			}
			out = append(out, subsessionBinding{
				SubID:      binding.parent.subID,
				ParentUPID: binding.parent.parentUPID,
				UPID:       binding.upid.Normalize(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SubID < out[j].SubID })
	return out
}

// bindSubsessionHost 把一条子进程连接登记到父会话名下的归属链上。
//
// 只在子进程自己 register（带 Parent 块）且拿到**自己的**租约之后调用；
// 登记失败不改任何写权结论（写权早已在 store 里授予）。
func (s *Server) bindSubsessionHost(
	conn *connState,
	lease contracthub.Lease,
	projectID string,
	parent registerParent,
	now time.Time,
) {
	if conn == nil {
		return
	}
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	if s.hosts == nil {
		s.hosts = make(map[string]map[*connState]hostBinding)
	}
	entries := s.hosts[lease.SessionID]
	if entries == nil {
		entries = make(map[*connState]hostBinding)
		s.hosts[lease.SessionID] = entries
	}
	binding := entries[conn]
	binding.upid = lease.UPID
	binding.lastSeenAt = now
	binding.projectID = strings.TrimSpace(projectID)
	binding.parent = &subsessionParent{
		sessionID:  parent.sessionID,
		parentUPID: parent.parentUPID,
		subID:      parent.subID,
	}
	entries[conn] = binding
}

// sendHostFrame 往会话宿主的连接上写一条命令帧。
//
// FrameWriter 自带互斥，所以在别的 goroutine 里写（turn.on 的调用方、
// lease_revoked 的推送）不会把回执帧劈开。
func (s *Server) sendHostFrame(sessionID, method string, params any) *contracthub.ProtocolError {
	conn, _, ok := s.hostConn(sessionID)
	if !ok || conn == nil || conn.writer == nil {
		return protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 当前没有已注册的宿主连接", sessionID),
			"先 host.register（宿主进程可能已经退出；租约到期后由 P2 接管流程重新拉起）")
	}
	frame, err := contracthub.NewRequestFrame("", method, params)
	if err != nil {
		return protocolError(LocalCodeBadFrame, method+" 编码失败: "+err.Error(),
			"参数形状是本进程拼的，编码失败属于本进程 bug，请上报")
	}
	if err := conn.writer.WriteFrame(frame); err != nil {
		// 写不进去的连接不能再当宿主：摘掉路由，让下一次调用立刻得到
		// HOST_UNREACHABLE（而不是一条条帧写进虚空）。
		s.dropHost(conn)
		return protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("往会话 %q 的宿主写 %s 失败: %v", sessionID, method, err),
			"宿主连接已断；等它重新 register（崩溃后由租约 TTL 兜底）")
	}
	return nil
}

// DeliverTurn 把一次回合投给宿主（`host.deliver`）。
//
// 幂等键是 client_msg_id：同一个键重复投递由**板**去重（下面的 turn 表），
// 宿主不需要自己记住上一轮的键——它一重启就什么都不记得了。
func (s *Server) DeliverTurn(sessionID, turnID, clientMsgID string, input contracthub.HostInput) error {
	conn, upid, ok := s.hostConn(sessionID)
	if !ok {
		return apphub.ErrHostNotBound
	}
	params := contracthub.HostDeliverParams{UPID: upid, TurnID: turnID, ClientMsgID: clientMsgID, Input: input}
	frame, err := contracthub.NewRequestFrame("", contracthub.MethodHostDeliver, params)
	if err != nil {
		return err
	}
	if err := conn.writer.WriteFrame(frame); err != nil {
		s.dropHost(conn)
		return fmt.Errorf("hub: deliver 写帧失败: %w", err)
	}
	return nil
}

// InterruptHost 中断会话当前回合（`host.interrupt`）。
//
// 级联判据（2026-12-03 急停语义重构）：父会话按下停止时，**先**逐个停它名下
// 在飞的子会话宿主，**再**停父宿主。理由与子进程的语义绑定：
//   - 子代理只暂停、不杀：host.interrupt 只让子宿主 cancel 本轮（进程与上下文
//     保留），所以级联是"逐个通知"，不是 KillAll；
//   - 顺序先子后父：父的回合多半正卡在等子进程的 Wait 上，先断父会让子的回合
//     悬空；先停子，子侧收口后父的 Wait 自然返回。
//
// 父→子的连接表只有板有（`subsessionBindingsOf`，子进程 register 时登记），
// 宿主进程看不到兄弟连接，所以级联落在这里而不是 SessiondHost.interrupt。
func (s *Server) InterruptHost(sessionID, turnID string, clearQueue bool) error {
	for _, child := range s.subsessionBindingsOf(sessionID) {
		if strings.TrimSpace(child.UPID.SessionID) == "" {
			continue
		}
		if err := s.hostMethodError(s.sendHostFrame(child.UPID.SessionID,
			contracthub.MethodHostInterrupt,
			contracthub.HostInterruptParams{UPID: child.UPID, ClearQueue: clearQueue})); err != nil {
			// 子宿主不可达不是这次停止的失败：它已经不在跑任何东西（或进程已退场），
			// 父的停止仍然要发出去。
			s.logf("急停级联：子会话 %s 不可达（%v），继续停父会话 %s",
				child.UPID.SessionID, err, sessionID)
		}
	}
	return s.hostMethodError(s.sendHostFrame(sessionID, contracthub.MethodHostInterrupt,
		contracthub.HostInterruptParams{TurnID: turnID, ClearQueue: clearQueue}))
}

// DrainHost 让宿主优雅收尾（`host.drain`）：不再接新活、把尾刷盘、回 host.drained。
func (s *Server) DrainHost(sessionID string, deadlineMS int64) error {
	return s.hostMethodError(s.sendHostFrame(sessionID, contracthub.MethodHostDrain,
		contracthub.HostDrainParams{DeadlineMS: deadlineMS}))
}

// KillHost 是最后手段（`host.kill`）：宿主收到后立刻退出，不再刷盘。
func (s *Server) KillHost(sessionID, reason string) error {
	return s.hostMethodError(s.sendHostFrame(sessionID, contracthub.MethodHostKill,
		contracthub.HostKillParams{Reason: reason}))
}

func (s *Server) hostMethodError(protocol *contracthub.ProtocolError) error {
	if protocol == nil {
		return nil
	}
	return protocol
}

// handleTurnOn 是驱动 `turn.on`（§4.2）：只受理与转发，不解释业务。
//
// 回执的 accepted 只表示"板受理了"，真实起止以推送的 turn.started /
// turn.completed|interrupted|failed 事件为准（D16）。同 client_msg_id 重复投递
// 返回**同一个** turn_id，不重复下发。
//
// mailbox 语义（v33 从属关系）：投递是 **fire-and-forget**（bash-bg 式）——Wake +
// DeliverTurn 之后立刻回执，不阻塞、不等待回合完成，也没有等待/回执轮询。排队的
// 是宿主侧的 pending 队列（不可撤回）；板子不替它记第二份。
func handleTurnOn(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.TurnOnParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "turn.on 参数无法解析: "+err.Error(),
			`参数形如 {"session_id","client_msg_id?","input":{"text"}}`)
	}
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound, "turn.on 缺少 session_id",
			"turn.on 必须指名会话：板不会替你猜一个")
	}
	// 收尾中（board.shutdown 已受理）：**显式**回"正在退出"，不排队、不静默吞。
	// 静默受理会让驱动以为这一轮会跑，而板正在把宿主一个个收掉（§6 K5）。
	if s.Draining() {
		return nil, protocolError(contracthub.ErrCodeCapabilityMissing,
			"板正在收尾（board.shutdown 已受理），不再受理新回合",
			"正在退出：等这次收尾完成后再启动；已受理的回合会先收尾落盘")
	}
	if strings.TrimSpace(params.Input.Text) == "" && len(params.Input.Attachments) == 0 {
		return nil, protocolError(LocalCodeBadFrame, "turn.on 的 input 为空",
			"一次回合至少要有 text 或 attachments；空回合是驱动侧的 bug")
	}
	key := sessionID + "\x00" + strings.TrimSpace(params.ClientMsgID)
	// 调用方身份不从参数取（v34 删除了自报字段），按**连接身份**过图判据（B4/E7）：
	// 宿主连接只能驱动自己直接下属的会话；驱动与前端连接行为逐字不变。
	if refusal := s.authorizeHostTurn(ctx, conn, sessionID); refusal != nil {
		return nil, refusal
	}
	if result, ok := s.lookupTurn(key, params.ClientMsgID != ""); ok {
		return &result, nil
	}
	// v30 D4：群聊静默记账（S04）——聊天会话的回合先过仲裁。群聊未 @ 任何 Dot
	// 的消息只入账共享上下文缓冲（pending_context）：零唤醒、零 LLM、宿主下次
	// 唤醒时首步归并。未装配聊天面时退回普通投递（不静默丢消息）。
	if s.opts.ChatSessions != nil && s.opts.ChatContextBuffer != nil {
		if chatSession, found, getErr := s.opts.ChatSessions.Get(ctx, sessionID); getErr == nil && found {
			decision := apphub.ResolveChatTurn(chatSession, chatMentionsOf(params.Input.Dot))
			// 有序 wake 列表随输入走（v30 M2 尾巴，S05/S06）：宿主按序串行切
			// 人设，绝不重算判据（判据唯一在 apphub.ResolveChatTurn）。直聊不
			// 带——宿主固定人设即 owner，投递形状与旧行为逐字相同。
			if decision.Action == apphub.ChatTurnWake && chatSession.Kind != dto.DotChatKindDirect {
				if params.Input.Dot == nil {
					params.Input.Dot = &contracthub.DotTurnContext{}
				}
				params.Input.Dot.WakeDots = append([]string(nil), decision.WakeDots...)
			}
			if decision.Action == apphub.ChatTurnSilentLedger {
				if appendErr := s.opts.ChatContextBuffer.Append(ctx, sessionID, apphub.PendingChatEntry{
					SenderName:           chatSenderOf(params.Input.Dot),
					Text:                 params.Input.Text,
					QuoteSourceSessionID: quoteSessionOf(params.Input.Dot),
					QuoteSourceMessageID: quoteMessageOf(params.Input.Dot),
					QuoteExcerpt:         quoteExcerptOf(params.Input.Dot),
				}); appendErr != nil {
					return nil, protocolError(LocalCodeBadFrame, "群聊静默记账失败: "+appendErr.Error(),
						"缓冲写入失败时宁可显式拒绝，不静默丢消息")
				}
				s.noteActivity(ctx, sessionID)
				result := s.rememberTurn(key, params.ClientMsgID != "", contracthub.TurnOnResult{
					Accepted: true, Seq: s.commandSeq, Mode: "silent_ledger",
				})
				return &result, nil
			}
		}
	}
	// 没有活宿主 = 这个会话被淘汰过（或者从没起过）：先唤醒（拉起新宿主、等它
	// host.register 拿到 epoch+1），再谈投递。唤醒失败就显式拒绝——"受理了但
	// 没人跑"比拒绝更坏（驱动会一直等一个不会来的 turn.started）。
	if _, _, bound := s.hostConn(sessionID); !bound {
		if _, wakeErr := s.Wake(ctx, sessionID, "turn.on"); wakeErr != nil {
			// 会话不存在时回 SESSION_NOT_FOUND，其余按唤醒失败处理。
			return nil, wakeFailure(wakeErr, sessionID)
		}
	}
	// 驱动发起回合 = 真实活动（用户在真的用这个会话）。
	s.noteActivity(ctx, sessionID)
	turnID := s.nextTurnID(sessionID)
	if err := s.DeliverTurn(sessionID, turnID, params.ClientMsgID, params.Input); err != nil {
		return nil, protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 的宿主不可达: %v", sessionID, err),
			"宿主进程可能已退出：等它重新 register（崩溃后由租约 TTL 兜底）")
	}
	result := s.rememberTurn(key, params.ClientMsgID != "", contracthub.TurnOnResult{
		Accepted: true, TurnID: turnID, Seq: s.commandSeq,
	})
	return &result, nil
}

// chatMentionsOf / chatSenderOf / quote*Of 是静默入账仲裁的形状搬运（nil 安全）。
func chatMentionsOf(dot *contracthub.DotTurnContext) []dto.MentionRef {
	if dot == nil {
		return nil
	}
	return dot.Mentions
}

func chatSenderOf(dot *contracthub.DotTurnContext) string {
	if dot == nil {
		return ""
	}
	return strings.TrimSpace(dot.SenderName)
}

func quoteSessionOf(dot *contracthub.DotTurnContext) string {
	if dot == nil || dot.Quote == nil {
		return ""
	}
	return dot.Quote.SourceSessionID
}

func quoteMessageOf(dot *contracthub.DotTurnContext) string {
	if dot == nil || dot.Quote == nil {
		return ""
	}
	return dot.Quote.SourceMessageID
}

func quoteExcerptOf(dot *contracthub.DotTurnContext) string {
	if dot == nil || dot.Quote == nil {
		return ""
	}
	return dot.Quote.Excerpt
}

// handleTurnOff 是驱动 `turn.off`（§4.2）：翻译成 host.interrupt。
//
// 同样只做受理语义。mode 只认词表内的三种，未知模式显式拒绝
// （静默按 interrupt 处理会让驱动以为队列被清空了）。
func handleTurnOff(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.TurnOffParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "turn.off 参数无法解析: "+err.Error(),
			`参数形如 {"session_id","client_msg_id?","turn_id?","mode?":"interrupt|cancel_queued|interrupt_and_clear"}`)
	}
	sessionID := strings.TrimSpace(params.SessionID)
	if sessionID == "" {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound, "turn.off 缺少 session_id",
			"turn.off 必须指名会话")
	}
	// 与 turn.on 同一份归属判据（B4）：off 也必须只作用于自己直接下属的会话。
	if refusal := s.authorizeHostTurn(ctx, conn, sessionID); refusal != nil {
		return nil, refusal
	}
	mode := strings.TrimSpace(params.Mode)
	switch mode {
	case "", contracthub.TurnOffModeInterrupt, contracthub.TurnOffModeCancelQueued, contracthub.TurnOffModeInterruptAndClear:
	default:
		return nil, protocolError(LocalCodeBadFrame, fmt.Sprintf("turn.off mode=%q 不在词表内", mode),
			"只接受 interrupt|cancel_queued|interrupt_and_clear")
	}
	if err := s.InterruptHost(sessionID, params.TurnID, mode == contracthub.TurnOffModeInterruptAndClear); err != nil {
		return nil, protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 的宿主不可达: %v", sessionID, err),
			"回合已经不在跑（宿主退出/会话被淘汰），不需要再中断")
	}
	return map[string]any{"accepted": true, "seq": s.commandSeq}, nil
}

// handleHostDrained 是 `host.drained`：宿主声明"不再接新活、尾已刷盘"。
//
// 板把它记进 drained 记录（运维面与验收判据 6 的证据）：顺序必须是
// drained → deregister，反过来说明宿主没等尾刷完就交了写权。
func handleHostDrained(_ context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.HostDrainedParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.drained 参数无法解析: "+err.Error(),
			`参数形如 {"upid":{...},"acked_seq":N,"reason?"}`)
	}
	upid := params.UPID.Normalize()
	if err := upid.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.drained 的 upid 非法: "+err.Error(),
			"drained 必须带完整 UPID（板要把它记到那一任宿主名下）")
	}
	s.recordDrained(drainedRecord{UPID: upid, AckedSeq: params.AckedSeq, Reason: params.Reason, At: s.opts.Now().UTC()})
	// 承载可观测（P0）：drain 一开始宿主就停心跳了，所以"已收完"这一帧只能由
	// host.drained 自己交代，不能等下一次心跳。
	s.noteHostDrained(upid)
	s.recordLifecycle("host.drained")
	s.logf("host.drained: session=%s epoch=%d acked_seq=%d", upid.SessionID, upid.Epoch, params.AckedSeq)
	return map[string]any{"drained": true, "acked_seq": params.AckedSeq}, nil
}

// appendHostEvents keeps the v19 method name as an explicit migration error.
// v20 hosts must persist locally and call host.event.publish.
func (s *Server) appendHostEvents(ctx context.Context, upid contracthub.UPID, events []contracthub.HostEvent) (any, *contracthub.ProtocolError) {
	_, _ = ctx, events
	s.logf("host.append retired: session=%s epoch=%d upgrade caller to host.event.publish",
		upid.SessionID, upid.Epoch)
	return nil, protocolError(LocalCodeMethodNotImplemented,
		"host.append 已退役：hub 不再持久化会话事件",
		"sessiond 必须先写本地 message/event store，再调用 host.event.publish 发布实时事件")
}

// noteLiveFacts folds volatile session facts into the hub's derived residency
// view. This is the only bridge from a live event to busy accounting; it never
// writes a second event store.
func (s *Server) noteLiveFacts(ctx context.Context, sessionID string, events []contracthub.HostEvent) {
	if s == nil || s.residency == nil {
		return
	}
	for _, event := range events {
		s.residency.NoteTurnEvent(sessionID, event.Kind, event.Payload)
		s.residency.NoteJobEvent(sessionID, event.Kind, event.Payload)
	}
	s.observeTelemetryEvents(sessionID, events)
	s.noteActivity(ctx, sessionID)
	for _, event := range events {
		if event.Kind == "prompt.optimize.delta" {
			var delta struct {
				StreamID string `json:"stream_id"`
				Text     string `json:"text"`
			}
			if json.Unmarshal(event.Payload, &delta) == nil && delta.Text != "" {
				s.publishBoardEvent(contracthub.MethodBoardEvent, sessionID, map[string]any{
					"kind":       "prompt.optimize.delta",
					"session_id": sessionID,
					"stream_id":  delta.StreamID,
					"text":       delta.Text,
				})
			}
			continue
		}
		if contracthub.IsTerminalTurnEvent(event.Kind) {
			// Worker 回合终态 → 派发看板回写（v30 M3，S13/S21）：经磁盘反向索引
			// 定位订阅看板；不是派发 Worker 时零影响。广播载荷由实现给出。
			if s.opts.DispatchSettlement != nil {
				if payload := s.opts.DispatchSettlement.OnWorkerTurnTerminal(ctx, sessionID, event.Kind, events); payload != nil {
					// 板级推送的帧 kind 恒为 board.event；业务 kind 放在载荷里：
					// 直接把 "dot.board.worker_settled" 当帧 kind 会被 Fanout 判成
					// unknown push kind 丢掉，前端实时看板永远收不到。
					boardPayload := make(map[string]any, len(payload)+1)
					for key, value := range payload {
						boardPayload[key] = value
					}
					boardPayload["kind"] = "dot.board.worker_settled"
					s.publishBoardEvent(contracthub.MethodBoardEvent, "", boardPayload)
				}
			}
			// Hook 3（on_output）：Hub 托管确定性自动扇出轻量 Notification-Pointer（不靠 LLM 自觉）。
			if s.opts.TopologyRouter != nil {
				var seqTo uint64
				if s.opts.Index != nil {
					if entry, idxErr := s.opts.Index.Get(ctx, sessionID); idxErr == nil {
						seqTo = entry.LastSeq
					}
				}
				var seqFrom uint64
				if seqTo > 0 && uint64(len(events)) <= seqTo {
					seqFrom = seqTo - uint64(len(events)) + 1
				} else if seqTo > 0 {
					seqFrom = 1
				}
				env := dto.NotificationEnvelope{
					EventID:      fmt.Sprintf("term-%s-%d", sessionID, seqTo),
					OriginNodeID: sessionID,
					FromNode:     dto.TopologyNode{ID: sessionID},
					Kind:         event.Kind,
					Status:       event.Kind,
					Summary:      fmt.Sprintf("session %s reached %s (%d events)", sessionID, event.Kind, len(events)),
					LogRef: dto.LogPointer{
						SessionID: sessionID,
						SeqFrom:   seqFrom,
						SeqTo:     seqTo,
						LineCount: len(events),
					},
				}
				_, _ = s.opts.TopologyRouter.Route(ctx, env)
			}
			s.requestSweep()
			return
		}
	}
}

// turnEntry 是 board 侧的 turn.on 幂等表项。
type turnEntry struct {
	sessionID string
	result    contracthub.TurnOnResult
	at        time.Time
}

// drainRecord 是一条 host.drained 记录（验收判据 6 的观察面）。
type drainedRecord struct {
	UPID     contracthub.UPID
	AckedSeq uint64
	Reason   string
	At       time.Time
}

// lookupTurn 命中幂等表（clientMsgID 为空时不做幂等，直接未命中）。
func (s *Server) lookupTurn(key string, withKey bool) (contracthub.TurnOnResult, bool) {
	if !withKey {
		return contracthub.TurnOnResult{}, false
	}
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	entry, ok := s.turns[key]
	if !ok {
		return contracthub.TurnOnResult{}, false
	}
	return entry.result, true
}

// rememberTurn 写入幂等表并分配受理序号。
func (s *Server) rememberTurn(key string, withKey bool, result contracthub.TurnOnResult) contracthub.TurnOnResult {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	s.commandSeq++
	result.Seq = s.commandSeq
	if withKey {
		if s.turns == nil {
			s.turns = make(map[string]turnEntry)
		}
		s.turns[key] = turnEntry{sessionID: "", result: result, at: s.opts.Now().UTC()}
	}
	return result
}

// nextTurnID 生成回合标识（人可读 + 进程内唯一，不冒充全局唯一）。
func (s *Server) nextTurnID(sessionID string) string {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	s.turnSeq++
	return fmt.Sprintf("turn-%s-%d", contracthub.ShortSessionID(sessionID), s.turnSeq)
}

// recordDrained 追加一条 drained 记录。
func (s *Server) recordDrained(record drainedRecord) {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	s.drained = append(s.drained, record)
}

// DrainedRecords 返回 drained 记录副本（测试与运维读面）。
func (s *Server) DrainedRecords() []drainedRecord {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	out := make([]drainedRecord, len(s.drained))
	copy(out, s.drained)
	return out
}

// recordLifecycle 记一条宿主生命周期事实（drained / deregister 的**顺序**证据）。
//
// 为什么要有它：判据 6 要的是"先 drained、再 deregister"，而这两个方法各自成功
// 并不能证明顺序——只有一条按发生顺序追加的记录能。
func (s *Server) recordLifecycle(method string) {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	s.lifecycle = append(s.lifecycle, method+"@"+s.opts.Now().UTC().Format(time.RFC3339Nano))
}

// Lifecycle 返回宿主生命周期事实的追加顺序（测试与运维读面）。
func (s *Server) Lifecycle() []string {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	out := make([]string, len(s.lifecycle))
	copy(out, s.lifecycle)
	return out
}

// ErrJournalNotAssembled 是"板没有事件库"的显式判据（测试与装配诊断用）。
var ErrJournalNotAssembled = errors.New("hub/server: 事件库未装配")

// noteHostRegistered 把"这个会话现在有宿主了"写进索引（派生数据）。
//
// 索引是派生读数，写失败只记日志、不影响 register：真写权已经在 store 里授予，
// 因为索引写不进去就把 register 报错，等于让宿主以为自己没拿到写权。
// State 只在原来不是 active 时上抬，Title 等人工字段一律保留（不覆盖）。
func (s *Server) noteHostRegistered(ctx context.Context, lease contracthub.Lease, isSubsession bool) {
	if s.opts.Index == nil {
		return
	}
	now := s.opts.Now().UTC()
	entry, err := s.opts.Index.Get(ctx, lease.SessionID)
	if err != nil {
		entry = contracthub.SessionEntry{SessionID: lease.SessionID}
	}
	entry.State = contracthub.SessionStateActive
	entry.UPID = lease.UPID
	if isSubsession {
		entry.IsSubsession = true
	}
	entry.UpdatedAt = now
	entry.LastActiveAt = now
	if err := s.opts.Index.Put(ctx, entry); err != nil {
		s.logf("索引更新失败（session=%s）：%v", lease.SessionID, err)
	}
}
