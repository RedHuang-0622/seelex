package assemble

// runtime_role_turn.go — 「角色（员工/评审者）回合执行体」的 seelebridge 落点。
//
// 生态位：application/assembly 只声明"哪些角色要跑回合"，真正的执行体在这里：**给角色
// 开一个自己的会话（引擎），开的同时把这个角色的权限（主体 × 路由组 × 位）分配到
// 权责表，然后按权责口径跑一轮带工具的回合**。
//
// 两个消费者共用同一套原语（runRoleRound）：
//   - **worker 作业执行体**（Runtime.RunWorker → team_dispatch）：leader 派发的
//     teammate 在角色会话里跑一轮有界回合（员工真的干活的那一面）；
//   - **ADVISOR 评审回合**（runtime_goal_tl.go 的 goalLLMEvaluator）：评审角色带
//     **只读**工具跑一轮，把裁决从"观点"变成"证据"（A2A-VALUE-REVIEW §2.5/§3.3）。
//     两者共用会话生命周期/权限分配/项目根绑定/回合闸门——差别只在系统提示、
//     输入与循环上限。
//
// 2026-10-01（M4）与 2026-10-03（阶段三 W3）：员工**不再**由治理环按"席位"驱动
// （治理环连同座位派生一起退场了），旧的 `contract.RoleTurnPort` / `RunRoleTurn`
// 适配层与 `RoleTurnRunner` 一并退场；角色回合只剩两条入口——leader 派发的 worker
// 作业，以及终态 gate / 审批预筛里的 ADVISOR 评审回合。
//
// 为什么必须有这一层（而不是让 application 直接调模型）：
//   - 轮到一个角色发言时，它需要的是**一次真的会被权限门管辖的工具回合**——
//     有会话（有历史、有项目根）、有工具面（readonly 的角色看不到写工具）、有
//     主体（判定落在 emp_<角色> 上）。缺任何一样，角色就只是"发言权"而不是
//     "做工权"（见 docs/2026-09-16-ring-escape-permission-bearing/A2A-VALUE-REVIEW.md §1）。
//   - 权责落地必须是**起点条件**而不是事后解析：本文件在起手把角色主体按构造
//     放进 ctx（toolreg.WithEmployeeGrant），因此即使角色会话 → 权责的反向
//     索引冷启动没查到，角色回合的工具调用照样按角色口径拦（"按构造授权"永远比
//     "按反查授权"可靠）。
//
// 边界（诚实标注，不假装）：
//   - 角色会话的引擎是**进程内**的（不接 DurableHistory）：角色历史与主会话/角色
//     draft 存储是两件事，谁也不是谁的持久化面；
//   - Progress 是"本轮产出了非空结论"的保守近似，不是"目标真的推进了"的度量；
//   - 未装配 agent（无账号/completer）时显式报错，不静默返回空回合。
//
// 状态（A07，2026-10-15）：本层是**活动执行链，不是旧 Agent Team 退场面**。
// `runRoleRound` 的两个消费者（leader 派发的 worker 作业 / ADVISOR 评审）都活着，
// 起手的 `AssignEmployeePermissions` + `WithEmployeeGrant`（按构造授权，落
// `emp_<role>` 主体）是权限与审批归属的安全边界；`teammateToolFace` 的
// `fork_subagents` 硬移除同理。业务上消失的只有"员工库登记 / 入职面板 / 席位轮转"
// 这些**入口与调度**，不是角色执行与权限本身。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/Seele/types"

	"github.com/RedHuang-0622/seelex/backend/engine/obs"
	"github.com/RedHuang-0622/seelex/backend/multiagent/agentsession"
	teamdomain "github.com/RedHuang-0622/seelex/backend/multiagent/team"
	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// roleTurnMaxLoops 是角色回合的 ReAct 循环上限：角色回合必须**有界**——一轮角色
// 回合不该把一个 goal 的预算烧在一个循环里，收口交给终态 gate（ADVISOR 评审）。
const roleTurnMaxLoops = 12

// roleEngine 是一个角色会话的引擎最小面。*session.Session 满足它；测试可注入
// 假实现（角色回合的验收不需要真实 LLM）。
type roleEngine interface {
	SessionID() string
	SetSystemPrompt(prompt string)
	SetMaxLoops(n int)
	ClearHistory()
	ChatStream(ctx context.Context, input string, onChunk func(string)) (string, error)
	// History 是**当前 teammate 会话**那条读面的输入（见 runtime_teammate_session_live.go）：
	// 角色会话是进程内执行面、正文不落盘，所以"这件事的会话此刻在说什么"只能从执行面读。
	History() []types.Message
}

