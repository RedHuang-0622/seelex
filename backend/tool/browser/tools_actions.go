package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func (t *Tools) handlePress(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		TabID string `json:"tab_id"`
		Key   string `json:"key"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || strings.TrimSpace(args.Key) == "" {
		return "", errors.New("browser_press: 缺少 key")
	}
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID(ctx))
	if err != nil {
		return "", err
	}
	t.emitState(ctx, tab, dto.BrowserTyping, "按键 "+args.Key, dto.BrowserCursor{}, false, nil)
	_ = t.deps.Manager.Client().Call(ctx, tab.SessionID, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": args.Key}, nil)
	_ = t.deps.Manager.Client().Call(ctx, tab.SessionID, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": args.Key}, nil)
	t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{}, true, nil)
	return mustJSON(map[string]any{"pressed": args.Key}), nil
}

func (t *Tools) handleScroll(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		TabID     string  `json:"tab_id"`
		Direction string  `json:"direction"`
		Amount    float64 `json:"amount"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)
	if args.Amount == 0 {
		args.Amount = 480
	}
	dx, dy := 0.0, 0.0
	switch strings.ToLower(args.Direction) {
	case "up":
		dy = -args.Amount
	case "left":
		dx = -args.Amount
	case "right":
		dx = args.Amount
	default:
		dy = args.Amount
	}
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID(ctx))
	if err != nil {
		return "", err
	}
	t.emitState(ctx, tab, dto.BrowserScrolling, "滚动页面", dto.BrowserCursor{X: defaultViewportW / 2, Y: defaultViewportH / 2, Visible: true}, false, nil)
	_ = t.deps.Manager.Client().Call(ctx, tab.SessionID, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseWheel", "x": defaultViewportW / 2, "y": defaultViewportH / 2, "deltaX": dx, "deltaY": dy,
	}, nil)
	time.Sleep(200 * time.Millisecond)
	t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{}, true, nil)
	return mustJSON(map[string]any{"scrolled": map[string]any{"dx": dx, "dy": dy}}), nil
}

func (t *Tools) handleWait(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		TabID string `json:"tab_id"`
		MS    int    `json:"ms"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)
	if args.MS <= 0 {
		args.MS = 1000
	}
	if args.MS > 15000 {
		args.MS = 15000
	}
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID(ctx))
	if err != nil {
		return "", err
	}
	t.emitState(ctx, tab, dto.BrowserWaiting, "等待页面就绪", dto.BrowserCursor{}, false, nil)
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(time.Duration(args.MS) * time.Millisecond):
	}
	t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{}, true, nil)
	return mustJSON(map[string]any{"waited_ms": args.MS}), nil
}

func (t *Tools) handleHandoff(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		TabID  string `json:"tab_id"`
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)
	if strings.TrimSpace(args.Reason) == "" {
		args.Reason = "需要人工接管完成登录或安全验证"
	}
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID(ctx))
	if err != nil {
		return "", err
	}
	reqID := t.deps.Manager.Handoff().CreatePending()
	t.emitState(ctx, tab, dto.BrowserWaitingHuman, args.Reason, dto.BrowserCursor{}, true, &dto.BrowserHandoffPrompt{
		RequestID: reqID,
		Reason:    args.Reason,
		URL:       tab.URL,
	})
	dec, err := t.deps.Manager.Handoff().Wait(ctx, reqID)
	if err != nil || dec == HandoffAbort {
		t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{}, true, nil)
		if err != nil {
			return "", err
		}
		return "", errors.New("browser_handoff: 用户取消了人工接管")
	}
	t.refreshMeta(ctx, tab)
	t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{}, true, nil)
	return mustJSON(map[string]any{"status": "resumed", "url": tab.URL, "title": tab.Title}), nil
}

func isInteractiveRole(role string) bool {
	switch strings.ToLower(role) {
	case "button", "link", "textbox", "searchbox", "combobox", "checkbox", "radio", "menuitem", "tab", "switch":
		return true
	default:
		return false
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
