# hub 索引重建 + last_seq 回读（wi-p3-reindex）

- 日期：2026-11-01
- 角色：infra
- 上游：[`docs/arch/session-split-implementation-spec.md`](../arch/session-split-implementation-spec.md) §4 P3 的 `wi-p3-reindex`
- 状态：**已落地**（判据 1–5 全绿，`go test -race` 见文末）

## 1. 三句话

1. P1 的 `SessionIndex` 只由 `session.create` / `host.register` 填内存，hub 重启后为空——**会话在列表里消失**是表面症状，真正的故障是推送 seq 从 1 重新编号。
2. 现在冷启动会扫 store 数据根重建索引，并把每会话**内容里的最大已落盘 seq**灌成推送 seq 的起点，因此重启后的新事件 seq **严格大于**重启前最大值。
3. 单条目录读不出来只让那一条进 `board.state.index_errors`（带原因），重建照常完成；`last_seq` 读不出来的会话**不索引**（fail-closed），因为给 0 当起点会让新号与盘上旧号相撞。

## 2. 真因链（为什么"只重建目录"不够）

P2 实测留下的事实：**推送 seq 与落盘 seq 是两套编号**。

| 编号 | 分配点 | 生命周期 |
|---|---|---|
| 落盘 seq | `boot/hub_journal.go`（`last+1`，启动时从盘上续起） | 持久，随事件库文件 |
| 推送 seq | `application/hub/push.go` 的 `sessionStream.next++` | **只在本进程内存**，重启归零 |

观察者的去重键是 `(session_id, seq)`。hub 一重启，推送 seq 又从 1 开始，而驱动手里的游标停在旧的较大值上——于是**新事件被当成旧事件丢掉**（不报错、不 gap，静默丢失）。所以重建索引时必须顺手把推送 seq 的起点抬到盘上事实：这是本工作项的一半工作量，也是"禁止只扫目录名"这条禁令的由来（目录名是 hash，既不含会话 ID 也不含 seq）。

## 3. 落点与关键判断

| 层 | 文件 | 做什么 |
|---|---|---|
| 契约 | `contract/hub/board.go` | `SessionEntry` 增 `LastSeq uint64 \`json:"last_seq"\``（session.list / board.state 直接可读） |
| 应用 | `application/hub/reindex.go` | `StoreScanner` 端口 + `Reindex()`（纯逻辑：扫描结果 → 索引行 + seq 起点）+ `ReportedIndex`（把重建报告挂在索引上，供 board.state 读） |
| 应用 | `application/hub/push.go` | `Fanout.SeedSeq(sessionID, lastSeq)`：**只抬不降**，0 视为无信息 |
| 存储 | `store/session_scan.go` | `SessionScanner`：逐目录读 `metadata/guide.json`（身份）、`metadata/message.json`（标题/更新时间）、`framework-events.json`（最大 seq）；坏目录收进 `Failures` 继续扫 |
| 存储 | `store/sessionstore.go` | 抽出 `readEventLogFile` / `readEventLogFilePresent`，让"什么算损坏"只有一处判据（持锁读与冷启动扫描共用） |
| 装配 | `boot/hub_index.go`、`boot/hub.go` | 数据根 = `<dir(StorePath)>/sessions-json`（与 `resolveLeases` / `buildHostEventJournal` 同一口径）；`RunHub` 在**服务端装配之前**跑重建 |
| 观察面 | `application/hub/server/methods.go` | `board.state` 增 `reindex{scanned,indexed,seeded,failed,root,elapsed_ms}` 与 `index_errors[{path,session_id,reason}]` |

四条设计取舍（每条都有反例形态）：

- **身份只认内容**：`guide.json` 的 `session_id` 必须与目录名 `session-<hash(session_id)>` 对得上；对不上就报坏，不"猜一个"。目录被改名/错拷时，猜错的后果是把 A 的写入记到 B 名下。
- **last_seq 取全局最大，不取尾行**：同一份 `framework-events.json` 里有两个写者（宿主事件按 `max+1`，运行时执行事实按自己的 `Sequence`），尾行不保证最大。代价是每会话一次 O(字节) 读，只在启动时发生一次。
- **seq 不可确定 → 不索引**：事件库中间有坏行时 `decodeEventLog` 显式报错，该会话进 `Failures` 且**不进索引**。给 0 当起点比不给更危险。
- **标题/更新时间是装饰**：`message.json` 读不出来只影响排序，不判坏（装饰性事实不该有否决权）；`state` 一律 `dormant`、`busy_reasons` 一律为空——冷启动时没有宿主在跑是事实，busy 只能由运行期事实（心跳/审批打开）写入，不许从盘上猜。

