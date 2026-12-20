package hubapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// hub_dot_dispatch.go —— 任务派发 KV 账本的板侧端口实现（v30 M3，裁决 8/11/13/14，
// docs/arch/dots-v2-session-centric-im.md §1.4 伪代码 5/5b/5c/6）。
//
// 分工：账本不变式在 store/dot/dispatch_kv.go（追加账本 + 折叠表 + 磁盘反向索引）；
// 本文件做四件事：
//  1. 翻译：application 窄口 ↔ store 账本 + dto 看板投影（dispatchViewOf 唯一翻译点）；
//  2. S14 管辖权：target ≠ caller → cannot_read_other_dot_tasks（知人必问）；
//  3. 裁决 14 的人类锚点校验：VerifyHumanMessageExists——K 会话事件流里
//     provider 语义 user 行（ProviderRoleForEvent 唯一判据）且 message id 命中；
//  4. S13/S21 结算：磁盘反向索引定位订阅看板 → 终态回写（含权限墙分类）→
//     广播载荷。
//
// 刻意不在本文件做（伪代码 376-381 的"结算立即唤醒管家"）：管家经 dot_task_board
// 的 unread 面消费交付（S13 验收口径），立即唤醒留给真实使用暴露需求后再接
// DeliverOrQueueSystemCallback——先不造第二个投递形状。

// dispatchViewOf 是账本行 → 看板投影的唯一翻译点（聚合态与未读数判据都在
// store/dot，不在这里复算）。
func dispatchViewOf(rec storedot.TaskDispatch) dto.TaskDispatchKVView {
	workers := make([]dto.WorkerAssignmentView, 0, len(rec.Workers))
	for _, worker := range rec.Workers {
		workers = append(workers, dto.WorkerAssignmentView{
			WorkerSessionID:   worker.WorkerSessionID,
			RoleID:            worker.RoleID,
			Plugin:            worker.Plugin,
			TargetWorkspaceID: worker.TargetWorkspaceID,
			WorktreePath:      worker.WorktreePath,
			Status:            worker.Status,
			DeliveryReadState: worker.DeliveryReadState,
			OutputRef:         worker.OutputRef,
		})
	}
	return dto.TaskDispatchKVView{
		DispatchID:         rec.DispatchID,
		OwnerDotID:         rec.OwnerDotID,
		KeySessionID:       rec.Key.SessionID,
		KeyMessageID:       rec.Key.MessageID,
		KeyEventSeq:        rec.Key.EventSeq,
		InstructionSummary: rec.InstructionSummary,
		Workers:            workers,
		AggregateState:     storedot.DeriveAggregateState(rec),
		BoardReadState:     rec.BoardReadState,
		UnreadCount:        storedot.UnreadCount(rec),
	}
}

// dispatchEventReader 是人类锚点校验的 K 会话事件流窄端口（生产 = 根 store
// Router 结构满足；测试用桩）。boot 侧只认这个最小面，不持整台 Router。
type dispatchEventReader interface {
	LoadEventTailWorkspace(projectID, sessionID string, tokenBudget, maxUnits int) ([]store.Event, error)
	LoadEventTail(sessionID string, tokenBudget, maxUnits int) ([]store.Event, error)
}

// hubDispatchPort 实现两个板侧窄口：账本写读面 + Worker 终态回写面。
type hubDispatchPort struct {
	store    *storedot.Store
	events   dispatchEventReader // 人类锚点校验的 K 会话事件流读面（只读）
	dataRoot string
}

func newHubDispatchPort(dataRoot string, events dispatchEventReader) *hubDispatchPort {
	return &hubDispatchPort{store: storedot.New(), events: events, dataRoot: dataRoot}
}

var (
	_ apphub.DispatchBoardManager   = (*hubDispatchPort)(nil)
	_ apphub.DispatchSettlementSink = (*hubDispatchPort)(nil)
)

