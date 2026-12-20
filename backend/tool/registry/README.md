# tools 域

## 生态位

承载 scoped 工具路由与工具注册表状态：受项目根限制的
read/grep/glob/write/edit/bash 工具族（`Router`）、内联工具 provider
（`RegistryState.AddInline`）、权限门控（`PermissionGate`）、**执行网关**
（`ExecutionGateway` + `execution_gateway.go`/`execution_intent.go`，2026-11-20；
  v30 M3 起 `IsStrictDenialReceipt` 导出 strict 沙箱拒绝码词表的判定面——
  hub 侧 Worker 结算的 blocked_permission 分类消费同一词表，不复制第二套字面量）。
沙箱改造：进程类工具 bash/bash_bg 的执行必经它——probe → strict fail-closed →
启动沙箱 provider → 统一生命周期；沙箱能力摘要随 bash 回执 `execution` 字段与
审批卡 `Interaction.Execution` 上报）。主要调用方：
`runtime.go`（RegisterBuiltins、seelexVisibilityPolicy）。

## 职责与非职责

- 职责：`Router` 注册并路由项目作用域工具；`RegistryState` 包装
  framework tools.Registry（超时/中间件/内联工具 + 工具簇属声明）；`PermissionGate`
  做工具调度前的权限检查（allow/deny/ask）；`async_*.go` / `job_*.go` 承载 **作业执行域**
  （子进程调用系契约，受 `limits.async_exec.enabled` 管辖；出厂配置 **true**，
  结构零值仍 false = 旧配置缺这段时能力不出现）。
- 注意：本包**不再承载**任何工具分类判据（`tool_kind.go` 的 `KindOf` 已退役，
  2026-11-11）。工具分类判据唯一落在权限路由组表
  （[`backend/limit/policy`](../../limit/policy/README.md) 的
  `RoutePermissionGroup`）；对外投影不携带分类读数，前端按工具名查 runtime
  快照的 `tool_permission_groups` 目录取权限组。
- 非职责：MCP 工具生命周期（归 mcp 域）、plan 工具族（归 plan 域）。
  **office 文档的预览 / CRUD 不在核内**（2026-12-03 裁决）：项目作用域只保留
  read/write/edit/grep/glob/bash，office 交互归 `plugins/office` 的外部套件动作。

## 与其它域的关系

```mermaid
flowchart LR
    RUNTIME["runtime（组合根）"] --> ROUTER["tools.Router<br/>scoped 工具（filesystem / projectScope / bash）"]
    RUNTIME --> RS["tools.RegistryState"]
    RS --> REG["framework tools.Registry"]
    RS --> MCPD["mcp：重挂载 MCP provider"]
    RS --> TASKD["task：终态工具 provider"]
    ROUTER --> GATE["PermissionGate<br/>middleware"]
    RS --> GATE
    GATE --> REG
```

## 权限判定链（v2：声明 + 两旋钮；S2 已实施）

权限 v2（2026-11-22 起）把判定收敛成**一个函数 + 两个旋钮**：工具自带声明
（Effect / Risk / AlwaysAsk / PathArgs）+ 会话模式（沙箱 × 审批）。判据在上游
`tools/permission/defaultpolicy`（`Judge`），本包只做三件事：提供**声明读面**
（`RegistryState.ToolDecl`）、提供**调用期事实**（`Env`：根 / 目标 / 命令），以及
把被委派面的 ask 折成 deny。

```mermaid
flowchart TB
    CALL["一次工具调度<br/>Registry.Dispatch"] --> MW["PermissionGate.Middleware<br/>解析会话 / 派工单 / delegated"]
    MW --> DECL["声明读面<br/>RegistryState.ToolDecl<br/>静态表 + 动态叠加层"]
    MW --> ENV["调用期事实（permission_judge.go）<br/>Sandbox/Approval · Roots · Targets · Command · Escapes · Opaque"]
    DECL --> JUDGE["上游 defaultpolicy.Judge<br/>（唯一判据）"]
    ENV --> JUDGE
    JUDGE -->|allow| RUN["执行工具"]
    JUDGE -->|ask（主代理面）| APV["既有审批通道<br/>（Gate.Approval）"]
    JUDGE -->|ask（被委派面）| DELEG["delegatedDenyAsk：ask → deny"]
    JUDGE -->|deny| BLOCK["拒绝（EPERM）"]
    DELEG --> REF["AccessRefusal<br/>结构化理由，零审批卡"]
```

**Env 各字段的来源**（每项都只有一处提供者）：

| 字段 | 主代理面 | 被委派面（sub / 带派工单的员工 / 继承档） |
|---|---|---|
| `Sandbox` / `Approval` | 会话模式：`PermissionTierFor` → `MigrateLegacyTier` → `PresetFor`（`ModeFor` 是 S4 的注入钩子） | **mandate**：`workspace_write` × `never` |
| `Roots` | `PathFactsFor` → `scopedRootFor`（worktree 节点根 / 会话项目根） | 同左（派发时 worktree 就是节点根） |
| `Targets` | `Decl.PathArgs` 经 `pathArgsTargets` 抽出 → `resolveScopedPath` 解析成绝对路径（与 handler 同一实现；解析失败即 `Escapes`） | 同左 |
| `Command` | 声明含 `Proc` 时取入参 `command` | 同左 |
| `Escapes` | `ClassifyExec(cmd)` 的 escapes + 路径解析失败 | 同左 |
| `Opaque` | `PathArgs` 为空且 Effect 含 `FSWrite`/`Proc` | 同左 |
| `AllowNet` | 会话级「允许联网」开关（默认 false；`AllowNetFor` 注入读面优先，否则读本门 `sessionAllowNet`）；只交给上游沙箱效果表（`workspace_write` 开关开才含 `Net`，`read_only` 永不含，`full_access` 恒含） | 恒 false（被委派面永不放开出网） |

**两条不可退让的行为**：

1. **被委派面零审批卡**：`Gate` 不为被委派面装 `Approval`，并且 `delegatedDenyAsk`
   在**策略层**把 ask 折成 deny（不依赖"恰好没装 handler"这条装配细节）；拒绝由
   `permission_worker_gate.go` 的 `AccessRefusal` 落成一行结构化理由。
2. **AlwaysAsk 结构性不可绕过**：`Decl.AlwaysAsk` 由 Judge 自己返回 ask（框架
   `Gate.lift` 只是第二道保险）；被委派面同样折成 deny。现在只剩真正对外/不可逆/本地控制面
   动作带它（`im_send` / `memory_delete` / `dot_*` / `dot_dispatch_workers` 等）。
   `web_search` 自 2026-12-18 裁决起**不再**带 AlwaysAsk（只读检索不是对外投递）：
   `full` 档直接放行、不开卡，非 `full` 档由沙箱效果表拒绝（`effect_not_allowed`），
   被委派面同样拒绝且零卡。
   **委派点（`session_spawn` / `job_send`）不带 AlwaysAsk**，跟着会话权限档走（2026-12-17
   裁决）：`full` 放行不开卡、`confirm/auto_high` 问人一次、`plan` 沙箱拒绝、被委派面
   ask→deny 零卡；父子封顶仍由 `ParentCap` 生效（主会话/Dot 全权 → 子全权；worker 再派
   ≤ 父档）。

**接线点**：`registry_state.go` 的 `gate()` 设 `Policy: state.judgePolicy(...)` 并把
`Checker` / `Enforcer` **都留 nil**——两条判据并存会让"谁说了算"取决于代码顺序
（AGENTS.md §8）；Judge 从不返回 pass，框架不会回落到它们。

### 旧判定层（S3a 已删除）

2026-10-16 至 2026-11-22 的判定实现（`permission_enforce.go` 的 `Enforce`、
`permission_policy.go` 的 `classFor`/`callVector`/`ToolFaceForSubject`、
`backend/limit/policy` 的组表主体表 / 档位向量 / 组名单 mandate）已在权限 v2 S3a
（2026-11-22）**整层删除**：验收口径是 `grep` 这些符号零命中（`RolePermissionVector`
的持久化/展示链除外，属 S3b 的前端退场面）。保留下来的只有三样：

- `delegatedExecutionPlane` / `AccessRefusal` / `refusalForDelegatedPlane`
  （`permission_worker_gate.go`）：被委派面的入口判定与结构化拒绝；
- `ToolFaceForContext`（`permission_policy.go`）：按**工具声明 + mandate 沙箱**收窄
  执行面，与 `Judge` 共用 `SandboxMode.Allows`；
- `WithDelegatedExecution`：派工单在 ctx 上的载体（角色名 + 沙箱档）。

档位预设与规则表已随权限 v2 S3b（2026-11-22）删除；判定不读它们，档位键的读面
（`PermissionTierFor` / `sessionTier`）保留到 S4 与四模式入口同批替换。

## 核心实现

- `Router`：Deps 闭包注入 Runtime 能力（filesystem/projectScope/docker
  恢复/诊断），注册 read/write/bash 等工具。路径根解析顺序：worktree 节点作用域
  （`SceneScope.WorkspaceID`）→ 执行 ctx 的**会话键**（`Deps.SessionKey`，生产为
  telemetry 会话 ID）对应的项目根 → 进程默认根。后台/并行会话因此不会借用视图
  会话的项目根（工作区污染回归见 `router_session_root_test.go`）。
- **前台工具调用的终止（停止按钮）**：同步 `bash` 的 run 挂在回合 ctx 上，
  点停止 = 取消该 ctx。它与后台作业共用**同一份**进程树装配（现由
  [`backend/limit/sandbox`](../../limit/sandbox/README.md) 的 native 执行提供方实施：
  `newProcessTreeCommand` + `startWithProcessTree`）= `security.ProcessTree` +
  `ConfigureProcessTree` + `cmd.Cancel = tree.Terminate()` + `WaitDelay`，两条链只传各自的
  `runCtx`（装配回归见 `process_tree_assembly_test.go`）。所以停止（以及 `timeout` 到点）
  终止的是**整棵树**：只杀直接 shell 时，它派生的孙进程会继续
  跑、继续握住输出管道，`cmd.Wait` 于是要等孙进程自己退出——"停止工具调用"就变成"点了
  停止还要再等几十秒"（回归用例 `stop_foreground_run_test.go`）。反过来，后台作业用
  `context.WithoutCancel` 摘掉了回合 ctx，**停止按钮不杀它们**：生死只由
  `job_kill(handle)` 与 `asyncHardCap` 决定。
  **有意不并的只有 `runCtx`（超时 / 取消策略）**：两条链长得像但语义不同——后台是
  `context.WithTimeout(context.WithoutCancel(ctx), asyncHardCap)`（受理回执一返回本次调用的
  ctx 就失效，沿用它会把刚起的命令连带杀掉），同步是
  `context.WithTimeout(ctx, r.scopedToolTimeout(...))`（受本次调用预算约束、可被"停止"取消）。
  把这两条并成一条，要么后台命令被回执后的 ctx 杀掉，要么前台命令再也停不下来。
- `RegistryState`：framework registry 包装 + `InlineProvider` 累积
  RegisterTool 产品工具（重名覆盖、快照重建）。
- `PermissionGate`：middleware 闭包捕获，运行时原子更新。**权限档位按会话解析**（`SetPermissionTierFor` / `PermissionTierFor` / `effectiveTierLocked`，空会话 ID = 进程级默认面）：middleware 由执行 ctx 取会话（`SessionFromContext`），把模式经 `MigrateLegacyTier` 折算成两旋钮交给 Judge；checker 一律是 base 表（权限 v2 起没有"按主体类/档位选表"）。被委派面由 `delegatedExecutionPlane` 识别（派工单 ctx 标记或 SubAgent 场景作用域），零审批卡。`SetFullAccess*` / `FullAccessFor` 保留为兼容壳（⇔ `full`/`manual` 档）。
- `computer/`（子包）：桌面 computer use 原语 + Seelex 侧工具族（`computer_*`）；
  工具面只依赖注入闭包（注册面/媒体分区/随图队列），原语平台无关桩保持跨平台
  可编译。输入注入类工具对子代理不可见（见 `policy.go` 的
  `isComputerInputTool`）。
- 能力面切换工具的可见性（`policy.go` 的 `Policy.Filter`）：`switch_plugin` /
  `switch_mode` 只对**主代理面**可见；被委派执行面（`delegatedExecutionPlane(ctx)`，
  覆盖跨进程派工单 ctx 与进程内子代理 SceneScope）一律隐藏。判据名
  `capabilitySwitchTool` 是唯一实现，`sceneScopeExcludedTool` 与 `Filter` 都读它。
  动因：切插件会改写 system prompt 与工具面，稳定前缀一变上下文缓存整段失效
  （2026-12-19 用户裁决：子代理不能切 plugin，自己或 main 都不行）。隐藏发生在可见性
  策略这一处，派发侧复核同一策略，模型看不到也调不通。
- `skill_activate` 对委派面**可见且可调用**（2026-12-20 用户裁决），不纳入
  `capabilitySwitchTool`；范围边界改由 `skill_activate` handler 按 ctx 的角色装配插件
  列表查 `skill.Registry.GetForAssembly/VisibleSkillsFor`（装配外技能不可激活，不能切插件，
  但可激活本角色装配插件内的技能）。主代理仍按 activePlugin 既有行为解析。

### 作业执行域（子进程调用系契约，`async_*.go` / `job_*.go`）

**契约 = 一个 interface、Add + 四个管理动作**（`job_contract.go` 的 `JobTool`）：

```text
Add(ctx, JobSpec)            → []byte   派发并立刻返回受理回执（handle + log_path）
Status(ctx, JobHandle)       → []byte   只读看进度（不推进游标、不消费输出）
Fetch(ctx, JobHandle)        → []byte   取回增量（消费式：取过的不再给第二次）
Kill(ctx, JobHandle)         → []byte   终止执行体（进程树 / 取消级联），已产出内容不丢
Done(ctx, JobHandle)         → []byte   销项一个已终态的作业（终态只由执行体判定）
```

出参一律 `[]byte`（JSON 载荷）：载荷就是将来要交给模型/前端的结构化输出，先转成
string 只会让每个调用点多做一次编解码往返；框架的 `ToolHandler` 只吃 string，所以
转换点只留在**工具边界**那一处。

三类作业共用**同一张登记表、同一套状态机**（`asyncRun.kind`）：

