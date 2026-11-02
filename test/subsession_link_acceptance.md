# 判据 1/2/4 实测记录（wi-m1d-anchor）

## 本件做了什么：两处锚翻掉 + 三条判据变成真跑通

上一件（wi-m1-link）在 `test/subsession_link_test.go` 里立过一条"缺缝闸"：`findParentIdentitySeam`
一旦在 `boot/` 里扫到父身份注入面（`SubsessionSpawnerOptions.Parent/Reports`，或集合外的新导出方法），
用例就 `Fatalf`，文案是"请把判据 1/2 从不可达改成实测"。`ae0e4f30`（wi-m1c-reap）把这两个字段导出来了，
闸到点，本件把它拆掉，换成经生产入口真起进程的实测。

| 锚 | 上一件 | 本件 |
|---|---|---|
| 缺缝闸（`findParentIdentitySeam` / `knownSpawnerExports`） | 断言"缺的就是这一条缝" | **删除**，换成 `TestSubsessionSpawnCommandStartsRealSessiondChild`（真起进程） |
| `wantOrphan`（`TestSubsessionChildDiesWithHardKilledParent`） | `true`（"父死了子还活着"是预期） | `false` + 正向断言：父被 `taskkill /F` 后子进程还活着就 `Fatal` |

生产代码一行未改（本件所有权 `test/**`），只**用** wi-m1c-reap 导出的装配面。

## 判据 1：子进程是真 `seelex-sessiond`（PID + 完整命令行逐项）

`SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSubsessionSpawnCommandStartsRealSessiondChild -count=1 -v`
（现场 `go build ./infra/sessiond`，不是替身；父身份取自真 `register` 落在 hub 里的 `SessionEntry.UPID`，
不是测试里编的字符串）

```
判据 1 实测：pid=19708 ppid=22016
命令行原文：<T>\001\seelex-sessiond.exe --role=subsession --kind=teammate --session-id=impl-wi-m1d-anchor --parent-upid=sess-link-parent|e1|p24932|2026-11-02T07:42:36.5638289Z --spec=<T>\002\data\state\subsession-spec\spec-impl-wi-m1d-anchor-22016-1.json --store=<T>\002\data\sessions --state-dir=<T>\002\data\state --pipe-path=\\.\pipe\seelex-m1-proc-22016-1793605355561881700
判据 1 注册实测：hub 的 session.list 里有 sub=impl-wi-m1d-anchor state=active upid=impl-wi-m1d-anchor|e1|p19708|2026-11-02T07:42:37.1000218Z
```

（`<T>` = `C:\Users\…\AppData\Local\Temp\TestSubsessionSpawnCommandStartsRealSessiondChild…`，只为好读而缩写。）

断言逐项 `strings.Contains`：真 exe 全路径、`--role=subsession`、`--kind=teammate`、`--session-id=<sub>`、
`--parent-upid=<父 UPID.Key()>`、`--spec=`；另加 `PID>0`、`ppid==本测试进程`、回执字段与入参一致。
"真 sessiond" 的更强证据是它**自己**注册进真 hub（真 exe + 真命名管道 + 真 lease）：`upid.pid` 必须等于回执 PID。

## 判据 2：两条显式收尸路径 + 最坏形态（父被 `taskkill /F`）

| 路径 | 连跑三次的实测 | 5s 复查 |
|---|---|---|
| 2a `Shutdown(reason, 20s)` | 返回 1.244s / 1.695s / 3.745s；PID 在 1.23s / 1.67s / 3.73s 内消失；登记簿归 0 | 仍不在 |
| 2c `KillAll(reason)` | 返回 1.316s / 1.552s / 1.063s；PID 在 1.31s / 1.55s / 1.06s 内消失；登记簿归 0 | 仍不在 |
| 2b 父被 `taskkill /F` | 子进程 1.79s / 1.14s / 0.97s 内消失 | 仍不在 |

2c 是本件补的：上一件只把 `KillAll` 当收尾 no-op 用。`Shutdown` 是"先 Kill，再等全部 Wait 返回（有 deadline）"，
`KillAll` 是"不再等"的强杀入口（父自己都要立刻死了）。两条入口都真把 PID 带走，"不残留孤儿"才算在两条路径上都成立。
登记簿由 `Wait` 的收尾 goroutine 摘（`KillAll` 不等 Wait），所以用有界轮询而不是固定 sleep 猜时间。

