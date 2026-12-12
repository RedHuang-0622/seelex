# Terminal UI

## 生态位

`tui` 是 Bubble Tea 终端前端。界面层通过 `AppController` 提交动作；split 形态下
由本包的 `DriverClient` 直接消费 `driver/port` 的统一端口与 hub 推送协议，不经过
`boot` 里的客户端适配层。TUI 不直接调用 Seele Engine、Plugin Manager 或 Session Store。

主要调用方：组合根 `main.go`（`-frontend tui`，默认入口）。

## 架构图

```mermaid
flowchart TB
    subgraph TEA["Bubble Tea 主循环"]
        INIT["Init：读取 Snapshot + SubscribeSession(\"\")"]
        UPD["Update：应用 event / 用户按键"]
        VIEW["View：纯投影，不发起 IO"]
    end

    CTRL["AppController<br/>mutation 全部回调"]
    SVC["application.Service"]
    EV["Application event 流（含会话归属判定）"]

    subgraph PANELS["面板"]
        CONV["conversation / input / status"]
        PLANP["plan：按 Effort 与终端宽度渲染"]
        GT["goalteam：Alt+G 目标治理 / Alt+T 团队看板"]
        SB["sidebar：F2 侧栏三看板（任务/子代理/队友）"]
        SUG["suggest：/ # $ 前缀建议"]
        SPL["splash：启动画面"]
    end

    INIT --> EV
    EV --> UPD
    UPD --> VIEW
    UPD --> CTRL
    CTRL --> SVC
    VIEW --> CONV
    VIEW --> PLANP
    VIEW --> GT
    VIEW --> SB
    VIEW --> SUG
    SPL --> INIT
```

本地状态只含光标、viewport、输入框、suggestion 与布局；业务事实一律来自
Snapshot/Event，会话归属由 application 投递端判定，TUI 不自行判断。

## 文件结构

| 文件 | 职责 |
|---|---|
| `tui.go` | `AppController`、Model、Init/Update 主循环。 |
| `view.go` | 总体布局、conversation/input/status 渲染。 |
| `stream.go` | Application event 到 Tea message 的桥接。 |
| `driver_client.go` | split 形态的驱动客户端：`session.snapshot/history`、`turn.on/off`、`interaction.answer`、`execution.subagent_list` 投影到 TUI 依赖；视图缓存复用 `driver/boardview`。 |
| `driver_events.go` | hub 推送帧到 TUI 事件通道的唯一投影：`event/gap`、回合运行态与帧日志。 |
| `driver_deps.go` | 把组合根交来的统一端口折成 `Dependencies`；未上线的补全/权限模式等格显式报原因。 |
| `dialog.go` | Interaction/account/session 等选择面板。 |
| `plan.go` | 按 Effort 和终端宽度渲染 Plan 生命周期。high/max 渲染行数受 `PlanPanelHeight` 预算硬约束（P2 修复：节点树先展开成行清单，超预算折叠成"另有 N 条"，label 超宽按主列宽截断）。 |
| `goalteam.go` | 目标治理（Alt+G）与团队看板（Alt+T）的只读面板：投影 + 面板键 + 团队读面的异步取值。Agent Team 成员表读面已随退场删除（2026-10-12 J-1a）。注意力四层判据（🔔/⟳/✔/·）也在这里：`attentionTierOf` 一族是唯一判据，团队看板与侧栏共用。 |
| `tool_record_panel.go` | Alt+T 面板下半段的**工具记录看板**（2026-10-15）：读 `Application.ToolRecordBoard()`（可选读面 + 类型断言，未装配整块退场），与 GUI「状态 → 工具记录」同源；成功与失败都记（开关关着或没记过时整块退场）。 |
| `subagents.go` | **子代理读面**（Alt+S，2026-11-09）：唯一数据源是驱动回执 `execution.subagent_list`（`contract/hub.SubagentListResult`，与 `board.state` 的 `sessions[].subsessions` 同源同形）。列表逐格取 `SubsessionSummary`（身份六格 + state + seq），详情就是选中那一行的摘要（state / seq / updated_at，**不走**已砍的 `host.query{op:"subagent.detail"}`）；读面是拉——面板开着时按 3s 节拍与"事件叫醒"重读，`subsessions` 为 `[]` 是常态并给明确空态文案，未装配读端时说"未装配"（两件事不混）。 |
| `sidebar.go` | **侧栏三看板**（M5，2026-11-11）：主对话列右侧的固定窄列（F2 折叠、Tab/Alt+N 切页），三块数据与 GUI 同源同形——后台定时/周期任务（`ScheduledTaskReader` = 整张 `port.ScheduledTaskActions`，只消费 `schedule.list` 一格；`schedule.*` 结构事件不经前端事件面，前端载体是 `runtime.changed` 携带的 `Runtime.ScheduledTasks`，侧栏用 runtime.changed 叫醒 + 3s 对账）、子代理（复用 `subagents.go` 的同一份回执）、队友（`Snapshot.Runtime.TeamworkBoard`）。三档布局（<90 隐藏 / 90-115 单页轮换 / ≥116 三节堆叠），键位只认 F2/Tab/Esc/Alt+1..3，审批/队列/输入全部让位；纯投影 + 只读。文件同时承载**会话列表过滤的唯一判据** `sessionRowVisible`（B8-1/E11：hub 保留 `is_subsession` 行，TUI 的待批会话行与自动选会话各自调用它，不写第二份 if）。 |
| `suggest_view.go` | `/`、`#`、`$` suggestions。 |
| `state.go` / `types.go` | UI cell、message 和内部状态。 |
| `styles.go` | Lipgloss 主题。 |
| [`splash/`](splash/README.md) | 启动画面。 |

## 状态流

