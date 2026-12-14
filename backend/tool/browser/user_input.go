package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// userCDPPool 复用用户交互通道的 CDP WebSocket 连接与已附着的 Target sessionID，
// 避免每次滚轮/点击/敲键都重复做 HTTP /json/list + WebSocket 握手 + Target.attachToTarget。
type userCDPPool struct {
	mu       sync.Mutex
	wsURL    string
	client   *CDPClient
	sessions map[string]string // targetID -> cdpSessionID
}

var globalUserCDP userCDPPool

func (p *userCDPPool) acquireSession(ctx context.Context, wsURL, tabID string) (*CDPClient, string, string, error) {
	p.mu.Lock()
	if p.wsURL != wsURL || p.client == nil || p.isClosedLocked() {
		if p.client != nil {
			_ = p.client.Close()
		}
		p.wsURL = wsURL
		p.client = nil
		p.sessions = make(map[string]string)
	}
	client := p.client
	cachedSID := ""
	if tabID != "" {
		cachedSID = p.sessions[tabID]
	}
	p.mu.Unlock()

	if client == nil {
		dialed, err := DialCDP(ctx, wsURL)
		if err != nil {
			return nil, "", "", err
		}
		p.mu.Lock()
		if p.client == nil && p.wsURL == wsURL {
			p.client = dialed
			client = dialed
		} else {
			client = p.client
			_ = dialed.Close()
		}
		p.mu.Unlock()
	}

	targetID := strings.TrimSpace(tabID)
	if targetID == "" {
		var err error
		targetID, err = ResolveTargetID(ctx, wsURL, "")
		if err != nil {
			return nil, "", "", err
		}
	}

	p.mu.Lock()
	cachedSID = p.sessions[targetID]
	p.mu.Unlock()
	if cachedSID != "" {
		return client, targetID, cachedSID, nil
	}

	var attachOut struct {
		SessionID string `json:"sessionId"`
	}
	if err := client.Call(ctx, "", "Target.attachToTarget", map[string]any{
		"targetId": targetID,
		"flatten":  true,
	}, &attachOut); err != nil {
		p.invalidate(wsURL, targetID)
		return nil, "", "", fmt.Errorf("browser attach: %w", err)
	}
	_ = client.Call(ctx, attachOut.SessionID, "Page.enable", nil, nil)

	p.mu.Lock()
	if p.wsURL == wsURL && p.sessions != nil {
		p.sessions[targetID] = attachOut.SessionID
	}
	p.mu.Unlock()
	return client, targetID, attachOut.SessionID, nil
}

func (p *userCDPPool) isClosedLocked() bool {
	if p.client == nil {
		return true
	}
	select {
	case <-p.client.closed:
		return true
	default:
		return false
	}
}

func (p *userCDPPool) invalidate(wsURL, targetID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wsURL != wsURL {
		return
	}
	if targetID != "" && p.sessions != nil {
		delete(p.sessions, targetID)
	}
	if p.isClosedLocked() {
		p.client = nil
		p.sessions = nil
	}
}

// ResolveDevToolsWSURL 在候选数据根中查找受控 Chrome 的 DevTools WebSocket 端点。
func ResolveDevToolsWSURL(candidateDataRoots ...string) (string, error) {
	for _, root := range candidateDataRoots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		portFile := filepath.Join(root, "browser-profile", "default", "DevToolsActivePort")
		raw, err := os.ReadFile(portFile)
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) >= 2 {
			port := strings.TrimSpace(lines[0])
			wsPath := strings.TrimSpace(lines[1])
			if port != "" && wsPath != "" {
				return fmt.Sprintf("ws://127.0.0.1:%s%s", port, wsPath), nil
			}
		}
	}
	return "", errors.New("browser: 尚未启动受控浏览器实例")
}

