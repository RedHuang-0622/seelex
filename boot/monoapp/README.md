# boot/monoapp

## 生态位

`boot/monoapp` 是 **backend 诊断台**的 mono 形态组合根，由根 `main.go` 直接调用。
2026-11-08 起 mono 前端只剩 backend（gui/headless/tui 的进程内装配表已删除，
全部走 split 驱动面：`boot/frontendapp*` 与 `entry/`）。

## 职责与非职责

职责：装配 Runtime/Store/Application、backend 诊断台分派（`console`）与逆序关闭；
团队编排后端复用 `sessiondapp.ConfigureTeamwork`，与 split 宿主保持同一套注册语义。
非职责：不处理 split 拓扑的前端进程，不拥有 hub/sessiond 的进程内服务循环；
不再装配任何带窗口/终端的前端（mono + tui/gui/headless 一律点名拒绝）。

## 文件结构与核心实现

- `app.go`：Options/App/Run/Serve/Shutdown（`-topology=split` 与非 backend 前端在装配前拒绝）。
- `frontend.go`：`StartFrontend` 分派（只放行 backend）与 `monoFrontendRejection` 唯一判据。
- `frontend_ports.go`：backend 诊断台（`console.Dependencies`）的装配表。

## 数据流

`main.go` → monoapp.Run → Runtime/Store/Application → Serve（backend/console）→ Shutdown。

## 依赖方向

允许 Application、Backend、Store、Kernel 与 console；禁止 split 前端反向依赖本包。

## 并发与存储

关闭按装配逆序；数据根闸门先于 Store；前端退出不得绕过 App cleanup。

## Review 指南

- `monoFrontendRejection` 是"mono 下谁有装配表"的唯一判据：新增前端形态时先回答
  它在 mono 下的装配表在哪，没有就在这里拒绝并给出 split 命令（D7 文案）。
- backend 语义与 `-topology=mono` 词表（`boot/shared/topology.go`）逐字兼容，
  改动任一侧必须同步 `boot/shared/topology_test.go`。

## 测试与验证

```text
go test ./boot/monoapp -count=1
go build -tags "gui,desktop,production" ./boot/monoapp
```

## 文件与函数索引

核心入口：`Run`、`(*App).Serve`、`(*App).Shutdown`、`StartFrontend`、`monoFrontendRejection`。
