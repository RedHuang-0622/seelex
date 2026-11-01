# wi-p4-remote-ports：驱动端口实装（第一阶段）

> 里程碑 P4 / 角色 driver。实施依据：`docs/arch/session-split-implementation-spec.md` §4 P4。
> 日期：2026-11-02。

## 0. 三句话结论

1. **驱动侧的端口包与协议实现已落地**：新增 `driver/port`（只 import 标准库的端口 + 只读投影 DTO）与 `driver/hubclient`（`contract/hub` JSONL 上的实现），传递依赖闭包内**没有任何** seelex 实现包（`application` / `store` / `backend` … 全无）。
2. **原先"直连实现"的问题不在 `boot/frontend_tui.go` 那一行**：`tui.Dependencies` 的十个端口引用 `application.Snapshot` / `application.Subscription` 等**进程内共享类型**，`go list -deps ./tui` 因此把 `application/assembly`、`store/session`、`backend/engine/context/seelectx` 整张图拖进 TUI（§2 贴了实测输出）。只改写装配表一行换不出分层——必须先有 §3 的 DTO 边界。
3. **TUI 全量切到驱动端口被协议挡住了**：十个端口里只有 3 个（事件订阅 / 提交 / 中止）在既有线上方法表里，`Snapshot`、`History`、`Completion`、`Interaction`、`Effort`、`Queue`、`ToolRecord` 七项**没有任何线上方法**，其中 `interaction.answer` 只在契约表里声明、server 未实现（`application/hub/server/methods.go` 的 `methodHandlers` 无此键）。补方法 = 扩协议 = 必须升 `contract/hub.ProtoVersion`（§3 冻结项写明"改一个字母就是新增方法，新增方法必须先升版本"），这属于要拍板的设计变更，不在本工作项的单方面权限内。

## 1. 交付物

| 文件 | 作用 |
|---|---|
| `driver/port/port.go` | 驱动端口：`Catalog`（会话列表）、`Turns`（`turn.on`/`turn.off`）、`Observations`（观察者注册/推送/ack）+ 只读投影 DTO。**只 import 标准库** |
| `driver/hubclient/client.go` | `port` 在 `contract/hub` 帧上的实现：hello 握手、命令-回执关联、推送读循环、(session_id,seq) 去重、队满丢最新 + `local.gap` 标记、`observer.ack` |
| `test/driver_ports_test.go` | 端到端判据：真 hub（`boot.RunHub`，真数据根/真租约/真落盘）+ 真管道 + 真驱动连接 + 一条宿主连接，跑完 hello → session.list → observer.register → turn.on → host.deliver → host.append → 三个事件按 seq 升序到驱动端 |
| `test/driver_imports_test.go` | 分层判据：`go list -deps ./driver/...` 的**传递闭包**里不得出现实现包；同时要求 `contract/hub` 必须在（否则说明没走协议） |

传输为什么不进客户端：拨号与"拆双工"（Windows 上同一 `poll.FD` 读写会踩共享偏移）属于平台知识，留在装配层；`hubclient` 只收一个 `Link{Read, Write, Close}`。这样客户端才可能只 import `contract/hub` 而不是把 `application/hub/server` 拖进来。

## 2. 现状实测：TUI 的依赖闭包（判据 2 的"改之前"）

```text
$ go list -deps ./tui | Select-String 'seelex/(application|store|backend)'
… application/session/state
… application/session/viewstate
… store/root, store/session, store/project, store/board, store/context
… backend/engine/context/seelectx{,/snapshot,/compactor,/provider,/lifecycle,/memory}
… application/assembly, application/assembly/continuation
… application
```

即：**当前 TUI 二进制必然包含引擎装配与存储**。这批依赖的入口是 `tui/dependencies.go` 里 `application.Snapshot` / `application.Subscription` / `application.Suggestion` / `application.ToolRecordBoard` 四个类型。

改之后（本项新增的两个包）：

```text
$ go list -deps github.com/RedHuang-0622/seelex/driver/...
… (仅标准库) … github.com/RedHuang-0622/seelex/contract/hub
             … github.com/RedHuang-0622/seelex/contract
             … github.com/RedHuang-0622/seelex/driver/port
             … github.com/RedHuang-0622/seelex/driver/hubclient
```

断言由 `test/driver_imports_test.go` 执行（红/绿都直接给出上述清单）。

## 3. 十个端口的缺口表（按 spec §3.5 的口径逐条计）

