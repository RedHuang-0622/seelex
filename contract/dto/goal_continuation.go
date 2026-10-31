package dto

import (
	"strconv"
	"strings"
)

// goal_continuation.go —— **goal 粒度续跑策略**的契约：形状 + 解析口径，不含判据实现。
//
// 全局开关住在 config 的 `limits.continuation`（kernel/limit.ContinuationLimits）：
// 整块开/关 + "同一 goal 连续续跑"的次数上限 + 退避。这一份补的是**单张 goal 自己的
// 覆盖**：某个目标可以单独关掉自动续跑，或单独收紧/放宽次数上限，而不改全局配置、
// 也不影响同一会话里的别的目标。
//
// 本文件只放三样东西，各自管一段，互不重叠：
//   - GoalContinuationPolicy：per-goal 覆盖值，作为字段挂在 GoalRecord 上（见 goal.go）；
//   - GoalContinuationControlView：per-frame 的按钮判据视图，挂在 GoalFrameView 上
//     （见 projection.go）；
//   - ParseGoalSeq：`g-<n>` 的**唯一**解析口径（Go 侧与前端 goalActiveSeq 同一个
//     正则 `^g-(\d+)$`，见 gui/frontend/dist/goal-board-view.js）。
//
// 判据不在这里：'这一轮要不要自动续'仍然是 application/execution 的 continuable，
// '暂停位算不算数'仍然是 DeriveGoalRunState。本文件只说"策略长什么样、
// 生效值怎么合并、按钮该不该可点"。

// GoalContinuationPolicy 是**单张 goal 的续跑策略覆盖**（GoalRecord.Continuation）。
//
// 为什么每个字段都是指针——三态是必须的：
//   - nil    = 没指定 → 继承全局 `limits.continuation` 的**同名字段**；
//   - 非 nil = 显式值 → 优先于全局，**包含显式 false / 显式 0**。
//
// 若用值类型 + 零值表示"没指定"，`enabled: false`（"这张目标别再自己跑了"）就会被
// 读成"继承全局"，于是全局开着时它照样自动续跑——一个按不下去的关掉键，比没有
// 这个键更糟。所以"显式 false"与"未指定"必须能在 wire 上分开：`false` 序列化成
// `"enabled":false`，未指定则整个键不出现（omitempty 对指针只省略 nil）。
//
// 合并规则（生效值的**唯一**口径，实现方照抄，不得各算一份）：
//  1. per-goal 字段非 nil → 用它；
//  2. 否则取 `limits.continuation` 的同名字段（enabled ← continuation.enabled，
//     max_attempts ← continuation.max_attempts_per_goal）；
//  3. 次数上限仍 <= 0（全局也没写）→ 取兜底常量
//     kernel/limit.DefaultContinuationMaxAttempts（当前 = 3，**不是**"无限"）。
//
// 上限是硬不变量：任何一层都不把 0/负值解释成"不限次数"（照抄
// kernel/limit.ContinuationLimits 的纪律）。
type GoalContinuationPolicy struct {
	// Enabled 是这张目标自己的自动续跑开关。
	// nil = 继承 limits.continuation.enabled（零值块 = 关）。
	Enabled *bool `json:"enabled,omitempty"`
	// MaxAttempts 是这张目标自己的"**重试型**续跑次数上限"（上一轮硬中断/有界失败才
	// 计入；正常收尾的推进型续跑不受它约束）。
	// nil = 继承 limits.continuation.max_attempts_per_goal，其零值再兜底
	// DefaultContinuationMaxAttempts（见上面的合并规则第 3 步）。
	MaxAttempts *int `json:"max_attempts,omitempty"`
}

// Declares 报告这条策略是否真的声明了覆盖。nil 接收者与"两个字段都 nil"
// 都返回 false —— 两者语义相同：没有 per-goal 策略，一切继承全局。
func (policy *GoalContinuationPolicy) Declares() bool {
	if policy == nil {
		return false
	}
	return policy.Enabled != nil || policy.MaxAttempts != nil
}

