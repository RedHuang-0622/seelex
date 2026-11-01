# wi-p2-recover：宿主崩溃接管（epoch+1 / interrupted / 时间线无洞）

> 里程碑：P2 · 工作项 `wi-p2-recover`（父规格 `docs/arch/session-split-implementation-spec.md` §1 D9/D10/D28、§4 P2）。
> 本文只记**这一项**做了什么、判据在哪、读数是多少；设计理由仍在父规格里。

## 1. 交付物（代码）

| 面 | 落点 | 一句话 |
|---|---|---|
| 时间线读法（判定"未完成回合"） | `contract/hub/timeline.go` | `JournalEvent{Seq,Kind,At,Payload}` + `OpenTurns()` 纯函数：`turn.started` 开案、终止事件结案；`TurnStartedPayload.Epoch` 是归属依据 |
| 事件库读面 | `application/hub/journal.go` | `EventJournal.Tail(session, …)`（带落盘 seq、升序），内存实现同步实现 |
| 生产事件库读面 | `boot/hub_journal.go` | `Tail` 从 store 的会话事件库读回，跳过同一份文件里其它子系统的执行事实；读失败如实报错（不返回空切片冒充"没事件"） |
| 接管补写 | `application/hub/server/recover.go` | `recoverAfterTakeover`：`OpenTurns` → 只补 `epoch < 本次授予` 的回合 → 走同一条 `host.append`（先落盘再扇出）；`takeoverRecord` + `Takeovers()` 是判据的读数面 |
| 接线 | `application/hub/server/lease.go` | `host.register` 授予成功后（`epoch=0` 的新一届）跑恢复；回执新增 `previous_epoch` / `takeover` / `interrupted_turns` |
| 宿主角色的期号与日志 | `boot/sessiond_host.go` | `turn.started` 载荷带起跑期号；接管时宿主自己打印 `epoch A → B（上一任已失联）… 上一轮未完成回合=…` |
| 观测装配 | `boot/hub.go` | `HubApp.Journal()` 交出事件库读面（诊断与判据用，写面仍只走协议） |

## 2. 判据证据（逐条）

| # | 判据 | 用例 / 读数 |
|---|---|---|
| 1 | `kill -9` 宿主后 30s 内新宿主拿到 `epoch+1`；旧宿主没收到 `lease_revoked` 也要能解释 | `test/sessiond_recover_process_test.go: TestSessiondHostRecoverAfterRealKill`（3 个**真进程**宿主，`cmd.Process.Kill()` = `TerminateProcess`/`SIGKILL`）实测：kill→接管 **29.73s / 29.80s / 29.99s**（均 ≤ 30s），`epoch 1 → 2`（三条会话各自）；其中「租约到期 → 接管」延迟 **62ms / 98ms / 101ms**（到期判定轮询 20ms + 一次注册 RTT）。进程内用例把 30s 用假时钟跳过：`kill → 可接管 = 31s`，真实墙钟 1.08s。日志解释：`接管 session=…：未推 host.lease_revoked：旧宿主的连接已随进程消失，路由表里没有收件人（不需要推）；旧写权由 epoch fencing 兜底` |
| 2 | 崩溃时正在跑的回合在时间线上是 `interrupted`（不是 `completed`），驱动侧能看到 | 两个用例都断言：驱动（观察者）收到 `turn.interrupted`，载荷 `{turn_id, epoch, reason:"host_crashed", previous_epoch, recovered_by_epoch, recovered_at}`，且 `turn_id` 等于崩溃前那一轮的 id；负向用例 `TestSessiondHostTakeoverDoesNotTouchFinishedTurns` 证明**跑完**的回合不会被补成 interrupted |
| 3 | 崩溃前后事件按 `(session_id, seq)` 连续无洞（逐条断言） | `assertContiguous` 逐条断言三处 seq：驱动推送（`seq=1..N`）、`Tail` 落盘（`seq=1..N`）、接管后继续追加；并断言落盘条数 == 推送条数（先落盘后推）。实测一条会话：`[turn.started, item.delta, item.delta, turn.interrupted, turn.started, item.delta, turn.completed]` = `seq [1..7]` |
| 4 | 接管后 `resume` 同一会话能继续跑完一个新回合 | 两个用例都在接管后 `turn.on` 同一 `session_id`，断言新回合 `turn.started → item.delta → turn.completed` 接在 interrupted 之后（seq 继续，不重号） |
| 5 | 并发 3 个会话各自崩溃各自接管、互不干扰；`go test -race` 绿 | `TestSessiondHostCrashTakeoverMarksInterruptedAndKeepsTimelineContinuous`（3 会话并发接管，假时钟）+ 进程级用例（3 个真进程并发 kill）。接管记录逐条核对"补写的回合号是自己的"，互不串台；`go test -race ./test/ -run 'SessiondHost(.*Recover|Crash|Takeover)'` 绿 |

### 复跑命令

