package sessiondapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/assembly"
	applicationsessionhistory "github.com/RedHuang-0622/seelex/application/session/history"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	limitapproval "github.com/RedHuang-0622/seelex/backend/limit/approval"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/host"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/kernel/event"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	promptassets "github.com/RedHuang-0622/seelex/kernel/prompt/assets"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// 本文件是"一个会话宿主"的真装配（wi-p2-host）：与 `boot.Run` 同一数据根、
// 同一套依赖（InitApplication 的 12 项），只是不做前端。
//
// 为什么单独一份而不用 boot.Run：`boot.Run` 会起前端（TUI/GUI），而宿主进程
// **没有窗口**（判据 1 就是"无窗口下跑完一个回合"）。装配顺序与 boot.Run 一致：
// runtime → skills → plugins → store → events/approval → engine → application。

// SessionAssembly 是一次宿主装配的产物：宿主要的东西 + 关机材料。
type SessionAssembly struct {
	Application *application.Service
	Engine      *host.EnginePort
	Store       *Store
	Runtime     *assemble.Runtime
	// Events is the same application event hub the Service publishes into. The
	// sessiond host forwards semantic tool/subagent/team events from it.
	Events *application.EventHub
	// Plugins / Skills 是**装配面的两个读面**（subsession 装 teammate 要用）：
	// 插件清单要按"本进程定义过"校验（未知名显式拒绝），技能目录要按装配集合
	// 渲染进提示词。它们本来就在本函数里建出来，只是此前没挂在产物上。
	Plugins *plugin.Manager
	Skills  *skill.Registry
	// Approval 是本会话的审批 broker（**同一个实例**也挂在 Application 上，
	// 由 GUI 记账占着主观察槽位）。宿主上报口用它 AddObserver 追加自己的
	// 观察面（wi-p5-approval-truth）：审批事实必须同时进 GUI 记账与 hub 记账。
	Approval *limitapproval.ApprovalBroker
	// LiveEvents is the synchronous application-event sink bound after
	// host.register.
	LiveEvents *LiveBridge
	closeStack []func()
}

// Close 按装配逆序释放（后装的先关）。
func (a *SessionAssembly) Close() {
	for i := len(a.closeStack) - 1; i >= 0; i-- {
		a.closeStack[i]()
	}
	a.closeStack = nil
}

// EngineTurnRunner 把 EnginePort 包成宿主的 TurnRunner。
//
// 事件面只上报**增量**：回合起止由宿主统一发（turn.started / terminal），
// 这样即使 TurnRunner 中途返回，时间线也不会缺"开始"或"结束"。
type EngineTurnRunner struct {
	Engine *host.EnginePort
	// Rows 是这条引擎直路的会话行投影（应用层那条回合由 TurnStoreCommit 落行，
	// 宿主这条路没有它，所以必须在这里接上——见 sessiond_rows.go 的说明）。
	Rows TurnRowWriter
	// Prepare runs the Application-owned draft materialization before the direct
	// engine path starts. Without it a sessiond-created empty record remains a
	// draft forever: workspace bindings stay view-only and the first turn writes
	// rows under a session whose status was never materialized.
	Prepare func(sessionID, input string) error
	// HostTurn is the Application-owned host turn transaction. nil keeps the
	// lightweight test fallback; production always wires it.
	HostTurn HostTurnApplication
}

// HostTurnApplication executes a host turn through the existing Application
// transaction while the actual engine stream remains host-owned.
//
// clientMsgIDs 是宿主 ctx（`WithTurnClientMsgIDs`）透传上来的提交身份：
// 缺席 = nil（Request 不带 id），不空编。
type HostTurnApplication interface {
	RunHostTurn(
		ctx context.Context,
		sessionID, turnID, input string,
		images []dto.ComposerImage,
		clientMsgIDs []string,
		stream func(context.Context, string, string, func(string)) (string, error),
	) error
}

