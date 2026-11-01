package store

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 编译期断言：store 侧实现满足 application/hub 的写权仲裁端口（wi-p0-lease）。
//
// 方向是 store → application/hub 的**测试**依赖，不是生产依赖：store 不 import
// application（分层方向），但端口如果哪天改了形状，这里先编译失败，而不是等
// hub 装配时才发现实现悄悄不再满足端口。
var _ apphub.LeaseArbiter = (*LeaseArbiter)(nil)

func leaseTestUPID(sessionID string, epoch uint64, pid int, started time.Time) contracthub.UPID {
	return contracthub.UPID{SessionID: sessionID, Epoch: epoch, PID: pid, StartedAt: started.UTC()}
}

func leaseTestCandidate(sessionID string, upid contracthub.UPID, expiresAt time.Time) contracthub.Lease {
	return contracthub.Lease{SessionID: sessionID, Epoch: upid.Epoch, UPID: upid, ExpiresAt: expiresAt.UTC()}
}

// 判据 2（部分）：epoch 行落在 sessions-json 根里的 per-session 目录，
// 且**重新打开 store 后继续单调递增、不回退**。
func TestLeaseEpochStoreNextIsMonotonicAcrossReopen(t *testing.T) {
	root := t.TempDir()
	first := NewLeaseEpochStore(root)

	epoch1, err := first.Next("session-monotonic")
	if err != nil {
		t.Fatalf("next #1: %v", err)
	}
	epoch2, err := first.Next("session-monotonic")
	if err != nil {
		t.Fatalf("next #2: %v", err)
	}
	if epoch1 != 1 || epoch2 != 2 {
		t.Fatalf("epochs = %d, %d; want 1, 2", epoch1, epoch2)
	}

	// 重新打开（模拟 hub 重启 / 另一个进程）：不得把 epoch 退回去。
	reopened := NewLeaseEpochStore(root)
	epoch3, err := reopened.Next("session-monotonic")
	if err != nil {
		t.Fatalf("next after reopen: %v", err)
	}
	if epoch3 != 3 {
		t.Fatalf("epoch after reopen = %d, want 3 (monotonic, no regression)", epoch3)
	}

	row, err := reopened.Read("session-monotonic")
	if err != nil {
		t.Fatalf("read row: %v", err)
	}
	if row.Epoch != 3 || row.SessionID != "session-monotonic" {
		t.Fatalf("row = %+v, want session=session-monotonic epoch=3", row)
	}

	dir, err := reopened.SessionDir("session-monotonic")
	if err != nil {
		t.Fatalf("session dir: %v", err)
	}
	if !strings.HasPrefix(dir, filepath.Join(root, "lease")+string(os.PathSeparator)) {
		t.Fatalf("epoch dir = %q, want under %q", dir, filepath.Join(root, "lease"))
	}
	if _, err := os.Stat(filepath.Join(dir, leaseEpochFileName)); err != nil {
		t.Fatalf("epoch row file missing: %v", err)
	}
}

