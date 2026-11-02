# subsession 三条线数据流契约（阶段 0 盘点与定死）

状态：**阶段 0 冻结稿**。只写文档，不改任何生产代码。
阶段 5 收口：版本面（一次 5 → 6）、四产物重建与阶段 1–4 各自判据的**证据索引见文末 §9**。
基线：`docs/2026-11-08-subsession-isolation/HANDOFF.md` §2 的代码基线 + 其后仅 `docs/` 提交（本轮开工 HEAD = `1d476d0b`）。
上游冻结文档：`docs/2026-11-08-host-query-channel/README.md`（板↔宿主请求/回执）、`docs/2026-11-08-driver-control-methods/README.md`（前端四端口）。

**行号会漂，本文每处引用都写成「函数名 + 行号」并列**；行号对不上时按函数名定锚，再自行复核。

> ### 读面口径纠偏（2026-11-02 决定；阶段 3 补记——先读这一段，别按下文的历史表述实现）
>
> 1. **`host.query` / `host.query_result` 已经被砍，代码里不存在**：`contract/hub/methods.go` 没有 `MethodHostQuery`；`contract/**`、`application/hub/server/**`、`boot/**` 里也搜不到这个字符串（只剩几处过时的**代码注释**）。§1.1 / §4.2 / §6.4 里凡是把它当"现有方案"的表述都是旧口径，**不要再实现**——不要为它补 pending 表、超时表、`op` 白名单。
> 2. **读面统一成「索引投影 + 推送增量」**：列表与详情读**同一份**索引投影（`contract/hub/board.go:203` `SessionEntry` 的可选 `subsessions` 摘要），由驱动方法 `execution.subagent_list` 取；摘要随 `host.subsession.progress`（宿主→板，push）增量维护。原来那条"有界无参走投影、随步骤增长走问答通道"的分界线**随 `host.query` 一起作废**。
> 3. **方法名总数以 `contract/hub/methods.go` 为唯一真相，现在是 43 个**（判据 `contract/hub/hub_test.go:364` 断言 43）。下文出现的"40"若指既有总数即为旧口径。
> 4. **`host.subsession.spawn`（板 → 宿主命令）的帧与 handler 仍在，但没有生产发送方**：方法名在 `contract/hub/methods.go:90`，并进 `BoardToHostMethods` 表（`:167`）；接收侧 `boot/sessiond_host.go:389` 的 `case contracthub.MethodHostSubsessionSpawnCmd` 是真 case（→ `spawnSubsession`），`contract/hub/hub_test.go:491` 与 `test/subsession_process_test.go` 都在用它。**它不是"已删"**；要删它是一个**独立工作项**（删方法名必须同步方法表计数 43、`hub_test.go` 的断言与那两条用例）。

---

## 0. 读数基线（先对齐计数，否则"只加不删"没有对象）

| 事实 | 现值 | 判据 |
|---|---|---|
| 协议方法名 | **43 个**（驱动→板 19 / 板→驱动 7 / 宿主→板 10 / 板→宿主 7） | 唯一真相 `contract/hub/methods.go`（常量块 `:8-91`，方法名只在那里声明）；四张表 `DriverToBoardMethods`(:105)、`BoardToDriverMethods`(:130)、`HostToBoardMethods`(:143)、`BoardToHostMethods`(:159)；判据 `contract/hub/hub_test.go:364` 断言 **43** |
| 协议错误码 | **13 个**，不多不少 | `contract/hub/errors.go:13-27`；判据 `contract/hub/hub_test.go:176` 断言 13 |
| ProtoVersion | **6**（阶段 5 收口态；阶段 1–4 期间为 5） | 唯一真相 `contract/hub/version.go` 的 `const ProtoVersion`，版本史在同文件顶部注释；升版口径见 §4.4，证据索引见 §9 |
| 本地拒绝码 | `UNKNOWN_METHOD` / `BAD_FRAME` / 等（不受"13 个"约束） | `contract/hub/errors.go:96` `NewUnknownMethodError`；`application/hub/server/server.go:33` `LocalCodeBadFrame` |

> **纠正上游文档的两处陈旧口径**（实现阶段不要再抄）：
> 1. 冻结文档与交接文件反复写的"既有 **36** 个方法名"是 **v1 的口径**（ `contract/hub/version.go:19-52` 版本史）：v2 加了 `session.snapshot`/`session.history`、v5 加了 `orphan.list`/`orphan.dispose`，到 v4 口径是 40；**阶段 1 又加了 `host.subsession.spawn` / `host.subsession.progress` / `execution.subagent_list`，现在是 43**（判据 `contract/hub/hub_test.go:364`，唯一真相 `contract/hub/methods.go`）。"一字不改"的对象是这 43 个字符串（其中阶段 1 之前就已存在的 40 个，这段时间一个字节都没动）。
> 2. HANDOFF §3 说"`contract/hub` 里没有 subagent/teammate 词汇"——**字面成立**（对 `contract/hub/*.go` 搜 `subagent|teammate` 零命中），但 subsession **生命周期**词汇早就有了：`MethodHostSubsessionSpawn/Exit`（`contract/hub/methods.go:54-55`）、`ErrCodeSubsessionLimit`（`contract/hub/errors.go:23`）、`SessionEntry.SubsessionCount`（`contract/hub/board.go:213`）。本次要做的是**给已有的生命周期方法加身份字段**，不是从零造词汇。

### 0.1 交接 HANDOFF §3 现状表逐条复核

| HANDOFF §3 的说法 | 复核结论 | 证据（自己打开确认过） |
|---|---|---|
| subsession 独立进程入口已建、无人调用 | **成立** | 常量 `boot/sessiond.go:21`；校验 `normalizeSessiond` `boot/sessiond.go:316`；全仓 `SessiondRoleSubsession` / `ParentUPID` 只命中 `boot/sessiond.go`、`boot/sessiond_spec.go`、`boot/sessiond_teammate.go`，**无任何 spawn 调用点** |
| subagent / teammate 全在父进程内跑 | **成立** | `backend/multiagent`、`backend/workunit` 下 `exec.Command` / `os.StartProcess` **零命中** |
| subagent 工具事件是进程内投影 | **成立** | 形状自述 `backend/multiagent/subagent/tool_events.go:14`；注入 `Runtime.SetSubagentToolCallback`（`backend/engine/assemble/runtime_node.go:57`，回调体 `:65`，由 `runtime_deps.go:85` 转入口）；装配根搬运点 `boot/app.go:434`；消费端 `Coordinator.HandleSubagentToolEventFor`（`application/execution/subagentview/coordinator.go:99`） |
| teammate 看板是进程内派生文件 | **成立** | `store/board/board.go:31` `TeamworkFile`；`store/board/markdown.go:11` `Markdown`；落盘 `store/board/board.go:312` `Append` / `:391` `ReadRows` |
| 生命周期已上报，但只有计数 | **成立，但有补充** | 上报点 `boot/sessiond_host.go:478 ReportSubsessionSpawned` / `:484 ReportSubsessionExited`；hub 侧 `application/hub/server/lru_rpc.go:300` / `:314` → `:339 bumpSubsessionCount`。**补充**：hub 的参数结构体其实早就预留了 `PID/Epoch` 字段（`lru_rpc.go:290-296`），但两端都没人填——宿主侧发的是自由 map 且只有 `sub_id`（`sessiond_host.go:479-481`）。它们是**死字段**，本次要填的就是它们 |
| `board.state` 只回会话级 | **成立** | 结果形状 `boardStateResult`（`application/hub/server/methods.go:183-201`，`Sessions []contracthub.SessionEntry` 在 `:185`）；handler `handleBoardState`（`:227`）里没有任何子代理维度 |
| `SessiondOptions` 已备齐启动参数 | **成立** | `boot/sessiond.go:41-68`；CLI 侧同名 flag `infra/sessiond/main.go:32-50`（`--role/--parent-upid/--kind/--role-name/--spec/--store/--session-id/--pipe-path/--state-dir`），帮助文本的完整调用形态在 `infra/sessiond/main.go:135` |
| 冷切换不变量别回退 | **成立（本轮不碰）** | `application/assembly/session_scope.go`；判据 `TestTwoRunningViewThirdThenSwitchedFinishesCold`。本文只写契约，阶段 1 起改动该路径时必须复跑 |

