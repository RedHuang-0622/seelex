# GUI 瘦身实现方案

日期：2026-11-10（M1-M5 于 2026-11-11 完成验收）
状态：**已完成（M1-M6 阶段 1）**；M6 阶段 2 决议不做（触发条件已入档），M7 按决议另开批次。验收证据与变更台账见
[baseline.md](baseline.md) 与 [code-changes.md](code-changes.md)。

结果速览：`./gui` 内部闭包 94 → 8 包（= 允许集）；`seelex_gui.exe` 只从
`infra/gui` 构建，真产物 33.20 MiB → 14.7 MiB（-56%）；事件信封权威迁入
`contract/protocol`（wire golden 字节级一致）；编排面不再链接 hub/sessiond 实现。

## 决议（2026-11-10 用户确认）

1. `seelex_gui.exe` 不承载任何其他前端，headless 由通用 `seelex` / 独立产物承担；
   同一原则适用于 TUI 产物——每个前端产物只含自己。
2. 接受后期把更多前端核心资产外置到 `frontend/`：目标形态就是
   frontends + hub + sessiond 分进程，"单拷 exe 完整运行"不再是硬约束。
3. Bridge 领域拆分（M6）在二进制瘦身稳定后单独开批；瘦身完成后先出方案再实施。

## 设计目标

### 目标

1. 把 GUI 生产闭包从“前端 + Application + Backend + Store + Kernel”收缩到
   “GUI + driver/port + contract”。
2. 让 `seelex_gui.exe` 只包含 GUI 产品需要的组合根，不再静态带入 mono、hub server、
   sessiond、TUI、headless 与执行引擎。
3. 保持 Wails 方法名、JSON 字段、事件 kind、快照语义和前端调用方式不变。
4. 继续保持 `contract/` 为唯一跨层契约，不建立第二套 GUI DTO。
5. 把依赖约束变成自动化门禁，防止后续因测试便利再次把全部实现拖回 GUI。

### 非目标

- 不修改会话存储格式、协议版本或用户数据。
- 不改变 GUI 视觉、动效、加载态和交互语义。
- 不重写 Seele Engine、Hub 或会话宿主。
- 不在本方案中拆分所有 GUI 业务能力；Bridge 领域拆分作为第二阶段维护性工作。

## 当前基线

| 指标 | 当前值 |
|---|---:|
| `dist/bin/seelex_gui.exe` | 33.20 MB |
| `dist/bin/seelex-sessiond.exe` | 26.62 MB |
| `./gui` 仓库内部依赖闭包 | 94 个包 |
| 其中与 sessiond 共用 | 90 个包 |
| GUI 独有内部包 | 4 个 |
| GUI 生产 Go 代码 | 约 6,450 行 |
| GUI 前端生产代码 | 约 38,246 行 |
| GUI 内嵌启动资产 | 约 2.08 MB |
| GUI 外置 vendor | 5.36 MB |

当前污染链：

```text
GUI
 ├─ application
 │   └─ application/assembly
 │       ├─ backend/engine/context/...
 │       └─ store/{board,context,project,session}
 ├─ supervisorapp
 │   ├─ hubapp       -> hub server + application/backend
 │   └─ sessiondapp  -> 完整会话宿主与执行引擎
 └─ frontendapp/entry
     ├─ tui
     └─ headless
```

关键证据：

- `gui/bridge.go`、`gui/view_stream.go`、`gui/shutdown.go`、`gui/driver_deps.go`
  仍直接导入 `application`。
- `application/application.go` 导入 `application/assembly`，因此门面的类型便利会把
  整个装配图变成 GUI 的编译依赖。
- `boot/supervisorapp/dependencies.go` 为了端口别名导入 `hubapp` 和 `sessiondapp`。
- `boot/frontendapp/entry/test_facade.go` 是生产文件名，导入 `headless` 和 `tui`。
- `split_tui_dependencies.go`、`tui_loop.go` 当前没有 GUI 排除标签。
- `scripts/build-dev.sh` 使用仓库根 `.` 构建 GUI，而根入口导入 `monoapp`、
  `supervisorapp` 和其他组合根。

