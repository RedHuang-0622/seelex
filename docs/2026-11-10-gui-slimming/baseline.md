# GUI 瘦身 M0 基线账本

日期：2026-11-10（M0 落地当日实测）
方案：[plan.md](plan.md)（方案 B：契约收口 + 独立 GUI 产品组合根）
结论先行：M0 门禁已落地并按设计红绿分布——4 条结构门禁红（指向唯一违禁面）、
wire golden 绿、变异自证绿、既有门禁不受影响。下表是后续 M1-M5 的对照基线。

## 决议记录（2026-11-10 用户确认）

1. `seelex_gui.exe` 不承载任何其他前端，headless 由通用 `seelex` / 独立产物承担；
   同一原则适用于 TUI 产物——每个前端产物只含自己（plan M1 范围 + TUI 侧后续）。
2. 接受后期把更多前端核心资产外置到 `frontend/`：目标形态就是
   frontends + hub + sessiond 分进程，"单拷 exe 完整运行"不再是硬约束。
3. Bridge 领域拆分（M6）在二进制瘦身稳定后单独开批；瘦身完成后先出方案再实施。

## 二进制账本（dist/bin，2026-11-10）

| 产物 | 字节数 | MiB | SHA256（前 16 位） | 构建源 |
|---|---:|---:|---|---|
| `seelex_gui.exe` | 34,814,464 | 33.20 | `7a8eca543ba9f53e` | 仓库根 `.`（`build-jobs.sh`，tags `gui,desktop,production`） |
| `seelex-sessiond.exe` | 27,915,776 | 26.62 | `1292a0e6a794c7df` | `infra/sessiond` |
| `seelex.exe` | 30,562,304 | 29.14 | —（通用入口基线） | 根 `.` |
| `seelex_tui.exe` | 30,579,712 | 29.16 | — | 根 `.` |
| `seelex-hub.exe` | 7,135,744 | 6.81 | — | `infra/hub` |
| `seelex_gui_split.exe` / `seelex_tui_split.exe` | 2,243,584 | 2.14 | — | launcher 启动项产物（与本方案无关的并行工作） |

体积目标（plan.md）：M4+ 先回历史优化档约 29 MB；contract 收口后再以
"至少再降 20%" 建立新 ratchet。结构门禁优先，字节数只作趋势指标。

## 闭包账本（仓库内部包，`go list -deps`）

| 目标 | 构建标签 | 内部包数 | 关键污染 |
|---|---|---:|---|
| `./gui` | gui,desktop,production | 94 | 允许集之外 86：application ×47、kernel ×19、backend ×8、store ×7、internal ×4（actor/jsonobj/jsonpatch/stablehash）、middle/protocol/model ×1 |
| `./boot/frontendapp/entry` | 同上 | 108 | 含 `gui`(2) + `tui`(2：tui、tui/splash) + `headless` |
| 根 `.`（当前 GUI 产物组合根） | 同上 | 191 | 含 `boot/sessiondapp`、`boot/monoapp`、`boot/hubapp`、`application/hub/server`、`tui`(2)、`headless` |

事实备注：

- `./gui` 的内部闭包当前对构建标签**不敏感**（带不带 gui/desktop/production
  标签均为 94 个内部包）——污染全部经无标签生产文件（`bridge.go`、
  `view_stream.go`、`shutdown.go`、`driver_deps.go`）的 `application` 导入进入。
- `driver/hubclient` **不在** `./gui` 闭包内；`driver/boardview`、`driver/port`
  在且属允许集，无需处理。
- contract 面 4 个包（`contract`、`contract/dto`、`contract/hub`、
  `contract/protocol`）全部已在闭包内且属允许集。
- M4 删除 GUI 生产文件的 `application` 导入后，上述 86 个违禁包随别名链
  （application → middle/protocol/model → contract/protocol；Event 系 →
  kernel/event）整体出闭包，目标允许集恰好 8 个包。

## wire 类型归属（M4 事实依据）

| 类型 | 权威 owner | GUI 现用别名链 |
|---|---|---|
| `Snapshot`/`SessionSnapshot`/`SessionInfo`/`SessionMeta`/`ToolResultPage`/`SubagentDetail`/`TranscriptEvent` | `contract/protocol`（包声明名是 `model`，目录名 protocol） | application → `middle/protocol/model`（纯别名门面）→ contract/protocol |
| `Event`/`EventKind`/`ReplayResult`/事件 kind 常量 | `kernel/event`（hub.go:115/16/198） | application → kernel/event |
| `ToolRecordBoard` | `contract/dto`（contract/protocol 有同身份别名） | 同上 |
| `middle/protocol/model` | 纯兼容别名门面（"authoritative declarations now live in contract/protocol"），不拥有状态 | 被 application 与旧路径消费 |

M4 迁移即"删别名层"，不造新类型；wire golden 钉住字节级 JSON。

## M0 门禁清单与当前状态

