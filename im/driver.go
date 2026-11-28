package im

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// driver.go —— im 驱动主循环：平台消息 ↔ hub 会话回合的双向翻译。
//
// 旅程（plan §2.2）：
//
//	入站：平台回调 → Adapter 归一 → 白名单（adapter 侧）→ corr 去重（R-D2）
//	      → 按 ChannelRef 反查 Dot → turn.on{ClientMsgID=平台消息 id, Input.Dot=C-1}
//	出站：观察 master 会话事件流 → turn.completed 收整段 assistant 文本
//	      → dot.send（application.event 内层）→ Adapter 发平台
//
// 刻意不做（写明防止后人误并）：
//   - 不做流式节流推送（M1 只发"已受理 + 完成段"；逐 token 编辑是驱动策略，
//     plan §3.3 明说不进协议——要加也加在本文件，不进端口）；
//   - 不做审批卡（M3：approval.opened → 卡片 → interaction.answer，到时扩
//     handleEvent，不新增第二套事件消费）；
//   - 不复制业务状态机（会话/回合/审批的真相都在板与宿主，驱动只翻译）。

// Deps 是驱动的窄依赖面（与 headless.DriverDependencies 同一取向：端口 nil 时
// 显式报"未接线"，不摆 nil 假装成功）。
type Deps struct {
	// Dots 是 Dot 注册表读面（渠道路由 + master 会话集）。
	Dots port.Dots
	// Turns 是回合提交面（turn.on；ClientMsgID = corr）。
	Turns port.Turns
	// Observations 是推送面（master 会话事件流）。
	Observations port.Observations
	// Answers 是审批裁决面（M3：IM 审批卡 → 编号回复 → interaction.answer）。
	Answers port.Answers
	// Reads 是会话快照读面（M2：/activity 经 View 投影读 teamwork_board）。
	Reads port.Reads
}

// Validate 检查关键端口（缺任一格 = 装配错误，显式失败）。
func (d Deps) Validate() error {
	var missing []string
	if d.Dots == nil {
		missing = append(missing, "Dots(dot.list)")
	}
	if d.Turns == nil {
		missing = append(missing, "Turns(turn.on)")
	}
	if d.Observations == nil {
		missing = append(missing, "Observations(observer.register)")
	}
	// Answers / Reads 是可选面：缺了只是审批卡与 /activity 不可用（如实降级）。
	if len(missing) > 0 {
		return fmt.Errorf("im: 驱动端口未接线（缺 %s）；检查产物是否以 im build tag 装配", strings.Join(missing, ", "))
	}
	return nil
}

// Options 是一次驱动运行的参数。
type Options struct {
	// DriverID / Kind 进 hello 握手与观察者注册（Kind="im"，词表已预留）。
	DriverID string
	// StateDir 是驱动本地状态的落点（corr 账本等；与 hub 的 install_id 派生根一致）。
	StateDir string
	// ErrOut 是诊断输出（nil = 标准库 log）。
	ErrOut *log.Logger
}

// route 是一个已绑定 Dot 的路由条目（ChannelRef 索引 → master 会话）。
type route struct {
	dotID   string
	dotName string
	chatID  string
	session string
}

// routes 是渠道路由表的进程内缓存（dot.list 拉取；unknown chat 时刷新一次）。
type routes struct {
	mu       sync.RWMutex
	byChat   map[string]route // platform:chatID → route
	sessions map[string]route // master sessionID → route
	limit    int
}

func newRoutes() *routes {
	return &routes{byChat: map[string]route{}, sessions: map[string]route{}, limit: 256}
}

// pendingApproval 是一张等待 IM 侧编号回复的审批卡（M3）。
type pendingApproval struct {
	sessionID     string
	decisionID    string
	interactionID string
	options       []contracthub.InteractionOption // 编号 → OptionID（回执按编号映射）
}