## 领域归属与不变量

| 内容 | owner | GUI 的权限 |
|---|---|---|
| 快照、事件信封、会话行、工具结果页 | `contract/protocol` / `contract/dto` | 只读消费 |
| GUI 所需应用能力 | `driver/port` 窄端口 | 只声明调用方需要的端口 |
| Wails/WebView 生命周期、事件 relay、终端 | `gui` | 拥有 |
| hub/sessiond 进程拉起与收尾 | `boot/supervisorapp` / `infra/supervisor` | 通过窄 API 使用 |
| 回合执行、工具、插件、持久化 | sessiond/application/backend/store | GUI 不拥有、不装配 |

必须始终成立的不变量：

1. GUI 生产闭包不包含 `application`、`backend`、`store`、`kernel`。
2. GUI 产品闭包不包含 `boot/sessiondapp`、`boot/hubapp`、`boot/monoapp`、
   `tui`、`headless`、`application/hub/server`。
3. GUI 的跨进程数据只来自 `contract/*`，不来自 `application` 别名。
4. `contract/` 不导入任何 Seelex 实现包。
5. `Event`、`Snapshot` 等类型迁移只做类型身份别名，不改变 JSON。
6. `supervisorapp` 只编排进程，不链接被拉起进程的实现。
7. GUI 只拥有视图状态、窗口状态、终端和 WebView 生命周期。

## 设计模式选择

| 模式 | 语言实现 | 应用位置 | 理由 |
|---|---|---|---|
| Adapter | 结构体实现端口 | `gui` 消费 `driver/port` | 跨进程协议到 GUI 调用面的适配 |
| Strategy | 窄接口 + 构造注入 | `Dependencies` 的逐 owner 端口 | 不扩大万能接口，测试可替换 |
| Factory | `func NewXxx` + composition root | `infra/gui` | 具体实现只在产品组合根装配 |
| Facade | 按领域拆分的 Bridge 文件/类型 | `gui` | 保持 Wails 对前端稳定 |
| DTO | 纯数据 + 类型别名 | `contract/protocol` / `contract/dto` | 同时服务 GUI、sessiond 和驱动 |

不新增继承层级，不引入 Singleton，不在 GUI 内自造 Application Service。

## 方案对比

### 方案 A：只修构建边界

做法：

- 给 TUI/headless 测试便利文件加构建标签。
- 增加独立 `infra/gui` 入口。
- 暂不迁移 GUI 里的 `application.*` 类型。

| 维度 | 方案 A |
|---|---|
| 耦合度 | 中：去掉部分组合根污染，但 `gui -> application -> assembly` 仍在 |
| 内聚性 | 中：GUI 组件仍依赖实现门面 |
| 可测试性 | 高：改动少 |
| 实现成本 | 低 |
| 改动面 | 构建脚本、entry、少量接口 |
| 可回滚性 | 高 |
| 体积收益 | 有限；GUI 仍带 47 个 application、8 个 backend、7 个 store 包 |

结论：适合作为第一阶段，但不能实现最终 GUI 瘦身。

### 方案 B：契约收口 + 独立 GUI 产品组合根

做法：

- 先切断 TUI/headless/test-facade 污染。
- 将 supervisorapp 从 hub/sessiond 实现中拆开。
- 将事件信封等纯 wire 类型放入 `contract/protocol`。
- GUI 只使用 `contract/*` 与 `driver/port`，停止导入 `application`。
- 新增 `infra/gui`，替换根包全家桶构建。

| 维度 | 方案 B |
|---|---|
| 耦合度 | 低：GUI 编译闭包不进入 owner/engine 层 |
| 内聚性 | 高：协议、端口、组合根各归其位 |
| 可测试性 | 高：可用 `go list -deps` 和 JSON golden 双重钉住 |
| 实现成本 | 中 |
| 改动面 | `gui`、`contract`、frontend entry、supervisor、构建脚本、测试 |
| 可回滚性 | 中高：分阶段切换，类型使用别名保身份 |
| 体积收益 | 最大；可移除 GUI 对 Engine/Store/sessiond/hub/TUI 的静态闭包 |

