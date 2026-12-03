package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func envelopeWithTools(names []string) []byte {
	tools := make([]any, 0, len(names))
	for _, n := range names {
		tools = append(tools, map[string]any{
			"name":        n,
			"description": "tool " + n,
			"inputSchema": map[string]any{"type": "object"},
		})
	}
	raw, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1,
		"result": map[string]any{"tools": tools},
	})
	return raw
}

// D4：35 个工具必须被砍到白名单。
func TestToolsListFiltered(t *testing.T) {
	all := []string{"activeModel", "getSourceCode", "setSourceCode", "setElementModifierValue",
		"listComponents", "listComponentParameters", "simulate", "resimulate", "plot",
		"classDiagram", "addRectangle", "deleteComponent", "removeShape", "setCoordinateSystem"}
	got := testProxy(t).filterTools(envelopeWithTools(all))

	var out struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(got, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(out.Result.Tools) != 2 {
		t.Fatalf("kept %d tools, want 2: %s", len(out.Result.Tools), got)
	}
	for _, tool := range out.Result.Tools {
		if !testProxy(t).tools[tool.Name] {
			// newProxy is cheap; just re-read the literal set below
		}
	}
	names := map[string]bool{}
	for _, tool := range out.Result.Tools {
		names[tool.Name] = true
	}
	if !names["activeModel"] || !names["classDiagram"] {
		t.Fatalf("allowlist entries dropped: %v", names)
	}
}

// 白名单外的调用必须在桥接层就被拒绝，而不是打到 OMEdit。
func TestToolCallRejectedWhenNotAllowed(t *testing.T) {
	req := []byte(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"deleteComponent","arguments":{}}}`)
	resp := []byte(`{"jsonrpc":"2.0","id":7,"result":{"content":[{"type":"text","text":"should not happen"}]}}`)

	out := testProxy(t).rewrite("tools/call", req, resp)

	var envelope struct {
		ID    int `json:"id"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(out, &envelope); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if envelope.Error == nil {
		t.Fatalf("expected JSON-RPC error, got: %s", out)
	}
	if envelope.ID != 7 {
		t.Fatalf("id not preserved: %d", envelope.ID)
	}
	if !strings.Contains(envelope.Error.Message, "not exposed") {
		t.Fatalf("message = %q", envelope.Error.Message)
	}
}

// D3：图片必须落盘成路径，base64 不得出现在结果里。
func TestImageIsMaterialized(t *testing.T) {
	payload := bytes.Repeat([]byte("modelica-diagram-"), 1000) // ~16 KB
	encoded := base64.StdEncoding.EncodeToString(payload)
	resp, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 3,
		"result": map[string]any{"content": []any{
			map[string]any{"type": "image", "mimeType": "image/png", "data": encoded},
		}},
	})

	p := testProxy(t)
	out := p.rewrite("tools/call", []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"classDiagram"}}`), resp)

	if len(out) > 4000 {
		t.Fatalf("image payload leaked: %d bytes", len(out))
	}
	if bytes.Contains(out, []byte(encoded[:64])) {
		t.Fatal("base64 fragment found in output")
	}

	// 解包后检查，避免 JSON 转义把 Windows 路径里的反斜杠变成 \\。
	var envelope struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &envelope); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	text := envelope.Result.Content[0].Text
	if !strings.Contains(text, "[image saved]") {
		t.Fatalf("missing image marker: %s", text)
	}
	if !strings.Contains(text, p.outDir) {
		t.Fatalf("path not in text: %s", text)
	}
	entries, err := os.ReadDir(p.outDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected one saved image, got %v (%v)", entries, err)
	}
	saved, err := os.ReadFile(filepath.Join(p.outDir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, payload) {
		t.Fatalf("saved bytes differ: %d vs %d", len(saved), len(payload))
	}
}

func TestTextTruncated(t *testing.T) {
	long := strings.Repeat("源", 30000) // 90 KB of UTF-8
	resp, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 4,
		"result": map[string]any{"content": []any{
			map[string]any{"type": "text", "text": long},
		}},
	})
	p := testProxy(t)
	out := p.rewrite("tools/call", []byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"activeModel"}}`), resp)

	var envelope struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &envelope); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	text := envelope.Result.Content[0].Text
	if !strings.Contains(text, "[truncated") {
		t.Fatalf("missing truncation marker")
	}
	if len(text) > maxTextBytes+200 {
		t.Fatalf("truncation ineffective: %d", len(text))
	}
	if !strings.HasPrefix(long, strings.Split(text, "\n...[truncated")[0]) {
		t.Fatal("truncated prefix does not match original")
	}
}
