package gui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func newWebTestBridge(t *testing.T) (*fakeApplication, *Bridge) {
	t.Helper()
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test-web"})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	return fake, bridge
}

func TestWebHostRejectsNonLoopbackAddr(t *testing.T) {
	_, bridge := newWebTestBridge(t)
	for _, bad := range []string{"0.0.0.0:17777", ":17777", "[::]:17777", "192.168.1.20:17777", "example.com:17777"} {
		if _, err := NewWebHost(bridge, WebOptions{Addr: bad}); err == nil {
			t.Errorf("NewWebHost(%q) = nil error, want non-loopback rejection", bad)
		}
	}
	for _, good := range []string{"", "127.0.0.1:0", "[::1]:0", "localhost:0"} {
		host, err := NewWebHost(bridge, WebOptions{Addr: good})
		if err != nil {
			t.Errorf("NewWebHost(%q) unexpected error: %v", good, err)
		}
		if host != nil && host.Token() == "" {
			t.Errorf("NewWebHost(%q) generated empty token", good)
		}
	}
}

func TestWebHostStaticServingAndFallback(t *testing.T) {
	_, bridge := newWebTestBridge(t)

	// Empty FrontendDir falls back to embeddedFrontend.
	embeddedHost, err := NewWebHost(bridge, WebOptions{Token: "tok-embed"})
	if err != nil {
		t.Fatalf("NewWebHost embedded: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/", nil)
	rec := httptest.NewRecorder()
	embeddedHost.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / embedded status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Seelex") {
		t.Fatalf("GET / embedded body missing Seelex")
	}

	// Non-empty FrontendDir reads directly from disk with Cache-Control: no-store.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><html><body>disk-shell</body></html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probe.js"), []byte("export const x = 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	diskHost, err := NewWebHost(bridge, WebOptions{FrontendDir: dir, Token: "tok-disk"})
	if err != nil {
		t.Fatalf("NewWebHost disk: %v", err)
	}

	rec = httptest.NewRecorder()
	diskHost.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "disk-shell") {
		t.Fatalf("GET / disk status=%d body=%q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("GET / Cache-Control = %q, want no-store", cc)
	}

	rec = httptest.NewRecorder()
	diskHost.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/probe.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /probe.js status = %d, want 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("GET /probe.js Cache-Control = %q, want no-store", cc)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("GET /probe.js Content-Type = %q, want javascript", ct)
	}
}

