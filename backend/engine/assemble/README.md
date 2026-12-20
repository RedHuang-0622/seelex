# assemble（原 seelebridge 根包装配面）

## 生态位

`backend/engine/assemble` 是 Seelex 与 Seele（当前 `v0.3.6`，见 `go.mod`）之间的**装配面**（原集中式防腐层，已按域拆解——见下方迁移表与「迁移状态」一节）：
它把 Seele 的
`accountpool`（P2C 账号租约）、`agent`（NewWithComponents 装配）、`session`
（主会话与节点子代理会话）、`tools`（Registry + 主体×路由组×位的权限门）、
`workplan`（codec 导入 + 事件投影）、`event`/`telemetry` 能力包装成 Seelex
可装配、可限制和可测试的 Runtime，同时隔离上游 API 变化。

主要调用方：根目录组合根（`main.go`）、`application/assembly` 经
`contract` 端口消费、`gui`/`tui` 只经 Application 间接使用。

Teamwork 的 `SessionResetter` 可由组合根覆盖：mono 未注入时继续使用 Runtime 的
进程内复位；split sessiond 注入 hub-routed resetter，使 `team_close` 的跨会话
回收经过 hub 的团队绑定校验。teammate 子进程记录装饰层只消费
`application.event(message.delta)`（并兼容一个版本的 `item.delta`），因此生产正文
会进入 `ResultJSON`/`Summary`，不会出现“模型有输出、终态记录为空”。

## 迁移状态：这是 **staging**（未收敛）

本包是 M4-J1 的落点：`seelebridge/` 根包（52 个生产文件 13,373 行 + 121 个用例）整体搬到这里，
**包名 `seelebridge` → `assemble`，调用方保留原别名**，目的是先让 `seelebridge/` 目录从仓库里
消失（可验证、可回滚），再按域把内容下沉到 `backend/{engine,tool,multiagent}`。因此本包今天
比它的终局**臃肿得多**——按
[plan.md](../../../docs/2026-10-15-architecture-reshape/plan.md) §2.5，终局只留四个文件：
`runtime.go`（拓扑装配 + 逆序关机）、`runtime_build.go`（`NewRuntime` 构造器单独成块）、`runtime_bundle.go`、`runtime_deps.go`、`runtime_live.go`。

已下沉的域（每片一个 commit，行为零变化）：

| 片 | 内容 | 落点 |
|---|---|---|
| M4-J2a | 请求画像 + 会话遥测（`request_log.go`、`session_telemetry.go`） | [`backend/engine/obs`](../../engine/obs/README.md) |
| M4-J2b | 会话媒体与随图（原 `assemble/runtime_image.go`，已删除：同一份实现换落点） | [`backend/tool/io/media`](../../tool/io/media/README.md) |
| R11-task | task 台账域：跨会话工作表格读面 + 会话 scope 分区 + 会话级批次 + 清单面（`ports.go` 的 task/todolist 逐行委托与 `runtime.go` 的 `sessionTaskSnapshots`/`currentTaskSessionID`/`sessionBatches` 私有状态） | [`kernel/task`](../../../kernel/task/README.md) |
| R11-schedule | 定时/周期任务域的宿主转发面：7 个 DTO 别名 + `RestoreScheduledTasks` / `RegisterScheduledCommand` / `ScheduledCommands` / `ScheduleTask` / `UpdateScheduledTask` / `CancelScheduledTask` / `ScheduledTasksSnapshot` / `SetScheduledPromptExecutor` / `SetSchedulerObserver` | 本包 `runtime_schedule.go`（**状态**早已在 [`backend/engine/schedule`](../../engine/schedule/README.md)，该域的 `Runtime` 面上没有可下沉的状态，故按任务书 S4/S5 条只搬转发面） |
| R11-mcp | MCP 域的宿主转发面：`MCPServer` 别名 + 11 个 `Runtime` 公开方法（`BreakerEvents` / `AttachMCP` / `AttachMCPServer` / `RegisterLazyMCP` / `LazyMCPServerNames` / `LoadMCP` / `DetachMCP` / `RefreshMCP` / `MCPServerNames` / `IsMCPAlive` / `MCPServerStatus`） | 本包 `runtime_mcp.go`（连接与工具刷新在 [`backend/engine/mcp`](../../engine/mcp/README.md)，`Runtime.mcpManager` 即装配点） |
| R11-plugin | 插件域的宿主转发面：`DefinePlugin` / `UndefinePlugin` / `ActivatePlugin` / `DeactivatePlugin` / `ActivePlugin` / `SetPluginUnassembledReason` / `WithPluginAssembly` | 本包 `runtime_plugin.go`（插件生命周期在 [`backend/engine/plugin`](../../engine/plugin/README.md)，`Runtime.plugins` 即装配点；`WithPluginAssembly` 与 teammate 回合共用 `toolreg.WithRolePlugins` 原语） |
| R11-node | 子代理树与节点只读面的宿主转发面：`ClearSubagentTree` / `SubagentTreeEvents` / `SubAgentTree` / `SetSubagentToolCallback` / `NodeSessionConversation` / `NodeContextSnapshot` / `SetSkillRegistry` / `NodeToolResult` / `NodeWorktreeInfo{,For}` / `NodeStageLogs` / `NodeStageEvents` / `NodeFirstPersonView` / `NodeSemanticResult` / `DrainSubagentSemanticResults` | 本包 `runtime_node.go`（状态在多智能体域组件上：子代理树注册表、节点会话/上下文快照、worktree 管理器） |
| R11-task-forwarder | task 台账域的薄转发面：`ledger()` 句柄 + 台账/清单/批次 20 个 `Runtime` 公开方法 + `SetSessionWorkspace`（会话绑定事实）+ `RegisterTaskTerminalTools`（改的是工具注册表） | 本包 `runtime_task.go`（判据与状态在 [`kernel/task`](../../../kernel/task/README.md) 的 `Ledger`，本层不写第二份判据） |
| R11-ports-zero | 收口片（契约 §2.3 第 3 条）：plan 端口的 `PrepareReplan`、历史检索端口的 `SearchHistory`、actor 边界的两个投影别名 + 两个 setter、包级常量 `mainAgentNodeID` 各回其域文件；**`ports.go` 删除（文件不存在）** | 本包 `runtime_subagent.go` / `runtime_history.go` / `runtime_visibility.go` / `runtime.go`（状态由 `Runtime` 自有组件持有） |
| P21-compaction-stack | **域方法随类型走**第一片：装配层压缩推帧接收侧（`PushCompactionFrame` / `ReadbackCompactionSummary` / `CompactionSummaryAvailable` + 两个帧降级助手 + 两个请求/回执类型）连同**判据**一起下沉 | [`backend/engine/context`](../../../kernel/context/README.md) 的 `CompactionStack`（`compaction_stack.go`）；本包只剩一行薄转发 + 同身份别名，公开方法名与签名逐字不变 |
| P21-served-route | **域方法随类型走**第三片：路由事实注册表（`servedRoutes` + `routingNoticeMu` + `routingNoticeSeen` 三个字段与四条判据：哪些原因覆盖、只有主链路才记、读即清、unpinned 摘要去重）下沉；顺带收敛一处**同形状两份实现**（`internal/stream.RoutingNotice` 与 `dto.RoutingNotice` 字段逐一相同，现为同身份别名） | [`backend/engine/account`](../../engine/account/README.md) 的 `ServedRouteRegistry`（`served_route.go`）；本包 `runtime_account.go` 只留 `observeRoutingNotice` / `TakeServedRoute` 两个转发，公开面逐字不变 |
| P21-review-files / BM-005 | **域方法随类型走**第四片：`show_files` 的**工具形状**（名字 / 描述 / JSON schema / 参数校验 / 返回值回执）搬进域包；BM-005 又把唯一注册 helper 收回域包 | [`backend/tool/review`](../../tool/review/README.md) 的 `show_files.go`（`RegisterShowFilesTool` + `ToolRegistrar`）；生产注册由 `boot` 直接调用，本包 `review_files.go` 只剩 D1 一行转发 + `ReviewFilesPort` 同身份别名，计划 BM-007 删除 |
| P21-unified-events | **域方法随类型走**第六片：B 类脱敏摘要日志（`SummaryLog` + 摘要→框架事件转换）与统一事件查询（`UnifiedEventReader` / `UnifiedEventView` / 两个读法 / `UnifiedEventTopic` 话题映射 / `filterUnifiedEvents` 过滤）连同**判据**一起下沉 | [`backend/engine/obs`](../../engine/obs/README.md) 的 `unified_events.go`；本包 `events_unified.go` 只剩同身份别名（调用方与用例零改动）+ 两个公开读法的薄转发，宿主读数仍只有两格（`HistoryRouter` 与 tracer 的查询闭包） |
| P21-account-windows | **域方法随类型走**第七片：每账号上下文窗口覆盖层的**状态**（互斥量 + 表）与三条判据（入口过滤、改一格/清一格、**生效窗口的优先级**）下沉；顺带删掉装配层唯一读法 `Runtime.accountWindow`（域包 `For` 是唯一一份） | [`backend/engine/account`](../../engine/account/README.md) 的 `WindowOverlay`（`window_overlay.go`）；本包 `runtime_account.go` 只剩 `SetAccountWindow` / `AccountWindows` / `ContextWindowFor` 三个薄转发（公开签名逐字不变），宿主读数以 `account.WindowDeps` 注入（`limits.context_window` + 账号档自报两条函数值） |
| P21-event-correlation | **域方法随类型走**第八片：双轨事件的关联面（`correlateMainSessionID` 与两轨关联说明）整文件下沉；**同时把"从事件读会话归属"这条判据收敛成唯一一份**——装配层 `eventSessionID` 与 `backend/tool/plan` 的 `sessionIDFromLocations` 都是 `store.sessionIDFromEvent` 的逐字副本，现统一为 `store.SessionIDFromEvent` / `store.SessionIDFromLocations`（含 obs 话题映射里的内联循环） | [`backend/engine/obs`](../../engine/obs/README.md) 的 `event_correlation.go`（`CorrelateMainSessionID`）+ [`store`](../../../store/README.md) 的 `SessionIDFromEvent` / `SessionIDFromLocations`（唯一判据处）；本包事件关联文件已删除，`runtime_subagent.go` 的 `SetEventPersister` 改为调用域包一行 |
| P21-jobs-domain | **域方法随类型走**第九片：异步作业域的两面整文件下沉——作业生命周期事件流（`jobsEventStream` + 状态记忆 + 状态映射 + 时间基序号）与后台执行表投影（`AsyncRunsSnapshot` 的逐列搬运）；端口取窄（事件流只吃 `Snapshot(Scope)` 一格；投影只吃 `[]registry.AsyncRunInfo`） | 新建 [`backend/tool/jobs`](../../tool/jobs/README.md)（`event_stream.go` / `projection.go`，plan §2.6 的目标落点）；本包容纳事件流的那个文件（`jobs_events`）**整份删除**、`runtime_async.go` 只剩两个薄转发，`currentEventPersister` 移到 `runtime_subagent.go`（与 `SetEventPersister` 同处），装配点 `SetTeamworkBackend` 改为 `tooljobs.NewEventStream(...)`。**顺带修掉一处停机隐患**：`Close` 在"从未 Start"时不再等一个永不关闭的 `done`（装配中途失败会让停机钉死） |
| P21-project-board | **域方法随类型走**第十片：项目看板的两面下沉——按需读取面（`ReadProjectBoard` + 白名单归一 + 稳定排序 + 边界报错，整文件）与 `TeamworkPlanFor` 的取数判定（会话号归一 / 键完整性 / 读失败与空计划同解）；端口取两格函数值 | [`kernel/board`](../../../kernel/board/README.md) 的 `read.go` / `teamwork_plan.go`（plan §2.4 的目标落点）；本包按需读取面那个文件（`runtime_project_board_read`）**整份删除**、`runtime_project_board.go` 只剩方法转发 + `teamworkKeyFor` / `readTeamworkPlan` 两格宿主读数 + **直接**钉 `var _ board.TeamworkPlanSource = (*Runtime)(nil)`（依赖方向允许本层引用该接口名）；工具注册点 `boot/registry.go` 的 5 处引用改指域包。域级用例随实现搬进域包（`read_test.go` 断言逐字 + 5 条新的 `teamwork_plan_test.go`），宿主级用例（`runtime_project_board_test.go`，真 Runtime + 真存储）留在本包 |
| P21-goal-tl（已随 TL 删除） | **域方法随类型走**第十二片：ADVISOR(TL) 真实评估器整文件下沉（提示词四段与输出契约追加、工具边界与实际执行面同源判定、只读权限口径、裁决解析与域校验） | [`kernel/goal`](../../../kernel/goal/README.md) 的 `advisor_evaluator.go`（plan §2.5：`seelebridge` 的 runtime_goal_tl → goal 域"搬 + 反向依赖改端口"）；本包 `runtime_goal_tl.go` 只剩 `GoalTLEvaluator` + **三格宿主读数**（`completeAdvisorOnce` 无工具兜底 / `rolePromptFor` 提示词读面 / `advisorRound` 把 `goal.AdvisorRoundRequest` 翻成 `roleRoundSpec`——**唯一**一处翻译）。两条域级用例随实现搬进域包，另补 7 条（两条执行面同源、只读口径与 FreshContext、ErrTLDisabled 与 ErrBadDirective 的区分、宽松解析、安全截断）。顺带把装配层两个零散字符串助手（`stringPtr` / `truncateRunes`）抽到新文件 `strings.go`：它们不止 goal 用，原来挂在被搬走的文件尾部 |（已删除）
| P21-role-prompt-optimize | **域方法随类型走**第十四片：员工提示词的**一次有界改写**（固定元指令 / 请求按标签渲染 / 输出契约宽松解析 + `optimized` 必填 + 理由去空截断到 5 条每条 ≤60 rune / 回执组装）下沉 | [`kernel/prompt`](../../../kernel/prompt/README.md) 的 `role_prompt_optimize.go`（plan §2.5 的目标落点）；本包 `runtime_role_prompt.go` 只留**读面状态**（`SetRolePromptProvider` / `rolePromptFor`——宿主注入的读面，不是提示词域的事实）与两格宿主读数（`completePromptOptimizeRound` 一次无工具回合 / `Model`）。解析用例随实现搬进域包，另补 4 条（回合编排与缺省兜底、无执行面、回合失败包一层、理由有界）；`rolePromptFor` 用例留在本包 |
| P21-workunit-recovery | **域方法随类型走**第十五片：恢复链的**判据**下沉——记录身份 → 哪一层（写明的身份优先 / 缺身份按团队现场名单兜底 / 认不得的词按既有链归类并交回留痕）、按身份切开的分派与次序、"恢复说明"的容器 | [`backend/workunit`](../../workunit/README.md) 的 `recovery.go`（plan §2.7 把 `runtime_unit_recovery.go` 与 `seelebridge` 的 resume_notes 都指向 workunit 域）；本包 `runtime_unit_recovery.go` 只剩**两层策略本体**（宿主组件动作：详情数据面 / 子代理树 / 现场登记）与分派接线（`unitRecoveryStrategy` 是同身份别名），恢复说明容器那个文件（resume_notes）**删除**（容器改为 `workunit.ResumeNotes`，subagent 与 teammate 两个键语义留在各自调用点）。域级 5 条新用例；宿主级用例一行未改 |
| P21-context-wiring | **域方法随类型走**第十六片：上下文面的**判据**下沉——分片重放预算（旋钮零值语义）、厚摘要器的三条 nil 出口与理由文案、读尾预算与轮数回退、真空区补压（**没有压缩基线就不补**）、相关记忆块选取与渲染 | [`backend/engine/context`](../../../kernel/context/README.md)（`context_runtime`）的 `wiring.go`（plan §2.5 把 seelebridge 的 runtime_context 列为该域目标）；本包 `runtime_context.go` 保留**组件工厂**（把宿主 limits / completer / 会话上下文存储 / 窗口策略接成 `seelectx.*` 与 `seelexctx.*` 的构造参数）与五个一行转发。域级 5 条新用例（旋钮零值 / 三条 nil 理由 / 轮数回退 / 无基线不补帧 / 记忆块选取），既有宿主级用例一行未改 |
| P21-plan-branch-routing | **域方法随类型走**第二十九片（历史记录）：Plan **分支路由**三条判据曾下沉到 `backend/tool/plan` | 该包与内部 Plan 执行器已在 2026-10-17 随“plan_* 工具面退役”整体删除；节点会话号派生保留在 `backend/tool/node/session_id.go`，稳定哈希原语收敛到 `internal/stablehash` |
| P21-project-scoped-names | **域方法随类型走**第三十片（**去重**）：项目作用域工具名单**两份实现并成一份**——`Router.Register` 里的六个名字字面量与装配层 `isProjectScopedTool` 的 switch 是同一份名单；现在名字与判据同处工具注册域（`scoped_names.go`），注册点用常量 | [`backend/tool/registry`](../../tool/registry/README.md) 的 `scoped_names.go`；本包 `runtime_tools.go` 的 `isProjectScopedTool` 改成**同身份别名**（调用点零改动）。新增跨实现一致性用例（桩捕获注册面名字对账） |
| P21-teamwork-scope-key | **P21 收尾：端口接线去重**——团队面"会话号 → 后端 + 作用域键"的解析此前在九处各写一遍，且两处只看 `KeyFor` 的 ok、不看键分量（半截键可进入存储），`teamworkKeyFor` 又漏了 trim。判据随 `store.Key` 走（`Key.Complete`），本包只剩 `runtime_teamwork_scope.go` 的 `resolveTeamworkScope` 一格；看板域的取数判定问同一句。跨实现一致性用例（同一输入走宿主与看板域） | [`store.Key.Complete`](../../../store/README-session.md) + 本包 `runtime_teamwork_scope.go` |