// roleSessionHandle 是一个角色会话的运行时槽：引擎 + 回合准入闸门。
//
// 锁纪律（2026-09-29 锁面审计 §2.2）：
//   - roundGate 只包"跑一轮"，是**叶子锁**：持它期间不得再取任何上层锁
//     （Supervisor.mu / Core.ViewMu / 会话与存储模块锁），回合内的代码也不得再取它；
//   - 它**不保护任何字段**：引擎在 handle 发布进状态表之前写入、之后只读，因此命名
//     上刻意不叫 mu/bundleMu——把"闸门"当成"句柄锁"用，就会重演"宽临界区顺带串行"
//     的老路（当年归档器只是"读 app.Snapshot()"，契约一漂移就是永久自锁）；
//   - 同 goroutine 重入由 ctx 在飞标记拦下（roleRoundInFlightFromContext：显式错误、
//     不排队）。非重入锁上排队等待就是永久挂死——2026-09-23"迭代边界注入撞会话锁"
//     是同一族的真实挂死现场。
type roleSessionHandle struct {
	id string
	// role 是这一轮的 teammate 角色名（实时读面要知道"这是谁在干"）。
	role         string
	engine       roleEngine
	roundGate    sync.Mutex
	promptMu     sync.RWMutex
	systemPrompt string
}

// inFlight 报告这一轮**此刻**是否还在跑（不阻塞：闸门被占着 = 有回合在飞）。
func (h *roleSessionHandle) inFlight() bool {
	if h == nil {
		return false
	}
	if h.roundGate.TryLock() {
		h.roundGate.Unlock()
		return false
	}
	return true
}

func (h *roleSessionHandle) setSystemPrompt(prompt string) {
	if h == nil {
		return
	}
	h.promptMu.Lock()
	h.systemPrompt = prompt
	h.promptMu.Unlock()
}

func (h *roleSessionHandle) effectiveSystemPrompt() string {
	if h == nil {
		return ""
	}
	h.promptMu.RLock()
	defer h.promptMu.RUnlock()
	return h.systemPrompt
}

// ErrRoleRoundReentrant 表示同一角色会话在**本轮之内**被再次驱动（同 goroutine
// 重入）。串行闸门不可重入：这种调用若排队就是永久挂死，因此显式失败。
var ErrRoleRoundReentrant = errors.New("角色回合：同一角色会话在本轮内被再次驱动（闸门不可重入）")

// roleRoundInFlightKey 携带"本 ctx 链上正在跑的角色会话 ID"。
//
// 它的作用域**就是这一轮**：标记只挂在回合自己的 turnCtx 上（随 ChatStream 进入
// 引擎、再随工具调用向下传），调用方的 ctx 不受影响，因此回合结束后的下一次调用
// 不会被误判为重入。
type roleRoundInFlightKey struct{}

func withRoleRoundInFlight(ctx context.Context, roleSessionID string) context.Context {
	return context.WithValue(ctx, roleRoundInFlightKey{}, roleSessionID)
}

func roleRoundInFlightFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(roleRoundInFlightKey{}).(string)
	return id
}

// roleTurnState 是角色回合执行面的运行时状态（懒建；Runtime 零值可用）。
type roleTurnState struct {
	mu        sync.Mutex
	sessions  map[string]*roleSessionHandle
	newEngine func(sessionID string) (roleEngine, error)
}

// roleRoundSpec 描述"在某个角色会话上跑一轮带工具回合"所需的全部输入。
//
// 它是员工回合与 ADVISOR 评审回合的**公共形态**：主会话（项目根/归属）、角色身份
// （角色名 + 角色会话 + 权责口径 + 逐格权限）、系统提示、本轮正文、循环上限。
type roleRoundSpec struct {
	MainSessionID    string
	RoleName         string
	RoleSessionID    string
	AccountRole      dto.AccountRole
	ToolsPolicy      string
	PermissionGroups map[string]uint8
	// Plugins 是这一轮的角色会话装配的插件集合（能力轴）。**空/缺失 = 不覆盖**：
	// 工具面继承宿主当前装配、技能目录不注入（system 字节逐字不变）。
	//
	// 集合由调用方给（worker 作业来自 WorkerRequest.Plugins = team_plan 的成员
	// 声明），执行面不再去反查一遍——"派发时带了、执行时丢了"这种静默降级只能靠
	// 单一透传链堵住（见 teamwork.WorkerRequest 的同名说明）。
	Plugins      []string
	SystemPrompt string
	Input        string
	MaxLoops     int
	// FreshContext 表示"本轮的模型上下文完全由 Input 自带"，因此每次回合前清空引擎
	// 历史（回合之间不共享隐式记忆）。
	//
	// 为什么需要它：**员工**要连续的历史（同一个员工的多轮工作是一个连续过程），
	// 而 **ADVISOR 评审**恰恰相反——b 的上下文是显式构造的（锚点 + 帧账本 + 自身
	// 回合记忆渲染进 prompt），而且 goal 收口后会 reap peer 重新 bind。若引擎把
	// "上一个 goal 的评审对话"留在历史里，跨 goal 的上下文隔离就被绕过（这正是
	// A2A-VALUE-REVIEW §2.4 认为本设计最站得住的那一点）。清历史 = 隔离由构造保证，
	// 而不是靠"每轮都把完整上下文重新渲染一遍"的巧合。
	FreshContext bool
	// OnDelta 是可选的**进行中**观察回调：本回合的流式分片逐段回调给它。
	//
	// 为什么要有它：执行面（引擎 ChatStream）本来就是流式的，但调用方此前把 onChunk
	// 传成 nil，分片被丢掉——评审"正在写什么"在上层完全不可见，前端只能等终局裁决
	// （用户看到的"渲染不及时"）。它只把**后端产生的分片单向**送出去，不接收任何
	// 输入，也不参与回合结果（结果仍以返回值/裁决为准）。
	OnDelta func(delta string)
	// WorkScope 非空时表示这是**员工做工回合**（team_dispatch 派出的 teammate 在做活），
	// 本回合的每次工具调用都要发一份实时活动投影（见 roleWorkScope 与 roleLoopHooks）。
	//
	// 为什么由调用方给而不是执行面自己猜：同一个执行原语同时服务 ADVISOR 评审与员工
	// 做工，两者的观察面**不同**（评审走 goal 域的 TLStep sink，员工走 teammate 活动
	// 事件）——"这一轮是谁的活"只有调用方知道，猜错了就会把评审回合的活动也当员工活动
	// 播出去（或反之），两边的面板都开始说谎。空值 = 只走 TLStep sink（评审/内部回合）。
	WorkScope roleWorkScope
	// WorkItemID / ToolFailure 只对 teammate WorkItem 回合生效。工具失败返回
	// 策略默认关闭；开启后由本轮 tracker 统计显式错误并在阈值处取消回合。
	WorkItemID  string
	ToolFailure teamwork.ToolFailurePolicy
	// ResumeHistory is the last durable snapshot for a cold session. The
	// framework consumes it once during the next history load.
	ResumeHistory []types.Message
}