结论：推荐。

### 方案 C：只压缩前端资产

做法：

- 重做前端构建、压缩 JS/CSS、按面板 lazy load。
- 继续外置可选前端模块。

| 维度 | 方案 C |
|---|---|
| 耦合度 | 不变 |
| 内聚性 | 不变 |
| 可测试性 | 高，但主要改善首屏而非 Go 依赖 |
| 实现成本 | 中高，需要先建立可靠的前端生产构建链 |
| 改动面 | `gui/frontend`、发布布局 |
| 可回滚性 | 中 |
| 体积收益 | 理论上最多削减约 2 MB 内嵌核心及启动加载量 |

结论：作为方案 B 之后的独立优化，不先做。

## 推荐方案

采用 **方案 B**，再按需补方案 C。

理由：

- GUI 当前为 33.20 MB，但真正前端独有的磁盘资产只有约 2.08 MB；大头来自错误进入
  GUI 闭包的执行引擎和组合根。
- `contract/protocol` 已经拥有 `Snapshot`、`SessionInfo`、`ToolResultPage` 等主要 DTO；
  GUI 使用 `application` 主要是别名层带来的错误依赖，迁移不需要新造业务类型。
- `driver/port` 已经承担 GUI 窄端口，继续扩展它比从 GUI 反向依赖 Application 更符合
  现有 split 拓扑。

最大风险：

- Wails 暴露面大面积更换 Go 类型；虽可保持 JSON 不变，但必须通过 parity/golden 测试。
- `supervisorapp` 拆依赖时容易复制二进制发现、endpoint 读取或实例锁判据；必须把实现
  下沉到唯一 leaf owner，而不是在 supervisor 再写一份。

## 循环依赖检查

目标依赖图：

```text
contract/*                         driver/port
    ^                                  ^
    |                                  |
    +----------- gui ------------------+
                    ^
                    |
                infra/gui
                    |
              supervisorapp
                    |
       internal/startup/hubwire/supervisor

sessiond -> application -> backend -> kernel/store
```

约束：

- `contract` 不依赖任何 Seelex 包。
- `driver/port` 只依赖 contract 与标准库。
- `gui` 不依赖 application/backend/store/kernel。
- `supervisorapp` 不依赖 sessiondapp/hubapp/monoapp/任何前端。
- `infra/gui` 依赖 GUI 产品所需组合面，不依赖 monoapp。

## 契约调整

### 1. 事件信封下沉到 `contract/protocol`

新增 `contract/protocol/event.go`：

```go
package protocol

import "encoding/json"

type EventKind string

type Event struct {
	ProtocolVersion int             `json:"protocol_version"`
	Seq             uint64          `json:"seq"`
	DeliverySeq     uint64          `json:"delivery_seq,omitempty"`
	Revision        uint64          `json:"revision"`
	RequestID       string          `json:"request_id,omitempty"`
	SessionID       string          `json:"session_id,omitempty"`
	Kind            EventKind       `json:"kind"`
	Payload         json.RawMessage `json:"payload,omitempty"`
}

type ReplayResult struct {
	Events  []Event `json:"events"`
	Covered bool    `json:"covered"`
}
```

`kernel/event` 保留 Hub、Subscription 和有状态行为，但对纯 wire 类型做同身份别名：

```go
type EventKind = protocol.EventKind
type Event = protocol.Event
type ReplayResult = protocol.ReplayResult
```

事件 kind 常量也只在 `contract/protocol` 声明一次，`kernel/event` 别名再导出。

这样 GUI 可以直接消费事件，而不会把 `kernel/event` 的 Hub 实现带入二进制。

### 2. GUI 类型映射

