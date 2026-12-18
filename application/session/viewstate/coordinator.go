// Package view_state owns the Application-visible Snapshot, message sequence, event
// revision and runtime projection. It embeds the shared state kernel; runtime
// projection collection happens lock-free on external ports, and applying
// happens under Core.ViewMu. Worktable refresh is injected as a function port so
// the view never reaches into the work table implementation.
package view_state

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/event"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

// SubagentContextMarker 标记子代理产出块（模型不误读为普通用户轮次）。
const SubagentContextMarker = "[子代理产出] "

// Deps 是 view_state 的装配输入。
type Deps struct {
	Core *state.Core
	// Units 是会话域（阶段 B：每会话可见投影的唯一所有者；本域只读/写单元
	// 内的 View，不自行持有会话容器）。
	Units *session.Domain
	// CurrentEffort 返回指定会话的 effort 级别（prompt 域；runtime 投影用；
	// G4：会话优先，未选择回退进程默认）。
	CurrentEffort func(sessionID string) string
	// CurrentFullAccess 返回指定会话生效的全权模式（G4：会话选择优先，
	// 未选择回退进程默认/引擎门值）。
	CurrentFullAccess func(sessionID string) bool
	// CurrentPermissionProfile 返回指定会话生效的权限模式（G4：会话选择优先，
	// 未选择回退进程默认模式）。它是 CurrentFullAccess 的模式化形态。
	CurrentPermissionProfile func(sessionID string) string
	// CurrentAllowDesktop 返回指定会话的「允许操作电脑」开关（默认 false）。
	// 它不是第五个模式，只是同一个会话上的收窄开关投影。
	CurrentAllowDesktop func(sessionID string) bool
	// CurrentAllowNet 返回指定会话的「允许联网」开关（默认 false）。
	// 它不是第五个模式，只是同一个会话上的能力开关投影。
	CurrentAllowNet func(sessionID string) bool
	// ToolPermissionGroups 返回「工具名 → 权限组」目录（进程级读数；runtime
	// 快照 tool_permission_groups 的数据源，前端工具图标判定唯一数据面）。
	// 判据唯一在权限路由组表（引擎侧实现，装配处经 contract 端口注入）；
	// nil 时投影目录缺省，前端整块回退默认图标。
	ToolPermissionGroups func() map[string]string
	// CurrentReasoningEffort / CurrentLoopLimit 返回 composer 底部两条独立拉条的
	// **进程级**读数（推理强度 / 循环次数）。刻意**不分会话**：引擎的循环上限只有
	// 一份、账号池的思考强度也只有一个（一账号一个 ChatClient），按会话返回会是
	// 假读数——会话化那一步（代码注释里的"刀 4"）没做之前，"每会话一份"只能是
	// 界面上写得出来、后端做不到。
	// 这两个回调存在的原因：runtime 投影每次整份重建 Runtime，读数必须由
	// application/assembly 反哺进投影，否则投影一跑（每个回合尾、每次工具边界）拉条
	// 就被清零。
	CurrentReasoningEffort func() string
	CurrentLoopLimit       func() int
	// CurrentSessionID 返回当前视图指针会话（线程安全；投影收集在锁外
	// 读取视图归属——视图指针在 session.Domain actor，不经快照镜像）。
	CurrentSessionID func() string
	// RefreshWorkTableLocked 在锁内重建工作表格投影（work_table 域；
	// 调用方已持有 Core.ViewMu）。任务注册表与后台作业投影都必须**锁外采样**
	// 后按值传入——后台作业投影会做文件 I/O，锁内采样即把慢活算进临界区。
	RefreshWorkTableLocked func(tasks []dto.TaskRecord, asyncRuns []dto.AsyncRunRecord)
	// Tasks 提供任务级 skill 激活投影（「目标」面板数据源）。
	Tasks interface {
		ActiveSkillIDs() []string
		GoalSkillActive() bool
		RoleRoundFor(sessionID string) uint64
	}
	// DraftView returns the active draft identity and its workspace binding.
	// Both values are view facts; the caller remains the draft-slot owner.
	DraftView func() (sessionID, workspaceID string)
	// TitleForSession returns the session catalog title without falling back to
	// the active view name.
	TitleForSession func(sessionID string) string
	// Goals 提供会话级 goal 治理只读视图（无 goal 返回 nil；前端据此渲染
	// 「目标 + 治理」面板）。nil 时投影留空（未装配 goal 协调器）。
	Goals interface {
		GoalGovernanceViewFor(sessionID string) *dto.GoalGovernanceView
	}
	// ContextUsage 提供会话上下文分段占用读面（kernel/context owner；四区 +
	// 工具 schema + board 粗估）。nil 时投影留空（未装配 context 协调器），
	// 前端整块退场。裁决与口径见
	// docs/2026-11-07-context-usage-panel/plan.md §5。
	ContextUsage interface {
		ContextUsageViewFor(sessionID string) *dto.ContextUsageView
	}
	// CompactionLatency 提供被动压缩（自动路径）兑换时延的聚合读面
	// （进程级样本环，跨会话聚合；owner 是 kernel/context）。nil 时投影留空，
	// 前端 "—"。
	CompactionLatency interface {
		CompactionLatencyStats() dto.CompactionLatencyStats
	}
	// Limits 返回当前生效的运行时上限（窗口配置）。
	Limits func() dto.ViewLimits
	// InputSuggestions returns the process-owned completion catalog. It is a
	// local read of the same application/input directory used by Suggestions.
	InputSuggestions func() []dto.Suggestion
}