```powershell
# 进程内（假时钟跳过 30s）：约 3s
go test ./test/ -run 'TestSessiondHostCrashTakeover|TestSessiondHostTakeoverDoesNotTouch' -count=1 -v
# -race
go test -race ./test/ -run 'TestSessiondHostCrashTakeover|TestSessiondHostTakeoverDoesNotTouch' -count=1
# 真进程 kill -9：约 50s（要等真实 30s 租约到期）
$env:SEELEX_PROCESS_TEST="1"; go test ./test/ -run TestSessiondHostRecoverAfterRealKill -count=1 -v -timeout 240s
```

## 3. 接管时序（行为面）

```
宿主进程 A（epoch=N）            板（epoch 唯一真相在 store）           宿主进程 B
   │ register(epoch=0) ────────────▶ Acquire → epoch=N，落盘
   │ ◀───────────────────── lease{N, expires=N+30s}
   │ turn.started{epoch:N}
   │ item.delta…
   ✗ 被 kill -9（不 drained / 不 deregister / 不中断回合）
                                   │ 30s 内无人续租 → 租约**自然到期**（不判 PID！）
                                   │ B: register(epoch=0) → Acquire 视为无持有者 → epoch=N+1
                                   │ ① Tail 读时间线 → OpenTurns → 找到 epoch=N 的未结回合
                                   │ ② 补写 turn.interrupted{reason:"host_crashed", previous_epoch:N,
                                   │    recovered_by_epoch:N+1}（先落盘、再扇出）
                                   │ ◀── register 回执 {epoch:N+1, takeover:true, interrupted_turns:[…]}
                                   │ turn.started{epoch:N+1} → … → turn.completed
```

三条不变式：

1. **崩溃判据只有租约到期**（D28 的 30s）。不看 PID（PID 会复用）、不看连接（断线可能只是管道坏了）。旧宿主若复活，任何写都是 `EPOCH_STALE`。
2. **补写恰好一次且早于新回合**：补写发生在 `host.register` 回执之前，新宿主拿到回执才知道自己拿到写权，因此不可能抢在补写前面写自己的 `turn.started`；归属判据（`epoch < 本次授予`）保证不会误伤新回合，幂等（interrupted 落盘即结案，重复扫描得到空集）。
3. **不假装成功、也不静默丢弃**：上一轮留下的是 `turn.interrupted` + 原因 + 期号归属；读时间线失败则**明说没补**（`takeoverRecord.Note` + 日志），而不是回一张"一切正常"的脸。

## 4. 已知边界（本项**不做**，如实登记）

1. **hub 重启后的推送 seq**：落盘 seq 持久（`Tail` 可读、恢复判定可用），但推送 seq 仍是 `Fanout` 的进程内计数；hub 重启后同一会话会重放一段重复推送 seq。补齐在 P3（`wi-p3-reindex`）。
2. **in-flight 文件不是判据**：`<dataRoot>/sessiond/inflight/<sessionID>.json`（`wi-p2-host` 落的现场提示）仍然保留，但**恢复只认时间线**。理由：时间线是可读回的事实（含 seq），文件只是"进程自己的便签"；两套判据并存就会出现"文件说有、时间线说没有"的分叉。若崩溃发生在"标记已写、`turn.started` 还没落盘"之间，时间线上就没有这一轮——也就没有需要补写的回合（不会有半截输出被当成完成）。
3. **同 epoch 双写**不在本项：由 `EPOCH_STALE` + `UPID` 逐段比对拦住（`wi-p1-lease`）。
4. **多 hub** 不成立：epoch 在 store、租约行有文件锁，但"索引/路由/推送"仍是单板派生数据（P3 之前不考虑多板）。
5. **`turn.started` 载荷新增 `epoch`** 属于**加字段**（老数据没有这一格）：`OpenTurns` 把 `epoch==0` 当"可能未完成"（fail-closed）。

## 5. 踩到的一条 Windows 事实（别再踩）

**宿主侧 `Close()` 会被一次挂起的同步读卡住。** `*os.File` 包着的命名管道在 `internal/poll` 眼里是同步文件：`FD.Close` 会等挂起的 `ReadFile` 返回，而板在拒绝一次 `host.register`（`LEASE_HELD`）之后**不会**关连接（那不是致命错误）。于是"注册被拒 → Close"会把调用方永久卡在这里（`go test` 180s 超时转储里能直接看到 `internal/poll.(*FD).Close` 在 `semacquire`；`CancelIoEx` 对同步句柄无效，实测）。

两条实践结论：

- **接管不要靠"反复 RunHost 直到成功"**：先等租约到期（`LeaseArbiter.Current` 报无有效租约），再申请一次。真实接管方本来就是新进程。
- 真实宿主注册失败时是 `os.Exit`（`infra/sessiond/main.go`），不会被这次 Close 卡住；但任何"失败后还要继续在同一进程里干活"的调用方都得知道这个坑。
