# 目标草案（Goal Draft）：GUI 依赖剪枝与体积收敛

> 状态：草案（已通过 plan 审查 + 代码事实核验），等用户 Gate 确认后生效。
> 事实源：[plan.md](../plan.md)；本文是该 plan 的 GOAL 方法论调度草案。
> 生成方式：分段生成（本目录 `segments/00..06`），逐段验收后合并为本文。

## 0. plan 审查结论（先行提交给用户）

### 0.1 已核验为真的代码事实

| plan 描述 | 核验结果 |
|---|---|
| `internal/startup` 同时拥有 flag、路径、Plugin、bootseed、`store/root` | ✅ 存在 `flags.go / paths.go / plugins.go / exe.go / sessiond_binary.go / modes.go / deepseek_key.go` |
| 根入口 `main.go -> boot/monoapp -> supervisorapp` | ✅ `main.go:11-15` 直接 import `boot/monoapp` + `internal/startup` + `boot/supervisorapp` |
| `gui` 生产面 import `application` 的四个文件 | ✅ `gui/bridge.go / view_stream.go / driver_deps.go / shutdown.go`（test 文件另有约 20 处，是测试专用，不算生产闭包） |
| `boot/frontendapp/entry` 五文件污染 | ✅ 文件名全部吻合；`split_frontend_tui.go` 已带 `!gui` tag，`split_frontend_gui.go` 已带 `gui` tag |

### 0.2 审查发现的问题（实施时必须处理）

| # | 问题 | 严重度 | 处理 |
|---|---|---|---|
| R1 | `AGENTS.md`/`MEMORY.md` 写的装配归属是 `wiring/config`、`wiring/bootstrap`，但仓库**不存在 `wiring/` 目录**；plan 按 `internal/startup`、`boot` 写，与代码一致 | 中（文档漂移） | goal 以代码事实为准（`internal/startup` / `boot`）；M6 顺手登记"AGENTS.md 文档漂移修正"为一次性工作项，不在本方案 M0-M5 中展开 |
| R2 | M1 的新包表未覆盖 `internal/startup` 里已存在的 `exe.go`、`modes.go`、`deepseek_key.go` 的归属 | 中 | `exe.go`→`startup/launch`；`modes.go`→`startup/flags`（词法解析）；`deepseek_key.go` 只依赖 yaml+os，落在 `startup/enginepaths` 兄弟新包 `startup/pluginconfig` 的邻位——M1 批次内显式落库并写入 README，禁止无人认领 |
| R3 | M0 红灯门禁测试**长期红**会让 `go test ./...` 在批次 1 期间持续失败，污染并行批次的测试信号 | 中高 | 见 06（预算）：门禁测试默认 skip（`SEELEX_DEP_GATE=1` 才执行）；A 子代理在批次 1 验收时显式跑红→绿记录；M1/M2 全绿后该变量进入 CI 恒开 |
| R4 | M2 文件清单漏了无 tag 的 `split_frontend.go`（它是 split 装配的唯一入口，gui/!gui 共用） | 低 | M2 实施时先核 `split_frontend.go` 的 import：若它仅经由带 tag 文件触达 tui/headless 则不动；否则它也必须按 tag 拆分。此判断写进 C 代理任务包 |
| R5 | `gui/*_test.go` 大量 import `application/assembly`、`application/admin` 等（`gui/dependencies_test.go`、`tool_full_chain_test.go`） | 低 | M4 范围**只动生产面**（bridge/view_stream/driver_deps/shutdown 城 4 文件）；测试文件允许继续依赖 application，否则范围膨胀。goal 显式声明 |
| R6 | M3 `ProcessAlive` 若在 `store/root` 已有实现，迁 `internal/process` 必须是**搬家**不是第二份（AGENTS §8 单一实现） | 低 | D 代理任务包写明：调用方全部改指新位置，`store/root` 旧导出一层 alias + 删除里程碑 |
| R7 | plan 的"变异自证"要求向 GUI 可达文件临时插入 import | 低 | 用 git 回滚做变异（非手工删），A 代理提交流程：加 import → 跑红 → `git checkout` 恢复 → 跑绿；产出双向日志 |

### 0.3 范围（做什么）

1. 按 plan §3 目标依赖图，把 GUI（`-tags "gui,desktop,production"`）闭包收敛到：`boot/supervisorapp-lite -> boot/frontendapp/entry/gui -> gui -> driver/hubclient, driver/port, contract/*, kernel/event, driver/hubhost, internal/hubstate, startup/flags, startup/launch`。
2. 五条污染路径逐条剪断（root 分支、startup 重型依赖、entry 标签、supervisor 运输依赖、gui application 门面）。
3. 建立 `go list -deps` 结构门禁 + ratchet，先红后绿，只许下降。
4. 记录体积与闭包前后对照；GUI 体积目标 33.15 → 24-27 MiB。

