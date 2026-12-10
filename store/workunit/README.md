# store/workunit

## 生态位

node/subagent/teammate 会话记录、主会话索引与显式作用域入口的持久化 owner。
主要调用方是组合根（`boot/sessiondapp` 按角色打开）、`backend/multiagent/subagent`、
`backend/workunit` 与装配层恢复链。

## 职责与非职责

- 职责：`Record` 稳定 wire、`subagents/` 文件布局、原子写、枚举、删除、
  缺失即 `ErrNotFound`、记录写侧责任链，以及通过 `SessionRootResolver`
  接收显式项目/会话作用域。
- 非职责：子代理执行、作业调度、主会话消息提交、worktree merge 或跨域收口。

## 依赖方向

依赖标准库、`store/root` 与 `store/internal/layout`；禁止 import 根 `store`、
Application、Middle、Backend 或其它 store 领域实现。

## 数据兼容

目录保持 `<sessionRoot>/subagents/`，文件名保持
`<mainSessionID>-<subSessionID>.json`；JSON tag、schema version 与排序保持不变。
本包不迁移或删除既有记录。

`Record.Subsession`（`SubsessionStamp`）是**纯增量**：指针 + 全部 `omitempty`，老记录读回
是 `nil`、新记录对老读侧是未知字段（`encoding/json` 默认忽略），因此 `SchemaVersion` 仍是 1。
它**刻意不复用** `contract/hub.SubsessionIdentity`：落盘形状与协议载荷各自演进，
改协议不该动已经躺在盘上的记录。

## 文件与函数

- `record.go`：`Record`、`UnitRecord`、`WorktreeRecord`、`SchemaVersion`、`ErrNotFound`。
- `subsession.go`：`SubsessionStamp`（子进程身份与 work item 的落盘那一格，`Record.Subsession` 可选嵌入）。
- `store.go`：`Store.Write/Read/List/Delete/MarkTerminal` 与写侧 `Writer` 责任链。
- `session_store.go`：`SessionStore` 与 `SessionRootResolver`，是生产读写的会话作用域入口。
- `store_test.go`：路径/默认值、缺失/list/delete/terminal identity、writer chain。
- `subsession_test.go`：subsession 落盘形状四条判据（往返 / 老记录 / nil 不落键 / omitempty）。

## 测试

```text
go test ./store/workunit -count=1
go test ./store -run 'WorkUnitSessionRoots|WorkUnitSessionStore' -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### session_store.go

- `func NewSessionStore(roots SessionRootResolver) *SessionStore` — NewSessionStore 构造会话作用域记录入口。
- `func (s *SessionStore) ProjectID() string` — ProjectID 返回解析器当前的稳定项目键（未装配时为空）。
- `func (s *SessionStore) Save(projectID, mainSessionID string, record Record) error` — Save 写入一条记录，所有坐标经同一个路径端口解析。
- `func (s *SessionStore) Load(projectID, mainSessionID, nodeSessionID string) (Record, error)` — Load 读取一条记录；缺失语义由 Store 统一返回 ErrNotFound。
- `func (s *SessionStore) List(projectID, mainSessionID string) ([]Record, error)` — List 从主会话索引列举全部记录。
- `func (s *SessionStore) Delete(projectID, mainSessionID, nodeSessionID string) error` — Delete 删除一条记录；重复删除是幂等 no-op。

### store.go

- `func New(sessionRoot string) *Store` — New 构造记录存储。sessionRoot 是**主会话**的存储目录（记录按主会话索引）。
- `func (s *Store) Write(record Record) error` — Write 写入（覆盖）一条记录：补默认值 → 建目录 → 编码 → 原子替换。
- `func (s *Store) Read(mainSessionID, nodeSessionID string) (Record, error)` — Read 读取一条记录。文件不存在返回 `ErrNotFound` 包装（带点名的那种子会话 ID）；
- `func (s *Store) List() ([]Record, error)` — List 从主会话索引列举全部记录（按 NodeID 排序）。
- `func (s *Store) Delete(mainSessionID, nodeSessionID string) error` — Delete 删除一条记录。文件或目录不存在 = 已经离场（幂等，不是错误）。
- `func (s *Store) MarkTerminal(mainSessionID string, record Record) error` — MarkTerminal 就地记录一条 node 记录的终端状态。
- `func FileName(mainSessionID, nodeSessionID string) string` — FileName 生成 `<mainSessionID>-<nodeSessionID>.json` 文件名
- `func NewWriter(recorder Recorder) *Writer` — NewWriter 以既有存储为末端起一条链。
- `func (w *Writer) With(links ...Link) *Writer` — With 派生一条**在外面再包一环**的链（本链不动）：新的一环先跑，之后才走本链原有的环。
- `func (w *Writer) Save(projectID, mainSessionID string, record Record) error` — Save 走完整条链再落盘（链上每一环只看得到自己这一层的事实）。
- `func (w *Writer) Store() Recorder` — Store 返回链的末端存储：**读面**（列举/读取/删除/项目作用域）仍走它，本类型只管

### store_test.go

- `func TestStoreRoundTripAndPhysicalPath(t *testing.T)`
- `func TestStoreMissingListDeleteAndTerminal(t *testing.T)`
- `func (r *recordingRecorder) Save(_, _ string, record Record) error`
- `func (*recordingRecorder) ProjectID() string`
- `func (*recordingRecorder) Load(string, string, string) (Record, error)`
- `func (*recordingRecorder) List(string, string) ([]Record, error)`
- `func (*recordingRecorder) Delete(string, string, string) error`
- `func TestWriterChainOnlyFillsOwnFacts(t *testing.T)`
- `func TestWriterWithoutRecorderFailsLoud(t *testing.T)` — TestWriterWithoutRecorderFailsLoud 钉住「链没装末端（未装配存储）时**显式报错**」：

### subsession_test.go

- `func TestSubsessionStampRoundTrip(t *testing.T)` — TestSubsessionStampRoundTrip ①：写一份带 Subs stamp 的记录 → 读回来逐格相等。
- `func TestLegacyRecordWithoutSubsessionStamp(t *testing.T)` — TestLegacyRecordWithoutSubsessionStamp ②：读一份**老**记录（无 subs stamp）→ 零值不报错。
- `func TestNilSubsessionAbsentFromJSON(t *testing.T)` — TestNilSubsessionAbsentFromJSON ③：Subsession 为 nil 时序列化后 JSON 里**不出现**该键且能回读。
- `func TestSubsessionStampOmitempty(t *testing.T)` — TestSubsessionStampOmitempty ④：字段都空时 omitempty 生效（空身份落成 `{}`）。
