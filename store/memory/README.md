# store/memory — 长期记忆账本与数论集合索引（方案 E++）

## 生态位

`store/memory` 是 Seelex 记忆系统 v2（方案 E++，权威架构见 [`docs/arch/memory-system-v2.md`](../../docs/arch/memory-system-v2.md)）的**唯一长期记忆叶子存储包**：项目记忆、全局记忆与 Dot 专属记忆同构的一份追加式账本（`memory.jsonl`）+ 确定性人读渲染件（`MEMORY.md`）+ 纯派生 2-adic 索引（`memory_index.json`）+ 并半格水位状态（`state.json`）+ 审计报告目录。

主要调用方：`kernel/memory/consolidate`、`backend/tool/memory`、`boot/memorydapp`、`test/memory_eval`。

三个作用域只差 baseDir 与子目录那一层（调用方给的是**已经到 `.seelex` 或 `dots/<dot_id>` 这一层**的目录）：

| 作用域 | baseDir | 实际落点 |
|---|---|---|
| `project` | `<项目根>/.seelex` | `<项目根>/.seelex/memory/project/{memory.jsonl,MEMORY.md,memory_index.json,state.json}` |
| `global` | agent 数据根（本身就是 agent 自己的 `.seelex`） | `<数据根>/memory/global/{memory.jsonl,MEMORY.md,memory_index.json,state.json}` |
| `dot` | `<数据根>/dots/<dot_id>`（由 `DotBaseDir` 构造） | `<数据根>/dots/<dot_id>/dots_memory/{memory.jsonl,MEMORY.md,memory_index.json,state.json}` |

**为什么再按作用域分一层目录**：dev 布局下项目根与 agent 数据根可能就是同一个
`.seelex`（从仓库根直接跑 seelex 时就是这样）。不分目录的话两个作用域会写同一份
账本、互相覆盖渲染件——那是最难发现的一类记忆污染。分层之后"两个作用域"在文件系统
上就是两处，`store_test.go` 的 `TestScopesDoNotCollideInSharedSeelexDir` 钉住这条。

## 职责与非职责

**做**：

1. **追加式账本与 OS 内核短锁**：每次改动追加一行（`add` / `update` / `remove`），旧行保留；所有落盘临界区（`ApplyBatchWithCursors`、`AppendRefOnly`、`MarkNeedsRecheck`、`RollbackConsolidation`、`CompactLedger`）受进程内 `sync.Mutex` + OS 内核短排他文件锁（`store/root.WithFileLock`，Windows `LockFileEx` / Unix `flock`）双重保护；
2. **折叠规则与向后兼容**：按文件顺序，同 ID 的最后一条有效改动胜出；折叠结果默认按 `OrderKey`（Stern-Brocot 既约正有理数）与 ID 确定性排序，旧 `memory.jsonl` 缺失新字段时在 Fold 时按确定性规则补算默认值；
3. **确定性渲染与 Inbox 分区**：`MEMORY.md` 不写时间戳、不写绝对路径、不写环境信息——同一个折叠状态必得逐字节相同的输出（前缀缓存友好）。`Confidence == "inferred"` 的推断条目固定渲染在末尾 Inbox 分区，且 `Search()` 默认过滤这些未确认条目；
4. **2-adic 梅森素数位图索引与行号区间检索**：基于梅森素数 $2^{61}-1$ 双哈希生成 64-bit `term_mask` 与 2-adic 二进块位图树，支持 `ReadLineRange` 与 `SearchInRange` 零假阴性剪枝及最小冲突候选集召回；
5. **16×`uint16` b-bit MinHash（32 字节）**：将 16 组独立梅森素数哈希低 16 位紧致打包进 `[8]uint32`（步长 $0.0625$，契约零破坏），严格仅对 `Title + Body` 计算（`ComputeEntryMinHash`，杜绝 ID 污染，0 堆分配），支撑 L1/L2 同义判重；
6. **并半格左指针水位、ACT-R 激活与审计报告**：`state.go` 维护按 $\max$ 单调合并的 `left_cursors`；`index.go` 提供 ACT-R 幂律激活计算；`report.go` 持久化每次收敛的审计报告；
7. **资源有界自动压实与 stat 校验 64-scope LRU 读缓存（方案 E++）**：
   - 单条跨层引用 `Refs` 去重封顶 `MaxRefsPerEntry = 32`，`AppendRefOnly` 命中已有引用或达到上限时走零写快速路径；
   - 写锁临界区内执行原子自动压实（`autoCompactLedgerUnlocked`）：批量写阈值 $R \ge \max(64, \lceil 2.5 \cdot \max(N, 1) \rceil)$、`AppendRefOnly` 阈值 $R \ge \max(3, \lceil 2.5 \cdot \max(N, 1) \rceil)$，保留最新 `ConsolidationID` 尾段以确保 `RollbackConsolidation` 100% 字节级无损回滚；
   - `Load` / `LoadWithIndex` 内置 64-scope LRU 读缓存（`ledgerReadCache`，`sync.RWMutex` + `atomic.Uint64`），通过 `os.Stat(mtime, size)` 校验跨进程一致性，同进程写入/压实/回滚立即刷新或失效；
