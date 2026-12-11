# Work Table（工作表格）模块

## 定位

工作表格是右侧工作台的统一只读视图：把 plan 节点、todolist 项（kind=todo）、
主动 task 条目（task_add）与 fork 子代理四种异构执行状态归一为同一张多维
表格（阶段/任务/描述/状态/Assignee/Dependency/附件），并按**批次分片**：
一批 = 一次 chat 请求创建的全部条目（BatchID = requestID，如
`chat-<nano>`）。展示层为 Excel 化多维表格：`<table class="excel-grid">`
固定表头（类型/任务/描述/状态/Assignee/会话/依赖/附件/打点/操作），**批次维度
是表头内的筛选行**（类 Excel 切换工作表：整行占满表头宽度、与表格同宽同源，
「全部」页签居首、各批次页签展示标签与各类计数；横向滚动源只此一条），
表内按权威类型（kind：plan/task/todo/subagent）与
会话维度（全部会话/仅本会话）chips 过滤，另有「实发」开关只看真正进模型
上下文的那一层。任务打点（trace）带进同一数据面。右栏为「入口按钮 + 未读
角标」，点开按钮弹出完整多维表格弹窗
（工作台窄，详情在弹窗内看全）；未读 = 新增或状态/retry 变化的条目
（`workTableSignatures`/`countUnread`，纯 UI 态，打开详情后清零）。节点
详情弹窗只有**三块数据面**（会话记录 / 上下文 / 功能打点），保留并复用。

主要调用方：`gui/frontend/dist/app.js`（渲染入口）、`gui/frontend/dist/plan-dsl.js`（详情弹窗）、`kernel/worktable`（行投影纯函数）与 `application/execution/table`（装配与事件数据源）。

### 作用域（粒度）

工作表格的内容是**项目/全局**粒度，不是会话粒度：它是一条**跨会话台账**，
会话只是条目的**产生地**。切走/新建会话都不应让先前会话的条目从表里消失
（用户看的是"这个项目在办什么"，不是"这个会话在办什么"）。实现上：

- 全局读面 `RuntimePort.TaskSnapshot()` 合并实时注册表（当前会话）与各
  会话 scope 分区，按跨会话身份（幂等键优先、否则行 ID）去重后投影成表；
  `kernel/worktable.BuildWorkTable` / `board.changed` / 会话快照里的
  `runtime.work_table` 都取自它。
- **会话筛选轴**（全局口径不牺牲可判定性）：每条行带**归属会话** `session_id`
  ——实时注册表的记录=当前会话，切换保存的分区记录=分区键；GUI 表格因此既
  能"默认全部会话"看项目全貌，也能一键切「仅本会话」收窄到当前会话（行内另有
  「会话」列直接可读）。筛选后类型计数、批次页签与分页都按同一 scope 重算
  （只列该会话里有行的批次页签）。
- **实发轴**（台账 ≠ 实发块）：台账是全局全量档案（含终态历史与其它会话的
  行），而**真正送进模型上下文**的是渲染会话请求尾部的打点块——只含该会话
  未终态的行（`workTableTraceBlockFor`：会话作用域 + 仅未终态）。GUI 把这条
  差异显式化：行上带 `data-work-dispatched` 与「实发」徽标，工具栏另有「实发」
  开关（`state.sentOnly`）只看这些行；计数、类型计数、批次页签与分页按同一
  scope 重算。判据是纯前端的 `isDispatchedRow`（`row.session_id == 当前视图
  会话 && 状态非终态`，终态集合 completed/failed/done），对齐后端打点块规则，
  不改数据契约、不加字段。
- 会话级读面 `RuntimePort.TaskSnapshotFor(sessionID)` 仍按会话取数，只服务
  两件事：**落盘**（`SessionRecord.Tasks` 是会话自己的条目）与**请求尾部
  打点块**（注入本会话上下文的活动任务，见下）。它刻意**不**给记录标
  `session_id`——归属由容器 `SessionRecord` 表达，落盘不必把会话号写进每条
  记录。
