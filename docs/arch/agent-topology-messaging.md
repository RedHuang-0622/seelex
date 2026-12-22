# Agent 泛化通信拓扑、领域模型图与按需推拉协议（v1 详细设计）

状态：**已实施（`domain_swarm` 命名锁定，Milestone A–E 落地并通过全量门禁验收）**　决策日期：2026-12-22  
触发：打破当前 `subagent → workeragent → dot` 刚性单向树状交接，建立支持同级互通（`subagent↔subagent`、`workeragent↔workeragent`、`dot↔dot`）、一对多广播、Agent 视角硬性拓扑图、领域模型/模块替代线性里程碑、UI 节点按需租约订阅以及「Log 推通知 + 按行并发拉取」的统一架构。

---

## 0. 工程纪律（本变更的硬约束）

1. **契约先行**：先在 `contract/dto` 落地拓扑节点/边/通知指针/领域模型/视图租约的封闭词表与值对象，再定义消费方窄端口，最后落实现（`AGENTS.md` §9）。
2. **先红后绿**：第 3 章每一条编号缺陷必须先落一枚会稳定失败的红测，确认失败原因后再改生产代码；严禁放宽断言迁就实现（`MEMORY.md` Bugfix 铁律）。
3. **单一实现与防上帝模块**：
   - 拓扑路由图与现有所有权图（`SessionGraph`）正交共存，**禁止**把消息路由塞进 `store` 根包上帝类型（`Router` / `storeEngine`），路由持久化新建独立领域包 `store/topologyroute/`（遵循 `AGENTS.md` §10）；
   - `DomainNode` 与 `SessionMilestone` 共用单一事实源，禁止维护两套并行状态机；
   - 日志按行拉取必须复用 `store/event_range.go`（`ReadEventRange`）与 `application/hub/server/read_rpc.go`（`session.events`），禁止另造第二套日志读取器（`AGENTS.md` §8）。
4. **删除与迁移顺序**：若后续退役旧 `SessionMilestone` 写入口或旧单向回填适配层，必须按 `前端 → GUI Bridge → application/hub → backend/tool → store → contract` 自上而下顺序，每层完成后立即 `go build ./...` 与 `go build -tags "gui,desktop,production" ./...`。
5. **备份与数据安全铁律**：严禁以清理 `.seelex/`、删除 `dist/` 或改写历史 `session_topology.json` 掩盖兼容回归；旧盘格式缺省字段必须平滑升级并打一次迁移告警日志，不静默丢数据（`MEMORY.md` 危险操作铁律）。
6. **提交与文档同步**：设计文档未定稿拍板前不写生产代码；每个里程碑单独聚焦提交，不自动 push；新增/变更包与协议同步更新对应 `README.md`。
7. **语义化命名**：新增文件与目录名禁止出现 `m1`/`p2`/`s3` 等阶段编号，统一使用表达职责的语义名（`AGENTS.md` §13）。

---

## 1. 灵感来源、目标模型与落地方式

### 1.1 灵感来源

| 来源 | 核心机制 | 本方案吸收哪一条 |
|---|---|---|
| **Erlang/OTP Supervision Tree vs Process Links/Registry** | 将「监控/生命周期树（严格无环）」与「消息投递拓扑（可网状、可 pub/sub）」彻底正交分离 | **双图正交**：所有权/回收/权限边界留在既有 `Lineage DAG`，消息互通与广播落在独立 `Messaging Topology Graph`，互不污染 |
| **Actor Mailbox + Claim-Check Pattern（企业集成模式）** | 通道只传轻量事件信封与不可变指针，大载荷留存持久化存储，接收方按需并发拉取 | **Notification-Pointer**：日志正文不塞进目标 Agent 上下文，仅推 `≤200B` 结构化头 + `(session_id, commit_id, seq_from..seq_to)` 指针，支持多工具并发按行精读 |
| **AutoGen / LangGraph 显式图路由与 Ego Projection** | 每个节点只感知自己的入边/出边与状态迁移，不由单节点持全局视图 | **EgoTopologyView（1-hop 局部视角）**：每个 Agent 只拿「谁给我发、我发给谁」，保护 L1 Prompt Prefix Cache 且不撑爆上下文 |
| **Event Sourcing Subscription + Lease + Watermark Ack（NATS JetStream / Kafka）** | 消费者按需 attach，带游标回放，用定期 ack 同步推进水位并续租，离线自动摘除 | **UI 节点 `ViewLease + CursorAck + ResidencyGate`**：未点开且不在 LRU 零推送；点开即建短租约流，前端 `cursor.ack` 一包同时完成确认送达、推进水位与续租 |
| **DDD Bounded Context / Context Mapping** | 领域/模块以 `blocks / informs / contract_from` 表达真实依赖与突破传播，里程碑只是阶段切面 | **里程碑升级为 `DomainNode`**：以领域模型/模块为单一事实源，支持直接映射为里程碑视图，模块突破自动通知下游依赖方 |

### 1.2 目标领域模型（愿景）

本架构把 Seelex 多 Agent 协作从「三级刚性汇报树（`Subagent → WorkerAgent → Dot`）」升级为「**双图正交 + 统一节点模型 + 推通知按行拉取**」：

1. **两张正交图**：
   - **所有权图（Lineage DAG，既有）**：定义谁拉起谁、谁关机级联清理谁、`ParentCap` 权限上限与 LRU 忙碌保护。**永远严格无环**。
   - **消息路由图（Messaging Topology Graph，新增）**：定义任意节点之间的信息流动——支持 `subagent↔subagent`、`workeragent↔workeragent`、`dot↔dot`、`1→N` 多播广播，以及 `user_input` 与 `ui_view` 作为一等拓扑节点接入。**只传信息，不传权限，不承载生命周期所有权**。
