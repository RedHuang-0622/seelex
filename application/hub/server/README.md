# application/hub/server

## 职责定位

控制板的 **RPC 服务端**（P1 / `wi-p1-index`）：把 `contract/hub` 的 JSONL 帧协议架在命名管道上，
把索引类方法接到 `application/hub.SessionIndex`，并对没接线的方法**显式拒绝**。

依赖方向：`application/hub/server → application/hub → contract/hub`，只依赖 Go 标准库 +
`golang.org/x/sys`（Windows 系统调用）。不 import `backend/`，不做业务判定。

本里程碑**不做**：会话宿主主循环（P2）、事件落盘（P2）、权限判定。
写权租约的 RPC 面（`wi-p1-lease`）与观察者推送面（`wi-p1-push-rpc`）已在这里接线，
见下文「租约仲裁」与「观察者推送」。

## 传输：为什么是命名管道 + overlapped

| 项 | 取值 | 理由 |
|---|---|---|
| Windows | `\\.\pipe\seelex-hub`（`PIPE_ACCESS_DUPLEX`） | 不开端口、不需要防火墙例外（决策 D7） |
| Unix | `$XDG_RUNTIME_DIR/seelex-hub.sock`（0600） | 同机、按用户隔离 |
| 帧 | 一行一条 JSON，`FrameReader`（不用 `bufio.Scanner`） | 默认 64KB 行上限会把大帧顶爆 |
| 句柄 | **`FILE_FLAG_OVERLAPPED`** | 不是性能取舍：同步句柄上阻塞中的 `ConnectNamedPipe`/`ReadFile` 无法被 `CloseHandle` 打断（本机实测到死锁），而 hub 必须能被 Shutdown 立刻收掉。overlapped 之后 Accept 等事件、连接交给 `os.NewFile` 走 IOCP，Close 自动 `CancelIoEx` |

每个客户端一个管道实例（`PIPE_UNLIMITED_INSTANCES`）。客户端也用 overlapped 打开，
否则驱动退出时会卡在自己的阻塞读上。

### accept 的两条硬规则（wi-p3 实测之后补的）

1. **决策只看事件**：`WaitForMultipleObjects` 说连接事件已 signal，就把这个实例交给
   读循环验货（`serveConn` 读得到 `hello` 就成立，读不通这条连接自己退出）。
   `GetOverlappedResult` 的完成状态**不参与决策**——整包 `-race` 下实测到它会与事件
   分叉（`ERROR_IO_INCOMPLETE`、`STATUS_CANCELLED` 都会落到**真连上了**的实例上），
   拿它当删除依据会把客户端丢成孤儿：那边读既不返回数据也不返回 EOF，`hello` 5s
   等不到回帧（`backpressure_test.go` 判据 2 就红在这里，旧代码 `fa1fd732` 同因）。
2. **等待对象活得比等待者久**：`CancelIoEx`/`CloseHandle` 都不会同步终止在途 IRP。
   被放弃的在途连接，它的 `OVERLAPPED` 与事件句柄一律进保活表（`retireWait`），
   `Close` 也不再关 `stopEvent`。还掉它们的话，Windows 会立刻复用句柄值与堆地址，
   晚到的完成就落进下一次 `Accept` 的两样东西里（实测：`等连接: The handle is
   invalid.` → `Serve` 在 `Close` 之后不退出）。

判据在 `listener_accept_test.go`：决策全词表、`Close` 之后 `stopEvent` 仍可用、
40 轮「先废弃一条在途连接、再真连一条必须读得到 hello」。

## 握手与非静默失败

- 第一条帧必须是 `hello`，带 `install_id`（与 endpoint 派生的值一致）与可选的 `expected_hub`；
- `expected_hub` 五段逐段比对：`proto_version` 不符 → `VERSION_UNSUPPORTED`；其余不符 → `HUB_MISMATCH`；
- 帧 `v` 不符（解码期）→ `VERSION_UNSUPPORTED`；契约外方法名 → `UNKNOWN_METHOD`；
- 契约内但未接线 → `METHOD_NOT_IMPLEMENTED`（本地码，带 remedy 指向对应工作项）；
- 身份/版本不符是致命错误（回错后关连接）；帧结构没坏的拒绝不关连接。

