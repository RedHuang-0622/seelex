# task_context

## 生态位

任务域协调器，含两个面：

- **任务执行域**（`Coordinator`/`TaskService`）：`TaskExecutionState`
  （功能打点快照与终态判定）、`TaskService`（Plan 打卡/终态工具）、
  append-only transcript、checkpoint、result-ref、token 审计
  （`CalibratedTokenCounter`）、plan 帧状态与 ReAct 预算。
- **任务台账域**（`Ledger`，R11-task 从装配层 `ports.go`（已删除）
  下沉）：跨会话工作表格的合并读面、会话 scope 分区写面、会话级默认批次、
  清单（`kind=todo`）面。

主要调用方：`backend/engine/assemble`（组合根，构造 `Ledger` 并注入宿主，
`Runtime` 只保留薄转发）；执行域的权威状态经 `session_runtime`/
`context_runtime` 端口被其它域消费。`application/assembly` 经
[`application/execution/taskcontext`](../../application/execution/taskcontext/README.md)
的 identity facade 消费 Task Coordinator/helper。

## 职责与非职责

- 做：`BeginTask`/`ActivateTaskSkillsLocked`/`AppendTranscriptEventLocked`/
  `BuildTaskCheckpointLocked`/`TaskProjectionLocked`、终态工具
  `VerifyAndApply`、`ObserveTool/PlanEvent/ModelOutput`、上下文压缩记录、
  plan 栈/重规划/预算状态、token 计数与上下文预算。尾窗收敛
  （`TranscriptTailHistory`）：协议单元不可拆分，最新完整单元单条超预算时
  降级保留最新轮、绝不静默输出空历史（是否可发送由上层预算门禁决定）。
  落盘前回填：`BackfillAssistantReasoning` 用引擎历史补齐 transcript 的
  reasoning 草稿，`MergeToolNarration` 把只进过视图的工具轮说明正文并入
  tool_call 事件（重启恢复的轨迹保留工具轮间的 LLM 输出与草稿）。
- 做：**工具可见行的 transcript 身份**。`EnsureToolCallTranscriptLocked` 返回
  框架真实 `call_id` 与冷投影会使用的 `message-<eventSeq>-<callIndex>`；
  `RecordToolTranscriptProjectionLocked` 返回结果行的 `message-<eventSeq>`。
  hook 桥分配的临时 ID 在 start 时领取一条尚待处理的 provider call，并把
  `临时 ID -> provider call` 关系保存在会话状态里；同名同参数并发调用也各自
  领取不同 call，complete 按该关系回收。参数匹配只作为无领取记录时的旧路径
  兜底，不能再让三条相同命令共享同一个可见行身份。
  实时视图必须使用这两个坐标，整份刷新才能按同一身份替换，而不是把同一工具
  调用画成 live/cold 两条 start。
- 做：**累积上下文起点与可选尺子的尾窗收敛**。`TaskExecutionState.ContextRetainedFrom`
  记录上一次压缩覆盖到的 transcript 绝对事件下标（0 = 尚未压缩），压缩判据与
  累积装配只从该起点往后看，跨回合由 `continuationTaskExecutionState` 继承
  （2026-09-28：**无条件**继承 `ContextVersion` / `ContextRetainedFrom` /
  `ContextCompactions`——它们是**会话**的上下文事实，而回合续接判据
  `IsContinuableStatus` 只该挡回合事实。回合收尾 `completed`、冷加载维护身份撤销
  后的 `idle` 都不再让压缩记录与保留窗口起点归零；否则下一轮装配会把已被折出的
  前缀重新计入，长会话稳定越线、每回合重新压一次，快照可见面的「上下文压缩」列表
  也会在下一轮凭空消失）；
  尾窗另提供 `TranscriptTailWindowBy`，允许调用方注入自己的 token 估算器，
  使裁剪预算与压缩判据/保留窗口共用同一把尺子（默认 `TranscriptTailWindow`
  仍按事件自带 `TokenCount` 记录值，供冷读装载使用）。
- 做：**会话级上下文维护身份**（`session_context_maintenance.go`）。会话没有
  在飞回合时（冷加载、刚清空）没有 `RequestID` 可压缩，`/compact` 过去只能
  登记到"下一条消息"。`BeginSessionContextMaintenanceLocked` 给这种会话开一个
  **带前缀的维护身份**（`SessionMaintenanceRequestPrefix`）并（在没有任务状态
  时）按会话自己的事实建一份上下文状态：`RequestID` 与真实回合 ID 不可能混淆，
  状态标记为 `StatusIdle`（前端状态面本就把"没有任务"渲染成 `idle`），不写
  `ChatState.Running`、不设快照 `RequestID`、不建任务注册表条目；压缩结束后
  `EndSessionContextMaintenanceLocked` 撤销身份，**保留**这次压缩产生的
  `ContextVersion`/`ContextCompactions`/checkpoint（它们是会话的上下文事实，
  不是回合事实）。已有上下文状态（冷恢复的 projection）时复用，不新建不覆盖；
  已有在飞回合时拒绝发放身份（不抢占真实身份）。
- 不做：会话持久化跨域事务、chat 流式编排、context 装配。
- 做：**上下文 draft 与纪元表**（`context_draft_actor.go`、
  `context_epochs.go`）。draft actor 的 `Seq` 由 transcript 同源分配器给出；
  `RecordUserWireContentLocked` 把已发出 user 字节登记到 actor，回合收尾在
  `TurnCompletionApplication.Persist` 前等待 durable ack。提交失败保留
  `uncommitted`，会话不进入“已确认”状态。
- 做：`MemoryUpdate` / `ToolsUpdate` / `ToolCatalog` 的会话级 append-only
  存储面。memory 与 tools 共用 epoch seq 分配器；memory fold 校验 Digest，
  tool catalog 只有显式变化才 bump epoch。两类表随 `SessionRecord.Execution`
  原子落盘并在冷加载原样恢复。
- 做：L1 命中量的前端投影（`ContextCacheViewFor`）。它只报告本地前缀复用：
  hit/miss/rebuilt、复用事件、累计/最近复用字符、最近失效格和 `prefix_key`
  摘要；不冒充 provider `cached_tokens`。
- 做：**跨会话 task 台账**（`ledger.go`）。工作表格是**跨会话台账**，会话只是
  条目的产生地：全局读面（`Ledger.Snapshot`）合并实时注册表（归当前视图会话）
  与各会话 scope 分区（归分区键），按跨会话身份去重（幂等键优先、否则行 ID）
  并给每条标归属会话；写面按归属会话路由（`AddFor`/`SetStatusFor`/… 当前会话
  写注册表，后台会话写自身分区，不污染当前注册表）；会话切换整表换血并把旧
  注册表落回自己的分区；会话级默认批次（`SetBatch`）只对当前会话下发注册表。
  清单项就是分区里 `kind=todo` 的 task 行，因此清单面与 task 分区同构（行顺序
  即清单顺序）。
- 不做（台账域）：不判"这条 task 该不该建"（工具/装配面），不持有注册表实现
  （宿主经 `LedgerHost` 注入，注册表本体在 `backend/tool/task`），不落盘
  （持久化归会话存储域）。

## 关键文件

| 文件 | 职责 |
|---|---|
| `ports.go` | `Deps` + `PromptPort`（执行域）+ `LedgerHost`（台账域宿主面）+ `TaskPersistencePort` 编译期断言。 |
| `ledger.go` | `Ledger` + `NewLedger`：task 台账域（跨会话合并读面、会话 scope 分区写面、会话级批次、清单面）。 |
| `coordinator.go` | `Coordinator` + task/plan 子状态 + ReAct 预算 + 恢复装载。 |
| `task_execution.go` | `TaskExecutionState`/`NodeCheckpoint` 与证据/摘要。 |
| `task_service.go` | `TaskService` 终态判定/打点工具 + Plan 投影读取。 |
| `task_context_state.go` | transcript/checkpoint/result-ref/token 审计协调器。 |
| `session_context_maintenance.go` | 会话级上下文维护身份（冷加载/刚清空会话的显式压缩入口）+ `StatusIdle`。 |
| `token_counter.go` | 校准 token 计数器与上下文预算。`CountFixed` 的工具信封口径（M2/P2）：信封预留常数（`limits.tool_token_overhead`）+ name + description + wire schema 实测估算（`Tool.SchemaTokens`，生产者在工具目录折叠处序列化）；`SchemaTokens==0`（fake/stub/旧生产者）逐字回退旧常数口径——保守缺省，不是第二份判据。 |
| `context_l1.go` | L1 派生快照、命中统计、连续水位增量复用。 |
| `context_draft_actor.go` | 会话级 draft actor 的持久化适配与 ack。 |
| `context_epochs.go` | memory/tools append-only 纪元表、fold、catalog 冻结、哨兵。 |
| `plan_transcript.go` | Plan 投影 helper 与 transcript 协议单元收敛。 |

## 架构图

```mermaid
flowchart TB
    subgraph COORD["task_context.Coordinator（嵌入内核锁）"]
        STATE["TaskExecutionState<br/>功能打点快照 + 终态判定"]
        SVC["TaskService<br/>Plan 打卡 + 终态工具"]
        CTXSTATE["task_context_state<br/>transcript / checkpoint / result-ref / token 审计"]
        BUDGET["ReAct 预算 + plan 栈 / 重规划状态"]
    end

    TC["CalibratedTokenCounter<br/>自持 mu"] --> COORD
    PORTS["注入端口<br/>PromptPort · Limits · 错误呈现 · 队列引用"] --> COORD

    COORD -->|满足| SRP["session_runtime.TaskPersistencePort"]
    COORD -->|满足| CRP["context_runtime.TaskPort"]
    COORD -->|满足| PLP["prompt_layer 的 TaskContextView"]

    COORD --> SNAP["权威 Snapshot（经 state.Core）"]
```

