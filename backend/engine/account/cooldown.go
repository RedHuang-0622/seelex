package account

import (
	"sync"
	"time"
)

const (
	// DefaultQuotaCooldown 是账号因额度耗尽（如 HTTP 402）进入冷却的默认时长，
	// 避免后续请求立即再次撞向同一无额度账号。
	DefaultQuotaCooldown = 5 * time.Minute
	// DefaultAuthCooldown 是账号因凭据被拒（如 HTTP 401）进入冷却的默认时长。
	DefaultAuthCooldown = 5 * time.Minute
)

// CooldownTracker 记录因资格失败（额度耗尽 / 凭据被拒）暂时不可用的账号冷却窗口。
// 线程安全；仅做请求级路由避让，不修改账号池的永久 Disabled 状态。
type CooldownTracker struct {
	mu            sync.Mutex
	until         map[string]time.Time
	quotaDuration time.Duration
	authDuration  time.Duration
	now           func() time.Time
}

// NewCooldownTracker 构造账号冷却追踪器（默认 5 分钟冷却）。
func NewCooldownTracker() *CooldownTracker {
	return &CooldownTracker{
		until:         make(map[string]time.Time),
		quotaDuration: DefaultQuotaCooldown,
		authDuration:  DefaultAuthCooldown,
		now:           time.Now,
	}
}

// RecordFailure 在账号发生资格失败（FailureQuota / FailureAuth）时将其置入冷却窗口。
// FailureNone 或空 accountID 不记录。
func (t *CooldownTracker) RecordFailure(accountID string, kind FailureKind) {
	if t == nil || accountID == "" || kind == FailureNone {
		return
	}
	duration := t.durationFor(kind)
	if duration <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.until == nil {
		t.until = make(map[string]time.Time)
	}
	t.until[accountID] = t.now().Add(duration)
}

// Clear 清除指定账号的冷却状态（调用成功、账号编辑替换或移除时调用）。
func (t *CooldownTracker) Clear(accountID string) {
	if t == nil || accountID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.until, accountID)
}

// IsCoolingDown 报告指定账号当前是否仍在冷却期内（已过期条目会顺手清理）。
func (t *CooldownTracker) IsCoolingDown(accountID string) bool {
	if t == nil || accountID == "" {
		return false
	}
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	exp, ok := t.until[accountID]
	if !ok {
		return false
	}
	if !now.Before(exp) {
		delete(t.until, accountID)
		return false
	}
	return true
}

// CoolingDownIDs 返回当前仍在冷却期内的账号 ID 集合快照。
func (t *CooldownTracker) CoolingDownIDs() map[string]bool {
	if t == nil {
		return nil
	}
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.until) == 0 {
		return nil
	}
	out := make(map[string]bool)
	for id, exp := range t.until {
		if now.Before(exp) {
			out[id] = true
		} else {
			delete(t.until, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (t *CooldownTracker) durationFor(kind FailureKind) time.Duration {
	switch kind {
	case FailureQuota:
		return t.quotaDuration
	case FailureAuth:
		return t.authDuration
	default:
		return 0
	}
}
