# wi-p4-tui-wire：TUI 切驱动端口（判据 1/3 已达成，判据 2 待人 e2e）

> 里程碑 P4 / 角色 driver。日期：2026-11-03。
> 前置：`docs/2026-11-02-driver-remote-ports/README.md`（§7 = 只读协议 + hubclient 已落）、
> `docs/arch/session-split-implementation-spec.md` §4 P4。

## 0. 三句话结论

1. **判据 1 达成**：`go list -deps ./tui` 里 `application|store|backend` 包数 **54 → 0**。
   `tui` 的 seelex 依赖面只剩三个契约包（`contract/dto`、`contract/protocol`、`kernel/event`）
   加它自己。断言写成了可执行判据：`test/tui_imports_test.go`。
2. **TUI 的十个端口已全部改成契约类型**（不再引用 `application.Snapshot` /
   `application.Subscription` / `application.Suggestion` / `application.ToolRecordBoard`），
   `boot/frontend_tui.go` 的十个绑定原样成立——**端口面与装配面之间不再有实现层类型**，
   换成 `hubclient` 只是同一个函数里的六行替换，`tui` 不用再改。
3. **判据 2（真跑一轮线上帧）未达成，如实标"待人 e2e"**：板子的只读面还没接到 store
   （`boot/hub.go` 的 `Reads` 仍为 nil，`wi-p4-store-reads` 未落），且
   `Completion` / `Effort` / `Queue` / `ToolRecord` 四个端口**没有任何线上方法**。
   现在切到 hubclient 必然得到一个"历史为空、四个面板同时退场"的 TUI——正是本项
   明令禁止的"编译得过、跑起来是空的"中间态。没有拿注入假端口冒充真读数。

## 1. 改了什么

| 文件 | 改动 |
|---|---|
| `contract/dto/suggestion.go`（新） | sigil 词表（`/` `#` `$`）+ `Suggestion` + `Parse/HasSigilPrefix/SigilOf/Sigils` 落到契约层。理由：驱动要画补全列表，但为三个常量拖进 `application/*` 整张图没有道理 |
| `application/input/suggestions.go` | 对上面做**别名与转发**（`Suggestion` / `Sigil*` / `Parse` / `HasSigilPrefix` / `SigilOf`），词表仍然只有一份；候选目录仍在应用层注入 |
| `tui/*.go`（13 个文件） | `application.X` → `protocol.X`（= `contract/protocol`，`Snapshot`/`Message`/`ChatState`/`PlanState`/`ToolRecordBoard`/`SessionInfo`…）、`event.X`（`Subscription`/`Event`/`EventHub`）、`dto.X`（`Suggestion`/`Sigil*`） |
| `tui/history.go`（新） | 历史翻页两条纪律：自动翻页步长 = `window/4`；视口按**行身份锚点**守恒（`captureHistoryAnchor` / `applyHistoryAnchor`）。锚点行消失时不动视口，不猜 |
| `tui/history_cmd.go`（新） | `loadOlder()`：记锚点 → 按 1/4 窗步长请求上一页 |
| `tui/tui.go` | `pgup` / `home` 的自动翻页走 `loadOlder()`（`0`=整窗的旧行为退场）；新增 `loadMoreMsg` 分支：翻页回执 → 重取快照 → 按锚点平移视口 |
| `tui/history_test.go`（新） | 三条判据：步长口径；**相邻页重叠 + 锚点守恒**（接缝行仍在窗口里、视口下移 = 新增渲染行数）；无锚点不得挡住翻页 |
| `boot/frontend_tui.go` | 十个绑定的注释重写：写明端口类型已全部来自契约、切换点就是这一个函数、以及"现在为什么不切"的两条阻塞（代码逻辑不变：仍是 owner 指针直给） |
| `test/tui_imports_test.go`（新） | 判据 1 的可执行断言：`go list -deps ./tui` 的**传递闭包**里不得出现 `application|store|backend`，且必须依赖 `contract/protocol` |

十个端口与契约类型的对应：

