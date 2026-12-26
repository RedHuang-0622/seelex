package gui

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// bridge_topology.go —— UI 节点按需观察租约（view.attach / view.detach / cursor.ack）的
// Bridge / WebHost RPC 透出层（自动经 collectBridgeRPCMethods 暴露为 /api/bridge/ViewAttach 等）。

const (
	defaultBridgeObserverID   = "gui-observer"
	defaultBridgeViewLeaseTTL = 30 * time.Second
)

// localViewLeaseStore 是 deps.ViewLeases 未注入时的进程内轻量兜底实现。
// 只保留 UI 本地租约状态（不承载 hub 路由或事件扇出），使 ./gui 生产闭包不依赖 application/hub。
type localViewLeaseStore struct {
	mu     sync.Mutex
	leases map[string]dto.ViewLease
}

func newLocalViewLeaseStore() *localViewLeaseStore {
	return &localViewLeaseStore{leases: make(map[string]dto.ViewLease)}
}

func localLeaseKey(observerID, targetNodeID string) string {
	return observerID + "\x00" + targetNodeID
}

func normalizeLocalLeaseTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return defaultBridgeViewLeaseTTL
	}
	return ttl
}

func (s *localViewLeaseStore) Attach(observerID, targetNodeID string, ttl time.Duration) dto.ViewLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := localLeaseKey(observerID, targetNodeID)
	now := time.Now().UTC()
	lease, exists := s.leases[key]
	if !exists {
		lease = dto.ViewLease{
			ObserverID:   observerID,
			TargetNodeID: targetNodeID,
		}
	}
	lease.ExpiresAt = now.Add(normalizeLocalLeaseTTL(ttl))
	s.leases[key] = lease
	return lease
}

func (s *localViewLeaseStore) Renew(observerID, targetNodeID string, appliedSeq uint64, ttl time.Duration) (dto.ViewLease, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := localLeaseKey(observerID, targetNodeID)
	lease, exists := s.leases[key]
	if !exists {
		return dto.ViewLease{}, false
	}
	if appliedSeq > lease.AppliedSeq {
		lease.AppliedSeq = appliedSeq
	}
	lease.ExpiresAt = time.Now().UTC().Add(normalizeLocalLeaseTTL(ttl))
	s.leases[key] = lease
	return lease, true
}

func (s *localViewLeaseStore) Detach(observerID, targetNodeID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.leases, localLeaseKey(observerID, targetNodeID))
}

func (s *localViewLeaseStore) IsActive(observerID, targetNodeID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	lease, exists := s.leases[localLeaseKey(observerID, targetNodeID)]
	if !exists {
		return false
	}
	return lease.ExpiresAt.After(time.Now().UTC())
}

func (s *localViewLeaseStore) SweepExpired(now time.Time) []dto.ViewLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var expired []dto.ViewLease
	for key, lease := range s.leases {
		if !lease.ExpiresAt.After(now) {
			expired = append(expired, lease)
			delete(s.leases, key)
		}
	}
	return expired
}

var (
	fallbackLeaseOnce sync.Once
	fallbackLeases    *localViewLeaseStore
)

func (bridge *Bridge) viewLeasePort() ViewLeasePort {
	if bridge != nil && bridge.deps.ViewLeases != nil {
		return bridge.deps.ViewLeases
	}
	fallbackLeaseOnce.Do(func() {
		fallbackLeases = newLocalViewLeaseStore()
	})
	return fallbackLeases
}

// ViewAttach 建立/刷新前端对指定节点（session/dot/worker/subagent）的按需观察租约。
// 对应 HTTP RPC：POST /api/bridge/ViewAttach {"args":[nodeID, fromCursor]}
func (bridge *Bridge) ViewAttach(nodeID string, fromCursor uint64) (dto.ViewLease, error) {
	target := strings.TrimSpace(nodeID)
	if target == "" {
		return dto.ViewLease{}, errors.New("gui: view.attach nodeID is required")
	}
	leases := bridge.viewLeasePort()
	lease := leases.Attach(defaultBridgeObserverID, target, defaultBridgeViewLeaseTTL)
	if fromCursor > 0 {
		if renewed, ok := leases.Renew(defaultBridgeObserverID, target, fromCursor, defaultBridgeViewLeaseTTL); ok {
			lease = renewed
		}
	}
	return lease, nil
}

// ViewDetach 主动释放指定节点的观察租约（由前端 UIViewLRU 淘汰或显式关闭触发）。
// 对应 HTTP RPC：POST /api/bridge/ViewDetach {"args":[nodeID]}
func (bridge *Bridge) ViewDetach(nodeID string) error {
	target := strings.TrimSpace(nodeID)
	if target == "" {
		return errors.New("gui: view.detach nodeID is required")
	}
	bridge.viewLeasePort().Detach(defaultBridgeObserverID, target)
	return nil
}

// CursorAck 响应前端节流回执：单包同时完成确认送达、推进游标水位与续租 30s Lease。
// 对应 HTTP RPC：POST /api/bridge/CursorAck {"args":[nodeID, appliedSeq]}
func (bridge *Bridge) CursorAck(nodeID string, appliedSeq uint64) (dto.ViewLease, error) {
	target := strings.TrimSpace(nodeID)
	if target == "" {
		return dto.ViewLease{}, errors.New("gui: cursor.ack nodeID is required")
	}
	leases := bridge.viewLeasePort()
	lease, ok := leases.Renew(defaultBridgeObserverID, target, appliedSeq, defaultBridgeViewLeaseTTL)
	if !ok {
		lease = leases.Attach(defaultBridgeObserverID, target, defaultBridgeViewLeaseTTL)
		lease, _ = leases.Renew(defaultBridgeObserverID, target, appliedSeq, defaultBridgeViewLeaseTTL)
	}
	return lease, nil
}

// ViewLeaseActive 查询指定节点在当前 GUI 观察者下是否处于活跃租约状态（诊断/测试读面）。
func (bridge *Bridge) ViewLeaseActive(nodeID string) bool {
	target := strings.TrimSpace(nodeID)
	if target == "" {
		return false
	}
	return bridge.viewLeasePort().IsActive(defaultBridgeObserverID, target)
}

// SweepExpiredViewLeases 清理已过期租约（运维/测试辅助）。
func (bridge *Bridge) SweepExpiredViewLeases() int {
	return len(bridge.viewLeasePort().SweepExpired(time.Now().UTC()))
}
