package im

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// wechat_test.go —— 个人微信（OneBot v11 WS）适配器判据：
// 全部打在 httptest + gorilla Upgrader 的假网关上（hermetic，不连真实微信/网关）。

// fakeWechatGateway 是 OneBot v11 正向 WS 网关假实现：
//   - 可选校验 Authorization: Bearer <token>；
//   - 读客户端 action 帧并记录到 actions 通道；
//   - 按 replyMode 回 action 响应（ok / failed retcode 非 0 / silent 不回）；
//   - pushEvent 向当前连接广播事件帧。
type fakeWechatGateway struct {
	t            *testing.T
	server       *httptest.Server
	requireToken string
	upgrader     websocket.Upgrader

	mu          sync.Mutex
	conns       []*websocket.Conn
	authHeaders []string
	replyMode   string
	retcode     int
	writeMu     sync.Mutex

	actions   chan wechatAction
	connected chan *websocket.Conn
	closed    chan struct{}
	wg        sync.WaitGroup
}

type wechatAction struct {
	Action string          `json:"action"`
	Params map[string]any  `json:"params"`
	Echo   json.RawMessage `json:"echo"`
}

func newFakeWechatGateway(t *testing.T, requireToken string) *fakeWechatGateway {
	t.Helper()
	gateway := &fakeWechatGateway{
		t:            t,
		requireToken: requireToken,
		upgrader:     websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }},
		replyMode:    "ok",
		actions:      make(chan wechatAction, 32),
		connected:    make(chan *websocket.Conn, 16),
		closed:       make(chan struct{}),
	}
	gateway.server = httptest.NewServer(http.HandlerFunc(gateway.handleWS))
	t.Cleanup(func() {
		close(gateway.closed)
		gateway.dropConnections()
		gateway.wg.Wait()
		gateway.server.Close()
	})
	return gateway
}

func (g *fakeWechatGateway) wsURL() string {
	return "ws" + strings.TrimPrefix(g.server.URL, "http")
}

func (g *fakeWechatGateway) handleWS(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	if g.requireToken != "" && auth != "Bearer "+g.requireToken {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := g.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	g.mu.Lock()
	g.authHeaders = append(g.authHeaders, auth)
	g.conns = append(g.conns, conn)
	g.mu.Unlock()
	g.wg.Add(1)
	defer g.wg.Done()
	defer func() { _ = conn.Close() }()
	select {
	case g.connected <- conn:
	default:
	}
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var frame wechatAction
		if err := json.Unmarshal(data, &frame); err != nil {
			continue
		}
		select {
		case g.actions <- frame:
		case <-g.closed:
			return
		}
		g.mu.Lock()
		mode, retcode := g.replyMode, g.retcode
		g.mu.Unlock()
		switch mode {
		case "silent":
			// 不回响应（超时/取消/Close 测试）。
		case "failed":
			g.writeJSON(conn, map[string]any{
				"status": "failed", "retcode": retcode, "message": "mock failure", "echo": frame.Echo,
			})
		default:
			g.writeJSON(conn, map[string]any{
				"status": "ok", "retcode": 0, "data": map[string]any{"message_id": 1}, "echo": frame.Echo,
			})
		}
	}
}

func (g *fakeWechatGateway) writeJSON(conn *websocket.Conn, payload any) {
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = conn.WriteJSON(payload)
}

func (g *fakeWechatGateway) pushEvent(payload any) {
	g.t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		g.t.Fatalf("marshal event: %v", err)
	}
	g.mu.Lock()
	conns := append([]*websocket.Conn(nil), g.conns...)
	g.mu.Unlock()
	if len(conns) == 0 {
		g.t.Fatal("网关没有已建立连接，无法推送事件")
	}
	for _, conn := range conns {
		g.writeMu.Lock()
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = conn.WriteMessage(websocket.TextMessage, data)
		g.writeMu.Unlock()
	}
}

func (g *fakeWechatGateway) waitConnected(t *testing.T) *websocket.Conn {
	t.Helper()
	select {
	case conn := <-g.connected:
		return conn
	case <-time.After(3 * time.Second):
		t.Fatal("等待 WS 网关连接超时")
		return nil
	}
}

