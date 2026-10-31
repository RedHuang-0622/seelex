package assemble

// runtime_teamwork_items.go — Work Item 口径的运行时端口实现：
//
//   - teamwork.Workspaces：**一个 Work Item 一个 worktree** 的建 / 并 / 释放；
//   - teamwork.TeammateQueue：尾插的落点（teammate 的消息队列）；
//   - teamwork.ItemSettler：worker 回合结束后的**自动**尾插接线。
//
// 分工：协调器（backend/multiagent/teamwork）只认识"这件事的 id 与指派名"，git 目录布局、
// 项目根、会话作用域都在这里接上——**上层不认识 git，下层不认识编排**。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	"github.com/RedHuang-0622/seelex/backend/workunit"
)

// SettleWorkItem 实现 teamwork.ItemSettler：worker 一轮跑完之后**自动**做尾插
// （先合并这件事的 worktree，再把有界回执插进 teammate 的消息队列）。
//
// 宿主从载荷里取（作业会活过派发它的那一轮，作业的 ctx 上没有主会话）——与
// Runtime.RunWorker 取宿主的口径一致。
func (r *Runtime) SettleWorkItem(ctx context.Context, request teamwork.WorkerRequest, runErr error) error {
	if strings.TrimSpace(request.WorkItemID) == "" {
		return nil // 非 Work Item 口径的派发：没有尾插的落点
	}
	// 看板缓存在**这里也要失效**：settle 是**不是工具调用**的那条写路径（teammate 跑完
	// 自动尾插：工作项状态 → 待验收/失败 + 回执进消息队列 + 一条 settle 审计行）。
	// 只靠 team_* 工具返回后失效的话，看板会一直显示"这件事还在跑、没有回执"，直到下一次
	// team_* 调用把它撞醒——现场（2026-10-04 headless 冒烟）：落盘已经是 review，
	// 看板还停在 running、Messages 空，于是"跑完了看不见回执"又出现一次，只是这次
	// 根因在投影缓存，不在尾插。
	defer r.invalidateTeamworkBoard()
	// 收尾交回**唯一一份生命周期实现**（workunit_parent.go 的 lifecycleHost）：
	// 重入怎么回答、合并只做一次、分类、落定之后按策略回收——全在那边。本函数只负责
	// "把这一轮的结果交给它"，不自己判定、不自己合并、也不自己写会话记录。
	unit, err := newTeamUnit(r, request.MainSessionID, request.Role, workunit.Scene{
		TeamID:   strings.TrimSpace(request.TeamID),
		WorkItem: strings.TrimSpace(request.WorkItemID),
	}, request)
	if err != nil {
		return err
	}
	_, err = unit.Finish(ctx, workunit.Result{Err: runErr}, nil)
	return err
}

// BindWorkspace 实现 teamwork.Workspaces：为这件事建（或复用）一个 git worktree。
//
// teammate 路径使用严格创建：没装配 git 面 / 不是 git 仓库 / 创建失败都返回
// typed error，绝不自动降级。只有调用方显式 workspace=main 才跳过这里。
func (r *Runtime) BindWorkspace(_ context.Context, binding teamwork.WorkspaceBinding) (teamwork.WorkspaceBinding, error) {
	binding.WorkspaceMode = string(teamwork.WorkspaceWorktree)
	if r == nil || r.worktreeMgr == nil {
		return binding, strictTeamWorkspaceError(binding, "worktree_unavailable",
			errors.New("worktree manager 未装配"))
	}
	nodeID := workItemNodeID(binding.Worktree)
	if nodeID == "" {
		return binding, strictTeamWorkspaceError(binding, "worktree_unavailable",
			errors.New("worktree 指派名为空"))
	}
	wt, err := r.worktreeMgr.BeginScene(worktree.SceneRequest{
		NodeID:     nodeID,
		SessionKey: binding.SessionID,
		// 现场落在这件 Work Item **自己的会话根**下，而产出最终要合回**主会话**的
		// 项目——两条根不同，只能显式记下来（merge back 的落点）。
		MergeTargetRoot: r.workspaceRootFor(binding.MainSessionID),
	})
	if err != nil {
		var typed *worktree.WorktreeCreateError
		code := "worktree_create_failed"
		if errors.As(err, &typed) && typed.Code != "" {
			code = string(typed.Code)
		}
		return binding, strictTeamWorkspaceError(binding, code, err)
	}
	binding.Path = wt.Path
	binding.Branch = wt.Branch
	return binding, nil
}

// WorkspaceCreateError 是团队工具面可识别的严格创建工作区错误。tools 层据此
// 告诉 leader approval_required=true，并提示批准后用 workspace=main 重试。
type WorkspaceCreateError struct {
	WorkItem         string
	Role             string
	Code             string
	ApprovalRequired bool
	Err              error
}

func (e *WorkspaceCreateError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("worktree 创建失败 code=%s item=%s role=%s approval_required=true: %v",
		e.Code, e.WorkItem, e.Role, e.Err)
}

