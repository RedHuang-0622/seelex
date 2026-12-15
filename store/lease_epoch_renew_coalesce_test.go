package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// leaseRenewCoalesceTestBase 是续租合并用例的固定时钟起点（UTC，避免本地时区影响）。
var leaseRenewCoalesceTestBase = time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)

// TestLeaseArbiterRenewCoalescesHeartbeatWritesWithinSafetyMargin 是 P2 续期写盘
// 合并的红测：心跳每 HeartbeatInterval 续一次，但持久行仍处于安全裕度内时不重写
// 磁盘行，并且**只能返回盘上已持久化的到期时间**（绝不提前透支 TTL）。
func TestLeaseArbiterRenewCoalescesHeartbeatWritesWithinSafetyMargin(t *testing.T) {
	epochs := NewLeaseEpochStore(t.TempDir())
	now := leaseRenewCoalesceTestBase
	arbiter := NewLeaseArbiter(epochs).WithClock(func() time.Time { return now })
	sessionID := "session-renew-coalesce"
	upid := leaseTestUPID(sessionID, 0, 6001, leaseRenewCoalesceTestBase)

	granted, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, upid, now.Add(contracthub.LeaseTTL)))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	acquiredRow, err := epochs.Read(sessionID)
	if err != nil {
		t.Fatalf("read acquired row: %v", err)
	}
	if !acquiredRow.RenewedAt.Equal(now) || !acquiredRow.ExpiresAt.Equal(now.Add(contracthub.LeaseTTL)) {
		t.Fatalf("acquired row = %+v, want renewed_at=%s expires_at=%s",
			acquiredRow, now, now.Add(contracthub.LeaseTTL))
	}

	// 第一次心跳（+10s）：盘上还剩 20s（> 安全裕度）→ 不落盘，返回已持久化的 +30s。
	now = leaseRenewCoalesceTestBase.Add(contracthub.HeartbeatInterval)
	renewed, err := arbiter.Renew(context.Background(), granted.UPID, now.Add(contracthub.LeaseTTL))
	if err != nil {
		t.Fatalf("renew #1: %v", err)
	}
	if !renewed.ExpiresAt.Equal(leaseRenewCoalesceTestBase.Add(contracthub.LeaseTTL)) {
		t.Fatalf("coalesced renew expiry = %s, want persisted expiry %s（不得报告未落盘的新到期时间）",
			renewed.ExpiresAt, leaseRenewCoalesceTestBase.Add(contracthub.LeaseTTL))
	}
	afterSkip, err := epochs.Read(sessionID)
	if err != nil {
		t.Fatalf("read after skip: %v", err)
	}
	if !afterSkip.ExpiresAt.Equal(acquiredRow.ExpiresAt) || !afterSkip.RenewedAt.Equal(acquiredRow.RenewedAt) {
		t.Fatalf("coalesced renew rewrote the row: %+v -> %+v", acquiredRow, afterSkip)
	}
	if !renewed.ExpiresAt.Equal(afterSkip.ExpiresAt) {
		t.Fatalf("reported expiry %s != persisted expiry %s", renewed.ExpiresAt, afterSkip.ExpiresAt)
	}

	// 第二次心跳（+20s）：盘上只剩 10s（≤ 安全裕度）→ 必须落盘，把到期时间推到 +50s。
	now = leaseRenewCoalesceTestBase.Add(2 * contracthub.HeartbeatInterval)
	renewed, err = arbiter.Renew(context.Background(), granted.UPID, now.Add(contracthub.LeaseTTL))
	if err != nil {
		t.Fatalf("renew #2: %v", err)
	}
	wantExpiry := now.Add(contracthub.LeaseTTL)
	if !renewed.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("persisted renew expiry = %s, want %s", renewed.ExpiresAt, wantExpiry)
	}
	afterPersist, err := epochs.Read(sessionID)
	if err != nil {
		t.Fatalf("read after persist: %v", err)
	}
	if !afterPersist.ExpiresAt.Equal(wantExpiry) || !afterPersist.RenewedAt.Equal(now) || afterPersist.Epoch != 1 {
		t.Fatalf("persisted row = %+v, want expiry=%s renewed_at=%s epoch=1", afterPersist, wantExpiry, now)
	}

	// 第三次心跳（+30s）：盘上剩 20s → 再次合并（不写盘）。
	now = leaseRenewCoalesceTestBase.Add(3 * contracthub.HeartbeatInterval)
	renewed, err = arbiter.Renew(context.Background(), granted.UPID, now.Add(contracthub.LeaseTTL))
	if err != nil {
		t.Fatalf("renew #3: %v", err)
	}
	if !renewed.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("coalesced renew #3 expiry = %s, want %s", renewed.ExpiresAt, wantExpiry)
	}
	afterSkipAgain, err := epochs.Read(sessionID)
	if err != nil {
		t.Fatalf("read after skip #2: %v", err)
	}
	if !afterSkipAgain.ExpiresAt.Equal(wantExpiry) || !afterSkipAgain.RenewedAt.Equal(now.Add(-contracthub.HeartbeatInterval)) {
		t.Fatalf("coalesced renew #3 changed persisted row: %+v -> %+v", afterPersist, afterSkipAgain)
	}

	// 崩溃恢复：重开 store/arbiter，到期点之前仍由原 epoch 持有；到期后新宿主拿到旧+1。
	now = wantExpiry.Add(-time.Second)
	reopened := NewLeaseArbiter(NewLeaseEpochStore(epochs.Root())).WithClock(func() time.Time { return now })
	live, err := reopened.Current(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("current before expiry: %v", err)
	}
	if live.Epoch != 1 || live.UPID.PID != upid.PID {
		t.Fatalf("live lease after reopen = %+v, want epoch=1 pid=%d", live, upid.PID)
	}
	challenger := leaseTestUPID(sessionID, 0, 7002, leaseRenewCoalesceTestBase.Add(time.Hour))
	if _, err := reopened.Acquire(context.Background(),
		leaseTestCandidate(sessionID, challenger, now.Add(contracthub.LeaseTTL))); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("acquire before persisted expiry = %v, want ErrLeaseHeld", err)
	}

	now = wantExpiry
	taken, err := reopened.Acquire(context.Background(),
		leaseTestCandidate(sessionID, challenger, now.Add(contracthub.LeaseTTL)))
	if err != nil {
		t.Fatalf("takeover after persisted expiry: %v", err)
	}
	if taken.Epoch != 2 {
		t.Fatalf("takeover epoch = %d, want 2", taken.Epoch)
	}
	// 旧宿主复活：旧 epoch 一律 fencing（EPOCH_STALE），且不得覆盖新行。
	if _, err := reopened.Renew(context.Background(), granted.UPID, now.Add(contracthub.LeaseTTL)); !errors.Is(err, ErrLeaseStale) {
		t.Fatalf("old holder renew after takeover = %v, want ErrLeaseStale", err)
	}
	finalRow, err := reopened.epochs.Read(sessionID)
	if err != nil {
		t.Fatalf("read final row: %v", err)
	}
	if finalRow.Epoch != 2 || finalRow.Holder == nil || finalRow.Holder.PID != challenger.PID {
		t.Fatalf("final row = %+v, want epoch=2 pid=%d", finalRow, challenger.PID)
	}
}