| # | 端口 | 契约类型 | 线上方法 |
|---|---|---|---|
| 1 | `Snapshot` | `protocol.Snapshot` | `session.snapshot`（有；store 侧未装配） |
| 2 | `Events` | `event.Subscription` / `event.Event` | `observer.register` + 推送（有） |
| 3 | `Submission` | — | `turn.on`（有） |
| 4 | `Completion` | `dto.Suggestion` | **无** |
| 5 | `Interaction` | `protocol.Interaction` | `interaction.answer`（有） |
| 6 | `Lifecycle` | — | `turn.off`（有） |
| 7 | `Effort` | — | **无** |
| 8 | `History` | `protocol.Snapshot`（窗口） | `session.history`（有；store 侧未装配） |
| 9 | `Queue` | — | **无** |
| 10 | `ToolRecord` | `protocol.ToolRecordBoard` | **无** |

## 2. 判据对照

| 判据 | 状态 | 证据 |
|---|---|---|
| 1) `go list -deps ./tui` 里 `application|store|backend` = 0 | **已达成** | 改前 54 / 改后 0（§3 原始读数）；`test/tui_imports_test.go` 绿，日志打印出全部 seelex 依赖面 = `contract/dto`、`contract/protocol`、`kernel/event`、`tui`、`tui/splash` |
| 2) TUI 全流程**经线上帧** | **未达成 → 待人 e2e** | 两条阻塞见 §4。本轮跑通的是**同一批端口**的进程内实现（`boot/frontend_tui.go` 的十个绑定），`go test ./tui/... ./boot/...` 绿；没有线上帧日志，故不贴、不冒充 |
| 3) TUI 翻页相邻页重叠 ≥1 行 | **驱动侧已达成；真盘重叠待人 e2e** | `tui/history_test.go:TestAutoPagingRequestsIncrementalStepAndKeepsSeamRow`：请求条数 = `window/4`（200→50，严格小于一窗）、翻页后**接缝行仍在窗口里**（重叠 ≥1 行）、视口按锚点下移（0 → 100 = 前插 50 行 × 2 渲染行）。owner 侧同一口径的 Go 判据已存在：`application/assembly/integration/session_history_incremental_prepend_test.go` |
| 4) `go build ./...` / `-tags gui` = 0；`./tui/... ./boot/...` 绿 | **已达成** | §3 读数 |
| 5) store-reads 未落则如实标"待人 e2e" | 已按此执行 | 判据 2/3 的线上读数未提供 |

## 3. 实测读数

改之前（本项开工时，与 `docs/2026-11-02-driver-remote-ports/README.md` §2 同一口径）：

```text
$ go list -deps ./tui | Select-String 'seelex/(application|store|backend)' | Measure-Object
Count : 54
… application, application/assembly, application/assembly/continuation, application/session/history,
    store/root, store/session, store/project, store/board, store/context,
    backend/engine/context/seelectx{,/snapshot,/compactor,/provider,/lifecycle,/memory}, …
```

改之后：

```text
$ go list -deps ./tui | Select-String 'seelex/'
github.com/RedHuang-0622/seelex/contract/dto
github.com/RedHuang-0622/seelex/contract/protocol
github.com/RedHuang-0622/seelex/kernel/event
github.com/RedHuang-0622/seelex/tui/splash
github.com/RedHuang-0622/seelex/tui

$ go list -deps ./tui | Select-String 'seelex/(application|store|backend)' | Measure-Object
Count : 0
```

构建与测试：

```text
$ go build ./...                 # 0
$ go build -tags gui ./...       # 0
$ go test ./tui/...              # ok  github.com/RedHuang-0622/seelex/tui
$ go test ./boot/...             # ok  github.com/RedHuang-0622/seelex/boot
$ go test ./test/ -run TestTUIDependsOnlyOnContractLayers -v   # PASS（打印依赖面）
```

## 4. 为什么还不切 hubclient（两条阻塞，缺一条都会留下空壳 TUI）

