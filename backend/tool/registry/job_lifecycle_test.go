package registry

import (
	"sync"
	"testing"
	"time"
)

// 本文件是作业生命周期上报口的判据（wi-p4-busy-durable）。
//
// 为什么要有这条判据：控制板上的 `background_jobs` 之前只有 10s 一次的心跳快照，
// **短于一个心跳周期的作业在板上完全看不见**。修法是把作业的起/止变成事实（经
// host.append 落盘、再推），这里的判据是它的源头：登记表必须在**起跑**与**收口**
// 各产生一次通知，且顺序正确、不重不漏。

// jobRecorder 收作业生命周期通知（并发安全：上报可能来自不同执行体 goroutine）。
type jobRecorder struct {
	mu     sync.Mutex
	events []JobEvent
}

func (r *jobRecorder) observe(event JobEvent) {
	r.mu.Lock()
	r.events = append(r.events, event)
	r.mu.Unlock()
}

func (r *jobRecorder) snapshot() []JobEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]JobEvent, len(r.events))
	copy(out, r.events)
	return out
}

// TestJobLifecycleObserverReportsStartAndFinish —— 起/止各一次，且带着归属与标题。
func TestJobLifecycleObserverReportsStartAndFinish(t *testing.T) {
	router := asyncTestRouter(t, true)
	recorder := &jobRecorder{}
	router.SetJobObserver(recorder.observe)
	root := t.TempDir()
	ctx := asyncTestCtx(root, "sess-lifecycle")

	payload := dispatchForTest(t, router, ctx, "sleep 30")
	if payload.Handle == "" {
		t.Fatalf("派发没拿到句柄: %+v", payload)
	}
	// 起跑事实必须**立刻**产生（不等任何心跳）。
	started := recorder.snapshot()
	if len(started) != 1 || !started[0].Running {
		t.Fatalf("派发后没有起跑通知: %+v", started)
	}
	if started[0].Handle != payload.Handle || started[0].SessionID != "sess-lifecycle" {
		t.Fatalf("起跑通知的归属不对: %+v", started[0])
	}
	if started[0].Title == "" || started[0].Kind == "" {
		t.Fatalf("起跑通知缺标题/类别（读面说不清它在干什么）: %+v", started[0])
	}
	// 在跑的作业要能被补报读出来（宿主重连后补报用）。
	running := router.RunningJobsFor("sess-lifecycle")
	if len(running) != 1 || running[0].Handle != payload.Handle {
		t.Fatalf("RunningJobsFor 没读出在跑作业: %+v", running)
	}

	// 收口：先杀掉执行体，再等终态（终态只由执行体判定）。
	if _, err := manageForTest(t, router, ctx, "kill", payload.Handle); err != nil {
		t.Fatalf("kill %s: %v", payload.Handle, err)
	}
	waitAsyncTerminalForTest(t, router, payload.Handle)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(recorder.snapshot()) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	events := recorder.snapshot()
	if len(events) != 2 {
		t.Fatalf("期望起/止两条通知，实得 %d: %+v", len(events), events)
	}
	// 顺序：第 0 条是起跑（Running=true），第 1 条是收口（false）。
	if !events[0].Running || events[1].Running {
		t.Fatalf("起/止顺序错了: %+v", events)
	}
	if events[1].Handle != payload.Handle {
		t.Fatalf("收口通知的句柄不对: %+v", events[1])
	}
	if after := router.RunningJobsFor("sess-lifecycle"); len(after) != 0 {
		t.Fatalf("收口后仍报在跑: %+v", after)
	}
}

// TestJobLifecycleObserverAbsentIsNoOp —— 未注册观察者时这条路径不得 panic
// （装配层可以在没有 hub 的场景下不接上报口）。
func TestJobLifecycleObserverAbsentIsNoOp(t *testing.T) {
	router := asyncTestRouter(t, true)
	root := t.TempDir()
	ctx := asyncTestCtx(root, "sess-no-observer")
	payload := dispatchForTest(t, router, ctx, "sleep 30")
	if _, err := manageForTest(t, router, ctx, "kill", payload.Handle); err != nil {
		t.Fatalf("kill: %v", err)
	}
	waitAsyncTerminalForTest(t, router, payload.Handle)
}
