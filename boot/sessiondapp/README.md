# boot/sessiondapp：会话宿主组合根

## 生态位

`boot/sessiondapp` 是 `seelex-sessiond` 的进程级组合根。它负责把一个会话宿主的
Runtime、Store、Application、宿主连接、回合执行、子会话和退出链装配起来；主要调用方是
`infra/sessiond`。它不依赖根 `boot` 包，因此会话宿主闭包不会穿透到 hub server 或前端实现。

## 职责与非职责

职责：

- 解析并校验 sessiond 角色与装配参数（`boot/shared` 的 `RoleAssembly`）。
- 建立 host 到 hub 的连接、注册租约、发送心跳和事件。
- 装配 Runtime、Store、Application、权限门、工具、插件与下级会话作业端口（`child_sessions_hub.go`）。
- 执行宿主回合与维护 in-flight 标记。
- 提供空闲休眠与断连收口；下级会话常驻且由 hub 独立拉起，不再由上级进程派生或监控父 PID。

非职责：

- 不拥有 hub 路由、观察者、板级租约仲裁或前端视图。
- 不定义帧协议、host 线上形状或平台 IPC；分别属于 `contract/hub` 与 `internal/hubwire`。
- 不实现 hub server、GUI、TUI 或 headless。

## 文件结构

