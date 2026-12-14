package sessiondworkerapp

import (
	"testing"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/backend/tool/browser"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestRegisterBrowserToolsRespectsOverlayAndEnv(t *testing.T) {
	dataRoot := t.TempDir()
	rt, err := assemble.NewRuntime(assemble.RuntimeConfig{})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Shutdown()

	registerBrowserTools(rt, dataRoot, shared.DefaultRoleAssembly())
	registered := map[string]bool{}
	for _, tool := range rt.AllTools() {
		registered[tool.Name] = true
	}
	for _, name := range browser.AllToolNames() {
		if !registered[name] {
			t.Errorf("registerBrowserTools 未注册 %q", name)
		}
	}

	// 通过 runtime-limits.json 关闭 browser_use 后不再注册
	if err := overlay.WriteToolCapabilityEnabled(overlay.Path(dataRoot), dto.ToolCapabilityBrowserUse, false); err != nil {
		t.Fatalf("WriteToolCapabilityEnabled: %v", err)
	}
	disabled, err := assemble.NewRuntime(assemble.RuntimeConfig{})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer disabled.Shutdown()
	registerBrowserTools(disabled, dataRoot, shared.DefaultRoleAssembly())
	for _, tool := range disabled.AllTools() {
		if tool.Name == browser.ToolOpen || tool.Name == browser.ToolClick {
			t.Fatalf("overlay 关闭 browser_use 时不应注册 %q", tool.Name)
		}
	}
}