// Driver 是一次驱动运行（一个平台 adapter + 一条 hub 连接）。
type Driver struct {
	deps    Deps
	opts    Options
	adapter Adapter
	ledger  *CorrLedger
	rt      *routes
	// pending 是 chat → 待决审批卡（一 chat 一张：新卡顶旧卡，人最后看到的
	// 卡片才是他要回复的那张）。
	pendingMu sync.Mutex
	pending   map[string]pendingApproval
}

// Run 跑驱动直到 ctx 结束（返回 ctx.Err()）或致命错误。
func Run(ctx context.Context, deps Deps, adapter Adapter, opts Options, ledger *CorrLedger) error {
	if err := deps.Validate(); err != nil {
		return err
	}
	if adapter == nil {
		return fmt.Errorf("im: adapter 未装配")
	}
	if ledger == nil {
		return fmt.Errorf("im: corr 账本未装配")
	}
	driver := &Driver{deps: deps, opts: opts, adapter: adapter, ledger: ledger, rt: newRoutes(),
		pending: map[string]pendingApproval{}}
	if err := driver.refreshRoutes(ctx); err != nil {
		return fmt.Errorf("im: 首次渠道路由拉取失败: %w", err)
	}
	events, err := driver.observe(ctx)
	if err != nil {
		return fmt.Errorf("im: 事件订阅失败: %w", err)
	}
	updates := adapter.Updates(ctx)
	for {
		select {
		case <-ctx.Done():
			_ = ledger.Close()
			return ctx.Err()
		case incoming, ok := <-updates:
			if !ok {
				_ = ledger.Close()
				return fmt.Errorf("im: 平台消息流已关闭（adapter 退出）")
			}
			driver.handleIncoming(ctx, incoming)
		case push, ok := <-events:
			if !ok {
				// 观察流断开：这是致命的（出站全瞎）——驱动退出，supervisor 重拉。
				_ = ledger.Close()
				return fmt.Errorf("im: 事件流已关闭（hub 连接断开）")
			}
			driver.handleEvent(ctx, push)
		}
	}
}

// dotTargetSessionID 解析 Dot 入站投递目标会话 ID（v29，T4）：
// 优先投递到 Dot 自己的对话（ConversationRef，物理落 dots/<id>/dots_message/）；
// legacy MasterSessionRef 仅作只读兜底（老板子或未迁移投影）。
func dotTargetSessionID(view dto.DotView) string {
	if view.Status != "" && view.Status != dto.DotStatusBound {
		return ""
	}
	if view.ConversationRef != nil && strings.TrimSpace(view.ConversationRef.SessionID) != "" {
		return strings.TrimSpace(view.ConversationRef.SessionID)
	}
	if view.MasterSessionRef != nil && strings.TrimSpace(view.MasterSessionRef.SessionID) != "" {
		return strings.TrimSpace(view.MasterSessionRef.SessionID)
	}
	return ""
}

// refreshRoutes 拉 dot.list 重建路由表（platform:chatID → dot 对话会话）。
func (d *Driver) refreshRoutes(ctx context.Context) error {
	dots, _, err := d.deps.Dots.ListDots(ctx)
	if err != nil {
		return err
	}
	rt := newRoutes()
	for _, view := range dots {
		sessionID := dotTargetSessionID(view)
		if sessionID == "" {
			continue // unbound：无活跃 Dot 对话可投递
		}
		entry := route{
			dotID:   view.ID,
			dotName: view.Name,
			session: sessionID,
		}
		if view.Channel != nil {
			entry.chatID = view.Channel.ChatID
			rt.byChat[view.Channel.Platform+":"+view.Channel.ChatID] = entry
		}
		rt.sessions[sessionID] = entry
	}
	d.rt = rt
	return nil
}

// observe 注册 master 会话的观察者（Kind="im"；只订阅绑定的 master 会话）。
func (d *Driver) observe(ctx context.Context) (<-chan port.Push, error) {
	d.rt.mu.RLock()
	sessionIDs := make([]string, 0, len(d.rt.sessions))
	for sessionID := range d.rt.sessions {
		sessionIDs = append(sessionIDs, sessionID)
	}
	d.rt.mu.RUnlock()
	observerID := d.opts.DriverID + ":" + d.adapter.Platform()
	return d.deps.Observations.Observe(ctx, port.ObservationOptions{
		ObserverID: observerID,
		DriverID:   d.opts.DriverID,
		Kind:       "im",
		SessionIDs: sessionIDs,
		QueueCap:   256,
	})
}