已接线：`hello` · `session.list` · `session.create` · `board.state` · `host.register` ·
`host.heartbeat` · `host.event.publish` · `session.events` · `host.deregister` ·
`observer.register` · `observer.ack` ·
`observer.unregister`（`ImplementedMethods()` 是对外声明，hello 回执逐字给出）。
`host.append` 保留为 v19 兼容方法名，但 v20 起只返回显式迁移错误，既不落盘也不发布。
v35（B10c）退役了旧子会话派发与详情协议方法（`host.subsession.spawn`、
`host.subsession.spawned`、`host.subsession.progress`、`host.subsession.reclaim`、
`execution.subagent_detail`），下级会话统一由 hub 建档、拉起与投递。
`session.delete` 先过索引准入，再按活宿主/静态数据两条路径删除。休眠会话的
`ErrSessionDataNotFound` 只表示“索引存在但尚未物化持久数据”，它通过数据门禁并继续
`Index.Remove`；未知会话仍回 `SESSION_NOT_FOUND`，读盘/身份/删除失败回 `READ_FAILED`。
`frontend.close` 只关闭调用方：先停推送/观察者并断连接，再调用 `FrontendKiller` 终止
hello 上报的 PID。`board.shutdown(wait=true)` 的全局顺序固定为在线 sessiond 全部退出 →
所有在线 frontend 被吊销并终止 → hub 最后退出。
`board.shutdown` 的 drain 预算耗尽后，兜底 `host.kill` 与失败留痕仍属于一次完成的收工：
板子随后必须宣布 `hostsDrained` 并关闭受管 frontend。不能只在正常 drained 分支置位，
否则未响应宿主被强杀后 `--exit-when-drained` 会永远等不到退出信号。
最后一个 frontend 主动关闭或被断开后，如果没有在册 sessiond，hub 也退出，避免留下
没有控制入口的常驻进程；只要仍有 sessiond，hub 就保持在线供后续 frontend 复用。

## 会话目录：空草稿水位修补（`draft_watermark.go`，2026-12-09）

`session.create` 只落索引行（`LastSeq=0`、`Title=""`），本进程生命周期内没有第二处
回写索引行的 `LastSeq`——唯一写入点是冷启动 reindex（`application/hub/reindex.go`）。
于是"本进程新建并聊了很多"的会话索引行永远停零：`session.list` 经
`apphub.VisibleCatalogEntries` 把它当多余空草稿隐藏，`pruneEmptyDrafts` 在
超龄/超上限时删行并解绑工作区；盘上数据仍在，GUI 重开后侧栏却再也看不到它。

修补口径（`repairDraftWatermarks`）：

- **证据来源**是既有窄端口 `Fanout.LastSeq`（lane 水位），不新建第二套存储。它指向
  盘上事实的两条来源：冷启动 reindex 用 `SeedSeq` 把盘上 `last_seq` 灌进 lane；会话
  跑回合时 sessiond **先落盘再 publish**（`boot/sessiondapp` 的 `emitFact`）。因此
  "lane 有水位"⇒"盘上有 durable 行"；它不冒充精确行数，只把 0 抬成非零。
- **判据复用** `apphub.IsCatalogEmptyDraft`（唯一实现 `application/hub/session_catalog.go`）：
  只有会被隐藏/回收的行才修补，"什么是空草稿"仍然只有一处。
- **只抬不降**且**不动活动时间**（`session.list` 是轮询口，摸 `LastActiveAt` 会让
  空闲会话永远躲过 LRU，D13）；修补结果写回 `SessionIndex`（内存索引，不新开文件）。
- **有界**：单次目录/回收过程最多回写 `maxDraftWatermarkRepairsPerPass`（64）行；
  修补写回后该行不再是草稿，后续轮次自然收敛。
- 真正没有持久内容（lane 水位也是 0）的空草稿仍按原有 30 天/32 条规则裁剪与解绑。
- `Title` 在该层没有可读来源（会话头标题只在 `boot/hubapp` 的 reindex 标题重建器里
  可读），因此只补 `LastSeq`；有标题的行本来就不是空草稿。

`session.list` 与 `pruneEmptyDrafts` 都必须在 enrich 之前调用同一个修补函数，
否则两条路径会看到不同的"空草稿"集合。

## 展示状态事实：hub 是 owner（F4，`session_status_facts.go`）

会话行的 `status` / `approval_count` / `unread` / `failure_kind` 是**读时投影**
（与 `busy_reasons` 同一范式）：只在 `session.list` / `board.state` 的返回值上并，
不写回索引行。事实来源与写者只有一个：

| 格 | 来源 | 谁写 | 落盘 |
|---|---|---|---|
| `status` / `approval_count` | 驻留事实（`SessionResidency.ApprovalCount` + busy 理由） | hub | 不落（运行期） |
| `unread` / `failure_kind` | `application/hub.SessionStatusLedger`（实现 `store/sessionstatus`） | **只有 hub** | `Flush()` 串行追加 JSONL |

宿主上报三条**消费型**宿主事件（不进 live lane，不落会话事件库）：

- `session.status`（`SessionStatusObservation{running,active,failure_kind}`）→
  `NoteChat`（转换判据的唯一实现）；
- `session.status.viewed` → `MarkViewed`（只清未读）；
- `session.status.forget` → `Forget`（墓碑）。

