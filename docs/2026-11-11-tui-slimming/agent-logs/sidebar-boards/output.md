# 工作包 M5 交付：TUI 侧栏三看板

日期：2026-11-11 ｜ 执行器：opencode 单车道一波流 ｜ 域：`tui` + `boot/frontendapp/entry`（一行接线）
顺序遵守工作包红线：数据全走驱动端口与事件（与 GUI 同源同形，不开第二条读路）；
不 commit；不触碰 `contract/`、`driver/`、`kernel/`、测试基线以外的车道外文件。

## 1. 文件清单

**新增**（全部在车道内）：

| 文件 | 说明 |
|---|---|
| `tui/sidebar.go` | 侧栏组件：三档布局常量（`sidebarWidth=32` / `sidebarColumnMinWidth=90` / `sidebarStackMinWidth=116`）、三页常量与 Tab 轮换、`handleSidebarKey`（F2/Tab/Esc/Alt+1..3，其余全部让位）、`sidebarTaskListMsg`/`fetchScheduledTasks`/`applySidebarTaskList`（`schedule.list` 读回执）、任务页排序（注意力层降序 + 下次触发升序）、三节渲染（任务/子代理/队友）、`syncSidebarLayout`、按显示宽度截断的 `truncateWidth`（CJK 2 列计）。 |
| `tui/sidebar_test.go` | 六组验收：任务页回执生命周期（排序/四态自述/错误清空/串会话丢弃）、键位边界（F2/Esc/Alt+N/Tab 让位/裸数字进输入框/待批让位/窄终端不吞键）、子代理页复用面板回执、队友页注意力聚合 + 分层函数钉住、驱动读面投影（预设会话解析 + 未装配报错）、布局（堆叠/单页/主区收窄）。 |

**修改**（车道内）：

| 文件 | 变更 |
|---|---|
| `tui/dependencies.go` | 增 `ScheduledTaskReader` 类型别名 = 整张 `port.ScheduledTaskActions`（EffortSwitcher 口径：同一 owner 不做第二份窄接口）；`Dependencies` 增 `ScheduledTasks` 格（只增不改既有格，允许 nil）。 |
| `tui/driver_deps.go` | `DriverPortSet` 增 `ScheduledTasks port.ScheduledTaskActions` 格；`DriverDependencies` 接上（客户端总在，未装配语义由客户端在调用点报"未装配"，与 Subagents 同一口径）。 |
| `tui/driver_client.go` | `ListScheduledTasksFor`（`schedule.list` 投影：端口缺失报"未装配"、空会话经 `enterSession` 解析、错误原样交回、不缓存）+ `ScheduleTaskFor`/`UpdateScheduledTaskFor`/`CancelScheduledTaskFor`（`schedule.edit` 原样投影，TUI 无按键路径）+ 共用投影壳 `scheduledTaskWrite` + 编译期断言 `var _ port.ScheduledTaskActions = (*DriverClient)(nil)`（少实现一格即编译红）。 |
| `tui/goalteam.go` | 注意力四层判据一处函数：`attentionTier`/`attentionTierOf`（词面引 dto 常量，两域同名词不写两次）/`attentionGatePrefix`（消费 ItemGate 词表的**前缀**类别段）/`itemAttentionTier`/`teammateAttentionTier`/`symbol()`/`label()`；`teamBoardLines` 本体未动，仅把"这位成员要不要逐行列出"的判据抽成 `rosterMember`（看板与侧栏共用一份）。 |
| `tui/subagents.go` | `subagentRefreshOnEvent` 判据扩展：Alt+S 面板或侧栏子代理页可见都重读（同一份回执，不开第二条读路）。 |
| `tui/tui.go` | Model 增 5 个侧栏视图态字段（`sidebarOpen/Page` + 任务回执三态，不自持业务状态）；`NewModel` 默认展开、落任务页、读端在时置 loading；`Update` 增 `sidebarTaskListMsg`/`sidebarTickMsg` 两 case、事件叫醒并批（`subagentRefreshOnEvent` ∪ `sidebarRefreshOnEvent`）、`subagentTickMsg` 存活条件扩展；`handleKey` 在面板键之后插侧栏键；`WindowSizeMsg` 走 `syncSidebarLayout` + 首次可见时按页排读。 |
| `tui/view.go` | `View()` 拆 `mainView()` + `sidebarView()`，`lipgloss.JoinHorizontal(lipgloss.Top)`；主区全部宽度改走 `mainWidth()`（状态行/plan/分隔线/建议/输入框/对话渲染）；快捷栏增 `F2 sidebar/F2 fold` 提示。 |
| `boot/frontendapp/entry/split_tui_dependencies.go` | 一行接线：`ScheduledTasks: ports.ScheduledTaskActions`（端口与分级均已存在，scheduleunit 为既有边缘格）。 |
| `boot/frontendapp/entry/split_tui_dependencies_test.go` | 增 `TestSplitTUIScheduledTasksEdgePort`（客户端总接到 + 未装配调用点报"未装配" + 装配后调用透传）与 `fakeScheduledActions` 四格空实现。 |
| `tui/README.md` | 生态位图/文件结构/交互键位/Review 指南增侧栏条目；文件与函数索引增 `sidebar.go`/`sidebar_test.go` 两节与 goalteam/driver_client 新函数（含 goalBadge 陈旧签名一并修正）。 |
| `docs/2026-11-11-tui-slimming/baseline.md` | 追加 M5 记账节。 |

