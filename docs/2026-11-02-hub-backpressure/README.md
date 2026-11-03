# hub 背压硬化：连接写超时 + 慢驱动隔离（wi-p3-backpressure）

- 日期：2026-11-02
- 角色：infra
- 上游：[`docs/arch/session-split-implementation-spec.md`](../arch/session-split-implementation-spec.md) §1 D15 / §4 P3 的 `wi-p3-backpressure`
- 状态：**已落地**（判据 1–5 全绿，`go test -race` 见文末）

## 1. 三句话

1. P1 的推送循环里 `WriteFrame` **没有上界**：驱动不读 → 64KB 管道缓冲填满 → 推送协程被按在 `WriteFile` 里，收场手段只剩「关连接」——把「写不出去」当成了「连接坏了」，也看不出谁慢、慢到哪一帧、丢了什么。
2. 现在写侧统一套上**每次写系统调用的上界**（默认 5s，`SetWriteDeadline` → Windows 是 IOCP 定时器 + `CancelIoEx`，Unix 是 poll 超时），超时即判「对端不读」：落一条 `PushWriteFailure` + 一行日志 → 摘订阅 → 断连接；**不是**定时器扫描，也**不是**另起协程放弃。
3. 丢的是**帧**不是**事件**：驱动带 `from_cursor` 重注册即可经 `replay` 补齐，补不回来时是 `gap(replay_truncated)`；卡死驱动对其它会话/其它观察者的影响实测为 0（邻居卡死期间，healthy 的 20 条事件 `median=736µs / max=5.8ms`，与无邻居基线同量级）。

## 2. 真因链（为什么"关连接兜底"不算背压）

| 环节 | P1 的事实 | 后果 |
|---|---|---|
| 写帧 | `runPushLoop` 直接 `state.writer.WriteFrame(wire)` | 管道满 → 阻塞在系统调用，**无上界** |
| 收场 | `signalPushStop` 只发信号，注释里明说"写可能卡在对端管道缓冲上，等待会把调用方拖住" | 退出只能靠 `conn.Close()` 兜底 |
| 可观测 | 写失败只有一行 `写 X 失败: %v` | 超时与断线混为一谈，"对端不读"这个事实在日志里消失 |
| 扇出 | `Fanout` 有界队列 + 丢最新 + gap | **这一层是好的**，问题全在最后一公里的写 |

分界线很清楚：`Fanout` 的背压负责「别把板的内存吃光」，写超时负责「别让一条不读的管道把 hub 的协程按死」。两者都在才叫背压（禁止项「用定时器扫描代替事件驱动」与「无限长写入阻塞主循环」各自被这两层挡住）。

## 3. 落点与关键判断

| 层 | 文件 | 做什么 |
|---|---|---|
| 传输 | `application/hub/server/write_timeout.go` | `boundedWriter`：给**每一次**底层 `Write` 设 `SetWriteDeadline(now+timeout)` 并在写完后清界；`isWriteTimeout` 只认 `os.ErrDeadlineExceeded` / `Timeout()==true`；`PushWriteFailure` 记录 + `notePushWriteTimeout` 日志 |
| 装配 | `application/hub/server/server.go` | `Options.WriteTimeout`（0 → `DefaultWriteTimeout`=5s，**不提供无上界选项**）；`serveConn` 把写侧包一层 —— 回执、`host.*` 下行命令、观察者推送共用同一份写口，上界只可能漏一处；`hello.features` 增 `backpressure` / `write_timeout`（运维一眼看这块板有没有上界） |
| 推送 | `application/hub/server/push.go` | 写失败分支分流：**超时** → `notePushWriteTimeout` + 摘订阅 + 断连；**其它失败** → 原日志 + 摘订阅 + 断连；两者都带耗时 |
| 读面 | `Server.PushWriteFailures()` | 只追加的记录（观察者、方法、会话、seq、上界、实测耗时、时刻），给测试与运维 |

四条设计取舍（每条都有反例形态）：

- **上界钉在句柄能力上，不钉在"帧"上**：`bufio` 会把一帧拆成多次写（大 payload 先刷缓冲再整块写），逐次设界保证任何一次都能被打断。代价是极端碎片化的写总耗时可能超过一个上界——判据要的是"不会永远阻塞"，不是"精确 5s 一刀"。若改成"每帧一刀"就得把 `SetWriteDeadline` 塞进 `contract/hub.FrameWriter` 的互斥区里，而那是**两个方向共用的协议编码器**，不该知道传输层的截止时间。
- **超时后不再试写 `gap(queue_full)`**：写超时的定义就是"这条管道送不进任何东西"，再写一条 gap 只会再卡一个上界。gap 的语义由重连补齐承担，日志与记录负责"不得静默吞掉"。
- **超时 ≠ 断线，分开记**：`isWriteTimeout` 不把 `ERROR_OPERATION_ABORTED`（关连接打断挂起写）、`file already closed` 算成超时——Shutdown 与断线是正常路径，记成"驱动不读"会诬告驱动。
- **不给"无上界"开关**：`WriteTimeout<=0` 一律取默认值。留一个 0=不限的选项，第一个用到它的人就会用它，然后 P1 的遗留形态原样复活。

## 4. 判据与实测