| 文件/目录 | 职责 |
|---|---|
| `role_invocations.go` | 角色装配表在调用面上的唯一落点：`applyRoleInvokeTable` 按表裁剪 host.invoke 注册表，表里没登记的协议方法装显式失败（`ErrCapabilityNotProvided`，不静默降级）。 |
| `sessiond.go` | `SessiondOptions`、`SessiondApp`、入口装配与 Serve/Shutdown。角色差异读 `boot/shared` 的 `RoleAssembly`（`roleTable()`），内核不导出角色常量、不按角色分支。v30 D8：`--role=dot-session`（Dot 纯管家进程角色，与 session 同一套宿主形状校验与 master spec；产物名独立为 seelex-dot-sessiond）。 |
| `sessiond_host.go` / `hostsock.go` | 宿主注册、心跳、事件上行、命令收件箱与回执关联。 |
| `sessiond_assembly.go` | 无窗口会话宿主的 Runtime/Store/Application 装配；内含冷启动分段探针（`probeStage`）。 |
| `sessiond_idle.go` | 空闲休眠策略；不关闭连接、不主动退出。 |
| `sessiond_inflight.go` | 在途回合标记与恢复读数。 |
| `sessiond_provenance.go` | 下级会话首次启动时把自己的溯源（`--parents` + 启动信息）写进档案（B5/E4）。单写者：只有下级进程写这一块，hub 只读。hub 按档案拉起（带 `--parents`）的下级**不装父进程监控**——它与父宿主没有进程从属关系，父被淘汰/重启时它必须继续活着（D24）。 |
| `child_sessions_hub.go` | 下级会话作业端口（`registry.ChildSessions` / `Milestones`）的 hub 适配器（B6-2）：`Spawn` 走 `session.create{child}` → `turn.on`，`Send`/`Stop` 走 `turn.on`/`turn.off`，`Close` 走 `session.archive`，`List` 只读 `execution.subagent_list`，`Output` 以 700ms 有界轮询（不持会话锁），`Ready` 读本会话自己的拓扑表并填入未完成依赖，`Upsert` 经 `store/sessiontopology.UpsertMilestoneIn` 落盘（`goal_milestone` 的唯一写入口）。hub 客户端在 `AfterRegister` 绑定、拓扑表在装配打开 store 后绑定；未绑定即显式回错。两个端口各有 `List`，故实现拆成 `childSessionHub` 与 `childMilestonesHub` 两个结构。 |
| `child_completion_watch.go` | 下级会话终态观察者：收到派发/追问活动信号或名下仍有未终态下级时，按节奏对账 `ReconcileChildSessions` 并触发既有的作业变化信号，让 `CompletionApplication` 对空闲父会话回填下级终态；下级全部终态后停掉节拍，只等下一次活动信号。 |
| `sessiond_teammate.go` / `sessiond_spec.go` | teammate/master spec 与装配收窄。spec 形状的唯一事实源在 `boot/hostspec`（零依赖叶子，hub 的 launcher 共读）；本文件留同身份 alias + 一层转发（删除里程碑见 `sessiond_spec.go` 头注）。 |
| `dot_steward_contract.go` | 共享内核交给 Dot 单二进制组合根的**最小契约**：`DotMasterContext` / `DotMasterHook` / `DotDigestRefresher`，以及纯管家工具白名单唯一事实源 `dotStewardToolWhitelist` / `ApplyDotStewardToolWhitelist`（`--role=dot-session` 装配点物理拔手，Dot 本体零代码读写/终端工具）。B7 起还在 `DotMasterContext.ChildSessions` 带上派工账本端口，并由 `DotChildSessionPortFactory` 让 dot-session 角色装配账本实现（不再注入 `child_sessions_hub.go` 的图索引适配器）；`RunRoleAssembly` 是角色工具面门禁的真实装配入口。 |
| [`boot/dotsessiondapp`](../dotsessiondapp/) | Dot 专属实现（2026-12-11 从 infra 归位）：Dot 工具面（im_send/media_parse/dot_*）、同室多 Dot 人设切换、群聊静默归并、Dream 摘要刷新；`Run` 把 `DotMasterHook` / `DotDigestRefresher` 接进本内核。本内核只留契约与装配点，不 import `store/dot`。 |
| `dream_wiring.go` | Dream 巩固协调器装配与 `/dream` 命令面。v30 D2：`--scope=dot` 放行——落点 `dots/<dot_id>/`（记忆 dots_memory/、巩固状态 dream/），dotID 唯一来源是执行 ctx 的 Dot 对话标记；候选面收敛到该 Dot 自己的对话分片。 |
| `sessiond_record.go` / `sessiond_reads.go` / `sessiond_rows.go` | 会话记录、只读面和行投影。 |
| `session_status_ports.go` | 展示状态事实（未读 / 模型原因失败）的**上报面**（F4）：sessiond 只把 ChatState 观察（`session.status`）与打开/删除动作上报给板；账本判据与落盘归 hub（`boot/hubapp` 是唯一装配点）。`ModelFailureKind` 仍在这里合并 provider/账号两份失败词表（应用层不 import backend）。 |
| `task_state.go` | 会话 TaskRecord 聚合端口：解析 project/session key，维护 revision 与幂等写入。 |
| `runtime.go` / `application.go` / `tools.go` / `permission.go` | 主程序与 sessiond 共用的唯一装配实现。 |
| `schedule_tools.go` | 定时任务运维工具面的注册入口：把进程级 Runtime 同时当作注册面与 `Port`（编译期断言），登记 `scheduled_task_board`（ro，所有主体可读）/ `scheduled_task_manage`（ctl）；主代理与 worker 任务会话共用同一份工具表。 |
| `sock_exports.go` / `assembly_exports.go` | 根 boot 与 supervisor 所需的窄导出面。 |
| `integration/` | 需要真 hub 的跨进程/宿主集成用例，不属于生产闭包。 |

## 核心实现

- `RunSessiond` 是入口唯一装配点；入口只解析 flag 并调用它。
- **子代理 worktree 授权**：`permission.go` 的 `LoadSubagentWorktree` 从 `config/seele.yaml` 的
  `subagents.worktree` 段读 `enabled`/`retain_days`，经 `SetupPermissionGate` 注入 Runtime。
  默认关闭；未开启时派发入参出现 `worktree` 一律显式拒绝（`E_WORKTREE_NOT_PERMITTED`），
  不静默退回主工作区。
- **下级会话常驻与旧执行面退场（B5/B9/B10）**：下级会话统一由 hub 按档案拉起
  （`--role=subsession` + `--parents`）并经 `host.deliver` 驱动；`boot/sessiondapp`
  不再在进程内派生 `seelex-sessiond` 子进程，不再写旧 `store/workunit` 单元记录
  （`subsession_*`、`WritesSubsessionRecord`、`noteRound` 等已随 B9/B10 删除）。