| # | TUI 端口（owner） | 需要的数据 | 线上方法 | 状态 |
|---|---|---|---|---|
| 1 | `Snapshot`（session/viewstate 快照） | 当前会话的消息窗口、状态、待批 | **无** | 缺：需要新增只读方法（`session.snapshot`）+ 升 ProtoVersion |
| 2 | `Events`（视图订阅） | 事件流 | `observer.register` + `event`/`session_state`/`replay`/`gap`/`synced` | **有**，已实装（`Observations`） |
| 3 | `Submission`（提交输入） | 一条输入 | `turn.on` | **有**，已实装（`Turns.StartTurn`） |
| 4 | `Completion`（输入补全） | 补全候选 | **无** | 缺 |
| 5 | `Interaction`（裁决审批） | 决策点 + 选项 | `interaction.answer` **只在契约表里，server 未实现** | 缺（且属 P5 HITL 面，扩字段要按 `hitl-control-plane.md` 走） |
| 6 | `Lifecycle`（中止回合） | 中断当前回合 | `turn.off` | **有**，已实装（`Turns.StopTurn`） |
| 7 | `Effort`（档位切换） | 推理档位旋钮 | **无** | 缺 |
| 8 | `History`（历史翻页） | 更早/最新一窗 | **无** | 缺（`replay` 只补宿主事件，不含用户消息与工具记录，不能拿来当历史） |
| 9 | `Queue`（排队输入编辑） | 队列顺序/撤回 | **无** | 缺 |
| 10 | `ToolRecord`（工具记录看板） | 工具调用看板 | **无** | 缺 |

（会话列表不是 TUI 的十个端口之一，但驱动要能选会话，`session.list` 已在协议里，故纳入 `Catalog`。）

**"一次注入补齐"的做法明确不可取**：把 `application.Service` 或 `assembly.Components` 经 `Link` 塞进驱动，等于把引擎装回驱动进程，这一项的全部意义当场归零。

## 4. 判据对照

| 判据 | 状态 |
|---|---|
| 1) TUI 全流程可用（启动 → 列表 → 历史 → 发消息得回应） | **未达成**。列表/提交/事件三段已在真 hub 上跑通（`TestDriverPortsOverHubPipe` 贴了 `session.list`/`turn.on`/`event` 三段读数），"能看到历史"缺 §3 第 1/8 项方法；`boot/frontend_tui.go` 仍走进程内装配（行为零变化，见判据 3） |
| 2) 分层证明：驱动端口包不出现实现包 | **已达成**（`test/driver_imports_test.go` + §2 实测） |
| 3) TUI 可见行为零变化 | **已达成（平凡成立）**：本项没有改 `tui/`、没有改 `boot/frontend_tui.go` 的绑定，渲染/键位/状态栏一字未动 |
| 4) `go build ./...` = 0、`go test ./boot/ ./tui/... -race` 绿 | 见提交说明的实测输出 |

判据 1/3 的关系要写清楚：**在协议补齐前，把 TUI 真正切到远端必然改变可见行为**（历史与快照会空）。所以本项选择"先把驱动端口与协议实现建好，TUI 的绑定在下一阶段同一批切换"——这符合 spec §0 的"判据不可满足就不要标完成"。

## 5. 下一步（需要拍板的一件事）

**要不要为驱动读面扩协议**。若同意，最小方案（每项都只读、都不碰写权）：

1. `session.snapshot{session_id, limit}` → 复用既有会话窗口口径（`limits.history_window`，默认 200）返回消息行；板子侧只读 store，不参与写权。
2. `session.history{session_id, before_seq, limit}` → 供 `History` 前后翻页（与 `middle/switch/history` 的窗口重叠口径一致，避免 P0 那次"整窗翻页丢锚点"的老坑）。
3. `interaction.answer` 按既有契约实现（`contract/approval.go` 已有 `ApprovalRequest{ID, Options, Risk, Preview…}`），并同时扩 HITL 十字段（`hitl-control-plane.md` H0）。
4. `session.effort` / `session.queue.reorder|recall` / `session.toolrecords` 三项在 P5 之后再定：它们各自是"旋钮"与"看板"，没有它们 TUI 仍可用（灰置提示），不阻塞 P4。

配套的两件事（本项已验证过口径、只是没动手）：

- `contract/hub.ProtoVersion` 升版（新增方法必须升，D25）；
- `driver/port` 的 DTO 与 `application.Snapshot` 的字段对齐表（`Snapshot` 切过去时才需要，一次性做完比两边各写一份转换更省）。

