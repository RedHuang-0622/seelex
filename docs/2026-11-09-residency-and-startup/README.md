# 三域常驻与启动编排（Residency & Startup）开发文档

> 状态：**P0 已收口 / P1 部分收口 / P2 已收口 / P3 部分收口**（P1 落了 DialDriver + DriverPorts +
> Supervisor 与进程级判据；GUI 本体仍是 mono，R1/R2 的 GUI 版本未通过——见 §5 P1。
> P2 落了 board.shutdown(v7) + 级联收尾 + 关窗恒隐藏 + --exit-when-drained；P3 落了
> hello build_id + 兼容矩阵 + 五产物构建（三处删除项因 P1 未完成而不能做）。判据原文见 §5）。
> **P3 之后的搬迁已独立成施工图**：`board-migration-plan.md`（两条判据——"假想手机端 + 上级 dot
> 必须能做什么"决定**搬不搬**；"领域 unit"决定**怎么切**，`boardunit` 只持有与路由、不含任何领域判据）。
> 本文只写口径、改动面与判据，不含实现细节。
> 目标读者：接手的开发者 / teammate。任何一行与代码不符时，**以代码为准并回来改本文**。
> 上游文档：`docs/2026-11-08-subsession-isolation/HANDOFF.md`（目标拓扑）、
> `docs/2026-11-02-tui-hub-driver/README.md` §5（驱动形态缺的方法）、
> `docs/research/2026-11-01-codex-residency-and-tray.md`（常驻与托盘调研）。

---

## 0. 一句话口径（先定死，后面全部由它推导）

**持久化运行只由 `hub` 与 `sessiond` 两类进程承担；`frontend` 是可随时生灭的驱动。**

- 关掉窗口（叉掉）：**只影响 frontend**，会话照旧在 `sessiond` 里跑。
- 托盘图标"退出"：**唯一的真退出**，走一次 quit 级联（driver 断 → 宿主 drain → 板自退）。
- 其他一切（切前端、前端崩溃、TUI 退出、第二次启动）：都只是**驱动离开/加入**，板上会话不受影响。

这条口径与现状的差距，见 §2。

---

## 1. 三域职责与 liveness 归属

### 1.1 职责矩阵

| 域 | 进程 | 承载什么 | 退出时机 | 谁判定它活着 |
|---|---|---|---|---|
| 板（hub） | `seelex-hub.exe` | 路由、索引、持久投影、写权租约仲裁、推送 | 只有 `board.shutdown` 级联完成，或人 `taskkill` | 它自己（单实例锁 + `--health`） |
| 会话宿主（session） | `seelex-sessiond.exe --role=session` | 一个会话的引擎与回合；`--role=subsession` 承载一件活 | 板 `host.drain`→收尾→`host.drained`；或 `host.kill` | 板（`host.heartbeat` + lease/epoch） |
| 前端（frontend） | `seelex_gui.exe` / `seelex_tui.exe` / headless | 只渲染 + 只发命令（`driver/port`） | 任意时刻，**不影响任何会话** | 不需要判定——它不在 liveness 面里 |

### 1.2 三态状态机（窗口视角）

```
                 ┌──────────── 前台（窗口可见，驱动在线）────────────┐
   二次启动/托盘"显示" │                                            │ 关窗(叉) / 最小化到托盘
                 └──────────────────────────────┬───────────────────┘
                                                ▼
                       后台运行（frontend 进程可选存活；会话一定在跑）
                                                │
                              托盘"退出"（唯一真退出）
                                                ▼
   退出级联：driver 断开 → hub 对全部宿主 host.drain → 宿主写完终态 → host.drained
             → hub 无宿主存活且 --exit-when-drained → hub 退出 → supervisor 收尾
             → 超时（默认 8s）→ host.kill（已有方法）→ 记录 failed 并注明"被兜底杀掉"
```

### 1.3 判据（可测，逐条对应测试）

| # | 判据 | 测法 |
|---|---|---|
| R1 | 关窗后会话仍可继续，重开窗口看到同一会话 | 进程级 e2e：`taskkill`/关窗 → `session.resume` 成功且历史连续 |
| R2 | 关窗**永不**结束进程外的会话 | 关窗后 `sessiond` pid 不变（`Get-Process` 采样） |
| R3 | 托盘"退出"是唯一级联入口 | 单元测试：`trayMenu.Quit` 必须调用 `Residency.Shutdown`；`OnBeforeClose` 恒返回"不休" |
| R4 | 级联有界：超时后强杀且留痕 | 用例：宿主故意不响应 drain → 8s 后 `host.kill`，记录里 `Error` 写明兜底 |
| R5 | 板常驻不因前端断连而退出 | 断开唯一驱动后 hub pid 不变（`board.state` 仍可查） |
| R6 | 无托盘时关窗不得把程序弄丢 | 托盘起不来 → 关窗=隐藏，二次启动唤回 + 窗口内"退出"按钮 |

---

## 2. 现状盘点（已成立 / 与目标冲突）

### 2.1 已经成立（**不要重做**）

| 事实 | 锚点 |
|---|---|
| 关窗 = 隐藏到托盘，托盘退出才真退（D23） | `gui/shutdown.go` 的 `closeCoordinator`；`gui/tray.go` 顶部纪律 1–4 |
| 托盘"退出"只走一处收尾 | `gui/tray.go` `trayMenu.Quit` → `closeCoordinator.QuitFromTray` |
| `-tray` 启动不显窗口 | `internal/startup/flags.go` `Flags.Tray`；`gui/run_wails.go` `StartHidden` |
| 单实例锁 + 第二次启动唤回窗口 | `gui/run_wails.go` `SingleInstanceLock` |
| 托盘状态行能报"几个回合在跑" | `gui/shutdown.go` `trayStatusRunning` / `countRunningSessions` |
| 板能拉宿主进程 | `boot/hub_launch.go` `SessiondLauncher.Launch`（`--role=session`） |
| 宿主能被板 drain / kill | `contract/hub/methods.go` `host.drain` / `host.kill` / `host.drained` |
| 板有自检与单实例退出码 | `infra/hub/main.go` `--health`、`exitContended=4` |

### 2.2 与目标冲突（必须改）

