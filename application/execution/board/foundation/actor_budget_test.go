package foundation

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
	internalactor "github.com/RedHuang-0622/seelex/internal/actor"
)

// TestActorSnapshotTimesOutOnFullMailbox 钉住看板 actor 的入队预算：
// actor 卡在一条慢命令、邮箱已满时，Snapshot 必须在 ctx 预算附近返回
// "忙，可重试"，而不是无限期挂在阻塞 Send 上（旧实现会挂着整个收件循环）。
func TestActorSnapshotTimesOutOnFullMailbox(t *testing.T) {
	blocked := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	inner := internalactor.New(func(command[testFact]) {
		once.Do(func() { close(started) })
		<-blocked
	}, internalactor.WithCap(1))
	board := &Actor[testFact]{
		actor: inner,
		state: State{SessionID: "s-busy", Board: model.BoardTodo},
		seen:  make(map[string]struct{}),
	}
	defer func() {
		close(blocked)
		inner.Close()
		inner.Wait()
	}()

	if !inner.TrySend(command[testFact]{reply: make(chan result, 1)}) {
		t.Fatal("无法投递占住 handler 的命令")
	}
	<-started
	if !inner.TrySend(command[testFact]{reply: make(chan result, 1)}) {
		t.Fatal("无法填满仅剩的邮箱容量")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := board.Snapshot(ctx)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("邮箱满时 Snapshot 应返回错误，不能假成功")
		}
		if !strings.Contains(err.Error(), "忙") {
			t.Fatalf("错误应说明可重试（忙），实际 %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("Snapshot 挂在阻塞 Send 上（入队预算未生效）")
	}
}
