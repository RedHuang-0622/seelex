# 代码变更摘要（GUI 瘦身 M1-M5）

按里程碑追加。仓库纪律：不自动 commit（AGENTS.md §7），全部改动留在工作区。

## M1：切断 TUI/headless/test-facade 回流（2026-11-10）

**验收**：`TestFrontendEntryGUIBuildExcludesTUIAndHeadless` ✅、
`TestTestFacadeNotInGUIProduct` ✅、entry 闭包 tui/headless 计数 = 0、
`./boot/frontendapp/entry` + `./boot` 两套标签测试全绿、golden/既有门禁零回归。
剩余红门禁：`TestGUIClosureIsContractOnly`（M4）、`TestGUIProductEntryHasNoSiblingFrontends`（M3/M5）。

### 新增
| 文件 | 说明 |
|---|---|
| `boot/frontendapp/entry/split_tui_dependencies_test.go` | TUI 装配分级判据（自 boot/split_tui_ports_test.go + boot/split_frontend_test.go 随被测函数迁入，`!gui`） |
| `boot/frontendapp/entry/split_headless_test.go` | headless 装配判据 + 假端口（自 boot/split_headless_test.go 迁入，`!gui`） |
| `boot/frontendapp/entry/split_frontend_gui_test.go` | gui 放行面 + 关键端口分级（自 boot/split_frontend_gui_test.go 判据 1/2 迁入，`gui`） |

### 修改
| 文件 | 说明 |
|---|---|
| `boot/frontendapp/entry/split_tui_dependencies.go` | +`//go:build !gui`；删除"双观察者判据"理由（决议 1 作废） |
| `boot/frontendapp/entry/tui_loop.go` | +`//go:build !gui` |
| `boot/frontendapp/entry/split_headless.go` | +`//go:build !gui`；删 `HeadlessAttachment` 别名（零调用方） |
| `boot/frontendapp/entry/split_frontend_gui.go` | `splitWiredFrontends` 收缩为 `["gui"]`；去 headless 分发；+`errSplitHeadlessUnavailable` |
| `boot/frontendapp_compat.go` | 删 `SplitAttachHeadless` 包装（零生产调用方；引用已删除的别名） |
| `boot/split_frontend_test.go` | 删 TUI 装配判据（迁 entry） |
| `boot/split_headless_test.go` | 删装配判据与假端口（迁 entry）；真进程判据改走导出面 `entry.SplitAttachHeadless` |
| `boot/split_frontend_gui_test.go` | rig 判据改走导出面 `entry.SplitAttachGUI`；双观察者的 TUI 侧改为第二个通用驱动观察者（决议 1）；修三类从未运行过的断言（PipePath 缺失 / 边缘格计数过时 / 回合完成信号竞争） |
| `boot/frontendapp/entry/README.md` | 产品边界、构建标签纪律、测试归属 |

### 删除（git 可恢复，方案 M1 明确列出）
| 文件 | 原因 |
|---|---|
| `boot/frontendapp/entry/test_facade.go` | 生产文件名为测试搬运 TUI/headless 依赖（M1 首要目标） |
| `boot/split_test_facade_test.go` | 上述 facade 的 boot 侧 shim |
| `boot/split_tui_ports_test.go` | 整体迁入 entry（随被测函数归位） |
| `boot/frontendapp_compat_gui.go` | 零调用方的死包装 |

### M1 过程中发现并修复的"纸面测试"问题
`boot/split_frontend_gui_test.go` 在 gui 标签下**从未编译过**（未导出符号跨包不可见），
其中三条断言从未真正运行：
1. rig 缺 `PipePath`（生产由 supervisor 的 endpoint 发现提供）；
2. 边缘格计数钉死 4 条（端口面已长到 28 条边缘）——改为点名四个最早边缘格；
3. 连续回合竞争：echo 通道是"回合开始"信号，立即投下一发会撞宿主 busy 异步拒收
   （板不排队、不报错）——`rig.submit` 改为等 `turn.completed`（对上 receipt turn_id）。
   附带确认：遗留静态幂等键会吞同会话第二条提交，测试改用带回执提交面传唯一 id。

## M2：supervisorapp 与实现层解耦（进行中）

（待追加）

## M2：supervisorapp 与实现层解耦（2026-11-10）

**验收**：`TestSupervisorappHasNoImplementationClosure` ✅（两套标签口径）；
no-tags/gui-tags 闭包 hubapp/sessiondapp/monoapp 计数 = 0；gui 标签 tui/headless = 0；
`./boot/...` `./internal/...` 全绿；全仓 build/gofmt 干净。