| kind | 谁派发 | 执行体 | 谁触发终态 |
|---|---|---|---|
| `process` | `bash_bg` | 后台 shell 子进程（进程树可终止） | 运行体系（`awaitAsync` 被动） |
| `inline` | `read_batch` | 进程内读扇出（取消靠 ctx） | 运行体系（goroutine 收尾，被动） |

两类作业的派发工具都**只派发、不等结果**：后台命令与扇出读都没有"阻塞到全部跑完"
的分支（阻塞期间模型没有下一次调用，`observe`/`kill` 就没有入口）。B10a 起旧的
`subagent` 作业类别与 `subagents_*` 管理工具已删除。

**下级会话（plan §4.8，2026-12-12）**是同一张作业面上的第四个执行体类别，不再是第二套
管理工具：本包定义窄端口 `ChildSessions{Spawn, Send, List, Output, Stop, Close}` 与
`Milestones{List, Ready, Upsert}`（`child_sessions.go`），实现在装配处注入（B6-2 的 hub 适配器、
B7 的 dot 账本适配器）；registry 不落盘、不解析拓扑表。`job_*` 同时接受 `bt-*` 与下级
会话 ID：观察/取回/停止/归档按句柄路由到登记表或上述端口。`job_output` 对下级会话额外
接受 `wait_ms`（上限 30000，0 = 不等待）。对账只在 `job_*` 入口与装配面显式调用时向
`ChildSessions.List` 发现一次，写入只读缓存（不写任何拓扑表）。
`goal_milestone` 的唯一注册点在 `milestones.go`：与 `session_spawn` 同受
`Deps.RegisterChildSessionTools` 开关，且仅当 `Deps.Milestones` 装配时注册；语义收窄为
「在上级会话自己的拓扑表里增改里程碑（标题、依赖、状态）」，不要求先有计划，也没有成员
与工作项。落盘判据只在 `store/sessiontopology.UpsertMilestoneIn`，本包只定义端口与参数形状。

### 句柄自带来源（作业身份层，2026-10-15）

本域的后台作业表与 Seele `jobs.Manager` 的团队作业表**在同一个进程里并存**，各表自己维护
派发序号。两边曾经共用同一套句柄形状（都从 `a1` 起），于是把一张表的句柄交给另一张表的管理
工具会**静默命中一条无关作业**（审计 `docs/2026-10-15-teamwork-defect-audit/README.md` D1，
真实会话里发生过 leader 想停 teammate 的 `a5`、却销掉一条无关后台作业并收到"成功"）。

现在的口径：

| 表 | 派发面 | 句柄 | 管理工具 |
|---|---|---|---|
| 后台工具作业 | `bash_bg`（process）/ `read_batch`（inline） | `bt-<seq>` | `job_*` |
| 下级会话 | `session_spawn`（经 `ChildSessions` 端口） | 会话 ID（无 token） | `job_*`（`job_send` 追问） |
| 团队作业 | `goal_work`（teammate，Seele `jobs.Manager`） | `bteam-<seq>` | `goal_*` 团队面 |

- **文法与判据只有一处**：`contract/dto/job_namespace.go`（`JobHandle` 铸造 /
  `JobNamespaceOf` 识别 / `JobHandleSeq` 解析）。分隔符是文法的一部分——`bt` 是 `bteam` 的
  前缀，只有带上 `-` 匹配，`bteam-3` 才不会被判成 `bt-` 那一族。
- **本域铸造**在 `async_exec.go` 的 `beginJob`（按 kind 取 token）；团队表由 Seelex 注入的
  命名器给出（`backend/engine/assemble/teamwork_job_namer.go`）。
- **跨表拒绝判据已删除（plan §4.8）**：`job_*` 不再只认 `bt-*`；下级会话 ID 同样可
  观察/取回/停止/归档。未知句柄仍显式报错（登记表或端口给出"找不到"），不会静默命中
  无关作业。
- 工作表格行 ID 仍是 `async:<handle>`（`async:` 是**行**命名空间，与句柄命名空间正交），
  前端与看板因此不需要认识 token。
- 管理面按动词拆成四个工具名（`job_list` / `job_output` / `job_kill` / `job_close`）；旧
  `subagents_*` 管理面已在 B10a 删除。

### 实际壳的单一事实源（2026-10-15）

`bash` / `bash_bg` 到底在哪条壳里执行，是一条**装配期解析一次**的结论（`shell_fact.go` 的
`ResolveShellFact`：Git Bash → PATH 上的 bash（WSL 的 bash 被拒）→ PowerShell → cmd → sh），
进程内缓存。**执行层与模型面读同一份**：

- 执行层：`scopedBashCommand` 直接取事实里的 `Path` + 方言 argv（不再每次现算）；
- 模型面：两个工具的描述各带一句 `DialectHint`（本机壳是 POSIX 还是 PowerShell、该用哪些命令），
  系统提示词另有一段 Environment（由组合根经 `contract.Dependencies.EnvironmentSection` 注入，
  装配期定值 ⇒ 稳定前缀）；
- 权限表：按方言分槽的免打断规则表已随权限 v2 S3b 删除——判定只走 Judge 的两旋钮，
  同源约束现在只管执行层与模型面。

为什么必须同源：模型写命令的语法必须与本机执行壳一致，否则会"**过闸即死**"——模型按
POSIX 写、执行层跑另一个壳、命令失败，只拿到一条执行错误（审计 D4）。
判据在 `shell_fact_test.go`（事实稳定 + 执行同源 + 方言进模型面）。

工具面与形状：`bash`（唯一的 shell 入口：串行、同步，**不再有 `background`**；
只读形态的免打断由权限模式表承担）/ `bash_bg`（`Add`，**必须带
`description`**——它是工作打点表的行标题）/ `read_batch`（一次派发 N 个读作业）/ 以及
作业管理面的**四个动词工具**（§7 拆分，取代 `job_*(op=…)`）：

| 工具 | 副作用 | 口径 |
|---|---|---|
| `session_spawn` | 派发 | 建一个下级会话并立刻返回句柄；`title` + `input` 必填，`profile`（子代理角色 = Agent Profile id）与 `milestone` 可选（未就绪的里程碑在派发前拒绝；不带里程碑也能派发）。`profile` 先过语法检查再对 Agent Profile 目录落"真实存在且可派发"判据：**省略 / 空串** = 未指定角色 → 回退通用子代理 `general-purpose` 照常派发（回执不带异常）；**显式指定但不成立**（不存在 / 不可派发 / 语法非法）→ **派发前直接报错**，不创建子代理、不落一条"失败但仍派发"的记录，错误点名该角色与目录给出的理由（同批其它子代理不受影响） |
| `goal_milestone` | 写拓扑表 | 在上级会话自己的拓扑表里增改一条里程碑：`id?` / `title?` / `depends_on?` / `status?`，标题与 ID 至少给一个；不要求先有计划，无成员与工作项 |
| `job_send` | 派发 | 只对下级会话句柄有效，经 `ChildSessions.Send` 投递；`bt-*` 显式报错 |
| `job_list` | 只读 | 本会话一张表：`bt-*` / `bs-*` 与下级会话行；`state` 过滤；`handle`/`handles` 收窄。不等待、不消费 |
| `job_output` | 只读 | `bt-*`：未交付增量，**缺省非消费**（游标不动、终态不销项）；`consume:true` 才提交。下级会话：最近一轮读数，`wait_ms` 有界等待（上限 30000，0 = 不等待） |
| `job_kill` | 停 | `bt-*` 终止进程树/取消级联；下级会话走 `ChildSessions.Stop`。已产出内容**保留可读** |
| `job_close` | 归档 | `bt-*` 在途先拒、终态销项；下级会话走 `ChildSessions.Close`。**产出/正文保留**（归档 ≠ 删除） |

**派发期角色校验的两种口径**（判据只有一份，"不成立时怎么办"是调用点策略）：

- 判据：`child_sessions.go` 的 `checkSubagentRole` —— 空串 = 未指定 → 回退
  `general-purpose`；语法非法 / 目录判定不存在或不可派发 → 角色不成立。目录侧的
  "真实存在且可派发"只有 Agent Profile 目录的 `ResolveForDispatch` 一份（tool 层不得
  import engine 层，backend 内部依赖边是冻结台账），因此"不存在 / 不可派发"的理由
  由目录端口原样给出、registry 只透传，不自建第二份名单或词表。
- **工具路径**（`session_spawn`，`resolveStrictSubagentRole`）：角色不成立 → **当场拒绝、
  不派发**（2026-12-18 用户裁决：显式点名查不到的角色是调用方的决策失误，回退只会开出
  一个没点名的工种、还把错误藏进回执）。
- **hub 批量派发路径**（`dot.dispatch.create`，`boot/hubapp/hub_roles.go` 调既有导出
  `ResolveSubagentRole`，`application/hub/server/dot_dispatch_rpc.go` 做策略）：角色不成立 →
  **派发前拒绝该 Worker**（不建会话、不落账）+ 逐项点名（哪个 Worker / 哪个 role / 目录给的
  理由）的明确报错；同批其它 Worker 照常派发（一个失败不阻断整批）。2026-12-18 与工具路径
  对齐：显式点名查不到的角色是调用方的决策失误，回退只会开出一个没点名的工种、还把错误藏进
  回执。没点名角色的 Worker 仍回退 `general-purpose` 照常派发（"不会裸跑"的缺省，两条路径
  一致）。判据仍是本包那一份 `checkSubagentRole`，hub 侧只转调、不建第二份名单或词表。

两处收尾的差别是刻意的一处：`job_close`/`job_output(consume=true)` 里的**归档**走
`archiveKeepLog`（保文件），只有"最后一段增量已交付进 transcript"的 `fetch` 终点才走
`retire`（删文件）——见 `async_exec.go` 两函数注释。

下级会话不在本进程的后台作业表里：`ChildSessionRunsSnapshot` 从对账缓存投影已到终态的
下级会话（`Kind=child_session`，未到终态不出现以清掉自动回填幂等账），
`ChildSessionActivityEvents` 在派发/追问成功后唤醒装配层的完成观察者；
两者由 `assemble.Runtime` 转发、经 `CompletionDeps.ChildRuns` 进入同一套自动回填判据。

派发只返回**受理回执**
（`{status:accepted, handle, log_path, state:running}`，不含作业输出），
`tool_call`/`tool_result` 的配对就在这一次调用里完成。每一问一答都是正常的相邻工具对，
所以历史只追加、不回写，也不需要
"结果到达时把空闲会话叫醒"那条链路（它必然回闯 `ChatStream` 全程持有的会话锁）。选型与
实测见
[`docs/2026-09-24-async-tool-deferred-ack/README.md`](../../../docs/2026-09-24-async-tool-deferred-ack/README.md)
§0（P4/P5 证明迟到 `role=tool` 在 wire 层非法，P7 证明轮询形态不破前缀缓存）与 §10。
契约与打点见 [`docs/2026-09-26-subprocess-contract/tool_concurrency_design.md`](../../../docs/2026-09-26-subprocess-contract/tool_concurrency_design.md)
§A/§B 与 [`docs/2026-09-26-subprocess-contract/tool_calling_step0_contracts.md`](../../../docs/2026-09-26-subprocess-contract/tool_calling_step0_contracts.md)。

串行与后台之间有一条**时长线**（`serialBashBudget` = 5 分钟）：显式 `timeout` 超过它的
`bash` 调用被拒绝，并被指向 `bash_bg`（`auditSerialTimeout`）。取拒绝而不是
按预算截断：截断是静默降级——模型以为给了 30 分钟，命令在第 5 分钟被杀，工作白做且没有
任何信号说明该换入口。作业面关闭时**不**审查：没有 `bash_bg` 可派发，拒绝一条长命令等于
既不执行也不给替代路径。没声明 `timeout` 的调用同样不审查（没有"声明的时长"），长命令该
去哪由描述与系统提示词负责说明。这条线的数字在三份工具描述与
[`assets/system/instructions.md`](../../../kernel/prompt/assets/assets/system/instructions.md)
的 `Long-Running Commands` 段里各出现一次，来源只有 `serialBashBudget`：
`serial_bash_budget_test.go` 同时钉住拒绝、边界、开关不误伤与"提示词里的数字就是代码执行
的数字"。

文件分工按"契约 / 表 / 执行体 / 工具面 / 探针"五份（`async_exec.go` 单文件曾长到 608 行
且职责混合，命中仓库根 `MEMORY.md` 的上帝文件判据）：

- `job_contract.go`：`JobTool` 契约 + `jobManager`（四个管理动作的唯一实现；批量入口
  `FetchMany`/`StatusMany` 也在这里，单条与批量共用 `fetchOne`/`polledPayload`）。
- `job_tools.go`：`job_*` / `bash_bg` 两个工具面与 schema/描述。
- `read_batch_tools.go`：`read_batch` 工具面（inline 读作业派发、schema/描述与受理回执解码）。
- `scoped_names.go`：**项目作用域工具名单（唯一一份）**（P21-31 归位）——六个名字常量
  （`ReadFileToolName` / `GrepSearchToolName` / `GlobToolName` / `WriteFileToolName` /
  `EditFileToolName` / `BashToolName`）+ `ProjectScopedToolName(name) bool`。名单有两个消费面：
  `Router.Register` 登记它们、装配层的 `RegisterTool` 拒绝在作用域表就绪后再注册同名工具——
  两处各写一份就会漂移（新加的项目作用域工具被晚注册顶掉，或莫名其妙被拒）。
- `path_gate.go`：**路径门前移**（P1 / M2-C5）——把 ProjectScope 越界检查放在权限门
  **之前**（事件 → 路径门 → 权限门 → 诊断 → handler），越界路径直接拒、不先弹审批。
  路径根解析与 handler 同源（`resolveScopedPath`，含 SceneScope worktree 根）；
  本文件只维护"哪个工具的哪个入参是路径"的表（`path` / `paths[]` / `workdir`）。
- `tool_decl.go`：**权限 v2（S1）工具声明启动门禁 + 动态声明叠加层**。
  `ValidateToolDeclarations` 在装配完成时校验"每个已注册工具都有
  `defaultpolicy.Decl`"，缺失即返回点名工具的错误（`RunSessionAssembly` 据此中止启动，
  fail-closed）；`DeclareProviderTools` / `DeclareDynamicTool` 给运行时挂载的 provider
  （MCP 等）登记保守声明（`Proc` / `Dangerous`）并打一条日志，不静默放行。
  静态声明表只有一份，在 `backend/limit/policy/decls.go`；本文件只补"静态表里没有"的
  动态工具，静态命中优先。
