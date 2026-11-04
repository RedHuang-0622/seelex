# Hub 统一：会话交接（2026-11-04）

> 写给下一个会话的接手人。所有数字都是**实测**，命令附在文末；标「判断」的地方是我的判断，不是事实。
> 当前 HEAD：`ed05b251`（`main`），工作树脏文件只有用户自己在改的 `rsrc_windows_amd64.syso`、`scripts/make-icon.sh`（**不要动**）。

---

## 0. 一句话状态

板（`application/hub`）已经是唯一 hub；**TUI 与 GUI 两个前端都已作为 split 消费者真跑起来**（有跨进程与双观察者用例为证）；两份重复的"板上视图缓存"已抽成 `driver/boardview`；**下一步是把 headless 也变成端口消费者（它就是本架构的参考测试消费者）**，再谈协议扩容与删 mono 装配表。

---

## 1. 已做的（带证据，可复核）

| 提交 | 内容 | 复核方式 |
|---|---|---|
| `63ffb2a9` | `gui.DriverDependencies(DriverPortSet, DriverOptions) (Dependencies, *DriverView)`：GUI 的 37 格 deps 改成端口支撑，**12 格接上、25 格明说未接线** | `go test ./gui/ -run TestGUISplitDependenciesAgainstRealBoardAndSessiond -v`（真 hub + 真 sessiond，**不是 SKIP**） |
| `a667562f` | `boot`：`-topology=split -frontend=gui` **从拒绝改成装配**（`SplitAttachGUI` → dial → `splitGUIDependencies` → `gui.Run`）；放行面收成一份清单 `splitWiredFrontends=["gui"]`；`SplitOptions.StartHidden` | `go test -tags gui ./boot/ -run TestSplitGUI -v` 五条全 PASS |
| `6ac8a4b2` | 抽 `driver/boardview`：`boot.TUIHub` 与 `gui.DriverView` 的视图缓存合成一份，两边改薄委托；差异 D1–D9、规则 B1–B11 写进包注释 | `go test ./driver/boardview/ ./boot/ ./gui/ ./tui/ -count=1` |
| `ed05b251` | `driver/boardview/seam_test.go`：在**合并点**钉住接缝去重（见 §4 的坑） | 改坏 `mergeOlder` 必红 |

**关键可执行证据（用户要的"hub 管 sessiond + 观察者模式到不同前端"）**

- `TestSplitGUISubmitReachesTheSessiondRow` —— 真 hub + 真宿主：gui 侧 deps 发的一句话，宿主收到原文，事件进了会话时间线。
- `TestSplitGUIDualObserversSurviveOneClose` —— 同板挂 TUI 驱动 + GUI 观察者，两边都收到宿主事件；**关掉 GUI，TUI 仍收到第二轮、快照仍有行**。
- `TestSplitGUIAssemblyListsSessionsWithoutOpeningAWindow` —— 装配路径本身不开窗口即可验证。

---

## 2. 未做的（按优先级）

