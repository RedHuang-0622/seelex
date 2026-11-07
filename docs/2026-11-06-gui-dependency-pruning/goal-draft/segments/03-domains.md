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
