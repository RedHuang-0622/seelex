# boot 组合根文件归属（T3.1）

> 事实源：2026-11-04 T3.1 开工时的 `boot/` 目录（42 个生产 Go 文件、19 个测试
> Go 文件）。目标不是把同名文件整体 alias 到新包，而是让编译闭包与运行拓扑一致。

## 1. 当前测量

| 项 | 数量 |
|---|---:|
| `boot/` 生产 Go 文件 | 42 |
| `boot/` 测试 Go 文件 | 19 |
| T1 已迁出的 `boot/sessiondapp` 生产文件 | 以该目录 README 为准 |

## 2. 生产文件归属

| 当前文件 | 目标包 | 为什么 | 调用方迁移 | 测试迁移 |
|---|---|---|---|---|
| `app.go` | `frontendapp` | mono 前端所需完整 Application 装配。 | 根 `main.go`/`boot.Run` 调用方改 `frontendapp.Run`。 | 启动装配测试随 owner；跨入口用例留 `test/`。 |
| `diagnose.go` | `frontendapp` | 前端诊断只读 hub endpoint 与本地启动信息。 | split/mono 诊断入口改 frontendapp。 | `diagnose_test.go` 随包。 |
| `driver_ports.go` | `frontendapp` | split 驱动端口集合是前端适配面。 | split 入口与前端依赖装配。 | 端口台账/结构门禁留 `test/`。 |
| `frontend.go` | `frontendapp` | 前端形态分派。 | 根入口。 | `frontend_test.go` 随包。 |
| `frontend_gui.go` | `frontendapp` | GUI mono/split 装配。 | GUI 入口。 | GUI 构建测试随包。 |
| `frontend_ports.go` | `frontendapp` | headless/console mono 依赖适配。 | headless/console 入口。 | 对应前端测试随包或 `test/`。 |
| `frontend_tui.go` | `frontendapp` | TUI mono 装配。 | TUI 入口。 | TUI 装配测试随包。 |
| `hub.go` | `hubapp` | hub 组合根、生命周期与资源顺序。 | `infra/hub`。 | `hub_test.go` 随包。 |
| `hub_debug.go` | `hubapp` | hub debug 监听面。 | hub 组合根。 | `hub_debug_test.go` 随包。 |
| `hub_debug_rpc.go` | `hubapp` | hub debug RPC 客户端入口。 | `infra/hub debug rpc`。 | 由 debug 用例覆盖。 |
| `hub_decision.go` | `hubapp` | 审批决策持久化桥。 | hub 组合根。 | `busy_restore_journal_test.go` 随包。 |
| `hub_endpoint.go` | `hubapp` | endpoint 布局、安装标识与发现文件。 | hub/frontends。 | `hub_endpoint_test.go` 随包。 |
| `hub_index.go` | `hubapp` | store 扫描到 hub 索引的装配适配。 | hub 组合根。 | `hub_reindex_test.go` 随包。 |
| `hub_journal.go` | `hubapp` | hub 事件 journal 装配。 | hub 组合根。 | journal/恢复测试随包。 |
| `hub_launch.go` | `hubapp` | hub 拉起 sessiond 的进程启动器。 | hub 组合根；只使用 shared 路径/角色常量。 | launcher 集成测试留 `test/`。 |
| `hub_lock_unix.go` | `hubapp` | hub 单实例锁的平台实现。 | hub 组合根。 | endpoint/lock 测试随包。 |
| `hub_lock_windows.go` | `hubapp` | hub 单实例锁的平台实现。 | hub 组合根。 | endpoint/lock 测试随包。 |
| `hub_probe_unix.go` | `hubapp` | endpoint 存活探测。 | hub endpoint。 | endpoint 测试随包。 |
| `hub_probe_windows.go` | `hubapp` | endpoint 存活探测。 | hub endpoint。 | endpoint 测试随包。 |
| `mono_board_adapter.go` | `frontendapp` | mono 前端 Board 端口适配。 | mono 前端依赖表。 | Board 前端测试随包。 |
| `mono_conversation_adapter.go` | `frontendapp` | mono 前端会话端口适配。 | mono 前端依赖表。 | 会话前端测试随包。 |
| `mono_local_adapter.go` | `frontendapp` | mono 前端本地能力适配。 | mono 前端依赖表。 | 前端装配测试随包。 |
| `mono_observations.go` | `frontendapp` | mono 事件/观察面适配。 | mono 前端依赖表。 | `mono_observations_test.go` 随包。 |
| `mono_policy_adapter.go` | `frontendapp` | mono 前端策略端口适配。 | mono 前端依赖表。 | 策略前端测试随包。 |
| `mono_schedule_adapter.go` | `frontendapp` | mono 前端定时任务适配。 | mono 前端依赖表。 | 定时任务前端测试随包。 |
| `mono_session_adapter.go` | `frontendapp` | mono 前端会话生命周期适配。 | mono 前端依赖表。 | 会话前端测试随包。 |
| `mono_turn_adapter.go` | `frontendapp` | mono 前端回合适配。 | mono 前端依赖表。 | 回合前端测试随包。 |
| `mono_workspace_adapter.go` | `frontendapp` | mono 前端工作区适配。 | mono 前端依赖表。 | 工作区前端测试随包。 |
| `pipe_close_other.go` | `frontendapp` | T1 后仅剩调用兼容包装；新调用已走 `internal/hubwire`。 | T3.4 删除兼容面并更新测试。 | `pipe_close_windows_test.go` 最终直接测 hubwire。 |
| `pipe_close_windows.go` | `frontendapp` | 同上。 | T3.4 删除兼容面。 | 同上。 |
| `residency.go` | `supervisorapp` | 进程驻留、拉起与级联收尾。 | 根入口/supervisor。 | `residency_test.go` 随包。 |
| `sessiondapp_compat.go` | `frontendapp` 的临时兼容边界 | T1 为保留旧 `boot.*` 调用点的单向别名；不是 owner。 | 改调用方后删除。 | 由 `test/` 结构门禁确认归零。 |
| `split_driver_ports.go` | `frontendapp` | split 端口完整性与降级上报。 | split 入口。 | split 测试随包。 |
| `split_frontend.go` | `frontendapp` | split 拓扑通用入口。 | 根入口。 | `split_frontend_test.go` 随包。 |
| `split_frontend_gui.go` | `frontendapp` | GUI split 装配。 | GUI split 入口。 | `split_frontend_gui_test.go` 随包。 |
| `split_frontend_tui.go` | `frontendapp` | TUI split 装配。 | TUI split 入口。 | `split_tui_ports_test.go` 随包。 |
| `split_headless.go` | `frontendapp` | headless split 装配。 | headless split 入口。 | `split_headless_test.go` 随包。 |
| `split_tui_dependencies.go` | `frontendapp` | 端口到 TUI 依赖的字段搬运。 | TUI split 入口。 | TUI split 测试随包。 |
| `supervisor_lifecycle.go` | `supervisorapp` | 进程/板/host 生命周期编排适配。 | supervisor 入口。 | supervisor 集成测试留 `test/`。 |
| `supervisor_ports.go` | `supervisorapp` | 编排驱动的窄端口适配。 | supervisor 编排面。 | `test/supervisor_driver_side_test.go`。 |
| `supervisor_transport.go` | `supervisorapp` | 编排动作翻译与执行。 | supervisor 编排面。 | 集成测试留 `test/`。 |
| `tui_dial.go` | `frontendapp` | split 前端唯一拨号点。 | GUI/TUI/headless split。 | 相关 split 测试随包。 |

