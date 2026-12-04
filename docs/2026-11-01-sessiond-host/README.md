# wi-p2-host：让 `seelex-sessiond` 真正托管一个会话（判据与读数）

> 里程碑：P2 · 工作项 `wi-p2-host`（父规格 `docs/arch/session-split-implementation-spec.md` §2/§3/§4 P2）。
> 本文只记**这一项**做了什么、判据在哪、读数是多少；设计理由仍在父规格里。

## 1. 交付物（代码）

| 面 | 落点 | 一句话 |
|---|---|---|
| 宿主事件与下行形状 | `contract/hub/hostevents.go` | `HostEvent` 词表（turn.started / item.delta / turn.completed\|interrupted\|failed / notice）+ `host.append`/`host.deliver`/`host.interrupt`/`host.drain`/`host.kill`/`turn.on` 的参数与回执 |
| 事件库端口 | `application/hub/journal.go` | `EventJournal.Append`（**返回落盘序号**）+ 内存实现（测试/自检） |
| 板侧接线 | `application/hub/server/hostlink.go` | `host.append` 先落盘再 `Publish`；`turn.on`/`turn.off` 翻译成宿主下行；`host.drained` 记录；会话路由表 |
| 事件库装配 | `boot/hub_journal.go` | 落点是 store 的会话事件库（`framework-events.json`，append-only 行日志），seq 从盘上续起 |
| 板连接（客户端） | `boot/hostsock.go` | hello → 请求/回执关联 → 下行收件箱；Windows 上拆双工句柄（见 §5） |
| 宿主主循环 | `boot/sessiond_host.go` | register（upid+epoch）→ heartbeat（10s，兼续租）→ deliver 跑回合 → append 上行 → drained+deregister；interrupt/drain/kill |
| 会话装配 | `boot/sessiond_assembly.go` | `boot.InitApplication` 的 12 个依赖（同一数据根、无前端）；`EngineTurnRunner` 接既有 `EnginePort` |
| 在途标记 | `boot/sessiond_inflight.go` | `<dataRoot>/sessiond/inflight/<sessionID>.json`（原子写），供 `wi-p2-recover` 判定未完成回合 |
| 入口参数 | `infra/sessiond/main.go` | `-store` / `--session-id` / `--pipe-path` / `--state-dir` |

## 2. 判据证据（逐条）

| # | 判据 | 用例 / 读数 |
|---|---|---|
| 1 | 无窗口下跑完一个完整回合，事件经观察者收到且时间线连续 | `test/sessiond_host_test.go: TestSessiondHostRunsTurnAndPushesContinuousTimeline`（脚本引擎，`turn.completed`）+ `test/sessiond_process_test.go: TestSessiondHostProcessColdStartMemoryAndTurn`（真二进制，`turn.started → turn.failed`）。推送 seq = `[1 2 3 4]` / `[1 2]`，逐条连续 |
| 2 | 冷启动装配 ≤ 3s（进程启动 → host.register） | 进程级用例实测三组 `[233 78 128] ms`，中位数 **128 ms**（首次含磁盘冷读）。宿主自己打印：`冷启动：进程启动 → host.register 完成 Xms`。跑法：`SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSessiondHostProcess -count=1 -v` |
| 3 | 单宿主常驻 RSS ≤ 350MB | 实测 **23.3 MB**（`readRSSBytes` = Windows Working Set，`Cb` 已按结构体大小填；填 0 会报出 3MB 这种假读数） |
| 4 | 落盘失败时观察者不得先看到该事件 | `test/sessiond_host_test.go: TestSessiondHostAppendDoesNotPushWhenJournalFails`（`FailNext>0`：pushed=0、事件库为空；恢复后 first seq=1）+ `application/hub/server/hostlink_test.go: TestHostAppendPersistsBeforePushing`（`LastSeq=0`、`JOURNAL_FAILED`） |
| 5 | heartbeat 每 10s 一次且能续租；停心跳 30s 后过期、新宿主 epoch+1 | `test/sessiond_host_lease_test.go: TestSessiondHostHeartbeatRenewsLeaseAndExpiryHandsOverEpoch`（假时钟：`ExpiresAt = now+30s` → 续租后仍 `now+30s` → +31s 过期 → epoch `1 → 2`） |
| 6 | 优雅退出先 drained、再 deregister；endpoint/租约干净释放；`-race` 全绿 | `test/sessiond_host_lease_test.go: TestSessiondHostGracefulExitDrainsThenDeregisters`（`Lifecycle() = [host.drained@…, host.deregister@…]`、`acked_seq` = 最后落盘序号、租约 `Current` 报无、hub 退出后 endpoint 文件消失）；`go test -race ./application/hub/... ./test/ -run 'SessiondHost|HostAppend|TurnOn'` |

## 3. 退出顺序与写权（行为面）

```
信号/板 drain          kill
      │                 │
      ├─ 停心跳          ├─ 停心跳
      ├─ 不再接 deliver  ├─ 中断在途回合
      ├─ 等在途回合(≤30s，到点则中断)
      ├─ host.drained{acked_seq}
      ├─ host.deregister
      └─ 关连接          └─ 关连接（租约靠 TTL 30s 过期）
```

写权只认 store：任何 `EPOCH_STALE` / `LEASE_HELD` / `host.lease_revoked` 都立刻停写并退出（不重试、不猜）。

## 4. 已知边界（本项**不做**，如实登记）

1. **推送 seq 与落盘 seq 是两套编号**：落盘 seq 持久（事件库），推送 seq 是 `Fanout` 的进程内计数（重启从 1 起）。驱动去重键仍按 `(session_id, seq)`，因此 hub 重启后同一会话会重放出一段重复 seq——补齐要靠 P3 从 store 重建重播环（`wi-p3-reindex`）。
2. **subsession 装配与崩溃接管**分别是 `wi-p2-sub` / `wi-p2-recover`；本项只落 in-flight 标记，不做接管。
3. **宿主与板同写一个会话目录**：宿主进程的运行时会话事件也落在同一 `framework-events.json`。P2 的用例里宿主回合不写执行事实，因此未观察到交错；跨进程同文件追加的纪律属 P3（`wi-p3-store`）。
4. **真实回合需要账号/供应商**：进程级用例在本机（无 `config/accounts.yaml`）跑出 `turn.failed`，这是真实结局；成功路径由脚本引擎用例覆盖。

## 5. 踩到的两处 Windows 事实（别再踩）

- **一条连接不能在两个 goroutine 上同时读和写**：`internal/poll` 为同一个 poll.FD 维护共享偏移，`-race` 会报在 `addOffset`。板侧早有 `splitDuplex`，本项把它导出为 `hubsrv.SplitDuplex`，宿主与测试驱动都用它拆句柄。
- **`GetProcessMemoryInfo` 的 `cb` 必须填结构体大小**：填 0 不报错但返回不可信读数（实测把 ~23MB 报成 3MB）。判据 3 的数字因此必须来自填对 `cb` 的实现。
