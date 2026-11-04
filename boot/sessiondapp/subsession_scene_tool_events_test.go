package sessiondapp

// subsession_scene_tool_events_test.go — 标记这条路通不通，以及老路没被压死
// （wi-m2-progress-producer）。
//
// 三条判据，一条一格：
//  1. 执行器**真的**把标记放进每回合的 ctx（不是"装了但没生效"）；
//  2. 只有标记、没有场景作用域的 ctx 也让工具事件分发器 `Publish`
//     ——这正是"子进程真跑工具步、板上 0 帧"那一格的修法；
//  3. 有场景作用域的老路径（in-process 子代理节点）判据与节点 ID 一格不动：
//     改法只增加来源，不改老口径（老路不得回退）。
//
// 另有一条反向断言：既没作用域也没标记（主代理工具）仍然不 `Publish`
// ——`ToolHookBridge` 负责那条投影，这里重复上报就是第二条时间线。

import (
	"context"
	"sync"
	"testing"

	frameworktools "github.com/RedHuang-0622/Seele/tools"

	subagentsession "github.com/RedHuang-0622/seelex/backend/multiagent/subagent"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// ctxRecordingTurnRunner 记录内层执行器看到的 ctx（用来看标记真的到了那一层）。
type ctxRecordingTurnRunner struct {
	mu  sync.Mutex
	got []context.Context
}

func (r *ctxRecordingTurnRunner) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	r.mu.Lock()
	r.got = append(r.got, ctx)
	r.mu.Unlock()
	return nil
}

// TestSubsessionSceneTurnRunnerMarksEveryTurn：每个回合的 ctx 都带标记，节点 ID
// 是本进程承载的子会话（= 帧里的 sub_id，换一个就是"两个子进程"）。
func TestSubsessionSceneTurnRunnerMarksEveryTurn(t *testing.T) {
	inner := &ctxRecordingTurnRunner{}
	runner := &subsessionSceneTurnRunner{Inner: inner}
	for _, turnID := range []string{"turn-1", "turn-2"} {
		if err := runner.RunTurn(context.Background(), "sub-sess-1", turnID, "hi", func(contracthub.HostEvent) {}); err != nil {
			t.Fatalf("RunTurn(%s) 失败: %v", turnID, err)
		}
	}
	if len(inner.got) != 2 {
		t.Fatalf("内层执行器收到 %d 个回合，期望 2", len(inner.got))
	}
	for index, ctx := range inner.got {
		nodeID, ok := subagentsession.SceneToolEventsNodeID(ctx)
		if !ok || nodeID != "sub-sess-1" {
			t.Fatalf("第 %d 回合的标记 = (%q, %v)，期望 (\"sub-sess-1\", true)", index+1, nodeID, ok)
		}
		// 标记不等于场景作用域：这一层绝不能顺手把 SceneScope 塞进 ctx。
		if scope, marked := dto.SceneScopeFromContext(ctx); marked {
			t.Fatalf("第 %d 回合的 ctx 带上了 SceneScope（%+v）：标记必须与作用域互不替代", index+1, scope)
		}
	}
}

// collectingToolEventState 造一枚只收集事件的分发器。
func collectingToolEventState(t *testing.T) (*subagentsession.ToolEventState, *[]subagentsession.SubagentToolEvent) {
	t.Helper()
	state := subagentsession.NewToolEventState()
	var events []subagentsession.SubagentToolEvent
	state.SetCallback(func(event subagentsession.SubagentToolEvent) {
		events = append(events, event)
	})
	return state, &events
}

// echoHandler 是中间件包住的"工具本体"（计数：被真的调用了）。
func echoHandler(calls *int) frameworktools.ToolHandler {
	return frameworktools.HandlerFunc(func(ctx context.Context, argsJSON string) (string, error) {
		*calls++
		return "ok", nil
	})
}

