package sessiontopology

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/internal/layout"
	"github.com/RedHuang-0622/seelex/store/pointer"
)

// topology_test.go —— 拓扑表与溯源的落盘判据（plan §4.4 B2-2 第 2 条）。

func newTestStore(t *testing.T) (*Store, *layout.Layout, map[string]bool) {
	t.Helper()
	exists := map[string]bool{}
	shared := layout.New(t.TempDir())
	return New(shared, func(sessionID string) (string, bool) {
		return "proj-1", exists[sessionID]
	}), shared, exists
}

func ensure(t *testing.T, shared *layout.Layout, exists map[string]bool, sessionID string) layout.Scope {
	t.Helper()
	scope := layout.Scope{ProjectID: "proj-1", SessionID: sessionID}
	if _, err := shared.EnsureGuide(scope); err != nil {
		t.Fatalf("EnsureGuide(%s): %v", sessionID, err)
	}
	exists[sessionID] = true
	return scope
}

func activeRow(id, child, milestone string) Row {
	return Row{Pointer: pointer.Pointer{
		ID: id, SessionID: child, Owner: "parent-1", State: pointer.PointerStateActive,
	}, MilestoneID: milestone}
}

func TestTopologyRoundTripAndEdges(t *testing.T) {
	store, shared, exists := newTestStore(t)
	parent := ensure(t, shared, exists, "parent-1")

	// 还没派发过下级：缺失 = 空表，不是错误。
	if read, err := store.Read(parent); err != nil || len(read.Rows) != 0 {
		t.Fatalf("缺失的拓扑表应读成空表：%+v %v", read, err)
	}
	topology := Topology{
		Rows: []Row{activeRow("ptr-1", "child-b", ""), activeRow("ptr-2", "child-a", "m-1")},
		Milestones: []dto.SessionMilestone{
			{ID: "m-1", Title: "登录", DependsOn: []string{"m-0"}},
			{ID: "m-0", Title: "骨架"},
		},
	}
	if err := store.Write(context.Background(), parent, topology); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if _, err := os.Stat(filepath.Join(shared.SessionRoot(parent), "metadata", "session_topology.json")); err != nil {
		t.Fatalf("拓扑表应落在 metadata/session_topology.json：%v", err)
	}
	read, err := store.Read(parent)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(read.Milestones) != 2 || read.Milestones[0].Title != "登录" || !reflect.DeepEqual(read.Milestones[0].DependsOn, []string{"m-0"}) {
		t.Fatalf("里程碑读回不一致：%+v", read.Milestones)
	}
	edges := read.Edges("parent-1")
	want := []dto.SessionPointerEdge{
		{PointerID: "ptr-2", ParentID: "parent-1", ChildID: "child-a", MilestoneID: "m-1", Active: true},
		{PointerID: "ptr-1", ParentID: "parent-1", ChildID: "child-b", Active: true},
	}
	if !reflect.DeepEqual(edges, want) {
		t.Fatalf("Edges = %+v，want %+v", edges, want)
	}
}

func TestTopologyNormalizeRejectsStructuralDamage(t *testing.T) {
	base := func() Topology {
		return Topology{
			Rows:       []Row{activeRow("ptr-1", "child-a", "")},
			Milestones: []dto.SessionMilestone{{ID: "m-1"}},
		}
	}
	cases := map[string]func(*Topology){
		"指针 ID 重复":    func(t *Topology) { t.Rows = append(t.Rows, activeRow("ptr-1", "child-b", "")) },
		"状态不在词表内":     func(t *Topology) { t.Rows[0].State = "paused" },
		"里程碑 ID 重复":   func(t *Topology) { t.Milestones = append(t.Milestones, dto.SessionMilestone{ID: "m-1"}) },
		"里程碑 ID 为空":   func(t *Topology) { t.Milestones = append(t.Milestones, dto.SessionMilestone{Title: "x"}) },
		"指针指向不存在的里程碑": func(t *Topology) { t.Rows[0].MilestoneID = "m-nope" },
	}
	for name, damage := range cases {
		topology := base()
		damage(&topology)
		if _, err := topology.Normalize(); err == nil {
			t.Errorf("%s：应被拒绝", name)
		}
	}
	if _, err := Decode(json.RawMessage(`{"rows":[{"id":"ptr-1"`)); err == nil {
		t.Error("损坏的载荷应解码失败")
	}
	if empty, err := Decode(nil); err != nil || len(empty.Rows) != 0 {
		t.Errorf("空载荷应读成空表：%+v %v", empty, err)
	}
}

