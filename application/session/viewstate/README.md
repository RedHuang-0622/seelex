# application/session/viewstate

## 生态位

用户可见 Snapshot 读写与事件发布：`SnapshotView`/`Subscribe`/
`SubscribeSession`/`SubscribeSessionWithReplay`/
`AppendMessageLocked`/`BumpLocked`/`ApplyRuntimeProjectionLocked`/
`CollectRuntimeProjection`/`AddNotice`/`ResetConversation`；消息序列与
revision、restoring 集合、restore 广播和 view epoch/intent 在此自持。

本包现在是 Application-owned Coordinator，不再转调 `middle/view/state`；
core、conversation、policy、admin 与 cold/session 组件直接消费本包。

## 职责与非职责

- 做：消息追加与窗口裁剪、runtime 投影收集/应用、revision bump。
- 做：尊重 `MessageOrigin.ID`。transcript 行用自己的事件坐标
  （`message-<seq>`），助手流式占位用 `turn:<request_id>:assistant`；自动派号
  只服务没有稳定来源的旧路径，并始终按会话隔离。不可见 internal 事件造成
  seq 空洞时，实时 delta 也不会撞到持久 user 行。
- 做：`ToolResultBudgetApplication` 消费 residency 的唯一 preview 判据，计算
  UTF-8 `total_chars` 并在截断时归档 `result_ref`；assembly 不再持有该判据。
- 做：会话级事件订阅的唯一过滤判据。显式 session ID 精确匹配；空 ID 跟随
  `session.Domain.ActiveID()`；`resync.required` / `app.exit_requested`
  只接受空 SessionID 的进程级事件。
- 做：会话目录活体行补种、状态/待批/驻留富化、restoring 状态与唤醒信号、
  每会话视图意图、读文件引用和工具后 assistant 占位。目录富化
  （`EnrichDirectoryRowsLocked`）在逐行 enrich 时对 `Name` 为空的行从
  `TitleForSession` 标题表回填目录标题——新建会话会让目录行重建、旧会话
  丢成 ID 展示；已有目录标题或用户 alias 一律不覆盖。
- 做：首请求物化后的会话在第一条 message 落盘前就补入目录：条件是会话已有标题且
  已登记驻留，状态不必先变成 running。标题来自首请求、驻留由物化提交同步登记，
  因此侧栏不再等待 durable `seq=1` 才从 session ID 变成标题。
- 做：调用 `application/session/state.ProjectVisibleStatus` 做唯一状态投影，
  本包不维护第二套 idle/running/queued/awaiting_approval 判据。
- 做：前端 Snapshot 的 wire 形状兜底。消息编辑注解会通过 typed-nil 复制空会话，
  组合边界必须把注解后的空 `conversation` 收敛回 `[]`，否则 Wails 发送 `null`，
  新建会话和 restoring 空壳都会被前端契约判为缺少 `conversation`。
- 做：Runtime 投影在任务端口实现 `ContextCacheViewFor` 时携带
  `Runtime.ContextCache`。它只投影当前会话的 L1 前缀复用命中量，供右栏
  “状态 → L1 缓存”读取；不读取 provider usage，也不进会话持久化。
- 窗口锚点（2026-09-11）：可见窗口是 `[HistoryOffset, HistoryOffset + 窗口条数)`
  的连续区间。**贴尾**（`viewWindowTailAligned`：窗口末尾即 durable 末尾）时新
  消息照常追加并保持贴尾；**回看历史**（用户翻到更早位置）时窗口锚定不动，
  新消息只推进 `TotalMessages`、不写进窗口——写进去会在窗口尾部插洞并把用户
  拽回尾部。`SessionViewBrowsingHistoryLocked` 是这条判据的消费面（流式增量、
  推理挂接等「写最新一条消息」的路径在回看期间必须跳过，否则会串写到旧消息）。
- **用户行例外（2026-09-28）**：回看期间到达的 `user` 行开启新一轮对话，追加前先
  把窗口原地重置为「以这条新消息为尾」（`endBrowsingForNewTurn`，与内容 LRU 卸载
  后的重置同一形状）。用户发言是「从现在起看最新」的手势，不是阅读手势：照旧不
  写进窗口时，这一轮自己的输入落在窗口之外，而前端 reducer 在 `historyWindowed`
  时同样不落 `message.added`，现场表现就是「输入被吞、整个回合界面一动不动」。
  助手/工具行不受这条规则影响（`TestAppendWhileBrowsingHistoryKeepsWindow` 钉住
  的正是那一侧）。
