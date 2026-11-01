# 锁热点护栏口径修正：30ms 阈值一字不改，把测量改成站得住的

工作项：`wi-p6-lock-hotspot-stability`（2026-11-05）
对象：`store/lock_hotspot_test.go` 的 `TestCommitNotBlockedByFullHistoryRead`
测量工具：`store/lock_hotspot_dist_test.go`（`-tags lockdist`，不是判据）
机器：Windows / amd64，`go1.26.1`，仓库 worktree `seelex-driver-wi-p6-lock-hotspot-stability`

## 0. 结论

- **判定：抖动，不是真持锁超预算。** 依据是 §1 的 `median(extra) = −12.4113ms`
  （远小于 30ms），且 20 次里 15 次 `extra` 为**负**（并发提交比"裸基线"更快）——
  一个真的"读者占着 messageMu 不放"不可能让写者变快。
- **阈值未改**：`extraBudget = 30 * time.Millisecond` 仍是 30ms（`git diff` 里
  它是上下文行，无 `+/-`；行号从 101 移到 115 只是因为上方补了 14 行说明）。
- **测量改法**（不动任何断言口径）：warmup 3 次 → 5 轮，每轮"读前基线 + 并发
  提交 + 读后基线"取基线较小值 → 判据落在 5 轮 `extra` 的**中位数**上。
- **改后 `-race` 连跑 10 次：10/10 PASS**（逐次读数见 §4）。
- **仍会红**：让读者在 `messageMu` 内 sleep 60ms（复刻 C2 之前的病态形态）后，
  `median(extra) = 104.1068ms` → **FAIL**（见 §6）。

## 1. 改前：同一测量 `-race` 连跑 20 次（判定依据）

命令（旧口径，单次对比）：

```
go test -tags lockdist ./store -run TestDistCommitVsFullRead -race -v
```

原始输出（`DISTROW` 每行一轮；每轮的 baseline 仍是旧口径"3 次取中位"）：

```
DISTROW iter=01 baseline=30.6683ms latency=16.6210ms extra=-14.0473ms
DISTROW iter=02 baseline=36.0137ms latency=15.5734ms extra=-20.4403ms
DISTROW iter=03 baseline=22.7092ms latency=12.8430ms extra=-9.8662ms
DISTROW iter=04 baseline=32.7110ms latency=31.8172ms extra=-0.8938ms
DISTROW iter=05 baseline=25.1407ms latency=12.4927ms extra=-12.6480ms
DISTROW iter=06 baseline=24.6366ms latency=12.5085ms extra=-12.1281ms
DISTROW iter=07 baseline=31.5210ms latency=44.4560ms extra=+12.9350ms
DISTROW iter=08 baseline=26.5566ms latency=15.2407ms extra=-11.3159ms
DISTROW iter=09 baseline=28.0202ms latency=15.6089ms extra=-12.4113ms
DISTROW iter=10 baseline=28.9483ms latency=16.1647ms extra=-12.7836ms
DISTROW iter=11 baseline=30.4372ms latency=21.6269ms extra=-8.8103ms
DISTROW iter=12 baseline=50.9959ms latency=24.5838ms extra=-26.4121ms
DISTROW iter=13 baseline=78.0294ms latency=23.4996ms extra=-54.5298ms
DISTROW iter=14 baseline=38.5274ms latency=73.9567ms extra=+35.4293ms
DISTROW iter=15 baseline=81.7035ms latency=15.8656ms extra=-65.8379ms
DISTROW iter=16 baseline=108.2669ms latency=192.9356ms extra=+84.6687ms
DISTROW iter=17 baseline=72.0542ms latency=13.2126ms extra=-58.8416ms
DISTROW iter=18 baseline=49.8007ms latency=89.0032ms extra=+39.2025ms
DISTROW iter=19 baseline=69.3551ms latency=53.8478ms extra=-15.5073ms
DISTROW iter=20 baseline=38.6538ms latency=19.3060ms extra=-19.3478ms
DISTSTAT baseline median=36.0137ms p90=78.0294ms min=22.7092ms max=108.2669ms
DISTSTAT latency median=19.3060ms p90=73.9567ms min=12.4927ms max=192.9356ms
DISTSTAT extra median=-12.4113ms p90=35.4293ms min=-65.8379ms max=84.6687ms
```

