package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/gorilla/websocket"
)

func startFakeCDPServer(t *testing.T) string {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var req cdpRequest
			if err := json.Unmarshal(data, &req); err != nil {
				continue
			}
			var result any = map[string]any{}
			switch req.Method {
			case "Target.createTarget":
				result = map[string]any{"targetId": "tab-1"}
			case "Target.attachToTarget":
				result = map[string]any{"sessionId": "cdp-sess-1"}
			case "Runtime.evaluate":
				result = map[string]any{"result": map[string]any{"value": map[string]any{"url": "https://example.com", "title": "Example"}}}
			case "Accessibility.getFullAXTree":
				result = map[string]any{"nodes": []map[string]any{
					{"nodeId": "1", "backendDOMNodeId": 42, "role": map[string]any{"value": "button"}, "name": map[string]any{"value": "Sign In"}},
				}}
			case "DOM.getBoxModel":
				result = map[string]any{"model": map[string]any{"content": []float64{100, 200, 140, 200, 140, 240, 100, 240}}}
			case "Page.captureScreenshot":
				result = map[string]any{"data": "AQID"}
			}
			raw, _ := json.Marshal(result)
			_ = conn.WriteJSON(cdpResponse{ID: req.ID, Result: raw})
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func TestBrowserToolsSnapshotClickAndProjectionSeq(t *testing.T) {
	wsURL := startFakeCDPServer(t)
	cdp, err := DialCDP(context.Background(), wsURL)
	if err != nil {
		t.Fatalf("DialCDP: %v", err)
	}
	t.Cleanup(func() { _ = cdp.Close() })

	var mu sync.Mutex
	var frames []dto.BrowserProjectionFrame
	mgr := NewManager(t.TempDir(), func(f dto.BrowserProjectionFrame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
	})
	mgr.cdp = cdp

	enabled := true
	var registered []string
	tools := NewTools(Deps{
		Manager:   mgr,
		SessionID: "sess-1",
		IsEnabled: func() bool { return enabled },
		Register: func(name, _ string, _ map[string]any, _ func(context.Context, string) (string, error)) {
			registered = append(registered, name)
		},
	})
	tools.Register()
	if len(registered) != 11 {
		t.Fatalf("expected 11 browser tools, got %d: %v", len(registered), registered)
	}

	snapOut, err := tools.handleSnapshot(context.Background(), `{"interactive_only":true}`)
	if err != nil {
		t.Fatalf("handleSnapshot: %v", err)
	}
	if !strings.Contains(snapOut, `"e1"`) || !strings.Contains(snapOut, `"Sign In"`) {
		t.Fatalf("unexpected snapshot output: %s", snapOut)
	}

	clickOut, err := tools.handleClick(context.Background(), `{"ref":"e1"}`)
	if err != nil {
		t.Fatalf("handleClick: %v", err)
	}
	if !strings.Contains(clickOut, `"x":120`) || !strings.Contains(clickOut, `"y":220`) {
		t.Fatalf("unexpected click output: %s", clickOut)
	}

	mu.Lock()
	if len(frames) < 2 {
		mu.Unlock()
		t.Fatalf("expected projection frames emitted, got %d", len(frames))
	}
	for i := 1; i < len(frames); i++ {
		if frames[i].Seq <= frames[i-1].Seq {
			mu.Unlock()
			t.Fatalf("projection seq must be strictly increasing: %d <= %d", frames[i].Seq, frames[i-1].Seq)
		}
	}
	mu.Unlock()

	// 关闭工具族开关后立即拒绝调用
	enabled = false
	if _, err := tools.handleClick(context.Background(), `{"ref":"e1"}`); err == nil {
		t.Fatalf("expected error when browser_use capability disabled")
	}
}

func TestBrowserHandoffBlocksAndResumes(t *testing.T) {
	wsURL := startFakeCDPServer(t)
	cdp, err := DialCDP(context.Background(), wsURL)
	if err != nil {
		t.Fatalf("DialCDP: %v", err)
	}
	t.Cleanup(func() { _ = cdp.Close() })

	reqCh := make(chan string, 1)
	mgr := NewManager(t.TempDir(), func(f dto.BrowserProjectionFrame) {
		if f.State == dto.BrowserWaitingHuman && f.Handoff != nil {
			select {
			case reqCh <- f.Handoff.RequestID:
			default:
			}
		}
	})
	mgr.cdp = cdp

	tools := NewTools(Deps{Manager: mgr, SessionID: "sess-h"})
	done := make(chan error, 1)
	go func() {
		_, err := tools.handleHandoff(context.Background(), `{"reason":"扫码登录"}`)
		done <- err
	}()

	var reqID string
	select {
	case reqID = <-reqCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for waiting_human projection")
	}

	if err := mgr.Handoff().Resolve(reqID, HandoffResume); err != nil {
		t.Fatalf("Resolve handoff: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("handleHandoff returned error: %v", err)
	}
}
