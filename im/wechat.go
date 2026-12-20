package im

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// wechat.go —— 个人微信平台适配器（进程外 OneBot v11 WebSocket 网关）。
//
// 合规边界（docs/arch/dots-v2-session-centric-im.md §2.1）：Seelex 不内置微信
// 客户端破解 / DLL Hook / 逆向协议；本文件只消费**进程外标准协议网关**的
// OneBot v11 WebSocket 帧（正向 WS：驱动拨号网关），由独立桥进程隔离腾讯协议
// 风控。驱动层只负责：文本收发、白名单鉴权、@ 映射、编号审批卡文本往返。
//
// 凭据纪律：access_token 只从配置读，只放进握手请求头 `Authorization: Bearer`，
// 不打日志、不进错误文案；示例文件只放占位符。
//
// 平台约定（与 Dot 渠道绑定同字面量）：
//   - Platform = "wechat"（WechatPlatform）；
//   - ChatID  = `private:<user_id>` / `group:<group_id>`（全局唯一，避免私聊/群聊
//     数字碰撞；dot 注册表 ChannelRef.ChatID 填同一字面量）；
//   - MessageID = 平台 message_id 字符串（corr 幂等键）；
//   - SenderID = 发送者 QQ/user_id 字符串；
//   - Reply/Quote：OneBot reply 段只有平台 message_id，而现有 dto.QuoteRef 需要
//     内部 session_id/message_id；无法可靠映射，故不构造 QuoteRef（不编造非法
//     引用锚），只解析记录平台 reply id（测试与后续批次扩展用）；
//   - 媒体（图片/文件/语音）：本批只做文本，其他 message 段忽略；后续经既有
//     media.attach/media.read 链路接入，不在 adapter 里碰文件存储。

const (
	// WechatPlatform 是平台词表名（与 dot 注册表 ChannelRef.Platform 同字面量）。
	WechatPlatform = "wechat"
	// wechatActionTimeout 是等待 OneBot action 响应的默认预算。
	wechatActionTimeout = 15 * time.Second
	// wechatHandshakeTimeout 是 WebSocket 握手超时。
	wechatHandshakeTimeout = 10 * time.Second
	// wechatWriteTimeout 是单次写帧超时。
	wechatWriteTimeout = 10 * time.Second
	// wechatReconnectInitial 是断线/连接失败后的初始重连退避。
	wechatReconnectInitial = time.Second
	// wechatReconnectMax 是重连退避上限。
	wechatReconnectMax = 30 * time.Second
	// wechatUpdatesBuffer 是入站通道的缓冲大小。
	wechatUpdatesBuffer = 16
)

// WeChatConfig 是 wechat 平台的凭据配置（config/im.yaml 的 `platforms.wechat`）。
type WeChatConfig struct {
	// WSURL 是 OneBot v11 WebSocket 网关地址（ws:// 或 wss://；必填）。
	WSURL string `yaml:"ws_url" json:"ws_url"`
	// AccessToken 是网关鉴权 token（可选；凭据纪律：仅内存使用，不进日志/错误文案）。
	// 以 `Authorization: Bearer <access_token>` 请求头发送。
	AccessToken string `yaml:"access_token" json:"access_token"`
	// AllowedUsers 是发送者 QQ/user_id 白名单（字符串形式）。
	// **空 = 全部拒绝**（fail-closed，与 Telegram 同语义）。
	AllowedUsers []string `yaml:"allowed_users" json:"allowed_users"`
	// AllowedGroups 是群号白名单（可选）。**空 = 不额外限制群**（发送者白名单仍
	// 必查）；非空时只有列出的群消息会被放行（私聊不受它限制）。
	AllowedGroups []string `yaml:"allowed_groups" json:"allowed_groups"`
}

// wechatAdapter 是 Adapter 的个人微信（OneBot v11 WS）实现。
type wechatAdapter struct {
	cfg WeChatConfig

	updates   chan Incoming
	done      chan struct{}
	closeOnce sync.Once
	startOnce sync.Once

	// 连接状态（connMu 保护 conn；Close 与重连都可能动它）。
	connMu sync.Mutex
	conn   *websocket.Conn

	// 出站 action 写串行化与 echo → 响应等待表。
	writeMu   sync.Mutex
	pendingMu sync.Mutex
	pending   map[string]chan actionResult
	echoSeq   atomic.Uint64

	// 入站事件无界队列 + 泵：读循环绝不因 updates 通道满而阻塞（否则 driver 在
	// Send 等 action 响应时可能和读循环互等死锁）。
	eventsMu    sync.Mutex
	events      []Incoming
	eventsReady chan struct{}

	actionTimeout    time.Duration
	reconnectBackoff time.Duration
}

