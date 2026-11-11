# infra/mono

## 生态位

`seelex.exe` 的产品组合根：**全形态通用产物**——mono（headless/backend 装配表
唯一所在）+ split-headless。整体承接仓库根 `main.go`（逐字迁移，import 与函数
身份不变，只改包头注释生态位）。它不受 GUI/TUI 瘦身决议 1 约束（决议 1 只约束
GUI/TUI 产物）；不承载 split-tui/split-gui（见 `infra/tui`、`infra/gui`）。

主要调用方：`scripts/build-dev.sh` 的 mono/seelex.exe 目标（接线与回滚变量
`SEELEX_MONO_BUILD_PACKAGE` 在 M3b 落地；旧值 `.` 是回滚点）、
`.github/workflows/ci.yml` 的无标签构建（M3b 同步）。

## 职责与非职责

职责：五步入口 + 完整路由——版本查询（`shared.WriteVersion`）、诊断
（`supervisorapp.Diagnose`）、`ResolveTopology` 拓扑分流（在装配**之前**：
split → `supervisorapp.SplitServe`，mono → `boot/monoapp.Run` + `Serve` +
`Shutdown`）。

非职责：不复制装配知识（装配顺序与逆序关机在 `wiring/bootstrap.Run`）；不承载
split-tui/split-gui。

## 文件结构

- `main.go`：五步入口 + 拓扑分流（与根包 main.go 逐字同源）。
- 本产物不接 pprof 观测面（2026-11-12 用户裁决：现场只看 split；hub/sessiond/tui/gui 经 internal/pprofhook 接入）。

## 数据流与依赖方向

`infra/mono → boot/monoapp（mono 形态）→ wiring/bootstrap.Run + wiring/config/
wiring/registry`；`infra/mono → boot/supervisorapp（split-headless 形态）`。
允许：monoapp、supervisorapp、shared、startup、buildinfo。禁止方向同根包：本包
是全形态通用产物，闭包天然最宽（唯一装配表所在），依赖边界由 `wiring/`
各包 README 守护，不在本包重复展开。

## 预期产品语义

mono 产物的 split 形态下 `-frontend tui` / `-frontend gui` 会被
`frontendapp/entry` 的 headless-only wired 拒绝（2026-11-11 M1 落地的标签矩阵：
mono 产物 split wired 清单 = [headless]）——要跑 split TUI/GUI 请用对应产品产物
（`seelex_tui.exe` / `seelex_gui.exe`）。这是**预期产品语义**，不是缺陷。

## 构建与验证

```text
go build ./infra/mono
go run ./infra/mono --version   # Version 一行 + proto vN 一行（四产物同 helper）
go run ./infra/mono --frontend headless --topology split   # split-headless 路由仍在本产物
```

构建脚本接线在 M3b（`SEELEX_MONO_BUILD_PACKAGE` 回滚变量；接线前本包与根包
main 并存、行为逐字一致）。根包退役属 M3b。

## Review 指南

- 与根包 main.go 的身份一致性：路由语义（拓扑分流在装配前、split → SplitServe、
  mono → monoapp.Run）不得漂移；漂移即"两份实现"缺陷。
- 是否有人把业务判据（装配知识）塞进本入口。

## 文件与函数索引

### main.go

- `func main()` — 入口：run 失败即以非零码退出。
- `func run() error` — run 只做入口该做的事情：解析参数 → 版本查询 → 装配（bootstrap）→ 跑前端 → 关机（不接 pprof，见上）。