// Coordinator 拥有用户可见快照、消息序列与事件修订号。
type Coordinator struct {
	*state.Core
	units                    *session.Domain
	currentEffort            func(string) string
	currentFullAccess        func(string) bool
	currentPermissionProfile func(string) string
	currentAllowDesktop      func(string) bool
	currentAllowNet          func(string) bool
	currentReasoning         func() string
	currentLoopLimit         func() int
	currentSessionID         func() string
	refreshWorkTableLocked   func([]dto.TaskRecord, []dto.AsyncRunRecord)
	tasks                    interface {
		ActiveSkillIDs() []string
		GoalSkillActive() bool
		RoleRoundFor(sessionID string) uint64
	}
	goals interface {
		GoalGovernanceViewFor(sessionID string) *dto.GoalGovernanceView
	}
	contextUsage interface {
		ContextUsageViewFor(sessionID string) *dto.ContextUsageView
	}
	compactionLatency interface {
		CompactionLatencyStats() dto.CompactionLatencyStats
	}
	limits           func() dto.ViewLimits
	inputSuggestions func() []dto.Suggestion
	// toolPermissionGroups 是「工具名 → 权限组」目录读数（进程级；Deps 注入）。
	toolPermissionGroups func() map[string]string
	draftView            func() (sessionID, workspaceID string)
	titleForSession      func(sessionID string) string
	// turnSpeakers 是**每会话独立**的"本回合人设主体"（键 = 会话 ID；读写都在
	// Core.ViewMu 下）。v30 M2 尾巴（同室多 Dot 人设切换）：回合开始时由宿主
	// 回合事务写入（Request.SpeakerRoleName），本回合内追加的 assistant/tool 行
	// 的发言者归属（RoleName）从这里读——缺席 = 空串 = 按主体默认（main）落款。
	// 共享会话的视角投影（S02）据此判定"这条 assistant 行是谁说的"。
	turnSpeakers map[string]string
	// messageSeq 是**每会话独立**的可见消息派号（键 = 会话 ID；所有读写都在
	// Core.ViewMu 下，与其它 *Locked 方法同一临界区）。此前是进程级单计数器：
	// 会话 A 跑过之后新建会话 B，B 的第一条消息会接着 A 的号（例如 message-137），
	// 而恢复路径的消息 ID 由**本会话事件 seq** 派生（message-%d）——两套空间不
	// 一致，同一条消息跨重启还会换 ID。改为每会话派号后：新会话从 message-1 起，
	// 且与事件 seq 空间对齐（2026-09-11 修复）。
	messageSeq map[string]uint64
	// viewEpoch/sessionViewIntent are the per-session activation clock and
	// intent. restoring/restoreSig own the cold-restore transition and wakeup
	// signal. All fields are protected by Core.ViewMu.
	viewEpoch         uint64
	sessionViewIntent map[string]uint64
	restoring         map[string]struct{}
	restoreSig        chan struct{}
}

// NewCoordinator 构造 view 域协调器。
func NewCoordinator(deps Deps) *Coordinator {
	return &Coordinator{
		Core:                     deps.Core,
		units:                    deps.Units,
		currentEffort:            deps.CurrentEffort,
		currentFullAccess:        deps.CurrentFullAccess,
		currentPermissionProfile: deps.CurrentPermissionProfile,
		currentAllowDesktop:      deps.CurrentAllowDesktop,
		currentAllowNet:          deps.CurrentAllowNet,
		currentReasoning:         deps.CurrentReasoningEffort,
		currentLoopLimit:         deps.CurrentLoopLimit,
		currentSessionID:         deps.CurrentSessionID,
		refreshWorkTableLocked:   deps.RefreshWorkTableLocked,
		tasks:                    deps.Tasks,
		draftView:                deps.DraftView,
		titleForSession:          deps.TitleForSession,
		goals:                    deps.Goals,
		contextUsage:             deps.ContextUsage,
		compactionLatency:        deps.CompactionLatency,
		limits:                   deps.Limits,
		inputSuggestions:         deps.InputSuggestions,
		toolPermissionGroups:     deps.ToolPermissionGroups,
		messageSeq:               make(map[string]uint64),
		sessionViewIntent:        make(map[string]uint64),
		restoring:                make(map[string]struct{}),
		restoreSig:               make(chan struct{}),
	}
}

// RuntimeStateProjection 是一次锁外收集的 runtime 投影（应用时只拷贝
// 已拥有的值）。
type RuntimeStateProjection struct {
	SessionID string
	Runtime   model.RuntimeState
	Tasks     []dto.TaskRecord
	// AsyncRuns 是后台作业投影（工作表格用）。它在**锁外**收集：宿主实现会对每条
	// 作业做 stat + 读日志末窗（文件 I/O），持 Core.ViewMu 采样就是把进程级视图锁
	// 押在一次慢活上（2026-09-29 锁面审计 §2.5）。
	AsyncRuns []dto.AsyncRunRecord
}

// SnapshotView 返回权威快照深拷贝。
func (c *Coordinator) SnapshotView() model.Snapshot {
	c.ViewMu.RLock()
	snapshot := model.CloneSnapshot(c.Snapshot)
	c.ViewMu.RUnlock()
	return snapshot
}

// Subscribe 订阅事件流。
func (c *Coordinator) Subscribe(buffer int) event.Subscription {
	return c.Events.Subscribe(buffer)
}

// SubscribeSession returns events owned by sessionID, or by the current view
// when sessionID is empty. Process-wide events use the same empty-session
// routing key as their producers and are delivered to every session filter.
func (c *Coordinator) SubscribeSession(sessionID string, buffer int) (event.Subscription, error) {
	if c == nil {
		return event.Subscription{}, errors.New("view state is not assembled")
	}
	hub, ok := c.Events.(interface {
		SubscribeFiltered(func(event.Event) bool, int) event.Subscription
	})
	if !ok {
		return event.Subscription{}, errors.New("event hub does not support session-scoped subscriptions")
	}
	return hub.SubscribeFiltered(c.sessionEventFilter(strings.TrimSpace(sessionID)), buffer), nil
}

// SubscribeSessionWithReplay has the same ownership filter as SubscribeSession
// and additionally retains a bounded replay window when the assembled hub
// supports it. Hubs without replay support retain the legacy overflow
// semantics.
func (c *Coordinator) SubscribeSessionWithReplay(sessionID string, buffer, replayWindow int) (event.Subscription, error) {
	if c == nil {
		return event.Subscription{}, errors.New("view state is not assembled")
	}
	hub, ok := c.Events.(interface {
		SubscribeWithReplay(func(event.Event) bool, int, int) event.Subscription
	})
	if !ok {
		return c.SubscribeSession(sessionID, buffer)
	}
	return hub.SubscribeWithReplay(c.sessionEventFilter(strings.TrimSpace(sessionID)), buffer, replayWindow), nil
}