### 0.4 不做事项（边界）

1. **不动 sessiond/hub 的任何依赖**：sessiond 保留 Store、Engine、Tool、MCP、Plugin、团队执行面——这是本方案的立足点，不是可选项。
2. **不改任何用户可见行为**：`--version`、`--diagnose`、split 启动复用 hub、单前端关闭不级联、退出顺序 sessiond→frontend→hub，逐字兼容。
3. **不删 git 历史里的第二实现**：M1-M5 各自独立 commit，可单独回滚；回滚只针对最后一批，不复活旧实现。
4. **不动 `gui/*_test.go` 的 application 依赖**（见 R5）。
5. **不做方案 B（`cmd/gui` 独立入口）**：等 A 完成后另行评审。
6. **不做 linker 参数调优**（方案 C 已否决）。
7. **不 commit/push/clean/reset/rebuild/release**：由用户决定；子代理一律禁止。
8. **不碰 `.seelex/`、`config/`、`dist/` 用户数据**；无任何清理类操作。
9. **不修正 `wiring/*` 文档漂移之外的历史架构文档**（见 R1，属于附带登记，不展开）。
## 1. M0-M6 依赖图与批次划分

### 1.1 里程碑 DAG

```text
M0 ──┬──> M1 ──┬──> M5 ──> M6
     ├──> M2 ──┘  (M5 还依赖 M3-lite 与 M4 的接线前提)
     └──> M3 ──┬──> M5
             M4 ──┘
```

线性表达：`M0 → {M1, M2} → {M3, M4} → M5 → M6`。M3 与 M4 互不依赖；M5 依赖 M1 + M3 全绿（M4 可并行收尾，最终接线归 F 批次）。

### 1.2 里程碑 → 领域归属 → 边界

| 里程碑 | 领域 | 独占文件面 | 上游依赖 | 下游 |
|---|---|---|---|---|
| M0 | 门禁/质检（安检门） | `test/gui_dependency_budget_test.go`、`docs/2026-11-06-gui-dependency-pruning/baseline*` | 无 | 所有 |
| M1 | startup（配电箱） | `internal/startup/**` | 无 | M3、M5 |
| M2 | frontendapp/entry（大门） | `boot/frontendapp/entry/**` | 无 | M3、M5 |
| M3 | supervisorapp（司机长）+ hubstate + hubhost | `boot/supervisorapp/**`、`boot/hubapp/**`、`boot/sessiondapp/hostsock.go`、`internal/hubstate/**`（新）、`driver/hubhost/**`（新）、`internal/process/**`（若迁 ProcessAlive） | M1、M2 | M5 |
| M4 | gui（驾驶舱） | `gui/**`（仅 4 个生产文件 + 类型 import 映射） | 无硬依赖（可与 M1-M3 并行，排在批次 2 只为避开 M2 的 entry 面） | M5 |
| M5 | 根入口（总装台） | 仓库根 `main*.go` | M1、M3、M4 | M6 |
| M6 | 收口（根 Agent） | M1-M5 遗留 alias、README、最终报告 | 全部 | — |

### 1.3 可并行且不冲突的工作项

| 并行组 | 成员 | 冲突核验 |
|---|---|---|
| 组 P1 | M1（B）、M2（C） | B 只写 `internal/startup`，C 只写 `boot/frontendapp/entry`，零交集；共同触达面是"闭包结果"，由 M0 门禁统一裁判 |
| 组 P2 | M3（D）、M4（E） | D 面 `boot/{supervisor,hub,sessiondapp} + internal/hubstate + driver/hubhost` 与 E 面 `gui/**` 零交集 |
| 组 P3 | M4（E）可与批次 1 尾部并行（备选） | E 只动 `gui/**`，与 B/C 无文件交集；但为简化验收序，默认仍排批次 2 |
| 不可并行 | M5（F） | 触达 `main*.go` + 最终接线，与所有批次有瓜葛；单独排 |
| 组内例外 | M0（A） | A 先落红基准（默认 skip，不牺牲 CI），随后在批首串行收尾验收 |

### 1.4 批次划分（子代理派遣）

