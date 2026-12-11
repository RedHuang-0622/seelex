# 队列两段生命周期 + 子代理可观测性如实反馈（2026-12-11）

> 状态：设计稿（未实施）。口径来源：用户 2026-12-11 issue 与两轮裁决。
> 前置设计：[`docs/2026-12-10-subagent-lifecycle-and-queue-split/plan.md`](../2026-12-10-subagent-lifecycle-and-queue-split/plan.md) §2（queue_draft / pending 拆分，本方案是它的落地口径）。
> 本方案**不包含**前端子代理页（工作台副页面 / 抽屉 pull-push）重构；只保证其所需端口被整理成清单。

## 0 工程纪律

- **契约先行**：本方案触碰 `contract/dto`、`contract/protocol`、`contract/hub`、`backend/workunit/ports.go` 与前端 wire，先改契约与红测，再改实现。
- **先红后绿**：第 3 章每条缺陷必须先有会失败的用例（Go 用例或 `node --test` 用例），确认红，再实现。
- **单一实现**：活性判据只允许一份（新增 `backend/multiagent/subagent/liveness.go`）；队列计数只允许后端写；前端不得再覆盖 `chat.queued_count`。
- **删除顺序与编译门槛**：`ReorderQueuedInput` / `RecallQueuedInput` 先降级为别名壳（返回 `warnings`），前端停止调用后再删；删之前 `go build ./...` 与 `node --test` 必须绿。
- **备份与危险操作**：本方案不触碰 `.seelex/`、`dist/`、`config/`，不执行 clean/release/rebuild；如需构建验证，走 `go build ./...` 与 `go test`，不动用户数据。
- **commit 边界**：不自动 commit/push；每个里程碑一个可解释主题。
- **迁移与告警义务**：废弃端口必须登记旧面、新面、调用方、删除里程碑与归零验证（第 4 章）。

## 1 灵感 + 模型

### 1.1 外部灵感

- Claude Code / Qoder 的输入队列：提交后进入**可编辑的暂存区**，确认发送才进入执行面。
- 数据库 WAL 的两段提交：未定稿（可改可撤）与已定稿（append-only）分离，append-only 段才能被扫描器安全消费。
- 进程可观测性的三态分层：`live`（可见且在跑）/ `unobserved`（在跑但内容不在本进程）/ `dead`（确认已停）——把"看不到"从"已死"里拆出来。

### 1.2 目标领域模型的愿景

消息队列是**两段**，不是一个状态机套四态：

| 态 | 归属 | 队列 | 可变性 | 谁能改 |
|---|---|---|---|---|
| **edit** | 描述态 | 不在队列（输入区） | 自由编辑 | 用户 |
| **queued** | 编辑队列 | 前端本地事实 | 可排序、可退回 edit、可删除 | 用户（纯本地，不打后端） |
| **pending** | 就绪队列 | 服务端权威 | **append-only** | 只有 commit 入口追加；loop 只读并清空 |
| **running** | 描述态 | 已出队 | 不可变 | loop 清空就绪队列时后插入上下文 |

**edit 与 running 不是队列状态**，它们只是"还没入队"与"已经出队"的描述；真正需要落地的只有 **queued（编辑队列）** 与 **pending（就绪队列）** 两段。

子代理可观测性是**三态**，不是两态：

| 态 | 判据 | 展示 |
|---|---|---|
| `live` | 本进程能拿到会话内容 | 正常展示实时内容 |
| `unobserved` | 记录说在跑、但本进程**没有内容通道**（且无任何"已停"证据） | 如实标注"在跑，内容不在本进程" |
| `interrupted` | 记录说在跑、且**有证据表明它已停**（或冷恢复已确认接管） | 已中断 |

### 1.3 需要达到的效果（可验收）

1. 运行中按 Enter，消息进入**编辑队列**：可拖拽/↑↓ 排序、可退回输入框编辑、可删除，**全程不产生任何后端写**。
2. 点发送，编辑队列**整批**进入就绪队列（服务端权威、保留顺序、幂等）；此后条目只读（append-only），无排序/撤回入口。
3. ReAct loop 每轮只扫描并清空**就绪队列**，清空内容后插入上下文；编辑队列对 loop 完全不可见。
4. `chat.queued_count` 与徽标数字恒等于后端就绪队列条数；前端不再覆盖。
5. 子代理详情页在"本进程看不到内容"时显示 `unobserved`，**不再显示"已中断"**；只有确认已停才显示中断。
6. 树 / 工作表 / 详情三处对 `interrupted` 的折法一致（不再把中断折成失败）。
7. 前端重构（副页面）所需的端口有据可查：一份以 Bridge 方法 + 事件 + Snapshot 字段为主体的端口清单。