| 当前 `application.*` | 目标 |
|---|---|
| `Snapshot`、`SessionSnapshot`、`SessionInfo`、`SessionMeta` | `contract/protocol` |
| `TranscriptEvent`、`ToolResultPage`、`PerfStats` | `contract/protocol` |
| `SubagentDetail`、`ToolRecordBoard`、`PromptLayer` | `contract/protocol` / `contract/dto` |
| `Event`、`EventKind`、事件常量、`ReplayResult` | `contract/protocol` |
| `AccountDraft`、`AccountAddResult`、`AccountDetails`、`AccountUpdate`、`AccountBalance` | `contract/dto` |
| `Suggestion`、`SearchResult` | `contract/dto` |
| `FilterInputSuggestions` | `contract/dto.FilterSuggestions`，现有实现迁为唯一实现 |
| `AccountWindowPresets`、`AccountRoles` | `contract/dto` 既有函数 |
| `Subscription` | GUI 生产面不再使用；事件流继续由 GUI 内部 `viewStream` 抽象 |

兼容策略：

- `application` 保留现有别名和纯函数转发，避免其他调用方一次性断裂。
- GUI 生产代码不再导入 `application`。
- 所有迁移先使用类型别名，保持 Go 类型身份与 JSON 逐字兼容。

## 核心端口

GUI 不需要新万能接口，只调整现有端口引用：

```go
type DriverPortSet struct {
	Catalog      port.Catalog
	Reads        port.Reads
	EventReads   port.EventReads
	Lifecycle    port.SessionLifecycle
	Turns        port.Turns
	Answers      port.Answers
	Observations port.Observations
	Residency    port.Residency
	// 其余按真实 Wails 调用面逐格保留
}

type DriverOptions struct {
	DriverID         string
	InitialSessionID string
	Report           func(string)
}
```

`gui.Dependencies` 保持“一格端口一个 owner”的结构，不增加
`Tasks()/MCP()/All()` 一类能力发现口。

## 实现步骤

### M0：建立红测和体积账本

| 文件 | 改动 |
|---|---|
| `test/runtime_topology_baseline_test.go` | 新增 `./gui` 与未来 `./infra/gui` 的闭包谓词 |
| `test/split_frontend_gate_test.go` | 增加 test-facade/TUI/headless 回流判据 |
| `test/gui_contract_wire_test.go` | 新增 Snapshot/Event/ReplayResult JSON golden |
| `docs/2026-11-10-gui-slimming/baseline.md` | 记录当前包闭包、文件面、二进制尺寸、测试命令 |

初始门禁应失败：

```text
./gui 闭包包含 application/assembly
./gui 闭包包含 backend/*
./gui 闭包包含 store/*
gui-tag 根产物包含 sessiondapp/hubapp/monoapp/tui/headless
```

通过条件：

- 每个失败都能指向唯一禁止包；
- 门禁有变异自证，不会因包改名或空列表静默通过；
- 基线记录包含产物 SHA256 与准确字节数。

### M1：切断 TUI/headless/test-facade

| 文件 | 改动 |
|---|---|
| `boot/frontendapp/entry/test_facade.go` | 删除；把相关测试移入 entry 包或专用测试夹具 |
| `boot/frontendapp/entry/split_tui_dependencies.go` | 增加 `//go:build !gui` |
| `boot/frontendapp/entry/tui_loop.go` | 增加 `//go:build !gui` |
| `boot/frontendapp/entry/split_frontend_gui.go` | 移除 headless 分发，只保留 GUI |
| `boot/frontendapp/entry/split_headless.go` | 加非 GUI 产品标签或迁到 headless 组合包 |
| `test/split_*_test.go` | 测试按目标产物 tag 分层 |

语义变化：

- GUI 产物不再承担 `-frontend=headless`；headless 继续由通用 `seelex` 或独立产物提供。
- TUI、headless 的用户能力不删除，只从 GUI 二进制移出。

验收：

```text
go list -tags "gui,desktop,production" -deps ./boot/frontendapp/entry
```

结果中不得出现 `tui`、`headless`。

### M2：supervisorapp 与实现层解耦