// handleIncoming 处理一条平台消息：corr 去重 → 路由 → turn.on。
func (d *Driver) handleIncoming(ctx context.Context, incoming Incoming) {
	callCtx, cancel := context.WithTimeout(ctx, incomingTimeout)
	defer cancel()
	// corr 去重（R-D2）：平台消息 id 是唯一键；重复重放静默跳过（不回消息——
	// 回了就是每次重放都打扰一次）。
	corr := d.adapter.Platform() + ":" + incoming.MessageID
	if d.ledger.Seen(corr) {
		return
	}
	// 审批卡优先：一张待决卡在 chat 上挂着时，数字回复 = 拍板（M3）。
	if d.tryAnswerPending(ctx, incoming) {
		return
	}
	// /activity（M2）：任务列表读面（对齐 OpenAI Activity View 的既有投影）。
	if strings.HasPrefix(strings.TrimSpace(incoming.Text), "/activity") {
		d.handleActivity(ctx, incoming)
		return
	}
	log.Printf("[im/%s] 收到消息 chat=%s msg=%s sender=%s text=%.40q",
		d.adapter.Platform(), incoming.ChatID, incoming.MessageID, incoming.SenderID, incoming.Text)
	route, ok := d.routeFor(ctx, incoming)
	if !ok {
		// 未绑定的 chat：如实说一句（这是人第一次遇到这台 bot 的常见现场）。
		_ = d.adapter.Send(ctx, Outgoing{
			ChatID: incoming.ChatID,
			Text:   "这个对话还没有绑定 Dot（在管理界面为 Dot 绑定渠道后再来）",
		})
		return
	}
	receipt, err := d.deps.Turns.StartTurn(callCtx, port.TurnRequest{
		SessionID:   route.session,
		ClientMsgID: corr,
		Text:        incoming.Text,
		Dot: &contracthub.DotTurnContext{
			DotID: route.dotID,
			Channel: &dto.DotChannel{
				Platform: d.adapter.Platform(),
				ChatID:   incoming.ChatID,
				Title:    incoming.ChatTitle,
			},
			ReplyTo: incoming.MessageID,
		},
	})
	if err != nil {
		log.Printf("[im/%s] turn.on 失败（chat=%s corr=%s）: %v", d.adapter.Platform(), incoming.ChatID, corr, err)
		_ = d.adapter.Send(ctx, Outgoing{
			ChatID:  incoming.ChatID,
			ReplyTo: incoming.MessageID,
			Text:    "提交失败：" + err.Error(),
		})
		return
	}
	if !receipt.Accepted {
		log.Printf("[im/%s] turn.on 未受理（session=%s corr=%s）", d.adapter.Platform(), route.session, corr)
		_ = d.adapter.Send(ctx, Outgoing{
			ChatID:  incoming.ChatID,
			ReplyTo: incoming.MessageID,
			Text:    "会话没有受理这条消息（可能正在收尾）",
		})
		return
	}
	log.Printf("[im/%s] 回合已受理 session=%s corr=%s turn=%s", d.adapter.Platform(), route.session, corr, receipt.TurnID)
	// 受理成功才记账（失败重试不算重复——幂等键同 corr，板侧会去重）。
	if err := d.ledger.Mark(corr); err != nil {
		log.Printf("[im/%s] corr 记账失败（下次重放可能重复投递）: %v", d.adapter.Platform(), err)
	}
	// 受理回执（M1 口径：一条 ack；流式节流后续版本再加）。
	_ = d.adapter.Send(ctx, Outgoing{
		ChatID:  incoming.ChatID,
		ReplyTo: incoming.MessageID,
		Text:    "→ " + route.dotName + "（处理中）",
	})
}