// GoalContinuationControlView 是**一帧 goal 的续跑按钮判据视图**（GoalFrameView.Continuation），
// 渲染在目标面板内部：⏸ 按钮（`data-goal-pause`）+ ⟳ 按钮（`data-goal-continue`）。
//
// 它回答的是"这两个按钮现在能不能按、按下去看到什么"，**不是**"这一轮要不要续跑"：
// 后者是 pull 通道在轮边界的判据（continuable + DeriveGoalRunState），前端不参与、
// 也不得从这里反推。视图只读，字段全部非指针：这里的三态已经在上游合并完了
// （生效值 = 合并后的结果，缺失不再有含义），所以没有 omitempty——前端读到的
// 一定是明确的值，不至于把 undefined 当成"未装配"。
//
// 与 GoalContinuationView（projection.go，会话级 stalled 横条）的分工：那个是
// **一条横条**（会话此刻有没有在跑、挂多久、退避到几点），这个是**一行按钮**
// （per-frame、跨栈上每一帧都能各说各的）。两者字段有一小截重叠（paused /
// attempts / max_attempts），但生命周期不同：横条跟着会话活状态走，按钮跟帧走，
// 所以不合并成一个类型——合了就得给横条的字段编一套"帧上没有"的假值。
//
// 命名来历（给翻旧文档的人）：这一份在工作项里被叫作 `GoalContinuationView`，
// 但那个名字早在 2026-10 就被会话级横条占用了（且已有实现构造它），因此
// per-frame 的按钮判据定名 `GoalContinuationControlView`：字段与 json 名一字不改，
// 只换类型名，不引入第二套语义。
type GoalContinuationControlView struct {
	// Enabled 是这张目标**合并后的**续跑能力开关（per-goal 覆盖 → 全局 → 关）。
	// false 时两个按钮都该禁用（能力被整块关掉，按了也没人接）。
	Enabled bool `json:"enabled"`
	// Paused 是层二（⏸）此刻是否对**这一帧**成立：只有暂停位绑定的 goal 等于
	// 本帧 id 才算（I2：换 goal 不残留上一张的暂停）。
	Paused bool `json:"paused"`
	// CanPause 报告 ⏸ 按钮此刻可点：能力开 + 目标未收口 + 还没处在 paused。
	CanPause bool `json:"can_pause"`
	// CanContinue 报告 ⟳ 按钮此刻可点：能力开 + 目标未收口 + 当前停在 paused
	// （或已达上限等人工续）。它**不表示**按下就立刻起一轮——RPC 只清回 continue
	// 位，真正的回合由下一次轮边界决定。
	CanContinue bool `json:"can_continue"`
	// Attempts 是这张目标已发出的**重试型**自动续跑次数（人工清零后重新数；
	// 正常收尾后的推进型续跑不计入，所以它不会因为"干了很多轮"而涨）。
	Attempts int `json:"attempts"`
	// MaxAttempts 是这张目标的**生效**重试次数上限（已按合并规则解算，恒 > 0）。
	MaxAttempts int `json:"max_attempts"`
}

// ParseGoalSeq 从 goal id `g-<n>` 解析会话内的 goal 序号（第几个 goal）。
//
// 口径与前端 gui/frontend/dist/goal-board-view.js 的 goalActiveSeq **完全一致**：
// 先 trim，再按 `^g-(\d+)$` 匹配，取十进制序列号。两侧各有一份实现，是因为
// 前端读的是同一个 wire 字段、不该为了一个正则去要 RPC；但词法必须只此一种，
// 改一处就得改另一处（谁放宽了谁都是在制造"前后端对同一帧报不同序号"）。
//
// 返回 false 的三种情形（都**不是**错误，是"这个 id 不是序列号形态"）：
//   - 不匹配 `g-<数字>`（老数据 / 自定义 / 恢复了别的命名）；
//   - 数字部分为空（`g-`）或含非 ASCII 数字（`g-+1`、`g-١`）；
//   - 超出 int 范围（溢出）。
//
// 解析不出来时由**调用方**决定回退（前端回退成"它在栈里的位置"，1 = 栈底）；
// 这里不给兜底值，免得两处各兜一个不同的底。
//
// 与前端唯一的一处刻意差异：超出 int 范围时这里返回 false，而 JS 的 Number()
// 会给出一个（失真的）浮点序号——前端拿到那种数只能用错，所以 Go 侧宁可不认。
func ParseGoalSeq(goalID string) (int, bool) {
	trimmed := strings.TrimSpace(goalID)
	if !strings.HasPrefix(trimmed, "g-") {
		return 0, false
	}
	digits := trimmed[len("g-"):]
	if digits == "" {
		return 0, false
	}
	for index := 0; index < len(digits); index++ {
		if digits[index] < '0' || digits[index] > '9' {
			return 0, false
		}
	}
	seq, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}
	return seq, true
}
