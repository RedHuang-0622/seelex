# 控制板与驱动 API（Control Board / Driver API）开发文档

> 状态：**目标设计，未改代码。** 本文是实现输入，含领域模型、契约、里程碑与判据。
> 修订：2026-11-01 第二版——补入「控制板自身 UPID + 发现校验」与「观察者 push 模型（禁止驱动轮询）」，并把 `turn on/off` 升为一等命令。
> 前置：`docs/arch/session-process-split.md`（会话宿主拆分 M0–M4）。本文建立在它之上——**没有宿主进程，就没有可路由的东西**。
> 命名纪律：仓库里已有 `project board`（人读的派生投影，`docs/arch/seelex-project-board.md`）。本文的 `control board` 是**运行时索引与路由**，两者不同。**代码落点统一用 `hub`**（`contract/hub`、`application/hub`、`boot/hub`），避免仓库里出现第二个 `board`。

---

## 0. 三句话结论

1. **控制板只做四件事**：会话索引、消息路由、写权仲裁（lease）、LRU 淘汰与唤醒。**它不做业务状态机**——会话的真相仍在 store 的 append-only 事件流里，板子是"索引 + 路由"，随时可重建。
2. **控制板自己也是一个有身份（UPID）的进程**：驱动先按发现文件找到它，再在握手时校验 `{pid, started_at, boot_id}`——否则"连到一个僵尸/过期板子"这种事故无法在协议层发现。驱动的通知一律走**观察者推送**，撤销/淘汰/待拍板都是推出来的，**驱动不许轮询**（轮询会破坏顺序保证，并把 `LastActiveAt` 摸活，直接污染 LRU）。
3. **驱动 API 的形状照抄 `boot/frontend_ports.go` 已确立的纪律**：按 owner 切分成窄端口（Snapshot / Events / Submission / Lifecycle / Interaction / History / Catalog / Workspace / Policy / ToolRecords / Goal / Subagent），**不合并成宽接口**。远程化只是把"进程内指针直连"换成"经板子转发到该会话的宿主"。

---

## 1. 拓扑

```mermaid
flowchart TB
  subgraph D["驱动（可多开、可断线重连、push 接收）"]
    GUI["gui (Wails)"]
    TUI["tui (Bubble Tea)"]
    BOT["bot (IM 等)"]
    DOT["dot (远程协议客户端)"]
  end

  EP["发现文件 hub.endpoint.json<br/>{pipe, pid, started_at, boot_id, proto_version}"]

  CB["Control Board（hub 进程）<br/>HubUPID{Install, PID, StartedAt, BootID}<br/>索引 · 路由 · 租约仲裁 · LRU/唤醒 · 观察者扇出"]

  subgraph S1["session_a · UPID a"]
    H1["host(session_a) pid=4312"]
    S1A["subsession a1<br/>subagent / teammate pid=4390"]
  end
  subgraph S2["session_b · UPID b"]
    H2["host(session_b) pid=4420"]
    S2A["subsession b1<br/>pid=4477"]
  end

  STORE[("store：会话事件 + 快照（权威）")]
  LEASE[("lease：写权 epoch（必须持久）")]

  EP -.->|"1 发现"| D
  GUI & TUI & BOT & DOT -->|"2 hello(校验 hub pid/boot) + turn.on/off"| CB
  CB -->|"3 push：event / session_state / board_event / gap"| GUI & TUI & BOT & DOT

  CB -->|"deliver / interrupt / resolve / drain / kill"| H1 & H2
  H1 & H2 -->|"register / heartbeat / append / approval"| CB
  H1 -.->|"spawn / 级联 kill"| S1A
  H2 -.->|"spawn / 级联 kill"| S2A
  CB --- STORE
  CB --- LEASE
```

与需求给的两段 ASCII 对应：

| 需求 | 本文落点 |
|---|---|
| `gui/tui/bot/dot … command turn on/off and control board unique pid` | §4.2 `turn.on` / `turn.off`；§3.2 驱动拿到并校验 `HubUPID` |
| `control board（unique pid）` | §3.2 `HubUPID` + §3.3 发现文件与僵尸校验 |
| `control board 观察者模式 push 模式通知 gui/tui/bot/dot` | §4.4 观察者注册与推送规则（§4.5 背压/重连/去重） |
| `session_a uniquepid → subsession unique pid` | §3.4 `UPID`、§3.5 子会话（有 pid，不单独领租约） |

