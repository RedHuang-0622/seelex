package assemble

import (
	"context"
	"fmt"
	"strings"
	"time"

	frameworkevent "github.com/RedHuang-0622/Seele/event"
	"github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/Seele/workplan/codec"
	frameworknode "github.com/RedHuang-0622/Seele/workplan/core/node"

	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/provider"
	"github.com/RedHuang-0622/seelex/backend/engine/obs"
	"github.com/RedHuang-0622/seelex/backend/tool/fork"
	seenode "github.com/RedHuang-0622/seelex/backend/tool/node"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/model"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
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

// ErrWorktreeNotPermitted 是"设置未开启却出现 worktree 入参"的显式结论（唯一判据在 fork 域）。
var ErrSubagentWorktreeNotPermitted = fork.ErrWorktreeNotPermitted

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

// currentSubagentPolicy 返回执行 ctx 所属会话的策略；未建槽时回退默认槽。
func (r *Runtime) currentSubagentPolicy(ctx context.Context) dto.SubagentPolicy {
	if r == nil {
		return dto.SubagentPolicy{}
	}
	r.subagentPolicyMu.RLock()
	policy := r.subagentPolicy
	if sessionID := seetelemetry.SessionIDFromContext(ctx); sessionID != "" {
		if sessionPolicy, ok := r.subagentPolicyBySID[sessionID]; ok {
			policy = sessionPolicy
		}
	}
	r.subagentPolicyMu.RUnlock()
	// 可选路由限制只做更窄的 min：默认不启用时策略原样；启用时同时收窄
	// “未设上限”（0）与更大的人工策略，绝不反向放大。
	route := r.limits.Concurrency.Subagent
	if route.Enabled && route.Max > 0 &&
		(policy.MaxForkConcurrency <= 0 || policy.MaxForkConcurrency > route.Max) {
		policy.MaxForkConcurrency = route.Max
	}
	return policy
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

// forkDeps 把 Runtime 能力面注入 fork 域（Deps 全部为闭包，域内不依赖根包）。
func (r *Runtime) forkDeps() fork.Deps {
	return fork.Deps{
		CurrentSubagentPolicy:    r.currentSubagentPolicy,
		RunSubagent:              r.runForkSubagent,
		TaskResolveByKeyFor:      r.ResolveTaskByKeyFor,
		TaskAddFor:               r.TaskAddFor,
		TaskSetStatusFor:         r.TaskSetStatusFor,
		TaskAttachParticipant:    r.TaskAttachParticipant,
		SubagentTreeRegisterFork: r.subagentTree.RegisterFork,
		SubagentTreeSummaryFor:   r.subagentTree.SummaryFor,
		ForkTimeoutSec:           r.limits.ForkTimeoutSec,
		PlanNodeMaxLoops:         r.limits.PlanNodeMaxLoops,
		LoopLimitCeiling:         r.limits.InputLoopLimit,
		Jobs:                     r.subagentJobs(),
		SubagentWorktreeEnabled:  r.subagentWorktreeEnabled(),
	}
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

// subagentJobsAdapter 把作业域暴露给 fork 域的 SubagentJobs 端口。
type subagentJobsAdapter struct{ runtime *Runtime }

// Add 登记一条子代理作业并挂取消口。
func (a subagentJobsAdapter) Add(spec fork.SubagentJobSpec, cancel context.CancelFunc) (string, error) {
	router := a.router()
	if router == nil {
		return "", fmt.Errorf("子代理作业面不可用（工具路由未装配）；子代理派发只走作业面，不退化成阻塞调用")
	}
	handle, err := router.AddSubagentJob(toolreg.JobSpec{
		Kind:      toolreg.JobKindSubagent,
		SessionID: spec.SessionID,
		Command:   spec.Goal,
		Title:     "子代理 " + spec.ID + ": " + spec.Goal,
	}, cancel)
	if err != nil {
		return "", err
	}
	a.runtime.rememberSubagentJob(handle, spec.ID)
	return handle, nil
}

// Note 追加子代理的已产出内容（kill 后仍可 fetch）。
func (a subagentJobsAdapter) Note(handle, text string) {
	if router := a.router(); router != nil {
		_ = router.NoteJob(handle, text)
	}
}

// Complete 合成终态（运行体系被动 done）。
func (a subagentJobsAdapter) Complete(handle string, state dto.AsyncState) {
	if router := a.router(); router != nil {
		router.CompleteJob(handle, state)
	}
}

// router 延迟解析工具路由：fork 域在 NewRuntime 构造期就拿到这个端口（那时
// 工具路由还没装配），必须在调用时现取。
func (a subagentJobsAdapter) router() *toolreg.Router {
	if a.runtime == nil {
		return nil
	}
	return a.runtime.scopedTools
}

// subagentJobs 返回子代理作业端口（延迟解析）。
func (r *Runtime) subagentJobs() fork.SubagentJobs {
	if r == nil {
		return nil
	}
	return subagentJobsAdapter{runtime: r}
}

// rememberSubagentJob 记下"作业句柄 → 子代理 id"。
//
// 这张表服务于**销项即回收**（P2）：`job_close` 只给句柄与标题，而节点记录的
// 存储键是 id；从标题里去猜 id 是脆的（id 与 goal 都允许含冒号），所以在登记那一刻钉死。
func (r *Runtime) rememberSubagentJob(handle, id string) {
	handle, id = strings.TrimSpace(handle), strings.TrimSpace(id)
	if r == nil || handle == "" || id == "" {
		return
	}
	r.subagentJobMu.Lock()
	if r.subagentJobIDs == nil {
		r.subagentJobIDs = map[string]string{}
	}
	r.subagentJobIDs[handle] = id
	r.subagentJobMu.Unlock()
}

// forgetSubagentJob 取走并忘掉某句柄对应的子代理 id（销项那一刻调用一次）。
func (r *Runtime) forgetSubagentJob(handle string) string {
	handle = strings.TrimSpace(handle)
	if r == nil || handle == "" {
		return ""
	}
	r.subagentJobMu.Lock()
	id := r.subagentJobIDs[handle]
	delete(r.subagentJobIDs, handle)
	r.subagentJobMu.Unlock()
	return id
}

// archiveSubagentRecord 把一条子代理记录**归档**（`Closed=true`），而不是删除。
//
// 生命周期纪律（本文件 1.1 缺陷修复）：收口（done/failed）≠ 销项。
//   - 收口只表示"这一轮活干完了"，记录与正文必须保留，用户随时能追问；
//   - 销项（close）才把记录标成只读归档，但**仍在盘上**——删掉索引就再也找不到正文，
//     这正是历史缺陷（done 即删档）的成因。
//
// 归档幂等：记录不存在（可能已被会话清理兜底带走）不算错；已归档直接返回。
func (r *Runtime) archiveSubagentRecord(id string) error {
	id = strings.TrimSpace(id)
	if r == nil || r.nodeSessionStore == nil || id == "" {
		return nil
	}
	mainID := strings.TrimSpace(r.MainSessionID())
	if mainID == "" {
		return nil
	}
	projectID := r.sessionProjectIDFor(mainID)
	if projectID == "" {
		projectID = r.nodeSessionStore.ProjectID()
	}
	record, err := r.nodeSessionStore.Load(projectID, mainID, id)
	if err != nil {
		// 记录已被会话清理带走：归档是幂等的，删不到不等于失败。
		return nil
	}
	if record.Closed {
		return nil
	}
	record.Closed = true
	record.UpdatedAt = time.Now()
	if err := r.nodeSessionStore.Save(projectID, mainID, record); err != nil {
		return err
	}
	return nil
}

// onSubagentJobRetired 是作业销项钩子的落点：**只摘内存登记，不删记录**。
//
// 历史实现（P2「销项即回收」）在这里 Delete 记录，导致 `op=done` 之后子代理记忆
// 不可达（本轮实测：`bs-1` 销项后 roster 为空）。按生命周期纪律，收口不删档；
// 真正归档只发生在显式 close（见 archiveSubagentRecord）。
func (r *Runtime) onSubagentJobRetired(handle string) {
	if r == nil {
		return
	}
	// 句柄→id 这张内存表只服务销项；销项之后句柄不再可用，摘掉即可。
	r.forgetSubagentJob(handle)
}

// forkSubagentsHandler 是 subagents_dispatch 的执行入口（委托 fork.Tool.Handle）。
func (r *Runtime) forkSubagentsHandler(ctx context.Context, argsJSON string) (string, error) {
	if r == nil || r.forkTool == nil {
		return "", fmt.Errorf("%s: fork tool is not configured", SubagentsDispatchToolName)
	}
	sessionID := seetelemetry.SessionIDFromContext(ctx)
	r.ForkBegin(sessionID)
	defer r.ForkEnd(sessionID)
	return r.forkTool.Handle(ctx, argsJSON)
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
