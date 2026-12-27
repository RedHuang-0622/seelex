package registry

// path_facts.go —— 权限判定（defaultpolicy.Env）与工具 handler 共用的**路径事实**。
//
// 权限 v2（S2）的 Judge 需要两件事：可写根（Roots）与本次调用的实际目标（Targets）。
// 这两件事必须与工具 handler **同一份实现**——两份判据会漂移成"判定以为它要写 A、
// handler 写了 B"，那不是权限模型能容忍的误差。因此：
//
//	可写根    scopedRootFor（worktree 节点根 / 会话项目根 / 进程默认根）
//	目标解析  resolveScopedPath（工具 handler 与路径门共用）
//
// 本文件只做"从 Deps 构造 PathFacts"，不新增任何路径判据。

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// scopedRootFor 是"这次调用落在哪个根"的**唯一判据**：worktree 节点（SceneScope
// 带 WorkspaceID）→ 节点根；否则按执行 ctx 的会话键取该会话的项目根，未绑定回退
// 进程默认根（与 resolveScopedPath 同源）。
func scopedRootFor(deps Deps, ctx context.Context) string {
	if scope, ok := dto.SceneScopeFromContext(ctx); ok && scope.SceneID != "" && scope.WorkspaceID != "" {
		return scope.WorkspaceID
	}
	root := ""
	if deps.ProjectScope != nil {
		root = deps.ProjectScope.RootFor(scopeKeyFor(deps, ctx))
		if root == "" {
			root = deps.ProjectScope.Root()
		}
	}
	return root
}

// scopeKeyFor 解析执行 ctx 的会话键（未注入解析面时 = 进程默认根）。
func scopeKeyFor(deps Deps, ctx context.Context) string {
	if deps.SessionKey == nil {
		return security.DefaultScopeKey
	}
	return deps.SessionKey(ctx)
}

// resolveNodePath 解析工具路径的根（口径见 resolveScopedPath）。
func (r *Router) resolveNodePath(ctx context.Context, path string, forWrite bool) (string, error) {
	return resolveScopedPath(r.deps, ctx, path, forWrite)
}

// resolveScopedPath 是工具路径解析的**唯一实现**（处理器与路径门前置检查共用）：
// worktree 节点（SceneScope.WorkspaceID 指向 worktree 根）→ 节点根；否则按执行
// ctx 的会话键取该会话自己的项目根（会话未绑定时回退进程默认根，保持旧会话语义）。
// worktree 目录由 git 创建（真实目录），resolveInside 内含 withinRoot 校验（越界拒绝）。
func resolveScopedPath(deps Deps, ctx context.Context, path string, forWrite bool) (string, error) {
	if scope, ok := dto.SceneScopeFromContext(ctx); ok && scope.SceneID != "" && scope.WorkspaceID != "" {
		candidate, err := security.ResolveInside(scope.WorkspaceID, path)
		if err != nil {
			return "", err
		}
		return candidate, nil
	}
	sessionKey := security.DefaultScopeKey
	if deps.SessionKey != nil {
		sessionKey = deps.SessionKey(ctx)
	}
	if forWrite {
		return deps.ProjectScope.ResolveWriteFor(sessionKey, path)
	}
	return deps.ProjectScope.ResolveReadFor(sessionKey, path)
}

// sessionKey 返回执行 ctx 的会话键；未注入解析面时返回空键（进程默认根）。
func (r *Router) sessionKey(ctx context.Context) string {
	if r.deps.SessionKey == nil {
		return security.DefaultScopeKey
	}
	return r.deps.SessionKey(ctx)
}

// PathFacts 是权限判定（defaultpolicy.Env）需要的路径事实：可写根 + 目标解析。
//
// 它只能由 PathFactsFor 从工具 handler 的同一份 Deps 构造——两份路径判据会漂移成
// "判定以为它要写 A、handler 写了 B"，而那不是权限模型能容忍的误差。
type PathFacts struct {
	// Roots 返回本次调用的可写根（绝对路径）。
	Roots func(ctx context.Context) []string
	// Resolve 把一个入参路径解析成绝对路径（与工具 handler 同一实现）。
	Resolve func(ctx context.Context, path string, forWrite bool) (string, error)
	// AllowUnboundAbsolute 报告当前调用是否处于「未显式绑定用户项目（仅 fallback 沙箱）」的会话中，
	// 允许显式绝对路径进入正常权限审批流程（confirm 弹窗 / 拒绝），不报 outside_roots。
	AllowUnboundAbsolute func(ctx context.Context) bool
}

// PathFactsFor 从工具 Deps 构造权限门的路径事实（唯一构造入口）。
//
// 生产装配（backend/engine/assemble）与用例都调它：路径根判据只有 scopedRootFor
// 一份、路径解析只有 resolveScopedPath 一份。
func PathFactsFor(deps Deps) *PathFacts {
	return &PathFacts{
		Roots: func(ctx context.Context) []string {
			if root := scopedRootFor(deps, ctx); root != "" {
				return []string{root}
			}
			return nil
		},
		Resolve: func(ctx context.Context, path string, forWrite bool) (string, error) {
			if deps.ProjectScope == nil {
				return "", fmt.Errorf("权限判定：路径解析未装配 ProjectScope")
			}
			return resolveScopedPath(deps, ctx, path, forWrite)
		},
		AllowUnboundAbsolute: func(ctx context.Context) bool {
			if scope, ok := dto.SceneScopeFromContext(ctx); ok && scope.SceneID != "" && scope.WorkspaceID != "" {
				return false
			}
			return deps.ProjectScope != nil && deps.ProjectScope.IsFallbackFor(scopeKeyFor(deps, ctx))
		},
	}
}
