# context_runtime

## 生态位

上下文装配与控制：provider 上下文 token 预算/压缩/result-ref
（`ContextController`）与 provider 历史归一化（`HistoryCoordinator`）。历史
归一化遵守**跨轮前缀不变量**——每条请求都以更早发出的请求字节为前缀，
因此 provider 投影必须等于 wire 已发出的字节：工具轮 assistant 的
`content` / `reasoning_content` / `tool_calls` 原样保留，空正文与空工具结果
都不补占位（补写即让该点之后的 prefix cache 失效）。

压缩栈的读面分为两个窄投影：检索/记忆只读
`CompactStackSnapshot() []CompactFrame`；本地压缩摘要读
`PromptStackSnapshot`。不再通过 `SessionContextRecord` 把存储字段带入该域。

`application/assembly` 现经
[`application/conversation/context`](../../application/conversation/context/README.md)
的 Engine alias/forwarder 消费本包，不再直接 import context_runtime。

## 职责与非职责

- 做：**上下文分段用量读面**（`usage_view.go`，2026-11-07）——每次装配把四区分区、
  预算各线与差分工具 schema 留存成覆盖式快照，`ContextUsageViewFor` 供 viewstate
  投影进前端 `runtime.context_usage`。判据与报表读同一份记录；board 段是
  active 行集粗估（未注入不计占用）；缓存命中与 provider cached_tokens 刻意不在
  该读面（前者本期不展示、后者在 Seele vendor 层即缺失，均为用户裁决）。
- 做：`PrepareExecutionContext`、`CompactTaskContext`、超限工具结果拒绝、
  `RemoveTaskContextCheckpoints`、`PrepareProviderHistory`。装配顺序为
  system → 累积 context（越线前 append-only 全量已定稿轮次）→ plan 尾部；
  请求估算 ≥ `context_hard_percent`（或 `window.force_compact_tokens` / 显式
  `/compact`、`compact_context`）时折出保留窗口外的 transcript 前缀：先实测读数
  （拿不到模型读后感就不折、不推栈顶），再推帧并发布
  `RecordContextCompactionLocked`，压缩后为有界保留窗口。checkpoint 正常
  路径不再注入 LLM 上下文，只保留恢复路径（根包 `history_safety.go` 的
  provider 504 / history-safety 信封）与持久化数据面（`RememberCheckpointLocked`）。
  收缩兜底语义：协议单元不可拆分——单轮装不下预算时不得静默清空历史；
  `TranscriptTailHistory` 降级保留最新完整单元，`fitExecutionHistory` 最终
  兜底不再走 `events=nil` 的空历史分支；真正超出全量预算时由
  `PrepareExecutionContextFor` 返回 `ErrProviderContextBudgetExceeded`。
- **压缩判据的累积起点**：`TaskExecutionState.ContextRetainedFrom` 记录上一次
  压缩覆盖到的 transcript 绝对事件下标。判据量、保留窗口与累积装配都只从该
  起点往后看——被折出的前缀不再回填，否则长会话每次装配都重新累积全量、
  稳定越线，表现为"一发消息压一次"。折出后起点前移到新的保留窗口边界；
  未压缩的回合不动，跨回合由 `continuationTaskExecutionState` 继承。
- 做：**被动压缩异步化 v2**（`compaction_state.go`）。回合收尾 `MaybeScheduleAsyncCompaction`
  按**软线**（`ContextBudget.Budget × context_soft_percent`，与硬线共用 `ForFixed`
  后的有效预算基数）评估对话流阀门：`valve ≥ softLine` **过线即后台制备**，不等
  硬线/到顶；制备完成后在下一回合边界 `BeginAsyncSwapIfReady` 原子兑换。同步装配的
  `HardThreshold` 只是异步未及兑换时的兜底；默认软线 95%、硬线 98%。
- **同一把 token 尺子**：尾窗选择走 `TranscriptTailWindowBy` 注入请求装配
  所用的估算器（`Coordinator.transcriptUnitTokens`）。事件自带的 `TokenCount`
  是落盘那一刻的估算值，校准因子变化后与当前估算漂移；按记录值裁窗、按当前
  值判峰会得到"裁完仍越线"的循环。冷读装载仍用记录值口径（只装载、不做
  压缩判据）。
- **落点由配置收口**：压缩目标 = `RetainDecision.Retained`，在
  `min(token1, ratio × all)` 与保护区下限之外再受
  `limits.context_target_percent × 预算` 硬上限约束（`TargetTokens`/
  `TargetApplied` 是同一份决策事实，`Terse()` 与帧正文照实渲染）。保留窗口
  与 soft 之间的差额就是每次压缩留下的余量；两者相等或反超会退化成每回合重压。
- 做：**显式压缩（`/compact`、`compact_context`）两条路径都当场压缩**
  （`CompactContextNow`）：有匹配 request 的执行纪元 → 按该纪元压缩；会话没有
  在飞回合（冷加载、刚清空）→ 向 task 域借一个**会话级维护身份**
  （`BeginSessionContextMaintenanceLocked`）压缩已装载的上下文，压缩结束即撤销
  身份（`EndSessionContextMaintenanceLocked`）。这条路径不伪造回合：不写
  `ChatState.Running`、不设快照 `Chat.RequestID`、不建任务注册表条目；压缩记录与
  帧正文照常落到该会话的上下文状态与可见快照。只有会话真的没有可压缩材料
  （`hasCompactableSessionContext`：transcript 与引擎历史都没有对话消息）时才回到
  登记语义（`ScheduleForceCompact` → 下一条消息装配时先压后发）——压缩空上下文
  只会产出一条区间为空的记录，那是把"没做事"记成"做了事"。
- 做：**工具配对归一化**（`RepairInterruptedToolChains`，随
  `PrepareProviderHistory` 一起跑）。provider 的规则是"每条 `tool` 消息必须
  紧跟携带其 `tool_calls` 的 assistant 消息"，不是"历史里存在配对"——历史里
  出现 `assistant(tool_calls c1) → user → tool(c1)` 时整次请求 400
  （`Messages with role 'tool' must be a response to a preceding message with
  'tool_calls'`）。归一化三件事：① 被隔开的结果搬回声明之后；② 同一 call_id
  的重复结果与无宣告的孤儿从投影里剔除；③ 缺结果的调用补
  `InterruptedToolResultPrefix` 合成占位，且占位排在**该声明的原地结果之后**，
  保证结果块连续。只改写工作历史投影（`EnginePort.replaceRawHistoryFor` →
  `prepareHistory`），durable 消息行不动，因此不丢记录。
- 不做：chat 主循环、provider 失败重试工作流（根包 `history_safety.go`）。

## L1 快路径（2026-10-29）

`prefix_key.go` 在装配出口构造六格键：system digest、project version、memory
epoch、compact seq、tools epoch/digest、`retained_from`。键里不含 query、当前输入、
worktable 或环境表。

- `sessionTaskRuntime.l1` 是**进程内派生快照**，不落盘；
- 键相同且 `ThroughSeq/EventCount` 连续时只转换新增 transcript 事件；
- token 校准代数变化、Seq 水位缺口、压缩 epoch 变化都显式重建；
- 正常路径从 `truth[retained_from:]` 装配；`TranscriptTailWindowBy` 只保留给
  “truth 本身装不下”的压缩边界决策，不再每轮重切；
- 冷加载丢弃 L1 后由 truth 的 `ProviderContent` 重建，热/冷历史字节一致。

`PrefixKeyFor` / `PrefixL1StatsFor` 是观测面。真键启用后，跨轮探针不再使用零值键。

## Memory / tools 纪元（2026-10-29）

- 首次装配与压缩 epoch 滚动时，memory 选择只执行一次；随后只 fold
  `MemoryUpdate.Bytes`，冷恢复校验 Digest。
- 工具 catalog 首次装配冻结并按 name 排序；插件、MCP、goal 门、权限档等
  **可用性变化**只追加 `⟦toolset⟧` 哨兵，不改变 `tools_digest`。
- catalog 本身变化才 bump `tools_epoch`；Seele 现有 RegistryRuntime 被包在
  `frozenToolRuntime` 外层，请求头保持冻结 schema，dispatch 仍走当前权限/插件门，
  被移除工具返回带 epoch 的结构化错误。

