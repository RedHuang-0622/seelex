package sessiontopology

import (
	"reflect"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// milestones_test.go —— 里程碑增改的单点入口（B6 遗留：里程碑搬家）。
//
// 判据：
//   - 新增按标题派生稳定 ID（与 session_spawn 的里程碑闸门对"尚未登记"的 idOrTitle
//     口径一致），依赖去重、允许指向尚未登记的里程碑（闸门在 Ready，不在写入）；
//   - 按 ID 更新标题/状态，按标题匹配到同一条并部分更新（未给出的字段保持不变）；
//   - id 与标题都为空时显式拒绝，不产生半条记录。

func TestUpsertMilestoneInCreatesMatchesAndDedupes(t *testing.T) {
	store, shared, exists := newTestStore(t)
	ensure(t, shared, exists, "parent-1")

	created, err := store.UpsertMilestoneIn("proj-1", "parent-1", dto.SessionMilestone{
		Title: " 调研模块 A ", Status: "pending",
		DependsOn: []string{" m-base ", "", "m-base"},
	})
	if err != nil {
		t.Fatalf("新增里程碑: %v", err)
	}
	if created.ID != "调研模块 A" || created.Title != "调研模块 A" {
		t.Fatalf("空 ID 应按标题派生稳定 ID：%+v", created)
	}
	if !reflect.DeepEqual(created.DependsOn, []string{"m-base"}) {
		t.Fatalf("依赖应去空并去重：%+v", created.DependsOn)
	}
	if created.Status != "pending" {
		t.Fatalf("状态应原样写入：%+v", created)
	}

	// 按 ID 更新：标题改为新值，未给出的依赖保持不变。
	updated, err := store.UpsertMilestoneIn("proj-1", "parent-1", dto.SessionMilestone{
		ID: created.ID, Title: "调研模块 A2", Status: "done",
	})
	if err != nil {
		t.Fatalf("按 ID 更新: %v", err)
	}
	if updated.ID != created.ID || updated.Title != "调研模块 A2" || updated.Status != "done" {
		t.Fatalf("按 ID 更新结果 = %+v", updated)
	}
	if !reflect.DeepEqual(updated.DependsOn, []string{"m-base"}) {
		t.Fatalf("未提供 depends_on 时必须保留原依赖：%+v", updated.DependsOn)
	}

	// 按标题匹配同一条：只改依赖，标题与状态保持不变。
	byTitle, err := store.UpsertMilestoneIn("proj-1", "parent-1", dto.SessionMilestone{
		Title: "调研模块 A2", DependsOn: []string{"m-base", "m-impl"},
	})
	if err != nil {
		t.Fatalf("按标题匹配: %v", err)
	}
	if byTitle.ID != created.ID || byTitle.Status != "done" ||
		!reflect.DeepEqual(byTitle.DependsOn, []string{"m-base", "m-impl"}) {
		t.Fatalf("按标题匹配结果 = %+v", byTitle)
	}

	// 追加第二条：显式 ID；依赖指向尚未登记的里程碑保持宽松（闸门在 Ready）。
	if _, err := store.UpsertMilestoneIn("proj-1", "parent-1", dto.SessionMilestone{
		ID: "m-impl", Title: "实现", DependsOn: []string{"尚未登记"},
	}); err != nil {
		t.Fatalf("显式 ID 新增: %v", err)
	}

	read, err := store.ReadIn("proj-1", "parent-1")
	if err != nil {
		t.Fatalf("ReadIn: %v", err)
	}
	if len(read.Milestones) != 2 {
		t.Fatalf("应只有两条里程碑，实得 %+v", read.Milestones)
	}
	if read.Milestones[0].ID != created.ID || read.Milestones[1].ID != "m-impl" {
		t.Fatalf("里程碑顺序/身份 = %+v", read.Milestones)
	}
}

func TestUpsertMilestoneInRequiresIDOrTitle(t *testing.T) {
	store, shared, exists := newTestStore(t)
	ensure(t, shared, exists, "parent-1")

	if _, err := store.UpsertMilestoneIn("proj-1", "parent-1", dto.SessionMilestone{Status: "pending"}); err == nil {
		t.Fatal("id 与标题都为空时必须显式拒绝")
	}
	read, err := store.ReadIn("proj-1", "parent-1")
	if err != nil {
		t.Fatalf("ReadIn: %v", err)
	}
	if len(read.Milestones) != 0 {
		t.Fatalf("拒绝后不得留下半条记录：%+v", read.Milestones)
	}
}

func TestListMilestonesReturnsDefensiveCopy(t *testing.T) {
	store, shared, exists := newTestStore(t)
	ensure(t, shared, exists, "parent-1")

	if _, err := store.UpsertMilestoneIn("proj-1", "parent-1", dto.SessionMilestone{
		ID: "m-1", Title: "标题一", DependsOn: []string{"m-0"}, Status: "pending",
	}); err != nil {
		t.Fatalf("UpsertMilestoneIn: %v", err)
	}
	got, err := store.ListMilestones(t.Context(), "parent-1")
	if err != nil {
		t.Fatalf("ListMilestones: %v", err)
	}
	if len(got) != 1 || got[0].ID != "m-1" || got[0].Title != "标题一" {
		t.Fatalf("ListMilestones = %+v", got)
	}
	got[0].DependsOn[0] = "mutated"
	again, err := store.ListMilestones(t.Context(), "parent-1")
	if err != nil {
		t.Fatalf("ListMilestones again: %v", err)
	}
	if !reflect.DeepEqual(again[0].DependsOn, []string{"m-0"}) {
		t.Fatalf("DependsOn 应返回独立副本：%+v", again[0].DependsOn)
	}
}