2. **纯 Agent 拓扑节点（`TopologyNode`）+ 节点输入/输出源 + 独立 `Mailbox`**：
   - **拓扑图与 Canvas 只画 Agent**：`TopologyNode` 的节点类型严格封闭为 **3 类 Agent**：`dot` | `worker` | `subagent`。
   - **`user_input` 与 `ui_view` 不是拓扑图节点，而是挂载在 Agent 节点上的输入源（Input Source）与输出源（Output Sink）**：
     - 每个 Agent 节点的输入源 = `{ 人类用户输入 (user_input), 上游 Agent 节点入边 }`；
     - 每个 Agent 节点的输出源 = `{ 前端 UI 输出端 (ui_view，受前端 LRU + ViewLease 按需开关), 下游 Agent 节点出边 }`。
   - **自身 `node_id` 由 `sessiond` 运行时权威自动回填**：绝不依赖大模型从上下文里手抄自身 `node_id`（防止幻觉或误调 `bash` 查环境变量）；调用 `domain_swarm` / `topology_send` / `topology_broadcast` / `read_topology_log` 时，发起方自身身份与缺省/`"self"` 网关均由 `sessiond` 从请求上下文权威填入真实节点 ID。
   - 节点间通过有向边 `TopologyEdge` 连接，边属性声明 `mode`（`direct` | `broadcast`）、`delivery`（`notify` 仅入 `Mailbox` 不唤醒，默认 | `wake` 入 `Mailbox` 并唤醒新回合）、`auto_publish`（回合终态是否由 Hub 自动扇出）。
   - **明确区分 `Mailbox` 与既有「用户消息队列（pending/message queue）」**：
     - 既有用户消息队列只承载用户在 Agent 忙碌期间输入的排队指令，会在当前回合结束后自动合并消费并触发下一轮 LLM；
     - 新增独立 **`Mailbox`（Agent 拓扑收件箱）**，专门存放来自其他 Agent 的轻量 `Notification-Pointer`：模式 A（`notify`，默认）只写 `Mailbox`、**不进用户排队队列也不强行唤醒大模型**，等目标 Agent 下次轮次或显式查看时消费；模式 B（`wake`）写 `Mailbox` 后由调度器按 `max_fanout_wake` 限流触发唤醒，同样不污染用户的输入排队队列。
3. **Agent 硬性局部视角（`EgoTopologyView`）**：
   - 每个参与任务的 Agent 在 **启动（`on_start`）**、**用户输入变更（`on_user_input`）**、**回合输出结算（`on_output`）** 三个固定生命周期钩子自动参与拓扑：
     - `on_start`：在动态上下文尾段注入 1-hop `EgoTopologyView`（不污染静态系统前缀，保护 L1 Prefix Cache）；
     - `on_user_input`：仅当 `topology_version` 递增时追加 `topology.delta`，未变零开销；
     - `on_output`：由 Hub 在 `turn.completed / settled` 时按 `auto_publish` 边**确定性自动扇出** `Notification-Pointer`（不依赖 LLM 是否“记得调工具”）。
4. **领域模型作为「领域蜂群（`DomainSwarm`）：局域网隔离 + 唯一出口网关 + 域内子代理狂开」**：
   - 彻底告别旧命名 `goal_milestone`，正式定名为 **领域蜂群（`DomainSwarm`，工具名：`domain_swarm`）**——同时表达**领域模型硬边界**与**域内子代理高并发狂开**：
     - **域内互通（狂开协作）**：同一个 `DomainSwarm` 内部的 Agent（含高并发派生的多个 `subagent` / `worker`）可以自由直连互通与广播；
     - **跨域隔离（硬红线）**：`DomainSwarm A` 内部的 Agent **绝对禁止**直接跨界联系 `DomainSwarm B` 内部的 Agent；
     - **唯一出口网关（Gateway / Egress）**：领域模型的结果只能从该域指定的唯一出口节点（本域负责人 `workeragent` 或 `dot`）对外输出；若域内 Agent 需要与另一领域沟通，顶多上报给本域出口/父 Agent（`workeragent` 或 `dot`），由父 Agent 作为网关代为转发。
   - 领域蜂群支持按需投影为阶段进度/里程碑视图（单向只读投影），旧 `session_topology.json` 仅在读取历史数据时做一次兼容迁移，新契约与工具面完全启用 `domain_swarm`。
5. **Agent 的 UI 输出源按需更新与前端 LRU 退订状态机（`UIViewLRU + ViewLease + CursorAck`）**：
   - `ui_view` 作为 Agent 节点的**输出源（Output Sink）**而非独立图节点，受三态按需门禁控制：
   - **冷态（未点开 ∧ 不在前端订阅 LRU）**：该 Agent 的 UI 输出源关闭，Hub 零正文/delta 推送，前端仅收 `@board` 极轻目录/未读红点；
   - **点开订阅 + 推送中移出 LRU 淘汰队列**：用户点开该 Agent 窗口后前端发 `view.attach(agent_node_id, from_cursor)` 打开其 UI 输出源并补播增量；**只要该 Agent 正在推送更新（活跃流式/执行中），前端立即将其移出 LRU 淘汰队列（免淘汰保护）**；
   - **推送停止后从队尾插入 LRU**：当该 Agent 推送停止（回合结束/进入空闲），前端将其**重新插入 LRU 淘汰队列队尾（最新位）**；
   - **切走不立即退订，LRU 淘汰到了才退订**：切到其他页面后该空闲 Agent 仍保持输出源开启，直到前端 LRU 容量满、被从队头淘汰时，才主动发 `view.detach(agent_node_id)` 退订停更；
   - **回执续租与崩溃兜底**：活跃订阅期间前端 150ms 节流回发 `cursor.ack(agent_node_id, applied_seq)`（单包完成确认送达 + 推进重放水位 + 续租 30s Lease，空闲 LRU 内每 15s 半周期续租）；若浏览器异常崩溃未发 `view.detach`，Hub 超过 30s 无 `cursor.ack` 自动关闭该输出源，零僵尸连接。
