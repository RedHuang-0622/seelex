# Dot→Worker 角色装配注入设计门禁

> 一次性工作包（`docs/YYYY-MM-DD-topic/plan.md`），按 AGENTS.md §9 / §12 编写。
> 目标：让 `dot.dispatch.create` 派出的 Worker 真正按账本里的 `role_id`（Agent Profile id）
> 启动，而不是以默认主代理装配运行。

## 0 工程纪律

- 契约先行：只给 `LaunchRequest` 与 `DispatchBoardManager` 增私有板端口窄面；
  hub 协议 `dot.dispatch.*` 参数/回执、账本持久化格式、会话 wire 均逐字不变。
- 单一实现：角色解析只走 `agentprofile.Registry.ResolveDispatchInput`（经现有
  `ResolveSubagentRole` 已校验的 role id 不二次造名单）；Worker 启动 spec 写盘复用
  `writeChildSpec` 的 profile 解析，不复制第二份 Agent Profile 读取逻辑。
- 角色差异只进装配表：`boot/shared.RoleAssembly` 新增 `worker` 行，内核
  （`boot/sessiondapp`）不出现角色名分支（受 `e2e/sessiond_role_kernel_gate_test.go` 约束）。
- 先红后绿：先提交技能/启动命令/装配测试的失败用例，再实现，再转绿。
- 不新增包、不改 `.seelex`/`contract/accounts*`、不 commit/push（除非用户要求）。
- 兼容：普通顶层 session、subsession、Dot master 三条启动路径逐字不变；只有
  `LaunchRequest.WorkerRole` 非空时走新 worker 路径。

## 1 灵感 + 模型

### 1.1 外部灵感来源

- Kubernetes Pod 的 `serviceAccountName` / `image` 是**声明式身份**：调度器在拉起前
  解析并写进运行 spec，失败即拒绝启动，而不是让容器以默认 service account 裸跑。
- 本仓库既有模式：`session.create{child}` 把 `profile` 写进溯源，hub 拉起 subsession 时
  `writeChildSpec` 解析 profile 并把 `role_name/system_prompt/plugins/tools_policy`
  写进 `--spec`，子进程 `resolveTeammateWiring` 落到 TeammateTurnRunner。Worker 应复用
  同一机制，只是身份从「有父的下级」改成「顶层 Worker」。

### 1.2 目标领域模型（愿景）

Dot 派发 Worker 时在账本写下一个**有名字的工种承诺**（`role_id`）。Worker 会话启动时，
宿主从派工账本反查该承诺，把对应 Agent Profile 的：
- `role_name`（id，如 `backend-coding`）、`system_prompt`、`plugins`（如
  `software-engineering`）、`tools_policy`（如 `readwrite`）写进顶层 Worker spec；
- Worker 以新 `worker` 装配角色（顶层、无父、TeammateTurnFace）运行：提示词钉住角色正文，
  工具面按插件 include 收窄，回合进入既有被委派执行面（零审批卡、沙箱内全权、越界拒绝）。
- Worker 仍是**顶层会话**：不建父子拓扑、不写 parents、不改变派工账本与看板语义。

### 1.3 要达到的效果（可验收）

1. `dot.dispatch.create` 派出的 Worker 启动日志显示：
   `role=worker ... role_name=backend-coding tools=readwrite ... plugins=[software-engineering] prompt=spec`；
2. Worker 首次请求的 system prompt 是 `backend-coding` 角色正文（含技能目录），工具面是
   `software-engineering` include 白名单（不再出现默认 60+ 工具）；
3. Worker 运行在既有被委派面：不再对每次 bash/edit 弹审批卡（`ApprovalNever`）；
4. Worker 会话在 ListSessions 中仍是顶层会话（无 parent），账号/工作区/看板/评分流程不变；
5. 普通顶层 session、subsession、Dot master 启动逐字不变；未知 Worker role 启动显式失败。

### 1.4 伪代码（关键分支）

