package hub

// session_graph.go —— 会话指针图的内存索引与遍历骨架（docs/arch/session-lineage.md）。
//
// 上级会话与下级会话组成一张双向无环图。两侧各自落盘：上级的拓扑表、下级的溯源。
// hub 不写会话内容，只读两侧建一张**派生的**内存图索引（可随时从 store 重建）。
//
// 三条硬纪律：
//  1. 遍历只依赖端口读法（SessionTopology）与注入的唤醒 / 归档函数：不认识存储细节，
//     不直接拉进程。真正的 Wake 接线与删除级联接线不在本文件。
//  2. 图索引有自己的锁：Reindex / 在线记边与 ParentsOf / ChildrenOf 并发安全；
//     遍历本身在锁外跑（读索引时才取锁），调用端口时不持锁。
//  3. 两侧不一致不许静默：逐边核对，只在一侧的边记入冲突清单并仍按并集入图
//     （启动遍历不漏唤醒、关闭遍历不漏后代）；拓扑表里已结束的行以拓扑表为准。

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// GraphConflictKind 是两侧落盘数据不一致的类别。
type GraphConflictKind string

const (
	// GraphConflictMissingProvenance：上级拓扑表有在册的行，下级溯源里却没有这个上级。
	GraphConflictMissingProvenance GraphConflictKind = "missing_provenance"
	// GraphConflictMissingTopology：下级溯源里有这个上级，上级拓扑表里却没有对应的行。
	GraphConflictMissingTopology GraphConflictKind = "missing_topology"
	// GraphConflictStaleProvenance：上级拓扑表里这条边已结束，下级溯源里还留着这个上级。
	GraphConflictStaleProvenance GraphConflictKind = "stale_provenance"
	// GraphConflictTopologyUnreadable：上级的拓扑表读不动，这一侧的边只来自溯源。
	GraphConflictTopologyUnreadable GraphConflictKind = "topology_unreadable"
	// GraphConflictEdgeOwnerMismatch：拓扑表里的行不是这张表的主人名下的边。
	GraphConflictEdgeOwnerMismatch GraphConflictKind = "edge_owner_mismatch"
	// GraphConflictCycle：两侧数据合起来出现了环（不变量：无环）。
	GraphConflictCycle GraphConflictKind = "cycle"
)

// GraphDiscrepancy 是一条逐边核对出来的不一致：它是对账读面，写者按它补齐自己那一侧。
type GraphDiscrepancy struct {
	Kind     GraphConflictKind `json:"kind"`
	ParentID string            `json:"parent_id,omitempty"`
	ChildID  string            `json:"child_id,omitempty"`
	Reason   string            `json:"reason,omitempty"`
}

func (d GraphDiscrepancy) String() string {
	return fmt.Sprintf("%s %s → %s：%s", d.Kind, d.ParentID, d.ChildID, d.Reason)
}

// SessionSides 是一次扫描里一个会话的两侧读数。
type SessionSides struct {
	SessionID string
	// Parents 是下级档案里的溯源。
	Parents []string
	// Launch 是下级档案里的启动信息。
	Launch *dto.SessionLaunch
	// Topology 是上级拓扑表里的指针行。
	Topology dto.SessionTopologyView
	// TopologyError 非空表示拓扑表读不动。
	TopologyError string
}

// StartHooks 是启动遍历的外部落点：谁在线、怎么叫醒。
type StartHooks struct {
	// IsOnline 报告一个会话此刻有没有在线宿主；nil = 一律视为不在线。
	IsOnline func(sessionID string) bool
	// Wake 把一个会话的宿主叫起来（B3 把它接到按档案拉起）。
	Wake func(ctx context.Context, sessionID string) error
}

// StartResult 是一次启动遍历的结果。
type StartResult struct {
	// Woken 是本次真正叫醒的会话，按唤醒先后排列（上级先于下级）。
	Woken []string
}

// CloseHooks 是关闭遍历的外部落点。
type CloseHooks struct {
	// Archive 归档一个会话（它的后代都已结束、它到下属的边都已解除之后才调用）。
	// nil = 不归档（只解除边）。
	Archive func(ctx context.Context, sessionID string) error
}

// CloseResult 是一次关闭遍历的结果。
type CloseResult struct {
	// EndedEdges 是本次置 end 的边（上级 → 下级）。
	EndedEdges []dto.SessionPointerEdge
	// Archived 是本次归档的会话，按先后排列（后代先于上级）。
	Archived []string
}