**P21 收尾后的剩余面**（都不是判据）：`runtime_teamwork.go` 的 worker 宿主动作
（`RunWorker` / `workerRoleRoundSpec` / `bindWorkerProjectRoot` / `writeWorkerOutput`）、
`workunit_team_records.go` 的存/删/回灌 I/O、`runtime_teamwork_items.go` /
`workunit_assembly.go` 的端口实现与三格适配器、`runtime_context.go` 的组件工厂与
`runtime_tools.go` 的注册面——按 plan §2.5 与 workunit 端口设计文档明确留在装配处。
全部判据已下沉；装配层只允许转发或接宿主读数，同一判据出现第二份即缺陷（AGENTS §8.3）。

**下级会话作业端口（B6-2）**：`RuntimeConfig.ChildSessions` / `ChildMilestones` /
`RegisterChildSessionTools` 是声明式装配输入，`Runtime.SetChildSessionPorts` 是
Runtime 构造之后的同一组字段写入点（组合根在 store 与宿主连接就绪的时机注入）。
本包只把三者透传给 `toolreg.Deps`，不构造实现、不落盘；`Runtime.ReconcileChildSessions`
是"每回合开始对账一次"的薄转发（`toolreg.Router.ReconcileChildSessions` 的唯一实现）。
**收口片已完成**：`ports.go` 的每一段都按域归位后**文件被删除**
（R11-task 收掉 task/todolist 状态与薄转发面、R11-schedule / R11-mcp / R11-plugin / R11-node
各收掉自己的宿主转发面、收口片 R11-ports-zero 把 plan / 历史检索 / actor 边界三段并回域文件）。
`git ls-files backend/engine/assemble/ports.go` 为空即这条验收。

每片的判据都是"行为零变化"：只动"文件在哪、包叫什么、谁持有状态"，不动判定、协议与持久化格式。

## 架构图

```mermaid
flowchart TB
    ROOT["main.go 组合根"] --> RT["seelebridge.Runtime"]
    APP["application/assembly（经 contract 端口）"] --> RT

    subgraph ASSEMBLY["装配面（按域物理拆分）"]
        R1["runtime.go：拓扑序装配链 + Shutdown 逆序关停"]
        R2["runtime_tools / runtime_plan / runtime_context"]
        R3["runtime_account / runtime_session / runtime_deps"]
        R4["runtime_computer / runtime_role_*"]
        R5["runtime_goal_tl：已随 TL 删除"]
    end

    subgraph DOMAIN["子包（域实现）"]
        D1["security · fs · tools"]
        D2["plan · node · fork · scheduler · task"]
        D3["session · worktree · account"]
        D4["mcp · plugin · search"]
        D5["internal/actor · mapper · model · stream · telemetry · config · docker"]
    end

    SEELE["Seele runtime<br/>agent · session · tools · workplan · accountpool"]

    RT --> ASSEMBLY
    RT --> DOMAIN
    D1 --> SEELE
    D2 --> SEELE
    D3 --> SEELE
    D4 --> SEELE
```

## 文件结构

根目录保留组合根骨架 + 端口文件 + 按层装配文件（薄桥形态，装配域物理拆分）：

本轮 teammate 会话/收口硬化新增的宿主面：

- `runtime_agent_conversation.go`：main/subagent/teammate 统一
  `View/Chat/Recover` 的执行侧适配器；teammate 只接受 WorkItem Session，不提供长期角色私聊。
- `runtime_workitem_execution.go`：WorkItem 详情与 teammate 进度页共用的
  `WorkItemExecutionView` 唯一 adapter。
- `runtime_teammate_inspection.go`：当前 WorkItem、base/effective prompt、安全插件能力、

历史 subagent / teammate 会话续聊按**当前代码路径**重建提示词，而不是复用存档里的旧
`SystemPrompt`：teammate 使用当前角色提示词 + 当前 Plugins 的技能目录；subagent
重新挂载当前节点 charter / skill blocks。历史正文仍按原记录投影，不重写用户与
assistant 消息字节。

**角色技能目录与装配提示（2026-12-20）**：`runtime_plugin_face.go` 的
`TeammateSkillCatalog/TeammateSystemPrompt` 用 `skill.Registry.PluginSkillsFor` 渲染角色装配
插件集合的技能目录，目录尾句走 `prompt_layer.RenderRoleSkillCatalog`（与主代理目录同源条目
格式，但声明技能属于本角色装配插件集合、`switch_plugin` 不可用），再追加
`roleSkillAssemblyNote`：明确“不能切插件，但任务匹配时应调用 `skill_activate` 激活并按正文
执行，address/root 只用于定位资源”。角色 note 与目录尾句不得互相矛盾（不得声称 active plugin
或 `switch_plugin changes the list`）；`skill_activate` 在委派面可见且按同一装配集合解析。
  limit 与权限向量的只读聚合。
> **B10b–e 变更（2026-12-13）**：原 teamwork 执行面（`runtime_teamwork*`、`teamwork_*`）、子进程派发（`runtime_subagent*`、`runtime_subsession_spawner.go`、`runtime_node.go`）与 `workunit` 宿主生命周期装配（`workunit_assembly.go` / `workunit_node.go` / `workunit_team.go` / `runtime_unit_recovery.go`）已整体下线删除，下级会话统一由 hub 与 `backend/tool/registry` 作业契约接管。

| 文件 | 职责 |
|---|---|
| `runtime.go` | 组合根骨架：RuntimeConfig/Runtime 结构体 + NewRuntime（拓扑序装配链）+ Shutdown（生命周期逆序关停）+ 主会话装配 |
| `runtime_direct_tool.go` | `DispatchVisibleTool`：把 `/tool <JSON>` 的已准入调用接到模型工具同一条注册表、权限门、会话 hooks 与 telemetry 边界；Application 仍负责准入和落盘。 |
| `runtime_history.go` | 历史检索端口的宿主面（M5-R11 收口片从 `ports.go` 原样搬来）：`SearchHistory` 的装配（会话上下文存储当栈源 + 事件库路由当数据源）与两条未装配判据 |
| `runtime_visibility.go` | actor 消息边界（M5-R11 收口片从 `ports.go` 原样搬来）：`RuntimeVisibilityProjection` / `ParentEvidenceProjection` 两个跨层别名 + `SetRuntimeVisibilityProjection` / `SetParentEvidenceProjection` 两个单向发布口 |
| `runtime_schedule.go` | 定时/周期任务域的宿主转发面（M5-R11-schedule 从 `ports.go` 原样搬来）：7 个 DTO 别名 + 9 个 `Runtime` 公开方法，逐行委托 [`backend/engine/schedule.State`](../../engine/schedule/README.md)（`Runtime.scheduler` 即该装配点引用） |
| `runtime_mcp.go` | MCP 域的宿主转发面（M5-R11-mcp 从 `ports.go` 原样搬来）：`MCPServer` 别名 + 11 个 `Runtime` 公开方法，逐行委托 [`backend/engine/mcp`](../../engine/mcp/README.md)（`Runtime.mcpManager`） |
| `runtime_plugin.go` | 插件域的宿主转发面（M5-R11-plugin 从 `ports.go` 原样搬来）：7 个 `Runtime` 公开方法，前六个逐行委托 [`backend/engine/plugin`](../../engine/plugin/README.md)，`WithPluginAssembly` 走共享原语 `toolreg.WithRolePlugins` |
| `runtime_task.go` | task 台账域的薄转发面（M5-R11-task-forwarder 从 `ports.go` 原样搬来）：`ledger()` + 台账/清单/批次 20 个方法 + `SetSessionWorkspace` + `RegisterTaskTerminalTools` |
| `runtime_milestones.go` | 会话里程碑读面适配（读取拓扑表里程碑清单） |
| `runtime_context.go` | 上下文**接线**（Assembler/Controller/Compressor/窗口/stack/project/memory/归档）：组件工厂 + 五个判据的一行转发（判据在域包 [`wiring.go`](../../../kernel/context/README.md)：分片预算 / 摘要器理由 / 读尾预算 / 真空区补压 / 记忆块选取） |
| `runtime_account.go` | 账号路由委托（account.Manager：选中账号/provider/限额/选择器）；**每账号上下文窗口**的取值面：`ContextWindowFor`、`SetAccountWindow`（界面「设置 → 账号」改一格，改后立刻生效）、`AccountWindows`（拷贝，诊断/对账用）——三条判据（入口过滤 / 改一格清一格 / **优先级**：账号级覆盖 > `limits.context_window` 全局 > 账号档自报值）在 P21-8 下沉到 [`backend/engine/account.WindowOverlay`](../../engine/account/README.md)，本文件只剩三个薄转发 + `account.WindowDeps` 注入。覆盖层的落盘在数据根 `runtime-limits.json`（宿主侧 [`backend/limit/overlay`](../../limit/overlay/README.md)），**不写回** `seelex.yaml` 与账号档。**路由事实注册表**（承接路由 / unpinned 去重 / 读即清）在 P21-3 下沉到 [`backend/engine/account.ServedRouteRegistry`](../../engine/account/README.md)，本文件只留 `observeRoutingNotice` / `TakeServedRoute` 两个转发。**账号的两条界面链路**也挂在这里：`RegisterAccount`（手动添加账号的热注册：先进 P2C 池、再进 `account.Manager`——顺序不能反，池注册失败时管理器不该先认下这条账号，否则列表里会出现一条永远承不了流的假条目）与 `AccountBalance`（按账号名取 `AccountSpec` 后交给 `account.QueryBalance`；未知名字报错，**不**回退到"当前选中账号"，那会让用户看到另一个账号的钱） |
| `request_log.go` | LLM 请求记录中间件（`SEELEX_REQUEST_LOG` 门控，默认关闭）：包装 Completer/StreamCompleter，把每次真实请求的 role + 内容 hash + 工具调用名按顺序写 JSONL（不落正文/参数原文），供 headless 冒烟做“请求顺序 ↔ 存储内容”匹配 |
| `runtime_deps.go` | 启动期装配结构 `RuntimeDeps` + `ApplyDeps`（一次性注入；装配点不散装单字段 setter） |
| `events_unified.go` | 统一事件库的**宿主转发面**（P21-6：B 类 llm/tool 脱敏摘要 `SummaryLog`、统一查询 `UnifiedEventReader`、话题映射与过滤判据都在 [`backend/engine/obs`](../../engine/obs/README.md) 的 `unified_events.go`）：本文件只留同身份别名 + `NewSummaryLog()` 一行 + `Runtime.UnifiedEvents` / `Runtime.UnifiedEventsRange` 两个薄转发，宿主读数只有 `HistoryRouter` 与 tracer 查询闭包两格 |

