package model

// 本文件：交互（Interaction）形状——待批审批卡 / 视图单格交互的载荷。
//
// 为什么单独成文件：state.go 承载的是**会话快照的字段归属**（谁属于会话、谁属于
// 进程），交互形状是另一件事（"人现在要不要拍板"）。它本来挤在快照字段表中间，
// 每次给卡片加一个字段都要推高 state.go 的行数预算（contract/architecture_test.go
// 的 oversizedFileBudget：「要长大先拆」）。这一轮 H1 要给卡片加 DiffPaths，就先把
// 整类搬出来，而不是继续在超预算的文件里加行。
//
// 只搬不改：字段、注释、JSON 键与 state.go 里那份逐字一致（类型身份不变，包内引用
// 无需改动）。

import (
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

type Interaction struct {
	ID string `json:"id"`
	// SessionID 是审批类交互的会话级归属（波 4：awaiting_approval/待批
	// 列表按 sid 分格；session/account/plan_retry 等视图单格交互不填）。
	SessionID string `json:"session_id,omitempty"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Question  string `json:"question,omitempty"`
	Risk      string `json:"risk,omitempty"`
	ToolName  string `json:"tool_name,omitempty"`
	Preview   string `json:"preview,omitempty"`
	// DiffPaths 是这张审批卡可**直接看 diff** 的候选路径（工作区相对）。卡片本身
	// 不带补丁：frontend 按这些路径走只读 diff 通道（Bridge.WorkspaceDiff）按需
	// 拉取——HITL 证据面 H1 的判据是"不用先同意再去看文件"，而不是"把 diff 塞进
	// 快照"（快照是会话作用域的可重放状态，补丁是会变的大正文）。
	DiffPaths []string            `json:"diff_paths,omitempty"`
	Options   []InteractionOption `json:"options"`
	OpenedAt  time.Time           `json:"opened_at"`
	Timeout   time.Duration       `json:"timeout,omitempty"`
	// Proposal is the ten-field HITL proposal captured when the card was opened.
	Proposal *Proposal `json:"proposal,omitempty"`
	// Execution 是进程类调用的**计划执行面**摘要（2026-11-20 沙箱改造 M5）：
	// 档位/provider/网络策略/policy_hash——"批准的组合"从此可见。nil = 非进程类
	// 或老数据（读面不渲染，不补默认值）。
	Execution *dto.ExecutionSummary `json:"execution,omitempty"`
}
type InteractionOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Style       string `json:"style,omitempty"`
}