// SessionGraph 是会话指针图的内存索引。零值不可用，用 NewSessionGraph 构造。
type SessionGraph struct {
	topo SessionTopology
	logf func(format string, args ...any)

	// mu 只保护下面的索引；端口调用与钩子调用一律在锁外。
	mu sync.RWMutex
	// provenance 是下级 → 上级清单（来自溯源）。
	provenance map[string][]string
	// byProvenance 是上级 → 溯源里列着它的下级集合（反查）。
	byProvenance map[string]map[string]bool
	// topoEdges 是上级 → (下级 → 这条边在拓扑表里的那一行)。Active 由存储侧按指针核
	// 的状态词表判定，这里只搬运。
	topoEdges map[string]map[string]dto.SessionPointerEdge
	launch    map[string]*dto.SessionLaunch
	conflicts []GraphDiscrepancy

	// traverseMu 串行化修改落盘数据的关闭遍历：两个并发的关闭不能同时处理同一条边。
	traverseMu sync.Mutex
}

// NewSessionGraph 构造图索引。topo 是两侧读法的端口；logf 可选（nil = 不记日志）。
func NewSessionGraph(topo SessionTopology, logf func(format string, args ...any)) *SessionGraph {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &SessionGraph{
		topo:         topo,
		logf:         logf,
		provenance:   map[string][]string{},
		byProvenance: map[string]map[string]bool{},
		topoEdges:    map[string]map[string]dto.SessionPointerEdge{},
		launch:       map[string]*dto.SessionLaunch{},
	}
}

func copyLaunch(launch *dto.SessionLaunch) *dto.SessionLaunch {
	if launch == nil {
		return nil
	}
	copied := *launch
	return &copied
}

// PutProvenance 记录一个下级的溯源（在线更新；整体重建走 Rebuild）。
func (g *SessionGraph) PutProvenance(childID string, provenance dto.SessionProvenance) {
	childID = trimID(childID)
	parents := dto.NormalizeSessionParents(provenance.Parents)
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, parent := range g.provenance[childID] {
		delete(g.byProvenance[parent], childID)
	}
	for _, parent := range parents {
		if g.byProvenance[parent] == nil {
			g.byProvenance[parent] = map[string]bool{}
		}
		g.byProvenance[parent][childID] = true
	}
	g.provenance[childID] = parents
	g.launch[childID] = copyLaunch(provenance.Launch)
}

// PutEdge 记录 / 更新拓扑表里的一行（在线更新；整体重建走 Rebuild）。
func (g *SessionGraph) PutEdge(edge dto.SessionPointerEdge) {
	parentID := trimID(edge.ParentID)
	childID := trimID(edge.ChildID)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.topoEdges[parentID] == nil {
		g.topoEdges[parentID] = map[string]dto.SessionPointerEdge{}
	}
	edge.ParentID = parentID
	edge.ChildID = childID
	g.topoEdges[parentID][childID] = edge
}

// ParentsOf 返回一个会话的在册上级（去重升序）。溯源与拓扑表取并集；拓扑表里已结束
// 的边以拓扑表为准，不计入。
func (g *SessionGraph) ParentsOf(sessionID string) []string {
	sessionID = trimID(sessionID)
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.parentsOfLocked(sessionID)
}

func (g *SessionGraph) parentsOfLocked(sessionID string) []string {
	out := make([]string, 0, len(g.provenance[sessionID])+1)
	seen := map[string]bool{}
	for _, parent := range g.provenance[sessionID] {
		if row, ok := g.topoEdges[parent][sessionID]; ok && !row.Active {
			continue // 以拓扑表为准
		}
		if !seen[parent] {
			seen[parent] = true
			out = append(out, parent)
		}
	}
	for parent, row := range g.topoEdges {
		if row[sessionID].Active && !seen[parent] {
			seen[parent] = true
			out = append(out, parent)
		}
	}
	sort.Strings(out)
	return out
}

// ChildrenOf 返回一个上级的在册边（按 ChildID 升序）：拓扑表里 active 的行，加上只
// 记在下级溯源里的边（并集，PointerID 为空表示上级拓扑表里没有对应的行）。
func (g *SessionGraph) ChildrenOf(parentID string) []dto.SessionPointerEdge {
	parentID = trimID(parentID)
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.childrenOfLocked(parentID)
}

