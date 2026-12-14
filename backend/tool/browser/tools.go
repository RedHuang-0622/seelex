package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 工具名稳定契约（与 backend/limit/policy 路由组表一一对应）。
const (
	ToolOpen     = "browser_open"
	ToolTabs     = "browser_tabs"
	ToolSnapshot = "browser_snapshot"
	ToolReadPage = "browser_read_page"
	ToolNavigate = "browser_navigate"
	ToolClick    = "browser_click"
	ToolType     = "browser_type"
	ToolPress    = "browser_press"
	ToolScroll   = "browser_scroll"
	ToolWait     = "browser_wait"
	ToolHandoff  = "browser_handoff"
)

// AllToolNames 返回 browser_use 工具族的全部工具名清单。
func AllToolNames() []string {
	return []string{
		ToolOpen, ToolTabs, ToolSnapshot, ToolReadPage,
		ToolNavigate, ToolClick, ToolType, ToolPress,
		ToolScroll, ToolWait, ToolHandoff,
	}
}

// Deps 注入 browser 工具族所需的宿主端口。
type Deps struct {
	Manager     *Manager
	SessionID   string
	IsEnabled   func() bool
	Register    func(name, description string, schema map[string]any, handler func(context.Context, string) (string, error))
	StoreMedia  func(data []byte, mimeType string) (string, error)
	AttachImage func(sessionID, mediaID string)
}

// Tools 承载 11 个 browser_* 工具并协调投影、截图入队与门控。
type Tools struct {
	deps Deps
}

// NewTools 创建 browser 工具族集合。
func NewTools(deps Deps) *Tools {
	return &Tools{deps: deps}
}

// Register 向运行时注册全部 11 个 browser_* 工具。
func (t *Tools) Register() {
	if t == nil || t.deps.Register == nil {
		return
	}
	for _, spec := range toolSpecs(t) {
		t.deps.Register(spec.name, spec.description, spec.schema, spec.handler)
	}
}

func (t *Tools) ensureReady() error {
	if t.deps.IsEnabled != nil && !t.deps.IsEnabled() {
		return errors.New("browser_use 工具族已关闭，请在设置中启用后重试")
	}
	if t.deps.Manager == nil {
		return errors.New("browser: 浏览器管理器未初始化")
	}
	return nil
}

func (t *Tools) sessionID() string {
	if strings.TrimSpace(t.deps.SessionID) != "" {
		return t.deps.SessionID
	}
	return "default"
}

func (t *Tools) captureFrame(ctx context.Context, tab *TabState) (string, []byte) {
	cdp := t.deps.Manager.Client()
	if cdp == nil || tab == nil {
		return "", nil
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := cdp.Call(ctx, tab.SessionID, "Page.captureScreenshot", map[string]any{
		"format":  "jpeg",
		"quality": 70,
	}, &res); err != nil || res.Data == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return "", nil
	}
	return "data:image/jpeg;base64," + res.Data, raw
}

func (t *Tools) refreshMeta(ctx context.Context, tab *TabState) {
	cdp := t.deps.Manager.Client()
	if cdp == nil || tab == nil {
		return
	}
	var out struct {
		Result struct {
			Value struct {
				URL   string `json:"url"`
				Title string `json:"title"`
			} `json:"value"`
		} `json:"result"`
	}
	if err := cdp.Call(ctx, tab.SessionID, "Runtime.evaluate", map[string]any{
		"expression":    `({url: location.href, title: document.title})`,
		"returnByValue": true,
	}, &out); err == nil {
		tab.SetMeta(out.Result.Value.URL, out.Result.Value.Title)
	}
}