| # | 冲突 | 证据 | 后果 |
|---|---|---|---|
| C1 | **会话承载在前端进程里** | `main.go` → `boot.Run` → `App.Serve`；`boot/frontend.go` `StartFrontend` 直接把 `application.Service` 交给前端包 | 关掉前端 = 丢会话；前端崩溃 = 会话崩 |
| C2 | **GUI 路径完全不经过板** | 全仓 `driver/hubclient` 的生产使用方只有 `boot/tui_dial.go`（TUI，且要 `SEELEX_TUI_HUB=1`）；`gui/` 只有测试引用 | 没有板 → 谈不上"前端可随时死" |
| C3 | **无托盘时关窗=真退出** | `gui/shutdown.go` `windowPort.TrayActive()` 决定 `BeforeClose` 行为 | 与"关窗不影响会话"直接矛盾（拆分后必须废掉这条分支） |
| C4 | **没有"整板退出"的协议方法** | `contract/hub/methods.go` 有 `host.drain`（单宿主）但无板级 shutdown | 托盘"退出"无法表达"把整台机器收干净" |
| C5 | **板不知道谁在承载** | `board.state` 只有 `Sessions/BusyCount/LiveHosts/…`；宿主上报只有计数级 | "持久化运行"不可观测，无法验证 R2/R5 |

---

## 3. 目标拓扑

```
seelex（启动器 / supervisor，仅编排，不含业务）
  ├─ ensure: seelex-hub          （单实例：state-dir 锁 + endpoint 发现文件 + hello 探测）
  ├─ ensure: seelex-sessiond     （--role=session；按需，hub 也可自己拉）
  └─ spawn : frontend 形态        （按 -frontend 决定，可随时死）
        gui  → seelex_gui.exe     只持 driver/port（hubclient）
        tui  → seelex_tui.exe     只持 driver/port（hubclient）
        headless → 同上（远程/调试同一张面）
        backend  → 一次性回合，允许 in-process（显式标注 mono）
```

**supervisor 只做四件事**，且禁止 import `application/*`、`backend/*`、`store/*`（门禁见 §4.8）：

1. `Ensure`：hub 单例（锁冲突 → 复用已有实例 + 唤回窗口）
2. `Spawn`：宿主与前端进程（参数/环境/日志/WorkDir）
3. `Supervise`：重启退避、僵尸回收、退出码归一
4. `Shutdown`：级联顺序固定 `frontend → host → hub`

---

## 4. 改动面（逐文件）

> 格式：**文件 → 现状锚点 → 改什么 → 判据**。标 `[新增]` 的是新文件。

### 4.1 契约层 `contract/hub/`

| 文件 | 现状锚点 | 改动内容 | 判据 |
|---|---|---|---|
| `version.go` | `const ProtoVersion = 6` | `6 → 7`，版本史补一行"新增 `board.shutdown`" | `hub_test.go` 断言 | 
| `methods.go` | 43 个方法；`MethodHostDrain` 等 | `[新增] MethodBoardShutdown = "board.shutdown"`（driver→board），进 `DriverToBoardMethods` 表 | 方法表计数 43 → 44；`hub_test.go:364` 同步 |
| `board.go` | `SessionEntry.SubsessionCount` 等 | `BoardState` 增 `Frontends []FrontendEntry`、`Hosts []HostEntry`；`HostEntry{SessionID, PID, Role, Phase, StartedAt, LeaseEpoch}` | `board.state` 回执带这两块 |
| `errors.go` | 13 个错误码 | **不新增**；`board.shutdown` 的失败复用 `CAPABILITY_MISSING` + remedy | 计数断言仍 13 |
| `version.go` 版本史 | — | 写清"为什么要新方法而不是复用 host.drain"：host.drain 是**逐宿主**、由板发出；板级自退需要驱动能表达"整台机器收工" | 文档评审 |

`board.shutdown` 帧形状（定死，实现逐字）：

```
请求: { "mode": "drain" | "force", "timeout_ms": 8000 }
回执: { "accepted": true, "hosts": ["s-1","s-2"], "mode": "drain" }
语义: 板收到后对每个在册宿主发 host.drain（mode=force 则直接 host.kill）；
      宿主回 host.drained（或超时）后从在册移除；全部清零且 --exit-when-drained 时板自退。
      回执**不等待**收尾完成（否则驱动会卡在一条 RPC 上），收尾事实由推送面告知。
```

### 4.2 驱动层 `driver/`

| 文件 | 现状锚点 | 改动内容 | 判据 |
|---|---|---|---|
| `port/port.go` | 已有 `Push`、各读/写端口 | `[新增] Residency` 端口：`Shutdown(ctx, mode, timeout) (ShutdownReceipt, error)` | `test/driver_ports_test.go` 编译期断言 |
| `hubclient/client.go` | `Observe` / `Ack` / `Close` 已实现 | 实现 `Residency: Shutdown` → `call(MethodBoardShutdown, …)`；`Close` 保持"只断连接" | 单测：Shutdown 后 Close 幂等 |
| `hubclient/client.go` 顶部注释 | 依赖闭环声明 | 补一句：`Residency` 属于驱动面，**不得**在客户端做级联（级联归板 + supervisor） | `test/driver_imports_test.go` |

### 4.3 装配层 `boot/`

| 文件 | 现状锚点 | 改动内容 | 判据 |
|---|---|---|---|
| `boot/tui_dial.go` | `DialTUIHub`（唯一拨号点） | 改名/泛化为 `DialDriver(ctx, DriverDialOptions)`；`DriverID/Kind` 由前端形态给（gui/tui/headless）；旧符号保留为薄包装一版 | `go vet` + 调用点迁移完成 |
| `boot/driver_ports.go` `[新增]` | 参照 `boot/tui_hub_ports.go` | 把 `TUIHubPorts` 的折端口逻辑抽成形态无关的 `DriverPorts{Snapshot,Events,Submission,Interaction,Lifecycle,History,Subagents,Residency}`；TUI/GUI 共用 | 两个前端都能从同一函数取端口 |
| `boot/residency.go` `[新增]` | — | `Supervisor`：`EnsureHub`（读 endpoint / 锁占用 / `--health` 探测）、`EnsureHost(sessionID)`、`Supervise`（重启退避 ≤5 次）、`ShutdownCascade(ctx, mode)` | 见 R3/R4 |
| `boot/hub_launch.go` | `SessiondLauncher.Launch`（只 start 不 wait） | 补 `Stop(ctx)`（发 `host.drain`，超时 `host.kill`）与 `Pids()` 读面 | R4 |
| `boot/frontend.go` | `StartFrontend` 四分支都拿 `application.Service` | 拆两态：`frontend.Wire`（驱动形态，只吃 `DriverPorts`）与 `frontend.Local`（过渡，保留一版）；`mono/split` 由 `-topology` 显式选 | `touch topology` 两端都能起 |
| `boot/sessiond_host.go` | `ReportSubsessionSpawned` 等上报 | `host.heartbeat` 载荷补 `phase: idle|busy|draining|drained`（**不加新方法**） | `board.state` 的 `Hosts[].Phase` 有值 |
| `boot/sessiond.go` | `attachSubsessionSpawner` 只在此装配 | 保持；补 `--role=session` 侧的 `--idle-exit`（可选，见 §6 风险） | — |

