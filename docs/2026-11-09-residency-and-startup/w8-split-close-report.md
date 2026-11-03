# W8 收口报告（第一步：split 真接通）—— `wi-m5-w8-close`

> 工作项原文：**split 转缺省，删 `SEELEX_TUI_HUB` / `tuiLocalDependencies` / `-topology=mono`（D14）**。
> 本报告如实交代：**第一步做完了（tui 真的在 split 下起来了）**，**第二步（删三条退路）没做**，
> 卡点写在 §5，不是"做完了顺手没写"。

---

## 1. 为什么这项不是"删三个开关"

W7 §4 的实测把这件事的真相钉住了：`-topology=split` 当时**根本起不来**——
`boot/frontend.go:38` 与 `boot/app.go:128` 都调 `splitNotWired(...)` 显式拒绝。
拒绝的理由不是"没人写这个开关"，而是**前端进程里装着引擎**（`boot.Run` 无条件装配
`application.Service` / runtime / store，各前端的装配表右值都是 owner 指针）。

所以顺序只能是：**先把 split 接通 → 再删退路**。删开关是最后一步，删早了等于把"回滚点"
换成"报错点"。

## 2. 第一步做了什么（本轮的交付）

### 2.1 入口分流：split 不走 `boot.Run`

| 文件 | 改动 |
|---|---|
| `main.go` | `flag.Parse` 之后、`boot.Run` 之前 `ParseTopology` 分流：`split` → `boot.SplitServe`。装配根只服务 mono。 |
| `boot/split_frontend.go`（新） | `SplitServe` / `EnsureSplitBoard` / `SplitOptions` / `splitFrontendNotWired`。**不 import 任何** `application/*`、`backend/*`、`store/*`。 |
| `boot/split_frontend_tui.go`（新，`!gui`） | `splitServeFrontend`（tui 真起，其余点名拒绝）、`SplitAttachTUI`、`attachSplitTUI`、`splitTUIDependencies`、两格"调用即报错"的降级端口。 |
| `boot/split_frontend_gui.go`（新，`gui`） | 带 `gui` 标签的产物里 tui 不存在、gui 装配表仍全 owner → 如实拒绝并点名。 |
| `boot/app.go` | `boot.Run` 里的 split 拒绝改成"入口分流错了"的编程错误（`boot.Run` 不再假装自己能跑 split）。 |
| `boot/frontend.go` | `StartFrontend` 的 split 分支保留为兜底，措辞改成"入口应先分辨拓扑"。 |
| `boot/residency.go` | 删掉 `splitNotWired`（对所有形态都说"没接线"的那句唯一说法），只留 `splitFrontendNotWired`（只对 gui/headless/backend 说）。 |

### 2.2 一份驱动装配表（D17）

`TUIDriverModel` 与 split 入口现在走**同一个** `attachSplitTUI`；
`frontend_tui.go` 里旧的 `tuiDependencies(components, hub)`（七行接板 + 四行 owner 适配器）
已删除——同一个"驱动形态 TUI"不允许有两张"哪个端口由谁交"的表。

### 2.3 还接不上的四格：按 D7 边缘口径处置（不静默 nil）

| 端口 | 线上方法 | 处置 |
|---|---|---|
| `port.Completion` 补全 | 无 | TUI **没有 nil 判据**（`tui/types.go` 直接调）→ 交"调用即报错"的实现，状态行写"split 形态下前端进程里没有引擎：… " |
| `port.Switches` 档位 | 无 | 同上（`tui/tui.go` 的档位键直接调） |
| `port.Queue` 队列 | 无 | TUI 有显式 nil 判据（`tui/tui.go:391`）→ 交 `nil`，面板自述"未装配"后整块退场 |
| `port.ToolRecords` 工具记录 | 无 | 同上（`tui/tool_record_panel.go:27`） |

**这一格是本轮修掉的一个真缺陷**：合表之前 TUIDriverModel 用的是
`monoCompletion{owner: components.Conversation.Completion}`（零值 components ⇒ nil owner），
第一次按 Tab 就会解引用 nil owner **panic**。现在"没有"这件事由**原因**表达，不由 nil 表达。

