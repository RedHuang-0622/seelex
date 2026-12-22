package dto

import (
	"errors"
	"sort"
	"strings"
	"time"
)

// topology_messaging.go —— Agent 泛化通信拓扑、领域蜂群（DomainSwarm）、
// Notification-Pointer 通知信封与 UI 视图租约的零依赖跨层值对象。
//
// 设计事实源：docs/arch/agent-topology-messaging.md（双图正交：消息路由图与
// 既有所有权 DAG 正交共存，只传信息、不传权限、不承载生命周期所有权）。

const (
	// DefaultMaxHops 是消息路由默认最大跳数：达到上限自动降级为 notify（入箱不唤醒）并告警。
	DefaultMaxHops = 4
	// DefaultMaxFanoutWake 是单次 1→N 广播允许同时唤醒的最大下游节点数，超出部分自动降级为 notify。
	DefaultMaxFanoutWake = 4
	// MaxNotificationSummaryBytes 是 NotificationEnvelope.Summary 的最大字节数（保证信封头轻量化）。
	MaxNotificationSummaryBytes = 200
)

// 封闭错误/拒绝码词表（跨层唯一事实源）。
const (
	ErrCodeEdgeForbidden          = "ERR_EDGE_FORBIDDEN"
	ErrCodeLogTrimmed             = "ERR_LOG_TRIMMED"
	ErrCodeCrossDomainForbidden   = "cross_domain_forbidden"
	ErrCodeEchoBroadcastForbidden = "echo_broadcast_forbidden"
	ErrCodeTargetClosed           = "target_closed"
	ErrCodeHopLimitDowngraded     = "hop_limit_downgraded"
	ErrCodeFanoutWakeDowngraded   = "fanout_wake_downgraded"
)

// TopologyNodeKind 标识消息路由图中的纯 Agent 节点类型（封闭 3 元词表：仅画 Agent；
// 人类用户输入与前端 UI 输出端不是拓扑图节点，而是挂载在 Agent 节点上的输入/输出源）。
type TopologyNodeKind string

const (
	NodeDot      TopologyNodeKind = "dot"
	NodeWorker   TopologyNodeKind = "worker"
	NodeSubagent TopologyNodeKind = "subagent"
)

// ValidTopologyNodeKind 判定节点类型是否在纯 Agent 封闭词表内。
func ValidTopologyNodeKind(kind TopologyNodeKind) bool {
	switch kind {
	case NodeDot, NodeWorker, NodeSubagent:
		return true
	default:
		return false
	}
}

// TopologyNode 是消息路由图中的一个纯 Agent 节点，并携带其输入/输出源挂载属性。
type TopologyNode struct {
	ID               string           `json:"id"`
	Kind             TopologyNodeKind `json:"kind"`
	DomainID         string           `json:"domain_id,omitempty"`
	Label            string           `json:"label,omitempty"`
	AcceptsUserInput bool             `json:"accepts_user_input,omitempty"`
	HasUIOutput      bool             `json:"has_ui_output,omitempty"`
}

// TopologyEdgeMode 声明边的通信形态（点对点直连或一对多广播）。
type TopologyEdgeMode string

const (
	EdgeModeDirect    TopologyEdgeMode = "direct"
	EdgeModeBroadcast TopologyEdgeMode = "broadcast"
)

// TopologyDeliveryMode 声明消息投递到目标节点后的唤醒语义。
type TopologyDeliveryMode string

const (
	// DeliveryNotify 默认模式：仅写入目标独立 Mailbox，不进用户队列、不强行唤醒 LLM。
	DeliveryNotify TopologyDeliveryMode = "notify"
	// DeliveryWake 显式唤醒模式：写入 Mailbox 后按 max_fanout_wake 限流唤醒新回合。
	DeliveryWake TopologyDeliveryMode = "wake"
)