- **角色装配表（M1/B9/B10）**：角色差异只存在于 `boot/shared/role_assembly.go` 的四张
  `RoleAssembly` 表（`session` / `subsession` / `worker` / `dot-session`）；内核按 `opts.Role`
  查表（`RunSessiond` 定稿，裸构造走 `roleTable()` 懒解析），只读字段、不读角色名。
  `worker` 是 Dot 派工 Worker 的顶层执行角色（2026-12-20）：无父、`TeammateSpec` +
  `TeammateTurnFace`，以 `--role=worker --spec` 接 Agent Profile（role_name/prompt/
  plugins/tools_policy），走既有被委派执行面（零审批卡、按插件 include 收窄工具）；
  `mergeTeammateWiring` 只对 `SubsessionIdentity` 角色把 RoleName 合并进 opts，避免
  顶层 Worker 被非 subsession 的装配旗标校验误拒。
  裁剪掉的 `host.invoke` 方法返回 `ErrCapabilityNotProvided`（"本宿主角色不提供 X"），
  不许静默成功；表里登记但本进程没装出来的方法保持缺席（`METHOD_NOT_IMPLEMENTED`）。
  装配链（`sessiond_assembly.go`）按表守卫工具面、默认插件、调度能力与
  `RegisterChildSessionTools`；`session` 与 `dot-session` 角色装配统一作业契约
  （`session_spawn` / `job_*` / `goal_milestone`，`dot-session` 由 `DotChildSessionPortFactory`
  注入派工账本实现），`subsession` 角色不装下级派发工具（`NestingGate`）。
  原 `ConfigureTeamwork` 与 `AssembleTeamwork` 已随 B10b 整体删除。
- **Worker 插件选择（2026-12-20）**：`worker` 角色的 `TeammateWiring.WorkerPlugin`
  来自 `hostspec.Spec.WorkerPlugin`（旧 spec 空 → `dto.EffectiveWorkerPlugin` 落到
  `default`），且 `Plugins` 固定为单元素 `[plugin]`（Agent Profile 的 `plugins` 不
  覆盖 Worker 选择）。`Serve` 把生效插件传入装配主体；`sessiond_assembly.go` 在
  `InitPluginSystem` + `ActivateDefaultPlugin` 之后调用
  `plugin.Manager.Activate(plugin)`（同时切 visibility 与 `skill.Registry.activePlugin`；
  插件不存在启动显式失败、不静默回退），保证 Worker 的系统提示词技能目录、
  `skill_activate` 候选与工具面 include/exclude 全部同源。委派面继续隐藏
  `switch_plugin`/`switch_mode`，Worker 运行期不能自行切插件；`skill_activate` 对委派面
  可见且可调用（2026-12-20 裁决），范围限定为 Worker 选定插件（角色装配集合）。
- **Dot 纯管家插件目录（2026-12-20）**：`RegisterPluginsListTool` 从插件自迭代工具
  抽成唯一共享注册函数；`StewardToolWhitelist` 装配分支注册它并加入
  `dotStewardToolWhitelist`，让管家用既有 `plugins_list` 查看已装插件后自适应选择
  Worker 插件（不新建第二份目录/白名单工具）。
- **Dot master 装配（v26）**：`--role=session` + `--spec`（spec.dot 必填，缺 parent/task/lease）= master 宿主：身份包走与 teammate 同一份 `applyTeammateWiring`，回合执行器是 `MasterTurnRunner`（只带能力轴——root 主体不套员工权限轴），`host.register` 自报 `pinned`（C-3，板侧复用 user_pinned 记账），装配事实落会话首事件（role=session / member_kind=dot / dot 身份 / spec_hash）。
- **数据根装配与同源比对**：`RunSessiond` 把 `-store` 按启动根绝对化一次，启动首行回显
  `session storage root=<abs>`，并用 `internal/startup.CheckSessionRootMarker` 与 hub 写在
  `<stateDir>/session-root.json` 的权威根比对；不一致显式拒绝并点名两个根。hub 拉起
  sessiond 时传的是绝对路径，子进程不再按自己的 CWD 二次解析。
