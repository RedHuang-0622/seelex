package hub

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// session_graph_test.go —— docs/2026-12-12-child-session-management/plan.md §4.4 B2-2
// 的七条先红后绿用例（D17、D25、D26）。
//
// 夹具 fakeTopology 是 SessionTopology 端口的内存实现：它只模拟「两侧落盘数据」
// （上级的拓扑表、下级的溯源）与写失败，不认识存储格式——遍历只许依赖端口读法。

type fakeTopology struct {
	topo     map[string][]dto.SessionPointerEdge
	parents  map[string][]string
	launch   map[string]*dto.SessionLaunch
	archived map[string]bool

	failTopoWrite       bool
	failProvenanceWrite bool
}

func newFakeTopology() *fakeTopology {
	return &fakeTopology{
		topo:     map[string][]dto.SessionPointerEdge{},
		parents:  map[string][]string{},
		launch:   map[string]*dto.SessionLaunch{},
		archived: map[string]bool{},
	}
}

func (f *fakeTopology) edge(parent, child, pointerID string) {
	f.topo[parent] = append(f.topo[parent], dto.SessionPointerEdge{
		PointerID: pointerID, ParentID: parent, ChildID: child, Active: true,
	})
	f.parents[child] = append(f.parents[child], parent)
}

func (f *fakeTopology) ListTopo(_ context.Context, sessionID string) ([]dto.SessionPointerEdge, error) {
	return append([]dto.SessionPointerEdge(nil), f.topo[sessionID]...), nil
}

func (f *fakeTopology) ReadProvenance(_ context.Context, sessionID string) (dto.SessionProvenance, error) {
	if f.archived[sessionID] {
		return dto.SessionProvenance{}, dto.ErrSessionDirectoryNotFound
	}
	return dto.SessionProvenance{
		Parents: append([]string(nil), f.parents[sessionID]...),
		Launch:  f.launch[sessionID],
	}, nil
}

func (f *fakeTopology) WriteTopo(_ context.Context, sessionID string, change dto.SessionTopologyChange) error {
	if f.failTopoWrite {
		return errors.New("模拟：上级拓扑表写失败")
	}
	ended := map[string]bool{}
	for _, id := range change.EndPointerIDs {
		ended[id] = true
	}
	rows := f.topo[sessionID]
	for index := range rows {
		if ended[rows[index].PointerID] {
			rows[index].Active = false
		}
	}
	return nil
}

func (f *fakeTopology) RemoveParent(_ context.Context, childID, parentID string) error {
	if f.failProvenanceWrite {
		return errors.New("模拟：下级溯源写失败")
	}
	kept := make([]string, 0, len(f.parents[childID]))
	for _, parent := range f.parents[childID] {
		if parent != parentID {
			kept = append(kept, parent)
		}
	}
	f.parents[childID] = kept
	return nil
}

// graphFakeScanner 把夹具里的两侧数据当成一次数据根扫描。
type graphFakeScanner struct {
	fake   *fakeTopology
	onScan func()
}

func (s *graphFakeScanner) ScanSessions(context.Context) (StoreScan, error) {
	if s.onScan != nil {
		s.onScan()
	}
	return StoreScan{Sessions: sidesOf(s.fake)}, nil
}

// sidesOf 把夹具展开成扫描行：每个会话一行，带上自己的溯源与拓扑表。
func sidesOf(fake *fakeTopology) []StoreSession {
	seen := map[string]bool{}
	var order []string
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			order = append(order, id)
		}
	}
	for parent := range fake.topo {
		add(parent)
		for _, edge := range fake.topo[parent] {
			add(edge.ChildID)
		}
	}
	for child := range fake.parents {
		add(child)
	}
	out := make([]StoreSession, 0, len(order))
	for _, id := range order {
		out = append(out, StoreSession{
			SessionID: id,
			Parents:   append([]string(nil), fake.parents[id]...),
			Launch:    fake.launch[id],
			Topology:  dto.SessionTopologyView{Edges: append([]dto.SessionPointerEdge(nil), fake.topo[id]...)},
		})
	}
	return out
}

// reindexGraph 跑一次冷启动重建并返回图索引。
func reindexGraph(t *testing.T, fake *fakeTopology) (*SessionGraph, ReindexReport) {
	t.Helper()
	graph := NewSessionGraph(fake, nil)
	report, err := Reindex(context.Background(), ReindexOptions{
		Scanner: &graphFakeScanner{fake: fake},
		Index:   NewMemoryIndex(),
		Graph:   graph,
	})
	if err != nil {
		t.Fatalf("Reindex: %v", err)
	}
	return graph, report
}

func wantIDs(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if len(got) == 0 {
		got = nil
	}
	if len(want) == 0 {
		want = nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s = %v，want %v", what, got, want)
	}
}

