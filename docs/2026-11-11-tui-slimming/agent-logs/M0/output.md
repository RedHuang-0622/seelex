# M0 交付报告：TUI 瘦身红测门禁 + 基线账本

日期：2026-11-11 | 工作包：[M0-gates.md](../../workpackages/M0-gates.md)
执行：opencode 单车道一波流 | 生产代码改动：**0**

## 1. 红测证据（期望 FAIL，全部命中）

全部 5 条新门禁红，且每条红都是"断言未来正确形态而当前不满足"：

1. `TestTUIClosureIsContractOnly`（无标签车道）——`kernel/event` 在允许集之外（M4 转绿）：

```text
--- FAIL: TestTUIClosureIsContractOnly (1.31s)
    runtime_topology_baseline_test.go:327: tui 生产闭包含 1 个允许集之外的仓库内部包（分组：kernel ×1）。
        违禁清单：
        github.com/RedHuang-0622/seelex/kernel/event
        目标允许集见 docs/2026-11-11-tui-slimming/plan.md（M4 验收清单）；扩表必须先修订方案并说明理由。
```

2. `TestTUIProductEntryHasNoSiblingFrontends`（无标签车道）——`infra/tui` 不存在（M3 转绿）：

```text
--- FAIL: TestTUIProductEntryHasNoSiblingFrontends (0.12s)
    runtime_topology_baseline_test.go:336: go list -deps github.com/RedHuang-0622/seelex/infra/tui: exit status 1
        cannot find module providing package github.com/RedHuang-0622/seelex/infra/tui: import lookup disabled by -mod=readonly
```

3. `TestSupervisorappHasNoImplementationClosure` 新增 tui 口径（`-tags tui` 车道，见 workpackage 命令）——tui 标签闭包含 `headless`（M1 转绿）：

```text
--- FAIL: TestSupervisorappHasNoImplementationClosure (1.67s)
    runtime_topology_baseline_test.go:206: github.com/RedHuang-0622/seelex/boot/supervisorapp（tui 标签） 闭包携带被编排进程的实现（待清除，
        方案 docs/2026-11-10-gui-slimming/plan.md 与 docs/2026-11-11-tui-slimming/plan.md）：
        github.com/RedHuang-0622/seelex/headless
```

4. `TestFrontendEntryTUIBuildExcludesGUIAndHeadless`（无标签车道）——tui 标签 entry 闭包回流 `headless`（M1 转绿）：

```text
--- FAIL: TestFrontendEntryTUIBuildExcludesGUIAndHeadless
    split_frontend_gate_test.go:234: tui 标签的 frontendapp/entry 闭包回流 gui/headless 实现（M1 待切断，方案 docs/2026-11-11-tui-slimming/plan.md）：
        github.com/RedHuang-0622/seelex/headless
        指引：把 entry 的 TUI 形态文件改 `//go:build tui`、split_headless.go 改 `!gui && !tui`，让 headless 离开 tui 产物闭包
```

（行号 234/275——完整字面摘录同时累存在 `agent-logs/M0.log`。）

5. `TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles`（无标签车道，按文件归属判定）——mono 无标签构建编入三个 TUI 形态文件（M1 转绿）：

```text
--- FAIL: TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles (0.55s)
    split_frontend_gate_test.go:275: 无标签（mono）产物编入了 TUI 形态专属文件 split_frontend_tui.go, tui_loop.go, split_tui_dependencies.go
    （M1 待门控，方案 docs/2026-11-11-tui-slimming/plan.md）。指引：把上述文件改 `//go:build tui`，mono 产物只保留 headless 装配
