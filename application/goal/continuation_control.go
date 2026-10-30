package goal

// continuation_control.go — **goal 粒度续跑策略**的读取/合并实现，每帧 ⏸/⟳ 按钮判据的
// 填充，以及两个写入口（pull 通道）。
//
// 契约（形状、合并规则、端口签名、RPC 名）住在 contract/dto/goal_continuation.go 与
// contract/goal_continuation.go；本文件**只填实现**，一行口径都不新造：
//   - 合并三步照抄 dto.GoalContinuationPolicy 的注释（per-goal 非 nil → 全局同名 →
//     上限兜底 DefaultContinuationMaxAttempts）；
//   - 按钮判据照抄 dto.GoalContinuationControlView 的字段注释（CanPause = 能力开 +
//     未收口 + 未 paused；CanContinue = 能力开 + 未收口 + paused）；
//   - "这一轮要不要自动续"**不在这里**：那是 application/execution 的 continuable，
//     "暂停位算不算数"是 dto.DeriveGoalRunState。这里只读它们的结果。
//
// 写入口也刻意只走 **pull 通道**（Pause / Continue：写位 → 下一次轮边界读位），不用
// push 通道的 PauseAndInterrupt / Resume：用户按 ⏸ 不该切断自己正在跑的回合
// （docs/arch/goal-auto-continue.md §2.8）。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	goaldomain "github.com/RedHuang-0622/seelex/kernel/goal"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// 编译期断言：本包是"按 goalID/seq 读续跑策略"端口的实现方（唯一实现）。
var _ contract.GoalContinuationPort = (*Application)(nil)

// 续跑控制面的两个域错误（写入口用；读面返回零值 + false，不报错）。
var (
	// ErrContinuationUnavailable 报告续跑能力未装配（或没有可路由的会话）：
	// 按下去没人接，必须报错，不返回"看起来成功"的回执。
	ErrContinuationUnavailable = errors.New("goal: 续跑能力未装配")
	// ErrContinuationDisabled 报告这张目标的生效策略是关（能力被 per-goal 覆盖或
	// 全局开关关掉）：写位在 gate 里会被静默跳过，因此在这里显式失败。
	ErrContinuationDisabled = errors.New("goal: 该目标的自动续跑未启用")
)

// ContinuationPolicyFor 返回该 goal 的**已合并生效策略**，以及它是否有 per-goal 覆盖
// （第二个返回值 = record 上真的挂了策略，不是"值非零"——显式 false 也算覆盖）。
//
// goalID 为空 / 会话无这张 goal / 协调器未装配 → (零值, false)：不猜、不兜底成全局。
func (application *Application) ContinuationPolicyFor(sessionID, goalID string) (dto.GoalContinuationPolicy, bool) {
	override, ok := application.continuationOverrideFor(sessionID, goalID)
	if !ok {
		return dto.GoalContinuationPolicy{}, false
	}
	return mergeContinuationPolicy(override, application.continuationLimits()), override.Declares()
}

// continuationOverrideFor 按 (会话, goal) 定位 record 上那一小块原始覆盖。
//
// 第二个返回值报告"这张 goal 存在"（不是"有覆盖"）：找不到 goal 就与"goal 存在但
// 没写策略"分开，前者返回零值策略，后者返回 (nil, true)。
func (application *Application) continuationOverrideFor(sessionID, goalID string) (*dto.GoalContinuationPolicy, bool) {
	sessionID = strings.TrimSpace(sessionID)
	goalID = strings.TrimSpace(goalID)
	if sessionID == "" || goalID == "" {
		return nil, false
	}
	coordinator, err := application.coordinatorFor(sessionID)
	if err != nil {
		return nil, false
	}
	status := coordinator.StatusFor(sessionID)
	for _, record := range status.Stack {
		if record != nil && strings.TrimSpace(record.ID) == goalID {
			return record.Continuation, true
		}
	}
	// 兜底：栈读面偶尔只有 Active 那一帧（存档重建的瞬时窗口）。
	if status.Active != nil && strings.TrimSpace(status.Active.ID) == goalID {
		return status.Active.Continuation, true
	}
	return nil, false
}

// mergeContinuationPolicy 是合并规则的**唯一实现**（三步，照抄契约）。
//
// 返回值的两个字段指针都已填好（= 生效值），调用方直接读 *Enabled / *MaxAttempts，
// 不要再用 Declares() 判断"有没有覆盖"——那要读第二个返回值。
func mergeContinuationPolicy(override *dto.GoalContinuationPolicy, limits limit.ContinuationLimits) dto.GoalContinuationPolicy {
	enabled := limits.On()
	if override != nil && override.Enabled != nil {
		enabled = *override.Enabled // 显式 false 一律照用，不改写
	}
	maxAttempts := limits.Attempts() // = MaxAttemptsPerGoal（<=0 时取兜底常量）
	if override != nil && override.MaxAttempts != nil {
		maxAttempts = *override.MaxAttempts
	}
	// 上限是硬不变量：0/负值不解释成"不限次数"（与 kernel/limit 同一条纪律）。
	if maxAttempts <= 0 {
		maxAttempts = limit.DefaultContinuationMaxAttempts
	}
	return dto.GoalContinuationPolicy{Enabled: &enabled, MaxAttempts: &maxAttempts}
}

