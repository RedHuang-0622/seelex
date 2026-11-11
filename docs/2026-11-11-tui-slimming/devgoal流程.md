# Workflow: TUI 瘦身 M0-M5（标签矩阵 + infra/tui + infra/mono + contract-only + 侧栏三看板）

## 元信息

- 日期: 2026-11-11
- 规模: 🔴 深度（架构变更：产品标签矩阵、两个新组合根、闭包门禁、根包退役、侧栏看板）
- 需求: seelex_tui.exe 产物闭包从"根包全家桶"收缩到 "TUI + driver/port + contract"；根包全家桶构建退役，mono 放出去为 infra/mono；瘦身完成后按字符画实施侧栏三看板（本批 M0-M5 一批）。
- 方案文档: [plan.md](./plan.md)（用户已确认方案 B + 四项决策，O 阶段采纳不重跑 devplan）
- 用户已拍板的四项决策（2026-11-11）:
  1. **mono 处置 = 放出去**：infra/mono 承接根包 main，mono 产物继续覆盖 mono GUI/headless/backend + split-headless 全形态，headless/backend 能力零损失。
  2. **M5「后台异步任务」数据源 = bg_manage 任务**（backend/tool/registry/job_tools.go 管理的后台任务，schedule.* 事件为主）；可在此基础上加后台会话（teammate 相关）展开。
  3. **批次 = M0-M5 一批**：侧栏看板随瘦身同批交付、同批验收。
  4. **M4 路线 = 授权自动选**：优先 port.Observations 对齐 GUI；refactor 超一个里程碑预算自动落兜底（allowlist 特例保留 kernel/event，闭包 9 包）并在方案登记。
- 子 Skill 清单:
  - G: front-review → [front-review.md](./front-review.md)
  - O: devplan → [plan.md](./plan.md)（既有方案采纳 + O0 经验检索）
  - A0: soft_eng_plan → 评估未启用（串行单车道，理由见 A0 节，无 soft-eng-plan.md 产物）
  - A1: code-impl → [code-changes.md](./code-changes.md)（七波汇总；逐波权威 = agent-logs/{M0,M1,M2,M3a,M3b,M3c,M4,M5}/output.md；零 commit）
  - A2: test-suite → [test-report.md](./test-report.md)
  - L: finish-review → [finish-review.md](./finish-review.md)

## G: Goal ───────────────────────────────────
> 委托: front-review | 输出: [front-review.md](./front-review.md)

### 目标拆解
**主目标**：seelex_tui.exe 产物闭包收缩到 "TUI + driver/port + contract"，根包全家桶退役（mono 放出去 infra/mono），同批实施侧栏三看板。

| # | 子目标 | 验收标准（可测量） | 优先级 |
|---|-------|------------------|-------|
| G1 (M0) | 红测门禁 + 基线账本 | TestTUIClosureIsContractOnly / TestTUIProductEntryHasNoSiblingFrontends / supervisorapp tui 口径 / entry 三标签门禁全部先红；baseline.md 记录 30.57 MiB 基线 | P0 |
| G2 (M1) | 产品标签矩阵落地 | entry 五文件按矩阵改门控；三标签 build 全绿；各产物拒绝文案对齐 D7 | P0 |
| G3 (M2) | supervisorapp ServeTUI | ServeTUI 只校验前端==tui、拓扑==split，复用 SplitServe 零装配复制 | P0 |
| G4 (M3) | infra/tui + infra/mono 组合根 + 构建切换 | ./infra/tui 闭包无 monoapp/hubapp/sessiondapp/headless/gui；根包无 main；build-dev.sh / build-jobs.sh / ci.yml / Makefile 四处指向切换 + 回滚变量 | P0 |
| G5 (M4) | tui contract-only | kernel/event 出闭包（推荐路线）或 allowlist 特例 9 包（兜底，决策 4 授权自动选）；TestTUIClosureIsContractOnly 绿 | P0 |
| G6 (M5) | 侧栏三看板 | 后台任务（bg_manage → port.ScheduledTaskActions + schedule.* 事件）、子代理（SubagentLister）、队友（teamBoardLines 注意力分层 🔔>⟳>✔>·）；F2 折叠；窄终端单面板轮换；wire 零变化 | P1 |

