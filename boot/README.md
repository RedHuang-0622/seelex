# Boot：进程组合根（根包 = 兼容面）

## 生态位

`boot` 是进程级组合根家族的根包。进程内全量装配（Runtime/Store/Application/权限/
工具 + 前端宿主）的唯一实现在 `boot/sessiondapp`（会话宿主）；编排面（拓扑解释、
hub/sessiond 进程驻留、级联收尾、产品入口校验）在 `boot/supervisorapp`；hub 只读面
在 `boot/hubapp`；split 前端装配在 `boot/frontendapp`（含 `entry/` 标签矩阵）。

**mono 全形态产物已退役（2026-11-21，用户裁决）**：`boot/monoapp`（进程内 mono
装配表）与 `infra/mono`（mono 组合根）已删除；发布链的 seelex.exe 由 TUI 产物
`infra/tui` 承担。根包 `boot` 现在只保留 T1 兼容面（别名/转发，服务于测试与
e2e 基建的历史命名）与 split 拨号接缝；`infra/*` 各产物组合根不再经过根包。

## 职责与非职责

职责：

- 根包 compat 面：把 `sessiondapp` / `hubapp` / `supervisorapp` / `frontendapp` /
  `boot/shared` 的公开身份以历史名字转发给测试与 e2e 基建（`*_compat*.go`）。
- TUI 驱动入口的 compat 面（`tui` 标签）：`TUIDriverModel` / `SplitAttachTUI`
  复用 `frontendapp/entry` 的唯一装配。
- split 前端的拨号接缝（`DialDriver`）与管道关闭的平台适配（`pipe_close_*.go`，
  实现在 `internal/hubwire`）。

非职责：

- 不再装配引擎 owner（mono 装配表已随产物退役删除）。
- 不解析 flag、不定义默认参数、不解析配置责任链；这些归 `internal/startup`。
- 不实现会话、聊天、上下文、工具、权限或存储业务规则（owner 在 sessiondapp 与各域）。
- 不渲染 UI；前端只消费驱动端口。

## 文件结构

| 文件 | 职责 |
|---|---|
| `sessiondapp/` | 会话宿主组合根与 Runtime/Store/Application/权限/工具的唯一共用装配实现。 |
| `hubapp/hub_index.go` | hub 驱动只读面的装配接缝：store 行读数 → 板侧 `SessionReads` 端口。 |
| `supervisorapp/` | 编排面：拓扑解释、hub/sessiond 进程驻留、级联收尾、产品入口校验（`ServeGUI`/`ServeTUI`）与诊断。 |
| `frontendapp/` | split 前端共用的拨号与端口装配（`split_driver_ports.go`、`driver_ports.go`）。 |
| `frontendapp/entry/` | split 各前端形态的标签矩阵装配（tui / gui / headless）。 |
| `sessiondapp_compat.go` / `hubapp_compat.go` / `supervisorapp_compat.go` / `topology_compat.go` / `frontendapp_compat.go` | 根包 compat 面：子包身份的历史命名转发（T1 兼容边缘，服务测试与 e2e 基建）。 |
| `frontendapp_compat_tui.go` | boot 根对 TUI 驱动入口的 compat 面（`tui` 标签）：`TUIDriverModel` / `SplitAttachTUI` 复用 entry 唯一装配；原 `frontendapp_compat_nogui.go`，标签矩阵 M1 改名换标签（docs/2026-11-11-tui-slimming/plan.md）。 |
| `pipe_close_other.go` / `pipe_close_windows.go` | 管道关闭的平台适配，实现下沉 `internal/hubwire`。 |

编译标签只决定某个前端实现是否编进产物；split 前端装配的唯一实现在
`frontendapp/entry`（标签矩阵见其 README）。

## 核心实现

- 根包 compat 面只做别名与单行转发（同身份迁移的登记面），不持有装配知识。
- split 形态的装配唯一实现在 `frontendapp/entry`：拨号 → 折端口 → 前端依赖；
  `application/hub` 是唯一 hub，GUI/TUI/headless 的客户端投影各自留在前端包。
- 产品入口校验在 `supervisorapp.ServeTUI` / `ServeGUI`：前端形态与拓扑必须是
  本产物的那一格，装配与拉起复用 `SplitServe`。

## 数据流与生命周期

```text
infra/tui（默认 seelex 产物，mono 退役 2026-11-21）/ infra/gui 组合根 main.go
  -> internal/startup.BindFlags / flag.Parse
  -> supervisorapp.ServeTUI / ServeGUI（产品校验：前端形态 + 拓扑）
  -> supervisorapp.SplitServe
     -> hub/sessiond 进程复用或初始化
     -> frontendapp/entry（按产物标签）：拨号 → 折端口 → 前端依赖
  -> 前端循环 / 关机级联（sessiond -> frontend -> hub，见 supervisorapp）
```