## 关键文件

| 文件 | 职责 |
|---|---|
| `ports.go` | `TaskPort`/`SessionPort`/`PromptPort`/`ViewPort`/`HistoryPort` + `Deps`。 |
| `usage_view.go` | **上下文分段用量读面**（2026-11-07）：装配点留存当轮四区 + 预算各线 + 差分工具 schema（`recordContextUsage`，覆盖式每会话一份），`ContextUsageViewFor` 投影成 `dto.ContextUsageView`（分段顺序是契约：system → compacted → tool_schema → history → current_input → board）；board 段从 `Deps.Boards` 行集粗估、`Injected=false` 不计占用；缓存命中读数刻意不在内（裁决见 `docs/2026-11-07-context-usage-panel/plan.md` §5）。 |
| `usage_view_test.go` | 分段顺序契约、board 段缺席/粗估（含 M2 行级信封）、未装配返回 nil、预算各线与装配同一份 ContextBudget。 |
| `coordinator.go` | 上下文装配/压缩协调器与纯 helper（警告文本、checkpoint 判定）。 |
| `history.go` | provider 历史归一化（`HistoryCoordinator`）。 |
| `compaction_state.go` | **被动压缩异步化 v2 的显式状态机**（D6 唯一去重判据）：`compactionPhase`（idle/scheduled/preparing/ready/swapping）+ `asyncCompactionMaterial`（区间锚/版本快照/摘要三元组）+ 全迁移方法（`tryTakeAsyncSlot`/`beginPrepareAsync`/`completePrepareAsync`/`failPrepareAsync`/`beginSwapAsync`/`finishSwapAsync`/`cancelSwapAsync`，独立 `asyncMu` 短锁）；调度入口 `MaybeScheduleAsyncCompaction`（**过软线即触发** + gate TryAcquire + 状态机去重）、兑换入口 `BeginAsyncSwapIfReady`（D14 校验 + 维护身份/当前纪元 + 锚定重演）、触发估算 `estimateAsyncCompactionTrigger`（L1 快路径）+ 阀门单一实现 `valveTokens`；`swapping` 是兑换重演防递归的内部态。状态不进快照、不加事件。 |
| `compaction_state_test.go` | 状态机全迁移链、失败回 idle、Stale 丢物料、非 idle 触发 skip（D6）、计时锚点。 |
| `compaction_latency.go` | **自动路径兑换时延的有界样本环**（D9/D10）：`latencyRecorder`（128 条滚动，prepare/swap_wait/total 三段）+ `percentileSorted` 最近邻分位纯函数；显式 /compact 不进环（打点侧保证）。与 `CompactionGateTiming` 不并：门禁是单轮瞬态进度口径，本环是跨轮聚合指标口径。 |
| `compaction_latency_test.go` | 分位边界（空/单样本/1..100）、环容量滚动、total 口径聚合。 |
| `compaction_stack.go` | **装配层压缩推帧的接收侧**（P21「域方法随类型走」从 `backend/engine/assemble/runtime_compaction_index.go` 归位）：`CompactionStack` + `CompactionStackDeps`（四个函数值读取面由装配点注入）+ `Push` / `Readback` / `SummaryAvailable` + 两个帧降级助手（`frameLocalDegrade` / `frameSummaryNote`）。调用侧（`compaction_index.go`）与端口（`ports.go` 的 `CompactionIndexPort`）本来就在本包，接收侧回归后这一域不再跨包往返。 |
| `compaction_stack_test.go` | 降级码与原因（去首尾空白、无证据不编原因）、探针跟摘要器走、未绑定存储/未装配 runtime 的两种装配缺口文案 |
| `wiring.go` | **上下文面的判据**（P21-17 从 `backend/engine/assemble/runtime_context.go` 归位，plan §2.5）：`ReplayInputTokens`（旋钮零值语义：未配置才走窗口 3/4）、`NewCompactionSummarizer`（三条 nil 出口各带理由文案）、`WindowTailBudget`（读尾预算 + 轮数回退）、`CoverHistoryGap` + `GapCoverageDeps`（**没有压缩基线就不补真空区**）、`RelatedMemoryBlocks`（候选 → 词法选取 → 渲染；无命中不注入）。装配层只留组件工厂（把宿主 limits/completer/会话上下文存储接成构造参数） |
| `wiring_test.go` | 旋钮零值语义与窗口未装配（不分片）、三条 nil 出口的理由、读尾预算与轮数回退、无基线不补帧、记忆块选取（空记录/空查询/无命中/命中） |

## 数据流图

```mermaid
flowchart LR
    REQ["一次模型请求"] --> PREP["PrepareExecutionContext<br/>锁内读 task 权威状态"]
    PREP --> BUDGET["ContextBudgetFor<br/>窗口 - 输出预留 - 安全余量"]
    BUDGET --> SOFT{"请求估算 ≥ 硬阈值 /<br/>force_compact / 显式压缩？"}
    SOFT -->|否| ASC["装配：system → 累积 context（append-only）→ plan 尾部"]
    SOFT -->|是| COMPACT["读数闸：先实测一次模型读后感"]
    COMPACT --> FRAME["折出保留窗口外的 transcript 前缀<br/>推帧 + RecordContextCompactionLocked"]
    FRAME --> ASC
    ASC --> REPLACE["锁外 ReplaceHistory"]
    REPLACE --> CHECK["锁内记 checkpoint"]
    CHECK --> PUB["锁外 Publish"]
```

## 时序图：工具配对归一化

provider 的规则是「每条 `tool` 消息必须**紧跟**携带其 `tool_calls` 的 assistant 消息」，
而不是「历史里存在配对」。`RepairInterruptedToolChains` 随 `PrepareProviderHistory` 一起跑：

```mermaid
sequenceDiagram
    autonumber
    participant P as PrepareProviderHistory
    participant R as RepairInterruptedToolChains
    participant E as EnginePort.replaceRawHistoryFor
    participant D as durable 消息行

    P->>R: 传入工作历史投影
    R->>R: ① 被隔开的结果搬回声明之后
    R->>R: ② 逐次配对（第 k 次声明 ↔ 该 call_id 的第 k 条结果），重复/孤儿行退出投影
    R->>R: ③ 缺结果的调用补占位，且排在原地结果之后
    R-->>P: 结果块连续（looksLikeProviderValidToolPairs 自校验）
    P->>E: 只改写取出给 provider 的历史投影
    Note over D: durable 消息行不动，因此不丢记录
```

配对按 **call_id 的出现次序**做，不是「首个声明认领该 ID 的全部结果」：同一个 `call_id`
被两次声明（重试/中断后重发复用 ID，现场形状）时，后一条同名结果正是后一次声明的回执——
按「每个 ID 只认首个结果」会把它当重复行丢掉，后一条声明在自己那一行之后的相邻块里就缺回执，
provider 直接 400 `insufficient tool messages following tool_calls message`（2026-09-28 现场：
session loop 0）。同一行里**空 ID**与**行内重复 ID**的调用永远配不上回执（provider 按
`tool_calls` 条数数），从声明里剔除。合成占位只在调用**不可能在飞**时补（ReplaceHistory 路径，
或重复声明），并且被后到的真结果顶掉——否则「重复结果」规则会把真结果当多余行丢弃，模型永远
只看到「调用可能没执行」。框架侧孪生实现（`seelectx/history_safety.go`）同步改，出口不变量
由 `seelexctx/wire_protocol_safety_test.go:assertProviderToolProtocol` 全量断言。

历史归一化遵守**跨轮前缀不变量**：每条请求都以更早发出的请求字节为前缀，
因此 provider 投影必须等于 wire 已发出的字节——工具轮 assistant 保留模型
实际生成的正文，空正文与空工具结果不补占位。

## 依赖方向

依赖 `state.Core` + 消费方窄端口；token 预算/transcript 收敛复用
`task_context` 纯函数（`ContextBudgetFor`/`TranscriptTailHistory`）。

## 并发/安全语义

