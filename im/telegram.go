package im

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// telegram.go —— 首发平台适配器（N1 拍板：Telegram Bot）。
//
// 为什么用裸 HTTP 长轮询而不是 SDK/webhook：
//   - getUpdates 长轮询不需要公网地址与 TLS 证书（本机 / 内网就能跑全闭环）；
//   - 平台侧天然 store-and-forward：驱动崩溃期间的 update 缓存在 Telegram，
//     重连后从 offset 续拉——"驱动可随时生灭"的常驻铁律（plan §2.3）由平台兜底；
//   - 依赖面最小：本包的门禁（禁 application/backend/store）再加一个第三方 SDK
//     只会让审计面变大。
//
// token 是凭据：只从 config 读（config/im.yaml，示例文件不含真 token），不打日志、
// 不进错误文案。

const (
	// TelegramPlatform 是平台词表名（与 dot 注册表 ChannelRef.Platform 同字面量）。
	TelegramPlatform = "telegram"
	// telegramAPIBase 是 Bot API 的默认基地址（测试用 httptest 覆盖）。
	telegramAPIBase = "https://api.telegram.org"
	// telegramLongPollTimeout 是 getUpdates 的服务端挂起秒数（平台推荐 25-30s）。
	telegramLongPollTimeout = 25 * time.Second
	// telegramRequestTimeout 是单次 API 请求的客户端超时（比长轮询多留余量）。
	telegramRequestTimeout = 40 * time.Second
)

// TelegramConfig 是 telegram 平台的凭据配置（config/im.yaml 的 `platforms.telegram`）。
type TelegramConfig struct {
	// Token 是 bot token（BotFather 发的那一份；凭据纪律：不进日志/错误文案）。
	Token string `yaml:"token" json:"token"`
	// AllowedUsers 是发送者白名单（telegram 数字 user id 的字符串形式）。
	// **空 = 全部拒绝**（fail-closed，鉴权在驱动——plan §6.4 红线 1）。
	AllowedUsers []string `yaml:"allowed_users" json:"allowed_users"`
	// APIBase 覆盖 API 基地址（自托管 bot api server / 测试注入用；空 = 官方）。
	APIBase string `yaml:"api_base" json:"api_base"`
}

// telegramAdapter 是 Adapter 的 telegram 实现。
type telegramAdapter struct {
	cfg     TelegramConfig
	client  *http.Client
	apiBase string
	updates chan Incoming
	// offset 是 getUpdates 的续拉游标（崩溃后从平台缓存的下一条续拉）。
	offset    int64
	offsetMu  sync.Mutex
	closeOnce sync.Once
	done      chan struct{}
}

// NewTelegramAdapter 装配 telegram 适配器。
func NewTelegramAdapter(cfg TelegramConfig) (Adapter, error) {
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, fmt.Errorf("im: telegram token 未配置（config/im.yaml 的 platforms.telegram.token）")
	}
	base := cfg.APIBase
	if strings.TrimSpace(base) == "" {
		base = telegramAPIBase
	}
	base = strings.TrimRight(base, "/")
	return &telegramAdapter{
		cfg:     cfg,
		client:  &http.Client{Timeout: telegramRequestTimeout},
		apiBase: base,
		updates: make(chan Incoming, 16),
		done:    make(chan struct{}),
	}, nil
}

// Platform 实现 Adapter。
func (a *telegramAdapter) Platform() string { return TelegramPlatform }

// allowed 判发送者白名单（fail-closed：空名单 = 全部拒绝）。
func (a *telegramAdapter) allowed(senderID string) bool {
	if senderID == "" {
		return false
	}
	for _, id := range a.cfg.AllowedUsers {
		if strings.TrimSpace(id) == senderID {
			return true
		}
	}
	return false
}

// Updates 实现 Adapter：起一条长轮询 goroutine，把文本消息投进通道。
// 非文本（贴纸/媒体/编辑）在 M1 忽略（媒体随 M3 经 media.attach）。
func (a *telegramAdapter) Updates(ctx context.Context) <-chan Incoming {
	go a.pollLoop(ctx)
	return a.updates
}