轮次边界口径（压缩窗口）：`TranscriptTailWindowBy` 的保留窗口边界必须落在**真实用户提问**上，
而"什么算真实用户提问"只有一处定义——`isUserQuestionEvent`（role=user、非 `WireMaterial`、
非激活技能正文、逻辑归属不是 system、kind 是用户输入；空 kind = 旧数据，回退 role 判定），
`opensRound`（压缩边界的前推参照）与会话维护目标（`sessionMaintenanceObjective`，取"最后一条
真实用户输入"）共用它。这两处口径分叉过一次，代价很大：轮内的内部材料行（role=user +
`wire_material`，provider role 映射为 system）在提问**之后**，被当成新的轮次起点，于是边界停在
材料行上，这一轮的提问（在材料行之前）被折进压缩区间——保留窗口里只剩"续写"，模型从此不知道
用户要什么（用户现象："压缩之后目标丢了"、"界限的判断包含了用户下一轮的提问"）。

## 数据流图

```mermaid
flowchart LR
    SUB["一次提交"] --> BEGIN["BeginTask"]
    BEGIN --> SKILL["ActivateTaskSkillsLocked"]
    BEGIN --> TR["AppendTranscriptEventLocked<br/>append-only，seq 单调"]
    MODEL["模型输出 / 工具调用 / Plan 事件"] --> OBS["ObserveTool · PlanEvent · ModelOutput"]
    OBS --> TR
    OBS --> CKPT["BuildTaskCheckpointLocked<br/>有界 checkpoint"]
    TR --> TAIL["TranscriptTailHistory<br/>协议单元不可拆分，绝不静默空历史"]
    CKPT --> PROJ["TaskProjectionLocked"]
    TAIL --> PROJ
    PROJ --> TERM["VerifyAndApply<br/>终态门禁 + Plan 节点覆盖校验"]
    TERM --> SNAP["权威 Task 状态"]
```

## 时序图：终态门禁

```mermaid
sequenceDiagram
    autonumber
    participant M as 模型
    participant S as TaskService
    participant P as Plan 投影
    participant ST as 权威 Task 状态

    M->>S: task_complete（终态工具）
    S->>S: VerifyAndApply
    S->>P: 读取已加载 Plan 的节点覆盖情况
    alt 存在未覆盖节点
        S-->>M: 拒绝完成（nodesNotCovered）
    else 全部节点已打卡
        S->>ST: applyCompleteLocked
        S-->>M: 终态成立
    end
```

## 依赖方向

依赖 `state.Core` + 注入端口（prompt 栈、limits、错误呈现、队列引用）；跨层
`PromptLayer` 与执行预算类型分别来自 `contract/dto` 与 `backend/limit/loop`，
**不依赖 `application/prompt`**；
满足 `session_runtime.TaskPersistencePort` 与 context 域 `TaskPort`（编译期
断言见 `ports.go` 与根包 compat）。

台账域（`ledger.go`）只依赖 `contract/dto`、`backend/tool/task` 的包级纯函数与
自动 ID 分配器（`NextAutoID`/`ObserveAutoID`/`TaskToTodoItem`/`TodoToTaskStatus`/
`ValidTodoStatus`），以及注入的 `LedgerHost`。**不 import
`backend/engine/assemble`**（依赖倒置：装配点把注册表注入进来，域不反向依赖
组合根），`LedgerHost` 由 `*task.TaskRegistry` 结构满足（编译期钉子在
`ledger.go` 末尾），因此没有适配层。

## 并发/安全语义

transcript 读面（2026-12-15 分配优化）：`TranscriptFor` 返回外层切片与 `ToolCalls`
独立深拷贝，且把所有 `ToolCalls` 合并进一块限 cap 的独立数组（逐段 full-slice，
调用方 append 不会越界覆盖邻段）；只读判定用 `TranscriptLenFor` /
`TranscriptSeqAtFor`，避免为读长度/锚点 Seq 复制整份 transcript；草稿快照增量
落盘用 `TranscriptAfterSeqFor(left)` 只复制 `Seq > left` 的尾部事件。调用方不得
假设 `TranscriptFor` 返回值可与内部共享底层数组或可就地修改。

`Coordinator` 嵌入内核锁；Locked 方法要求持有 `Core.Mu`。`TaskService` 只
持有内核（锁 + 只读 Snapshot）与任务状态，不接触其它域；
`CalibratedTokenCounter` 自持 `mu`。

`Ledger` 自持两把锁：`mu` 保护会话 scope 分区 + 当前任务会话（分区读写与
换血都在锁内一次完成），`batchesMu` 保护会话级批次。台账域只在**自己的锁内**
调用宿主（注册表自带 actor 串行），不反向取调用方的锁。

## 扩展与 Review

新增终态工具注册进 `TaskService.terminals`；替换 token 估算实现
`RequestTokenCounter`。Review 重点：锁内不得调用外部端口、transcript 追加
seq 单调、checkpoint 有界、终态判定依赖收敛的 Plan 投影。

台账域 Review 重点：判据是否只存在于 `Ledger`（组合根只留薄转发，不得出现
第二份分区/身份/批次判据）；分区行 ID 是否取**进程级**分配器（各会话各自从 1
数会让跨会话台账同号去重丢行）；后台会话写是否只落自己的分区；会话切换后目标
会话分区是否已清理（否则读到陈旧分片）；"未装配宿主"的读/写语义是否仍是
nil / 显式错误。

## 消息编辑窗口读面（2026-10-25）

`RetainedWindowFirstEventSeqFor` 把 `ContextRetainedFrom` 的数组下标换算成保留
窗口首个 transcript 事件 Seq；整个 transcript 都已压缩时返回 `ok=false`。
`LatestTranscriptSeqFor` 返回当前会话事件流最大 Seq，供 Application 生成消息编辑
CAS 令牌。两者只读任务运行时状态，不改变压缩或回合生命周期。

## 测试

