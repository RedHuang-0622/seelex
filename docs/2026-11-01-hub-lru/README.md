# 会话宿主 LRU 淘汰 / 唤醒 / 5 条 Busy 判定（wi-p3-lru）

- 日期：2026-11-01
- 角色：infra
- 上游：[`docs/arch/session-split-implementation-spec.md`](../arch/session-split-implementation-spec.md) §1 D13/D14、§4 P3 的 `wi-p3-lru`
- 依据（背景）：[`docs/arch/control-board-and-driver-api.md`](../arch/control-board-and-driver-api.md) §5（Busy 判定表、淘汰顺序、唤醒顺序）
- 状态：**已落地**（判据 1–5 全绿，含 `go test -race`）

## 1. 三句话

1. 淘汰的判定是**纯函数**（`application/hub.SelectEvictions`），副作用（drain → kill → 释放写权 → dormant）在 `application/hub/server`；判定与执行分开，才能把"谁该走"钉成单测。
2. `LastActiveAt` 只有一个写入口 `noteActivity`，调用点只有**真实活动**：宿主注册、事件 append、`session.create`、驱动发起回合；心跳与 `session.list`/`board.state` 一律不写——**轮询不得污染淘汰策略**。
3. 唤醒走 `HostLauncher` 端口拉真进程：`Launch` 成功**不算可用**，必须等这条会话重新出现在路由表里（`host.register` 拿到 `epoch+1`）才算数，之后 `turn.on` 才投递。

## 2. 真因链（为什么这三条必须一起做）

| 若只做一半 | 故障形态 |
|---|---|
| 只做淘汰、不做"先落盘再退" | 在途 `host.append` 随进程消失；盘上比驱动的推送少几条，重连 `replay` 补不回来（盘上就没有） |
| 只做淘汰、不做唤醒 | 被淘汰的会话在 `session.list` 里是 `dormant`，`turn.on` 直接 `HOST_UNREACHABLE`——等于"打开过的会话第二次就废了" |
| 把轮询/心跳算作活动 | 空闲会话永远不空闲：`LastActiveAt` 被每 10s 的心跳与每秒的 `session.list` 摸新，`MaxIdleMinutes` 变成一句空话（这是设计里点名的"最隐蔽一条"） |
| 淘汰不看 Busy | 正在跑的回合被杀、后台作业被杀、人在等的审批决策点从界面上消失、子会话被连坐 |

## 3. 落点与关键判断

| 层 | 文件 | 做什么 |
|---|---|---|
| 配置 | `kernel/limit/limits.go` | `RuntimeLimits` 增 `MaxLiveHosts` / `MaxIdleMinutes`（`runtime.max_live_hosts` / `runtime.max_idle_minutes`），出厂 **4 / 15**；0 = 未配置取默认，负数在 `LoadLimits` 显式报错 |
| 策略 | `application/hub/lru.go` | `LRULimits`（归一化：`≤0` 取出厂值）、`LRUCandidate`、`SelectEvictions`、`Evictable`；`EvictionCause` = `over_capacity` / `idle_timeout` / `requested` |
| 端口 | `application/hub/ports.go` | `HostLauncher` + `LaunchRequest{SessionID, Reason}`：**Launch 成功 ≠ 已可用**（语义写进端口注释） |
| 执行面 | `application/hub/server/lru.go` | Busy 记账（五条各自一个真实来源）、`noteActivity`（唯一写点）、`sweep`、`evict`、`Wake`、`EvictionRecord`/`WakeRecord` 观察面 |
| 方法面 | `application/hub/server/lru_rpc.go` | `session.evict` / `pin` / `unpin` / `resume`；`host.approval.open|closed`、`host.subsession.spawned|exited` 的上报口 |
| 宿主侧 | `boot/sessiond_host.go` | `HostOptions.BusyReasons`（心跳携带 busy 快照）、`AfterRegister`（补报既有决策点/子会话）、`ReportApprovalOpen/Closed`、`ReportSubsessionSpawned/Exited` |
| 装配 | `boot/hub.go`、`boot/hub_launch.go` | `HubOptions.Limits` / `Launcher` / `SessiondBinary`；`SessiondLauncher` 用 `exec` 拉起 `seelex-sessiond --role=session --session-id=…` |