8. **零分配流式分词与 mini-IDF 词法检索**：`ForEachToken` 单遍零分配提取 ASCII 词（≥2）与 CJK 2-gram，配合轻量 EN/ZH 停用词过滤与 mini-IDF 加权排序；
9. **整批无损回滚与手动账本压实**：`RollbackConsolidation`（兼容别名 `RollbackDream`）按 `consolidation_id` 追加反向行恢复 `MEMORY.md` 逐字节原态；`CompactLedger` 归档旧账本为 `memory.jsonl.<ts>.archive` 后重写紧凑终态并断言 `Render()` 逐字节一致。

**不做**：不做外部向量/图数据库依赖；不直接注入 prompt（读面通过 `backend/tool/memory` 按需消费）；不承载跨领域事务编排或队列调度（归 `kernel/memory/consolidate`）；绝不向根包 `store` 反向依赖或暴露上帝接口。

## 与「相关记忆」纪元法的关系（2026-10-30 明确）

上下文里的「相关记忆」（从压缩帧按当前查询选出来的那块）另有一套**纪元表**
（`memory_update`，设计见 `docs/arch/context-prefix-stability-l1.md` §5，代码在
`kernel/task/context_epochs.go`）：它的语义是"选择只发生一次，之后逐字节重放"。

本包**不是**那套纪元表的存储，也不参与它的 fold、不改它的任何一行：

| | 相关记忆（纪元表） | 长期记忆（本包） |
|---|---|---|
| 内容来源 | 压缩帧按查询词法选取 | 人/模型显式写下 |
| 存储 | 会话执行记录里的 `MemoryUpdates` 行 | `<…>/.seelex/memory/<scope>/memory.jsonl` |
| 生命周期 | 随会话与压缩纪元滚动 | 跨会话、跨压缩、跟着项目/agent 走 |
| 写入者 | 压缩滚动时的纪元快照 | `memory_write` / `memory_delete` 工具 |

两条路唯一的共同约定是**渲染确定性**：本包的 `MEMORY.md` 不含任何随时间变化的字段，
所以"将来若把它并进前缀"这件事有据可依——但那是以后的决定，本包不替纪元法做主。

## 数据流

```text
写入路径（memory_write / memory_delete / consolidate.RunProjectTask / GlobalFIFOQueue）
  → 校验（scope / id / action / 上限 / MaxRefsPerEntry=32；不合法就在碰磁盘前报错）
  → 进程内互斥锁 + OS 内核短排他文件锁（store/root.WithFileLock）
  → 读账本（截崩溃残尾 → 折叠）
  → O_APPEND 追加行 + Sync（并按并半格 max 推进 left_cursors）
  → 检查自动压实阈值（R >= max(64, ceil(2.5*N))，保留最新 ConsolidationID 尾段）→ 必要时原子压实
  → 确定性渲染 MEMORY.md + 重建并原子落盘 memory_index.json + 刷新 stat 校验读缓存

读取路径（Load / LoadWithIndex / ReadLineRange / SearchInRange）
  → os.Stat(ledgerPath) 获取 (mtime, size)
  → 命中 64-scope LRU 读缓存则直接返回浅拷贝 State 与 *DyadicIndex（<1ms）
  → 未命中则读盘折叠并加载/重建 2-adic 索引后写入缓存
```

## 依赖方向

允许：标准库、`contract/dto`、`store/root`（原子发布 `WriteAtomic`、共享读 `ReadSharedFile`、JSONL 残尾 `TruncateCrashTail`、OS 短排他文件锁 `WithFileLock`）。
不允许：依赖根 `store`、`kernel/`、`backend/`、`application/` 或 `boot/`。

## 扩展方式与 Review 指南

