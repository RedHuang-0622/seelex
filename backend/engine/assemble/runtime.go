// Package seelebridge adapts Seele framework primitives to stable Seelex APIs.
package assemble

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RedHuang-0622/Seele/accountpool"
	"github.com/RedHuang-0622/Seele/agent"
	frameworkevent "github.com/RedHuang-0622/Seele/event"
	"github.com/RedHuang-0622/Seele/jobs"
	"github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/Seele/telemetry"
	"github.com/RedHuang-0622/Seele/types"
	frameworknode "github.com/RedHuang-0622/Seele/workplan/core/node"

	"github.com/RedHuang-0622/seelex/backend/engine/account"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	"github.com/RedHuang-0622/seelex/backend/engine/mcp"
	"github.com/RedHuang-0622/seelex/backend/engine/mcp/mcpstack"
	"github.com/RedHuang-0622/seelex/backend/engine/obs"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin/visibility"
	"github.com/RedHuang-0622/seelex/backend/engine/schedule"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	"github.com/RedHuang-0622/seelex/backend/limit/gate"
	subagentsession "github.com/RedHuang-0622/seelex/backend/multiagent/subagent"
	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/backend/tool/fork"
	"github.com/RedHuang-0622/seelex/backend/tool/io/fs"
	toolmedia "github.com/RedHuang-0622/seelex/backend/tool/io/media"
	seenode "github.com/RedHuang-0622/seelex/backend/tool/node"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/backend/tool/task"
	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/docker"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
	context_runtime "github.com/RedHuang-0622/seelex/kernel/context"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/kernel/task"
	storeproject "github.com/RedHuang-0622/seelex/store/project"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