type roleToolFailureRunKey struct{}

type roleToolFailureRun struct {
	tracker *teamwork.WorkItemToolFailureTracker
	cancel  context.CancelFunc
}

func withRoleToolFailureRun(ctx context.Context, run *roleToolFailureRun) context.Context {
	return context.WithValue(ctx, roleToolFailureRunKey{}, run)
}

func roleToolFailureRunFrom(ctx context.Context) (*roleToolFailureRun, bool) {
	if ctx == nil {
		return nil, false
	}
	run, ok := ctx.Value(roleToolFailureRunKey{}).(*roleToolFailureRun)
	return run, ok && run != nil && run.tracker != nil
}

// roleWorkScope / withRoleWorkScope / roleWorkScopeFrom 是团队域 `WorkScope` /
// `WithWorkScope` / `WorkScopeFrom` 的**同身份别名**（"这一轮是谁的活"的身份只有一份实现，
// P21-32 归位）——既有调用点与用例零改动。
type roleWorkScope = teamdomain.WorkScope

var (
	withRoleWorkScope = teamdomain.WithWorkScope
	roleWorkScopeFrom = teamdomain.WorkScopeFrom
)

// SetRoleEngineFactory 注入角色会话引擎的构造器（nil = 回退默认的框架 Session）。
// 存在的理由有两个：① 自动化验收不需要真实 LLM；② 未来要给角色回合换更严格的
// 隔离面（worktree / 独立工具子集）时，改的是这一个构造点。
func (r *Runtime) SetRoleEngineFactory(factory func(sessionID string) (roleEngine, error)) {
	if r == nil {
		return
	}
	state := r.roleTurnState()
	state.mu.Lock()
	state.newEngine = factory
	state.mu.Unlock()
}

// roleTurnState 返回（必要时创建）角色回合状态。
func (r *Runtime) roleTurnState() *roleTurnState {
	r.roleTurnsMu.Lock()
	defer r.roleTurnsMu.Unlock()
	if r.roleTurns == nil {
		r.roleTurns = &roleTurnState{}
	}
	return r.roleTurns
}