## 2. 测试清单与结果

```text
$ go test ./tui/... -count=1
ok  github.com/RedHuang-0622/seelex/tui   （含新增 6 组用例；既有 24+ 组全绿）

$ go test ./boot/frontendapp/entry/ -tags tui -count=1
ok  github.com/RedHuang-0622/seelex/boot/frontendapp/entry

$ go test ./test/ -count=1          # 仓库级集成 + 闭包门禁
ok  github.com/RedHuang-0622/seelex/test   （TestTUIClosureIsContractOnly /
                                            TestTUIProductEntryHasNoSiblingFrontends /
                                            TestRuntimeTopologyBaseline 全绿）

$ go test ./boot/... -tags tui -count=1   # 全绿（hubapp/monoapp/sessiondapp/…）
$ gofmt -l tui boot/frontendapp/entry     # 无输出
$ go vet ./... && go vet -tags tui ./boot/frontendapp/...   # 干净
$ go build ./... && go build -tags "gui,desktop,production" ./...   # 全绿
```

**已红灯（车道外，M0-M4 波遗留，M5 只上报不修复；与本波改动无依赖边——失败包
不 import `tui`/`entry`）**：

- `application/input` `TestSuggestionsCombineAndSortDomains`
- `application/assembly/integration` `TestSuggestionsAndSkillRouting`
- `e2e` `TestFacadeDependencyClosureRatchet`（`internal/proclive` 未登记闭包；
  引入方是 M1 波改的 `boot/supervisorapp/supervisor_transport.go`）
- `e2e` `TestStoreDependencyClosureHasNoSeelexUpwardDependency`（同上来源）

## 3. 三面板数据源与事件链（逐面板）

**① 后台异步任务**：
读 = `Dependencies.ScheduledTasks`（整张 `port.ScheduledTaskActions` 的 alias，
线上方法 = `schedule.list`，与 GUI 定时任务面板同一条线上读）。
写 = DriverClient 原样投影 `schedule.edit` 三格，界面无按键（侧栏只读）。
推 = `schedule.registered/cancelled/fired` 是 **store 结构事件**（`store/session/session.go`
的冷启动重放面），**不经前端 protocol.Event 事件面**；前端可见载体 =
`runtime.changed` 事件携带的 `Runtime.ScheduledTasks` 投影（`live_events.go`
既有 `EventRuntimeChanged` 折叠；与 GUI 面板同源同形）。刷新 =
打开/切页/runtime.changed 叫醒 + 3s 节拍（复用 `subagentRefreshEvery`，不引入第二种节奏）。
板上登记表是**全局任务登记表**（服务端 `schedule.list` = `assembly.Runtime.ScheduledTasksSnapshot()`），
与 GUI 一致，不做跨会话丢弃；回执的会话键只回答"这次读是谁发起的"（串会话回执整条丢）。
⚠ 见 §7 未决语义 ①。

**② 子代理**：复用 `subagents.go` 的同一份读面回执（`model.subsessions`，
`execution.subagent_list`）——侧栏不持第二份状态、不开第二条读路；事件叫醒条件
扩为"面板或侧栏子代理页可见"；行渲染复用 `subagentStateLabel`/`subagentStateCounts`。

**③ 队友**：`Snapshot.Runtime.TeamworkBoard`（与 Alt+T 面板、GUI 团队看板同一份权威
投影，无 IO）；在编成员判据 `rosterMember`（唯一一份，看板共用）；归属判据与后端
看板投影同一条（`item.Role == member.Role` 严格匹配）。