```

Workpackage 验证命令 1 的运行口径（`-run "TestTUIClosureIsContractOnly|TestTUIProductEntryHasNoSiblingFrontends"`）输出为上述 1/2 条，`FAIL github.com/RedHuang-0622/seelex/test`。

## 2. 既有测试绿灯证据（期望全绿，全绿）

- `go test -tags tui ./test/ -run "TestSupervisorappHasNoImplementationClosure" -count=1`
  的同车道既有面：无标签跑同样的既有门禁全部 PASS（输出节选，`-v`）：

```text
--- PASS: TestRuntimeTopologyBaseline (8.15s)          [infra/hub, infra/sessiond]
--- PASS: TestRuntimeTopologyPredicate (0.00s)        [hub, sessiond, frontend, tuiProduct]
--- PASS: TestSessiondHasNoHubServerDependency (3.12s)
--- PASS: TestHubHasNoFrontendOrEngineDependencies (4.01s)
--- PASS: TestFrontendHasNoOwnerOrEngineDependencies (1.28s)
--- PASS: TestClosureGateIsNotVacuous (0.00s)         [GUI + 新增 TUI 非空证明]
--- PASS: TestSplitGateIsNotVacuous (0.00s)
--- PASS: TestMainRoutesSplitBeforeAssembling (0.00s)
--- PASS: TestFrontendEntryGUIBuildExcludesTUIAndHeadless (0.92s)
--- PASS: TestTestFacadeNotInGUIProduct (0.00s)
ok  github.com/RedHuang-0622/seelex/test  18.392s
```

- `go test ./test/ -run "TestSplitEntryFilesStayOutOfOwnerLayers" -count=1`：

```text
ok  github.com/RedHuang-0622/seelex/test  0.549s
```

- `go vet ./test/`：exit 0（见 §5）；`gofmt -l test/`：无输出（对两个改动文件均已 `gofmt -w`）。
- `-tags tui` 车道本身可编译可执行（§1 第 3 条的运行即在该车道）。

## 3. 改动文件清单（应为 2 改 1 增）

| 文件 | 操作 | 内容 |
|---|---|---|
| `test/runtime_topology_baseline_test.go` | 修改（+123 行净） | `tuiClosureAllowlist` + `tuiProductEntryTarget` + `tuiProductForbiddenRoots` + `tuiProductForbiddenDeps` + `TestTUIClosureIsContractOnly` + `TestTUIProductEntryHasNoSiblingFrontends`；`TestSupervisorappHasNoImplementationClosure` 增加 tui 标签口径（缺 gui/headless）；`TestClosureGateIsNotVacuous` 增加 TUI 非空证明；`TestRuntimeTopologyPredicate` 增加 tuiProduct 合成行；`assertClosureWithinAllowlist` 参数化 plan 文档引用（GUI 调用点同步，语义不变） |
| `test/split_frontend_gate_test.go` | 修改（+77 行） | `frontendEntryTUIForbiddenRoots` + `TestFrontendEntryTUIBuildExcludesGUIAndHeadless`（tui 标签闭包禁 gui/headless）+ `tuiFormAssemblyFiles` + `TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles`（无标签产物按三个 TUI 形态文件的文件归属判定，`parseGoFileList` 解析 `go list -f {{.GoFiles}}`） |
| `docs/2026-11-11-tui-slimming/baseline.md` | 新增 | TUI 侧基线账本（体积/闭包/文件门控现状/M0-M5 预期绿值/偏差记录） |

git diff --stat：`test/runtime_topology_baseline_test.go +130/-7`（其中 7 行为
`assertNoForbiddenDeps`/文档行等既有内容的信息同步）、`test/split_frontend_gate_test.go +77`。

**声明：未触碰车道外文件。** 工作树内存在 其它在途批次的已修改文件
（`application/assembly`、`backend/tool/registry` 删除、`scripts/`、`test/README*.md`、
`test/four_artifact_build_test.go`、`test/icon_resource_test.go`、`contract/dto`、
`infra/gui` 等），本波执行前即已存在、本波未读未改（见 §5）。未执行任何
commit / push / clean / reset。

## 4. baseline.md 的实测数字与命令输出对照

全部数字为当日命令实测（复现命令见 baseline.md 文末；关键对照）：

| 账本数字 | 命令 | 实测输出 |
|---|---|---|
| `seelex_tui.exe` 30,573,568 B（29.16 MiB） | `ls -l dist/bin/seelex_tui.exe` | `-rwxr-xr-x ... 30573568 Nov 11 03:19 dist/bin/seelex_tui.exe`；sha256 前 16 位 `ab5f109c7905e4ec` |
| `./tui` 闭包 8 个内部包 | `go list -deps ./tui \| grep seelex` | contract/{dto,protocol,hub} + driver/{port,boardview} + kernel/event + tui/splash + tui |
| 根 `.` no-tags 183 包 | `go list -deps . \| grep seelex \| wc -l` | 183（分组 application×48 backend×47 internal×27 kernel×20 store×18 …；引擎系 133） |
| entry no-tags 100 包 | `go list -deps ./boot/frontendapp/entry \| ... \| wc -l` | 100（application×47 kernel×19 backend×8 store×7 internal×6 contract×4 driver×3 tui×2 boot×2 middle×1 headless×1） |
| entry 六文件 build tag 表 | `go list -f '{{.GoFiles}}' ./boot/frontendapp/entry` + 逐文件 `head -1` | `[split_frontend.go split_frontend_tui.go split_headless.go split_tui_dependencies.go tui_loop.go]`；三个 TUI 形态文件 = `//go:build !gui`（真红证） |
| supervisorapp tui 标签闭包含 headless | `go list -deps -tags tui ./boot/supervisorapp \| grep -E "seelex/(headless\|gui)"` | `seelex/headless`（+ tui、tui/splash） |
| M0-M5 预期绿值 | 见 baseline.md「M0-M5 预期绿值」表 | allowlist 终态 7 包 / infra/tui 禁区表 8 根 / 体积 ≤12 MiB 标注"目标非门禁" |

