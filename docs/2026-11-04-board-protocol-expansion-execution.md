# 板协议扩容：搬迁表 + 搬迁方式 + 阶段安排（2026-11-04）

> 结论先说：**"简便补充方式"不需要发明，仓库里已经有四条现成的缝**；缺的只是把它们串成"按 unit 批量接"的统一入口。
> 本文只做执行编排，不重复既有判定：35 个端口的"搬/受限搬/不搬"沿用 `docs/2026-11-09-residency-and-startup/board-migration-plan.md §1`；43 个接口的接线状态以 `test/driver_ports_grade_test.go` 的台账为准（那是判据，不是文档）。

---

## 0. 观察到的四条现成缝（带位置）

| # | 缝 | 位置 | 今天能干什么 | 关键纪律 |
|---|---|---|---|---|
| 1 | **板侧分派已是表驱动** | `application/hub/server/server.go:520` `dispatch` → `methodHandlers[frame.Method]` | 加一条板方法 = 表里加一行 + 一个 handler 函数 | 未知方法显式 `METHOD_NOT_IMPLEMENTED`，不静默 |
| 2 | **`host.invoke` 隧道（v8）** | `application/hub/server/host_invoke.go`（115 行）+ 宿主 `HostOptions.Invocations map[string]InvokeHandler` | 板 → 宿主"请求/回执配对"调用，15s 超时、错误原样上抛、`ErrHostNoReply` 单独 sentinel 区分"宿主没答"与"宿主说它失败" | **未注册 → `METHOD_NOT_IMPLEMENTED`：隧道不等于任意透传**（靠注册表白名单） |
| 3 | **线上形状单点声明** | `application/hub/reads_invoke.go`（18 行注释 + 类型） | 板侧与宿主侧引用同一份 Params/Result 类型，杜绝字段漂移 | **宿主 unit 方法名不是协议方法**：只出现在 `host.invoke` 的 `params.method` 里，**协议方法表与 ProtoVersion 都不动**（D22） |
| 4 | **台账门禁** | `test/driver_ports_grade_test.go`（258 行） | 43 个 `driver/port` 接口逐格 `wired/next/never` + 必填理由；**线上实现一出现而聚合体没加字段就红** | 台账不是文档：扩容不许偷偷发生 |

**样板已经存在**：两个读面（`session.snapshot` / `session.history`）就是这条路的完整示范——板侧 handler 大约 25 行（查归属 → 转 `InvokeHost` → 翻译错误），宿主侧 `boot/sessiond_reads.go:65` 用一张 map 注册了两个 unit。**再照抄 18 次，就是这次扩容的全部工作量性质。**

---

## 1. 搬迁方式：每格 6 个机械动作

| 步 | 改哪 | 产出 | 样板程度 |
|---|---|---|---|
| ① 协议身份 | `contract/hub/methods.go` + `contract/hub/<unit>.go` | 方法常量（逐字即身份）、`Direction` 归属、Params/Result 类型 | 半样板（类型要手写） |
| ② 线上形状 | `application/hub/<unit>_invoke.go`（新增，照 `reads_invoke.go`） | 板↔宿主共享的请求/回执形状，**只声明一处** | 样板 |
| ③ 板侧路由 | `application/hub/server/units.go`（新增） | `unitRoutes` 表一行 + 通用 handler：查归属 → 校验 → `InvokeHost` → `readFailure` 式错误映射 | **纯样板：一行** |
| ④ 宿主执行体 | `boot/sessiond_<unit>.go`（新增）+ 注册进 `Invocations` | 调 `application.*` 现有方法，不改业务逻辑 | 半样板（一次批量写） |
| ⑤ 端口实现 | `driver/hubclient/<unit>.go`（新增），`var _ port.X = (*Client)(nil)` | 实现既有 `driver/port` 接口（**接口早就写好了，不用新造**） | 样板 |
| ⑥ 接线与台账 | `boot/driver_ports.go` 加字段 + `test/driver_ports_grade_test.go` 改状态 + 前端桩换真实现 | 三处同对同错，由门禁逼出来 | 样板 |