func TestWriteTopoEndsOnlyActiveRowsIdempotently(t *testing.T) {
	store, shared, exists := newTestStore(t)
	parent := ensure(t, shared, exists, "parent-1")
	ctx := context.Background()
	if err := store.Write(ctx, parent, Topology{Rows: []Row{
		activeRow("ptr-1", "child-a", ""),
		activeRow("ptr-2", "child-b", ""),
	}}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := store.WriteTopo(ctx, "parent-1", dto.SessionTopologyChange{EndPointerIDs: []string{"ptr-1", "ptr-nope"}, At: time.Now().UTC()}); err != nil {
		t.Fatalf("WriteTopo: %v", err)
	}
	edges, err := store.ListTopo(ctx, "parent-1")
	if err != nil {
		t.Fatalf("ListTopo: %v", err)
	}
	if len(edges) != 2 || edges[0].Active || !edges[1].Active {
		t.Fatalf("置位后 Edges = %+v，want 只有 ptr-1 结束", edges)
	}
	// 重复置位幂等；里程碑清单不受回写影响。
	if err := store.Write(ctx, parent, Topology{
		Rows:       []Row{activeRow("ptr-1", "child-a", "m-1")},
		Milestones: []dto.SessionMilestone{{ID: "m-1", Title: "保留"}},
	}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := store.WriteTopo(ctx, "parent-1", dto.SessionTopologyChange{EndPointerIDs: []string{"ptr-1"}}); err != nil {
		t.Fatalf("WriteTopo: %v", err)
	}
	read, _ := store.Read(parent)
	if read.Milestones[0].Title != "保留" || read.Rows[0].State != pointer.PointerStateEnd {
		t.Fatalf("回写不应动里程碑清单：%+v", read)
	}

	// 会话目录不存在：与「存储故障」区分开。
	if err := store.WriteTopo(ctx, "ghost", dto.SessionTopologyChange{EndPointerIDs: []string{"ptr-1"}}); !errors.Is(err, dto.ErrSessionDirectoryNotFound) {
		t.Fatalf("不存在的会话应报 ErrSessionDirectoryNotFound：%v", err)
	}
	if _, err := store.ListTopo(ctx, "ghost"); !errors.Is(err, dto.ErrSessionDirectoryNotFound) {
		t.Fatalf("ListTopo(ghost) = %v", err)
	}
}

func TestProvenanceRoundTripAndRemoveParent(t *testing.T) {
	store, shared, exists := newTestStore(t)
	ctx := context.Background()
	if _, err := store.ReadProvenance(ctx, "child"); !errors.Is(err, dto.ErrSessionDirectoryNotFound) {
		t.Fatalf("没有档案的会话应报 ErrSessionDirectoryNotFound：%v", err)
	}
	child := ensure(t, shared, exists, "child")
	if provenance, err := store.ReadProvenance(ctx, "child"); err != nil || len(provenance.Parents) != 0 || provenance.Launch != nil {
		t.Fatalf("旧档案（没有溯源）应读成空读数：%+v %v", provenance, err)
	}
	launch := &dto.SessionLaunch{Kind: "subagent", Workspace: "ws-1"}
	if err := store.SetProvenance(child, dto.SessionProvenance{Parents: []string{" p2 ", "p1", "p1"}, Launch: launch}); err != nil {
		t.Fatalf("SetProvenance: %v", err)
	}
	launch.Workspace = "被调用方改动的副本"
	provenance, err := store.ReadProvenance(ctx, "child")
	if err != nil {
		t.Fatalf("ReadProvenance: %v", err)
	}
	if !reflect.DeepEqual(provenance.Parents, []string{"p1", "p2"}) || provenance.Launch == nil || provenance.Launch.Workspace != "ws-1" {
		t.Fatalf("溯源读回不一致：%+v", provenance)
	}
	// 溯源与既有 guide 字段共存：flag 不被写掉。
	if err := store.RemoveParent(ctx, "child", "p1"); err != nil {
		t.Fatalf("RemoveParent: %v", err)
	}
	if provenance, _ = store.ReadProvenance(ctx, "child"); !reflect.DeepEqual(provenance.Parents, []string{"p2"}) || provenance.Launch == nil {
		t.Fatalf("去掉一个上级后溯源 = %+v", provenance)
	}
	// 不在溯源里的上级：幂等。
	if err := store.RemoveParent(ctx, "child", "p1"); err != nil {
		t.Fatalf("RemoveParent(不存在): %v", err)
	}
	if err := store.RemoveParent(ctx, "ghost", "p1"); !errors.Is(err, dto.ErrSessionDirectoryNotFound) {
		t.Fatalf("RemoveParent(ghost) = %v", err)
	}
}

// TestAppendPointerInIsIdempotent —— B5 步骤 4：上级派发成功后追加指针行；
// 同一 child 在册时不重复追加，落盘后 Edges 能读到这条边。
func TestAppendPointerInIsIdempotent(t *testing.T) {
	store, shared, exists := newTestStore(t)
	parent := ensure(t, shared, exists, "parent-1")
	if err := store.AppendPointerIn(parent.ProjectID, parent.SessionID, "child-a", ""); err != nil {
		t.Fatalf("AppendPointerIn: %v", err)
	}
	if err := store.AppendPointerIn(parent.ProjectID, parent.SessionID, "child-a", ""); err != nil {
		t.Fatalf("重复追加必须幂等: %v", err)
	}
	read, err := store.Read(parent)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	edges := read.Edges(parent.SessionID)
	if len(edges) != 1 || edges[0].ChildID != "child-a" || !edges[0].Active {
		t.Fatalf("拓扑表应有且只有一条 child-a 在册边，实得 %+v", edges)
	}
	// 带不存在的里程碑：显式拒绝（不静默丢掉那一格）。
	if err := store.AppendPointerIn(parent.ProjectID, parent.SessionID, "child-b", "no-such-milestone"); err == nil {
		t.Fatal("指向不存在的里程碑必须失败")
	}
}
