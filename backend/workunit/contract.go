// Package workunit 提供被 `backend/tool/registry`、`backend/tool/worktree`、
// `internal/telemetry` 与 `boot/sessiondapp` 共用的工作单元契约声明：
//
//   - 持久化模式（Persistence：ephemeral / bound）；
//   - 工作单元类别标注（Kind：job / subagent）与收尾结果分类（ClassifyFinish）；
//   - 作业面窄端口（JobSubmitter / JobReader / JobController / JobSignals / Jobs）；
//   - 嵌套派发拒绝哨兵（ErrNestedSubagentForbidden）与阶段预览有界裁剪（ClipPreview）。
//
// 原先本包持有的进程内执行面生命周期宿主、跨进程派发端口与旧单元记录读面/恢复链
// 已随 B10e 下线。
package workunit

import (
	"context"

	"github.com/RedHuang-0622/Seele/jobs"
)

// Persistence describes how a subagent's session and workspace lifecycle are
// managed: ephemeral (released on finish) or bound (attached to a WorkItem).
type Persistence string

const (
	PersistenceEphemeral Persistence = "ephemeral"
	PersistenceBound     Persistence = "bound"
)

// Kind 标记一个工作单元属于哪一层（日志、审计与看板描述性标注）。
type Kind string

const (
	// KindJob 是 job 层：只有后台运行与结果回传，没有现场、没有持久会话。
	KindJob Kind = "job"
	// KindSubagent 是执行单元层：独立下级会话，临时派发用 PersistenceEphemeral，
	// 持久下级会话用 PersistenceBound。
	KindSubagent Kind = "subagent"
)

// Result 是一轮工作自身的结果（不是收尾结果）：跑完给结论，跑挂给错误。
type Result struct {
	Summary string // 有界结论
	Err     error  // 这一轮本身的失败；nil = 跑完
}

// OutcomeKind 是收尾分类的词汇表。
type OutcomeKind string

const (
	// OutcomeSettled：跑完且改动已合进去 —— 待验收。
	OutcomeSettled OutcomeKind = "settled"
	// OutcomeUncommitted：现场有未提交改动（收尾协议未执行）—— 不判死。
	OutcomeUncommitted OutcomeKind = "uncommitted"
	// OutcomeMergeBlocked：主工作区的在途改动挡住了本次合并 —— 不判死。
	OutcomeMergeBlocked OutcomeKind = "merge_blocked"
	// OutcomeFailed：判死 —— 可重派、可人工处置。
	OutcomeFailed OutcomeKind = "failed"
)

// Outcome 是一次收尾的结论：分类 + 给人看的说明（有界）。
type Outcome struct {
	Kind   OutcomeKind `json:"kind"`
	Notice string      `json:"notice,omitempty"`
}

// ── 作业面（JobFace）：一件"在飞的活"─────────────────────────────────────

// JobSubmitter 是作业面的"提交"一格：谁想跑谁提交，提交即返回句柄（不等输出）。
type JobSubmitter interface {
	// Dispatch 提交一件活：校验 + 登记 + 起执行体 + 立刻交出句柄；
	// 被去重规则合并的提交返回在跑那条的句柄。
	Dispatch(ctx context.Context, spec jobs.Spec) (jobs.Handle, error)
}

// JobReader 是作业面的"读数"三格：状态 / 增量读 / 全量读。
type JobReader interface {
	// Observe 一条在飞作业的只读读数：不推进游标、不消费输出、不销项。
	Observe(handle jobs.Handle) (jobs.Record, bool)
	// Peek 取未消费的增量，且不推进游标、不把终态作业销项。
	Peek(ctx context.Context, handle jobs.Handle, budget jobs.FetchBudget) (string, jobs.Record, error)
	// Snapshot 全量读一个作用域下在册的作业行。
	Snapshot(scope jobs.Scope) []jobs.Record
}

// JobController 是作业面的"控制"三格：取消 / 销项 / 按作用域回收。
type JobController interface {
	// Kill 终止执行体：已产出的内容保留、仍可读回。
	Kill(ctx context.Context, handle jobs.Handle) error
	// Done 销项一件已经终态的作业（幂等）。
	Done(ctx context.Context, handle jobs.Handle) error
	// Reclaim 按作用域回收：取消并销项该作用域下的全部作业。
	Reclaim(ctx context.Context, scope jobs.Scope) error
}

// JobSignals 是作业面的"变更信号"一格：派发 / 终态 / 新字节。
type JobSignals interface {
	// Events 返回变更信号口：容量 1 + latest-wins。
	Events() <-chan struct{}
}

// Jobs 是完整作业面：上面四格的合成。
type Jobs interface {
	JobSubmitter
	JobReader
	JobController
	JobSignals
}

// 编译期钉住复用：Seele 的作业管理器接口一旦与这里漂移，先红。
var _ Jobs = (jobs.Manager)(nil)
