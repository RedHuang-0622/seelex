# Worker 插件选择与运行时模型（Dot 派发）

状态：**设计稿，待实施**　日期：2026-12-20
触发：Dot 派发 Worker 时需要显式指定每个 Worker 的插件（如 SWE 场景统一 `software-engineering`），或由 Dot 根据任务场景自适应选择；空参默认 `default`；插件名不存在时要在派发前返回错误，让 Dot 重新派发。
关联：[`docs/2026-12-20-skill-activate-button/plan.md`](../2026-12-20-skill-activate-button/plan.md)（Skill 目录/激活只认当前激活插件）。

## 0. 工程纪律

1. **单一解析与校验**：`plugin` 为空的默认化（`default`）只允许一处 helper；插件存在性校验只在 hub 派发期一处（与 `role_id` 校验同一模式）；不在 Dot 工具层/worker 启动层各写一份名单。
2. **契约先行**：先改 `contract/hub`、`contract/dto`、`store/dot` 的增量字段，再改 dispatch/wake/launch/sessiond；字段只增不删，旧账本记录缺字段按空处理 → `default`。
3. **先红后绿**：每个缺陷先写会红的用例（见 §6），再实现；不能通过放宽旧断言转绿。
4. **不重复造工具**：批量派发继续用既有 `dot_dispatch_workers` 的 `workers[]`（本就像 subagent 一样支持批量）；每个 worker 数组项增加可选 `plugin`，不新增 `dot_dispatch_worker` 单发工具。Dot 查插件复用既有 `plugins_list` 实现（从 `RegisterProductTools` 抽成共享注册函数），不另写插件目录。
5. **权限不随插件走**：Worker 仍走 `TeammateWiring` 的 `tools_policy` / 权限轴；插件只收窄工具面与决定当前技能目录，不放宽权限。Worker 仍是被委派面（`skill_activate`/`switch_plugin` 等可见性按既有 policy；本批不改委派面放权）。
6. **不影响普通会话**：`plugin` 只在 Worker 启动链路生效；主会话、subagent、Dot master 的现有插件选择语义不变。
7. **不碰用户数据/配置**：不改真实 config、`.seelex`、eval；不删除/移动文件；不自动 commit。

---

## 1. 模型

### 1.1 Worker 发起参数模型（Dot → hub → sessiond）

#### `dot_dispatch_workers` 工具入参（兼容扩展）

```json
{
  "instruction_summary": "可选摘要",
  "workers": [
    {
      "role_id": "backend-coding",
      "target_workspace_id": "ws-...",
      "task_prompt": "...",
      "plugin": "software-engineering"
    }
  ]
}
```

| 字段 | 必填 | 语义 |
|---|---|---|
| `role_id` | 否 | Agent Profile 工种（现有语义；空沿用现有默认） |
| `target_workspace_id` | 是 | 目标工作区（现有） |
| `task_prompt` | 是 | 该 Worker 首回合正文（现有） |
| **`plugin`** | 否 | 该 Worker 的**当前激活插件**；空/全空白 → `"default"`；显式值必须是已安装插件名，否则派发期报错 |

- 批量：`workers[]` 一次可派发多个 Worker，每个成员**独立**携带 `plugin`，同批允许不同插件；沿用现有批量数组，不需要第二个工具。
- 生效插件解析唯一公式：
  ```text
  EffectiveWorkerPlugin(raw) = trim(raw) == "" ? "default" : trim(raw)
  ```
- 名字比较严格按已安装插件名（区分大小写/不做别名/不做模糊回退）；未知名字不得静默回退 `default` 或 `general-purpose`。

#### 派发期校验与部分成功语义

1. 在 hub 的 `planDispatchWorkers`（与 `role_id` 校验同一处）解析每个 worker 的 `effectivePlugin`。
2. 检查已安装插件集合（通过 hub 侧 plugin catalog 窄端口，唯一判据）：
   - 不存在 → 该 worker **派发前拒绝**：不生成 worker 会话号、不建档、不落账，不 spawn；
   - 其它合法 worker 照常派发（与现有 role rejection 的"一个失败不阻断整批"一致）；
   - 返回明确错误：第 N 个 Worker、目标工作区、`plugin="xxx"`、可用插件名列表，并提示 Dot 用合法插件重派；
   - 整批全部非法 → 不落账、不建档、不创建会话，直接返回错误。
3. 通过校验后，把 `effectivePlugin` 写进派发账本；`WorkerAssignment.Plugin` 是**生效值**（空输入也存 `"default"`），供后续 wake/resume 原样复用。
4. Dot 工具层只转发 hub 错误，不维护第二份插件名单（避免 Dot 进程与 hub 进程根不一致产生假拒绝/假放行）。