锁内只做内存态变更与 Snapshot 一致发布；锁外收集投影、调用 Engine。
`PrepareExecutionContext` 锁内读 task 权威状态 → 锁外 ReplaceHistory →
锁内记 checkpoint → 锁外 Publish。

**压缩落点的锁纪律（三段式，2026-09-29）**：`prepareExecutionContextFor` 把
「提交状态（A，锁内，微秒级内存操作）→ 推帧与帧正文渲染（B，**锁外**）→ 帧正文进
内容存储 + 写压缩记录 + 翻转视图修订（C，锁内）」分开。理由两条，都在现场发生过：
① 推帧会回调到装配根注入的实现——`CompressedTurnArchiver` 在 ctx 没有会话归属时读
`app.Snapshot()`，而 Snapshot 要 `ViewMu.RLock`；同一 goroutine 持写锁再取读锁，
`sync.RWMutex` 不可重入 = **永久自锁**，`/compact` 返回、快照、提交、切会话一起冻死；
② 推帧在生产路径上不是纯计算（前缀重放厚摘要的**模型调用** + 原文归档 + 压缩栈写盘），
持锁跑它等于把**一个**会话的压缩变成全进程停摆。
跨段传递的只有**值拷贝**（压缩记录、被折区间、帧输入），锁内对象的指针不出锁；
C 段由 `RecordContextCompactionLocked` 按 requestID 自己复核归属（回合已换人 →
`recorded=false`，无主记录不落）。
推帧本身按会话键串行（`Coordinator.compactionPushLock`）：压缩栈是链式结构，
`PushCompact` 的链锚点校验要求一次只推一帧——这条串行原先由 `ViewMu` 顺带提供，
移出锁后必须显式补回；只包推帧，跨会话不互等。
已知边界：推帧仍跑在 `context.Background()` 上（`compaction_index.go`），
因此"停止"不会中断在飞的厚摘要模型调用——但交互面已不再被它扣住。

**读过再折（压缩的运行时读数闸，2026-10-02）**：压缩要改写的两样东西——agent 的
上下文（引擎历史）与压缩栈顶——都只能由**真拿到了模型读后感**的那次压缩改动。
`compactionSummaryProbe` 只说"摘要器装没装"（结构判断）；现场事故是"装好了、重放
调用在运行时失败"（回执 `summary_source=local`），而旧路径要等到推帧——那已经在
`replaceSessionHistory` **之后**——才知道，于是失败的压缩照样把上文顶掉了。因此
`prepareExecutionContextFor` 在压缩判据之后、装配之前经窄可选探针
`compactionReadbackProbe` 实测一次读数：读不到模型读后感 → 这次不折（`noSummary`），
上下文原样 append、不推栈顶、不落记录、不推进上下文版本，只留一条失败痕（终局
`compact_failed reason=no_model_readback`）；读到了 → 摘要经
`CompactionIndexRequest.PrecomputedSummary` 随推帧带下去，**同一次压缩不重复调用
模型**。探针缺省（fake/harness、不接摘要的宿主）→ 行为与改动前逐位相同；读数闸
不改变 `CompactionGates` 的门禁顺序，但把判据关提到读数之前收口（进度条不该在
模型调用的十几秒里停在起手帧上）。

**压缩失败：只留痕、不动上下文、不中断会话（2026-10-02）**。判据命中但压不下去
（拿不到模型读后感 / 换不来余量，见 `CompactionFailure*`）时，`compactDecision.Failure`
把成因带回调用方（`compact_failed`），三件事同时成立：

- **留痕**：A 段追加一条 `Failed=true` 的压缩记录（区间与 `FrameRef` 恒空、`Note`
  写字面量 + 数字事实）。它与成功记录同列表、同可见面（状态页一行），因此**跨轮次存活**；
  同时按「同一上下文版本 + 同一原因只留一条」幂等——失败会一直持续到某次压缩真成功，
  不然一条长会话会每轮追加一条痕（`sameCompactionFailure`）。
- **上下文照旧**：不折（`ContextRetainedFrom` 不动）、不推栈顶、不推进版本；装配上限
  从内部安全线（`budget`）换成 **provider 真实窗口**（`budget.Window`）——按安全线截断
  会把本来装得进窗口的旧轮次静默丢掉（"偷偷把旧消息折叠掉"）。
- **不中断**：装配后仍越安全线时，只要**不可压缩的那部分自己还装得下**
  （`requestOverhead <= budget`）就 best-effort 发出（估算器保守，超安全线 ≠ provider 收不下），
  并把 `estimated/budget/window/overhead` 写进失败痕；不可压缩部分自己超预算（如 system
  指令超窗口）或这次压缩没失败 → 照旧返回 `ErrProviderContextBudgetExceeded`。

## 扩展与 Review
`TaskPort.TranscriptFor` 已返回独立深拷贝：装配/异步制备调用方只读消费，不得再
叠加第二份 `append([]model.TranscriptEvent(nil), ...)` 复制；只读判空与压缩锚点
校验分别走 `TranscriptLenFor` / `TranscriptSeqAtFor`（不复制整份 transcript）。

新增压缩策略改 `fitExecutionHistory`；替换 token 估算走 `TaskPort` 计数面。
Review 重点：持锁不得调用外部端口、压缩后历史必须保留 system 前缀缓存
友好性、内部标记不得进入可见会话、正常路径不得重新注入 checkpoint（恢复
路径由 `history_safety.go` 单独负责）、累积段字节稳定（已定稿轮次不重排/
不改写，压缩是唯一使前缀失效的事件）、plan/task 尾部不参与压缩、provider
投影不得事后补写（工具轮模型正文原样保留、空正文与空工具结果保持空，
否则跨轮前缀或 DeepSeek model-output cache unit 失配）。
压缩判据另有三条边界：① 累积起点必须取 `ContextRetainedFrom`（含跨回合
继承），不得每次从 transcript 头部重算；② 尾窗选择与判据/装配必须同一估算器
（`TranscriptTailWindowBy`），记录值只用于装载；③ 压缩后必须回写新的起点
（普通压缩 = 保留窗口起点，自主压缩 = transcript 末尾），否则下一回合会把
已折出的前缀再算一遍。
无纪元显式压缩（冷加载会话）另有三条：① 不得伪造真实回合纪元——只能用
会话级维护身份，且身份必须成对撤销（异常路径也要撤销，否则会话停在假身份
上）；② 不得在可见面留下"正在执行"信号（`ChatState.Running`/快照
`Chat.RequestID`/任务注册表条目一律不动，状态是 `idle`）；③ 身份发放前必须
重判一次"会话此刻有没有在飞回合"，并发开回合时退回纪元路径或登记，不抢占。
工具配对的两条独立要求不要混：**记录内不得留孤儿/重复**（归一化剔除）与
**结果必须与声明相邻**（归一化重排）——只补不排就是 2026-09-17 的 400。
新增/修改归一化规则时同步 `looksLikeProviderValidToolPairs`（provider 规则的
本地编码），让"修完仍会被拒"在用例里红灯，而不是在线上。
压缩落点新增任何"慢活"（模型调用、写盘、外部端口回调、宿主注入实现）时必须放进
B 段（锁外），不得回填进 A/C；跨段只传值拷贝。推帧新增并发入口时按会话键取锁，
不要用全局锁——链锚点校验要求同会话一次只推一帧，跨会话必须并行。

## 测试

```text
go test ./application/assembly/context_runtime -count=1
```

根包 `context_controller_test.go`/`history_safety_test.go` 覆盖跨域集成；
前缀不变量与工具叙述归属分别由 `context_prefix_invariant_test.go`、
`context_narration_attribution_test.go` 钉住。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### compaction_frame.go

- `func (r compactionCompactedRange) Empty() bool` — Empty 报告这份区间没有任何可记录的边界。
- `func (input compactionFrameInput) metadata() compactionFrameMetadata` — metadata 把渲染输入投影为元数据结构（纯映射，不重算任何数字）。
- `func (input compactionFrameInput) readback() compactionReadback` — readback 组装细筛入口。segment_id 缺失时如实说明为什么没有这一跳——
- `func compactionFrameBody(input compactionFrameInput) string` — compactionFrameBody 渲染压缩帧正文：v2 标记 + JSON 元数据块 + Markdown 读后感块。
- `func marshalFrameMetadata(meta compactionFrameMetadata) string` — marshalFrameMetadata 序列化元数据块。这些结构体不含 channel/func，Marshal 不会
- `func (input compactionFrameInput) localCompactReason() string` — localCompactReason 说明这次为什么没有模型读后感。有降级原因（压缩 DAG 记下的开关
- `func (input compactionFrameInput) readingNotes() string` — readingNotes 渲染帧的 Markdown 一半。

