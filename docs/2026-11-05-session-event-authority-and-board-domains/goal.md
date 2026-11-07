# Session live-event path 与前端状态收口 Goal

> 状态：**交接目标，尚未全部实现**。
>
> 本文描述目标模型、当前差距、边界和验收用例；当前代码事实仍以源码与测试为准。
> 上游设计：[plan.md](plan.md)；现有实测：[../test/2026-11-06-computer-use-long-session-result.md](../test/2026-11-06-computer-use-long-session-result.md)。
>
> 2026-11-06 最新进度：P0a/P0b/P1/P3 已通过定向门禁；P3 的真实 Assembly
> 两次换代恢复用例见 `implementation-record.md`。P4、P5 和 split 实机复测仍未收口。

## 1. Goal

在 `split` 拓扑下完成一条可观测、可恢复、无重复语义的会话实时链路：

```text
提交准入：
GUI -> hub -> sessiond Application admission -> hub -> GUI

执行显示：
sessiond L1 -> engine/tools -> Application projection
  -> sessiond live bridge -> hub session lane -> frontend

恢复：
frontend -> hub -> sessiond -> durable message/domain store
```

最终必须同时满足：

1. 用户提交后立即看到自己的输入；运行中提交时立即看到排队项。
2. 正文在回合完成前持续增量显示，不等待最终 message commit。
3. thinking、streaming、running tool、finalizing、idle 状态清楚且及时收口。
4. `get_time`、`todo_status` 等工具在对话区有语义化展示，原始 JSON 只留在轨迹检查器。
5. Todo/Task 在 sessiond 冷重建后仍能恢复；不得由前端从聊天文本猜测。
6. hub 只做路由、租约、lane、gap/replay，不执行模型、不拥有会话事件事实。
7. L1 只服务 provider 上下文装配，不跨进程传输，不成为前端数据源。
8. split 现场必须持续存在 `seelex-hub.exe` 与对应 `seelex-sessiond.exe`。

## 2. 目标模型

### 2.1 所有者

| 状态/动作 | 唯一 owner | 约束 |
|---|---|---|
| 视图会话、滚动位置、临时提交回显 | frontend | 临时回显必须有 `client_msg_id`，由权威事件替换 |
| 路由、唤醒、租约、session lane、delivery seq、gap/replay | hub | 不解释 message/tool/board 业务 |
| 提交准入、队列、ChatState、L1、模型与工具执行 | sessiond Application | `conversation.chat` 只返回受理语义 |
| message/tool 持久事实 | sessiond + store | 不写 hub journal |
| Todo/Task 领域状态 | sessiond task owner + store | Board 仅为派生视图 |
| Board 组合展示 | frontend | 从四个领域 Board 组合，不反推业务事实 |

### 2.2 两种路径

请求准入与执行显示是两条路径，不是一条线性链：

```text
1. GUI submit(client_msg_id)
2. hub 路由 / 必要时唤醒 sessiond
3. sessiond Application:
   - 空闲：创建 turn，异步 dispatch
   - 忙碌：进入会话队列
4. sessiond 发布 chat.changed / message.added
5. hub lane 转发到 GUI
```

```text
1. runner 调用 L1：PrepareExecutionContextFor
2. engine ChatStream / tools
3. Application 将结果投影为语义事件
4. LiveBridge -> host.event.publish
5. hub Fanout 分配 delivery_seq
6. GUI reducer + renderer
7. draft/message/task 持久链独立推进
```

#### 2.2.1 寓言版：餐厅里的两条腿

把 `sessiond` 想成厨房，`hub` 想成传菜口，`frontend` 是餐桌，durable store 是
后厨账本。

- 客人先向传菜口下单，传菜口把订单送到正确的厨房；传菜口不炒菜，也不替厨房
  记账。
- 厨房得到订单后先按菜谱准备上下文，这就是 L1。菜谱留在厨房，不端给餐桌。
- 菜一出锅，就沿“实时腿”送到餐桌：`sessiond semantic event -> hub session lane
  -> frontend`。这条腿负责“现在就能看见”。
- 厨房同时把已经形成的菜谱、草稿和最终成品记进“恢复腿”：
  `L1 -> draft/message/domain store`。这条腿负责“断电后还找得回来”。