---

## 1. 三条线现状表

三张表，每行五格：**谁产生 / 谁消费 / 现在走什么 / 隔离后走什么 / 新增哪个方法**。每一格都指到具体 file:line，不留含糊措辞。

### 1.1 读面（父会话与前端「看」子代理）

| 谁产生 | 谁消费 | 现在走什么（file:line） | 隔离后走什么 | 新增哪个方法 |
|---|---|---|---|---|
| 子代理工具活动投影：`ToolEventState.SetCallback`（`backend/multiagent/subagent/tool_events.go:38`）→ `Runtime.SetSubagentToolCallback` 注入回调（`backend/engine/assemble/runtime_node.go:57`，回调体 `:65` 解析 owner 归属） | `Coordinator.HandleSubagentToolEventFor`（`application/execution/subagentview/coordinator.go:99`）投影进 Plan 节点；读面 `Coordinator.SubagentDetail`（`:205`）→ `application.SubagentDetail`（`application/application.go:78`）→ 单进程前端 `gui/bridge.go:473` | **进程内闭包**：装配根把观察值直接交给 components（`boot/app.go:434`）| **列表与详情走同一份索引投影 + 推送增量**：`contract/hub/board.go:203` `SessionEntry` 扩可选 `subsessions` 摘要，来源 = 子进程 `host.register` 的 `parent_upid` + `host.subsession.spawned`；摘要里的进度由 `host.subsession.progress`（宿主→板，push）维护。原来的"详情走 `host.query{op:"subagent.detail"}`"**已砍（2026-11-02 决定），代码里不存在，不要再实现** | **只有 `execution.subagent_list`**（驱动→板，§4）一个方法覆盖列表与详情；增量由 `host.subsession.progress` 推送。**不新开问答通道、不恢复 `subagent.detail` 这个 op** |
| 子代理树/实时增量：`LiveDispatcher.Subscribe`（`backend/multiagent/subagent/live_dispatch.go:191`）/ `HistoryPage`（`:228`）/ `Broadcast`（`:261`） | 同上进程内的前端读面（`contract/protocol/state.go:635` `SubagentDetail` 是快照里的那一格） | 进程内事件总线 + 快照 | 同上：**列表与详情都读投影**，逐帧增量**不单独**进协议，只由阶段 2 的 `host.subsession.progress` 维护同一份摘要（问答通道 `host.query` 已砍，所以"query 要不要流式"这个话题不存在，见上游 §10 只作历史稿） | 无（不新增流式方法） |

> **阶段 1 的硬事实**：子进程的宿主装配 `RunSessionAssembly`（`boot/sessiond_assembly.go:109`）**没有**注入 `SubagentToolCallback`（全仓只有 `boot/app.go:434` 一处注入）。也就是说隔离后的子进程**现在没有任何工具活动来源**——阶段 2/3 必须在 `RunSessionAssembly` 里补上这条接线，否则索引投影里的 `subsessions` 摘要没有可填的事实（`subagent.detail` 那个 op 已随 `host.query` 一起砍，不要指望它兜底）。

### 1.2 写探针（子 → hub 上报进度与状态）

| 谁产生 | 谁消费 | 现在走什么（file:line） | 隔离后走什么 | 新增哪个方法 |
|---|---|---|---|---|
| 父宿主上报"我名下起了一个子会话"：`SessiondHost.ReportSubsessionSpawned`（`boot/sessiond_host.go:478`），参数是**自由 map**：`{"upid": …, "sub": {"sub_id": …}}`（`:479-481`）；退出 `ReportSubsessionExited`（`:484`，`:485-487`） | `handleHostSubsessionSpawned`（`application/hub/server/lru_rpc.go:300`）→ `noteSubsession` + `bumpSubsessionCount(+1)`（`:308`，实现 `:339`）；`handleHostSubsessionExited`（`:314`）→ `bumpSubsessionCount(-1)`（`:320`）→ 索引行 `SessionEntry.SubsessionCount`（`contract/hub/board.go:213`） | **上行 call，只带 `sub_id`**；hub 侧结构体预留 `PID/Epoch`（`lru_rpc.go:290-296`）但无人填；解码只校验 upid（`decodeSubsessionParams` `lru_rpc.go:324`） | 同两个方法名，`sub` 里**加可选身份字段**（pid / role / parent_upid / work_item_id / kind，§3）；hub 按它登记子进程连接 + 写索引投影 | 生命周期：**不新增名字**（扩字段）；进度：**新增 `host.subsession.progress`**（宿主→板，push 上行） |
| 子进程自己的进度/工具步：**当前不存在**（隔离前工具活动只在父进程内，见 1.1） | hub 投影（索引行 + `subsessions` 进度摘要） | 无 | `host.subsession.progress`（单向事实，无回执，**不进** pending 表；本文没有 pending 表——`host.query` 已砍） | 同上 |
| 后台作业事实（对照面，不改）| 板子时间线 | `SessiondHost.ReportJobStarted` → `emit(HostEventJobStarted, …)`（`boot/sessiond_host.go:495`） | 不变 | 无 |

### 1.3 结果返回（子 → 父）

| 谁产生 | 谁消费 | 现在走什么（file:line） | 隔离后走什么 | 新增哪个方法 |
|---|---|---|---|---|
| 进程内 teammate 回合：`Runtime.RunWorker`（`backend/engine/assemble/runtime_teamwork.go:636`），产出经 `recordTeamUnitRoundOutput`（`:671`）与 `writeWorkerOutput`（`:676`，实现 `:740`） | 父侧作业执行体（`backend/multiagent/teamwork/executor.go:52` 之后的 settler）与人的收口读面 | **函数返回值 + 同进程落盘**：记录写侧 `teamUnitRecordWriter`（`backend/engine/assemble/workunit_team_records.go:85`）→ `storeworkunit.Writer.Save`（`store/workunit/store.go:238`）；终态 `Store.MarkTerminal`（`store/workunit/store.go:148`） | **子进程写自己那条记录，父在子进程退出后读**（§2 定死） | **无**（结果不经 hub） |
| 子代理会话记录：`SessionStore.Save`（`store/workunit/session_store.go:40`） | 主会话索引/恢复链（`SessionStore.List` `:71`、`Load` `:57`） | 同进程、父进程替子写 | 子进程自己写（同一包、同一文件名规则 `store/workunit/store.go:170` `FileName`） | **无**；只加**可选记录字段**（§2.2） |
| 看板投影（对照面，不改） | 人 | `store/board/board.go:31 TeamworkFile` + `markdown.go:11 Markdown` → `.seelex/board/BOARD.md` | 不变（仍由父会话派生） | 无 |

