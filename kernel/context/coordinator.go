package context_runtime

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/contextcontrol"
	"github.com/RedHuang-0622/seelex/kernel/event"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/kernel/session"
	"github.com/RedHuang-0622/seelex/kernel/state"
	"github.com/RedHuang-0622/seelex/kernel/task"
)

const (
	TaskContextCheckpointPrefix = "<!-- seelex:context-checkpoint:v1 -->"
	planContextPrefix           = task_context.PlanContextPrefix
	// ActiveSkillPrefix 标记激活技能正文 internal 事件：作为 append-only user
	// 轮次进入 transcript（与 task_context.ActiveSkillMarker 同源字符串），并
	// **以 wire material 落盘**（resume 回放、检索回读）；装配/存档/import 用
	// IsActiveSkillContent 把它挡在可见会话之外；它不是每轮重建的动态尾部消息，
	// 保留段照常携带（定稿轮次，字节稳定）。压缩窗口裁剪后不再出现在 wire 上。
	ActiveSkillPrefix       = "<!-- seelex:active-skill:v1 -->"
	ToolResultOmittedPrefix = "<seelex-tool-result-omitted>"
	// AutonomousCompactionPrefix 标记自主压缩帧：正常有界窗口装不下全量预算
	// 时，装配层主动把可变 transcript 压缩为有界 checkpoint 摘要（而不是直接
	// 拒绝发送）。属动态尾部消息 → 不进保留前缀，回合结束由应用清理路径移除。
	AutonomousCompactionPrefix = "<!-- seelex:context-compact:v1 -->"
	// 恢复/预算终局前缀：与根包 history_safety.go / chat.go 同源协议字符串
	// （context_runtime 不反向依赖 core 根包，字符串字面量在此保留）。
	contextRecoveryPrefix         = "<!-- seelex:context-recovery:v1 -->"
	providerRecoveryPrefix        = "<!-- seelex:provider-recovery:v1 -->"
	reactBudgetFinalizationPrefix = contract.ReactBudgetFinalizationMarker
)

// IsActiveSkillContent 判定内容是否为激活技能 internal 事件（Append-only
// transcript 技能轮次；前端可见性/存档/import 据此跳过）。
func IsActiveSkillContent(content string) bool {
	return strings.HasPrefix(content, ActiveSkillPrefix)
}

// ErrProviderContextBudgetExceeded 标记 provider 上下文超过安全 token 预算。
var ErrProviderContextBudgetExceeded = errors.New("provider context exceeds the safe token budget")

// Coordinator 拥有 provider 上下文装配与控制（token 预算/压缩/result-ref/
// 可恢复中断）。
type Coordinator struct {
	*state.Core
	tasks           TaskPort
	sessions        SessionPort
	prompts         PromptPort
	view            ViewPort
	history         HistoryPort
	workTable       func(sessionID string) string
	environment     func(sessionID string) string
	compactionIndex CompactionIndexPort

	// pendingCompactMu 保护 pendingForceCompact：显式压缩（/compact、
	// compact_context）落在**还没有执行纪元**的会话上时（冷加载、刚清空），
	// 没有 RequestID 可以压缩，也不伪造一个——改登记为"该会话下一次装配
	// provider 上下文时按显式路径压缩"。本锁只在装配入口最前面短暂持有，
	// 不与 Core.ViewMu 构成嵌套。
	pendingCompactMu    sync.Mutex
	pendingForceCompact map[string]bool

	// pushMu 保护 pushLocks：按会话键的推帧串行锁表（见 compactionPushLock）。
	// 生命周期与 sessionStates 同口径——按会话键长期保留，条目上限即会话数。
	pushMu    sync.Mutex
	pushLocks map[string]*sync.Mutex

	// usageMu 保护 lastUsage：每会话最近一次装配的用量快照（覆盖式；读取
	// 面见 usage_view.go）。只在记录与读出两个极短临界区内持有，不与
	// Core.ViewMu 嵌套。
	usageMu   sync.Mutex
	lastUsage map[string]contextUsageRecord

	// tailReminderMu 保护 lastTailReminders：记录每会话最近一次已发送的
	// workTable / environment 文本，用于 C6 差分注入（未变化时不重复拼入）。
	tailReminderMu    sync.Mutex
	lastTailReminders map[string]tailReminderSnapshot

	// boards 是 work board active 行集的只读注入口（board 粗估用；
	// nil = 读面未装配，board 段诚实缺席）。
	boards func(sessionID string) []model.BoardSnapshot

	// asyncMu 保护 asyncStates：每会话一个显式压缩状态机（被动压缩异步化
	// v2 的唯一去重判据，D6；状态机本体见 compaction_state.go）。独立短锁，
	// 不与 Core.ViewMu 构成嵌套；所有迁移方法各自取锁。
	asyncMu     sync.Mutex
	asyncStates map[string]*compactionState

	// latencies 是自动路径兑换时延的有界样本环（D9：只记自动路径——异步
	// 兑换 + 装配内兜底；显式 /compact 不进环，打点侧保证）。
	latencies latencyRecorder

	// compactionGate 是异步制备与显式压缩的互斥端口（kernel 只定义消费面，
	// 实现是 application/conversation/context 的 CompactionGate，composition
	// root 注入）。nil = 未装配：异步压缩整条通道不启用，回合照常。
	compactionGate CompactionGatePort
}

// compactionPushLock 返回指定会话的推帧串行锁（惰性创建）。
//
// 为什么需要一条**只包推帧**的窄串行：压缩栈是链式结构，PushCompact 会校验
// PrevSegmentID / PrevRequestFrom / PrevRequestTo 必须与栈顶逐一相等（见
// store.SessionContextStore.PushCompact）。两个压缩并发推同一会话时，
// 后者按自己读到的栈顶填锚点，必然撞上这条校验。推帧原先在 Core.ViewMu 的临界
// 区里，这条串行是**顺带**得到的；推帧移出锁（见 prepareExecutionContextFor 的
// 锁纪律）之后必须显式补回，否则就是我们在缩小锁粒度时把一条既有不变量丢了。
// 只包推帧本身：渲染、落存储、写记录都不在这把锁里，ViewMu 也不会回来。
// 按会话键取锁，跨会话不互等。
func (c *Coordinator) compactionPushLock(sessionID string) *sync.Mutex {
	c.pushMu.Lock()
	defer c.pushMu.Unlock()
	if c.pushLocks == nil {
		c.pushLocks = make(map[string]*sync.Mutex)
	}
	lock := c.pushLocks[sessionID]
	if lock == nil {
		lock = &sync.Mutex{}
		c.pushLocks[sessionID] = lock
	}
	return lock
}

// NewCoordinator 构造 context 域协调器。
func NewCoordinator(deps Deps) *Coordinator {
	return &Coordinator{
		Core:                deps.Core,
		tasks:               deps.Tasks,
		sessions:            deps.Sessions,
		prompts:             deps.Prompts,
		view:                deps.View,
		history:             deps.History,
		workTable:           deps.WorkTableTraceBlock,
		environment:         deps.EnvironmentTraceBlock,
		boards:              deps.Boards,
		compactionIndex:     deps.CompactionIndex,
		compactionGate:      deps.CompactionGate,
		pendingForceCompact: make(map[string]bool),
	}
}

// ScheduleForceCompact 登记「该会话下一次装配 provider 上下文时按显式路径压缩」。
//
// 用途：`/compact` / compact_context 打在还没有执行纪元的会话上——刚冷加载、
// 刚清空的会话只有已装载的历史，没有 TaskExecutionState.RequestID 可以压缩
// （prepareExecutionContextFor 在 state == nil 时按设计直接返回）。这里不伪造
// 纪元（伪造会把"有人在跑这个会话"写进状态），而是把"用户要求现在就压"记成
// 一件待办：下一条消息组装上下文时先压缩再发送，压缩对那条消息立即生效。
func (c *Coordinator) ScheduleForceCompact(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if c == nil || sessionID == "" {
		return
	}
	c.pendingCompactMu.Lock()
	defer c.pendingCompactMu.Unlock()
	if c.pendingForceCompact == nil {
		c.pendingForceCompact = make(map[string]bool)
	}
	c.pendingForceCompact[sessionID] = true
}

// consumePendingForceCompact 取走（并清除）登记项：true = 本次装配按显式压缩处理。
func (c *Coordinator) consumePendingForceCompact(sessionID string) bool {
	if c == nil || sessionID == "" {
		return false
	}
	c.pendingCompactMu.Lock()
	defer c.pendingCompactMu.Unlock()
	if !c.pendingForceCompact[sessionID] {
		return false
	}
	delete(c.pendingForceCompact, sessionID)
	return true
}

// Ports 是装配端口图的只读快照（组装校验/诊断用）。
func (c *Coordinator) Ports() Ports {
	return Ports{
		Tasks: c.tasks, Sessions: c.sessions, Prompts: c.prompts,
		View: c.view, History: c.history,
	}
}

// Ports 描述 context 域的协作端口。
type Ports struct {
	Tasks    TaskPort
	Sessions SessionPort
	Prompts  PromptPort
	View     ViewPort
	History  HistoryPort
}

// CompactTaskContext 把整个可变 transcript 替换为一个私有、有界的 checkpoint
// （引擎迭代 hook 调用，绝不持有 Core.ViewMu；活跃会话兼容包装）。
func (c *Coordinator) CompactTaskContext(requestID string) error {
	return c.CompactTaskContextFor(c.tasks.SessionIDForRequest(requestID), requestID)
}

// CompactTaskContextFor 把指定会话整个可变 transcript 替换为一个私有、有界
// 的 checkpoint（引擎迭代 hook 调用，绝不持有 Core.ViewMu）。
//
// 这是**维护入口**：调用目的本身就是要折出有界 checkpoint（见 prepareOptions
// 的 maintenanceCompact），因此不受自动路径的幂等校验约束。
func (c *Coordinator) CompactTaskContextFor(sessionID, requestID string) error {
	return c.compactTaskContextFor(sessionID, requestID, prepareOptions{maintenanceCompact: true})
}

// forceCompactTaskContextFor 是显式压缩入口（/compact、compact_context）：
// **不设阈值前提**，也不受"每个 progress epoch 只压一次"的自动节流——用户/模型
// 明确要求现在就压缩时，"还没到线"不是理由（此前 129409 tokens 的会话被回一句
// "未达压缩阈值 118962"，正是显式路径仍被软阈值挡住 + 判据量与展示量混用的结果）。
//
// 返回 decision：把"压没压、按哪个量判、有没有落记录"如实带回调用方，调用方不再
// 用别的数字反推结论。
func (c *Coordinator) forceCompactTaskContextFor(ctx context.Context, sessionID, requestID string) (compactDecision, error) {
	decision := compactDecision{}
	options := prepareOptions{forceCompact: true, decision: &decision}
	if err := c.compactTaskContextFor(sessionID, requestID, options); err != nil {
		return compactDecision{}, err
	}
	return decision, nil
}

func (c *Coordinator) compactTaskContextFor(sessionID, requestID string, options prepareOptions) error {
	_, err := c.prepareExecutionContextFor(sessionID, requestID, "", options)
	if err != nil {
		return err
	}
	return c.persistCompactionCheckpoint(sessionID)
}

// persistCompactionCheckpoint 把压缩 checkpoint 按**会话自己的归属**落盘。
//
// 会话域明确回答"找不到这个会话"时**不落盘**：落到视图项目或默认项目会凭空造出
// 第二个会话目录（目录枚举按项目分格 ⇒ 前端多出一行"没有 fork 指令的第二个
// 会话"），而这次 checkpoint 的内容并未丢失——它在内存 transcript 与本次回合的
// 落盘路径（chat 收尾 PersistCurrentSession）里，归属可解析时照常写出。宁可少写
// 一次，也不写错一个项目。
func (c *Coordinator) persistCompactionCheckpoint(sessionID string) error {
	location, kind := c.sessionLocationLocked(sessionID)
	if kind == sessionLocationUnresolved || c.sessions == nil {
		return nil
	}
	if err := c.sessions.PersistCurrentSession(location, sessionID); err != nil {
		return fmt.Errorf("persist context checkpoint: %w", err)
	}
	return nil
}

// CompactOutcome 是主动压缩的结果分类：已压缩并落记录 / 已压缩但未落记录 /
// 已登记（无执行纪元，下一次装配兑现）/ 判据未达（兜底）。调用方据此给出准确
// 提示，而不是把"没做事"混成"出错了"，也不拿与判据无关的数字拼一句自相矛盾的话。
type CompactOutcome string

const (
	CompactDone       CompactOutcome = "compacted"
	CompactUnrecorded CompactOutcome = "compacted_without_record"
	// CompactFailed：这次压缩**没做成**——判据命中了，但压不下去（拿不到模型读后感，
	// 或压缩换不来余量）。后果只有一句话：这次什么都没动。上下文原样 append、
	// compact stack top 不动、上下文版本不推进，只留一条失败痕（Outcome 进瞬态进度，
	// 失败痕进记录面；两处写同一个原因字面量，见 compactDecision.Failure）。
	//
	// 与 CompactUnrecorded（压缩发生了、只是没落记录）是两种终局：后者动了上下文，
	// 前者什么都没动。前端文案据此分开（「压缩失败」vs「已压缩、未落记录」）。
	CompactFailed         CompactOutcome = "compact_failed"
	CompactScheduled      CompactOutcome = "scheduled"
	CompactBelowThreshold CompactOutcome = "below_threshold"
)

// 压缩失败的原因（与 CompactOutcome 分开：Outcome 说的是"这一轮以什么终局收口"，
// 失败原因是"为什么压不下去"）。它是**跨包/跨语言协议字面量**（application/assembly 的
// 回执与前端文案都按它分支），因此在这里导出、只此一处定义：三处各写一份字符串
// 必然漂移成"回执说 A、状态页说 B"。
const (
	// CompactionFailureNoModelSummary：拿不到模型读后感（摘要器未装配 / 重放调用失败）。
	CompactionFailureNoModelSummary = "no_model_summary"
	// CompactionFailureIneffective：压缩落点够不到软线（幂等/有效性校验命中），
	// 折了也换不来余量。**自 2026-10-17 起不再落失败痕**：这是判据前置的主动跳过
	// （模型都没被叫到），只进瞬态进度；字面量保留给历史记录与回执兼容。
	CompactionFailureIneffective = "ineffective_compact"
)

// CompactionFailureNoteErrorMarker 是失败痕 note 里**报错原文**那一段的标记。note 的
// 形状因此是「原因字面量 [数字事实…] [<标记>报错原文]」——报错原文是自由文本（可能含
// 空格、引号、冒号），只有放在**末尾**才不必引号转义："最后一个标记之后到结尾"即原文。
//
// 它同样是**跨语言协议字面量**：前端 compaction-format.js 的 compactionFailureError
// 按它取末段，右栏失败条目据此渲染「报错：…」那一行。两处漂移的后果是静默的——前端
// 取不到就不渲染，条目上只是少一行，读者再也看不到"读数闸这次报了什么"。
// 两侧由 TestFrontendCompactionFailureErrorMarkerMatchesBackend 互钉。
const CompactionFailureNoteErrorMarker = " error="

