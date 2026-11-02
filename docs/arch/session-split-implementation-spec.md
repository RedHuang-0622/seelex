# 实施规格：Session 拆分 · 控制板 · 驱动 API · Infra 二进制（decision-complete）

> 状态：**唯一实施依据**。五份设计文档（`session-process-split.md`、`control-board-and-driver-api.md`、`infra-binaries-and-entries.md`、`hitl-control-plane.md`、`../research/2026-11-01-codex-residency-and-tray.md`）降为**背景与理由**；凡本文与它们冲突，以本文为准。
> 本文**没有待决问题**：所有分叉已在 §1 决策表定死。执行期遇到的实现细节按 §1 的取向就近裁决，不再回到"要不要"。

---

## 0. 怎么用这份规格

- **里程碑 P0–P6 串行**（屏障），里程碑内的工作项按 `depends_on` 并行。
- 每个工作项都有**判据**；判据不可满足就不要标完成（不写"基本完成"）。
- **红灯先行**：判据里的每一条，先写成会失败的测试/脚本，再实现。
- 每个工作项的交付 = 代码 + 判据证据（测试输出 / 脚本输出 / `git diff` 摘要）。

---

## 1. 决策表（已定，不再讨论）

| # | 决策 | 取值 | 理由（一句话） |
|---|---|---|---|
| D1 | 进程粒度 | **档 B**：`hub` 一进程兼任 supervisor + 控制板；会话 = 子进程 | 同时满足"写权唯一 + 客户端无状态"，内存与启动可控 |
| D2 | subsession | **复用 `seelex-sessiond` + `--role=subsession`** | 代码 99% 相同；独立二进制让构建/版本一致性成本翻倍 |
| D3 | teammate 装配参数 | `--plugin`（可重复）/ `--system-prompt-file` / `--tools-policy` / `--permission-group` / `--model-policy` / `--spec` | 逐一对应既有 `TeamMember` 字段，不新造语义 |
| D4 | 提示词传递 | **生产只走 `--spec` 或 `--system-prompt-file`（0600 文件，读完即删）**；`--system-prompt` 内联仅供调试且必须打警告 | argv 对同机进程可见、有 ~32KB 上限、引号/编码易坏 |
| D5 | 插件与权限 | `--plugin` **只收窄不放宽**（工具面 = 权限面 ∩ 插件面） | 仓库既有硬规则（`contract/dto/agentteam.go:113`） |
| D6 | 根目录入口 | **同一根 package 两次构建**：默认标签 → `seelex_tui`；`gui,desktop,production` → `seelex_gui`；产物名由 `go build -o` 决定 | Go 一目录一 `package main` 一 `main()` |
| D7 | 传输 | Windows 命名管道 `\\.\pipe\seelex-hub` / Unix `$XDG_RUNTIME_DIR/seelex-hub.sock`；**JSONL 帧**，`v=1` | 无需开放端口；可换成 stdio 而不改协议 |
| D8 | 事件流协议 | **本轮只做内部协议**，不做对外 Thread/Turn/Item 抽象 | 对外协议一旦发布就是长期负担 |
| D9 | 写权 | `Lease{SessionID, Epoch, UPID, ExpiresAt}`；**epoch 持久在 store**（每会话一行原子自增）；hub 启动时 `max(store, 内存)` 上浮 | 板子重启丢了 epoch 就会双写 |
| D10 | UPID | `{SessionID, Epoch, PID, StartedAt}`；HubUPID 加 `{InstallID, BootID, ProtoVersion}` | PID 会复用；机器重启后 PID 可能相同 |
| D11 | 存储多进程 | 强制 `limits.runtime.allow_multi_process=true`；**sessiond 只写自己那一个会话**；跨会话破坏性操作（淘汰/退役/保留/索引重建）**只由 hub 执行** | 存储已有双臂开关，纪律写在 `store/data_root_lock_multiprocess_test.go` |
| D12 | 同会话双写防护 | **只靠 lease + epoch（`EPOCH_STALE`）**，不靠文件锁 | 文件锁只管数据根级互斥 |
| D13 | LRU 参数 | `MaxLiveHosts=4`、`MaxIdleMinutes=15`；`LastActiveAt` 只在真实活动时更新；配置键用 **`runtime.max_live_hosts` / `runtime.max_idle_minutes`**（出厂值即上两数，落 `kernel/limit.RuntimeLimits`；**2026-11-02 已由 `wi-p3-store` 落地**：字段 `MaxLiveHosts`/`MaxIdleMinutes`、`DefaultMaxLiveHosts=4`/`DefaultMaxIdleMinutes=15`、取值面 `[1,64]`/`[1,1440]` 越界显式报错，见 `kernel/limit/limits_runtime_hosts_test.go`、`docs/2026-11-02-session-write-scope/README.md`） | 轮询不得算活动 |
| D14 | 不可淘汰的 5 条 | `turn_active` / `background_jobs` / `awaiting_approval` / `subsession_alive` / `user_pinned` | 淘汰会杀掉正在跑的活或让决策点消失 |
| D15 | 推送语义 | **观察者模式**：按会话保序、至少一次 + 客户端按 `(session_id,seq)` 去重、队满**丢最新**并推 `gap`、重连 `replay→synced`；**禁止轮询** | 丢最旧会造中间空洞；轮询会摸活 LRU |
| D16 | `turn.on/turn.off` 语义 | `accepted` 仅表示受理；真实起止以 `turn.started` / `turn.completed|interrupted` 事件为准；同 `client_msg_id` 幂等 | 否则驱动会把"受理"当"已停" |
| D17 | headless | 并入 hub 作 `driver_kind=debug`；旧 `SEELEX_HEADLESS_PORT` 默认关闭、**过渡两个版本周期后删除**；定向参数 `--provider/--worker/--surface/--record/--replay` | 消除"绕过 GUI 直连 Bridge"的第二真相 |
| D18 | 过渡启动器 | `dist/dev/seelex.exe`、`dist/seelex-gui-dev/seelex-gui.exe` 改为薄启动器（打印一行后 exec 新产物），**保留两个版本周期** | 不让脚本与快捷方式立刻断 |
| D19 | `Site` 策略 | 一会话一 worktree；会话结束**保留 7 天**（`limits.site.retain_days=7`），可读共享（`readonly`）允许多会话指向同一树 | 回看/回滚窗口与磁盘的折中 |
| D20 | `Surface` 迁移 | **禁止原地切换**；要换 = 新建会话 + 事件流交接 | 半途切执行面会让路径与凭据语义崩坏 |
| D21 | `--spec` 生命周期 | 读完即删，**`spec_hash` 写入会话首个事件** | 安全与可审计兼顾 |
| D22 | 孤儿治理 | Windows：hub 持有 **Job Object**（`KILL_ON_JOB_CLOSE`）；Linux `PR_SET_PDEATHSIG`；macOS kqueue。**P0–P5 只保证 Windows**，其他平台打警告不阻断 | 先保证主线平台确实不产僵尸 |
| D23 | 托盘 | 批次一（壳 + 单实例 + `--tray` 自启）随 **P4**；批次二（作 supervisor 客户端）随 **P6**；关窗时**有运行中会话必须二次确认** | 假驻留比不驻留更坏 |
| D24 | HITL | `Proposal` 扩字段 + 卡片（H0）→ diff 只读面（H1）→ checkpoint（H2）→ 账本（H3）→ 分级（H4）；**H2 必须先于任何"自动/主动"能力** | 先能撤，再放权 |
| D25 | 版本 | 四产物共享 `internal/buildinfo.Version`；协议版本唯一常量 `contract/hub.ProtoVersion`；不匹配 → `VERSION_UNSUPPORTED` | 版本漂移是最难查的一类故障 |
| D26 | `console/` | 保留独立入口，本轮不改 | 控制变更面 |
| D28 | 租约 TTL 与心跳 | `lease_ttl = 30s`、`heartbeat_interval = 10s`（= TTL/3），**不接受对端指定**；常量落在 `application/hub/server`（`LeaseTTL` / `HeartbeatInterval`） | 30s 同时是「崩溃→可接管」的最坏等待上界，与 `wi-p2-recover` 的「30s 内接管」判据是同一个数（于是接管不需要判活，D10 不必破例）；TTL/3 沿用 `store/root/data_root_lock.go` 的续租口径（`stale_after/3`，夹 10s–120s，10s 正落下限） |