---

## 2. 「结果返回」定死：**(a) 子进程写 store，父进程在子退出后读**

结论唯一，不再保留 (b)。

### 2.1 落点包与形态

| 项 | 定死值 | 理由 |
|---|---|---|
| 包 | `store/workunit`（**不新建包**） | 它自述就是"node/subagent/teammate 会话记录的持久化 owner"（`store/workunit/README.md` §生态位）；宿主装配已经拿到它：`store/stores.go:33 WorkUnits *storeworkunit.SessionStore`，`boot/sessiond_assembly.go:136` 打开（`SessionScope(sessionID)`）并在 `:146` 挂到 runtime |
| 记录类型 | 沿用 `store/workunit.Record`（`store/workunit/record.go:60`），**新增一个可选嵌入块** `Record.Subsession`（新文件 `store/workunit/subsession.go`，类型 `store/workunit.SubsessionStamp`） | 记录本体已经覆盖状态/产出/错误/起止时刻，缺的只是"这条记录属于哪个子进程、哪件活"。**刻意不复用**线上的 `contract/hub.SubsessionIdentity`（§3.1）：落盘形状要能独立演进，改协议不该动数据文件 |
| SchemaVersion | **仍是 1**（`store/workunit/record.go:23`） | 新增字段全部 `omitempty`，老记录读回是零值；改版本号会强制所有读侧分支，收益为零 |
| 形态 | **单文件 JSON**，一子会话一文件：`sessions-json/<project>/session-<mainID>/subagents/<mainID>-<subID>.json`（目录名 `store/workunit/store.go:32 DirName`；文件名 `:170 FileName`；写入为原子替换 `storeroot.WriteAtomic`，`store.go:70`） | 结果是一条**终态事实**，不是事件流。单文件原子替换天然"要么上一版、要么这一版"，没有 jsonl 的半行/截断故障面；也不需要第二个尾部读游标 |
| 谁写 | 子进程自己（它持有 `st.WorkUnits`，`boot/sessiond_assembly.go:146`） | 一文件一写者；父只读。写权边界（`store/writescope.go:18 guardWriteScope`）管的是 storeEngine 的会话写，workunit 记录走自己的路径，不存在跨进程写竞争 |

### 2.2 记录形状（字段 / 谁填 / 何时）

| 字段 | 载体 | 谁填 | 时机 | 备注 |
|---|---|---|---|---|
| work item id | **新增** `Record.Subsession.WorkItemID` | 子 | 开跑前 | 不合并进 `Record.NodeID`：NodeID 是计划节点身份，teammate 的 WorkItemID 是编制身份（角色会话 ID = `<role>-<itemID>`，见 `backend/engine/assemble/workunit_team.go:67` 的 `teamUnitReadings.ID()`），两者不同源 |
| 子进程身份：`PID` / `Role` / `Kind` / `ParentUPID` | **新增** `Record.Subsession.{PID,Role,Kind,ParentUPID}` | 子 | 开跑前 | `Kind` 词表沿用 `backend/workunit.Kind`（subagent / teammate），与 `Record.Unit.Kind`（`record.go:50`）同词不同格：Unit 说"这一类单元怎么装配"，Subsession 说"这个进程是谁" |
| 子会话 ID | 既有 `Record.SessionID` | 子 | 开跑前 | 与 CLI `--session-id` 同一个值 |
| 状态 | 既有 `Record.Status` | 子 | 开跑 `running`；收口 `done`/`failed` | 词表 queued/running/done/failed（`store/workunit/store.go:142` 注释），不新增词 |
| 产出正文或引用 | 既有 `Record.Summary`（有界预览）+ `Record.ResultJSON`（结构化原样）；正文超限时只写**路径 + sha256** | 子 | 收口 | 复用现有 `writeWorkerOutput`（`runtime_teamwork.go:740`）的产品自有输出文件，不新造大对象通道 |
| 错误 | 既有 `Record.Error` + **新增** `Record.Subsession.ExitCode` | 子 / 父补记 | 收口 / 兜底 | 退出码是"为什么失败"里唯一不能靠文本复现的一格 |
| 起止时刻 | 既有 `Record.StartedAt` / `EndedAt` / `UpdatedAt` | 子 | 开跑 / 收口 | `MarkTerminal` 已经把 `EndedAt` 当终态标志（`store/workunit/store.go:148`） |

### 2.3 父进程读的时机：谁触发、在哪个事件之后

**唯一触发点：父进程 spawn 的那个 `exec.Cmd.Wait()` 返回之后。**

```
父：host.subsession.spawn 到达
  → exec.Command(seelex-sessiond, --role=subsession, --parent-upid=…, --session-id=…, --kind=…, --spec=<临时文件>)
  → ReportSubsessionSpawned(subID)            // boot/sessiond_host.go:478
  → err := cmd.Wait()                          // ← 唯一的"子已死"事实
  → record, readErr := WorkUnits.Load(projectID, mainSessionID, subID)   // store/workunit/session_store.go:57
  → 按 §2.4 判"写完 / 没写 / 写了一半"
  → ReportSubsessionExited(subID)              // boot/sessiond_host.go:484
  → 终态并进父回合结果
```

- **不是**"收到 hub 的 exited 回执之后再读"：那条回执是**父自己发的**，形成自证循环，且引入一次网络往返的决定性延迟。
- **不是**轮询 store：轮询会把"记录还没收口"误判成"失败"。
- 为什么以 `Wait()` 为界成立：文件是原子替换的（`store/workunit/store.go:70`），进程死后再读，读到的必然是一份完整 JSON——不会读到写一半。

### 2.4 失败 / 超时路径（"还没写完" vs "写失败了"怎么区分）

**唯一判据：`Status` 是否已是终态且 `EndedAt` 非零**（子进程只在收口时写终态，`store/workunit/store.go:148` 的语义）。

