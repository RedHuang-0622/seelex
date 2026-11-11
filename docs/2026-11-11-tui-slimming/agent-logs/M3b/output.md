# 工作包 M3b 交付：构建切换 + 根包退役

日期：2026-11-11 ｜ 执行器：opencode 单车道一波流 ｜ 域：构建脚本/CI/Makefile + 根包退役
顺序遵守工作包红线：**先切脚本并验证，验证通过后才删根 main 三件套；不 commit；只删 3 个根文件。**

## 1. 三标签构建 + 版本面（根退役后）

```text
$ go build ./... && echo OK-NO-TAGS; go build -tags tui ./... && echo OK-TUI; \
  go build -tags "gui,desktop,production" ./... && echo OK-GUI
OK-NO-TAGS
OK-TUI
OK-GUI

$ go run ./infra/mono --version
dev
proto v23
$ go build -tags tui -o /tmp/seelex_tui_check.exe ./infra/tui && /tmp/seelex_tui_check.exe --version
dev
proto v23

$ gofmt -l boot/version_surface_test.go test/runtime_topology_baseline_test.go \
        test/four_artifact_build_test.go test/icon_resource_test.go   #（无输出 = 干净）
$ go vet ./boot/... ./test/    # 干净
```

注：`gofmt -l .` 全仓清单里只有 `tmp/`、`vendor/`、`.tmp/` 既有噪音（本波车道文件零问题）；
`vet ./...` 全仓亦干净。

## 2. 门禁输出

```text
$ go test ./test/ -run "TestTUIProductEntryHasNoSiblingFrontends|TestRuntimeTopologyBaseline" -count=1 -v
=== RUN   TestRuntimeTopologyBaseline/infra/hub
--- PASS: TestRuntimeTopologyBaseline (2.04s)
    --- PASS: TestRuntimeTopologyBaseline/infra/sessiond (1.01s)
    --- PASS: TestRuntimeTopologyBaseline/infra/hub (1.03s)
=== RUN   TestTUIProductEntryHasNoSiblingFrontends
--- PASS: TestTUIProductEntryHasNoSiblingFrontends (1.02s)
ok  github.com/RedHuang-0622/seelex/test

boot 侧（M2 预存红同波转绿）：
--- PASS: TestBuildScriptBuildsFourArtifactsFromThreeEntries
--- PASS: TestVersionSurfaceEntriesShareOnePrinter
--- PASS: TestWriteVersionPrintsVersionAndProtocolVersion
--- PASS: TestProtoVersionHasOneDeclaration
```

TestTUIProductEntryHasNoSiblingFrontends 两处口径按 M3a 上报①修正（(a) 求解闭包带
`-tags tui`，镜像 GUI 版；(b) 禁区表收窄为五亲属 monoapp/hubapp/sessiondapp/headless/gui，
application/backend/store 不在本批禁区——internal/startup 入选口依赖登记 baseline.md
已知偏差 + 后续批指针，未扩门禁）：**转绿**。

```text
$ go test ./test/ -run TestTUIClosureIsContractOnly -count=1
FAIL github.com/RedHuang-0622/seelex/test    # 预期仍红：./tui 闭包含 kernel/event，M4 转
```

## 3. build-dev.sh tui 冒烟 + seelex_tui.exe 实测体积

```text
$ bash scripts/build-dev.sh tui 2>&1 | tail -5
[build-dev] seelex_tui -> dist/bin/seelex_tui.exe
[build-dev] legacy-launcher(seelex_tui) -> 旧路径转发壳
[build-dev] done: seelex_tui -> dist/bin/（旧路径 dist/dev/seelex.exe、
  dist/seelex-gui-dev/seelex-gui.exe 已换成 D18 转发壳）

$ ls -l dist/bin/seelex_tui.exe
-rwxr-xr-x 1 redre 197609 6669312 Nov 11 05:42 dist/bin/seelex_tui.exe
```

体积记账：M0 基线 29.16 MiB（根包全家桶）→ M3b 后 **6,669,312 B ≈ 6.36 MiB**（构建源
`./infra/tui`，`-tags tui`）——plan.md 的 ≤12 MiB 目标（目标非门禁）已达成。闭包 32 内部包
vs 根包产物 183（M0）。已入 baseline.md「M3b 记账」。

产物-组合根终态表（baseline.md 同步）：

| 产物 | 组合根 | 标签 | 回滚变量 |
|---|---|---|---|
| seelex.exe | ./infra/mono | 无 | SEELEX_MONO_BUILD_PACKAGE |
| seelex_tui.exe | ./infra/tui | tui | SEELEX_TUI_BUILD_PACKAGE |
| seelex_gui.exe | ./infra/gui | gui,desktop,production | SEELEX_GUI_BUILD_PACKAGE（GUI 侧先行） |
| seelex-hub.exe / seelex-sessiond.exe | ./infra/hub / ./infra/sessiond | 无 | — |

