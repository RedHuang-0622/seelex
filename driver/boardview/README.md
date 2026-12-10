# driver/boardview

## 生态位

`driver/boardview` 是 split 前端共用的**视图窗口缓存**。主要调用方是
`tui.DriverClient` 与 `gui.DriverView`；它不承当 hub，也不做传输。

## 职责与非职责

- 做：保存当前视图会话、已加载窗口（`rows` + 基线行区间 `tailFirst/tailLast`）、
  窗口口径与回合运行态；统一处理快照刷新、历史接缝去重、补读行归位、
  窗口连续性判据与接缝失效后的锚点重建。
- 不做：不注册观察者、不发送 RPC、不判定租约/路由/审批归属，不决定由哪个会话启动。

## 文件结构

| 文件 | 职责 |
|---|---|
| `boardview.go` | `Cache` 与规则 B1–B14：会话选择、快照/翻页/补读合并、窗口连续性、接缝失效重建、窗口口径、回合状态。 |
| `seam_test.go` | 在合并点钉住接缝行只保留一份。 |
| `window_test.go` | 窗口连续性（基线前移/陈旧基线/翻到首行）与接缝失效锚点重建的判据。 |
| `README.md` | 本文件。 |

## 核心实现

`Cache` 是不加锁的纯状态对象。持有者（TUI 的 `DriverClient`、GUI 的
`DriverView`）负责锁与调用时机。

`rows` 是**已加载窗口的唯一事实**：按 `Seq` 升序、去重，只由 `mergeRows` 产出。
基线（`session.snapshot` 回的那一窗）只拥有 `[tailFirst, tailLast]` 区间：

- `ApplySnapshot` 替换区间内的行；窗口里已有更早段时，把被新基线顶掉的旧 tail
  行并进更早段补缝；**没有**更早段时窗口就是最新一页、旧行直接丢（有界）；
  晚于基线末行的已知行（补读进来的更新行）始终保留——丢它们会在书签之后留洞；
- `MergePage` 把翻页回执里 `Seq < tailFirst` 的行并入更早段并去重接缝；
  `SeamFound=false` 且回执没有带来任何更早行时（压缩/截短/越界），按回执重建
  锚点并置 `MergeRebuilt()`——不静默 `added=0`；
- `ExtendTail` 把补读行按 `Seq` 归位（早于基线的进更早段、晚于基线的接在尾部），
  不再只接"晚于窗口末行"的那一半；
- `Window()` 直接交回 `rows`；`WindowContiguous()` 报告窗口内部相邻 `Seq` 差是否
  恒为 1。窗口起点不是会话首行属于合法状态：`HasMore()` 回答"前面还有未加载的
  行"，`MergeRebuilt()` 标注"接缝失效已按回执重建（压缩/截短断层）"。

`TrackTurn` 只从宿主事件更新 `running/turnID`。`EventOfPush` 同时解开
`application.event` 信封，并把 `revision/request_id` 交给各前端；GUI/TUI 不再
各写一份拆包逻辑。

## 数据流与生命周期

`port.Reads.Snapshot` / `port.Attacher.Attach` → `ApplySnapshot` → 基线区间替换；
`port.Reads.History` → `MergePage` → 更早窗口 / 接缝失效重建；
`port.Attacher` 的补读行 → `ExtendTail` → 按 `Seq` 归位；
`port.Push` 的宿主事件 → `EventOfPush` → 前端增量 reducer；`TrackTurn` 只维护
回合运行态。切换会话时清空旧窗口。

## 依赖方向

允许依赖标准库、`contract/hub` 与 `driver/port`。禁止依赖 `application`、
`store`、`backend`、`boot` 或任一前端包；否则驱动层会重新拖入引擎。

## 并发、存储与安全语义

本包不加锁、不持久化、不缓存正文之外的事实。锁由持有者提供；所有输入以端口
回执或推送帧为准，不根据受理回执推断回合已经开始。

## 扩展方式

新增窗口规则先判断是否对所有 split 前端一致；一致才进入本包。前端特有投影
（例如 GUI 的字段留白、TUI 的终端文案）留在各自前端，不写入 `Cache`。

## Review 指南

- 窗口合并/去重/排序是否仍只经过 `mergeRows` 一处（不得在调用点再拼一份）；
- `ApplySnapshot` 是否只替换基线区间、区间外的已知行是否保留（基线前移不留洞）；
- `MergePage` 的 `SeamFound=false` 是否只在"回执没有更早行"时重建锚点，且
  `MergeRebuilt()` 可见；
