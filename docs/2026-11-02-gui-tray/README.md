# wi-p4-gui-tray —— GUI 托盘 + 单实例锁 + 关窗语义（2026-11-02）

> 实施规格：`docs/arch/session-split-implementation-spec.md` §4 P4 / D23。
> 本文件是**交付说明与验收手册**：哪些判据已经被机器钉死（测试/构建），
> 哪些必须在有窗口的机器上由人点一次（托盘图标、右键菜单）。

## 0. 三句话

1. **关窗 ≠ 退服，也不等于"跑完就退"**：托盘在的时候，关窗只是把窗口藏起来——
   有活会话也一样，不拒新活、不启动收尾；只有托盘 `退出` 才走真退出，而且退出前
   仍然执行同一段收尾（拒新活 → 等 idle → 超时才取消全部运行中会话 → 2s drain）。
2. **单实例**：第二个进程被 Wails 的命名互斥体挡住后自行 `os.Exit(0)`，
   首实例收到回调只做一件事——把窗口叫回前台（桌面第二层同步逻辑由此消失：
   两个窗口抢同一份 store / 管道的前提被去掉了）。
3. **顺带补上 P3 的缺口**：空闲收敛原来只在"决策点"（驱动开口 / 宿主注册）触发，
   零请求期间永不收敛。现在多了**定时触发面**（`DefaultSweepInterval = 30s`），
   判据一字未改（仍然只有 `LastActiveAt + Busy + Limits`，定时器不写
   `LastActiveAt`，轮询照旧不算活动）。

## 1. 落点（文件与锚点）

| 关注点 | 位置 | 说明 |
|---|---|---|
| 关窗语义 / 收尾 / 真退出口 | `gui/shutdown.go` | `windowPort`（Hide/Show/TrayActive/SetStatus）、`BeforeClose`、`drain`、`QuitFromTray`、`completeClose` |
| 托盘菜单语义（可单测） | `gui/tray.go` | `trayPort`、`trayMenu{Show,Quit,Status}` —— 只有两个动作 |
| 托盘真身（`energye/systray`，独立 goroutine） | `gui/tray_systray.go`（`//go:build gui`） | 左键单击图标=显示窗口；菜单：显示窗口 / 状态行（禁用态）/ 退出 |
| Wails 接线 | `gui/run_wails.go` | `StartHidden`、`SingleInstanceLock{UniqueId, OnSecondInstanceLaunch}`、`wailsWindow`、`OnShutdown → tray.Stop()` |
| `--tray` 参数 | `internal/startup/flags.go`（`Tray`）、`boot/frontend.go`、`boot/frontend_gui.go` | 组合根把 `-tray` 传给 `gui.Options.StartHidden` |
| 空闲收敛定时器 | `application/hub/server/sweep_timer.go` + `server.go`（`Options.SweepInterval`、`Serve` 起循环、`Close` 先停） | `SweepInterval`：0 = 30s，**<0 = 关闭**（测试自己驱动） |
| 判据 | `gui/tray_test.go`、`application/hub/server/sweep_timer_test.go` | 见下 |

## 2. 语义细节（为什么这么做）

- **无活会话关窗不调 `BeginGracefulShutdown`**：隐藏的窗口还能从托盘唤回来，
  把它永久拒成只读等于"藏起来的那扇窗变成只读窗"。拒新活只在真正开始收尾
  （有活会话的关窗 / 托盘退出）时发生，且**只发一次**（`closeCoordinator.begun`）。
- **有活会话关窗 = 只隐藏**：点 X 的意思是"收起来"，不是"等这一轮跑完就退出"；
  而且窗口已经藏了，用户看不见"正在收尾"，会以为它还常驻。所以关窗路径
  **不调** `BeginGracefulShutdown`、**不起** `finishWhenIdle`——收尾只发生在托盘
  `退出`。窗口藏起来以后"还在干活"这件事由托盘状态行说：
  `N 个回合在跑（点击显示窗口看进度）`，N 来自会话目录的 running 行数
  （`countRunningSessions`；`TurnControl` 只给布尔 `AnyChatRunning`，给不出"几个"）。
- **"关窗即退出"不做成默认**：如果产品以后要它，那应该是托盘菜单里另加一个显式
  项（比如"关掉窗口并退出"），而不是把"几秒钟后自己消失"挂到 X 上。
- **托盘没起来就不吃这个语义**：`windowPort.TrayActive()==false` 时关窗回到
  旧行为（关窗即退出）。否则"窗口藏了、托盘又没有"= 进程叫不出来。
  这也是不 `os.Exit`、不 `runtime.Quit` 起步的原因：先把逃生门确认存在。
- **确认不是模态框**：`OnBeforeClose` 里弹原生确认框会阻塞 Wails 主线程
  （模态 + 消息循环 = 死锁风险），所以"有活会话时的确认"落在**托盘可见状态**
  上，并且**不硬杀**——用户在收尾期间随时能撤回（唤回窗口看会话）。
- **托盘图标用库自带字节**（`energye/systray/icon.Data`），不读安装目录的 `.ico`：
  读文件失败会让托盘起不来，而托盘起不来会把"关窗=隐藏"变成"关不掉也退不出"。
  品牌图标（`seelex.ico` 那套）属于另一条工作流，不在本项改。
- **单实例锁的作用域是"当前登录会话"**（Wails 用 `wails-app-<UniqueId>sim`
  命名互斥体 + 一个隐藏事件窗口），所以同机不同用户各一个 Seelex 不算冲突；
  `UniqueId` 必须跨启动稳定，改名等于放弃拦第二个实例。

