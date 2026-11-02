# TUI 六端口切 hubclient（wi-p4-tui-swap）

本轮把 `boot/frontend_tui.go` 的十个绑定里**六个主端口**换成线上实现：
Snapshot / History / Interaction / Submission / Lifecycle / Events。剩下四个
（Completion / Effort / Queue / ToolRecord）**刻意不动**——它们还没有任何线上方法，
切过去只能为 nil，补全列表 / 档位旋钮 / 队列编辑 / 工具记录看板会同时整块退场。

## 判据 1：装配表里这六行是 hubclient

`boot/frontend_tui.go`：

```go
func tuiDependencies(components assembly.Components, hub *TUIHub) tui.Dependencies {
	return tui.Dependencies{
		Snapshot:    hub, // session.snapshot      → protocol.Snapshot 投影
		Events:      hub, // observer.register     → event.Subscription
		Submission:  hub, // turn.on               → turn.on 回执
		Completion:  components.Conversation.Completion,
		Interaction: hub, // interaction.answer    → interaction.answer 回执
		Lifecycle:   hub, // turn.off              → turn.off 回执
		Effort:      components.Policy.Switch,
		History:     hub, // session.history       → 接缝去重后的窗口
		Queue:       components.Conversation.Queue,
		ToolRecord:  components.Execution.ToolRecords,
	}
}
```

代码落点：`boot/tui_hub_ports.go`（读面/命令面/翻页合并/帧日志）、`boot/tui_hub_events.go`（`observer.register` → 事件）、`boot/tui_dial.go`（拨号）、`test/tui_hub_wire_test.go`（端到端）。

`hub` 是 `boot/tui_hub_ports.go` 的 `*TUIHub`，右值是 `driver/port` 的五个接口
（`Catalog` / `Reads` / `Answers` / `Turns` / `Observations`），由生产拨号点
`boot.DialTUIHub` 交出的 `*hubclient.Client` 填充。`driver/hubclient` 的依赖闭环没有
改动：拨号、拆双工、install_id 派生仍只在装配层（`boot/tui_dial.go`）。

## 判据 2：真 hub + 真 store 上的全流程（帧级日志）

用例：`test/tui_hub_wire_test.go` / `TestTUIHubSixPortsEndToEnd`。
真 `boot.RunHub`（`--store` 指向真实数据根、索引冷启动重建）+ 真 store 里 400 行
消息 + 一条真协议宿主（`host.register` / `host.approval.open` / `host.append`），
驱动侧走 `boot.TUIDriverModel`（= `InitTUI` 在 `SEELEX_TUI_HUB=1` 下走的那个函数：
endpoint 发现 → `hubsrv.Dial` → 拆双工 → `hello`）。

实测帧日志（`TUIHub.FrameLog()`，一次运行 39 行，全量）：

```
→ observer.register observer=seelex-tui kind=tui
← observer.register 已订阅（synced 帧随后到达）
→ session.list（列会话）
← synced session= seq=0
← session.list 1 行 → 进会话 session=sess-tui title="TUI 盘上会话" state=active（最近活跃）
← session.snapshot session=sess-tui rows=[201..400] window=200 has_more=true interaction=false
  窗口 older=0 tail=200 行 → 投影 200 行
→ turn.on session=sess-tui chars=15
← turn.on accepted=true turn_id=turn-sess-tui-1 seq=1
→ session.history session=sess-tui before_seq=201 limit=50
← session.history rows=[152..201] seam_found=true has_more=true
合并后窗口=[152..400] 新增=49 行（接缝行只留一份） has_more=true
← session.snapshot session=sess-tui rows=[201..400] window=200 has_more=true interaction=false
  窗口 older=49 tail=200 行 → 投影 249 行
← event session=sess-tui seq=1
  回合运行态 ← turn.started turn_id="turn-1"（ctrl+c 因此可中止）
← session.snapshot session=sess-tui rows=[201..400] window=200 has_more=true interaction=false
→ turn.off session=sess-tui turn="turn-1" mode=interrupt
← turn.off accepted=true seq=1
← event session=sess-tui seq=2
  回合运行态 ← turn.interrupted（回合已结束）
← event session=sess-tui seq=3
← session.snapshot session=sess-tui rows=[201..400] window=200 has_more=true interaction=true
→ interaction.answer session=sess-tui decision=dec-tui-1 option=approve
← interaction.answer accepted=true decision=dec-tui-1 seq=0
```

（节选时省掉了重复的 `session.snapshot` 重取行；全量见用例 `t.Logf`。）

交互 → 帧的对应关系：