6. **Log 推通知、按行并发拉取（Notification-Pointer）**：
   - 任意节点产出的结果/日志不直接灌入目标 Agent 上下文，仅推送 `≤200B` 结构化信封：
     `{event_id, from_node, kind, status, summary_1line, log_ref: {session_id, commit_id, seq_from, seq_to, line_count}, artifact_ref?}`。
   - 目标 Agent 看 1 行摘要即可判断「是否需要深读」；需深读时，可利用并发 tool calling 同时拉取多个上游节点的指定区间（`read_topology_log(session_id, seq_from, seq_to)`），零阻塞、少占上下文。

### 1.3 需要达到的效果（可验收口径）

1. **任意同级与多播互通**：`subagent↔subagent`、`workeragent↔workeragent`、`dot↔dot` 与 `1→N` 广播无需经上级人工转述即可在拓扑边允许范围内直达，且每条路径有端到端集成测试。
2. **零风暴与零死锁**：环形边在 `hop_count >= max_hops`（默认 4）时强制降级为 `notify`（不唤醒）并告警；广播触发的回合禁止二次广播（`no_echo_broadcast`）；已关闭节点拒收消息并返回 `target_closed`；跨进程 I/O 零持锁阻塞。
3. **硬性拓扑感知与自动扇出**：Agent 启动必含 1-hop `EgoTopologyView`，静态前缀命中率不下降；回合结束后即使 LLM 未显式调用发消息工具，Hub 仍按 `auto_publish` 边自动投递通知指针到所有订阅节点与已点开的 UI。
4. **领域模型与里程碑无损统一**：支持声明 `module/domain/milestone` 与 `blocks/informs/contract_from` 依赖；旧 `session_topology.json`（缺 `kind`）自动按 `milestone` 解析零报错；领域节点切换 `breakthrough` 时下游自动收到通知指针。
5. **UI 节点真正按需更新**：未点开且不在 LRU 的节点在产生 100 条输出事件期间，SSE 通道正文帧数为 `0`；点开后带 `from_cursor` 立即补播增量并进入实时流；前端停止 `cursor.ack` 超过 Lease TTL 后 Hub 自动摘除 `UIViewEdge`。
6. **Log 上下文零膨胀与强一致性**：10KB 日志产出仅向目标 Agent 推送 `<256B` 通知头；目标 Agent 可并发调用 `read_topology_log` 按 `[seq_from, seq_to]` 精确读取；无拓扑边越权读取必返回 `ERR_EDGE_FORBIDDEN`；读取已被 LRU 裁剪区间（`seq_from < watermark`）必返回 `ERR_LOG_TRIMMED(watermark)`。

### 1.4 关键判定与调用链伪代码

#### A. Hub 路由与防风暴判定（`RouteNotification`）

```go
func (r *TopologyRouter) Route(ctx context.Context, env NotificationEnvelope) (RouteReport, error) {
    // 1. 基础防风暴检查
    if env.MaxHops <= 0 { env.MaxHops = DefaultMaxHops } // 4
    edges := r.graph.OutgoingEdges(env.FromNode, env.EdgeFilter)

    // 2. 硬不变量：广播触发的回合禁止二次广播
    if env.TriggeredByBroadcast && len(edges) > 1 {
        return RouteReport{}, ErrEchoBroadcastForbidden
    }

    var report RouteReport
    wakeCount := 0
    // 2.2 Agent 节点的 UI 输出源（Output Sink）：按 ViewLease 活跃观察者按需推送，绝不盲推
    for _, observerID := range r.viewLeases.ActiveObservers(env.FromNode.ID) {
        r.fanout.PushToObserver(observerID, env)
        report.DeliveredUI++
    }
    for _, edge := range edges {
        // 2.5 领域局域网隔离门禁（LAN + Gateway）：
        // 同域内放行；跨域只允许「本域唯一出口网关（Gateway）」对外发送，
        // 或域内节点向上汇报给自己的父 Agent / 本域网关代为转发；禁止跨领域直连。
        if !r.domains.AllowRoute(env.FromNode, edge.ToNode) {
            report.Rejected = append(report.Rejected, TargetStatus{edge.ToNode.ID, "cross_domain_forbidden"})
            continue
        }
        // 4. 已终结节点只拒不复活
        if r.lifecycle.IsTerminal(edge.ToNode.ID) {
            report.Rejected = append(report.Rejected, TargetStatus{edge.ToNode.ID, "target_closed"})
            continue
        }
        // 5. 跳数与扇出唤醒限流：超限降级为 notify（入箱不唤醒）
        delivery := edge.Delivery
        if env.HopCount >= env.MaxHops {
            delivery = DeliveryNotify
            r.emitWarning("topology.hop_limit_downgraded", env, edge)
        } else if delivery == DeliveryWake {
            if wakeCount >= r.cfg.MaxFanoutWake {
                delivery = DeliveryNotify
            } else {
                wakeCount++
            }
        }
        // 6. 仅落轻量通知头 + 不可变指针到目标收件箱（不拷贝日志正文）
        r.inbox.Append(ctx, edge.ToNode.ID, env.WithNextHop(delivery))
        if delivery == DeliveryWake {
            r.scheduler.ScheduleWake(edge.ToNode.ID, env.EventID)
        }
        report.DeliveredAgents++
    }
    return report, nil
}
```