// CompactResult 是主动压缩的结果面：结果分类 + 判据事实 + 压缩记录（落记录时）。
//
// 三个数字含义不同，混用就会说出「129409 tokens 未达压缩阈值 118962」这种话：
//
//	ComparedTokens  = 判据量（全量累积/引擎缓存峰值的请求估算，压缩决策用的那个量）
//	AssembledTokens = 装配后估算（真正发给 provider 的请求大小）
//	SoftThreshold   = 报表用的软线（按**硬线比例**产出；limits.context_soft_percent
//	                  自 2026-09-30 起已不参与判据，见 task_context 的 ContextBudgetFor）
type CompactResult struct {
	Outcome         CompactOutcome
	Record          model.ContextCompaction
	Folded          bool
	Recorded        bool
	Version         uint64
	ComparedTokens  int
	AssembledTokens int
	SoftThreshold   int
	HardThreshold   int
	// Gates 是本轮门禁的逐关实测耗时（权威顺序，与进度事件同源）。显式路径的
	// 回执据此自带"走了哪几关、各花多久"：进度事件是瞬态、不进快照、终局后
	// ~2.5s 撤条，只靠它用户按完回车再抬头就什么都看不到了。
	Gates []CompactionGateTiming
	// NoEpoch 标记本次压缩落在**没有在飞回合**的会话上（冷加载、刚清空）：
	// 压缩按会话级维护身份执行（见 task_context.SessionMaintenanceRequestPrefix），
	// 而不是登记到"下一条消息"再兑现。回执据此说明这次压缩为什么能立刻生效。
	NoEpoch bool
	// Failure 是本次压缩**没做成**的原因（空 = 没失败）。与失败痕记录里的 Note、
	// 门禁 Detail、瞬态进度的 outcome 同源，调用方不再自造第二套说法。
	Failure string
}

// CompactContextNow 主动压缩指定会话的可变 transcript（`/compact` 命令与
// `compact_context` 工具的同一落点）：与引擎钩子走同一条 CompactTaskContextFor
// 路径，但走**显式语义**——不设阈值前提（用户/模型明确要求即压）。
//
// 会话有没有在飞回合走两条路，**两条都当场压缩**：
//   - 有匹配当前 request 的执行纪元 → 按该纪元压缩（显式路径正常落记录）；
//   - 没有执行纪元（冷加载、刚清空）→ 打开会话级维护身份，立刻压缩**已装载**
//     的上下文（含落盘、落记录、出帧正文），不再只登记到"下一条消息组装时
//     兑现"——用户按下回车就是要现在看到结果，不能要求他再发一条消息。
//     只有会话真的没有可压缩内容（transcript 与引擎历史都没有对话材料）时，
//     才回落到登记语义（CompactScheduled）。
//
// 三种提前返回都如实分类，不伪造压缩、也不谎报理由：
//   - 没有可压缩的请求上下文（空会话）→ 登记"下一条消息组装时立即压缩"
//     （CompactScheduled），不伪造一个假回合；
//   - 压缩已发生但记录被拒 → CompactUnrecorded。显式路径正常必落记录
//     （记录门槛对显式来源放宽到"回合已收尾也记"），走到这里只可能是该请求的
//     执行面已被新回合替换；自动路径在回合收尾后按口径不补记，也会落到这一类；
//   - 判据没命中（显式路径正常不会发生，兜底）→ CompactBelowThreshold。
func (c *Coordinator) CompactContextNow(ctx context.Context, sessionID string) (CompactResult, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return CompactResult{}, errors.New("compact context: session id is required")
	}
	// 冷加载/刚清空：当场压缩已装载的上下文（返回 handled=false 表示这次该由
	// 既有纪元路径处理：并发开了回合，或会话没有任何可压缩材料）。
	if result, handled, err := c.compactSessionContextWithoutEpoch(ctx, sessionID); handled {
		return result, err
	}
	state := c.tasks.CurrentTaskExecutionFor(sessionID)
	if state == nil || strings.TrimSpace(state.RequestID) == "" {
		c.ScheduleForceCompact(sessionID)
		return CompactResult{Outcome: CompactScheduled}, nil
	}
	decision, err := c.forceCompactTaskContextFor(ctx, sessionID, state.RequestID)
	if err != nil {
		return CompactResult{}, err
	}
	result := CompactResult{
		Folded:          decision.Folded,
		Recorded:        decision.Recorded,
		Version:         decision.Version,
		ComparedTokens:  decision.ComparedTokens,
		AssembledTokens: decision.AssembledTokens,
		SoftThreshold:   decision.SoftThreshold,
		HardThreshold:   decision.HardThreshold,
		Gates:           decision.Gates,
	}
	switch {
	case decision.NoEpoch:
		c.ScheduleForceCompact(sessionID)
		result.Outcome = CompactScheduled
	case decision.Failure != "":
		// 判据命中了，但这次压不下去（拿不到模型读后感 / 压缩换不来余量）：
		// 上下文原样继续 append、compact stack top 不动、版本不推进，只留失败痕
		// （用户口径 2026-10-01 / 2026-10-02）。原因随结果带回调用方。
		result.Outcome = CompactFailed
		result.Failure = decision.Failure
	case !decision.Folded:
		result.Outcome = CompactBelowThreshold
	case decision.Recorded:
		result.Outcome = CompactDone
		if last, ok := c.tasks.LastContextCompactionFor(sessionID); ok {
			result.Record = last
		}
	default:
		result.Outcome = CompactUnrecorded
	}
	return result, nil
}

// compactSessionContextWithoutEpoch 处理"会话没有在飞回合"（冷加载、刚清空）
// 的显式压缩：**立刻**压缩已装载的上下文，而不是登记到下一次装配。
//
// handled=false 表示本次不该由本分支负责，调用方继续按纪元路径处理：
//   - 会话此刻已有在飞回合（并发开了新回合）；
//   - 会话没有可压缩材料（引擎历史里没有对话消息、transcript 为空）——空会话
//     压缩只会产出一条区间为空的记录，那是把"没做事"记成"做了事"，所以这里
//     维持既有语义：登记下一条消息兑现（handled=true + CompactScheduled）。
//
// 维护身份的作用范围严格限定在这一次压缩内：拿到身份 → 压缩（落记录、出帧正文、
// 替换引擎历史、按会话落盘）→ 撤销身份。期间不写 ChatState.Running、不设
// Snapshot.Chat.RequestID、不建任务注册表条目，因此可见面上没有"有人在跑这个
// 会话"的假信号。
func (c *Coordinator) compactSessionContextWithoutEpoch(ctx context.Context, sessionID string) (CompactResult, bool, error) {
	if state := c.tasks.CurrentTaskExecutionFor(sessionID); state != nil && strings.TrimSpace(state.RequestID) != "" {
		return CompactResult{}, false, nil
	}
	if !c.hasCompactableSessionContext(sessionID) {
		// 空会话：压缩只会产出一条区间为空的记录（把"没做事"记成"做了事"），
		// 因此维持既有语义——登记为"下一条消息组装上下文时先压后发"。
		c.ScheduleForceCompact(sessionID)
		return CompactResult{Outcome: CompactScheduled}, true, nil
	}
	c.ViewMu.Lock()
	requestID := c.tasks.BeginSessionContextMaintenanceLocked(sessionID)
	c.ViewMu.Unlock()
	if requestID == "" {
		// 身份没拿到：期间会话开了回合（或已挂着别的身份）→ 交回调用方重判。
		return CompactResult{}, false, nil
	}
	decision, err := c.forceCompactTaskContextFor(ctx, sessionID, requestID)
	// 无论成败都撤销维护身份：留下一个假身份会让这个会话的后续压缩与回合
	// 都拿不到干净的状态。
	c.ViewMu.Lock()
	c.tasks.EndSessionContextMaintenanceLocked(sessionID, requestID)
	c.ViewMu.Unlock()
	if err != nil {
		return CompactResult{}, true, err
	}
	result := CompactResult{
		Folded:          decision.Folded,
		Recorded:        decision.Recorded,
		Version:         decision.Version,
		ComparedTokens:  decision.ComparedTokens,
		AssembledTokens: decision.AssembledTokens,
		SoftThreshold:   decision.SoftThreshold,
		HardThreshold:   decision.HardThreshold,
		Gates:           decision.Gates,
		NoEpoch:         true,
	}
	switch {
	case decision.Failure != "":
		result.Outcome = CompactFailed
		result.Failure = decision.Failure
	case !decision.Folded:
		result.Outcome = CompactBelowThreshold
	case decision.Recorded:
		result.Outcome = CompactDone
		if last, ok := c.tasks.LastContextCompactionFor(sessionID); ok {
			result.Record = last
		}
	default:
		result.Outcome = CompactUnrecorded
	}
	return result, true, nil
}

// hasCompactableSessionContext 判定会话是否装载了**可压缩的对话材料**：transcript
// 有事件，或引擎历史里有非 system 消息（纯 system 前缀压缩不出任何区间，不算
// 材料）。
func (c *Coordinator) hasCompactableSessionContext(sessionID string) bool {
	if c.tasks.TranscriptLenFor(sessionID) > 0 {
		return true
	}
	for _, message := range c.sessionHistory(sessionID) {
		if !strings.EqualFold(strings.TrimSpace(message.Role), "system") {
			return true
		}
	}
	return false
}

// sessionLocationKind 是 sessionLocationLocked 的解析结论。会话级落盘键只有三种
// 来源，必须分开："找不到这个会话"与"会话属于默认项目"是两件完全不同的事——混在
// 一个空串里，就是键漂移的入口。
type sessionLocationKind int

const (
	// sessionLocationUnresolved：会话域**明确回答**找不到这个会话（绑定投影没有
	// 它、按"数据实际所在"也遍历不到）。落盘键未知——调用方不得落盘（落到视图
	// 项目/默认项目都是凭空造出第二个会话目录）。
	sessionLocationUnresolved sessionLocationKind = iota
	// sessionLocationFallback：没有会话域解析面可用（测试替身 / 会话域未装配）：
	// 退回未关联会话（默认项目，key = ""）。这条口径与 SessionContextStore 的
	// 兜底一致；活跃写作用域无论如何都不参与（它回答的是"用户在看哪个项目"）。
	// 生产装配总是带上会话域解析面（session_runtime.Coordinator 天然实现
	// SessionLocator），因此这条分支只服务替身/降级装配。
	sessionLocationFallback
	// sessionLocationResolved：拿到权威落点（WorkspaceID 可能是 "" = 会话确实
	// 就住在默认项目里）。
	sessionLocationResolved
)

// sessionLocationLocked 返回指定会话的持久化定位及其解析结论。定序：
//
//	Snapshot.SessionWorkspaces[sessionID]（绑定投影）
//	  → SessionLocator.LocateSessionResolved（会话域：绑定 + 数据实际所在）
//	    → 归属不明 / 无解析面（见 sessionLocationKind）
//
// **刻意不回退 Snapshot.CurrentWorkspace**：活跃视图作用域回答的是"用户现在在看
// 哪个项目"，不是"这个会话属于哪个项目"。拿它当会话键就是 R3 键漂移——压缩
// checkpoint 会把整份 transcript 写进视图项目，同一会话因此在两个项目目录里各留
// 一份（目录枚举按项目分格 ⇒ 前端显示成两个会话，而没有任何 fork 指令；现场
// project-e3b0c44298fc1c14 = sha256("") 里那份 972 行 message 就是整份快照被一次性
// flush 出来的）。
func (c *Coordinator) sessionLocationLocked(sessionID string) (session_runtime.Location, sessionLocationKind) {
	location := session_runtime.Location{Meta: model.SessionInfo{ID: sessionID}}
	c.ViewMu.RLock()
	workspaceID, bound := c.Snapshot.SessionWorkspaces[sessionID]
	c.ViewMu.RUnlock()
	if bound {
		if projectID := strings.TrimSpace(workspaceID); projectID != "" {
			location.WorkspaceID = projectID
			return location, sessionLocationResolved
		}
	}
	locator, ok := c.sessions.(SessionLocator)
	if !ok || locator == nil {
		return location, sessionLocationFallback
	}
	if resolved, found := locator.LocateSessionResolved(sessionID); found {
		return resolved, sessionLocationResolved
	}
	return location, sessionLocationUnresolved
}

// PrepareExecutionContext 从 durable task 状态与完整 transcript 单元重建
// provider 缓存（活跃会话兼容包装）。返回可能被引用的当前输入；仍超安全
// 预算时拒绝发送。
func (c *Coordinator) PrepareExecutionContext(requestID, currentInput string) (string, error) {
	return c.PrepareExecutionContextFor(c.tasks.SessionIDForRequest(requestID), requestID, currentInput)
}

// PrepareExecutionContextFor 从 durable task 状态与完整 transcript 单元重建
// 指定会话 provider 缓存。返回可能被引用的当前输入；仍超安全预算时拒绝
// 发送。sessionID 指明执行会话（多会话并行时目标会话）。
func (c *Coordinator) PrepareExecutionContextFor(sessionID, requestID, currentInput string) (string, error) {
	return c.prepareExecutionContextFor(sessionID, requestID, currentInput, prepareOptions{})
}

// compactDecision 是一次装配在压缩判据上的**事实面**：显式入口（/compact、
// compact_context）据此如实报告结果，而不是拿别的数字（如装配后估算）反推。
type compactDecision struct {
	Folded          bool // 本次是否压缩了可变 transcript（原 compacting 判据）
	Recorded        bool // 是否落了压缩记录（由 task_context 的记录门槛判定）
	Version         uint64
	ComparedTokens  int // 判据量：全量累积/引擎缓存峰值的请求估算（rawTokens）
	AssembledTokens int // 装配后估算（estimated，真正发给 provider 的大小）
	SoftThreshold   int
	HardThreshold   int
	// Gates 是本轮门禁的逐关实测耗时（权威顺序，与进度事件同一份数字）。
	// 显式路径的调用方据此把"走了哪几关、各花多久"带回用户：进度事件是瞬态
	// （revision=0、不进快照、终局后 ~2.5s 撤条），只靠它，用户按完回车再抬头
	// 就什么都看不到了——回执必须自己拿得住这份事实。
	Gates   []CompactionGateTiming
	NoEpoch bool // 没有可压缩的执行纪元（state == nil 或 requestID 不匹配）
	// Failure 报告这次压缩**没做成**的原因（空 = 没失败）：判据命中了，但压不下去。
	// 目前只有 CompactionFailureNoModelSummary（真的尝试过、拿不到读后感）；无效
	// 压缩是判据前置的主动跳过，不产生失败痕。它与失败痕 Note、门禁 Detail、瞬态
	// 进度的 outcome 同源——调用方据此区分「判据没命中」（CompactBelowThreshold）
	// 与「判据命中了、但这次压不成」（CompactFailed）：两种终局给用户的下一步完全不同。
	Failure string
}

