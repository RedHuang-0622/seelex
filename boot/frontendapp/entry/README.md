# frontendapp/entry

## 生态位

具体 split 前端启动层：把已解析的驱动端口装配成 TUI、GUI 或 headless。

## 职责与非职责

职责：具体前端分发、拨号、模型/依赖构造和前端循环启动。非职责：不保证板子存在、
不实现 DriverPorts、不装配进程内引擎 owner。

## 文件结构与核心实现

- `split_frontend.go`：split 分发。
- `split_frontend_tui.go` / `split_frontend_gui.go`：具体前端装配。
- `split_headless.go`：headless 装配。
- `split_tui_dependencies.go`：DriverPorts 到 TUI 形状。
- `tui_loop.go`：终端循环。

## 数据流与依赖

supervisor → pipe/state-dir → entry → frontendapp.DialDriver → concrete frontend。
允许依赖具体前端与父 frontendapp 包。

## 并发与 Review

连接只由一次前端运行持有；GUI 不在装配阶段开窗口。Review 时确认 no-engine split 边界。

## 测试与验证

```text
go test ./test -run "TestSplit|TestTUI|TestHeadless" -count=1
go build -tags "gui,desktop,production" ./boot/frontendapp/entry
```

## 文件与函数索引

入口：`StartSplit`、`SplitAttachTUI`、`SplitAttachGUI`、`SplitAttachHeadless`、`StartTUI`。