- `ExtendTail` 是否把早于基线的补读行并入更早段（书签不得越过未交付行）；
- 回合运行态是否只由 `turn.*` 事件写入；
- 新依赖是否越过 `contract/*` 与 `driver/port`。

## 测试与验证

```text
go test ./driver/boardview/ -count=1
go test ./tui/ ./gui/ ./boot/ -count=1
```

## 文件与函数索引

> 按源码 doc 注释维护；新增或修改函数时同步更新。

### boardview.go

- `func EventOfPush(push port.Push) (Event, bool)` — 把 `event` 推送投影成统一前端事件。
- `func IsGapPush(push port.Push) bool` — 判断推送是否要求整份重同步。
- `func (c *Cache) SessionID() string` — 读当前视图会话。
- `func (c *Cache) Select(sessionID string)` — 切换视图会话并作废旧窗口。
- `func (c *Cache) ApplySnapshot(snapshot port.Snapshot)` — 记下基线区间并保留区间外的已知行。
- `func (c *Cache) MergePage(page port.HistoryPage) int` — 合并更早页；接缝失效时按回执重建锚点。
- `func (c *Cache) MergeRebuilt() bool` — 报告最近一次 MergePage 是否重建了锚点。
- `func (c *Cache) ExtendTail(rows []port.Row) int` — 把补读行按 Seq 归位并返回窗口新增行数。
- `func (c *Cache) ClearOlder()` — 丢掉基线之前的行，窗口回到基线区间。
- `func (c *Cache) Older() []port.Row` — 交回基线之前的行。
- `func (c *Cache) Tail() []port.Row` — 交回基线区间内的行。
- `func (c *Cache) Window() []port.Row` — 交回完整窗口（mergeRows 的唯一产物）。
- `func (c *Cache) WindowContiguous() bool` — 报告窗口内部相邻 Seq 差是否恒为 1。
- `func (c *Cache) WindowSize() int` — 读板侧窗口口径。
- `func (c *Cache) HasMore() bool` — 报告窗口之前是否还有未加载行。
- `func (c *Cache) WindowFirstSeq() uint64` — 读完整窗口首行序号。
- `func (c *Cache) OlderFirstSeq() uint64` — 读基线之前首行序号。
- `func (c *Cache) Running() (bool, string)` — 读回合运行态与 turn id。
- `func (c *Cache) TrackTurn(push port.Push) (TurnChange, string, string)` — 从推送帧折叠回合运行态。
- `func firstSeq(rows []port.Row) uint64`
- `func lastSeq(rows []port.Row) uint64`
- `func outsideBaseline(seq, first, last uint64) bool`
- `func (c *Cache) seamLost(page []port.Row) bool`
- `func (c *Cache) rebuildAnchor(page port.HistoryPage)`
- `func rowsBelow(rows []port.Row, ceiling uint64) []port.Row`
- `func mergeRows(segments ...[]port.Row) []port.Row`

### seam_test.go

- `func TestProbeMergePageDedupesSeam(t *testing.T)` — 在合并点钉住接缝去重。
- `func TestEventOfPushIsTheSingleProtocolProjection(t *testing.T)` — 钉住事件帧只有一处解包。
- `func TestEventOfPushUnwrapsApplicationEvent(t *testing.T)` — 钉住 application.event 信封展开。
- `func seqs(rows []port.Row) []uint64`

### window_test.go

- `func TestWindowKeepsRowsDisplacedByNewerBaseline(t *testing.T)` — 基线前移不得留下中间空洞。
- `func TestExtendTailRowsSurviveStaleSnapshot(t *testing.T)` — 补读行不被陈旧基线抹掉。
- `func TestWindowStaysContiguousAfterPagingToFirstRowThenNewRows(t *testing.T)` — 翻到首行后仍连续。
- `func TestMergePageRebuildsAnchorWhenSeamIsMissing(t *testing.T)` — 接缝失效重建锚点、不静默 added=0。
- `func TestMergePageKeepsMergingWhenMissingSeamStillTravelsEarlier(t *testing.T)` — 回执带来更早行时照常合并。
- `func TestWindowContiguousReportsHole(t *testing.T)` — 连续性判据自己报出空洞。
- `func TestApplySnapshotDropsRowsShiftedOutOfTailWhenNotPaging(t *testing.T)` — 没翻页时窗口跟随最新一页（有界）。
- `func rows(from, to uint64) []port.Row` / `func snapshot(rows []port.Row, hasMore bool) port.Snapshot` / `func assertContiguous(t *testing.T, got []port.Row)` 等夹具。