- **角色提示词归提示词协调器钉住（2026-12-19）**：`applyTeammateWiring`（普通角色与
  Dot master 共用）不再直写 `engine.SetSystemPromptFor`，而是调用
  `application/prompt.Coordinator.PinSessionSystemPrompt` 钉住「角色正文 + 装配技能目录」
  （Dot master 再经 `composeDotStewardPrompt` 合成）。协调器让钉住优先于默认合成，
  每回合起步的 `ApplyActiveTaskSystemPromptFor` 与 `context_runtime` 装配不再把
  identity 提示词覆盖上去（缺陷 D4 回归用例：`sessiond_assembly_role_prompt_test.go`，
  子会话与 Dot master 两条分支）。
- 冷启动分段探针（观测先行）：`RunSessionAssembly` 对每个既有装配阶段打一行
  `[probe] stage=<name> ms=<n>`（阶段序：`start` / `runtime` / `skills` / `plugins` /
  `store` / `engine` / `workspace` / `history_inspect` / `activate` / `application` /
  `resume` / `scheduled` / `total`）。输出走 `probeOut`（生产 = 本进程 stderr），
  由 hub 侧启动器汇进 `<数据根>/logs/sessiond-launch-<YYYYMMDD>.log`，与宿主 stdout
  的"冷启动：进程启动 → host.register 完成"读数落同一份文件。探针只观测：
  不改阶段顺序、不改错误语义；`logs/` 属用户数据区，禁止任何清理逻辑。
- `host.resolve` 把用户裁决交给宿主 owner 的审批 broker，审批不以板侧记账代替执行。
- **EnginePort 宿主面依赖随构造给齐（2026-12-19）**：`sessiond_assembly.go` 构造
  `host.NewEnginePort` 时同时传 `PrepareHistory`（`runtime.PrepareMainSessionHistory`）
  与 `ReleaseSessionBundle`（`runtime.ReleaseSessionBundle`）。前者把应用层每回合
  装配好的「system 行 + 窗口内事件」交给框架下一次 restore 原样读回——system 只在这份
  历史里，事件尾窗没有它，漏接会让模型请求从此不带 system prompt；后者让驻留逐出真的
  释放桥侧会话本体。两格都是必需依赖，`NewEnginePort` 已不再有构造后补注入口；
  装配回归见 `sessiond_assembly_history_handoff_test.go`（经生产装配入口 +
  脚本化假模型录原始请求体，判"模型真的收到了 system"）。
- **模型侧 skill_activate 返回地址与描述（2026-12-20）**：`RegisterSkillActivateTool` 只
  接受候选范围内的技能名（`name` 唯一选择器，不接受地址入参）；成功回执含
  `description`、`address.skill_file/root_dir` 与 `instructions`，未知技能返回当前范围的
  `available` 列表与范围提示。候选/激活范围由 handler 按 ctx 的
  `toolreg.RolePluginsFromContext` 解析：非空时走 `skill.Registry.GetForAssembly/VisibleSkillsFor`
  的角色装配插件集合（worker/teammate/subagent 同源 `TeammateSkillCatalog`，不读全局
  activePlugin），为空时回退 activePlugin（主代理）。激活经 `SwitchApplication.ActivateSkillScoped`
  → `SkillActivationPort.ActivateScoped` → 既有 `skill.Activator`/`applySkill` 路径（压 skill 层、
  Trusted Active Skill、通知），不复制第二套激活逻辑；未知技能错误文案说明角色装配范围。
  委派面可见 `skill_activate`（仍隐藏 `switch_plugin`/`switch_mode`），`goal` 仍不可激活。
- **模型侧 switch_plugin 走应用用例（2026-12-19）**：`RegisterPluginSwitchTools` 在
  Application 装配之后注册（与 `RegisterSkillActivateTool` 同批），handler 把切换委托
  给 `SwitchApplication.SwitchPluginInTurn`：激活/停用插件后重建 promptStack 的 base 段
  并把本会话此刻该有的完整 system（identity + 新插件人设 + instructions + 新插件技能
  目录）立即下发给引擎；工具 handler 不再用 `ApplyPluginPrompt` 直写 plugin.md 原文。
  回归用例：`test/plugin_system_prompt_switch_test.go`
  （`TestModelSideSwitchRebuildsComposedPrompt`：同回合与下一回合 system 都是完整合成）。
