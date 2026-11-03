# 当前工作总纲（Work Plan）— 搬迁 · subagent/teammate · 代码审美

> **这份文档是当前全部待办与已定决策的唯一清单。**任何一行与代码不符时以代码为准并回来改本文；
> 任何新的决策必须先在 §2 记账再动手。
>
> 上位与配套文档：
> - `README.md`（本目录）—— P0–P3 已交付的三域常驻与启动编排，判据原文在它的 §5
> - `board-migration-plan.md` —— 板端搬迁的施工图（逐端口判定、unit 映射、协议增量、§8 lift & shift、§9 议程、§10 subagent/teammate、§11 执行核）
> - `docs/product/roadmap-2026.md` —— 产品阶段（阶段 0 = 2026 Q4 = 现在）
> - `docs/2026-11-08-subsession-isolation/HANDOFF.md` —— subsession 隔离交接稿（**注意 §10 已整节作废**）

---

## 1. 现状（已交付，不再改动）

| 内容 | 状态 | 依据 |
|---|---|---|
| 三域常驻 P0–P3 | ✅ 已提交 | `bf1f245f` / `3cd28953` / `e35faacf` / `e1162c8b` |
| `session-split` P0–P6 | ✅ 已收口 | `74c19c8b` + `2026-11-02-p6-accept/` |
| 契约：47 方法 / ProtoVersion 7 / 13 错误码 | ✅ 现状 | `contract/hub/methods.go`、`version.go`、`errors.go` |
| 工作树 | 只剩用户那 6 个未提交文件 | `git status --porcelain` |
| **W5** teammate 收口 | ✅ 已交付（默认开，代码定案） | 见 §3 W5 与 `boot/sessiond.go` 的 `subsessionProcessEnabled` |
| **W1** 契约搬家（第一批） | 🚧 进行中：声明已搬到 `driver/port`（32 接口），`gui`/`tui` 退化为再导出；`ctx` 补全与 `DriverPorts` 扩容在后续提交 | `docs/2026-11-09-residency-and-startup/w1-contract-census.md` |

---

## 2. 决策台账（每条都有出处，改它要先改这里）

