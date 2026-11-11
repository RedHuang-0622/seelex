# 最终审查报告：TUI 瘦身 M0-M5 一批

日期: 2026-11-11 | 审查: 调度层（dev-goal L 阶段）| 变更事实源: agent-logs/{M0,M1,M2,M3a,M3b,M3c,M4,M5}/output.md + test-report.md + devgoal流程.md 执行记录

## 变更概览

| 波 | 范围 | 规模 | 设计模式 |
|---|---|---|---|
| M0 | test/ 双门禁文件 + baseline.md | +207 行测试 | 结构门禁（allowlist/禁区表/非空证明），先红 |
| M1 | entry 三标签矩阵 + compat 改名 + 4 测试标签 | 6+1 文件 | 每标签完整函数集（编译期互斥，镜像 gui 先例） |
| M2 | supervisorapp ServeTUI + boot 上报项收口 | +2 文件 | 逐字镜像 ServeGUI（三处语义替换） |
| M3a | infra/tui + infra/mono 组合根 | +8 文件 | 五步入口组合根（逐字迁移） |
| M3b | 构建切换 + 根包退役 + 门禁口径修正 | 3 删 + 9 改 | 回滚变量模式；台账只许收缩 |
| M3c | 图标链 + 路径引用 + 发布链收口 | +2 syso，7 改 1 删 | 资源链迁移（断言只收紧） |
| M4 | tui contract-only（路线 A） | 6 生产 + 5 测试 + README | Observations 观察面直连 wire 威权（零适配层） |
| M5 | 侧栏三看板 | +2 文件，10 改（22 文件 +832/-206） | 端口+事件喂数据、视图态本地、判据一处函数 |

批次合计（不含新增 infra 目录与 syso 二进制）：49 文件 +1447/-350。

## 审查结论

| 维度 | 状态 | 评分 | 备注 |
|------|:---:|:---:|------|
| 正确性 | ✅ | A | 每波先红后绿 + 调度层冻结亲验；端到端 wire 用例（真 hub 真协议）钉住事件流同源同序；全仓失败面 = 4 条 HEAD 既有红（worktree 逐条定性），本批零新增 |
| 可读性 | ✅ | A | sidebar.go 577 行全小函数、三档布局常量带注释；「为什么像却不并」与死亡条件注释纪律执行（M1 三标签集、M4 messageDeltaPayload）；README 索引随代码同步 |
| 架构 | ✅ | A | 依赖单向（tui 闭包 7 包 = allowlist 逐字）；per-tag 完整函数集编译期互斥；组合根五步入口零装配知识；观察面直连 contract/protocol 威权（kernel/event 出闭包、wire 逐字不变）；§8 交付带删除清单与结构钉住 |
| 安全性 | ✅ | A | 无 secrets/真实配置/本机路径泄漏；删除操作（根 main 三件套、根 syso）全部 git 可恢复、非用户数据、事前预警；M3b stash 事故透明上报 + 三重对账（stash 列表/文件面 107 条/并发批 36 文件完好）无损失 |
| 性能 | ✅ | A | 观察者一次注册+通道复用+慢消费者丢事件语义逐字保留；侧栏 3s 节拍复用既有节奏；seelex_tui.exe 29.16→6.54 MiB（**-78%**）；infra/tui 产物闭包 183→32 内部包 |
| 语言专项 | ✅ | A | `return nil, nil` 零命中；无新增可变包级状态（sidebarPages 为不可变数组、launchFlags 沿用既有入口模式）；无 for-range 取址 bug；go vet + 三标签 build 零告警；**-race 三并发敏感包（tui/entry/supervisorapp）实测零 DATA RACE** |

## 发现的问题

### 🚨 严重（0 个）

无。

### ⚠️ 警告（2 个）

1. **仓库级 `go test ./...` 非全绿（4 条 HEAD 既有红，非本批引入）**：Suggestions ×2（application/input、application/assembly/integration）+ e2e 依赖闭包台账 ×2（TestFacadeDependencyClosureRatchet / TestStoreDependencyClosureHasNoSeelexUpwardDependency——supervisorapp 门面闭包含未登记 internal/proclive，proclive import 在 HEAD 已存在，属 GUI 批 4c796c8f 台账欠账）。**处置建议**：GUI 批归属面收口（登记 allowlist 或拆依赖）；与本批合并互不阻塞。
2. **M5 两项产品语义待用户确认（已按 GUI 同源同形实现，非缺陷）**：① 任务页显示**全局任务登记表**（与 GUI 定时任务面板一致；若要"仅当前会话"需 schedule.list 加会话过滤格，涉 driver 契约）；② 跨会话 schedule 变更靠 3s 节拍兜底对账（≤3s 延迟；即时唤醒需板侧把 schedule 变更并入当前会话 runtime.changed 推流，车道外）。

### 💡 建议（3 个）

1. `TestProjectBoardWriteEndToEndFromTodoTool` 套件并行时资源竞争 flaky（单跑 PASS）——建议隔离端口/plugin 装载资源。
2. internal/startup 静态携带 backend/engine/plugin、backend/engine/skill、backend/limit/overlay、store/root（入选口依赖，GUI 产物同构）——已登记 baseline.md 已知偏差，建议后续依赖倒置批拆分（届时 infra/tui 闭包可进一步收缩）。
3. `scripts/gen_core_readme_index.py` 的 SETTLED_TREES 未含 tui 包（M5 手工维护索引）；test/ 分卷覆盖自检在该脚本下报红——脚本归属面收口。

## ✅ 亮点

- **体积 29.16 → 6.54 MiB（-78%）**，远超 ≤12 MiB 目标；产物闭包 183 → 32 内部包；./tui 闭包 7 包 = allowlist 逐字一致。
- **wire 逐字零变化**：kernel/event.Event 本就是 protocol.Event 同身份别名，M4 路线 A 直连威权、零适配层，端到端用例钉住。
- **门禁体系三层钉死**：闭包 allowlist（test/）、三标签互斥（test/）、产物亲属禁区（infra/tui）——全部先红后绿，M0 测试本体零改动转绿。
- **执行器纪律**：七波单车道零越界（唯一 lane 外改动 = 调度层亲自收口的 GUI 构建脚本 2 处）；M3b stash 事故自愈 + 透明上报 + 对账无损失。
- **并发批次隔离**：用户的 ToolKind 退役批全程零冲突；M5 及时发现并遵守判据退役（不复活分类图标）。

## 最终判断

- [x] ✅ **通过，可合并** —— 两个 ⚠️ 均为已登记的上报/后续批事项（HEAD 既有红不属本批；产品语义待确认项已按 GUI 口径实现且可用），不阻塞本批交付。全部改动**未 commit**，等待用户验收后决定提交节奏。
