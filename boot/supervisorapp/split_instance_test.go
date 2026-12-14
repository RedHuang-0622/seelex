package supervisorapp

import (
	"os"
	"strings"
	"testing"
)

func TestGUIInstanceIDIsScopedToStateDir(t *testing.T) {
	first := guiInstanceID(`C:\smoke\a`)
	second := guiInstanceID(`C:\smoke\b`)
	if first == "" || second == "" {
		t.Fatal("GUI 单实例锁 identity 不能为空")
	}
	if first == second {
		t.Fatalf("不同 state dir 必须得到不同 GUI 单实例锁：%q", first)
	}
	if again := guiInstanceID(`C:\smoke\a`); again != first {
		t.Fatalf("同一 state dir 的实例 ID 必须稳定：%q != %q", again, first)
	}
}

// TestEnsureSplitBoardForwardsPipePath 钉住 --pipe 覆盖一路传给 supervisor：
// 漏传会让隔离 state-dir 下的 gui-web 仍去占用默认管道，与既有 hub 撞 install_id。
func TestEnsureSplitBoardForwardsPipePath(t *testing.T) {
	raw, err := os.ReadFile("split.go")
	if err != nil {
		t.Fatalf("read split.go: %v", err)
	}
	if !strings.Contains(string(raw), "PipePath:       strings.TrimSpace(opts.PipePath)") {
		t.Fatal("EnsureSplitBoard 必须把 opts.PipePath 传给 NewSupervisor（--pipe 覆盖）")
	}
}

// TestSplitServeDoesNotInvokeResolveStorePath 钉住 split 形态不得调用旧单进程
// 时代的 ResolveStorePath（否则会在数据根下凭空造出 sessions/.lock 与 sessions_1）。
func TestSplitServeDoesNotInvokeResolveStorePath(t *testing.T) {
	raw, err := os.ReadFile("split.go")
	if err != nil {
		t.Fatalf("read split.go: %v", err)
	}
	if strings.Contains(string(raw), "ResolveStorePath(") {
		t.Fatal("split.go 不得调用 ResolveStorePath：split 形态共享同一 sessions-json 数据根")
	}
}
