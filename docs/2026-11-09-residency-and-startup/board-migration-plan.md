# 板端搬迁施工图（判据：手机端 + 上级 dot；边界：领域 unit）

> 状态：施工图（未开工）。上位文档：`README.md`（P0–P3 已完成）。本文回答四个问题：
> 哪些面必须搬到 board、搬迁后**按什么边界切模块**、怎么分批、失败了怎么办。
>
> **待办清单与决策台账在 `WORK-PLAN.md`**（W1–W12 + D1–D16 + 约束 C1–C10）。本文只写
> "为什么这样搬"与逐端口/逐 unit 的判定依据；**"现在要做什么、按什么顺序"以 WORK-PLAN 为准**。
>
> **⚠ 策略已升级（见 §8）**：搬迁方式由"重写式（在 board 侧重造接口契约 + 重实现判据）"
> 改为 **lift & shift（把既有接口声明改包名搬过去，契约从签名抄）**。§3/§5 是重写式的旧编排，
> 保留作为对照；**实际执行以 §8 为准**。理由：`application.*` 全是类型别名、
> `contract/protocol` 已是类型真身，接口签名**逐字就是契约**——造路由远比造契约便宜。

## 0. 两条判据（缺一不可）

### 0.1 搬不搬：假想第二个异构客户端

假设今天就要接两个新客户端：

- **手机端**：另一台设备上的同一产品。没有本地 `store`、没有本地工作区文件系统、没有终端、没有本机进程指标。它连接的只有板。
- **上级 dot**：另一台 Seelex 节点 / 上级编排器。它要读板状态、按会话派活、收事件、看子代理与工具记录，全部 machine-readable。

**问：这两个客户端必须能做什么？答得出来的面必须过界到 board；答不出来的永远留在前端本地。**

配套硬约束：**GUI 不应有后端逻辑** —— `application.*` 不出现在前端二进制的装配里，前端只认 `driver/port`。

这条判据替代了"按界面关切切"和"按当前有没有人用切"，两个都不可判定。它只依赖**产品形态假设**，不随进度漂移。

### 0.2 怎么切：领域 unit，杜绝上帝模块

**board 只做网关，不做判据的收容所。**搬迁时不得把无自身领域模型的多个领域撞进一个 `boardunit`。

- ✅ 正解：`accountunit`、`sessionunit`、`policyunit`、`boardunit`……，**`boardunit` 持有上述各 unit 组件**
- ❌ 反模式：`boardunit` 里同时放号池管理和会话管理（"反正都要过板，就都写这儿"）

**boardunit 的职责是一张短清单**，超出即越界：

| boardunit 拥有 | boardunit **不**拥有 |
|---|---|
| 各 unit 的持有与装配 | 任何领域的判据（谁该被租约回收、账号怎么选、模型怎么解析） |
| 方法名 → unit 的路由（`methods.go` 只做分发） | 会话生命周期状态机 |
| 板自身事实：在册（hosts/frontends）、心跳、租约、收尾编排 | 账号池、策略表、工作区绑定 |
| 聚合视图（`board.state`）的投影 | 任何 `application/<domain>` 留在这里的业务规则 |

**三条可检验的"上帝模块"判据**（写进 review 检查单）：

1. 能否用**一句话**说出这个 unit 拥有的**不变量**？说不出 → 它在做转发，不该是 unit。
2. 它的构造参数里是否出现**两个以上**不同 `application/<domain>` 的指针？是 → 它在撮合两个领域。
3. 它的测试是否必须同时 import 两个领域的 fixture 才能写？是 → 判据跨界，测试写不出来就是设计错了。

**unit 间纪律**：unit 之间**不得**直接抓对方内部状态；跨领域协作只经 `boardunit` 或显式声明的端口。跨 unit 的场景写成**板级场景用例**，不下沉到某个 unit 的测试里。

## 1. 逐端口判定（`gui/dependencies.go` 35 个端口）

图例：**搬** = 过界到 board；**受限搬** = 过界但必须去掉主机侧特权；**不搬** = 永不过界；**已有** = 协议里今天就有。

| # | 端口 | 方法 | 手机 | dot | 判定 | 归属 unit | 目标协议面 |
|---|---|---|---|---|---|---|---|
| 1 | `Accounts` | 7 | 要 | 要 | **受限搬** | `accountunit` | `account.{list,select,upsert,delete,balance}`；**凭据永不出主机**，只下发非秘密字段 |
| 2 | `Switches` | 8 | 要 | 要 | **搬** | `policyunit` | `policy.{read,write}` + `policy.changed` 通知 |
| 3 | `Goals` | 2 | 要 | 要 | **搬** | `goalunit` | `goal.{pause,continue}` |
| 4 | `RoleSettings` | 12 | 要 | 要 | **搬（合并）** | `policyunit` | 12 个读写是同一张策略表的三个视图，不拆 12 条 |
| 5 | `Completion` | 1 | 否 | 否 | **不搬** | —（边缘） | 本地输入补全；缺则面板自述 |
| 6 | `History` | 2 | 要 | 要 | **搬** | `conversationunit` | `session.history` 已有，补"翻页窗口"语义 |
| 7 | `ViewSnapshot` | 1 | 要 | 要 | **已有** | `sessionunit` | `session.snapshot` |
| 8 | `ViewEvents` | 3 | 要 | 要 | **已有** | `boardunit`（推送路由） | `observer.register/ack` |
| 9 | `SessionCatalog` | 5 | 要 | 要 | **部分已有** | `sessionunit` | `session.list/snapshot/history` 已有；`WaitCatalogRefresh` 是装配内部等待，**不搬** |
| 10 | `DraftStarter` | 1 | 要 | 否 | **已有** | `sessionunit` | `session.create` |
| 11 | `SessionResumer` | 1 | 要 | 要 | **已有** | `sessionunit` | `session.resume` |
| 12 | `SessionForker` | 1 | 要 | 要 | **搬** | `sessionunit` | `session.fork` |
| 13 | `SessionDeleter` | 1 | 要 | 要 | **搬** | `sessionunit` | `session.delete` |
| 14 | `SessionArchiver` | 1 | 要 | 要 | **搬** | `sessionunit` | `session.archive` |
| 15 | `SessionMetaWriter` | 1 | 要 | 要 | **搬** | `sessionunit` | `session.meta`（置顶/别名/排序） |
| 16 | `SessionSubmitter` | 2 | 要 | 要 | **搬** | `turnunit` | `turn.on{session_id}` 已有；图片走 `media.attach` |
| 17 | `Submitter` | 1 | — | 否 | **不搬** | — | "当前视图会话"是**前端本地状态**，解析留在前端 |
| 18 | `TurnControl` | 5 | 部分 | 部分 | **部分已有** | `turnunit` / `boardunit` | `CancelChat`=`turn.off`；`BeginGracefulShutdown`/`CancelAllChats`=`board.shutdown`（boardunit）；`AnyChatRunning`/`WaitForIdle` 是本地视图状态，**不搬** |
| 19 | `InteractionResolver` | 1 | 要 | 要 | **已有** | `turnunit` | `interaction.answer` |
| 20 | `Prompts` | 1 | 否 | 否 | **不搬** | — | 私有指令前缀，不得下发给手机端 |
| 21 | `PerfReader` | 1 | 否 | 否 | **不搬** | — | 本机进程指标；手机端应读自己那台 |
| 22 | `MessageEdit` | 1 | 要 | 要 | **搬** | `conversationunit` | `session.edit_and_fork`（原子性留板侧，**不得**拆成分叉+提交两条） |
| 23 | `Queue` | 2 | 要 | 要 | **搬** | `conversationunit` | `queue.{reorder,recall}` |
| 24 | `ConversationSessions` | 3 | 要 | 要 | **搬** | `conversationunit` | `conversation.{view,chat,recover}` |
| 25 | `HistorySearch` | 1 | 要 | 要 | **搬** | `conversationunit` | `history.search` |
| 26 | `References` | 1 | 要 | 要 | **搬** | `referenceunit` | `reference.tool_result` |
| 27 | `WorkspaceCatalog` | 11 | 要 | 要 | **搬（op 聚合）** | `workspaceunit` | `workspace.read{op: envs\|tree\|file\|diff\|git_log\|repos\|changes\|commit}` |
| 28 | `WorkspaceActions` | 7 | 读要 | 要 | **受限搬** | `workspaceunit` | 读面同上；写面 `workspace.write{op: create\|bind\|write_file}` **必须板侧校验权限档 + 审计** |
| 29 | `ComposerMedia` | 4 | **要（主场景）** | 否 | **搬** | `mediaunit` | `media.{attach,resolve,read}`；必须带大小上限与流式，不许 base64 一把梭 |
| 30 | `ScheduledTasks` | 3 | 要 | 要 | **搬** | `scheduleunit` | `schedule.{list,edit}` |
| 31 | `WorkItems` | 8 | 要 | 要 | **搬** | `workitemunit` | `work_item.{board,write}` |
| 32 | `Subagents` | 1 | 要 | 要 | **已有** | `subagentunit` | `execution.subagent_list` |
| 33 | `RoleSessionReader` | 1 | 要 | 要 | **搬** | `roleunit` | `role_session.read` |
| 34 | `ToolRecords` | 1 | 要 | 要 | **搬** | `toolrecordunit` | `tool_record.board` |
| 35 | `SessionSSH` | 6 | 否 | 要 | **受限搬** | `sshunit` | `ssh.{user_spaces,set}`；**凭据永不出主机** |

