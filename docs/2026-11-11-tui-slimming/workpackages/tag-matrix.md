# 工作包 M1：产品标签矩阵落地（entry 三标签互斥）

批次: docs/2026-11-11-tui-slimming/（方案 plan.md M1 节；变更范围 front-review.md M1 节）
前置: M0 红测门禁已落盘并冻结验收
执行器: opencode 单车道一波流 | token 预算 ~200k | 领域: boot/frontendapp/entry + boot 根 compat 面 + 相关测试标签

## 目标

entry 五个文件按「三标签三产物」矩阵改门控，每个标签集提供**完整函数集**（范本 = `boot/frontendapp/entry/split_frontend_gui.go`：wired 清单 + splitFrontendWired + splitServeFrontend + PreflightSplitFrontend + attach/deps + D7 拒绝文案）。M0 的两格红测（supervisorapp tui 口径、entry 三标签互斥）转绿；`TestTUIClosureIsContractOnly`（M4 转）与 `TestTUIProductEntryHasNoSiblingFrontends`（M3 转）保持红属预期。

## 标签矩阵（权威）

| 文件 | 现标签 | 目标标签 | wired |
|---|---|---|---|
| split_frontend_gui.go（含测试） | gui | 不变 | [gui] |
| split_frontend_tui.go | !gui | **tui** | [tui] |
| tui_loop.go | !gui | **tui** | — |
| split_tui_dependencies.go（含测试） | !gui | **tui** | — |
| split_headless.go（含测试） | !gui | **!gui && !tui** | [headless] |
| split_frontend.go（共享） | 无 | 不变 | — |

## 文件车道（独占，只许改这些）

| 文件 | 操作 |
|---|---|
| boot/frontendapp/entry/split_frontend_tui.go | 修改（标签 + tui 完整函数集） |
| boot/frontendapp/entry/tui_loop.go | 修改（标签） |
| boot/frontendapp/entry/split_tui_dependencies.go + _test.go | 修改（标签） |
| boot/frontendapp/entry/split_headless.go + _test.go | 修改（标签 + headless 完整函数集） |
| boot/frontendapp/entry/README.md | 修改（三标签矩阵登记） |
| boot/frontendapp_compat_nogui.go | 重命名 → boot/frontendapp_compat_tui.go + 标签 !gui → tui + 头注释更新 |
| test/split_frontend_process_test.go | 修改（标签 !gui → tui） |
| test/tui_driver_wire_test.go | 修改（标签 !gui → tui） |
| test/subsession_read_surface_test.go | 修改（标签 !gui → tui） |
| test/tui_mono_legacy_gate_test.go | 修改（owner 文件清单同步新矩阵；**意图不变**：TUI 的两条 mono 入口不许回来） |

## 禁止触碰

- tui/、infra/、根 main*.go、scripts/、Makefile、ci.yml、contract/、application/、backend/
- 其它 test/ 文件；test/runtime_topology_baseline_test.go 与 test/split_frontend_gate_test.go（M0 车道，其红测转绿是本波验收，不许改测试迁就实现）
- git commit / push / clean / reset 一律禁止

## 结构要求

1. **每标签完整函数集**（镜像 gui 文件 :41-190 的结构）：
   - `tui` 集：`splitWiredFrontends = []string{"tui"}`、`splitFrontendWired`、`splitServeFrontend`（tui 分支走既有 SplitAttachTUI→StartTUI；headless 拒绝并指路通用 seelex（infra/mono 产物）；gui 拒绝并指路 gui 产物）、`PreflightSplitFrontend`（只放行 tui）。
   - `!gui && !tui` 集：`splitWiredFrontends = []string{"headless"}`、`splitFrontendWired`、`splitServeFrontend`（headless 分支走既有 SplitAttachHeadless→headless.Run；tui 拒绝并指路 seelex_tui（infra/tui 产物）；gui 拒绝并指路 gui 产物）、`PreflightSplitFrontend`（只放行 headless）。
