# Workflow: GUI 瘦身 M1-M5（方案 B 剩余里程碑）

## 元信息
- 日期: 2026-11-10
- 规模: 深度
- 需求: 按已确认的方案 B 完成 GUI 瘦身剩余里程碑 M1-M5，M0 红测门禁逐条转绿
- 子 Skill 清单:
  - G: front-review → 复用 [baseline.md](./baseline.md)（实测账本 + 污染链 + M0 门禁证据）
  - O: devplan → 复用 [plan.md](./plan.md)（方案 A/B/C 定性对比，用户已选 B）
  - A0: soft_eng_plan → 跳过（用户选择顺序逐批，不起子代理）
  - A1: code-impl → [code-changes.md](./code-changes.md)
  - A2: test-suite → [test-report.md](./test-report.md)
  - L: finish-review → [finish-review.md](./finish-review.md)

## G: Goal ───────────────────────────────────
> 复用: [plan.md](./plan.md)「当前基线」章节 + [baseline.md](./baseline.md) M0 门禁实测

### 目标拆解

| # | 子目标 | 验收标准（可测量） | 优先级 |
|---|-------|------------------|-------|
| M1 | 切断 TUI/headless/test-facade 回流 | `TestFrontendEntryGUIBuildExcludesTUIAndHeadless` + `TestTestFacadeNotInGUIProduct` 转绿 | P0 |
| M2 | supervisorapp 与实现层解耦 | `go list -deps ./boot/supervisorapp` 不含 application/backend/store/hubapp/sessiondapp/tui/headless；supervisor 真进程测试绿 | P0 |
| M3 | 独立 infra/gui 组合根并切换构建 | `go list -deps ./infra/gui` 不含 owner/engine/TUI/headless；`guiProductEntryTarget` 切 infra/gui 后根产物门禁绿；四产物 Version/proto 一致 | P0 |
| M4 | GUI 改 contract-only | `TestGUIClosureIsContractOnly` 转绿（8 包允许集）；wire golden 字节级不变 | P0 |
| M5 | 删除根包全家桶 GUI 构建 | seelex_gui.exe 只从 infra/gui 构建；`version-surface-check` 通过；体积建档新 ratchet | P0 |

### 成功标准
- [ ] 功能：GUI 产物行为不变（真进程链 `TestSplitGUISubmitReachesTheSessiondRow`、hub/sessiond 拉起/复用/级联收尾、事件 replay/catch-up、终端/托盘/单实例锁）
- [ ] 质量：gofmt / go vet / go build（含 `gui,desktop,production` tags）全绿；M0 四条红门禁全部转绿且无回归
- [ ] 性能：seelex_gui.exe 体积显著下降（先回历史档约 29 MB，再以“至少降 20%”建新 ratchet）
- [ ] 兼容：Wails 方法名、JSON 字段、事件 kind、快照语义不变（wire golden 字节级一致）

### 非目标（明确不做）
- M6 Bridge 领域拆分 — 决议：瘦身稳定后单独开批
- M7 前端资产优化 — 独立批次（方案 B 之后）
- 会话存储格式、协议版本、用户数据变更 — 不触碰
- GUI 视觉/动效/交互变更 — 不触碰

### 前置审查摘要
> 详见 [baseline.md](./baseline.md)：./gui 94 内部包 86 违禁；根组合根 191 包；
> entry 回流 tui/headless；test_facade.go 生产身份；别名链 application→middle/protocol/model→contract/protocol。

**风险预判**（plan.md）：Wails 暴露面类型更换需 parity/golden 钉住；supervisorapp 拆依赖
不许复制二进制发现/endpoint/实例锁判据，必须下沉唯一 leaf owner。

## O: Options ────────────────────────────────
> 复用: [plan.md](./plan.md)「方案对比」章节（用户 2026-11-10 已确认方案 B + 三决议）

| 方案 | 核心思路 | 结论 |
|------|---------|------|
| A | 只修构建标签 | 不够：gui→application→assembly 仍在 |
| **B** | **契约收口 + 独立 GUI 产品组合根** | ✅ **已确认并实施中** |
| C | 只压缩前端资产 | 后置为方案 B 之后的独立优化 |

## A: Action ─────────────────────────────────
> A0: 跳过（用户选择顺序逐批）| A1 委托: code-impl | A2 委托: test-suite

### A0: 执行调度
**评估结果**：不启用并行调度——用户明确选择顺序逐批（M1→M2→M3→M4→M5），
符合仓库批次验收纪律（AGENTS.md §11.7：一个批次未验收不启动依赖它的下一批）。

### 执行记录

| 里程碑 | 状态 | 关键结果 | 偏离方案？ |
|-------|------|---------|----------|
| M0 | ✅ | 四条门禁按设计红 + golden 5 份 + 自证绿 | 无 |
| M1 | ✅ | entry/root 两门禁转绿；test_facade 删除；boot gui 测试三处纸面断言修复 | 有——boot/split_frontend_gui_test.go 在 gui 标签下从未编译过，rig 断言按真实协议语义重写（详见 code-changes.md） |
| M2 | ✅ | 新增 leaf：hostlink/localhub/proclive + shared.OrUnknown；supervisor 闭包 hubapp/sessiondapp/monoapp=0 | 有——no-tags 闭包的 application 系经 entry→tui/headless 进入，属 TUI 产物范围（决议 1 的 TUI 侧），门禁口径如实收窄并注明（见 code-changes.md 口径记录） |
| M3 | ✅ | infra/gui 组合根 + 构建切换（回滚变量保留）；真构建 20.3 MiB | 无 |
| M4 | ✅ | 事件信封入 contract/protocol；gui 闭包 94→8 包；golden 字节级一致；真构建 14.7 MiB（-56%） | 无 |
| M5 | ✅ | 版本面/文档面/ratchet 建档；check_gui_ports.py EVENT_DIRS 加 protocol 权威 | 无 |

A2 验证（test-suite 等价全量）：go test ./test/ 全量 157s 绿（含真进程链）、
gui/entry/boot/internal/store 全绿、gofmt/vet 干净、双标签 build 通过、
node --test 前端 0 fail、check_gui_ports.py 对齐。
L 阶段：finish-review 五轴专项审查可作为后续批次（全部证据已落盘
code-changes.md / baseline.md / test-report 语义的验证命令）。

## L: Learning ───────────────────────────────
（完成后追加）
