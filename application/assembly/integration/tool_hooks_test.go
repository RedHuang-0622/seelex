package integration

import (
	"context"
	"github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/application/execution/subagentview"
	seelsession "github.com/RedHuang-0622/seelex/backend/multiagent/subagent"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	session_runtime "github.com/RedHuang-0622/seelex/kernel/session"
	"strings"
	"testing"
	"time"
)

// TestHandleSubagentToolEventProjectsBoundedIncrementals 钉住子代理工具事件的
// 有界投影：详情面只保留上限内的参数/结果，不把整段长文本搬进快照。
func TestHandleSubagentToolEventProjectsBoundedIncrementals(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	defer service.components.lifecycleApplication.Shutdown()
	// 历史 Plan 投影（执行引擎已退役）：直接种一个含 worker 节点的只读状态。
	service.ViewMu.Lock()
	service.Core.Snapshot.Runtime.Plan = &model.PlanState{
		Status: assembly.PlanRunning,
		Nodes:  []model.PlanNode{{ID: "worker", Status: assembly.NodeRunning}},
	}
	service.ViewMu.Unlock()

	// 事件流现包含 board.changed（CSP 汇聚，异步到达）：订阅缓冲调大，
	// 避免杂散生命周期事件触发 deliver 排空丢弃本测试关注的工具事件。
	subscription := service.components.view.Subscribe(16)
	defer subscription.Close()
	long := strings.Repeat("x", Limits().EvidenceChars+20)
	started := seelsession.SubagentToolEvent{
		ID: "subtool-1", NodeID: "worker", Name: "read_file", Arguments: long,
		Status: dto.ToolEventRunning, StartedAt: time.Now(),
	}
	service.components.subagent.HandleSubagentToolEvent(started)
	completed := started
	completed.Status = dto.ToolEventSuccess
	completed.Result = long
	completed.Duration = time.Second
	service.components.subagent.HandleSubagentToolEvent(completed)

	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	node := subagentview.FindPlanNodeByID(snapshot.Runtime.Plan.Nodes, "worker")
	if node == nil || len(node.ToolEvents) != 1 {
		t.Fatalf("worker tool events = %#v", node)
	}
	if node.ToolEvents[0].Status != dto.ToolEventSuccess || len(node.ToolEvents[0].Arguments) > Limits().EvidenceChars+3 || len(node.ToolEvents[0].Result) > Limits().EvidenceChars+3 {
		t.Fatalf("tool event projection is not bounded: %+v", node.ToolEvents[0])
	}
}

func TestToolHookBridgeAssignsUniqueStableIDs(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	defer service.components.lifecycleApplication.Shutdown()
	bridge := assembly.NewToolHookBridge()
	bridge.Bind(service.Service)
	hooks := bridge.Hooks()
	info := session.ToolCallInfo{Turn: 1, Name: "read", Arguments: `{"path":"a"}`}

	hooks.OnToolStart(context.Background(), info)
	hooks.OnToolComplete(context.Background(), info)
	hooks.OnToolStart(context.Background(), info)
	hooks.OnToolComplete(context.Background(), info)

	ids := make([]string, 0, 2)
	for _, message := range viewSnapshot(t, service.components.frontendSnapshot).Conversation {
		if message.Role == "tool" && message.Tool != nil {
			ids = append(ids, message.Tool.ID)
		}
	}
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("tool IDs = %v, want two unique IDs", ids)
	}
}

// 实时工具行与冷加载投影必须使用同一套 transcript 坐标。否则整份刷新
// (snapshot.changed) 会把同一 tool call 以 message-N 和 message-seq-index
// 两套身份各画一次，轨迹里留下重复的 start 行。
func TestToolHookBridgeUsesTranscriptCoordinatesAcrossLiveAndColdProjection(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	defer service.components.lifecycleApplication.Shutdown()
	bridge := assembly.NewToolHookBridge()
	bridge.Bind(service.Service)
	info := session.ToolCallInfo{Turn: 1, Name: "bash", Arguments: `{"command":"pwd"}`}

	bridge.Hooks().OnToolStart(context.Background(), info)
	bridge.Hooks().OnToolComplete(context.Background(), info)

	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	live := toolRowsByRole(snapshot.Conversation, "tool", "tool_result")
	cold := session_runtime.ProjectConversationEvents(
		service.components.tasks.TranscriptFor(snapshot.Session.ID),
		session_runtime.ConversationProjectionPolicy{},
	)
	coldTools := toolRowsByRole(cold, "tool", "tool_result")
	if len(live) != 2 || len(coldTools) != 2 {
		t.Fatalf("live tools=%d cold tools=%d，want 2/2\nlive=%+v\ncold=%+v", len(live), len(coldTools), live, coldTools)
	}
	for index := range live {
		if live[index].ID != coldTools[index].ID || live[index].Tool.ID != coldTools[index].Tool.ID {
			t.Fatalf("row %d identity drift: live=%s/%s cold=%s/%s",
				index, live[index].ID, live[index].Tool.ID,
				coldTools[index].ID, coldTools[index].Tool.ID)
		}
	}
}

func toolRowsByRole(messages []model.Message, roles ...string) []model.Message {
	allowed := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}
	rows := make([]model.Message, 0, len(messages))
	for _, message := range messages {
		if _, ok := allowed[message.Role]; ok && message.Tool != nil {
			rows = append(rows, message)
		}
	}
	return rows
}

func TestToolCompletionPopulatesBoardSnapshot(t *testing.T) {
	runtime := &fakeRuntime{todoItems: []dto.TodoItem{{
		Text: "board refresh probe", Status: dto.TodoItemPending,
	}}}
	service := newLegacyTestService(t, &fakeEngine{}, withTestRuntime(runtime))
	defer service.components.lifecycleApplication.Shutdown()
	sessionID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	bridge := assembly.NewToolHookBridge()
	bridge.Bind(service.Service)
	hooks := bridge.Hooks()
	info := session.ToolCallInfo{Turn: 1, Name: "todo_init", Arguments: `{"items":["board refresh probe"]}`}

	hooks.OnToolStart(context.Background(), info)
	hooks.OnToolComplete(context.Background(), info)

	for _, board := range service.components.workTableRuntime.BoardsSnapshot(sessionID) {
		if board.Board != model.BoardTodo {
			continue
		}
		if len(board.Rows) != 1 || board.Rows[0].Task != "board refresh probe" {
			t.Fatalf("todo board after tool completion = %+v", board)
		}
		return
	}
	t.Fatal("tool completion did not populate the session Todo board")
}
