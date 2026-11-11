# TUI 瘦身实现方案（TUI 侧决议 1 落地 + mono 处置 + 侧栏看板）

日期：2026-11-11
状态：**方案，待确认后开 goal**
上游决议：[GUI 瘦身 plan.md](../2026-11-10-gui-slimming/plan.md) 决议 1（GUI/TUI 产物都不承载其他前端）、
决议 2（目标形态 frontends + hub + sessiond 分进程）；GUI 侧 M0-M6 阶段 1 已落地（提交 `4c796c8f`）。

## 设计目标

1. `seelex_tui.exe` 产物闭包从"根包全家桶（mono + headless + 全引擎）"收缩到
   "TUI + driver/port + contract"，对齐 GUI 产物已达成的事实。
2. **mono 处置**：根包全家桶构建退役——mono 单独放出去为 `infra/mono` 产品组合根
   （headless/backend 形态随之保留在 mono 产物里），根 `.` 不再承担任何产物。
3. **TUI 侧栏三看板**（瘦身完成后按本文字符画实施）：后台异步任务、子代理、队友（teammate）。
4. 把 GUI 侧已建好的基础设施全部复用：hostlink/localhub/proclive leaf、supervisorapp
   leaf 化、产品门禁模式、`SEELEX_*_BUILD_PACKAGE` 回滚变量模式。

## 非目标

- 不改 TUI 视觉/交互语义（侧栏看板是新增面，不算改既有面）。
- 不动 GUI 产物与 GUI 侧门禁（已验收冻结）。
- headless 不建独立产物：其 mono 形态随 mono 产物保留；split-headless 形态归
  无标签构建（= mono 产物）承担（见待确认 3）。
- M7 前端资产优化、M6 GUI Bridge 阶段 2：均决议不做/另开批，不在本方案。

## 当前基线（2026-11-11 实测）

| 指标 | 当前值 | 说明 |
|---|---:|---|
| `seelex_tui.exe` | 30,573,568 B（30.57 MiB） | 钩子真实产物（11-11） |
| TUI 产物构建源 | 根包 `.`，无标签（`build-dev.sh:356`） | 全家桶来源 |
| 根包 no-tags 闭包 | 183 个内部包，其中 133 个引擎包 | mono+headless+全引擎 |
| `./tui` 包自身 | 8 个内部包，引擎包仅 `kernel/event` 1 个 | **tui 本身近乎干净** |
| `./headless` 包 | 81 个引擎包 | no-tags entry 的大头污染 |
| `boot/frontendapp/entry`（no-tags） | 108 个内部包 | 含 tui(2)+headless+gui(2) |
| 看板渲染现状 | `goalteam.go` teamBoardLines（dto.TeamworkBoardView）、`tool_record_panel.go`、`live_events.go` liveWorkItemIndex（protocol.WorkItem） | 看板雏形已在，走 protocol/dto |

污染链（与 GUI 瘦身前同构，方向相反）：

```text
seelex_tui.exe（根包 no-tags）
 ├─ monoapp ──────────── 全引擎（133 包）
 └─ supervisorapp → entry(no-tags) → tui（干净）+ headless（81 引擎包）+ gui
```

## 领域归属与不变量

| 内容 | owner | TUI 的权限 |
|---|---|---|
| wire 契约（Snapshot/Event/WorkItem/TeamworkBoardView/ToolRecordReason…） | `contract/protocol`、`contract/dto` | 只读消费 |
| TUI 所需能力 | `driver/port` 窄端口 | 只折需要的格子 |
| bubbletea 生命周期/渲染/按键 | `tui` | 拥有 |
| hub/sessiond 拉起与收尾 | `boot/supervisorapp` | 经 ServeTUI 窄 API 复用 |
| mono 装配（bootstrap.Run、headless/backend 形态） | `infra/mono` | 不进 TUI 产物 |

必须始终成立的不变量：

1. TUI 产物闭包不包含 `application`、`backend`、`store`、`monoapp`、`hubapp`、
   `sessiondapp`、`headless`、`gui`。
