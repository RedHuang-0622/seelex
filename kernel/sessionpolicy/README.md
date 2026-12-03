# kernel/sessionpolicy

> 包名 = `switching`（目录名不能当包名的情形：`switch` 是 Go 关键字）。SessionUnit、
> Domain 与 ViewState 不在 Middle：前者在 `application/session/state`，后者在
> `application/session/viewstate`；本包只保留纯切换策略与窗口算法。

## 生态位

`kernel/sessionpolicy` 是"**会话切换与多会话运行**"的中立纯策略落点：

- 本包（`switching`）：**会话展示元数据**的读写判据（`session_meta.go` 家族）与**草稿会话的身份判据**
  （`draft.go` 家族：草稿 SID 口径 + 草稿归属/物化闸门）；
- 历史分页窗口判据仍在 [`middle/switch/history`](../../middle/switch/history/README.md)。
- 工作区用例已迁入 [`application/workspace/switch`](../../application/workspace/switch/README.md)：**工作区用例**（创建/绑定/解绑、当前工作区
  读面、工作区投影收集）；视图投影的 owner 仍是 `application/assembly`，本子域只产出
  `Projection` 并经窄 `ViewPort` 写入。

生命周期 / 切换 / 队列 / 驻留调度器家族（`session_{lifecycle,release,fork,ctx,pending_tail,queue_recover}`、
`service_{scheduler,queue,release_window}`、`async_completion`、`service_interaction`、
顶层 `session/`）随 R6 续做搬入。

Application、Backend assemble 与 Wiring 直接消费本包纯策略与错误值，不再经过
Application/Middle identity facade。

## 职责与非职责

**做**：

1. `SetMeta`：写单个会话的展示元数据（置顶 / 别名 / 手动排序位），成功后唤醒目录刷新让所有客户端重拉；
2. `ReadMeta`：读单个会话的展示元数据；
3. 释放面判据（`release.go`，M5-R6-release-surface 接收者转移）：`Busy`（待审批 / 运行中 / 排队输入 /
   在飞请求 / **暂停位 paused** 都算忙）与 `Protected`（受保护集：当前视图 / 待审批 /
   运行·排队·在飞·暂停 / 正在恢复）——引擎驻留层（`resident_lru`）与正文层（`content_lru`）
   的收敛循环都只调这一份。暂停位是急停（2026-12-03）写入的显式事实：暂停的会话
   必须保留上下文与进程，不得被 LRU 淘汰；

4. 草稿尾恢复的**决策表**（`pendingtail.go`，M5-R6-pending-tail 接收者转移）：运行中不抢发布点、
   `clean`/未知状态静默、`recoverable` 恢复并报"恢复了 N 行（发布点 a → b）"、
   `gap` **只报告**（明说内容仍在磁盘，不发布不清理不猜测）；
5. 判据与文案只此一份：空会话 ID 拒绝（`session ID is required`）、未装配存储
   （`ErrMetaUnsupported` = "session meta storage is not assembled"）、写盘失败冒泡且**不**唤醒。
6. 队列编辑面判据（`queue.go`，M5-R6-queue-edit 接收者转移）：`QueueEditGate`（关闭优先于排空；缺错误值
   响亮失败）、`QueueTargetSession` / `QueueTargetError`（空 = 视图会话；视图会话未注册按"没有回合在跑"）、
   以及两个越界文案构造器与三个哨兵（宿主侧保留旧名作为**同一错误值别名**）。
7. 草稿会话的身份判据（`draft.go`，M5-R6-draft 接收者转移）：`DraftSessionName` / `DraftSessionIDPrefix` 两个
   会被顺手改掉的常量（前缀是**持久化键口径**）、`NewDraftSessionID`（前缀 + UnixNano + 序号，同 tick 不撞）、
   以及 `DraftTarget` 的两条真值表——`Matches`（廉价闸门：槽命中或视图命中）与 `InView`（物化闸门：视图必须
   停在草稿上，槽空表示尚未物化）。草稿的**状态机**（进草稿清哪些字段、物化绑哪个工作区、发哪些事件）仍在宿主，
   因为那是视图过渡锁下的编排而不是判据。