### 1.1 两个"便捷补充"构件（本方案的核心建议）

**构件 A：`application/hub/server/units.go` —— 表驱动的通用 unit 路由**

```go
type unitRoute struct {
    Method   string // 驱动面方法名（协议身份）
    Unit     string // 宿主注册表认领的 unit 名（可与 Method 同名，读面就是这么干的）
    NeedsOwner bool // 多数要：先查会话归属，没有 owner → HOST_UNREACHABLE
    Local    func(s *Server, frame contracthub.Frame) (any, *contracthub.ProtocolError) // 少数本地格（如 policy.read 的静态部分）
}
var unitRoutes = []unitRoute{ ... }   // ← 新增一格 = 这里加一行
```

一个通用 handler 承担全部繁复：参数解析失败 → `BAD_FRAME`；查归属失败 → 原错误；`InvokeHost` 未绑定宿主 → `HOST_UNREACHABLE`；宿主没回 → `ErrHostNoReply`；宿主回了错 → 原样上抛。**这四件事今天在 `host_reads.go` 里写了两遍，第三次就该收表。**

**构件 B：ProtoVersion 批量升**
方法名是身份，但**版本号可以一批升一次**——现有协议就是 `v2` 加两个读面、`v4` 加孤儿面、`v7` 加收口、`v8` 加 invoke 隧道这么走过来的。**不要一格一升。**

### 1.2 一次搬迁的完整判据（每格都要，缺一条不算完）

1. **接到宿主**：`-topology=split` 下驱动调该方法 → 宿主执行体真收到（用例断言宿主侧看到的参数，不是只断言"没报错"）。
2. **没 owner 时显式失败**：`HOST_UNREACHABLE`，不是空结果。
3. **宿主没注册该方法时**：`METHOD_NOT_IMPLEMENTED` 原样上抛。
4. **台账三处一致**：`boot.DriverPorts` 字段、`hubclient` 实现、台账状态；`TestDriverPortsLedgerMatchesWiring` 通过。
5. **变异自证**：把该方法的错误映射改成"返回空值"，必须有一条用例红。
6. **前端不再报"未接线"**：对应格的 `UnwiredError` 不再出现（留一条反向断言：**没接的格仍必须报错**）。

---

## 2. 搬迁表（18 个 `next` 格 → 6 批）

> 状态依据：`test/driver_ports_grade_test.go` 台账（`portWired` 9 格 / `portNextBatch` 18 格 / 其余 `portNeverBound`）。
> 端口接口**全部已存在**于 `driver/port`（方法数已核实），本表不需要新建接口。