// continuationControl 合成**一帧**的按钮判据视图（纯函数：不读状态、不写任何东西）。
//
// 返回 nil 的情形（都是"这一帧没有可算的按钮"，不是"渲染成禁用"）：
//   - 续跑能力未装配（deps.Continuation 为 nil）或全局开关是关（关闭档）；
//   - 这一帧已收口（终态：不再停留在栈上，没有"接着跑"可言）。
//
// 能力开但 per-goal 覆盖把它关掉时**仍返回视图**（Enabled=false）：前端据此渲染成
// 禁用，"这张目标自己关掉了续跑"是可见事实，不该退化成"没有这个控件"。
func continuationControl(
	frame dto.GoalFrameView,
	override *dto.GoalContinuationPolicy,
	status *dto.GoalContinuationView,
	limits limit.ContinuationLimits,
	assembled bool,
) *dto.GoalContinuationControlView {
	if !assembled || !limits.On() {
		return nil
	}
	// "目标未收口"是按钮判据的一半：终态帧没有"接着跑"可言，按契约返回 nil。
	openGoal := !goalFrameTerminal(frame.Status)
	if !openGoal {
		return nil
	}
	policy := mergeContinuationPolicy(override, limits)
	enabled := policy.Enabled != nil && *policy.Enabled
	maxAttempts := limit.DefaultContinuationMaxAttempts
	if policy.MaxAttempts != nil && *policy.MaxAttempts > 0 {
		maxAttempts = *policy.MaxAttempts
	}
	// I2：暂停位只对**它绑定**的那张 goal 成立。status.Paused 已经在
	// dto.DeriveGoalRunState 里判过绑定，这里再比一次 goalID——拿别的 goal 的
	// paused 位不算（换 goal 不残留）。
	//
	// 已知边界（留给裁决，不在本片擅自加判据）：判据照契约只由 enabled / 未收口 /
	// paused 三项决定，不含"这一帧是不是 RPC 能路由到的那一帧"。默认栈深 1
	// （goal.DefaultStackDepth）时栈上只有一帧，二者同体；若将来放开嵌套且面板对
	// 非栈顶帧也渲染按钮，按 ⏸ 会作用到**栈顶**那张目标（`goal.pause` 不接受
	// goal_id）。届时要么给 RPC 加 goal_id，要么把 frame.Active 并进判据。
	paused := false
	attempts := 0
	if status != nil && strings.TrimSpace(status.GoalID) == strings.TrimSpace(frame.ID) {
		paused = status.Paused
		attempts = status.Attempts
	}
	return &dto.GoalContinuationControlView{
		Enabled:     enabled,
		Paused:      paused,
		CanPause:    enabled && openGoal && !paused,
		CanContinue: enabled && openGoal && paused,
		Attempts:    attempts,
		MaxAttempts: maxAttempts,
	}
}

// fillFrameContinuationControls 给治理视图**每一帧**填按钮判据（栈底→栈顶逐帧各说各话）。
//
// 只改 Stack 里的帧（复制一份切片再改，不就地改协调器交出来的视图）；其它字段与
// Recovered/History 原样不动。
func (application *Application) fillFrameContinuationControls(view *dto.GoalGovernanceView, sessionID string, status *dto.GoalContinuationView) {
	if view == nil || len(view.Stack) == 0 {
		return
	}
	limits := application.continuationLimits()
	assembled := application.deps.Continuation != nil
	if !assembled || !limits.On() {
		return // 关闭档 / 未装配：帧上留 nil（前端不渲染按钮，而不是渲染成禁用）
	}
	overrides := application.continuationOverrides(sessionID)
	frames := make([]dto.GoalFrameView, len(view.Stack))
	copy(frames, view.Stack)
	for index := range frames {
		frames[index].Continuation = continuationControl(
			frames[index], overrides[strings.TrimSpace(frames[index].ID)], status, limits, assembled,
		)
	}
	view.Stack = frames
}

// continuationOverrides 一次读全该会话栈上的 per-goal 策略（按 goalID 索引）。
func (application *Application) continuationOverrides(sessionID string) map[string]*dto.GoalContinuationPolicy {
	overrides := make(map[string]*dto.GoalContinuationPolicy)
	coordinator, err := application.coordinatorFor(sessionID)
	if err != nil {
		return overrides
	}
	for _, record := range coordinator.StatusFor(sessionID).Stack {
		if record == nil {
			continue
		}
		overrides[strings.TrimSpace(record.ID)] = record.Continuation
	}
	return overrides
}