### 4.4 前端层 `gui/`

| 文件 | 现状锚点 | 改动内容 | 判据 |
|---|---|---|---|
| `gui/shutdown.go` | `BeforeClose` 依据 `TrayActive()` 决定退/藏 | **改成恒定"不休"**：`OnBeforeClose` 永远返回 false（隐藏），进程退出只由托盘退出触发；`closeCoordinator.quit` 回调改为"先 `Residency.Shutdown` 再 `runtime.Quit`" | R1/R3；`gui/shutdown_test.go` 改造 |
| `gui/shutdown.go` | `trayStatusHidden/Quitting/Running` | 增一态"会话在后台宿主里（本窗口可关）"，与"本进程还在跑"分开表述 | 文案用例 |
| `gui/tray.go` | `trayMenu.Quit` → `closer.QuitFromTray` | `Quit` 增加一步：`Residency.Shutdown(drain, 8s)`；托盘不可用时，窗口内"退出"按钮走同一入口 | R6 |
| `gui/run_wails.go` | `SingleInstanceLock.OnSecondInstanceLaunch` 只 Show | 补：若本实例正处于"级联中"则拒绝唤回并提示退出中 | 用例 |
| `gui/bridge.go` | 直接持 `application.Service`/`runtime` | 分两阶段：先加 `DriverPorts` 注入口（`bridge.driver`），保留本地 owner；再逐步把方法体换成端口调用 | 阶段化，逐面迁 |
| `gui/frontend/dist/*` | 前端直接调 bridge 方法 | 只改"退出"相关：托盘不可用时显示"退出 Seelex"按钮 | 手测清单 |

### 4.5 前端层 `tui/`

| 文件 | 改动内容 | 判据 |
|---|---|---|
| `boot/frontend_tui.go` | 删 `SEELEX_TUI_HUB` 开关与 `tuiLocalDependencies`（**在 P3，不早于 GUI 迁完**） | `tuiDependencies` 成为唯一装配表 |
| `tui/` | 退出键只断连接（`client.Close`），不尝试停宿主 | 用例：`q` 退出后 `sessiond` pid 不变 |
| 缺的 4 个端口方法 | 属 `docs/2026-11-02-tui-hub-driver/README.md` §5，独立工作项（completion/policy/queue/toolrecord） | 四块界面在驱动形态下不退场 |

### 4.6 `infra/` 与启动器

| 文件 | 改动内容 | 判据 |
|---|---|---|
| `infra/hub/main.go` | 增 `--exit-when-drained`（配合 `board.shutdown`）；`--health` 保持 | 收到级联后无宿主存活即退 0 |
| `infra/sessiond/main.go` | （可选）`--idle-exit=<dur>`：无活且无 lease 时自退，防进程堆积 | 空闲超时后 pid 消失 |
| `main.go` | **变成 supervisor 入口**：解析 `-frontend/-tray/-topology` → `Supervisor.Run()`；前端本体不再在这里起 | `seelex.exe --frontend=gui` 起 3 个进程 |
| `infra/supervisor/` `[新增]` | 若 `main.go` 保持小体量，把编排实现放这里（仍属装配层，只 import 标准库 + `boot` 的端口） | import 门禁 |

### 4.7 构建脚本 `scripts/`

| 文件 | 改动内容 | 判据 |
|---|---|---|
| `scripts/build-dev.sh` | parts 增加 `launcher`（`seelex.exe`，无 gui 标签）；`all` = `launcher services gui tui`；沿用现有"`.new.<pid>` + 原子 mv"与"失败回滚" | `bash scripts/build-dev.sh all` 出 5 个产物 |
| `scripts/version-surface-check.sh` | 产物清单加 `seelex.exe`；四产物 → 五产物逐字比对 | 退出 0 |
| `.githooks/post-commit` | 影响面判定加 `main.go`/`infra/supervisor/**` → 重建 launcher | 只改 hub 时只重建 services |

### 4.8 测试与门禁

| 文件 | 改动内容 | 判据 |
|---|---|---|
| `test/driver_imports_test.go` | 保持；补 `boot/residency.go`、`infra/supervisor/**` 不得 import `application/*`/`backend/*`/`store/*` | 门禁红即拒 |
| `test/residency_lifecycle_test.go` `[新增]` | 进程级（`SEELEX_PROCESS_TEST=1`）：起 hub + 宿主 + 桩前端；关前端 → 会话可 resume；托盘退出 → 全 pid 消失 | R1/R2/R5 |
| `test/board_shutdown_test.go` `[新增]` | `board.shutdown` 三种现场：全 drained / 一个超时（走 kill）/ 无宿主 | R4 |
| `gui/shutdown_test.go` | 语义改造：`BeforeClose` 恒不入收尾；`Quit` 必走 `Residency.Shutdown` | R3/R6 |
| `contract/hub/hub_test.go` | 方法计数 43 → 44；版本断言 6 → 7 | 绿 |

---

## 5. 分阶段进度（每阶段可独立回滚）

> 勾选即进度。每阶段结束必须留下：判据输出原文 + 对比基线（谁在跑、几个 pid）。