```text
批次 0（根 Agent，前置）
  └─ 用户 Gate 确认 goal → 记录基线分支与当前 git 状态（不代用户 commit）

批次 1（最多 3 路并行：A | B | C）
  A: M0 门禁测试 + 基线记录（先落红基准文件，验收时展示红→绿与变异自证）
  B: M1 startup 拆分包（flags/launch/pluginconfig/enginepaths）
  C: M2 entry 标签隔离（TUI/headless 移出 GUI 闭包）
  共同禁令：不改 main.go；不删旧 alias；不改 gui/**；不动 sessiond/hub 依赖

批次 2（批次 1 验收后，2 路并行：D | E）
  D: M3 hubstate + hubhost + supervisor-lite + 启动常量下沉
  E: M4 gui 类型来源映射（4 个生产文件 import/限定名替换）
  共同禁令：host transport 只能有一份实现；E 不复制功能函数；D 不在 store/root 留第二份

批次 3（批次 2 验收后串行）
  F: M5 纯 GUI 入口（main_serve_gui.go / main_serve_default.go）
  根 Agent: M6 收口（alias 清理、README、最终体积/闭包对照报告）

每批之后由根 Agent 冻结验收（§2.4 门禁清单），未验收不派下一批。
```

### 1.5 目标依赖形状（改后）

```text
main GUI entry
  -> main_serve_gui.go (tag: gui)
       -> boot/supervisorapp (lite)
            -> boot/frontendapp/entry/gui (tag: gui)
                 -> gui
                      -> driver/hubclient, driver/port
                      -> contract/*, kernel/event
                      -> Wails / systray / driver/*
            -> internal/hubstate, driver/hubhost
            -> internal/startup/flags, internal/startup/launch
```

禁止边（写进门禁，命中即红）同 plan §11。
## 2. 工期安排、里程碑与验收门禁

### 2.1 工期与里程碑（单人 Agent 编排，按"批次验收日"计）

| 批次 | 里程碑 | 内容 | 预计工期 | 里程碑标志 |
|---|---|---|---|---|
| 0 | Gate | 用户确认 goal 草案 | 0.5 天 | goal-draft.md 定稿 |
| 1 | M0-M2 | 门禁落红基线；startup 拆包；entry 隔离 | 1.5-2 天 | 红基准文件 + 红→绿日志落盘 |
| 2 | M3-M4 | supervisor-lite + hubstate/hubhost；gui 类型映射 | 1-1.5 天 | supervisor-lite 闭包绿 + gui import 离开 application |
| 3 | M5-M6 | 纯 GUI 入口；收口清理 | 1-1.5 天 | 门禁恒绿 + 最终体积≤27 MiB + ratchet 写死 |
| 总计 | | | **3.5-5 个工作日** | |

关键路径：`M0 → M1 → M3 → M5 → M6`（M2、M4 为并行约等于旁路，各自 float ≥ 0）。

### 2.2 每批验收门禁（逐项可执行）

| 批次 | 结构门禁（必须零命中） | 行为门禁 | 交付证据 |
|---|---|---|---|
| 1 | `go list -deps -tags "gui,desktop,production" .`：M0 红基准生效（skip 态），记录基线数字以验证后续只降不升 | `go build ./...`、`go vet ./...`、`go test ./internal/startup/... ./boot/frontendapp/... -count=1` | 首红日志、变异自证双向日志、`go list` 前后差异、未触碰文件清单 |
| 2 | 上述闭包中不再出现 `boot/sessiondapp`、`boot/hubapp`、`application/*`（白名单除外）、`backend/`、`store/`、`tui`、`headless`、`charmbracelet/` | `go test ./gui ./driver/hubclient ./application/hub/server -count=1`；`go test -tags "gui,desktop,production" ./boot ./boot/supervisorapp -count=1`；`go test ./test -run "Split\|Frontend\|Residency\|Shutdown" -count=1` | 删除/搬家清单（文件:行 → 唯一位置）、闭包快照、体积记录 |
| 3 | 闭包零禁止前缀 + 包数/体积不高于 ratchet（写死数字进测试） | `go build -tags "gui,desktop,production" ./...`；GUI 产物构建 + `--version`、`--diagnose`、split 复用 hub、单前端关闭、退出顺序 | 最终对照表（747→? 包、33.15→? MiB）、README 更新 diff、alias 归零统计 |

### 2.3 ratchet 数值（只降不升，违者门禁红）

| 指标 | M2 验收后 | M4 验收后 | M6 最终 |
|---|---|---|---|
| GUI 总依赖包 | ≤700 | ≤600 | ≤500 |
| 本仓库包 | ≤170 | ≤130 | ≤90 |
| backend / store 包 | ≤47/≤18 | 0 | 0 |
| application 实现包 | ≤54 | ≤2 | ≤2 |
| tui/headless 包 | 0 | 0 | 0 |
| stripped GUI 体积 | ≤32 | ≤30 | 24-27 MiB |

