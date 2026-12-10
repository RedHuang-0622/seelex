package assemble

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	teamdomain "github.com/RedHuang-0622/seelex/backend/multiagent/team"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/model"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
)

// computeProfileHash 为派发快照计算确定性摘要（M2 D11；若调用方已给 hash 则原样透传）。
func computeProfileHash(item dto.SubagentDispatchItem) string {
	if h := strings.TrimSpace(item.ProfileHash); h != "" {
		return h
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{
		strings.TrimSpace(item.Profile),
		strings.TrimSpace(item.ToolsPolicy),
		strings.Join(item.Plugins, ","),
	}, "|")))
	return "sha256:" + hex.EncodeToString(sum[:8])
}

// DispatchSubagentUnit 是 M2 统一的跨进程子代理执行入口（单一路径，强制走 SubsessionSpawner）：
// 未装配 spawner 时显式返回 workunit.ErrSubsessionSpawnerUnavailable，不静默回退同进程。
func (r *Runtime) DispatchSubagentUnit(ctx context.Context, item dto.SubagentDispatchItem) (string, error) {
	spawner := r.currentSubsessionSpawner()
	if spawner == nil {
		return "", workunit.ErrSubsessionSpawnerUnavailable
	}
	subID := strings.TrimSpace(item.ID)
	if subID == "" {
		return "", errors.New("subagent: dispatch item id is required")
	}
	// worktree 授权：设置未开启时出现 worktree 即显式拒绝（唯一判据在 fork 域）。
	if item.Worktree && !r.subagentWorktreeEnabled() {
		return "", ErrSubagentWorktreeNotPermitted
	}
	persistence := workunit.PersistenceEphemeral
	if item.Persistence == dto.SubagentPersistenceBound {
		persistence = workunit.PersistenceBound
	}
	profileID := strings.TrimSpace(item.Profile)
	if profileID == "" {
		profileID = "general-purpose"
	}
	profileHash := computeProfileHash(item)
	member := dto.TeamMember{
		RoleName:    profileID,
		ToolsPolicy: strings.TrimSpace(item.ToolsPolicy),
		Plugins:     append([]string(nil), item.Plugins...),
	}
	if profiles := r.currentAgentProfiles(); profiles != nil {
		resolved, err := profiles.ResolveForDispatch(profileID)
		if err != nil {
			return "", err
		}
		profileHash = resolved.PromptHash
		// 装配裁决走**唯一实现**（P4）：显式声明优先、Profile 兜底，提示词归 Profile。
		// 收成一处之后，fork 面与 team 面是同一份判据——同一个角色不会在两条路上拿到
		// 两套工具面。
		member = teamdomain.ResolveMemberAssembly(member, resolved)
	}
	// 派发期拒绝未知插件（spawn 之前）：名字不在本进程的可见性投影里，子进程只会
	// Faulted 成一个空工具面。这里显式失败，让调用方拿到"哪个角色、缺哪个插件"。
	if err := validateDispatchPlugins(r.plugins, member.RoleName, member.Plugins); err != nil {
		return "", err
	}
	parentSID := strings.TrimSpace(seetelemetry.SessionIDFromContext(ctx))
	if parentSID == "" && r != nil {
		parentSID = strings.TrimSpace(r.MainSessionID())
	}
	req := workunit.SubsessionSpawnRequest{
		ParentSessionID: parentSID,
		SubSessionID:    subID,
		Kind:            workunit.KindSubagent,
		Persistence:     persistence,
		ProfileID:       profileID,
		ProfileHash:     profileHash,
		ItemID:          strings.TrimSpace(item.ItemID),
		WorkItemID:      strings.TrimSpace(item.ItemID),
		RoleName:        member.RoleName,
		Member:          member,
		Task:            item.Goal,
		TaskTurnID:      subsessionTurnID(subID),
		// 正文落点：fork 面今天没有任何产品自有输出面（那是 teammate 的 OutputStore），
		// 于是正文超 8KiB 就只剩 sha256。这里按 subagent id 从同一个产品面分配一份，
		// 子进程收口写全文，父侧（本函数）读回来交给调用方。
		OutputPath: r.allocateSubagentOutputPath(ctx, subID),
	}
	// 真建 worktree（复用 backend/tool/worktree）：设置开启且入参要求时，把子进程的
	// 场地绑到该 worktree 的绝对路径。建不出来则保持主工作区，不伪造隔离。
	if item.Worktree {
		r.beginNodeWorktree(r.currentNodeSceneScope(subID), subID)
		if wt := r.nodeWorktreeFor(subID); wt != nil {
			req.Worktree = wt.Path
			req.WorktreeRetainDays = r.subagentWorktree.RetainDays
		}
	}
	r.ensureDispatchedSubagentNode(ctx, parentSID, subID, item.Goal, member.RoleName)
	proc, err := spawner.Spawn(ctx, req)
	if err != nil {
		r.completeDispatchedSubagent(subID, "", err)
		return "", err
	}
	r.markDispatchedSubagentRunning(subID)
	exit := waitSubsessionExit(ctx, proc)
	if exit.Err != nil {
		r.completeDispatchedSubagent(subID, "", exit.Err)
		return "", exit.Err
	}
	readback, ok := spawner.ReadbackOf(subID)
	if !ok {
		err := fmt.Errorf("%w: sub=%s", ErrSubsessionReadbackUnavailable, subID)
		r.completeDispatchedSubagent(subID, "", err)
		return "", err
	}
	if readback.ReadErr != nil {
		r.completeDispatchedSubagent(subID, "", readback.ReadErr)
		return "", readback.ReadErr
	}
	res := workerSubsessionResult{
		SubSessionID: subID,
		Status:       readback.Status,
		Summary:      readback.Summary,
		ErrorText:    readback.ErrorText,
		EndedAt:      readback.EndedAt,
		ExitCode:     exit.ExitCode,
		Backfilled:   readback.Backfilled,
	}
	if err := settleWorkerSubsessionResult(res); err != nil {
		r.completeDispatchedSubagent(subID, res.Summary, err)
		return "", err
	}
	// 正文全文在落点文件里（子进程收口时写的）；读不到才退回记录里那份预览，
	// 并把"退回了"这件事说清楚——静默给预览等于让调用方以为拿到了全文。
	out := res.Summary
	if full, ok := readSubsessionOutput(req.OutputPath); ok {
		out = full
	}
	r.completeDispatchedSubagent(subID, out, nil)
	return out, nil
}