func childIDs(edges []dto.SessionPointerEdge) []string {
	out := make([]string, 0, len(edges))
	for _, edge := range edges {
		out = append(out, edge.ChildID)
	}
	return out
}

// recorder 记录遍历的唤醒 / 归档顺序。
type recorder struct {
	online   map[string]bool
	woken    []string
	archived []string
}

func (r *recorder) startHooks() StartHooks {
	return StartHooks{
		IsOnline: func(sessionID string) bool { return r.online[sessionID] },
		Wake: func(_ context.Context, sessionID string) error {
			r.woken = append(r.woken, sessionID)
			r.online[sessionID] = true
			return nil
		},
	}
}

func (r *recorder) closeHooks() CloseHooks {
	return CloseHooks{
		Archive: func(_ context.Context, sessionID string) error {
			r.archived = append(r.archived, sessionID)
			return nil
		},
	}
}

// TestGraphIndexSurvivesReindex（D17）：父子关系落盘在两侧，hub 重启（Reindex）之后
// 图索引仍然给出正确的 ParentsOf 与 ChildrenOf。
func TestGraphIndexSurvivesReindex(t *testing.T) {
	fake := newFakeTopology()
	fake.edge("parent", "child", "ptr-1")
	fake.launch["child"] = &dto.SessionLaunch{Kind: "subagent", Workspace: "ws-1"}

	graph, report := reindexGraph(t, fake)
	if len(report.GraphConflicts) != 0 {
		t.Fatalf("两侧一致的边不应报冲突：%+v", report.GraphConflicts)
	}
	wantIDs(t, "ParentsOf(child)", graph.ParentsOf("child"), "parent")
	if got := graph.ChildrenOf("parent"); len(got) != 1 || got[0].ChildID != "child" || got[0].PointerID != "ptr-1" || !got[0].Active {
		t.Fatalf("ChildrenOf(parent) = %+v", got)
	}
	wantIDs(t, "ChildrenOf(child)", childIDs(graph.ChildrenOf("child")))
	wantIDs(t, "ParentsOf(parent)", graph.ParentsOf("parent"))
	if graph.LaunchOf("child") == nil || graph.LaunchOf("child").Workspace != "ws-1" {
		t.Fatalf("LaunchOf(child) = %+v，want workspace=ws-1", graph.LaunchOf("child"))
	}
}

