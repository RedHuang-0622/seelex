# Hub 统一：会话交接（2026-11-04）

> 写给下一个会话的接手人。所有数字都是**实测**，命令附在文末；标「判断」的地方是我的判断，不是事实。
> 当前 HEAD：`ed05b251`（`main`），工作树脏文件只有用户自己在改的 `rsrc_windows_amd64.syso`、`scripts/make-icon.sh`（**不要动**）。

---

## 0. 一句话状态

板（`application/hub`）已经是唯一 hub；**TUI 与 GUI 两个前端都已作为 split 消费者真跑起来**（有跨进程与双观察者用例为证）；两份重复的"板上视图缓存"已抽成 `driver/boardview`；**下一步是把 headless 也变成端口消费者（它就是本架构的参考测试消费者）**，再谈协议扩容与删 mono 装配表。

---

## 1. 已做的（带证据，可复核）

| 提交 | 内容 | 复核方式 |
|---|---|---|
| `63ffb2a9` | `gui.DriverDependencies(DriverPortSet, DriverOptions) (Dependencies, *DriverView)`：GUI 的 37 格 deps 改成端口支撑，**12 格接上、25 格明说未接线** | `go test ./gui/ -run TestGUISplitDependenciesAgainstRealBoardAndSessiond -v`（真 hub + 真 sessiond，**不是 SKIP**） |
| `a667562f` | `boot`：`-topology=split -frontend=gui` **从拒绝改成装配**（`SplitAttachGUI` → dial → `splitGUIDependencies` → `gui.Run`）；放行面收成一份清单 `splitWiredFrontends=["gui"]`；`SplitOptions.StartHidden` | `go test -tags gui ./boot/ -run TestSplitGUI -v` 五条全 PASS |
| `6ac8a4b2` | 抽 `driver/boardview`：`boot.TUIHub` 与 `gui.DriverView` 的视图缓存合成一份，两边改薄委托；差异 D1–D9、规则 B1–B11 写进包注释 | `go test ./driver/boardview/ ./boot/ ./gui/ ./tui/ -count=1` |
| `ed05b251` | `driver/boardview/seam_test.go`：在**合并点**钉住接缝去重（见 §4 的坑） | 改坏 `mergeOlder` 必红 |

**关键可执行证据（用户要的"hub 管 sessiond + 观察者模式到不同前端"）**

- `TestSplitGUISubmitReachesTheSessiondRow` —— 真 hub + 真宿主：gui 侧 deps 发的一句话，宿主收到原文，事件进了会话时间线。
- `TestSplitGUIDualObserversSurviveOneClose` —— 同板挂 TUI 驱动 + GUI 观察者，两边都收到宿主事件；**关掉 GUI，TUI 仍收到第二轮、快照仍有行**。
- `TestSplitGUIAssemblyListsSessionsWithoutOpeningAWindow` —— 装配路径本身不开窗口即可验证。

---

## 2. 未做的（按优先级）

| # | 事项 | 卡在哪 | 谁该做 |
|---|---|---|---|
| 1 | **headless 改吃统一端口 + 当参考消费者**（工作项 `wi-m11-headless-split` 已写好、已排进 `m11-headless` 里程碑） | 无阻塞，可立刻派 | impl-boot |
| 2 | **统一事件词表**（见 §3 第 1 条） | 需要设计决定：以线上 `contract/hub` 为准，进程内 `kernel/event` 投影对齐 | 待定，需用户拍板顺序 |
| 3 | **板协议扩容**：把 GUI 缺失的约 23 格补成板方法（每条要：方法常量 + 宿主侧处理 + 权限判定 + `ProtoVersion` 升级） | 这是真重活；建议按用户最常点的顺序分批：账号 / 权限开关 / 目标 → 再其余 | impl-reads + verifier |
| 4 | **删 mono 装配表**（`boot` 里 `guiDependencies` 那一张） | 硬前置：第 3 条没做完就删，等于让 GUI 凭空丢 23 格功能 | 最后做 |
| 5 | **真二进制人工冒烟** `seelex -topology=split -frontend=gui` | 会开窗口 → 按桌面纪律不能由 agent 抢前台，**必须用户确认后做** | 用户 |
| 6 | `Subagents` 那格接不上：GUI 要 `port.SubagentInspector`（`Detail`/`ClearTree`，读宿主本进程记录），板上只有 `execution.subagent_list` | 需要新增一格 `Dependencies.SubagentList port.Subagents`（要动 `bridge.go` + 生产装配表） | impl-frontend |
| 7 | split 下快照是**有损投影**：运行原件（model/effort/plan/todo/teamwork/子代理树/压缩记录/工作区）拿不到；`Chat.Running` 不猜（两套状态词表） | 要靠协议扩容或专门读面解决 | 排在第 3 条之后 |
| 8 | `gui.DriverView.report` 字段疑似无人使用（`driverSessionCatalog` 有自己的上报口） | 只需确认后删 | 小活 |
| 9 | GUI 的"选中会话"还没接到 `DriverView`（catalog 无 `Select` 钩子） | 需决定：暴露 `DriverView` 给 bridge，还是加一格 `Selection` 端口 | impl-frontend |

