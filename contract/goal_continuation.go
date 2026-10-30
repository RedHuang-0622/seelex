package contract

import "github.com/RedHuang-0622/seelex/contract/dto"

// goal_continuation.go —— **goal 粒度续跑策略**的端口、headless RPC 与前端按钮契约。
//
// 形状（策略值、按钮判据视图、`g-<n>` 解析）住在 contract/dto/goal_continuation.go；
// 这里只定"谁能读、读什么签名、RPC 叫什么、前端按哪个属性找按钮"。
// 判据实现不在这里：轮边界要不要自动续跑仍是 application/execution 的 continuable，
// 暂停位算不算数仍是 dto.DeriveGoalRunState。本文件写完即可被下游照抄。

// GoalContinuationPort 是**按 goalID/seq 读续跑策略**的只读端口。
//
// 为什么必须按 (sessionID, goalID) 读，而不是按"全局 + 第 n 个 goal"读：
// goal 是**运行时动态创建**的（会话里 begin 几次就有几个），不存在一张可以
// 静态枚举的"第 n 张 goal 的策略表"；策略挂在 record 上（GoalRecord.Continuation），
// 只有拿着会话与 goal 两个身份才定位得到那条 record。
type GoalContinuationPort interface {
	// ContinuationPolicyFor 返回该 goal 的**生效续跑策略**，以及它是否有
	// per-goal 覆盖（第二个返回值 = "record 上真的有 GoalContinuationPolicy"，
	// 不是"值非零"——显式 false 也算有覆盖）。
	//
	// 合并规则（唯一口径，与 dto.GoalContinuationPolicy 的注释同源）：
	//  1. per-goal 字段非 nil → 用它（显式 false / 显式 0 一律照用，不改写）；
	//  2. 否则取 `limits.continuation` 的**同名字段**
	//     （enabled ← continuation.enabled，
	//     max_attempts ← continuation.max_attempts_per_goal）；
	//  3. 次数上限仍 <= 0（全局也没写）→ 取兜底常量
	//     kernel/limit.DefaultContinuationMaxAttempts（当前 = 3；**不是**"无限"）。
	//
	// 返回的是**已合并**的生效值，不是 record 上那一小块原始覆盖：调用方拿到的
	// Enabled/MaxAttempts 已经是"直接可用"的，不需要、也不得自己再合并一次。
	// goalID 为空或该会话没有这张 goal → (零值, false)，不猜、不兜底成全局。
	ContinuationPolicyFor(sessionID, goalID string) (policy dto.GoalContinuationPolicy, overridden bool)
}

// 为什么 ParseGoalSeq 不在上面的接口里：它是**无状态纯函数**，没有会话也没有
// record 可注入，多包一层方法只是给每个实现方加一行转发。它的唯一实现是
// dto.ParseGoalSeq（口径 = 前端 goalActiveSeq 的 `^g-(\d+)$`），调用方直接用。

// headless RPC 方法名（与既有 "goal.begin"/"goal.status"/"goal.gov_snapshot"
// 同一命名空间）。
//
// 这两条**只走 pull 通道**（写位 → 下一次轮边界读位），刻意不用 push 通道：
//   - push 通道的 PauseAndInterrupt / Resume 是"打断当前正在跑的这一轮"与
//     "人工立即起一轮"，语义与这里要的"这张目标别再自己跑 / 接着自己跑"
//     不是一回事（见 docs/arch/goal-auto-continue.md §2.8）。
//   - 用 push 实现 = 用户按 ⏸ 会把自己的回合切断，这是本契约明确不要的行为。
const (
	// RPCGoalPause = `goal.pause`。
	//
	// 入参：无（不接受 goal_id —— 路由到**当前会话**的当前 active goal；
	// 传 id 就有了"暂停别人的目标"这个口子，本契约不给）。
	// 语义：pull 通道 Pause，**只写暂停位**，不打断正在跑的回合；下一次轮边界
	// 读到位即不再自动续跑。
	// 返回：dto.GoalContinuationControlView（写位之后的生效视图）。
	// 失败：无 active goal / 续跑能力未装配 → 错误上抛，不返回"看起来成功"的视图。
	RPCGoalPause = "goal.pause"

	// RPCGoalContinue = `goal.continue`。
	//
	// 入参：无（同上，路由当前会话）。
	// 语义：pull 通道 Continue，把层二清回 continue 位，**不立即起回合**；
	// 真正的续跑由下一次轮边界决定（退避/上限照旧生效）。
	// 返回：dto.GoalContinuationControlView（清位之后的生效视图）。
	RPCGoalContinue = "goal.continue"
)

// 前端按钮契约：目标面板**内部**的两个属性选择器（不新开二级页、不做悬浮条）。
//
// 渲染位置：目标面板的治理块里（gui/frontend/dist/goal-board-view.js 的
// renderGoalGovernance 那一层），与看板/账本同屏。
// 可点性只由视图决定，前端不得自己再判断一次：
//   - `data-goal-pause`   ← disabled = !frame.continuation.can_pause
//   - `data-goal-continue` ← disabled = !frame.continuation.can_continue
//
// frame.continuation 为 nil（续跑能力未装配 / 关闭档）时两个按钮都**不渲染**，
// 这是"没有这条横条"的同一口径，不是"渲染成禁用"——渲染一个永远禁用的按钮
// 只会让人以为是 bug。
const (
	GoalPauseButtonAttr    = "data-goal-pause"
	GoalContinueButtonAttr = "data-goal-continue"
)