2. `boot/frontendapp/entry` 的 `tui` 标签闭包不包含 gui/headless。
3. mono 产物（`infra/mono`，无标签）继续服务全部形态：mono GUI/headless/backend +
   split-headless；它是"全形态通用产物"，不受决议 1 约束（决议 1 只约束 GUI/TUI 产物）。
4. 根包 `.` 退役：仓库根不再有 main，"根=全家桶"的最后一块消失。
5. wire 类型只做同身份迁移，JSON 逐字不变（复用 GUI 侧 golden；TUI 消费的
   TeamworkBoardView/ToolRecordReason 等 contract 类型已有包内测试）。

## 产品标签矩阵（核心机制）

三标签三产物，entry 文件按标签门控（GUI 瘦身 M1 的镜像扩展）：

| 构建标签 | 产物 | 组合根 | split wired 清单 | mono 形态 |
|---|---|---|---|---|
| `gui,desktop,production` | seelex_gui.exe | `infra/gui`（已有） | [gui] | 无 |
| `tui`（新增） | seelex_tui.exe | `infra/tui`（新增） | [tui] | 无 |
| 无标签 | seelex.exe | `infra/mono`（新增，承接根包） | [headless] | 有（全部） |

entry 文件门控：

| 文件 | 现状 | 目标 |
|---|---|---|
| `split_frontend_gui.go` | `//go:build gui` | 不变 |
| `split_frontend_tui.go` / `tui_loop.go` / `split_tui_dependencies.go` | `//go:build !gui` | `//go:build tui` |
| `split_headless.go` | 无标签 | `//go:build !gui && !tui` |
| `split_frontend.go`（共享） | 无标签 | 不变；wired 清单与拒绝文案已按标签文件各自定义 |

配套事实：`TestSplitTUIDependenciesDegrade…` 等 entry 单测随被测函数走 `tui` 标签；
`test/split_frontend_process_test.go`（`!gui`，os.Args[0] 自调用走 SplitAttachTUI）改
`tui` 标签或改走显式 tag 构建的自调用（待确认 4）。

## 方案对比

### 方案 A：只加 `tui` 标签，产物仍从根包构建

TUI 产物闭包不变（mono 照样进来），只解决"产物语义"。**不够**——体积/闭包零收益。
作为过渡语义可用，不作为终态。

### 方案 B：产品标签矩阵 + infra/tui + infra/mono + tui contract-only（推荐）

| 维度 | 评价 |
|---|---|
| 耦合度 | 低：TUI 产物 = contract + driver/port + tui |
| 内聚性 | 高：三标签三产物，mono 归位 |
| 可测试性 | 高：门禁模式从 GUI 侧平移 |
| 实现成本 | 中：基础设施（leaf/supervisor/门禁模式）全部现成，比 GUI 侧省一半 |
| 体积收益 | 大：30.57 MiB → 预估 ≤12 MiB（无 wails/webview，bubbletea 轻；实测为准） |

### 方案 C：干掉 mono 构建（不保留）

headless/backend 失去唯一装配表（`backend` 形态本就只有 mono 有装配表），
用户能力净损失。除非确认 headless/backend 形态可弃，否则不选。

**推荐 B**。mono 放出去而非干掉——"干掉"的代价是砍能力，"放出去"的代价只是
一个新组合根目录（五步入口照抄，bootstrap.Run 唯一装配在 monoapp 不动）。

## 实现步骤

### M0：红测门禁 + 基线账本

| 文件 | 改动 |
|---|---|
| `test/runtime_topology_baseline_test.go` | 新增 `TestTUIClosureIsContractOnly`（`tui` 标签 allowlist，对齐 GUI 版）+ `TestTUIProductEntryHasNoSiblingFrontends`（目标 `./infra/tui`，禁 gui/headless/monoapp/hubapp/sessiondapp）+ supervisorapp 门禁扩展 `tui` 标签口径（禁 gui/headless）|
| `test/split_frontend_gate_test.go` | entry 门禁扩展：`tui` 标签闭包禁 gui/headless；`!gui&&!tui` 闭包禁 gui/tui |
| `docs/2026-11-11-tui-slimming/baseline.md` | 闭包/体积/文件面账本（口径同 GUI 侧） |

