# Handoff prompt：Session live-event path 收口

将以下内容作为下一执行 Agent 的首条任务提示词：

---

你负责继续完成 Seelex 的 session live-event path、前端状态与 Todo/Task 恢复收口。

开始任何操作前，必须先阅读：

1. 根目录 `AGENTS.md`
2. 根目录 `MEMORY.md`
3. `docs/2026-11-05-session-event-authority-and-board-domains/goal.md`
4. `docs/2026-11-05-session-event-authority-and-board-domains/plan.md`
5. `docs/2026-11-05-session-event-authority-and-board-domains/implementation-record.md`
6. `docs/test/2026-11-06-computer-use-long-session-result.md`

当前工作树可能包含大量用户已有改动。保留所有无关改动；不要 commit、push、clean、reset、release、rebuild 或删除用户数据，除非用户在当前任务中明确授权。

## 核心目标

在 split 拓扑下完成：

```text
提交准入：
GUI -> hub -> sessiond Application admission -> hub -> GUI

执行显示：
sessiond L1 -> engine/tools -> Application projection
  -> sessiond live bridge -> hub lane -> frontend

恢复：
frontend -> hub -> sessiond -> durable message/domain store
```

不要试图让 hub 直接执行请求或直接生成业务结果。hub 只做路由、租约、lane、gap/replay。

## 目标模型：两条腿，不是二选一

把 `sessiond` 想成厨房，`hub` 想成传菜口，`frontend` 是餐桌，durable store 是
后厨账本：

- 实时腿：`sessiond semantic event -> hub session lane -> frontend`，负责“现在就看见”。
- 恢复腿：`L1 -> draft/message/domain store`，负责“断电后还能找回来”。
- L1 是厨房里的上下文准备，不跨进程传输，也不是答案缓存。
- hub 只送菜，不炒菜、不写会话账本，不能把“已送到厨房”说成“已做完”。
- 两条腿并行推进；工具边界和回合收尾等待必要水位。持久化失败必须显式暴露，
  不能让界面静默进入 idle。

不要把这理解成保留两套正文协议。目标只保留 `message.delta` 作为唯一正文流；
`item.delta` 最多保留一个协议版本的兼容解码，不进入新生产路径。

方案取舍：

| 维度 | `request -> L1 -> store -> frontend` | `request -> sessiond -> event -> hub -> frontend` |
|---|---|---|
| 首字延迟 | 受写入影响 | 更快，内容可先显示 |
| 崩溃恢复 | 强 | 必须同时有持久恢复腿 |
| 吞吐 | 容易写入放大 | chunk 可不逐条落盘 |
| 耦合 | 存储容易变成 UI 总线 | hub 只做不透明路由和 lane |
| 风险 | 存储故障冻结显示 | 需要幂等、顺序、gap/replay 和降级语义 |

所以生产方案是：实时腿负责显示，恢复腿负责正确恢复。只有测量确认
`sessiond admission` 是瓶颈时，才考虑 hub 先返回 `{routed, client_msg_id}`；
hub 回执不能表示 `accepted` 或 `queued`，这些状态只能来自 sessiond 的
`chat.changed`。

## 当前已确认缺陷

1. 生产 host-turn 路径只发 Application `message.delta`，但目标文档和旧 fallback 仍有 `item.delta`。GUI/TUI 同时实现两套正文增量。
2. `chat.changed` 更新 snapshot 后没有触发 GUI 重绘，导致运行中排队项不显示、terminal 后 `Loading…` 和“执行中”残留。
3. 前端提交没有稳定 `client_msg_id` 和乐观回显；运行中提交会被清空但排队条不出现。
4. Todo/Task 只存在于 sessiond 内存；sessiond 换代后 `todo_status` 为空。
5. 工具主对话详情使用通用 JSON，`get_time`/`todo_status` 缺少领域 presenter。
6. Board 仍有跨领域或偶然刷新风险；team close 和 teammate 最终产出仍未完全收口。

## 必须先建立红灯