func (c *Coordinator) sessionEventFilter(sessionID string) func(event.Event) bool {
	if sessionID != "" {
		return func(delivered event.Event) bool {
			if delivered.Kind == event.EventResyncRequired || delivered.Kind == event.EventExitRequested {
				return delivered.SessionID == ""
			}
			return delivered.SessionID == sessionID
		}
	}
	return func(delivered event.Event) bool {
		if delivered.Kind == event.EventResyncRequired || delivered.Kind == event.EventExitRequested {
			return delivered.SessionID == ""
		}
		activeID := ""
		if c.units != nil {
			activeID = c.units.ActiveID()
		}
		return delivered.SessionID == "" || delivered.SessionID == activeID
	}
}

// CollectRuntimeProjection 锁外调用外部端口收集当前视图会话的 runtime
// 投影（M3/M5：引擎活跃别名不是事实源——草稿早分配 SID 后引擎
// SessionID() 在未建 bundle 阶段为空，路由必须读视图指针）。
func (c *Coordinator) CollectRuntimeProjection(ctx context.Context) RuntimeStateProjection {
	return c.CollectRuntimeProjectionFor(ctx, c.viewSessionID())
}

// viewSessionID 返回当前视图指针会话（装配注入的 Domain.ActiveID；未注入
// 时回退快照镜像——仅直接构造的测试桩路径）。
func (c *Coordinator) viewSessionID() string {
	if c.currentSessionID != nil {
		return c.currentSessionID()
	}
	return c.Snapshot.Session.ID
}

// CollectRuntimeProjectionFor 按显式会话收集 runtime 投影（G1：会话槽的
// 写入方必须知道自己的 sid，不能回读引擎活跃别名——后台会话运行时引擎
// 别名仍指向视图会话）。已有 per-session 端口优先（tokens/tasks/skills），
// 未具备的字段（todo 清单、subagent 树、replan 指标）在 G3/G4 分型前
// 暂时保留进程/视图口径，槽位内容以回合尾与工具边界的 For 收集为准。
func (c *Coordinator) CollectRuntimeProjectionFor(ctx context.Context, sessionID string) RuntimeStateProjection {
	effort := ""
	if c.currentEffort != nil {
		effort = c.currentEffort(sessionID)
	}
	// 两条独立拉条的读数：进程级原件（见 Deps 注释），与 effort 的会话槽分开取。
	reasoningEffort := ""
	if c.currentReasoning != nil {
		reasoningEffort = c.currentReasoning()
	}
	loopLimit := 0
	if c.currentLoopLimit != nil {
		loopLimit = c.currentLoopLimit()
	}
	projection := RuntimeStateProjection{
		SessionID: sessionID,
		Runtime: model.RuntimeState{
			Model:              c.Deps.Runtime.Model(),
			Provider:           c.Deps.Runtime.Provider(),
			Plugin:             c.Deps.Runtime.ActivePlugin(),
			Effort:             effort,
			ReasoningEffort:    reasoningEffort,
			LoopLimit:          loopLimit,
			FullAccess:         c.fullAccessFor(sessionID),
			PermissionProfile:  c.permissionProfileFor(sessionID),
			AllowDesktop:       c.allowDesktopFor(sessionID),
			AllowNet:           c.allowNetFor(sessionID),
			PermissionProfiles: dto.PermissionProfiles(),
			VisibleTools:       append([]model.Tool(nil), c.Deps.Runtime.VisibleTools(ctx)...),
			Skills:             append([]model.SkillInfo(nil), c.Deps.Skills.All()...),
			Tokens:             c.tokenCountFor(sessionID),
			Plugins:            append([]model.PluginInfo(nil), c.Deps.Plugins.All()...),
			Accounts:           append([]model.AccountInfo(nil), c.Deps.Runtime.Accounts()...),
			TodoItems:          append([]dto.TodoItem(nil), c.Deps.Runtime.TodoSnapshot()...),
			ScheduledTasks:     append([]dto.ScheduledTaskStatus(nil), c.Deps.Runtime.ScheduledTasksSnapshot()...),
			ScheduledCommands:  append([]dto.ScheduledCommandInfo(nil), c.Deps.Runtime.ScheduledCommands()...),
		},
		// 后台作业投影同样在锁外采样（Deps.Runtime.AsyncRunsSnapshot()）。
		AsyncRuns: c.Deps.Runtime.AsyncRunsSnapshot(),
	}
	if c.inputSuggestions != nil {
		projection.Runtime.InputSuggestions = append([]dto.Suggestion(nil), c.inputSuggestions()...)
	}
	// 「工具名 → 权限组」目录：进程级读数随快照整份下发（与 PermissionTiers
	// 同层）；未注入（极简宿主/测试桩）时缺省，前端整块回退默认图标。
	if c.toolPermissionGroups != nil {
		projection.Runtime.ToolPermissionGroups = c.toolPermissionGroups()
	}
	if c.tasks != nil {
		projection.Runtime.ActiveSkills = append([]string(nil), c.activeSkillIDsFor(sessionID)...)
		projection.Runtime.GoalSkillActive = c.goalSkillActiveFor(sessionID)
		if cachePort, ok := c.tasks.(interface {
			ContextCacheViewFor(string) *dto.ContextCacheView
		}); ok {
			projection.Runtime.ContextCache = cachePort.ContextCacheViewFor(sessionID)
		}
	}
	if c.contextUsage != nil {
		if usage := c.contextUsage.ContextUsageViewFor(sessionID); usage != nil {
			projection.Runtime.ContextUsage = usage
		}
	}
	if c.compactionLatency != nil {
		if stats := c.compactionLatency.CompactionLatencyStats(); stats.Samples > 0 {
			copyStats := stats
			projection.Runtime.ContextCompactionStats = &copyStats
		}
	}
	if c.goals != nil {
		if goalView := c.goals.GoalGovernanceViewFor(sessionID); goalView != nil {
			copyView := *goalView
			projection.Runtime.GoalGovernance = &copyView
		}
	}
	// 工作表格是**项目/全局**读模型（跨会话台账）：无论视图会话还是后台
	// 会话，都取全局注册表合并快照（TaskSnapshot）——会话只是条目的产生地，
	// 不是表格的作用域，切走/新建都不丢行。会话级读面（持久化落盘、请求
	// 尾部打点块）另走 TaskSnapshotFor，不在这里。
	projection.Tasks = c.Deps.Runtime.TaskSnapshot()
	return projection
}

