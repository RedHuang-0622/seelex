# 工作包 M1 交付：产品标签矩阵落地（entry 三标签互斥）

日期：2026-11-11 ｜ 执行器：opencode 单车道一波流 ｜ 车道：boot/frontendapp/entry + boot 根 compat 面 + 相关测试标签
前置：M0 红测门禁已落盘（工作区既有未提交的 M0 文件未触碰）

## 0. 非显然事实核对

- 三个标签集编译期互斥已用 `go list` 验证（见 §3 的 GoFiles 清单：no-tags=[split_frontend.go split_headless.go]、tui=[split_frontend.go split_frontend_tui.go split_tui_dependencies.go tui_loop.go]、gui=[split_frontend.go split_frontend_gui.go]）。
- 本波翻转的测试文件在 `tui` 标签下**真的编译并运行过**（见 §3），没有重现 M1-GUI 的"纸面断言"。

## 1. 三标签构建 + gofmt/vet

```
$ go build ./... && echo BUILD-NOTAGS-OK
BUILD-NOTAGS-OK                     # exit 0

$ go build -tags tui ./... && echo BUILD-TUI-OK
BUILD-TUI-OK                        # exit 0

$ go build -tags "gui,desktop,production" ./... && echo BUILD-GUI-OK
BUILD-GUI-OK                        # exit 0

$ gofmt -l boot/frontendapp/entry boot/frontendapp_compat_tui.go \
    test/split_frontend_process_test.go test/tui_driver_wire_test.go \
    test/subsession_read_surface_test.go test/tui_mono_legacy_gate_test.go
（无输出 = 本车道文件全部已格式化；仓库级 `gofmt -l .` 的既有噪声全部来自
  .tmp/、vendor/、tmp/、_scratch/（生成物/第三方），与车道无关、未触碰）

$ go vet ./... && echo VET-OK
VET-OK                              # exit 0
```

闭包复查（门禁之外的直接证据）：

```
$ go list -deps -tags "gui,desktop,production" ./boot/frontendapp/entry | grep -E "seelex/(tui|headless)"
（无输出；grep exit=1 —— gui 产物 entry 闭包无 tui/headless）
$ go list -deps -tags tui ./boot/frontendapp/entry | grep -E "seelex/(gui|headless)"
（无输出；grep exit=1 —— tui 产物 entry 闭包无 gui/headless）
```

## 2. M0 两格红测转绿；两格仍红（预期声明）

**基线红（动手前采集，证明红灯是真的）：**

```
$ go test -tags tui ./test/ -run "TestSupervisorappHasNoImplementationClosure|TestFrontendEntryTUIBuildExcludesGUIAndHeadless" -count=1
--- FAIL: TestSupervisorappHasNoImplementationClosure
    runtime_topology_baseline_test.go:206: boot/supervisorapp（tui 标签）闭包携带被编排进程的实现：github.com/RedHuang-0622/seelex/headless
--- FAIL: TestFrontendEntryTUIBuildExcludesGUIAndHeadless
    split_frontend_gate_test.go:234: tui 标签的 frontendapp/entry 闭包回流 gui/headless 实现：github.com/RedHuang-0622/seelex/headless

$ go test ./test/ -run "TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles" -count=1
--- FAIL: TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles
    split_frontend_gate_test.go:275: 无标签（mono）产物编入了 TUI 形态专属文件 split_frontend_tui.go, tui_loop.go, split_tui_dependencies.go
```

**转绿（M0 测试本体零改动）：**

```
$ go test -tags tui ./test/ -run "TestSupervisorappHasNoImplementationClosure" -count=1 -v
--- PASS: TestSupervisorappHasNoImplementationClosure (1.04s)
ok  	github.com/RedHuang-0622/seelex/test	1.553s

$ go test ./test/ -run "TestFrontendEntryTUIBuildExcludesGUIAndHeadless|TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles|TestSplitEntryFilesStayOutOfOwnerLayers" -count=1
ok  	github.com/RedHuang-0622/seelex/test	1.051s
```

no-tags 口径的 supervisorapp 门禁也复核绿（未受波及）：

```
$ go test ./test/ -run "TestSupervisorappHasNoImplementationClosure" -count=1
ok  	github.com/RedHuang-0622/seelex/test	1.561s
```

**仍红属预期（M4/M3 转，本波不许转绿）：**

```
$ go test ./test/ -run "TestTUIClosureIsContractOnly" -count=1
--- FAIL: TestTUIClosureIsContractOnly
    runtime_topology_baseline_test.go:327: tui 生产闭包含 1 个允许集之外的仓库内部包（分组：kernel ×1）……kernel/event（M4 转绿）

$ go test ./test/ -run "TestTUIProductEntryHasNoSiblingFrontends" -count=1
--- FAIL: TestTUIProductEntryHasNoSiblingFrontends
    runtime_topology_baseline_test.go:336: go list -deps github.com/RedHuang-0622/seelex/infra/tui: exit status 1（infra/tui 尚不存在，M3 转绿）
```