- [x] **P0 · 可观测（不改行为）**
  `host.heartbeat` 加 `phase`；`board.state` 增 `Hosts[]/Frontends[]`；导出门禁。
  判据：`board.state` 能回答"哪个会话由哪个 pid 承载、处于什么阶段"。
  回滚：字段全 `omitempty`，老读侧零影响。

  **已落地的锚点**：
  - `contract/hub/board.go`：`HostPhase*` 四态词表 + `IsKnownHostPhase`（封闭词表）；
    `HostEntry{SessionID,PID,Role,Phase,StartedAt,LeaseEpoch}`、
    `FrontendEntry{ObserverID,DriverID,Kind,PID,BuildID,AttachedAt,SessionIDs,Cursors}`
    （全字段 `omitempty`）。
  - `application/hub/server/presence.go`（新增）：两张登记表 + `Hosts()/Frontends()` 只读快照。
    登记点：`host.register`（lease→pid/epoch/started_at）、`host.heartbeat`（phase）、
    `host.drained`（→drained）、`observer.register`（pid/build_id）、`observer.ack`
    （**钳制后**游标）、注销/推送循环退场/连接断开（摘行）。
  - `boot/sessiond_host.go`：`heartbeat()` 多一格 `phase`（`currentPhase()`：stopped→drained、
    draining→draining、有在途回合或 busy 理由→busy、否则 idle）；`drainLocked` 停心跳
    之前先报一帧 `draining`——否则板上永远看不到"正在收尾"这个中间态。
  - `driver/hubclient`：`Options.BuildID` + `buildID()`（`<kind>@<version>+proto<N>`），
    `observer.register` 带 `pid`（`os.Getpid()`）与 `build_id`。
  - `test/driver_imports_test.go`：`TestResidencyFilesStayOutOfOwnerLayers`（文件级，
    `boot/residency.go`、`boot/driver_ports.go` 不得 import application/backend/store）
    + `TestSupervisorPackageStaysOutOfOwnerLayers`（`infra/supervisor` 传递闭包）。

  **判据原文**（Windows PowerShell 5.x，`$env:GOWORK='off'`）：

  ```text
  > go test ./application/hub/server/ -run 'Presence|BoardStateAnswers|HostPhases' -count=1
  ok  	github.com/RedHuang-0622/seelex/application/hub/server
  exit=0

  > go test ./test/ -run 'TestResidencyFiles|TestSupervisorPackage' -count=1 -v
  --- PASS: TestResidencyFilesStayOutOfOwnerLayers
  --- PASS: TestSupervisorPackageStaysOutOfOwnerLayers
  exit=0
  ```

  用例逐条对上判据：`hosts[].pid / lease_epoch / started_at`（谁承载）、
  `hosts[].phase`（busy/draining/drained 的观测）、`frontends[].pid/build_id/cursors`
  （谁在线、各自 ack 到几）；`TestBoardStatePresenceFieldsAreOptional` 钉住
  "空板上回执里不出现这两个键"的回滚承诺。

  **与本文原先写的差一处（已按代码改）**：§8.5 伪代码写 `observer.register` 的
  `session_ids` 是顶层字段，但板侧 `observerRegisterParams` 读的是 `filter.session_ids`
  （`application/hub/server/push.go`），而 `driver/hubclient` 一直发的是顶层
  `session_ids` —— 于是驱动侧按会话过滤**从未生效**，`frontends[].session_ids` 目前
  只能是空。本阶段不动它（P0 的承诺是不改行为），登记为遗留风险 R-1（见 §6）。

- [~] **P1 · 会话脱离前端（行为改，最大一步）** —— **部分收口**
  `DialDriver` + `DriverPorts` + `Supervisor.Ensure`；GUI 先以 `-topology=split` 跑通"前端是驱动"。
  判据：R1 — kill 掉 `seelex_gui.exe`，会话 pid 不变；重开 GUI 直接 resume 到同一回合。
  回滚：`-topology=mono` 保留一版（P3 才删）。

  **已落地**：
  - `boot/tui_dial.go`：`DialDriver(ctx, DriverDialOptions)` 成为**唯一**拨号点，
    `DialTUIHub`/`TUIHubDialOptions` 保留为薄包装（同一函数，不是第二条路径）。
  - `boot/driver_ports.go`（新增）：形态无关的 `DriverPorts`（Catalog/Reads/Answers/
    Turns/Observations/Subagents + `Complete()`），`DriverPortsFromClient` 是唯一的
    折端口入口；`TUIHubPortsFromClient` 只剩一层字段搬运。
  - `boot/residency.go`（新增）：`Supervisor` 的 `EnsureHub`（发现 → hello 探测 →
    拉起；锁占用但探不通就 `ErrHubContended`，**不硬起第二个**）、`EnsureHost`
    （拉 `--role=session` 的 sessiond 并等它出现在 `board.state.hosts[]`）、
    `ShutdownCascade(ctx, mode, timeout)`（host → hub，每步有界，超时才 kill 且留痕）。
  - `-topology=mono|split`（`internal/startup/flags.go` + `boot/app.go` 装配前校验）；
    `split` 目前**显式拒绝**并点名缺什么（`splitNotWired`）——不静默按 mono 跑。
  - `test/residency_lifecycle_test.go`（新增，进程级）：真起 hub + sessiond +
    一个驱动连接。

  **判据原文**：

  ```text
  > $env:SEELEX_PROCESS_TEST=1; go test ./test/ -run TestResidencyLifecycle -count=1 -v
  采样 ①（split 起）：hub pid=25048，会话宿主 pid=18452
  [hub] host.register ok: session=s-residency-lifecycle epoch=1 pid=18452 takeover=false
  采样 ②（kill 前端 after Close）：驱动连接已断
  采样 ② 复核：会话 pid 仍为 18452，hub pid 仍为 25048
  采样 ③（级联收尾后）：hub pid=25048 与会话宿主 pid=18452 都已消失
  --- PASS: TestResidencyLifecycleSessionSurvivesDriverDeath (16.94s)
  ok  	github.com/RedHuang-0622/seelex/test
  ```

  这条用例钉住的是**不变量本身**：驱动（前端）断开后承载会话的 sessiond
  **pid 不变**、板上承载行仍是同一 pid（重开前端 = resume 同一任宿主），
  hub 也不因前端断连而退出。

  **未收口的一块（必须如实说）**：`seelex_gui.exe` 本体仍是 mono —— `gui/bridge.go`
  与 `boot.StartFrontend` 仍直接持有 `application.Service`/`runtime`，所以**杀掉 GUI
  进程仍会带走它自己的会话**。R1/R2 的"GUI 版本"因此**未通过**；上面那条用例证明的
  是同一不变量在**驱动形态**下成立。缺的只有一件事：把各前端方法体从
  `application.Service` 换成 `DriverPorts`（`-topology=split` 会在装配前显式拒绝，
  而不是假装切了形态）。P3 的三处删除（`SEELEX_TUI_HUB`、`tuiLocalDependencies`、
  `-topology=mono`）因此**不具备前置条件**，本轮未做。

