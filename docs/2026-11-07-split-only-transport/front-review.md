# 前置审查报告（front-review）

日期：2026-11-07 ｜ 规模：深度 ｜ 裁决：全仓只留 split（mono 保留给 backend）

## 需求摘要

1. 修复 split 形态下**会话运行中用户输入在 GUI 重复出现**的 bug；
2. **全仓退役 mono 前端形态**（gui/headless/tui 的 mono 装配全删，`-topology=mono` 只留给 backend）；
3. 设计 headless/TUI + 探针 + **实机真 API** 的 split 流式事件通路验证方案并据此改进。

## 一、Bug 根因链（用户输入重复，按可能性排序）

前置事实：今天已有一次修复 `9f7dcb8a`（会话投影重复收敛——空白规范化内容网 + **空闲** pending 回声回收），但它**明确只在空闲态回收，运行中绝不按内容回收**——运行中正是它留出的口子，与"split 运行中复现"吻合。

### 根因 1（最贴合症状，前端收敛层）：运行中乐观行未被认领 + liveTurn 卡死

- 乐观回显：`gui/frontend/dist/client-state.js:581-604` `projectOptimisticSubmissions`——空闲提交投影成会话流用户行（`client:submit-*`），运行中提交投影成队列项。
- 认领判据只认 `client_msg_ids`（`client-state.js:543-560`）；按内容回收仅在 `!running && !liveTurn`（:561-568）。
- **liveTurn 卡死闭环**：split 的 conversation.chat 路径没有 raw `turn.started`（只有 host.deliver 发），liveTurn 只能由 message.added/delta 自举且 `input=""`；`textUserMatch`（:636-641）要求逐字节相等 → 恒 false → `durableTurnAcked`（:469-474）永不成立 → liveTurn 永不清 → **空闲回收也永不触发** → 乐观行永久残留。
- 悬停"这一轮还没有 LLM 回复"（`conversation-wheel.js:754`）印证：重复行是**没被权威收编的乐观/临时行**（reply_summary 为空的输入轮），不是持久行。

### 根因 2（解释"为什么只有 split"，后端身份丢失面）

client_msg_id 在 split 独有的四条丢失面（mono 全都没有）：

| 丢失面 | 位置 | 后果 |
|---|---|---|
| 持久崩溃队列重灌 | `contract/dto/queue_item.go:7-16` 无字段；`application/conversation/queue.go:166-205` `RecoverInputs` 用 `NewRequest(content)` | 晋升用户行必无 client_msg_ids，前端只能一对一正文认领 |
| host.deliver 路径 | `application/assembly/host_turn.go:15-19` 不带 ClientMsgIDs | 该路径只发 raw 帧，前端 liveTurn 自举缺输入 |
| 静态 client id | `driver/hubclient/workspace.go:333` `ClientMsgID: sessionID+":submit"` | 同会话所有提交共用一个 id，hub 幂等表可能把第二次同文提交当重放 |
| GUI 重新生成 id | `gui/driver_deps.go:1103-1120` `startTurn` 无视前端传入 id | 前端 client id 与后端断链 |

### 根因 3（raw 帧路径）：临时行删除依赖 request_id 对齐 + 逐字节比较

- `protocol.js:130-155`：`turn:X:user` 临时行删除要求 `message.added.request_id === X`；split raw 帧（`driver/boardview/boardview.go:141-157`）不带 request_id，两套 id 空间只有 host.deliver 保证相同。
- `textUserMatch` 逐字节 vs 今天 `normalizeText` 内容网——判据不同源（缺口 B）。

### 非根因（排除项）

hubclient `seen` 去重表（`driver/hubclient/client.go:91`）与 resubscribe replay 交叠**只丢不重**——不是重复来源，但是"事件丢失前置条件"的放大器（丢掉的帧要靠整份快照兜底，恰好把"client id 认领缺席"变成常态）。

### 红测方向（Bugfix 铁律：先红后绿）

1. 前端 node:test：running 中 message.added(user) 丢失/缺 client_ids → 全程只有一个用户行（现有 4+5 个回归用例全是"事件必达"场景，不覆盖）；
2. 前端：liveTurn 卡死（input 空）不得阻塞空闲回收；
3. Go rig（复用 `boot/split_frontend_gui_test.go:297` 骨架）：队列重灌/晋升后 client_msg_ids 仍在；同 sessiond 两条同文提交 → 权威用户行 === 2；
4. 前端：resubscribe 重放帧过 `rememberLiveTurnEvent` 不重置认领、不产生重复行；
5. 判据统一：textUserMatch 并入 normalizeText 内容网（同一判据一处函数，§8 纪律）。

## 二、mono 形态退役面（15 项处置清单）

**关键边界**：`boot/monoapp` **不能整包删除**——backend mono 的引擎装配（`app.go`，backend 在 split 下被点名拒绝，`entry/split_frontend.go:68-77`）和 `main.go` mono 分支仍活着。

