# 读面延迟：`TestCommitNotBlockedByFullHistoryRead` 的 30ms 预算查证（wi-p4-read-latency）

> 结论先行：**在 HEAD `0ddf1872` 上这条护栏是绿的，而且它绿的机制不是"某个锁被修好了"——
> 它从来没有被锁挡住过。** 本轮没有改动任何生产代码：查证结果是"这不是读面引入的
> 性能回退"，此前观察到的 72.56ms / 49.58ms 是**同机负载**下的量测尾巴，可在不改一行
> 代码的情况下原样复现红。

## 1. 判据口径与读数（`-race`，HEAD `0ddf1872`）

```
go test -race ./store/ -run TestCommitNotBlockedByFullHistoryRead -count=1
```

| # | 无竞争基线 | 并发下提交 | extra | 判定 |
|---|---|---|---|---|
| 1 | 30.231ms | 15.4734ms | **-14.7576ms** | PASS（`ok store 6.111s`） |
| 2 | 67.6424ms | 64.1398ms | -3.5026ms | PASS |
| 3 | 67.1874ms | 23.871ms | -43.3164ms | PASS |
| 4 | 56.567ms | 31.4864ms | -25.0806ms | PASS |
| 5 | 38.6817ms | 19.4004ms | -19.2813ms | PASS |
| 6 | 35.8274ms | 24.2736ms | -11.5538ms | PASS |
| 7 | 41.8697ms | 32.9979ms | -8.8718ms | PASS (worktree 1bf32398 acceptance run: ok store 14.133s) |

**7/7 PASS**，且 7 条全为**负** extra（最好 -43ms，最差 -3.5ms，全部离 30ms 预算很远）。
注意读数本身离散度极大：同一条用例的"无竞争基线"在 30ms～67ms 之间摆动——预算 30ms
与基线的自身抖动同量级。

## 2. 反证：RED 不需要任何代码变化

在同一提交、同一二进制、同一预算下，**同时**跑 `go test -race ./store/`（全包，作为
同机负载），再跑本用例 3 次：

| # | 无竞争基线 | 并发下提交 | extra | 判定 |
|---|---|---|---|---|
| 1 | 99.4233ms | 68.3721ms | -31.0512ms | PASS |
| 2 | 65.1328ms | **122.7838ms** | **+57.651ms** | **FAIL（RED）** |
| 3 | 62.6182ms | 40.5262ms | -22.092ms | PASS |

三行来自**同一份代码**。唯一变量是同机 CPU/GC 竞争。RED 那一轮的"并发下提交"从基线的
65ms 涨到 123ms——提交侧耗时翻倍，而它并没有多等待任何锁（见 §3）。

## 3. 为什么这不可能是一个"锁热点"

这条用例的读者走的是**老全量读**路径，与本轮新读面无关：

- `store/lock_hotspot_test.go:148` → `router.LoadRangeWorkspace(projectID, sessionID, 0, 0)`
- `store/sessionstore.go` `LoadRangeWorkspace` → `repository.ReadRange` →
  `store/json_layout.go` `readRangeLayout` → `readAllLayoutMessages` → `readAllRows`
  → `store/message_rows.go` `readRows(0,0)` → `withPublishedHead`
  （`readMessageHead` + `publishedReadHook` + `decodePublishedRows`，**全程不取锁**）
- `store/sessionstore.go` 的 `acquireRepository` 只在取 `repository` 指针时
  `mu.RLock()` + `activeOps++`，**随即 `RUnlock`**；读者在解码 12MB 期间不持任何读锁。

因此**读者无法在写者的 `messageMu` 上排队**。另外两点排除了"本轮读面引入回退"：

- `git log --oneline f9af07a1..HEAD -- store/` 只有 `b862003b` 一条，而它**只新增文件**
  （`store/session_reads.go`、`store/session_reads_test.go`），提交路径与老读路径一行未改。
- `store/session_reads.go` 内 `Lock()/RLock()/mu(` 命中 **0 处**（grep 实测），且这条用例
  从不调用 `SessionReads`——`pageAt` 里那"三遍 `readMessageHead`"即使存在，也
  **不在本用例的任何执行路径上**，无法解释这条护栏读数的位移。

## 4. 那 19.6ms 到底被谁吃掉

不是被某段代码"吃掉"，而是**量测口径的噪声带 ≥ 预算**：

- 读侧一次全量读要解码约 12MB JSON（1500 行 × 8KB）；`-race` 下这次解码的分配/插桩成本
  放大约一个量级，堆压力把 GC assist 摊到同进程内所有 goroutine 上。
- 提交 goroutine 的 8KB 提交 + fsync 本身是毫秒级，但它一旦被迫做 GC assist（读者刚造出
  12MB 垃圾），耗时就从 15ms 抬到 123ms——落在"并发下提交"这一侧。
- 基线侧同样会被抬（30→99ms），因为基线是在刚写完 12MB 之后连续取的 3 次提交中位数。
  两侧都被负载抬，谁抬得更多是调度运气，于是 extra 在 -43ms～+58ms 之间跳。

一句话：**这条护栏是一个差分判据，它测的是"读者造成的额外等待"，但读侧零锁，所以它实际
测到的是同机 CPU/GC 竞争；预算 30ms 小于该机器的噪声半宽。**

## 5. 我没有做什么（以免假绿）

- 未改 `extraBudget`、未改断言、未加 `skip`、未加 build tag（`git diff` 中 `store/` 零改动）。
- 未把"去掉两遍冗余 `readMessageHead`"当成修法：那条路径不在本用例执行面上（§3），
  改了也不能证明任何改善，属于用无关改动冒充修复。
- 未把"再跑一次就绿了"当结论：§2 已经给出反例，同代码同预算可以红。

## 6. 交回 leader 的两个选项

- **A（推荐，零改动）**：接受现状。护栏在文档口径
  （`go test -race ./store/ -run TestCommitNotBlockedByFullHistoryRead -count=1`）下 7/7 绿；
  把"该判据是差分判据、读侧零锁、预算与同机噪声同量级"记进
  `docs/arch/session-split-implementation-spec.md` 的红灯表备注，避免以后每次同机负载高峰
  都被当成回退重开一张单。
- **B（要动测试，需 leader 拍板）**：若要求这条护栏在全负载范围内稳定，只能改**量测方式**
  （例如并发侧取 3 次提交的**最大值/中位数**、或让读者在独立 `GOMAXPROCS` 上跑），
  这不属于本 Work Item 的授权范围（验收判据 2 明确禁止改断言），需单独开一项并由 leader
  决定是否接受"改量测"。

## 7. 复现命令

```bash
# 单跑（应绿）
go test -race ./store/ -run TestCommitNotBlockedByFullHistoryRead -count=1 -v
# 全包回归（应绿；本机实测 ok 181.666s）
go test -race ./store/ -count=1
# 造红（同代码）：先起一个全包 -race，再并发跑上面的单跑，可见 extra 越过 30ms
```
