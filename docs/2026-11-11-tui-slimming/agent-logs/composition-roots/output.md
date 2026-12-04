# 工作包 M3a 交付：infra/tui + infra/mono 组合根（纯增量，不删根）

日期：2026-11-11 ｜ 执行器：opencode 单车道一波流 ｜ 领域：infra/ 新增两个组合根
前置：M2 ServeTUI 已冻结验收 ｜ 本波 8 个新文件，未删任何文件，未触碰车道外文件，未 commit/push

## 1. 验证命令输出（交付证据必附）

```
$ gofmt -l infra/ && go vet ./infra/... && go build ./infra/... && go build -tags tui ./infra/tui && go build -tags pprof ./infra/...
（无输出；最后追加 echo 得 ALL_BUILD_OK —— 五段全过）

$ go run ./infra/mono --version
dev
proto v23

$ go run ./infra/tui --version
dev
proto v23

$ go run . --version          （对照旧根入口，同 helper）
dev
proto v23
（三者逐字同构：都是「Version 一行 + proto vN 一行」＝ boot/shared.WriteVersion）

$ go test ./boot/... -count=1
ok   github.com/RedHuang-0622/seelex/boot/frontendapp/entry
ok   github.com/RedHuang-0622/seelex/boot/hubapp
ok   github.com/RedHuang-0622/seelex/boot/monoapp
ok   github.com/RedHuang-0622/seelex/boot/sessiondapp
ok   github.com/RedHuang-0622/seelex/boot/sessiondapp/integration
ok   github.com/RedHuang-0622/seelex/boot/shared
ok   github.com/RedHuang-0622/seelex/boot/supervisorapp
--- FAIL: TestBuildScriptBuildsFourArtifactsFromThreeEntries (0.00s)
    version_surface_test.go:164: scripts/build-dev.sh 里找不到 seelex_gui 从约定入口构建的
    build_stage 行：入口归属一变，--version 的覆盖面就跟着变（TUI/GUI 必须都从根包 `.` 构建）
```

`./boot` 唯一红 = M2 交付日志已声明的**预存红**（脚本接线判据，归 **M3b**；本波红线禁止触碰 scripts/，未动它，红灯与本波无关且未恶化）。

补一条 plan.md 体积验收 #2 的直接证据（M3 判据：`tui` 标签下 infra/tui 闭包无 monoapp/hubapp/sessiondapp/headless/gui）：

```
$ go list -deps -tags tui ./infra/tui | grep -E "seelex/(boot/(monoapp|hubapp|sessiondapp)|headless|gui)"
（无输出；grep exit=1 —— M3 判据绿）
```

逐字 racing 对照（结构证据）：

```
$ diff <(tail -n +3 main.go) <(tail -n +6 infra/mono/main.go)
（无输出 → 从 `package main` 起正文逐字一致，唯一差异是包头注释）
$ diff main_pprof.go infra/mono/main_pprof.go; diff main_pprof_stub.go infra/mono/main_pprof_stub.go
$ diff infra/gui/main_pprof.go infra/tui/main_pprof.go; diff infra/gui/main_pprof_stub.go infra/tui/main_pprof_stub.go
（四个 pprof 对两两相同 → 逐字复制）
$ diff infra/gui/main.go infra/tui/main.go
（全部差异均为注释语义替换：GUI→TUI、决议日期/plan 路径、SEELEX_GUI_BUILD_PACKAGE→SEELEX_TUI_BUILD_PACKAGE(M3b)、
 DefaultFrontend=gui→tui、ServeGUI→ServeTUI；import 集与函数结构逐字镜像）
```

## 2. 新增文件清单（恰好 8 个）+ 未触碰声明

| 新文件 | 来源/方式 |
|---|---|
| infra/tui/main.go | 镜像 infra/gui/main.go：五步入口；ServeGUI→ServeTUI（M2 产物）；注释 DefaultFrontend=gui 语义换 tui；脚本接线注明 M3b |
| infra/tui/main_pprof.go | 逐字复制 infra/gui/main_pprof.go（-tags pprof 钩子） |
| infra/tui/main_pprof_stub.go | 逐字复制 infra/gui/main_pprof_stub.go |
| infra/tui/README.md | 新写：AGENTS §3 十项，镜像 infra/gui/README.md 结构（含文件与函数索引） |
| infra/mono/main.go | 整体承接根 main.go：从 `package main` 起逐字一致（diff 证明见 §3）；只改包头注释（mono 产品组合根生态位 + SEELEX_MONO_BUILD_PACKAGE 回滚说明） |
| infra/mono/main_pprof.go | 逐字复制根 main_pprof.go |
| infra/mono/main_pprof_stub.go | 逐字复制根 main_pprof_stub.go |
| infra/mono/README.md | 新写：AGENTS §3 十项；写明"全形态通用产物：mono 拥有装配表唯一所在 + split-headless；不承载 split-tui/split-gui（指路对应产物）"；登记预期产品语义（mono 产物 split 下 frontend=tui/gui 被 entry 的 headless-only wired 拒绝，M1 落地） |