#### 数据结构增量

| 层 | 结构 | 增量字段 |
|---|---|---|
| 协议 | `contract/hub.DotDispatchWorkerSpec` | `Plugin string json:"plugin,omitempty"` |
| 协议校验 | `DotDispatchWorkerSpec.Validate` | 不强制 plugin（空合法）；只做 trim/长度/白名单字符基础校验（若有） |
| 存储 | `store/dot.WorkerAssignment` | `Plugin string json:"plugin,omitempty"`（存生效名） |
| 视图 | `dto.WorkerAssignmentView` | `Plugin string json:"plugin,omitempty"`（看板/调试可读） |
| 应用端口 | `application/hub.DispatchWorkerSpec` | `Plugin string json:"plugin,omitempty"` |
| Hub 启动请求 | `application/hub.LaunchRequest` | `WorkerPlugin string json:"worker_plugin,omitempty"` |
| Worker spec | `boot/hostspec.Spec` / `sessiondapp.TeammateWiring` | `WorkerPlugin string`（`worker_plugin`；旧 spec 缺省视为空 → default） |

### 1.2 Worker 运行时模型

```text
Dot --dot_dispatch_workers(workers[].plugin)--> hub
  hub planDispatchWorkers:
      effective = EffectiveWorkerPlugin(raw)           # 空 -> default
      if !installed(effective): reject worker with error; others continue
      ledger.WorkerAssignment.Plugin = effective       # 持久化生效值
      spawn DispatchWorker -> Wake(sessionID)
  Wake:
      reverse lookup ledger -> WorkerRole(dbRole), WorkerPlugin(effective)
      LaunchRequest{WorkerRole, WorkerPlugin} -> launcher
  launcher:
      profile = resolveProfileMember(role_id)
      worker spec:
        TeamMember{profile.*, Plugins: [effectivePlugin]}  # worker 以 plugin 为准
        WorkerPlugin = effectivePlugin
  worker sessiond startup:
      pluginManager.Load() (all installed)
      ActivateDefaultPlugin() (main baseline)
      if role == worker:
          if workerPlugin == "" -> default
          if !installed(workerPlugin): fail startup (defensive; dispatch should catch)
          pluginManager.Activate(workerPlugin)   # 同时切 visibility.Active 与 skill.Registry.activePlugin
          wiring.Plugins = [workerPlugin]
      system prompt catalog = skills of activePlugin (only workerPlugin)
      skill_activate = registry.Get(name) in activePlugin (only workerPlugin)
      tool face = tools_policy ∩ plugin include/exclude of workerPlugin
      delegated plane: switch_plugin/switch_mode hidden; skill_activate 按角色装配插件集合可见且可调用（2026-12-20 后续裁决，覆盖本稿“skill_activate 隐藏”的历史描述）
```

关键不变式：

1. **activePlugin 与工具面一致**：Worker 进程里 `skill.Registry.activePlugin`、`visibility.Active()`、`wiring.Plugins[0]`、目录 Skill 集合必须是同一个 `effectivePlugin`；不再出现"工具面是 software-engineering、activePlugin 还是 default"的错位。
2. **插件选择随 Worker 生命周期固定**：Worker 是委派执行面，`switch_plugin` 不可见；不能在运行中自行换插件。LRU 淘汰后再次 Wake 由账本里的 `WorkerPlugin` 重新拉起同一插件。
3. **旧账本兼容**：旧 `WorkerAssignment` 无 `Plugin` 字段 → 读出为空 → `EffectiveWorkerPlugin("") == "default"`；行为明确且不失败。若旧 Worker 在升级后 resume 会被拉到 default（release notes 写明）。
4. **Worker spec 读取即删**：沿用 `--spec` 0644/0600 与 `LoadSpec` 既有安全约束；`WorkerPlugin` 与 role/system_prompt 一并搬运，不写 argv。
5. **Agent Profile 关系**：本批 Worker 的插件选择以 `plugin` 入参（或 default）为权威，Agent Profile 的 `plugins` 字段不覆盖 Worker 的插件选择（仍用于 subagent）；`tools_policy` / `permission_groups` / `system_prompt` 继续来自 Agent Profile + 权限轴，插件只收窄、不放宽。若未来要限制"某角色只允许某插件白名单"，另做安全评审，不在本批偷偷收紧。

### 1.3 Dot 自适应选择插件

