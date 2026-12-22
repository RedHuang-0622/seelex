package hub

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
)

// DefaultViewLeaseTTL 是 UI 节点按需观察租约的默认生存期：
// 活跃观察期间前端通过节流 cursor.ack 续租；浏览器崩溃未发 detach 时到期自动摘边。
const DefaultViewLeaseTTL = 30 * time.Second

type leaseKey struct {
	observerID   string
	targetNodeID string
}

// ViewLeaseManager 实现 contract/port.ViewLeaseManager（D6：UI 节点按需租约门禁）。
// 全部外部回调（OnExpire）严格在锁外执行；绝不阻塞后端 Session LRU 淘汰。
type ViewLeaseManager struct {
	mu       sync.RWMutex
	leases   map[leaseKey]dto.ViewLease
	now      func() time.Time
	onExpire func(dto.ViewLease)
}

var _ contractport.ViewLeaseManager = (*ViewLeaseManager)(nil)

// NewViewLeaseManager 构造 UI 视图租约管理器。
func NewViewLeaseManager(now func() time.Time, onExpire func(dto.ViewLease)) *ViewLeaseManager {
	if now == nil {
		now = time.Now
	}
	return &ViewLeaseManager{
		leases:   make(map[leaseKey]dto.ViewLease),
		now:      now,
		onExpire: onExpire,
	}
}

func normalizeLeaseTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return DefaultViewLeaseTTL
	}
	return ttl
}

// Attach 建立或刷新 observerID 对 targetNodeID 的观察租约。
func (m *ViewLeaseManager) Attach(observerID, targetNodeID string, ttl time.Duration) dto.ViewLease {
	obs := strings.TrimSpace(observerID)
	target := strings.TrimSpace(targetNodeID)
	now := m.now().UTC()
	ttl = normalizeLeaseTTL(ttl)

	m.mu.Lock()
	key := leaseKey{observerID: obs, targetNodeID: target}
	prev, existed := m.leases[key]
	lease := dto.ViewLease{
		ObserverID:   obs,
		TargetNodeID: target,
		AttachedAt:   now,
		ExpiresAt:    now.Add(ttl),
	}
	if existed {
		lease.AttachedAt = prev.AttachedAt
		lease.AppliedSeq = prev.AppliedSeq
	}
	m.leases[key] = lease
	m.mu.Unlock()
	return lease
}

// Renew 响应前端 cursor.ack：单调推进 AppliedSeq 并同步续租 TTL。
func (m *ViewLeaseManager) Renew(observerID, targetNodeID string, appliedSeq uint64, ttl time.Duration) (dto.ViewLease, bool) {
	obs := strings.TrimSpace(observerID)
	target := strings.TrimSpace(targetNodeID)
	now := m.now().UTC()
	ttl = normalizeLeaseTTL(ttl)

	m.mu.Lock()
	key := leaseKey{observerID: obs, targetNodeID: target}
	lease, ok := m.leases[key]
	if !ok {
		m.mu.Unlock()
		return dto.ViewLease{}, false
	}
	if appliedSeq > lease.AppliedSeq {
		lease.AppliedSeq = appliedSeq
	}
	lease.ExpiresAt = now.Add(ttl)
	m.leases[key] = lease
	m.mu.Unlock()
	return lease, true
}

// Detach 立即摘除指定观察租约（由前端 UIViewLRU 淘汰或显式关闭触发）。
func (m *ViewLeaseManager) Detach(observerID, targetNodeID string) {
	key := leaseKey{observerID: strings.TrimSpace(observerID), targetNodeID: strings.TrimSpace(targetNodeID)}
	m.mu.Lock()
	delete(m.leases, key)
	m.mu.Unlock()
}

// IsActive 判断观察者对目标节点是否持有未过期的有效租约。
func (m *ViewLeaseManager) IsActive(observerID, targetNodeID string) bool {
	key := leaseKey{observerID: strings.TrimSpace(observerID), targetNodeID: strings.TrimSpace(targetNodeID)}
	now := m.now().UTC()
	m.mu.RLock()
	lease, ok := m.leases[key]
	m.mu.RUnlock()
	return ok && now.Before(lease.ExpiresAt)
}

// ActiveObservers 返回当前对 targetNodeID 持有有效租约的全部 observerID（升序去重）。
func (m *ViewLeaseManager) ActiveObservers(targetNodeID string) []string {
	target := strings.TrimSpace(targetNodeID)
	now := m.now().UTC()
	m.mu.RLock()
	var out []string
	for key, lease := range m.leases {
		if key.targetNodeID == target && now.Before(lease.ExpiresAt) {
			out = append(out, key.observerID)
		}
	}
	m.mu.RUnlock()
	sort.Strings(out)
	return out
}

// SweepExpired 清理所有已过期租约并在锁外逐条通知 onExpire 回调。
func (m *ViewLeaseManager) SweepExpired(now time.Time) []dto.ViewLease {
	if now.IsZero() {
		now = m.now().UTC()
	}
	m.mu.Lock()
	var expired []dto.ViewLease
	for key, lease := range m.leases {
		if !now.Before(lease.ExpiresAt) {
			expired = append(expired, lease)
			delete(m.leases, key)
		}
	}
	cb := m.onExpire
	m.mu.Unlock()

	if cb != nil {
		for _, lease := range expired {
			cb(lease)
		}
	}
	return expired
}
