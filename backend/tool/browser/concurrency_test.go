package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/gorilla/websocket"
)

// startMultiTabFakeCDPServer 为每个 Target.createTarget 分配独立 tabID/sessionID，
// 模拟多个子代理并发打开并操作各自网页。
func startMultiTabFakeCDPServer(t *testing.T) string {
	t.Helper()
	var tabSeq atomic.Int64
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var writeMu sync.Mutex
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
				n := tabSeq.Add(1)
				result = map[string]any{"targetId": fmt.Sprintf("tab-%d", n)}
			case "Target.attachToTarget":
				var p struct {
					TargetID string `json:"targetId"`
				}
				_ = json.Unmarshal(req.Params, &p)
				result = map[string]any{"sessionId": "cdp-" + p.TargetID}
			case "Runtime.evaluate":
				result = map[string]any{"result": map[string]any{"value": map[string]any{"url": "https://example.org/" + req.SessionID, "title": "Page " + req.SessionID}}}
			case "Accessibility.getFullAXTree":
				result = map[string]any{"nodes": []map[string]any{
					{"nodeId": "1", "backendDOMNodeId": 11, "role": map[string]any{"value": "button"}, "name": map[string]any{"value": "Btn-" + req.SessionID}},
				}}
			case "DOM.getBoxModel":
				result = map[string]any{"model": map[string]any{"content": []float64{10, 20, 30, 20, 30, 40, 10, 40}}}
			case "Page.captureScreenshot":
				result = map[string]any{"data": "AQID"}
			}
			raw, _ := json.Marshal(result)
			writeMu.Lock()
			_ = conn.WriteJSON(cdpResponse{ID: req.ID, Result: raw})
			writeMu.Unlock()
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func TestParallelSubagentsIsolateTabsAndProjections(t *testing.T) {
	wsURL := startMultiTabFakeCDPServer(t)
	cdp, err := DialCDP(context.Background(), wsURL)
	if err != nil {
		t.Fatalf("DialCDP: %v", err)
	}
	t.Cleanup(func() { _ = cdp.Close() })

	var mu sync.Mutex
	framesBySession := map[string][]dto.BrowserProjectionFrame{}
	mgr := NewManager(t.TempDir(), func(f dto.BrowserProjectionFrame) {
		mu.Lock()
		framesBySession[f.SessionID] = append(framesBySession[f.SessionID], f)
		mu.Unlock()
	})
	mgr.cdp = cdp

	const workers = 4
	var wg sync.WaitGroup
	tabIDs := make([]string, workers)
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sid := fmt.Sprintf("subagent-%d", idx)
			tools := NewTools(Deps{Manager: mgr, SessionID: sid})

			openOut, err := tools.handleOpen(context.Background(), fmt.Sprintf(`{"url":"https://site-%d.example"}`, idx))
			if err != nil {
				errs[idx] = err
				return
			}
			var parsed struct {
				TabID string `json:"tab_id"`
			}
			if err := json.Unmarshal([]byte(openOut), &parsed); err != nil {
				errs[idx] = err
				return
			}
			tabIDs[idx] = parsed.TabID

			snapOut, err := tools.handleSnapshot(context.Background(), `{"interactive_only":true}`)
			if err != nil {
				errs[idx] = err
				return
			}
			if !strings.Contains(snapOut, "cdp-"+parsed.TabID) {
				errs[idx] = fmt.Errorf("session %s snapshot leaked wrong tab: %s", sid, snapOut)
				return
			}
			if _, err := tools.handleClick(context.Background(), `{"ref":"e1"}`); err != nil {
				errs[idx] = err
				return
			}
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}

	seenTabs := map[string]bool{}
	for i, tid := range tabIDs {
		if tid == "" {
			t.Fatalf("worker %d got empty tabID", i)
		}
		if seenTabs[tid] {
			t.Fatalf("duplicate tabID %q shared across parallel subagents", tid)
		}
		seenTabs[tid] = true

		sid := fmt.Sprintf("subagent-%d", i)
		mu.Lock()
		frames := framesBySession[sid]
		mu.Unlock()
		if len(frames) == 0 {
			t.Fatalf("expected projection frames for %s", sid)
		}
		for _, f := range frames {
			if f.TabID != tid {
				t.Fatalf("projection frame for %s had wrong TabID %q, want %q", sid, f.TabID, tid)
			}
		}
	}
}
