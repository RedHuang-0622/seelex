package table

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestAsyncConsumerDispatchesSignalsAndStops(t *testing.T) {
	asyncEvents := make(chan struct{}, 1)
	teamworkEvents := make(chan struct{}, 1)
	stop := make(chan struct{})
	refreshed := make(chan struct{}, 1)
	var asyncCalls atomic.Int32
	var teamworkCalls atomic.Int32

	consumer := NewAsyncConsumer(AsyncConsumerDeps{
		AsyncEvents:    asyncEvents,
		TeamworkEvents: teamworkEvents,
		Stop:           stop,
		Refresh: func() {
			refreshed <- struct{}{}
		},
		TriggerAsync: func(map[string]struct{}) int {
			asyncCalls.Add(1)
			return 0
		},
		TriggerTeamwork: func(map[string]struct{}) int {
			teamworkCalls.Add(1)
			return 0
		},
	})
	done := make(chan struct{})
	go func() {
		consumer.Run()
		close(done)
	}()

	asyncEvents <- struct{}{}
	select {
	case <-refreshed:
	case <-time.After(time.Second):
		t.Fatal("async signal did not refresh the worktable")
	}
	if asyncCalls.Load() != 1 {
		t.Fatalf("async trigger calls = %d", asyncCalls.Load())
	}

	teamworkEvents <- struct{}{}
	deadline := time.After(time.Second)
	for teamworkCalls.Load() != 1 {
		select {
		case <-deadline:
			t.Fatalf("teamwork trigger calls = %d", teamworkCalls.Load())
		default:
			time.Sleep(time.Millisecond)
		}
	}

	close(stop)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("consumer did not stop")
	}
}

func TestAsyncConsumerRetriesPendingCompletions(t *testing.T) {
	asyncEvents := make(chan struct{}, 1)
	stop := make(chan struct{})
	var calls atomic.Int32
	consumer := NewAsyncConsumer(AsyncConsumerDeps{
		AsyncEvents: asyncEvents,
		Stop:        stop,
		Refresh:     func() {},
		TriggerAsync: func(map[string]struct{}) int {
			if calls.Add(1) == 1 {
				return 1
			}
			return 0
		},
		RetryDelay: 5 * time.Millisecond,
	})
	done := make(chan struct{})
	go func() {
		consumer.Run()
		close(done)
	}()
	asyncEvents <- struct{}{}
	deadline := time.After(time.Second)
	for calls.Load() < 2 {
		select {
		case <-deadline:
			t.Fatalf("retry calls = %d, want at least 2", calls.Load())
		default:
			time.Sleep(time.Millisecond)
		}
	}
	close(stop)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("consumer did not stop after retry")
	}
}

func TestAsyncConsumerWithoutSignalsReturns(t *testing.T) {
	done := make(chan struct{})
	go func() {
		NewAsyncConsumer(AsyncConsumerDeps{}).Run()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("consumer without signal sources did not return")
	}
}

// TestAsyncConsumerRefreshesTeamBoardOnBoardSignal 钉住「看板该重算了」这条链：
// 团队写路径（team_* 写了计划 / teammate 收尾把工作项落成 review）发一次信号，
// consumer 必须重算运行时投影并下发 runtime.changed（RefreshTeamworkBoard）。
//
// 它同时钉住两件事：① 只接这一条信号源时 consumer 仍然会启动（Run 与 lifecycle
// 的空判据都认它）；② 这条信号**不**触发回合——"用户此刻要看见结果"不该排在
// "下一次回合"后面（会话忙时那个回合根本不会起，看板就永远停在 running）。
func TestAsyncConsumerRefreshesTeamBoardOnBoardSignal(t *testing.T) {
	boardEvents := make(chan struct{}, 1)
	stop := make(chan struct{})
	var refreshCalls atomic.Int32
	var triggerCalls atomic.Int32
	consumer := NewAsyncConsumer(AsyncConsumerDeps{
		TeamworkBoardEvents:  boardEvents,
		Stop:                 stop,
		RefreshTeamworkBoard: func() { refreshCalls.Add(1) },
		TriggerTeamwork: func(map[string]struct{}) int {
			triggerCalls.Add(1)
			return 0
		},
	})
	done := make(chan struct{})
	go func() {
		consumer.Run()
		close(done)
	}()

	boardEvents <- struct{}{}
	deadline := time.After(time.Second)
	for refreshCalls.Load() != 1 {
		select {
		case <-deadline:
			t.Fatalf("board refresh calls = %d, want 1", refreshCalls.Load())
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if got := triggerCalls.Load(); got != 0 {
		t.Fatalf("board signal must not start a completion turn, trigger calls = %d", got)
	}

	close(stop)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("consumer did not stop")
	}
}
