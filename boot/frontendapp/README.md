# boot/frontendapp

## 生态位

`boot/frontendapp` 持有 split 前端共享的驱动端口装配与平台拨号（2026-11-08 起
split 是全部前端的唯一形态）。具体前端启动在其 `entry` 子包。

## 职责与非职责

职责：DriverPorts、拨号、双工拆分、端口分级。非职责：不 import Application owner、
Backend、Store 或 Kernel 实现，不装配进程内引擎。

## 文件结构与核心实现

- `driver_ports.go`：统一端口集合与分级表。
- `split_driver_ports.go`：关键/边缘端口检查。
- `tui_dial.go`：前端唯一驱动拨号点。
- `entry/`：TUI/GUI/headless split 具体启动。

## 数据流

supervisor 提供 pipe/state-dir → DialDriver → DriverPortsFromClient → entry 折成具体前端依赖。

## 依赖方向

允许标准库、contract、driver/port、driver/hubclient、internal/startup、internal/hubwire
与具体前端包。禁止 Application owner、Backend、Store、Kernel。

## 并发、安全与扩展

驱动连接只由当前前端持有；断开连接不关会话。新增端口必须同时更新分级表和台账测试。

## 测试与验证

```text
go test ./boot/frontendapp ./test -run "TestSplit|TestDriver|TestTUI|TestHeadless" -count=1
go test ./test -run TestFrontendHasNoOwnerOrEngineDependencies -count=1
```

## 文件与函数索引

- `func DialDriver(ctx context.Context, options DriverDialOptions) (*hubclient.Client, error)`
- `func DriverPortsFromClient(client *hubclient.Client) DriverPorts`
- `func DriverPortGrades() []PortGrade`
- `func DriverPortIsSet(ports DriverPorts, name string) bool`
- `func SplitPortReadiness(frontend string, ports DriverPorts, report func(string)) error`
