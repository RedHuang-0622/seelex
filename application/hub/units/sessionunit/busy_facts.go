package sessionunit

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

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
// 落点（与 wi-p3-reindex 同一口径：**盘是真相，记账是派生**）：把这两类事实写进
// 会话自己的事件库（`framework-events.json`，append-only、崩溃尾自愈、并发追加有锁）。
// 审批由**板**在收到 host.approval.open/closed 时补写一条 approval.opened/closed；
// 作业由**宿主**在起跑/收口时经 host.append 写 job.started/finished（先落盘、再推）。
// 冷启动时按 `contract/hub.OpenBusyFacts` 把"未结案"的那些折回来。
//
// 另外三条不落盘，理由写在这里而不是留给下一个人猜：
//   - `turn_active`：没有结局的回合由**崩溃接管**补 interrupted 结案（OpenTurns）；
//     把它当 busy 重建会让一个死回合永远钉住会话，那是把"上一任没跑完"读成"正在跑"。
//   - `subsession_alive`：子会话是那一任宿主的**进程**。宿主没了，它就没有"在跑"
//     这回事；重启后重建一条 subsession_alive 是纯粹的谎话（比对不存在的进程）。
//   - `user_pinned`：它是**人的决定**，写在索引行上（本来就要跨重启保留），不是运行事实。

// BusyRestoreReport 是冷启动 busy 重建的读数（board.state 直接展示它）。
type BusyRestoreReport struct {
	// Ran 表示本进程启动时跑过一次重建（有事件库才有可重建的东西）。
	Ran bool `json:"ran"`
	// Journal 表示事件库是否装配：false = 板子只能靠内存记账，重启即失真。
	Journal bool `json:"journal"`
	// Sessions 是扫过的时间线条数。
	Sessions int `json:"sessions"`
	// Approvals / Jobs 是重建回来的**未结案**事实条数。
	Approvals int `json:"approvals"`
	Jobs      int `json:"jobs"`
	// Prompts 是其中**连可读投影一起重建出来**的审批笔数（v3 起
	// approval.opened 载荷带 interaction）。Prompts < Approvals 说明盘上有
	// 老数据：那些待批卡重启后能看见"在等人"，但渲染不出 question/options。
	Prompts int `json:"prompts"`
	// Failures 是逐会话的读失败（单条损坏不影响其余，也不阻断启动）。
	Failures []string  `json:"failures,omitempty"`
	At       time.Time `json:"at"`
}

// Clone 深拷贝报告（切片不共享）。
func (r BusyRestoreReport) Clone() BusyRestoreReport {
	clone := r
	clone.Failures = append([]string(nil), r.Failures...)
	return clone
}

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
	if r.opts.Journal == nil {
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
		events, tailErr := r.opts.Journal.Tail(ctx, entry.SessionID)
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

// AppendFact 把一条 busy 事实补写进会话事件库（先落盘；返回是否真的落了盘）。
//
// 语义：**返回 false 表示这次没有持久化**（未装配事件库或写失败），调用方必须如实
// 回执（`durable:false`），不许把"只在内存里记了一下"说成"记住了"。
// 失败不阻断当前动作：审批照旧挂起（内存记账仍然有效），但下一次重启它会丢——
// 这个差别必须让人看得见，所以回执里带 durable 位。
func (r *Residency) AppendFact(ctx context.Context, sessionID, kind string, payload any) bool {
	if r.opts.Journal == nil {
		return false
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		r.logf("busy 事实编码失败（session=%s kind=%s）：%v", sessionID, kind, err)
		return false
	}
	entries := []apphub.JournalEntry{{
		SessionID: sessionID, Kind: kind, At: r.now().UTC(), Payload: raw,
	}}
	if _, err := r.opts.Journal.Append(ctx, entries); err != nil {
		r.logf("busy 事实落盘失败（session=%s kind=%s）：%v（重启后这一格会失真）",
			sessionID, kind, err)
		return false
	}
	return true
}

// EmitApprovalFact 是审批事实的**落盘 + 推送**（wi-p5-approval-truth 缺口 ①）。
//
// 此前的形状是"只落盘、不推"：驱动侧的待批卡只能靠 `session.snapshot` 轮询，
// 人在等一个已经开着的决策点时，界面毫无变化。审批事实与 job.started 一样是
// 会话时间线上的**事实**，必须两条腿走：
//
//  1. 先落盘（`approval.opened/closed` 进事件库，重启可重建）；
//  2. 再扇出（`event` 推送给所有观察者，method=event、payload.kind=approval.opened）。
//
// 顺序不能反：只推送没落盘的话，一次崩溃就把这张卡抹掉，驱动却已经把它画在
// 人眼底下。落盘失败 → 不推（如实返回 false），调用方把 `durable:false` 报回去。
func (r *Residency) EmitApprovalFact(ctx context.Context, sessionID, kind string, payload any) bool {
	if !r.AppendFact(ctx, sessionID, kind, payload) {
		return false
	}
	if r.opts.Push == nil {
		// 没有扇出器的板子只能靠 pull：事实已落盘，读面和重启重建都还在。
		return true
	}
	body, err := json.Marshal(payload)
	if err != nil {
		r.logf("审批事实推送编码失败（session=%s kind=%s）：%v", sessionID, kind, err)
		return true
	}
	at := r.now().UTC()
	// 推送载荷与 `host.append` 完全同形（HostEvent{kind,at,payload}）：
	// 驱动侧对 approval.opened 与其它事件用同一套解析，不造第二种信封。
	wire, err := json.Marshal(contracthub.HostEvent{Kind: kind, At: at, Payload: body})
	if err != nil {
		r.logf("审批事实信封编码失败（session=%s kind=%s）：%v", sessionID, kind, err)
		return true
	}
	if _, err := r.opts.Push.Publish(ctx, apphub.Event{
		SessionID: sessionID,
		Kind:      apphub.PushKindEvent,
		At:        at,
		Payload:   wire,
	}); err != nil {
		// 落盘是真相：推不出去的观察者会经 replay / from_cursor 补齐，
		// 所以这里只记一行，不改回执（回执里的 durable 说的是盘面）。
		r.logf("审批事实推送失败（session=%s kind=%s）：%v（盘面已落，观察者下次 replay 补齐）",
			sessionID, kind, err)
	}
	return true
}
