# frontendapp/entry

## 生态位

具体 split 前端启动层：把已解析的驱动端口装配成 TUI、GUI 或 headless。
主要调用方：根入口 / `infra` 组合根（`-topology=split`）与 `boot` 的 compat 导出面
（TUI 入口：`boot/frontendapp_compat_tui.go`，`tui` 标签）。

## 职责与非职责

职责：具体前端分发、拨号、模型/依赖构造和前端循环启动。非职责：不保证板子存在、
不实现 DriverPorts、不装配进程内引擎 owner。

**产品边界（决议 1：每个前端产物只含自己）**：`gui` 标签产物只装配 GUI；
`tui` 标签产物只装配 TUI（mono 产物退役 2026-11-21 后，seelex.exe 发布链也由 tui
标签产物承担）。无标签（`!gui && !tui`）文件保留 headless 装配的词汇与门禁，但
发布链不再编译出无标签产物。其余形态显式拒绝并给出可回滚的下一步。

## 三标签矩阵（M1，docs/2026-11-11-tui-slimming/plan.md）

| 文件 | 构建标签 | 产物 | wired 清单 |
|---|---|---|---|
| `split_frontend_gui.go`（含测试） | `gui` | seelex_gui（`-tags gui,desktop,production`） | [gui] |
| `split_frontend_tui.go`（含测试） | `tui` | seelex_tui / seelex.exe（`-tags tui`；组合根 infra/tui，mono 退役 2026-11-21 起发布链同根） | [tui] |
| `tui_loop.go`（`StartTUI`） | `tui` | 同上 | — |
| `split_tui_dependencies.go`（含测试） | `tui` | 同上 | — |
| `split_headless.go`（含测试） | `!gui && !tui` | （无标签产物已随 mono 退役 2026-11-21，无产物编译） | [headless] |
| `split_frontend.go`（共享） | 无 | 全部 | — |

三个标签集编译期互斥（`-tags tui` 时 `!gui && !tui` 文件不编译；no-tags 时 `tui` 文件
不编译；gui 标签时两者皆不编译），跨集同名符号安全。三份 `splitWiredFrontends` /
`splitFrontendWired` / `splitServeFrontend` / `PreflightSplitFrontend` 结构相似是
**标签互斥的产物语义**（放行面与拒绝文案只在各自标签文件里成立），不许抽成共享判据。

## 文件结构与核心实现

- `split_frontend.go`：split 分发（形态无关，无构建标签）；`splitFrontendNotWired`
  是"尚未迁到驱动面"（backend）的唯一说法。
- `split_frontend_tui.go`（`tui`）：TUI 装配与 headless/gui 拒绝；
  `splitWiredFrontends = []string{"tui"}`，TUIDriverModel / SplitAttachTUI /
  attachSplitTUI / splitTUIDriverID 在这里或同标签的依赖文件。
- `tui_loop.go`（`tui`）：终端循环（`StartTUI`）。
- `split_tui_dependencies.go`（`tui`）：DriverPorts 到 TUI 形状（唯一驱动装配表）。
- `split_headless.go`（`!gui && !tui`）：headless 装配与 tui/gui 拒绝；
  `splitWiredFrontends = []string{"headless"}`。
- `split_frontend_gui.go`（`gui`）：GUI 桌面分发；
  `splitWiredFrontends = []string{"gui"}`，TUI/headless/backend 各有
  "说清缺什么"的拒绝文案。
- `split_gui_attach.go`（`!tui && !im`）：GUI 桌面与 Web 共用的唯一驱动装配辅助（`SplitAttachGUI`、`splitGUIDependencies`、`guiOptionsFromSplit`）。
- `split_gui_web.go`（`!tui && !im`）：纯 Go Web Dev Build 入口 `RunSplitGUIWeb`，复用 `SplitAttachGUI` 启动 `gui.RunWeb`。

构建标签纪律：`gui` 产物的闭包不得出现 `tui`/`headless`；`tui` 产物的闭包不得出现
`gui`/`headless`；无标签产物不得编入 TUI 形态专属文件
（门禁：`test/split_frontend_gate_test.go` 的三标签互斥判据 +
`test/runtime_topology_baseline_test.go` 的 supervisorapp tui 口径 + `TestTestFacadeNotInGUIProduct`）。

## 数据流与依赖

supervisor → pipe/state-dir → entry → frontendapp.DialDriver → concrete frontend。
允许依赖具体前端与父 frontendapp 包；禁止依赖 application/backend/store
（AST 门禁钉着）。

## 并发与 Review

连接只由一次前端运行持有；GUI 不在装配阶段开窗口。Review 时确认 no-engine split
边界与构建标签归属（改动放行面清单必须同步判据；三份同形结构的 dispatch/
Preflight 属产物语义复制，不许合并）。

## 测试与验证

```text
go test ./boot/frontendapp/entry -count=1                             # 无标签：headless 装配分级
go test -tags tui ./boot/frontendapp/entry -count=1                   # tui：驱动装配分级（TestSplitTUIDependenciesDegrade…）
go test -tags "gui" ./boot/frontendapp/entry -count=1                 # gui：放行面 + 关键端口分级
go test ./boot -count=1                                               # 无标签：真板 rig（SplitAttachHeadless 链路）
go test ./test -run "TestSplit|TestTUI|TestHeadless" -count=1         # 三标签互斥门禁（M3/M4 两格按方案仍红）
go test -tags tui ./test -run "TestTUIMonoLegacyGate|TestSplitFrontendProcess|TestTUIDriver|TestSubsessionReadSurface" -count=1
go build ./... && go build -tags tui ./... && go build -tags "gui,desktop,production" ./...
go list -tags "gui,desktop,production" -deps ./boot/frontendapp/entry | grep -E "seelex/(tui|headless)"   # 必须为空
```

测试归属：装配函数的单元判据随被测函数与**标签**放本包（`split_tui_dependencies_test.go`
走 `tui`、`split_headless_test.go` 走 `!gui && !tui`、`split_frontend_gui_test.go` 走
`gui`）；依赖 boot 测试现场（startTestHub/RunHost）的真板 rig 判据留在 `boot` 包，
走导出面。

## 文件与函数索引

入口：`StartSplit`、`SplitAttachTUI`（tui）、`SplitAttachGUI`（!tui && !im）、`RunSplitGUIWeb`（!tui && !im）、
`SplitAttachHeadless`（!gui && !tui）、`StartTUI`（tui）。