| 批 | 端口接口（方法数） | unit | 新协议方法 | 宿主 unit 名 | 执行体落点（今天） |
|---|---|---|---|---|---|
| **P0** | `Goals`(2) | goalunit | `goal.pause` / `goal.continue` | 同名 | `application/goal` |
| P1 | `Accounts`(7) 读面 | accountunit | `account.list` / `account.select` / `account.balance` | 同名 | 落点待核实（八成在 `application/assembly` + admin/store）；**凭据永不出主机，只下发非秘密字段** |
| P1 | `WorkspaceCatalog`(11) | workspaceunit | `workspace.read{op: envs\|tree\|file\|diff\|git_log\|repos\|changes\|commit}` | 同名 | `application/workspace` |
| P1 | `ToolRecords`(3) | toolrecordunit | `tool_record.board` | 同名 | `application/execution/toolrecord` |
| P1 | `References`(1) | referenceunit | `reference.tool_result` | 同名 | `application/reference` |
| P1 | `RoleSessionReader`(1) | roleunit | `role_session.read` | 同名 | `application/assembly`（角色会话读面） |
| P2 | `Queue`(2) | conversationunit | `queue.reorder` / `queue.recall` | 同名 | `application/conversation/queue.go` |
| P2 | `MessageEdit`(1) | conversationunit | `session.edit_and_fork`（**原子**，不许拆成分叉+提交） | 同名 | `application/conversation/edit` |
| P2 | `HistorySearch`(1) | conversationunit | `history.search` | 同名 | `application/history` |
| P2 | `ConversationSessions`(3) | conversationunit | `conversation.{view,chat,recover}` | 同名 | `application/conversation` |
| P3 | `Switches`(8) + `RoleSettings`(12) | policyunit | `policy.read` / `policy.write` + `policy.changed` 推送 | 同名 | `application/policy`（12 个读写是同一张策略表的三个视图，**不拆 12 条方法**） |
| P4 | `WorkspaceActions`(7) | workspaceunit | `workspace.write{op: create\|bind\|write_file}` | 同名 | `application/workspace`（**板侧校验权限档 + 审计**） |
| P4 | `ComposerMedia`(4) | mediaunit | `media.attach` / `media.resolve` / `media.read` | 同名 | 落点待核实（媒体在输出侧）；**必须流式 + 大小上限，不许 base64 一把梭** |
| P4 | `WorkItems`(5) | workitemunit | `work_item.board` / `work_item.write` | 同名 | `application/execution/work_item.go` |
| P4 | `ScheduledTasks`(3) | scheduleunit | `schedule.list` / `schedule.edit` | 同名 | `application/admin/scheduler` |
| P5 | `SessionSSH`(3) | sshunit | `ssh.user_spaces` / `ssh.set` | 同名 | 落点待核实；**凭据永不出主机** |
| P5 | `Accounts`(7) 写面 | accountunit | `account.upsert` / `account.delete` | 同名 | 同上（受限搬） |
| P6 | `SessionForker`/`Deleter`/`Archiver`/`MetaWriter`(各 1) | sessionunit | `session.fork` / `session.delete` / `session.archive` / `session.meta` | 同名 | `application/session`+`store` |

**另有 2 格不是"没方法"而是"形状不同"，单独处理（不进上面批次）**：

- `SubagentInspector`(2)：要的是宿主**本进程**记录（`Detail`/`ClearTree`），板上只有 `execution.subagent_list` 投影。**建议不搬**，改为 GUI 侧加一格 `Dependencies.SubagentList port.Subagents`（已在 `wi-m9` 结论里记过）；要搬需新方法 `execution.subagent_detail`，语义变了，得先定 D19 口径。
- `SessionSubmitter`(2)：`SubmitToSession` 由 `turn.on{session_id}` 承载但 hubclient 未实现提交面；`WithImages` 依赖 P4 的 `media.attach`。**排在 P4 之后，一条就能补完。**

---

## 3. 阶段安排

