package session_runtime

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// 目录可见性：派生会话（子代理 / teammate）**不进左侧会话列表**（2026-10-30 用户口径）。
//
// 症状（现场）：左栏出现 `...-wi-wi-backend` / `...-feed-split-reviewer` 这样的条目，
// 点进去又没有像样的正文——它们是某个会话的执行面，不是用户要打开的对话。
//
// 修复前的折中是"把派生会话归到父会话所在的项目格"（SessionDerivedProjectPort）：
// 条目仍在列表里，只是不落进「未关联会话」。用户否掉了这条折中。判据也从"父会话的
// 绑定"改成"会话号形态"（derived.go 的 IsDerivedSessionID），因为绑定答不上
// "父会话自己没绑定"的情形——而那正是未关联格攒行的来源。
//
// 下面三条用例分开钉：**默认格**、**项目格**、**反向不误伤**。

// derivedRowsSessions 是"按项目格给行"的目录桩（只看目录可见性，不涉读写键）。
type derivedRowsSessions struct {
	*forkTestSessions
	rows map[string][]model.SessionInfo
}

func (s *derivedRowsSessions) SessionsOf(projectID string) []model.SessionInfo {
	return s.rows[projectID]
}

// TestCatalogHidesDerivedSessionsInDefaultProject 钉住默认项目格（未关联）：
// Work Item 会话与角色会话都不得出现在目录行里，而真正的未关联任务会话必须留着。
func TestCatalogHidesDerivedSessionsInDefaultProject(t *testing.T) {
	const (
		mainID     = "seelex-1793262989261148100-2"
		workItemID = mainID + "-seelex-selfcheck-surveyor-wi-i2"
		roleID     = mainID + "-feed-split-reviewer"
		unboundID  = "sess_1793207483436806600"
	)
	port := &derivedRowsSessions{
		forkTestSessions: &forkTestSessions{},
		rows: map[string][]model.SessionInfo{
			"": {
				{ID: workItemID, Name: "selfcheck surveyor"},
				{ID: roleID, Name: "feed split reviewer"},
				{ID: unboundID, Name: "真正未关联的任务会话"},
			},
		},
	}
	coordinator := newCatalogProbeCoordinator(t, port)

	rows, discovered := coordinator.sessionCatalogProject(port, "")
	if len(rows) != 1 || rows[0].ID != unboundID {
		t.Fatalf("默认项目目录行 = %+v, want 只有未关联的任务会话（派生会话不得占行）", rows)
	}
	for _, hidden := range []string{workItemID, roleID} {
		if got, ok := discovered[hidden]; ok {
			t.Fatalf("派生会话 %q 仍被登记进目录归属 %q（行都不该有，归属更不该有）", hidden, got)
		}
	}
	if got := discovered[unboundID]; got != "" {
		t.Fatalf("真正未关联的会话被硬塞了归属 %q（不得放宽旧口径）", got)
	}
}

// TestCatalogHidesDerivedSessionsInProjectScope 钉住项目格：落在项目格里的派生行
// 同样不出现（判据与归档过滤同处，不因格而异）。
func TestCatalogHidesDerivedSessionsInProjectScope(t *testing.T) {
	const (
		projectID  = "project-A"
		mainID     = "seelex-1793262989261148100-2"
		workItemID = mainID + "-team-exec-wi-wi-a"
	)
	port := &derivedRowsSessions{
		forkTestSessions: &forkTestSessions{},
		rows: map[string][]model.SessionInfo{
			projectID: {{ID: mainID, Name: "主会话"}, {ID: workItemID, Name: "teammate"}},
		},
	}
	coordinator := newCatalogProbeCoordinator(t, port)

	rows, discovered := coordinator.sessionCatalogProject(port, projectID)
	if len(rows) != 1 || rows[0].ID != mainID {
		t.Fatalf("项目格目录行 = %+v, want 只有主会话", rows)
	}
	if got := discovered[mainID]; got != projectID {
		t.Fatalf("主会话归属 = %q, want %q", got, projectID)
	}
	if _, ok := discovered[workItemID]; ok {
		t.Fatal("项目格里的派生会话仍被登记进目录归属")
	}
}

// TestCatalogKeepsRootShapedSessions 是反向判据：两种**根**会话号形态都不得被当成
// 派生会话滤掉——误伤的代价是用户的门户列表少一行，比多一行严重得多。
func TestCatalogKeepsRootShapedSessions(t *testing.T) {
	port := &derivedRowsSessions{
		forkTestSessions: &forkTestSessions{},
		rows: map[string][]model.SessionInfo{
			"": {
				{ID: "seelex-1793262989261148100-2", Name: "连字符根"},
				{ID: "sched_1793319600054631700_1", Name: "定时任务会话"},
				{ID: "fork_1793207483436806600_1", Name: "fork 出来的子会话"},
				{ID: "sess_1793207483436806600", Name: "后台会话"},
			},
		},
	}
	coordinator := newCatalogProbeCoordinator(t, port)

	rows, _ := coordinator.sessionCatalogProject(port, "")
	if len(rows) != 4 {
		t.Fatalf("根会话被误滤：目录行 = %+v, want 4 行", rows)
	}
}