`host.register`（宿主换代）与断连/退场会 `ResetRunning`：`running` 不跨宿主代存活。
事实变化（含审批 open/close）经 `status_broadcast.go` 的合并窗口推一条 `@board` 的
`board.event{kind:"sessions.changed",session_ids:[...]}`；前端重读权威 `session.list`，
广播载荷不携带事实。`SessionStatus` 未装配时行不带未读/失败格（灰点），不伪造。

## 观察者推送（`wi-p1-push-rpc`，决策 D15）

`application/hub.Fanout` 只把帧放进观察者的**有界队列**，没有人把队列搬上线。
本包补的是最后一公里：**一条连接一个观察者一个循环**（`push.go`）。

| 方法 | 做什么 | 线上拒绝 |
|---|---|---|
| `observer.register` | `Fanout.Register`（backlog: `replay`→`synced`）→ 回执出线 → **起推送循环** | 参数不合法 `BAD_FRAME`；`observer_id` 已占用 / 本连接已有观察者 `OBSERVER_CONFLICT` |
| `observer.ack` | `Fanout.Ack` 推进游标（**只前进**，钳制在登记表实现里），回执带钳制后的 `cursors` | 不是自己名下的观察者 / 已注销 `OBSERVER_CONFLICT` |
| `observer.unregister` | 先停循环（关订阅 → `Next` 立刻返回）再摘登记；**幂等**（回执区分 `unregistered` 与 `already`） | 别人的观察者 `OBSERVER_CONFLICT` |

「驱动拿到第一条推送」的完整链路（判据 6 要回答的那条）：

1. `observer.register` 进 `handleObserverRegister`（`push.go`）→ `Fanout.Register` 生成
   `synced` backlog，订阅**挂起**在 `connState.pendingSubscription`；
2. 回执 `result` 由 `serveConn` 写出；**写成功后**才 `startPendingPush`（`push.go`）起循环——
   顺序反了会让 `synced` 抢在 `observer_id` 之前到达，驱动只能当未知来源丢掉；
3. 宿主侧 `Publish` 在 `Fanout` 的同一临界区里分配 `seq`、落重播环、入队并 `signal`；
4. 循环里 `Subscription.Next(ctx)` 被唤醒取帧；`PushFrame.ContractFrame("")` 编码
   （推送帧 **id 留空**：它是通知不是命令，相关性靠 `(session_id, seq)`）；
5. `FrameWriter.WriteFrame` 写一行并**立即 Flush**——这一行就是驱动收到的第一帧；
6. 写失败 → `subscription.Close()`（不泄漏队列）+ `closeConn`（写不进去的连接不能继续当观察者）；
   `Next` 返回 `ErrObserverClosed`（注销 / terminal gap）→ 循环静默退出。

生命周期与顺序：

- **一条连接一个观察者**：两个观察者共用一条管道会让回执流与推送流互相串味，注销/ack 的
  归属也就没有唯一答案；
- **推送循环按订阅身份清理**：连接可先注销旧观察者再立即注册新观察者（GUI 切会话复用
  `observer_id`）；旧循环延迟退场时只在它仍是当前订阅时清 `pushSubscription/pushObserverID`
  并摘前端登记，不得抹掉新观察者的运行态；
- 连接结束（EOF / 写错 / Shutdown 打断）在 `serveConn` 的 defer 里 `signalPushStop`：
  残留观察者会让板一直往没人读的队列里丢事件，观察者表也永远不归零；
- `Close()` 的顺序是「置 closed（不再接新连接/新循环）→ **先停所有推送循环** → 关监听端 →
  关在途连接 → 等推送协程退出 → 等在途连接退出」，返回时订阅表必须已经归零；
- **没有定时器、没有扫描、没有业务调用**：循环里只有"取一帧、写一帧"；慢观察者的背压由
  `Fanout` 的有界队列承担（队满 → `gap{reason=queue_full}` 照原样送上线，驱动必须能看见
  "丢了哪一段"，而不是"什么也没发生"）；
- `observer.*` 在没装配 `Options.Push` 时回 `METHOD_NOT_IMPLEMENTED` + remedy（装配缺陷，
  不可重试）；`hello.features.push_assembled` 把"不会推"与"没装配"分开。

Windows 细节：`internal/hubwire.SplitDuplex` 给写方向复制一份句柄。`os.NewFile` 把命名
管道也当"文件"，`internal/poll` 为同一个 poll.FD 维护一个偏移字段而 Read/Write 互不排斥——
"边读命令边写推送"会踩到它（`-race` 实测）。复制句柄后两个方向各有自己的 poll.FD。

Dial、双工拆分与 Windows 可取消关闭的唯一实现位于 `internal/hubwire`。本包的
`Dial` / `SplitDuplex` / `DefaultPipePath` 只是既有调用点的单向薄别名；监听端
（`Listen`）仍由 server 拥有。新增调用方应直接使用 `internal/hubwire`。