// ResolveTargetID 通过 /json/list 确认有效 TargetID（若入参为空则取首个 page Target）。
func ResolveTargetID(ctx context.Context, wsURL, tabID string) (string, error) {
	if tabID != "" {
		return tabID, nil
	}
	trimmed := strings.TrimPrefix(wsURL, "ws://")
	hostPort, _, _ := strings.Cut(trimmed, "/")
	if hostPort == "" {
		return "", errors.New("browser: 无效的 DevTools 地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+hostPort+"/json/list", nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var targets []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		URL  string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return "", err
	}
	for _, t := range targets {
		if t.Type == "page" && t.URL != "about:blank" {
			return t.ID, nil
		}
	}
	for _, t := range targets {
		if t.Type == "page" {
			return t.ID, nil
		}
	}
	return "", errors.New("browser: 当前没有可用的网页标签页")
}

// DispatchUserInput 将用户在 GUI 投影画布上的点击、滚轮、键盘或跳转操作直接派发给受控 Chrome，
// 复用长连接并采用轻量截图（quality=50）以降低延迟与内存拷贝。
func DispatchUserInput(ctx context.Context, wsURL string, input dto.BrowserUserInput) (dto.BrowserProjectionFrame, error) {
	cdp, targetID, sid, err := globalUserCDP.acquireSession(ctx, wsURL, strings.TrimSpace(input.TabID))
	if err != nil {
		return dto.BrowserProjectionFrame{}, err
	}

	px := input.X
	py := input.Y
	if px >= 0 && px <= 1 {
		px = px * defaultViewportW
	}
	if py >= 0 && py <= 1 {
		py = py * defaultViewportH
	}

	var actionErr error
	switch strings.ToLower(strings.TrimSpace(input.Kind)) {
	case "click":
		actionErr = cdp.Call(ctx, sid, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": px, "y": py}, nil)
		if actionErr == nil {
			_ = cdp.Call(ctx, sid, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": px, "y": py, "button": "left", "clickCount": 1}, nil)
			_ = cdp.Call(ctx, sid, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": px, "y": py, "button": "left", "clickCount": 1}, nil)
			time.Sleep(60 * time.Millisecond)
		}
	case "wheel":
		actionErr = cdp.Call(ctx, sid, "Input.dispatchMouseEvent", map[string]any{
			"type": "mouseWheel", "x": px, "y": py, "deltaX": input.DeltaX, "deltaY": input.DeltaY,
		}, nil)
	case "type":
		if input.Text != "" {
			actionErr = cdp.Call(ctx, sid, "Input.insertText", map[string]any{"text": input.Text}, nil)
		}
	case "key":
		if input.Key != "" {
			actionErr = cdp.Call(ctx, sid, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": input.Key}, nil)
			if actionErr == nil {
				_ = cdp.Call(ctx, sid, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": input.Key}, nil)
			}
		}
	case "navigate":
		u := strings.TrimSpace(input.URL)
		if u != "" {
			actionErr = cdp.Call(ctx, sid, "Page.navigate", map[string]any{"url": u}, nil)
			if actionErr == nil {
				time.Sleep(250 * time.Millisecond)
			}
		}
	default:
		return dto.BrowserProjectionFrame{}, fmt.Errorf("browser: 不支持的用户输入类型 %q", input.Kind)
	}

	if actionErr != nil {
		globalUserCDP.invalidate(wsURL, targetID)
		return dto.BrowserProjectionFrame{}, actionErr
	}

	var metaOut struct {
		Result struct {
			Value struct {
				URL   string `json:"url"`
				Title string `json:"title"`
			} `json:"value"`
		} `json:"result"`
	}
	_ = cdp.Call(ctx, sid, "Runtime.evaluate", map[string]any{
		"expression":    `({url: location.href, title: document.title})`,
		"returnByValue": true,
	}, &metaOut)

	var shot struct {
		Data string `json:"data"`
	}
	_ = cdp.Call(ctx, sid, "Page.captureScreenshot", map[string]any{
		"format":  "jpeg",
		"quality": 50,
	}, &shot)

	frameDataURL := ""
	if shot.Data != "" {
		frameDataURL = "data:image/jpeg;base64," + shot.Data
	}
	return dto.BrowserProjectionFrame{
		SessionID:    input.SessionID,
		TabID:        targetID,
		URL:          metaOut.Result.Value.URL,
		Title:        metaOut.Result.Value.Title,
		State:        dto.BrowserIdle,
		ActionLabel:  "手动交互",
		Cursor:       dto.BrowserCursor{ViewportW: defaultViewportW, ViewportH: defaultViewportH, Visible: false},
		FrameDataURL: frameDataURL,
		UpdatedAt:    time.Now().UnixMilli(),
	}, nil
}