---

## 3. 重复清单（实测数字，不是印象）

| 重复的东西 | 位置 | 规模 | 状态 |
|---|---|---|---|
| **事件词表两套** | 进程内 `kernel/event`：`snapshot.changed`/`message.delta`/`tool.started`/`chat.changed`… ↔ 线上 `contract/hub`：`turn.started`/`item.delta`/`turn.completed`/`approval.opened`… | 两套词表 + 各自的推送投影 | **未解决**。今天唯一的投影点是 `boot/tui_hub_events.go` 的 `eventOf`；GUI 走 split 时要再写一份 = 第三份。**统一落点应是 `driver/boardview`（已存在）里的唯一投影函数** |
| **能力面三份同名实现** | `gui/bridge.go`（117 个 Wails 方法）/ `headless/headless.go`（41 个 `case "名"`，命名与 GUI 同一套）/ `tui.Dependencies`（11 格） | 117 : 41 : 11 | **未解决**。9 组端口是唯一收敛点；headless 先迁（第 1 项） |
| **deps 形状三份** | `gui.Dependencies` 37 格 / `headless.Dependencies` 17 格 / TUI 11 格 | 37 : 17 : 11 | 同上；`gui` 侧已有一半走端口 |
| **视图缓存两份** | `boot/tui_hub_ports.go`+`tui_hub_events.go` ↔ `gui/driver_deps.go` | 原 1134 行 | **已合成一份**（`driver/boardview`）。**注意**：总量 +230、被合并的两处 −121——真正重复的只有约 120 行，其余是两条用法不同的差异（D1–D9）+ 128 行对账注释。要净减只能删注释或回收差异，见 §4 坑 2 |
| **装配表三张** | `boot/frontend_gui.go`（mono）/ `boot/split_frontend_tui.go` / `boot/split_frontend_gui.go` | 三张表 | **未解决**。mono 那张要等协议扩容后才能删 |
| **接缝去重规则两层** | `boardview.mergeOlder`（B8）与 `boardview.ApplySnapshot`→`rowsBelow`（B7） | 2 处 | **今天发现的真坑**，见 §4 坑 1 |

---

## 4. 两个坑（今天踩到的，别重犯）

**坑 1：规则重叠会让用例钉不住真正的合并点。**
`mergeOlder` 的接缝去重（B8）被 `ApplySnapshot` 的「裁到 tail 首行」（B7）掩盖：我把 `mergeOlder` 两处判据短路后，`gui.TestDriverHistoryPaginationDedupesSeam` 与 `test.TestTUIHubSixPortsEndToEnd` **仍然全绿**（因为 B7 顺手修掉了重复行）。定位方法是往 `mergeOlder` 里插 `println` 再用 `-v` 跑——`go test` **通过时默认吞掉 stdout**，不加 `-v` 会误判"这段代码没被执行"。
→ 已补 `driver/boardview/seam_test.go` 在合并点钉住。**以后改接缝/翻页逻辑，必须有一条用例直接钉住被改的那一层。**

**坑 2：先写测试的人不知道自己不是唯一实现。**
`gui/driver_deps.go` 是这一轮新写的，写它的人不知道 `boot/tui_hub_ports.go` 里已经有一份同形的视图缓存，于是第二份被造出来。**派"新写某前端能力"的活时，派活正文必须写清"先看 `driver/port` 与 `driver/boardview` 有没有现成的，没有就在提交信息里说明为什么没有"。**

