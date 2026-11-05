package server

// sweep_timer_test.go 是容量收敛定时触发的判据（wi-p4-gui-tray 顺带补的 P3 缺口）。
//
// 判据（对应轮次验收第 5 条）：
//  1. **零请求**场景下定时器到点仍触发扫描：除 host.register 一次之外不再有任何
//     驱动请求，定时扫描仍持续运行；
//  2. **无超时淘汰**：容量未超限时空闲宿主常驻，定时器与轮询都不写 LastActiveAt；
//  3. 轮询 session.list 既不算活动，也不会触发空闲淘汰。

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
)

// newSweepTimerHarness 装配一块"定时扫描很快 + drain 预算很短"的板子。
func newSweepTimerHarness(t *testing.T, interval, drainTimeout time.Duration) (*harness, *fakeClock) {
	t.Helper()
	clock := newFakeClock(time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC))
	arbiter := store.NewLeaseArbiter(store.NewLeaseEpochStore(t.TempDir())).WithClock(clock.Now)
	h := newHarnessWithOptions(t, Options{
		Index:         apphub.NewMemoryIndex(),
		Leases:        arbiter,
		Now:           clock.Now,
		SweepInterval: interval,
		DrainTimeout:  drainTimeout,
		Out:           &syncBuffer{},
	})
	return h, clock
}

// backdateLastActive 把某会话的"最后一次真实活动"推回 idle 之前。
func backdateLastActive(t *testing.T, index apphub.SessionIndex, sessionID string, lastActive time.Time) {
	t.Helper()
	entry, err := index.Get(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("索引 Get(%s): %v", sessionID, err)
	}
	entry.LastActiveAt = lastActive
	if err := index.Put(context.Background(), entry); err != nil {
		t.Fatalf("索引 Put(%s): %v", sessionID, err)
	}
}

// waitForSweepTicks 等到定时扫描至少跑过 want 轮（返回最终 tick 数）。
func waitForSweepTicks(server *Server, budget time.Duration, want int) int {
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if ticks := server.SweepTicks(); ticks >= want {
			return ticks
		}
		time.Sleep(10 * time.Millisecond)
	}
	return server.SweepTicks()
}

// TestSweepTimerRunsWithoutAnyRequest —— 判据 1/2。
func TestSweepTimerRunsWithoutAnyRequest(t *testing.T) {
	h, clock := newSweepTimerHarness(t, 15*time.Millisecond, 50*time.Millisecond)

	host := h.dialAndHello()
	sessionID := "session-sweep-timer"
	created := clock.Now()
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		UpdatedAt: created, LastActiveAt: created,
	})
	granted := mustRegister(t, host, hostRun(sessionID, 0, created))
	if !granted.Registered {
		t.Fatalf("宿主注册失败: %+v", granted)
	}

	lastActive := created.Add(-20 * time.Minute)
	backdateLastActive(t, h.index, sessionID, lastActive)

	// **从这里开始不再发任何请求**：收敛只能来自定时器。
	ticks := waitForSweepTicks(h.server, 5*time.Second, 2)
	if ticks < 2 {
		t.Fatal("零请求场景下定时器一次都没跑（SweepTicks=0）")
	}
	if records := h.server.Evictions(); len(records) != 0 {
		t.Fatalf("容量未超限时不得淘汰空闲宿主，实际 %+v", records)
	}
	entry, err := h.index.Get(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("索引 Get(%s): %v", sessionID, err)
	}
	if entry.State != contracthub.SessionStateActive {
		t.Fatalf("容量未超限时空闲宿主状态=%q，want active", entry.State)
	}
	if !entry.LastActiveAt.Equal(lastActive) {
		t.Fatalf("定时扫描改写了 LastActiveAt：%s → %s", lastActive, entry.LastActiveAt)
	}
	t.Logf("判据1/2：零请求下 tick=%d 次，空闲 %s 的宿主仍常驻", ticks, clock.Now().Sub(lastActive))
}