#### B. Agent 三钩子与 EgoTopologyView 注入

```go
// Hook 1: on_start（动态尾段注入，不碰静态前缀）
func BuildDynamicTail(nodeID string, graph *TopologyGraph) DynamicContextBlock {
    ego := graph.ProjectEgo1Hop(nodeID) // {self, version, inbound[], outbound[]}
    return DynamicContextBlock{Tag: "topology_ego", Version: ego.Version, Body: ego.CompactJSON()}
}

// Hook 2: on_user_input（版本号未变则 0 token）
func MaybeAppendTopologyDelta(sess *SessionState, graph *TopologyGraph) *DynamicContextBlock {
    cur := graph.VersionFor(sess.NodeID)
    if cur == sess.LastSeenTopologyVersion { return nil }
    delta := graph.DiffEgo(sess.NodeID, sess.LastSeenTopologyVersion, cur)
    sess.LastSeenTopologyVersion = cur
    return &DynamicContextBlock{Tag: "topology_delta", Version: cur, Body: delta.CompactJSON()}
}

// Hook 3: on_output（Hub 托管确定性自动扇出，不靠 LLM 自觉）
func OnTurnTerminal(ctx context.Context, ev TurnTerminalEvent) {
    env := NotificationEnvelope{
        EventID:  newID(),
        FromNode: ev.NodeRef,
        Kind:     ev.Kind, // turn_done | breakthrough | blocked | failed
        Summary:  truncateUTF8(ev.OneLineSummary, 160),
        LogRef:   LogPointer{SessionID: ev.SessionID, CommitID: ev.CommitID, SeqFrom: ev.SeqFrom, SeqTo: ev.SeqTo, LineCount: ev.LineCount},
    }
    router.Route(ctx, env)
}
```

#### C. UI 节点 `ViewLease + CursorAck` 与按行安全读取

```go
// UI 点开节点：建立/刷新租约并补播增量
func (h *HubServer) HandleViewAttach(ctx context.Context, req ViewAttachReq) error {
    lease := h.viewLeases.Attach(req.ObserverID, req.TargetNodeID, DefaultLeaseTTL) // 30s
    h.fanout.SubscribeSession(req.ObserverID, req.TargetNodeID, req.FromCursor)
    return nil
}

// 前端节流回发 cursor.ack：一包完成确认 + 推进水位 + 续租
func (h *HubServer) HandleCursorAck(ctx context.Context, req CursorAckReq) error {
    h.fanout.Ack(req.ObserverID, req.TargetNodeID, req.AppliedSeq)
    h.viewLeases.Renew(req.ObserverID, req.TargetNodeID, DefaultLeaseTTL)
    return nil
}

// 接收方 Agent 并发按行拉取上游日志（鉴权 + 防裁剪幻觉）
func (h *HubServer) HandleReadTopologyLog(ctx context.Context, req ReadLogReq) (LogSlice, error) {
    if !h.router.CanRead(req.CallerNodeID, req.TargetSessionID) {
        return LogSlice{}, ErrEdgeForbidden
    }
    wm := h.store.Watermark(ctx, req.TargetSessionID)
    if req.SeqFrom < wm {
        return LogSlice{}, fmt.Errorf("%w: watermark=%d", ErrLogTrimmed, wm)
    }
    return h.store.ReadEventRange(ctx, req.TargetSessionID, req.SeqFrom, req.SeqTo)
}
```

### 1.5 采用的设计模式

| 设计模式 | 解决的具体问题 |
|---|---|
| **Dual-Graph Separation（双图正交）** | 把严格无环的所有权/回收/权限图与允许双向/多播的消息路由图解耦，防止同级互通破坏级联关机与 LRU 淘汰 |
| **Claim-Check / Notification-Pointer** | 消除大日志在多跳 Agent 之间层层复制导致的上下文爆炸与信息衰减，允许目标 Agent 并发按行按需拉取 |
| **Ego Projection（1-hop 局部视图）** | 隔离全局拓扑复杂度，仅向每个 Agent 暴露直接入边/出边，并在动态尾段按版本号增量更新，保护 L1 Prefix Cache |
| **Lease + Monotonic Cursor Ack** | 统一解决 UI 按需更新、切页/崩溃自动清理僵尸订阅、断线增量补播三大问题，避免额外心跳协议与状态分裂 |
| **Single Source of Truth + Read Projection** | `DomainNode` 作为领域/模块唯一事实源，`SessionMilestone` 退化为投影/特化视图，避免双状态机漂移 |
| **Port & Adapter（窄端口倒置）** | 工具层仅依赖 `TopologyMessenger` / `TopologyLogReader` 窄端口，路由与存储具体实现留在 Hub/Store 装配层 |

### 1.6 需要改动的文件（分层清单）

- **契约层（零依赖 DTO 与窄端口）**：
  - 新增 `contract/dto/topology_messaging.go`（`TopologyNode`、`TopologyEdge`、`EgoTopologyView`、`NotificationEnvelope`、`LogPointer`、`ViewLease`）
  - 修改 `contract/dto/session_topology.go`（在 `SessionMilestone` 同域扩展 `DomainNode` / `DomainEdge` 及向后兼容反序列化）
  - 新增 `contract/port/topology_messaging.go`（`TopologyRouter`、`TopologyLogReader`、`ViewLeaseManager` 窄端口）