// fullAccessFor 返回指定会话生效的全权模式（G4：会话选择优先；未选择时
// 回退进程默认/引擎门值）。
func (c *Coordinator) fullAccessFor(sessionID string) bool {
	if c.currentFullAccess != nil {
		return c.currentFullAccess(sessionID)
	}
	return c.Deps.Runtime.FullAccess()
}

// permissionProfileFor 返回指定会话生效的权限模式（G4：会话选择优先；未选择时
// 回退进程默认模式）。未知值 fail-closed 到 confirm。
func (c *Coordinator) permissionProfileFor(sessionID string) string {
	if c.currentPermissionProfile != nil {
		return c.currentPermissionProfile(sessionID)
	}
	if profile := c.Deps.Runtime.PermissionProfile(); profile != "" {
		return profile
	}
	return string(dto.PermissionProfileConfirm)
}

// allowDesktopFor 返回指定会话的「允许操作电脑」开关（默认 false）。
func (c *Coordinator) allowDesktopFor(sessionID string) bool {
	if c.currentAllowDesktop != nil {
		return c.currentAllowDesktop(sessionID)
	}
	return false
}

// allowNetFor 返回指定会话的「允许联网」开关（默认 false）。
func (c *Coordinator) allowNetFor(sessionID string) bool {
	if c.currentAllowNet != nil {
		return c.currentAllowNet(sessionID)
	}
	return false
}

// tokenCountFor 返回指定会话的 token 计数（有 per-session 端口优先；
// 否则回退全局合计——单会话宿主语义不变）。
func (c *Coordinator) tokenCountFor(sessionID string) string {
	if forTokens, ok := c.Deps.Engine.(interface{ TokenCountFor(string) string }); ok {
		return forTokens.TokenCountFor(sessionID)
	}
	return c.Deps.Engine.TokenCount()
}

// activeSkillIDsFor 返回指定会话的任务激活 skill ID（per-session 端口
// 优先；未实现时回退活跃视图口径）。
func (c *Coordinator) activeSkillIDsFor(sessionID string) []string {
	if forSkills, ok := c.tasks.(interface{ ActiveSkillIDsFor(string) []string }); ok {
		return forSkills.ActiveSkillIDsFor(sessionID)
	}
	return c.tasks.ActiveSkillIDs()
}

// goalSkillActiveFor 返回指定会话的 goal skill 激活判定。
func (c *Coordinator) goalSkillActiveFor(sessionID string) bool {
	if forSkills, ok := c.tasks.(interface{ GoalSkillActiveFor(string) bool }); ok {
		return forSkills.GoalSkillActiveFor(sessionID)
	}
	return c.tasks.GoalSkillActive()
}

// ApplyRuntimeProjectionLocked 应用 runtime 投影到当前活跃会话（保留 Plan/
// Account 指针，锁内重建工作表格；委托 For 变体）。
func (c *Coordinator) ApplyRuntimeProjectionLocked(projection RuntimeStateProjection) {
	c.ApplyRuntimeProjectionForLocked(c.Snapshot.Session.ID, projection)
}

// ApplyRuntimeProjectionForLocked 应用 runtime 投影到指定会话（G1）：
// 投影写该会话自己的 Runtime 槽；仅当 sid 是视图指针时镜像
// Snapshot.Runtime 并重建视图工作表格。调用方持有 Core.ViewMu。
func (c *Coordinator) ApplyRuntimeProjectionForLocked(sessionID string, projection RuntimeStateProjection) {
	unit := c.units.Unit(sessionID)
	if unit == nil {
		if sessionID == "" {
			unit = session.NewDraftUnit()
		} else {
			unit, _ = session.NewSessionUnit(sessionID)
		}
		c.units.Register(unit)
	}
	existing := unit.RuntimeState()
	plan := existing.Plan
	account := existing.Account
	if sessionID == c.Snapshot.Session.ID {
		plan = c.Snapshot.Runtime.Plan
		account = c.Snapshot.Runtime.Account
	}
	// 视图会话身份解耦：Snapshot.Session.ID 只由装配/物化/恢复/热挂载/卸载
	// 路径显式设置，绝不随引擎活跃别名（projection.SessionID）被覆写——否则
	// 热挂载运行中会话后，引擎旧别名会在下一次 runtime 投影时把视图顶回旧
	// 会话（工具/LLM 事件串会话、视图表现混乱、动态更新丢失）。
	runtime := projection.Runtime
	if runtime.Plan == nil {
		runtime.Plan = plan
	}
	if runtime.Account == "" {
		runtime.Account = account
	}
	unit.SetRuntimeState(runtime)
	if sessionID == c.Snapshot.Session.ID {
		c.Snapshot.Runtime = runtime
		c.refreshWorkTableLocked(projection.Tasks, projection.AsyncRuns)
	}
}

// AppendMessageLocked 追加一条可见消息到当前活跃会话（调用方持有
// Core.ViewMu；委托 AppendMessageLockedFor）。
func (c *Coordinator) AppendMessageLocked(role, content string, tool *model.ToolCall) *model.Message {
	return c.AppendMessageLockedFor(c.Snapshot.Session.ID, role, content, tool)
}

// AppendMessageWithOriginLocked appends one attributed message to the current
// view session.
func (c *Coordinator) AppendMessageWithOriginLocked(role, content string, tool *model.ToolCall, origin model.MessageOrigin) *model.Message {
	return c.AppendMessageWithOriginLockedFor(c.Snapshot.Session.ID, role, content, tool, origin)
}

// AppendMessageLockedFor 追加一条可见消息到指定会话（阶段 1：可见对话收进
// 每会话 SessionView；活跃会话同步镜像 Snapshot，后台会话只写自身 scope，
// hot_attach 回看有数据）。
func (c *Coordinator) AppendMessageLockedFor(sessionID, role, content string, tool *model.ToolCall) *model.Message {
	return c.AppendMessageWithOriginLockedFor(sessionID, role, content, tool, model.MessageOrigin{})
}