- 权限 v2 声明门禁（S1）：静态工具面注册完成（`RegisterBuiltins` / `RegisterProductTools` /
  `RegisterScheduledTaskTools`）后调用
  `runtime.ValidateToolDeclarations()`；任一已注册工具缺 `defaultpolicy.Decl`（Effect / Risk /
  AlwaysAsk / PathArgs）即装配失败并点名工具（fail-closed，不做运行期降级）。MCP 等运行时
  注册的工具在挂载适配器里登记保守声明（`Proc` / `Dangerous`）并打一条日志。
- 权限门桥接（`permission.go` 的 `NewPermissionBridge`）：构造 `application.ApprovalRequest`
  时用 `policy.LookupToolDecl(req.ToolName)` 的唯一声明表判据填入 `AlwaysAsk = decl.AlwaysAsk`
  （不复制工具名单；动态工具的保守声明恒为 false，与 `RegistryState.ToolDecl` 静态优先口径一致），
  使 `im_send` / `memory_delete` / `dot_*` / `dot_dispatch_workers` 等结构性必须询问的工具在 full 档下仍开卡等用户决议；
  普通工具（`write_file` 等）、委派点（`session_spawn` / `job_send`，跟着权限档走）与只读检索
  （`web_search`，2026-12-18 裁决起不再声明 AlwaysAsk）的 `AlwaysAsk` 为 false，full 档下照常由 broker 自动放行。
- 审批卡提案（`proposal.go` 的 `BuildPermissionProposal`）：权限门请求被翻成完整十字段，
  其中会话标识只以不可读的 sha256 短摘要出现——`lineage` 为
  `fact:session-sha256:<16位十六进制>`，`idempotency_key` 的会话段为
  `session-sha256:<摘要>`（空会话为 `unknown`）。同会话可跨卡核对、不同会话可区分，
  但 UI/审批卡文本绝不出现裸 session id（如 `fact:session:s-...`）；十字段契约与
  证据档位不变。
- 权限 v2 不提供逐工具 `always`（持久记住）：桥接器传给审批卡的 `Options` 会剔除
  key `always`，只保留 allow/deny 等其余选项（原顺序与文案不变）；回执 `Remember`
  恒为 `false`、不设持久 `Scope`，旧 `always` 决议降级为单次 `allow`。会话级可撤销
  全权走 full 模式开关，不靠审批卡记住选择。
- `SessiondHost` 的写权只认租约与 epoch；收到 `EPOCH_STALE` 或 `lease_revoked` 后停止写入。
- 急停（`host.interrupt`，2026-12-03 重构）：**只暂停、不杀**。宿主先经 `StopTurn`
  端口让应用层落定队列两阶段（第一次 hold、第二次丢弃）与暂停位，再取消本轮 ctx；
  不再 `KillAll` 子进程（那是全局退出的事）。暂停是可读事实（`Paused()`），新回合
  被受理时清位；跨进程子宿主的级联 interrupt 由板侧 `InterruptHost` 完成。
- 会话事件由 Application/message store 落盘；实时通知经 `host.event.publish` 入 lane，
  hub 不再替宿主持久化事件。事件载荷已在 Application EventHub 编码为 JSON 时，
  `emitFact` / `publishLive` / `encodeApplicationEvent` 直接复用 `json.RawMessage`
  原字节（仅校验合法性与保持原字段顺序/omitempty），不再二次 `json.Marshal` /
  compact；`runtime.changed` 等事件只读取 viewstate 的 revision+runtime 只读投影，
  不为发一条事件构建整份前端快照（P1-3）。
- Todo/Task 领域状态由 `store/task` 的 `task-state.jsonl` 恢复；工具边界与
  task changed 都把同一聚合水位交给 Application，不在聊天正文或前端猜任务。
  未绑定项目的会话没有台账归属：task/todo 只存在内存（工作台与工具照常可用），
  `Save` 是 no-op，重启后从空开始——未绑定会话按临时会话对待，存储层不得用
  错误表达这条产品语义（2026-11-14 裁决）。