既有行为面（未回归）：

```
$ go test ./test/ -run "TestFrontendEntryGUIBuildExcludesTUIAndHeadless|TestMainRoutesSplitBeforeAssembling|TestSplitGateIsNotVacuous" -count=1
ok  	github.com/RedHuang-0622/seelex/test	0.976s

$ go test ./test/ -run "TestSplit|TestTUI|TestHeadless" -count=1
ok/FAIL 中仅 TestTUIClosureIsContractOnly、TestTUIProductEntryHasNoSiblingFrontends 两格红（即上述预期格），其余全绿
```

## 3. 标签翻转生效证明（no-tags SKIP / 不再编入）

no-tags 下被翻转的 TUI 驱动测试已**不编译**进 test 包（不是纸上绿）：

```
$ go test ./test/ -run "TestTUIDriverWire|TestSubsessionReadSurface|TestSplitFrontendProcess|TestSplitFrontendChildProcess|TestSplitFrontendExitKeepsTheSession|TestTUIDriverPortsEndToEnd|TestSubsessionReadSurfaceInDriverForm" -count=1 -v
testing: warning: no tests to run
ok  	github.com/RedHuang-0622/seelex/test	0.456s [no tests to run]

$ go list -f '{{.GoFiles}} {{.TestGoFiles}}' ./boot/frontendapp/entry
no-tags GoFiles=[[split_frontend.go split_headless.go]] TestGoFiles=[[split_headless_test.go]]
$ go list -tags tui -f '{{.GoFiles}} {{.TestGoFiles}}' ./boot/frontendapp/entry
tui    GoFiles=[[split_frontend.go split_frontend_tui.go split_tui_dependencies.go tui_loop.go]] TestGoFiles=[[split_tui_dependencies_test.go]]
$ go list -tags "gui,desktop,production" -f '{{.GoFiles}} {{.TestGoFiles}}' ./boot/frontendapp/entry
gui    GoFiles=[[split_frontend.go split_frontend_gui.go]] TestGoFiles=[[split_frontend_gui_test.go]]
```

新标签下真编译 + 真运行（三个 test/ 翻转文件的代表面）：

```
$ go test -tags tui ./test/ -run "TestSplitFrontendProcess|TestTUIDriverWire|TestSubsessionReadSurface|TestTUIMonoLegacyGate|TestSplitFrontendExitKeepsTheSession|TestTUIDriverPortsEndToEnd" -count=1 -v
=== RUN   TestSplitFrontendExitKeepsTheSession          （真进程链：os.Args[0] 自调用走 SplitAttachTUI）
--- PASS: TestSplitFrontendExitKeepsTheSession (1.65s)
--- SKIP: TestSplitFrontendChildProcess (0.00s)          （子进程侧，独立运行时按设计 skip）
--- SKIP: TestSubsessionReadSurfaceInDriverForm (0.00s)  （按设计需 SEELEX_PROCESS_TEST=1）
--- PASS: TestTUIDriverPortsEndToEnd (4.36s)
--- PASS: TestTUIMonoLegacyGateIsNotVacuous (0.25s)
PASS
ok  	github.com/RedHuang-0622/seelex/test	6.919s

$ go test -tags tui ./test/ -run "TestTUIMonoLegacyIdentifiersAreGone|TestTUIMonoLegacyScanCoversTheCodeFace" -count=1 -v
--- PASS: TestTUIMonoLegacyScanCoversTheCodeFace (0.00s)
--- PASS: TestTUIMonoLegacyIdentifiersAreGone (101.59s)   （必检清单已换成 boot/frontendapp_compat_tui.go，扫描面未变窄）
PASS

$ go test -tags tui ./test/ -run "TestSplitTUIDependenciesDegrade" -count=1
ok  	github.com/RedHuang-0622/seelex/test	0.539s [no tests to run]
（该判据随被测函数住 entry 包；同口径在包内已绿）

$ go test -tags tui ./boot/frontendapp/entry -count=1 -v -run "TestCriticalMissing|TestOptionalMissing|TestAllCriticalEmpty|TestSplitTUIDependencies"
--- PASS: TestCriticalMissingRefusesStartup / TestOptionalMissingDegrades / TestAllCriticalEmptyRefusesStartup / TestSplitTUIDependenciesDegradeWithReasonsInsteadOfNilOwners
ok  	github.com/RedHuang-0622/seelex/boot/frontendapp/entry	2.468s

$ go test -tags tui ./boot/frontendapp/entry -count=1
ok  	github.com/RedHuang-0622/seelex/boot/frontendapp/entry
$ go test ./boot/frontendapp/entry -count=1
ok  	github.com/RedHuang-0622/seelex/boot/frontendapp/entry
```

