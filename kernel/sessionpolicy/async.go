package switching

// async.go — 后台作业终态触发对话的**判据**：触发状态词表、幂等账的按表键前缀、
// 以及 teammate 作业表的两个窄端口读取。
//
// 未搬的部分（登记）：两条**用户行正文**（`asyncCompletionPrompt` / `teamworkCompletionPrompt`）
// 仍留在宿主——它们要用"kind → 展示词"的词表，而那张表正被另一个在途切片搬去
// `middle/view/worktable`（`worktable.PromptKind` 尚未提交）；等它落地后再搬，避免制造第二份词表。
//
// 落点沿革：2026-10-17 随 **M5-R6-async-completion** 接收者转移从
// `application/assembly/async_completion.go` 归位（plan §2.4 的 `async_completion.go` → `middle/switch/`）；
// 驱动链（全量扫描登记表、会话空闲判定、起回合）仍留在宿主——它要读会话域与视图锁。
//
// 用户口径（2026-10-01，随判据一起搬走）：后台作业（bash_bg / read_batch / subagent）落到**终态**时，
// 为它所属会话起一个回合，让主代理自己去取回结果并继续。**done 与 failed 都触发**；killed 不触发
// （那不是"作业有了结果"，是被终止）；running 不是终态。
//
// 铁律边界（docs/arch/teamwork-leader-worker-architecture.md §6.1「绝不唤醒忙会话」）：忙会话不唤醒，
// 它的回合边界本来就会从打点块看到完成行（`work_table_async.go` 的完成行回填）——两者互补。

import "github.com/RedHuang-0622/seelex/contract/dto"

// AsyncCompletionTriggers 是触发口径认的两个终态：**转调契约的词表**（`dto.AsyncState*`，字面量只有
// 那一处），这里只是给触发口径起名，不新增第二套状态机。killed / running 不触发。
func AsyncCompletionTriggers(state dto.AsyncState) bool {
	return state == dto.AsyncStateDone || state == dto.AsyncStateFailed
}
