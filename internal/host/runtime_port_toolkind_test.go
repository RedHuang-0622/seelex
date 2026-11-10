package host_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/internal/host"
)

// TestRuntimePortExposesToolKindOf 钉住组合根转发壳的 ToolKindOf 断链：
// application/assembly 的 toolKindOf() 经 contract.ToolKindOfFor(service.Deps.Runtime)
// 取判据，RuntimePort 若不转发 ToolKindOf，类型断言失败 → 判据为 nil → kind 恒空串，
// 前端所有工具图标回退 terminal。判据本体唯一在 backend/tool/registry.KindOf，
// 本测试只验证转发链路，不复制判据。
func TestRuntimePortExposesToolKindOf(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "accounts.yaml")
	config := []byte("roles:\n  agent:\n    - model: test-model\n      base_url: http://localhost\n      api_key: test-only\n")
	if err := os.WriteFile(configPath, config, 0o644); err != nil {
		t.Fatal(err)
	}
	runtime, err := assemble.NewRuntime(assemble.RuntimeConfig{
		AccountsPath: configPath, ToolCallTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Shutdown()

	port := host.RuntimePort{Runtime: runtime}
	kindOf := contract.ToolKindOfFor(port)
	if kindOf == nil {
		t.Fatal("contract.ToolKindOfFor(host.RuntimePort) = nil：RuntimePort 未转发 ToolKindOf，判据断链")
	}
	if got := kindOf("bash"); got != "bash" {
		t.Fatalf("kindOf(bash) = %q, want bash", got)
	}
	if got := kindOf("computer_click"); got != "computer" {
		t.Fatalf("kindOf(computer_click) = %q, want computer", got)
	}
}
