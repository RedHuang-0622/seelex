package supervisorapp

import "testing"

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
