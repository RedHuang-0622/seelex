# 编码变更汇总：TUI 瘦身 M0-M5 一批

日期: 2026-11-11 | 执行方式: opencode 七波单车道派发（M3c/GUI 构建脚本两处为调度层亲自收口）+ 每波冻结验收
本文件是七波 agent-logs/*/output.md 的**汇总面**；逐波细节与验证证据以各波交付为权威：

| 波 | 交付（权威事实源） | 执行器 |
|---|---|---|
| M0 | [agent-logs/gates/output.md](./agent-logs/gates/output.md) | opencode |
| M1 | [agent-logs/tag-matrix/output.md](./agent-logs/tag-matrix/output.md) | opencode |
| M2 | [agent-logs/serve-tui/output.md](./agent-logs/serve-tui/output.md) | opencode |
| M3a | [agent-logs/composition-roots/output.md](./agent-logs/composition-roots/output.md) | opencode |
| M3b | [agent-logs/build-switch-root-retire/output.md](./agent-logs/build-switch-root-retire/output.md) | opencode |
| M3c | [agent-logs/icon-release-closeout/output.md](./agent-logs/icon-release-closeout/output.md) | opencode |
| M4 | [agent-logs/contract-only/output.md](./agent-logs/contract-only/output.md) | opencode |
| M5 | [agent-logs/sidebar-boards/output.md](./agent-logs/sidebar-boards/output.md) | opencode |

## commit 记录

**零 commit**（沿 GUI 瘦身批先例：全部改动留在工作树，待用户验收后决定提交节奏与拆分）。全程无 push / clean / reset；M3b 波一次误执行 `git stash` 已立即 pop 自愈并三重对账（stash 列表 / 文件面 107 条 / 并发批 36 文件完好），详见 [agent-logs/build-switch-root-retire/output.md](./agent-logs/build-switch-root-retire/output.md) §6。

## 变更面汇总（49 文件 +1447/-350 + infra 新增目录 + syso 二进制）

| 领域 | 文件 | 性质 |
|---|---|---|
| 门禁 | test/runtime_topology_baseline_test.go、test/split_frontend_gate_test.go | 修改（tui/mono 三层闭包门禁 + 三标签互斥 + 口径修正） |
| 标签矩阵 | boot/frontendapp/entry/{split_frontend_tui,tui_loop,split_tui_dependencies(+test),split_headless(+test),README}.go/md | 修改（每标签完整函数集，编译期互斥） |
| compat 面 | boot/frontendapp_compat_nogui.go → frontendapp_compat_tui.go | 重命名 + 标签 !gui→tui（函数身份逐字不变） |
| supervisorapp | boot/supervisorapp/{tui.go,tui_test.go,README.md} + boot/split_headless_test.go + boot/README.md | 新增/修改（ServeTUI + M1 上报项收口） |
| 组合根 | infra/tui/*（4 文件）、infra/mono/*（4 文件 + syso） | 新增（五步入口，根 main 逐字迁移） |
| 根包退役 | main.go、main_pprof.go、main_pprof_stub.go、rsrc_windows_amd64.syso | **删除**（4 个 git 跟踪文件，均 git 可恢复；syso 迁至 infra/mono + infra/tui） |
| 构建链 | scripts/{build-dev.sh,build-jobs.sh,build.sh,make-icon.sh}、.github/workflows/{ci.yml,release.yml}、Makefile、scripts/build-gui.ps1、scripts/build-linux-gui.sh | 修改（三产物组合根接线 + SEELEX_*_BUILD_PACKAGE 回滚变量 + -tags tui） |
| contract-only | tui/{dependencies,driver_events,driver_client,stream,tui,live_events}.go + 4 测试 + README | 修改（**路线 A**：EventReader → `<-chan protocol.Event`，kernel/event 出闭包） |
| 侧栏看板 | tui/{sidebar.go,sidebar_test.go}（新增）+ tui/{goalteam,subagents,driver_deps,view,tui,live_events,dependencies,driver_client}.go | 新增/修改（三面板 + 注意力四层一处判据 + F2/Tab/Alt+1..3） |
| 测试标签 | test/{split_frontend_process,tui_driver_wire,subsession_read_surface,tui_mono_legacy_gate}_test.go | 修改（!gui→tui 或 owner 清单同步） |
| 账本 | docs/2026-11-11-tui-slimming/baseline.md | 新增 + M3b/M5 记账更新 |

## 删除/合并的重复实现清单（AGENTS §8.6 交付证据）

1. **根包全家桶构建退役**：根 `.` 产物（mono+headless+全引擎 183 内部包）→ 拆为 infra/mono（mono/split-headless）与 infra/tui（-tags tui，32 内部包）两份组合根；根 main 三件套删除。
2. **tui 侧 event.Subscription 适配面**：`kernel/event` 订阅形状 → 直连 `port.Observations`/`protocol.Event`（wire 威权），零适配层；测试侧 event.EventHub 第二套事件源搭建 ×2 合并为窄通道。
3. **tui_mono_legacy 遗留面**：boot/frontendapp_compat_nogui.go 改名换标签；两处 mono 入口判据由 tui_mono_legacy_gate 钉住（意图逐字保留）。
4. **图标资源链**：根 syso 死资源删除，infra/mono + infra/tui 各一份（windres 重生成，非复制）；make-icon.sh 根产出段迁走。
5. **测试路径引用**：TestMainRoutesSplitBeforeAssembling / TestTUIMonoLegacyScanCoversTheCodeFace 的根 main.go 引用 → infra/mono/main.go（语义不变）。

## 结构证据（编译期钉住）

- EventReader 三方法返回类型由 `driverClientPorts` 接口断言 + fake 结构满足双向钉住（M4）。
- DriverClient 实现整张 `port.ScheduledTaskActions`：`var _ port.ScheduledTaskActions = (*DriverClient)(nil)`（M5，少实现一格即编译红）。
- 三标签集互斥由 `go list` GoFiles 清单 + 三标签 build 三重证明（M1）。
- ./tui 闭包 = tuiClosureAllowlist 7 包逐字一致；infra/tui 五亲属禁区绿（test/ 门禁，持续生效）。

## 未触碰声明

用户并发批次（ToolKind 退役：application/assembly、backend/engine/assemble、backend/multiagent/subagent、contract/dto、internal/host 等）全程零冲突零改动；M0 测试本体在 M1+ 各波零改动转绿；GUI 产物与 GUI 侧门禁（已验收冻结面）除 build-gui.ps1 / build-linux-gui.sh 两处构建源指向外零改动。