type RuntimeConfig struct {
	MaxReplanProviderRequests int
	MaxConcurrentReplans      int
	MaxReplansPerWindow       int
	ReplanWindow              time.Duration
	PlanDecisionTimeout       time.Duration
	AccountsPath              string // LLM 账号配置路径
	StorePath                 string // 会话存储目录（空 = 不持久化）
	// UnboundSandboxRoot 是未绑定会话的 bash 回退沙箱根（数据根旁，如
	// <dataRoot>/sandbox）。空 = 未绑定会话维持 fail-closed（旧行为）。
	// 2026-11-14 用户裁决：权限允许即可执行，未绑定项目时回退到会话级沙箱。
	UnboundSandboxRoot string
	// ScheduledTasksPath 是定时任务定义的**全局** JSONL 路径（空 = 不持久化：
	// 任务只活在进程内）。它是进程级通道，与项目/会话存储刻意分开。
	ScheduledTasksPath  string
	ToolCallTimeout     time.Duration // 工具调用超时
	ApprovalTimeout     time.Duration // 审批等待超时
	HeartbeatInterval   time.Duration // workplan 心跳间隔
	HubStartupDelay     time.Duration // Hub 启动等待时间
	SubagentMailboxSize int           // 子代理 merge-back 有界邮箱容量
	// SubagentLiveWindow 是 node 第一视角实时回放窗口上限（超出丢最旧）。
	// 0 → 默认 512（subagentLiveHistoryCap）；<50 → 50（窗口至少要装得下一页）。
	SubagentLiveWindow int                    // 实时回放窗口上限（见 runtime_live.go 的读法）
	WindowConfig       seelexctx.WindowConfig // 滑动窗口配置段（seele.yaml；零值 = 默认，plan.md §3.7.3）
	Limits             limit.Limits           // 运行时上限（seele.yaml limits 段；零值 = 默认）
	// AccountWindows 是**按账号**覆盖的上下文窗口（token；键 = 账号名）。它来自宿主
	// 的界面覆盖层（数据根 runtime-limits.json，落点与读写见 backend/limit/overlay/README.md）——界面
	// 「设置 → 账号」改的就是它。优先级：账号级覆盖 > Limits.ContextWindow（seelex.yaml
	// 的全局值）> 账号档自报值；空/0 = 该账号没被单独设过。
	AccountWindows map[string]int

	// ChildSessions / ChildMilestones 是下级会话作业端口的**可选装配输入**
	// （B6-2）：端口是 backend/tool/registry 的消费者定义接口，实现由组合根
	// （boot/sessiondapp 的 hub 适配器 / boot/dotsessiondapp 的账本适配器）注入。
	// nil = 本角色不管理下级会话；本层不构造实现、不落盘。
	ChildSessions   toolreg.ChildSessions
	ChildMilestones toolreg.Milestones
	// RegisterChildSessionTools 是角色装配表的一格：true 时注册 session_spawn /
	// job_send。角色差异只出现在装配表与调用点，本层不读角色名。
	RegisterChildSessionTools bool
}
type Runtime struct {
	registry  *toolreg.RegistryState
	pool      *accountpool.P2CPool[agent.Completer]
	completer agent.Completer
	streamer  agent.StreamCompleter
	// media 是媒体域（会话媒体落盘 + 待随图队列），实现见
	// backend/tool/io/media；本结构只持有它并由拓扑序决定包装位置。
	media *toolmedia.SessionMedia
	agt   *agent.Agent

	// 会话槽化（决策契约 §决策契约 1/2）：每个逻辑会话一个独立 bundle
	// （Session + 锁 + 绑定状态），runtime 生成与生命周期会话粒度且不
	// 传播；fork 子会话走「新建 bundle + 数据面拷贝」。bundlesMu 只保护
	// 注册表与 activeSessionID；bundle 内部 mu 保护单会话状态。单飞门控
	// 期间 application 层保证同一时刻只有一个运行中会话，activeSessionID
	// 提供“当前会话”向后兼容语义。
	bundles         map[string]*sessionBundle
	bundlesMu       sync.RWMutex
	activeSessionID string
	// 跨会话共享装配：存储路由、轮次归档器与项目知识提供者。
	historyRouterMu sync.RWMutex
	historyRouter   *durableHistoryRouter
	turnArchiverMu  sync.RWMutex
	turnArchiver    seelexctx.TurnArchiver
	projectMu       sync.RWMutex
	project         func() *storeproject.ProjectRecord
	// contextEpochMu 保护会话冻结的 memory epoch 字节。memory 选择只在压缩
	// 纪元滚动/首次装配发生一次，之后 assembler 只重放同一份正文。
	contextEpochMu   sync.RWMutex
	memoryEpochBySID map[string]frozenMemory
	toolCatalogBySID map[string][]Tool
	toolEpochBySID   map[string]uint64
	frozenToolsBySID map[string][]types.Tool

	// allToolsCache 缓存 AllTools / summarizeTools 的结果，按 toolCatalogVersion
	// 在工具注册表发生变更时精确失效，避免高频快照路径（如 TeamworkBoardSnapshot ->
	// assemblyViews）每次重跑 Registry.Snapshot 深拷贝 + json.Marshal + tokens.Count。
	toolCatalogVersion atomic.Uint64
	allToolsCacheMu    sync.RWMutex
	allToolsCacheVer   uint64
	allToolsCacheReady bool
	allToolsCache      []Tool

	// 遥测（slice 8）：内存追踪器 + 生命周期钩子。会话级 llm/tool
	// intent-effect 事件经 hook 写入 tracer；GUI/TUI 的 trace 视图经
	// tracer.Query 读取（enginePort.TraceText / TokenCount）。
	tracer *telemetry.MemoryTracer
	hook   telemetry.Hook
	// summaryLog 是 B 类（llm/tool 意图-效果）脱敏摘要的统一日志：
	// 内存 append-only + 经 SetEventPersister 与 A 类事实同库持久化
	// （events_unified.go；形态见 06-unified-event-store-decision.md）。
	summaryLog *SummaryLog

	// servedRoute 是每会话最近一次请求的**实际承接路由注册表**（P21-3 下沉到
	// `backend/engine/account.ServedRouteRegistry`；streamingAccount-
	// Completer 的观察者覆盖写入；request/failover 事实都算数——最终承接账号
	// 覆盖前面的尝试）。application 在回合收尾经 RuntimePort.TakeServedRoute
	// 取走（读即清）并回填 assistant 消息真相源。主链路（NodeID 空）才记录。
	servedRoute *account.ServedRouteRegistry

	model string
	// startupWarnings 是启动期非致命配置警告（如 accounts.yaml 解析失败、
	// 未配置任何角色），由装配层在界面展示；不影响 Runtime 启动。
	startupWarnings []string

	// MCPStack 记录所有 MCP 调用的 trace（熔断事件 + 调用记录）。
	// AttachMCP 时自动启动熔断事件监听，无需手动装配。
	MCPStack *mcpstack.MCPStack

	mcpManager           *mcp.Manager               // MCP 服务器生命周期（mcp/ 域）
	agentFactory         frameworknode.AgentFactory // 子代理会话工厂（fork / workunit 共用）
	subagentPolicyMu     sync.RWMutex
	subagentPolicy       dto.SubagentPolicy            // 子代理执行策略默认槽（effort 档位写入）
	subagentPolicyBySID  map[string]dto.SubagentPolicy // 会话级策略槽（后台会话不继承视图会话）
	accounts             *account.Manager              // 账号路由状态（account/ 域）：选中账号/provider/限额
	visibilityPolicy     *toolreg.Policy               // 可见性策略（tools/ 域）：节点作用域 + 插件过滤
	visibilityProjection atomic.Pointer[RuntimeVisibilityProjection]
	// subagentContext 是子代理上下文 actor（装配件拆分第一步）：父证据
	// 的读-合并-写回与 merge-back 队列收进单一 goroutine（channel 命令 +
	// 串行处理），替代原来的 parentEvidenceMu / subagentOverflowMu 两把锁。
	subagentContext *subagentsession.SubagentContextActor
	// skills 是子代理 skill 目录的 actor 资源：skill.Registry 内部自锁
	// （读写即消息进出：All/Get 读、Register/Reload 写），见 skill/skill.go。
	// 装配一次性写入、运行期只读消费，与 filesystem actor 同构。
	//
	// 用 atomic.Pointer 而不是裸字段：它有两个读面——子代理的 skill 块（经
	// SetSkillRegistry → node.SetSkills）与**员工回合的技能目录**（按会话装配的
	// 集合，每轮现算）。两者都在并发回合里读，装配点又在启动期，裸字段是数据竞争。
	skills atomic.Pointer[skill.Registry]
	// rolePrompt 是"已装配员工提示词"的读面（装配根在首次会话启动前注入）：
	// ADVISOR 回合用它取用户在 Agent Team 面板里登记的提示词；未注入或未登记
	// 时回退内置提示词。读面只读角色注册表，不建环、不改任何事实。
	rolePromptMu sync.RWMutex
	rolePrompt   func(roleName string) string
	// rolePlugins 是"角色自带的插件装配"读面（RoleSpec.Plugins，召唤路径）：与
	// rolePrompt 同构的一次注入只读面，见 runtime_role_plugins.go。
	rolePluginsMu sync.RWMutex
	rolePlugins   func(roleName string) []string
	projectScope  *security.ProjectScope
	// unboundSandboxRoot 是未绑定会话的 bash 回退沙箱根（数据根旁）；空 =
	// fail-closed（2026-11-14 用户裁决：权限允许即可执行，未绑定项目回退沙箱）。
	unboundSandboxRoot string
	filesystem         fs.FileSystem // 文件系统 actor（写路径分片串行化，filesystem_actor.go）
	// sandboxRunner 是**进程沙箱执行面**（backend/limit/sandbox.Manager 的消费方
	// 端口，2026-11-20 沙箱改造）：进程类工具（bash/bash_bg）的执行必经它——
	// 旧 CommandSandbox 端口（装配后无人调用）已退役。
	sandboxRunner toolreg.SandboxRunner
	dockerProbe   docker.Prober             // docker 守护进程探测/启动（零值 → 真实实现；测试注入）
	node          *seenode.Coordinator      // 节点协调器（node/ 域）：会话注册/fork 树/task 打点/plan 阶段/Blocks
	worktreeMgr   *worktree.WorktreeManager // 子代理 worktree 生命周期组件（worktree/ 域）
	// subagentWorktree 是 config/seele.yaml 的 subagents.worktree 段（启动期注入、运行期只读）：
	// enabled=false 时派发入参出现 worktree 一律显式拒绝（E_WORKTREE_NOT_PERMITTED），
	// enabled=true 时按该段真建 worktree 并把子进程 cwd 绑进去。
	subagentWorktree SubagentWorktreeSetting
	forkTool         *fork.Tool // subagents_dispatch 执行编排（fork/ 域）
	forkMu           sync.Mutex
	forkActive       map[string]int // 会话 → 进行中的 fork 数（ForkBegin/ForkEnd 维护）
	agentProfilesMu  sync.RWMutex
	agentProfiles    ProfileResolver       // Agent Profile 窄解析端口（*agentprofile.Registry 结构满足）
	dispatchPort     contract.DispatchPort // M2 统一派发端口（workstream.Dispatcher）
	mainAgentOverlay string                // agents/main-agent/agent.md 主代理 overlay 提示词
	tasks            *task.TaskRegistry    // task 注册表 actor（task/；todolist 融合为 kind=todo 的 task）
	scheduler        *schedule.State       // 定时周期任务 actor（scheduler/ 域）
	toolEvents       *subagentsession.ToolEventState
	// live 是**子代理第一视角实时流分发器**（P21-2「域方法随类型走」下沉到
	// `backend/multiagent/subagent` 的 `LiveDispatcher`）：状态、广播循环、事件源接线与
	// 分页读法都在域包，本层只持有句柄并做一行薄转发。
	live *subagentsession.LiveDispatcher
	// subagentLiveWindow 是实时回放窗口上限的**配置值**（RuntimeConfig.SubagentLiveWindow）：
	// 读法与写入点都经 subagentLiveWindowSize() 归一化（0 → 默认 512），因此零值 Runtime
	// （测试直接构造）也拿到默认窗口，不会把窗口剪成 0。
	subagentLiveWindow int

	// 子代理会话注册表组件（actor：channel 命令 + 单 goroutine，subagent_sessions.go）。
	// 运行中读子会话 History（子代理 actor 独立锁，安全）；结束后保留快照；
	// node:<nodeID>: 前缀工具结果归档器由组件托管，运行中/结束后均可读回。
	subagentSessions *subagentsession.SubagentSessions
	// subagentSessionFactory 是**子代理独立会话的工厂**（P21-5 下沉到
	// `backend/multiagent/subagent.SessionFactory`）：组件模板由本层装配后经函数值端口注入，
	// 域包只管本次会话专属的四格；本层只持有句柄并做一行薄转发。
	subagentSessionFactory *subagentsession.SessionFactory
	// requestLog 是 LLM 请求记录中间件（SEELEX_REQUEST_LOG 门控；nil =
	// 关闭）。包装 Completer/StreamCompleter，把每次真实请求的顺序与内容
	// 指纹落 JSONL，供 headless 冒烟做「请求顺序 ↔ 存储内容」匹配。
	requestLog *obs.RequestLogger
	// subagentTree 是 fork 子代理树注册表（内存态，不落盘）：fork 创建子代理
	// 时记录 parent/child 链与节点状态/goal/会话摘要，GUI 树视图经
	// Runtime.SubAgentTree() 读取（subagent_tree.go）。
	subagentTree    *subagentsession.SubagentTree
	toolCallTimeout time.Duration
	bashObserverMu  sync.RWMutex
	bashObserver    toolreg.BashDiagnosticObserver
	// jobObserver 是作业生命周期观察者（wi-p4-busy-durable）：装配层把它接到宿主
	// 上报口（job.started / job.finished）。scopedTools 还没建时先存这里，
	// registerProjectScopedTools 建表时再挂上去（否则观察口会静默丢掉）。
	jobObserverMu       sync.RWMutex
	jobObserver         func(toolreg.JobEvent)
	planDecisionTimeout time.Duration
	approvalTimeout     time.Duration
	heartbeatInterval   time.Duration
	limits              limit.Limits // seele.yaml limits 段（含默认；seelebridge 消费点读取）
	// 每账号上下文窗口覆盖（界面设置面）。P21-8：状态与判据在账号域
	// （account.WindowOverlay），本层只持句柄、只做薄转发。
	accountWindows   *account.WindowOverlay
	scopedToolsReady bool
	scopedTools      *toolreg.Router // 后台命令执行域（会话销毁即杀的入口）
	// childSessions / childMilestones 是下级会话作业端口的实现（B6-2）：
	// 端口由 backend/tool/registry 定义，实现由装配处（boot/sessiondapp / dotsessiondapp）
	// 注入。nil = 本角色不管理下级会话。
	childSessions   toolreg.ChildSessions
	childMilestones toolreg.Milestones
	// registerChildSessionTools 是角色装配表的一格（boot/shared）：内核只读这个
	// 布尔，不读角色名（AGENTS.md §8.5）。与端口分开是因为"装不装工具面"与
	// "端口在不在"在 dot 管家与 subsession 上取值不同。
	registerChildSessionTools bool
	lifecycle                 []func()  // 生命周期登记（NewRuntime 装配序；Shutdown 逆序）
	shutdownOnce              sync.Once // Shutdown 幂等守卫：并发/重复调用只执行一次（lifecycle 各实现不保证并发安全）

	plugins *visibility.Manager // 插件可见性配置（plugin/ 域）
	// pluginCapabilities is a safe, read-only projection provider injected by
	// the composition root. It must expose names/descriptions/skills/MCP
	// identity only, never prompt bodies, commands, env, URLs, or local paths.
	pluginCapabilitiesMu sync.RWMutex
	pluginCapabilities   func(names []string) []dto.PluginCapabilityView

	permission *toolreg.PermissionGate

	// 角色回合执行面（runtime_role_turn.go）：角色会话 → 引擎槽。与主会话 bundles
	// 分离——角色回合是派生的、可丢弃的执行面，不该进活跃会话/持久化路由。
	roleTurnsMu sync.Mutex
	roleTurns   *roleTurnState
	// roleToolObserver 是**员工回合**里工具活动的观察者（`SubagentToolCallback` 的
	// 对称面）：子代理的工具调用经 `session.ToolEventState` 中间件投影成实时事件，
	// 员工回合此前没有任何出口——本字段补上那一格。装配期经 SetRoleToolCallback
	// 写入一次，回合内只读；nil = 没人订阅（零成本 no-op）。
	roleToolMu       sync.Mutex
	roleToolObserver func(dto.RoleToolActivity)
	// roleTurnEndObserver 是员工回合**收口**的观察者（阶梯提交的收口点）：一轮跑完
	// 时通知一次，application 侧据此把该角色会话的工具记录暂存一次性提交给主会话
	// 累计。nil = 没人订阅（零成本 no-op）。
	roleTurnEndMu       sync.Mutex
	roleTurnEndObserver func(mainSessionID, roleSessionID string)
	// subagentOwners 是"子代理节点 → 归属主会话"的本进程登记表（注册时写、注销时删）：
	// 工具读数的归属键在一次 map 读里拿到，工具热路径因此不必每个事件都排 actor 往返
	// （权威登记仍在 subagentSessions：注册时随执行 ctx 绑定）。
	subagentOwnerMu sync.RWMutex
	subagentOwners  map[string]string

	// teamwork 编排面（runtime_teamwork.go）：leader 的硬编排工具（team_*）与
	// jobs 作业面。backend 由组合根注入（PlanStore + KeyFor）；未注入 = **不注册**
	// 这族工具（有就有、没有就是没装配，而不是注册一堆永远报错的空壳）。
	teamworkMu      sync.Mutex
	teamworkBackend *TeamworkBackend
	teamworkJobs    jobs.Manager
	teamworkCoords  map[dto.SessionKey]*teamwork.Coordinator
	// teamworkJobSignals / teamworkJobEvents 是 teammate 作业信号口的一次扇出与
	// application 侧那条订阅（见 teamwork_job_signals.go）：上游 jobs.Manager.Events()
	// 是单接收者通道，而"事件投影"与"终态触发回合"两个读侧动作都要跟着它走。
	teamworkJobSignals *teamworkJobSignals
	teamworkJobEvents  <-chan struct{}
	// teamworkBoardCache 是「计划 + 审计」的按会话缓存（见 runtime_teamwork_board.go）：
	// 会话快照是高频采集路径，不允许每次都做 O(events) 的文件读；team_* 工具成功
	// 返回后失效（作业行不进缓存——jobs.Manager.Snapshot 是内存读，随取随新）。
	teamworkBoardCache map[dto.SessionKey]teamworkBoardSnapshotCache
	// teamworkBoardEvents 是「团队看板事实变了」的**唤醒信号口**（缓冲 1，合并投递）。
	//
	// 它补的是"缓存失效 ≠ 前端看得见"这一格：失效点（invalidateTeamworkBoard）只
	// 丢掉进程内的文件读缓存，而**运行时投影的重算**是 application 侧显式动作
	// （viewstate.CollectRuntimeProjection 才把 board 填进 Runtime.TeamworkBoard）。
	// 少了这条信号，team_* 与 teammate 尾插（settle → review）之后看板要等下一次
	// 回合边界才重算，界面就停在"里程碑在、工作项空/还 running"的旧帧上。
	// 未装配 teamwork 时无人读它，缓冲 1 满即丢（写路径永不阻塞）。
	teamworkBoardEvents chan struct{}

	// subsessionSpawner 是**起子进程端口**（`workunit.SubsessionSpawner`，见
	// runtime_subsession_spawner.go）：nil = 未装配 = 派活仍在父进程内跑（既有行为
	// 一字不改）。
	//
	// 实现属于装配层（boot：可执行文件路径 / `--spec` 临时文件 / 递归深度环境变量 /
	// `host.subsession.spawned|exited` 上报）。本层只持句柄、只决定"要不要委派"——
	// 本层若 import boot，依赖方向就反了（引擎 → 组合根）。
	subsessionSpawnerMu sync.RWMutex
	subsessionSpawner   workunit.SubsessionSpawner

	// subagentJobIDs 把子代理作业句柄映射回**它派的是哪个 subagent**（句柄→id）。
	//
	// 为什么需要这张表：销项钩子（`toolreg.Router.SetJobRetireHook`）只拿得到句柄与标题，
	// 而节点记录回收要的是 id（存储键就是它）。从标题里解析 id 是脆的（id 与 goal 都
	// 允许含 `:`），所以在登记那一刻把两者钉死。
	subagentJobMu  sync.Mutex
	subagentJobIDs map[string]string

	// 上下文控制接线（seelebridge/context_components.go）：
	// 窗口策略（RuntimeConfig.WindowConfig 构造）、会话上下文存储与
	// ProjectKnowledge 提供者为可选注入（会话恢复流程就绪后 Attach）。
	windowMu sync.RWMutex
	window   seelexctx.WindowPolicy
	// 节点会话记录持久化（用户约定：<mainSessionID>-<subSessionID>.json，
	// 见 storeworkunit.Record）；Router 就绪后 AttachSubSessionStore 注入。
	// 写走 `unitRecordWriter`（责任链：子代理那一环写身份 → 末端落盘），teammate 那一层
	// 在同一条链上再加一环；读与删除仍走 `nodeSessionStore`。
	nodeSessionStore *storeworkunit.SessionStore
	// unitRecordWriter 是本进程会话记录的**写入链**（子代理那一环已装好）；未装配 = nil。
	unitRecordWriter *storeworkunit.Writer
	// subagentResume 保存中断子代理恢复期的状态：节点 → system 恢复说明
	// （仅该节点的下一次装配读取）与父侧历史补齐钩子。见
	// runtime_subagent_resume.go。
	subagentResume subagentResumeState
	// teamResume 保存 teammate 单元中断恢复期的 system 恢复说明（角色会话 →
	// 说明；只进它自己的下一次装配，读完即消）。**容器只有一份**（workunit.ResumeNotes，
	// 见 resume_notes.go）；正文也只有一份（见 workunit_team_records.go 的
	// `workunit.RecoveryNote` 接线）。
	teamResume       workunit.ResumeNotes
	eventPersisterMu sync.Mutex
	eventPersister   func(context.Context, frameworkevent.Event) error
	mediaStore       atomic.Pointer[mediaStoreState]
	lazyMCPServerMu  sync.RWMutex
	lazyMCPServers   map[string]MCPServer // 已登记未连接的 MCP 服务器（冷启动）
	// taskLedger 是 task **台账域**（跨会话工作表格读面 + 会话 scope 分区 +
	// 会话级批次）：状态与判据都在 kernel/task.Ledger，宿主是下面的
	// tasks 注册表——注册表结构上满足 LedgerHost，构造时注入（R11-task）。
	taskLedger *task_context.Ledger
	// compactionStack 是**装配层压缩推帧接收侧**（`backend/engine/context` 的
	// `CompactionStack`；P21 从 `runtime_compaction_index.go` 下沉）：状态在宿主注入的
	// 会话上下文存储上，本层只持有句柄并做一行薄转发。
	compactionStack *context_runtime.CompactionStack
	// sessionWorkspaces 是 application 通知的会话绑定 workspace（framework
	// DurableHistory 按显式键落盘用，R3 键漂移收敛）。
	sessionWorkspacesMu sync.RWMutex
	sessionWorkspaces   map[string]string
}