**汇总**：35 个端口里 **28 个要过界**（6 个受限搬），**4 个永不过界**（`Completion` / `Submitter` / `Prompts` / `PerfReader`），**5 个已有或部分已有**。

> **逐方法计数以代码为准 = 105**（`gui/dependencies.go`）。本表的"方法"列有四处与代码不符：
> `WorkItems` 记 8 实 5、`ToolRecords` 记 1 实 3、`Subagents` 记 1 实 2、`SessionSSH` 记 6 实 3，
> 相加得 108。**逐方法台账见 `w1-contract-census.md`**（那一份是施工基线，本表只保留判定与归属）。

### 1.1 与 TUI 的复用关系（"搬走的要能被 TUI 复用"）

`tui/dependencies.go` 的 11 个端口里，`Completion`/`Effort`/`Queue`/`ToolRecord` 四行今天接的是本地 `components.*`（`boot/frontend_tui.go:41-47`）——**同一个能力两边各写一遍**就是这里。搬迁后：

- 四行全部改为取 `DriverPorts` 的对应面，`tuiLocalDependencies` 随之退场；
- `DriverPorts` 是**唯一**折端口入口（`boot/driver_ports.go` 现状已如此），TUI 的 `TUIHubPortsFromClient` 退场为一层直取；
- 新的 port 接口一律落在 `driver/port`，GUI/TUI/headless 三方共用，**不允许**任何一个前端在自己的包内再声明一遍同形接口。

## 2. unit 分层（搬迁的模块边界）

### 2.1 unit 映射表：既有领域 → 板侧 unit → 协议面

unit 不是新造的一层领域，而是**既有 `application/<domain>` 在板侧的窄接口封装**。`application/` 现有 24 个领域包，其中 `admin` 就是号池。

| unit | 对应既有 owner | 拥有的不变量（一句话） | 协议面 |
|---|---|---|---|
| `boardunit` | 板自身（`application/hub/`） | 在册 + 路由 + 租约 + 收尾；**不含任何领域判据** | `hello`、`board.state`、`board.shutdown`、`observer.*`、`host.*` |
| `accountunit` | `application/admin`（账号池） | 哪个账号可用、余额多少、选中谁；凭据驻留主机 | `account.*` |
| `sessionunit` | `application/session/*` | 会话的生命周期与驻留（hot/restoring/cold） | `session.{create,resume,fork,delete,archive,meta,list,snapshot}` |
| `turnunit` | `application/input` + `application/lifecycle` | 一轮输入的接受、取消与待批裁决 | `turn.on/off`、`interaction.answer` |
| `policyunit` | `application/policy`（Switch + Role） | 档位/effort/loop/插件/驻留窗口/角色策略表 | `policy.read/write` + `policy.changed` |
| `goalunit` | `application/goal` | 目标看板 ⏸/⟳ 的写位与轮边界读位 | `goal.*` |
| `conversationunit` | `application/conversation/*`（view/chat/recover/edit/queue/search） | 会话内容读写、编辑分叉原子性、排队输入窗口、压缩栈检索 | `conversation.*`、`queue.*`、`history.search`、`session.edit_and_fork`、`session.history` |
| `workspaceunit` | `application/workspace`（含 `switch.UseCase`） | 工作区绑定、树、文件读写、diff 证据面 | `workspace.read/write` |
| `mediaunit` | `backend/tool/io/media`（ComposerMedia） | 输入框附件的落盘与 ref 解析 | `media.*` |
| `toolrecordunit` | `application/execution`（工具记录） | 工具记录看板的投影 | `tool_record.board` |
| `subagentunit` | 子会话索引（`execution.subagent_list` 已有） | 子代理列表/进度/退出的同源投影 | `execution.subagent_list` |
| `scheduleunit` | `store/schedule` | 定时任务的登记与触发窗口 | `schedule.*` |
| `workitemunit` | `store/workunit` + `store/teamwork` | 打点表与里程碑投影 | `work_item.*` |
| `referenceunit` | `application/reference` | 工具结果引用的分页读 | `reference.tool_result` |
| `roleunit` | `store/role` + policy 的 RoleApplication | 角色会话的读面 | `role_session.read` |
| `sshunit` | 用户空间 / SSH 环境 | SSH 白名单；凭据永不出主机 | `ssh.*` |

### 2.2 包结构与传输层归位

```
application/hub/            boardunit：装配、路由、在册、租约、收尾
application/hub/units/
    accountunit/  sessionunit/  turnunit/  policyunit/  goalunit/
    conversationunit/  workspaceunit/  mediaunit/  toolrecordunit/
    subagentunit/  scheduleunit/  workitemunit/  referenceunit/
    roleunit/  sshunit/
application/hub/server/     只剩 transport：帧编解码、监听、写超时、平台 IO
```

**现有 `server/` 文件归位表**（现在 50+ 文件平铺在一个包，领域与传输混住——这正是上帝模块的雏形）：

| 现有文件 | 去向 |
|---|---|
| `server/{listener,listener_*,duplex,duplex_*,write_timeout,*_windows,*_unix}.go` | 留 `server/`（transport） |
| `server/presence.go` | `boardunit`（在册是板的聚合事实） |
| `server/board_shutdown.go` | `boardunit`（收尾编排） |
| `server/hostlink.go`、`server/lease.go`、`server/sweep_timer.go` | `boardunit`（宿主连接、租约、清扫） |
| `server/push.go` | `boardunit`（推送路由） |
| `server/methods.go` | `boardunit`（**只做方法名 → unit 的分发**，不含判据） |
| `server/read_rpc.go` | `sessionunit` |
| `server/orphan_rpc.go`、`server/lru*.go`、`server/busy_restore.go`、`server/recover.go` | `sessionunit`（驻留/恢复） |
| `server/subagent_rpc.go`、`server/subsession_progress.go` | `subagentunit` |

**纪律**：`server/` 里的文件只允许 import `contract/*` 与 `application/hub`（boardunit），**不允许**直接 import 某个 unit 内部的领域包——否则传输层又长出一份判据。

## 3. 协议增量（按资源 + 动作建模，不按方法逐条搬）

> **本节是重写式的编排，已被 §8 取代。**保留它是因为"方法面 ≡ 协议方法"这个比例仍然成立
> （≈ 2.4 : 1），且 §3 的分 unit 归属表仍可复用；但**"设计契约"这一步在 §8 里
> 被证明是不必要的**——契约直接从既有接口签名抄。

当前：驱动→板 **21 条**、`ProtoVersion 7`。搬迁后预估 **26–30 条新增**（≈ 47–51 条），一次升到 **v8**。

> **方法面口径已更正**：本表"覆盖的前端方法面"一栏早期按 **75** 估算，实际过界的方法是
> **89 个**（105 − 16 个 `LOCAL`，逐方法台账见 `w1-contract-census.md` §3）。本表各行
> 的数字保留原始估算以免与别处的引用脱节，但**"75 个方法面"这个总数不再成立**。