---

## 2. 职责边界

| 谁 | 拥有 | 明确不拥有 |
|---|---|---|
| **Control Board（hub）** | 会话索引、驱动观察者表、路由、lease 仲裁、LRU/唤醒决策、板级事件推送 | 不做会话业务状态机；不解析模型输出；不发放权限（权限仍在宿主侧判） |
| **Session Host** | 一次会话的运行：agent 循环、工具、作业、场地、审批发起、事件追加 | 不直接和驱动说话；不决定自己被淘汰 |
| **Subsession Host** | 一次子任务：subagent / teammate 的执行上下文 | 不单独持租约、不被单独淘汰、不直接面向驱动 |
| **Driver** | 渲染、输入、人机交互（审批卡/文件预览/托盘）、发命令、收推送 | 不持有权威状态；不直连宿主；**不轮询** |
| **Store** | 事件流（append-only）+ 快照 | 不做路由 |

---

## 3. 领域模型

### 3.1 概念表

| 概念 | 关键字段 | 不变式 |
|---|---|---|
| `ControlBoard` | `InstallID, ProtoVersion, MaxLiveHosts, MaxIdleMinutes` | 单机单实例（安装级 mutex / `SingleInstanceLock`）；重启后索引可从 store 重建 |
| `HubUPID` | `{InstallID, PID, StartedAt, BootID, ProtoVersion}` | 四段联合唯一；驱动握手必须校验；pid 复用由 `StartedAt`+`BootID` 兜住 |
| `Observation` | `ObserverID, DriverID, Kind, Kinds[], Filter, QueueCap, Cursors{}, FromCursor` | 每个驱动一条；有界队列；顺序按会话保证 |
| `SessionEntry` | `SessionID, UPID, State, Title, UpdatedAt, LastActiveAt, BusyReasons[], PinReasons[], SubsessionCount` | 索引是**派生**；与 store 不一致时以 store 为准并自愈 |
| `UPID` | `{SessionID, Epoch, PID, StartedAt}` | 同 §3.4 |
| `Lease` | `SessionID, Epoch, UPID, ExpiresAt` | 每会话最多一个有效租约；epoch 单调；**持久化** |
| `Subsession` | `SubID, UPID, ParentSessionID, ParentUPID, Kind, PID, State` | 有唯一 pid；归属唯一父；父终止/淘汰 → 级联终止 |
| `PinReason` | `turn_active \| background_jobs \| awaiting_approval \| user_pinned \| subsession_alive` | 任一存在即不可淘汰 |

### 3.2 `HubUPID`：为什么板子自己要有身份

| 段 | 挡住的故障 |
|---|---|
| `InstallID` | 同机多份安装（dev/dist/便携版）不会互相抢管子名 |
| `PID` | 运维直接 `ps` / 杀进程 / 关联日志 |
| `StartedAt` | PID 复用 |
| `BootID` | **机器重启后 pid 恰好相同**（这是 pid+启动时间也挡不住的一格） |
| `ProtoVersion` | 驱动能立刻看出"我连的是旧版板子"，而不是把未知字段当正常 |

驱动在 `hello` 里带 `expected_hub{pid, started_at, boot_id}`；板子回 `welcome{hub_upid, proto_version}`；**两侧任一不匹配 → `HUB_MISMATCH`**，驱动重新发现而不是继续在错的对象上工作。

### 3.3 发现与僵尸校验

1. 板子启动：取安装级单实例锁 → 生成 `HubUPID` → 写 `<stateDir>/hub.endpoint.json`（原子写：临时文件 + rename）→ 开 pipe。
2. 驱动启动：读 endpoint 文件 → 连 pipe → `hello{expected_hub}`。
3. 校验失败（连接被拒 / pid 不在 / started_at 或 boot_id 不符 / 协议版本不兼容）：**删掉本地缓存的 endpoint 的引导信息并重新探测一次**，仍失败则显式报 `HUB_UNREACHABLE`（给"如何拉起板子"的下一步，不静默降级到"进程内直连"）。
4. 板子退出：删除 endpoint 文件（旧文件保留会被当成有效发现，这是最常见的僵尸来源）。

