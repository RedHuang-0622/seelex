# GUI 依赖减枝与体积收敛方案

> 状态：规划，尚未实施。
>
> 目标产物：`seelex_gui.exe`（Windows，`-tags "gui,desktop,production"`）。
> `seelex-sessiond.exe` 继续保留 Store、Engine、Tool、MCP、Plugin 和团队执行面。

## 1. 设计目标

GUI 在 split 拓扑下只是驱动：

1. 不包含 `boot/monoapp`、`boot/sessiondapp`、`boot/hubapp`。
2. 不包含 TUI、headless、Bubble Tea。
3. 不包含整个 `application` 实现树；只允许无引擎依赖的前端契约叶包。
4. 不包含 `backend/*` 与 `store/*`。
5. 保留 Wails/WebView2、systray、`driver/*`、`contract/*`、链路与轻量纯函数。
6. 启动、单前端关闭、全局退出和复用在线 hub 的行为保持不变。

“不包含”指 `go list -deps -tags "gui,desktop,production" .` 的传递闭包中不得出现，
不是仅靠源码搜索或链接器偶发删除。

## 2. 当前事实

### 2.1 体积

官方参数 `-trimpath -buildvcs=false -ldflags "-s -w -buildid="` 下：

| 产物 | 当前体积 |
|---|---:|
| GUI | 33.15 MiB |
| sessiond | 26.56 MiB |
| hub | 6.68 MiB |

未 strip 的 GUI 是 45.63 MiB，其中 12.48 MiB 是符号与 DWARF；这不是本方案的主要目标，
正式构建已经使用 `-s -w`。

### 2.2 依赖闭包

| 产物 | 总依赖包 | 本仓库包 | backend | application | store | tui/headless |
|---|---:|---:|---:|---:|---:|---:|
| GUI | 747 | 190 | 47 | 54 | 18 | 3 |
| sessiond | 621 | 167 | 47 | 47 | 17 | 0 |
| hub | 307 | 74 | 10 | 15 | 16 | 0 |

GUI 比 sessiond 多出的主要是 Wails、systray、GUI/TUI 与窗口生态；但 GUI 同时错误地携带了
sessiond 的大部分执行依赖。

### 2.3 五条实际污染路径

| 总闸门 | 当前依赖链 | 带入内容 |
|---|---|---|
| 根入口 | `seelex -> boot/monoapp` | Application、Backend、Store、headless |
| 启动配置 | `seelex -> internal/startup` | Plugin、Permission、Prompt assets、bootseed、`store/root` |
| Split 编排 | `boot/supervisorapp -> boot/sessiondapp` | 整个 sessiond 装配与引擎 |
| 身份/发现 | `boot/supervisorapp -> boot/hubapp` | hub 服务端、Store、session |
| 前端分发 | `boot/frontendapp/entry` 的无标签文件 -> `tui` / `headless` | Bubble Tea、TUI、headless |
| GUI 门面 | `gui -> application` | `application/assembly -> backend/* -> store/*` |

`gui` 的生产代码实际只用到以下前端契约：

- `kernel/event`: Event、EventKind、Subscription、ReplayResult 与事件常量；
- `contract/protocol`: Snapshot、SessionSnapshot、SessionInfo、Message、Tool、PerfStats 等；
- `contract/dto`: Account*、Suggestion、PromptLayer、SearchResult 等；
- `application/input`: 仅 `FilterInputSuggestions` 这一条无状态纯函数；
- `application/observability`: 只有诊断文本需要时允许。

所有当前 `gui` 使用的 `application.*` 类型都能追到上述契约叶包，不存在必须依赖
`application.Service` 的生产调用。

## 3. 目标依赖图

```text
main GUI entry
  -> boot/supervisorapp-lite
       -> boot/frontendapp/entry/gui
            -> gui
                 -> driver/hubclient
                 -> driver/port
                 -> contract/*
                 -> kernel/event
                 -> Wails / systray
       -> internal/hubstate
       -> driver/hubhost
       -> internal/launch flags / sessiond binary resolution

sessiond
  -> Store / Engine / Tool / MCP / Plugin / Application

hub
  -> application/hub
  -> Store indexes / leases
```

`application`、`backend`、`store` 只留在 sessiond/hub 侧。

## 4. 设计模式选择

| 模式 | 语言实现 | 应用位置 | 理由 |
|---|---|---|---|
| Strategy | build-tag 选择 `serveGUI` / `serveDefault` | 根入口 | 形态差异在装配入口，不污染共享 main |
| Ports & Adapters | 消费方定义窄接口 | supervisor、GUI | hubhost/hubstate 只依赖契约，不拉 owner |
| Facade | 只做同一身份 alias | 兼容旧导出 | 新 owner 唯一，旧名字仅迁移期转发 |
| Composition Root | 按产品装配 entry | `boot/frontendapp/entry/gui` | GUI 只装 GUI，不用运行时拒绝代替编译隔离 |