| `runtime_tools.go` | 工具注册表装配（RegistryState/内联工具）、RegisterBuiltins、可见性策略装配、Deps 闭包工厂 |
| `runtime_permission.go` | 权限门控的宿主面（`SetPermissionConfig`、全权/权限模式/桌面开关的进程级与会话级设置） |
| `runtime_computer.go` | computer use 工具族装配：`SEELEX_COMPUTER_USE` 门控 + 平台判定 + DPI 感知 + 注册（脚本面见 `../backend/tool/computer/tools*.go`） |
| `runtime_role_prompt.go` | 员工提示词的**装配读面**（P21-15：优化那一半的判据在域包 [`kernel/prompt`](../../../kernel/prompt/README.md)）：`SetRolePromptProvider`/`rolePromptFor`（ADVISOR 回合取已登记提示词，未登记回退内置；装配根在 `main.go` 注入——宿主状态，不搬）+ `OptimizeRolePrompt` 一行转发（把 completer 接成“一次无工具回合”与模型名两格读数） |
| ~~`runtime_goal_tl.go`~~（已删除） | 已随 TL/ADVISOR 删除（2026-10-17），不再有 evaluator 装配面 |
| `strings.go` | 装配层自己的零散字符串助手（`stringPtr` / `truncateRunes`） |
| `runtime_session.go` | 主会话绑定状态（sessionBindings：ctxStore/historyRouter/mainHistory/project/turnArchiver/sessionID）+ merge-back 内部方法 |

### workunit：工作单元收尾分类与契约

契约与收尾分类已下沉到 [`backend/workunit`](../../workunit/README.md)（`Persistence` / `Kind` / `ClassifyFinish` / `Jobs` / `ErrNestedSubagentForbidden` / `ClipPreview`）；原进程内执行面宿主与单元记录装配文件（`workunit_assembly.go` / `workunit_node.go` / `workunit_team.go` / `workunit_team_records.go` / `runtime_unit_recovery.go`）已随 B10b–e 删除。

层与层之间唯一的差别是**读数**（身份 / 会话路径 / 策略 / 归属）与**装配**（装哪几格）；
两条链的跨层一致性由 `workunit_chain_test.go` / `workunit_single_path_test.go` 钉住，
"实现里没有第二份 + 每个实现都带编译期断言"由 `e2e/workunit_ports_test.go` 的机械门禁钉住
（该门禁**按包名 + 标记定位**文件，因此本域继续下沉时它不需要跟着改路径）。

## 配置容错

`NewRuntime` 使用 `config.LoadTolerant` 加载账号配置：`accounts.yaml` 解析
失败或未配置任何角色时自动退回内置兜底账号并继续装配，同时把原始错误记录为
启动警告（`Runtime.StartupWarnings()`），由装配层展示给用户；应用不再因账号
配置损坏而启动即退出。

## 子包结构

`seelebridge` 根包是组合根 + 端口文件；领域实现按模块下沉到子包：

| 子包 | 内容 |
|---|---|
| `security/` | `ProjectScope` 项目根 containment + `CommandSandbox` shell 隔离（见 `../backend/limit/gate/README.md`） |
| `fs/` | `FileSystem` 文件系统 actor（写路径分片串行化，见 `../backend/tool/io/fs/README.md`） |
| `task/` | `TaskRegistry` actor、`TaskRecord`/`TodoItem` 共享 DTO、`TaskTerminalProvider`/`Tools`（见 `../backend/tool/task/README.md`） |
| `worktree/` | 子代理 worktree 生命周期管理器（见 `../backend/tool/worktree/README.md`） |
| `account/` | 账号装配与选择：ClientFor/RegisterAccounts/ResolveForBranch/ForRole/ByName（见 `../backend/engine/account/README.md`） |
| `mcp/` | MCP 服务器生命周期 Manager：provider 懒创建/breaker/lazy 登记/工具重挂载（见 `../backend/engine/mcp/README.md`） |
| `plugin/` | 插件 include/exclude 可见性过滤 Manager（见 `../backend/engine/plugin/README.md`） |
| `scheduler/` | 定时周期任务 actor：白名单命令/prompt 任务/状态快照（见 `../backend/engine/schedule/README.md`） |
| `tools/` | scoped 工具 Router、`RegistryState`（内联工具+权限门控）、websearch、computer use 原语与工具面（2026-10-16 整包归位 `backend/tool/registry`，见 `../backend/tool/registry/README.md`；computer use 面见 `../backend/tool/computer/README.md`） |
| `internal/model/` | 各域共享的纯类型层（`AccountSpec`/`AccountRole`/`SceneScope`，无运行时依赖） |
| `internal/actor/` | 单消费者 actor 底座（有界命令通道 + 串行 handler + 幂等 Close；task/session 等 mailbox actor 复用，见 `../internal/actor/README.md`） |
| ~~`internal/mapper/`~~ | **已删除（2026-10-16，M4-T2）**：运行态结构 ↔ `contract/dto` 的无业务转换只有 `toolEventToDTO` 一处、唯一调用方是 `runtime_live.go`，已就地内联（plan §2.10 要求删该包） |
| `internal/config/` | 简化账号 YAML 加载（`Config`/`AccountLimits`/`Load`） |
| `internal/docker/` | Docker 守护进程自动恢复（探针/daemon-down 判定/恢复提示，见 `../internal/docker/README.md`） |
| `internal/stream/` | 流式账号 Completer 适配（`NewStreamingCompleter`） |
| `internal/telemetry/` | 内存遥测追踪器/生命周期钩子/诊断钩子/`Chain` 组合器/`SummaryHook` 脱敏摘要构造（见 `../internal/telemetry/README.md`） |

根包对子包保持单向依赖；子包禁止 import seelebridge 根包，跨域协作一律走
Deps 闭包或端口接口注入（`node.Coordinator`、`fork.Tool`、`tools.Router`、
`mcp.Manager` 均为先例）。公开 DTO 统一走 `contract/dto`。

根包只保留少量跨域**类型别名**（`ports.go`/`runtime.go`：`Account`、`MCPServer`、
`NodeWorktree`/`NodeWorktreeInfo`、`ScheduledTask*`、`RuntimeVisibilityProjection`、
`ParentEvidenceProjection`）；域类型由消费方直接 import 子包
（`task.TaskRecord`、`plan.PlanEdge`、`security.CommandSandbox` 等），**不再有
`*_aliases.go` 重导出层**。
子包遵循"域组件禁止 import seelebridge 根包"的依赖规则，根包→子包单向依赖。

## Runtime 生命周期

1. `NewRuntime` 加载账号并注册进 `accountpool.P2CPool[agent.Completer]`，装配
   `bridge.NewAccountCompleter`（同步）与 `streamingAccountCompleter`（流式，
   租约覆盖整条流），初始化 scope 和 MCP 状态。
2. `RegisterBuiltins` 注册 scoped tools 与 task 工具 provider；不能同时
   暴露绕过 scope 的同名原始工具。
3. Application 通过 `BindProjectRoot`（进程默认根）与 `BindProjectRootFor`
   （逐会话根）限定工具范围；工具按执行 ctx 的会话键解析项目根，后台/并行
   会话各用自己的项目（见「ProjectScope 与 PathGate」）。
4. Plugin Manager 调用 Define/Activate 维护 include/exclude 可见性快照；
   每次请求经 `bridge.WithVisibilityPolicy` 过滤可见工具集。
5. Tool/Plan 执行事实经 `planEventSink`（`event.Sink`）投影为
   `PlanNodeEvent`，订阅者（Application）实时更新 Plan 状态与前端快照。
6. `Shutdown` 关闭 MCP、账号池和后台资源。

权限 v2（S2）起判定只有一份：`backend/tool/registry` 的 `PermissionGate` 把
`permission.Gate.Policy` 设为上游 `defaultpolicy.Judge`（`Enforcer` 置 nil），
`Env` 的可写根 / 目标解析由本包注入（`toolreg.PathFactsFor(r.scopedToolsDeps())`，
与工具 handler 同一份 `ProjectScope` + `resolveScopedPath`）。主会话档位
（`manual` / `edit` / `auto` / `full`）经 `MigrateLegacyTier` 折成四模式；旧配置
`permission.mode: full_access`（"整套权限系统关闭"）仍按完全访问生效。
`Runtime.SetPermissionTierFor(sessionID, tier)` 按会话切换；`full` 只对主代理面生效，
被委派面（subagent / teammate / worker）按派发 mandate（`workspace_write × never` +
worktree 根）判定，越界直接拒绝、零审批卡。`SetFullAccess*` / `FullAccessFor` 保留为
兼容壳（`true ⇔ full`、`false ⇔ manual`）。**过渡期注意**：旧的组表 / 主体表 / 档位向量 /
规则表已不参与判定（S3 删除），因此 `permission.rules` 里的 deny/ask 在 S2 期间是惰性的。

主 Session 可通过 `AttachHistoryRouter` 独立装配 `store.DurableHistory`；指定恢复 ID 时 `NewMainSessionWithID` 同时用它作为框架 Session identity 和 durable key。该路径不读取或覆盖 `SessionContextStore` 的 application state blob。

主会话在 seelebridge 侧按**会话槽化**：每个逻辑会话一个独立
`sessionBundle`（独立 `session.Session`、锁与会话绑定状态），
`NewMainSessionWithID` 新建/登记对应会话的 bundle，切换会话不销毁其它
会话的驻留 Session 与 context store（互不串写）；`Session()`/
`MainSessionID()` 按当前激活会话路由。跨会话共享装配（存储 Router、
轮次归档器、项目知识提供者）保留进程级单例（决策契约见
`docs/research/2026-08-24-session-resource-granularity.md` §决策契约；
fork 子会话深拷贝 = 新建 bundle + 数据面拷贝，不共享实例句柄）。

主会话装配器按前缀缓存链路接线（context-prefix-chain，任务 A）：project →
memory → 稳定前缀栈（skill/compact）→ WorkingHistory（累积 context）→
动态尾部栈（task/历史 plan 投影）；节点子代理继承路径仍使用完整栈块集合
（`stackBlocks` 兼容入口），不受主链路顺序影响。

冷恢复一致性：`DurableHistory` 尾窗 Load 触发的真空区补压只在会话已有
`CompactStack` 压缩基线时执行（栈顶之后确有未覆盖区间才补帧）；**从未压缩
过的会话恢复时不凭空生成合成摘要帧**，保证恢复后首请求与“未重启继续运行”
的上下文逐条一致（headless 双进程回归见
	[`headless_restore_prefix_probe_test.go`](../../../test/headless_restore_prefix_probe_test.go)）。

尾窗预算的边界（`windowTailBudget`）：它只决定「从磁盘读哪些分片」的宽度，
不是压缩保留前缀的口径（那走 `WindowConfig.RetainedContextTokens` 的
min(token1, token2)）；同时它也是真空区补压的唯一触发点。应用层每次请求装配
都会经 `ReplaceHistoryFor` → `PrepareNextLoad` 抢先装载（会话忙时的延迟安装
也在下一个 Run 前补装），因此尾窗分支只在「没有装配抢先装载的 Run」上决定
模型可见历史。

子代理节点通过 `SceneScope.Role == RoleSubAgent` 识别。工具 middleware 发布 `running/success/error`，worktree 编排发布 `worktree_creating/rebasing/merging`；阶段事实沿用 Plan binding，并在存在 session ID 时写入 `agent.runtime` Location。

## ProjectScope（项目根 containment）