## 3. 测试文件归属

| 当前测试 | 目标 |
|---|---|
| `busy_restore_journal_test.go`、`hub_debug_test.go`、`hub_endpoint_test.go`、`hub_lru_test.go`、`hub_reindex_test.go`、`hub_tcp_face_test.go`、`hub_test.go` | `hubapp` |
| `frontend_test.go`、`mono_observations_test.go`、`split_frontend_gui_test.go`、`split_frontend_test.go`、`split_headless_test.go`、`split_tui_ports_test.go`、`hubclient_observe_filter_test.go` | `frontendapp` |
| `gui_residency_policy_test.go`、`residency_test.go` | `supervisorapp` 或 frontendapp 的纯策略测试；迁移前按调用链确认 |
| `diagnose_test.go` | `frontendapp` |
| `pipe_close_windows_test.go` | 最终直接迁 `internal/hubwire` |
| `version_surface_test.go` | 仓库级入口门禁；T3 收口后移 `test/` 或保留在最终入口 owner |

## 4. shared 的允许内容

`boot/shared` 只允许跨运行节点复用、但不含业务判据的纯初始化能力：

- health 读数与 version 输出；
- sessiond 角色/kind 词表；
- sessiond 二进制路径探测；
- 跨节点共用的错误哨兵或小型路径工具。

不得放 Store、Application、Backend、Runtime、hub server 或任何状态机。

## 5. 迁移顺序

1. 抽 `boot/shared` 的 health/角色/路径能力；
2. 迁 `hubapp` 并让 `infra/hub` 直接调用；
3. 完成 `sessiondapp` 的直接调用，删除根 `boot` 兼容面；
4. 迁 `frontendapp`，根 `main.go` 只保留入口五步；
5. 迁 `supervisorapp`，最后删除空壳或只保留导航 README。

每一步先跑该批结构门禁和阶段测试，再进入下一步。
