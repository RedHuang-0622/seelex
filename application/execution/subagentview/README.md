# subagentview

## 生态位

子代理投影面：详情（按弹窗分类：会话记录/第一视角阶段/上下文/功能打点/
事件时间线/工具活动/输出）、live 流透传、树/节点事件投影与有界工具事件
增量。

## 职责与非职责

- 做：`SubagentDetail`、`SubscribeSubagentLive`、`HandleSubagentToolEvent`、
  `FindPlanNodeByID`/`ClonePlanNode`/`SubagentChangedPayload`。
- `SubagentDetail`（2026-09-07 起）是弹窗分类实时数据面：除会话记录外还
  回填 Goal/SessionID/Assignee/Participants（SubAgentTree/工作台兜底，fork
  不在 Plan 快照也可展示）、Stages（第一视角历史，详情中途打开也能补全）、
  Trace（功能打点）、Timeline（阶段 + 打点推导的事件时间线）。GUI 打开
  详情后低频权威刷新 + live 事件即时刷新双通道，各 tab 独立更新。
- `SubagentDetail` 的工作行查找按**节点身份**命中任意 kind（subagent/task/todo），
  因此工作表格的 `task:<n>` 行也能打开详情并回填 Goal/状态/Assignee/Trace；
  没有会话的节点返回空 `conversation`（前端渲染"该节点暂无会话消息"），
  不再把"不是会话节点"表达成 `has no conversation` 错误（2026-11-14 现场）。
- 不做：fork/merge-back 执行（seelebridge 负责）。

## 依赖方向

依赖 `state.Core` + `contract.ChatEngine` Node 查询面（只读子代理 actor）+
`ViewPort`（bump）+ limits 只读读数。工具事件与上下文直接使用
`contract/dto`（`SubagentToolEvent` / `ContextSnapshot`），不再 import
`backend/multiagent/subagent` 或 seelectx snapshot。

BM-003 已完成：`Deps.Limits` 接收 `func() dto.ViewLimits`，Application 从生效
`limit.Limits` 的唯一 `ViewLimits()` 投影注入；本包到 `kernel/limit` 的边已删除。
Application 的 Core、Compat 与测试直接消费本包 Coordinator，不再经过
`application/execution` identity alias。

## 数据流图

```mermaid
flowchart LR
    subgraph SRC["数据来源"]
        ENGINE["contract.ChatEngine Node 查询面<br/>（锁外只读 actor）"]
        PLAN["权威 Plan 节点投影 + SubAgentTree"]
        LIVE["节点 live 事件（stage / tool / assistant）"]
    end

    DETAIL["SubagentDetail<br/>弹窗分类数据面"]
    TABS["会话记录 · 第一视角阶段 · 上下文<br/>功能打点 · 事件时间线 · 工具活动 · 输出"]
    BOUND["有界：plan_node_events / evidence_chars"]
    BUMP["锁内改权威投影并 bump"]
    PUB["锁外 Publish"]
    FE["GUI 详情弹窗（低频权威刷新 + live 即时刷新）"]

    ENGINE --> DETAIL
    PLAN --> DETAIL
    LIVE --> DETAIL
    DETAIL --> TABS
    DETAIL --> BOUND
    BOUND --> BUMP
    BUMP --> PUB
    PUB --> FE
```

## 时序图

```mermaid
sequenceDiagram
    autonumber
    participant G as GUI 详情弹窗
    participant SV as subagent_view
    participant E as ChatEngine Node 只读面
    participant P as Plan 投影

    G->>SV: SubagentDetail(nodeID)
    SV->>E: 锁外查询子代理 actor 会话与上下文
    SV->>P: 读取 Plan 节点与 SubAgentTree 兜底
    SV-->>G: 各 tab 首屏数据（会话/阶段/上下文/打点/时间线/工具/输出）
    loop 执行中
        SV->>G: SubagentLiveEvent（stage / tool / assistant 增量）
    end
    G->>SV: 低频权威刷新
    SV-->>G: 重新拉齐（补全中途打开也能看到的阶段）
```

## 并发/安全语义

锁内只改权威 Plan 节点投影并 bump；引擎 Node 查询在锁外（只读 actor，
安全）。工具事件与节点时间线有界（`plan_node_events`/`evidence_chars`）。

## 扩展与 Review

新增子代理数据面放本包。Review 重点：不触碰子代理执行锁、事件有界、投影
深拷贝不共享引擎数据。

## 测试

```text
go test ./application/execution/subagentview -count=1
```

根包 `subagent_detail_test.go`/`subagent_tree_test.go` 覆盖集成；本包
`adapt_test.go` 覆盖会话/上下文适配与时间线/状态映射兜底。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### adapt_test.go