## 5. 方案对比

| 维度 | A：纯 GUI 构建画像（推荐） | B：新建 `cmd/gui` 独立入口 | C：只改 linker 参数 |
|---|---|---|---|
| 耦合度 | 低：拆掉五条污染边 | 最低：入口独立，但需要迁移构建系统 | 高：依赖仍全部存在 |
| 包体积收益 | 高：可删除 300 左右无关包 | 高，与 A 相同 | 很低：已有 `-s -w` |
| 可测试性 | 高：`go list -deps` 可直接门禁 | 高 | 低：只能测最终体积 |
| 实现成本 | 中 | 中高 | 低 |
| 改动面 | main、startup、supervisor、entry、gui import | 再加 cmd 目录、Makefile、发布布局 | 构建参数 |
| 可回滚性 | 高：按阶段拆提交 | 中：路径与脚本一起变 | 高但无效 |
| 语义风险 | GUI 不再支持 mono | 同 A | 无收益 |

结论：先做 A。A 完成后可视需要再做 B，把产品入口进一步物理隔离；C 只能作为临时验证，
不能作为交付方案。

## 6. 实施步骤

### M0：冻结基线

1. 新增 `test/gui_dependency_budget_test.go`。
2. 测试内部执行 `go list -deps -tags "gui,desktop,production" .`。
3. 禁止前缀：

```text
github.com/RedHuang-0622/seelex/boot/monoapp
github.com/RedHuang-0622/seelex/boot/sessiondapp
github.com/RedHuang-0622/seelex/boot/hubapp
github.com/RedHuang-0622/seelex/tui
github.com/RedHuang-0622/seelex/headless
github.com/RedHuang-0622/seelex/backend/
github.com/RedHuang-0622/seelex/store/
github.com/RedHuang-0622/seelex/application/assembly
github.com/charmbracelet/
```

4. 记录基线：747 总包、190 本仓库包、33.15 MiB。
5. 门禁先红，后续每阶段只允许下降，不新增白名单。

### M1：拆分重型 `internal/startup`

当前 `internal/startup` 同时拥有 flag、路径、Plugin、权限、bootseed 和 `store/root`。
由于 Go 以 package 为单位编译，GUI 只 import `BindFlags` 也会把整棵引擎图带进来。

改为：

| 新包 | 内容 | 允许依赖 |
|---|---|---|
| `internal/startup/flags` | Flags、BindFlags、TopologyExplicit | flag、time、buildinfo |
| `internal/startup/launch` | frontend mode、GUI appearance path、exe path、sessiond binary resolve | 标准库、contract/dto |
| `internal/startup/pluginconfig` | PluginRootChain、权限配置 | backend/engine/plugin、Seele permission |
| `internal/startup/enginepaths` | RuntimeLimitsPath、数据根锁、bootseed | backend、store/root |

规则：

1. 根入口和 supervisor 只 import `startup/flags`、`startup/launch`。
2. GUI split 不解析 Store 锁，也不探测 Plugin；`-store` 原样交给 hub，由 hub/sessiond
   做唯一的数据根仲裁。
3. `internal/startup` 旧导出只保留一层 alias，登记删除里程碑。

验收：GUI 依赖闭包不再出现 `backend/*`、`store/*`、`internal/bootseed`、
`kernel/prompt/assets`。

### M2：隔离前端 entry

现状：

```text
boot/frontendapp/entry
  split_tui_dependencies.go   (无 build tag, imports tui)
  tui_loop.go                 (无 build tag, imports tui/bubbletea)
  test_facade.go              (无 build tag, imports tui/headless)
  split_headless.go           (无 build tag, imports headless)
  split_frontend_gui.go       (gui, imports gui + headless)
```

改为：

1. `split_tui_dependencies.go`、`tui_loop.go` 加 `//go:build !gui`。
2. `split_headless.go` 改为独立 `headless` 产品文件，不进入 GUI。
3. `test_facade.go` 迁到 `_test.go` 或测试辅助包，不进入任何生产二进制。
4. `split_frontend_gui.go` 只 import `gui`，删除 `headless` 分支。
5. GUI 的 `splitWiredFrontends` 只保留 `{"gui"}`；TUI/headless/backend 由入口层给出明确的
   “本产物不含”错误。

验收：GUI 闭包无 `tui`、`tui/splash`、`headless`、`bubbletea`、`lipgloss`。

### M3：拆分 supervisor 的运输依赖

#### `hubstate`

新建 `internal/hubstate`，接管：

- `HubEndpoint`、Read/Write/Remove；
- `DefaultHubStateDir`；
- `DeriveInstallID`；
- `InstanceLock` 与平台实现；
- `ErrHubAlreadyRunning`、`ErrHubEndpointMissing`。

