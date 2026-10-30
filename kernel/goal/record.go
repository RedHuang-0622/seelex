// Package goal 承载 Goal 域（Part I 原型）：会话粒度的 goal 对象、goal 栈
// （LIFO，默认深度 1 = 会话单例）、状态机、事件订阅与前端投影。
//
// 设计来源：docs/2026-09-07-goal-domain-techleader/{architecture,design,prototype}.md
// 本包自持全部可变状态（Controller.mu），不依赖 application/assembly 其它子包，
// 便于在既有运行链路外先行验证 goal 语义，再按 design.md §2 落位
// task_context/store/gui/seelebridge 的接线。
package goal

import (
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 域内长度上限（有界性；与 seelexctx Limits 对齐的 goal 侧护栏）。
const (
	// DefaultStackDepth 是会话默认 goal 栈深：1 = 会话单例（D2）。
	DefaultStackDepth = 1
	// MaxStackDepth 是放开嵌套时的上限（防御性护栏）。
	MaxStackDepth = 16
	// MaxStatementRunes 限制目标正文长度。
	MaxStatementRunes = 4000
	// MaxAcceptanceItems 限制完成条件条数。
	MaxAcceptanceItems = 64
	// MaxProgressItems 限制栈顶 progress 保留条数（环形，丢最旧）。
	MaxProgressItems = 32
	// MaxProgressRunes 限制单条 progress 长度。
	MaxProgressRunes = 800
	// MaxDirectives 是 GoalRecord.Directives 环形保留上限（Part II 预留）。
	MaxDirectives = 5
)

// Status 是 goal 生命周期状态（design §3.3 P0 子集 + 终态判定）。
//
// 词表只有一份，住在契约（`dto.GoalStatus`）：本包以别名保持读法，值引契约常量。
// 存档那一侧的读回（`store.GoalFrame.Status`，store 在契约之下）走本包的
// `goalStatusOfRecord`——认不得的词说认不得，不折成 active/paused。
type Status = dto.GoalStatus

const (
	StatusActive       = dto.GoalActive       // 栈顶当前目标
	StatusPaused       = dto.GoalPaused       // 栈下层被挂起（嵌套时自动）
	StatusReviewing    = dto.GoalReviewing    // 终态校验中（P2 TL gate 用）
	StatusCompleted    = dto.GoalCompleted    // finish 收口
	StatusFailed       = dto.GoalFailed       // 判不可达成（预留）
	StatusAborted      = dto.GoalAborted      // 显式放弃
	StatusWaitingHuman = dto.GoalWaitingHuman // 预算耗尽/越权，等人工
)

// StatusOfRecord 把 goal 存档里的状态词读回枚举（落盘格的唯一转换点；导出给跨包投影读方）。
//
// 认不得的词 / 空串 → `dto.GoalStatusUnknown`：**不炸、也不折成某个已知状态**。
// 随后 `Controller.Reload` 的**位置语义**修正栈顶 active / 下层 paused——那是"栈这一
// 位置该是什么态"的权威判据，而不是"读不懂就猜一个"。
func StatusOfRecord(wire string) dto.GoalStatus {
	if status, ok := dto.ParseGoalStatus(strings.TrimSpace(wire)); ok {
		return status
	}
	return dto.GoalStatusUnknown
}

// IsTerminal 报告状态是否终态（不再停留在 goal 栈上）。
func IsTerminal(status Status) bool { return status.Terminal() }

// 域错误（哨兵 + 可包装）。
var (
	ErrInvalidArgument  = errors.New("goal: 非法参数")
	ErrStackEmpty       = errors.New("goal: 无 active goal")
	ErrStackFull        = errors.New("goal: goal 栈已满（会话单例：先 finish 当前目标或显式 aborted）")
	ErrGoalNotActive    = errors.New("goal: 仅 active goal 可更新")
	ErrStoreUnavailable = errors.New("goal: 存储不可用")
)

type Budget = dto.Budget
type ProgressKind = dto.ProgressKind

const (
	ProgressMilestone = dto.ProgressMilestone
	ProgressFinding   = dto.ProgressFinding
	ProgressDecision  = dto.ProgressDecision
	ProgressRisk      = dto.ProgressRisk
)

var validProgressKinds = map[ProgressKind]bool{
	ProgressMilestone: true, ProgressFinding: true,
	ProgressDecision: true, ProgressRisk: true,
}

type Progress = dto.Progress
type GoalRecord = dto.GoalRecord

// GoalRecord 是目标记录的**唯一形状**（住在契约 `dto.GoalRecord`，本包以别名保持读法）。
//
// 2026-10 追加一格 `Continuation *dto.GoalContinuationPolicy`：单张 goal 自己的
// 续跑策略覆盖（nil = 继承全局 `limits.continuation`；形状与合并规则见
// contract/dto/goal_continuation.go）。
//
// 为什么写在 record 上，而不是 config yaml 里按 `g-<n>` 排一张静态表：
//   - goal 是**运行时动态创建**的（会话里 begin 几次就有几个），配置写下的那一刻
//     这些 goal 都还不存在，按 seq 静态索引没有意义；静态表还得额外回答"goal 收口
//     后那一行怎么清"，那等于在配置里养一份影子状态。
//   - 策略跟着记录走，就自动跟随**存档 / 恢复 / fork**：落盘是把 record 整条序列化，
//     恢复与 fork 复制的是同一条记录，策略不需要第二条同步通路；写在别处就会出现
//     "goal 搬走了、策略留在原地"——fork 出来的目标忽然又开始自动续跑。
//
// 字段是**指针**：nil = 继承，显式 false = 这张目标自己关掉（见 dto 侧注释）。

// CloneGoalRecord 深拷贝记录（返回副本，避免锁外读到栈内可变引用）。
func CloneGoalRecord(r *GoalRecord) *GoalRecord {
	if r == nil {
		return nil
	}
	copyRecord := *r
	copyRecord.Acceptance = append([]string(nil), r.Acceptance...)
	copyRecord.OutOfScope = append([]string(nil), r.OutOfScope...)
	copyRecord.Progress = make([]Progress, len(r.Progress))
	for index := range r.Progress {
		copyRecord.Progress[index] = r.Progress[index]
	}
	copyRecord.Directives = append([]string(nil), r.Directives...)
	// Continuation 是指针字段：不复制就等于栈内外共用一个可变策略，
	// 锁外改一次（例如 GUI 关掉某张目标的续跑）会顺着所有副本生效。
	if r.Continuation != nil {
		policy := *r.Continuation
		if r.Continuation.Enabled != nil {
			enabled := *r.Continuation.Enabled
			policy.Enabled = &enabled
		}
		if r.Continuation.MaxAttempts != nil {
			maxAttempts := *r.Continuation.MaxAttempts
			policy.MaxAttempts = &maxAttempts
		}
		copyRecord.Continuation = &policy
	}
	if r.Meta != nil {
		copyRecord.Meta = make(map[string]string, len(r.Meta))
		for key, value := range r.Meta {
			copyRecord.Meta[key] = value
		}
	}
	return &copyRecord
}

func validateGoalRecord(r *GoalRecord) error {
	if r == nil {
		return fmt.Errorf("%w: nil record", ErrInvalidArgument)
	}
	if strings.TrimSpace(r.Title) == "" {
		return fmt.Errorf("%w: title 必填", ErrInvalidArgument)
	}
	if len([]rune(r.Statement)) > MaxStatementRunes {
		return fmt.Errorf("%w: statement 超长（> %d runes）", ErrInvalidArgument, MaxStatementRunes)
	}
	if len(r.Acceptance) > MaxAcceptanceItems {
		return fmt.Errorf("%w: acceptance 条数超限（> %d）", ErrInvalidArgument, MaxAcceptanceItems)
	}
	for _, item := range r.Acceptance {
		if strings.TrimSpace(item) == "" {
			return fmt.Errorf("%w: acceptance 条目不可为空", ErrInvalidArgument)
		}
	}
	if r.Budget.MaxLoops < 0 || r.Budget.MaxTokens < 0 {
		return fmt.Errorf("%w: budget 字段不可为负", ErrInvalidArgument)
	}
	return nil
}

// BeginRequest 是 goal_begin 的入参。
type BeginRequest = dto.BeginGoalRequest

// newGoalRecord 由 BeginRequest 构造记录并应用默认值。
func newGoalRecord(id string, request BeginRequest, now int64) *GoalRecord {
	record := &GoalRecord{
		ID:         id,
		Title:      strings.TrimSpace(request.Title),
		Statement:  strings.TrimSpace(request.Statement),
		Acceptance: append([]string(nil), request.Acceptance...),
		OutOfScope: append([]string(nil), request.OutOfScope...),
		Status:     StatusActive,
		CreatedAt:  now,
		UpdatedAt:  now,
		Budget:     Budget{},
	}
	if request.Budget != nil {
		record.Budget = *request.Budget
	}
	return record
}

// UpdateRequest 是 goal_update 的入参（仅作用于栈顶 active goal）。
// 指针字段 = 有值才改；切片字段 = 非 nil 才替换。
type UpdateRequest = dto.UpdateGoalRequest

// ChangesDefinition 报告这次更新是否动到了 goal 的**定义**：标题 / 正文 / 完成条件 /
// 非目标范围。只追加 progress 的更新**不算**改定义——那是执行侧在汇报进展，不是重写目标。
//
// 权限口径（2026-09-29）：定义类变更只有 TL 裁决侧能发起；agent 工具面只允许追加进度
// （见 application/assembly 的 authorizeAgentGoalMutation）。
func GoalUpdateChangesDefinition(r UpdateRequest) bool {
	return r.Title != nil || r.Statement != nil || r.Acceptance != nil || r.OutOfScope != nil
}

// FinishRequest 是 goal_finish / goal_abort 的入参（reason/result 审计）。
type FinishRequest = dto.FinishGoalRequest