## 4. 键位 / 折叠 / 窄终端行为

- **键位**：`F2` 开合；`Tab` 轮换页（`suggMode` 时让位给建议接选）；`esc` 关闭
  （面板/审批/队列优先——`handlePanelKey`→`handleSidebarKey` 顺序 + Interaction/
  queueFocus 双让位守卫）；`alt+1/2/3` 跳页。**裸数字 1/2/3 不做切页键**（composer
  是常驻焦点，"新增不冲突键"红线）；字符画页签 `[1]任务` 的数字是视觉标签，
  实际按键写进页签高亮与快捷栏 hint（`F2 sidebar`/`F2 fold`）。
- **三档布局**（常量+注释）：宽 `<90` 侧栏整列隐藏（主区占满，`mainWidth()==width`）；
  `90–115` 单页轮换；`≥116` 三节纵向堆叠同屏（页签行高亮当前页）。行数预算按
  屏高再收（`sidebarRowBudget`：整屏 − 8 ÷ 节数，宁少勿溢）。
- **折叠**：F2 手动折叠/展开；折叠态侧栏不吞任何键（含 Esc）。
- **注意力四层**：🔔 提请注意 > ⟳ 运行中 > ✔ 已完成 > · 空闲；任务行按层降序、
  同层按下次触发升序（稳定排序）；队友取"成员状态 ∪ 名下工作项"最高层。

## 5. 闭包门禁结果

`TestTUIClosureIsContractOnly` 等门禁**全绿**（`go test ./test/`）。侧栏实际新增
import 面：`contract/dto`（任务 DTO）、`contract/hub`（子代理摘要类型）、
`driver/port`（经既有 `ScheduledTaskReader` alias，在 `dependencies.go`——允许集内）；
均在 `tuiClosureAllowlist` 冻结集（`contract/*` + `driver/{boardview,port}` + `tui` +
`tui/splash`）之内，未新增 Seelex 包依赖边。

## 6. 终态产物体积（`scripts/build-dev.sh tui`）

| 产物 | 字节数 | MiB | 对照 M3b 基线 |
|---|---:|---:|---|
| `dist/bin/seelex_tui.exe` | 6,861,824 | 6.54 | 6.36 MiB（+0.18 MiB，侧栏 + 驱动读格） |

`dist/dev/seelex.exe` 为 D18 旧路径转发壳（2.18 MiB），非重复 TUI。
构建过程遵守 MEMORY.md 铁律：构建前确认无运行中 seelex 进程、只覆盖 `dist/` 内
两个二进制产物，未触碰 `.seelex/` 会话与 `config/` 配置（无删除操作）。

## 7. 阻塞与未决语义上报

1. **任务登记表的归属口径（已按 GUI 现状实现，需产品确认）**：`schedule.list`
   返回**全局任务登记表**（不是当前会话私有名册）——侧栏因此与 GUI 定时任务面板
   同样显示全部登记任务，不做跨会话过滤；而子代理页是"当前视图会话名下"。
   两个页面归属语义不同（一个全局、一个会话内），工作包文本未裁决这一点；本波
   选择了"与 GUI 同源同形"优先。若产品要求 TUI 任务页只看当前会话，需要
   `schedule.list` 增加会话过滤格（涉及 driver 契约，超出本车道）。
2. **`runtime.changed` 叫醒的覆盖面**：任务增删/触发产生的 `schedule.*` 结构事件
   不经前端事件面，若变更发生在**其它会话**（任务默认每次触发新建会话），当前视图
   会话收不到 `runtime.changed`——侧栏靠 3s 节拍兜底对账（≤3s 延迟）。若要即时
   唤醒，需板侧把 schedule 变更并入当前会话的 `runtime.changed` 推流（车道外）。
3. **车道外红灯**（§2 已列）：`application/input`、`application/assembly/integration`
   两条 Suggestions 用例与 `e2e` 两条依赖闭包门禁在 M0-M4 波之后即红；M5 未触碰
   相关文件，但**仓库级 `go test ./...` 目前不是全绿**——收口波需先裁决这几条。
4. `scripts/gen_core_readme_index.py` 对 `tui` 包不做自动索引（`tui` 不在
   `SETTLED_TREES`），本波手工维护索引；`test/` 分卷覆盖自检在该脚本下报红
   （大量 test 包文件未归卷，属该脚本/其它波的车道外问题）。