// RunTurn 跑一个回合：确保会话引擎就位 → ChatStreamFor → 增量经 emit 上行 →
// 会话行落盘（用户这一句 + 助手这一段；失败/中断时只落用户那一行）。
func (r *EngineTurnRunner) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(event contracthub.HostEvent)) error {
	if r == nil || r.Engine == nil {
		return fmt.Errorf("boot: 宿主没有 EnginePort（无法跑回合）")
	}
	if r.Prepare != nil {
		if err := r.Prepare(sessionID, input); err != nil {
			return fmt.Errorf("boot: 物化会话草稿 %q 失败: %w", sessionID, err)
		}
	}
	if err := r.Engine.ActivateSession(sessionID); err != nil {
		return fmt.Errorf("boot: 激活会话 %q 失败: %w", sessionID, err)
	}
	if r.HostTurn != nil {
		return r.HostTurn.RunHostTurn(ctx, sessionID, turnID, input,
			turnImagesFromContext(ctx),
			TurnClientMsgIDsFromContext(ctx),
			func(streamCtx context.Context, streamSessionID, _ string, onChunk func(string)) (string, error) {
				return r.Engine.ChatStreamFor(streamSessionID, streamCtx, input, onChunk)
			},
		)
	}
	onChunk := func(chunk string) {
		if chunk == "" {
			return
		}
		payload, err := json.Marshal(event.MessageDelta{
			MessageID: "turn:" + turnID + ":assistant",
			Delta:     chunk,
		})
		if err != nil {
			return
		}
		envelope, err := json.Marshal(contracthub.ApplicationEventPayload{
			Kind:      "message.delta",
			RequestID: turnID,
			Payload:   payload,
		})
		if err != nil {
			return
		}
		emit(contracthub.HostEvent{Kind: contracthub.HostEventApplication, Payload: envelope})
	}
	startedAt := time.Now().UTC()
	reply, turnErr := r.Engine.ChatStreamFor(sessionID, ctx, input, onChunk)
	// 行落盘在回合结论之前做：先有"这一轮说过什么"，再谈"这一轮成没成"。
	// 落行失败要显式上抛（回合将以 turn.failed 收尾），不许把它吞成"跑完了但盘上没有"。
	// 提交身份随行：宿主 ctx 里的 client_msg_id 原样落进用户行（M1）。
	if rowsErr := r.recordConversationRows(ctx, sessionID, turnID, input, reply, startedAt, turnErr); rowsErr != nil {
		if turnErr != nil {
			return fmt.Errorf("%w（且会话行落盘失败: %v）", turnErr, rowsErr)
		}
		return rowsErr
	}
	if turnErr != nil {
		return turnErr
	}
	return nil
}

// recordConversationRows 把这一轮投影成会话行（幂等：turn_id 是提交凭据）。
func (r *EngineTurnRunner) recordConversationRows(
	ctx context.Context, sessionID, turnID, input, reply string, startedAt time.Time, turnErr error,
) error {
	if r.Rows == nil {
		return nil
	}
	err := r.Rows.AppendTurn(
		sessionID, turnID, input, reply,
		TurnClientMsgIDsFromContext(ctx),
		turnErr == nil && strings.TrimSpace(reply) != "",
		startedAt, time.Now().UTC(),
	)
	if err != nil {
		return fmt.Errorf("boot: 宿主回合的会话行落盘失败（会话 %q 回合 %q）: %w", sessionID, turnID, err)
	}
	return nil
}

// probeOut 是冷启动分段探针的唯一出口。生产里本进程的 stderr 被 hub 的启动器
// 接进 `<数据根>/logs/sessiond-launch-<日>.log`（hub 单写者），所以这里只写
// stderr、不另开日志文件；测试替换这个变量来断言行格式。
var probeOut io.Writer = os.Stderr

// probeStage 打一行分段耗时：`[probe] stage=<name> ms=<int>`。
// 纯观测：不改阶段顺序、不改错误语义，写失败也不影响装配（Fprintf 的错误被丢弃）。
func probeStage(stage string, start time.Time) {
	_, _ = fmt.Fprintf(probeOut, "[probe] stage=%s ms=%d\n", stage, time.Since(start).Milliseconds())
}