// connectWechat 等网关升级完成、且适配器记录当前连接（DialContext 返回并 setConn）。
func connectWechat(t *testing.T, gateway *fakeWechatGateway, adapter *wechatAdapter) *websocket.Conn {
	t.Helper()
	conn := gateway.waitConnected(t)
	deadline := time.Now().Add(2 * time.Second)
	for adapter.currentConn() == nil {
		if time.Now().After(deadline) {
			t.Fatal("等待适配器记录网关连接超时")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return conn
}

func (g *fakeWechatGateway) nextAction(t *testing.T) wechatAction {
	t.Helper()
	select {
	case action := <-g.actions:
		return action
	case <-time.After(3 * time.Second):
		t.Fatal("等待网关 action 超时")
		return wechatAction{}
	}
}

func (g *fakeWechatGateway) setReplyMode(mode string, retcode int) {
	g.mu.Lock()
	g.replyMode, g.retcode = mode, retcode
	g.mu.Unlock()
}

func (g *fakeWechatGateway) dropConnections() {
	g.mu.Lock()
	conns := g.conns
	g.conns = nil
	g.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func (g *fakeWechatGateway) firstAuthHeader() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.authHeaders) == 0 {
		return ""
	}
	return g.authHeaders[0]
}

func (g *fakeWechatGateway) authCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.authHeaders)
}

// newTestWechatAdapter 构造测试适配器（缩短超时与重连退避）。
func newTestWechatAdapter(t *testing.T, gateway *fakeWechatGateway, token string, allowedUsers, allowedGroups []string) *wechatAdapter {
	t.Helper()
	raw, err := NewWechatAdapter(WeChatConfig{
		WSURL:         gateway.wsURL(),
		AccessToken:   token,
		AllowedUsers:  allowedUsers,
		AllowedGroups: allowedGroups,
	})
	if err != nil {
		t.Fatalf("NewWechatAdapter: %v", err)
	}
	adapter := raw.(*wechatAdapter)
	adapter.actionTimeout = 2 * time.Second
	adapter.reconnectBackoff = 50 * time.Millisecond
	return adapter
}

func waitIncoming(t *testing.T, updates <-chan Incoming) Incoming {
	t.Helper()
	select {
	case incoming, ok := <-updates:
		if !ok {
			t.Fatal("updates 通道提前关闭")
		}
		return incoming
	case <-time.After(3 * time.Second):
		t.Fatal("等待入站消息超时")
		return Incoming{}
	}
}

func expectNoIncoming(t *testing.T, updates <-chan Incoming, wait time.Duration) {
	t.Helper()
	select {
	case incoming, ok := <-updates:
		if ok {
			t.Fatalf("不应投递的入站消息进入了通道：%+v", incoming)
		}
	case <-time.After(wait):
	}
}

func wechatPrivateEvent(selfID, userID any, messageID any, nickname string, message any) map[string]any {
	return map[string]any{
		"time":         1700000000,
		"self_id":      selfID,
		"post_type":    "message",
		"message_type": "private",
		"sub_type":     "friend",
		"message_id":   messageID,
		"user_id":      userID,
		"message":      message,
		"raw_message":  "",
		"sender": map[string]any{
			"user_id":  userID,
			"nickname": nickname,
		},
	}
}

func wechatTextMessage(text string) []map[string]any {
	return []map[string]any{
		{"type": "text", "data": map[string]any{"text": text}},
	}
}

func TestWechatRequiresValidWSURL(t *testing.T) {
	if _, err := NewWechatAdapter(WeChatConfig{}); err == nil {
		t.Fatal("缺 ws_url 应显式失败")
	}
	if _, err := NewWechatAdapter(WeChatConfig{WSURL: "http://127.0.0.1:3001"}); err == nil {
		t.Fatal("非 ws/wss scheme 应显式失败")
	}
	if _, err := NewWechatAdapter(WeChatConfig{WSURL: "ws://"}); err == nil {
		t.Fatal("缺 host 应显式失败")
	}
	adapter, err := NewWechatAdapter(WeChatConfig{WSURL: "ws://127.0.0.1:3001"})
	if err != nil {
		t.Fatalf("合法配置装配失败: %v", err)
	}
	if adapter.Platform() != WechatPlatform || WechatPlatform != "wechat" {
		t.Fatalf("Platform = %q, want wechat", adapter.Platform())
	}
	_ = adapter.Close()
}