### compaction_frame_test.go

- `func frameMetadataFrom(t *testing.T, body string) compactionFrameMetadata` — frameMetadataFrom 抽出帧正文里那个 fenced json 块并解析。抽不出/解析不了直接
- `func TestCompactionFrameBodyIsJSONMetadataPlusReadingNotes(t *testing.T)` — TestCompactionFrameBodyIsJSONMetadataPlusReadingNotes 钉住规范形状：
- `func TestCompactionFrameBodyMetadataCarriesCompactionFacts(t *testing.T)` — TestCompactionFrameBodyMetadataCarriesCompactionFacts：元数据块里的每个字段都对得上
- `func TestCompactionFrameBodyOmitsEmptyRange(t *testing.T)` — TestCompactionFrameBodyOmitsEmptyRange：没有可记的区间边界时 compacted 整个
- `func TestCompactionFrameBodyEmbedsSummaryVerbatim(t *testing.T)` — TestCompactionFrameBodyEmbedsSummaryVerbatim：有栈帧摘要时**原样嵌入**，
- `func TestCompactionFrameBodyAdmitsMissingEvidence(t *testing.T)` — TestCompactionFrameBodyAdmitsMissingEvidence：没有栈帧摘要（开关默认关、重放失败
- `func TestCompactionFrameBodyReadbackSaysWhyNoDrillDown(t *testing.T)` — TestCompactionFrameBodyReadbackSaysWhyNoDrillDown：缺 segment_id 时，正文必须
- `func TestCompactionFrameBodyWritesWhyNoModelSummary(t *testing.T)` — TestCompactionFrameBodyWritesWhyNoModelSummary：落到本地压缩时，正文必须写出
- `func TestCompactionFrameBodyBlamesTheRecordedPushFailure(t *testing.T)` — TestCompactionFrameBodyBlamesTheRecordedPushFailure：帧自己记着"连栈帧都没推成"时，

### compaction_index.go

- `func (c *Coordinator) pushCompactionFrame( sessionID, requestID string, overflow, replay []contract.EngineMessage, window task_context.TranscriptEventRange, precomputedSummary, precomputedSource, precomputedNote string, ) compactionIndexPush` — pushCompactionFrame 把这次压缩折出保留窗口的区间推进会话压缩栈。
- `func (p compactionIndexPush) gateDetail() string` — gateDetail 渲染门禁 index 关的 Detail：这一步的**事实**（有没有尝试、成没成、
- `func (p compactionIndexPush) sourceLabel() string` — sourceLabel 报告摘要来源；缺省写 (none) 而不是留空——空段会被读成"格式没写对"，
- `func (p compactionIndexPush) indexError() string` — indexError 返回推帧失败的真实原因（空 = 没失败、也没跳过）。帧正文据此如实写出
- `func (c *Coordinator) readbackCompactionSummary( sessionID string, overflow, replay []contract.EngineMessage, ) (CompactionIndexReceipt, bool)` — readbackCompactionSummary 在压缩之前试一次模型回读。attempted=false 表示这条
- `func (r CompactionIndexReceipt) hasModelSummary() bool` — hasModelSummary 报告回执里有没有**模型**读后感：只有 replay 才算一次成功的
- `func (c *Coordinator) compactionSummaryAvailable() bool` — compactionSummaryAvailable 探测这次压缩能不能拿到模型读后感。索引面未装配、
- `func overflowEvents(events []model.TranscriptEvent, from, to int) []model.TranscriptEvent` — overflowEvents 截取被折出保留窗口的 transcript 区间（events[from:to]）。

### compaction_latency.go

- `const latencyRingCapacity = 128` — latencyRingCapacity 是自动路径延迟样本的有界环容量：足够覆盖一次长会话的压缩频次，又不会让 Stats 的排序代价无界增长。
- `type latencySample struct` — latencySample 是一次自动压缩兑换的分段耗时（毫秒）。分段口径（D11）：prepare = 触发 → Phase A 完成（判据 + 摘要）；swap_wait = Ready → Swapped（等兑换边界 + 兑换本身）；total = 触发 → 兑换完成。
- `type latencyRecorder struct` — latencyRecorder 是被动压缩（自动路径）的跨轮聚合计时器：有界样本环 + 分位读面。它刻意不与 CompactionGateTiming 合并——后者是**单轮瞬态**的门禁分段（服务进度条，轮次结束即丢），本 recorder 是**跨轮聚合**的延迟分布（服务 runtime 指标与完成日志），两者生命周期与消费方都不同。
- `func (r *latencyRecorder) Record(prepareMS, swapWaitMS, totalMS int64)` — Record 追加一条样本；环满后滚动覆盖最旧的。
- `func (r *latencyRecorder) Stats() dto.CompactionLatencyStats` — Stats 返回 total 口径的 p50/p90/p99 与样本数（快照 wire 只暴露这一组；prepare / swap_wait 的分段耗时走完成日志，不进 wire）。
- `func percentileSorted(sorted []int64, pct float64) int64` — percentileSorted 在升序样本上取最近邻百分位（index = ceil(p/100·n)−1）：确定性口径，单样本时三个分位恒等于该样本，空样本返回 0。

### compaction_state.go