// runRoleRound 是角色回合的公共执行原语：一轮角色回合的**顺序即语义**。
//
//  1. **开角色会话**（没有就开）：见 roleSessionFor——开的同时把该角色的权限
//     分配到权责表（"新开一个 session 的同时给引擎分配好权限"）；
//  2. **绑项目根**：角色会话按主会话的项目根解析工具路径（角色读的是同一个项目）；
//  3. **按构造带上角色主体**：ctx 里放角色名 + 权责档 + 逐格权限，判定与工具面都
//     落到这个角色自己的主体上；
//  4. **跑一轮有界回合**，返回原始输出（调用方决定怎么解释它：员工回合 = 面板一句话，
//     ADVISOR = TLDirective JSON）。
func (r *Runtime) runRoleRound(ctx context.Context, spec roleRoundSpec) (string, error) {
	if r == nil {
		return "", errors.New("角色回合：runtime 未装配")
	}
	roleName := strings.TrimSpace(spec.RoleName)
	roleSessionID := strings.TrimSpace(spec.RoleSessionID)
	if roleSessionID == "" {
		return "", errors.New("角色回合：角色会话 ID 是必填项")
	}
	if roleName == "" {
		return "", errors.New("角色回合：角色名是必填项（权限与提示词都按角色名落地）")
	}
	spec.RoleName, spec.RoleSessionID = roleName, roleSessionID

	// 按会话装配（能力轴）：显式声明替换集合 → 角色自带 → 空集（不覆盖）。
	// 空集时目录段为空串 ⇒ system prompt 与"没有这个特性"时逐字一致（回归纪律）。
	assembly := r.rolePluginAssembly(spec)
	if catalog := r.roleSkillCatalog(assembly); catalog != "" {
		spec.SystemPrompt = appendSkillCatalog(spec.SystemPrompt, catalog)
	}

	// 同 goroutine 重入检测放在**任何副作用之前**（不开角色会话、不分配权限）：同一
	// 角色会话在本轮之内被再次驱动时（工具/回调里同步再发起一轮，用的是本轮向下传的
	// ctx），回合闸门不可重入——排队即永久挂死，所以显式失败。
	if inFlight := roleRoundInFlightFromContext(ctx); inFlight == roleSessionID {
		return "", fmt.Errorf("角色回合 %s（会话 %s）：%w", roleName, roleSessionID, ErrRoleRoundReentrant)
	}

	handle, err := r.roleSessionFor(spec)
	if err != nil {
		return "", err
	}
	r.bindRoleProjectRoot(strings.TrimSpace(spec.MainSessionID), roleSessionID)

	// 按构造把角色主体放进 ctx：不依赖任何反查（roleSessionClass 的索引可能冷），
	// 且工具面按这个角色自己的主体算（同档位的两个角色可以有不同能力面）。
	turnCtx := toolreg.WithEmployeeGrant(ctx, roleName, spec.ToolsPolicy, spec.PermissionGroups)
	// 能力轴也按构造放进本轮 ctx（与主体类同一个姿势）：工具可见性每轮从 ctx
	// 现算，**不在句柄上缓存"当前装配"**——两个 teammate 并发回合时，缓存会被
	// 后写的那份覆盖（并发丢失更新的另一面）。
	turnCtx = toolreg.WithRolePlugins(turnCtx, assembly)
	// telemetry 标签写成角色会话：角色回合的 llm/tool 事件可按角色归因（审计面）。
	turnCtx = obs.WithTelemetrySessionID(turnCtx, roleSessionID)
	if spec.AccountRole != "" {
		turnCtx = toolreg.WithEmployeeAccountRole(turnCtx, string(spec.AccountRole))
		turnCtx = dto.WithSceneScope(turnCtx, dto.SceneScope{
			SceneID: roleSessionID, Role: spec.AccountRole, BranchID: roleSessionID,
		})
		if mainSessionID := strings.TrimSpace(spec.MainSessionID); mainSessionID != "" {
			turnCtx = toolreg.WithTransportBinding(turnCtx, toolreg.TransportBinding{
				ProjectID: r.sessionWorkspaceID(mainSessionID),
				Env:       r.sessionSSHEnvFor(mainSessionID),
			})
		}
		turnCtx = toolreg.WithRemoteUserSpaces(
			turnCtx,
			r.roleUserSpacesFor(spec.MainSessionID, string(spec.AccountRole)),
		)
	}

	// 在飞标记挂到**本轮**的 ctx 上：检测在上方（进函数处），标记在这里——ChatStream
	// 与它派生的工具调用因此都能看到"这一轮正在跑哪个角色会话"，本轮之内的重入请求
	// 才会被拦下（调用方自己的 ctx 不受影响）。
	turnCtx = withRoleRoundInFlight(turnCtx, roleSessionID)
	// 员工做工身份也挂在本轮 ctx 上：ReAct 钩子是挂在引擎上的（活得比一轮长），
	// 只有 ctx 能告诉它"这一轮是谁的活"（见 roleRoundSpec.WorkScope）。
	turnCtx = withRoleWorkScope(turnCtx, spec.WorkScope)
	var toolFailureRun *roleToolFailureRun
	if spec.ToolFailure.Enabled && strings.TrimSpace(spec.WorkItemID) != "" {
		turnCtx, cancel := context.WithCancel(turnCtx)
		defer cancel()
		toolFailureRun = &roleToolFailureRun{
			tracker: teamwork.NewWorkItemToolFailureTracker(spec.WorkItemID, spec.ToolFailure),
			cancel:  cancel,
		}
		turnCtx = withRoleToolFailureRun(turnCtx, toolFailureRun)
	}

	// 闸门只包"跑一轮"这一段（准入在内、执行在外）。引擎读在闸门外：handle 经
	// state.mu 发布、engine 在发布前写入，因此是安全的只读。
	engine := handle.engine
	handle.roundGate.Lock()
	// 系统提示按轮重设：技能目录随装配集合变，而引擎的 prompt 是建会话那一刻
	// 定死的（同值重设幂等；空集时不改动任何字节）。
	engine.SetSystemPrompt(spec.SystemPrompt)
	handle.setSystemPrompt(spec.SystemPrompt)
	if spec.FreshContext {
		// 隔离由构造保证：本轮的上下文完全由 spec.Input 自带（见 roleRoundSpec.FreshContext）。
		engine.ClearHistory()
	}
	output, err := engine.ChatStream(turnCtx, spec.Input, spec.OnDelta)
	handle.roundGate.Unlock()
	if toolFailureRun != nil && toolFailureRun.tracker.Stopped() {
		err = toolFailureRun.tracker.Error()
	}
	// 员工回合收口（阶梯提交）：这一轮结束 ⇒ 该角色会话的工具记录暂存一次性交给
	// 主会话累计（同步、返回即已入账；不丢 goroutine）。放在闸门之外——它只碰台账
	// 锁，与引擎回合闸门无关。失败路径同样收口：已经跑过的工具是发生过的读数。
	r.publishRoleTurnEnd(spec.MainSessionID, roleSessionID)
	if err != nil {
		// 执行面出错向上抛（治理循环透传）：不能吞成"没产出"，否则环会把它记成
		// 无进展并逃生，把模型/权限/存储的故障掩盖成"团队不干活"。
		return "", fmt.Errorf("角色回合 %s 失败: %w", roleName, err)
	}
	return strings.TrimSpace(output), nil
}