build-jobs.sh 受影响面实测：`infra/tui/main.go` → job `tui`；`boot/monoapp/app.go` → job
`launcher`（本波给 build-jobs 补的 mono job，见§5-3）。

## 4. 删除文件清单 + 改动文件清单 + 未触碰声明

### 删除（恰好根 3 件套，git 可恢复）

- `main.go`
- `main_pprof.go`
- `main_pprof_stub.go`

`git status --porcelain` 上恰好只有这 3 个 ` D`；仓库根不再有 main 包（三标签 `go build ./...`
绿证明含根在内的全仓无 main 残留依赖）。

### 改动（全在车道内）

| 文件 | 改动 |
|---|---|
| scripts/build-dev.sh | seelex → `${SEELEX_MONO_BUILD_PACKAGE:-./infra/mono}`；seelex_tui → `-tags tui ${SEELEX_TUI_BUILD_PACKAGE:-./infra/tui}`（补 -tags tui + 注释说明标签矩阵差异）；头注释 :6-7 产物语义（mono 通用产物 / tui 标签产物）、:23 产物组表（launcher 组语义）同步 |
| scripts/build-jobs.sh | JOB_PKG `[tui]`/`[gui]` 根 `.` → `./infra/tui`/`./infra/gui`、JOB_TAGS `[tui]` → `tui`；注释表 mono/seelex → ./infra/mono、tui → ./infra/tui+tags；fallback/need_all/unmapped 全集补 launcher |
| .github/workflows/ci.yml | build-parts 矩阵：tui 行 `pkg "."/tags ""` → `./infra/tui`/`"tui"`；无 mono 行故无法"其余改指"——**新增 launcher 行** `{ part: launcher, pkg: "./infra/mono", tags: "" }`；主 test 步骤后补 `-tags tui` 测试命令（决策 5：TestSplitFrontend 随 tui 标签，本地已验证 ok） |
| Makefile | 新增 `SEELEX_MONO_BUILD_PACKAGE ?= ./infra/mono` 变量；build 目标 `go build ... -o "$$out" .` → 指向该变量 |
| boot/version_surface_test.go | versionSurfaceEntries（main.go → infra/tui/main.go、infra/gui/main.go）+ TestBuildScriptBuildsFourArtifactsFromThreeEntries 断言（seelex→infra/mono、seelex_tui→infra/tui 且带 -tags tui、seelex_gui→infra/gui 正则；"三入口"命名保持）+ 文件头注释同语义 |
| test/runtime_topology_baseline_test.go | 仅两处修正：goListDeps 带 `-tags tui`；tuiProductForbiddenRoots 收窄五亲属（含谓词合成行与 TestClosureGateIsNotVacuous 的 TUI 变异自证同步——禁区收窄的必然连锁，变异输入改用 headless+sessiondapp） |
| test/four_artifact_build_test.go | **零编辑**：现有令牌均不引用根包路径，脚本切换后四组令牌断言全绿（前批未提交改动原样保留） |
| test/icon_resource_test.go | **零编辑**：根 `rsrc_windows_amd64.syso` 文件未删（不属三件套），测试仍绿；见 §5-1 上报 |
| README.md（根） | 入口导航：新增「### 3. 产物入口与组合根」三产物表 + "仓库根不再有 main 包"说明；全部根包构建命令改指组合根（go run ./infra/tui·./infra/mono·./infra/gui、computerlive 测试 `./test/`） |
| boot/README.md | M2 上报②收口：`### frontend{,_ports,_gui}.go` 等节所列文件已非 boot 根文件——`split_{driver_ports,headless,tui_dependencies}` 三节索引头改为真实路径 `frontendapp/...`；`frontend_gui.go` 节 startTUI 过时表述改为 "tui 标签产物（infra/tui 组合根）"；生态位调用方与数据流图的根 `main.go` 引用改 infra 组合根 |
| docs/2026-11-11-tui-slimming/baseline.md | M3b 记账：产物-组合根表、infra/tui `-tags tui` 闭包终态 32 包（含 internal/startup 携带 backend/engine/plugin、backend/engine/skill、backend/limit/overlay、store/root 已知偏差）、seelex_tui.exe 6.36 MiB、门禁现状 |

### 未触碰声明

未触碰：`infra/`（M3a 产物保持原样）、`boot/` 生产代码（tui.go/monoapp 等）、`tui/`、
`internal/`、`.githooks/`、`scripts/build-layout.ps1`、`scripts/build-dev-selftest.sh`、
`scripts/make-icon.sh`、`scripts/build.sh`、`.claude/`、根 `rsrc_windows_amd64.syso`、
config 任何文件与 `.seelex/`、dist 用户数据区（仅照常写入 `dist/bin/seelex_tui.exe` 与
`dist/dev/seelex.exe` 转发壳，属 build-dev.sh tui 的正常产物写入）。git commit/push/clean/reset
零执行（见 §6 事故说明）。