// TestStartWakesAncestorsFirst（D25）：三级都休眠，启动最下级，唤醒顺序是祖父、上级、下级。
func TestStartWakesAncestorsFirst(t *testing.T) {
	fake := newFakeTopology()
	fake.edge("grand", "parent", "ptr-1")
	fake.edge("parent", "child", "ptr-2")
	graph, _ := reindexGraph(t, fake)

	rec := &recorder{online: map[string]bool{}}
	if _, err := graph.Start(context.Background(), "child", rec.startHooks()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	wantIDs(t, "唤醒顺序", rec.woken, "grand", "parent", "child")
}

// TestStartVisitsDiamondOnce（D25）：菱形结构（顶 → 左、右 → 底）里每个节点只唤醒一次，
// 且任一节点被唤醒时它的上级都已在线。
func TestStartVisitsDiamondOnce(t *testing.T) {
	fake := newFakeTopology()
	fake.edge("apex", "left", "ptr-1")
	fake.edge("apex", "right", "ptr-2")
	fake.edge("left", "base", "ptr-3")
	fake.edge("right", "base", "ptr-4")
	graph, _ := reindexGraph(t, fake)

	rec := &recorder{online: map[string]bool{}}
	wake := rec.startHooks()
	inner := wake.Wake
	wake.Wake = func(ctx context.Context, sessionID string) error {
		for _, parent := range graph.ParentsOf(sessionID) {
			if !rec.online[parent] {
				t.Errorf("唤醒 %s 时它的上级 %s 还不在线", sessionID, parent)
			}
		}
		return inner(ctx, sessionID)
	}
	if _, err := graph.Start(context.Background(), "base", wake); err != nil {
		t.Fatalf("Start: %v", err)
	}
	count := map[string]int{}
	for _, id := range rec.woken {
		count[id]++
	}
	if len(rec.woken) != 4 || count["apex"] != 1 || count["left"] != 1 || count["right"] != 1 || count["base"] != 1 {
		t.Fatalf("唤醒序列 = %v，want 四个节点各一次", rec.woken)
	}
	if rec.woken[len(rec.woken)-1] != "base" {
		t.Fatalf("目标必须最后唤醒：%v", rec.woken)
	}

	// 已在线的上级不重复叫。
	before := len(rec.woken)
	if _, err := graph.Start(context.Background(), "base", rec.startHooks()); err != nil {
		t.Fatalf("Start 二次: %v", err)
	}
	if len(rec.woken) != before {
		t.Fatalf("全部在线时不应再唤醒任何人：%v", rec.woken[before:])
	}
}

// TestCloseCascadesDepthFirst（D25）：关闭上级，后代先于上级结束。
func TestCloseCascadesDepthFirst(t *testing.T) {
	fake := newFakeTopology()
	fake.edge("grand", "parent", "ptr-1")
	fake.edge("parent", "child", "ptr-2")
	graph, _ := reindexGraph(t, fake)

	rec := &recorder{}
	result, err := graph.Close(context.Background(), "grand", rec.closeHooks())
	if err != nil {
		t.Fatalf("Close: %v", err)
	}
	wantIDs(t, "归档顺序", rec.archived, "child", "parent", "grand")
	if len(result.EndedEdges) != 2 {
		t.Fatalf("解除的边数 = %d，want 2", len(result.EndedEdges))
	}
	// 两侧都落了盘：拓扑表的行置 end、溯源里去掉上级。
	for _, parent := range []string{"grand", "parent"} {
		for _, edge := range fake.topo[parent] {
			if edge.Active {
				t.Errorf("关闭后 %s 的拓扑行 %s 仍为 active", parent, edge.PointerID)
			}
		}
	}
	for _, child := range []string{"parent", "child"} {
		if len(fake.parents[child]) != 0 {
			t.Errorf("关闭后 %s 的溯源应为空：%v", child, fake.parents[child])
		}
	}
	wantIDs(t, "关闭后 ChildrenOf(grand)", childIDs(graph.ChildrenOf("grand")))
}

// TestCloseWithSharedChildKeepsItUntilLastParent（D25）：关闭 P1，C 仍 active 且溯源只剩
// P2；关闭 P2，C 才被关闭。
func TestCloseWithSharedChildKeepsItUntilLastParent(t *testing.T) {
	fake := newFakeTopology()
	fake.edge("p1", "shared", "ptr-1")
	fake.edge("p2", "shared", "ptr-2")
	fake.edge("shared", "leaf", "ptr-3")
	graph, _ := reindexGraph(t, fake)

	rec := &recorder{}
	if _, err := graph.Close(context.Background(), "p1", rec.closeHooks()); err != nil {
		t.Fatalf("Close(p1): %v", err)
	}
	wantIDs(t, "关闭 p1 后的归档", rec.archived, "p1")
	edges := graph.ChildrenOf("p2")
	if len(edges) != 1 || edges[0].ChildID != "shared" || !edges[0].Active {
		t.Fatalf("关闭 p1 后 ChildrenOf(p2) = %+v，want shared 仍 active", edges)
	}
	wantIDs(t, "关闭 p1 后 ParentsOf(shared)", graph.ParentsOf("shared"), "p2")

	if _, err := graph.Close(context.Background(), "p2", rec.closeHooks()); err != nil {
		t.Fatalf("Close(p2): %v", err)
	}
	wantIDs(t, "关闭 p2 后的归档", rec.archived, "p1", "leaf", "shared", "p2")
	wantIDs(t, "关闭 p2 后 ParentsOf(shared)", graph.ParentsOf("shared"))
}

// TestWouldCycleRefusesAncestorEdge：会造成环的边在写入之前被拒绝。
func TestWouldCycleRefusesAncestorEdge(t *testing.T) {
	fake := newFakeTopology()
	fake.edge("grand", "parent", "ptr-1")
	fake.edge("parent", "child", "ptr-2")
	graph, _ := reindexGraph(t, fake)

	cases := []struct {
		parent, child string
		cycle         bool
	}{
		{"child", "grand", true},   // 回指祖先
		{"child", "parent", true},  // 回指直接上级
		{"parent", "grand", true},  // 上级与下级对调
		{"parent", "parent", true}, // 指向自己
		{"grand", "newcomer", false},
		{"newcomer", "grand", false},
		{"newcomer", "other", false},
	}
	for _, testCase := range cases {
		if got := graph.WouldCycle(testCase.parent, testCase.child); got != testCase.cycle {
			t.Errorf("WouldCycle(%s → %s) = %v，want %v", testCase.parent, testCase.child, got, testCase.cycle)
		}
	}
}

// TestBothSidesStayConsistent（D26）：
//  1. 经建档路径产生的边两侧都有记录；
//  2. 模拟一侧写失败：下一轮对账如实报出只在一侧的边，图按并集仍看得见它（以拓扑表为准）；
//  3. 补齐后下一轮对账归零。
func TestBothSidesStayConsistent(t *testing.T) {
	fake := newFakeTopology()
	// 健康路径：上级拓扑表与下级溯源都写成功。
	fake.edge("parent", "child", "ptr-1")
	graph, report := reindexGraph(t, fake)
	if len(report.GraphConflicts) != 0 || len(graph.GraphConflicts()) != 0 {
		t.Fatalf("两侧都有记录的边不应报冲突：%+v", graph.GraphConflicts())
	}

	// 上级拓扑表写失败：只有下级的溯源落了盘。
	fake.parents["orphan-child"] = []string{"parent"}
	fake.failTopoWrite = true
	graph, report = reindexGraph(t, fake)
	conflicts := graph.GraphConflicts()
	if len(report.GraphConflicts) != 1 || len(conflicts) != 1 {
		t.Fatalf("一侧写失败的边应恰好报一条冲突：report=%+v graph=%+v", report.GraphConflicts, conflicts)
	}
	if conflicts[0].ParentID != "parent" || conflicts[0].ChildID != "orphan-child" || conflicts[0].Kind != GraphConflictMissingTopology {
		t.Fatalf("冲突 = %+v，want parent → orphan-child 的 missing_topology", conflicts[0])
	}
	// 并集：这条边仍然可见，启动遍历不会漏掉它的上级。
	wantIDs(t, "一侧缺失时 ParentsOf(orphan-child)", graph.ParentsOf("orphan-child"), "parent")

	// 对账补齐：写者按冲突清单补上自己那一侧，下一轮对账归零。
	fake.topo["parent"] = append(fake.topo["parent"], dto.SessionPointerEdge{
		PointerID: "ptr-2", ParentID: "parent", ChildID: "orphan-child", Active: true,
	})
	fake.failTopoWrite = false
	graph, report = reindexGraph(t, fake)
	if len(report.GraphConflicts) != 0 || len(graph.GraphConflicts()) != 0 {
		t.Fatalf("补齐后不应再有冲突：%+v", graph.GraphConflicts())
	}

	// 反向：上级拓扑表有 active 行、下级溯源里没有这个上级 → 以拓扑表为准，边仍入图。
	fake.edge("parent", "silent-child", "ptr-3")
	fake.parents["silent-child"] = nil
	graph, _ = reindexGraph(t, fake)
	conflicts = graph.GraphConflicts()
	if len(conflicts) != 1 || conflicts[0].Kind != GraphConflictMissingProvenance || conflicts[0].ChildID != "silent-child" {
		t.Fatalf("冲突 = %+v，want silent-child 的 missing_provenance", conflicts)
	}
	wantIDs(t, "以拓扑表为准的 ChildrenOf(parent)", childIDs(graph.ChildrenOf("parent")), "child", "orphan-child", "silent-child")
}

// TestCloseMergesDiskAndMemoryEdges（P1-6）：
// 仅存在于内存图或子溯源的边（盘上父拓扑表尚无行）在 Close 时同样会被解除并级联归档。
func TestCloseMergesDiskAndMemoryEdges(t *testing.T) {
	fake := newFakeTopology()
	// disk-child 在两侧落盘；prov-child 仅在子溯源；mem-child 仅在内存图（模拟刚建档尚未落盘）。
	fake.edge("parent", "disk-child", "ptr-1")
	fake.parents["prov-child"] = []string{"parent"}
	graph, _ := reindexGraph(t, fake)
	graph.PutEdge(dto.SessionPointerEdge{ParentID: "parent", ChildID: "mem-child", Active: true})
	graph.PutProvenance("mem-child", dto.SessionProvenance{Parents: []string{"parent"}})

	rec := &recorder{}
	result, err := graph.Close(context.Background(), "parent", rec.closeHooks())
	if err != nil {
		t.Fatalf("Close: %v", err)
	}
	wantIDs(t, "归档顺序", rec.archived, "disk-child", "mem-child", "prov-child", "parent")
	if len(result.EndedEdges) != 3 {
		t.Fatalf("解除边数 = %d，want 3（%+v）", len(result.EndedEdges), result.EndedEdges)
	}
	wantIDs(t, "关闭后 ChildrenOf(parent)", childIDs(graph.ChildrenOf("parent")))
	if len(fake.parents["prov-child"]) != 0 {
		t.Fatalf("prov-child 盘上溯源应已去父，实得 %v", fake.parents["prov-child"])
	}
}

// TestLiveEdgesIncludesProvenanceOnlyParents（P2-10）：
// LiveEdges() 合并 topoEdges 与 byProvenance 父键集合，不漏计仅存于下级溯源的边。
func TestLiveEdgesIncludesProvenanceOnlyParents(t *testing.T) {
	fake := newFakeTopology()
	fake.parents["only-prov-child"] = []string{"prov-parent"}
	graph, report := reindexGraph(t, fake)
	edges := graph.LiveEdges()
	if len(edges) != 1 || edges[0].ParentID != "prov-parent" || edges[0].ChildID != "only-prov-child" {
		t.Fatalf("LiveEdges() = %+v，want [prov-parent → only-prov-child]", edges)
	}
	if report.GraphEdges != 1 {
		t.Fatalf("ReindexReport.GraphEdges = %d，want 1", report.GraphEdges)
	}
}