`boot/hubapp` 与 `boot/supervisorapp` 都改用它；`boot/hubapp` 只保留同身份 alias。
`ProcessAlive` 如需共用，迁到 `internal/process`，不放 `store/root`。

#### `hubhost`

新建 `driver/hubhost`，把 `boot/sessiondapp/hostsock.go` 的 JSONL host transport 移出：

- hello、call、Respond、inbound、drain/kill；
- 只依赖标准库、`contract/hub`、`internal/hubwire`；
- 不依赖 Application、Backend、Store。

`boot/sessiondapp` 与 `boot/supervisorapp` 都消费这一实现。

#### sessiond 启动参数

- 直接使用 `internal/startup/launch.ResolveSessiondBinary`；
- `SessiondRoleSession` 移到 `contract/hub` 或 launch 常量；
- `OrUnknown` 迁到 `internal/buildinfo`。

验收：`boot/supervisorapp` 的传递闭包不再出现 `boot/sessiondapp`、`boot/hubapp`、
`application/*`、`backend/*`、`store/*`。

### M4：移除 GUI 对 `application` 门面的依赖

修改文件：

- `gui/bridge.go`
- `gui/view_stream.go`
- `gui/driver_deps.go`
- `gui/shutdown.go`

映射规则：

| 当前名 | 新来源 |
|---|---|
| `application.Event*`、`EventKind`、`Subscription`、`ReplayResult` | `kernel/event` |
| `Snapshot`、`SessionSnapshot`、`SessionInfo`、`Message`、`PerfStats` | `contract/protocol` |
| `Account*`、`Suggestion`、`PromptLayer`、`SearchResult` | `contract/dto` |
| `FilterInputSuggestions` | `application/input`（仅此叶包） |
| `AccountWindowPresets`、`AccountRoles` | `contract/dto` |

要求：

1. 不建立第二个 DTO；只改 import 和类型限定名。
2. Wails 反射仍看到同一底层 Go 类型，因为现有 `application.*` 本来就是 alias。
3. 若出现真实行为函数，先判断归属；不得复制到 GUI。

验收：GUI 闭包不含 `application/assembly`、`application/admin`、`application/session` 等
实现 / 聚合包；允许清单最多保留 `application/input` 与可选的 `application/observability`。

### M5：纯 GUI 入口，移除 mono 分支

将根入口拆成：

| 文件 | build tag | 职责 |
|---|---|---|
| `main.go` | 无 | flags、版本、pprof、拓扑解析、调用 `serveTopology` |
| `main_serve_gui.go` | `gui` | 只 import supervisor；只接受 split |
| `main_serve_default.go` | `!gui` | 保留 TUI/headless 的 mono + split 选择 |

产品语义：

1. `ps` GUI 产物只接受 `-topology=split`。
2. `-frontend=gui -topology=mono` 返回明确错误，不再静默装入引擎。
3. 如果仍需 mono GUI，另建显式 tag 和独立产物，不能污染默认 GUI。

验收：GUI 闭包不含 `boot/monoapp`，也不含仅 mono 才需要的 Application、Backend、Store。
`--version`、`--diagnose`、split 启动复用 hub 的行为保持逐字兼容。

### M6：删除过渡面与收口

1. 删除 M1-M5 产生的旧 alias、测试专用生产 facade 和旧标签分支。
2. 更新 `gui/README.md`、`boot/frontendapp/README.md`、`boot/supervisorapp/README.md`、
   `internal/startup/README.md`。
3. 记录导入闭包和体积前后对照。
4. 不删除 sessiond 的 Store/Engine 依赖。

## 7. 子任务编排

基线提交完成并建立 goal 后，根 Agent 按以下批次派发；子代理不得继续派生代理，也不得
commit、push、clean、reset、rebuild 或 release。

### 第 1 批（最多 3 路并行）

| Agent | 里程碑 | 独占文件/目录 | 交付 |
|---|---|---|---|
| A | M0 | `test/gui_dependency_budget_test.go`、`docs/2026-11-06-gui-dependency-pruning/baseline*` | 红灯门禁、包数/体积报告、变异自证步骤 |
| B | M1 | `internal/startup/**` | flags/launch/pluginconfig/enginepaths 边界与新包测试 |
| C | M2 | `boot/frontendapp/entry/**`、对应的 entry 测试 | GUI 闭包去除 TUI/headless/Bubble Tea |

第 1 批共同禁令：

1. 不改 `main.go`；这是 M5 的总装配改动，避免 A/B/C 冲突。
2. 不删除旧兼容 alias；M6 统一收口。
3. 不修改 `gui/**`；这是 M4 的独占面。
4. 交付必须包含首次红灯、转绿日志、`go list -deps` 前后差异和未触碰文件清单。