初始红：tui 闭包含 kernel/event；根包产物含 mono 全家桶；infra/tui 不存在。

### M1：产品标签矩阵落地

- entry 五个文件按矩阵改门控；wired 清单按标签文件定义（[tui] / [headless] / [gui] 已有）。
- 各产物拒绝文案对齐 D7（"本产物只包含 TUI；headless 请用通用 seelex（infra/mono 产物）…"）。
- entry 单测按标签分层（沿用 M1-GUI 的"测试随被测函数/标签走"纪律）。
- supervisorapp 门禁 `tui` 口径转绿。

### M2：supervisorapp 增加 ServeTUI

`boot/supervisorapp/tui.go`：`ServeTUI` 对齐 `ServeGUI`——只校验前端==tui、拓扑==split，
装配复用 `SplitServe`（不复制装配）。mono 产物不经它（mono 走 bootstrap）。

### M3：infra/tui + infra/mono 组合根 + 构建切换

- `infra/tui/main.go`：五步入口（BindFlags → Parse → pprof → 版本/诊断 → ServeTUI）；
  pprof 文件照抄 infra/gui 模式；`infra/tui/README.md`。
- `infra/mono/main.go`：承接根包 main.go 的完整路由（拓扑分流/诊断/版本），五步入口；
  `infra/mono/README.md`；**根包 main.go + main_pprof*.go 删除**。
- 构建切换（回滚变量同 GUI 模式）：
  - `build-dev.sh`：tui 目标 `.` → `${SEELEX_TUI_BUILD_PACKAGE:-./infra/tui}`；
    mono/seelex.exe 目标（若现有脚本不建则补）`${SEELEX_MONO_BUILD_PACKAGE:-./infra/mono}`；
  - `ci.yml`：tui 行 pkg 同步；`Makefile` release 布局核对四产物；
  - `build-jobs.sh` 注释同步。

### M4：tui contract-only（TUI 侧最重的内部改造）

唯一引擎包 `kernel/event` 出闭包。焦点：`tui/dependencies.go` 的 `EventReader`
返回 `event.Subscription`（kernel 活对象，doc 注释明确记录了"没有搬"的原因）。

- 推荐路线：对齐 GUI——`EventReader` 改 `port.Observations` 观察面
  （`Observe(ctx, port.ObservationOptions) (<-chan port.Push, error)` + Ack），
  `live_events.go`/`DriverClient` 的订阅/重放/replay-watermark 逻辑改吃 `port.Push`
  （GUI 双观察者测试已证明同一条板侧协议两种消费者都成立）。
- 兜底路线：allowlist 特例保留 `kernel/event`（活对象行为，非 wire 契约）——
  闭包门禁允许 9 包。**决策留给实施时按改动面实测选**：refactor 超过一个
  里程碑预算就落兜底路线并在方案登记。
- `hubclient` 同步出 tui 闭包（tui 经 deps 端口消费，不直接摸 client）。

### M5：TUI 侧栏三看板（瘦身完成后按字符画实施）

数据源全部走驱动端口（与 GUI 看板同源同形，注意力分层口径对齐
`teammate-glance-toolkind-batch` 批次）：

| 面板 | 端口 | 事件 | 现状 |
|---|---|---|---|
| 后台异步任务 | `ScheduledTaskActions`（+ 需要的读格） | `schedule.registered/fired` | 新增 |
| 子代理 | `Subagents`（SubagentLister，已有） | `subagent.changed` | 已有读面，补侧栏呈现 |
| 队友（teammate） | `WorkItemActions`（SessionLive/Page，GUI 同源） | `team.changed`/`teammate.tool.*` | teamBoardLines 已有，补注意力分层 |

### 侧栏字符画（M5 的设计锚点；实施时与现有气泡/面板布局融合）