- 新增条目字段必须在 `Row` / `Entry` / `entryToCompactRow` / `entryToUpdateRow` 同步，且保持零值向后兼容旧 `memory.jsonl`。
- Review 重点：① `ComputeEntryMinHash` 严禁混入 `Entry.ID` 或 `Tags`；② 自动压实必须保留最新 `ConsolidationID` 尾段，防止破坏 `RollbackConsolidation` 字节级精确回滚；③ 任何写路径必须刷新或失效 `readCache`；④ 禁止在 `store` 根包新增转发方法。

## 测试与验证

```text
gofmt -l store/memory/
go vet ./store/memory/...
go test -race -v ./store/memory/... -count=1
go test -bench="BenchmarkDyadicSearchInRange|BenchmarkL2MinHashDedupe" -benchmem ./store/memory/...
```

## 关键文件概览

| 文件 | 职责 |
|---|---|
| `memory.go` | 作用域/ID 校验、上限常量（含 `MaxRefsPerEntry=32`）、`Fold` 与确定性 `Render` |
| `store.go` | `Load`、`Apply`、`ApplyBatch`、`ApplyBatchWithCursors`、`AppendRefOnly`、`MarkNeedsRecheck` |
| `index.go` | 梅森素数 2-adic 位图树 `DyadicIndex`、Stern-Brocot `RationalKey`、ACT-R 激活、stat 校验 64-scope LRU 读缓存与 `LoadWithIndex` |
| `minhash.go` | 16×`uint16` b-bit MinHash（`ComputeMinHash`、`ComputeEntryMinHash`、`EstimateJaccard`，0 堆分配） |
| `range_ops.go` | `ReadLineRange`、`SearchInRange`、零分配栈位掩码匹配 |
| `search.go` | `ForEachToken` 零分配双语流式分词、轻停用词过滤、mini-IDF 词法排序与 `SearchWithOptions` |
| `dream_ops.go` | `RollbackConsolidation`（含 `RollbackDream` 兼容）、`CompactLedger` 与自动压实 `autoCompactLedgerUnlocked` |
| `state.go` / `report.go` | 并半格 `left_cursors` 水位读写与收敛审计报告持久化 |

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### memory.go

- `func NormalizeScope(value string) (string, error)` — NormalizeScope 校验并归一作用域。
- `func NormalizeID(value string) (string, error)` — NormalizeID 校验并归一记忆 ID：小写字母、数字与 `-` `_` `.`，
- `func DotBaseDir(dataRoot, dotID string) string` — 返回 Dot 专属记忆基目录 `<dataRoot>/dots/<dotID>`
- `func Dir(baseDir, scope string) string` — `project`/`global` 返回 `<baseDir>/memory/<scope>`；`dot` 返回 `<baseDir>/dots_memory`
- `func LedgerPath(baseDir, scope string) string` — LedgerPath 返回作用域账本文件路径。
- `func MarkdownPath(baseDir, scope string) string` — MarkdownPath 返回作用域渲染件路径。
- `func (c *Change) Validate() error` — Validate 校验一次改动并归一它的字段（不碰磁盘）。
- `func Fold(rows []Row) ([]Entry, error)` — Fold 把账本行折叠成条目表（按文件顺序，同 ID 最后一条有效改动胜出）。
- `func Render(scope string, entries []Entry) string` — Render 把折叠结果渲染成人读件（确定性：同状态 → 逐字节相同；inferred 条目渲染在末尾 Inbox 分区）。
- `func writeRenderedEntry(builder *strings.Builder, entry Entry, headingPrefix string)` — 渲染单条记忆条目。

### dream_ops.go

- `func RollbackDream(baseDir, scope, dreamID string) (RollbackReceipt, error)` — 按 dreamID 整批追加反向行回滚改动，不物理删行并刷新 MEMORY.md。
- `func lastStateBefore(prefix []Row, id string) *Row` — 扫描 prefix 中属于 id 的最后一条有效状态。
- `func CompactLedger(baseDir, scope string) (CompactReceipt, error)` — 归档旧账本为 `memory.jsonl.<ts>.archive` 后重写紧凑终态并校验 Render 逐字节一致。

### dream_ops_test.go

- `func TestDreamRollbackRestoresExactMarkdownBytes(t *testing.T)`
- `func TestDreamCompactLedgerPreservesRenderBytes(t *testing.T)`
- `func TestInboxRenderAndDefaultSearchFilter(t *testing.T)`

### memory_test.go

