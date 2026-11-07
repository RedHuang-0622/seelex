package integration

import (
	"encoding/json"
	. "github.com/RedHuang-0622/seelex/application/assembly"
	appevent "github.com/RedHuang-0622/seelex/application/event"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/task"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
	protocol_event "github.com/RedHuang-0622/seelex/middle/protocol/event"
	"strings"
	"testing"
	"time"
)

// ── 工作表格投影（白盒功能测试；注册表为唯一 task 源）────────

func TestBuildWorkTableMapsPlanNodes(t *testing.T) {
	queuedAt := time.Now().Add(-2 * time.Minute)
	completedAt := time.Now().Add(-time.Minute)
	toolAt := time.Now().Add(-30 * time.Second)
	plan := &model.PlanState{
		Status: model.PlanRunning,
		Nodes: []model.PlanNode{
			{
				ID: "n1", Label: "调研", Kind: "auto", Status: model.NodeCompleted, Output: "完成调研",
				Events: []model.PlanNodeEventInfo{
					{Status: model.NodeQueued.String(), At: queuedAt, Output: "queued"},
					{Status: model.NodeCompleted.String(), At: completedAt, Output: "ok"},
				},
				ToolEvents: []model.SubagentToolEvent{
					{ID: "t1", NodeID: "n1", Name: "read_file", Status: dto.ToolEventSuccess, StartedAt: toolAt, Result: "源码", Duration: 1500 * time.Millisecond},
				},
				Elapsed: "2m",
			},
			{
				ID: "n2", Label: "实现", Status: model.NodeRunning,
				Children: []model.PlanNode{{ID: "n2a", Label: "子任务", Status: model.NodePending}},
			},
		},
		Edges: []dto.PlanEdge{{From: "n1", To: "n2"}, {From: "n2", To: "n2a"}},
	}
	tasks := []dto.TaskRecord{
		{ID: "plan:n1", Key: "plan:n1", Phase: "plan", Task: "调研", Status: dto.TaskCompleted, Kind: "plan", SourceID: "n1", Elapsed: "2m"},
		{ID: "plan:n2", Key: "plan:n2", Phase: "plan", Task: "实现", Status: dto.TaskRunning, Kind: "plan", SourceID: "n2", Dependencies: []string{"plan:n1"}},
		{ID: "plan:n2a", Key: "plan:n2a", Phase: "plan", Task: "子任务", Status: dto.TaskPending, Kind: "plan", SourceID: "n2a", Dependencies: []string{"plan:n2"}},
	}

	rows := worktable.BuildWorkTable(plan, tasks, nil, nil, workTableBounds())
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	n1, n2, n2a := rows[0], rows[1], rows[2]
	if n1.ID != "plan:n1" || n1.Phase != "plan" || n1.Status != "completed" || n1.Task != "调研" {
		t.Fatalf("n1 row = %+v", n1)
	}
	if n1.Elapsed != "2m" || n1.SourceID != "n1" {
		t.Fatalf("n1 elapsed/source = %+v", n1)
	}
	if len(n2.Dependencies) != 1 || n2.Dependencies[0] != "plan:n1" {
		t.Fatalf("dependency mapping wrong: n2=%v", n2.Dependencies)
	}
	if len(n2a.Dependencies) != 1 || n2a.Dependencies[0] != "plan:n2" {
		t.Fatalf("nested dependency mapping wrong: %v", n2a.Dependencies)
	}
	// trace：注册表打点 + plan 节点事件/工具活动合并（按时间倒序、有界）。
	traceOps := make([]string, 0, len(n1.Trace))
	for _, point := range n1.Trace {
		traceOps = append(traceOps, point.Operation)
	}
	if !task_context.ContainsString(traceOps, "read_file") || !task_context.ContainsString(traceOps, "node.lifecycle") {
		t.Fatalf("n1 trace ops = %v", traceOps)
	}
}

func TestBuildWorkTableTasklistModeMarksCheckNode(t *testing.T) {
	at := time.Now()
	plan := &model.PlanState{
		Status: model.PlanCompleted, // 非 running → tasklist 门禁模式
		Nodes: []model.PlanNode{{
			ID: "n1", Label: "步骤", Status: model.NodeCompleted,
			Events: []model.PlanNodeEventInfo{{Status: model.NodeCompleted.String(), At: at, Output: "ok"}},
		}},
	}
	tasks := []dto.TaskRecord{{ID: "plan:n1", Phase: "plan", Task: "步骤", Status: dto.TaskCompleted, Kind: "plan", SourceID: "n1"}}
	rows := worktable.BuildWorkTable(plan, tasks, nil, nil, workTableBounds())
	ops := make([]string, 0, len(rows[0].Trace))
	for _, point := range rows[0].Trace {
		ops = append(ops, point.Operation)
	}
	if len(rows) != 1 || !task_context.ContainsString(ops, "task_check_node") {
		t.Fatalf("tasklist mode trace = %+v", rows)
	}
}

