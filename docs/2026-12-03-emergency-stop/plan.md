# 急停（Emergency Stop）设计

创建：2026-12-03
状态：设计门禁（第一批已落地；本文是实现与验收的唯一事实源）
关联：`docs/arch/goal-auto-continue.md` §1.5（四个中断入口）、§2.8.3（push 通道）、
`docs/2026-12-03-document-io/plan.md`（异步解析任务必须可取消）

> **实施状态（2026-12-03，第一批）**
> - **goal ⏸ 保持原设定（用户裁决）**：仍是 pull 通道——只写暂停位，不打断正在跑的
>   回合，也不停子会话。急停只属于输入框的红色停止键。
> - **暂停只能由 goal 的“继续/恢复”清除（用户裁决）**：新回合只清 `StoppedByUser`，
>   **不清** `Paused/PausedAt/PausedGoalID`（`kernel/task.ClearStopIntentFor`）。
>   用户发一条消息只跑这一句，不等于恢复自动续跑。
> - **composer 红色停止键 = 急停**：
>   ① `gui.Bridge.CancelChat` 先写 goal 暂停位（有 active goal 时；无 goal 的报错忽略），
>   ② 再走 `turn.off` → `host.interrupt`，
>   ③ `host.interrupt` **先 `subsessions.KillAll` 杀掉委派子进程，再 cancel 主回合**
>   （主回合常卡在子进程 Wait 上，只 cancel 主 ctx 会留下“按了还在跑”），
>   ④ 前端按下即显示“正在急停…”，回合结束自动复位。
>   单测：`gui/bridge_emergency_stop_test.go`、`boot/sessiondapp` 的
>   `TestHostInterruptKillsSubsessions`、前端 `chat-view-input-lock.test.mjs`。
> - **前端文案**：goal 横条仍叫“暂停”（title 写明“发消息不会恢复”）；composer 停止键
>   title 改为“停止当前回合、暂停续跑并停掉在飞的子会话”。
> - **已核实链路**：split 形态的 `goal.pause`/`goal.continue` RPC **已经存在**
>   （`contract/hub/methods.go:70`、`application/hub/server/goal_rpc.go`、
>   `driver/hubclient/goals.go`），`rest_faces.go` 的“mono 专有，待 W4”注释已过期。
> - 尚未实现：`turn.stopping` 受理事件、宽限期强制收尾与 fence、`StopReceipt`/
>   `session.stop` 契约、后台作业幸存者清单、文档异步解析任务的取消面（M2–M4）。
>   其中“进程内 role/teammate 回合”的取消注册表仍未接线（push 通道 §2.8.8 的独立工作项）。


## 0. 工程纪律

1. **先红后绿**：第 3 章每条缺陷都有会失败的用例；先写用例复现“按了停不下来”。
2. **单一判据**：急停的组成（停续跑 → 停子会话 → 停主回合 → 停会话任务 → 报告幸存者）
   只在 `application` 的一个用例 `EmergencyStop` 里编排；不得在 GUI、hub、宿主各写一套。
3. **契约先行**：急停的回执形状（停了什么、什么还在跑、为什么）先定 DTO，再接线。
4. **不撒谎**：回执只说“已受理/已取消”，终态仍以 `turn.interrupted` 为准；
   超时强制收尾时必须带 fence，防止迟到的成功结果把“已中断”覆盖成“完成”。
5. **不误伤**：后台作业默认只**列出**不杀；只杀“本轮创建的”前台进程树与会话任务。
   要连后台作业一起杀，必须显式 `include_jobs=true`。
6. **备份/commit**：不删用户数据；不自动 commit/push。

## 1. 灵感 + 模型

### 1.1 外部灵感

- **VS Code / GitHub Actions 的“Cancel run”**：取消是**幂等**的，回执说“取消已请求”，
  终态事件另发；界面立刻显示“cancelling”，而不是等进程真的退出。
- **Kafka consumer close / Flink cancel**：先置“停止接收”，再 drain 还在飞的任务，
  超时后强制终止并 fencing 旧结果。
