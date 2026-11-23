package assemble

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
)

// allowAllPermissions 把测试基座的权限面设为"整套权限系统关闭 + 一律批准"。
//
// 权限 v2（S2）起判定恒发生在注册表中间件上（声明 + 两旋钮）：没有装配权限配置的
// 基座会被按默认会话模式（manual → confirm）判定，写/执行/委派都会落成拒绝。这些
// 用例验证的是运行时装配与工具语义，**不是**权限；基座因此显式关掉权限面，
// 权限行为由 backend/tool/registry 的矩阵用例覆盖。
func allowAllPermissions(runtime *Runtime) {
	runtime.SetPermissionConfig(toolspermission.PermissionConfig{Mode: toolspermission.ModeFullAccess},
		func(*toolspermission.ApprovalContext) (*toolspermission.ApprovalResponse, error) {
			return &toolspermission.ApprovalResponse{Choice: "allow"}, nil
		})
}

func newTestRuntime(t testing.TB) *Runtime {
	t.Helper()
	path := filepath.Join(t.TempDir(), "accounts.yaml")
	content := `roles:
  agent:
    - model: test-model
      base_url: http://localhost
      api_key: test-key-not-used
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// ToolCallTimeout 放宽到 30s：注册表 WithCallTimeout 会封顶单次工具调用，
	// 而 scoped bash 测试显式要求 10s 窗口（PowerShell 冷启动在并行测试负载下
	// 可能超过 1s）。工具自身的显式超时仍是生效边界。
	runtime, err := NewRuntime(RuntimeConfig{AccountsPath: path, ToolCallTimeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	allowAllPermissions(runtime)
	// 测试基座默认 goal skill 激活（plan 工具可见——多数 plan 测试需要）。
	runtime.SetRuntimeVisibilityProjection(RuntimeVisibilityProjection{GoalSkillActive: true})
	return runtime
}
