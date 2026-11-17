package context

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

func TestCompactionGateSerializesOneSession(t *testing.T) {
	gate := NewCompactionGate(CompactionGateDeps{Core: state.New(contract.Dependencies{})})
	if err := gate.Acquire(context.Background(), "session-a"); err != nil {
		t.Fatal(err)
	}
	acquired := make(chan error, 1)
	go func() { acquired <- gate.Acquire(context.Background(), "session-a") }()
	select {
	case err := <-acquired:
		t.Fatalf("second acquire returned before release: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	gate.Release("session-a")
	select {
	case err := <-acquired:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("second acquire did not wake")
	}
	gate.Release("session-a")
}

func TestCompactionGateAcquireHonorsContext(t *testing.T) {
	gate := NewCompactionGate(CompactionGateDeps{Core: state.New(contract.Dependencies{})})
	if err := gate.Acquire(context.Background(), "session-a"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := gate.Acquire(ctx, "session-a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want canceled", err)
	}
}

// 异步制备身份不得触发回合避让：IsCompactingLocked 只看显式压缩身份（D5 无感
// ——异步 Phase A 期间用户回合照常提交，不被 DeferAfterCompaction 挡下）。
func TestCompactionGateAsyncInvisibleToTurnDeferral(t *testing.T) {
	gate := NewCompactionGate(CompactionGateDeps{Core: state.New(contract.Dependencies{})})
	if !gate.TryAcquireAsyncCompaction("session-a") {
		t.Fatal("async try-acquire on idle gate should succeed")
	}
	gate.deps.Core.ViewMu.Lock()
	defer gate.deps.Core.ViewMu.Unlock()
	if gate.IsCompactingLocked("session-a") {
		t.Fatal("async preparing must not surface as compacting (回合避让只看显式身份)")
	}
}

// 显式压缩与异步制备互斥：显式 Acquire 等待异步释放（防双份摘要 LLM，D4）。
func TestCompactionGateExplicitWaitsForAsync(t *testing.T) {
	gate := NewCompactionGate(CompactionGateDeps{Core: state.New(contract.Dependencies{})})
	if !gate.TryAcquireAsyncCompaction("session-a") {
		t.Fatal("async try-acquire should succeed")
	}
	acquired := make(chan error, 1)
	go func() { acquired <- gate.Acquire(context.Background(), "session-a") }()
	select {
	case err := <-acquired:
		t.Fatalf("explicit acquire returned while async preparing: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	gate.ReleaseAsyncCompaction("session-a")
	select {
	case err := <-acquired:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("explicit acquire did not wake after async release")
	}
	gate.Release("session-a")
}

// 显式压缩持门期间，异步不启动（D4：拿不到 → 本次不启动）。
func TestCompactionGateAsyncTryAcquireFailsWhenExplicitBusy(t *testing.T) {
	gate := NewCompactionGate(CompactionGateDeps{Core: state.New(contract.Dependencies{})})
	if err := gate.Acquire(context.Background(), "session-a"); err != nil {
		t.Fatal(err)
	}
	if gate.TryAcquireAsyncCompaction("session-a") {
		t.Fatal("async try-acquire must fail while explicit compaction holds the gate")
	}
	gate.Release("session-a")
	if !gate.TryAcquireAsyncCompaction("session-a") {
		t.Fatal("async try-acquire should succeed after explicit release")
	}
}