偏差：plan.md 基线表 entry no-tags 记 108，实测 **100**（108 是 GUI 侧 2026-11-10 的
gui-tag 口径口径数）——账本以实测为准并已登记偏差记录 §1。

## 5. 阻塞与未决语义

1. **工作树含其它在途批次的未提交改动**（`application/assembly`、`backend/tool/registry`
   删除、`internal/launcher`、`scripts/*`、`test/README*.md`、`test/four_artifact_build_test.go`、
   `test/icon_resource_test.go`、`contract/dto` 等）：本波发现、未触碰、未提交。这些改动在
   本波开始前即存在。风险提示：它们与 M1-M3 交叠面（scripts/build-dev.sh、
   test/four_artifact_build_test.go）重合，M1-M3 开工前需先对账该批次的落点。
2. **`go vet ./test/` 首次运行时曾报 `application/assembly/service_assembler.go:283` 与
   `internal/host/runtime_port.go:18` 的编译错误**（同一批在途改动内的文件）；随后重跑
   `go vet ./test/` exit 0——两次运行之间该批次可能仍在被另一个执行器改动。
   当前证据（本波收尾时）：vet exit 0、gofmt 无输出、测试全可运行。此现象不属本波车道，
   只登记不减红，M1 开工前建议重跑 `go vet ./test/` 收敛确认。
3. 无未决方案语义；所有新门禁的口径均直接落自 workpackage（含"按文件归属判定"的 mono 口径
   与"no-tags 口径"的 tui 闭包门禁），未新增适配层、未改产品语义。

## 复现命令清单（本波执行记录）

```bash
# 红测证据（期望 FAIL，命中）
go test ./test/ -run "TestTUIClosureIsContractOnly|TestTUIProductEntryHasNoSiblingFrontends" -count=1
go test -tags tui ./test/ -run "TestSupervisorappHasNoImplementationClosure" -count=1
go test ./test/ -run "TestFrontendEntryTUIBuildExcludesGUIAndHeadless|TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles" -count=1
# 既有测试（期望全绿，命中）
go test ./test/ -run "TestSplitEntryFilesStayOutOfOwnerLayers" -count=1 && go vet ./test/ && gofmt -l test/
go test ./test/ -run "TestRuntimeTopologyBaseline|TestRuntimeTopologyPredicate|TestClosureGateIsNotVacuous|TestSplitGateIsNotVacuous|TestFrontendEntryGUIBuildExcludesTUIAndHeadless" -count=1
```
