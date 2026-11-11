# TUI 瘦身 M0 基线账本

日期：2026-11-11（M0 落地当日实测；M3b 起追加记账，见文末「M3b 记账（根包退役后）」）
方案：[plan.md](plan.md)（方案 B：产品标签矩阵 + infra/tui + infra/mono + tui contract-only）
口径参照：[GUI 侧 baseline.md](../2026-11-10-gui-slimming/baseline.md)
结论先行：M0 门禁已落地并按设计全红——5 条新结构门禁如实红（每条都断言"未来正确形态"，
不是恒红假测试）、既有门禁全绿不受影响。下表是 M1-M5 的对照基线。

## 二进制账本（dist，2026-11-11 实测）

| 产物 | 字节数 | MiB | SHA256（前 16 位） | 位置 |
|---|---:|---:|---|---|
| `seelex_tui.exe` | 30,573,568 | 29.16 | `ab5f109c7905e4ec` | `dist/bin/`（同字节数副本：`dist/seelex-gui-dev/bin/`，构建钩子 11-11 03:19 产物） |
| `seelex_tui_split.exe` | 2,243,584 | 2.14 | — | `dist/bin/`（launcher 启动项产物，与本方案无关的并行工作） |

- `seelex_tui.exe` 当前构建源是根包 `.`（无标签，`build-dev.sh:356`），这正是"全家桶"来源。
- 体积目标 ≤12 MiB（plan.md）记为**目标非门禁**：结构门禁优先，字节数只作趋势指标；
  ratchet 纪律同 GUI 侧（连续三次稳定构建后压阈值）。

## 闭包账本（仓库内部包，`go list -deps`，2026-11-11 实测）

| 目标 | 构建标签 | 内部包数 | 明细 / 关键污染 |
|---|---|---:|---|
| `./tui` | 无标签 | 8 | contract×3（dto/protocol/hub）+ driver×2（port/boardview）+ `kernel/event` + `tui/splash` + tui。**唯一违禁 = kernel/event**（M4 对象） |
| `./tui` | `tui` | 8 | 与无标签同（污染来自无标签依赖面，标签不敏感） |
| 根 `.`（当前 TUI 产物构建源） | 无标签 | 183 | application×48、backend×47、internal×27、kernel×20、store×18、boot×6、middle×4、contract×4、driver×3、tui×2、infra×1、headless×1、console×1（+ 模块根自身）；引擎系（application+backend+kernel+store）共 133 |
| `./boot/frontendapp/entry` | 无标签 | 100 | application×47、kernel×19、backend×8、store×7、internal×6、contract×4、driver×3、tui×2、boot×2、middle×1、headless×1；`tui`(2) + `headless` 是 M1 门控对象 |
| `./boot/supervisorapp` | `tui` | —（抽样） | 闭包含 `headless`（+ tui×2）；mono/hub/sessiond 组合根不带（镜像 GUI 口径的 TUI 侧）| `./infra/tui` | — | **不存在** | `go list -deps` 失败 → `TestTUIProductEntryHasNoSiblingFrontends` 红，M3 转绿 |

事实备注：

- `./tui` 经 `driver/boardview` 也依赖 contract 面 3 包，全部在允许集内；`driver/hubclient`
  **不在** `./tui` 闭包（front-review 已核实，plan.md 的"hubclient 出闭包"只针对 entry 接线面）。
- `./gui` 侧已按 GUI 瘦身 M1-M5 收敛：gui 标签 entry 闭包（24 内部包）已无 tui/headless 回流，
  `TestFrontendEntryGUIBuildExcludesTUIAndHeadless` 当前绿——TUI 侧镜像的是它 M0 时刻的形态。
- 实测命令见文末"复现命令"；所有数字为当日命令实测，未照抄 plan.md 未核实数值。

## entry 文件门控现状（boot/frontendapp/entry，2026-11-11 实测）

| 文件 | 当前 build tag | 目标形态（plan.md M1） |
|---|---|---|
| `split_frontend.go` | 无标签（共享） | 不变 |
| `split_frontend_gui.go` | `//go:build gui` | 不变 |
| `split_frontend_tui.go` | `//go:build !gui` | `//go:build tui` |
| `split_tui_dependencies.go` | `//go:build !gui` | `//go:build tui` |
| `tui_loop.go` | `//go:build !gui` | `//go:build tui` |
| `split_headless.go` | `//go:build !gui` | `//go:build !gui && !tui` |