### 下沉的 leaf 包（实现唯一，旧名走兼容别名）
| 新包 | 内容（原 owner） | 死亡条件 |
|---|---|---|
| `internal/proclive` | ProcessAlive 判活（store/root 两平台文件） | store/root 与调用方直连后删别名 |
| `internal/hostlink` | 宿主板连接：hello 握手 + Call/Respond + 收件箱（boot/sessiondapp/hostsock.go，LogPrefix 参数化保住 "[sessiond]" 前缀） | sessiondapp 调用点直连后删 hostsock_compat.go |
| `internal/localhub` | endpoint 读写/校验/状态目录/install id/单实例锁（两平台）/boot_id+PID 复用探针（boot/hubapp 五个文件） | hubapp 调用点直连后删 exports.go 兼容面 |
| `boot/shared.OrUnknown` | 诊断占位词（sessiondapp/proposal.go，词表 contract/protocol.Unknown） | — |

### supervisorapp 切换
`dependencies.go` 全部改指 leaf；`residency.go` 用 `startup.ResolveSessiondBinary` +
`shared.SessiondRoleSession`；`diagnose.go` 用 `shared.OrUnknown`；
`supervisor_transport.go` 判活用 `proclive.Alive`。hubapp/sessiondapp 导入清零。

### 测试归位
`hub_endpoint_test.go` → `internal/localhub/endpoint_test.go`（测试跟着 owner）。

### 口径记录（写入门禁注释）
no-tags 下 supervisorapp 闭包含 application/backend/store/kernel——经
frontendapp/entry → tui/headless 进入，是 TUI/headless 前端自己的类型依赖，
属 TUI 产物瘦身范围（决议 1 的 TUI 侧，后续批次）；M2 的判据是编排面不链接
被编排进程（hubapp/sessiondapp/monoapp = 0）+ gui 标签无 tui/headless。

## M3：独立 GUI 产品组合根（2026-11-11）

**验收**：`TestGUIProductEntryHasNoSiblingFrontends` ✅（目标切到 infra/gui）；
`./infra/gui`（gui,desktop,production）真构建成功 = 21,313,024 B（20.3 MiB，较根包
构建 33.20 MiB 已降 39%）；`--version` 输出 Version + proto v23（四产物同 helper）；
闭包 tui/headless/hubapp/sessiondapp/monoapp = 0。

### 新增
| 文件 | 说明 |
|---|---|
| `infra/gui/main.go` | 五步入口：BindFlags → Parse → pprof → 版本/诊断 → ServeGUI |
| `infra/gui/main_pprof.go` / `main_pprof_stub.go` | pprof 钩子（与根入口同份实现） |
| `infra/gui/README.md` | 产品生态位、依赖禁令、构建与验证 |
| `boot/supervisorapp/gui.go` | `ServeGUI`：只做产品校验（前端=gui、拓扑=split），装配复用 SplitServe |

### 构建切换（回滚变量 SEELEX_GUI_BUILD_PACKAGE=.）
- `scripts/build-dev.sh:372`：GUI 目标 `.` → `${SEELEX_GUI_BUILD_PACKAGE:-./infra/gui}`
- `.github/workflows/ci.yml`：gui 构建包 → `./infra/gui`（build-jobs.sh 委托 build-dev，注释同步）
- 门禁 `guiProductEntryTarget` → `infra/gui`；根 `.` 回归通用入口

## M4：GUI 改 contract-only（进行中）

（待追加）

## M4：GUI 改 contract-only（2026-11-11）

**验收**：`TestGUIClosureIsContractOnly` ✅（`./gui` 内部闭包 = 8 包允许集，从 94 包收敛）；
wire golden **字节级一致**（事件信封迁移零 JSON 变化）；`./gui` 测试绿；
`go build -tags "gui,desktop,production"` + `go vet` 干净；M4 后真产物
**15,406,080 B = 14.7 MiB**（基线 33.20 MiB，**-56%**；本机口径加 -trimpath，
基线无——差异 1-3% 量级，不影响结论）。

### 契约下沉（唯一实现，旧名同身份别名）
| 新位置 | 内容（原 owner） |
|---|---|
| `contract/protocol/event.go` | Event/EventKind/ReplayResult + 24 个 kind 词表（kernel/event/hub.go）；kernel 保留 Hub/订阅/分类判据 + 同身份别名 |
| `contract/dto/completion.go` | FilterSuggestions + 稳定排序（application/input 的 SuggestionsFromCatalog/filterSuggestions——语法与词表本就在 dto，整体下沉；application/input 留别名） |

