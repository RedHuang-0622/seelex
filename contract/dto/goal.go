package dto

// Budget is the goal-level guardrail budget. Zero means unset/unbounded.
type Budget struct {
	MaxLoops  int `json:"max_loops,omitempty"`
	MaxTokens int `json:"max_tokens,omitempty"`
}

// ProgressKind classifies one goal progress entry.
type ProgressKind string

const (
	ProgressMilestone ProgressKind = "milestone"
	ProgressFinding   ProgressKind = "finding"
	ProgressDecision  ProgressKind = "decision"
	ProgressRisk      ProgressKind = "risk"
)

// Progress is one auditable goal update.
type Progress struct {
	At      int64        `json:"at"`
	Kind    ProgressKind `json:"kind"`
	Content string       `json:"content"`
}

// GoalRecord is the durable representation of one goal.
type GoalRecord struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Statement  string     `json:"statement"`
	Acceptance []string   `json:"acceptance,omitempty"`
	OutOfScope []string   `json:"out_of_scope,omitempty"`
	Budget     Budget     `json:"budget"`
	Status     GoalStatus `json:"status"`
	// Continuation 是**这张 goal 自己的续跑策略覆盖**（nil = 全部继承全局
	// `limits.continuation`；形状与合并规则见 goal_continuation.go）。
	//
	// 为什么挂在 record 上，而不是 config yaml 里的静态表：
	//   1. goal 是**运行时动态创建**的（会话里 begin 几次就有几个），按 `g-<n>`
	//      去 yaml 里静态索引没有意义——配置写下的那一刻，这些 goal 还不存在；
	//      静态表还得回答"goal 收口后那一行怎么清"，那是一份影子状态。
	//   2. policy 跟着 record 走，就自动跟随**存档 / 恢复 / fork**：会话存档把
	//      record 整条 JSON 落盘，恢复与 fork 复制的是同一条记录，策略不需要
	//      第二条通路去同步；写在别处就会出现"goal 搬走了、策略留在原地"。
	//   3. 覆盖是**目标的一部分语义**（"这张目标别再自己跑了"），与 budget/
	//      acceptance 同级；把它外置成配置，读代码的人就得跨两个文件才看得懂
	//      一张 goal 的行为。
	Continuation *GoalContinuationPolicy `json:"continuation,omitempty"`
	Progress     []Progress              `json:"progress,omitempty"`
	Directives   []string                `json:"tl_directives,omitempty"`
	CreatedAt    int64                   `json:"created_at"`
	UpdatedAt    int64                   `json:"updated_at"`
	FinishedAt   int64                   `json:"finished_at,omitempty"`
	Meta         map[string]string       `json:"meta,omitempty"`
}

// BeginGoalRequest is the goal_begin input.
type BeginGoalRequest struct {
	Title      string   `json:"title"`
	Statement  string   `json:"statement"`
	Acceptance []string `json:"acceptance,omitempty"`
	OutOfScope []string `json:"out_of_scope,omitempty"`
	Budget     *Budget  `json:"budget,omitempty"`
}

// UpdateGoalRequest is the goal_update input.
type UpdateGoalRequest struct {
	Title           *string      `json:"title,omitempty"`
	Statement       *string      `json:"statement,omitempty"`
	Acceptance      []string     `json:"acceptance,omitempty"`
	OutOfScope      []string     `json:"out_of_scope,omitempty"`
	ProgressKind    ProgressKind `json:"progress_kind,omitempty"`
	ProgressContent string       `json:"progress_content,omitempty"`
}

// FinishGoalRequest is the goal_finish / goal_abort input.
type FinishGoalRequest struct {
	Reason string `json:"reason,omitempty"`
	Result string `json:"result,omitempty"`
}

// GoalStatusView is the full goal_status view.
type GoalStatusView struct {
	Stack   []*GoalRecord `json:"stack"`
	Active  *GoalRecord   `json:"active,omitempty"`
	History int           `json:"history_count"`
}