- Dot 纯管家当前没有插件目录工具（`RegisterProductTools=false`，`plugins_list` 未注册/不在白名单）。
- 复用现有 `plugins_list` 实现：把 `RegisterProductTools` 里的 `plugins_list` 注册抽成唯一共享函数 `RegisterPluginsListTool(runtime, plugins)`，Dot 管家装配时也注册，并加入 `dotStewardToolWhitelist`；输出仍为 name / description / include / exclude / skills / mcp_servers（同一判据，无第二份目录）。
- `dot_dispatch_workers` 工具描述补充：
  - 每个 worker 可给 `plugin`，省略即 `default`；
  - 需要按任务选择插件时先调用 `plugins_list` 查看已装插件及描述；
  - 插件名不存在会在派发前报错且该 Worker 不建会话/不落账，请按错误里可用插件重派。
- Dot 的系统提示词不静态固化插件清单（避免与 plugins 目录漂移）；清单经工具结果按需读取。

### 1.4 伪代码（关键分支）

```text
on_dot_dispatch_workers(args):
    for each w in args.workers:
        eff = EffectiveWorkerPlugin(w.plugin)      # empty -> "default"
        if !hubPluginCatalog.Has(eff):
            reject(w, reason="unknown plugin: "+w.plugin+"; available="+list)
            continue
        plan = create_worker_session(role=roleCheck(w.role_id), plugin=eff, ws=w.target_workspace_id)
    if len(plans)==0: return protocol_error(全部被拒，未建会话/未落账)
    ledger = board.Create(plans)                   # each WorkerAssignment.Plugin = eff
    for each worker in plans: spawn+Wake+DeliverTurn
    if any rejections: return protocol_error(partially dispatched + 逐项原因)
    return record

on_worker_wake(sessionID):
    role, plugin := ledger.WorkerBindingOf(sessionID)   # plugin empty -> default
    launch(spec={role, worker_plugin: plugin, plugins:[plugin]})

on_worker_start(spec):
    if spec.role != worker: normal paths unchanged
    plugin = EffectiveWorkerPlugin(spec.worker_plugin)
    if !installed(plugin): fail startup explicitly
    pluginManager.Activate(plugin)  # visibility + skill.Registry.activePlugin + catalog
```

---

## 2. 架构图与数据流

```mermaid
flowchart LR
    DOT["Dot master"] -->|"dot_dispatch_workers(workers[].plugin)"| TOOL["boot/dotsessiondapp 工具"]
    TOOL -->|"dot.dispatch.create"| HUB["application/hub/server 派发期"]
    HUB --> PLAN["planDispatchWorkers: role + plugin 校验"]
    PLAN --> CAT["已安装插件目录（唯一校验）"]
    PLAN --> LEDGER["store/dot 派工账本 (WorkerAssignment.Plugin)"]
    LEDGER --> WAKE["hub Wake 反查 role + plugin"]
    WAKE --> LAUNCH["boot/hubapp worker spec (worker_plugin, Plugins=[plugin])"]
    LAUNCH --> SESSIOND["worker sessiond 启动"]
    SESSIOND --> PM["plugin.Manager.Activate(plugin)"]
    PM --> VIS["visibility.Active + skill.Registry.activePlugin"]
    VIS --> CATALOG["system prompt 当前插件 Skill 目录"]
    VIS --> FACE["worker 工具面 = tools_policy ∩ plugin include/exclude"]
```

```mermaid
sequenceDiagram
    participant D as Dot
    participant T as dot_dispatch_workers
    participant H as hub planDispatchWorkers
    participant L as dispatch ledger
    participant W as hub Wake/launcher
    participant S as worker sessiond
    D->>T: workers:[{role_id, plugin?, target_workspace_id, task_prompt}]
    T->>H: dot.dispatch.create
    H->>H: effective=trim(plugin)||default; 检查已安装插件
    alt plugin 不存在
        H-->>T: 逐项错误（未建会话/未落账；同批合法项继续）
        T-->>D: 错误 + available plugins（可重派）
    else plugin 合法
        H->>L: 落账 WorkerAssignment.Plugin=effective
        H->>W: spawn/唤醒
        W->>S: spec{role, worker_plugin, plugins:[plugin]}
        S->>S: Activate(plugin) -> 目录/工具面/skill_activate 同源
    end
```

---

## 3. 现状与缺陷