- [x] **P2 · 真退出级联**
  `board.shutdown` + `Supervisor.ShutdownCascade` + 托盘"退出"改入口；无托盘时窗口内退出按钮。
  判据：R3/R4/R6 —— 托盘退出后 3 类 pid 全消失；宿主不响应时 8s 兜底并留痕。

  **已落地的锚点**：
  - `contract/hub/methods.go`：`MethodBoardShutdown = "board.shutdown"`（进
    `DriverToBoardMethods`）；`version.go` `ProtoVersion 6 → 7`（版本史写清"为什么必须是
    新方法而不是复用 host.drain"）；`shutdown.go`[新增] 定死帧形状与 `Normalized()`
    （词表外 mode 显式失败）；`hub_test.go` 方法计数 **43 → 44**、`read_test.go` 的
    上一档断言 **5 → 6**、被拒样本换成 `board.shutdown`。**13 个错误码零改动**。
  - `application/hub/server/board_shutdown.go`[新增]：`handleBoardShutdown`（幂等、
    回执不等收尾、逐宿主下发只走 `DrainHost`/`KillHost` → `sendHostFrame`）、
    `awaitDrained`（50ms tick，到点 `host.kill` + 板级事件 `shutdown.killed` +
    `ShutdownKills` 记录）、`signalDrainedAll`（`--exit-when-drained` 等它）。
    `turn.on` 在收尾中回 `CAPABILITY_MISSING` + remedy（§6 K5）。
  - `driver/port/port.go`：`Residency` 端口 + `ShutdownRequest/Receipt/Mode`；
    `driver/hubclient`：`Shutdown` 实现与编译期断言（`Close` 仍只断连接）。
  - `gui/shutdown.go`：`BeforeClose` **恒隐藏**（不再看 `TrayActive()`）；`QuitFromTray`
    第一步 `shutdownCascade()`（只发一次），失败不阻断但留痕；`windowPort.TrayActive()`
    注释改为"只用于状态文案与自检"；新增 `trayStatusSessionHosted` 文案。
  - `gui/tray.go` / `gui/run_wails.go` / `gui/bridge.go`：托盘"退出"仍只有一个实现；
    `attachResidency(deps.Residency)`；`Bridge.SetQuitHandler` + `Bridge.QuitSeelex`
    给**无托盘形态**的窗口内退出按钮（走同一个 `trayMenu.Quit`）；二次启动唤回在
    `closer.Quitting()` 时明确拒绝并说明"正在退出"。
  - `boot/frontend_gui.go`：`guiResidency()` 拨号接 `port.Residency`，接不上则 nil
    并在 stderr 说明"本次退出只断连接"（mono 回滚口径）。
  - `infra/hub/main.go`：`--exit-when-drained`；`boot.HubOptions.ExitWhenDrained`；
    `HubApp.Serve()` 在 `Drained()` 关闭后自行收尾返回。
  - `boot/residency.go`：`ShutdownCascade` 改走 `board.shutdown`（板逐宿主收），
    `EnsureHub` 起板时带 `--exit-when-drained`。

  **判据原文**：

  ```text
  > go test ./application/hub/server/ -run 'BoardShutdown|TurnOnDuringDraining' -count=1
  ok  	github.com/RedHuang-0622/seelex/application/hub/server

  > go test ./gui/ -count=1
  ok  	github.com/RedHuang-0622/seelex/gui

  > $env:SEELEX_PROCESS_TEST=1; go test ./test/ -run BoardShutdown -count=1 -v
  采样 ①（级联前）：hub pid=22536，会话宿主 pid=24752
  [hub] board.shutdown：mode=drain timeout=8000ms 在册宿主=[s-board-shutdown]
  采样 ②（board.shutdown 回执）：accepted=true hosts=[s-board-shutdown] mode=drain
  [hub] host.drained: session=s-board-shutdown epoch=1 acked_seq=0
  [hub] board.shutdown：全部宿主已收尾（1 个）
  收尾完成：在册宿主清零，板退出（--exit-when-drained）
  采样 ③：会话宿主 pid=24752 已退出
  采样 ④：hub pid=22536 已自退（--exit-when-drained）
  --- PASS: TestBoardShutdownProcessDrainsHostAndExitsHub (60.38s)
  ```

  R3/R4/R6 各自的落点：`TestCloseNeverCascades`（关窗不级联）、
  `TestTrayQuitCascadesBeforeLocalQuit`（先级联再本地收尾，且 drain/8s）、
  `TestTrayQuitCascadesOnlyOnce`（连点只发一次）、`TestTrayQuitSurvivesResidencyFailure`
  （失败留痕）、`TestBridgeQuitSeelexUsesTrayEntry`（无托盘走同一入口）、
  `TestBoardShutdownKillsUnresponsiveHostAndLeavesTrace`（超时强杀 + 记录写明兜底）。

  **未收口的一格（如实说）**：`gui/frontend/dist/*` 里**没有**加上那个"退出 Seelex"
  按钮的可见控件 —— 本轮不许改 `dist/` 资源（其中三个文件是用户未提交的改动）。
  接口这一侧已经齐了：`Bridge.QuitSeelex` 存在、有判据、走同一入口，缺的只是前端
  一次 `QuitSeelex()` 的绑定与样式。