| TUI 交互 | 帧 | 断言 |
|---|---|---|
| 启动 / 列会话 | `session.list` | 板上 1 行，选中 `sess-tui` |
| 进会话 + 首屏 | `session.snapshot` | `rows=[201..400]`，末行 seq=400（盘上最后一行） |
| 发一条消息（回车） | `turn.on` | `accepted=true`；宿主收到 `host.deliver{text="你好，板子"}` |
| 翻历史（Home） | `session.history` | `rows=[152..201]`，`seam_found=true` |
| 板推 `turn.started` | `event` → 重取 `session.snapshot` | `Chat.Running=true`、`RequestID="turn-1"` |
| 中止（ctrl+c） | `turn.off` | `accepted=true`；宿主收到 `host.interrupt` |
| 板推 `turn.interrupted` | `event` | `Chat.Running` 落回 false |
| 批一张卡（按 1） | `interaction.answer` | 宿主收到 `host.resolve{decision=dec-tui-1 option=approve}`，broker 收到同一裁决 |

### 本轮修正：`turn.off` 原本在界面上按不到

第一版把 `Lifecycle` 绑到了 `hub`，但帧是**用例直接调 `driver.CancelChat("turn-1")`
造出来的**——TUI 自己的 `ctrl+c` 走不到那儿：`tui.Model.handleKey` 只在
`snapshot.Chat.Running` 为真时进运行态分支，而驱动形态的快照只回**会话进程级**状态
（`dormant/active/idle`），`Chat` 一直是零值。端口接了、用户按不到，等于没接。

修法（`boot/tui_hub_events.go` 的 `trackTurn`）：回合起止**只**由 `turn.*` 事件折出来
（`turn.started` → running + `turn_id`；`turn.completed/failed/interrupted` → running
落回 false），不把 `active` 猜成 running（D16 的原话就是"起止以事件为准"）。用例因此
改成**按 ctrl+c**、断言宿主收到 `host.interrupt`，判据里那一行 `→ turn.off` 才是
用户真按得出来的帧。

## 判据 3：相邻页重叠 ≥1 行（TUI 窗口内实测）

`session.history(before_seq=201, limit=50)` 回 `[152..201]`：接缝行 `201` 同时是
**上一页的首行**。合并后窗口 `[152..400]`（200 + 50 - 1 = 249 行），用例逐行断言：

- 首行 `seq=152`、末行 `seq=400`；
- `seq` 严格 +1（无空洞）；
- 接缝行 `201` 在窗口里出现**恰好 1 次**；
- `HistoryOffset=49`、`HasMoreHistory=true`。

`session.snapshot` 只回**最新一页**，所以适配器把窗口拆成 "older（翻到的更早行）+
tail（最新一页）"：快照刷新只换 tail，older 保留——否则每按一次键就跳回最新，翻页
等于没做（这是本轮第一版实现被自己用例抓到的真问题）。

## 判据 4：构建与测试（本轮复跑读数）

```
go build ./...                                  = 0
go build -tags gui ./...                        = 0
go vet ./boot/ ./tui/ ./driver/...              = 0
go test ./tui/... ./boot/...                    = ok（tui 1.958s / boot 6.312s）
go test ./test -run TestTUI                     = ok（tui_imports + 端到端）
go list -deps ./tui | seelex/ 前缀的包          = 5（contract/dto、contract/protocol、
                                                   kernel/event、tui、tui/splash）
go list -deps ./tui | seelex/(application|store|backend)/ 前缀 = 0
go test ./test -run TestTUIHubSixPortsEndToEnd -v -count=1 = ok 0.811s（用例 0.37s）
```

架构预算（`contract/architecture_test.go`）：`boot/frontend_tui.go` 117 行、
`boot/tui_hub_ports.go` 472 行、`boot/tui_hub_events.go` 111 行——三条都在预算内，
`TestBM001FileSizeBudget` 的红仍是那 6 个既有超预算文件（本轮未新增，未改预算表）。

## 判据 5：剩下四个端口要补的线上方法（P6 待补协议）

> **口径更正（先看这段再看下表）**：本节的方法清单与"16 条"是 **v6 时的快照**。
> v7 起驱动→板为 **21 条**（新增 `board.shutdown`），`ProtoVersion` 为 **7**，
> 权威数以 `contract/hub/methods.go` 与 `contract/hub/hub_test.go` 的计数断言为准。
> 四个缺口的**收口计划、unit 归属与升版安排**见
> `docs/2026-11-09-residency-and-startup/board-migration-plan.md`（B2/B3 两批覆盖
> `queue.*` / `tool_record.board` / `policy.write`(=Effort) / `completion`）。
> 本节表格保留为"当初为什么缺"的现场记录，**不再作为缺口清单的事实源**。

