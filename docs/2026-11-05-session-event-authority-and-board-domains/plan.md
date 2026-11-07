# Session 单一事件源与领域 Board 拆分方案

> 状态：**已实现（v20）**。当前事实以本文、`implementation-record.md`、代码与测试为准；
> hub 不再把 `host.append` 全局事件库作为目标事实源。
>
> 变更类型：主类型为 `refactor!`，不是单纯 `fix` 或 `feat`。
> 其中“去掉逐分片持久化与全局锁竞争”属于 `fix`，“拆分领域 Board”属于 `feat`，
> 但整体改变事件所有权、持久化语义和前端 wire，必须按破坏性重构管理。
>
> 日期：2026-11-05
>
> 阅读提示：本文保留历史方案中的 `item.delta` 命名。当前收口口径以
> [goal.md](goal.md) 为准：新生产路径只使用 Application `message.delta` 表达正文流；
> `item.delta` 最多保留一个协议版本的兼容解码，不得双写。

## 0. 结论

目标不是新造“会话事件库”，而是复用 sessiond 已经拥有的 message/event 写入链：

1. 正式回合用既有的 `AppendTurnConversation` /
   `CommitWriter.WriteMessages` 写 message 事件行。
2. 长回合用既有的 `AppendDraftSnapshotWorkspace` 写未发布草稿尾；它已经按
   transcript seq 续号，但不推进 message head。
3. 回合收尾仍由既有 pending-tail / message head 语义把草稿提升为已发布事实。
4. 前端实时返回走独立的快路径：请求使用 L1 装配结果后，执行结果立即进入实时
   event lane，不等待 draft/message 落盘。
5. 恢复链独立运行：`request -> L1 -> draft -> messages`，持久事实只负责恢复、
   重连、分页和审计，不阻塞当前前端显示。
6. hub 不再保存事件、不再分配持久事件 seq，只负责路由、租约、观察者扇出和
   gap/resync 通知。
7. `WorkTable` 从“后端统一聚合 owner”降为前端组合视图；后端拆成 `TodoBoard`、
   `TaskBoard`、`SubagentBoard`、`TeamworkBoard`，每个 board 使用自己的串行保护。

一句话：**前端直接消费 L1 之后的执行结果；事实只有一个恢复来源——sessiond 自己写的
会话 message/event 存储。hub 只转发实时结果，不另记一份。**

## 1. 现状核对

### 1.1 已经存在的事实写入链

| 路径 | 当前职责 | 证据 |
|---|---|---|
| sessiond 直跑回合 | `EngineTurnRunner` 调用 `AppendTurnConversation`，把 user/assistant 投影为 message 事件行 | [sessiond_assembly.go](../../boot/sessiondapp/sessiond_assembly.go)、[turn_rows.go](../../store/turn_rows.go) |
| 应用层回合 | `TurnStoreCommitApplication` 调 `CommitWriter.WriteMessages`，写 transcript 事件行 | [turn_store_commit.go](../../application/conversation/turn_store_commit.go)、[commit_writer.go](../../store/commit_writer.go) |
| 长回合草稿 | 每 5 秒把尚未快照的 transcript 后缀写进 message 草稿尾，不推进发布点 | [session_draft_snapshot.go](../../application/assembly/session_draft_snapshot.go) |
| 草稿恢复/发布 | pending-tail 在基座连续时显式恢复并发布；断裂时只报告，不静默提升 | [pending_tail.go](../../store/pending_tail.go) |
| 工具调用 | `ToolHookBridge` 把 tool call/result 写入 transcript，再由上述 message/草稿链持久化 | [projection.go](../../application/execution/toolhooks/projection.go) |

因此不需要新增“第二事实库”。本次应当**删除** hub 的独立事件持久化；上述既有写入
只承担恢复链，实时通知走独立的 L1 后快路径，不等待它们完成。

但这里有一个必须先补的现有接线缺口：sessiond 的 host 直跑路径目前由
`EngineTurnRunner` 收尾调用 `AppendTurnConversation`，只落 user/assistant 两行；
`ToolHookBridge` 会把 tool call/result 放进同一 Application 的 transcript，而
`AppendDraftSnapshotWorkspace` 的 5 秒循环主要接在 Application 的回合链上。
因此 host 直跑路径必须先复用同一条草稿/message 提交链把 transcript 后缀落盘，
不能从“内存里已有 tool 行”直接假定它已经是事实。

修正方式不是新增 event writer，而是把 host 直跑路径接到已有的：

- `AppendDraftSnapshotWorkspace`：在工具边界/长回合写出未发布草稿尾；
- `TurnStoreCommitApplication` 或共享的 message commit：回合收尾提交正式行。

board 通知的前端快路径可以在 tool hook 完成时立即发出；正确性依赖同一工具边界随后
完成的既有 draft/message 写入。串行工具进入下一个工具前必须等这个边界写入完成，
但不需要等前端读取磁盘。

### 1.2 当前需要淘汰的路径

现在 sessiond 会把 turn、工具、board、runtime 等事件统一包装成 `host.append` 发给
hub。hub 先把它们写进 `framework-events.json`，再扇出：

- [hostappend.go](../../application/hub/hostappend.go) 是当前唯一
  persist-then-publish 实现。
- [hub_journal.go](../../boot/hubapp/hub_journal.go) 是 hub 侧的
  `hostEventJournal`，持有所有会话共用的一把 `j.mu`。
- [sessiond.go](../../boot/sessiondapp/sessiond.go) 把所有 `application.event`
  继续送进同一条 `host.append`。

问题不在“事件出现在实时通道”，而在“同一份内容被 hub 再持久化一次”，并且高频派生
通知也走了持久事实链。

### 1.3 WorkTable 的现状

当前 `WorkTable` 是 sessiond 后端的统一聚合投影，合并：

- plan；
- task；
- todo；
- subagent；
- async job；
- 批次头与子代理树。

它通过 `worktable.changed` 下发，并通过 publisher 做 latest-wins 汇聚：

- [application/execution/table](../../application/execution/table/README.md)
- [kernel/worktable](../../kernel/worktable/README.md)

问题不是投影函数本身，而是**展示聚合被当成了后端领域 owner**。todo、task、subagent
的生命周期、锁和更新频率不同，却共享一张后端表和一个刷新信号。

## 2. 锁的定位：旧锁如何消失，保留什么

这一节记录**改造前事实**与**目标状态**，不能把改造前的锁继续写成目标设计。

### 2.1 `hostEventJournal.mu`：随事件库一起删除

旧实现像全城只有一个收费站：所有 sessiond 的事件都要先经过 hub 的
`hostEventJournal.mu`，再找到对应会话的 `last` seq，最后写同一份 repository。

这把锁保护的是：

- hub 进程内所有会话共用的 `last` seq 缓存；
- “取上一条 seq → 计算下一条 seq → 写事件”这段复合操作；
- hub 事件库写入与其它 repository 操作之间的互斥。