func TestWechatConfigLoadAndBuildAdapter(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/im.yaml"
	content := `platforms:
  wechat:
    ws_url: "ws://127.0.0.1:3001"
    access_token: "test-token"
    allowed_users:
      - "10001"
      - " 10001 "
      - ""
    allowed_groups:
      - "20002"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if config.Platforms.WeChat == nil || config.Platforms.WeChat.WSURL != "ws://127.0.0.1:3001" {
		t.Fatalf("wechat 配置未解析：%+v", config.Platforms.WeChat)
	}
	if config.Platforms.Telegram != nil {
		t.Fatal("未配置 telegram 却解析出非空")
	}
	adapter, err := BuildAdapter(config)
	if err != nil {
		t.Fatalf("BuildAdapter wechat: %v", err)
	}
	if adapter.Platform() != WechatPlatform {
		t.Fatalf("Platform = %q", adapter.Platform())
	}
	wechat := adapter.(*wechatAdapter)
	if len(wechat.cfg.AllowedUsers) != 1 || wechat.cfg.AllowedUsers[0] != "10001" {
		t.Fatalf("allowed_users 规整不符：%+v", wechat.cfg.AllowedUsers)
	}
	_ = adapter.Close()

	// telegram 仍可单独装配。
	telegramConfig := Config{}
	telegramConfig.Platforms.Telegram = &TelegramConfig{Token: "test-token"}
	telegramAdapter, err := BuildAdapter(telegramConfig)
	if err != nil || telegramAdapter.Platform() != TelegramPlatform {
		t.Fatalf("BuildAdapter telegram 失败：%v %v", telegramAdapter, err)
	}

	// 同时配置两个平台 → 显式报错（不静默选一个）。
	both := Config{}
	both.Platforms.Telegram = &TelegramConfig{Token: "test-token"}
	both.Platforms.WeChat = &WeChatConfig{WSURL: "ws://127.0.0.1:3001"}
	if _, err := BuildAdapter(both); err == nil || !strings.Contains(err.Error(), "同时配置") {
		t.Fatalf("同时配置应显式报错：%v", err)
	}

	// 一个都不配 → 显式报错。
	if _, err := BuildAdapter(Config{}); err == nil {
		t.Fatal("无平台配置应显式失败")
	}
}

func TestWechatDecodeEventShapes(t *testing.T) {
	// 私聊：段数组（text/at/reply），自 id/发送者数字与字符串兼容。
	private := wechatPrivateEvent(99999, 10001, 9001, "小红", []map[string]any{
		{"type": "reply", "data": map[string]any{"id": "88"}},
		{"type": "text", "data": map[string]any{"text": "帮我看看"}},
		{"type": "at", "data": map[string]any{"qq": 10002, "name": "Alice"}},
	})
	raw, _ := json.Marshal(private)
	decoded, ok := decodeWechatEvent(raw)
	if !ok {
		t.Fatal("私聊事件应被解析")
	}
	incoming := decoded.incoming
	if incoming.ChatID != "private:10001" || incoming.MessageID != "9001" ||
		incoming.SenderID != "10001" || incoming.SenderName != "小红" ||
		incoming.ChatTitle != "小红" {
		t.Fatalf("私聊归一化不符：%+v", incoming)
	}
	if !strings.Contains(incoming.Text, "帮我看看") || !strings.Contains(incoming.Text, "@Alice") {
		t.Fatalf("私聊文本/@ 拼接不符：%q", incoming.Text)
	}
	if len(incoming.Mentions) != 1 || incoming.Mentions[0].TargetKind != dto.MentionTargetHuman ||
		incoming.Mentions[0].TargetID != "10002" || incoming.Mentions[0].DisplayName != "Alice" {
		t.Fatalf("私聊 mentions 不符：%+v", incoming.Mentions)
	}
	if incoming.Quote != nil {
		t.Fatalf("reply 不可靠映射时不得构造 QuoteRef：%+v", incoming.Quote)
	}
	if decoded.replyTo != "88" {
		t.Fatalf("replyTo = %q, want 88", decoded.replyTo)
	}

	// 群聊：CQ 字符串消息 + group_name + sender.card 优先。
	group := map[string]any{
		"time":         1700000000,
		"self_id":      99999,
		"post_type":    "message",
		"message_type": "group",
		"group_id":     30003,
		"group_name":   "研发值班群",
		"message_id":   "9002",
		"user_id":      10001,
		"message":      "[CQ:reply,id=77][CQ:at,qq=all] 大家好 [CQ:at,qq=20002,name=Bob] &amp; 收工",
		"raw_message":  "",
		"sender": map[string]any{
			"user_id":  10001,
			"nickname": "nick",
			"card":     "老张",
		},
	}
	raw, _ = json.Marshal(group)
	decoded, ok = decodeWechatEvent(raw)
	if !ok {
		t.Fatal("群聊事件应被解析")
	}
	incoming = decoded.incoming
	if incoming.ChatID != "group:30003" || incoming.ChatTitle != "研发值班群" ||
		incoming.MessageID != "9002" || incoming.SenderID != "10001" || incoming.SenderName != "老张" {
		t.Fatalf("群聊归一化不符：%+v", incoming)
	}
	if !strings.Contains(incoming.Text, "@全体成员") || !strings.Contains(incoming.Text, "大家好") ||
		!strings.Contains(incoming.Text, "@Bob") || !strings.Contains(incoming.Text, "& 收工") {
		t.Fatalf("CQ 文本提取不符：%q", incoming.Text)
	}
	if len(incoming.Mentions) != 2 ||
		incoming.Mentions[0].TargetKind != dto.MentionTargetAll ||
		incoming.Mentions[1].TargetKind != dto.MentionTargetHuman ||
		incoming.Mentions[1].TargetID != "20002" {
		t.Fatalf("CQ mentions 不符：%+v", incoming.Mentions)
	}
	if decoded.replyTo != "77" {
		t.Fatalf("CQ replyTo = %q, want 77", decoded.replyTo)
	}

	// 缺省群名：平台名 + 短标识（不把裸群号当展示名）。
	group["group_name"] = ""
	group["message"] = wechatTextMessage("hi")
	raw, _ = json.Marshal(group)
	decoded, ok = decodeWechatEvent(raw)
	if !ok {
		t.Fatal("缺省群名群聊应被解析")
	}
	if decoded.incoming.ChatTitle == "" || strings.Contains(decoded.incoming.ChatTitle, "30003") {
		t.Fatalf("缺省群标题不应暴露裸群号：%q", decoded.incoming.ChatTitle)
	}
}

func TestWechatAdapterHandshakeAndPrivateDelivery(t *testing.T) {
	gateway := newFakeWechatGateway(t, "s3cret-token")
	adapter := newTestWechatAdapter(t, gateway, "s3cret-token", []string{"10001"}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := adapter.Updates(ctx)
	connectWechat(t, gateway, adapter)
	if got := gateway.firstAuthHeader(); got != "Bearer s3cret-token" {
		t.Fatalf("鉴权头未按 Bearer 发送：%q", got)
	}

	gateway.pushEvent(wechatPrivateEvent(99999, 10001, 9001, "小红", wechatTextMessage("帮我看看日志")))
	incoming := waitIncoming(t, updates)
	if incoming.ChatID != "private:10001" || incoming.MessageID != "9001" ||
		incoming.SenderID != "10001" || incoming.Text != "帮我看看日志" {
		t.Fatalf("入站归一化不符：%+v", incoming)
	}
	_ = adapter.Close()
}

func TestWechatAdapterHandshakeRejectsBadToken(t *testing.T) {
	gateway := newFakeWechatGateway(t, "right-token")
	adapter := newTestWechatAdapter(t, gateway, "wrong-token", []string{"10001"}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := adapter.Updates(ctx)
	time.Sleep(250 * time.Millisecond)
	if gateway.authCount() != 0 {
		t.Fatal("错误 token 不应握手成功")
	}
	if err := adapter.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-updates:
		if ok {
			t.Fatal("拒绝握手后不应有入站消息")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close 后 updates 通道未关闭（goroutine 未终止）")
	}
}

func TestWechatAdapterIgnoresNonMessageAndSelf(t *testing.T) {
	gateway := newFakeWechatGateway(t, "")
	adapter := newTestWechatAdapter(t, gateway, "", []string{"10001"}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := adapter.Updates(ctx)
	connectWechat(t, gateway, adapter)

	gateway.pushEvent(map[string]any{"post_type": "meta_event", "meta_event_type": "heartbeat", "self_id": 99999})
	gateway.pushEvent(wechatPrivateEvent(10001, 10001, 8001, "自己", wechatTextMessage("self message")))
	gateway.pushEvent(map[string]any{
		"post_type": "message", "message_type": "guild", "message_id": 8002, "user_id": 10001,
		"message": wechatTextMessage("其他消息类型"),
	})
	gateway.pushEvent(wechatPrivateEvent(99999, 10001, 9002, "小红", wechatTextMessage("有效消息")))
	incoming := waitIncoming(t, updates)
	if incoming.MessageID != "9002" {
		t.Fatalf("应只收到有效消息，实际：%+v", incoming)
	}
	expectNoIncoming(t, updates, 150*time.Millisecond)
	_ = adapter.Close()
}

func TestWechatAdapterWhitelistFailClosed(t *testing.T) {
	t.Run("empty allowed_users denies all", func(t *testing.T) {
		gateway := newFakeWechatGateway(t, "")
		adapter := newTestWechatAdapter(t, gateway, "", nil, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		updates := adapter.Updates(ctx)
		connectWechat(t, gateway, adapter)
		gateway.pushEvent(wechatPrivateEvent(99999, 10001, 9101, "小红", wechatTextMessage("hi")))
		expectNoIncoming(t, updates, 300*time.Millisecond)
		_ = adapter.Close()
	})

	t.Run("non whitelisted sender denied", func(t *testing.T) {
		gateway := newFakeWechatGateway(t, "")
		adapter := newTestWechatAdapter(t, gateway, "", []string{"10001"}, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		updates := adapter.Updates(ctx)
		connectWechat(t, gateway, adapter)
		gateway.pushEvent(wechatPrivateEvent(99999, 999, 9102, "mallory", wechatTextMessage("hi")))
		expectNoIncoming(t, updates, 300*time.Millisecond)
		_ = adapter.Close()
	})

	t.Run("allowed_groups restricts groups only", func(t *testing.T) {
		gateway := newFakeWechatGateway(t, "")
		adapter := newTestWechatAdapter(t, gateway, "", []string{"10001"}, []string{"5005"})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		updates := adapter.Updates(ctx)
		connectWechat(t, gateway, adapter)

		groupMessage := func(groupID any, messageID any) map[string]any {
			return map[string]any{
				"time": 1700000000, "self_id": 99999,
				"post_type": "message", "message_type": "group",
				"group_id": groupID, "message_id": messageID, "user_id": 10001,
				"message": wechatTextMessage("群消息"),
				"sender":  map[string]any{"user_id": 10001, "nickname": "小红", "card": "小红"},
			}
		}
		gateway.pushEvent(groupMessage(4004, 9201))
		expectNoIncoming(t, updates, 250*time.Millisecond)

		gateway.pushEvent(groupMessage(5005, 9202))
		incoming := waitIncoming(t, updates)
		if incoming.ChatID != "group:5005" || incoming.MessageID != "9202" {
			t.Fatalf("白名单群消息未按预期投递：%+v", incoming)
		}

		// allowed_groups 不限制私聊。
		gateway.pushEvent(wechatPrivateEvent(99999, 10001, 9203, "小红", wechatTextMessage("私聊")))
		incoming = waitIncoming(t, updates)
		if incoming.ChatID != "private:10001" || incoming.MessageID != "9203" {
			t.Fatalf("私聊被 allowed_groups 误拦：%+v", incoming)
		}
		_ = adapter.Close()
	})
}

func TestWechatAdapterSendPrivateAndGroup(t *testing.T) {
	gateway := newFakeWechatGateway(t, "")
	adapter := newTestWechatAdapter(t, gateway, "", []string{"10001"}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	adapter.Updates(ctx)
	connectWechat(t, gateway, adapter)

	err := adapter.Send(ctx, Outgoing{
		ChatID:  "private:10001",
		Text:    "你好",
		ReplyTo: "55",
		Mentions: []dto.MentionRef{
			{TargetKind: dto.MentionTargetHuman, TargetID: "20002", DisplayName: "Bob"},
			{TargetKind: dto.MentionTargetAll},
			{TargetKind: dto.MentionTargetDot, TargetID: "dot-1"},
		},
	})
	if err != nil {
		t.Fatalf("Send private: %v", err)
	}
	privateAction := gateway.nextAction(t)
	if privateAction.Action != "send_private_msg" {
		t.Fatalf("action = %q, want send_private_msg", privateAction.Action)
	}
	if got, ok := privateAction.Params["user_id"].(float64); !ok || got != 10001 {
		t.Fatalf("user_id 参数不符：%#v", privateAction.Params["user_id"])
	}
	privateSegments := messageSegments(t, privateAction.Params)
	if len(privateSegments) != 4 {
		t.Fatalf("私聊段数 = %d（应 reply + 2 at + text；dot mention 跳过）：%+v", len(privateSegments), privateSegments)
	}
	if segmentType(privateSegments[0]) != "reply" || segmentDataString(privateSegments[0], "id") != "55" {
		t.Fatalf("reply 段不符：%#v", privateSegments[0])
	}
	if segmentType(privateSegments[1]) != "at" || segmentDataString(privateSegments[1], "qq") != "20002" {
		t.Fatalf("human at 段不符：%#v", privateSegments[1])
	}
	if segmentType(privateSegments[2]) != "at" || segmentDataString(privateSegments[2], "qq") != "all" {
		t.Fatalf("all at 段不符：%#v", privateSegments[2])
	}
	if segmentType(privateSegments[3]) != "text" || segmentDataString(privateSegments[3], "text") != "你好" {
		t.Fatalf("text 段不符：%#v", privateSegments[3])
	}
	for _, segment := range privateSegments {
		if segmentType(segment) == "at" && segmentDataString(segment, "qq") == "dot-1" {
			t.Fatal("不得把 Seelex DotID 当 QQ 乱 @")
		}
	}

	// 群聊：只发 text；非数字 human mention 不臆造 at；非数字 ReplyTo 忽略。
	err = adapter.Send(ctx, Outgoing{
		ChatID:  "group:20002",
		Text:    "群里好",
		ReplyTo: "not-a-number",
		Mentions: []dto.MentionRef{
			{TargetKind: dto.MentionTargetHuman, TargetID: "alice"},
		},
	})
	if err != nil {
		t.Fatalf("Send group: %v", err)
	}
	groupAction := gateway.nextAction(t)
	if groupAction.Action != "send_group_msg" {
		t.Fatalf("action = %q, want send_group_msg", groupAction.Action)
	}
	if got, ok := groupAction.Params["group_id"].(float64); !ok || got != 20002 {
		t.Fatalf("group_id 参数不符：%#v", groupAction.Params["group_id"])
	}
	groupSegments := messageSegments(t, groupAction.Params)
	if len(groupSegments) != 1 || segmentType(groupSegments[0]) != "text" ||
		segmentDataString(groupSegments[0], "text") != "群里好" {
		t.Fatalf("群聊段不符：%+v", groupSegments)
	}

	// 显式失败：空文本 / 未知前缀 / 非数字 id。
	for _, msg := range []Outgoing{
		{ChatID: "private:10001", Text: "   "},
		{ChatID: "10001", Text: "hi"},
		{ChatID: "private:abc", Text: "hi"},
		{ChatID: "group:", Text: "hi"},
	} {
		if err := adapter.Send(ctx, msg); err == nil {
			t.Fatalf("非法出站应显式失败：%+v", msg)
		}
	}
	_ = adapter.Close()
}

func messageSegments(t *testing.T, params map[string]any) []map[string]any {
	t.Helper()
	raw, ok := params["message"]
	if !ok {
		t.Fatalf("params 缺 message：%#v", params)
	}
	items, ok := raw.([]any)
	if !ok {
		t.Fatalf("message 不是段数组：%#v", raw)
	}
	segments := make([]map[string]any, 0, len(items))
	for _, item := range items {
		segment, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("message 段形状非法：%#v", item)
		}
		segments = append(segments, segment)
	}
	return segments
}

func segmentType(segment map[string]any) string {
	value, _ := segment["type"].(string)
	return value
}

func segmentDataString(segment map[string]any, key string) string {
	data, _ := segment["data"].(map[string]any)
	value, _ := data[key].(string)
	return value
}

func TestWechatAdapterSendFailureTimeoutCancelAndClose(t *testing.T) {
	const token = "very-secret-token-value"

	t.Run("retcode nonzero is explicit error without token", func(t *testing.T) {
		gateway := newFakeWechatGateway(t, token)
		gateway.setReplyMode("failed", 1200)
		adapter := newTestWechatAdapter(t, gateway, token, []string{"10001"}, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		adapter.Updates(ctx)
		connectWechat(t, gateway, adapter)
		err := adapter.Send(ctx, Outgoing{ChatID: "private:10001", Text: "hi"})
		if err == nil {
			t.Fatal("retcode 非 0 应报错")
		}
		if !strings.Contains(err.Error(), "retcode=1200") {
			t.Fatalf("错误应包含 retcode：%v", err)
		}
		if strings.Contains(err.Error(), token) {
			t.Fatalf("错误文案不得包含 access_token：%v", err)
		}
		_ = adapter.Close()
	})

	t.Run("action timeout is explicit error", func(t *testing.T) {
		gateway := newFakeWechatGateway(t, token)
		gateway.setReplyMode("silent", 0)
		adapter := newTestWechatAdapter(t, gateway, token, []string{"10001"}, nil)
		adapter.actionTimeout = 120 * time.Millisecond
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		adapter.Updates(ctx)
		connectWechat(t, gateway, adapter)
		err := adapter.Send(ctx, Outgoing{ChatID: "private:10001", Text: "hi"})
		if err == nil || !strings.Contains(err.Error(), "超时") {
			t.Fatalf("无响应应超时失败：%v", err)
		}
		if strings.Contains(err.Error(), token) {
			t.Fatalf("错误文案不得包含 access_token：%v", err)
		}
		_ = adapter.Close()
	})

	t.Run("ctx cancel aborts pending action", func(t *testing.T) {
		gateway := newFakeWechatGateway(t, token)
		gateway.setReplyMode("silent", 0)
		adapter := newTestWechatAdapter(t, gateway, token, []string{"10001"}, nil)
		adapter.actionTimeout = 5 * time.Second
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		adapter.Updates(ctx)
		connectWechat(t, gateway, adapter)
		sendCtx, sendCancel := context.WithTimeout(ctx, 150*time.Millisecond)
		defer sendCancel()
		err := adapter.Send(sendCtx, Outgoing{ChatID: "private:10001", Text: "hi"})
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ctx 取消应返回 deadline exceeded：%v", err)
		}
		if strings.Contains(err.Error(), token) {
			t.Fatalf("错误文案不得包含 access_token：%v", err)
		}
		_ = adapter.Close()
	})

	t.Run("close unblocks pending send", func(t *testing.T) {
		gateway := newFakeWechatGateway(t, token)
		gateway.setReplyMode("silent", 0)
		adapter := newTestWechatAdapter(t, gateway, token, []string{"10001"}, nil)
		adapter.actionTimeout = 5 * time.Second
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		adapter.Updates(ctx)
		connectWechat(t, gateway, adapter)
		done := make(chan error, 1)
		go func() {
			done <- adapter.Send(ctx, Outgoing{ChatID: "private:10001", Text: "hi"})
		}()
		_ = gateway.nextAction(t)
		if err := adapter.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("Close 后挂起的 Send 应返回错误")
			}
			if strings.Contains(err.Error(), token) {
				t.Fatalf("错误文案不得包含 access_token：%v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Close 未唤醒挂起的 Send")
		}
	})
}

func TestWechatAdapterCloseIdempotentAndReconnect(t *testing.T) {
	t.Run("close idempotent and closes updates", func(t *testing.T) {
		gateway := newFakeWechatGateway(t, "")
		adapter := newTestWechatAdapter(t, gateway, "", []string{"10001"}, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		updates := adapter.Updates(ctx)
		connectWechat(t, gateway, adapter)
		if err := adapter.Close(); err != nil {
			t.Fatal(err)
		}
		if err := adapter.Close(); err != nil {
			t.Fatalf("Close 应幂等：%v", err)
		}
		select {
		case _, ok := <-updates:
			if ok {
				t.Fatal("Close 后不应再有消息")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Close 后 updates 通道未关闭")
		}
		if err := adapter.Send(context.Background(), Outgoing{ChatID: "private:10001", Text: "hi"}); err == nil {
			t.Fatal("Close 后 Send 应显式失败")
		}
	})

	t.Run("disconnect reconnects and delivers again", func(t *testing.T) {
		gateway := newFakeWechatGateway(t, "")
		adapter := newTestWechatAdapter(t, gateway, "", []string{"10001"}, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		updates := adapter.Updates(ctx)
		connectWechat(t, gateway, adapter)
		gateway.pushEvent(wechatPrivateEvent(99999, 10001, 9301, "小红", wechatTextMessage("第一条")))
		if incoming := waitIncoming(t, updates); incoming.MessageID != "9301" {
			t.Fatalf("第一条不符：%+v", incoming)
		}
		gateway.dropConnections()
		connectWechat(t, gateway, adapter)
		gateway.pushEvent(wechatPrivateEvent(99999, 10001, 9302, "小红", wechatTextMessage("第二条")))
		if incoming := waitIncoming(t, updates); incoming.MessageID != "9302" {
			t.Fatalf("重连后消息不符：%+v", incoming)
		}
		_ = adapter.Close()
	})
}

// TestWechatDriverEndToEndApprovalAndActivity 用真实 wechat 适配器 + 假 OneBot 网关 +
// 既有 Driver 跑闭环：普通消息 → turn.on + 受理 ack、审批编号回复 → interaction.answer、
// /activity → 三段活动列表；全部经 OneBot action 帧出站。
func TestWechatDriverEndToEndApprovalAndActivity(t *testing.T) {
	gateway := newFakeWechatGateway(t, "")
	adapter := newTestWechatAdapter(t, gateway, "", []string{"10001"}, nil)
	dots := &fakeDots{
		dots: []dto.DotView{{
			ID: "dot-wx", Name: "atlas", Plugin: "atlas", Status: dto.DotStatusBound,
			Channel:          &dto.DotChannel{Platform: WechatPlatform, ChatID: "private:10001", Title: "小红"},
			ConversationRef:  &dto.DotConversationRef{DotID: "dot-wx", SessionID: "s-wechat"},
			MasterSessionRef: &dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: "s-wechat"},
		}},
		limit: 8,
	}
	turns := &fakeTurns{}
	observations := &fakeObservations{ch: make(chan port.Push, 16)}
	answers := &fakeAnswers{}
	reads := &fakeReads{view: `{"runtime":{"work_table":[{"id":"wi-1","task":"重构分片","status":"running"}]}}`}
	ledger, err := NewCorrLedger(t.TempDir(), WechatPlatform)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Deps{
			Dots: dots, Turns: turns, Observations: observations, Answers: answers, Reads: reads,
		}, adapter, Options{DriverID: "seelex-im"}, ledger)
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("驱动未随 ctx 退出")
		}
		_ = adapter.Close()
	}()
	connectWechat(t, gateway, adapter)

	// 1) 普通消息 → turn.on（corr = wechat:<message_id>）+ 受理回执 action。
	gateway.pushEvent(wechatPrivateEvent(99999, 10001, 7001, "小红", wechatTextMessage("帮我看看日志")))
	ackAction := gateway.nextAction(t)
	assertWechatSendAction(t, ackAction, "private", 10001)
	if text := lastTextSegment(t, ackAction.Params); !strings.Contains(text, "处理中") {
		t.Fatalf("受理回执文本不符：%q", text)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && turns.count() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if turns.count() != 1 {
		t.Fatalf("turn.on 提交数 = %d", turns.count())
	}
	request := turns.started[0]
	if request.SessionID != "s-wechat" || request.ClientMsgID != "wechat:7001" ||
		request.Text != "帮我看看日志" {
		t.Fatalf("回合提交不符：%+v", request)
	}
	if request.Dot == nil || request.Dot.Channel == nil || request.Dot.Channel.Platform != WechatPlatform ||
		request.Dot.Channel.ChatID != "private:10001" || request.Dot.ReplyTo != "7001" {
		t.Fatalf("Dot 渠道上下文不符：%+v", request.Dot)
	}

	// 2) 审批卡 → 编号文本 action；数字回复 → interaction.answer + 确认 action。
	observations.push(approvalOpenedPush("s-wechat", contracthub.InteractionView{
		ID: "card-wx", Question: "worker 想执行命令", ToolName: "bash",
		Options: []contracthub.InteractionOption{
			{ID: "allow", Label: "允许"},
			{ID: "deny", Label: "拒绝"},
		},
	}))
	cardAction := gateway.nextAction(t)
	assertWechatSendAction(t, cardAction, "private", 10001)
	cardText := lastTextSegment(t, cardAction.Params)
	if !strings.Contains(cardText, "需要你拍板") || !strings.Contains(cardText, "1. 允许") ||
		!strings.Contains(cardText, "2. 拒绝") {
		t.Fatalf("审批卡文本不符：%q", cardText)
	}

	gateway.pushEvent(wechatPrivateEvent(99999, 10001, 7002, "小红", wechatTextMessage("2")))
	confirmAction := gateway.nextAction(t)
	if text := lastTextSegment(t, confirmAction.Params); !strings.Contains(text, "已提交") {
		t.Fatalf("审批确认文本不符：%q", text)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && answers.count() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if answers.count() != 1 {
		t.Fatalf("裁决提交数 = %d", answers.count())
	}
	answer := answers.all()[0]
	if answer.SessionID != "s-wechat" || answer.InteractionID != "card-wx" ||
		answer.OptionID != "deny" || answer.ClientMsgID != "wechat:7002" {
		t.Fatalf("裁决参数不符：%+v", answer)
	}

	// 3) /activity 文本命令 → 活动三段回复 action（不产生新回合）。
	gateway.pushEvent(wechatPrivateEvent(99999, 10001, 7003, "小红", wechatTextMessage("/activity")))
	activityAction := gateway.nextAction(t)
	activityText := lastTextSegment(t, activityAction.Params)
	for _, want := range []string{"In progress", "重构分片", "Scheduled", "Completed"} {
		if !strings.Contains(activityText, want) {
			t.Fatalf("activity 回复缺 %q：\n%s", want, activityText)
		}
	}
	if turns.count() != 1 {
		t.Fatalf("/activity 不应产生新回合（count=%d）", turns.count())
	}
}

func assertWechatSendAction(t *testing.T, action wechatAction, kind string, target int64) {
	t.Helper()
	wantAction := "send_private_msg"
	wantKey := "user_id"
	if kind == "group" {
		wantAction = "send_group_msg"
		wantKey = "group_id"
	}
	if action.Action != wantAction {
		t.Fatalf("action = %q, want %s", action.Action, wantAction)
	}
	got, ok := action.Params[wantKey].(float64)
	if !ok || int64(got) != target {
		t.Fatalf("%s 参数不符：%#v", wantKey, action.Params[wantKey])
	}
}

func lastTextSegment(t *testing.T, params map[string]any) string {
	t.Helper()
	segments := messageSegments(t, params)
	if len(segments) == 0 {
		t.Fatal("出站消息没有段")
	}
	last := segments[len(segments)-1]
	if segmentType(last) != "text" {
		t.Fatalf("最后一段不是 text：%#v", last)
	}
	return segmentDataString(last, "text")
}