## 6. 复现命令

```powershell
go build ./...
go test ./driver/... ./test/ -run 'TestDriverPortsOverHubPipe|TestDriverPackagesStayOutOfImplementationLayers' -v
go list -deps github.com/RedHuang-0622/seelex/driver/... | Select-String 'seelex/'
go list -deps ./tui | Select-String 'seelex/(application|store|backend)'   # 判据 2 的"改之前"
```

## 7. 本轮落地（wi-p4-driver-read）：三个线上方法 + ProtoVersion=2

leader 裁决：同意为驱动读面扩协议（只加不删，D25）。本轮把缺口补到**协议 + 客户端 +
板侧处理器**三层；TUI 绑定切换见 §7.3（未完成，原因写在那一节）。

| 层 | 文件 | 内容 |
|---|---|---|
| 契约 | `contract/hub/read.go` | `session.snapshot` / `session.history` 帧形状、`ReadWindow`、`ConversationRow`（行身份）、`InteractionView`（待决项投影）、`NormalizeReadLimit` |
| 契约 | `contract/hub/version.go` | `ProtoVersion` 1 → 2（版本史写明"只因新增方法名"） |
| 契约 | `contract/hub/resolve.go` | `HostResolveParams`（`host.resolve` 下行，含幂等键） |
| 端口 | `driver/port/read.go` | `Reads`（`Snapshot`/`History`）+ `Answers`（`AnswerInteraction`）+ 投影 DTO（只 import 标准库） |
| 客户端 | `driver/hubclient/read.go` | 三个方法的线上实现 + `CodeOf(err)` 取协议错误码 |
| 板 | `application/hub/server/read_rpc.go` | 三个方法的处理器；`Reads` 未装配时显式 `METHOD_NOT_IMPLEMENTED` |
| 板 | `application/hub/ports.go` | `SessionReads` 端口 + `SessionContent` + `ErrSessionReadsNotWired` |
| 板 | `application/hub/server/lru*.go` | `sessionBusyState.prompts`：待决项的可读投影（`host.approval.open` 带来，结案时清掉） |
| 装配 | `boot/hub.go`、`infra/hub/main.go` | `HistoryWindow` 从 `kernel/limit.Get().HistoryWindow` 进服务端（窗口口径只有这一处） |
| 宿主 | `boot/sessiond_host.go` | `ReportApprovalOpenWithPrompt`（带 question/options/risk/tool/preview/timeout） |

### 7.1 `driver/port` 投影 ↔ `application.Snapshot` 字段对齐表

`application.Snapshot` 是 `contract/protocol.Snapshot` 的别名（`application/application.go:37`），
里面混着**进程内视图状态**。驱动投影只放"渲染这一屏 + 翻页 + 裁决"需要的字段，
其余明确**不上线**。

| `application.Snapshot` 字段 | `driver/port` 对应 | 口径 |
|---|---|---|
| `Session.ID` / `State` | `Snapshot.SessionID` / `State` | 索引行是派生数据；板子报告它索引里的事实 |
| `Session.Title` | `Snapshot.Title` | 同上；`content.Title` 优先于索引行 |
| `Conversation []Message` | `Snapshot.Rows` / `HistoryPage.Rows` | 线上只带 `row_seq`/`row_id`/`role`/`content`/`at`；**行身份必须上线**（锚点靠行，不靠 `scrollHeight`） |
| `ConversationWindow`（= `limits.history_window`） | `Window.WindowSize` | 同一个数；`Window.Limit` 是本次实际取的条数（`NormalizeReadLimit` 收敛） |
| `HistoryOffset` / `TotalMessages` | `Window.NextBeforeSeq` | 线上给**坐标**不给偏移量：偏移量在并发写入下会漂 |
| `HasMoreHistory` / `HasMore` | `Window.HasMore` | 同义 |
| `Interaction *Interaction` | `Snapshot.Interaction *Interaction` | 与 `contract/approval.go` 的 `ApprovalRequest` 同形；`TimeoutMS` → `Timeout time.Duration` |
| `Chat.Running` / `RequestID` / `InputQueue` / `QueuedCount` | **未上线** | 回合真实起止只认 `event{turn.*}`（D16）；队列编辑属 `session.queue.*`（P5） |
| `Task` / `Runtime` / `Capabilities` / `Plan*` / `Sessions[]` 目录 | **未上线**（目录走 `session.list`） | 要就按方法一个个扩，不塞进 snapshot |
| `ReadFiles` / `ReviewRequest` / `Workspaces` / `SessionWorkspaces` | **未上线** | GUI 侧的面，P5 之后再定 |
| `Revision` / `ConversationRevision` | **未上线** | 进程内 CAS 令牌；线上用 `row_seq` / 推送 `seq` |

