package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
)

// topology_rpc.go —— 泛化通信拓扑、按行并发日志拉取与 UI 视图租约的板侧 RPC 处理器。

func (s *Server) topologyRouterPort() (contractport.TopologyRouter, *contracthub.ProtocolError) {
	if s.opts.TopologyRouter == nil {
		return nil, protocolError(contracthub.ErrCodeCapabilityMissing,
			"本板未装配泛化通信拓扑路由器（TopologyRouter）",
			"在 hub Options 注入 TopologyRouter 后再调用 topology.* 方法")
	}
	return s.opts.TopologyRouter, nil
}

func (s *Server) topologyLogPort() (contractport.TopologyLogReader, *contracthub.ProtocolError) {
	if s.opts.TopologyLogs == nil {
		return nil, protocolError(contracthub.ErrCodeCapabilityMissing,
			"本板未装配拓扑按行日志读面（TopologyLogs）",
			"在 hub Options 注入 TopologyLogs 后再调用 topology.log.read")
	}
	return s.opts.TopologyLogs, nil
}

func (s *Server) viewLeasePort() (contractport.ViewLeaseManager, *contracthub.ProtocolError) {
	if s.opts.ViewLeases == nil {
		return nil, protocolError(contracthub.ErrCodeCapabilityMissing,
			"本板未装配 UI 视图租约管理器（ViewLeases）",
			"在 hub Options 注入 ViewLeases 后再调用 view.attach / view.detach / cursor.ack")
	}
	return s.opts.ViewLeases, nil
}

func handleTopologyEdgeUpsert(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	router, refused := s.topologyRouterPort()
	if refused != nil {
		return nil, refused
	}
	var edge dto.TopologyEdge
	if err := json.Unmarshal(paramsOrEmpty(frame), &edge); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "topology.edge.upsert 参数无法解析: "+err.Error(), "")
	}
	if err := router.UpsertEdge(ctx, edge); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "检查 from_node_id / to_node_id / mode / delivery")
	}
	return map[string]any{"ok": true}, nil
}

func handleTopologyEdgeRemove(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	router, refused := s.topologyRouterPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.TopologyEdgeRemoveParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "topology.edge.remove 参数无法解析: "+err.Error(), "")
	}
	if err := router.RemoveEdge(ctx, params.EdgeID); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "提供 edge_id")
	}
	return map[string]any{"ok": true}, nil
}

func handleTopologyEgo(_ context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	router, refused := s.topologyRouterPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.TopologyEgoParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "topology.ego 参数无法解析: "+err.Error(), "")
	}
	return router.ProjectEgo(params.NodeID), nil
}

func handleTopologyNotify(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	router, refused := s.topologyRouterPort()
	if refused != nil {
		return nil, refused
	}
	var env dto.NotificationEnvelope
	if err := json.Unmarshal(paramsOrEmpty(frame), &env); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "topology.notify 参数无法解析: "+err.Error(), "")
	}
	report, err := router.Route(ctx, env)
	if err != nil {
		switch {
		case errors.Is(err, apphub.ErrEdgeForbidden):
			return nil, protocolError(dto.ErrCodeEdgeForbidden, err.Error(), "先登记出边再路由通知")
		case errors.Is(err, apphub.ErrEchoBroadcastForbidden):
			return nil, protocolError(dto.ErrCodeEchoBroadcastForbidden, err.Error(), "广播触发的回合禁止二次广播")
		default:
			return nil, protocolError(LocalCodeBadFrame, err.Error(), "")
		}
	}
	return report, nil
}

func handleTopologyLogRead(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	reader, refused := s.topologyLogPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.TopologyLogReadParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "topology.log.read 参数无法解析: "+err.Error(), "")
	}
	slice, err := reader.ReadRange(ctx, params.CallerNodeID, params.SessionID, params.SeqFrom, params.SeqTo)
	if err != nil {
		switch {
		case errors.Is(err, apphub.ErrEdgeForbidden):
			return nil, protocolError(dto.ErrCodeEdgeForbidden, err.Error(), "调用方与目标会话之间没有有效拓扑边")
		case errors.Is(err, apphub.ErrLogTrimmed):
			return nil, protocolError(dto.ErrCodeLogTrimmed, err.Error(), "请求区间早于 watermark（已被 LRU 裁剪），请改读 >= watermark")
		default:
			return nil, protocolError(LocalCodeReadFailed, err.Error(), "")
		}
	}
	return slice, nil
}

func handleTopologyDomainUpsert(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	router, refused := s.topologyRouterPort()
	if refused != nil {
		return nil, refused
	}
	var swarm dto.DomainSwarm
	if err := json.Unmarshal(paramsOrEmpty(frame), &swarm); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "topology.domain.upsert 参数无法解析: "+err.Error(), "")
	}
	if err := router.UpsertDomainSwarm(ctx, swarm); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "")
	}
	return map[string]any{"ok": true}, nil
}

func handleTopologyDomainBreakthrough(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	router, refused := s.topologyRouterPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.TopologyDomainBreakthroughParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "topology.domain.breakthrough 参数无法解析: "+err.Error(), "")
	}
	report, err := router.NotifyDomainBreakthrough(ctx, params.DomainID, params.Summary, params.LogRef)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "")
	}
	return report, nil
}

func handleViewAttach(_ context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	leases, refused := s.viewLeasePort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.ViewAttachParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "view.attach 参数无法解析: "+err.Error(), "")
	}
	observerID := strings.TrimSpace(params.ObserverID)
	if observerID == "" && conn != nil {
		observerID, _ = conn.observerState()
	}
	targetID := strings.TrimSpace(params.TargetNodeID)
	if observerID == "" || targetID == "" {
		return nil, protocolError(LocalCodeBadFrame, "view.attach 需要 observer_id 与 target_node_id", "")
	}
	ttl := time.Duration(params.TTLSeconds) * time.Second
	lease := leases.Attach(observerID, targetID, ttl)
	return lease, nil
}

func handleViewDetach(_ context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	leases, refused := s.viewLeasePort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.ViewDetachParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "view.detach 参数无法解析: "+err.Error(), "")
	}
	observerID := strings.TrimSpace(params.ObserverID)
	if observerID == "" && conn != nil {
		observerID, _ = conn.observerState()
	}
	targetID := strings.TrimSpace(params.TargetNodeID)
	if observerID == "" || targetID == "" {
		return nil, protocolError(LocalCodeBadFrame, "view.detach 需要 observer_id 与 target_node_id", "")
	}
	leases.Detach(observerID, targetID)
	return map[string]any{"detached": true, "observer_id": observerID, "target_node_id": targetID}, nil
}

func handleCursorAck(_ context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	leases, refused := s.viewLeasePort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.CursorAckParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "cursor.ack 参数无法解析: "+err.Error(), "")
	}
	observerID := strings.TrimSpace(params.ObserverID)
	if observerID == "" && conn != nil {
		observerID, _ = conn.observerState()
	}
	targetID := strings.TrimSpace(params.TargetNodeID)
	if observerID == "" || targetID == "" {
		return nil, protocolError(LocalCodeBadFrame, "cursor.ack 需要 observer_id 与 target_node_id", "")
	}
	ttl := time.Duration(params.TTLSeconds) * time.Second
	lease, ok := leases.Renew(observerID, targetID, params.AppliedSeq, ttl)
	if !ok {
		// 若租约尚未建档或刚过期，按幂等续租语义自动补建，避免偶发抖动丢流。
		lease = leases.Attach(observerID, targetID, ttl)
		lease, _ = leases.Renew(observerID, targetID, params.AppliedSeq, ttl)
	}
	return lease, nil
}