- `type compactionPhase string` — 被动压缩异步化的显式状态机（D6：唯一去重判据，owner = kernel/context）。迁移图（预决 §4）：idle ──过线触发(D1/D2)──> scheduled ──gate 拿到(D4)──> preparing preparing ──Phase A 完成──> ready preparing ──失败(D7)──>（Failed 瞬态轨迹）──> idle ready ──边界兑换成功(D13+D14)──>（swapping 内部态）──> idle ready ──D14 任一不满足──>（Stale 瞬态轨迹）──> idle scheduled/preparing/ready ──新触发──> 跳过（不重复起 LLM、不排队第二份）swapping 是兑换重演期间的内部防重入态：兑换复用 compactTaskContextFor，重演会再次进入装配入口的 BeginAsyncSwapIfReady——此刻状态机必须回答"不在 ready"，否则无限递归。它不在预决图上，Swapped 后自动回 idle。锁纪律：asyncMu 独立短锁，只保护 asyncStates；所有迁移方法各自取锁，调用点不得持有 Core.ViewMu（与 pendingCompactMu 同一口径，避免嵌套）。物料（摘要章节/区间锚）只存在于 ready 期间：兑换取走副本或丢弃即释放。状态不进快照、不加事件；可见面仍走 compaction.progress（D8）。
- `type asyncCompactionMaterial struct` — asyncCompactionMaterial 是 Phase A 制备、Phase B 兑换的物料包：全部是制备时刻的**只读值快照**（D3：Phase A 不改任何状态）。
- `type compactionState struct` — compactionState 是每会话一份的状态机实例。
- `func (c *Coordinator) asyncStateFor(sessionID string) *compactionState` — asyncStateFor 返回（惰性创建）会话的状态机实例。调用方持有 asyncMu。
- `func (c *Coordinator) peekAsyncPhase(sessionID string) compactionPhase` — peekAsyncPhase 读当前相位（只读，短锁）。
- `func (c *Coordinator) tryTakeAsyncSlot(sessionID string) bool` — tryTakeAsyncSlot 尝试 idle → scheduled（占槽并锚定 total 起点）：false = 相位非 idle，触发被状态机去重跳过（D6）。
- `func (c *Coordinator) abortScheduleAsync(sessionID string)` — abortScheduleAsync 撤销一次 scheduled 占槽（gate 没拿到，D4：本次不启动）。
- `func (c *Coordinator) beginPrepareAsync(sessionID string) bool` — beginPrepareAsync scheduled → preparing（Phase A goroutine 开跑时）。
- `func (c *Coordinator) completePrepareAsync(sessionID string, material asyncCompactionMaterial) bool` — completePrepareAsync preparing → ready，物料定格（readyAt = swap_wait 起点）。
- `func (c *Coordinator) failPrepareAsync(sessionID string)` — failPrepareAsync preparing → idle（D7：Failed 是瞬态轨迹，自动回 idle，下回合收尾线仍过线自然重触发，无定时重试风暴）。
- `func (c *Coordinator) beginSwapAsync(sessionID string) (asyncCompactionMaterial, bool)` — beginSwapAsync ready → swapping，交出物料副本。false = 相位非 ready（含 swapping 自身：防兑换重演递归）。
- `func (c *Coordinator) finishSwapAsync(sessionID string, ok bool)` — finishSwapAsync swapping → idle：ok=true = 兑换完成（Swapped 自动回），ok=false = D14 失败/Stale 丢弃。物料已在 beginSwap 时取走，这里只归位。时延打点由兑换路径负责（它手里有各段锚点），状态机不重复记。
- `func (c *Coordinator) MaybeScheduleAsyncCompaction(sessionID string)` — MaybeScheduleAsyncCompaction 是回合收尾评估点（D1）：过线且状态机空闲且 gate 空闲时，后台启动 Phase A 制备。
- `type asyncPrepareSnapshot struct` — asyncPrepareSnapshot 是 Phase A 开始时刻的只读取材：兑换物料与摘要重放都以这份快照为准（判据评估与制备之间 transcript 可能增长，以制备时刻锚定，兑换时 D14 校验兜底）。
- `func (c *Coordinator) snapshotForAsyncPrepare(sessionID string) (asyncPrepareSnapshot, bool)` — snapshotForAsyncPrepare 在 ViewMu 短锁内取齐 Phase A 的只读材料（D3：Phase A 不改任何状态）。
- `func (c *Coordinator) runAsyncPrepare(sessionID string)` — runAsyncPrepare 是 Phase A：估算判据已过线（调度前判过），这里只做重活——摘要 LLM 实测读数（锁外，走账号池既有租约，D5）——并制备物料。
- `func (c *Coordinator) estimateAsyncCompactionTrigger(sessionID string) (valve, softLine int, ok bool)` — estimateAsyncCompactionTrigger 是回合收尾的快速 token 估算（D1：L1 命中不全量重扫）：返回阀门口径判据量与 compactionSoftLine。ok=false 表示会话还没有可评估的执行状态（冷加载等），本轮不触发。
- `func (c *Coordinator) BeginAsyncSwapIfReady(sessionID, requestID string) bool` — BeginAsyncSwapIfReady 是边界兑换入口（D13：装配入口 / 回合收尾评估点，先到先兑）。
- `func (c *Coordinator) releaseMaintenanceIdentity(sessionID, requestID string)` — releaseMaintenanceIdentity 撤销维护身份（End 需要调用方持 ViewMu）。
- `func (c *Coordinator) asyncSwapGuard(sessionID string, material asyncCompactionMaterial) (string, string)` — asyncSwapGuard 是兑换前的 D14 有效性校验（ViewMu 短锁）。返回 (deferReason, staleReason)：defer = 暂时让位（物料回 ready），stale = 永久失效（物料丢弃）。
- `func (c *Coordinator) cancelSwapAsync(sessionID string, material asyncCompactionMaterial)` — cancelSwapAsync swapping → ready：兑换让位（显式占用 / 身份失配 / 维护身份拿不到），物料还原，下一边界再兑。
- `func (c *Coordinator) CompactionLatencyStats() dto.CompactionLatencyStats` — CompactionLatencyStats 返回自动路径兑换时延的聚合读面（D10-b）：进程级样本环（跨会话聚合——压缩是全局行为，分位统计需要样本量；口径与"只记自动路径"见 latencyRecorder）。
- `func valveTokens(total, fixedTokens int) int` — valveTokens 是压缩阀门口径的唯一实现（判据单实现纪律）：判据量 = 整条请求估算 − 固定装配（引擎级 system 前缀 + 工具 schema）。

### compaction_progress.go

- `func CompactionGateTotal() int` — CompactionGateTotal 返回一轮压缩的门禁总数（进度条分母）。
- `func CompactionGateIndex(gate string) int` — CompactionGateIndex 返回门禁在权威顺序里的序号（1 起）；未知 id 返回 0。
- `func (c *Coordinator) startCompactionProgress(sessionID, requestID string, version uint64, origin string) *compactionProgress` — startCompactionProgress 开启一轮门禁进度。没有会话路由键或宿主不支持按会话
- `func (p *compactionProgress) begin()` — begin 发**起手帧**（见 event.CompactionPhaseBegin）：显式压缩在动第一个重活
- `func (p *compactionProgress) gate(id, detail string)` — gate 通告「第 index 关收口」。未知 id 也发（序号 0 会被形状测试抓到），
- `func (p *compactionProgress) GateTimings() []CompactionGateTiming` — GateTimings 返回本轮已收口门禁的实测耗时（副本）。调用点在本轮收口之后
- `func (p *compactionProgress) elapsedLocked() int` — elapsedLocked 返回距上一帧的毫秒数并推进计时基准。调用方持锁。
- `func (p *compactionProgress) setVersion(version uint64)` — setVersion 在自主压缩另开新纪元时校正本轮版本：判定关拿到的版本号可能还是
- `func (p *compactionProgress) skip(reason string)` — skip 记下「本轮压缩了但不落记录」的原因（settle 时拼进 Detail）。没有它，读者
- `func (p *compactionProgress) skipOutcome(outcome CompactOutcome)` — skipOutcome 记下本轮"没有落记录"的结果分类（settle 时优先于默认的
- `func (p *compactionProgress) settle(err error, recorded bool, outcome string)` — settle 收口本轮：err 非空即失败终局（Outcome 带真实原因），否则按是否落了
- `func (p *compactionProgress) publish(payload event.CompactionProgress)`

### compaction_push_lock_test.go

- `func (probe *pushConcurrencyProbe) PushCompactionFrame( _ context.Context, sessionID string, _ CompactionIndexRequest, ) (CompactionIndexReceipt, error)`
- `func (probe *pushConcurrencyProbe) maxConcurrent() int`
- `func pushProbeOverflow() []contract.EngineMessage` — pushProbeOverflow 是一份非空的溢出素材（空溢出走 Skipped 分支，不会问索引面）。
- `func startPush(coordinator *Coordinator, sessionID string) chan struct` — startPush 在后台发起一次推帧，返回完成信号与（推完后的）回执读取。
- `func awaitEntered(t *testing.T, entered <-chan string) string`
- `func awaitPush(t *testing.T, done chan struct{})`
- `func TestCompactionPushSerializesWithinSession(t *testing.T)` — TestCompactionPushSerializesWithinSession：同会话的两条推帧不得重叠。
- `func TestCompactionPushDoesNotSerializeAcrossSessions(t *testing.T)` — TestCompactionPushDoesNotSerializeAcrossSessions：锁必须按会话键取——

### compaction_stack.go

- `func NewCompactionStack(deps CompactionStackDeps) *CompactionStack` — NewCompactionStack 装配一例（装配点是组合根：`assemble.Runtime` 的构造器）。
- `func frameSummaryNote(frame store.CompactFrame) string` — frameSummaryNote 从帧证据里读出降级原因（ref 前缀 `compact-local:` 的那条，由
- `func frameLocalDegrade(frame store.CompactFrame) (code, note string)` — frameLocalDegrade 从帧证据里读出降级码与原因（ref `compact-local:<code>` 的
- `func (stack *CompactionStack) SummaryAvailable() bool` — SummaryAvailable 报告装配层压缩这次能不能拿到**模型生成的读后感**
- `func (stack *CompactionStack) Readback( ctx context.Context, _ string, request CompactionFrameRequest, ) (CompactionFrameReceipt, error)` — Readback 在压缩**之前**试一次前缀重放厚摘要，把「这次到底有没有模型读后感」从结构
- `func (stack *CompactionStack) Push( ctx context.Context, sessionID string, request CompactionFrameRequest, ) (CompactionFrameReceipt, error)` — Push 生成一帧并压入该会话的压缩栈，返回回执。