8. 交互面（`interaction.go`，M5-R6-interaction 接收者转移）：四类 kind 与两个选项/文案词表
   （`InteractionKind*`、`InteractionCancelOptionID`、`PlanRetryOption*`、`PlanRetryNotice*`、`PlanAbortNotice`）、
   两条 ID 拼法（`SessionInteractionID` / `AccountInteractionID`）、选择项与交互体的装配
   （`BuildSessionInteraction` / `BuildAccountInteraction`，含 `tok:` 描述与"名称缺失才取短 ID"的惰性端口），
   以及未识别 kind 的报错构造器 `UnsupportedInteractionKind`。**派发与结案**（点 replan 就调
   `replanFailedWork`、恢复失败就 `addNotice`）仍在宿主——那是用例编排，不是词表。

**不做**：不做会话事实（谁在跑、绑定哪个工作区）；不持久化（元数据落在存储层的项目级 meta blob，
由宿主端口 `MetaStore` 代劳）；不发布事件（目录刷新由宿主的 `Wake` 回调负责）。

## 目录与文件结构

| 文件 | 职责 |
|---|---|
| `meta.go` | `MetaDeps`（`MetaStore` + `Wake`）+ `SetMeta` / `ReadMeta` + `ErrMetaUnsupported` |
| `meta_test.go` | 空 ID / 未装配 / 写盘失败不唤醒 / 成功唤醒一次 / 读回转发 |
| `release.go` | `BusyState` + `Busy`、`ProtectedInput` + `Protected`：释放面的两条判据 |
| `bundle_release.go` | **桥侧会话本体释放的判据**（P21-28 从 `backend/engine/assemble/runtime_session_release.go` 归位，plan §2.4）：`ReleaseBundle` + `BundleReleaseDeps{ForkInFlight, AsyncPending, TakeBundle, DropResidue}` —— 三种拒绝情形（fork 在飞 / 有在途后台命令 / 活跃别名或不在册）与顺序（先问两份"还在忙吗"读数 → 再在注册表锁内取走本体 → 最后清残格）都在这里；**TakeBundle 合成一格端口**是为了让"活跃别名检查 + 移出"保持原子（拆开就是可被并发切换插进来的窗口） |
| `bundle_release_test.go` | 三种拒绝情形（忙的两条不惊动注册表、取不到就不清残格）、成功路径（会话号归一 + 移出后清一次残格）、空会话号与缺端口 |
| `release_test.go` | 忙态五轴（含暂停位）、受保护集来源、空会话 ID 与空视图 ID 的边界 |
| `pendingtail.go` | `PendingTailDeps` + `RecoverPendingTail`：草稿尾恢复的决策表与四条提示文案 |
| `pendingtail_test.go` | 运行中不探测 / clean·未知静默 / 恢复并报数 / gap 只报告 / 探测与恢复失败的文案 |
| `queue.go` | 队列编辑面：`ErrQueue*` 三哨兵 + `QueueEditGate` / `QueueTargetSession` / `QueueTargetError` / 两个越界文案 |
| `queue_test.go` | 门禁次序与装配缺陷、目标会话解析（空/trim/未注册）、三条拒绝文案、越界文案与哨兵身份 |
| `unload.go` | `UnloadGate` / `UnloadDeps` + `Unload`：会话卸载的判据与次序（非活跃先持久化 → 释放 → 活跃收口视图 → 发布 → 刷新目录） |
| `unload_test.go` | 空 ID 与门控两轴（含装配缺陷）、非活跃/活跃两条次序、持久化/释放失败即停与三条文案 |
| `fork.go` | `ForkGate` + `MaxTranscriptEventSeq` + `DeepCopyRecord`：会话分叉的门控次序与两个纯助手 |
| `fork_test.go` | 门控三轴次序与装配缺陷、事件最大 seq、深拷贝（消息/Tool 指针/四个切片/注入的 PlanStack 克隆器） |
| `async.go` | `AsyncCompletionTriggers`（终态词表）+ `TeamworkTriggeredPrefix`（幂等账按表键）+ teammate 作业表窄端口读取（两条触发正文留在宿主，等 kind 词表落定后再搬） |
| `async_test.go` | 终态词表（done/failed 触发，killed/running 不触发）、两条正文的字段收窄与工具指向、窄端口读取与未装配降级 |
| `releasewindow.go` | `ReleaseWindowDeps` + `SetReleaseWindow` / `ReleaseWindow`：会话驻留窗口可调面的次序（校验 → 落盘 → 改内存） |
| `releasewindow_test.go` | 次序断言、校验/落盘失败即停与文案、无落盘口仍生效、缺 apply 口响亮失败、读当前值 |
| `draft.go` | `DraftSessionName` / `DraftSessionIDPrefix` + `NewDraftSessionID`、`DraftTarget` 的 `Matches` / `InView`：草稿身份的两条判据 |
| `draft_test.go` | 常量值钉住（持久化键口径）、同 tick 去重与格式、`Matches` 九格真值表、`InView` 六格真值表（含"视图切走但槽仍命中"的反例） |
| `history/` | 历史分页的窗口装配判据（见其 README） |
| `workspace/` | 工作区用例：创建/绑定/解绑、当前工作区读面与投影收集（见其 README） |
| `interaction.go` | 交互面词表与装配：`InteractionKind*` 四类 kind、`InteractionCancelOptionID`、`PlanRetryOption*` 与两条 `PlanRetryNotice*` / `PlanAbortNotice` 文案、`SessionInteractionID` / `AccountInteractionID`、`BuildSessionInteraction` / `BuildAccountInteraction`、`UnsupportedInteractionKind` |
| `interaction_test.go` | 四类 kind 与取消选项的字面量口径、plan_retry 四个选项与两条提示文案、未识别 kind 的报错、会话/账号交互体的选项装配（含短 ID 惰性端口与 `tok:` 描述） |