**五条 Busy 的来源（每条都必须有真实来源，不许"先记着以后接"）**：

| 理由 | 来源（真实事实） |
|---|---|
| `turn_active` | `host.append` 的 `turn.started` / `turn.completed|interrupted|failed`（D16：真实起止看事件，不看 `accepted`） |
| `background_jobs` | 宿主心跳的 `busy_reasons[]`（`host.heartbeat` 的本地参数，文档 §4.4）——后台作业只有宿主进程看得见 |
| `awaiting_approval` | `host.approval.open` / `host.approval.closed`；另可由 `session.pin{reason:"awaiting_approval"}` 显式钉住 |
| `subsession_alive` | `host.subsession.spawned` / `host.subsession.exited` 的计数（子会话不单独领租约，D6） |
| `user_pinned` | 索引行的 `PinReasons`（`session.pin`/`unpin`），跨重启保留 |

四条设计取舍：

- **判定放在 application/hub，执行放在 server**：`SelectEvictions` 无副作用、无时钟依赖（时间从参数进），所以"busy 绝不淘汰""最旧先走"能被穷举测试；执行面有 drain/kill/等注册这些不可测成纯函数的东西。
- **淘汰顺序 = drain → 等 drained/deregister → (超时) kill → 释放写权 → 置 dormant**：`waitUnbind` 等的是**进程把收尾走完**，不是空闲判定；drain 到点没退才 kill，kill 之后租约交 TTL——绝不"猜它写完了"。
- **板级事件走保留流 `@board`**：`board_event{evicted|resumed}` 不属于任何会话的时间线。混进会话流会让"推送 seq == 盘上条数"的账永远差一条（判据 5 就是对账这一条）。
- **唤醒失败必须显式拒绝**：`HostLauncher` 为空或 20s 内没注册 → `HOST_UNREACHABLE` + remedy。受理一个"没人会跑"的回合比拒绝更坏。

## 4. 判据与实测（真进程）

「真进程」= 宿主是操作系统进程：测试二进制以 helper 模式再执行一次（`-test.run=^TestHubLruHostProcess$`），走真的命名管道、真的 store 租约行、真的 `framework-events.json` 落盘。用例全在 `boot/hub_lru_test.go`。

| 判据 | 用例 | 实测（`go test -race ./boot -run TestLru -v`） |
|---|---|---|
| 1) 开 6 个会话（上限 4）→ 最久未活动的空闲宿主被淘汰 | `TestLruEvictsLeastRecentlyActiveHostWhenOverCapacity` | 淘汰 `[s-lru-1 s-lru-2]`（cause=over_capacity，均 `drained=true`），**存活 `[s-lru-3 s-lru-4 s-lru-5 s-lru-6]`**；两个被淘汰者索引行收敛为 `dormant`。全程 **2.28s** |
| 2) 只轮询 `session.list` 的空闲会话仍被淘汰 | `TestLruIdleTimeoutIgnoresSessionListPolling` | 前 14 分钟轮询 28 次：`LastActiveAt` **一个字节没变**（仍是创建时刻）；第 16 分钟的一次 `session.list` 触发淘汰，`cause=idle_timeout`、`idle=16m0s`。**0.76s** |
| 3) 五条 busy 各一条"不被淘汰" | `TestLruBusyReasonsBlockEviction`（5 个子用例） | 5 条全部：`session.evict` 得到 `SESSION_BUSY` 且消息里带正确理由（`turn_active` / `background_jobs` / `awaiting_approval` / `subsession_alive` / `user_pinned`）；把时钟推过 20 分钟再扫一遍，淘汰记录里仍没有它们。**2.42s** |
| 4) 淘汰后 `turn.on` 能唤醒、时间线接上、能跑完新回合 | `TestLruWakeAfterEvictionContinuesTimeline` | 第一回合落盘 5 条（started + 3×delta + completed）；淘汰（`drained=true`）后 `turn.on` 直接唤醒：**epoch 1 → 2**（pid 为新进程），时间线 **5 → 10 条**，落盘 seq 逐条连续（1..10 无洞），两个回合都 `completed`。**1.32s** |
| 5) 淘汰前在途 append 不丢；`-race` 绿 | 同上（推送 seq 与盘上条数逐段对账）+ 全部用例 `-race` | 淘汰前 `Push.LastSeq == 盘上条数`，淘汰后仍相等（盘上 5 条一条不少）；`go test -race ./application/hub/... ./boot` 全绿 |