// prepareOptions 是装配的可选语义（零值 = 自动路径）。
type prepareOptions struct {
	// forceCompact 表示调用方显式要求压缩（/compact、compact_context）：
	// 不设阈值前提（不再等软阈值），也不受"每个 progress epoch 只压一次"的
	// 自动节流。显式路径的硬前提只有一条：该会话有匹配当前 request 的执行纪元。
	forceCompact bool
	// maintenanceCompact 表示这次装配来自**维护入口**（CompactTaskContextFor：
	// 引擎迭代 hook / 控制器驱动的压缩）——调用目的本身就是要折出一个私有、
	// 有界的 checkpoint，而不是"为发出某一条真实请求顺带压一次"。
	//
	// 自动路径的幂等校验（ineffectiveCompact）只对后者有意义：它防的是"每轮达峰
	// 重压一次"（同一件事反复做、余量名义化），而维护入口的契约就是这次压缩
	// 必须发生，跳过即违约（TestContextController* 系列钉住这一点）。
	maintenanceCompact bool
	// decision 是出参：非 nil 时由装配过程回填压缩判据事实（见 compactDecision）。
	decision *compactDecision
	// ── 异步兑换通道（被动压缩异步化 v2）─────────────────────────────────
	// 四个字段全部是 Phase B 兑换重演的注入面（零值 = 自动/显式路径行为
	// 逐位不变）；owner 见 compaction_state.go。
	// swapAnchor 是兑换的折区间锚点（Phase A 制备时刻的 transcript 长度）：
	// >0 时装配走锚定分支（锚点之后尾部事件全部保留），且禁用 autonomous
	// 兜底（防 compressedTo 被 :1048 改写破坏区间与摘要物料的一致性）。
	swapAnchor int
	// precomputed 三元组是 Phase A 实测读数闸的产出：非空时跳过 readback
	// LLM 调用（同一次压缩只有一次模型调用，D3）。
	precomputedSummary       string
	precomputedSummarySource string
	precomputedSummaryNote   string
}

// compactionOrigin 判定一轮压缩的来源：自动路径（软/硬阈值、自主压缩）记 auto，
// 显式要求（/compact、compact_context）记 explicit；回合已收尾时的显式要求记
// explicit_after_turn——记录门槛按它放行，否则「回合之间压缩」在前端彻底不可见。
// 异步兑换（swapAnchor>0）是被动压缩的延迟提交，origin 保持 auto：它不是用户
// 显式要求；记录门槛对维护身份放行 auto（见 task_context_state 的门槛注释）。
func compactionOrigin(options prepareOptions, state *task_context.TaskExecutionState) string {
	if options.swapAnchor > 0 {
		return model.CompactionOriginAuto
	}
	if !options.forceCompact {
		return model.CompactionOriginAuto
	}
	if state.Status != model.TurnProgressing {
		return model.CompactionOriginExplicitAfterTurn
	}
	return model.CompactionOriginExplicit
}

// compactionSoftLine 返回压缩的**软线**：limits.context_soft_percent × 生效预算
// （budget.Budget，已扣固定装配）。它有且仅有两处语义消费者（同一判据只算一次）：
//
//  1. 回合收尾的异步被动压缩触发判据（MaybeScheduleAsyncCompaction）：对话流
//     阀门 ≥ 软线即后台制备，不等硬线/到顶；
//  2. 同步自动压缩的**有效性校验**：压缩落点（保留窗口 + 固定开销）必须低于它，
//     这一轮才算换来了可用余量。
//
// 基数必须与硬线同源（ForFixed 后的 budget.Budget），不能再用
// seelectx.ContextWindowPolicy 按未扣 fixed 的旧基数重算：固定装配（system +
// 工具 schema）变厚时，旧基数会把软线抬到硬线上方，异步压缩就会被同步硬线抢先、
// 退化成「到顶才压」。budget.SoftThreshold 2026-09-30 起是「报表用的硬线同值」，
// 只服务展示，不能拿来做这两处判据。
func compactionSoftLine(budget task_context.ContextBudget) int {
	if budget.Window <= 0 {
		return budget.HardThreshold
	}
	if budget.Budget <= 0 {
		return 0
	}
	return budget.Budget * limit.Get().ContextSoftPercent / 100
}

