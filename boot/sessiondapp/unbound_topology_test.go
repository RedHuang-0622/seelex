package sessiondapp

import (
	"bytes"
	"context"
	"path/filepath"
	"reflect"
	"testing"

	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/sessiontopology"
)

// unbound_topology_test.go —— 未绑定项目（projectID == ""）会话的拓扑、里程碑、
// 子会话指针与溯源落盘判据（v35 E2E P0-1 / P0-2 红转绿用例）。
//
// store/layout 把 projectID == "" 稳定哈希到 project-e3b0c44298fc1c14（真实盘面目录），
// session_scan / Reindex 会扫描全部 project-* 目录；因此 projectID == "" 是合法作用域，
// 不得被 topologySession / recordChildPointer / writeLaunchProvenance 提前拦截。

func TestUnboundSessionMilestonesAndSpawn(t *testing.T) {
	opened, err := InitStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("InitStore: %v", err)
	}
	defer func() { _ = opened.Close() }()

	topology := sessiontopology.New(opened.Stores.Layout, nil)
	hub, caller := newTestChildHub()
	var warnings bytes.Buffer
	hub.SetWarn(func(msg string) { warnings.WriteString(msg) })
	hub.BindTopology(topology, "", "parent-unbound")
	milestones := newChildMilestonesHub(hub)
	ctx := context.Background()

	// 1. goal_milestone (Upsert) on unbound session (projectID == "")
	saved, err := milestones.Upsert(ctx, toolreg.Milestone{
		ID:     "m-1",
		Title:  "调研阶段",
		Status: "pending",
	})
	if err != nil {
		t.Fatalf("Upsert on unbound session failed: %v", err)
	}
	if saved.ID != "m-1" || saved.Title != "调研阶段" {
		t.Fatalf("unexpected saved milestone: %+v", saved)
	}

	// 2. Ready on unbound session (both existing and auto-created)
	ready, ok, err := milestones.Ready(ctx, "m-1")
	if err != nil || !ok || ready.ID != "m-1" {
		t.Fatalf("Ready(m-1) = (%+v, %v, %v), want ready", ready, ok, err)
	}

	// 3. session_spawn(milestone="m-1") on unbound session persists pointer in topology
	created, err := hub.Spawn(ctx, toolreg.SpawnRequest{
		Title:       "子代理调研",
		Input:       "执行调研",
		MilestoneID: "m-1",
	})
	if err != nil {
		t.Fatalf("Spawn on unbound session failed: %v", err)
	}
	if created.SessionID == "" {
		t.Fatal("Spawn returned empty child session ID")
	}
	if caller.createParams.WorkspaceID != "" {
		t.Fatalf("unbound spawn WorkspaceID = %q, want empty", caller.createParams.WorkspaceID)
	}
	if warnings.Len() > 0 {
		t.Fatalf("unexpected topology warning on unbound spawn: %s", warnings.String())
	}

	persisted, err := topology.ReadIn("", "parent-unbound")
	if err != nil {
		t.Fatalf("ReadIn unbound topology: %v", err)
	}
	if len(persisted.Milestones) != 1 || persisted.Milestones[0].ID != "m-1" {
		t.Fatalf("persisted milestones = %+v, want [m-1]", persisted.Milestones)
	}
	if len(persisted.Rows) != 1 || persisted.Rows[0].SessionID != created.SessionID || persisted.Rows[0].MilestoneID != "m-1" {
		t.Fatalf("persisted pointer rows = %+v, want child=%s milestone=m-1", persisted.Rows, created.SessionID)
	}
}

func TestUnboundSessionRecordChildPointer(t *testing.T) {
	opened, err := InitStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("InitStore: %v", err)
	}
	defer func() { _ = opened.Close() }()

	var errOut bytes.Buffer
	app := &SessiondApp{
		opts: SessiondOptions{
			SessionID: "parent-unbound",
			ErrOut:    &errOut,
		},
		assembly: &SessionAssembly{
			Store: opened,
		},
	}
	if got := sessionProjectID(app.assembly); got != "" {
		t.Fatalf("expected unbound sessionProjectID == \"\", got %q", got)
	}

	app.recordChildPointer("child-unbound-1")
	if errOut.Len() > 0 {
		t.Fatalf("unexpected warning from recordChildPointer: %s", errOut.String())
	}

	topology := sessiontopology.New(opened.Stores.Layout, nil)
	persisted, err := topology.ReadIn("", "parent-unbound")
	if err != nil {
		t.Fatalf("ReadIn unbound topology: %v", err)
	}
	if len(persisted.Rows) != 1 || persisted.Rows[0].SessionID != "child-unbound-1" {
		t.Fatalf("persisted rows = %+v, want [child-unbound-1]", persisted.Rows)
	}
}

func TestUnboundSessionWriteLaunchProvenance(t *testing.T) {
	opened, err := InitStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("InitStore: %v", err)
	}
	defer func() { _ = opened.Close() }()

	var errOut bytes.Buffer
	app := &SessiondApp{
		opts: SessiondOptions{
			SessionID:   "child-unbound-1",
			Parents:     []string{"parent-unbound"},
			Kind:        "subagent",
			Persistence: string(dto.SubagentPersistenceBound),
			ErrOut:      &errOut,
		},
		wiring: TeammateWiring{
			RoleName:    "researcher",
			ToolsPolicy: "readonly",
		},
		assembly: &SessionAssembly{
			Store: opened,
		},
	}
	if got := sessionProjectID(app.assembly); got != "" {
		t.Fatalf("expected unbound sessionProjectID == \"\", got %q", got)
	}

	app.writeLaunchProvenance()
	if errOut.Len() > 0 {
		t.Fatalf("unexpected warning from writeLaunchProvenance: %s", errOut.String())
	}

	topology := sessiontopology.New(opened.Stores.Layout, func(id string) (string, bool) {
		if id == "child-unbound-1" {
			return "", true
		}
		return "", false
	})
	prov, err := topology.ReadProvenance(context.Background(), "child-unbound-1")
	if err != nil {
		t.Fatalf("ReadProvenance on unbound child: %v", err)
	}
	if !reflect.DeepEqual(prov.Parents, []string{"parent-unbound"}) {
		t.Fatalf("persisted parents = %v, want [parent-unbound]", prov.Parents)
	}
	if prov.Launch == nil || prov.Launch.Kind != "subagent" || prov.Launch.Profile != "researcher" || prov.Launch.ToolsPolicy != "readonly" {
		t.Fatalf("persisted launch = %+v, want kind=subagent profile=researcher tools_policy=readonly", prov.Launch)
	}
}