// TopologyEdge 是消息路由图中的一条有向边（FromNode -> ToNode）。
type TopologyEdge struct {
	ID          string               `json:"id"`
	FromNodeID  string               `json:"from_node_id"`
	ToNodeID    string               `json:"to_node_id"`
	FromKind    TopologyNodeKind     `json:"from_kind,omitempty"`
	ToKind      TopologyNodeKind     `json:"to_kind,omitempty"`
	Mode        TopologyEdgeMode     `json:"mode"`
	Delivery    TopologyDeliveryMode `json:"delivery"`
	AutoPublish bool                 `json:"auto_publish,omitempty"`
	DomainID    string               `json:"domain_id,omitempty"`
	CreatedAt   time.Time            `json:"created_at,omitempty"`
}

// NormalizeTopologyEdge 规整并校验一条拓扑边：缺省 mode=direct、delivery=notify。
func NormalizeTopologyEdge(edge TopologyEdge) (TopologyEdge, error) {
	edge.ID = strings.TrimSpace(edge.ID)
	edge.FromNodeID = strings.TrimSpace(edge.FromNodeID)
	edge.ToNodeID = strings.TrimSpace(edge.ToNodeID)
	edge.DomainID = strings.TrimSpace(edge.DomainID)
	if edge.FromNodeID == "" || edge.ToNodeID == "" {
		return TopologyEdge{}, errors.New("topology edge: from_node_id and to_node_id are required")
	}
	if edge.FromNodeID == edge.ToNodeID {
		return TopologyEdge{}, errors.New("topology edge: self-loop is forbidden")
	}
	if edge.Mode == "" {
		edge.Mode = EdgeModeDirect
	}
	if edge.Mode != EdgeModeDirect && edge.Mode != EdgeModeBroadcast {
		return TopologyEdge{}, errors.New("topology edge: invalid mode")
	}
	if edge.Delivery == "" {
		edge.Delivery = DeliveryNotify
	}
	if edge.Delivery != DeliveryNotify && edge.Delivery != DeliveryWake {
		return TopologyEdge{}, errors.New("topology edge: invalid delivery mode")
	}
	if edge.ID == "" {
		edge.ID = edge.FromNodeID + "->" + edge.ToNodeID + ":" + string(edge.Mode)
	}
	return edge, nil
}

// EgoTopologyView 是单个 Agent 的 1-hop 局部拓扑投影（仅含直接入边/出边，保护 L1 Prefix Cache）。
type EgoTopologyView struct {
	Self     TopologyNode   `json:"self"`
	Version  uint64         `json:"version"`
	Inbound  []TopologyEdge `json:"inbound,omitempty"`
	Outbound []TopologyEdge `json:"outbound,omitempty"`
}

// LogPointer 是不可变日志区间坐标（复用 MEMORY.md 权威语义：闭区间 [SeqFrom, SeqTo]）。
type LogPointer struct {
	SessionID  string `json:"session_id"`
	CommitID   string `json:"commit_id,omitempty"`
	SeqFrom    uint64 `json:"seq_from"`
	SeqTo      uint64 `json:"seq_to"`
	LineCount  int    `json:"line_count,omitempty"`
	ArtifactID string `json:"artifact_id,omitempty"`
}

// NotificationEnvelope 是通道上传递的轻量通知信封（≤200B 摘要头 + 不可变指针，正文不内联）。
type NotificationEnvelope struct {
	EventID              string               `json:"event_id"`
	CorrelationID        string               `json:"correlation_id,omitempty"`
	OriginNodeID         string               `json:"origin_node_id,omitempty"`
	FromNode             TopologyNode         `json:"from_node"`
	TargetNodeID         string               `json:"target_node_id,omitempty"`
	Kind                 string               `json:"kind"`
	Status               string               `json:"status,omitempty"`
	Summary              string               `json:"summary"`
	LogRef               LogPointer           `json:"log_ref"`
	HopCount             int                  `json:"hop_count"`
	MaxHops              int                  `json:"max_hops,omitempty"`
	TriggeredByBroadcast bool                 `json:"triggered_by_broadcast,omitempty"`
	Delivery             TopologyDeliveryMode `json:"delivery,omitempty"`
	CreatedAt            time.Time            `json:"created_at,omitempty"`
}