| unit | 新增方法 | 覆盖的前端方法面 |
|---|---|---|
| `sessionunit` | `session.{fork,delete,archive,meta}` | 4 → 4 |
| `conversationunit` | `session.edit_and_fork`、`queue.{reorder,recall}`、`history.search` | 5 → 4 |
| `toolrecordunit` | `tool_record.board` | 1 → 1 |
| `policyunit` | `policy.{read,write}`（+`policy.changed` 通知） | 20 → 2 |
| `accountunit` | `account.{list,select,upsert,delete,balance}` | 7 → 5 |
| `goalunit` | `goal.{pause,continue}` | 2 → 2 |
| `workspaceunit` | `workspace.read{op}`、`workspace.write{op}` | 18 → 2 |
| `mediaunit` | `media.{attach,resolve,read}` | 4 → 3 |
| `scheduleunit` | `schedule.{list,edit}` | 3 → 2 |
| `workitemunit` | `work_item.{board,write}` | 8 → 2 |
| `referenceunit` | `reference.tool_result` | 1 → 1 |
| `roleunit` | `role_session.read` | 1 → 1 |
| `sshunit` | `ssh.{user_spaces,set}` | 6 → 2 |

**关键比例**：过界方法面（89）≡ 31 条协议方法（≈ 2.9 : 1）。逐方法搬是 89 条，那才是过度设计。

### 协议纪律（沿用本轮已立的规矩）
- 不新增错误码（13 条不变）；
- 方法名只增不删；**v8 一次性承载本批**，之后按 unit 增补再升版本；
- 每次升版本必须同一次同步 `hub_test.go` 的方法计数与 `read_test.go` 的拒绝样本。

## 4. 关键 / 边缘分级与降级契约

| 级别 | 失败时的行为 | 必须做到 |
|---|---|---|
| **关键模块** | **返回错误 + 明确表示"不能运行"** | 退出码非 0；错误文本点名**缺什么**与**该升哪个产物**；不许静默降级、不许"看起来跑起来了" |
| **边缘模块** | **兜底顶着**（面板自述"未装配/不可用：<原因>"） | 必须**上报原因**（界面一行 + stderr 一行）；该面板退场，其余功能照常 |

| 级别 | 归属 |
|---|---|
| 关键 | 板连接（hello/兼容矩阵）、`sessiond` 承载、`store`、`DriverPorts.{Catalog,Reads,Turns,Answers,Observations}` |
| 边缘 | `Completion`、`policy.write`（档位旋钮）、`Queue`、`ToolRecord`、`Prompts`、`Perf`、`ScheduledTasks`、`Subagents`（面板）、`ComposerMedia` |

### 与 unit 分层的关系（一条对齐规则）

**unit 的边界与"关键/边缘"是两个维度，不要混用**：
- 一个 unit 可以是**关键**（`sessionunit` 起不来 → 整机不可运行）；
- 一个 unit 也可以是**边缘**（`scheduleunit` 不可用 → 日程面板退场，其余照常）；
- **同一个 unit 内允许混合**（`policyunit` 的读关键、写边缘），但此时必须在 unit 内部把两部分**分别暴露**为两个接口，不许用一个"全有或全无"的窄接口把关键与边缘焊死。

**现状缺口（已确认）**：

1. `boot/driver_ports.go` 的 `Complete()` 把 6 个端口**全部当关键**——与"边缘可兜底"直接冲突，必须拆成 `Critical()` / `Optional()` 两份报告，错误文本按上表区分措辞。
2. `boot/frontend_gui.go` 的 `guiResidency()` 失败时 `nil` + 仅 stderr 一行——split 形态下这是**关键失败**，必须拒绝启动并点名原因；只有 mono 形态才允许"没有 residency 端口"。
3. TUI 侧 `Dependencies` 的注释已具备边缘兜底的先例（`Queue`/`ToolRecord`/`Subagents` 允许 nil + 面板自述），把它**上升为统一契约**写在 `driver/port`，而不是各端各写一句注释。

## 5. 分批（一个 unit 端到端交付，不跨 unit 混提交）

> **本节是重写式的分批，已被 §8.5 取代。**

| 批 | unit | 内容 | 新协议方法 | 风险 |
|---|---|---|---|---|
| **B1** | `boardunit` | 共用驱动面 + 关键/边缘分级契约（`Critical/Optional` 拆分、错误文本、边缘兜底上报）+ `server/` 传输层收窄为纯 transport | **0** | 最低（纯本地重构） |
| **B2** | `sessionunit` | `session.{fork,delete,archive,meta}`、`session.edit_and_fork`、`queue.*`、`tool_record.board`、`session.history` 翻页 → **升 v8** | 8 | 中（首次升版本 + 计数同步） |
| **B3** | `policyunit` + `accountunit` | 策略表读写 + `policy.changed`；号池 5 条（凭据不出主机）；TUI 的 `Effort` 改取 `DriverPorts` | 7 | 中（凭据边界） |
| **B4** | `conversationunit` + `workspaceunit` | 内容读写、编辑分叉原子性、队列、历史检索；工作区读面 op 聚合 + 写面档位校验 | 8 | 高（面宽） |
| **B5** | 其余读面 unit | `mediaunit` / `scheduleunit` / `workitemunit` / `referenceunit` / `roleunit` / `sshunit` / `goalunit` | 13 | 中 |
| **B6** | 收口 | `-topology=split` 转缺省、删 `SEELEX_TUI_HUB` / `tuiLocalDependencies` / `-topology=mono`（= `todo:11`） | 0 | 高（缺省路径换血） |

**每批的完成定义（DoD）**：
1. 契约（`contract/hub`）方法落盘，`hub_test` 计数与拒绝样本同批更新；
2. unit 自有单测**只 import 本领域**（第三条上帝模块判据）；
3. 跨 unit 的判据写成**板级场景用例**，不下沉到 unit 测试；
4. 前端端口接上 `DriverPorts`，并在装配处标注该端口的**关键/边缘级别**；
5. 判据贴命令原文与退出码。

**B1 是纯收益、零协议膨胀**，且是 B2–B6 的前置：先有分级契约，后面的端口才知道谁缺了就停、谁缺了就退场。

## 6. 反模式（写进纪律，防止十年后被误读）

- ❌ **上帝 unit**：把号池与会话撞进同一个 `boardunit`；或 `boardunit` 持有领域判据。
- ❌ 把前端方法逐条对应成协议方法（75 条）。
- ❌ 把纯 UI 偏好（`Prompts`、`Perf`、`Submitter` 的视图语义、布局/主题）搬进协议。
- ❌ 把凭据（账号密钥、SSH 口令/私钥）下发到任何前端，或放进协议正文。
- ❌ 在某个前端包内再声明一份与 `driver/port` 同形的接口（第二份实现）。
- ❌ unit 之间直接抓对方内部状态（绕过 `boardunit` 的隐式耦合）。
- ❌ `server/` 传输层 import 某个 unit 的领域包（传输层长出第二份判据）。
- ❌ 用一个"全有或全无"的窄接口把一个 unit 里的关键能力与边缘能力焊死。
- ❌ 关键模块失败时"继续跑"；边缘模块失败时"什么都不说"。

## 7. 待验证（Hypothesis，未定稿）

- 策略表（`policy.*`）能否用"统一 state 写者 = sessiond + 一条 `policy.changed` 通知"实现，而不是 20 条读写方法。取决于 `store` 的 sqlite 是否必须单写者（`store/` 下有 sqlite 引用 4 处、存在 `store/role`）。若必须单写者 → 只能走协议；若可按域拆写者 → `policyunit` 可再压到 4 条。

## 8. 搬迁策略：lift & shift（**本节取代 §3/§5**）

### 8.1 被搬的到底是什么——接口声明，不是实现

仓库里现在**三套并存**的前端端口声明：

| 位置 | 规模 | 形状 | 状态 |
|---|---|---|---|
| `gui/dependencies.go` | **35 接口 / 105 方法** | 进程内（79 个不带 `ctx`，17 个不返回 `error`） | **最成熟、覆盖最全**，按 owner 切、每接口有判据注释 |
| `tui/dependencies.go` | 11 接口 / 14 方法 | 进程内 | gui 的子集 + 4 个本地兜底 |
| `driver/port/*` + `boot/driver_ports.go` | 8 接口 / 12 方法 | **跨进程正确形状**（带 `ctx` + `error`） | P1 新造，覆盖窄 |

