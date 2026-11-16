package assemble

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	subagentsession "github.com/RedHuang-0622/seelex/backend/multiagent/subagent"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// 子代理会话记录的生命周期（用户约定，2026-08-24）：
//
//   - 运行期落盘：`<mainSessionID>-<subSessionID>.json` 放在主会话目录
//     `subagents/` 下（进程中断/崩溃可从最近一次记录恢复）；
//   - 结束（done/failed）收敛：最终结论（语义结果/终态）写入主会话事件库
//     （Source=seelex.subagent.result，"结论跟随 mainagent"），随后删除
//     节点自己的记录文件；详情数据面保留在内存快照，进程存活期内可读；
//   - 恢复锚点：重启后从主会话事件库重建子代理树（结论事件）与 worktable
//     认领（Assignee → subagent:<节点会话ID>），崩溃遗留节点从残留记录恢复。

// 结论事件的形状与两向投影（`ConclusionEvent` / `ConclusionsFromEvents`）在子代理域
// [`backend/multiagent/subagent/conclusion.go`](../../multiagent/subagent/README.md)（P21-14
// 归位）；本文件只剩"谁落盘、从哪读、按什么顺序"的接线。

// AttachSubSessionStore 装配子代理会话记录持久化（Router 就绪后注入）：
// 运行期落盘 + 结束时结论回传主会话 + 记录删除。幂等。
//
// 写侧装配的是**责任链**（末端 = 这个存储、链上第一环 = 子代理身份）：teammate 那一层
// 在同一条链上再加一环，因此不必另立第二条写路径（见 storeworkunit.RecordWriter）。
func (r *Runtime) AttachSubSessionStore(st *storeworkunit.SessionStore) {
	if r == nil || r.subagentSessions == nil || st == nil {
		return
	}
	r.nodeSessionStore = st
	r.unitRecordWriter = storeworkunit.NewWriter(st).With(subagentsession.SubagentUnitRecordLink)
	r.subagentSessions.Configure(r.unitRecordWriter, r.MainSessionID, func() string {
		return r.sessionProjectIDFor(r.MainSessionID())
	}, r.persistSubagentConclusion)
}

// sessionProjectIDFor 返回会话绑定的项目 ID（无绑定 = 默认项目 ""）。角色/
// 子代理记录按该稳定键落盘，不读 Router active workspace —— fork 执行期
// 可能切换 active scope，读取它会写到另一个项目。
func (r *Runtime) sessionProjectIDFor(sessionID string) string {
	if r == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	r.sessionWorkspacesMu.RLock()
	defer r.sessionWorkspacesMu.RUnlock()
	return r.sessionWorkspaces[sessionID]
}

// persistSubagentConclusion 把子代理最终结论写入主会话事件库
// （"结论跟随 mainagent"）：事件携带 agent.runtime session_id 定位，
// 与 A/B 类事实同一 store 事件库；best-effort。
func (r *Runtime) persistSubagentConclusion(mainSessionID string, record storeworkunit.Record) {
	if r == nil || mainSessionID == "" || record.NodeID == "" {
		return
	}
	r.eventPersisterMu.Lock()
	persister := r.eventPersister
	r.eventPersisterMu.Unlock()
	if persister == nil {
		return
	}
	// 事件形状（序号时间基 / done-failed 映射 / 会话定位挂主会话）由域包投影，
	// 本层只负责"交给谁落盘"与失败留痕。
	event := subagentsession.ConclusionEvent(mainSessionID, record, time.Now())
	if err := persister(context.Background(), event); err != nil {
		log.Printf("seelex: persist subagent conclusion %q: %v", record.NodeID, err)
	}
}

// RestoreSubagentAnchors 从持久化重建目标会话的恢复锚点。**按记录快照里的身份分派策略**
// （`restoreUnitRecords`，见 runtime_unit_recovery.go）：
//  1. 子代理那一层（崩溃遗留节点）：残留记录 → SubagentSessions 详情数据面 +
//     SubagentTree 树节点 + WorktreeManager worktree 现场；
//  2. teammate 那一层：残留记录 → **只有它的团队现场**（不进子代理树；会话内容是进程内
//     执行面，重启即空，由记录 + 计划回答"跑到哪"）；
//  3. 已完成节点：主会话事件库的结论事件（seelex.subagent.result）→ 重建树节点（含
//     subSessionID），application 工作表格刷新后认领回填 subagent:<节点会话ID>，不再停留 main。
//
// 本方法保持**同步**语义（workunit 回灌依赖"返回时现场已在册"）：团队现场的 git 认领
// 与残留回收都在返回前完成。视图热挂载请用 `ScheduleSubagentAnchors`——那边只同步
// 记录/结论/树，git 部分排到后台，切换不等 git。
func (r *Runtime) RestoreSubagentAnchors(sessionID string) error {
	return r.restoreSubagentAnchors(sessionID, false)
}