func (t *Tools) emitState(ctx context.Context, tab *TabState, state dto.BrowserAgentState, label string, cursor dto.BrowserCursor, withFrame bool, handoff *dto.BrowserHandoffPrompt) {
	if t.deps.Manager == nil || tab == nil {
		return
	}
	if cursor.ViewportW == 0 {
		cursor.ViewportW = defaultViewportW
	}
	if cursor.ViewportH == 0 {
		cursor.ViewportH = defaultViewportH
	}
	var dataURL string
	if withFrame {
		dataURL, _ = t.captureFrame(ctx, tab)
	}
	u, ti := tab.Meta()
	t.deps.Manager.Projection().Emit(dto.BrowserProjectionFrame{
		SessionID:    t.sessionID(),
		TabID:        tab.TabID,
		URL:          u,
		Title:        ti,
		State:        state,
		ActionLabel:  label,
		Cursor:       cursor,
		FrameDataURL: dataURL,
		Handoff:      handoff,
	})
}

func (t *Tools) handleOpen(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		URL   string `json:"url"`
		TabID string `json:"tab_id"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)

	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID())
	if err != nil {
		return "", err
	}
	if u := strings.TrimSpace(args.URL); u != "" {
		t.emitState(ctx, tab, dto.BrowserNavigating, "正在打开 "+u, dto.BrowserCursor{}, false, nil)
		if err := t.deps.Manager.Client().Call(ctx, tab.SessionID, "Page.navigate", map[string]any{"url": u}, nil); err != nil {
			return "", err
		}
		time.Sleep(400 * time.Millisecond)
	}
	t.refreshMeta(ctx, tab)
	t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{}, true, nil)
	return mustJSON(map[string]any{"tab_id": tab.TabID, "url": tab.URL, "title": tab.Title}), nil
}

func (t *Tools) handleTabs(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		Action string `json:"action"`
		TabID  string `json:"tab_id"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", err
	}
	switch strings.ToLower(strings.TrimSpace(args.Action)) {
	case "", "list":
		return mustJSON(map[string]any{"tabs": t.deps.Manager.ListTabs()}), nil
	case "switch":
		tab, err := t.deps.Manager.SwitchTab(ctx, args.TabID)
		if err != nil {
			return "", err
		}
		t.refreshMeta(ctx, tab)
		t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{}, true, nil)
		return mustJSON(map[string]any{"tab_id": tab.TabID, "url": tab.URL, "title": tab.Title}), nil
	case "close":
		if err := t.deps.Manager.CloseTab(ctx, args.TabID); err != nil {
			return "", err
		}
		return mustJSON(map[string]any{"closed": args.TabID}), nil
	default:
		return "", fmt.Errorf("browser_tabs: 不支持的 action %q", args.Action)
	}
}