Model 初始化读取 Snapshot 并以 `SubscribeSession("")`（跟随当前视图会话）订阅事件。
split 形态下 `DriverClient` 注册 `observer.register`、消费 hub 的 `event/gap` 帧并把它们
投影成 TUI 事件；mono/application 路径仍消费既有事件流。Update 先用
`applyLiveEvent` 折叠正文增量、工具事件、运行态、工作表格与交互状态；快照只用于
首次恢复、重连、terminal 对账和明确缺口后的 resync。已应用事件通过
`observer.ack` 回报 `delivery_seq`，不能让板上的重放窗口无限增长。
提交、取消、选择、翻页等 mutation 全部走 `Dependencies`。View 是纯投影，不发起 IO。

TUI local state 只包含光标、viewport、输入框、suggestion 和布局信息；conversation/runtime 等业务事实来自 Snapshot/Event。

## 依赖方向

- split：`boot → tui.DriverDependencies → driver/port + driver/boardview`；`application/hub`
  是唯一 hub，TUI 只消费端口和线上事件协议。
- 前端本地状态只有当前视图会话、翻页窗口、帧日志与 UI 光标；这些状态不进入 hub unit。
- `tui` 不 import `application/assembly`、`store`、`backend` 或 `boot`。

待批计数承载面（2026-09-03 收口）：TUI 无会话侧栏，采用最小可用面——状态行
右侧显示跨会话待批计数（`待批:N`），正文区顶部在有待批会话时显示提示行
（计数 + 短 ID）。数据源是目录联合镜像 `Snapshot.Sessions` 的
`awaiting_approval` 行；单格 `Interaction` 仍只表达当前视图会话审批（切换
到目标会话后经既有 dialog + `ResolveInteraction` 处理）。不做平行会话管理。

## 交互和关闭

- Enter 提交原始输入。
- 输入前缀（sigil）与后端同一张表（`application.HasSigilPrefix` / `application.SigilOf`）：
`/` 可执行入口、`#` 切换 Plugin、`$` 召回 Skill；`@` 手动召唤团队**已退场**（2026-10-12 J-1a），不再是前缀。旧肌肉记忆打 `@` 时按普通文本下发，不再有"未知前缀"提示。
  进入 `suggMode` 并显示 suggestions 面板（数据源 = `Suggestions`，Tab 接受）。
  TUI 不自持字符表：**Suggestions 在 `View()` 渲染路径上**，所以后端那一侧必须保持
  零 I/O（`@` 因此只列内置团队形态，不读团队库）。
- 只读面板：`alt+g` 目标治理（数据源 = `Snapshot.Runtime.GoalGovernance`，与 GUI
  「目标」面板同源投影，无活跃 goal 时给上线入口提示）、`alt+t` 团队（成员/发言
  顺序/定时 agent/调度运行态，取值走一次 `tea.Cmd` 调
`AppController` 的**目标只读面**（Snapshot.Runtime.GoalGovernance）与**团队看板只读面**（Snapshot.Runtime.TeamworkBoard）：两者都在会话快照里，Alt+G / Alt+T 因此不排任何 RPC。原先 Alt+T 上半段的 Agent Team 成员表读面（`AgentTeamView(mainSessionID)`）已随 Agent Team 用户面退场（2026-10-12 J-1a）。
  已实现，与 GUI 经 Bridge 读的是同一个方法；读面缺失或后端报错时面板给出明确
  文案）。面板只读：不提交输入、不改后端状态、不新增只对终端生效的业务事实；
  有待批选择时不打开（键义不打架）。`esc` 关闭，`alt+t` 在团队面板上再按 = 刷新。
  `AppController` 主接口因此**不需要**新增方法：读面是可选接口，装配根不改也能跑。
- 子代理读面 `alt+s`（2026-11-09）：与 TUI 其它"只读快照"的面板不同，它读的是**驱动方法**
  `execution.subagent_list`（端口 `Dependencies.Subagents`，由装配层把驱动客户端交进来）。
  打开时排一次读 + 一条 3s 刷新节拍；面板开着时任何事件都当"叫醒"再读一次——进度
  （`host.subsession.progress`）不进事件库，视图只认板上那一行摘要，因此不做本地累加。
  `↑↓` 选行（详情跟手）、`esc` 关闭。`Subsessions` 为 `[]` 是常态（明确空态文案），
  读端没装配时说"未装配"——"没有子代理"与"读面没接线"是两句话，不混。
- 侧栏三看板（M5，2026-11-11）：`F2` 开合（折叠时主区占满整宽）、`Tab` 轮换页面
  （suggMode 时让位给建议）、`esc` 关闭、`alt+1/2/3` 跳页（后台任务 / 子代理 / 队友；
  字符画里的 [1][2][3] 只是视觉标签，裸数字是输入框正文，不能当切页键）。三档布局：
  终端宽 < 90 侧栏整列隐藏；90–115 只显示当前页；≥ 116 三节纵向堆叠同屏。
  键位让位：待批选择与队列焦点在前时侧栏什么都不认。
- 后台任务页读 `schedule.list`（端口 `Dependencies.ScheduledTasks` = 整张
  `port.ScheduledTaskActions`，TUI 只消费 List 一格）：打开/切页/`runtime.changed`
  叫醒时各读一次 + 3s 节拍对账。注意 `schedule.registered/cancelled/fired` 是
  store 结构事件、不经前端事件面；前端可见载体是 `runtime.changed` 携带的
  `Runtime.ScheduledTasks` 投影（与 GUI 定时任务面板同源）。回执是"最近一次读"：
  读失败清空列表并说清"这不是「没有任务」"。TUI 没有任务写路径（写面由
  DriverClient 原样投影，界面无按键）。