### compaction_stack_test.go

- `func TestFrameLocalDegradeReadsCodeAndNote(t *testing.T)`
- `func TestFrameLocalDegradeWithoutEvidenceKeepsSilence(t *testing.T)`
- `func TestCompactionStackSummaryAvailableFollowsSummarizer(t *testing.T)`
- `func TestCompactionStackWithoutStoreReportsUnbound(t *testing.T)` — TestCompactionStackWithoutStoreReportsUnbound：未绑定上下文存储时，推帧/读数都必须
- `func (stubSummarizer) Summarize(context.Context, seelexctx.ReplayRequest) (seelexctx.ReplayResult, error)`

### coordinator.go

- `func IsActiveSkillContent(content string) bool` — IsActiveSkillContent 判定内容是否为激活技能 internal 事件（Append-only
- `func (c *Coordinator) compactionPushLock(sessionID string) *sync.Mutex` — compactionPushLock 返回指定会话的推帧串行锁（惰性创建）。
- `func NewCoordinator(deps Deps) *Coordinator` — NewCoordinator 构造 context 域协调器。
- `func (c *Coordinator) ScheduleForceCompact(sessionID string)` — ScheduleForceCompact 登记「该会话下一次装配 provider 上下文时按显式路径压缩」。
- `func (c *Coordinator) consumePendingForceCompact(sessionID string) bool` — consumePendingForceCompact 取走（并清除）登记项：true = 本次装配按显式压缩处理。
- `func (c *Coordinator) Ports() Ports` — Ports 是装配端口图的只读快照（组装校验/诊断用）。
- `func (c *Coordinator) CompactTaskContext(requestID string) error` — CompactTaskContext 把整个可变 transcript 替换为一个私有、有界的 checkpoint
- `func (c *Coordinator) CompactTaskContextFor(sessionID, requestID string) error` — CompactTaskContextFor 把指定会话整个可变 transcript 替换为一个私有、有界
- `func (c *Coordinator) forceCompactTaskContextFor(ctx context.Context, sessionID, requestID string) (compactDecision, error)` — forceCompactTaskContextFor 是显式压缩入口（/compact、compact_context）：
- `func (c *Coordinator) compactTaskContextFor(sessionID, requestID string, options prepareOptions) error`
- `func (c *Coordinator) persistCompactionCheckpoint(sessionID string) error` — persistCompactionCheckpoint 把压缩 checkpoint 按**会话自己的归属**落盘。
- `func (c *Coordinator) CompactContextNow(ctx context.Context, sessionID string) (CompactResult, error)` — CompactContextNow 主动压缩指定会话的可变 transcript（`/compact` 命令与
- `func (c *Coordinator) compactSessionContextWithoutEpoch(ctx context.Context, sessionID string) (CompactResult, bool, error)` — compactSessionContextWithoutEpoch 处理"会话没有在飞回合"（冷加载、刚清空）
- `func (c *Coordinator) hasCompactableSessionContext(sessionID string) bool` — hasCompactableSessionContext 判定会话是否装载了**可压缩的对话材料**：transcript
- `func (c *Coordinator) sessionLocationLocked(sessionID string) (session_runtime.Location, sessionLocationKind)` — sessionLocationLocked 返回指定会话的持久化定位及其解析结论。定序：
- `func (c *Coordinator) PrepareExecutionContext(requestID, currentInput string) (string, error)` — PrepareExecutionContext 从 durable task 状态与完整 transcript 单元重建
- `func (c *Coordinator) PrepareExecutionContextFor(sessionID, requestID, currentInput string) (string, error)` — PrepareExecutionContextFor 从 durable task 状态与完整 transcript 单元重建
- `func compactionOrigin(options prepareOptions, state *task_context.TaskExecutionState) string` — compactionOrigin 判定一轮压缩的来源：自动路径（软/硬阈值、自主压缩）记 auto，
- `func compactionSoftLine(budget task_context.ContextBudget) int` — compactionSoftLine 返回压缩的软线：`limits.context_soft_percent × budget.Budget`（ForFixed 后的有效预算），同时用于回合收尾异步被动压缩的触发判据（valve ≥ 软线即触发，不等硬线）与同步自动压缩落点的有效性校验。
- `func (c *Coordinator) prepareExecutionContextFor(sessionID, requestID, currentInput string, options prepareOptions) (out string, err error)`
- `func composeRequestTail(currentInput, workTable, environment string) string` — composeRequestTail 是动态请求尾块的唯一组装点：
- `func (c *Coordinator) fitExecutionHistory( systemPrompt string, systems []contract.EngineMessage, planMessage string, events []model.TranscriptEvent, currentInput string, tools []model.Tool, target int, windowed bool, maxUnits int, ) ([]contract.EngineMessage, int, int)` — fitExecutionHistory 按目标预算装配 provider 历史：稳定前缀（system）→
- `func (c *Coordinator) tryFitExecutionHistory( systemPrompt string, systems []contract.EngineMessage, planMessage string, events []model.TranscriptEvent, currentInput string, tools []model.Tool, target int, maxUnits int, ) ([]contract.EngineMessage, int, int)` — tryFitExecutionHistory 装配一次 system → context → plan 历史并估算 token，
- `func (c *Coordinator) transcriptUnitTokens(unit []model.TranscriptEvent) int` — transcriptUnitTokens 按请求装配同款估算器给一个协议单元计价。保留窗口
- `func (c *Coordinator) transcriptWindowTruncated(head []model.TranscriptEvent) bool` — transcriptWindowTruncated 回答"被保留窗口丢掉的头部里，是否真有已定稿的
- `func (c *Coordinator) compressExecutionHistory( systemPrompt string, systems []contract.EngineMessage, summary string, planMessage string, currentInput string, tools []model.Tool, budget task_context.ContextBudget, ) ([]contract.EngineMessage, int, bool)` — compressExecutionHistory 是自主压缩兜底：正常有界窗口装不下全量预算时，
- `func AutonomousCompactionMessage(summary string) string` — AutonomousCompactionMessage 渲染自主压缩帧正文（system 消息）：显式告知
- `func retainedMatchesTranscriptPrefix(systems []contract.EngineMessage, events []model.TranscriptEvent) bool` — retainedMatchesTranscriptPrefix 判定引擎保留段（非 system 的已定稿轮次）
- `func (c *Coordinator) planContextMessageLocked(sessionID string) string`
- `func currentPlanSlice(arguments, currentNode string) any`
- `func excludeCurrentInputEvent(events []model.TranscriptEvent, requestID, currentInput string) []model.TranscriptEvent`
- `func (c *Coordinator) protectOversizedCurrentInputLocked(sessionID, requestID, currentInput string, budget task_context.ContextBudget) string` — protectOversizedCurrentInputLocked 把超**单条**预算的当前输入归档为引用：
- `func ContentReferenceWarning(resultRef string) string` — ContentReferenceWarning 是超限用户输入归档引用警告文本。
- `func (c *Coordinator) rejectOversizedToolResults(sessionID string, maxChars int) (bool, error)` — rejectOversizedToolResults 把超限输出替换为显式重试指令（不给头部/尾部
- `func RejectToolResults(history []contract.EngineMessage, maxChars int) ([]contract.EngineMessage, bool)` — RejectToolResults 替换超限工具结果为显式引用警告（纯函数面）。
- `func rejectToolResultsWithRefs(history []contract.EngineMessage, maxChars int, refs map[string]string) ([]contract.EngineMessage, bool)`
- `func IsOversizedToolResult(content string, maxChars int) bool` — IsOversizedToolResult 判定工具结果是否超限（或带框架截断标记）。
- `func OversizedToolResultWarning(name, resultRef string) string` — OversizedToolResultWarning 是超限工具结果归档警告文本。
- `func ProviderSafeToolResult(name, result string, toolErr error) string` — ProviderSafeToolResult 把超限工具结果替换为警告（provider 路径）。
- `func EstimateEngineHistoryTokens(history []contract.EngineMessage) int` — EstimateEngineHistoryTokens 估算引擎历史 token 数（纯函数面）。
- `func TaskContextRecoveryHistory(history []contract.EngineMessage, checkpoint string) []contract.EngineMessage` — TaskContextRecoveryHistory 保留 system 指令并把可变协议记录替换为 checkpoint。
- `func RetainedSystemHistory(history []contract.EngineMessage) []contract.EngineMessage` — RetainedSystemHistory 保留稳定前缀 + 已定稿轮次的 append-only 累积段：
- `func RetainedSystemOnly(history []contract.EngineMessage) []contract.EngineMessage` — RetainedSystemOnly 保留一条产品指令（框架侧摘要也是 system 消息，全保留
- `func isDynamicTailMessage(message contract.EngineMessage) bool` — isDynamicTailMessage 判定消息是否为动态尾部/控制消息（plan 上下文、
- `func retainedContextEventCount(retained []contract.EngineMessage) int` — retainedContextEventCount 返回保留段中已定稿轮次的 message 数（与
- `func (c *Coordinator) RemoveTaskContextCheckpoints() error` — RemoveTaskContextCheckpoints 阻止 Application 控制消息被持久化/重建为
- `func (c *Coordinator) RemoveTaskContextCheckpointsFor(sessionID string) error` — RemoveTaskContextCheckpointsFor 阻止 Application 控制消息被持久化/重建为
- `func IsTaskContextCheckpoint(content string) bool` — IsTaskContextCheckpoint 判定内容是否为上下文 checkpoint 标记。
- `func (c *Coordinator) RecordContextControlFailure(requestID string, err error)` — RecordContextControlFailure 把 hook 失败转移给 runChat（委托 task 域）。
- `func (c *Coordinator) TakeContextControlFailure(requestID string) error` — TakeContextControlFailure 取走当前请求的 context 控制失败（委托 task 域）。
- `func (c *Coordinator) engineHistory(sessionID string) []contract.EngineMessage` — engineHistory 返回指定会话引擎历史（会话路由引擎用 HistoryFor，否则活跃
- `func (c *Coordinator) setEngineSystemPrompt(sessionID, prompt string)` — setEngineSystemPrompt 设置指定会话引擎 system prompt（会话路由引擎用
- `func (c *Coordinator) replaceEngineHistory(sessionID string, history []contract.EngineMessage) error` — replaceEngineHistory 会话内替换指定会话引擎历史（会话路由引擎用
- `func (c *Coordinator) clearEngineHistory(sessionID string)` — clearEngineHistory 清空指定会话引擎历史（会话路由引擎用 ClearHistoryFor，