func TestBuildWorkTableMapsTodoItems(t *testing.T) {
	tasks := []dto.TaskRecord{
		{ID: "todo:0", Phase: "tasklist", Task: "a", Status: dto.TaskPending, Kind: "todo"},
		{ID: "todo:1", Phase: "tasklist", Task: "b", Status: dto.TaskDoing, Kind: "todo"},
		{ID: "todo:2", Phase: "tasklist", Task: "c", Status: dto.TaskCompleted, Kind: "todo"},
		{ID: "todo:3", Phase: "tasklist", Task: "d", Status: dto.TaskCompleted, Kind: "todo"},
	}
	rows := worktable.BuildWorkTable(nil, tasks, nil, nil, workTableBounds())
	if len(rows) != 4 {
		t.Fatalf("rows = %d", len(rows))
	}
	for index, want := range []string{"pending", "doing", "done", "done"} {
		row := rows[index]
		if row.ID != "todo:"+string(rune('0'+index)) {
			t.Fatalf("row[%d].ID = %s", index, row.ID)
		}
		if row.Phase != "tasklist" || row.Status != want || row.Kind != "todo" {
			t.Fatalf("row[%d] = %+v, want status %s", index, row, want)
		}
	}
}

// TestBuildWorkTableBatches 验证批次分片：按 BatchID 分组、按 CreatedAt
// 升序、早期/未分批会话置底、按权威类型计数。
func TestBuildWorkTableBatches(t *testing.T) {
	now := time.Now()
	early := now.Add(-30 * time.Minute)
	rows := []model.WorkItem{
		{ID: "todo:0", Kind: "todo", Phase: "tasklist", BatchID: "chat-2", CreatedAt: now.Add(-time.Minute)},
		{ID: "task:1", Kind: "task", Phase: "task", BatchID: "chat-2", CreatedAt: now},
		{ID: "plan:p1", Kind: "plan", Phase: "plan", BatchID: "chat-1", CreatedAt: early},
		{ID: "subagent:s1", Kind: "subagent", Phase: "subagent", BatchID: "", CreatedAt: now.Add(-2 * time.Hour)},
	}
	batches := worktable.BuildWorkTableBatches(rows)
	if len(batches) != 3 {
		t.Fatalf("batches = %d, want 3: %+v", len(batches), batches)
	}
	// 排序：chat-1（最早）→ chat-2 → 早期会话置底。
	if batches[0].ID != "chat-1" || batches[1].ID != "chat-2" || batches[2].ID != "" {
		t.Fatalf("batch order = %+v", batches)
	}
	if batches[1].Label == "" || batches[2].Label != "早期任务" {
		t.Fatalf("batch labels = %+v", batches)
	}
	if batches[1].Counts["all"] != 2 || batches[1].Counts["todo"] != 1 || batches[1].Counts["task"] != 1 {
		t.Fatalf("chat-2 counts = %+v", batches[1].Counts)
	}
	if batches[2].Counts["subagent"] != 1 || batches[2].Counts["all"] != 1 {
		t.Fatalf("legacy counts = %+v", batches[2].Counts)
	}
}

// TestTaskRecordToWorkItemCarriesBatch 验证批次字段透传（task.changed 单行
// 增量也携带 batch_id/batch_label/created_at）。
func TestTaskRecordToWorkItemCarriesBatch(t *testing.T) {
	createdAt := time.Now().Add(-5 * time.Minute)
	record := dto.TaskRecord{
		ID: "task:1", Phase: "task", Task: "t", Status: dto.TaskPending, Kind: "task",
		BatchID: "chat-9", CreatedAt: createdAt,
	}
	row := worktable.TaskRecordToWorkItem(record, workTableBounds())
	if row.BatchID != "chat-9" || row.CreatedAt != createdAt || row.BatchLabel == "" {
		t.Fatalf("row = %+v", row)
	}
	if row.BatchLabel != worktable.BatchLabel("chat-9", createdAt) {
		t.Fatalf("batch label = %q, want %q", row.BatchLabel, worktable.BatchLabel("chat-9", createdAt))
	}
}

