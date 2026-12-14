package overlay

import (
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestToolCapabilitiesOverlayRoundTripAndPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)

	// 先写入另一格（tool_record_enabled），验证读-改-写不会抹掉已有字段
	if err := WriteToolRecordEnabled(path, true); err != nil {
		t.Fatalf("WriteToolRecordEnabled: %v", err)
	}
	if err := WriteToolCapabilityEnabled(path, dto.ToolCapabilityComputerUse, false); err != nil {
		t.Fatalf("WriteToolCapabilityEnabled computer_use: %v", err)
	}
	if err := WriteToolCapabilityEnabled(path, dto.ToolCapabilityBrowserUse, true); err != nil {
		t.Fatalf("WriteToolCapabilityEnabled browser_use: %v", err)
	}

	got := Read(path)
	if got.ToolRecordEnabled == nil || !*got.ToolRecordEnabled {
		t.Fatalf("expected ToolRecordEnabled preserved as true, got %+v", got.ToolRecordEnabled)
	}
	if got.ToolCapabilities == nil {
		t.Fatalf("expected ToolCapabilities populated")
	}
	if v, ok := got.ToolCapabilities[string(dto.ToolCapabilityComputerUse)]; !ok || v {
		t.Fatalf("expected computer_use=false, got %v (ok=%v)", v, ok)
	}
	if v, ok := got.ToolCapabilities[string(dto.ToolCapabilityBrowserUse)]; !ok || !v {
		t.Fatalf("expected browser_use=true, got %v (ok=%v)", v, ok)
	}

	// 环境变量锁定优先级 > runtime-limits.json
	t.Setenv("SEELEX_COMPUTER_USE", "0")
	t.Setenv("SEELEX_BROWSER_USE", "0")
	if err := WriteToolCapabilityEnabled(path, dto.ToolCapabilityComputerUse, true); err != nil {
		t.Fatalf("WriteToolCapabilityEnabled computer_use true: %v", err)
	}
	effComp := ResolveCapabilityEnabled(Read(path), dto.ToolCapabilityComputerUse, true)
	if effComp.Effective || !effComp.LockedByEnv {
		t.Fatalf("expected computer_use locked false by env, got %+v", effComp)
	}
	effBrowser := ResolveCapabilityEnabled(Read(path), dto.ToolCapabilityBrowserUse, true)
	if effBrowser.Effective || !effBrowser.LockedByEnv {
		t.Fatalf("expected browser_use locked false by env, got %+v", effBrowser)
	}
}