- `job_run.go`：等待预算与执行体收尾入口。
- `async_exec.go`：句柄表与状态机（`running/done/failed/killed`）、载荷渲染。
- `async_run.go`：派发、`awaitAsync` 收尾、进程树与输出目录回收。
- `async_probe.go`：只读探针（`AsyncRuns` / `AsyncRunEvents` / `AsyncOutputTail`）——回答界面上的
  "是什么、在跑什么、现在怎么样、最后几屏说了什么"，前两者不推进游标、不进上下文；
  `AsyncOutputTail` 同样**不消费输出**（取回语义只属于 `job_output(handle, consume=true)`），只给详情
  弹窗一个日志末尾的有界窗口（UTF-8 边界对齐、控制字符与 ANSI 转义清洗）。
- `scoped_names_test.go`：**跨实现一致性**——用 `Deps.RegisterTool` 桩捕获注册面实际登记的名字，
  与判据面的名单逐一对账（两处各写一份名单就会在这里红）；名单之外的名字（含大小写变体与
  `bash_bg` / `read_batch` 这类同族名字）一律不算。

- `asyncRegistry`：单锁句柄表。句柄 `<token>-<seq>`（本表是 `bt-` / `bs-`，token 表与文法见
  `contract/dto/job_namespace.go`；seq 单调，不能用 `len(runs)` 推——驱逐过
  已完成项后会同号，两条执行共用输出文件）；去重键 = 会话+命令（只在 `state=running`
  期间生效，一次失败不得永久封死这条命令）；在途上限 32、记录槽 256，驱逐最老的已完成
  记录时**连带删输出文件**（记录槽有上限、文件没有，否则长会话把临时目录无界撑大）。
  `begin`/`snapshot` 都按值返回副本：表内那条记录的 `state/exit` 由执行体收尾在锁内改写。
- 执行体：`context.WithoutCancel` + 自带 `asyncHardCap=10m`（可通过 `bash_bg` `timeout` 进一步收窄）且 `Stdin=nil`（强制 EOF 防止非交互子进程挂死）。`job_*` 的四个 op（`observe` / `fetch` / `kill` / `done`）均为严格非阻塞瞬时操作，不暴露阻塞 `wait_ms`；作业到达终态后经 `job.finished`（携带 `state` / `exit_code` / `tail_summary`）触发后台自动回填续跑。同步路径的
  `scopedToolTimeout` 在这里不适用——受理回执一返回，本次工具调用的 ctx 就失效，沿用
  它会立刻杀掉刚起的命令。硬超时合成 `exit=124`、被杀合成 `exit=137`，两者都把注记写进
  输出文件（否则模型只看到"命令突然结束"）；正常退出、硬超时、被杀、执行体 panic 四条路
  都必须落到 `finish` 恰好一次。
- `read_file`：极简单协议 `path`（必填）+ `offset`（1-based 首行，默认 1）+ `limit`（最多返回行数，默认 2000）；始终返回带 1-based 行号的文本行 `N\t<content>`（单一输出格式，无 `line_numbers` 开关）；截断时末尾追加 `[read_file: truncated; next offset=X]`；空文件返回空串；`offset` 越界显式报错。保留读取前 `os.Stat` 大小门禁（`Deps.ReadFileMaxBytes`，来自 `limits.read_file_max_bytes`，默认 1 MiB；超限报错并引导 `read_tool_result`）；旧 `streamWindowLines`/`windowLines` 及 `start_line`/`end_line`/`line_numbers` 已删除。描述引导优先 `read_file(path,offset,limit)`，避免在 Windows 下用 `bash` 的 `sed -n` / `Get-Content`。
- `grep_search`：极简三字段 schema `pattern`（必填，Go 正则逐行匹配）+ `path`（可选，文件或目录）+ `include`（可选单个 glob，支持 `**`，按相对路径或 basename 匹配）；非法正则返回 `grep_search: invalid args: invalid regex: ...`；空 pattern 显式报错。输出为紧凑文本 `path:line:content`（保留原始缩进，仅去行尾 `\r`）；固定内联上限 250 条（`grepInlineLimit`），超限时末尾追加一行 `[grep_search: truncated at 250 matches; narrow path or include]`；无命中返回 `No matches found.`。匹配判据集中在 `grep_tools.go` 的 `newLineMatcher`；隐藏目录/重目录跳过与遍历超时截断语义保留。
- `glob`：`pattern` + `path`；递归匹配复用 `matchGlobPattern`，按相对路径（slash）或 basename 匹配并支持 `**`（如 `pkg/**/*.go`）；跳过隐藏目录与 `heavyDirNames` 重目录。
- **进程树终止靠 `security.ProcessTree`（Windows = Job Object，POSIX = 进程组）**：
  `exec.CommandContext` 到点只杀直接子进程（bash），`taskkill /T` 也杀不到——MSYS2/Git Bash
  的 fork 子 shell 不一定挂在直接父进程下，实测 `bash -c "(sleep 0.5; echo GRANDCHILD) &
  sleep 25"` 在 150ms 被 `/T` 杀掉后 GRANDCHILD 仍落进日志。Job Object 不看父子关系，
  且 `KILL_ON_JOB_CLOSE` 让"执行体收尾时关句柄"成为唯一确定的回收点。Job 建不出来时
  退化成按 PID 杀，`Degraded()` 说得清——此时不得主张"整棵进程树已终止"。两条链读的是
  **同一个判据**（`backend/limit/gate/process_tree_windows.go` 的 `Degraded()`：Job 没建成 **或** 进程没挂进去），
  只是读数通道不同——后台链折进探针的 `Degraded` 栏与观察行（`async_probe.go:64`/`:127`），
  同步链发一条 `bash.process.degraded` 诊断（`router.go` 的 `noteProcessTreeDegraded`，回归见
  `process_tree_degraded_reading_test.go`）：同一件事不许一条链说得出口、另一条链瞒下。
- `cappedLogWriter`：输出在 1MiB 处截断，超上限只丢字节、**仍向子进程报告已消费**
  （报短写会让命令自己异常退出，那是把基础设施限制伪装成命令失败）。
- 增量交付：`cursor` 是"已交付给模型的文件偏移"，每次取回最多带 4000 字符的**新增**
  部分——反复轮询同一句柄不会把整份日志重播进上下文（这是轮询型唯一真实的 token 风险）。
- 会话销毁即杀：`Router.CloseSessionAsync(sessionID)` 由 `Runtime.ReleaseSessionAsync`
  转给 core，在会话删除/归档时调用。句柄表按会话持有执行体，会话没了就没有任何取回/终止
  入口——不杀就是无人认领的孤儿进程，而工作打点表会一路显示 running。
- `AsyncPendingFor(sessionID)`：只读计数本会话在途执行。它是 core"无进展预算"的判据输入：
  异步载荷刻意不含时间戳（含了就每轮白烧前缀缓存），所以一条**安静**的长命令的两次取回
  必然逐字节相同，按载荷字节算进展会把还在跑的回合判死。
- 实时探针（`async_probe.go`）：`AsyncRuns()` 把登记表采样成"是什么（description）、
  在跑什么（command）、现在怎么样（state / exit / 已产出字节 / 末行 / 耗时 / 是否降级）"，
  `AsyncRunEvents()` 是它的变化信号口（容量 1、latest-wins）。三类来源发信号：派发与终态
  （`begin`/`finish`）、以及**有新字节**（`cappedLogWriter` → `noteOutput`，按
  `asyncProbeThrottle=1s` 去抖；安静没输出的命令不刷信号）。探针不推进 `cursor`，也不进
  上下文——命令行原文、绝对路径、时间戳只到 GUI；`asyncPayload` 那份仍受"确定性、不含
  路径"的缓存纪律约束。宿主投影编排见 `application/execution/table/runtime.go`。
- 开关（`Deps.AsyncExecEnabled` ⇐ `limits.async_exec.enabled`，**出厂 true**；结构零值仍
  false，旧配置文件缺这段 = 关）：关闭时作业工具（`bash_bg` / `read_batch` /
  `job_*`）都不注册、`bash` 收到旧入参 `background=true` 也直接报错。**关就是关**，不得静默降级成同步执行
  （与 `backend/limit/gate/sandbox.go` 头注同源）。常驻开的已知代价：这几个入口的 schema
  每轮常驻（实测三个入口约 213 token/轮，A/B 报告 §4 r1）。
- 完成回填（打点 K-5）：终态迁移那一刻算一次**有界摘要**（≤512B：状态 + 退出码 +
  行数 + 字节数 + 有界末行），投影（`application/execution/table/runtime.go`）把它回填进
  请求尾部打点块——在途行带标题、完成行带摘要，取回/销项后行才消失。摘要按轮重播，
  所以它是**严格有界**的；全文只走 `fetch` 或 attachments 里的日志路径。
  `Notified` 位是回填幂等键：重复 `finish` / 重复 `done` 不产生第二次回填
  （`finish` 与 `CompleteJob` 都以"状态非 running 即返回"做同一次守卫）。

## Review 要点（本域最容易出错的地方）

- `state/exit/killRequested/cmd` 只能在 `g.mu` 内读写；终止动作（taskkill / TerminateJobObject）
  必须在锁外做——`finish` 也要这把锁。
- `killed` 意图只能在终止**确认成功**后落（`markKilled`），否则状态会跑在进程前面。
- 载荷新增字段前想清楚：它会永久留在可缓存前缀里，任何"每次都不一样"的字节都在白烧预算。
- 派发返回前若 `attach` 没落上（记录被驱逐/关停），执行体必须自己 `tree.Close()`，否则漏 Job。
- 探针读表（`infos`）只能在锁内取字段，文件 `stat`/读末窗一律在锁外做——一条狂写日志的
  命令不得挡住派发与收尾。信号是**非阻塞**发送（持 `g.mu` 时），消费者慢就让它丢，
  读侧自己汇聚。
- `asyncProbeThrottle` 只限制发信号的频率，不参与"进程还活着吗"的判断；终态一律由
  `cmd.Wait` 的返回说话。新增按墙钟猜状态的判据一律拒绝。
- 给后台执行加字段时先说清它属于哪一层：`asyncRun`（表）→ `AsyncRunInfo`（探针，可带
  路径/时间/命令原文）→ `asyncPayload`（进上下文，必须确定性、不含路径）。三层字段混用
  就是拿缓存预算换界面便利。

## 数据流

RegisterBuiltins → Router.Register → framework registry；每次工具调度 →
permission middleware → handler → 诊断/遥测钩子。

## 依赖方向

允许依赖：`fs`、`security`、`internal/model`、`framework tools`、
`framework types`、`framework tools/permission/defaultpolicy`（v2 声明词表）、
`backend/limit/policy`（静态声明表与保守声明）。禁止依赖：seelebridge 根包及其它域。

## 并发、存储、安全

`Router`/`PermissionGate` 自带锁；路径经 `security.ProjectScope` 校验；
bash 诊断观察者 panic 隔离。作业域：`asyncRegistry` 单锁（执行体 goroutine 只写
自己那条，读侧在 handler 里，文件 I/O 一律在锁外）；句柄只对本会话有效，跨会话
取回/终止/销项直接拒绝；执行体脱离工具 ctx（`context.WithoutCancel`），存活上限由
`asyncHardCap` 自带；输出目录归本进程，`CloseAsync` 当场试删，删不动（还有句柄没关）
就由最后一条 `finish` 补删，关停后 `begin` 直接报错而不是新建一个没人回收的目录。
**`bash_read` 已删除（2026-10-15）**：它当年是"只读名牌 + 服务端语法判定"的分裂面
（`security.ClassifyCommand`/`ExplainCommand`，随它一起删除），实测 479 次调用有 165 次
（34.4%）折在判定上，而判定侧本身还与本机执行壳错位（白名单是 POSIX 词表、壳退化成
PowerShell，放行也执行失败）。命令面因此只剩 `bash` 与 `bash_bg`；读文件走
`read_file`/`grep_search`/`glob`。

**免打断的读命令**改由 `bash` 的**模式白名单**承担（`backend/limit/policy/policy.go` 的
`bash` Patterns：`git *` / `ls *` / `cat *` / `head *` / `tail *` / `pwd` / `go test *`
… ⇒ `ActionAllow`），其余形态落到 `ActionAsk`。模式匹配比服务端分类弱，所以这里刻意
只放保守形态（无管道、无重定向、无替换）。

## 扩展方式

新增 scoped 工具：扩展 `Router.Register`；新增内联产品工具：`AddInline`（簇属由
`backend/limit/policy.DeclaredToolMeta` 按路由组表自动填，新工具名必须先在**路由组表**里分封，否则
`RegistryState.UndeclaredTools()` 会把它列出来）。**v2 声明同样必需**：静态工具要在
`backend/limit/policy/decls.go` 的声明表里补一行，否则 `ValidateToolDeclarations`
会让启动失败；运行时动态注册的工具必须走 `DeclareProviderTools`（注册适配器），
不得绕过声明直接 `Registry.Register`。新增作业类型：实现 `JobTool`
（`Add` + `Status`/`Fetch`/`Kill`/`Done`，管理动作委派 `jobManager`）并把执行体接进
`asyncRun`——派发回执必须在自己的单元内完成配对，不得引入"迟到补记"写回历史中段的链路。

## Review 指南

- 路径是否可能逃逸项目根；路径门是否仍在权限门之前（越界不该弹审批）；权限中间件是否在
  注册表构造时正确闭包捕获。
- 后台执行体**不得**继承工具调用的 ctx 或 `scopedToolTimeout`（回执一返回该 ctx 就
  失效）；新增清理路径都要问"终态是否恰好合成一次"。
- 回执与取回的载荷必须确定性（不含时间戳/耗时）：这些字节会永久留在可缓存前缀里。
- 取回只能交付增量并推进 `cursor`；把整份日志重播进上下文会同时烧 token 和破前缀。
- `job_*` 的 `handles` 批量取回共用**一份**等待预算（deadline 只建一次）：新增
  批量路径时不得把预算按条数相乘——那是把"一次等一批"变回 N 次串行等待。`kill`/`done`
  一次只认一条句柄（kill 会终止整批共用编排，销项是逐条的确认）。
- 终态只由执行体判定：模型侧 `done` 只能销**已终态**的行，对在途作业必须报错并要求
  `kill`；`finish`/`CompleteJob` 必须以"状态非 running 即返回"守住"只迁移一次"。
