# store/memory — 长期记忆的追加式账本

## 生态位

`store/memory` 是 **长期记忆**的落点：项目记忆与全局记忆同构的一份追加式账本
（`memory.jsonl`）+ 一份确定性渲染件（`MEMORY.md`）。

两个作用域只差 baseDir 那一层（调用方给的是**已经到 `.seelex` 这一层**的目录）：

| 作用域 | baseDir | 实际落点 |
|---|---|---|
| `project` | `<项目根>/.seelex` | `<项目根>/.seelex/memory/project/{memory.jsonl,MEMORY.md}` |
| `global` | agent 数据根（本身就是 agent 自己的 `.seelex`） | `<数据根>/memory/global/{memory.jsonl,MEMORY.md}` |
| `dot` | `<数据根>/dots/<dot_id>`（由 `DotBaseDir` 构造） | `<数据根>/dots/<dot_id>/dots_memory/{memory.jsonl,MEMORY.md}` |

**为什么再按作用域分一层目录**：dev 布局下项目根与 agent 数据根可能就是同一个
`.seelex`（从仓库根直接跑 seelex 时就是这样）。不分目录的话两个作用域会写同一份
账本、互相覆盖渲染件——那是最难发现的一类记忆污染。分层之后"两个作用域"在文件系统
上就是两处，`store_test.go` 的 `TestScopesDoNotCollideInSharedSeelexDir` 钉住这条。

## 职责与非职责

**做**：

1. **追加式账本**：每次改动追加一行（`add` / `update` / `remove`），旧行永远留着；
   `remove` 只让条目在折叠时消失，不物理删除（记忆是用户数据，写坏一条也得可追溯）；
2. **折叠规则**：按文件顺序，同 ID 的最后一条有效改动胜出；折叠结果的条目按 ID 升序；
3. **确定性渲染与 Inbox 分区**：`MEMORY.md` 不写时间戳、不写绝对路径、不写环境信息——同一个折叠
   状态必得逐字节相同的输出（前缀缓存友好；见下）。`Confidence == "inferred"` 的 Dream 推断条目
   固定渲染在末尾 `## 待确认（Dream 推断，未生效）` 分区，且 `Search()` 默认过滤这些未确认条目；
4. **有界读**：行数、条目数、单条正文、检索返回条数全部有上限，超限**显式报错**，
   绝不静默截断（半句记忆比没有记忆更糟）；
5. **词法检索**：ASCII 词（≥2 字符）+ CJK 2-gram，与上下文里的「相关记忆」选取
   （`backend/engine/context/seelectx/memory`）同一套口径；
6. **Dream 整批回滚与账本压实**：`RollbackDream` 按 `dream_id` 追加反向行（绝不物理删行）并恢复
   `MEMORY.md` 逐字节原态；`CompactLedger` 在归档旧账本为 `memory.jsonl.<ts>.archive` 后重写紧凑终态，
   并断言压实前后 `Render()` 逐字节一致。

**不做**：不做向量检索；不注入 prompt（读面是工具，按需读）；不做跨进程锁——全局
作用域落在数据根，那里的单写者由数据根独占锁负责；项目作用域在项目目录里，多进程
同写由人的使用纪律约束（账本是追加式的，最坏结果是两行同 ID 改动，折叠取后一条）。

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
memory_write/memory_delete 工具
  → 校验（scope / id / action / 上限；不合法就在碰磁盘前报错）
  → 进程内按账本路径加锁
  → 读账本（读写打开 → 先截崩溃残尾 → 回绕读全量 → 折叠）
  → 裁决（add 撞 ID / update·remove 目标不存在 / 条目数超限 → 显式报错）
  → O_APPEND 追加一行 → Sync
  → 折叠新状态 → 确定性渲染 → WriteAtomic(MEMORY.md)
  → 回执（scope / id / action / seq / entries / bytes / ledger / markdown）
```

## 依赖方向

允许：标准库、`store/root`（原子发布 `WriteAtomic`、JSONL 残尾 `TruncateCrashTail`）。
不允许：依赖 `backend/` 或 `application/`（存储层不能反过来认识装配与工具面）。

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