`sessionunit`、`boardunit`、`subagentunit` 由 hubapp 通过 `Options` 注入；
server 生产代码不直接 import `application/hub/units/*`。LRU 候选、dormant 收敛与
legacy busy/孤儿兼容读面由 sessionunit 拥有；会话恢复由新 sessiond 读取本机
in-flight 标记完成，server 只做协议映射和 IO。workspace mutation 的审计事实由
sessiond 本地落盘后返回 `audit_seq`，hub 不再代写。

v9 / v10 / v11 的 goal、P1 只读与账户/工作区读面沿用 `host.invoke` 白名单。所有 driver-facing
`host.invoke`（包括 `conversation.view/chat/recover`、`session.snapshot/history/events`
及热加载读面）先经过同一个 sessiond 激活门：索引存在但宿主未绑定或连接不在时，
先用 `Wake` 拉起并等待注册，再发调用；激活失败才显式回 `HOST_UNREACHABLE`。
宿主未注册方法原样回
`METHOD_NOT_IMPLEMENTED`。`account.*` 回执只允许非秘密投影；`workspace.read`
只接只读 op，工作区写仍在后续受限批次。

激活门与 `Wake` 的错误码判据顺序一致：**先问索引（有没有这个会话），再看能不能拉起**
（宿主不可达）。`ensureHostForInvoke` 不再用"本板没装配 Launcher"提前短路——那会把
"会话 ID 写错"报成 `HOST_UNREACHABLE`。已绑定 Dot 的 master 会话是唯一的派生行补建
例外：Dot 从未落过转录时，冷启动的 `sessions-json` 扫描看不见它，而
`bound ⇔ MasterSessionRef` 是 Dot 注册表的权威不变式。`Wake` 在索引缺行时经
`healBoundDotMasterIndex` 按绑定幂等补一条 dormant 行再唤醒（与 `dot.start` 的补行
共用 `seedDormantSessionRow`）；非 Dot 会话或注册表未装配时零影响。
宿主连接发起的 `turn.on` / `turn.off` 过归属判据（B4/E7，`lineage_sources.go`）：
一条宿主连接只能驱动自己**直接下属**的会话，不是就回 `SESSION_NOT_FOUND`（调用方身份取
连接身份，不从参数自报）；下级会话的连接不能驱动任何会话；驱动/前端连接行为不变。
`lineage_sources.go` 统一收口两个拓扑源：普通会话查 `application/hub.SessionGraph`，
Dot master 会话查 Dot 派工账本（`DotSessionTargets`）。
`session.create` 带 `child` 时由上级宿主发起，判据顺序是嵌套闸门 → 每父在册配额
（`Options.ChildSpawnMaxPerParent`，出厂默认值 `DefaultChildSpawnMaxPerParent = 8`）→ 图无环，成功后写索引行并把边记进内存图（hub
不写会话目录）。`session.list` 不再剔除下级会话（E11）：subagent 对 hub 是需要管理的
会话，显示由客户端按 `is_subsession` 过滤。名下有在跑下级的会话在 `session_status_facts.go` 中推导为 `pending`，且 `lru.go`（`appendSubsessionAliveReason`）从图索引合并 `subsession_alive` 理由，使其不进 LRU 候选；删除父会话先按图深度优先收掉后代。

`execution.subagent_list`（B6-2）的回执是**索引投影与图索引的并集**：`session.create{child}`
建档的下级只记在内存图里，索引投影的 `subsessions` 不会因此有行。两边同一条时按会话
身份合并（身份与 `milestone_id` 取图，标题与可见状态由索引行/状态账本补，取不到就留空）；
这是 B8 代理树与 `session_subagent` 作业表的唯一数据源，不再另建子会话列表。

`Wake` 在图索引装配之后按会话指针图启动（B3）：先用 `Graph.Start` 把上级逐个叫醒
（深度优先、菱形只处理一次），再拉目标自己；下级会话（索引行 `is_subsession`）以
`--role=subsession`、父 UPID（取第一个在线的上级宿主）与 `--parents` 溯源拉起，
档案里的 kind / profile / tools_policy 随启动 spec 交给宿主。没有图索引时退回单点
唤醒，行为与接入图之前逐字一致；下级没有溯源或上级全不在线时显式失败。

`prompt.optimize`（v30 D11）同样走这条激活门，错误映射复用 `wakeFailure`
（会话不存在 → `SESSION_NOT_FOUND`，拉起失败 → `HOST_UNREACHABLE` + 身份包建议），
不再把"索引查无此会话"一律折叠成宿主不可达。

