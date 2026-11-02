# 阶段 4 判据实测：父拿到的结果与子产出逐字一致（含失败 / 超时 / 强杀）

工作项 `wi-m4-verify`（`m4-result`）。判据出处：`docs/2026-11-08-subsession-isolation/HANDOFF.md` §6 阶段 4 ——
「父会话拿到的结果与子进程实际产出一致，含失败/超时路径」。

本文件是**证据包**，用例在 `test/subsession_result_acceptance_test.go`（只动 `test/**`，生产代码零改动）。

## 跑法

```powershell
$env:SEELEX_PROCESS_TEST=1
go test ./test/ -run TestSubsessionResult -count=1 -v
```

不带 `SEELEX_PROCESS_TEST=1` 一律 **skip**（跳过文案由 `requireProcessGate` 给出，含开关名与跑法）。
非 Windows 机器另 skip（`requireWindowsProcessTable`：进程表读数不可用，判据 3/4 无从核）。

## 判据 → 用例 → 结论

| 判据 | 用例 | 结论 |
|---|---|---|
| 1 正常路径四格逐字一致 | `TestSubsessionResultParentReadMatchesDisk` | 绿（真子进程 + 真 hub + 本地 mock provider，正文来自真回合） |
| 2 失败路径 `failed`/`Error`/`ExitCode` | `TestSubsessionResultFailurePathCarriesErrorAndExitCode` | 绿（`failed` 是**子进程自己写**的，非父补） |
| 3 被强杀仍产出终态、不把 `running` 当成功 | `TestSubsessionResultHardKillStillYieldsTerminal` | 绿（`taskkill /F`，父补终态 + `exit=` 留痕） |
| 4 超时落进「已死」分支、不新开数据面 | `TestSubsessionResultDeadlineKillFallsIntoDeadChildBranch` | 绿（与被强杀同一个现场、同一份文件） |
| 5 不得重放（断连重读同结论） | 四条用例收尾各走一次 `assertNoReplay` | 绿 |
| 门禁文案可复现 | `TestSubsessionResultGateWording` | 绿 |

父侧跑的是**生产同一份代码**：`boot.NewSubsessionSpawner`（选项带 `Parent`/`Reports`/`WorkUnits`）→
`Spawn` → `cmd.Wait()` 之后的唯一读点（`boot/subsession_spawn.go` 的 `(*subsessionProcess).Wait`
→ `subsessionReadback.read`）→ `ReadbackOf`。子侧是真 `seelex-sessiond`（`./infra/sessiond` 现场构建）。
两侧共享的只有**盘上那份 JSON**。

## 判据 1：父侧 / 盘侧 / 盘上文件原文（同一次运行）

父侧现场：`scene=子已收口 exit=0（err=<nil>）backfilled=false`

父侧原文（`ReadbackOf`，四格统一编码比字节）：

```json
{"status":"done","summary":"阶段4判据实测：父读到的这四个字段必须与盘上那份逐字一致。","result_json":{"bytes":85,"rounds":1,"text":"阶段4判据实测：父读到的这四个字段必须与盘上那份逐字一致。"},"ended_at":"2026-11-02T12:25:15.3153611Z"}
```

盘侧原文（另一个 `store.Stores` 句柄 `Load`）：

```json
{"status":"done","summary":"阶段4判据实测：父读到的这四个字段必须与盘上那份逐字一致。","result_json":{"bytes":85,"rounds":1,"text":"阶段4判据实测：父读到的这四个字段必须与盘上那份逐字一致。"},"ended_at":"2026-11-02T12:25:15.3153611Z"}
```

盘上文件原文（`storeworkunit.FileName` 定位，WalkDir 枚举，全仓只有这一份）：

```json
{"schema_version":1,"node_id":"impl-wi-m4-verify-done","session_id":"impl-wi-m4-verify-done","main_session_id":"sess-m4-result-parent","goal":"","status":"done","unit":{},"subsession":{"pid":17992,"role":"impl","kind":"teammate","parent_upid":"sess-m4-result-parent|e1|p11664|2026-11-02T12:25:14.5833932Z","work_item_id":"wi-m4-verify-done"},"summary":"阶段4判据实测：父读到的这四个字段必须与盘上那份逐字一致。","history":null,"result_json":"eyJieXRlcyI6ODUsInJvdW5kcyI6MSwidGV4dCI6IumYtuautTTliKTmja7lrp7mtYvvvJrniLbor7vliLDnmoTov5nlm5vkuKrlrZfmrrXlv4XpobvkuI7nm5jkuIrpgqPku73pgJDlrZfkuIDoh7TjgIIifQ==","worktree":{},"started_at":"2026-11-02T12:25:14.9038026Z","ended_at":"2026-11-02T12:25:15.3153611Z","updated_at":"2026-11-02T12:25:15.3153611Z"}
```

> 收口怎么发生（别读成「父杀了它」）：子进程是常驻宿主，`done` 只在 `Serve()` 返回 nil /
> `ErrHostStopped` 时写（`boot/sessiond_record.go` 的 `outcome`）。本用例走的是生产那条：
> 驱动 `session.evict` → hub 下发 `host.drain` → 子 drain（`ErrHostStopped`）→ 收口退出 → 父 `Wait()`。