| # | 决策 | 理由 | 出处 |
|---|---|---|---|
| **D1** | 搬迁判据 = **假想「上级 dot + 跨设备续跑」两个异构客户端必须能做什么** | 可判定、不随进度漂移。**措辞避开"手机端"**：roadmap v1.0 明确「❌ 移动端」 | 本目录 §0.1 / roadmap §4 |
| **D2** | 搬迁方式 = **lift & shift**：契约从 `gui/dependencies.go` 的 105 个方法签名抄，不重新设计 | `application.*` 全是类型别名（`Snapshot = model.Snapshot = protocol.Snapshot`），真身已在 `contract/protocol`；造路由远比造契约便宜 | plan §8 |
| **D3** | **实现不搬**：`assembly.Components` 留在 sessiond；hub 只持「路由 + 板侧状态」 | 搬实现会让 hub 变引擎并与 sessiond 各持一份状态 | plan §8.1 |
| **D4** | 契约源：**范围取 gui 的 105 方法，形状取 `driver/port` 的跨进程版**（ctx + error） | 79/105 个方法不带 ctx，进程内形状不能直接当跨进程契约 | plan §8.2 |
| **D5** | **领域 unit 分层**：`accountunit`/`sessionunit`/`policyunit`…；`boardunit` 只持有 + 路由 + 在册/租约/收尾，**不含任何领域判据** | 杜绝上帝模块；号池与会话不得同住一个 unit | plan §0.2 / §2 |
- ✅ **`application/hub/server/` 收窄（分两步）**：(1) 分层判据 `test/hub_server_transport_test.go`（只许 import contract/* 与 application/hub）——实测 25 个文件本来就合规；(2) `sessionunit` 分包（`cfd16d4d` + 合并 `fb687f23`）把会话驻留/恢复的领域侧搬进 `application/hub/units/sessionunit/`，`server/` 留门面。余下 unit（turnunit/policyunit/goalunit…）按同一形状续做。
| **D7** | **关键/边缘分级**：关键模块失败 → 返回错误 + 明确"不能运行"；边缘模块 → 兜底 + **上报原因**。unit 边界与分级是两个维度，同一 unit 内混合时必须分别暴露接口 | 现状 `DriverPorts.Complete()` 把 6 端口全当关键，与边缘兜底冲突 | plan §4 |
| **D8** | **不撤回任何已提交工作**（逐项判定过：P1 `driver/port` 作模板被吸收、P2/P3 全部正交保留） | 需要的是合并 + 扩容，不是撤回重做 | plan §8.4 |
| **D9** | **subagent = 父进程内协程**（语义是"本地工具调用"）；**teammate = 独立 `sessiond --role=subsession` 进程**（日后可能是 dot 或其他节点） | 两者产品语义不同：subagent 不需要独活/可寻址/独立时间线 | plan §10.1 |
| **D10** | **不统一进程形态，先抽共享执行核** `RunRound(Scene+Member+Task) → Record`；**宿主选择按"生命周期是否可能超出父回合"判据，不按 `Kind` 分支** | `Kind` 注释原文：「实现若出现 `if kind == KindTeammate`，说明契约没抽对」。真正贵的是两条执行路径，不是两种隔离形态 | plan §11 |
| **D11** | **HANDOFF 阶段 1–4 缩水**：teammate 侧已就绪（`24ed01a0`/`f99b88bf`/`80d6a606`）；**撤销"把 subagent 进程化"** | HANDOFF §1 的"subagent / teammate 都进程化"是过度概括 | plan §10.4 |
| **D12** | **`host.query` / `host.query_result` 不存在**，不得实现 | HANDOFF §10 整节已标注「已被推翻，仅作历史稿」；`contract/hub/methods.go` 命中 0 处 | plan §9.4 |
| **D13** | 议程顺序：**W5 → W1–W4 → W6 → W7 → W8 →（W9/W10 穿插）→ W11 → W12** | 先澄清语义（最便宜），再搬契约，最后验证首次运行 | plan §9.3 / 本文 §4 |
| **D14** | **W8（删 mono / split 转缺省）必须排在 W7 首次运行闭环之后** | `mono` 是运行期回滚开关；先删等于把回滚手段换成"重编产物" | plan §9.3 |
| **D15** | HANDOFF 阶段 2/3 需要的新方法**并入 W4 的 v8 一次升版** | 每次升版都要同批改 `hub_test` 计数、`read_test` 拒绝样本、兼容矩阵 | plan §9.3 |
| **D16** | **代码审美 = 机器可判定 + 五条人读规则**（见 §5） | 本仓库把 taste 写成了 70+ 架构门禁；但门禁抓不到"叙述失真" | plan §10.5 / 本文 §5 |
| **D17** | **`DriverPorts` 扩容到 28+ 字段与 W4 同批**，不在 W1 先摆 21 个恒 nil 的字段 | 字段今天没有任何实现能填（`hubclient` 还没有那些线上方法），先摆出来就是装饰：`Complete()` 要么把它们当缺（装配必失败），要么忽略（字段存在但没人读）。W3 的 `Critical()/Optional()` 分级先立好判据，W4 一次性接线 | plan §8.3 的"扩容"一行 + 本文 §5.1 可删性 |
| **D18** | `Subscribe*` 三条**不搬**（留在 `gui`/`tui` 的本地声明），由 W2 一次接板侧 `observer.register/ack` 通道后整体过界 | 它们的返回类型 `event.Subscription` 是 `kernel/event` 的**活对象**，而 `driver/port` 的传递闭包门禁不许 import `kernel`；直搬只有"在端口包里刻一份同形结构"一种写法，那就是第二份订阅真相 | `test/driver_imports_test.go` 的 forbidden 列表 + `w1-contract-census.md` §2 |
| **D19** | `gui` 的 `Subagents`（详情/清理）在 `driver/port` 里叫 **`SubagentInspector`**，GUI 侧名字保留为别名 | `port.Subagents` 这个名字已被**线上读面** `execution.subagent_list` 占用，两个概念不可合成一个接口（前者是本进程记录，后者是板侧投影） | `driver/port/subagent_inspect.go` |
| **D20** | **W1 第二批补 `ctx` 的落法 = boot 侧纯形状适配器**（用户 2026-11-03 拍板选 B） | 实测样板（`w1-contract-census.md` §8）：owner 加 `ctx` 会连带 `contract` 宿主端口、`internal/host`、`headless` 的第二份同形声明、`e2e` 与十余处直调 owner 的测试——2 个方法 ≈ 20 文件，外推 75 个 ≈ 500+ 文件；且 `tui/tui.go`、`headless/headless.go` 只能造空 `ctx`（装饰形参）。改法：`driver/port` 带 `ctx`（跨进程契约），mono 绑定在 `boot` 加零判据的形状适配器（一行转发、`ctx` 丢弃并注明理由），`application/*`、`contract/*`、`internal/host` 一行不动；适配器在 W8 split 转缺省后整文件删除 | census §8 | 
| **D21** | **16 个"既无 ctx 也无 error"的方法：只给真会失败的 6 格补 `error`**（用户 2026-11-03 拍板选 ①） | D20 的适配器只做零判据转发，所以"补 error"必须先回答**谁产生这个 error**：在适配器里合成 `nil` 等于断言"本进程永不失败"，那是个会过期的假账。所以 6 格（`SetFullAccess` 写盘 / `UnbindWorkspace` 切工作区 / `CancelChat` 停回合 / `PerfStats` / `Snapshot` / `Suggestions` 读盘或跨边界读）走 **owner 也真返回 error**；其余 10 格是纯内存读或 LOCAL 状态位（`Board`/`Enabled`/`AnyChatRunning`/`SessionLive`/`SessionPage`/`BeginGracefulShutdown`/`CancelAllChats`/`ListSessions`/`Subscribe`/`Layers`）**不补**，在 `driver/port` 注释里逐条写明理由。前端影响面实测：只有 6 格暴露 Wails、JS `invoke` 调用点合计 11 处，逐处补 `try/catch` | census §9 |
| **D22** | **板 → 宿主只开一条单元调用隧道 `host.invoke`，不做 26–30 条独立协议方法**（用户 2026-11-03 追问"是否重复造轮子"后按 plan §6/§8.1 的方向定案） | 板与宿主同机、同产物、同一 `install_id`，不需要逐方法跨版本兼容；逐条新增只会让方法表与兼容矩阵膨胀，且仍解决不了"取回结果"。边界写死：宿主只答注册过的方法（未注册回 `METHOD_NOT_IMPLEMENTED`）、板只转自己方法表里的方法。**取代 plan §8.3 的"26–30 条"估算**。落地 `ebe97f77`。 |
| **D23** | **剩余 17 个无 `ctx` 的端口方法一律补 `ctx` 作首参**（`Board` / `Enabled` / `CancelScheduledTask` / `SessionLive` / `SessionPage` / `Suggestions` / `Layers` / `PerfStats` / `SetFullAccess` / `SessionReleaseWindow` / `Snapshot` / `ListSessions` / `BeginGracefulShutdown` / `AnyChatRunning` / `CancelAllChats` / `CancelChat` / `UnbindWorkspace`） | 端口是**跨进程契约**，统一形状比"这格今天用不上 ctx"更值钱：W4 之后这些方法逐个搬上 `host.invoke` 隧道（D22），届时每格都要 `ctx`，补一次的机械成本与补两次相同。owner 侧仍然一行不动——`ctx` 由 boot 的 mono 适配器一行转发并注明丢弃理由（与 D20 同一把尺）；`gui`/`tui` 的 Wails 绑定传 `context.Background()` 并写明"前端调用没有请求作用域"，前端 JS 契约不变。判据：`driver/port` 再无无 `ctx` 的接口方法（新增机器用例防复发），`test/mono_adapter_shape_test.go` 仍绿 | 2026-11-03 记账时实测：`driver/port` 114 个接口方法里 17 格无 `ctx`，而 D21 只对 **error** 做过逐格判定、从没对 `ctx` 说"不补"——W1 段"第二批次收官"与"第二批余下"两处口径互相打架，本决策收口 |
| **D24** | **W7 首次运行闭环由 leader 在本机代跑**（用户 2026-11-03 拍板选 B）：用真实账号 / 真实额度 / 真实数据，判据仍是"安装 → 配 accounts → 跑通一个真实任务，30 分钟内" | 这是三域架构唯一的实测验收，串行等用户手动跑会把 W8 无限期挂住；用户已授权代跑 | 用户决定 2.1=B |
| **D25** | **板侧方法面接入 = 按 GUI 真实按键链排**（session → turn → board → policy → workspace → conversation → account → local → subagent → goal/media/ssh），且**非必要不新增方法**：一律按 `board-migration-plan.md` §2/§3 的 unit 归属表与 §8 lift & shift 搬运**成熟 unit**；确要新增，先证明现有端口无法表达并在此记账 | 用户原话："之前有整理过搬迁方案和方法的，非必要不创建新方法，直接搬运成熟的 unit 会更加高效"。新造方法 = 第二份真相（§5.2-2） | 用户决定 2.2=A |
| **D26** | **账号池费用可视化做进前端**：模型/账号**添加时支持装配端口**（endpoint），并提供"请求端口"动作返回**剩余额度**。链路 = 模型 → 端口 → 额度 | 用户原话："这个拓扑链路明确了，在模型添加的时候支持装配端口，然后点击请求端口后返回剩余额度不就 OK 了"。这是产品面（W12），不改协议形状 | 用户决定 2.3 |
| **D27** | **sessiond 生命周期受 hub 调度**：支持**休眠**（可被唤醒），**不支持主动退出**；关机只由他人（hub / 指令）发起。⇒ W10 的 `--idle-exit`（空闲自退）**作废**，改成"空闲 → 休眠"，并加一条"禁止 self-exit"的判据 | 用户决定 2.4：sessiond 不该自己消失——自退会让 hub 的租约/在册表拿着一条死连接，且"谁能关机"必须只有一处 | 用户决定 2.4 |
| **D28** | **W11（上级 dot / A2A）本轮不纳入**；跨设备 / 上级接入用 **nginx 反代到本地 hub 端口充当 frontend**，不新造协议 | 用户决定 2.5：hub 的 frontend 面已经是协议边界，反代即可；造 dot 协议违反审美规则 4（为假设的未来抽象） | 用户决定 2.5 |

---

## 3. 工作清单（W1–W12）

每项都要满足 **DoD（§6）**。

### W5 · teammate 收口：三处叙述失真 + 默认开关定案（**最先做，最便宜**）

| 处 | 失真 | 改成 |
|---|---|---|
| `backend/workunit/ports.go` `SubsessionSpawner` 注释 | 自述服务"subagent / teammate"，实际只有 teammate 走 | "只服务 teammate（作业型 worker）；subagent 是父进程内的本地工具调用，不走此端口" |
| 同文件 `SubsessionSpawnRequest.Kind` | 值域含 `KindSubagent`，注释又写"描述性标注，不是分支判据" | 明确"仅为记录/审计标注，永不作判据"，或收紧值域 |
| `boot/subsession_spawn.go` | 同文件矛盾：常量注释"（默认关）" vs 纪律 4"默认就委派（`wi-m5-default-on`）" | **先用代码定案**（默认开/关决定 teammate 首次运行是进程还是协程），再只留一句 |
| 文档里的 `attachSubsessionSpawner` | 部分文档写"该名字在代码里已不存在"——**这句是错的**：它确实存在（`boot/sessiond.go:396`，负责构造 + `install.SetSubsessionSpawner`）。缺的是"注入引擎"那一格：`backend/engine/assemble/runtime_deps.go:107` 的 `SetSubsessionSpawner`，判据在 `runtime_subsession_spawner.go:80` 的 `delegateWorkerRound` | 注释里把两格都写清（构造安装 / 注入引擎 / 判据），不许只写半格；已按此改 `boot/subsession_spawn.go` 与 `boot/sessiond_host.go` |

判据：`go build ./...` = 0；`go test ./backend/... ./boot/... -count=1` 全绿；三处注释与判据一致（人读复核）。

### W1 · 契约搬家

`gui/dependencies.go` 的 35 接口 / 105 方法 → `driver/port`（每 unit 一个接口文件），**补 79 个 `ctx` + 缺失的 `error`**；`gui/dependencies.go`、`tui/dependencies.go` 退化为再导出或删除；`boot/driver_ports.go` 从 7 字段扩到 28+（**板侧按 unit 分组，不平铺**）。


> **W1 进度（2026-11-03）**
> - ✅ **第二批次收官（2026-11-03）**：79 个无 `ctx` 方法已落 **64 格**进 `driver/port`（mono 形态走 `boot/mono_*_adapter.go` 一行转发），剩 2 格按 **D18** 挂账（`SubscribeSession*` 等 W2 接 observer 帧，W2 片 3 已落地，可回收）。
> - ✅ **D21 六格 error 落地并合并（`c36e97d0`）**：`SetFullAccess` / `UnbindWorkspace` / `CancelChat` / `PerfStats` / `Snapshot` / `Suggestions` 从"静默零值或 panic"改成真返回 `error`；其余 10 格的"不补理由"逐条写在 `driver/port` 注释与 `docs/2026-11-09-residency-and-startup/d21-six-error-decisions.md`。合并时手工解了两处冲突（`gui/bridge.go` 保留 W2 片 3 的 `viewStream` + 采纳 `viewSnapshot()`；`gui/dependencies.go` 整份取 main，因为子代理那侧还留着已被 W2 片 3 拆掉的 `ViewEvents`）。
> - ✅ **D18 收口（实测，非声明）**：`driver/port` 里**没有任何 `Subscribe*`**，它对应的是 `Observations` 端口——`Observe(ctx, ObservationOptions) (<-chan Push, error)` + `Ack(ctx, map[string]uint64) error`（`driver/port/port.go:228`）。三条活对象订阅（`Subscribe` / `SubscribeSession` / `SubscribeSessionWithReplay`）**从未过界**，这正是 D18 的原意；它们的进程内形态只剩 `tui/dependencies.go`（TUI mono 的历史路径）与 `boot/mono_observations.go`（`port.Observations` 的进程内实现），随 W8 删 mono 一起退场。
>
> - ✅ **第一批**：32 个接口声明搬到 `driver/port`，`gui`/`tui` 退化为再导出（`ab21a4fa`）。
> - ✅ **第二批 · 分批 1（policyunit，按 D20 走形状适配器）**：`Switches` 的 5 个 ctx 格
>   （`SetPermissionTier` / `SwitchEffort` / `SetReasoningEffort` / `SetLoopLimit` /
>   `SetSessionReleaseWindow`）落地；新增 `boot/mono_policy_adapter.go`（8 个一行转发，
>   `SwitchPlugin` **原样转交** `ctx`——owner 侧真读它）；mono 绑定的 GUI / TUI 改走适配器；
>   `application/*`、`contract/*`、`internal/host`、`headless/*`、`e2e/*` **一行未动**。
>   门禁：`test/mono_adapter_shape_test.go`（AST：每个方法体恰好一条 `return adapter.owner.X(...)`；
>   **已做变异验证**——给一个方法加 `if` 立刻红）。
> - 🔁 **第二批余下（口径由 D23 收口，不再逐批讨论）**：实测 `driver/port` 还剩 **17 格**无 `ctx`
>   （`boardunits` 5 / `turn` 4 / `local` 3 / `policy` 2 / `session` 2 / `workspace` 1，清单见 D23）。
>   原文"每个 unit 一批"作废：一次收敛，owner 侧一行不动，`ctx` 由 boot 适配器一行转发并注明丢弃理由。
> - ⏳ **16 个"既无 ctx 也无 error"的方法**：补 `error` 会改 Wails 方法层的返回形状（前端 JS 契约），
>   与 W4 的协议升版一起排，**不放进机械批次**。
### W2 · `Subscribe*` 接 `observer` 通道

`ViewEvents` 的 3 条 `Subscribe*` 返回 `event.Subscription`（活对象，不可序列化）→ 接到板侧既有 `observer.register/ack/unregister` + `event/gap/replay/synced` 帧。**这是唯一需要"改造"而非"搬运"的契约。**

### W3 · `boardunit` 分级契约 + `server/` 收窄 + unit 骨架
- ✅ **`guiResidency()` 的关键/边缘分流**（2026-11-03）：原来"失败一律 stderr + nil"，把两类事混成一种表现——甲"没有板（mono 正常）"与乙"有板但不可用（`ErrHubContended`/`ErrHubIncompatible`/`ErrHostNotRegistered`）"。现在按**错误类别**分流：乙返回 error，`startGUI` 据此拒绝启动并点名原因；甲只在日志里留一句人话。判据三组（`boot/gui_residency_policy_test.go`，`-tags gui`）。注：split 形态的 GUI 今天在 `StartFrontend` 更早处就被 `splitNotWired` 拒绝，所以这条规则的执行点在 mono 路径上，split 接线时不需要再改判断逻辑。

- `DriverPorts.Complete()` 拆成 `Critical()` / `Optional()`，错误文本按 D7 区分措辞；
- `boot/frontend_gui.go` 的 `guiResidency()` 失败：split 形态下是**关键失败**，必须拒绝启动并点名原因（当前只 stderr + nil）；
- `application/hub/server/` 按 plan §2.2 归位表收窄为纯 transport；
- 15 个 unit 包骨架（每 unit 只持板侧状态 + 路由）。

> **进度（2026-11-03）**：
> - ✅ **`Critical()/Optional()` 已拆**（`f1f795e5`）：关键 5 格（Catalog/Reads/Turns/Answers/
>   Observations）、边缘 2 格（Subagents/Residency）；`Complete()` 已删（留旧入口等于把
>   "全算关键"的失效方向留回去）。同时纠正 `NewTUIHub` 把 `Subagents` 当必填的错归类。
> - ⏳ `guiResidency()` 关键失败未做（还只 stderr+nil）。
> - ⏳ `server/` 收窄与 unit 骨架未做。
> - 📌 已知债：`boot/tui_hub_ports.go` 的 `TUIHubPorts` 仍是与 `DriverPorts` 同形的第二份
>   声明（少 Residency），合并它与 W4 的 `DriverPorts` 扩容同批（D17）。

### W4 · 协议升 v8
- ✅ **W4 前置完成（`ebe97f77`）**：板 → 宿主 `host.invoke` 隧道 + 协议升 v8（D22）。判据 `test/host_invoke_test.go` 走真管道：`demo.echo` 往返、未注册方法回 `METHOD_NOT_IMPLEMENTED`、宿主侧失败回 `INVOKE_FAILED`。

- ⏳ **W4 本体下一步**：把 `boot/hub_reads.go` 的 `storeSessionReads`（板自己查库）换成隧道实现，读面才真正落到 sessiond；随后 unit 方法按注册表逐条接入，**不再需要升版本**。
按 plan §3 的 unit 归属表落 26–30 条方法，DTO 直接别名 `contract/protocol` / `contract/dto`；**并入 HANDOFF 阶段 2/3 的方法**（`host.subsession.spawned/exited` 载荷扩字段、子代理读面）。同批更新 `hub_test.go` 计数、`read_test.go` 拒绝样本、兼容矩阵、`version.go` 版本史。

### W6 · 抽共享执行核
- ✅ **W6 交付（`b5bd6828`，合并 `46b0336c`）**：`backend/multiagent/round` 提供 `RunRound(ctx, Ports, Request) Record`；两处调用点改走它——subagent 侧 `backend/tool/node/agent_node.go:167`（父进程内直连）、role/teammate 侧 `backend/engine/assemble/runtime_role_turn.go:369`（`Ports.Open` 注入引擎）。差异只在 `Ports.Open`，这是 D9/D10 判据的落点。判据：`./backend/multiagent/...` 与 `./backend/engine/assemble/...` 全绿。
- 📌 **W6 遗留**：`RunRound` 的 `Record` 目前只覆盖"一次完整回合"，teammate 的进程事件流分支由 `Ports.Open` 表达，尚无独立场景用例——下一步补一条"同一 `RunRound` 在两种宿主形态下都产出等价 Record"的跨形态判据。

`RunRound(Scene + Member + Task) → Record` 一层、两处调用：subagent 在父进程内跑（`LiveDispatcher` 直连）；teammate 在独立进程里跑（`LiveDispatcher` 换事件流）。宿主选择按 D10 判据。

> **✅ 已交付**（2026-11-04）。开工前先实测了两条路径的回合循环，**结论与计划的措辞有出入，按实测落地**：
>
> - **两处原始调用点**：subagent = `backend/tool/node/agent_node.go` 的 `AgentNode.Run`（`ChatStream` 在旧 164 行；`RecordNodeAssistant` 就是分片落点）；teammate = `backend/engine/assemble/runtime_role_turn.go` 的 `runRoleRound`（`ChatStream` 在旧 368 行；`spec.OnDelta` 是分片落点）。**第三条**也实测到了但没动：teammate 的子进程形态在**子**进程里跑的不是 `runRoleRound`，而是 `boot/sessiond.go` 的 `runHandedTurn` → `SessiondHost.RunDeliveredTurn`（`Turn.RunTurn`）——那是"板→宿主"的回合协议（hub 事件），不是本项要收敛的执行核，且落在 `boot/`（本轮禁改区）。
> - **真重复的那一层**：不是"怎么装配执行面"（subagent 走 PromptBlocks/SceneScope，teammate 走权限主体/插件装配/项目根绑定——两边差得远，一行都没搬），而是**一轮回合本身的协议**：一轮恰好一条记录、正文分片在跑的过程中扇出、跑挂也带已产出的正文、执行面取不到/不支持本轮要求时显式失败。
> - **落地**：`backend/multiagent/round`（只 `import backend/workunit`）——`RunRound(ctx, Ports, Request{Scene, Member{Role, SystemPrompt}, Task{Input, FreshContext}}) Record`。两侧差异只有两个注入端口：`Ports.Open`（会话从哪来）与 `Ports.Deltas`（分片落点：父进程内直连 `LiveDispatcher.RecordAssistant` / 过边界后由宿主投进分发器）。
> - **Record 的落点刻意不做端口**：两处落点语义本来就不同（subagent = 完成节点记录一格；teammate = running 先写、终态后补的两阶段单元记录 + 作业输出文件）。共用的只有 Record 的形状与不变量。
> - 判据：`go build`/`go vet` 两种标签各 exit=0；`go test ./backend/... ./application/... ./test/ -count=1 -timeout 900s` exit=0；新增 `round` 单测钉"一轮一条 Record"与"分片在两种宿主形态下都到达订阅者"。
> - 依赖账：`contract/architecture_test.go` 的边预算新增三条（`assemble→round`、`node→round`、`round→workunit`），各带理由；未新增任何包外依赖。

### W7 · A1 首次运行闭环

安装 → 配 accounts → 跑通一个真实任务，**30 分钟内**（roadmap 阶段 0 验收标准）。这是三域架构的唯一实测验收。

### W8 · 收口（原 `todo:11`）

`split` 转缺省；删 `SEELEX_TUI_HUB`、`tuiLocalDependencies`、`-topology=mono`。**必须在 W7 之后**（D14）。

### W9 · 修 R-1

`hubclient` 发顶层 `session_ids`，板读 `filter.session_ids` → 驱动侧按会话过滤从未生效、`board.state.frontends[].session_ids` 恒空。改成发 `filter` 块。改前确认没有读侧依赖"不过滤"的现有行为。

> **✅ 已交付 `fc3e3b50`**（2026-11-03）。改前核对结果：生产只有 `boot/tui_hub_events.go`
> 一个 `Observe` 调用点，它不传 `SessionIDs`（TUI 语义是"跟随当前视图会话"，驱动侧没有视图，
> 本来就要收全板帧）→ **生产行为不变**；唯一传 `SessionIDs` 的两条 `test/` 用例都在过滤
> 范围内跑，改后照样绿。判据是新增的 `boot/hubclient_observe_filter_test.go` 两条
> （投影 + 行为），并且做了**回退验证**：把 client.go 退回旧版后该用例变红
> （`frontends[].session_ids=[] want [sess-wanted]`），恢复后转绿。

### W10 · 技术债小项

~~`--idle-exit`（sessiond 空闲自退）~~ → **作废（D27）**：改成「空闲 → 休眠，可被唤醒，不主动退出」；`infra/supervisor/**` 独立包（import 门禁已就位）；`gui` 包 `go vet -tags "gui desktop production"` 的 import cycle（**预存在**，会挡 W1 的门禁）；`ErrCodeSubsessionLimit` 只定义未使用 → 定案（接线或注明预留，**不得删**——13 码固定）。

**进度（2026-11-03）**：
- ✅ **gui import cycle**：`b1c63b44` 把 `gui/subagent_list_wire_test.go` 搬到 `test/`，W1 门禁前置清空。
- ✅ **`ErrCodeSubsessionLimit` 定案 = 预留**（不接线）：判定点今天不存在——板侧还没有
  `host.subsession.spawn` 的发送路径（`test/subsession_process_test.go` 自己登记了这个缺口），
  而这条判定按 §4.1 归板侧（读 `SessionEntry.SubsessionCount`）。已在
  `contract/hub/errors.go` 的常量上写明"预留 + 唯一接线点 + 不得删除"。
- ⏳ `infra/supervisor/**` 独立包：**尚未创建**（`import 门禁`那条用例目前走的是
  "目录不存在 → 记一行日志"的分支，等于空转）。这条要在 W3 收窄 `server/`、W8 收 口时一起做，
  否则先建包没有调用方，是装饰。
- ⏳ **空闲休眠（D27）**：未做。口径从用户 2.4 定案——sessiond **不主动退出**，空闲只降到休眠态（可唤醒）；关机只能由 hub / 他人指令发起。判据必须含两条：①空闲到阈值后连接不消失、可被唤醒；②**没有**任何 sessiond 自退路径（反向判据：跑一次空闲超时，进程仍在）。

### W11 · 上级 dot / A2A（**暂缓**）

`docs/2026-10-28-service-split-performance-dot`（`architecture.md` / `dot-interface.md` / `development-plan.md` 到 S05）。roadmap 把它放在**阶段 2（2027 H1）**。**不提前造协议**——先有 W1–W4 的契约统一，dot 才有东西可接。

### W12 · 产品化其余

release 二进制 + 一键启动；快速开始文档；错误码/诊断可读化；**账号池费用可视化（D26 已定方向）**：模型/账号添加时支持装配端口（endpoint），"请求端口"动作返回剩余额度——链路 = 模型 → 端口 → 额度，不动协议形状（roadmap §4 未勾选项）。

---

## 4. 执行顺序与依赖

```
W5 ──► W1 ──► W2 ──► W3 ──► W4 ──► W6 ──► W7 ──► W8
 │                                            ▲
 └─ W9 / W10 可任意穿插（W10 的 gui import cycle 是 W1 的门禁前置）
                          W11 / W12 在 W8 之后
```

### 4.1 剩余全量的波次（2026-11-03 定，用户要求"一次做完"）

| 波 | 内容 | 并发面 |
|---|---|---|
| **1（进行中）** | R1 读面过隧道（`host.invoke`）∥ R2 端口 17 格 `ctx`（D23）→ 独立复核 | 板读面 / 端口形状，互不重叠 |
| **2** | R3-a 第一批方法面（session / turn / board）∥ R4 `DriverPorts` 扩容 + 分级接线 + `TUIHubPorts` 合并（D17） | 板 handler / driver 折端口 |
| **3** | R3-b 第二批（policy / workspace / conversation）∥ R5 `server/` 收窄与 unit 按需立包 ∥ R7 休眠（D27）+ `infra/supervisor` | 板 handler / 包结构 |
| **4** | R3-c 第三批（account / local / subagent / goal·media·ssh）∥ R8 产品化（release + 一键启动 + 快速开始 + 诊断可读化）+ D26 费用可视化 | 板 handler / 产品面 |
| **5** | W7 代跑闭环（D24）→ W8 收口（split 转缺省，删 `SEELEX_TUI_HUB` / `tuiLocalDependencies` / `-topology=mono`） | 串行，D14 的屏障 |

**R3 的搬运纪律（D25）**：每一批先读 `board-migration-plan.md` 对应 unit 段落，照 §8 lift & shift 抄成熟形状；**新增方法必须先在 §2 记账并说明为什么现有端口表达不了**。批与批之间必须过独立复核（不自己给自己发合格证）。

### 4.2 里程碑与工作项明细（2026-11-03 编排；共 19 项 + 收口）

> 系统侧的里程碑屏障是硬的：M1 未绿时禁止把 M2–M5 写进看板。所以本表是**记账用的权威清单**，每一格在屏障打开的同一回合物化成工作项并派活。

| 里程碑 | 工作项 | 执行 | 依赖 |
|---|---|---|---|
| **M1 落地**（进行中） | `wi-reads-tunnel` 读面过隧道 | impl-reads | — |
| | `wi-port-ctx` 17 格补 `ctx`（D23） | impl-port | — |
| | `wi-review` 独立复核 | verifier | 前两项 |
| **M1b 独立支线**（并行） | `wi-idle-suspend` 空闲休眠 + 无 self-exit 判据（D27） | impl-ops | — |
| **M2 板侧第一批** | `wi-m2-session-turn` session/turn 三处一致（D25） | impl-reads | M1 |
| | `wi-m2-board-face` board 三格读面（`tool_record.board`/`SessionLive`/`SessionPage`） | impl-port | M1 |
| | `wi-m2-driverports` `DriverPorts` 7→28+ 分级 + `TUIHubPorts` 合并（D17） | impl-port | 上一项 |
| | `wi-m2-review` 复核 | verifier | 前三项 |
| **M3 第二批 + 包结构** | `wi-m3-policy-workspace` policy/workspace 面 | impl-reads | M1b、M2 |
| | `wi-m3-conversation` conversation 面（编辑/分叉） | impl-reads | 上一项 |
| | `wi-m3-server-narrow` `server/` 收窄 + unit 按需立包 | impl-reads | 上一项 |
| | `wi-m3-infra-supervisor` `infra/supervisor/**` 独立包 + 接真调用方 | impl-ops | M2 |
| | `wi-m3-review` 复核 | verifier | 上述各项 |
| **M4 第三批 + 产品面** | `wi-m4-rest-faces` account/local/subagent/goal·media·ssh 面 | impl-reads | M3 |
| | `wi-m4-product` release 二进制 + 一键启动 + 快速开始 + 诊断可读化 | impl-ops | M3 |
| | `wi-m4-quota-ui` 装配端口 + 请求额度（D26） | impl-frontend | M3 |
| | `wi-m4-review` 复核 | verifier | 前三项 |
| **M5 代跑与收口** | `wi-m5-w7-run` W7 代跑闭环（D24） | impl-ops（leader 监督） | M4 |
| | `wi-m5-w8-close` split 转缺省、删 `SEELEX_TUI_HUB`/`tuiLocalDependencies`/`-topology=mono` | impl-ops | 上一项（D14） |
| | `wi-m5-final` 空载全量复跑 + 文档终账 | verifier | 上一项 |
| | `team_close` | leader | 全部 |

**成员编制**：`impl-reads`（板 handler 链，串行跑 M2→M3→M4 的热区）、`impl-port`（driver 折端口 / 端口形状）、`impl-ops`（生命周期 / 包结构 / 产品化）、`impl-frontend`（M4 入列，只做 D26）、`verifier`（每波一道独立复核，不自己给自己发合格证）。

**为什么 W5 在最前**：它是纯注释 + 一个默认值定案，最便宜的改动，但决定了后面所有人对 "teammate 走进程、subagent 走协程" 这条语义的读法。

---

## 5. 代码审美遵守条款（本仓库的审美 = 机器可判定 + 人读）

### 5.1 机器可判定的部分（改完必须全绿）

`application/` 下的 6 个边界门禁：`forwarding_boundary_test.go`（AST 查单行转发）、`owner_import_boundaries_test.go`（import 白名单）、`architecture_budget_test.go`（`service_methods.txt` + `Components` 字段预算）、`package_boundaries_test.go`、`board_facade_boundary_test.go`、`owner_extraction_paths_test.go`；以及 `test/driver_imports_test.go`（`boot/residency.go`、`boot/driver_ports.go`、`infra/supervisor/**` 不得 import `application/*`、`backend/*`、`store/*`）。

### 5.2 五条人读规则（门禁抓不到，每次交付前自查）

1. **可删性**：这段代码有没有"必须存在"的理由？审美首先是减法。
2. **边界唯一性**：一个概念只有**一处**声明、一处判据、一处实现（现状三套端口并存是反例，W1 在修）。
3. **注释与事实同源**：注释说 A、判据做 B 是最贵的缺陷——它不报错，只持续误导（W5 在修，`host.query` 误判就是它的产物）。
4. **抽象被真实用例驱动**：第二个真实用例出现才抽象；为假设中的未来设计接口是挖坑（W11 不提前造协议就是这条）。
5. **名字敢说"别拿它做判断"**：`Kind` 注释是范例——但**必须准确**，写错了比不写更危险。

### 5.3 交付纪律

- 每阶段**一次中文 commit**，`feat(...)` / `fix(...)` / `docs(...)`；改名、重构、行为变更**分开提交**；
- 每条判据**贴命令原文与退出码**；不许无原文写"判据通过"；不许用"已知 flaky"掩盖红；
- `diff` 最小化：不动与本次目标无关的行。

---

## 6. 每项工作的 DoD

1. 契约改动同批更新 `hub_test.go` 计数 / `read_test.go` 拒绝样本 / `version.go` 版本史；
2. unit 自有单测**只 import 本领域**（plan §0.2 判据 3）；
3. 跨 unit 的判据写成**板级场景用例**，不下沉到 unit 测试；
4. 前端端口接上 `DriverPorts`，装配处标注该端口的**关键/边缘级别**；
5. 门禁全绿 + 命令原文与退出码入库。

---

## 7. 不可违反的约束

| # | 约束 |
|---|---|
| C1 | 用户未提交的 **6 个文件一个字节不许动、不许进提交**：`gui/frontend/dist/assets/seelex-logo.png`、`gui/frontend/dist/brand-and-topbar.test.mjs`、`gui/frontend/dist/styles.css`、`gui/icons/seelex.ico`、`rsrc_windows_amd64.syso`、`scripts/make-icon.sh` |
| C2 | `dist/` 产物不入库；`gui/frontend/dist` 的"退出 Seelex"可见按钮**只出补丁片段**，不落盘改用户工作区 |
| C3 | 错误码严格 **13 个**（`contract/hub/errors.go` 不得增删）；方法名只增不删；新增方法同一次升 `ProtoVersion` |
| C4 | 依赖方向：`boot/residency.go`、`boot/driver_ports.go`、`infra/supervisor/**`、`driver/**` 不得 import `application/*`、`backend/*`、`store/*` |
| C5 | **前端二进制里没有引擎**：`gui/`、`tui/` 不得 import `application/*`、`backend/*`、`store/*`（`test/tui_imports_test.go`） |
| C6 | **hub 是网关不是引擎**：只做「查归属 → 转发 → 翻译」，可读持久投影，不持运行时状态、不做补全/排队/档位 |
| C7 | 归属解析只有一个入口：`application/hub/server/hostlink.go` 的 `sendHostFrame` |
| C8 | 收尾只许一处实现（`QuitFromTray`）；不在 `OnBeforeClose` / `trayMenu.Quit` 之外新开退出口 |
| C9 | 凭据（账号密钥、SSH 口令/私钥）**永不出主机**、不进协议正文 |
| C10 | 关键模块失败不许"继续跑"；边缘模块失败不许"什么都不说"（D7） |

### 7.1 已失效的旧约束（记下以免后人误用）

- ❌ **"不许实现 `docs/2026-11-02-tui-hub-driver/README.md` §5 的 4 个端口方法"** —— 该约束属 P0–P3 那一轮（当时不得扩大协议面）。**现已失效**：W4 的 v8 正是要补 `queue.*` / `tool_record.board` / `policy.write`（覆盖 TUI 的 `Effort`）/ `completion`。
- ❌ **"把 subagent / teammate 都改成独立进程"（HANDOFF §1）** —— 被 D9/D11 撤销：subagent 保持协程。
- ❌ **`host.query` / `host.query_result`** —— HANDOFF §10 已推翻，代码里不存在，不得实现（D12）。

---

## 8. 环境事实（决定命令怎么写）

| 事实 | 影响 |
|---|---|
| Shell 是 **Windows PowerShell 5.x** | 没有 `ls -la` / `head` / `tail` / `grep` / `which`；用 `Get-ChildItem` / `Get-Content` / `Select-String` / `Test-Path` |
| PATH 上的 `bash` 是 **WSL 桩**（未装发行版） | `scripts/*.sh` 必须用 `G:\Tools\Git\Git\bin\bash.exe`（`.githooks/post-commit` 用的也是它） |
| 控制台打印中文**乱码** | **中文文档/注释必须用 read 工具读**，不许看控制台打印后臆断（`host.query` 误判的根因） |
| `GOWORK=off` | 构建/测试都要带 |
| 进程级用例需 `SEELEX_PROCESS_TEST=1` | `go test ./test/ -run 'Residency|BoardShutdown'` |
| 满载时可能有偶发 | 定案要**空载复跑全量**（HANDOFF §7.4 已登记 3 条） |
