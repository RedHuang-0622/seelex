package board

// HEADER-projection_test.go

import (
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/board/boardtest"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
)

func TestBuildProjectBoardRowsNoJudgement(t *testing.T) {
	scope := dto.ProjectBoardScope{Project: boardtest.Project, Session: "s-1"}
	items := []model.WorkItem{
		{ID: "todo:0", Kind: "todo", Phase: "tasklist", Task: "a", Status: "x", Dependencies: []string{"task:9"}},
		boardtest.TaskItem("task:1", "b", "y"),
	}
	milestones := []dto.SessionMilestone{{
		ID: "m1", Title: "阶段一", Status: "declared-weird", DependsOn: []string{"m0"},
	}}

	rows := BuildProjectBoardRows(scope, 3, boardtest.At, items, milestones, 800)

	todo, ok := boardtest.RowByKey(rows, "work:todo:0")
	if !ok {
		t.Fatal("work:todo:0 没有投影")
	}
	if got := boardtest.PayloadText(todo, "status"); got != "x" {
		t.Fatalf("work 行 status = %q，希望原样 x", got)
	}
	dependencies, _ := todo.Payload["dependencies"].([]string)
	if len(dependencies) != 1 || dependencies[0] != "task:9" {
		t.Fatalf("work 行 dependencies = %v，希望原样搬运", todo.Payload["dependencies"])
	}

	milestone, ok := boardtest.RowByKey(rows, "milestone:m1")
	if !ok {
		t.Fatal("milestone:m1 没有投影")
	}
	if got := boardtest.PayloadText(milestone, "title"); got != "阶段一" {
		t.Fatalf("里程碑 title = %q，希望 阶段一", got)
	}
	if got := boardtest.PayloadText(milestone, "status"); got != "declared-weird" {
		t.Fatalf("里程碑 status = %q，希望原样 declared-weird", got)
	}

	// 空状态**不补值**（投影不发明第二份默认）。
	empty := BuildProjectBoardRows(scope, 3, boardtest.At, nil, []dto.SessionMilestone{{ID: "m2", Title: "空状态"}}, 800)
	row, found := boardtest.RowByKey(empty, "milestone:m2")
	if !found {
		t.Fatal("milestone:m2 没有投影")
	}
	if _, present := row.Payload["status"]; present {
		t.Fatalf("milestone:m2 落了空状态（status=%q）：投影不替拓扑表补默认值", boardtest.PayloadText(row, "status"))
	}
}

// ---------------------------------------------------------------------------
// T2.3 kind 映射表：plan/todo/task/subagent/tasklist 每个 kind 显式投影/不投影
// ---------------------------------------------------------------------------

func TestBuildProjectBoardRowsKindMapping(t *testing.T) {
	scope := dto.ProjectBoardScope{Project: boardtest.Project, Session: "s-1"}
	items := []model.WorkItem{
		{ID: "plan:n1", Kind: "plan", Phase: "plan", Task: "p", Status: "running"},
		boardtest.TodoItem("todo:0", "t0", "doing"),
		boardtest.TaskItem("task:1", "t1", "running"),
		{ID: "subagent:2", Kind: "subagent", Phase: "subagent", Task: "s", Status: "running"},
		{ID: "weird:3", Kind: "tasklist", Phase: "tasklist", Task: "w", Status: "running"},
	}
	rows := BuildProjectBoardRows(scope, 1, boardtest.At, items, nil, 800)
	// 每种 kind 显式一句：投影 / 不投影 + 理由（理由与 project_board.go 的判据表一致）。
	cases := []struct {
		kind      string
		projected bool
		why       string
	}{
		{"todo", true, "自己列的活（todolist）"},
		{"task", true, "主动登记的活（taskadd）"},
		{"plan", false, "计划节点是过程、整份替换型内容，权威读面是计划/团队面"},
		{"subagent", false, "子代理是执行隔离体（一次性、随派发爆炸），看板看的是这件事而不是跑它的容器"},
		{"tasklist", false, "它不是 kind（todo 行的 phase 才是），过程类一律不搬"},
	}
	for _, testCase := range cases {
		projected := false
		for _, row := range rows {
			if row.Kind == dto.ProjectBoardKindWork && boardtest.PayloadText(row, "kind") == testCase.kind {
				projected = true
			}
		}
		if projected != testCase.projected {
			t.Fatalf("kind=%s 投影 = %v，希望 %v（%s）", testCase.kind, projected, testCase.projected, testCase.why)
		}
	}
	if len(rows) != 2 {
		t.Fatalf("投影行数 = %d，希望 2（只有 todo/task）", len(rows))
	}
}