### 1.4 伪代码（关键分支）

```text
# 就绪队列入队（唯一入口）
QueueCommit(sessionID, items[]):
    if session 不存在 or 关闭/排空: return error
    for item in items:
        if client_msg_id 已在就绪队列: skip        # 幂等
        else: 追加到就绪队列尾部                    # append-only
    durable 镜像按同一顺序追加
    ProjectQueueLocked()                           # 只投影就绪队列
    PublishChatState()

# loop 轮边界（现状已满足，加门禁钉住）
PromoteLocked():
    pending := 就绪队列
    if empty: finish
    request := Combine(pending)                    # N 条 → 1 条用户行
    清空就绪队列; ProjectQueueLocked()
    起轮 → 内容后插入上下文（running 描述态）

# 子代理活性判据（唯一一份）
SubagentLiveness(nodeID, record) -> live | unobserved | dead:
    if 本进程会话注册表有 nodeID:                return live
    if 记录状态不是 InFlight:                    return dead   # 已是终态
    if 树节点终态 or 任务表终态:                 return dead
    if Spawner.Alive(subID) == false:            return dead
    return unobserved                            # 没有任何"已停"证据

# 详情页 recovery
recovery := SubagentLiveness(...)
    live       -> RecoveryLive
    unobserved -> RecoveryUnobserved
    dead       -> RecoveryInterrupted（仅当记录说在跑）
```

### 1.5 设计模式（每条注明解决什么问题）

- **端口与适配器（Ports & Adapters）**：`SubsessionSpawner` 增加窄方法 `Alive(subID)`，解决"父进程拿不到跨进程存活事实"；实现留在 boot 层，不污染 engine。
- **单一事实源（Single Source of Truth）**：编辑队列只在前端 store、就绪队列只在服务端；解决"两套下标换算错一格就 out of range"。
- **追加写日志（Append-only Log）**：就绪队列只追加，解决"loop 扫描期间条目被改序/撤回导致消费错乱"。
- **策略收敛（Strategy Consolidation）**：活性判据收敛到一份函数，解决三处展示面口径不一致。

### 1.6 需要改动的文件（分层清单）

- **契约面**：`contract/dto/conversation_session.go`（新增 `RecoveryUnobserved`）、`contract/protocol/queue_commit.go`（新增）、`contract/protocol/state.go`（`SubagentDetail` 补 `Role`）、`contract/hub/queue.go`（新增 `queue.commit`）、`backend/workunit/ports.go`（`SubsessionSpawner` 补 `Alive`）。
- **领域面**：`backend/multiagent/subagent/liveness.go`（新增，活性唯一判据）、`application/conversation/queue.go`（commit 用例）、`application/session/state/domain.go`（批量追加）、`store/queue_consume.go` / `store/lifecycle.go`（durable 批量追加）。
- **桥面**：`gui/bridge_session.go`（`QueueCommit`；`ReorderQueuedInput` / `RecallQueuedInput` 降级为别名壳）、`application/hub/server/*`（`queue.commit` 路由）。
- **前端**：新增 `gui/frontend/dist/edit-queue.js`（编辑队列 store + 渲染）；改 `client-state.js`（停止覆盖计数、收窄乐观投影）、`components.js`（两段队列区渲染）、`chat-view.js`（徽标口径）、`app.js`（Enter 进编辑队列、发送键 commit）、`agent-conversation-view.js`（unobserved 标签）、`subagent-graph.js`（停止折 failed）。
- **文档面**：新增 `docs/gui/api/frontend-ports.md`；刷新 `gui/frontend/dist/port-census.html`；修正第 2.3 节列出的漂移文档。

## 2 调研依据与架构

### 2.1 外部条款摘要

