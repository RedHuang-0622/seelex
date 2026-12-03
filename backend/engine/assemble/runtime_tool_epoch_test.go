package assemble

import (
	"context"
	"strings"
	"testing"

	"github.com/RedHuang-0622/Seele/agent/bridge"
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/contract/dto"
	taskcontext "github.com/RedHuang-0622/seelex/kernel/task"
)

type changingToolRuntime struct {
	tools []types.Tool
}

func (runtime *changingToolRuntime) VisibleTools(context.Context) []types.Tool {
	return append([]types.Tool(nil), runtime.tools...)
}

func (runtime *changingToolRuntime) Dispatch(_ context.Context, name, _ string) (string, error) {
	for _, tool := range runtime.tools {
		if tool.Function.Name == name {
			return "ok", nil
		}
	}
	return "", bridge.ErrToolNotVisible
}

func toolDefinition(name string) types.Tool {
	return types.Tool{Type: "function", Function: types.ToolFunction{Name: name}}
}

func TestFrozenToolRuntimeKeepsSchemaAndRejectsCurrentRemoval(t *testing.T) {
	runtime := &Runtime{}
	base := &changingToolRuntime{tools: []types.Tool{toolDefinition("read")}}
	runtime.SetToolCatalogForSession("session-a", 1, []Tool{{Name: "read"}})
	wrapped := &frozenToolRuntime{runtime: runtime, base: base}
	ctx := taskcontext.WithSessionID(context.Background(), "session-a")

	first := wrapped.VisibleTools(ctx)
	if len(first) != 1 || first[0].Function.Name != "read" {
		t.Fatalf("initial frozen schema = %+v", first)
	}
	base.tools = append(base.tools, toolDefinition("bash"))
	second := wrapped.VisibleTools(ctx)
	if len(second) != 1 || second[0].Function.Name != "read" {
		t.Fatalf("availability change leaked into top-level schema: %+v", second)
	}
	base.tools = nil
	if _, err := wrapped.Dispatch(ctx, "read", "{}"); err == nil || !strings.Contains(err.Error(), "epoch 1") {
		t.Fatalf("removed tool rejection=%v, want structured epoch", err)
	}

	base.tools = []types.Tool{toolDefinition("read"), toolDefinition("bash")}
	runtime.SetToolCatalogForSession("session-a", 2, []Tool{{Name: "read"}, {Name: "bash"}})
	third := wrapped.VisibleTools(ctx)
	if len(third) != 2 {
		t.Fatalf("catalog epoch bump did not refresh schema: %+v", third)
	}
}

func TestSetRuntimeVisibilityProjectionInvalidatesFrozenToolsOnGoalTransition(t *testing.T) {
	runtime := &Runtime{}
	base := &changingToolRuntime{tools: []types.Tool{toolDefinition("goal_begin"), toolDefinition("goal_done")}}
	wrapped := &frozenToolRuntime{runtime: runtime, base: base}
	ctx := taskcontext.WithSessionID(context.Background(), "session-goal")

	first := wrapped.VisibleTools(ctx)
	if len(first) != 2 {
		t.Fatalf("initial frozen tools = %+v, want 2", first)
	}

	base.tools = append(base.tools, toolDefinition("goal_plan"), toolDefinition("goal_work"))
	// Still inactive -> frozen cache remains intact.
	runtime.SetRuntimeVisibilityProjection(RuntimeVisibilityProjection{})
	if got := wrapped.VisibleTools(ctx); len(got) != 2 {
		t.Fatalf("unchanged goal state should keep frozen tools, got %+v", got)
	}

	// Goal becomes active -> frozen cache must be invalidated.
	runtime.SetRuntimeVisibilityProjection(RuntimeVisibilityProjection{
		GoalGovernance: &dto.GoalGovernanceView{Active: true},
	})
	if got := wrapped.VisibleTools(ctx); len(got) != 4 {
		t.Fatalf("goal activation did not refresh frozen tools, got %+v", got)
	}
}

// 插件切换/重载/MCP 加载会改注册面，但**不是**在回合边界上发生的：
// 不主动失效冻结视图的话，下一轮派发仍按旧列表判可见性，刚注册的工具
// 会被拒成 "unavailable in toolset epoch 0"（2026-12-04 TUI 实机复现）。
func TestInvalidateToolEpochsDropsFrozenViews(t *testing.T) {
	runtime := &Runtime{}
	base := &changingToolRuntime{tools: []types.Tool{toolDefinition("read")}}
	runtime.SetToolCatalogForSession("session-a", 1, []Tool{{Name: "read"}})
	wrapped := &frozenToolRuntime{runtime: runtime, base: base}
	ctx := taskcontext.WithSessionID(context.Background(), "session-a")

	if _, err := wrapped.Dispatch(ctx, "mbd-studio__model__activeModel", "{}"); err == nil {
		t.Fatal("新工具在旧视图下必须被拒（前提）")
	}

	base.tools = append(base.tools, toolDefinition("mbd-studio__model__activeModel"))
	runtime.InvalidateToolEpochs()

	if _, err := wrapped.Dispatch(ctx, "mbd-studio__model__activeModel", "{}"); err != nil {
		t.Fatalf("失效后应可派发: %v", err)
	}
	visible := wrapped.VisibleTools(ctx)
	if len(visible) != 2 {
		t.Fatalf("失效后视图应重新取当前面，got %+v", visible)
	}

	runtime.contextEpochMu.RLock()
	epoch := runtime.toolEpochBySID["session-a"]
	_, catalogKept := runtime.toolCatalogBySID["session-a"]
	runtime.contextEpochMu.RUnlock()
	if epoch != 2 {
		t.Fatalf("epoch = %d, want 2（1 -> 递增）", epoch)
	}
	if catalogKept {
		t.Fatal("冻结目录必须被丢弃")
	}
}
