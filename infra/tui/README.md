# infra/tui

## 生态位

TUI 产物的组合根：TUI 产物**只关注 TUI**（决议 2026-11-11，
[docs/2026-11-11-tui-slimming/plan.md](../../docs/2026-11-11-tui-slimming/plan.md)）——
不承载 hub/sessiond/GUI/headless 的实现。与 `infra/gui`、`infra/hub`、
`infra/sessiond` 并列的产品入口。**mono 产物已退役（2026-11-21，用户裁决）**：
原 `infra/mono` 通用 `seelex` 入口删除，发布链的 seelex.exe 也从本组合根
（`-tags tui`）构建——mono 退役后，本产物是默认 seelex 产物
（split 栈：TUI 前端 + hub/sessiond 子进程）。

主要调用方：`scripts/build-dev.sh` 的 launcher（seelex.exe）与 tui（seelex_tui.exe）
两个 job（接线与回滚变量 `SEELEX_TUI_BUILD_PACKAGE`）、
`.github/workflows/ci.yml` 与 `release.yml` 的 tui 构建、Makefile `build` 目标。

## 职责与非职责

职责：五步入口（BindFlags → flag.Parse → pprof 钩子 → 版本/诊断 → 日志出口 →
ServeTUI）。装配顺序、进程编排、级联收尾全部复用 `boot/supervisorapp`
（`ServeTUI` → `SplitServe`），本包不复制任何装配知识；本包持有的装配知识
只有日志出口一处（P2 修复：TUI 在 altscreen 下直写终端必冲帧）。

非职责：不装配引擎 owner（进程内 mono 装配表 `boot/monoapp` 已随 mono 产物
退役删除）、不链接 hub/sessiond 实现、不服务 GUI/headless
（显式拒绝并说明去处；headless 形态随 mono 退役已无对应产物）。

## 文件结构

- `main.go`：五步入口；版本与诊断分支复用根入口同一套 helper。
- `frontend_log.go`：TUI 链路的**日志出口**装配（P2 修复，2026-11-12）：
  ServeTUI 的 Out 落数据根下 `logs/tui-frontend-<YYYYMMDD>.log`（按天滚动，
  与 sessiond-launch-<日>.log 同族命名）；`-store` 缺失或打开失败退
  `io.Discard`，**绝不退回 stderr/stdout**。文件句柄由 `run` 持有（defer 关闭）。
- `main.go` 经 `internal/pprofhook.Start()` 接 pprof 构建钩子（与 hub/sessiond/gui 单实现共用，tag `pprof` 门禁）。

## 数据流与依赖方向

`infra/tui → boot/supervisorapp（ServeTUI）→ SplitServe → frontendapp/entry（tui
标签）→ tui + driver/port + contract`。允许：supervisorapp、startup、buildinfo、
shared。禁止：hubapp、sessiondapp、gui、headless（boot/monoapp 已随 mono 产物
退役删除；门禁 `TestTUIProductEntryHasNoSiblingFrontends`，tui 标签口径）。

日志流（P2 修复后）：`tuiFrontendOut` 产出的日志 Out 随 ServeTUI 一路注入
SplitServe —— 它既是 supervisor 编排面（`SupervisorOptions.Out`）的读数去处、
hub/sessiond 子进程 stdout/stderr 的汇点，也是驱动帧日志
（`tui.DriverOptions.Out`）的落点；同一链路一份文件，终端零直写。版本/诊断
分支仍在 altscreen 之外直写 stdout（读数给人看），不属于日志出口链路。

## 构建与验证

```text
go build -tags tui ./infra/tui
go run ./infra/tui --version   # Version 一行 + proto vN 一行（四产物同 helper）
go test ./infra/tui -count=1   # 日志出口三态判据（frontend_log_test.go）
```

构建脚本接线在 M3b 落地（`SEELEX_TUI_BUILD_PACKAGE` 回滚变量同 GUI 模式）；
mono 退役（2026-11-21）后 `Makefile`、`build-dev.sh`、`build.sh`、`release.yml`
的 seelex.exe 目标也从本包构建（`-tags tui`）。

## Review 指南

- 本包是否开始出现装配知识（那是 supervisorapp 的职责）；日志出口是唯一的
  例外，判据只在 `frontend_log.go` 一处。
- 日志出口是否被改回 stderr/stdout（TUI 跑在 altscreen 下，直写终端必冲帧）；
  打开失败必须降级 `io.Discard`，不许"降级到 stderr"。
- 新增依赖是否把被编排进程的实现拖回 TUI 闭包（跑
  `go list -deps -tags tui ./infra/tui` 对照
  `TestTUIProductEntryHasNoSiblingFrontends` 的违禁清单）。

## 文件与函数索引

### main.go

- `func main()` — 入口：run 失败即以非零码退出。
- `func run() error` — run 只做入口该做的事情：解析参数 → pprof 构建钩子 → 版本/诊断查询 → 日志出口 → ServeTUI。

### frontend_log.go

- `type tuiFrontendLog` — tuiFrontendLog 是 TUI 前端进程的按天滚动追加日志（单写者 = TUI 前端进程自己；logs/ 在用户数据区，本文件只有"追加"这一个动作，没有清理/轮转删除）。
- `func tuiFrontendOut(storePath string, now func() time.Time) (io.Writer, func())` — tuiFrontendOut 是日志出口的唯一装配点：数据根取 store 路径的父目录（与 hub 侧 sessiond-launch 日志的取法同一口径），出口 = 按天滚动的日志文件。
- `func (l *tuiFrontendLog) open() error` — open 打开"今天"那份日志（调用方持装配点；Write 内部会跨天重开）。
- `func (l *tuiFrontendLog) Write(p []byte) (int, error)` — Write 追加一段输出；跨天时先滚到新文件再写。
- `func (l *tuiFrontendLog) close()` — close 关掉当前句柄（幂等）。组合根在进程退出前调用；日常写入不关。
- `func (l *tuiFrontendLog) dayOf() string`
- `func (l *tuiFrontendLog) rollLocked(day string) error` — rollLocked 在 day 变化时关旧开新（调用方必须已持锁）。