// MainSessionID 返回当前主会话 ID（压缩帧 SegmentID 溯源；空 = 未创建）。
func (r *Runtime) MainSessionID() string {
	if r == nil {
		return ""
	}
	r.bundlesMu.RLock()
	defer r.bundlesMu.RUnlock()
	return r.activeSessionID
}

// SetTurnArchiver 注入压缩轮次原文归档实现（application 层持久化通道）。
// 注入后窗口外压缩会把溢出轮次原文持久化，帧 Evidence 携带读回句柄，
// 模型可经 read_compressed_turn 工具读回（压缩丢失可逆）。
func (r *Runtime) SetTurnArchiver(archiver seelexctx.TurnArchiver) {
	r.turnArchiverMu.Lock()
	r.turnArchiver = archiver
	r.turnArchiverMu.Unlock()
}

// Account 账号路由摘要（域本体在 account/）。
type Account = account.Account

// Agent returns the framework object used by session assembly.
func (r *Runtime) Agent() *agent.Agent { return r.agt }

// Session 返回当前主会话（尚未创建时返回 nil）。
// 纯读：只 RLock（§2.14）——取写锁会让并发读面（CurrentSession 等）在装配/
// 切换期间无谓串行，而这里并不改动 bundle 任何字段。
func (r *Runtime) Session() *session.Session {
	if bundle := r.activeBundle(); bundle != nil {
		bundle.mu.RLock()
		defer bundle.mu.RUnlock()
		return bundle.session
	}
	return nil
}