- `func testCoordinator() *Coordinator`
- `func TestAdaptSubagentConversation(t *testing.T)` — TestAdaptSubagentConversation 验证会话记录适配：截断（evidence_chars）、
- `func TestAdaptSubagentContext(t *testing.T)` — TestAdaptSubagentContext 验证上下文快照适配：截断、条目上限、空快照 → nil。
- `func TestNodeStatusMappingFallbacks(t *testing.T)` — TestNodeStatusMappingFallbacks 验证树状态/任务状态 → 详情状态映射。
- `func TestFindSubagentTreeNodeNested(t *testing.T)` — TestFindSubagentTreeNodeNested 验证递归查找子代理树节点。
- `func strPtr(value string) *string`

### coordinator.go

- `func NewCoordinator(deps Deps) *Coordinator` — NewCoordinator 构造 subagentview 协调器。
- `func (c *Coordinator) HandleSubagentToolEvent(e dto.SubagentToolEvent)` — HandleSubagentToolEvent 把 Runtime 工具分发投影进有界权威 Plan 节点快照
- `func (c *Coordinator) HandleSubagentToolEventFor(ownerSessionID string, e dto.SubagentToolEvent)` — HandleSubagentToolEventFor 是带归属的那条入口（生产路径）。
- `func (c *Coordinator) CloseToolRecordUnit(ownerSessionID, nodeID string)` — CloseToolRecordUnit 是**节点收口**：把它这一轮的读数一次性提交给主会话累计
- `func (c *Coordinator) upsertSubagentToolEvent(node *model.PlanNode, e model.SubagentToolEvent)`
- `func (c *Coordinator) truncateSubagentEvidence(value string) string`
- `func FindPlanNodeByID(nodes []model.PlanNode, nodeID string) *model.PlanNode` — FindPlanNodeByID 递归查找 Plan 节点（含子节点）。
- `func ClonePlanNode(node model.PlanNode) model.PlanNode` — ClonePlanNode 深拷贝单个 Plan 节点（事件投影发布用）。
- `func SubagentChangedPayload(plan *model.PlanState, planID, runID string, node model.PlanNode) model.SubagentEvent` — SubagentChangedPayload 组装子代理变更事件负载。
- `func (c *Coordinator) SubagentDetail(nodeID string) (*model.SubagentDetail, error)` — SubagentDetail 返回节点子代理详情（截断会话 + 上下文快照 + 功能打点 +
  后台作业行分支见 `async_job_detail.go`）；**role 来自子代理树节点那一格**（唯一来源，缺陷 D9）
- `func nodeStatusFromSubagentStatus(status dto.SubAgentNodeStatus) model.NodeStatus` — nodeStatusFromSubagentStatus 把子代理树状态映射为详情状态；**中断不折成失败**（interrupted 单列一格，缺陷 D8）。
- `func nodeStatusFromTaskStatus(status string) model.NodeStatus` — nodeStatusFromTaskStatus 把任务注册表状态映射为详情状态（未知 → NodeUnknown；interrupted 同树状态那一格，不折成 failed）。
- `func findSubagentTreeNode(nodes []dto.SubAgentTreeNode, nodeID string) *dto.SubAgentTreeNode` — findSubagentTreeNode 在子代理树投影中递归查找节点。
- `func (c *Coordinator) nodeWorktreeInfo(nodeID string) *model.SubagentWorktreeInfo`
- `func (c *Coordinator) adaptSubagentContext(snap *dto.ContextSnapshot) *model.SubagentContext`
- `func isRunningSubagentStatus(status model.NodeStatus) bool`
- `func (c *Coordinator) adaptSubagentConversation(messages []contract.EngineMessage) []model.Message`

### record_attribution_test.go

- `func (probe *readingProbe) record(ownerSessionID string, event dto.SubagentToolEvent)`
- `func newProbedCoordinator(t *testing.T, probe *readingProbe) *Coordinator`
- `func TestSubagentReadingUsesOwnerFromExecutionContext(t *testing.T)`
- `func TestSubagentReadingHappensBeforePlanProjectionEarlyReturn(t *testing.T)`
- `func TestSubagentReadingCompatEntryCarriesNoOwner(t *testing.T)`
- `func TestSubagentCommitEntersByOwnerAndNode(t *testing.T)`

### tool_call_status_word_test.go

- `func TestSubagentConversationSpeaksTheToolCallCellWords(t *testing.T)` — TestSubagentConversationSpeaksTheToolCallCellWords 钉住"工具调用视图词"这一格的取值面：