### history.go

- `func interruptedToolResultContent(name string) string` — interruptedToolResultContent 生成缺失 tool 结果的协议占位正文：明示该
- `func NewHistoryCoordinator(core *state.Core) *HistoryCoordinator` — NewHistoryCoordinator 构造 history 域协调器。
- `func (h *HistoryCoordinator) PrepareProviderHistory() error` — PrepareProviderHistory 使每条持久化消息对拒绝空 content 的 provider 安全
- `func (h *HistoryCoordinator) PrepareProviderHistoryFor(sessionID string) error` — PrepareProviderHistoryFor 使每条持久化消息对拒绝空 content 的 provider
- `func (h *HistoryCoordinator) PrepareNewHistoryContentFor(sessionID string) error` — PrepareNewHistoryContentFor 仅修复引擎历史中新 append 的空正文消息
- `func (h *HistoryCoordinator) replaceEngineHistory(sessionID string, history []contract.EngineMessage) error` — replaceEngineHistory 会话内替换指定会话引擎历史（会话路由引擎用
- `func (h *HistoryCoordinator) engineHistory(sessionID string) []contract.EngineMessage` — engineHistory 返回指定会话引擎历史（会话路由引擎用 HistoryFor，否则活跃
- `func (p toolCallPairing) emitInPlace(index int) bool` — emitInPlace 报告某 tool 行能否原样输出：它是所服务声明的结果，且位置已经落在
- `func (p toolCallPairing) declarationHasInPlaceResult(index int) bool` — declarationHasInPlaceResult 报告声明行 index 的结果里是否存在"原地输出"的那
- `func isInterruptedToolResult(message contract.EngineMessage) bool` — isInterruptedToolResult 报告一行 tool 结果是否为合成占位（不是真实工具输出）。
- `func indexToolCallPairing(history []contract.EngineMessage) toolCallPairing`
- `func RepairInterruptedToolChains(history []contract.EngineMessage) ([]contract.EngineMessage, bool)` — RepairInterruptedToolChains 修复历史里的工具链，使它在 provider 的 tool 配对
- `func RepairEmptyHistoryContent(history []contract.EngineMessage) ([]contract.EngineMessage, bool)` — RepairEmptyHistoryContent 使历史对拒绝空 content 的 provider 安全
- `func IsProviderOnlyHistoryContent(content string) bool` — IsProviderOnlyHistoryContent 识别仅用于满足 provider 非空 content 要求的

### history_pairing_gap_test.go

- `func TestRepairInterruptedToolChainsPairsRepeatedDeclarationOccurrence(t *testing.T)` — TestRepairInterruptedToolChainsPairsRepeatedDeclarationOccurrence：同一 call_id
- `func TestRepairInterruptedToolChainsKeepsRepeatedResultWithRepeatedDeclaration(t *testing.T)` — TestRepairInterruptedToolChainsKeepsRepeatedResultWithRepeatedDeclaration：反过来
- `func TestRepairInterruptedToolChainsDropsEmptyCallIDDeclaration(t *testing.T)` — TestRepairInterruptedToolChainsDropsEmptyCallIDDeclaration：声明里的空 ID 调用

### history_recovery_test.go

- `func interruptedChainHistory(withSuffixText, atTail bool) []contract.EngineMessage` — interruptedChainHistory 构造残缺工具链 provider 历史（同三处探针语义）：
- `func TestRepairInterruptedToolChainsFillsMissingResultBeforeSuffixText(t *testing.T)` — TestRepairInterruptedToolChainsFillsMissingResultBeforeSuffixText：
- `func TestRepairInterruptedToolChainsFillsAllMissingAtTail(t *testing.T)` — TestRepairInterruptedToolChainsFillsAllMissingAtTail：会话尾以残缺链收尾
- `func TestRepairInterruptedToolChainsSkipsCompleteChainsAndIsIdempotent(t *testing.T)` — TestRepairInterruptedToolChainsSkipsCompleteChainsAndIsIdempotent：
- `func TestRepairInterruptedToolChainsReordersResultBackToDeclaration(t *testing.T)` — TestRepairInterruptedToolChainsReordersResultBackToDeclaration：缺失 ID 的
- `func TestRepairInterruptedToolChainsDropsOrphanResult(t *testing.T)` — TestRepairInterruptedToolChainsDropsOrphanResult：没有任何 assistant 宣告该
- `func TestRepairInterruptedToolChainsDropsDuplicateResult(t *testing.T)` — TestRepairInterruptedToolChainsDropsDuplicateResult：同一 call_id 的第二个结果
- `func looksLikeProviderValidToolPairs(history []contract.EngineMessage) bool` — looksLikeProviderValidToolPairs 是 provider 工具配对规则的本地校验器：

### history_test.go

- `func TestRepairEmptyHistoryContentPreservesToolCallAssistantContent(t *testing.T)`
- `func TestRetainedSystemHistoryKeepsStablePrefixAndSettledContext(t *testing.T)`
- `func TestAutonomousCompactionMessageIsBoundedAndDynamicTail(t *testing.T)` — TestAutonomousCompactionMessageIsBoundedAndDynamicTail：自主压缩帧带协议
- `func TestCompactionFrameNeverReentersCompactionInput(t *testing.T)` — TestCompactionFrameNeverReentersCompactionInput：帧是**终态**——一次压缩产生的帧绝不
- `func retainedContents(history []contract.EngineMessage) []string`
- `func TestRetainedSystemHistoryKeepsActiveSkillEvent(t *testing.T)` — TestRetainedSystemHistoryKeepsActiveSkillEvent：激活技能事件是 append-only
- `func TestBudgetFinalizationMarkerIsDynamicTail(t *testing.T)` — TestBudgetFinalizationMarkerIsDynamicTail：预算收尾输入是每轮重建的控制行，

### layout.go

