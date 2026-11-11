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

// TestRuntimePortExposesToolPermissionGroups 钉住组合根转发壳的目录断链：
// application/assembly 的 toolPermissionGroups() 经
// contract.ToolPermissionGroupsFor(service.Deps.Runtime) 取目录，RuntimePort 若
// 不转发 ToolPermissionGroups，类型断言失败 → 目录为 nil → 前端所有工具图标
// 回退 terminal（组合根断链的历史病灶，转发必须显式）。判据本体唯一在
// backend/limit/policy 路由组表，本测试只验证转发链路，不复制判据。
func TestRuntimePortExposesToolPermissionGroups(t *testing.T) {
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
	catalog := contract.ToolPermissionGroupsFor(port)
	if catalog == nil {
		t.Fatal("contract.ToolPermissionGroupsFor(host.RuntimePort) = nil：RuntimePort 未转发 ToolPermissionGroups，目录断链")
	}
	if got := catalog["bash"]; got != "bash" {
		t.Fatalf("catalog[bash] = %q, want bash", got)
	}
	if got := catalog["edit_file"]; got != "rw" {
		t.Fatalf("catalog[edit_file] = %q, want rw（LMRW：ssh 声明名被 rw 覆盖）", got)
	}
}
