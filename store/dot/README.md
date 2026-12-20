# dot — Dot 绑定注册表

## 生态位

`store/dot` 持久化 Dot 聚合：一个常驻 master 会话 + 一个身份包（plugin）+ 一个
IM 渠道绑定的三元关系（plan.md §1）。物理位置 `<数据根>/dots/<dot_id>/dot.json`
与 `<数据根>/dots/_audit/dot-events.jsonl`（旧 `<数据根>/dot/` 仅保留只读导入兼容）。

主要调用方：`boot/hubapp`（板侧 `apphub.DotRegistry` 端口的真实现——dot.list/dot.edit
的持久化后端；master 唤醒时按会话反查身份）。它**不是**会话作用域模块：Dot 是
数据根级实体（跨项目显式派发是升级项，不在本设计内）。

## 职责与非职责

**做**：注册表读写（整份原子替换 + Normalize 结构校验）、审计流水追加/读取
（崩溃残尾容忍）、`CountBound`（N4 预算的判据函数）。

**刻意不做**：

- 业务判据（渠道防串线 / master 唯一 / N4 上限的**拒绝时机** / master 会话活性）
  归板侧端口实现（`boot/hubapp.hubDotRegistry`）——本包只钉**结构不变式**
  （bound ⇔ MasterSessionID 非空、名字/ID 唯一、词表封闭）；
- 不做会话 layout head（不占 `module_heads.go` 名额——Dot 不是会话作用域事实，
  与 store/role 的 roles.json 同为"注册表形态"的既有一份实现）；
- 不碰会话消息、不派生身份包内容（身份包是 plugin.md，归 `backend/engine/plugin`）。

## 目录结构

| 文件 | 职责 |
|---|---|
| `dot.go` | Dot 聚合 / Registry / Event / Store（Read 聚合 `dots/*/dot.json`、AppendEvent/ReadEvents 读写 `dots/_audit/dot-events.jsonl`）。v30：Dot 增 `CustomPrompt`/`ProjectMap []DotProjectRoute`/`RoutingSummary`（多项目派工路由说明，D9/D10；字面量在本包声明，不 import contract） |
| `dot_test.go` | 往返、不变式、残尾、计数判据、以及旧 `dot/` 零写路径退场门禁 `TestNoWritePathToLegacyDotDir` |
| `pointer_store.go` | `PointerStore`：`dots/<owner>/dots_pointer.jsonl` 追加 + `dots_pointer_owner.json` 原子 KV（`Register`/`FindBySession`/`ListForDot`/`Share`/`Revoke`/`End`/`MarkSessionGone`/`OrphanByOwner`/`RebuildOwnerKV`/`ReadOwnerKV`）。指针记录、词表与判定链不在本包——直接引用指针核 `store/pointer`，本包不留转发层或别名 |
| `pointer_io.go` | JSONL 解码（残尾容忍）、owner KV 编码与确定性排序辅助 |
| `pointer_test.go` | 只测 Dot 存储的用例：D5 墓碑、100 并发单活指针、经 `Share` 的 grants 禁删、断电残尾与 KV 重建、owner 删除后只读。判定链的 12 格矩阵随指针核搬到 `store/pointer/pointer_test.go` |
| `migrate.go` | T5/M2 旧 `dot/dots.json`（只读）幂等导入 `dots/<id>/dot.json`（`DotRecord`/`LegacyImportMark`/`ReadDotRecord`/`WriteDotRecord`/`DeleteDotRecord`/`ReadLegacyRegistry`/`MigrateLegacyRegistry`） |
| `ownership.go` | v30 M1 主观所有权账本（裁决 1/2）：`Ownership`（`OwnershipHash`=sha256(dot+session+role) 确权唯一键）、主观 `SubjectiveDreamDigest`（唯一写入口 `UpdateOwnershipDigest`；仅供跨会话查询工具读，禁入聊天前缀）、`EnsureOwnership` 幂等登记；`dots/<id>/session_ownership.{jsonl,json}` 追加+折叠 |
| `ownership_lru.go` | 热脏候选池（S11）：`SelectHotDirtySessions`——脏=内容指纹未巩固、热=LastTouchedAt 在 TTL 内、LRU Top-K；`DefaultDirtyTTL=24h`/`DefaultMaxDirtyLRU=8` |
| `dispatch_kv.go` | v30 M3 任务派发 KV 账本（裁决 8/11/12，D7/S13/S21/S22/S23）：`TaskDispatch`（K=聊天指令锚点 → V=`[]WorkerAssignment`）物理落 `dots/<owner>/task_dispatch_kv.{jsonl,json}`——同 Dot 跨窗口共享直读（读面无窗口参数）、跨 Dot 物理隔离；`WorkerAssignment.Plugin` 存生效插件名（规范化空→default，旧行缺字段读面同样落 default）；磁盘反向索引 `FindDispatchByWorker`（订阅只在磁盘，hub 重启不丢）；S13 交付状态机（none→unread→read，唯一写入口 `SetWorkerTerminal`/`MarkDispatchRead`）；S22 刹停 `MarkDispatchCancelledAndRead`（cancelled 拒绝后续完工写）；S23 提权续跑 `MarkWorkerResumed`（仅 blocked_permission→running）；T-RESUME 自愈 `RecoverInflightDispatches`（宿主已死的 running→interrupted+unread，幂等）；聚合态唯一判据 `DeriveAggregateState` |
| `migrate_v2.go` | v30 M1 旧对话无损迁移：`MigrateConversationToChatSessions` 把 `dots/<id>/dots_message/` 幂等复制到 `chat_sessions/s-<id>/`（原文件只读冻结）；`MigratedChatSessionPath` 是迁移目标路径的唯一判据 |

