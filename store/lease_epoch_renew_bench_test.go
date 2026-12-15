package store

import (
	"context"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// BenchmarkLeaseArbiterRenewHeartbeatPersisted 度量"每次心跳都落盘"的成本
// （等同优化前的每拍成本）：-20s 推进时钟使剩余租期 10s ≤ 裕度，必然走
// temp+Sync+rename 路径。
func BenchmarkLeaseArbiterRenewHeartbeatPersisted(b *testing.B) {
	epochs := NewLeaseEpochStore(b.TempDir())
	now := leaseRenewCoalesceTestBase
	arbiter := NewLeaseArbiter(epochs).WithClock(func() time.Time { return now })
	sessionID := "bench-renew-persisted"
	upid := leaseTestUPID(sessionID, 0, 21001, leaseRenewCoalesceTestBase)
	granted, err := arbiter.Acquire(context.Background(),
		leaseTestCandidate(sessionID, upid, now.Add(contracthub.LeaseTTL)))
	if err != nil {
		b.Fatalf("acquire: %v", err)
	}
	var sink contracthub.Lease
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now = now.Add(2 * contracthub.HeartbeatInterval)
		lease, err := arbiter.Renew(context.Background(), granted.UPID, now.Add(contracthub.LeaseTTL))
		if err != nil {
			b.Fatalf("renew: %v", err)
		}
		sink = lease
	}
	b.StopTimer()
	if sink.Epoch != granted.Epoch {
		b.Fatalf("epoch changed: %d != %d", sink.Epoch, granted.Epoch)
	}
}

// BenchmarkLeaseArbiterRenewHeartbeatCoalesced 度量合并后的跳过路径：只取锁+读盘，
// 不产生临时文件、fsync 与 rename。
func BenchmarkLeaseArbiterRenewHeartbeatCoalesced(b *testing.B) {
	epochs := NewLeaseEpochStore(b.TempDir())
	now := leaseRenewCoalesceTestBase
	arbiter := NewLeaseArbiter(epochs).WithClock(func() time.Time { return now })
	sessionID := "bench-renew-coalesced"
	upid := leaseTestUPID(sessionID, 0, 22002, leaseRenewCoalesceTestBase)
	granted, err := arbiter.Acquire(context.Background(),
		leaseTestCandidate(sessionID, upid, now.Add(contracthub.LeaseTTL)))
	if err != nil {
		b.Fatalf("acquire: %v", err)
	}
	// +10s 时盘上剩 20s > 裕度：每次调用都命中合并分支。
	now = leaseRenewCoalesceTestBase.Add(contracthub.HeartbeatInterval)
	persisted, err := epochs.Read(sessionID)
	if err != nil {
		b.Fatalf("read row: %v", err)
	}
	var sink contracthub.Lease
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		lease, err := arbiter.Renew(context.Background(), granted.UPID, now.Add(contracthub.LeaseTTL))
		if err != nil {
			b.Fatalf("renew: %v", err)
		}
		sink = lease
	}
	b.StopTimer()
	if !sink.ExpiresAt.Equal(persisted.ExpiresAt) {
		b.Fatalf("coalesced renew reported %s, persisted %s", sink.ExpiresAt, persisted.ExpiresAt)
	}
}

// BenchmarkLeaseArbiterRenewHeartbeatSequence 度量真实心跳节奏（每拍 +10s）
// 下的混合成本：每两次心跳落盘一次。
func BenchmarkLeaseArbiterRenewHeartbeatSequence(b *testing.B) {
	epochs := NewLeaseEpochStore(b.TempDir())
	now := leaseRenewCoalesceTestBase
	arbiter := NewLeaseArbiter(epochs).WithClock(func() time.Time { return now })
	sessionID := "bench-renew-sequence"
	upid := leaseTestUPID(sessionID, 0, 23003, leaseRenewCoalesceTestBase)
	granted, err := arbiter.Acquire(context.Background(),
		leaseTestCandidate(sessionID, upid, now.Add(contracthub.LeaseTTL)))
	if err != nil {
		b.Fatalf("acquire: %v", err)
	}
	var sink contracthub.Lease
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now = now.Add(contracthub.HeartbeatInterval)
		lease, err := arbiter.Renew(context.Background(), granted.UPID, now.Add(contracthub.LeaseTTL))
		if err != nil {
			b.Fatalf("renew: %v", err)
		}
		sink = lease
	}
	b.StopTimer()
	if sink.Epoch != granted.Epoch {
		b.Fatalf("epoch changed: %d != %d", sink.Epoch, granted.Epoch)
	}
}
