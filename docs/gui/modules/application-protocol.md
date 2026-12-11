# Application 协议与会话模块详细设计

> 状态：已实现（protocol v1）；v2 scoped contract 为规划
> 总体架构：[`../architecture.md`](../architecture.md)

## 1. 职责与边界

本模块把 Engine、Session、Plugin、Skill 和审批状态转换为前端可消费的单一状态模型。它负责业务状态、会话恢复、输入队列、流式消息和工具生命周期；不依赖 GUI/Wails。

当前实现是单 Engine、单 active Session：左栏恢复会话会替换 Engine History，同一时刻全局最多一个 Chat running。未来多会话并行不会放宽单个会话内的一次一 turn，而是把本状态机迁入独立 `SessionActor`，由 Workbench 层管理多个 actor；详见 [多会话页面并行规划](multi-session-pages.md)。

上游依赖通过**消费方自己声明的窄端口**注入；组合根在 `application/assembly`（`componentgraph.Components`，`application/assembly/componentgraph/graph.go:51`）装配。`Service` 的公开业务方法已归零（`application/service_method_retirement_test.go` 钉住退役名单），下游不再面对一个统一门面，而是按域消费 owner：

- `Snapshot()`：权威全量状态（`gui/bridge.go:729`）；
- 事件订阅：`seelex:event` 通道，底层是 `event.Hub`（门面 `application/event/facade.go`，实现 `middle/protocol/event/hub.go`）；
- 业务动作按域分给 `application/conversation`（提交 / 取消 / 输入队列）、`application/session`（恢复 / 分页 / 交互）、`application/execution`（工具 / 工作表 / 子代理）；
- DTO：`contract/protocol`（Snapshot、Event、Message、ToolCall、Interaction、RuntimeState）。

当前**端口**清单（Bridge 方法 / 事件 / Snapshot 字段三表）见 [`../api/frontend-ports.md`](../api/frontend-ports.md)。

## 2. 数据契约

### Snapshot

实现位置：`contract/protocol/state.go:15`（`protocol.Snapshot`；导入路径 `contract/protocol`，包声明名 `model`）。

| 字段 | 语义 | 不变量 |
|------|------|-------|
| `protocol_version` | DTO 契约版本 | 当前固定为 1 |
| `revision` | 业务状态修订号 | 每次可观察状态修改后递增 |
| `conversation_revision` | 当前会话事件流最大 Seq | 与进程级 `revision` 分离；消息编辑用它做 CAS |
| `session/sessions` | 当前会话与持久化列表 | 当前 ID 与 Engine 保持一致 |
| `conversation` | 当前窗口内的消息 | 每个 UI 实体具有稳定 ID |
| `chat` | running、request、queue、error | 同一时刻至多一个运行请求 |
| `runtime` | model/provider/plugin/effort/tools/plan | 以 Core 运行时为准 |
| `interaction` | 当前审批/选择交互 | nil 表示无阻塞交互 |
| `history_*` | 历史分页游标 | 窗口 = `[history_offset, history_offset + 窗口条数)` 的连续区间；`has_more_history == history_offset > 0`；`history_offset + 可见条数 < total_messages` 表示窗口已离开尾部（用户在回看更早历史，尾部新消息不回卷窗口，前端提示「回到最新」） |

用户消息额外携带 `event_seq`、`editable`、`edit_disabled_reason`。`editable` 只由
Application 按父会话 running、完整段落与 `ContextRetainedFrom` 保留窗口生成；
frontend 不得按已加载条数或 `history_window` 推导。子会话的
`session.forked_from` 是权威血缘，UI 不从列表顺序猜分支。

### Event

实现位置：`contract/protocol/event.go:13`（`EventKind` 词表）与 `contract/protocol/event.go:76`（`Event` 信封）。Hub、订阅与重放窗口等有状态行为在 `middle/protocol/event/hub.go`；`middle/protocol/model` 只是同身份 alias（`middle/protocol/model/model.go`），不再是权威定义面。

```text
protocol_version + seq + delivery_seq + revision + request_id + session_id + kind + payload
```

- `seq` 描述全局发布顺序，用于跨订阅排查；连续性只看 `delivery_seq`（订阅内投递序号），经过投递端过滤后 `seq` 必然跳号；
- `revision` 描述业务状态版本，用于 Snapshot/Event 竞争判断；
- 多个 Event 可以共享 revision，例如一次工具完成同时发布 tool、message 和 runtime；
- 桌面订阅带重放窗口：缓冲溢出时事件不丢，客户端按 `delivery_seq` 缺口向宿主 `ReplayEvents` 增量补取，并在每次应用后 `AckEvents` 回报水位；窗口被淘汰（或无窗口订阅溢出）才退化为 `resync.required` + 整份重拉。

## 3. Chat 状态机

实现位置：`application/conversation/`（`turn_start.go:85` 起回合、`turn_state.go:27` 原子切 Running、`queue.go:90` 输入队列、`submission.go:46` 提交入口、`stream_runtime.go:42` delta 追加）。

```text
Idle
  │ Submit(text)
  ▼
Running(request_id)
  ├─ chunk ───────────────→ message.delta
  ├─ tool start/complete ─→ tool/runtime/message events
  ├─ Submit(text) ─────────→ input_queue
  ├─ Cancel ───────────────→ context cancellation
  └─ complete/error ───────→ Snapshot refresh, then optional queued batch
```

关键规则：