// roleSessionFor 取（必要时开）角色会话的引擎，并在**开的那一刻**把这个角色的权限
// 分配到权责表。
//
// "开的同时分配"不是顺序上的巧合：角色是在这一刻进入执行面的（谁在编、什么权责
// 到这一刻才随请求确定），权限分配必须与它同一个动作——否则会出现"已经在跑回合、
// 权限还没分配"的窗口，该窗口里角色回合按什么判都没有依据。
func (r *Runtime) roleSessionFor(spec roleRoundSpec) (*roleSessionHandle, error) {
	state := r.roleTurnState()
	roleSessionID := spec.RoleSessionID

	state.mu.Lock()
	if handle := state.sessions[roleSessionID]; handle != nil {
		state.mu.Unlock()
		return handle, nil
	}
	state.mu.Unlock()

	// 分配角色权限（路径与装配期同一个：AssignEmployeePermissions）。口径不可分配
	// （空/full/未识别且没有显式格子）时不写条目 = 真的继承宿主默认，不拿自造条目
	// 冒充继承。
	if err := r.AssignEmployeePermissions([]dto.RoleSpec{{
		RoleName:         spec.RoleName,
		ToolsPolicy:      spec.ToolsPolicy,
		PermissionGroups: spec.PermissionGroups,
	}}); err != nil {
		return nil, fmt.Errorf("角色回合：分配角色权限失败: %w", err)
	}

	// 角色会话的落盘键在开会话这一刻钉成主会话的项目：角色回合跑在哪个视图
	// 之上，与它自己的数据落在哪个项目，是两件事。DurableHistory 若按 Router
	// 活跃写作用域取值，teammate 的历史就随用户切视图漂进默认项目格——左栏
	// 「未关联会话」里那些 <main>-<team>-<role>-wi-<item> 正是这么来的。
	// 主会话 ID 缺失（部分装配/测试基座）时不写键：不拿""覆盖掉已有绑定。
	if mainSessionID := strings.TrimSpace(spec.MainSessionID); mainSessionID != "" {
		r.SetSessionWorkspace(roleSessionID, r.sessionWorkspaceID(mainSessionID))
	}

	engine, err := r.newRoleEngineWithHistory(roleSessionID, spec.SystemPrompt, spec.ResumeHistory)
	if err != nil {
		return nil, err
	}
	engine.SetSystemPrompt(spec.SystemPrompt)
	if spec.MaxLoops > 0 {
		engine.SetMaxLoops(spec.MaxLoops)
	}

	handle := &roleSessionHandle{
		id: roleSessionID, role: strings.TrimSpace(spec.RoleName), engine: engine,
		systemPrompt: spec.SystemPrompt,
	}
	state.mu.Lock()
	if state.sessions == nil {
		state.sessions = make(map[string]*roleSessionHandle)
	}
	// 并发下可能已被别人开好：保留先到的那一个（幂等，不泄漏第二个引擎）。
	if existing := state.sessions[roleSessionID]; existing != nil {
		state.mu.Unlock()
		return existing, nil
	}
	state.sessions[roleSessionID] = handle
	state.mu.Unlock()
	return handle, nil
}

// newRoleEngine 造一个角色会话的引擎：优先用注入的构造器（测试/严格隔离面），
// 否则用框架 Session（own loop + **节点级**上下文组件 + 独立 SessionID）。
//
// 为什么用节点级（而不是主会话级）上下文组件：主会话级的上下文控制器把压缩栈
// 锚在"当前活跃会话"（r.sessionContextStore() / r.MainSessionID）。角色回合一旦
// 触发压缩，帧就会写进**主会话**的压缩栈——那是跨会话写，不是隔离面。节点级
// 控制器用内存压缩栈 + "node" 段 ID，角色回合的上下文因此完全自成一体。
//
// 使用共享 AgentSessionFactory 为每个 WorkItem Session 建独立的
// DurableHistory：历史只落该 WorkItem 的 Session 键，不写主会话上下文。
func (r *Runtime) newRoleEngine(sessionID string) (roleEngine, error) {
	return r.newRoleEngineWithHistory(sessionID, "", nil)
}

