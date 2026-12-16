package test

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是判据 5（heartbeat 每 10s 一次且能续租；停心跳 30s 后过期、新宿主 epoch+1）
// 与判据 6（先 drained、再 deregister，endpoint 与租约干净释放）的用例。
//
// 时钟是**注入的假时钟**：判据要的是"30s 到期"这条语义，等真 30 秒只会让用例
// 变成慢速回归；而 TTL 常量本身仍取自 application/hub/server（宿主不抄一份）。

// fakeClock 是可推进的时钟（并发安全：hub 与宿主两个 goroutine 都会读）。
type fakeClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *fakeClock) Advance(delta time.Duration) {
	c.mu.Lock()
	c.at = c.at.Add(delta)
	c.mu.Unlock()
}

// startHostWithHeartbeat 起一个宿主并指定心跳间隔（判据 5 用短间隔以省时间）。
func (f *sessionFixture) startHostWithHeartbeat(sessionID string, turn boot.TurnRunner, interval time.Duration) *boot.SessiondHost {
	f.t.Helper()
	host, err := boot.RunHost(boot.HostOptions{
		PipePath: f.pipe, StateDir: f.stateDir, SessionID: sessionID,
		DataRoot: f.dataRoot, Turn: turn,
		Inflight:          boot.FileInflightStore{DataRoot: f.dataRoot},
		HeartbeatInterval: interval,
		Out:               io.Discard, ErrOut: io.Discard,
	})
	if err != nil {
		f.t.Fatalf("起宿主失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	f.t.Cleanup(func() { _ = host.Shutdown("测试结束") })
	return host
}

// TestSessiondHostHeartbeatRenewsLeaseAndExpiryHandsOverEpoch 是判据 5 的用例。
func TestSessiondHostHeartbeatRenewsLeaseAndExpiryHandsOverEpoch(t *testing.T) {
	clock := &fakeClock{at: time.Now().UTC()}
	arbiter := leaseArbiterOn(t, t.TempDir()).WithClock(clock.Now)
	fixture := newSessionFixture(t, apphub.NewMemoryJournal(), arbiter, clock.Now)
	const sessionID = "s-p2-heartbeat"

	first := fixture.startHostWithHeartbeat(sessionID, &scriptedTurn{deltas: []string{"一"}}, 50*time.Millisecond)
	initial := first.Lease()
	if initial.Epoch == 0 {
		t.Fatalf("首次注册必须由 store 分配 epoch（拿到 0 说明没落到盘）")
	}
	if initial.ExpiresAt.Sub(clock.Now()) != 30*time.Second {
		t.Fatalf("租约到期时间应为 now+30s（D28），实际 %s", initial.ExpiresAt.Sub(clock.Now()))
	}

	// 推 5s 后等几拍心跳：盘上租期还剩 25s（> 合并裕度 15s = HeartbeatInterval + 半个
	// 心跳）→ store 侧把这次续租**合并掉**：不写盘，回执只能是盘上已持久化的到期时间
	// （见 store/lease_epoch_arbiter.go 的 leaseRenewCoalesceMargin）。所以此刻到期时间
	// 必须原地不动——续租绝不能向对端报告一个没落盘的 TTL。
	clock.Advance(5 * time.Second)
	time.Sleep(300 * time.Millisecond) // 心跳间隔 50ms，够跑好几拍
	if got := first.Lease().ExpiresAt; !got.Equal(initial.ExpiresAt) {
		t.Fatalf("合并窗口内的心跳不得改写到期时间：before=%s after=%s", initial.ExpiresAt, got)
	}

	// 再推到 +20s：盘上只剩 10s 租期（≤ 合并裕度）→ 这一拍心跳必须**真的落盘**续租，
	// 把 ExpiresAt 推后（不是"心跳成功但没续上"）。
	clock.Advance(15 * time.Second)
	if !waitUntil(2*time.Second, func() bool {
		return first.Lease().ExpiresAt.After(initial.ExpiresAt)
	}) {
		t.Fatalf("心跳没有续租：before=%s after=%s", initial.ExpiresAt, first.Lease().ExpiresAt)
	}
	renewed := first.Lease()
	if got := renewed.ExpiresAt.Sub(clock.Now()); got != 30*time.Second {
		t.Fatalf("续租后到期时间应为 now+30s，实际 %s", got)
	}

	// 停心跳（kill 不 deregister、不 release）：租约只能靠 TTL 过期。
	if err := first.Kill("判据 5：停心跳"); err != nil {
		t.Fatalf("停心跳失败: %v", err)
	}
	clock.Advance(31 * time.Second)
	if _, err := arbiter.Current(context.Background(), sessionID); err == nil {
		t.Fatalf("停心跳 31s 后租约必须已过期（Current 仍返回有效租约）")
	}

	// 新宿主 epoch=0 注册：必须拿到 +1（与 D28 同数：30s 内可接管）。
	second, err := boot.RunHost(boot.HostOptions{
		PipePath: fixture.pipe, StateDir: fixture.stateDir, SessionID: sessionID,
		DataRoot: fixture.dataRoot, Turn: &scriptedTurn{},
		HeartbeatInterval: 5 * time.Second,
		Out:               io.Discard, ErrOut: io.Discard,
	})
	if err != nil {
		t.Fatalf("新宿主接管失败: %v", err)
	}
	t.Cleanup(func() { _ = second.Shutdown("测试结束") })
	if second.Upid().Epoch != renewed.Epoch+1 {
		t.Fatalf("新宿主 epoch 应为 %d，实际 %d", renewed.Epoch+1, second.Upid().Epoch)
	}
	t.Logf("租约：首次 epoch=%d expires=%s → 续租 → 停心跳 31s 过期 → 新宿主 epoch=%d",
		initial.Epoch, renewed.ExpiresAt.Format(time.RFC3339), second.Upid().Epoch)
}

// TestSessiondHostGracefulExitDrainsThenDeregisters 是判据 6 的用例。
func TestSessiondHostGracefulExitDrainsThenDeregisters(t *testing.T) {
	journal := apphub.NewMemoryJournal()
	arbiter := leaseArbiterOn(t, t.TempDir())
	fixture := newSessionFixture(t, journal, arbiter, nil)
	const sessionID = "s-p2-graceful"

	driver := dialTestDriver(t, fixture.pipe, fixture.stateDir, "driver-graceful")
	driver.registerObserver("obs-graceful")
	host := fixture.startHost(sessionID, &scriptedTurn{deltas: []string{"收"}})
	fixture.deliverTurn(driver, sessionID, "msg-graceful", "跑完再退出")
	kinds, seqs := driver.collectEvents(10*time.Second, func(kinds []string) bool {
		return len(kinds) > 0 && contracthub.IsTerminalTurnEvent(kinds[len(kinds)-1])
	})
	if len(kinds) == 0 {
		t.Fatalf("回合没有跑完，无法验证退出顺序")
	}
	lastDelivery := uint64(0)
	if len(seqs) > 0 {
		lastDelivery = seqs[len(seqs)-1]
	}

	if err := host.Shutdown("测试：优雅退出"); err != nil {
		t.Fatalf("优雅退出失败: %v", err)
	}

	lifecycle := fixture.hub.Server().Lifecycle()
	if len(lifecycle) < 2 || !hasPrefixItem(lifecycle[0], "host.drained") || !hasPrefixItem(lifecycle[1], "host.deregister") {
		t.Fatalf("退出顺序必须是 drained → deregister，实际 %v", lifecycle)
	}
	drained := fixture.hub.Server().DrainedRecords()
	if len(drained) != 1 {
		t.Fatalf("应有 1 条 drained 记录，实际 %d", len(drained))
	}
	if drained[0].AckedSeq != lastDelivery {
		t.Fatalf("drained 的 acked_seq 应为最后 lane 投递序号 %d，实际 %d", lastDelivery, drained[0].AckedSeq)
	}
	if _, err := arbiter.Current(context.Background(), sessionID); err == nil {
		t.Fatalf("deregister 后租约必须已交还（Current 仍返回有效租约）")
	}
	if _, err := boot.ReadHubEndpoint(fixture.stateDir); err != nil {
		t.Fatalf("hub endpoint 在 hub 存活期间应可读: %v", err)
	}
	if err := fixture.hub.Shutdown(); err != nil {
		t.Fatalf("hub 关闭失败: %v", err)
	}
	if _, err := boot.ReadHubEndpoint(fixture.stateDir); err == nil {
		t.Fatalf("hub 退出后 endpoint 必须被删除（干净释放）")
	}
	t.Logf("退出顺序：%v；acked_seq=%d（推送 seqs=%v kinds=%v）", lifecycle, drained[0].AckedSeq, seqs, kinds)
}

// waitUntil 有界轮询（判据里不用 sleep 猜时间）。
func waitUntil(timeout time.Duration, condition func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return condition()
}

// hasPrefixItem 判断生命周期项是否以某个方法名开头（记录形如 "host.drained@<时间>"）。
func hasPrefixItem(item, prefix string) bool {
	return len(item) >= len(prefix) && item[:len(prefix)] == prefix
}
