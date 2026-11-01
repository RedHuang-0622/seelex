# Busy 事实落盘：审批 + 后台作业上报口（wi-p4-busy-durable）

- 日期：2026-11-02
- 角色：host
- 上游：[`docs/arch/session-split-implementation-spec.md`](../arch/session-split-implementation-spec.md) §1 D14（五条 busy）、[`docs/2026-11-01-hub-lru/README.md`](../2026-11-01-hub-lru/README.md)（P3 busy 判定的来源表）
- 同源口径：[`docs/2026-11-01-hub-index-reindex/README.md`](../2026-11-01-hub-index-reindex/README.md)（**盘是真相，索引是派生**）
- 状态：**已落地**（判据 1–5 全绿，含 `go test -race`）

## 1. 三句话结论

1. `awaiting_approval` 与 `background_jobs` 这两条 busy 理由过去只活在 hub 进程内存里：一次重启就丢，LRU 于是把"其实还在等人拍板"的会话当空闲淘汰掉（决策点连同宿主一起收掉）。
2. 修法沿用索引重建的同一口径——**把事实写进会话自己的事件库（append-only），冷启动按 `contract/hub.OpenBusyFacts` 把未结案的那些折回来**；不新开第二套审批面，也不新开第二个存储。
3. `background_jobs` 顺带解决了第二个实报缺口：它过去只有 10s 一次的心跳快照这一条上报口，短于一个心跳周期的作业在控制板上完全看不见；现在作业的起/止走 `job.started` / `job.finished` 事件（先落盘、再推），3 秒的作业在窗口内可见。

## 2. 两个实报缺口与真因

| 缺口 | 真因 | 现在的事实来源 |
|---|---|---|
| 待批在重启后消失，LRU 把等审批的会话当空闲淘汰 | `host.approval.open/closed` 只改 `sessionBusyState.approvals`（内存），`clearBusy`/重启都会清掉 | 板在收到 open/closed 时**补写** `approval.opened` / `approval.closed` 进会话事件库；冷启动折叠回 `busyDurable` |
| 3 秒的短作业在控制板上完全看不见 | 唯一上报口是 `host.heartbeat.busy_reasons`（快照语义、10s 一次） | 宿主在作业起跑/收口时 `host.append` 一条 `job.started` / `job.finished`；板折进 busy 记账（心跳保留为**兜底**） |

## 3. 落点

| 面 | 文件 | 做了什么 |
|---|---|---|
| 契约 | `contract/hub/hostevents.go`、`contract/hub/timeline.go` | 新增四个 kind：`approval.opened` / `approval.closed` / `job.started` / `job.finished`（进 `HostEventKinds` 词表，否则 `Tail` 会把它们当"不属于时间线"的行过滤掉）；新增 `ApprovalEventPayload` / `JobEventPayload` 与纯函数 `OpenBusyFacts`（按落盘 seq 折叠未结案事实） |
| 板 | `application/hub/server/busy_restore.go` | `BusyRestoreReport` + `restoreBusyFacts`（冷启动扫索引 → 读时间线 → 折回 `busyDurable`）+ `appendBusyFact`（审批事实先落盘） |
| 板 | `application/hub/server/lru.go` | `sessionBusyState` 增 `jobs`；`busyDurable`（盘面重建的那一格，**不随宿主退场清空**）；`noteApproval` 镜像 durable、`noteJob`/`noteJobEvent`、`DurableBusyKeys` 读面 |
| 板 | `application/hub/server/hostlink.go` | `host.append` 的每一条事件同时折进回合与作业两格 |
| 板 | `application/hub/server/lru_rpc.go` | `host.approval.open/closed` 两条回执带 `durable` 位（**没落盘就如实说没落盘**） |
| 板 | `application/hub/server/methods.go` | `board.state` 增 `busy_restore{ran,journal,sessions,approvals,jobs,failures}` |
| 工具域 | `backend/tool/registry/job_lifecycle.go` | `JobEvent` + `Router.SetJobObserver`（锁外通知、panic 不伤执行体）+ `RunningJobsFor`（重连补报）；`beginJob` 的起跑与 `finish` 的收口各通知一次 |
| 装配 | `backend/engine/assemble/runtime*.go` | `Runtime.SetJobObserver` / `RunningJobsFor`（早于建表注册的观察者在建表时补挂） |
| 宿主 | `boot/sessiond_host.go`、`boot/sessiond.go` | `ReportJobStarted/Finished`（经 `host.append`）；`AfterRegister` 里接作业观察者并补报在跑作业；`BusyReasons` 接 `AsyncPendingFor`（心跳兜底） |