func (r *Runtime) newRoleEngineWithHistory(sessionID, systemPrompt string, resumeHistory []types.Message) (roleEngine, error) {
	state := r.roleTurnState()
	state.mu.Lock()
	factory := state.newEngine
	state.mu.Unlock()
	if factory != nil {
		return factory(sessionID)
	}
	if r.agt == nil {
		return nil, errors.New("角色回合：agent 未装配（无账号/completer 时角色回合不可用）")
	}
	context := r.nodeContextComponents()
	if r.node == nil {
		// 节点协调器缺失（部分装配/测试基座）时退回主会话组件：功能可用，但
		// 隔离性降级（压缩栈会锚到活跃会话）。生产装配里 r.node 始终就绪。
		context = r.mainContextComponents()
	}
	context.SystemPrompt = strings.TrimSpace(systemPrompt)
	sessionFactory := agentsession.New(agentsession.Deps{
		Components: func() session.SessionComponents {
			return session.SessionComponents{
				// Agent 是 teammate 工具面：在框架 Agent 之上硬移除 fork_subagents。
				Agent:     teammateToolFace(r.agt),
				Context:   context,
				Telemetry: r.hook,
				Config:    session.SessionConfig{MaxLoops: roleTurnMaxLoops},
			}
		},
		ModelName:         func() string { return r.model },
		NewHistory:        r.newRoleHistory,
		WorkspaceResolver: r.sessionWorkspaceFor,
		InitialHistory: func(string) []types.Message {
			return append([]types.Message(nil), resumeHistory...)
		},
	})
	sess, err := sessionFactory.NewWithID(sessionID, r.roleLoopHooks())
	if err != nil {
		return nil, fmt.Errorf("角色回合：创建角色会话 %q 失败: %w", sessionID, err)
	}
	sess.SetMaxLoops(roleTurnMaxLoops)
	return sess, nil
}

// roleLoopHooks 返回角色回合的 ReAct 钩子集合：把工具调用与返回送到**按本轮身份选定的**
// 观察面。
//
// 两条路（互不相同的一件事，别把它们读成同一份数据的两份）：
//   - **员工做工回合**（ctx 上有 roleWorkScope）：送 `RoleToolActivity` → 装配根 →
//     application → 会话级事件 `teammate.tool.started/completed`。它就是 subagent 那条
//     实时钩子的员工侧对称面（子代理按 NodeID 归到 Plan 节点，员工按角色会话归位）。
//   - **ADVISOR 评审回合**（ctx 上挂了 goal 域的 TLStep sink）：送过程步骤（tl_steps.go），
//     评审的工具调用因此能被看见（"评审过程"）。
//
// 为什么用 ctx 而不是给 Session 传固定回调：角色会话引擎是**按角色会话缓存**的
// （一个角色开一次），而"这一轮是谁的活"与 sink 都是**按回合**的。把两者放 ctx 正好让
// "引擎活得久、回调只活一轮"两件事各归其位；流程结束即失效，不会把上一轮的观察面带到下一轮。
//
// 为什么只送工具步骤、不送模型正文：正文分片已经由 OnDelta 通道负责（见
// runtime_goal_tl.go）；两句分开可以让面板分别控制粒度——工具步骤是"可核对的事实"，
// 模型正文是"正在写什么"。
func (r *Runtime) roleLoopHooks() *session.LoopHooks {
	return &session.LoopHooks{
		OnToolStart: func(ctx context.Context, info session.ToolCallInfo) {
			r.reportRoleToolStart(ctx, info)
		},
		OnToolComplete: func(ctx context.Context, info session.ToolCallInfo) {
			r.reportRoleToolComplete(ctx, info)
		},
	}
}

// roleToolActivityLimit 是团队域 `ToolActivityLimit` 的同值常量别名（口径只有一份）。
const roleToolActivityLimit = teamdomain.ToolActivityLimit

// reportRoleToolStart 报告员工回合的一次工具调用开始（非员工回合 = 零成本 no-op）。
func (r *Runtime) reportRoleToolStart(ctx context.Context, info session.ToolCallInfo) {
	scope, ok := roleWorkScopeFrom(ctx)
	if !ok {
		return
	}
	r.snapshotRoleWorkItemTranscript(ctx)
	r.publishRoleToolActivity(dto.RoleToolActivity{
		ID:            roleToolActivityID(info),
		MainSessionID: scope.MainSessionID,
		RoleName:      scope.RoleName,
		RoleSessionID: scope.RoleSessionID,
		Name:          info.Name,
		Arguments:     truncateRunes(info.Arguments, roleToolActivityLimit),
		Status:        dto.ToolEventRunning.String(),
		StartedAt:     time.Now(),
		Turn:          info.Turn,
	})
}

