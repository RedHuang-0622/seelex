# Boot：进程组合根

## 生态位

`boot` 是 Seelex 唯一的进程级组合根。它把已解析的启动参数、构建期版本、运行时、
存储、Application 组件、工具注册和前端宿主装配成一台可运行实例；主要调用方是
`infra` 各产物组合根（infra/mono / infra/tui / infra/gui，根目录 main.go 已随
docs/2026-11-11-tui-slimming M3b 退役）与 hub 入口。会话宿主组合根自 T1 起位于
`boot/sessiondapp`，`infra/sessiond` 不再经过本包，因此不会把 hub server 或前端
实现拖进宿主闭包。

## 职责与非职责

职责：

- 固定装配顺序，并把关机动作登记为逆序清理栈。
- 构造 Seelex Runtime、Store、Workspace、Application 与前端依赖。
- 注册产品工具、权限门、Plugin/Skill/MCP、项目看板、定时任务等宿主能力。
- 把启动警告与插件根读数送入用户可见面。
- 选择并启动 `tui`、`gui`、`headless` 或 `backend` 前端。

非职责：

- 不解析 flag、不定义默认参数、不解析配置责任链；这些归 `internal/startup`。
- 不实现会话、聊天、上下文、工具、权限或存储业务规则。
- 不渲染 UI；前端只消费 Application owner 的窄依赖。
- 不持有可在多入口复制的第二份装配流程。

## 文件结构

| 文件 | 职责 |
|---|---|
| `monoapp/app.go` | backend mono 的 `Options`、`App`、`Run`、`Serve`、逆序清理与失败收尾（mono 前端只剩 backend 诊断台）。 |
| `sessiondapp/` | 会话宿主组合根与 Runtime/Store/Application/权限/工具的唯一共用装配实现。 |
| `hubapp/hub_index.go` | hub 驱动只读面的装配接缝：store 行读数 → 板侧 `SessionReads` 端口。 |
| `monoapp/frontend*.go` | backend 诊断台的分派与装配；gui/headless/tui 的 mono 装配已退役（2026-11-08，只走 split 驱动面）。 |
| `frontendapp/split_driver_ports.go` | split 前端共用的关键/边缘端口健全性检查。 |
| `frontendapp/entry/split_headless.go` | headless 的 split 装配与无窗口驱动入口。 |
| `frontendapp/entry/split_tui_dependencies.go` | TUI 的 split 字段搬运；端口到界面形状的适配在 `tui` 包。 |
| `frontendapp_compat_tui.go` | boot 根对 TUI 驱动入口的 compat 面（`tui` 标签）：`TUIDriverModel` / `SplitAttachTUI` 复用 entry 唯一装配；原 `frontendapp_compat_nogui.go`，标签矩阵 M1 改名换标签（docs/2026-11-11-tui-slimming/plan.md）。 |
| `supervisorapp/tui.go` | `ServeTUI`：tui 产物的入口面（infra/tui 组合根，M3 接线）——只校验前端==tui、拓扑==split，装配与拉起复用 `SplitServe`（与 `supervisorapp/gui.go` 的 `ServeGUI` 逐字对称）。 |

编译标签只决定某个前端实现是否可用；启动语义仍以本包唯一装配流程为准。

## 核心实现

- `Options` 只携带 `*startup.Flags` 与构建期版本。
- `Run` 依次完成模式校验、配置/提示词目录解析，并调用 `sessiondapp` 的共用装配实现
  构造 Runtime、数据根闸门、Store、权限、工具、Plugin 与 Application。
- `App.addCleanup` 记录清理动作；`Shutdown` 按逆序执行且幂等。
- 启动中任一阶段失败都经 `App.fail` 回收已装配资源，不把半初始化实例交给入口。
- `Serve` 只做前端分派；进程生命周期不写进各前端。
- split 形态只拨号、折端口并把统一端口交给前端；`application/hub` 是唯一 hub，
  GUI/TUI/headless 的客户端投影各自留在前端包。

## 数据流与生命周期

```text
infra/* 组合根 main.go（mono / tui / gui）
  -> internal/startup.BindFlags / flag.Parse
  -> boot.Run(Options)
     -> startup mode + path chain
     -> Runtime / data-root guard / Store / Workspace
     -> permission / tools / plugins / Application
     -> immutable projections + frontend dependencies
  -> App.Serve()
  -> defer App.Shutdown()（逆序、幂等）
```

装配顺序是行为：例如提示词目录必须先于提示词消费者，Store 必须先于会话持久化，
权限门必须先于工具暴露，Plugin 激活必须先于技能可见性读取。新增步骤必须在
`Run` 的明确位置解释顺序理由，并登记需要的清理动作。

## 依赖方向

允许依赖：