## 核心实现

- `Dot{ID, Name, PluginName, ProjectID, ChannelRef, MasterSessionID, Status}`；
  ID 写侧盖章（`NewID()` = `"dot-" + store/root.RandomID()`），唯一键纪律：
  channel 身份只是路由索引，binding 唯一键是 ID 与 SessionID。
- `Status`：`bound` / `unbound`；不变式由 `normalizeDot` 钉（bound 必须有
  master，unbound 必须没有）。
- `Registry` 整份替换：`Write` = 先 Normalize（校验失败零落盘）→ `WriteAtomic`
  0600；行按 Name 排序（同一内容写出稳定）。
- `Event`：`created/deleted/bound/unbound` 四词表，追加一行一事实；读面容忍
  末尾残尾、中间坏行显式报错。
- 指针账本：`PointerStore` 每次变更追加一行 `pointer.Pointer`；读面以 jsonl fold
  （`pointer.FoldPointers`）为唯一权威事实源，KV 缺失或损坏时从 fold 重建；
  `Share`/`Revoke`/`End` 写前一律经 `pointer.AuthorizePointerOp` 判定。

## 数据流与生命周期

```
创建（dot.edit create）→ unbound 行 + created 事件
换绑渠道（bind/unbind）→ ChannelRef 变更 + bound/unbound 渠道事件
启动/停止 master（start/stop）→ MasterSessionID 变更 + master 事件
master 会话删除（hub session.delete）→ 强制置 unbound + unbound 事件
删除（dot.edit delete）→ 行移除 + deleted 事件
```

hub 是唯一写者（单实例锁 + 数据根级实体）；launcher 只读。

## 依赖方向

允许：标准库 + `store/root`（WriteAtomic/RandomID/TruncateCrashTail）+ 指针核
`store/pointer`（`Pointer`、词表、`Normalize*`、`FoldPointers`、
`AuthorizePointerOp`）+ `contract/dto`（仅共享纯契约词汇：Worker 插件生效值
`EffectiveWorkerPlugin`；I6 门禁把 contract 视为向下底座）。禁止：根 `store`、
其它领域包、`application`、`backend`（e2e 门禁
`TestStoreBoundaryEnumeratesEveryStorePackage` 自动覆盖）。

指针部分只有「按 Dot 归属的存储」属于本包：账本路径、所有权 KV、按 dataRoot 分片
的锁、先截残尾追加并 Sync 再原子替换 KV 的写序，以及「同一 session 至多一条 active
指针」的登记互斥。「谁管辖哪条会话」的词表与判定不在本包，一律调用指针核那一份。

## 并发、存储与错误语义

- 按路径 `sync.Map` 锁（store/role 同款）；WriteAtomic 同目录临时文件 + rename。
- 校验失败零落盘；读：不存在 = 空注册表（未配置不是错误），损坏显式报错
  不返回半份。
- 账本 append + Sync；残尾（末尾无换行半行）跳过不报错。

## 扩展方式

新增状态/事件 kind：先在 `Status`/`EventKind` 词表加字面量 + Normalize/Append
校验同步收紧；投影变更（dto.DotView）走 contract/dto。新增跨域写序（如"创建
即启动"）不进本包——那是板侧端口的编排。

## Review 指南