**搬的是第一列那 105 个方法声明的"所有权"，不是任何实现。**

**实现不搬，也不该搬**：
- `application.*` 全是**类型别名**（`Snapshot = model.Snapshot = protocol.Snapshot`、`AccountDraft = dto.AccountDraft`），真身已在 `contract/protocol` + `contract/dto`，且 `middle/protocol/model` 里**零不可序列化字段**（无 chan/func/interface{}/sync/ctx）；
- 真正的领域实现在 `assembly.Components` 里，**已经在 sessiond 进程里跑着**（`application/assembly` 6169 行聚合根）；
- `application/hub` 已有 6987 行，但它只有在册/租约/推送/收尾——**没有 Components**。把 owner 实现搬进 hub 会让 hub 变成引擎，并与 sessiond 各持一份状态 → 一致性灾难。这违反 §6 已否方案里的"板是网关不是引擎"。

**所以"搬到 board"的准确含义**：把 105 个方法的**契约形状**提到共用层，板侧只持有"路由 + 板侧状态"，业务执行仍经 `host.deliver` 落到 sessiond。

### 8.2 契约源选定与形状统一规则

- **范围取 `gui/dependencies.go`**（105 个方法，唯一契约源）；
- **形状取 `driver/port` 的跨进程版**（带 `ctx context.Context` + 返回 `error`）——P1 那 12 个方法的价值正在此：它是"跨进程形状的先行样例"；
- 两处**必须改造**，不能直搬：
  1. **79 个方法补 `ctx`**（纯机械，但量大；改动只落 Go 侧，Wails 方法层与前端 JS 调用面不变）；
  2. **3 个 `Subscribe*` 方法不能直搬**：`Subscription = event.Subscription` 是**活对象**（channel + 回调），不可序列化。必须接到板侧既有的 `observer.register/ack/unregister` + `event/gap/replay/synced` 帧上——这是"接上既有通道"，不是新设计。
- **归属**：105 个方法 → `driver/port`（每 unit 一个接口文件）；`gui/dependencies.go` / `tui/dependencies.go` 退化为再导出或删除。

### 8.3 受影响的包（精确清单）

| 包/文件 | 现状 | 动作 | 量 |
|---|---|---|---|
| `gui/dependencies.go` | 35 接口 105 方法 | 迁出 → 退化为别名或删 | 308 行 |
| `driver/port/*` | 8 接口 12 方法 | 扩容至 ~35 接口 105 方法 | 358 → ~1200 行 |
| `boot/driver_ports.go` | 7 字段折法 | 扩容至 28+ 字段（**板侧按 unit 分组，不平铺**） | 135 → ~400 行 |
| `gui/bridge.go` | 1207 行转发 | **基本不动**（接口形状不变，只改字段来源） | 0 |
| `tui/dependencies.go` | 11 接口 | 退化为再导出/删除 | 85 → ~25 行 |
| `boot/frontend_gui.go` / `frontend_tui.go` | 从 `application.Service` 取组件 | 改从 `DriverPorts` 取 | 小改 |
| `contract/hub/methods.go` + 各方法 DTO | 21 方法 | **26–30 条新方法**（按资源聚合，不是 105 条） | +600 行 |
| `application/hub/units/*`（15 个） | 不存在 | 新建：板侧状态 + 路由，**不是纯转发** | 每 unit 100–200 行 |
| `application/testdata/application_budget.json` | 钉着 `Service` 方法数与 `Components` 字段数 | 不新增字段即无需改预算 | 0 |

### 8.4 既有工作要不要撤回——逐项判断，结论：**不撤回任何已提交的工作**

| 已提交的工作 | 判断 | 理由 |
|---|---|---|
| P1 `driver/port` 8 接口 12 方法 | **保留，作为形状样例被吸收** | 形状是对的（ctx+error），只是范围窄；扩容而非重做 |
| P1 `Boot.DriverPorts` 7 字段 + `DriverPortsFromClient` | **保留，扩容** | 唯一折端口入口的地位不变 |
| P1 `DialDriver` / `tui_dial.go` | **保留** | 唯一拨号点，与搬迁无关 |
| P2 `board.shutdown` + `ProtoVersion 7` + `awaitDrained` | **保留** | 真退出级联是产品需求，与契约搬家正交 |
| P2 关窗恒隐藏 + 托盘级联 + `--exit-when-drained` | **保留** | 同上 |
| P3 `hello build_id` + 兼容矩阵 + 五产物 | **保留** | 混跑拒绝与版本面，正交 |
| P1 那个"**新造 6 个接口而非直接搬 gui 的**"决定 | **不再重复，但不回滚** | 当时只做承载链路、不想一次动 105 个面，是合理的取舍；现在全量搬，它正好是合并起点 |
| `-topology=mono\|split` | **保留到 B5 收口** | 唯一回滚点 |

**没有需要撤回的提交。**需要的是**合并 + 扩容**，不是撤回重做。唯一"早了"的是 P1 的模板——它选了"新造窄口径"，而结论证明"复用宽口径"更省；但那份代码本身一字不废。

### 8.5 新分批（每批可独立提交、可回滚）

| 批 | 内容 | 量 | 风险 |
|---|---|---|---|
| **B1** | 契约搬家：`gui/dependencies.go` 105 方法 → `driver/port`（补 79 个 `ctx`），`gui`/`tui` 退化为再导出；`DriverPorts` 扩容 | 中 | 低（不动协议、不动行为） |
| **B2** | `Subscribe*` 接 `observer` 通道（唯一需要"改造"而非"搬运"的契约） | 小 | 中 |
| **B3** | `boardunit` 分级契约（`Critical/Optional`）+ `server/` 收窄为纯 transport + 15 个 unit 骨架 | 中 | 低 |
| **B4** | 协议方法 26–30 条（**从接口签名机械映射**，DTO 直接别名 `protocol`/`dto`）→ 升 v8 | 大 | 中（升版 + 计数同步） |
| **B5** | 收口：`split` 转缺省、删 `SEELEX_TUI_HUB` / `tuiLocalDependencies` / `-topology=mono`（= `todo:11`） | 小 | 高（缺省换血） |

**工作量**：重写式 2–3 周 → **搬迁式 9–12 天**（省 40–50%）。最大头不是"设计"，而是 B1 的 79 个 `ctx` 补全与 B4 的 26–30 条协议方法。

### 8.6 三个省不掉的成本（诚实边界）

1. **79 个方法补 `ctx`**：类型别名让"改 import"成立，但进程内形状不能直接当跨进程契约。
2. **`Subscription` 三处**：活对象不可序列化，必须接 `observer` 通道。
3. **unit 不是纯转发**：`forwarding_boundary_test.go` 只硬性检查 `assembly.Service`，不会挡住 unit；但仓库纪律（`gui`/`tui` 注释反复写的"转发层不拥有判据"）要求 unit 必须持有**板侧状态**（在册/驻留/租约/看板），否则它是第二份转发层。**好消息**：`architecture_budget_test.go` 的 `ServiceMethodCount` 与 `Components` 字段上限**不构成阻塞**——搬迁不新增 Service 方法、不新增组件字段。

## 9. 搬迁之后：还差 HANDOFF 的哪一层（议程依据）

### 9.1 用 `2026-11-08-subsession-isolation/HANDOFF.md` §4 的目标拓扑逐层对照

| 层 | HANDOFF 设想 | 搬迁（B1–B4）完成后 | 状态 |
|---|---|---|---|
| 前端层 `gui / tui / bot` | 只渲染，不 import 实现层 | 只认 `DriverPorts`；`test/tui_imports_test.go` 门禁 | ✅ |
| `driver/*`（hubclient） | 前端唯一出口 | `DialDriver` 唯一拨号点 | ✅ |
| **hub** | 网关：只做「查归属 → 转发 → 翻译」，不持有运行时状态 | `boardunit` + 各 unit：持板侧状态（在册/租约），不含领域判据 | ✅ |
| `host.*` 上下行 | `deliver/interrupt/resolve/drain/kill` + `register/heartbeat/append` | 已有 | ✅ |
| **`seelex-sessiond` session 角色** | 一会话一进程，承载父会话 | 已有（`--role=session`），R1/R2 已判据化 | ✅ |
| **`seelex-sessiond` subsession 角色** | `--parent-upid` 指向父，承载 subagent / teammate | `SessiondRoleSubsession` 入口已建；但 `backend/multiagent`、`backend/workunit` 里 `exec.Command`/`os.StartProcess` **= 0 处**；`boot/sessiond_host.go:696 spawnSubsession` 是**父进程内 spawn** | ❌ **未做** |