- **Kubernetes TerminationGracePeriodSeconds**：先 SIGTERM，超时 SIGKILL；
  急停必须有“宽限 + 强制”两段，而不是一个 cooperative cancel。
- **本仓库既有事实**：`host.interrupt` 已经能 cancel 主回合 ctx；push 通道
  `PauseAndInterrupt` 已能瞬时停子会话；缺的是**把它们组合成一个动作**，并让界面看见进展。

### 1.2 目标领域模型（愿景描述）

**急停是一次会话级用例，不是一个按钮回调。** 它按固定顺序执行五步：

1. **停续跑（先）**：写 goal 层二 `paused` 位并打点 `StoppedByUser`。
   必须最先做——否则主回合一结束，续跑 gate 会在轮边界立刻再起一轮，用户看到“停了又跑”。
2. **停子会话**：对当前会话派生的 teammate / subagent 发 paused 并 cancel 在飞回合
   （复用 `InterruptChildSessions`）。
3. **停主回合**：`turn.off` → `host.interrupt` → cancel 主回合 ctx。
4. **停会话任务**：取消本会话登记的异步任务（文档解析、异步作业观察、定时任务在飞执行）；
   后台命令作业默认不杀，只进回执的 `survivors`。
5. **报告**：回执带 `stopped[] / survivors[] / forced`；宿主先发 `turn.stopping`（受理），
   宽限期（默认 2 s）内等到 `turn.interrupted`；等不到则强制收尾并 fence 迟到结果。

**“急停”与“暂停续跑”是两个动作，不是同一个 bool**：
- 暂停续跑 = 只写位，不动在飞回合（goal 横条的 ⏸，**保持原设定**）；
- 急停 = 五步全做（输入框红色停止键的语义；2026-12-03 用户裁决：两者不合并）。

### 1.3 需要达到的效果（可验收）

1. 点急停后 **≤300 ms** 界面进入“正在急停…”，不再显示普通“执行中”。
2. 主回合在 **≤2 s**（可配）内收到 `turn.interrupted`；超过宽限期强制收尾，
   且迟到的成功结果**不能**把终态改成 `completed`。
3. 子会话（teammate/subagent）在急停后 **不再产生新事件**；已在飞的被 cancel。
4. 急停后 **不会自动再起一轮**（续跑位已写、`StoppedByUser` 已打点）。
5. 回执诚实列出仍在跑的幸存者（后台作业），并给出继续处置入口（`bg_manage`）。
6. 单测覆盖五步顺序、fence、幂等、幸存者清单；不依赖真实 GUI。

### 1.4 伪代码

```text
func (a *StopApplication) EmergencyStop(ctx, sessionID, opts{includeJobs bool}) (Receipt, error):
    if a.stopping[sessionID]:                    // 幂等
        return a.lastReceipt[sessionID], nil
    a.stopping[sessionID] = true
    defer clearStopping()

    // 1. 先停续跑（顺序不可换）
    a.continuation.PauseAndMarkStoppedByUser(sessionID)

    // 2. 停子会话（瞬时）
    interruptedChildren := a.continuation.InterruptInFlight(sessionID)

    // 3. 停主回合
    accepted := a.turn.CancelChat(ctx, sessionID)

    // 4. 停会话任务（文档解析等）
    cancelledTasks := a.tasks.CancelSessionTasks(sessionID)

    // 5. 后台作业：默认只列
    survivors := a.jobs.SessionJobs(sessionID)
    if opts.includeJobs:
        killed := a.jobs.KillSessionJobs(sessionID)

    receipt := Receipt{Accepted: accepted, Children: interruptedChildren,
                       Tasks: cancelledTasks, Survivors: survivors, Forced: false}
    a.publish(turn.stopping, receipt)            // 立刻给界面
    go a.awaitOrForce(sessionID, deadline)       // 等 turn.interrupted，超时强制
    return receipt, nil
```

宿主侧：

