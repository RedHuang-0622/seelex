# Codex 的常驻形态与托盘驻留（调研）＋ Seelex 改动方案

> 调研日期：2026-11-01
> 对象：OpenAI Codex（`openai/codex`，Rust，Apache-2.0；App Server 架构）＋ 桌面端常驻/托盘实践
> 取证方式：OpenAI 官方技术文《解锁 Codex 运行框架：我们如何构建 App Server》＋ 多篇基于 `codex app-server` 的一手协议参考与第三方集成文档＋本仓 vendor 内 Wails v2.13 源码
> 结论用途：为 `docs/arch/session-process-split.md`（会话宿主拆分）提供实现形态参考与前端改动方案

---

## 0. 三句话结论

1. **Codex 的常驻不靠"每会话一个进程"**：它靠**三件东西的组合**——① 常驻的 `app-server` 进程（长期进程，托管所有线程）② 会话（Thread）作为**落盘的可恢复状态**，客户端断了能重连重建时间线 ③ 客户端只是消费者（本地客户端把 app-server 作为**长连子进程**，Web 则在容器里起 app-server 走 HTTP+SSE）。**"关掉终端，任务还在"的底气是状态持久化，不是进程活着。**
2. **托盘和常驻是两件事，别混**：托盘只是**客户端 UI 的可见性开关**（窗口藏起来/叫回来），它不提供任何常驻能力。反过来说，**在 Seelex 今天"关窗 = 取消全部运行中会话"的结构上加托盘是假驻留**（`gui/shutdown.go` 的 `closeCoordinator`）。
3. **Seelex 做这件事比想象中便宜**：vendor 里的 **Wails v2.13 已经内建 `StartHidden`、`HideWindowOnClose`、`OnBeforeClose`、`SingleInstanceLock`**（外部文章说"v2 没有托盘所以做不到"是基于更早版本的判断）。真正缺的只有两样：**托盘图标库**（v2 确实没有）与**会话宿主进程**。

---

## 1. Codex 的常驻机制（一手拆解）

| 层 | 机制 | 对"常驻"的贡献 |
|---|---|---|
| **进程** | `codex app-server` 是**长期进程**：stdio 读取器 + 消息处理器 + 线程管理器 + 核心线程 | 进程在，运行时就在；客户端可有可无 |
| **会话** | `Thread` = 持久容器，可 `start/resume/fork/archive`；**事件历史持久化**，客户端重连能重建一致时间线 | 会话不死于进程：它死在磁盘上 |
| **并发单位** | 线程管理器**为每个 Thread 启动一个核心会话**（同一 app-server 进程内） | 会话级隔离，不是进程级隔离 |
| **协议** | JSON-RPC（JSONL over stdio）：`thread/*`、`turn/*`、`item/*`；**服务端可向客户端发起请求**（审批），暂停 turn 等答复 | 客户端是"可替换的前端"，不是宿主 |
| **部署** | ① 本地客户端（bundle 平台二进制，长连 stdio 子进程）② 合作伙伴只换 server 二进制（发版解耦）③ Codex Web（容器内起 app-server，浏览器 HTTP+SSE，stdio 在容器内隧道） | 同一运行时被多种前端复用 |
| **桌面进程发现** | Codex Desktop **自带 app-server** 并暴露本地 IPC：macOS/Linux `/tmp/codex-ipc/ipc-{uid}.sock`、Windows `\\.\pipe\codex-ipc`，可用 `CODEX_IPC_SOCKET` 覆盖 | 桌面 app 与 CLI/第三方**共享同一常驻运行时**；UI 关了也不影响运行时 |

**最重要的一条**：Codex 没有把"会话"和"进程"绑死。它的绑定是 **Thread ↔ 核心会话（goroutine/actor）**，进程是更外层的容器。所以它能做到"多线程共享一个进程"，也能做到"同一线程被多个客户端跟随"。

---

## 2. 托盘：事实、边界、通行做法

### 2.1 事实边界（不做推测）

- **Codex 桌面 app 是否支持"最小化到托盘"，官方文档没有写**。可确认的只有"它自带宽 IPC 服务端、可作为长期运行时的宿主"。**不要把托盘行为当成 Codex 的事实。**
- 托盘在各家桌面 agent 里的通行语义是三条：**关窗 → 隐藏不退出**、**托盘图标点击 → 显示窗口**、**托盘菜单 → 真正退出**。没有第三条就是流氓软件（用户没法关掉进程）。

### 2.2 Wails v2 的真实能力（本仓 vendor 实测）

| 能力 | Wails v2.13 是否内建 | 出处 |
|---|---|---|
| 关窗改成隐藏 | ✅ `HideWindowOnClose`／`OnBeforeClose` 返回 `true` | `vendor/.../options/options.go:46,64` |
| 启动即隐藏（自启动进托盘） | ✅ `StartHidden` | `options.go:45` |
| 单实例 + 二次启动回调 | ✅ `SingleInstanceLock{UniqueId, OnSecondInstanceLaunch}` | `options.go:87,190` |
| 显示/隐藏/退出 | ✅ `runtime.WindowShow` / `WindowHide` / `Quit` | `pkg/runtime/window.go:61,67`、`runtime.go:64` |
| **系统托盘图标** | ❌ **v2 没有**（v3 才有） | vendor 内无 systray 包；`go.mod` 无相关依赖 |

### 2.3 托盘的坑（外部实践一致）

- **systray 与 Wails 抢主线程**：直接把 `systray.Run` 串在 `wails.Run` 前会卡启动；必须在**独立 goroutine** 里跑（`go systray.Run(onReady, onExit)`）。
- **必须有真退出项**：只留"隐藏"没有"退出"，用户只能杀进程。
- **Windows**：通知区图标 16/32px、`.ico`；tooltip ≤ 127 UTF-16 字符；Explorer 重启后图标要能恢复（库一般已处理）。
- **macOS**：菜单栏模板图标（黑白透明），18–22px。
- **Linux**：StatusNotifierItem，GNOME 需扩展；要有降级方案。