### 3.4 `UPID` 为什么四段（会话侧）

`SessionID` 防串会话；`Epoch` 防旧宿主复活写进去；`PID` 便于运维；`StartedAt` 防 pid 复用。展示格式 `<sid8>-e<epoch>-p<pid>-<startedAt>`，**比较与索引必须用结构体**。

### 3.5 一条对需求的关键修正：lease 不能只在内存

索引、路由表、观察者表、LRU 链表放内存是对的（可从 store 重建）；但 **`Lease.Epoch` 必须落盘**：板子重启后若 epoch 也丢，新宿主会拿到与旧宿主相同的 epoch，而旧宿主可能还活着 → 双写。落点：store 中每会话一行 `lease_epoch` 原子自增；板子启动时 `max(store.epoch, 内存)` 上浮一次。

### 3.6 子会话的两条决定

1. **有 UPID/pid，但不单独领租约。** 租约是写权，一个会话只能有一个写者；子会话写入经父宿主的租约提交，事件信封带 `parent_upid` 与 `sub_id`，从而保证父子事件顺序由单一写者给出。
2. **计入父会话的 Busy，不占 LRU 单位。** 淘汰粒度是会话；子会话另设人数上限（沿用团队并发上限），超限显式拒绝不排队。

---

## 4. 契约设计

### 4.1 帧与版本

- 传输：Windows `\\.\pipe\seelex-hub`、Unix `$XDG_RUNTIME_DIR/seelex-hub.sock`（远端驱动走既有 SSH 隧道，不新开公网端口）；
- 帧：**JSONL**，`snake_case`，所有消息带 `v`（协议版本）与 `id`（配对）；
- 握手：`hello` → `welcome`；版本不匹配 → `VERSION_UNSUPPORTED`（显式拒绝，不猜）；
- **未知字段忽略**（向前兼容），**未知方法显式拒绝**（不静默成功）。

### 4.2 Driver → Board：命令

| 方法 | 参数 | 返回 | 幂等键 |
|---|---|---|---|
| `hello` | `driver_kind, driver_id, proto_version, capabilities[], expected_hub{pid,started_at,boot_id}` | `welcome{hub_upid, proto_version}, sessions[], board_state` | — |
| **`turn.on`** | `session_id, client_msg_id, input{text, attachments[]}` | `{accepted, turn_id, seq}` | **`client_msg_id`** |
| **`turn.off`** | `session_id, client_msg_id, turn_id?, mode{interrupt\|cancel_queued\|interrupt_and_clear}` | `{accepted, seq}` | **`client_msg_id`** |
| `interaction.answer` | `session_id, decision_id, option_id, reason?` | `{accepted, seq}` | **`decision_id`+`option_id`** |
| `session.create` | `project_root, surface, site_spec, title?, preset?` | `{session_id, upid, state}` | `client_msg_id` |
| `session.resume` | `session_id` | `{upid, state}` | — |
| `session.evict` | `session_id` | `{evicted}` / `SESSION_BUSY{reasons}` | — |
| `session.pin` / `unpin` | `session_id, reason` | `ok` | — |
| `observer.register` | `driver_id, kinds[], filter{session_ids?, project_root?}, from_cursor?` | `{observer_id, cursors{}}` + 随后 push | — |
| `observer.ack` | `observer_id, cursors{session_id: seq}` | `ok` | — |
| `observer.unregister` | `observer_id` | `ok` | — |
| `session.list` | `filter{state?, project_root?}` | `[{session_id, upid, state, title, busy[], pinned, updated_at}]` | — |
| `board.state` | — | `{hub_upid, live_hosts, pinned, evictable, max_live_hosts}` | — |

**`turn.on` / `turn.off` 的 ack 语义（必须写死，否则驱动会误判）**：
- `accepted` 只表示**板子受理了命令**（已入队/已转发给宿主），**不表示回合已开始或已停止**；
- 真正的开始/结束以推送的 `event{turn.started}` / `event{turn.completed|turn.interrupted}` 为准；
- 重复投递同一 `client_msg_id` → 返回**同一个** `{accepted, turn_id, seq}`，不重复执行（`turn.off` 同理，不重复中断）。