| 现场 | 判据 | 父怎么办 |
|---|---|---|
| 子进程还活着 | `Wait()` 未返回 | **不读记录**。读到的 `running` 只表示在跑，不代表失败 |
| 子进程已死 + 记录**不存在**（`ErrNotFound`，`store/workunit/store.go:78` 包装） | `Wait()` 返回 + `Load` 返回 `ErrNotFound` | 子崩在"写出第一份记录之前"（读 spec、装配、注册阶段）。父**补写**一条最小终态：`Status=failed`、`Error="子进程在写出结果前退出(exit=…)"`、`EndedAt=now`。用 `Write`（`store/workunit/store.go:51`）而**不是** `MarkTerminal`——后者按设计对不存在的记录显式报错（`:148` 注释：终态是证据，不许凭空造记录） |
| 子进程已死 + 记录 `Status=running` | `Wait()` 返回 + `Load` 成功 + 非终态 | 子写了"开跑"没写收口（被杀/崩溃）。父用 `MarkTerminal` 补终态：只改 `Status/Summary/Error/EndedAt`，身份栏一个字不动（该函数的既有纪律） |
| 超时（work item deadline 到期） | 父侧计时器 | 先 kill 子进程 → `Wait()` → 落进上面"已死"两行之一。**超时不另开数据面**，它就是"没写收口"的一种原因 |
| `Write` 失败（磁盘满/权限） | `Load` 返回 IO 错误（**不是** `ErrNotFound`） | 按环境故障处理：父把该子会话终态记为 failed 并在父回合里显式报错（不许静默当成功）。这一类与"子没写"必须分开——前者是存储层坏了，后者是子没跑到 |
| 父崩 | 记录已在盘上，子进程继续写自己那份（一文件一写者） | 父重启后由 `SessionStore.List`（`store/workunit/session_store.go:71`）或 hub 索引找回；重放 = 重读文件，**不需要任何一方重放帧**。这就是选 (a) 的核心理由 |

### 2.5 为什么否掉 (b) 直连（一句话）

**不可重放 + 父崩就丢 + 板子变中转站**：结果只活在一次帧里，读第二遍就没有；接收端（父）是唯一持有者，它崩了结果随进程消失；而让大对象穿过网关，等于把"板子挂了结果就丢"变成新的故障面，违反"hub 是网关不是引擎"。

---

## 3. `host.subsession.spawned` / `host.subsession.exited` 载荷定死：**加可选身份字段**

### 3.1 判定

**加可选身份字段，不新开方法。** 名字不变（`contract/hub/methods.go:54-55` 一字不改），只扩载荷。

落点：新增 `contract/hub/subsession.go`，导出

```go
// SubsessionIdentity 是子进程的身份那一段（全部可选：老宿主不带，老板子忽略）。
type SubsessionIdentity struct {
    SubID      string `json:"sub_id,omitempty"`       // 稳定标识（已有）
    PID        int    `json:"pid,omitempty"`          // 已有字段（lru_rpc.go:293）终于有人填
    Epoch      uint64 `json:"epoch,omitempty"`        // 已有字段（lru_rpc.go:294）
    Role       string `json:"role,omitempty"`         // sessiond --role-name / 角色名
    Kind       string `json:"kind,omitempty"`         // subagent | teammate（backend/workunit.Kind 同词）
    ParentUPID string `json:"parent_upid,omitempty"`  // 父宿主完整 UPID（子进程 register 时同一事实）
    WorkItemID string `json:"work_item_id,omitempty"` // 这件活是谁
}

type HostSubsessionParams struct {
    UPID contracthub.UPID `json:"upid"`
    Sub  SubsessionIdentity `json:"sub,omitempty"`
}
```

两端共用这一份：宿主侧把 `boot/sessiond_host.go:479-481` / `:485-487` 的**自由 map** 换成它（encode）；hub 侧把 `application/hub/server/lru_rpc.go:290-296` 的**匿名 struct** 换成它（decode）。今天两端各写一遍自由形状，是这类字段最典型的漂移源。

### 3.2 向后兼容论证

| 组合 | 行为 | 为什么安全 |
|---|---|---|
| 老宿主 → 新板子 | 老宿主只发 `{"sub":{"sub_id":…}}`，新字段全部空缺 → `SubsessionIdentity` 零值 | `decodeSubsessionParams`（`lru_rpc.go:324`）只校验 `upid`，不校验 `sub`；hub 见身份为空只跳过"登记子进程"，照旧 `noteSubsession` + `bumpSubsessionCount`（与 `lru_rpc.go:300-320` 现行行为逐字等价），**不报参数错** |
| 新宿主 → 老板子 | 老板子 `DecodeParams` 到它的匿名 struct，JSON 未知字段按 `encoding/json` 默认忽略 | 计数与 busy 判定一路不变；代价只是老板子读不到身份 = 读面没那么丰富，**不改任何判定** |
| 新宿主 → 新板子 | 全字段可用 | 列表投影与详情路由都成立 |

### 3.3 反证：为什么这次不新开方法（不许含糊两可）

1. **新名字在旧板子上必然报错**：`contract/hub/errors.go:96` `NewUnknownMethodError` → `UNKNOWN_METHOD`。于是"老板子 + 新宿主"这个**最常见的组合**，会把一次正常的生命周期上报变成错误噪声，而计数事实在旧语义里完全成立。
2. **spawned/exited 是同一件事的两个端点**：拆成四个名字后，"哪个才是真生命周期"变成运维判断题，而 board 还要按两套去重。
3. **协议既定的走法就是"只加字段"**：`contract/hub/version.go:19-52` 的 v3/v4/v5 三次都是"加可选字段 + 加方法名"，字段缺席一律按"事实在但投影不全"处理，从不降级也不报错。本次照同一把尺。

### 3.4 语义边界（不许顺手改坏）

- `SubsessionCount` 仍由 ±delta 维护（`application/hub/server/lru_rpc.go:339`），**身份字段不参与计数**。
- 同一 `(session_id, sub_id)` 重复 `spawned` 只更新身份、不再 +1（hub 侧按 sub_id 去重），否则索引计数会被重投放大。
- `exited` 不带身份也合法（老宿主），此时按 `sub_id` 移除。

---

## 4. 方法名总清单（本阶段一次定名）

### 4.1 本次新增（三个名字，一次定死）

| 方法名 | 方向 | target | 幂等 | 载荷类型放哪个文件 | 错误码（只能取 13 个） |
|---|---|---|---|---|---|
| `host.subsession.spawn` | 板 → 宿主 | `session`（缺省；被派生的是这个会话的子进程） | **否**（它真的起一个进程） | `contract/hub/subsession.go`：`HostSubsessionSpawnParams` / `HostSubsessionSpawnResult` | `SUBSESSION_LIMIT` / `SESSION_NOT_FOUND` / `HOST_UNREACHABLE` / `CAPABILITY_MISSING` |
| `host.subsession.progress` | 宿主 → 板 | `subsession`（载荷内 `sub_id` 定） | **是**（按 `(sub_id, seq)` 去重；重复只是重复事实） | `contract/hub/subsession.go`：`SubsessionProgress` | 无回执错误；帧畸形 → 本地 `BAD_FRAME`（`application/hub/server/server.go:33`，不是协议码） |
| `execution.subagent_list` | 驱动 → 板 | `session` | **是**（纯读） | `contract/hub/subsession.go`：`SubagentListParams` / `SubagentListResult` | `SESSION_NOT_FOUND` |

`host.subsession.spawn` 的载荷要点（形状细节在阶段 1 落地时补，但字段先定）：

