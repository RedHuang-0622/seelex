package assemble

import (
	"context"
	"errors"
	"fmt"

	frameworkevent "github.com/RedHuang-0622/Seele/event"
	"github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/Seele/workplan/codec"
	frameworknode "github.com/RedHuang-0622/Seele/workplan/core/node"

	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/provider"
	"github.com/RedHuang-0622/seelex/backend/engine/obs"
	seenode "github.com/RedHuang-0622/seelex/backend/tool/node"
	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/model"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// SubagentWorktreeSetting 是 config/seele.yaml 的 subagents.worktree 段（权限/授权口径）。
//
// 与 limits（config/seelex.yaml 的运行参数）刻意分开：这是"用户是否允许子代理另起院子"
// 的授权，不是资源上限。默认关闭，与"从未建过 worktree"的现状一致。
type SubagentWorktreeSetting struct {
	Enabled    bool
	RetainDays int
}

// ErrWorktreeNotPermitted 是"设置未开启却出现 worktree 入参"的唯一判据（E_WORKTREE_NOT_PERMITTED）。
//
// 只在装配层定义一次，DispatchSubagentUnit 出现即报、不静默忽略（忽略会让调用方
// 误以为拿到了隔离）。
var ErrSubagentWorktreeNotPermitted = errors.New(
	"E_WORKTREE_NOT_PERMITTED: 用户未在设置中开启 subagents.worktree，请去掉 worktree 参数")

// SetSubagentWorktree 注入 subagents.worktree 授权段（启动期写一次，运行期只读）。
func (r *Runtime) SetSubagentWorktree(enabled bool, retainDays int) {
	if r == nil {
		return
	}
	r.subagentWorktree = SubagentWorktreeSetting{Enabled: enabled, RetainDays: retainDays}
}

// subagentWorktreeEnabled 读授权开关。
func (r *Runtime) subagentWorktreeEnabled() bool {
	return r != nil && r.subagentWorktree.Enabled
}

// SetEventPersister 安装执行事实持久化钩子（事件库的事实轨）。
// 钩子失败由下游钩子自行隔离，不破坏工作单元控制流。
func (r *Runtime) SetEventPersister(fn func(context.Context, frameworkevent.Event) error) {
	// 持久化前为主会话事件补 session_id 关联（判据与实现在观测域
	// backend/engine/obs/event_correlation.go）。
	fn = obs.CorrelateMainSessionID(r.MainSessionID, fn)
	r.eventPersisterMu.Lock()
	r.eventPersister = fn
	r.eventPersisterMu.Unlock()
	// 统一事件库：B 类摘要与 A 类事实同一 store 事件库（同库不双写）。
	if r.summaryLog != nil {
		r.summaryLog.SetPersister(fn)
	}
}

// currentEventPersister 返回装配期注入的事实持久化钩子（可能为 nil = 宿主
// 没接 store 事件库；此时作业事件流静默不落库，不报错）。
func (r *Runtime) currentEventPersister() func(context.Context, frameworkevent.Event) error {
	if r == nil {
		return nil
	}
	r.eventPersisterMu.Lock()
	defer r.eventPersisterMu.Unlock()
	return r.eventPersister
}

// SetSubagentPolicy 写入子代理执行策略默认槽（effort 档位决定 fork 数量/并发
// 上限；运行期可刷新）。
func (r *Runtime) SetSubagentPolicy(policy dto.SubagentPolicy) {
	if r == nil {
		return
	}
	r.subagentPolicyMu.Lock()
	r.subagentPolicy = policy
	r.subagentPolicyMu.Unlock()
}

// SetSubagentPolicyFor 按会话写入子代理执行策略槽（会话 effort 同步入口；
// 后台会话读取自己的槽，不继承进程默认槽）。
func (r *Runtime) SetSubagentPolicyFor(sessionID string, policy dto.SubagentPolicy) {
	if r == nil {
		return
	}
	r.subagentPolicyMu.Lock()
	defer r.subagentPolicyMu.Unlock()
	if r.subagentPolicyBySID == nil {
		r.subagentPolicyBySID = make(map[string]dto.SubagentPolicy)
	}
	r.subagentPolicyBySID[sessionID] = policy
}

// agentDispatch 统一工具分发入口（agent.DirectDispatch 语义等价）。
func (r *Runtime) agentDispatch(ctx context.Context, name, argsJSON string) (string, error) {
	if r.agt == nil {
		return "", fmt.Errorf("seelex: agent is unavailable")
	}
	return r.agt.DirectDispatch(ctx, name, argsJSON)
}

// beginNodeWorktree 为节点创建 worktree（降级返回 nil；语义见
// worktree.WorktreeManager.Begin）。
func (r *Runtime) beginNodeWorktree(scope dto.SceneScope, nodeID string) *worktree.NodeWorktree {
	if r == nil || r.worktreeMgr == nil {
		return nil
	}
	wt := r.worktreeMgr.Begin(scope, nodeID)
	if wt != nil && r.subagentSessions != nil {
		r.subagentSessions.NoteWorktree(nodeID, storeworkunit.WorktreeRecord{
			Path: wt.Path, Branch: wt.Branch, BaseCommit: wt.BaseCommit, MainBranch: wt.MainBranch,
		})
	}
	return wt
}

// currentAgentFactory 返回当前子代理工厂（AgentNode 的读取器）。
func (r *Runtime) currentAgentFactory() frameworknode.AgentFactory {
	if r == nil {
		return nil
	}
	return r.agentFactory
}

// currentNodeSceneScope 解析节点执行作用域。Plan 执行器退役后，节点只有
// 两类：fork 的单条子代理与 workunit 的后台工作单元，均按 subagent 角色执行；
// worktree 根由 BeginNodeWorktree 回填。
func (r *Runtime) currentNodeSceneScope(sceneID string) dto.SceneScope {
	return dto.SceneScope{
		SceneID:  sceneID,
		Role:     model.RoleSubAgent,
		BranchID: sceneID,
	}
}

// finishNodeWorktree 收尾：变基仓库 → 提交判定 → 合并 → 清理。
func (r *Runtime) finishNodeWorktree(ctx context.Context, nodeID string, wt *worktree.NodeWorktree) error {
	if r == nil || r.worktreeMgr == nil {
		return nil
	}
	return r.worktreeMgr.Finish(ctx, nodeID, wt)
}

// runForkSubagent 直接执行一条 fork 子代理：按一份 spec 起一个子代理会话并
// 收尾，不经过 DAG/依赖/屏障。
//
// M8 待迁移：这里仍保留进程内 AgentNode 回退，因为装配级用例（worktree /
// merge-back / 任务投递）尚未迁到跨进程测试面；删除条件见
// docs/2026-11-23-teammate2subagent-refactor/plan.md 的 M8 门禁。
func (r *Runtime) runForkSubagent(ctx context.Context, id, goal, taskID string, maxLoops int, worktree bool) (string, error) {
	if r.currentSubsessionSpawner() != nil {
		return r.DispatchSubagentUnit(ctx, dto.SubagentDispatchItem{
			ID:          id,
			Goal:        goal,
			Persistence: dto.SubagentPersistenceEphemeral,
			MaxLoops:    maxLoops,
			Worktree:    worktree,
		})
	}
	spec := codec.NodeSpec[seenode.SeelexNodeInput]{
		ID:   id,
		Kind: "agent",
		Input: seenode.SeelexNodeInput{
			ID: id, Input: goal, TaskID: taskID,
			Budget: &seenode.NodeBudgetInput{MaxLoops: maxLoops},
		},
	}
	agentNode := seenode.NewAgentNode(spec, r.nodeDeps())
	return agentNode.Run(ctx, nil)
}

// nodeDeps 把 Runtime 能力面注入 node 域（Deps 全部为闭包，域内不依赖根包）。
func (r *Runtime) nodeDeps() seenode.Deps {
	return seenode.Deps{
		CurrentAgentFactory: r.currentAgentFactory,
		CurrentSceneScope:   r.currentNodeSceneScope,
		// 生命周期（建现场 / 收尾 / 释放）只有一份：这三个回调都驱动 subagent 层的
		// 工作单元（父实现见 workunit_parent.go），现场的唯一建法与收尾仍在既有实现里
		// 被父调用。
		BeginNodeWorktree:   r.beginNodeUnit,
		FinishNodeWorktree:  r.finishNodeUnit,
		ReleaseNodeWorktree: r.releaseNodeWorktree,
		// 注册/注销同时维护**归属登记表**：工具读数的归属键在执行上下文里绑定一次
		// （mainSessionID 来自 ctx），热路径只读这一次登记（见 subagentOwnerSession）。
		RegisterNodeSession: func(mainSessionID, nodeID string, sess *session.Session, goal string) {
			r.noteSubagentOwner(nodeID, mainSessionID)
			r.node.RegisterSession(mainSessionID, nodeID, sess, goal)
		},
		UnregisterNodeSession: func(nodeID string) {
			r.forgetSubagentOwner(nodeID)
			r.node.UnregisterSession(nodeID)
		},
		CompleteSubagentNode: r.node.CompleteSubagentNode,
		NodeParentEvidence:   r.node.ParentEvidence,
		MergeBackIntoParent:  r.mergeBackIntoParent,
		RecordNodeStage:      r.node.RecordStage,
		RecordNodeResult:     r.node.RecordResult,
		RecordNodeAssistant:  r.recordNodeAssistant,
		NodeBudget:           r.node.Budget,
		NodePromptBlocks:     r.node.PromptBlocks,
		Tracer: func() provider.TraceSource {
			return r.Tracer()
		},
	}
}

// nodeSessionComponents 构造子代理会话的公共组件（bridge.WithSessionComponents
// 输入）。Agent 由 bridge 强制覆盖为 runtime 的 agent；每条子代理新建独立
// Session（工作历史默认隔离）。节点级 PromptBlocks 由 AgentNode.Run 注入 ctx，
// 装配器 ScopeAssembler 在每次请求时合并。
func (r *Runtime) nodeSessionComponents() session.SessionComponents {
	return session.SessionComponents{
		Context:   r.nodeContextComponents(),
		Config:    session.SessionConfig{MaxLoops: r.limits.PlanNodeMaxLoops},
		Telemetry: r.hook,
		ModelName: r.model,
	}
}

// nodeSessionID 派生节点会话 ID（判据在 node 域：以系统提示为种子的稳定 hash）。
func (r *Runtime) nodeSessionID(systemPrompt string) string {
	return seenode.NodeSessionID(systemPrompt)
}

// releaseNodeWorktree 在节点结束时从注册表移除（成功路径已清理；失败路径
// 保留现场）。
func (r *Runtime) releaseNodeWorktree(nodeID string) {
	if r == nil || r.worktreeMgr == nil {
		return
	}
	r.worktreeMgr.Release(nodeID)
}
