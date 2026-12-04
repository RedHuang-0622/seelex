# 工作包 M0：TUI 瘦身红测门禁 + 基线账本

批次: docs/2026-11-11-tui-slimming/（方案见 plan.md，变更范围见 front-review.md）
执行器: opencode 单车道一波流 | token 预算 ~200k | 领域: test/ 门禁 + 账本文档

## 目标

为 TUI 瘦身批次写**先红**的结构门禁测试与基线账本。本波只写测试与账本，**不改任何生产代码**——红是本波的验收状态，M1-M4 逐波转绿。

## 文件车道（独占，只许改这些）

| 文件 | 操作 |
|---|---|
| test/runtime_topology_baseline_test.go | 修改（新增 tui/mono 门禁） |
| test/split_frontend_gate_test.go | 修改（新增三标签互斥门禁） |
| docs/2026-11-11-tui-slimming/baseline.md | 新增 |

## 禁止触碰

- 一切生产代码（boot/、tui/、infra/、根 main*.go、scripts/、Makefile、ci.yml）
- 其它 test/ 文件（含 test/split_frontend_process_test.go —— 其标签翻转属 M1 波）
- git commit / push / clean / reset 一律禁止

## 任务 1：test/runtime_topology_baseline_test.go 镜像 GUI 门禁

先读现有结构（关键锚点：`runtimeTopologyBaseline` map :26、`goListDeps`、谓词函数风格 `hubForbiddenDeps`/`sessiondForbiddenDeps` :342+、`TestGUIClosureIsContractOnly` :239、`TestGUIProductEntryHasNoSiblingFrontends` :247、`TestSupervisorappHasNoImplementationClosure` :174、`TestClosureGateIsNotVacuous` :258），然后**严格镜像**新增：

1. **TestTUIClosureIsContractOnly**：断言 `./tui` 的 no-tags 闭包 ⊆ 理想 allowlist
   `{contract/dto, contract/protocol, contract/hub, driver/port, driver/boardview, tui/splash, tui}`（**不含 kernel/event**——当前真实闭包含它，所以本测试现在必须红；M4 转绿）。已知当前闭包 = `go list -deps ./tui` 的 seelex 8 包。
2. **TestTUIProductEntryHasNoSiblingFrontends**：对 `./infra/tui`（尚不存在 → go list 失败 → 红，M3 转绿）断言闭包禁 `monoapp/hubapp/sessiondapp/headless/gui/application/backend/store` 前缀包。
3. **supervisorapp tui 口径**：镜像 `TestSupervisorappHasNoImplementationClosure` 的 GUI 做法，为 `-tags tui` 增加同构断言（禁 gui/headless 装配路径）。当前 `-tags tui` 下 entry 仍是 `!gui` 文件（含 headless）→ 红，M1 转绿。
4. 谓词函数命名对齐既有风格（如 `tuiClosureForbiddenDeps` / `tuiProductForbiddenDeps`）；`runtimeTopologyBaseline` map 若需登记新目标，遵守其"只允许收缩"纪律注释的语义扩展。
5. **不破坏既有绿测试**：`TestRuntimeTopologyBaseline`、`TestRuntimeTopologyPredicate`、`TestClosureGateIsNotVacuous` 等保持原语义。若 `TestClosureGateIsNotVacuous` 需要为新谓词补"非空证明"，按既有模式补。

## 任务 2：test/split_frontend_gate_test.go 三标签互斥门禁

先读现有（`TestFrontendEntryGUIBuildExcludesTUIAndHeadless` :172 的做法——它如何用 `go list -tags` 断言闭包），镜像新增：

1. **tui 标签**：`go list -deps -tags tui ./boot/frontendapp/entry` 闭包禁 `gui`、`headless`（当前 `!gui` 文件含 headless → 红，M1 转绿）。
2. **无标签（mono 产物）**：`go list -deps ./boot/frontendapp/entry` 闭包禁 `gui`、`tui` 装配路径——注意现状 no-tags 闭包**含 tui 与 headless**（全家桶），mono 侧目标形态是"只含 headless 装配"，所以本条断言只禁 `tui` 形态专属文件进入（按 split_frontend_tui.go / tui_loop.go / split_tui_dependencies.go 三个文件归属判定，而不是按包名 `tui`——entry 本来就 import ./tui 类型）。断言方式参考 GUI 版对"形态专属"的既有判据；若 GUI 版按文件归属判，镜像之。
3. 每条断言给出**失败时的可读输出**（新增了什么依赖、该删哪里的指引文案），风格对齐现有测试的 Fatal 文案。

## 任务 3：docs/2026-11-11-tui-slimming/baseline.md 基线账本

参考 docs/2026-11-10-gui-slimming/baseline.md 的口径（不存在该文件就读其 plan.md 的基线节），落盘 TUI 侧账本。以下数字需**用命令实测核实**后写入（不许照抄 plan.md 未核实的数）：

- `seelex_tui.exe` 当前体积（dist 内真实产物 `ls -l`；找不到产物就用 `go build -o <临时目录> .` 实测并注明"实测构建"）
- `go list -deps ./tui` 内部包清单与计数（应 8 包）
- `go list -deps .`（根包 no-tags）内部包计数
- `go list -deps ./boot/frontendapp/entry` no-tags 闭包计数
- entry 五文件当前 build tag 表
- M0-M5 各里程碑的预期绿值（allowlist 终态、infra/tui 终态闭包原则、体积目标 ≤12 MiB 记为"目标非门禁"）

## 非显然事实（前人踩坑，直接用）

- `test/` 包 TestMain 以**仓库根**为 cwd；`goListDeps` 已存在，直接复用。
- `contract/protocol` 目录的包声明名是 `model`，如需 import 必须显式别名 `protocol`。
- 新门禁测试分两类运行方式：无标签跑（`go test ./test/`）与 `-tags tui` 跑；写清每条测试用哪种。

## 验证命令（交付证据必附）

```bash
# 红测证据（期望 FAIL，附每条摘录）
go test ./test/ -run "TestTUIClosureIsContractOnly|TestTUIProductEntryHasNoSiblingFrontends" -count=1
go test -tags tui ./test/ -run "TestSupervisorappHasNoImplementationClosure" -count=1
go test ./test/ -run "TestSplitEntryFilesStayOutOfOwnerLayers" -count=1 && go vet ./test/ && gofmt -l test/
```

```bash
# 既有测试不破坏（期望全绿）
go test ./test/ -run "TestRuntimeTopologyBaseline|TestRuntimeTopologyPredicate|TestClosureGateIsNotVacuous|TestSplitGateIsNotVacuous|TestFrontendEntryGUIBuildExcludesTUIAndHeadless" -count=1
```

## 交付格式（写回 docs/2026-11-11-tui-slimming/agent-logs/gates/output.md）

1. 红测证据：每条新测试的 FAIL 摘录（含失败断言行）
2. 既有测试绿灯证据
3. 改动文件清单（应恰好 2 改 1 增）+ 明确声明未触碰车道外文件
4. baseline.md 的实测数字与命令输出对照
5. 阻塞与未决语义（如有，按 AGENTS §11.8 停标上报，不绕过）

## 红线

- 不 commit、不删文件、不碰车道外文件
- 红测必须是"断言未来正确形态而当前不满足"的红，不许写恒红/恒绿假测试
- 遇未决语义停止上报，不得新增适配层绕过
