# boot/sessiondapp：会话宿主组合根

## 生态位

`boot/sessiondapp` 是 `seelex-sessiond` 的进程级组合根。它负责把一个会话宿主的
Runtime、Store、Application、宿主连接、回合执行、子会话和退出链装配起来；主要调用方是
`infra/sessiond`。它不依赖根 `boot` 包，因此会话宿主闭包不会穿透到 hub server 或前端实现。

## 职责与非职责

职责：

- 解析并校验 sessiond 角色、装配参数和 teammate spec。
- 建立 host 到 hub 的连接、注册租约、发送心跳和事件。
- 装配 Runtime、Store、Application、权限门、工具和插件。
- 通过 `ConfigureTeamwork` 注入团队计划/审计、看板存档和作业输出面；backend mono 与
  split 宿主共用这一处装配，避免 `team_*` 只在其中一种拓扑注册。
- 执行宿主回合、维护 in-flight 标记和子会话生命周期。
- 提供空闲休眠与父进程存活监控；这些路径不产生 sessiond 自退。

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
| `teamwork_assembly.go` | backend mono 与 split 宿主共用的 teamwork 后端装配与边界参数注入。 |
| `sessiond_idle.go` | 空闲休眠策略；不关闭连接、不主动退出。 |
| `sessiond_inflight.go` | 在途回合标记与恢复读数。 |
| `subsession_*.go` | 子进程装配、身份、进度、回读与收尸。 |
| `sessiond_topology.go` | 上级进程写自己拓扑表的那一笔（B5 步骤 4）：`SubsessionSpawnerOptions.OnChildSpawned` 在派发成功后回调 `recordChildPointer`，经 `store/sessiontopology.AppendPointerIn` 追加一行在册指针（同一 child 幂等）。单写者：上级侧只由上级进程写；缺 store 或项目作用域解析为空时不写并留一行原因。 |
| `sessiond_provenance.go` | 下级会话首次启动时把自己的溯源（`--parents` + 启动信息）写进档案（B5/E4）。单写者：只有下级进程写这一块，hub 只读。hub 按档案拉起（带 `--parents`）的下级**不装父进程监控**——它与父宿主没有进程从属关系，父被淘汰/重启时它必须继续活着（D24）。 |
| `child_sessions_hub.go` | 下级会话作业端口（`registry.ChildSessions` / `Milestones`）的 hub 适配器（B6-2）：`Spawn` 走 `session.create{child}` → `turn.on`，`Send`/`Stop` 走 `turn.on`/`turn.off`，`Close` 走 `session.archive`，`List` 只读 `execution.subagent_list`，`Output` 以 700ms 有界轮询（不持会话锁），`Ready` 读本会话自己的拓扑表并填入未完成依赖，`Upsert` 经 `store/sessiontopology.UpsertMilestoneIn` 落盘（`goal_milestone` 的唯一写入口）。hub 客户端在 `AfterRegister` 绑定、拓扑表在装配打开 store 后绑定；未绑定即显式回错。两个端口各有 `List`，故实现拆成 `childSessionHub` 与 `childMilestonesHub` 两个结构。 |
| `sessiond_teammate.go` / `sessiond_spec.go` | teammate/master spec 与装配收窄。spec 形状的唯一事实源在 `boot/hostspec`（零依赖叶子，hub 的 launcher 共读）；本文件留同身份 alias + 一层转发（删除里程碑见 `sessiond_spec.go` 头注）。 |
| `dot_steward_contract.go` | 共享内核交给 Dot 单二进制组合根的**最小契约**：`DotMasterContext` / `DotMasterHook` / `DotDigestRefresher`，以及纯管家工具白名单唯一事实源 `dotStewardToolWhitelist` / `ApplyDotStewardToolWhitelist`（`--role=dot-session` 装配点物理拔手，Dot 本体零代码读写/终端工具）。B7 起还在 `DotMasterContext.ChildSessions` 带上派工账本端口，并由 `DotChildSessionPortFactory` 让 dot-session 角色装配账本实现（不再注入 `child_sessions_hub.go` 的图索引适配器）；`RunRoleAssembly` 是角色工具面门禁的真实装配入口。 |
| [`boot/dotsessiondapp`](../dotsessiondapp/) | Dot 专属实现（2026-12-11 从 infra 归位）：Dot 工具面（im_send/media_parse/dot_*）、同室多 Dot 人设切换、群聊静默归并、Dream 摘要刷新；`Run` 把 `DotMasterHook` / `DotDigestRefresher` 接进本内核。本内核只留契约与装配点，不 import `store/dot`。 |
| `dream_wiring.go` | Dream 巩固协调器装配与 `/dream` 命令面。v30 D2：`--scope=dot` 放行——落点 `dots/<dot_id>/`（记忆 dots_memory/、巩固状态 dream/），dotID 唯一来源是执行 ctx 的 Dot 对话标记；候选面收敛到该 Dot 自己的对话分片。 |
| `sessiond_record.go` / `sessiond_reads.go` / `sessiond_rows.go` | 会话记录、只读面和行投影。 |
| `session_status_ports.go` | 展示状态事实（未读 / 模型原因失败）的**上报面**（F4）：sessiond 只把 ChatState 观察（`session.status`）与打开/删除动作上报给板；账本判据与落盘归 hub（`boot/hubapp` 是唯一装配点）。`ModelFailureKind` 仍在这里合并 provider/账号两份失败词表（应用层不 import backend）。 |
| `task_state.go` | 会话 TaskRecord 聚合端口：解析 project/session key，维护 revision 与幂等写入。 |
| `hub_session_resetter.go` | split 宿主的 goal_close 会话回收适配：绑定宿主连接后调用 `host.subsession.reclaim`。 |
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
- **子代理会话记录的实时可见性（B9 起停用）**：`sessiond_record.go` 的 `noteRound` 曾把每回合
  正文的有界预览追加进 `Record.History`，`finish` 补终态预览。B9 切换后宿主不再构造这个
  记录写者（`subsession` 不再写旧 workunit 记录，读侧改由 hub 的子会话快照承担）；
  实现与用例保留到 B10c 随执行面整批删除。
