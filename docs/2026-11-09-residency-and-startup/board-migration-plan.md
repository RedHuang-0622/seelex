# 板端搬迁施工图（判据：手机端 + 上级 dot；边界：领域 unit）

> 状态：施工图（未开工）。上位文档：`README.md`（P0–P3 已完成）。本文回答四个问题：
> 哪些面必须搬到 board、搬迁后**按什么边界切模块**、怎么分批、失败了怎么办。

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

当前：驱动→板 **21 条**、`ProtoVersion 7`。搬迁后预估 **26–30 条新增**（≈ 47–51 条），一次升到 **v8**。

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

**关键比例**：75 个方法面 ≡ 31 条协议方法（**2.4 : 1**）。逐方法搬是 75 条，那才是过度设计。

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