// Create 落一条派发记录（派发即订阅：账本落盘后 Worker 终态自动双路广播）。
func (p *hubDispatchPort) Create(ctx context.Context, input apphub.DispatchCreateInput) (dto.TaskDispatchKVView, error) {
	if len(input.Workers) != len(input.WorkerSessionIDs) {
		return dto.TaskDispatchKVView{}, errors.New("hub: worker 规格与会话号数量不一致（server 侧派号错位）")
	}
	workers := make([]storedot.WorkerAssignment, 0, len(input.Workers))
	for i, spec := range input.Workers {
		workers = append(workers, storedot.WorkerAssignment{
			WorkerSessionID:   input.WorkerSessionIDs[i],
			RoleID:            spec.RoleID,
			Plugin:            spec.Plugin,
			TargetWorkspaceID: spec.TargetWorkspaceID,
			Status:            storedot.WorkerRunning,
			DeliveryReadState: storedot.ReadStateNone,
		})
	}
	rec := storedot.TaskDispatch{
		OwnerDotID:         input.OwnerDotID,
		Key:                storedot.DispatchKey{SessionID: input.KeySessionID, MessageID: input.KeyMessageID, EventSeq: input.KeyEventSeq},
		InstructionSummary: input.InstructionSummary,
		Workers:            workers,
		BoardReadState:     storedot.ReadStateNone,
	}
	if strings.TrimSpace(rec.DispatchID) == "" {
		rec.DispatchID = storedot.NewDispatchID() // 派发号在端口侧定死：回读与回执共用同一身份
	}
	if err := p.store.AppendDispatch(p.dataRoot, rec); err != nil {
		return dto.TaskDispatchKVView{}, err
	}
	// 回读：派发号等 normalize 期补齐的字段以账本为准（不能拿入参投影充数）。
	if fresh, ok, getErr := p.store.Dispatch(p.dataRoot, rec.OwnerDotID, rec.DispatchID); getErr == nil && ok {
		rec = fresh
	}
	return dispatchViewOf(rec), nil
}

// WorkerBindingOf 按 Worker 会话单次反查派工账本里的生效角色（Agent Profile id）与
// 生效插件名（旧账本缺 plugin 读成 default）。账本反向索引是磁盘事实，hub 重启后
// 仍能按原角色/插件拉起 Worker。
func (p *hubDispatchPort) WorkerBindingOf(_ context.Context, workerSessionID string) (string, string, bool, error) {
	workerSessionID = strings.TrimSpace(workerSessionID)
	if workerSessionID == "" {
		return "", "", false, nil
	}
	lookup, ok, err := p.store.FindDispatchByWorker(p.dataRoot, workerSessionID)
	if err != nil {
		return "", "", false, err
	}
	if !ok {
		return "", "", false, nil
	}
	return strings.TrimSpace(lookup.Worker.RoleID), dto.EffectiveWorkerPlugin(lookup.Worker.Plugin), true, nil
}

// List 是 S14 的看板读面：同 Dot 跨窗口共享直读；跨 Dot 直读结构性拒绝。
func (p *hubDispatchPort) List(ctx context.Context, dotID, targetDotID string, markRead bool) ([]dto.TaskDispatchKVView, error) {
	dotID = strings.TrimSpace(dotID)
	if target := strings.TrimSpace(targetDotID); target != "" && target != dotID {
		return nil, fmt.Errorf("%s（不能直接读取其它 Dot 的任务看板；请在共享群聊中 @%s 或调用 dot_summon 发起会话向对方询问）",
			contracthub.DotChatRefusalCannotReadOtherDotTasks, target)
	}
	records, err := p.store.ListDispatches(p.dataRoot, dotID)
	if err != nil {
		return nil, err
	}
	views := make([]dto.TaskDispatchKVView, 0, len(records))
	for _, rec := range records {
		if markRead && storedot.UnreadCount(rec) > 0 {
			if err := p.store.MarkDispatchRead(p.dataRoot, dotID, rec.DispatchID); err != nil {
				return nil, err
			}
			if fresh, ok, getErr := p.store.Dispatch(p.dataRoot, dotID, rec.DispatchID); getErr == nil && ok {
				rec = fresh
			}
		}
		views = append(views, dispatchViewOf(rec))
	}
	return views, nil
}

// BeginCancel 是级联刹停的账本落点（S22）：先落 cancelled + read（防完工竞态
// 误发通知），返回刹停前的在途 Worker 快照（server 据此逐个 turn.off + 回收现场）。
func (p *hubDispatchPort) BeginCancel(ctx context.Context, actorDotID, dispatchID string) ([]dto.WorkerAssignmentView, bool, error) {
	rec, ok, err := p.store.Dispatch(p.dataRoot, strings.TrimSpace(actorDotID), strings.TrimSpace(dispatchID))
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, fmt.Errorf("dot %q 名下没有派发 %q（不是你的单）", actorDotID, dispatchID)
	}
	if rec.Cancelled {
		return nil, true, nil
	}
	active, err := p.store.MarkDispatchCancelledAndRead(p.dataRoot, actorDotID, dispatchID)
	if err != nil {
		return nil, false, err
	}
	views := make([]dto.WorkerAssignmentView, 0, len(active))
	for _, worker := range active {
		views = append(views, dto.WorkerAssignmentView{
			WorkerSessionID: worker.WorkerSessionID, Plugin: worker.Plugin,
			WorktreePath: worker.WorktreePath, Status: worker.Status,
		})
	}
	return views, false, nil
}