### 第 2 批（第 1 批验收后）

| Agent | 里程碑 | 独占文件/目录 |
|---|---|---|
| D | M3 | `boot/supervisorapp/**`、`boot/sessiondapp/hostsock.go`、`boot/hubapp/**`、新增 `internal/hubstate/**`、`driver/hubhost/**` |
| E | M4 | `gui/**` |

D 与 E 文件互斥，可并行。D 必须保持 host transport 只有一份实现；E 只替换类型来源，
不得复制功能函数。

### 第 3 批（依赖前两批）

| Agent | 里程碑 | 独占文件/目录 |
|---|---|---|
| F | M5 | 根目录 `main*.go`、GUI entry 的最终接线、相关构建/启动测试 |
| 根 Agent | M6 | M1-M5 验收、alias 清理、README、最终体积和依赖闭包报告 |

M5 必须在 M1 的轻量 startup 包和 M3 的 supervisor-lite 已转绿后开始。M6 不交给
子代理，由根 Agent 统一做跨文件删除与最终验收。

## 8. 预期收益

不承诺未测量数字，但可给出工程目标：

| 指标 | 基线 | 第一阶段目标 | 最终目标 |
|---|---:|---:|---:|
| GUI 总依赖包 | 747 | ≤600 | ≤500 |
| GUI 本仓库包 | 190 | ≤130 | ≤90 |
| backend 包 | 47 | 0 | 0 |
| store 包 | 18 | 0 | 0 |
| application 实现包 | 54 | ≤2 | ≤2 |
| tui/headless 包 | 3 | 0 | 0 |
| stripped GUI | 33.15 MiB | ≤30 MiB | 24-27 MiB |

Wails/WebView2 与 Go runtime 是硬底座，不应把目标写成十几 MiB 的不可兑现承诺。

## 9. 测试与门禁

### 结构门禁

```text
go list -deps -tags "gui,desktop,production" .
```

必须满足：

- 禁止前缀零命中；
- 允许的 `application/*` 只含明确白名单；
- 包总数和本仓库包数不高于 ratchet。

### 行为门禁

```text
go test ./gui ./driver/hubclient ./application/hub/server -count=1
go test -tags "gui,desktop,production" ./boot ./boot/frontendapp ./boot/supervisorapp -count=1
go test ./test -run "Split|Frontend|Residency|Shutdown" -count=1
```

### 构建与体积

```text
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
go build -tags "gui,desktop,production" -trimpath -buildvcs=false \
  -ldflags "-s -w -buildid= -H=windowsgui" -o seelex_gui.exe .
```

记录：

- 文件字节数；
- `go list -deps` 包数；
- `go tool nm -size` 中 `go:string.*`、`runtime.pclntab`、`type:*` 的大小；
- 前端资源仍可加载；
- 启动复用在线 hub；
- 单前端关闭不级联；
- 全局退出顺序仍是 sessiond → frontend → hub。

### 变异自证

门禁测试必须能识别一次人为回退：在一个 GUI 可达文件中临时加入
`import _ "github.com/RedHuang-0622/seelex/backend/engine/plugin"`，测试必须红；移除后绿。
否则“零命中”可能只是扫描路径写错。

## 10. 回滚方案

按 M1-M5 分提交，每一阶段独立可回滚：

1. M1 可回滚 startup 子包与 import；
2. M2 可回滚 build tags，恢复多前端 entry；
3. M3 可回滚 transport 搬家，但不得复制旧实现；
4. M4 可回滚 GUI import 映射；
5. M5 可回滚 GUI 入口文件，恢复 mono。

每个 commit 都保留 `go list` 闭包快照和体积日志。若 GUI 功能回归，只回滚最后一批，
不要恢复已经删除的第二实现。

## 11. 循环依赖检查

目标依赖方向：

```text
main -> boot entry -> gui -> driver/port, contract, kernel/event
main -> supervisor -> internal/hubstate, driver/hubhost, frontendapp
sessiond -> application/assembly -> backend/store
hub -> application/hub -> store
```

禁止：

```text
gui -> application/assembly
supervisor -> sessiondapp
supervisor -> hubapp
driver -> application/backend/store
contract -> implementation
internal/startup/flags -> engine/store
```

## 12. 停止条件

遇到以下任一情况先停止并重新评审：

1. GUI 生产代码确实调用 `application.Service` 的某个方法，不能只用 contract 替代；
2. 移除 hubapp/sessiondapp 会迫使 supervisor 复制 endpoint/lock/host transport；
3. TUI/headless 测试需要进入 GUI 生产闭包；
4. Wails 类型反射因 import 迁移改变前端 wire；
5. 第一轮拆包后体积没有下降，说明仍有未识别的总闸门。