- 审批、作业、notice 与 workspace 审计走同一个 `HostFactWriter`：先取得本地
  `source_seq`，再发布 live event。workspace mutation 回执携带 `audit_seq`，
  审计失败以 `audit_error` 显式降级，不把已提交操作伪装成可重试失败。
- register 回执携带 hub settings snapshot；delta 版本断档时 hub 再下发完整
  `settings.snapshot`。sessiond 只持有本地 materialized settings 版本。
- `session.edit_and_fork` 在 split 形态下先只做 resolve/validate，并回传
  `fork_request`；child 的跨会话写入与宿主切换由 hub 完成，父宿主不在自己的写权
  域里直接创建另一个会话。
- `turn.started` / `message.delta` 是低延迟时间线；工具、子代理、团队与结构变化经
  `application.event` 信封转发，内层 payload 必须保持原始 JSON（不能被二次 base64 编码）。
- 原 `host.subsession.reclaim` 与 `SessionResetter` 已随 B10c/v35 退役删除；跨会话关闭统一由 hub 侧 `SessionGraph.Close` 级联完成。
- `execution.parent_workspace_id` 随 spec 传播父会话当前项目格。子进程在 Application 与领域写入之前调用 `Router.SetWorkspace`。
  `readbackPlanFor` 使用同一个 project/session 坐标，不再错误落到空项目格。
- `conversation.chat` 是受理型 `host.invoke`：它启动的异步回合必须与单次 RPC
  的 cancel/deadline 生命周期分离。否则 handler 返回时的 `defer cancel()` 会在
  runner 进入 model stream 前取消整个回合。请求带 `image_refs` / `document_refs`
  时，宿主在目标会话媒体分区解析成展示元数据后交给同一份附件感知提交实现；
  任一 ref 解析失败整条拒绝。文档内容经装配注入的 `DocumentModelInput` 走
  `attachment.PlanFor.ModelText` 拼进 `Request.ModelInput`（文本内联正文或非文本
  可行动诊断），`DisplayInput` 仍保持用户原文。
- `workspace.read` 是**异步派发**的 `host.invoke`：它的 ops（tree/file/repos/
  git_log/changes/commit/diff/catalog）都是只读，但会起 git 子进程（仓库发现是
  20k 目录预算的 BFS）。它不能占帧循环——否则一次扫描会把 `host.deliver` 与下一次
  会话切换一起堵在后面。回执按 `frame.ID` 配对，异步不改变协议语义；写方法与
  `host.deliver` 仍同步保序。
- **同步 `host.invoke` 的执行看门狗**：`handleInvoke(frame, onReceiveLoop=true)`
  把 handler 放进独立 goroutine，收件循环 `select`「结果 / ctx 预算到期 / 连接
  关闭」；预算到期回 `HOST_TIMEOUT`（沿用 `RespondError` 四元形状，不新增 wire
  字段），收件循环立刻继续服务下一条，handler 随 ctx 取消。预算只在
  `sessiond_host.go` 的一张表里：`invokeReadBudget` 2s（方法集合
  `invokeReadMethods`）、`invokeWriteBudget` 5s（未知方法按写面算）、
  `invokeLongMethods`/`invokeLongBudget` 55s（`prompt.optimize`）；板子给的
  `TimeoutMS` 只能收紧。已脱离收件循环的派发（async goroutine / workspace.write
  单工队列）传 `onReceiveLoop=false`，预算跟随调用方，不被读/写表误切。
  结果通道带 1 格缓冲：超时后 handler 再返回也不会写回已超时的响应。
- **提交链身份透传（WP-1）**：板上按 `client_msg_id` 幂等收下的 `turn.on` 身份随
  `host.deliver` 的 `HostDeliverParams.ClientMsgID` 进宿主，`runTurn` 经 ctx
  （`WithTurnClientMsgIDs`）交给 `TurnRunner`，`EngineTurnRunner` 读出后作为
  `clientMsgIDs` 参塞进 `HostTurnApplication.RunHostTurn` → Application 的
  `Request.ClientMsgIDs`（最终落在用户行的 `client_msg_ids`）。透传上用 ctx 而不是
  接口增参，与场景标记（`subagentsession.WithSceneToolEvents`）同一机制：装饰层零
  改写、缺席零空编——`RunDeliveredTurn` 自起回合没有 id；宿主侧永不重造身份。
  - **带图提交**：`turn.on.input.attachments` 里的媒体 ref 由 `runTurn` 在启动
    回合前按目标会话解析为 `dto.ComposerImage`，并幂等恢复本进程的待随图队列
    （宿主淘汰后队列会丢，图片字节仍从会话媒体分区按 ref 重载），经 ctx 交给
    `EngineTurnRunner`，再进入 `HostTurnApplication.RunHostTurn` 的
    `Request.Images` 并落到 user 事件行。媒体面缺失或任一 ref 解析失败时整轮
    `turn.failed`，绝不把附件丢掉后按纯文本继续。