**未触碰声明**（git status 复核）：根 `main.go`/`main_pprof.go`/`main_pprof_stub.go`（M3b 删）、
boot/、internal/、scripts/、Makefile、.github/workflows/ci.yml、test/、根 README.md、
application/、backend/、contract/、gui/（工作区在波前已有的未提交 M0/M1/M2 改动与杂项全部原样）。零删除、零移动、零 commit/push。

## 3. infra/mono/main.go 与根 main.go 的 diff 说明

应只有包头注释差异，实测确认：

- 根包头注释 = `// Seelex assembles the Seele agent framework with product-level plugins, // skills, session storage, and the terminal UI.`（2 行）；
- infra/mono 头注释（5 行）：mono 产品组合根生态位 + SEELEX_MONO_BUILD_PACKAGE 回滚说明（旧值 `.` 是回滚点，接线在 M3b）。
- 从 `package main` 起正文（import、launchFlags、main、run、拓扑分流注释、SplitServe/monoapp.Run 分支）经 `diff <(tail -n +3 main.go) <(tail -n +6 infra/mono/main.go)` **零差异**——import 与函数身份逐字不变，未顺手优化任何一行。

## 4. 阻塞与未决语义（按 AGENTS §11.8 上报，未停工）

1. **`TestTUIProductEntryHasNoSiblingFrontends`（test/runtime_topology_baseline_test.go:335）在本波后仍红，且结构上不可能靠本波车道转绿**——按"违规驱动"的红灯如实交付，两点归因：
   a) **判据口径无标签**：该测试 `goListDeps(t, tuiProductEntryTarget)` 不带标签求解闭包；无标签下 entry 的 split_headless.go（`!gui && !tui`）生效，headless + application/backend/store 全量进入闭包。plan.md 体积验收 #2 写明 M3 判据是 **tui 标签口径**，实测该口径下 monoapp/hubapp/sessiondapp/headless/gui **全无**（§1 补条绿）。同文件 GUI 镜像门禁 `TestGUIProductEntryHasNoSiblingFrontends` 带 `gui,desktop,production` 标签求解，两者口径不对称，疑似 M0 写测试时的口径遗漏。
   b) **`internal/startup` 携 owner 层依赖**：即便 `-tags tui` 口径，闭包仍含 backend/engine/plugin、backend/engine/skill、backend/limit/overlay、store/root——import 方实测单链：**internal/startup**（flags/BindFlags 包）静态 import 这四者 + backend/engine/skill（经 plugin）。这是入选口依赖（internal/startup 同时被根入口与 infra/tui 两边用），任何组合根都无法避开，属"入口判据 + owner 判据"设计张力（见下一条）。
   - 依据 M0 测试注释"infra/tui 落地后红灯改由闭包违禁驱动"、plan.md"M0 时刻如实红着，随 M1-M4 收敛"——本红属**计划内收敛中**的格，不是本波引入的回归；M3a 车道（只许新增 8 文件、禁止触碰 test/ 与 internal/）无权修。建议归属：a) 口径钦点 tui 标签 → test/ 一行小改（M3b/M4 任一波顺带）；b) internal/startup 的 plugin/overlay/store-root import 需要拆分/rtag 化（涉及依赖倒置重构，超出 M3a/M3b，建议实现时按裁决走，或将不涉及的不变量 1 判据收敛进 M4 的 `TestTUIClosureIsContractOnly` 口径）。
   - **红线自证**：车外信息核实过两次来源（go list 违禁清单 + import 方枚举），非凭印象；未改任何测试迁就结果。
2. `./boot` 的 `TestBuildScriptBuildsFourArtifactsFromThreeEntries` 预存红（M2 日志已声明，脚本接线归 M3b）——本波未触碰，无恶化。
3. infra/tui/README.md 的构建命令与调用方（build-dev.sh/ci.yml/M3b 接线）按工作包登记为"接线在 M3b"；接线落地后该 README 与 build 脚本需同步复核（README 里已写明）。