- **角色装配表（M1）**：角色差异只存在于 `boot/shared/role_assembly.go` 的三张 `RoleAssembly` 表；内核按 `opts.Role` 查表（`RunSessiond` 定稿，裸构造走 `roleTable()` 懒解析），只读字段、不读角色名。裁剪掉的 host.invoke 方法返回 `ErrCapabilityNotProvided`（"本宿主角色不提供 X"），不许静默成功；表里登记但本进程没装出来的方法保持缺席（`METHOD_NOT_IMPLEMENTED`），不伪装成可用。
  装配链（`sessiond_assembly.go`）同样按表守卫：内建工具面、默认插件激活、子会话存储挂载、
  产品工具面、定时任务工具、Agent Profile、派发端口、teamwork 后端、进度上报器、goal 工具、
  skill_activate、调度能力各由一个字段控制；M5/M6 按角色收窄。**B9 切换**：`session` 角色把
  派发端口、本地子会话派生器、进度上报器、子会话记录存储与 teamwork 后端五项置 false，
  并把 `subagents_*` 从注册表物理移除——工具面只剩作业契约（`session_spawn` / `job_*` /
  `goal_milestone`）；`subsession` 角色暂时保留旧面，B10 整批删除实现。
- **Dot master 装配（v26）**：`--role=session` + `--spec`（spec.dot 必填，缺 parent/task/lease）= master 宿主：身份包走与 teammate 同一份 `applyTeammateWiring`，回合执行器是 `MasterTurnRunner`（只带能力轴——root 主体不套员工权限轴），`host.register` 自报 `pinned`（C-3，板侧复用 user_pinned 记账），装配事实落会话首事件（role=session / member_kind=dot / dot 身份 / spec_hash）。
- **数据根装配与同源比对**：`RunSessiond` 把 `-store` 按启动根绝对化一次，启动首行回显
  `session storage root=<abs>`，并用 `internal/startup.CheckSessionRootMarker` 与 hub 写在
  `<stateDir>/session-root.json` 的权威根比对；不一致显式拒绝并点名两个根。hub 拉起
  sessiond 时传的是绝对路径，子进程不再按自己的 CWD 二次解析。