- 不做：工作表格构建（`application/execution/table`，经端口注入）、chat 流式。

## 依赖方向

依赖 `state.Core` + 注入端口（`CurrentEffort`、`RefreshWorkTableLocked`、
`DraftView`、`TitleForSession`、`dto.ViewLimits` 只读窄面）。thought 块过滤已改为
`contract/protocol` 的唯一实现，
本包不再 import `kernel/react`。

BM-003 已完成：Application 注入 `func() dto.ViewLimits`，
本包不依赖 `kernel/limit`。

`DurableConversationCount` 的判据已下沉 `contract/protocol`：本包的 `IsToolMessage` /
`IsDialogueMessage` / `DurableConversationCount` 都是对契约层实现的兼容转发（2026-12-10
起 GUI 也直接调用同一份实现，本包不再是这条判据的 owner）。`BoundConversationTail` /
`BoundConversationHead` 仍是本包的**对话轮**窗口算法：契约层的同名函数按 durable 行
（非 system）计数，两者语义不同，不是同一判据的两份实现。

## 数据流图

```mermaid
flowchart LR
    MUT["AppendMessageLocked / 域协调器写入"] --> LOCK["Core.ViewMu<br/>锁内更新 Snapshot 与可见投影"]
    LOCK --> BUMP["BumpLocked：revision 递增"]
    BUMP --> OUT["锁外 Publish（事件发布不在锁内）"]
    PORT["CollectRuntimeProjection<br/>锁外调用外部端口"] --> APPLY["ApplyRuntimeProjectionLocked<br/>锁内应用 + 重建工作表格"]
    APPLY --> LOCK
    OUT --> FE["GUI / TUI 增量"]
    LOCK --> SNAP["SnapshotView：权威快照深拷贝"]
    SNAP --> FE
```

## 窗口锚点状态

```mermaid
stateDiagram-v2
    [*] --> TailAligned: 窗口末尾 == durable 末尾
    TailAligned --> TailAligned: 新消息追加并保持贴尾
    TailAligned --> BrowsingHistory: 用户翻到更早位置（锚定不动）
    BrowsingHistory --> BrowsingHistory: 新消息只推进 TotalMessages，不写进窗口
    BrowsingHistory --> TailAligned: 用户回到尾部
```

## 并发/安全语义

视图锁（`Core.ViewMu`，保护 Snapshot 与可见投影）内 bump → 锁外 Publish；
`CollectRuntimeProjection` 锁外收集外部端口，`ApplyRuntimeProjectionLocked`
锁内应用并重建工作表格。会话可见投影的字段写一律经 `View.mu`
（`SessionViewMutateLocked`/`SessionViewReadLocked`；G5 访问器化）：单元
View 指针注册后不再整体替换，冷加载装载在 View.mu 内逐字段拷贝。

`SnapshotApplication.Snapshot` 的锁边界：`ViewMu` 读锁内只跑结构上要求
`*Locked` 的依赖（Status / DraftRow / LatestTranscriptSeq /
ProjectDraftWorkspace / WithLiveRows / EnrichRows）；可能做 IO 或等 board
actor 的 `Annotate` / `Boards` 移到锁外，并各带 `snapshotEnrichBudget`（800ms，
小于 sessiond 读面 2s 预算）。超时降级：注解返回未注解的原始消息；看板返回
一张 `BoardTodo` 空行 + `payload={"degraded":true,...}`（只用现有可选 wire
字段，不改契约）。迟到阶段的结果进 1 格缓冲后被丢弃，不污染已返回的快照。

`SnapshotApplication.RuntimeView` 是 live 事件发布（`runtime.changed` 等）的
只读投影：同一次 `ViewMu` 读锁下取 revision、会话 ID 与 `CloneRuntimeState`，
锁外补 board 快照；它与整份 `Snapshot` 的 `Revision`/`Runtime` 值同源，但跳过
会话正文/目录行深拷贝与 `Annotate` 阶段，避免每条工具边界事件都付整份快照的
分配与等待。

