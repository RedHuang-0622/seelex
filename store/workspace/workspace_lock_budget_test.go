package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/store/internal/filelock"
)

// TestWorkspaceIndexLockBusyThenRecovers 钉住工作区索引的有界等锁：
// 另一个持有者占着跨进程锁时，50ms 预算的写事务返回"忙，可重试"而不是
// 无限期阻塞；释放后同一事务能正常拿到锁。
//
// 生产 CRUD（Create/BindSession/UnbindSession/Delete/UpdateGitRemote）没有 ctx
// 入参，走 withMutationLocked → background + filelock.DefaultAcquireBudget（2s）：
// 同一份有界逻辑，只是预算取缺省值。
func TestWorkspaceIndexLockBusyThenRecovers(t *testing.T) {
	repo, err := NewRepoWithStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewRepoWithStore: %v", err)
	}
	lockPath := repo.savePath + ".lock"

	held := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_ = filelock.WithPath(lockPath, func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = repo.withMutationLockedContext(ctx, func() error { return nil })
	elapsed := time.Since(start)
	if !errors.Is(err, filelock.ErrBusy) {
		t.Fatalf("持锁期间写事务 err = %v, want ErrBusy", err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("等锁用了 %s，预算 50ms 未生效", elapsed)
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		retryCtx, retryCancel := context.WithTimeout(context.Background(), filelock.DefaultAcquireBudget)
		err = repo.withMutationLockedContext(retryCtx, func() error { return nil })
		retryCancel()
		if err == nil {
			return
		}
		if !errors.Is(err, filelock.ErrBusy) {
			t.Fatalf("释放后写事务 err = %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("锁释放后仍在预算内拿不到：%v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