- 队列两段拆分依据：`docs/2026-12-10-subagent-lifecycle-and-queue-split/plan.md` §2.2（草稿归前端、已定项归服务端、`client_msg_id` 唯一幂等键、loop 只信服务端 pending）。
- 急停两阶段语义：`application/conversation/queue.go:173-247`（hold / drop），本方案**不改**——显式丢弃不是队列编辑。
- durable 消费凭据协议：`store/queue_consume.go:12-35`（`consumed_by` 为唯一凭据），本方案不改其语义，只补批量追加。
- 前端宪法：`docs/gui/FRONTEND-CONSTITUTION.md` §4.3（抽屉开合走 WAAPI、只动画 opacity/transform、不得动画宽度）——本方案不动效改动，仅记录为后续副页面重构的硬约束。

### 2.2 包级架构图

```mermaid
flowchart TB
    subgraph FE["gui/frontend/dist（无 bundler，dist 即源码）"]
        EDITQ["edit-queue.js<br/>编辑队列 store（queued，本地事实）"]
        CS["client-state.js<br/>Snapshot/Event reducer"]
        COMP["components.js<br/>队列区渲染（两段）"]
        ACV["agent-conversation-view.js<br/>recovery 标签"]
    end

    subgraph BRIDGE["gui/bridge_*.go（Wails 桥面，唯一暴露面）"]
        BQ["QueueCommit（新增）"]
        BRO["ReorderQueuedInput / RecallQueuedInput（降级别名壳）"]
        BVIEW["ConversationView / SubagentSessionDetail"]
    end

    subgraph APP["application"]
        CONV["conversation/queue.go<br/>commit 用例"]
        TURN["conversation/turn_process.go<br/>PromoteLocked（loop 只扫就绪队列）"]
        UNIT["session/state/domain.go<br/>SessionUnit（就绪队列所有者）"]
    end

    subgraph DOMAIN["backend"]
        LIVE["multiagent/subagent/liveness.go（新增）<br/>活性唯一判据"]
        SPAWN["workunit/ports.go SubsessionSpawner<br/>+ Alive(subID)（新增窄方法）"]
    end

    subgraph STORE["store"]
        DUR["queue_consume.go / lifecycle.go<br/>durable 镜像（批量追加）"]
    end

    EDITQ -->|commit 整批| BQ
    BQ --> CONV --> UNIT
    CONV --> DUR
    TURN --> UNIT
    CS --> COMP
    CS --> EDITQ
    BVIEW --> LIVE
    LIVE --> SPAWN
    BRO -.->|deprecated| CONV
```

### 2.3 数据流 / 时序图（跨包边界与判定发生点）

```mermaid
sequenceDiagram
    participant U as 用户
    participant EQ as 编辑队列(前端)
    participant B as Bridge
    participant Q as 就绪队列(SessionUnit)
    participant L as loop(PromoteLocked)
    participant S as store(durable)

    U->>EQ: Enter（运行中）
    Note over EQ: 判定点：本地追加 queued<br/>不产生任何后端写
    U->>EQ: 拖拽 / ↑↓ / 退回编辑 / 删除
    Note over EQ: 纯本地，顺序与正文自由变
    U->>B: 点发送 → QueueCommit(items[])
    B->>Q: 整批追加（append-only，client_msg_id 幂等）
    Q->>S: durable 批量追加（同序）
    Q-->>B: 回执 + chat.changed(权威投影)
    Note over Q: 判定点：queued_count 只由后端写
    L->>Q: 轮边界扫描（只扫就绪队列）
    L->>Q: Combine + 清空 + 起轮
    Note over L: 判定点：清空内容后插入上下文 = running
```

```mermaid
sequenceDiagram
    participant GUI as 详情页(前端)
    participant B as Bridge.ConversationView
    participant R as assemble.Runtime
    participant REG as subagentSessions(本进程注册表)
    participant LV as liveness.go(新增)
    participant SP as SubsessionSpawner.Alive

    GUI->>B: 每 1.5s 轮询
    B->>R: subagentConversationRecords(ref)
    R->>REG: Conversation(nodeID)
    alt 本进程有会话
        REG-->>R: ok → recovery=live
    else 本进程没有
        R->>LV: SubagentLiveness(nodeID, record)
        LV->>SP: Alive(subID)
        SP-->>LV: true / false
        LV-->>R: unobserved / dead
        R-->>GUI: recovery=unobserved（不再误报 interrupted）
    end
```