- 行 ID 仍是 `plan:<node_id>` / `subagent:<id>` / `todo:<n>` / `task:<n>`；其中
  自动号（`todo:<n>` / `task:<n>`）由 task 注册表（`backend/tool/task/task.go`）的**进程级**分配器给出，
  进程内唯一（同 ID 在台账里是同一行，注册表也以 ID 为行键）；去重身份不能
  只按 ID——同一 plan 节点/子代理/待办文本在实时注册表、会话分区、磁盘记录
  里是多来源，靠幂等键认同。
- 已知问题（未修）：`todo:<n>` 的号不是待办清单索引，而三态回写按 ID 里的
  数字当索引（`application/execution/work_item.go:83` 的 `parseWorkItemID` →
  `SetTodoStatus(index)`），见
  `docs/devlog/2026-09-19-worktable-global-scope.md` §7.5。

## 职责与非职责

职责：

- `kernel/worktable/projection.go`（纯函数 owner）把 `PlanState` + task 注册表 +
  后台作业登记表 + `SubAgentTree` 投影为扁平 `WorkItem` 行，并派生批次分片头
  `WorkTableBatches`（CQRS 读模型，纯函数、有界；`BuildWorkTable` 在
  `kernel/worktable/projection.go:41`，`BuildWorkTableBatches` 在 `:139`）。
- 后端**不再**发布统一 `worktable.changed`。表格增量按领域拆成
  `board.changed`（`board=subagent` 携树、`board=teamwork`）与 `task.changed`
  （单行增量），由 `application/execution/board/boardset` 的四个领域 Board actor
  产出（`application/execution/board/boardset/set.go:45`）。
- 前端 `gui/frontend/dist/work-table.js` 渲染表格、筛选、展开与行内交互；
  以 `<table class="excel-grid">` 渲染（固定表头、行 keyed reconciliation、
  表头吸顶），批次维度是**表头内的批次筛选行**（`activeBatch` 纯 UI 态；
  不再是表格底部那条独立灰挡板——底部条的宽度绑在卡片内宽、与表格自身的
  横向滚动不同源，横向滚到底时两者长度对不上，2026-10-12 按 F-2 并入表头），
  按 kind chips 过滤；todo 行三态更新经 `Bridge.UpdateWorkItemStatus` 回写
  后端权威状态；行区独立滚轮滚动 + 分页查看（每页 10/20/50，页码钳制）。

非职责：

- 不复制业务状态机：展开/筛选/trace 展开是纯 UI 态，状态与打点永远来自
  后端权威 JSON。
- 不新增 todolist 工具族：todolist 仍是 harness 默认工具，三态
  （pending/doing/done）只经 `SetTodoStatus` / `UpdateWorkItemStatus` 落地。
- plan/subagent 的状态由执行器权威管理，工作表格只读展示，不允许手动覆盖。

## 数据流

1. **task 注册表是唯一权威源**（`backend/tool/task/task.go`，Actor +
   Mailbox，保护粒度=task）：`task_add` 主动入表；todolist 融合为
   kind=todo 的 task；plan/subagent 生命周期被动同步
   （`syncTasksFromSources`）。工作表格走**全局读面**
   （`TaskSnapshot` = 实时注册表 + 各会话分区合并），因此表是跨会话台账、
   不随会话切换丢行；落盘与上下文打点另走会话级读面
   （`TaskSnapshotFor`）。`startChat` 写入当前批次（`SetCurrentTaskBatch`
   = requestID），新建条目自动盖章 `BatchID`（显式 spec.BatchID 优先；
   恢复/旧数据保留原值，空批次归入「早期任务」）。
2. 子代理生命周期是**被动触发**：`subagents_dispatch` 注册/节点完成时，
   `application/execution/table/runtime.go` 的子代理来源同步驱动 Subagent
   Board actor，产出 `board.changed`（`board=subagent`，携带树），不依赖
   模型调用任何工具。旧的 `Service.RefreshWorkTableSnapshot` 与
   `SetSubagentTreeObserver` 均已退役（退役名单见
   `application/service_method_retirement_test.go`）。