**结论**：搬迁完成后，产品符合 HANDOFF 的**前两层**（"前端可随时死、会话活着"这条判据的全部前提），但**第三层（subagent / teammate 真进程隔离）一点没动**。"搬迁完就是符合 HANDOFF 设想的产品"这句话，对前两域成立，对第三域不成立。

### 9.2 第三层为什么排在议程前面（不是我想加活）

它不是候选讨论，是**已授权但未执行**的一条线：

- HANDOFF 开头写明：「**前提已由用户拍定：真起进程，不是只备契约**」；
- HANDOFF 有阶段 0–4 的逐阶段判据（131 行交接文档）；
- 阶段 0 的交付物已写完：`docs/2026-11-09-subsession-dataflow/README.md`（284 行）；
- `SessiondRoleSubsession` 现在是**挂着没人调的半成品入口**——死代码每天在付利息。

### 9.3 议程（修正版，待拍板）

| 序 | 项 | 依据 | 备注 |
|---|---|---|---|
| 1 | 搬迁 **B1–B4**（契约搬家 + unit 分层 + 协议 v8） | 本文 §8 | — |
| 2 | **HANDOFF 阶段 1–4**（subsession 真进程隔离） | HANDOFF 逐阶段判据；用户已拍板 | 目标拓扑的最后一层 |
| 3 | **A1 首次运行闭环**（安装 → 配 accounts → 跑通一个任务，30 min） | `docs/product/roadmap-2026.md` §5 阶段 0 验收 | 三域架构的唯一实测验收 |
| 4 | **B5 收口**（删 `mono` / `SEELEX_TUI_HUB` / `tuiLocalDependencies`） | 本表 §8.5 | **必须排在 A1 之后**：`mono` 是运行期回滚开关，删它等于把回滚手段换成"重编产物" |
| 5 | 上级 dot（A2A 星型拓扑） | `2026-10-28-service-split-performance-dot`（development-plan 到 S05） | roadmap 把它放在**阶段 2（2027 H1）**，不宜提前 |
| 6 | 产品化其余（release 一键启动 / 快速开始 / 错误码可读化 / 账号池 UX） | roadmap §4 未勾选项 | — |

**一条顺序上的硬耦合（建议采纳）**：HANDOFF 阶段 2/3 需要的新方法（扩 `host.subsession.spawned/exited` 载荷、子代理读面）**应并入 B4 的 v8 一次升版**，不要分成 v8、v9 两次——每次升版都要同批改 `hub_test.go` 计数、`read_test.go` 拒绝样本与兼容矩阵。

### 9.4 更正记录（避免后人重复踩）

- 本文早期版本曾把「`host.query` / `host.query_result` 有契约无实现」列为"协议完整性债"。**该结论作废**：`contract/hub/methods.go` 里 `host.query` 命中 **0 处**，HANDOFF §10 整节已标注「已被推翻，仅作历史稿……代码里不存在，不要实现」。当时的误判来自读控制台乱码输出——**中文文档请用 read 工具读，不要用控制台打印后臆断**。
- HANDOFF §3 的「`SessiondRoleSubsession|ParentUPID` 全仓只命中该文件自身」**已过时**：现在 `application/hub/server/hostlink.go`、`lease.go`、`lru_rpc.go` 均有 `ParentUPID` 处理（hub 侧从属登记已落）。仍成立的是"子进程未被真正拉起"。

## 10. subagent 与 teammate 是两种产品语义（用户拍定）

### 10.1 语义（本文的判据，不是实现细节）

| | subagent | teammate |
|---|---|---|
| 产品语义 | **本地的工具调用**——一次调用、一次返回，生命周期不出父会话 | **一个持久的工作个体**，日后可能成为一个 dot 或其他节点的实体 |
| 隔离形态 | 父进程内 **goroutine**（既有架构决策，保持不变） | **独立 `seelex-sessiond --role=subsession` 进程** |
| 跨进程理由 | 无——工具调用不需要自己的身份、租约与被审计的时间线 | 有——它要能被外部节点寻址、能独活、能被单独收尸 |

**这一条推翻了 HANDOFF §1 的概括**（原文写"把 subagent / teammate 都从 goroutine 改成独立进程"）。subagent 侧**不该**进程化：那会为一个"本地工具调用"凭空引入进程边界、租约、收尸与一份要同步的事实。

### 10.2 代码现状：委派判据本来就不含 Kind（**语义已符合**）

`backend/engine/assemble/runtime_subsession_spawner.go:80` 的 `delegateWorkerRound` 自述判据只有两条：

```
判据只有两条：注入了端口（spawner != nil）且这一轮不是对话轮次（DialogueOnly）。
```

而它挂在 `RunWorker`（teammate 作业）入口上；subagent 走的是 `backend/multiagent` 的进程内 goroutine + `SetSubagentToolCallback` 投影，**根本不经过这条分支**。所以：

- **teammate**：`KindTeammate` → `RunWorker` → 注入 spawner 时委派成独立进程（阶段 1–4 已接线：结果回读 `24ed01a0`、折进父回合 `f99b88bf`、交活 + 子自行退出 `80d6a606`）；
- **subagent**：进程内 goroutine，逐字节保持既有行为。

结论：**"subagent 协程 / teammate 进程"这个产品语义，代码已经符合**，不需要新增隔离机制。HANDOFF 阶段 1–4 里"把 subagent 也进程化"那一半**应当撤销**，其余（teammate 侧）已就绪。

### 10.3 但有三处"叙述失真"要修（自动化门禁抓不到的地方）

| # | 位置 | 失真 | 应改为 |
|---|---|---|---|
| 1 | `backend/workunit/ports.go` `SubsessionSpawner` 注释 | 自述"把一个 subsession（**subagent / teammate**）真的拉成独立进程"——实际只有 teammate 走 | "只服务 teammate（作业型 worker）；subagent 是父进程内的本地工具调用，不走此端口" |
| 2 | `backend/workunit/ports.go` `SubsessionSpawnRequest.Kind` | 值域含 `KindSubagent`，注释又写"描述性标注，**不是分支判据**"——注释在暗示一个不存在的能力 | 要么删掉 `KindSubagent` 值域，要么明确标注"仅为记录/审计标注，永不作判据" |
| 3 | `boot/subsession_spawn.go` | 同文件两处矛盾：常量注释写"（**默认关**）"，纪律 4 写"**默认就委派**（`wi-m5-default-on` 起）：只有显式 `SEELEX_SUBSESSION_PROCESS=0` 才关" | **已用代码定案：默认开**（`boot/sessiond.go` 的 `subsessionProcessEnabled` 只把 `0/false/off/no` 判为关），注释只留这一句；另注：`attachSubsessionSpawner` **确实在代码里**（`boot/sessiond.go:396`，构造安装），此前"已不存在"的说法有误——要补的是注入引擎那一格 `runtime_deps.go:107` |

第 3 条**已定案**：默认开。所以用户首次运行时 teammate 走**真进程**（`sessiond --role=subsession`），
`SEELEX_SUBSESSION_PROCESS=0` 才回到进程内；`boot/sessiond_host.go` 里"（默认关）"的注释与
"`%s=1` 才委派"的回显也按这一句一并改正。

### 10.4 议程修正（相对 §9.3）

§9.3 的第 2 项"HANDOFF 阶段 1–4"**缩水**为：

| 原估 | 修正后 | 量 |
|---|---|---|
| 阶段 1：真拉子进程 | 已就绪（`SubsessionSpawner` + 收尸 + Job/父存活双兜底） | 0 |
| 阶段 2：写探针扩载荷 | 已有 `host.subsession.spawned/exited`（含 pid/role/parent_upid 的扩载荷是否已带，需按 §10.3 定案时一并核） | 小 |
| 阶段 3：读面 | 已有 `execution.subagent_list` + `SessionEntry.subsessions` 投影 | 小 |
| 阶段 4：结果返回 | 已就绪（`24ed01a0`/`f99b88bf`/`80d6a606`） | 0 |
| **新增**：三处叙述失真 + 默认开关定案 | §10.3 | **小** |
| **撤销**：把 subagent 进程化 | 与产品语义相反 | — |