// ScheduleSubagentAnchors 是**视图挂载面**的恢复入口：记录、结论与子代理树同步恢复
// （它们决定工作台/树投影），团队现场认领与 Prune 排到后台（见
// WorktreeManager.ScheduleAdopt）。worktree/git 不属于上下文，不该让一次会话切换等它。
//
// 诊断开关 SEELEX_SYNC_WORKTREE_ON_ATTACH=1 把这一步强制回同步路径：只用于墙钟
// 对照（串行 vs 并行），生产默认不设。它只改"视图挂载等不等 git"，不改恢复内容。
func (r *Runtime) ScheduleSubagentAnchors(sessionID string) error {
	if os.Getenv("SEELEX_SYNC_WORKTREE_ON_ATTACH") == "1" {
		return r.RestoreSubagentAnchors(sessionID)
	}
	return r.restoreSubagentAnchors(sessionID, true)
}

func (r *Runtime) restoreSubagentAnchors(sessionID string, asyncScenes bool) error {
	if r == nil || sessionID == "" {
		return nil
	}
	router := r.HistoryRouter()
	if router == nil {
		return nil
	}
	projectID := r.sessionProjectIDFor(sessionID)
	records := []storeworkunit.Record{}
	if r.nodeSessionStore != nil {
		var err error
		records, err = r.nodeSessionStore.List(projectID, sessionID)
		if err != nil {
			return fmt.Errorf("restore subagent anchors: list node sessions: %w", err)
		}
	}
	// 按记录快照里的**身份**分派恢复策略（`runtime_unit_recovery.go`）：
	// teammate 的单元记录只恢复它的团队现场，**不是**子代理树节点（过去两种记录共用一条
	// 恢复链，于是工作表格上会长出 `subagent:<role>-<itemID> interrupted` 的假行）。
	r.restoreUnitRecords(sessionID, records)
	if r.worktreeMgr != nil {
		if asyncScenes {
			// 视图挂载：现场认领是 git 子进程（list/rev-parse/merge-base），排后台；
			// ScheduleAdopt 在排程时先登记创建窗口，Prune 不会把尚未认领的现场当孤儿。
			r.scheduleTeamworkSceneAdoption(sessionID)
		} else {
			// 团队现场（teammate / Work Item 级）**不在**子代理节点记录里（`NoteWorktree`
			// 全仓只有 `beginNodeWorktree` 一处调用点），必须从团队计划 + 绑定账本认领回来。
			// 这一步夹在 `Restore` 与 `Prune` 之间是**判据的一部分**：`Prune` 的判据是
			// "不在册 + 干净"，认领晚了现场就已经被当孤儿删掉了（见
			// worktree.WorktreeManager.Prune 与 runtime_teamwork_scene.go）。
			if adopted := r.adoptTeamworkScenes(sessionID); adopted > 0 {
				log.Printf("seelex: 认领团队现场 %d 个（来源：团队计划 + 绑定账本）", adopted)
			}
			// 现场登记之后再清残留（顺序是判据的一部分）。
			r.worktreeMgr.SchedulePrune()
		}
	}
	conclusions, err := loadSubagentConclusions(context.Background(), router, projectID, sessionID)
	if err != nil {
		return fmt.Errorf("restore subagent anchors: load conclusions: %w", err)
	}
	if r.subagentTree != nil {
		r.subagentTree.Restore(conclusions, sessionID, r.recordBelongsToCurrentMain)
	}
	return nil
}

// recordBelongsToCurrentMain 判定一条持久化子代理记录是否属于**当前活着的**
// 子代理会话，供恢复时过滤：只有"记录的主人已经不在本进程里"的记录才按崩溃
// 口径接管（running/queued → interrupted）。本进程仍在跑的节点由内存态继续
// 表达，恢复不得把它覆盖成中断。
//
// 未装配子代理会话注册表时返回 true（保持既有语义：没有内存判据时按记录恢复）。
func (r *Runtime) recordBelongsToCurrentMain(record storeworkunit.Record) bool {
	if r == nil || r.subagentSessions == nil {
		return true
	}
	_, live := r.subagentSessions.LiveOwner(record.NodeID)
	return !live
}

// loadSubagentConclusions 从主会话事件库读取子代理最终结论事件。
type frameworkEventReader interface {
	ReadFrameworkEventsWorkspace(context.Context, string, string) ([]dto.EventLogEntry, error)
}

func loadSubagentConclusions(ctx context.Context, router frameworkEventReader, projectID, sessionID string) ([]storeworkunit.Record, error) {
	entries, err := router.ReadFrameworkEventsWorkspace(ctx, projectID, sessionID)
	if err != nil {
		return nil, err
	}
	// 反向投影（含"跳过读不懂的条目"的判据）在域包：与 ConclusionEvent 是同一条契约的两向。
	return subagentsession.ConclusionsFromEvents(entries), nil
}