### 成功标准
- [ ] 闭包：tui 产物无 application/backend/store/monoapp/hubapp/sessiondapp/headless/gui；entry 三标签互斥；根包无 main
- [ ] 行为：go test ./tui ./boot/... 全绿；TestSplitTUIDependenciesDegrade… 随 tui 标签绿；split_frontend_process_test 随 tui 标签跑通；hub/sessiond 级联不变
- [ ] wire：JSON 逐字不变（GUI 侧 golden 复用）；node --test、check_gui_ports.py 不受影响
- [ ] 构建：gofmt -l . / go vet ./... / 双标签 + tui 标签 build / version-surface-check 全过
- [ ] 体积：seelex_tui.exe 目标 ≤12 MiB（实测为准，先基线后 ratchet）
- [ ] 验证命令：`go test ./test/ -run "Topology|SplitFrontend|Closure" -count=1`（按标签矩阵）

### 非目标（明确不做）
- 不改 TUI 既有视觉/交互语义（侧栏看板是新增面）—— 原因：新增面不等于改面
- 不动 GUI 产物与 GUI 侧门禁 —— 原因：已验收冻结
- headless 不建独立产物（split-headless 归 mono 产物）—— 原因：决策确认
- M7 前端资产优化、M6 GUI Bridge 阶段 2 —— 原因：决议不做/另开批

### 前置审查摘要
> 详见 [front-review.md](./front-review.md)

关键核实结论：plan.md 全部实测断言核实通过；补充发现 3 点 —— ① Makefile build 目标仍指根 `.`（plan 未点名，已入 M3 清单）；② boot/frontendapp_compat_nogui.go（!gui，import hubapp）在 tui 标签下仍编译，需核对不得污染 tui 闭包；③ driver/port.ScheduledTaskActions 已存在（p4_actions.go:38）但 DriverPortSet 未接，M5 先补接线。

**风险预判**：7 项（front-review.md 风险预估节），最高两项为 M1 隐藏 `!gui` 消费方编译失败（已探明全仓仅 4 个非 entry `!gui` 文件）与 M4 改造波及渲染路径（决策 4 授权兜底）。
**循环依赖检查**：无新增。

## O: Options ────────────────────────────────
> O0: dev-goal 历史经验检索 | O1-O3: 采纳既有 plan.md（用户已确认，不重跑 devplan）

### O0: 历史经验参考
> 🔍 搜索范围: memory/（GUI 瘦身、teammate 看板、opencode 派发三份高相关）

| 来源 | 相关经验 | 对本次的启示 |
|------|---------|------------|
| memory/gui-slimming-plan.md | infra/gui 组合根 + SEELEX_GUI_BUILD_PACKAGE 回滚变量 + supervisorapp leaf 化（hostlink/localhub/proclive）已落地；supervisorapp no-tags 闭包仍含 application 系（经 entry→tui/headless）= 本批要清的尾账 | M1-M4 全部镜像 GUI 侧现成模式；M1 防同类"测试随标签走从未编译"纸面断言 |
| memory/gui-slimming-plan.md（非显然事实） | test/ 包 TestMain 以仓库根为 cwd；contract/protocol 包声明名是 model（导入需显式别名 protocol）；hubclient 每连接只允许一个观察者 | M0/M4 写测试与改造 EventReader 时直接引用，避免重踩 |
| memory/teammate-glance-toolkind-batch.md | 注意力分层静态稿用户逐字确认过（"teammate这个我很满意"）；工具 kind 唯一判据 backend/tool/registry/tool_kind.go KindOf()；identicon 头像明令不改 | M5 队友面板注意力分层词表对齐该批（🔔>⟳>✔>·），不改 identicon |
| memory/dispatcher-role-opencode-delegation.md | 执行器优先 opencode（glm-5.3-flash-free --auto）；免费额度约半天一批，200k 大任务一批内跑不完；探针法判别恢复；调度层冻结验收后才派下一波 | A1 按里程碑拆 6 小波派发（M0→M5 串行），每波冻结验收；额度耗尽兜底亲自做 |

### 方案摘要
> 详见 [plan.md](./plan.md)（用户 2026-11-11 确认方案 B + 四项决策）