### 10.5 审美评估：决策是否保持了这个仓库的品味

这个仓库的审美特殊之处：**它是"机器可判定的审美"**——`forwarding_boundary_test.go`（AST 查单行转发）、`owner_import_boundaries_test.go`（import 白名单）、`architecture_budget_test.go`（406 行预算）、`package_boundaries_test.go`。taste 不靠 review 口头相传，而写成可执行断言。

| 决策 | 判断 | 依据（code-aesthetics 规则） |
|---|---|---|
| lift & shift（复用既有 105 方法签名） | ✅ | "已有 API/工具能表达，就不要新造轮子" |
| 按资源聚合协议（105 → 26–30） | ✅ | "不堆装饰"：不为每个方法造一条协议 |
| 领域 unit 分层（boardunit 只持状态+路由） | ✅ **前提是 unit 持板侧状态** | "函数短小、单一职责"；若 unit 沦为纯转发则 ❌ |
| subagent 协程 / teammate 进程 | ✅ | "**不做超前抽象**：等出现第二个真实用例再抽象"——本地工具调用不需要进程边界 |
| 现状：三套端口并存（gui/tui/driver） | ❌ | "边界只有一处"被破坏；搬迁正是修它 |
| 风险：为 dot 提前造协议 | ❌ 应避免 | "为假设中的未来设计接口，是给自己和后来者挖坑" |
| 本轮发现：同文件注释自相矛盾 | ❌ 真实缺陷 | 见 §10.3 第 3 条 |

**一条方法论**：自动化门禁只能抓结构违规（import、转发层、行数预算），抓不到**叙述失真**——注释说 A、判据做 B。后者只能靠人读，而它比前者更危险：读的人会以为知道了真相（本文档 §9.4 的 `host.query` 误判就是这样产生的）。

## 11. "共享模型 ⇒ 统一独立进程"成立吗

### 11.1 事实：它们确实是同一个模型的三层

`backend/workunit/contract.go:68` 的 `Kind` 注释是仓库自己的判词（原文）：

> Kind 标记一个工作单元属于哪一层。它是描述性的（日志、审计、看板，以及恢复说明的前缀族见 `RecoveryNote`），**不是**实现里的分支判据：**实现若出现 `if kind == KindTeammate` 这类判断，说明契约没抽对。**

三层同属一个模型，且是递进继承：

| Kind | 契约定义（同上文件） |
|---|---|
| `KindJob` | 只有后台运行与结果回传，**没有现场、没有持久会话** |
| `KindSubagent` | 一件活一套 worktree 现场 + 一个自己的异步会话，**跑完即清（现场临时）** |
| `KindTeammate` | 在 subagent 之上**增装配与 leader 调度**；现场与会话**归 team 托管，`team_close` 才真正结束与删除** |

共享的东西是实的：同一个 `Kind` 类型、同一份 `Scene`/`Record`、同一个 `ProgressOf`/`RecoveryNote`、同一个 `jobs.Sink`、同一个域 `backend/multiagent`。**"同一模型下的不同派生"这个判断成立。**

### 11.2 但分界线不在 Kind，在同一条注释里已经写明的**生命周期**

| | `KindSubagent` | `KindTeammate` |
|---|---|---|
| 现场 | 跑完即清（临时） | 归 team 托管，`team_close` 才删 |
| 生命周期终点 | 一件活干完 | `team_close` |

进程边界买到的是三样东西：**能独活、能被外部寻址、能单独收尸并留自己的时间线**。

- `KindSubagent` 的契约明写"跑完即清、现场临时"——它的身份只在这一轮里存在，**不需要独活**；
- `KindTeammate` 的契约明写"`team_close` 才真正结束"——它的生命**必然**超出父回合，所以**必须**独活。

所以可判定的规则是：**这一层的生命周期是否可能超出父回合？**超出 → 独立进程；不超出 → 进程边界只带来开销。

### 11.3 结论：该统一的不是"进程形态"，是"执行核"

现在真正贵的东西不是"两种隔离形态"，而是**两条执行路径**：

- teammate：`teamwork/executor.go` → `runner.RunWorker` → `delegateWorkerRound`（可能委派）
- subagent：自己的 goroutine + `LiveDispatcher`（`live_dispatch.go` 的 `Subscribe`/`Broadcast`/`HistoryPage`，**进程内 channel**）+ `SetSubagentToolCallback` 投影

两条路 = 两份 bug 面、两套进度上报、两处"子进程退出后怎么收尸"的推理。而 `Kind` 注释要的正是"一套实现、Kind 只是标注"——**现在没做到，这才是缺陷**。

**建议的做法（顺序很重要）**：

1. **先抽共享执行核**：`RunRound(Scene + Member + Task) → Record`——给一层，两处调用；
2. **两种宿主**：subagent 在父进程内跑这个核（`LiveDispatcher` 直连）；teammate 在独立进程里跑这个核（`LiveDispatcher` 换成事件流）；
3. **宿主选择按 11.2 的生命周期判据**，不按 `Kind` 分支——否则又落进"`if kind == ...` 说明契约没抽对"那句话里。

这样"两条路径"收敛成"一个核 + 两种宿主"，bug 面只有一份，而隔离形态仍由产品语义决定。

### 11.4 什么情况下才该真的统一进程

只有一种：**`KindSubagent` 的契约被产品改了**——比如它需要跨会话交结果、需要被外部节点寻址、或需要在父回合结束后继续跑。那时把 subagent 也放进独立进程，且**不需要重抽执行核**（核已抽好，只换宿主）。

在此之前统一进程，买到的是"形态一致"的审美快感，付出的是：并行 subagent 的进程数 = 并行度、每个进程一份 runtime 内存、`LiveDispatcher` 的进程内 channel 全部要改成事件流。**用可逆的顺序做**：先统一实现，再统一形态——反过来的话，形态统一了而实现仍两份，等于把两种代价都付了。

## 9. 进度台账（滚动更新，2026-11-03）

### 9.1 §2.2「server/ 文件归位」已完成的两刀

| 下沉内容 | 去处 | 提交 | 判据 |
|---|---|---|---|
| 承载可观测整块（`hostPresence` + 两张登记表 + 判据） | `application/hub/units/boardunit/presence.go` | `996bab6f` | `units/boardunit/presence_test.go`（重注册不换阶段 / 未知阶段与空 ID 不写 / drained 钉死且不抹 pid / 快照升序 / 前端快照是副本 / 垃圾注册不造行） |
| 子代理读面投影 + `(sub_id,seq)` 去重方向 | `application/hub/units/subagentunit`（`ListProjection` / `MergeProgress`） | `996bab6f` | `units/subagentunit/projection_test.go`（空集合投影成 `[]` 且不共享底层数组 / 乱序旧帧报 duplicate / 更大 seq 落地 / 空 state 保留阶段 / 不改写入参） |

`server/presence.go` 退化为 11 个一条语句的转发，只为保住 `server` 包内既有名字；线上行为、方法名、回执形状、错误码一字未改。

### 9.2 有意没搬（写在各包 doc.go 里）

`lease.go`（576 行）、`hostlink.go`（480 行）、`lru_rpc.go`（424 行）——要 `conn` 与写帧；
`board_shutdown.go`——逐步写帧的编排；`sweep_timer.go`——goroutine 生命周期。
搬它们必须先把"conn / 写帧"拆成窄接口，属**改结构**而不是纯搬，另开工作项，不得与纯搬混提交。

### 9.3 §4「关键 / 边缘」现状缺口回填

- 缺口 1（`Complete()` 全当关键）已由 `wi-m2-driverports` 结案：`driverPortGrades` 是唯一事实源，`Critical()` / `Optional()` 由它派生且每条带人话，`test/driver_ports_grade_test.go` 做 43 接口逐格台账 + 三向对账（已接 9 / 下批 18 / 不接 16）。
- 缺口 3（TUI `Dependencies` 的边缘兜底先例上升为统一契约）部分回收：`boot/tui_hub_ports_test.go` 现在钉住"关键缺 → 拒绝启动并点名 / 边缘缺 → 降级可用 + 一行日志（生产 stderr 也断言）"。
- 缺口 2（`frontend_gui.go` 的 `guiResidency()` 失败只打 stderr）**仍未做**，归 W3/W8。