func (t *Tools) handleNavigate(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		URL   string `json:"url"`
		TabID string `json:"tab_id"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || strings.TrimSpace(args.URL) == "" {
		return "", errors.New("browser_navigate: 缺少 url")
	}
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID())
	if err != nil {
		return "", err
	}
	t.emitState(ctx, tab, dto.BrowserNavigating, "导航到 "+args.URL, dto.BrowserCursor{}, false, nil)
	if err := t.deps.Manager.Client().Call(ctx, tab.SessionID, "Page.navigate", map[string]any{"url": args.URL}, nil); err != nil {
		return "", err
	}
	time.Sleep(500 * time.Millisecond)
	t.refreshMeta(ctx, tab)
	t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{}, true, nil)
	return mustJSON(map[string]any{"tab_id": tab.TabID, "url": tab.URL, "title": tab.Title}), nil
}

func (t *Tools) handleSnapshot(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		TabID           string `json:"tab_id"`
		WithScreenshot  bool   `json:"with_screenshot"`
		InteractiveOnly bool   `json:"interactive_only"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)

	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID())
	if err != nil {
		return "", err
	}
	t.emitState(ctx, tab, dto.BrowserReading, "正在读取页面结构", dto.BrowserCursor{}, false, nil)
	t.refreshMeta(ctx, tab)

	var axOut struct {
		Nodes []struct {
			NodeID       string                 `json:"nodeId"`
			BackendDOMID int64                  `json:"backendDOMNodeId"`
			Ignored      bool                   `json:"ignored"`
			Role         struct{ Value string } `json:"role"`
			Name         struct{ Value string } `json:"name"`
		} `json:"nodes"`
	}
	if err := t.deps.Manager.Client().Call(ctx, tab.SessionID, "Accessibility.getFullAXTree", nil, &axOut); err != nil {
		return "", err
	}

	refs := make(map[string]NodeAnchor)
	items := make([]map[string]any, 0, 64)
	idx := 0
	for _, n := range axOut.Nodes {
		if n.Ignored || n.BackendDOMID == 0 {
			continue
		}
		role := strings.TrimSpace(n.Role.Value)
		name := strings.TrimSpace(n.Name.Value)
		if args.InteractiveOnly && !isInteractiveRole(role) {
			continue
		}
		if role == "" && name == "" {
			continue
		}
		idx++
		ref := fmt.Sprintf("e%d", idx)
		refs[ref] = NodeAnchor{Ref: ref, BackendNodeID: n.BackendDOMID, Role: role, Name: name}
		items = append(items, map[string]any{"ref": ref, "role": role, "name": name})
		if idx >= 150 {
			break
		}
	}
	tab.ReplaceRefs(refs)

	var mediaID string
	if args.WithScreenshot {
		if _, raw := t.captureFrame(ctx, tab); len(raw) > 0 && t.deps.StoreMedia != nil {
			if id, err := t.deps.StoreMedia(raw, "image/jpeg"); err == nil {
				mediaID = id
				if t.deps.AttachImage != nil {
					t.deps.AttachImage(t.sessionID(), id)
				}
			}
		}
	}
	t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{}, true, nil)

	out := map[string]any{
		"tab_id":   tab.TabID,
		"url":      tab.URL,
		"title":    tab.Title,
		"elements": items,
	}
	if mediaID != "" {
		out["media_id"] = mediaID
	}
	return mustJSON(out), nil
}