| 方案 | 核心思路 | 结论 |
|------|---------|------|
| A | 只加 tui 标签，产物仍从根包构建 | 否（闭包/体积零收益） |
| **B** | **产品标签矩阵 + infra/tui + infra/mono + tui contract-only** | **选定（用户确认）** |
| C | 干掉 mono 构建 | 否（headless/backend 能力净损失，决策 1 定为"放出去"） |

### 推荐：方案 B（已确认）
四项决策已入元信息节。最大风险：M1 标签矩阵切换的隐藏 `!gui` 消费方（已探明全仓仅 4 个非 entry 文件）。

## A: Action ─────────────────────────────────
> A0 评估 | A1 委托: opencode 逐里程碑派发 | A2 委托: test-suite

### A0: 执行调度评估
**评估结果**：⚠️ 串行单车道执行，不启用 soft_eng_plan 子代理并行。
**理由**：M0→M1→M2→M3→M4→M5 构成强串行链（M0 红测先行 → M1 门禁转绿 → M2 依赖 entry tui 标签 → M3 依赖 ServeTUI → M4/M5 共享 tui/live_events.go 文件车道互斥）；唯一弱并行对（M1 ∥ M2）收益不足以抵消 opencode 额度碎片化风险。**并行代理数 = 1**（opencode 执行器逐波派发，调度层冻结验收）。
**执行器**：opencode（`opencode run -m opencode/glm-5.3-flash-free --auto --dir <repo>`，后台，日志落 agent-logs/）；额度耗尽或停标 → 调度层亲自兜底。
**纪律**：AGENTS §11 单车道/最小上下文包/先红后绿/冻结再验收；每波工作包落盘 workpackages/；**不自动 commit**（沿 GUI 批次先例，全部验收后由用户决定）。