| 文件 | 改动 |
|---|---|
| `boot/supervisorapp/dependencies.go` | 去掉 `hubapp`、`sessiondapp` 导入 |
| `boot/supervisorapp/residency.go` | 改用 `internal/startup.ResolveSessiondBinary` 与 `boot/shared` 角色词表 |
| `boot/supervisorapp/diagnose.go` | `OrUnknown` 下沉 `internal/buildinfo` 或 shared |
| `boot/hubapp/hub_endpoint.go` | endpoint/path/state-dir 下沉 leaf 包，server 改为消费 |
| `boot/hubapp/exports.go` | 实例锁公共能力下沉 leaf 包，server 改为消费 |
| `internal/localhub/README.md` | 若新增本地 hub 发现包，记录职责、依赖、测试 |

建议落点：

- 进程产物名、角色名、二进制探测：`internal/startup` + `boot/shared`。
- hub endpoint、install id、状态目录、实例锁：`internal/localhub`
  或现有更合适的零业务 leaf 包；不能留在 `boot/hubapp` 后由 supervisor 反向依赖。
- host hello/board state 读取：继续走 `driver/hubclient` 或 `internal/hubwire`，
  不再复用 sessiondapp 的 host socket 类型。

验收：

```text
go list -deps ./boot/supervisorapp
```

不得包含：

```text
application/*
backend/*
store/*
boot/hubapp
boot/sessiondapp
tui
headless
```

同时运行现有 supervisor 真进程测试，证明拉起 hub/sessiond、探测、级联收尾行为不变。

### M3：独立 GUI 产品组合根

新增：

- `infra/gui/main.go`
- `infra/gui/README.md`
- `boot/supervisorapp/gui.go`：`ServeGUI`，只校验 GUI + split 并复用 `SplitServe`

入口仍遵守五步：

```text
BindFlags -> flag.Parse -> pprof hook -> version/diagnose -> ServeGUI
```

不复制装配：

- `internal/startup` 保留 flag 权威定义。
- `supervisorapp` 保留 split/hub 拉起流程。
- `infra/gui` 只选择 GUI 产品。
- 通用根 `seelex` 继续支持所有前端，不删除。

构建切换：

| 文件 | 改动 |
|---|---|
| `scripts/build-dev.sh` | `seelex_gui` 从 `.` 改为 `./infra/gui` |
| `scripts/build-jobs.sh` | GUI job 目标改到 `./infra/gui` |
| `Makefile` / release 脚本 | 同步 GUI 构建目标 |
| `.github/workflows/ci.yml` | GUI 构建闭包门禁 |

保留临时变量作为回滚点：

```text
SEELEX_GUI_BUILD_PACKAGE=./infra/gui
```

如果新入口失败，可切回 `.`；切换稳定后再删除回退变量。

### M4：GUI 改为 contract-only

按以下顺序迁移，每一步只改一个能力面：

1. `view_stream.go`：`application.Event/ReplayResult` → `protocol.Event/ReplayResult`。
2. `bridge.go` 事件 relay：事件 kind 与常量改用 contract。
3. `Snapshot/SessionSnapshot/SessionInfo/TranscriptEvent` 改 contract。
4. 账号、建议、搜索、工具结果、性能、Prompt 类型改 contract/dto。
5. `shutdown.go` 的 running 判定改 protocol 常量。
6. `driver_deps.go` 的输入补全过滤改 `dto.FilterSuggestions`。
7. 删除 GUI 生产文件的 `application` 导入。

不得复制类型或写转换函数；目标类型与旧 `application` 别名保持同一身份。

验收源文件判据：

```text
gui/**.go（排除 *_test.go）不得 import seelex/application
```

验收闭包判据：

```text
go list -deps -tags "gui,desktop,production" ./gui
```

允许的仓库内部包应只剩：

```text
contract
contract/dto
contract/hub
contract/protocol
driver/boardview
driver/port
gui
gui/terminal
```

#### M4 收口记录（2026-12-11）：投影下沉，闭包归零

M4 验收判据（`test/runtime_topology_baseline_test.go` 的
`TestGUIClosureIsContractOnly`）曾红 18 个仓库内部包：

```text
backend/engine/context/seelectx{,/snapshot,/tokens,/compactor,/provider}
kernel/{event,limit,state,sessionpolicy,session}
store/{root,internal/layout,context,internal/textsanitize,board,project,session}
middle/protocol/model
```

