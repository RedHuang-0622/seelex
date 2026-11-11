# infra/tui

## 生态位

`seelex_tui.exe` 的产品组合根：TUI 产物**只关注 TUI**（决议 2026-11-11，
[docs/2026-11-11-tui-slimming/plan.md](../../docs/2026-11-11-tui-slimming/plan.md)）——
不承载 mono/hub/sessiond/GUI/headless 的实现。与 `infra/gui`、`infra/hub`、
`infra/sessiond` 并列的产品入口；通用 `seelex` 入口（`infra/mono` 产物）继续
服务全部形态。

主要调用方：`scripts/build-dev.sh` 的 tui job（接线与回滚变量
`SEELEX_TUI_BUILD_PACKAGE` 在本批 M3b 落地；旧值 `.` 是回滚点）、
`.github/workflows/ci.yml` 的 tui 构建（M3b 同步）。

## 职责与非职责

职责：五步入口（BindFlags → flag.Parse → pprof 钩子 → 版本/诊断 → ServeTUI）。
装配顺序、进程编排、级联收尾全部复用 `boot/supervisorapp`（`ServeTUI` →
`SplitServe`），本包不复制任何装配知识。

非职责：不装配引擎 owner（mono 装配在 `boot/monoapp`，只被 `infra/mono`
使用）、不链接 hub/sessiond 实现、不服务 GUI/headless/mono
（显式拒绝并给出能跑的入口）。

## 文件结构

- `main.go`：五步入口；版本与诊断分支复用根入口同一套 helper。
- `main_pprof.go` / `main_pprof_stub.go`：pprof 构建钩子（与根入口同一份实现）。

## 数据流与依赖方向

`infra/tui → boot/supervisorapp（ServeTUI）→ SplitServe → frontendapp/entry（tui
标签）→ tui + driver/port + contract`。允许：supervisorapp、startup、buildinfo、
shared。禁止：monoapp、hubapp、sessiondapp、gui、headless（门禁
`TestTUIProductEntryHasNoSiblingFrontends`，tui 标签口径）。

## 构建与验证

```text
go build -tags tui ./infra/tui
go run ./infra/tui --version   # Version 一行 + proto vN 一行（四产物同 helper）
```

构建脚本接线在 M3b（`SEELEX_TUI_BUILD_PACKAGE` 回滚变量同 GUI 模式；
未接线前本包只能手工构建验证，`build-dev.sh` 仍从根包构建 tui 产物）。

## Review 指南

- 本包是否开始出现装配知识（那是 supervisorapp 的职责）。
- 新增依赖是否把被编排进程的实现拖回 TUI 闭包（跑
  `go list -deps -tags tui ./infra/tui` 对照
  `TestTUIProductEntryHasNoSiblingFrontends` 的违禁清单）。

## 文件与函数索引

### main.go

- `func main()` — 入口：run 失败即以非零码退出。
- `func run() error` — run 只做入口该做的事情：解析参数 → pprof 构建钩子 → 版本/诊断查询 → ServeTUI。