- 不变式（bound ⇔ master）是否仍只在 `normalizeDot` 一处？
- 上限判据（N4）是否仍只在板侧（本包只有 `CountBound` + `DefaultMaxBoundDots`
  两个事实）？
- 有没有人把业务拒绝时机塞回 Normalize（读旧文件必须可读）？
- 指针的判定有没有就地写在 `PointerStore` 里（应当只调 `pointer.AuthorizePointerOp`）？
  有没有人为了图省事在 `store/dot` 重新声明指针词表或类型别名？

## 测试与验证

```text
go test ./store/dot/ -count=1
go test ./e2e/ -run TestStoreBoundary -count=1      # 领域包 import 门禁
go test ./boot/hubapp/ -run "TestHubDot" -count=1   # 端口实现 + 不变式 + N4
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### dispatch_kv.go

- `func NewDispatchID() string` — NewDispatchID 生成一个派发号（dsp-<16 hex>；crypto 随机，进程内不重复）。
- `func normalizeDispatch(rec TaskDispatch) (TaskDispatch, error)` — normalizeDispatch 校验整行：必填齐、词表封闭、Worker 会话号单行内唯一。
- `func DispatchLedgerPath(dataRoot, ownerDotID string) string` — DispatchLedgerPath / DispatchFoldPath 返回 `dots/<owner_dot_id>/` 下的物理路径。
- `func DispatchFoldPath(dataRoot, ownerDotID string) string`
- `func (s *Store) AppendDispatch(dataRoot string, rec TaskDispatch) error` — AppendDispatch 落一条派发记录（追加账本 + 折叠表 last-wins 原子替换）。
- `func (s *Store) Dispatch(dataRoot, ownerDotID, dispatchID string) (TaskDispatch, bool, error)` — Dispatch 读某 Dot 名下一条派发记录（物理隔离的第一道边界：只能读自己名下）。
- `func (s *Store) ListDispatches(dataRoot, ownerDotID string) ([]TaskDispatch, error)` — ListDispatches 读某 Dot 名下全部派发记录（同 Dot 跨窗口共享直读的唯一读面；
- `func (s *Store) FindDispatchByWorker(dataRoot, workerSessionID string) (DispatchLookup, bool, error)` — FindDispatchByWorker 是磁盘反向索引（裁决 12）：扫全部 Dot 账本折叠表，
- `func (s *Store) SetWorkerTerminal(dataRoot, ownerDotID, dispatchID, workerSessionID, status, detail, outputRef string) error` — SetWorkerTerminal 写一个 Worker 的终态（done\|failed\|cancelled 之外的合法终态
- `func (s *Store) MarkWorkerResumed(dataRoot, ownerDotID, dispatchID, workerSessionID string) error` — MarkWorkerResumed 是提权续跑的唯一写入口（S23）：blocked_permission → running。
- `func (s *Store) MarkDispatchRead(dataRoot, ownerDotID, dispatchID string) error` — MarkDispatchRead 是消费交付的唯一写入口（S13）：单内全部 unread → read，
- `func CancelledActiveWorkers(rec TaskDispatch) []WorkerAssignment` — CancelledActiveWorkers 返回刹停前仍在途的 Worker 快照（hub 据此级联中断）。
- `func (s *Store) MarkDispatchCancelledAndRead(dataRoot, ownerDotID, dispatchID string) ([]WorkerAssignment, error)` — MarkDispatchCancelledAndRead 是级联刹停的账本落点（S22）：全部在途 Worker 置
- `func (s *Store) RecoverInflightDispatches(dataRoot string, isAlive func(workerSessionID string) bool) ([]string, error)` — RecoverInflightDispatches 是 T-RESUME 自愈（裁决 12/S21）：扫全部 Dot 账本，
- `func DeriveAggregateState(rec TaskDispatch) string` — DeriveAggregateState 是整单聚合态的唯一判据（读面投影与存储内部共用）：
- `func UnreadCount(rec TaskDispatch) int` — UnreadCount 是看板未读交付数（S13 前端徽标的判据源）。
- `func appendDispatchLocked(dataRoot string, rec TaskDispatch) error` — appendDispatchLocked 追加一行账本（调用方持路径锁）。
- `func writeDispatchFold(dataRoot, ownerDotID string) error` — writeDispatchFold 从账本重建折叠表并原子替换（调用方持锁）。
- `func readDispatchFold(dataRoot, ownerDotID string) (map[string]TaskDispatch, error)` — readDispatchFold 读账本并折叠（末尾半行 = 崩溃残尾，跳过；中间行坏显式报错）。

### dispatch_kv_test.go

- `func dispatchRecord(id, owner string, workers ...WorkerAssignment) TaskDispatch`
- `func runningWorker(id string) WorkerAssignment`
- `func TestTaskDispatchKVSharedAcrossOwnSessionsAndIsolatedAcrossDots(t *testing.T)` — TestTaskDispatchKVSharedAcrossOwnSessionsAndIsolatedAcrossDots 是 D7 的存储层判据：
- `func TestDispatchLedgerCrashTailSelfHeal(t *testing.T)` — TestDispatchLedgerCrashTailSelfHeal —— 追加账本末尾半行（崩溃残尾）跳过，
- `func TestDispatchRecoverMarksOrphanedRunningWorkersInterruptedUnread(t *testing.T)` — TestDispatchRecoverMarksOrphanedRunningWorkersInterruptedUnread 是 S21（T-RESUME）：
- `func TestDispatchKVConcurrentAppendZeroLoss(t *testing.T)` — TestDispatchKVConcurrentAppendZeroLoss —— 100 并发派发 + 并发终态写，
- `func TestDispatchNormalizeVocabulariesClosed(t *testing.T)` — TestDispatchNormalizeVocabulariesClosed —— 词表封闭与必填校验。
- `func itoa(v int) string`

### dot.go

- `func New() *Store` — New 构造 Dot 注册表持久化面。
- `func RegistryPath(dataRoot string) string` — RegistryPath 返回旧注册表物理路径（仅用于只读导入兼容）。
- `func LegacyEventsPath(dataRoot string) string` — LegacyEventsPath 返回旧审计流水物理路径（仅用于只读导入兼容）。
- `func EventsPath(dataRoot string) string` — EventsPath 返回审计流水物理路径（`<数据根>/dots/_audit/dot-events.jsonl`）。
- `func NewID() string` — NewID 生成一个 Dot 身份（写侧盖章；调用方不得自带 ID）。
- `func (s *Store) lock(path string) *sync.Mutex`
- `func Normalize(registry Registry) (Registry, error)` — Normalize 校验并规整注册表：名字/插件词表、ID 唯一、状态不变式（bound ⇔
- `func CountBound(registry Registry) int` — CountBound 返回注册表里 bound 状态的 Dot 数（N4 预算的判据函数，唯一一份）。
- `func countBound(dots []Dot) int`
- `func normalizeDot(item Dot) (Dot, error)` — normalizeDot 校验单行：名字词表、状态词表、bound ⇔ MasterSessionID 不变式。
- `func (s *Store) Read(dataRoot string) (Registry, error)` — Read 从 `<数据根>/dots/*/dot.json` 聚合全部 Dot。目录或文件不存在返回
- `func (s *Store) AppendEvent(dataRoot string, event Event) error` — AppendEvent 追加一条审计事件（JSONL；崩溃残尾在读侧截断，写侧一次写一行）。
- `func (s *Store) ReadEvents(dataRoot string) ([]Event, error)` — ReadEvents 读全部审计事件（文件不存在 = 空账本；末尾无换行半行是崩溃残尾，

### dot_test.go

- `func TestReadMissingRegistryIsEmpty(t *testing.T)`
- `func TestWriteReadRoundTrip(t *testing.T)`
- `func TestNormalizeRejectsInvariantViolations(t *testing.T)`
- `func TestNormalizeRejectsDuplicateIDAndName(t *testing.T)`
- `func TestEventsAppendReadAndCrashTail(t *testing.T)`
- `func TestAppendEventRejectsUnknownKind(t *testing.T)`
- `func TestRegistryPathLayout(t *testing.T)`
- `func TestNoWritePathToLegacyDotDir(t *testing.T)` — TestNoWritePathToLegacyDotDir 退场门禁：锁定 store/dot 生产代码没有任何写路径指向旧 dot/ 目录。
- `func TestCountBound(t *testing.T)`

### migrate.go

- `func DotIdentityPath(dataRoot, dotID string) string` — DotIdentityPath 返回 `<数据根>/dots/<dot_id>/dot.json`。
- `func (s *Store) ReadDotRecord(dataRoot, dotID string) (DotRecord, bool, error)` — ReadDotRecord 读取单个 Dot 的独立身份文件；不存在返回 (DotRecord{}, false, nil)。
- `func (s *Store) WriteDotRecord(dataRoot string, rec DotRecord) error` — WriteDotRecord 原子写入 `<数据根>/dots/<dot_id>/dot.json`（0600）。
- `func (s *Store) DeleteDotRecord(dataRoot, dotID string) error` — DeleteDotRecord 删除 `<数据根>/dots/<dot_id>/dot.json`（保留对话/记忆/指针目录不误删）。
- `func (s *Store) ReadLegacyRegistry(dataRoot string) (Registry, error)` — ReadLegacyRegistry 只读读取旧 `<数据根>/dot/dots.json`（仅用于启动迁移兜底）。
- `func (s *Store) MigrateLegacyRegistry(dataRoot string) (int, error)` — MigrateLegacyRegistry 把旧 `<数据根>/dot/dots.json`（只读）导入到 `dots/<id>/dot.json`，
- `func (s *Store) migrateLegacyEvents(dataRoot string)`

### migrate_v2.go

- `func MigrateConversationToChatSessions(dataRoot string) ([]string, error)` — MigrateConversationToChatSessions 把每个 Dot 的旧对话分片树幂等复制到
- `func LegacyChatSessionID(dotID string) string` — LegacyChatSessionID 是旧 Dot 对话迁移后的聊天会话 ID（`s-<dot_id>`，与
- `func MigratedChatSessionPath(dataRoot, dotID string) string` — MigratedChatSessionPath 返回旧对话迁移目标的物理根（数据根下的
- `func copyTree(source, target string) error` — copyTree 逐文件复制目录树（0600/0700；目标目录不存在则建）。

### ownership.go

- `func ComputeOwnershipHash(dotID, sessionID, role string) string` — ComputeOwnershipHash 是 OwnershipHash 的唯一实现（确权判据单一来源）。
- `func normalizeOwnership(item Ownership) (Ownership, error)` — normalizeOwnership 校验单行：词表封闭、hash 与 (dot,session,role) 一致。
- `func OwnershipLedgerPath(dataRoot, dotID string) string` — OwnershipLedgerPath / OwnershipFoldPath 返回 `dots/<dot_id>/` 下的物理路径。
- `func OwnershipFoldPath(dataRoot, dotID string) string`
- `func (s *Store) AppendOwnership(dataRoot string, rec Ownership) error` — AppendOwnership 登记一条所有权行（追加账本 + 折叠表 last-wins 原子替换）。
- `func (s *Store) EnsureOwnership(dataRoot string, rec Ownership) error` — EnsureOwnership 幂等登记所有权行：已有 (Dot, Session) 行时保持原值（不覆盖），
- `func (s *Store) UpdateOwnershipDigest(dataRoot, dotID, sessionID, contentHash string, headSeq uint64, digest string) error` — UpdateOwnershipDigest 是主观摘要的**唯一写入口**：hash/watermark/摘要一次落定。
- `func (s *Store) RemoveOwnership(dataRoot, dotID, sessionID string) error` — RemoveOwnership 退场一条所有权行（退群/删会话时追加墓碑 + 原子重建折叠表；幂等）。
- `func (s *Store) ListOwnership(dataRoot, dotID string) ([]Ownership, error)` — ListOwnership 读某 Dot 的全部所有权行（折叠读；摘要仅供跨会话查询工具消费）。
- `func appendOwnershipLocked(dataRoot string, rec Ownership) error` — appendOwnershipLocked 追加一行账本（调用方持路径锁）。
- `func writeOwnershipFold(dataRoot, dotID string) error` — writeOwnershipFold 从账本重建折叠表并原子替换（调用方持锁）。
- `func readOwnershipFold(dataRoot, dotID string) (map[string]Ownership, error)` — readOwnershipFold 读账本并折叠（末尾半行 = 崩溃残尾，跳过；中间行坏显式报错）。

### ownership_lru.go

- `func SelectHotDirtySessions(records []Ownership, lookup SessionContentHashLookup, now time.Time, ttl time.Duration, max int) []Ownership` — SelectHotDirtySessions 返回按最近活跃排序的 Top-K 热脏候选。

### ownership_test.go

- `func TestOwnershipHashIsStableAndRoleSensitive(t *testing.T)`
- `func TestOwnershipAppendFoldAndDigestUpdate(t *testing.T)`
- `func TestSelectHotDirtySessionsLRUTTLAndDigestEscape(t *testing.T)`

### pointer_io.go

- `func decodePointerRows(path string, data []byte) ([]pointer.Pointer, error)`
- `func buildOwnerTable(folded map[string]pointer.Pointer) PointerOwnerTable`
- `func writeOwnerTable(path string, table PointerOwnerTable) error`
- `func sortPointers(list []pointer.Pointer)`

### pointer_store.go

- `func PointerLedgerPath(dataRoot, ownerDotID string) string` — PointerLedgerPath 返回某个 owner Dot 的指针账本路径。
- `func PointerOwnerPath(dataRoot, ownerDotID string) string` — PointerOwnerPath 返回某个 owner Dot 的所有权 KV 路径。
- `func NewPointerStore() *PointerStore` — NewPointerStore 构造指针持久化面。
- `func (s *PointerStore) lock(dataRoot string) *sync.Mutex`
- `func (s *PointerStore) Register(dataRoot, sessionID, workspaceID, ownerDotID string) (pointer.Pointer, bool, error)` — Register 为一条任务会话登记 active 指针（同一 session_id 幂等：已有同 owner 的
- `func (s *PointerStore) FindBySession(dataRoot, sessionID string) (pointer.Pointer, bool, error)` — FindBySession 按 session_id 查找指针（优先返回 active；无 active 时返回最新一条
- `func (s *PointerStore) ListForDot(dataRoot, dotID string) ([]pointer.Pointer, error)` — ListForDot 返回 dotID 可见的全部指针（自己是 owner，或被分享在 grants 中）。
- `func (s *PointerStore) Share(dataRoot, callerDotID, sessionID, guestDotID string, ops []string) (pointer.Pointer, error)` — Share 把一条 active 指针分享给 guestDotID（只允许 continue / end；非 owner 或非法
- `func (s *PointerStore) Revoke(dataRoot, callerDotID, sessionID, guestDotID string) (pointer.Pointer, error)` — Revoke 撤销 guestDotID 对会话的分享授权（仅 owner 可操作）。
- `func (s *PointerStore) End(dataRoot, callerDotID, sessionID string) (pointer.Pointer, error)` — End 结束一条指针（owner 或被授 end 权的 guest 可调；end 后不可 continue；重复 end 幂等）。
- `func (s *PointerStore) MarkSessionGone(dataRoot, sessionID string) (pointer.Pointer, bool, error)` — MarkSessionGone 在任务会话被删除时给对应指针打上 session_gone 墓碑（幂等）。
- `func (s *PointerStore) OrphanByOwner(dataRoot, ownerDotID string) (int, error)` — OrphanByOwner 在 owner Dot 被删除时，把其名下 active 指针置为 orphan（只读）。
- `func (s *PointerStore) RebuildOwnerKV(dataRoot, ownerDotID string) (PointerOwnerTable, error)` — RebuildOwnerKV 从 dots_pointer.jsonl fold 重建 dots_pointer_owner.json（崩溃恢复）。
- `func (s *PointerStore) ReadOwnerKV(dataRoot, ownerDotID string) (PointerOwnerTable, error)` — ReadOwnerKV 读取 dots_pointer_owner.json（用于测试与诊断；权威真相仍是 jsonl fold）。
- `func (s *PointerStore) appendAndSyncKVLocked(dataRoot string, ptr pointer.Pointer) error`
- `func (s *PointerStore) findActiveLocked(dataRoot, sessionID string) (pointer.Pointer, bool, error)`
- `func (s *PointerStore) findBySessionLocked(dataRoot, sessionID string) (pointer.Pointer, bool, error)`
- `func (s *PointerStore) loadAllLocked(dataRoot string) ([]pointer.Pointer, error)`
- `func readOwnerFolded(dataRoot, ownerDotID string) (map[string]pointer.Pointer, error)`

### pointer_test.go

- `func TestPointerTombstonesWhenSessionDeleted(t *testing.T)` — TestPointerTombstonesWhenSessionDeleted —— D5（docs/arch/dots-storage-jurisdiction.md §6）：
- `func TestPointer100ConcurrentRegisterProducesSingleActive(t *testing.T)` — TestPointer100ConcurrentRegisterProducesSingleActive —— 并发派发门禁（§5）：
- `func TestPointerGrantsClosedVocabularyRejectsDelete(t *testing.T)` — TestPointerGrantsClosedVocabularyRejectsDelete —— grants 词表封闭：结构性禁止 delete。
- `func TestPointerCrashRecoveryTruncatedTailAndKVRebuild(t *testing.T)` — TestPointerCrashRecoveryTruncatedTailAndKVRebuild —— 崩溃恢复（§4.1 / §5）：
- `func TestPointerOrphanByOwnerIsReadOnly(t *testing.T)`