// NewMainSession 按新装配模型（session.NewSession）构造主会话。
// 每个逻辑会话（StartSession / resume）重建一个 Session，SessionID 为空时
// 由 Seelex 生成。AttachHistoryRouter 已装配时，框架 working history 使用
// 同一 SessionID 的 DurableHistory；完整 SessionRecord 仍由 Application
// 的 Router SaveCommit 负责。
func (r *Runtime) NewMainSession(hooks *session.LoopHooks) (*session.Session, error) {
	return r.newMainSession("", hooks)
}

// NewMainSessionWithID keeps the framework Session identity aligned with the
// application session key used by resume and durable storage.
func (r *Runtime) NewMainSessionWithID(sessionID string, hooks *session.LoopHooks) (*session.Session, error) {
	return r.newMainSession(sessionID, hooks)
}

// SessionProjectID 解析会话绑定的项目 id（未绑定 = ""）。
//
// 它是 `media.Host` 的另一格：媒体归属解析要知道"这个会话属于哪个项目"。刻意
// 只暴露绑定本身（不读 Router 的活跃写作用域、不用主会话兜底），归属判定仍由
// 媒体域自己那份实现负责。
func (r *Runtime) SessionProjectID(sessionID string) string {
	return r.sessionProjectIDFor(sessionID)
}