// Resume 是提权续跑的板侧判据（裁决 14/S23）：归属 + blocked_permission 前置态 +
// 真实人类确认锚点三关全过才置回 running。
func (p *hubDispatchPort) Resume(ctx context.Context, actorDotID, workerSessionID, consentMessageID, mandateUpgrade string) (dto.TaskDispatchKVView, error) {
	lookup, ok, err := p.store.FindDispatchByWorker(p.dataRoot, workerSessionID)
	if err != nil {
		return dto.TaskDispatchKVView{}, err
	}
	if !ok {
		return dto.TaskDispatchKVView{}, fmt.Errorf("worker %q 不在任何派发单里（无法续跑）", workerSessionID)
	}
	if lookup.Dispatch.OwnerDotID != strings.TrimSpace(actorDotID) {
		return dto.TaskDispatchKVView{}, fmt.Errorf("%s：派发 %q 归 %q 所有，%q 无权续跑",
			apphub.ChatRefusalNotInJurisdiction, lookup.Dispatch.DispatchID, lookup.Dispatch.OwnerDotID, actorDotID)
	}
	if lookup.Worker.Status != storedot.WorkerBlockedPermission {
		return dto.TaskDispatchKVView{}, fmt.Errorf("worker %q 不在 blocked_permission 态（%s），不能提权续跑",
			workerSessionID, lookup.Worker.Status)
	}
	if !p.verifyHumanMessageExists(lookup.Dispatch.Key.SessionID, consentMessageID) {
		return dto.TaskDispatchKVView{}, fmt.Errorf("%s：锚点 %q 不是会话 %q 里一条真实的人类消息（模型自批不算数）",
			contracthub.DotChatRefusalMissingHumanConsentAnchor, consentMessageID, lookup.Dispatch.Key.SessionID)
	}
	if err := p.store.MarkWorkerResumed(p.dataRoot, lookup.Dispatch.OwnerDotID, lookup.Dispatch.DispatchID, workerSessionID); err != nil {
		return dto.TaskDispatchKVView{}, err
	}
	lookup.Worker.Status = storedot.WorkerRunning
	return dispatchViewOf(lookup.Dispatch), nil
}

// verifyHumanMessageExists 是裁决 14 的锚点校验唯一判据：K 会话事件流里存在一行
// provider 语义 user（store.ProviderRoleForEvent 唯一判据——内部材料不算人类）
// 且 MessageID 或 ClientMsgIDs 命中。
func (p *hubDispatchPort) verifyHumanMessageExists(sessionID, messageID string) bool {
	if p.events == nil {
		return false
	}
	sessionID, messageID = strings.TrimSpace(sessionID), strings.TrimSpace(messageID)
	if sessionID == "" || messageID == "" {
		return false
	}
	events, err := p.events.LoadEventTailWorkspace(
		storeroot.ChatSessionProject(sessionID), sessionID, math.MaxInt, math.MaxInt)
	if err != nil {
		events, err = p.events.LoadEventTail(sessionID, math.MaxInt, math.MaxInt)
		if err != nil {
			return false
		}
	}
	for _, event := range events {
		if store.ProviderRoleForEvent(event) != "user" {
			continue
		}
		if event.MessageID == messageID {
			return true
		}
		for _, id := range event.ClientMsgIDs {
			if id == messageID {
				return true
			}
		}
	}
	return false
}

// MarkSpawnFailed 把 spawn 失败的 Worker 诚实落账 interrupted（从未跑起来：
// running → interrupted + unread；同单其余 Worker 不受影响）。
func (p *hubDispatchPort) MarkSpawnFailed(ctx context.Context, ownerDotID, dispatchID, workerSessionID, detail string) error {
	return p.store.SetWorkerTerminal(p.dataRoot, ownerDotID, dispatchID, workerSessionID,
		storedot.WorkerInterrupted, "派发失败（未启动）："+detail, "")
}

// DiscardWorkerWorktree 回收未合并现场（S22）。幂等判据复用 worktree 模块的
// 「git 认不认这份登记」（释放幂等的唯一实现）；worktree 未登记不是错误。
func (p *hubDispatchPort) DiscardWorkerWorktree(ctx context.Context, worktreePath string) error {
	worktreePath = strings.TrimSpace(worktreePath)
	if worktreePath == "" {
		return nil
	}
	root, err := gitRootFromWorktreePath(worktreePath)
	if err != nil {
		return fmt.Errorf("定位 %q 的主仓库失败: %w", worktreePath, err)
	}
	return worktree.CleanupWorktree(root, &worktree.NodeWorktree{Path: worktreePath})
}

