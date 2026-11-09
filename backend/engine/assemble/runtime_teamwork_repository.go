package assemble

import (
	"context"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	storeteamwork "github.com/RedHuang-0622/seelex/store/teamwork"
)

// setTeamPlan 把"确保项目具备 Git worktree 基线"与计划落盘合成一次提交前门禁：
// 基线失败时不得写下无法派工的计划；成功后才交给 teamwork 域持久化。
func (r *Runtime) setTeamPlan(ctx context.Context, plan storeteamwork.Plan, coordinator *teamwork.Coordinator) error {
	if err := r.ensureTeamworkRepository(coordinator); err != nil {
		return fmt.Errorf("初始化项目 Git 仓库失败: %w", err)
	}
	return coordinator.SetPlan(ctx, plan)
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