| 判据 | 用例（`application/hub/server/backpressure_test.go`） | 实测 |
|---|---|---|
| 1) 观察者不读且管道缓冲写满 → hub 在 5s 内断开它 | `TestStalledObserverIsDisconnectedByWriteTimeout`（默认上界，256KB 事件填满 64KB 管道） | **5.05s 断开**（多次运行 5.04–5.33s；Publish 起算 +1 帧编码 ~0.05s；写耗时 5.15s / 上界 5s（到点后 `CancelIoEx` + 调度，多出 ~0.15s）；记录 1 条「obs-stalled / event / sess-1 / seq=1」；连接读到 **EOF**；日志一条：`push: observer=obs-stalled 写 event 超时（… 耗时 5.153s 上界 5s: i/o timeout）——对端不读，这一帧未送达，按 queue_full 记一笔并断连…` |
| 2) 同一时段另一观察者一条不少、延迟无可测抬升 | `TestStalledObserverDoesNotDelayOtherObservers`（上界故意给 60s：整条用例里邻居**必须一直卡着**，不能被中途的超时摘掉；先量无邻居基线） | 基线 20 条 `max=580µs`；有卡死邻居时 20 条 `max=5.831ms / median=736µs`（逐条 seq 保序、一条不少）——毫秒量级，与 60s 的阻塞窗口差四个数量级；healthy 收完 20 条只花 **6ms**，此时邻居已阻塞 **173ms** 仍在阻塞中，读完那一刻 `ObserverCount==2`；`-race` 下读数抬到 `max≈11ms`（插桩开销），结论不变 |
| 3) 被断开者重注册 + `from_cursor` → 能补齐，不卡住 | `TestStalledObserverReconnectsFromCursor`（上界 1.5s） | ack 到 3 → 大帧堵死 → **1.55s 断开**（上界 1.5s）；断线期间来了 5、6 → 新连接 `from_cursor=3` → `replay{4..6, count=3, truncated=false}` → `synced.cursors=6` → 实时 `seq=7`，全程 < 5s |
| 4) 二轮超限关掉实时流后，驱动重注册能继续 | `TestTerminalGapThenReregisterReplays` | `synced` → `event(1)` → `event(2)`（已入队那条）→ `gap{3..4, dropped=2, reason=queue_full, resync=reconnect, terminal=true}`；观察者表归零；**同一条连接**再注册 `from_cursor=1` → `replay{2..6, count=5}` → `synced.cursors=6` → 实时 `seq=7`（关流只作废这条实时流，不作废连接，也不丢事件） |
| 5) Shutdown 时写超时的连接全部干净退出（无协程泄漏） | `TestShutdownStopsStalledWriteCleanly`（上界故意给 30s） | Shutdown **1.12ms** 收完（多次运行 0.01–12ms；说明关连接打断了挂起写，而不是等 30s 上界到期）；`pushWG` 归零、观察者表 0、goroutine 回落到基线 +2 以内 |
| 附：`gap` 自己也写不出去时不得静默消失 | `TestNotePushWriteTimeoutRecordsGapFrames` | 记录 `method=gap / seq=9`（被丢弃区间末端）+ 日志 `写 gap 超时` |
| 附：`QUEUE_FULL` 帧真能送到慢驱动 | 既有 `TestObserverPushSlowObserverSeesQueueFullGapOnly`（管道有空间、队列满） | 慢观察者按序收到 `synced → event… → gap(queue_full)` |

`go test -race ./application/hub/... ./contract/hub/...` 绿（`application/hub/server 18.8s`、`application/hub 4.1s`、`contract/hub 3.6s`）；`go test ./boot/` 绿。

## 5. 已知边界 / 没做的

1. **上界是"每次底层写"，不是"每帧总预算"**：一帧被拆成 N 次写时，最坏总耗时是 `N × WriteTimeout`。现网帧 ≤4MiB、管道 64KB，N 的量级是几十，可接受；若要严格按帧封顶，得把截止时间下沉到 `contract/hub.FrameWriter`（跨传输层，暂不做）。
2. **写超时后不做"降级重放"**：只断连 + 留痕，补齐靠驱动带 `from_cursor` 重注册。若驱动从不 ack，它的 `cursor` 永远是 0，断线期间的事件不会被补播（`from_cursor=0` 表示"不补播"）——这是 P1 既有的语义，属于驱动侧纪律，不在本工作项改。
3. **读侧仍然无上界**：一个只写不读、且永不关闭连接的驱动可以长期占一条读循环协程（一个连接一个协程，不阻塞别人）。要不要给读加空闲超时（比如 10 分钟无帧就断）是策略问题，需要与 `host.heartbeat` 的 TTL 口径一起定。
4. **`gap` 帧写超时只能留痕**：管道满了就再也送不进任何东西，所以「我丢了什么」这条消息在极端情况下必然丢失；驱动只能靠 `replay` / `replay_truncated` 反推。这是"不读的管道"的物理下限，不是实现偷懒。
5. **判据 4 的"必然溢出"曾经靠调度运气**（m6 硬化时实测）：容量 1 + 先不读并不保证溢出——小帧会被 64KB 管道吸掉，推送循环跟得上就根本不溢出。空载复跑里老写法 `-race -count=10` 4/10 红。现在先用一条 1MiB 事件把管道堵死（客户端故意不读），推送循环**结构性**地卡在那次写上，之后的排队/超限才真的必然；顺带把"已入队那条会先送出"这半句也测到了（`event(2)` 在 `gap{3..4}` 之前）。
6. **判据 2 的延迟读数受本机调度噪声影响**（Windows 定时器粒度 ~0.5ms，偶发 10–30ms 毛刺；`-race` 下插桩再放大一个量级）：断言写成「不超过基线 + 200ms 且绝对值 < 500ms」，够挡住"可测抬升"，但不适合当作微秒级基准；写进文档的读数是本机一次运行的代表值。

## 6. 复现

```powershell
go test ./application/hub/server/ -run 'TestStalledObserver|TestTerminalGap|TestShutdownStops|TestNotePushWriteTimeout' -count=1 -v
go test -race ./application/hub/... ./contract/hub/...
go test ./boot/ -count=1
```