```jsonc
{"session_id":"ws_xxx_1","work_item_id":"wi-p4-tui-swap","kind":"teammate",
 "role_name":"arch","sub_session_id":"arch-wi-p4-tui-swap",
 "spec":{"…": "内联 spec JSON，≤256KiB"},   // 父落临时文件、子读后即删（§5.5）
 "deadline_ms":0}                            // 0 = 不限；>0 由父侧计时，超时走 §2.4
```

- **谁判 `SUBSESSION_LIMIT`**：**hub 在 `host.subsession.spawn` 入口判**。只有它手里有会话级计数事实（索引行 `SessionEntry.SubsessionCount`，`contract/hub/board.go:213`）；父宿主只有"自己起了几个"。`boot/sessiond_teammate.go:247` 的注释已经把这条界线写清了（"本包没有 spawn 路径，凭空判一个数就是自造一份计数"）。
- 父宿主只做三件事：`exec` 起进程、上报 `spawned`（`boot/sessiond_host.go:478`）、`Wait` 后读结果并上报 `exited`（`:484`）。
- **现状复核（阶段 3）**：`host.subsession.spawn` 的**帧与 handler 都在**——方法名 `contract/hub/methods.go:90`，并进 `BoardToHostMethods` 表（`:167`）；接收侧 `boot/sessiond_host.go:389` 的 `case contracthub.MethodHostSubsessionSpawnCmd` 是真 case（→ `spawnSubsession`，`:603`）。**但没有任何生产发送方**：`application/hub/server` 里没有它的处理器，也没有调用点（`test/subsession_process_test.go` 的判据 1/2 正钉着这个缺口）。所以它**不是"已删"**：要删它（或补发送方）都是**独立工作项**，删方法名必须同步方法表计数（43 → 42）、`contract/hub/hub_test.go:491` 的断言，以及 `test/subsession_process_test.go` 那两条用例。

### 4.2 冻结文档里已有、本次**沿用不改名、不重复定义**

| 名字 | 性质 | 出处 |
|---|---|---|
| ~~`host.query`~~ | **已砍（2026-11-02 决定），代码里不存在，不得实现**：`contract/hub/methods.go` 无 `MethodHostQuery`，`contract/**`、`application/hub/server/**`、`boot/**` 全无该字符串。读面改由 `execution.subagent_list` 读索引投影 + `host.subsession.progress` 推送增量承担 | 本文件 §1.1 / §6.4；上游 `docs/2026-11-08-host-query-channel/README.md` 只作历史稿 |
| ~~`host.query_result`~~ | **同上，已砍，不得实现** | 同上 §3.2（历史稿） |
| ~~`subagent.detail`~~ | **同废**：它只是被砍通道 `host.query` 的一个 `op`，从来不是方法名；不要再实现，也不要新开同名方法 | 同上 §4.3（历史稿） |
| `suggest.list` / `queue.recall` | **作 `op` 已废**（随 `host.query` 一起砍）；作为**驱动方法名**仍按下一行成立，它们的落地路径需独立工作项重定，本文件不代答 | 上游 §4.3 / `docs/2026-11-08-driver-control-methods/README.md` §2.2 B3 / B5 |
| `execution.tool_record` / `policy.switch_effort` / `host.switch_effort` / `suggest.list` / `queue.reorder` / `queue.recall` | 方法名（前端四端口 8 个里除 B1/B2 的 6 个）。**注意**：(a) `suggest.list` / `queue.recall` 原本"既是 op 名又是驱动方法名"，`op` 那一侧作废，方法名那一侧保留；(b) 这 6 个字符串**现在不在** `contract/hub/methods.go` 里（43 个里没有它们），仍属冻结稿待实现项，别把它们算进当前计数 | `docs/2026-11-08-driver-control-methods/README.md` §2.1 / §2.2 |

### 4.3 命名裁定（写下来就是依据，别实现时再吵一次）

1. **`subagent.detail` 作废，不要实现**。它只是已砍的 `host.query` 白名单里的一项 `op`，从来不是方法名；现在详情由 `execution.subagent_list` 读索引投影承担，**不新开同名方法，也不恢复这个 op**——否则同一个能力又会冒出第二条语义不同的路径。
2. **本次不用 `host.subagent.progress`**（上游 `docs/2026-11-08-host-query-channel/README.md` §8.1 的示例名，原文带"等"字，未冻结）。定名为 **`host.subsession.progress`**：与已有的 `host.subsession.spawned/exited`（`contract/hub/methods.go:54-55`）同族，"子会话报自己的进度"与"子会话生命周期的两端"是同一批事实。方法名是身份，不能一年后再说一次。
3. **驱动侧读面用 `execution.*`**（与 `execution.tool_record` 同族），不用 `session.*`：后者已经专指会话本身（`session.list/snapshot/history/create/resume/evict/pin/unpin`），子代理读面不是会话读面。
4. 方向 + 族 + 名词三段式，逐字实现；`methods.go` 的常量名 = `MethodHostSubsessionSpawnCmd`（注意与已有 `MethodHostSubsessionSpawn = "host.subsession.spawned"` **区别开**——这是本文最容易写错的一格）、`MethodHostSubsessionProgress`、`MethodExecutionSubagentList`。

### 4.4 版本与"只加不删"

- **ProtoVersion 在阶段 5 一次升到 6（已完成）**：阶段 1–4 期间 `contract/hub/version.go` 的 `const ProtoVersion` 始终是 **5**（本文的三个新名字与 §3 的可选字段只记在文档里，不动版本号）；阶段 5 把它们收进 **一次 5 → 6**，不按名字分别升版。理由同 `contract/hub/version.go` 顶部版本史的既有尺子——只因为有新方法名；不给现场造第二档版本。**口径以常量与 `contract/hub/methods.go` 为唯一真相**：升版后方法表若有增减，以 `contract/hub/hub_test.go:364` 的计数断言为准，不靠本文的数（原文计划把 `docs/2026-11-08-driver-control-methods/README.md` 那 6 个前端方法名并进同一次升版；它们若未进表，v6 就只收本文这三个名字与 §3 的可选字段）。
- **只加不删**：既有 **43** 个方法名一字不改（唯一真相 `contract/hub/methods.go` 的四张全表；判据 `contract/hub/hub_test.go:364` 断言 `len(seen) != 43` 即红）。**注**：本节早先写的"既有 40 个 / `hub_test.go:357`"是阶段 1 之前的旧口径，已作废——40 是 v4 的数，阶段 1 加了 `host.subsession.spawn` / `host.subsession.progress` / `execution.subagent_list` 三个，现在是 43。`contract/hub/errors.go:13-27` 的 **13 个错误码不多不少**（判据 `hub_test.go:176`）。本文所有变化都是"加"：**一个新错误码都不加**，需要表达"队列里没有这一项""未知 op"等新语义时一律复用既有码（`CAPABILITY_MISSING` + remedy），这是上游文档 §5 未决项 1 的同一取向。
- `hello` 回执的 `implemented_methods` 会自动跟着方法表走，驱动按它探测能力，不要靠"试一下报不报未实现"。

---

## 5. 递归深度闸的跨进程方案