// TestLeaseArbiterRenewNeverReportsBeyondPersistedExpiry 验证合并后的长期不变量：
// 每次心跳返回的到期时间都等于盘上持久值、且至少领先一个心跳间隔；持久化次数约为
// 心跳次数的一半，不会每次都重写行长。
func TestLeaseArbiterRenewNeverReportsBeyondPersistedExpiry(t *testing.T) {
	epochs := NewLeaseEpochStore(t.TempDir())
	now := leaseRenewCoalesceTestBase
	arbiter := NewLeaseArbiter(epochs).WithClock(func() time.Time { return now })
	sessionID := "session-renew-budget"
	upid := leaseTestUPID(sessionID, 0, 8003, leaseRenewCoalesceTestBase)

	granted, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, upid, now.Add(contracthub.LeaseTTL)))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	lastRenewedAt := now
	const heartbeats = 6
	writes := 0
	for i := 1; i <= heartbeats; i++ {
		now = leaseRenewCoalesceTestBase.Add(time.Duration(i) * contracthub.HeartbeatInterval)
		renewed, err := arbiter.Renew(context.Background(), granted.UPID, now.Add(contracthub.LeaseTTL))
		if err != nil {
			t.Fatalf("heartbeat %d: %v", i, err)
		}
		row, err := epochs.Read(sessionID)
		if err != nil {
			t.Fatalf("read row after heartbeat %d: %v", i, err)
		}
		if !renewed.ExpiresAt.Equal(row.ExpiresAt) {
			t.Fatalf("heartbeat %d reported expiry %s != persisted %s", i, renewed.ExpiresAt, row.ExpiresAt)
		}
		if !row.ExpiresAt.After(now.Add(contracthub.HeartbeatInterval)) {
			t.Fatalf("heartbeat %d left only %s before expiry, must exceed one heartbeat interval",
				i, row.ExpiresAt.Sub(now))
		}
		if row.Epoch != 1 || row.Holder == nil || row.Holder.PID != upid.PID {
			t.Fatalf("heartbeat %d changed lease identity: %+v", i, row)
		}
		if !row.RenewedAt.Equal(lastRenewedAt) {
			writes++
			lastRenewedAt = row.RenewedAt
		}
	}
	if writes != heartbeats/2 {
		t.Fatalf("persisted renewals = %d over %d heartbeats, want %d (coalesce every other heartbeat)",
			writes, heartbeats, heartbeats/2)
	}
}