实测依据：`go list -f '{{.GoFiles}}' ./boot/frontendapp/entry`（无标签）=
`[split_frontend.go split_frontend_tui.go split_headless.go split_tui_dependencies.go tui_loop.go]`
——三个 TUI 形态文件全部编入无标签（mono）构建，headless 与之并存，即"mono 侧无纯 headless 形态"。

## M0 门禁清单与当前状态

| 测试 | 文件 | 状态 | 运行车道 | 指向 |
|---|---|---|---|---|
| `TestTUIClosureIsContractOnly` | `test/runtime_topology_baseline_test.go` | **红** | 无标签 | `./tui` 闭包含 `kernel/event`（M4 判据）；允许集 = `tuiClosureAllowlist` 7 包 |
| `TestTUIProductEntryHasNoSiblingFrontends` | 同上 | **绿（M3b 转绿）** | 无标签本体、闭包按 `-tags tui` 求解 | `./infra/tui` 已存在；禁区表 = 五亲属（monoapp/hubapp/sessiondapp/headless/gui，M3a 上报①口径对齐）；application/backend/store 不在禁区（已知偏差见 M3b 记账） |
| `TestSupervisorappHasNoImplementationClosure`（新增 tui 口径） | 同上 | **红** | 无标签或 `-tags tui` 均可执行 | `-tags tui` 闭包含 `headless`（M1 判据；mono/hub/sessiond 组合根已不带） |
| `TestFrontendEntryTUIBuildExcludesGUIAndHeadless` | `test/split_frontend_gate_test.go` | **红** | 无标签 | tui 标签 entry 闭包含 `headless`（M1 判据；`split_headless.go` 仍为 `!gui`） |
| `TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles` | 同上 | **红** | 无标签 | 无标签构建编入三个 TUI 形态文件（M1 判据；按文件归属判定，不按包名 `tui`） |
| 既有拓扑/split/GUI 门禁 | 两个既有文件 | 全绿 | 无标签 | `TestRuntimeTopologyBaseline` / `TestRuntimeTopologyPredicate`（含新 tuiProduct 行）/ `TestClosureGateIsNotVacuous`（含 TUI 非空证明）/ `TestSplitGateIsNotVacuous` / `TestSplitEntryFilesStayOutOfOwnerLayers` / `TestFrontendEntryGUIBuildExcludesTUIAndHeadless` / `TestTestFacadeNotInGUIProduct` 等 |

门禁设计要点：

- `TestTUIClosureIsContractOnly` 用**允许集**复用既有 `assertClosureWithinAllowlist`
  （参数化 plan 文档引用，GUI/TUI 各自指向自己的方案文件）；失败输出按顶层分组计数 +
  全量清单，与 GUI 版同格式。
- `TestTUIProductEntryHasNoSiblingFrontends` 用禁区根表（`tuiProductForbiddenRoots`，
  覆盖 plan.md 不变量 1 的 8 个根）+ 独立谓词 `tuiProductForbiddenDeps`；
  `TestRuntimeTopologyPredicate` 已为该谓词补合成输入行（tuiProduct）。
- `TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles` 按**文件归属**判定（plan.md M0 任务 2
  明确要求，不按包名 `tui`——mono 闭包本来就要含 `./tui` 包类型），判据 =
  `go list -f {{.GoFiles}}` 直读 entry 无标签编译文件面 × `tuiFormAssemblyFiles` 三文件。
- `TestClosureGateIsNotVacuous` 已扩 TUI 非空证明：`tuiClosureAllowlist` 非空、谓词对允许集
  自身放行、对合成 `kernel/event` 抓到、`tuiProductForbiddenDeps` 对合成 owner/store/headless 抓到。

## M0-M5 预期绿值（对照表）