| # | 事项 | 卡在哪 | 谁该做 |
|---|---|---|---|
| 1 | **headless 改吃统一端口 + 当参考消费者**（工作项 `wi-m11-headless-split` 已写好、已排进 `m11-headless` 里程碑） | 无阻塞，可立刻派 | impl-boot |
| 2 | **统一事件词表**（见 §3 第 1 条） | 需要设计决定：以线上 `contract/hub` 为准，进程内 `kernel/event` 投影对齐 | 待定，需用户拍板顺序 |
| 3 | **板协议扩容**：把 GUI 缺失的约 23 格补成板方法（每条要：方法常量 + 宿主侧处理 + 权限判定 + `ProtoVersion` 升级） | 这是真重活；建议按用户最常点的顺序分批：账号 / 权限开关 / 目标 → 再其余 | impl-reads + verifier |
| 4 | **删 mono 装配表**（`boot` 里 `guiDependencies` 那一张） | 硬前置：第 3 条没做完就删，等于让 GUI 凭空丢 23 格功能 | 最后做 |
| 5 | **真二进制人工冒烟** `seelex -topology=split -frontend=gui` | 会开窗口 → 按桌面纪律不能由 agent 抢前台，**必须用户确认后做** | 用户 |
| 6 | `Subagents` 那格接不上：GUI 要 `port.SubagentInspector`（`Detail`/`ClearTree`，读宿主本进程记录），板上只有 `execution.subagent_list` | 需要新增一格 `Dependencies.SubagentList port.Subagents`（要动 `bridge.go` + 生产装配表） | impl-frontend |
| 7 | split 下快照是**有损投影**：运行原件（model/effort/plan/todo/teamwork/子代理树/压缩记录/工作区）拿不到；`Chat.Running` 不猜（两套状态词表） | 要靠协议扩容或专门读面解决 | 排在第 3 条之后 |
| 8 | `gui.DriverView.report` 字段疑似无人使用（`driverSessionCatalog` 有自己的上报口） | 只需确认后删 | 小活 |
| 9 | GUI 的"选中会话"还没接到 `DriverView`（catalog 无 `Select` 钩子） | 需决定：暴露 `DriverView` 给 bridge，还是加一格 `Selection` 端口 | impl-frontend |

---

## 3. 重复清单（实测数字，不是印象）

| 重复的东西 | 位置 | 规模 | 状态 |
|---|---|---|---|
| **事件词表两套** | 进程内 `kernel/event`：`snapshot.changed`/`message.delta`/`tool.started`/`chat.changed`… ↔ 线上 `contract/hub`：`turn.started`/`item.delta`/`turn.completed`/`approval.opened`… | 两套词表 + 各自的推送投影 | **未解决**。今天唯一的投影点是 `boot/tui_hub_events.go` 的 `eventOf`；GUI 走 split 时要再写一份 = 第三份。**统一落点应是 `driver/boardview`（已存在）里的唯一投影函数** |
| **能力面三份同名实现** | `gui/bridge.go`（117 个 Wails 方法）/ `headless/headless.go`（41 个 `case "名"`，命名与 GUI 同一套）/ `tui.Dependencies`（11 格） | 117 : 41 : 11 | **未解决**。9 组端口是唯一收敛点；headless 先迁（第 1 项） |
| **deps 形状三份** | `gui.Dependencies` 37 格 / `headless.Dependencies` 17 格 / TUI 11 格 | 37 : 17 : 11 | 同上；`gui` 侧已有一半走端口 |
| **视图缓存两份** | `boot/tui_hub_ports.go`+`tui_hub_events.go` ↔ `gui/driver_deps.go` | 原 1134 行 | **已合成一份**（`driver/boardview`）。**注意**：总量 +230、被合并的两处 −121——真正重复的只有约 120 行，其余是两条用法不同的差异（D1–D9）+ 128 行对账注释。要净减只能删注释或回收差异，见 §4 坑 2 |
| **装配表三张** | `boot/frontend_gui.go`（mono）/ `boot/split_frontend_tui.go` / `boot/split_frontend_gui.go` | 三张表 | **未解决**。mono 那张要等协议扩容后才能删 |
| **接缝去重规则两层** | `boardview.mergeOlder`（B8）与 `boardview.ApplySnapshot`→`rowsBelow`（B7） | 2 处 | **今天发现的真坑**，见 §4 坑 1 |

---

## 4. 两个坑（今天踩到的，别重犯）

**坑 1：规则重叠会让用例钉不住真正的合并点。**
`mergeOlder` 的接缝去重（B8）被 `ApplySnapshot` 的「裁到 tail 首行」（B7）掩盖：我把 `mergeOlder` 两处判据短路后，`gui.TestDriverHistoryPaginationDedupesSeam` 与 `test.TestTUIHubSixPortsEndToEnd` **仍然全绿**（因为 B7 顺手修掉了重复行）。定位方法是往 `mergeOlder` 里插 `println` 再用 `-v` 跑——`go test` **通过时默认吞掉 stdout**，不加 `-v` 会误判"这段代码没被执行"。
→ 已补 `driver/boardview/seam_test.go` 在合并点钉住。**以后改接缝/翻页逻辑，必须有一条用例直接钉住被改的那一层。**