func TestBuildWorkTableMapsSubagentTasks(t *testing.T) {
	startedAt := time.Now().Add(-10 * time.Minute)
	endedAt := time.Now().Add(-5 * time.Minute)
	tasks := []dto.TaskRecord{
		{
			ID: "subagent:s1", Phase: "subagent", Task: "g1", Status: dto.TaskRunning,
			Assignee: "s1", Kind: "subagent", SourceID: "s1", StartedAt: startedAt,
			Trace: []dto.TaskTracePoint{{At: startedAt, Status: dto.TaskRunning, Operation: "subagent.lifecycle"}},
		},
		{
			ID: "subagent:s1a", Phase: "subagent", Task: "g1a", Description: "完成", Status: dto.TaskCompleted,
			Assignee: "s1a", Kind: "subagent", SourceID: "s1a", Dependencies: []string{"subagent:s1"},
			StartedAt: startedAt, EndedAt: endedAt,
			Trace: []dto.TaskTracePoint{
				{At: startedAt, Status: dto.TaskRunning, Operation: "subagent.lifecycle"},
				{At: endedAt, Status: dto.TaskCompleted, Operation: "subagent.lifecycle"},
			},
		},
	}
	rows := worktable.BuildWorkTable(nil, tasks, nil, nil, workTableBounds())
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	s1, s1a := rows[0], rows[1]
	if s1.ID != "subagent:s1" || s1.Phase != "subagent" || s1.Status != "running" || s1.Assignee != "s1" {
		t.Fatalf("s1 = %+v", s1)
	}
	if len(s1.Dependencies) != 0 {
		t.Fatalf("s1 deps = %v", s1.Dependencies)
	}
	if s1a.Task != "g1a" || s1a.Description != "完成" || s1a.Status != "done" || len(s1a.Dependencies) != 1 || s1a.Dependencies[0] != "subagent:s1" {
		t.Fatalf("s1a = %+v", s1a)
	}
	if len(s1a.Trace) != 2 || s1a.Trace[0].Status != dto.TaskCompleted.String() || s1a.Trace[1].Status != dto.TaskRunning.String() {
		t.Fatalf("s1a trace = %+v", s1a.Trace)
	}
}

func TestBuildWorkTableBoundsRowsAndTruncatesEvidence(t *testing.T) {
	tasks := make([]dto.TaskRecord, 0, Limits().WorkTableRows+10)
	for index := 0; index < Limits().WorkTableRows+10; index++ {
		tasks = append(tasks, dto.TaskRecord{
			ID: "todo:" + string(rune('a'+index%26)) + string(rune('0'+index/26)), Phase: "tasklist",
			Task: "t", Status: dto.TaskPending, Kind: "todo",
		})
	}
	rows := worktable.BuildWorkTable(nil, tasks, nil, nil, workTableBounds())
	if len(rows) != Limits().WorkTableRows {
		t.Fatalf("rows = %d, want %d", len(rows), Limits().WorkTableRows)
	}

	long := strings.Repeat("x", Limits().EvidenceChars*2)
	row := worktable.BuildWorkTable(nil, []dto.TaskRecord{{
		ID: "task:1", Phase: "task", Task: long, Description: long, Kind: "task",
		Trace: []dto.TaskTracePoint{{Status: dto.TaskPending, Operation: "task.add", Evidence: long}},
	}}, nil, nil, workTableBounds())[0]
	if !strings.HasSuffix(row.Description, "…") || len([]rune(row.Description)) != Limits().EvidenceChars+1 {
		t.Fatalf("description truncation = %d runes", len([]rune(row.Description)))
	}
	if !strings.HasSuffix(row.Trace[0].Evidence, "…") {
		t.Fatalf("trace evidence not truncated: %d", len(row.Trace[0].Evidence))
	}
}