ProjectScope 先把用户路径解析为 canonical absolute target，再验证它位于绑定 root。read 需要目标存在；write 允许目标尚不存在但父级必须安全；workdir 必须是目录。「项目内哪些操作仍需审批」是策略边界，由 `seele.yaml` 的 LMRW 规则经 Seele 的权限 gate 判定（旧的 `PathGate` 无调用点，已于 2026-10-01 作为死代码退场）。

项目根按**会话键**分格（`ProjectScope.BindFor` + `BindProjectRootFor`）：工具从执行
ctx 取会话键（`tools.Deps.SessionKey` = telemetry 会话 ID），只解析该会话自己的根；
会话键未绑定时回退进程默认根（当前视图会话）。这条口径是「工作区污染」的修复：
此前根是纯进程级，后台会话（`SubmitToSession`/冷恢复续跑）会借用视图会话的项目根，
把文件写进别的项目。**尚未按会话路由的消费方**：子代理 worktree 与 PathGuard 仍读
进程默认根（`worktree_manager` 的 `Root` 闭包），因此
`Runtime.PerSessionExecution()` 仍返回 false。

teammate 跨进程委派时，`workerSiteWorktree` 复用这里的同一份判据：Work Item
注册表命中则返回其绝对现场，否则回退主会话项目根。该结果写入
`SubsessionSpawnRequest.Worktree`，与进程内 `bindWorkerProjectRoot` 使用同一个
`workItemScenePath` / `ProjectScope.RootFor`，不在 spec 路径另造一套命名或路径映射。

二者不能互相替代：scope 防越界，gate 表达策略。

scoped shell 在 POSIX 使用 bash/sh；Windows 使用系统 PowerShell 的绝对路径，并强制 `-NoProfile -NonInteractive`，避免 PATH 命中 WSL shim、用户 profile 或交互启动导致工具超时。所有平台都把 `cmd.Dir` 固定为 ProjectScope 解析后的目录。

Windows GUI 构建还会以 `SysProcAttr.HideWindow` 启动 scoped shell，避免每次 `bash` 工具调用闪现命令行窗口；若已安装 Git for Windows，优先使用其 `bash.exe`，使 `pwd && ls -la` 等模型常用 Bash 语义可直接执行；否则才回退到系统 PowerShell/cmd。stdout、stderr 与退出码仍通过工具结果返回。

### 子代理执行域（Plan 执行器已退役）

内部 Plan 执行器、`plan_*` 工具面、分支绑定、replan 护栏与审批门已在
2026-10-17 整体删除。当前 `Runtime` 只保留：

- `agentFactory`：`bridge.NewAgentFactory` 构造的子代理会话工厂（fork 与
  workunit 共用）；
- `subagentPolicy`：effort 档位写入的子代理数量/并发/循环上限（会话级槽 +
  进程默认槽，见 `runtime_subagent.go`）；
- `nodeDeps`：节点作用域、worktree 三件套、会话注册/终态、父证据、
  merge-back、PromptBlocks 与 Tracer 的闭包注入。

`contract/ports.go` 只保留 `SetSubagentPolicy` / `SetSubagentPolicyFor`；
历史 Plan 的只读投影仍在 `application/assembly/plan_tools.go`，但不再有执行入口。

### 子代理上下文继承与重试复用

**上下文继承（缓存友好）**：节点子代理会话经 `nodeScopeAssembler` 合并节点
块（charter/skills）外，还继承主代理的稳定上下文块——project（项目语义）、
stack（now using 栈顶）与按当前查询召回的 memory——插在节点块之前。这些
块在同一会话内内容稳定，模型请求前缀可命中 DeepSeek 硬盘缓存；同时子代理
能读到主代理的项目知识/任务栈/相关记忆，不再只有 goal + 父证据。

**重试状态（B3 生产者）**：`bindSubagentTask` 重新命中既有 task 时，终态
（completed/failed）重开为 `retry`（`RetryCount` 自增，worktable 显示
`RETRY n`），节点真正启动时再转 `running`（计数保留）。`validateTaskTransition`
允许终态 → retry，禁止 retry → queued/pending（避免 re-fork 注册树节点时
覆盖重试计数）。

**结果复用（省 token）**：若结果返回失败需要重试（`final_output` 被截断或
`read_tool_result` 失败），且全部子代理都命中“既有已完成 task + 子代理树
保留完整输出”（`subagentTree.summaryFor`），这一批**照常登记成作业**但执行体立刻把
已保存输出写进各自正文并合成 `done`——不重跑（省 token），也不破“调用即返回句柄”
这条契约；task 经 retry 计数后回到 completed。只有全部命中才走复用；部分命中仍整体
重跑（保守策略，避免 DAG 混合状态）。

## Subagent policy

`Runtime.RegisterBuiltins` registers the team `goal_*` tools;
`plan_load/plan_run/plan_status/plan_clear/plan_validate/plan_export` are not
registered. 旧 `subagents_*` / `subagent_*` 执行面已在 B10a 删除。`SubagentPolicy` only constrains workunit execution
(node/task limits, loop/output caps). There is no mandatory planning preflight,
no Plan approval gate and no replan guard; normal requests enter the primary
ReAct loop directly.

Medium, High, and Max no longer create a mandatory planning preflight. Their
`SubagentPolicy` only constrains workunit execution. Normal
requests enter the primary ReAct loop directly, so no planning authority
envelope is injected into user input. 历史 Plan
只作为只读清单显示；实际工作由正常项目作用域工具与跨进程子会话完成。

每条子代理执行携带节点作用域（node/branch/role/workspace/task）。节点账号选择
按 role 与 branchID 种子确定性解析，不共享主链路租约，避免并发分支互相挤占。

## 兼容性原则

- 上游 Seele 已有能力优先薄适配，不复制实现；新代码只依赖新根模块
  （agent/session/tools/workplan/seelectx/accountpool/event/telemetry/errors）。
- 上游类型只在 bridge 内集中出现；Application/frontend 使用自己的 DTO。
- 升级 Seele tag 时先运行本包测试，重点审查 Tool schema、Session 装配、
  WorkPlan 事件投影、MCP 和账号池 API。

## Review 指南

- 是否存在未经过 ProjectScope 的文件/shell 工具。
- Windows shell 是否继续使用显式系统路径和 non-interactive 参数，超时后是否能终止。
- bind/unbind 是否对并发 tool call 有确定快照语义。
- plan provider 是否只装饰 schema，不替换 framework handler。
- 流式租约是否覆盖整条流（EOF/错误/Close 均幂等释放），规划回合是否使用独立 Completer 实例。
- 节点账号/作用域是否按 binding 隔离，确定性 hash 是否稳定。
- MCP attach/detach 失败是否留下半连接状态或 goroutine。
- 配置 fallback 是否可能选择 disabled/错误 role 账号。
- 窗口配置键（`rounds`/`min_rounds`/`max_rounds`）是否被误当成压缩保留前缀的口径——轮数只作用于框架侧窗口与主会话冷读分片宽度，保留前缀只由 token 规则 min(token1, token2) 决定。
- Full Access 是否仍是 manual 基线上的可逆覆盖，且开启时 Application 会释放已经等待的审批请求。
- task 台账判据是否只存在于 `kernel/task.Ledger`：`ports.go` 只留一行式
  薄转发（`r.ledger()`），Runtime 不再持有 `sessionTaskSnapshots`/
  `currentTaskSessionID`/`sessionBatches`，也不得复制分区/身份/批次判据。

## 测试

```text
go test ./backend/engine/assemble -count=1 -timeout=120s
go vet ./backend/engine/assemble
go test -race ./backend/engine/assemble -count=1
```

task 台账的端到端保真用例留在本包（`task_partition_test.go`、
`task_add_session_scope_test.go`、`worktable_{global_scope,session_axis,ledger_identity}_test.go`）：
它们经 `NewRuntime` 走真实注册表与薄转发，域级端口契约用例在
[`kernel/task`](../../../kernel/task/README.md)（`ledger_test.go`）。

## Runtime-owned projections

Runtime accepts value copies of Application visibility and parent-evidence
projections. Tool visibility and subagent prompt assembly read those local
copies only; neither path calls Application or the main session. Node
merge-back updates the parent-evidence projection and registers a structured
`NodeSemanticResult`; child outputs return to the parent as tool results after
the worktree merge. A fixed-capacity Runtime mailbox remains as a bounded
buffer (full mailbox only increments a diagnostic count and never blocks a
child agent) and Application drains it by discarding the content — mailbox
content never enters engine history, the visible conversation, or storage.

项目边界重点在 `project_scope_test.go`/`runtime_test.go`，Plan 内核在
`runtime_subagent_resume_test.go`，账号池/流式租约在 `runtime_account_test.go`/
`internal/stream/stream_test.go`，流式端到端在 `stream_integration_test.go`。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### attachment_live_smoke_test.go

- `func TestAttachmentShapeLiveSmoke(t *testing.T)`
- `func solidPNG(width, height int, fill color.RGBA) ([]byte, error)` — solidPNG 合成一张纯色 PNG：内容已知、判据可判，避免把「截图恰好糊了」算成模型失明。
- `func postChatCompletions(spec model.AccountSpec, messages []types.Message, maxTokens int) (int, string, string, string, error)` — postChatCompletions 用 Seele 自己的消息形状组请求：messages 逐个走
- `func postAnthropicDocument(spec model.AccountSpec, mediaType string, payload []byte, question string) (int, string, string, string, error)` — postAnthropicDocument 发射与 Seele Anthropic 策略一致的 document block
- `func postJSON(url string, headers map[string]string, envelope any) ([]byte, int, string, error)` — postJSON 返回 (响应体, HTTP 状态, 错误体, 传输错误)：4xx/5xx 不算传输错误，
- `func uploadImage(spec model.AccountSpec, filename, mime string, payload []byte) (string, string, error)` — uploadImage 走 Files API 上传一张图片：purpose 只能是 user_data（其余取值实测被拒）。
- `func deleteFile(spec model.AccountSpec, fileID string) (int, string, error)` — deleteFile 清理上传件：探针不该在别人的账号里留垃圾。
- `func postAnthropicImage(spec model.AccountSpec, mediaType string, payload []byte, question string) (int, string, string, string, error)` — postAnthropicImage 走 /anthropic 的 image 块（source.type=base64 + media_type）。

### cold_restore_compaction_context_probe_test.go

- `func restoreProbeReply() string` — restoreProbeReply 是确定性 completer 给出的"厚摘要"（小节骨架 + 可辨识正文）。
- `func restoreProbeBoot(t *testing.T, root string, resume bool) *restoreProbeFixture` — restoreProbeBoot 在同一份 root 上装配 Runtime（重启前 / 重启后各一次）。
- `func (fixture *restoreProbeFixture) calls() int`
- `func roundMessages(n, answerChars int) []types.Message` — roundMessages 造 n 个完整协议单元（user + 大 assistant，答复里带判据串）。同一批
- `func modelVisibleCompactBlock(record store.SessionContextRecord) string` — modelVisibleCompactBlock 返回重启后**模型真能看到**的压缩上下文块正文
- `func dumpProbeReport(t *testing.T, text string)`
- `func pointer(value string) *string`
- `func TestRestoreProbeModelSeesNoPriorContent(t *testing.T)`
- `func clipMiddle(value string, limit int) string` — clipMiddle 把过长正文折成"头 + 尾"，让日志可读（探针现场已另有完整落盘）。

### custom_role_live_probe_test.go

- `func TestCustomRoleLiveProbe(t *testing.T)` — TestCustomRoleLiveProbe 是 provider role 能力实验（默认跳过）：
- `func customRoleProbeLoggedRoles(path string) ([][]string, error)`

### docker_test.go

- `func requireDockerRecoveryEnv(t *testing.T)` — requireDockerRecoveryEnv 跳过依赖 daemon 状态的恢复测试：测试前提是
- `func fakeDockerCLI(t *testing.T, dir string) string` — fakeDockerCLI 写一个假 docker 脚本：首次 info 报 daemon-down（匹配恢复
- `func TestScopedBashDockerRecoveryRetries(t *testing.T)` — TestScopedBashDockerRecoveryRetries 端到端：bash 命令失败且匹配
- `func TestScopedBashDockerRecoveryFailsWithHint(t *testing.T)` — TestScopedBashDockerRecoveryFailsWithHint 恢复后重跑仍失败 → 附带恢复
- `func TestScopedBashDockerRecoveryDisabled(t *testing.T)` — TestScopedBashDockerRecoveryDisabled 配置关闭自动恢复 → 原样返回失败。

### engine_port_session_tag_test.go

- `func (engine *captureReactorEngine) ChatStream(ctx context.Context, _ string, _ func(string)) (string, error)`
- `func (*captureReactorEngine) History() []types.Message`
- `func (*captureReactorEngine) ClearHistory()`
- `func (engine *captureReactorEngine) SessionID() string`
- `func (*captureReactorEngine) SetSystemPrompt(string)`
- `func (*captureReactorEngine) SetMaxLoops(int)`
- `func (*captureReactorEngine) AppendHistory(types.Message)`
- `func TestEnginePortInjectsTelemetrySessionID(t *testing.T)` — TestEnginePortInjectsTelemetrySessionID（G1/M8 回归）：EnginePort 的会话
- `func emitTaggedLLMUsage(t *testing.T, hook frameworktelemetry.Hook, sessionID string, input, output int)` — emitTaggedLLMUsage 经完整生产链（LifecycleHook + SessionTagHook）产生一次
- `func TestSessionTokenCountUsesSessionTaggedEvents(t *testing.T)` — TestSessionTokenCountUsesSessionTaggedEvents（INV-T1/T2 生产面）：公共