// TestToolEventMiddlewarePublishesForMarkedTurn 是这一件的正向判据：只有标记、
// **没有**场景作用域的 ctx，工具步照样进事件（子进程回合的形态）。
func TestToolEventMiddlewarePublishesForMarkedTurn(t *testing.T) {
	state, events := collectingToolEventState(t)
	calls := 0
	handler := state.Middleware()("read_file", echoHandler(&calls))
	ctx := subagentsession.WithSceneToolEvents(context.Background(), "sub-sess-1")
	if _, err := handler.Execute(ctx, `{"path":"go.mod"}`); err != nil {
		t.Fatalf("工具执行失败: %v", err)
	}
	if calls != 1 {
		t.Fatalf("工具本体被调用 %d 次，期望 1（投影不能挡执行）", calls)
	}
	if len(*events) != 2 {
		t.Fatalf("收到 %d 条事件，期望 2（running + 终态）：%+v", len(*events), *events)
	}
	for index, event := range *events {
		if event.NodeID != "sub-sess-1" {
			t.Fatalf("第 %d 条事件 NodeID = %q，期望 sub-sess-1", index+1, event.NodeID)
		}
	}
	if (*events)[0].Status != dto.ToolEventRunning || (*events)[1].Status != dto.ToolEventSuccess {
		t.Fatalf("事件状态序 = %v/%v，期望 running/success",
			(*events)[0].Status, (*events)[1].Status)
	}
}

// TestToolEventMiddlewareKeepsSubagentScopePath 是"老路不回退"的判据：带真场景
// 作用域（in-process 子代理节点）时，事件照旧发、节点 ID 仍取 SceneID。
func TestToolEventMiddlewareKeepsSubagentScopePath(t *testing.T) {
	state, events := collectingToolEventState(t)
	calls := 0
	handler := state.Middleware()("read_file", echoHandler(&calls))
	ctx := dto.WithSceneScope(context.Background(), dto.SceneScope{SceneID: "node-a", Role: dto.RoleSubAgent})
	if _, err := handler.Execute(ctx, `{"path":"go.mod"}`); err != nil {
		t.Fatalf("工具执行失败: %v", err)
	}
	if len(*events) != 2 {
		t.Fatalf("收到 %d 条事件，期望 2（老路判据一格不动）：%+v", len(*events), *events)
	}
	if (*events)[0].NodeID != "node-a" {
		t.Fatalf("事件 NodeID = %q，期望 node-a（SceneID 优先）", (*events)[0].NodeID)
	}
}

// TestToolEventMiddlewareIgnoresPlainTurn：既没作用域也没标记（主代理工具）
// 仍不投影——`ToolHookBridge` 才是那条路的出处，这里是"收窄"的反面。
func TestToolEventMiddlewareIgnoresPlainTurn(t *testing.T) {
	state, events := collectingToolEventState(t)
	calls := 0
	handler := state.Middleware()("read_file", echoHandler(&calls))
	if _, err := handler.Execute(context.Background(), `{"path":"go.mod"}`); err != nil {
		t.Fatalf("工具执行失败: %v", err)
	}
	if calls != 1 {
		t.Fatalf("工具本体被调用 %d 次，期望 1", calls)
	}
	if len(*events) != 0 {
		t.Fatalf("主代理工具不该经这里投影，却收到 %d 条事件：%+v", len(*events), *events)
	}
}

// TestWithSceneToolEventsRejectsEmptyNode：空节点 ID 不标记（没有 NodeID 就没有
// 产物引用，发出去只是垃圾帧）。
func TestWithSceneToolEventsRejectsEmptyNode(t *testing.T) {
	ctx := subagentsession.WithSceneToolEvents(context.Background(), "   ")
	if nodeID, ok := subagentsession.SceneToolEventsNodeID(ctx); ok {
		t.Fatalf("空白节点 ID 被当成标记（nodeID=%q）：空就是空", nodeID)
	}
}