按以下顺序写测试，不要先改生产代码：

1. `chat.changed` running/queued 和 terminal 都触发 UI 状态重绘。
2. 运行中提交后立即显示排队条，不等待当前回合结束。
3. split 生产事件流只出现一种正文流语义。
4. 慢 engine 的 `message.delta` 在 turn 完成前到达 GUI。
5. Todo/Task 在强制 sessiond 换代后恢复。
6. 工具 presenter 将 `get_time` 和 `todo_status` 转成语义化展示。

每批测试输出重定向到日志文件，只提取失败行：

```powershell
go test ./boot/sessiondapp -run 'Stream|HostTurn|Queue' -count=1 *> sessiond-live.log
go test ./application/assembly/integration -run 'Chat|Delta|Board|Task' -count=1 *> app-live.log
node --test gui/frontend/dist/protocol.test.mjs gui/frontend/dist/client-state.test.mjs gui/frontend/dist/queue-edit.test.mjs *> gui-live.log
Select-String -Path *.log -Pattern 'FAIL|panic|Error'
```

## 实施顺序

### P0：前端状态收口

- 修复 `chat.changed` 重绘。
- 让 composer status、对话尾 activity、stop button、queue host 共用同一 phase 推导。
- 增加 `client_msg_id` 提交回显和权威替换。
- 保证 terminal 后 `Loading…` 消失。

### P1：事件协议统一

- 以 `message.delta` 作为唯一正文流事件。
- 生产路径删除 `item.delta` 生成。
- 保留一个协议版本的旧事件兼容解码。
- `turn.started` 只负责生命周期和临时乐观状态。
- 继续让 `application.event` 作为 hub 不透明信封。

### P2：测量后再决定 hub 快速受理

先测 GUI submit、hub RPC、sessiond admission、首事件和首 chunk 的时间。

只有 sessiond admission 是瓶颈时，才把 `turn.on`/`turn.submit` 扩展成 hub 提前受理。hub 回执只能表示 `routed`，sessiond 的 `chat.changed` 才能表示 `accepted|queued`。

### P3：Todo/Task 持久化

- 设计 TaskRecord 领域 store。
- 写入 revision、persisted_seq。
- sessiond 启动先加载状态，再重放 watermark 后的事件尾部。
- Board 仍是从 TaskRecord 派生的视图。

### P4：工具 presenter

- `get_time` 显示时间，不显示 JSON 引号。
- `todo_status` 显示 checklist。
- `task_add`、`read_file`、`grep_search`、`glob`、`bash` 提供结构化摘要。
- 原始 JSON 保留在轨迹检查器。

### P5：Board、团队和实机

- 每个 Board 只响应自己的事实。
- `team_close` 通过 hub 的跨会话回收通道收口。
- teammate subsession 必须有最终输出。
- 最终用 Computer Use 跑 split 多轮、长回合、排队、工具、冷恢复。

## 结构性约束

- 同一语义只允许一个生产实现。
- 契约由消费方定义，具体实现通过 composition root 注入。
- sessiond 是消息和领域状态的唯一写者。
- hub 不写 event journal。
- L1 不上 wire。
- Board 不作为业务事实源。
- 前端不从聊天正文恢复 Todo/Task。
- `revision`、`delivery_seq`、`source_seq` 的语义不能混用。
- 不因测试绿了而宣称结构收口，必须提供删除清单与唯一 owner。

## 每批交付格式

1. 本批目标与非目标。
2. 首次红灯证据。
3. 修改文件与 owner。
4. 删除/合并的重复实现。
5. 定向测试命令与日志。
6. 全量测试结果。
7. 未完成项、风险和下一步。

最终总结可附加一段“寓言摘要”，用简单故事解释“点单、厨房、传菜口、餐桌”的变化；事实表、事件顺序和测试证据必须保留，不能用寓言替代。

---

建议执行预算：`450k tokens`。预算耗尽前优先完成 P0/P1 的可验证收口，不以未完成状态宣称全链路完成。
