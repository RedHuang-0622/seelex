# driver/boardview

## 生态位

`driver/boardview` 是 split 前端共用的**视图窗口缓存**。主要调用方是
`tui.DriverClient` 与 `gui.DriverView`；它不承当 hub，也不做传输。

## 职责与非职责

- 做：保存当前视图会话、最新页 `tail`、向前翻页的 `older`、窗口口径与回合运行态；
  统一处理快照刷新裁剪、历史接缝去重和 `turn.*` 状态折叠。
- 不做：不注册观察者、不发送 RPC、不判定租约/路由/审批归属，不决定由哪个会话启动。

## 文件结构

| 文件 | 职责 |
|---|---|
| `boardview.go` | `Cache` 与规则 B1–B12：会话选择、快照/翻页合并、窗口口径、回合状态、`ExtendTail`（B12，catchup 尾部追加）。 |
| `seam_test.go` | 在合并点钉住接缝行只保留一份。 |
| `README.md` | 本文件。 |

## 核心实现

`Cache` 是不加锁的纯状态对象。持有者（TUI 的 `DriverClient`、GUI 的
`DriverView`）负责锁与调用时机。`ApplySnapshot` 只替换最新页并裁剪更早段；
`MergePage` 按 `Seq` 合并翻页并去重接缝；`TrackTurn` 只从宿主事件更新
`running/turnID`。`EventOfPush` 同时解开 `application.event` 信封，并把
`revision/request_id` 交给各前端；GUI/TUI 不再各写一份拆包逻辑。

## 数据流与生命周期

`port.Reads.Snapshot` → `ApplySnapshot` → 首次恢复/明确缺口后的重同步；
`port.Reads.History` → `MergePage` → 更早窗口；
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

- 接缝去重是否仍在 `MergePage` 一处；
- 快照是否只用于首次恢复、重连或缺口语义，流式正文/工具过程是否仍走事件；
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
- `func (c *Cache) ApplySnapshot(snapshot port.Snapshot)` — 记下最新页并按规则裁剪更早段。
- `func (c *Cache) MergePage(page port.HistoryPage) int` — 合并更早页并返回新增行数。
- `func (c *Cache) ClearOlder()` — 丢掉更早段，窗口回到最新页。
- `func (c *Cache) Older() []port.Row` — 交回更早段。
- `func (c *Cache) Tail() []port.Row` — 交回最新页。
- `func (c *Cache) Window() []port.Row` — 交回完整窗口。
- `func (c *Cache) WindowSize() int` — 读板侧窗口口径。
- `func (c *Cache) HasMore() bool` — 报告窗口之前是否还有未加载行。
- `func (c *Cache) WindowFirstSeq() uint64` — 读完整窗口首行序号。
- `func (c *Cache) OlderFirstSeq() uint64` — 读更早段首行序号。
- `func (c *Cache) Running() (bool, string)` — 读回合运行态与 turn id。
- `func (c *Cache) TrackTurn(push port.Push) (TurnChange, string, string)` — 从推送帧折叠回合运行态。
- `func firstSeq(rows []port.Row) uint64`
- `func rowsBelow(rows []port.Row, ceiling uint64) []port.Row`
- `func mergeOlder(page, older, tail []port.Row) ([]port.Row, int)`

### seam_test.go

- `func TestProbeMergePageDedupesSeam(t *testing.T)` — 在合并点钉住接缝去重。
- `func seqs(rows []port.Row) []uint64`