## 4. 四条内存态 busy 的处置

| 理由 | 现状 | 重开后的语义 |
|---|---|---|
| `awaiting_approval` | **已可从盘面重建** | "盘上还有一笔未结案的决策点"。宿主重启后若那笔调用已随进程消失，它仍显示为待批（等人结案），这正是"决策点不能被一次重启忘掉"的取向；结案路径仍是 `host.approval.closed` |
| `background_jobs` | **已可从盘面重建** | "有一个作业没报收口"。作业真实存亡由**新一任宿主**判定：它注册后经 `AfterRegister` 补报自己还在跑的作业，并在此后逐条报 `job.finished` |
| `turn_active` | 不落盘（刻意的） | 没结局的回合由**崩溃接管**补 `turn.interrupted` 结案（`contract/hub.OpenTurns`）。把它当 busy 重建会让一个死回合永远钉住会话——把"上一任没跑完"读成"正在跑" |
| `subsession_alive` | 不落盘（刻意的） | 子会话是那一任宿主的**进程**；宿主没了它就没有"在跑"这回事。重建一条 subsession_alive 等于对一个不存在的进程撒谎 |
| `user_pinned` | 本来就在索引行（人给的），跨重启保留 | 与本次改动无关，行为不变 |

## 5. 判据与实测

判据 1–4 的自动化版本：`application/hub/server/busy_durable_test.go`（真管道 + 真帧）；判据 4 的"真盘"版本：`boot/busy_restore_journal_test.go`（store 事件库 → 新实例读回）。

**判据 1（重启前后 board.state）**：

```
重启前 board.state: {"busy_count":1,"sessions":[{"session_id":"session-approval-durable",
  "upid":{...epoch:1...},"state":"active","busy_reasons":["awaiting_approval"]}],
  "busy_restore":{"ran":true,"journal":true,"sessions":1,"approvals":0,"jobs":0}}
重启后 board.state: {"busy_count":1,"sessions":[{"session_id":"session-approval-durable",
  "upid":{},"state":"active","busy_reasons":["awaiting_approval"]}],
  "busy_restore":{"ran":true,"journal":true,"sessions":1,"approvals":1,"jobs":0}}
```

**判据 2（推时钟过 idle 阈值仍存活）**：`推时钟 +30min 后 board.state: evictable=0 busy_count=1`，
`Evictions()` 为空、会话 state 仍是 `active`。

**判据 3（3 秒短作业）**：

```
3s 作业运行窗口内 board.state: {"busy_count":1,"sessions":[{...,"busy_reasons":["background_jobs"]}]}
作业收口后 board.state: busy_count=0
```

**判据 4（真盘重建）**：

```
真盘重建读数: {Ran:true Journal:true Sessions:1 Approvals:1 Jobs:1 Failures:[]}
  （session=session-busy-store approvals=[d-store-1] jobs=[bt-store-1]）
```

**判据 5（-race）**：

```
ok  ./application/hub              7.9s
ok  ./application/hub/server      57.2s
ok  ./backend/limit/accountwindow  3.0s
ok  ./backend/limit/approval       7.2s
ok  ./backend/limit/gate           7.7s
ok  ./backend/limit/overlay        6.3s
ok  ./backend/limit/policy         3.6s
```

`./boot/` 的 -race：新增的两条判据（真盘重建）+ hub/索引/endpoint 一族全绿（`ok ./boot 5.2s`）；
**既有的 `TestLru*`（真进程）在本机跑不出结论**——它们在 `hub_lru_test.go` 的客户端上只有 5s 的
读帧预算，而 -race 插桩后的 helper 进程在本机（GUI 常驻占 ~3800s CPU）启动+注册经常超过 5s，
表现为 `读帧超时 5s`。这不是本次改动引入的：**同一用例在基线提交（`git stash` 掉本轮全部改动）
上同样跑不完**（5 分钟无结果）。非 -race 下 `go test ./boot/` 全绿。

## 6. 还没做的（下一轮）

- **"盘上有未结案审批、但那一任宿主已经死了"的失效路径**：现在只能靠`host.approval.closed` 结案。要么把审批提案本身做成可重放的 durable 提案（HITL 设计的 `Proposal`），要么给驱动一条显式的"取消/作废决策点"（`interaction.answer` 仍未实现）。**不擅自自动结案**：静默失效会把"人漏看了一次拍板"变成无声事实。
- 审批事实目前只落盘、**不进推送流**（读面走 `board.state` / `session.list` 的 busy 理由）。驱动侧要"待批卡片"需要一条板级推送，属于 HITL 控制面的下一格。