- **持久化层（独立领域包，禁止扩张根 `store`）**：
  - 新增 `store/topologyroute/`（`route.go`、`inbox.go`、`README.md`，使用有界 `filelock.WithPathContext` 持久化路由边与收件箱指针）
  - 修改 `store/sessiontopology/topology.go`（兼容读写 `DomainNode` 与旧 `Milestones`）
  - 复用 `store/event_range.go`（只读复用 `ReadEventRange`，补 watermark 校验辅助，不新增第二套读实现）
- **应用与 Hub 编排层**：
  - 新增 `application/hub/topology_router.go`（路由判定、防环/防风暴、自动扇出、`EgoTopologyView` 投影）
  - 新增 `application/hub/view_lease.go`（UI 节点 `ViewLease` 管理与定时到期摘边）
  - 修改 `application/hub/server/hostlink.go` & `boot/hubapp/hub_dot_dispatch.go`（终态事件统一接 `TopologyRouter.Route` 自动扇出）
  - 新增 `application/hub/server/topology_rpc.go`（`topology.edge.*`、`topology.notify`、`topology.log.read`、`view.attach`、`view.detach`、`cursor.ack` RPC）
  - 修改 `application/hub/lru.go`（明确 `ResidencyGate`：仅所有权 DAG 阻塞淘汰，同级边与过期 `UIViewEdge` 不阻塞 LRU）
- **工具与执行层**：
  - 新增 `backend/tool/registry/topology_tools.go`（`topology_send`、`topology_broadcast`、`read_topology_log`、`domain_swarm` 工具声明与执行；替代旧 `goal_milestone` 命名）
  - 迁移/退役 `backend/tool/registry/milestones.go`（旧 `goal_milestone` 改名迁入 `domain_swarm`，旧名按破坏性迁移策略退役或仅保留读历史兼容）
  - 修改 `application/execution/completion.go`（统一消费 `NotificationEnvelope`，不再硬编码仅回填父会话全文）
- **GUI Bridge 与前端层**：
  - 修改 `gui/bridge.go` & `gui/webhost_rpc.go`（将单视图切换升级为 `view.attach` / `view.detach` + 节流 `cursor.ack` 续租）
  - 修改 `gui/frontend/dist/app.js` & `gui/frontend/dist/web-bridge-shim.js`（点开任务/Dot/Worker 节点时发 `view.attach(from_cursor)`，离开时发 `view.detach`，仅活跃观察节点更新正文流）

---

## 2. 调研依据与架构

### 2.1 仓库既有约束与外部条款摘要

- **`MEMORY.md` 会话存储权威口径**：message 条目 = 事件行；区间 `[seq_from, seq_to]` 含两端点；`commit_id` 同提交共享；LRU 删除只发生在 `watermark` 之前且不重编号——这使 `(session_id, commit_id, seq_from..seq_to)` 天生满足 Notification-Pointer 的不可变寻址要求。
- **`docs/arch/session-lineage.md` 既定不变量**：所有权树严格无环，用于 `ParentCap` 权限收敛与关机级联回收；新通信拓扑必须与其正交，绝不破坏既有 `SessionGraph`。
- **`docs/arch/context-prefix-stability-l1.md` 缓存约束**：静态系统前缀必须稳定；`EgoTopologyView` 与 `topology.delta` 必须落在动态上下文尾段，严禁随拓扑变化改写静态前缀。
- **`AGENTS.md` §10 存储边界**：新路由与收件箱持久化必须建独立领域包 `store/topologyroute/`，禁止向 `store.Router` / `storeEngine` 追加领域方法。

### 2.2 包级架构图（依赖方向单向向下）

```mermaid
flowchart TD
    GUI["gui/frontend + gui/bridge + gui/webhost"]
    Tool["backend/tool/registry (topology_tools / milestones)"]
    Exec["application/execution (completion / prompt tail)"]
    HubRPC["application/hub/server (topology_rpc / push / hostlink)"]
    HubCore["application/hub (TopologyRouter / ViewLease / SessionGraph / LRU)"]
    StoreRoute["store/topologyroute (Route + Inbox + filelock)"]
    StoreTopo["store/sessiontopology (DomainNode / Milestone)"]
    StoreRange["store (ReadEventRange / Watermark)"]
    Contract["contract/dto + contract/port (Zero-Dependency)"]

    GUI --> HubRPC
    Tool --> Contract
    Exec --> Contract
    HubRPC --> HubCore
    HubCore --> Contract
    HubCore --> StoreRoute
    HubCore --> StoreTopo
    HubCore --> StoreRange
    StoreRoute --> Contract
    StoreTopo --> Contract
```

### 2.3 核心数据流与时序图（自动扇出 + 按行拉取 + UI 租约）

```mermaid
sequenceDiagram
    participant UI as "UI Node (Frontend + Bridge)"
    participant Hub as "Hub (TopologyRouter + ViewLease)"
    participant A as "Agent A (Worker / Subagent / Dot)"
    participant B as "Agent B (Peer / Downstream)"
    participant Store as "Store (EventRange + TopologyRoute)"

    Note over UI,Hub: 1. UI 点开节点 A，建立 ViewLease + 增量补播
    UI->>Hub: view.attach(node=A, from_cursor=40)
    Hub->>Hub: Create/Renew UIViewEdge (TTL=30s)
    Hub-->>UI: SSE seelex:ready + replay[41..head]
    UI->>Hub: cursor.ack(node=A, applied_seq=head) (150ms throttled, renews lease)

    Note over A,Store: 2. Agent A 回合结束（on_output），Hub 托管确定性扇出
    A->>Store: Commit events [seq 50..68, commit_id=c9]
    A-->>Hub: TurnTerminalEvent(node=A, seq=50..68, summary_1line)
    Hub->>Hub: Route(env): check max_hops / no_echo / terminal / ViewLease
    Hub-->>UI: SSE delta (仅因 UIViewEdge 活跃；未点开则 0 推送)
    Hub->>Store: Inbox.Append(target=B, NotificationEnvelope <=200B)
    opt edge.delivery == wake
        Hub->>B: ScheduleWake(event_id, summary_1line + LogPointer)
    end

    Note over B,Store: 3. Agent B 并发按行拉取所需片段（不塞全量日志）
    B->>Hub: read_topology_log(session=A, seq=50..60) & (seq=61..68)
    Hub->>Hub: Verify edge(A -> B) & seq_from >= watermark
    Hub->>Store: ReadEventRange(A, 50, 60) / ReadEventRange(A, 61, 68)
    Store-->>B: Event lines [50..60], [61..68]
```

