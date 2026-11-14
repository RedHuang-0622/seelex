package worktree

// worktree_adopt_schedule_test.go — 钉住「团队现场认领不占会话切换线程」：
// 认领要起 git 子进程（worktree list / rev-parse / merge-base），以前直接挂在
// RestoreSubagentAnchors 里，和 Prune 一起把一次热切换拖到秒级。现在
// ScheduleAdopt 立刻返回，git 留给后台；调用方只等调度。

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// TestScheduleAdoptRunsOffTheCallerPath：调用方（会话挂载）不等 git，后台最终认领在册。
func TestScheduleAdoptRunsOffTheCallerPath(t *testing.T) {
	root := reproGitRepo(t)
	const nodeID = "exec-wi-async"
	before := sceneManager(root)
	wt := before.BeginNamed(nodeID)
	if wt == nil {
		t.Fatal("真实 git 仓库里应能建出现场")
	}

	restarted := sceneManager(root)
	defer restarted.Close()
	if restarted.RegisteredCount() != 0 {
		t.Fatal("前置条件：重启后的注册表必须是空的")
	}

	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var once sync.Once
	restarted.git = func(dir string, args ...string) (string, error) {
		if strings.HasPrefix(strings.Join(args, " "), "worktree list") {
			once.Do(func() { started <- struct{}{} })
			<-release // 把后台卡在 git 上：同步实现会在这里被抓住
		}
		return GitRunner(dir, args...)
	}

	begin := time.Now()
	restarted.ScheduleAdopt("", []string{nodeID})
	if elapsed := time.Since(begin); elapsed > 100*time.Millisecond {
		t.Fatalf("ScheduleAdopt 必须立刻返回（git 留给后台），实际等了 %s", elapsed)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("后台认领没有跑起来：排上队却没人消费")
	}
	close(release)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := restarted.Info(nodeID); ok {
			if !worktreePathEqual(info.Path, wt.Path) {
				t.Fatalf("后台认领路径漂了：got %q want %q", info.Path, wt.Path)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("后台认领没有在超时内把现场登记进册")
}

// TestScheduleAdoptPreClaimsBeforePrune：调度时先把路径放进创建窗口护栏，
// 即使后台回收先跑也不会把尚未认领的现场当孤儿删掉。这里直接验证护栏集合。
func TestScheduleAdoptPreClaimsBeforePrune(t *testing.T) {
	root := reproGitRepo(t)
	const nodeID = "exec-wi-pending"
	before := sceneManager(root)
	wt := before.BeginNamed(nodeID)
	if wt == nil {
		t.Fatal("真实 git 仓库里应能建出现场")
	}

	restarted := sceneManager(root)
	defer restarted.Close()

	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var once sync.Once
	restarted.git = func(dir string, args ...string) (string, error) {
		if strings.HasPrefix(strings.Join(args, " "), "worktree list") {
			once.Do(func() { started <- struct{}{} })
			<-release
		}
		return GitRunner(dir, args...)
	}
	restarted.ScheduleAdopt("", []string{nodeID})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("后台认领没有跑起来")
	}
	if !restarted.sceneBeingCreated(wt.Path) {
		t.Fatalf("认领期间现场必须在创建窗口护栏里（Prune 才不会被当孤儿）：%s", wt.Path)
	}
	close(release)
}