## 3. 判据与证据

### 3.1 真进程用例（判据原文："关掉前端不影响会话"）

`test/split_frontend_process_test.go`（**默认跑，不需要 `SEELEX_PROCESS_TEST`**）：
板 = `boot.RunHub`（真 store / 真 endpoint），宿主 = `dialFakeHost`（与 sessiond 同一条协议，
回答 `host.invoke`），前端 = **另一个操作系统进程**（`os.Args[0]` 自调用，
走的就是 `boot.SplitAttachTUI`）。

```
go test ./test/ -run TestSplitFrontendExitKeepsTheSession -count=1 -v
=== RUN   TestSplitFrontendExitKeepsTheSession
--- PASS: TestSplitFrontendExitKeepsTheSession (0.44s)
ok  	github.com/RedHuang-0622/seelex/test	0.797s
```

三条判据都在里面：
1. 前端进程自己写下 `ATTACHED sess-split`（它真的接上了板，不是"起了一个空进程"）；
2. `Process.Kill()` 之后，**新驱动**经 `session.snapshot → host.invoke` 仍读得出盘上的
   一圈窗口与末行 `seq`（会话在、宿主在、读面在）；
3. 第二个前端进程接得回来（同一个 `sess-split`），再接一次快照仍然成立。

子进程还会核对：它看到的 endpoint `pipe` 必须就是父进程起的那块板
（连错板 = 证据无效），对不上直接 `ERROR` 让用例红。

### 3.2 门禁：split 入口不可能装着引擎

`test/split_frontend_gate_test.go`：
- `boot/split_frontend.go` / `_tui.go` / `_gui.go` 的 import（AST 直读）不得出现
  `application/*`、`backend/*`、`store/*`、`internal/host`；
- `main.go` 里 `boot.SplitServe(` 必须出现在 `boot.Run(` **之前**（源码顺序）；
- **变异自证**：把一条违禁 import 喂给同一个谓词（`splitForbiddenImports`）必须被判违，
  六条合成输入里五条该红、一条该绿——判据不许空转。

### 3.3 单元判据（降级口径）

`boot/split_frontend_test.go`：mono 不许进 `SplitServe`；gui/headless/backend 三种必须
点名拒绝；`splitTUIDependencies` 的补全/档位必须"调用即报错且原因含 split"，
队列/工具记录必须是 `nil`。

### 3.4 真二进制现场（本地跑过）

```powershell
go build -o tmp\w8-run\seelex-hub.exe .\infra\hub ; go build -o tmp\w8-run\seelex.exe .
$env:SEELEX_HUB_STATE_DIR = 'G:\Program\go\seelex\tmp\w8-run\state'
tmp\w8-run\seelex.exe -topology=split -frontend=tui -store tmp\w8-run\data\sessions
```

stderr（节选，逐字）：

```
[residency] 板子：已拉起 …\tmp\w8-run\seelex-hub.exe（pid=24696，state_dir=…\tmp\w8-run\state）
seelex-hub 就绪：pipe=\\.\pipe\seelex-hub pid=24696 proto=v8 install=seelex-5ad7d63a183d96af
split：板 pipe=\\.\pipe\seelex-hub
▸ observer.register observer=seelex-tui kind=tui
▸ synced session= seq=0
▸ session.list（列会话）→ 板上没有会话（session.list 回 0 行）
```

stdout 是 TUI 的 `Loading...` 首屏（说明终端循环真的起来了）。
**杀掉前端进程 4s 后**：`hub_alive_after_frontend_exit=22724`（板还在），
`state/hub.endpoint.json` 仍在（168 字节）。这就是"关掉前端不影响会话"在二进制这一层的读数。

（现场缺 `seelex-sessiond.exe` 在`tmp/w8-run` 里，所以板打了"不能唤醒已淘汰会话"那一行——
这是摆现场缺产物，不是本项缺陷；会话级的证据见 §3.1。）

### 3.5 构建与套件