// actionResult 是 echo 匹配后的 action 结果（响应或连接错误）。
type actionResult struct {
	resp oneBotResponse
	err  error
}

// oneBotResponse 是 OneBot v11 action 响应帧。
type oneBotResponse struct {
	Status  string          `json:"status"`
	Retcode int             `json:"retcode"`
	Data    json.RawMessage `json:"data"`
	Echo    json.RawMessage `json:"echo"`
}

var (
	errWechatClosed       = fmt.Errorf("im: 微信适配器已关闭")
	errWechatDisconnected = fmt.Errorf("im: 微信网关连接已断开")
)

// NewWechatAdapter 装配 wechat 适配器（校验配置；连接在 Updates 启动后建立）。
func NewWechatAdapter(cfg WeChatConfig) (Adapter, error) {
	wsURL := strings.TrimSpace(cfg.WSURL)
	if wsURL == "" {
		return nil, fmt.Errorf("im: wechat ws_url 未配置（config/im.yaml 的 platforms.wechat.ws_url）")
	}
	parsed, err := url.Parse(wsURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "ws" && parsed.Scheme != "wss") {
		return nil, fmt.Errorf("im: wechat ws_url 非法（需要 ws:// 或 wss:// 网关地址）")
	}
	cfg.WSURL = wsURL
	cfg.AccessToken = strings.TrimSpace(cfg.AccessToken)
	cfg.AllowedUsers = normalizeIDList(cfg.AllowedUsers)
	cfg.AllowedGroups = normalizeIDList(cfg.AllowedGroups)
	return &wechatAdapter{
		cfg:              cfg,
		updates:          make(chan Incoming, wechatUpdatesBuffer),
		done:             make(chan struct{}),
		pending:          map[string]chan actionResult{},
		eventsReady:      make(chan struct{}, 1),
		actionTimeout:    wechatActionTimeout,
		reconnectBackoff: wechatReconnectInitial,
	}, nil
}

// normalizeIDList 去空白、丢空项、保序去重（白名单比较前统一规整）。
func normalizeIDList(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// Platform 实现 Adapter。
func (a *wechatAdapter) Platform() string { return WechatPlatform }

// Updates 实现 Adapter：起连接/读循环与事件泵，返回入站通道。
func (a *wechatAdapter) Updates(ctx context.Context) <-chan Incoming {
	a.startOnce.Do(func() { go a.run(ctx) })
	return a.updates
}

func (a *wechatAdapter) isClosed() bool {
	select {
	case <-a.done:
		return true
	default:
		return false
	}
}

// run 是连接生命周期：拨号 → 读帧 → 断线退避重连，直到 ctx 取消或 Close。
func (a *wechatAdapter) run(ctx context.Context) {
	defer close(a.updates)
	pumpDone := make(chan struct{})
	go a.pump(ctx, pumpDone)
	defer func() { <-pumpDone }()

	lifeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-a.done:
			cancel()
		case <-lifeCtx.Done():
		}
	}()

	backoff := a.reconnectBackoff
	if backoff <= 0 {
		backoff = wechatReconnectInitial
	}
	for {
		if lifeCtx.Err() != nil {
			return
		}
		conn, err := a.dial(lifeCtx)
		if err != nil {
			if lifeCtx.Err() != nil {
				return
			}
			log.Printf("[im/wechat] 连接网关失败: %v（%v 后重试）", err, backoff)
			if !waitOrDone(lifeCtx, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}
		backoff = a.reconnectBackoff
		if backoff <= 0 {
			backoff = wechatReconnectInitial
		}
		a.setConn(conn)
		log.Printf("[im/wechat] 已连接 OneBot v11 网关")
		stopClose := context.AfterFunc(lifeCtx, func() { _ = conn.Close() })
		readErr := a.readLoop(conn)
		stopClose()
		a.clearConn(conn)
		_ = conn.Close()
		a.failPending(errWechatDisconnected)
		if lifeCtx.Err() != nil {
			return
		}
		if readErr != nil {
			log.Printf("[im/wechat] 读取网关失败: %v（%v 后重连）", readErr, backoff)
		} else {
			log.Printf("[im/wechat] 网关连接断开（%v 后重连）", backoff)
		}
		if !waitOrDone(lifeCtx, backoff) {
			return
		}
		backoff = nextBackoff(backoff)
	}
}

