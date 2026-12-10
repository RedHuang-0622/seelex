package sessiondworkerapp

import (
	"testing"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	bridgecomputer "github.com/RedHuang-0622/seelex/backend/tool/computer"
	"github.com/RedHuang-0622/seelex/boot/shared"
)

func TestComputerUseEnabledParsing(t *testing.T) {
	for _, value := range []string{"0", "off", "OFF", "false", "no", "  off "} {
		t.Setenv(computerUseEnv, value)
		if computerUseEnabled() {
			t.Fatalf("%s=%q 应关闭 computer use", computerUseEnv, value)
		}
	}
	for _, value := range []string{"", "1", "on", "true", "yes"} {
		t.Setenv(computerUseEnv, value)
		if !computerUseEnabled() {
			t.Fatalf("%s=%q 应开启 computer use", computerUseEnv, value)
		}
	}
}

func TestRegisterComputerToolsRegistersOnSupportedPlatform(t *testing.T) {
	if !bridgecomputer.Supported() {
		t.Skip("当前平台没有桌面 computer use 实现")
	}
	want := []string{
		bridgecomputer.ToolScreenshot, bridgecomputer.ToolWindows, bridgecomputer.ToolFocus,
		bridgecomputer.ToolClick, bridgecomputer.ToolMove, bridgecomputer.ToolDrag,
		bridgecomputer.ToolScroll, bridgecomputer.ToolType, bridgecomputer.ToolKeys,
		bridgecomputer.ToolWait,
	}

	rt, err := assemble.NewRuntime(assemble.RuntimeConfig{})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Shutdown()
	registerComputerTools(rt, "", shared.DefaultRoleAssembly())
	registered := map[string]bool{}
	for _, tool := range rt.AllTools() {
		registered[tool.Name] = true
	}
	for _, name := range want {
		if !registered[name] {
			t.Errorf("registerComputerTools 未注册 %q", name)
		}
	}

	t.Setenv(computerUseEnv, "off")
	disabled, err := assemble.NewRuntime(assemble.RuntimeConfig{})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer disabled.Shutdown()
	registerComputerTools(disabled, "", shared.DefaultRoleAssembly())
	for _, tool := range disabled.AllTools() {
		if tool.Name == bridgecomputer.ToolScreenshot {
			t.Fatalf("%s=off 时不应注册 computer use 工具", computerUseEnv)
		}
	}
}