`session.attach`（v23，`attach_rpc.go`；v24 增 `no_wake`）是既有读面的**编排**而非
第二份读面：一次回执 = `session.snapshot` 形状的基线一屏与宿主视图现场 + source_seq
水位 + 书签后经 `session.events` 的持久补读页 + 索引里的宿主期号。水位**有界**：
取 `min(视图 conversation_revision, 基线最后一行 RowSeq)`——视图 revision 是内存
transcript 的最大 seq，可能含尚未发布的草稿尾，不能直接当水位。补读页按
`NextAfterSeq` 续取到补完或页数/字节上界（`drainCatchup`），回执的 `HasMore`
因此是事实：true = 没补完，驱动不得把书签推进到水位。缓存期号与当前宿主不一致时
显式 `resync=full` 并停发补读页。它只读、不申请租约，也不在任何全局锁内等待宿主
回话。
`no_wake=true`（后台书签轮询，v24）是唯一例外闸门：路由表里没有活宿主时**不进**
激活门、不拉起宿主进程，直接回 `HOST_UNREACHABLE`——被 LRU 淘汰的会话若被轮询
唤醒复活，会出现"唤醒↔淘汰"死循环。该分支放在 `sessionEntry` 之后，保住
`SESSION_NOT_FOUND` 优先于 `HOST_UNREACHABLE` 的错误码判据；前台挂接
（缺省 false）照常经激活门唤醒。

## 实时事件遥测提取（`telemetry_metrics.go`）

`telemetryMetricsTracker.Observe` 从 live host event 里推导 TTFT 与 prompt cache 命中率：
`turn.started` 记起点、首次 `item.delta`/`message.delta` 记 TTFT、终态事件清状态；
缓存命中率由 `extractCacheHitPct` 从 `application.event` 信封内层 payload 或事件 payload 提取
（顶层或 `usage` / `context_usage` / `metrics` / `runtime.context_usage` 嵌套，支持
`cache_hit_pct`、`cache_hit_ratio`、`cached_input_tokens`、`cache_read_input_tokens`、
`cached_tokens`、`actual_prompt`、`input_tokens`、`prompt_tokens`、`total_input_tokens`）。

**预过滤（不改变任何指标语义）**：`extractCacheHitPct` 在 `json.Unmarshal` 成
`map[string]any` 之前先用 `payloadMayContainCacheMetric` 做零分配字节扫描，只检查
`cache_hit` / `cached_` / `cache_read_` / `actual_prompt` / `input_tokens` / `prompt_tokens`
是否作为子串出现；不含任何一个时不可能命中，直接返回 `(0, false)`。含关键词的 payload
仍走完整的精确 JSON 解析，预过滤不做数字/嵌套判断，因此不会误判文本里的关键词；
出现 `\u` 转义（Unicode 转义键名是合法 JSON）时回退精确解析，避免假阴性。
判据：`TestExtractCacheHitPctCompatibilityMatrix`（顶层/嵌套/旧格式/异常 JSON 全矩阵）、
`TestExtractCacheHitPctSkipsUnmarshalForLargeIrrelevantPayload`（64KiB 无关 payload
`0 allocs/op`）、`TestExtractCacheHitPctParsesRelevantPayloadPrecisely`；
基准 `BenchmarkExtractCacheHitPctLargeIrrelevantPayload` /
`BenchmarkExtractCacheHitPctLargeRelevantPayload`。

## 租约仲裁（`wi-p1-lease`，决策 D9/D12/D28）

epoch 的真相**只在 store**（`<dataRoot>/sessions-json/lease/session-<hash>/lease_epoch.json`）。
本包的 `hosts` 表只记「哪条连接被告知持有哪一版租约」（撤销推送要有收件人），
它不参与「谁是写者」的判定——每次判定都问 `application/hub.LeaseArbiter`。

| 项 | 取值 | 依据 |
|---|---|---|
| `LeaseTTL` | 30s | 同时是「崩溃→可接管」的等待上界，与 P2「30s 内接管」同一个数（因此不需要判活） |
| `HeartbeatInterval` | 10s（= TTL/3） | 与 `store/root/data_root_lock.go` 的 `stale_after/3` 续租口径一致（夹 10s–120s） |
| TTL 可否由对端指定 | **不可以** | 否则「我不想被接管」会变成一个可以自己声明的权利 |

失败映射（`leaseErrorRules` 是唯一映射表，判等只用 `errors.Is`，不看文案）：

| 端口/存储判据 | 线上码 | 说明 |
|---|---|---|
| `ErrLeaseHeld` | `LEASE_HELD` | 错误体 `error.data.holder` 带当前持有者（epoch/pid/started_at/到期） |
| `ErrLeaseStale` | `EPOCH_STALE` | 旧宿主复活：一律先拒，绝不覆盖 |
| `ErrLeaseNotFound` | `EPOCH_STALE` | 「没有有效租约」与「epoch 落后」对写者同一句话：用 epoch=0 重新 register |
| `contracthub.ErrorCodeOf(err)` 非空 | 原样透出 | store 已包好的线上身份不再二次猜测 |
| 其余 | `LEASE_INTERNAL`（本地码） | 装配/存储故障不冒充租约冲突 |