// routeFor 按渠道反查路由（缓存未命中时刷新一次 dot.list——渠道刚绑定完的现场）。
func (d *Driver) routeFor(ctx context.Context, incoming Incoming) (route, bool) {
	key := d.adapter.Platform() + ":" + incoming.ChatID
	d.rt.mu.RLock()
	entry, ok := d.rt.byChat[key]
	d.rt.mu.RUnlock()
	if ok {
		return entry, true
	}
	if err := d.refreshRoutes(ctx); err != nil {
		log.Printf("[im/%s] 路由刷新失败: %v", d.adapter.Platform(), err)
		return route{}, false
	}
	d.rt.mu.RLock()
	defer d.rt.mu.RUnlock()
	entry, ok = d.rt.byChat[key]
	return entry, ok
}

// handleEvent 消费一条板 → 驱动推送。
func (d *Driver) handleEvent(ctx context.Context, push port.Push) {
	if !push.IsEvent() {
		return
	}
	event, ok := push.HostEvent()
	if !ok {
		return
	}
	switch event.Kind {
	case contracthub.HostEventTurnCompleted, contracthub.HostEventTurnFailed:
		log.Printf("[im/%s] 回合终态 kind=%s session=%s", d.adapter.Platform(), event.Kind, push.SessionID)
		d.handleTurnDone(ctx, push.SessionID, event)
	case contracthub.HostEventApplication:
		d.handleApplicationEvent(ctx, event)
	case contracthub.HostEventApprovalOpened:
		d.handleApprovalOpened(ctx, push.SessionID, event)
	case contracthub.HostEventApprovalClosed:
		d.handleApprovalClosed(ctx, push.SessionID, event)
	default:
		// turn.started / item.delta（流式策略后续版本接）/ notice。
	}
}

// handleTurnDone 把一个结束回合的 assistant 产出转呈到对应 chat。
// sessionID 来自推送帧（HostEventView 不带会话归属——那是板的扇出键）。
func (d *Driver) handleTurnDone(ctx context.Context, sessionID string, event port.HostEventView) {
	var payload struct {
		TurnID  string `json:"turn_id"`
		Summary string `json:"summary,omitempty"`
		Error   string `json:"error,omitempty"`
	}
	_ = json.Unmarshal(event.Payload, &payload)
	route, ok := d.routeForSession(sessionID)
	if !ok || route.chatID == "" {
		return
	}
	switch event.Kind {
	case contracthub.HostEventTurnCompleted:
		text := strings.TrimSpace(payload.Summary)
		if text == "" {
			// M1：完成但无 summary 字段——回复占位（正文在会话里，不编造）。
			text = "（回合已完成；详细产出见会话）"
		}
		_ = d.adapter.Send(ctx, Outgoing{ChatID: route.chatID, Text: text})
	case contracthub.HostEventTurnFailed:
		text := "回合失败"
		if strings.TrimSpace(payload.Error) != "" {
			text += "：" + payload.Error
		}
		_ = d.adapter.Send(ctx, Outgoing{ChatID: route.chatID, Text: text})
	}
}

// handleApplicationEvent 解 application.event 信封：目前只消费 dot.send。
func (d *Driver) handleApplicationEvent(ctx context.Context, event port.HostEventView) {
	var payload contracthub.ApplicationEventPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return
	}
	if payload.Kind != string(protocol.EventDotSend) {
		return
	}
	var send protocol.DotSendEvent
	if err := json.Unmarshal(payload.Payload, &send); err != nil {
		log.Printf("[im/%s] dot.send 载荷解析失败: %v", d.adapter.Platform(), err)
		return
	}
	d.handleDotSend(ctx, send)
}