## 4. 改动文件清单 + 未触碰声明

**TUI 集（`tui` 标签）：**
- `boot/frontendapp/entry/split_frontend_tui.go`：标签 `!gui`→`tui`；新增 `splitWiredFrontends=[]string{"tui"}` + `splitFrontendWired` + 重排 `splitServeFrontend`/`PreflightSplitFrontend`（只放行 tui；headless → 通用 seelex、gui → gui 产物、backend → `splitFrontendNotWired`）；新增 `errSplitHeadlessUnavailable`/`errSplitGUIUnavailable`；`TUIDriverModel`/`SplitAttachTUI`/`attachSplitTUI`/`splitTUIAttachment` 身份逐字不变，只随文件换标签。
- `boot/frontendapp/entry/tui_loop.go`：标签 `!gui`→`tui`；`StartTUI` 身份不变。
- `boot/frontendapp/entry/split_tui_dependencies.go`：标签 `!gui`→`tui`；`splitTUIDriverID`/`splitTUIDependencies` 不变。
- `boot/frontendapp/entry/split_tui_dependencies_test.go`：标签 `!gui`→`tui`；尾部替换为同形状的**本文件 fixture**（`splitTUIDeps*`，并带编译期断言）。原 fixture `splitHeadless*` 住在 `!gui && !tui` 的测试文件里，互斥标签下不可能被 tui 标签集看到——这是测试夹具随标签分文件，不是第二份装配判据（文件内有「为什么像却不并」注释）。

**headless 集（`!gui && !tui` 标签）：**
- `boot/frontendapp/entry/split_headless.go`：标签 `!gui`→`!gui && !tui`；按 gui 文件范式补完整函数集：`splitWiredFrontends=[]string{"headless"}`、`splitFrontendWired`、`splitServeFrontend`（headless 走既有 `SplitAttachHeadless`→`headless.Run`；tui → seelex_tui（tui 标签产物）、gui → gui 产物、backend → `splitFrontendNotWired`）、`PreflightSplitFrontend`（只放行 headless）、`errSplitTUIUnavailable`/`errSplitGUIUnavailable`；`splitHeadlessAttachment`/`SplitAttachHeadless`/`attachSplitHeadless`/`splitHeadlessDependencies` 身份不变。
- `boot/frontendapp/entry/split_headless_test.go`：标签 `!gui`→`!gui && !tui`。

**共享 / compat / 判据面：**
- `boot/frontendapp/entry/README.md`：三标签矩阵（文件↔标签↔产物↔wired）登记 + 产物语义复制说明 + 验证命令更新。
- `boot/frontendapp_compat_nogui.go` → **重命名** `boot/frontendapp_compat_tui.go`：标签 `!gui`→`tui`，头注释更新（mono 产物不再装配 TUI 驱动入口；owner 必检清单同步）；`TUIDriverModel`/`SplitAttachTUI` 函数体逐字不变。
- `test/split_frontend_process_test.go`、`test/tui_driver_wire_test.go`、`test/subsession_read_surface_test.go`：标签 `!gui`→`tui`。
- `test/tui_mono_legacy_gate_test.go`：`legacyTUIMonoScanned` 的 owner 路径 `boot/frontendapp_compat_nogui.go`→`boot/frontendapp_compat_tui.go`（及其头注释同步）；**断言意图逐字保留**（`TestTUIMonoLegacyIdentifiersAreGone` 两条 mono 入口不许回来；约 100s 扫描全绿）。

**未触碰**（git status 复核）：`tui/`、`infra/`、根 `main*.go`、`scripts/`、`Makefile`、`ci.yml`、`contract/`、`application/`、`backend/`、`boot/` 其余包（含 `boot/split_headless_test.go`、`boot/split_frontend_test.go`）、`test/` 其余文件（含 M0 车道的 `test/runtime_topology_baseline_test.go`、`test/split_frontend_gate_test.go`——只跑不改）。未执行 git commit/push/clean/reset。

## 5. 拒绝文案三份（D7：说清缺什么 + 下一步）

**tui 集**（`split_frontend_tui.go`，本产物只装 TUI）：