"未上线"不是遗漏，是为了**不造第二份真相**：这些字段一旦拷进驱动投影就会各自演化，
两份不一致时没人能说出哪份是真的。

### 7.2 判据对照（本轮）

| 判据 | 状态 | 证据 |
|---|---|---|
| 3) snapshot 条数 = `limits.history_window`；history 连续 3 页有重叠无空洞 | **已达**（注入只读端口的端到端） | `test/driver_read_ports_test.go`（真 hub + 真 hubclient）：`rows=200 window_size=200 limit=200 has_more=true`（`limits.history_window=200`）；三页 `p1=[216..255] p2=[177..216] p3=[138..177]`，相邻页末/首同一行 |
| 4) `interaction.answer` 真能裁决，错误码与既有语义一致 | **已达** | 同上：`accepted=true`，宿主收到 `host.resolve{decision=dec-read-1 option=approve client_msg=m-read-1}`；未知待决项 → `SESSION_NOT_FOUND`，非法选项 → `BAD_FRAME` |
| 5) ProtoVersion=2，旧客户端握手得 `VERSION_UNSUPPORTED` | **已达** | `contract/hub/read_test.go`（v1 帧解码被拒 + 编码侧拦 + 旧 `HubUPID.Validate` 失败）；`application/hub/server/server_test.go:TestHelloRejectsWrongProtoVersion` |
| 2) `go list -deps ./tui` 不再有实现包 | **未达** | 见 §7.3：`tui/dependencies.go` 仍引用 `application.Snapshot` 等共享类型 |
| 1) TUI 全流程经驱动端口 | **未达** | 同上；接口面已就绪（`driver/port.Reads`/`Answers` + `hubclient` 实现），但 `boot/frontend_tui.go` 仍走进程内装配 |
| 6) `go build ./...` + 指定包 `-race` | 见提交说明 | — |

### 7.3 仍未做（如实说明）

1. ~~**store 侧的 `SessionReads` 适配器**~~：**已落地（wi-p4-store-reads，见 §7.4）**。
   真 hub + 真 store 上 `session.snapshot` / `session.history` 已经读盘上真实行，
   `hello.features.read_api` 不再是 `not_wired`。
2. **TUI 切管道**。`tui.Dependencies` 的十个端口仍引用 `application.Snapshot` /
   `application.Subscription` / `application.Suggestion` / `application.ToolRecordBoard`，
   这四个类型是 `go list -deps ./tui` 拖进 `application/assembly`、`store/session`、
   `backend/engine/*` 的唯一入口。切开必须：把 `tui` 的视图结构改成本地投影（或直接用
   `driver/port` DTO），并把 `boot/frontend_tui.go` 的十个绑定改成 `hubclient` + 适配器；
   同时 `tui` 的 5 个测试文件（`tui_test.go`、`goalteam_test.go`、`queue_edit_test.go`、
   `team_board_panel_test.go`、`tool_record_panel_test.go`）要跟着换。这是一次"改视图层
   类型"的重构，不是改一行绑定——本轮没有动它，因为半切的 TUI（历史与快照变空）会直接
   违反判据 1 的"可见行为不变"取向。
3. `Completion`（补全）/ `Effort`（档位）/ `Queue`（排队编辑）/ `ToolRecord`（工具看板）
   四项仍无线上方法：各自是"旋钮"或"看板"，缺它们 TUI 仍可用（灰置提示）。

## 8. 后继：TUI 已切到契约层（wi-p4-tui-wire）

§7.3 第 2 条（TUI 仍拖实现包）已由 `wi-p4-tui-wire` 解决：`tui` 的十个端口改成契约类型（`contract/protocol` / `contract/dto` / `kernel/event`），`go list -deps ./tui` 的实现包计数 54 → 0；十个绑定仍在 `boot/frontend_tui.go`，换成 `hubclient` 是同一个函数里的六行替换。**线上帧那一步仍未做**：`SessionReads` 还没接到 store（§7.3 第 1 条），四个端口也没有线上方法。判据与读数见 `docs/2026-11-03-tui-driver-ports/README.md`。
## 9. 本轮落地（wi-p4-store-reads）：store 侧 `SessionReads` 适配器