3. 事件按责任链拆分：task 内部变更 → `task.changed`（逐任务增量，直发 hub
   不丢）；表格结构 → `board.changed`（按领域 Board upsert/remove，前端合成
   `WorkTableView`）。两个事件词的权威面是 `contract/protocol/event.go:29-30`。
4. 前端 reducer（`protocol.js`）：`task.changed` 按 task_id 单行 upsert
   （结构共享）；`board.changed` 按领域 Board upsert/remove 行与批次
   （语义由 `gui/frontend/dist/board-domains.test.mjs` 钉住）；不克隆 plan。
   子代理树的解析面因此与表格行同帧到达，详情入口不会出现"行可见、点开
   无反应"（工作表格行兜底见 `app.js` `resolveNodeForDetail`）。
5. `work-table.js` keyed reconcile：批次维度通过**表头内的批次筛选行**切换
   （`activeBatch` 是纯 UI 态；批次失效自动回退「全部」），行在 tbody 内
   按 `data-work-row` keyed 重建，trace 展开行（`data-work-trace`）紧随
   主行并随主行内容变化重建；行详情复用 `SubagentSessionDetail`（会话记录 /
   上下文 / 功能打点）。分页与滚动是纯 UI 态：筛选/批次/每页条数变化时页码
   重置，数据收缩时页码钳制，行数据永远来自后端权威 JSON。
6. 子代理详情弹窗只有**三块数据面**：会话记录 / 上下文 / 功能打点
   （tab 定义见 `gui/frontend/dist/plan-dsl.js:726-728`）。`SubagentDetail` 已删除
   Timeline / Output / Stages 字段（`contract/protocol/state.go:677`），
   `seelex:subagent_live` 流式通道也已删除；弹窗改为打开期间每 1.5s 低频权威
   刷新（`gui/frontend/dist/app.js:6229`），内容签名不变就不重建。

### 类型轴（Kind 权威）与工具命名

- `Kind` 是唯一权威类型：`plan | todo | task | subagent`；`Phase` 是创建时
  由 Kind 派生的展示字段（todo→tasklist、task→task、plan→plan、
  subagent→subagent，`dto.PhaseForKind`），前端筛选/渲染按 `kind`。
- 工具命名体现条目类型：todo 清单族规范名为
  `todo_init/todo_add/todo_done/todo_status`（旧 `todolist_*` 保留为
  deprecated 兼容别名）；主动任务为 `task_add`（旧 `taskadd` 别名）。
  `task_complete/task_failed/task_needs_user_decision` 是**会话级终态
  协议**（task_context 域），与条目级工具不同层，不混用。
- 状态机按 kind 限定：todo 仅三态 pending/doing/completed（GUI 三态按钮）；
  task/plan/subagent 维持通用迁移（终态→retry 重开、running/doing 不回退
  queued/pending、retry 仅前向）。

### 幂等去重（B1）与子代理装配（B6）

- 归一化 goal（去空白 + 小写 + FNV-1a）作为精确幂等键；plan 用
  `plan:<node_id>`、subagent 用 `subagent:<id>`。
- 三层防御：① 提示词约束（taskadd 声明去重）；② 注册表精确键判重（命中
  直接返回既有 task，不重复建条目）；③ 可注入“审判钩子”（LLM 语义判重，
  重复则重新生成，有次数上限）——当前实现为可注入函数，默认精确键。
- fork 派工前 `bindSubagentTask`：命中 → 绑既有 task_id（参与者挂入）；
  未命中 → 子代理自行开 task；`NodeScope.TaskID` 只作绑定元数据，不进
  prompt（保护子代理 prompt 格式纯净）。

### Assignee 被动识别（role:sessionID）