2. **拒绝文案对齐 D7**（"说清缺什么 + 下一步"），参照 split_frontend_gui.go :107-131 的 errSplitTUIUnavailable/errSplitHeadlessUnavailable 既有句式；本产物缺什么、用什么命令/产物补。
3. **同身份迁移**：TUIDriverModel / SplitAttachTUI / attachSplitTUI / StartTUI / splitTUIDriverID 等函数与常量身份逐字不变，只随文件换标签；不新增第二份装配。
4. **「为什么像却不并」登记**：三个标签集的 splitServeFrontend/PreflightSplitFrontend 结构相似是**标签互斥的产物语义**（决议 1：每产物只含自己的前端），在两份新文件的头部注释写明这一点，防后人误并。
5. compat 面重命名后，`tui_mono_legacy_gate_test.go` 的 owner 清单同步（boot/frontendapp_compat_nogui.go → 新名），该测试的**断言意图逐字保留**。
6. `boot/frontendapp/entry/README.md` 登记三标签矩阵（文件 ↔ 标签 ↔ 产物 ↔ wired），标注"根包退役后 mono 产物见 infra/mono（规划，M3）"。

## 非显然事实（前人踩坑，直接用）

- 三个标签集在编译期互斥（`-tags tui` 时 `!gui && !tui` 文件不编译；no-tags 时 `tui` 文件不编译；gui 标签时两者皆不编译），跨集同名函数安全。
- `test/` 包 TestMain 以仓库根为 cwd。
- tui_mono_legacy_gate_test.go 无标签（恒编译），它按**文件路径字符串**断言 owner——改文件名必须同步它。
- GUI 侧先例：M1-GUI 曾发现"测试随标签走从未编译过"的纸面断言（boot/split_frontend_gui_test.go）——本波翻转标签后，被翻转的三个测试文件**必须真的在新标签下编译运行过**（验证命令里带 -tags tui）。

## 验证命令（交付证据必附）

```bash
# 三标签构建全绿
go build ./... && go build -tags tui ./... && go build -tags "gui,desktop,production" ./...
gofmt -l . && go vet ./...

# M0 门禁转绿（不许改 M0 测试本身）
go test -tags tui ./test/ -run "TestSupervisorappHasNoImplementationClosure" -count=1
go test ./test/ -run "TestSplitEntryFilesStayOutOfOwnerLayers" -count=1   # + M0 新增的 entry 互斥测试（按其真名跑）

# 既有行为面
go test ./test/ -run "TestFrontendEntryGUIBuildExcludesTUIAndHeadless|TestMainRoutesSplitBeforeAssembling|TestSplitGateIsNotVacuous" -count=1
go test -tags tui ./test/ -run "TestSplitTUIDependenciesDegrade|TestSplitFrontendProcess|TestTUIDriverWire|TestSubsessionReadSurface|TestTUIMonoLegacyGate" -count=1
go test ./test/ -run "TestTUIDriverWire|TestSubsessionReadSurface|TestSplitFrontendProcess" -count=1   # no-tags 下应 SKIP（被翻转成 tui 标签），证明标签翻转生效
```

```bash
# 仍红属预期（M4/M3 转，不得在本波转绿）
go test ./test/ -run "TestTUIClosureIsContractOnly|TestTUIProductEntryHasNoSiblingFrontends" -count=1
```

## 交付格式（写回 docs/2026-11-11-tui-slimming/agent-logs/tag-matrix/output.md）

1. 三标签构建 + gofmt/vet 输出
2. M0 两格红测转绿的输出；两格仍红的输出（预期声明）
3. 翻转测试在 no-tags 下 SKIP 的证据（标签翻转生效证明）
4. 改动文件清单 + 未触碰声明
5. 拒绝文案三份（tui 集 / headless 集 / gui 集不变佐证）
6. 阻塞与未决语义（如有，按 AGENTS §11.8 停标上报）

## 红线

- 不 commit、不碰车道外文件、不改 M0 测试迁就实现
- 函数身份同迁移，不许复制出第二份装配判据（wired 清单按标签各自定义是 gui 文件先例，允许）
- 遇未决语义停止上报