func nextBackoff(current time.Duration) time.Duration {
	next := current * 2
	if next > wechatReconnectMax {
		return wechatReconnectMax
	}
	return next
}

func waitOrDone(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (a *wechatAdapter) dial(ctx context.Context) (*websocket.Conn, error) {
	header := http.Header{}
	if a.cfg.AccessToken != "" {
		header.Set("Authorization", "Bearer "+a.cfg.AccessToken)
	}
	dialer := &websocket.Dialer{
		HandshakeTimeout: wechatHandshakeTimeout,
		Proxy:            http.ProxyFromEnvironment,
	}
	conn, resp, err := dialer.DialContext(ctx, a.cfg.WSURL, header)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		// err 来自 gorilla 握手/网络错误，不包含 Authorization 头，故不含 token。
		return nil, fmt.Errorf("连接微信网关失败: %w", err)
	}
	return conn, nil
}

func (a *wechatAdapter) setConn(conn *websocket.Conn) {
	a.connMu.Lock()
	a.conn = conn
	a.connMu.Unlock()
}

func (a *wechatAdapter) clearConn(conn *websocket.Conn) {
	a.connMu.Lock()
	if a.conn == conn {
		a.conn = nil
	}
	a.connMu.Unlock()
}

func (a *wechatAdapter) currentConn() *websocket.Conn {
	a.connMu.Lock()
	defer a.connMu.Unlock()
	return a.conn
}

// readLoop 读帧直到连接断开；action 响应在 echo 表里唤醒 Send，事件进无界队列。
func (a *wechatAdapter) readLoop(conn *websocket.Conn) error {
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		a.handleFrame(data)
	}
}