// TestLeaseArbiterRenewLongHorizonAlwaysPersists 保证延长到标准 TTL 之外的续租
// 请求仍然立即落盘并原样返回（合并只作用于标准心跳包络内的续租）。
func TestLeaseArbiterRenewLongHorizonAlwaysPersists(t *testing.T) {
	epochs := NewLeaseEpochStore(t.TempDir())
	now := leaseRenewCoalesceTestBase
	arbiter := NewLeaseArbiter(epochs).WithClock(func() time.Time { return now })
	sessionID := "session-renew-long"
	upid := leaseTestUPID(sessionID, 0, 9004, leaseRenewCoalesceTestBase)

	granted, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, upid, now.Add(contracthub.LeaseTTL)))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	now = leaseRenewCoalesceTestBase.Add(time.Second)
	longExpiry := now.Add(2 * time.Minute)
	renewed, err := arbiter.Renew(context.Background(), granted.UPID, longExpiry)
	if err != nil {
		t.Fatalf("long renew: %v", err)
	}
	if !renewed.ExpiresAt.Equal(longExpiry) {
		t.Fatalf("long renew expiry = %s, want %s", renewed.ExpiresAt, longExpiry)
	}
	row, err := epochs.Read(sessionID)
	if err != nil {
		t.Fatalf("read row: %v", err)
	}
	if !row.ExpiresAt.Equal(longExpiry) || !row.RenewedAt.Equal(now) {
		t.Fatalf("long renew row = %+v, want expiry=%s renewed_at=%s", row, longExpiry, now)
	}
}

// TestLeaseArbiterConcurrentRenewKeepsSingleEpochAndPersistedTruth 验证并发续租
// 仍在每会话临界区内串行：epoch/holder 不变、全部返回同一持久到期时间。
func TestLeaseArbiterConcurrentRenewKeepsSingleEpochAndPersistedTruth(t *testing.T) {
	epochs := NewLeaseEpochStore(t.TempDir())
	now := leaseRenewCoalesceTestBase
	arbiter := NewLeaseArbiter(epochs).WithClock(func() time.Time { return now })
	sessionID := "session-renew-race"
	upid := leaseTestUPID(sessionID, 0, 10005, leaseRenewCoalesceTestBase)

	granted, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, upid, now.Add(contracthub.LeaseTTL)))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	// 走到必须落盘的边界（+20s，盘上剩 10s ≤ 裕度），让并发续租都走写盘路径。
	now = leaseRenewCoalesceTestBase.Add(2 * contracthub.HeartbeatInterval)
	wantExpiry := now.Add(contracthub.LeaseTTL)

	const workers = 32
	leases := make([]contracthub.Lease, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			leases[index], errs[index] = arbiter.Renew(context.Background(), granted.UPID, wantExpiry)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d renew: %v", i, errs[i])
		}
		if leases[i].Epoch != 1 || !leases[i].ExpiresAt.Equal(wantExpiry) {
			t.Fatalf("worker %d lease = %+v, want epoch=1 expiry=%s", i, leases[i], wantExpiry)
		}
	}
	row, err := epochs.Read(sessionID)
	if err != nil {
		t.Fatalf("read row: %v", err)
	}
	if row.Epoch != 1 || row.Holder == nil || row.Holder.PID != upid.PID ||
		!row.ExpiresAt.Equal(wantExpiry) || !row.RenewedAt.Equal(now) {
		t.Fatalf("row after concurrent renew = %+v, want epoch=1 pid=%d expiry=%s renewed_at=%s",
			row, upid.PID, wantExpiry, now)
	}
	// 竞争者仍被拒：替续租没有把租约非法让出。
	other := leaseTestUPID(sessionID, 0, 11006, leaseRenewCoalesceTestBase.Add(time.Hour))
	if _, err := arbiter.Acquire(context.Background(),
		leaseTestCandidate(sessionID, other, now.Add(contracthub.LeaseTTL))); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("contender acquire after renew = %v, want ErrLeaseHeld", err)
	}
}
