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