// reportRoleToolComplete 报告员工回合的一次工具调用收口（成功/出错都在这一条上）。
func (r *Runtime) reportRoleToolComplete(ctx context.Context, info session.ToolCallInfo) {
	if run, ok := roleToolFailureRunFrom(ctx); ok && run.tracker.Observe(info.Name, info.Error) {
		if run.cancel != nil {
			run.cancel()
		}
	}
	scope, ok := roleWorkScopeFrom(ctx)
	if !ok {
		return
	}
	r.snapshotRoleWorkItemTranscript(ctx)
	status, message := dto.ToolEventSuccess, ""
	if info.Error != nil {
		status, message = dto.ToolEventError, info.Error.Error()
	}
	r.publishRoleToolActivity(dto.RoleToolActivity{
		ID:            roleToolActivityID(info),
		MainSessionID: scope.MainSessionID,
		RoleName:      scope.RoleName,
		RoleSessionID: scope.RoleSessionID,
		Name:          info.Name,
		Arguments:     truncateRunes(info.Arguments, roleToolActivityLimit),
		Status:        status.String(),
		Result:        truncateRunes(info.Result, roleToolActivityLimit),
		Error:         message,
		// 开始时刻由耗时反推：框架的 ToolComplete 只补 Result/Error/Duration
		// （见 session.ToolCallInfo），没有开始时刻可取——不编造一个"现在"。
		StartedAt: time.Now().Add(-info.Duration),
		Duration:  info.Duration,
		Turn:      info.Turn,
	})
}

// snapshotRoleWorkItemTranscript 在显式工具边界补一次 WorkItem transcript 快照。
// 进程在长工具或模型流中断时，恢复链至少能拿到最后一个已观察到的工具边界；
// 它只更新既有单元记录，不改变 WorkItem/作业状态。
func (r *Runtime) snapshotRoleWorkItemTranscript(ctx context.Context) {
	scope, ok := roleWorkScopeFrom(ctx)
	if !ok || strings.TrimSpace(scope.WorkItemID) == "" {
		return
	}
	r.saveTeamUnitTranscript(scope.MainSessionID, teamUnitRecordKey{
		NodeID:        teamwork.SceneNodeID(scope.RoleName, scope.WorkItemID),
		RoleSessionID: scope.RoleSessionID,
		Role:          scope.RoleName,
	})
}

// roleToolActivityID 是团队域 `ToolActivityID` 的同身份别名（稳定标识的口径只有一份）。
var roleToolActivityID = teamdomain.ToolActivityID

// publishRoleToolActivity 把一条员工工具活动交给观察者（未订阅 = 丢弃，不排队、不落盘）。
//
// 单向：只有后端 → 观察面。观察者不得回写本 Runtime 的状态（它是"正在发生什么"的
// 播报，不是控制面），因此这里在锁外调用，避免把订阅方的耗时带进回合路径。
func (r *Runtime) publishRoleToolActivity(activity dto.RoleToolActivity) {
	if r == nil {
		return
	}
	r.roleToolMu.Lock()
	observer := r.roleToolObserver
	r.roleToolMu.Unlock()
	if observer == nil {
		return
	}
	observer(activity)
}

// SetRoleToolCallback 注入**员工回合**工具活动的观察者（nil = 取消订阅）。
//
// 与 SetSubagentToolCallback 对称：那条把子代理工具活动投影到 Plan 节点，这条把员工
// 回合的工具活动投影到角色会话。装配根（main.go）把它接到 application 的
// HandleRoleToolActivity，再作为会话级事件下发。
func (r *Runtime) SetRoleToolCallback(callback func(dto.RoleToolActivity)) {
	if r == nil {
		return
	}
	r.roleToolMu.Lock()
	r.roleToolObserver = callback
	r.roleToolMu.Unlock()
}

// SetRoleTurnEndCallback 注入**员工回合收口**的观察者（nil = 取消订阅）。
//
// 存在理由（2026-10-19 方向 C）：工具记录走阶梯提交 —— 角色会话在做工期间只往
// 自己的暂存里累加，**这一轮结束时**才一次性交给主会话累计。回合边界只有本层知道
// （runRoleRound 的返回点），所以由这里通知一次；同步调用（返回即已入账）。
func (r *Runtime) SetRoleTurnEndCallback(callback func(mainSessionID, roleSessionID string)) {
	if r == nil {
		return
	}
	r.roleTurnEndMu.Lock()
	r.roleTurnEndObserver = callback
	r.roleTurnEndMu.Unlock()
}

// publishRoleTurnEnd 通知"这一轮员工回合收口了"（未订阅 = 丢弃，不排队、不落盘）。
func (r *Runtime) publishRoleTurnEnd(mainSessionID, roleSessionID string) {
	if r == nil {
		return
	}
	r.roleTurnEndMu.Lock()
	observer := r.roleTurnEndObserver
	r.roleTurnEndMu.Unlock()
	if observer == nil {
		return
	}
	observer(strings.TrimSpace(mainSessionID), strings.TrimSpace(roleSessionID))
}

// roleTurnSystemPrompt 组装员工回合的系统提示：**已登记的员工提示词优先**
// （Agent Team 面板"员工入职 → 提示词"），未登记时给一段最小的角色框架（明确
// "你是谁、这一轮要产出什么"），不冒充业务设定。
func (r *Runtime) roleTurnSystemPrompt(roleName string) string {
	if prompt := r.rolePromptFor(roleName); prompt != "" {
		return prompt
	}
	// 未登记提示词时的最小角色框架在域包（不冒充业务设定）。
	return teamdomain.DefaultRoleTurnPrompt(roleName)
}

