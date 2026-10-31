package worktree

// worktree_scene_per_session_test.go — 钉住「每个会话一块自己的工作台」：
//
//  1. 现场落在**它自己会话的根**下（不是进程默认根）；
//  2. 现场登记记下归属会话 / 所在根 / 合回目标（merge back 的地基）；
//  3. **Prune 逐根回收**：另一个会话根下的孤儿必须被回收（证明那个根真的被扫了），
//     而在册现场一根不碰。
//
// 第 3 条的正反两面都要断言，否则「只扫了进程根」会让用例假绿——那边根本没扫，
// 当然什么都没删。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// perSessionManager 造一个"两个会话两个根"的管理器：会话 sess-b 用自己的根，
// 其余（含进程默认）用 rootA。
func perSessionManager(rootA, rootB string) *WorktreeManager {
	mgr := NewWorktreeManager(WorktreeManagerDeps{
		Root: func() string { return rootA },
		RootFor: func(sessionKey string) string {
			if sessionKey == "sess-b" {
				return rootB
			}
			return rootA
		},
		KnownRoots: func() []string { return []string{rootA, rootB} },
	})
	mgr.git = GitRunner
	return mgr
}

// TestSceneLandsUnderItsOwnSessionRoot 钉住第 1、2 条：两块现场各落各根。
func TestSceneLandsUnderItsOwnSessionRoot(t *testing.T) {
	rootA := reproGitRepo(t)
	rootB := reproGitRepo(t)
	if filepath.Clean(rootA) == filepath.Clean(rootB) {
		t.Fatal("前置：两个会话根必须是不同目录")
	}
	mgr := perSessionManager(rootA, rootB)
	defer mgr.Close()

	wtA, err := mgr.BeginScene(SceneRequest{NodeID: "wi-a"})
	if err != nil {
		t.Fatalf("BeginScene(默认根): %v", err)
	}
	wtB, err := mgr.BeginScene(SceneRequest{
		NodeID:          "wi-b",
		SessionKey:      "sess-b",
		MergeTargetRoot: rootA,
	})
	if err != nil {
		t.Fatalf("BeginScene(sess-b): %v", err)
	}

	// ① 路径：各自落在自己根的兄弟目录里（命名规则不变：<repoBase>-seelex-<nodeID>）。
	wantA := filepath.Join(filepath.Dir(rootA), filepath.Base(rootA)+"-seelex-wi-a")
	if !worktreePathEqual(wtA.Path, wantA) {
		t.Fatalf("默认根现场路径 = %q，want %q", wtA.Path, wantA)
	}
	wantB := filepath.Join(filepath.Dir(rootB), filepath.Base(rootB)+"-seelex-wi-b")
	if !worktreePathEqual(wtB.Path, wantB) {
		t.Fatalf("会话现场必须落在自己的根下：got %q want %q", wtB.Path, wantB)
	}
	if _, err := os.Stat(wtB.Path); err != nil {
		t.Fatalf("会话现场目录应存在：%v", err)
	}

	// ② 登记：归属会话、所在根、合回目标。
	if wtA.SessionKey != "" {
		t.Fatalf("未声会话键的现场 SessionKey 应为空，got %q", wtA.SessionKey)
	}
	if !worktreePathEqual(wtA.Root, rootA) {
		t.Fatalf("默认根现场的 Root = %q，want %q", wtA.Root, rootA)
	}
	if wtA.MergeTargetRoot != wtA.Root {
		t.Fatalf("缺省合回目标应回落自身根：MergeTargetRoot=%q Root=%q", wtA.MergeTargetRoot, wtA.Root)
	}
	if wtB.SessionKey != "sess-b" {
		t.Fatalf("现场必须记下归属会话：got %q", wtB.SessionKey)
	}
	if !worktreePathEqual(wtB.Root, rootB) {
		t.Fatalf("会话现场的 Root = %q，want %q", wtB.Root, rootB)
	}
	if !worktreePathEqual(wtB.MergeTargetRoot, rootA) {
		t.Fatalf("显式合回目标必须被保留：got %q want %q", wtB.MergeTargetRoot, rootA)
	}

	// ③ 两个根下各自的 worktree 清单里都只看到自己那一块（没有串根）。
	listA, err := GitRunner(rootA, "worktree", "list", "--porcelain")
	if err != nil {
		t.Fatalf("list A: %v", err)
	}
	if strings.Contains(listA, wtB.Path) {
		t.Fatalf("根 A 的清单里不该出现会话 B 的现场：\n%s", listA)
	}
	listB, err := GitRunner(rootB, "worktree", "list", "--porcelain")
	if err != nil {
		t.Fatalf("list B: %v", err)
	}
	if strings.Contains(listB, wtA.Path) {
		t.Fatalf("根 B 的清单里不该出现默认根的现场：\n%s", listB)
	}
}

// TestPruneCoversEverySessionRoot 钉住第 3 条：逐根回收，正反两面都断言。
func TestPruneCoversEverySessionRoot(t *testing.T) {
	rootA := reproGitRepo(t)
	rootB := reproGitRepo(t)
	mgr := perSessionManager(rootA, rootB)
	defer mgr.Close()

	// 在册：会话 B 的现场（不许被回收）。
	live, err := mgr.BeginScene(SceneRequest{NodeID: "wi-live", SessionKey: "sess-b"})
	if err != nil {
		t.Fatalf("BeginScene(wi-live): %v", err)
	}
	// 孤儿：手工在**根 B** 里建一块干净现场，且不进注册表。
	orphan := filepath.Join(filepath.Dir(rootB), filepath.Base(rootB)+"-seelex-wi-orphan")
	if _, err := GitRunner(rootB, "worktree", "add", "-b", "seelex/wi-orphan", orphan, "HEAD"); err != nil {
		t.Fatalf("造孤儿现场: %v", err)
	}
	if _, err := os.Stat(orphan); err != nil {
		t.Fatalf("前置：孤儿目录应存在：%v", err)
	}

	result, err := mgr.Prune()
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}

	// 正面：根 B 的孤儿被回收（证明**根 B 真的被扫了**，不是只扫进程根）。
	removedOrphan := false
	for _, path := range result.Removed {
		if worktreePathEqual(path, orphan) {
			removedOrphan = true
		}
	}
	if !removedOrphan {
		t.Fatalf("会话根下的孤儿必须被回收（说明 Prune 漏扫了该根）：Removed=%v Kept=%v",
			result.Removed, result.Kept)
	}
	if _, err := os.Stat(orphan); err == nil {
		t.Fatalf("孤儿目录应已删除：%s", orphan)
	}

	// 反面：在册现场一根不碰。
	for _, path := range result.Removed {
		if worktreePathEqual(path, live.Path) {
			t.Fatalf("在册现场被当孤儿删了：%v", result.Removed)
		}
	}
	if _, err := os.Stat(live.Path); err != nil {
		t.Fatalf("在册现场目录必须保留：%v", err)
	}
}