- 帧底渲染预算（P2 修复，2026-11-12）：`midPanelH()` 扣掉的高度与面板渲染
  行数共用同一口径——队列渲染封顶 `queueVisibleCap`（10）条，超出折叠成
  "另有 N 条未列出"（`truncatedListHint`，与 Plan 面板共用同一份提示词）；
  队列焦点下窗口跟随选中行（封顶后 ↑↓ 仍可达任意一条）。Plan 面板
  high/max 渲染行数受 `PlanPanelHeight` 预算硬约束（`planFoldLines` 是唯一
  折叠判据），节点 label 超宽按主列宽截断。任何面板不许再"全量遍历渲染、
  预算另算一套"。
- 分页：`pgup`（viewport 到顶且还有更早历史时取更早一页）、`home` 同上；
  `end` 在窗口已锚定在更早历史（回看中）时回到最新一页
  （`LoadLatestHistory`）——后端分页在回看期间不再把窗口拽回尾部，这是
  终端端的显式出口。`LoadMoreHistory(limit<=0)` 表示「一整窗」。
- Ctrl+C 在 running chat 时取消对应 request，否则按产品语义处理复制/退出。
- Interaction 键选择通过 `ResolveInteraction` 返回 Application。
- 退出由 composition root 协调 graceful shutdown。

## Review 指南

- Update 不应阻塞；IO 必须包装为 `tea.Cmd`。
- Event 丢失时是否能从 Snapshot 恢复，而不是永久错位。
- 宽度计算使用 display width，中文/emoji 不应破坏布局。
- Plan status icon、interaction option 和 session ID 是否与 Application model 一致。
- 面板渲染行数是否仍受 `PlanPanelHeight` / `midPanelH` 预算硬约束（P2）：
  新增节点/队列渲染路径不许重新引入"全量遍历 + 预算另算"——渲染与预算的
  口径漂移会再次把帧底（输入框 + 快捷栏）冲出屏幕。
- 不要在 TUI 新增只对终端生效的业务状态。
- 侧栏（M5）：三块看板的数据源必须与 GUI 同源同形（任务=`schedule.list`、
  子代理=`subagents.go` 同一份回执、队友=`Runtime.TeamworkBoard`），不得开第二条读路；
  注意力四层判据只能在 `attentionTierOf` 一族（goalteam.go）出现一次；
  键位让位（审批/队列/suggMode/裸数字）与三档布局的常量口径是否仍然成立；
  `View()` 双栏下主区所有宽度必须走 `mainWidth()`，漏一处就会在折叠时溢出。

## 测试

