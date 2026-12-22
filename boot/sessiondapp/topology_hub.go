package sessiondapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
)

// topology_hub.go —— 泛化通信拓扑（TopologyRouter）与按行并发日志拉取（TopologyLogReader）
// 在 sessiond / dot-sessiond 宿主侧的薄 RPC 适配器。
//
// 复用与 child_sessions_hub.go 相同的 hubCaller（host.HostConnection() 在 host.register
// 之后绑定），不另起连接、不复制路由逻辑，所有路由与鉴权判据唯一落在 Hub 侧。

var (
	_ contractport.TopologyRouter    = (*topologyHubAdapter)(nil)
	_ contractport.TopologyLogReader = (*topologyHubAdapter)(nil)
)

type topologyHubAdapter struct {
	mu     sync.RWMutex
	caller hubCaller
}

func newTopologyHubAdapter() *topologyHubAdapter {
	return &topologyHubAdapter{}
}

func (a *topologyHubAdapter) BindHub(caller hubCaller) {
	a.mu.Lock()
	a.caller = caller
	a.mu.Unlock()
}

func (a *topologyHubAdapter) hub() (hubCaller, error) {
	a.mu.RLock()
	caller := a.caller
	a.mu.RUnlock()
	if caller == nil {
		return nil, errors.New("拓扑通信端口尚未连接 hub（宿主尚未完成 host.register）")
	}
	return caller, nil
}

// UpsertNode 在宿主侧为只读空实现：节点元数据由 Hub 在 host.register / topology.edge.upsert 时权威维护。
func (a *topologyHubAdapter) UpsertNode(dto.TopologyNode) {}

func (a *topologyHubAdapter) UpsertEdge(_ context.Context, edge dto.TopologyEdge) error {
	caller, err := a.hub()
	if err != nil {
		return err
	}
	return caller.Call(contracthub.MethodTopologyEdgeUpsert, edge, nil)
}

func (a *topologyHubAdapter) RemoveEdge(_ context.Context, edgeID string) error {
	caller, err := a.hub()
	if err != nil {
		return err
	}
	return caller.Call(contracthub.MethodTopologyEdgeRemove, contracthub.TopologyEdgeRemoveParams{
		EdgeID: strings.TrimSpace(edgeID),
	}, nil)
}

func (a *topologyHubAdapter) ProjectEgo(nodeID string) dto.EgoTopologyView {
	caller, err := a.hub()
	if err != nil {
		return dto.EgoTopologyView{Self: dto.TopologyNode{ID: strings.TrimSpace(nodeID)}}
	}
	var out dto.EgoTopologyView
	if err := caller.Call(contracthub.MethodTopologyEgo, contracthub.TopologyEgoParams{
		NodeID: strings.TrimSpace(nodeID),
	}, &out); err != nil {
		return dto.EgoTopologyView{Self: dto.TopologyNode{ID: strings.TrimSpace(nodeID)}}
	}
	return out
}

func (a *topologyHubAdapter) Route(_ context.Context, env dto.NotificationEnvelope) (dto.RouteReport, error) {
	caller, err := a.hub()
	if err != nil {
		return dto.RouteReport{}, err
	}
	var report dto.RouteReport
	if err := caller.Call(contracthub.MethodTopologyNotify, env, &report); err != nil {
		return dto.RouteReport{}, fmt.Errorf("topology.notify 失败: %w", err)
	}
	return report, nil
}

func (a *topologyHubAdapter) UpsertDomainSwarm(_ context.Context, swarm dto.DomainSwarm) error {
	caller, err := a.hub()
	if err != nil {
		return err
	}
	if err := caller.Call(contracthub.MethodTopologyDomainUpsert, swarm, nil); err != nil {
		return fmt.Errorf("topology.domain.upsert 失败: %w", err)
	}
	return nil
}

func (a *topologyHubAdapter) NotifyDomainBreakthrough(_ context.Context, domainID, summary string, logRef dto.LogPointer) (dto.RouteReport, error) {
	caller, err := a.hub()
	if err != nil {
		return dto.RouteReport{}, err
	}
	var report dto.RouteReport
	if err := caller.Call(contracthub.MethodTopologyDomainBreakthrough, contracthub.TopologyDomainBreakthroughParams{
		DomainID: strings.TrimSpace(domainID),
		Summary:  summary,
		LogRef:   logRef,
	}, &report); err != nil {
		return dto.RouteReport{}, fmt.Errorf("topology.domain.breakthrough 失败: %w", err)
	}
	return report, nil
}

func (a *topologyHubAdapter) CanRead(callerNodeID, targetSessionID string) bool {
	caller := strings.TrimSpace(callerNodeID)
	target := strings.TrimSpace(targetSessionID)
	if caller == "" || target == "" {
		return false
	}
	if caller == target {
		return true
	}
	ego := a.ProjectEgo(caller)
	for _, edge := range ego.Inbound {
		if strings.TrimSpace(edge.FromNodeID) == target {
			return true
		}
	}
	return false
}

func (a *topologyHubAdapter) ReadRange(_ context.Context, callerNodeID, sessionID string, seqFrom, seqTo uint64) (dto.ReadLogSlice, error) {
	caller, err := a.hub()
	if err != nil {
		return dto.ReadLogSlice{}, err
	}
	var slice dto.ReadLogSlice
	if err := caller.Call(contracthub.MethodTopologyLogRead, contracthub.TopologyLogReadParams{
		CallerNodeID: strings.TrimSpace(callerNodeID),
		SessionID:    strings.TrimSpace(sessionID),
		SeqFrom:      seqFrom,
		SeqTo:        seqTo,
	}, &slice); err != nil {
		return dto.ReadLogSlice{}, fmt.Errorf("topology.log.read 失败: %w", err)
	}
	return slice, nil
}