> ### 5.0 不变量（阶段 2 / 3 / 4 抄这一条，不要抄下面的历史表述）
>
> `SEELEX_SUBSESSION_DEPTH` 的值 = **本进程有几层 subsession 祖先**。
> 它不是"本进程是第几层"，也不是"本进程的层数"——两种说法都差 1，会把闸关死（§5.5）。
>
> - `depth == 0` ⇔ 本进程是**第 1 层 subsession**（有父）**或**顶层 session（无父）。这两者在这一项上不可区分，
>   区别只在 `Role`（`SessiondRoleSession` / `SessiondRoleSubsession`，`boot/sessiond.go:21`）。
> - `depth >= 1` ⇔ **拒绝**（`normalizeSessiond` 里 `subsessionDepth() >= 1` 即拒，`boot/sessiond.go:392-401`；
>   只对 `Role == subsession` 判，顶层 session 不受这一项约束）。
> - 累加公式（唯一累加点在 spawn 侧）：`子深度 = 本进程祖先数 + (本进程是 subsession ? 1 : 0)`。
>
> 任何"无条件 `+1`"的写法都违反这条不变量。反例链与教训见 §5.5。

### 5.1 现状（阶段 0 读数；阶段 1 已按 §5.2 修正，见本节末注）

| 位置 | 事实 |
|---|---|
| `boot/sessiond_teammate.go:44` | `subsessionDepthEnv = "SEELEX_SUBSESSION_DEPTH"`（注释写清了为什么用环境变量：spawn 时天然继承，不信 argv 里的自称） |
| `boot/sessiond_teammate.go:47-57` | `subsessionDepth()`：空 → 0；**读不懂 / 负数 → 0** |
| `boot/sessiond.go:133-139` | `Serve()` 里 `os.Setenv(subsessionDepthEnv, itoa(subsessionDepth()+1))`——本进程把自己写成"更深一层" |
| `boot/sessiond.go:319-327` | `normalizeSessiond`：`subsessionDepth() >= 1` **即拒绝**（错误文案"需要更深的分工请回父会话派生"） |

所以阶段 0 时的闸语义是：**最多一层，且任何 subsession 不得再派生**。

> **阶段 1 之后的实际状态（上表只作历史读数，别照抄）**：
> - `Serve()` 里那段 `os.Setenv` **已删**——`boot/sessiond.go:133` 现在是"禁止写这一项"的注释（理由见 §5.3）。
> - 唯一累加点在 `childEnv`（`boot/subsession_spawn.go:575-579`），但它写的是 `subsessionDepth()+1`，即 **§5.2 要纠正的错误口径**；症状见 §5.5。
> - `subsessionDepth()`（`boot/sessiond_teammate.go:65-77`）已改成 **fail-closed**：读不懂 / 负数 → `subsessionDepthUnreadable`（`:58`，值 1），失效方向朝"少起进程"。

### 5.2 定死：唯一累加点在 spawn 侧，口径是"祖先数 + 自己是否 subsession"

```
spawn 侧（父）构造子进程环境：
  env := dropKey(os.Environ(), "SEELEX_SUBSESSION_DEPTH")        // 剔除继承来的同名项，避免重复键
  env  = append(env, "SEELEX_SUBSESSION_DEPTH=" + itoa(子深度))
  cmd.Env = env

  子深度 = subsessionDepth()                     // 本进程的 subsession **祖先数**
         + (本进程角色 == subsession ? 1 : 0)     // 只有本进程自己是 subsession 才 +1
```

- 语义定死为：**环境变量的值 = 本进程有几层 subsession 祖先**（顶层 sessiond 没有这一项 = 0 = 零层祖先）。
- **`+1` 不是无条件动作**，两个方向都要对：
  - 顶层 session（`Role == session`，`subsessionDepth() == 0`）→ 子进程得 **0** ⇒ **第 1 层 subsession 合法**；
  - 第 1 层 subsession（祖先数 0，但自己是 subsession）→ 子进程得 **1** ⇒ 孙被 `normalizeSessiond` 的 `depth >= 1` 拒。
- 反过来（无条件 `subsessionDepth()+1`，即本文阶段 0 稿与阶段 1 实现的写法）：顶层 session 的每个子进程都拿到 `1`，
  而闸只在 `Role == subsession` 时判 ⇒ **生产路径上一个真 subsession 都起不来**。这不是"闸更严"，是"闸关死"（§5.5）。
- 判据必须**两个方向都钉**：顶层 → 子得 `0`；第 1 层 subsession → 子得 `1`。只钉一侧时错口径也会全绿——阶段 1 就是这么绿的。
- **落地点（阶段 2，注意这里有信息缺口）**：`SubsessionSpawnerOptions`（`boot/subsession_spawn.go:85-115`）现在不含"本进程角色"，
  `childEnv` 因此**拿不到**"我是不是 subsession"这个事实。要么把这条事实接进装配面（与 §2 的父身份同一条注入路径），
  要么在 subsession 里干脆**不装配** spawner——二选一必须显式写下，不能让 `childEnv` 靠猜或靠 `subsessionDepth()>0` 反推
  （第 1 层 subsession 的 `subsessionDepth()` 恰好是 0，反推必错）。
- **必须显式写这一项并剔除继承项**，不能靠"子进程自己 `Setenv` 再依赖 Go 默认继承 `os.Environ()`"：那样累加会散落在两个地方，只要有一次实现用 `cmd.Env = []string{...}` 显式构造就漏继承——漏了的表现是"永远第 1 层"，闸静默失效（这是最坏的失效方向）。

### 5.3 因此要删掉 `boot/sessiond.go:133-139` 那段 `Setenv`

它在跨进程后会**双加**：spawn 侧已按 §5.2 显式写下"子深度"，子进程 `Serve()` 又无条件写成"自己读到的值 +1"——于是同一个进程在启动早期（`normalizeSessiond` 读继承值）与启动晚期（`Serve()` 写下的新值）对"我有几层 subsession 祖先"**有两个答案**，再下一层继承的是后一个，层数被凭空多算一层。只要保留一处累加点，这个歧义就不成立。**改动属阶段 1，已落地**（`boot/sessiond.go:133` 现在是"禁止写这一项"的注释）。

**前提补一句（这条别漏）**：删掉 `Setenv` 的正确性依赖 **§5.2 的累加口径已经改对**。删除只是移走第二个累加点；若 spawn 侧仍写成无条件 `+1`，删完之后**唯一**的累加点算出来的就是错值，闸直接被关死——"少了一处累加"会被误读成"更干净"。顺序要紧：**先改口径 + 两侧判据，再删第二个累加点**；反过来做，删完的代码看着更对称，失效却没有任何测试会红。

### 5.4 退出时为什么不清理（清理责任在谁）

- **不需要任何回落动作**：环境变量是进程私有的，随进程消亡；父子之间没有共享变量，也没有可"减一"的对象。回落责任 = **操作系统进程生命周期**。
- **明确禁止**写 `defer os.Unsetenv(subsessionDepthEnv)`：父进程 unset 不影响任何**已启动**的子进程，只会在父自己下一次 spawn 时把层数算低——那正是"绕过闸"的写法。这条要写进阶段 1 的代码注释，否则最容易被当成"对称的清理"补上去。

### 5.5 深层嵌套如何被正确拒绝（而不是无限递归）