// handleDotSend 处理 master 的主动发送（im_send 工具的出口）：
// 按 DotID 反查渠道；未绑渠道的 Dot 没有可投递目标——如实记日志，不编造 chat。
func (d *Driver) handleDotSend(ctx context.Context, send protocol.DotSendEvent) {
	d.rt.mu.RLock()
	var chatID string
	for _, entry := range d.rt.sessions {
		if entry.dotID == send.DotID {
			chatID = entry.chatID
			break
		}
	}
	d.rt.mu.RUnlock()
	if chatID == "" {
		// dot.list 可能在发送前刚绑定过渠道——刷新一次再试。
		if err := d.refreshRoutes(ctx); err == nil {
			d.rt.mu.RLock()
			for _, entry := range d.rt.sessions {
				if entry.dotID == send.DotID {
					chatID = entry.chatID
					break
				}
			}
			d.rt.mu.RUnlock()
		}
	}
	if chatID == "" {
		log.Printf("[im/%s] dot.send 丢弃：dot %q 没有绑定渠道", d.adapter.Platform(), send.DotID)
		return
	}
	text := strings.TrimSpace(send.Text)
	if text == "" && len(send.MediaRefs) == 0 {
		return
	}
	outgoing := Outgoing{ChatID: chatID, Text: text, ReplyTo: send.ReplyTo,
		Quote: send.Quote, Mentions: send.Mentions}
	// M3：MediaRefs 经 media.read 取回后由 adapter 上传；M1 只投文本。
	if err := d.adapter.Send(ctx, outgoing); err != nil {
		log.Printf("[im/%s] dot.send 发送失败（dot=%s chat=%s）: %v", d.adapter.Platform(), send.DotID, chatID, err)
	}
}

// routeForSession 按 master 会话反查路由（事件消费用）。
func (d *Driver) routeForSession(sessionID string) (route, bool) {
	d.rt.mu.RLock()
	defer d.rt.mu.RUnlock()
	entry, ok := d.rt.sessions[sessionID]
	return entry, ok
}

// approvalCardText 把一张审批卡渲染成 IM 文本（按钮平台后续版本换成按钮）。
func approvalCardText(card contracthub.InteractionView) string {
	var builder strings.Builder
	builder.WriteString("⏸ 需要你拍板")
	if card.ToolName != "" {
		builder.WriteString("（" + card.ToolName + "）")
	}
	builder.WriteString("\n")
	if strings.TrimSpace(card.Question) != "" {
		builder.WriteString(card.Question + "\n")
	}
	if strings.TrimSpace(card.Risk) != "" {
		builder.WriteString("风险：" + card.Risk + "\n")
	}
	for index, option := range card.Options {
		label := option.Label
		if strings.TrimSpace(label) == "" {
			label = option.ID
		}
		fmt.Fprintf(&builder, "  %d. %s\n", index+1, label)
	}
	builder.WriteString("回复编号拍板；『取消』= 作废这张卡。")
	return builder.String()
}

// handleApprovalOpened 渲染审批卡并登记待决（M3；R-D5 的驱动侧）。
// 投影缺席（老宿主）如实显示"投影缺失"——不编一张卡（port.HostEventView 的纪律）。
func (d *Driver) handleApprovalOpened(ctx context.Context, sessionID string, event port.HostEventView) {
	var payload contracthub.ApprovalEventPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		log.Printf("[im/%s] approval.opened 载荷解析失败: %v", d.adapter.Platform(), err)
		return
	}
	route, ok := d.routeForSession(sessionID)
	if !ok || route.chatID == "" {
		return
	}
	card := contracthub.InteractionView{ID: payload.DecisionID}
	if payload.Interaction != nil {
		card = *payload.Interaction
	}
	text := "⏸ 有一个决策点在等人（decision=" + payload.DecisionID + "）\n（投影缺失：老宿主没带可读卡面，去会话里处理）"
	if payload.Interaction != nil {
		text = approvalCardText(card)
	}
	pending := pendingApproval{
		sessionID:     sessionID,
		decisionID:    payload.DecisionID,
		interactionID: card.ID,
		options:       append([]contracthub.InteractionOption(nil), card.Options...),
	}
	if pending.interactionID == "" {
		pending.interactionID = payload.DecisionID
	}
	d.pendingMu.Lock()
	d.pending[route.chatID] = pending
	d.pendingMu.Unlock()
	_ = d.adapter.Send(ctx, Outgoing{ChatID: route.chatID, Text: text, ReplyTo: ""})
}

