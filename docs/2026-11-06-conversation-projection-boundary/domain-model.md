# 会话投影边界领域模型

## 结论

对话区不是一个“任意 JSON 都能 append 的数组”。它是 `ConversationTimeline` 聚合的只读投影；运行态、工具展示、board/runtime/task 各有自己的值对象和更新通道。当前两个缺陷分别来自：

1. 把 `TerminalStatus` 误当成 `DurableAck`。
2. 把 `ToolOutput` 的原始载荷误当成 `ToolPresentation`。

## 限界上下文

### `ConversationTimeline`

聚合根按 `session_id` 分区，只允许以下行进入：

| 行类型 | 身份 | 可见内容 |
|---|---|---|
| `UserInput` | `client_msg_ids`，旧数据允许事件身份回退 | 用户原文 |
| `AssistantText` | message ID；新契约建议带 `turn_id` | 模型正文 / reasoning |
| `ToolInvocation` | `tool_call_id` | 工具名、参数摘要、状态 |
| `ToolOutput` | 必须关联同一 `tool_call_id` | presenter 后的语义视图 |
| `SystemNotice` | message ID | 系统通知 |

`board.changed`、`runtime.changed`、`task.changed`、`team.changed` 不是 `ConversationTimeline` 的成员。即使 payload 携带 `content`、`role`、`message` 等同名字段，也不得改变 conversation。

### `TurnProjection`

会话内瞬态聚合，不落盘：

```text
TurnProjection {
  session_id
  turn_id
  input
  pending_submission: none | client_msg_id
  user_ack: none | durable(message_id, client_msg_ids)
  assistant_ack: none | durable(message_id, non_empty)
  assistant_text
  status: provisional | streaming | terminal_seen | acknowledged
}
```

不变式：

1. `terminal_seen` 不等于 `acknowledged`。
2. 只有权威事件或权威快照确认用户行与非空助手行后，`TurnProjection` 才能退出显示。
3. 不能以“正文相等”作为主身份；正文相等只可用于无回合身份的老数据兼容。
4. 会话切换时立即丢弃 `TurnProjection`。
5. 新 `turn.started` 到达时，旧 projection 若未确认，必须显式结束，不能无缝拼进新回合。
6. `pending_submission` 是提交回执前的唯一乐观用户行；权威用户行一旦以同一
   `request_id + session_id + 正文` 出现，就必须认领并移除它。权威载荷漏带
   `client_msg_ids` 不能把乐观行留到回答底部。
7. assistant delta 的身份必须指向 assistant 行。若 `message_id` 命中 user 行，
   前端必须拒写该 delta，不得“按最后一个 assistant 猜”或污染用户气泡；这是
   对上游身份漂移的防线，不能替代上游发送正确消息 ID。

状态机：

```text
absent
  --turn.started--> provisional
  --item.delta--> streaming
  --terminal/chat.changed(false)--> terminal_seen
  --stale refresh without durable rows--> terminal_seen
  --durable user ack + non-empty assistant ack--> acknowledged
  --render durable rows--> absent

any --session changed--> absent
```

`message.added(user)` 的另一条合法入边是“认领 pending”：

```text
pending_submission(client_msg_id, request_id, input)
  --message.added(user, same session/request, same input)-->
pending_submission removed + user_ack durable
```

同一判据只用于当前请求内的一对一认领；不同请求、不同会话或正文不同都不得
认领。`client_msg_ids` 存在时仍以 ID 为先，正文配对只作为缺 ID 时的有界兼容。

建议的权威确认顺序：

1. `turn.started` / `message.added(request_id=turn_id)` 记录本回合 durable 候选。
2. `message.added` 的 user 行按 `client_msg_ids` 确认。
3. assistant 行必须有非空正文；空占位不算确认。
4. 若快照先出现 durable 用户行但助手仍为空，保留 streamed assistant overlay。
5. 两者确认后，切换为 durable rows 并移除临时行。