```text
┌─ Seelex TUI ── 会话: sess-01 ▾ ───────────────────────────┬─ 侧栏 [F2 折叠] ─┐
│                                                          │ [1]后台 [2]代理   │
│  user │ 帮我把登录模块的测试补齐                            │ [3]队友          │
│  ──────────────────────────────────────────               │ ──────────────── │
│  agent│ 已派 2 个子代理并行处理                             │ ▸ 后台异步任务(2) │
│       │ ⟳ 子代理 patch-auth 45s                            │   ● 每日备份 02:14│
│       │ ✔ 子代理 explore  done 12s                         │   ○ 周报生成 排队 │
│       │                                                    │ ▸ 子代理(2)      │
│       │                                                    │   ⟳ patch 45s    │
│  ──────────────────────────────────────────               │   ✔ explore 12s  │
│  > 输入…（Tab 补全 / Ctrl+E 档位）                          │ ▸ 队友(3)        │
│                                                          │   🔔 reviewer    │
│                                                          │   · coder 空闲   │
└──────────────────────────────────────────────────────────┴──────────────────┘
```

- 侧栏默认展开、F2 折叠；三个面板 Tab 或数字键切换/共存（窄终端自动折叠为单面板轮换）。
- 注意力分层口径：🔔 提请注意 > ⟳ 运行中 > ✔ 完成 > · 空闲，与 GUI 看板同词表。
- 数据只经端口与事件，面板不自持业务状态（选中/折叠是本地视图态，对齐 TUI 现有纪律）。

## 测试策略

- 结构：tui 闭包 allowlist（tui 标签）、infra/tui 产物门禁、entry 三标签互斥、
  supervisorapp `tui` 口径、mono 退役（根包无 main）。
- 行为：`go test ./tui ./boot/...` 全绿；`TestSplitTUIDependenciesDegrade…` 随 `tui`
  标签绿；真进程链（`split_frontend_process_test`）按新标签跑通；hub/sessiond 级联不变。
- wire：复用 GUI 侧 golden（同一批 wire 类型）；`node --test`、`check_gui_ports.py`
  不受影响（GUI 面）。
- 构建：`gofmt -l .` / `go vet ./...` / 双标签 + tui 标签 build / `version-surface-check`。

## 体积验收

1. M1 后：entry `tui` 标签闭包无 gui/headless（门禁）。
2. M3 后：`./infra/tui`（tui 标签）闭包无 monoapp/hubapp/sessiondapp/headless/gui（门禁）。
3. M4 后：`./tui` allowlist 门禁绿（kernel/event 出或特例入档）。
4. 体积：目标 seelex_tui.exe ≤ 12 MiB（实测为准，先记基线再收紧；
   ratchet 纪律同 GUI：连续三次稳定构建后压阈值）。

## 文档更新

`tui/README.md`（依赖边界 + contract-only 事实）、`infra/tui/README.md`、
`infra/mono/README.md`、`boot/supervisorapp/README.md`（ServeTUI）、
`boot/frontendapp/entry/README.md`（三标签矩阵）、根包退役说明（README 入口导航）。

## 回滚方案

1. 每阶段独立验收，失败只回滚当前阶段。
2. `SEELEX_TUI_BUILD_PACKAGE=.` / `SEELEX_MONO_BUILD_PACKAGE=.` 回滚变量保留一个稳定期。
3. 根包 main 删除单独成 commit（回滚 = 恢复一个文件 + 构建目标指回）。
4. wire 零变化（golden 钉住），回滚无数据迁移。

## 实施前待确认

1. **mono 处置**：推荐"放出去"（infra/mono 承接，headless/backend 能力保留）。
   若确认"干掉"，headless/backend mono 形态随之弃用——需要你明确接受能力损失。
2. **后台异步任务的数据源**：本方案按"定时任务"设计（ScheduledTaskActions +
   schedule.* 事件）。如果你指的是"后台会话运行态"（后台跑着的多会话），
   M5 数据源换成 Residency/Catalog 运行态——一句话确认即可。
3. **看板批次**：按你的话"瘦身完了之后根据这个图设计"——M5（看板）独立于 M0-M4，
   瘦身验收后单独验收；本批可以先只跑 M0-M4。
4. **split-headless 归属**：归无标签构建（mono 产物），headless 不设独立产物——确认。
5. **test/split_frontend_process_test.go 的标签口径**：`!gui` 改 `tui` 后该测试需带
   `tui` 标签跑（CI 命令同步）——确认接受。
