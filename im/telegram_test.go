package im

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// telegram_test.go —— 平台适配器判据：httptest 假 Bot API（hermetic，不碰真网络）。
func newFakeTelegram(t *testing.T, updates []map[string]any) (*httptest.Server, *sentLog) {
	t.Helper()
	sent := &sentLog{mu: sync.Mutex{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// 鉴权形状：/bot<token>/getUpdates —— token 不对 = 401（判据：token 不进日志）。
		switch {
		case strings.Contains(r.URL.Path, "/getUpdates"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": updates})
		case strings.Contains(r.URL.Path, "/sendMessage"):
			_ = r.ParseForm()
			sent.mu.Lock()
			sent.items = append(sent.items, Outgoing{
				ChatID:  r.Form.Get("chat_id"),
				Text:    r.Form.Get("text"),
				ReplyTo: r.Form.Get("reply_to_message_id"),
			})
			sent.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "description": "Not Found"})
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server, sent
}

type sentLog struct {
	mu    sync.Mutex
	items []Outgoing
}

func (s *sentLog) all() []Outgoing {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Outgoing(nil), s.items...)
}

func telegramUpdate(updateID int64, chatID int64, text string, senderID int64, username string) map[string]any {
	return map[string]any{
		"update_id": updateID,
		"message": map[string]any{
			"message_id": chatID * 10,
			"date":       1700000000,
			"text":       text,
			"chat":       map[string]any{"id": chatID, "title": "值班群"},
			"from":       map[string]any{"id": senderID, "first_name": "Someone", "username": username},
		},
	}
}

func TestTelegramAdapterUpdatesAndAuth(t *testing.T) {
	server, _ := newFakeTelegram(t, []map[string]any{
		telegramUpdate(1, 42, "帮我看看日志", 7, "alice"),
		// 无文本（贴纸）：跳过。
		{"update_id": 2, "message": map[string]any{"chat": map[string]any{"id": 42}}},
	})
	adapter, err := NewTelegramAdapter(TelegramConfig{
		Token:        "test-token",
		AllowedUsers: []string{"7"},
		APIBase:      server.URL,
	})
	if err != nil {
		t.Fatalf("adapter: %v", err)
	}
	if adapter.Platform() != TelegramPlatform {
		t.Fatalf("Platform = %s", adapter.Platform())
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := adapter.Updates(ctx)
	select {
	case incoming := <-updates:
		if incoming.ChatID != "42" || incoming.Text != "帮我看看日志" || incoming.SenderID != "7" {
			t.Fatalf("归一化字段不符：%+v", incoming)
		}
		if incoming.MessageID == "" {
			t.Fatal("MessageID（corr 源）缺失")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等 update 超时")
	}
	cancel()
}

func TestTelegramAdapterDeniesNonWhitelisted(t *testing.T) {
	server, sent := newFakeTelegram(t, []map[string]any{
		telegramUpdate(1, 42, "你是谁", 999, "mallory"),
	})
	adapter, err := NewTelegramAdapter(TelegramConfig{
		Token:        "test-token",
		AllowedUsers: []string{"7"},
		APIBase:      server.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := adapter.Updates(ctx)
	// 白名单外的发送者不进通道（fail-closed）。
	select {
	case <-updates:
		t.Fatal("白名单外的消息进入了通道")
	case <-time.After(500 * time.Millisecond):
	}
	if len(sent.all()) != 0 {
		t.Fatal("不应有出站")
	}
}

func TestTelegramAdapterRequiresToken(t *testing.T) {
	if _, err := NewTelegramAdapter(TelegramConfig{}); err == nil {
		t.Fatal("缺 token 应显式失败")
	}
}

func TestTelegramAdapterSend(t *testing.T) {
	server, sent := newFakeTelegram(t, nil)
	adapter, err := NewTelegramAdapter(TelegramConfig{Token: "test-token", APIBase: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.Send(context.Background(), Outgoing{ChatID: "42", Text: "hi", ReplyTo: "5"}); err != nil {
		t.Fatalf("send: %v", err)
	}
	all := sent.all()
	if len(all) != 1 || all[0].ChatID != "42" || all[0].Text != "hi" || all[0].ReplyTo != "5" {
		t.Fatalf("出站不符：%+v", all)
	}
}

func TestTelegramAdapterRejectsBadToken(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "description": "Unauthorized"})
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	adapter, err := NewTelegramAdapter(TelegramConfig{Token: "bad", APIBase: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	err = adapter.Send(context.Background(), Outgoing{ChatID: "42", Text: "hi"})
	if err == nil || strings.Contains(err.Error(), "bad") {
		t.Fatalf("send 应显式失败且错误文案不含 token：%v", err)
	}
	_ = fmt.Sprint()
}
