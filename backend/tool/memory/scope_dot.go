package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"

	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

// scope_dot.go —— Dot 专属记忆作用域解析与双向隔离（docs/arch/dots-storage-jurisdiction.md §1.3 / D4）。
//
// 唯一判定链：
//   - Dot 对话（WithDotConversation）：只允许 ScopeDot；请求 project / global 显式拒绝；
//   - 普通任务会话（无 Dot 上下文）：只允许 project / global；请求 dot 显式拒绝。

type dotConversationCtxKey struct{}

// ErrMemoryScopeIsolated 表示跨作用域记忆访问被结构性拒绝。
var ErrMemoryScopeIsolated = errors.New("memory_scope_isolated")

// WithDotConversation 把当前上下文标记为指定 Dot 的对话。
func WithDotConversation(ctx context.Context, dotID string) context.Context {
	id := strings.TrimSpace(dotID)
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, dotConversationCtxKey{}, id)
}

// DotIDFromContext 返回当前上下文绑定的 Dot ID；普通任务会话返回空串。
func DotIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if value, ok := ctx.Value(dotConversationCtxKey{}).(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

// ResolveMemoryScope 是全仓唯一的记忆作用域隔离判定函数（§1.3）。
func ResolveMemoryScope(ctx context.Context, requestedScope string) (string, string, error) {
	dotID := DotIDFromContext(ctx)
	trimmed := strings.ToLower(strings.TrimSpace(requestedScope))

	if dotID != "" {
		if trimmed == "" || trimmed == storememory.ScopeDot {
			return storememory.ScopeDot, dotID, nil
		}
		return "", "", fmt.Errorf("%w: Dot 对话（%s）只能访问 %s 专属记忆，禁止访问 %q",
			ErrMemoryScopeIsolated, dotID, storememory.ScopeDot, requestedScope)
	}

	if trimmed == storememory.ScopeDot {
		return "", "", fmt.Errorf("%w: 任务会话禁止访问 %s 专属记忆，请使用 %s 或 %s",
			ErrMemoryScopeIsolated, storememory.ScopeDot, storememory.ScopeProject, storememory.ScopeGlobal)
	}
	normalized, err := storememory.NormalizeScope(trimmed)
	if err != nil {
		return "", "", err
	}
	return normalized, "", nil
}
