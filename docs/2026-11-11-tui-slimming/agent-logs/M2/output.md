# 工作包 M2 交付：supervisorapp ServeTUI

日期：2026-11-11 ｜ 执行器：opencode 单车道一波流 ｜ 车道：boot/supervisorapp + boot 根两文件（工作包 M2 车道表）
前置：M1 标签矩阵已冻结验收（entry tui 标签集已存在）；M1 上报项 1/2 本波承接。

## 1. 验证命令输出

```text
$ go build ./... && echo BUILD-NOTAGS-OK
BUILD-NOTAGS-OK                     # exit 0

$ go build -tags tui ./... && echo BUILD-TUI-OK
BUILD-TUI-OK                        # exit 0

$ go vet ./boot/... && echo VET-OK
VET-OK                              # exit 0

$ gofmt -l boot/
（无输出；echo GOFMT-CLEAN 兜底确认）GOFMT-CLEAN

$ go test ./boot/supervisorapp/ -count=1 -v -run "TestServeTUI"
--- PASS: TestServeTUIRejectsNilFlags (0.00s)
--- PASS: TestServeTUIRejectsNonTUIFrontend (0.00s)
--- PASS: TestServeTUIRejectsNonSplitTopology (0.00s)
--- PASS: TestServeTUIPlacesFlagsBeforeSplitServe (0.00s)
ok  	github.com/RedHuang-0622/seelex/boot/supervisorapp	0.356s

$ go test ./boot/... -count=1
ok  	boot/frontendapp/entry, boot/hubapp, boot/monoapp, boot/sessiondapp,
    boot/sessiondapp/integration, boot/shared, boot/supervisorapp
FAIL	boot  ← 唯一红：TestBuildScriptBuildsFourArtifactsFromThreeEntries（见下方"车道外预存红"）

$ go test -tags tui ./boot -run TestSplitServe -count=1 -v
--- PASS: TestSplitServeRejectsMonoTopology (0.00s)
--- PASS: TestSplitServeNamesTheFrontendThatIsNotMigrated (0.00s)
--- PASS: TestSplitServeGUIInNonGUIProductSaysTheBinaryLacksGUI (0.00s)
ok  	github.com/RedHuang-0622/seelex/boot	0.420s
（M1 上报项修复判据：tui 标签下 boot 测试集编译通过且 TestSplitServe 全绿，
 含 split_frontend_test.go 对 tui 集拒绝文案的断言）

$ go test -tags tui ./test/ -run "TestSupervisorappHasNoImplementationClosure" -count=1
ok  	github.com/RedHuang-0622/seelex/test	1.125s

$ go test -tags tui ./boot/... -count=1
除上述同一个车道外预存红外全绿（boot/frontendapp/entry、hubapp、monoapp、
sessiondapp、sessiondapp/integration、shared、supervisorapp 均 ok）
```

**车道外预存红（上报，未触碰）**：`go test ./boot` 唯一失败是
`TestBuildScriptBuildsFourArtifactsFromThreeEntries`（boot/version_surface_test.go:164）——
它读 `scripts/build-dev.sh` 断言"seelex_gui 从约定入口（根包 `.`）构建的 build_stage 行"。
`scripts/build-dev.sh` 在本工作区另有 48 行**未提交改动**（`git diff --stat`：
36 insertions/12 deletions，入口归属已挪出根包），属于别的批次/后续 M3 构建切换的在途状态；
本波车道未列 scripts，未触碰，也不是本波带入（改动与本波文件零交集，测试只读 scripts）。
该红在新旧标签口径下同一格（no-tags 与 tui 各跑一遍均同一失败）。

## 2. 新增/修改文件清单 + 未触碰声明

**新增：**
- `boot/supervisorapp/tui.go`：`ServeTUI`，逐字镜像 `gui.go` 的 ServeGUI 结构。
- `boot/supervisorapp/tui_test.go`：校验面四用例（空 flags / 前端非 tui / 拓扑非 split / flags 归位）。

**修改：**
- `boot/supervisorapp/README.md`：职责段补产品入口面口径；文件结构登记 `gui.go`/`tui.go`
  （ServeTUI 定位、调用方 infra/tui（M3 接线）、与 ServeGUI 的对称关系、mono 不经它）；
  核心入口索引补 `ServeGUI`、`ServeTUI`。
- `boot/split_headless_test.go`（M1 上报项 1）：标签 `!gui` → `!gui && !tui`，头注释一行说明
  "headless 真板 rig 只属无标签产物侧（tui 标签下 SplitAttachHeadless 不在闭包里）"。
