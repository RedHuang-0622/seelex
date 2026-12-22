package port

import (
	"context"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// topology_messaging.go —— 泛化通信拓扑、按行日志读取与 UI 视图租约的零依赖窄端口。
// 消费方只依赖本包接口，具体实现留在 application/hub 与 store 装配层。

// TopologyRouter 是 Hub 侧泛化通信拓扑路由与 DomainSwarm 治理的窄端口。
type TopologyRouter interface {
	UpsertNode(node dto.TopologyNode)
	UpsertEdge(ctx context.Context, edge dto.TopologyEdge) error
	RemoveEdge(ctx context.Context, edgeID string) error
	UpsertDomainSwarm(ctx context.Context, swarm dto.DomainSwarm) error
	Route(ctx context.Context, env dto.NotificationEnvelope) (dto.RouteReport, error)
	NotifyDomainBreakthrough(ctx context.Context, domainID, summary string, logRef dto.LogPointer) (dto.RouteReport, error)
	CanRead(callerNodeID, targetSessionID string) bool
	ProjectEgo(nodeID string) dto.EgoTopologyView
}

// TopologyLogReader 是按不可变区间 [seqFrom, seqTo] 并发拉取上游日志的窄端口。
// 实现方必须先校验拓扑边授权（无边返 ERR_EDGE_FORBIDDEN），再校验 seqFrom >= watermark
// （已裁剪返 ERR_LOG_TRIMMED），底层复用 store.ReadEventRange。
type TopologyLogReader interface {
	ReadRange(ctx context.Context, callerNodeID, sessionID string, seqFrom, seqTo uint64) (dto.ReadLogSlice, error)
}

// ViewLeaseManager 是 UI 节点按需观察租约的窄端口（Attach / Renew via cursor.ack / Detach / SweepExpired）。
type ViewLeaseManager interface {
	Attach(observerID, targetNodeID string, ttl time.Duration) dto.ViewLease
	Renew(observerID, targetNodeID string, appliedSeq uint64, ttl time.Duration) (dto.ViewLease, bool)
	Detach(observerID, targetNodeID string)
	IsActive(observerID, targetNodeID string) bool
	ActiveObservers(targetNodeID string) []string
	SweepExpired(now time.Time) []dto.ViewLease
}
