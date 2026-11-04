# 事件语义映射（T5）

## 1. 权威边界

线上事件的封闭词表以 [`contract/hub/hostevents.go`](../../contract/hub/hostevents.go)
为准；进程内 UI 事件以 [`kernel/event/hub.go`](../../kernel/event/hub.go) 为准。
两者不是同一张词表，也不要求逐项相同：

- `HostEvent` 是跨进程事实，必须能落盘、重放和重建；
- kernel event 是进程内快照轨的增量通知，用于组合根内的 GUI/TUI reducer；
- 前端唯一解释 `port.Push` 的入口是 `driver/boardview.EventOfPush`；
- gap 的唯一判据是 `driver/boardview.IsGapPush`。

## 2. 已上线映射

| kernel/事件来源 | 线上事实 | 结论 |
|---|---|---|
| `message.delta` | `HostEventItemDelta` / `item.delta` | 在线；载荷为回合增量。 |
| `interaction.opened` | `HostEventApprovalOpened` / `approval.opened` | 在线；审批投影与 durable busy 事实同源。 |
| `interaction.closed` | `HostEventApprovalClosed` / `approval.closed` | 在线；结案事实必须落盘。 |
| 子代理工具活动 | `host.subsession.progress` | 在线但不进 `HostEvent` 时间线；只更新会话摘要投影。 |
| 后台作业起止 | `job.started` / `job.finished` | 在线；由宿主生成，用于 durable busy 恢复。 |
| 回合起止 | `turn.started` / `turn.completed` / `turn.interrupted` / `turn.failed` | 在线；由 sessiond 生成并先 `host.append` 后推送。 |

`turn.*` 不是从 kernel event 字符串反推出来的：受理回执只表示 accepted，
真实起止以线上事实为准（D16）。

## 3. 仅进程内快照/界面轨

| kernel kind | 处理 |
|---|---|
| `snapshot.changed` | 进程内刷新通知；跨进程读面走 `session.snapshot`。 |
| `message.added` | 快照/历史行事实；不另造 HostEvent。 |
| `tool.started` / `tool.completed` | 快照内工具状态；不直接上线为 HostEvent。 |
| `subagent.changed` | 会话索引/快照投影；不另建时间线事件。 |
| `subagent.tool.started` / `subagent.tool.completed` | 进程内子代理详情；split 的在线进度使用 `host.subsession.progress`。 |
| `runtime.changed` | 运行读数；由快照读取。 |
| `chat.changed` | 进程内权威聊天运行态；不用于跨进程推断 turn 起止。 |
| `worktable.changed` / `task.changed` | 快照/面板读数；不进入 host 时间线。 |
| `team.changed` | 面板缓存失效通知，revision=0。 |
| `teammate.tool.started` / `teammate.tool.completed` | 员工详情实时区；不落 HostEvent 时间线。 |
| `compaction.progress` | 过程通知；持久事实是压缩记录，当前不新增 HostEvent。 |
| `view.session.changed` / `sessions.changed` | 进程级 UI 对齐通知。 |
| `error` / `resync.required` / `app.exit_requested` | 前端本地控制面，不是会话事实。 |

## 4. 前端一致性

TUI、GUI、headless 都必须：

1. 只调用 `boardview.EventOfPush(push)` 解释业务 kind/payload；
2. 保留 `Seq` 与 `DeliverySeq`，不得只透传其中一个；
3. 只调用 `boardview.IsGapPush(push)` 判断重同步；
4. 只把统一投影包装成各前端自己的事件类型，不重新解析 `HostEvent`。

一致性用例：

- `gui/event_projection_consistency_test.go`
- `tui/event_projection_consistency_test.go`
- `headless/event_projection_consistency_test.go`
- `test/event_projection_gate_test.go`

新增 HostEvent kind 时必须同步 `contract/hub` 的词表、落盘/重建语义和本映射表；
新增前端私有 kernel kind 只更新本表的进程内分区，不得冒充线上事实。
