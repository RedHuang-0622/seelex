# OpenCode 修复提示词

工作区：`G:\Program\go\seelex`

模型：`GLM-5.3-Flash`

先完整阅读：

- `AGENTS.md`
- `MEMORY.md`
- `docs/2026-11-06-conversation-projection-boundary/front-review.md`
- `docs/2026-11-06-conversation-projection-boundary/domain-model.md`
- `gui/frontend/dist/conversation-domain-regression.test.mjs`

任务：修复 `conversation-domain-regression.test.mjs` 中当前失败的 3 条用例，并保持第 4 条事件域守卫通过。

允许修改：

- `gui/frontend/dist/client-state.js`
- `gui/frontend/dist/tool-presenters.js`
- `gui/frontend/dist/components.js`（仅当 presenter 框架无法安全表达未知工具回退）
- `gui/frontend/README.md`
- 必要时增加新的前端测试文件

禁止修改：

- `contract/`
- `application/`
- `boot/`
- `backend/`
- `store/`
- 任何 `.seelex/`、`dist/` 运行数据或配置文件
- 现有无关用户改动

实现约束：

1. `chat.changed(running=false)` 只更新运行状态，不得单独清除 live turn 行。
2. 不用正文文本相等作为主要身份；优先 `client_msg_ids` / `turn_id` / durable message ID。
3. 不能把原始工具 JSON 放进对话区默认可见内容；原始 payload 只保留给轨迹页。
4. `bash`、`read_batch`、`bg_manage` 必须有语义 presenter；未知工具使用安全的有界摘要。
5. 不修改 board/runtime/task reducer 的现有归属；第 4 条守卫必须保持绿。
6. 先运行红测并记录失败，再实现，再复跑。

验收命令：

```text
node --test gui/frontend/dist/conversation-domain-regression.test.mjs
node --test gui/frontend/dist/client-state.test.mjs gui/frontend/dist/components.test.mjs gui/frontend/dist/chat-changed-render.test.mjs
node --test gui/frontend/dist/*.test.mjs
```

输出要求：

- 红灯原文
- 修改文件与原因
- 删除/合并的重复实现清单
- 三条验证命令的通过结果
- 未触碰文件与残余风险

禁止：commit、push、git clean、git reset、删除数据、重建或发布。