把 §7.3 第 1 条接上：板子的读面不再依赖注入夹具，`session.snapshot` /
`session.history` 读的是**盘上已发布行**。

| 层 | 文件 | 内容 |
|---|---|---|
| store | `store/session_reads.go` | `SessionReads`（`Snapshot`/`History`）+ `SessionPage`；复用 `pageHistoryRows` 的"按行坐标取一页 + LRU 摘要承接"，页内无空洞 |
| store | `store/session_reads_test.go` | 6 条判据：接缝行重叠、limit 不外补、seam_found 是事实、缺失会话、拒绝猜项目、标题来自 head |
| 装配 | `boot/hub_reads.go` | `storeSessionReads`：行投影（带 `row_seq`/`row_id`）+ 错误翻译（`fs.ErrNotExist` → `apphub.ErrSessionNotFound`）+ 会话→项目绑定查询；`RunHub` 里与事件库**复用同一个 store 句柄** |
| 装配 | `boot/hub_approval.go` | `ApprovalInteractionView`：待决项上线的**唯一投影点**（事实源 = broker 的 `model.Interaction`） |
| 判据 | `test/driver_read_store_test.go` | 真 hub（**不注入 Index / 不注入 Reads**）+ 真 store + 真 hubclient 的端到端 |

三条设计决定（不是实现细节）：

1. **接缝行含在页里**：`History(before_seq)` 返回 `(before_seq-limit, before_seq]`。
   相邻页重叠 >= 1 行是**协议保证**，不是"通常能对上"——`docs/2026-09-11-session-history-paging-wheel`
   的滚动修复（锚点行还原视口）依赖它。
2. **limit 不在 store 层补缺省**：`limit<=0` 显式报 `ErrSessionReadLimitRequired`。
   窗口口径只有一处（`limits.history_window` → `NormalizeReadLimit`），store 写一个
   200 就是第二份口径。
3. **不猜项目作用域**：会话→项目由 workspace 绑定表回答（每次读盘，不缓存——hub 与
   GUI 是两个进程，缓存住一份绑定表会让新会话在板子上"没有历史"）。绑定与盘上目录
   不一致时**显式报错**（`ErrSessionReadProjectMismatch`），绝不回空页。

### 8.1 判据读数（`go test ./test/ -run TestDriverReadsRealStoreOverHub -v`）

```text
hello → proto_version=2 features.read_api=wi-p4-driver-read history_window=200 implemented=25 个方法
session.snapshot(盘上) → rows=200 limit=200 window_size=200 has_more=true 区间=[56..255] title="盘上会话"
session.history(盘上) 三页 → p1=[216..255] p2=[177..216] p3=[138..177]，相邻页末/首 = 同一行 216/177
session.snapshot → interaction{id=dec-disk-1 question="允许写主工作区吗？" risk=high options=[approve,deny] tool=bash}
interaction.answer → accepted=true；宿主收到 host.resolve{decision=dec-disk-1 option=approve}；broker 收到同一裁决；结案后 interaction=nil
```

盘上是 255 行（`window + 55`）：快照取尾部 200 行且 `has_more=true`；三页每页 40 行，
`p2` 的末行就是 `p1` 的首行（216），`p3` 的末行就是 `p2` 的首行（177）——重叠恰好是
接缝行，页内 seq 连续无空洞。

### 8.2 仍未做

1. **宿主侧 `host.approval.open` 的生产接线**：`ReportApprovalOpenWithPrompt` 与
   `boot.ApprovalInteractionView` 都已就位，但 `sessiond` 还没有把它们挂在 broker 上。
   障碍是单观察者：`ApprovalBroker.SetObserver` 只有一个槽位，装配层已用它接
   `InteractionObserverApplication`（GUI 的待批记账）。接线上线需要把 broker 的观察面
   扩成可叠加（或让装配层组合两个回调），属独立工作项，不在本轮。
2. 盘上待批在 hub 重启后的**投影重建**：`approval.opened` 落盘的是
   `ApprovalEventPayload{DecisionID}`（含 epoch，不含 `InteractionView`），所以重启后
   会话仍是 `awaiting_approval`，但快照里的 `interaction` 会为空（选项表丢失，驱动渲染
   不出可拍板的卡）。修法是在该 payload 里加可选的 `interaction` 字段（只加不删，需升
   protocol 版本），与 `docs/arch/hitl-control-plane.md` 的 H0 同批做。