// TestUpdateWorkItemStatusTodoThreeStates 走完整 Service 路径：
// 状态更新 → runtime.changed + board.changed 增量 → 快照反映三态。
func TestUpdateWorkItemStatusTodoThreeStates(t *testing.T) {
	runtime := &fakeRuntime{todoItems: []dto.TodoItem{
		{Text: "a", Status: dto.TodoItemPending},
		{Text: "b", Status: dto.TodoItemPending},
	}}
	service := newTestService(t, &fakeEngine{}, withTestRuntime(runtime))
	subscription := ComponentsFor(service).Session.View.Subscribe(16)
	defer subscription.Close()

	if err := ComponentsFor(service).Execution.WorkItem.UpdateWorkItemStatus("todo:0", "doing"); err != nil {
		t.Fatal(err)
	}
	workEvent := waitForBoardChanged(t, subscription, model.BoardTodo)
	if len(workEvent.Rows) != 2 || workEvent.Rows[0].Status != "doing" {
		t.Fatalf("todo board.changed rows = %+v", workEvent.Rows)
	}
	snapshot := viewSnapshot(t, ComponentsFor(service).Session.Snapshot)
	rows := model.ComposeWorkItems(snapshot.Runtime.Boards)
	if len(rows) == 0 || rows[0].Status != "doing" || snapshot.Runtime.TodoItems[0].Status != dto.TodoItemDoing {
		t.Fatalf("snapshot boards = %+v todo = %+v", snapshot.Runtime.Boards, snapshot.Runtime.TodoItems)
	}

	if err := ComponentsFor(service).Execution.WorkItem.UpdateWorkItemStatus("todo:1", "done"); err != nil {
		t.Fatal(err)
	}
	workEvent = waitForBoardChanged(t, subscription, model.BoardTodo)
	if workEvent.Rows[1].Status != "done" {
		t.Fatalf("second todo board.changed = %+v", workEvent.Rows)
	}
}

func TestUpdateWorkItemStatusRejectsInvalid(t *testing.T) {
	service := newTestService(t, &fakeEngine{})
	subscription := ComponentsFor(service).Session.View.Subscribe(8)
	defer subscription.Close()

	if err := ComponentsFor(service).Execution.WorkItem.UpdateWorkItemStatus("todo:99", "doing"); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("out-of-range todo must fail, got %v", err)
	}
	if err := ComponentsFor(service).Execution.WorkItem.UpdateWorkItemStatus("plan:n1", "completed"); err == nil || !strings.Contains(err.Error(), "执行器管理") {
		t.Fatalf("plan status update must be rejected, got %v", err)
	}
	if err := ComponentsFor(service).Execution.WorkItem.UpdateWorkItemStatus("bogus", "doing"); err == nil {
		t.Fatal("malformed id must be rejected")
	}
	// 拒绝路径不得发布 board.changed（允许其他生命周期事件，
	// 例如 session catalog 的 snapshot.changed）。
	deadline := time.After(200 * time.Millisecond)
	for {
		select {
		case event := <-subscription.Events:
			if event.Kind == appevent.EventBoardChanged {
				t.Fatalf("no board.changed expected after rejected update, got %s", event.Kind)
			}
		case <-deadline:
			return
		}
	}
}

// TestRefreshWorkTableSnapshotPublishesSubagentRows 验证被动触发：
// 子代理树生命周期（fork 注册/完成）经 observer → RefreshWorkTableSnapshot
// 自动同步 task 注册表并发布 subagent board.changed，无需模型调用任何工具。
//
// 树节点必须带**归属主会话**（MainSessionID）：工作表格行按它收窄到本会话，
// 没有标记的节点不投影（见 syncTasksFromSourcesFor——缺标记时"行属于谁"只能
// 按谁触发同步猜，那正是跨会话污染）。
func TestRefreshWorkTableSnapshotPublishesSubagentRows(t *testing.T) {
	engine := &fakeEngine{}
	service := newTestService(t, engine)
	viewSessionID := viewSnapshot(t, ComponentsFor(service).Session.Snapshot).Session.ID
	if viewSessionID == "" {
		t.Fatal("view session has no ID")
	}
	engine.mu.Lock()
	engine.subAgentTree = []dto.SubAgentTreeNode{{
		ID: "main",
		Children: []dto.SubAgentTreeNode{{
			ID: "s1", Goal: "分析作者", Status: dto.SubAgentRunning, SessionID: "node-s1",
			MainSessionID: viewSessionID, StartedAt: time.Now(),
		}},
	}}
	engine.mu.Unlock()
	subscription := ComponentsFor(service).Session.View.Subscribe(8)
	defer subscription.Close()

	ComponentsFor(service).Execution.WorkTable.RefreshSubagents()
	event := waitForBoardChanged(t, subscription, model.BoardSubagent)
	if len(event.Rows) != 1 || event.Rows[0].ID != "subagent:s1" || event.Rows[0].Status != "running" {
		t.Fatalf("subagent board.changed = %+v", event.Rows)
	}
	snapshot := viewSnapshot(t, ComponentsFor(service).Session.Snapshot)
	rows := model.ComposeWorkItems(snapshot.Runtime.Boards)
	if len(rows) != 1 || rows[0].Phase != "subagent" || rows[0].Assignee != "subagent:node-s1" {
		t.Fatalf("snapshot boards = %+v", snapshot.Runtime.Boards)
	}
}