1. 第 2 层（孙）拿到的环境值是 `1`（§5.2 公式：第 1 层 subsession 祖先数 `0` + 自己**是** subsession = `1`），`normalizeSessiond`（`boot/sessiond.go:392-401`）读到 `>= 1` → **进程起不来**，错误文案指名"本进程已是第 N 层"。
2. 父必须**收尸**：`cmd.Wait()` 立刻返回，父按 §2.4 的"已死 + 记录不存在"路径补写终态，不留半死进程。这也是为什么 §2 的兜底路径必须在阶段 1 就有，不能等阶段 4。
3. 因此**无限递归被结构性地排除**：每一层 spawn 都要过同一道闸，且闸判据是继承值（不是自称）。
4. **脏值 fail-closed（阶段 1 收紧，已落地）**：`subsessionDepth()`（`boot/sessiond_teammate.go:65-77`）在阶段 0 时是"读不懂 = 0"，等于手工把环境改成脏串就能绕过闸。现改为：非空且解析失败 / 为负 → `subsessionDepthUnreadable`（`:58`，= `1`，即按"已是第 1 层"保守拒绝），并把原值打进错误文案。失效方向必须朝"少起进程"，不能朝"多起进程"。

#### 5.5.1 反例链：两个"正确的半区"拼出一个关死的整体（阶段 1 实录）

- **两个半区各自的局部事实都对**：
  - spawn 侧 `childEnv`（`boot/subsession_spawn.go:575-579`）写的是 `subsessionDepth()+1`——剔除继承项、唯一累加点、显式构造 `cmd.Env`，每一条纪律都遵守了；
  - 闸侧 `normalizeSessiond`（`boot/sessiond.go:392-401`）在 `Role == subsession` 时判 `subsessionDepth() >= 1` 即拒，fail-closed 也做对了。
- **拼起来**：顶层 session 祖先数 `0` → 每个子进程都被写成 `1` → 子进程以 subsession 身份启动 → 被自己这道闸拒。**生产路径上一个真 subsession 都起不来**，且错误文案会说"本进程已是第 2 层"，把人往"层数算多了"以外的方向带（读起来像"确实太深了"，而不是"公式错了"）。
- **两侧用例都是绿的**（这才是它能活到阶段 1 之后的原因）：
  - `boot/subsession_spawn_test.go:98-107`「父 0 → 子 1」、`:237-262` `TestSubsessionDepthEnvHasOneAccumulationPoint` 断言"父 0 → 子 1 / 第 1 层 → 孙 2 / 脏值 → 2 / 大小写同名项被剔除"；
  - `test/subsession_process_test.go:405-411`「`=1` 必须拒绝、错误文案带原值」。
  - 每条都只证明了自己那一半**符合本文旧口径**——旧口径本身错，两侧就一起"正确地错"。
- **教训一句话**：横跨两个进程（两个半区）的不变量，必须有一条用例**同时穿过两侧**（父真起子、子真起来并上报），只钉半区的用例集对口径错误是**结构性失明**的——它会用一片绿把死掉的整体掩护住。

### 5.6 与"数量闸"的分工（不混用）

`SUBSESSION_LIMIT`（`contract/hub/errors.go:23`）是"允许派生**几个**"的预算，由 hub 在 `host.subsession.spawn` 入口判（§4.1）；`SEELEX_SUBSESSION_DEPTH` 是"允不允许**再深一层**"，由子进程自己在 `normalizeSessiond` 判。两个闸的判据、持有者、失效方向都不同，**不许合成一个**：合成后父宿主就得同时持有"我这个会话有几个子进程"的跨进程事实，那是 hub 的读数。

### 5.7 `--spec` 的读写责任（与闸同一条 spawn 路径）

- 父把 `host.subsession.spawn` 载荷里的 spec 内联 JSON 写成临时文件，落在 `--state-dir` 下、**0600**（`--spec` 的权限校验在 `boot/sessiond_spec.go:87-95`，Windows 上无 POSIX 权限位，靠目录 ACL，见 `boot/sessiond.go:373` 的提示）。
- 子进程读完**立即删除**：`boot/sessiond_spec.go:106` `os.Remove(path)`（失败即报错退出——"spec 里有提示词与权限，不许留在盘上"）。
- **不复用、不缓存**：`--spec` 的生效面在 `RunSessiond` 阶段就定下来（`boot/sessiond.go:74-84` 注释：不要等到 `Serve` 里现读），并发回合不许重读同一个句柄。

---

## 6. hub 的边界（明确不做）

1. **结果不经过 hub**：子 → 父的结果走 `store/workunit`（§2）。hub 不认识结果载荷，也不做"结果转发"。
2. **progress 走 push，不上任何问答通道**：`host.subsession.progress` 不建 pending 条目、不参与超时表（`host.query` 那套 pending 表**已砍，本文不建**）。理由：progress 是单向事实，不需要回答；把它塞进 pending 表会让那张表变成热点，而它根本不需要被回答。
3. **progress 也不走 `host.append` 事件库**：高频小事件会把时间线撑爆。落点是**索引行（持久投影）**里的可选 `subsessions` 摘要，可重放：冷启动时可由 `store/workunit` 的 `List`（`store/workunit/session_store.go:71`）重建。hub 不解释 progress 的 payload。
4. **读面只有一个来源：索引投影 + 推送增量**（原先按"有界无参=投影 / 随步骤增长=通道"分的那条线，随 `host.query` 一起作废——这是阶段 3 之前最容易做错的一格）：

| 读什么 | 走哪 | 为什么 |
|---|---|---|
| 某会话下**有哪些**子进程、各自状态 | 板子索引投影（`execution.subagent_list`） | 有界、可重放、无业务参数 = 典型投影条件 |
| 某个**活着**的子进程的详情（工具调用、当前步骤） | 同一份索引投影里的 `subsessions` 摘要字段（`execution.subagent_list` 取），增量由 `host.subsession.progress` 推送维护。原来的 `host.query{op:"subagent.detail"}` **已砍（2026-11-02 决定），代码里不存在，不要再实现**——"随步骤增长就必须走问答通道"不是一条规则，只是旧稿的臆断 | 投影有界可重放；增量已经由 push 维护，没有需要"问一次答一次"的参数 |
| 已**退出**的子进程的终态与产出 | 索引投影的字段（由 `store/workunit` 记录回填） | 死进程没有连接可问，也不需要问——终态本来就在投影里。**不许**让 hub 现读 store 拼装（一份事实只有一个来源），也不存在"`host.query` 路由不到就回落"这条路（该通道已砍） |

5. **归属解析只有一个入口族**：`sendHostFrame`（`application/hub/server/hostlink.go:48`，下层 `hostConn` `:33`）。需要把**下行帧**送到某个子进程时（注意：这里不是"问答通道的 `target` 路由"——那条通道已砍），必须由**同一个文件、同一条解析链**扩出来（`sendHostFrameTo(sessionID, subID, …)`：先按 `sessionID` 取该会话的连接集合，再按 `parent_upid + sub_id` 命中子进程连接），**不得**在别处新建"子进程 → 进程"查找表。子进程自己 `host.register`（带 `parent_upid`）是它进入这张表的唯一方式，与老宿主的注册路径同一条。
6. **不做的三件事**（照抄上游，别在实现时"顺手"）：不提供至少一次语义（只"至多一次"）、不做批量查询、不让板子解释任何 payload。