---

## 3. Seelex 现状（前置条件）

| 事实 | 位置 | 含义 |
|---|---|---|
| 关窗 = 取消全部运行中会话 → 收尾 → quit | `gui/shutdown.go`（`closeCoordinator`、`cancelDrainTimeout = 2s`） | **不拆宿主，托盘驻留就是假的** |
| GUI 是唯一宿主：Bridge（65KB）同时持有会话用例与渲染 | `gui/bridge.go`、`gui/run_wails.go` | 客户端与宿主耦合 |
| `headless/` 不是独立宿主，而是"GUI 进程内的 127.0.0.1 控制面" | `headless/headless.go` 头注 | 常驻没有半成品可捡 |
| 执行面今天靠项目设置绑定（本地/SSH），会话继承 | 环境绑定注入（会话首次固定项目） | 执行面已近似"会话级"，只是没显式进快照 |

---

## 4. 改动方案（分两批，先能做的）

### 批次一：不依赖宿主拆分，今天就能做（约半天～一天）

> 目的：让"托盘"与"单实例"这两个纯客户端能力先到位，**但必须如实告知"关窗仍会中断会话"**，否则是欺骗用户。

**B1 托盘壳**（新增 `gui/tray/`）
- 依赖：`github.com/energye/systray`（或 `getlantern/systray`）；`//go:embed` 图标。
- 在 `gui/run_wails.go` 里 `go tray.Run(ctx, callbacks)` 起独立 goroutine，**不碰 Wails 主线程**。
- 菜单最小集：**显示主窗口 / 待拍板 N 项（跳到控制面）/ 暂停所有会话 / 退出（真 quit）**。

**B2 关窗语义分档**（`options.App`）
- `SingleInstanceLock{UniqueId: "seelex-<install-id>", OnSecondInstanceLaunch: 显示窗口并置前}`。
- `StartHidden` + 启动参数 `--tray`：自启动时只驻留托盘，不开窗。
- `OnBeforeClose`：若**无运行中会话** → 隐藏（返回 `true`）；若**有运行中会话** → 两种策略二选一并在 UI 说明：
  - 保守（推荐，批次一期间）：弹一次确认"关闭将中断 N 个会话"，确认后走现有 `closeCoordinator`；
  - 冒进：直接隐藏，但**会话仍在被杀**的假象要绝对避免 —— 所以批次一不要这一条。

**判据**：二次启动不产生第二个实例且能唤出窗口；`--tray` 启动后无窗口但有图标；托盘"退出"能真正结束进程且走 `closeCoordinator`；关闭时若有运行中会话，必须出现明确提示。

### 批次二：依赖会话宿主拆分（`session-process-split.md` M1–M4）

**B3 托盘变成 supervisor 的客户端**
- 进程拓扑：`seelex-gui`（Wails + 托盘，可有可无）↔ `seelex-supervisor`（常驻，管租约与宿主生命周期）↔ 每会话 `session-host`。
- 关窗 = 客户端断开，**不影响** supervisor 与 host；托盘图标从 supervisor 拿状态。
- 托盘菜单升级：**待你拍板 N 项**（读控制面账本）、**当前 N 个会话在跑**、**打开日志**、**退出（含"还有 N 个会话在跑"二次确认）**。
- **判据**：关掉窗口后 `ps` 里 webview 进程消失、supervisor 与 host 仍在；托盘点击 300ms 内出窗且时间线无空洞。

**B4 自启动**
- Windows：`HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 写 `seelex-gui.exe --tray`（登录时只驻留托盘）。
- macOS：`LaunchAgents`；Linux：`~/.config/autostart/*.desktop`。
- 必须给一键关闭（设置页），且写入失败要显式报错而不是静默。

**B5 托盘状态面**（把"驻留"变成有用的人机接口）
- 图标状态三色：`idle` / `working`（有会话在跑）/ `attention`（有待拍板）。
- 托盘 tooltip：`Seelex · 2 会话运行中 · 1 项待你拍板`。

---

## 5. 判据汇总（可测）

1. 单实例：第二次启动 `seelex-gui.exe` → 首个实例被唤到前台，无新进程。
2. 自启动：登录后只有托盘图标，无窗口；点击图标出窗。
3. 关窗（无会话）：进程活着，托盘在。
4. 关窗（有会话，批次一）：**必须**出现"将中断 N 个会话"的确认；不允许静默中断。
5. 关窗（有会话，批次二）：会话继续推进，客户端重连后时间线完整。
6. 托盘退出（批次一）：走 `closeCoordinator`，有界收尾；托盘退出（批次二）：先确认再关 supervisor。
7. 图标规格：Windows 32px `.ico`、tooltip ≤127 字符；macOS 模板图标。

---

## 6. 未确认 / 风险

- **Codex Desktop 的托盘行为未确认**（官方文档未描述）；本文只确认了"它自带 app-server + 本地 IPC socket，因此 UI 与运行时解耦"。
- `energye/systray` 与 `getlantern/systray` 在 Windows 上都需要在**主线程语义**上小心（不同库实现不同），落地前先写一个最小可运行探针验证"托盘 + Wails + 关窗隐藏"三者共存。
- Wails v2 的 `HideWindowOnClose` 与 `OnBeforeClose` 同时设置时的优先级需要在探针里确认（以实际行为为准，不按文档猜）。
- 托盘在 Linux 各桌面环境的可用性差异大；若要支持，先做 Windows（主线），Linux 降级为"有则显示，无则不出"。
