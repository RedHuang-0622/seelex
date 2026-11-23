# boot/supervisorapp

## 生态位

`boot/supervisorapp` 负责 hub/sessiond 进程驻留、拓扑解释、级联收尾与前端诊断。

## 职责与非职责

职责：启动时先探测用户 state dir，复用在线 hub，缺失才初始化；按需拉起 sessiond；
全局收尾通过 hub 完成 sessiond → frontend → hub 的顺序；并提供二进制探测、
endpoint 兼容检查和诊断。产品入口面（`ServeGUI` / `ServeTUI`）只做产品校验
（前端形态 + 拓扑），装配与拉起复用 `SplitServe`，不复制装配知识。
Windows 上 hub/sessiond 等后台子进程统一经 `internal/winhide` 启动，不弹控制台窗口。
非职责：不持有会话业务状态、不执行回合、不装配 Application。

## 文件结构与核心实现

- `residency.go`：Supervisor、Topology 对接与驻留流程。
- `supervisor_*.go`：驱动侧零编排适配、线上动作翻译和进程句柄。
- `diagnose.go`：只读端口诊断。
- `split.go`：保证板可用后调用 frontendapp/entry。
- `gui.go`：`ServeGUI`——GUI 产物的入口面：只校验前端==gui、拓扑==split，装配复用 `SplitServe`。
- `tui.go`：`ServeTUI`——TUI 产物的入口面（与 `ServeGUI` 逐字对称）：只校验前端==tui、
  拓扑==split（tui 缺省 split 由 `shared.ResolveTopology` 给出），装配与拉起全部复用
  `SplitServe`；调用方是 `infra/tui` 组合根（M3 接线，
  docs/2026-11-11-tui-slimming/plan.md）。mono 产物已退役（2026-11-21），
  本产物就是默认 seelex 产物。

## 数据流

根入口 → supervisorapp → hub/sessiond 进程 → frontendapp/entry。

## 依赖方向

M2（docs/2026-11-10-gui-slimming/plan.md）后只允许：frontendapp（含 entry）、
`internal/hostlink`（板连接）、`internal/localhub`（endpoint/锁/install id）、
`store/root`（判活，机制基座导出面）、`boot/shared`（角色/诊断词表）、`internal/startup`
（二进制发现）、contract、driver/hubclient、infra/supervisor、`internal/winhide`。
**禁止** boot/hubapp、boot/sessiondapp（boot/monoapp 已随 mono 产物退役
2026-11-21 删除）——编排面拉起这些进程但不
链接它们（门禁 `TestSupervisorappHasNoImplementationClosure`，两套标签口径）。
禁止把前端或 sessiond 的业务类型复制进本包。

## 并发与错误语义

启动顺序固定为 frontend 进程进入 → 复用/初始化 hub → 按需 sessiond。全局收尾顺序固定
为 online sessiond → 所有 frontend → hub；每步有界，超时才强杀。

## 测试与验证

```text
go test ./boot/supervisorapp ./infra/supervisor -count=1
go test ./test -run "TestSupervisor|TestSplitFrontend|TestRuntimeTopologyBaseline" -count=1
```

## 文件与函数索引

核心入口：`NewSupervisor`、`EnsureHub`、`EnsureHost`、`ShutdownCascade`、`Diagnose`、`SplitServe`、`ServeGUI`、`ServeTUI`。