两条腿必须同时存在，但不能互相冒充：

- 只有实时腿：上菜快，但厨房一重启，Todo、Task、未完成回合和旧正文就会丢失。
- 只有恢复腿：每道菜都要先写完整账本才准上桌，用户等得久，存储故障也会直接
  冻结界面。
- 正确目标是两条腿并行推进，并且只有一个出口口径。实时腿可以比持久化先到达，
  但工具边界和回合收尾必须等待必要的持久水位；持久化落后时必须显式报告，
  不能让界面静默装作已经保存。

这不是“双协议”。两条腿描述的是两个职责；`message.delta` 与 `item.delta` 同时
存在才是重复协议。目标只保留一张菜单：正文流统一使用 `message.delta`。

#### 2.2.2 两条腿的取舍

把候选方案压成两个极端：

| 维度 | 方案 A：先存储再显示 | 方案 B：先发布显示，恢复链并行 |
|---|---|---|
| 典型链路 | `request -> L1 -> draft/message store -> frontend` | `request -> sessiond -> semantic event -> hub lane -> frontend` |
| 首字延迟 | 受草稿和提交写入影响，容易把磁盘 RTT 加到用户感知路径 | 不等待整轮落盘，内容可以持续到达 |
| 崩溃恢复 | 强，但前提是每一步都正确提交 | 需要 durable leg 补齐；实时事件本身不能当恢复事实 |
| 吞吐与写入放大 | 很容易退化成每个 token/chunk 都落盘 | chunk 只走实时腿，按草稿周期和回合边界提交 |
| 前端耦合 | 前端依赖存储可用性和提交时机 | 前端依赖稳定的事件契约、顺序和 gap/replay |
| hub 边界 | 如果让 hub 读存储，会重新把业务事实塞进 hub | hub 只做不透明路由和 lane，不解释业务 |
| 失败语义 | 存储失败直接阻断显示，现象简单但体验差 | 可以先显示，但必须发 `persistence.degraded`/失败事件并阻止错误 idle |
| 实现复杂度 | 较低，却把持久化变成 UI 总线 | 较高，需要 `client_msg_id`、幂等、delivery/source 水位和恢复读面 |

结论：生产路径应选 **B 作为显示快路径，同时保留 A 作为恢复腿**，而不是在两者中
二选一。

1. 对用户可见延迟：B 优；正文和运行阶段不必等待整轮 message commit。
2. 对恢复和审计：A 优；它是唯一能跨 sessiond 换代恢复的来源。
3. 对系统耦合：B 只要求 hub 做 lane 和路由，边界更干净；A 若让 hub 读写存储，
   会重新形成第二事实源。
4. 对故障处理：B 的风险更高，因此必须把“已显示但未持久”变成可观察状态，
   不能把 hub 的“已路由”误报成“已执行”或“已保存”。
5. 对当前 GUI 吞输入：两条腿都不是根因。当前缺口是 `chat.changed` 没有触发重绘、
   提交没有稳定的 `client_msg_id` 乐观回显，以及 hub 回执语义不清。

提交准入仍先保留完整链路：

```text
GUI -> hub -> sessiond Application admission -> hub -> GUI
```

只有当测量证明 `sessiond admission` 是瓶颈时，才考虑让 hub 先回
`{routed, client_msg_id}` 的快速受理。即使采用快速受理，hub 回执也只能表示
“订单已送到正确厨房”，不能表示“已入队/已开始执行”；`accepted|queued` 必须由
sessiond 的 `chat.changed` 宣告。

### 2.3 事件权威

| 展示事实 | canonical event | 说明 |
|---|---|---|
| 用户或 assistant 消息创建 | `message.added` | 携带稳定 `message_id` |
| 模型正文增量 | `message.delta` | 唯一正文流事件，携带稳定 `message_id` |
| 运行/排队/阶段 | `chat.changed` | 必须触发 GUI 重绘，不只更新内存 |
| 工具生命周期 | `tool.started/completed` | 对话区工具卡与工具记录 |
| Board delta | `board.changed` | Board 本地 revision 与 envelope revision 分离 |
| 全量校正 | `snapshot.changed` | 仅用于 final reconcile、gap、resync |
| 回合审计与崩溃恢复 | `turn.started/completed/interrupted/failed` | 不替代 message 事实 |