// ensureDispatchedSubagentNode 确保跨进程派发的子代理已在 SubagentTree 中登记。
func (r *Runtime) ensureDispatchedSubagentNode(ctx context.Context, mainSessionID, subID, goal, role string) {
	if r == nil || r.subagentTree == nil {
		return
	}
	parentID := dto.MainAgentNodeID
	if scope, ok := dto.SceneScopeFromContext(ctx); ok && scope.SceneID != "" && scope.Role == model.RoleSubAgent {
		parentID = scope.SceneID
	}
	r.subagentTree.EnsureNode(mainSessionID, parentID, subID, goal, subID)
	r.subagentTree.EnsureNodeRole(subID, role)
}

// markDispatchedSubagentRunning 在子进程成功 Spawn 后把树与任务状态推进为 running。
func (r *Runtime) markDispatchedSubagentRunning(subID string) {
	if r == nil {
		return
	}
	if r.node != nil {
		r.node.MarkStarted(subID)
	}
	if r.subagentTree != nil {
		r.subagentTree.MarkRunning(subID)
	}
}

// completeDispatchedSubagent 把跨进程子代理的终态（done/failed/interrupted）收口到树与任务面。
func (r *Runtime) completeDispatchedSubagent(subID, summary string, runErr error) {
	if r == nil {
		return
	}
	if r.node != nil {
		r.node.CompleteSubagentNode(subID, summary, runErr)
		return
	}
	if r.subagentTree != nil {
		r.subagentTree.CompleteSubagentNode(subID, summary, runErr)
	}
}

// allocateSubagentOutputPath 给一条 subagent 派发分配正文落点（空 = 产品面未装配）。
//
// 复用 teammate 那套产品自有输出面（`teamwork.JobOutputs`，落 `<sessionRoot>/teamwork/jobs`），
// 键从角色名换成 subagent id：两条路同一处分配、同一处清理（`ClearJobOutputs`），
// 不新造第二套目录约定。
func (r *Runtime) allocateSubagentOutputPath(ctx context.Context, subID string) string {
	key := strings.TrimSpace(subID)
	if key == "" {
		return ""
	}
	outputs := r.teamworkJobOutputs()
	if outputs == nil {
		return ""
	}
	path, err := outputs.JobOutputPath(ctx, key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(path)
}