// wrapImageAttachments 把待随图包装挂到最靠近 provider 的一层。
//
// 位置是有意的（因此留在装配文件而不是媒体域里）：它必须在 request log 包装
// **之内**（即先 log 再 wrap），这样 request log 记录下来的就是真正发出去的消息
// ——包含图片的那条；同时必须在 agent.NewWithComponents 之前，引擎按组件快照取
// Completer。包装本体由 media.SessionMedia 提供，这里只决定它挂在哪。
func (r *Runtime) wrapImageAttachments() {
	if r == nil {
		return
	}
	r.completer, r.streamer = r.media.Wrap(r.completer, r.streamer)
}

// PrepareMainSessionHistory arms the Runtime-owned DurableHistory to hand the
// application-assembled provider history to the next framework ChatStream.
// Runtime owns only this cache; it never calls back into Application.
func (r *Runtime) PrepareMainSessionHistory(sessionID string, messages []types.Message) bool {
	if r == nil {
		return false
	}
	r.bundlesMu.RLock()
	bundle := r.bundles[sessionID]
	r.bundlesMu.RUnlock()
	if bundle == nil {
		return false
	}
	return bundle.binding.prepareMainSessionHistory(sessionID, messages)
}
func (r *Runtime) newMainSession(sessionID string, hooks *session.LoopHooks) (*session.Session, error) {
	if sessionID == "" {
		sessionID = fmt.Sprintf("sess_%d", time.Now().UnixNano())
	}
	// 会话槽化：目标会话 bundle 独立持有 Session/锁/绑定（新建即登记并
	// 成为当前会话）。fork 子会话同样经此新建，不复制父 bundle。
	bundle := r.bundleFor(sessionID)
	bundle.mu.Lock()
	defer bundle.mu.Unlock()
	bundle.binding.setSessionID(sessionID)
	if r.tasks != nil {
		// 被动识别：主执行身份 = main:<mainSessionID>，task 创建默认继承并上名单。
		_ = r.tasks.SetDefaultIdentity(dto.ActorIdentity("main", sessionID))
	}
	components := session.SessionComponents{
		Agent:     r.agt,
		Context:   r.mainContextComponents(),
		Hooks:     hooks,
		Telemetry: r.hook,
		SessionID: sessionID,
		ModelName: r.model,
	}
	// 滑动窗口加载区间（D1，plan.md §9）：装配 DurableHistory 并经
	// SetTailBudget 注入窗口读尾预算——Session 每次 Chat 前 Load 只装载
	// 窗口区间（token + 轮数），窗口外由 CompactStack 摘要承接。
	// 未装配 Router 时保持框架内存 history——仅测试可用；生产装配点
	// （main.go）始终在会话创建前 AttachHistoryRouter(store)，不会走到
	// 该兜底（存储双轨只读迁移语义，见解耦方案 §02.5）。
	if history := r.newConfiguredMainHistory(sessionID); history != nil {
		components.History = history
		if mainHistory, ok := history.(mainHistoryPort); ok {
			bundle.binding.setMainHistory(mainHistory)
		}
	}
	sess, err := session.NewSession(components)
	if err != nil {
		return nil, fmt.Errorf("seelex: create main session: %w", err)
	}
	bundle.session = sess
	bundle.hooks = hooks
	return sess, nil
}