// 判据 1：同一会话并发 100 次 Acquire，只有一个成功，其余 ErrLeaseHeld。
func TestLeaseArbiterConcurrentAcquireKeepsSingleHolder(t *testing.T) {
	arbiter := NewLeaseArbiter(NewLeaseEpochStore(t.TempDir()))
	sessionID := "session-race"
	started := time.Now().UTC()
	expiresAt := started.Add(2 * time.Minute)

	const contenders = 100
	var granted atomic.Int32
	var held atomic.Int32
	var unexpected atomic.Int32
	var wg sync.WaitGroup
	results := make([]contracthub.Lease, contenders)
	errs := make([]error, contenders)
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			upid := leaseTestUPID(sessionID, 0, 1000+index, started.Add(time.Duration(index)*time.Millisecond))
			lease, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, upid, expiresAt))
			results[index], errs[index] = lease, err
			switch {
			case err == nil:
				granted.Add(1)
			case errors.Is(err, ErrLeaseHeld) && contracthub.IsErrorCode(err, contracthub.ErrCodeLeaseHeld):
				held.Add(1)
			default:
				unexpected.Add(1)
			}
		}(i)
	}
	wg.Wait()

	if got := granted.Load(); got != 1 {
		t.Fatalf("successful Acquire = %d, want 1 (其余必须 ErrLeaseHeld)", got)
	}
	if got := held.Load(); got != contenders-1 {
		t.Fatalf("LEASE_HELD rejections = %d, want %d（意外失败 %d）", got, contenders-1, unexpected.Load())
	}
	if got := unexpected.Load(); got != 0 {
		for i, err := range errs {
			if err != nil && !errors.Is(err, ErrLeaseHeld) {
				t.Fatalf("contender %d: unexpected error %v", i, err)
			}
		}
	}

	current, err := arbiter.Current(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("current: %v", err)
	}
	if current.Epoch != 1 {
		t.Fatalf("granted epoch = %d, want 1", current.Epoch)
	}
	winner := -1
	for i, lease := range results {
		if errs[i] == nil {
			winner = i
			if !lease.Holds(current.UPID) ||
				lease.SessionID != current.SessionID ||
				lease.Epoch != current.Epoch ||
				!lease.ExpiresAt.Equal(current.ExpiresAt) {
				t.Fatalf("winner lease = %+v, current = %+v", lease, current)
			}
		}
	}
	if winner < 0 {
		t.Fatal("no winner recorded")
	}
	// 冲突返回当前持有者：被拒的申请必须能回答"谁在写"。
	for i := 0; i < contenders; i++ {
		if errs[i] == nil {
			continue
		}
		if !results[i].Holds(current.UPID) {
			t.Fatalf("contender %d 的冲突返回没有交出当前持有者: %+v", i, results[i])
		}
	}
}

// 判据 3：租约过期后可被新持有者抢到，且 epoch 比旧值大 1。
func TestLeaseArbiterExpiredLeaseTakeoverBumpsEpochByOne(t *testing.T) {
	epochs := NewLeaseEpochStore(t.TempDir())
	base := time.Now().UTC()
	clock := base
	arbiter := NewLeaseArbiter(epochs).WithClock(func() time.Time { return clock })
	sessionID := "session-takeover"

	firstUPID := leaseTestUPID(sessionID, 0, 4242, base)
	firstLease, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, firstUPID, base.Add(30*time.Second)))
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if firstLease.Epoch != 1 {
		t.Fatalf("first epoch = %d, want 1", firstLease.Epoch)
	}
	// 还没到期：后来者必须被拒。
	secondUPID := leaseTestUPID(sessionID, 0, 5252, base.Add(time.Second))
	if _, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, secondUPID, base.Add(90*time.Second))); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("acquire while live = %v, want ErrLeaseHeld", err)
	}

	// 时钟走过期点：不判 PID（D10），只看 ExpiresAt。
	clock = base.Add(31 * time.Second)
	if _, err := arbiter.Current(context.Background(), sessionID); !errors.Is(err, ErrLeaseNotFound) {
		t.Fatalf("current on expired lease = %v, want ErrLeaseNotFound", err)
	}
	taken, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, secondUPID, base.Add(120*time.Second)))
	if err != nil {
		t.Fatalf("takeover acquire: %v", err)
	}
	if want := firstLease.Epoch + 1; taken.Epoch != want {
		t.Fatalf("takeover epoch = %d, want %d (旧值 +1)", taken.Epoch, want)
	}
	if taken.UPID.Epoch != taken.Epoch || taken.UPID.PID != secondUPID.PID ||
		!taken.UPID.StartedAt.Equal(secondUPID.StartedAt) || taken.UPID.SessionID != sessionID {
		t.Fatalf("takeover lease = %+v, want holder %s (期号换成新一届)", taken, secondUPID.String())
	}
	if taken.Epoch == secondUPID.Epoch {
		t.Fatal("takeover lease 的 UPID 期号不得仍是申请时的 0")
	}

	row, err := epochs.Read(sessionID)
	if err != nil {
		t.Fatalf("read row: %v", err)
	}
	if row.Epoch != taken.Epoch {
		t.Fatalf("persisted epoch = %d, want %d", row.Epoch, taken.Epoch)
	}
	if row.RenewedAt.IsZero() || !row.RenewedAt.Equal(clock) {
		t.Fatalf("renewed_at = %s, want %s", row.RenewedAt, clock)
	}

	// 旧持有者带着旧 epoch 复活：fencing 一律 EPOCH_STALE，绝不覆盖。
	revived := leaseTestUPID(sessionID, firstLease.Epoch, firstUPID.PID, firstUPID.StartedAt)
	if _, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, revived, base.Add(180*time.Second))); !errors.Is(err, ErrLeaseStale) {
		t.Fatalf("revived old epoch = %v, want ErrLeaseStale", err)
	} else if !contracthub.IsErrorCode(err, contracthub.ErrCodeEpochStale) {
		t.Fatalf("revived old epoch code = %q, want EPOCH_STALE", contracthub.ErrorCodeOf(err))
	}
}

