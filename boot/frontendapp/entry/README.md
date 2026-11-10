# frontendapp/entry

## 生态位

具体 split 前端启动层：把已解析的驱动端口装配成 TUI、GUI 或 headless。
主要调用方：根入口（`-topology=split`）与 `boot` 的 compat 导出面。

## 职责与非职责

职责：具体前端分发、拨号、模型/依赖构造和前端循环启动。非职责：不保证板子存在、
不实现 DriverPorts、不装配进程内引擎 owner。

**产品边界（决议 2026-11-10，docs/2026-11-10-gui-slimming/plan.md）**：每个前端
产物只含自己——`gui` 标签产物只装配 GUI（TUI/headless 显式拒绝并给出可回滚的
下一步）；TUI/headless 由不带 `gui` 标签的产物承担。

## 文件结构与核心实现

- `split_frontend.go`：split 分发（形态无关，无构建标签）。
- `split_frontend_tui.go`（`!gui`）：TUI 装配与 headless 分发。
- `split_frontend_gui.go`（`gui`）：GUI 装配；`splitWiredFrontends` 是放行面的
  唯一清单，TUI/headless/backend 各有"说清缺什么"的拒绝文案。
- `split_headless.go`（`!gui`）：headless 装配。
- `split_tui_dependencies.go`（`!gui`）：DriverPorts 到 TUI 形状。
- `tui_loop.go`（`!gui`）：终端循环。

构建标签纪律：`gui` 产物的闭包不得出现 `tui`/`headless`
（门禁：`test/split_frontend_gate_test.go` 的闭包判据 + `TestTestFacadeNotInGUIProduct`）。

## 数据流与依赖

supervisor → pipe/state-dir → entry → frontendapp.DialDriver → concrete frontend。
允许依赖具体前端与父 frontendapp 包；禁止依赖 application/backend/store
（AST 门禁钉着）。

## 并发与 Review

连接只由一次前端运行持有；GUI 不在装配阶段开窗口。Review 时确认 no-engine split
边界与构建标签归属（改动放行面清单必须同步判据）。

## 测试与验证

```text
go test ./boot/frontendapp/entry ./boot -count=1                 # !gui 形态（TUI/headless 装配分级）
go test -tags "gui" ./boot/frontendapp/entry ./boot -count=1     # gui 形态（放行面 + 真板 rig）
go test ./test -run "TestSplit|TestTUI|TestHeadless" -count=1
go build -tags "gui,desktop,production" ./boot/frontendapp/entry
go list -deps -tags "gui,desktop,production" ./boot/frontendapp/entry | grep -E "seelex/(tui|headless)"   # 必须为空
```

测试归属：装配函数的单元判据随被测函数放本包（`split_tui_dependencies_test.go`、
`split_headless_test.go`、`split_frontend_gui_test.go`）；依赖 boot 测试现场
（startTestHub/RunHost）的真板 rig 判据留在 `boot` 包，走导出面。

## 文件与函数索引

入口：`StartSplit`、`SplitAttachTUI`（!gui）、`SplitAttachGUI`（gui）、
`SplitAttachHeadless`（!gui）、`StartTUI`（!gui）。