// AppendMessageWithOriginLockedFor 追加一条带群聊归属的可见消息：归属字段
// （含多线谱类别 origin.Kind）随消息一起进前端载荷，聊天区据此把过程归到
// EXEC/ADVISOR（my_design §8.3）。零值 origin 与 AppendMessageLockedFor 等价
// （旧数据仍按 provider role 渲染）。
func (c *Coordinator) AppendMessageWithOriginLockedFor(sessionID, role, content string, tool *model.ToolCall, origin model.MessageOrigin) *model.Message {
	if role == "assistant" || role == "tool_result" {
		content = model.StripThoughtBlocks(content)
	}
	view := c.sessionViewLocked(sessionID)
	var message *model.Message
	view.Mutate(func(v *session.View) {
		// 可见正文已被内容 LRU 卸载（视图未激活且空闲时释放）时又来了新消息：
		// 历史窗口标志仍在，但窗口已空——把窗口原地重置为「以这条新消息为
		// 尾」并清「内容未加载」标志。否则 append 会把新消息判成「窗口未贴尾」
		// 而不写进窗口（前端拿不到正文），或写进一个没有历史的空窗口导致
		// offset 自相矛盾。置位只发生在卸载，那时窗口必为空。
		if v.ContentUnloaded {
			v.ContentUnloaded = false
			v.Conversation = nil
			v.HistoryOffset = v.TotalMessages
			v.SetDurableCount(0)
			v.ResetStreamBuffer()
		}
		c.messageSeq[sessionID]++
		id := fmt.Sprintf("message-%d", c.messageSeq[sessionID])
		if origin.ID != "" {
			id = origin.ID
			c.AdvanceMessageSeqForLocked(sessionID, []model.Message{{ID: id}})
		}
		next := model.Message{
			ID: id, Role: role, Content: content, Tool: tool, CreatedAt: time.Now(),
			Kind: origin.Kind, EventSeq: origin.EventSeq,
			RoleName: origin.RoleName, RoleSessionID: origin.RoleSessionID,
			RoundID: origin.RoundID, UnitSeq: origin.UnitSeq,
			ClientMsgIDs: append([]string(nil), origin.ClientMsgIDs...),
			// 回合身份与提交身份同一条纪律（M2 单一身份源）：随行复制，快照权威行
			// 据此被前端认出"就是本轮那一行"，overlay 不再按正文兜底补第二条
			// turn:*:user 临时行。旧 origin 无 TurnID 时字段缺席，前端退回既有链。
			TurnID: origin.TurnID,
			// 用户行随行的图片跟着行走（同 origin）：可见消息是事件行的投影，
			// 图片是内容的一部分，不该在"视图"这一层丢掉。
			Images: origin.Images,
			// 文档附件与图片同一条纪律：只带 ref + 展示元数据，字节仍在媒体分区。
			Documents: origin.Documents,
		}
		// 历史浏览模式（可见窗口已锚定在更早位置、未贴尾）：新消息属于窗口
		// 之后，只推进总数，不写进可见窗口——写进去会在窗口尾部插出一个洞
		// （前端按顺序渲染，窗口外内容缺失表现为断层），并且把正在回看的
		// 用户强行拽回尾部、阅读位置被抢。正文由 message.added 事件带回，
		// 前端据 total_messages 与 offset+窗口条数之差提示「下方还有新内容」。
		// 回看历史时到达的**用户行**开启新一轮对话：用户主动发言意味着「从现在
		// 起看最新」——结束回看，把窗口原地重置为「以这条新消息为尾」，再照常
		// 追加。不这样做，这一轮的行只会计进 TotalMessages 而不进可见窗口：前端
		// reducer 在 historyWindowed 时同样不落 message.added（避免窗口与尾之间
		// 的断层），用户看到的是「自己的输入被吞、整个回合界面一动不动」，只有
		// 等下一条消息或手动「回到最新」才看得到（用户报告）。
		// 助手/工具行不适用这条：它们随回合而来、不表达「我要看最新」，到达时
		// 用户多半正在读旧账（TestAppendWhileBrowsingHistoryKeepsWindow 钉住的
		// 正是那一侧）。
		if role == "user" && !viewWindowTailAligned(v) {
			endBrowsingForNewTurn(v)
		}
		if !viewWindowTailAligned(v) {
			if count, ok := v.CachedDurableCount(); ok {
				v.SetDurableCount(count)
			}
			if IsDialogueMessage(next) {
				v.TotalMessages++
			}
			message = &next
			return
		}
		v.Conversation = append(v.Conversation, next)
		if IsDialogueMessage(next) {
			v.TotalMessages++
		}
		c.boundViewTailLocked(v)
		message = &v.Conversation[len(v.Conversation)-1]
	})
	c.mirrorActiveViewLocked(sessionID, view)
	if message != nil && message.ID != "" {
		return message
	}
	return message
}

// sessionViewLocked 返回指定会话的可见投影（按需创建会话域单元；调用方持有
// Core.ViewMu，域内锁序为 Core.ViewMu → Domain.mu，不反向）。
func (c *Coordinator) sessionViewLocked(sessionID string) *session.View {
	unit := c.units.Unit(sessionID)
	if unit == nil {
		if sessionID == "" {
			unit = session.NewDraftUnit()
		} else {
			unit, _ = session.NewSessionUnit(sessionID)
		}
		c.units.Register(unit)
	}
	return unit.View
}

// SessionViewLocked 返回指定会话的可见投影（core 域恢复/回看路径用；
// 调用方持有 Core.ViewMu）。
func (c *Coordinator) SessionViewLocked(sessionID string) *session.View {
	return c.sessionViewLocked(sessionID)
}

// SessionViewMutateLocked 在指定会话可见投影的 View.mu 内应用变更（G5 访问
// 器化：View 字段写一律经 View.mu，调用方持有 ViewMu 时同样安全——View.mu
// 是叶子锁，任何路径都不在持 View.mu 时反向获取 ViewMu）。
func (c *Coordinator) SessionViewMutateLocked(sessionID string, mutate func(*session.View)) {
	view := c.sessionViewLocked(sessionID)
	if view == nil || mutate == nil {
		return
	}
	view.Mutate(mutate)
}

