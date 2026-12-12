// runtime_build.go —— Runtime 装配构造器（NewRuntime）单独成块。
// 从 runtime.go 拆出（BM001 文件预算 1018>989，2026-11-18）：纯代码搬移，不改行为。
package assemble

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/RedHuang-0622/Seele/accountpool"
	"github.com/RedHuang-0622/Seele/agent"
	"github.com/RedHuang-0622/Seele/agent/bridge"
	"github.com/RedHuang-0622/Seele/seelectx"
	"github.com/RedHuang-0622/Seele/session"
	"github.com/RedHuang-0622/Seele/types"

	"github.com/RedHuang-0622/seelex/backend/engine/account"
	"github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	"github.com/RedHuang-0622/seelex/backend/engine/mcp"
	"github.com/RedHuang-0622/seelex/backend/engine/mcp/mcpstack"
	"github.com/RedHuang-0622/seelex/backend/engine/obs"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin/visibility"
	"github.com/RedHuang-0622/seelex/backend/engine/schedule"
	"github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"github.com/RedHuang-0622/seelex/backend/limit/sandbox"
	subagentsession "github.com/RedHuang-0622/seelex/backend/multiagent/subagent"
	"github.com/RedHuang-0622/seelex/backend/tool/fork"
	"github.com/RedHuang-0622/seelex/backend/tool/io/fs"
	toolmedia "github.com/RedHuang-0622/seelex/backend/tool/io/media"
	seenode "github.com/RedHuang-0622/seelex/backend/tool/node"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/backend/tool/task"
	"github.com/RedHuang-0622/seelex/backend/tool/worktree"
	"github.com/RedHuang-0622/seelex/internal/config"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
	context_runtime "github.com/RedHuang-0622/seelex/kernel/context"
	"github.com/RedHuang-0622/seelex/kernel/task"
	storeschedule "github.com/RedHuang-0622/seelex/store/schedule"
)