---

## 3. 现状与缺陷

### 3.1 现状结构概要

当前仓库存在两套彼此割裂的协作交接机制：
- **Worker ↔ Subagent**：依赖 `store/sessiontopology/topology.go` + `application/hub/session_graph.go`（仅父→子）+ `backend/tool/registry/child_session_output.go`（`job_output` 拉取）+ `application/execution/completion.go`（回填父会话）。
- **Dot ↔ WorkerAgent**：依赖 `store/dot/dispatch_kv.go` 独立派工账本（刻意不入 `SessionGraph`）+ `application/hub/server/hostlink.go` 回写看板事件；Dot 之间仅有 `cs-a2a-<hash>` 双人传唤，无通用多播与同级路由。
- **里程碑**：`store/sessiontopology/topology.go` 中的 `Milestones` 为扁平 `{ID, Title, DependsOn, Status}`，与执行看板 `work_item` 割裂。
- **UI 订阅**：`gui/bridge.go` 单观察者绑定 `[currentSessionID, "@board"]`，UI 未作为拓扑节点纳入路由与租约治理。

### 3.2 编号缺陷表（每条绑定必红用例）

| 编号 | 现象 | 根因（`文件:行`） | 能证明它的红测 |
|---|---|---|---|
| **D1** | `subagent↔subagent`、`worker↔worker`、`dot↔dot` 无法直连通信，信息必须经上级转述导致上下文层层衰减 | `application/hub/session_graph.go:100-232` 仅有父子边；`application/hub/server/lineage_sources.go:9,56` 仅授权 `ParentsOf` 名下会话 | `TestTopologyRouterAllowsPeerMessagingAcrossSameTier` |
| **D2** | 单节点产出无法向多个下游节点广播，Dot/Worker 结算后下游仍需手动轮询 | `boot/hubapp/hub_dot_dispatch.go:36-38` 未做终态唤醒；无 `1→N` 扇出路由与防风暴门禁 | `TestTopologyBroadcastFanoutAndNoEchoInvariant` |
| **D3** | 环形同级边或反复互发时无跳数封顶与终态拒收，存在消息风暴与死循环风险 | 仓库无路由信封 `hop_count/max_hops` 与 `target_closed` 门禁 | `TestTopologyCycleDowngradesToNotifyAtMaxHops` |
| **D4** | Agent 启动与运行中无法以硬性能力感知「谁发给我、我发给谁」，且回合结束依赖 LLM 自觉调工具才回传 | `application/execution/completion.go:18,115` 仅处理父子完成回调；无 `EgoTopologyView` 三钩子注入与 Hub 自动扇出 | `TestEgoTopologyInjectedOnStartDeltaOnInputAutoPublishOnOutput` |
| **D5** | 里程碑仅为扁平线性任务项，既缺乏「领域局域网隔离 + 唯一出口网关」边界，也无法在领域突破时经网关对外通知下游 | `store/sessiontopology/topology.go:33-44` 与 `backend/tool/registry/milestones.go:19-88` 仅存 `SessionMilestone` | `TestDomainZoneIsolatesCrossDomainAndRoutesViaGateway` |
| **D6** | UI 节点未作为拓扑一等节点按租约治理，缺少「未点开且不在 LRU 零正文推送、点开 `view.attach` + `cursor.ack` 续租、离线自动摘边」语义 | `gui/bridge.go:430-498` 仅单观察者重连；`application/hub/server/push.go:21-143` 无 `ViewLease` TTL 摘边 | `TestUIViewLeaseSuppressesColdPushAndExpiresWithoutAck` |
| **D7** | 上游结果直接灌入或整段拉取占满上下文，缺少「≤200B 通知头 + 并发按行拉取 + 拓扑边鉴权 + 裁剪报错」闭环 | `backend/tool/registry/child_session_output.go:13-83` 仅按父子拉取；无跨同级 `read_topology_log` 鉴权与 `ERR_LOG_TRIMMED` | `TestNotificationPointerConcurrentRangeReadAuthAndTrimmedError` |

### 3.3 缺陷与测试文件映射

- `D1 / D2 / D3` → `application/hub/topology_router_test.go`
- `D4` → `application/execution/topology_hooks_test.go` & `application/hub/server/topology_auto_publish_test.go`
- `D5` → `store/sessiontopology/domain_node_test.go` & `application/hub/domain_breakthrough_test.go`
- `D6` → `application/hub/view_lease_test.go` & `gui/view_lease_bridge_test.go`
- `D7` → `application/hub/server/topology_log_read_test.go` & `backend/tool/registry/topology_tools_test.go`

---

## 4. 里程碑与测试

### 4.1 实施里程碑（每步带硬验收门，不通过不进下一步）