**坑 2：先写测试的人不知道自己不是唯一实现。**
`gui/driver_deps.go` 是这一轮新写的，写它的人不知道 `boot/tui_hub_ports.go` 里已经有一份同形的视图缓存，于是第二份被造出来。**派"新写某前端能力"的活时，派活正文必须写清"先看 `driver/port` 与 `driver/boardview` 有没有现成的，没有就在提交信息里说明为什么没有"。**

---

## 5. 板协议扩容：现成缝、搬迁方式、搬迁表、阶段安排

> 先说结论：**"简便补充方式"不需要发明，仓库里已经有四条现成的缝**；缺的只是把它们串成"按 unit 批量接"的统一入口。
> 本节只做执行编排，不重复既有判定：35 个端口的"搬/受限搬/不搬"沿用 `docs/2026-11-09-residency-and-startup/board-migration-plan.md §1`；43 个接口的接线状态以 `test/driver_ports_grade_test.go` 的台账为准（那是判据，不是文档）。

### 5.1 四条现成缝（带位置）

| # | 缝 | 位置 | 今天能干什么 | 关键纪律 |
|---|---|---|---|---|
| 1 | **板侧分派已是表驱动** | `application/hub/server/server.go:520` `dispatch` → `methodHandlers[frame.Method]` | 加一条板方法 = 表里加一行 + 一个 handler 函数 | 未知方法显式 `METHOD_NOT_IMPLEMENTED`，不静默 |
| 2 | **`host.invoke` 隧道（v8）** | `application/hub/server/host_invoke.go`（115 行）+ 宿主 `HostOptions.Invocations map[string]InvokeHandler` | 板→宿主"请求/回执配对"调用；15s 超时；`ErrHostNoReply` 单独 sentinel，把"宿主没答"与"宿主说它失败"分成两种事实 | **未注册 → `METHOD_NOT_IMPLEMENTED`：隧道不等于任意透传**（靠注册表白名单） |
| 3 | **线上形状单点声明** | `application/hub/reads_invoke.go` | 板侧与宿主侧引用同一份 Params/Result 类型，杜绝字段漂移 | **宿主 unit 名不是协议方法**：只出现在 `host.invoke` 的 `params.method` 里，协议方法表与 ProtoVersion 都不动（D22） |
| 4 | **台账门禁** | `test/driver_ports_grade_test.go`（258 行） | 43 个 `driver/port` 接口逐格 `wired`/`next`/`never` + 必填理由；**线上实现一出现而聚合体没加字段就红** | 台账不是文档：扩容不许偷偷发生 |

**样板已经存在**：两个读面（`session.snapshot` / `session.history`）就是完整示范——板侧 handler 约 25 行（查归属 → 转 `InvokeHost` → 翻译错误），宿主侧 `boot/sessiond_reads.go:65` 用一张 map 注册两个 unit。**照抄 18 次，就是这次扩容的全部工作量性质。**

另外两个已核实的存量事实（决定了工作量口径）：
- `driver/port` 里**待接的接口早就写好了**（Accounts 7、Switches 8、RoleSettings 12、WorkspaceCatalog 11、WorkspaceActions 7、ComposerMedia 4、WorkItems 5、ScheduledTasks 3、ToolRecords 3、SessionSSH 3、Goals 2、Queue 2、ConversationSessions 3、MessageEdit/HistorySearch/References/RoleSessionReader 各 1）——**不需要新造接口**。
- 执行体多数是 `application.*` 上现成的方法（policy / goal / workspace / conversation / reference / execution 等），**搬的时候不改业务逻辑，只是接第二个调用点**。

### 5.2 搬迁方式：每格 6 个机械动作