## 4. 判据与实测

| 判据 | 用例 | 实测 |
|---|---|---|
| 1) 3 个会话目录（含已落盘事件）→ 冷启动 → `session.list` 3 条且 `last_seq` 与盘一致 | `boot/hub_reindex_test.go` `TestHubReindexColdStartAndSeqContinuity` | 3 条，`last_seq` = 3 / 7 / 0（与盘上一致）；重建耗时 **58.4ms** / 重启 **25.5ms**（3 会话） |
| 2) 重启后再发事件 seq **严格大于**重启前最大值（逐条） | 同上（走"先落盘再推"的真实顺序，落盘 seq 与推送 seq 同时断言） | 盘上 7 → 重启前 8 → 重启后 **9 / 10 / 11** |
| 3) `from_cursor=重启前最大值` 重连只收新事件 | 同上 + `application/hub/push_seed_test.go` `TestFanoutFromCursorAfterRestartGetsOnlyNewEvents` | 重连首帧是 `synced`（无 `replay`），随后只收到 9/10/11；纯扇出用例里 8、9 两条，1..7 一条不吐 |
| 4) 一条目录写坏 → 重建仍成功，坏的一条在 `board.state` 可见 | `TestHubReindexKeepsGoingOnCorruptDirectory` + `store/session_scan_test.go` `TestSessionScannerIsolatesCorruptDirectory` | `session.list` 2 条（好的两条 `last_seq` 2 / 4），`board.state.index_errors` 1 条：`project-e3b0c44298fc1c14/session-73080d64391e0d4a：metadata/guide.json 不是合法 JSON` |
| 5) 100 会话重建 < 1s | `store/session_scan_test.go` `TestSessionScannerScalesTo100Sessions` | 预热后三次 **230.8ms / 294.6ms / 444.4ms**，中位数 **294.6ms**（本机裸循环 100×3 次文件操作为 142.6ms，可见余量来自文件系统本身） |

补充用例：`application/hub/reindex_test.go`（索引写失败仍灌 seq 起点、重复 session_id 取较大 seq、数据根整体读不出只进报告不致命、`ReportedIndex` 交副本）、`store/session_scan_test.go` `TestSessionScannerRefusesSessionWithCorruptEventLog`（事件库坏行 → 不索引）。

## 5. 已知边界 / 没做的

1. **`from_cursor` 的补播仍是桥**：重启后重播环为空，`from_cursor < 盘上最大值` 的观察者拿不到历史（`replay_truncated` 明说丢哪一段）。真正的"补播"要用事件库读面重建 replay——属于 P3 之后（可挂在 `wi-p3-backpressure` 的恢复路径上），本次不做。
2. **扫描是每会话整份读事件库**：现阶段的取舍（正确性优先）。若单会话事件库到几十 MB 级，需要在 store 侧加"末 seq 索引"或尾部快扫，届时判据 5 的预算要按新口径重测。
3. **`project_id` 无法从盘上恢复**：目录名是 `project-<hash>`，hash 不可逆；`SessionEntry` 目前也没有 project 字段。等 P4 驱动接入需要按项目筛会话时，得在 guide.json 里补齐 project 标识（新字段，向后兼容读）。
4. **busy/pin 理由不从盘上恢复**：冷启动一律为空。崩溃前若有 `awaiting_approval`，重启后该审批不会自己恢复（审批 broker 仍是内存态，见 `docs/arch/hitl-control-plane.md` 的 H0）。
5. **注入式 `Index` + `StorePath` 同时给定时**，重建会把盘上会话并进注入索引；当前没有"只重建不合并"的开关（暂未出现需要）。

## 6. 复现

```powershell
go test ./store/ -run 'TestSessionScanner' -count=1 -v
go test ./application/hub/ -run 'TestReindex|TestFanoutSeed|TestFanoutFromCursorAfterRestart' -count=1 -v
go test ./boot/ -run 'TestHubReindex' -count=1 -v
go test -race ./application/hub/... ./contract/hub/... ./boot/... ./store/
```