- `boot/README.md`（M1 上报项 2）：文件结构表登记 `frontendapp_compat_tui.go`（改名 + 标签）
  与 `supervisorapp/tui.go`（ServeTUI）；索引的已退役 `### frontend_tui.go` 节替换为
  `### frontendapp_compat_tui.go`（原 frontendapp_compat_nogui.go 改名换标签、函数身份逐字不变；
  mono 侧 TUI 装配标识符 `tuiDependencies`/`InitTUI`/`startTUI`/`StartTUI` 不许回来，
  `test/tui_mono_legacy_gate_test.go` 钉着）。

**未触碰**（车道表之外零改动）：`boot/supervisorapp` 其余文件（gui.go / split.go /
dependencies.go 等只读参照）、`boot/split_frontend_test.go`、entry、tui/、infra/、根 `main*.go`、
scripts/、test/、根 README.md；工作区其它在途改动（application/、backend/、contract/、
gui/frontend/dist/ 等）分毫未动。未执行 git commit / push / clean / reset。
杂项清理：测试运行在包目录留下过一个空 `.lock` 测试残迹（内容仅一个已退出的 PID），
已确认无进程持有后删除（非用户数据）。

## 3. ServeTUI 与 ServeGUI 的结构对照

`boot/supervisorapp/tui.go` 对 `gui.go:19-45` 逐字镜像，仅三处换成 tui 语义：

| 段 | gui.go | tui.go |
|---|---|---|
| 函数名/空 flags 文案 | `ServeGUI` / "ServeGUI 的启动项" | `ServeTUI` / "ServeTUI 的启动项" |
| 前端缺省与拒绝 | `frontend == "" → "gui"`；非 gui → "本产物只包含 **GUI** 前端（拿到 %q）；%s 请用通用 seelex 入口（-topology=split -frontend %s）" | `frontend == "" → "tui"`；非 tui → "本产物只包含 **TUI** 前端（拿到 %q）；%s 请用通用 seelex 入口（-topology=split -frontend %s）"（D7 句式逐字保留） |
| 拓扑校验 | `shared.ResolveTopology` → 非 split 拒绝 "本产物只服务 split 形态（-topology=%s）：mono 请用通用 seelex 入口" | 同句逐字保留（缺省差异在 `shared.ResolveTopology` 一处：tui 缺省 split——本包不复制该知识） |
| flags 归位 + 拉起 | `flags.FrontendMode/Topology` 归位 → `SplitServe(...)` | 逐字相同 |

零装配复制：未引入任何 entry / hubapp / proc 相关 import，依赖面与 gui.go 完全一致
（context/fmt/io/strings + shared + startup）。mono 产物不经 ServeTUI（mono 走 bootstrap.Run，M3 承接）。

单测护栏说明（`TestServeTUIPlacesFlagsBeforeSplitServe`）：flags 归位断言需要校验通过后
真的走到 SplitServe——用 `SEELEX_HUB_STATE_DIR` 指空临时目录（读不到 endpoint）+
`SEELEX_HUB_BIN` 指不可执行的空文件（exec.Start 当场失败）两条环境护栏，让装配面**快速
失败**，不真起板子、不碰真实 state dir；no-tags 与 tui 两种标签口径下均确定性通过
（no-tags 下 Preflight 先拒、tui 下起板失败，断言均满足）。

## 4. 阻塞与未决语义

1. **车道外预存红**：`boot/version_surface_test.go` 的
   `TestBuildScriptBuildsFourArtifactsFromThreeEntries` 红——断言的是工作区在途的
   `scripts/build-dev.sh` 改动（48 行未提交，非本波带入），归构建切换批次（M3）收口。
   本波验证命令里 `go test ./boot/...` 全绿的判据因此表述为"除该预存格外全绿"。
2. **boot/README.md 索引仍有滞后（未列入 M1 上报项，本波未动）**：`### split_tui_dependencies.go`
   索引节仍指 boot 根（该文件已在 entry 包）、`### frontend_gui.go` / `### frontend.go` /
   `### app.go` 等节指的根包文件也已不在（M1-GUI 后迁 infra/gui）；索引头注释已声明
   "完整分卷索引将在 T3 组合根拆分时由生成器统一重建"，建议随 M3 生成器重建一次收口。
   另 `frontend_gui.go` 节里 `startTUI` 的说明"TUI 使用不带 gui 标签的独立二进制"在新矩阵下
   已过时（应为 tui 标签产物）。
3. 无其它未决语义；未遇到需要用户裁决的设计冲突。
