package switching

import "testing"

// IsDerivedSessionID 的判据表。用例里的会话号都是**本机数据根实测到的真实形态**
// （2026-10-30：`dist/seelex-gui-dev/.seelex/sessions-json` 的 70 个会话里挑出来的）。
//
// 这条判据决定"左侧列表显示哪些会话"，两种误判的代价不对称：
//   - 漏判（派生会话仍在列表里）→ 用户看到一条读不出正文的条目，烦；
//   - 误判（根会话被滤掉）→ 用户的会话从列表里消失，**严重**。
//
// 因此下面既有正向（必须判为派生），也有反向（必须留在列表里）。
func TestIsDerivedSessionID(t *testing.T) {
	cases := []struct {
		name      string
		sessionID string
		want      bool
	}{
		// ── 根会话：用户能当"一个会话"打开的（连字符形态） ──
		{"连字符根（主会话）", "seelex-1793372056559500700-4", false},
		{"连字符根（历史会话）", "seelex-1793189242783145300-1", false},
		// ── 根会话：下划线形态（sched_ / fork_ / ws_ / sess_） ──
		{"定时任务会话", "sched_1793319600054631700_1", false},
		{"fork 子会话", "fork_1793207483436806600_1", false},
		{"后台会话（无序号段）", "sess_1793207483436806600", false},
		// ── 派生会话：根会话号 + `-<后缀>` ──
		{"Work Item 会话（三段后缀）", "seelex-1793291959308292600-9-goal-pause-continue-backend-wi-wi-backend", true},
		{"Work Item 会话（team 带连字符）", "seelex-1793334836349194500-12-m5-3-dual-embedding-serve-wi-wi-read-paths", true},
		{"teammate 角色会话", "seelex-1793367894421703700-2-feed-split-reviewer", true},
		{"teammate 角色会话（verifier）", "seelex-1793367894421703700-2-feed-split-verifier", true},
		{"定时任务会话下派生的子代理", "sched_1793319600054631700_1-exec-wi-wi-a", true},
		// ── 边界 ──
		{"空会话号", "", false},
		{"只有前缀没有号", "seelex", false},
		{"非生成形态的号（形态判据认不出 → 留在列表，失败方向安全）", "sess-unbound-task-team-exec-wi-wi-a", false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := IsDerivedSessionID(testCase.sessionID); got != testCase.want {
				t.Fatalf("IsDerivedSessionID(%q) = %v, want %v", testCase.sessionID, got, testCase.want)
			}
		})
	}
}