func (t *Tools) handleReadPage(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		TabID    string `json:"tab_id"`
		MaxChars int    `json:"max_chars"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)
	if args.MaxChars <= 0 {
		args.MaxChars = 8000
	}
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID())
	if err != nil {
		return "", err
	}
	t.emitState(ctx, tab, dto.BrowserReading, "提取页面正文", dto.BrowserCursor{}, false, nil)
	var evalOut struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := t.deps.Manager.Client().Call(ctx, tab.SessionID, "Runtime.evaluate", map[string]any{
		"expression":    `document.body ? document.body.innerText : ""`,
		"returnByValue": true,
	}, &evalOut); err != nil {
		return "", err
	}
	text := evalOut.Result.Value
	if len(text) > args.MaxChars {
		text = text[:args.MaxChars] + "\n...[truncated]"
	}
	t.refreshMeta(ctx, tab)
	t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{}, true, nil)
	return mustJSON(map[string]any{"url": tab.URL, "title": tab.Title, "content": text}), nil
}

func (t *Tools) resolvePoint(ctx context.Context, tab *TabState, ref string, x, y float64) (float64, float64, error) {
	if ref == "" {
		return x, y, nil
	}
	anchor, ok := tab.GetRef(ref)
	if !ok {
		return 0, 0, fmt.Errorf("browser: 未找到元素引用 %q，请先调用 browser_snapshot", ref)
	}
	var boxOut struct {
		Model struct {
			Content []float64 `json:"content"`
		} `json:"model"`
	}
	if err := t.deps.Manager.Client().Call(ctx, tab.SessionID, "DOM.getBoxModel", map[string]any{
		"backendNodeId": anchor.BackendNodeID,
	}, &boxOut); err != nil {
		return 0, 0, err
	}
	c := boxOut.Model.Content
	if len(c) < 6 {
		return 0, 0, fmt.Errorf("browser: 元素 %q 当前不可见或无几何盒模型", ref)
	}
	cx := (c[0] + c[4]) / 2
	cy := (c[1] + c[5]) / 2
	return cx, cy, nil
}

func (t *Tools) handleClick(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		TabID  string  `json:"tab_id"`
		Ref    string  `json:"ref"`
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		Button string  `json:"button"`
		Double bool    `json:"double"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", err
	}
	if args.Button == "" {
		args.Button = "left"
	}
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID())
	if err != nil {
		return "", err
	}
	cx, cy, err := t.resolvePoint(ctx, tab, args.Ref, args.X, args.Y)
	if err != nil {
		return "", err
	}
	cursor := dto.BrowserCursor{X: cx, Y: cy, ViewportW: defaultViewportW, ViewportH: defaultViewportH, Visible: true, ClickPulse: true}
	t.emitState(ctx, tab, dto.BrowserClicking, "点击目标", cursor, false, nil)

	cdp := t.deps.Manager.Client()
	clickCount := 1
	if args.Double {
		clickCount = 2
	}
	_ = cdp.Call(ctx, tab.SessionID, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": cx, "y": cy}, nil)
	_ = cdp.Call(ctx, tab.SessionID, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": cx, "y": cy, "button": args.Button, "clickCount": clickCount}, nil)
	_ = cdp.Call(ctx, tab.SessionID, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": cx, "y": cy, "button": args.Button, "clickCount": clickCount}, nil)

	time.Sleep(250 * time.Millisecond)
	t.refreshMeta(ctx, tab)
	t.emitState(ctx, tab, dto.BrowserIdle, "", dto.BrowserCursor{X: cx, Y: cy, Visible: true}, true, nil)
	return mustJSON(map[string]any{"clicked": map[string]any{"x": cx, "y": cy, "ref": args.Ref}, "url": tab.URL}), nil
}

func (t *Tools) handleType(ctx context.Context, rawArgs string) (string, error) {
	if err := t.ensureReady(); err != nil {
		return "", err
	}
	var args struct {
		TabID  string `json:"tab_id"`
		Ref    string `json:"ref"`
		Text   string `json:"text"`
		Clear  bool   `json:"clear"`
		Submit bool   `json:"submit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", err
	}
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID())
	if err != nil {
		return "", err
	}
	var cursor dto.BrowserCursor
	if args.Ref != "" {
		cx, cy, err := t.resolvePoint(ctx, tab, args.Ref, 0, 0)
		if err != nil {
			return "", err
		}
		cursor = dto.BrowserCursor{X: cx, Y: cy, Visible: true}
		_ = t.deps.Manager.Client().Call(ctx, tab.SessionID, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": cx, "y": cy, "button": "left", "clickCount": 1}, nil)
		_ = t.deps.Manager.Client().Call(ctx, tab.SessionID, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": cx, "y": cy, "button": "left", "clickCount": 1}, nil)
	}
	t.emitState(ctx, tab, dto.BrowserTyping, "正在输入文本", cursor, false, nil)
	if args.Clear {
		_ = t.deps.Manager.Client().Call(ctx, tab.SessionID, "Runtime.evaluate", map[string]any{
			"expression": `if (document.activeElement && "value" in document.activeElement) { document.activeElement.value = ""; }`,
		}, nil)
	}
	if err := t.deps.Manager.Client().Call(ctx, tab.SessionID, "Input.insertText", map[string]any{"text": args.Text}, nil); err != nil {
		return "", err
	}
	if args.Submit {
		_ = t.deps.Manager.Client().Call(ctx, tab.SessionID, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": "Enter", "code": "Enter"}, nil)
		_ = t.deps.Manager.Client().Call(ctx, tab.SessionID, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": "Enter", "code": "Enter"}, nil)
	}
	t.emitState(ctx, tab, dto.BrowserIdle, "", cursor, true, nil)
	return mustJSON(map[string]any{"typed": len(args.Text), "submitted": args.Submit}), nil
}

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
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID())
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
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID())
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
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID())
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
	tab, err := t.deps.Manager.EnsureTab(ctx, args.TabID, t.sessionID())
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
