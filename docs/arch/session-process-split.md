# Session 的进程 / 场地 / 执行面拆分（目标设计）

> 状态：**目标设计，未改代码。**
> 判据来源：需求方给出的四个「一」——**一 session 一进程、一 worktree、一执行面**。
> 上游：`docs/arch/hitl-control-plane.md`（控制面）、`docs/research/2026-11-01-super-agent-vs-seelex.md`（常驻动机）、`docs/arch/remote-agent-node-feasibility.md`（执行面可替换性）。
> 本文要回答三件事：判据成立的条件是什么、领域模型长什么样、怎么从今天的代码走过去。

---

## 0. 三句话结论

1. **判据的本质不是"进程数"，是"写权唯一"。** 「一 session 一进程」是手段，目的是**同一个会话在同一时刻只有一个写者**。把它写成 `SessionLease{SessionID, HostID, Epoch}` 的租约，才能既支持"一会话一进程"，也支持将来退化成一进程多会话（Codex 就是后者，见 `docs/research/2026-11-01-codex-residency-and-tray.md`）。
2. **今天挡路的是一行代码级的事实**：`gui/shutdown.go` 的 `closeCoordinator` 把"关窗"实现成"取消全部运行中会话 → 收尾 → quit"（`cancelDrainTimeout = 2s`）。**在这个结构下加托盘是没有意义的**——窗口藏起来也挡不住关闭流程撤销会话。所以顺序必须是：先宿主独立，再谈托盘驻留。
3. **拆分的边界不是"拆 gui"，是"把会话宿主从客户端里搬出来"**：agent 循环、工具执行、作业管理器、场地（worktree）、审批的**发起**搬进宿主；窗口、渲染、文件预览、托盘、输入法/剪贴板留在客户端。客户端从此可以随时关掉、换一个、同时开两个。

---

## 1. 判据：四条约束（每条都能写成失败测试）

| # | 约束 | 一句话 | 违反时的可观测现象 |
|---|---|---|---|
| **C1** | **写权唯一** | 同一 `SessionID` 在同一时刻只允许一个宿主持有写权（lease + epoch） | 两个 host 各自 append 事件 → 时间线出现交错/丢更新 |
| **C2** | **场地独占** | 一个会话绑定一个 `Site`（一个 worktree + 一个基线 ref），不同会话不共享可写工作树 | 两个会话互相覆盖对方的未提交改动；`git status` 出现非本会话的脏文件 |
| **C3** | **执行面不可变** | 一个会话绑定一个 `Surface`（`local` / `ssh:<host>` / `node:<id>`），**运行中不切换** | 一半工具在本地跑、一半在远端跑，路径与凭据语义混乱 |
| **C4** | **客户端无状态** | GUI / TUI / headless / 未来的 IM 都只是客户端：可随时断、可多开、不持有权威状态 | 客户端退出即会话中断（**这就是今天**） |

**C1 为什么必须是租约而不是"进程唯一"**：
- 进程可能被 `kill -9`，进程号会被复用，靠"有没有这个进程"判活不可靠；
- 崩溃后要能被接管，就需要"旧 epoch 的写者即使复活也写不进去"（fencing token）；
- 有了租约，"一会话一进程"变成实现选择而不是领域事实——将来会话数涨到几十个时，可以退化成"一个 supervisor + 一会话一 goroutine"而不改领域模型。

### 进程粒度的三档（同一领域模型，三种实现）

| 档 | 形态 | 内存/启动成本 | 何时选 |
|---|---|---|---|
| **A 一会话一进程** | 每会话一个 OS 进程，supervisor 只拉起/监督 | 每会话约 20–40MB RSS + 数十至数百 ms 启动 | 桌面并发会话 ≤ 6–8；要"崩一个不影响别人" |
| **B supervisor + 子进程** | 一个 supervisor 进程 + 每会话子进程，supervisor 管租约与 IPC 路由 | 同上 + 一个常驻壳 | 需要统一入口（单实例、托盘、日志聚合） |
| **C 一进程多会话** | 一个 app-server 进程托管多个会话（Codex 的做法） | 最省 | 会话数很多、或要跨客户端共享同一运行时 |

**建议**：先做 **B**（supervisor 壳 + 每会话子进程），因为它同时满足"C1 写权唯一 + C4 客户端无状态"，并且给 Part B 的托盘/常驻留好了位置；C 作为会话数增长后的降级路径，**不改领域模型**。

---

## 2. 领域模型

### 2.1 概念表