- `internal/startup` 的启动参数、路径和插件根解析。
- `internal/hubwire` 的平台 IPC 连接；宿主连接不得为了拨号 import hub server 实现。
- `boot/sessiondapp` 的共用 Runtime/Store/Application 装配与 sessiond 入口。
- `application/**`、`internal/host`、`backend/**`、`kernel/**`、`store/**`、
  `contract/**`、`console` 与四种前端包。

禁止：

- 被 Application、Backend、Kernel、Store 反向 import。
- 在业务域内复制 flag 名、路径责任链或工具注册表。
- 按前端模式在业务实现内部增加分支；差异只放在本装配层。

## 并发、存储与错误语义

- `Shutdown` 必须可重复调用；清理错误不得阻止后续清理。
- 数据根只允许本进程作为默认写者；启动闸门和 `store/root` 锁是两层防线。
- 装配失败要先回收已获得资源，错误返回入口，不能 `os.Exit`。
- 后台 goroutine、MCP、数据库或文件句柄必须在 `App` 关闭路径中可终止。

## 子进程委派（`subsession_spawn.go`，m1-spawn）

`seelex-sessiond` 除了承载一个会话，还能**真起子进程**（`--role=subsession`）：
`SubsessionSpawner` 实现 `workunit.SubsessionSpawner` 端口，执行面（`assemble.RunWorker`）
只"要求"起进程，不知道进程怎么起。

- **默认开**（`wi-m5-default-on` 起）：teammate 派活默认就交给 `sessiond --role=subsession`
  （装配点在 `sessiond.go` 的 `attachSubsessionSpawner`）。显式 `SEELEX_SUBSESSION_PROCESS=0`
  （或 `false`/`off`/`no`）才关回进程内原路。
  - **为什么只对 teammate**：这条委派路径的 spawn 请求本来就硬编码 `workunit.KindTeammate`；
  - **subagent 不进进程（已定，2026-11-02）**：这条决定是有意为之，不是还没接完。依据是它走
    `runtime_subagent.go` 的进程内作业（`toolreg.JobKindSubagent`），短任务多；而 spawn 决策路径
    里 `Kind` 硬编码 `KindTeammate`、全程没有 `KindSubagent` 分支，结构天然就是分级的。
    要改（让 subagent 也进进程）属**独立工作项**：先给 `WorkItemID`/role 找真来源，再把 `Kind`
    变成请求字段——不是把开关拆成两个就完事。
- **层数只有一个累加点**：`childEnv` 先剔除继承来的 `SEELEX_SUBSESSION_DEPTH`，再显式写
  `本进程层数+1`。`Serve` 里不再 `Setenv`，也**禁止** `defer os.Unsetenv`（父 unset 只会让
  自己下一次 spawn 算低层数 = 绕闸）。`subsessionDepth()` 是 fail-closed：读不懂/负数按 ≥1 拒。
- **`--spec` 落在 `--state-dir/subsession-spec/`（0600）**，子进程读完即删；subagent 那条
  子进程不读 spec，父在 `Wait` 返回后兜底删掉（提示词不许留盘）。
- **不留孤儿**：`SessiondHost.Shutdown` 先 `Kill` 全部子进程、再等全部 `Wait` 返回（有限
  deadline），之后才等在途回合；`Kill`（最后手段）同样先杀子进程。`host.subsession.spawned`
  与 `exited` 仍是**同一个上报点**（起在 `Spawn`、退在 `Wait` 返回处），载荷未改。
- 判据（进程级，贴实测）：`go test ./boot -run 'TestSubsessionSpawn|TestHostReap' -v`
  —— spawn 后 `tasklist` 查得到 pid，父 Shutdown 后查不到；深度闸脏值另有用例。

## 扩展方式

1. 新启动参数放 `internal/startup.Flags` 和 `BindFlags`。
2. 新前置资源在 `boot/sessiondapp/runtime.go` 构造，并登记逆序清理。
3. 新工具/能力注册放本包现有注册文件；跨进程服务协议先放 `contract/`。
4. 新前端只实现 `StartFrontend` 分支和该前端自己的窄依赖装配。
5. 任何新步骤都要同步 `README.md`、`contract`/协议测试和仓库级启动用例。

## Review 指南

- 新代码是否把业务判据塞进 `Run`，而不是放入拥有该规则的领域包。
- 失败路径是否漏掉清理、重复关闭或吞掉首个错误。
- 是否绕开 `internal/startup` 另写 flag/路径/插件根解析。
- 是否绕开 `internal/host` 把 Store/Engine 具体类型直接泄漏给 Application。
- 前端是否直接 import Backend、Middle 或 Store。
- 新常驻 goroutine、Watch、MCP、子进程和文件句柄是否进入关闭栈。

