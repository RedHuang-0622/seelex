package store

import "testing"

// 未关联会话的来源（2026-10-30 现场）：
//
// GUI 数据根的默认项目格（project-e3b0c44298fc1c14 = hash("无项目")）里躺着
// 十几条会话目录，ID 形如
//
//	seelex-1793262989261148100-2-seelex-selfcheck-surveyor-wi-i2
//	seelex-1793291959308292600-9-goal-pause-continue-frontend-wi-wi-frontend
//	seelex-1793367894421703700-2-feed-split-reviewer
//
// 它们是 teammate 的「一个 Work Item 一个 Session」
// （teamwork.WorkItemSessionID = derive(main, team, role) + "-wi-" + item）与
// 角色会话（`<main>-<team>-<role>`）。主会话本身绑定在项目里，但这些派生会话
// **从未被 workspace.Repo 绑定**；落盘时它的历史适配器按 Router 活跃写作用域取值
// （视图切到草稿/别的会话时 = 空项目），于是数据写进默认项目格。
//
// 判据的收敛（2026-10-30，用户裁决）：
//  1. **目录可见性**——派生会话根本不进左侧列表，判据是会话号形态
//     （kernel/session 的 IsDerivedSessionID）。本包此前那条"目录归属跟随父会话"
//     （store/session.DerivedOwner + internal/host 的 ResolveDerivedProject）已整条
//     退场：它答不上"父会话自己没绑定"，而那正是未关联格攒行的来源。
//  2. **读写键**——仍旧**不跟随**父会话（ResolveProjectForSession 保持原语义），
//     否则会指向一个没有这份数据的项目（R3 键漂移的同一族错误）。
//
// 下面这条用例钉的是第 2 条：目录怎么显示是投影的事，键怎么解析是数据的事，
// 两者不许互相牵连。

// TestResolveProjectForSessionIgnoresDerivedParent 钉住两条判据的边界：读写键
// 解析**不得**跟随父会话。派生会话的数据可能就在默认项目格，把它指到父项目
// 会让 Load/Save/Delete 打在一个没有这份数据的键上（读不到、删错、manifest
// 错键）。要改这条判据之前，先读 R3 键漂移那组回归。
func TestResolveProjectForSessionIgnoresDerivedParent(t *testing.T) {
	router := newSessionGranularRouter(t)
	store := NewSessionGranularStore(router)
	store.SetProjectSource(func() []string { return []string{"project-A"} })

	const mainID = "seelex-1793262989261148100-2"
	const projectID = "project-A"
	store.SetWorkspaceResolver(func(sessionID string) string {
		if sessionID == mainID {
			return projectID
		}
		return ""
	})
	router.SetWorkspace(projectID)
	if err := store.SaveCommit(projectID, mainID, Commit{
		Events: []Event{{Seq: 1, Role: "user", Content: "main", MessageID: "main-1"}},
	}); err != nil {
		t.Fatalf("save main: %v", err)
	}
	const workItemID = mainID + "-team-exec-wi-wi-a"
	if err := store.EnsureIndexed("", workItemID); err != nil {
		t.Fatalf("ensure indexed: %v", err)
	}

	if got := store.ResolveProjectForSession(workItemID); got != "" {
		t.Fatalf("派生会话的读写键 = %q, want 空（数据在默认项目格；跟随父项目会打错键）", got)
	}
}