// sessionWorkspaceFor 返回按会话 workspace 的解析闭包（framework
// DurableHistory 落盘键；应用层经 SetSessionWorkspace 维护映射）。
func (r *Runtime) sessionWorkspaceFor(sessionID string) func() string {
	return func() string {
		r.sessionWorkspacesMu.RLock()
		defer r.sessionWorkspacesMu.RUnlock()
		return r.sessionWorkspaces[sessionID]
	}
}
func (r *Runtime) Shutdown() {
	if r == nil {
		return
	}
	r.shutdownOnce.Do(func() {
		r.stopLiveDispatcher()
		// 角色回合执行面是派生状态（引擎 + 内存历史）：重建即正确，收尾时释放。
		r.ReleaseRoleSessions()
		// 逆装配序统一关停（NewRuntime 登记）；幂等由本守卫保证。
		for index := len(r.lifecycle) - 1; index >= 0; index-- {
			if r.lifecycle[index] != nil {
				r.lifecycle[index]()
			}
		}
	})
}

// SetBashDiagnosticObserver installs an optional, best-effort diagnostic
// observer for the project-scoped bash tool. Events contain no command text,
// arguments, workdir, output, or account data, so a console logger can be
// enabled while investigating a stalled tool call without exposing payloads.
// Passing nil disables the observer.
func (r *Runtime) SetBashDiagnosticObserver(observer toolreg.BashDiagnosticObserver) {
	if r == nil {
		return
	}
	r.bashObserverMu.Lock()
	r.bashObserver = observer
	r.bashObserverMu.Unlock()
}
func (r *Runtime) Model() string { return r.model }