目标状态中，这个类和这把锁都应删除。sessiond 已经把事件写进自己的 message/draft
链，hub 不再持有事件账，也就不需要保护它。

### 2.2 `jsonRepository.mu`：退出事件热路径，但不等于所有锁都消失

旧路径中，`AppendFrameworkEvent` 会拿 `jsonRepository.mu`，所以 hub 替所有会话写
`framework-events.json` 时存在跨会话串行。删除 hub 事件库后，这条竞争消失。

需要区分：

- `CommitWriter.WriteMessages` 最终进入 `writeCommitLayout`，message 写入使用
  `storeEngine` 的**会话 + 模块锁**，不是靠全局 `repository.mu`；
- `repository.mu` 仍可能保护删除、迁移、全量重写等不适合并发的整文件管理操作；
- 完全取消所有文件保护是不安全的，因为两个写者同时改同一个文件仍会撕裂。

目标不是“没有锁”，而是：

1. 事件热路径上不再出现 hub 的跨会话 repository 锁；
2. sessiond 的 message 写入只锁自己的会话和模块；
3. 全局设置写入只锁设置 owner；
4. 整文件管理操作保留低频、明确边界的锁。

### 2.3 `Fanout.mu`：需要拆成每会话 event lane

`Fanout.mu` 不写盘，它保护：

- 每个会话的下一 delivery seq；
- 每会话重播环；
- 观察者注册后的投递队列；
- 同一会话的入队顺序。

现在所有会话都在这一个广播台取号。目标应改为“一辆车一条车道”：每个活跃会话有
自己的 lane actor，lane 内部独占该会话的 seq、replay ring 和 watcher 集合；全局只
保留一张很短的 `session_id -> lane` 注册表锁。

## 2.4 社交平台广播机制调研

社交时间线的两种经典策略：

| 策略 | 做法 | 优点 | 代价 |
|---|---|---|---|
| 写时扩散 fan-out on write | 发布时把内容写入每个关注者的 home timeline / 收件队列 | 读取快；在线用户直接拿现成序列 | 粉丝越多写成本越高，热点账号会打爆 fanout |
| 读时扩散 fan-out on read | 发布只写作者自己的源流；读取时合并关注对象的内容 | 写入便宜；容纳大 V 和冷用户 | 读取时聚合成本高，延迟和复杂度上升 |
| 混合 | 普通账号写扩散；高粉丝账号读时合并；离线用户按需重建 | 兼顾热读与热写 | 规则和状态更复杂 |

公开案例：