### 2.4 批次冻结验收流程（根 Agent，每批执行）

1. `git status` + `git diff --stat`：核对文件面不越锁表（§1.5）；
2. 跑该批结构门禁 + 行为门禁命令（2.2）；
3. 检查子代理交付证据（红日志、差异、删除清单）与非触碰文件清单；
4. 记录批次验收结论到本目录 `batch-log.md`；通过后派下一批；
5. 任何一项不过 → 停止派遣，回 05（风险表）对应预案，不越批推进。

### 2.5 M0 红基准的时序语义（重要）

- A 代理落盘的 `test/gui_dependency_budget_test.go` 默认 `t.Skip`（环境变量 `SEELEX_DEP_GATE=1` 才执行），保证批次 1 期间 `go test ./...` 不因未来里程碑未完成而常红；
- 批次 1 验收时根 Agent 显式 `SEELEX_DEP_GATE=1 go test ./test -run TestGuiDependencyBudget`，记录**当下红**（TUI/backend 命中）作为"先红"证据；
- M1/M2 转绿后，批次 3 验收官把该变量改为 CI 恒开（同文件改 skip 条件），ratchet 定格。
## 3. 领域寓言与领域模型

每个寓言都必须能按末尾"验收"逐字执行——寓言不是比喻装饰，是给低参模型的执行脚本。

### 3.1 领域一：`internal/startup` ——「配电箱」

**寓言**：startup 是整栋楼的配电箱。里面原本塞了一台备用发电机（enginepaths 拉着的 bootseed、store/root 锁、Plugin 探测）。GUI 只是来借一个插头（BindFlags），却被迫把整台发电机扛走。改法：把配电箱分层——`flags` 只装开关面板，`launch` 只装钥匙挂钩，`pluginconfig`/`enginepaths` 是真正的发电机间。借插头的人从此只走到开关面板那层。

**领域模型**：

```text
startup/flags     : Flags struct{...}; BindFlags(*flag.FlagSet); TopologyExplicit(f) ; 依赖 flag/time/buildinfo
startup/launch    : FrontendMode 词法; GUIAppearancePath(); ExePath(); ResolveSessiondBinary(); SessiondRoleWin 常量 ; 依赖 stdlib/contract
startup/pluginconfig : PluginRootChain; 权限配置读取 ; 依赖 backend/engine/plugin（sessiond 侧才允许）
startup/enginepaths  : RuntimeLimitsPath; 数据根锁; bootseed ; 依赖 backend/store（同上）
startup（旧根）    : 仅一层同身份 alias，登记删除里程碑
```

**验收（执行命令）**：

```text
go build ./...
go vet ./...
go test ./internal/startup/... -count=1
go list -deps -tags "gui,desktop,production" . | findstr /C:"seelex/backend/" /C:"seelex/store/" /C:"internal/bootseed" ; echo %ERRORLEVEL%  ;  期望：1（零命中）
旧导出 alias 调用方清单非空且全部指向新包（grep internal/startup 使用点）
```

### 3.2 领域二：`boot/frontendapp/entry` ——「三扇大门」

**寓言**：entry 是剧院的检票口，背后有三扇门：gui、tui、headless。原来的问题是三扇门都没挂牌建筑图上（文件无 build tag），以至于修建 gui 大厅的图纸（GUI 构建闭包）被迫连侧门和员工通道（tui、headless）一起买下来。改法：每扇门挂上牌子（`//go:build gui` / `//go:build !gui`），无 tag 的公共走廊（`split_frontend.go`）必须检查只通往这三扇门本身，不能直通后台（不直连 tui 依赖）。

**领域模型**：

```text
split_frontend.go        : split 装配公共轴（无 tag；不得直 import tui/headless，间接经由带 tag 文件）
split_frontend_gui.go    : //go:build gui   → 只 import gui + 扩展；GUI 的 splitWiredFrontends = {"gui"}
split_frontend_tui.go    : //go:build !gui  → tui 分支（已合规，核对为准）
split_tui_dependencies.go: //go:build !gui  （M2 新加 tag）
tui_loop.go              : //go:build !gui  （M2 新加 tag）
split_headless.go        : 从 entry 中改为 headless 产品专属文件（进 !gui 或独立 headless tag 面）
test_facade.go           : 迁 _test.go（不进任何生产二进制）
产品语义                 : GUI 产物对 -frontend=tui/headless 返回"本产物不含"错误，不静默
```

**验收**：