// SessionViewReadLocked 在指定会话可见投影的 View.mu（读）内读取字段快照
// （G5 访问器化：与 Mutate 同锁序，镜像/增量/工具写回共用 View.mu 叶子锁）。
func (c *Coordinator) SessionViewReadLocked(sessionID string, read func(*session.View)) {
	view := c.sessionViewLocked(sessionID)
	if view == nil || read == nil {
		return
	}
	view.Read(read)
}

// SetSessionViewLocked 装载指定会话的可见投影（冷加载/恢复路径；调用方
// 持有 Core.ViewMu）。活跃会话同步镜像 Snapshot。
func (c *Coordinator) SetSessionViewLocked(sessionID string, view *session.View) {
	if view == nil {
		return
	}
	unit := c.units.Unit(sessionID)
	if unit == nil {
		if sessionID == "" {
			unit = session.NewDraftUnit()
		} else {
			unit, _ = session.NewSessionUnit(sessionID)
		}
		c.units.Register(unit)
	}
	// G5 访问器化：单元 View 指针一经注册不再被整体替换（避免与并发读
	// unit.View 的路径构成指针字段竞争）；装载在 View.mu 内逐字段拷贝。
	unit.View.Mutate(func(target *session.View) {
		target.Conversation = append([]model.Message(nil), view.Conversation...)
		target.Chat = view.Chat
		target.ReadFiles = append([]model.ReadFileRef(nil), view.ReadFiles...)
		target.ReviewRequest = dto.CloneReviewRequest(view.ReviewRequest)
		target.TotalMessages = view.TotalMessages
		target.HistoryOffset = view.HistoryOffset
		target.HasMoreHistory = view.HasMoreHistory
		target.ConversationWindow = view.ConversationWindow
		target.ForkedFrom = model.CloneSessionForkRef(view.ForkedFrom)
		// 内容 LRU 标志随装载复制：冷加载/恢复安装的窗口是「已加载正文」，
		// 被卸载的会话不经此路径（卸载只清正文，不动装载入口）。
		target.ContentUnloaded = view.ContentUnloaded
		target.SetDurableCount(durableConversationCount(target.Conversation))
		target.ResetStreamBuffer()
	})
	c.mirrorActiveViewLocked(sessionID, unit.View)
}

// SetSessionChatLockedFor 写指定会话的聊天运行态投影（调用方持有
// Core.ViewMu；活跃会话同步镜像 Snapshot.Chat）。
func (c *Coordinator) SetSessionChatLockedFor(sessionID string, chat model.ChatState) {
	view := c.sessionViewLocked(sessionID)
	view.Mutate(func(v *session.View) { v.Chat = chat })
	if sessionID == c.Snapshot.Session.ID {
		c.Snapshot.Chat = chat
	}
}

// SetReadFilesFor 写指定会话的 read 文件引用投影（调用方持有 Core.ViewMu）。
func (c *Coordinator) SetReadFilesFor(sessionID string, readFiles []model.ReadFileRef) {
	view := c.sessionViewLocked(sessionID)
	view.Mutate(func(v *session.View) {
		v.ReadFiles = copySliceReuse(v.ReadFiles, readFiles)
	})
	if sessionID == c.Snapshot.Session.ID {
		c.Snapshot.ReadFiles = copySliceReuse(c.Snapshot.ReadFiles, readFiles)
	}
}

// SetReviewRequestForLocked 把一次「请 GUI 打开这些待审阅文件」的批处理请求写进
// **指定会话**的可见投影（会话作用域的可重放状态；活跃会话同步镜像
// Snapshot.ReviewRequest）。调用方持有 Core.ViewMu。
//
// 为什么写在会话 view 而不是全局快照字段：请求的归属是会话（谁请你看、看的是哪个
// 会话的工作区），把它放全局就等于"切会话还看得见上一个会话的请求"。落进 view 之后
// 「会话切换清帧态」是**结构性的**，不需要任何清理代码。
func (c *Coordinator) SetReviewRequestForLocked(sessionID string, request *dto.ReviewRequest) {
	view := c.sessionViewLocked(sessionID)
	view.Mutate(func(v *session.View) {
		v.ReviewRequest = dto.CloneReviewRequest(request)
	})
	if sessionID == c.Snapshot.Session.ID {
		c.Snapshot.ReviewRequest = dto.CloneReviewRequest(request)
	}
}

// ClearReviewRequestForLocked 清空指定会话的待审阅请求（工作区切换/解绑时用：
// 清单里是工作区相对路径，换根之后不再指向"同一份文件"）。调用方持有 Core.ViewMu。
func (c *Coordinator) ClearReviewRequestForLocked(sessionID string) {
	c.SetReviewRequestForLocked(sessionID, nil)
}

// ReviewRequestForLocked 读指定会话的待审阅请求拷贝（调用方持有 Core.ViewMu）。
func (c *Coordinator) ReviewRequestForLocked(sessionID string) *dto.ReviewRequest {
	view := c.sessionViewLocked(sessionID)
	if view == nil {
		return nil
	}
	var request *dto.ReviewRequest
	view.Read(func(v *session.View) { request = dto.CloneReviewRequest(v.ReviewRequest) })
	return request
}

// copySliceReuse 将 src 拷贝进 dst，在容量足够且未严重冗余时复用 dst 的底层数组，
// 避免每次镜像活跃视图都分配整份 Conversation / ReadFiles 切片；缩容时清零尾部
// 槽位防指针滞留，过度冗余时释放旧数组。dst 与 src 始终保持独立底层数组，确保
// Core.ViewMu 下的快照读与 View.mu 下的后台增量写零数据竞争。
func copySliceReuse[T any](dst, src []T) []T {
	if len(src) == 0 {
		if len(dst) > 0 {
			clear(dst)
		}
		return nil
	}
	if cap(dst) < len(src) {
		newCap := cap(dst) * 2
		if newCap < len(src) {
			newCap = len(src)
		}
		dst = make([]T, len(src), newCap)
	} else if cap(dst) > 64 && cap(dst) > len(src)*4 {
		dst = make([]T, len(src))
	} else {
		oldLen := len(dst)
		dst = dst[:len(src)]
		if oldLen > len(src) {
			clear(dst[len(src):oldLen])
		}
	}
	copy(dst, src)
	return dst
}