1. **板子的只读面没接 store**：`application/hub/ports.go` 定义了 `SessionReads`，
   但 `boot/hub.go` 的 `Options.Reads` 至今无人赋値（`infra/hub/main.go` 只给了
   `HistoryWindow`）。真 hub 上 `session.snapshot` / `session.history` 仍回
   `METHOD_NOT_IMPLEMENTED`，`hello.features.read_api` = `not_wired`。此时把
   `Snapshot`/`History` 换成 `driver/port.Reads` 的 hubclient 实现，TUI 一进去就是空会话。
   → 这一块属于 **`wi-p4-store-reads`**（`store/session` 的分片路由 + head 读取）。
2. **四个端口没有线上方法**：`Completion` / `Effort` / `Queue` / `ToolRecord`。
   切远端只能为 nil，补全列表、档位旋钮（Alt+E）、队列编辑（Alt+Q）、工具记录看板
   会同时退场——这是可见行为变化，与"切端口不改行为"冲突，需要先立 `session.effort` /
   `session.queue.*` / `session.toolrecords` / 补全方法（= 再升 ProtoVersion）。

## 5. 下一步

1. `wi-p4-store-reads` 落地（`SessionReads` 适配器 + `boot/hub.go` 赋值）。
2. 回来把 `boot/frontend_tui.go` 的 `Snapshot`/`History`/`Interaction`/`Submission`/
   `Lifecycle`/`Events` 六行换成 `driver/port` 的 hubclient 实现，跑判据 2 的
   "启动 → 列会话 → 进会话 → 翻历史 → 审批一张卡 → 发消息"并贴帧日志。
3. 四个无线上方法的端口单独排期：先补协议（升版本）、再补板侧处理器、最后才换绑定；
   在那之前 `Dependencies` 里保持显式 nil，界面按既有判据退场。

## 6. 复现命令

```powershell
go list -deps ./tui | Select-String 'seelex/'
go build ./...; go build -tags gui ./...
go test ./tui/... ./boot/...
go test ./test/ -run TestTUIDependsOnlyOnContractLayers -v
go test ./tui/ -run 'History|Paging' -v
```

## 7. 裁决落地（2026-11-07）：走契约方向，门禁已对齐

§1–§4 记录的「TUI 依赖面 54→0」在 P6 期间被 `wi-p6-arch-gate-repair`（`50eb2b49`）
整体回退成 `application` 门面——因为它当时要修的两条 e2e 门禁
（`TestTUIStaysOnApplicationBoundary`、`TestFrontendDirectImportsStayInsideFacade`）
要求 TUI 只能 import `application`，与本文件的「驱动只能认契约」正好相反。

**那是两条互斥的门禁同时存在**：`e2e/` 要求走门面，`test/tui_imports_test.go`
（本文件 P4 建成）要求只认契约，不可能同时绿。两边都是类型别名
（`application.Snapshot = model.Snapshot`），所以语义没变、只翻了 import 面，
各自验收时都能自圆其说——矛盾只在 `go test ./...` 全量里才现形。

**裁决：走契约方向。** 落地内容：

| 动作 | 对象 | 结果 |
|---|---|---|
| 回退门面化 | `tui/` 15 个文件 | 恢复到 `contract/protocol` + `kernel/event` + `contract/dto` + `tui/splash` |
| 门禁换向 | `e2e/application_boundary_test.go` | `TestTUIStaysOnApplicationBoundary` 退役 → `TestTUIImportsStayOnContractLayers`（允许 `contract*`/`kernel/event`/`tui*`，禁止 `application`/`backend`/`store`） |
| 允许清单对齐 | `e2e/facade_boundary_test.go` | `frontendDirectImportAllowList["./tui"]` 改为上述 4 条 |
| 保留 | `test/tui_imports_test.go` | 判据 1 = 0（传递闭包）从此不再与 e2e 冲突 |

判据复跑：`go build ./...` = 0、`go vet ./...` = 0、
`go test ./test/ -run TestTUIDependsOnlyOnContractLayers` PASS 1.38s、
`go test ./e2e/` ok 44.4s、`go test ./...` 全量无 FAIL。

**两条门禁的分工**（都是必要的，不是重复）：
`test/tui_imports_test.go` 用 `go list -deps` 看**传递闭包**，防间接漏；
`e2e` 那条用 AST 看**直接 import**，报错能点名是哪个文件越的界。
