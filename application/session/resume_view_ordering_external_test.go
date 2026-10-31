package session_test

// resume_view_ordering_external_test.go — **视图归属的并发验证**（设计契约）。
//
// 命题：两个会话被**同时**请求切换时，最终视图必须等于**最后请求**的那个会话。
//
// 背景（这条用例第一版是红的，正是它逼出了 CAS 设计）：
// 过渡锁按会话 keyed 之后（`PerSessionExecution() == true` 的形状），A 的挂载慢、
// B 后请求却先完成，若实现只靠"最后写入者获胜"，视图会停在 A —— 用户点了 B，屏幕
// 却是 A。修法是**视图面串行 + 全局序号 CAS**：
//   - `Resume` 在放掉过渡锁之前领一个**全局**视图序号（`viewEpoch`，单调）；
//   - 挂载段的提交与发布都比一次"我这个号还是不是最新的"，不是就**不许动视图**。
//
// 本用例把这两条契约钉住：`MarkViewIntent` 必须返回递增序号、`HotAttach` 必须拿着
// 序号做 CAS。真正的 CAS 实现在 `attach.go`（提交段）+ `attach_host.go`（发布段）
// 与 `viewstate.LatestViewIntentLocked`，由构建与既有用例守护；这里守护的是
// **编排层不许把序号弄丢或弄假**（丢了 CAS 就永远无从判断）。

import (
	"sync"
	"testing"
	"time"

	applicationsession "github.com/RedHuang-0622/seelex/application/session"
)

func TestConcurrentSwitchKeepsLastRequestedView(t *testing.T) {
	var mu sync.Mutex
	view := ""          // 被写入的"视图"
	latest := uint64(0) // 全局视图序号（对应生产里的 viewEpoch）
	locks := map[string]*sync.Mutex{}
	aEntered := make(chan struct{})
	releaseA := make(chan struct{})

	deps := applicationsession.ResumeDeps{
		// 按会话一把锁 —— PerSessionExecution()==true 的形状。
		TransitionForSession: func(sessionID string) sync.Locker {
			mu.Lock()
			defer mu.Unlock()
			if locks[sessionID] == nil {
				locks[sessionID] = &sync.Mutex{}
			}
			return locks[sessionID]
		},
		Snapshot: func(string) applicationsession.ResumeState {
			return applicationsession.ResumeState{Hot: true}
		},
		// 领号：全局单调（生产里是 viewstate.Coordinator.nextViewEpochLocked）。
		MarkViewIntent: func(string) uint64 {
			mu.Lock()
			defer mu.Unlock()
			latest++
			return latest
		},
		PointViewAtRestoringShell: func(string) bool { return false },
		// 挂载：提交段按序号做 CAS（生产里是 Attach 的 ViewIsLatestLocked）。
		HotAttach: func(sessionID string, epoch uint64) error {
			if sessionID == "A" {
				close(aEntered)
				<-releaseA // A 的挂载被拖慢
			}
			mu.Lock()
			defer mu.Unlock()
			if epoch == 0 {
				t.Errorf("HotAttach(%s) 收到序号 0：CAS 无从判断，等于永远挂不上", sessionID)
				return nil
			}
			if epoch != latest {
				// 已被更新的请求接管：**不许动视图**（内容留在驻留层，交给 LRU/运行态规则）。
				return nil
			}
			view = sessionID
			return nil
		},
	}

	application := applicationsession.NewResume(deps)

	// ① 先请求 A（会卡在 HotAttach，持有序号 1）。
	aDone := make(chan error, 1)
	go func() { aDone <- application.Resume("A") }()
	<-aEntered

	// ② 紧接着请求 B（序号 2，按会话的锁不挡它），B 先落笔。
	if err := application.Resume("B"); err != nil {
		t.Fatalf("Resume(B): %v", err)
	}
	mu.Lock()
	afterB := view
	mu.Unlock()
	if afterB != "B" {
		t.Fatalf("B 完成后视图应指向 B，实际 %q", afterB)
	}

	// ③ A 这时才完成。用户最后一次请求的是 B —— 视图必须仍然是 B。
	close(releaseA)
	select {
	case err := <-aDone:
		if err != nil {
			t.Fatalf("Resume(A): %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Resume(A) 没有收尾")
	}

	mu.Lock()
	final := view
	mu.Unlock()
	if final != "B" {
		t.Fatalf("视图归属被倒灌：最后一次请求的是 B，最终视图却是 %q", final)
	}
}