顺序即行为：hub 先于 frontend 进程、sessiond 按需拉起、收尾逆序级联；装配知识
只住在 owner 子包，根包不复制。

## 依赖方向

允许依赖（根包 compat 面）：

- `boot/sessiondapp` / `boot/hubapp` / `boot/supervisorapp` / `boot/frontendapp`
  （含 entry）与 `boot/shared`：compat 转发的唯一右值。
- `internal/hubwire` 的平台 IPC 连接；宿主连接不得为了拨号 import hub server 实现。
- `backend/engine/assemble` 仅出现在 `sessiondapp_compat.go` 的 `assemble.Runtime`
  类型别名（历史命名转发），不引入装配逻辑。
- `contract/**`、`internal/startup`（类型面）。

禁止：

- 被 Application、Backend、Kernel、Store 反向 import。
- 在业务域内复制 flag 名、路径责任链或工具注册表。
- 在根包新增第三份装配实现；新装配能力进 owner 子包（sessiondapp/supervisorapp）。

## 并发、存储与错误语义

- 根包 compat 面无自身状态；生命周期语义归 owner 子包（sessiondapp 的关机栈、
  supervisorapp 的级联收尾）。
- 数据根只允许本进程作为默认写者；启动闸门和 `store/root` 锁是两层防线。
- 装配失败要先回收已获得资源，错误返回入口，不能 `os.Exit`。

## 子进程委派（`subsession_spawn.go`，m1-spawn）

`seelex-sessiond` 除了承载一个会话，还能**真起子进程**（`--role=subsession`）：
`SubsessionSpawner` 实现 `workunit.SubsessionSpawner` 端口，执行面（`assemble.RunWorker`）
只"要求"起进程，不知道进程怎么起。

- **强制开启（M2 起，无同进程回退）**：唯一执行单元 `subagent`（`Persistence: ephemeral|bound`）的派发强制交给 `sessiond --role=subsession`（装配点在 `sessiond.go` 的 `attachSubsessionSpawner`）；`SEELEX_SUBSESSION_PROCESS=0` 产品开关已退役，未装配 `SubsessionSpawner` 时执行面显式返回 `workunit.ErrSubsessionSpawnerUnavailable`，不静默回退同进程。
  - `--kind=subagent` 支持 `--plugin` 与 `--persistence=ephemeral|bound`；旧 `--kind=teammate` 兼容一版，由 `normalizeSessiond` 归一为 `--kind=subagent --persistence=bound` 并打告警。
  - 跨进程深度上限为 1（`hub → main sessiond → subagent sessiond`），工具面隐藏与深度闸共用同一哨兵 `workunit.ErrNestedSubagentForbidden`。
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
3. 新工具/能力注册放 `boot/sessiondapp` 的注册文件；跨进程服务协议先放 `contract/`。
4. 新前端形态进 `frontendapp/entry` 的标签矩阵（一份 `splitWiredFrontends` + 该
   形态自己的窄依赖装配），不在根包加分派分支。
5. 任何新步骤都要同步 `README.md`、`contract`/协议测试和仓库级启动用例。

## Review 指南

- 根包 compat 面是否仍是纯别名/单行转发，有没有长出第二份装配判据。
- 失败路径是否漏掉清理、重复关闭或吞掉首个错误（owner 子包侧）。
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

> 索引说明：原 `app.go` / `frontend.go` / `frontend_gui.go` / `frontend_ports.go`
> 各段记录的是 mono 全量装配（`App`/`Run`/`StartFrontend`/进程内依赖表）；该实现
> 随 mono 产物退役（2026-11-21）删除，索引段一并移除——`Run`/`StartFrontend`/
> `guiDependencies` 等标识符不许回来。

### frontendapp_compat_tui.go

> 标签矩阵 M1（docs/2026-11-11-tui-slimming/plan.md）：原 `frontendapp_compat_nogui.go`
> 改名为本文件并换标签 `!gui` → `tui`；函数身份逐字不变。已退役的 `boot/frontend_tui.go`
> （mono 侧 TUI 装配：`tuiDependencies` / `InitTUI` / `startTUI` / `StartTUI`）从索引移除，
> 这些标识符不许回来（`test/tui_mono_legacy_gate_test.go` 钉着）——mono 产物已退役
> （2026-11-21），TUI 驱动入口只经本 compat 面复用 entry 唯一装配。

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