func (c *Coordinator) prepareExecutionContextFor(sessionID, requestID, currentInput string, options prepareOptions) (out string, err error) {
	memoryQuery := currentInput
	// 异步兑换先于显式登记消费（D13-a 装配入口边界）：ready 物料在这里先兑，
	// 兑换后的低水位让本轮装配判据自然落线下。递归防护由状态机 swapping 态
	// 提供（兑换重演再次进入此处时 beginSwapAsync 返回 false）。显式登记的
	// 消费不受影响：重演 forceCompact=true，下方 if 分支不会取走登记。
	c.BeginAsyncSwapIfReady(sessionID, requestID)
	// 显式压缩的「下一条消息兑现」：没有执行纪元时登记的强压在这里取走，
	// 本次装配即按显式路径压缩（先压后发，压缩对本条消息立即生效）。
	if !options.forceCompact && c.consumePendingForceCompact(sessionID) {
		options.forceCompact = true
	}
	if _, err := c.rejectOversizedToolResults(sessionID, task_context.DefaultToolResultLimit()); err != nil {
		return "", err
	}
	// 工作打点表与环境块均为动态只读背景块，合并包裹在 <system-reminder>
	// 中置于用户输入之前，保持用户真实原话始终位于该消息最末尾（近因焦点）。
	// 两块都不落历史、不参与压缩，也都不进入稳定的 system 前缀。
	workTable := c.workTable(sessionID)
	environment := ""
	if c.environment != nil {
		environment = c.environment(sessionID)
	}
	visibleTools := c.Deps.Runtime.VisibleTools(context.Background())
	tools := c.frozenToolsFor(sessionID, visibleTools)
	diffWork, diffEnv := c.diffTailBlocks(sessionID, workTable, environment)
	currentInput = composeRequestTail(currentInput, diffWork, diffEnv)
	budget := task_context.ContextBudgetFor(c.Deps.Runtime)
	existing := c.sessionHistory(sessionID)
	c.ViewMu.RLock()
	systemPrompt := c.prompts.SystemPromptForActiveTaskLockedFor(sessionID)
	c.ViewMu.RUnlock()
	systemPrompt = withToolsSentinelRule(systemPrompt)
	c.setSessionSystemPrompt(sessionID, systemPrompt)
	// 阀门口径（用户口径 2026-10-31）：先把压缩动不了的固定装配（引擎级 system
	// 前缀 + 工具 schema）量出来，预算按「(上下文预算 − 非上下文 token) × 占比」重算。
	// 占比是**非保护窗口**的占比，所以先扣 fixed 再乘比例——不是先算死一个含固定
	// 装配的常数再取百分比（那样 system 越厚，判据线被顶得越穿，能对话的空间是假的）。
	// 之后的 retain 决策、软/硬线、目标线、单条限额与阀门全部读这一份 budget。
	fixedTokens := c.tasks.CountFixedTokens(systemPrompt, tools)
	budget = budget.ForFixed(fixedTokens)

	runtimeModel := c.Deps.Runtime.Model()
	c.ViewMu.Lock()
	state := c.tasks.CurrentTaskExecutionFor(sessionID)
	if state == nil || state.RequestID != requestID {
		c.ViewMu.Unlock()
		if options.decision != nil {
			options.decision.NoEpoch = true
		}
		return currentInput, nil
	}
	// plan 帧的**记录时刻**是"计划状态写入那一刻"（SetPlanStateLocked / restore /
	// plan_load / 终态镜像，见 kernel/task/plan_frame.go）。这里补一次兜底收敛：
	// 计划状态被直接写进快照（迁移期宿主/测试/外部装载）时没有写入点可挂，就在
	// 装配前把差异补落成一条事件——内容没变则一条不发（幂等）。
	//
	// 位置必须在事件快照之前：帧要在本轮请求里可见，且只在本轮出现一次。
	if recorder, ok := c.tasks.(interface{ RecordPlanFrameForLocked(string) bool }); ok {
		recorder.RecordPlanFrameForLocked(sessionID)
	}
	world := c.prefixWorld(sessionID)
	// TranscriptFor 已返回独立深拷贝，调用方只读消费，不再叠加第二份整切片复制。
	events := c.tasks.TranscriptFor(sessionID)
	events = excludeCurrentInputEvent(events, requestID, currentInput)
	// 累积上下文的绝对起点：上一次压缩已经覆盖的 transcript 前缀不再回填。
	// 判据、保留窗口与装配都从同一起点往后看——否则每次装配都把已折出的前缀
	// 重新算进“全量累积”，长会话稳定越线、每回合重新压一次。
	retainedFrom := 0
	if state.ContextRetainedFrom > 0 && state.ContextRetainedFrom <= len(events) {
		retainedFrom = state.ContextRetainedFrom
	}
	accumulated := events[retainedFrom:]
	// 门禁进度：显式路径（/compact、compact_context）在动第一个重活之前就开轮，
	// 并立刻发起手帧——从"按下回车"到"判据关收口"之间要跑两次全量请求估算
	// （原始累积上下文 + 引擎缓存峰值），是整轮里最长的一段；没有这帧，界面在这
	// 段时间里完全空白（用户看到的是"按了没反应"，然后突然冒出一条已完成的压缩
	// 记录，于是合理地怀疑"只有前端、后端没接线"）。
	//
	// 自动路径提前不了：要不要压缩正是这次估算的结果。显式路径可以——fold 判据里
	// forceCompact 恒为真（fold := ... || options.forceCompact），所以这里开轮与
	// 下方 `if fold` 一定配对，"没压缩"的轮次不会为不存在的事发进度。
	//
	// 起手帧的版本号此刻还不存在（新版本在下方 newCheckpoint 里定稿），发 0 表示
	// "未定"；判据关收口时用 setVersion 补正，绝不先猜一个版本号。
	var progress *compactionProgress
	var recorded bool
	if options.forceCompact {
		progress = c.startCompactionProgress(sessionID, requestID, 0, compactionOrigin(options, state))
		progress.begin()
		defer func() { progress.settle(err, recorded, "") }()
	}
	// 正常装配直接使用 truth[retained_from:]。L1 键与水位连续时只把新增
	// transcript 事件追加到派生快照，不再每次重切完整历史。达峰判定仍以
	// 未压缩的 truth 为准；缓存里的 in-flight 尾巴单独计价，避免把尚未落成
	// transcript 的 tool_call 单元漏出预算峰值。
	keyMaterials := PrefixKeyMaterials{
		System: systemPrompt, Tools: tools, RetainedFrom: retainedFrom,
	}
	contextKey := BuildPrefixKey(keyMaterials, world, 0)
	contextL1, l1Hit := c.resumeContextL1(sessionID, contextKey, events, retainedFrom)
	var fullContext []contract.EngineMessage
	var rawTokens int
	allContextTokens := 0
	directTruth := false
	// truthTruncated 报告这次选窗是否真的丢掉了已定稿的协议单元（而不是仅仅
	// 跳过了头部那些成不了单元的内部行）。只有它为真时才允许"冷 L1 未命中"
	// 触发强制折叠——见下方 fold 判据与 transcriptWindowTruncated。
	truthTruncated := false
	if l1Hit {
		fullContext = append([]contract.EngineMessage(nil), contextL1.Messages...)
		rawTokens = contextL1.Tokens + c.requestTailTokens(currentInput, tools)
		// 引擎在 L1 之后还可能持有本轮新生成、尚未成为 truth 的工具轮。
		// 前缀仍由 L1 保证；这里只给有界后缀补 token 峰值，不重扫整段历史。
		base := contextL1.ReuseBaseMessages
		if base < 0 || base > len(contextL1.Messages) {
			base = len(contextL1.Messages)
		}
		if len(existing) > base {
			rawTokens -= c.historyTokens(contextL1.Messages[base:])
			rawTokens += c.historyTokens(existing[base:])
		}
		allContextTokens = contextL1.TruthTokens
	} else {
		// 未命中时仍用同一把 token 尺子判断这条 truth 是否能完整装下；能装下
		// 才走全量直切，装不下时沿用有界尾窗/压缩边界决策。
		windowStart := 0
		fullContext, windowStart = task_context.TranscriptTailWindowBy(
			accumulated, budget.Budget, 0, c.transcriptUnitTokens,
		)
		directTruth = windowStart == 0
		// 选窗返回的 windowStart 是**原始事件下标**，不是"truth 被截断"的判据：
		// 窗口之前可能有成不了协议单元的事件（未定稿的孤立 user 行、工具集哨兵等
		// 内部行），跳过它们不影响一条已定稿轮次。用 windowStart>0 代替"装不下"，
		// 会在"根本没有可折叠单元"和"首轮只有哨兵"时误触发下面的强制折叠，
		// 让 prefix_key 的 compact_seq/memory_epoch 无故推进（L1 每轮失效）。
		truthTruncated = windowStart > 0 && c.transcriptWindowTruncated(accumulated[:windowStart])
		if directTruth {
			fullContext = task_context.TranscriptEventMessages(accumulated)
		}
		rawTokens = c.tasks.CountRequestTokens(systemPrompt, fullContext, currentInput, tools)
		if cacheTokens := c.tasks.CountRequestTokens(systemPrompt, existing, currentInput, tools); cacheTokens > rawTokens {
			rawTokens = cacheTokens
		}
		allContextTokens = c.tasks.CountRequestTokens("", fullContext, "", nil)
	}
	currentInput = c.protectOversizedCurrentInputLocked(sessionID, requestID, currentInput, budget)
	// 压缩策略输入（同一份 window 配置段，框架侧 WindowPolicy 与这里共用）：
	//
	//	软压缩 = provider 比例阈值（limits.context_soft_percent，默认 95%）+ 保留窗口规则
	//	         保留前缀 = min(token1, token2)，token1 = 配置里硬编码的
	//	         保留窗口 token 数（未配置回退账号上下文窗口），
	//	         token2 = ratio × all_context（全量上下文 token 数）；
	//	         窗口外部分尽数交给 compact_context 压缩。
	//	硬压缩 = all_context ≥ window.force_compact_tokens（必须自主压缩，
	//	         不再等比例阈值：长任务下比例阈值可能永远不触发）。
	windowConfig := context_control.Current()
	hardCompact := windowConfig.MustCompact(allContextTokens)
	// 保留窗口决策（③ 的边界）提前到判据之前：它的值就是「压缩后整条请求最多能到
	// 哪」，判据要拿它做下面的**幂等/有效性校验**。纯算术 + 一次配置读取，提前
	// 计算不改变任何既有语义（下方压缩分支直接复用这一份，不再重算第二遍）。
	retain := retainWindowDecision(windowConfig, allContextTokens, budget, limit.Get().ContextRetainFloorPercent)
	// 有效压缩的落点线：压缩后的整条请求必须回到 limits.context_soft_percent 以下。
	// 注意 budget.SoftThreshold 自 2026-09-30 起与硬线同值（报表口径），不能拿来
	// 做这条校验——否则「落点仍贴着硬线」会被误判成有余量，下一轮以同一个数字
	// 再越线（2026-09-29 现场：3.5 分钟落 3 条压缩记录）。
	softLine := compactionSoftLine(budget)
	// 固定开销 = 整条请求估算 − transcript 一侧估算：system 稳定层 + plan 上下文 +
	// 工具 + 当轮输入。这部分**不参与压缩**，因此它独立于保留窗口决策存在。
	requestOverhead := rawTokens - allContextTokens
	if requestOverhead < 0 {
		requestOverhead = 0
	}
	// 阀门口径（用户口径 2026-10-31）：阀门只判**对话流**——历史协议单元 + 当轮输入。
	// 固定装配（引擎级 system 前缀 + 工具 schema）压缩根本动不了它，把它算进阀门
	// 等于让不可压缩的部分去挤可压缩的部分：system 一旦变长，判据就变成不可满足
	// （现场：instructions.md 多 15 行让 estimated 落在 6168~6282、预算 6144，
	// 压缩怎么折都回不到线下，11 条集成用例被判死轮）。
	// CountRequest 依旧是"真发出去多少"的观测口径（报表 + 物理窗口兜底用）。
	// 固定装配（system 前缀 + 工具 schema）已在函数入口量过，budget 也按它重算过；
	// 这里直接用入口那份 fixedTokens，不再重复计数。
	// valve 把"整条请求估算"换算成阀门口径（扣掉固定装配）。用完即算，
	// 不缓存：estimated 在压缩分支里会被替换，缓存值会变成压缩前的旧数。
	// valve 把"整条请求估算"换算成阀门口径（扣掉固定装配）。用完即算，
	// 不缓存：estimated 在压缩分支里会被替换，缓存值会变成压缩前的旧数。
	// 判据实现单一化：比例与扣减逻辑在包级 valveTokens（触发判据与装配判据
	// 共用，禁止第二份）。
	valve := func(total int) int {
		return valveTokens(total, fixedTokens)
	}
	// 对话流里 transcript 之外的那部分（当轮输入等）：保留窗口只覆盖 transcript
	// 一侧，落点校验要把这部分加回来才与阀门同口径。
	streamInput := valve(rawTokens) - allContextTokens
	if streamInput < 0 {
		streamInput = 0
	}
	// 压缩判据（四条，命中任一条即压缩）：
	//	① 同步自动路径的唯一阈值：rawTokens ≥ budget.HardThreshold（2026-09-30 起
	//	   同步路径取消软线提前量：压缩会改写请求前缀，provider 的前缀缓存整段作废，
	//	   折回来的余量不值得付这份代价——同步兜底只在真的逼近上限时折一次）。
	//	   注意：被动异步路径在回合收尾按软线触发（见 MaybeScheduleAsyncCompaction /
	//	   compactionSoftLine），不在这里；同步硬线只是它未及兑换时的兜底。
	//	② 冷 L1 且 truth 真被截断：L1 快路径不可复用时，若这条 truth 的已定稿
	//	   轮次确实装不下（不是"头部有非单元事件"），直接把越线历史折成有界帧，
	//	   而不是悄悄丢掉最旧的轮次等硬阈值。判据是 truthTruncated，不是
	//	   windowStart>0——后者把所有非单元事件都算成截断；
	//	③ 硬阈值：all_context ≥ window.force_compact_tokens（必须压，不等比例）；
	//	④ 显式路径：options.forceCompact（/compact、compact_context）——用户/模型
	//	   明确要求现在就压缩时**不设阈值前提**（"还没到线"不是拒绝理由）。
	// 触发线与阀门同口径：只有**对话流**逼近硬线才折。用全量请求当触发线，固定
	// 装配会把线顶过去（新口径下硬线是"可用空间 × 98%"，量全量等于每轮都越线）。
	fold := valve(rawTokens) >= budget.HardThreshold || (!l1Hit && truthTruncated) || hardCompact || options.forceCompact
	// ── 幂等/有效性校验（自动路径压缩）────────────────────────────────────
	//
	// 压缩只裁 transcript 一侧，装配又把**整条请求**收口到保留窗口决策的落点上
	// （见 fitExecutionHistory：target = retain.Retained 时判的是全量请求估算）。
	// 于是「这次压缩之后请求能到哪」= retain.Retained + 固定开销，而上限是
	// retain.Retained（装配保证 ≤ target）。落点不落到判据线以下时，这次压缩换不来
	// 任何余量：下一轮达峰判据会以同一个数字再越线，于是**同一个会话每一轮都压
	// 一次**——现场（2026-09-29 21:19~21:23，同一会话 3.5 分钟内落 3 条记录，
	// 帧区间每次都从 message-1 起、`estimated_tokens` 贴着软线）。
	//
	// 此时不压缩，把额度留给硬线/自主压缩那条真能把请求压下去的路径（它折的是
	// 帧而不是 transcript，因此不受这条上限约束）。判据事实照旧进判据关的 Detail
	// 与终局 Detail，读进度的人能自答"为什么这次没压"。
	//
	// 判据线是**软线**（limits.context_soft_percent），不是 budget.SoftThreshold：
	// 后者 2026-09-30 起被定义成「报表用的硬线同值」，拿它比较会让这条校验
	// 形同虚设（落点贴着硬线也判成有余量）。
	//
	// 显式要求（/compact、compact_context）、硬线与维护入口**不受此校验约束**：
	// 它们分别是"用户/模型现在就要求压"、"必须压"与"这次调用就是要折出 checkpoint"
	// 的语义，跳过即违约。
	ineffectiveCompact := fold && !options.forceCompact && !options.maintenanceCompact && !hardCompact &&
		retain.Retained+streamInput >= softLine
	// ── 没有模型读后感就不折 ──────────────────────────────────────────────
	//
	// 一帧的价值分配是「元数据 + 模型读后感」（见 compaction_frame.go 的文件头）：
	// 缺了读后感的一帧对检索毫无用处，而压缩本身会改写请求前缀、把 provider 的
	// 整段前缀缓存作废。因此当这次压缩注定落成**本地确定性压缩**（生效配置里压缩处
	// 厚摘要开关关闭、QuickChat 装配失败、或这条链路结构上不注入摘要器）时，正确的
	// 动作是**不折**：上下文原样 append、压缩栈顶不动，只把这次判据如实留痕。
	//
	// 用户口径（2026-10-01）：只有出了读后感才折上下文、才更新 compact stack top。
	// 判据走窄可选探针（compactionSummaryProbe）：未实现它的 fake/harness 与不关心
	// 摘要的宿主返回"可用"→ 行为与改动前完全一致。
	noSummary := fold && !c.compactionSummaryAvailable()
	// 自动路径按 progress epoch 节流（同一批进展只压一次）；显式路径与硬压缩
	// 不受节流挡下（用户/模型明确要求时不接受"等下一批进展再说"，硬阈值必须压）。
	//
	// 额外放行"本执行还没有任何压缩记录"（len(ContextCompactions) == 0）：会话/执行的
	// 第一次压缩必须留痕。progress epoch 与 CompactedEpoch 的初值都是"未开始"语义，
	// 只看"两值不等"会把首轮压缩判成本纪元已压过——前三关照跑（进度报表都出来了）、
	// 却不落记录不落帧，用户看到"压缩了"却查不到压了哪段。首压留痕，同纪元后续再挡。
	newCheckpoint := fold && !ineffectiveCompact && !noSummary && (options.forceCompact || hardCompact ||
		state.CompactedEpoch != state.ProgressEpoch || len(state.ContextCompactions) == 0)
	// 版本推进**推迟**到「这次压缩到底有没有模型读后感」落定之后（见下方的实测
	// 读数闸）：判据命中但重放拿不到读后感时这次压缩不会发生，推进版本会在版本史
	// 上留下一次并不存在的压缩。这里只算出候选版本——checkpoint 正文本来就不含
	// 版本号，候选值先写进去，读数把它否掉时在锁外改回旧值即可。
	checkpoint := c.tasks.BuildTaskCheckpointLocked(state)
	candidateVersion := state.ContextVersion
	if newCheckpoint {
		candidateVersion++
	}
	checkpoint.Version = candidateVersion
	// 压缩来源在压缩这一刻判定一次：进度面与压缩记录必须写同一个 origin，两处
	// 分别采样 status 会让同一次压缩对不上号。
	origin := compactionOrigin(options, state)
	summary := state.ContextSummary()
	planMessage := c.planContextMessageLocked(sessionID)
	c.ViewMu.Unlock()
	c.syncMemoryEpoch(sessionID, memoryQuery, world.CompactSeq)

	// 门禁进度：只有真的要压缩才开一轮。"没有纪元、登记为下一条消息兑现"与
	// "未达判据"都不是压缩进行中——为没发生的事画进度条，比没有进度条更糟。
	// 显式路径的轮次已在估算之前开好（见上），这里只补正版本号。
	if fold {
		if progress == nil {
			progress = c.startCompactionProgress(sessionID, requestID, checkpoint.Version, origin)
			defer func() { progress.settle(err, recorded, "") }()
		} else {
			// 起手帧发出时新版本号还没定稿（发的是 0=未定）：判据关收口时补上，
			// 否则进度条上的 #N 会缺一截，或者对到上一条压缩记录上。
			progress.setVersion(checkpoint.Version)
		}
		// 判据关在保留窗口决策**之后**收口：这一关的事实就是"拿什么数字比的"
		// ——判据量 + 保留窗口决策（含保护区下限），两者同源、同一次采样
		// （all= 由保留窗口决策给出，不在这里重复一份同值事实）。
		progress.gate(CompactionGateJudge, fmt.Sprintf("compared=%d soft=%d hard=%d overhead=%d ineffective=%t %s",
			rawTokens, softLine, budget.HardThreshold, requestOverhead, ineffectiveCompact, retain.Terse()))
	}

	// ── 读过再折：把「这次有没有模型读后感」从结构判断升级成实测读数 ────────
	//
	// compactionSummaryProbe 只回答「摘要器装没装」——一次**结构**判断。现场真正
	// 的事故是「装好了、重放调用却在运行时失败」：两次尝试全挂，chapter2 落回本地
	// 确定性压缩（summary_source=local）。旧路径要等到推帧（发生在
	// replaceSessionHistory **之后**）才知道这件事，那时 agent 的上下文已经被换成压缩
	// 窗口——一帧只有元数据、对检索毫无用处，却把上文顶掉了。
	//
	// 用户口径（2026-10-02）：压缩只是压缩失败的一条记录，失败的压缩不该覆盖 agent
	// 已经看见的上下文；只有压缩成功（有 llm 读后感返回）才让 agent 从新的 compact
	// 栈顶开始上下文。因此读数提到压缩**之前**：读不到 → 这次不折（noSummary），
	// 上下文原样 append、不推栈顶、不落记录，只留一条失败痕；读到了 → 摘要随推帧
	// 带下去（PrecomputedSummary），同一次压缩不重复调用模型。
	//
	// 探针缺省（fake/harness、不接摘要的宿主）→ attempted=false，行为与改动前逐位
	// 相同：判据照常折、推帧照常推。
	precomputedSummary := ""
	// precomputedSource / precomputedNote 与 precomputedSummary 同生共死：只带正文
	// 不带来源，推帧就只能猜一个 source（旧代码一律写 replay），"读数闸这次其实没
	// 拿到模型读后感"这件事就再也读不出来了——而它是"压缩看起来成功、帧却是空
	// 骨架、模型为什么没被叫到又查不到"的全部成因（用户口径 2026-10-04）。
	precomputedSource := ""
	precomputedNote := ""
	readbackNote := ""
	// readbackError 是读数闸这次留下的**报错证据**（调用失败时的真实错误，或落回本地
	// 确定性压缩时的降级原因＋底层报错）。它与 readbackNote 分工不同：readbackNote 进
	// 门禁的瞬态进度（6 秒后撤条），readbackError 进**失败痕的 note**——失败痕是"这次
	// 为什么压不成"的唯一持久证据，而"读数闸报了什么"无法从记录的其它字段反推：只写
	// 一个 no_model_summary，读者拿不到下一步该查什么的线索（用户口径 2026-10-04）。
	readbackError := ""
	if options.precomputedSummary != "" {
		// 异步兑换重演：摘要物料已在 Phase A 实测取得（D3），这里直接带下去，
		// 不再调用模型——同一次压缩只有一次模型调用。
		precomputedSummary = options.precomputedSummary
		precomputedSource = options.precomputedSummarySource
		precomputedNote = options.precomputedSummaryNote
	} else if fold && !ineffectiveCompact && !noSummary && len(accumulated) > 0 {
		// 重放素材与推帧同源（同一个实现 replayMaterialFor）：引擎历史为空**或只剩
		// system 前缀、没有对话正文**时改取本次装配的 fullContext。判据与成因见
		// replay_material.go 的文件注释（2026-10-12 现场：素材非空却无正文，模型
		// 回一句元回答，还被记成 summary_source=replay）。
		replayMaterial := replayMaterialFor(existing, fullContext)
		if receipt, attempted := c.readbackCompactionSummary(sessionID,
			task_context.TranscriptEventMessages(accumulated), replayMaterial); attempted {
			if receipt.hasModelSummary() {
				precomputedSummary = receipt.Summary
				precomputedSource = receipt.SummarySource
				precomputedNote = strings.TrimSpace(receipt.SummaryNote)
			} else {
				noSummary = true
				readbackError = strings.TrimSpace(receipt.SummaryNote)
				readbackNote = fmt.Sprintf("readback=no_model_summary source=%q note=%q",
					receipt.SummarySource, receipt.SummaryNote)
			}
		}
	}
	if noSummary && newCheckpoint {
		// 读数把这次压缩降级成「压缩失败」：不推进候选版本、不留 checkpoint。
		newCheckpoint = false
		checkpoint.Version = state.ContextVersion
	}

	systems := RetainedSystemHistory(c.sessionHistory(sessionID))
	// 压缩留下的保留窗口是 transcript 的**后缀**，已由 accumulated 从头重建；
	// 保留段只留 system 前缀，避免窗口内容与累积段重复计入。
	if retainedFrom > 0 {
		systems = RetainedSystemOnly(systems)
	}
	// 保留前缀窗口（软压缩）：min(token1, token2)，见上方 windowConfig 注释。
	// 窗口外部分尽数送进 compact_context；保留窗口按完整协议单元边界收敛
	// （单元不可拆分），因此不再叠加配置单元上限做第二次截断。
	// 无效压缩（幂等校验命中）不压缩：装配照常走未压缩路径，保留窗口决策这一轮
	// 不参与落点（target 仍是全量预算）。
	compacting := fold && !ineffectiveCompact && !noSummary
	// ── 压缩失败：判据命中了，但这次压不下去 ────────────────────────────────
	//
	// 两种成因分开记，读者据此知道下一步该查什么：
	//   no_model_summary —— 拿不到模型读后感（摘要器未装配 / 重放调用失败）；
	//   ineffective_compact —— 压缩落点够不到判据线（幂等/有效性校验），折了也白折。
	//
	// 共同后果只有一句话：**这次什么都没动**。上下文原样 append、compact stack top
	// 不动、上下文版本不推进。no_model_summary 留一条失败痕（见下方 A 段的失败
	// 记录）；无效压缩是判据前置的主动跳过，只进瞬态进度，不写压缩列表。
	compactionFailure := ""
	// 只有「真的尝试过、但拿不到模型读后感」才算失败并留痕。无效压缩是**判据
	// 前置的主动跳过**（模型都没被叫到），它只进瞬态进度；把它写成失败痕会让
	// 每一次达峰都往压缩列表里追加一条记录，正是「无余量压缩不幂等」的成因。
	if fold && !compacting && noSummary {
		compactionFailure = CompactionFailureNoModelSummary
	}
	target := budget.Budget
	switch {
	case compacting:
		if retain.Retained > 0 {
			target = retain.Retained
		}
	case compactionFailure != "":
		// 压缩失败时装配上限换成 **provider 真实窗口**：这是模型物理上能收下的最大量。
		// 按内部安全线（budget = 窗口 − 输出预留 − 安全预留）截断会把**本来装得进窗口**
		// 的旧轮次悄悄丢掉——用户口径（2026-10-02）：压缩失败时原始上下文继续存在，
		// 模型仍然直接看到原来的上下文，不需要 search_history 也能知道之前的会话历史。
		// 安全线以下的那点余量本来就是"留给下一轮压缩"的，这次压不成，余量也就没有意义。
		// 阀门口径下 target 是**对话流**的上限：物理窗口扣掉固定装配与输出预留，
		// 才是对话真正还能占的空间。直接把 budget.Window 当流上限会让
		// fixed + stream 一起越过 provider 窗口。
		if ceiling := budget.Window - budget.OutputReserve - fixedTokens; ceiling > target {
			target = ceiling
		}
	}
	// transcript 压缩区间的记事基准：累积模式可能丢掉已覆盖前缀，记录边界
	// 时用原始 events（未裁剪）＋丢弃条数还原绝对下标。
	transcript := events
	windowEvents := accumulated
	discardedEvents := 0
	if !compacting {
		// 累积模式：保留段（稳定前缀 + 已定稿轮次）已覆盖 transcript 前缀，
		// 只追加保留段之后的新事件（append-only，字节稳定）。
		if covered := retainedContextEventCount(systems); covered > 0 {
			if covered < len(windowEvents) && !retainedMatchesTranscriptPrefix(systems, windowEvents) {
				// 冷恢复只装载了尾部窗口：保留段是 transcript 的**后缀**而
				// 非前缀（retainedMatchesTranscriptPrefix=false）。此时按
				// “已覆盖 covered 条事件”跳过会得到 [tail]+[middle] 的
				// 重排与重复（恢复后首个请求上下文顺序 != 会话顺序，前缀
				// 字节不稳定 → 缓存无法命中）。回退为从完整 transcript
				// 按原序重建：保留段只留 system，事件不裁剪。
				systems = RetainedSystemOnly(systems)
			} else if covered < len(windowEvents) {
				discardedEvents = covered
				windowEvents = windowEvents[covered:]
			} else {
				windowEvents = nil // 全部事件已被保留段覆盖：本次无需追加
			}
		}
	}
	var assembled []contract.EngineMessage
	var retainedWindowFrom int
	var estimated int
	// L1 是前缀缓存，不是物理窗口豁免：缓存整体加上固定装配已经超过 provider
	// 可接收上限时，必须丢弃这次命中并按 truth transcript 重新装配。否则压缩失败
	// （例如宿主拿不到读后感）的回合会直接复用超窗缓存，在下面的物理窗口门禁被拒，
	// 明明还有可裁剪的历史却把会话卡死。
	if l1Hit && !compacting {
		if ceiling := budget.Window - budget.OutputReserve; ceiling > 0 && rawTokens > ceiling {
			l1Hit = false
		}
	}
	if l1Hit && !compacting {
		assembled = append([]contract.EngineMessage(nil), contextL1.Messages...)
		estimated = rawTokens
	} else if options.swapAnchor > 0 {
		// 异步兑换锚定装配（v2 Phase B）：折区间锚定在 Phase A 制备时刻的
		// transcript 边界——摘要物料只覆盖 [retainedFrom..swapAnchor]，锚点
		// 之后（制备期间增长）的尾部事件**全部保留**（D5：append-only 保证
		// 折区间内容未变，尾部原样在历史里）。retainedWindowFrom 返回锚点
		// 相对偏移，compressedTo（:1048 处推导）因此自然等于锚点。
		anchorOffset := options.swapAnchor - retainedFrom - discardedEvents
		if anchorOffset < 0 {
			anchorOffset = 0
		}
		if anchorOffset > len(windowEvents) {
			anchorOffset = len(windowEvents)
		}
		assembled = append(RetainedSystemOnly(systems),
			task_context.TranscriptEventMessages(windowEvents[anchorOffset:])...)
		retainedWindowFrom = anchorOffset
		estimated = c.tasks.CountRequestTokens(systemPrompt, assembled, currentInput, tools)
	} else {
		assembled, retainedWindowFrom, estimated = c.fitExecutionHistory(
			systemPrompt, systems, planMessage, windowEvents,
			currentInput, tools, target, compacting, 0, directTruth,
		)
	}
	// 自主压缩（探测即主动触发）：装配结果一旦逼近硬阈值（limits.context_hard_percent，
	// 默认 98%），说明
	// 可变 transcript 已经压不动——此时立刻压缩为有界 checkpoint 帧（稳定
	// system 前缀 + 任务证据摘要 + plan + 当前输入），而不是把贴着上限的历史
	// 发出去、等下一次超过全量预算再兜底。触发点是"探测到接近上限"，不是
	// "已经超限"：主动压缩给下一轮留出确定余量，也避免在窗口边缘反复抖动。
	//
	// 原始轮次仍完整留在会话存储里，模型需要细节时按结果引用/分页回读；
	// 只有压缩形态自身仍超全量预算（如 system 指令自身超窗口）才拒绝发送。
	// 自主压缩是**最后一道**压缩，它和普通压缩折出的是同一种帧（元数据 + 读后感），
	// 因此「没有模型读后感就不折」这条口径同样管它：缺了读后感的一帧对检索无用，却会
	// 改写请求前缀、把 provider 的整段前缀缓存作废。此前只有 newCheckpoint 与
	// compacting 带了 noSummary 闸，这条路径漏了 —— "没有读后感"的宿主仍会被自主压缩
	// 推出一帧并落下记录（用户口径 2026-10-01 要求不折、不推栈顶、不落记录）。
	// 自主压缩是兜底，只有两种现场值得把整段 transcript 换成 checkpoint：
	//   ① 装配结果已经装不进全量预算（不发就得拒绝发送）；
	//   ② 这一轮真的折过有界窗口（compacting），窗口形态仍贴着硬线。
	//
	// 若本轮因为「无余量」被跳过、而请求本身仍在预算内，触发它的只是固定开销
	// （system/plan/工具）贴着硬线：折掉少量 transcript 既换不来余量、又丢掉
	// 完整前缀——不是兜底，是误伤（运行中/冷恢复只剩最后一轮的现场）。
	autonomous := false
	// 锚定兑换禁用自主压缩兜底：autonomous=true 会把 compressedTo 改写成
	// len(transcript)（:1049-1051），破坏「折区间 = 摘要物料覆盖区间」的锚定
	// 契约。锚定场景下 estimated 本就该低于线（兑换正是为降水位）。
	if options.swapAnchor == 0 && !noSummary && (valve(estimated) > budget.Budget || (compacting && valve(estimated) > budget.HardThreshold)) {
		if compressed, compressedTokens, ok := c.compressExecutionHistory(systemPrompt, systems, summary, planMessage, currentInput, tools, budget); ok && compressedTokens < estimated {
			assembled, estimated, autonomous = compressed, compressedTokens, true
		}
	}
	// 本次压缩覆盖到的 transcript 绝对边界：普通压缩 = 已折出前缀的终点
	// （保留窗口从它开始），自主压缩 = 整个 transcript 都被 checkpoint 替代。
	// 记录区间与下一回合的累积起点都读这一份事实，不再各自重算。
	compressedTo := retainedFrom + discardedEvents + retainedWindowFrom
	if autonomous {
		compressedTo = len(transcript)
	}
	// 四区显式化（《压缩四区模型》① ② ③ ④ + 当轮输入）：分区、各区 token 数与
	// 来源来自**装配结果本身**，判据量与保留窗口决策同一次采样写入。门禁 Detail
	// 与帧正文的四区区块都读这一份 layout —— 报表口径与判据口径因此不可能分叉。
	layout := c.buildContextLayout(systemPrompt, assembled, currentInput)
	layout.Retain = retain
	layout.ComparedTokens = rawTokens
	layout.EstimatedTokens = estimated
	layout.SoftThreshold = budget.SoftThreshold
	layout.HardThreshold = budget.HardThreshold
	layout.Compacting = compacting
	// 用量读面留存（覆盖式）：四区 + 预算各线 + 差分工具 schema 同一份事实，
	// 读取面见 usage_view.go（判据与报表同一来源，不各算一份）。
	c.recordContextUsage(sessionID, contextUsageRecord{
		at:               time.Now(),
		zones:            layout.Zones,
		toolSchemaTokens: c.tasks.CountFixedTokens(systemPrompt, tools) - c.tasks.CountFixedTokens(systemPrompt, nil),
		budget:           budget,
		estimated:        estimated,
	})
	progress.gate(CompactionGateAssemble, fmt.Sprintf("assembled=%d stream=%d fixed=%d target=%d autonomous=%t %s",
		estimated, valve(estimated), fixedTokens, target, autonomous, layout.ZonesTerse()))
	// 物理窗口兜底：固定装配不进阀门，但整条请求仍不能超过 provider 真能收下的量
	// （窗口 − 输出预留）。这条只兜"真的发不出去"，不参与压缩有效性判断。
	if ceiling := budget.Window - budget.OutputReserve; ceiling > 0 && estimated > ceiling {
		return "", fmt.Errorf("%w: estimated=%d window_ceiling=%d fixed=%d stream=%d",
			ErrProviderContextBudgetExceeded, estimated, ceiling, fixedTokens, valve(estimated))
	}
	if valve(estimated) > budget.Budget {
		// ── 压缩失败不再把会话锁死（用户口径 2026-10-02）─────────────────────
		//
		// 现场：压缩失败（拿不到模型读后感）→ 上下文按口径原样留着 → 下一轮装配仍超
		// 安全线 → 这里返回 ErrProviderContextBudgetExceeded，会话被这句内部错误中断
		// （用户看到的 `provider context exceeds the safe token budget:
		// estimated=281424 budget=163616`）。而用户要的旅程是「压缩失败 → 留下失败记录
		// → 原始上下文继续存在 → 模型仍然直接看到原来的上下文，**不中断继续工作**」。
		//
		// 于是这里分两种情形：
		//   ① 压不下去（compactionFailure 非空）而**不可压缩的那部分自己还装得下**
		//      （system 指令 + 工具 schema + 当轮输入 + plan ≤ 预算）→ best-effort 发出。
		//      这是唯一还能让会话继续的选择：安全线是我们自设的余量（budget = 窗口 −
		//      输出预留 − 安全预留），估算器又是保守的（校准因子向上取整），"超安全线"
		//      不等于"provider 收不下"。
		//   ② 其余情形（不可压缩部分自己就超预算，或这次压缩没有失败）→ 照旧拒绝：
		//      那时任何压缩都救不了（例如 system 指令自身就超出窗口），发出去必然被
		//      provider 拒，拒绝优于把注定失败的请求送出去。
		if compactionFailure == "" {
			return "", fmt.Errorf("%w: stream=%d budget=%d fixed=%d estimated=%d",
				ErrProviderContextBudgetExceeded, valve(estimated), budget.Budget, fixedTokens, estimated)
		}
	}
	// 失败痕带上真实数字：读者据此判断该不该去调窗口/预留，而不是只看到一句
	// "压缩失败"。
	//
	// 位置说明（口径同步 2026-10-31）：这段原先是挂在上面 `valve(estimated) >
	// budget.Budget` 分支里的。新口径下 Budget = 窗口 − 输出预留 − 固定装配，
	// 于是「对话流超预算」与「整条请求超物理窗口」是同一个不等式——上面那条
	// 物理窗口兜底已经先一步返回，分支里的追加点永远不会被执行，失败痕因此
	// 只剩一句 no_model_summary。数字事实是失败痕**自身**的口径要求，不该
	// 依赖某条分支可达，所以提到这一层：只要这次留下失败痕就带数字。
	if compactionFailure != "" {
		compactionFailure += fmt.Sprintf(" estimated=%d budget=%d window=%d stream=%d fixed=%d",
			estimated, budget.Budget, budget.Window, valve(estimated), fixedTokens)
	}
	// err 也写进 note（用户口径 2026-10-04）：读数闸这次留下的报错证据接在**末尾**
	// ——失败痕是"这次为什么压不成"的唯一持久证据，而"读数闸报了什么错"无法从记录的
	// 其它字段反推（只写 no_model_summary，读者拿不到下一步该查什么的线索）。
	//
	// 位置说明：这里是 compactionFailure 定稿前最后一个追加点（数字事实之后），
	// 下游两个消费者因此看到同一份文本——落记录的失败痕 note 与带回调用方的
	// 回执 Failure（/compact 的 notice 读它）。报错原文是自由文本（可能含空格、
	// 引号、冒号），只有放在末尾才不必引号转义：前端按最后一个 ` error=` 之后
	// 取到结尾即原文。
	if compactionFailure != "" && readbackError != "" {
		compactionFailure += CompactionFailureNoteErrorMarker + readbackError
	}
	replacement := c.withInFlightTail(existing, assembled)
	if err := c.replaceSessionHistory(sessionID, replacement); err != nil {
		return "", fmt.Errorf("assemble provider context: %w", err)
	}
	if err := c.history.PrepareProviderHistoryFor(sessionID); err != nil {
		return "", err
	}
	progress.gate(CompactionGateReplace, fmt.Sprintf("messages=%d", len(replacement)))

	// ── 压缩落点的锁纪律：ViewMu 内只留内存提交，慢活一律在锁外 ─────────────
	//
	// 这一段原先是**单个** ViewMu 临界区里做完三件事：推进会话状态、推帧
	// （CompactionIndexPort → 前缀重放 DAG + 原文归档 + 压缩栈写盘）、帧正文落
	// 内容存储。第一件是微秒级内存操作，后两件是模型调用与磁盘 I/O。持锁做后两
	// 件有两个后果，都不是假想：
	//
	//	① 永久自锁：推帧会回调到装配根注入的实现（见 main.go 的
	//	   CompressedTurnArchiver）。它在 ctx 没有会话归属时读 app.Snapshot()，
	//	   而 Snapshot 要 ViewMu.RLock——同一个 goroutine 持写锁再取读锁，
	//	   RWMutex 不可重入 → 永久阻塞，没有超时、外部取消也进不来。观感是整块
	//	   交互面冻死：进度条停在 index 关之前（replace 3/7），/compact 不返回，
	//	   快照取不到（会话切不动、列表与右栏不刷新），新消息连队列都进不去。
	//	② 锁的持有时间 = 推帧耗时：软线压缩在回合里跑，于是**一个**会话的压缩
	//	   把它自己连同其它会话的提交、快照、切会话一起堵在这把全局锁上。与
	//	   2026-09-23 message 读路径那条教训同形（读路径持写锁做整段解码）。
	//
	// 因此切成三段：锁内提交状态（A）→ 锁外推帧与渲染（B）→ 锁内落存储与写记录
	// （C）。段间传递的都是值拷贝（记录、区间、帧输入），不把锁内对象的指针带出
	// 去；C 段写记录时由 task 域自己按 requestID 复核归属（回合已换人 →
	// recorded=false，与"记录门槛不满足"同一结论），不需要额外的锁内校验。
	c.ViewMu.Lock()
	state = c.tasks.CurrentTaskExecutionFor(sessionID)
	stateMatched := state != nil && state.RequestID == requestID
	var revision uint64
	// B/C 两段的材料：只有拿到执行纪元（stateMatched）且本轮要落记录时才有效。
	commitCompaction := false
	// failureRecorded 报告本轮是否落了一条**失败痕**（与 recorded 分开：失败痕不是
	// 一次压缩，不得被读成"这次压成了"，但它同样是可见面变化，要翻修订号并发快照）。
	failureRecorded := false
	compactedRange := task_context.TranscriptEventRange{}
	record := model.ContextCompaction{}
	reason := ""
	if stateMatched {
		counterName := c.tasks.TokenCounterName()
		updatedAt := time.Now()
		apply := func(locked *task_context.TaskExecutionState) {
			if locked != state {
				return
			}
			// 本次压缩后累积上下文的起点前移到新的保留窗口/checkpoint 边界；
			// 未压缩不动（保留窗口没有变化）。跨回合由 continuationTaskExecutionState
			// 继承，避免下一回合从 transcript 头部重新累积。
			if compacting || autonomous {
				locked.ContextRetainedFrom = compressedTo
			}
			locked.TokenAudit = model.TokenAudit{
				Model: runtimeModel, Counter: counterName,
				Budget: budget.Budget, SoftThreshold: budget.SoftThreshold, HardThreshold: budget.HardThreshold,
				TargetAfterCompaction: budget.TargetAfterCompaction, EstimatedPromptTokens: estimated,
				ActualPromptTokens: locked.TokenAudit.ActualPromptTokens, UpdatedAt: updatedAt,
			}
			// 版本推进在这里落定（上方读数闸把候选版本算好了，但只有这次压缩真的
			// 发生才写进 state）：拿不到模型读后感的压缩不该在版本史上留痕。
			if newCheckpoint {
				locked.ContextVersion = candidateVersion
				locked.CompactedEpoch = locked.ProgressEpoch
				checkpoint.Version = candidateVersion
			}
			// 自主压缩也开启一个新压缩纪元：checkpoint 版本前进，下一轮达峰判定
			// 与压缩记录不重复（压缩帧本身是动态尾部，不参与保留前缀）。
			if autonomous && !newCheckpoint {
				locked.ContextVersion++
				locked.CompactedEpoch = locked.ProgressEpoch
				checkpoint.Version = locked.ContextVersion
			}
		}
		if mutator, ok := c.tasks.(interface {
			MutateTaskExecutionFor(string, func(*task_context.TaskExecutionState)) bool
		}); ok {
			mutator.MutateTaskExecutionFor(sessionID, apply)
		} else {
			apply(state)
		}
		if autonomous && !newCheckpoint {
			// 进度面跟随同一个版本：判定关取数时自主压缩还没发生，不校正就会
			// 把进度条对到上一条压缩记录上。
			progress.setVersion(checkpoint.Version)
		}
		if newCheckpoint || autonomous {
			c.tasks.RememberCheckpointLocked(checkpoint)
			reason = "context_budget"
			if autonomous {
				reason = "context_budget_autonomous"
			}
			// 压缩区间（记录，不推算）：被压出保留窗口、送进 compact_context 的
			// transcript 前缀（compressedTo 在装配后、落记录前已定稿）。区间与记录
			// 都是**值事实**，在这里定稿后就可以安全带出锁外（B 段要用它渲染帧正文）。
			compactedRange = task_context.TranscriptPrefixRange(transcript, compressedTo)
			record = model.ContextCompaction{
				Version: checkpoint.Version, Reason: reason, Origin: origin,
				MessagesBefore:  len(existing),
				EstimatedTokens: rawTokens, CompactedAt: time.Now(),
				MessageFrom: compactedRange.MessageFrom, MessageTo: compactedRange.MessageTo,
				EventFrom: compactedRange.EventFrom, EventTo: compactedRange.EventTo,
			}
			commitCompaction = true
		} else if fold {
			// 压缩真的发生了（前三关照跑），但没有走到落记录：三条原因，都把事实
			// 写进终局 Detail——进度条不该走到一半就沉默，读者需要一个能自答的句号。
			if noSummary {
				// 没有模型读后感：这次压缩只会产出"元数据 + 无读后感"的一帧，对检索
				// 毫无用处，却会改写请求前缀、作废一段 provider 缓存。因此不折上下文、
				// 不推压缩栈顶，只把这次判据留痕（用户口径 2026-10-01 / 2026-10-02）。
				progress.skipOutcome(CompactFailed)
				skipReason := "reason=no_model_summarizer"
				if readbackNote != "" {
					// 读数闸命中：结构与配置都没问题，是这次重放**在运行时**没拿到
					// 模型读后感——两种成因给读者的下一步完全不同（查配置 vs 查调用）。
					skipReason = "reason=no_model_readback " + readbackNote
				}
				progress.skip("skipped=no_summary " + skipReason)
			} else if ineffectiveCompact {
				// 幂等/有效性校验命中：这次压缩的落点仍在软线之上（保留区 + 固定开销
				// ≥ 软线），折了也只是把同一件事再做一遍。跳过它，等硬线/自主压缩。
				progress.skip(fmt.Sprintf("skipped=ineffective_compact landing=%d soft=%d overhead=%d retained=%d all=%d",
					retain.Retained+requestOverhead, softLine,
					requestOverhead, retain.Retained, allContextTokens))
			} else {
				// 同一个 progress 纪元内已压过、且装配后估算未越硬阈值（走进来的
				// autonomous 为假）。
				progress.skip(fmt.Sprintf("skipped=epoch_throttled compacted_epoch=%d progress_epoch=%d context_version=%d",
					state.CompactedEpoch, state.ProgressEpoch, state.ContextVersion))
			}
			// ── 压缩失败留痕（用户口径 2026-10-02）──────────────────────────
			//
			// 压缩失败**只留痕**：判据命中了，但这次压不下去（拿不到模型读后感 /
			// 压缩换不来余量）。留痕此前只活在瞬态门禁进度里（成功终局 2.5s、失败
			// 终局 6.0s 后自动撤条）与显式入口的回执文本里，于是用户按完回车再抬头
			// 就查无实据——而这条旅程要的恰恰是「压缩失败 → **留下失败记录** →
			// 原始上下文继续存在 → 模型仍然直接看到原来的上下文」。
			//
			// 记录形状与成功记录同构，只是 Failed=true 且区间/帧字段恒空：它**不**
			// 参与保留窗口起点推导（EventTo=0）、**不**画对话区分界（MessageTo 空）、
			// 也**不**占用压缩栈的一格——它不是一次压缩，是"这次没折"的证据。
			//
			// 幂等：同一上下文版本 + 同一原因只留一条。失败会一直持续到某次压缩真的
			// 成功（那时版本推进），因此"每轮装配都追加一条失败痕"会把列表写成流水账。
			if compactionFailure != "" {
				failure := model.ContextCompaction{
					Version:         state.ContextVersion,
					Reason:          "context_budget",
					Origin:          origin,
					Failed:          true,
					Note:            compactionFailure,
					MessagesBefore:  len(existing),
					EstimatedTokens: rawTokens,
					CompactedAt:     time.Now(),
				}
				if !sameCompactionFailure(state.ContextCompactions, failure) {
					if c.tasks.RecordContextCompactionLocked(requestID, failure) {
						failureRecorded = true
						revision = c.view.BumpLocked()
					}
				}
			}
		}
	}
	c.ViewMu.Unlock()

	// ── B 段（锁外）：推帧 + 帧正文渲染 ────────────────────────────────────
	if commitCompaction {
		// 推帧：把这次折出保留窗口的区间推进会话压缩栈（窄可选能力，见
		// CompactionIndexPort）。**必须在渲染帧正文之前**——正文要嵌入回执
		// 里的 segment_id、摘要来源与降级原因，否则读帧的人只能看到"没有
		// 细筛入口"，而模型根本拿不到 read_compressed_turn 的入参。
		//
		// 溢出素材取 transcript[retainedFrom:compressedTo]：retainedFrom 之前
		// 的区间已被更早的帧覆盖（帧链自足），重复喂进去只会让检索命中两段
		// 同内容；自主压缩时 compressedTo = len(transcript)，即"尚未被任何帧
		// 覆盖的全部"。
		//
		// 重放素材（ReplayHistory）首选 existing——上一次真实请求的历史字节，
		// 与产出该请求是同一条装配路径（前缀重放靠它命中前缀缓存）。但它**在
		// 没有在飞请求时必然为空**：冷加载/刚清空的会话还没有物化引擎历史，
		// 而这类会话的压缩恰恰是最常见的一次（/compact、会话级维护身份、以及
		// 冷加载后第一条消息触发的自动压缩）。此时素材改取 fullContext——本次
		// 装配从 transcript 投影出的那份历史（"如果这次不压缩，就会发出去的
		// 对话内容"）。否则每一帧都落在 no-replay-material 上：帧里只有一句
		// "本次不调用模型"，模型从未被问到，而读帧的人无从知道差的就是这份素材
		// （2026-09-29 现场）。
		//
		// 2026-10-12 起判据从"空/非空"升级成"有没有对话正文"（replayMaterialFor）：
		// 现场 messages_before=1——引擎历史**非空但只剩 system 前缀**，回退不触发，
		// 素材里一个字正文都没有，模型回一句元回答还被记成 summary_source=replay。
		replayMaterial := replayMaterialFor(existing, fullContext)
		//
		// 未装配索引面与推帧失败都不中断装配（索引缺失是降级不是错误），
		// 但门禁 index 关与帧正文的 readback 段都要如实写出是哪一种。
		//
		// 这一步在锁外（见上方锁纪律）：DAG 可能做前缀重放厚摘要的**模型调用**，
		// 归档器要写盘，且接收侧实现是宿主任意代码——持 ViewMu 跑它既会把交互面
		// 冻住，也会被它回调取读锁而永久自锁。
		push := compactionIndexPush{}
		if compacting || autonomous {
			push = c.pushCompactionFrame(sessionID, requestID,
				task_context.TranscriptEventMessages(overflowEvents(transcript, retainedFrom, compressedTo)),
				replayMaterial, compactedRange, precomputedSummary, precomputedSource, precomputedNote)
			progress.gate(CompactionGateStackPush, push.gateDetail())
		}
		// 帧正文（同样在锁外渲染；纯函数，只读上面这份值事实）：快照只带 ref，
		// 前端按 ref 分页回读。此前帧正文只活在内存 engine history（回合收尾即
		// 被剔除）、摘要只进自主压缩的 wire 正文，前端因此"看得到压缩、看不到帧"。
		frame := compactionFrameBody(compactionFrameInput{
			Version:       checkpoint.Version,
			Reason:        reason,
			Origin:        origin,
			At:            record.CompactedAt,
			SegmentID:     push.SegmentID,
			SummarySource: push.SummarySource,
			// SummaryNote 只在"这次没有模型摘要"时有值：帧正文据此把 local 的三种
			// 来路（开关关闭 / 无重放素材 / 重放失败及其报错）分开写实。
			SummaryNote:  push.SummaryNote,
			Summary:      push.Summary,
			IndexError:   push.indexError(),
			IndexSkipped: push.Skipped,
			Range: compactionCompactedRange{
				MessageFrom: record.MessageFrom,
				MessageTo:   record.MessageTo,
				EventFrom:   record.EventFrom,
				EventTo:     record.EventTo,
				Label:       model.CompactionRangeLabel(record.MessageFrom, record.MessageTo, record.EventFrom, record.EventTo),
			},
			ComparedTokens:  rawTokens,
			AssembledTokens: estimated,
			SoftThreshold:   budget.SoftThreshold,
			HardThreshold:   budget.HardThreshold,
			Evidence:        summary,
			PlanMessage:     planMessage,
			Injected:        autonomous,
			Layout:          layout,
		})

		// ── C 段（锁内）：帧正文进内容存储 + 写压缩记录 + 翻转视图修订 ──────
		// 这一段只碰内存（内容存储的 pending 登记与记录投影），因此是短锁。
		c.ViewMu.Lock()
		if strings.TrimSpace(frame) != "" {
			stored := c.tasks.StoreToolResultForLocked(sessionID, compactionFrameTool, frame)
			record.FrameRef, record.FrameBytes, record.FrameTokens = stored.Ref, stored.Size, stored.TokenCount
			progress.gate(CompactionGateFrame, fmt.Sprintf("bytes=%d injected=%t", len(frame), autonomous))
			progress.gate(CompactionGateStore, fmt.Sprintf("bytes=%d tokens=%d", record.FrameBytes, record.FrameTokens))
		}
		recorded = c.tasks.RecordContextCompactionLocked(requestID, record)
		if recorded {
			revision = c.view.BumpLocked()
		}
		progress.gate(CompactionGateRecord, fmt.Sprintf("recorded=%t version=%d", recorded, checkpoint.Version))
		c.ViewMu.Unlock()
	}
	if stateMatched && options.decision != nil {
		// 压缩判据事实（显式入口据此如实报告，不拿别的数字反推）：
		options.decision.Folded = compacting
		options.decision.Recorded = recorded
		options.decision.Failure = compactionFailure
		options.decision.Version = checkpoint.Version
		options.decision.ComparedTokens = rawTokens
		options.decision.AssembledTokens = estimated
		options.decision.SoftThreshold = budget.SoftThreshold
		options.decision.HardThreshold = budget.HardThreshold
		// 逐关耗时在全部门禁收口之后取（record 关在上方已发），因此这份
		// 清单不会缺最后一关。
		options.decision.Gates = progress.GateTimings()
	}
	if recorded || failureRecorded {
		// 探测+回退判据唯一实现在 event.PublishWithSession（原本地断言已收敛）。
		event.PublishWithSession(c.Events, event.EventSnapshotChanged, revision, requestID, sessionID, nil)
	}
	// 普通命中由 ResumeContextL1 在追加 delta 时已经提交；只有真正重建（首轮、
	// 冷加载、键变化、压缩边界）才在这里登记新前缀。L1 是派生数据，登记失败
	// 只影响观测与下一次快路径，不能改变本次已经发出的请求字节。
	if !l1Hit || compacting || autonomous {
		leftPointer := retainedFrom
		compactSeq := world.CompactSeq
		if compacting || autonomous {
			leftPointer = compressedTo
			if compressedTo > 0 && compactSeq < uint64(compressedTo) {
				compactSeq = uint64(compressedTo)
			}
			if compactSeq == 0 && state != nil {
				compactSeq = state.ContextVersion
			}
			c.syncMemoryEpoch(sessionID, memoryQuery, compactSeq)
		}
		materials := PrefixKeyMaterials{
			System: systemPrompt, Tools: tools, Messages: assembled, RetainedFrom: leftPointer,
		}
		finalWorld := world
		finalWorld.CompactSeq = compactSeq
		finalKey := BuildPrefixKey(materials, finalWorld, compactSeq)
		if leftPointer < 0 {
			leftPointer = 0
		}
		if leftPointer > len(events) {
			leftPointer = len(events)
		}
		truthMessages := task_context.TranscriptEventMessages(events[leftPointer:])
		throughSeq := uint64(0)
		if len(events) > 0 {
			throughSeq = events[len(events)-1].Seq
		}
		tokenGeneration := uint64(0)
		if store := c.contextL1Store(); store != nil {
			tokenGeneration = store.TokenGeneration()
		}
		c.recordContextL1(sessionID, task_context.ContextL1Snapshot{
			Key:             finalKey,
			System:          systemPrompt,
			Messages:        assembled,
			RetainedFrom:    leftPointer,
			ProjectVersion:  finalWorld.ProjectVersion,
			MemoryEpoch:     compactSeq,
			CompactSeq:      compactSeq,
			ToolsEpoch:      finalWorld.ToolsEpoch,
			ThroughSeq:      throughSeq,
			EventCount:      len(events),
			TokenGeneration: tokenGeneration,
			Tokens:          c.tasks.CountRequestTokens(systemPrompt, assembled, "", tools),
			TruthTokens:     c.tasks.CountRequestTokens("", truthMessages, "", nil),
		})
	}
	c.publishContextCache(sessionID, requestID)
	return currentInput, nil
}