### events_unified.go

- `func NewSummaryLog() *SummaryLog` — NewSummaryLog 创建摘要统一日志（域包实现）。
- `func (r *Runtime) unifiedEvents() *obs.UnifiedEvents` — unifiedEvents 装配一次查询的域句柄：Router 与 Live 都在调用时取读数，
- `func (r *Runtime) UnifiedEvents(ctx context.Context, sessionID, nodeID string, limit int) (UnifiedEventView, error)` — UnifiedEvents 按 sessionID/nodeID 查询统一事件视图（域包 `UnifiedEvents.Query`）。
- `func (r *Runtime) UnifiedEventsRange(ctx context.Context, sessionID, nodeID string, fromSeq, toSeq uint64, limit int) (UnifiedEventView, error)` — UnifiedEventsRange 按 Seq 区间查询统一事件视图（域包 `UnifiedEvents.QueryRange`）。

### events_unified_test.go

- `func TestUnifiedEventsEndToEndPersistsSummaryAndMergesFacts(t *testing.T)` — TestUnifiedEventsEndToEndPersistsSummaryAndMergesFacts 验证统一事件库的
- `func TestUnifiedEventsRequiresRouter(t *testing.T)` — TestUnifiedEventsRequiresRouter 验证未装配 store Router 时统一查询返回可读错误

### glob_guard_test.go

- `func TestGlobSkipsHeavyDirs(t *testing.T)` — TestGlobSkipsHeavyDirs 验证 glob 遍历跳过重目录（node_modules/dist 等）

### image_live_smoke_test.go

- `func TestEngineImageLiveSmoke(t *testing.T)`
- `func askWithImage(t *testing.T, specs []model.AccountSpec, question string, pngBytes []byte, width, height int) string` — askWithImage 用引擎侧消息模型（types.Message.Images）向真实 provider 提问，
- `func syntheticStripes(fills []color.RGBA) ([]byte, int, int)` — syntheticStripes 生成一条等宽色带图，返回 PNG 字节与尺寸。
- `func assertColorOrder(t *testing.T, reply string, palette []struct { label string words []string fill color.RGBA })` — assertColorOrder 断言回答里四个颜色词的出现顺序与出题顺序一致。
- `func mentionsTitle(reply, title string) bool` — mentionsTitle 判断回答是否提到窗口标题：先整体匹配，再退化到最长前缀片段。

### imageattach_live_smoke_test.go

- `func TestImageAttachLiveSmoke(t *testing.T)`
- `func askThroughWrapper( t *testing.T, specs []model.AccountSpec, registry *imageattach.Registry, loader func(context.Context, string) (types.FilePart, error), question string, ) string` — askThroughWrapper 用 imageattach.Wrapper 包装真实账号客户端提问，返回首个成功回答。
- `func (c *countingCompleter) Complete(ctx context.Context, messages []types.Message, tools []types.Tool) (types.Message, error)`

### limits_live_smoke_test.go

- `func TestSeelexLimitsLiveSmoke(t *testing.T)`

### mcp_integration_test.go

- `func TestBreakerEventsChannel(t *testing.T)`
- `func TestMCPStackInitialized(t *testing.T)`
- `func TestListenBreakerIntegration(t *testing.T)`
- `func TestMCPStackSnapshotProvider(t *testing.T)`
- `func TestAttachMCPStackCreated(t *testing.T)`
- `func TestMCPStackConcurrent(t *testing.T)`
- `func TestMCPStackPersistence(t *testing.T)`
- `func TestMCPStackMultiServer(t *testing.T)`
- `func TestBreakerEventsReadonly(t *testing.T)`

### mcp_provider_test.go

- `func TestMCPFakeProviderState(t *testing.T)` — TestMCPFakeProviderState 验证 MCP 以 tools.ToolProvider 形态接入注册表后的
- `func TestMCPRuntimeLifecycleState(t *testing.T)` — TestMCPRuntimeLifecycleState 验证 seelebridge 侧的 MCP 生命周期状态：
- `func TestMCPLazyRegistrationDoesNotConnect(t *testing.T)` — TestMCPLazyRegistrationDoesNotConnect 验证冷启动契约：登记配置不连接、
- `func TestMCPProviderNameRegistered(t *testing.T)` — TestMCPProviderNameRegistered 验证 MCP provider 以固定名称 "mcp" 实现

### node_test_helpers_test.go

- `func newTestRouter(t testing.TB) *store.Router` — newTestRouter 创建 JSON 后端测试 Router（事件库落盘目标）。
- `func newScriptedNodeCompleter(reply string) *scriptedNodeCompleter`
- `func (c *scriptedNodeCompleter) Complete(ctx context.Context, messages []types.Message, tools []types.Tool) (types.Message, error)`
- `func newTestRuntimeWithSubagents(t testing.TB) *Runtime` — newTestRuntimeWithSubagents 构造带两个子代理账号的测试 Runtime。
- `func injectScriptedCompleters(t *testing.T, runtime *Runtime, completers map[string]agent.Completer)` — injectScriptedCompleters 用确定性 completer 替换账号池（不发起网络调用）。
- `func cloneMessages(messages []types.Message) []types.Message`
- `func cloneTools(tools []types.Tool) []types.Tool`
- `func joinMessageContents(messages []types.Message) string`
- `func toolNamesFromTypes(tools []types.Tool) []string`
- `func containsName(names []string, want string) bool`

### replay_live_broken_chain_probe_test.go

- `func TestReplayProbeBrokenToolChainShape(t *testing.T)`

### replay_live_shape_probe_test.go

- `func probeText(text string) *string`
- `func probeHistory(targetTokens int, leadingSystem string) []types.Message` — probeHistory 造一段约 targetTokens 的历史（按英文 4 字符/token 计）。
- `func TestReplayProbeShape(t *testing.T)`
- `func probeEnvPath(key, fallback string) string`

### review_files.go

- `func RegisterReviewFilesTool(runtime *Runtime, port ReviewFilesPort)` — RegisterReviewFilesTool 把 show_files 注册进 Runtime 工具面（形状见域包）。

### review_files_test.go

- `func (port *fakeReviewFilesPort) RequestFileReview(_ context.Context, files []dto.ReviewFileRef) (dto.ReviewRequest, error)`
- `func dispatchShowFiles(t *testing.T, port ReviewFilesPort, args string) (string, error)`
- `func TestShowFilesBatchCapIsAnExplicitError(t *testing.T)` — TestShowFilesBatchCapIsAnExplicitError：一次调用 = 一次批处理召唤，超限**显式
- `func TestShowFilesAtCapReachesPort(t *testing.T)` — TestShowFilesAtCapReachesPort：恰好 10 份是允许的（上限是闭区间）。
- `func TestShowFilesRejectsEmptyList(t *testing.T)` — TestShowFilesRejectsEmptyList：空清单是形状错误（"一次调用 = 一次批处理召唤"）。
- `func TestShowFilesReceiptReportsRequestedOpenedAndSkipped(t *testing.T)` — TestShowFilesReceiptReportsRequestedOpenedAndSkipped：返回值必须回契约（工具结果
- `func TestShowFilesPropagatesPortError(t *testing.T)` — TestShowFilesPropagatesPortError：落点失败原样上抛（例如工作区未绑定），不吞成

### runtime.go

- `func (r *Runtime) MainSessionID() string` — MainSessionID 返回当前主会话 ID（压缩帧 SegmentID 溯源；空 = 未创建）。
- `func (r *Runtime) SetTurnArchiver(archiver seelexctx.TurnArchiver)` — SetTurnArchiver 注入压缩轮次原文归档实现（application 层持久化通道）。
- `func NewRuntime(cfg RuntimeConfig) (*Runtime, error)`
- `func (r *Runtime) Agent() *agent.Agent` — Agent returns the framework object used by session assembly.
- `func (r *Runtime) Session() *session.Session` — Session 返回当前主会话（尚未创建时返回 nil）。
- `func (r *Runtime) NewMainSession(hooks *session.LoopHooks) (*session.Session, error)` — NewMainSession 按新装配模型（session.NewSession）构造主会话。
- `func (r *Runtime) NewMainSessionWithID(sessionID string, hooks *session.LoopHooks) (*session.Session, error)` — NewMainSessionWithID keeps the framework Session identity aligned with the
- `func (r *Runtime) AttachHistoryRouter(router *store.Router)` — AttachHistoryRouter installs the provider-history plane independently from
- `func (r *Runtime) HistoryRouter() *store.Router` — HistoryRouter 返回会话存储路由（装配后只读；未装配 nil）。
- `func (r *Runtime) SessionProjectID(sessionID string) string` — SessionProjectID 解析会话绑定的项目 id（未绑定 = ""）。
- `func (r *Runtime) wrapImageAttachments()` — wrapImageAttachments 把待随图包装挂到最靠近 provider 的一层。
- `func (r *Runtime) PrepareMainSessionHistory(sessionID string, messages []types.Message) bool` — PrepareMainSessionHistory arms the Runtime-owned DurableHistory to hand the
- `func (r *Runtime) newMainSession(sessionID string, hooks *session.LoopHooks) (*session.Session, error)`
- `func (r *Runtime) sessionWorkspaceFor(sessionID string) func() string` — sessionWorkspaceFor 返回按会话 workspace 的解析闭包（framework
- `func (r *Runtime) Shutdown()`
- `func (r *Runtime) SetBashDiagnosticObserver(observer toolreg.BashDiagnosticObserver)` — SetBashDiagnosticObserver installs an optional, best-effort diagnostic
- `func (r *Runtime) Model() string`
- `func (r *Runtime) StartupWarnings() []string` — StartupWarnings 返回启动期非致命配置警告（如 accounts.yaml 解析失败、
- `func (r *Runtime) Tracer() *telemetry.MemoryTracer` — Tracer 返回遥测内存追踪器（trace 视图查询源，见 seelebridge/trace.go）。
- `func (r *Runtime) SessionTracer() *seeletelemetry.SessionTracer` — SessionTracer 返回会话过滤的 trace 查询面（M1 INV-T2：查询只含该会话
- `func (r *Runtime) CurrentSession() *session.Session` — CurrentSession 返回当前主会话（会话切换重建后依然是最新实例）。
- `func (r *Runtime) ContextWindow() int` — ContextWindow returns the effective context window of the selected account
- `func (r *Runtime) MaxOutputTokens() int` — MaxOutputTokens returns the configured maximum output for one model call.
- `func (r *Runtime) BindProjectRoot(rootPath string) error` — BindProjectRoot makes the supplied project the only root used by Seelex
- `func (r *Runtime) BindProjectRootFor(sessionID, rootPath string) error` — BindProjectRootFor 绑定指定会话自己的工具路径根（sessionID 为空 = 进程默认）。
- `func (r *Runtime) UnbindProjectRootFor(sessionID string)` — UnbindProjectRootFor 清空指定会话的工具路径根（会话解绑工作区/归档时）。
- `func (r *Runtime) PerSessionExecution() bool` — PerSessionExecution 声明宿主是否具备"逐会话执行"的全部前置条件。当前
- `func (r *Runtime) UnbindProjectRoot()` — UnbindProjectRoot makes filesystem and shell tools fail closed until a
- `func summarizeTools(tools []types.Tool) []Tool`
- `func (p runtimeBudgetProvider) ContextTokens() int`
- `func (p runtimeBudgetProvider) MaxOutputTokens() int`
- `func (s runtimeCompactStacks) CompactStackSnapshot() []store.CompactFrame`
- `func (s runtimeCompactStacks) PushCompact(frame store.CompactFrame) error`

### runtime_build.go

- `func NewRuntime(cfg RuntimeConfig) (*Runtime, error)`

### runtime_account.go