func NewRuntime(cfg RuntimeConfig) (*Runtime, error) {
	planDecisionTimeout := cfg.PlanDecisionTimeout
	if planDecisionTimeout <= 0 {
		planDecisionTimeout = time.Duration(cfg.Limits.WithDefaults().PlanDecisionTimeoutSec) * time.Second
	}
	// 配置容错：accounts.yaml 解析失败/未配置角色时退回内置兜底账号并记录
	// 启动警告，应用照常启动（错误原因由界面展示），而不是启动即退出。
	loaded, accountsErr := config.LoadTolerant(cfg.AccountsPath)
	var startupWarnings []string
	if accountsErr != nil {
		startupWarnings = append(startupWarnings,
			"账号配置异常，已使用内置兜底账号: "+accountsErr.Error())
	}
	if len(loaded.Specs) == 0 {
		return nil, fmt.Errorf("seelex: accounts configuration is empty")
	}

	// 1. 账号池：accountpool.P2CPool[agent.Completer]（P2C 租约）
	pool := accountpool.New[agent.Completer]()
	if err := account.RegisterAccounts(pool, loaded.Specs); err != nil {
		return nil, err
	}
	first := loaded.Specs[0]

	// 遥测装配：内存追踪器 + 生命周期钩子（llm/tool intent-effect 事件）。
	tracer := seetelemetry.NewTracer()
	hook, err := seetelemetry.NewLifecycleHook(tracer)
	if err != nil {
		return nil, fmt.Errorf("seelex: create lifecycle hook: %w", err)
	}

	mcpStackOpts := []mcpstack.Option{
		mcpstack.WithSessionID(fmt.Sprintf("mcp-%d", time.Now().Unix())),
	}
	if cfg.StorePath != "" {
		mcpStackOpts = append(mcpStackOpts,
			mcpstack.WithAutoSave(filepath.Join(cfg.StorePath, "mcp-traces.json")))
	}

	approvalTimeout := cfg.ApprovalTimeout
	if approvalTimeout <= 0 {
		approvalTimeout = time.Duration(cfg.Limits.WithDefaults().ApprovalTimeoutSec) * time.Second
	}
	heartbeatInterval := cfg.HeartbeatInterval
	if heartbeatInterval <= 0 {
		heartbeatInterval = time.Duration(cfg.Limits.WithDefaults().HeartbeatIntervalSec) * time.Second
	}
	// 沙箱装配（2026-11-20 沙箱改造 M6）：档位与 provider 来自 seele.yaml limits.sandbox；
	// 解析错误 fail fast（拼写错误的档位不允许被当成"没配"）。
	// 平台 provider 全量登记（各自带 build-tag 桩）：非本平台的桩 Probe 恒败，
	// Manager 的 auto 裁决按探测跳过它们——登记表是"可用能力"的完整清单。
	// strict + auto 的裁决序：AppContainer（真实 FS/网络隔离）优先于 restricted
	// （只有特权剥离），native 恒在末位（cwd_gate 兜底，永不冒充 strict）。
	sandboxManager, sandboxErr := sandbox.NewManager(sandbox.Config{
		Mode:     cfg.Limits.Sandbox.Mode,
		Provider: cfg.Limits.Sandbox.Provider,
	}, sandbox.NewRestricted(), sandbox.NewAppContainer(), sandbox.NewBwrap(), sandbox.NewSeatbelt())
	if sandboxErr != nil {
		return nil, fmt.Errorf("seelex: 沙箱装配: %w", sandboxErr)
	}

	r := &Runtime{
		pool:               pool,
		model:              first.Model,
		MCPStack:           mcpstack.New(mcpStackOpts...),
		projectScope:       security.NewProjectScope(),
		unboundSandboxRoot: cfg.UnboundSandboxRoot,
		filesystem:         fs.NewFileSystemActor(),
		sandboxRunner:      toolreg.NewSandboxRunnerPort(sandboxManager),
		tasks:              task.NewTaskRegistry(),
		// 定时任务定义走**全局** JSONL（与项目/会话存储分开；空路径 = 不持久化）。
		// 旧档位记录的映射由装配处注入（唯一实现在 backend/limit/policy）：调度器
		// 不反向依赖权限域。
		scheduler: schedule.NewStateWithStore(storeschedule.NewFileStore(cfg.ScheduledTasksPath)).
			WithProfileResolver(policy.ResolveProfileValue),
		toolEvents:                subagentsession.NewToolEventState(),
		subagentLiveWindow:        cfg.SubagentLiveWindow,
		toolCallTimeout:           cfg.ToolCallTimeout,
		planDecisionTimeout:       planDecisionTimeout,
		approvalTimeout:           approvalTimeout,
		heartbeatInterval:         heartbeatInterval,
		limits:                    cfg.Limits.WithDefaults(),
		accountWindows:            account.NewWindowOverlay(cfg.AccountWindows),
		childSessions:             cfg.ChildSessions,
		childMilestones:           cfg.ChildMilestones,
		registerChildSessionTools: cfg.RegisterChildSessionTools,
		plugins:                   visibility.NewManager(),
		permission: &toolreg.PermissionGate{
			// 波 4 approval 会话级归属：权限审批随调度 ctx 归属发起会话。
			SessionFromContext: seetelemetry.SessionIDFromContext,
		},
		subagentSessions: subagentsession.NewSubagentSessions(tracer),
		forkActive:       map[string]int{},
		subagentTree:     subagentsession.NewSubagentTree(tracer),
		subagentContext:  subagentsession.NewSubagentContextActor(tracer),

		window:            seelexctx.NewDefaultWindowPolicy(cfg.WindowConfig),
		tracer:            tracer,
		hook:              hook,
		summaryLog:        NewSummaryLog(),
		bundles:           make(map[string]*sessionBundle),
		sessionWorkspaces: make(map[string]string),
		startupWarnings:   startupWarnings,
	}

	// 权限 v2（S2）：判定读的路径事实与工具 handler 同源（worktree / 会话项目根 +
	// resolveScopedPath）。装配顺序上必须在 projectScope 就位之后注入。
	r.permission.Paths = toolreg.PathFactsFor(r.scopedToolsDeps())

	// 未绑定会话的 bash 回退沙箱（2026-11-14 用户裁决）：权限允许即可执行。
	// 回退根 = <UnboundSandboxRoot>/<会话键>（惰性创建）；会话键经清洗后作为
	// 目录名。来源未注册（空路径）时维持 fail-closed。
	if cfg.UnboundSandboxRoot != "" {
		r.projectScope.SetUnboundFallback(func(sessionKey string) (string, error) {
			safe := sanitizeScopeKey(sessionKey)
			if safe == "" {
				return "", fmt.Errorf("session key cannot form a sandbox directory")
			}
			dir := filepath.Join(cfg.UnboundSandboxRoot, safe)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
			return dir, nil
		})
	}
	// task 台账域（跨会话工作表格 + 会话 scope 分区 + 会话级批次）：宿主就是
	// task 注册表本身——它结构上满足 LedgerHost（见该包的编译期钉子），所以
	// 这里没有适配层，也不把台账判据留在组合根。
	r.taskLedger = task_context.NewLedger(r.tasks)
	// 压缩推帧接收侧（域包 `backend/engine/context`）：四个读取面都是本包私有访问器，
	// 故按函数值端口注入（域包不能反向依赖装配层）。
	r.compactionStack = context_runtime.NewCompactionStack(context_runtime.CompactionStackDeps{
		Store: func() context_runtime.SessionContextPort {
			store := r.sessionContextStore()
			if store == nil {
				return nil
			}
			return store
		},
		DAG:        r.MainCompactionDAG,
		Summarizer: r.compactionSummarizer,
		Archiver:   r.getTurnArchiver,
	})
	// 路由事实注册表（域包 `backend/engine/account`）：只差一个摘要落点，
	// 装配期把"写 B 类摘要"接上（`summaryLog` 可能为 nil ⇒ 域内判空后不记）。
	r.servedRoute = account.NewServedRouteRegistry(account.ServedRouteDeps{
		RecordSummary: func(event seetelemetry.SummaryEvent) {
			if r.summaryLog != nil {
				r.summaryLog.RecordSummary(event)
			}
		},
	})
	// 子代理独立会话工厂（域包 `backend/multiagent/subagent`）：组件模板（Agent/Context/Telemetry）
	// 由本层装配；本次会话专属的 Hooks/SessionID/ModelName/History 由域包补。
	r.subagentSessionFactory = subagentsession.NewSessionFactory(subagentsession.SessionFactoryDeps{
		Components: func() session.SessionComponents {
			return session.SessionComponents{
				Agent:     r.agt,
				Context:   r.nodeContextComponents(),
				Telemetry: r.hook,
			}
		},
		ModelName:         func() string { return r.model },
		NewHistory:        r.newPreparedHistory,
		WorkspaceResolver: r.sessionWorkspaceFor,
		Registry:          r.subagentSessions,
	})
	// 实时流分发器（域包 `backend/multiagent/subagent`）：两个事件源走函数值端口，
	// 窗口按域包的归一化判据取（配置读数仍是本层的 subagentLiveWindow）。
	r.live = subagentsession.NewLiveDispatcher(r.subagentLiveWindow, subagentsession.LiveDispatcherDeps{
		StageEvents: r.NodeStageEvents,
		ToolEvents: func(fn func(subagentsession.SubagentToolEvent)) func() {
			if r.toolEvents == nil {
				return func() {}
			}
			return r.toolEvents.Subscribe(fn)
		},
	})
	// 媒体域（待随图队列 + 会话媒体分区读写法）：宿主就是本 Runtime——它只经
	// media.Host 的两格读面（HistoryRouter / SessionProjectID）回看状态。
	r.media = toolmedia.New(r)
	// 账号路由状态收敛为 account.Manager：选中账号/provider 过滤/限额。
	r.accounts = account.NewManager(loaded.Specs, loaded.Limits, first.Name, pool)
	// ── 拓扑序装配链（config→account→registry→completer→agent→plan→node→…）──
	// 2. 工具注册表：WithCallTimeout 保留工具超时语义；权限门控作为 middleware。
	// 路径门在权限门之前（P1）：越界路径直接拒，不先弹一次没用的审批。
	r.registry = toolreg.NewRegistryState(cfg.ToolCallTimeout, r.permission, approvalTimeout, cfg.Limits.Sandbox.Mode,
		toolreg.PathGate(toolreg.Deps{
			ProjectScope: r.projectScope,
			SessionKey:   seetelemetry.SessionIDFromContext,
		}),
		r.toolEvents.Middleware(), r.bashDiagnosticMiddleware())

	// 3. Completer / StreamCompleter（共享账号选择器，无 api.ChatClient 强转）
	if err := r.assembleCompleters(); err != nil {
		return nil, err
	}
	// 请求记录中间件（诊断/冒烟，默认关闭）：SEELEX_REQUEST_LOG=<jsonl>
	// 时包装 Completer/StreamCompleter，在 agent.NewWithComponents 前完成，
	// 保证主会话、子代理与 QuickChat 辅助请求全部经过同一记录点。
	if path := os.Getenv(obs.RequestLogEnv); path != "" {
		logger, err := obs.OpenRequestLogger(path)
		if err != nil {
			return nil, fmt.Errorf("seelex: open request log %q: %w", path, err)
		}
		r.requestLog = logger
		r.completer = obs.NewRequestLogCompleter(r.completer, logger)
		r.streamer = obs.NewRequestLogStreamCompleter(r.streamer, logger)
	}

	// 3.1 待随图（截屏/看图 → 下一次请求随图）：包装在最靠近 provider 的一层，
	//    且在 agent.NewWithComponents 之前——引擎按组件快照取 Completer。
	r.wrapImageAttachments()

	// 4. 可见性策略：goal skill 激活判定 + 插件过滤，经闭包注入 tools.Policy。
	// （GoalSkillActive 是运行期状态，闭包在 Dispatch 期求值；node 可能尚未
	// 装配，nil 防护回退 false。）
	r.visibilityPolicy = toolreg.NewPolicy(toolreg.PolicyDeps{
		GoalSkillActive: func() bool {
			if r.node == nil {
				return false
			}
			return r.node.GoalSkillActive()
		},
		GoalActive: func() bool {
			if projection := r.visibilityProjection.Load(); projection != nil {
				if projection.GoalSkillActive {
					return true
				}
				return projection.GoalGovernance != nil && projection.GoalGovernance.Active
			}
			return false
		},
		// 被委派执行面的工具面（权限 v2 S3a）：只读"工具声明 + mandate 沙箱"，
		// 与 defaultpolicy.Judge 同一张 Effect 允许表。这里传闭包而不是方法值：
		// 闭包每次调用现取字段，且 ToolFaceForContext 自带 nil 防护。
		ToolFace: func(ctx context.Context, toolName string) bool {
			return r.permission.ToolFaceForContext(ctx, toolName)
		},
		PluginFilter: r.plugins.Filter,
		// 插件面收口（能力轴，**按会话装配**）：从本轮 ctx 解析装配集合，现算收窄
		// 后的工具面。空集 = 不覆盖：早退到宿主全局装配（r.plugins.Filter），
		// 与"插件缺失 = 今天的行为"逐字一致。
		//
		// 集合引用了**本进程未定义**的插件（root 撤销过 / 名字漂了）：不静默放宽
		// （丢掉某份收窄就是放宽），也不假装收窄——显式失灵（空工具面），让下一次
		// 派发/编排的显式校验报出来。这条只在"声明时合法、之后被撤"时才可能走到。
		//
		// 判据只有一份：pluginFaceJudgement（读数与运行面共用），所以回执里那个数
		// **不会**与这里算出来的面相反（缺陷 C 修的就是"回执报满面、运行面为空"）。
		PluginFace: func(ctx context.Context, tools []types.Tool) []types.Tool {
			if r.plugins == nil {
				return tools
			}
			return r.pluginFaceJudgement(toolreg.RolePluginsFromContext(ctx)).Face(tools)
		},
	})

	// 5. Agent 装配：agent.NewWithComponents（不启动 Hub / 账号池 / 网关）
	runtimeAdapter, err := bridge.NewRegistryRuntime(r.registry.Registry,
		bridge.WithVisibilityPolicy(r.visibilityPolicy.Filter),
	)
	if err != nil {
		return nil, fmt.Errorf("seelex: assemble tool runtime: %w", err)
	}
	agt, err := agent.NewWithComponents(agent.Components{
		Completer:       r.completer,
		StreamCompleter: r.streamer,
		Tools:           &frozenToolRuntime{runtime: r, base: runtimeAdapter},
	})
	if err != nil {
		return nil, fmt.Errorf("seelex: create agent: %w", err)
	}
	r.agt = agt

	// 6. 节点协调器：session/fork/task 经接口与闭包注入，域内不反向依赖 Runtime。
	r.node = seenode.NewCoordinator(seenode.CoordinatorDeps{
		Sessions: r.subagentSessions,
		Tree:     r.subagentTree,
		Tasks:    r.tasks,
		Evidence: r.subagentContext.NodeParentEvidence,
		Limits:   r.limits,
		GoalSkillActive: func() bool {
			if projection := r.visibilityProjection.Load(); projection != nil {
				return projection.GoalSkillActive
			}
			return false
		},
		AccountLimits: r.currentAccountLimits,
		InheritedBlocks: func() []seelectx.PromptBlock {
			blocks := make([]seelectx.PromptBlock, 0, 2)
			if project := r.projectBlock(); project != nil {
				blocks = append(blocks, *project)
			}
			blocks = append(blocks, r.prefixStacks()...)
			return blocks
		},
		InheritedTailBlocks: r.tailStacks,
		RelatedMemory:       r.relatedMemoryBlocks,
		ResumeNote:          r.SubagentResumeNote,
	})
	// worktree 现场适配器：项目根经 deps 注入；重试与收尾分类在 workunit.Host，
	// 组件不反向依赖 Runtime（构造放在 r 就绪后，因为 deps 引用 r 的方法值）。
	r.worktreeMgr = worktree.NewWorktreeManager(worktree.WorktreeManagerDeps{
		Root: r.projectScope.Root,
		// 会话根解析走装配层那一格（ProjectRootForSession）：未绑定会话回落**主会话
		// 根**而不是空串——空串会让下面的两级回退在第一级就失明。
		RootFor:    r.ProjectRootForSession,
		KnownRoots: func() []string { return r.projectScope.Roots() },
	})
	r.forkTool = fork.NewTool(r.forkDeps())
	// telemetry 钩子链统一由 Chain 组装（最外层→最内层，见
	// internal/telemetry/chain.go）：
	// 1) DiagnosticHook：bash 停滞诊断，bracket telemetry.After（这是工具
	//    注册表返回与应用 ToolHookBridge 完成回调之间唯一的框架边界；
	//    观察者未启用时保持惰性）。
	// 2) StageHook：把 node 会话的 llm/tool telemetry 边界投影为同节点
	//    分阶段日志（SceneScope 已在 AgentNode.Run 注入 ctx；主会话无
	//    SceneScope 被过滤）。best-effort，绝不改变执行路径。
	// 3) SummaryHook：B 类 llm/tool 脱敏摘要（统一事件库，
	//    events_unified.go；best-effort）。
	// 4) SessionTagHook：把 ctx 中的会话 ID 打到 telemetry attributes
	//    上，trace 按会话隔离（INV-T1；查询经 SessionTracer 过滤）。
	r.hook = seetelemetry.Chain(r.hook,
		seetelemetry.SessionTagHook,
		seetelemetry.NewDiagnosticHook(r.observeBash),
		seetelemetry.NewStageHook(r.node),
		seetelemetry.NewSummaryHook(r.summaryLog),
	)

	// 9. MCP 管理器：MCPStack 承接熔断事件 trace，注册表此时已装配。
	r.mcpManager = mcp.NewManager(r.MCPStack, mcpRegistryAdapter{runtime: r})

	// 10. 子代理工厂：bridge.NewAgentFactory（每条子代理独立 Session，
	//    工作历史隔离；节点会话组件见 runtime_subagent.go）。
	planAgentFactory, err := bridge.NewAgentFactory(agt,
		bridge.WithSessionComponents(r.nodeSessionComponents()),
		bridge.WithSessionID(r.nodeSessionID),
	)
	if err != nil {
		return nil, fmt.Errorf("seelex: create plan agent factory: %w", err)
	}
	r.agentFactory = planAgentFactory
	// 生命周期登记（装配序；Shutdown 逆序关停）。只登记真实资源持有者；
	// forkTool 无自有 goroutine，不登记。
	r.lifecycle = nil
	if r.tasks != nil {
		r.lifecycle = append(r.lifecycle, r.tasks.Close)
	}
	if r.subagentContext != nil {
		r.lifecycle = append(r.lifecycle, r.subagentContext.Close)
	}
	if r.subagentSessions != nil {
		r.lifecycle = append(r.lifecycle, r.subagentSessions.Close)
	}
	if r.scheduler != nil {
		r.lifecycle = append(r.lifecycle, r.scheduler.Stop)
	}
	if r.worktreeMgr != nil {
		r.lifecycle = append(r.lifecycle, r.worktreeMgr.Close)
	}
	if r.node != nil {
		r.lifecycle = append(r.lifecycle, r.node.Close)
	}
	if r.mcpManager != nil {
		r.lifecycle = append(r.lifecycle, r.mcpManager.Close)
	}
	if r.agt != nil {
		r.lifecycle = append(r.lifecycle, r.agt.Shutdown)
	}
	if r.requestLog != nil {
		r.lifecycle = append(r.lifecycle, func() { _ = r.requestLog.Close() })
	}
	// node 第一视角实时流分发器**立即启动**：stage/tool 事件从子代理一开始
	// 就进入每节点历史缓冲（即使 GUI 从未订阅），打开详情时回放不丢。
	r.startLiveDispatcher()
	return r, nil
}