1. `startChat` 在启动 goroutine 前原子设置 Running，并添加 user/assistant 消息。
2. delta 必须同时验证 Running 和 request ID（`application/conversation/stream_runtime.go:100-109` 校验 `chatState.Running && chatState.RequestID == requestID`），再按稳定 assistant message ID 发布（`application/conversation/stream_runtime.go:42`）。
3. 完成时 Core 从 Engine 历史重建权威 Conversation，避免 UI 增量成为最终事实。
4. 运行中输入进入 `Chat.InputQueue`；当前请求结束后合并为下一次真实输入。

### Skill 输入双通道

实现位置：`application/conversation/submission.go:46`（`Submit` / `SubmitFor`）、`application/assembly/input.go:64`（`activateSkillAndSubmit`）、`application/assembly/skill_context.go:18`（`WrapModelInput` / `DisplayUserInput`）。

Chat 请求在 Application 内部拆成两份：

| 字段 | 消费方 | 内容 |
|------|--------|------|
| `displayInput` | Snapshot/Event/GUI | 用户提交的完整原始文本 |
| `modelInput` | Engine `ChatStream` | 活动 Skill 条目 + 完整原始文本；无活动 Skill 时保持原文 |

`$review 检查问题` 会激活 Skill 并立即发起或排队 Chat；`$review` 只激活，后续普通输入自动携带活动 Skill。队列在 Submit 时固化两份输入，因此排队后执行 `$end` 不会改变已排队请求的模型上下文。Engine 历史中的版本化 envelope 会在进入 UI 前解包，GUI 不显示 Skill 指令或内部 marker。

## 4. 工具生命周期

实现位置：

- 工具开始：`application/execution/toolhooks/bridge.go:141`（`beginTool`）；
- 工具完成：`application/execution/toolhooks/bridge.go:153`（`completeTool`）；
- Hook 配对和唯一 ID：`application/execution/toolhooks/bridge.go:76`（`Hooks`）与 `:170`（`nextToolIDLocked`）；
- 宿主装配面：`application/assembly/tool_hooks.go:88`。

ToolHookBridge 为每个 start 分配 `tool-N`，用 `turn + name + arguments` 队列配对 complete。不能继续使用 `name-turn` 作为 ID，因为不同 ChatStream 轮次可能重复，导致前端 keyed DOM 串卡。

完成事件顺序：

1. 更新原始 tool message 状态；
2. 添加 tool_result message；
3. 必要时添加新的空 assistant 接收后续 delta；
4. 刷新 Runtime/Plan；
5. 发布 `tool.completed`、可选 `message.added`、`runtime.changed`。

## 5. 会话恢复与分页

实现位置：

- 恢复：`application/session/resume.go:46`（`Resume`）与 `application/session/restore_recovery.go:32`；
- 分页：`application/session/cold/history.go:42`（`Assemble`）与 `application/session/history/runtime.go`；
- 会话快照装配：`application/assembly/service_assembler_session.go:98`。

恢复流程先从 SessionPort 读取历史，再调用 Engine `ReplaceHistory`，只有二者成功才替换 Snapshot。这样“能看旧消息”和“下一轮真正使用旧上下文”保持一致。

分页只把更早区间 prepend 到 UI Conversation，不重复替换 Engine 历史。加载的历史消息在持锁区分配新的稳定 message ID，保证后续 keyed render 不依赖数组位置。

## 6. 深拷贝与并发规则

实现位置：`contract/protocol/state_clone.go:12`（`CloneSnapshot`，wire DTO 深拷贝）与 `application/session/state/deepcopy.go:11`（会话粒度深拷贝）。

- Snapshot 在 Service 读锁内复制，返回后调用者不能观察内部 slice/pointer 的并发修改。
- ToolCall、Runtime slices、Interaction options 和 Plan 树被深拷贝。
- Plan nodes 递归复制，避免只复制一层 Children。
- Event payload 在释放 Service 锁前准备独立 Runtime 副本，避免 JSON marshal 与状态更新竞争。

锁顺序不允许 EventHub 回调重新持有 Service 锁；Service 先更新/复制/解锁，再 Publish。

## 7. 错误和恢复策略

| 场景 | 行为 |
|------|------|
| 并发启动 Chat | 返回 `ErrChatRunning`（`application/assembly`） |
| request ID 已过期 | 忽略 delta/cancel |
| Session load/replace 失败 | 保持当前会话并返回带上下文错误 |
| Event subscriber 背压（带重放窗口，桌面） | 事件不丢：客户端按缺口 `ReplayEvents` 补取，Bridge 依 `AckEvents` 水位重推未确认事件 |
| Event subscriber 背压（无重放窗口） | 清空该订阅缓冲并发送 `resync.required`，消费者整份重拉 Snapshot |
| 工具失败 | tool_result 使用 error 状态和错误文本 |
| 保存最终会话失败 | Chat 以错误完成并写入 Error message |

## 8. 自动化证据

- `test/gui_contract_wire_test.go:30`（`TestGUIContractWireGolden`）：Snapshot / Event 的字节级 golden，wire 形状的最终事实源。
- `application/event_boundary_test.go:12`：Application 事件门面（`event.Hub` 同身份转发）的归属边界。
- `application/tool_hooks_package_test.go:12`：工具生命周期已从核心抽离到 `application/execution/toolhooks`。
- `application/conversation_history_package_test.go:15`：会话历史 / 分页已抽离到 `application/conversation`。
- `application/assembly/integration/race_test.go`：Chat、tool、Snapshot 与事件并发路径（需 `-race`）。

## 9. 审查清单

- Snapshot/Event schema 变更是否更新 `ProtocolVersion` 或保持向后兼容？
- 一个业务修改是否在 bump 后发布了足以更新 GUI 的事件？
- Event payload 是否脱离 Service 内部可变引用？
- 所有 message/tool 是否具备稳定且不冲突的 ID？
- 会话恢复失败时是否保持旧 Engine/Snapshot 一致性？