- `func (r *Runtime) accountSelector(ctx context.Context, messages []types.Message, tools []types.Tool) accountpool.AcquireRequest` — accountSelector 是主链路共享的账号选择器闭包（委托 account.Manager.Selector）。
- `func (r *Runtime) assembleCompleters() error` — assembleCompleters 构造同步与流式 completer，两者共享同一个账号选择器闭包。
- `func (r *Runtime) observeRoutingNotice(notice stream.RoutingNotice)` — observeRoutingNotice 是流式 completer 的路由事实观察者（租约路径上同步调用，必须非阻塞）。
- `func (r *Runtime) TakeServedRoute(sessionID string) (dto.ServedRoute, bool)` — TakeServedRoute 取出（并清掉）该会话最近一次请求的实际承接路由（读即清；见域包判据）。
- `func (r *Runtime) bridgeAccountCompleter() (agent.Completer, error)` — bridgeAccountCompleter 构造同步 Completer（每次 Complete 恰好一次租赁）。
- `func (r *Runtime) Accounts() []Account` — Accounts 返回账号池条目的路由摘要（按名称排序）。
- `func (r *Runtime) SetRoleAccount(role, account string) error` — SetRoleAccount 把角色默认账号推入运行时账号路由；刷新后由角色回合按
- `func (r *Runtime) RegisterAccount(spec model.AccountSpec, limits config.AccountLimits) error` — RegisterAccount 把一个新账号注册进运行时（界面「手动添加账号」的落点）：
- `func (r *Runtime) ReplaceAccount(spec model.AccountSpec, limits config.AccountLimits) error` — ReplaceAccount 用更新后的规格热替换同一账号。池条目先退租再重新注册；
- `func (r *Runtime) UnregisterAccount(name string) error` — UnregisterAccount 从运行时退租并移除账号；正在承流时池会拒绝，文件层由适配器
- `func (r *Runtime) AccountBalance(ctx context.Context, name string) (account.Balance, error)` — AccountBalance 查询指定账号此刻的余额。
- `func (r *Runtime) Provider() string` — Provider 返回当前 provider 过滤；未过滤时回退默认账号。
- `func (r *Runtime) SelectAccount(name string) bool` — SelectAccount 切换主链路选中账号；未知账号返回 false。
- `func (r *Runtime) SetSessionReasoningEffort(effort string) int` — SetSessionReasoningEffort 实现 contract.ReasoningEffortPort（窄可选
- `func (r *Runtime) SetProvider(provider string)` — SetProvider 切换 provider 过滤（非空时清除固定账号）。
- `func (r *Runtime) setSelectedAccount(name string)` — setSelectedAccount 设置选中账号（plan 分支冻结路径用）。
- `func (r *Runtime) accountSpecList() []model.AccountSpec` — accountSpecList 返回账号规格列表（委托 account.Manager）。
- `func (r *Runtime) currentAccountLimits() config.AccountLimits` — currentAccountLimits 返回当前账号限额（委托 account.Manager）。
- `func (r *Runtime) SetAccountWindow(name string, window int)` — SetAccountWindow 改一个账号的窗口覆盖（window <= 0 = 清掉这一格，回落到全局值）。
- `func (r *Runtime) AccountWindows() map[string]int` — AccountWindows 返回一份拷贝（诊断与落盘对账用；调用方改不动运行时的表）。
- `func (r *Runtime) ContextWindowFor(name string) int` — ContextWindowFor 返回指定账号**生效**的上下文窗口（优先级判据在域包）。

### runtime_account_hot_add_test.go

- `func newHotAddRuntime(t *testing.T) *Runtime` — newHotAddRuntime 摆一个只有一条 agent 账号的真实运行时。
- `func TestRegisterAccountHotAddsIntoPoolAndManager(t *testing.T)` — TestRegisterAccountHotAddsIntoPoolAndManager：注册之后账号列表里能看到它（池），
- `func TestAccountBalanceUsesCredentialFromAccountsFile(t *testing.T)` — TestAccountBalanceUsesCredentialFromAccountsFile：完整一跳——账号档里的 base_url 与
- `func TestAccountBalanceRejectsUnknownAccount(t *testing.T)` — TestAccountBalanceRejectsUnknownAccount：余额按名字查，未知名字要报错——绝不能
- `func TestAccountBalanceDispatchesToAccountDomain(t *testing.T)` — TestAccountBalanceDispatchesToAccountDomain：已知账号要走到账号域的探测（这里用
- `func TestRegisterAccountRefusesWhenPoolWouldReject(t *testing.T)` — TestRegisterAccountRefusesWhenPoolWouldReject：池层拒绝（重名）时管理器不该先认领
- `func TestReplaceAndUnregisterAccountStayInPoolAndManager(t *testing.T)`

### runtime_account_test.go

- `func TestAccountLimitsHonorDefaultsAndAccountOverrides(t *testing.T)`
- `func TestAccountLimitsRejectUnsafeValues(t *testing.T)`
- `func TestMissingAccountsUsesEnvironmentCredential(t *testing.T)`
- `func TestResolveAccountForBranchIsStableAndRoleScoped(t *testing.T)`
- `func TestRuntimeAccountsToolsAndPlugins(t *testing.T)`
- `func TestRuntimeExposesSelectedAccountLimits(t *testing.T)`
- `func TestRuntimeContextWindowOverrideFromLimits(t *testing.T)` — TestRuntimeContextWindowOverrideFromLimits 钉住「窗口可以配在 seelex.yaml」这条
- `func TestRuntimeAccountWindowPriority(t *testing.T)` — TestRuntimeAccountWindowPriority 钉住「每账号上下文窗口」（设置 → 账号）的优先级
- `func TestRuntimeLoadsGroupedAccountRoles(t *testing.T)`
- `func TestRuntimeToleratesEmptyAccountsWithWarning(t *testing.T)`
- `func TestRuntimeToleratesLegacyAccountsListWithWarning(t *testing.T)`

### runtime_async.go

- `func (r *Runtime) AsyncRunsSnapshot() []dto.AsyncRunRecord` — AsyncRunsSnapshot 返回后台执行表的探针读数，按派发顺序。
- `func (r *Runtime) AsyncRunEvents() <-chan struct` — AsyncRunEvents 返回后台执行表的变化信号口（core 的第四个生命周期消费者用它）。

### runtime_async_test.go

- `func TestAsyncPortsAreNilSafeBeforeAssembly(t *testing.T)` — Runtime 还没装配出工具路由（或整个 Runtime 为空）时，投影口必须回"没有行/没有信号"，

### runtime_bundle.go

- `func (r *Runtime) bundleFor(sessionID string) *sessionBundle` — bundleFor 返回 sessionID 对应的 bundle（不存在时新建并登记），并把
- `func (r *Runtime) activeBundle() *sessionBundle` — activeBundle 返回当前激活会话的 bundle（不存在返回 nil）。只读面

### runtime_bundle_read_lock_test.go

- `func TestSessionReadPathDoesNotTakeWriteLock(t *testing.T)` — TestSessionReadPathDoesNotTakeWriteLock 钉住 §2.14：Session()/CurrentSession()

### runtime_compaction_chapter_boundary_repro_test.go

- `func TestReproCompactionReadbackSummaryIsChapter2NotWholeFrame(t *testing.T)` — 复现「压缩成功，帧却是空骨架」。
- `func TestReproPrecomputedLocalSummaryMustNotBeRelabelledReplay(t *testing.T)` — 复现同一边界的第二半（2026-10-04 口径更新后拆成两段）：

### runtime_compaction_index.go

- `func (r *Runtime) compactionStackHandle() *context_runtime.CompactionStack` — compactionStack 返回压缩推帧接收侧的域句柄（装配点在 Runtime 构造器里，
- `func (r *Runtime) CompactionSummaryAvailable() bool` — CompactionSummaryAvailable 报告装配层压缩这次能不能拿到模型生成的读后感
- `func (r *Runtime) ReadbackCompactionSummary( ctx context.Context, sessionID string, request CompactionFrameRequest, ) (CompactionFrameReceipt, error)` — ReadbackCompactionSummary 在压缩之前试一次前缀重放厚摘要（域包 `CompactionStack.Readback`）。
- `func (r *Runtime) PushCompactionFrame( ctx context.Context, sessionID string, request CompactionFrameRequest, ) (CompactionFrameReceipt, error)` — PushCompactionFrame 生成一帧并压入该会话的压缩栈（域包 `CompactionStack.Push`）。

### runtime_compaction_readback_gate_repro_test.go

- `func (c *readbackGateCompleter) Complete(ctx context.Context, _ []types.Message, _ []types.Tool) (types.Message, error)`
- `func (c *readbackGateCompleter) recorded() (calls int, sawDeadline bool)`
- `func TestPushCompactionFrameWithEmptyReadbackRefusesStackFrame(t *testing.T)` — TestPushCompactionFrameWithEmptyReadbackRefusesStackFrame：读后感为空/失败 →
- `func TestReadbackCompactionSummaryReturnsReadbackFailure(t *testing.T)` — TestReadbackCompactionSummaryReturnsReadbackFailure：读数闸同口径——LLM 读后感
- `func TestPushCompactionFrameReadbackHasNoDeadline(t *testing.T)` — TestPushCompactionFrameReadbackHasNoDeadline：成功臂的时间限制钉子——读后感

### runtime_compaction_switch_test.go

- `func newCompactionSwitchFixture(t *testing.T, enabled bool) *compactionSwitchFixture` — newCompactionSwitchFixture 装配两臂共用的生产接线。enabled 只动
- `func newCompactionSwitchFixtureWith(t *testing.T, enabled bool, completer agent.Completer) *compactionSwitchFixture` — newCompactionSwitchFixtureWith 是上面那条接线的参数化版本：只换 completer。
- `func (fixture *compactionSwitchFixture) push(t *testing.T) CompactionFrameReceipt` — push 走生产推帧入口：溢出区原文 + "上一次真实请求"的历史字节。
- `func (fixture *compactionSwitchFixture) stackTop(t *testing.T) store.CompactFrame` — stackTop 返回推帧后的栈顶帧（推帧没落栈直接失败：摘要来源只有进了栈才算数）。
- `func TestCompactionSummarySwitchClosedKeepsLocalCompact(t *testing.T)` — TestCompactionSummarySwitchClosedKeepsLocalCompact：关臂 = "关就是关"的全部含义——
- `func hasLocalCompactEvidence(frame store.CompactFrame, code string) bool`
- `func TestCompactionSummarySwitchOpenReplayFailureRefusesStackFrame(t *testing.T)` — TestCompactionSummarySwitchOpenReplayFailureRefusesStackFrame：开臂 + 重放调用失败
- `func TestCompactionSummarySwitchOpenReplaysPrefixIntoStackFrame(t *testing.T)` — TestCompactionSummarySwitchOpenReplaysPrefixIntoStackFrame：开臂——摘要器非 nil、
- `func TestShippedCompactionSummarySwitchShipsOpen(t *testing.T)` — TestShippedCompactionSummarySwitchShipsOpen：出厂配置"打开"这一事实本身也要有牙。
- `func compactionSwitchOverflow() []types.Message` — compactionSwitchOverflow 是被折出保留窗口的协议单元原文（user + assistant 一个完整
- `func compactionSwitchReplayHistory() []types.Message` — compactionSwitchReplayHistory 是"上一次真实请求"的历史字节：前缀重放要求它与产出该
- `func (c *scriptedNodeCompleter) recorded() ([][]types.Message, [][]types.Tool)` — recorded 返回确定性 completer 收到的全部请求（消息与可见工具的成对快照）。

### runtime_compaction_unbound_test.go

- `func TestUnboundSessionContextStoreFailsCompactionPush(t *testing.T)` — TestUnboundSessionContextStoreFailsCompactionPush 钉住"未绑定"这一状态在装配层

### runtime_computer_test.go

- `func TestComputerUseEnabledParsing(t *testing.T)`
- `func TestRegisterBuiltinsRegistersComputerTools(t *testing.T)` — TestRegisterBuiltinsRegistersComputerTools 验证正式接入点：支持桌面的平台
- `func (stubCompleter) Complete(context.Context, []types.Message, []types.Tool) (types.Message, error)`
- `func TestWrapImageAttachmentsWiresMediaLoader(t *testing.T)` — TestWrapImageAttachmentsWiresMediaLoader 验证装配位置与接线：装配链把

### runtime_context.go

- `func (r *Runtime) AttachSessionContextStore(st *store.SessionContextStore, boards ...*storeboard.BoundStore)` — AttachSessionContextStore 绑定会话上下文存储（state blob，plan.md §3.7.2）。
- `func (r *Runtime) SetProjectKnowledgeProvider(provider func() *store.ProjectRecord)` — SetProjectKnowledgeProvider 注入项目级模块语义提供者（ProjectKnowledge
- `func (r *Runtime) compactorInstance() *compactor.Compactor` — compactorInstance 返回跨会话快照压缩器（构造一次，会话间复用）。
- `func (r *Runtime) compressionSnapshot(_ string) *snapshot.ContextSnapshot` — compressionSnapshot 跨会话快照压缩输入：当前节点/会话的父证据快照
- `func (r *Runtime) coverHistoryGap(ctx context.Context, allEvents []store.Event, tailStartUnit int) error` — coverHistoryGap 把滑动窗口与压缩内容之间的真空区轮次压缩为合并帧
- `func (r *Runtime) mainContextComponents() session.ContextComponents` — mainContextComponents 构造主会话的 ContextComponents（plan.md §3.1 步骤 4）。
- `func (r *Runtime) nodeContextComponents() session.ContextComponents` — nodeContextComponents 构造节点子代理会话的 ContextComponents
- `func (r *Runtime) nodeController() seelectx.ContextController` — nodeController 构造节点子代理会话的上下文控制器：压缩栈与主会话隔离
- `func (r *Runtime) relatedMemoryBlocks(_ context.Context, query string) []seelectx.PromptBlock` — relatedMemoryBlocks 按当前查询从 CompactStack 全部帧选取相关记忆块
- `func (r *Runtime) resolvePlaceholder(name string) (string, error)` — resolvePlaceholder 解析 {{name}} 占位符（当前无内置变量，未知占位符
- `func (r *Runtime) seelexAssembler() seelectx.RequestAssembler` — seelexAssembler 构造 seelex 装配器：栈块（now using = 栈顶）来自
- `func (r *Runtime) seelexCompressor() seelectx.Compressor` — seelexCompressor 构造压缩器：短历史快速路径 + QuickChat 结构化 checkpoint
- `func (r *Runtime) seelexController() seelectx.ContextController` — seelexController 构造控制器：回合内不压缩对话，只做超大工具结果的兜底归档。
- `func (r *Runtime) replayInputTokens() int` — replayInputTokens 返回分片重放的片预算（模型输入侧）：取账号上下文窗口减去
- `func (r *Runtime) compactionSummarizer() seelexctx.PrefixReplaySummarizer` — compactionSummarizer 按开关构造前缀重放厚摘要器（limits.context_compaction_summary）。
- `func (r *Runtime) compactionSummarizerWithNote() (seelexctx.PrefixReplaySummarizer, string)` — compactionSummarizerWithNote 是上面那一跳的唯一实现：除了摘要器，还给出
- `func (r *Runtime) MainCompactionDAG() *seelexctx.CompactionDAG` — MainCompactionDAG 返回**装配层压缩**（application/assembly/context_runtime，回合
- `func (r *Runtime) sessionContextStore() *store.SessionContextStore` — sessionContextStore 返回绑定的会话上下文存储（nil = 未绑定）。
- `func (r *Runtime) stackBlocks() []seelectx.PromptBlock` — stackBlocks 渲染会话级全部使用栈块（稳定前缀 skill/compact + 动态尾部
- `func (r *Runtime) prefixStacks() []seelectx.PromptBlock` — prefixStacks 渲染稳定前缀栈块（skill/compact，now using = 栈顶；未绑定
- `func (r *Runtime) tailStacks() []seelectx.PromptBlock` — tailStacks 渲染动态尾部栈块（plan/task，now using = 栈顶；未绑定存储 →
- `func (r *Runtime) windowPolicy() seelexctx.WindowPolicy` — windowPolicy 返回当前窗口策略（NewRuntime 时按配置构造）。
- `func (r *Runtime) windowTailBudget() (tokenBudget, maxUnits int)` — windowTailBudget 推导主会话 DurableHistory 的读尾预算（判据在域包：窗口 → 读尾的