| # | 缺陷 | 根因 | 红测名（实施前先写） |
|---|---|---|---|
| D1 | Dot 无法给 worker 指定插件，`dot_dispatch_workers` 只接受 role_id/workspace/task_prompt | `boot/dotsessiondapp/sessiond_dot_dispatch.go:80-105` 的 `dispatchWorkerSpec` 无 `plugin` | `TestDotDispatchWorkersToolAcceptsPluginParam`（工具层 RPC 参数含 plugin；空/显式都发出正确请求） |
| D2 | 派发期/账本/视图不保存插件选择 | `contract/hub/dot_dispatch.go:18-25`、`store/dot/dispatch_kv.go:86-100`、`application/hub/server/dot_dispatch_rpc.go:96-135` 无 Plugin | `TestPlanDispatchWorkersResolvesPluginDefaultAndExplicit` + `TestDispatchLedgerPersistsWorkerPlugin` |
| D3 | Wake/启动链路只反查 role，worker 进程里 activePlugin 仍是 `default`，与工具面/目录不一致 | `application/hub/server/lru.go:423-430` 仅 `WorkerRoleOf`；`boot/hubapp/hub_launch.go:236/372` worker spec 无插件；`boot/sessiondapp/sessiond_assembly.go:367` 固定 `ActivateDefaultPlugin` | `TestWakePassesWorkerPluginFromDispatchLedger` + `TestWorkerSessiondActivatesSelectedPlugin` + `TestWorkerCatalogAndSkillActivateUseSelectedPlugin` |
| D4 | Dot 纯管家看不到已安装插件，无法自适应选择 | `boot/sessiondapp/sessiond_assembly.go:354-366` steward 不注册 `RegisterProductTools`；`boot/sessiondapp/dot_steward_contract.go:128-156` 白名单无 `plugins_list` | `TestDotStewardCanListInstalledPlugins` |
| D5 | 未知插件没有派发前拒绝/可重派错误 | 无校验分支 | `TestPlanDispatchWorkersRejectsUnknownPluginButKeepsBatch` + `TestDotDispatchCreateRejectsUnknownPluginWithoutBlockingBatch` |
| D6 | 旧账本缺 Plugin 无兜底；Worker 运行时插件选择未定义 | 无字段/无默认 helper | `TestWorkerPluginDefaultsToDefaultForLegacyLedger` + `TestEffectiveWorkerPluginEmptyIsDefault` |

---

## 4. 里程碑与测试

- **M0 契约/DTO/账本**：`DotDispatchWorkerSpec.Plugin`、`DispatchWorkerSpec.Plugin`、`WorkerAssignment.Plugin`、`WorkerAssignmentView.Plugin`、`WorkerAssignmentView.Plugin` 翻译、`EffectiveWorkerPlugin` 唯一 helper（空→default）；账本规范化/旧记录兼容。
  - 测试：`TestEffectiveWorkerPluginEmptyIsDefault`、`TestDispatchLedgerPersistsWorkerPlugin`、`TestWorkerPluginDefaultsToDefaultForLegacyLedger`。
- **M1 Hub 派发期校验**：`planDispatchWorkers` 增加 `ResolvePlugin` 窄端口（hubapp 注入已安装插件查询）；未知插件拒绝但不阻塞同批；错误带可用插件名；全部非法不落账。
  - 测试：`TestPlanDispatchWorkersResolvesPluginDefaultAndExplicit`、`TestPlanDispatchWorkersRejectsUnknownPluginButKeepsBatch`、`TestDotDispatchCreateRejectsUnknownPluginWithoutBlockingBatch`。
- **M2 Wake → spec → sessiond 运行时**：`DispatchBoardManager` 反查 role+plugin（单次账本查询，避免两份 FindDispatchByWorker）；`LaunchRequest.WorkerPlugin`；`writeWorkerSpec` 写 `worker_plugin` + `Plugins=[plugin]`；worker sessiond 启动时 `Activate(plugin)` 且校验插件存在；worker wiring/目录/skill_activate 同源。
  - 测试：`TestWakePassesWorkerPluginFromDispatchLedger`、`TestWorkerSpecCarriesPluginAndSinglePluginFace`、`TestWorkerSessiondActivatesSelectedPlugin`、`TestWorkerCatalogAndSkillActivateUseSelectedPlugin`、`TestWorkerStartupFailsExplicitlyOnMissingPlugin`、`TestWorkerCannotSwitchPlugin`。
- **M3 Dot 自适应目录与工具描述**：抽取单一 `RegisterPluginsListTool` 并接入 steward 白名单；更新 `dot_dispatch_workers` 工具描述与错误提示；插件目录读取走同一实现。
  - 测试：`TestDotStewardCanListInstalledPlugins`、`TestDotDispatchWorkersToolAcceptsPluginParam`、`TestDotDispatchWorkersErrorMentionsAvailablePlugins`。