| 阶段 | 内容 | 前置 | 产物 | 判据 | 规模（判断） |
|---|---|---|---|---|---|
| **阶段 0（P0）** | 只接 **`Goals`(2)** 一格，把 §1 的 6 步流程 + `units.go` 表 + `units_invoke.go` 形状 + 台账改动**整条跑通** | 无（`wi-m11` headless 可并行） | 一个可照抄的最小样板 + 一条端到端用例 | §1.2 六条全过；**这是"机制验证"批次，宁可只接 1 格也不许跳过变异自证** | 小（2 方法 + 表 + 用例） |
| **阶段 1（P1）** | 纯读五格：Accounts 读面 / WorkspaceCatalog / ToolRecords / References / RoleSessionReader | 阶段 0 跑通（表与形状已存在，本阶段只加行） | 5 个 unit handler + 5 条端口实现 + 台账 5 行改 `wired` | 每格六条；额外：**读面不改写权**（不申租约、不推 epoch），`workspace.read` 的 `op` 全枚举各一条用例 | 中 |
| **阶段 2（P2）** | 会话/对话写面：Queue / MessageEdit / HistorySearch / ConversationSessions | P1 的 `units.go` 表已稳定 | 同上 | 额外：`session.edit_and_fork` 的**原子性**用例（中途失败必须不留半条消息） | 中 |
| **阶段 3（P3）** | 策略面：Switches + RoleSettings 合成 `policy.read/write` + `policy.changed` | P2 完成（策略写面要 owner 与权限档） | 2 格 → 2 条方法 + 1 条推送 | 额外：**权限判定仍在宿主侧**（板不判），用例证明板只是转发 + 审计 | 中（方法少、语义重） |
| **阶段 4（P4）** | 工作区写 + 媒体 + 工作项 + 定时：WorkspaceActions / ComposerMedia / WorkItems / ScheduledTasks + `SessionSubmitter` | P3 完成；媒体需先定流式口径 | 5 格 | 额外：媒体大文件不许 base64；`workspace.write` 板侧审计落一条可核对记录 | 大（媒体是唯一有"新机制"的） |
| **阶段 5（P5）** | 受限搬：Accounts 写面 + SessionSSH | P4 完成；**凭据策略先定**（永不出主机，只下发引用） | 2 格 | 额外：**用例必须证明凭据字节不出现在任何回执帧里**（扫帧内容，不是看注释） | 中 |
| **阶段 6（P6）** | 会话生命周期补齐：fork / delete / archive / meta | P5 完成 | 4 格 | 额外：`delete` 与 `evict` **不许互顶**（evict 不删记录），各有反向用例 | 小（各 1 方法） |
| **收口** | 删 `boot` 的 mono 装配表 + GUI 25 格桩清零 | P1–P6 全部接线 | 一份"mono 只剩一种形态"的装配 | `gui/driver_stubs.go` 里 `UnwiredError` 归零；`-topology=mono` 与 `-topology=split` **行为一致**（同一套用例跑两遍） | —— |

**并行边界**：`wi-m11-headless-split`（headless 改吃端口）与阶段 0 可以并行——两者都动 `boot/`，但一个动 `split_frontend*.go`，一个动 `sessiond_*.go` 与 `driver/hubclient/`。**阶段 0 之后必须串行**：同一张 `units.go` 表被多人同时加行会冲突。

---

## 4. 与既有文档的关系（别重复造）

| 已有 | 用它做什么 | 本文件补什么 |
|---|---|---|
| `board-migration-plan.md §1`（35 格判定） | "搬/受限搬/不搬"与目标方法名**直接沿用** | 只补"怎么搬"与"按什么顺序" |
| `test/driver_ports_grade_test.go`（43 格台账） | 状态唯一事实源；门禁已经会逼你记账 | 把 `next` 的 18 格排进批次 |
| `w1-contract-census.md`（逐方法 105 个） | 施工基线的逐方法账 | 本文件按 unit 聚合，不重列 |
| `reads_invoke.go` / `host_invoke.go` | 现成样板与隧道 | 抽成表驱动入口（`units.go`） |

---

## 5. 红线（扩容期最容易破的三条）

1. **隧道不是透传**：宿主只认 `Invocations` 里注册过的 unit 名。**不要**为了方便做一个"板把任意 driver 方法名直接转发"的通用口——那等于把权限与语义判据全丢给驱动。
2. **权限判定在宿主侧**（`contract/approval.go` 那条链），**板只路由 + 审计**。板侧出现"这个用户能不能改这个开关"的判断，就是走错了。
3. **凭据永不出主机**：`account.*` 与 `ssh.*` 的回执只许带非秘密字段；用例要**扫回执帧字节**，不是看注释声明。

---

## 6. 立刻可派的第一步

`阶段 0 / P0 = Goals(2)`：`goal.pause` / `goal.continue`，执行体今天就在 `application/goal`，是**最小的一格**，正好拿来验证"表驱动 + 隧道 + 台账 + 端口 + 前端换桩"这条链。

它的产出会成为后面 17 格的模板——**所以 P0 的判据要比别的批更严：六条全过 + 变异自证 + 一条不改业务逻辑的证明（宿主 handler 里除了转发不写任何判据）。**