| # | 对象 | 位置 | 处置 |
|---|---|---|---|
| 1 | mono GUI 启动链 | `boot/monoapp/frontend_gui.go`（全文件） | 删 |
| 2 | mono GUI 装配表 | `boot/monoapp/frontend_dependencies.go:11-49` | 删 |
| 3 | mono 观察者帧通道 + 判据 | `boot/monoapp/mono_observations.go` + test | 删 |
| 4 | mono 拨号边界 | `boot/monoapp/dial.go` | 删 |
| 5 | mono headless 装配表 | `frontend_dependencies.go:19-39` + `frontend.go:53-59` | 删 |
| 6 | 8 个 mono 形状适配器 | `boot/monoapp/mono_*_adapter.go`（约 700 行） | 删 |
| 7 | 适配器形状门禁 | `test/mono_adapter_shape_test.go` | 删 |
| 8 | mono-only 宽面台账 | `driver/hubclient/mono_only.go` + `test/driver_policy_workspace_mono_only_test.go` | 删（**前提**：同批裁决 `driver/port` 四个宽接口与 `test/driver_ports_grade_test.go:104-150` 定级；先删台账会制造"台账说没有、声明还在"） |
| 9 | mono 分发判据 | `frontend.go:79-85` + `frontend_test.go:38-46` | 改：拒绝面扩为 tui/gui/headless，只放行 backend |
| 10 | TUI 驱动形态入口（错住在 monoapp） | `frontend_tui.go:50-65` → `boot/frontendapp_compat_nogui.go:14` | **迁移**到 frontendapp/entry（3 个 split 判据在用，不是删） |
| 11 | live 冒烟的 GUI 桥装配 | `test/scheduled_task_live_smoke_test.go:54`、`test/tool_full_chain_live_test.go:84` | 改走 `gui.DriverDependencies`（split 端口） |
| 12 | 过时 mono 注释 | `gui/dependencies.go:183,241`、`gui/run_wails.go:80`、`main.go:60-65` | 改 |
| 13 | 文档 | `boot/README.md:31,34`、`boot/monoapp/README.md`、`boot/sessiondapp/README.md:16-17,34`、`boot/frontendapp/README.md:5,11`、`entry/README.md:10` | 改写 |
| 14 | **保留**（backend mono 生存面） | `boot/monoapp/app.go`、frontend.go backend 分支、`consoleDependencies:41-47`、`console/`、`shared/topology.go`、`internal/startup/flags.go:64-70`、`monoapp_compat.go`、`topology_compat.go`、`main.go:74-79` | 留 |
| 15 | **保留**（split/共享面） | `boot/{frontendapp*,hubapp*,sessiondapp*,supervisorapp*}`、`split_*_test.go` 四件、`test/tui_mono_legacy_gate_test.go`、`gui/`（除注释）、`tui/`、`headless/` | 留 |

## 依赖分析

- 上游：`main.go` 拓扑分流 → `monoapp.Run` / `supervisorapp.SplitServe`；mono GUI 链（删）与 split GUI 链（留：`main.go:66-72` → `SplitServe` → `entry.PreflightSplitFrontend` → `SplitAttachGUI` → `gui.DriverDependencies` → `gui.Run`）在 main.go 分叉，互不纠缠。
- 下游：mono 适配器唯一消费方是 `GUIDependencies`（删）；`hubclient/mono_only.go` 唯一消费方是负向判据测试（同生共死）；live 冒烟测试依赖 `monoapp.GUIDependencies`（改走 split 端口）。
- 循环依赖：无新增风险；退役是纯删除 + 一处迁移 + 判据翻转。

## 风险预估

| 风险 | 概率 | 严重度 | 缓解 |
|---|---|---|---|
| mono 退役与 bug 修复混在一个 commit，回滚困难 | 高 | 中 | 分批：bug 修复（红→绿）先行独立 commit，退役按删除清单分 2-3 个 commit |
| `driver/port` 宽接口四组去留未裁决就删台账 | 中 | 中 | O 阶段把宽接口裁决列为显式决策点 |
| 修前端收敛判据时破坏今天 `9f7dcb8a` 刚钉的 4 个回归用例 | 中 | 高 | 红测先跑既有 duplicate-convergence 回归套件，改判据必须让新旧用例同绿 |
| 删 mono 后 `test/plugin_curated_runtime_test.go:201-208`（源码读 app.go）与 `e2e` 门禁参照点失效 | 低 | 低 | 清单第 14 项保留 app.go，断言应仍成立；跑门禁确认 |
| 实机真 API 验证烧账号配额 | 确定 | 低 | 探针脚本限定小回合数，环境变量自查后 skip 的族已有惯例 |

## 建议方案

低耦合路径：**先修 bug、再退役、最后实机验证**——
1. **批次 A（bug）**：前端收敛层统一判据（内容网 + liveTurn 卡死解除）红→绿；后端 client_msg_id 贯通（dto.QueueItem 补字段 → RecoverInputs/host_turn 携带）作为第二红测；契约变更走 §9 门禁。
2. **批次 B（退役）**：按删除清单 1-13 执行，10 是迁移、8 需先裁决宽接口；每批跑 `go build ./...` + `go test ./boot/... ./test/ -count=1` + 结构门禁。
3. **批次 C（实机验证）**：headless/TUI 驱动 + 探针（hub_debug_rpc、PushCap/Dropped 读数、hub debug endpoint）压流式 delta，观察 gap/重拉/重复投递，据数据回改收敛层参数（QueueCap、回收时机）。