// StartupWarnings 返回启动期非致命配置警告（如 accounts.yaml 解析失败、
// 未配置任何角色；已自动退回内置兜底账号）。装配层应把警告展示给用户，
// 而不是让应用启动失败。
func (r *Runtime) StartupWarnings() []string {
	return append([]string(nil), r.startupWarnings...)
}

// Tracer 返回遥测内存追踪器（trace 视图查询源，见 seelebridge/trace.go）。
// GUI/TUI 经 enginePort 查询（TraceText/TokenCount）；生命周期事件
// （llm/tool intent-effect）由会话级 hook 写入。
func (r *Runtime) Tracer() *telemetry.MemoryTracer { return r.tracer }

// SessionTracer 返回会话过滤的 trace 查询面（M1 INV-T2：查询只含该会话
// span；数据源仍为同一 MemoryTracer，共享面不变）。
func (r *Runtime) SessionTracer() *seetelemetry.SessionTracer {
	if r == nil {
		return nil
	}
	return seetelemetry.NewSessionTracer(r.tracer)
}

// CurrentSession 返回当前主会话（会话切换重建后依然是最新实例）。
// 注意：仅在 ChatStream 之外读取（会话切换/装配）；运行中的子代理上下文
// 访问会与主会话锁死锁，父证据/回传均走无锁旁路。
func (r *Runtime) CurrentSession() *session.Session {
	return r.Session()
}

