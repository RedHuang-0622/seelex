# 会话加载链路 pprof 观察（2026-12-09）

## 数据集

- 基准：`test.BenchmarkConversationLoad`（`test/conversation_load_bench_test.go`；
  2026-12-10 从 `store/` 整条搬进 `test/`——store 的 I6 测试边界禁止向上 import，
  而这条基准要跑投影与输入索引，详见文件头注释）
- 规模：800 条事件行 / 8 个 message 分片 / 1/23 为用户输入（约 35 条）
- 每次迭代：`LoadEventRangeWorkspace(1,0)`（全量）→ `ProjectConversationEvents` →
  `residency.BuildInputIndex`（全量用户输入索引）
- 机器：11th Gen Intel i5-1155G7（Windows amd64），Go 1.26.1

```text
BenchmarkConversationLoad-8   50   14.15 ms/op   3.33 MB/op   4837 allocs/op
```

## 产物

| 文件 | 内容 |
|---|---|
| `cpu-flame.png` | CPU 火焰图（`/ui/flamegraph` 截图） |
| `syscall-flame.png` | IO/系统调用阻塞火焰图（`go tool trace -pprof=syscall`） |
| `cpu.pprof` / `block.pprof` / `syscall.pprof` / `sync.pprof` | 原始 profile |
| `conversation-load.trace` | 执行 trace |
| `cpu-top.txt` / `syscall-top.txt` / `block-top.txt` | 文本 top |

![CPU 火焰图](cpu-flame.png)

![IO/系统调用火焰图](syscall-flame.png)


复现：

```text
go test ./test -run '^$' -bench BenchmarkConversationLoad -benchtime=50x -count=1 \
  -cpuprofile=cpu.pprof -blockprofile=block.pprof -trace=conversation-load.trace
go tool trace -pprof=syscall conversation-load.trace > syscall.pprof
go tool pprof -http=127.0.0.1:6063 ./test.test.exe cpu.pprof     # 打开 /ui/flamegraph
```

## 结论：谁在吃 IO

### 1. 写/提交路径是 IO 大头（占 syscall 延迟 87.5%）

`syscall-flame.png` 的左侧大块：

```text
SaveCommitWorkspace
→ jsonRepository.WriteCommit → writeCommitLayout
→ storeEngine.messageCommitLocked → messageCommitSyncLocked
→ appendRowsLocked (45.3%)
  → writeShardRowsLocked → appendRowsAndDigest
    → fileSHA256
    → root.OpenSharedRead → root.ReadSharedFile → syscall.CreateFile / ReadFile
  → Sync / Fsync
→ readMessageHeadLocked (~28%) → readModuleHeadFileHeal → os.Open / os.ReadFile
→ ensureLayoutGuide (~7%) → os.ReadFile / WriteAtomic / Rename
```

要点：

- 每次提交都会**重读 head/布局**（`readMessageHeadLocked` 占 28%）再追加分片。
- 追加分片时对内容做 **SHA256**（`fileSHA256`，CPU 侧同样可见），并写 head / guide；
  `Sync/Fsync` 是持久化成本里无法省掉的一段，但它与 head 重读、SHA 叠在同一次提交里。
- `ensureLayoutGuide` 会读旧 guide、gzip 重写、原子替换——每次提交都走。

### 2. 读/加载路径本身不慢（占 syscall 延迟 10.1%）

```text
LoadEventRangeWorkspace
→ jsonRepository.ReadEventRange
→ storeEngine.readRows / decodePublishedRows
→ root.OpenSharedRead → root.ReadSharedFile
→ syscall.CreateFile / ReadFile
```

- 50 次全量读共 84.5ms syscall 延迟 → **约 1.7ms/次**（800 行、8 分片）。
- 读取的主要成本是每个分片一次 `CreateFile + ReadFile`（分片数决定打开次数），
  不是单文件体量；分片解码复用已在 HEAD 里（`decodePublishedRows` 只占 0.99% syscall）。

### 3. CPU 侧最大的读路径成本是「全量用户输入索引」

`cpu-flame.png` 中间大块：

```text
BuildInputIndex (cum 22.8%)
→ SummarizeInputText (cum 22.3%)
  → strings.Fields (flat 5.6%)
  → runtime.stringtoslicerune (4.1%)
  → runtime.countrunes (3.6%)
```

- 索引构建会为**整会话每条用户输入**做 `strings.Fields` + rune 截断；800 行里 35 条
  用户输入就占了 22% CPU。
- 这条路径在 split GUI 目前甚至没有接线（见会话历史/导航的单独结论）；一旦接上，
  每次窗口变化都重算会直接变成可感知的 CPU 成本，应缓存（按 session + 水位）或
  改成按需摘要。

### 4. 阻塞面

`block.pprof` 的 top 是 `dataRootHolder.renewLoop`（后台续租 goroutine），
不是用户读路径；读/写路径的阻塞主要已计入上面的 syscall profile。

## 建议的下一步（只给方向，未改代码）

1. **提交路径**：head/布局在同一次提交内只读一次并复用；`appendRowsLocked` 里的
   `fileSHA256` 与 `Sync/Fsync` 分别评估“必算/可延后”；guide 只在需要时重写。
2. **读路径**：分片数增长时，按 head 的 `shards[]` 直接按需打开（现在已是），
   重点是避免同一请求内重复 `CreateFile`（缓存 fd / 一次批量读）。
3. **全量输入索引**：按 `(session, last_seq, history_offset)` 缓存结果；`SummarizeInputText`
   避免 `strings.Fields`（用一次 rune 扫描做空白折叠与截断），可显著降低 22% 的 CPU。