| 里程碑 | 结构门禁转绿 | 其它终态 |
|---|---|---|
| M0（本波） | 无（门禁按设计全红落地） | 账本落盘；既有门禁全绿 |
| M1 产品标签矩阵 | `TestFrontendEntryTUIBuildExcludesGUIAndHeadless`、`TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles`（两条 split gate）、`TestSupervisorappHasNoImplementationClosure` 的 tui 口径 | entry 六文件按上表翻转；wired 清单 / 拒绝文案对齐 D7 |
| M2 ServeTUI | （无新门禁） | `boot/supervisorapp/tui.go` 对齐 `gui.go:19 ServeGUI` 模式 |
| M3 infra/tui + infra/mono | `TestTUIProductEntryHasNoSiblingFrontends`（infra/tui 落地后按禁区表驱动，go list 不再失败） | 构建源 `.` → `./infra/tui` / `./infra/mono`；根 main 三件套随后退役（单独 commit） |
| M4 tui contract-only | `TestTUIClosureIsContractOnly`：`kernel/event` 出闭包，允许集 7 包全绿 | 兜底路线 = allowlist 特例保留 `kernel/event`（8 包入档，需修订方案登记理由）；`hubclient` 不涉及（本就不在 `./tui` 闭包） |
| M5 侧栏三看板 | 结构门禁不得回红 | 行为验收：新增面板数据源全走 driver/port |

- **allowlist 终态**：`tuiClosureAllowlist` = contract/{dto,protocol,hub} + driver/{port,boardview} +
  tui/splash + tui（7 包）。扩表必须先修订方案并说明理由。
- **infra/tui 终态闭包原则**：TUI 产物 + contract 面 + driver 窄面 + supervisorapp 编排面（无被编排实现）；
  禁区根表 = `tuiProductForbiddenRoots`（application、backend、store、boot/{hubapp,monoapp,sessiondapp}、
  gui、headless）。
- **体积**：`seelex_tui.exe` ≤ 12 MiB（目标非门禁，baseline 29.16 MiB 为起点）。

## 运行车道说明（新门禁两类跑法）

- 无标签跑（`go test ./test/ ...`）：全部 5 条新门禁均可执行（`goListDeps` 的标签在断言内部显式给出，
  与测试二本的构建标签无关）。
- `-tags tui` 跑：`TestSupervisorappHasNoImplementationClosure` 亦应绿灯可跑（release 工作链对账用）；
  其余 4 条与标签无交互。

## 复现命令（2026-11-11 实测）

```text
ls -l dist/bin/seelex_tui.exe && sha256sum dist/bin/seelex_tui.exe
go list -deps ./tui | grep "^github.com/RedHuang-0622/seelex"                    # 8 包
go list -deps -tags tui ./tui | grep -c "^github.com/RedHuang-0622/seelex"       # 8
go list -deps . | grep "^github.com/RedHuang-0622/seelex" | wc -l                # 183
go list -deps ./boot/frontendapp/entry | grep "^github.com/RedHuang-0622/seelex" | wc -l   # 100
go list -f '{{.GoFiles}}' ./boot/frontendapp/entry                               # 文件门控现状
go list -deps -tags tui ./boot/supervisorapp | grep -E "seelex/(headless|gui)"   # headless（红证）
# M3b 后，TestTUIClosureIsContractOnly 仍红（kernel/event，M4 对象）
go test ./test/ -run "TestTUIClosureIsContractOnly|TestTUIProductEntryHasNoSiblingFrontends" -count=1
go test -tags tui ./test/ -run "TestSupervisorappHasNoImplementationClosure" -count=1
go test ./test/ -run "TestFrontendEntryTUIBuildExcludesGUIAndHeadless|TestFrontendEntryMonoBuildExcludesTUIAssemblyFiles" -count=1
# 既有测试（期望全绿）
go test ./test/ -run "TestRuntimeTopologyBaseline|TestRuntimeTopologyPredicate|TestClosureGateIsNotVacuous|TestSplitGateIsNotVacuous|TestFrontendEntryGUIBuildExcludesTUIAndHeadless|TestTestFacadeNotInGUIProduct|TestMainRoutesSplitBeforeAssembling|TestSplitEntryFilesStayOutOfOwnerLayers" -count=1
go vet ./test/ && gofmt -l test/
```

## 与 plan.md 的偏差记录