- 子进程层级只在 `childEnv` 累加；父退出先 Kill 再有界 Wait。
- `RuntimeLimits` 是最近一次 Runtime 装配的只读快照；主程序与 sessiond 共用同一实现。
- `goal_milestone` 的唯一注册点是 `backend/tool/registry`
  （与 `session_spawn` 同一角色开关），本包的 `childMilestonesHub.Upsert` 只提供里程碑端口实现。
  原 `ConfigureTeamwork`、`goal_plan`、`goal_work`、`subagents_*` 等旧面已随 B9/B10 整体删除。

## 数据流与生命周期

```text
infra/sessiond argv
  -> RunSessiond / normalizeSessiond
  -> host dial + hello + register(lease)
  -> attach subsessions + heartbeat
  -> Serve: host.deliver -> TurnRunner -> message store / task-state / host.event.publish
       （Dot master 装配：pendingMerge → dotPersona → MasterTurnRunner → EngineTurnRunner；
         dotPersona 按 WakeDots 逐棒切人设 + 重投影 + 协商接力，见 ../dotsessiondapp/）
  -> Shutdown: drained -> deregister -> close
```

## 依赖方向

允许依赖 Application、Backend、Kernel、Store、`contract/hub`、`internal/host`、
`internal/hubwire`、`internal/fsretry` 和 `internal/startup`。

禁止依赖根 `boot`、`application/hub/server`、GUI、TUI、headless 或 driver 实现。
T1 的 `TestSessiondHasNoHubServerDependency` 对此做传递闭包断言。

## 并发、存储与安全语义

- 一会话一进程；写权由 store 中的租约与 epoch 串行化。
- 心跳是活性快照，不写 `LastActiveAt`。
- 子进程先收尸再等在途回合，避免父退出留孤儿。
- 子进程启动统一经 `internal/winhide`，Windows 下不弹控制台。
- spec、提示词文件和父身份必须按现有权限要求处理；日志不得打印凭据正文。
- `Close`、`Shutdown` 与 `Kill` 路径必须幂等且可终止。

## 扩展方式

新增宿主能力时先确认状态 owner。协议方法放 `contract/hub`，平台连接放
`internal/hubwire`，宿主执行适配放本包；根 `boot` 只保留短期单向兼容转发。
下级会话与作业契约能力统一经 `child_sessions_hub.go`（或 Dot 的 `boot/dotsessiondapp`
派工账本适配器）接入 hub 图索引，不在宿主进程内另建子进程派生器或第二张存活表。

## Review 指南

- 是否重新引入 hub server 或前端传递依赖。
- 是否在板上复制目标、正文、Runtime 或持久化状态机。
- 写权失效、连接断开、父进程消失是否都走到明确的停写/退出路径。
- 子进程是否可能逃过 Job、父监控和 Wait 三层收尸。
- 新导出面是否只服务真实测试/装配调用，避免把内部状态全面公开。

## 测试与验证

```text
go test ./boot/sessiondapp -count=1 -timeout=120s
go test ./boot/sessiondapp -run TestProbeStageLineFormat -count=1 -v
go test ./boot/sessiondapp/integration -count=1 -timeout=120s
go test ./test -run TestSessiondHasNoHubServerDependency -count=1
```

## 文件与函数索引

当前包由 T1 从根 `boot` 迁入，函数与锁语义未改。T3.3 完成组合根最终分层后，使用
仓库 README 生成器重建本索引；在此之前以源码 doc 注释和上述文件表为准。
