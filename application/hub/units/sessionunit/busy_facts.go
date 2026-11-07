package sessionunit

import (
	"context"
	"fmt"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 **busy 事实的落盘与重建**（原 server/busy_restore.go，wi-p4-busy-durable）。
//
// 问题（P3 实报）：五条"不可淘汰"理由里有两条**只活在内存**——
//   - `awaiting_approval`：来自 host.approval.open，broker 在宿主进程里，板侧
//     记账在内存。hub/宿主一重启，那笔还在等人的审批就从板上消失，LRU 于是把
//     一个其实还在等答复的会话当空闲淘汰掉（决策点连同宿主一起收掉）。
//   - `background_jobs`：只有 10s 一次的心跳快照一条上报口，**短于一个心跳周期的
//     作业在控制板上完全看不见**。
//
// 落点（与 wi-p3-reindex 同一口径：**盘是真相，记账是派生**）：sessiond 把审批与
// 作业事实写进会话自己的事件库，hub 只通过只读 EventHistory 兼容旧数据。
// 冷启动时按 `contract/hub.OpenBusyFacts` 把"未结案"的那些折回来。
//
// 另外三条不落盘，理由写在这里而不是留给下一个人猜：
//   - `turn_active`：没有结局的回合由**崩溃接管**补 interrupted 结案（OpenTurns）；
//     把它当 busy 重建会让一个死回合永远钉住会话，那是把"上一任没跑完"读成"正在跑"。
//   - `subsession_alive`：子会话是那一任宿主的**进程**。宿主没了，它就没有"在跑"
//     这回事；重启后重建一条 subsession_alive 是纯粹的谎话（比对不存在的进程）。
//   - `user_pinned`：它是**人的决定**，写在索引行上（本来就要跨重启保留），不是运行事实。

// BusyRestoreReport is owned by the application/hub port and implemented here.
type BusyRestoreReport = apphub.BusyRestoreReport

// Report 返回最近一次冷启动 busy 重建的读数。
func (r *Residency) Report() BusyRestoreReport {
	if r == nil {
		return BusyRestoreReport{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.restore.Clone()
}

// Restore 从盘上把"未结案的 busy 事实"重建进内存记账。
//
// 纪律：
//   - 单条会话读不出来 → 记一条失败并继续（一块看得见盘却起不来的板子更糟）；
//   - 只加、不覆盖：重建发生在装配期（还没有任何宿主连上来），不存在与实时记账
//     抢同一格的可能；真要说先后，实时事件永远在重建之后。
//
// 调用点必须是"开始收帧之前"（server.New 里就这么调），否则第一条 board.state
// 会看到"这个会话闲着"——而它其实还在等一笔审批。
func (r *Residency) Restore(ctx context.Context) {
	report := BusyRestoreReport{Ran: true, At: r.now().UTC()}
	if r.opts.EventHistory == nil {
		// 没有事件库 = 没有可重建的盘面。这不是"重建失败"，是"这块板没有真相来源"；
		// board.state 的 `journal:false` 就是在说这句话。
		r.storeRestore(report)
		return
	}
	report.Journal = true
	if r.opts.Index == nil {
		report.Failures = append(report.Failures, "读索引失败（索引未装配，无从知道要重建哪些会话）")
		r.storeRestore(report)
		return
	}
	entries, err := r.opts.Index.List(ctx)
	if err != nil {
		report.Failures = append(report.Failures, fmt.Sprintf("读索引失败（无从知道要重建哪些会话）：%v", err))
		r.storeRestore(report)
		return
	}
	for _, entry := range entries {
		events, tailErr := r.opts.EventHistory.Tail(ctx, entry.SessionID)
		if tailErr != nil {
			report.Failures = append(report.Failures,
				fmt.Sprintf("会话 %s 的时间线读不出来（那一格的 busy 事实没能重建）：%v", entry.SessionID, tailErr))
			continue
		}
		report.Sessions++
		facts := contracthub.OpenBusyFacts(events)
		if facts.Empty() {
			continue
		}
		r.mu.Lock()
		for _, decisionID := range facts.Approvals {
			r.setDurableLocked(entry.SessionID, contracthub.BusyReasonAwaitingApproval, decisionID, true)
			report.Approvals++
		}
		for _, handle := range facts.Jobs {
			r.setDurableLocked(entry.SessionID, contracthub.BusyReasonBackgroundJobs, handle, true)
			report.Jobs++
		}
		r.mu.Unlock()
		// 待批卡的**可读投影**也要一起重建：只恢复 busy 位的话，重启后
		// `session.snapshot.interaction` 是空的——板子说"有一笔审批在等人"，
		// 却拿不出问题和选项，人和驱动都无从下手。
		//
		// 顺序：先 busy 记账、再投影。两者不在同一把锁里（投影自己的锁在
		// NotePrompt 里），而重建发生在装配期（还没有宿主连上来），
		// 不存在与实时上报抢同一格。
		for _, prompt := range facts.Prompts {
			view := prompt.Interaction
			r.NotePrompt(entry.SessionID, prompt.DecisionID, &view)
			report.Prompts++
		}
		if !facts.Empty() {
			r.logf("busy 重建：session=%s approvals=%v jobs=%v prompts=%d（盘面未结案事实）",
				entry.SessionID, facts.Approvals, facts.Jobs, len(facts.Prompts))
		}
	}
	r.storeRestore(report)
	if report.Approvals > 0 || report.Jobs > 0 || len(report.Failures) > 0 {
		r.logf("busy 重建完成：扫 %d 条时间线，审批 %d 笔（其中 %d 笔带投影）、作业 %d 个，失败 %d 条",
			report.Sessions, report.Approvals, report.Prompts, report.Jobs, len(report.Failures))
	}
}

// storeRestore 落一次重建读数（board.state / 判据读它）。
func (r *Residency) storeRestore(report BusyRestoreReport) {
	r.mu.Lock()
	r.restore = report
	r.mu.Unlock()
}