// ---------------------------------------------------------------------------
// T2.4 debounce：同批多次触发只落一次
// ---------------------------------------------------------------------------

func TestProjectBoardTopologyMilestonesProjection(t *testing.T) {
	scope := dto.ProjectBoardScope{Project: boardtest.Project, Session: "s-1"}
	milestones := []dto.SessionMilestone{
		{ID: "m1", Title: "第一步", Status: "running", DependsOn: []string{"m0"}},
		{ID: "m2", Title: "第二步", Status: "done"},
	}

	rows := BuildProjectBoardRows(scope, 1, boardtest.At, nil, milestones, 800)
	m1, _ := boardtest.RowByKey(rows, "milestone:m1")
	if got := boardtest.PayloadText(m1, "status"); got != "running" {
		t.Fatalf("m1 status = %q，希望 running", got)
	}
	if got := boardtest.PayloadText(m1, "title"); got != "第一步" {
		t.Fatalf("m1 title = %q，希望 第一步", got)
	}
	m2, _ := boardtest.RowByKey(rows, "milestone:m2")
	if got := boardtest.PayloadText(m2, "status"); got != "done" {
		t.Fatalf("m2 status = %q，希望 done", got)
	}

	// 落点：里程碑行进 teamwork.jsonl；没有 work 行 ⇒ 不建 worktable.jsonl（I6）。
	const idle = 20 * time.Millisecond
	st := boardtest.NewStore()
	deps := boardDeps(st, idle, func(string) []model.WorkItem { return nil })
	deps.MilestonesFor = func(string) []dto.SessionMilestone { return milestones }
	syncer := NewProjectBoardSyncer(deps)
	defer syncer.Close()
	syncer.OnToolComplete("todo_add", nil, "s-1")
	boardtest.WaitForWrites(t, st, dto.ProjectBoardTeamworkFile, 1)
	if got := len(st.Folded(boardtest.ProjectRoot, "s-1", dto.ProjectBoardTeamworkFile)); got != 2 {
		t.Fatalf("teamwork 折叠读行数 = %d，希望 2 条里程碑行", got)
	}
	if raw := st.Raw(boardtest.ProjectRoot, "s-1", dto.ProjectBoardWorkFile); len(raw) != 0 {
		t.Fatalf("没有 work 行却建了 worktable.jsonl：%d 行（I6：空集合不建文件）", len(raw))
	}
}

// ---------------------------------------------------------------------------
// T2.8 I1：删文件后重建结果相同（指纹去重不得把一次误删固化成永久缺失）
// ---------------------------------------------------------------------------

func TestProjectBoardTriggerTable(t *testing.T) {
	cases := []struct {
		mode string
		name string
		want bool
	}{
		{"off", "todo_add", false},
		{"off", "task_complete", false},
		{"", "todo_add", true},           // 空 = 默认档
		{"todo_list", "todo_init", true}, // 默认档六个名
		{"todo_list", "todo_add", true},
		{"todo_list", "todo_done", true},
		{"todo_list", "todo_status", true},
		{"todo_list", "task_add", true},
		{"todo_list", "task_complete", true},
		{"todo_list", "goal_milestone", true},
		{"todo_list", "read_file", false},
		{"task_complete", "task_complete", true},
		{"task_complete", "todo_add", false},
		{"tool_complete", "read_file", true},
		{"tool_complete", "todo_add", true},
		{"all", "anything_at_all", true},
		{"unknown-mode", "todo_add", true}, // 未知档 = 默认档
		{"unknown-mode", "read_file", false},
		{"todo_list", "", false}, // 空工具名恒不命中
		{"tool_complete", "", false},
	}
	for _, testCase := range cases {
		if got := TriggerFor(testCase.mode).Matches(testCase.name); got != testCase.want {
			t.Fatalf("TriggerFor(%q).Matches(%q) = %v，希望 %v", testCase.mode, testCase.name, got, testCase.want)
		}
	}
	if !TriggerFor("off").Off() {
		t.Fatal("TriggerFor(off) 应当是「什么都不触发」")
	}
	if TriggerFor("todo_list").Off() {
		t.Fatal("TriggerFor(todo_list) 不该是空触发面")
	}
}

// ---------------------------------------------------------------------------
// 配套 2：失败调用与未命中调用不落盘（OnToolComplete 只判触发面）
// ---------------------------------------------------------------------------