- `func TestNormalizeIDAcceptsStableAnchors(t *testing.T)`
- `func TestNormalizeIDRejectsUnusableShapes(t *testing.T)`
- `func TestFoldLastWriteWinsAndRemoveHides(t *testing.T)`
- `func TestFoldRejectsBrokenRowsInsteadOfSkipping(t *testing.T)`
- `func TestFoldIsSortedByIDForEveryFold(t *testing.T)`
- `func TestRenderIsByteStable(t *testing.T)` — TestRenderIsByteStable 是本包的**前缀缓存契约**：同一个折叠状态，
- `func TestRenderEmptyStateIsExplicit(t *testing.T)`
- `func TestChangeValidateRejectsOversizeInsteadOfTruncating(t *testing.T)`
- `func TestChangeValidateNormalizesTagsAndRemove(t *testing.T)`
- `func TestNormalizeScopeRejectsUnknown(t *testing.T)`
- `func TestErrNotFoundIsMatchable(t *testing.T)`

### search.go

- `func Search(state State, query string, limit int) ([]Hit, error)` — Search 按查询词法相关度检索记忆条目（默认过滤 `Confidence == "inferred"` 条目）。
- `func SearchWithOptions(state State, query string, limit int, includeInbox bool) ([]Hit, error)` — 按查询词法相关度检索记忆条目，支持显式包含 Inbox 条目。
- `func (e Entry) score(terms []string) float64` — score 统计词项在标题/标签/ID/正文中的命中加权和。
- `func Snippet(body string, maxBytes int) string` — Snippet 把正文截成检索回显用的短摘要（按 rune 边界切，超限补省略号）。
- `func tokenize(text string) []string` — tokenize 把查询切分为词项：ASCII 词（≥2 字符）+ CJK 2-gram。
- `func isCJK(value string) bool` — isCJK 判断字串是否全为 CJK 统一表意文字/假名。
- `func appendBigrams(terms *[]string, word string)` — appendBigrams 把 CJK 串切成相邻 2-gram 词项。
- `func dedupe(terms []string) []string` — dedupe 去重并保持首次出现顺序（同一词项不重复计分）。

### search_test.go

- `func searchState() State`
- `func TestSearchRanksTitleHitsAboveBodyHits(t *testing.T)`
- `func TestSearchCJKBigramAndASCIIWord(t *testing.T)`
- `func TestSearchSingleCJKCharFindsNothing(t *testing.T)`
- `func TestSearchOrderIsDeterministicAndLimitClamped(t *testing.T)`
- `func TestSearchEmptyQueryAndOversizeQuery(t *testing.T)`
- `func TestSnippetKeepsRunesIntact(t *testing.T)`

### store.go

- `func lockFor(path string) *sync.Mutex`
- `func Load(baseDir, scope string) (State, error)` — Load 读取一个作用域的账本并折叠成条目表。
- `func readRows(path string) ([]Row, error)` — readRows 以只读方式读取账本（文件不存在 → nil）。
- `func readRowsForAppend(path string) ([]Row, error)` — readRowsForAppend 以读写方式打开账本、**先截崩溃残尾**再读全量（口径同
- `func decodeRows(path string, data []byte) ([]Row, error)` — decodeRows 把账本字节解成行。
- `func Apply(baseDir string, change Change) (Receipt, error)` — Apply 把一次改动落到账本上，并刷新确定性渲染件。
- `func appendRow(path string, encoded []byte) error` — appendRow 追加一行账本（残尾已在 readRowsForAppend 里截掉，这里只负责写）。
- `func findEntry(entries []Entry, id string) *Entry` — findEntry 在条目表里按 ID 找一条（找不到 → nil）。

### store_test.go

- `func addChange(id, title, body string) Change`
- `func TestApplyAddUpdateRemoveRoundTrip(t *testing.T)`
- `func TestApplyRefusesDuplicateAddAndMissingTarget(t *testing.T)`
- `func TestApplyRefusesBeyondEntryCeiling(t *testing.T)`
- `func TestLoadMissingLedgerIsEmpty(t *testing.T)`
- `func TestCrashTailIsIgnoredThenTruncated(t *testing.T)` — TestCrashTailIsIgnoredThenTruncated：末行解析失败 = 崩溃残尾（未提交），
- `func TestScopesDoNotCollideInSharedSeelexDir(t *testing.T)` — TestScopesDoNotCollideInSharedSeelexDir 钉住"同一份 `.seelex` 里两个作用域互不覆盖"：
- `func TestApplyIsDeterministic(t *testing.T)` — TestApplyIsDeterministic 钉住"同一串改动 → 同一份渲染字节"：