- [~] **P3 · 收口与模块化更新** —— **部分收口**
  删 `SEELEX_TUI_HUB`、`tuiLocalDependencies`、`-topology=mono`；`hello` 回执补 `build_id`，supervisor 启动做兼容矩阵校验（不兼容显式拒绝）。
  判据：混跑不同 build 被拒且提示"该升哪个产物"。

  **已落地**：
  - `hello` 回执补 `build_id`（`application/hub/server` 的 `helloResult.BuildID` ←
    `Options.BuildID`，由 `boot/hub.go` 装配成 `seelex-hub@<version>+proto<N>`）。
    判据：`TestHelloCarriesBuildID`。
  - **兼容矩阵**（`boot/residency.go` 的 `checkHubCompat`，唯一一处）：板的 proto 与本进程
    逐字相等才放行；板更旧 → 错误里写 **升 seelex-hub**；板更新 → 写 **升本进程产物**；
    板没报版本 → 当成不兼容并点名 `seelex-hub`。输入是 `boot/hostsock.go` 的
    `hostHelloInfo`（握手回执的 proto + build_id 两格）。判据：
    `TestCheckHubCompatNamesTheArtifactToUpgrade`（四种情形逐条断言错误里出现产物名）。
  - `scripts/build-dev.sh`：新增 `launcher` 产物组（`seelex.exe`，无 gui 标签，**不带**
    `-H windowsgui`：它要把读数与错误打到控制台），`all = launcher tui hub sessiond gui`；
    `.new.<pid>` + 原子 mv + 失败回滚的语义**一字未改**。
  - `scripts/version-surface-check.sh`：产物清单四 → **五**（多 `seelex`），逐字比对与
    退出码语义不变。

  **判据原文**：

  ```text
  > bash scripts/build-dev.sh all
  [build-dev] seelex -> dist/bin/seelex.exe
  [build-dev] seelex_tui -> dist/bin/seelex_tui.exe
  [build-dev] seelex-hub -> dist/bin/seelex-hub.exe
  [build-dev] seelex-sessiond -> dist/bin/seelex-sessiond.exe
  [build-dev] seelex_gui -> dist/bin/seelex_gui.exe
  [build-dev] done: seelex seelex_tui seelex-hub seelex-sessiond seelex_gui -> dist/bin/
  exit=0

  > bash scripts/version-surface-check.sh
  [version-surface] 一致（五个产物逐字相同）：
    seelex:          dev / proto v7
    seelex_tui:      dev / proto v7
    seelex_gui:      dev / proto v7
    seelex-hub:      dev / proto v7
    seelex-sessiond: dev / proto v7
  exit=0

  > go test ./boot/ -run 'TestParseTopology|TestCheckHubCompat|TestDriverPorts' -count=1 -v
  --- PASS: TestParseTopologyDefaultsToMono
  --- PASS: TestCheckHubCompatNamesTheArtifactToUpgrade
  --- PASS: TestDriverPortsReportsMissingOwners
  ```

  ⚠ 环境事实（决定命令怎么写）：本机 PATH 上的 `bash` 是 **WSL 桩**（未安装发行版，
  直接调用报 `wsl: 无法...`）。`scripts/*.sh` 必须走 **Git Bash**
  （`G:\Tools\Git\Git\bin\bash.exe`）——`.githooks/post-commit` 用的也是它。

  **未收口的三处（都依赖 P1 的前端驱动迁移，本轮不具备前置条件）**：
  1. `SEELEX_TUI_HUB` 与 `tuiLocalDependencies` **仍在**：TUI 已能走驱动形态
     （`TUIDriverModel`），但启动壳还没有"先 EnsureHub + EnsureHost 再起 TUI"这条路径；
     现在删掉开关，会让"没有板子时 TUI 整块不可用"变成默认。删它的前提是编排入口接线。
  2. `-topology=mono` **仍保留**：`split` 显式拒绝（`splitNotWired`），mono 是唯一可跑形态，
     也就是唯一回滚点。删它等于删回滚点——违反本轮"每阶段可回滚"。
  3. `seelex.exe` 还**不是** supervisor 入口：它与 TUI 同一份主程序（产物独立、行为相同）。
     真正"起 hub + host + 前端"的编排要等 `main.go` 改写。

- [ ] **P3 之后（本轮范围外）** —— **已独立成施工图：`board-migration-plan.md`**

  搬迁判据、逐端口判定与分批**只在施工图里写**（避免两处口径漂移），这里只留三条不可协商的边界：

  1. **搬不搬**：由"假想手机端 + 上级 dot 必须能做什么"判定——35 个端口里 28 个过界
     （6 个受限：凭据永不出主机）、**4 个永不过界**（`Completion`/`Submitter`/`Prompts`/`PerfReader`）。
  2. **怎么切**：按**领域 unit**——`accountunit` / `sessionunit` / `policyunit` / `conversationunit` / …，
     `boardunit` **只持有各 unit + 方法路由 + 在册/租约/收尾，不含任何领域判据**。
     号池管理与会话管理**不得**在缺少自身领域模型封装的情况下撞进同一个 unit。
  3. **失败了怎么办**：**关键模块**（板连接/兼容矩阵/承载/store/核心驱动端口）必须返回错误并
     明确表示**不能运行**（点名缺什么、该升哪个产物）；**边缘模块**（补全/档位写/队列/工具记录/
     媒体/日程/子代理面板）**兜底顶着并上报原因**，该面板退场、其余照常。
     注：同一 unit 内可混合（如 `policyunit` 读关键、写边缘），此时必须分别暴露接口，不得用
     一个"全有或全无"的窄接口把两者焊死。

  分批（每批一个 unit 端到端，DoD 见施工图 §5）：B1 `boardunit` 分级契约 + `server/` 收窄为纯
  transport（**零协议方法**）→ B2 `sessionunit`（首升 v8）→ B3 `policyunit` + `accountunit` →
  B4 `conversationunit` + `workspaceunit` → B5 其余读面 unit → B6 收口（`split` 转缺省、
  删三处开关 = 本表上方 P3 的删除项）。

  另含（同属 P3 之后）：`main.go` 变 supervisor 入口；`gui/frontend/dist` 的"退出 Seelex"可见
  按钮；`--idle-exit`；`infra/supervisor/**` 独立包（import 门禁已就位，落地即被覆盖）。

---

## 6. 风险与已否方案

| # | 风险 | 处理 |
|---|---|---|
| K1 | 托盘起不来 → 关窗固定 Hide 会"把程序藏死" | 必须同时有：二次启动唤回（已有）+ 窗口内"退出"按钮；且 R6 用例化 |
| K2 | WebView 常驻内存（关窗只是 Hide） | 可选项：关窗销毁窗口、托盘"显示"重建（当前不做，标注为已知成本） |
| K3 | 单实例锁在 GUI 进程上，与 supervisor 职责重叠 | 锁语义保留在 GUI（防止两个窗口抢 store）；supervisor 只用 hub 的锁 |
| K4 | 前端崩溃 → 会话继续，但人看不到 | 托盘/下次启动提示"上次有会话在后台运行"（`session.list` 里 `running` 即证据） |
| K5 | 级联期间新命令进来 | `board.shutdown` 后板进入 draining：`turn.on` 回 `CAPABILITY_MISSING` + remedy"正在退出" |
| R-1 | 驱动侧按会话过滤从未生效：`hubclient` 发顶层 `session_ids`，板子读 `filter.session_ids`（P0 盘点发现） | 表现为"订阅了某个会话却收到全部会话的推送"（多推无害但费带宽），且 `board.state.frontends[].session_ids` 恒空。修法是把客户端改成发 `filter` 块；属独立小项，改前先确认没有读侧依赖"不过滤"的现有行为 |

