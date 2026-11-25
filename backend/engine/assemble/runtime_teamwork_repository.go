package assemble

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	storeteamwork "github.com/RedHuang-0622/seelex/store/teamwork"
)

// setTeamPlan 把「确保项目具备 Git worktree 基线」与计划落盘合成一次提交前门禁：
// 基线失败时不得写下无法派工的计划；成功后才交给 teamwork 域持久化。
//
// 两种「基线不成立」必须说人话，因为它们要求用户做的动作完全不同（2026-11-25 事故：
// 绑定根下面已经有真仓库，门禁却在根上初始化了第二个仓库并提交了整棵树）：
//   - root 不是仓库根（下面已有仓库）：去改绑定，不是补 .gitignore；
//   - 基线没纳管项目文件：现场会是空目录，要补 .gitignore。
func (r *Runtime) setTeamPlan(ctx context.Context, plan storeteamwork.Plan, coordinator *teamwork.Coordinator) error {
	if err := r.ensureTeamworkRepository(coordinator); err != nil {
		return fmt.Errorf("%s: %w", teamworkBaselineFailureLabel(err), err)
	}
	return coordinator.SetPlan(ctx, plan)
}

// teamworkBaselineFailureLabel 是门禁失败唯一的一处措辞分派（判据来自 worktree 的哨兵错误）。
func teamworkBaselineFailureLabel(err error) string {
	switch {
	case errors.Is(err, worktree.ErrRepositoryRootMismatch):
		return "工作区根不是 Git 仓库根，团队现场无法派生（请把工作区绑到错误里点名的那个仓库）"
	case errors.Is(err, worktree.ErrBaselineIncomplete):
		return "项目基线未纳管项目文件（派出去的现场会是空目录）"
	default:
		return "初始化项目 Git 仓库失败"
	}
}

// ensureTeamworkRepository 在团队计划落盘前保证已绑定项目具备 worktree 基线。
// 未绑定根（root 为空）不在本门禁里新增猜测：作用域错误仍由 coordinator 解析处报。
func (r *Runtime) ensureTeamworkRepository(coordinator *teamwork.Coordinator) error {
	if r == nil || coordinator == nil {
		return nil
	}
	key := coordinator.Key()
	root := r.workspaceRootFor(key.SessionID)
	if strings.TrimSpace(root) == "" {
		return nil
	}
	return worktree.EnsureRepository(root)
}