根因是**一条边**：`gui/driver_deps.go` 为调用
`kernel/session.ProjectConversationEvents`（纯函数，只依赖
`contract/protocol` 与 `contract/dto`）import 了整个 `kernel/session`；其余 17 个
包都是它的传递闭包。按 F1 先例采取**真解耦**而不是扩表：

- 唯一实现下沉至 `contract/protocol/conversation_projection.go`
  （`ProjectConversationEvents` / `ConversationProjectionPolicy`），
  判据与实现逐字搬运，无第二份；
- `kernel/session/projection.go` 退化为同身份别名 + 一层兼容转发，登记删除条件
  （包内 archive/fork 与其余调用方改为直连契约后删除）；
- `gui/driver_deps.go` 改为直接消费 `protocol.ProjectConversationEvents`，
  生产文件不再 import `kernel/session`。

因此本方案**不扩充** `guiClosureAllowlist`：门禁的允许集保持 M4 原文。任何新的
`gui → kernel/store/backend/middle` 直接 import 都会让该门禁再次变红，仍按
“先修订方案并说明理由”处理。若后续确实需要保留新的闭包成员，必须在此节追加
“为什么必须保留 / 收缩里程碑 / 责任人或触发条件”，并逐条登记理由。

### M5：删除根包全家桶构建

在 M1-M4 全部通过后：

- `seelex_gui.exe` 只从 `infra/gui` 构建。
- 根 `.` 保留为通用/诊断入口，不承担瘦 GUI 产物。
- 更新版本面检查，四个产物仍输出相同的 `Version` / `proto`。
- 更新 GUI 启动项和 guidev 发布布局，确保工作目录、`.seelex`、`config/`、`plugins/`
  仍相对 guidev 根解析。
- 更新 `gui/README.md`，删除“GUI 仍可能链接 TUI observer”的现状描述。

### M6：Bridge 维护性拆分（阶段 1 已完成 2026-11-11；阶段 2 决议不做）

> **执行结果**：bridge.go 1686→921 行，85 个方法按域迁入 5 个新文件（session/policy/
> workspace/team/schedule）；终端域本就在既有 terminal_bridge.go（方案表的
> bridge_terminal.go 不需要创建）；导出方法名集合与接收者逐字不变，门禁/测试全绿。
> 证据见 [code-changes.md](code-changes.md) M6 章节。
> **阶段 2（拆 Wails 绑定对象）决议不做**：波及前端 115 调用点 + 27 测试文件，
> 7 类 bug 中 6 类运行时才暴露，优点 6 项中 4 项已被端口层/阶段 1 覆盖。
> 重开触发条件：前端拆多应用 / Wails 级暴露面隔离需求 / 方法数失控（200+）。

### （原方案文本存档）Bridge 维护性拆分

按领域拆文件，不改变 Wails 方法名：

| 新文件 | 方法族 |
|---|---|
| `bridge_session.go` | 会话、目录、提交、恢复、删除、归档 |
| `bridge_workspace.go` | workspace、文件、Git、环境 |
| `bridge_policy.go` | 权限、账号、角色、插件 |
| `bridge_team.go` | 子代理、teammate、工作项、工具记录 |
| `bridge_schedule.go` | 定时任务 |
| `bridge_terminal.go` | 终端 |

先保持 `*Bridge` 接收者和方法名不变，只降低单文件规模。若之后要让 Wails 绑定多个
对象，必须另做兼容设计，不能直接改前端 RPC 名称。

### M7：前端资产优化（可选，第二阶段）

按以下顺序，不先破坏单 exe 可启动性：

1. 统计每个前端模块是否被 `app.js` 静态导入。
2. 将团队看板、轨迹、文件预览、终端等可选大模块改为动态 import。
3. 为首次打开可选面板保留明确加载态和失败降级。
4. 最后才评估把更多核心资产移到外部 `frontend/`；该方案会改变发行形态，必须单独确认。

不应先把 `gui/frontend/dist` 当作构建缓存清理；它当前是 240 个 Git 跟踪的运行时资产。