| 里程碑 | 核心范围 | 验收门 |
|---|---|---|
| **Milestone A：契约与存储底座** | `contract/dto/topology_messaging.go`、`contract/port/topology_messaging.go`、`store/topologyroute/`（带 `filelock`）、`DomainNode` 兼容扩展 | `go build ./...`；`store/topologyroute` 单测全绿；`store/` 根包方法数与 import 门禁零回归；旧 `session_topology.json` 兼容读测通过 |
| **Milestone B：Hub 路由核心与防风暴引擎** | `application/hub/topology_router.go`（同级互通、多播、`max_hops`、`no_echo_broadcast`、`target_closed`、收件箱写入、`DomainNode` 突破扇出） | D1 / D2 / D3 / D5 红测全部转绿；并发压测无锁序反转与竞态 |
| **Milestone C：Notification-Pointer 与按行并发拉取** | `topology_log_read` RPC（复用 `ReadEventRange` + 边鉴权 + `ERR_LOG_TRIMMED`）+ `backend/tool/registry/topology_tools.go` + `EgoTopologyView` 三钩子 + Hub `on_output` 自动扇出 | D4 / D7 红测全部转绿；10KB 日志实测通知头 `<256B`；L1 Prompt Prefix Cache 稳定性门禁通过 |
| **Milestone D：UI 节点 `ViewLease + CursorAck + ResidencyGate`** | `application/hub/view_lease.go`、`view.attach/detach/cursor.ack` RPC、`gui/bridge.go`、`web-bridge-shim.js`、`app.js` 接入 | D6 红测转绿；冷态节点 100 帧产出 SSE 正文帧 = 0；断 ack 超 TTL 自动摘边；全量 `node --test gui/frontend/dist/*.test.mjs` 全绿 |
| **Milestone E：里程碑工具统一与端到端收口** | `goal_milestone` 委托至 `DomainNode` 单一事实源；Dot/Worker/Subagent/UI 混合拓扑端到端集成测试；模块 `README.md` 同步 | 第 6 章全量红测复跑全绿；`go vet ./...` 与 `git diff --check` 零告警；完成 AGENTS.md §14 GUI 冒烟 |

### 4.2 新增测试设置

- **矩阵测试**：节点类型组合矩阵（`dot↔dot`、`worker↔worker`、`subagent↔subagent`、`worker→subagent`、`subagent→dot`、`1→N` 广播、`any→ui_view`）。
- **结构与安全断言**：无边越权读日志必返 `ERR_EDGE_FORBIDDEN`；只读角色经消息路由不得提升目标节点 `ParentCap`；`store/topologyroute` 禁止 import 根 `store` / `application` / `backend`。
- **边界与故障注入**：`hop_count == max_hops`、`len(edges) > MaxFanoutWake`、目标节点并发关机（`target_closed`）、`seq_from < watermark`（`ERR_LOG_TRIMMED`）、`ViewLease` 过期瞬间重连 `view.attach(from_cursor)`。

### 4.3 旧测试翻新清单

| 现有测试文件 | 处置 | 理由 |
|---|---|---|
| `application/hub/session_graph_test.go` | **保留** | 所有权 DAG 不变量不变，继续作为 Lineage 回归门禁 |
| `store/sessiontopology/topology_test.go` | **改写（增量扩充）** | 保留旧 `Milestones` JSON 兼容性断言，新增 `DomainNode` 往返与缺省 `kind=milestone` 映射断言 |
| `backend/tool/registry/milestones_test.go` | **改写** | 断言 `goal_milestone` 写入与读出经过 `DomainNode` 单一事实源 |
| `application/hub/server/dot_board_event_test.go` | **保留并扩展** | 保留原有 `sessions.changed` / `dot.board.*` 断言，追加终态自动扇出断言 |
| `gui/bridge_test.go` / `gui/webhost_test.go` | **改写（增量扩充）** | 保留两处跨进程死锁与 SSE 溢流回归，新增 `ViewLease` 续租与过期摘边断言 |
| `gui/frontend/dist/web-bridge-shim.test.mjs` | **保留并扩展** | 增加 `view.attach` / `cursor.ack` 节流与 `view.detach` 协议断言 |

---

## 5. 验证与保障

1. **Lint 与结构门禁**：
   - `gofmt -l .`、`go vet ./...`、`go build ./...`、`go build -tags "gui,desktop,production" ./...`
   - `go test ./e2e -run TestSemanticFileNamingGate`（路径语义命名门禁）
   - `store/` 根包 import 与方法数 ratchet 门禁（确保零新增上帝方法）
   - `node --test gui/frontend/dist/css-constitution-gates.mjs` 与全量前端单测
2. **性能基准（热路径与目标值）**：
   - `BenchmarkTopologyRouterRoute1to8`（8 路广播内存路由 + 收件箱指针写入）：目标 `< 200 µs/op`（不含磁盘 fsync 批次化）；
   - `BenchmarkEgoTopologyProject1Hop`（100 节点图中投影 1-hop 邻域）：目标 `< 20 µs/op`；
   - 冷态 UI 节点在 1000 条后台事件期间，前端 SSE 流量与 DOM 渲染开销严格为 `0`。
3. **锁竞争与跨进程死锁防护**：
   - 继承已验证红线：所有跨进程 RPC（`Observe` / `ReplaySince` / `ReadEventRange` / `ScheduleWake`）**一律在锁外执行**；
   - `store/topologyroute/` 强制使用有界 `filelock.WithPathContext`，严禁无超时锁；
   - `pprof` 验收：在并发广播压测下抓取 `/debug/pprof/{goroutine,mutex,block}`，确认无持锁 I/O 与 goroutine 泄漏。