// mirrorActiveViewLocked 把指定会话的 scope 镜像到 Snapshot（仅当目标为
// 当前活跃会话；调用方持有 Core.ViewMu）。
func (c *Coordinator) mirrorActiveViewLocked(sessionID string, view *session.View) {
	if sessionID != c.Snapshot.Session.ID {
		return
	}
	view.Read(func(v *session.View) {
		c.Snapshot.Conversation = copySliceReuse(c.Snapshot.Conversation, v.Conversation)
		c.Snapshot.ReadFiles = copySliceReuse(c.Snapshot.ReadFiles, v.ReadFiles)
		c.Snapshot.ReviewRequest = dto.CloneReviewRequest(v.ReviewRequest)
		c.Snapshot.TotalMessages = v.TotalMessages
		c.Snapshot.HistoryOffset = v.HistoryOffset
		c.Snapshot.HasMoreHistory = v.HasMoreHistory
		c.Snapshot.ConversationWindow = v.ConversationWindow
		c.Snapshot.Session.ForkedFrom = model.CloneSessionForkRef(v.ForkedFrom)
	})
}

// MirrorActiveViewLocked 把当前活跃会话 scope 镜像到 Snapshot（切换/恢复
// 后调用；调用方持有 Core.ViewMu）。
func (c *Coordinator) MirrorActiveViewLocked() {
	view := c.sessionViewLocked(c.Snapshot.Session.ID)
	c.mirrorActiveViewLocked(c.Snapshot.Session.ID, view)
}

// MirrorActiveMessageContentLocked 在流式增量热路径下原地同步单条可见消息正文
// 到权威快照（调用方持有 Core.ViewMu），避免每个 token 都整切片复制 Conversation、
// ReadFiles 与附属结构；未命中时安全退回整份 MirrorActiveViewLocked。
func (c *Coordinator) MirrorActiveMessageContentLocked(sessionID, messageID, content string) {
	if sessionID != c.Snapshot.Session.ID {
		return
	}
	if messageID != "" {
		for index := len(c.Snapshot.Conversation) - 1; index >= 0; index-- {
			if c.Snapshot.Conversation[index].ID == messageID {
				c.Snapshot.Conversation[index].Content = content
				return
			}
		}
	}
	c.MirrorActiveViewLocked()
}

// AdvanceMessageSeqForLocked 按既有消息 ID 推进**指定会话**的消息派号
// （会话恢复路径：重新装载后，后续新消息不得复用该会话已有的 ID）。
func (c *Coordinator) AdvanceMessageSeqForLocked(sessionID string, messages []model.Message) {
	current := c.messageSeq[sessionID]
	for _, message := range messages {
		if !strings.HasPrefix(message.ID, "message-") {
			continue
		}
		sequence, err := strconv.ParseUint(strings.TrimPrefix(message.ID, "message-"), 10, 64)
		if err == nil && sequence > current {
			current = sequence
		}
	}
	c.messageSeq[sessionID] = current
}

// NextMessageSeqForLocked 返回指定会话的下一条消息序号并推进（分页加载 ID
// 分配用）。
func (c *Coordinator) NextMessageSeqForLocked(sessionID string) uint64 {
	c.messageSeq[sessionID]++
	return c.messageSeq[sessionID]
}

// viewWindowTailAligned 报告可见窗口是否贴尾（窗口末尾即 durable 末尾）。
// 贴尾 = 跟随最新；不贴尾 = 用户正回看更早历史（分页把窗口锚定在
// HistoryOffset），此时任何新消息都不得把窗口拽回尾部。
func viewWindowTailAligned(view *session.View) bool {
	if count, ok := view.CachedDurableCount(); ok {
		return view.HistoryOffset+count >= view.TotalMessages
	}
	return view.HistoryOffset+durableConversationCount(view.Conversation) >= view.TotalMessages
}

// SessionViewBrowsingHistoryLocked 报告指定会话是否处于「回看更早历史」状态
// （调用方持有 Core.ViewMu）。可见窗口不贴尾即浏览态：流式增量、推理挂接等
// 「写最新一条消息」的路径必须跳过——此时窗口里最后一条不是本轮消息，写它
// 会把增量挂到旧消息上（内容串写）。
func (c *Coordinator) SessionViewBrowsingHistoryLocked(sessionID string) bool {
	browsing := false
	c.SessionViewReadLocked(sessionID, func(view *session.View) {
		browsing = !viewWindowTailAligned(view)
	})
	return browsing
}

// IsToolMessage reports whether a projected message represents a tool turn
// (tool call, tool result, or tool-only message without dialogue text).
//
// 兼容转发：唯一实现在 `contract/protocol.IsToolTurnMessage`。判据下沉到契约层
// 是因为 GUI 的窗口事实（driverWindowFacts）也要按同一口径数可见消息，而前端
// 不许 import application 包（e2e TestFrontendDirectImportsStayInsideFacade）。
// 本包刻意**不再持有第二份实现**：同一判据出现两处就是缺陷（AGENTS.md §8）。
func IsToolMessage(message model.Message) bool {
	return model.IsToolTurnMessage(message)
}

// IsDialogueMessage reports whether a message counts as a dialogue turn in
// conversation window accounting (user and assistant dialogue turns, excluding
// system bootstrap rows and tool turns).
//
// 兼容转发：唯一实现在 `contract/protocol.IsDialogueMessage`。
func IsDialogueMessage(message model.Message) bool {
	return model.IsDialogueMessage(message)
}

// NonSystemRows returns all non-system rows in order.
func NonSystemRows(messages []model.Message) []model.Message {
	rows := make([]model.Message, 0, len(messages))
	for _, message := range messages {
		if message.Role == "system" {
			continue
		}
		rows = append(rows, message)
	}
	return rows
}

// DurableConversationCount 返回参与历史游标的对话消息数（system 引导消息
// 与 tool/tool_result 工具消息不占对话窗口与游标计数）。
//
// 兼容转发：唯一实现在 `contract/protocol.DurableConversationCount`（2026-12-10
// 下沉）。本包装件仍在，只是为了让既有调用方（assembly / conversation / session）
// 不必同批改 import；判据本身只有一份。
func DurableConversationCount(messages []model.Message) int {
	return model.DurableConversationCount(messages)
}