---

## 7. 硬约束（写进文档，实现阶段会被门禁打红）

1. **前端不碰 worker**：`tui/`、`gui/` 不得 import `application/*`、`backend/*`、`store/*`。守门：`test/tui_imports_test.go`（传递闭包 = 0）+ `e2e` 的 `TestTUIImportsStayOnContractLayers`（直接 import 面）。
2. **hub 是网关不是引擎**：只做"查归属 → 转发 → 翻译"；可以读持久投影（`store/record`、`store/session_reads`、索引行），不得做补全/排队/档位/结果拼装。
3. **归属解析只有 `sendHostFrame` 一个入口**（`application/hub/server/hostlink.go:48`）。
4. **方法名是身份**：只加不删；既有 43 个方法名一字不改（阶段 1 前 40，加的三个见 §0 纠正第 1 条；唯一真相 `contract/hub/methods.go`）；错误码 13 个不多不少；新增名字先记在这里，**阶段 5 一次 5 → 6（已完成，见 §4.4 / §9）**。
5. **`--spec` 读完即删**（`boot/sessiond_spec.go:106`）：临时文件由 spawn 侧写、子读完即删、装配面不缓存到句柄。
6. **结果不许经 hub；progress 不许走问答通道（`host.query` 已砍，本文不建 pending 表）；已退出子进程的详情不许由 hub 读 store 拼装**（除索引投影里那几个字段）。
7. **一份事实一个来源**：终态事实在 `store/workunit`；路由事实在 hub 索引/连接表；进度事实在 `host.subsession.progress` 的推送里，三者不互相补齐。

---

## 8. 本文件与后续阶段的对应（阶段 5 之前不许改这些名字）

| 阶段 | 用到的本文条款 |
|---|---|
| 1 真起子进程 | §2.3 `Wait()` 契约、§2.4 兜底路径、§5.2 环境累加、§5.3 删 `Setenv`、§5.5 收尸、§5.7 spec 临时文件、§4.1 `host.subsession.spawn` |
| 2 写探针 | §3 身份字段、§4.1 `host.subsession.progress`、§6.2/6.3 不进 pending / 不进事件库 |
| 3 读面 | §4.1 `execution.subagent_list`、§6.4 读面只有一个来源（列表与详情同走索引投影 + `host.subsession.progress` 推送增量；`host.query` 已砍）、1.1 末尾的"子进程没接 `SubagentToolCallback`"这条硬事实 |
| 4 结果返回 | §2 全节（落点/形状/时机/失败路径） |
| 5 版本与产物 | §4.4：一次 5 → 6（**已完成**）+ 四产物重建（`dist/bin` 四个 exe）+ `scripts/version-surface-check.sh` 读数；交付物与证据索引见 §9 |

---

## 9. 阶段 5 交付物与证据索引（2026-11-09）

阶段 5 只有两件事：**一次升版**与**四产物版本面校验**。下表每一行都是能自己打开 / 自己跑的目标，路径相对仓库根；**本节只写路径不写行号**（行号会漂，定位按函数名 / 用例名）。

### 9.1 版本面

| 交付物 | 唯一真相 | 怎么核 |
|---|---|---|
| 版本史段 | `contract/hub/version.go` | 文件顶部注释的"版本史"按 v1…v6 逐条只记"为什么升"；`const ProtoVersion` 是协议版本的**唯一**常量（帧头 `v`、`HubUPID.ProtoVersion`、endpoint 文件的 `proto_version` 全用这一个值）。本阶段收口为 **6**（阶段 1–4 期间是 5）。**读一眼**：若常量此刻仍是 5，说明 `wi-m5-version` 还没落地——文档写的是收口态，代码以常量为准，别反向改文档 |
| 方法名总数（**43**） | `contract/hub/methods.go` | 常量块是唯一真相；计数断言 `contract/hub/hub_test.go:364`（`len(seen) != 43` 即红）。阶段 1 之前是 40 个，加的三个见 §0 纠正第 1 条 |
| 版本面读数 | `scripts/version-surface-check.sh` | 比对 `dist/bin` 四产物的 `--version`（Version + ProtoVersion），期望值用 `--expect <ver>` 传；退出码 0 = 判决通过。**读数原文由 `wi-m5-artifacts` 出数后贴在这里，未出数之前本节不写数字**。出数（2026-11-02，branch `seelex/gate-wi-m5-artifacts`，HEAD `337707a2`）：`scripts/version-surface-check.sh --expect dev` → **退出码 0**，四产物逐字相同（第一行 `dev`、第二行 `proto v6`）；四份 `--version` 原始字节、真 hub `hello` 回执 `proto_version=6`、四条回归门槛读数见 [`stage5-evidence.md`](stage5-evidence.md) |

### 9.2 四产物清单

- 产物集合与构建口径：`scripts/build-dev.sh`（头注释里的四行产物表）+ `docs/2026-11-01-four-artifact-build/README.md`。
- 四个 exe 全在 `dist/bin`：`seelex_tui` / `seelex_gui` / `seelex-hub` / `seelex-sessiond`；`dist/dev/seelex.exe`、`dist/seelex-gui-dev/seelex-gui.exe` 只是转发壳，**不能拿它当版本面证据**。
- 分工：重建与出数归 `wi-m5-artifacts`；判据是 `scripts/version-surface-check.sh` 退出码 0 且四产物版本逐字相同。

### 9.3 阶段 1–4 各自的判据证据

| 阶段 | 判据（用例 / 文档） | 证据路径 |
|---|---|---|
| 1 真起子进程 | `TestSubsessionChildRegistersWithHubAndAttribution`、`TestSubsessionDepthGateRefusesNestedLayer`、`TestSubsessionProcessSwitchGovernsDelegation`、`TestSubsessionSpawnOriginIsReachable` | `test/subsession_process_test.go` |
| 2 写探针 | `TestSubsessionChildTurnToolStepsReachBoardAsProgress` | `test/subsession_turn_progress_test.go` |
| 3 读面 | `TestSubsessionReadSurfaceInDriverForm` | `test/subsession_read_surface_test.go` |
| 4 结果返回 | `TestSubsessionResultParentReadMatchesDisk` / `TestSubsessionResultFailurePathCarriesErrorAndExitCode` / `TestSubsessionResultHardKillStillYieldsTerminal` / `TestSubsessionResultDeadlineKillFallsIntoDeadChildBranch` | `test/subsession_result_acceptance_test.go`；说明书 `test/subsession_result_acceptance.md` |

### 9.4 上下文文档

- 本文件（阶段 0 契约盘点，本文）：`docs/2026-11-09-subsession-dataflow/README.md`
- 做事顺序与阶段打勾：`docs/2026-11-08-subsession-isolation/HANDOFF.md` §6
- 协议实施规格（方法表与错误码的原始依据）：`docs/arch/session-split-implementation-spec.md`
