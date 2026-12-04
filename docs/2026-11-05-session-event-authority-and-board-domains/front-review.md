# 前置审查报告

> 日期：2026-11-06
>
> 规模：深度。跨 `contract`、frontend、Application、hub、sessiond、store 与 teamwork。
>
> 事实源：`goal.md`、当前源码、当前未提交工作树、本报告记录的定向测试结果。

## 需求摘要

在 split 拓扑下收口会话实时链：提交立即回显、运行中队列可见、正文只走
`message.delta`、phase 完整收口、Todo/Task 冷恢复、工具结果语义化展示、
Board/团队定向刷新，并提供结构门禁与实机验收证据。

## 当前事实与差距

| 目标面 | 当前事实 | 是否已达成 | 证据 |
|---|---|---|---|
| 提交身份 | `ConversationChatRequest` 只有 `Message/WaitMS` | 否 | `contract/dto/conversation_session.go` |
| 受理回执 | `ChatReceipt` 只有 `Accepted/SessionID/JobHandle/Reply/TimedOut/State`，无 queued/request/queue index | 否 | `contract/dto/conversation_session.go` |
| 主输入乐观回显 | 主 composer 提交成功后等 `refresh`；乐观正文只用于子代理输入框 | 否 | `gui/frontend/dist/app.js` 主 submit 与 `submitAgentConversation` |
| `chat.changed` 重绘 | reducer 会应用运行态，但渲染入口没有 `chat.changed` 分支 | 否 | `gui/frontend/dist/client-state.js`、`gui/frontend/dist/app.js` |
| 排队展示 | 队列组件与 reorder/recall 已存在 | 部分 | `chat-view.js`、`components.js`、`queue-edit.test.mjs` |
| 正文事件唯一性 | `HostTurn` 生产路径走 Application；但 `HostTurn==nil` fallback 仍生成 `item.delta` | 否 | `boot/sessiondapp/sessiond_assembly.go` |
| 兼容解码 | GUI/TUI 仍存在 `item.delta` 解码和乐观投影 | 兼容面存在 | `protocol.js`、`client-state.js`、`tui/live_events.go` |
| Board 领域拆分 | 四 Board、`board.changed`、前端组合和 watermark 已实现 | 是 | `application/execution/board/`、`board-domains.test.mjs` |
| Todo/Task 冷恢复 | `SessionRecord.Tasks` 有读面，但生产回合链未写入该字段；实测冷重建为空 | 否 | `application/session/cold/task.go`、`session_cold_read.go`、实测结果 |
| 工具语义 presenter | 对话抽屉统一显示格式化 IN/OUT JSON | 否 | `gui/frontend/dist/components.js` |
| 团队跨会话回收 | `team_close` 在 sessiond 作用域内执行；缺 hub 跨会话回收 RPC | 否 | `backend/multiagent/teamwork/`、实测结果 |

结论：`plan.md` 与 `implementation-record.md` 所称“已实现”只覆盖事件权威与
Board 拆分主体，不等于 `goal.md` 的最终验收。剩余实现应扩展现有 owner，
不新增第二套事件库、队列或 Board 聚合。

## 影响文件清单

| 文件/目录 | 修改类型 | 具体位置 | 修改原因 |
|---|---|---|---|
| `contract/dto/conversation_session.go` | 修改 | `ConversationChatRequest`、`ChatReceipt` | 增加稳定 `client_msg_id` 与受理/queued 回执语义 |
| `contract/hub/queue.go`、`application/hub/server/queue_rpc.go` | 修改 | `conversation.chat` 参数与回执 | 透明传递请求身份和受理结果 |
| `application/conversation/unified.go` | 修改 | `mainConversation.Chat`、`agentConversation.Chat` | 以 `client_msg_id` 做幂等受理并返回权威身份 |
| `application/conversation/queue.go` | 修改 | enqueue/promote 入口 | 防止乐观提交与队列提升产生重复用户消息 |
| `gui/bridge.go`、`gui/driver_deps.go`、`tui/driver_client.go` | 修改 | `ConversationChat` / `SubmitToSession` | 生成并透传稳定客户端消息身份 |
| `gui/frontend/dist/app.js` | 修改 | 主 composer submit、incremental render | 提交瞬间乐观回显；`chat.changed` 双向重绘 controls/activity/queue |
| `gui/frontend/dist/client-state.js` | 修改 | `liveTurn`、chat reducer | 临时回显与权威 `message.added` 精确替换/去重 |
| `boot/sessiondapp/sessiond_assembly.go` | 修改 | `EngineTurnRunner.RunTurn` fallback | 停止生产 fallback 生成 `item.delta` |
| `application/conversation/stream_runtime.go` | 修改/核对 | 正文 chunk 投影 | 保持 `message.delta` 为唯一生产正文流 |
| `gui/frontend/dist/protocol.js`、`tui/live_events.go` | 修改 | `item.delta` 解码 | 仅保留一个协议版本兼容解码，不参与新生产路径 |
| `contract/protocol/state.go` | 修改 | `ChatState`/快照 | 补齐前端 phase 推导所需权威字段 |
| `application/assembly/*turn*.go`、`session_draft_snapshot.go` | 修改 | commit/draft 成功点 | 将 TaskRecord 与持久水位写入恢复事实 |
| `store/task/`（新增） | 新增 | TaskRecord 领域 store | 按 project/session 保存任务 revision 与持久事实 |
| `application/session/cold/task.go`、`session_cold_read.go` | 修改 | 冷恢复 | 启动先加载 TaskRecord，再与 transcript/Board 对齐 |
| `gui/frontend/dist/components.js` | 修改 | `renderToolIODetail` 调用点 | 主对话按工具语义渲染，JSON 留在轨迹 inspector |
| `backend/multiagent/teamwork/`、`contract/dto/`、hub RPC | 修改 | `team_close` 回收 | 由 hub 执行受控跨会话 teammate 回收 |
| 对应模块 README、DTO/协议测试、前端用例、实机记录 | 修改/新增 | 模块事实与验收 | 契约、wire、持久化和用户可见行为同步 |

