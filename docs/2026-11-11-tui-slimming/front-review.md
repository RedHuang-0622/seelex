# 前置审查报告

日期: 2026-11-11 | 模式: dev-goal（工作目录 docs/2026-11-11-tui-slimming/）| 规模: 深度
需求: TUI 瘦身 M0-M5 一批 —— 产品标签矩阵（gui / tui / 无标签三产物）、infra/tui + infra/mono 组合根、tui contract-only、侧栏三看板（数据源 bg_manage 任务为主）。
方案事实源: [plan.md](./plan.md)（用户已确认方案 B + 四项决策）。本报告逐条核实 plan.md 事实并补充遗漏点。

## 需求摘要

seelex_tui.exe 产物闭包从"根包全家桶"收缩到 "TUI + driver/port + contract"；mono 放出去为 infra/mono 承接根包 main（决策 1）；瘦身完成后同批实施侧栏三看板（决策 3：M0-M5 一批）。

## plan.md 事实核实结果（2026-11-11 实测）

| plan.md 断言 | 核实结果 |
|---|---|
| build-dev.sh:356 tui 目标是根包 `.` | ✅ `build_stage "seelex_tui" ... .`（build-dev.sh:356）；同文件 350 行 `build_stage "seelex" ... .`（mono 目标，plan 未点名但同需切换） |
| entry 门控现状 | ✅ split_frontend_tui.go / tui_loop.go / split_tui_dependencies.go（含测试）均为 `!gui`；split_headless.go（含测试）为 `!gui`；split_frontend_gui.go（含测试）为 `gui`；split_frontend.go 共享无标签 |
| 根包 main 三件套 | ✅ main.go、main_pprof.go、main_pprof_stub.go；main.go 含 BindFlags→Parse→pprof→版本/诊断→拓扑分流→boot.Run 完整路由（infra/mono 必须整体承接） |
| ./tui 闭包 8 内部包、唯一引擎包 kernel/event | ✅ `go list -deps ./tui` = contract/{dto,protocol,hub} + driver/{port,boardview} + kernel/event + tui/splash + tui。**hubclient 已不在 ./tui 闭包**（plan 的"hubclient 同步出闭包"针对 entry 接线面，非 ./tui 依赖面） |
| supervisorapp ServeGUI 模式 | ✅ boot/supervisorapp/gui.go:19 ServeGUI（产品校验 → SplitServe，零装配复制）；ServeTUI 平移即可 |
| GUI 侧门禁锚点 | ✅ test/runtime_topology_baseline_test.go：TestGUIClosureIsContractOnly(:239)、TestGUIProductEntryHasNoSiblingFrontends(:247)、TestSupervisorappHasNoImplementationClosure(:174)、TestClosureGateIsNotVacuous(:258)；test/split_frontend_gate_test.go：TestFrontendEntryGUIBuildExcludesTUIAndHeadless(:172) 等 |
| 回滚变量模式 | ✅ SEELEX_GUI_BUILD_PACKAGE（build-dev.sh:372、build-jobs.sh:14）；tui/mono 同款新增 |
| ci.yml tui 行 | ✅ ci.yml:102 `{ part: tui, pkg: ".", tags: "" }` |
| M5 数据源 ScheduledTaskActions | ✅ driver/port/workspace_media_actions.go:38 `port.ScheduledTaskActions`（List/Schedule/Update/CancelScheduledTaskFor），driver/hubclient/workspace.go:20 编译期断言已实现。**split_tui_dependencies.go 的 DriverPortSet 尚未接该格**，M5 需补 driver_deps 接线 |
| schedule 事件 | ✅ dto/rolesession.go:165 ScheduleEventPayload（schedule.registered/cancelled/fired） |
| M5 现有看板雏形 | ✅ tui/goalteam.go:232 teamBoardLines（TeamworkBoardView）；tui/live_events.go:192 liveWorkItemIndex（protocol.WorkItem）；tui/subagents.go（SubagentLister）；tui/tool_record_panel.go |
| M4 推荐路线可行性 | ✅ driver/port/port.go:252 `Observations`（Observe/Push/Ack）已通过 DriverPortSet.Observations 流入 tui（split_tui_dependencies.go）；改造面收窄为 tui 内部订阅形状：dependencies.go:72 EventReader（event.Subscription）+ driver_events.go:23,36 Subscribe/SubscribeSession（推送帧→Subscription 适配）+ live_events.go 消费方 |

## 影响文件清单