---

## 2. 目标架构（终态）

```mermaid
flowchart TB
  subgraph Drv["驱动（命令 + 观察者推送）"]
    GUI["seelex_gui<br/>Wails + 托盘"]
    TUI["seelex_tui"]
    DBG["hub 内置 debug 驱动"]
    BOT["bot / dot（后续）"]
  end
  HUB["seelex-hub（pid+HupUPID）<br/>索引 · 路由 · 租约 · LRU · 观察者扇出 · 跨会话操作唯一 owner"]
  subgraph S["每会话一进程"]
    SH1["seelex-sessiond --role=session"]
    SS1["seelex-sessiond --role=subsession --spec …"]
  end
  ST[("store：事件/快照 + lease_epoch")]
  GUI & TUI & DBG & BOT -->|"pipe JSONL v1"| HUB
  HUB --> SH1
  SH1 --> SS1
  HUB --- ST
```

端到端验收链（P6 的总判据）：双击 `seelex_gui` → hub 自启 → `turn.on` 开一个会话 → 关掉 GUI → `turn` 继续跑完 → 重开 GUI 从游标续看 → `--tray` 自启只驻留托盘 → `kill -9` hub → 重启后会话 `resume` 且时间线无空洞。

---

## 3. 终态契约冻结项

只列**必须逐字实现**的形状（其余细节见 `control-board-and-driver-api.md`）：

| 项 | 冻结内容 |
|---|---|
| 帧 | 一行一条 JSON；字段 `v`/`id`/`method`/`params`/`result`/`error`；未知字段忽略、未知方法显式拒绝 |
| 驱动→板 | `hello` · `turn.on` · `turn.off` · `interaction.answer` · `session.create/resume/evict/pin/unpin/list` · `observer.register/ack/unregister` · `board.state` |
| 板→驱动 | `event` · `session_state` · `board_event` · `gap` · `replay` · `synced` · `error` |
| 宿主→板 | `host.register/heartbeat/append/approval.open/approval.closed/subsession.spawned/subsession.exited/drained/deregister` |
| 板→宿主 | `host.deliver/interrupt/resolve/drain/kill/lease_revoked` |
| 错误码 | `VERSION_UNSUPPORTED` `HUB_MISMATCH` `HUB_UNREACHABLE` `SESSION_NOT_FOUND` `SESSION_BUSY` `LEASE_HELD` `EPOCH_STALE` `SURFACE_MISMATCH` `SITE_CONFLICT` `SUBSESSION_LIMIT` `CAPABILITY_MISSING` `QUEUE_FULL` `HOST_UNREACHABLE` |
| 发现文件 | `<stateDir>/hub.endpoint.json` = `{pipe, pid, started_at, boot_id, proto_version, debug_endpoint?}`；原子写；hub 退出即删 |
| HITL 卡片字段 | `intent` `lineage` `touches{paths,commands,hosts,permissions}` `blast_radius` `reversibility` `rollback_plan` `evidence_refs` `cost` `idempotency_key` `expires_at`；缺项拒绝渲染"裸问题" |

---

## 3.5 实现锚点（已在仓内核实，2026-11-01）