判死口径带**命令行指纹**（`processInstance{pid, marker}`），不按 PID 号认：满载连跑时 Windows 会立刻把刚死的号
发给下一个进程，只按号判会把"我们那个已死、号被别人拿走"读成"又活了"。这条在本件之前的三连跑里真撞上过一次。

2b 的归因证据（子进程自己写下的原文，证明动的是兜底②而不是别的巧合）：

```
归因实测（兜底②原文）：[sessiond] 父进程 pid=26296 已不在进程表里（强杀/崩溃）：子进程自我 drain 退出
hub 读面：子会话 impl-wi-m1d-anchor 现在是 state=dormant（不再是 active）
```

归属说清：2b 的子进程是**本测试进程** exec 的，不在被杀父的 Job 里，所以它证明的是兜底②（子侧 parentwatch，
`boot/subsession_parentwatch.go`，轮询 1s）。兜底①（父持有 Job 的 `KILL_ON_JOB_CLOSE`，OS 级、立即）的证明在
in-package 用例 `boot/subsession_reap_test.go:TestSubsessionJobCloseKillsChildWithoutKill`（只关 Job 句柄、不发 Kill，
子进程仍消失）。两条兜底各有各的证据，不互相冒充。

## 判据 4：父会话行能否读到子进程 —— **半绿**（归阶段 2）

```
判据 4 实测（半绿，归阶段 2）：父会话 sess-link-parent 名下 subsession_count=1，
身份投影=[{sub_id=impl-wi-m1d-anchor pid=0 role="" kind="" parent_upid="" state=""}]（有没有一条 pid=19708：false）；
上报载荷原文仍只有 sub_id —— map[string]any{"upid": h.upid, "sub": map[string]any{"sub_id": subID}}, nil
```

- 会话级（`subsession_count`）**绿**：父子关系在板上读得到（上报口通到真 hub，转发失败即 `Fatal`）；
- 身份级（`pid/role/kind/parent_upid`）**红**：`boot/sessiond_host.go` 的 `ReportSubsessionSpawned` 载荷仍只有
  `sub_id`，没有身份投影的生产者。这是阶段 2 的活，本件如实记录，**不把半绿写成绿**。

防"半绿被悄悄修好"的锚：`sourceAnchorSubsessionSpawnPayload` 读 `boot/sessiond_host.go` 的原文
（`map[string]any{"upid": h.upid, "sub": map[string]any{"sub_id": subID}}`，spawned/exited 两处）。形状一变，
用例立刻失败并指向"请把判据 4 改成断言身份可读"。

## 连跑 3 次（全绿）

| 轮次 | 两个用例耗时 | `go test` 总耗时 | 外层（含编译） |
|---|---|---|---|
| 1 | 35.72s + 36.55s | 72.948s | 1:46 |
| 2 | 53.03s + 20.59s | 74.956s | 1:25 |
| 3 | 32.41s + 19.31s | 52.686s | 1:00 |

## 回归四条门槛

| 门槛 | 结论 | 实测 |
|---|---|---|
| `go build ./...` | 绿 | exit 0，13.4s |
| `go vet ./...` | 绿 | exit 0，7.9s |
| `go test ./test/ -run TestTUIDependsOnlyOnContractLayers` | 绿 | `ok …/test 1.442s`，exit 0 |
| `go test ./e2e/ -count=1` | 绿 | `ok …/e2e 29.858s`，exit 0 |

本件新增/改写的两个用例默认跳过（要构建两个真二进制并起子进程），开关与同目录其它进程级用例同一口径：
`SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSubsession -v`。

## 复跑

```
SEELEX_PROCESS_TEST=1 go test ./test/ -run "TestSubsessionSpawnCommandStartsRealSessiondChild|TestSubsessionChildDiesWithHardKilledParent" -count=1 -v
```

原始日志：`_logs/final-run{1,2,3}.log`、`_logs/e2e-run1.log`（`_logs/` 是本地落盘区，按 `.gitignore` 不入库）。