```text
go list -deps -tags "gui,desktop,production" . | findstr /C:"seelex/tui" /C:"seelex/headless" /C:"charmbracelet/" ; 期望退出码 1
go test -tags "gui,desktop,production" ./boot/frontendapp/... -count=1 全绿
go test ./test -run "Split|Frontend" -count=1 全绿
GUI 下 -frontend=tui → 退出码非 0 且文案含"本产物不含"（用例断言）
```

### 3.3 领域三：`boot/supervisorapp` ——「司机长」

**寓言**：司机长只带三样东西：钥匙串（hubstate：hub 在哪、别重复点火）、对讲机（hubhost：和 sessiond 说话的线路）、路线图（launch 的 sessiond 二进制定位）。原状是司机长的兜里被塞进了整台发动机（hubapp 的 hub 服务端 + sessiondapp 的整个装配）。改法：发动机留给专人（sessiond 进程、hub 进程），司机长兜里只剩钥匙串和对讲机。

**领域模型**：

```text
internal/hubstate : HubEndpoint{Read,Write,Remove}; DefaultHubStateDir(); DeriveInstallID(); InstanceLock + 平台实现
                    ErrHubAlreadyRunning; ErrHubEndpointMissing      ; 依赖 stdlib/os
driver/hubhost    : JSONL host transport（hello/call/Respond/inbound/drain/kill）；依赖 stdlib + contract/hub + internal/hubwire
boot/hubapp       : 只保留同身份 alias（转发 internal/hubstate），登记删除里程碑
boot/sessiondapp  : 消费 driver/hubhost；hostsock.go 代码搬家（唯一实现）
internal/process  : ProcessAlive（若 store/root 已有实现则是"搬家"，调用方全改）
常量下沉          : SessiondRoleSession → contract/hub 或 startup/launch; RoleOrUnknown → internal/buildinfo
```

**验收**：

```text
go list -deps . 中 boot/supervisorapp 的传递闭包不含 seelex/boot/sessiondapp、seelex/boot/hubapp、application/、backend/、store/
go test ./boot/... -count=1（含 pipe_close 用例）全绿
hubstate/hubhost 各自包测试全绿；`grep -r "ProcessAlive" store` 结果为 alias 后仍然一层转发或归零
--diagnose 实测输出与改前逐字一致（快照对照）
```

### 3.4 领域四：`gui` ——「驾驶舱」

**寓言**：GUI 是客机驾驶舱。驾驶舱只需要仪表盘指针（contract/protocol、kernel/event、contract/dto）和一根连到地面站的通话线（driver/*）。原状是驾驶舱里装了全套地面站的油箱、泵和发动机维修间（application/assembly → backend → store）。改法：把指针接到真正的仪表（契约叶包），把油箱留在地面站。**注意**：指针本来就和真仪表是同一根管子（现有 application.* 类型是 alias），接线员（M4/E 代理）只拧螺丝换管件，绝不熔铸新指针（不造第二个 DTO）。

**领域模型**：

```text
生产面只剩 4 个 import-application 文件：bridge.go, view_stream.go, driver_deps.go, shutdown.go
映射（限定名替换，零行为变化）：
  application.Event*/EventKind/Subscription/ReplayResult → kernel/event
  application.Snapshot/SessionSnapshot/SessionInfo/Message/PerfStats/Tool → contract/protocol
  application.Account*/Suggestion/PromptLayer/SearchResult/AccountWindowPresets/AccountRoles → contract/dto
  application.FilterInputSuggestions → application/input（唯一允许的非契约 application 叶包）
  观测文本按需 → application/observability（可选白名单）
测试面（*_test.go）不受限：仍可 import application 全树（R5）
```

**验收**：

```text
go list -deps -tags "gui,desktop,production" . 的 application/ 命中仅 {application/input}（+可选 observability）
go test ./gui -count=1 全绿; Wails 前端 wire 不变（JSON 字段快照零 diff）
新类型限定名检查：`grep -rn "application\." gui/*.go`（非 _test）仅 application/input|observability 白名单
```

### 3.5 领域五：`门禁与根入口` ——「安检门 + 总装台」

**寓言**：M0 的门禁是最诚实也最笨的安检门：它只认名单（禁止前缀名单 + 允许名单 + 数额上限 ratchet）。笨是它的优点——它会放走它没记住的新产品形态（白名单漏记），所以配一台"巡逻哨"（变异自证：塞一件违禁品进去，门必须叫）。M5 总装台把三条生产线（gui / 默认 mono / 版本诊断）分开牌子，gui 生产线上只装 gui 产线的料，mono 的料上不去这条线。

**领域模型**：

```text
test/gui_dependency_budget_test.go :
  Exec go list -deps -tags "gui,desktop,production" .  → 行集
  禁止前缀名单（plan §6.M0 的 9 条）零命中; application 白名单 {seelex/application/input, seelex/application/observability}
  包数 ratchet（见 02 §2.3）只降不升; 默认 skip，SEELEX_DEP_GATE=1 启用（批次 3 起恒开）
