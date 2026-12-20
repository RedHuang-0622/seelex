# application/hub

## 生态位

控制板（`seelex-hub`）的应用层端口面：会话索引、写权仲裁、观察者登记、会话→宿主路由。
依赖方向：`application/hub → contract/hub`（只依赖契约，不依赖 `backend/`）。

P0（`wi-p0-contract`）只交付**端口接口 + 内存实现骨架**：不含淘汰策略、事件扇出、
epoch 持久化——那些分别属于 `wi-p3-lru`、`wi-p1-push`、`wi-p0-lease` / `wi-p1-lease`。

## 端口

| 端口 | 方法 | 语义要求 |
|---|---|---|
| `SessionIndex` | `Put/Get/Remove/List` | Put 前跑 `SessionEntry.Validate`；只交副本；List 按 `SessionID` 稳定升序 |
| `LeaseArbiter` | `Acquire/Renew/Release/Current` | 冲突返回**当前持有者** + `ErrLeaseHeld`；同 UPID 重复 `Acquire` 幂等；旧/同 epoch 复活 `ErrLeaseStale` |
| `ObserverRegistry` | `Register/Get/Ack/Unregister/List` | 同 ID 重复登记 `ErrObserverExists`；`Ack` 只前进（乱序旧 seq 不回退游标） |
| `HostDirectory` | `Bind/Unbind/Lookup/List` | 一会话一宿主；换宿主 `ErrHostConflict`；旧 epoch `Unbind` → `ErrLeaseStale` |
| `EditForker` | `CreateFork/DeleteFork` | 父 sessiond 只返回已校验的 fork plan；板在自身全权写作用域创建 child、绑定父工作区，并在失败路径清理 |
| `SessionResidency` | `Reasons/ApprovalCount/NoteTurnEvent/…` | 五条不可淘汰理由的唯一持有者；`ApprovalCount` 是运行期记账 ∪ 盘上重建身份的并集（只服务读面计数） |
| `SessionStatusLedger` | `NoteChat/MarkViewed/Forget/Flush/Facts/Running/ResetRunning` | 展示状态事实的**唯一账本**（实现 `store/sessionstatus`，由 `boot/hubapp` 装配）；hub 是唯一写者，sessiond 只上报观察（F4） |
| `SessionTopology` | `ListTopo/ReadProvenance/WriteTopo/RemoveParent` | 会话拓扑与溯源的只读/级联端口（实现 `store/sessiontopology`），供 `SessionGraph` 冷启动重建与关闭级联 |
| `SessionGraph` | `Rebuild/PutProvenance/PutEdge/WouldCycle/Start/Close/DetachParent` | 会话指针双向无环图的内存派生索引（`session_graph.go`）：无环校验、深度优先启动与关闭级联、引用计数解边 |
| `WorkerPluginCatalog` | `InstalledWorkerPlugins` | 派发期 Worker 插件存在性校验的板侧窄端口（已装插件名唯一判据；nil = 不校验旧行为）；与 `DispatchBoardManager.WorkerBindingOf`（单次账本反查 role+plugin）配合，`LaunchRequest.WorkerPlugin` 把生效插件传给 launcher |

端口错误与协议错误码是两套东西：端口回答"为什么失败"，`contract/hub` 的 13 个 code 回答
"回给对端的 `error.code` 是什么"；P1 的 RPC 层负责映射（`ErrLeaseHeld → LEASE_HELD` 等）。

## LRU 淘汰口径

`SelectEvictions` 只按 `MaxLiveHosts` 做容量淘汰，空闲时长不产生淘汰。容量分母只包含
没有 busy 理由、且没有 frontend 显式 attach 的 detached 会话；正在运行、后台作业、
审批等待、子会话存活、用户 pin 或当前被前端观察的宿主完全在 LRU 范围之外，既不淘汰，
也不挤占空闲会话的名额。容量超限因此是允许的暂时状态；忙宿主结束或前端 detach 后，
下一个决策点再按 `LastActiveAt` 最旧的先走。`turn.completed/interrupted/failed`
会把该会话刷新为最近活动，并在后台触发一次容量 sweep，完成会话因此尾插到 LRU 最新一端。
LRU 只改变索引驻留状态与 sessiond 生命周期，不改变会话列表；列表只在显式删除时变化。
`MaxIdleMinutes` 与 `idle_timeout` 仅保留旧配置和旧记录兼容。

