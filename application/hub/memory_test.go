package hub_test

import (
	"context"
	"errors"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func at(second int) time.Time {
	return time.Date(2026, 11, 1, 9, 0, second, 0, time.UTC)
}

func upid(sessionID string, epoch uint64, pid int, second int) contracthub.UPID {
	return contracthub.UPID{SessionID: sessionID, Epoch: epoch, PID: pid, StartedAt: at(second)}
}

func lease(sessionID string, epoch uint64, pid int, startedSecond, expiresSecond int) contracthub.Lease {
	owner := upid(sessionID, epoch, pid, startedSecond)
	return contracthub.Lease{SessionID: sessionID, Epoch: epoch, UPID: owner, ExpiresAt: at(expiresSecond)}
}

func TestMemoryIndexPortSemantics(t *testing.T) {
	ctx := context.Background()
	index := apphub.NewMemoryIndex()

	entry := contracthub.SessionEntry{
		SessionID:       "sess-b",
		UPID:            upid("sess-b", 1, 100, 0),
		State:           contracthub.SessionStateActive,
		Title:           "会话拆分",
		UpdatedAt:       at(10),
		LastActiveAt:    at(5),
		BusyReasons:     []contracthub.BusyReason{contracthub.BusyReasonTurnActive},
		SubsessionCount: 1,
	}
	if err := index.Put(ctx, entry); err != nil {
		t.Fatalf("Put 失败：%v", err)
	}
	if err := index.Put(ctx, contracthub.SessionEntry{SessionID: "sess-x", State: "sleeping"}); err == nil {
		t.Fatal("非法状态被写入索引")
	}
	other := entry
	other.SessionID = "sess-a"
	other.UPID = upid("sess-a", 1, 101, 0)
	if err := index.Put(ctx, other); err != nil {
		t.Fatalf("Put 失败：%v", err)
	}

	got, err := index.Get(ctx, "sess-b")
	if err != nil || got.Title != "会话拆分" || len(got.BusyReasons) != 1 {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	got.BusyReasons[0] = contracthub.BusyReasonUserPinned
	again, _ := index.Get(ctx, "sess-b")
	if again.BusyReasons[0] != contracthub.BusyReasonTurnActive {
		t.Fatal("Get 交出了内部切片（调用方的修改污染了索引）")
	}

	list, err := index.List(ctx)
	if err != nil || len(list) != 2 || list[0].SessionID != "sess-a" || list[1].SessionID != "sess-b" {
		t.Fatalf("List = %+v, %v（必须按 SessionID 稳定升序）", list, err)
	}
	if err := index.Remove(ctx, "sess-a"); err != nil {
		t.Fatalf("Remove 失败：%v", err)
	}
	if _, err := index.Get(ctx, "sess-a"); !errors.Is(err, apphub.ErrSessionNotFound) {
		t.Fatalf("删除后 Get = %v，期望 ErrSessionNotFound", err)
	}
}

func TestMemoryLeasesPortSemantics(t *testing.T) {
	ctx := context.Background()
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return at(20) }

	first := lease("sess-1", 1, 100, 0, 60)
	if _, err := leases.Acquire(ctx, first); err != nil {
		t.Fatalf("首次 Acquire 失败：%v", err)
	}
	if _, err := leases.Acquire(ctx, first); err != nil {
		t.Fatalf("同 UPID 重复 Acquire 必须幂等：%v", err)
	}

	holder, err := leases.Acquire(ctx, lease("sess-1", 1, 200, 1, 60))
	if !errors.Is(err, apphub.ErrLeaseHeld) {
		t.Fatalf("第二宿主 Acquire = %v，期望 ErrLeaseHeld", err)
	}
	if !holder.Holds(first.UPID) {
		t.Fatalf("冲突时必须交回当前持有者，got %+v", holder.UPID)
	}

	if _, err := leases.Renew(ctx, upid("sess-1", 1, 999, 3), at(90)); !errors.Is(err, apphub.ErrLeaseStale) {
		t.Fatalf("非写者 Renew = %v，期望 ErrLeaseStale", err)
	}
	if _, err := leases.Renew(ctx, first.UPID, at(90)); err != nil {
		t.Fatalf("写者 Renew 失败：%v", err)
	}

	leases.Now = func() time.Time { return at(120) }
	if _, err := leases.Acquire(ctx, lease("sess-1", 1, 300, 2, 180)); !errors.Is(err, apphub.ErrLeaseStale) {
		t.Fatalf("过期后同 epoch 复活 = %v，期望 ErrLeaseStale", err)
	}
	takeover, err := leases.Acquire(ctx, lease("sess-1", 2, 400, 4, 240))
	if err != nil {
		t.Fatalf("过期后 epoch+1 接管失败：%v", err)
	}
	if takeover.Epoch != 2 {
		t.Fatalf("接管 epoch = %d，期望 2", takeover.Epoch)
	}
	if err := leases.Release(ctx, first.UPID); !errors.Is(err, apphub.ErrLeaseStale) {
		t.Fatalf("旧 epoch Release = %v，期望 ErrLeaseStale", err)
	}
	if err := leases.Release(ctx, takeover.UPID); err != nil {
		t.Fatalf("写者 Release 失败：%v", err)
	}
	if _, err := leases.Current(ctx, "sess-1"); !errors.Is(err, apphub.ErrLeaseNotFound) {
		t.Fatalf("Release 后 Current = %v，期望 ErrLeaseNotFound", err)
	}
	if err := leases.Release(ctx, takeover.UPID); !errors.Is(err, apphub.ErrLeaseNotFound) {
		t.Fatalf("重复 Release = %v，期望 ErrLeaseNotFound", err)
	}
}

func TestMemoryObserversPortSemantics(t *testing.T) {
	ctx := context.Background()
	observers := apphub.NewMemoryObservers()

	observation := contracthub.Observation{
		ObserverID: "o-2",
		DriverID:   "gui",
		Kind:       "gui",
		Kinds:      []string{contracthub.MethodEvent},
		QueueCap:   256,
	}
	if err := observers.Register(ctx, observation); err != nil {
		t.Fatalf("Register 失败：%v", err)
	}
	if err := observers.Register(ctx, observation); !errors.Is(err, apphub.ErrObserverExists) {
		t.Fatalf("重复 Register = %v，期望 ErrObserverExists", err)
	}
	if err := observers.Register(ctx, contracthub.Observation{ObserverID: "o-1", DriverID: "tui", Kind: "tui"}); !errors.Is(err, contracthub.ErrInvalidQueueCap) {
		t.Fatalf("queue_cap=0 = %v，期望 ErrInvalidQueueCap", err)
	}
	if err := observers.Register(ctx, contracthub.Observation{ObserverID: "o-1", DriverID: "tui", Kind: "tui", QueueCap: 8}); err != nil {
		t.Fatalf("Register 失败：%v", err)
	}

	acked, err := observers.Ack(ctx, "o-2", map[string]uint64{"sess-1": 9})
	if err != nil {
		t.Fatalf("Ack 失败：%v", err)
	}
	if acked.Cursors["sess-1"] != 9 {
		t.Fatalf("游标 = %d，期望 9", acked.Cursors["sess-1"])
	}
	if _, err := observers.Ack(ctx, "o-2", map[string]uint64{"sess-1": 3}); err != nil {
		t.Fatalf("Ack 失败：%v", err)
	}
	after, _ := observers.Get(ctx, "o-2")
	if after.Cursors["sess-1"] != 9 {
		t.Fatalf("乱序旧 ack 让游标倒退到 %d", after.Cursors["sess-1"])
	}

	list, err := observers.List(ctx)
	if err != nil || len(list) != 2 || list[0].ObserverID != "o-1" || list[1].ObserverID != "o-2" {
		t.Fatalf("List = %+v, %v（必须按 ObserverID 升序）", list, err)
	}
	if err := observers.Unregister(ctx, "o-2"); err != nil {
		t.Fatalf("Unregister 失败：%v", err)
	}
	if _, err := observers.Get(ctx, "o-2"); !errors.Is(err, apphub.ErrObserverNotFound) {
		t.Fatalf("注销后 Get = %v，期望 ErrObserverNotFound", err)
	}
	if err := observers.Unregister(ctx, "o-2"); !errors.Is(err, apphub.ErrObserverNotFound) {
		t.Fatalf("重复 Unregister = %v，期望 ErrObserverNotFound", err)
	}
}

func TestMemoryDirectoryPortSemantics(t *testing.T) {
	ctx := context.Background()
	directory := apphub.NewMemoryDirectory()

	owner := upid("sess-1", 1, 100, 0)
	if err := directory.Bind(ctx, owner); err != nil {
		t.Fatalf("Bind 失败：%v", err)
	}
	if err := directory.Bind(ctx, owner); err != nil {
		t.Fatalf("同 UPID 重复 Bind 必须幂等：%v", err)
	}
	if err := directory.Bind(ctx, upid("sess-1", 2, 200, 1)); !errors.Is(err, apphub.ErrHostConflict) {
		t.Fatalf("换宿主 Bind = %v，期望 ErrHostConflict", err)
	}
	found, err := directory.Lookup(ctx, "sess-1")
	if err != nil || !found.Equal(owner) {
		t.Fatalf("Lookup = %+v, %v", found, err)
	}
	if err := directory.Unbind(ctx, upid("sess-1", 2, 200, 1)); !errors.Is(err, apphub.ErrLeaseStale) {
		t.Fatalf("旧 epoch Unbind = %v，期望 ErrLeaseStale", err)
	}
	if err := directory.Bind(ctx, upid("sess-2", 1, 300, 2)); err != nil {
		t.Fatalf("Bind 失败：%v", err)
	}
	list, err := directory.List(ctx)
	if err != nil || len(list) != 2 || list[0].SessionID != "sess-1" || list[1].SessionID != "sess-2" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if err := directory.Unbind(ctx, owner); err != nil {
		t.Fatalf("Unbind 失败：%v", err)
	}
	if _, err := directory.Lookup(ctx, "sess-1"); !errors.Is(err, apphub.ErrHostNotBound) {
		t.Fatalf("解绑后 Lookup = %v，期望 ErrHostNotBound", err)
	}
}
