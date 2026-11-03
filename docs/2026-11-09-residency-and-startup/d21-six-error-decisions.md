# D21 落地：只给真会失败的 6 格补 `error`

> 本文是 D21（2026-11-03 拍板）的落地说明：**6 个方法补 `error`，另 10 个保持不带
> `error` 并在端口声明处逐条写明理由**。清单与判据来自
> `w1-contract-census.md` §9，这里只记"怎么落的地"和"落地时发现的真实代价"。

## 1. 判定口径（一句话）

`error` 是给**会失败的动作用**，不是给"形状统一"用的：

- **补 `error`**：动作真的可能失败——写盘、写视图投影、停回合、读需要装配的目录。
  今天它们用 `false` / 零值 / 空列表表示失败，调用方无法区分"失败"与"结果就是空"，
  那是 C10 明令禁止的"边缘失败不说"。
- **不补 `error`**：纯内存读或进程内状态位（目录切片、布尔开关、本进程闲置判定）。
  给它们加 `error` 属于形式主义：返回值永远 `nil`，反而制造"这里会失败"的错觉。

**纪律**：owner 自己返回 `error`（不是适配器合成 `nil`）。谁在 `boot/mono_*` 适配器里
写 `return owner.X(), nil`，谁就把"永不失败"写成了会过期的断言——哪天 owner 开始失败，
没人会回来改适配器。适配器只做一件事：一行转发。

## 2. 六格逐条（owner → 端口 → 适配器 → 调用点）

| # | 方法 | owner 侧的失败来源 | 签名 |
|---|---|---|---|
| 1 | `Switches.SetFullAccess` | 写盘（持久化档位 + 运行时档位 + 审批自动位） | `(bool, error)` |
| 2 | `WorkspaceActions.UnbindWorkspace` | 视图投影写不进去（视图端口未装配） | `error` |
| 3 | `TurnControl.CancelChat` | `turn.off` 三类失败 + "没有可停的回合" | `(bool, error)` |
| 4 | `PerfReader.PerfStats` | 快照源未装配（旧实现：锁内 panic） | `(protocol.PerfStats, error)` |
| 5 | `ViewSnapshot.Snapshot` | 视图协调器未装配（旧实现：静默零值） | `(protocol.Snapshot, error)` |
| 6 | `Completion.Suggestions` | 补全目录未装配（旧实现：调用即 panic） | `([]dto.Suggestion, error)` |

前端（Wails 侧）对应"从总是 resolve 变成可能 reject"，11 处 `invoke` 调用点逐个包
`try/catch` 并给人话 fallback（见 §4）。

## 3. 十格为什么不带 `error`（注释已写进端口声明）

| 方法 | 理由 |
|---|---|
| `Switches.SessionReleaseWindow` | 纯内存状态位读，owner 只回一个 `int` |
| `ViewEvents.Subscribe` | 返回**活**订阅对象；本进程内的订阅要么拿到对象，要么装配处就没交进来 |
| `SessionCatalog.ListSessions` | 会话目录的纯内存读（目录由 owner 持有、由事件推进） |
| `TurnControl.BeginGracefulShutdown` | 纯状态位写（置 draining），没有可失败的动作 |
| `TurnControl.AnyChatRunning` | 读本进程会话单元状态 |
| `TurnControl.CancelAllChats` | 遍历已登记的 cancel 闭包，单个闭包无法失败 |
| `WorkItems.SessionLive` / `SessionPage` | 本进程实时投影的纯内存读 / 分页切片 |
| `ToolRecords.Board` / `Enabled` | 已累积投影的读 + 一个布尔开关 |
| `Prompts.Layers` | owner 已备好的层列表切片 |

## 4. 落地时发现的真实代价（重要）

### 4.1 `ViewSnapshot.Snapshot` 的扇出远大于预估

census §9.3 估的是"16 格 × 4–6 文件"。实测：**owner 这一个签名改动牵出约 250 个调用点**，
其中 240+ 是 `*_test.go` 里对 `components.Session.Snapshot.Snapshot()` 的取值
（`application/assembly/integration` 100+ 个文件、`test/` 36 个文件、`gui/` `tui/`
`console/` `headless/` `e2e/` 各自几处）。

处理方式：**每个包一个取数入口，而不是逐点改**——

- `application/assembly/integration/view_snapshot_read_test.go`：`viewSnapshot(t, app)`
  （用例方法）与 `viewSnapshotQuiet(app)`（harness 方法，签名里没有 `*testing.T`）。
- `test/view_snapshot_read_test.go`：同两个入口。
- 生产侧同构：`application/assembly/view_snapshot_read.go` 的 `viewSnapshot(app)`（装配层
  内部回调/投影收集用，无上报口 → 留痕 + 零值）、`gui/bridge.go` 的 `bridge.viewSnapshot()`
  （19 处内部读法 → 日志 + 零值）、`tui/types.go` 的 `(*Model).readSnapshot()`
  （状态行写原因 + 沿用上一帧）。

判据：Wails 暴露的那一条（`Bridge.Snapshot`）把 `error` 原样交给前端；**没有上报口的
位置才退化成"日志 + 零值/上一帧"**。这条分界是本批最重要的设计判断，也是"静默"与
"说了但说不出去"的区别。

### 4.2 `CancelChat` 的 `false` 不是"没关系"

进程内实现原本把"没有可停的回合"和"停掉了"压成一个 `bool`。落地时新增
`lifecycle.ErrNoRunningTurn`：`false` 现在一定伴随一条可区分的失败，前端因此能说
"没有正在运行的回合"，而不是按了没反应。驱动形态（`*TUIHub`）另有三类真实失败
（没有会话 / `turn.off` 调用失败 / 回执 `accepted=false`），各自给原因。

### 4.3 两格的失败来源目前只有"未装配"

`UnbindWorkspace` 与 `PerfStats` 在 mono 形态下唯一的失败来源是"组件没装配"：
`store.UnbindSession` 仍是 fire-and-forget（`contract.WorkspacePort` 的签名没有 `error`，
改它要动公共契约），`PerfStats` 的计算依赖全是函数值。这两格的 `error` 是**真的**，
但**今天在生产路径上不会触发**——它们真正的用武之地是 split 形态：板子不在、视图没接上。
`UnbindWorkspace` 要等 `store` 那条路补上 `error` 才谈得上"解绑失败可以说清是哪一步"。

## 5. 判据

两批各自的读数写在对应提交正文里（`git log`）。纪律：**每批都跑两种构建标签**，
因为 `boot/frontend_tui.go` 是 `//go:build !gui`、`boot/frontend_gui.go` 是
`//go:build gui`——只跑 `-tags "gui desktop production"` 会漏掉 tui 版的编译。
