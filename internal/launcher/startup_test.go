package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestResolveStartupBuildsSplitInvocation 锁定双击启动项的三条行为：
// 目标来自启动器同目录的 bin/、工作目录固定为启动器目录、split 拓扑参数在
// 用户参数之前（用户仍可显式覆盖 -topology）。
func TestResolveStartupBuildsSplitInvocation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("准备 bin/: %v", err)
	}
	for _, name := range []string{ChoiceGUI, ChoiceTUI} {
		if err := os.WriteFile(filepath.Join(binDir, name+ExeSuffix()), []byte("x"), 0o755); err != nil {
			t.Fatalf("准备 %s: %v", name, err)
		}
	}

	for _, mode := range []string{StartupGUI, StartupTUI} {
		self := filepath.Join(root, mode+" launcher"+ExeSuffix())
		got, err := ResolveStartup(self, mode, []string{"-topology", "mono", "--verbose"})
		if err != nil {
			t.Fatalf("ResolveStartup(%q): %v", mode, err)
		}
		wantName := ChoiceGUI
		if mode == StartupTUI {
			wantName = ChoiceTUI
		}
		if got.Target != filepath.Join(binDir, wantName+ExeSuffix()) {
			t.Errorf("%s target = %q, want %q", mode, got.Target, filepath.Join(binDir, wantName+ExeSuffix()))
		}
		if got.Dir != root {
			t.Errorf("%s dir = %q, want %q", mode, got.Dir, root)
		}
		wantArgs := []string{"-topology=split", "-topology", "mono", "--verbose"}
		if strings.Join(got.Args, "\x00") != strings.Join(wantArgs, "\x00") {
			t.Errorf("%s args = %#v, want %#v", mode, got.Args, wantArgs)
		}
	}
}

// TestResolveStartupMissingTargetIsLoud 目标缺失时必须点名完整路径：GUI 启动项是
// windowsgui 子系统，静默失败会让双击看起来“什么都没发生”。
func TestResolveStartupMissingTargetIsLoud(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	self := filepath.Join(root, "Seelex GUI (Split)"+ExeSuffix())
	_, err := ResolveStartup(self, StartupGUI, nil)
	if err == nil {
		t.Fatal("缺少 bin/seelex_gui 时 ResolveStartup 应失败")
	}
	want := filepath.Join(root, "bin", ChoiceGUI+ExeSuffix())
	if !strings.Contains(err.Error(), want) {
		t.Errorf("错误必须点名目标 %q，实际 %v", want, err)
	}
}

func TestResolveStartupRejectsUnknownMode(t *testing.T) {
	t.Parallel()

	_, err := ResolveStartup(filepath.Join(t.TempDir(), "launcher"+ExeSuffix()), "browser", nil)
	if err == nil || !strings.Contains(err.Error(), "browser") {
		t.Fatalf("未知模式必须点名并失败，实际 err=%v", err)
	}
}