### M0 红测门禁 + 基线账本
| 文件路径 | 修改类型 | 具体位置 | 修改原因 |
|---|---|---|---|
| test/runtime_topology_baseline_test.go | 修改 | baseline map(:26) + 谓词 switch(:39) + 新谓词函数 | 新增 infra/tui、infra/mono 台账条目与禁止依赖谓词（镜像 TestGUIClosureIsContractOnly / TestGUIProductEntryHasNoSiblingFrontends → TestTUIClosureIsContractOnly / TestTUIProductEntryHasNoSiblingFrontends） |
| test/runtime_topology_baseline_test.go | 修改 | TestSupervisorappHasNoImplementationClosure(:174) | supervisorapp 门禁扩展 tui 标签口径 |
| test/split_frontend_gate_test.go | 修改 | 全文件 | entry 三标签互斥门禁：tui 标签闭包禁 gui/headless；!gui&&!tui 闭包禁 gui/tui |
| test/split_frontend_process_test.go | 修改 | `//go:build !gui`(:3) | 改 `tui` 标签（决策 5 确认），CI 命令同步 |
| docs/2026-11-11-tui-slimming/baseline.md | 新增 | 全文件 | 闭包/体积/文件面账本（口径同 GUI 侧） |

### M1 产品标签矩阵
| 文件路径 | 修改类型 | 具体位置 | 修改原因 |
|---|---|---|---|
| boot/frontendapp/entry/split_frontend_tui.go | 修改 | :1 `//go:build !gui` | 改 `tui`；wired 清单（[tui]）与拒绝文案对齐 D7 |
| boot/frontendapp/entry/tui_loop.go | 修改 | :1 | 改 `tui` |
| boot/frontendapp/entry/split_tui_dependencies.go | 修改 | :1 | 改 `tui` |
| boot/frontendapp/entry/split_tui_dependencies_test.go | 修改 | :1 | 随被测函数走 `tui` 标签 |
| boot/frontendapp/entry/split_headless.go | 修改 | :1 `//go:build !gui` | 改 `!gui && !tui`；wired 清单（[headless]） |
| boot/frontendapp/entry/split_headless_test.go | 修改 | :1 | 同步标签 |
| boot/frontendapp/entry/split_frontend.go | 核对 | 全文件 | 共享面不变；确认跨标签引用无遗漏 |

### M2 supervisorapp ServeTUI
| 文件路径 | 修改类型 | 具体位置 | 修改原因 |
|---|---|---|---|
| boot/supervisorapp/tui.go | 新增 | 全文件 | ServeTUI 对齐 gui.go:19 ServeGUI：只校验前端==tui、拓扑==split，复用 SplitServe |
| boot/supervisorapp/README.md | 修改 | 生态位/API 段 | 登记 ServeTUI |

### M3 组合根 + 构建切换
| 文件路径 | 修改类型 | 具体位置 | 修改原因 |
|---|---|---|---|
| infra/tui/main.go、main_pprof.go、main_pprof_stub.go、README.md | 新增 | 全文件 | 五步入口镜像 infra/gui/main.go（ServeTUI 替代 ServeGUI） |
| infra/mono/main.go、main_pprof.go、main_pprof_stub.go、README.md | 新增 | 全文件 | 整体承接根 main.go 路由（拓扑分流/诊断/版本/pprof） |
| main.go、main_pprof.go、main_pprof_stub.go（仓库根） | 删除 | 全文件 | 根包退役（单独成 commit，回滚 = 恢复文件 + 目标指回） |
| scripts/build-dev.sh | 修改 | :350（seelex）、:356（seelex_tui） | 目标改 `${SEELEX_MONO_BUILD_PACKAGE:-./infra/mono}`、`${SEELEX_TUI_BUILD_PACKAGE:-./infra/tui}` |
| scripts/build-jobs.sh | 修改 | :14 注释 + affected parts | 回滚变量注释与产物-包映射同步 |
| .github/workflows/ci.yml | 修改 | :102 | tui 行 pkg "." → ./infra/tui |
| Makefile | 修改 | build 目标(:52 附近 `-o "$$out" .`) | mono 产物改指 ./infra/mono；release 四产物布局核对 |
| boot/frontendapp_compat_nogui.go | 核对 | :1 `//go:build !gui` | **plan.md 未提及**：boot 根 !gui 兼容面（TUIDriverModel/SplitAttachTUI，import hubapp+entry+tui）。tui 标签下仍编译、消费方是 mono 路径；核对语义归属后决定保持 `!gui` 或改 `!gui && !tui`，不得让它成为 tui 产物闭包污染源 |

### M4 tui contract-only
| 文件路径 | 修改类型 | 具体位置 | 修改原因 |
|---|---|---|---|
| tui/dependencies.go | 修改 | :66-75 EventReader 接口 | 推荐路线：EventReader 改 port.Observations 观察面；兜底路线：保留 kernel/event 特例（allowlist 9 包，决策 4 授权自动选） |
| tui/driver_events.go | 修改 | :23 Subscribe、:36 SubscribeSession | 推送帧→Subscription 适配层随路线改造 |
| tui/live_events.go | 修改 | 订阅消费方 | 事件类型从 event.Event 改 port.Push（或维持经适配层） |
| test/runtime_topology_baseline_test.go | 修改 | TestTUIClosureIsContractOnly allowlist | M4 验收门禁（kernel/event 出或特例入档） |