### runtime_deps.go

- `func (r *Runtime) ApplyDeps(deps RuntimeDeps)` — ApplyDeps 一次注入 Runtime 启动期装配（幂等；调用方保证在并发应用工作

### runtime_history.go

- `func (r *Runtime) SearchHistory(ctx context.Context, query string, limit int) (search.Result, error)` — SearchHistory 在会话压缩栈（语义索引）上检索历史聊天记录（GUI 历史检索

### runtime_mcp.go

- `func (r *Runtime) BreakerEvents() <-chan frameworkmcp.BreakerEvent` — BreakerEvents returns a read-only channel of breaker events.
- `func (r *Runtime) AttachMCP(ctx context.Context, cfg MCPServer) error` — AttachMCP connects and registers a new MCP server.
- `func (r *Runtime) AttachMCPServer( ctx context.Context, name, transport, command string, args, env []string, url string, ) error` — AttachMCPServer 是 plugin 域使用的展开入参版 AttachMCP。
- `func (r *Runtime) RegisterLazyMCP(name string, cfg MCPServer) error` — RegisterLazyMCP 登记 MCP 服务器配置但不连接（冷启动：启动路径零 MCP 进程）。
- `func (r *Runtime) LazyMCPServerNames() []string` — LazyMCPServerNames 返回已登记但尚未连接的 MCP 服务器名（按字典序）。
- `func (r *Runtime) LoadMCP(ctx context.Context, name string) (int, error)` — LoadMCP 按需连接已登记的 MCP 服务器（冷启动加载点）。
- `func (r *Runtime) DetachMCP(name string) error` — DetachMCP 断开并注销 MCP 服务器。
- `func (r *Runtime) RefreshMCP(ctx context.Context, name string) error` — RefreshMCP 刷新指定 MCP 服务器的工具列表。
- `func (r *Runtime) MCPServerNames() []string` — MCPServerNames 返回已连接 MCP 服务器名（按字典序）。
- `func (r *Runtime) IsMCPAlive(name string) bool` — IsMCPAlive 轻量 ping 检查 MCP 服务器是否存活（2s 超时）。
- `func (r *Runtime) MCPServerStatus(name string) (alive bool, tools int, err error)` — MCPServerStatus 返回 MCP 服务器健康状态（alive + tool count + error）。

### runtime_permission.go

- `func (r *Runtime) SetPermissionConfig(cfg toolspermission.PermissionConfig, handler toolspermission.ApprovalHandler)` — SetPermissionConfig 安装权限门控：Mode + Groups + Subjects + Rules + ApprovalHandler。
- `func (r *Runtime) FullAccess() bool` — FullAccess 报告进程级是否处于全权模式（装配/诊断面）。
- `func (r *Runtime) SetFullAccess(on bool)` — SetFullAccess 设置进程级全权模式。
- `func (r *Runtime) SetFullAccessFor(sessionID string, on bool)` — SetFullAccessFor 按会话设置全权模式（G4 归属面）：执行门的全权短路按
- `func (r *Runtime) FullAccessFor(sessionID string) bool` — FullAccessFor 返回指定会话生效的全权模式（探针/诊断面；与 middleware
- `func (r *Runtime) PermissionProfile() string` — PermissionProfile 返回进程级默认权限模式（装配/诊断面）。
- `func (r *Runtime) SetPermissionProfileFor(sessionID, profile string) error` — SetPermissionProfileFor 按会话设置权限模式（G4 归属面）：执行门按工具调度 ctx
- `func (r *Runtime) SetAllowDesktopFor(sessionID string, allow bool)` — SetAllowDesktopFor 按会话设置「允许操作电脑」开关（默认 false）。它不是第五个
- `func (r *Runtime) SetAllowNetFor(sessionID string, allow bool)` — SetAllowNetFor 按会话设置「允许联网」开关（默认 false）。它不是第五个模式：只决定

### runtime_plugin.go

- `func (r *Runtime) DefinePlugin(name, description string, include, exclude []string) error` — DefinePlugin 定义或替换一个插件的可见性快照。
- `func (r *Runtime) UndefinePlugin(name string)` — UndefinePlugin 删除插件定义；若其为当前激活插件则一并停用。
- `func (r *Runtime) ActivatePlugin(name string) error` — ActivatePlugin 激活插件（未定义返回显式错误）。
- `func (r *Runtime) DeactivatePlugin()` — DeactivatePlugin 停用当前插件。
- `func (r *Runtime) ActivePlugin() string` — ActivePlugin 返回当前激活插件名。
- `func (r *Runtime) SetPluginUnassembledReason(fn func(name string, installed []string) error)` — SetPluginUnassembledReason 注入"未定义插件名怎么判 / 怎么说"的判决函数（产品侧在
- `func (r *Runtime) WithPluginAssembly(ctx context.Context, plugins []string) context.Context` — WithPluginAssembly 返回把"这一轮装配哪些插件"带进执行 ctx 的派生 ctx。

### runtime_plugin_capabilities.go

- `func (r *Runtime) SetPluginCapabilitiesProvider(provider func(names []string) []dto.PluginCapabilityView)` — SetPluginCapabilitiesProvider installs the safe plugin-detail projection.
- `func (r *Runtime) pluginCapabilityViews(names []string) []dto.PluginCapabilityView`

### runtime_reasoning_effort_test.go

- `func reasoningEffortOfAccount(t testing.TB, runtime *Runtime, name string) string` — reasoningEffortOfAccount 读回账号池里某个账号当前**实际**会发到 wire 的思考强度
- `func TestRuntimeSetSessionReasoningEffortOnlyMovesSessionAccounts(t *testing.T)` — TestRuntimeSetSessionReasoningEffortOnlyMovesSessionAccounts 钉住 Runtime 侧下发口

### runtime_role_prompt.go

- `func (r *Runtime) SetRolePromptProvider(provider func(roleName string) string)` — SetRolePromptProvider 注入"已装配提示词"读面；传 nil 取消注入（回退内置）。
- `func (r *Runtime) rolePromptFor(roleName string) string` — rolePromptFor 读某个角色登记的提示词；未注入读面或未登记时返回空串
- `func (r *Runtime) OptimizeRolePrompt(ctx context.Context, request dto.RolePromptOptimizeRequest) (dto.RolePromptOptimizeResult, error)` — OptimizeRolePrompt 实现 contract.RolePromptPort：一次有界 LLM 回合，把员工提示词
- `func (r *Runtime) completePromptOptimizeRound(ctx context.Context, systemPrompt, userContent string) (string, error)` — completePromptOptimizeRound 是"一次无工具回合"那一格宿主读数（未装配 completer ⇒

### runtime_role_prompt_test.go

- `func TestRolePromptProviderDefaultsToEmpty(t *testing.T)` — TestRolePromptProviderDefaultsToEmpty：未注入读面时 rolePromptFor 返回空串

### runtime_routing_notice_test.go

- `func TestRoutingNoticeObserverRecordsServedRouteAndSummary(t *testing.T)`
- `func TestRoutingNoticeObserverOverwritesRouteWithFinalAttempt(t *testing.T)`
- `func TestRoutingNoticeObserverSkipsNodeAndProcessLevelRequests(t *testing.T)`
- `func TestRoutingNoticeObserverDedupesUnpinnedSummaryPerSessionAndAccount(t *testing.T)`

### runtime_schedule.go

- `func (r *Runtime) RestoreScheduledTasks() (int, int, error)` — RestoreScheduledTasks 从全局 JSONL 读回定时任务定义（冷启动重建）：返回
- `func (r *Runtime) RegisterScheduledCommand(command ScheduledCommand) error` — RegisterScheduledCommand 登记白名单命令（重复键拒绝；main 装配调用）。
- `func (r *Runtime) ScheduledCommands() []ScheduledCommandInfo` — ScheduledCommands 返回白名单命令展示信息（GUI 新建弹窗数据源）。
- `func (r *Runtime) ScheduleTask(ctx context.Context, spec ScheduledTaskSpec) (*ScheduledTaskStatus, error)` — ScheduleTask 创建并启动一个定时/周期任务（校验入参；返回创建后的快照）。
- `func (r *Runtime) UpdateScheduledTask(ctx context.Context, id string, spec ScheduledTaskSpec) (*ScheduledTaskStatus, error)` — UpdateScheduledTask 用一份新定义覆盖既有定时/周期任务（编辑入口；校验与创建
- `func (r *Runtime) CancelScheduledTask(id string) error` — CancelScheduledTask 取消并移除定时/周期任务。
- `func (r *Runtime) ScheduledTasksSnapshot() []ScheduledTaskStatus` — ScheduledTasksSnapshot 返回定时/周期任务只读快照（application 快照投影数据源）。
- `func (r *Runtime) SetScheduledPromptExecutor(executor ScheduledPromptExecutor)` — SetScheduledPromptExecutor 注入提示词任务执行器（nil = 禁用 prompt 任务）。
- `func (r *Runtime) SetSchedulerObserver(observer func())` — SetSchedulerObserver 注入调度器状态变化通知（main 接 application 投影发布）。

### runtime_session.go

- `func (b *sessionBindings) sessionID() string`
- `func (b *sessionBindings) setSessionID(id string)`
- `func (b *sessionBindings) setMainHistory(history *store.DurableHistory)`
- `func (b *sessionBindings) prepareMainSessionHistory(sessionID string, messages []types.Message) bool`
- `func (b *sessionBindings) attachContextStore(st *store.SessionContextStore, boards *storeboard.BoundStore)`
- `func (b *sessionBindings) contextStore() *store.SessionContextStore`
- `func (b *sessionBindings) boardStore() *storeboard.BoundStore`
- `func (r *Runtime) SessionContextStoreFor(sessionID string) *store.SessionContextStore` — SessionContextStoreFor 返回指定会话的 SessionContextStore（goal 第五栈
- `func (r *Runtime) SessionBoardsFor(sessionID string) *storeboard.BoundStore` — SessionBoardsFor returns the session-bound board archive injected by the
- `func (r *Runtime) getTurnArchiver() seelexctx.TurnArchiver` — getTurnArchiver 返回全局轮次归档器（跨会话共享；nil = 未注入）。
- `func (r *Runtime) setProjectKnowledge(provider func() *store.ProjectRecord)` — setProjectKnowledge 设置全局项目级模块语义提供者（ProjectKnowledge
- `func (r *Runtime) projectBlock() *seelectx.PromptBlock` — projectBlock 渲染项目级模块语义块（ProjectKnowledge，会话前预读缓存；
- `func (r *Runtime) enqueueSubagentContext(content string)` — enqueueSubagentContext is the subagent-to-main merge-back write. It is
- `func (r *Runtime) DrainSubagentContexts() []string` — DrainSubagentContexts returns all currently queued merge-back messages. It
- `func (r *Runtime) subagentContextDropped() int64` — subagentContextDropped 返回 merge-back 队列溢出计数（诊断面）。
- `func (r *Runtime) mergeBackIntoParent(child *snapshot.ContextSnapshot) *snapshot.ContextSnapshot` — mergeBackIntoParent 把子代理快照合并进 Runtime 持有的父证据，并把合并

### runtime_session_release.go

- `func (r *Runtime) ReleaseSessionBundle(sessionID string) bool` — ReleaseSessionBundle 释放一个会话的桥侧内存占用：移出 bundles 注册表并清掉
- `func (r *Runtime) takeSessionBundle(sessionID string) bool` — takeSessionBundle 在注册表锁内做"活跃别名 / 在册"两项检查并移出本体：这两步必须原子
- `func (r *Runtime) dropSessionResidue(sessionID string)` — dropSessionResidue 清掉同会话的 per-会话残格（调用方已把会话移出 bundles）。