// ContextWindow returns the effective context window of the selected account
// (per-account overlay > limits.context_window > the account file's value; see
// ContextWindowFor). Overrides only affect the window used for budget judgement —
// the provider still enforces its own hard limit. It is distinct from
// MaxOutputTokens, which caps a single response.
func (r *Runtime) ContextWindow() int {
	if r == nil {
		return 0
	}
	if name := r.accounts.Selected(); name != "" {
		return r.ContextWindowFor(name)
	}
	if r.limits.ContextWindow > 0 {
		return r.limits.ContextWindow
	}
	return r.currentAccountLimits().ContextWindow
}

// MaxOutputTokens returns the configured maximum output for one model call.
func (r *Runtime) MaxOutputTokens() int { return r.currentAccountLimits().MaxOutputTokens }

// BindProjectRoot makes the supplied project the only root used by Seelex
// filesystem tools as the process default (view session).
func (r *Runtime) BindProjectRoot(rootPath string) error { return r.projectScope.Bind(rootPath) }

// BindProjectRootFor 绑定指定会话自己的工具路径根（sessionID 为空 = 进程默认）。
// 工具按执行 ctx 的会话键解析根（tools.Router.resolveNodePath），因此后台会话
// 与并行会话各用自己的项目，不再借用视图会话的根。
func (r *Runtime) BindProjectRootFor(sessionID, rootPath string) error {
	return r.projectScope.BindFor(sessionID, rootPath)
}

// UnbindProjectRootFor 清空指定会话的工具路径根（会话解绑工作区/归档时）。
func (r *Runtime) UnbindProjectRootFor(sessionID string) { r.projectScope.UnbindFor(sessionID) }

// ProjectRootForSession 是装配层给下层（worktree 管理器）的**会话根解析**：
// 先按会话，未绑定会话回落**主会话根**，两者都没有才返回空串。
//
// 为什么不是空串：空串会让"这个会话没绑根"和"这个进程没有项目"长成同一个读数，
// 下层只能靠它自己的第二级回退去猜（worktree_manager.rootFor：会话根 → 进程默认根
// → 原始会话根）。装配层把第一级补齐到主会话根，两级回退的判据仍归 worktree 包
// （这里不改它的语义，只保证喂给它的读数不是"空"）。
//
// 主会话根 = 进程默认根（`ProjectScope` 的 DefaultScopeKey，当前视图/主会话的那一格，
// 见 BindProjectRoot）；本层没有"视图会话号"以外的宿主事实，因此不另造第三套解析。
func (r *Runtime) ProjectRootForSession(sessionID string) string {
	if r == nil || r.projectScope == nil {
		return ""
	}
	if root := strings.TrimSpace(r.projectScope.RootFor(strings.TrimSpace(sessionID))); root != "" {
		return root
	}
	return strings.TrimSpace(r.projectScope.Root())
}

// PerSessionExecution 声明宿主是否具备"逐会话执行"的全部前置条件。当前
// 文件/搜索/bash 工具的项目根已按会话路由（BindProjectRootFor +
// tools.Router 的 SessionKey 解析），但 **worktree 与 PathGuard 仍读进程级
// projectScope.Root()**（子代理 worktree 由全局根创建，见 worktree_manager
// 的 Root 闭包），因此这里仍返回 false：core 继续走全局项目根绑定 + 视图 key
// 过渡锁语义（bindProjectRootIfSafe 保证后台运行中不重绑）。等 worktree/
// PathGuard 每会话根落地后再改回 true。
// PerSessionExecution 报告宿主是否具备"逐会话执行"能力：**每个会话有自己的过渡锁
// 与执行面**，一个会话在跑不再挡住另一个会话的提交/切换/恢复。
//
// 已开启（真值）：视图只有一块，所以"并行"只到执行面为止——视图归属由
// `Resume` 领全局视图序号 + `Attach` 提交段/发布段的 CAS 收敛（最后请求者获胜，
// 见 application/session/resume.go 与 attach.go）。两个问题、两套机制，互不顶替。
func (r *Runtime) PerSessionExecution() bool { return true }

// UnbindProjectRoot makes filesystem and shell tools fail closed until a
// project is selected.
func (r *Runtime) UnbindProjectRoot() { r.projectScope.Unbind() }

type runtimeBudgetProvider struct{ runtime *Runtime }

// sanitizeScopeKey 把会话键清洗成可作目录名的安全片段：仅保留字母数字与
// . _ -，其余（含路径分隔符）替换为下划线；超长截断。空键返回空串。
func sanitizeScopeKey(sessionKey string) string {
	var b []byte
	for _, r := range sessionKey {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '_', r == '-':
			b = append(b, byte(r))
		default:
			b = append(b, '_')
		}
		if len(b) > 120 {
			break
		}
	}
	return string(b)
}