- 摘要与投影都必须按**字节**封顶（末行按字符截断再拼进摘要，混着算会悄悄超限）。
- 开关新增一处生效就要同步三处（schema / 注册 / handler），且关闭态必须报错而非降级。
- **声明不能漏**：任何新增注册路径都要回答"这个工具在 `policy/decls.go` 里吗"。
  动态 provider 必须经 `DeclareProviderTools` 登记保守声明——绕过它注册的工具
  会在装配完成时被 `ValidateToolDeclarations` 点名（fail-closed，不是运行期降级）。

## 测试与验证

`go test ./backend/tool/registry/...`（router_test、permission_state_test、
async_exec_test：回执不含输出、增量拼接恰好一次、跨会话拒绝、未知句柄报错、去重只在
在途、在途上限、驱逐连带删日志、截断不报短写、wait_ms 归一、开关三处同步、权限组）。

权限 v2（S2）的判定验收在 `permission_judge_test.go`（经**真实 registry**）：
`TestJudgeMatrixMainPlane`（4 模式 × 动作矩阵）、`TestDelegatedPlaneNeverOpensApprovalCard`
（被委派面零卡 + 沙箱外 `AccessRefusal`）、`TestAlwaysAskCannotBeBypassedInFullMode` /
`TestAlwaysAskDelegatedPlaneDenies`、`TestJudgeSandboxEscapeDeniedInEveryMode`、
`TestDelegationPointsAskThroughAlwaysAsk`、`TestJudgeIgnoresLegacyRuleTableAndEnforcer`
（只有一条判定）。能力面切换工具的可见性验收在 `policy_delegated_plane_test.go`
（`TestPolicyDelegatedPlaneHidesCapabilitySwitchTools` / `TestPolicyRootPlaneKeepsCapabilitySwitchTools` /
`TestDelegatedPlanesAgreeOnCapabilitySwitchTools`）：委派面隐藏 `switch_plugin`/`switch_mode`
但保留 `skill_activate`。被保留的旧层用例只剩会话隔离/状态/档位目录三组。

声明启动门禁的行为用例在 `backend/engine/assemble`（`TestUndeclaredToolFailsAtStartup` /
`TestRegisteredToolsAllDeclared`），源码侧判据在 `test/`（`TestEveryRegisteredToolHasDecl`）。
真实 API 的形态与经济性冒烟（opt-in，不进 CI）：