| 量 | median | p90 | min | max |
|---|---|---|---|---|
| baseline | 36.0137ms | 78.0294ms | 22.7092ms | 108.2669ms |
| latency（并发提交） | 19.3060ms | 73.9567ms | 12.4927ms | 192.9356ms |
| extra | **−12.4113ms** | 35.4293ms | −65.8379ms | 84.6687ms |

## 2. 为什么这不是"锁被持太久"

`extra = latency − baseline` 是**两个各自抖动 5 倍**的量相减：

- baseline 自己就在 22.7ms 与 108.3ms 之间跳（同一份数据、同一个提交路径、同
  一台机器，差别只来自 GC / 页缓存 / race 运行时 / 磁盘刷写时机）；
- 所以"一次对比"的结论由噪声决定：同一份**未改动**的代码，单次读数可以是
  −65.8ms（绿），也可以是 +84.7ms（红，超过 30ms 预算 2.8 倍）。
  现场记录：`docs/2026-11-02-driver-remote-ports/p4-read-latency-lock-hotspot.md`
  §1/§2 里 7 次散点从 −43.3ms 到 −3.5ms，另有一次 +57.651ms 的 FAIL；本轮重跑
  又见到 −35.1ms / +14.8ms / −35.3ms / −16.0ms 混合通过。
- 结构性事实也支持"没有读者独占"：读路径 `withPublishedHead` 只做一次无锁 head
  快照，解码在锁外（`store/message_rows.go`），写者根本不排在读者后面；该侧另有
  不依赖耗时的结构性判据 `TestMessageReadDecodeOutsideWriterLock`。

因此 `median(extra) ≤ 30ms`（实际为负）+ 只有尾部越线 = **抖动**，按"改测量、
不动阈值"处理。

## 3. 改后的测量（`store/lock_hotspot_test.go:108-208`）

1. **warmup 3 次**：提交成本随 head/分片体积单调增长，前几次读数天然偏慢，一律
   不计入任何读数。
2. **每轮三点**：读前基线（无竞争）→ 读者被 `publishedReadHook` 钉在解码边界上
   时发起提交 → 读后基线（无竞争）。基线取**两者较小值**：读后基线处在与并发
   提交相同的缓存温度，用来抵消"head 随提交单调长大"的漂移；取小值意味着宁可
   低估基线，判据**偏严不偏松**。
3. **5 轮取中位数**：单轮的 GC/IO 毛刺（本机实测单轮仍可到 +137ms）不再决定
   结论；而"读者持锁"这类真回归是**每轮都中**的，中位数照样越线（§6 实证）。
4. `absoluteCap = 500ms` 兜底保留，逐轮检查。

## 4. 改后 `-race` 连跑 10 次（逐次）

命令：`go test ./store -run TestCommitNotBlockedByFullHistoryRead -race -count=1 -v`

| # | 5 轮 extra 明细 | median(extra) | 结论 |
|---|---|---|---|
| 1 | [232.8µs, −13.1921ms, −530.7µs, 2.0092ms, −1.2285ms] | −530.7µs | PASS |
| 2 | [13.4447ms, 15.203ms, −838.4µs, 4.7794ms, 2.4128ms] | 4.7794ms | PASS |
| 3 | [−415.2µs, −1.0082ms, −2.105ms, −2.2701ms, 9.1407ms] | −1.0082ms | PASS |
| 4 | [−991.4µs, −4.3439ms, −2.9876ms, 8.9456ms, 1.6104ms] | −991.4µs | PASS |
| 5 | [−2.8697ms, 3.3707ms, −3.7733ms, −1.6735ms, −3.8072ms] | −2.8697ms | PASS |
| 6 | [−99.4µs, 1.5009ms, −437µs, −2.1272ms, −4.7497ms] | −437µs | PASS |
| 7 | [24.341ms, 11.4827ms, 21.1147ms, −11.1236ms, −55.6068ms] | 11.4827ms | PASS |
| 8 | [90.5195ms, −10.9775ms, 36.4348ms, −5.253ms, −5.3098ms] | −5.253ms | PASS |
| 9 | [−686.5µs, 2.1508ms, −1.4719ms, 5.179ms, 5.0519ms] | 2.1508ms | PASS |
| 10 | [137.2421ms, 21.0057ms, 1.8572ms, −2.884ms, 3.6828ms] | 3.6828ms | PASS |