补充用例：`application/hub/lru_test.go`（纯判定：5 个 busy 理由全覆盖、容量超额时挑最旧、未超容量时也淘汰空闲超时、`last_active_at` 零值按最旧、`LRULimits` 归一化）、`application/hub/server` 既有用例（`hello.implemented` 与"未实现方法显式拒绝"两张表随本工作项更新）。

## 5. 已知边界 / 没做的

1. **`background_jobs` 只有宿主能报**：`RunHost` 侧还没有真正的作业登记（`bash_bg` 收口属于引擎/工具面）。现在提供 `HostOptions.BusyReasons` 这个注入点，接的是**心跳**，所以某个作业如果短于一个心跳周期（10s）就结束，板上可能一次都没看见它忙——留 `busy` 期间被淘汰就会杀作业。要彻底闭合，需要在 P5/P6 把作业生命周期接到同一个上报口（而不是另开一条通道）。
2. **空闲扫描的触发点是"决策点"（驱动请求 / 宿主注册），不是一个定时器**。好处：不需要睡眠轮询、判定完全由时间戳算出。代价：如果一个 hub 长时间零请求，空闲会话要等到下一次请求才退场。若 P4 托盘需要"无人时也收敛内存"，应加的是**基于最小空闲期限的定时器**（触发点，不是判据），判据不变。
   **2026-11-02 由 `wi-p4-gui-tray` 补齐**：`application/hub/server.Options.SweepInterval`（出厂 `DefaultSweepInterval=30s`，`<0` 显式关闭）在 `Serve` 里起一条定时循环，到点走**同一个** `sweep`——判据仍是 `LastActiveAt + Busy + Limits`，定时器不写 `LastActiveAt`，`session.list` 轮询照旧不算活动。判据：`application/hub/server/sweep_timer_test.go`（零请求收敛 / 轮询期间 `LastActiveAt` 不变 / `<0` 关闭），见 `docs/2026-11-02-gui-tray/README.md`。
3. **淘汰时若宿主在 drain 窗口内仍不退**，走 `host.kill`：此时该宿主的在途写入**只能靠 append 的同步语义保证**（每次 `host.append` 都是同步落盘后才回执）。若将来把 append 改成批量异步，必段先把"kill 前 flush 的确认"补上，否则判据 5 会静默失效。
4. **唤醒的生产启动器按"同目录探测 + `SEELEX_SESSIOND_BIN`"**：`dist/bin/` 的四产物布局属于 `wi-p4-build`，届时由构建脚本保证路径；现在缺二进制只会打一行说明并让 `turn.on` 显式回 `HOST_UNREACHABLE`（不会静默）。
5. **`session.evict` 的 idle 原因**：显式淘汰记录 `cause=requested`（不是 `idle_timeout`），这样运维能分清"人让它走"与"策略让它走"。

## 6. 后续修正记录（wi-p4-busy-durable，2026-11-02）

§3 的来源表有两行在本轮被替换，§5.1 的边界也被闭合，见
[`docs/2026-11-02-busy-durable/README.md`](../2026-11-02-busy-durable/README.md)：

| 理由 | P3 时的来源 | 现在 |
|---|---|---|
| `awaiting_approval` | `host.approval.open/closed` → **内存**记账 | 同两条方法，但板会**补写** `approval.opened` / `approval.closed` 进会话事件库；冷启动按 `contract/hub.OpenBusyFacts` 折回（重启后仍在，LRU 不再淘汰它） |
| `background_jobs` | 心跳 `busy_reasons[]`（10s 快照） | 作业起/止走 `job.started` / `job.finished` 事件（先落盘、再推）：3 秒的短作业在板上立刻可见，重启后也能从盘重建。心跳保留为**兜底**，不再是唯一上报口 |

`turn_active` 与 `subsession_alive` 仍是**运行态**（刻意不落盘）：前者由崩溃接管补 `turn.interrupted` 结案，
后者是那一任宿主的进程。理由写在 `application/hub/server/busy_restore.go` 的头注里。