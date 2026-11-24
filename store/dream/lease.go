package dream

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// Lease 表示一次 Dream 执行持有的排他租约。
type Lease struct {
	RunID      string    `json:"run_id"`
	PID        int       `json:"pid"`
	Scope      string    `json:"scope"`
	AcquiredAt time.Time `json:"acquired_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Path       string    `json:"-"`
}

// TryAcquireLease 尝试以 O_CREATE|O_EXCL 原子获取作用域的 Dream 排他租约锁。
// 若锁文件已存在：仅当旧锁已过期（now.After(ExpiresAt)）、持有进程已退出（!pidAlive(PID)）
// 或锁文件内容损坏时，才安全回收并重试一次抢锁；否则返回 (Lease{}, false, nil)。
func TryAcquireLease(baseDir, scope, runID string, ttl time.Duration) (Lease, bool, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return Lease{}, false, err
	}
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return Lease{}, false, errors.New("dream: run_id 不能为空")
	}
	if ttl <= 0 {
		return Lease{}, false, errors.New("dream: lease ttl 必须大于 0")
	}

	dir := Dir(baseDir, normalized)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Lease{}, false, err
	}

	now := time.Now().UTC()
	lockPath := LockPath(baseDir, normalized)
	lease := Lease{
		RunID:      runID,
		PID:        os.Getpid(),
		Scope:      normalized,
		AcquiredAt: now,
		ExpiresAt:  now.Add(ttl),
		Path:       lockPath,
	}
	data, err := json.MarshalIndent(lease, "", "  ")
	if err != nil {
		return Lease{}, false, fmt.Errorf("dream: encode lease: %w", err)
	}
	data = append(data, '\n')

	acquired, err := tryCreateExclusive(lockPath, data)
	if err != nil {
		return Lease{}, false, err
	}
	if acquired {
		return lease, true, nil
	}

	// 锁已存在：检查是否过期或持有进程已死亡。
	stale, err := isLeaseStale(lockPath, now)
	if err != nil {
		return Lease{}, false, err
	}
	if !stale {
		return Lease{}, false, nil
	}

	if err := os.Remove(lockPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Lease{}, false, err
	}

	acquired, err = tryCreateExclusive(lockPath, data)
	if err != nil {
		return Lease{}, false, err
	}
	if !acquired {
		return Lease{}, false, nil
	}
	return lease, true, nil
}

// ReleaseLease 释放已持有的租约；仅当磁盘上的 RunID 与传入 lease.RunID 匹配时才删除锁文件。
func ReleaseLease(lease Lease) error {
	if strings.TrimSpace(lease.Path) == "" || strings.TrimSpace(lease.RunID) == "" {
		return errors.New("dream: invalid lease")
	}
	raw, err := storeroot.ReadSharedFile(lease.Path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	var onDisk Lease
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		return fmt.Errorf("dream: decode lease on release: %w", err)
	}
	if onDisk.RunID != lease.RunID {
		return nil
	}
	if err := os.Remove(lease.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func tryCreateExclusive(lockPath string, data []byte) (bool, error) {
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, err
	}
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		_ = os.Remove(lockPath)
		return false, writeErr
	}
	if closeErr != nil {
		_ = os.Remove(lockPath)
		return false, closeErr
	}
	return true, nil
}

func isLeaseStale(lockPath string, now time.Time) (bool, error) {
	raw, err := storeroot.ReadSharedFile(lockPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// 刚被释放，视为可重新抢占。
			return true, nil
		}
		return false, err
	}
	var old Lease
	if err := json.Unmarshal(raw, &old); err != nil {
		// 锁文件损坏视为陈旧可回收。
		return true, nil
	}
	if !old.ExpiresAt.IsZero() && now.After(old.ExpiresAt) {
		return true, nil
	}
	if !pidAlive(old.PID) {
		return true, nil
	}
	return false, nil
}