- **M4 端到端与旧测试**：tool → hub → ledger → wake → worker sessiond → system prompt 目录/工具面全链路；检查旧 worker role/launch 测试更新（`hub_worker_role_launch_test.go`、`dot_dispatch_role_test.go`、`sessiond_worker_role_test.go` 的 wiring/spec 断言）。
- 旧测试翻新：`boot/hubapp/hub_worker_role_launch_test.go` 增加 WorkerPlugin；`application/hub/server/dot_dispatch_role_test.go` 增加 plugin 校验用例；`boot/sessiondapp/sessiond_worker_role_test.go` 增加 selected plugin 断言；其它既有 role/ledger 用例保持绿。

---

## 5. 验证与保障

- 命令：`gofmt -l .`、`go build ./...`、`go build -tags "gui,desktop,production" ./...`、`go vet ./...`、相关包 `go test ... -count=1 -v`、`go test -race ./application/hub/... ./boot/hubapp ./boot/sessiondapp ./boot/dotsessiondapp ./store/dot ./contract/hub ./contract/dto -count=1`。
- 结构门禁：
  - `plugin` 默认化只在 `EffectiveWorkerPlugin` 一处；
  - 插件存在性校验只在 hub 派发期一处（Dot 工具层仅透传错误）；
  - 账本反查只调用一次 `FindDispatchByWorker`；
  - `plugins_list` 只有一份注册/渲染实现（extract 共享函数后两处调用）；
  - 无第二份 Worker spec/role 映射逻辑。
- 性能：派发期插件目录查询按调用读取（与 role resolver 同模式），不引入全局缓存；批量 N 个 Worker 仅 N 次 map 查询，可忽略；账本字段增量为空时省略（`omitempty`）。
- 并发：worker 各自独立 sessiond 进程；activePlugin 是进程级，单 worker 单进程无并发切换竞争；`-race` 覆盖 hub 派发并发/多会话不同插件。
- 反孤立：`WorkerPlugin` 必须贯通 tool→ledger→wake→spec→sessiond→catalog 全链，端到端用例证明；`WorkerAssignmentView.Plugin` 有看板消费者（或至少 JSON 投影测试）；不新增无消费者字段。
- 迁移/兼容：旧账本无 Plugin → default；旧 spec 无 worker_plugin → default；旧前端忽略新增 JSON 字段；release notes 说明旧 Worker resume 会按 default 激活。

---

## 6. 红测复跑

| 缺陷 | 红测命令 | 初始失败 | 转绿标准 |
|---|---|---|---|
| D1/D2 | `go test ./application/hub/... ./store/dot ./boot/dotsessiondapp -run 'TestPlanDispatchWorkersResolvesPlugin|TestDispatchLedgerPersistsWorkerPlugin|TestDotDispatchWorkersToolAcceptsPluginParam' -count=1 -v` | schema/账本无 plugin 字段/未默认 | 空→default、显式保存、批量混合正确 |
| D3 | `go test ./application/hub/server ./boot/hubapp ./boot/sessiondapp -run 'TestWakePassesWorkerPlugin|TestWorkerSpecCarriesPlugin|TestWorkerSessiondActivatesSelectedPlugin|TestWorkerCatalogAndSkillActivateUseSelectedPlugin' -count=1 -v` | worker 仍 activePlugin=default | 目录/工具面/skill_activate 同属所选插件 |
| D4 | `go test ./boot/dotsessiondapp ./boot/sessiondapp -run 'TestDotStewardCanListInstalledPlugins' -count=1 -v` | steward 无插件目录工具 | Dot 可读已装插件目录 |
| D5 | `go test ./application/hub/server ./boot/hubapp -run 'TestPlanDispatchWorkersRejectsUnknownPlugin|TestDotDispatchCreateRejectsUnknownPlugin' -count=1 -v` | 未知插件未被拒 | 不建会话/不落账，错误含可用插件，合法项继续 |
| D6 | `go test ./store/dot ./boot/sessiondapp -run 'TestEffectiveWorkerPluginEmptyIsDefault|TestWorkerPluginDefaultsToDefaultForLegacyLedger' -count=1 -v` | 无默认 helper/旧记录不兜底 | 空/旧记录→default |

验收标准：行为正确（空→default；显式→指定插件；未知→报错不派发；Worker 运行期 activePlugin/目录/工具面一致；切换/唤醒保持；Dot 可列插件自适应），不是断言放宽。未转绿归属：D1/D4 归 `boot/dotsessiondapp`/`boot/sessiondapp`；D2/D5 归 `contract/hub`/`store/dot`/`application/hub/server`；D3 归 `application/hub`/`boot/hubapp`/`boot/sessiondapp`；D6 归 `store/dot`/`boot/sessiondapp`。
