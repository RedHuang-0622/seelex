package hub

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
)

// topology_router.go —— Hub 泛化通信拓扑路由引擎（Milestone B，docs/arch/agent-topology-messaging.md）。
//
// 核心不变量：
//  1. 双图正交：本路由表与 SessionGraph（所有权 DAG）完全正交，只传信息、不传权限、不承载生命周期所有权；
//  2. 防风暴四防线：max_hops=4 降级 notify + 告警、max_fanout_wake=4 限流、no_echo_broadcast、target_closed 拒收；
//  3. DomainSwarm 局域网隔离：同域内允许子代理/Worker 高并发互通与广播；跨域直连一律返回 cross_domain_forbidden，
//     跨领域通信只能经由本域唯一出口网关（GatewayNodeID）转发；
//  4. 锁外执行全部外部 I/O（Mailbox 落盘、Wake 调度、UI 推送、告警回调），杜绝持锁 I/O 死锁。

var (
	// ErrEchoBroadcastForbidden 表示由广播触发的回合尝试再次发起 1→N 广播。
	ErrEchoBroadcastForbidden = errors.New(dto.ErrCodeEchoBroadcastForbidden)
	// ErrEdgeForbidden 表示调用方与目标节点之间不存在有效拓扑边。
	ErrEdgeForbidden = errors.New(dto.ErrCodeEdgeForbidden)
)

// TopologyRouteStore 是 TopologyRouter 消费的最小持久化窄口（由 store/topologyroute.Store 结构满足）。
type TopologyRouteStore interface {
	UpsertEdge(ctx context.Context, edge dto.TopologyEdge) (uint64, error)
	RemoveEdge(ctx context.Context, edgeID string) (uint64, error)
	UpsertDomainSwarm(ctx context.Context, swarm dto.DomainSwarm) (uint64, error)
	AppendMailbox(ctx context.Context, targetNodeID string, env dto.NotificationEnvelope) error
}

// NodeLifecycleChecker 判断目标节点是否已终结（stopping/ended/cancelled），终结后绝不复活。
type NodeLifecycleChecker interface {
	IsTerminal(nodeID string) bool
}

// UIViewLeaseChecker 判断 UI 观察者对目标 Agent 节点是否持有活跃 ViewLease，
// 并返回盯着该 Agent 输出源的全部活跃观察者列表。
type UIViewLeaseChecker interface {
	IsActive(observerID, targetNodeID string) bool
	ActiveObservers(targetNodeID string) []string
}

// TopologyRouterOptions 配置 TopologyRouter 的可选外部依赖与限流参数。
type TopologyRouterOptions struct {
	Store         TopologyRouteStore
	Lifecycle     NodeLifecycleChecker
	ViewLeases    UIViewLeaseChecker
	UIPusher      func(observerID string, env dto.NotificationEnvelope)
	WakeScheduler func(targetNodeID, eventID string)
	OnWarning     func(code string, env dto.NotificationEnvelope, edge dto.TopologyEdge)
	MaxHops       int
	MaxFanoutWake int
	Now           func() time.Time
}

// TopologyRouter 是 contract/port.TopologyRouter 的 Hub 核心实现。
type TopologyRouter struct {
	opts TopologyRouterOptions

	mu          sync.RWMutex
	version     uint64
	nodes       map[string]dto.TopologyNode
	edges       map[string]dto.TopologyEdge
	outgoing    map[string][]dto.TopologyEdge
	incoming    map[string][]dto.TopologyEdge
	swarms      map[string]dto.DomainSwarm
	nodeToSwarm map[string]string

	mailboxMu sync.Mutex
	mailboxes map[string][]dto.NotificationEnvelope
}

var _ contractport.TopologyRouter = (*TopologyRouter)(nil)