// stageSpans 是**二级探针**的计时器：应用层只在自己的装配边界上报一个名字
// （`application.execution` / `coldload.read` …），相邻两次报名的间隔在这里算成
// 毫秒，并复用同一行格式 `[probe] stage=<name> ms=<delta>`。
//
// 为什么计时放在组合根：应用层不该认识日志格式（它连 probeOut 都没有），也不该为
// 诊断持有时钟状态；组合根本来就握着 probeOut 与装配起点。名字只在有探针时才被
// 打点——`probeStage` 写失败被丢弃，装配本身不受影响。
//
// 语义边界（别把这两类读数混着读）：
//   - 一级探针（runtime/plugins/application/…）是**阶段总耗时**；
//   - 二级探针（application.* / coldload.*）是**同一段内部的相邻间隔**，
//     它们之和 ≈ 对应的一级探针值（差值就是没被标记的零碎语句）。
type stageSpans struct {
	last time.Time
}

// newStageSpans 以装配起点为第一次报名的计时基点。
func newStageSpans(start time.Time) *stageSpans {
	return &stageSpans{last: start}
}

// mark 记一次边界：打一行"距上一次边界多久"。nil 接收者安全（未启用 = 空操作）。
func (spans *stageSpans) mark(stage string) {
	if spans == nil || stage == "" {
		return
	}
	now := time.Now()
	probeStage(stage, spans.last)
	spans.last = now
}

// restart 把计时基点挪到"现在"：同一套二级探针要覆盖两段彼此不相邻的工作
// （装配 → 冷恢复）时，中间那些零碎语句（离载、组件取用）不该被算进冷恢复的第一格。
func (spans *stageSpans) restart() {
	if spans == nil {
		return
	}
	spans.last = time.Now()
}

// sessionHostRuntimeLimits 返回会话宿主生效的 runtime 块：**强制**打开
// allow_multi_process（D11）。
//
// 为什么是"强制"而不是"读配置"：会话宿主天生就与 hub 共用一个数据根（一会话一
// 进程），关掉这个键的唯一后果是宿主自己被数据根锁挡在门外——那不是更安全，是
// 跑不起来。同会话双写的防护不在这里，而在 lease + epoch（D12）。
// 两个 LRU 键（max_live_hosts / max_idle_minutes）原样带过来：它们是 hub 的决策
// 参数，宿主只是不覆盖配置。
func sessionHostRuntimeLimits(base limit.RuntimeLimits) limit.RuntimeLimits {
	base.AllowMultiProcess = true
	return base
}

// RunSessionAssembly 装配一个会话宿主的全部依赖（与主程序同一数据根）。
//
// storePath 是**数据根下的 sessions 目录**（`-store` 解析后的值，与 boot.Run 同口径）。
// sessionID 是本进程承载的会话：写权边界（D11）由它定——宿主只写自己那个会话，
// 跨会话破坏性操作（删/淘汰/退役/保留策略）一律交给 hub（见 store/writescope.go）。
func RunSessionAssembly(storePath, sessionID, parentWorkspaceID string) (*SessionAssembly, error) {
	return runSessionAssemblyWithScope(storePath, sessionID, parentWorkspaceID,
		storesession.SessionScope(sessionID), shared.DefaultRoleAssembly(), nil, nil, childSessionPorts{})
}

func runSessionAssemblyWithScope(
	storePath, sessionID, parentWorkspaceID string,
	scope *storesession.WriteScope,
	table shared.RoleAssembly,
	// turnContext 把本进程的角色装配面注入 Application 发起的回合（绕过
	// host.deliver 的续跑/对话链路）；nil = 纯主会话/测试装配。
	turnContext func(ctx context.Context, sessionID string, runtime pluginAssembler) context.Context,
	dotDigestRefresher DotDigestRefresher,
	ports childSessionPorts,
	extraToolRegistrars ...func(runtime *assemble.Runtime, storePath string, table shared.RoleAssembly),
) (*SessionAssembly, error) {
	return runSessionAssemblyWithPlugin(
		storePath, sessionID, parentWorkspaceID, scope, table, turnContext, dotDigestRefresher,
		ports, "", extraToolRegistrars...,
	)
}