// endBrowsingForNewTurn 结束回看：把可见窗口原地重置为「以即将追加的新消息为尾」。
// 清空窗口内容、把起点推到当前总数（与内容 LRU 卸载后的重置同一形状：窗口贴着
// 总数，内容由随后的 append 逐条落回）。更早的历史仍可经 `LoadMoreHistory` 冷读
// 翻回，因此不谎报「没有更早历史」。
//
// 调用方持有会话视图写锁（`View.Mutate` 内）。
func endBrowsingForNewTurn(view *session.View) {
	view.Conversation = nil
	view.HistoryOffset = view.TotalMessages
	view.HasMoreHistory = view.TotalMessages > 0
	view.SetDurableCount(0)
	view.ResetStreamBuffer()
}

func (c *Coordinator) boundViewTailLocked(view *session.View) {
	window := c.limits().HistoryWindow
	if window <= 0 {
		window = 1
	}
	view.ConversationWindow = window
	// 注意：不能原地压缩 view.Conversation——AppendMessage 返回元素指针（调用方
	// 可能在解锁后解引用/改写），复用底层数组会让先前返回的指针指向被搬移/清零
	// 的槽位。只优化窗口判定与分配容量。
	view.Conversation = BoundConversationTail(view.Conversation, window)
	visible := durableConversationCount(view.Conversation)
	view.SetDurableCount(visible)
	view.HistoryOffset = view.TotalMessages - visible
	if view.HistoryOffset < 0 {
		view.HistoryOffset = 0
	}
	view.HasMoreHistory = view.HistoryOffset > 0
}

func durableConversationCount(messages []model.Message) int {
	return DurableConversationCount(messages)
}

// conversationTailCutoffs 计算尾部窗口的两个保留阈值：下标 >= 阈值的元素保留。
// 与旧的逐元素 bool 判定表等价：
//   - 非 system 行：从尾部倒数，保留直到第 window 条对话消息（含）为止的连续后缀
//     （该对话轮次内部/之间的工具行都落在后缀内）；
//   - system 行独立计数，只保留最后 window 条。
//
// kept 为两类保留数之和，供调用方一次性分配精确容量。
func conversationTailCutoffs(messages []model.Message, window int) (nonSystemCut, systemCut, kept int) {
	nonSystemCut, systemCut = len(messages), len(messages)
	dialogue, system := 0, 0
	for index := len(messages) - 1; index >= 0; index-- {
		message := messages[index]
		if message.Role == "system" {
			if system < window {
				systemCut = index
				system++
				kept++
			}
			continue
		}
		if dialogue < window {
			nonSystemCut = index
			kept++
			if IsDialogueMessage(message) {
				dialogue++
			}
		}
	}
	return nonSystemCut, systemCut, kept
}

func keepConversationRow(message model.Message, index, nonSystemCut, systemCut int) bool {
	if message.Role == "system" {
		return index >= systemCut
	}
	return index >= nonSystemCut
}

// BoundConversationTail 保留尾部窗口：仅将对话消息（非 system、非工具行）计入
// window 上限，并完整保留这些对话轮次内部/之间的所有工具消息；system 行独立
// 计入上限。返回独立切片，调用方修改不会影响入参。
func BoundConversationTail(messages []model.Message, window int) []model.Message {
	if window <= 0 {
		return nil
	}
	nonSystemCut, systemCut, kept := conversationTailCutoffs(messages, window)
	bounded := make([]model.Message, 0, kept)
	for index, message := range messages {
		if keepConversationRow(message, index, nonSystemCut, systemCut) {
			bounded = append(bounded, message)
		}
	}
	return bounded
}

// BoundConversationHead 保留头部窗口：仅将对话消息计入 window 上限，并保留
// 已保留对话轮次随行的工具消息；system 行独立计入上限。
func BoundConversationHead(messages []model.Message, window int) []model.Message {
	if window <= 0 {
		return nil
	}
	bounded := make([]model.Message, 0, len(messages))
	dialogue, system := 0, 0
	nonSystemDone := false
	for _, message := range messages {
		if message.Role == "system" {
			if system < window {
				bounded = append(bounded, message)
				system++
			}
			continue
		}
		if nonSystemDone {
			continue
		}
		if IsDialogueMessage(message) {
			if dialogue >= window {
				nonSystemDone = true
				continue
			}
			dialogue++
		}
		bounded = append(bounded, message)
	}
	return bounded
}

// TaskScope 是「读哪个会话的任务注册表」的唯一判据（看板读面与打点块同源）：
// 空 scope 与视图会话都读活跃注册表（返回 ""），其它会话读各自的 scope。
func TaskScope(sessionID, viewSessionID string) string {
	if sessionID == "" || sessionID == viewSessionID {
		return ""
	}
	return sessionID
}

// BumpLocked 递增快照修订号。
func (c *Coordinator) BumpLocked() uint64 {
	c.Snapshot.Revision++
	return c.Snapshot.Revision
}

// AddNotice 追加一条系统通知并发布事件。
func (c *Coordinator) AddNotice(notice string) {
	if strings.TrimSpace(notice) == "" {
		return
	}
	c.ViewMu.Lock()
	message := *c.AppendMessageLocked("system", notice, nil)
	revision := c.BumpLocked()
	sessionID := c.Snapshot.Session.ID
	c.ViewMu.Unlock()
	// 探测+回退判据唯一实现在 event.PublishWithSession（原本地断言已收敛）。
	event.PublishWithSession(c.Events, event.EventMessageAdded, revision, "", sessionID, message)
}

// ResetConversation 清空可见会话并注入 CLI 标识与通知。
func (c *Coordinator) ResetConversation(notice string) {
	modelName := c.Deps.Runtime.Model()
	c.ViewMu.Lock()
	c.Snapshot.Conversation = nil
	c.AppendMessageLocked("system", fmt.Sprintf("Seele CLI — %s", modelName), nil)
	if notice != "" {
		c.AppendMessageLocked("system", notice, nil)
	}
	revision := c.BumpLocked()
	sessionID := c.Snapshot.Session.ID
	c.ViewMu.Unlock()
	// 探测+回退判据唯一实现在 event.PublishWithSession（原本地断言已收敛）。
	event.PublishWithSession(c.Events, event.EventSnapshotChanged, revision, "", sessionID, nil)
}