### 执行记录
| 里程碑 | 状态 | 交付 | 验收 | 偏离 |
|-------|------|------|------|------|
| M0 | ✅ 完成 | [agent-logs/M0/output.md](./agent-logs/M0/output.md) + [baseline.md](./baseline.md) | 调度层亲自复跑 4 条 no-tags 红门禁全 FAIL ✅；既有门禁全绿（执行器证据）；车道面核对 2 改 1 增 ✅ | 1 处账本偏差已登记：entry no-tags 实测 100 包（plan.md 记 108 是 GUI 侧口径） |
| M1 | ✅ 完成 | [agent-logs/M1/output.md](./agent-logs/M1/output.md) | 调度层亲自复跑：三标签 build OK；supervisorapp tui 口径 + entry 双互斥门禁转绿 ok ✅；预期红 2 格（TestTUIClosureIsContractOnly / TestTUIProductEntryHasNoSiblingFrontends）✅；车道面 6+1 重命名 + 4 测试标签翻转 ✅；D7 三套拒绝文案落盘；标签翻转生效证明（no-tags "no tests to run"）✅ | 3 项上报：① boot/split_headless_test.go（!gui）在 tui 标签编译不过 → **已并入 M2 车道**（翻 !gui&&!tui）；② boot/README.md 索引滞后 → 已并入 M2；③ 工作包里 3 个 -run pattern 用了 plan 里的别名，真名已登记（TestTUIDriverPortsEndToEnd / TestSplitTUIDependenciesDegradeWithReasonsInsteadOfNilOwners / TestSplitFrontendExitKeepsTheSession）；另登记既有笔误 `%s`n`（split_frontend_tui.go:101，身份不变红线未顺手修，归后续行为面批） |
| M2 | ✅ 完成 | [agent-logs/M2/output.md](./agent-logs/M2/output.md) | 调度层亲自复跑：双标签 build OK；supervisorapp 新四用例 ok；tui 车道 boot TestSplitServe ok（M1 上报项①修复）；./boot 唯一红 = 预存 TestBuildScriptBuildsFourArtifactsFromThreeEntries（断言 build-dev.sh 在途态，**归 M3b**，测试在 boot/version_surface_test.go:164）✅；M1 上报项②（boot/README.md 索引）同步完成 | ServeTUI 与 ServeGUI 逐字镜像三处替换；单测用环境护栏快速失败不真起板；杂项：清理测试残留空 .lock（非用户数据） |
| M3a | ✅ 完成 | [agent-logs/M3a/output.md](./agent-logs/M3a/output.md) | 调度层亲自复跑：两新入口 --version 与根入口逐字同构（dev / proto v23）✅；infra/tui tui 标签闭包五亲属（monoapp/hubapp/sessiondapp/headless/gui）全无 ✅；gofmt/vet ✅；infra/mono/main.go 从 package main 起与根 main.go 零 diff（执行器 diff 证明）✅；8 新文件零删除 ✅ | 上报①：TestTUIProductEntryHasNoSiblingFrontens 仍红 = M0 测试口径遗漏（无标签求解 vs plan 的 tui 标签口径 + GUI 版不对称）→ **口径对齐已并入 M3b 车道**；上报②：**internal/startup 静态携带 backend/engine/plugin、backend/engine/skill、backend/limit/overlay、store/root**（入选口依赖，GUI 产物同构、非本批回归）→ 登记为已知偏差，M3b 入 baseline.md，依赖倒置重构留后续批 |
| M3b | ✅ 完成 | [agent-logs/M3b/output.md](./agent-logs/M3b/output.md) | 调度层亲自复跑：三标签 build OK（根退役后）；版本面 dev/proto v23 ✅；TestTUIProductEntryHasNoSiblingFrontends + RuntimeTopologyBaseline ok（口径修正后转绿）✅；boot version_surface ok（M2 预存红转绿）✅；seelex_tui.exe 实测 6,669,312 B（**29.16 → 6.36 MiB**，≤12 MiB 目标达成）；stash 事故对账：stash 列表 3 条均为用户存量、执行器那条已 Dropped、文件面 107 条与并发批次 36 改动文件完好 ✅ | 体积远超预期（闭包 183→32 内部包）；上报 3 缺口→**M3c 小波承接**：① 图标链断点（根 syso 变死资源，infra/mono+tui 无 syso，产品图标回归风险）② 两处车道外路径引用红（TestMainRoutesSplitBeforeAssembling / TestTUIMonoLegacyScanCoversTheCodeFace）③ 发布链仍指根包（scripts/build.sh:64 + release.yml CLI leg）；另登记：build-dev-selftest.sh 15 红=预存（HEAD 对照）；build-jobs/ci.yml 超字面补 launcher job（合理，登记）|
| M3c | ✅ 完成 | [agent-logs/M3c/output.md](./agent-logs/M3c/output.md) | 调度层亲验：两份 syso windres 重生成（非降级复制）+ ICO payload 实链进 exe ✅；根 syso 删除（死资源，git 可恢复，非用户数据）✅；两处路径引用测试转绿 ✅；build.sh + release.yml 无根包构建引用 ✅ | 执行器超字面把 make-icon.sh 根产出段一并迁走（合理：防根 syso 复活，登记）；icon_resource_test 断言只收紧不放宽；**调度层亲自收口**：GUI 构建脚本 build-gui.ps1:61 / build-linux-gui.sh:132,224 仍指根 `.`（M3c §5-1 上报，本批根退役的直接后果）→ 改 `${SEELEX_GUI_BUILD_PACKAGE:-./infra/gui}`，bash -n + PS 语法检查 + 残留 grep 全过 |
| M4 | ✅ 完成（路线 A） | [agent-logs/M4/output.md](./agent-logs/M4/output.md) | 执行器复跑：TestTUIClosureIsContractOnly 转绿 ✅；最终闭包 = tuiClosureAllowlist 7 包逐字一致（kernel/ 计数 0）✅；行为面全绿（./tui 全部 + ./test TestTUI 双口径 + 端到端 TestTUIDriverPortsEndToEnd + Topology/NoSiblingFrontends）✅；gofmt/vet/双口径 build ✅；车道面 = tui/ 内 6 生产 + 4 测试 + README 索引 ✅；先红证据留存（改造前门禁复跑 FAIL：kernel/event 违禁）✅ | 按决策 4 授权自动选 **路线 A**（port.Observations 观察面对齐 GUI）：改造面实测 6 个生产消费文件（恰≤6）+ tui 对 ReplaySince/DeliveryWatermark/Close 零消费 + Push→事件映射本就在 DriverClient.pump 内且信封已是 protocol.Event 同身份别名 → 路线 B 兜底未触发；唯一新增声明 `messageDeltaPayload`（载荷解码窄形状，钉子测试拦漂移，死亡条件=载荷威权落位 contract/ 时退场）已入交付登记 |
| M5 | ✅ 完成 | [agent-logs/M5/output.md](./agent-logs/M5/output.md) | 调度层亲自复跑：./tui 全绿（含六组侧栏新用例）✅；三闭包门禁 ok ✅；entry tui 标签 ok ✅；三标签 build + vet/fmt ✅；seelex_tui.exe 终态 6,861,824 B（**6.54 MiB**）✅；闭包新增 import 面全部在 tuiClosureAllowlist 冻结集内 ✅ | 22 文件 +832/-206；三面板数据源：任务=port.ScheduledTaskActions（schedule.list 全局登记表，与 GUI 同源同形）+runtime.changed 推送+3s 节拍兜底；子代理=复用 subagents.go 同一回执（不开第二条读路）；队友=TeamworkBoard 权威投影；注意力四层判据一处函数（goalteam.go attentionTier）；F2/Tab/Alt+1..3 键位 + 三档布局（<90 隐藏 / 90-115 单页轮换 / ≥116 堆叠）；**上报两项待产品确认**：①任务页=全局登记表口径（与 GUI 一致，若要会话过滤需 schedule.list 加格）②跨会话 schedule 变更靠 3s 节拍兜底（即时唤醒需板侧并入推流）——均按"GUI 同源同形"优先实现 |

### A2: 测试套件（调度层亲自执行）
> 输出: [test-report.md](./test-report.md)

**结果**：race 实际执行（MinGW gcc）且三个并发敏感包（tui/entry/supervisorapp）零 DATA RACE；全仓 `go test ./...` 失败面 = **恰好 4 条，全部干净 HEAD 既有失败**（HEAD worktree 逐条复现定性，GUI 批 4c796c8f 遗留：Suggestions ×2 + e2e 闭包台账 ×2），**本批零新增失败**；1 条 flaky（TestProjectBoardWriteEndToEndFromTodoTool 套件并行时干扰、单跑 PASS）已登记。体积与闭包终态对照全部达标（见 test-report.md 验收对照节）。


### M4 路线选择登记（决策 4：授权自动选，2026-11-11 执行器实测后登记）

- **选定：路线 A（port.Observations 观察面，对齐 GUI）**；路线 B（allowlist 特例保留 kernel/event）未触发，
  无入档文案与死亡条件需要登记。
- **选路证据**（详见 [agent-logs/M4/output.md](./agent-logs/M4/output.md) 第 1 节）：生产消费文件实测
  **6 个**（dependencies.go / driver_events.go / driver_client.go / stream.go / tui.go / live_events.go，
  测试 4 件按车道义务单独同步，不计改造面）——恰满足"改造面 ≤ 6 个文件"判据；tui 对旧 Subscription 的
  ReplaySince / DeliveryWatermark / Close **零消费**，Push→事件映射本就在 DriverClient.pump 内部完成，
  且 `kernel/event.Event` 自 GUI 瘦身 M4 起即 `contract/protocol.Event` 同身份别名——映射逐字不变、
  wire 零变化；GUI 侧 `gui/view_stream.go` 已用同一形状（`Events() <-chan protocol.Event` 吃
  `<-chan port.Push`）双观察者成立。
- **红线核对**：观察者注册次数语义逐字保留（一次注册 + 通道复用）；取消/关闭语义显式写入
  tui/dependencies.go:66-78 与 tui/driver_events.go:76-79 注释；contract/protocol 与 GUI golden 未动；
  未新增包装 kernel/event 的适配层（TUI 直接消费 wire 威权 contract/protocol）。
- **验收**：`TestTUIClosureIsContractOnly` 转绿，`go list -deps ./tui` 的 seelex 闭包 =
  tuiClosureAllowlist 7 包逐字一致；行为面（./tui 全部、./test TestTUI 双口径、端到端 wire 用例、
  Topology/NoSibling 基线）全绿。本波无 commit。

**⚠️ 并发批次观察（M0 验收时登记，2026-11-11）**：
- 工作树存在**另一批在途未提交改动**（application/assembly、application/conversation、application/execution、backend/engine/assemble、backend/multiagent/subagent、contract/dto、internal/host 等），且 M0 执行期间观察到文件被并发修改（vet 报错后自愈）。定性：**用户自己的 ToolKind 退役批**（contract/dto/conversation_session.go:52 明文「历史上的 ToolKind 已退役，2026-11-11」，backend/tool/registry/tool_kind.go 配套删除）。
- 与本批车道无重叠（本批只动 boot/entry、supervisorapp、infra 新增、tui/）；每波冻结验收时重跑构建健康度（当前 `go build ./...` exit 0）。
- 存在一个 2026-11-10 13:10 启动至今的 opencode 进程（PID 25056）——疑似挂起遗留或用户活跃会话，**未处置**，已报备用户。
- M5 工作包已按 ToolKind 退役修正（队友面板不复活分类图标）。

## L: Learning ───────────────────────────────
> 委托: finish-review | 输出: [finish-review.md](./finish-review.md) | 测试: [test-report.md](./test-report.md)

### 目标复核
> 逐项核对表见 [test-report.md](./test-report.md) 验收对照节 —— G 阶段 6 项成功标准（闭包/行为/wire/构建/体积/race）全部 ✅，含证据命令。

| 子目标 | 验收标准 | 实际结果 | 达成 |
|-------|---------|---------|------|
| G1 M0 红测 | 门禁先红 + 账本 | 5 条红门禁亲验 FAIL + baseline.md 实测账本 | ✅ |
| G2 M1 矩阵 | 三标签互斥 + D7 文案 | 三标签 build 绿、双互斥门禁绿、三套拒绝文案落盘 | ✅ |
| G3 M2 ServeTUI | 镜像 ServeGUI 零装配复制 | 逐字镜像 + 四用例 | ✅ |
| G4 M3 组合根+退役 | infra/tui 亲属禁区绿 + 根无 main + 四处构建切换 | 全绿；根 3 件套删除；图标链/发布链顺带收口（M3c） | ✅ |
| G5 M4 contract-only | kernel/event 出闭包或特例入档 | **路线 A**：闭包 7 包逐字一致，kernel 计数 0，wire 逐字不变 | ✅ |
| G6 M5 三看板 | 三面板 + 注意力分层 + F2 + wire 零变化 | 全绿；两项产品语义上报待确认 | ✅ |

### 方案实际效果 vs 预期
| 维度 | O 阶段预期 | 实际 | 差异 |
|------|----------|-----|------|
| 体积 | ≤12 MiB（预估） | **6.54 MiB** | 大幅好于预期（根包退役收益比 GUI 侧更陡——mono 全家桶在 no-tags 里） |
| M4 改造面 | 未知（授权自动选） | 6 生产文件恰达路线 A 判据 | protocol.Event 同身份别名红利（GUI 批 M4 遗产） |
| 实现成本 | "比 GUI 侧省一半" | 七波（含 M3c 意外收口波） | M3b 后发现 3 缺口（图标/路径/发布链）多一小波 |
| 可回滚性 | 每阶段独立回滚 | 未 commit，回滚=git | 全部未 commit，与 GUI 先例一致 |
| 风险命中 | M1 隐藏 !gui 消费方 | 命中 1 处（boot/split_headless_test.go）并当波修复 | 无净损失 |

### 经验存储
> 已写入 memory/tui-slimming-batch.md 并更新 MEMORY.md 索引。

### 改进建议
- **流程**：工作包里的测试名应先 grep 真名再写验证命令（M1 波 3 个 -run pattern 用了 plan 别名空跑）；"测试随标签走"翻转时必须给出 no-tags SKIP 证据（本批执行到位，写成纪律）。
- **工具**：gen_core_readme_index.py 补 tui 树 + test/ 分卷自检口径；TestProjectBoardWriteEndToEndFromTodoTool 资源隔离。
- **架构**：internal/startup 携 backend 四包的依赖倒置（infra/tui 与 infra/gui 共同的下一步收缩空间）；e2e 两条闭包台账欠账归 GUI 批收口。