### 4.3 Board → Host

| 方法 | 参数 | 备注 |
|---|---|---|
| `host.deliver` | `upid, turn_id, input` | 幂等：同 `client_msg_id` 只投一次 |
| `host.interrupt` | `upid, turn_id, clear_queue?` | 只中断回合，不杀进程 |
| `host.resolve` | `upid, decision_id, option_id, reason?` | 唤醒宿主中等待的工具调用 |
| `host.drain` | `upid, deadline_ms` | 淘汰前优雅收尾 |
| `host.kill` | `upid, reason` | 最后手段；随后必须 `lease.release` |
| `host.lease_revoked` | `old_upid, new_epoch` | 通知僵尸宿主"你已不是写者" |

### 4.4 Host → Board

| 方法 | 参数 | 拒绝 |
|---|---|---|
| `host.register` | `session_id, upid, surface, site{worktree_path, base_ref}, capabilities[], started_at` | `LEASE_HELD` / `EPOCH_STALE` / `SURFACE_MISMATCH` / `SITE_CONFLICT` |
| `host.heartbeat` | `upid, busy_reasons[]` | `EPOCH_STALE` |
| `host.append` | `upid, events[]` | `EPOCH_STALE`（fencing 核心） |
| `host.approval.open` | `upid, decision_id, proposal` | 板子置 `awaiting_approval` 并 **pin** |
| `host.approval.closed` | `decision_id, option_id` | — |
| `host.subsession.spawned` / `exited` | `parent_upid, sub{...}` | `SUBSESSION_LIMIT` |
| `host.drained` | `upid, acked_seq` | — |
| `host.deregister` | `upid, reason` | — |

### 4.5 观察者（push）模型

**推送的消息种类**

| 消息 | 何时推 |
|---|---|
| `event{session_id, seq, kind, payload, parent_upid?, sub_id?}` | 宿主 `append` 被 ack 之后 |
| `session_state{session_id, state, upid, busy[], pinned}` | 状态/pin/Busy 变化 |
| `board_event{kind: appeared\|vanished\|evicted\|resumed\|attention_changed, ...}` | 板级变化（托盘"待你拍板 N 项"据此刷新） |
| `gap{session_id, from, to}` | 该观察者队列溢出、期间有帧未被送达 |
| `error{code, message, remedy}` | 任何拒绝 |

**推送的六条规则**

1. **按会话保证顺序**：同一 `session_id` 的 `seq` 单调；跨会话不保证（避免一个吵闹会话堵住全部）。
2. **语义 = 至少一次 + 幂等应用**：驱动按 `(session_id, seq)` 去重。不承诺"恰好一次"——崩溃/重连下两者不可兼得，选可恢复的那个。
3. **有界队列 + 丢最新**：队满时**丢弃最新帧**并立刻推 `gap{session_id, from, to}`。丢最新而不是丢最旧，是因为丢最旧会制造"中间空洞"，驱动无法判断哪段连续；丢最新+`gap` 让驱动明确"从这里开始你缺了"。
4. **先补后推**：`observer.register{from_cursor}` 时，板子先从 store 回放缺口段并**标记 `replay=true`**，回放结束推 `synced{up_to_seq}`，之后才是实时帧；中间不重排。
5. **禁止轮询**：`session.list` / `board.state` 只用于**握手与重连校验**。任何"每秒问一次"的设计都不接受——它破坏顺序保证，并且会把 `LastActiveAt` 一直摸新，让空闲会话永远不被 LRU 淘汰（**轮询会污染淘汰策略**，这是最隐蔽的一条）。
6. **观察者按需裁剪**：`filter` 支持 `session_ids` 与 `project_root`；板子对无人观察的会话只维护索引，不积累推送缓冲。

**背压与慢驱动**：单观察者队列上限（默认 1024 帧 / 2MB 双阈值，先到先触发）；持续超限两轮 → 板子改推 `gap` 并关闭该观察者的实时流，要求其 `observer.register{from_cursor}` 重建（避免一个卡死的 GUI 拖垮板子）。