## 核心实现

- `MetaDeps` 是**值语义**的宿主面：`Store`（窄接口，结构满足 `session.SessionMetaPort`，nil = 未装配）
  与 `Wake`（唤醒目录刷新；nil = 不唤醒）。
- **唤醒只在成功之后**：写盘失败就不推目录（否则所有客户端会被叫起来重拉一份没变化的数据）。
- 展示元数据的语义：全零值 = 清除该会话的条目（取消置顶 + 清空别名 + 复位排序）——由存储侧表达，
  本包只负责"校验 → 写 → 唤醒"这条次序。

## 数据流

```text
前端设元数据 → 门面 SetSessionMeta（断言 Deps.Sessions 上的可选元数据端口）
  → switching.SetMeta（校验会话 ID → Store.SetSessionMeta → 成功则 Wake）
  → 宿主 Wake = 请求会话目录 worker 重拉（发布全局 snapshot.changed）
```

## 依赖方向

允许：标准库、`middle/protocol/model`（`SessionMeta` 形状）。
禁止：`session`（端口由宿主断言后注入）、`store`、`application/*`、`backend/*`。

## 并发、存储与错误语义

- 本包**无状态、无锁**：宿主端口各自持锁；`Wake` 由宿主保证可并发调用。
- 不落盘：持久化在存储层；本包不读盘、不写盘。
- 错误语义：参数错误直接返回（文案固定）；未装配存储返回 `ErrMetaUnsupported`（调用方可用 `errors.Is`）；
  存储错误原样冒泡；三条路径都不唤醒目录。

## 扩展方式

- 新增会话级展示项：加进 `SessionMeta`（契约/协议层）并由存储侧落地，本包的"校验 → 写 → 唤醒"次序不变。
- 新增会话切换用例：在本包加纯判据或薄编排，端口仍由宿主注入；不要把 `session` 域类型带进来。

## Review 指南

- 失败路径是否仍**不唤醒**目录刷新？
- 空会话 ID 与未装配存储的两条文案是否仍唯一（`rg` 只能命中本包）？
- 是否出现第二份元数据校验/唤醒逻辑（宿主侧或前端侧）？

## 测试与验证