// gitRootFromWorktreePath 从 worktree 目录的 .git 指针文件反解主仓库根
// （`gitdir: <main>/.git/worktrees/<name>` → <main>）。
func gitRootFromWorktreePath(worktreePath string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(worktreePath, ".git"))
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(raw))
	const prefix = "gitdir:"
	if !strings.HasPrefix(line, prefix) {
		return "", fmt.Errorf(".git 指针格式不可识别: %q", line)
	}
	gitdir := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	marker := string(filepath.Separator) + ".git" + string(filepath.Separator) + "worktrees"
	if index := strings.LastIndex(gitdir, marker); index > 0 {
		return gitdir[:index], nil
	}
	return "", fmt.Errorf("gitdir %q 不是 worktree 登记形状", gitdir)
}

// OnWorkerTurnTerminal 是 S13 的结算入口：磁盘反向索引定位订阅看板 → 终态回写 →
// 广播载荷。不是派发 Worker / 已终态（幂等重放）→ 零影响返回 nil。
// 终态分类唯一判据：turn.failed → failed；turn.interrupted → interrupted；
// turn.completed → 本批工具事实里命中 strict 权限墙回执 → blocked_permission，
// 否则 done。
func (p *hubDispatchPort) OnWorkerTurnTerminal(ctx context.Context, workerSessionID, terminalKind string, events []contracthub.HostEvent) map[string]any {
	lookup, ok, err := p.store.FindDispatchByWorker(p.dataRoot, workerSessionID)
	if err != nil || !ok {
		return nil
	}
	if lookup.Dispatch.Cancelled {
		return nil // 刹停后的迟到完工回执：账本已保护，不再误发通知（S22）
	}
	if lookup.Worker.Status != storedot.WorkerRunning {
		return nil // 只有在途（running）Worker 才结算：blocked_permission 是等授权的
		// 驻留态（续跑经 MarkWorkerResumed 置回 running；刹停经 BeginCancel 落账），
		// 已终态与驻留态对终态事件重放一律零影响。
	}
	status := storedot.WorkerDone
	detail := ""
	switch terminalKind {
	case contracthub.HostEventTurnFailed:
		status = storedot.WorkerFailed
	case contracthub.HostEventTurnInterrupted:
		status = storedot.WorkerInterrupted
	default:
		if receipt := permissionWallDetail(events); receipt != "" {
			status = storedot.WorkerBlockedPermission
			detail = receipt
		}
	}
	if err := p.store.SetWorkerTerminal(p.dataRoot, lookup.Dispatch.OwnerDotID, lookup.Dispatch.DispatchID,
		workerSessionID, status, detail, ""); err != nil {
		return nil
	}
	if fresh, found, getErr := p.store.Dispatch(p.dataRoot, lookup.Dispatch.OwnerDotID, lookup.Dispatch.DispatchID); getErr == nil && found {
		lookup.Dispatch = fresh
	}
	payload := map[string]any{
		"dot_id":       lookup.Dispatch.OwnerDotID,
		"dispatch_id":  lookup.Dispatch.DispatchID,
		"worker_id":    workerSessionID,
		"status":       status,
		"read_state":   storedot.ReadStateUnread,
		"unread_count": storedot.UnreadCount(lookup.Dispatch),
		"aggregate":    storedot.DeriveAggregateState(lookup.Dispatch),
	}
	if detail != "" {
		payload["detail"] = detail
	}
	return payload
}

// permissionWallDetail 扫一批实时事件里的 strict 权限墙回执（词表唯一在
// backend/tool/registry.IsStrictDenialReceipt；payload 是不透明的宿主事件 JSON，
// 这里只做"错误文本里有没有拒绝码"的有界窥视——分类失败诚实降级为 done）。
func permissionWallDetail(events []contracthub.HostEvent) string {
	denialRegex := regexp.MustCompile(`"error"\s*:\s*"((?:[^"\\]|\\.)*)"`)
	for _, event := range events {
		for _, match := range denialRegex.FindAllStringSubmatch(string(event.Payload), -1) {
			var decoded string
			if err := json.Unmarshal([]byte(`"`+match[1]+`"`), &decoded); err != nil {
				decoded = match[1]
			}
			if registry.IsStrictDenialReceipt(decoded) {
				return decoded
			}
		}
	}
	return ""
}

// RecoverInflightDispatches 是 T-RESUME 的接线（S21/裁决 12）：hub 冷启动宽限窗
// 过后，把仍标 running 但宿主未再登记的 Worker 置 interrupted + unread。
func (p *hubDispatchPort) RecoverInflightDispatches(alive func(workerSessionID string) bool) ([]string, error) {
	return p.store.RecoverInflightDispatches(p.dataRoot, alive)
}