// 端口语义：同一 UPID 重放 acquire 幂等（不顶掉自己的 epoch）；续租只前进；
// 释放保留 epoch，下一次授予继续 +1。
func TestLeaseArbiterRenewReleaseAndIdempotentReacquire(t *testing.T) {
	epochs := NewLeaseEpochStore(t.TempDir())
	base := time.Now().UTC()
	arbiter := NewLeaseArbiter(epochs)
	sessionID := "session-renew"
	upid := leaseTestUPID(sessionID, 0, 777, base)

	first, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, upid, base.Add(time.Minute)))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	again, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, upid, base.Add(2*time.Minute)))
	if err != nil {
		t.Fatalf("idempotent acquire: %v", err)
	}
	if again.Epoch != first.Epoch {
		t.Fatalf("idempotent acquire epoch = %d, want %d", again.Epoch, first.Epoch)
	}
	if !again.ExpiresAt.After(first.ExpiresAt) {
		t.Fatalf("idempotent acquire did not extend expiry: %s -> %s", first.ExpiresAt, again.ExpiresAt)
	}

	renewed, err := arbiter.Renew(context.Background(), again.UPID, base.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if renewed.Epoch != again.Epoch || !renewed.ExpiresAt.Equal(base.Add(5*time.Minute)) {
		t.Fatalf("renewed = %+v", renewed)
	}
	// 续租不允许把到期时间往回拉。
	shortened, err := arbiter.Renew(context.Background(), renewed.UPID, base.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("renew with shorter ttl: %v", err)
	}
	if !shortened.ExpiresAt.Equal(renewed.ExpiresAt) {
		t.Fatalf("renew shortened expiry: %s -> %s", renewed.ExpiresAt, shortened.ExpiresAt)
	}
	// 别人拿同一 epoch 续租 → LEASE_HELD。
	other := leaseTestUPID(sessionID, renewed.Epoch, 888, base.Add(time.Second))
	if _, err := arbiter.Renew(context.Background(), other, base.Add(9*time.Minute)); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("renew by other = %v, want ErrLeaseHeld", err)
	}

	if err := arbiter.Release(context.Background(), renewed.UPID); err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, err := arbiter.Current(context.Background(), sessionID); !errors.Is(err, ErrLeaseNotFound) {
		t.Fatalf("current after release = %v, want ErrLeaseNotFound", err)
	}
	if err := arbiter.Release(context.Background(), renewed.UPID); !errors.Is(err, ErrLeaseNotFound) {
		t.Fatalf("release twice = %v, want ErrLeaseNotFound", err)
	}
	// 释放不回收 epoch：下一个持有者必须拿到 +1（否则旧持有者的 fencing 会失明）。
	next, err := arbiter.Acquire(context.Background(), leaseTestCandidate(sessionID, upid, base.Add(10*time.Minute)))
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	if next.Epoch != renewed.Epoch+1 {
		t.Fatalf("epoch after release = %d, want %d", next.Epoch, renewed.Epoch+1)
	}
	// 承载 epoch 的行必须真的落盘（不是内存单例）。
	row, err := epochs.Read(sessionID)
	if err != nil {
		t.Fatalf("read persisted row: %v", err)
	}
	expectedHolderUPID := upid
	expectedHolderUPID.Epoch = next.Epoch
	if row.Epoch != next.Epoch || row.Holder == nil || row.Holder.Key != expectedHolderUPID.Key() {
		t.Fatalf("persisted row = %+v, want epoch=%d holder=%s", row, next.Epoch, expectedHolderUPID.Key())
	}
	if row.Holder.RunKey != leaseRunKey(upid) {
		t.Fatalf("persisted run_key = %q, want %q", row.Holder.RunKey, leaseRunKey(upid))
	}
	if row.Holder.Token == "" || row.Holder.PID != upid.PID {
		t.Fatalf("holder = %+v, want pid=%d and non-empty token", row.Holder, upid.PID)
	}
}

