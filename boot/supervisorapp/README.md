# boot/supervisorapp

## 生态位

`boot/supervisorapp` 负责 hub/sessiond 进程驻留、拓扑解释、级联收尾与前端诊断。

## 职责与非职责

职责：EnsureHub、EnsureHost、ShutdownCascade、二进制探测、endpoint 兼容检查和诊断。
Windows 上 hub/sessiond 等后台子进程统一经 `internal/winhide` 启动，不弹控制台窗口。
非职责：不持有会话业务状态、不执行回合、不装配 Application。

## 文件结构与核心实现

- `residency.go`：Supervisor、Topology 对接与驻留流程。
- `supervisor_*.go`：驱动侧零编排适配、线上动作翻译和进程句柄。
- `diagnose.go`：只读端口诊断。
- `split.go`：保证板可用后调用 frontendapp/entry。

## 数据流

根入口 → supervisorapp → hub/sessiond 进程 → frontendapp/entry。

## 依赖方向

允许 hubapp、frontendapp、sessiond 的窄连接 API、contract、infra/supervisor。
禁止把前端或 sessiond 的业务类型复制进本包。

## 并发与错误语义

顺序固定为 host → board；每步有界，超时后才强杀；级联顺序只存在于 infra/supervisor。

## 测试与验证

```text
go test ./boot/supervisorapp ./infra/supervisor -count=1
go test ./test -run "TestSupervisor|TestSplitFrontend|TestRuntimeTopologyBaseline" -count=1
```

## 文件与函数索引

核心入口：`NewSupervisor`、`EnsureHub`、`EnsureHost`、`ShutdownCascade`、`Diagnose`、`SplitServe`。