## 3 现状与缺陷

### 3.1 现状结构

- 队列只有**一条**（`application/session/state/domain.go:327-435` 的 `Enqueue` / `PendingRequests` / `RecallRequest` / `ReorderRequests`），既当"可编辑暂存"又当"loop 待发项"。
- 前端把**权威队列**与**乐观提交**拼成一份（`gui/frontend/dist/client-state.js:1008-1150`），并回写 `chat.input_queue_items` / `chat.queued_count`。
- 队列区渲染按"权威段下标 / 乐观段无下标"两套形态（`gui/frontend/dist/components.js:261-363`）。
- 子代理详情 `recovery` 由 `backend/engine/assemble/runtime_agent_conversation.go:154-174` 推断，`live` 只看本进程注册表。

### 3.2 缺陷表（每条必须能被红测证明）

| # | 现象 | 根因（文件:行） | 能证明它的红测 |
|---|---|---|---|
| D1 | 后端没有"编辑队列 / 就绪队列"两段，pending 队列可被换序与撤回 | `application/conversation/queue.go:80-129`、`application/session/state/domain.go:406-435` | `application/conversation/queue_append_only_test.go`（断言就绪队列无 remove/reorder 生产者） |
| D2 | 前端覆盖后端计数，徽标数字不是后端事实 | `gui/frontend/dist/client-state.js:1146-1148` | `gui/frontend/dist/client-state.test.mjs`（权威 queued_count 不得被本地长度改写） |
| D3 | "排队中"只挂在乐观行，权威行无状态标识，两行语义不同源 | `gui/frontend/dist/components.js:326-363` | `gui/frontend/dist/queue-edit.test.mjs`（权威就绪行必须只读、无排序/撤回入口） |
| D4 | 运行中 Enter 直接进后端队列，没有可编辑暂存段 | `gui/frontend/dist/app.js:7636-7712`、`chat-view.js:144-157` | `gui/frontend/dist/edit-queue.test.mjs`（Enter 不触发任何 invoke） |
| D5 | 提交是单条端口，无法整批保序提交 | `gui/bridge_session.go:119-130`、`contract/hub/queue.go`（仅 reorder / recall） | `application/conversation/queue_commit_test.go`（整批顺序 + 幂等） |
| D6 | "已中断"实为"本进程看不到" | `backend/engine/assemble/runtime_agent_conversation.go:159-173`（live=本进程注册表） | `backend/engine/assemble/runtime_agent_conversation_test.go`（跨进程在跑节点 recovery ≠ interrupted） |
| D7 | 跨进程路径从不注册会话，父进程无内容通道 | `backend/engine/assemble/runtime_subagent_dispatch.go:107-115`、`runtime_subagent.go:200-230` | `backend/multiagent/subagent/liveness_test.go`（Alive 端口缺省时必须回落 unobserved 而非 dead） |
| D8 | 树 / 工作表把 interrupted 折成 failed，三处口径不一 | `gui/frontend/dist/subagent-graph.js:114-124`、`application/execution/subagentview/coordinator.go` `nodeStatusFromSubagentStatus` | `gui/frontend/dist/subagent-graph.test.mjs` + `application/execution/subagentview` 用例 |
| D9 | `SubagentDetail` 无 role，副页面按 node 打开时缺权威 role | `contract/protocol/state.go:677-710` | `application/assembly/subagent_detail_test.go`（详情必须带 role） |
| D10 | 端口验收页过期、GUI 文档漂移 | `gui/frontend/dist/port-census.html`（`scripts/port_census.py --check` 退出码 1）、`docs/gui/schemas/snapshot.schema.json`、`docs/gui/modules/application-protocol.md`、`docs/gui/modules/desktop-bridge.md`、`docs/gui/modules/work-table.md` | `python scripts/port_census.py --check`（当前红） |

## 4 里程碑与测试

> 里程碑只出现在本章。每步带验收门，不通过不进下一步。