**已否方案**：让前端自己 kill 宿主（前端不是 owner，且做不到跨安装）；让 hub 监听前端存活来决定是否退（违反"板是网关不是引擎"，且前端崩溃会误杀会话）；用 `host.drain` 冒充板级退出（只能逐宿主、且需要板自己先知道全集）。

---

## 7. 附：事件表（谁触发 → 谁处理 → 落到哪）

| 事件 | 触发 | 处理 | 落点/证据 |
|---|---|---|---|
| 关窗（叉） | 用户 | `OnBeforeClose` → Hide | 无收尾、无状态变更 |
| 托盘"显示" | 用户 | `window.Show` | — |
| 托盘"退出" | 用户 | `Residency.Shutdown(drain)` → `runtime.Quit` | 板推送 `host.drained` 逐条 |
| 前端崩溃/被杀 | OS | 板摘订阅；会话不受影响 | `observer.unregister`（尽力）+ 心跳 |
| 宿主崩溃 | OS | 板按 lease/epoch 判失效；记录由 `store/workunit` 保有 | `host.heartbeat` 超时 |
| 宿主 drain 完成 | 宿主 | 板移除在册；无宿主 + `--exit-when-drained` → 板退 | `host.drained` |
| 级联超时 | 板 | `host.kill` | 记录 `Status=failed` + 兜底原因 |

---

## 8. 关键路径伪代码

> 只写形状与顺序，不写实现细节。**凡是本文没写的分支，以"显式失败"为准，不许静默降级。**

### 8.1 supervisor（`boot/residency.go`，新增）

```go
type Topology string // "split" | "mono"

type Supervisor struct {
    opts     SupervisorOptions // StateDir, StorePath, Frontend, Tray, Mode, Out, Err
    hub      *hubHandle        // owned=false 表示复用了别人已经起着的板
    hosts    []*hostHandle
    frontend *exec.Cmd
    cascade  chan struct{}     // 托盘"退出"关这个
}

func (s *Supervisor) Run(ctx context.Context) error {
    if err := s.EnsureHub(ctx); err != nil {          // 失败=显式返回，不猜
        return err
    }
    if s.opts.Mode == TopologySplit {
        if err := s.EnsureHost(ctx, s.opts.SessionID); err != nil {
            return err                            // 起不来就说原因，不退回 mono
        }
    }
    if err := s.spawnFrontend(ctx); err != nil {
        return err
    }
    select {
    case <-s.cascade:                 // 唯一真退出口
    case <-ctx.Done():                // Ctrl-C / 关终端：只当"驱动离开"
        return nil                    // 会话留给宿主，进程自己收摊
    }
    return s.ShutdownCascade(context.WithoutCancel(ctx), ModeDrain, 8*time.Second)
}

// EnsureHub：单实例 → 发现 → 探测，三步都要有界。
func (s *Supervisor) EnsureHub(ctx context.Context) error {
    if ep, err := boot.ReadHubEndpoint(s.opts.StateDir); err == nil && ep.Validate() == nil {
        if probeHello(ctx, ep.Pipe, 2*time.Second) { // hello 往返成功 = 复用
            s.hub = &hubHandle{owned: false, pipe: ep.Pipe}
            return nil
        }
    }
    if lockHeld(s.opts.StateDir) {                 // 等价于 hub 的 exitContended=4
        return ErrHubContended                     // 有板但探不通 → 报出来，不硬起第二个
    }
    s.hub = &hubHandle{owned: true, cmd: exec.Command(hubBin(),
        "--state-dir="+s.opts.StateDir,
        "--store-path="+s.opts.StorePath,
        "--exit-when-drained")}
    if err := s.hub.cmd.Start(); err != nil {
        return fmt.Errorf("起板失败: %w", err)
    }
    return waitEndpoint(ctx, s.opts.StateDir, 10*time.Second) // 等发现文件，不等"注册"
}

// EnsureHost：让板拉，还是自己拉，二者只能选一（写死在选项里，不运行时猜）。
func (s *Supervisor) EnsureHost(ctx context.Context, sessionID string) error {
    if s.opts.HostSpawnedByHub {
        return waitHostRegistered(ctx, s.hub.pipe, sessionID, 10*time.Second)
    }
    launcher, err := boot.NewSessiondLauncher(boot.SessiondLauncherOptions{
        StorePath: s.opts.StorePath, StateDir: s.opts.StateDir, PipePath: s.hub.pipe,
    })
    if err != nil {
        return err                                  // 探测不到 sessiond 二进制：显式失败
    }
    if err := launcher.Launch(ctx, apphub.LaunchRequest{SessionID: sessionID}); err != nil {
        return err
    }
    return waitHostRegistered(ctx, s.hub.pipe, sessionID, 10*time.Second)
}

// ShutdownCascade：顺序固定，每步都有界；超时才 kill。
func (s *Supervisor) ShutdownCascade(ctx context.Context, mode Mode, timeout time.Duration) error {
    var firstErr error
    if client := s.frontendClient(); client != nil {
        if _, err := client.Shutdown(ctx, port.ShutdownRequest{Mode: mode, Timeout: timeout}); err != nil {
            firstErr = err                          // 驱动发不出级联 → 仍要继续收宿主
        }
        _ = client.Close()                          // 只断连接，不级联
    }
    if s.frontend != nil {
        _ = s.frontend.Wait()                       // 前端先退干净
    }
    if s.hub != nil && s.hub.owned {
        waitProcessExit(s.hub.cmd, timeout)         // 板自退（--exit-when-drained）
    }
    return firstErr
}
```

### 8.2 板侧：`board.shutdown` 处理器（`application/hub/server/`）