接管与撤销：竞争方用 `epoch=0` 申请即得 store 的 `旧值+1`；**授予的那一刻**向同会话
仍在连着的旧持有者推 `host.lease_revoked`（载荷含 `revoked_epoch`/`current_epoch`/`reason`）。
断连（EOF / 写失败 / 换连接之外的收尾）由 `dropHost` 对"不再有任何绑定"的会话
**主动释放租约**（v24，RC-2）：接管从"干等 TTL 30s"变为立即。释放是安全的，
因为租约只是**活性记账不是归属真相**——旧宿主若仍活着继续写，`fenceWrite` 现场
读 store（读不到有效租约 fail-closed，或读到更新的 epoch）必然 EPOCH_STALE 拒绝；
释放只影响"新宿主多久能接管"，不影响写权安全。`Release` 返回 EPOCH_STALE /
无持有者（deregister 已先交还，或已被接管）按正常结局记日志不算错误。崩溃
接管仍**不用 PID 判活**；未装配仲裁（无 `--store-path`）时释放是空操作。
释放只清 Holder 不清 epoch 行，`Current` 因此读不出持有者——崩溃恢复的期号
归属（`interrupted.previous_epoch`）由 `previousHostReadout` 退回**持久索引行**
兜底（`noteHostRegistered` 每次授予成功写入、断连释放不清它）；该读数仍只用于
解释与"是否接管"判定，授予的唯一依据仍是 Acquire。

## 急停级联（`InterruptHost`，2026-12-03）

驱动 `turn.off` 翻译成 `host.interrupt` 时，板**先**给该会话名下在飞的子会话宿主
逐个发 `host.interrupt`，**再**发给父宿主（顺序是先子后父：父的回合多半卡在等
子进程的 `Wait` 上）。级联只停回合、不 Kill 进程——子代理暂停，进程与上下文保留，
只有全局退出（`host.drain` / `host.kill` / `board.shutdown`）才终止。父→子的连接表
只有板有（`subsessionBindingsOf`），宿主进程看不到兄弟连接，所以级联落在这里。

## 运行时诊断探针（`SEELEX_LIVE_EVENT_PROBE`，纯观测面）

`host.event.publish` 成功转发每批事件后，探针（`live_event_probe.go`）通过 `s.logf`
为每条事件打一行有界诊断：`at` · `session_id` · `host_kind` · `app_kind`
（仅 `application.event`，解 `ApplicationEventPayload.Kind`）· `delivery_seq` ·
`source_seq` · `turn_id` / `request_id` · `message_id` · `delta_chars`
（内/顶层 delta 的 rune 计数，**不是正文**）· `payload_bytes`。

- 门禁：环境变量 `SEELEX_LIVE_EVENT_PROBE=1` 才输出；未设置（或非 `1`）时
  零输出、零语义变化——调用点上多出的只是一次环境变量等值比较。
- 有界性：字段值截到 64 字符（rune 计数，超长以 `…` 收尾）；只解身份字段，
  正文/args/result 一律不进日志；解不出（payload 缺失/损坏/形状不符）按
  "字段没记"显示 `-`，不 panic、不改变事件语义。
- 判据分布：`application.event` 的 `app_kind`/`request_id` 在外层信封，
  `turn_id`/`message_id`/`delta` 在内层 payload；其它事件直接解顶层。
- 判据测试：`TestLiveEventProbeDecodesMessageDelta`（解出字段且不泄漏正文）、
  `TestLiveEventProbeCorruptPayloadDoesNotPanic`（损坏 payload 不爆炸、字段留空）、
  `TestLiveEventProbeDisabledPrintsNothing`（关闭即零输出）。

## 单实例 + endpoint 发现（见 `boot/hub*.go`）

- 锁：Windows 命名互斥体 `Local\seelex-hub-<install_id>`；Unix `flock`。**先抢锁，再碰 endpoint**。
- 发现文件：`<stateDir>/hub.endpoint.json`，六字段与实施规格 §3 逐字一致；临时文件 + `rename` 原子发布；退出即删。
- 陈旧判定三条（缺一不可）：`boot_id` 相符、pid 存活（沿用 `store/root.ProcessAlive`）、
  进程真实启动时间与 `started_at` 相差 ≤5s。**只听 pid 不够**：PID 会复用，`boot_id` 会变。

## 判据 → 测试