// TestSweepTimerKeepsLastActiveAtUnderPolling —— 判据 3。
func TestSweepTimerKeepsLastActiveAtUnderPolling(t *testing.T) {
	h, clock := newSweepTimerHarness(t, 15*time.Millisecond, 50*time.Millisecond)

	host := h.dialAndHello()
	poller := h.dialAndHello()
	sessionID := "session-sweep-polled"
	created := clock.Now()
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		UpdatedAt: created, LastActiveAt: created,
	})
	mustRegister(t, host, hostRun(sessionID, 0, created))

	lastActive := created.Add(-20 * time.Minute)
	backdateLastActive(t, h.index, sessionID, lastActive)

	stopPolling := make(chan struct{})
	defer close(stopPolling)
	go func() {
		params := map[string]any{}
		for {
			select {
			case <-stopPolling:
				return
			default:
			}
			frame, err := contracthub.NewRequestFrame("poll", contracthub.MethodSessionList, params)
			if err != nil {
				return
			}
			if err := poller.writer.WriteFrame(frame); err != nil {
				return
			}
			if _, err := poller.nextBlocking(); err != nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	if ticks := waitForSweepTicks(h.server, 5*time.Second, 2); ticks < 2 {
		t.Fatalf("轮询期间定时扫描没有运行（ticks=%d）", ticks)
	}
	if records := h.server.Evictions(); len(records) != 0 {
		t.Fatalf("轮询不得触发空闲淘汰，实际 %+v", records)
	}
	entry, err := h.index.Get(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("索引 Get(%s): %v", sessionID, err)
	}
	if !entry.LastActiveAt.Equal(lastActive) {
		t.Fatalf("轮询把 LastActiveAt 前移了：%s → %s", lastActive, entry.LastActiveAt)
	}
	t.Logf("判据3：轮询期间 LastActiveAt 保持 %s，宿主仍常驻", entry.LastActiveAt.Format(time.RFC3339))
}

// TestSweepTimerNegativeIntervalDisablesTicker —— 显式关闭：
// SweepInterval<0 时一轮都不跑（装配方自己驱动 sweep 的路径不许被偷偷加回来）。
func TestSweepTimerNegativeIntervalDisablesTicker(t *testing.T) {
	h, _ := newSweepTimerHarness(t, -1, 50*time.Millisecond)
	time.Sleep(60 * time.Millisecond)
	if ticks := h.server.SweepTicks(); ticks != 0 {
		t.Fatalf("SweepInterval<0 时仍然跑了 %d 轮（应当完全关闭）", ticks)
	}
}

// TestSweepTimerNeverStartsAfterClose —— 判据：**Close 先到、start 后到，不许起循环**。
//
// 这条钉的是 WaitGroup 的 Add-vs-Wait 契约。早先 Add 裸在 Serve 里、Wait 在 Close 里：
// Close 完全可能先跑（装配方刚要 serve 就被 Shutdown），此时 Wait 看到计数 0 立刻
// 返回，Add 随后才发生 —— Close 已经返回、循环却才起来继续扫（漏停；`-race` 也把
// 这对未线性化的 Add/Wait 判成竞态）。现在 Add 与 Wait 在同一把锁上线性化，且置位
// 之后 start 不再 Add，所以这个用例必须始终看到"没起来"。
//
// 为什么读 SweepLoopStarted 而不是读轮数：循环起来后第一跳之前信号已被关闭，轮数
// 照样是 0 —— 轮数根本抓不到这条缺陷。
func TestSweepTimerNeverStartsAfterClose(t *testing.T) {
	h, _ := newSweepTimerHarness(t, -1, 50*time.Millisecond)
	if err := h.server.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Close 已经跑完，现在才轮到 Serve 那条路径的 start（这里直接调，时序完全确定）。
	h.server.startSweepTimer(5 * time.Millisecond)

	if h.server.SweepLoopStarted() {
		t.Fatal("Close 返回之后仍然起了一个扫描循环：Wait 先于 Add 返回（Add-vs-Wait 误用），Shutdown 之后还会继续扫")
	}
	before := h.server.SweepTicks()
	time.Sleep(30 * time.Millisecond)
	if after := h.server.SweepTicks(); after != before {
		t.Fatalf("Close 之后还有定时扫描在跑：ticks %d → %d", before, after)
	}
}