### 9.4 §3「unit 新增方法」一栏的现实

表里 13 个 unit 的 31 条协议方法**今天一条都没有**。第三批（`wi-m3-policy-workspace`、`wi-m3-conversation`）的做法是把这件事变成会红的判据：`driver/hubclient/mono_only.go`、`driver/hubclient/conversation_faces.go` 两份台账 + 真管道逐格钉（契约无此方法 / 客户端本地就拒 / 板子 `hello.implemented` 无 / 原始帧被 `UNKNOWN_METHOD` 拒且连接不死）。W4 每接一条，台账门禁立刻红，逼同批补「契约 + handler + hubclient + DriverPorts 字段 + 分级 + 调用方」。

### 9.5 W4 之前必须拍板的端口形状变更（搬之前先拆）

1. `WorkspaceCatalog` 里混着 4 个写方法（`SetWorkspaceEnvironment` / `DeleteWorkspaceEnvironment` / `SetDefaultWorkspaceEnvironment` / `CreateWorkspaces`）——接 `workspace.write` 前必须拆到写面，否则权限档与审计会漏。
2. `ConversationSessions` 读写焊在一个接口（D7 无落点）：拆 reader / chatter。
3. `Chat` 没有幂等键（`turn.on` / `interaction.answer` 都有 `client_msg_id`）。
4. `Queue` 按投影下标寻址、回执不带 revision（owner 内部 `BumpRevision` + `PublishSnapshot`）。
5. `HistorySearch` 的 `limit` 与 `dto.SearchResult` 的 token 预算口径未定。

### 9.6 M4 交付事实（2026-11-04）

| 工作项 | 提交 | 交付的是什么 |
|---|---|---|
| `wi-m4-rest-faces` | `efdab308` | 六面十格台账（`driver/hubclient/rest_faces.go`）：`online 1 / mono_only 4 / edge 5`；19 个方法名逐条钉在真管道上（18 个"必须不存在"+ 1 个"必须存在"）；4 条变异各打在不同判据上 |
| `wi-m4-product` | `eb71a504` / `b8a35df2` | `scripts/release.sh`（只打包，复用 `build-dev.sh`）、`scripts/start.sh`、`boot/diagnose.go` 的 `[ok]/[MISSING]/[DEGRADED]/[UNVERIFIED]` 清单、`quickstart.md` |
| `wi-m4-quota-ui` | `083212a6` | 装配端口 · 请求额度面板：真有来源的只有两处（`AccountDetails.base_url`、仅 DeepSeek 有的 `AccountBalance`），其余五类逐条标"未接线"并写清为什么 |

**`--diagnose` 的一条硬事实**：它的清单与 `boot/driverPortGrades` 同源，不是另抄一份说明文字；三种"板不在"给三条不同下一步。

**`--board-only` 的真实语义**（W7 实测后改的）：起板 + 跑一次诊断 + **脚本退出时按 EXIT trap 停板**。不存在"只留板、脚本退掉"这个模式——`quickstart.md` 之前写"板留着继续跑"是错的，已改。

### 9.7 M5 · W7 首次运行闭环代跑结论（D24）

判据：安装 → 配 accounts → 跑通一个真实任务，30 分钟内。

- **端到端 5 分钟**（含两处缺陷定位与一次改码重编）；正路约 1 分钟。
- **真实回合 2 次**（各 <1s，未重试烧额度），事件链 `turn.started → item.delta×5~7 → turn.completed` 与板日志 `host.append ok` 对齐。
- 完整步骤见 `w7-run-report.md`。

**代跑当场挖出的三个真缺陷**（都是"文档/产物说有、真跑却没有"那一类）：

1. `26cdd223` — `DeriveInstallID` 没有先转绝对路径：按文档用 `--state-dir .\state` 起板、诊断用绝对路径连，会派生出两个 `install_id` → `HUB_MISMATCH`「认错板子」、清单九格全 `UNVERIFIED`。
2. `36d2f620` — `boot.HubHostLauncher` 全仓零调用点：发布出来的 `seelex-hub` 对冷会话 `turn.on` 一律回 `HOST_UNREACHABLE`。这条不跑真链路根本发现不了。
3. **未修** — 会话行不落盘：`metadata/message.json` 恒 `total_rows:0`、`session.snapshot` 回 `rows:[]`，真实回合在界面上看不见。线索：该文件 `updated_at` 恰等于 `turn.completed` → 写了一次空表。已单列 `wi-m5-session-rows`。

**split 证据分档（照实，不合并成一句"已通"）**：

- 成立：三进程同时在场（hub / sessiond / 驱动连接）；回合在宿主进程执行（板日志 `[hub] 唤醒：session=… reason=turn.on`）；读面走 `host.invoke`；TUI 驱动形态 `observer.register kind=tui → synced → session.list → session.snapshot`。
- **未成立**：`-topology=split` 仍被 `boot/frontend.go:38`、`boot/app.go:128` 的 `splitNotWired` 显式拒绝；真实回合的发送方是 `debug rpc`（`kind=debug`）而不是 TUI 前端；TUI 空板时没有"新建会话"入口。

**由此更正 W8 的尺寸**：不是"删三个开关"，而是两步——①让 split 真能起来（前端进程与板分居，前端只经驱动端口读写），验收用 W7 那句没成立的判据"关掉前端不影响会话"；②split 通了之后才删 `SEELEX_TUI_HUB` / `tuiLocalDependencies` / `-topology=mono`。

### 9.8 计划口径更正（三轮复核累计）

| 计划里写的 | 代码/实测是 | 处置 |
|---|---|---|
| §4 M2 行"`DriverPorts` 7→28+" | 本批做不到也不该做：`hubclient` 今天只实现 43 格里的 9 格，其余 34 格缺的是协议面 | 台账门禁已把这个缺口变成会红的判据，W4 每接一个方法就逼同批补字段+分级+调用方 |
| §3 `sessionunit` 的 `session.{fork,delete,archive,meta}` | 这四个方法契约里没有、板 handler 表里也没有 | 端口头部对照表已改成"板上没有、mono 专有、要接先给板补方法" |
| §3 `sshunit` 6 条方法 | 代码 `SessionSSH` 只有 3 个方法 | 端口注释已按代码现状写，plan §3 这格以代码为准 |
| §3 account 7 / goal 2 / media 4 / ssh 6 | 代码实测 account 5 / goal 2 / media 3 / ssh 3（换算关系已写进端口注释） | 同上 |
| §4 M3 行"policy/workspace 面接入"、"conversation 面接入" | 实际交付是**入账 + 判据**（契约里确实一条方法都没有，处置正确） | 本表即更正：别读成"已接" |
| §4 M4 行"其余 unit 面接入" | 同上：十格里只有 1 格 online，其余是 mono_only / edge 入账 | 同上 |

### 9.9 遗留清单（按"谁来接"分）

1. **W4 之前必须拍板的五处端口形状变更**（§9.5）——一条都还没做。
2. **`server/` 收窄还剩五处**：`lease.go`(576) / `hostlink.go`(480) / `lru_rpc.go`(424) / `board_shutdown.go` / `sweep_timer.go`，搬它们要先拆 `conn`/写帧的窄接口（属改结构）。
3. **`Supervisor.Boot` 今天零调用方**，调用点在 W8 的 split 启动路径。
4. **board 三格读面**（`tool_record.board` / `SessionLive` / `SessionPage`）推到 W8 前再补，接线时那条"三格必须零条方法"的钉子必须翻转。
5. **发布包里 `seelex-hub.exe` 仍是旧行为**（`36d2f620` 之后需重新 release），安装目录里那份已换新、`SHA256SUMS` 因此失配。
6. **两个时序脆点待空载复验**：`TestNestedTeammateToolCallDoesNotBlockHistorySwitch`（`nestedSwitchBudget=500ms` 写死的耗时预算）、`TestSessiondHostRunsTurnAndPushesContinuousTimeline`。
7. **`frontend_gui.go` 的 `guiResidency()` 失败只打 stderr**（§4 缺口 2），归 W8。
8. **TUI 空板没有"新建会话"入口**，端到端发回合要等它补齐。