| 判据 | 测试 |
|---|---|
| 已绑定 Dot 的 master 缺索引行 → 按绑定补行并唤醒（`prompt.optimize` 不伪装成宿主不可达） | `server.TestPromptOptimizeHealsBoundDotMasterIndex` |
| 索引查无此会话 → `SESSION_NOT_FOUND`（不是 `HOST_UNREACHABLE`） | `server.TestPromptOptimizeUnknownSessionIsSessionNotFound`、`TestPromptOptimizeValidatesAndRequiresLiveHost` |
| 第二个 hub 显式退出且不改 endpoint | `boot.TestSecondHubFailsWithoutTouchingEndpoint` |
| `HUB_MISMATCH` / `VERSION_UNSUPPORTED` / 未知方法 | `server.TestHelloRejectsWrongExpectedHub`、`TestHelloRejectsWrongProtoVersion`、`TestUnknownMethodIsRejectedWithoutKillingConnection` |
| 未实现方法显式拒绝 | `server.TestNotImplementedMethodsAreExplicit` |
| 判据1 同会话双注册 → `LEASE_HELD` 带持有者 | `server.TestLeaseRegisterConflictReportsCurrentHolder`、`TestLeaseRegisterConflictAcrossProcesses`（真子进程） |
| 判据2 旧 epoch `append`/`heartbeat` → `EPOCH_STALE` | `server.TestLeaseStaleEpochIsRejectedOnAppendAndHeartbeat` |
| 判据3 过期接管拿 旧+1 且旧持有者收 `lease_revoked` | `server.TestLeaseTakeoverRevokesOldHolderAndBumpsEpoch` |
| 判据4 错误码映射表逐条 | `server.TestLeaseErrorCodeMappingTable` |
| 管道返回真索引内容 | `server.TestSessionListReturnsIndexContent`、`TestBoardStateReturnsIndexContentAndIdentity`、`boot.TestHubServesSessionIndexOverPipe` |
| 索引行 `LastSeq=0` 但 lane/盘上有内容 → 不隐藏、不回收、不解绑 | `server.TestSessionListKeepsSessionWithDurableRowsEvenIfIndexLastSeqZero`、`TestPruneEmptyDraftsDoesNotRemoveSessionWithDurableHead`、`TestSessionListSurvivesGuiReopenWithNewDraft` |
| 退出删 endpoint / 陈旧接管 | `boot.TestHubShutdownRemovesEndpointAndReleasesLock`、`TestHubTakesOverStaleEndpoint`、`TestEndpointStatusIsLiveOnlyWhenAllThreeAgree` |
| 判据1 两连接同会话都收到 seq 1..5（逐条） | `server.TestObserverPushTwoConnectionsSameSessionContiguousSeq` |
| 判据2 不读的连接收 `gap(queue_full)`，另一连接不受影响 | `server.TestObserverPushSlowObserverSeesQueueFullGapOnly` |
| 判据3 断开后 `from_cursor=5` 重连 → `replay`→`synced`→实时 7，1–5 不重复 | `server.TestObserverReconnectFromCursorReplaysThenSynced` |
| 判据4 连接关闭/Shutdown 后订阅表归零、推送协程退出 | `server.TestObserverPushConnectionCloseAndShutdownLeaveNothing` |
| 判据5 `observer.*` 不再是 `METHOD_NOT_IMPLEMENTED`（含未装配的对照） | `server.TestObserverPushMethodsAreImplemented` |
| ack 只前进 / 不许推进别人的观察者 / 注销幂等 | `server.TestObserverAckOnlyMovesForwardAndStaysOwned` |
| 真装配下"驱动拿到第一条推送" | `boot.TestHubPushesEventsOverPipe` |
| 归属判据、配额、图遍历与 `pending` / `subsession_alive` | `server/lineage_rpc_test.go`、`application/hub/session_graph_test.go` |
| live 事件诊断探针：解出身份、损坏不炸、关闭零输出 | `server.TestLiveEventProbeDecodesMessageDelta`、`TestLiveEventProbeCorruptPayloadDoesNotPanic`、`TestLiveEventProbeDisabledPrintsNothing` |
| 缓存命中提取预过滤：兼容矩阵不变、无关大 payload 零分配 | `server.TestExtractCacheHitPctCompatibilityMatrix`、`TestExtractCacheHitPctSkipsUnmarshalForLargeIrrelevantPayload`、`TestExtractCacheHitPctParsesRelevantPayloadPrecisely` |

## 背压硬化：连接写超时（`wi-p3-backpressure`）

P1 遗留：`runPushLoop` 的 `WriteFrame` 在管道缓冲写满时**无上界阻塞**，收场只能靠关连接。

- **上界**：`Options.WriteTimeout`（默认 `DefaultWriteTimeout`=5s，**没有"无上界"选项**）。
  `serveConn` 把写侧包成 `boundedWriter`：每次底层写前 `SetWriteDeadline(now+timeout)`、
  写后清界。回执、`host.*` 下行命令、观察者推送共用这一份写口，所以上界只有一处。
- **超时的处置**：`isWriteTimeout`（只认 `os.ErrDeadlineExceeded` / `Timeout()==true`）→
  `notePushWriteTimeout` 落一条 `PushWriteFailure`（观察者 / 方法 / 会话 / seq / 上界 / 实测耗时）
  + 一行日志 → 关订阅 → 断连接。**写失败 ≠ 写超时**：关连接打断的 `ERROR_OPERATION_ABORTED`
  与断管道走原来的日志，不记成"对端不读"。
