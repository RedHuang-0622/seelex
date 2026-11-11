# infra/gui

## 生态位

`seelex_gui.exe` 的产品组合根：GUI 产物**只关注 GUI**（决议 2026-11-10，
[docs/2026-11-10-gui-slimming/plan.md](../../docs/2026-11-10-gui-slimming/plan.md)）——
不承载 mono/hub/sessiond/TUI/headless 的实现。与 `infra/hub`、`infra/sessiond`
并列的第三个产品入口；通用 `seelex` 入口（仓库根）继续服务全部前端形态。

主要调用方：`scripts/build-dev.sh` 的 gui job（回滚变量
`SEELEX_GUI_BUILD_PACKAGE=.` 切回根包）、`.github/workflows/ci.yml` 的 gui 构建。

## 职责与非职责

职责：五步入口（BindFlags → flag.Parse → pprof 钩子 → 版本/诊断 → ServeGUI）。
装配顺序、进程编排、级联收尾全部复用 `boot/supervisorapp`（`ServeGUI` →
`SplitServe`），本包不复制任何装配知识。

非职责：不装配引擎 owner、不链接 hub/sessiond 实现、不服务 TUI/headless/mono
（显式拒绝并给出能跑的入口）。

## 文件结构

- `main.go`：五步入口；版本与诊断分支复用根入口同一套 helper。
- `main.go` 经 `internal/pprofhook.Start()` 接 pprof 构建钩子（与 hub/sessiond/gui 单实现共用，tag `pprof` 门禁）。

## 数据流与依赖方向

`infra/gui → boot/supervisorapp → frontendapp/entry（gui 标签）→ gui + driver/port
+ contract`。允许：supervisorapp、startup、buildinfo、shared。禁止：monoapp、
hubapp、sessiondapp、tui、headless（门禁
`TestGUIProductEntryHasNoSiblingFrontends`，gui 标签口径）。

## 构建与验证

```text
go build -tags "gui,desktop,production" ./infra/gui
go list -deps -tags "gui,desktop,production" ./infra/gui | grep -cE "seelex/(tui|headless|boot/(hubapp|sessiondapp|monoapp))"   # 必须为 0
./seelex_gui.exe --version   # Version 一行 + proto vN 一行（四产物同 helper）
```

产物构建走 `scripts/build-dev.sh gui`（内部目标 `./infra/gui`）。

## Review 指南

- 本包是否开始出现装配知识（那是 supervisorapp 的职责）。
- 新增依赖是否把被编排进程的实现拖回 GUI 闭包（跑上面的 go list 判据）。

## 文件与函数索引

### main.go

- `func main()` — 入口：run 失败即以非零码退出。
- `func run() error` — run 只做入口该做的事情：解析参数 → pprof 构建钩子 → 版本/诊断查询 → ServeGUI。