| 里程碑 | 内容 | 独占文件 | 验收门 |
|---|---|---|---|
| **M1 契约与判据** | `RecoveryUnobserved`；`QueueCommitItem` / `QueueCommitReceipt`；`contract/hub` 的 `queue.commit`；`SubsessionSpawner.Alive` 窄方法；`liveness.go` 判据 | `contract/dto/conversation_session.go`、`contract/protocol/queue_commit.go`、`contract/hub/queue.go`、`backend/workunit/ports.go`、`backend/multiagent/subagent/liveness.go` + 各自测试 | 红测转绿；`go build ./...` 绿；`go vet` 绿 |
| **M2 就绪队列 commit** | 应用层整批 commit（幂等、保序）+ durable 批量追加；Bridge `QueueCommit`；hub 路由；`ReorderQueuedInput` / `RecallQueuedInput` 降级为别名壳并登记删除里程碑 | `application/conversation/queue.go`、`application/session/state/domain.go`、`store/queue_consume.go`、`store/lifecycle.go`、`gui/bridge_session.go`、`application/hub/server/*` | D1/D5 红测转绿；append-only 门禁绿；旧端口仍编译且带 warning |
| **M3 前端两段队列** | 新增 `edit-queue.js`；停止覆盖计数；收窄乐观投影为 commit 回执窗口；队列区两段渲染（编辑段可操作 / 就绪段只读）；Enter 进编辑队列、发送键 commit | `gui/frontend/dist/edit-queue.js`（新）、`client-state.js`、`components.js`、`chat-view.js`、`app.js` + 对应 `*.test.mjs` | D2/D3/D4 红测转绿；`node --test gui/frontend/dist/*.test.mjs` 绿 |
| **M4 子代理如实反馈** | 详情页 recovery 用 `liveness`；`unobserved` 标签；停止把 interrupted 折成 failed；`SubagentDetail.Role` | `backend/engine/assemble/runtime_agent_conversation.go`、`application/execution/subagentview/coordinator.go`、`contract/protocol/state.go`、`gui/frontend/dist/agent-conversation-view.js`、`subagent-graph.js` + 测试 | D6/D7/D8/D9 红测转绿；`e2e/subagent_status_vocabulary_gate_test.go` 扩展后绿 |
| **M5 端口清单与文档** | 新增 `docs/gui/api/frontend-ports.md`（Bridge 方法 / 事件 / Snapshot 字段三表，含子代理页重构所需端口）；刷新 port-census；修正 D10 漂移 | `docs/gui/api/frontend-ports.md`（新）、`docs/gui/*`、`gui/frontend/dist/port-census.html`（生成物） | `python scripts/port_census.py --check` 退出码 0；清单与 `scripts/check_gui_ports.py --verbose` 一致 |

**依赖顺序**：M1 → M2 →（M3 ∥ M4）→ M5。M3 与 M4 文件互斥可并行；M5 在 M2/M4 落定后执行（端口面才是最终形态）。

### 4.1 新增测试设置

- **契约断言**：`contract/dto/state_machines_test.go` 新增"消息队列"格（就绪队列状态只允许 `pending`，无 remove/reorder 迁移）。
- **结构门禁**：`application/conversation/queue_append_only_test.go`——就绪队列的写入口只允许 commit / loop 清空 / 急停显式丢弃。
- **行为用例**：commit 整批保序与幂等；Enter 不打后端；权威就绪行只读；`unobserved` 不等于 `interrupted`。
- **跨实现一致性**：活性判据在"本进程 fork"与"跨进程 subsession"两条派发路径上跑同一份输入，结果一致（一份判据、两处实现路径）。

### 4.2 旧测试翻新清单

| 文件 | 处置 |
|---|---|
| `gui/frontend/dist/queue-edit.test.mjs` | **改写**：权威行不再有排序/撤回入口；新增就绪段只读断言 |
| `gui/frontend/dist/queue-signature.test.mjs` | **改写**：签名需覆盖两段队列（编辑段 + 就绪段） |
| `gui/frontend/dist/client-state.test.mjs` | **改写**：删除"前端覆盖 queued_count"的既有断言，改为"不得覆盖" |
| `gui/frontend/dist/conversation-pending-submission-regression.test.mjs` | **保留并收紧**：乐观投影只允许出现在 commit 回执窗口 |
| `gui/frontend/dist/chat-view-input-lock.test.mjs` | **保留**：输入区锁语义不变 |
| `store/queue_consume_test.go` | **保留**：durable 消费凭据协议不变；新增批量追加用例 |
| `gui/subagent_live_probe_test.go` | **保留**：真中断冷恢复语义不变（本方案不把真中断改判） |
| `e2e/subagent_status_vocabulary_gate_test.go` | **扩展**：记录状态取值面补 `interrupted`；recovery 词表补 `unobserved` |
| `gui/bridge_test.go`（禁流式断言） | **保留**：本方案不恢复子代理流式端口（跨进程上行未解，见 5.5） |