// handleApprovalClosed 卡片结案：清掉待决（人拍板/超时/作废都是 closed 事实）。
func (d *Driver) handleApprovalClosed(_ context.Context, sessionID string, event port.HostEventView) {
	var payload contracthub.ApprovalEventPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return
	}
	route, ok := d.routeForSession(sessionID)
	if !ok {
		return
	}
	d.pendingMu.Lock()
	if current, exists := d.pending[route.chatID]; exists && current.decisionID == payload.DecisionID {
		delete(d.pending, route.chatID)
	}
	d.pendingMu.Unlock()
}

// tryAnswerPending 处理审批卡的编号回复/取消；不是审批回复时返回 false（走
// 正常回合流程）。
func (d *Driver) tryAnswerPending(ctx context.Context, incoming Incoming) bool {
	if d.deps.Answers == nil {
		return false
	}
	text := strings.TrimSpace(incoming.Text)
	d.pendingMu.Lock()
	card, exists := d.pending[incoming.ChatID]
	d.pendingMu.Unlock()
	if !exists {
		return false
	}
	sessionID := card.sessionID
	interactionID := card.interactionID
	switch {
	case text == "取消" || strings.EqualFold(text, "cancel"):
		deletePending(d, incoming.ChatID)
		_, err := d.deps.Answers.AnswerInteraction(ctx, port.AnswerRequest{
			SessionID: sessionID, InteractionID: interactionID, OptionID: cancelOptionID,
			ClientMsgID: d.adapter.Platform() + ":" + incoming.MessageID,
		})
		if err != nil {
			_ = d.adapter.Send(ctx, Outgoing{ChatID: incoming.ChatID, Text: "作废失败：" + err.Error()})
			return true
		}
		_ = d.adapter.Send(ctx, Outgoing{ChatID: incoming.ChatID, Text: "已作废这张卡（决策点不批了）"})
		return true
	default:
		choice, ok := parseOptionChoice(text, len(card.options))
		if !ok {
			return false // 不是编号：当普通消息走回合流程（卡片继续挂着）
		}
		option := card.options[choice-1]
		deletePending(d, incoming.ChatID)
		_, err := d.deps.Answers.AnswerInteraction(ctx, port.AnswerRequest{
			SessionID: sessionID, InteractionID: interactionID, OptionID: option.ID,
			ClientMsgID: d.adapter.Platform() + ":" + incoming.MessageID,
		})
		if err != nil {
			_ = d.adapter.Send(ctx, Outgoing{ChatID: incoming.ChatID, Text: "拍板失败：" + err.Error()})
			return true
		}
		label := option.Label
		if strings.TrimSpace(label) == "" {
			label = option.ID
		}
		_ = d.adapter.Send(ctx, Outgoing{ChatID: incoming.ChatID, Text: "→ " + label + "（已提交）"})
		return true
	}
}

// cancelOptionID 是取消约定（与 TUI 的 resolveInteraction 同一字面量）。
const cancelOptionID = "__CANCEL__"

// snapshotWindowLimit 是 /activity 读快照的窗口（只要 View 投影，行数最小）。
const snapshotWindowLimit = 1

// parseOptionChoice 把文本折成 1-based 编号；非编号返回 false。
func parseOptionChoice(text string, optionCount int) (int, bool) {
	if optionCount == 0 || text == "" {
		return 0, false
	}
	for _, runeValue := range text {
		if runeValue < '0' || runeValue > '9' {
			return 0, false
		}
	}
	choice := 0
	for _, digit := range text {
		choice = choice*10 + int(digit-'0')
	}
	if choice < 1 || choice > optionCount {
		return 0, false
	}
	return choice, true
}

func deletePending(d *Driver, chatID string) {
	d.pendingMu.Lock()
	delete(d.pending, chatID)
	d.pendingMu.Unlock()
}

