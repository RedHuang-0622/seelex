package assemble

import (
	"context"
	"fmt"
	"strings"
	"time"

	frameworksession "github.com/RedHuang-0622/Seele/session"
	frameworktelemetry "github.com/RedHuang-0622/Seele/telemetry"

	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
)

// DispatchVisibleTool executes one explicitly requested, session-visible tool
// through the same registry, permission gate, hooks and telemetry boundaries
// used by a model tool call. The Application owns admission; this Runtime method
// owns only the execution-side lifecycle.
func (r *Runtime) DispatchVisibleTool(ctx context.Context, sessionID, name, argsJSON string) (string, error) {
	if r == nil || r.agt == nil {
		return "", fmt.Errorf("seelex: tool runtime is unavailable")
	}
	sessionID = strings.TrimSpace(sessionID)
	name = strings.TrimSpace(name)
	if sessionID == "" || name == "" {
		return "", fmt.Errorf("seelex: session and tool name are required")
	}
	ctx = seetelemetry.WithSessionID(ctx, sessionID)
	if !toolVisibleForSession(r.VisibleTools(ctx), name) {
		return "", fmt.Errorf("tool %q is not registered or visible for session %q", name, sessionID)
	}

	hooks := r.sessionHooks(sessionID)
	info := frameworksession.ToolCallInfo{Name: name, Arguments: argsJSON}
	if hooks != nil && hooks.OnToolStart != nil {
		hooks.OnToolStart(ctx, info)
	}
	started := time.Now()

	var invocation frameworktelemetry.Invocation
	toolCtx := ctx
	if r.hook != nil {
		var err error
		toolCtx, invocation, err = r.hook.Before(ctx, frameworktelemetry.Action{
			Type: frameworktelemetry.EventToolBefore, Name: name,
			SpanName: "tool." + name, SpanKind: frameworktelemetry.SpanTool,
			Attributes: frameworktelemetry.Attributes{
				frameworktelemetry.AttributeGenAIToolName:   name,
				frameworktelemetry.AttributeGenAIToolCallID: "slash-" + name,
			},
		})
		if err != nil {
			info.Error, info.Duration = err, time.Since(started)
			if hooks != nil && hooks.OnToolComplete != nil {
				hooks.OnToolComplete(ctx, info)
			}
			return "", fmt.Errorf("tool %q telemetry before: %w", name, err)
		}
	}

	result, dispatchErr := r.agt.Dispatch(toolCtx, name, argsJSON)
	elapsed := time.Since(started)
	if r.hook != nil {
		if err := r.hook.After(toolCtx, invocation, frameworktelemetry.Effect{
			Error: dispatchErr,
			Attributes: frameworktelemetry.Attributes{
				frameworktelemetry.AttributeGenAIToolName:   name,
				frameworktelemetry.AttributeGenAIToolCallID: "slash-" + name,
				"seele.tool.duration_ms":                    float64(elapsed.Microseconds()) / 1000,
			},
		}); err != nil && dispatchErr == nil {
			dispatchErr = fmt.Errorf("tool %q telemetry after: %w", name, err)
		}
	}
	info.Result, info.Error, info.Duration = result, dispatchErr, elapsed
	if hooks != nil && hooks.OnToolComplete != nil {
		hooks.OnToolComplete(ctx, info)
	}
	return result, dispatchErr
}

func (r *Runtime) sessionHooks(sessionID string) *frameworksession.LoopHooks {
	if r == nil {
		return nil
	}
	r.bundlesMu.RLock()
	bundle := r.bundles[sessionID]
	r.bundlesMu.RUnlock()
	if bundle == nil {
		return nil
	}
	bundle.mu.RLock()
	defer bundle.mu.RUnlock()
	return bundle.hooks
}

func toolVisibleForSession(tools []Tool, name string) bool {
	for _, tool := range tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}