func (e *WorkspaceCreateError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func strictTeamWorkspaceError(binding teamwork.WorkspaceBinding, code string, err error) error {
	return &WorkspaceCreateError{
		WorkItem: binding.WorkItem, Role: binding.Role, Code: code,
		ApprovalRequired: true, Err: err,
	}
}

// MergeWorkspace 实现 teamwork.Workspaces：把这件事的改动并回主工作区。
//
// 语义沿用 worktree 的收尾协议（WorktreeManager.Finish）：先变基兜底，再看有没有
// 提交——没有提交就是没有可并的改动（顺手清现场）；**有未提交改动却没有提交**时
// 显式报错（ErrUncommittedChanges 语义，现场保留）。这一条正是尾插正文里
// "插入失败、请 leader 亲自执行"的来源：产出是人的资产，框架不替人决定丢还是留。
func (r *Runtime) MergeWorkspace(ctx context.Context, binding teamwork.WorkspaceBinding) error {
	if binding.WorkspaceMode == string(teamwork.WorkspaceMain) {
		return nil
	}
	if r == nil || r.worktreeMgr == nil {
		return nil
	}
	nodeID := workItemNodeID(binding.Worktree)
	if nodeID == "" {
		return nil
	}
	wt := r.worktreeMgr.WorktreeForNode(nodeID)
	if wt == nil {
		return nil // 没有现场可合并（降级共享主工作区）
	}
	if err := r.worktreeMgr.Finish(ctx, nodeID, wt); err != nil {
		return err
	}
	// 收尾成功 = 现场已在**磁盘上**被回收（Finish 的 cleanup 已 `git worktree remove`）。
	// 必须配一次 Release 把**注册表**也清掉——否则账本/注册表里还留着一份"已不存在的
	// 绑定"，accept 的释放步骤会对它再动手一次（缺陷 A：exit status 128）。这与
	// node/AgentNode.Run 成功分支的 Finish→Release 是同一口径（`Finish` 的两条成功
	// 路径都清目录，调用方负责配对 Release）。
	r.worktreeMgr.Release(nodeID)
	return nil
}

// ReleaseWorkspaceItem 实现 teamwork.Workspaces：释放这件事的现场（验收通过 /
// 整队收口时调用）。无现场 = 无可释放（幂等）。
func (r *Runtime) ReleaseWorkspaceItem(_ context.Context, binding teamwork.WorkspaceBinding) error {
	if binding.WorkspaceMode == string(teamwork.WorkspaceMain) {
		return nil
	}
	if r == nil || r.worktreeMgr == nil {
		return nil
	}
	nodeID := workItemNodeID(binding.Worktree)
	if nodeID == "" {
		return nil
	}
	wt := r.worktreeMgr.WorktreeForNode(nodeID)
	if wt == nil {
		r.worktreeMgr.Release(nodeID)
		return nil
	}
	root := r.workspaceRootFor(binding.MainSessionID)
	if root != "" {
		if err := worktree.CleanupWorktree(root, wt); err != nil {
			return fmt.Errorf("teamwork: 清理工作项 %q 的 worktree 失败: %w", binding.WorkItem, err)
		}
	}
	r.worktreeMgr.Release(nodeID)
	return nil
}

// EnqueueTeammateMessage 实现 teamwork.TeammateQueue：把尾插消息记进 teammate 的
// 消息队列（审计流里的 message 行，按角色会话号读）。
func (r *Runtime) EnqueueTeammateMessage(ctx context.Context, message teamwork.TeammateMessage) error {
	coordinator, err := r.coordinatorForSession(message.MainSessionID)
	if err != nil {
		return err
	}
	return coordinator.AppendTeammateMessage(ctx, message)
}

// workItemNodeID 是团队域 `NodeIDFromWorktreeName` 的**同身份别名**：命名是**同一条**
// （指派名 `seelex/<role>-<item>` 去分支前缀就是节点 id），反向换算只有一处实现，且与正向拼装
// （`WorkItemWorktreeName` / `TeammateWorktreeName`）同处一域；P21-26 归位。
var workItemNodeID = teamwork.NodeIDFromWorktreeName

// workspaceRootFor 返回某宿主会话的项目根（无 = 空串）。
func (r *Runtime) workspaceRootFor(sessionID string) string {
	if r == nil || r.projectScope == nil {
		return ""
	}
	return strings.TrimSpace(r.projectScope.RootFor(strings.TrimSpace(sessionID)))
}

// coordinatorForSession 按**主会话号**取（必要时建）该会话的协调器。
//
// 尾插与消息队列都发生在**作业的执行体**里，那里的 ctx 上没有主会话（作业 ctx 由
// jobs.Manager 从 Background 派生）——所以宿主必须从载荷里带过来，这是唯一可靠的
// 取法（见 WorkerRequest.MainSessionID 的说明）。
func (r *Runtime) coordinatorForSession(sessionID string) (*teamwork.Coordinator, error) {
	if r == nil {
		return nil, errors.New("teamwork: runtime 为空")
	}
	// 会话号归一、装配检查与键完整性只有一份判据（runtime_teamwork_scope.go）；
	// 这里此前只看 ok、不看键分量，半截键会带着空作用域建出 Coordinator。
	_, _, key, err := r.resolveTeamworkScope(sessionID)
	if err != nil {
		return nil, err
	}
	return r.coordinatorForKey(key)
}
