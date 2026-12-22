package gui

import (
	"errors"
	"strings"
	"sync"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
)

// bridge_topology.go —— UI 节点按需观察租约（view.attach / view.detach / cursor.ack）的
// Bridge / WebHost RPC 透出层（自动经 collectBridgeRPCMethods 暴露为 /api/bridge/ViewAttach 等）。

const defaultBridgeObserverID = "gui-observer"

var (
	fallbackLeaseOnce sync.Once
	fallbackLeases    *apphub.ViewLeaseManager
)

func (bridge *Bridge) viewLeasePort() contractport.ViewLeaseManager {
	if bridge != nil && bridge.deps.ViewLeases != nil {
		return bridge.deps.ViewLeases
	}
	fallbackLeaseOnce.Do(func() {
		fallbackLeases = apphub.NewViewLeaseManager(nil, nil)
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
	lease := leases.Attach(defaultBridgeObserverID, target, apphub.DefaultViewLeaseTTL)
	if fromCursor > 0 {
		if renewed, ok := leases.Renew(defaultBridgeObserverID, target, fromCursor, apphub.DefaultViewLeaseTTL); ok {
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
	lease, ok := leases.Renew(defaultBridgeObserverID, target, appliedSeq, apphub.DefaultViewLeaseTTL)
	if !ok {
		lease = leases.Attach(defaultBridgeObserverID, target, apphub.DefaultViewLeaseTTL)
		lease, _ = leases.Renew(defaultBridgeObserverID, target, appliedSeq, apphub.DefaultViewLeaseTTL)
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