type tailReminderSnapshot struct {
	workTable   string
	environment string
}

// diffTailBlocks 对每会话的 workTable 与 environment 做差分过滤（C6）：
// 与上次已发送文本逐字相同时省略，仅在内容真正变化时返回；sessionID 为空时
// 不做跨会话缓存，原样透传。
func (c *Coordinator) diffTailBlocks(sessionID, workTable, environment string) (string, string) {
	if sessionID == "" {
		return workTable, environment
	}
	c.tailReminderMu.Lock()
	defer c.tailReminderMu.Unlock()
	if c.lastTailReminders == nil {
		c.lastTailReminders = make(map[string]tailReminderSnapshot)
	}
	prev := c.lastTailReminders[sessionID]
	outWork := ""
	if workTable != prev.workTable {
		outWork = workTable
		prev.workTable = workTable
	}
	outEnv := ""
	if environment != prev.environment {
		outEnv = environment
		prev.environment = environment
	}
	c.lastTailReminders[sessionID] = prev
	return outWork, outEnv
}

// composeRequestTail 是动态请求尾块的唯一组装点：
// 当 workTable 或 environment 非空时，合并包裹在 <system-reminder>...</system-reminder>
// 中置于前部，currentInput（用户真实原话）永远放在字符串最末尾（近因焦点）。
// 两者均为空时原样返回 currentInput。
func composeRequestTail(currentInput, workTable, environment string) string {
	reminderParts := make([]string, 0, 2)
	if strings.TrimSpace(workTable) != "" {
		reminderParts = append(reminderParts, workTable)
	}
	if strings.TrimSpace(environment) != "" {
		reminderParts = append(reminderParts, environment)
	}
	if len(reminderParts) == 0 {
		return currentInput
	}
	reminder := "<system-reminder>\n" + strings.Join(reminderParts, "\n\n") + "\n</system-reminder>"
	if currentInput == "" {
		return reminder
	}
	return reminder + "\n\n" + currentInput
}

