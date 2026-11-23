package assemble

import (
	"context"
	"errors"
	"strings"
	"testing"

	frameworksession "github.com/RedHuang-0622/Seele/session"
	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	taskcontext "github.com/RedHuang-0622/seelex/kernel/task"
)

func TestDispatchVisibleToolUsesSessionHooksAndToolRegistry(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	runtime.SetPermissionConfig(toolspermission.PermissionConfig{}, nil)
	runtime.SetFullAccessFor("session-a", true)

	var calls []string
	runtime.RegisterTool("slash_probe", "probe", map[string]interface{}{"type": "object"},
		func(ctx context.Context, argsJSON string) (string, error) {
			if got := taskcontext.SessionIDFromContext(ctx); got != "session-a" {
				t.Fatalf("tool session = %q, want session-a", got)
			}
			if argsJSON != `{"value":"ok"}` {
				t.Fatalf("tool args = %q", argsJSON)
			}
			calls = append(calls, "tool")
			return `{"result":"ok"}`, nil
		})
	// 权限 v2（S2）：运行时注册的临时工具走注册适配器的保守声明判据。
	runtime.registry.DeclareDynamicTool("slash_probe")
	_, err := runtime.NewMainSessionWithID("session-a", &frameworksession.LoopHooks{
		OnToolStart: func(context.Context, frameworksession.ToolCallInfo) {
			calls = append(calls, "start")
		},
		OnToolComplete: func(context.Context, frameworksession.ToolCallInfo) {
			calls = append(calls, "complete")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := taskcontext.WithSessionID(context.Background(), "session-a")
	result, err := runtime.DispatchVisibleTool(ctx, "session-a", "slash_probe", `{"value":"ok"}`)
	if err != nil {
		t.Fatal(err)
	}
	if result != `{"result":"ok"}` {
		t.Fatalf("result = %q", result)
	}
	want := []string{"start", "tool", "complete"}
	if len(calls) != len(want) {
		t.Fatalf("call order = %v, want %v", calls, want)
	}
	for index := range want {
		if calls[index] != want[index] {
			t.Fatalf("call order = %v, want %v", calls, want)
		}
	}
}

func TestDispatchVisibleToolCompletesHookOnToolError(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()
	runtime.SetPermissionConfig(toolspermission.PermissionConfig{}, nil)
	runtime.SetFullAccessFor("session-a", true)
	runtime.RegisterTool("slash_fail", "probe", map[string]interface{}{"type": "object"},
		func(context.Context, string) (string, error) {
			return "", errors.New("expected failure")
		})
	// 权限 v2（S2）：运行时注册的临时工具走注册适配器的保守声明判据。
	runtime.registry.DeclareDynamicTool("slash_fail")
	var completed error
	_, err := runtime.NewMainSessionWithID("session-a", &frameworksession.LoopHooks{
		OnToolComplete: func(_ context.Context, info frameworksession.ToolCallInfo) {
			completed = info.Error
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := taskcontext.WithSessionID(context.Background(), "session-a")
	if _, err := runtime.DispatchVisibleTool(ctx, "session-a", "slash_fail", `{}`); err == nil {
		t.Fatal("tool error must be returned")
	}
	if completed == nil || !strings.Contains(completed.Error(), "expected failure") {
		t.Fatalf("completion hook error = %v", completed)
	}
}