4. **数据竞争**：
   - Linux CI 运行 `go test -race ./application/hub/... ./store/topologyroute/... ./store/sessiontopology/... ./gui/...`（Windows 本地 `CGO_ENABLED=0` 不声称已跑 race）。
5. **上游接入口（证明新能力被真实链路消费）**：
   - `backend/tool/registry/topology_tools.go` 注册进 `wiring/registry` 并归组 `backend/limit/policy`（由 `test/tool_meta_declaration_test.go` 验证）；
   - `hostlink.go` 终态事件真实触发 `TopologyRouter.Route`（由 `TestEgoTopologyInjectedOnStartDeltaOnInputAutoPublishOnOutput` 验证）；
   - GUI 点击任务/Dot/Worker 节点真实调用 `view.attach` 与 `cursor.ack`（由 `gui/view_lease_bridge_test.go` 与前端单测验证）。
6. **反孤立门禁**：
   - `contract/dto/topology_messaging.go` 新增的每种 `NodeKind` / `DeliveryMode` / `DomainEdgeKind` 必须在 `TopologyRouter` 与测试中各有 ≥1 处真实消费者；
   - 任何退役旧符号全仓 `rg` 引用必须归零。

---

## 6. 红测复跑

| 缺陷 | 红测用例名 | 期望结果（绿） | 未转绿归属 |
|---|---|---|---|
| **D1** | `TestTopologyRouterAllowsPeerMessagingAcrossSameTier` | `subagent↔subagent` / `worker↔worker` / `dot↔dot` 按拓扑边直达收件箱，无边调用返回 `ERR_EDGE_FORBIDDEN` | `application/hub/topology_router.go` |
| **D2** | `TestTopologyBroadcastFanoutAndNoEchoInvariant` | `1→N` 扇出准确投递并受 `MaxFanoutWake` 限流；广播触发的回合再发起广播返回 `ErrEchoBroadcastForbidden` | `application/hub/topology_router.go` |
| **D3** | `TestTopologyCycleDowngradesToNotifyAtMaxHops` | A↔B 环形边达 `max_hops=4` 自动降级 `notify` 不再唤醒；对 `ended` 节点投递返回 `target_closed` 且不复活 | `application/hub/topology_router.go` |
| **D4** | `TestEgoTopologyInjectedOnStartDeltaOnInputAutoPublishOnOutput` | `on_start` 尾段含 1-hop 视图且静态前缀不变；`on_user_input` 版本未变 0 增量；`on_output` 由 Hub 自动扇出通知指针 | `application/execution/` + `application/hub/server/hostlink.go` |
| **D5** | `TestDomainNodeBreakthroughNotifiesDependentNodesAndProjectsMilestone` | 旧 `Milestones` JSON 兼容读出；`DomainNode` 切 `breakthrough` 后下游自动收到通知指针；里程碑视图无损投影 | `store/sessiontopology/` + `application/hub/` |
| **D6** | `TestUIViewLeaseSuppressesColdPushAndExpiresWithoutAck` | 冷态节点 SSE 正文帧 = 0；`view.attach` 后补播增量并推实时帧；停止 `cursor.ack` 超 TTL 后自动摘边停推 | `application/hub/view_lease.go` + `gui/bridge.go` |
| **D7** | `TestNotificationPointerConcurrentRangeReadAuthAndTrimmedError` | 10KB 日志通知头 `<256B`；多 goroutine 并发按 `[seq_from, seq_to]` 读结果一致；无边报 `ERR_EDGE_FORBIDDEN`；`<watermark` 报 `ERR_LOG_TRIMMED` | `application/hub/server/topology_rpc.go` + `backend/tool/registry/topology_tools.go` |

复跑命令（判定标准为行为满足上述规格，严禁放宽断言）：

```text
go test -v ./store/topologyroute/... ./store/sessiontopology/... -count=1
go test -v ./application/hub/... -run "TestTopology|TestDomainNode|TestUIViewLease|TestNotificationPointer" -count=1
go test -v ./application/execution/... ./backend/tool/registry/... -run "TestEgoTopology|TestTopology|TestMilestone" -count=1
go test -v ./gui/... -run "TestUIViewLease|TestWebHost|TestBridgeStop" -count=1
node --test gui/frontend/dist/*.test.mjs
```

---

## 7. 语义裁决状态（已基本锁定）

1. **广播投递与 `Mailbox`（✅ 已拍板）**：默认采用模式 A（只留言、不强行唤醒），且**新增独立 `Mailbox`（Agent 拓扑收件箱）**，与用户输入的 `pending/message queue` 彻底隔离，既不误触发新一轮 LLM 也不污染用户排队队列；仅显式声明 `wake` 时按 `max_fanout_wake` 限流唤醒。
2. **跳数上限 `max_hops = 4`（✅ 已拍板）**：来回超过 4 跳自动降级为 `notify`（仅入 `Mailbox`）并告警。
3. **UI 按需更新与前端 LRU 退订（✅ 已拍板）**：点开 `view.attach` 建链 + `cursor.ack` 回执续租；**推送更新中移出前端 LRU 淘汰队列（免淘汰），推送停止后从队尾插入 LRU，仅当被 LRU 淘汰时才 `view.detach` 退订**（浏览器崩溃则由 30s Lease TTL 自动摘边兜底）。
4. **领域模型边界与命名（✅ 已拍板：`domain_swarm`）**：
   - 严格实行「领域局域网隔离 + 唯一出口网关 + 域内子代理狂开」，退役旧 `goal_milestone`；
   - 正式命名锁定为 **`domain_swarm`（`DomainSwarm`）**，现按第 4 章 Milestone A → E 正式开工。
