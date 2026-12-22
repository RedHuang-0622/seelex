package hub

import "github.com/RedHuang-0622/seelex/contract/dto"

// topology.go —— 泛化通信拓扑、按行并发日志拉取与 UI 视图租约的 Hub 线协议方法名与帧载荷。
const (
	MethodTopologyEdgeUpsert         = "topology.edge.upsert"
	MethodTopologyEdgeRemove         = "topology.edge.remove"
	MethodTopologyEgo                = "topology.ego"
	MethodTopologyNotify             = "topology.notify"
	MethodTopologyLogRead            = "topology.log.read"
	MethodTopologyDomainUpsert       = "topology.domain.upsert"
	MethodTopologyDomainBreakthrough = "topology.domain.breakthrough"

	MethodViewAttach = "view.attach"
	MethodViewDetach = "view.detach"
	MethodCursorAck  = "cursor.ack"
)

type TopologyEdgeRemoveParams struct {
	EdgeID string `json:"edge_id"`
}

type TopologyEgoParams struct {
	NodeID string `json:"node_id"`
}

type TopologyLogReadParams struct {
	CallerNodeID string `json:"caller_node_id"`
	SessionID    string `json:"session_id"`
	SeqFrom      uint64 `json:"seq_from"`
	SeqTo        uint64 `json:"seq_to"`
}

type TopologyDomainBreakthroughParams struct {
	DomainID string         `json:"domain_id"`
	Summary  string         `json:"summary"`
	LogRef   dto.LogPointer `json:"log_ref"`
}

type ViewAttachParams struct {
	ObserverID   string `json:"observer_id"`
	TargetNodeID string `json:"target_node_id"`
	FromCursor   uint64 `json:"from_cursor,omitempty"`
	TTLSeconds   int    `json:"ttl_seconds,omitempty"`
}

type ViewDetachParams struct {
	ObserverID   string `json:"observer_id"`
	TargetNodeID string `json:"target_node_id"`
}

type CursorAckParams struct {
	ObserverID   string `json:"observer_id"`
	TargetNodeID string `json:"target_node_id"`
	AppliedSeq   uint64 `json:"applied_seq"`
	TTLSeconds   int    `json:"ttl_seconds,omitempty"`
}