```text
hubApp.dotDispatchCreate:
  plans = planDispatchWorkers(...)            # 已有：校验 role_id -> effective id
  board.Create(workers=[{WorkerSessionID, RoleID: effective}])
  for worker in record.Workers:
      spawnDispatchWorker(worker)             # 已有
        registerSessionRecord(worker)         # 已有：顶层 dormant + 绑定 workspace
        Wake(worker.SessionID)                # 已有

server.wakeOne(sessionID):
  request = LaunchRequest{SessionID, WorkspaceID}
  if DispatchBoard != nil:
      role, ok, err = DispatchBoard.WorkerRoleOf(ctx, sessionID)
      if err != nil: fail launch
      if ok && role != "": request.WorkerRole = role
  if entry.IsSubsession: request.ChildLaunch = Graph.LaunchOf(...)   # 既有
  Launcher.Launch(request)

hubApp.SessiondLauncher.buildLaunchCommand(request):
  if request.IsSubsession: buildChildLaunchCommand(...)   # 既有
  if request.WorkerRole != "": buildWorkerLaunchCommand(...)  # 新
  if isDot: dot-sessiond + master spec                     # 既有
  else: session + no spec                                  # 既有

buildWorkerLaunchCommand:
  specPath = writeWorkerSpec(request, workspaceID)
    member = resolveProfileMember(request.WorkerRole, toolsPolicy="")
    spec = hostspec.Spec{TeamMember: member,
             Execution:{Surface:"hub", SessionID, ParentWorkspaceID: workspaceID}}
  args = [--role=worker, --session-id, --workspace, ..., --spec=specPath]

sessiond.RunSessiond(--role=worker --spec=spec):
  resolveTeammateWiring(role=worker, TeammateSpec=true) -> wiring
  mergeTeammateWiring: 不把 RoleName 合并进 opts（只 subsession 需要）
  normalizeSessiond: worker 顶层无父 + 无装配旗标 -> 通过
  Serve: TeammateTurnFace && !wiring.IsZero()
      applyTeammateWiring(assembly)     # PinSystemPrompt + plugins
      turn = TeammateTurnRunner         # WithDelegatedExecution + WithPluginAssembly
```

### 1.5 设计模式

| 模式 | 解决问题 |
|---|---|
| 端口 + 依赖倒置 | `DispatchBoardManager.WorkerRoleOf` 由应用层定义、boot 以账本实现；server 不 import store |
| 装配表驱动 | `worker` 角色差异全部在 `boot/shared` 数据表；内核只读字段，不按角色名分支 |
| 复用同一 profile 解析 | `writeWorkerSpec` 与 `writeChildSpec` 共用 `resolveProfileMember`，单一事实源 |
| 规格即启动事实 | Worker 身份随一次性 `--spec` 交给进程，读完即删，不落用户数据根正式配置 |

### 1.6 改动文件清单

| 层 | 文件 | 改动 |
|---|---|---|
| 契约（板内） | `application/hub/ports.go` | `LaunchRequest.WorkerRole` |
| 契约（板内端口） | `application/hub/dots.go` | `DispatchBoardManager.WorkerRoleOf` |
| 应用（Wake） | `application/hub/server/lru.go` | 从派工账本反查 Worker role 并填 `LaunchRequest.WorkerRole` |
| 应用（测试桩） | `application/hub/server/dot_dispatch_role_test.go` 等 | fake board 补 `WorkerRoleOf`；新增 Wake 透传用例 |
| 角色装配表 | `boot/shared/sessiond.go` / `role_assembly.go` | `SessiondRoleWorker` + `workerRoleAssembly` |
| 启动器 | `boot/hubapp/hub_launch.go` | `buildWorkerLaunchCommand` / `writeWorkerSpec` / 抽取 `resolveProfileMember` |
| 账本端口实现 | `boot/hubapp/hub_dot_dispatch.go` | `WorkerRoleOf` 复用 `store.FindDispatchByWorker` |
| 会话内核 | `boot/sessiondapp/sessiond.go` | `mergeTeammateWiring` 的 RoleName 合并仅给带 `SubsessionIdentity` 的角色 |
| 文档 | 相关模块 README | 同步 Worker 角色/启动说明 |

## 2 调研依据与架构

### 2.1 事实依据

- `boot/hubapp/hub_roles_test.go` 与 `docs/2026-12-18-hub-dispatch-role-validation/plan.md`：
  `dot.dispatch.create` 已在派发前用 `ResolveSubagentRole` 把 `role_id` 规范化并写入派工
  账本；未点名回退 `general-purpose`。
- `application/hub/server/dot_dispatch_rpc.go`：`spawnDispatchWorker` 已建档 + 绑定工作区 +
  Wake + 投首回合；账本写入先于 spawn。
- `store/dot/dispatch_kv.go`：`FindDispatchByWorker` 已有磁盘反向索引，可跨重启反查 Worker
  所在派工单及 `Worker.RoleID`。