```text
on host.interrupt(turnID):
    cancel(turnCtx)                              // 已有
    publish(turn.stopping, turnID)               // 新增：受理即回
    startTimer(grace):
        if !terminalPublished(turnID):
            publish(turn.interrupted, forced=true)
            fence[turnID] = true                 // 迟到的 completed/failed 丢弃
```

### 1.5 设计模式

| 模式 | 解决什么 | 落点 |
|---|---|---|
| Command / Use case | 五步组合只有一个入口 | `application/lifecycle` 的 `EmergencyStop` |
| Saga（补偿顺序） | 先停续跑再停回合，避免“停了又起” | 应用层顺序 + 回执 |
| Idempotency key | 连点急停不重复杀 | `stopping[sessionID]` |
| Fencing token | 强制收尾后丢弃迟到结果 | 宿主 `fence[turnID]` |
| Observer | 界面看见 stopping/interrupted | `turn.stopping` 事件 |

### 1.6 需要改动的文件

新增：
- `application/lifecycle/emergency_stop.go`（用例与回执）、`emergency_stop_test.go`；
- `contract/dto/stop.go`（`StopReceipt`）；
- `contract/hub/stop.go`（`session.stop` 参数/结果）或扩 `turn.off` 的模式。

修改：
- `application/execution/continuation.go`：新增 `PauseAndMarkStoppedByUser`（复用 `Pause` + 审计），
  把 `PauseAndInterrupt` 的 `InterruptInFlight` 暴露给用例；
- `application/assembly/async_completion.go` 或 `service_assembler_*`：装配急停用例；
- `boot/sessiondapp/sessiond_host.go`：`host.interrupt` 加 `turn.stopping` 与强制 fence；
- `application/hub/server/hostlink.go`：`turn.off` 的 `mode=interrupt` 映射急停（或新 RPC）；
- `gui/bridge.go`、`gui/frontend/dist/app.js`、`chat-view.js`、`goal-board-view.js`：
  按钮语义与“正在急停”状态；
- `tui/` 若有停止键，同语义接线（不做第二套判据）。

## 2. 调研依据与架构

### 2.1 现状条款（仓库内可点开）

- goal 暂停是 **pull 通道**：`application/assembly/async_completion.go:48-66` 注释写死
  “只写暂停位，不打断正在跑的回合”；`application/execution/continuation.go:212` 同义。
- push 通道 `PauseAndInterrupt` 只停**子会话**：`application/execution/continuation.go:237-260`；
  主会话这一轮不在射程内（`continuation_push_test.go` 首段写死）。
- 用户停止：`gui/frontend/dist/app.js:6625-6641` → `Bridge.CancelChat`（`gui/bridge.go:721`）
  → `gui/driver_deps.go:1448` `Turns.StopTurn` → `turn.off` → `host.interrupt`
  （`application/hub/server/hostlink.go:252`）→ `SessiondHost.interrupt` cancel ctx
  （`boot/sessiondapp/sessiond_host.go:937-957`）。
- 宿主只在 `runTurn` 返回后发布终态：`sessiond_host.go:694-710`。
- Seele ReAct 循环不在每步检查 `ctx`：`vendor/github.com/RedHuang-0622/Seele/session/loop.go:271`
  起的主循环只靠 LLM HTTP 与工具各自观察 ctx；工具之间没有 cancel checkpoint。
- 停止按钮只在 `chat.running` 时出现：`gui/frontend/dist/chat-view.js:99`；
  `activation_pending` / 恢复中不显示。
- goal 横条暂停按钮标题自述“只写暂停位，不打断正在跑的回合”：
  `gui/frontend/dist/goal-board-view.js:149`。

### 2.2 架构图

```mermaid
flowchart LR
    UI["GUI 急停按钮 / TUI 停止键"] --> BR["Bridge"]
    BR --> APP["application/lifecycle<br/>EmergencyStop（唯一编排）"]
    APP --> C1["continuation.Pause<br/>+ StoppedByUser"]
    APP --> C2["continuation.InterruptInFlight<br/>子会话"]
    APP --> C3["TurnControl.CancelChat<br/>主回合"]
    APP --> C4["TaskRegistry.CancelSessionTasks<br/>文档解析等"]
    APP --> C5["Jobs.SessionJobs<br/>幸存者清单"]
    C3 --> HUB["hub turn.off"]
    HUB --> HOST["sessiond host.interrupt"]
    HOST --> FENCE["turn.stopping / 强制 fence"]
    FENCE --> EVT["turn.interrupted（唯一终态）"]
```

