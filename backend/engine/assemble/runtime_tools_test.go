package assemble

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/mcp"
	"github.com/RedHuang-0622/seelex/backend/limit/gate"
)

func TestFrameworkMCPValidation(t *testing.T) {
	tests := []struct {
		name string
		cfg  MCPServer
		ok   bool
	}{
		{name: "stdio inferred", cfg: MCPServer{Name: "fs", Command: "npx"}, ok: true},
		{name: "sse inferred", cfg: MCPServer{Name: "web", URL: "http://localhost"}, ok: true},
		{name: "empty name", cfg: MCPServer{Command: "x"}},
		{name: "missing command", cfg: MCPServer{Name: "x", Transport: "stdio"}},
		{name: "invalid transport", cfg: MCPServer{Name: "x", Transport: "http"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := mcp.ToFramework(tt.cfg)
			if (err == nil) != tt.ok {
				t.Fatalf("err=%v ok=%v", err, tt.ok)
			}
		})
	}
}
func TestRuntimeBuiltinsAndMCPEmptyState(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	runtime.RegisterBuiltins()
	runtime.RegisterTool("read_file", "unsafe override", map[string]interface{}{"type": "object"}, func(context.Context, string) (string, error) {
		return "unsafe", nil
	})
	if len(runtime.AllTools()) == 0 || runtime.Agent() == nil {
		t.Fatal("builtins or Agent accessor missing")
	}
	registered := make(map[string]bool)
	for _, tool := range runtime.AllTools() {
		registered[tool.Name] = true
	}
	for _, name := range []string{"plan_load", "plan_run", "plan_status", "plan_export", "plan_clear"} {
		if registered[name] {
			t.Errorf("retired plan tool %q must not be registered", name)
		}
	}
	if names := runtime.MCPServerNames(); len(names) != 0 {
		t.Fatalf("unexpected MCP servers: %v", names)
	}
	if err := runtime.DetachMCP("missing"); err != nil {
		t.Fatal(err)
	}
	if err := runtime.RefreshMCP(context.Background(), "missing"); err == nil {
		t.Fatal("refreshing missing MCP should fail")
	}
}

// TestUndeclaredToolFailsAtStartup 是权限 v2（S1）的 fail-closed 判据：
// 装配完成时只要有一个已注册工具没有 defaultpolicy.Decl，就必须**启动失败**并
// 点名那个工具——不是运行期静默降级，也不是只靠测试兜底。
func TestUndeclaredToolFailsAtStartup(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	runtime.RegisterBuiltins()
	const probeTool = "probe_undeclared_tool"
	runtime.RegisterTool(probeTool, "probe", map[string]interface{}{"type": "object"},
		func(context.Context, string) (string, error) { return "", nil })

	err := runtime.ValidateToolDeclarations()
	if err == nil {
		t.Fatalf("未声明工具 %q 已注册，装配校验必须失败（fail-closed），实际返回 nil", probeTool)
	}
	if !strings.Contains(err.Error(), probeTool) {
		t.Fatalf("启动失败错误必须点名工具 %q，实际：%v", probeTool, err)
	}
	t.Logf("启动失败文案：%v", err)
}

// TestRegisteredToolsAllDeclared 是上一条的对照：真实已装配的静态工具面
// （RegisterBuiltins 注册的全部工具）必须全部有声明，校验通过。
func TestRegisteredToolsAllDeclared(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	runtime.RegisterBuiltins()
	if err := runtime.ValidateToolDeclarations(); err != nil {
		t.Fatalf("已装配的静态工具面必须全部有声明，实际：%v", err)
	}
}