Assignee 不是 AI 提供的自由文本，而是系统按「执行角色 + 会话 ID」被动生成的
身份标识（`dto.ActorIdentity`，格式 `<role>:<sessionID>`）：

- 主会话（main）执行者：`main:<mainSessionID>`（`sess_<nano>`）。主会话建立时
  （`Runtime.newMainSession`）注入 task 注册表默认身份；todolist、taskadd、
  plan 同步等所有由主会话创建的任务自动继承并自动上名单。
- 子代理执行者：`subagent:<subagentSessionID>`（`node-<hash>`，取自
  `SubAgentTreeNode.SessionID`）。子代理会话注册后经 `syncSubagentTask`
  被动认领（attach），Assignee 随之切换。
- 自动上名单：任务创建时 Assignee 自动写入 `Participants`；接管者
  （attach）追加进名单并成为当前 Assignee（认领语义，幂等去重）。
- 覆盖范围：tasklist（todo）、task、plan、subagent 统一适用；旧的
  「Assignee = 子代理 id / 执行节点」自由文本不再由 AI 或业务代码直接写入，
  旧数据在会话恢复后经同步路径被动补齐。

### retry（B3）

`status=retry` 时 `RetryCount` 自增，重跑 `running` 保留计数；前端展示
`RETRY n`；`task.changed` 携带最新 retry_count。重试状态由 task 注册表的
状态机写入（`backend/tool/task/task.go:495` 终态 → `retry` 重开，`:415`
`RetryCount` 自增）：`subagents_dispatch` 重新命中既有 task（同 goal）
时，终态（completed/failed）重开为 `retry`，节点真正启动时转 `running`
（计数保留）；转换约束允许终态 → retry、禁止 retry 回退 queued/pending。

结果返回失败需要重试时（`final_output` 被截断 / `read_tool_result` 失败），
`subagents_dispatch` 先检查子代理树是否保留完整输出：全部命中则直接读回已保存
输出返回（`reused:true`，task 经 retry 计数后回到 completed），不再重新
执行——省 token；未命中才真正重跑。

### 持久化（T4）

task 快照随 `SessionRecord.Tasks` 复用 session stack 存储通道（与 PlanStack
同一 immutable 语义）；会话恢复时 `Runtime.RestoreTasks` 回填注册表。

子代理 done 节点**有界保留**（`subagentTreeRetainDone`=50，超限清最旧；
失败节点保留现场），直到 `ClearSubagentTree` 显式清空——工作表格因此能
被动展示已完成的子代理任务，而不是任务一结束就消失。

## 数据契约

- Snapshot：`runtime.work_table: WorkItem[]`（有界，行上限
  `limits.work_table_rows`，默认 200）+ `runtime.work_table_batches:
  WorkTableBatch[]`（批次头，按 CreatedAt 升序，早期会话置底）。
- 增量事件：`board.changed`（`contract/protocol/event.go:29`）与
  `task.changed`（`:30`）；载荷形状与字段语义见
  [`../api/frontend-ports.md`](../api/frontend-ports.md) §4。
  [`schemas/work-table.schema.json`](../schemas/work-table.schema.json)
  描述的是**已退役**的 `worktable.changed` payload（`items` + 可选 `batches` +
  可选 `subagent_tree`），只作历史参考，不是当前契约。
- WorkItem ID 稳定键：`plan:<id>` / `subagent:<id>` / `todo:<n>` / `task:<n>`
  （自动号由 task 注册表的进程级分配器给出、进程内唯一）；Dependency 引用同
  命名空间的 WorkItem ID；BatchID 引用批次头 ID（空串 = 早期会话）。已知
  问题：`todo:<n>` 的号不是清单索引，GUI 三态回写却按索引解析它，见
  `docs/devlog/2026-09-19-worktable-global-scope.md` §7.5。plan 行的
  Dependency 取自 **Plan DAG 的入边**：
  `plan_load` 产出平铺节点 + 边集、plan 行没有父节点，只靠树形父子推导会
  恒为空，因此 `planDependencies` 取 `PlanState.Edges` 中 `To == 本节点` 的边
  映射成 `plan:<前置节点>`，`mergeWorkDependencies` 再与注册表记录合并
  （去重 + 稳定排序，空结果返回 `nil`）；整表投影（`buildWorkTable`）与
  `task.changed` 单行增量（`workItemForRecord` 读该会话 plan 投影）同源，
  增量更新不会把依赖列擦空。