约束：

- `turn.started.input` 可以被前端用于临时回显，但持久用户消息只能来自 `message.added`。
- `item.delta` 不进入新生产路径；只保留一个协议版本的兼容解码。
- `application.event` 透明信封可以保留；hub 不 switch Application kind。
- `revision` 表达 snapshot-aligned 状态；`delivery_seq` 只由 hub 分配；`source_seq` 只指向已落盘事实。

### 2.4 前端 phase 状态机

```text
idle
  -> submitting
  -> accepted
  -> thinking
  -> streaming
  -> tool
  -> streaming
  -> finalizing
  -> idle | interrupted | failed
```

同一 phase 推导必须同时驱动：

- 对话尾 activity band；
- composer 底部状态；
- stop button；
- queued count；
- run phase 的动效与 aria 状态。

禁止一个位置写 `Thinking…`、另一个位置仍写“执行中”，也不允许 terminal 后残留 `Loading…`。

## 3. 当前差距

### 3.1 生产路径与旧兼容面仍有两套正文流语义

- 生产 `HostTurn` 路径直接返回 `RunHostTurn`。
- 只有 `HostTurn == nil` 的 fallback 才生成 `item.delta`。
- 生产正文实际走 Application `message.delta`。
- 历史方案与 GUI/TUI 仍保留 `item.delta` 命名和解码分支，形成本质重复。
- 目标不是同时产出两种事件，而是把 `message.delta` 定为唯一生产正文流；
  `item.delta` 最多保留一个协议版本的兼容解码。

证据：

- `boot/sessiondapp/sessiond_assembly.go`
- `application/conversation/stream_runtime.go`
- `contract/hub/timeline.go`
- `gui/frontend/dist/protocol.js`
- `tui/live_events.go`

### 3.2 `chat.changed` 更新状态但不重绘

`client-state` 正确应用 `chat.changed` 后，`app.js` 的 `renderIncremental` 没有对应分支，导致：

- running/queued 状态变化不显示；
- 运行中提交的输入被清空但排队条不出现；
- terminal 后 `Loading…`、停止按钮和“执行中”可能残留。

证据：

- `gui/frontend/dist/client-state.js`
- `gui/frontend/dist/app.js`
- `gui/frontend/dist/chat-view.js`

### 3.3 提交缺少稳定的前端确认与乐观回显

- `ConversationChatRequest` 没有 `client_msg_id`。
- `ChatReceipt` 不返回 queued / request / queue index。
- 前端提交成功后清除正文，只能等待后续 snapshot/event 证明它已进入对话或队列。

### 3.4 Todo/Task 冷恢复丢失

- 同会话第一轮写入 Todo，多个小时后 sessiond 换代。
- 新 sessiond 的 `TaskRegistry` 是空内存表。
- 会话目录没有 TaskRecord 模块，`todo_status` 因此返回空。

这不是“每轮清空”，而是 sessiond 冷重建后缺少领域状态恢复。

### 3.5 工具结果只有通用 JSON presenter

- `get_time` 的字符串结果带 JSON 引号显示。
- `todo_status` 在默认对话区显示对象 JSON。
- 通用详情应由轨迹 inspector 承担；主对话需要按工具语义渲染。

### 3.6 Board 刷新依赖偶然触发

普通工具已能刷新 Board，但 subagent 等生命周期仍可能导致额外整表刷新。最终要求每个领域事实只触发对应 Board，`persisted_seq` 与 `active_seq` 分离。

## 4. 明确不做

1. 不把模型、工具、队列或 L1 搬进 hub。
2. 不允许 hub 直接向前端伪造“已入队/已执行”。
3. 不把 L1 prompt/history 发送给 hub 或 frontend。
4. 不重新引入 hub event journal。
5. 不把 Board 或前端文本变成 Todo/Task 事实源。
6. 不为每个 token 写持久事件。
7. 不同时双写 `message.delta` 与 `item.delta` 两套生产事件。
8. 不通过删除 `.seelex`、重写 head 或清理用户数据掩盖恢复缺陷。

## 5. 实施方案

### P0：前端状态收口