// 装配自检：Stores 的 epoch 行与 sessions-json **同根**（不新开数据根）。
func TestStoresWireLeaseEpochsToSessionsJSONRoot(t *testing.T) {
	root := t.TempDir()
	stores, err := OpenStores(root)
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })

	want := filepath.Join(root, "sessions-json")
	if got := stores.LeaseEpochs.Root(); filepath.Clean(got) != filepath.Clean(want) {
		t.Fatalf("lease epoch root = %q, want %q", got, want)
	}
	if stores.Leases == nil {
		t.Fatal("Stores.Leases 未装配")
	}
	epoch, err := stores.LeaseEpochs.Next("session-wiring")
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	if epoch != 1 {
		t.Fatalf("epoch = %d, want 1", epoch)
	}
	dir, err := stores.LeaseEpochs.SessionDir("session-wiring")
	if err != nil {
		t.Fatalf("session dir: %v", err)
	}
	if rel, err := filepath.Rel(want, dir); err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("epoch dir %q 不在 sessions-json 根 %q 内 (rel=%q err=%v)", dir, want, rel, err)
	}
}

// 判据 1 的跨进程加强版：3 个子进程各递增 10 次同一会话（共 30 次）。
//
// 如果 epoch 分配没有跨进程串行，两个进程会读到同一个值并写出同一个 +1，
// 最终值就小于 30。所以 `final == 30` 同时证明了"没有重复分配"与"没有丢失自增"。
func TestLeaseEpochCrossProcessIncrementsStayUnique(t *testing.T) {
	if os.Getenv("SEELEX_LEASE_EPOCH_HELPER_ROOT") != "" {
		t.Skip("helper process; 父测试负责启动")
	}
	root := t.TempDir()
	const children, perChild = 3, 10
	for i := 0; i < children; i++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLeaseEpochCrossProcessIncrementer$", "-test.v")
		cmd.Env = append(os.Environ(),
			"SEELEX_LEASE_EPOCH_HELPER_ROOT="+root,
			"SEELEX_LEASE_EPOCH_HELPER_COUNT="+strconv.Itoa(perChild),
		)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("child %d: %v\n%s", i, err, output)
		}
	}
	row, err := NewLeaseEpochStore(root).Read("session-xproc")
	if err != nil {
		t.Fatalf("read final row: %v", err)
	}
	if want := uint64(children * perChild); row.Epoch != want {
		t.Fatalf("final epoch = %d, want %d（小于期望值即跨进程分配不串行）", row.Epoch, want)
	}
}

// TestLeaseEpochCrossProcessIncrementer 是上一个测试的子进程体：只在给了根目录时执行。
func TestLeaseEpochCrossProcessIncrementer(t *testing.T) {
	root := os.Getenv("SEELEX_LEASE_EPOCH_HELPER_ROOT")
	if root == "" {
		t.Skip("only runs as a child process of TestLeaseEpochCrossProcessIncrementsStayUnique")
	}
	count, err := strconv.Atoi(os.Getenv("SEELEX_LEASE_EPOCH_HELPER_COUNT"))
	if err != nil || count <= 0 {
		t.Fatalf("helper count = %q: %v", os.Getenv("SEELEX_LEASE_EPOCH_HELPER_COUNT"), err)
	}
	epochs := NewLeaseEpochStore(root)
	for i := 0; i < count; i++ {
		if _, err := epochs.Next("session-xproc"); err != nil {
			t.Fatalf("next %d: %v", i, err)
		}
	}
}