main.go           : 无 tag；五步装配（flags→parse→pprof→version→serveTopology）
main_serve_gui.go : //go:build gui    → 只 import supervisorapp；只接受 split
main_serve_default.go : //go:build !gui → mono + split（TUI/headless）既有选择
```

**验收（含变异自证）**：

```text
安检门常态：SEELEX_DEP_GATE=1 go test ./test -run TestGuiDependencyBudget → M6 后全绿
巡逻哨（双向）：
  ① 任选 GUI 可达的 gui/ 文件，临时 ①+import backend/engine/plugin → 门必须红（记录 fail 日志）
  ② git checkout 恢复 → 门绿（记录 pass 日志）
总装台：--version/--diagnose 输出逐字快照一致；-frontend=gui -topology=mono → 明确错误非静默
```
## 4. 关键伪代码、改动文件、接口契约

### 4.1 M0 门禁测试骨架

```go
// test/gui_dependency_budget_test.go
func TestGuiDependencyBudget(t *testing.T) {
    if os.Getenv("SEELEX_DEP_GATE") != "1" { t.Skip("dep gate: SEELEX_DEP_GATE=1 才执行") }
    out, _ := exec.Command("go", "list", "-deps", "-tags", "gui,desktop,production", ".").Output()
    pkgs := lines(string(out))
    for _, p := range pkgs {
        if matchPrefix(p, forbiddenPrefixes)   // plan §6 M0 的 9 条名单
            t.Errorf("GUI 闭包含禁止包: %s", p) }
    // application 白名单例外
    if overWhitelist(p, []string{"seelex/application/input", "seelex/application/observability"}) ...
    // ratchet（数值实现后在常量表写死）
    assertLE(t, repoPkgs, ratchet.repoPkgs)
}
```

### 4.2 M0 变异自证（双向日志）

```text
① 变异：在 gui/driver_deps.go 临时加 `import _ "github.com/.../backend/engine/plugin"`
   → SEELEX_DEP_GATE=1 go test → 必须 FAIL（日志留档）
② 恢复：git checkout -- gui/driver_deps.go
   → SEELEX_DEP_GATE=1 go test → 必须 PASS（日志留档）
