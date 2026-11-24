package dream

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDreamLeaseMutualExclusionAndDeadPIDRecovery(t *testing.T) {
	baseDir := t.TempDir()
	const workers = 16

	// 1. 16 goroutine 并发抢同一作用域租约，仅 1 个胜出。
	var winners atomic.Int32
	var heldLease Lease
	var mu sync.Mutex
	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			runID := fmt.Sprintf("run-%d", idx)
			lease, ok, err := TryAcquireLease(baseDir, ScopeProject, runID, 30*time.Second)
			if err != nil {
				t.Errorf("TryAcquireLease(%s) unexpected error: %v", runID, err)
				return
			}
			if ok {
				winners.Add(1)
				mu.Lock()
				heldLease = lease
				mu.Unlock()
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if winners.Load() != 1 {
		t.Fatalf("concurrent lease winners = %d, want 1", winners.Load())
	}

	// 2. ReleaseLease 必须核对 RunID 匹配才删除：用错误 RunID 释放不得删除锁。
	wrongLease := heldLease
	wrongLease.RunID = "wrong-run-id"
	if err := ReleaseLease(wrongLease); err != nil {
		t.Fatalf("ReleaseLease with wrong RunID returned error: %v", err)
	}
	if _, ok, err := TryAcquireLease(baseDir, ScopeProject, "challenger", 30*time.Second); err != nil || ok {
		t.Fatalf("lock should still be held after wrong-RunID release, ok=%v err=%v", ok, err)
	}

	// 用正确 RunID 释放后可再次抢锁。
	if err := ReleaseLease(heldLease); err != nil {
		t.Fatalf("ReleaseLease failed: %v", err)
	}

	// 3. 写入一个已退出 PID 的锁文件，断言下一次抢锁成功回收。
	deadPID := spawnAndWaitDeadPID(t)
	lockPath := LockPath(baseDir, ScopeProject)
	deadRecord := Lease{
		RunID:      "dead-run",
		PID:        deadPID,
		Scope:      ScopeProject,
		AcquiredAt: time.Now().UTC().Add(-10 * time.Second),
		ExpiresAt:  time.Now().UTC().Add(10 * time.Minute),
	}
	rawDead, err := json.Marshal(deadRecord)
	if err != nil {
		t.Fatalf("marshal dead lease failed: %v", err)
	}
	if err := os.WriteFile(lockPath, rawDead, 0o600); err != nil {
		t.Fatalf("write dead lock failed: %v", err)
	}

	recovered, ok, err := TryAcquireLease(baseDir, ScopeProject, "recovery-after-dead-pid", 30*time.Second)
	if err != nil {
		t.Fatalf("TryAcquireLease after dead PID failed: %v", err)
	}
	if !ok || recovered.RunID != "recovery-after-dead-pid" {
		t.Fatalf("expected dead PID lock to be recovered, ok=%v lease=%+v", ok, recovered)
	}
	if err := ReleaseLease(recovered); err != nil {
		t.Fatalf("ReleaseLease recovered failed: %v", err)
	}

	// 4. 写入一个存活 PID（当前进程）但 TTL 已过期的锁文件，断言下一次抢锁成功回收。
	expiredRecord := Lease{
		RunID:      "expired-run",
		PID:        os.Getpid(),
		Scope:      ScopeProject,
		AcquiredAt: time.Now().UTC().Add(-2 * time.Hour),
		ExpiresAt:  time.Now().UTC().Add(-1 * time.Second),
	}
	rawExpired, err := json.Marshal(expiredRecord)
	if err != nil {
		t.Fatalf("marshal expired lease failed: %v", err)
	}
	if err := os.WriteFile(lockPath, rawExpired, 0o600); err != nil {
		t.Fatalf("write expired lock failed: %v", err)
	}

	recoveredTTL, ok, err := TryAcquireLease(baseDir, ScopeProject, "recovery-after-ttl", 30*time.Second)
	if err != nil {
		t.Fatalf("TryAcquireLease after expired TTL failed: %v", err)
	}
	if !ok || recoveredTTL.RunID != "recovery-after-ttl" {
		t.Fatalf("expected expired TTL lock to be recovered, ok=%v lease=%+v", ok, recoveredTTL)
	}
	if err := ReleaseLease(recoveredTTL); err != nil {
		t.Fatalf("ReleaseLease recoveredTTL failed: %v", err)
	}
}

// spawnAndWaitDeadPID 启动一个立即退出的子进程并等待其结束，返回确定已死亡的 PID。
func spawnAndWaitDeadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Start(); err != nil {
		t.Fatalf("spawn helper process failed: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait helper process failed: %v", err)
	}
	return pid
}