### runtime_session_test.go

- `func TestRuntimeMainSessionIDTracksCurrentSession(t *testing.T)` — TestRuntimeMainSessionIDTracksCurrentSession 验证 MainSessionID 跟踪
- `func TestRuntimeNewMainSessionWithIDKeepsDurableResumeIdentity(t *testing.T)`
- `func TestRuntimeSessionBundlesArePerSession(t *testing.T)` — TestRuntimeSessionBundlesArePerSession 验证会话槽化（决策契约 §1/§2）：

### runtime_task.go

- `func (r *Runtime) ledger() *task_context.Ledger` — ledger 返回台账域句柄：nil 接收者与"未装配"都返回 nil 句柄，判据由域自己给
- `func (r *Runtime) TaskSnapshot() []dto.TaskRecord` — TaskSnapshot 返回**项目/全局** task 表只读快照（worktable 投影数据源）。
- `func (r *Runtime) TaskSnapshotFor(sessionID string) []dto.TaskRecord` — TaskSnapshotFor 返回指定会话的 task 注册表快照（会话级读面：持久化落盘
- `func (r *Runtime) TaskAdd(spec dto.TaskSpec) (dto.TaskRecord, bool, error)` — TaskAdd 主动登记 task（幂等：Key 命中返回既有记录，不重复建条目）。
- `func (r *Runtime) TaskAddFor(sessionID string, spec dto.TaskSpec) (dto.TaskRecord, bool, error)` — TaskAddFor 按归属会话登记 task：当前任务会话写实时注册表，后台会话写自身
- `func (r *Runtime) ResolveTaskByKey(key string) (dto.TaskRecord, bool, error)` — ResolveTaskByKey 按幂等键查 task（B6 子代理装配：查重命中 → 绑定既有 id）。
- `func (r *Runtime) ResolveTaskByKeyFor(sessionID, key string) (dto.TaskRecord, bool, error)` — ResolveTaskByKeyFor 按归属会话查 task。
- `func (r *Runtime) TaskSetStatus(id string, status dto.TaskStatus, evidence string) (dto.TaskRecord, error)` — TaskSetStatus 更新 task 状态（生命周期打点）。
- `func (r *Runtime) TaskSetStatusFor(sessionID, id string, status dto.TaskStatus, evidence string) (dto.TaskRecord, error)` — TaskSetStatusFor 按归属会话更新 task 状态。
- `func (r *Runtime) TaskAttachParticipant(id, participant string) (dto.TaskRecord, error)` — TaskAttachParticipant 记录参与节点（并行执行证明）。
- `func (r *Runtime) TaskAppendTrace(id string, point dto.TaskTracePoint) (dto.TaskRecord, error)` — TaskAppendTrace 追加任务生命周期 trace 点。
- `func (r *Runtime) SwitchSessionTasks(sessionID string, records []dto.TaskRecord)` — SwitchSessionTasks 会话切换：保存旧会话注册表快照到其 scope 分区，装载
- `func (r *Runtime) TaskChangedChannel() <-chan dto.TaskRecord` — TaskChangedChannel 返回 task.changed 输出 channel（CSP：变更即投递）。
- `func (r *Runtime) SetCurrentTaskBatch(sessionID, batchID string)` — SetCurrentTaskBatch 设置会话级默认批次（application startChat 按会话调用；
- `func (r *Runtime) CurrentTaskBatchFor(sessionID string) string` — CurrentTaskBatchFor 返回指定会话的默认批次（TaskAdd 盖章辅助；空 = 未启动）。
- `func (r *Runtime) TodoSnapshot() []dto.TodoItem` — TodoSnapshot 返回当前清单只读拷贝（application 快照投影数据源；主代理
- `func (r *Runtime) SetTodoStatus(index int, status dto.TodoItemStatus) error` — SetTodoStatus 设置指定待办项的三态（GUI 工作表格人工状态更新入口；
- `func (r *Runtime) TodoSnapshotFor(sessionID string) []dto.TodoItem` — TodoSnapshotFor 按归属会话读清单（工具族按调用会话取数）。
- `func (r *Runtime) ReplaceTodoFor(sessionID string, items []dto.TodoItem) error` — ReplaceTodoFor 按归属会话整体替换清单（todo_init）。
- `func (r *Runtime) AppendTodoFor(sessionID string, item dto.TodoItem, limit int) error` — AppendTodoFor 按归属会话追加清单项（todo_add；上限与注册表同一口径）。
- `func (r *Runtime) SetTodoStatusFor(sessionID string, index int, status task.TaskStatus) (dto.TaskRecord, error)` — SetTodoStatusFor 按归属会话设置清单项三态（todo_done）。
- `func (r *Runtime) SetSessionWorkspace(sessionID, workspaceID string)` — SetSessionWorkspace 记录会话绑定的 workspace ID（application 在恢复/
- `func (r *Runtime) RegisterTaskTerminalTools(handler task.TaskTerminalHandler)` — RegisterTaskTerminalTools 把终态工具 provider 注册进工具注册表（幂等）。

### runtime_test.go

- `func TestRuntimeShutdownIdempotentAndRegistered(t *testing.T)` — TestRuntimeShutdownIdempotentAndRegistered 验证生命周期链：NewRuntime 已登记

### runtime_test_helpers_test.go

- `func newTestRuntime(t testing.TB) *Runtime`

### runtime_tolerant_test.go

- `func TestNewRuntimeToleratesInvalidAccountsConfig(t *testing.T)` — TestNewRuntimeToleratesInvalidAccountsConfig 保证 accounts.yaml 损坏时

### runtime_tool_decl.go

- `func (r *Runtime) ValidateToolDeclarations() error` — ValidateToolDeclarations 是权限 v2（S1）的**启动门禁**：每个已注册工具都必须

### runtime_tools.go

- `func (a mcpRegistryAdapter) Unregister(name string) error`
- `func (a mcpRegistryAdapter) Register(provider frameworktools.ToolProvider) error`
- `func (r *Runtime) ToolPermissionGroups() map[string]string` — ToolPermissionGroups 返回「工具名 → 权限组」目录读数（contract
  的 toolPermissionGroupsSource 能力面，经 ToolPermissionGroupsFor 取值）：
- `func (r *Runtime) bashDiagnosticMiddleware() frameworktools.Middleware` — bashDiagnosticMiddleware marks entry to and exit from the framework tool
- `func (r *Runtime) ensureDockerForRuntime(ctx context.Context) error` — ensureDockerForRuntime 是 tools 域的接线面：按 limits 配置执行自动恢复
- `func (r *Runtime) observeBash(event toolreg.BashDiagnosticEvent)` — observeBash 投递 scoped bash 诊断事件（工具调用不可被诊断改变；观察者
- `func (r *Runtime) registerProjectScopedTools()` — registerProjectScopedTools overrides the Seele builtin filesystem tools
- `func (r *Runtime) ReleaseSessionAsync(sessionID string) int` — ReleaseSessionAsync 杀掉某会话名下所有在途后台命令（会话删除/归档时由 core 调用）。
- `func (r *Runtime) AsyncPendingFor(sessionID string) int` — AsyncPendingFor 报告某会话还在跑的后台命令数。core 的"无进展预算"用它把
- `func (r *Runtime) registerTaskTools()` — registerTaskTools 注册主动任务工具 taskadd（同上委托）。
- `func (r *Runtime) registerTodoTools()` — registerTodoTools 注册 todolist 工具族（委托 task.Tools；RegisterBuiltins 内调用）。
- `func (r *Runtime) scopedToolsDeps() toolreg.Deps` — scopedToolsDeps 把 Runtime 能力面注入 tools 域（Deps 全部为闭包）。
- `func (r *Runtime) taskToolsDeps() task.Deps` — taskToolsDeps 把 Runtime 能力面注入 task 工具族（Deps 全部为闭包）。
- `func (r *Runtime) AllTools() []Tool`
- `func (r *Runtime) RegisterBuiltins()`
- `func (r *Runtime) RegisterTool( name, description string, inputSchema map[string]interface{}, handler func(context.Context, string) (string, error), )`
- `func (r *Runtime) ToolMetas() map[string]frameworktools.ToolMeta` — ToolMetas 返回**已装配内联工具面**每个工具的簇属声明（名字 → ToolMeta）。
- `func (r *Runtime) UndeclaredTools() []string` — UndeclaredTools 返回**没有簇属声明**的工具名（K-0 判据：seelex 自己的静态工具面
- `func (r *Runtime) VisibleTools(ctx context.Context) []Tool`

### runtime_tools_test.go

- `func TestFrameworkMCPValidation(t *testing.T)`
- `func TestRuntimeBuiltinsAndMCPEmptyState(t *testing.T)`
- `func TestUndeclaredToolFailsAtStartup(t *testing.T)` — TestUndeclaredToolFailsAtStartup 是权限 v2（S1）的 fail-closed 判据：
- `func TestRegisteredToolsAllDeclared(t *testing.T)` — TestRegisteredToolsAllDeclared 是上一条的对照：真实已装配的静态工具面
- `func TestRuntimeProjectScopedToolsUseBoundProject(t *testing.T)`
- `func hasSuitableBash() bool` — hasSuitableBash 报告是否存在可供 bash 工具使用的 POSIX bash（固定 Git 路径

### runtime_visibility.go

- `func (r *Runtime) SetRuntimeVisibilityProjection(projection RuntimeVisibilityProjection)` — SetRuntimeVisibilityProjection publishes a value copy from Application. It
- `func (r *Runtime) SetParentEvidenceProjection(projection ParentEvidenceProjection)` — SetParentEvidenceProjection turns the application projection into a

### stream_integration_test.go

- `func TestRuntimeMainSessionStreamsThroughSharedSelector(t *testing.T)` — TestRuntimeMainSessionStreamsThroughSharedSelector 验证主会话装配后

### strings.go

- `func stringPtr(value string) *string` — stringPtr 返回字符串的指针（`types.Message.Content` 是 `*string`）。
- `func truncateRunes(value string, max int) string` — truncateRunes 把一段原文压到 max 个 rune 并加省略号（错误文案里的原文摘录用）。

### system_position_live_probe_test.go

- `func TestSystemPositionLiveProbe(t *testing.T)` — TestSystemPositionLiveProbe 是 provider 对 system 位置能力的真实实验：

### task_add_session_scope_test.go

- `func TestTaskAddToolWritesToCallingSessionScope(t *testing.T)` — ── taskadd 的会话归属（2026-09-29 与子代理树同一批收口）──────────────────
- `func TestTodoToolsWriteToCallingSessionScope(t *testing.T)` — TestTodoToolsWriteToCallingSessionScope 钉住清单工具族（todo_init/add/done/

### task_partition_test.go

- `func TestTaskAddForRoutesToOwningSessionPartition(t *testing.T)` — TestTaskAddForRoutesToOwningSessionPartition 验证 task 写按归属会话路由 +

### todo_tool_test.go

- `func TestTodoListLifecycle(t *testing.T)` — TestTodoListLifecycle 验证 init → add → done → status 全链路与全部完成提示。
- `func TestTodoListValidation(t *testing.T)` — TestTodoListValidation 验证护栏：超上限、越界索引、空项。
- `func TestTodoSnapshot(t *testing.T)` — TestTodoSnapshot 验证快照投影（GUI 待办面板数据源）：

### tool_meta_declaration_test.go

- `func TestBuiltinToolsDeclareGroupsAndMetas(t *testing.T)` — 打点 K-0 的**运行时读面**验收：装配后的注册表里，每个 seelex 注册的工具都

### trace_test.go

- `func TestNewTracerAndLifecycleHookWireLLMIntentEffect(t *testing.T)`
- `func TestSessionLifecycleEventsLLMAndToolIntentEffect(t *testing.T)` — TestSessionLifecycleEventsLLMAndToolIntentEffect 验证主会话经
- `func dumpLifecycleEvents(view telemetry.ViewModel) string` — dumpLifecycleEvents 把一个 telemetry 视图压成可读的事件清单（顺序敏感：它正是
- `func TestRuntimeTracerSurvivesSessionRecreation(t *testing.T)` — TestRuntimeTracerSurvivesSessionRecreation 验证同一 Runtime 的 tracer

### worktable_global_scope_test.go

- `func TestWorkTableGlobalScopeRepro(t *testing.T)` — ── 红灯复现：工作表格的内容是「项目/全局」粒度，不是会话粒度 ──────────
- `func TestWorkTableGlobalReadKeepsSessionReadScoped(t *testing.T)` — 会话级读面仍按会话取数（持久化/上下文打点用），全局读面不改变它：

### worktable_ledger_identity_test.go

- `func TestWorkTableLedgerRowIDsUniqueAcrossSessions(t *testing.T)` — ── 残留风险红灯：跨会话台账的行身份必须**进程内唯一** ────────────────
- `func TestWorkTableLedgerNeverReusesRestoredRowID(t *testing.T)` — 装载（会话切换/磁盘恢复）进来的记录占用的号，不得被后续新条目重发——

### worktable_session_axis_test.go

- `func TestTaskSnapshotTagsOwningSession(t *testing.T)` — ── 会话筛选轴的数据面：全局台账每行必须能判定归属会话 ────────────────