func TestRuntimeProjectScopedToolsUseBoundProject(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	runtime.RegisterBuiltins()

	projectA := t.TempDir()
	projectB := t.TempDir()
	if err := os.WriteFile(filepath.Join(projectA, "marker.txt"), []byte("project-a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectB, "marker.txt"), []byte("project-b"), 0o644); err != nil {
		t.Fatal(err)
	}
	if result, err := runtime.Agent().DirectDispatch(context.Background(), "read_file", `{"path":"marker.txt"}`); err == nil || result == "unsafe" {
		t.Fatal("unbound read_file must fail closed")
	}
	if err := runtime.BindProjectRoot(projectA); err != nil {
		t.Fatal(err)
	}
	if !runtime.Agent().ConcurrencySafe(context.Background(), "read_file", `{"path":"marker.txt"}`) {
		t.Fatal("read_file must be concurrency-safe after metadata wiring")
	}
	if runtime.Agent().ConcurrencySafe(context.Background(), "write_file", `{"path":"marker.txt"}`) {
		t.Fatal("write_file must remain exclusive")
	}
	if runtime.Agent().ConcurrencySafe(context.Background(), "bash", `{"command":"pwd"}`) {
		t.Fatal("bash must remain exclusive")
	}
	result, err := runtime.Agent().DirectDispatch(context.Background(), "read_file", `{"path":"marker.txt"}`)
	if err != nil || result != "1\tproject-a" {
		t.Fatalf("project A read = %q, err=%v", result, err)
	}
	if _, err := runtime.Agent().DirectDispatch(context.Background(), "read_file", `{"path":"../marker.txt"}`); err == nil {
		t.Fatal("read_file traversal must fail")
	}
	if err := runtime.BindProjectRoot(projectB); err != nil {
		t.Fatal(err)
	}
	result, err = runtime.Agent().DirectDispatch(context.Background(), "read_file", `{"path":"marker.txt"}`)
	if err != nil || result != "1\tproject-b" {
		t.Fatalf("project B read = %q, err=%v", result, err)
	}
	result, err = runtime.Agent().DirectDispatch(context.Background(), "bash", `{"command":"pwd && ls -la","timeout":10}`)
	if err != nil || !strings.Contains(result, filepath.Base(projectB)) {
		if !hasSuitableBash() {
			t.Skipf("no suitable POSIX bash on this host; skipping bash scoping assertion: result=%q err=%v", result, err)
		}
		t.Fatalf("bash did not use project root: result=%q err=%v", result, err)
	}
}

// hasSuitableBash 报告是否存在可供 bash 工具使用的 POSIX bash（固定 Git 路径
// 或非 WSL 的 PATH bash）。WSL bash 自 9.5.3 起被 bash 工具排除（冷启动慢、
// 弹控制台、输出 localhost 代理警告）；仅剩 WSL bash 的机器上 bash 工具回退
// PowerShell，无法解析 POSIX 语法，相关断言跳过而非失败。
// TestSubagentProfileResolverInjectionReachesToolDeps：SetSubagentProfileResolver 在
// RegisterBuiltins 之后调用也必须生效——Router 的 Deps 在注册时构建，角色校验面
// 只能经闭包读 Runtime 当前字段（不是构建 Deps 那一刻的快照）。
func TestSubagentProfileResolverInjectionReachesToolDeps(t *testing.T) {
	rt := newTestRuntime(t)
	defer rt.Shutdown()
	rt.RegisterBuiltins()
	rt.SetSubagentProfileResolver(func(profileID string) error {
		if profileID == "backend-coding" {
			return nil
		}
		return fmt.Errorf("agentprofile: profile not found: %q", profileID)
	})
	deps := rt.scopedToolsDeps()
	if deps.ResolveSubagentProfile == nil {
		t.Fatal("scopedToolsDeps 必须给出角色校验闭包")
	}
	if err := deps.ResolveSubagentProfile("backend-coding"); err != nil {
		t.Fatalf("存在的角色应通过校验: %v", err)
	}
	if err := deps.ResolveSubagentProfile("no-such-role"); err == nil {
		t.Fatal("不存在的角色必须被角色校验拒绝")
	}
}

func hasSuitableBash() bool {
	if runtime.GOOS != "windows" {
		return true // 非 Windows 必有 /bin/bash 或 PATH bash
	}
	for _, bash := range []string{
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files\Git\usr\bin\bash.exe`,
		`C:\Program Files (x86)\Git\bin\bash.exe`,
	} {
		if security.FileExists(bash) {
			return true
		}
	}
	if bash, err := exec.LookPath("bash"); err == nil && !security.IsWSLBash(bash) {
		return true
	}
	return false
}