func TestWebHostSecurityChecks(t *testing.T) {
	_, bridge := newWebTestBridge(t)
	host, err := NewWebHost(bridge, WebOptions{Token: "secret-tok"})
	if err != nil {
		t.Fatalf("NewWebHost: %v", err)
	}

	// Wrong query token on / is rejected.
	rec := httptest.NewRecorder()
	host.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/?token=wrong", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("GET /?token=wrong status = %d, want 403", rec.Code)
	}

	// Valid query token sets HttpOnly + SameSite=Strict cookie.
	rec = httptest.NewRecorder()
	host.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/?token=secret-tok", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /?token=secret-tok status = %d, want 200", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected auth cookie to be set")
	}
	var authCookie *http.Cookie
	for _, c := range cookies {
		if c.Value == "secret-tok" {
			authCookie = c
			break
		}
	}
	if authCookie == nil || !authCookie.HttpOnly || authCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("auth cookie = %+v, want HttpOnly + SameSite=Strict", authCookie)
	}

	// Missing token -> 403 on RPC and SSE.
	rec = httptest.NewRecorder()
	host.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/bridge/Info", strings.NewReader(`{"args":[]}`)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST without token status = %d, want 403", rec.Code)
	}
	rec = httptest.NewRecorder()
	host.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/events", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("SSE without token status = %d, want 403", rec.Code)
	}

	// Non-loopback Origin -> 403 even with valid token.
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/bridge/Info", strings.NewReader(`{"args":[]}`))
	req.Header.Set("X-Seelex-Token", "secret-tok")
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	host.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST status = %d, want 403", rec.Code)
	}

	// Non-loopback Host -> 403 even with valid token.
	req = httptest.NewRequest(http.MethodPost, "http://evil.example/api/bridge/Info", strings.NewReader(`{"args":[]}`))
	req.Header.Set("X-Seelex-Token", "secret-tok")
	rec = httptest.NewRecorder()
	host.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback Host POST status = %d, want 403", rec.Code)
	}

	// Cross-site Sec-Fetch-Site -> 403.
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/bridge/Info", strings.NewReader(`{"args":[]}`))
	req.Header.Set("X-Seelex-Token", "secret-tok")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	host.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site Sec-Fetch-Site POST status = %d, want 403", rec.Code)
	}

	// Valid cookie works without header.
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/bridge/Info", strings.NewReader(`{"args":[]}`))
	req.AddCookie(authCookie)
	req.Header.Set("Origin", "http://127.0.0.1")
	rec = httptest.NewRecorder()
	host.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cookie POST status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestWebHostBridgeRPCDispatch(t *testing.T) {
	fake, bridge := newWebTestBridge(t)
	host, err := NewWebHost(bridge, WebOptions{Token: "rpc-tok"})
	if err != nil {
		t.Fatalf("NewWebHost: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridge.Start(ctx, host.Emit)
	defer bridge.Stop()

	call := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/bridge/"+method, strings.NewReader(body))
		req.Header.Set("X-Seelex-Token", "rpc-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		host.Handler().ServeHTTP(rec, req)
		return rec
	}

	// (T) return shape.
	rec := call("Info", `{"args":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("Info status=%d body=%s", rec.Code, rec.Body.String())
	}
	var infoResp struct {
		Result AppInfo `json:"result"`
		Error  string  `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &infoResp); err != nil {
		t.Fatalf("decode Info: %v", err)
	}
	if infoResp.Error != "" || infoResp.Result.Title != "Seelex Test" {
		t.Fatalf("Info resp = %+v", infoResp)
	}

	// (T, error) return shape.
	rec = call("Snapshot", `{"args":[]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"test-model"`) {
		t.Fatalf("Snapshot status=%d body=%s", rec.Code, rec.Body.String())
	}

	// (T, error) with error returned by Bridge method.
	rec = call("OpenWorkspaceFile", `{"args":["../escape"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("OpenWorkspaceFile status=%d body=%s", rec.Code, rec.Body.String())
	}
	var errResp struct {
		Result any    `json:"result"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("decode errResp: %v", err)
	}
	if errResp.Error == "" {
		t.Fatalf("expected non-empty error for unconfigured workspace action, got %+v", errResp)
	}

	// (error) return shape with arg.
	rec = call("Submit", `{"args":["hello web"]}`)
	if rec.Code != http.StatusOK || fake.submitted != "hello web" {
		t.Fatalf("Submit status=%d submitted=%q body=%s", rec.Code, fake.submitted, rec.Body.String())
	}

	// 0-return void method.
	rec = call("AckEvents", `{"args":[7]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("AckEvents status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Wrong arg count -> 400.
	rec = call("Submit", `{"args":[]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong arg count status=%d, want 400", rec.Code)
	}

	// Unknown method -> 404.
	rec = call("NoSuchMethod", `{"args":[]}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown method status=%d, want 404", rec.Code)
	}

	// Lifecycle methods must not be callable over RPC.
	for _, hidden := range []string{"Start", "Stop", "SetQuitHandler"} {
		rec = call(hidden, `{"args":[]}`)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("lifecycle method %s status=%d, want 404", hidden, rec.Code)
		}
	}
}

func TestWebHostSSEStreamsBridgeEventsAndHeartbeat(t *testing.T) {
	fake, bridge := newWebTestBridge(t)
	host, err := NewWebHost(bridge, WebOptions{
		Addr:      "127.0.0.1:0",
		Heartbeat: 30 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewWebHost: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	readyURL := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- host.Serve(ctx, func(u string) { readyURL <- u })
	}()

	var baseURL string
	select {
	case baseURL = <-readyURL:
	case err := <-errCh:
		t.Fatalf("Serve exited early: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for server URL")
	}

	bridge.Start(ctx, host.Emit)
	defer bridge.Stop()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}

	// Exchange ?token= for HttpOnly cookie, just like a browser.
	resp, err := client.Get(baseURL)
	if err != nil {
		t.Fatalf("GET %s: %v", baseURL, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status = %d", baseURL, resp.StatusCode)
	}

	apiBase := strings.Split(baseURL, "?")[0]
	sseResp, err := client.Get(apiBase + "api/events")
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/events status = %d", sseResp.StatusCode)
	}

	type sseFrame struct {
		event string
		data  string
		raw   string
	}
	frames := make(chan sseFrame, 32)
	go func() {
		reader := bufio.NewReader(sseResp.Body)
		var ev, data string
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if ev != "" || data != "" {
					frames <- sseFrame{event: ev, data: data}
					ev, data = "", ""
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				frames <- sseFrame{raw: line}
				continue
			}
			if v, ok := strings.CutPrefix(line, "event:"); ok {
				ev = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(line, "data:"); ok {
				data = strings.TrimSpace(v)
			}
		}
	}()

	// Trigger Bridge event and terminal event.
	fake.hub.Publish(protocol.EventRuntimeChanged, 1, "", map[string]string{"plugin": "default"})
	host.Emit(ctx, terminalEventName, map[string]any{"id": "term-1", "data": "b3V0"})

	sawEvent := false
	sawTerminal := false
	sawPing := false
	deadline := time.After(3 * time.Second)
	for !(sawEvent && sawTerminal && sawPing) {
		select {
		case f := <-frames:
			if f.raw == ": ping" {
				sawPing = true
			}
			if f.event == eventName && strings.Contains(f.data, string(protocol.EventRuntimeChanged)) {
				sawEvent = true
			}
			if f.event == terminalEventName && strings.Contains(f.data, "term-1") {
				sawTerminal = true
			}
		case <-deadline:
			t.Fatalf("missing SSE frames: event=%v terminal=%v ping=%v", sawEvent, sawTerminal, sawPing)
		}
	}
}

func TestWebHostWatchBroadcastsReload(t *testing.T) {
	_, bridge := newWebTestBridge(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "app.js")
	if err := os.WriteFile(target, []byte("export const v = 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	host, err := NewWebHost(bridge, WebOptions{
		Addr:        "127.0.0.1:0",
		FrontendDir: dir,
		Watch:       true,
		WatchPoll:   20 * time.Millisecond,
		Token:       "watch-tok",
	})
	if err != nil {
		t.Fatalf("NewWebHost: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	readyURL := make(chan string, 1)
	go func() {
		_ = host.Serve(ctx, func(u string) { readyURL <- u })
	}()
	baseURL := strings.Split(<-readyURL, "?")[0]

	req, err := http.NewRequest(http.MethodGet, baseURL+"api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Seelex-Token", "watch-tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	defer resp.Body.Close()

	// Drain initial comment before modifying file.
	reader := bufio.NewReader(resp.Body)
	_, _ = reader.ReadString('\n')

	// Update file with new content and ensure mtime advances.
	time.Sleep(40 * time.Millisecond)
	if err := os.WriteFile(target, []byte("export const v = 2;\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	reloaded := make(chan bool, 1)
	go func() {
		var buf bytes.Buffer
		tmp := make([]byte, 512)
		for {
			n, err := resp.Body.Read(tmp)
			if n > 0 {
				buf.Write(tmp[:n])
				if strings.Contains(buf.String(), "event: seelex:reload") {
					reloaded <- true
					return
				}
			}
			if err != nil && err != io.EOF {
				return
			}
		}
	}()

	select {
	case <-reloaded:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for event: seelex:reload after file modification")
	}
}