| 事实 | 证据 | 对实现的影响 |
|---|---|---|
| 多进程开关的真实配置键是 **`runtime.allow_multi_process`** | `kernel/limit/limits.go:210`（`Runtime RuntimeLimits \`yaml:"runtime"\``），注释明写"打开需在配置里显式写 runtime.allow_multi_process: true" | P3 的判决与错误提示都用这个键名，不要写成 `limits.runtime`（那是 YAML 里的父级） |
| 根 package 双入口**已经在用 build tag**：`boot/frontend_tui.go` 首行是 `//go:build !gui` | `boot/frontend_tui.go:1` | D6 不是新做法，是既有做法的延续；`seelex_tui` 产物 = 默认标签构建 |
| 驱动端口表**按 owner 切分**且是编译期结构断言：TUI **10** 个端口、headless **17** 个端口、console 沿用同表 | `boot/frontend_tui.go:27`、`boot/frontend_ports.go:19` | P4 的远程化工作量 = **10 个**端口；P6 把 headless 搬进 hub = **17 个**端口。判据按端口数逐条计，不接受"整体等价"这种模糊结论 |
| `contract/hub`、`application/hub`、`infra/` 三处**都还不存在** | `Test-Path` 全 False | 无命名冲突；P0 可放心建目录 |
| `store/` 现有子目录（artifact/board/context/internal/memory/project/record/role/root/schedule/session/teamwork/workspace/workunit）**没有 lease 相关目录** | 目录列举 | epoch 落点由 `wi-p0-lease` 决定（倾向 `store/session` 内嵌 per-session 行，或新增 `store/lease`）；不论哪个，**不得新增第三个数据根** |
| 仓内**没有**单实例锁实现（`SingleInstance|CreateMutex|Global\` 全无命中） | grep 空结果 | hub 单实例锁（P1）与 GUI 单实例锁（P4）都要新写，没有既有件可复用；两条判据各自独立 |
| 数据根锁**已有一套成熟的存活判定**：`OwnerRecord{pid, owner_token, renewed_at,…}` + 心跳续租 + 陈旧判定（"pid 不存在 **或** 超期未续租"两条都成立才算活）+ `auto_recover=false` 默认不静默接管；Windows 用 `WaitForSingleObject`、unix 用 signal 0 | `store/root/data_root_lock.go:1-55`、`store/root/process_alive_windows.go` | **不要另造判活方案**：`wi-p0-lease` 与 P3 的租约沿用同一口径（owner_token + 续租年龄 > PID 单独判定，封死 PID 复用窗口）；`Lease` 里因此要加 `OwnerToken` 与 `RenewedAt` 两字段，`UPID` 只作人可读坐标 |
| `allow_multi_process=true` 时数据根锁**退化为诊断**：放行本进程、不持锁、不续租、Close 不删别人的锁 | `store/root/data_root_lock.go:11-13` | 这正是"失去跨进程写者串行化"的代价，**由 per-session lease + epoch 补上**（D11/D12）；P3 的判据必须验证"退化诊断态下同会话双写仍被 `EPOCH_STALE` 拦住"，否则等于没有防护 |
| 陈旧锁的接管由 `session_storage.lock.auto_recover` 控制，默认 false | `store/root/data_root_lock.go:41-43` | hub 常驻场景下不要默认打开 auto_recover（那是人做决定的事）；P6 的四级退出与拖盘退出判据不要依赖它 |
| **崩溃接管的判据已在仓内落地（2026-11-01，`wi-p2-recover`）** | `contract/hub/timeline.go`（`JournalEvent` / `OpenTurns`）+ `application/hub/server/recover.go`（`recoverAfterTakeover`）+ `application/hub/journal.go`（`EventJournal.Tail`） | 「未完成回合」只认**时间线**：`turn.started` 载荷带起跑期号、终止事件结案，接管方只补 `epoch < 本次授予` 的回合；不读 PID、不读 in-flight 文件。读面见 `docs/2026-11-01-session-crash-recovery/README.md` |
| **索引重建 + last_seq 回读已落地（2026-11-01，`wi-p3-reindex`）** | `application/hub/reindex.go`（`Reindex` / `StoreScanner` / `ReportedIndex`）+ `store/session_scan.go`（`SessionScanner`）+ `application/hub/push.go`（`Fanout.SeedSeq`）+ `boot/hub_index.go` | 冷启动扫数据根重建 `SessionIndex`，并把每会话**内容里的最大已落盘 seq** 灌成推送 seq 起点（只抬不降）；`last_seq` 读不出来的会话**不索引**（fail-closed），坏目录进 `board.state.index_errors` 且不拖垮其余。`SessionEntry` 因此增 `last_seq`。读面见 `docs/2026-11-01-hub-index-reindex/README.md` |

## 4. 里程碑与工作项（P0–P6）

### P0 — 契约与骨架（无前置）

| id | 角色 | 内容 | 判据 |
|---|---|---|---|
| `wi-p0-contract` | architect | `contract/hub/`：UPID/HubUPID/Lease/Observation/SessionEntry + 错误码 + `ProtoVersion` + JSONL 编解码；`application/hub/` 接口 + 内存实现 | 单测：UPID 四段唯一、HubUPID 缺 `boot_id` 失败、未知字段忽略/未知方法拒绝、错误码齐全 |
| `wi-p0-infra` | infra | `infra/hub/main.go`、`infra/sessiond/main.go` 薄 main + `boot/hub`/`boot/sessiond` 装配；`--version/--help/--health`；构建脚本加 4 产物 | `go build ./...` 绿；四产物 `--version` 一致；`infra/` 下无业务 import（脚本断言） |
| `wi-p0-lease` | host | `store` 的 `lease_epoch` 原子自增端口 + 查询；`application/hub` 的 LeasePort 实现骨架 | 并发 100 次 `Acquire` 只成功一个；重启后 epoch 继续单调 |

### P1 — 控制板核心（前置 P0）

| id | 角色 | 内容 | 判据 |
|---|---|---|---|
| `wi-p1-index` | infra | hub 会话索引 + 路由 + endpoint 发现 + 单实例锁 | 第二个 hub 启动即退出且不覆盖 endpoint；`expected_hub` 不符 → `HUB_MISMATCH`；hub 退出后 endpoint 删除 |
| `wi-p1-push` | infra | 观察者注册 + 分会话保序推送 + 背压丢最新 + `gap`/`replay`/`synced` | 两驱动同观察同一会话 `seq` 连续；慢驱动触发 `queue_full` 后收 `gap`；`from_cursor` 重连得 `replay→synced` 无重复副作用 |
| `wi-p1-lease` | host | lease 仲裁：`LEASE_HELD`/`EPOCH_STALE`，`lease_revoked` 下发 | 旧 epoch `append` 被拒；同一会话第二宿主注册被拒并报当前 holder |

### P2 — 会话宿主（前置 P1）

| id | 角色 | 内容 | 判据 |
|---|---|---|---|
| `wi-p2-host` | host | `sessiond` 主循环：`register/heartbeat/append/deliver/interrupt`，接既有 `EnginePort` | 无窗口下跑完一个完整回合；事件经 hub 推给观察者 |
| `wi-p2-sub` | host | `--role=subsession` + teammate 装配（`--plugin`/`--system-prompt-file`/`--spec`，读完即删 + `spec_hash` 入首事件） | teammate 装配生效（技能目录注入）；`--plugin` 无法放宽权限；缺失 `--parent-upid` 拒绝启动 |
| `wi-p2-recover` | host | 崩溃接管（epoch+1）+ 未完成 item 标 `interrupted` | `kill -9` 宿主后 30s 内接管；时间线无空洞；不假装成功 |

**P2 的隐藏成本（必须在 P2 里量出来，不许背着走）**：`boot.InitApplication` 现在要 **12 个依赖**（engine/runtime/plugins/sessions/skills/workspaces/events/approval/boards/rolePermissions/roleSessions/storePath），档 B 意味着**每个活跃会话进程各装一份完整 Service**，`MaxLiveHosts=4` 就是 4 份。所以 `wi-p2-host` 增加两条硬判据：

1. **冷启动装配耗时 ≤ 3s**（从进程启动到 `host.register` 发出），实测三组取中位数，贴数字；
2. **单宿主常驻内存 ≤ 350MB**（RSS，装完一个 Service + 空会话），实测并贴数字。

任一超限就**在 P2 里如实报告并给方案**（优先：把只读组件做成共享/懒加载，或把 `MaxLiveHosts` 降到 2），不得静默接受——否则 P3 的 LRU 参数（4 个宿主）会变成一句空话。

### P3 — 存储多进程与 LRU（前置 P2）

| id | 角色 | 内容 | 判据 |
|---|---|---|---|
| `wi-p3-store` | host | 强制 `allow_multi_process=true` + 只写自己 + 跨会话操作走 hub | 两 sessiond 并发写不同会话各 1000 条无污染；删别人会话被显式拒绝 |
| `wi-p3-reindex` | infra | **索引重建**：从 store 数据根扫描出会话目录与元数据，重建 `SessionIndex`（P1 只做了「create/register 填内存索引」，重启后索引为空）。**还必须把每会话的最大已落盘 seq 读回来作为新 seq 起点**——P2 实测发现推送 seq 与落盘 seq 是两套编号，hub 重启后同会话 seq 会从头重复，观察者按 `(session_id,seq)` 去重会把新事件当旧的丢掉 | 造 3 个会话目录（含已落盘事件）→ hub 冷启动 → `session.list` 立即返回 3 条且 `last_seq` 与盘上一致；重启后新事件 seq **严格大于**重启前最大值（逐条断言）；按 `from_cursor=重启前最大值` 重连只收新事件；单条损坏不让整体失败；100 会话重建 < 1s |
| `wi-p3-lru` | infra | LRU 淘汰/唤醒 + 5 条 busy 判定 | 5 条各一条"不被淘汰"测试；只轮询 `session.list` 的空闲会话**仍被淘汰** |
| `wi-p3-backpressure` | infra | 慢驱动隔离 + `QUEUE_FULL` + 二轮超限关闭实时流要求重注册。**2026-11-02 由 `wi-p3-backpressure` 落地**：连接写超时（`Options.WriteTimeout`，默认 5s，写侧 `boundedWriter` 给每次写系统调用设界）+ 超时即判「对端不读」（`PushWriteFailure` 记录 + 日志 → 摘订阅 → 断连，不再靠关连接兜底） | 卡死驱动不拖垮 hub；恢复后 `replay` 补齐。实测：5.045s 断开（上界 5s）、邻居 20 条 `max=2.19ms` 同期被堵 2.8s、`from_cursor` 重连 `replay{4..6}`、Shutdown 12ms 收完且无协程泄漏；见 `docs/2026-11-02-hub-backpressure/README.md` |

### P4 — 驱动接入 + 根入口 + 托盘批次一（前置 P3）

| id | 角色 | 内容 | 判据 |
|---|---|---|---|
| `wi-p4-remote-ports` | driver | 远端端口实现：`boot/frontend_tui.go` 的 `tuiDependencies` 换成经 hub 的实现（切分不变）。**2026-11-02 第一阶段由 `wi-p4-remote-ports` 落地**：新增 `driver/port`（只 import 标准库的端口 + 只读投影 DTO）与 `driver/hubclient`（`contract/hub` JSONL 上的实现，拨号/拆双工留在装配层），覆盖 3 个已有线上方法的端口（事件订阅 / `turn.on` / `turn.off`）+ `session.list`；`go list -deps ./driver/...` 传递闭包内无任何实现包。**未完成部分**：`tuiDependencies` 的切换被协议挡住——十个端口里 7 项没有线上方法（快照 / 历史翻页 / 补全 / 审批裁决 / 档位 / 队列 / 工具记录），其中 `interaction.answer` 只在契约表里、server 未实现；补法需扩协议并升 `contract/hub.ProtoVersion`，见 `docs/2026-11-02-driver-remote-ports/README.md` §3/§5 | TUI 全程可用；`go list -deps` 断言不再 import 引擎装配 |
| `wi-p4-gui-tray` | driver | GUI 接入 + 托盘壳（`energye/systray` 独立 goroutine）+ `SingleInstanceLock` + `StartHidden`/`--tray` + 关窗二次确认。**2026-11-02 由 `wi-p4-gui-tray` 落地**（已交给验收）：关窗语义按 D23 改为"托盘在 = 藏窗口、进程不退"，真退出只剩托盘`退出`一条路（与关窗共用 `closeCoordinator.drain`：拒新活 → 等 idle → 超时才取消 → 2s drain）；托盘没起来时关窗回落到旧语义（关窗即退出），避免"窗口藏了又一个托盘都没有"；"有活会话时确认"落在托盘状态行上而不是模态框（`OnBeforeClose` 里弹模态会阻塞主线程）。顺带补上 P3 实报的缺口：空闲收敛加**定时触发面** `Options.SweepInterval`（出厂 30s，`<0` 关闭），判据仍只有 `LastActiveAt + Busy + Limits`，定时器不写 `LastActiveAt`。见 `docs/2026-11-02-gui-tray/README.md` | 二次启动唤出首实例；`--tray` 无窗口；关窗有会话时不硬杀（等 idle，超时才取消）；无活会话关窗后进程存活且可从托盘/二次启动唤回；托盘"退出"走 `closeCoordinator`；零请求下定时扫描仍收敛且 `LastActiveAt` 不变。机器判据：`gui/tray_test.go`、`application/hub/server/sweep_timer_test.go`；托盘图标可见与"窗口被唤到前台"需人实机确认（本项未代跑 GUI） |
| `wi-p4-build` | infra | 4 产物到 `dist/bin/` + 过渡薄启动器 + post-commit 策略（hub/sessiond 每次重建，GUI 按需） | 干净检出跑脚本 → 4 文件齐；旧路径仍可启动并打印迁移提示 |
| `wi-p4-busy-durable` | host | **busy 事实落盘**（2026-11-02 完成，合并 `795fb627`）：`host.approval.open/closed` 与 `job.started/finished` 先落盘再内存记账，冷启动经 `contract/hub.OpenBusyFacts` 折回未结案的审批/作业；`registry.SetJobObserver` + `RunningJobsFor` 供重连补报；`board.state` 增 `busy_restore{...}` 供核对。**刻意不落盘**：`turn_active`（崩溃接管补 `turn.interrupted` 结案，当 busy 重建会把死回合读成"在跑"）、`subsession_alive`（那是那一任宿主的进程），理由写在 `application/hub/server/busy_restore.go` 头注 | 重启后 `awaiting_approval` 仍在且推时钟 +30min 不淘汰（`evictable=0 busy_count=1`）；3s 作业在板上可见；无 journal 时显式报 `TestBusyRestoreWithoutJournalIsExplicit`。**遗留**：孤儿审批无失效路径、审批事实不进推送流（转 P5） |
| `wi-p4-driver-read` | driver | **只读驱动面**（2026-11-02 完成契约/驱动/服务端三层，合并 `fcc88fc3`）：`contract/hub/read.go` 定义 `session.snapshot` / `session.history` 帧与 `InteractionView`（`ApprovalRequest` 的线上同形投影），两条纪律写进注释——limit 只取 `limits.history_window`、`before_seq` **含接缝行**（相邻页重叠 ≥1 行）；`ProtoVersion 1→2`（只因新增两个方法名）；`driver/port` + `driver/hubclient` 落三个读方法；server 侧 `read_rpc.go`，`interaction.answer` 校验选项后转 `host.resolve` | 三页 `p1=[216..255] p2=[177..216] p3=[138..177]` 相邻页末/首同一行；`accepted=true` 且宿主收到 `host.resolve`；旧客户端 `VERSION_UNSUPPORTED`。**判据 1/2/3 未达，已拆出下面两行**：真 hub 上读面仍 `METHOD_NOT_IMPLEMENTED`（`read_api=not_wired`），TUI 未切 |
| `wi-p4-store-reads` | driver | 承 `wi-p4-driver-read` 判据 3：store 侧 `SessionReads` 适配器，按 `row_seq` 反向取 `(before_seq-limit, before_seq]`（含接缝行），`hello.features.read_api` 从 `not_wired` 变绿。**2026-11-02 验收通过**：提交 `b862003b`（9 文件 +1118/−11）→ leader 按提交号 `--no-ff` 合并为 `0ddf1872`（`docs/2026-11-02-driver-remote-ports/README.md` 两侧都改，按并集解，来侧章节顺延为 §9） | 真 hub + 真 store 的 `session.history` 返回盘上数据（贴三页 `row_seq` 区间）；`session.snapshot` 能看到在开的那张审批卡的 question/options；相邻页重叠 ≥1（用例名）。**leader 复跑实测**：`read_api=wi-p4-driver-read history_window=200`；`snapshot → rows=200 区间=[56..255] title="盘上会话"`；`history 三页 p1=[216..255] p2=[177..216] p3=[138..177]`；`interaction{dec-disk-1 … options=[approve,deny]}` → `answer accepted=true → host.resolve → broker 同一裁决 → 结案后 interaction=nil`；`go build ./... = 0`、`./store/ -run TestSessionReads` ok 3.696s、`TestDriverReadsRealStoreOverHub` PASS。**遗留**：三遍 `readMessageHead`（`session_reads.go:156`、`history_resume_readers.go:34/:93`）未收敛 → 见 `wi-p4-read-latency`；`-race` 锁热点判据定性未定 |
| `wi-p4-tui-wire` | driver | 承 `wi-p4-driver-read` 判据 1/2：先建 `tui` 本地投影类型 → 改十个端口签名 → 改 `boot/frontend_tui.go` 十个绑定 → 改 5 个 tui 测试文件；**一次切完**，不许留"编译得过但跑起来是空"的中间态 | `go list -deps ./tui` 里 `application\|store\|backend` 包数 = 0（贴前后对比）；TUI 启动→列会话→进会话→翻历史→批一张卡→发一条消息全经驱动端口（贴帧来源）；`go build -tags gui ./... = 0` |
| `wi-p4-tui-swap` | driver | 承 `wi-p4-store-reads`（读面已真绿）：把 TUI 剩余六端口（Snapshot / History / Interaction / Submission / Lifecycle / Events）从 `boot/frontend_tui.go` 的本地实现切到 `driver/hubclient`，一次切完，不留"编译得过但跑起来是空"的中间态。前置：读面已在真 store 上可控（`0ddf1872`） | 逐端口贴"切前走谁 / 切后走谁"与真帧来源；`go list -deps ./tui` 的 `application\|store\|backend` 包数保持 0；TUI 实跑：列表→进会话→向前翻页可见更早内容且视口不错位→审批弹层能裁决→发消息有回应；`go build -tags gui ./... = 0` |
| `wi-p4-read-latency` | driver | 还 P4 读面带出的延迟债。**争议必须用证据定论**：`bteam-24` 报 `TestCommitNotBlockedByFullHistoryRead` 在 `-race` 下"只是抖动、同窗口 A/B 各 6/6 过"，而 leader 实测 `72.56 → 49.58ms`（预算 30ms）且基线 `f9af07a1` `-race` 下 **PASS（ok 9.233s）**。已定位疑点：一次 `pageAt` 走**三遍 `readMessageHead`**（`store/session_reads.go:156`、`store/history_resume_readers.go:34`、同文件 `:93`），head 含分片索引 | ① **两侧各跑 10 轮**给出耗时分布，先判定"抖动 vs 回退"，禁止只用一轮读数下结论；② `-race` 下 `go test ./store/ -run TestCommitNotBlockedByFullHistoryRead -count=1` → PASS 且额外等待 ≤30ms；③ **不得修改 `extraBudget`、不得改断言、不得加 skip 或 build tag**（基线能过，红线就在那儿），改了就视为未完成；④ 贴改动与"那 19.6ms 被谁吃掉"的证据；⑤ 非 `-race` 与 `-race` 两种口径都贴 ok 行 |

### P4 结束时已知的架构红灯（2026-11-02，leader 逐个比对基线后记录）

`go test ./contract` 的两条判据（`TestBM001FileSizeBudget` 文件预算、`TestBM005` 装配生产文件迁移归属）在 P4 结束时仍是红的。我按基线 `f9af07a1` 逐个核对过行数：**除 `async_exec.go` 之外全部是既有债**，不是本阶段引入。

| 文件 | 基线行数 | 现在 | 冻结预算 | 结论 |
|---|---|---|---|---|
| `backend/tool/registry/async_exec.go` | 1069 | 1095 → **958** | 1069 | **本轮引入**（busy-durable 的作业生命周期观察者 +26）。按红线「要长大先拆」处理：payload 类型与渲染/编码整块搬到 `async_payload.go`（152 行），只搬不改 |
| `backend/engine/assemble/runtime.go` | 1031 | 1036 | 1024 | 基线已超（1031 > 1024）；本轮 `jobObserver` 字段 +5 行使其更糟。未拆——它是一个巨型 struct + 构造函数，拆分风险大于收益，留作债 |
| `backend/engine/assemble/runtime_role_turn.go` | 800 | 800 | 783 | 既有债 |
| `backend/limit/policy/policy.go` | 564 | 564 | 545 | 既有债 |
| `backend/tool/worktree/worktree_manager.go` | 1438 | 1438 | 1153 | 既有债（超得最多） |
| `contract/ports.go` | 633 | 633 | 629 | 既有债 |
| `contract/protocol/state.go` | 1352 | 1352 | 1233 | 既有债 |

`TestBM005` 报的 `runtime_tool_epoch.go` 未登记迁移归属：该文件由 `6a118560 feat(context): 完成前缀 L1 与纪元持久化` 引入，基线上就没有登记项，属既有债；本轮 P4 未触碰该文件。

### 一条被实测推翻的判断：`TestCommitNotBlockedByFullHistoryRead` 不是回退，是**测量对负载漂移敏感**

`wi-p4-store-reads` 验收期间，leader 曾据一次单点读数（`72.56 → 49.58ms`，预算 30ms）判定"读面引入性能回退"，并把"修回绿"写进了 `wi-p4-read-latency` 的判据。**该判断经 A/B 交替实测后被推翻**，特此留痕。

方法：基线树（`f9af07a1`）与当前树（`0ddf1872`）**同一时间窗交替**跑 `go test ./store/ -run '^TestCommitNotBlockedByFullHistoryRead$' -count=1 -v -race`。

| 轮次 | 基线侧额外等待 | 当前侧额外等待 |
|---|---|---|
| 预备 | −13.43ms PASS | — |
| 1 | −54.74ms PASS | −21.45ms PASS |
| 2 | −26.89ms PASS | **+45µs** PASS |
| 3 | −29.66ms PASS | −20.86ms PASS |

两侧 **7 轮全过**。关键观测：**该用例自己报的"无竞争基线"在同一天内于 33.77 → 70.60ms 之间摆动（约两倍方差）**。

结论：这条判据的构造是「先测无竞争基线 → 再测并发读期间提交 → 比较两者差值」。**只要两次测量之间负载变了**（另一个 teammate 正在编译/跑测试），差值就会被算成正数，超过 30ms 即红。单点红**不足以证明回退**。

因此 `wi-p4-read-latency` 的重心已改为：① 两侧各 10 轮先给分布定性；② **仍做三遍 `readMessageHead` 收敛**（理由改为"白读两遍分片索引本身该修"，不再是"修回退"）；③ 若仍有红，问题在**测量方法假设负载平稳**，方案交 leader 拍板，**不得**改 `extraBudget`/断言/加 skip。

**记账纪律**：本轮唯一被我们撑破的是 `async_exec.go`，其余都是接手时就在的债。不擅自改预算表（那会让红线失去意义），也不为变绿去伪造迁移归属。

### P5 — HITL 控制面（前置 P4）

| id | 角色 | 内容 | 判据 |
|---|---|---|---|
| `wi-p5-proposal` | hitl | `contract.ApprovalRequest` 扩 §3 的十字段（必填或显式 `unknown`）+ 卡片式弹层（证据 / 选项 / 来由 / 超时默认不执行） | 缺字段契约拒绝；卡片可回答"做什么/凭什么/最坏如何/怎么撤" |
| `wi-p5-diff` | hitl | 只读 unified diff 通道（走既有 containment/敏感过滤/上限），审批卡与 review chip 共用 | 审批卡内直接看到 diff，无需先同意 |
| `wi-p5-checkpoint` | hitl | checkpoint：worktree ref + 会话 revision；一键回滚 | 误批后 10s 内退回批准前，`git status` 干净，回滚本身入账 |
| `wi-p5-ledger` | hitl | 决策账本（append-only）+ 看板"待你拍板"列（按最坏影响×不可逆排序） | 可导出审计清单；能回答"谁在什么信息下拍了什么板" |
| `wi-p5-approval-truth` | hitl | **承 P4 实报的三个缺口，把"审批事实"做成单一真相面**：① 审批事实当前**只落盘、不进推送流**（驱动侧待批卡只能 pull）；② 宿主侧 `host.approval.open` 尚无生产接线——`ApprovalBroker.SetObserver` 只有**单槽位**（已被 GUI 记账占用），需要**可叠加观察面**；③ hub 重启后待批投影**重建不出来**：`ApprovalEventPayload` 只带 `DecisionID`，重放后 `session.snapshot` 的 `interaction` 为空 → 需加可选字段并**升协议版本**（`ProtoVersion 2→3`，只加不删） | 待批卡**不用 pull 也能到驱动侧**（贴推送帧与订阅者读数）；GUI 与 hub 记账**同时**拿到 observer 通知（多槽位用例，贴两条各自收到的断言）；**杀掉 hub 重启后** `session.snapshot` 的 `interaction` 字段能重建出 question/options（贴重启前后的快照对比）；旧版本客户端握手得到 `VERSION_UNSUPPORTED`（有测试） |
| `wi-p5-orphan` | hitl | **孤儿审批的人工处置口**：盘上有未结案审批、而创建它的那一任宿主已死（`busy-durable` 只做到"重启后仍可见"，**刻意没做自动结案**——这是对的，不能把人的裁决替人做了）。需要一个人**看得见、点得动**的处置面：列出孤儿审批（带宿主 UPID / 创建时间 / 孤儿判定依据），提供"我已知悉、作废"与"这条仍有效、重新挂上"两条路，**处置本身进决策账本** | 造一份"宿主已死 + 盘上未结案"的现场可被**列出**（贴列表读数，含判定依据不是猜的）；作废后 `awaiting_approval` 消失且会话不再被它挡住；重新挂上后 `session.snapshot` 能看见这张卡；**两种处置都落账本**（贴账本行）；孤儿判定**不得**靠"时间到了就作废"这种静默过期 |

> 已落地（`wi-p5-orphan`）：协议 v4 新增 `orphan.list` / `orphan.dispose`，处置结论写入决策账本
> （`orphan_dispose` 条目，`void` / `reattach`）。实现与判据读数见
> `docs/2026-11-03-orphan-approval/README.md`。
### P6 — 常驻收口（前置 P5）

| id | 角色 | 内容 | 判据 |
|---|---|---|---|
| `wi-p6-headless` | infra | headless 并入 hub 作 debug 驱动 + `--provider/--worker/--surface/--record/--replay`；旧端口默认关 | §D17 三条判据；现有冒烟脚本改一行可跑 |
| `wi-p6-jobobject` | infra | Job Object（Windows）+ 四级退出语义 + 崩溃矩阵 | `kill -9` hub 后无孤儿；托盘退出先 drain；`seelex-hub stop` 幂等 |
| `wi-p6-tray2` | driver | 托盘作 supervisor 客户端（待拍板计数、运行会话数、日志入口） | 关窗后 webview 消失而 supervisor/host 仍在；托盘点击 300ms 内出窗 |
| `wi-p6-tui-knobs` | driver | **承 `wi-p4-tui-swap` 留下的四端口**：Completion / Effort / Queue / ToolRecord 至今**没有任何线上方法**（`contract/hub` 里找不到对应项），所以 TUI 切换时这四块刻意留进程内，并用 `SEELEX_TUI_HUB` 开关保留退路。本项先补协议（补全列表、档位切换、队列编辑、工具记录看板四条线上方法 + 必要的 `ProtoVersion` 递增），再把四端口切到 `driver/hubclient`，最后**删掉 `SEELEX_TUI_HUB` 开关与 `tuiLocalDependencies`**，让 `tuiDependencies` 成为唯一装配表 | 四条线上方法在 `contract/hub` 有定义且 `driver/port` + `hubclient` 各自实现（贴方法常量与实现点）；切完后 TUI 在**驱动形态**下补全列表能出、档位能切、队列能编、工具记录能看（贴帧日志四类各一条）；`SEELEX_TUI_HUB` 与 `tuiLocalDependencies` **已删除**（`rg` 结果为空，贴出来）；`go list -deps ./tui` 引擎包数保持 0；`go build -tags gui ./... = 0` |
| `wi-p6-accept` | verifier | 总验收脚本（§2 端到端链）+ 文档索引收尾 + 已知风险登记 | 脚本一键跑通；五份设计文档标注"实施规格见本文" |

---

### P6 前置：架构行数预算债（2026-11-02 在 `74c19c8b` 实测）

`contract/architecture_test.go` 的 `TestBM001FileSizeBudget` 在 HEAD 上仍红：6 个文件，合计需减 **456 行**。纪律不变——**不改预算表、不为变绿伪造迁移归属**，只能按"长大先拆"处理。

| 文件 | 行数 | 预算 | 超出 | 拆分落点（已探明，非猜测） |
|---|---|---|---|---|
| `backend/tool/worktree/worktree_manager.go` | 1438 | 1153 | **285** | 按关切分文件：场景（`beginScene` 56 / `knownRoots` 32 / `adoptFor` 31 行）、收尾（`finishOnce` 43）、清理与恢复（`pruneRoot` 34 / `Restore` 26）、查询（`IsUncommittedChanges` 30） |
| `contract/protocol/state.go` | 1352 | 1233 | **119** | `Clone*` 一族（行 1181–1352：`CloneSnapshot` 40 / `CloneTeamworkBoardView` 36 / `CloneRuntimeState` 32 / `CloneWorkTableBatches` 16 / `clonePlanNodes` 16 / `CloneWorkItems` 13）约 171 行，整块搬到 `state_clone.go` 即覆盖超额 |
| `backend/limit/policy/policy.go` | 564 | 545 | 19 | 小口：抽出规则表 / 常量块 |
| `backend/engine/assemble/runtime_role_turn.go` | 800 | 783 | 17 | 小口：抽出角色回合辅助函数 |
| `backend/engine/assemble/runtime.go` | 1036 | 1024 | 12 | 小口：抽出装配辅助；注意它本轮被改动推高，须**先止住再拆** |
| `contract/ports.go` | 633 | 629 | 4 | 小口：抽出一个类型块 |

同类债务还有一项：`runtime_tool_epoch.go` 的**迁移归属未在预算表登记**（`TestBM005*` 相关），需补登记而不是改预算。

**建议**：作为一件 `wi-p6-budget` 排进 P6——两处真拆（`worktree_manager.go`、`state.go`）+ 四件小口抽离；每处改完以 `go test ./contract/ -run TestBM001 -count=1` 转绿、并 `-count=1` 复跑被拆包的测试，不得靠调预算或加 skip 过关。

> 进度（2026-11-02）：`state.go` 的 `Clone*` 一族已整块搬到 `contract/protocol/state_clone.go`（提交 `4e35faec`，1352 → 1178 行，git diff 为 174 deletions / 0 insertions 的纯搬移），红灯由 6 个文件降为 **5 个，剩余需减 337 行**。

**计划缺陷（2026-11-02 记录）**：`p6-accept` 的屏障目前只写了 `depends_on: ["p5b-hitl-rest"]`，**没有 `p5-hitl`**。后果是 P5 首批（`wi-p5-proposal` / `wi-p5-orphan`）尚未完成时，P6 的闸门也可能被放行。当时团队有 4 件在跑、在编成员表无法可靠重建，整体 `replan` 的风险大于收益，因此**没有改计划**，改为 leader 手工守门：**P6 必须等 `p5-hitl` 与 `p5b-hitl-rest` 双双 done**。将来若重排计划，应把 `p6-accept.depends_on` 补成 `["p5-hitl", "p5b-hitl-rest"]`。

---

## 5. 总验收（P6 完成后一次性执行）

```text
1. scripts/build-dev.sh → dist/bin 四个产物，--version 全部一致
2. seelex_gui 首启 → hub 自启 → 会话创建 → turn.on 跑完一个回合
3. 关窗（有运行中会话）→ 确认框 → 会话继续 → 重开 GUI 续看无空洞
4. kill -9 hub → ps 无孤儿 sessiond → 重启 → 会话 resume，时间线连续
5. 开 6 个会话 → 超出 MaxLiveHosts 的空闲会话被淘汰 → resume 恢复成功
6. 待拍板会话在 15 分钟后仍不被淘汰（busy 判定）
7. 审批卡：证据 + 影响面 + 回滚方案齐全；一键回滚生效
8. 驱动断开 5 分钟再连 → replay 补齐且无重复副作用
9. `seelex-hub debug rpc --method board.state` 可用；127.0.0.1 无 headless 端口
10. go test ./... 与 node --test gui/frontend/dist/*.test.mjs 全绿
```

## 8. §3 增补：`ProtoVersion` 1 → 2（wi-p4-driver-read，2026-11-02）

**为什么升**：新增两个方法名 `session.snapshot` / `session.history`（驱动只读面）。
方法名是身份：旧板子认不出这两个名字，只能显式回错；让旧板子回一条空页等于让驱动
把"没读到"显示成"这个会话没有历史"。方法名字典一律**只加不删**（D25）：升 v2 当时是
**36 个**（历史口径，v1 的数，见 `contract/hub/version.go` 顶部版本史），v4 起是 40 个，
阶段 1 又加三个（`host.subsession.spawn` / `host.subsession.progress` /
`execution.subagent_list`），**现为 43 个**——总数以 `contract/hub/methods.go` 为唯一真相，
断言见 `contract/hub/hub_test.go:364`；帧字段与 13 个错误码同样零改动。

**`interaction.answer` 不是升版理由**：它从 v1 起就在方法表里，本轮只是把
"声明未实现"接到真的裁决路由（板 → `host.resolve` → 宿主审批 broker）。

**形状**（`contract/hub/read.go`）：

| 方法 | 参数 | 回执要点 |
|---|---|---|
| `session.snapshot` | `{session_id, limit?}` | `rows[]`（`row_seq`/`row_id`/`role`/`content`）、`window{limit,window_size,has_more,seam_found,next_before_seq}`、`interaction?`（待决项投影）、`state`/`title`/`generated_at` |
| `session.history` | `{session_id, before_seq?, limit?}` | 同上 `rows[]` + `window` |
| `interaction.answer` | `{session_id, interaction_id, option_id, client_msg_id?}` | `{accepted, interaction_id, option_id}`；受理 ≠ 生效（生效看 `host.approval.closed`） |

**两条窗口纪律**（写死在契约注释与 `NormalizeReadLimit` 里）：

1. limit 的上限与缺省**只有一处**：`limits.history_window`（出厂 200）。板子在回执里
   报 `window_size`，驱动不写死数字。
2. `before_seq` **含接缝行**：一页 = `(before_seq-limit, before_seq]`，下一页的最后一行
   就是上一页的第一行 → 相邻页必然重叠 ≥1 行，驱动永远有真实行可以钉视口
   （`docs/2026-09-11-session-history-paging-wheel` 那次整窗翻页丢锚点就是零重叠造成的）。


---

## 5.1 既有债的边界（影响第 10 条的口径）

`main` 在本次开工前**就不是全绿**：`go test ./contract/ -count=1` 有两条长期失败，与本次改动无关，**本轮不修**：

| 失败项 | 内容 |
|---|---|
| `TestBM001FileSizeBudget` | `backend/engine/assemble/runtime.go` 1031>1024、`runtime_role_turn.go` 800>783、`backend/limit/policy/policy.go` 564>545、`backend/tool/worktree/worktree_manager.go` 1438>1153、`contract/ports.go` 633>629、`contract/protocol/state.go` 1352>1233 |
| `TestBM005RuntimeAssemblyProductionFilesAreClassified` | `runtime_tool_epoch.go` 未登记迁移归属 |

处理口径（已定，D27）：

1. **不许调高 budget**——那条测试的意义就是"不许继续长胖"，改预算等于把架构闸门变成橡皮章（与 HITL 要防的"橡皮章审批"是同一类错）。
2. **不把六处重构塞进本规格**：`worktree_manager.go` 差 285 行是长期债，塞进来会把 P0–P6 的验收拖成不可交付。
3. **总验收第 10 条改判**：`go test ./...` 只要求**本次改动引入或触及的包**全绿（`contract/hub`、`application/hub`、`infra/...`、`boot/...`、`store/...`、`test/...` 与 P4/P5 触及的驱动包），上述两处既有失败**按原样记录在案**并单列跟踪。
4. **棘轮**：本次任何改动**不得让上述六个文件的行数增加**（`git diff --numstat` 逐条断言 ≤0），新增文件同样受现有 budget 约束。



- 对外 Thread/Turn/Item 协议、ACP 接入、插件市场（D8）。
- `bot` / `dot` 驱动实现（只留契约位）。
- OS 级沙箱、token/金额硬预算（是 HITL/A 轮的前置，但不属于本规格；**在 P5 之前不得开启任何自动执行档**）。
- 跨机部署、多租户、远端 hub。

## 6. 非目标（本轮明确不做）

- 对外 Thread/Turn/Item 协议、ACP 接入、插件市场（D8）。
- `bot` / `dot` 驱动实现（只留契约位）。
- OS 级沙箱、token/金额硬预算（是 HITL/A 轮的前置，但不属于本规格；**在 P5 之前不得开启任何自动执行档**）。
- 跨机部署、多租户、远端 hub。
- 既有债的六处文件瘦身与 `runtime_tool_epoch.go` 登记（见 §5.1，单列跟踪）。

## 7. 风险与回退

| 风险 | 触发信号 | 回退 |
|---|---|---|
| 单实例锁在 Windows 上失效 | 出现两个 hub | 加安装级命名 mutex 兜底；endpoint 保留 `pid+started_at` 双校验 |
| systray 与 Wails 抢主线程 | GUI 启动卡死 | 托盘降级为"仅菜单栏无图标"或延迟 500ms 再起；探针先行 |
| 多进程写 store 出新竞态 | 出现 `EPOCH_STALE` 之外的不一致 | 立刻回到 `allow_multi_process=false`（单进程模式），并把该会话的写入收归 hub 代理 |
| 事件流 schema 反复 | 契约单测频繁改 | 冻结 §3，先加字段不删字段；版本号 +1 即可 |
| 托盘驻留被误认为"会话安全" | 用户在运行中直接退出 | 二次确认 + 托盘菜单显示"运行中 N 个"；这一条不可省 |