### 4.6 错误码

`VERSION_UNSUPPORTED` · `HUB_MISMATCH{expected, got}` · `HUB_UNREACHABLE` · `SESSION_NOT_FOUND` · `SESSION_BUSY{reasons[]}` · `LEASE_HELD{holder_upid}` · `EPOCH_STALE{current_epoch}` · `SURFACE_MISMATCH{want, got}` · `SITE_CONFLICT{holder_session}` · `SUBSESSION_LIMIT{limit}` · `CAPABILITY_MISSING{need}` · `QUEUE_FULL{observer}` · `HOST_UNREACHABLE{upid}`

### 4.7 一次完整时序（命令 → 推送 → 审批 → 结案）

```mermaid
sequenceDiagram
  participant D as Driver(gui/tui/bot/dot)
  participant B as Board(hub)
  participant H as Host(session)
  D->>D: 读 hub.endpoint.json
  D->>B: hello{expected_hub} + observer.register{from_cursor}
  B-->>D: welcome{hub_upid} + replay(若需) + synced
  D->>B: turn.on{session_id, client_msg_id, input}
  B-->>D: accepted{turn_id, seq}（仅受理）
  B->>B: 被淘汰？→ resume(epoch+1, spawn)
  B->>H: host.deliver{turn_id, input}
  H->>B: host.append{turn.started}
  B-->>D: push event{turn.started}
  H->>B: host.approval.open{decision_id, proposal}
  B->>B: pin(awaiting_approval)
  B-->>D: push event{attention.opened} + board_event{attention_changed}
  D->>B: interaction.answer{decision_id, option_id}
  B->>H: host.resolve{decision_id, option_id}
  H->>B: host.approval.closed{decision_id}
  B->>B: unpin(awaiting_approval)
  H->>B: host.append{turn.completed}
  B-->>D: push event{turn.completed}
```

---

## 5. 状态、Busy 判定、LRU 与唤醒

**会话状态**（板子视角）：

```
Dormant ──resume──> Starting ──registered──> Idle ⇄ Running
   ▲                                            │
   └──────────evict(drain→stop)─────────────────┘
                                     Crashed ──接管(epoch+1)──> Starting
```

**Busy 判定（决定"能不能淘汰"，全篇最容易做错的一处）**

| 情况 | Busy？ | 理由 |
|---|---|---|
| 回合进行中 `turn_active` | 是 | 淘汰 = 杀掉正在跑的 |
| 有后台作业（`bash_bg` 未收口） | 是 | 作业在宿主里跑 |
| 待拍板审批 `awaiting_approval` | 是 | 淘汰会让人正在看的决策点消失 |
| 有活子会话 | 是 | 级联终止会打断 teammate |
| 用户 pin | 是 | 显式意图优先 |
| `Idle` 且以上皆无 | 否 | 可淘汰 |

**淘汰顺序**：`host.drain` → 收 `host.drained{acked_seq}` 确认事件齐 → `host.kill` → `lease.release`（epoch+1，旧 UPID 作废）→ `State=Dormant` → 推 `board_event{evicted}`。

**唤醒顺序**：取 lease（epoch+1）→ `Spawn` + `host.register` → 从 store 读事件尾部窗口（沿用 `history_window` 口径）→ 未完成 item 标 `interrupted`（不假装成功）→ 驱动 `observer.register{from_cursor}` 续读。

**LRU 参数**：`MaxLiveHosts`（默认 4）与 `MaxIdleMinutes`（默认 15）先到先淘汰；`LastActiveAt` 只在**真实活动**时更新（回合起止、事件 append、命令、pin 变化）——**轮询不算**。

---

## 6. 里程碑（C0–C6）

> 依赖：C0/C1 可与 `session-process-split` 的 M0 并行；C2 依赖 M1；C3 依赖 M2；C4 依赖 M3；C6 依赖 M4。每条先写**红灯**。