```

### 4.3 M1 startup 拆包伪代码

```go
// internal/startup/flags/flags.go —— flags 成为新 owner
type Flags = flagspkg.Flags             // 旧根 alias（单层）
func BindFlags(fs *flag.FlagSet) *startupflags.Flags   // 旧根转发 → startupflags.BindFlags
// internal/startup/pluginconfig、enginepaths 按归属划分搬文件，函数体不变
// 判据：config-加载面（账号档、搜索、Store 资料）不允许进入 flags/launch
```

### 4.4 M4 import 映射伪代码（E 代理唯一允许的编辑形状）

```go
// gui/bridge.go
- "github.com/RedHuang-0622/seelex/application"
+ "github.com/RedHuang-0622/seelex/kernel/event"
+ contract "github.com/RedHuang-0622/seelex/contract/protocol"
// 类型限定名机械替换:
//  application.Event → event.Event; application.Snapshot → contract.Snapshot ...
// 禁止：重命名导出符号外面的字段/方法、改 json tag、新建 DTO
// 若发现 application.X 并非 alias 而是行为函数 → 停止，报告归属裁决（AGENTS §9）
```

### 4.5 M5 根入口伪代码

```go
// main_serve_gui.go  //go:build gui
func serveTopology(f *startuplaunch.Flags) error {
    if f.Topology != TopologySplit { return err明确("GUI 产物只支持 -topology=split") }
    return supervisorapp.RunWithFrontends(ctx, SupervisorOptions{Frontends: []string{"gui"}})
}
// main_serve_default.go  //go:build !gui → 既有 mono/split + tui/headless 分支，零语义变化
// main.go：只保留 flags → parse → pprof → version → serveTopology → shutdown 五步
```

### 4.6 改动文件全景（预估）

| 批次 | 新增 | 修改 | 删除 |
|---|---|---|---|
| 1-A | `test/gui_dependency_budget_test.go` | — | — |
| 1-B | `internal/startup/{flags,launch,pluginconfig,enginepaths}/*.go` + 各 README | `main.go`/调用方 import 改指向新包；`internal/startup/README.md` | — |
| 1-C | — | entry 五文件加 tag/搬家 | —（test_facade 迁 _test） |
| 2-D | `internal/hubstate/**`、`driver/hubhost/**`、（可选 `internal/process`） | `boot/hubapp/**`、`boot/sessiondapp/hostsock.go`（搬走）、`boot/supervisorapp/**`、`contract/hub` 常量、`internal/buildinfo` | `boot/sessiondapp/hostsock.go` 旧位（搬家） |
| 2-E | — | `gui/{bridge,view_stream,driver_deps,shutdown}.go` | — |
| 3-F | `main_serve_gui.go`、`main_serve_default.go` | `main.go` 收敛五步 | — |
| 3-根 | `batch-log.md`、最终报告 | `gui/README.md`、相关模块 README、compat 面收敛 | M1-M5 旧 alias |

### 4.7 接口契约（稳定的对外承诺）

```text
1. CLI：--version / --diagnose / -topology / -frontend 的语义与错误文案逐字兼容；
   GUI 产物新增唯一显式错误：“GUI 产物不接受 -topology=mono”（或 plan 定稿文案），可测。
2. wire：Wails 反射到的 JSON 字段（Snapshot/Message/PerfStats/Account*）零变化——
   因为旧 application.* 定义本来就是 alias，照抄映射即可；前端 reducer 不动。
3. hub/sessiond 协议：hostsock 的 JSONL 帧（hello/call/respond/kill）保序保语义，只搬家不改帧。
4. 存储：`.seelex` 数据根、hub state 文件格式、install id 推导算法不变。
5. ratchet 契约：门禁测试文件中的禁止名单+白名单+ratchet 常量表是唯一的"结构宪法"，
   变更必须同时过 M6 收口评审。
```
## 5. 风险、回滚与降级方案

### 5.1 风险登记表

| # | 风险 | 触发信号 | 等级 | 预防/处置 |
|---|---|---|---|---|
| K1 | GUI 生产代码真用 `application.Service` 方法，contract 替代不了 | M4 扫描出现行为函数（非 alias） | 高 | 触即停（plan §12.1）：报告冲突与候选，不造第二实现 |
| K2 | supervisor 甩开 hubapp/sessiondapp 后缺 endpoint/lock/transport 对等能力 | 编译失败/`--diagnose` 快照变化 | 高 | hubstate/hubhost 先搬家再断线；对等能力缺失 → §5.4 停止评审 |
| K3 | Wails 反射类型因换 import 改变 wire | 前端 JSON 快照 diff | 高 | M4 约束"仅改限定名"；快照对照门禁；不一致即回滚本 commit |
| K4 | M0 门禁长期红污染 CI 与并行批次 | 批次 1 期间 `go test ./...` 红 | 中高 | skip 默认态 + 批次验收显式开（§2.5） |
| K5 | `split_frontend.go`（无 tag）隐藏第二污染边 | M2 后 tui/charmbracelet 仍有命中 | 中 | C 代理先核 import；漏网→补拆 |
| K6 | `internal/startup` 现存未列文件（exe/modes/deepseek）落位争议 | B 代理报告未定义区 | 中 | R2 已给缺省归属；争议→根 Agent 裁决 |
| K7 | 体积未随包数下降（未识别总闸门） | M4/M5 后闭包仍>600 包 | 中 | `go list` 差异二分定位新闸门，回 M1 式拆分 |
| K8 | 单一实现违规（ProcessAlive/transport 第二份） | grep 出两份同名实现 | 中 | D 代理交付必须附删除清单；违者退回 |
| K9 | 子代理越锁表改文件 | `git diff --stat` 越界 | 中 | 冻结验收第一步核对；越界文件单独回滚 |
| K10 | Windows `CGO_ENABLED=0` 下 race 假声明 | — | 低 | 本目标只做 `go list`/构建/体积；不做 race 声明 |

### 5.2 回滚方案（按 commit 对应里程碑）

```text
回滚规则：只回滚"最后一批"，不回滚已通过验收的批次；
不复活任何已删除的第二实现（alias 已归零的不再补回）。
M1 → 回 internal/startup 新包 + 调用方 import（旧根导出面原样，历史绿）
M2 → 回 build tag 与文件迁移，恢复多前端 entry
M3 → 回 hubstate/hubhost 搬家（旧位置实现仍在 git 历史；不复制）
M4 → 回 gui import 映射（类型来源还原）
M5 → 回 main 入口三文件，恢复 mono 分支
每个 commit 前保留闭包快照与体积日志，回滚后重跑快照对照证明"回到验收点"
```

### 5.3 降级方案（达不到时）

1. **体积不达标**（>27 MiB 但依赖面已全绿）→ 降级目标为"依赖面验收通过 + 体积记录在案"，体积另立后续工作项；不虚报。
2. **M3 对等能力不全**（K2）→ 降级为保留 supervisor 对 hubapp 的最小 alias import，序列为"M5 依旧落地 + alias 挂删除里程碑"，M6 记回欠账。
3. **M4 出现行为函数**（K1）→ 降级为白名单临时含 `application` 指定聚合包（明示、挂删除里程碑），engine/backend/store 严禁回潮。
4. **变异自证不红**（门禁失灵）→ 停批：先修扫描路径，再谈绿。

### 5.4 停止并汇报条件（对齐 plan §12）

1. K1 命中 → 修不了就直接汇报候选方案；
2. K2 的对等能力拼图缺失 → 汇报冲突与两条候选（补对等实现或缩小 M3 范围）；
3. tui/headless 测试被迫进 GUI 生产闭包 → 汇报；
4. Wails wire 变化无法用限定名映射保住 → 汇报 + 回滚 M4；
5. 第一轮拆包后包数/体积零下降 → 汇报新总闸门位置。
## 6. 资源预算：token、超时与重试（超限即停并汇报）

> 预算口径：预期值 = 正常一次通过；上限 = 达到即本次工作项停止，记录剩余风险并汇报根 Agent，不许"边烧边赌"。

### 6.1 各工作项 token 预算

| 工作项 | 代理 | 预期 token | 上限 token | 说明 |
|---|---|---|---|---|
| M0 门禁 + 红基准 + 变异自证 | A | 60k | 120k | 测试 ~1 文件 + 日志取证 |
| M1 startup 拆包 | B | 150k | 300k | 4 新包 + alias + 测试 + README |
| M2 entry 标签隔离 | C | 100k | 200k | tag 操作 + 语义确认 |
| M3 hubstate/hubhost/supervisor-lite | D | 180k | 360k | 新增 2 包 + 3 目录接线 + 常量下沉 |
| M4 gui 映射 | E | 80k | 160k | 4 文件机械替换 + 快照对照 |
| M5 根入口 | F | 60k | 120k | 三文件 |
| M6 收口 | 根 Agent | 80k | 160k | alias 归零 + README + 最终报告 |
| 批次冻结验收（每批） | 根 Agent | 15k | 40k/批 | git/diff/门禁命令 + batch-log |
| **总计** | | **≈740k** | **≈1.16M** | |

**总 token 预算：预期 800k，硬上限 1.2M。**
任一工作项触其上限、或整体累计触 1.2M：**立即停止该工作项**，输出"已花 token / 卡点 / 剩余风险 / 建议下一步（重派、缩批域、或由根 Agent 续做）"，等待用户裁决，不得自动开新批次。

### 6.2 单步超时上限

| 步骤类型 | 上限 | 超时处置 |
|---|---|---|
| 常规编辑/读文件/搜索 | 120s（工具默认） | 重试计 1 次 |
| `go build ./...` / `go vet` | 300s | 重试 1 次，二次超时停止并汇报 |
| `go test -tags "gui,desktop,production" ./...`（局部） | 600s | 停批报告 |
| `go list -deps -tags "gui,desktop,production" .` | 180s | 重试 1 次 |
| GUI 产物构建（32-bit no，正常构建） | 600s | 重试 1 次 |
| 子代理整任务墙钟 | 45 分钟/工作项 | 产物验收可再给 1 次；两次不完整 → 回 A1 由根 Agent 补做 |

### 6.3 失败重试上限

| 失败类型 | 重试规则 |
|---|---|
| 编译/测试失败 | 同一错误 **3 次**上限；3 次未愈 → 停止，回报（根 Agent 裁决：修复/缩域/换人） |
| 子代理超时但产物不完整 | 重试 **1 次**；二次不完整 → 回退根 Agent 顺序补做 |
| 产物与任务包不符（跑偏） | 不重试，标记 ⚠️偏离，批末由根 Agent 审 |
| 门禁红（正当失败） | **不算失败**，是先红后绿的正常证据；只在"修后不绿"时计重试 |
| 子代理间文件冲突 | 无重试：按锁表串行重跑冲突方（禁止 stash 合流） |

### 6.4 超限汇报格式（每个工作项交付必含）

```text
消耗 token：<预期/上限/实际>   墙钟：<x 已开工时间>   重试：<n 次>
未完成：...  卡点根因：...  未触碰文件：...  建议后续：...
```