```go
// 归属解析只走一处：hostlink.go 的 sendHostFrame（不许自建 session→进程映射）
func (s *Server) handleBoardShutdown(params json.RawMessage) (any, *hubError) {
    req, err := decodeShutdownParams(params)        // mode ∈ {drain,force}; timeout_ms 缺省 8000
    if err != nil {
        return nil, NewBadFrameError(err)           // 复用既有码，不新增 ErrorCode
    }
    s.state.mu.Lock()
    if s.state.draining {                           // 幂等：第二次直接回 accepted
        hosts := s.state.liveHostIDs()
        s.state.mu.Unlock()
        return shutdownResult{Accepted: true, Hosts: hosts, Mode: req.Mode}, nil
    }
    s.state.draining = true
    hosts := s.state.liveHostIDs()
    s.state.mu.Unlock()

    for _, id := range hosts {
        method := contracthub.MethodHostDrain
        if req.Mode == ShutdownForce {
            method = contracthub.MethodHostKill
        }
        _ = s.sendHostFrame(id, method, encodeShutdownParams(req.TimeoutMS))
    }
    go s.awaitDrained(hosts, req.TimeoutMS)         // 异步：回执不等收尾
    return shutdownResult{Accepted: true, Hosts: hosts, Mode: req.Mode}, nil
}

func (s *Server) awaitDrained(hosts []string, timeoutMS int) {
    deadline := time.After(time.Duration(timeoutMS) * time.Millisecond)
    tick := time.NewTicker(50 * time.Millisecond)
    defer tick.Stop()
    for {
        select {
        case <-deadline:
            for _, id := range s.state.liveHostIDs() {   // 还没 drained 的
                _ = s.sendHostFrame(id, contracthub.MethodHostKill, nil)
                s.emitBoardEvent("shutdown.killed", map[string]any{"session_id": id}) // 留痕
            }
            return
        case <-tick.C:
            if len(s.state.liveHostIDs()) == 0 {
                s.state.emitDrainedAll()                  // 触发 --exit-when-drained
                return
            }
        }
    }
}
```

### 8.3 驱动侧：`Residency` 端口（`driver/port/port.go` + `driver/hubclient/`）

```go
// driver/port
type ShutdownMode string // "drain" | "force"
type ShutdownRequest struct { Mode ShutdownMode; Timeout time.Duration }
type ShutdownReceipt struct { Accepted bool; Hosts []string; Mode ShutdownMode }

type Residency interface {
    Shutdown(ctx context.Context, req ShutdownRequest) (ShutdownReceipt, error)
}

// driver/hubclient
func (c *Client) Shutdown(ctx context.Context, req port.ShutdownRequest) (port.ShutdownReceipt, error) {
    var out struct {
        Accepted bool     `json:"accepted"`
        Hosts    []string `json:"hosts"`
        Mode     string   `json:"mode"`
    }
    if err := c.call(ctx, contracthub.MethodBoardShutdown, map[string]any{
        "mode": string(req.Mode), "timeout_ms": int(req.Timeout / time.Millisecond),
    }, &out); err != nil {
        return port.ShutdownReceipt{}, err
    }
    return port.ShutdownReceipt{Accepted: out.Accepted, Hosts: out.Hosts, Mode: port.ShutdownMode(out.Mode)}, nil
}

// Close 保持现状：注销观察者 + 断连接，**绝不**级联（级联归板与 supervisor）
func (c *Client) Close() error { /* 不变 */ }
```

### 8.4 GUI：关窗恒隐藏、托盘退出才级联（`gui/run_wails.go` / `gui/tray.go`）

```go
// 注意 Wails v2 语义：返回 true = 阻止关闭。所以"隐藏"就是返回 true。
OnBeforeClose: func(context.Context) bool {
    closer.HideOnly()   // 不看 TrayActive()：拆分后会话不在本进程，关窗一律只藏
    return true
},

// gui/tray.go
func (menu *trayMenu) Quit() {
    if menu == nil || menu.closer == nil { return }
    if menu.residency != nil {                                  // 驱动在 → 走级联
        _, _ = menu.residency.Shutdown(context.Background(), port.ShutdownRequest{
            Mode: port.ShutdownDrain, Timeout: 8 * time.Second,
        })
    }
    menu.closer.QuitFromTray()                                  // 收尾后 runtime.Quit
}
```

无托盘时的兜底（R6）：`windowPort.TrayActive() == false` → 窗口内"退出 Seelex"按钮调**同一个** `trayMenu.Quit`，且
`SingleInstanceLock.OnSecondInstanceLaunch` 负责把藏起来的窗口叫回来；两者都必须有用例。

### 8.5 承载可观测：心跳带 phase + 板侧登记表（P0）

```go
// boot/sessiond_host.go（只加一格载荷，不加方法名）
func (h *SessiondHost) ReportHeartbeat(phase string) error {
    return h.emit(contracthub.MethodHostHeartbeat, map[string]any{
        "upid": h.upid, "pid": os.Getpid(),
        "phase": phase, // "idle" | "busy" | "draining" | "drained"
    })
}

// application/hub/server/lru_rpc.go handleHostHeartbeat → registry.upsert(HostEntry{...})

// observer.register 载荷只加两格（前端实例身份）：
//   { "pid": 1234, "build_id": "seelex_gui@dev+proto7" }
// observer.ack → registry.frontends[observerID].Cursors = cursors   ← 一致性读面
// board.state → { ..., "hosts": []HostEntry, "frontends": []FrontendEntry }
type FrontendEntry struct {
    ObserverID string            `json:"observer_id"`
    DriverID   string            `json:"driver_id"`
    Kind       string            `json:"kind"`        // gui|tui|headless
    PID        int               `json:"pid"`
    BuildID    string            `json:"build_id"`
    AttachedAt time.Time         `json:"attached_at"`
    SessionIDs []string          `json:"session_ids,omitempty"`
    Cursors    map[string]uint64 `json:"cursors,omitempty"` // session_id → 已 ack 的 seq
}
```

### 8.6 级联时序（含超时）

```
t0  trayMenu.Quit
    → hubclient.Shutdown(drain, 8s)          (driver→board, 一条 RPC)
t0+ε 板回执 {accepted, hosts[...]}           回执不等待收尾
    板逐宿主 sendHostFrame(host.drain)
t0+δ 宿主：拒新活 → 等在跑回合到 idle → 落终态记录 → host.drained
t1  板：在册清零 → --exit-when-drained → 板退 0
t1+ε supervisor：前端 Wait 返回 → 板 Wait 返回 → 进程退出 0
--- 超时分支 ---
t0+8s 仍有宿主未 drained → 板对剩余发 host.kill；记录 Status=failed + "被兜底杀掉"
t0+8s+ε 板退 0；supervisor 回报"兜底杀过 N 个宿主"
```

---

## 9. 一次性执行提示词

见同目录 `PROMPT.md`（把该文件全文作为下一轮会话的**首条输入**即可一次性做完全部内容）。
`PROMPT.md` 与本文冲突时：**以本文 §0–§8 为准**，`PROMPT.md` 只做任务化改写。