## 测试策略

### 结构测试

- `./gui` 闭包只包含 contract、driver/port、driver/boardview、gui 自身。
- `./infra/gui` 闭包不含 owner/engine/TUI/headless。
- `./boot/supervisorapp` 闭包不含 hub/sessiond 实现。
- GUI 生产文件禁止直接导入 `application`。
- GUI tag 的 frontend entry 不包含 TUI/headless。

### 行为测试

- 现有 `go test ./gui` 与 GUI tag 测试继续通过。
- `TestSplitGUISubmitReachesTheSessiondRow` 真进程链通过。
- hub/sessiond 拉起、复用、探测和级联收尾测试通过。
- 终端、窗口关闭、托盘、单实例锁、事件 replay/catch-up 测试通过。

### Wire 兼容

- Snapshot、SessionInfo、ToolResultPage、Event、ReplayResult 使用固定 JSON golden。
- 迁移前后对同一测试输入生成 JSON，要求字节级一致。
- 前端 `node --test gui/frontend/dist/*.test.mjs` 通过。
- `python scripts/check_gui_ports.py` 通过。

### 构建验证

```text
gofmt -l .
go build ./...
go build -tags "gui,desktop,production" ./infra/gui
go vet ./...
go test ./... -count=1 -timeout=120s
go test ./test/ -count=1
node --test gui/frontend/dist/*.test.mjs
bash scripts/version-surface-check.sh --expect <version>
```

Windows 无 CGO 时不能声称 race 已执行。

## 体积验收

结构门禁优先，字节数作为趋势指标：

1. M1 后：GUI tag 闭包不再包含 `tui/headless`。
2. M2 后：`supervisorapp` 不再包含任何 owner/engine 实现。
3. M4 后：`./gui` 内部闭包由 94 个包降到目标不超过 10 个包。
4. M5 后：`infra/gui` 产品闭包不含 mono/hub server/sessiond/engine/store。
5. 二进制目标：在当前 33.20 MB 基础上先回到历史优化档约 29 MB；
   完成 contract 收口后再以“至少再下降 20%”作为阶段目标重新建立 ratchet。
6. 不把未经多平台实测的具体字节数直接写成永久 CI 常量；先记录基线和阈值，
   连续三次稳定构建后再收紧。

## 文档更新

| 文档 | 内容 |
|---|---|
| `gui/README.md` | GUI 只消费 contract/driver port；独立产品入口；真实体积与资产策略 |
| `boot/supervisorapp/README.md` | 只编排进程，不链接 hub/sessiond 实现 |
| `infra/gui/README.md` | GUI 产品生态位、入口、构建、测试与禁止依赖 |
| `boot/frontendapp/README.md` | GUI/TUI/headless 的构建标签和产品边界 |
| `contract/README.md` | 事件信封归属和类型身份规则 |
| `docs/2026-10-24-session-resume-performance/README.md` | 链接本方案的后续阶段，不覆盖历史记录 |

## 回滚方案

1. M1-M5 每阶段独立验收，失败只回滚当前阶段。
2. M3 构建切换保留 `SEELEX_GUI_BUILD_PACKAGE`；新入口失败时切回 `.`。
3. contract 迁移使用类型别名，回滚不需要数据迁移。
4. supervisor 拆依赖保留旧函数的行为测试；leaf 包只是搬实现，不保留两份判据。
5. GUI 前端资产不在核心阶段移动，避免发布布局和用户运行目录同时变化。
6. 回滚二进制不会触碰 `.seelex`、配置、插件或会话数据。

## 实施前待确认

1. 是否允许 `seelex_gui.exe` 不再承载 `-frontend=headless`，由通用 `seelex`/独立
   headless 产物承担该形态。
2. 是否接受最后阶段把更多前端核心资产外置到 `frontend/`；这会牺牲“单拷 exe 可完整运行”。
3. Bridge 领域拆分是否作为同批交付，还是等二进制瘦身稳定后单独做维护性批次。

请确认本方案。确认后再按 M0 红测开始编码。
