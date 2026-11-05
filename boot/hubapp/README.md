# boot/hubapp

## 生态位

`boot/hubapp` 是 `seelex-hub` 的进程组合根，由 `infra/hub` 直接调用。

## 职责与非职责

职责：单实例锁、endpoint、监听端、lease/journal 装配、观察者、debug 面和关闭顺序。
非职责：不装配 Runtime、Application、Backend、sessiond 或任何前端。

## 文件结构与核心实现

- `hub.go`：HubApp 生命周期。
- `hub_endpoint.go` / `hub_lock_*` / `hub_probe_*`：发现与单实例。
- `hub_index.go` / `hub_journal.go` / `hub_decision.go`：hub 侧端口装配。
- `hub_journal.go` 在写宿主时间线前解析 session→workspace，事件落到会话所属
  `project-*`；读 seq 时合并历史 split 版本遗留的默认项目日志，避免冷启动后
  `last_seq` 回到 0。
- `hub_edit_fork.go`：`session.edit_and_fork` 的板侧写臂。父 sessiond 返回
  resolve/validate 后的 fork plan；这里用板的全权 store scope 写 child 与 context，
  绑定父工作区，避免 sessiond 越过 D11 写另一个会话。
- `hub_debug*.go`：debug 监听与单次线协议调用。
- `hub_launch.go`：拉起 sessiond 的启动器。

## 数据流

`infra/hub` → `RunHub` → 锁/endpoint/listener/server → `Serve` → `Shutdown`。

## 依赖方向

允许 `application/hub` 与其 server、contract、store、`boot/shared`、`internal/*`。
禁止 Runtime/Backend engine、GUI/TUI/headless、driver/hubclient 或 driver/boardview。

## 并发与错误语义

先锁再发布 endpoint；关闭顺序固定为停推送、关监听、断连接、清 endpoint、放锁。

## 扩展方式与 Review 指南

新能力先判断是否是板侧领域或纯路由；transport 门禁和 hub 闭包门禁必须同时保持绿。

## 测试与验证

```text
go test ./boot/hubapp -count=1 -timeout=180s
go test ./test -run TestHubHasNoFrontendOrEngineDependencies -count=1
```

## 文件与函数索引

核心入口：`RunHub`、`HubSelfCheck`、`HubHostLauncher`、`ReadHubEndpoint`、
`WriteHubEndpoint`、`HubDebugRPC`。详细函数索引由源码 doc 注释维护。