| 判据 | 结果 |
|---|---|
| `go build ./...` | 0 |
| `go build -tags "gui desktop production" ./...` | 0 |
| `go vet ./boot/ ./test/ .` | 0 |
| `go test ./... -count=1` | 见 §6：**1 条时序脆点**（`TestNestedTeammateToolCallDoesNotBlockHistorySwitch`），单跑绿 |
| `go test ./gui/ -count=3` | `ok … 14.023s`（EXIT=0） |
| `go vet -tags "gui desktop production" ./boot/ ./test/ .` | 0 |

## 4. 今天 split 下**确实没有**的能力（遗留，不是省掉的）

| 能力 | 状态 | 说明 |
|---|---|---|
| gui / headless / backend 三种前端 | **未迁** | 装配表右值仍是进程内 owner（`guiDependencies` 五十余行、`headlessDependencies`、`consoleDependencies`）。split 下点名拒绝，mono 下照旧。 |
| 补全 / 档位 / 队列 / 工具记录 | **无线上方法** | `contract/hub/methods.go` 里没有对应帧（P6 待补协议）。split 下按 D7 明说"没有"。 |
| TUI 里新建会话 | 无入口 | W7 §4 已记：板上 0 会话时 TUI 没有"新建"入口（先 `session.create` 再进）。本项没动，属 W7 遗留。 |

## 5. 第二步为什么没做（卡点）

"删 `SEELEX_TUI_HUB` / `tuiLocalDependencies` / `-topology=mono`"的前提是
**split 是唯一形态**。今天不是：

- `-topology=mono` 是 gui / headless / backend 三种前端**唯一能跑**的形态。
  现在删它，等于把三种前端一起下线——那不是"收口"，那是"删能力换干净"（本轮明令禁止）。
- `tuiLocalDependencies` 正是 mono 形态的 TUI 装配表；`SEELEX_TUI_HUB` 是 mono 下
  "临时改用驱动形态"的那条过渡路径。mono 还在，这两条就还有真实用途。

所以第二步的**前置**是 GUI 的驱动迁移（`gui/bridge.go` 的方法体从 `application.Service`
换成 `DriverPorts`），headless / backend 同理。做完之后第二步是纯删除 + 一条门禁：

> 门禁草案（第二步落地时加）：仓库里不得再出现 `SEELEX_TUI_HUB` / `tuiLocalDependencies` /
> `TopologyMono` 三个词；变异自证 = 在 `boot/` 里加回任一条必须让该用例红。
> 本轮已先把同类门禁的**形状**跑通（`test/split_frontend_gate_test.go` 的谓词 + 变异自证），
> 到时候照抄即可。

## 6. 全套单测

`go test ./... -count=1`（日志 `tmp/w8-full-suite.log`，末段）：

```
--- FAIL: TestNestedTeammateToolCallDoesNotBlockHistorySwitch (13.68s)
    repro_nested_session_switch_latency_test.go:184: 切主会话（热）花了 551.3529ms（Resume 551.3529ms + Snapshot 0s），超过预算 500ms
FAIL	github.com/RedHuang-0622/seelex/test	266.531s
ok  	github.com/RedHuang-0622/seelex/tui	6.311s
```

**这是已知的时序脆点**（全套并行跑时 CPU 争用把一次热切推到 551ms），单跑复验：

```
go test ./test/ -run TestNestedTeammateToolCallDoesNotBlockHistorySwitch -count=1 -v
    repro_nested_session_switch_latency_test.go:237: 热切 Resume：均值 22.554019ms / 最大 216.7516ms；Snapshot 最大 116.1045ms
--- PASS: TestNestedTeammateToolCallDoesNotBlockHistorySwitch (32.42s)
ok  	github.com/RedHuang-0622/seelex/test	32.847s
```

它和本项无关（本项没碰会话切换、锁、store 写路径）；其余包与其余用例全绿。

**提交后复跑**（`6d208a5f` 之后，同样的代码）：

```
go test ./boot/ ./test/ ./tui/ . -count=1
ok  	github.com/RedHuang-0622/seelex/boot	34.840s
ok  	github.com/RedHuang-0622/seelex/test	60.745s
ok  	github.com/RedHuang-0622/seelex/tui	3.174s
EXIT=0
```

这一次 `./test` 全绿（含上面那条时序用例）——与"全套并行跑时 CPU 争用"的判断一致。