### 2.3 时序图（急停一次）

```mermaid
sequenceDiagram
    autonumber
    participant U as 用户
    participant G as GUI
    participant A as EmergencyStop
    participant C as Continuation
    participant T as TurnControl
    participant H as sessiond
    participant E as Engine loop

    U->>G: 点急停
    G->>A: session.stop
    A->>C: Pause + StoppedByUser（先）
    A->>C: InterruptInFlight（子会话）
    A->>T: CancelChat
    T->>H: turn.off → host.interrupt
    H->>E: cancel(ctx)
    H-->>G: turn.stopping（受理，≤300ms）
    E-->>H: RunTurn 返回 context.Canceled
    H-->>G: turn.interrupted
    A-->>G: StopReceipt{survivors}
    Note over H,G: 若宽限期内未返回：<br/>强制 turn.interrupted(forced) + fence 迟到结果
```

## 3. 现状与缺陷

| # | 现象 | 根因（文件:行） | 红测（新增） |
|---|---|---|---|
| E1 | 点“暂停”后当前回合继续跑 | goal 暂停只写位：`application/assembly/async_completion.go:48-66`；按钮自述 `goal-board-view.js:149` | `TestGoalPauseDoesNotInterruptRunningTurn`（先红=当前语义）→ 改造后 `TestEmergencyStopInterruptsMainTurn` |
| E2 | 点了停止，界面仍显示“执行中”很久 | 终态只在 RunTurn 返回后发：`sessiond_host.go:694-710` | `TestTurnStoppingPublishedBeforeTerminal` |
| E3 | 工具卡住时停不下来 | 循环工具间无 ctx checkpoint：`vendor/.../session/loop.go:271`；工具可能忽略 ctx | `TestDispatchRefusesAfterCancel` + `TestEmergencyStopForcesAfterGrace` |
| E4 | 停了主回合，子代理还在跑 | 主停止不调 `PauseAndInterrupt`；push 通道未接入用户停止 | `TestEmergencyStopInterruptsChildSessions` |
| E5 | 急停后“停了又跑” | 续跑位未先写 / 中断被计成 retry 后自动重试 | `TestEmergencyStopPausesContinuationBeforeCancel` |
| E6 | 后台作业状态不明 | 回执无幸存者清单 | `TestEmergencyStopReceiptListsSurvivors` |
| E7 | 连点急停重复杀 | 无幂等账 | `TestEmergencyStopIsIdempotent` |
| E8 | 迟到的成功把“已中断”改回完成 | 无 fence | `TestLateCompletedFencedAfterForcedInterrupt` |
| E9 | 某些阶段没有停止入口 | 按钮只在 `chat.running` 显示：`chat-view.js:99` | 前端 `stopVisibleWhileActivating` |

## 4. 里程碑与测试

### M0 契约与用例骨架（先红）

- `contract/dto/stop.go`：`StopReceipt`（accepted / children / tasks / survivors / forced / reason）。
- `application/lifecycle/emergency_stop.go` 用例 + fake ports；
- 红测：E4、E5、E6、E7。

验收门：`go test ./application/lifecycle/... -count=1 -run Emergency` 红→绿。

### M1 应用层五步组合

- 接 `Pause` + `StoppedByUser`、`InterruptInFlight`、`CancelChat`、`CancelSessionTasks`、`SessionJobs`；
- 顺序固定，幂等；回执如实。
- 红测：E1、E4、E5、E6、E7。

验收门：`go test ./application/... -run 'Emergency|Continuation'` 全绿。

### M2 宿主响应性与 fence