| 步 | 改哪 | 产出 | 样板程度 |
|---|---|---|---|
| ① 协议身份 | `contract/hub/methods.go` + `contract/hub/<unit>.go` | 方法常量（逐字即身份）、方向归属、Params/Result 类型 | 半样板（类型要手写） |
| ② 线上形状 | `application/hub/<unit>_invoke.go`（新增，照 `reads_invoke.go`） | 板↔宿主共享的请求/回执形状，**只声明一处** | 样板 |
| ③ 板侧路由 | `application/hub/server/units.go`（新增） | `unitRoutes` 表一行 + 通用 handler | **纯样板：一行** |
| ④ 宿主执行体 | `boot/sessiond_<unit>.go`（新增）+ 注册进 `Invocations` | 调 `application.*` 现有方法 | 半样板（一次批量写） |
| ⑤ 端口实现 | `driver/hubclient/<unit>.go`（新增），`var _ port.X = (*Client)(nil)` | 实现既有接口 | 样板 |
| ⑥ 接线与台账 | `boot/driver_ports.go` 加字段 + 台账改状态 + 前端桩换真实现 | 三处同对同错，门禁逼出来 | 样板 |

**两个"便捷补充"构件（本节的核心建议）**

**构件 A：`application/hub/server/units.go`，表驱动的通用 unit 路由**

```go
type unitRoute struct {
    Method     string // 驱动面方法名（协议身份）
    Unit       string // 宿主注册表认领的 unit 名（可与 Method 同名，读面就是这么干的）
    NeedsOwner bool   // 多数要：先查会话归属，没 owner → HOST_UNREACHABLE
    Local      func(s *Server, frame contracthub.Frame) (any, *contracthub.ProtocolError) // 少数本地格
}
var unitRoutes = []unitRoute{ /* 新增一格 = 这里加一行 */ }
```

通用 handler 承担全部繁复：参数解析失败 → `BAD_FRAME`；查归属失败 → 原错误；未绑定宿主 → `HOST_UNREACHABLE`；宿主没回 → `ErrHostNoReply`；宿主回了错 → 原样上抛。**这四件事今天在 `host_reads.go` 里写了两遍，第三次就该收表。**

**构件 B：ProtoVersion 一批升一次**
方法名是身份，但版本号可以批量——现有协议就是 `v2` 加两个读面、`v4` 加孤儿面、`v7` 加收口、`v8` 加 invoke 隧道这么走过来的。**不要一格一升。**

### 5.3 每格的判据（缺一条不算完）

1. **接到宿主**：`-topology=split` 下驱动调该方法 → 宿主执行体真收到（断言宿主侧收到的参数，不是只断言"没报错"）。
2. **没 owner 显式失败**：`HOST_UNREACHABLE`，不是空结果。
3. **宿主没注册该方法**：`METHOD_NOT_IMPLEMENTED` 原样上抛。
4. **台账三处一致**：`boot.DriverPorts` 字段、`hubclient` 实现、台账状态；`TestDriverPortsLedgerMatchesWiring` 通过。
5. **变异自证**：把该方法的错误映射改成"返回空值"，必须有一条用例红。
6. **前端不再报"未接线"**：对应格的 `UnwiredError` 消失；同时留一条反向断言——**没接的格仍必须报错**。

### 5.4 搬迁表（18 个 `next` 格 → 6 批）

> 状态依据 `test/driver_ports_grade_test.go` 台账：`portWired` 9 格 / `portNextBatch` 18 格 / 其余 `portNeverBound`。端口接口**全部已存在**。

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
| P4 | `ComposerMedia`(4) | mediaunit | `media.attach` / `media.resolve` / `media.read` | 同名 | 落点待核实；**必须流式 + 大小上限，不许 base64 一把梭** |
| P4 | `WorkItems`(5) | workitemunit | `work_item.board` / `work_item.write` | 同名 | `application/execution/work_item.go` |
| P4 | `ScheduledTasks`(3) | scheduleunit | `schedule.list` / `schedule.edit` | 同名 | `application/admin/scheduler` |
| P5 | `SessionSSH`(3) | sshunit | `ssh.user_spaces` / `ssh.set` | 同名 | 落点待核实；**凭据永不出主机** |
| P5 | `Accounts`(7) 写面 | accountunit | `account.upsert` / `account.delete` | 同名 | 同上（受限搬） |
| P6 | `SessionForker`/`Deleter`/`Archiver`/`MetaWriter`（各 1） | sessionunit | `session.fork` / `session.delete` / `session.archive` / `session.meta` | 同名 | `application/session` + `store` |

