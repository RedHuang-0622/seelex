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
消息 + 一条真协议宿主（`host.register` / `host.approval.open`），驱动侧走
`boot.DialTUIHub`（endpoint 发现 → `hubsrv.Dial` → 拆双工 → `hello`）。

实测帧日志（`TUIHub.FrameLog()`，一次运行 30 行，节选全量交互序）：

```
→ observer.register observer=seelex-tui kind=tui
← observer.register 已订阅（synced 帧随后到达）
→ session.list（列会话）
← synced session= seq=0
← session.list 1 行 → 进会话 session=sess-tui title="TUI 盘上会话" state=active（最近活跃）
← session.snapshot session=sess-tui rows=[201..400] window=200 has_more=true interaction=false
  窗口 older=0 tail=200 行 → 投影 200 行
← session.snapshot session=sess-tui rows=[201..400] window=200 has_more=true interaction=false
→ turn.on session=sess-tui chars=15
← turn.on accepted=true turn_id=turn-sess-tui-1 seq=1
→ session.history session=sess-tui before_seq=201 limit=50
← session.history rows=[152..201] seam_found=true has_more=true
合并后窗口=[152..400] 新增=49 行（接缝行只留一份） has_more=true
← session.snapshot session=sess-tui rows=[201..400] window=200 has_more=true interaction=false
  窗口 older=49 tail=200 行 → 投影 249 行
← event session=sess-tui seq=1
  窗口 older=49 tail=200 行 → 投影 249 行
← event session=sess-tui seq=2
← session.snapshot session=sess-tui rows=[201..400] window=200 has_more=true interaction=true
→ interaction.answer session=sess-tui decision=dec-tui-1 option=approve
← interaction.answer accepted=true decision=dec-tui-1 seq=0
→ turn.off session=sess-tui turn="turn-1" mode=interrupt
← turn.off accepted=true seq=1
```

交互 → 帧的对应关系：

| TUI 交互 | 帧 | 断言 |
|---|---|---|
| 启动 / 列会话 | `session.list` | 板上 1 行，选中 `sess-tui` |
| 进会话 + 首屏 | `session.snapshot` | `rows=[201..400]`，末行 seq=400（盘上最后一行） |
| 发一条消息（回车） | `turn.on` | `accepted=true`；宿主收到 `host.deliver{text="你好，板子"}` |
| 翻历史（Home） | `session.history` | `rows=[152..201]`，`seam_found=true` |
| 板推一条事件 | `event` | TUI 因此重取 `session.snapshot` |
| 批一张卡（按 1） | `interaction.answer` | 宿主收到 `host.resolve{decision=dec-tui-1 option=approve}`，broker 收到同一裁决 |
| 中止（CancelChat） | `turn.off` | 宿主收到 `host.interrupt` |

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

## 判据 4：构建与测试

```
go build ./...            = 0
go build -tags gui ./...  = 0
go list -deps ./tui | grep -c 'seelex/\(application\|store\|backend\)'  = 0
go test ./tui/... ./boot/... ./driver/... = ok（tui 2.4s / boot 4.9s）
go test ./test -run TestTUIHubSixPortsEndToEnd = ok 0.88s
```

## 判据 5：剩下四个端口要补的线上方法（交 wi-p4-remote-knobs）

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