// MilestonesOf 返回上级会话拓扑表里登记的里程碑（只读；端口未实现或读失败回 nil）。
func (g *SessionGraph) MilestonesOf(ctx context.Context, sessionID string) []dto.SessionMilestone {
	if g == nil {
		return nil
	}
	reader, ok := g.topo.(SessionMilestoneReader)
	if !ok {
		return nil
	}
	milestones, err := reader.ListMilestones(ctx, trimID(sessionID))
	if err != nil || len(milestones) == 0 {
		return nil
	}
	return milestones
}

func (g *SessionGraph) childrenOfLocked(parentID string) []dto.SessionPointerEdge {
	out := make([]dto.SessionPointerEdge, 0, len(g.topoEdges[parentID])+len(g.byProvenance[parentID]))
	for _, row := range g.topoEdges[parentID] {
		if row.Active {
			out = append(out, row)
		}
	}
	for childID := range g.byProvenance[parentID] {
		if _, ok := g.topoEdges[parentID][childID]; !ok {
			out = append(out, dto.SessionPointerEdge{ParentID: parentID, ChildID: childID, Active: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChildID < out[j].ChildID })
	return out
}

// LiveEdges 返回图里全部在册边（上级、下级升序；重建报告的读数）。
// 合并 topoEdges 与 byProvenance 两个父键集合，不漏计仅存于下级溯源的边。
func (g *SessionGraph) LiveEdges() []dto.SessionPointerEdge {
	g.mu.RLock()
	defer g.mu.RUnlock()
	parents := make(map[string]bool, len(g.topoEdges)+len(g.byProvenance))
	for parentID := range g.topoEdges {
		parents[parentID] = true
	}
	for parentID, children := range g.byProvenance {
		if len(children) > 0 {
			parents[parentID] = true
		}
	}
	out := make([]dto.SessionPointerEdge, 0)
	for parentID := range parents {
		out = append(out, g.childrenOfLocked(parentID)...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ParentID != out[j].ParentID {
			return out[i].ParentID < out[j].ParentID
		}
		return out[i].ChildID < out[j].ChildID
	})
	return out
}

// LaunchOf 返回档案里的启动信息（没有则 nil）。
func (g *SessionGraph) LaunchOf(sessionID string) *dto.SessionLaunch {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return copyLaunch(g.launch[trimID(sessionID)])
}

// GraphConflicts 返回最近一次核对出来的两侧不一致（副本）。
func (g *SessionGraph) GraphConflicts() []GraphDiscrepancy {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return append([]GraphDiscrepancy(nil), g.conflicts...)
}

// Rebuild 用一次扫描的两侧读数整体重建图索引：取并集建图，逐边核对，最后查环。
// 它在临时结构上算完再一次换入，在线请求不会看到半张图。返回的冲突清单同时
// 记进图索引（GraphConflicts）与日志。
func (g *SessionGraph) Rebuild(sides []SessionSides) []GraphDiscrepancy {
	next := &SessionGraph{
		provenance:   map[string][]string{},
		byProvenance: map[string]map[string]bool{},
		topoEdges:    map[string]map[string]dto.SessionPointerEdge{},
		launch:       map[string]*dto.SessionLaunch{},
	}
	var conflicts []GraphDiscrepancy
	add := func(kind GraphConflictKind, parentID, childID, reason string) {
		conflicts = append(conflicts, GraphDiscrepancy{Kind: kind, ParentID: parentID, ChildID: childID, Reason: reason})
	}
	for _, side := range sides {
		sessionID := trimID(side.SessionID)
		if sessionID == "" {
			continue
		}
		next.provenance[sessionID] = dto.NormalizeSessionParents(side.Parents)
		for _, parent := range next.provenance[sessionID] {
			if next.byProvenance[parent] == nil {
				next.byProvenance[parent] = map[string]bool{}
			}
			next.byProvenance[parent][sessionID] = true
		}
		next.launch[sessionID] = copyLaunch(side.Launch)
		if side.TopologyError != "" {
			add(GraphConflictTopologyUnreadable, sessionID, "", side.TopologyError)
		}
		for _, edge := range side.Topology.Edges {
			parentID, childID := sessionID, trimID(edge.ChildID)
			if trimID(edge.ParentID) != "" && trimID(edge.ParentID) != sessionID {
				add(GraphConflictEdgeOwnerMismatch, sessionID, childID,
					fmt.Sprintf("拓扑表里的行声明 parent=%q，按表的主人 %q 计", edge.ParentID, sessionID))
			}
			if childID == "" {
				continue
			}
			edge.ParentID, edge.ChildID = parentID, childID
			// 同一条边出现多行时在册的优先：它决定这条边算不算数。
			if previous, ok := next.topoEdges[parentID][childID]; ok && !edge.Active && previous.Active {
				continue
			}
			if next.topoEdges[parentID] == nil {
				next.topoEdges[parentID] = map[string]dto.SessionPointerEdge{}
			}
			next.topoEdges[parentID][childID] = edge
		}
	}
	// 逐边核对：拓扑表的行 ↔ 下级的溯源。
	for parentID, rows := range next.topoEdges {
		for childID, row := range rows {
			listed := next.byProvenance[parentID][childID]
			switch {
			case row.Active && !listed:
				add(GraphConflictMissingProvenance, parentID, childID, "上级拓扑表有在册的行，下级溯源里没有这个上级")
			case !row.Active && listed:
				add(GraphConflictStaleProvenance, parentID, childID, "上级拓扑表里这条边已结束，下级溯源里仍留着这个上级")
			}
		}
	}
	for parentID, children := range next.byProvenance {
		for childID := range children {
			if _, ok := next.topoEdges[parentID][childID]; !ok {
				add(GraphConflictMissingTopology, parentID, childID, "下级溯源里有这个上级，上级拓扑表里没有对应的行")
			}
		}
	}
	sort.Slice(conflicts, func(i, j int) bool {
		if conflicts[i].Kind != conflicts[j].Kind {
			return conflicts[i].Kind < conflicts[j].Kind
		}
		if conflicts[i].ParentID != conflicts[j].ParentID {
			return conflicts[i].ParentID < conflicts[j].ParentID
		}
		return conflicts[i].ChildID < conflicts[j].ChildID
	})
	for _, cycle := range findCycles(next) {
		add(GraphConflictCycle, cycle[0], cycle[1], "两侧数据合起来出现了环")
	}

	g.mu.Lock()
	g.provenance, g.byProvenance = next.provenance, next.byProvenance
	g.topoEdges, g.launch, g.conflicts = next.topoEdges, next.launch, conflicts
	g.mu.Unlock()
	for _, conflict := range conflicts {
		g.logf("会话图两侧不一致：%s", conflict)
	}
	return append([]GraphDiscrepancy(nil), conflicts...)
}

// findCycles 沿「下级 → 上级」找出所有回边。无环图里沿溯源向上走不会回到出发点的
// 后代；回到了就是一条环。
func findCycles(index *SessionGraph) [][]string {
	const (
		white = 0
		grey  = 1
		black = 2
	)
	color := map[string]int{}
	var cycles [][]string
	var visit func(node string)
	visit = func(node string) {
		color[node] = grey
		for _, parent := range index.parentsOfLocked(node) {
			switch color[parent] {
			case grey:
				// 回边 parent → … → node → parent。
				cycles = append(cycles, []string{parent, node})
			case white:
				visit(parent)
			}
		}
		color[node] = black
	}
	for node := range index.provenance {
		if color[node] == 0 {
			visit(node)
		}
	}
	for parent := range index.topoEdges {
		if color[parent] == 0 {
			visit(parent)
		}
	}
	sort.Slice(cycles, func(i, j int) bool {
		if cycles[i][0] != cycles[j][0] {
			return cycles[i][0] < cycles[j][0]
		}
		return cycles[i][1] < cycles[j][1]
	})
	return cycles
}

// WouldCycle 报告「把 parent 接成 child 的上级」会不会成环：parent 自己就是 child，
// 或者从 parent 沿溯源向上走会碰到 child。调用方在写入之前先问它，会成环就拒绝。
func (g *SessionGraph) WouldCycle(parentID string, childID string) bool {
	parentID, childID = trimID(parentID), trimID(childID)
	if parentID == "" || childID == "" {
		return false
	}
	if parentID == childID {
		return true
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	seen := map[string]bool{childID: true}
	queue := []string{parentID}
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		if seen[node] {
			return true
		}
		seen[node] = true
		queue = append(queue, g.parentsOfLocked(node)...)
	}
	return false
}

// Start 是启动遍历：深度优先，先上级，后自己。
//
// 已在线的上级不重复叫；菱形结构里每个节点只处理一次（已访问集跨整次遍历）。
// 目标自己已在线时不重复叫——调用方的语义是「叫齐它的上级」，不是「再拉一次」。
func (g *SessionGraph) Start(ctx context.Context, targetID string, hooks StartHooks) (StartResult, error) {
	targetID = trimID(targetID)
	result := StartResult{}
	if targetID == "" {
		return result, errors.New("hub: session graph Start 缺少目标会话")
	}
	if hooks.Wake == nil {
		return result, errors.New("hub: session graph Start 缺少 Wake")
	}
	g.traverseMu.Lock()
	defer g.traverseMu.Unlock()
	visited := map[string]bool{}
	online := func(sessionID string) bool {
		return hooks.IsOnline != nil && hooks.IsOnline(sessionID)
	}
	var visit func(sessionID string) error
	visit = func(sessionID string) error {
		if visited[sessionID] {
			return nil
		}
		visited[sessionID] = true
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, parent := range g.ParentsOf(sessionID) {
			if online(parent) {
				continue
			}
			if err := visit(parent); err != nil {
				return err
			}
		}
		if online(sessionID) {
			return nil
		}
		if err := hooks.Wake(ctx, sessionID); err != nil {
			return fmt.Errorf("hub: 唤醒会话 %s: %w", sessionID, err)
		}
		result.Woken = append(result.Woken, sessionID)
		return nil
	}
	if err := visit(targetID); err != nil {
		return result, err
	}
	return result, nil
}

// Close 是关闭遍历：深度优先，先后代，后自己。
//
// 对 node 的每条在册边（合并盘上 ListTopo 与内存 ChildrenOf）：把拓扑表里的行置 end
// （WriteTopo）、从下级的溯源里去掉 node（RemoveParent）；下级的溯源因此为空时，
// 递归关闭它——还有别的上级的下级不动。后代都结束之后才归档 node 自己。
//
// 写失败即中止并返回错误：此时盘上可能只完成了一部分，已解除的边不会回滚（下一次
// 关闭会接着做完；置 end 与去溯源都是幂等的）。
func (g *SessionGraph) Close(ctx context.Context, nodeID string, hooks CloseHooks) (CloseResult, error) {
	nodeID = trimID(nodeID)
	result := CloseResult{}
	if nodeID == "" {
		return result, errors.New("hub: session graph Close 缺少起始会话")
	}
	g.traverseMu.Lock()
	defer g.traverseMu.Unlock()
	visited := map[string]bool{}
	var closeNode func(sessionID string) error
	closeNode = func(sessionID string) error {
		if visited[sessionID] {
			return nil
		}
		visited[sessionID] = true
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := g.mergedActiveChildren(ctx, sessionID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			childID := trimID(row.ChildID)
			if childID == "" || !row.Active {
				continue
			}
			if err := g.endEdge(ctx, sessionID, row); err != nil {
				return err
			}
			result.EndedEdges = append(result.EndedEdges, row)
			remaining, missingOnDisk, err := g.removeParentEdge(ctx, childID, sessionID)
			if err != nil {
				return err
			}
			if missingOnDisk && row.PointerID != "" {
				continue // 下级目录已不存在于盘上：无需递归归档
			}
			if remaining == 0 {
				if err := closeNode(childID); err != nil {
					return err
				}
			}
		}
		if hooks.Archive != nil {
			if err := hooks.Archive(ctx, sessionID); err != nil {
				return fmt.Errorf("hub: 归档会话 %s: %w", sessionID, err)
			}
		}
		result.Archived = append(result.Archived, sessionID)
		return nil
	}
	if err := closeNode(nodeID); err != nil {
		return result, err
	}
	return result, nil
}

// DetachParent 解除一条具体的「parentID → childID」边（拓扑表置 end + 下级溯源去父 + 同步内存索引），
// 返回解除后 childID 剩余的上级数。用于归档单个下级会话时释放每父配额。
func (g *SessionGraph) DetachParent(ctx context.Context, parentID, childID string) (int, error) {
	parentID, childID = trimID(parentID), trimID(childID)
	if parentID == "" || childID == "" {
		return 0, nil
	}
	g.traverseMu.Lock()
	defer g.traverseMu.Unlock()
	rows, err := g.mergedActiveChildren(ctx, parentID)
	if err != nil {
		return 0, err
	}
	row := dto.SessionPointerEdge{ParentID: parentID, ChildID: childID, Active: true}
	for _, candidate := range rows {
		if trimID(candidate.ChildID) == childID {
			row = candidate
			break
		}
	}
	if err := g.endEdge(ctx, parentID, row); err != nil {
		return 0, err
	}
	remaining, _, err := g.removeParentEdge(ctx, childID, parentID)
	if err != nil {
		return 0, err
	}
	return remaining, nil
}

// mergedActiveChildren 合并盘上 ListTopo（若已装配）与内存 ChildrenOf(sessionID) 的在册边。
// 同一 childID 同时存在于盘上与内存时以盘上拓扑表为准（含 PointerID 与 Active 判定）。
func (g *SessionGraph) mergedActiveChildren(ctx context.Context, sessionID string) ([]dto.SessionPointerEdge, error) {
	diskSeen := map[string]bool{}
	activeByChild := map[string]dto.SessionPointerEdge{}
	if g.topo != nil {
		rows, err := g.topo.ListTopo(ctx, sessionID)
		if err != nil && !errors.Is(err, dto.ErrSessionDirectoryNotFound) {
			return nil, fmt.Errorf("hub: 读会话 %s 的拓扑表: %w", sessionID, err)
		}
		for _, row := range rows {
			childID := trimID(row.ChildID)
			if childID == "" {
				continue
			}
			diskSeen[childID] = true
			if row.Active {
				row.ParentID = sessionID
				row.ChildID = childID
				activeByChild[childID] = row
			}
		}
	}
	for _, memRow := range g.ChildrenOf(sessionID) {
		childID := trimID(memRow.ChildID)
		if childID == "" || diskSeen[childID] || !memRow.Active {
			continue
		}
		memRow.ParentID = sessionID
		memRow.ChildID = childID
		activeByChild[childID] = memRow
	}
	out := make([]dto.SessionPointerEdge, 0, len(activeByChild))
	for _, row := range activeByChild {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChildID < out[j].ChildID })
	return out, nil
}

// removeParentEdge 从下级溯源（盘上 + 内存）中移除 parentID，返回剩余上级数与是否盘上目录已缺失。
func (g *SessionGraph) removeParentEdge(ctx context.Context, childID, parentID string) (remaining int, missingOnDisk bool, err error) {
	if g.topo != nil {
		if rmErr := g.topo.RemoveParent(ctx, childID, parentID); rmErr != nil &&
			!errors.Is(rmErr, dto.ErrSessionDirectoryNotFound) {
			return 0, false, fmt.Errorf("hub: 从会话 %s 的溯源里去掉 %s: %w", childID, parentID, rmErr)
		}
		provenance, readErr := g.topo.ReadProvenance(ctx, childID)
		if errors.Is(readErr, dto.ErrSessionDirectoryNotFound) {
			g.removeParentInMemory(childID, parentID)
			return len(g.ParentsOf(childID)), true, nil
		}
		if readErr != nil {
			return 0, false, fmt.Errorf("hub: 读会话 %s 的溯源: %w", childID, readErr)
		}
		g.PutProvenance(childID, provenance)
		return len(provenance.Parents), false, nil
	}
	g.removeParentInMemory(childID, parentID)
	return len(g.ParentsOf(childID)), false, nil
}

func (g *SessionGraph) removeParentInMemory(childID, parentID string) {
	childID, parentID = trimID(childID), trimID(parentID)
	g.mu.Lock()
	defer g.mu.Unlock()
	if children := g.byProvenance[parentID]; children != nil {
		delete(children, childID)
		if len(children) == 0 {
			delete(g.byProvenance, parentID)
		}
	}
	prev := g.provenance[childID]
	if len(prev) == 0 {
		return
	}
	kept := make([]string, 0, len(prev))
	for _, p := range prev {
		if p != parentID {
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		delete(g.provenance, childID)
	} else {
		g.provenance[childID] = kept
	}
}

// endEdge 把一条边在两侧落盘的拓扑表一侧置 end，并同步内存索引。
// 只记在内存或下级溯源里的边（没有指针行）无需回写盘面，但仍须将内存边置非活跃。
func (g *SessionGraph) endEdge(ctx context.Context, parentID string, row dto.SessionPointerEdge) error {
	if g.topo != nil && row.PointerID != "" {
		if err := g.topo.WriteTopo(ctx, parentID, dto.SessionTopologyChange{EndPointerIDs: []string{row.PointerID}}); err != nil &&
			!errors.Is(err, dto.ErrSessionDirectoryNotFound) {
			return fmt.Errorf("hub: 解除会话 %s → %s 的边: %w", parentID, row.ChildID, err)
		}
	}
	ended := row
	ended.ParentID = trimID(parentID)
	ended.ChildID = trimID(row.ChildID)
	ended.Active = false
	g.PutEdge(ended)
	return nil
}

func trimID(value string) string { return strings.TrimSpace(value) }
