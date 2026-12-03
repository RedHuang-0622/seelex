package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testProxy(t *testing.T) *proxy {
	t.Helper()
	return &proxy{
		url:     "http://127.0.0.1:1/mcp",
		tools:   map[string]bool{"activeModel": true, "classDiagram": true},
		outDir:  t.TempDir(),
		client:  &http.Client{},
		maxText: maxTextBytes,
	}
}

func TestForwardPassesThroughAndHandlesNotification(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(body)
		seen = append(seen, string(body))
		if strings.Contains(string(body), `"id"`) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	p := testProxy(t)
	p.url = server.URL

	out, err := p.forward([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	if err != nil {
		t.Fatalf("forward: %v", err)
	}
	if !strings.Contains(string(out), `"ok":true`) {
		t.Fatalf("response = %s", out)
	}

	notif, err := p.forward([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if err != nil {
		t.Fatalf("notification: %v", err)
	}
	if notif != nil {
		t.Fatalf("notification must not produce a response, got %s", notif)
	}
	if len(seen) != 2 {
		t.Fatalf("server saw %d requests", len(seen))
	}
}

func TestServeEndToEnd(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(body)
		// 真实 OMEdit 对通知返回 202 且无 body；假服务器必须照此行为。
		if !bytes.Contains(body, []byte(`"id"`)) {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(envelopeWithTools([]string{"activeModel", "deleteComponent"}))
	}))
	defer server.Close()

	p := testProxy(t)
	p.url = server.URL

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := p.serve(strings.NewReader(input), &out); err != nil {
		t.Fatalf("serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly one response line, got %d: %q", len(lines), out.String())
	}
	if !strings.Contains(lines[0], "activeModel") || strings.Contains(lines[0], "deleteComponent") {
		t.Fatalf("filtering not applied over stdio: %s", lines[0])
	}
}