### C0 — 契约与内存实现（1–2 天）
`contract/hub/` 消息形状 + 错误码 + `UPID`/`HubUPID`；`application/hub/` 接口 + 内存实现。
**判据**：UPID 四段唯一性；同会话第二个 `register` → `LEASE_HELD`；旧 epoch `append` → `EPOCH_STALE`；未知方法显式拒绝、未知字段忽略；`HubUPID` 缺 `boot_id` 时握手失败。

### C1 — Board 单进程版 + 发现（2–3 天）
`boot/hub` 壳 + 索引 + 路由 + endpoint 文件 + 单实例锁。
**判据**：第二个 hub 启动即退出且不覆盖 endpoint；驱动按 endpoint 连接并在 `expected_hub` 不符时收到 `HUB_MISMATCH`；hub 退出后 endpoint 被删除（再连得 `HUB_UNREACHABLE`）。

### C1b — 观察者推送（2 天，可与 C1 合并）
**判据**：两驱动同时观察同一会话，各自 `seq` 连续；慢驱动（故意不读）触发 `queue_full` 后收到 `gap` 且**不出现"中间空洞的假连续"**；带 `from_cursor` 重连得到 `replay → synced` 且无重复副作用；`session.list` 不被调用也不会漏状态（推送自足）。

### C2 — 宿主接入（2–3 天，依赖 M1/M2）
**判据**：`register → deliver → append → drain` 全链路通；`kill -9` 宿主后 30 秒内接管（epoch+1），时间线无空洞；未完成 item 标 `interrupted`。

### C3 — LRU 与唤醒（2–3 天）
**判据**：`Idle` 会话到期被淘汰并可 `resume` 恢复；5 条 Busy 原因各自有一条"不被淘汰"的测试；**一个只轮询 `session.list` 的空闲会话仍会被淘汰**（这条专门守 §4.5 规则 5）。

### C4 — 驱动接入（3–5 天，先 TUI 后 GUI，bot/dot 最后）
`boot/frontend_tui.go` 的 `tuiDependencies` 由"进程内指针"换成"经 hub 的远端端口实现"；端口切分不变（照抄 `assembly.Components` 的 owner 切分），禁止合并宽接口。
**判据**：TUI 与 GUI 同时观察同一会话快照/事件一致；任一端退出不影响会话；能力不足的驱动（bot 不能渲染 diff）得 `CAPABILITY_MISSING` 并被降级而非崩溃。

### C5 — 子会话树（2–3 天）
**判据**：subsession 各有唯一 UPID/pid 且 `session.list` 可见树形；父淘汰 → 子级联终止；超限 `SUBSESSION_LIMIT`；子事件带 `parent_upid` 且与父事件不交错。

### C6 — 常驻与恢复（2–3 天，依赖 M4）
**判据**：hub 与驱动全部退出再拉起，索引从 store 重建、`resume` 后时间线连续；hub 崩溃期间宿主自行跑完当前回合，恢复后事件补齐。

---

## 7. 反模式（明确不做）

1. **板子里做会话状态机**：第二份真相，与 store 事件流打架（`workunit-single-lifecycle-one-implementation.md` 的教训）。
2. **驱动轮询板子**：破坏顺序保证，且把 `LastActiveAt` 摸活 → 空闲会话永不淘汰。
3. **丢最旧帧**：制造中间空洞，驱动无法判断连续性。
4. **把 `accepted` 当"已开始/已停止"**：必须等 `turn.*` 事件。
5. **用 PID 当身份**（会话或板子都一样）：必须带 `StartedAt`；板子还要 `BootID`。
6. **子会话各自领租约**：父子双写者。
7. **扇出用无界队列**：慢驱动拖垮板子。
8. **对未知协议字段报错**：锁死向前兼容。

---

## 8. 开放问题（需拍板）

1. **hub 与 supervisor 是否同一进程**：建议先合一（一个 `seelex-hub` 既做板子又做宿主拉起器）。
2. **远端驱动（dot）的鉴权边界**：SSH 隧道只解决传输；"这个驱动能对哪些会话做什么"要落到权限面，不能"连上就放行"。
3. **事件流是否对外成协议**：内部 JSONL vs Thread/Turn/Item 三原语（与 `session-process-split.md` §6 同一问题）。
4. **`board_event` 的推送节流**：高频 `attention_changed` 是否需要合并窗口（避免托盘闪烁）。