**两格不是"没方法"而是"形状不同"，单独处理（不进上面批次）**：

- `SubagentInspector`(2)：要的是宿主**本进程**记录（`Detail`/`ClearTree`），板上只有 `execution.subagent_list` 投影。**建议不搬**，改为 GUI 侧加一格 `Dependencies.SubagentList port.Subagents`；要搬需新方法 `execution.subagent_detail`，语义变了，得先定 D19 口径。
- `SessionSubmitter`(2)：`SubmitToSession` 由 `turn.on{session_id}` 承载但 hubclient 未实现提交面；`WithImages` 依赖 P4 的 `media.attach`——排在 P4 之后，一条补完。

### 5.5 阶段安排

| 阶段 | 内容 | 前置 | 判据 | 规模（判断） |
|---|---|---|---|---|
| **阶段 0（P0）** | 只接 `Goals`(2) 一格，把 §5.2 六步 + `units.go` 表 + 形状文件 + 台账改动**整条跑通** | 无（`wi-m11` headless 可并行） | §5.3 六条全过；**这是机制验证批次，宁可只接 1 格也不许跳过变异自证**；额外要求：证明宿主 handler 里除了转发不写任何判据 | 小 |
| **P1** 纯读五格 | Accounts 读面 / WorkspaceCatalog / ToolRecords / References / RoleSessionReader | 阶段 0 跑通（表与形状已存在，本阶段只加行） | 每格六条；额外：**读面不改写权**（不申租约、不推 epoch）；`workspace.read` 的 `op` 全枚举各一条用例 | 中 |
| **P2** 对话写面 | Queue / MessageEdit / HistorySearch / ConversationSessions | P1 稳定 | 额外：`session.edit_and_fork` 的**原子性**（中途失败不留半条消息） | 中 |
| **P3** 策略面 | Switches + RoleSettings → `policy.read/write` + `policy.changed` | P2 完成（写面要 owner 与权限档） | 额外：**权限判定仍在宿主侧**，板只转发 + 审计 | 中（方法少、语义重） |
| **P4** 工作区写/媒体/工作项/定时 | WorkspaceActions / ComposerMedia / WorkItems / ScheduledTasks + SessionSubmitter | P3 完成；媒体先定流式口径 | 额外：媒体大文件不许 base64；`workspace.write` 板侧审计落一条可核对记录 | 大（媒体是唯一有新机制的） |
| **P5** 受限搬 | Accounts 写面 + SessionSSH | P4 完成；**凭据策略先定** | 额外：**用例必须证明凭据字节不出现在任何回执帧里**（扫帧内容，不是看注释） | 中 |
| **P6** 生命周期补齐 | fork / delete / archive / meta | P5 完成 | 额外：`delete` 与 `evict` **不许互顶**（evict 不删记录），各有反向用例 | 小 |
| **收口** | 删 mono 装配表 + 25 格桩清零 | P1–P6 全部接线 | `gui/driver_stubs.go` 的 `UnwiredError` 归零；同一套用例在 mono / split 各跑一遍且行为一致 | —— |

**并行边界**：`wi-m11-headless-split` 可与阶段 0 并行（一个动 `split_frontend*.go`、一个动 `sessiond_*.go` 与 `driver/hubclient/`）；**阶段 0 之后必须串行**——同一张 `units.go` 表被多人同时加行会冲突。

### 5.6 扩容期最容易破的三条红线

1. **隧道不是透传**：宿主只认 `Invocations` 里注册过的 unit 名。**不要**做"板把任意 driver 方法名直接转发"的通用口——那等于把权限与语义判据全丢给驱动。
2. **权限判定在宿主侧**（`contract/approval.go` 那条链），板只路由 + 审计。板侧出现"这人能不能改这个开关"的判断就是走错了。
3. **凭据永不出主机**：`account.*` / `ssh.*` 的回执只许带非秘密字段；用例要**扫回执帧字节**，不是看注释声明。