**缺席是事实约束，不是设计偏好。** 查证方式：`contract/hub/methods.go` 里驱动的
方法常量逐个列出（`Select-String -Path contract/hub/methods.go -Pattern 'Method[A-Za-z]+\s*=\s*"'`），
驱动→板一共 16 条：

```
hello, turn.on, turn.off, interaction.answer,
session.create, session.resume, session.evict, session.pin, session.unpin, session.list,
observer.register, observer.ack, observer.unregister, board.state,
session.snapshot, session.history
```

四个端口的 owner 方法在这张表里**找不到对应项**：

| 端口 | owner 方法 | 表里对应的方法 | 结论 |
|---|---|---|---|
| Completion | `Suggestions(input)` | 无（无 suggest / completion 前缀的任何常量） | 缺 |
| Effort | `SwitchEffort(level)` | 无（`policy.*` / `effort` 一条都没有） | 缺 |
| Queue | `ReorderQueuedInput` / `RecallQueuedInput` | 无（`queue.*` 一条都没有） | 缺 |
| ToolRecord | `Board()` | 无（`toolrecord.*` / `board.*` 只有 `board.state`，那是板自身状态、不是工具记录看板） | 缺 |

所以本轮把四行留在进程内 owner 上：切过去只能拿到 nil，四块界面会同时整块退场。

| 端口 | 需要补的线上方法 | 备注 |
|---|---|---|
| Completion | `completion.suggest{session_id, input} → {suggestions[]}` | 载荷沿用 `contract/dto.Suggestion`；补全目录的 owner 在应用层/插件注册表，板要能转给宿主或在索引侧自持 |
| Effort | `policy.effort.set{session_id, level} → {accepted, effort}` + 读面 | 读面建议并入 `session.snapshot` 的 runtime 投影（`effort` / `reasoning_effort` / `loop_limit`），否则驱动拿不到当前档位 |
| Queue | `queue.reorder{session_id, from, to}`、`queue.recall{session_id, index} → {text}` | 还要在 `session.snapshot` 里带 `input_queue`（现在线上快照没有队列内容，队列面板无从渲染） |
| ToolRecord | `toolrecord.board{session_id} → ToolRecordBoard` | 与 GUI「状态 → 工具记录」同源，形状取 `contract/protocol.ToolRecordBoard` |

另外两条**不是端口但同样挡着"驱动形态可用"**的缺口：

1. `session.snapshot` 缺 `runtime` 投影（goal / teamwork / tokens / model 全无）：
   驱动形态下目标面板与团队看板仍会整块退场（与 P4 前的"按判据退场"一致，但不是终态）。
2. 裁决的**取消语义**没有线上方法：`tui` 的 `esc` 会送 `__CANCEL__`，驱动端口只能
   显式拒绝（`boot/tui_hub_ports.go` 的 `Resolve`），取消要等 P5 的 HITL 面补
   `interaction.cancel`。

## 过渡态：为什么生产默认还没切到驱动形态

驱动形态要能回答"发一条消息"就必须有宿主正在承载该会话（`turn.on` 只路由给宿主）。
宿主的自动拉起/注册（`seelex-sessiond`）与 TUI 的从属关系要到 P5/P6 收口，因此本轮
把开关做成**显式**的：

- 缺省：`tuiLocalDependencies`（进程内装配，与 P4 前逐字相同）——"TUI 全程可用"不破；
- `SEELEX_TUI_HUB=1`：走 `tuiDependencies`（六个主端口全在线上），板子必须已在跑；
  连不上时**不静默退回**，把原因打到 stderr 再退回进程内。

P6 收口时删掉 `tuiLocalDependencies` 与开关，让 `tuiDependencies` 成为唯一装配表。

## 本轮发现的既有缺陷（不在本件范围，未改）

`store/session_reads.go` 的 `pageAt`：`end = before_seq` 之后按
`from = end - limit + 1`，当 `end < limit`（翻到页首附近）时 `from` 停在 1，但取页
仍按 `limit` 条取 → 回的页会**越过接缝行往后多给**（实测 `before_seq=31, limit=50`
回 `[1..50]`，接缝在 31）。驱动适配器按 ceiling 判重挡掉了重复与空洞，所以界面不脏，
但协议保证的"页末 = 接缝行"在页首被打破。修法：取页条数按 `min(limit, end)`。
