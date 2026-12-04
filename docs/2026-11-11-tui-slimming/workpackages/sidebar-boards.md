# 工作包 M5：TUI 侧栏三看板

批次: docs/2026-11-11-tui-slimming/（方案 plan.md M5 节 + 侧栏字符画；决策 2：数据源 bg_manage 任务为主）
前置: M4 contract-only 已冻结验收（闭包门禁绿）
执行器: opencode 单车道一波流 | token 预算 ~200k | 领域: tui/ 侧栏新增面

## 目标

TUI 主气泡流右侧新增侧栏三看板：**后台异步任务 / 子代理 / 队友**。数据全部走驱动端口与事件（与 GUI 看板同源同形），面板不自持业务状态（选中/折叠是本地视图态）。**不改既有视觉/交互语义**——现有团队看板（goalteam.go teamBoardLines）、工具记录面板保持原样，侧栏是新增面。

## 三面板数据源（权威）

| 面板 | 端口 | 事件 | 现状 |
|---|---|---|---|
| 后台异步任务 | `port.ScheduledTaskActions`（driver/port/workspace_media_actions.go:38，List/Schedule/Update/CancelScheduledTaskFor）| schedule.registered/cancelled/fired（ScheduleEventPayload，contract/dto/rolesession.go:165） | **需接线**：DriverPortSet 尚无该格 |
| 子代理 | Subagents（SubagentLister，tui/subagents.go 已有） | subagent.changed | 已有读面，补侧栏呈现 |
| 队友 | WorkItemActions（SessionLive/Page，GUI 同源） | team.changed / teammate.tool.* | teamBoardLines 已有，补注意力分层 |

**可选扩展（用户原话"在此基础上添加展开的后台会话也行，这个是关于teammate的"）**：后台任务面板内可展开显示后台会话（teammate 运行态）。若驱动端口缺对应读格，**登记后随批上报，不擅自加端口**，不阻塞三主面板。

## 文件车道（独占）

| 文件 | 操作 |
|---|---|
| tui/sidebar.go（+ 可拆 sidebar_panel_*.go） | 新增（侧栏组件：三面板、折叠、切换、窄终端轮换） |
| tui/sidebar_test.go（+ 配套） | 新增（渲染/排序/切换用例） |
| tui/dependencies.go、tui/driver_deps.go | 修改（Dependencies 增加 ScheduledTaskActions 读格；**只增不改既有格**） |
| boot/frontendapp/entry/split_tui_dependencies.go | 修改（一行接线：ports.ScheduledTaskActions → DriverPortSet，若端口名不同以 driver/port/workspace_media_actions.go 为准） |
| tui/view.go、tui/tui.go | 修改（双栏布局 + F2 折叠 + Tab/数字键；现状键位仅 ctrl+c/ctrl+q，新增不冲突键） |
| tui/live_events.go | 修改（schedule.* 事件分派入侧栏；既有分派不动） |
| tui/goalteam.go | 修改（注意力分层辅助函数供侧栏用；teamBoardLines 本体不动） |
| tui/subagents.go | 修改（侧栏呈现取数） |
| tui/README.md | 修改（登记侧栏生态位与数据源） |
| docs/2026-11-11-tui-slimming/baseline.md | 修改（追加终态体积记账） |

## 禁止触碰

- contract/、driver/、kernel/、backend/、application/（端口只读消费；缺格上报不擅自加）
- tui/ 中既有面板的渲染逻辑（goalteam.go teamBoardLines :232、tool_record_panel.go 本体）
- scripts/、根文件、其它 test/
- git commit / push 一律禁止

## 结构与交互要求（字符画为设计锚点，plan.md M5 节）

1. 侧栏默认展开、F2 折叠；三面板 Tab 或数字键 [1][2][3] 切换；窄终端（宽度不足以双栏时）自动折叠为单面板轮换。阈值写成常量并注释。
2. 注意力分层词表与 GUI 看板同源（teammate-glance 批次）：**🔔 提请注意 > ⟳ 运行中 > ✔ 完成 > · 空闲**，排序判据一处函数实现（§8：一份判据 = 一处函数），goalteam.go 与 sidebar 共用。
3. **工具 kind 图标判据已退役（2026-11-11 并发批，contract/dto/conversation_session.go:52 明文）**：`backend/tool/registry/tool_kind.go` 已删除、ToolKind 已退役——侧栏队友面板**不得**重新引入工具 kind 分类（退役判据不许复活，§8 单一实现）；teammate.tool.* 事件用注意力分层符号（🔔⟳✔·）呈现即可，不带分类图标。
4. 后台任务面板：列任务名/状态/下次触发（schedule.* 事件驱动刷新 + List 全量对账）；排队的任务与运行中的任务区分呈现。
5. 数据只经端口与事件流入，侧栏模型不自持业务状态；跨会话（当前选中会话之外）的数据呈现遵循既有 TUI 纪律（live_events.go 现有作用域做法）。
6. wire 零变化：本波不许改 contract/ 与 protocol；闭包门禁必须保持绿（sidebar 只准 import contract/{dto,protocol,hub} + driver/port + tui 内部包）。

## 非显然事实

- `contract/protocol` 目录包声明名是 `model`，import 显式别名 `protocol`。
- hubclient 每连接单观察者约束在 M4 已保持——本波**不得**新增 Observe 注册点。
- bubbletea 布局：tui/view.go 是既有渲染入口，先读它的布局假设（宽度感知在哪一层）再动双栏，避免破坏气泡流换行。
- 静态幂等键会吞同会话第二条提交——测试若涉及提交动作用 SubmitToSessionWithImagesReceipt 传唯一 id（GUI 侧教训，TUI 侧同理适用）。
- GUI 看板的注意力分层静态稿是用户逐字确认过的形态——TUI 侧栏是终端字符画语义，**词表对齐、形态按 plan.md 字符画**，不照抄 GUI DOM。

## 验证命令（交付证据必附）

```bash
go test ./tui/... -count=1
go build ./... && go build -tags tui ./... && gofmt -l . && go vet ./tui/... ./boot/frontendapp/entry/
go test ./test/ -run "TestTUIClosureIsContractOnly|TestTUIProductEntryHasNoSiblingFrontends|TestRuntimeTopologyBaseline" -count=1   # 闭包门禁保持绿
go test -tags tui ./test/ -run "TestTUI|TestSplitFrontend" -count=1
```

## 交付格式（写回 docs/2026-11-11-tui-slimming/agent-logs/sidebar-boards/output.md）

1. 验证命令输出（含闭包门禁绿）
2. 新增/改动文件清单 + 未触碰声明
3. 三面板各自的端口→事件→渲染数据流说明（一段话/面板）
4. 注意力分层判据的唯一位置（文件:行）
5. 可选扩展（后台会话展开）的处置：做了 / 登记未做（缺什么端口）
6. 终态 seelex_tui.exe 体积（build-dev.sh tui 冒烟产物 ls -l）+ 与基线 30.57 MiB 对照
7. 阻塞与未决语义（如有）

## 红线

- 不 commit、不碰车道外文件、wire 与闭包零变化
- 不改既有面板渲染语义；键位不与既有冲突
- 遇未决语义停止上报