// requestTailTokens 只计算当前输入与工具目录，不遍历历史。CountRequest 的固定
// 3 token 底数已包含在 L1.Tokens 里，这里扣除后即可与缓存基数相加。
func (c *Coordinator) requestTailTokens(currentInput string, tools []model.Tool) int {
	tokens := c.tasks.CountRequestTokens("", nil, currentInput, tools) - 3
	if tokens < 0 {
		return 0
	}
	return tokens
}

// historyTokens 只计算一段有界历史（通常是 in-flight tail）相对 CountRequest
// 固定底数的增量。
func (c *Coordinator) historyTokens(history []contract.EngineMessage) int {
	tokens := c.tasks.CountRequestTokens("", history, "", nil) - 3
	if tokens < 0 {
		return 0
	}
	return tokens
}

// fitExecutionHistory 按目标预算装配 provider 历史：稳定前缀（system）→
// 累积 context（已定稿轮次，含 append-only 的激活技能事件）→ plan 尾部。
// windowed=false = 全量累积（达峰前 append-only，字节稳定）；windowed=true =
// 有界窗口（压缩后新鲜窗口）。maxUnits <= 0 = 只按 token 窗口截断
// （单元不可拆分，按完整单元边界收敛）。
//
// 第二个返回值是保留窗口在 events 中的起始下标（events 中被保留的 transcript
// 前缀边界）：压缩记录用它记下被压区间的结束，不再事后推算。
func (c *Coordinator) fitExecutionHistory(
	systemPrompt string,
	systems []contract.EngineMessage,
	planMessage string,
	events []model.TranscriptEvent,
	currentInput string,
	tools []model.Tool,
	target int,
	windowed bool,
	maxUnits int,
	directTruth bool,
) ([]contract.EngineMessage, int, int) {
	if directTruth && !windowed && maxUnits <= 0 {
		history := append([]contract.EngineMessage(nil), systems...)
		history = append(history, task_context.TranscriptEventMessages(events)...)
		return history, 0, c.tasks.CountRequestTokens(systemPrompt, history, currentInput, tools)
	}
	// 压缩窗口模式：丢弃保留的累积段，从事件重建新鲜窗口（保留段只供全量
	// 累积模式复用，避免与窗口内容重复）。
	base := systems
	if windowed {
		base = RetainedSystemOnly(systems)
	}
	if history, retainedFrom, estimated, stream := c.tryFitExecutionHistory(systemPrompt, base, planMessage, events, currentInput, tools, target, maxUnits); stream <= target {
		return history, retainedFrom, estimated
	}
	// 达峰回退：全量累积超预算 → 折为有界窗口；窗口仍超 → 逐级收缩。
	// 最终兜底不“静默清空”：TranscriptTailHistory 保证至少返回最新 1 个
	// 完整单元（即使估算超过 target），不再走 events=nil 的 system+plan
	// 空历史分支；估算仍超出全量预算时由调用方以 ErrProviderContextBudgetExceeded
	// 拒绝发送（拒绝优于“模型失忆”，正常路径不用 checkpoint 兜底）。
	for shrink := limit.Get().ContextMaxUnits; shrink > 0; shrink-- {
		if history, retainedFrom, estimated, stream := c.tryFitExecutionHistory(systemPrompt, base, planMessage, events, currentInput, tools, target, shrink); stream <= target {
			return history, retainedFrom, estimated
		}
	}
	history, retainedFrom, estimated, _ := c.tryFitExecutionHistory(systemPrompt, RetainedSystemOnly(systems), planMessage, events, currentInput, tools, target, 1)
	return history, retainedFrom, estimated
}