### 9.10 M5 空载复跑与 M6 修补（2026-11-04，本节更正上文的过时结论）

**空载全量读数**（verifier 自跑，机器空载、串行）：`go test ./... -count=1` → 186 包 = **164 ok + 22 no test files，0 FAIL**，255.2s，exit 0。
口径缺口（自拆自查）：该命令不带 `-tags gui`，仓里 9 个 `//go:build gui` 文件不在"全量"内；补跑 `-tags gui ./boot/ ./gui/` → ok 23.6s / ok 3.7s，0 FAIL。

**对上文三处的更正**：

| 上文写的 | 实测 | 处置 |
|---|---|---|
| §9.3 缺口 2「`guiResidency()` 失败只打 stderr，仍未做」 | **已做**：`boot/frontend_gui.go:115` + `boot/gui_residency_policy_test.go`，`-tags gui` 绿 | 作废该条 |
| §9.7「`-topology=split` 仍被 `splitNotWired` 拒绝」 | **已翻转**：split 对 TUI 真接通（`6d208a5f`），只剩 `boot/split_frontend.go:118` 的 `splitFrontendNotWired` 拒绝 gui/headless/backend | 以本节为准 |
| §9.5 五处端口形状变更 | 逐条核过（`driver/port/workspace.go:42`、`conversation.go:77/84/92`）：**一条都没做** | 保留为 W4 前置 |

**空载仍红的真缺陷（M6 在修）**：

1. `TestSessiondHostRunsTurnAndPushesContinuousTimeline` 空载 `-count=20` → 16 绿 / 4 红（**20%**），4 次全在 `test/sessiond_host_test.go:192`，3 次 errno 32、1 次 errno 5。根因：`boot/sessiond_inflight.go:93 ReadInflight` 裸 `os.ReadFile` 与 `boot/sessiond_host.go:474 Clear` 抢同一标记文件，**写侧有 `boot/fs_busy_retry.go` 重试层、读侧没有**。
2. `-race ./application/hub/server/` **真红（非偶发）**：
   - 生产：`sweep_timer.go:44 sweepWG.Add(1)`（Serve）vs `:93 sweepWG.Wait()`（Close）是 WaitGroup Add-vs-Wait 误用 → Close 可能先返回、扫描器漏停，Shutdown 后仍 sweep，最坏 panic；
   - 测试：`subsession_deliver_test.go:70-92` 的 `expectNoFrame` 超时后不收回 goroutine，下次双读 `bufio.Reader`（会**偷帧**，让"没有帧"这条判据本身不可信）。
3. `nestedSwitchBudget=500ms`（`test/repro_nested_session_switch_latency_test.go:49`）是写死墙钟：`-count=5` 全绿、加全量 6/6，但属"绿但脆"，判据应改为事件等待。

**另外两条更正**：

- `boot/frontend.go` / `boot/frontend_tui.go` / `boot/residency.go` / `boot/split_frontend_tui.go` 四处注释被复核列为"仍说第二步再删"——**逐行读过原文，是误报**：它们写的是"W8 第二步删掉了…"，描述已发生的事实，不动。
- `quickstart.md` §7 的 split 行原写"不可用（未接线）"，已与事实相反 → 改成「TUI 已验证；GUI/headless/backend 仍不可用」，并补上"会话行落盘"那一行的已验证结论。

### 9.11 M6/M7：验收后修补的三条真缺陷（2026-11-04）

**M6（空载实测出）**

1. `ReadInflight` 读侧无重试 —— `9045cf4d` + `c332af82`。读侧 busynerr 集合单列 `{32,33,5}`，窗口沿用写侧 `10 × 20ms`。**没有合并三套集合**：`fsRenameBusyErrnos` 已含 5（rename 覆盖路径），删除语义 `fsBusyErrnos={32,33}` 刻意不含 5（删除时的 ACCESS_DENIED 是只读/权限属性，重试只是把同一个错误晚 200ms），且被 `TestFileBusyClassification` 钉住。判据 `-count=20` 三轮 60/60 绿。
2. `sweep_timer.go` 的 WaitGroup Add-vs-Wait —— `38162d9a`。`Add`/`Wait` 在同一把 `sweepLifeMu` 上线性化，`sweepClosed` 置位后连 `Add` 都不做。**判据做在缺陷点上**：只读轮数抓不到这条（第一跳前信号已关、`SweepTicks` 仍为 0），故新增读面 `SweepLoopStarted()` + `TestSweepTimerNeverStartsAfterClose`。
3. 测试夹具双读 —— `9e82d24d`：同一时刻只有一次读在飞，超时只是"这一轮不等了"，不留第二个读者偷帧；刻意保留"观察者故意不读→管道写满→写超时摘掉"那格判据。`fbf5ca4a` 另修 `TestTerminalGapThenReregisterReplays` 的脆弱前提（"容量 1 + 先不读 = 必然溢出"不成立，小帧被 64KB 管道吸掉，老代码 4/10 红）→ 改成先发 1MiB 让溢出结构性成立。

**M7（`-race` 预存 flake，旧代码同位置同报错）**

4. accept 的等待对象被提前还给系统 —— `36938643`（红）+ `80c8a387`（修）+ `c48b5232`（README 两条硬规则）。两层同一处原因：
   - `Close` 关 `stopEvent` → 正在 `WaitForMultipleObjects` 的 Accept `WAIT_FAILED`（`等连接: The handle is invalid.`），`Serve` 永不退出；
   - 被放弃的在途连接还掉 `OVERLAPPED`/事件后，下一次 Accept 新分配的对象复用同一堆地址/句柄值 → 新连接拿到别人的完成状态（`ERROR_IO_INCOMPLETE` / `STATUS_CANCELLED`）→ 旧形状丢弃实例 → 客户端连接成孤儿（读不返数据也不返 EOF）→ hello 5s 等不到回帧。
   修法：**决策只看事件**（事件已 signal 就交读循环验货，完成状态不参与决策）+ 等待对象进保活表 `retireWait`、`Close` 不再关 `stopEvent`。
   变异：M1（决策层）/M2（stopEvent）确定性红；**M3（在途连接不保活）未红**——该分支只在 reap 的 20ms 窗口内等不到完成时才走到，目前只有现场日志支撑，缺可注入的钩子，记为已知缺口。

**环境两坑**（已入 `.gitignore`，`fa1fd732`）：`go test ./boot/` 在包目录留 `.lock`/`_1/`/`_2/`；仓库内任何目录放 `.go` 草稿都会进 `go build ./...`（`tmp/overlay/` 曾让 build 红在 `undefined: Server`——ignore 只影响 git，不影响 go 的路径遍历）。

### 9.12 收官复跑与一次"不是缺陷"的结案（2026-11-04）

**全量**：`go test ./... -count=1` → **164 ok + 23 no-test 包，0 FAIL，exit 0**（`tmp/final-full-2.log`）。

**一次挂死，判定为环境 stall 而非缺陷**（证据链完整，别下次又当"偶发"糊过去）：

| 观察 | 数值 |
|---|---|
| 挂住的进程 | `backend/engine/context/seelectx` 的测试二进制，`-test.timeout=10m0s` |
| 挂住时长 | > 9.5 分钟 |
| CPU 时间 | **0.06s**（有 147 句柄、19 线程，但几乎不消耗 CPU） |
| 自己的超时 dump | **没有打出**（若在跑用户代码，10 分钟必打 `test timed out` + 全 goroutine 栈） |
| 同一包单独跑 | **ok 0.978s**，13 条用例全绿 |
| 同命令重跑全量 | 该包 **ok 2.575s**，整轮 164 ok / 0 FAIL |

判定：**执行环境把进程挂住**（新编译 exe 首次执行被扫描一类），不是代码死锁。

**判别方法（写下来，下次直接用）**：①看 CPU 时间有没有增长；②看它自己的 `-test.timeout` 有没有打 dump——**没打**就是根本没被调度；③同包单独跑一次，秒级绿即排除死锁。
本项目真出现过的两处死锁都有栈（`gui` 的 `Bridge.Start` 持锁再抢锁、命名管道 `Close` 的取消落空），且 `-timeout` 能打出栈——**能打出栈的才叫死锁**。