// NewTopologyRouter 构造一个并发安全的泛化通信拓扑路由器。
func NewTopologyRouter(opts TopologyRouterOptions) *TopologyRouter {
	if opts.MaxHops <= 0 {
		opts.MaxHops = dto.DefaultMaxHops
	}
	if opts.MaxFanoutWake <= 0 {
		opts.MaxFanoutWake = dto.DefaultMaxFanoutWake
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &TopologyRouter{
		opts:        opts,
		nodes:       make(map[string]dto.TopologyNode),
		edges:       make(map[string]dto.TopologyEdge),
		outgoing:    make(map[string][]dto.TopologyEdge),
		incoming:    make(map[string][]dto.TopologyEdge),
		swarms:      make(map[string]dto.DomainSwarm),
		nodeToSwarm: make(map[string]string),
		mailboxes:   make(map[string][]dto.NotificationEnvelope),
	}
}

// UpsertNode 登记或更新一个拓扑节点元数据。
func (r *TopologyRouter) UpsertNode(node dto.TopologyNode) {
	node.ID = strings.TrimSpace(node.ID)
	node.DomainID = strings.TrimSpace(node.DomainID)
	if node.ID == "" {
		return
	}
	r.mu.Lock()
	r.nodes[node.ID] = node
	if node.DomainID != "" {
		r.nodeToSwarm[node.ID] = node.DomainID
	}
	r.version++
	r.mu.Unlock()
}

// UpsertEdge 登记或更新一条有向拓扑边（支持同级双向边与 1→N 广播边）。
func (r *TopologyRouter) UpsertEdge(ctx context.Context, edge dto.TopologyEdge) error {
	norm, err := dto.NormalizeTopologyEdge(edge)
	if err != nil {
		return err
	}
	if norm.CreatedAt.IsZero() {
		norm.CreatedAt = r.opts.Now().UTC()
	}
	if r.opts.Store != nil {
		if _, err := r.opts.Store.UpsertEdge(ctx, norm); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.edges[norm.ID] = norm
	r.rebuildAdjacencyLocked()
	r.version++
	r.mu.Unlock()
	return nil
}

// RemoveEdge 按 ID 删除一条拓扑边。
func (r *TopologyRouter) RemoveEdge(ctx context.Context, edgeID string) error {
	edgeID = strings.TrimSpace(edgeID)
	if edgeID == "" {
		return errors.New("topology router: edge_id is required")
	}
	if r.opts.Store != nil {
		if _, err := r.opts.Store.RemoveEdge(ctx, edgeID); err != nil {
			return err
		}
	}
	r.mu.Lock()
	delete(r.edges, edgeID)
	r.rebuildAdjacencyLocked()
	r.version++
	r.mu.Unlock()
	return nil
}

// UpsertDomainSwarm 登记或更新一个领域蜂群（DomainSwarm）并刷新成员→域索引。
func (r *TopologyRouter) UpsertDomainSwarm(ctx context.Context, swarm dto.DomainSwarm) error {
	norm, err := dto.NormalizeDomainSwarm(swarm)
	if err != nil {
		return err
	}
	if norm.UpdatedAt.IsZero() {
		norm.UpdatedAt = r.opts.Now().UTC()
	}
	if r.opts.Store != nil {
		if _, err := r.opts.Store.UpsertDomainSwarm(ctx, norm); err != nil {
			return err
		}
	}
	r.mu.Lock()
	if prev, existed := r.swarms[norm.ID]; existed {
		for _, memberID := range prev.MemberNodeIDs {
			if r.nodeToSwarm[memberID] == norm.ID {
				delete(r.nodeToSwarm, memberID)
			}
		}
	}
	r.swarms[norm.ID] = norm
	for _, memberID := range norm.MemberNodeIDs {
		r.nodeToSwarm[memberID] = norm.ID
	}
	r.version++
	r.mu.Unlock()
	return nil
}

// DomainSwarm 查询指定 ID 的领域蜂群快照。
func (r *TopologyRouter) DomainSwarm(domainID string) (dto.DomainSwarm, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.swarms[strings.TrimSpace(domainID)]
	return s, ok
}

// MailboxOf 返回内存收件箱中目标节点的通知信封快照（供测试与无盘运行态读取）。
func (r *TopologyRouter) MailboxOf(targetNodeID string) []dto.NotificationEnvelope {
	r.mailboxMu.Lock()
	defer r.mailboxMu.Unlock()
	rows := r.mailboxes[strings.TrimSpace(targetNodeID)]
	out := make([]dto.NotificationEnvelope, len(rows))
	copy(out, rows)
	return out
}

// CanRead 判定 callerNodeID 是否有权按行拉取 targetSessionID 的日志：
// 同一节点放行；否则必须存在 targetSessionID -> callerNodeID 有效拓扑边且通过领域隔离门禁。
func (r *TopologyRouter) CanRead(callerNodeID, targetSessionID string) bool {
	caller := strings.TrimSpace(callerNodeID)
	target := strings.TrimSpace(targetSessionID)
	if caller == "" || target == "" {
		return false
	}
	if caller == target {
		return true
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.allowDomainRouteLocked(target, caller) {
		return false
	}
	for _, edge := range r.outgoing[target] {
		if edge.ToNodeID == caller {
			return true
		}
	}
	return false
}

// ProjectEgo 为指定节点投影 1-hop 局部拓扑视图（仅直接入边与出边，保护 Prompt Prefix Cache）。
func (r *TopologyRouter) ProjectEgo(nodeID string) dto.EgoTopologyView {
	id := strings.TrimSpace(nodeID)
	r.mu.RLock()
	defer r.mu.RUnlock()

	self, ok := r.nodes[id]
	if !ok {
		self = dto.TopologyNode{ID: id, DomainID: r.nodeToSwarm[id]}
	}
	in := r.incoming[id]
	out := r.outgoing[id]
	inbound := make([]dto.TopologyEdge, len(in))
	copy(inbound, in)
	outbound := make([]dto.TopologyEdge, len(out))
	copy(outbound, out)

	return dto.EgoTopologyView{
		Self:     self,
		Version:  r.version,
		Inbound:  inbound,
		Outbound: outbound,
	}
}

type plannedDelivery struct {
	targetID string
	isUI     bool
	delivery dto.TopologyDeliveryMode
	env      dto.NotificationEnvelope
	warning  *plannedWarning
}

type plannedWarning struct {
	code string
	edge dto.TopologyEdge
}

// Route 执行泛化通信拓扑路由：校验防风暴与 DomainSwarm 局域网/网关隔离，
// 锁内只做纯内存路由决策，锁外执行 Mailbox 落盘、UI 推送、Wake 调度与告警。
func (r *TopologyRouter) Route(ctx context.Context, env dto.NotificationEnvelope) (dto.RouteReport, error) {
	fromID := strings.TrimSpace(env.FromNode.ID)
	if fromID == "" {
		return dto.RouteReport{}, errors.New("topology router: from_node.id is required")
	}
	env.FromNode.ID = fromID
	if env.OriginNodeID == "" {
		env.OriginNodeID = fromID
	}
	if env.MaxHops <= 0 {
		env.MaxHops = r.opts.MaxHops
	}
	if env.CreatedAt.IsZero() {
		env.CreatedAt = r.opts.Now().UTC()
	}
	env.Summary = dto.TruncateNotificationSummary(env.Summary)

	r.mu.RLock()
	fromNode := r.nodes[fromID]
	edges := append([]dto.TopologyEdge(nil), r.outgoing[fromID]...)
	targetID := strings.TrimSpace(env.TargetNodeID)
	if targetID != "" {
		filtered := edges[:0]
		for _, edge := range edges {
			if edge.ToNodeID == targetID {
				filtered = append(filtered, edge)
			}
		}
		edges = filtered
	}
	var uiObservers []string
	if targetID == "" && r.opts.ViewLeases != nil {
		uiObservers = r.opts.ViewLeases.ActiveObservers(fromID)
	}
	if len(edges) == 0 && !fromNode.HasUIOutput && len(uiObservers) == 0 {
		r.mu.RUnlock()
		return dto.RouteReport{}, ErrEdgeForbidden
	}
	// 硬不变量：广播触发的回合禁止二次广播。
	if env.TriggeredByBroadcast && len(edges) > 1 {
		r.mu.RUnlock()
		return dto.RouteReport{}, ErrEchoBroadcastForbidden
	}

	var report dto.RouteReport
	plans := make([]plannedDelivery, 0, len(edges)+len(uiObservers))
	wakeCount := 0
	isBroadcast := len(edges) > 1

	// Agent 节点的 UI 输出源（Output Sink）：不再建模为假节点边，而是按 ViewLease 活跃观察者按需推送。
	for _, observerID := range uiObservers {
		nextEnv := env
		nextEnv.HopCount = env.HopCount + 1
		nextEnv.Delivery = dto.DeliveryNotify
		plans = append(plans, plannedDelivery{
			targetID: observerID,
			isUI:     true,
			delivery: dto.DeliveryNotify,
			env:      nextEnv,
		})
		report.DeliveredUI++
	}

	for _, edge := range edges {
		// DomainSwarm 局域网隔离门禁：同域内放行，跨域仅允许经唯一出口网关转发。
		if !r.allowDomainRouteLocked(fromID, edge.ToNodeID) {
			report.Rejected = append(report.Rejected, dto.RouteTargetStatus{
				TargetNodeID: edge.ToNodeID,
				Reason:       dto.ErrCodeCrossDomainForbidden,
			})
			continue
		}

		// 已终结节点只拒不复活。
		if r.opts.Lifecycle != nil && r.opts.Lifecycle.IsTerminal(edge.ToNodeID) {
			report.Rejected = append(report.Rejected, dto.RouteTargetStatus{
				TargetNodeID: edge.ToNodeID,
				Reason:       dto.ErrCodeTargetClosed,
			})
			continue
		}

		delivery := edge.Delivery
		if delivery == "" {
			delivery = dto.DeliveryNotify
		}
		var warn *plannedWarning
		if env.HopCount >= env.MaxHops {
			if delivery == dto.DeliveryWake {
				delivery = dto.DeliveryNotify
			}
			report.Downgraded = append(report.Downgraded, dto.RouteTargetStatus{
				TargetNodeID: edge.ToNodeID,
				Reason:       dto.ErrCodeHopLimitDowngraded,
			})
			warn = &plannedWarning{code: "topology.hop_limit_downgraded", edge: edge}
		} else if delivery == dto.DeliveryWake {
			if wakeCount >= r.opts.MaxFanoutWake {
				delivery = dto.DeliveryNotify
				report.Downgraded = append(report.Downgraded, dto.RouteTargetStatus{
					TargetNodeID: edge.ToNodeID,
					Reason:       dto.ErrCodeFanoutWakeDowngraded,
				})
			} else {
				wakeCount++
			}
		}

		nextEnv := env
		nextEnv.HopCount = env.HopCount + 1
		nextEnv.Delivery = delivery
		if isBroadcast || edge.Mode == dto.EdgeModeBroadcast {
			nextEnv.TriggeredByBroadcast = true
		}
		plans = append(plans, plannedDelivery{
			targetID: edge.ToNodeID,
			isUI:     false,
			delivery: delivery,
			env:      nextEnv,
			warning:  warn,
		})
		report.DeliveredAgents++
		if delivery == dto.DeliveryWake {
			report.WokenAgents++
		}
	}
	r.mu.RUnlock()

	// 锁外执行全部外部 I/O，杜绝持锁阻塞。
	for _, plan := range plans {
		if plan.warning != nil && r.opts.OnWarning != nil {
			r.opts.OnWarning(plan.warning.code, plan.env, plan.warning.edge)
		}
		if plan.isUI {
			if r.opts.UIPusher != nil {
				r.opts.UIPusher(plan.targetID, plan.env)
			}
			continue
		}
		if r.opts.Store != nil {
			if err := r.opts.Store.AppendMailbox(ctx, plan.targetID, plan.env); err != nil {
				return report, fmt.Errorf("topology router: append mailbox %s: %w", plan.targetID, err)
			}
		} else {
			r.mailboxMu.Lock()
			r.mailboxes[plan.targetID] = append(r.mailboxes[plan.targetID], plan.env)
			r.mailboxMu.Unlock()
		}
		if plan.delivery == dto.DeliveryWake && r.opts.WakeScheduler != nil {
			r.opts.WakeScheduler(plan.targetID, plan.env.EventID)
		}
	}

	return report, nil
}

// NotifyDomainBreakthrough 将指定 DomainSwarm 置为 breakthrough，并沿反向 depends_on
// 自动通过本域唯一出口网关（GatewayNodeID）向所有依赖下游域的网关扇出 NotificationEnvelope。
func (r *TopologyRouter) NotifyDomainBreakthrough(
	ctx context.Context,
	domainID, summary string,
	logRef dto.LogPointer,
) (dto.RouteReport, error) {
	domainID = strings.TrimSpace(domainID)
	r.mu.Lock()
	swarm, ok := r.swarms[domainID]
	if !ok {
		r.mu.Unlock()
		return dto.RouteReport{}, fmt.Errorf("topology router: domain_swarm %q not found", domainID)
	}
	swarm.Status = dto.DomainStatusBreakthrough
	swarm.UpdatedAt = r.opts.Now().UTC()
	r.swarms[domainID] = swarm

	fromGateway := swarm.GatewayNodeID
	if fromGateway == "" {
		fromGateway = "gateway:" + swarm.ID
	}
	// 确保源网关到每个下游依赖域网关存在广播边。
	var downstreamGateways []string
	for _, candidate := range r.swarms {
		if candidate.ID == domainID {
			continue
		}
		depends := false
		for _, dep := range candidate.DependsOn {
			if dep.TargetID == domainID {
				depends = true
				break
			}
		}
		if !depends {
			continue
		}
		targetGW := candidate.GatewayNodeID
		if targetGW == "" {
			continue
		}
		downstreamGateways = append(downstreamGateways, targetGW)
		edgeID := "breakthrough:" + fromGateway + "->" + targetGW
		if _, exists := r.edges[edgeID]; !exists {
			r.edges[edgeID] = dto.TopologyEdge{
				ID:          edgeID,
				FromNodeID:  fromGateway,
				ToNodeID:    targetGW,
				Mode:        dto.EdgeModeBroadcast,
				Delivery:    dto.DeliveryNotify,
				AutoPublish: true,
				CreatedAt:   r.opts.Now().UTC(),
			}
		}
	}
	if len(downstreamGateways) > 0 {
		r.rebuildAdjacencyLocked()
	}
	r.version++
	r.mu.Unlock()

	if r.opts.Store != nil {
		if _, err := r.opts.Store.UpsertDomainSwarm(ctx, swarm); err != nil {
			return dto.RouteReport{}, err
		}
	}
	if len(downstreamGateways) == 0 {
		return dto.RouteReport{}, nil
	}

	env := dto.NotificationEnvelope{
		EventID:       "brk-" + domainID,
		CorrelationID: "domain:" + domainID,
		OriginNodeID:  fromGateway,
		FromNode:      dto.TopologyNode{ID: fromGateway, Kind: dto.NodeWorker, DomainID: domainID},
		Kind:          "domain_breakthrough",
		Status:        string(dto.DomainStatusBreakthrough),
		Summary:       summary,
		LogRef:        logRef,
	}
	return r.Route(ctx, env)
}

// allowDomainRouteLocked 实现 DomainSwarm 局域网隔离 + 唯一出口网关门禁：
//   - 同域内任意成员互通放行；
//   - 跨域流出仅允许本域 GatewayNodeID；
//   - 跨域流入仅允许目标域 GatewayNodeID；
//   - 均未归属任何 DomainSwarm 时放行。
func (r *TopologyRouter) allowDomainRouteLocked(fromID, toID string) bool {
	fromDomainID := r.nodeToSwarm[fromID]
	toDomainID := r.nodeToSwarm[toID]
	if fromDomainID == "" && toDomainID == "" {
		return true
	}
	if fromDomainID != "" && fromDomainID == toDomainID {
		return true
	}
	if fromDomainID != "" {
		fromSwarm, ok := r.swarms[fromDomainID]
		// Fail-closed：域已登记但未配置出口网关，或发送方非唯一出口网关，一律禁止跨域流出。
		if !ok || fromSwarm.GatewayNodeID == "" || fromID != fromSwarm.GatewayNodeID {
			return false
		}
	}
	if toDomainID != "" {
		toSwarm, ok := r.swarms[toDomainID]
		// Fail-closed：目标域已登记但未配置入口网关，或目标非唯一网关，一律禁止外部直入。
		if !ok || toSwarm.GatewayNodeID == "" || toID != toSwarm.GatewayNodeID {
			return false
		}
	}
	return true
}

func (r *TopologyRouter) rebuildAdjacencyLocked() {
	out := make(map[string][]dto.TopologyEdge)
	in := make(map[string][]dto.TopologyEdge)
	ids := make([]string, 0, len(r.edges))
	for id := range r.edges {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		edge := r.edges[id]
		out[edge.FromNodeID] = append(out[edge.FromNodeID], edge)
		in[edge.ToNodeID] = append(in[edge.ToNodeID], edge)
	}
	r.outgoing = out
	r.incoming = in
}