## 5 验证与保障

- **lint 与结构门禁**：`gofmt -l .`、`go vet ./...`、`e2e/semantic_file_naming_gate_test.go`（新增文件不得带里程碑编号）、`python scripts/port_census.py --check`、`node --test gui/frontend/dist/*.test.mjs`。
- **性能**：commit 为 O(n) 追加（n = 批大小），不得引入全量重排；队列区渲染沿用内容签名（`chat-view.js:110-120`），不得每帧全量序列化。目标：commit 100 条 < 5ms（本地基准）。
- **锁竞争**：commit 在 `ViewMu` 内完成"追加 + 投影 + 镜像顺序取样"，与 `ReorderQueuedInput` 现有取样纪律一致（`queue.go:98-101`）；结构断言钉住"顺序在锁内取"。
- **数据竞争**：`go test ./application/... ./store/... -race`（Linux CI 跑 `-race -covermode=atomic`；Windows `CGO_ENABLED=0` 时**不得声称** race 已执行）。
- **上游接入口**：
  - `QueueCommit` 必须被 `app.js` 发送键真正调用（新增前端用例断言 invoke 发生）；
  - `liveness.go` 必须被 `runtime_agent_conversation.go` 消费（新增 `runtime_agent_conversation_test.go`）；
  - `SubsessionSpawner.Alive` 必须由 `boot/sessiondapp` 的活进程登记簿实现（新增装配用例）。
- **反孤立门禁**：新增 wire 字段（`RecoveryUnobserved`、`SubagentDetail.Role`、`QueueCommitItem`）必须有消费者用例；被删符号（`ReorderQueuedInput` / `RecallQueuedInput` 归零时）必须零引用。

### 5.5 明确不做的（避免假修复）

- **不恢复子代理实时流式端口**：跨进程事件上行通道不存在（`live_dispatch.go` 绑本进程源）。在解掉上行之前接 Bridge 只会得到一条空流。`gui/bridge_test.go` 的禁流式断言保持。
- **不做前端子代理页重构**（副页面 / 抽屉 pull-push / 主页面收缩）：只在本方案的端口清单里登记其所需端口。
- **不改急停两阶段语义**、**不改 durable 消费凭据协议**、**不改 N→1 合并口径**。

## 6 红测复跑

| 缺陷 | 红测 | 期望（改前） | 期望（改后） |
|---|---|---|---|
| D1 | `application/conversation/queue_append_only_test.go` | 红（存在 remove/reorder 生产者） | 绿 |
| D2 | `gui/frontend/dist/client-state.test.mjs` | 红（前端覆盖 queued_count） | 绿 |
| D3 | `gui/frontend/dist/queue-edit.test.mjs` | 红（权威行带排序/撤回入口） | 绿 |
| D4 | `gui/frontend/dist/edit-queue.test.mjs` | 红（Enter 触发 invoke） | 绿 |
| D5 | `application/conversation/queue_commit_test.go` | 红（无整批端口） | 绿 |
| D6 | `backend/engine/assemble/runtime_agent_conversation_test.go` | 红（跨进程在跑判 interrupted） | 绿（unobserved） |
| D7 | `backend/multiagent/subagent/liveness_test.go` | 红（无判据 / 回落 dead） | 绿 |
| D8 | `gui/frontend/dist/subagent-graph.test.mjs` + `subagentview` 用例 | 红（interrupted 折 failed） | 绿 |
| D9 | `application/assembly/subagent_detail_test.go` | 红（详情无 role） | 绿 |
| D10 | `python scripts/port_census.py --check` | 红（退出码 1） | 绿（退出码 0） |

**复跑命令**：

```text
go build ./...
go vet ./...
go test ./application/... ./store/... ./backend/... ./gui/... ./e2e/... -count=1 -timeout=120s
node --test gui/frontend/dist/*.test.mjs
python scripts/port_census.py --check
```

**判定标准**：行为变正确，而不是断言被放宽——任何为了让用例变绿而删断言/改期望的改动，一律退回。