## 依赖分析

- `contract/dto` 是请求身份、受理回执和 TaskRecord 的零依赖契约面；frontend、
  hub、sessiond、driver 只能消费它，不能各自复制词表。
- `application/conversation` 是提交准入、队列和回合状态的 owner；hub 只路由，
  不能把“已路由”冒充成“已入队/已执行”。
- sessiond Application 是正文投影和 TaskRecord 提交的 owner；hub 不解释
  `message.delta`/`tool.*`/Board 业务。
- `store` 只保存 TaskRecord 聚合的原子事实；冷恢复由 `application/session/cold`
  编排，不由前端从聊天文本重建。
- 工具 presenter 是 frontend 的展示注册表；工具执行事实仍来自
  `tool.started/completed`，展示层不得伪造工具成功。
- `team_close` 的跨会话回收必须经 hub 的受控 RPC；sessiond 不得绕过 D11
  直接删除同级会话。

## 循环依赖检查

- [x] `contract` 不新增对 application/backend/store 的依赖。
- [x] `store/task` 不 import Application、Backend、Middle 或根 `store`。
- [x] frontend presenter 只消费协议 DTO，不反向 import sessiond 实现。
- [x] hub 仍不 import Board/Task/Conversation 实现。
- [ ] `team_close` RPC 落地前需复核 driver port 与 sessiond 装配不会形成
      application/backend 的循环依赖。

## 基线验证

以下现有定向门禁通过，但均未覆盖本轮新增验收：

```text
go test ./boot/sessiondapp -run 'Stream|HostTurn|Queue' -count=1 -timeout=180s
go test ./application/assembly/integration -run 'Chat|Delta|Board|Task' -count=1 -timeout=240s
node --test gui/frontend/dist/protocol.test.mjs gui/frontend/dist/client-state.test.mjs gui/frontend/dist/queue-edit.test.mjs gui/frontend/dist/chat-view-input-lock.test.mjs gui/frontend/dist/board-domains.test.mjs
```

结果：Go 两组通过；Node 62/62 通过。当前全绿只证明既有行为未退化。

## 风险预估

| 风险 | 概率 | 严重度 | 控制 |
|---|---:|---:|---|
| 工作树已有跨 171 文件未提交改动，和本轮文件重叠 | 高 | 高 | 每批先核对 `git status` 与 diff；只改当前目标文件；禁止 reset/checkout |
| 乐观回显与权威消息重复 | 高 | 中 | `client_msg_id` 全链透传；红测覆盖空闲/运行/重放三条路径 |
| `chat.changed` 只更新内存不重绘，terminal 残留 | 中 | 高 | 同一个 phase 推导驱动 controls/activity/queue；terminal 用例先红后绿 |
| 删除 `item.delta` 破坏旧宿主 | 中 | 高 | 新生产路径不生成；兼容解码只保留一个协议版本并加 wire 门禁 |
| TaskRecord 形成第二事实源 | 中 | 高 | TaskRecord 为唯一任务聚合；Board 只派生，不反写 |
| 冷恢复顺序错导致 transcript/Board 漂移 | 中 | 高 | 持久 revision/persisted_seq + 两次换代一致性用例 |
| 工具 presenter 引入不可信 HTML | 中 | 高 | presenter 返回结构化视图模型，统一 escape；未知工具回退 JSON |
| sessiond 越权删除 teammate 会话 | 中 | 高 | 仅 hub RPC 执行；owner/team/role 显式校验；幂等审计 |
| 大改跨模块导致既有未提交功能回退 | 高 | 高 | 按 P0→P5 小批，先红测，每批局部/全量验证并记录删除清单 |

## 建议执行顺序

1. **P0 红测与提交收口**：`client_msg_id`、ChatReceipt、乐观回显、队列替换、
   `chat.changed` 双向重绘、terminal 收口。
2. **P1 事件单语义**：停止新生产 `item.delta`；核验 `message.delta` 序列；
   保留单版本兼容解码。
3. **P3 任务恢复**：契约先行，新增 TaskRecord store，接入 commit/draft 水位，
   完成两次 sessiond 换代恢复。
4. **P4 presenter**：先定义安全的结构化 presenter 协议，再实现指定工具，
   未知工具回退通用 JSON。
5. **P5 团队/Board**：保持 Board 定向刷新；补 hub 跨会话回收 RPC；实机验证
   teammate 最终输出与进程归属。
6. **P2 准入测量**：只有测量证明 sessiond admission 是瓶颈时，才扩展 hub
   提前受理；不先改语义。

## 待确认边界

- P2 默认只做测量，不做 hub 快速受理，除非实机延迟证明必要。
- P5 的 `team_close` 跨会话回收涉及用户会话数据删除。实现时只删除当前团队
  明确绑定的 teammate 会话，必须在执行前单独做中文数据影响预警并取得确认。