// tryFitExecutionHistory 装配一次 system → context → plan 历史并估算 token，
// 同时回报保留窗口在 events 中的起始下标。
func (c *Coordinator) tryFitExecutionHistory(
	systemPrompt string,
	systems []contract.EngineMessage,
	planMessage string,
	events []model.TranscriptEvent,
	currentInput string,
	tools []model.Tool,
	target int,
	maxUnits int,
) ([]contract.EngineMessage, int, int, int) {
	history := append([]contract.EngineMessage(nil), systems...)
	tail, retainedFrom := task_context.TranscriptTailWindowBy(events, target, maxUnits, c.transcriptUnitTokens)
	history = append(history, tail...)
	// plan 后置贴近当前输入（LLM 循环会把当前输入追加到历史尾部）。
	// plan 帧不再在这里现插：它由 task 域在**计划状态写入的那一刻**作为 internal
	// 事件落进 transcript（kernel/task/plan_frame.go），随后按记录位置从事件流重放。
	// 每轮现插会让帧的位置随历史变长而后移——上一轮帧占的那一格被新历史占住，
	// 从该格起到请求尾整段重算（实测 hit=16767/17520=95.7%，见
	// docs/arch/context-prefix-stability-l1.md §6.3.2）。
	estimated := c.tasks.CountRequestTokens(systemPrompt, history, currentInput, tools)
	// 同时回报阀门量（对话流）：装配上限 target 是**流**预算，判据必须同口径。
	return history, retainedFrom, estimated, estimated - c.tasks.CountFixedTokens(systemPrompt, tools)
}

// transcriptUnitTokens 按请求装配同款估算器给一个协议单元计价。保留窗口
// （target）、达峰判据与最终装配必须共用这一把尺子：事件自带的 TokenCount 是
// 落盘那一刻的估算值，校准因子变化后与当前估算会漂移，按记录值裁出的窗口在
// 重新估算时会“膨胀”回阈值以上，造成每回合重压。
func (c *Coordinator) transcriptUnitTokens(unit []model.TranscriptEvent) int {
	return c.tasks.CountRequestTokens("", task_context.TranscriptEventMessages(unit), "", nil)
}

// transcriptWindowTruncated 回答"被保留窗口丢掉的头部里，是否真有已定稿的
// 协议单元"。它是"truth 装不下"的唯一判据（与选窗共用同一个函数，不另写
// 一套单元识别）。
//
// head 是 TranscriptTailWindowBy 报告的窗口起点之前那段原始事件。把头单独
// 交给同一个选窗函数（预算不设限）：
//   - 选出任何单元 → 这些单元被窗口丢掉了，是**真截断**；
//   - 选不出单元 → 头部只是成不了协议行的内部事件（孤立 user 行、工具集
//     哨兵、技能材料等），跳过它们是既有装配口径，不是装不下。
//
// 为什么不能直接用 windowStart>0：start 是原始事件下标，一个前导哨兵就会
// 让它大于 0。把它当截断会在"根本没有可折叠单元"时强制压缩，推进
// compact_seq/memory_epoch，令 prefix_key 每轮变化、L1 永远失效。
func (c *Coordinator) transcriptWindowTruncated(head []model.TranscriptEvent) bool {
	if len(head) == 0 {
		return false
	}
	history, _ := task_context.TranscriptTailWindowBy(head, math.MaxInt/2, 0, c.transcriptUnitTokens)
	return len(history) > 0
}

// compressExecutionHistory 是自主压缩兜底：正常有界窗口装不下全量预算时，
// 把可变 transcript 压缩为「稳定 system 前缀 + 有界 checkpoint 摘要 + plan +
// 当前输入」。摘要由 TaskExecutionState.ContextSummary 提供
// （objective/plan/evidence/已完成工具结果的恢复材料，正文受
// limits.max_tool_result_chars 约束）；原始轮次仍完整留在会话存储里，模型
// 需要细节时用分页/过滤工具回读。返回 ok=false 表示连压缩形态都超预算
// （例如 system 提示自身就超出窗口），此时调用方仍以
// ErrProviderContextBudgetExceeded 拒绝发送。
func (c *Coordinator) compressExecutionHistory(
	systemPrompt string,
	systems []contract.EngineMessage,
	summary string,
	planMessage string,
	currentInput string,
	tools []model.Tool,
	budget task_context.ContextBudget,
) ([]contract.EngineMessage, int, bool) {
	history := append(RetainedSystemOnly(systems), contract.EngineMessage{
		Role: "system", Content: AutonomousCompactionMessage(summary), ContentSet: true,
	})
	if planMessage != "" {
		history = append(history, contract.EngineMessage{Role: "system", Content: planMessage, ContentSet: true})
	}
	estimated := c.tasks.CountRequestTokens(systemPrompt, history, currentInput, tools)
	// 阀门只判对话流：固定装配（system + 工具 schema）压缩动不了，不计入。
	if stream := estimated - c.tasks.CountFixedTokens(systemPrompt, tools); stream > budget.Budget {
		return nil, estimated, false
	}
	return history, estimated, true
}

// AutonomousCompactionMessage 渲染自主压缩帧正文（system 消息）：显式告知
// 模型上下文已被框架压缩、必须从有界 checkpoint 继续，并以窄化工具调用
// 补取细节——避免模型基于想象补全被压缩的内容。
func AutonomousCompactionMessage(summary string) string {
	var builder strings.Builder
	builder.WriteString(AutonomousCompactionPrefix)
	builder.WriteString("\n## Autonomous Context Compaction\n")
	builder.WriteString("The conversation exceeded the provider context budget and was compacted automatically. ")
	builder.WriteString("Continue from the bounded task checkpoint below without assuming omitted details. ")
	builder.WriteString("Reacquire omitted detail with narrow, paginated, or filtered tool calls; do not request a full large result.\n")
	if trimmed := strings.TrimSpace(summary); trimmed != "" {
		builder.WriteString("\n")
		builder.WriteString(trimmed)
		builder.WriteString("\n")
	} else {
		builder.WriteString("\nNo durable checkpoint evidence is available; rely on the current request and re-read as needed.\n")
	}
	return builder.String()
}