func waitForBoardChanged(
	t testing.TB,
	subscription protocol_event.Subscription,
	board model.BoardKind,
) model.BoardChanged {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case event := <-subscription.Events:
			if event.Kind != appevent.EventBoardChanged {
				continue
			}
			var payload model.BoardChanged
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				t.Fatalf("decode board.changed: %v", err)
			}
			if payload.Board != board {
				continue
			}
			return payload
		case <-deadline:
			t.Fatalf("timeout waiting for board.changed(%s)", board)
		}
	}
}

// TestSubagentBoardCarriesTreeOnChange 验证详情入口的数据面：子代理
// 树内容变化时随 subagent board.changed 一起下发（前端据此在"同一批次还有子代理
// 在跑"时也能解析详情节点——树此前只由整份快照/runtime.changed 携带），
// 内容未变的后续增量不重复携带树（表格增量保持轻量），清空时显式带空数组。
func TestSubagentBoardCarriesTreeOnChange(t *testing.T) {
	engine := &fakeEngine{}
	engine.mu.Lock()
	engine.subAgentTree = []dto.SubAgentTreeNode{{
		ID: "main",
		Children: []dto.SubAgentTreeNode{{
			ID: "s1", Goal: "分析作者", Status: dto.SubAgentRunning, SessionID: "node-s1", StartedAt: time.Now(),
		}},
	}}
	engine.mu.Unlock()
	service := newTestService(t, engine)
	subscription := ComponentsFor(service).Session.View.Subscribe(16)
	defer subscription.Close()

	ComponentsFor(service).Execution.WorkTable.RefreshSubagents()
	first := waitForBoardChanged(t, subscription, model.BoardSubagent)
	var firstTree []dto.SubAgentTreeNode
	if err := json.Unmarshal(first.Payload, &firstTree); err != nil {
		t.Fatal(err)
	}
	if len(firstTree) != 1 || len(firstTree[0].Children) != 1 ||
		firstTree[0].Children[0].ID != "s1" || firstTree[0].Children[0].Status != dto.SubAgentRunning {
		t.Fatalf("首次树必须随 subagent board.changed 下发: %+v", firstTree)
	}

	// 树内容未变：幂等键相同，不重复发布同一条 board.changed。
	ComponentsFor(service).Execution.WorkTable.RefreshSubagents()
	select {
	case event := <-subscription.Events:
		if event.Kind == appevent.EventBoardChanged {
			t.Fatalf("未变化的树不得重复发布 board.changed: %s", event.Payload)
		}
	case <-time.After(250 * time.Millisecond):
	}

	// 树状态变化（子代理完成）：变化后的树重新下发。
	engine.mu.Lock()
	engine.subAgentTree = []dto.SubAgentTreeNode{{
		ID: "main",
		Children: []dto.SubAgentTreeNode{{
			ID: "s1", Goal: "分析作者", Status: dto.SubAgentDone, Summary: "已完成",
			SessionID: "node-s1", StartedAt: time.Now(), EndedAt: time.Now(),
		}},
	}}
	engine.mu.Unlock()
	ComponentsFor(service).Execution.WorkTable.RefreshSubagents()
	completed := waitForBoardChanged(t, subscription, model.BoardSubagent)
	var completedTree []dto.SubAgentTreeNode
	if err := json.Unmarshal(completed.Payload, &completedTree); err != nil {
		t.Fatal(err)
	}
	if len(completedTree) != 1 || completedTree[0].Children[0].Status != dto.SubAgentDone {
		t.Fatalf("变化后的树必须重新下发: %+v", completedTree)
	}

	// 树清空：显式携带空数组（非 nil），前端据此清掉既有树。
	engine.mu.Lock()
	engine.subAgentTree = nil
	engine.mu.Unlock()
	ComponentsFor(service).Execution.WorkTable.RefreshSubagents()
	cleared := waitForBoardChanged(t, subscription, model.BoardSubagent)
	var clearedTree []dto.SubAgentTreeNode
	if err := json.Unmarshal(cleared.Payload, &clearedTree); err != nil {
		t.Fatal(err)
	}
	if clearedTree == nil || len(clearedTree) != 0 {
		t.Fatalf("树清空必须显式下发空数组: %#v", clearedTree)
	}
}
