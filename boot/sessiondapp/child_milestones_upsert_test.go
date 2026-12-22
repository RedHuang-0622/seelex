package sessiondapp

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/store/sessiontopology"
)

// child_milestones_upsert_test.go —— 里程碑端口"写→读"同一条链路（B6 遗留）。
//
// 判据：Upsert 落进本会话自己的拓扑表后，紧接着的 Ready 立刻读到它；未完成的依赖
// 被回填，依赖完成后闸门放开。这是 domain_swarm 投影与 session_spawn{domain_swarm} 之间的
// 唯一接线，不引入第二份里程碑清单。

func TestChildMilestonesUpsertIsReadableByReady(t *testing.T) {
	store, err := InitStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("InitStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	topology := sessiontopology.New(store.Stores.Layout, nil)
	hub := newChildSessionHub("parent-1")
	hub.BindTopology(topology, "proj-1", "parent-1")
	milestones := newChildMilestonesHub(hub)
	ctx := context.Background()

	saved, err := milestones.Upsert(ctx, toolreg.Milestone{
		Title: "实现", DependsOn: []string{"骨架"}, Status: "pending",
	})
	if err != nil {
		t.Fatalf("Upsert(实现): %v", err)
	}
	if saved.ID != "实现" {
		t.Fatalf("空 ID 应由标题派生稳定 ID：%+v", saved)
	}

	ready, ok, err := milestones.Ready(ctx, "实现")
	if err != nil {
		t.Fatalf("Ready(实现): %v", err)
	}
	if ok {
		t.Fatalf("依赖未完成时不得就绪：%+v", ready)
	}
	if !reflect.DeepEqual(ready.DependsOn, []string{"骨架"}) {
		t.Fatalf("未完成依赖应被回填：%+v", ready.DependsOn)
	}

	if _, err := milestones.Upsert(ctx, toolreg.Milestone{
		Title: "骨架", Status: "done",
	}); err != nil {
		t.Fatalf("Upsert(骨架): %v", err)
	}

	ready, ok, err = milestones.Ready(ctx, "实现")
	if err != nil {
		t.Fatalf("Ready(实现) 复读: %v", err)
	}
	if !ok {
		t.Fatalf("依赖完成后应就绪：%+v", ready)
	}
	if len(ready.DependsOn) != 0 {
		t.Fatalf("就绪后不得残留未完成依赖：%+v", ready.DependsOn)
	}
}
