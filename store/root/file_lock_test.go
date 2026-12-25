package root

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestWithFileLockConcurrentStress 验证 16 个 goroutine 并发经 WithFileLock 向共享文件
// 读-改-写追加记录时零损坏、零丢行。
func TestWithFileLockConcurrentStress(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "memory.lock")
	dataPath := filepath.Join(dir, "shared.log")

	const (
		goroutines = 16
		perWorker  = 25
	)

	var wg sync.WaitGroup
	errCh := make(chan error, goroutines*perWorker)

	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				err := WithFileLock(ctx, lockPath, func() error {
					existing, err := os.ReadFile(dataPath)
					if err != nil && !errors.Is(err, os.ErrNotExist) {
						return err
					}
					line := fmt.Sprintf("w%02d-i%02d\n", worker, i)
					next := append(existing, line...)
					return os.WriteFile(dataPath, next, 0o600)
				})
				cancel()
				if err != nil {
					errCh <- fmt.Errorf("worker %d iter %d: %w", worker, i, err)
					return
				}
			}
		}(g)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(dataPath)
	if err != nil {
		t.Fatalf("read shared log: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	wantTotal := goroutines * perWorker
	if len(lines) != wantTotal {
		t.Fatalf("line count = %d, want %d", len(lines), wantTotal)
	}
	seen := make(map[string]struct{}, wantTotal)
	for _, line := range lines {
		if _, dup := seen[line]; dup {
			t.Fatalf("duplicate line detected: %q", line)
		}
		seen[line] = struct{}{}
	}
}

// TestLockFileExclusiveContextTimeout 验证持锁期间另一请求方严格按 ctx 超时返回，不死等。
func TestLockFileExclusiveContextTimeout(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "sub", "timeout.lock")

	unlock, err := LockFileExclusive(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("initial lock failed: %v", err)
	}
	defer func() {
		if err := unlock(); err != nil {
			t.Errorf("initial unlock failed: %v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err = LockFileExclusive(ctx, lockPath)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if elapsed < 40*time.Millisecond {
		t.Fatalf("returned too early (%s), lock may not have contended", elapsed)
	}
}

// TestLockFileExclusiveUnlockAndRelock 验证解锁幂等性以及解锁后立即重锁成功。
func TestLockFileExclusiveUnlockAndRelock(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "relock.lock")

	unlock1, err := LockFileExclusive(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("first lock failed: %v", err)
	}
	if err := unlock1(); err != nil {
		t.Fatalf("first unlock failed: %v", err)
	}
	// 幂等二次调用不得报错
	if err := unlock1(); err != nil {
		t.Fatalf("second idempotent unlock failed: %v", err)
	}

	unlock2, err := LockFileExclusive(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("re-lock after unlock failed: %v", err)
	}
	if err := unlock2(); err != nil {
		t.Fatalf("second unlock failed: %v", err)
	}
}

// TestLockFileExclusivePreCanceledContext 验证已取消 ctx 立即返回错误且不抢锁。
func TestLockFileExclusivePreCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	lockPath := filepath.Join(t.TempDir(), "canceled.lock")
	if _, err := LockFileExclusive(ctx, lockPath); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