- `func (l ContextLayout) zone(kind string) ContextZone` — zone 返回指定 kind 的分区（缺失 → 只带 kind 的零值）。
- `func (r RetainDecision) Terse() string` — Terse 渲染保留窗口决策的一行事实（门禁 Detail 用：短、无文案）。
- `func (l ContextLayout) RetainTerse() string` — RetainTerse 渲染保留窗口决策的一行事实。
- `func (l ContextLayout) ZonesTerse() string` — ZonesTerse 渲染四区 token 数的一行事实（门禁 Detail 用）。
- `func (c *Coordinator) buildContextLayout( systemPrompt string, assembled []contract.EngineMessage, currentInput string, ) ContextLayout` — buildContextLayout 把装配后的 provider 历史切进四区并汇总判据量：分区判据见
- `func (c *Coordinator) countRequestTokens( systemPrompt string, history []contract.EngineMessage, currentInput string, tools []model.Tool, ) int` — countRequestTokens 适配 TaskPort.CountRequestTokens 到四区切分的计数签名。
- `func ContextZones( systemPrompt string, assembled []contract.EngineMessage, currentInput string, count zoneCounter, ) []ContextZone` — ContextZones 把装配后的 provider 历史切进四区并给出各区 token 数、条数与来源。
- `func retainWindowDecision( config seelexctx.WindowConfig, allContextTokens int, budget task_context.ContextBudget, floorPercent int, ) RetainDecision` — retainWindowDecision 计算保留窗口（③ 的边界）并留下决策事实：

### layout_test.go

- `func layoutTestCounter(systemPrompt string, history []contract.EngineMessage, currentInput string, _ []model.Tool) int` — layoutTestCounter 是四区切分的确定性计数：system 段 3、每条历史 10、当轮输入
- `func TestContextZonesClassifiesFourZones(t *testing.T)` — TestContextZonesClassifiesFourZones：四区显式化的分区判据全部是消息自身的
- `func TestRetainWindowDecisionRecordsFacts(t *testing.T)` — TestRetainWindowDecisionRecordsFacts：保留窗口决策把"拿什么数字比的"全部记下
- `func TestContextLayoutTerseAndZonesRender(t *testing.T)` — TestContextLayoutTerseAndZonesRender：门禁 Detail 与帧正文读同一份 layout——
- `func TestCompactionFrameBodyCarriesZoneLayout(t *testing.T)` — TestCompactionFrameBodyCarriesZoneLayout：帧正文必须带上四区事实——否则记录里

### replay_material.go

- `func replayMaterialFor(existing, fullContext []contract.EngineMessage) []contract.EngineMessage` — replayMaterialFor 选这次压缩喂给重放的那份素材。
- `func hasConversationBody(messages []contract.EngineMessage) bool` — hasConversationBody 报告素材里有没有**对话正文**：非 system 角色、且正文非空或带

### replay_material_test.go

- `func TestHasConversationBodyTable(t *testing.T)` — TestHasConversationBodyTable 钉住"引擎历史里有没有对话正文"这组形状。
- `func TestReplayMaterialForFallbackTable(t *testing.T)` — TestReplayMaterialForFallbackTable：素材选择的两条事实——有正文时**逐字**用

### request_tail_test.go

- `func TestComposeRequestTailKeepsEnvironmentAfterInput(t *testing.T)`
- `func TestComposeRequestTailOmitsEmptyBlocks(t *testing.T)`

### session_history.go

- `func (c *Coordinator) sessionHistory(sessionID string) []contract.EngineMessage` — sessionHistory 读指定会话的引擎历史（会话路由端口优先）。
- `func (c *Coordinator) replaceSessionHistory(sessionID string, history []contract.EngineMessage) error` — replaceSessionHistory 写指定会话的引擎历史：替换经会话路由端口下发，落点由引擎
- `func (c *Coordinator) setSessionSystemPrompt(sessionID, prompt string)` — setSessionSystemPrompt 把本会话 system prompt 推进引擎历史。它不改写进程级 prompt
- `func (h *HistoryCoordinator) sessionHistory(sessionID string) []contract.EngineMessage` — sessionHistory / replaceSessionHistory 是 HistoryCoordinator 的同款入口（provider 历史
- `func (h *HistoryCoordinator) replaceSessionHistory(sessionID string, history []contract.EngineMessage) error`
- `func (c *Coordinator) withInFlightTail(existing, assembled []contract.EngineMessage) []contract.EngineMessage` — withInFlightTail 把「正在飞的那一截」接回压缩产物尾部。
- `func inFlightTail(history []contract.EngineMessage) []contract.EngineMessage` — inFlightTail 返回历史末尾那段「assistant 带 tool_calls、其中至少一个 call 还没有
- `func sameToolCalls(left, right []contract.EngineToolCall) bool`
- `func sameCompactionFailure(records []model.ContextCompaction, failure model.ContextCompaction) bool` — sameCompactionFailure 判定失败的压缩是否**同一次**：同一上下文版本 + 同一原因

### session_location_scope_repro_test.go

- `func TestCompactionCheckpointPersistMustNotLandInViewWorkspace(t *testing.T)` — ── 错误复现：压缩 checkpoint 的落点解析（sessionLocationLocked）───────────────
- `func (port *plainSessionPort) PersistCurrentSession(location session_runtime.Location, sessionID string) error`
- `func (port *plainSessionPort) locations() []string`
- `func (port *recordingSessionPort) PersistCurrentSession(location session_runtime.Location, sessionID string) error`
- `func (port *recordingSessionPort) LocateSessionResolved(sessionID string) (session_runtime.Location, bool)`
- `func (port *recordingSessionPort) locations() []string`
- `func listed(router *store.Router, projectID, sessionID string) bool` — listed 报告项目目录枚举（左侧栏的数据源口径）里是否列出了该会话。

### wiring.go

- `func ReplayInputTokens(configuredTokens, contextWindow int) int` — ReplayInputTokens 返回分片重放的片预算（模型输入侧）：取账号上下文窗口减去
- `func NewCompactionSummarizer(completer agent.Completer, enabled bool) (seelexctx.PrefixReplaySummarizer, string)` — NewCompactionSummarizer 按开关构造前缀重放厚摘要器（limits.context_compaction_summary）。
- `func WindowTailBudget(contextWindow int, policy seelexctx.WindowPolicy) (tokenBudget, maxUnits int)` — WindowTailBudget 推导主会话 DurableHistory 的读尾预算（D1，plan.md §9）。
- `func CoverHistoryGap(ctx context.Context, deps GapCoverageDeps) error` — CoverHistoryGap 把滑动窗口与压缩内容之间的真空区轮次压缩为合并帧
- `func RelatedMemoryBlocks(frames []store.CompactFrame, query string) []seelectx.PromptBlock` — RelatedMemoryBlocks 按当前查询从 CompactStack 全部帧选取相关记忆块

### wiring_test.go

- `func TestReplayInputTokensPrefersConfiguredKnob(t *testing.T)` — TestReplayInputTokensPrefersConfiguredKnob 钉住旋钮的**零值语义**：未配置
- `func TestNewCompactionSummarizerReportsWhyMissing(t *testing.T)` — TestNewCompactionSummarizerReportsWhyMissing 钉住三条 nil 出口**各带一条理由**：
- `func (p *stubWindowPolicy) WindowRounds(_ context.Context, info seelexctx.ProviderContextInfo) (int, error)`
- `func TestWindowTailBudgetFallsBackToDefaultRounds(t *testing.T)` — TestWindowTailBudgetFallsBackToDefaultRounds：读尾预算的两维——tokenBudget 取窗口，
- `func (s *stubCompactStacks) CompactStackSnapshot() []store.CompactFrame`
- `func (s *stubCompactStacks) PushCompact(frame store.CompactFrame) error`
- `func TestCoverHistoryGapSkipsWithoutBaseline(t *testing.T)` — TestCoverHistoryGapSkipsWithoutBaseline 钉住这条判据：**没有压缩基线就不补真空区**
- `func TestRelatedMemoryBlocksSelection(t *testing.T)` — TestRelatedMemoryBlocksSelection 钉住选取判据：无记录/空查询/无命中都不注入