## 5. 阻塞与未决语义（上报，不擅改）

1. **图标资源链断点（用户可见回归风险）**：根 `rsrc_windows_amd64.syso` 随根包退役变成死资源
   （无人链接它）；`infra/mono`、`infra/tui` 组合根**没有 syso**，`seelex.exe` / `seelex_tui.exe`
   构建产物将无自定义图标。`scripts/make-icon.sh`（前批未提交改动面，只读）目前只产出根、
   legacy-launcher、startup-launcher 三份。需要：make-icon.sh 为 infra/mono 与 infra/tui 追加
   windres 产物 + 决定根 syso 的删除/迁移归属，`test/icon_resource_test.go` 的根 syso 断言
   同批迁移（本波该测试仍绿，根 syso 文件未动）。属车道外（infra/ 禁触 + make-icon.sh 只读），上报待接线。
2. **车道外两测试红（根退役的直接路径引用失配，最小修正明确但越车道）**：
   - `test/split_frontend_gate_test.go:104-109` `TestMainRoutesSplitBeforeAssembling`：
     `os.ReadFile("main.go")` → 应改 `infra/mono/main.go`；
   - `test/tui_mono_legacy_gate_test.go:247+` `TestTUIMonoLegacyScanCoversTheCodeFace`：
     必检清单 `"main.go"` → 应改 `infra/mono/main.go`。
   按"其它文件只上报不擅改"纪律原样保留红，待授权小批收口。
3. **发布链仍指根包（M3b 未接线，车道外）**：`scripts/build.sh`（release-safety CI job 与
   make release 备用路径）`go build -o "$binpath" .`、`.github/workflows/release.yml` CLI leg
   `-o "stage/${name}/seelex${ext}" .` 都会在根包缺失后失败；建议后续批改指 `./infra/mono`
   （两者均不在车道且 build.sh 属 scripts 其它文件）。
4. **build-dev-selftest.sh 15 红 = 预存失败（与本波无关）**：用 HEAD 版 build-dev.sh 对照
   （临时目录里替换被测脚本）同样 `pass=5 fail=15`，失败模式一致；本波对 build-dev.sh 的改动
   未引入新失败，也不承担修复。
5. ** perl 超范围小动作（需复核）**：为消除 mono 增量盲区，build-jobs.sh 新增 `[launcher]`
   job（./infra/mono，tags 空）、ci.yml 新增 launcher 矩阵行——超出"注释同步"的字面要求，
   但属"受影响面逻辑如引用根包则同步"范畴（否则 root 退役后 seelex.exe 永不增量重建）。
   post-commit 分组表未动（不受影响）。
6. **icon 例外放行说明**：工作包允许 icon_resource_test.go 修改"仅限根包路径引用改
   infra/mono/infra/tui"——因 infra/ 禁触且 make-icon.sh 只读，无可落地的最小改动（目标 syso
   不存在，改过去即红不可修），按红线「遇未决语义停止上报」处理，维持零编辑 + 上报。

## 6. 事故说明（透明上报）

- 过程中一次**误执行 `git stash`**（本意仅查看 selftest 前置）：将前批未提交改动短暂 stash，
  **立即 `git stash pop` 原样恢复**，stash 已落地为空（Dropped）；恢复后重跑 boot 四门禁 +
  test 四护栏用例全部 PASS，`git status` 文件面与前批一致（107 个改动/未跟踪条目）。无数据损失。
- 删除根三件套前已按 MEMORY.md 先行中文预警（3 个 git 跟踪源码文件、无用户数据、git 可恢复）。

## 7. 证据复核清单

- [x] 三标签 `go build ./...` 全绿（根退役后）
- [x] `go run ./infra/mono --version` 与 `-tags tui` 编译产物 `seelex_tui_check.exe --version` 输出逐字一致（dev / proto v23）
- [x] `TestTUIProductEntryHasNoSiblingFrontends` 绿（-tags tui 口径）；`TestRuntimeTopologyBaseline` 绿；boot version_surface 四用例绿
- [x] `TestTUIClosureIsContractOnly` 仍红（kernel/event，M4 转，预期）
- [x] `bash scripts/build-dev.sh tui` 冒烟通过；`dist/bin/seelex_tui.exe` = 6,669,312 B（6.36 MiB 体积记账）
- [x] `go test -tags tui ./test/ -run TestSplitFrontend -count=1` 绿（CI 新步骤的可执行性证明）
- [x] 删除面恰好根 3 件套；不 commit；车道外文件零改动