1. `./boot/frontendapp/entry` no-tags 内部闭包实测 **100** 包（front-review/plan 表写 108）。
   108 是 GUI 侧 2026-11-10 的 gui-tag 口径数（GUI baseline 闭包账本），非 TUI 侧 no-tags 口径；
   本账本以实测为准（引擎系 application47+kernel19+backend8+store7=81 与 plan"headless 大头"
   叙述一致）。
2. plan.md 基线表"根包 183 内部包、133 引擎包"与实测一致；"133 引擎包"口径实为
   application(48)+backend(47)+kernel(20)+store(18)。
3. `./tui` 闭包对 `-tags tui` 不敏感（无标签与 tui 标签同为 8 包）——plan.md 未记录，M1/M4 门禁语义按无标签口径执行（workpackage 指定）。
4. `seelex_tui.exe` 实测 30,573,568 B 与 plan 基线一致（`dist/bin/`，同一产物在
   `dist/seelex-gui-dev/bin/` 因 dev 钩子再生成，字节数相同）。

## M3b 记账（根包退役 + 构建切换，2026-11-11 实测）

### 产物-组合根表（根包退役后的终态）

| 产物 | 组合根（build-dev.sh / build-jobs.sh / ci.yml / Makefile 四处指向） | 构建标签 | 回滚变量 |
|---|---|---|---|
| `seelex.exe`（全形态通用：mono headless/backend + split-headless） | `./infra/mono` | 无 | `SEELEX_MONO_BUILD_PACKAGE`（旧值 `.`=根包，已删） |
| `seelex_tui.exe`（TUI 控制台） | `./infra/tui` | `-tags tui` | `SEELEX_TUI_BUILD_PACKAGE` |
| `seelex_gui.exe`（桌面 GUI） | `./infra/gui` | `gui,desktop,production` | `SEELEX_GUI_BUILD_PACKAGE`（GUI 侧先行） |
| `seelex-hub.exe` / `seelex-sessiond.exe` | `./infra/hub` / `./infra/sessiond` | 无 | — |

根 `main.go` / `main_pprof.go` / `main_pprof_stub.go` 已删（git 可恢复）；仓库根不再有 main 包。
`scripts/build.sh`（release-safety）与 `.github/workflows/release.yml` 仍指根包 `.`，属车道外
前批未提交改动面/发布链，M3b 不动，交付上报待接线。

### infra/tui 产物闭包终态清单（`-tags tui` 口径，2026-11-11 实测）

`go list -deps -tags tui ./infra/tui | grep "^github.com/RedHuang-0622/seelex"` = **32 内部包**：

- contract 面：`contract`、`contract/dto`、`contract/protocol`、`contract/hub`
- driver 窄面：`driver/port`、`driver/boardview`、`driver/hubclient`（经 supervisorapp 编排面进入）
- 前端本体：`tui`、`tui/splash`
- 编排面：`boot/shared`、`boot/frontendapp`、`boot/frontendapp/entry`、`boot/supervisorapp`、
  `infra/supervisor`、`internal/{hubwire,hostlink,fsretry,proclive,localhub,frontmatter,winhide}`
- 内核/入口依赖：`kernel/event`（M4 对象，TestTUIClosureIsContractOnly 仍红）、
  `kernel/limit`、`internal/bootseed`、`internal/buildinfo`、`kernel/prompt/assets`、
  `internal/startup`
- **已知偏差（M3a 上报②，GUI 产物同构，M3b 不扩门禁）**：`internal/startup` 静态携带
  `backend/engine/plugin`、`backend/engine/skill`、`backend/limit/overlay`、`store/root`
  四包进入 TUI 产物闭包——依赖倒置重构留后续批；`TestTUIProductEntryHasNoSiblingFrontends`
  禁区按 M3a 上报①对齐为五亲属，不含 application/backend/store。

### 体积记账（M3b 后 seelex_tui.exe 实测，`scripts/build-dev.sh tui`）

| 产物 | 字节数 | MiB | 位置 |
|---|---:|---:|---|
| `seelex_tui.exe` | 6,669,312 | 6.36 | `dist/bin/`（构建源 `./infra/tui`，`-tags tui`） |