窗口裁剪（2026-12-15 分配优化）：`BoundConversationTail` 用两个阈值（非 system
后缀 / 最后 N 条 system）一次前向填充替代逐元素 bool 保留表，只分配输出切片；
保持返回独立切片、不原地修改 `view.Conversation`——`AppendMessage*` 返回元素
指针，调用方可能在解锁后解引用，复用底层数组会让旧指针失效/竞争。
## 扩展与 Review

新增 Snapshot 派生面放本包。Review 重点：revision 单调、窗口裁剪不丢
system 引导消息、投影应用不覆盖 Plan/Account 指针；新增 `SnapshotDeps`
回调要回答"是否必须持 `ViewMu`"——可能 IO/等 actor 的放锁外，别把进程级
读锁押在慢依赖上。

## 测试

`subscribe_test.go` 覆盖视图归属过滤、显式会话隔离、进程事件透传和 replay
窗口；根包 `service_snapshot_test.go` 等继续覆盖跨组件集成行为。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### coordinator.go

- `func NewCoordinator(deps Deps) *Coordinator` — NewCoordinator 构造 view 域协调器。
- `func (c *Coordinator) SnapshotView() model.Snapshot` — SnapshotView 返回权威快照深拷贝。
- `func (c *Coordinator) Subscribe(buffer int) event.Subscription` — Subscribe 订阅事件流。
- `func (c *Coordinator) CollectRuntimeProjection(ctx context.Context) RuntimeStateProjection` — CollectRuntimeProjection 锁外调用外部端口收集当前视图会话的 runtime
- `func (c *Coordinator) viewSessionID() string` — viewSessionID 返回当前视图指针会话（装配注入的 Domain.ActiveID；未注入
- `func (c *Coordinator) CollectRuntimeProjectionFor(ctx context.Context, sessionID string) RuntimeStateProjection` — CollectRuntimeProjectionFor 按显式会话收集 runtime 投影（G1：会话槽的
- `func (c *Coordinator) fullAccessFor(sessionID string) bool` — fullAccessFor 返回指定会话生效的全权模式（G4：会话选择优先；未选择时
- `func (c *Coordinator) permissionTierFor(sessionID string) string` — permissionTierFor 返回指定会话生效的权限档位（G4：会话选择优先；未选择时
- `func (c *Coordinator) replanMetricsFor(sessionID string) dto.ReplanMetrics` — replanMetricsFor 返回指定会话的 replan 统计（per-session 端口优先；
- `func (c *Coordinator) tokenCountFor(sessionID string) string` — tokenCountFor 返回指定会话的 token 计数（有 per-session 端口优先；
- `func (c *Coordinator) activeSkillIDsFor(sessionID string) []string` — activeSkillIDsFor 返回指定会话的任务激活 skill ID（per-session 端口
- `func (c *Coordinator) goalSkillActiveFor(sessionID string) bool` — goalSkillActiveFor 返回指定会话的 goal skill 激活判定。
- `func (c *Coordinator) ApplyRuntimeProjectionLocked(projection RuntimeStateProjection)` — ApplyRuntimeProjectionLocked 应用 runtime 投影到当前活跃会话（保留 Plan/
- `func (c *Coordinator) ApplyRuntimeProjectionForLocked(sessionID string, projection RuntimeStateProjection)` — ApplyRuntimeProjectionForLocked 应用 runtime 投影到指定会话（G1）：
- `func (c *Coordinator) AppendMessageLocked(role, content string, tool *model.ToolCall) *model.Message` — AppendMessageLocked 追加一条可见消息到当前活跃会话（调用方持有
- `func (c *Coordinator) AppendMessageLockedFor(sessionID, role, content string, tool *model.ToolCall) *model.Message` — AppendMessageLockedFor 追加一条可见消息到指定会话（阶段 1：可见对话收进
- `func (c *Coordinator) AppendMessageWithOriginLockedFor(sessionID, role, content string, tool *model.ToolCall, origin model.MessageOrigin) *model.Message` — AppendMessageWithOriginLockedFor 追加一条带群聊归属的可见消息：归属字段
- `func (c *Coordinator) sessionViewLocked(sessionID string) *session.View` — sessionViewLocked 返回指定会话的可见投影（按需创建会话域单元；调用方持有
- `func (c *Coordinator) SessionViewLocked(sessionID string) *session.View` — SessionViewLocked 返回指定会话的可见投影（core 域恢复/回看路径用；
- `func (c *Coordinator) SessionViewMutateLocked(sessionID string, mutate func(*session.View))` — SessionViewMutateLocked 在指定会话可见投影的 View.mu 内应用变更（G5 访问
- `func (c *Coordinator) SessionViewReadLocked(sessionID string, read func(*session.View))` — SessionViewReadLocked 在指定会话可见投影的 View.mu（读）内读取字段快照
- `func (c *Coordinator) SetSessionViewLocked(sessionID string, view *session.View)` — SetSessionViewLocked 装载指定会话的可见投影（冷加载/恢复路径；调用方
- `func (c *Coordinator) SetSessionChatLockedFor(sessionID string, chat model.ChatState)` — SetSessionChatLockedFor 写指定会话的聊天运行态投影（调用方持有
- `func (c *Coordinator) SetReadFilesFor(sessionID string, readFiles []model.ReadFileRef)` — SetReadFilesFor 写指定会话的 read 文件引用投影（调用方持有 Core.ViewMu）。
- `func (c *Coordinator) SetReviewRequestForLocked(sessionID string, request *dto.ReviewRequest)` — SetReviewRequestForLocked 把一次「请 GUI 打开这些待审阅文件」的批处理请求写进
- `func (c *Coordinator) ClearReviewRequestForLocked(sessionID string)` — ClearReviewRequestForLocked 清空指定会话的待审阅请求（工作区切换/解绑时用：
- `func (c *Coordinator) ReviewRequestForLocked(sessionID string) *dto.ReviewRequest` — ReviewRequestForLocked 读指定会话的待审阅请求拷贝（调用方持有 Core.ViewMu）。
- `func (c *Coordinator) mirrorActiveViewLocked(sessionID string, view *session.View)` — mirrorActiveViewLocked 把指定会话的 scope 镜像到 Snapshot（仅当目标为
- `func (c *Coordinator) MirrorActiveViewLocked()` — MirrorActiveViewLocked 把当前活跃会话 scope 镜像到 Snapshot（切换/恢复
- `func (c *Coordinator) AdvanceMessageSeqForLocked(sessionID string, messages []model.Message)` — AdvanceMessageSeqForLocked 按既有消息 ID 推进**指定会话**的消息派号
- `func (c *Coordinator) NextMessageSeqForLocked(sessionID string) uint64` — NextMessageSeqForLocked 返回指定会话的下一条消息序号并推进（分页加载 ID
- `func viewWindowTailAligned(view *session.View) bool` — viewWindowTailAligned 报告可见窗口是否贴尾（窗口末尾即 durable 末尾）。
- `func (c *Coordinator) SessionViewBrowsingHistoryLocked(sessionID string) bool` — SessionViewBrowsingHistoryLocked 报告指定会话是否处于「回看更早历史」状态
- `func IsToolMessage(message model.Message) bool` — 兼容转发到 `contract/protocol.IsToolTurnMessage`（唯一实现）。
- `func IsDialogueMessage(message model.Message) bool` — 兼容转发到 `contract/protocol.IsDialogueMessage`（唯一实现）。
- `func DurableConversationCount(messages []model.Message) int` — 兼容转发到 `contract/protocol.DurableConversationCount`（唯一实现）。
- `func endBrowsingForNewTurn(view *session.View)` — endBrowsingForNewTurn 结束回看：把可见窗口原地重置为「以即将追加的新消息为尾」。
- `func (c *Coordinator) boundViewTailLocked(view *session.View)`
- `func durableConversationCount(messages []model.Message) int`
- `func conversationTailCutoffs(messages []model.Message, window int) (nonSystemCut, systemCut, kept int)` — conversationTailCutoffs 计算尾部窗口的两个保留阈值：下标 >= 阈值的元素保留。
- `func keepConversationRow(message model.Message, index, nonSystemCut, systemCut int) bool`
- `func BoundConversationTail(messages []model.Message, window int) []model.Message` — BoundConversationTail 保留尾部窗口：仅将对话消息（非 system、非工具行）计入
- `func BoundConversationHead(messages []model.Message, window int) []model.Message` — BoundConversationHead 保留头部窗口（分页加载前置用）。
- `func (c *Coordinator) BumpLocked() uint64` — BumpLocked 递增快照修订号。
- `func (c *Coordinator) AddNotice(notice string)` — AddNotice 追加一条系统通知并发布事件。
- `func (c *Coordinator) ResetConversation(notice string)` — ResetConversation 清空可见会话并注入 CLI 标识与通知。
