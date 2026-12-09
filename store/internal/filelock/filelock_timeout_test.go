package filelock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestAcquireContextBusyThenAcquiresAfterRelease 钉住跨进程锁的有界等待：
// 一个持有者占着锁时，50ms 预算的 AcquireContext 返回 ErrBusy（忙，可重试）；
// 释放后同一句柄能拿到锁并正常解锁。
func TestLockAcquireContextBusyThenAcquiresAfterRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.lock")

	held := make(chan struct{})
	release := make(chan struct{})
	holderDone := make(chan struct{})
	go func() {
		defer close(holderDone)
		_ = WithPath(path, func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open lock file: %v", err)
	}
	defer file.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = AcquireContext(ctx, file)
	elapsed := time.Since(start)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("持锁期间 AcquireContext err = %v, want ErrBusy", err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("等锁用了 %s，50ms 预算未生效", elapsed)
	}

	close(release)
	<-holderDone

	acquireCtx, acquireCancel := context.WithTimeout(context.Background(), DefaultAcquireBudget)
	defer acquireCancel()
	if err := AcquireContext(acquireCtx, file); err != nil {
		t.Fatalf("释放后 AcquireContext: %v", err)
	}
	if err := UnlockHandle(file); err != nil {
		t.Fatalf("UnlockHandle: %v", err)
	}
}

// TestWithPathContextReturnsBusy 钉住路径级有界锁的同一份判据。
func TestLockWithPathContextReturnsBusy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.lock")
	held := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_ = WithPath(path, func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := WithPathContext(ctx, path, func() error { return nil }); !errors.Is(err, ErrBusy) {
		t.Fatalf("WithPathContext err = %v, want ErrBusy", err)
	}
}
