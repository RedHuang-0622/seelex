# boot/hubapp

## 生态位

`boot/hubapp` 是 `seelex-hub` 的进程组合根，由 `infra/hub` 直接调用。

## 职责与非职责

职责：单实例锁、endpoint、监听端、lease、只读 legacy 事件历史、持久 settings
owner、观察者、debug 面、hub-owned tray 和关闭顺序。托盘只管理生命周期：
打开/关闭 GUI 窗口、收掉 sessiond、完全关闭；窗口内不运行第二套队列或会话状态。
非职责：不装配 Runtime、Application、Backend、sessiond 或任何前端。

## 文件结构与核心实现

- `hub.go`：HubApp 生命周期。
- `hub_endpoint.go` / `hub_lock_*` / `hub_probe_*`：发现与单实例。
- `hub_index.go` / `hub_legacy_events.go` / `hub_decision.go`：hub 侧只读兼容与
  设置版本装配。
- `hub_legacy_events.go` 只读历史 `framework-events.json`，用于迁移、旧 busy 与
  孤儿审批兼容；不提供 Append，也不在 register 时补写 `turn.interrupted`。
- `hub_edit_fork.go`：`session.edit_and_fork` 的板侧写臂。父 sessiond 返回
  resolve/validate 后的 fork plan；这里用板的全权 store scope 写 child 与 context，
  绑定父工作区，避免 sessiond 越过 D11 写另一个会话。
- `hub_session_delete.go`：休眠会话的持久数据删除端。绑定存在时走显式项目作用域；
  未绑定时按 session 哈希定位并核验目录身份。无持久数据返回
  `application/hub.ErrSessionDataNotFound`，由 RPC 层作为 index-only 的合法通过态，
  与真实读盘、身份或删除错误分开。
- `hub_debug*.go`：debug 监听与单次线协议调用。
- `hub_launch.go`：拉起 sessiond 的启动器；`HubHostLauncher` 装配点把子进程
  stdout/stderr 接进 `hub_launch_log.go` 的启动日志（数据根取 `--store-path` 的父目录）。
- `hub_launch_log.go`：sessiond 启动观测的落盘面——`<数据根>/logs/sessiond-launch-<YYYYMMDD>.log`
  按天滚动的追加日志。**hub 是唯一写者**（子进程输出经 exec 管道由 hub 的拷贝
  goroutine 写入，不存在 Windows 多进程交叉写坏），日志里能看到每次 launch 标记、
  sessiondapp 的分段探针行（`[probe] stage=<name> ms=<n>`，见 `boot/sessiondapp`
  README）与宿主"冷启动：进程启动 → host.register 完成"读数。logs/ 属用户数据区：
  本文件只有追加动作，**没有任何清理/轮转删除逻辑**；拿不到数据根（hub 未带
  `--store-path`）或日志建不了时显式降级为旧行为（输出丢弃），观测面故障不堵唤醒路。
- `tray.go`：split 常驻形态的 hub 托盘；打开 GUI 时注入 hub state、hub/sessiond
  binary 与 `SEELEX_HUB_OWNS_TRAY=1`，使 GUI 只作为可关闭窗口前端。

## 数据流

`infra/hub` → `RunHub` → 锁/endpoint/listener/server → `NewHubTray`（可选）
→ `Serve` → `Shutdown`。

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
go test ./boot/hubapp -run TestSessiondLaunchLog -count=1 -v
go test ./test -run TestHubHasNoFrontendOrEngineDependencies -count=1
```

## 文件与函数索引

核心入口：`RunHub`、`HubSelfCheck`、`HubHostLauncher`、`ReadHubEndpoint`、
`WriteHubEndpoint`、`HubDebugRPC`。详细函数索引由源码 doc 注释维护。