| 测试 | 文件 | 状态 | 指向 |
|---|---|---|---|
| `TestGUIClosureIsContractOnly` | `test/runtime_topology_baseline_test.go` | **红** | 86 个违禁包（按顶层分组计数），允许集 8 包 |
| `TestGUIProductEntryHasNoSiblingFrontends` | 同上 | **红** | 根组合根携带 sessiondapp/monoapp/hubapp/hub server/tui×2/headless |
| `TestFrontendEntryGUIBuildExcludesTUIAndHeadless` | `test/split_frontend_gate_test.go` | **红** | entry 闭包含 tui、tui/splash、headless（M1 判据） |
| `TestTestFacadeNotInGUIProduct` | 同上 | **红** | `boot/frontendapp/entry/test_facade.go` 以生产身份 import headless+tui |
| `TestGUIContractWireGolden` | `test/gui_contract_wire_test.go` | 绿 | 5 个 golden：snapshot/session_info/tool_result_page/event/replay_result |
| `TestClosureGateIsNotVacuous` | `test/runtime_topology_baseline_test.go` | 绿 | 变异自证：谓词/允许表/锚点被掏空必先红 |
| 既有拓扑/split 门禁 | 两个既有文件 | 绿 | `goListDeps` 改 variadic tags，原调用点不变 |

门禁设计要点：

- `TestGUIClosureIsContractOnly` 用**允许集**而非禁区表（反向判据更强：新增
  任何包都红）；失败输出按顶层目录分组计数 + 全量清单。
- 闭包为空、闭包不含自身、允许集为空，三者都单独判红，防止门禁静默通过。
- golden 位于仓库根 `testdata/gui_contract_wire/`（`test/` 包 TestMain 以
  仓库根为 cwd，与既有 split 门禁读 `boot/...` 同一口径）。再生：
  `GUI_CONTRACT_WIRE_GOLDEN_UPDATE=1 go test ./test -run TestGUIContractWireGolden`。
- `./infra/gui` 的闭包谓词随 M3 建包时落地（包不存在时不写空转门禁）；
  届时 `guiProductEntryTarget`（现为根 `.`）同步改为 `infra/gui`。

## 复现命令

```text
go list -deps -tags "gui,desktop,production" ./gui | grep "^github.com/RedHuang-0622/seelex" | wc -l
go list -deps -tags "gui,desktop,production" ./boot/frontendapp/entry | grep -E "seelex/(tui|headless)"
go list -deps -tags "gui,desktop,production" . | grep -E "seelex/(boot/(hubapp|sessiondapp|monoapp)|application/hub/server|tui|headless)"
go test ./test -run 'TestGUIClosureIsContractOnly|TestGUIProductEntryHasNoSiblingFrontends|TestFrontendEntryGUIBuildExcludesTUIAndHeadless|TestTestFacadeNotInGUIProduct' -count=1   # 预期红（M1-M4 驱动）
go test ./test -run 'TestGUIContractWireGolden|TestClosureGateIsNotVacuous' -count=1   # 预期绿
go test ./test -run 'TestRuntimeTopologyBaseline|TestSplitEntryFilesStayOutOfOwnerLayers' -count=1   # 既有门禁预期绿
sha256sum dist/bin/seelex_gui.exe dist/bin/seelex-sessiond.exe
```

## 与 plan.md 的偏差记录

1. 方案"当前基线"表写 33.20 MB / 26.62 MB，与本账本一致（34,814,464 B =
   33.20 MiB；27,915,776 B = 26.62 MiB）。
2. 方案 M0 表列的四个初始失败，全部按预期红；另确认 `test_facade.go` 是
   `tui_loop.go`/`split_tui_dependencies.go` 之外第三个（最直接的）回流源。
3. 方案未记录的事实（本账本补充）：`contract/protocol` 包声明名为 `model`；
   `./gui` 闭包不含 `driver/hubclient`；`seelex_gui_split.exe` 是 launcher
   启动项产物（2.14 MiB），不属于本方案改动面。

## 附录：M1-M5 收敛结果（2026-11-11）

| 指标 | M0 基线 | M5 后 | 变化 |
|---|---|---|---|
| `seelex_gui.exe`（-s -w；M5 加 -trimpath） | 34,814,464 B（33.20 MiB） | 15,406,080 B（14.7 MiB） | **-56%** |
| `./gui` 内部闭包（gui 标签） | 94 包（86 违禁） | 8 包（= 允许集） | -86 |
| `./infra/gui` 产品闭包（gui 标签） | —（不存在） | 32 包 | 新组合根 |
| `boot/supervisorapp` 闭包 hubapp/sessiondapp/monoapp | 3 | 0 | M2 |
| gui 标签 entry 闭包 tui/headless | 3 | 0 | M1 |

体积 ratchet（待连续三次稳定构建后收紧）：`seelex_gui.exe` ≤ 15,406,080 B。
口径备注：M5 构建额外带 `-trimpath`（基线无，差 1-3% 量级）；体积只作趋势指标，
结构门禁（`TestGUIClosureIsContractOnly` 等 6 条）是权威。