## 测试与验证

```text
go test ./e2e/ -run 'Boot|Session|Plugin' -count=1
go test ./test/ -run 'Smoke|Boot|Permission|Plugin' -count=1
go build ./...
go build -tags "gui,desktop,production" ./...
```

真实装配主要覆盖在 `e2e/` 与 `test/`；本包当前没有独立测试文件，不能用局部
单测替代仓库级启动链路验证。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。
>
> T1 已将 sessiond、Runtime/Store/Application、权限和工具装配的索引迁到
> [`sessiondapp/README.md`](sessiondapp/README.md)。根 `boot` 的完整分卷索引将在
> T3 组合根拆分时由生成器统一重建。

### app.go

- `func (a *App) addCleanup(fn func())` — addCleanup 登记一个关机动作。顺序语义与 `defer` 一致：逆序执行。
- `func (a *App) Shutdown()` — Shutdown 按装配逆序释放全部部件（幂等：重复调用只会跑一次清理）。
- `func (a *App) close()` — close 执行清理栈；backend 诊断输出**最后**关（它的 defer 最先注册）。
- `func (a *App) fail(err error) error` — fail 是 Run 的错误返回姿态：先按已登记的清理栈收拾干净，再把原错误交给入口。
- `func (a *App) Serve() error` — Serve 跑前端（tui/gui/headless/backend）——前端形态是入口选择，装配与它无关。
- `func Run(opts Options) (*App, error)` — Run 装配一台完整的 Seelex。返回的 App 必须在 Serve 之后 Shutdown。

### frontend.go

- `func StartFrontend(flags *startup.Flags, app *application.Service, backendOutput io.Writer, startupWarning string, version string) error` — StartFrontend 按 `-frontend` 选择形态，并把装配表交出的 owner 直接给该形态。

### frontend_gui.go

- `func guiAvailable() bool`
- `func guiDependencies(components assembly.Components) gui.Dependencies` — guiDependencies 是桌面宿主的装配表：一行一个端口，右值是拥有该用例的组件指针。
- `func startGUI(service *application.Service, startupWarning, version string) error` — startGUI 拥有 GUI 形态的构造与关闭顺序：headless 冒烟控制面（只在
- `func startTUI(*application.Service) error` — GUI 产物专注桌面形态；TUI 走 tui 标签产物（infra/tui 组合根，docs/2026-11-11-tui-slimming M1 标签矩阵）。

### frontend_ports.go

- `func headlessDependencies(components assembly.Components) headless.Dependencies`
- `func consoleDependencies(components assembly.Components) console.Dependencies`

### frontendapp_compat_tui.go

> 标签矩阵 M1（docs/2026-11-11-tui-slimming/plan.md）：原 `frontendapp_compat_nogui.go`
> 改名为本文件并换标签 `!gui` → `tui`；函数身份逐字不变。已退役的 `boot/frontend_tui.go`
> （mono 侧 TUI 装配：`tuiDependencies` / `InitTUI` / `startTUI` / `StartTUI`）从索引移除，
> 这些标识符不许回来（`test/tui_mono_legacy_gate_test.go` 钉着）——mono 产物不再装配
> TUI 驱动入口。

- `func TUIDriverModel(stateDir string, out io.Writer) (tui.Model, *tui.DriverClient, error)` — TUIDriverModel 用已在跑的板子装配 TUI 模型（只属 tui 产物）。
- `func SplitAttachTUI(ctx context.Context, opts SplitOptions) (tui.Model, *tui.DriverClient, error)` — SplitAttachTUI 保证板子在并把 TUI 装成驱动形态（只属 tui 产物）。

### frontendapp/split_driver_ports.go

- `func splitPortReadiness(frontend string, ports DriverPorts, report func(string)) error` — 检查 split 前端关键端口并上报边缘降级。

### frontendapp/entry/split_headless.go

- `func (a splitHeadlessAttachment) Close()` — 断开 headless 的驱动连接。
- `func SplitAttachHeadless(ctx context.Context, opts SplitOptions) (splitHeadlessAttachment, error)` — 保证板子在并装配 headless。
- `func attachSplitHeadless(ctx context.Context, opts SplitOptions) (splitHeadlessAttachment, error)` — 拨号、折端口并构造 headless 依赖。
- `func splitHeadlessDependencies(ports DriverPorts, report func(string)) (headless.Dependencies, *headless.DriverView, error)` — 把统一端口折成 headless 前端依赖。

### frontendapp/entry/split_tui_dependencies.go

- `func splitTUIDependencies(ports DriverPorts, opts SplitOptions) (tui.Dependencies, *tui.DriverClient, error)` — 把统一端口交给 TUI 并建立唯一驱动客户端。