```text
go test ./kernel/task -count=1
go test -race ./kernel/context/draft ./kernel/task -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### budget_last_resort_test.go

- `func TestTranscriptTailKeepsNewestUnitWhenItExceedsBudget(t *testing.T)` — TestTranscriptTailKeepsNewestUnitWhenItExceedsBudget：协议单元不可拆分，
- `func TestTranscriptTailDropsOlderUnitsButKeepsNewestWithinBudget(t *testing.T)` — TestTranscriptTailDropsOlderUnitsButKeepsNewestWithinBudget：最新单元能

### coordinator.go

- `func newSessionTaskRuntime(sessionID string) *sessionTaskRuntime`
- `func NewCoordinator(deps Deps) *Coordinator` — NewCoordinator 构造任务域协调器。
- `func (c *Coordinator) activeSessionIDLocked() string` — activeSessionIDLocked 返回当前活跃会话。G5 锁拆分过渡期统一走注入的
- `func (c *Coordinator) sessionStateLocked(sessionID string) *sessionTaskRuntime` — sessionStateLocked 返回指定会话的运行时状态（按需创建）。调用方持有
- `func (c *Coordinator) activeSessionLocked() *sessionTaskRuntime` — activeSessionLocked 返回活跃会话的运行时状态。调用方持有 Core.ViewMu。
- `func (c *Coordinator) sessionForRequestLocked(requestID string) *sessionTaskRuntime` — sessionForRequestLocked 按 requestID 反查会话状态（未绑定 → nil）。
- `func (c *Coordinator) bindRequestLocked(requestID, sessionID string)` — bindRequestLocked 登记 requestID → sessionID（BeginTask 时；调用方持有
- `func (c *Coordinator) unbindRequestLocked(requestID string)` — unbindRequestLocked 移除 requestID → sessionID（任务结束时；调用方持有
- `func (c *Coordinator) semanticProgressLocked(requestID string) (uint64, bool)` — semanticProgressLocked 返回指定请求的语义进展计数（TaskService epoch）；
- `func (c *Coordinator) ActiveSkillIDs() []string` — ActiveSkillIDs 返回活跃会话当前任务的激活 skill ID 列表（锁内快照）。
- `func (c *Coordinator) _ActiveSkillIDs() []string`
- `func (c *Coordinator) ActiveSkillIDsFor(sessionID string) []string` — ActiveSkillIDsFor 返回指定会话当前任务的激活 skill ID 列表（G1：后台
- `func (c *Coordinator) _ActiveSkillIDsFor(sessionID string) []string`
- `func (c *Coordinator) activeSkillIDsLocked(sessionID string) []string` — activeSkillIDsLocked 是 ActiveSkillIDs/ActiveSkillIDsFor 的锁内实现。
- `func (c *Coordinator) GoalSkillActive() bool` — GoalSkillActive 返回 goal skill 可见性投影（lock-free 原子值）。
- `func (c *Coordinator) _GoalSkillActive() bool`
- `func (c *Coordinator) GoalSkillActiveFor(sessionID string) bool`
- `func (c *Coordinator) _GoalSkillActiveFor(sessionID string) bool`
- `func (c *Coordinator) goalSkillActiveForLocked(sessionID string) bool` — goalSkillActiveForLocked 是 GoalSkillActiveFor/syncGoalSkillActiveLocked
- `func (c *Coordinator) CurrentTaskExecution() *TaskExecutionState` — CurrentTaskExecution 返回活跃会话当前任务执行状态（调用方持有 Core.ViewMu
- `func (c *Coordinator) _CurrentTaskExecution() *TaskExecutionState`
- `func (c *Coordinator) CurrentTaskExecutionFor(sessionID string) *TaskExecutionState`
- `func (c *Coordinator) _CurrentTaskExecutionFor(sessionID string) *TaskExecutionState`
- `func (c *Coordinator) ActivePlanID() string`
- `func (c *Coordinator) _ActivePlanID() string`
- `func (c *Coordinator) ActivePlanIDFor(sessionID string) string`
- `func (c *Coordinator) _ActivePlanIDFor(sessionID string) string`
- `func (c *Coordinator) PlanSequence() uint64`
- `func (c *Coordinator) _PlanSequence() uint64`
- `func (c *Coordinator) PlanSequenceFor(sessionID string) uint64`
- `func (c *Coordinator) _PlanSequenceFor(sessionID string) uint64`
- `func (c *Coordinator) PlanStack() []model.SessionPlanFrame`
- `func (c *Coordinator) _PlanStack() []model.SessionPlanFrame`
- `func (c *Coordinator) ClearActivePlanLocked()`
- `func (c *Coordinator) _ClearActivePlanLocked()`
- `func (c *Coordinator) ResetPlanStateLocked()`
- `func (c *Coordinator) _ResetPlanStateLocked()`
- `func (c *Coordinator) SetPlanStateLocked(stack []model.SessionPlanFrame, activeID string)` — SetPlanStateLocked 装载活跃会话 plan 帧栈与激活帧（测试/恢复路径；调用
- `func (c *Coordinator) _SetPlanStateLocked(stack []model.SessionPlanFrame, activeID string)`
- `func (c *Coordinator) SetResultRefByCallIDLocked(callID, ref string)` — SetResultRefByCallIDLocked 登记活跃会话 callID → resultRef（测试/恢复
- `func (c *Coordinator) _SetResultRefByCallIDLocked(callID, ref string)`
- `func (c *Coordinator) ReplanInFlight(interactionID string) bool`
- `func (c *Coordinator) _ReplanInFlight(interactionID string) bool`
- `func (c *Coordinator) MarkReplanInFlight(interactionID string)` — MarkReplanInFlight 登记活跃会话重规划交互。
- `func (c *Coordinator) _MarkReplanInFlight(interactionID string)`
- `func (c *Coordinator) DeleteReplanInFlight(interactionID string)`
- `func (c *Coordinator) _DeleteReplanInFlight(interactionID string)`
- `func (c *Coordinator) StartReActBudgetLocked(requestID string, budget loop.Budget)` — StartReActBudgetLocked 启动活跃会话请求级执行预算（调用方持有 Core.ViewMu）。
- `func (c *Coordinator) _StartReActBudgetLocked(requestID string, budget loop.Budget)`
- `func (c *Coordinator) StartReActBudgetForLocked(sessionID, requestID string, budget loop.Budget)` — StartReActBudgetForLocked 启动指定会话请求级执行预算（调用方持有
- `func (c *Coordinator) _StartReActBudgetForLocked(sessionID, requestID string, budget loop.Budget)`
- `func (c *Coordinator) SetReActBudgetExhaustedLocked(requestID, reason string)` — SetReActBudgetExhaustedLocked 直接置位预算终止原因（测试模拟预算耗尽；
- `func (c *Coordinator) _SetReActBudgetExhaustedLocked(requestID, reason string)`
- `func (c *Coordinator) ClearReActBudget(requestID string)` — ClearReActBudget 清除请求级预算（自行加锁）。
- `func (c *Coordinator) _ClearReActBudget(requestID string)`
- `func (c *Coordinator) RecordReActToolCall(ctx context.Context)` — RecordReActToolCall 累计一次工具调用（自行加锁）。ctx 携带会话 ID 时
- `func (c *Coordinator) _RecordReActToolCall(ctx context.Context)`
- `func (c *Coordinator) pendingAsyncForContext(ctx context.Context) int` — pendingAsyncForContext 返回该 ctx 所属会话此刻还在跑的后台命令数。
- `func (c *Coordinator) AllowNextReActIteration(ctx context.Context, turn int) bool` — AllowNextReActIteration 判定是否允许下一轮模型迭代（自行加锁）。ctx
- `func (c *Coordinator) _AllowNextReActIteration(ctx context.Context, turn int) bool`
- `func (c *Coordinator) ReActBudgetError(requestID string) error` — ReActBudgetError 返回预算终止错误（自行加锁；无终止原因 → nil）。
- `func (c *Coordinator) _ReActBudgetError(requestID string) error`
- `func (c *Coordinator) runtimeForContextLocked(ctx context.Context) *sessionTaskRuntime` — runtimeForContextLocked 按 ctx 中的会话 ID 返回会话运行时（未注入 → 活跃
- `func (c *Coordinator) RecordContextControlFailure(requestID string, err error)` — RecordContextControlFailure 把 hook 失败转移给 runChat（自行加锁）。
- `func (c *Coordinator) _RecordContextControlFailure(requestID string, err error)`
- `func (c *Coordinator) TakeContextControlFailure(requestID string) error` — TakeContextControlFailure 取走当前请求的 context 控制失败（自行加锁）。
- `func (c *Coordinator) _TakeContextControlFailure(requestID string) error`
- `func (c *Coordinator) currentTaskService() *TaskService` — currentTaskService 返回活跃会话当前任务的 TaskService（自行加 RLock，
- `func (c *Coordinator) currentTaskServiceLocked() *TaskService` — currentTaskServiceLocked 返回活跃会话当前任务的 TaskService；要求调用方
- `func (c *Coordinator) currentTaskServiceForLocked(sessionID string) *TaskService` — currentTaskServiceForLocked 返回指定会话当前任务的 TaskService；要求
- `func (c *Coordinator) taskServiceForRequestLocked(requestID string) *TaskService` — taskServiceForRequestLocked 按 requestID 返回任务的 TaskService（未绑定
- `func (c *Coordinator) RestoreSessionTaskLocked(restored RestoredTaskState)` — RestoreSessionTaskLocked 装载活跃会话恢复的任务/plan 状态（调用方持有
- `func (c *Coordinator) _RestoreSessionTaskLocked(restored RestoredTaskState)`
- `func (c *Coordinator) RestoreSessionTaskLockedFor(sessionID string, restored RestoredTaskState)`
- `func (c *Coordinator) _RestoreSessionTaskLockedFor(sessionID string, restored RestoredTaskState)`
- `func (c *Coordinator) ResetForNewSessionLocked()` — ResetForNewSessionLocked 清空活跃会话任务/plan 状态（BeginNewSession /
- `func (c *Coordinator) _ResetForNewSessionLocked()`

### coordinator_async_budget_test.go

- `func TestQuietAsyncPollingIsNotCountedAsNoProgress(t *testing.T)` — D1 的红→绿对照：一条**安静**的长命令（还在跑，但没有新输出）被反复取回时，
- `func TestNoAsyncReaderFallsBackToPlainNoProgressBudget(t *testing.T)` — 未注入在途读面（能力关闭 / 测试桩）时，判据必须退回原行为——不得因为

### ctx.go

- `func WithSessionID(ctx context.Context, sessionID string) context.Context` — WithSessionID 返回携带会话 ID 的上下文（幂等覆盖）。
- `func SessionIDFromContext(ctx context.Context) string` — SessionIDFromContext 返回 ctx 中的会话 ID；未注入时返回 ""。

### ledger.go

- `func NewLedger(host LedgerHost) *Ledger` — NewLedger 构造台账域。宿主是提供实时注册表读写面的实现（生产装配点是
- `func (l *Ledger) Snapshot() []dto.TaskRecord` — Snapshot 返回**项目/全局** task 表只读快照（worktable 投影数据源）：
- `func (l *Ledger) snapshotAll() []dto.TaskRecord` — snapshotAll 合并实时注册表与所有会话分区（跨会话身份去重：有幂等键
- `func LedgerIdentity(record dto.TaskRecord) string` — LedgerIdentity 是跨会话台账的去重身份：幂等键优先（注册表按 Key 去重，
- `func (l *Ledger) SnapshotFor(sessionID string) []dto.TaskRecord` — SnapshotFor 返回指定会话的 task 注册表快照（会话级读面：持久化落盘
- `func (l *Ledger) Add(spec dto.TaskSpec) (dto.TaskRecord, bool, error)` — Add 主动登记 task（幂等：Key 命中返回既有记录，不重复建条目）。
- `func (l *Ledger) AddFor(sessionID string, spec dto.TaskSpec) (dto.TaskRecord, bool, error)` — AddFor 按归属会话登记 task：当前任务会话写实时注册表，后台会话写自身
- `func (l *Ledger) addPartition(sessionID string, spec dto.TaskSpec) (dto.TaskRecord, bool, error)` — addPartition 把 task 写入指定会话的 scope 分区（幂等：Key 命中返回既有记录）。
- `func partitionOccupied(records []dto.TaskRecord, id string) bool` — partitionOccupied 判断分区里是否已有同 ID 行（分区行键同样是 ID）。
- `func (l *Ledger) ResolveByKey(key string) (dto.TaskRecord, bool, error)` — ResolveByKey 按幂等键查 task（B6 子代理装配：查重命中 → 绑定既有 id）。
- `func (l *Ledger) ResolveByKeyFor(sessionID, key string) (dto.TaskRecord, bool, error)` — ResolveByKeyFor 按归属会话查 task。
- `func (l *Ledger) SetStatus(id string, status dto.TaskStatus, evidence string) (dto.TaskRecord, error)` — SetStatus 更新 task 状态（生命周期打点）。
- `func (l *Ledger) SetStatusFor(sessionID, id string, status dto.TaskStatus, evidence string) (dto.TaskRecord, error)` — SetStatusFor 按归属会话更新 task 状态。
- `func (l *Ledger) AttachParticipant(id, participant string) (dto.TaskRecord, error)` — AttachParticipant 记录参与节点（并行执行证明）。
- `func (l *Ledger) AppendTrace(id string, point dto.TaskTracePoint) (dto.TaskRecord, error)` — AppendTrace 追加任务生命周期 trace 点。
- `func (l *Ledger) SwitchSession(sessionID string, records []dto.TaskRecord)` — SwitchSession 会话切换：保存旧会话注册表快照到其 scope 分区，装载
- `func (l *Ledger) SetBatch(sessionID, batchID string)` — SetBatch 设置会话级默认批次（application startChat 按会话调用；后台会话
- `func (l *Ledger) BatchFor(sessionID string) string` — BatchFor 返回指定会话的默认批次（Add 盖章辅助；空 = 未启动）。
- `func (l *Ledger) Changed() <-chan dto.TaskRecord` — Changed 返回 task.changed 输出 channel（CSP：变更即投递）。
- `func (l *Ledger) TodoSnapshot() []dto.TodoItem` — TodoSnapshot 返回当前清单只读拷贝（application 快照投影数据源；主代理
- `func (l *Ledger) SetTodoStatus(index int, status dto.TodoItemStatus) error` — SetTodoStatus 设置指定待办项的三态（GUI 工作表格人工状态更新入口；
- `func (l *Ledger) TodoSnapshotFor(sessionID string) []dto.TodoItem` — TodoSnapshotFor 按归属会话读清单（工具族按调用会话取数）。
- `func (l *Ledger) ReplaceTodoFor(sessionID string, items []dto.TodoItem) error` — ReplaceTodoFor 按归属会话整体替换清单（todo_init）。
- `func (l *Ledger) AppendTodoFor(sessionID string, item dto.TodoItem, limit int) error` — AppendTodoFor 按归属会话追加清单项（todo_add；上限与注册表同一口径）。
- `func (l *Ledger) SetTodoStatusFor(sessionID string, index int, status task.TaskStatus) (dto.TaskRecord, error)` — SetTodoStatusFor 按归属会话设置清单项三态（todo_done）。
- `func todoItemsFromRecords(records []dto.TaskRecord) []dto.TodoItem` — todoItemsFromRecords 还原分区里的清单（按行顺序 = 清单顺序）。
- `func todoRecordsIn(records []dto.TaskRecord) []dto.TaskRecord` — todoRecordsIn 返回分区里的清单行（保持顺序）。
- `func todoRecordPositions(records []dto.TaskRecord) []int` — todoRecordPositions 返回清单行在分区里的下标（顺序即清单顺序）。
- `func partitionWithoutTodo(records []dto.TaskRecord) []dto.TaskRecord` — partitionWithoutTodo 去掉分区里的清单行（整体替换清单用；任务行原样保留）。
- `func todoRecordFromItem(item dto.TodoItem) dto.TaskRecord` — todoRecordFromItem 由清单项构造 kind=todo 的分区行：形状与注册表建的行同构

### ledger_test.go

- `func newFakeLedgerHost() *fakeLedgerHost`
- `func (h *fakeLedgerHost) Snapshot() []dto.TaskRecord`
- `func (h *fakeLedgerHost) Add(spec dto.TaskSpec) (dto.TaskRecord, bool, error)`
- `func (h *fakeLedgerHost) ResolveByKey(key string) (dto.TaskRecord, bool, error)`
- `func (h *fakeLedgerHost) SetStatus(id string, status dto.TaskStatus, _ string) (dto.TaskRecord, error)`
- `func (h *fakeLedgerHost) AttachParticipant(id, participant string) (dto.TaskRecord, error)`
- `func (h *fakeLedgerHost) AppendTrace(id string, point dto.TaskTracePoint) (dto.TaskRecord, error)`
- `func (h *fakeLedgerHost) ReplaceAll(records []dto.TaskRecord) error`
- `func (h *fakeLedgerHost) SetDefaultBatch(batchID string) error`
- `func (h *fakeLedgerHost) TaskChanged() <-chan dto.TaskRecord`
- `func (h *fakeLedgerHost) TodoSnapshot() []dto.TaskRecord`
- `func (h *fakeLedgerHost) ReplaceTodo(items []dto.TodoItem) error`
- `func (h *fakeLedgerHost) AppendTodo(item dto.TodoItem, limit int) error`
- `func (h *fakeLedgerHost) SetTodoStatusByIndex(index int, status dto.TaskStatus) (dto.TaskRecord, error)`
- `func todoItemsToSlice(records []dto.TaskRecord) []dto.TodoItem`
- `func TestLedgerIdentityPrefersKeyOverRowID(t *testing.T)`
- `func TestLedgerSnapshotMergesRegistryAndPartitions(t *testing.T)` — 全局读面是跨会话台账：实时注册表（归当前会话）+ 各会话分区（归分区键）
- `func TestLedgerSnapshotDeduplicatesByKeyAcrossSources(t *testing.T)` — 跨会话去重身份：实时注册表优先；同一幂等键在两处出现只留一行。
- `func TestLedgerAddForRoutesToOwningSession(t *testing.T)` — 写面按归属会话路由：当前/空会话写实时注册表，后台会话写自身 scope 分区
- `func TestLedgerSetStatusForRoutesAndCountsRetries(t *testing.T)` — 状态写面：当前会话走注册表，后台会话改分区本体并记重试数；查不到给显式错误。
- `func TestLedgerSwitchSessionMovesRegistryIntoPartition(t *testing.T)` — 会话切换：旧会话实时注册表落进自己的分区，目标会话分区被装载并清理。
- `func TestLedgerBatchIsSessionScoped(t *testing.T)` — 会话级批次：只记会话归属；只有当前会话才下发注册表默认批次（L3 写隔离）。
- `func TestLedgerTodoPartitionOrderLimitAndThreeStates(t *testing.T)` — 清单面：分区清单按行顺序读回；整体替换保留任务行；上限与三态判据各有显式错误。
- `func TestLedgerWithoutHostReportsUnavailable(t *testing.T)` — 未装配宿主（零值 Ledger / nil 句柄）语义与迁移前一致：读面 nil、写面显式错误，
- `func TestLedgerChangedPassesThroughHostChannel(t *testing.T)` — Changed 是注册表变更通道的透传（CSP：变更即投递）。

### plan_projection.go

- `func (c *Coordinator) PlanProjectionFor(sessionID string, fromStack func() *model.PlanState) *model.PlanState` — PlanProjectionFor 返回指定**后台**会话的 plan 显示投影的只读深拷贝
- `func (c *Coordinator) DropPlanProjection(sessionID string)` — DropPlanProjection 释放指定后台会话的 plan 投影缓存（unload/删除路径）。
- `func (c *Coordinator) SeedPlanProjection(sessionID string, plan *model.PlanState)` — SeedPlanProjection 把会话 plan 基线写入投影缓存（plan_load/resume/
- `func (c *Coordinator) EnsurePlanProjection(sessionID string, plan *model.PlanState)` — EnsurePlanProjection 仅在投影缺失时写入基线（迁移期测试/直设 Snapshot
- `func (c *Coordinator) CheckPlanNodeProjection(sessionID, nodeID, output string) (bool, bool)` — CheckPlanNodeProjection 把指定会话投影中的节点打点为 completed（task_
- `func (c *Coordinator) CompletePlanProjection(sessionID string)` — CompletePlanProjection 把指定会话投影整体标记为 completed（task_complete
- `func (c *Coordinator) PlanProjectionCopy(sessionID string) *model.PlanState` — PlanProjectionCopy 返回指定会话 plan 投影的只读深拷贝（无基线则 nil）。
- `func (c *Coordinator) ApplyPlanNodeProjection(sessionID string, event dto.PlanNodeEvent) PlanNodeApplyResult` — ApplyPlanNodeProjection 在 planMu 下把 plan 节点事件应用到指定后台会话的
- `func findPlanNode(nodes []model.PlanNode, nodeID string) *model.PlanNode`
- `func planKindForDisplay(kind string) string`

### plan_transcript.go

- `func PlanNodeStatus(word string) (model.NodeStatus, bool)` — PlanNodeStatus 把框架/事件里的节点状态词折成我们的节点状态；第二个返回值报告
- `func ActivePlanProjection(plan *model.PlanState, activePlanID string, planSequence uint64) *model.ActivePlanProjection` — ActivePlanProjection 返回 Plan 的只读投影（Completed/Failed/Pending 节点
- `func ActivePlanFrame(stack []model.SessionPlanFrame, activeID string) *model.SessionPlanFrame` — ActivePlanFrame 返回 plan 栈中的激活帧（未找到 → nil）。
- `func ActivePlanFromStack(stack []model.SessionPlanFrame, activeID string) *model.PlanState` — ActivePlanFromStack 返回激活帧的 Plan 深拷贝（未找到 → nil）。
- `func TranscriptTailWindow(events []model.TranscriptEvent, tokenBudget, maxUnits int) ([]contract.EngineMessage, int)` — TranscriptTailHistory 把 transcript 尾部事件按协议单元收敛为 provider
- `func recordedUnitTokens(events []model.TranscriptEvent) int` — recordedUnitTokens 是 TranscriptTailWindow 的历史口径：单元内事件自带
- `func TranscriptTailWindowBy( events []model.TranscriptEvent, tokenBudget, maxUnits int, unitTokens func([]model.TranscriptEvent) int, ) ([]contract.EngineMessage, int)` — TranscriptTailWindowBy 与 TranscriptTailWindow 同语义，但按注入的单元
- `func TranscriptEventMessages(events []model.TranscriptEvent) []contract.EngineMessage` — TranscriptEventMessages 把一组 transcript 事件映射为 provider 消息（与装配
- `func TranscriptTailHistoryBy( events []model.TranscriptEvent, tokenBudget, maxUnits int, unitTokens func([]model.TranscriptEvent) int, ) []contract.EngineMessage` — TranscriptTailHistoryBy 是 TranscriptTailWindowBy 的窗口消息视图。
- `func TranscriptTailHistory(events []model.TranscriptEvent, tokenBudget, maxUnits int) []contract.EngineMessage` — TranscriptTailHistory 是 TranscriptTailWindow 的窗口消息视图（多数调用方
- `func (r TranscriptEventRange) Empty() bool` — Empty 报告该区间没有任何可记录的边界。
- `func TranscriptPrefixRange(events []model.TranscriptEvent, end int) TranscriptEventRange` — TranscriptPrefixRange 记录 events[:end] 的区间边界：事件序号取首/末事件的
- `func RetainedFromForCompactions(events []model.TranscriptEvent, compactions []model.ContextCompaction) int` — RetainedFromForCompactions 从压缩记录的**区间事实**推出保留窗口起点
- `func transcriptEventMessage(event model.TranscriptEvent) contract.EngineMessage`
- `func providerContentForEvent(event model.TranscriptEvent) string` — providerContentForEvent 返回事件在 provider wire 上的真实正文：ProviderContent
- `func providerRoleForTranscriptEvent(event model.TranscriptEvent) string` — providerRoleForTranscriptEvent 把 transcript 事实映射为 provider 可见 role：
- `func (unit transcriptProtocolUnit) opensRound() bool` — opensRound 报告该单元是否以**真实用户提问**开头（轮次起点）。
- `func isUserQuestionEvent(event model.TranscriptEvent) bool` — isUserQuestionEvent 判定一条 transcript 事件是否为**真实用户提问**（轮次起点）。
- `func transcriptProtocolUnitList(events []model.TranscriptEvent) []transcriptProtocolUnit` — transcriptProtocolUnitList 划分协议单元并记录每段在 events 中的起始下标
- `func transcriptProtocolUnits(events []model.TranscriptEvent) [][]model.TranscriptEvent` — transcriptProtocolUnits 只要单元内容（不关心边界）的视图。
- `func isActiveSkillEvent(event model.TranscriptEvent) bool` — isActiveSkillEvent 判定事件是否为激活技能正文 internal 轮次（ActiveSkillMarker
- `func transcriptUserUnit(events []model.TranscriptEvent, start int) ([]model.TranscriptEvent, int)`
- `func transcriptToolUnit(events []model.TranscriptEvent, start int) ([]model.TranscriptEvent, int, bool)`

### plan_transcript_recovery_test.go

- `func interruptedTurnEvents(withSuffixText, atTail bool) []model.TranscriptEvent` — interruptedTurn 构造"残缺工具链"回合：assistant 请求 t1/t2，只记录了 t1
- `func TestTranscriptProtocolUnitsKeepsSuffixTextOfInterruptedChain(t *testing.T)` — TestTranscriptProtocolUnitsKeepsSuffixTextOfInterruptedChain：残缺工具链
- `func TestTranscriptProtocolUnitsKeepsTailInterruptedChainAsOpenUnit(t *testing.T)` — TestTranscriptProtocolUnitsKeepsTailInterruptedChainAsOpenUnit：以残缺工具

### plan_transcript_test.go

- `func TestTranscriptProtocolUnitsKeepsActiveSkillAsOwnUnit(t *testing.T)` — TestTranscriptProtocolUnitsKeepsActiveSkillAsOwnUnit：激活技能 internal 事件
- `func TestTranscriptTailHistoryEmitsActiveSkillTurn(t *testing.T)` — TestTranscriptTailHistoryEmitsActiveSkillTurn：装配输出在真实轮次之前包含
- `func TestTranscriptTailHistorySkipsSkillWhenDroppedFromBudget(t *testing.T)` — TestTranscriptTailHistorySkipsSkillWhenDroppedFromBudget：压缩窗口/预算不足

### plan_transcript_window_test.go

- `func windowEvents(units, unitTokens int) []model.TranscriptEvent` — windowEvents 构造 units 个已定稿轮次（user+assistant），每轮 unitTokens 个
- `func itoa(value int) string`
- `func TestTranscriptTailWindowReportsRetainedBoundary(t *testing.T)` — TestTranscriptTailWindowReportsRetainedBoundary：窗口边界 = 保留段首个事件
- `func TestTranscriptTailWindowByUsesInjectedEstimator(t *testing.T)` — TestTranscriptTailWindowByUsesInjectedEstimator：选窗必须按注入的估算器
- `func TestTranscriptTailWindowRecordsUnitCapBoundary(t *testing.T)` — TestTranscriptTailWindowRecordsUnitCapBoundary：单元上限比 token 预算更紧时
- `func TestTranscriptTailWindowDegradesToNewestUnit(t *testing.T)` — TestTranscriptTailWindowDegradesToNewestUnit：单个最新单元自身超预算时仍保留
- `func TestTranscriptTailWindowKeepsRoundStartAtBoundary(t *testing.T)` — TestTranscriptTailWindowKeepsRoundStartAtBoundary：保留窗口的边界必须落在
- `func TestTranscriptTailWindowKeepsRoundStartAcrossMaterialInjection(t *testing.T)` — TestTranscriptTailWindowKeepsRoundStartAcrossMaterialInjection：轮内的**内部
- `func TestIsUserQuestionEventMatchesMaintenanceObjective(t *testing.T)` — TestIsUserQuestionEventMatchesMaintenanceObjective：轮次起点判据与"最后一条
- `func TestTranscriptPrefixRangeRecordsMessageNumbers(t *testing.T)` — TestTranscriptPrefixRangeRecordsMessageNumbers：压缩区间记录消息号与事件

### provider_content_test.go

- `func providerContentCoordinator() *Coordinator`
- `func presentToolErrorForTest(toolName string, err error) string` — presentToolErrorForTest 复刻生产呈现形状（模块/方法/摘要/下一步），只用于
- `func oversizedWarningForTest(name, resultRef string) string`
- `func TestProviderContentOnToolError(t *testing.T)` — TestProviderContentOnToolError 钉住失败工具的两侧正文：Content 是分类呈现
- `func TestProviderContentOnOversizedToolResult(t *testing.T)` — TestProviderContentOnOversizedToolResult 钉住超限结果的两侧引用：视图呈现带
- `func TestProviderContentAbsentOnSuccessfulToolResult(t *testing.T)` — TestProviderContentAbsentOnSuccessfulToolResult 钉住常规路径不分叉：成功的
- `func transcriptToolEvent(t *testing.T, coordinator *Coordinator, sessionID string) model.TranscriptEvent`

### provider_role_audit_test.go

- `func TestProviderRoleAuditOnlyUserInputIsUser(t *testing.T)` — TestProviderRoleAuditOnlyUserInputIsUser 钉住 provider role 口径（设计
- `func TestProviderRoleAuditInternalMaterialIsNotUserOwned(t *testing.T)` — TestProviderRoleAuditInternalMaterialIsNotUserOwned：internal 材料即使 provider

### role_fields_test.go

- `func TestTranscriptRoleFieldsDefaults(t *testing.T)` — TestTranscriptRoleFieldsDefaults 钉住 R4 生产者默认：user 行开启新 round，

### session_context_maintenance.go

- `func SessionMaintenanceRequestID(sessionID string) string` — SessionMaintenanceRequestID 返回会话的维护身份（同会话可重复使用；压缩
- `func (c *Coordinator) BeginSessionContextMaintenanceLocked(sessionID string) string` — BeginSessionContextMaintenanceLocked 为指定会话打开（或复用）会话级上下文
- `func (c *Coordinator) EndSessionContextMaintenanceLocked(sessionID, requestID string)` — EndSessionContextMaintenanceLocked 撤销会话级上下文维护身份：把维护期间
- `func sessionMaintenanceObjective(transcript []model.TranscriptEvent) string` — sessionMaintenanceObjective 取会话 transcript 里最后一条真实用户输入作为
- `func truncateRunes(value string, limit int) string` — truncateRunes 按字符数有界截断（不切断多字节字符），带显式省略标记。

### task_context_state.go

- `func (c *Coordinator) ActivateTaskSkillsLocked(state *TaskExecutionState, layers []dto.PromptLayer)` — ActivateTaskSkillsLocked 把请求级 skill 层投影进任务状态（调用方持有
- `func (c *Coordinator) _ActivateTaskSkillsLocked(state *TaskExecutionState, layers []dto.PromptLayer)`
- `func (c *Coordinator) ensureActiveSkillEventsLocked(st *sessionTaskRuntime, layers []dto.PromptLayer, logged map[string]struct{})` — ensureActiveSkillEventsLocked 只追加本任务尚未落盘的技能正文事件（logged 里
- `func (c *Coordinator) SyncGoalSkillActiveLocked()` — SyncGoalSkillActiveLocked 把任务级 skill 集投影到 lock-free 可见性值
- `func (c *Coordinator) _SyncGoalSkillActiveLocked()`
- `func (c *Coordinator) syncGoalSkillActiveLocked()`
- `func (c *Coordinator) AppendTranscriptEventLocked(event model.TranscriptEvent) model.TranscriptEvent` — AppendTranscriptEventLocked 追加一条 append-only transcript 事件（seq 自增；
- `func (c *Coordinator) _AppendTranscriptEventLocked(event model.TranscriptEvent) model.TranscriptEvent`
- `func (c *Coordinator) AppendTranscriptEventForLocked(sessionID string, event model.TranscriptEvent) model.TranscriptEvent` — AppendTranscriptEventForLocked 追加一条指定会话的 transcript 事件（调用
- `func (c *Coordinator) RoleRoundFor(sessionID string) uint64` — RoleRoundFor 返回指定会话当前的群聊轮次（user 行开启新 round；未开轮 = 0）。
- `func (c *Coordinator) RetainedWindowFirstEventSeqFor(sessionID string) (uint64, bool)` — RetainedWindowFirstEventSeqFor 返回当前上下文保留窗口的首个事件序号。
- `func (c *Coordinator) LatestTranscriptSeqFor(sessionID string) uint64` — LatestTranscriptSeqFor 返回指定会话 transcript 的最新事件序号（空为 0）。
- `func (c *Coordinator) SeedTranscriptSeqFor(sessionID string, seq uint64)` — SeedTranscriptSeqFor 把指定会话的内存 transcript 序号基线抬到既有事件
- `func (c *Coordinator) _AppendTranscriptEventForLocked(sessionID string, event model.TranscriptEvent) model.TranscriptEvent`
- `func (c *Coordinator) ImportEngineHistoryAsTranscriptLocked(history []contract.EngineMessage)` — ImportEngineHistoryAsTranscriptLocked 把引擎既有历史导入活跃会话
- `func (c *Coordinator) _ImportEngineHistoryAsTranscriptLocked(history []contract.EngineMessage)`
- `func (c *Coordinator) importEngineHistoryLocked(st *sessionTaskRuntime, history []contract.EngineMessage)`
- `func (c *Coordinator) applyTranscriptRoleFieldsLocked(st *sessionTaskRuntime, event *model.TranscriptEvent)` — applyTranscriptRoleFieldsLocked 给消息行盖群聊角色归属与排序键（R4）：
- `func (c *Coordinator) appendTranscriptEventLocked(st *sessionTaskRuntime, event model.TranscriptEvent) model.TranscriptEvent`
- `func classifyTranscriptEventKind(event model.TranscriptEvent) string` — classifyTranscriptEventKind 返回事件的显式类别；调用方已标注 Kind 时原样保留，
- `func (c *Coordinator) CountTranscriptEvent(event model.TranscriptEvent) int` — CountTranscriptEvent 估算一条 transcript 事件的 token 数。
- `func (c *Coordinator) _CountTranscriptEvent(event model.TranscriptEvent) int`
- `func (c *Coordinator) RecordLLMComplete(ctx context.Context, info session.LLMInfo)` — RecordLLMComplete 记录一次 LLM 完成（真实 usage 校准 + assistant 事件；
- `func (c *Coordinator) _RecordLLMComplete(ctx context.Context, info session.LLMInfo)`
- `func (c *Coordinator) BackfillAssistantReasoning(sessionID string, history []contract.EngineMessage) int` — BackfillAssistantReasoning 在聊天回合结束后，用引擎历史中的 assistant
- `func (c *Coordinator) _BackfillAssistantReasoning(sessionID string, history []contract.EngineMessage) int`
- `func findReasoningCandidate(candidates []reasoningCandidate, event *model.TranscriptEvent) *reasoningCandidate`
- `func removeReasoningCandidate(candidates []reasoningCandidate, target *reasoningCandidate) []reasoningCandidate`
- `func normalizeReasoningContent(content string) string`
- `func (c *Coordinator) AttributeToolNarrationLocked(sessionID string, call model.TranscriptToolCall, streamed string) bool` — AttributeToolNarrationLocked 把迭代说明正文归位到**产生它的那一次迭代**的
- `func (c *Coordinator) _AttributeToolNarration(sessionID string, call model.TranscriptToolCall, streamed string) bool`
- `func (c *Coordinator) matchingPendingCallIDLocked(st *sessionTaskRuntime, call model.TranscriptToolCall) string` — matchingPendingCallIDLocked 返回本轮宣告里与该工具调用匹配的**框架真实调用
- `func emptyToolCallEventIndex(events []model.TranscriptEvent, callID string) int` — emptyToolCallEventIndex 返回承载指定工具调用、且正文为空的 assistant 事件
- `func iterationNarrationDelta(events []model.TranscriptEvent, target int, streamed string) (string, bool)` — iterationNarrationDelta 返回本次迭代新增的说明正文：streamed 去掉"本轮在
- `func (c *Coordinator) EnsureToolCallTranscriptLocked(sessionID, name, fallbackID, arguments string) ToolCallProjection` — EnsureToolCallTranscriptLocked 保证工具调用宣告已入指定会话 transcript
- `func (c *Coordinator) _EnsureToolCallTranscriptLocked(sessionID, name, fallbackID, arguments string) ToolCallProjection`
- `func providerCallClaimedLocked(st *sessionTaskRuntime, callID string) bool`
- `func (c *Coordinator) RecordToolTranscriptLocked(sessionID, name, fallbackID, arguments, result string, toolErr error) (string, string)` — RecordToolTranscriptLocked 记录指定会话工具结果事件（错误呈现/超限引用；
- `func (c *Coordinator) RecordToolTranscriptProjectionLocked(sessionID, name, fallbackID, arguments, result string, toolErr error) ToolResultProjection` — RecordToolTranscriptProjectionLocked 与 RecordToolTranscriptLocked 同义，但把
- `func (c *Coordinator) _RecordToolTranscriptProjectionLocked(sessionID, name, fallbackID, arguments, result string, toolErr error) ToolResultProjection`
- `func frameworkToolErrorContent(err error) string` — frameworkToolErrorContent 返回框架在 wire 上为**失败工具**发出的正文：
- `func defaultToolResultLimit() int` — defaultToolResultLimit 返回工具结果字符预算（seelex.yaml limits 段
- `func DefaultToolResultLimit() int` — DefaultToolResultLimit 返回工具结果字符预算（导出面；根包兼容包装用）。
- `func (c *Coordinator) StoreToolResultLocked(name, content string) model.StoredToolResult` — StoreToolResultLocked 把超限工具结果以引用形式存储（活跃会话；内容 +
- `func (c *Coordinator) _StoreToolResultLocked(name, content string) model.StoredToolResult`
- `func (c *Coordinator) StoreToolResultForLocked(sessionID, name, content string) model.StoredToolResult` — StoreToolResultForLocked 把超限工具结果以引用形式存储到指定会话。
- `func (c *Coordinator) _StoreToolResultForLocked(sessionID, name, content string) model.StoredToolResult`
- `func (c *Coordinator) storeToolResultLocked(st *sessionTaskRuntime, name, content string) model.StoredToolResult`
- `func (c *Coordinator) EnsureFinalAssistantTranscript(requestID, content string)` — EnsureFinalAssistantTranscript 在请求结束时补一条可见 assistant 终态事件
- `func (c *Coordinator) _EnsureFinalAssistantTranscript(requestID, content string)`
- `func (c *Coordinator) sessionStateForTaskLocked(state *TaskExecutionState) *sessionTaskRuntime` — sessionStateForTaskLocked 返回任务状态所属会话的运行时（调用方持有
- `func (c *Coordinator) TaskProjectionLocked(sessionID string) *model.TaskContextProjection` — TaskProjectionLocked 构建指定会话任务的权威投影（会话归档用；调用方持有
- `func (c *Coordinator) _TaskProjectionLocked(sessionID string) *model.TaskContextProjection`
- `func (c *Coordinator) BuildTaskCheckpointLocked(state *TaskExecutionState) model.TaskCheckpoint` — BuildTaskCheckpointLocked 构建任务 checkpoint（调用方持有 Core.ViewMu）。
- `func (c *Coordinator) _BuildTaskCheckpointLocked(state *TaskExecutionState) model.TaskCheckpoint`
- `func (c *Coordinator) buildTaskCheckpointLocked(st *sessionTaskRuntime, state *TaskExecutionState) model.TaskCheckpoint`
- `func extendEventRange(existing, current model.EventRange) model.EventRange`
- `func boundedFailure(value string) string`
- `func eventRangeForTask(events []model.TranscriptEvent, taskID string) model.EventRange`
- `func AppendUniqueStrings(values []string, incoming ...string) []string` — AppendUniqueStrings 追加去重后的非空字符串。
- `func (c *Coordinator) ActivePlanProjectionLocked() *model.ActivePlanProjection` — ActivePlanProjectionLocked 返回活跃会话当前激活 Plan 的只读投影（调用方
- `func (c *Coordinator) _ActivePlanProjectionLocked() *model.ActivePlanProjection`
- `func (c *Coordinator) restoreTaskProjectionLocked(st *sessionTaskRuntime, restored RestoredTaskState, sessionID string)`
- `func (c *Coordinator) resolveObjectiveRefLocked(st *sessionTaskRuntime, objectiveRef string) string`
- `func (c *Coordinator) RecordContextCompactionLocked(requestID string, compaction model.ContextCompaction) bool` — RecordContextCompactionLocked 记录一次上下文压缩（运行中任务，或回合已收尾
- `func (c *Coordinator) _RecordContextCompactionLocked(requestID string, compaction model.ContextCompaction) bool`
- `func (c *Coordinator) LastContextCompactionFor(sessionID string) (model.ContextCompaction, bool)` — LastContextCompactionFor 返回某会话任务执行面里**最后一次**上下文压缩记录的副本。
- `func (c *Coordinator) SetTaskStateLocked(requestID string, status model.TurnStatus, summary string)` — SetTaskStateLocked 把任务可见状态写入快照（调用方持有 Core.ViewMu；requestID
- `func (c *Coordinator) _SetTaskStateLocked(requestID string, status model.TurnStatus, summary string)`
- `func (c *Coordinator) isActiveSessionLocked(sessionID string) bool` — isActiveSessionLocked 判定会话是否为共享快照归属会话（调用方持有
- `func (c *Coordinator) InterruptTaskLocked(requestID, summary string)` — InterruptTaskLocked 把任务置为中断（快照 + 内部状态；调用方持有 Core.ViewMu）。
- `func (c *Coordinator) _InterruptTaskLocked(requestID, summary string)`
- `func (c *Coordinator) FailTaskLocked(requestID, summary string)` — FailTaskLocked 把任务置为失败（快照 + 内部状态；调用方持有 Core.ViewMu）。
- `func (c *Coordinator) _FailTaskLocked(requestID, summary string)`
- `func (c *Coordinator) ResumeTaskLocked(requestID, summary string)` — ResumeTaskLocked 恢复被压缩/中断的任务（快照 + 内部状态 + epoch 推进；
- `func (c *Coordinator) _ResumeTaskLocked(requestID, summary string)`
- `func (c *Coordinator) RememberCheckpointLocked(checkpoint model.TaskCheckpoint)` — RememberCheckpointLocked 按 version 替换或追加活跃会话 checkpoint（调用
- `func (c *Coordinator) _RememberCheckpointLocked(checkpoint model.TaskCheckpoint)`
- `func (c *Coordinator) BeginTask(requestID, objective, effort string, previous *TaskExecutionState, checkpoint model.TaskCheckpoint) *TaskExecutionState` — BeginTask 为活跃会话当前请求创建任务执行状态与 TaskService（调用方持有
- `func (c *Coordinator) _BeginTask(requestID, objective, effort string, previous *TaskExecutionState, checkpoint model.TaskCheckpoint) *TaskExecutionState`
- `func (c *Coordinator) BeginTaskFor(sessionID, requestID, objective, effort string, previous *TaskExecutionState, checkpoint model.TaskCheckpoint) *TaskExecutionState` — BeginTaskFor 为指定会话当前请求创建任务执行状态与 TaskService（调用方
- `func (c *Coordinator) _BeginTaskFor(sessionID, requestID, objective, effort string, previous *TaskExecutionState, checkpoint model.TaskCheckpoint) *TaskExecutionState`
- `func (c *Coordinator) ContinuationSummary(requestID string) string` — ContinuationSummary 返回活跃会话当前任务的恢复摘要（requestID 不匹配 →
- `func (c *Coordinator) _ContinuationSummary(requestID string) string`
- `func (c *Coordinator) ContinuationSummaryFor(sessionID, requestID string) string` — ContinuationSummaryFor 返回指定会话当前任务的恢复摘要（requestID 不匹配
- `func (c *Coordinator) _ContinuationSummaryFor(sessionID, requestID string) string`
- `func (c *Coordinator) Transcript() []model.TranscriptEvent` — Transcript 返回活跃会话 append-only 事件。
- `func (c *Coordinator) _Transcript() []model.TranscriptEvent`
- `func (c *Coordinator) TranscriptFor(sessionID string) []model.TranscriptEvent` — TranscriptFor 返回指定会话 transcript 事件的独立深拷贝（外层切片与
- `func cloneTranscriptEvents(events []model.TranscriptEvent) []model.TranscriptEvent` — cloneTranscriptEvents 复制 transcript 切片及其可变 ToolCalls 子切片，保证
- `func (c *Coordinator) TranscriptAfterSeqFor(sessionID string, afterSeq uint64) []model.TranscriptEvent` — TranscriptAfterSeqFor 返回指定会话 transcript 中 Seq > afterSeq 的事件独立
- `func cloneTranscriptEventsFiltered(events []model.TranscriptEvent, afterSeq uint64, filter bool) []model.TranscriptEvent`
- `func (c *Coordinator) TranscriptLenFor(sessionID string) int` — TranscriptLenFor 返回指定会话 transcript 事件数量（只读判定，不复制）。
- `func (c *Coordinator) TranscriptSeqAtFor(sessionID string, index int) (uint64, bool)` — TranscriptSeqAtFor 返回指定会话 transcript 指定下标事件的 Seq；越界返回
- `func (c *Coordinator) _TranscriptFor(sessionID string) []model.TranscriptEvent`
- `func (c *Coordinator) StampAssistantRouteFor(sessionID, requestID, configRole, configModel, configProvider string) int` — StampAssistantRouteFor 把本轮请求的实际承接路由（config role / config model /
- `func (c *Coordinator) PendingToolResults() []model.StoredToolResult`
- `func (c *Coordinator) _PendingToolResults() []model.StoredToolResult`
- `func (c *Coordinator) PendingToolResultsFor(sessionID string) []model.StoredToolResult`
- `func (c *Coordinator) _PendingToolResultsFor(sessionID string) []model.StoredToolResult`
- `func (c *Coordinator) TaskCheckpoints() []model.TaskCheckpoint`
- `func (c *Coordinator) _TaskCheckpoints() []model.TaskCheckpoint`
- `func (c *Coordinator) TaskCheckpointsFor(sessionID string) []model.TaskCheckpoint`
- `func (c *Coordinator) _TaskCheckpointsFor(sessionID string) []model.TaskCheckpoint`
- `func (c *Coordinator) ToolResultRefs() []model.ToolResultRef`
- `func (c *Coordinator) _ToolResultRefs() []model.ToolResultRef`
- `func (c *Coordinator) ToolResultRefsFor(sessionID string) []model.ToolResultRef`
- `func (c *Coordinator) _ToolResultRefsFor(sessionID string) []model.ToolResultRef`
- `func (c *Coordinator) ToolResultRefByCallID(callID string) string`
- `func (c *Coordinator) _ToolResultRefByCallID(callID string) string`
- `func (c *Coordinator) ToolResultRefByCallIDFor(sessionID, callID string) string`
- `func (c *Coordinator) _ToolResultRefByCallIDFor(sessionID, callID string) string`
- `func (c *Coordinator) HasToolResultRef(resultRef string) bool` — HasToolResultRef 报告活跃会话内存归档里是否存在该引用。
- `func (c *Coordinator) _HasToolResultRef(resultRef string) bool`
- `func (c *Coordinator) HasToolResultRefFor(sessionID, resultRef string) bool` — HasToolResultRefFor 是 HasToolResultRef 的指定会话版本。
- `func (c *Coordinator) _HasToolResultRefFor(sessionID, resultRef string) bool`
- `func (c *Coordinator) CurrentRequestIDFor(sessionID string) string`
- `func (c *Coordinator) _CurrentRequestIDFor(sessionID string) string`
- `func (c *Coordinator) TaskStateFor(sessionID string) *model.TaskState` — TaskStateFor 返回指定会话当前任务的可见状态（会话归档用；后台会话收尾
- `func (c *Coordinator) _TaskStateFor(sessionID string) *model.TaskState`
- `func (c *Coordinator) VisibleTaskStateFor(sessionID string) *model.TaskState` — VisibleTaskStateFor 返回指定会话当前任务的**可见**状态（镜像收口用）：
- `func (c *Coordinator) _VisibleTaskStateFor(sessionID string) *model.TaskState`
- `func (c *Coordinator) ResultRefsByCallID() map[string]string` — ResultRefsByCallID 返回活跃会话 callID → resultRef 全量拷贝（上下文拒绝
- `func (c *Coordinator) _ResultRefsByCallID() map[string]string`
- `func (c *Coordinator) ResultRefsByCallIDFor(sessionID string) map[string]string` — ResultRefsByCallIDFor 返回指定会话 callID → resultRef 全量拷贝。
- `func (c *Coordinator) _ResultRefsByCallIDFor(sessionID string) map[string]string`
- `func (c *Coordinator) PlanStackFor(sessionID string) []model.SessionPlanFrame` — PlanStackFor 返回指定会话 plan 帧栈。
- `func (c *Coordinator) _PlanStackFor(sessionID string) []model.SessionPlanFrame`
- `func (c *Coordinator) SessionIDForRequest(requestID string) string`
- `func (c *Coordinator) _SessionIDForRequest(requestID string) string`
- `func (c *Coordinator) ActivePlanProjectionLockedFor(sessionID string) *model.ActivePlanProjection` — ActivePlanProjectionLockedFor 返回指定会话激活 Plan 的只读投影（调用方
- `func (c *Coordinator) _ActivePlanProjectionLockedFor(sessionID string) *model.ActivePlanProjection`
- `func (c *Coordinator) SyncActivePlanFrameLocked(now time.Time)` — SyncActivePlanFrameLocked 把当前快照 Plan 收敛进活跃会话激活帧（调用方
- `func (c *Coordinator) _SyncActivePlanFrameLocked(now time.Time)`
- `func (c *Coordinator) SyncActivePlanFrameLockedFor(sessionID string, now time.Time)` — SyncActivePlanFrameLockedFor 把当前快照 Plan 收敛进指定会话激活帧（调用
- `func (c *Coordinator) _SyncActivePlanFrameLockedFor(sessionID string, now time.Time)`
- `func (c *Coordinator) syncActivePlanFrameLocked(st *sessionTaskRuntime, now time.Time)`
- `func (c *Coordinator) PushLoadedPlanLocked(arguments string, now time.Time)` — PushLoadedPlanLocked 把 plan_load 参数追加为活跃会话新的激活帧（调用方
- `func (c *Coordinator) _PushLoadedPlanLocked(arguments string, now time.Time)`
- `func (c *Coordinator) RemoveCommittedToolResultsLocked(committed []model.StoredToolResult)` — RemoveCommittedToolResultsLocked 清理活跃会话已随会话快照提交的待定工具
- `func (c *Coordinator) _RemoveCommittedToolResultsLocked(committed []model.StoredToolResult)`
- `func (c *Coordinator) RemoveCommittedToolResultsForLocked(sessionID string, committed []model.StoredToolResult)` — RemoveCommittedToolResultsForLocked 清理指定会话已随会话快照提交的待定
- `func (c *Coordinator) _RemoveCommittedToolResultsForLocked(sessionID string, committed []model.StoredToolResult)`
- `func (c *Coordinator) removeCommittedToolResultsLocked(st *sessionTaskRuntime, committed []model.StoredToolResult)`
- `func (c *Coordinator) UnloadSessionState(sessionID string)` — UnloadSessionState 释放指定会话的任务/plan 运行时状态（阶段 2 生命周期；
- `func (c *Coordinator) _UnloadSessionState(sessionID string)`
- `func (c *Coordinator) TokenCounterName() string` — TokenCounterName 返回当前 token 计数器标识。
- `func (c *Coordinator) _TokenCounterName() string`
- `func (c *Coordinator) CountRequestTokens(systemPrompt string, history []contract.EngineMessage, currentInput string, tools []model.Tool) int`
- `func (c *Coordinator) _CountRequestTokens(systemPrompt string, history []contract.EngineMessage, currentInput string, tools []model.Tool) int`
- `func (c *Coordinator) CountTextTokens(value string) int`
- `func (c *Coordinator) _CountTextTokens(value string) int`
- `func (c *Coordinator) VerifyAndApply(ctx context.Context, kind, argsJSON string) (string, error)`
- `func (c *Coordinator) _VerifyAndApply(ctx context.Context, kind, argsJSON string) (string, error)`
- `func (c *Coordinator) FinalizeTask(ctx context.Context, summary ChatEndSummary) error` — FinalizeTask 把自然停止转换为可审计完成/交接（OnChatEnd 入口；summary
- `func (c *Coordinator) _FinalizeTask(ctx context.Context, summary ChatEndSummary) error`
- `func (c *Coordinator) OnChatEnd(ctx context.Context, summary ChatEndSummary) (model.TaskState, error)` — OnChatEnd 把自然停止转换为可审计完成/交接，返回可见任务状态。
- `func (c *Coordinator) _OnChatEnd(ctx context.Context, summary ChatEndSummary) (model.TaskState, error)`
- `func (c *Coordinator) CurrentTaskResumeRecord() TaskResumeRecord` — CurrentTaskResumeRecord 返回活跃会话当前任务的终态恢复记录。
- `func (c *Coordinator) _CurrentTaskResumeRecord() TaskResumeRecord`
- `func (c *Coordinator) SetTaskProjectionFlushLocked(flush func(context.Context) error)`
- `func (c *Coordinator) _SetTaskProjectionFlushLocked(flush func(context.Context) error)`
- `func (c *Coordinator) ObserveTool(observation ToolObservation)` — ObserveTool 记录工具执行观测（调用方持有 Core.ViewMu；observation requestID
- `func (c *Coordinator) _ObserveTool(observation ToolObservation)`
- `func (c *Coordinator) ObservePlanEvent(event PlanEvent)` — ObservePlanEvent 记录 plan 事件投影观测（调用方持有 Core.ViewMu；活跃会话）。
- `func (c *Coordinator) _ObservePlanEvent(event PlanEvent)`
- `func (c *Coordinator) ObserveModelOutput(ctx context.Context, output ModelOutput) error`
- `func (c *Coordinator) _ObserveModelOutput(ctx context.Context, output ModelOutput) error`
- `func (c *Coordinator) taskServiceForContextLocked(ctx context.Context) *TaskService` — taskServiceForContextLocked 按 ctx 会话 ID 返回任务的 TaskService（未注入

### task_execution.go

- `func NewTaskExecutionState(requestID, objective, effort string) *TaskExecutionState` — NewTaskExecutionState 构造一个运行中任务状态。
- `func continuationTaskExecutionState(requestID, objective, effort string, previous *TaskExecutionState, checkpoint model.TaskCheckpoint) *TaskExecutionState`
- `func IsContinuableStatus(status model.TurnStatus) bool` — IsContinuableStatus 判定任务状态是否可被续接（排队输入/恢复路径）。
- `func cloneNodeCheckpoints(source map[string]*NodeCheckpoint) map[string]*NodeCheckpoint`
- `func (state *TaskExecutionState) RecordTool(name, result string, toolErr error)` — RecordTool 记录一次工具执行观测（tool 签名去重 + progressEpoch 推进）。
- `func taskToolOutcome(name, result string, toolErr error) string`
- `func (state *TaskExecutionState) Checkpoint(nodeKey, objective, status, output, failure string)` — Checkpoint 记录一个节点打点（节点终态/证据；推进 progressEpoch）。
- `func (state *TaskExecutionState) NodeCheckpoint(nodeKey string) *NodeCheckpoint` — NodeCheckpoint 返回指定节点的打点记录（未找到 → nil）。
- `func (state *TaskExecutionState) EvidenceText() string` — EvidenceText 返回节点打点的证据文本（replan 请求/恢复摘要用）。
- `func (state *TaskExecutionState) ContextSummary() string` — ContextSummary 返回任务的恢复摘要（objective/plan/checkpoint/evidence/
- `func checkpointSummary(checkpoint model.TaskCheckpoint) string`
- `func HasSubstantiveCheckpoint(checkpoint model.TaskCheckpoint) bool` — HasSubstantiveCheckpoint 区分可恢复任务事实与上下文过渡期的仅元数据标记。
- `func appendContextSummary(out *strings.Builder, limit int, value string) bool` — appendContextSummary 保持 checkpoint 在 provider 上下文预算内（只接收
- `func BoundedEvidence(value string) string` — BoundedEvidence 把证据文本截断到 limits.evidence_chars（默认 800）。
- `func ContainsString(values []string, want string) bool` — ContainsString 判断 values 是否包含 want。
- `func CloneTaskCheckpoint(checkpoint model.TaskCheckpoint) model.TaskCheckpoint` — CloneTaskCheckpoint 深拷贝 checkpoint 的 slice 字段。

### task_service.go

- `func (r *planProjectionReader) plan() *model.PlanState`
- `func (r *planProjectionReader) AllNodes() []string`
- `func (r *planProjectionReader) NodeStatus(nodeID string) model.NodeStatus`
- `func (r *planProjectionReader) PlanStatus() model.PlanStatus`
- `func (r *planProjectionReader) Converged() bool`
- `func (r *planProjectionReader) Plan() *model.PlanState`
- `func (r *planProjectionReader) Flush(ctx context.Context) error`
- `func newTaskService(sessionID string, tasks *Coordinator, taskState *TaskExecutionState, queueRefs func(string) []string) *TaskService` — newTaskService 构造当前任务的 TaskService。state 为 nil 时表示无活跃任务。
- `func (s *TaskService) SemanticProgress(requestID string) (uint64, bool)` — SemanticProgress 返回任务的语义进展计数（epoch）。
- `func (s *TaskService) ResumeRecord() TaskResumeRecord` — ResumeRecord 返回任务终态时保留的最小恢复记录。
- `func (s *TaskService) ObserveTool(observation ToolObservation)` — ObserveTool 记录一次工具执行观测（tool 签名去重 + progressEpoch 推进）。
- `func (s *TaskService) ObservePlanEvent(event PlanEvent)` — ObservePlanEvent 记录一次 plan 事件投影观测（节点终态 → checkpoint 打点）。
- `func (s *TaskService) ObserveModelOutput(ctx context.Context, output ModelOutput) error` — ObserveModelOutput 记录一次模型回复观测（自然终态判定输入）。
- `func (s *TaskService) OnChatEnd(ctx context.Context, summary ChatEndSummary) (model.TaskState, error)` — OnChatEnd 把自然停止转换为可审计的完成/交接。只消费事件投影与终态标记；
- `func (s *TaskService) taskStateResultLocked(requestID string, status model.TurnStatus, summary string) model.TaskState` — taskStateResultLocked 构造任务的可见状态结果。优先取共享快照中的 Task
- `func (s *TaskService) VerifyAndApply(ctx context.Context, kind, argsJSON string) (string, error)` — VerifyAndApply 是终态/打点工具的 Registry handler 入口：解析/校验入参 →
- `func (s *TaskService) applyCheckNodeLocked(ctx context.Context, input taskTerminal) (string, error)` — applyCheckNodeLocked 接受 task_check_node：把已加载任务结构中的单个节点
- `func (s *TaskService) applyCompleteLocked(ctx context.Context, input taskTerminal) (string, error)`
- `func (s *TaskService) applyFailedLocked(ctx context.Context, input taskTerminal) (string, error)`
- `func (s *TaskService) applyDecisionLocked(ctx context.Context, input taskTerminal) (string, error)`
- `func (s *TaskService) verifyCompletionLocked(terminal taskTerminal) error`
- `func (s *TaskService) completeAuthoritativePlanLocked() error`
- `func (s *TaskService) rememberResumeLocked(summary ChatEndSummary)` — rememberResumeLocked 在任务终态时保留最小恢复记录。
- `func (s *TaskService) setTaskStateLocked(requestID string, status model.TurnStatus, summary string)` — setTaskStateLocked 把任务可见状态写入快照。非活跃会话（后台并行执行）
- `func nodesNotCovered(projected, completed []string, projection PlanProjectionReader) []string`
- `func AppendPlanNodeEvent(node *model.PlanNode, event dto.PlanNodeEvent)` — AppendPlanNodeEvent 把一次节点事件追加到节点时间线（详情页数据源；上限
- `func RecalculatePlanProgress(plan *model.PlanState)` — RecalculatePlanProgress 重算计划整体进度（completed/skipped / total）。

### token_counter.go

- `func NewCalibratedTokenCounter() *CalibratedTokenCounter` — NewCalibratedTokenCounter 构造生产默认计数器。
- `func (c *CalibratedTokenCounter) Name() string` — Name 返回计数器标识。
- `func (c *CalibratedTokenCounter) CountText(value string) int` — CountText 估算文本 token 数。
- `func (c *CalibratedTokenCounter) CountMessage(message contract.EngineMessage) int` — CountMessage 估算单条消息 token 数。
- `func (c *CalibratedTokenCounter) CountRequest(systemPrompt string, history []contract.EngineMessage, currentInput string, tools []model.Tool) int` — CountRequest 估算一次完整请求的 token 数（system + history + input +
- `func (c *CalibratedTokenCounter) apply(base int) int` — apply 对基础估算施加修正因子（向上取整；0 保持 0）。
- `func (c *CalibratedTokenCounter) Observe(estimated, actual int)` — Observe 用一次 LLM 调用的真实 usage 校准因子（EMA；clamp 保守区间）。
- `func DefaultContextBudget() ContextBudget` — DefaultContextBudget 返回基于 seelexctx 默认窗口的预算。
- `func ContextBudgetFor(runtime any) ContextBudget` — ContextBudgetFor 返回给定 Runtime 的上下文预算（未实现 contextLimitProvider
- `func newContextBudget(window, outputReserve int) ContextBudget` — newContextBudget 由上下文窗口与输出预留推导压缩预算。所有比例都是**配置项**
- `func percentOf(value, percent, fallback int) int` — percentOf 取预算的百分比；配置缺失/非法（<=0 或 >100）时回退默认比例，

### token_counter_test.go

- `func (runtime runtimeWithContextLimits) ContextWindow() int`
- `func (runtime runtimeWithContextLimits) MaxOutputTokens() int`
- `func TestContextBudgetUsesRuntimeLimits(t *testing.T)`
- `func TestContextBudgetFallsBackForLegacyRuntime(t *testing.T)`
- `func TestContextBudgetRatiosComeFromLimits(t *testing.T)` — TestContextBudgetRatiosComeFromLimits：压缩预算比例是配置项（seelex.yaml
- `func TestCalibratedTokenCounter_InitialFactor(t *testing.T)`
- `func TestCalibratedTokenCounter_ObserveAdjustsFactor(t *testing.T)`
- `func TestCalibratedTokenCounter_ObserveClamps(t *testing.T)`
- `func TestCalibratedTokenCounter_ObserveIgnoresNonPositive(t *testing.T)`

### turn_status_record.go

- `func TurnStatusOfRecord(wire string) dto.TurnStatus` — TurnStatusOfRecord 把存档里的回合状态词读回枚举（导出：跨包读方与用例读同一处口径）。