- `boot/hubapp/hub_launch.go`：`writeChildSpec` 已用 `ResolveDispatchInput` 把 Agent Profile 的
  id/prompt/plugins/tools_policy 写成 `hostspec.Spec`。
- `boot/sessiondapp`：`TeammateTurnRunner` + `WithDelegatedExecution` 即既有被委派面，
  零审批卡且按插件 include 收窄工具；`boot/shared.RoleAssembly` 是角色差异唯一登记处。
- 试点证据（2026-12-20）：Worker 启动日志为
  `role=session ... tools=readonly role_name=- prompt=inherit spec=- plugins=[]`，
  请求工具面为默认 60+ 工具且每次 bash/edit 弹审批卡（25 张）。

### 2.2 包级架构（mermaid）

```mermaid
graph LR
  DOT[Dot master sessiond] -->|dot.dispatch.create| HUB[application/hub/server]
  HUB -->|DispatchBoard.Create| LEDGER[boot/hubapp/hubDispatchPort]
  HUB -->|Wake -> LaunchRequest.WorkerRole| SRV[application/hub/server wakeOne]
  SRV -->|DispatchBoard.WorkerRoleOf| LEDGER
  LEDGER --> STORE[store/dot dispatch_kv]
  SRV --> LAUNCH[boot/hubapp SessiondLauncher]
  LAUNCH -->|--role=worker --spec| WORKER[boot/sessiondapp worker session]
  WORKER --> ASSEMBLY[boot/shared workerRoleAssembly]
  WORKER --> PROFILE[agentprofile backend-coding]
  LAUNCH -->|ResolveDispatchInput| PROFILE
```

### 2.3 时序（mermaid）

```mermaid
sequenceDiagram
  participant D as Dot master
  participant H as hub server
  participant B as hubDispatchPort
  participant L as SessiondLauncher
  participant W as worker sessiond
  D->>H: dot.dispatch.create(role=backend-coding, workspace, prompt)
  H->>H: planDispatchWorkers -> effective role
  H->>B: Create(worker session, RoleID=backend-coding)
  H->>H: Wake(worker)
  H->>B: WorkerRoleOf(worker)
  B-->>H: ("backend-coding", true)
  H->>L: LaunchRequest{WorkerRole:"backend-coding"}
  L->>L: writeWorkerSpec -> resolveProfileMember
  L->>W: --role=worker --spec=...
  W->>W: resolveTeammateWiring + validateTeammateWiring
  W->>W: TeammateTurnRunner + DelegatedExecution(ApprovalNever)
  H->>W: first turn task_prompt
```

## 3 现状与缺陷

现状：`spawnDispatchWorker` 只传 sessionID/workspaceID/title/prompt；`wakeOne` 不认 Worker
role；`SessiondLauncher` 只区分 child/dot/普通 session；Worker 以 `--role=session` 默认装配
启动。账本里 `RoleID` 只作为看板标签。

| 编号 | 现象 | 根因 | 红测 |
|---|---|---|---|
| D1 | Worker 启动装配 `role_name=- prompt=inherit plugins=[]`，模型看到默认主提示词与 60+ 工具 | `application/hub/server/lru.go` wakeOne 不反查账本 role；`boot/hubapp/hub_launch.go` 无 worker 启动分支；`boot/shared/role_assembly.go` 无 worker 角色 | `boot/sessiondapp.TestWorkerRoleResolvesProfileWiring`（角色表/解析缺失即失败） |
| D2 | Worker spec 不携带 Agent Profile，无法按 backend-coding 装配 | `writeChildSpec` 的 profile 解析逻辑仅 child 路径，worker 无 spec | `boot/hubapp.TestWorkerLaunchUsesProfileSpecAndRole` |
| D3 | Worker 每次 bash/edit 弹审批卡（试点 25 张） | Worker 走普通 session 回合而非 TeammateTurnRunner 被委派面 | `boot/sessiondapp.TestWorkerRoleAssemblyIsDelegatedTurnFace` + 试点复验 |
| D4 | 未知/损坏的 Worker role 在拉起时不会失败（只查账本时能拿到） | Wake 未强制反查；启动器缺少 WorkerRole 校验路径 | `boot/hubapp.TestWorkerLaunchUnknownProfileFails` |

## 4 里程碑与测试

### M1 角色表与 Worker spec（先红后绿）