### M5 侧栏三看板
| 文件路径 | 修改类型 | 具体位置 | 修改原因 |
|---|---|---|---|
| tui/driver_deps.go、tui/dependencies.go | 修改 | DriverPortSet/Deps | 接入 port.ScheduledTaskActions 读格（split_tui_dependencies.go 同步接线） |
| tui/sidebar*.go | 新增 | 全文件 | 侧栏组件：三面板（后台任务/子代理/队友）、F2 折叠、Tab/数字键切换、窄终端单面板轮换 |
| tui/view.go、tui/tui.go | 修改 | 布局与键位处理 | 主气泡流 + 侧栏双栏布局；F2 键位（现状仅 ctrl+c/ctrl+q） |
| tui/goalteam.go | 修改 | teamBoardLines(:232) | 队友面板注意力分层（🔔>⟳>✔>·，与 GUI 看板同词表） |
| tui/subagents.go | 修改 | 呈现层 | 子代理面板侧栏呈现 |
| tui/live_events.go | 修改 | 事件分派 | schedule.registered/fired（ScheduleEventPayload，dto/rolesession.go:165）入侧栏 |
| tui/sidebar*_test.go | 新增 | — | 面板渲染与注意力分层用例 |

### 文档同步
tui/README.md、boot/supervisorapp/README.md、boot/frontendapp/entry/README.md、infra/tui/README.md（新）、infra/mono/README.md（新）、根 README.md 入口导航。

## 依赖分析

- 上游：根 main.go → boot/monoapp（infra/mono 整体承接后不变）；infra/tui → supervisorapp.ServeTUI → SplitServe → entry(tui) → tui → driver/port + contract。
- 下游：构建脚本三处（build-dev.sh / build-jobs.sh / ci.yml）+ Makefile 指向变化；wire 契约零变化（golden 钉住）；GUI 产物与门禁不动（已冻结）。
- entry 纪律现状健康：split_frontend.go 明文禁止 import application/backend/store（:14-15），三标签矩阵延续。
- ./tui 依赖面干净（8 包），M4 改造面集中在 tui 内部订阅形状，不动 wire。

## 循环依赖检查

- [x] 确认无新增循环依赖：tui 只依赖 contract/{dto,protocol,hub} + driver/{port,boardview} + kernel/event；infra/* 组合根单向依赖 boot/supervisorapp。
- [x] 潜在风险已标注：boot/frontendapp_compat_nogui.go（!gui）在 tui 标签下仍编译，需核对不得反向进入 tui 产物闭包。

## 风险预估

1. **M1 标签切换破坏无标签构建**（split_headless.go 改 `!gui && !tui` 后 mono 侧 tui 入口消失属预期，但若有隐藏 `!gui` 消费方会编译失败）：中概率 / 中影响。缓解：三标签矩阵全量 build（gui/tui/无标签）+ 门禁测试先行（M0 红测钉住）。全仓 `!gui` 非 entry 文件仅 4 个（boot/frontendapp_compat_nogui.go + gui/{dialogs,openfile,run}_stub.go），面已探明。
2. **M4 EventReader 改造波及 live_events/state 渲染路径**：中概率 / 中影响。缓解：决策 4 授权自动选——超一个里程碑预算即落兜底（allowlist 特例保留 kernel/event）并登记。
3. **根包退役后回滚变量指向 `.` 失效**：低概率 / 低影响。缓解：根 main 删除单独成 commit，回滚 = 恢复文件 + 构建目标指回。
4. **M5 驱动端口读格缺漏**（ScheduledTaskActions 尚未接入 DriverPortSet）：中概率 / 中影响。缓解：M5 第一步先补 driver_deps 接线 + split_tui_dependencies.go，读格只增不改。
5. **split_frontend_process_test.go 新标签下进程链失败**（os.Args[0] 自调用路径变化）：中概率 / 中影响。决策 5 已确认带 tui 标签跑；CI 命令同步。
6. **窄终端侧栏挤压主气泡流**：低概率 / 低影响。缓解：M5 自动折叠为单面板轮换（字符画已定锚点）。
7. **mono 产物构建目标遗漏**（Makefile build 仍指根 `.`，plan 未点名）：已补进清单（M3），低残留风险。

## 建议方案

按 plan.md 里程碑顺序执行 M0→M1→M2→M3→M4→M5，每阶段独立验收、失败只回滚当前阶段：

1. M0 红测先行（门禁全红）→ M1 标签矩阵（门禁转绿）→ M2 ServeTUI → M3 组合根 + 构建切换（含根包退役单独 commit）→ M4 contract-only（决策 4 授权自动选路线）→ M5 三看板（数据源 bg_manage 任务为主，可扩展后台会话/teammate 展开）。
2. 每里程碑对齐 AGENTS.md §5/§8：先契约与测试、README 同步、交付带删除清单与结构证据。
3. 构建验证三标签全跑：`go build ./...`（无标签）+ `-tags "gui,desktop,production"` + `-tags tui`；体积账本入 baseline.md。