- Twitter 的经典 timeline 设计把普通推文通过 Fan Out Service 写入关注者 home
  timeline；对拥有数百万关注者的账号，则避免全量 fanout，改为读取时合并。
  参考：[System Design Primer: Twitter timeline](https://github.com/donnemartin/system-design-primer/blob/master/solutions/system_design/twitter/README.md)。
- Facebook 的 TAO 论文明确采用“尽量拉取，而不是推送”的读优化路径，用缓存和
  read-mostly 设计承接社交图的大量读取。
  参考：[TAO: Facebook’s Distributed Data Store for the Social Graph](https://www.usenix.org/conference/atc13/technical-sessions/presentation/bronson)。

放到 Seelex：

| 场景 | 选择 | 原因 |
|---|---|---|
| 当前在线观察者的流式文本、工具状态、board delta | 写时扩散到在线 watcher 队列 | 单会话观察者很少，保序和低延迟优先 |
| 离线恢复、重连补历史、旧批次 board | 读时扩散，从 sessiond message store 拉取 | 源事实只存一次，不按客户端复制历史 |
| 大会话的完整 board snapshot | 先发 revision invalidation，再按需拉 | 避免把大对象复制进每个 watcher 队列 |
| 全局设置更新 | 中央版本化发布，按 scope 定向通知 | 不是每个会话都重复持久化同一份设置 |

因此结论是**混合扩散**：

- 小、热、要求实时的增量：写扩散；
- 大、可重建、历史/恢复数据：读扩散；
- 高观察者数或大 payload：发失效信号 + 拉取，而不是广播完整副本。

## 2.5 Hub 写入口与设置范围盘点

当前 hub 自己写 store/持久状态的地方只有以下几类：

| 写入 | 当前 owner | 目标处理 |
|---|---|---|
| `lease_epoch` acquire/renew/release | hub + store lease | 保留在 hub，这是跨会话仲裁 |
| session index | hub 内存派生索引 | 保留；重启从 message head/metadata 重建 |
| `framework-events.json` | hub event journal | **删除** |
| workspace 写操作后的 `workspace.changed` 审计 | hub 写 journal | 改为 sessiond 在自己的会话事实流中记录 |
| 孤儿审批处置账本 | hub + `store/decision` | 保留；这是人工决策审计，不是会话正文事件 |
| edit/fork 子会话快照 | hub `EditForker` | 暂时保留，因为 D11 禁止父 sessiond 写子会话；单独评审是否改为专用 fork service |
| endpoint / lock / stateDir 文件 | hub 装配层 | 保留 |

其余大部分操作只是转发给目标 sessiond：

- `policy.*`：权限档、Effort、Reasoning Effort、Loop Limit、release window、plugin、
  role permission/account/inheritance/SSH；
- `account.*`：账号新增、删除、选择、窗口；
- `workspace.*`：工作区创建、绑定、文件写、环境设置；
- `work_item.*`、`schedule.*`、`queue.*`、`conversation.*`；
- `ssh.*`、`media.*`；
- `session.fork/delete/archive/meta`。

当前设置写入的粒度可以分为：

| 范围 | 当前设置 |
|---|---|
| session | `switch.full_access`、`switch.permission_tier`、角色权限向量/账号/继承/SSH、SSH 环境、workspace 绑定 |
| process/sessiond | `switch.effort`、`switch.reasoning_effort`、`switch.loop_limit`、release window、plugin |
| global/config | 账号配置、搜索/MCP 配置、默认模型/限额和跨会话静态配置（由启动配置与 sessiond 装配读取） |
| human audit | 孤儿审批处置账本、工作区写审计 |

当前 wire 口径统计：

- `policy.write` 有 13 个写 op：权限档、Effort、Reasoning Effort、Loop Limit、release
  window、plugin，以及 6 个 `role.set_*`；
- `account.*` 有 4 个改变状态的操作：upsert/delete/select/window；
- `workspace.write` 有 8 个 mutation op：create/bind/unbind/write_file/set_env/
  delete_env/default_env/create_batch。

这些操作当前都先由 hub 路由到目标 sessiond；hub 本地不应保存第二份设置状态。

目标设置流：

```text
sessiond 启动
  -> 从 hub/config 取得全局 SettingsSnapshot(version)
  -> 保存为本地只读快照并应用到该进程

用户修改设置
  -> hub 校验 scope
  -> global: 更新全局 owner，通知所有活跃 sessiond
  -> project: 只通知该项目下的 sessiond
  -> session/role: 只通知目标 sessiond
  -> sessiond 应用后返回 applied_version/ack
```

sessiond 不应该把“本进程用了什么设置”反向写成新的全局事实。它是设置的消费者，
只在自身生命周期内持有一份带版本号的 materialized snapshot。

## 3. 目标边界

| 事实/动作 | 唯一 owner | hub 的职责 |
|---|---|---|
| 会话正文、tool call/result、pending draft、message head | sessiond + store 的既有 message 链 | 不读、不写、不复制 |
| 事件 seq | sessiond 的 message store 分配 | 不用另一个持久 seq 冒充事实 seq |
| 回合运行状态 | sessiond Application / Runtime | 接收状态通知并转给观察者 |
| Todo/Task/Subagent/Teamwork 投影 | sessiond 内各自 board owner | 只扇出 board notification |
| 会话索引、租约、路由、LRU | hub | 唯一 owner |
| 当前前端选中会话、滚动位置 | frontend | 不持有 |

边界不变式：

1. sessiond 是会话事件唯一写者。
2. hub 不拥有任何会话事件正文或持久事件库。
3. 实时通知可以先于 message 写入完成，但串行工具推进前必须补齐本边界的 draft
   写入确认。
4. 前端看漏通知时，从 sessiond 的 message 事件源或 board snapshot 恢复，不从 hub
   找“第二份历史”。
5. 所有 board 都是派生视图，不能反向成为 todo/task/subagent 的业务事实源。

## 4. 事件分类

后续代码与文档必须区分两类东西，不能再用一个模糊的 `event` 同时称呼它们。

### 4.1 持久会话事件

写入 sessiond 对应会话的既有 message/event 存储：

- user input；
- assistant/LLM 行；
- tool call；
- tool result；
- 必要的内部结构事件（如果现有结构事件链已经是其 owner，则继续使用原链）；
- 长回合的 pending draft 后缀；
- 回合收尾后进入 message head 的正式事件行。

这些事件拥有持久 `seq`、`message_id`、`task_id`、`commit_id`，并构成恢复、分页、
fork、board 重建的唯一来源。

### 4.2 易失实时通知

不写入事件库：

- `item.delta`；
- `runtime.changed`；
- `board.changed`；
- `subagent.progress`；
- `gap` / `replay` / `synced`；
- 其他纯 UI 刷新信号。

这些通知只负责“让当前在线前端尽快看到变化”，可由 sessiond 从内存状态或已提交
message 行投影出来。丢失后应：

- 读 `session.snapshot` / board snapshot；或
- 从 message event source 按持久 `source_seq` 补读。

### 4.3 `item.delta` 的特殊规则

模型 token/chunk 不是事实，只有最终 assistant message 或周期性 draft 行是事实。

- 流式 chunk 可以直接实时推送；
- 不要求每个 chunk 都写入 message store；
- 长回合由既有 5 秒 draft snapshot 提供恢复能力；
- 回合结束时由既有 message commit 形成权威 assistant 行。

### 4.4 L1 双路径

这里的 L1 是 provider 上下文装配的进程内派生快照，不是“答案缓存”。一次请求完成
L1 装配后，后续分成两条互不阻塞的路径：

```text
req -> L1 -> draft -> messages               (恢复事实路径)
req -> L1 -> return frontend                 (实时显示路径)
```

实际模型/工具执行发生在 `L1 -> return frontend` 这条路径中；L1 负责提供已装配的
上下文前缀，不是答案缓存。恢复路径由同一 L1 结果产生 draft/message 行，不反向
阻塞前端返回。

约束：

- 前端路径不读取 message head，不把“消息已提交”作为显示前置条件。
- 恢复路径不反向阻塞前端路径；draft 写入可以在后台执行。
- tool 边界是例外：串行工具下，本工具的前端终止事件必须先进入 hub 的会话 lane，
  随后本工具边界的 draft 写入必须在下一个工具开始前完成。
- 回合结束状态必须同时晚于“最后一条可见内容/终止事件进入 hub lane”和“最后边界
  draft/message 提交完成”；不能出现 sessiond 已 idle、前端还在等最后一条事件，
  或前端已看完、恢复链还悬着未提交的状态。
- 等待对象是 hub lane 的“已接收/已排序”确认，不是所有慢客户端的渲染 ack。慢客户端
  通过 gap/resync 恢复，不能让一个卡住的 UI 阻塞整个工具链。

这样既保留低延迟，也避免将一个正常回答拆成成百上千次持久写入。

## 5. Board 领域拆分

### 5.1 目标模型

| Board | 已有事实源 | 负责的派生视图 | 不再负责 |
|---|---|---|---|
| `TodoBoard` | `kind=todo` 的 TaskRecord / todo 工具事件 | todo 行、顺序、状态、批次 | task/subagent 状态 |
| `TaskBoard` | task/plan 记录与 async job 事件 | task 行、依赖、plan 节点、后台执行行 | todo 的索引语义、子代理树 |
| `SubagentBoard` | subagent tree、spawn/terminal/progress 事件 | 节点、父子关系、运行状态、工具过程 | teammate 工作项与团队审计 |
| `TeamworkBoard` | teamwork plan/jobs/audit | 里程碑、工作项、队伍、审计 | main session 的普通 todo/task |

`WorkTable` 不再是后端 owner，只保留为 GUI/TUI 的**组合展示模型**：

```text
TodoBoard snapshot ────┐
TaskBoard snapshot ────┼─> frontend WorkTableView
SubagentBoard snapshot ┘
TeamworkBoard snapshot ─> 独立看板
```

首期可把 plan 继续归在 `TaskBoard` 内，因为它是任务图的一种行类型；等 plan 出现
独立写入、生命周期或并发边界时再单独拆 `PlanBoard`。

### 5.2 每会话每个 board 的保护

推荐使用 `internal/actor` 的 mailbox actor，而不是给单个复合 struct 增加更多互斥锁。

每个 board actor 独占：

- `session_id` / `board_kind`；
- `active_batch_id`；
- `active_seq`；
- `revision`；
- 当前行快照；
- 已应用 persist `source_seq` 与幂等键；
- latest-wins 发布器。

actor 的命令类型只做三件事：

1. `Apply(fact)`：应用 transcript 中已经发生的 tool call/result 或 board source fact；
2. `Snapshot()`：返回深拷贝/不可变视图；
3. `Close()`：排空尾部并退出。

actor 内不得做磁盘 I/O、网络调用或等待 UI。message 写入在 actor 之外完成；actor
可以先消费内存 transcript 事实供前端实时显示，但必须把“前端可见状态”和
“已持久恢复状态”分开记账。

### 5.3 `worktable.changed` 的新语义

旧 `worktable.changed` 由统一表刷新产生，可能跟任意 `runtime.changed` 一起出现。
新语义改为：

```text
todo/task/subagent 相关工具完成
  -> 对应 tool call/result 进入 transcript
  -> board actor 应用该事实
  -> 只发布受影响的 board.changed 到前端
  -> 在串行工具屏障内完成既有 draft snapshot 写入
```

因此：

- `todo_add` / `todo_update` 只触发 `TodoBoard`；
- `task_add` / `task_complete` / `task_failed` 只触发 `TaskBoard`；
- subagent 生命周期只触发 `SubagentBoard`；
- team 操作只触发 `TeamworkBoard`；
- 普通 assistant token、`runtime.changed` 不触发 WorkTable 刷新。

前端如果需要旧版统一工作台，收到各个 `board.changed` 后只在本地重新组合
`WorkTableView`，不再要求 sessiond 发一张全量 `worktable.changed`。

### 5.4 Board 事件契约

建议使用一个公共信封、按 board 分发，而不是四个几乎相同的线上方法：

```go
type BoardKind string

const (
    BoardTodo     BoardKind = "todo"
    BoardTask     BoardKind = "task"
    BoardSubagent BoardKind = "subagent"
    BoardTeamwork BoardKind = "teamwork"
)

type BoardChanged struct {
    SessionID string    `json:"session_id"`
    Board     BoardKind `json:"board"`
    BatchID   string    `json:"batch_id,omitempty"`

    // Revision 是本 board actor 的显示修订。
    Revision uint64 `json:"revision"`
    // ActiveSeq 是本 board 已应用到当前批次的最大 transcript seq。
    // 它可能尚未进入 message head，不能当成“已持久”。
    ActiveSeq uint64 `json:"active_seq"`
    // CauseSeq 是触发本次变化的 transcript seq。
    CauseSeq uint64 `json:"cause_seq,omitempty"`
    // PersistedSeq 是本 board 已确认写入 existing draft/message 链的最大 seq。
    // 0 = 当前通知只用于前端实时显示，恢复仍以 board snapshot/message replay 为准。
    PersistedSeq uint64 `json:"persisted_seq,omitempty"`
    // CauseToolCallID 为空表示不是工具触发（例如恢复后的初次投影）。
    CauseToolCallID string `json:"cause_tool_call_id,omitempty"`

    // Mutation 为 upsert/remove/reset；Rows 只为受影响行，不发送整张 WorkTable。
    Mutation string          `json:"mutation"`
    Rows     json.RawMessage `json:"rows,omitempty"`
}
```

约束：

- `CauseSeq > 0` 表示这次变化有明确工具/结构来源。
- `PersistedSeq > 0` 才表示该来源已经进入可恢复的 draft/message 链。
- 前端可先应用 `CauseSeq`，恢复时以 `PersistedSeq`、board snapshot 和 message replay
  对齐；不能把 `ActiveSeq` 当成 durable seq。
- 初次装载或 gap 后的重新对齐使用 board snapshot，不伪造增量。
- `ActiveSeq` 不能替代 message store 的持久 seq；它只是前端当前 board 的投影水位。

### 5.5 批次规则

- `active_batch_id` 由当前 chat request / task request 指定。
- `active_seq` 是当前批次已应用到 board 的最大 source seq。
- 旧批次不维护独立事件流；按需从 message event source 回放并构建。
- 当前“全部批次 + 早期任务置底”的展示策略可以保留，但它属于读取/组合策略，
  不再写成后端统一 WorkTable 的持久事实。
- board snapshot 是派生缓存，不是权威事件源。若持久化只能作为可丢弃 checkpoint，
  并必须带 `source_seq` 以支持校验和重建。

## 6. 方案对比

| 维度 | 方案 A：只删 hub 事件库 | 方案 B：单一 message 源 + 领域 actor Board | 方案 C：保留统一 WorkTable，只换 per-board mutex |
|---|---|---|---|
| 事件源 | 单一度提高，但 board 仍统一 | 单一 message/event 源 | 单一度提高，但后端聚合 owner 不变 |
| 写热点 | 去掉 hub append 锁，fanout 仍全局 | 去掉 hub append；每会话 event lane 分流 | 写热点下降，board 刷新仍互相耦合 |
| 领域边界 | 不变 | todo/task/subagent/teamwork 清晰 | 仅锁拆开，状态和刷新路径仍耦合 |
| 前端改动 | 小 | 中；WorkTable 变为组合视图 | 小 |
| 可测试性 | 中 | 高；可按 board 与 source seq 单测 | 中 |
| 迁移成本 | 中 | 高，但可分批 | 中高，且容易形成“假拆分” |
| 最终形态 | 过渡方案 | **推荐** | 不推荐作为终态 |

推荐 **方案 B**。最大风险是 wire 和前端 reducer 迁移；因此必须先落契约和红测，
再分批切 board，不能在一个提交里同时删旧存储和重写所有 UI。

## 7. 并发模型选择

| 维度 | 每 board 一把 mutex | 每 board 一个 actor |
|---|---|---|
| 串行保证 | 依赖调用方不漏锁 | mailbox 天然单消费者 |
| 事件顺序 | 需额外维护 | 入队顺序即处理顺序 |
| 关闭语义 | 需自行标识 closed | 复用 `internal/actor` 的 done/Wait |
| 可观测性 | 锁等待需另测 | mailbox 深度和命令类型可直接观测 |
| 成本 | 代码少 | 每 board 一个 goroutine |
| 推荐 | 低风险小改可临时用 | **目标实现** |

actor 只保护投影状态，不能把真实 task/todo/subagent 状态复制进 board actor。业务事实仍
由原 owner 写，board actor 只保存可丢弃的显示快照。

## 8. Hub 事件通道改造

### 8.1 删除持久库

目标删除：

- `hostEventJournal`；
- `framework-events.json` 作为 hub 事件轨；
- `AppendHostEvents` 中的 journal 阶段；
- hub 启动时从事件库恢复 open turn 的逻辑。

`host.append` 若暂时保留，只能作为**兼容期实时发布方法**，不得写盘；新协议建议新增
`host.event.publish`，并在协议大版本升级后退役旧名。不得把旧名称保留成实际持久化
行为。

### 8.2 恢复 uncommitted / interrupted

恢复依据改为 sessiond 自己已有的 message 语义：

1. 读 message head 与 pending tail；
2. pending tail 可恢复且基座连续 → 按既有显式恢复入口发布；
3. pending tail 断裂或不连续 → 标记 interrupted / failed，不伪造成功；
4. 新 sessiond 完成检查后再注册并报告当前 turn/job/approval 状态。

hub 只接收最终状态通知，不扫描 `framework-events.json`。

### 8.3 重连补播

新增只读面：

```text
session.events
  params: {session_id, after_seq, limit, kinds?}
  result: {session_id, events[], next_after_seq, has_more}
```

它由目标 sessiond 从既有 message/event 存储读取；实现应复用
[`LoadEventRangeWorkspace`](../../store/sessionstore.go) 那类已有范围读，不新写一套
事件文件扫描器。hub 只转发请求，不持久化。

前端策略：

- 在线事件按 `delivery_seq` 排序应用；
- 持久事件携带 `source_seq`；
- 发生 gap 或 hub 重启时，前端凭最后已应用的 `source_seq` 调用 `session.events`
  补读，必要时再拉 board snapshot；
- `item.delta` 不通过 `session.events` 补播，最终 assistant message 是恢复依据。

### 8.4 Fanout 分片

当前 `Fanout.mu` 同时保护“会话序列”和“观察者注册表”，导致所有会话在同一个取号机
前排队。目标改为“会话频道 actor + watcher 登记”：

- 一个只保护 `session_id -> event lane` 注册表的短锁；
- 每会话一个 event lane actor，独占 seq、重播环和观察者队列；
- board notification 与普通实时事件进入同一会话 lane，保持该会话内顺序。

event lane actor 的 mailbox：

```go
type laneCommand struct {
    kind    uint8 // publish / watch / unwatch / snapshot / close
    event   LiveEvent
    watcher Watcher
    reply   chan any
}
```

生命周期：

```text
observer.register
  -> registry 找到/创建 session lane
  -> lane.watch(session, observer, bounded sink)

sessiond live publish
  -> registry 找到 lane
  -> lane.mailbox <- publish(event)
  -> lane 独占分配 delivery_seq
  -> lane 把同一个不可变 payload 投给 watcher channel

observer.unregister / connection close
  -> lane.unwatch(observer)

无 watcher 且 replay window 为空
  -> lane 可回收
```

每个 watcher 都有自己的有界 channel 和 gap 状态。一个慢前端只会把自己的队列塞满，
不会持住其它会话，也不会持住同会话的其它 watcher。

扩散策略采用混合模式：

- `item.delta`、`tool.*`、`board.changed` 等小增量：写扩散到当前 watcher队列；
- 历史补齐和旧 board：读扩散，从 message store 按 `source_seq` 读取；
- 大 board 快照：lane 只发 `snapshot.invalidated{session, board, revision}`，前端按需
  拉取，避免把大对象复制给每个 watcher；
- 没有 watcher 时：不投递、不保留长历史；事件源已在 message store。

这样不同会话的 fanout 互不排队；同一会话仍严格保序。全局 `Fanout.mu` 只允许保留在
“查找/创建 lane”的极短路径上，不能覆盖正常的 publish 分发。

## 9. 核心接口与结构

接口由真实消费方定义。以下为形状，不直接代表最终文件路径：

```go
// 消费方：sessiond 的 board 调度器。
type Board interface {
    Kind() dto.BoardKind
    Apply(fact BoardFact) (BoardDelta, error)
    Snapshot() dto.BoardSnapshot
}

type BoardFact struct {
    SessionID    string
    BatchID      string
    SourceSeq    uint64
    PersistedSeq uint64
    ToolCallID   string
    Kind         string
}

type BoardSet interface {
    Apply(committedFact BoardFact) ([]dto.BoardChanged, error)
    Snapshot(sessionID string, kind dto.BoardKind) (dto.BoardSnapshot, error)
    Close()
}

type DeliveryReceipt struct {
    DeliverySeq uint64
    Accepted    bool
}

// 消费方：sessiond 主循环。返回只表示 hub 已接收并排入会话 lane，
// 不等待慢客户端渲染。
type EventPublisher interface {
    PublishLive(ctx context.Context, event LiveEvent) (DeliveryReceipt, error)
}

// 串行工具边界使用：先等待前端事件入 lane，再等待既有 draft/message 写入。
type BoundaryBarrier interface {
    AfterToolEmit(ctx context.Context, receipt DeliveryReceipt, sourceSeq uint64) error
}

// 消费方：前端恢复逻辑。
type SessionEventReader interface {
    ReadEvents(ctx context.Context, sessionID string, after uint64, limit int) (dto.SessionEventPage, error)
}

// 消费方：dump/diagnostics；不是事件事实源。
type SessionRuntimeSummaryReader interface {
    RuntimeSummary(sessionID string) (dto.SessionRuntimeSummary, bool)
}

// 消费方：sessiond 启动装配与设置变更。
type SettingsScope string

const (
    SettingsGlobal  SettingsScope = "global"
    SettingsProject SettingsScope = "project"
    SettingsSession SettingsScope = "session"
    SettingsRole    SettingsScope = "role"
)

type SettingsSnapshot struct {
    Version uint64
    Values  json.RawMessage
}

type SettingsDelta struct {
    Scope      SettingsScope
    ScopeID    string
    FromVersion uint64
    ToVersion   uint64
    Patch      json.RawMessage
}

type SettingsPort interface {
    Snapshot(ctx context.Context) (SettingsSnapshot, error)
    ApplyDelta(ctx context.Context, delta SettingsDelta) error
}
```

关键结构：

- `BoardState`：board actor 内唯一的可变投影状态；
- `BoardDelta`：只含本次变化行；
- `BoardSnapshot`：`active_batch_id + active_seq + revision + rows`；
- `SessionEventPage`：从持久 message/event 存储按 `after_seq` 读取的有界页；
- `LiveEvent`：不持久化，含 `delivery_seq` 与可选 `source_seq`。

## 10. 事务与数据流

### 10.1 工具触发 board

```mermaid
sequenceDiagram
    participant E as Engine
    participant S as sessiond Application
    participant B as Domain Board Actor
    participant M as Existing message/draft store
    participant H as hub
    participant F as frontend

    E->>S: ToolStart / ToolComplete
    S->>S: update transcript
    S->>B: Apply(BoardFact{transcript_seq})
    B-->>S: BoardDelta + active_seq + revision
    S->>H: host.event.publish(board.changed)
    H-->>S: DeliveryReceipt{delivery_seq, accepted}
    H->>F: board.changed(delivery_seq, active_seq)
    F->>F: update only affected board + compose WorkTableView
    S->>M: AppendDraftSnapshotWorkspace at this tool boundary
    M-->>S: assigned persisted_seq
    S->>S: advance serial-tool barrier
```

顺序规则：

1. board change 可以先到前端，前端不必等磁盘；
2. hub 返回 `DeliveryReceipt` 后，说明该事件已进入会话 lane，后续事件不会越过它；
3. 串行工具进入下一项前，本工具边界的 draft 写入必须完成；
4. 回合 idle 状态只能在最后一条内容/终止事件取得 `DeliveryReceipt`，且最后
   draft/message 提交完成后置位；
5. `persisted_seq` 写回 board/快照，用于重连和恢复校验。

持久化失败时：

- 前端已收到的内容不能撤回，但必须立即发出 `persistence.degraded` 或对应
  `turn.failed`；
- 不推进串行工具边界，不把 `PersistedSeq` 增加；
- 下一个工具若要继续，必须先成功重试 draft 写入或显式终止回合，禁止“前端已经
  做完一整轮，恢复链还落后很多”的静默漂移。

### 10.2 流式文本

```text
model chunk
  -> live item.delta -> frontend
  -> no board apply
  -> no per-chunk journal

5s timer / turn end
  -> existing draft snapshot or message commit
  -> durable assistant row
```

### 10.3 前端恢复

```mermaid
sequenceDiagram
    participant F as frontend
    participant H as hub
    participant S as sessiond
    participant M as message store

    F->>H: observer.register(from_cursor)
    H-->>F: gap/resync if hub cannot replay
    F->>H: session.events(after_seq)
    H->>S: route request
    S->>M: ReadEventRange(after_seq)
    M-->>S: events
    S-->>H: bounded page
    H-->>F: event page
    F->>F: apply events, then tail board snapshots if needed
```

## 11. 下游影响矩阵

| 面 | 变化 | 兼容策略 |
|---|---|---|
| sessiond 回合写入 | 继续用既有 `AppendTurnConversation` / `WriteMessages` / `AppendDraftSnapshotWorkspace` | 不改存储格式；实时通知不等待提交，提交成功只回写 durable 水位 |
| hub | 删除 event journal；fanout 改 per-session lane | 先引入新 publish/read 方法，再退旧 append |
| `contract/hub` | 新增 `host.event.publish`、`session.events`、`board.changed`、`source_seq` | 升 `ProtoVersion`；旧客户端明确拒绝 |
| `contract/protocol` | 新增 board DTO；旧 `WorkTable` 标为 deprecated | 保留至少一个迁移版本 |
| driver/boardview | 同时保留 `delivery_seq` 和 `source_seq`；拆开 gap 与 durable resync | 统一投影点仍只有一处 |
| GUI/TUI | 各自本地组合 `WorkTableView`；分别更新 board | 先兼容旧 `worktable.changed`，后删除 |
| store | 不再新增事件库；message 草稿仍按既有 pending-tail 语义 | 不新增第三数据根 |
| hub index | `LastSeq` 改读 message head 的发布点，不读 `framework-events.json` | 现存事件文件只做迁移读取 |
| 全局设置 | sessiond 启动取得带版本快照；变更按 global/project/session/role 粒度推送 | 不新增全局设置级联写，sessiond 只持本地 materialized snapshot |
| tests | 增加“无框架事件文件写入”、board source seq、并发隔离与恢复测试 | 旧事件库测试在删除批次前保留 parity |

## 12. 实施步骤

| # | 工作项 | 内容 | 验收 |
|---|---|---|---|
| E0 | 契约与红测 | 固定“message store 唯一恢复源”；新增 live/durable 双水位、`board.changed`、session event read 契约；写慢/写失败用例 | 慢磁盘不阻塞实时事件；board 的 `ActiveSeq` 与 `PersistedSeq` 不混用 |
| E1 | 复用现有事实写链 | 在 `AppendTurnConversation`、`WriteMessages`、`AppendDraftSnapshotWorkspace` 成功返回点注入 `PersistedFact`；让 host 直跑路径按工具边界提交 transcript 后缀 | 同一 tool call 只产生一个持久 seq；直跑回合的工具行不再只存在于内存；慢写入不让 session 先 idle |
| E2 | 前端优先广播 | sessiond 先发实时事件；串行工具要等 lane receipt + draft ack，回合 idle 要等最后事件 receipt + 最终 message/draft 提交 | `item.delta` 与工具终止事件先到前端；两者都收口后 session 才能 idle |
| E3 | Hub 分片与同步屏障 | `Fanout` 改为每会话 event lane；保留 observer ack/gap；串行工具边界等待 lane receipt + draft ack | 两会话阻塞磁盘时仍各推各的；单会话顺序连续；前端没有“会话结束仍等事件” |
| E4 | 断开恢复 | 加 `session.events(after_seq)`；前端 gap 后走 sessiond 读面 | hub 重启后不依赖自有事件历史；从 last source seq 补齐 |
| E5 | 设置快照与增量 | 定义 global/project/session/role scope；sessiond 启动取快照，变更按 scope 推送并回 ack | 全局设置只写一处；不相关 sessiond 不收到写入；重连用一个版本号收敛 |
| B0 | Board 公共契约 | `BoardKind`、`BoardChanged`、`BoardSnapshot`、actor 命令 | 四个 board 的 payload 都可编码/解码；无全量 WorkTable payload |
| B1 | TodoBoard | 抽 todo 索引、三态与批次投影；只消费 todo 相关事实 | `todo_add`/`todo_update` 只触发 todo board |
| B2 | TaskBoard | 抽 task/plan/async 投影；保留 task 依赖和批次 | task 工具只触发 task board；不刷新 subagent |
| B3 | SubagentBoard | 抽树、生命周期和实时进度；区分进程摘要与节点树 | subagent 更新不获取 todo/task board 锁 |
| B4 | TeamworkBoard | 复用现有 TeamworkBoard 投影，接入统一 board actor 信封 | 团队变化只发 teamwork board |
| F1 | 前端组合 | `WorkTableView` 改为聚合四个 board；各前端共享 reducer | GUI/TUI 均能从 board events 组合同一视图 |
| C1 | 删除旧路径 | 删除 hub journal、`framework-events.json` 写入/扫描、旧统一 WorkTable publisher | 重复实现清单逐项归零；全量结构门禁通过 |

每批生产改动应保持小于 600 行，公开接口新增每批不超过 20 个，且每批先提交红测。

## 13. 删除与合并清单

目标实现完成后必须删除：

| 旧路径 | 新唯一位置 |
|---|---|
| `boot/hubapp/hub_journal.go` 的 `hostEventJournal` | 删除；sessiond 复用既有 message/draft store |
| `application/hub/hostappend.go` 的 journal 阶段 | live publisher；无持久化 |
| `framework-events.json` 的 hub 写入 | 删除；历史数据只读迁移 |
| `application/execution/table` 的统一 publisher | 四个 board actor 各自 publisher |
| `kernel/worktable` 作为后端唯一聚合入口 | 保留纯行/批次 helper，改由 frontend/BoardView 组合使用 |
| `worktable.changed` 作为后端全量表刷新 | 前端 `WorkTableView` 由 `board.changed` 聚合 |
| 每个 board 自写一套 seq 计算 | 统一引用 message/draft 写入返回的 `source_seq` |

最终结构证据：

- 全仓只存在一条会话事件持久写入链；
- `rg "framework-events"` 仅剩历史迁移/读取代码；
- `rg "hostEventJournal|AppendHostEvents"` 为空；
- `rg "host.append"` 只出现在协议兼容或迁移说明中；
- board actors 共享同一个 actor 底座和同一个 `BoardChanged` 信封，不复制状态机。

## 14. 测试策略

### 14.1 事件源

- 模拟慢 message/draft 写入：`item.delta` 与工具终止事件仍先到前端，不被磁盘阻塞。
- `AppendTurnConversation` 成功 → 只有 message 行与实时通知，没有第二事件文件。
- `AppendDraftSnapshotWorkspace` 成功 → 返回的草稿 seq 与后续 commit 连续。
- 草稿写入失败 → 前端可见状态保留，但发出持久化降级/失败事件，不推进串行工具。
- hub 重启 → 仅靠 message head/pending tail 恢复会话状态。
- 同一 tool call 重投 → 同一 commit/seq 幂等，不重复触发 board delta。

### 14.2 并发与热点

- 4 个 sessiond 同时持续流式输出，hub 不出现跨会话 `hostEventJournal.mu` 等待。
- 同一会话事件严格有序；不同会话 event lane 并行。
- hub lane 接收后，sessiond 才能进入该工具的下一个串行步骤。
- 最后一个 `turn.completed` 入 lane 且最终 draft/message 提交完成之前，session 状态
  不得变成 idle。
- 慢客户端只触发自己的 gap/resync，不能阻塞工具链。
- TodoBoard 高频更新时，SubagentBoard snapshot 读取不受阻塞。
- board actor mailbox 满时明确背压/latest-wins，不静默丢事实。
- 100 个 session lane 下，publish 不持有全局分发锁；热会话的慢 watcher 不影响冷会话。
- 记录每个真实 message commit 的 p50/p99、payload 大小和锁等待；目标是不再把每个
  `item.delta` 作为持久写入。

### 14.3 设置传播

- 新 sessiond 启动取得完整 `SettingsSnapshot`，版本与 hub/config 一致。
- global delta 只更新所有活跃 sessiond；project/session/role delta 只更新目标范围。
- 同一版本重复投递幂等；旧版本 delta 被拒绝并请求 snapshot。
- sessiond 应用成功才回 ack；失败不回滚全局配置，但明确标记该宿主版本落后。

### 14.4 Board 迁移

- todo/task/subagent/teamwork 四个来源分别触发，不产生交叉刷新。
- `board.changed` 必须有 `revision`、`active_seq`；`persisted_seq` 在恢复链追上后更新。
- 前端先应用 board delta，随后按 `persisted_seq` 与 message/draft 源对齐。
- 旧批次从 message event source 重建后，与新策略展示一致。
- GUI/TUI 对同一 board event 产生一致的 `WorkTableView`。
- hub 重启或 gap 后，board snapshot 与 message replay 最终收敛。

### 14.5 结构门禁

- `go list -deps ./infra/hub` 不包含 session/backend/store 事件实现。
- `infra/sessiond` 不重新依赖 hub journal 类型。
- `application/hub` 不 import `application/execution/table` 或 board 实现。
- `store` 不 import application/board 实现。
- board 之间不得互相 import；公共契约只放 `contract/dto`。

## 15. 风险与回滚

| 风险 | 触发信号 | 处理 |
|---|---|---|
| 旧前端依赖 `worktable.changed` | GUI/TUI 工作台不刷新 | 保留一个版本的兼容合成事件，但不落盘 |
| draft 发布与 board 通知顺序错 | board active seq 超前/落后于 message head | `ActiveSeq` 可先走，`PersistedSeq` 只由既有 draft/commit 返回值推进；按双水位恢复 |
| sessiond 已 idle 但前端仍在等终止事件 | 最后一条事件晚于 turn 完成状态 | 终止状态必须等最后一条内容/终止事件取得 lane receipt 后才置位 |
| hub 重启无本地 replay | 断线后看不到中间通知 | 强制 frontend 从 `session.events(after_seq)` 补读 |
| 设置版本漂移 | 某些 sessiond 仍使用旧 plugin/effort/权限默认 | 每个快照/delta 带版本；版本落后时拒绝新回合或先拉全量快照 |
| actor 数量膨胀 | 每会话 goroutine 过多 | 只创建四类 board；空闲会话随 sessiond 生命周期关闭；不为每行建 actor |
| board 重新成为第二事实源 | 业务写路径直接改 board state | review 红线：board state 只能由 committed source fact 投影 |
| 迁移期双写 | 同时写 message 和 `framework-events.json` | 开关只能二选一；禁止双写；测试断言旧文件不增长 |

回滚方案：

- E0–E4 用 `events.authority=message|legacy` 互斥开关，任一批次失败切回 legacy；
- 开关不得同时写入两套来源；
- Board 拆分失败时暂时由 frontend 用旧 WorkTable adapter 消费同一份 board snapshots；
- 删除批次的回滚依赖迁移分支/checkpoint，不在运行时恢复 `framework-events.json`
  写入。

## 16. 提交拆分建议

这是一组改动，不应合成一个巨型提交：

1. `test(events): lock message-store event authority and hot-path budgets`
2. `refactor(events)!: serve frontend from the L1 fast path while drafting recovery facts`
3. `fix(hub): replace global event journal and fanout lock with session lanes`
4. `feat(board): split worktable into todo, task, subagent, and teamwork boards`
5. `refactor(frontend): compose worktable from domain board snapshots`
6. `chore(events): remove framework event journal and compatibility paths`

整体按 `refactor!` 交付，因为协议、持久化职责和前端 wire 都会发生变化。

## 17. 实施前确认

本方案默认以下决策成立：

1. message/event 存储是唯一持久事件源；
2. 长回合 draft 使用既有 pending-tail 机制，不另建事件库；
3. `item.delta` 是实时通知，不是逐条持久事实；
4. 前端先返回，不等待 draft/message 写入完成；持久化只作为恢复链；
5. hub 不保存事件，只在内存中做观察者扇出与 gap 通知；
6. WorkTable 仅是前端组合视图，后端拆为四个领域 board；
7. board 更新在对应工具事件进入 transcript 后立即发出，但串行工具进入下一步前
   必须补齐本边界的 draft/message 写入；
8. session 的 idle/complete 状态晚于最后一条前端事件进入 hub lane，也晚于最终
   draft/message 提交完成。

若拒绝其中任一项，必须先回到契约与领域归属重新评审，不能直接进入编码。

## 18. 2026-11-06 收口增量方案

> 本节只补 `goal.md` 尚未完成的部分；上文已落地的 message 唯一恢复源、
> per-session lane 与四领域 Board 不重做。

### 18.1 历史经验检索

仓库当前没有独立 `memory/` 目录；`MEMORY.md` 与 `docs/**/devgoal流程.md`
检索到的是本轮交接文档，没有更早的同主题流程复盘。可复用的既有经验是：

1. `client_msg_id` 已在 `turn.on` 与 `interaction.answer` 上承担幂等键职责，
   不应在 `conversation.chat` 再造另一套文本去重。
2. Board 已完成 `revision`、`active_seq`、`persisted_seq` 分离；本轮只补 Task
   持久聚合和定向刷新，不复制 Board 状态机。
3. 前端已有专用 agent 输入框的乐观回显，但主会话仍依赖提交后的整份 refresh；
   应把“提交暂存”提升为共享 reducer 能力，而不是在两个输入框各写一份。

### 18.2 方案对比

#### P0 提交身份与乐观回显

| 维度 | A：契约化 `client_msg_id` + 权威替换 | B：前端按正文文本去重 |
|---|---|---|
| 耦合度 | 低：DTO 只增加身份，hub 仍透明 | 表面上低，实际把文本相等当业务键 |
| 内聚性 | 高：受理、队列、幂等归 Application | 中：前端承担跨进程去重规则 |
| 可测试性 | 高：同一键可跑空闲/忙/重投/重连 | 低：相同文本的两次合法提交无法区分 |
| 实现成本 | 中：DTO、driver、RPC、Application、frontend 同改 | 低 |
| 改动面 | 跨层但单向 | 集中前端但语义不完整 |
| 回滚性 | 字段可选，可按版本回退 | 一旦出现误删消息很难补偿 |

选择 A。`client_msg_id` 由 driver/frontend 生成，随 `conversation.chat` 原样
传到 sessiond Application；同一个键重复投递返回同一受理身份。权威
`message.added` 携带可关联的 `client_msg_id` 后，前端只替换对应临时行。

#### P0b `chat.changed` 与 phase

| 维度 | A：单一 phase reducer 驱动所有 UI | B：每个组件各自判断字段 |
|---|---|---|
| 耦合度 | 低：phase 是唯一派生值 | 高：composer/activity/stop 会漂移 |
| 可测试性 | 高：表驱动 phase 用例 | 中：需逐组件重复测试 |
| 实现成本 | 中 | 低但持续产生缺陷 |

选择 A。`chat.changed` 必须走与正文/工具事件相同的增量渲染入口；terminal
先 flush 流缓冲，再重绘 controls、activity、queue 和 stop，禁止残留旧 DOM。

#### P1 正文流兼容

| 维度 | A：新生产只发 `message.delta`，旧 decode 一版兼容 | B：双事件并行一段时间 |
|---|---|---|
| 耦合度 | 低：一个生产语义 | 高：消费方长期保留两套状态机 |
| 可回滚性 | 中：旧客户端仍能解码 | 高，但会把重复语义固化 |
| 数据风险 | 低：持久恢复仍以 message 为准 | 高：正文可能重复或顺序漂移 |

选择 A。生产 fallback 不再生成 `item.delta`；GUI/TUI 的兼容分支只能消费
一个协议版本的旧帧，并在协议门禁中固定删除条件。

#### P3 TaskRecord 冷恢复

| 维度 | A：TaskRecord 领域 store + 水位 | B：冷启动重放全部工具事件重建 |
|---|---|---|
| 恢复速度 | 快：一次聚合快照 + 尾部 replay | 慢：随历史线性增长 |
| 一致性 | 高：revision/persisted_seq 可校验 | 中：依赖历史事件完整且解码稳定 |
| 写入成本 | 只在任务变更/工具边界写 | 低，但每次恢复成本高 |
| 可测试性 | 高：可做两次换代一致性 | 中：需要构造复杂历史 |
| 第二事实源风险 | 低：Board 明确是派生视图 | 中：容易把 transcript 当唯一状态机 |

选择 A。`store/task` 只保存 TaskRecord 聚合的原子快照；冷恢复先加载
TaskRecord，再重放其水位之后的工具事实。Board 只消费恢复后的 TaskRecord。

#### P4 工具 presenter

| 维度 | A：前端结构化 presenter registry | B：按工具名在渲染函数里分支 |
|---|---|---|
| 内聚性 | 高：一个工具一个 presenter | 低：通用 renderer 持续膨胀 |
| 安全 | 高：统一视图模型 + escape | 中：容易混入原始 HTML |
| 扩展成本 | 低：注册新工具 | 高：修改上帝渲染函数 |

选择 A。presenter 返回纯数据结构（标题、键值、列表、状态），由统一视图层
escape 和渲染；未注册工具回退现有 JSON 抽屉。原始 payload 继续只在轨迹
inspector 展示。

#### P5 团队关闭

| 维度 | A：hub 受控跨会话回收 RPC | B：sessiond 直接删除兄弟会话 |
|---|---|---|
| 边界 | 正确：跨会话所有权在 hub | 错误：绕过 D11 与租约 |
| 安全性 | 高：可校验 team/member/session 绑定 | 低：任意会话 ID 都可能越权 |
| 幂等性 | 高：hub 统一回收和审计 | 难保证 |

选择 A。`team_close` 只提交明确的 teammate 会话回收请求；hub 校验绑定后
执行幂等回收。删除用户数据前仍按仓库铁律单独预警和取得确认。

### 18.3 推荐方案与结构

采用“契约化提交身份 + 单一 phase + TaskRecord 聚合 + 前端 presenter
registry + hub 受控回收”的组合。

核心契约草案：

```go
type ConversationChatRequest struct {
    Message     string `json:"message"`
    WaitMS      int    `json:"wait_ms,omitempty"`
    ClientMsgID string `json:"client_msg_id"`
}

type ChatReceipt struct {
    Accepted   bool   `json:"accepted"`
    SessionID  string `json:"session_id,omitempty"`
    ClientMsgID string `json:"client_msg_id,omitempty"`
    TurnID     string `json:"turn_id,omitempty"`
    Queued     bool   `json:"queued,omitempty"`
    QueueIndex int    `json:"queue_index,omitempty"`
    State      SessionRecoveryState `json:"state,omitempty"`
    // 其它既有字段保持兼容。
}

type TaskState struct {
    Revision      uint64           `json:"revision"`
    PersistedSeq  uint64           `json:"persisted_seq"`
    Records       []TaskRecord     `json:"records"`
}
```

TaskRecord store 的端口由 Application 冷恢复/回合提交消费方定义，具体实现放
`store/task`；`store/task` 不依赖 Application、Board 或 Backend。

### 18.4 实施与验证顺序

| 批次 | 红测 | 生产改动 | 验收 |
|---|---|---|---|
| P0a | 同一 `client_msg_id` 空闲/忙/重投 | DTO、driver、RPC、Application、frontend 乐观行 | 回显唯一，queued 回执一致 |
| P0b | `chat.changed(running=true/false)` 驱动重绘 | 单一 phase reducer、incremental render | queue 可见，terminal 无残留 |
| P1 | split 序列禁止新 `item.delta` | 删生产 fallback；保留单版本 decode | 正文只出现 `message.delta` |
| P3 | 两次 sessiond 换代 TaskRecord 一致 | Task store、commit/watermark、cold load | ID/顺序/状态/批次不漂移 |
| P4 | get_time/todo_status 语义输出 | presenter registry + 通用回退 | JSON 只在轨迹 |
| P5 | 跨会话 teammate 回收/最终输出 | hub 回收 RPC、teamclose 接线 | 成员成功不由 leader 代跑伪造 |

每批都先固定失败用例，再改生产代码；完成一批后跑该模块测试、结构门禁和
`git diff --check`，并更新受影响 README。

### 18.5 回滚

- `client_msg_id` 为可选 wire 字段，旧调用方缺省时沿用当前行为；回滚无需迁移。
- `item.delta` 停止生产前先保留解码兼容；若旧客户端异常，只回滚生产发送点，
  不恢复双写。
- TaskRecord store 写入失败不推进 `persisted_seq`，回滚只删新增模块与装配，
  不改 message head。
- presenter 按工具独立注册，可逐个回退到 JSON fallback。
- hub 回收 RPC 必须在独立批次落地，并有 dry-run/审计；未确认前不执行真实删除。