```text
go test ./kernel/sessionpolicy -count=1
go test ./application/assembly/ -run 'SessionMeta|Meta' -count=1   # 门面级：断言端口 + 转发
go test ./internal/host/ -run SessionSetting -count=1        # 存储端口实现
go test ./application/workspace/switch ./application/assembly -run 'Workspace|BindWorkspace' -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### async.go

- `func AsyncCompletionTriggers(state dto.AsyncState) bool` — AsyncCompletionTriggers 是触发口径认的两个终态：**转调契约的词表**（`dto.AsyncState*`，字面量只有
- `func TeamworkJobCompletions(runtime any) []dto.TeamworkJobCompletionRecord` — TeamworkJobCompletions 读窄可选端口（未装配 teamwork 的宿主 = nil）。
- `func TeamworkJobEvents(runtime any) <-chan struct` — TeamworkJobEvents 取 teammate 作业表的变化信号口（未装配 = nil；nil 通道在 select 里等于"这条链不存在"）。

### async_test.go

- `func TestAsyncCompletionTriggersVocabulary(t *testing.T)`
- `func (fake *fakeTeamworkJobs) TeamworkJobCompletions() []dto.TeamworkJobCompletionRecord`
- `func (fake *fakeTeamworkJobs) TeamworkJobEvents() <-chan struct`
- `func TestTeamworkJobPortReads(t *testing.T)`

### bundle_release.go

- `func ReleaseBundle(sessionID string, deps BundleReleaseDeps) bool` — ReleaseBundle 释放一个会话的桥侧内存占用：返回是否真的释放。

### bundle_release_test.go

- `func (d *recordingReleaseDeps) deps() BundleReleaseDeps`
- `func TestReleaseBundleRefusesWhileBusy(t *testing.T)` — TestReleaseBundleRefusesWhileBusy 钉住三种拒绝情形里的两种"还在忙"：fork 在飞、还有在途
- `func TestReleaseBundleRefusesWhenTakeFails(t *testing.T)` — TestReleaseBundleRefusesWhenTakeFails 钉住第三种拒绝情形与幂等：活跃别名 / 不在册都由宿主
- `func TestReleaseBundleHappyPath(t *testing.T)` — TestReleaseBundleHappyPath：移出成功后才清残格，且会话号先归一（首尾空白 trim）。
- `func TestReleaseBundleEmptyAndMissingDeps(t *testing.T)` — TestReleaseBundleEmptyAndMissingDeps：空会话号（错的输入）⇒ false，且不碰读数；

### draft.go

- `func NewDraftSessionID(now time.Time, seq uint64) string` — NewDraftSessionID 生成早分配的会话 ID：`<前缀>-<UnixNano>-<序号>`。
- `func (target DraftTarget) Matches(sessionID string) bool` — Matches 预判显式提交目标 targetID 是否就是那份尚未物化的草稿：廉价闸门，避免每次后台提交
- `func (target DraftTarget) InView(sessionID string) bool` — InView 报告「视图仍停在这份草稿上」——物化前的**锁内复判**，也是它与 Matches 的判据差别：

### draft_test.go

- `func TestDraftConstantsArePersistentKeys(t *testing.T)` — TestDraftConstantsArePersistentKeys 钉住两个会被"顺手改掉"的常量：显示名影响前端第一眼，
- `func TestNewDraftSessionID(t *testing.T)` — TestNewDraftSessionID 口径：`<前缀>-<UnixNano>-<序号>`；同 tick 靠序号去重，序号相同则时间戳区分。
- `func TestDraftTargetMatches(t *testing.T)` — TestDraftTargetMatches 是廉价闸门的两来源真值表：槽命中或视图命中即算命中，都不命中不算。
- `func TestDraftTargetInView(t *testing.T)` — TestDraftTargetInView 是物化闸门的真值表：视图必须停在草稿上；槽为空（还没物化过）仍算本次。

### fork.go

- `func (gate ForkGate) Reject() error` — Reject 按迁移前的**原次序**判决门控（关闭 → 排空 → 父会话在跑），返回 nil 即放行。
- `func forkGateError(err error) error`
- `func MaxTranscriptEventSeq(events []model.TranscriptEvent) uint64` — MaxTranscriptEventSeq 返回事件流中的最大 Seq（空流返回 0）。子会话内存 transcript 的序号基线
- `func DeepCopyRecord(record model.SessionRecord, clonePlanStack func([]model.SessionPlanFrame) []model.SessionPlanFrame) model.SessionRecord` — DeepCopyRecord 深拷贝 fork 子会话 record：Conversation 消息（含 Tool 引用）、Tasks、Checkpoints、

### fork_test.go

- `func TestForkGateOrderAndUnassembled(t *testing.T)`
- `func TestMaxTranscriptEventSeq(t *testing.T)`
- `func TestDeepCopyRecordBreaksParentChildAliasing(t *testing.T)`

### interaction.go

- `func UnsupportedInteractionKind(kind string) error` — UnsupportedInteractionKind 是未知 kind 的报错（文案逐字保留 `%q` 的引号形式，
- `func SessionInteractionID(now time.Time) string` — SessionInteractionID / AccountInteractionID 是视图单格交互的 ID 口径：
- `func AccountInteractionID(now time.Time) string`
- `func BuildSessionInteraction(id string, sessions []SessionChoice, openedAt time.Time) model.Interaction` — BuildSessionInteraction 装配"选择会话"交互：标签 = 会话名，名缺失时回退短 ID；
- `func BuildAccountInteraction(id string, accounts []AccountChoice, openedAt time.Time) model.Interaction` — BuildAccountInteraction 装配"切换账号"交互：停用的账号在标签后补 ` [禁用]`（不隐藏，

### interaction_test.go

- `func TestInteractionVocabularyIsPinned(t *testing.T)` — TestInteractionVocabularyIsPinned 钉住词表与文案：它们是前端按钮的机器名与用户可见文字，
- `func TestUnsupportedInteractionKind(t *testing.T)` — TestUnsupportedInteractionKind 未列出的 kind 必须带引号报错（宿主原样冒泡给前端）。
- `func TestInteractionIDFormats(t *testing.T)` — TestInteractionIDFormats 两类交互 ID 前缀不同（互不覆盖），且按 UnixNano 单调可区分。
- `func TestBuildSessionInteraction(t *testing.T)` — TestBuildSessionInteraction 标签回退与描述格式；ShortID 端口只在名称缺失时被调用。
- `func TestBuildSessionInteractionWithoutShortIDPort(t *testing.T)` — TestBuildSessionInteractionWithoutShortIDPort 没装端口时不得 panic（名称缺失就留空标签）。
- `func TestBuildAccountInteraction(t *testing.T)` — TestBuildAccountInteraction 停用标记、`provider model` 去尾空与空账号池。

### meta.go

- `func SetMeta(deps MetaDeps, sessionID string, meta model.SessionMeta) error` — SetMeta 写单个会话的展示元数据，随后唤醒目录刷新让所有客户端重拉。
- `func ReadMeta(deps MetaDeps, sessionID string) (model.SessionMeta, error)` — ReadMeta 读取单个会话的展示元数据（未装配元数据存储时返回 ErrMetaUnsupported）。

### meta_test.go

- `func (store *fakeMetaStore) SetSessionMeta(sessionID string, meta model.SessionMeta) error`
- `func (store *fakeMetaStore) SessionMeta(sessionID string) (model.SessionMeta, error)`
- `func TestSetMetaValidatesAndWakesOnlyOnSuccess(t *testing.T)` — TestSetMetaValidatesAndWakesOnlyOnSuccess：空会话 ID 与未装配存储都不写盘、不唤醒；
- `func TestSetMetaPropagatesStoreFailure(t *testing.T)` — TestSetMetaPropagatesStoreFailure：写盘失败要冒泡且**不**唤醒（否则会推一轮没变化的目录）。
- `func TestReadMeta(t *testing.T)` — TestReadMeta：零值清除语义由存储侧表达（这里只钉转发与两种失败路径）。

### pendingtail.go

- `func RecoverPendingTail(deps PendingTailDeps, sessionID string) string` — RecoverPendingTail 在会话冷加载时探测/恢复草稿尾，返回**要补进可见会话的 system 提示**

### pendingtail_test.go

- `func probeDeps(report dto.PendingMessageTailReport) PendingTailDeps`
- `func TestRecoverPendingTailSkipsRunningSession(t *testing.T)`
- `func TestRecoverPendingTailSilentForCleanAndUnknown(t *testing.T)`
- `func TestRecoverPendingTailRecoversAndReportsRows(t *testing.T)`
- `func TestRecoverPendingTailReportsGapWithoutTouchingDisk(t *testing.T)`
- `func TestRecoverPendingTailReportsProbeAndRecoverFailures(t *testing.T)`

### queue.go

- `func QueueEditGate(closed, draining bool, errs QueueGateErrors) error` — QueueEditGate 是队列编辑的关闭/排空门禁（与 Submit 同口径）：nil = 放行。
- `func QueueTargetSession(sessionID, viewSessionID string) string` — QueueTargetSession 解析队列编辑的目标会话 ID：空 = 当前视图会话（草稿会话亦由视图 ID 归属）。
- `func QueueTargetError(sessionID, viewSessionID string, known, running bool) error` — QueueTargetError 判定目标会话是否可编辑（调用方在视图锁内解析出 `known` / `running`）：
- `func ReorderIndexError(from, to int) error` — ReorderIndexError 是调换下标越界的错误（文案逐字保留迁移前的 `%w: from=%d to=%d`）。
- `func RecallIndexError(index int) error` — RecallIndexError 是撤回下标越界的错误（文案逐字保留迁移前的 `%w: index=%d`）。

### queue_test.go

- `func TestQueueEditGateOrderAndUnassembled(t *testing.T)`
- `func TestQueueTargetSession(t *testing.T)`
- `func TestQueueTargetError(t *testing.T)`
- `func TestQueueIndexErrorsKeepTextAndIdentity(t *testing.T)`

### release.go

- `func Busy(state BusyState) bool` — Busy 报告会话是否正忙：待审批、运行中、排队输入、在飞请求都算忙。
- `func Protected(input ProtectedInput) bool` — Protected 报告目标会话是否属于**受保护集**（绝不释放）：当前视图会话、待审批会话、

### release_test.go

- `func TestBusyFollowsFourAxes(t *testing.T)`
- `func TestProtectedCoversViewRestoringAndBusy(t *testing.T)`
- `func TestProtectedEmptyViewSessionIsNotSpecial(t *testing.T)` — TestProtectedEmptyViewSessionIsNotSpecial：视图会话 ID 为空时不该把任意会话都判成视图会话。

### releasewindow.go

- `func SetReleaseWindow(deps ReleaseWindowDeps, window int) (int, error)` — SetReleaseWindow 改「受保护集之外最多保留几个已加载会话」，返回**真正生效**的值。
- `func ReleaseWindow(deps ReleaseWindowDeps) int` — ReleaseWindow 返回当前生效的会话驻留窗口（设置弹窗打开时读一次）。

### releasewindow_test.go

- `func (rec *releaseWindowRecorder) deps(withPersist bool) ReleaseWindowDeps`
- `func TestSetReleaseWindowOrderAndFailureStops(t *testing.T)`
- `func TestSetReleaseWindowWithoutPersistStillApplies(t *testing.T)`
- `func TestReleaseWindowReadsCurrent(t *testing.T)`

### unload.go

- `func (gate UnloadGate) Reject() error` — Reject 判定是否拒绝卸载：恢复中或运行中一律拒绝（返回宿主的忙碌错误）。
- `func Unload(deps UnloadDeps, sessionID string) error` — Unload 卸载指定会话：运行中/恢复中的会话拒绝；非活跃会话先持久化再释放；活跃会话释放后收口视图单例。

### unload_test.go

- `func (rec *unloadRecorder) deps() UnloadDeps`
- `func TestUnloadRejectsEmptyIDAndBusyGate(t *testing.T)`
- `func TestUnloadNonActivePersistsThenReleases(t *testing.T)`
- `func TestUnloadActiveSkipsPersistAndRenewsView(t *testing.T)`
- `func TestUnloadFailuresStopTheChain(t *testing.T)`