- `host.interrupt` 立即发 `turn.stopping`；宽限期后强制 `turn.interrupted(forced)`；
- `fence[turnID]` 丢弃迟到终态；
- 工具派发前 ctx gate（`Runtime` 的 dispatch 包装，检查 `ctx.Err()` 即拒）。
- 红测：E2、E3、E8。

验收门：`go test ./boot/sessiondapp/... -run 'Interrupt|Stopping|Fence'` 全绿。

### M3 GUI/TUI 语义

- 输入框停止键 = 急停（调用 `session.stop`），显示“正在急停…”直到 `turn.interrupted`；
- goal 横条 ⏸ = 急停（保留“只停续跑”作为显式次级动作/长按），标题不再说“不会打断”；
- 恢复中/激活中也显示停止入口（E9）。
- 红测：前端 `stopButtonShowsStopping`、`goalPauseCallsEmergencyStop`。

### M4 后台作业策略

- `include_jobs` 显式开关；默认只列幸存者；
- 被杀作业逐个落 `job.killed`，回执与工作台一致。

### 测试矩阵

| 层 | 用例 |
|---|---|
| 用例 | 五步顺序、幂等、回执、续跑位先写 |
| 宿主 | stopping 先发、宽限强制、fence、无重复终态 |
| 工具 | cancel 后 dispatch 拒绝、进程树被杀 |
| 前端 | 按钮可见性、stopping 态、goal ⏸ 语义 |
| 真机 | 长 bash + 子代理 + goal 续跑场景手工冒烟 |

## 5. 验证与保障

- 结构门禁：急停五步只能出现在 `application/lifecycle/emergency_stop.go`
  （源码扫描禁止第二处同时调用 `Pause` 与 `CancelChat`）。
- 性能：受理回执 ≤300 ms（不含宿主实际停止）；宽限期默认 2 s，可配。
- 锁/并发：幂等账按 sessionID 分片；`CancelSessionTasks` 与任务登记同一把锁，
  任务必须实现 `ctx` 检查，取消后不得再发布 ready。
- 数据竞争：`go test -race ./application/lifecycle/... ./boot/sessiondapp/...`（Linux CI）。
- 上游接入口：GUI 停止键与 goal ⏸ 都调用同一 RPC；各有一条用例。
- 反孤立：`StopReceipt` 必须被前端消费；`turn.stopping` 必须有渲染态。

## 6. 红测复跑

| 缺陷 | 红测 | 期望 | 归属 |
|---|---|---|---|
| E1 | `TestGoalPauseDoesNotInterruptRunningTurn` → `TestEmergencyStopInterruptsMainTurn` | 旧语义被替换为急停 | lifecycle/continuation |
| E2 | `TestTurnStoppingPublishedBeforeTerminal` | 先 stopping 后 interrupted | sessiond |
| E3 | `TestDispatchRefusesAfterCancel` | cancel 后不再执行新工具 | assemble/registry |
| E4 | `TestEmergencyStopInterruptsChildSessions` | 子会话全部 cancel | lifecycle |
| E5 | `TestEmergencyStopPausesContinuationBeforeCancel` | 位先于 cancel 写入 | lifecycle |
| E6 | `TestEmergencyStopReceiptListsSurvivors` | 幸存者逐条列出 | lifecycle |
| E7 | `TestEmergencyStopIsIdempotent` | 第二次返回同一回执 | lifecycle |
| E8 | `TestLateCompletedFencedAfterForcedInterrupt` | 迟到 completed 被丢弃 | sessiond |
| E9 | `stopVisibleWhileActivating` | 激活中也有停止入口 | 前端 |

复跑命令：

```text
go test ./application/lifecycle/... -run Emergency -count=1 -v
go test ./boot/sessiondapp/... -run 'Interrupt|Stopping|Fence' -count=1 -v
go test ./application/execution/... -run Continuation -count=1 -v
node --test gui/frontend/dist/chat-view.test.mjs gui/frontend/dist/goal-board-view.test.mjs
```

判定标准：行为变正确，不是放宽断言；“停了又跑”“迟到的完成”必须仍有用例钉住。