- **不重试写 `gap`**：写超时意味着这条管道送不进任何东西；补齐靠驱动带 `from_cursor`
  重注册 → `replay`（补不回来时 `gap(replay_truncated)`）。
- **写失败分类（`write_failure.go`，唯一判据）**：`classifyWriteFailure` 把一次写失败分成
  `peer_closed` / `write_timeout` / `frame_too_large` / `encode_failed` 四类；回执与推送
  两条路径都走 `logWriteFailure`，日志固定带
  `class=... method=... bytes=... [limit=...] cause=...`。回执走 `WriteResultFrame` 直接编码
  （不经 RawMessage 二次编码），失败分类由 `classifyWriteFailureCause` 直接从错误携带的字节数判定
  （`contract/hub.FrameWireBytes`），不再把整帧重新编码一遍；推送/错误帧仍走 `logWriteFailure(frame, cause)`。
  **帧超限不是连接坏了**：它表示
  这一帧（如 `session.attach` 回执）超过 `contract/hub.MaxFrameBytes`，需要改回执形状/
  分页契约，日志里会同时给出实际字节数与上限。`backpressure_test.go` 与
  `write_failure_class_test.go` 钉住这四类不互相伪装。
- `hello.features` 增 `backpressure=wi-p3-backpressure` 与 `write_timeout`（如 `5s`），
  运维一眼看出这块板有没有上界。

判据见 `docs/2026-11-02-hub-backpressure/README.md`；测试见 `backpressure_test.go`。

## 容量收敛定时器（`sweep_timer.go`）

P3 的 sweep 只在**决策点**触发（驱动开口 / 宿主注册），零请求场景永远不会收敛；定时器补的
就是这一格，判据本身一字不改（输入仍只有 `LastActiveAt + Busy + Limits`，定时器不写活跃）。
容量只统计非 busy 宿主：运行中、后台作业、审批等待、子会话存活和用户 pin 的会话均在
LRU 范围之外，既不会被淘汰，也不挤占空闲会话的容量名额。前端 `observer.register` 的
显式 `filter.session_ids` 同样是硬闸门：已 attach 的会话不是 detached 会话。回合终态事件
会先刷新 `LastActiveAt`，再异步触发 sweep；满编时刚完成的会话成为 LRU 最新，旧的 detached
会话先被淘汰。空 filter 代表观察全部，不据此声明“每个会话都有人正在查看”。

- **起停线性化（Add-vs-Wait）**：`sweepWG.Add(1)` 与 Close 里的 `sweepWG.Wait()` 在同一把锁
  （`sweepLifeMu`）上互斥，`sweepClosed` 一旦置位 `startSweepTimer` 连 Add 都不做。为什么必须
  这样：Close 可能早于 Serve 跑（装配方刚要 serve 就被 Shutdown），裸 `Add` 会让 `Wait` 看到计数
  0 直接返回、循环随后才起来 —— Close 已经返回却还在扫（`-race` 把这对未线性化的 Add/Wait 判成
  竞态）。**不许**用 `time.Sleep`/"大概率"掩盖这一格。
- **两个判据读面**（与判定无关，只为可核对）：`SweepTicks()` 是"零请求也收敛"的证据；
  `SweepLoopStarted()` 是"Close 之后没再起循环"的证据 —— 只读轮数抓不到后者（循环起来后第一跳
  之前信号已关闭，轮数照样是 0）。
- `SweepInterval < 0` 是**显式关闭**（装配方自己驱动 sweep），`0` 取出厂值 30s。

判据：`go test -race ./application/hub/server/ -count=3`、
`TestSweepTimerNeverStartsAfterClose`（变异自证：把 Add 改回裸在 Serve 里，它必须重新红）。

## 测试夹具的唯一读者约定（`server_test.go`）

试管道上的 `client` 一次只有**一个在飞的读**（`inFlight` / `release`）：所有读法（`read`、
`next`、`nextBlocking`）都从这唯一一次读取结果，超时只是"这一轮不等了"，那次读留着给下一次复用。

- 为什么：早先每种读法各起一个 goroutine 直接读同一个 `FrameReader`，预算到点后它仍阻塞着，
  下一次读就是**双读 `bufio.Reader`**（`-race` 直接红），而且会把下一帧**偷走**，"这段时间不该
  有帧"这条判据本身就不可信。
- 刻意**不**预读：`backpressure_test.go` 里"观察者故意不读 → 管道写满 → 写超时摘掉它"靠的正是
  "没人读"，后台常驻读协程会把这格判据废掉。
- 驱动侧也 `splitDuplex`（同 `serveConn` 的理由：Windows 同一 poll.FD 并发读写是数据竞争），所以
  `client.close()` 必须把读写两份句柄都关 —— 只关一侧对端看不到 EOF，观察者不会掉。