| 概念 | 定义 | 不变式 |
|---|---|---|
| **Session** | 一次对话的身份 + 状态 + 事件流位置 | 权威状态在 store（append-only 事件 + 快照），不在任何进程内存里 |
| **SessionLease** | `{SessionID, HostID, Epoch, ExpiresAt}`：写权租约 | 同一 Session 同时最多一个有效租约；epoch 单调递增；心跳续租，过期即可被接管 |
| **HostProcess** | `{HostID, PID, Endpoint, StartedAt, BuildVersion, Capabilities}`：宿主注册项 | 注册即持有租约；退出即释放；僵尸由 supervisor 按 PID+启动时间校验 |
| **Site** | `{SessionID, WorktreePath, BaseRef, HeadRef, Mode}`：场地绑定 | 一 session 一 Site；同一 worktree 不得被两个 Site 引用（除非 `Mode=readonly`） |
| **Surface** | `{SessionID, Kind(local/ssh/node), HostRef, RootPath, EnvRevision}`：执行面绑定 | 会话生命周期内不可变；要换 = 新会话或显式"迁移"事件（见 §6） |
| **Client** | `{ClientID, Kind(gui/tui/cli/im), AttachedAt}`：任意消费者 | 不持有权威状态；只是事件流的订阅者 + 命令发送者 |
| **Subscription cursor** | 客户端在事件流上的位置 | 断线重连从游标续读；游标不需要服务端记账（客户端自持） |

### 2.2 状态机

```
Dormant ──start──> Starting ──ready(租约到手 + Site prepared)──> Active
   ▲                   │                                            │
   │                   └──fail──> Crashed                            ├──idle(无进行中回合)──> Idle
   │                                    │                            │                        │
   └──release───────────────────────────┴────resume(接管 epoch+1)────┴────────────────────────┘
                                       Stopping ──drained──> Dormant
```

- `Crashed` 不是终态：租约过期后任何持有 C1 的 supervisor 都能接管，**接管即 epoch+1**；
- `Idle` 与 `Active` 的差别只影响调度（能否被新输入唤醒），不影响写权；
- 只有 `Stopping → Dormant` 会 `release` Site（是否真的删除 worktree 是策略，不是状态机）。

### 2.3 端口（依赖倒置，落点见 §3）

| 端口 | 方法（形状） | 谁实现 |
|---|---|---|
| `SessionHostPort` | `Spawn(spec) (HostRef, error)` / `Attach(sessionID) (HostRef, error)` / `Kill(hostID)` / `List()` | supervisor |
| `LeasePort` | `Acquire(sessionID, hostID, ttl) (epoch, error)` / `Renew(epoch)` / `Release(epoch)` / `Holder(sessionID)` | store（可与会话存储同库） |
| `SessionEventPort` | `Append(sessionID, epoch, events)` / `Subscribe(sessionID, fromOffset)` | store + 事件中心 |
| `SitePort` | `Prepare(sessionID, spec) (Site, error)` / `Checkpoint(site) (Ref)` / `Restore(site, ref)` / `Release(site)` | `backend/tool/worktree` 扩为端口 |
| `SurfacePort` | `Resolve(spec) (Surface, error)` / `Execute(surface, op)` | 现有本地/SSH 双执行面 |

### 2.4 必须写进测试的不变式（判据）

1. 同一 `SessionID` 第二次 `Acquire` → 显式失败并给出当前 holder（不是静默排队）。
2. 旧 epoch 的 `Append` → 拒绝（fencing），错误里带"你已不是写者"。
3. 同一 `WorktreePath` 被两个 `Prepare` 请求 → 第二个失败（除 `readonly`）。
4. `Surface` 在会话存活期间被请求变更 → 拒绝并指路"新建会话 / 迁移事件"。
5. 宿主被 `kill -9` → 客户端重连后时间线完整；未完成的工具调用标 `interrupted`，不假装成功。
6. 客户端全部断开 → 宿主继续跑完当前回合（C4）。

---

## 3. 拆分边界：什么搬走、什么留下

| 归属 | 内容 | 依据 |
|---|---|---|
| **搬进宿主进程** | agent 循环（`EnginePort.ChatStreamFor` 的引擎持有）、工具执行、作业管理器（`jobs`）、场地（worktree）、记忆读写、**审批请求的发起**、事件追加 | 这些是"会话活着"的定义；留在客户端里，客户端一关就没了 |
| **留在客户端** | 窗口与渲染、前端资产、文件预览抽屉、终端渲染、托盘图标、输入法/剪贴板、`show_files`-类召唤 | 这些是"看和操作"，换一个客户端也该有 |
| **跟着宿主但不归客户端** | 审批的**结案**通道（客户端 → IPC → 宿主唤醒等待中的工具调用） | 审批是"人拍板"，但拍板的后果在宿主里发生 |
| **共享服务** | store（会话事件与快照）、凭据库、模型账号池 | 已在进程外或可独立 |