- 行内打点上限：`workTableTraceLimit = 10`（概览最近 10 条；完整时间线仍
  在详情弹窗，上限 `limits.plan_node_events`）。

## 设计模式

| 关注点 | 模式 |
|---|---|
| 三态/清单资源并发安全 | Actor + Mailbox（`backend/tool/task/task.go:20`，单一 registry actor，单消费者串行，请求-应答走 channel；todo 工具面在 `backend/tool/task/tools.go:51`） |
| 高并发事件流转 | CSP 汇聚发布器（channel cap=1，drain latest-wins，生产者阻塞背压） |
| 多源归一 | 读模型投影（纯函数，锁内构建，无 I/O） |
| 多维分片 | 批次 = chat 请求；`buildWorkTableBatches` 派生批次头（最早 CreatedAt 为批次时间），前端在**表头内**以 sheet 页签行切换维度（类 Excel 工作表；与表格同宽同源、不再是底部独立条） |
| 前端增量 | keyed reconciliation（tbody 行级 + trace 展开行）+ html 缓存（只重建变化行）+ 结构共享 reducer |

## 扩展方式

- 新增任务来源（如定时任务入表）：在 `buildWorkTable` 追加一行映射并保持
  ID 前缀唯一；事件发布点按需补充。
- 审判节点（B1 ③）：实现 `judgeTaskDuplicate` 注入函数（LLM 一轮对话对比
  注册表快照），当前默认精确键兜底。
- 调整行/trace 上限：`seele.yaml` `limits` 段
  （`work_table_rows` / `plan_node_events` / `evidence_chars`）。
- 调整默认分页大小：`createWorkTableView({ pageSize })`（默认 20）。
- 支持 plan/subagent 手动状态：需要执行器状态机语义，另行设计，不在本
  模块默认开启。

## Review 指南

- `board.changed` 是否只带该领域的行/批次增量（不整份 runtime）；envelope
  revision 与 Board 本地序号是否被混用（两者不可互换）；树增量是否只在内容
  变化时下发、清空时是否显式空数组。
- 行 ID 与 Dependency 引用是否稳定、是否有环/悬垂。
- 批次盖章是否一致：新条目是否归属当前 chat 请求批次；跨请求同步（plan/
  subagent 异步生命周期晚到）是否造成批次串写（v1 接受展示层偏差，批次
  不是权限边界）。
- trace/evidence 是否截断有界；文本是否全部 escape。
- Assignee 是否只来自 role:sessionID 被动识别并自动上名单（创建者 + 接管者）。
- todo 状态更新是否只走后端权威（拒绝路径不发布增量）。
- 发布器关闭是否排空尾态、Send 是否可退出（无 goroutine 泄漏）。

## 测试与验证

```text
go test ./application/execution/table ./application/execution/board/... -count=1
go test ./application/assembly/integration -run "WorkTable|Board" -count=1
go test -race ./application/assembly/integration -run "WorkTable" -count=1
node --test gui/frontend/dist/work-table.test.mjs gui/frontend/dist/protocol.test.mjs
go test ./e2e -run TestGUIDocumentContracts -count=1
```

批次相关新增测试：`TestBuildWorkTableBatches`、
`TestTaskRecordToWorkItemCarriesBatch`（`application/assembly/integration`）、
`TestTaskRegistryDefaultBatchStampsNewTasks`、
`TestTaskRegistryTodoKindRestrictsStateMachine`（`backend/tool/task`）。