### gui 生产文件迁移（application 导入清零，类型身份不变）
| 文件 | 迁移 |
|---|---|
| `gui/view_stream.go` | Event/ReplayResult/EventKind/ProtocolVersion/Event* → protocol |
| `gui/bridge.go` | 事件族 → protocol；Account*/Suggestion/SearchResult/PromptLayer → dto；`middle/protocol/model` 兼容门面 8 符号 → protocol/dto 直连（SessionStatusRunning → protocol 别名）；AccountRoles → dto.AccountRoleVocabulary |
| `gui/shutdown.go` | SessionInfo/SessionStatusRunning → protocol |
| `gui/driver_deps.go` | FilterInputSuggestions → dto.FilterSuggestions |

`application` 的别名面（application.go 等）不动——mono/其他调用方不受影响；
`gui/*_test.go` 仍可用 application（门禁只禁生产文件）。

## M5：删根包全家桶 GUI 构建（2026-11-11）

M3 已完成构建切换（`./infra/gui` + 回滚变量），M5 为收尾确认：

- 四产物 `--version` 同一 helper（实测 `Version` + `proto v23` 两行格式一致）。
- 根 `.` 保留为通用入口（mono/tui/headless 服务不删除——决议 1 只约束 GUI/TUI
  **产物**，通用入口是用户显式选择）。
- 体积 ratchet 建档：M5 基线 15,406,080 B（14.7 MiB）；后续以"连续三次稳定构建"
  后再收紧（见 baseline.md 附录）。
- `gui/README.md` 依赖边界章节重写（split=contract/driver port；mono 描述保留并
  标注归属通用入口）；`contract/README.md` 事件信封归属更新。

## M6 阶段 1：Bridge 按领域拆文件（2026-11-11，子代理执行）

**验收（冻结后根代理独立复核）**：导出方法名集合不变（HEAD 103 == 拆后 103，无增删改名）；
子代理拆分动作内自洽哈希 128/128 段逐字一致（方法段=紧邻 doc 注释+函数体，落盘后从磁盘
重解析比对）；`check_gui_ports.py` Bridge 导出方法 112 + "前后端端口对齐"与拆前一致；
gofmt/vet/双标签 build/gui 测试/闭包门禁全绿。7 个初查哈希差异经外科核验全部为
**邻接分段伪差**（HEAD 段尾包含下一方法的 doc/横幅注释，迁移后 doc 随方法走），非方法体修改。

### 文件（5 新 + 1 修改；方案表写 6 个领域文件，实际 5 个）
| 文件 | 行数 | 方法数 | 说明 |
|---|---:|---:|---|
| `gui/bridge_session.go` | 259 | 27 | 会话/目录/提交/恢复/删除/归档/交互/Goal/历史 |
| `gui/bridge_policy.go` | 250 | 23 | 权限档位与向量/账号/角色/插件 |
| `gui/bridge_workspace.go` | 152 | 21 | workspace/文件/Git/环境/SSH |
| `gui/bridge_team.go` | 125 | 11 | 子代理/teammate/工作项/工具记录 |
| `gui/bridge_schedule.go` | 20 | 3 | 定时任务 |
| `gui/bridge.go` | 921（-765） | 18 导出 + 21 非导出 | struct/包级函数/type/生命周期与杂项留守 |

**偏差 1（如实上报）**：方案表列了 `bridge_terminal.go`——实际 bridge.go 里**不存在任何
终端方法**，终端域 5 导出 + 4 非导出方法本就在既有 `gui/terminal_bridge.go`（未触碰）。
为不制造空壳文件（§10.9 红线）未建 bridge_terminal.go。
**偏差 2**：9 个方法按锚定规则留守（ReplayEvents/SessionEvents/AttachSession 与 Bridge
自身订阅状态紧耦合；Snapshot 与 Info 同族且非导出孪生留守；SwitchEffort/SetReasoningEffort
与 SetLoopLimit 同族同守卫；SetWindowAppearance/PerfStats/PromptLayers 杂项）。歧义归桶 = 0。
**口径修正**：bridge.go 拆前 1686 行（此前文档写 1687 系 HEAD 版行数）。

### 阶段 2 决议：**不做**
影响面统计与优缺点分析（会话记录）：动 1 Go 包 + 前端 115 调用点（5 文件）+ 27 测试文件
+ 1 门禁脚本；113 方法六域分桶 session 44/policy 20/workspace 18/未归类 18/team 5/terminal 5
（terminal 本不在 bridge.go）/schedule 3；bug 七类（路由表漏项点击才炸、切会话静默串台、
emit 窗口丢事件、锁序死锁回归、退出双路径、跨域同名、门禁失明），6 类运行时才暴露；
优点 6 项中 4 项已被端口层/阶段 1 覆盖，剩余 DX 可用纯前端 facade 零风险获得。
**重开触发条件**：前端拆多应用 / 出现 Wails 级暴露面隔离需求 / Bridge 方法数失控（200+）。