- 新增测试：
  - `boot/sessiondapp.TestWorkerRoleResolvesProfileWiring`：`resolveTeammateWiring(Role=worker, SpecPath)` 得到 role/plugins/prompt/tools_policy；`normalizeSessiond` 允许无父 worker spec 且不把 RoleName 塞进 opts 装配旗标校验。
  - `boot/sessiondapp.TestWorkerRoleAssemblyIsDelegatedTurnFace`：worker 装配表 `RejectsParent && TeammateSpec && TeammateTurnFace`，工具面走被委派面。
  - `boot/hubapp.TestWorkerLaunchUsesProfileSpecAndRole`：`buildLaunchCommand` 产出 `--role=worker`、`--spec`、无 parents/parent-upid；读 spec 验证 role id/plugins/prompt/tools_policy。
  - `boot/hubapp.TestWorkerLaunchUnknownProfileFails`：未知 `WorkerRole` 显式报错。
- 旧测试翻新：`e2e/sessiond_role_assembly_gate_test.go` 的期望集自动覆盖新角色（worker 声明全集，无需改断言）；`boot/sessiondapp/sessiond_master_test.go` 保持 `--role=session` 行为不变；`boot/hubapp/hub_child_launch_test.go` 的普通顶层/subsession 断言保持不变。

### M2 账本反查与 Wake 透传

- 新增测试：
  - `application/hub/server.TestWakePassesWorkerRoleFromDispatchLedger`：fake launcher 捕获 LaunchRequest，断言 Worker 会话得到账本 RoleID，普通会话为空。
  - `boot/hubapp.TestHubDispatchPortWorkerRoleOf`：真实账本 `WorkerRoleOf` 命中/未命中/空 role 语义。
- 旧测试翻新：`application/hub/server/dot_dispatch_role_test.go` 的 `fakeDispatchBoard` 补 `WorkerRoleOf`；其余行为断言不变。

### M3 实机试点复验

- 用隔离 guidev GUI Web 重跑 `cli__cli-9938`：
  - 启动日志必须出现 `role=worker ... role_name=backend-coding tools=readwrite ... plugins=[software-engineering]`；
  - Worker 工具面 = software-engineering include（7 工具左右，无 agent_*/scheduled_task_*）；
  - approval 卡片只剩 Dot 的 `dot_dispatch_workers` 1 张（Worker 0 张）；
  - 任务 resolved=true 且 grade 通过。
- 通过后再进入 30 题 Dot→Worker pass@1 正式运行。

## 5 验证与保障

- 结构门禁：`go test ./e2e -run 'TestSessiondKernelHasNoRoleBranches|TestHostInvocationsMatchRoleAssemblyTable|TestLineageSourcesCoverAssemblyRoles|TestChildToolsFollowRoleAssembly' -count=1`
- 局部测试：`go test ./boot/shared ./boot/sessiondapp ./boot/hubapp ./application/hub/server -count=1`
- 编译：`go build ./...`、`go build -tags "gui,desktop,production" ./...`
- 竞态面：本改动只增启动只读反查与静态配置，无新增共享可变状态；受影响的 goroutine 为 Wake/Launch 同步路径，不改锁序。
- 反孤立门禁：`DispatchBoardManager.WorkerRoleOf` 必须被 `wakeOne` 消费；`workerRoleAssembly` 必须被 `SessiondRoleWorker` 引用；`writeWorkerSpec` 必须被 `buildLaunchCommand` 调用。
- 上游接入口：应用层 `launchRequest` 只经 `wakeOne` 构造；boot launcher 只从该字段分派；测试 `TestWakePassesWorkerRoleFromDispatchLedger` 证明上游到启动器真实消费。

## 6 红测复跑

1. 红测先行：在实现前运行 M1/M2 新用例，记录失败原文（worker role 未登记 / 请求字段缺失）。
2. 实现后复跑同一批用例，要求行为转正确（不是放宽断言）：
   - `go test ./boot/sessiondapp ./boot/hubapp ./application/hub/server -run 'TestWorker|TestWakePassesWorkerRole' -count=1 -v`
3. 回归：`go test ./boot/shared ./boot/sessiondapp ./boot/hubapp ./application/hub/server ./e2e -run 'Role|Worker|Dispatch' -count=1`
4. 实机复验：按 M3 用真实 GUI Web 试点记录 startup log、toolset event、approval count 与 grade。
5. 未转绿项归属：若 Worker 提示词/工具面仍未按 profile 生效，归 M1 的 `applyTeammateWiring`/`turnContext` 路径；若 Wake 没拿到 role，归 M2 `WorkerRoleOf` 端口实现。