| 步骤 | 改动 |
|---|---|
| 1 | `chat.changed` 在 running 与 terminal 两种方向都触发 chat controls、activity、queue 重绘 |
| 2 | 运行中提交增加 optimistic queue/pending user，收到权威事件后替换 |
| 3 | `ConversationChatRequest` 增加 `client_msg_id`，`ChatReceipt` 返回受理身份和 queued 状态 |
| 4 | 同一 phase 推导同时驱动 composer 和对话尾 |

验收：运行中提交后 100ms 内看到排队条；terminal 后 100ms 内 `Loading…` 消失。

### P1：统一 live event

| 步骤 | 改动 |
|---|---|
| 1 | 明确 `message.delta` 为唯一正文流事件 |
| 2 | 删除生产 fallback 对 `item.delta` 的生成 |
| 3 | GUI/TUI 仅保留一个版本的兼容解码 |
| 4 | `turn.started` 只负责生命周期与临时乐观状态，不生成持久 user message |
| 5 | 保持 `application.event` 为 hub 不透明信封，除非后续有明确收益再扁平化 |

验收：split 生产事件序列只出现 `message.added -> message.delta* -> tool.* / chat.changed -> terminal`。

### P2：请求提交快路径

默认保留 `conversation.chat` 语义准入。先测量：

- GUI submit 到 hub RPC 返回；
- hub 到 sessiond admission；
- admission 到首个 `chat.changed`；
- 首个 chunk 到 GUI 绘制。

只有当 sessiond admission RTT 是实际瓶颈时，才把 `turn.on`/新 `turn.submit` 扩展为 hub 提前受理：

- hub 只返回 `{routed, client_msg_id}`；
- sessiond 再返回 `chat.changed{phase: accepted|queued}`；
- 不把 hub 回执称为业务事实。

### P3：Todo/Task 持久化

- 新增 TaskRecord 领域 store，按 project/session 保存。
- 每次 todo/task 变更写 revision 与 persisted_seq。
- sessiond 启动先加载领域状态，再重放该水位之后的已提交工具事件尾部。
- Board 仍从 TaskRecord 与 Board facts 投影。

验收：创建 Todo/Task，强制 sessiond 换代，查询和 Board 均恢复同一内容。

### P4：工具结果 presenter

- 将主对话区工具详情改为可注册的 presenter。
- `get_time`：时间。
- `todo_status`：checklist。
- `task_add`：任务名、ID、created/duplicate。
- `read_file`、`grep_search`、`glob`、`bash`：结构化摘要。
- 未识别工具回退到通用 JSON；原始 JSON 继续只存在轨迹检查器。

### P5：Board 与团队收口

- 普通 Todo/Task 只刷新对应 Board。
- Subagent/Team 生命周期只刷新对应 Board。
- `team_close` 增加由 hub 执行的跨会话回收通道。
- teammate subsession 必须有真实最终输出；leader 代跑不能记作成员成功。

## 6. 测试用例

### 6.1 提交与排队

| ID | 场景 | 断言 |
|---|---|---|
| Q1 | 空闲会话提交一条输入 | 立即乐观显示；随后由 `message.added` 替换且不重复 |
| Q2 | turn 运行中提交一条输入 | RPC 快速返回；输入框上方出现排队条；状态显示 `1 排队` |
| Q3 | 连续排队三条 | 顺序稳定；recall/reorder 后与后端 `input_queue` 一致 |
| Q4 | queued item 被提升 | 排队条消失；用户消息只出现一次 |
| Q5 | terminal `chat.changed(running=false)` | `Loading…` 消失、stop 隐藏、状态回 `就绪` |
| Q6 | 提交失败 | 正文不清空，显示可理解错误 |

### 6.2 流式与事件协议

| ID | 场景 | 断言 |
|---|---|---|
| S1 | stub engine 输出 A，暂停 300ms，输出 B | 回合完成前观察到至少两次正文增长 |
| S2 | split 进程链路 | 事件顺序为 message added -> delta -> terminal；`item.delta` 不出现在新生产路径 |
| S3 | assistant 占位存在但 `message.delta` 先到 | delta 不丢、不触发完整 snapshot storm |
| S4 | delivery_seq 出现缺口 | hub replay 补齐；补不齐才 resync |
| S5 | snapshot revision 高于事件 | 只丢弃 snapshot-aligned 的旧事件，不丢当前 request 的流式正文 |
| S6 | turn terminal | 最后一个 delta 先落 GUI，再 idle |