## 内存实现

`NewMemoryIndex()` / `NewMemoryLeases()` / `NewMemoryObservers()` / `NewMemoryDirectory()`。
`MemoryLeases.Now` 可注入时钟（测试过期与 epoch+1 接管用），`nil` 时用 `time.Now`。

**不是**生产实现：进程重启即丢，且 epoch 不落盘——双写防护依赖 store 的 `lease_epoch`
（D9/D12）。判据见 `memory_test.go`（`go test ./application/hub/...`）。

## 推送面：`Fanout`（`wi-p1-push`，决策 D15）

`push.go` 在登记表之上实现**观察者模型**（不是轮询、没有扫描循环、没有后台协程）：

```go
fanout := hub.NewFanout(hub.FanoutOptions{ReplayCap: 1024, ReplayBytesCap: 4 << 20})
sub, _ := fanout.Register(ctx, contracthub.Observation{ /* ... */ QueueCap: 64, FromCursor: 5 })
event, _ := fanout.Publish(ctx, hub.Event{SessionID: "s-1", Kind: hub.PushKindEvent, Payload: raw})
frame, err := sub.Next(ctx) // 阻塞等待（事件驱动），断线时 sub.Close()
```

重播环同时受**条数上限**（`ReplayCap`，默认 `DefaultReplayCap=1024`）与**payload 总字节预算**
（`ReplayBytesCap`，默认 `DefaultReplayBytesCap=4 MiB`/会话）约束：任一超限都按最旧淘汰，
淘汰后的补播仍走同一套 `gap(replay_truncated)` + `ReplayParams.Truncated` 语义，不新增第二套
丢失判据。单条事件本身超过字节预算时保留最新一条，避免环变空让最新 `seq` 静默丢失。
`Event.Params()` 的 payload 仍只读共享，不复制字节。判据
`TestFanoutReplayRingByteBudgetEvictsOldest`、`TestFanoutReplayRingCountAndByteCapsBothApply`、
`TestFanoutReplayRingKeepsNewestOversizedEvent`、`TestFanoutReplayByteBudgetKeepsSeqMonotonicAndAck`
（`push_bytes_test.go`）。

三条承诺，与实施规格 §1 D15 逐字对应：

| 承诺 | 实现要点 | 判据（`push_test.go`） |
|---|---|---|
| 按会话保序 | 每会话单调 `seq`（从 1 起）；**分配 seq 与入队在同一临界区**，并发 `Publish` 也是同一顺序 | `TestFanoutTwoObserversSameSessionContiguousSeq`、`TestFanoutConcurrentPublishKeepsPerSessionOrder` |
| 背压丢最新 | 队列满丢**当前**事件（绝不丢最旧：会在观察者那里造中间空洞），推 `gap`；连续第二轮超限 → `terminal=true` 并自动注销，要求重注册 | `TestFanoutSlowObserverGetsQueueFullGap`、`TestFanoutSecondOverflowClosesStream` |
| 重连 replay→synced | 补播起点是**每会话游标** `Cursors[sessionID]`（B1）：两个会话各自确认到哪就各补各的缺口；该会话无游标时退回全局 `from_cursor`（旧驱动兼容）。补播后 `synced`；环已滚过的段先发 `gap(replay_truncated)`，不假装补全 | `TestFanoutReconnectPerSessionCursorsReplayEachSession`、`TestFanoutReconnectFromCursorReplaysThenSynced`、`TestFanoutReplayTruncatedEmitsGap` |

断开即注销：`Subscription.Close()` 摘运行态 + 注销登记（幂等），观察者表长度归零；
判据 `TestFanoutUnregisterClearsTableAndGoroutines`（含 goroutine 数前后对比）。