```text
# wire 层：P1–P7（轮询形态合法且不破前缀缓存）
go test -tags asynclive . -run TestAsyncWire -count=1 -v
# §8.3 五指标 A/B（两臂只差 limits.async_exec.enabled）
go test -tags manualsmoke . -run TestManualSmokeAsyncAB -count=1 -v -timeout=60m
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### child_sessions.go

- `func (c *childSessionRows) store(sessionID string, list []ChildSession)` — 只读对账缓存按上级会话键存最近一次 List 的结果。
- `func (c *childSessionRows) lookup(sessionID, handle string) (ChildSession, bool)`
- `func (r *Router) RegisterChildSessionTools()` — 注册下级会话工具面（session_spawn / job_send）。
- `func sessionSpawnSchema() map[string]interface{}`
- `func jobSendSchema() map[string]interface{}`
- `func sessionSpawnDescription() string`
- `func jobSendDescription() string`
- `func ValidSubagentRoleSyntax(role string) bool` — 是角色名的**语法检查**（角色是否真实存在由目录端口判）。
- `func checkSubagentRole(role string, resolve func(string) error) (profile, reason string)` — 派发期角色校验的**唯一判据**（AGENTS.md §8）。
- `func ResolveSubagentRole(role string, resolve func(string) error) (actual, fault string)` — 是**既有导出契约**（hub 批量派发 dot.dispatch.create 在用）。
- `func resolveStrictSubagentRole(role string, resolve func(string) error) (profile string, err error)` — 是**工具路径**（session_spawn）的角色校验口径。
- `func (r *Router) scopedSessionSpawn(ctx context.Context, argsJSON string) (string, error)` — 派发一个下级会话：里程碑闸门 → 端口 Spawn → 受理回执。
- `func (r *Router) milestoneGate(ctx context.Context, idOrTitle string) (string, error)` — 在上级进程里查里程碑就绪性；返回要写进指针行的里程碑 ID。
- `func displayMilestone(milestone Milestone, fallback string) string`
- `func (r *Router) scopedJobSend(ctx context.Context, argsJSON string) (string, error)` — 把一条消息发给下级会话；只接受下级会话句柄。
- `func (r *Router) reconcileChildSessions(ctx context.Context) ([]ChildSession, error)` — 向端口发现一次下级名册并刷新只读缓存。
- `func (r *Router) ReconcileChildSessions(ctx context.Context) error` — 给装配面的显式入口：挂载与每回合开始时调一次。
- `func (r *Router) childSessionForHandle(ctx context.Context, handle string) (ChildSession, bool, error)`
- `func (r *Router) notAChildSessionError(handle string) error`
- `func childSessionLine(child ChildSession) string` — 渲染作业表里的一行下级会话。
- `func childSessionLines(children []ChildSession) []string` — 把一批下级会话折成表行。
- `func (r *Router) childJobOutput(ctx context.Context, child ChildSession, wait time.Duration) (string, error)` — 走 ChildSessions.Output：有界等待、不持有会话锁。
- `func (r *Router) childJobKill(ctx context.Context, child ChildSession) (string, error)`
- `func (r *Router) childJobClose(ctx context.Context, child ChildSession) (string, error)`
- `func clampChildWait(waitMS int) time.Duration` — 把 job_output{wait_ms} 收进 [0, 30s]。
- `func mustEncodePayload(payload asyncPayload) []byte`

### child_sessions_test.go

- `func TestJobListAcceptsChildSessionHandle(t *testing.T)`
- `func TestSessionSpawnWithoutMilestoneDispatches(t *testing.T)`
- `func TestSessionSpawnRefusesUnreadyMilestoneBeforeSpawn(t *testing.T)`
- `func TestJobSendUsesChildSessionPort(t *testing.T)`
- `func TestJobOutputWaitMsPassesThroughAndClamps(t *testing.T)`
- `func TestChildSessionReconcileDoesNotHoldLock(t *testing.T)`

### milestones.go

- `func (r *Router) RegisterMilestoneTools()` — 注册 `goal_milestone`：仅当里程碑端口装配时注册。
- `func goalMilestoneDescription() string`
- `func goalMilestoneSchema() map[string]interface{}`
- `func (r *Router) scopedGoalMilestone(ctx context.Context, argsJSON string) (string, error)` — 把一次里程碑增改落到 Milestones 端口（匹配与落盘判据在端口实现）。

### milestones_test.go

- `func TestGoalMilestoneRegisteredOnlyWithMilestonePort(t *testing.T)` — 只在角色开关打开且里程碑端口装配时注册。
- `func TestGoalMilestoneUpsertsWithoutPlan(t *testing.T)` — 只有 title 或只有 id 都能落盘，两者皆缺显式报错。

### async_exec.go

- `func newAsyncRegistry() *asyncRegistry`
- `func (g *asyncRegistry) Events() <-chan struct` — Events 返回状态变化信号口（供装配层转成 Runtime 的投影事件）。
- `func asyncKey(sessionID, command string) string` — asyncKey 是去重键：同一会话同一条命令在途期间只有一个执行体。
- `func (g *asyncRegistry) ensureDirectory() (dir string, created bool, err error)` — ensureDirectory 返回（必要时创建）作业输出根目录。created=true 表示**本次调用
- `func (g *asyncRegistry) begin(sessionID, command, description, batchID string) (asyncRun, bool, error)` — begin 登记一次后台命令派发（Kind=process 的便捷入口，历史调用点与用例都走它）。
- `func (g *asyncRegistry) beginJob(spec JobSpec) (asyncRun, bool, error)` — beginJob 登记一次派发——**三类作业（process / inline / subagent）共用这一张表**，
- `func jobNamespaceForKind(kind string) dto.JobNamespace` — jobNamespaceForKind 把作业类别折成句柄命名空间（kind → 命名空间的**唯一**判据）：
- `func (g *asyncRegistry) countRunningLocked() int`
- `func (g *asyncRegistry) countRunningFor(sessionID string) int` — countRunningFor 报告某会话此刻还在跑的后台执行数。
- `func (g *asyncRegistry) countRunningKindFor(sessionID, kind string) int` — countRunningKindFor 在锁内数"某会话仍在跑的某一类作业"（不做任何文件 I/O）：
- `func (g *asyncRegistry) evictLocked() []string` — evictLocked 驱逐最老的已完成记录（连带去重键）把表封顶，返回**待删的输出文件
- `func (g *asyncRegistry) attach(handle string, tree processTree) bool` — attach 记下执行体所属的进程树（只有起得来的进程才可能被杀）。返回 false = 记录
- `func (g *asyncRegistry) killTarget(handle, sessionID string) (processTree, bool, error)` — killTarget 取"该不该杀、杀哪棵树"。锁内只做校验与取对象，终止动作一律在锁外做
- `func (g *asyncRegistry) killSession(sessionID string) int` — killSession 杀某会话全部在途执行（会话销毁即杀）。同 killTarget：锁内取目标，
- `func (g *asyncRegistry) markKilled(handle string)` — markKilled 在终止请求**确认成功之后**记下"是我们杀的"。终态仍由 awaitAsync 合成，
- `func (g *asyncRegistry) finish(handle string, exitCode int)` — finish 合成终态。**恰好一次**：正常退出、硬超时、被杀、执行体 panic，四条路都
- `func (g *asyncRegistry) retire(handle string) bool` — retire 销项：把一条**已终态**的记录从表里摘掉（连带去重键与输出文件）。
- `func (g *asyncRegistry) noteRetiredLocked(handle string, state dto.AsyncState)` — noteRetiredLocked 记一枚销项墓碑（FIFO 封顶）。调用方必须已持有 g.mu。
- `func (g *asyncRegistry) retiredState(handle string) (string, bool)` — retiredState 报告某句柄是否**已销项**及其终态字面量。
- `func (g *asyncRegistry) setCancel(handle string, cancel func())` — setCancel 记下非进程作业的取消口（inline / subagent）：它们没有进程树可杀，
- `func (g *asyncRegistry) killHandle(handle, sessionID string) (processTree, func(), bool, error)` — killHandle 取"该不该杀、怎么杀"。锁内只做校验与取对象，终止动作一律在锁外做
- `func (g *asyncRegistry) snapshot(handle string) (asyncRun, bool)` — snapshot 复制一份判定所需字段，避免把锁外的渲染代码接进锁内。
- `func (g *asyncRegistry) advanceTail(handle string, budget int) (next int64, delta string, truncated bool, ok bool)` — advanceTail 取 (cursor, 末尾增量, 是否触顶)：一次轮询只交付**新增**部分，
- `func (g *asyncRegistry) markCursor(handle string, next int64, truncated bool)` — markCursor 推进已交付偏移；truncated=true 时同时记下表，后续取回都要带上提示。
- `func (g *asyncRegistry) markCapHit(handle string)` — markCapHit 登记"该次执行的输出已触字节上限"。
- `func (g *asyncRegistry) appendNote(handle, text string) error` — appendNote 把**运行体系**产出的正文追加进作业的输出文件。
- `func summarizeLog(logPath string, exitCode int, state dto.AsyncState) (string, int)` — summarizeLog 生成终态摘要（打点 K-5 的 K-2 约束：**有界**）。它是"回填内容"
- `func truncateBytes(value string, limit int) string` — truncateBytes 按**字节**上限截断，且只在 UTF-8 字符边界切（切出半个字符会在
- `func countLogLines(logPath string) int` — countLogLines 数输出文件的行数（上限 asyncLineCountCap 字节，防超大文件把收尾
- `func truncateRunes(value string, limit int) string` — truncateRunes 按**字符**截断（不是字节）：摘要里会出现中文末行，按字节截会把
- `func formatBytesCompact(bytes int64) string` — formatBytesCompact 是摘要里的字节数口径（与投影的 formatAsyncBytes 同形，
- `func (g *asyncRegistry) noteOutput(handle string)` — noteOutput 记下"这条执行又写了字节"，按 asyncProbeThrottle 去抖后发一次投影信号。
- `func (g *asyncRegistry) notifyLocked()` — notifyLocked 发"表内容有可见变化"的信号。调用方必须已持有 g.mu，所以信号
- `func (g *asyncRegistry) close()` — close 记下关停意图并当场试删输出目录。
- `func (g *asyncRegistry) removeDir()` — removeDir 删输出根目录，成功才忘掉它（失败时留着，等下一个可删点重试）。
- `func encodeAsync(payload asyncPayload) ([]byte, error)` — encodeAsync 把载荷渲染成**字节**（JSON）。契约层的出参一律 []byte：那份字节
- `func renderAccepted(run asyncRun, repeated bool) ([]byte, error)` — renderAccepted 渲染派发回执（= 该 tool_call 的 tool 结果，配对在此完成）。
- `func renderPolled(run asyncRun, delta string, truncated bool) ([]byte, error)` — renderPolled 渲染一次取回：running 带增量，终态带 exit_code、有界摘要与末尾增量。
- `func polledPayload(run asyncRun, delta string, truncated bool) asyncPayload` — polledPayload 是"一次取回"的载荷（与 renderPolled 同一份内容）：单条取回与
- `func encodeAsyncBatch(jobs []asyncPayload) ([]byte, error)` — encodeAsyncBatch 渲染批量取回：任一条还在跑就报 progress（并说清还有几条），
- `func renderObserved(lines []string) ([]byte, error)` — renderObserved 渲染一次观察（只读旁路：**不推进游标**、不进上下文正文）。
- `func renderKilled(run asyncRun) ([]byte, error)` — renderKilled 渲染终止回执。杀完不带输出正文——正文一律走取回，
- `func renderAlreadyFinished(run asyncRun) ([]byte, error)` — renderAlreadyFinished 渲染"不用杀"：句柄已经终态不是错误，但也不能谎报杀了谁。
- `func renderRetired(run asyncRun) ([]byte, error)` — renderRetired 渲染一次销项（done）：行从工作打点表上消失，history 里那次取回的

### async_exec_raceproof_test.go

- `func (g *asyncRegistry) beginPointerShape(sessionID, command string) *asyncRun` — beginPointerShape 复刻修 bug 之前 begin 的返回口径：把表内指针交出去。
- `func (g *asyncRegistry) mutateLockedForRaceProof(handle string, state string, exit int)` — mutateLockedForRaceProof 复刻执行体收尾时对表内条目的写入（只改 state/exit，不关
- `func TestRaceProofOldPointerShape(t *testing.T)`

### async_exec_test.go

- `func asyncTestCtx(root, session string) context.Context`
- `func asyncSessionFromCtx(ctx context.Context) string`
- `func asyncTestRouter(t *testing.T, enabled bool) *Router`
- `func newAsyncRegistryForTest(t *testing.T) *asyncRegistry` — newAsyncRegistryForTest 与生产构造函数同形，只多做一件事：用例结束时收走它的
- `func dispatchForTest(t *testing.T, router *Router, ctx context.Context, command string) asyncPayload` — dispatchForTest 走 bash_bg 工具面派发一条后台命令（JobTool.Add 的进程作业面）。
- `func pollForTest(t *testing.T, router *Router, ctx context.Context, handle string, waitMS int) asyncPayload`
- `func manageForTest(t *testing.T, router *Router, ctx context.Context, op, handle string) (asyncPayload, error)` — manageForTest 走 job_* 的任意 op（只读那一档的用例用它做旁路观测）。
- `func decodeAsyncPayload(t *testing.T, output string) asyncPayload`
- `func waitAsyncTerminalForTest(t *testing.T, router *Router, handle string)` — waitAsyncTerminalForTest 派发了真实后台命令的用例在结束前要等执行体收尾：终态是
- `func TestAsyncDispatchAckCarriesNoCommandOutput(t *testing.T)` — TestAsyncDispatchAckCarriesNoCommandOutput 验证受理回执是受理而不是结果：
- `func TestAsyncPollDeliversOnlyNewBytes(t *testing.T)` — TestAsyncPollDeliversOnlyNewBytes 是切片的主验收：反复轮询同一句柄，把每次
- `func TestAsyncPollRejectsForeignSession(t *testing.T)` — TestAsyncPollRejectsForeignSession 验证句柄只在本会话内有效：跨会话取回会把
- `func TestAsyncPollUnknownHandleFailsLoudly(t *testing.T)` — TestAsyncPollUnknownHandleFailsLoudly 验证未知句柄是错误而不是空成功：
- `func TestAsyncRegistryDedupsOnlyWhileRunning(t *testing.T)`
- `func TestAsyncRegistryBeginHandsOutACopy(t *testing.T)` — TestAsyncRegistryBeginHandsOutACopy 钉住派发侧只持副本：执行体收尾在锁内改写表内
- `func TestAsyncRegistryCapsRunningDispatch(t *testing.T)`
- `func TestAsyncRegistryEvictionDropsRecordAndLog(t *testing.T)` — TestAsyncRegistryEvictionDropsRecordAndLog 验证驱逐连带删除输出文件：
- `func TestAsyncRegistryEvictionBreaksStartedAtTiesByDispatchOrder(t *testing.T)` — 驱逐的"最老"在 startedAt **并列**时必须按派发序（seq）裁决：Windows 的时钟粒度粗，
- `func TestAsyncRegistryCloseRemovesOutputDir(t *testing.T)` — TestAsyncRegistryCloseRemovesOutputDir 钉住收尾把后台输出目录带走：目录是进程级
- `func TestAsyncRegistryCloseSweepsLateFinish(t *testing.T)` — TestAsyncRegistryCloseSweepsLateFinish 钉住"当场删不掉 ⇒ 收尾补删"这条分支：
- `func TestAsyncRegistryTailDeliversOnlyNewBytes(t *testing.T)`
- `func TestAsyncCappedWriterTruncatesWithoutShortWrite(t *testing.T)` — TestAsyncCappedWriterTruncatesWithoutShortWrite 验证超上限只丢字节：
- `func TestClampAsyncWaitMS(t *testing.T)`
- `func captureRegisteredTools(t *testing.T, enabled bool) map[string]capturedTool`
- `func bashPropertyNames(t *testing.T, tool capturedTool) map[string]bool`
- `func TestJobCapabilityGatesSchemaAndRegistration(t *testing.T)` — TestJobCapabilityGatesSchemaAndRegistration 验证能力开关是"关就是关"：
- `func TestBashFamilyRoutingTable(t *testing.T)` — TestBashFamilyRoutingTable 是 K-3 的判据（TC-K3-1）：bash 名字按预期分组。

### async_kill_test.go

- `func killForTest(t *testing.T, router *Router, ctx context.Context, handle string) (asyncPayload, error)` — killForTest 调 job_kill(handle) 并解出回执。
- `func TestAsyncKillTerminatesProcessTree(t *testing.T)`
- `func TestAsyncKillAlreadyFinishedIsNotAnError(t *testing.T)`
- `func TestAsyncKillRejectsUnknownAndForeignHandle(t *testing.T)`
- `func (f failingTree) Terminate() error`
- `func (f failingTree) Close()`
- `func (f failingTree) Degraded() bool` — Degraded 报 true：这棵替身表达的就是"进程树挂不上"，此时终止只能打到直接子进程。
- `func TestAsyncKillDoesNotLieWhenKillerFails(t *testing.T)` — TestAsyncKillDoesNotLieWhenKillerFails 钉住"杀不掉就说杀不掉"：终止实现报错时
- `func TestCloseSessionAsyncKillsOnlyOwnSession(t *testing.T)`
- `func TestJobKillEntryFollowsCapability(t *testing.T)`

### async_probe.go

- `func (g *asyncRegistry) observeLine(run asyncRun) string` — observeLine 是一条作业的**观察读数**（只读旁路：不推进游标、不消费输出）。
- `func (g *asyncRegistry) observeSession(sessionID string) []string` — observeSession 列某会话在册作业的观察读数（按派发序稳定排序）。
- `func (r *Router) AsyncRuns() []AsyncRunInfo` — AsyncRuns 返回全部后台执行的探针读数，按派发顺序稳定排序（句柄是 `<token>-<seq>`，
- `func (r *Router) AsyncRunEvents() <-chan struct` — AsyncRunEvents 返回后台执行表的变化信号口（派发/终态/驱逐/新字节）。
- `func (r *Router) AsyncOutputTail(handle string, maxBytes int) dto.AsyncOutputTail` — AsyncOutputTail 返回某句柄输出文件末尾的有界窗口（详情弹窗的实时输出读口）。
- `func (g *asyncRegistry) outputTail(handle string, maxBytes int) dto.AsyncOutputTail` — outputTail 是 AsyncOutputTail 在登记表上的实现：锁内只取日志路径，文件 I/O
- `func readLogTail(path string, maxBytes int) (string, bool)` — readLogTail 读输出文件末尾的有界窗口，并按"给人读"的口径清洗：
- `func sanitizeLogWindow(text string) string` — sanitizeLogWindow 清掉不适合直接进渲染的控制字符与 ANSI 转义序列。
- `func skipANSISequence(text string, esc int) int` — skipANSISequence 返回 ESC 之后应跳过的最后一个字节下标（调用方 index++ 续扫）。
- `func (g *asyncRegistry) infos() []AsyncRunInfo` — infos 采样整张表。锁内只取"表里有的那几条"的稳定字段，文件 I/O（stat + 读末窗）
- `func probeExit(run *asyncRun) int` — probeExit 把"还没终态"表达成 -1，而不是把零值 0 当成"退出码 0"。
- `func sampleLog(path string) (int64, time.Time, string)` — sampleLog 读输出文件的"一眼"：大小、最后修改时间、末行。文件还没建出来或读失败
- `func lastLine(chunk []byte) string` — lastLine 取末个非空行并压成一行：界面上"在动"的证据就是最新那行输出。
- `func clampProbeLine(line string) string`
- `func asyncHandleSeq(handle string) int` — asyncHandleSeq 取一条句柄的派发序号；不认得的形态回 0。

### async_probe_test.go

- `func writeLogForTest(t *testing.T, path, content string)` — writeLogForTest 往某次执行的输出文件写内容，模拟命令已经在产出。
- `func TestProbeReadsDescriptionCommandBytesAndTail(t *testing.T)`
- `func TestProbeTailIsOneLineSanitizedAndClamped(t *testing.T)` — 末行原样进 DOM 之前必须压成一行、去掉控制字符并限长：进度条类命令一行能到几 KB。
- `func TestProbeOrdersByDispatchSequenceNotHandleText(t *testing.T)` — 句柄是 `<token>-<seq>`：字符串序会把 bt-10 排到 bt-2 前，界面上就成了乱序的派发史。
- `func (s stubTreeForProbe) Terminate() error`
- `func (s stubTreeForProbe) Close()`
- `func (s stubTreeForProbe) Degraded() bool`
- `func TestProbeReportsDegradedProcessTree(t *testing.T)` — 树挂不上时"杀"只能打到直接子进程：探针必须把这条差别带到界面上，不能让用户以为
- `func TestOutputSignalsAreDebounced(t *testing.T)` — 去抖：短时间内的连续写入只发一次信号；过了节流窗口还在产出才再发。
- `func TestBackgroundDispatchCarriesDescriptionAndBatch(t *testing.T)` — 派发经过工具面时，描述与批次必须真的落到登记表；缺描述要当场拒绝，
- `func TestProbeIsEmptyWhenCapabilityOff(t *testing.T)` — 能力关闭时既没有行也没有句柄可看（不得留一个空壳工具面）。
- `func waitSignal(registry *asyncRegistry, within time.Duration) bool`
- `func drainSignal(registry *asyncRegistry)`

### async_output_tail_test.go

- `func writeTempLog(t *testing.T, content string) string` — writeTempLog 落一份作业输出文件（读口用例的输入）。
- `func (g *asyncRegistry) mustCursorForTest(t *testing.T, handle string) int64` — mustCursorForTest 取某句柄"已交付给模型"的偏移（读口不得推进它）。
- `func TestAsyncOutputTailReadsTailWithoutAdvancingCursor(t *testing.T)`
- `func TestAsyncOutputTailUnknownHandleDoesNotFabricate(t *testing.T)`
- `func TestReadLogTailAlignsUTF8AndDropsPartialFirstLine(t *testing.T)` — 窗口切在多字节字符中间时，起点必须对齐到字符边界；残行（前半截不在窗口里）
- `func TestReadLogTailStripsANSISequences(t *testing.T)` — ANSI 转义与控制字符不得进渲染：进度条类输出会把界面咬花。

### async_progress_test.go

- `func pollRaw(t *testing.T, router *Router, ctx context.Context, handle string, waitMS int) string` — pollRaw 直接取 handler 的原始返回字符串——"两次取回逐字节相同"必须按字节判，
- `func TestQuietPollResultsAreByteIdentical(t *testing.T)` — TestQuietPollResultsAreByteIdentical 钉住 D1 的前提事实：一条**安静**的长命令
- `func TestAsyncPendingDisabledReportsZero(t *testing.T)` — TestAsyncPendingDisabledReportsZero 能力关闭时计数恒 0：没有能力就没有"在途"可言，

### async_run.go

- `func (w *cappedLogWriter) Write(p []byte) (int, error)`
- `func (w *cappedLogWriter) markHitLocked()` — markHitLocked 把"触顶"记进登记表：取回侧据此在正文里声明输出已被截断。
- `func (r *Router) asyncEnabled() bool` — asyncEnabled 报告后台命令能力是否常驻（Deps.AsyncExecEnabled）。
- `func (r *Router) CloseAsync()` — CloseAsync 释放后台执行域的输出目录（装配层在进程收尾时登记）。
- `func (r *Router) CloseSessionAsync(sessionID string) int` — CloseSessionAsync 杀掉某个会话的全部在途后台执行（会话销毁即杀）。
- `func (r *Router) AsyncPendingFor(sessionID string) int` — AsyncPendingFor 报告某会话此刻还在跑的后台命令数（能力关闭时恒 0）。
- `func (r *Router) currentBatch(sessionID string) string` — currentBatch 返回派发该工具调用的 chat 请求 ID（工作表格的批次归属）。
- `func (r *Router) dispatchAsync(ctx context.Context, command, description, workdir string) (string, error)` — dispatchAsync 派发一条后台命令并立即返回受理回执（配对在同一次 tool_call /
- `func (r *Router) startInlineJob(ctx context.Context, run asyncRun, spec JobSpec) error` — startInlineJob 起一个进程内作业（Kind=inline：批量读）。
- `func (r *Router) startAsync(ctx context.Context, run asyncRun, command, workdir string) error` — startAsync 起执行体；返回错误 = 没能启动，调用方据此当场失败。
- `func (r *Router) awaitAsync(runCtx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, writer *cappedLogWriter, file *os.File, handle string)` — awaitAsync 等执行体收尾并合成终态。终态恰好合成一次——正常退出、硬超时、被杀、

### job_batch_test.go

- `func manageBatchForTest(t *testing.T, router *Router, ctx context.Context, op string, handles []string, waitMS int) (asyncBatchPayload, error)` — manageBatchForTest 走 job_* 的 handles 入参，返回批量取回载荷。
- `func TestJobManageFetchManyReturnsWholeBatch(t *testing.T)` — TestJobManageFetchManyReturnsWholeBatch 一次等一批并各自取回增量：三条作业全部
- `func TestJobManageFetchManySharesWaitBudget(t *testing.T)` — TestJobManageFetchManySharesWaitBudget 整批**共用一份**等待预算：4 条件业在跑、
- `func TestJobManageFetchManyRejectsUnknownHandle(t *testing.T)` — TestJobManageFetchManyRejectsUnknownHandle 批量里有未知句柄 = 明确报错，
- `func TestJobManageObserveManyListsEachHandle(t *testing.T)` — TestJobManageObserveManyListsEachHandle 一次看一批：每条一行只读读数，不推进游标。
- `func TestJobManageRejectsMultiHandleKillAndDone(t *testing.T)` — TestJobManageRejectsMultiHandleKillAndDone kill / done 一次只认一条：kill 会终止

### job_identity_test.go

- `func TestJobHandlesCarryTheirTableToken(t *testing.T)` — TestJobHandlesCarryTheirTableToken：三类后台作业各自铸造的句柄必须带自己的 token。
- `func TestBgManageRefusesHandlesFromOtherTables(t *testing.T)` — TestBgManageRefusesHandlesFromOtherTables：跨表调用必须在工具边界**显式报错并点名对偶
- `func TestJobNamespaceGuardIsPositiveWhitelist(t *testing.T)` — TestJobNamespaceGuardIsPositiveWhitelist：守卫必须按**正向白名单**（只认本表的 token），
- `func assertNamespace(t *testing.T, handle string, want dto.JobNamespace)` — assertNamespace 断言句柄属于期望的命名空间（失败时直接说出句柄与期望，便于定位）。

### environment_schema_test.go

- `func TestEnvironmentIsInjectedByAdapterNotExposedAsToolArgument(t *testing.T)`

### grep_tools.go

- `func newLineMatcher(pattern string) (lineMatcher, error)` — newLineMatcher 构造 grep_search 的唯一行匹配判据：始终按 Go 正则逐行匹配。
- `func (r *Router) scopedGrep(ctx context.Context, argsJSON string) (string, error)`
- `func grepIncludeMatches(include, root, path string) bool` — grepIncludeMatches 用 slash 相对路径或 basename 匹配单个 include glob（复用 matchGlobPattern，支持 **）。
- `func grepDescription() string` — grepDescription 说明 grep_search 的正则、path/include、紧凑输出与 250 截断语义。
- `func grepSchema() map[string]interface`

### grep_tools_test.go

- `func TestGrepSchemaDeclaresMinimalFields(t *testing.T)` — 断言 grep_search 描述与极简 schema（恰好 pattern/path/include）。
- `func TestReadFileDescriptionSteersAwayFromShellOnWindows(t *testing.T)` — 断言 read_file 描述含 offset/limit 并引导优先于 shell 分段。
- `func TestScopedGrepRegexAndCompactOutput(t *testing.T)` — 默认正则命中、紧凑 `path:line:content` 保留缩进、无命中固定文本。
- `func TestScopedGrepInvalidRegexReturnsExplicitError(t *testing.T)` — 非法/空 pattern 返回明确错误。
- `func TestScopedGrepIncludeAndCap(t *testing.T)` — include 递归 glob 过滤与 250 条上限截断提示。

### glob_recursive_test.go

- `func TestScopedGlobRecursiveDoubleStar(t *testing.T)` — 断言 `pkg/**/*.go` 与 `**/*.go` 递归 glob 命中。

### glob_match.go

- `func matchGlobPattern(pattern, path string) bool` — matchGlobPattern 是 glob 模式匹配（正斜杠语义，路径统一 ToSlash 后
- `func globMatch(pattern, path string) bool` — globMatch 递归匹配按 "/" 切分的 glob 模式与路径：
- `func globSegmentMatch(pattern, segment string) bool` — globSegmentMatch 匹配单段（无分隔符；* 任意、? 单字符、字面）。
- `func beforeFirstSegment(value string) string`
- `func afterFirstSegment(value string) string`
- `func allStars(value string) bool`

### glob_match_test.go

- `func TestMatchGlobPatternRecursive(t *testing.T)` — TestMatchGlobPatternRecursive 验证 glob 匹配器：** 递归、正斜杠语义、

### job_contract.go

- `func (m *jobManager) Status(ctx context.Context, handle JobHandle) ([]byte, error)` — Status 查看一个作业：只读读数，**不推进游标**、不消费输出（探针纪律，见
- `func (m *jobManager) StatusMany(ctx context.Context, handles []JobHandle) ([]byte, error)` — StatusMany 一次观察多条作业（`job_*` 的 `handles`）：只读读数，**不推进
- `func (m *jobManager) Fetch(ctx context.Context, handle JobHandle) ([]byte, error)` — Fetch 取回增量（**消费式**：取过的增量不会再给第二次）。
- `func (m *jobManager) FetchMany(ctx context.Context, handles []JobHandle) ([]byte, error)` — FetchMany 一次**等一批作业**并各自取回增量（`job_*` 的 `handles`）。
- `func (m *jobManager) fetchOne(ctx context.Context, sessionID string, handle JobHandle) (asyncPayload, error)` — fetchOne 是单条取回的唯一实现（单条与批量两条路径共用）：等预算 → 取增量 → 推进
- `func (m *jobManager) Kill(ctx context.Context, handle JobHandle) ([]byte, error)` — Kill 终止一棵执行体：进程作业终止进程树，非进程作业取消 ctx。两者都**保留已产出
- `func (m *jobManager) Done(ctx context.Context, handle JobHandle) ([]byte, error)` — Done 销项：终态迁移 + 回填（K-6 的"主动入口"）。
- `func (m *jobManager) sessionID(ctx context.Context) string` — sessionID 解析本次调用的会话归属（跨会话取回/终止一律拒绝）。
- `func (t *bashBgTool) Add(ctx context.Context, spec JobSpec) ([]byte, error)` — Add 派发一条后台命令：登记（去重）→ 起执行体 → 回受理回执。
- `func (t *bashBgTool) Status(ctx context.Context, handle JobHandle) ([]byte, error)` — Status / Fetch / Kill / Done 委派给 jobManager：四个动作对三类作业语义一致，
- `func (t *bashBgTool) Fetch(ctx context.Context, handle JobHandle) ([]byte, error)`
- `func (t *bashBgTool) Kill(ctx context.Context, handle JobHandle) ([]byte, error)`
- `func (t *bashBgTool) Done(ctx context.Context, handle JobHandle) ([]byte, error)`
- `func handleForRun(run asyncRun, repeated bool) JobHandle` — handleForRun 把登记表里的一条记录折成句柄面（回执渲染的输入）。
- `func renderJobAccepted(handle JobHandle) ([]byte, error)` — renderJobAccepted 渲染受理回执：这是 Add 的全部返回（派发即结束）。
- `func jobSummaryLine(run asyncRun, logBytes int64) string` — jobSummaryLine 是**投影**用的一行（观察读数与工作打点表共用同一口径）：

### job_contract_test.go

- `func TestJobToolContractImplementations(t *testing.T)` — TestJobToolContractImplementations 钉住"契约至少被两类作业实现"：
- `func TestJobSummaryIsBounded(t *testing.T)` — K-2：终态摘要有界。摘要在打点块里按轮数重播，无界即按轮数线性烧 token。
- `func TestJobTerminalTransitionHappensOnce(t *testing.T)` — K-6 / K-5-2：终态只迁移一次。
- `func TestJobKillPreservesProducedContent(t *testing.T)` — L-4：kill 不丢已产出内容。非进程作业没有进程树，取消口是 ctx；但**已经写进正文
- `func TestReadBatchDispatchesJobsAndReturnsImmediately(t *testing.T)` — L-3：批量读**派发即返回**，一批 N 个句柄，且这些句柄与进程作业同一张表
- `func TestJobManageEntryRejectsInvalidCalls(t *testing.T)` — K-6：管理动作的入口口径（表驱动）。每条都是一次可观测的判定：
- `func TestJobAcceptedReceiptMatchesLegacyShape(t *testing.T)` — L-1：bash_bg 的派发回执与旧 `bash(background=true)` **逐字段等价**。

### job_run.go

- `func awaitAsyncDeadline(ctx context.Context, done <-chan struct{}, waitMS int)` — awaitAsyncDeadline 等到执行体收尾、等待预算用尽或调用被取消——三者都返回，
- `func clampAsyncWaitMS(waitMS int) int` — clampAsyncWaitMS 归一 wait_ms：负数 = 不等待（立刻交付当前增量）；0/省略 =

### job_tools.go

- `func (r *Router) scopedJobManage(ctx context.Context, argsJSON string) (string, error)` — scopedJobManage 是 Manage 的唯一工具入口。
- `func markedJobPayload(ctx context.Context, tool string, payload []byte) string` — markedJobPayload 给**本地**作业回执补上执行面两格（保持原键不动，加法式改动）。
- `func requestedHandles(input jobManageInput) []string` — requestedHandles 把 handle / handles 两个入参合并成一份去重后的句柄表
- `func handleRequests(handles []string, waitMS int) []JobHandle` — handleRequests 把句柄名折成请求结构（同一个 wait_ms 摊给整批：一次调用只有一份预算）。
- `func (r *Router) scopedBashBg(ctx context.Context, argsJSON string) (string, error)` — scopedBashBg 派发一条后台命令：解析 workdir → Add → 返回受理回执。
- `func bashBgSchema() map[string]interface` — bashBgSchema 是 bash_bg 的入参 schema（description 必填：它就是行标题）。
- `func bashBgDescription() string` — bashBgDescription 说明"派发即结束"：回执不含输出，取回与终止各走哪个 op。

### read_batch_tools.go

- `func (t *inlineReadTool) Add(ctx context.Context, spec JobSpec) ([]byte, error)` — Add 派发一批读作业。
- `func (t *inlineReadTool) Status(ctx context.Context, handle JobHandle) ([]byte, error)` — Status / Fetch / Kill / Done 委派给 jobManager（与 bash_bg 同一份实现）。
- `func (t *inlineReadTool) Fetch(ctx context.Context, handle JobHandle) ([]byte, error)`
- `func (t *inlineReadTool) Kill(ctx context.Context, handle JobHandle) ([]byte, error)`
- `func (t *inlineReadTool) Done(ctx context.Context, handle JobHandle) ([]byte, error)`
- `func (r *Router) scopedReadBatch(ctx context.Context, argsJSON string) (string, error)` — scopedReadBatch 派发一批读作业，返回含 N 个 handle 的受理回执。
- `func readBatchSchema() map[string]interface` — readBatchSchema 是 read_batch 的入参 schema。
- `func readBatchDescription() string` — readBatchDescription 说明"派发即返回"与"结果走取回"，并把它与 read_file 的
- `func decodeJobReceipt(payload []byte) JobHandle` — decodeJobReceipt 从受理回执字节里取回句柄与落点。

### path_gate.go

- `func PathGate(deps Deps) frameworktools.MetaMiddleware` — PathGate 返回路径检查中间件。scope 为 nil 时返回 nil（未装配 = 不启用）。
- `func pathGateTargets(toolName, argsJSON string) []pathTarget` — pathGateTargets 是"工具名 → 路径入参"的清单（本工具真正要检查的入参）。
- `func pathArgsTargets(pathArgs []string, argsJSON string) []string` — pathArgsTargets 按声明的路径参数名从 argsJSON 抽出原始目标路径（唯一实现）。
- `func appendStringTargets(targets []string, raw json.RawMessage) []string` — appendStringTargets 追加字符串或字符串数组入参里的非空路径。
- `func appendFieldTargets(targets []string, raw json.RawMessage, field string) []string` — appendFieldTargets 追加对象数组里某个字符串字段的非空值。
- `func pathTargetsForArgs(pathArgs []string, argsJSON string, write bool) []pathTarget` — pathTargetsForArgs 把抽取结果折成路径门的检查项。

### path_gate_test.go

- `func TestPathGateRejectsEscapeBeforePermissionAsk(t *testing.T)`
- `func TestPathGateUsesSceneScopeRoot(t *testing.T)`
- `func TestPathGateCoversBatchAndBashWorkdir(t *testing.T)` — TestPathGateCoversBatchAndBashWorkdir：路径入参表不漏（read_batch 的每个
- `func quoteJSON(value string) string` — quoteJSON 只用于用例拼路径字面量（Windows 反斜杠必须转义）。

### path_facts.go

- `func scopedRootFor(deps Deps, ctx context.Context) string` — scopedRootFor 是"这次调用落在哪个根"的唯一判据（worktree / 会话项目根 / 进程默认根）。
- `func scopeKeyFor(deps Deps, ctx context.Context) string` — scopeKeyFor 解析执行 ctx 的会话键。
- `type PathFacts struct { Roots func(ctx context.Context) []string; Resolve func(ctx context.Context, path string, forWrite bool) (string, error) }` — PathFacts 是权限判定需要的路径事实：可写根 + 目标解析（与 handler 同一实现）。
- `func PathFactsFor(deps Deps) *PathFacts` — PathFactsFor 从工具 Deps 构造权限门的路径事实（唯一构造入口）。

### permission_judge.go

- `func modeForTier(tier string) defaultpolicy.Mode` — modeForTier 把会话档位（manual/edit/auto/full）折算成上游四模式。
- `type delegatedDenyAsk struct { inner toolspermission.Policy }` — delegatedDenyAsk 是**被委派执行面**的策略外壳：把 Judge 的 ask 折成 deny。
- `func (p delegatedDenyAsk) Decide(ctx context.Context, call toolspermission.Call) toolspermission.Decision` — Decide 实现 permission.Policy。
- `func (state *PermissionGate) judgePolicy(sessionID string, delegated bool) toolspermission.Policy` — judgePolicy 组装本调用的判定插件：主代理面就是 Judge，被委派面再套一层 ask→deny。
- `func (state *PermissionGate) declLookup(name string) (defaultpolicy.Decl, bool)` — declLookup 是"工具 → 声明"的唯一读面（注册表注入的静态表 + 动态叠加层）。
- `func (state *PermissionGate) judgeEnv(sessionID string, delegated bool) defaultpolicy.EnvFunc` — judgeEnv 返回本调用的 Env 解析器（可写根 / 目标 / 命令 / 逃逸 / opaque）。
- `func (state *PermissionGate) modeFor(sessionID string) defaultpolicy.Mode` — modeFor 解析会话当前的四模式（旧配置 full_access > ModeFor > 档位映射）。
- `func (state *PermissionGate) knobsFor(ctx context.Context, sessionID string, delegated bool) defaultpolicy.Env` — knobsFor 回答"这次调用按哪两个旋钮判"（会话模式 / mandate）。
- `func (state *PermissionGate) writableRoots(ctx context.Context) []string` — writableRoots 返回本次调用的可写根（绝对路径）。
- `func (state *PermissionGate) resolveTargets(ctx context.Context, decl defaultpolicy.Decl, argsJSON string) ([]string, bool)` — resolveTargets 把声明的路径参数抽成实际目标并解析成绝对路径（失败即 escaped）。
- `func commandArgFor(decl defaultpolicy.Decl, argsJSON string) string` — commandArgFor 取 Proc 类工具的命令正文。

### permission_judge_test.go

- `func newJudgeProbe(t *testing.T, root, tier string, mode func(string) defaultpolicy.Mode, approvalChoice string) *judgeProbe` — newJudgeProbe 造一条真实装配：ProjectScope 绑定 root，声明读面由 NewRegistryState 注入。
- `func verdict(err error, ran, approvals int) string` — verdict 把"错误 / 执行次数 / 卡数"折成矩阵里的三态。
- `func delegatedProbeCtx(sessionID string) context.Context` — delegatedProbeCtx 造一个被委派执行面 ctx（派工单 + 会话号）。
- `func assertAccessRefusal(t *testing.T, err error, tool, reason string)` — assertAccessRefusal 断言拒绝是结构化 AccessRefusal，且不夹带审批卡文案。
- `func TestJudgeMatrixMainPlane(t *testing.T)` — TestJudgeMatrixMainPlane 是 4 模式 × 动作矩阵（真实 registry）。
- `func TestJudgeTierMappingDrivesModes(t *testing.T)` — TestJudgeTierMappingDrivesModes 钉住旧档位 → 四模式的迁移表。
- `func TestRegistryApprovalRequestFilledByFramework(t *testing.T)` — TestRegistryApprovalRequestFilledByFramework：ask 仍走既有审批通道，请求由框架填齐。
- `func TestJudgeAskExecutesAfterApproval(t *testing.T)` — 主代理面 ask 批准后恰好执行一次、一张卡。
- `func TestAlwaysAskCannotBeBypassedInFullMode(t *testing.T)` — full_access × never 仍然问一次（结构性 AlwaysAsk）。
- `func TestAlwaysAskDelegatedPlaneDenies(t *testing.T)` — 同一个标记在被委派面折成拒绝（AccessRefusal）。
- `func TestJudgeSandboxEscapeDeniedInEveryMode(t *testing.T)` — 逃逸构造在任何模式都被拒。
- `func TestDelegatedPlaneNeverOpensApprovalCard(t *testing.T)` — 被委派面任何调用都不产生审批卡：沙箱内放行、沙箱外拒绝。
- `func TestDelegatedPlaneIgnoresHostMode(t *testing.T)` — 宿主模式不传染给被委派面（mandate 优先）。
- `func TestDelegationPointsFollowSessionProfile(t *testing.T)` — 委派点跟着权限档走（full 放行零卡 / confirm·auto_high 问人 / plan 拒绝）；被委派面父全权放行、父档封顶时 ask→deny 零卡。
- `func TestAlwaysAskToolsStillAskUnderFullAccess(t *testing.T)` — 真正对外/不可逆的 AlwaysAsk 工具在 full 下仍开卡，委派点与 web_search 不在其中。
- `func TestWebSearchNeedsNoApprovalUnderFullAccess(t *testing.T)` — web_search 只读检索：full 放行零卡 / 非 full 沙箱拒绝 / 被委派面零卡拒绝。
- `func TestJudgeIgnoresLegacyRuleTableAndEnforcer(t *testing.T)` — 旧规则表 / Enforcer 不再参与判定（过渡期语义）。
- `func TestDelegatedPlaneConcurrentJudgementsStayIndependent(t *testing.T)` — 两个会话并发判定互不污染。
- `func TestDelegatedDenyAskMapsAskToDeny(t *testing.T)` — 外壳在策略层把 ask 折成 deny 的结构证据。
- `func TestJudgeUsesInjectedDeclarations(t *testing.T)` — 声明读面由注册表注入；动态工具拿到保守声明。
- `func TestJudgeResolvesWriteTargetsAgainstProjectRoot(t *testing.T)` — 判定目标与 handler 同源（根内绝对路径 / 根外即逃逸）。
- `func TestPathArgsTargetsCoversDeclaredForms(t *testing.T)` — 路径参数抽取覆盖三种声明形态。

### permission_policy.go

- `func (state *PermissionGate) configSnapshot() toolspermission.PermissionConfig` — configSnapshot 取当前权限配置快照（模式/声明读面的装配期输入）。
- `func (state *PermissionGate) ToolFaceForContext(ctx context.Context, toolName string) bool` — ToolFaceForContext 回答"本次调用的执行面是否允许这个工具的声明副作用"（声明 Effect × mandate 沙箱；未被委派/未收窄 → true）。

### permission_session_isolation_test.go

- `func probeCtx(sessionID string) context.Context` — probeCtx 构造带会话归属的调度 ctx（"" = 无归属/legacy 路径）。
- `func newFullAccessProbe() (*PermissionGate, frameworktools.ToolHandler, *int)` — newFullAccessProbe 构造探针门：manual + 显式 deny 规则，SessionFromContext
- `func TestProbeFullAccessDoesNotLeakAcrossSessions(t *testing.T)` — TestProbeFullAccessDoesNotLeakAcrossSessions：全权是「会话内的用户决定」，
- `func TestProbeFullAccessSurvivesOtherSessionSync(t *testing.T)` — TestProbeFullAccessSurvivesOtherSessionSync：其它会话的 chat 起点同步
- `func TestProbeFullAccessPerSessionSurvivesSet(t *testing.T)` — TestProbeFullAccessPerSessionSurvivesSet：运行期重装权限配置（Set 重建
- `func TestProbeFullAccessDefaultStaysProcessScoped(t *testing.T)` — TestProbeFullAccessDefaultStaysProcessScoped：进程级默认（CLI

### permission_session_test.go

- `func TestPermissionMiddlewareAttachesSessionFromContext(t *testing.T)` — TestPermissionMiddlewareAttachesSessionFromContext 波 4 approval 会话级
- `func TestPermissionMiddlewareLeavesEmptySessionWithoutResolver(t *testing.T)` — TestPermissionMiddlewareLeavesEmptySessionWithoutResolver 未注入会话解析

### permission_state_test.go

- `func TestPermissionGateReportsFullAccessState(t *testing.T)`
- `func TestPermissionGateFullAccessShortCircuitsBeforeChecker(t *testing.T)` — TestPermissionGateFullAccessShortCircuitsBeforeChecker：全权开启后，权限
- `func TestPermissionGateFullAccessBeforeSetIsNotLost(t *testing.T)` — TestPermissionGateFullAccessBeforeSetIsNotLost：全权请求早于权限配置装配

### permission_tiers_test.go

- `func TestTierCatalogMirrorsDTO(t *testing.T)` — TestTierCatalogMirrorsDTO 钉住档位目录（id 序 + 标签齐全），前端按它渲染列表。
- `func TestSetPermissionTierRejectsUnknown(t *testing.T)` — TestSetPermissionTierRejectsUnknown 钉住写入侧校验：非法档位报错且不改变当前档。


### policy.go

- `func NewPolicy(deps PolicyDeps) *Policy` — NewPolicy 构造可见性策略。
- `func (p *Policy) Filter(ctx context.Context, tools []types.Tool) []types.Tool` — Filter 按执行面与插件配置过滤可见工具集。
- `func (p *Policy) goalSkillActive() bool`
- `func (p *Policy) goalActive() bool`
- `func isGoalTool(name string) bool` — isGoalTool 判断 goal 工具族（goal_begin 等只对主代理、goal 治理可见）。
- `func capabilitySwitchTool(name string) bool` — capabilitySwitchTool 判断「改变能力面本身」的工具：switch_plugin / switch_mode（skill_activate 对委派面可见）。
- `func sceneScopeExcludedTool(name string) bool` — sceneScopeExcludedTool 判断进程内子代理不可见的全局状态工具：这些工具操作
- `func isComputerInputTool(name string) bool` — isComputerInputTool 判断 computer use 的输入注入工具：并行子代理共享同一块

### policy_delegated_plane_test.go

- `func TestPolicyDelegatedPlaneHidesCapabilitySwitchTools(t *testing.T)` — 钉住 I3 + 2026-12-20 裁决：被委派面隐藏 switch_plugin/switch_mode，保留 skill_activate 与干活工具。
- `func TestPolicyRootPlaneKeepsCapabilitySwitchTools(t *testing.T)` — 阴性对照：主代理面三个能力面工具全部可见。
- `func TestDelegatedPlanesAgreeOnCapabilitySwitchTools(t *testing.T)` — 跨实现一致性：进程内子代理与跨进程委派面对切换工具、skill_activate 与干活工具判决相同。

### policy_test.go

- `func planTool(name string) types.Tool`
- `func TestPolicyHidesComputerInputToolsFromSubagents(t *testing.T)` — TestPolicyHidesComputerInputToolsFromSubagents 验证 computer use 的输入注入
- `func TestPolicyHidesCompactContextFromSubagents(t *testing.T)` — TestPolicyHidesCompactContextFromSubagents 验证 compact_context 对子代理不可见：
- `func TestPolicyFiltersSubagentExcludedAndGoalTools(t *testing.T)`
- `func TestPolicyGoalToolsGatedByGoalActive(t *testing.T)` — TestPolicyGoalToolsGatedByGoalActive 验证 P1 goal 工具门控：goal_begin
- `func names(ts []types.Tool) []string`

### process_tree_assembly_test.go

- `func TestProcessTreeAssemblyIsSingleAcrossChains(t *testing.T)`

### process_tree_degraded_bench_test.go

- `func BenchmarkNoteProcessTreeDegradedHealthy(b *testing.B)` — BenchmarkNoteProcessTreeDegradedHealthy 量的是生产上**绝大多数时候**走的那条：树健康 →
- `func BenchmarkNoteProcessTreeDegradedReported(b *testing.B)` — BenchmarkNoteProcessTreeDegradedReported 量退化时那条：多一次诊断事件投递（观察者空实现）。

### process_tree_degraded_reading_test.go

- `func withDegradedProcessTree(t *testing.T)` — withDegradedProcessTree 在本用例期间把建树工厂换成"Job 没建成"的形态（用完立刻还原）。
- `func diagnosticStages(events []BashDiagnosticEvent) []string` — diagnosticStages 取本轮诊断事件的阶段名序列。
- `func TestSyncChainReportsDegradedProcessTree(t *testing.T)`
- `func TestSyncChainStaysSilentWhenTreeIsHealthy(t *testing.T)` — TestSyncChainStaysSilentWhenTreeIsHealthy 是阴性对照：不退化时一个字都不许说

### process_tree_primitive_single_caller_test.go

- `func scanPrimitiveCallers(t *testing.T) [][3]string` — scanPrimitiveCallers 扫 seelebridge/ 的非测试 .go 文件，回报每处进程树原语的
- `func enclosingFunc(lines []string, index int) string` — enclosingFunc 向上找第 index 行所属的函数签名行（找不到回空串）。
- `func TestProcessTreePrimitivesHaveOneProductionCaller(t *testing.T)`
- `func TestBothChainsCallTheSingleAssembly(t *testing.T)`
- `func readPackageFile(t *testing.T, name string) string`

### permission_worker_gate.go

- `type delegatedPlane struct { RoleName string; Sandbox defaultpolicy.SandboxMode; ParentCap string }` — delegatedPlane 是一次调用里已确定的委派面事实（派工单的沙箱档 + **父会话的权限档**，后者空 = 不设上限）。
- `func WithDelegatedExecution(ctx context.Context, roleName, toolsPolicy, parentCap string) context.Context` — WithDelegatedExecution 把"这一轮是谁的派工单"放进 ctx（readonly → read_only，其余 → workspace_write；parentCap 是**父会话的权限档**（四模式 id），空 = 不设上限；封顶在 knobsFor / DelegatedMandateAudit / ToolFaceForContext 各自应用，不抽共用函数）。
- `func delegatedSandboxFor(toolsPolicy string) defaultpolicy.SandboxMode` — delegatedSandboxFor 是"旧派工口径 → mandate 沙箱档"的唯一映射。
- `func delegatedPlaneFromContext(ctx context.Context) (delegatedPlane, bool)` — delegatedPlaneFromContext 取 ctx 里的委派面事实。
- `func delegatedExecutionPlane(ctx context.Context) bool` — delegatedExecutionPlane 报告本次调用是否落在被委派执行面上（派工单标记或 SubAgent 场景作用域）。
- `func permissionPlaneSubject(delegated bool) toolspermission.Subject` — permissionPlaneSubject 是框架侧的粗粒度 engine id（root / delegated）。
- `type AccessRefusal struct { Tool string; Subject string; Reason string; Cause error }` — AccessRefusal 是被委派执行面的结构化拒绝。
- `const AccessRefusalReasonNotInExecutionFace = "not_in_execution_face"`
- `const AccessRefusalReasonOutsideGrant = "outside_grant"`
- `func (refusal *AccessRefusal) Error() string` — Error 是回给被委派者的一行结构化结论。
- `func (refusal *AccessRefusal) Unwrap() error` — Unwrap 让 errors.Is 仍能命中框架的 ErrPermissionDenied / ErrToolNotVisible。
- `func refusalForDelegatedPlane(delegated bool, subject toolspermission.Subject, tool string, err error) error` — refusalForDelegatedPlane 把权限门返回的错误在被委派执行面上折成结构化拒绝。

### registry_state.go

- `func NewRegistryState(timeout time.Duration, permission *PermissionGate, approvalTimeout time.Duration, sandboxMode string, pathGate frameworktools.MetaMiddleware, eventMiddleware, diagnosticMiddleware frameworktools.Middleware) *RegistryState` — NewRegistryState 构造带超时/权限门/计划执行面/事件与诊断中间件的注册表，并给权限门注入声明读面。
- `func (state *PermissionGate) SetDeclResolver(resolver func(name string) (defaultpolicy.Decl, bool))` — SetDeclResolver 注入"工具 → 声明"的读面（权限 v2 S2）。
- `func asMetaMiddleware(mw frameworktools.Middleware) frameworktools.MetaMiddleware` — asMetaMiddleware 把不吃簇属的普通中间件提升为 MetaMiddleware（忽略 meta）。
- `func (s *RegistryState) AddInline( name, description string, inputSchema map[string]interface{}, handler func(context.Context, string) (string, error), )` — AddInline 注册一个普通产品工具（等价旧 holder.RegisterInline，重名覆盖）。
- `func (s *RegistryState) RetainInlineTools( keep func(name string) bool) []string` — RetainInlineTools 是**物理拔手**原语（Capability Stripping）：只保留谓词选中的内联工具，其余条目从 InlineProvider 中移除并重建注册表快照。
- `func (s *RegistryState) noteUndeclared(name string)` — noteUndeclared 记下"没有簇属声明"的工具名（幂等）。
- `func (s *RegistryState) UndeclaredTools() []string` — UndeclaredTools 返回没有簇属声明的工具名（稳定排序，供用例/诊断读取）。
- `func (s *RegistryState) InlineMetas() map[string]frameworktools.ToolMeta` — InlineMetas 返回已注册内联工具的簇属（名字 → 声明），供用例断言"全量填表"。
- `func (s *RegistryState) FindTool(name string) (types.Tool, bool)` — FindTool 按名称在注册表中查找工具（plan 工具面读取）。
- `func (p *InlineProvider) ProviderName() string` — ProviderName 返回内联 provider 名称。
- `func (p *InlineProvider) Tools() []frameworktools.ToolEntry` — Tools 返回全部内联工具（只读拷贝）。
- `func (p *InlineProvider) upsert(entry frameworktools.ToolEntry)`
- `func (state *PermissionGate) Set(cfg toolspermission.PermissionConfig, handler toolspermission.ApprovalHandler)` — Set 装配权限配置与审批处理器（只保存快照；Checker 壳已在 S3b 删除）。
- `func (state *PermissionGate) SetPermissionTierFor(sessionID, tier string) error` — SetPermissionTierFor 设置指定会话的**权限档位**（空会话 ID = 进程级默认）。
- `func (state *PermissionGate) PermissionTierFor(sessionID string) string` — PermissionTierFor 返回指定会话生效的档位（会话级选择优先，未选择回退进程
- `func (state *PermissionGate) PermissionTier() string` — PermissionTier 返回进程级默认档位（装配期捕获面；未做会话级选择的回退值）。
- `func (state *PermissionGate) SetFullAccess(on bool)` — SetFullAccess 是**兼容壳**：true → full 档、false → manual 档（进程级默认）。
- `func (state *PermissionGate) SetFullAccessFor(sessionID string, on bool)` — SetFullAccessFor 是**兼容壳**：true → full 档、false → manual 档（指定会话）。
- `func (state *PermissionGate) FullAccess() bool` — FullAccess 返回进程级默认是否 full 档（兼容读面）。
- `func (state *PermissionGate) FullAccessFor(sessionID string) bool` — FullAccessFor 返回指定会话生效的档位是否等价旧 full_access（兼容读面；会话级
- `func (state *PermissionGate) effectiveTierLocked(sessionID string) string` — effectiveTierLocked 解析生效的档位（调用方持锁）：会话级选择优先，未选择回退
- `func (state *PermissionGate) Middleware(approvalTimeout time.Duration) frameworktools.MetaMiddleware` — Middleware 把一次工具调用接到框架 permission.Gate 上：**判定完全交给框架**
- `func (state *PermissionGate) gate(approvalTimeout time.Duration, sessionID string, delegated bool) *toolspermission.Gate` — gate 组装框架判定器：Policy=Judge、Checker/Enforcer 置 nil，审批处理器在调用瞬间快照。
- `func (state *PermissionGate) sessionFromContext(ctx context.Context) string`

### role_plugins.go

- `func WithRolePlugins(ctx context.Context, names []string) context.Context` — WithRolePlugins 把按会话装配的插件名清单放进 ctx：去首尾空白、丢弃空项、保序
- `func RolePluginsFromContext(ctx context.Context) []string` — RolePluginsFromContext 取本轮装配的插件集合；没装配（含空集、含 ctx 为 nil）

### role_plugins_test.go

- `func faceToolsOf(names ...string) []types.Tool`
- `func faceNamesOf(tools []types.Tool) []string`
- `func faceHasName(names []string, want string) bool`
- `func TestRolePluginsContextCarrier(t *testing.T)` — TestRolePluginsContextCarrier 钉住 ctx 载体的空集语义：**没装配**与"装配了零个"
- `func TestPolicyPluginFaceTakesPrecedenceOverHostFilter(t *testing.T)` — TestPolicyPluginFaceTakesPrecedenceOverHostFilter：按会话装配（PluginFace）优先
- `func TestPolicyPluginFaceCannotWidenPermissionFace(t *testing.T)` — TestPolicyPluginFaceCannotWidenPermissionFace 钉住"权限不随插件走"：插件面是**最后

### router.go

- `func NewRouter(deps Deps) *Router` — NewRouter constructs the scoped tool router with injected deps.
- `func (r *Router) resolveNodePath(ctx context.Context, path string, forWrite bool) (string, error)` — resolveNodePath 解析工具路径的根（口径见 resolveScopedPath）。
- `func resolveScopedPath(deps Deps, ctx context.Context, path string, forWrite bool) (string, error)` — resolveScopedPath 是工具路径解析的**唯一实现**（处理器与路径门前置检查共用）：
- `func (r *Router) sessionKey(ctx context.Context) string` — sessionKey 返回执行 ctx 的会话键；未注入解析面时返回空键（进程默认根）。
- `func (r *Router) Register()` — registerProjectScopedTools overrides the Seele builtin filesystem tools.
- `func (r *Router) scopedReadFile(ctx context.Context, argsJSON string) (string, error)`
- `func logicalLines(content string) []string` — logicalLines 把文件内容拆成逻辑行：末尾换行不产生额外空行，空文件返回 nil。
- `func (r *Router) scopedGlob(ctx context.Context, argsJSON string) (string, error)`
- `func globDescription() string` — globDescription 说明 glob 支持递归 `**` 并跳过隐藏/重目录。
- `func (r *Router) walkTimeout() time.Duration` — walkTimeout 返回 glob/grep 目录遍历超时（limits.walk_timeout，默认 30s；
- `func walkContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc)` — walkContext 构造遍历上下文：超时 >0 时包 WithTimeout；0 = 不限制
- `func (r *Router) scopedWriteFile(ctx context.Context, argsJSON string) (string, error)`
- `func (r *Router) scopedEditFile(ctx context.Context, argsJSON string) (string, error)`
- `func (r *Router) scopedBash(ctx context.Context, argsJSON string) (output string, returnedErr error)`
- `func newProcessTreeCommand(runCtx context.Context, shell string, shellArgs []string, workdir string) (*exec.Cmd, *security.ProcessTree)` — newProcessTreeCommand 组装一条"整棵树可终止"的命令——**进程树装配只有这一份**：
- `func startWithProcessTree(cmd *exec.Cmd, tree *security.ProcessTree) error` — startWithProcessTree 起命令并把进程挂进树（两条链共用）。挂不上不放弃执行：派发
- `func (r *Router) executeScopedBash(ctx context.Context, command, stdinData string, timeoutSec int, workdir string) (string, error)` — executeScopedBash 是 bash 的同步执行路径：授权与路径解析已经在调用方完成，
- `func (r *Router) observeBash(event BashDiagnosticEvent)`
- `func (r *Router) noteProcessTreeDegraded(shell string, tree *security.ProcessTree)` — noteProcessTreeDegraded 是同步链**唯一的退化读数落点**：树挂不上时，"这条命令的终止只及
- `func scopedBashCommand(command string) (string, []string)` — scopedBashCommand 按**装配期解析出的那一份实际壳结论**起命令（见 shell_fact.go）。
- `func (r *Router) scopedToolTimeout(requestedSeconds int) time.Duration` — scopedToolTimeout 解析 bash 类工具的默认超时：优先显式 tool_call_timeout
- `func readFileSchema() map[string]interface`
- `func globSchema() map[string]interface`
- `func writeFileSchema() map[string]interface`
- `func editFileSchema() map[string]interface`
- `func serialBashBudgetLabel() string` — serialBashBudgetLabel 把预算写成给模型读的文案（"5 minutes"）。描述、错误消息与
- `func (r *Router) auditSerialTimeout(toolName string, requestedSeconds int) error` — auditSerialTimeout 审查串行入口**声明的**时长：超预算就拒绝，不截断、也不静默跑下去。
- `func bashDescription() string` — bashDescription 说明 bash 的边界：**串行、同步**，写与读都走它（bash_read 已删除）。
- `func bashSchema() map[string]interface` — bashSchema 下发 bash 入参。

### router_session_root_test.go

- `func TestScopedToolsUseSessionRoot(t *testing.T)` — TestScopedToolsUseSessionRoot 是「工作区污染」的工具面回归：进程默认根指向

### router_test.go

- `func TestResolveNodePathUsesWorktreeRoot(t *testing.T)` — TestResolveNodePathUsesWorktreeRoot 验证 SceneScope.WorkspaceID（worktree 根）
- `func TestScopedBashPublishesDiagnosticStages(t *testing.T)` — TestScopedBashPublishesDiagnosticStages 验证 scoped bash 全程发布诊断阶段，
- `func TestBashDiagnosticObserverPanicDoesNotBreakTool(t *testing.T)` — TestBashDiagnosticObserverPanicDoesNotBreakTool 验证观察者 panic 不影响工具调用。

### scoped_names.go

- `func ProjectScopedToolName(name string) bool` — ProjectScopedToolName 报告该工具名是不是项目作用域工具（名单见上；大小写敏感——工具名是契约面）。

### scoped_names_test.go

- `func TestProjectScopedToolNameCoversExactlyTheRegisteredSet(t *testing.T)` — TestProjectScopedToolNameCoversExactlyTheRegisteredSet 是**跨实现一致性**用例：注册面
- `func TestProjectScopedToolNameRejectsOthers(t *testing.T)` — TestProjectScopedToolNameRejectsOthers：名单之外的（含大小写变体、前缀相似）一律不是——

### serial_bash_budget_test.go

- `func TestSerialBashBudgetRefusesOverBudgetTimeout(t *testing.T)` — TestSerialBashBudgetRefusesOverBudgetTimeout：超预算的显式 timeout 必须被拒，且
- `func TestSerialBashBudgetKeepsItsBoundary(t *testing.T)` — TestSerialBashBudgetKeepsItsBoundary：边界两边各一格，外加两种**不该**拒绝的情形
- `func TestSerialBashBudgetLeavesNormalCallsAlone(t *testing.T)` — TestSerialBashBudgetLeavesNormalCallsAlone：预算之内的命令真的照跑（审查不是
- `func TestSerialBashBudgetIsWrittenInEveryEntryDescription(t *testing.T)` — TestSerialBashBudgetIsWrittenInEveryEntryDescription：模型只有描述可读，所以每个
- `func TestSerialBashBudgetLabelMatchesBudget(t *testing.T)` — TestSerialBashBudgetLabelMatchesBudget：文案必须由预算派生，不得各写一份数字。
- `func TestSerialBashBudgetAgreesWithPrompt(t *testing.T)` — TestSerialBashBudgetAgreesWithPrompt：系统提示词那份 assets 里的 5 分钟与

### shell_fact.go

- `func ResolveShellFact() ShellFact` — ResolveShellFact 解析（并缓存）本进程 bash 工具实际会用的壳。
- `func resolveShellFact() ShellFact` — resolveShellFact 是探针本身：优先 Git Bash（模型写的绝大多数命令是 POSIX 语法），
- `func shellCommandArgs(kind policy.ShellKind, command string) []string` — shellCommandArgs 按壳的方言把一条命令折成 argv 尾巴（唯一一处方言表）。
- `func (f ShellFact) DialectHint() string` — DialectHint 是工具描述里那句"你写命令时该用什么语法"。
- `func (f ShellFact) PromptSection() string` — PromptSection 是系统提示词里的**环境段**（模型写命令前该知道的唯一一句事实）。

### shell_fact_test.go

- `func TestShellFactIsResolvedOnceAndDrivesExecution(t *testing.T)` — TestShellFactIsResolvedOnceAndDrivesExecution：解析一次、执行层与它同源。
- `func TestShellDialectIsCarriedToTheModel(t *testing.T)` — TestShellDialectIsCarriedToTheModel：模型面必须拿到**方言**（工具描述 + 系统提示环境段）——

### stop_foreground_run_test.go

- `func buildCommandForTest(t *testing.T, root string) (command, marker string)` — buildCommandForTest 在临时目录里放好两个脚本，返回一条构建式长命令与它的标记文件。
- `func TestStopTerminatesForegroundToolRun(t *testing.T)` — TestStopTerminatesForegroundToolRun 钉住第 1 条：停止按钮要停掉整个前台工具调用的
- `func TestStopLeavesBackgroundSubprocessRunning(t *testing.T)` — TestStopLeavesBackgroundSubprocessRunning 钉住第 2 条：停止按钮不影响后台子进程。

### subprocess_contract_test.go

- `func TestObserveDoesNotAdvanceCursor(t *testing.T)` — TestObserveDoesNotAdvanceCursor 钉住"观察只读 / 取回消费"这对性质。
- `func TestJobContractToolFaceRoutingTable(t *testing.T)` — TestJobContractToolFaceRoutingTable 是"工具名 → 路由组"这张表的验收钩子。

### 已退役文件

- `tool_kind.go` / `tool_kind_test.go`（2026-11-11 删除）：kind 词表是权限路由组表
  之外的第二判据，按「一份判据 = 一处函数」退场；工具 → 权限组目录读数由引擎侧
  `assemble.Runtime.ToolPermissionGroups` 直接路由组表派生。

### tool_decl.go

- `func (s *RegistryState) ToolDecl(name string) (defaultpolicy.Decl, bool)` — ToolDecl 返回某已注册工具的事实声明：静态表优先，其次是动态叠加层。
- `func (s *RegistryState) DeclareDynamicTool(name string) (defaultpolicy.Decl, bool)` — DeclareDynamicTool 给一个运行时注册的工具登记保守声明。
- `func (s *RegistryState) DeclareProviderTools(provider frameworktools.ToolProvider) []string` — DeclareProviderTools 给一个运行时挂载的 provider 里的每个工具登记保守声明。
- `func (s *RegistryState) RegisteredToolNames() []string` — RegisteredToolNames 返回当前注册表快照里的全部工具名（稳定排序）。
- `func (s *RegistryState) ValidateToolDeclarations() error` — ValidateToolDeclarations 校验"每个已注册工具都有声明"。

### tool_decl_test.go

- `func (p declProbeProvider) ProviderName() string`
- `func (p declProbeProvider) Tools() []frameworktools.ToolEntry`
- `func TestDynamicProviderGetsConservativeDecl(t *testing.T)` — TestDynamicProviderGetsConservativeDecl 钉住 MCP 适配路径（权限 v2 S1）：
- `func TestStaticDeclWinsOverDynamic(t *testing.T)` — TestStaticDeclWinsOverDynamic 钉住单一事实源：静态表已覆盖的名字走静态声明，
- `func TestUndeclaredRegisteredProviderFailsValidation(t *testing.T)` — TestUndeclaredRegisteredProviderFailsValidation 钉住 fail-closed：

### tool_meta_test.go

- `func TestDeclaredToolMetaFollowsRouteTable(t *testing.T)` — DeclaredToolMeta 是打点 K-0 的**声明路径**：工具名 → 簇属，事实源是路由组表。
- `func TestDeclaredToolMetaKeepsBitsZero(t *testing.T)` — TestDeclaredToolMetaKeepsBitsZero 钉住"所需位只有一个事实源"：声明的 Bits 必须
- `func TestSanitizeMetaDropsUnknownGroups(t *testing.T)` — TestSanitizeMetaDropsUnknownGroups 是 K-0 的**安全侧**守卫用例。