## 判据 2：失败路径（子进程自己写的 failed）

```
父侧现场：exit=1（err=<nil>）scene=子已收口 backfilled=false status="failed"
           error="boot: 连不上 hub: pipe=\\\\.\\pipe\\seelex-m4-nohub-5940-1793622325007547600: context deadline exceeded"
父侧原文：{"status":"failed","summary":"","result_json":null,"ended_at":"2026-11-02T12:25:35.1664518Z"}
盘侧原文：{"status":"failed","summary":"","result_json":null,"ended_at":"2026-11-02T12:25:35.1664518Z"}
```

（`error` 那一行是 Go `%q` 的原文 —— 反斜杠成对加倍；管道名本身是 `\\.\pipe\seelex-m4-nohub-…`。）

三格齐全：`status=failed`、`error` 非空（原文是子进程 register 失败的报错）、`exit=1`（父侧观察值，
与记录里 `subsession.exit_code` 同一次失败）。`backfilled=false` 是关键：这条终态是**子写的**，
不是父补的。

## 判据 3：被强杀（`taskkill /F`）

强杀**之前**盘上那份是 `running`、`EndedAt` 零值（用例先断言这一点，否则这条用例证不了什么）：

```
父侧现场：exit=1（err=<nil>）scene=子未收口 backfilled=true status=failed
           error="子进程在写出收口前退出(exit=1)"
父侧原文：{"status":"failed","summary":"","result_json":null,"ended_at":"2026-11-02T12:25:45.6587736Z"}
盘侧原文：{"status":"failed","summary":"","result_json":null,"ended_at":"2026-11-02T12:25:45.6587736Z"}
```

父侧走的是「已死 + 记录非终态 → 按 `MarkTerminal` 纪律补终态」这条分支（`Backfilled=true`），
**没有把 `running` 当成功**（`status` 是 `failed`，`EndedAt` 非零），`Error` 里带 `exit=`。

## 判据 4：超时（deadline 到期先 kill，再走「已死」分支）

```
父侧现场：exit=1（err=subsession 被父进程终止：deadline 到期（3s））scene=子未收口 backfilled=true
           status=failed error="子进程在写出收口前退出(exit=1)：subsession 被父进程终止：deadline 到期（3s）"
父侧原文：{"status":"failed","summary":"","result_json":null,"ended_at":"2026-11-02T12:26:00.4922601Z"}
盘侧原文：{"status":"failed","summary":"","result_json":null,"ended_at":"2026-11-02T12:26:00.4922601Z"}
```

与被强杀**同一个现场**（`子未收口`）、同一个终态词、同一份记录文件（该子会话名下文件数 == 1）：
超时没有新开数据面。

## 判据 5：不得重放（结果只来自盘上那份）

四条用例收尾各做三件事，全部通过：

1. **读不写**：回读之后文件字节与回读之前逐字相同（判据 1 那次 776 字节，判据 3 554，判据 4 624）。
2. **断连重读**：关闭驱动连接 → 重连（新 `driver_id`，`session.list` 通）→ 用**新 `store.Stores` 句柄**
   `Load` → 结论与回读那份逐字相同。
3. **读点幂等**：同一 `sub_id` 再 `ReadbackOf` 一次，交回同一份（`Wait` 幂等，不重读第二遍）。

## 回归四条门槛（本轮结论）

| 命令 | 结论 |
|---|---|
| `go build ./...` | 绿（exit 0，无输出） |
| `go vet ./...` | 绿（exit 0，无输出） |
| `go test ./test/ -run TestTUIDependsOnlyOnContractLayers -count=1` | 绿（`--- PASS … (1.99s)`） |
| `go test ./e2e/ -count=1` | 绿（`ok github.com/RedHuang-0622/seelex/e2e 32.477s`） |
| `go test ./test/ -run TestSubsessionResult -count=1 -v`（带开关） | 绿（5 条，52.777s） |

基线 flaky 白名单（`application/hub/server` 三条 + `boot` LRU 一条）本轮**未命中**。

## 本轮看出的两处缺口（未改，交 leader 决）

1. **派活通道没接**：`backend/engine/assemble/runtime_subsession_spawner.go` 的 `delegateWorkerSubsession`
   只做「spawn → `Wait()` → 回读」，**没有把这一轮的活交给子进程**（子进程的回合只从 `host.deliver` 进，
   spec 里不带任务正文）。于是父自有回合里走这条路，子进程会一直常驻，父只能等到 ctx 到期
   （→ kill → `failed`）。本闸证明的是**结果通道**成立，不是「父派活 → 子跑 → 父拿结果」整链成立。
2. **「干完即退」不存在**：子进程的 `done` 只在 `Serve()` 返回 nil / `ErrHostStopped` 时有（板子
   drain/kill）；父消失后的自我 drain 走 `ErrHubClosed` → `failed`。今天没有任何「跑完一件活自己退场」
   的路径，靠的是板子 `session.evict` / LRU 淘汰来收口。