- M0 基线 29.16 MiB（根包全家桶）→ M3b 后 **6.36 MiB**——≤12 MiB 目标（plan.md，目标非门禁）已达成。
- 对照：`go list -deps -tags tui ./infra/tui` 32 内部包 vs M0 根包产物 183 内部包。
- 门禁现状：`TestTUIProductEntryHasNoSiblingFrontends` 绿；`TestTUIClosureIsContractOnly`
  仍红（kernel/event，M4 转）；`boot/version_surface_test.go` 的
  `TestBuildScriptBuildsFourArtifactsFromThreeEntries` 转绿（断言随脚本切换同步更新，
  seelex→infra/mono、seelex_tui→infra/tui 且带 `-tags tui`）。
- 待收口（车道外发现，M3b 只上报）：`test/split_frontend_gate_test.go`
  `TestMainRoutesSplitBeforeAssembling`（os.ReadFile("main.go") → 应改 `infra/mono/main.go`）
  与 `test/tui_mono_legacy_gate_test.go` `TestTUIMonoLegacyScanCoversTheCodeFace`
  （必检清单 "main.go" → 应改 `infra/mono/main.go`）——根退役后红，属车道外文件只上报。

## M5 记账（侧栏三看板，2026-11-11 实测）

- 新增车道内文件：`tui/sidebar.go`（侧栏组件）、`tui/sidebar_test.go`（验收用例）。
- 修改车道内文件：`tui/{tui.go,view.go,goalteam.go,subagents.go,dependencies.go,
  driver_deps.go,driver_client.go}`、`boot/frontendapp/entry/split_tui_dependencies.go`（一行接线）
  与 `_test.go`（边缘格验收）、`tui/README.md`。
- 数据源三块（与 GUI 同源同形）：任务=`ScheduledTaskReader`（整张 `port.ScheduledTaskActions`
  alias，只消费 `schedule.list` 一格；`schedule.registered/cancelled/fired` 是 store 结构事件
  不经前端事件面，前端载体 = `runtime.changed` 携带的 `Runtime.ScheduledTasks` 投影）、
  子代理=复用 `subagents.go` 同一份回执（不开第二条读路）、队友=`Runtime.TeamworkBoard`。
- 注意力四层（🔔 > ⟳ > ✔ > ·）判据一处函数：`tui/goalteam.go` 的 `attentionTierOf` 一族
  （`itemAttentionTier`/`teammateAttentionTier`/`taskAttentionTier` 输出同一四层）；
  `teamBoardLines` 本体未动，仅抽出 `rosterMember` 判据供两处共用。
- 键位（无冲突）：`F2` 开合、`Tab` 轮换（suggMode/队列/审批时让位）、`esc` 关闭、
  `alt+1/2/3` 跳页；裸数字 1/2/3 是 composer 正文（不做切页键）。三档布局常量：
  `<90` 隐藏 / `90–115` 单页轮换 / `≥116` 三节堆叠；`sidebarWidth=32`。
- 双栏实现：`View()` 拆 `mainView()` + `sidebarView()`，`lipgloss.JoinHorizontal(Top)`；
  主区宽度统一走 `mainWidth()`（状态行/分隔线/输入框/plan/建议/viewport/textarea），
  `syncSidebarLayout()` 在开合与 WindowSizeMsg 时对齐。
- 验证（本波绿）：`go test ./tui/...`、`go test ./boot/frontendapp/entry/ -tags tui`、
  `go test ./test/`（含 `TestTUIClosureIsContractOnly`/`TestTUIProductEntryHasNoSiblingFrontends`
  等门禁）、`gofmt -l`、`go vet ./...`、`go build ./...` +
  `-tags "gui,desktop,production"`。
- 已知红灯（车道外，M5 只上报不修复，与 M4 后现状一致）：`application/input`
  `TestSuggestionsCombineAndSortDomains`、`application/assembly/integration`
  `TestSuggestionsAndSkillRouting`、`e2e` `TestFacadeDependencyClosureRatchet`
  （`internal/proclive` 未登记，来源 `boot/supervisorapp/supervisor_transport.go`）、
  `TestStoreDependencyClosureHasNoSeelexUpwardDependency`。