**一句话**：客户端只保留"**像素**"，宿主只保留"**过程**"，store 保存"**事实**"。

---

## 4. 迁移（M0–M4，每步都有红灯先行）

### M0 — 契约化（不改行为）
- 定义 `SessionLease` / `Site` / `Surface` / `HostProcess` 与四个端口；`contract/` 放形状，实现留空壳。
- **红灯**：§2.4 的 6 条不变式先写成会失败的测试（对着今天的内存实现，它们应该红）。
- 判据：测试文件存在、红得明确；`go build ./...` 仍绿。

### M1 — 宿主进程骨架（headless 不是现成的宿主）
- 事实澄清：`headless/` 今天的定位是"**在真实 GUI 进程内**开一个 127.0.0.1 控制面"（见其头注），**不是**独立宿主。所以 M1 是新壳，不是搬迁。
- 新 `boot/sessionhost`（或 `console/` 同级）：装入 `application.Service` 与 store，只做三件事——领租约、跑回合、append 事件。
- 判据：`seelex-session serve --session <id>` 能在**没有窗口**的情况下跑完一个回合，事件可从外部订阅。

### M2 — IPC 与客户端瘦身
- 传输：Windows 命名管道 `\\.\pipe\seelex-<sessionID>`，Unix domain socket；帧 = JSONL（一行一条，与 Codex 的 stdio JSONL 同形，便于将来换传输）。
- 协议最小集：`attach` / `submit` / `interrupt` / `subscribe(fromOffset)` / `resolveApproval` / `shutdown`。
- `gui.Bridge`（65KB）拆成两半：**渲染状态机**留前端，**用例调用**变转发。
- 判据：GUI 与 CLI 同时 attach 同一会话，都能看到一致时间线；GUI 断开不影响宿主。

### M3 — 场地与执行面显式化
- `worktree` 从"teammate 级工具"上升为 `SitePort`：会话启动时按 `Site` 准备；关闭时按策略保留或回收。
- `Surface` 从"项目级隐式绑定"（今天执行面靠项目设置固定）变成**会话启动时写入的显式字段**，并进快照（前端显示"这条会话跑在哪"）。
- 判据：两个会话不能指向同一可写 worktree；快照里能读出 `surface` 与 `site`。

### M4 — 常驻与接管
- supervisor 常驻（含托盘，见 Part B），宿主子进程按需拉起；崩溃后按租约过期接管（epoch+1），未完成回合带 recovery note 续跑。
- 判据：`kill -9` 宿主后 30 秒内被接管、时间线无空洞、无重复追加。

---

## 5. 代价（必须提前认账）

| 代价 | 量级 | 缓解 |
|---|---|---|
| 每会话一个进程 | 20–40MB RSS × 会话数 + 启动延迟 | 档 C 降级；Idle 超时后回收宿主（租约释放，会话仍可从事件流恢复） |
| 每会话一个 worktree | 一次完整 checkout（git objects 共享，但工作树文件独立）；`node_modules` 类目录要额外策略 | 只对"要写"的会话建；只读会话共享主工作区 |
| 审批跨进程 | 结案要走 IPC，超时语义变复杂 | 复用现有 broker 形状，把"等待"放宿主、"决议"从客户端转发；超时默认不执行 |
| 事件流成权威 | 事件 schema 一旦对外就是契约 | 现在就定版本号与"未知字段忽略"规则（对齐 `sessions-json v8` 的经验） |
| 调试复杂度 | 进程变多，问题定位跨进程 | 每个 host 落一份结构化日志 + 事件流可回放 |

---

## 6. 开放问题（需要拍板）

1. **`Site` 的回收策略**：会话结束后 worktree 保留 N 天（便于回看/回滚）还是立即回收？涉及磁盘与"误批可退"的窗口期，建议与 `hitl-control-plane.md` 的 Checkpoint 策略同批定。
2. **执行面"迁移"是否允许**：C3 说不可变。真需要迁移（本机 → 远端）时，是"新会话 + 事件流交接"（干净）还是"原地重启宿主 + 重放 + 重挂场地"（省事但有半途状态）？我倾向前者。
3. **档 A/B/C 的默认值**：桌面个人使用建议 B（supervisor + 子进程）起步；如果会话数常年 > 8，直接档 C。
4. **事件流是否对外**：如果将来要接 IM/远端客户端，事件流就是公开协议；现在就要决定它走"内部 JSONL"还是"Codex 式 Thread/Turn/Item 三原语"。