### 6.3 前端阶段与渲染

| ID | 场景 | 断言 |
|---|---|---|
| U1 | phase=thinking | 对话尾显示 Thinking；composer 显示等待模型 |
| U2 | phase=streaming | 对话尾显示接收中；正文持续增长 |
| U3 | phase=tool | 显示具体工具名或 Loading tool，不伪造正文 |
| U4 | phase=finalizing | 不再显示正在接收 token |
| U5 | terminal | 所有 running 动效收口，不残留 aria-busy |
| U6 | 工具展示 | `get_time` 无 JSON 引号；`todo_status` 显示 checklist；原始 JSON 在轨迹中 |

### 6.4 Todo/Task 冷恢复

| ID | 场景 | 断言 |
|---|---|---|
| T1 | 创建 todo/task 后结束 turn | 领域 store 写入 revision 与 persisted_seq |
| T2 | 强制终止 sessiond | hub 下次访问拉起新 sessiond |
| T3 | 新 sessiond 查询 | todo_status 返回原顺序与状态 |
| T4 | WorkBench 重开 | Todo/Task Board 与持久状态一致 |
| T5 | 连续两次重启 | ID、顺序、状态、批次不漂移 |

### 6.5 跨进程实机

| ID | 场景 | 断言 |
|---|---|---|
| C1 | 启动 GUI `-topology=split` | 进程树同时有 GUI、hub、sessiond |
| C2 | 长会话多轮 | 每轮都有 hub/sessiond；不退回 mono |
| C3 | 长时间空闲后再提交 | sessiond 可换代；会话正文与 Todo/Task 均可恢复 |
| C4 | subagent/teammate | 子进程与主进程事件归属正确；Board 独立刷新 |

## 7. 验证门禁

每批先跑精确测试，并把输出写文件：

```powershell
go test ./boot/sessiondapp -run 'Stream|HostTurn|Queue' -count=1 *> sessiond-live.log
go test ./application/assembly/integration -run 'Chat|Delta|Board|Task' -count=1 *> app-live.log
node --test gui/frontend/dist/protocol.test.mjs gui/frontend/dist/client-state.test.mjs gui/frontend/dist/queue-edit.test.mjs *> gui-live.log
Select-String -Path *.log -Pattern 'FAIL|panic|Error'
```

阶段完成后运行：

```text
gofmt -l .
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./... -count=1 -timeout=600s
node --test gui/frontend/dist/*.test.mjs
```

日志持续重定向到文件，只把失败摘要读回上下文。

## 8. 验收定义

全部满足才可宣称收口：

1. 运行中提交不丢输入，队列即时可见。
2. terminal 后所有 loading/stop/running 状态及时收口。
3. 正文在回合结束前增量出现。
4. split 生产路径只剩一个正文流语义。
5. Todo/Task 跨 sessiond 重建恢复。
6. 工具默认展示语义化结果，原始 JSON 只在检查器。
7. hub 无 event journal，无跨会话热路径全局锁。
8. 全量 Go/Node 测试与 Computer Use 场景通过。
9. 交付列出删除的重复路径、唯一新 owner 和结构门禁证据。

## 9. 交付说明模板

交付报告必须先用事实表列出：

- 新增/修改的 DTO、port、interface；
- 删除的重复实现；
- 事件序列与进程路径；
- 每项测试及日志文件；
- 未完成项与风险。

可以在最后增加一段“寓言摘要”，但不能替代上述事实：

> 厨房（sessiond/L1）做菜，传菜口（hub）只传菜，餐桌（frontend）先摆好客人的点单。
> 过去有两条传菜路线，菜名还不一样；现在只保留一张菜单、一个传菜口，并确保客人不需要等整桌菜做完才看见自己的点单。

## 10. 建议预算

建议总预算 `450k tokens`：

| 阶段 | 预算 |
|---|---:|
| P0 前端状态与队列 | 60k |
| P1 live event 统一 | 100k |
| P2 准入测量与可选 hub ack | 40k |
| P3 Todo/Task 持久化 | 100k |
| P4 工具 presenter | 50k |
| P5 团队/Board 与实机复测 | 60k |
| 异常与回滚预留 | 40k |