// TruncateNotificationSummary 按 UTF-8 安全截断通知摘要至不超过 MaxNotificationSummaryBytes 字节。
func TruncateNotificationSummary(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r", " "), "\n", " "))
	if len(s) <= MaxNotificationSummaryBytes {
		return s
	}
	ellipsis := "…"
	limit := MaxNotificationSummaryBytes - len(ellipsis)
	out := make([]byte, 0, MaxNotificationSummaryBytes)
	for _, r := range s {
		rb := string(r)
		if len(out)+len(rb) > limit {
			break
		}
		out = append(out, rb...)
	}
	return string(out) + ellipsis
}

// ViewLease 是 UI 节点对目标节点的按需观察租约（cursor.ack 同步续租）。
type ViewLease struct {
	ObserverID   string    `json:"observer_id"`
	TargetNodeID string    `json:"target_node_id"`
	AttachedAt   time.Time `json:"attached_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	AppliedSeq   uint64    `json:"applied_seq"`
}

// DomainSwarmKind 标识领域蜂群节点的语义分类。
type DomainSwarmKind string

const (
	DomainKindModule    DomainSwarmKind = "module"
	DomainKindDomain    DomainSwarmKind = "domain"
	DomainKindMilestone DomainSwarmKind = "milestone"
)

// DomainEdgeKind 标识领域蜂群之间的依赖关系类型。
type DomainEdgeKind string

const (
	DomainEdgeBlocks       DomainEdgeKind = "blocks"
	DomainEdgeInforms      DomainEdgeKind = "informs"
	DomainEdgeContractFrom DomainEdgeKind = "contract_from"
)

// DomainDependency 描述一个 DomainSwarm 对上游 DomainSwarm 的依赖边。
type DomainDependency struct {
	TargetID string         `json:"target_id"`
	EdgeKind DomainEdgeKind `json:"edge_kind,omitempty"`
}

// DomainSwarmStatus 是领域蜂群的生命周期状态词表。
type DomainSwarmStatus string

const (
	DomainStatusDraft        DomainSwarmStatus = "draft"
	DomainStatusActive       DomainSwarmStatus = "active"
	DomainStatusBreakthrough DomainSwarmStatus = "breakthrough"
	DomainStatusVerified     DomainSwarmStatus = "verified"
	DomainStatusDone         DomainSwarmStatus = "done"
)

// DomainSwarm 是领域蜂群的唯一事实源：实行「域内子代理狂开 + 跨域局域网隔离 + 唯一出口网关」，
// 并可无损投影为里程碑视图（SessionMilestone）。
type DomainSwarm struct {
	ID            string             `json:"id"`
	Kind          DomainSwarmKind    `json:"kind,omitempty"`
	Name          string             `json:"name"`
	GatewayNodeID string             `json:"gateway_node_id,omitempty"`
	MemberNodeIDs []string           `json:"member_node_ids,omitempty"`
	DependsOn     []DomainDependency `json:"depends_on,omitempty"`
	Status        DomainSwarmStatus  `json:"status,omitempty"`
	UpdatedAt     time.Time          `json:"updated_at,omitempty"`
}

// NormalizeDomainSwarm 规整领域蜂群：缺省 kind=milestone、status=active，去重排序成员与依赖。
func NormalizeDomainSwarm(d DomainSwarm) (DomainSwarm, error) {
	d.ID = strings.TrimSpace(d.ID)
	d.Name = strings.TrimSpace(d.Name)
	d.GatewayNodeID = strings.TrimSpace(d.GatewayNodeID)
	if d.ID == "" {
		return DomainSwarm{}, errors.New("domain_swarm: id is required")
	}
	if d.Name == "" {
		d.Name = d.ID
	}
	if d.Kind == "" {
		d.Kind = DomainKindMilestone
	}
	if d.Status == "" {
		d.Status = DomainStatusActive
	}
	memberSet := make(map[string]struct{}, len(d.MemberNodeIDs)+1)
	members := make([]string, 0, len(d.MemberNodeIDs)+1)
	for _, raw := range d.MemberNodeIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := memberSet[id]; dup {
			continue
		}
		memberSet[id] = struct{}{}
		members = append(members, id)
	}
	if d.GatewayNodeID != "" {
		if _, dup := memberSet[d.GatewayNodeID]; !dup {
			members = append(members, d.GatewayNodeID)
		}
	}
	sort.Strings(members)
	d.MemberNodeIDs = members

	seenDep := make(map[string]struct{}, len(d.DependsOn))
	deps := make([]DomainDependency, 0, len(d.DependsOn))
	for _, dep := range d.DependsOn {
		tid := strings.TrimSpace(dep.TargetID)
		if tid == "" || tid == d.ID {
			continue
		}
		kind := dep.EdgeKind
		if kind == "" {
			kind = DomainEdgeBlocks
		}
		key := tid + ":" + string(kind)
		if _, dup := seenDep[key]; dup {
			continue
		}
		seenDep[key] = struct{}{}
		deps = append(deps, DomainDependency{TargetID: tid, EdgeKind: kind})
	}
	d.DependsOn = deps
	return d, nil
}

// ProjectMilestone 将 DomainSwarm 无损投影为传统 SessionMilestone 只读视图。
func (d DomainSwarm) ProjectMilestone() SessionMilestone {
	deps := make([]string, 0, len(d.DependsOn))
	seen := make(map[string]struct{}, len(d.DependsOn))
	for _, dep := range d.DependsOn {
		if dep.TargetID == "" {
			continue
		}
		if _, dup := seen[dep.TargetID]; dup {
			continue
		}
		seen[dep.TargetID] = struct{}{}
		deps = append(deps, dep.TargetID)
	}
	return SessionMilestone{
		ID:        d.ID,
		Title:     d.Name,
		DependsOn: deps,
		Status:    string(d.Status),
	}
}

// DomainSwarmFromMilestone 将旧盘上的 SessionMilestone 兼容提升为 DomainSwarm（缺省 kind=milestone）。
func DomainSwarmFromMilestone(m SessionMilestone) DomainSwarm {
	deps := make([]DomainDependency, 0, len(m.DependsOn))
	for _, target := range m.DependsOn {
		if tid := strings.TrimSpace(target); tid != "" {
			deps = append(deps, DomainDependency{TargetID: tid, EdgeKind: DomainEdgeBlocks})
		}
	}
	status := DomainSwarmStatus(strings.TrimSpace(m.Status))
	if status == "" {
		status = DomainStatusActive
	}
	name := strings.TrimSpace(m.Title)
	if name == "" {
		name = strings.TrimSpace(m.ID)
	}
	return DomainSwarm{
		ID:        strings.TrimSpace(m.ID),
		Kind:      DomainKindMilestone,
		Name:      name,
		DependsOn: deps,
		Status:    status,
	}
}

// RouteTargetStatus 记录单条目标路由的降级或拒绝原因。
type RouteTargetStatus struct {
	TargetNodeID string `json:"target_node_id"`
	Reason       string `json:"reason"`
}

// RouteReport 汇总一次 TopologyRouter.Route 的投递、降级与拒绝结果。
type RouteReport struct {
	DeliveredAgents int                 `json:"delivered_agents"`
	DeliveredUI     int                 `json:"delivered_ui"`
	WokenAgents     int                 `json:"woken_agents"`
	Downgraded      []RouteTargetStatus `json:"downgraded,omitempty"`
	Rejected        []RouteTargetStatus `json:"rejected,omitempty"`
}

// TopologyLogLine 是按行拉取返回的单条不可变事件行投影。
type TopologyLogLine struct {
	Seq       uint64    `json:"seq"`
	CommitID  string    `json:"commit_id,omitempty"`
	Role      string    `json:"role,omitempty"`
	Kind      string    `json:"kind,omitempty"`
	Content   string    `json:"content,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
}

// ReadLogSlice 是并发按行拉取日志的返回切片（携带权威 watermark）。
type ReadLogSlice struct {
	SessionID string            `json:"session_id"`
	Watermark uint64            `json:"watermark"`
	Lines     []TopologyLogLine `json:"lines"`
}