// bindRoleProjectRoot 把角色会话的工具路径根对齐到主会话的项目根：角色读的
// 是同一个项目。不绑根时 FileSystem 工具无根可解析（ProjectScope 刻意没有
// "回落到进程工作目录"的兜底），角色回合的读工具会直接失败。
func (r *Runtime) bindRoleProjectRoot(mainSessionID, roleSessionID string) {
	if r == nil || r.projectScope == nil {
		return
	}
	if r.projectScope.RootFor(roleSessionID) != "" {
		return
	}
	root := r.projectScope.RootFor(mainSessionID)
	if root == "" {
		return
	}
	_ = r.projectScope.BindFor(roleSessionID, root)
}

// ReleaseRoleSessions 释放全部角色会话（进程收尾 / 会话清理）。角色会话是**派生
// 执行面**（引擎 + 内存历史），重建即正确；留着只会延长它们的生命。
//
// 注意：只清会话，**不清引擎构造器**——构造器是装配期注入的配置（不是派生状态），
// 释放会话后按同一配置重建才是正确语义。
func (r *Runtime) ReleaseRoleSessions() {
	if r == nil {
		return
	}
	r.roleTurnsMu.Lock()
	state := r.roleTurns
	r.roleTurnsMu.Unlock()
	if state == nil {
		return
	}
	state.mu.Lock()
	released := make([]string, 0, len(state.sessions))
	for sessionID := range state.sessions {
		released = append(released, sessionID)
	}
	state.sessions = nil
	state.mu.Unlock()
	// 角色会话的 workspace 键随会话一起回收：键是派生执行面的一部分
	// （开会话时钉成主会话项目），留着会让下一次同名开会话读到上一个主会话
	// 的项目。
	r.forgetSessionWorkspaces(released)
}

// RoleSessionIDs 返回当前已打开的角色会话号（排序无关，巡检/诊断面）。
func (r *Runtime) RoleSessionIDs() []string {
	if r == nil {
		return nil
	}
	r.roleTurnsMu.Lock()
	state := r.roleTurns
	r.roleTurnsMu.Unlock()
	if state == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	ids := make([]string, 0, len(state.sessions))
	for id := range state.sessions {
		ids = append(ids, id)
	}
	return ids
}

// teammateExcludedTools 是 teammate（员工 / ADVISOR 评审者）角色会话**硬移除**的
// 工具名（D6：不设开关）。
//
// 为什么是硬移除而不是开关或运行期判断：
//   - 一角色一 teammate 已经定死（D8），若 teammate 还能 fork 子代理，嵌套分叉会
//     **绕过人数上限**——"限制在编 teammate"这条产品约束当场失效；
//   - teammate 绑 worktree，子代理会派生**孙 worktree**；生命周期说不清就会留下
//     删不干净的检查点与孤儿作业（正是 D6 要堵的那条路）；
//   - 需要并行广度时的正确做法是 **leader 多派几个 teammate**，而不是让 teammate
//     再分叉。
var teammateExcludedTools = []string{"fork_subagents"}

// teammateAgent 是 teammate 角色会话的**工具面收窄层**：在框架 Agent 之上把
// teammateExcludedTools 从可见面剔除，并在派发口直接拒绝（防手写调用绕过可见面）。
//
// 收窄是**装配期**决定的（工具面在角色会话建起来的那一刻就是收窄的），而不是每
// 一轮再判断一次——"装配即无此工具"比"运行时记得拦它"可靠。
type teammateAgent struct {
	inner    session.Agent
	excluded map[string]struct{}
}

// teammateToolFace 把框架 Agent 包成 teammate 工具面。inner 为 nil 时原样返回 nil，
// 保持"未装配 agent"的既有错误语义（不把 nil 包成一个非 nil 的空壳）。
func teammateToolFace(inner session.Agent) session.Agent {
	if inner == nil {
		return nil
	}
	excluded := make(map[string]struct{}, len(teammateExcludedTools))
	for _, name := range teammateExcludedTools {
		excluded[name] = struct{}{}
	}
	return &teammateAgent{inner: inner, excluded: excluded}
}

func (a *teammateAgent) LLM() types.ChatCompleter { return a.inner.LLM() }

func (a *teammateAgent) VisibleTools(ctx context.Context) []types.Tool {
	tools := a.inner.VisibleTools(ctx)
	filtered := make([]types.Tool, 0, len(tools))
	for _, tool := range tools {
		if _, banned := a.excluded[tool.Function.Name]; banned {
			continue
		}
		filtered = append(filtered, tool)
	}
	return filtered
}

func (a *teammateAgent) Dispatch(ctx context.Context, name, argsJSON string) (string, error) {
	if _, banned := a.excluded[name]; banned {
		return "", fmt.Errorf("角色回合：%s 不在 teammate 工具面内（D6 硬移除；需要并行广度请让 leader 再派 teammate）", name)
	}
	return a.inner.Dispatch(ctx, name, argsJSON)
}

var _ session.Agent = (*teammateAgent)(nil)
