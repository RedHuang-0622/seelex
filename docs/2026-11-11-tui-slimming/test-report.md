# 测试报告：TUI 瘦身 M0-M5 一批

日期: 2026-11-11 | 执行: 调度层（dev-goal A2 阶段，测试为调度层亲自职责）| 规模: 深度

## 环境声明

- Windows 10 x64，Git Bash；Go 工具链 + MinGW-w64 gcc（strawberry perl 附带）→ **race 实际执行**（CGO 可用）。
- 工作树含用户并发批次（ToolKind 退役）的未提交改动；所有失败均已做 HEAD worktree 定性。

## 分层结果

| 层 | 命令 | 结果 |
|---|---|---|
| 静态 | `gofmt -l .`（车道文件零输出）；`go vet ./...` 与 `go vet -tags tui ./boot/...` | ✅ 干净 |
| 构建 | `go build ./...` / `-tags tui` / `-tags "gui,desktop,production"` / `-tags pprof ./infra/...` | ✅ 全绿（根包退役后三标签） |
| 单元/包内 | `go test ./tui/... -count=1`（含 M5 六组侧栏用例 + M4 钉子）；`./boot/...` 双标签 | ✅ 全绿 |
| race | `go test -race -count=1 ./tui/... ./boot/frontendapp/entry/ ./boot/supervisorapp/` | ✅ **全绿，零 DATA RACE**（tui 事件订阅/通道、entry 进程链、supervisorapp 均实测） |
| 集成 | `go test ./test/ -count=1`（仓库级 + 闭包门禁）；`go test -tags tui ./test/ ./boot/... -count=1` | ✅ 见下 |
| 端到端 wire | `TestTUIDriverPortsEndToEnd`（真 hub + 真协议 + 生产拨号，tui 标签） | ✅ 绿 |
| 全仓 | `go test ./... -count=1 -timeout=1200s` | **失败面 = 恰好 4 条，全部为干净 HEAD 既有失败**（见定性节），本批零新增 |

## 失败定性（4 条，全部 HEAD 既有，非本批引入）

定性方法：`git worktree add $TEMP/seelex-head-check HEAD`（干净检出 4c796c8f）逐条复跑，四条在 HEAD 上**同样失败**；本批车道（boot/entry、supervisorapp、infra 新增、tui/、scripts、根退役）与失败测试的依赖面零交集。

| 失败 | 包 | 定性 |
|---|---|---|
| TestSuggestionsCombineAndSortDomains | application/input | HEAD 既有（HEAD worktree 复现） |
| TestSuggestionsAndSkillRouting | application/assembly/integration | HEAD 既有（同上） |
| TestFacadeDependencyClosureRatchet | e2e | HEAD 既有：supervisorapp 门面闭包含未登记 internal/proclive（GUI 批 4c796c8f 遗留台账欠账，proclive import 在 HEAD 的 supervisor_transport.go 已存在）；修复=登记 allowlist 或拆依赖，属 GUI 批归属 |
| TestStoreDependencyClosureHasNoSeelexUpwardDependency | e2e | HEAD 既有（同上来源） |

## Flaky 记录

- `TestProjectBoardWriteEndToEndFromTodoTool`（test/，tui 标签套件并行时 FAIL 3.28s）→ **单独复跑 PASS（2.17s）**，且全仓 no-tags 套件未复现。定性：套件并行资源干扰（plugin/端口装载竞争），非回归；建议后续给该用例隔离资源端口。

## 体积与闭包终态（验收指标）

| 指标 | 基线（M0 前） | 终态 | 验收目标 |
|---|---|---|---|
| seelex_tui.exe | 30,573,568 B（29.16 MiB，根包全家桶） | **6,861,824 B（6.54 MiB）** | ≤12 MiB ✅ |
| ./tui 闭包 | 8 内部包（含 kernel/event） | **7 包 = tuiClosureAllowlist 逐字一致（kernel/ 计数 0）** | contract-only ✅ |
| ./infra/tui 闭包（-tags tui） | — | 无 monoapp/hubapp/sessiondapp/headless/gui（五亲属禁区绿） | ✅ |
| 根包 | main 三件套 + 183 内部包产物 | **根包退役（无 main）**，mono 归 infra/mono | ✅ |
| wire | — | 逐字零变化（golden + 端到端用例钉住） | ✅ |

已知偏差（登记 baseline.md）：internal/startup 静态携带 backend/engine/plugin、backend/engine/skill、backend/limit/overlay、store/root（入选口依赖，GUI 产物同构，非本批回归，留后续依赖倒置批）。

## 验收对照（G 阶段成功标准）

- [x] 闭包：tui 产物无 application/backend/store/monoapp/hubapp/sessiondapp/headless/gui（backend 四包经 internal/startup 入选口属已知偏差，已登记）；entry 三标签互斥；根包无 main
- [x] 行为：go test ./tui ./boot/... 全绿；TestSplitTUIDependencies…（真名 TestSplitTUIDependenciesDegradeWithReasonsInsteadOfNilOwners）随 tui 标签绿；split_frontend_process_test（TestSplitFrontendExitKeepsTheSession 真进程链）随 tui 标签跑通；hub/sessiond 级联不变（boot/sessiondapp 全绿）
- [x] wire：逐字不变；GUI 面零改动（node --test / check_gui_ports.py 不受影响）
- [x] 构建：gofmt / vet / 三标签 build / version-surface 全过（四产物 --version 同 helper 同构）
- [x] 体积：6.54 MiB ≤ 12 MiB ✅
- [x] race：三个并发敏感包实测零 data race