**10/10 PASS**，10 个中位数里最大的是 11.4827ms（预算 30ms，余量 2.6 倍）。
注意第 8/10 次单轮仍有 90.5ms / 137.2ms 的毛刺——旧口径必然因此翻红，新口径把
它归到尾部而不改变结论；这正是"改测量"要解决的问题。

## 5. 阈值未改的证据

`git diff store/lock_hotspot_test.go` 中：

```
@@ -100,6 +114,8 @@ func TestCommitNotBlockedByFullHistoryRead(t *testing.T) {
 		payload     = 8 * 1024
 		extraBudget = 30 * time.Millisecond
 		absoluteCap = 500 * time.Millisecond
+		warmupRuns  = 3
+		rounds      = 5
```

`extraBudget` 行无 `+/-` 前缀 = 未改动（值仍 30ms；行号 101 → 115 只因为上方补了
14 行说明注释）。断言也没放宽：旧的 `if extra > extraBudget`（单次）换成
`if median > extraBudget`（5 轮中位），判据仍是同一个 30ms、同一条失败路径。

## 6. 注入证明：这条护栏仍然会红

临时把 `store/message_rows.go` 的 `withPublishedHead` 改成"读者在 messageMu 内
解码 + 60ms 延迟"（复刻 C2 之前的病态形态；测完已 `git checkout --` 复原，
`git status` 里该文件干净）：

```go
store.mu(key, moduleMessage).Lock()
head, err := store.readMessageHeadLocked(key)
...
if hook := publishedReadHook; hook != nil { hook() }
time.Sleep(60 * time.Millisecond) // INJECT-TEMP
store.mu(key, moduleMessage).Unlock()
```

实测（`-race`）：

```
lock_hotspot_test.go:192: 第 1 轮：裸基线 19.0062ms / 并发提交 109.8157ms / 额外等待 90.8095ms
lock_hotspot_test.go:192: 第 2 轮：裸基线 17.3208ms / 并发提交 121.4276ms / 额外等待 104.1068ms
lock_hotspot_test.go:192: 第 3 轮：裸基线 29.2329ms / 并发提交 140.9547ms / 额外等待 111.7218ms
lock_hotspot_test.go:192: 第 4 轮：裸基线 30.5072ms / 并发提交 94.4845ms / 额外等待 63.9773ms
lock_hotspot_test.go:192: 第 5 轮：裸基线 17.4458ms / 并发提交 177.555ms / 额外等待 160.1092ms
lock_hotspot_test.go:198: 逐轮额外等待 [90.8095ms 104.1068ms 111.7218ms 63.9773ms 160.1092ms]；中位=104.1068ms（预算 30ms）
lock_hotspot_test.go:205: RED: 全量历史读让提交多等（中位）104.1068ms，超过预算 30ms；逐轮增量 [...]
--- FAIL: TestCommitNotBlockedByFullHistoryRead (21.61s)
FAIL	github.com/RedHuang-0622/seelex/store	23.639s
```

注意注入时**每一轮**都越线（63.9ms ~ 160.1ms），中位数判定不受"哪一轮运气好"影响。

## 7. 包级结果

```
go test ./store -count=1        → ok  github.com/RedHuang-0622/seelex/store  165.122s  (exit=0)
go test ./store -race -count=1  → ok  github.com/RedHuang-0622/seelex/store  163.879s  (exit=0)
gofmt -l store/lock_hotspot_test.go store/lock_hotspot_dist_test.go → （空）
go vet ./store / go vet -tags lockdist ./store → （无输出）
```

## 8. 代价

护栏本身从 1 轮 4 次提交变成 3 次 warmup + 5 轮 × 4 次提交 + 5 次全量读，
`-race` 下 6s → 8~28s（机器繁忙时接近上限）。换来的是同阈值下的可重复结论。

## 9. 仍未做

- 没有把 `GOMAXPROCS` 固定下来：多轮中位的方案在当前机器上已 10/10 稳定，固定
  GOMAXPROCS 会让读数偏离真实并发形态，留作"如果换更抖的机器再上"的备选。
- 没有做"相对倍数"之类的替代判据（那是被明令禁止的收场方式）。