func (a *telegramAdapter) pollLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			a.closeOnce.Do(func() { close(a.updates) })
			return
		case <-a.done:
			a.closeOnce.Do(func() { close(a.updates) })
			return
		default:
		}
		updates, nextOffset, err := a.getUpdates(ctx)
		if err != nil {
			if ctx.Err() != nil {
				a.closeOnce.Do(func() { close(a.updates) })
				return
			}
			// 平台抖动/限流：退避后继续（平台消息没丢，offset 没推进）。
			log.Printf("[im/telegram] getUpdates: %v（2s 后重试）", err)
			select {
			case <-time.After(2 * time.Second):
				continue
			case <-ctx.Done():
				a.closeOnce.Do(func() { close(a.updates) })
				return
			}
		}
		// offset **先推进、后投递**（真实 Telegram 客户端语义：确认收到即推进）。
		// 顺序反了的话，投递端一阻塞（消费慢/通道满），offset 永远不前进，
		// 同一条 update 会被反复拉取并塞满通道——本仓库第一次真机联调就栽在这里。
		a.offsetMu.Lock()
		if nextOffset > a.offset {
			a.offset = nextOffset
		}
		a.offsetMu.Unlock()
		if len(updates) == 0 {
			// 空轮：退避一下再拉（真平台有 long-poll 兜底，假平台/本地服务器会
			// 立刻返回——不退避就是打满 CPU 的忙轮询）。
			select {
			case <-time.After(300 * time.Millisecond):
			case <-ctx.Done():
				a.closeOnce.Do(func() { close(a.updates) })
				return
			}
			continue
		}
		for _, update := range updates {
			incoming, ok := a.decodeUpdate(update)
			if !ok {
				continue
			}
			if !a.allowed(incoming.SenderID) {
				log.Printf("[im/telegram] 拒绝非白名单发送者 %q（chat=%s）", incoming.SenderID, incoming.ChatID)
				continue
			}
			select {
			case a.updates <- incoming:
			case <-ctx.Done():
				a.closeOnce.Do(func() { close(a.updates) })
				return
			}
		}
	}
}

// decodeUpdate 抽取一条文本消息；非文本/无正文的 update 返回 false（M1 口径）。
func (a *telegramAdapter) decodeUpdate(raw json.RawMessage) (Incoming, bool) {
	var update struct {
		UpdateID int64 `json:"update_id"`
		Message  *struct {
			MessageID int64  `json:"message_id"`
			Date      int64  `json:"date"`
			Text      string `json:"text"`
			Chat      struct {
				ID    int64  `json:"id"`
				Title string `json:"title"`
			} `json:"chat"`
			From *struct {
				ID        int64  `json:"id"`
				FirstName string `json:"first_name"`
				Username  string `json:"username"`
			} `json:"from"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &update); err != nil {
		log.Printf("[im/telegram] update 解析失败（跳过）: %v", err)
		return Incoming{}, false
	}
	if update.Message == nil || strings.TrimSpace(update.Message.Text) == "" || update.Message.From == nil {
		return Incoming{}, false
	}
	senderName := update.Message.From.FirstName
	if update.Message.From.Username != "" {
		senderName = update.Message.From.Username
	}
	return Incoming{
		ChatID:     strconv.FormatInt(update.Message.Chat.ID, 10),
		ChatTitle:  update.Message.Chat.Title,
		MessageID:  strconv.FormatInt(update.Message.MessageID, 10),
		SenderID:   strconv.FormatInt(update.Message.From.ID, 10),
		SenderName: senderName,
		Text:       update.Message.Text,
	}, true
}

// getUpdates 拉一轮 update（长轮询；成功返回本轮 updates 与下一个 offset）。
func (a *telegramAdapter) getUpdates(ctx context.Context) ([]json.RawMessage, int64, error) {
	a.offsetMu.Lock()
	offset := a.offset
	a.offsetMu.Unlock()
	endpoint := a.apiBase + "/bot" + a.cfg.Token + "/getUpdates"
	q := url.Values{}
	q.Set("timeout", strconv.Itoa(int(telegramLongPollTimeout/time.Second)))
	q.Set("offset", strconv.FormatInt(offset+1, 10))
	q.Set("allowed_updates", `["message"]`)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, offset, err
	}
	response, err := a.client.Do(request)
	if err != nil {
		return nil, offset, err
	}
	defer response.Body.Close()
	var body struct {
		OK          bool              `json:"ok"`
		Description string            `json:"description"`
		Result      []json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		return nil, offset, fmt.Errorf("telegram 响应解析失败: %w", err)
	}
	if !body.OK {
		// description 可能带 token 吗？Telegram 的错误文案是 401 Unauthorized /
		// "Not Found"——不带 token；但保险起见不打印原始文案，按状态归类。
		return nil, offset, fmt.Errorf("telegram getUpdates 失败（检查 token / 网络）")
	}
	next := offset
	for _, item := range body.Result {
		var update struct {
			UpdateID int64 `json:"update_id"`
		}
		if err := json.Unmarshal(item, &update); err == nil && update.UpdateID > next {
			next = update.UpdateID
		}
	}
	return body.Result, next, nil
}

// Send 实现 Adapter：sendMessage（纯文本；ReplyTo 非空时带回复锚点）。
func (a *telegramAdapter) Send(ctx context.Context, msg Outgoing) error {
	endpoint := a.apiBase + "/bot" + a.cfg.Token + "/sendMessage"
	form := url.Values{}
	form.Set("chat_id", msg.ChatID)
	form.Set("text", msg.Text)
	if strings.TrimSpace(msg.ReplyTo) != "" {
		form.Set("reply_to_message_id", msg.ReplyTo)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
		strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := a.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var body struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		return fmt.Errorf("telegram 响应解析失败: %w", err)
	}
	if !body.OK {
		return fmt.Errorf("telegram sendMessage 失败（chat=%s；检查 bot 是否在群里/对话中）", msg.ChatID)
	}
	return nil
}

// Close 实现 Adapter（幂等）。
func (a *telegramAdapter) Close() error {
	a.closeOnce.Do(func() { close(a.done) })
	return nil
}