// handleActivity 处理 /activity（M2）：读 master 会话快照的 View 投影
// （runtime.teamwork_board），折成 In progress / Scheduled / Completed 三段。
// 数据源是既有投影（不新造任务列表判据——plan §3.6）。
func (d *Driver) handleActivity(ctx context.Context, incoming Incoming) {
	route, ok := d.routeFor(ctx, incoming)
	if !ok || route.chatID == "" {
		return
	}
	if d.deps.Reads == nil {
		_ = d.adapter.Send(ctx, Outgoing{ChatID: incoming.ChatID,
			Text: "/activity 不可用：快照读面未接线"})
		return
	}
	snapshot, err := d.deps.Reads.Snapshot(ctx, route.session, snapshotWindowLimit)
	if err != nil {
		_ = d.adapter.Send(ctx, Outgoing{ChatID: incoming.ChatID,
			Text: "/activity 读数失败：" + err.Error()})
		return
	}
	text := activityFromView(route.dotName, snapshot.View)
	_ = d.adapter.Send(ctx, Outgoing{ChatID: incoming.ChatID, Text: text})
}

// activityView 是 View 投影里 /activity 要的两格（只解需要的字段——
// protocol.Snapshot 的真身很大，驱动不整份展开）。
type activityView struct {
	Runtime struct {
		TeamworkBoard *struct {
			WorkItems []struct {
				ID     string `json:"id"`
				Title  string `json:"title,omitempty"`
				Status string `json:"status"`
				Role   string `json:"role,omitempty"`
			} `json:"work_items,omitempty"`
		} `json:"teamwork_board,omitempty"`
		ScheduledTasks []struct {
			ID    string `json:"id"`
			Title string `json:"title,omitempty"`
		} `json:"scheduled_tasks,omitempty"`
	} `json:"runtime"`
}

// activityStatusGroups 是 /activity 的三段词表（对齐 OpenAI Activity View）。
var activityStatusGroups = []struct {
	label  string
	status []string
}{
	{"In progress", []string{"running", "doing", "review"}},
	{"Scheduled", []string{"pending", "queued", "planned"}},
	{"Completed", []string{"done", "completed", "failed"}},
}

// activityFromView 把 View JSON 折成可读活动列表。
func activityFromView(dotName string, view json.RawMessage) string {
	var parsed activityView
	if len(view) > 0 {
		_ = json.Unmarshal(view, &parsed)
	}
	var builder strings.Builder
	fmt.Fprintf(&builder, "📋 %s 的活动\n", dotName)
	total := 0
	for _, group := range activityStatusGroups {
		lines := make([]string, 0, 4)
		if parsed.Runtime.TeamworkBoard != nil {
			for _, item := range parsed.Runtime.TeamworkBoard.WorkItems {
				if !containsFold(group.status, item.Status) {
					continue
				}
				title := item.Title
				if strings.TrimSpace(title) == "" {
					title = item.ID
				}
				line := "  • " + title
				if item.Role != "" {
					line += "（" + item.Role + "）"
				}
				lines = append(lines, line)
			}
		}
		if len(lines) == 0 && group.label == "Scheduled" && len(parsed.Runtime.ScheduledTasks) > 0 {
			for _, task := range parsed.Runtime.ScheduledTasks {
				lines = append(lines, "  • 定时任务 "+task.ID)
			}
		}
		fmt.Fprintf(&builder, "\n%s\n", group.label)
		if len(lines) == 0 {
			builder.WriteString("  （无）\n")
			continue
		}
		total += len(lines)
		builder.WriteString(strings.Join(lines, "\n") + "\n")
	}
	if total == 0 {
		builder.WriteString("\n（当前没有派发的任务；聊天里直接派活即可）\n")
	}
	return builder.String()
}

// containsFold 是大小写不敏感的词表包含判定（/activity 分组用）。
func containsFold(vocabulary []string, value string) bool {
	for _, item := range vocabulary {
		if strings.EqualFold(item, value) {
			return true
		}
	}
	return false
}