`gap` 帧的字段形状（对驱动的承诺，`GapParams`）：

```json
{"session_id":"s-1","from_seq":7,"to_seq":9,"dropped":3,"cursor":6,
 "reason":"queue_full","resync":"reconnect","terminal":false}
```

- `from_seq..to_seq`：**被丢弃**的 seq 闭区间（丢最新，所以恒为队尾之后那一段）；
- `cursor`：观察者最后确认的 seq（发出 gap 时读，驱动带 `from_cursor=cursor` 重连即可拿不重复的补播）；
- `reason`：`queue_full`（队列满）/ `replay_truncated`（重播环已滚过）；`resync`：`reconnect` / `replay`；
- `terminal=true`：实时流已关闭，这条 gap 之后不会再有帧，必须重注册（`omitempty`，false 不上线）。

`event` / `session_state` / `board_event` 帧的 params 是 `EventParams`
（`{session_id, seq, kind, at, payload}`）；`replay` 是 `ReplayParams`（一次一个会话，
带 `from_seq/to_seq/count/truncated/events`）；`synced` 是 `SyncedParams`（`cursors` 给出
每会话已投递到哪）。

`EventParams.source_seq` 是可选持久水位：它指向 sessiond message store 中的源事件，
与 lane 分配的 `seq` 绝不混用。`Fanout` 的全局锁只保护观察者/会话登记边界；
每会话的 seq、重播环与分发由该 lane 独占，因此不同会话的发布不会共享同一把
分发锁。

hub 不拥有会话事件库。`EventLogReader` 只提供 legacy `Tail` 读面，供迁移、旧
busy 重建与孤儿审批兼容；`host.append` 在 v20 只返回迁移错误。会话正文、
审批/作业 host facts 与 workspace 审计都由 sessiond 写入既有 message/draft
或 execution-fact store。

## 会话指针图索引（`SessionGraph`，`session_graph.go`）

`SessionGraph` 是上级拓扑表（`store/sessiontopology`）与下级档案溯源（`parents` /
`launch`）的**内存派生索引**，由 `Reindex` 冷启动遍历重建，并在运行期随 `session.create{child}`、
`PutEdge` 与 `Close` 同步更新。

- **无环校验**：`WouldCycle(parentID, childID)` 沿溯源向上遍历，拒绝成环边。
- **深度优先启动**：`Start(ctx, targetID, hooks)` 先唤醒未在线的上级（菱形结构只处理一次），再拉起目标会话。
- **深度优先关闭**：`Close(ctx, nodeID, hooks)` 先解除父到子边（`WriteTopo` 置 `end`）并从子溯源摘除父（`RemoveParent`），仅当子会话再无其它父方时才递归关闭后代。
- **状态与忙闲推导**：名下有在跑下级、自身无在飞回合的上级会话推导为 `pending`，且 `subsession_alive` 理由改从图索引推导（不再依赖进程内计数），重启后仍然成立。
- 原 `host.subsession.reclaim` 与 `SubsessionReclaimer` 已于 v35（B10c）退役删除，跨会话关闭统一走 `SessionGraph.Close` 级联。

hub 同时维护在线 frontend 的 hello 身份、PID 与连接：`frontend.close` 只吊销并终止
调用方；全局 `board.shutdown(wait=true)` 先收完全部 sessiond，再关闭全部 frontend，
最后由 hub 自身退出。

`SettingsOwner` 是 hub 侧单调版本源：scoped patch 以 JSON merge 累积并原子持久化到
hub state dir。`host.register` 下发完整 snapshot；delta 投递出现版本断档时，
hub 改用 `settings.snapshot` 补全目标宿主。

**已接线**（`wi-p1-push-rpc`）：`application/hub/server` 把 `Fanout` 接到了管道面上——
`observer.register` 登记后该连接起**逐连接推送循环**（`Subscription.Next` → 帧写线上），
`observer.ack` 推进游标，`observer.unregister` 幂等注销；连接断开/写失败一律关订阅。
那条链路的实现与判据见 `server/README.md` 的「观察者推送」一节。
