# OpenCode 修复提示词：底部重复用户行

工作区：`G:\Program\go\seelex`

模型：`opencode/glm-5.3-flash-free`

先完整阅读：

- `AGENTS.md`
- `MEMORY.md`
- `docs/2026-11-06-conversation-projection-boundary/domain-model.md`
- `docs/2026-11-06-conversation-projection-boundary/verification.md`
- `gui/frontend/dist/conversation-pending-submission-regression.test.mjs`
- `gui/frontend/dist/client-state.js`
- `gui/frontend/dist/protocol.js`

任务：让下面两条已失败红灯变绿，并保持现有会话投影、流式输出和工具展示用例全绿。

已确认现场：

- 持久 transcript 只有一份用户行 `message-76` 和一份助手行 `message-77`。
- DOM 在助手回答底部多出第二份用户消息，编辑按钮为 disabled。
- 多出的那份来自 `pendingSubmissions`：权威 `message.added(user)` 没有携带
  `client_msg_ids`，当前 `projectOptimisticSubmissions` 只按 client ID 撤 pending，
  于是每次快照都把乐观用户行重新追加到 conversation 末尾。
- 同轮 hub probe 还记录到 `message.delta` 的 `message_id=message-76`（用户行），
  而最终助手行是 `message-77`。前端必须拒绝把 assistant delta 写进 user 行，
  不能让身份漂移污染用户气泡或制造幽灵行；上游 ID 修复不在本任务内假装完成。

红灯命令：

```text
node --test gui/frontend/dist/conversation-pending-submission-regression.test.mjs
```

当前预期：2 条失败。

修复要求：

1. `message.added(user)` 到达时，如果它属于当前 `request_id` / 当前会话，并且
   `pendingSubmissions` 里恰有一条同正文提交，则认领并删除该 pending。
2. ID 优先：有 `client_msg_ids` 或稳定 message ID 时按 ID 认领；正文配对只在
   client ID 缺失时作为一对一、当前请求内有界兜底，不使用全局第一条同文。
3. 认领后只保留一条权威用户行。刷新后的 durable snapshot 即使仍不带 client ID，
   也不得把 pending 再次追加到底部。
4. `message.delta.message_id` 命中 user 行时必须拒写，不得修改用户正文；若同回合
   live assistant 行已存在，也不得另造无身份幽灵行。错误 delta 不得进入
   `conversation` 或 live overlay。
5. 不破坏 `client_msg_ids` 正常认领、队列提交晋升、同文重发基线和 session 切换清理。
6. 不改测试来迁就实现；测试可补充更窄的边界用例，但必须先保留现有红灯语义。

允许修改：

- `gui/frontend/dist/client-state.js`
- `gui/frontend/dist/protocol.js`
- `gui/frontend/dist/conversation-pending-submission-regression.test.mjs`
- `gui/frontend/dist/client-state.test.mjs`
- `gui/frontend/dist/conversation-domain-regression.test.mjs`
- `gui/frontend/README.md`
- 必要时新增 `gui/frontend/dist/*.test.mjs`

禁止修改：

- `contract/`
- `application/`
- `boot/`
- `backend/`
- `store/`
- 任何 `.seelex/`、`dist/` 运行数据或配置
- 现有无关用户改动

验收命令：

```text
node --test gui/frontend/dist/conversation-pending-submission-regression.test.mjs
node --test gui/frontend/dist/client-state.test.mjs gui/frontend/dist/conversation-domain-regression.test.mjs gui/frontend/dist/client-state-stream-probe.test.mjs gui/frontend/dist/chat-changed-render.test.mjs gui/frontend/dist/components.test.mjs
node --test gui/frontend/dist/*.test.mjs
```

输出要求：

- 红灯原文
- 修改文件与原因
- 删除/合并的重复实现清单
- 三条验收命令结果
- 未触碰文件与残余风险

禁止：commit、push、git clean、git reset、删除数据、rebuild 或发布。