### `ToolPresentation`

`ToolOutput` 是事实，`ToolPresentation` 是展示值对象：

```text
ToolPresentation {
  title
  summary
  status
  stats[]
  artifacts[]
  preview_plain_text
  raw_payload_visible = false
}
```

规则：

1. 对话区只渲染 `ToolPresentation`，原始 JSON 只在轨迹页。
2. presenter 按工具能力选择，不按 payload 里的任意 `content` 字段猜。
3. `bash` / `bash_bg` 的结构化信封解析为命令、退出码、stdout/stderr 摘要。
4. `read_batch` / `bg_manage` / `jobs_manage` 解析为作业数、句柄、状态、摘要。
5. 未注册工具使用安全通用视图：工具名、状态、耗时有界文本；不得默认输出整段 JSON。
6. 同一 `tool_call_id` 的调用与结果必须成对归并；没有配对的 output 仍可展示，但身份必须显式。

### `RuntimeStatus`

`running`、`queued_count`、`request_id`、stop 按钮的 owner 是后端的 `ChatState`。它不影响 `ConversationTimeline` 的行存活，只能叠加活动带。`chat.changed` 不得删除 `TurnProjection` 的行。

## 事件路由矩阵

| event kind | conversation | live projection | tool view | board/runtime |
|---|---:|---:|---:|---:|
| `turn.started` | 读 | 写 | - | running |
| `item.delta` | - | 写 | - | - |
| `message.added` | 写 | 确认 | 若为工具行则写 | - |
| `message.delta` | 写 | 确认候选 | - | - |
| `tool.started` / `tool.completed` | 写工具行 | 合并本回合行 | 写 presenter | - |
| `chat.changed` | 禁止删除 | 只改 status | - | 写 |
| `board.changed` | 禁止 | - | - | 写 |
| `runtime.changed` | 禁止 | - | - | 写 |
| `task.changed` | 禁止 | - | - | 写 |
| `team.changed` | 禁止 | - | - | 按需拉取 |

## 归属与唯一实现

- 会话行身份与 live overlay：`gui/frontend/dist/client-state.js` 一处实现，不复制到 renderer。
- 工具语义展示：`gui/frontend/dist/tool-presenters.js` 一处注册；`components.js` 只负责渲染 presenter 返回值。
- 事件切片更新：`gui/frontend/dist/protocol.js` 一处 switch；其他层不得再从 payload 猜 conversation。
- `board/runtime/task` 不新增前端 adapter 或第二份过滤逻辑；用测试钉住现有边界。

## 验收契约

### 流式 overlay

给定初始空快照、`turn.started`、`item.delta`、`chat.changed(false)`，再拉一份没有本轮行的较新快照：

- conversation 仍含本轮 user 行和非空 assistant 行。
- `chat.running=false` 可正常生效。
- 下拉或下一次刷新只要拿到 durable 用户身份 + 非空助手行，临时行即被 durable 行替换且不重复。

### 工具展示

给定截图中的 `bash` 信封和 `read_batch` / `bg_manage` 结果：

- 对话区 DOM 不出现 `"env"`、`"exit_code"`、`"jobs"`、`"handle"` 等原始键组成的 JSON 堆。
- 可见命令、退出码、失败摘要、作业句柄与状态。
- 轨迹页仍可查看完整原始入参/出参。

### 跨域隔离

给定 board/runtime/task 事件，即使 payload 人为带 `content`、`role`、`message`：

- conversation 数组逐字不变。
- 对应 board/runtime/task 投影正常更新。

## 外部验证

```text
node --test gui/frontend/dist/conversation-domain-regression.test.mjs
node --test gui/frontend/dist/client-state.test.mjs gui/frontend/dist/components.test.mjs gui/frontend/dist/chat-changed-render.test.mjs
node --test gui/frontend/dist/*.test.mjs
```

不能以模型自述“已修好”验收；必须提交三条 red→green 的命令输出。
