# 会话投影边界前置审查

## 需求摘要

修复两类 GUI 会话投影回归：流式回合在终结通知早于持久化快照时全部消失；工具结果的结构化 JSON 被当作对话正文预览外溢。后者不是 `board.changed`、`runtime.changed` 或 `task.changed` 误投，而是 `role=tool` / `kind=tool_output` 的持久事实在工具呈现层退化成了原始 IN/OUT。

## 现场证据

隔离运行中的会话持久行按序包含：

| seq | kind | role | tool | 事实 |
|---:|---|---|---|---|
| 2 | `user_input` | `user` | - | 用户首轮输入 |
| 4-20 | `tool_output` | `tool` | `bash` / `read_file` / `read_batch` / `bg_manage` / `todo_init` / `task_add` | 工具执行结果 |
| 21 | `llm` | `assistant` | - | 首轮最终正文 |
| 22 | `user_input` | `user` | - | `开个subagent给我看看眼` |
| 23-33 | `tool_call` / `tool_output` | `assistant` / `tool` | `fork_subagents` / `bg_manage` / `bash` | 第二轮工具事实 |
| 34 | `llm` | `assistant` | - | 第二轮最终正文 |

用户贴出的 `{"env":"local","execution_surface":"local","exit_code":1,...}` 对应 seq 11 的 `bash` 输出。后续 `{"done":0,"items":[...]}` 对应 seq 14 的 `todo_init`；`{"created":true,...}` 对应 seq 16-18 的 `task_add`。它们都是合法 `tool_output` 行，不是 board/git 事件写入了会话。

同时，最小事件序列已复现流式行消失：

```text
turn.started(input=用户输入)
  -> item.delta(delta=流式答案)
  -> chat.changed(running=false)
  -> refresh(stale snapshot without durable rows)
  -> conversation = []
```

根因是 `chat.changed(running=false)` 把 `liveTurn.ended` 置位后，下一次刷新仅因“已终结”就清除 `liveTurn`，没有要求权威快照已经包含用户行和非空助手行。`running=false` 只证明状态结束，不证明持久化提交已经可见。

## 影响文件

| 文件 | 修改类型 | 位置 | 原因 |
|---|---|---|---|
| `gui/frontend/dist/client-state.js` | 修改 | `acceptSnapshot`、`rememberLiveTurnEvent`、`overlayLiveTurn` | 用持久确认代替 `ended` 单条件清除；避免文本相等冒充身份 |
| `gui/frontend/dist/tool-presenters.js` | 修改 | presenter 注册与结构化结果读取 | 为 `read_batch` / `bg_manage` / `jobs_manage` 等后台作业工具提供语义视图；`bash` 识别结构化执行信封 |
| `gui/frontend/dist/components.js` | 条件修改 | `buildConversationItems`、`renderToolCall` | 仅在现有 presenter 注册无法表达通用回退时收紧未知工具回退 |
| `gui/frontend/dist/protocol.js` | 默认不改 | `applyIncremental` | 现有分支已按事件域更新各自切片；红灯守卫已经通过，禁止扩大改动 |
| `gui/frontend/README.md` | 修改 | 前端投影与验证说明 | 记录工具结果、live overlay 与会话正文的边界 |
| `application/session/viewstate/README.md` | 条件修改 | live/durable 语义 | 若后端补回合身份字段，需同步说明 |

## 依赖分析

- 上游：sessiond 的 `turn.started` / `item.delta` / terminal 事件，以及持久会话快照。
- 下游：Conversation renderer、轨迹页、工具记录看板。
- `board.changed` / `runtime.changed` / `task.changed` 的 reducer 分支已经与 `conversation` 隔离，本次只加守卫，不应修改其语义。

## 循环依赖检查

- [x] presenter 仍由前端展示层消费，不反向依赖 Application。
- [x] `client-state` 不新增对组件或 DOM 的依赖。
- [x] 若增加回合身份字段，契约由 `contract/protocol` 定义，消费方只读。

## 红灯用例

文件：`gui/frontend/dist/conversation-domain-regression.test.mjs`

命令：

```text
node --test gui/frontend/dist/conversation-domain-regression.test.mjs
```

初始复现结果：4 个用例，3 个失败，1 个通过。合验继续扩充后，最终回归集为 12 个用例，全部通过。

| 用例 | 当前结果 | 修复后要求 |
|---|---|---|
| terminal `chat.changed` + 无本轮持久行的 refresh | 失败：两条 live 行变 `[]` | 保留 live 用户行与非空助手行，直到持久行确认 |
| `bash` 结构化信封 | 失败：`env` / `exit_code` 原始 JSON 进入 presenter preview | 展示命令、退出码、stderr 摘要；原文只进轨迹 |
| `read_batch` / `bg_manage` | 失败：进入通用 IN/OUT 抽屉 | 展示作业数、句柄、状态、摘要；原文只进轨迹 |
| board/runtime/task 事件试图带正文 | 通过 | 继续保持通过，作为跨域污染守卫 |

## 风险预估

- live overlay 保留过久：中。用“同回合用户身份 + 非空助手持久行”双确认，并在会话切换时强制清理。
- 持久助手正文与流式正文有空白/思考块差异：中。禁止按正文相等清 overlay；用持久 message ID 或回合身份确认。
- 工具 presenter 过度解析未知 JSON：低到中。解析失败只给通用“工具已完成/失败”摘要，不把原始对象塞回对话。
- 后端增加回合身份字段：中。先定义 wire 契约，不从前端正文猜归属。

## 建议方案

先让 opencode 保留并跑红该测试文件，再按 `domain-model.md` 的三条边界修复：

1. Live Turn Overlay：终结只进入 `terminal_seen`，持久确认后才退出。
2. Tool Presentation：工具结果只经 presenter 投影；原始 JSON 仅轨迹页可见。
3. Event Channel Isolation：只补不变量守卫，不修改现有事件 reducer 结构。
