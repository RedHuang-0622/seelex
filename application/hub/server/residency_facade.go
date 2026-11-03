package server

import (
	"github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// residency_facade.go —— 驻留事实（sessionunit）在传输层这一侧的**窄面**。
//
// 背景：W3 的 units 分包把 `busy_restore.go` 与 `lru*.go` 的驻留部分搬到了
// `application/hub/units/sessionunit`（board-migration-plan.md §2.2）。判据、状态与
// 锁都在那个 unit 里，生产调用点一律直连 `s.residency.X(...)`。
//
// 本文件只保留 5 个**一条语句、零判据**的方法，理由只有一条：它们已经是既有判据
// （`server` 包内测试）直接调用的名字（`busy_durable_test.go` / `read_rpc_test.go` /
// `subsession_test.go` / `subsession_progress_test.go`）。改这些名字要动测试，而
// 「搬家前后行为不变」的口径里包含"既存判据一字不改"。
//
// 纪律（与 boot/mono_*_adapter.go 的 D20 同一条）：**谁在这 5 个方法体里加第一个
// `if`，谁就把判据复制成了第二份**——判据属于 sessionunit，这里只许转发。

// noteApproval 转给 sessionunit：打开/关闭一个审批决策点（含 durable 记账）。
func (s *Server) noteApproval(sessionID, decisionID string, open bool) {
	s.residency.NoteApproval(sessionID, decisionID, open)
}

// noteInteractionPrompt 转给 sessionunit：记下一个待决项的线上投影。
func (s *Server) noteInteractionPrompt(sessionID, decisionID string, view *contracthub.InteractionView) {
	s.residency.NotePrompt(sessionID, decisionID, view)
}

// busyReasonsOf 转给 sessionunit：汇总某会话当前的"不可淘汰"理由。
func (s *Server) busyReasonsOf(sessionID string, entry contracthub.SessionEntry) []contracthub.BusyReason {
	return s.residency.Reasons(sessionID, entry)
}

// DurableBusyKeys 转给 sessionunit：某会话某个理由下"从盘面重建的身份"。
func (s *Server) DurableBusyKeys(sessionID string, reason contracthub.BusyReason) []string {
	return s.residency.DurableKeys(sessionID, reason)
}

// BusyRestore 转给 sessionunit：最近一次冷启动 busy 重建的读数。
//
// 它是**读面**，不只是判据兼容面：`board.state.busy_restore` 与启动壳的
// `boot/busy_restore_journal_test.go` 都从这里取"这次重启把几笔未结案审批捡回来了"。
func (s *Server) BusyRestore() sessionunit.BusyRestoreReport {
	return s.residency.Report()
}