```text
go test ./tui/... -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### dialog.go

- `func (model Model) handleInteractionKey(message tea.KeyMsg) (tea.Model, tea.Cmd)`
- `func resolveInteraction(interaction InteractionWriter, id, optionID string) tea.Cmd`

### goalteam.go

- `func (model Model) handlePanelKey(message tea.KeyMsg) (bool, tea.Model, tea.Cmd)` — handlePanelKey 处理目标/团队面板的按键：Alt+G 目标治理、Alt+T 团队看板、Esc 关闭。
- `func (model Model) panelHeight() int` — panelHeight 是面板占用的行数（0 = 未打开）；convHeight 用它扣减对话区高度。
- `func (model Model) renderPanel() string` — renderPanel 渲染面板正文（空串 = 未打开）。
- `func (model Model) panelLines() []string` — panelLines 是面板的唯一渲染源：高度与正文都由它给出，两者不可能不一致。
- `func (model Model) goalPanelLines() []string` — goalPanelLines 渲染目标治理只读面（数据源 = Snapshot.Runtime.GoalGovernance，
- `func (model Model) goalHistoryLines() []string` — goalHistoryLines 渲染「历史目标」一节：本会话已收口/中止目标的只读账本。
- `func formatGoalClosedAt(at int64) string` — formatGoalClosedAt 把存档里的 unix 秒压成 "YYYY-MM-DD HH:MM"（0/负数 → ""，
- `func (model Model) teamPanelLines() []string` — teamPanelLines 渲染团队看板（数据源 = Snapshot.Runtime.TeamworkBoard，与 GUI
- `func (model Model) teamBoardLines() []string` — teamBoardLines 渲染**团队看板**（数据源 = Snapshot.Runtime.TeamworkBoard，与 GUI
- `func rosterText(board *dto.TeamworkBoardView) string` — rosterText 是在编一行：有产品级上限时写「在编 n/max」（看板要能区分"正常"与"顶到上限"），
- `func formatByteSize(bytes int64) string` — formatByteSize 把字节数压成终端友好的短形态（0 → "0B"，不写"0.0KiB"）。
- `func clampLines(lines []string, limit int) []string` — clampLines 截断超长面板：多出的内容折叠成一行提示，避免挤掉对话区。
- `func (model Model) textLimit() int` — textLimit 是面板正文按终端宽度换算的展示上限（中文按 1 rune 计，宽度安全余量 6）。
- `func oneLine(text string, limit int) string` — oneLine 把多行文本压成一行并按 rune 截断（面板是单行块的堆叠，不能有裸换行）。
- `func fallback(value, placeholder string) string` — fallback 取非空值（面板上的空字段显示为占位符而不是空白）。
- `func rosterMember(member dto.TeamworkMemberView) bool` — rosterMember 是"这位成员要不要逐行列出"的唯一判据：名下有未完成的队列，
- `func attentionTierOf(status string) attentionTier` — attentionTierOf 把一条状态词折成注意力层。它消费的是**同一份词面**：
- `func attentionGatePrefix(gate string) bool` — attentionGatePrefix 判断一个卡点是否属于"要人动手"的类别。
- `func itemAttentionTier(item dto.TeamworkWorkItemView) attentionTier` — itemAttentionTier 把一个工作项折成注意力层：中断（状态说在跑、句柄已作废，
- `func teammateAttentionTier(member dto.TeamworkMemberView, items []dto.TeamworkWorkItemView) attentionTier` — teammateAttentionTier 把一位在编 teammate 折成注意力层：取它自身状态与名下
- `func (tier attentionTier) symbol() string` — symbol 是该层的行首标记（🔔/⟳/✔/·）。
- `func (tier attentionTier) label() string` — label 是该层的中文短语（提请注意/运行中/已完成/空闲）。
- `func goalBadge(snapshot protocol.Snapshot) string` — goalBadge 是状态行的 goal 短标记（与 GUI 的 GOAL badge 同口径：有活跃治理

### goalteam_test.go

- `func goalSnapshot() application.Snapshot`
- `func altRuneKey(r rune) tea.KeyMsg` — altKey 造 Alt+<rune> 按键（tea 的 Alt+字母 = 带 Alt 修饰的 rune 键）。
- `func escKey() tea.KeyMsg`
- `func press(t *testing.T, model Model, message tea.KeyMsg) (Model, tea.Cmd)` — press 走一次 Update，返回更新后的 Model（测试只关心面板状态与投影）。
- `func TestGoalPanelRendersGovernanceProjection(t *testing.T)`
- `func TestGoalPanelWithoutActiveGoalPointsAtEntry(t *testing.T)`
- `func TestGoalPanelShowsRecoveredFrameAndHistoryLedger(t *testing.T)` — TestGoalPanelShowsRecoveredFrameAndHistoryLedger：目标面板的两条新痕迹
- `func TestPanelHeightMatchesRenderedLines(t *testing.T)` — TestPanelHeightMatchesRenderedLines：convHeight 用 panelHeight 扣高度，两者
- `func TestPanelKeysDoNotHijackInteractionOrInput(t *testing.T)` — TestPanelKeysDoNotHijackInteractionOrInput：待批选择优先；普通按键进入输入框
- `func TestStatusBarShowsGoalBadge(t *testing.T)`
- `func TestPanelShortcutAvailableWhileRunning(t *testing.T)` — TestAltGAndAltTAreNotGlobalShortcutNoise：面板键在 running 回合里同样可用

### live_events.go

- `func (model *Model) applyLiveEvent(envelope protocol.Event) bool` — applyLiveEvent folds GUI/TUI shared semantic events into the local projection; a snapshot is only requested when the event is not incrementally representable or an explicit resync is required.
- `func upsertLiveMessage(messages []protocol.Message, message protocol.Message) []protocol.Message`
- `func liveMessageIndex(messages []protocol.Message, id string) int`
- `func liveWorkItemIndex(items []protocol.WorkItem, id string) int`
- `func livePlanNodeIndex(nodes []protocol.PlanNode, id string) int`

### live_events_test.go

- `func TestTUILiveTurnAndToolEventsApplyWithoutSnapshot(t *testing.T)`

### subagents.go

- `func (model Model) openSubagents() (Model, tea.Cmd)` — openSubagents 打开子代理面板并按当前会话拉一次（未装配读端时不排命令）。
- `func (model Model) refreshSubagents() tea.Cmd` — refreshSubagents 在面板开着时重读一次（节拍到了 / 有事件到达）。
- `func (model Model) subagentRefreshOnEvent() tea.Cmd` — subagentRefreshOnEvent 是"有事件到达时要不要再读一次"的唯一判据：面板开着 + 读端已装配。
- `func (model Model) applySubagentList(message subagentListMsg) Model` — applySubagentList 把一次读数落到面板状态上（会话不匹配的旧结果整条丢掉）。
- `func (model Model) subagentPanelLines() []string` — subagentPanelLines 渲染子代理面板：表头 + 每子代理一行 + 选中那条的详情行。
- `func subagentStateLabel(state string) string` — subagentStateLabel 把契约词表翻成终端短标签（认不得的原样显示）。
- `func shortSubsessionTime(at time.Time) string` — shortSubsessionTime 只保留日期与分钟（零值 → "—"）。
- `func fetchSubagentList(lister SubagentLister, sessionID string) tea.Cmd` — fetchSubagentList 发一次读（IO 只在 Cmd 里）。
- `func subagentTickEvery() tea.Cmd` — subagentTickEvery 排下一次刷新节拍。

### subagents_test.go

- `func TestSubagentPanelListsEverySummaryField(t *testing.T)` — 列表：身份六格 + state + seq 逐格可见（少一格就是"自造"的开始）。
- `func TestSubagentPanelDetailFollowsSelection(t *testing.T)` — 详情：选中那一行的 state/seq/updated_at。
- `func TestSubagentPanelRefreshesWhenProjectionAdvances(t *testing.T)` — state/seq 前进时面板跟着刷（读面是拉）。
- `func TestSubagentPanelEmptyStateIsExplicit(t *testing.T)` — `Subsessions == []` 是常态：给文案，不留空白。
- `func TestSubagentPanelSaysUnwiredNotBlank(t *testing.T)` — 没装配读端：说"未装配"，且不排任何命令。
- `func TestSubagentPanelSurfacesReadFailure(t *testing.T)` — 读失败不是"没有子代理"：错误原文要可见。
- `func TestSubagentPanelDropsResultFromAnotherSession(t *testing.T)` — 会话切换后旧读数不许画到新会话上。

### sidebar.go

- `func sessionRowVisible(isSubsession bool) bool` — sessionRowVisible 是**会话列表过滤的唯一判据**（B8-1，plan E11）：hub 的
- `func sidebarTickEvery() tea.Cmd` — sidebarTickEvery 排下一次刷新节拍。节奏复用 subagentRefreshEvery（3s），
- `func (model Model) sidebarColumnActive() bool` — sidebarColumnActive 报告终端宽度够不够放下侧栏列。
- `func (model Model) sidebarStacked() bool` — sidebarStacked 报告当前是否三块纵向堆叠同屏（宽终端形态）。
- `func (model Model) sidebarVisible() bool` — sidebarVisible 报告侧栏此刻是否真的在屏上（开 + 宽度够）。
- `func (model Model) mainWidth() int` — mainWidth 是主对话列的宽度：侧栏在屏上时让出 sidebarWidth 列，
- `func (model Model) handleSidebarKey(message tea.KeyMsg) (bool, tea.Model, tea.Cmd)` — handleSidebarKey 处理侧栏的按键。handled=false 表示该键不属于侧栏
- `func sidebarNextPage(page string) string` — sidebarNextPage 是 Tab 轮换的下一页（固定顺序循环）。
- `func (model Model) openSidebar() (Model, tea.Cmd)` — openSidebar 打开侧栏并按当前页拉一次（IO 在 Cmd 里）。
- `func (model Model) refreshSidebarActive() (Model, tea.Cmd)` — refreshSidebarActive 按"当前页"决定要不要读（teamwork 页没有 IO 读面）。
- `func (model Model) sidebarRefreshOnEvent() tea.Cmd` — sidebarRefreshOnEvent 是"有事件到达时要不要再读一次任务表"的唯一判据：
- `func (model Model) applySidebarTaskList(message sidebarTaskListMsg) Model` — applySidebarTaskList 把一次 `schedule.list` 读数落到侧栏状态上。
- `func (model *Model) syncSidebarLayout()` — syncSidebarLayout 在侧栏开合或终端宽度变化后对齐主区宽度：viewport 与输入框
- `func (model Model) sidebarView() string` — sidebarView 渲染侧栏整列（空串 = 不在屏上，主区占满）。
- `func (model Model) sidebarRowBudget(sections int) int` — sidebarRowBudget 按屏高给出每节可列的行数：整屏减去状态行/分隔线/输入框等
- `func (model Model) sidebarTabStrip() string` — sidebarTabStrip 是页签行：三页的键位标签（[1]任务 [2]子代理 [3]队友）。
- `func (model Model) sidebarSection(page string, w, budget int) []string` — sidebarSection 渲染一节的行集合（标题 + 内容行）。
- `func (model Model) sidebarTaskSection(w, budget int) []string` — sidebarTaskSection 渲染「后台异步任务」一节（schedule.list 读回执投影）。
- `func sortSidebarTasks(tasks []dto.ScheduledTaskStatus) []dto.ScheduledTaskStatus` — sortSidebarTasks 是任务行的排序：注意力层降序，同层按下次触发时间升序
- `func sidebarNextRunKey(task dto.ScheduledTaskStatus) time.Time` — sidebarNextRunKey 给出排序用的下次触发时间；没排期的给一个遥远的未来值，
- `func taskAttentionTier(task dto.ScheduledTaskStatus) attentionTier` — taskAttentionTier 把一条定时/周期任务折成注意力层。
- `func taskTierDetail(task dto.ScheduledTaskStatus, tier attentionTier) string` — taskTierDetail 是任务行的状态短语。它与 taskAttentionTier 同一层口径：
- `func (model Model) sidebarTaskLine(task dto.ScheduledTaskStatus, w int) string` — sidebarTaskLine 渲染一行任务：符号 + 名称 + 状态短语。
- `func (model Model) sidebarSubagentSection(w, budget int) []string` — sidebarSubagentSection 渲染「子代理」一节。
- `func sidebarSubagentLine(summary contracthub.SubsessionSummary, selected bool, w int) string` — sidebarSubagentLine 渲染一行子代理：选中标记 + 注意力符号 + 身份（角色优先，
- `func (model Model) sidebarTeamSection(w, budget int) []string` — sidebarTeamSection 渲染「队友」一节（Snapshot.Runtime.TeamworkBoard 投影）。
- `func (model Model) sidebarMemberLine(member dto.TeamworkMemberView, w int) string` — sidebarMemberLine 渲染一行队友。
- `func tierStyle(tier attentionTier) lipgloss.Style` — tierStyle 把注意力层映到行样式：🔔 红、⟳ 琥珀、✔ 绿、· 灰。样式是
- `func truncateWidth(text string, limit int) string` — truncateWidth 按显示宽度截断一行（CJK 按 2 列计；一行放不下时以 … 收尾）。

### sidebar_test.go

- `func TestSidebarTaskPageReadReceiptLifecycle(t *testing.T)` — TestSidebarTaskPageReadReceiptLifecycle —— 任务页回执生命周期：排序（注意力层
- `func TestSidebarKeyBoundaries(t *testing.T)` — TestSidebarKeyBoundaries —— 键位边界：F2 开合、Esc 关闭、Alt+N/Tab 切页且让位、
- `func TestSidebarSubagentPageReusesPanelReceipt(t *testing.T)` — TestSidebarSubagentPageReusesPanelReceipt —— 子代理页复用 Alt+S 面板的同一份
- `func TestSidebarTeamPageAttentionTiers(t *testing.T)` — TestSidebarTeamPageAttentionTiers —— 队友页：成员与名下工作项的注意力聚合，
- `func TestDriverClientScheduledTaskListProjection(t *testing.T)` — TestDriverClientScheduledTaskListProjection —— 驱动读面投影：预设会话解析 +
- `func TestSidebarViewOnlyLayout(t *testing.T)` — TestSidebarViewOnlyLayout —— 宽终端堆叠三节、中档单页；侧栏在屏上时主区收窄

### plan.go

- `func planNodeIcon(status application.NodeStatus) string`
- `func planNodeColor(status application.NodeStatus) lipgloss.Color`
- `func planStatusIcon(status application.PlanStatus) string`
- `func planModeLabel(plan *application.PlanState) string` — planModeLabel 区分 tasklist 门禁与 plan_run 执行：PlanRunning 时是 plan 模式
- `func progressBar(fraction float64, width int) string` — progressBar 渲染一个水平进度条 [████░░░░]。
- `func PlanPanel(plan *application.PlanState, effort string, termWidth int) string` — PlanPanel 根据 effort 渲染 Plan 面板。无活跃 Plan 时返回空字符串。
- `func PlanPanelHeight(plan *application.PlanState, effort string) int` — PlanPanelHeight 返回 plan 面板占用的行数（用于 convHeight 计算）。
- `type planLine` — planLine 是节点树展开后的一个渲染行：节点与其 Children 各占一行，缩进层级由 depth 表达，是否 Children 行决定竖线/深缩进的画法。
- `func planRenderLines(p *application.PlanState) []planLine` — planRenderLines 把整棵节点树展开成渲染行清单（节点行 + Children 行各一行）。
- `func planFoldLines(lines []planLine, budget int) ([]planLine, int)` — planFoldLines 按节点行预算折叠行清单：可见行 + 被折叠数。
- `func planElapsedOf(line planLine) string` — planElapsedOf 归一化节点耗时显示（空 = "—"），high/max 两行渲染器共用。
- `func renderPlanLite(p *application.PlanState, _ int) string` — ── Lite ─────────────────────────────────────────────────────
- `func renderPlanMedium(p *application.PlanState, width int) string` — ── Medium ───────────────────────────────────────────────────
- `func renderPlanHigh(p *application.PlanState, width int) string` — 带缩进的节点树 + 状态列；行数受预算硬约束，label 超宽按主列宽截断。
- `func renderPlanHighLine(line planLine, width int) string` — renderPlanHighLine 渲染 high 密度的一行：缩进 + 图标 + label + 耗时。
- `func renderPlanMax(p *application.PlanState, width int) string` — 全宽表格风格，带边框、token、重试统计；行数受预算硬约束（同 high）。
- `func renderPlanMaxLine(line planLine) string` — renderPlanMaxLine 渲染 max 表格的一行；label 列固定宽 20 / 16（子行）。
- `func styleStatusText(status application.NodeStatus) lipgloss.Style` — styleStatusText 给节点状态上色（参数是**契约枚举**：读状态词的地方只许引常量，
- `func completedCount(nodes []application.PlanNode) int`

### queue_edit_test.go

- `func newQueueFakeApp(queue []string) *queueFakeApp`
- `func (app *queueFakeApp) Snapshot() application.Snapshot`
- `func (app *queueFakeApp) Subscribe(buffer int) <-chan protocol.Event`
- `func (app *queueFakeApp) SubscribeSession(sessionID string, buffer int) (<-chan protocol.Event, error)`
- `func (*queueFakeApp) Submit(context.Context, string) error`
- `func (app *queueFakeApp) CancelChat(id string) bool`
- `func (*queueFakeApp) Suggestions(string) []application.Suggestion`
- `func (*queueFakeApp) Resolve(context.Context, string, string) error`
- `func (*queueFakeApp) SwitchEffort(string) error`
- `func (*queueFakeApp) LoadMoreHistory(int) error`
- `func (*queueFakeApp) LoadLatestHistory() error`
- `func (app *queueFakeApp) ReorderQueuedInput(_ string, from, to int) error`
- `func (app *queueFakeApp) RecallQueuedInput(_ string, index int) (string, error)`
- `func (app *queueFakeApp) deps() Dependencies` — deps 装配本假实现的端口：队列编辑面在这里，工具记录读面刻意留 nil。
- `func altKey(r rune) tea.KeyMsg`
- `func TestQueueFocusReorderRoutesThroughApplication(t *testing.T)` — TestQueueFocusReorderRoutesThroughApplication Alt+Q 进入队列焦点，Shift+↓
- `func TestQueueFocusRecallWritesComposer(t *testing.T)` — TestQueueFocusRecallWritesComposer Alt+R 撤回选中项：原文进输入框（不覆盖
- `func TestQueueFocusDoesNotSwallowGlobalKeys(t *testing.T)` — TestQueueFocusDoesNotSwallowGlobalKeys 队列焦点不吞全局键：Ctrl+C 仍是停止
- `func TestQueueFocusRejectedWhenQueueEmpty(t *testing.T)` — TestQueueFocusRejectedWhenQueueEmpty 没有排队输入时不进入焦点，给明确提示。
- `func TestRenderQueueHighlightsSelection(t *testing.T)` — TestRenderQueueHighlightsSelection 队列焦点下选中行高亮 + 快捷键提示；

### state.go

- `func (cell Cell) Render(_ int) string`
- `func renderConversation(messages []application.Message, width int) string`

### stream.go

- `func waitApplicationEvent(events <-chan protocol.Event) tea.Cmd`
- `func submitInput(submission Submitter, input string) tea.Cmd`
- `func loadMoreHistory(history HistoryPager, limit int) tea.Cmd`
- `func loadLatestHistory(history HistoryPager) tea.Cmd`
- `func tickEvery(d time.Duration) tea.Cmd` — tickEvery 每 d 间隔发送一次 tickMsg，用于刷新界面中的时间显示等。

### suggest_view.go

- `func renderSuggestions(suggestions []application.Suggestion, selected, offset, width int, input string) string`

### team_board_panel_test.go

- `func boardSnapshot() application.Snapshot` — boardSnapshot 在 goal 快照上挂一份团队看板投影（与后端下发的形状一致）。
- `func TestTeamPanelShowsTeamBoardProjection(t *testing.T)`
- `func TestTeamPanelOmitsTeamBoardWithoutPlan(t *testing.T)`
- `func TestTeamBoardLinesReturnNilWithoutPlan(t *testing.T)`

### tool_record_panel.go

- `func (model Model) toolRecordLines() []string` — toolRecordLines 渲染工具记录：一行表头（开关 + 合计成功/失败）+ 每工具一行
- `func topReason(reasons []application.ToolRecordReason) (string, int)` — topReason 取失败最多的原因（并列取词表序在前的那一个，读数确定）。
- `func toolRecordReasonLabel(reason string) string` — toolRecordReasonLabel 把原因标识翻成终端里的短标签。词表只有一份（契约
- `func shortToolRecordTime(at time.Time) string` — shortToolRecordTime 只保留日期与分钟（终端一行放不下秒）。
- `func toolRecordReasonSummary(reasons []application.ToolRecordReason) string` — toolRecordReasonSummary 把原因表折成一行（导出给将来的终端详表用；现在只在

### tool_record_panel_test.go

- `func (app *toolRecordFakeApp) Board() application.ToolRecordBoard`
- `func (app *toolRecordFakeApp) deps() Dependencies` — deps 在 fakeApp 的端口上再绑定工具记录读面。
- `func TestToolRecordPanelRendersSuccessFailureAndTopReason(t *testing.T)`
- `func TestToolRecordPanelStaysSilentWhenDisabledOrUnwired(t *testing.T)` — 关着计数 / 没记过 / 未装配读面 → 整块不出现。
- `func TestToolRecordPanelSurfacesLedgerError(t *testing.T)` — 台账落盘失败要显示成告警（读数照记，但"写不进去"必须看得见）。

### tui.go

- `func NewModel(deps Dependencies) Model`
- `func (model Model) Init() tea.Cmd`
- `func (model Model) Update(message tea.Msg) (tea.Model, tea.Cmd)`
- `func (model Model) windowed() bool`
- `func (model Model) handleKey(message tea.KeyMsg) (tea.Model, tea.Cmd)`
- `func (model Model) handleQueueKey(message tea.KeyMsg) (bool, tea.Model, tea.Cmd)` — handleQueueKey 处理「队列焦点」下的按键。handled=false 表示该键不属于队列
- `func (model *Model) useQueueEditor() (QueueEditor, bool)` — useQueueEditor 是「队列编辑面在不在」的唯一判据：未装配时给出退场提示，
- `func (model Model) reorderQueued(from, to int) (Model, tea.Cmd)` — reorderQueued 调换排队顺序（from → to）：顺序事实源在后端会话队列，TUI 不
- `func (model Model) recallQueued(index int) (Model, tea.Cmd)` — recallQueued 撤回排队输入到输入框（原文追加在当前草稿之后，不覆盖），并
- `func (model Model) queueSelection() int` — queueSelection 返回队列焦点下的有效选中行（钳到 [0, len-1]）。
- `func copyLastResponse(model Model) tea.Cmd` — copyLastResponse 复制最后一条 assistant 回复到系统剪贴板。
- `func (model Model) handleEnter() (tea.Model, tea.Cmd)`
- `func (model *Model) checkPaste() bool` — checkPaste 检测 textarea 是否包含多行粘贴内容，是则折叠为占位符。
- `func (model *Model) foldPaste(old, newVal string)` — foldPaste 检测单次按键中是否插入了大量文本（逐字符粘贴特征），是则折叠为占位符。
- `func (model *Model) afterInput()`
- `func (model Model) autoResizeTextarea() Model`
- `func (model Model) acceptSuggestion(suggestion application.Suggestion) Model`
- `func (model *Model) syncInteractionSelection()`

### tui_test.go

- `func newFakeApp() *fakeApp`
- `func (app *fakeApp) Snapshot() application.Snapshot`
- `func (app *fakeApp) Subscribe(buffer int) <-chan protocol.Event`
- `func (app *fakeApp) SubscribeSession(sessionID string, buffer int) (<-chan protocol.Event, error)`
- `func (app *fakeApp) Submit(_ context.Context, input string) error`
- `func (app *fakeApp) CancelChat(id string) bool`
- `func (*fakeApp) Suggestions(string) []application.Suggestion`
- `func (app *fakeApp) Resolve(_ context.Context, id, option string) error`
- `func (*fakeApp) SwitchEffort(string) error`
- `func (app *fakeApp) LoadMoreHistory(limit int) error`
- `func (app *fakeApp) LoadLatestHistory() error`
- `func (app *fakeApp) deps() Dependencies` — deps 装配本假实现真正提供的端口。队列编辑与工具记录读面刻意留 nil：
- `func TestStatusBarShowsCrossSessionPendingApprovalCount(t *testing.T)` — TestStatusBarShowsCrossSessionPendingApprovalCount E：TUI 最小承载面 =
- `func TestEnterSubmitsRawInput(t *testing.T)`
- `func TestInteractionKeyResolvesThroughApplication(t *testing.T)`
- `func TestCtrlCCancelsActiveChat(t *testing.T)`
- `func TestPlanNodeLifecycleIconsAreDefined(t *testing.T)`
- `func TestFoldedPasteSubmitsOriginalContent(t *testing.T)`
- `func TestCheckPasteFoldsLongSingleLine(t *testing.T)`
- `func TestEditingPastePlaceholderClearsHiddenBuffer(t *testing.T)`
- `func TestInputHistoryRestoresDraft(t *testing.T)`
- `func TestSuggestionNavigationAndAcceptance(t *testing.T)`
- `func TestSigilPrefixesDriveSuggestionMode(t *testing.T)` — TestSigilPrefixesDriveSuggestionMode 钉住四个输入前缀在 TUI 侧的同一口径：
- `func TestApplicationEventRefreshesSnapshot(t *testing.T)`
- `func TestExitEventQuits(t *testing.T)`
- `func TestSubmitErrorBecomesUIError(t *testing.T)`
- `func TestWindowSizeInitializesViewport(t *testing.T)`
- `func TestLoadMoreHistoryCommandUsesRequestedLimit(t *testing.T)`
- `func TestTickRefreshesRunningSnapshot(t *testing.T)`
- `func TestEndKeyReturnsToLatestWhileBrowsingEarlierHistory(t *testing.T)` — TestEndKeyReturnsToLatestWhileBrowsingEarlierHistory 回看更早历史（窗口未

### types.go

- `func currentSuggestions(model Model) []application.Suggestion`

### view.go

- `func (model Model) convHeight() int`
- `func (model Model) topPanelH() int`
- `func (model Model) planPanelH() int`
- `func (model Model) midPanelH() int`
- `func (model Model) bottomPanelH() int`
- `func (model Model) View() string`
- `func (model Model) pendingSessions() []application.SessionInfo` — pendingSessions 返回目录中处于 awaiting_approval 的会话行（跨会话待批
- `func (model Model) pendingApprovalCount() int` — pendingApprovalCount 返回跨会话待批总数（状态行计数；单格审批仍只表达
- `func (model Model) renderPendingApprovals() string` — renderPendingApprovals 渲染待批会话的最小提示行：跨会话计数 + 短 ID。
- `func (model Model) renderInputLine() string`
- `func (model Model) renderConversation() string`
- `func effortBadge(effort string) string`
- `func (model Model) renderStatusBar() string`
- `func (model Model) renderQueue() string` — 渲染窗口封顶 queueVisibleCap 条：只读态固定队首；焦点态窗口跟随选中行。
- `func truncatedListHint(hidden int) string` — truncatedListHint 是面板列表截断的统一提示词（Plan 节点树与队列表共用同一份词表）。
- `func (model Model) renderInteraction() string`
- `func (model Model) renderShortcuts() string`
- `func (model *Model) syncView()`
- `func FormatInput(textareaView string) string` — FormatInput 格式化输入行。
- `func max(first, second int) int`

### driver_client.go

- `func NewDriverClient(ports DriverPortSet, options DriverOptions) *DriverClient` — 装配 TUI 对统一端口的消费视图。
- `func (h *DriverClient) FrameLog() []string` — 返回到目前为止的帧日志。
- `func (h *DriverClient) Err() error` — 返回最近一次取数失败的原因。
- `func (h *DriverClient) SessionID() string` — 读当前视图会话。
- `func (h *DriverClient) Select(sessionID string)` — 切换 TUI 的视图会话。
- `func (h *DriverClient) Snapshot(ctx context.Context) (protocol.Snapshot, error)` — 读会话最新页并投影成 TUI 快照。
- `func (h *DriverClient) LoadMoreHistory(ctx context.Context, limit int) error` — 向前翻一页并合并接缝。
- `func (h *DriverClient) LoadLatestHistory(ctx context.Context) error` — 回到最新一页。
- `func (h *DriverClient) SubagentList(ctx context.Context, sessionID string) (contracthub.SubagentListResult, error)` — 读某会话的子代理摘要。
- `func (h *DriverClient) ListScheduledTasksFor(ctx context.Context, sessionID string) ([]dto.ScheduledTaskStatus, error)` — 读定时/周期任务登记表（`schedule.list`）。
- `func (h *DriverClient) ScheduleTaskFor(ctx context.Context, sessionID string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)` — 整张 `port.ScheduledTaskActions` 的其余三格（`schedule.edit`）。TUI 本波没有
- `func (h *DriverClient) UpdateScheduledTaskFor(ctx context.Context, sessionID, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)`
- `func (h *DriverClient) CancelScheduledTaskFor(ctx context.Context, sessionID, id string) error`
- `func (h *DriverClient) scheduledTaskWrite(ctx context.Context, sessionID, method string, call func(string) (*dto.ScheduledTaskStatus, error)) (*dto.ScheduledTaskStatus, error)` — scheduledTaskWrite 是 schedule.edit 三格共用的投影壳：边缘端口缺失照实报，
- `func (h *DriverClient) Submit(ctx context.Context, text string) error` — 走 `turn.on` 提交输入。
- `func (h *DriverClient) Resolve(ctx context.Context, interactionID, optionID string) error` — 走 `interaction.answer` 裁决待批项。
- `func (h *DriverClient) CancelChat(ctx context.Context, requestID string) (bool, error)` — 走 `turn.off` 中止回合。

### driver_events.go

- `func (h *DriverClient) Subscribe(buffer int) <-chan protocol.Event` — 订阅全部推送。
- `func (h *DriverClient) SubscribeSession(_ string, buffer int) (<-chan protocol.Event, error)` — 注册观察者并交回事件通道。
- `func (h *DriverClient) pump(pushes <-chan port.Push, out chan<- protocol.Event)` — 把 hub 推送翻成 TUI 事件。
- `func (h *DriverClient) eventOf(push port.Push) (protocol.Event, bool)` — 用共享投影把单条 `event` 帧包装成 TUI 事件。
- `func (h *DriverClient) trackTurn(push port.Push)` — 从回合事件更新共享视图状态。

### driver_deps.go

- `func DriverDependencies(ports DriverPortSet, options DriverOptions) (Dependencies, *DriverClient)` — 建立驱动客户端与界面依赖表。
- `func driverUnwiredReason(grid, owner, next string) string` — 生成未接线能力的统一原因。
- `func (u driverUnwiredCompletion) Suggestions(context.Context, string) ([]dto.Suggestion, error)` — 报告补全端口未接线。
- `func (u driverUnwiredSwitches) SetFullAccess(context.Context, bool) (bool, error)` — 报告全权开关端口未接线。
- `func (u driverUnwiredSwitches) SetPermissionProfile(context.Context, string) (string, error)`
- `func (u driverUnwiredSwitches) SetAllowDesktop(context.Context, bool) (bool, error)`
- `func (u driverUnwiredSwitches) SwitchEffort(context.Context, string) error` — 报告 effort 写面未接线。
- `func (u driverUnwiredSwitches) SetReasoningEffort(context.Context, string) error` — 报告推理强度写面未接线。
- `func (u driverUnwiredSwitches) SetLoopLimit(context.Context, int) error` — 报告循环上限写面未接线。
- `func (u driverUnwiredSwitches) SetSessionReleaseWindow(context.Context, int) (int, error)` — 报告驻留窗口写面未接线。
- `func (u driverUnwiredSwitches) SessionReleaseWindow(context.Context) int` — 返回未装配窗口读数。
- `func (u driverUnwiredSwitches) SwitchPlugin(context.Context, string) error` — 报告插件切换写面未接线。
