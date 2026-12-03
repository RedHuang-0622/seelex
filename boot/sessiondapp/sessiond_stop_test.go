package sessiondapp

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// blockingTurn 是一个"跑起来直到 ctx 取消"的回合执行器（宿主暂停用例的最小替身）。
type blockingTurn struct {
	started chan struct{}
	once    sync.Once
}

func (turn *blockingTurn) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	turn.once.Do(func() { close(turn.started) })
	<-ctx.Done()
	return ctx.Err()
}

// TestHostStopWritesPausedBeforeInterruptingTurn 钉住宿主停止面的顺序与残留：
//
//  1. host.interrupt 先调应用层停止面（队列两阶段 + 暂停位），拿到暂停结论；
//  2. 再取消本轮 ctx；
//  3. 暂停是可读事实（Paused()），不是"没在跑"的推断；
//  4. 新回合被受理时清暂停位（用户显式动作 = 恢复），暂停不会自己回来。
func TestHostStopWritesPausedBeforeInterruptingTurn(t *testing.T) {
	turn := &blockingTurn{started: make(chan struct{})}
	stopCalls := 0
	var stoppedBeforeCancel bool
	var host *SessiondHost
	host = &SessiondHost{
		opts: HostOptions{
			SessionID: "sess-stop", Out: io.Discard, ErrOut: io.Discard,
			Now:  func() time.Time { return time.Now().UTC() },
			Turn: turn,
			StopTurn: func(sessionID string, clearQueue bool) bool {
				stopCalls++
				stoppedBeforeCancel = host.cancel != nil && !host.Paused()
				return true
			},
		},
		upid: contracthub.UPID{SessionID: "sess-stop"},
		// 本用例只钉停止面的顺序与暂停位，不拉传输：把租约标成失效，事件发布
		// 走既有短路（不碰 nil 的板连接）。
		stale: true,
	}

	done, accepted := host.beginTurn(contracthub.HostDeliverParams{
		TurnID: "turn-1", Input: contracthub.HostInput{Text: "跑起来"},
	})
	if !accepted {
		t.Fatal("首轮没有被受理")
	}
	select {
	case <-turn.started:
	case <-time.After(time.Second):
		t.Fatal("首轮没有起步")
	}

	host.interrupt("turn-1", false)

	if stopCalls != 1 || !stoppedBeforeCancel {
		t.Fatalf("停止面调用 = %d（须在本轮仍运行时调用，pause 位先写）", stopCalls)
	}
	if !host.Paused() {
		t.Fatal("停止后宿主必须处于暂停态")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("停止后本轮没有收口")
	}

	// 显式新回合 = 恢复：暂停位清掉（暂停不会自己回来）。
	next, accepted := host.beginTurn(contracthub.HostDeliverParams{
		TurnID: "turn-2", Input: contracthub.HostInput{Text: "继续"},
	})
	if !accepted {
		t.Fatal("暂停后收到新回合应被受理")
	}
	if host.Paused() {
		t.Fatal("新回合受理后暂停位必须清掉")
	}
	host.interrupt("turn-2", true)
	<-next
}