- 冷启动分段探针（观测先行）：`RunSessionAssembly` 对每个既有装配阶段打一行
  `[probe] stage=<name> ms=<n>`（阶段序：`start` / `runtime` / `skills` / `plugins` /
  `store` / `engine` / `workspace` / `history_inspect` / `activate` / `application` /
  `resume` / `scheduled` / `total`）。输出走 `probeOut`（生产 = 本进程 stderr），
  由 hub 侧启动器汇进 `<数据根>/logs/sessiond-launch-<YYYYMMDD>.log`，与宿主 stdout
  的"冷启动：进程启动 → host.register 完成"读数落同一份文件。探针只观测：
  不改阶段顺序、不改错误语义；`logs/` 属用户数据区，禁止任何清理逻辑。
- `host.resolve` 把用户裁决交给宿主 owner 的审批 broker，审批不以板侧记账代替执行。
- 权限 v2 声明门禁（S1）：静态工具面注册完成（`RegisterBuiltins` / `RegisterProductTools` /
  `RegisterScheduledTaskTools`；仅当装配表声明 `AssembleTeamwork` 时还有 `ConfigureTeamwork` 的
  `team_*` 与 `subagents_*`）后调用
  `runtime.ValidateToolDeclarations()`；任一已注册工具缺 `defaultpolicy.Decl`（Effect / Risk /
  AlwaysAsk / PathArgs）即装配失败并点名工具（fail-closed，不做运行期降级）。MCP 等运行时
  注册的工具在挂载适配器里登记保守声明（`Proc` / `Dangerous`）并打一条日志。
- `SessiondHost` 的写权只认租约与 epoch；收到 `EPOCH_STALE` 或 `lease_revoked` 后停止写入。
- 急停（`host.interrupt`，2026-12-03 重构）：**只暂停、不杀**。宿主先经 `StopTurn`
  端口让应用层落定队列两阶段（第一次 hold、第二次丢弃）与暂停位，再取消本轮 ctx；
  不再 `KillAll` 子进程（那是全局退出的事）。暂停是可读事实（`Paused()`），新回合
  被受理时清位；跨进程子宿主的级联 interrupt 由板侧 `InterruptHost` 完成。
- 会话事件由 Application/message store 落盘；实时通知经 `host.event.publish` 入 lane，
  hub 不再替宿主持久化事件。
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
- teammate/WorkItem 会话只由 hub 回收：sessiond 的 `SessionResetter` 提交
  `host.subsession.reclaim`，不再尝试在自己的 D11 写权域里删除兄弟会话。
- teammate 派工的 `site.worktree` 必须是绝对现场路径；子进程装配时用它与既有
  `Runtime.BindProjectRoot` 绑定 bash/glob 等工具根，使 `workspace=main` 也能看到
  主会话项目，worktree 模式则落在该 Work Item 的现场。
- `execution.parent_workspace_id` 随 spec 传播父会话当前项目格。子进程在 Application、
  记录与领域写入之前调用 `Router.SetWorkspace`，因此子转录、workunit 记录和父侧
  `readbackPlanFor` 使用同一个 project/session 坐标，不再错误落到空项目格。
- `conversation.chat` 是受理型 `host.invoke`：它启动的异步回合必须与单次 RPC
  的 cancel/deadline 生命周期分离。否则 handler 返回时的 `defer cancel()` 会在
  runner 进入 model stream 前取消整个回合。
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
- `ConfigureTeamwork` 在 `RegisterBuiltins` 之后注入 PlanStore/KeyFor，并注册
  `goal_plan`、`goal_work`、`subagent_dispatch`、`subagent_context`、`subagent_accept`、
  `goal_close` 与 `subagents_*`。B9 起它只对装配表声明 `AssembleTeamwork` 的角色
  （`subsession`）生效；`session` 角色不装 teamwork，也不再暴露这一族工具。
  `goal_milestone` **不在这里**：它的唯一注册点是 `backend/tool/registry`
  （与 `session_spawn` 同一角色开关），本包的 `childMilestonesHub.Upsert` 只提供里程碑端口实现。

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
新增子会话能力必须复用 `SubsessionSpawner` 与同一套收尸路径。
子进程的**存活读面**也复用同一份活进程登记簿（`SubsessionSpawner.SubagentAlive`，窄端口
`workunit.SubsessionLivenessPort`）——不许另建第二张存活表；端口未装配时判据回落
`unobserved`（读不到 ≠ 已停）。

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