## 3. 验收判据（6 条）与证据

| # | 判据 | 谁验 | 证据 |
|---|---|---|---|
| 1 | 二次启动被单实例锁拦住，第一个窗口被唤到前台 | **人**（要窗口） | 第二个进程退出码 `0`（Wails 内部 `os.Exit(0)`，见 `wails/v2 internal/frontend/desktop/windows/single_instance.go`），首实例 stderr 打印 `检测到第二次启动（单实例锁拦下），已把正在运行的窗口唤到前台`，窗口出现/还原 |
| 2 | `--tray` 不显窗口但有托盘图标；**无活会话关窗 → 进程仍存活、窗口可再次唤出** | 逻辑：机器；图标：人 | `TestTrayCloseHidesWindowWithoutQuitting`（隐藏 + 不退出 + 唤回 + 再关窗仍不退出）；实机：任务管理器里进程还在、托盘点击出窗 |
| 3 | 有活会话关窗 → **只隐藏**（进程存活、不触发收尾、托盘状态行 `N 个回合在跑`）；随后托盘 `退出` → 才走 `finishWhenIdle`（等 idle，超时才 `cancelActiveChats` + 2s drain），不硬杀 | 机器 | `TestTrayCloseWithRunningChatDoesNotBeginGracefulShutdown`（关窗后 `begin=0 wait=0`、`finishWhenIdle` 未启动、状态行 `N 个回合在跑`；托盘退出后才 `begin=1 wait=1`）、`TestTrayQuitWhileChatRunningStillWaits`、既有 `TestCloseCoordinatorCancelsStalledChatAndQuits`（超时路径 `cancelAll=1`） |
| 4 | 托盘"退出"才真退出，且退出前仍执行 `BeforeClose` 同款收尾 | 机器 + 人（点菜单） | `TestTrayQuitIsTheOnlyHardExit`、`TestTrayQuitWhileChatRunningStillWaits`（退出与关窗共用 `drain`）；实机：点 `退出` 后先 `正在退出…` 再进程消失 |
| 5 | 零请求场景下到点仍触发扫描；`LastActiveAt` 判据不变 | 机器 | `TestSweepTimerConvergesWithoutAnyRequest`（除 host.register 外零请求，`SweepTicks>0` 且 `Evictions()[0].Cause=idle_timeout`、`LastActiveAt` 仍是回填值、`IdleFor≥20m`）、`TestSweepTimerKeepsLastActiveAtUnderPolling`（5ms 一次 `session.list` 仍被淘汰）、`TestSweepTimerNegativeIntervalDisablesTicker` |
| 6 | `go build ./...` = 0；相关包 `-race` 绿 | 机器 | 见 §4 命令与输出 |

> 判据 1/2 的"窗口被唤到前台 / 托盘图标可见"这两件**只能在有窗口的机器上由人确认**。
> 本轮没有替用户重启 GUI（约束：不许代跑 GUI），所以这两条如实标为"待人验"。

## 4. 可复现命令

```powershell
# 构建（两种标签集都要过：TUI 形态不带 gui 标签，GUI 形态带）
go build ./...
go build -tags gui ./...

# 判据 3/4/5（不需要窗口）
go test -race -count=1 ./gui
go test -race -count=1 ./application/hub/server

# 判据 1/2 的实机操作（跑起来之后由人做）
go run -tags "gui,desktop,production" . -frontend gui -tray   # 只有托盘，没有窗口
# 1) 再开一个同样的进程：它立刻退出（退出码 0），首实例窗口出现
# 2) 关窗（托盘右键 → 显示窗口 → 点关闭）：进程仍在，托盘点击能再出窗
# 3) 跑一个会话再关窗：进程保持存活、不退出；托盘状态是 "N 个回合在跑（点击显示窗口看进度）"
# 4) 托盘右键 → 退出：状态先变 "正在退出…"，随后进程消失
```

hub 侧的定时收敛可以直接看日志：

```
[hub] 定时扫描：活宿主 1 个（判据仍为 LastActiveAt）
[hub] 淘汰：session=... cause=idle_timeout epoch=1 drained=true idle=20m0s
```

## 5. 已知取舍 / 未做

- **关窗不退出**（判据 3 的取舍）：关窗只隐藏，收尾只在托盘 `退出`。副作用是状态行
  停在关窗那一刻的读数，会话跑完不会自动刷新——要看最新就把窗口叫回来；真正的实时
  刷新要等托盘订阅视图事件（`wi-p6-tray2`）。
- **托盘图标是库自带图标**（见 §2）；换成品牌图标要等图标那批改动落地。
- **`StartHidden` 的窗口仍然是"创建但不显示"**：WebView 与 Bridge 活着，所以
  `--tray` 启动会照常装配引擎（P6 的"常驻 supervisor + 无 webview"是另一项）。
- **托盘不做 supervisor 客户端**（待拍板计数 / 运行会话数）：那是 `wi-p6-tray2`。
- **`SingleInstanceLock.UniqueId` 目前是常量 `seelex-gui`**：多安装（两个数据根）
  联调时需要按数据根派生，本项不做（避免把安装身份耦合进前端包）。
- **hub 定时器默认 30s**：它只决定"最晚多久发现空闲"，不影响判据；需要更快收敛
  的装配方传 `Options.SweepInterval`（测试即传 15ms）。
