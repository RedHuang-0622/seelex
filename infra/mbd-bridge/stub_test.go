package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// 降级面必须是一个合法的 MCP server：握手成功、工具为空、原因在 instructions 里。
// 否则"没装 FreeCAD"会变成"插件装不上"。
func TestServeStubSpeaksMCP(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"x"}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := serveStub(strings.NewReader(input), &out, "没有 FreeCAD"); err != nil {
		t.Fatalf("serveStub: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("notification must not be answered; got %d lines: %q", len(lines), out.String())
	}

	var init struct {
		Result struct {
			Instructions string         `json:"instructions"`
			Tools        map[string]any `json:"capabilities"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &init); err != nil {
		t.Fatalf("initialize: %v (%s)", err, lines[0])
	}
	if !strings.Contains(init.Result.Instructions, "没有 FreeCAD") {
		t.Fatalf("instructions lost: %q", init.Result.Instructions)
	}

	var list struct {
		Result struct {
			Tools []any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &list); err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	if len(list.Result.Tools) != 0 {
		t.Fatalf("degraded server must expose no tools: %v", list.Result.Tools)
	}

	var call struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &call); err != nil {
		t.Fatalf("tools/call: %v", err)
	}
	if call.Error == nil || call.Error.Code != -32601 {
		t.Fatalf("tools/call must fail with -32601: %s", lines[2])
	}
}

// 用户显式设置的 env 必须赢过默认值，默认值只在缺失时补。
func TestFreeCADEnvDefaultsDoNotOverrideUser(t *testing.T) {
	t.Setenv("FREECAD_TIMEOUT_MS", "999")
	env := freecadEnv(nil)
	var timeout, encoding int
	for _, kv := range env {
		switch {
		case strings.EqualFold(kv, "FREECAD_TIMEOUT_MS=999"):
			timeout++
		case strings.EqualFold(kv, "PYTHONIOENCODING=utf-8"):
			encoding++
		}
	}
	if timeout != 1 {
		t.Fatalf("user FREECAD_TIMEOUT_MS must be kept exactly once, got %d", timeout)
	}
	if encoding != 1 {
		t.Fatalf("default PYTHONIOENCODING missing: %d", encoding)
	}
}

func TestUsesXMLRPC(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"--mode", "xmlrpc"}, true},
		{[]string{"--mode", "XMLRPC"}, true},
		{[]string{"--mode=xmlrpc"}, true},
		{[]string{"--mode", "socket"}, false},
		{nil, false},
		{[]string{"--check"}, false},
	}
	for _, c := range cases {
		if got := usesXMLRPC(c.args); got != c.want {
			t.Errorf("usesXMLRPC(%v) = %v, want %v", c.args, got, c.want)
		}
	}
}

// FreeCAD 没起时 preflight 必须失败（否则 attach 会超时并回滚整个插件）。
func TestPreflightFailsWhenFreeCADDown(t *testing.T) {
	cfg := Config{FreeCADArgs: []string{"--mode", "xmlrpc"}, FreeCADEnv: []string{"FREECAD_XMLRPC_PORT=1"}}
	if err := preflightFreeCAD(cfg); err == nil {
		t.Fatal("预检应失败：端口 1 上不可能有 FreeCAD")
	} else if !strings.Contains(err.Error(), "FreeCAD 未运行") {
		t.Fatalf("错误信息应指明 FreeCAD 未运行，got: %v", err)
	}
}

// 非 xmlrpc 模式不做预检：我们不替别的传输方式猜依赖。
func TestPreflightSkippedForOtherModes(t *testing.T) {
	cfg := Config{FreeCADArgs: []string{"--mode", "socket"}}
	if err := preflightFreeCAD(cfg); err != nil {
		t.Fatalf("非 xmlrpc 模式不应预检: %v", err)
	}
}
