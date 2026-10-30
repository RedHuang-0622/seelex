package worktree

// worktree_prune_schedule_test.go — 钉住「残留回收不占切换线程」这一条的三个必要条件：
//
//  1. SchedulePrune **立刻返回**（git 在后台跑）——它曾经同步挂在会话热挂载路径上，
//     实测一次热切换 95%+ 的时间花在这里（均值 656.8ms → 修复后 15.8ms）；
//  2. 节流窗口内不再排队（切十次会话只产生一次回收）；
//  3. 正在创建（`worktree add` 已发起、尚未在册）的现场**不是孤儿**——后台回收与并发
//     建现场撞上时不许把它删掉。

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestSchedulePruneRunsOffTheCallerPath 钉住第 1 条：调用方（会话切换）不等 git。
func TestSchedulePruneRunsOffTheCallerPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "repo")
	mgr, _ := newTestWorktreeManager(root)
	defer mgr.Close()

	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var once sync.Once
	mgr.git = func(dir string, args ...string) (string, error) {
		if strings.HasPrefix(strings.Join(args, " "), "worktree list") {
			once.Do(func() { started <- struct{}{} })
			<-release // 把后台卡在 git 上：同步实现会在这里被抓住
			return "", nil
		}
		return "", nil
	}

	begin := time.Now()
	mgr.SchedulePrune()
	if elapsed := time.Since(begin); elapsed > 100*time.Millisecond {
		t.Fatalf("SchedulePrune 必须立刻返回（git 留给后台），实际等了 %s", elapsed)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("后台回收没有跑起来：排上队却没人消费")
	}
	close(release)
}

// TestSchedulePruneThrottlesWithinInterval 钉住第 2 条：节流窗口内既不排队也不碰 git。
func TestSchedulePruneThrottlesWithinInterval(t *testing.T) {
	root := filepath.Join(t.TempDir(), "repo")
	mgr, fake := newTestWorktreeManager(root)
	defer mgr.Close()

	mgr.pruneMu.Lock()
	mgr.pruneLast = time.Now() // 假装刚回收过
	mgr.pruneMu.Unlock()

	before := len(fake.snapshot())
	for i := 0; i < 10; i++ {
		mgr.SchedulePrune()
	}
	if queued := len(mgr.pruneCh); queued != 0 {
		t.Fatalf("节流窗口内不得排队，实际通道里有 %d 个待办", queued)
	}
	time.Sleep(50 * time.Millisecond)
	if after := len(fake.snapshot()); after != before {
		t.Fatalf("节流窗口内不得真的跑 git：调用数 %d → %d（%v）", before, after, fake.snapshot())
	}
}

// TestPruneSkipsSceneBeingCreated 钉住第 3 条：创建窗口里的现场不是孤儿。
//
// 窗口内的现场「干净 + 不在册」——孤儿的两条判据都会命中，所以护栏必须在 pathDirty
// 之前生效（本用例的 fake git 对 status 返回干净，正好是会被误删的那一档）。
func TestPruneSkipsSceneBeingCreated(t *testing.T) {
	root := filepath.Join(t.TempDir(), "repo")
	creating := filepath.Join(filepath.Dir(root), "repo-seelex-creating")
	mgr, _ := newTestWorktreeManager(root)
	defer mgr.Close()

	var mu sync.Mutex
	var removed []string
	mgr.git = func(dir string, args ...string) (string, error) {
		key := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(key, "worktree list"):
			return strings.Join([]string{
				"worktree " + creating, "branch refs/heads/seelex/creating", "",
				"worktree " + root, "branch refs/heads/main", "",
			}, "\n"), nil
		case strings.HasPrefix(key, "status --porcelain"):
			return "", nil // 干净：正是会被当孤儿删掉的那一档
		case strings.HasPrefix(key, "worktree remove"):
			mu.Lock()
			removed = append(removed, args[len(args)-1])
			mu.Unlock()
			return "", nil
		}
		return "", nil
	}

	// 建现场的人此刻正在 `worktree add` 与 register 之间。
	finishCreation := mgr.claimSceneCreation(creating)
	defer finishCreation()

	result, err := mgr.Prune()
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	mu.Lock()
	deleted := append([]string(nil), removed...)
	mu.Unlock()
	for _, path := range deleted {
		if path == creating {
			t.Fatalf("正在创建的现场被当孤儿删了：Removed=%v", deleted)
		}
	}
	for _, path := range result.Removed {
		if path == creating {
			t.Fatalf("正在创建的现场不得进 Removed：%v", result.Removed)
		}
	}

	// 创建结束（在册）之后照旧不是孤儿；创建窗口放掉但**没有**在册时才该被回收——
	// 这一条保证护栏不是"永远跳过"。
	finishCreation()
	if result, err := mgr.Prune(); err != nil {
		t.Fatalf("Prune: %v", err)
	} else if len(result.Removed) != 1 || result.Removed[0] != creating {
		t.Fatalf("创建窗口结束、又不在册的现场应当被回收：Removed=%v", result.Removed)
	}
}