// retainedMatchesTranscriptPrefix 判定引擎保留段（非 system 的已定稿轮次）
// 是否与 transcript 事件流的前缀一一对应。正常续跑时引擎历史就是 transcript
// 前缀，covered 计数可直接用于跳过；冷恢复（resumeSessionCold 只装载尾部
// 窗口）时保留段对应 transcript 后缀，若仍按 covered 跳过会把中段事件
// 追加到尾部之后，造成上下文重排/重复。比较以 Role+Content 为准（工具轮
// 的 ToolCalls 只影响 wire 展示，不改变覆盖判断）。
func retainedMatchesTranscriptPrefix(systems []contract.EngineMessage, events []model.TranscriptEvent) bool {
	retained := make([]contract.EngineMessage, 0, len(systems))
	for _, message := range systems {
		if message.Role != "system" {
			retained = append(retained, message)
		}
	}
	if len(retained) == 0 || len(retained) > len(events) {
		return false
	}
	for index := range retained {
		if retained[index].Role != events[index].Role ||
			retained[index].Content != events[index].Content {
			return false
		}
	}
	return true
}

// IsActivePlanContext 判定正文是否 plan 上下文帧（计划投影 + 执行政策段）。
//
// 它是"这一格是 plan 帧"的唯一判据：装配侧的分类键（planContextPrefix）、
// 可见会话的内部行过滤（application/conversation/context.IsInternalContent）、
// 以及探针的段表归因都读它。plan 帧是**给模型看的内部材料**，不是用户说过的话
// ——漏掉这条过滤，它就会作为一条 user 消息出现在可见会话里。
func IsActivePlanContext(content string) bool {
	return strings.HasPrefix(content, planContextPrefix)
}

func (c *Coordinator) planContextMessageLocked(sessionID string) string {
	projection := c.tasks.ActivePlanProjectionLockedFor(sessionID)
	if projection == nil {
		return ""
	}
	// 正文渲染只有一份（task_context.PlanContextMessage）：落进 transcript 的
	// plan 帧与这里的压缩帧正文同源，两条路径的字节才不会分叉——否则"同一
	// plan_hash 一条不发"的去重判据会被两份措辞拆掉。
	return task_context.PlanContextMessage(projection,
		task_context.ActivePlanFrame(c.tasks.PlanStackFor(sessionID), c.tasks.ActivePlanIDFor(sessionID)))
}

func excludeCurrentInputEvent(events []model.TranscriptEvent, requestID, currentInput string) []model.TranscriptEvent {
	if currentInput == "" || len(events) == 0 {
		return events
	}
	last := events[len(events)-1]
	// 只剔除**本轮的提问行**：内部材料行（plan 帧等）同样是 Role=user + 本回合
	// TaskID，但它是状态材料、必须留在历史里；把它当成"当前输入"剔掉，plan 帧
	// 就会在装配时凭空消失（正是"落了帧却看不见计划"的那种假绿）。
	if last.TaskID == requestID && last.Role == "user" && !last.WireMaterial &&
		last.Kind != model.TranscriptEventKindInternal {
		return events[:len(events)-1]
	}
	return events
}

// protectOversizedCurrentInputLocked 把超**单条**预算的当前输入归档为引用：
// 阈值 = budget.SingleItemInputLimit（预算 × context_single_item_percent，默认
// 50%）——比例来自配置，见 newContextBudget。limit <= 0 表示未设置，不做外置。
func (c *Coordinator) protectOversizedCurrentInputLocked(sessionID, requestID, currentInput string, budget task_context.ContextBudget) string {
	if currentInput == "" || budget.SingleItemInputLimit <= 0 ||
		c.tasks.CountTextTokens(currentInput) <= budget.SingleItemInputLimit {
		return currentInput
	}
	stored := c.tasks.StoreToolResultForLocked(sessionID, "user_input", currentInput)
	warning := ContentReferenceWarning(stored.Ref)
	transcript := c.tasks.TranscriptFor(sessionID)
	for index := len(transcript) - 1; index >= 0; index-- {
		event := &transcript[index]
		if event.TaskID == requestID && event.Role == "user" {
			event.Content = warning
			event.ResultRef = stored.Ref
			event.TokenCount = c.tasks.CountTranscriptEvent(*event)
			break
		}
	}
	return warning
}

// ContentReferenceWarning 是超限用户输入归档引用警告文本。
func ContentReferenceWarning(resultRef string) string {
	return "<seelex-content-reference>\nresult_ref=" + resultRef + "\n" +
		"The user input is stored out of band because it exceeds the single-item context budget. " +
		"Use read_tool_result with pagination or filtering.\n</seelex-content-reference>"
}

// FrameworkToolOutputTruncatedMarker 是框架截断工具输出标记。
const FrameworkToolOutputTruncatedMarker = "\n...[truncated]"

// rejectOversizedToolResults 把超限输出替换为显式重试指令（不给头部/尾部
// 预览，避免基于误导片段的推理；目标会话显式传入）。
func (c *Coordinator) rejectOversizedToolResults(sessionID string, maxChars int) (bool, error) {
	history := c.sessionHistory(sessionID)
	c.ViewMu.RLock()
	refs := c.tasks.ResultRefsByCallIDFor(sessionID)
	c.ViewMu.RUnlock()
	filtered, changed := rejectToolResultsWithRefs(history, maxChars, refs)
	if !changed {
		return false, nil
	}
	if err := c.replaceSessionHistory(sessionID, filtered); err != nil {
		return false, fmt.Errorf("reject oversized tool results: %w", err)
	}
	return true, nil
}

// RejectToolResults 替换超限工具结果为显式引用警告（纯函数面）。
func RejectToolResults(history []contract.EngineMessage, maxChars int) ([]contract.EngineMessage, bool) {
	return rejectToolResultsWithRefs(history, maxChars, nil)
}

func rejectToolResultsWithRefs(history []contract.EngineMessage, maxChars int, refs map[string]string) ([]contract.EngineMessage, bool) {
	filtered := append([]contract.EngineMessage(nil), history...)
	changed := false
	for index := range filtered {
		message := &filtered[index]
		if message.Role != "tool" || !IsOversizedToolResult(message.Content, maxChars) {
			continue
		}
		message.Content = OversizedToolResultWarning(message.Name, refs[message.ToolCallID])
		message.ContentSet = true
		changed = true
	}
	return filtered, changed
}

// IsOversizedToolResult 判定工具结果是否超限（或带框架截断标记）。
func IsOversizedToolResult(content string, maxChars int) bool {
	return len(content) > maxChars || strings.HasSuffix(content, FrameworkToolOutputTruncatedMarker)
}

// OversizedToolResultWarning 是超限工具结果归档警告文本。
func OversizedToolResultWarning(name, resultRef string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "tool"
	}
	var builder strings.Builder
	builder.WriteString(ToolResultOmittedPrefix + "\n")
	builder.WriteString("tool=")
	builder.WriteString(name)
	builder.WriteByte('\n')
	if resultRef != "" {
		builder.WriteString("result_ref=")
		builder.WriteString(resultRef)
		builder.WriteByte('\n')
	}
	builder.WriteString("The result exceeded the provider-context item budget; raw content was not included.\n")
	builder.WriteString("Do not infer facts from omitted content. Use read_tool_result with pagination or filtering, or issue a narrower read-only query.\n")
	builder.WriteString("</seelex-tool-result-omitted>")
	return builder.String()
}

// ProviderSafeToolResult 把超限工具结果替换为警告（provider 路径）。
func ProviderSafeToolResult(name, result string, toolErr error) string {
	if toolErr != nil || !IsOversizedToolResult(result, limit.Get().MaxToolResultChars) {
		return result
	}
	return OversizedToolResultWarning(name, "")
}

// EstimateEngineHistoryTokens 估算引擎历史 token 数（纯函数面）。
func EstimateEngineHistoryTokens(history []contract.EngineMessage) int {
	tokens := 0
	for _, message := range history {
		tokens += seelexctx.EstimateTokens(message.Content)
		tokens += seelexctx.EstimateTokens(message.ReasoningContent)
		for _, call := range message.ToolCalls {
			tokens += seelexctx.EstimateTokens(call.Name) + seelexctx.EstimateTokens(call.Arguments)
		}
	}
	return tokens
}

// TaskContextRecoveryHistory 保留 system 指令并把可变协议记录替换为 checkpoint。
func TaskContextRecoveryHistory(history []contract.EngineMessage, checkpoint string) []contract.EngineMessage {
	compacted := RetainedSystemOnly(history)
	return append(compacted, contract.EngineMessage{Role: "system", Content: checkpoint, ContentSet: true})
}

// RetainedSystemHistory 保留稳定前缀 + 已定稿轮次的 append-only 累积段：
// 从既有引擎历史中剔除动态尾部（plan 上下文 / checkpoint / 压缩帧标记 /
// 恢复信封），使下一轮装配只追加保留段之后的新事件，前缀字节稳定。
// 恢复路径（provider 504 / history-safety）请用 RetainedSystemOnly。
func RetainedSystemHistory(history []contract.EngineMessage) []contract.EngineMessage {
	retained := make([]contract.EngineMessage, 0, len(history))
	for _, message := range history {
		if !isDynamicTailMessage(message) {
			retained = append(retained, message)
		}
	}
	return retained
}

// RetainedSystemOnly 保留一条产品指令（框架侧摘要也是 system 消息，全保留
// 会让错误/重复的历史替换成倍放大 prompt）。恢复路径专用：不得携带已定稿
// 轮次（provider 已拒绝过大上下文，重放 transcript 会再次失败）。
func RetainedSystemOnly(history []contract.EngineMessage) []contract.EngineMessage {
	for _, message := range history {
		if message.Role == "system" {
			return []contract.EngineMessage{message}
		}
	}
	return nil
}

// isDynamicTailMessage 判定消息是否为动态尾部/控制消息（plan 上下文、
// checkpoint、压缩帧标记、恢复信封、预算终局输入、自主压缩帧）：这类消息每轮
// 重建或由恢复路径单独管理，不进入保留的稳定前缀 + 已定稿累积段。激活技能
// 事件不在其列——它是 append-only 的定稿轮次，由保留段照常携带并计数。
func isDynamicTailMessage(message contract.EngineMessage) bool {
	content := message.Content
	return strings.HasPrefix(content, planContextPrefix) ||
		strings.HasPrefix(content, TaskContextCheckpointPrefix) ||
		strings.HasPrefix(content, seelexctx.CompactContextMarker) ||
		strings.HasPrefix(content, contextRecoveryPrefix) ||
		strings.HasPrefix(content, providerRecoveryPrefix) ||
		strings.HasPrefix(content, reactBudgetFinalizationPrefix) ||
		strings.HasPrefix(content, AutonomousCompactionPrefix)
}

// retainedContextEventCount 返回保留段中已定稿轮次的 message 数（与
// transcript 事件 1:1，供累积模式跳过已保留前缀）。
func retainedContextEventCount(retained []contract.EngineMessage) int {
	count := 0
	for _, message := range retained {
		if message.Role != "system" {
			count++
		}
	}
	return count
}

// RemoveTaskContextCheckpoints 阻止 Application 控制消息被持久化/重建为
// 前端会话占位（活跃会话兼容包装）。
func (c *Coordinator) RemoveTaskContextCheckpoints() error {
	return c.RemoveTaskContextCheckpointsFor(c.tasks.SessionIDForRequest(""))
}

// RemoveTaskContextCheckpointsFor 阻止 Application 控制消息被持久化/重建为
// 前端会话占位（目标会话由调用方显式传入）。
func (c *Coordinator) RemoveTaskContextCheckpointsFor(sessionID string) error {
	history := c.engineHistory(sessionID)
	filtered := make([]contract.EngineMessage, 0, len(history))
	removed := false
	for _, message := range history {
		if message.Role == "user" && strings.HasPrefix(message.Content, TaskContextCheckpointPrefix) {
			removed = true
			continue
		}
		filtered = append(filtered, message)
	}
	if !removed {
		return nil
	}
	if err := c.replaceEngineHistory(sessionID, filtered); err != nil {
		return fmt.Errorf("remove task context checkpoint: %w", err)
	}
	return nil
}

// IsTaskContextCheckpoint 判定内容是否为上下文 checkpoint 标记。
func IsTaskContextCheckpoint(content string) bool {
	return strings.HasPrefix(content, TaskContextCheckpointPrefix)
}

// RecordContextControlFailure 把 hook 失败转移给 runChat（委托 task 域）。
func (c *Coordinator) RecordContextControlFailure(requestID string, err error) {
	c.tasks.RecordContextControlFailure(requestID, err)
}

// TakeContextControlFailure 取走当前请求的 context 控制失败（委托 task 域）。
func (c *Coordinator) TakeContextControlFailure(requestID string) error {
	return c.tasks.TakeContextControlFailure(requestID)
}

// engineHistory 返回指定会话引擎历史（会话路由引擎用 HistoryFor，否则活跃
// 引擎）。
func (c *Coordinator) engineHistory(sessionID string) []contract.EngineMessage {
	if routed, ok := c.Deps.Engine.(contract.SessionChatEngine); ok {
		return routed.HistoryFor(sessionID)
	}
	return c.Deps.Engine.History()
}

// setEngineSystemPrompt 设置指定会话引擎 system prompt（会话路由引擎用
// SetSystemPromptFor，否则活跃引擎）。
func (c *Coordinator) setEngineSystemPrompt(sessionID, prompt string) {
	if routed, ok := c.Deps.Engine.(contract.SessionChatEngine); ok {
		routed.SetSystemPromptFor(sessionID, prompt)
		return
	}
	c.Deps.Engine.SetSystemPrompt(prompt)
}

// replaceEngineHistory 会话内替换指定会话引擎历史（会话路由引擎用
// ReplaceHistoryFor，不切活跃；否则回退契约 ReplaceHistory）。
func (c *Coordinator) replaceEngineHistory(sessionID string, history []contract.EngineMessage) error {
	if routed, ok := c.Deps.Engine.(contract.SessionChatEngine); ok {
		return routed.ReplaceHistoryFor(sessionID, history)
	}
	return c.Deps.Engine.ReplaceHistory(sessionID, history)
}

// clearEngineHistory 清空指定会话引擎历史（会话路由引擎用 ClearHistoryFor，
// 否则活跃引擎）。
func (c *Coordinator) clearEngineHistory(sessionID string) {
	if routed, ok := c.Deps.Engine.(contract.SessionChatEngine); ok {
		routed.ClearHistoryFor(sessionID)
		return
	}
	c.Deps.Engine.ClearHistory()
}