// handleFrame 区分 OneBot v11 事件帧（有 post_type）与 action 响应帧（有 echo）。
func (a *wechatAdapter) handleFrame(data []byte) {
	var header struct {
		PostType string          `json:"post_type"`
		Echo     json.RawMessage `json:"echo"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		log.Printf("[im/wechat] 帧解析失败（跳过）: %v", err)
		return
	}
	if header.PostType != "" {
		a.handleEvent(data)
		return
	}
	echo := strings.TrimSpace(jsonScalarString(header.Echo))
	if echo == "" {
		return
	}
	var response oneBotResponse
	if err := json.Unmarshal(data, &response); err != nil {
		log.Printf("[im/wechat] action 响应解析失败（跳过）: %v", err)
		return
	}
	a.resolvePending(echo, actionResult{resp: response})
}

// handleEvent 解析事件并做白名单 fail-closed 校验，通过后入队。
func (a *wechatAdapter) handleEvent(data []byte) {
	decoded, ok := decodeWechatEvent(data)
	if !ok {
		return
	}
	incoming := decoded.incoming
	if !a.allowedSender(incoming.SenderID) {
		log.Printf("[im/wechat] 拒绝非白名单发送者 %q（chat=%s）", incoming.SenderID, incoming.ChatID)
		return
	}
	if strings.HasPrefix(incoming.ChatID, "group:") {
		groupID := strings.TrimPrefix(incoming.ChatID, "group:")
		if !a.allowedGroup(groupID) {
			log.Printf("[im/wechat] 拒绝不在 allowed_groups 的群 %q（sender=%s）", groupID, incoming.SenderID)
			return
		}
	}
	a.enqueue(incoming)
}

// allowedSender 判发送者白名单（fail-closed：空名单 = 全部拒绝）。
func (a *wechatAdapter) allowedSender(senderID string) bool {
	if senderID == "" {
		return false
	}
	for _, id := range a.cfg.AllowedUsers {
		if id == senderID {
			return true
		}
	}
	return false
}

// allowedGroup 判群白名单（空 = 不额外限制；发送者白名单仍必查）。
func (a *wechatAdapter) allowedGroup(groupID string) bool {
	if len(a.cfg.AllowedGroups) == 0 {
		return true
	}
	for _, id := range a.cfg.AllowedGroups {
		if id == groupID {
			return true
		}
	}
	return false
}

func (a *wechatAdapter) enqueue(incoming Incoming) {
	if a.isClosed() {
		return
	}
	a.eventsMu.Lock()
	a.events = append(a.events, incoming)
	a.eventsMu.Unlock()
	select {
	case a.eventsReady <- struct{}{}:
	default:
	}
}

// pump 把无界事件队列按序泵进 updates 通道，随 ctx/Close 退出。
func (a *wechatAdapter) pump(ctx context.Context, finished chan<- struct{}) {
	defer close(finished)
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.done:
			return
		case <-a.eventsReady:
		}
		for {
			a.eventsMu.Lock()
			if len(a.events) == 0 {
				a.eventsMu.Unlock()
				break
			}
			item := a.events[0]
			a.events = a.events[1:]
			a.eventsMu.Unlock()
			select {
			case a.updates <- item:
			case <-ctx.Done():
				return
			case <-a.done:
				return
			}
		}
	}
}

// Send 实现 Adapter：按 ChatID 前缀调用 send_private_msg / send_group_msg，
// 等 echo 对应的 action 响应（ctx 取消/关闭/超时均显式报错）。
func (a *wechatAdapter) Send(ctx context.Context, msg Outgoing) error {
	if a.isClosed() {
		return errWechatClosed
	}
	if strings.TrimSpace(msg.Text) == "" {
		return fmt.Errorf("im: 微信出站消息文本为空")
	}
	kind, targetID, err := parseWechatChatID(msg.ChatID)
	if err != nil {
		return err
	}
	numericID, err := strconv.ParseInt(targetID, 10, 64)
	if err != nil || numericID <= 0 {
		return fmt.Errorf("im: 微信 ChatID 目标 id 非法（需要数字 user_id / group_id）")
	}

	segments := make([]map[string]any, 0, len(msg.Mentions)+2)
	if replyTo := strings.TrimSpace(msg.ReplyTo); replyTo != "" {
		if _, parseErr := strconv.ParseInt(replyTo, 10, 64); parseErr == nil {
			segments = append(segments, map[string]any{
				"type": "reply", "data": map[string]any{"id": replyTo},
			})
		}
	}
	for _, mention := range msg.Mentions {
		switch mention.TargetKind {
		case dto.MentionTargetAll:
			segments = append(segments, map[string]any{
				"type": "at", "data": map[string]any{"qq": "all"},
			})
		case dto.MentionTargetHuman:
			target := strings.TrimSpace(mention.TargetID)
			if target == "" {
				continue
			}
			if _, parseErr := strconv.ParseInt(target, 10, 64); parseErr != nil {
				continue // 非 QQ 数字不臆造 at
			}
			segments = append(segments, map[string]any{
				"type": "at", "data": map[string]any{"qq": target},
			})
		case dto.MentionTargetDot:
			// DotID 是 Seelex 内部标识，无法反查 QQ，不乱 @。
		}
	}
	segments = append(segments, map[string]any{
		"type": "text", "data": map[string]any{"text": msg.Text},
	})

	action := "send_private_msg"
	params := map[string]any{"user_id": numericID, "message": segments}
	if kind == "group" {
		action = "send_group_msg"
		params = map[string]any{"group_id": numericID, "message": segments}
	}
	_, err = a.callAction(ctx, action, params)
	return err
}

// parseWechatChatID 解析 `private:<id>` / `group:<id>` 前缀。
func parseWechatChatID(chatID string) (string, string, error) {
	switch {
	case strings.HasPrefix(chatID, "private:"):
		id := strings.TrimSpace(strings.TrimPrefix(chatID, "private:"))
		if id == "" {
			return "", "", fmt.Errorf("im: 微信 ChatID 缺少 user_id（private:<id>）")
		}
		return "private", id, nil
	case strings.HasPrefix(chatID, "group:"):
		id := strings.TrimSpace(strings.TrimPrefix(chatID, "group:"))
		if id == "" {
			return "", "", fmt.Errorf("im: 微信 ChatID 缺少 group_id（group:<id>）")
		}
		return "group", id, nil
	default:
		return "", "", fmt.Errorf("im: 未知微信 ChatID 前缀（需要 private:<user_id> 或 group:<group_id>）")
	}
}

// callAction 发一条 OneBot action 并等待同 echo 响应。
func (a *wechatAdapter) callAction(ctx context.Context, action string, params map[string]any) (oneBotResponse, error) {
	if a.isClosed() {
		return oneBotResponse{}, errWechatClosed
	}
	if err := ctx.Err(); err != nil {
		return oneBotResponse{}, fmt.Errorf("im: 微信网关请求被取消（action=%s）: %w", action, err)
	}
	conn := a.currentConn()
	if conn == nil {
		return oneBotResponse{}, fmt.Errorf("im: 微信网关尚未连接")
	}
	echo := fmt.Sprintf("seelex-wechat-%d", a.echoSeq.Add(1))
	resultCh := make(chan actionResult, 1)
	a.pendingMu.Lock()
	a.pending[echo] = resultCh
	a.pendingMu.Unlock()
	defer a.removePending(echo)

	frame := map[string]any{"action": action, "params": params, "echo": echo}
	a.writeMu.Lock()
	_ = conn.SetWriteDeadline(time.Now().Add(wechatWriteTimeout))
	writeErr := conn.WriteJSON(frame)
	a.writeMu.Unlock()
	if writeErr != nil {
		return oneBotResponse{}, fmt.Errorf("im: 发送微信网关请求失败（action=%s）: %w", action, writeErr)
	}

	timeout := a.actionTimeout
	if timeout <= 0 {
		timeout = wechatActionTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-resultCh:
		if result.err != nil {
			return oneBotResponse{}, result.err
		}
		if result.resp.Retcode != 0 || strings.EqualFold(result.resp.Status, "failed") {
			return oneBotResponse{}, fmt.Errorf("im: 微信网关返回失败（action=%s status=%s retcode=%d）",
				action, result.resp.Status, result.resp.Retcode)
		}
		return result.resp, nil
	case <-ctx.Done():
		return oneBotResponse{}, fmt.Errorf("im: 微信网关请求被取消（action=%s）: %w", action, ctx.Err())
	case <-a.done:
		return oneBotResponse{}, errWechatClosed
	case <-timer.C:
		return oneBotResponse{}, fmt.Errorf("im: 微信网关响应超时（action=%s）", action)
	}
}

func (a *wechatAdapter) resolvePending(echo string, result actionResult) {
	a.pendingMu.Lock()
	ch, ok := a.pending[echo]
	if ok {
		delete(a.pending, echo)
	}
	a.pendingMu.Unlock()
	if ok {
		select {
		case ch <- result:
		default:
		}
	}
}

func (a *wechatAdapter) removePending(echo string) {
	a.pendingMu.Lock()
	delete(a.pending, echo)
	a.pendingMu.Unlock()
}

// failPending 在断线/关闭时唤醒所有等待中的 Send（绝不悬挂）。
func (a *wechatAdapter) failPending(err error) {
	a.pendingMu.Lock()
	pending := a.pending
	a.pending = map[string]chan actionResult{}
	a.pendingMu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- actionResult{err: err}:
		default:
		}
	}
}

// Close 实现 Adapter（幂等）：关连接、唤醒等待中的 Send、终止连接循环。
func (a *wechatAdapter) Close() error {
	a.closeOnce.Do(func() {
		close(a.done)
		conn := a.currentConn()
		if conn != nil {
			_ = conn.Close()
		}
		a.failPending(errWechatClosed)
	})
	return nil
}

// ---------------------------------------------------------------------------
// OneBot v11 事件解析
// ---------------------------------------------------------------------------

// oneBotEvent 是 OneBot v11 message 事件的所需子集。
type oneBotEvent struct {
	SelfID      json.RawMessage `json:"self_id"`
	PostType    string          `json:"post_type"`
	MessageType string          `json:"message_type"`
	MessageID   json.RawMessage `json:"message_id"`
	UserID      json.RawMessage `json:"user_id"`
	GroupID     json.RawMessage `json:"group_id"`
	GroupName   string          `json:"group_name"` // 部分网关扩展；标准 v11 可能没有
	Message     json.RawMessage `json:"message"`
	RawMessage  string          `json:"raw_message"`
	Sender      *struct {
		UserID   json.RawMessage `json:"user_id"`
		Nickname string          `json:"nickname"`
		Card     string          `json:"card"`
		Remark   string          `json:"remark"`
	} `json:"sender"`
}

// oneBotSegment 是 OneBot v11 消息段（数组格式）。
type oneBotSegment struct {
	Type string `json:"type"`
	Data struct {
		Text string          `json:"text"`
		QQ   json.RawMessage `json:"qq"`
		ID   json.RawMessage `json:"id"`
		Name string          `json:"name"`
	} `json:"data"`
}

// decodedWechatMessage 是一条解码后的入站消息。
// replyTo 是 OneBot reply 段的平台 message_id；现有 QuoteRef 需要内部会话/消息 id，
// 不能可靠映射，故只解析记录、不填 Incoming.Quote（不编造非法引用锚）。
type decodedWechatMessage struct {
	incoming Incoming
	replyTo  string
}

// decodeWechatEvent 把 OneBot v11 事件 JSON 归一成 Incoming。
// 只接受 post_type=="message" 且 message_type 为 private/group 的非自身消息。
func decodeWechatEvent(data []byte) (decodedWechatMessage, bool) {
	var event oneBotEvent
	if err := json.Unmarshal(data, &event); err != nil {
		log.Printf("[im/wechat] 事件解析失败（跳过）: %v", err)
		return decodedWechatMessage{}, false
	}
	if event.PostType != "message" {
		return decodedWechatMessage{}, false
	}
	if event.MessageType != "private" && event.MessageType != "group" {
		return decodedWechatMessage{}, false
	}
	messageID := jsonScalarString(event.MessageID)
	if messageID == "" {
		return decodedWechatMessage{}, false
	}
	senderID := jsonScalarString(event.UserID)
	senderUserID := ""
	if event.Sender != nil {
		senderUserID = jsonScalarString(event.Sender.UserID)
	}
	if senderID == "" {
		senderID = senderUserID
	}
	if senderID == "" {
		return decodedWechatMessage{}, false
	}
	selfID := jsonScalarString(event.SelfID)
	if selfID != "" && (senderID == selfID || senderUserID == selfID) {
		return decodedWechatMessage{}, false
	}

	nickname, card, remark := "", "", ""
	if event.Sender != nil {
		nickname = strings.TrimSpace(event.Sender.Nickname)
		card = strings.TrimSpace(event.Sender.Card)
		remark = strings.TrimSpace(event.Sender.Remark)
	}

	var chatID, chatTitle, senderName string
	switch event.MessageType {
	case "private":
		chatID = "private:" + senderID
		senderName = firstNonEmpty(nickname, card, remark)
		if senderName == "" {
			senderName = "微信用户"
			chatTitle = "微信用户 · " + shortWechatID(senderID)
		} else {
			chatTitle = senderName
		}
	case "group":
		groupID := jsonScalarString(event.GroupID)
		if groupID == "" {
			return decodedWechatMessage{}, false
		}
		chatID = "group:" + groupID
		senderName = firstNonEmpty(card, nickname, remark)
		if senderName == "" {
			senderName = "微信用户"
		}
		if title := strings.TrimSpace(event.GroupName); title != "" {
			chatTitle = title
		} else {
			chatTitle = "微信群 · " + shortWechatID(groupID)
		}
	default:
		return decodedWechatMessage{}, false
	}

	text, mentions, replyTo := decodeWechatMessage(event.Message, event.RawMessage)
	if strings.TrimSpace(text) == "" {
		return decodedWechatMessage{}, false
	}
	incoming := Incoming{
		ChatID:     chatID,
		ChatTitle:  chatTitle,
		MessageID:  messageID,
		SenderID:   senderID,
		SenderName: senderName,
		Text:       text,
		Mentions:   mentions,
		// Quote 留空：OneBot reply 只有平台 message_id，无法可靠映射内部 QuoteRef。
	}
	return decodedWechatMessage{incoming: incoming, replyTo: replyTo}, true
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// jsonScalarString 读取 OneBot 里既可能是数字也可能是字符串的标量字段。
func jsonScalarString(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if strings.HasPrefix(trimmed, "\"") {
		var value string
		if err := json.Unmarshal(raw, &value); err == nil {
			return value
		}
		return ""
	}
	return trimmed
}

// shortWechatID 把缺省展示标识折成短后缀（不把裸长 id 当展示名）。
func shortWechatID(id string) string {
	runes := []rune(id)
	if len(runes) <= 4 {
		return id
	}
	return "…" + string(runes[len(runes)-4:])
}

// decodeWechatMessage 解析 OneBot message 字段（段数组 / CQ 字符串 / 纯字符串）。
// 返回文本拼接、显式 @ 列表、平台 reply id。
func decodeWechatMessage(raw json.RawMessage, rawMessage string) (string, []dto.MentionRef, string) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		if strings.TrimSpace(rawMessage) != "" {
			return parseCQMessage(rawMessage)
		}
		return "", nil, ""
	}
	if strings.HasPrefix(trimmed, "[") {
		var segments []oneBotSegment
		if err := json.Unmarshal(raw, &segments); err != nil {
			log.Printf("[im/wechat] message 段解析失败（跳过）: %v", err)
			return "", nil, ""
		}
		var builder strings.Builder
		var mentions []dto.MentionRef
		var replyTo string
		for _, segment := range segments {
			switch segment.Type {
			case "text":
				builder.WriteString(segment.Data.Text)
			case "at":
				qq := strings.TrimSpace(jsonScalarString(segment.Data.QQ))
				if qq == "" {
					continue
				}
				appendMention(&builder, &mentions, qq, segment.Data.Name)
			case "reply":
				if id := strings.TrimSpace(jsonScalarString(segment.Data.ID)); id != "" {
					replyTo = id
				}
			default:
				// image/face/record 等非文本段本批忽略。
			}
		}
		return strings.TrimSpace(builder.String()), mentions, replyTo
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return parseCQMessage(text)
	}
	if strings.TrimSpace(rawMessage) != "" {
		return parseCQMessage(rawMessage)
	}
	return "", nil, ""
}

// appendMention 追加可读 @ 文本与结构化 MentionRef。
// OneBot qq=all → MentionTargetAll；其他数字 qq → MentionTargetHuman。
func appendMention(builder *strings.Builder, mentions *[]dto.MentionRef, qq, name string) {
	if qq == "all" {
		*mentions = append(*mentions, dto.MentionRef{TargetKind: dto.MentionTargetAll})
		appendAtText(builder, "@全体成员")
		return
	}
	display := strings.TrimSpace(name)
	*mentions = append(*mentions, dto.MentionRef{
		TargetKind:  dto.MentionTargetHuman,
		TargetID:    qq,
		DisplayName: display,
	})
	label := display
	if label == "" {
		label = qq
	}
	appendAtText(builder, "@"+label)
}

func appendAtText(builder *strings.Builder, text string) {
	if builder.Len() > 0 {
		current := builder.String()
		last := current[len(current)-1]
		if last != ' ' && last != '\n' && last != '\t' {
			builder.WriteByte(' ')
		}
	}
	builder.WriteString(text)
	builder.WriteByte(' ')
}

var (
	cqCodePattern = regexp.MustCompile(`\[CQ:([A-Za-z0-9_.-]+)((?:,[^\]]*)?)\]`)
	cqUnescaper   = strings.NewReplacer("&#91;", "[", "&#93;", "]", "&#44;", ",", "&amp;", "&")
)

// parseCQMessage 简单提取 CQ 字符串消息里的文本、at 与 reply。
// 无 CQ 码的纯文本保持原样（仅去首尾空白）。
func parseCQMessage(text string) (string, []dto.MentionRef, string) {
	matches := cqCodePattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return strings.TrimSpace(text), nil, ""
	}
	var builder strings.Builder
	var mentions []dto.MentionRef
	var replyTo string
	cursor := 0
	for _, match := range matches {
		builder.WriteString(cqUnescaper.Replace(text[cursor:match[0]]))
		codeType := text[match[2]:match[3]]
		params := parseCQParams(text[match[4]:match[5]])
		switch codeType {
		case "at":
			qq := strings.TrimSpace(params["qq"])
			if qq != "" {
				appendMention(&builder, &mentions, qq, params["name"])
			}
		case "reply":
			if id := strings.TrimSpace(params["id"]); id != "" {
				replyTo = id
			}
		default:
			// image/face 等非文本码本批忽略。
		}
		cursor = match[1]
	}
	builder.WriteString(cqUnescaper.Replace(text[cursor:]))
	return strings.TrimSpace(builder.String()), mentions, replyTo
}

// parseCQParams 解析 `[CQ:type,k=v,k=v]` 的参数段（值做 CQ 实体反转义）。
func parseCQParams(raw string) map[string]string {
	params := map[string]string{}
	raw = strings.TrimPrefix(raw, ",")
	if raw == "" {
		return params
	}
	for _, pair := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		params[key] = cqUnescaper.Replace(value)
	}
	return params
}