// runSessionAssemblyWithPlugin 是生产装配主体：workerPlugin 非空表示顶层 Worker
// 执行面并指定启动激活插件（空 = 非 Worker / 未选插件，按既有无额外激活行为）。
func runSessionAssemblyWithPlugin(
	storePath, sessionID, parentWorkspaceID string,
	scope *storesession.WriteScope,
	table shared.RoleAssembly,
	// turnContext 把本进程的角色装配面注入 Application 发起的回合（绕过
	// host.deliver 的续跑/对话链路）；nil = 纯主会话/测试装配。
	turnContext func(ctx context.Context, sessionID string, runtime pluginAssembler) context.Context,
	dotDigestRefresher DotDigestRefresher,
	ports childSessionPorts,
	workerPlugin string,
	extraToolRegistrars ...func(runtime *assemble.Runtime, storePath string, table shared.RoleAssembly),
) (*SessionAssembly, error) {
	// 冷启动分段探针（观测先行）：每个既有装配阶段一行 `[probe] stage=<name> ms=<n>`。
	// 阶段顺序、错误语义与探针引入前逐字节一致——这里只插表，不动任何分支。
	assemblyStart := time.Now()
	stageMark := assemblyStart
	_, _ = fmt.Fprintf(probeOut, "[probe] stage=start session=%s\n", sessionID)
	if _, err := os.Stat(filepath.Dir(storePath)); err != nil {
		return nil, fmt.Errorf("boot: 会话数据根不可用: %w", err)
	}
	out := &SessionAssembly{}
	fail := func(err error) (*SessionAssembly, error) {
		out.Close()
		return nil, err
	}
	// 提示词资产目录：责任链与主程序同一处（先定目录，再让 promptassets 解析）。
	promptassets.SetDir(startup.ResolvePromptDir())
	runtime, err := initRuntime(storePath)
	if err != nil {
		return fail(err)
	}
	probeStage("runtime", stageMark)
	out.Runtime = runtime
	out.closeStack = append(out.closeStack, runtime.Shutdown)
	// 下级会话作业端口（B6-2）：工具注册发生在 RegisterBuiltins 里，所以端口必须在
	// 那之前灌进 Runtime；实现与 hub 客户端的绑定由调用方在注册之后完成。
	runtime.SetChildSessionPorts(ports.Children, ports.Milestones, ports.RegisterTools)
	runtime.SetTopologyPorts(ports.TopologyRouter, ports.TopologyLogs, ports.TopologySelfNode)
	// 强制打开多进程开关（D11）：档 B 的前提就是"每会话一进程共写同一数据根"，
	// 一致性由 per-session lease + epoch 补上（D12），不靠数据根文件锁。
	// 关着它的话，hub 先起就会把宿主锁在门外——那不是"更安全"，是"跑不起来"。
	runtimeLimits.Runtime = sessionHostRuntimeLimits(runtimeLimits.Runtime)
	stageMark = time.Now()
	if table.RegisterBuiltinTools {
		runtime.RegisterBuiltins()
	}
	skillRegistry := InitSkillSystem()
	probeStage("skills", stageMark)
	stageMark = time.Now()
	pluginManager, _, err := InitPluginSystem(runtime, skillRegistry, "")
	if err != nil {
		return fail(err)
	}
	probeStage("plugins", stageMark)
	stageMark = time.Now()
	if scope == nil {
		scope = storesession.SessionScope(sessionID)
	}
	st, err := InitStoreScoped(storePath, scope)
	if err != nil {
		return fail(err)
	}
	if parentWorkspaceID = strings.TrimSpace(parentWorkspaceID); parentWorkspaceID != "" {
		// Store 根一建出来就对齐写作用域，早于 Application、记录与任何领域写入。
		st.Router.SetWorkspace(parentWorkspaceID)
	}
	out.Store = st
	out.Plugins = pluginManager
	out.Skills = skillRegistry
	out.closeStack = append(out.closeStack, func() { _ = st.Close() })
	runtime.AttachHistoryRouter(st.Router)
	runtime.AttachMediaStore(st.Media)
	probeStage("store", stageMark)
	stageMark = time.Now()
	events := event.NewEventHub()
	out.LiveEvents = NewLiveBridge()
	approval := limitapproval.NewApprovalBroker(events)
	// 起始模式停在 confirm：宿主进程不替人做权限决定（自动档要等 HITL 的 checkpoint）。
	if err := SetupPermissionGate(runtime, approval, string(dto.PermissionProfileConfirm)); err != nil {
		return fail(fmt.Errorf("boot: 权限门装配失败: %w", err))
	}
	toolHooks := assembly.NewToolHookBridge()
	// 宿主面依赖随构造给齐：历史交接让框架下一次 restore 原样读回应用装配的历史——
	// system 行只在这份历史里，事件流里没有它；本体释放让驻留逐出真的放掉桥侧
	// bundle。两格都是生产正确性的必需依赖，漏接不会报错、只会静默失灵。
	engine := host.NewEnginePort(nil, func(sessionID string) host.ReactorEngine {
		fresh, createErr := InitEngine(runtime, toolHooks, sessionID)
		if createErr != nil {
			return nil
		}
		return fresh
	}, runtime.Tracer(), host.EnginePortDeps{
		PrepareHistory: func(sessionID string, messages []types.Message) {
			runtime.PrepareMainSessionHistory(sessionID, messages)
		},
		ReleaseSessionBundle: runtime.ReleaseSessionBundle,
	})
	if table.RegisterProductTools {
		RegisterProductTools(runtime, pluginManager, approval, skillRegistry)
	} else if table.StewardToolWhitelist {
		// M5：Dot 纯管家按白名单交集注册基础产品工具（get_time + ask_approve + plugins_list），
		// 不注册任何工程产品工具。plugins_list 复用与产品工具面同一份注册实现，
		// 供管家按已装插件名自适应选择 Worker 插件（不维护第二份目录）。
		runtime.SetPluginCapabilitiesProvider(func(names []string) []dto.PluginCapabilityView {
			return safePluginCapabilities(pluginManager, names)
		})
		RegisterPluginsListTool(runtime, pluginManager)
		RegisterTimeTool(runtime)
		RegisterAskApprove(runtime, approval)
	}
	// 定时任务运维工具（scheduled_task_*）与 Agent Profile 目录（agent_*）已于 M4-2
	// 下沉到工程入口（infra/sessiond）的 ExtraToolRegistrars，按 RoleAssembly 字段守卫，
	// 避免共享内核包级链接进 dot-sessiond。
	if table.ActivateDefaultPlugin {
		if err := ActivateDefaultPlugin(pluginManager, nil); err != nil {
			return fail(err)
		}
	}
	if workerPlugin != "" {
		// Worker 选定插件：Manager.Activate 同时切 visibility.Active 与
		// skill.Registry.activePlugin（目录/候选/工具面同源）；不存在显式失败。
		if err := activateWorkerPlugin(pluginManager, workerPlugin); err != nil {
			return fail(err)
		}
	}
	sessionManager := InitSessionManager(st.Router, engine)
	probeStage("engine", stageMark)
	stageMark = time.Now()
	workspaces, err := InitWorkspaceRepo(storePath)
	if err != nil {
		return fail(err)
	}
	taskStates := NewSessionTaskStateStore(st.TaskStates, workspaces)
	for _, registerExtra := range extraToolRegistrars {
		if registerExtra != nil {
			registerExtra(runtime, storePath, table)
		}
	}
	// 权限 v2 S1 启动门禁（fail-closed）：到这里静态工具面已全部注册
	// （RegisterBuiltins / RegisterProductTools / RegisterScheduledTaskTools 及
	// extraToolRegistrars），MCP 等动态 provider 也已经在挂载适配器里登记了保守声明。
	// 任何一个已注册工具没有 defaultpolicy.Decl 都直接让装配失败并点名——不放行、不运行期降级。
	if err := runtime.ValidateToolDeclarations(); err != nil {
		return fail(err)
	}
	probeStage("workspace", stageMark)
	// A host started for an existing session must hydrate its Application view
	// before host.register. Treating "the new EnginePort has no in-memory
	// history yet" as a draft leaves the authoritative view empty: the board
	// only sees flat store rows, so tool cards and cold tracing disappear even
	// though the transcript is intact.
	hasPersistedHistory, err := persistedSessionExists(context.Background(), st, storePath, sessionID)
	if err != nil {
		return fail(fmt.Errorf("boot: inspect persisted session %q: %w", sessionID, err))
	}
	probeStage("history_inspect", stageMark)
	// Application 以 Engine.SessionID() 作为它的初始视图身份。激活 CLI
	// --session-id 指定的会话必须发生在 InitApplication 之前，否则它会误以为
	// 当前没有会话而随机生成另一份草稿 ID；Hub 随后按 CLI ID 路由
	// conversation.chat，就会读到不存在的 SessionRecord。
	if err := engine.ActivateSession(sessionID); err != nil {
		return fail(fmt.Errorf("boot: activate host session %q: %w", sessionID, err))
	}
	probeStage("activate", stageMark)
	stageMark = time.Now()
	// 二级探针（冷加载段）：段内边界（coldload.read/assemble/restore/profile/locked/
	// publish）由 application/session/history 在 resumeSessionCold 里上报，这里只把
	// 计时器挂上——进程启动时设一次，nil 即关闭。
	//
	// 装配段（`application`）暂不段内切分：`application/assembly` 有行数预算（已顶格），
	// 而 `boot/sessiondapp/application.go` 与 `contract.Dependencies` 正被别人未提交的
	// 插件刷新改动占着。等那两处落地后再补 `application.*`（plan.md M6）。
	appSpans := newStageSpans(stageMark)
	applicationsessionhistory.SetStageProbe(appSpans.mark)
	var sessionTurnContext func(context.Context, string) context.Context
	if turnContext != nil {
		sessionTurnContext = func(ctx context.Context, sid string) context.Context {
			return turnContext(ctx, sid, runtime)
		}
	}
	app, err := InitApplication(engine, runtime, pluginManager, sessionManager, skillRegistry,
		workspaces, events, approval, st.Boards, st.RolePermissions, st.RoleSessions, taskStates,
		sessionTurnContext, storePath,
		InitialSessionOptions{
			SessionID: sessionID, Draft: !hasPersistedHistory, LiveEvents: out.LiveEvents,
			DisableDream:       !table.AssembleDream,
			DotDigestRefresher: dotDigestRefresher,
		})
	if err != nil {
		return fail(err)
	}
	probeStage("application", stageMark)
	out.Application = app
	out.Engine = engine
	out.Events = events
	// The engine-created ToolHookBridge must project into this application
	// instance. Without this bind, tool start/complete hooks are inert and the
	// UI only sees the model's prose after the turn (the 2026-11-05 regression).
	toolHooks.Bind(app)
	if hasPersistedHistory {
		// ActivateSession above creates an empty bundle for the host identity.
		// The Application would otherwise classify that empty bundle as "hot"
		// and skip the durable loader. Drop only the engine reference so the
		// existing cold-resume path rebuilds history/context/tool projections.
		if err := engine.UnloadSession(sessionID); err != nil {
			return fail(fmt.Errorf("boot: reset empty host bundle for %q: %w", sessionID, err))
		}
		stageMark = time.Now()
		// 冷恢复用同一套二级探针（`coldload.*`），但计时基点挪到此刻：装配收尾与
		// 离载之间那几毫秒不该被算进 `coldload.read`。
		appSpans.restart()
		if err := assembly.ComponentsFor(app).Session.Resume.Resume(sessionID); err != nil {
			return fail(fmt.Errorf("boot: resume persisted host session %q: %w", sessionID, err))
		}
		probeStage("resume", stageMark)
	}
	components := assembly.ComponentsFor(app)
	// Goal 工具族（goal_begin/update/status/done）是 `$goal` skill 的入口，也是
	// goal_* 计划面可见性门禁的开关（GoalActive）。它必须在 Application 装配后
	// 注册——handler 就是 Goal 应用本身；注册完再跑一次声明门禁，因为启动门禁
	// 此前只覆盖到 Application 装配前的静态工具面。
	if table.RegisterGoalTools {
		RegisterGoalTools(runtime, components.Admin.Goal)
	}
	// skill_activate（模型侧激活插件技能）同样必须在 Application 之后注册：
	// handler 就是应用的 ActivateSkill（压 promptStack + 会话通知），候选表随
	// switch_plugin 切换。此前只有测试调用过注册函数，生产 sessiond 里根本没注册，
	// 结果是所有插件的 include 写了 skill_activate 也拿不到工具（实测 office 插件
	// 可见工具只有 9 个、模型只能退回 read_file 读 SKILL.md）。
	if table.RegisterSkillActivateTool {
		RegisterSkillActivateTool(runtime, skillRegistry, func(ctx context.Context, name string) (skill.Skill, error) {
			info, err := components.Policy.Switch.ActivateSkillScoped(name, toolreg.RolePluginsFromContext(ctx))
			if err != nil {
				return skill.Skill{}, err
			}
			return skill.Skill{Name: info.Name, Description: info.Description, Prompt: info.Prompt}, nil
		})
	}
	// switch_plugin / switch_mode 同样在 Application 之后注册：模型侧切换插件走
	// 应用用例 SwitchPluginInTurn——激活/停用插件后重建 promptStack 的 base 段并把
	// 本会话此刻该有的完整 system 下发给引擎，不再直写 plugin.md 原文（缺陷 D5）。
	if table.RegisterProductTools {
		RegisterPluginSwitchTools(runtime, pluginManager, func(ctx context.Context, sessionID, name string) error {
			return components.Policy.Switch.SwitchPluginInTurn(ctx, sessionID, name)
		})
	}
	if err := runtime.ValidateToolDeclarations(); err != nil {
		return fail(err)
	}
	runtime.ApplyDeps(assemble.RuntimeDeps{
		ScheduledPromptExecutor: ScheduledPromptExecutor(app),
		SchedulerObserver:       components.Runtime.Runtime.Refresh,
	})
	if table.ScheduledTaskCapability {
		RegisterScheduledTaskCapability(runtime)
		stageMark = time.Now()
		if restored, skipped, restoreErr := runtime.RestoreScheduledTasks(); restoreErr != nil {
			fmt.Fprintf(os.Stderr, "scheduled tasks: restore failed: %v\n", restoreErr)
		} else if restored > 0 || skipped > 0 {
			fmt.Fprintf(os.Stderr, "scheduled tasks: restored=%d skipped=%d\n", restored, skipped)
		}
	}
	probeStage("scheduled", stageMark)
	probeStage("total", assemblyStart)
	// 审批 broker 挂在装配产物上：宿主上报口（wireApprovalReporter）要用它
	// 追加一个**叠加**观察面（GUI 记账占着主槽位）。这里只是把既有的那一个
	// 引用交出去，不重建、不换实现。
	out.Approval = approval
	return out, nil
}

// activateWorkerPlugin 在默认插件基线之后激活 Worker 选定插件（唯一入口）：
//   - 插件必须在本进程已加载（未定义 → 启动显式失败并点名已装列表，不静默回退）；
//   - plugin.Manager.Activate 同时切 visibility.Active 与 skill.Registry.activePlugin，
//     保证 system prompt 技能目录、skill_activate 候选与工具面 include/exclude 同源。
func activateWorkerPlugin(manager *plugin.Manager, name string) error {
	name = dto.EffectiveWorkerPlugin(name)
	if manager == nil {
		return fmt.Errorf("boot: worker 选定插件 %q 无法激活（插件管理器未装配）", name)
	}
	if _, err := PluginByName(manager.All(), name); err != nil {
		return fmt.Errorf("boot: worker 选定插件 %q 未定义（已装 %v）", name, pluginNames(manager.All()))
	}
	if err := manager.Activate(context.Background(), name); err != nil {
		return fmt.Errorf("boot: 激活 worker 插件 %q 失败: %w", name, err)
	}
	return nil
}