```
headless →
当前二进制未包含 headless（tui 标签产物只装 TUI）；split 形态的 headless 请用通用 seelex（无标签 mono 产物；M3 起组合根 infra/mono）不带 tui 标签构建的二进制（-topology=split -frontend headless）

gui →
当前二进制未包含 GUI（tui 标签产物只装 TUI）；split 形态的 GUI 请用 -tags "gui,desktop,production" 的 gui 产物（-topology=split -frontend gui）

backend →（复用既有 splitFrontendNotWired：点名形态尚未迁到驱动面 + -topology=mono 可回滚）
```

**headless 集**（`split_headless.go`，无标签产物 split 只装 headless）：

```
tui →
当前二进制未包含 TUI（无标签产物 split 只装 headless）；split 形态的 TUI 请用 seelex_tui（tui 标签产物；M3 起组合根 infra/tui）——-tags tui 构建的二进制（-topology=split -frontend tui）

gui →
当前二进制未包含 GUI（无标签产物 split 只装 headless）；split 形态的 GUI 请用 -tags "gui,desktop,production" 的 gui 产物（-topology=split -frontend gui）

backend →（同上，splitFrontendNotWired）
```

**gui 集不变佐证**：`boot/frontendapp/entry/split_frontend_gui.go` 本波零改动（`git status` 不含它；`TestSplitGUIProductWiresReferenceFrontends` 等既有 gui 标签判据原样编译运行）。其 `errSplitTUIUnavailable` 文案里"请用不带 gui 标签的二进制"一句在新矩阵下已过时（no-tags 二进制同样没有 TUI），按工作包要求 gui 集本波不动，M3/M4 波顺带收口。

行为佐证（boot 侧既有拒绝文案判据在两种新标签口径下转翻全绿）：

```
$ go test ./boot -run TestSplitServe -count=1 -v                （no-tags，headless 集口径）
--- PASS: TestSplitServeRejectsMonoTopology / TestSplitServeNamesTheFrontendThatIsNotMigrated / TestSplitServeGUIInNonGUIProductSaysTheBinaryLacksGUI
$ go test -tags tui ./boot -run TestSplitServe -count=1
FAIL [build failed] boot/split_headless_test.go:114: undefined: frontendentry.SplitAttachHeadless   ← 见 §6-1
```

no-tags 口径已证明 `errSplitGUIUnavailable` 文案满足既有断言（含 "GUI"、"gui"，不含 "尚未迁到驱动面"）；tui 口径被 §6-1 的 lane 外测试编译卡住，同一份文案（`split_frontend_tui.go`）与 no-tags 那份逐语句式相同、断言面（GUI/gui/非"尚未迁到驱动面"）一致，风险低。

## 6. 阻塞与未决语义（按 AGENTS §11.8 上报，未停工）

1. **`go test -tags tui ./boot` 编译不绿（lane 外文件）**：`boot/split_headless_test.go`（`!gui`，真板 rig：`TestSplitHeadlessReachesTheSessiondRow`，走 `entry.SplitAttachHeadless`）在 tui 标签下无对应实现符号。这是标签矩阵的**必然产物**（headless 真板 rig 只应住在无标签产物侧），不属于 M0 验证命令，M1 动不了它（车道未列）。归 M2/M3：与 `boot/split_frontend_test.go` 一起按产物标签分层（headless 真板 rig 归无标签产物侧），届时 `plan.md` 测试策略里 `go test ./boot/...` 需按产物标签拆口径。
2. **boot/README.md 已滞后（但不是本波带入）**：其索引仍含已退役的 `boot/frontend_tui.go`（mono 侧装配）且未登记 `boot/frontendapp_compat_tui.go` 改名；本波不改（lane 外），建议 M2/M3 文档批量同步时一并修正。
3. **`SplitAttachTUI` 输出行里的 ``%s`n``**（`split_frontend_tui.go:101`、原文件既有笔误：PowerShell 风格换行进了 Go 格式串）：按"函数身份逐字不变"红线原样保留，未顺手修；如需修，归后续行为面批次。
4. `TestTUIDriverWire`、`TestSplitTUIDependenciesDegrade`、`TestSplitFrontendProcess` 三个 workpackage 验证 pattern 在任何包里都无同名测试可用 `-run` 直接命中（真名分别为 `TestTUIDriverPortsEndToEnd`（test/）、`TestSplitTUIDependenciesDegradeWithReasonsInsteadOfNilOwners`（entry 包）、`TestSplitFrontendExitKeepsTheSession`+`TestSplitFrontendChildProcess`（test/））。三个真 name 都已在 `-tags tui` 下真编译真运行（§3）；又如：
   ```
   $ go test -tags tui ./test/ -run "TestSplitFrontendProcess|TestTUIDriverWire" -count=1 -v
   testing: warning: no tests to run
   ok  	github.com/RedHuang-0622/seelex/test	0.373s [no tests to run]
   ```
   建议 M1 验收汇总或下一个工作包的验证命令改用这些真名。