---

## 5. 要删的（带前置条件，别提前删）

| 要删的东西 | 前置条件 | 删了会怎样 |
|---|---|---|
| `boot` 的 mono 装配表 `guiDependencies` / `startGUI` 那条路 | **协议扩容覆盖那 23 格之后** | 提前删 = GUI 在 mono 下凭空丢账号/目标/权限开关等 23 格功能 |
| `headless/headless.go` 里 41 个 `case` 的分派表 | headless 迁到端口 deps（第 1 项） | 提前删 = headless 无法工作 |
| `gui.DriverView.report` | 确认无引用 | 无风险，小活 |
| 32 个 worktree 中的废弃验证树 | 逐个确认无未合并提交 | 见 §7 环境债 |
| `kernel/event.EventHub` 在 split 形态下的角色 | 统一事件完成、且板接管扇出之后 | 提前删 = mono 前端没事件 |

---

## 6. 架构强调（红线，写在这里给下一个人）

1. **一个 hub**：`application/hub`。不要再造第二个"负责编排/扇出"的东西。`boot.TUIHub` 这类名字里带 Hub 的**是客户端视图适配器，不是 hub**——它已薄委托给 `driver/boardview`，将来若改名（→ `boardview.Client`）对用户是好消息。
2. **一个协议**：`contract/hub`。驱动向方法现行 20 个；**新增方法必须升 `ProtoVersion`**，方法名是身份不是文案（改一个字母就是新方法）。
3. **一个端口面**：`driver/port`。前端只许对着端口写；`mono` 与 `split` 的差别**只能**是"注入了哪个实现"，不许是"两套代码"。这是本架构最重要的一条，也是 headless 那一项的真正目的。
4. **一个事件源**：以线上词表为准（`contract/hub` 的宿主事件）。进程内总线必须投影成同一套，投影函数**只许有一处**。
5. **不许有第二真相**：`port.Push` 故意保留原始 `Params`、不造统一结构（造了就会与协议漂移）。同理，快照是板的有损投影，缺字段就留零值并说明，**不许前端自己编**。
6. **不许静默**：没有来源的格必须报"缺哪个端口/哪条板 RPC"（`gui.UnwiredError` 的形状），不许返回空列表假装成功。六个无 error 通道的读法也要各打一行原因。
7. **桌面纪律**：不升窗口、不抢前台、不动用户正在改的文件（`rsrc_windows_amd64.syso`、`scripts/make-icon.sh`、`gui/frontend/dist/*`）。真二进制冒烟交用户。
8. **交付纪律**：判据要能"改坏必红"。只跑一遍绿不算证据；把判据改坏、确认它红、再还原，才算。

---

## 7. 环境债（交接时必须知道）

- **316 个提交未推送**（`git rev-list --count origin/main..main`）。
- **32 个 worktree、103 个本地分支**。其中 `G:/Program/go/seelex/tmp/verify-*`、`tmp/reshape/*`、`C:/Users/redre/AppData/Local/Temp/seelex-idle-baseline-*`、`G:/Program/go/seelex-seelex-*` 多为历史验证树；`G:/seelex-worktrees/*` 与 `.codex/worktrees/*` 可能是别的工具在用——**逐个 `git log` 确认后再删，不要批量 prune**。
- 工作树当前在 `main`；`refactor/boardview` 已 ff 合入，可删。
- `-race ./gui/` 曾预存 flake（本会话早期修过一批），改并发相关代码仍要跑一次。

---

## 8. 复核命令（照抄即可）

```powershell
cd G:/Program/go/seelex
$env:GOWORK="off"
go build ./...                                          # 0
go build -tags "gui desktop production" ./...            # 0
go test ./boot/ ./gui/ ./tui/ ./driver/boardview/ -count=1
go test -tags gui ./boot/ -run TestSplitGUI -v           # 五条，含双观察者与跨进程
go test ./gui/ -run TestGUISplitDependenciesAgainstRealBoardAndSessiond -v
go test ./driver/boardview/ -count=1                     # 含 seam_test.go 的合并点钉点
```