// goalFrameTerminal 读帧视图里的状态词是否终态（认不得的词按"未收口"读：
// 这一侧宁可多给一个按钮判据，也不在认不得的状态上假装收口）。
func goalFrameTerminal(wire string) bool {
	status, ok := dto.ParseGoalStatus(strings.TrimSpace(wire))
	return ok && status.Terminal()
}

// ContinuationLimits 是合并所需的**全局续跑块**（`limits.continuation` 的两格生效值）。
//
// 只取两格是因为合并规则只用得上两格（enabled / max_attempts_per_goal）；退避与封顶
// 属于 gate 自己的判据，不进这个形状（免得"策略读取"顺手承担起退避语义）。
type ContinuationLimits struct {
	// Enabled 是整块能力的开关（零值 = 关：一次都不扫、一个回合都不起）。
	Enabled bool
	// MaxAttempts 是"同一 goal 连续续跑"的全局上限；<= 0 = 没写，读的时候取兜底常量。
	MaxAttempts int
}

// effective 把最小形状折成 kernel/limit 的同一块（合并只用两个字段，其余零值）。
func (limits ContinuationLimits) effective() limit.ContinuationLimits {
	return limit.ContinuationLimits{Enabled: limits.Enabled, MaxAttemptsPerGoal: limits.MaxAttempts}
}

func (application *Application) continuationLimits() limit.ContinuationLimits {
	if application == nil || application.deps.ContinuationLimits == nil {
		return limit.ContinuationLimits{} // 零值 = 关（与 kernel/limit 同一纪律）
	}
	return application.deps.ContinuationLimits().effective()
}

// GoalPause 是目标面板的 ⏸（pull 通道）：路由到**当前活跃会话**，只写暂停位。
func (application *Application) GoalPause(ctx context.Context) error {
	return application.writeContinuation(application.continuationSessionID(ctx), true)
}

// GoalContinue 是目标面板的 ⟳（pull 通道的清位）：只把层二清回 continue，不发行。
func (application *Application) GoalContinue(ctx context.Context) error {
	return application.writeContinuation(application.continuationSessionID(ctx), false)
}

// GoalPauseFor / GoalContinueFor 是同一动作带显式会话的入口（headless 的
// `goal.pause` / `goal.continue` 按请求里的会话路由；GUI 走上面两条）。
func (application *Application) GoalPauseFor(_ context.Context, sessionID string) error {
	return application.writeContinuation(sessionID, true)
}

// GoalContinueFor 见 GoalPauseFor。
func (application *Application) GoalContinueFor(_ context.Context, sessionID string) error {
	return application.writeContinuation(sessionID, false)
}

// continuationSessionID 解析"用户此刻看着的会话"：先看上下文（headless 请求带的），
// 再退回装配侧给的当前视图会话。
func (application *Application) continuationSessionID(ctx context.Context) string {
	if sessionID := application.readSessionID(ctx); sessionID != "" {
		return sessionID
	}
	if application == nil || application.deps.CurrentSessionID == nil {
		return ""
	}
	return strings.TrimSpace(application.deps.CurrentSessionID())
}

// writeContinuation 是 ⏸/⟳ 的共同骨架：先判"能不能按"，再写位，最后刷一次投影。
//
// 判据顺序写死（任一不成立就报错，绝不静默成功）：
//  1. 有可路由的会话、写了钩子（能力装配）；
//  2. 有**未收口**的 active goal（没有目标就没有"接着跑"可言）；
//  3. 合并后的策略 Enabled（能力被关掉时 gate 会静默跳过写位——那会变成
//     "看起来成功、其实没写"，所以在这里显式失败）。
//
// 写位之后调一次 Refresh：按钮状态由既有 Snapshot 事件下发，桥面不回视图。
func (application *Application) writeContinuation(sessionID string, pause bool) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return fmt.Errorf("%w: 没有活跃会话", ErrContinuationUnavailable)
	}
	if application == nil {
		return ErrContinuationUnavailable
	}
	write := application.deps.PauseContinuation
	if !pause {
		write = application.deps.ContinueContinuation
	}
	if write == nil {
		return ErrContinuationUnavailable
	}
	status, err := application.StatusFor(sessionID)
	if err != nil {
		return err
	}
	if status.Active == nil || status.Active.Status.Terminal() {
		return fmt.Errorf("%w: %s", goaldomain.ErrStackEmpty, sessionID)
	}
	policy, _ := application.ContinuationPolicyFor(sessionID, status.Active.ID)
	if policy.Enabled == nil || !*policy.Enabled {
		return ErrContinuationDisabled
	}
	if err := write(sessionID); err != nil {
		return err
	}
	if application.deps.Refresh != nil {
		application.deps.Refresh(sessionID)
	}
	return nil
}