---

## 6. 要删的（带前置条件，别提前删）

| 要删的东西 | 前置条件 | 删了会怎样 |
|---|---|---|
| `boot` 的 mono 装配表 `guiDependencies` / `startGUI` 那条路 | **协议扩容覆盖那 23 格之后** | 提前删 = GUI 在 mono 下凭空丢账号/目标/权限开关等 23 格功能 |
| `headless/headless.go` 里 41 个 `case` 的分派表 | headless 迁到端口 deps（第 1 项） | 提前删 = headless 无法工作 |
| `gui.DriverView.report` | 确认无引用 | 无风险，小活 |
| 32 个 worktree 中的废弃验证树 | 逐个确认无未合并提交 | 见 §8 环境债 |
| `kernel/event.EventHub` 在 split 形态下的角色 | 统一事件完成、且板接管扇出之后 | 提前删 = mono 前端没事件 |

---

## 7. 架构红线（写在这里给下一个人）

1. **一个 hub**：`application/hub`。不要再造第二个"负责编排/扇出"的东西。`boot.TUIHub` 这类名字里带 Hub 的**是客户端视图适配器，不是 hub**——它已薄委托给 `driver/boardview`，将来若改名（→ `boardview.Client`）对用户是好消息。
2. **一个协议**：`contract/hub`。驱动向方法现行 20 个；**新增方法必须升 `ProtoVersion`**，方法名是身份不是文案（改一个字母就是新方法）。
3. **一个端口面**：`driver/port`。前端只许对着端口写；`mono` 与 `split` 的差别**只能**是"注入了哪个实现"，不许是"两套代码"。这是本架构最重要的一条，也是 headless 那一项的真正目的。
4. **一个事件源**：以线上词表为准（`contract/hub` 的宿主事件）。进程内总线必须投影成同一套，投影函数**只许有一处**。
5. **不许有第二真相**：`port.Push` 故意保留原始 `Params`、不造统一结构（造了就会与协议漂移）。同理，快照是板的有损投影，缺字段就留零值并说明，**不许前端自己编**。
6. **不许静默**：没有来源的格必须报"缺哪个端口/哪条板 RPC"（`gui.UnwiredError` 的形状），不许返回空列表假装成功。六个无 error 通道的读法也要各打一行原因。
7. **桌面纪律**：不升窗口、不抢前台、不动用户正在改的文件（`rsrc_windows_amd64.syso`、`scripts/make-icon.sh`、`gui/frontend/dist/*`）。真二进制冒烟交用户。
8. **交付纪律**：判据要能"改坏必红"。只跑一遍绿不算证据；把判据改坏、确认它红、再还原，才算。

---

## 8. 环境债（交接时必须知道）

- **316 个提交未推送**（`git rev-list --count origin/main..main`）。
- **32 个 worktree、103 个本地分支**。其中 `G:/Program/go/seelex/tmp/verify-*`、`tmp/reshape/*`、`C:/Users/redre/AppData/Local/Temp/seelex-idle-baseline-*`、`G:/Program/go/seelex-seelex-*` 多为历史验证树；`G:/seelex-worktrees/*` 与 `.codex/worktrees/*` 可能是别的工具在用——**逐个 `git log` 确认后再删，不要批量 prune**。
- 工作树当前在 `main`；`refactor/boardview` 已 ff 合入，可删。
- `-race ./gui/` 曾预存 flake（本会话早期修过一批），改并发相关代码仍要跑一次。

---

## 9. 复核命令（照抄即可）

```powershell
cd G:/Program/go/seelex
$env:GOWORK="off"
go build ./...                                          # 0
go build -tags "gui desktop production" ./...            # 0
go test ./boot/ ./gui/ ./tui/ ./driver/boardview/ -count=1
go test -tags gui ./boot/ -run TestSplitGUI -v           # 五条，含双观察者与跨进程
go test ./gui/ -run TestGUISplitDependenciesAgainstRealBoardAndSessiond -v
go test ./driver/boardview/ -count=1                     # 含 seam_test.go 的合并点钉点
```
