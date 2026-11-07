# 会话同步协议（Attach 协议）设计方案

状态：**规划（设计冻结稿，尚未实现）**。本文描述的四批改动 B1–B4 均未落地，文中出现的
`session.attach`、`host.scene`、`TurnScene`、`backgroundRing`、`SessionCache`、`host.evicted`
等符号在代码里都还不存在；"已有"字样标注的部分才描述当前实现。实现时以本文件 §11 的批次与
红测要求为准，不得把规划写成既成事实。

## 1. 目标与范围

结论先行：**不重建任何基础设施，只补四个缺口**。Fanout 观察者模型（`../../application/hub/push.go`）、
宿主进程生命周期（`../../boot/sessiondapp/sessiond_host.go`）、LRU 驻留控制（`../../application/hub/lru.go`
与 `../../application/hub/server/lru.go`）、持久事件补读（`../../contract/hub/eventchannel.go`）、
draft 双指针（`../../application/assembly/session_draft_snapshot.go`）全部复用。

### 1.1 四批改动

| 批次 | 缺口 | 改动 |
|---|---|---|
| B1 | 补播游标偏全局 | hub `buildBacklogLocked` 补播改用 per-session 游标 `observation.Cursors[sessionID]`（当前用全局 FromCursor，补播偏全局）。**已实现**（2026-11-07，红测 `TestFanoutReconnectPerSessionCursorsReplayEachSession` 先红后绿） |
| B2 | live 事件缺 source_seq | **实施时撤销（2026-11-07 摸底结论）**：发布面事件（message.delta、turn.* 等）在产生时刻确实没有 durable 对应行——回合行落盘在 commit 步、turn 生命周期事实刻意是 volatile 看板通知（崩溃恢复靠 InflightMark，`OpenTurns` 无生产调用方）；而"先落盘后推"的 `emitFact` 路径（notices/approvals/jobs/board.changed）**已经**把 Persist 返回的 seq 随事件上行。补读/判重改由 B3 的 durable 行（`session.events` 回执自带 source_seq）承担，不需要给瞬时 live 事件补第二套坐标。原 B2 的验收并入 B3/B4 |
| B3 | Attach 原子化 | 新增 `session.attach` RPC（§4.1，协议 v23）。**sessiond 侧 `host.scene` 取消**：既有 `session.snapshot` 回执里的宿主视图（`protocol.Snapshot`）已含运行中回合（Chat/Task/Runtime/Interaction 现场），快照读取直接复用既有读面，不新增第二份现场形状。GUI `../../gui/bridge.go` resubscribe 从"先关旧订阅→拉快照→建新订阅"改为单次 Attach，旧路径留一层转发并登记删除里程碑 |
| B4 | 后台同步 | `Observation` 增 Background 名单；切走的会话降级为 durable-only 后台环（每 observer×每会话有界环，只收 `SourceSeq>0` 的行）；FE 内存 `SessionCache` 上限 8；LRU 淘汰广播 `host.evicted` 事实 → FE cache 失效 |

### 1.2 每批红测与验收判据

先红后绿是硬约束：每批必须先提交一条会失败的用例复现缺口，再实现、再绿（见根 `../../AGENTS.md` §8.7 / §9.5）。

| 批次 | 红测（先写、先失败） | 验收判据（结构性，不是"用例绿"） |
|---|---|---|
| B1 | 同一 observer 订阅两个会话，A 会话先产生事件、B 后产生；断言 B 的补播只含 B 自己的增量（当前实现会从全局游标补播偏全局，用例先红） | per-session 游标成为补播唯一判据；全局 FromCursor 在补播路径上不再出现（唯一实现位置：`buildBacklogLocked`）。**已验收**（2026-11-07） |
| B2 | **撤销**（见 §1.1 批次表：发布面事件无 durable 对应行是设计事实，`emitFact` 路径 seq 已通） | 并入 B3/B4：判重唯一判据 = `session.events` 回执自带的 `source_seq`（store 坐标），不新增第二套 |
| B3 | GUI resubscribe 触发时计数"关闭订阅/拉快照/建订阅"次数，断言 attach 语义下为单次 RPC（当前为三次阶段，先红） | **已验收（2026-11-07）**：contract v23（`contract/hub/attach.go`+方法表/版本钉）、板侧 handler（`attach_rpc.go` 四用例）、hubclient `Attach`（port.Attacher，补读行投影 `rowsOfDurableEvents`）、Bridge `sessionCursors` 游标记忆+重订阅带 `FromCursor`（红测 `TestBridgeResubscribeCarriesRememberedSessionCursor`）、`Bridge.AttachSession` 暴露渲染层、**视图快照读改走 attach**（`DriverView.snapshotLocked`，书签 (watermark,hostEpoch) 记 `bookmarks`，补读行经 boardview B12 `ExtendTail` 合并，resync=full 整份重装；红测 `TestDriverViewSnapshotUsesAttachBookmark` 等 3 条）。**前端 JS 零改动**：`loadSnapshot`→`invoke("Snapshot")`→`view.snapshotLocked` 透明走 attach，渲染层既有基线替换/去重逻辑不变——书签与缓存的 owner 是 Go 驱动（boardview 一条投影路径），不是 JS reducer（避免第二份投影实现）。**兼容台账**：`DriverView.snapshotLocked` 的 `reads.Snapshot` 回退分支（`gui/driver_deps.go:567`）待删——删除条件 = 全部生产读面具备 Attacher（hubclient v23 已具备，测试替身除外）；归零命令 = `grep -n "reads.Snapshot" gui/driver_deps.go` 不再含 `:567` 行。另两处 `reads.Snapshot`（`driverHistory` 回最新时的成功信号读、`driverSessionCatalog.SnapshotOf` 非视图会话读）是**独立读路径**，无书签语义，不在本里程碑内（是否迁 attach 由各自需要决定） |
| B4 | 切走会话后持续产生 durable 事件，断言（a）后台环只收 `SourceSeq>0` 行且不超容量；（b）LRU 淘汰后 FE 收到 `host.evicted` 且 cache 失效（当前无此路径，先红） | **已验收（2026-11-07，形态调整）**：后台同步落地为**驱动侧书签轮询**（`gui/session_background.go`：每 5s 对 ≤8 个非当前会话按书签 Attach，失败 60s 退避，书签表上界 32 LRU 裁剪；红测 `TestDriverViewBackgroundSyncAdvancesBookmarks`/`CapsTargets`）——不再做 hub 侧后台环：切回时书签已新，attach 回执只有空补读页，零渲染成本；且"驱动只记书签不缓存行"守住单一投影路径。**淘汰失效**：板侧广播已存在（`lru.go:272` 淘汰时 `{"kind":"evicted"}` board_event）；GUI 侧不专门消费——被淘汰会话的 attach 回 `resync=full`（换书签）或 `HOST_UNREACHABLE`（退避），正确性由书签路径覆盖；board_event 广播消费留待订阅模型需要它时再接（当前订阅键是会话过滤，收不到 @board 流）。装配点：`split_frontend_gui.go` 对 `View.StartBackgroundSync(ctx)` 启动，ctx 取消即停 |

### 1.3 非目标（不做清单，与架构纪律一一对应）

以下是**刻意不做**的事，每条附依据；实现时出现任何一条即视为越界：

1. **不新建 Subscriber/Mailbox Actor**：既有 `observerStream`（backlog → 有界队列 64 → gap 屏障）已经承担该职责，再造一个是第二份实现。
2. **无端到端应用层 ACK**：`sessionStream` 的 Ack 游标是 hub↔observer 通道内的投递游标，不是业务回执；本协议不新增业务级确认。
3. **无 IndexedDB/SQLite 前端持久缓存**：`SessionCache` 是 FE 内存态，易失；权威在 Store，重启后走冷加载 Attach。
4. **不加 delta_seq/delta_offset**：幂等先用既有 `item_id` 覆盖达成，不存在第二份行号语义。
5. **无 sessiond 状态通知事件**：切回时的现场（运行中回合、工具状态）用拉取式 `host.invoke` 查询 `host.scene`，不引入宿主主动推送的第三条事件流。
6. **不重写 L1/draft/messages 边界**（§1.4）。
7. **hub attach 处理不得持 `f.mu` 等 sessiond RPC**（§9.3），不因实现省事把 RPC 塞进锁内。

### 1.4 L1/draft/messages 边界判定（重要结论，不重写）

| 层 | 定位 | 失效/归并规则 |
|---|---|---|
| messages | store 权威 transcript，落盘即真 | 只追加；`session.events(after_seq)` 持久补读的事实源 |
| draft | 内存后缀 + 5s 双指针草稿（base_seq 语义） | 回合落盘 → draft 归并进 messages |
| L1 | provider 上下文前缀缓存 | messages 追加 → L1 重算；已有 seq 绑定稳定性测试 |

判据唯一 = **source_seq**：三层不各自发明"到哪了"的判定，全部以 Persist 返回并随事件上行的
source_seq 为准（B2 补齐）。B3 的 `TurnScene` 只是把 draft 双指针、InflightMark、运行中工具投影
这些**既有事实**拼成只读契约，不是第二份状态实现。

## 2. 更新后的整体架构图

```mermaid
graph TB
    subgraph FE["Frontend（GUI 进程）"]
        BR["bridge.go resubscribe<br/>改为单次 Attach [B3]"]
        SC["SessionCache 内存缓存<br/>上限 8 个会话 [B4]"]
        BGL["后台名单 Background [B4]"]
    end

    subgraph HUB["Hub（板）"]
        ATT["session.attach 处理<br/>登记→放锁→RPC→回锁校验 [B3]"]
        FAN["Fanout push.go<br/>sessionStream + observerStream（已有）"]
        CUR["observation.Cursors<br/>per-session 补播游标 [B1]"]
        RING["backgroundRing<br/>durable-only 有界环 [B4]"]
        LRUM["LRU（lru.go / server/lru.go，已有）<br/>MaxLiveHosts=4"]
        EV["host.evicted 事实广播 [B4]"]
    end

    subgraph SD["sessiond（宿主，一会话一进程，已有）"]
        HOST["sessiond_host.go<br/>upid+epoch / 心跳10s 租约30s / fencing"]
        SCENE["host.scene 只读查询<br/>TurnScene [B3]"]
        LB["live_bridge.go<br/>live 事件上行 source_seq [B2]"]
    end

    ST[("Store<br/>messages 权威 transcript<br/>session.events(after_seq)（已有）")]

    BR -->|"session.attach [B3]"| ATT
    BR -->|"后台名单 [B4]"| BGL
    BGL --> ATT
    ATT --> FAN
    CUR --> FAN
    FAN --> RING
    RING -->|"durable 批量下行 [B4]"| SC
    FAN -->|"增量 / gap / synced"| BR
    LRUM -->|"淘汰"| EV
    EV -->|"cache 失效 [B4]"| SC
    ATT -->|"host.invoke（锁外 RPC）[B3]"| SCENE
    SCENE --> HOST
    HOST --> LB
    LB -->|"live 事件 + source_seq [B2]"| FAN
    HOST -->|"Persist 落盘→seq"| ST
    ATT -->|"session.events 补读（已有）"| ST
    LRUM -->|"busy/Attached 不淘汰（已有）"| HOST
```

要点：Frontend 只通过 Application/Hub 协议消费状态；Hub 是唯一扇出点；sessiond 是唯一"现场"
持有者；Store 是唯一权威。新增能力全部以 [B3]/[B4] 标注，且都是对既有载体的扩展，不新增载体。

## 3. 核心时序图

### 3.1 冷加载 Attach（FE 无 cache 或 cache 失效）

```mermaid
sequenceDiagram
    participant FE as Frontend
    participant HUB as Hub（板）
    participant SD as sessiond 宿主
    participant ST as Store

    FE->>HUB: session.attach(session_id, after_source_seq=0, known_host_epoch=0)
    HUB->>HUB: 登记 observerStream / 后台环（持锁登记）
    HUB->>HUB: 放锁（f.mu 释放）
    HUB->>SD: host.scene（拉取式 host.invoke）
    SD->>ST: 读 transcript 稳定后缀 + draft 双指针 + InflightMark
    ST-->>SD: rows + base_seq
    SD-->>HUB: TurnScene{active, turn_id, base_seq, rows, tools[]}
    HUB->>ST: session.events(after_seq=0) 持久补读 catchup（已有通道）
    ST-->>HUB: durable 事件行
    HUB->>HUB: 回锁，校验 epoch / SeedSeq 代际，再拼接
    HUB-->>FE: SessionAttachResult{host_epoch, watermark, snapshot, catchup, resync}
    FE->>FE: 建订阅，从 watermark 起收增量，source_seq 判重
```

关键顺序：RPC（host.scene、events 补读）全部发生在 `f.mu` 之外；回锁后校验代际，
若期间宿主换班或 hub 重启抬 seq，则降级为 resync 全量，绝不拼接过期现场。

### 3.2 运行中切走（后台 durable 更新）

```mermaid
sequenceDiagram
    participant FE as Frontend
    participant HUB as Hub（板）
    participant SD as sessiond 宿主
    participant ST as Store

    Note over FE: 用户切走会话（SessionCache 保留）
    FE->>HUB: 会话列入 Observation.Background [B4]
    loop 后台运行期间
        SD->>ST: Persist 先落盘，返回 source_seq（已有语义）
        SD->>HUB: live 事件携带 source_seq（source_seq>0）[B2]
        HUB->>HUB: backgroundRing 只收 durable 行（SourceSeq>0）[B4]
        HUB-->>FE: durable-only 批量下行，FE 写 SessionCache 并推进 last_source_seq [B4]
    end
    Note over FE,HUB: 后台不推运行中现场，不触发整份刷新
```

后台环有界（每 observer×每会话一个），满了逐出最旧并记住截断点；被截断的会话切回时
`resync=true`（见 §3.3 的 else 分支）。

### 3.3 切回 Attach（cache 命中，现场盖在 cache 上）

```mermaid
sequenceDiagram
    participant FE as Frontend
    participant HUB as Hub（板）
    participant SD as sessiond 宿主

    FE->>HUB: session.attach(session_id, after_source_seq=cache.last_source_seq, known_host_epoch=cache.host_epoch)
    HUB->>SD: host.scene（锁外 RPC）
    SD-->>HUB: TurnScene（运行中现场）
    alt epoch 未变 且 后台环未截断
        HUB-->>FE: {host_epoch 相同, watermark, catchup=环内 durable 增量, resync=false}
        FE->>FE: catchup 以 item_id 覆盖合并进 cache；TurnScene 现场盖在 cache 上
    else epoch 变 / 环已截断 / unknown epoch
        HUB-->>FE: resync=true, snapshot=全量
        FE->>FE: 作废 cache，整份重建后重新建订阅
    end
```

幂等：catchup 行以 `item_id` 覆盖（非追加式合并），重复投递不产生重复行——这是"不加
delta_seq/delta_offset"的前提。

## 4. 关键接口定义

以下均为**规划中的 Go 形状**，尚未实现；稳定跨层值放 `contract/hub`，宿主内部结构放
`boot/sessiondapp`，观察者侧字段加在既有 `Observation` 上。

### 4.1 `session.attach` RPC（B3）

```go
// contract/hub（规划，尚未实现）

type SessionAttachParams struct {
    SessionID      string `json:"session_id"`
    AfterSourceSeq uint64 `json:"after_source_seq"` // FE 书签；冷加载传 0
    KnownHostEpoch uint64 `json:"known_host_epoch"` // FE 记住的换班牌；冷加载传 0
}

type SessionAttachResult struct {
    HostEpoch uint64 `json:"host_epoch"`
    Watermark uint64 `json:"watermark"` // hub 侧该会话当前最大 source_seq
    Snapshot  []ProjectionRow `json:"snapshot"` // resync=true 时非空
    Catchup   []ProjectionRow `json:"catchup"`  // 书签→watermark 的 durable 增量
    Resync    bool   `json:"resync"`
}
```

`ProjectionRow` 复用既有会话投影行 DTO（与 `session.snapshot` 相同行形状），**不新增第二份
行定义**。`Resync` 判据唯一：known_host_epoch 与现值不符、后台环已截断、或游标落在
replay ring 之外。

### 4.2 `host.scene` 只读查询（B3）

```go
// boot/sessiondapp（规划，尚未实现）；经既有 host.invoke 拉取式通道返回

type TurnScene struct {
    Active  bool        `json:"active"`
    TurnID  string      `json:"turn_id"`
    BaseSeq uint64      `json:"base_seq"` // draft 双指针 base_seq 语义（已有）
    Rows    []SceneRow  `json:"rows"`     // 内存后缀的稳定投影
    Tools   []ToolScene `json:"tools"`    // 运行中工具投影
}

type ToolScene struct {
    ItemID  string `json:"item_id"`
    Kind    string `json:"kind"`
    State   string `json:"state"` // running / done / failed
    Summary string `json:"summary"`
}
```

`TurnScene` 由 sessiond 在被查询时现场拼装（draft 双指针 + InflightMark + 工具投影），
宿主不为它维护独立状态机——它是对既有事实的只读投影。

### 4.3 `Observation` 扩展（B1 + B4）

```go
// application/hub（规划；在既有 Observation 上新增字段，不新建类型）

type Observation struct {
    // ……既有字段不变……

    // B1：per-session 补播游标，键为 sessionID。
    Cursors map[string]uint64

    // B4：后台名单。在名单内的会话降级为 durable-only：
    // 只进 backgroundRing（SourceSeq>0 的行），不触发前台全量通道。
    Background map[string]bool
}
```

### 4.4 `host.evicted` 事实帧（B4）

```go
// contract/hub（规划，尚未实现）

type HostEvictedFact struct {
    SessionID string `json:"session_id"`
    HostEpoch uint64 `json:"host_epoch"`
    Reason    string `json:"reason"` // lru_evict / shutdown
}
```

这是**事实**（fact）而非请求：LRU 已淘汰，不可拒收、无 ACK、无重试。FE 收到后作废对应
`SessionCache`；宿主已死，作废是唯一正确动作。

## 5. 核心数据结构

### 5.1 `backgroundRing`（B4，hub 侧）

```go
// application/hub（规划，尚未实现）
type backgroundRing struct {
    sessionID string
    cap       int          // 512 行，常量
    rows      []DurableRow // 仅 SourceSeq>0 的 durable 行
    oldestSeq uint64       // 环内最旧保留行的 source_seq；0 表示空
    truncated bool         // 发生过逐出，切回必须 resync
}
```

与既有结构的关系（强调复用）：

- `sessionStream`（per-session，seq 单调 + 1024 replay ring）：前台权威流，`backgroundRing`
  **不替代也不复制**它；后台环只是 observer 视角对 durable 行的降级暂存，行本体仍以
  `sessionStream` 的 seq 为准。
- `observerStream`（per-observer，backlog → 有界队列 64 → gap 屏障）：前台投递通道；
  `backgroundRing` 是它对 Background 会话的替代投递目标——同一观察者，前台会话走
  `observerStream`，后台会话走 `backgroundRing`，二者互不混流。
- 数量上限：每 observer × 每会话一个环；FE `SessionCache` 上限 8，超出即从 Background
  名单移除并丢弃对应环，内存有界。

### 5.2 `SessionCache`（B4，FE 侧）

```go
// gui（规划，尚未实现）
type SessionCache struct {
    SessionID     string
    HostEpoch     uint64
    LastSourceSeq uint64
    Rows          []CacheRow // item_id 覆盖合并，非追加
}

const maxSessionCaches = 8 // 内存缓存上限，LRU 逐出
```

FE 只信三样东西：换班牌（host_epoch）、书签（last_source_seq）、行身份（item_id）。
cache 是易失加速层，任何时候作废都只损失速度、不损失正确性。

## 6. Actor 生命周期与消息流

本协议**不新建 Actor**。三个载体及其生命周期：

| 载体 | 归属 | 生命周期 | 消息流向 |
|---|---|---|---|
| `observerStream` | hub，per-observer | 随 observer 订阅建立；gap→replay→synced 循环；订阅关闭即销毁 | hub → observer 单向；Ack 游标反向推进 |
| sessiond 进程 | 宿主，一会话一进程 | register（upid+epoch）→ 心跳 10s/租约 30s → 忙碌/空闲 → LRU 淘汰或主动关闭 | hub→宿主：invoke/deliver/fencing；宿主→hub：live 事件（B2 起 带 source_seq） |
| LRU sweep | hub | 周期扫描；busy/Attached 会话不淘汰；超过 MaxLiveHosts=4 淘汰最久未用 | 淘汰动作 → 广播 `host.evicted` 事实 [B4] |

### 6.1 `observerStream` 状态机

```mermaid
stateDiagram-v2
    [*] --> Backfilling: observer 订阅 / attach 成功
    Backfilling --> Streaming: backlog 重放完成，发 synced
    Streaming --> Gapped: 队列满 queue_full
    Streaming --> Gapped: replay_truncated（后台环截断 [B4] / ring 不足）
    Gapped --> Replaying: 观察 ack 推进游标，hub 发 replay
    Replaying --> Streaming: 重放追平，再发 synced
    Gapped --> Closed: 会话终结 / observer 主动断开（resubscribe 旧路径 [B3]）
    Streaming --> Closed
    Closed --> [*]
```

语义沿用既有 push.go：gap 帧是屏障，Gapped 状态下不投增量、只等游标推进后整体重放；
`replay_truncated`（B4 后台环截断也归入此类语义）意味着本地暂存已不完整，观察方只能
resync。本协议不改这台状态机，只改变它的输入来源（B1 游标、B4 后台降级）。

## 7. 故障恢复流程

| 故障 | 表现 | 恢复路径 | 依据 |
|---|---|---|---|
| sessiond 崩溃 | 心跳停止，租约 30s 到期 | hub 判定宿主死亡；FE 下次 attach 时 known_host_epoch 与新宿主不符 → `resync=true` 全量重建；后台环按 sessionID 重建 | `../../boot/sessiondapp/sessiond_host.go` register upid+epoch、租约语义 |
| 旧宿主复活（脑裂） | 旧进程带着旧 epoch 发事件/写请求 | fencing：`ErrLeaseRevoked` / `EPOCH_STALE` 拒绝旧 epoch 的一切写与发布；hub 不接受旧 epoch 的 live 事件 | sessiond_host.go 既有 fencing 判据 |
| hub 重启 | observer 断线，seq 基线丢失 | 重启后 SeedSeq 抬高 seq 基线，避免新旧 seq 混淆；FE 重连后统一走 attach，watermark/epoch 变化驱动 catchup 或 resync | push.go SeedSeq（已有） |
| FE 断线重连 | observerStream 进入 Gapped | 重连后 ack 推进游标 → replay → synced；后台名单（Background）随 observer 重注册重建 | observerStream gap 屏障语义（已有）+ B4 名单重建 |
| LRU 淘汰后台会话 | 切走的会话（无前台 observer、非 busy）被 sweep 淘汰 | 广播 `host.evicted` 事实 → FE 作废 SessionCache；用户切回时走冷加载 Attach（§3.1） | LRU busy/Attached 不淘汰（已有）+ B4 事实帧 |
| 宿主未就绪（attach 时 host.scene 失败） | attach 的 RPC 在锁外超时/失败 | attach 不挂死（锁外）；返回降级结果：仅 durable snapshot/catchup + 现场 unknown，FE 呈现"现场核对中"的明确 loading 态，不静默吞错；不引入宿主状态推送事件，仍靠拉取式重试 | §1.3 第 5 条（无 sessiond 状态通知事件）+ §9.3 锁纪律 |

统一恢复原则：**正确性靠书签+换班牌判定，完整性靠 resync 兜底，速度靠 cache 加速**。
任何判据不确定（epoch 不符、环截断、宿主无响应）都降级为 resync，绝不猜。

## 8. 寓言：剧场提词间

> （前作讲的是客栈账房；这一篇换到剧场。元素↔术语对照表见文末。）

大剧院的后台有一排**提词间**，每出戏独占一间。提词间里坐着提词员，手边摊着**场记本**：
台上说过的每一句台词，一行一行编号记下，页码连续，永不撕页——场记本是唯一算数的记录，
谁也不许拿自己的小抄跟它顶嘴。

前台有一块**提词屏**给候场的观众看。观众第一次入座，调度台不会让他从头翻场记本，而是
走一趟"领看"手续：先请提词员写一张**场卡**——现在台上正演到哪一场哪一句、哪些道具还
在台上转着；再把场记本里已经定稿的部分誊一份给他。观众拿着这份"定稿+场卡"坐下，之后
台上一有新词，提词间的托盘就往屏幕上添一行。

托盘不大。观众离席去看别的戏时，他可以**不退订**：留一个小托盘挂在提词间门口，只在
场记本上落了笔的行才往上抄——台上还没落笔的即兴、排练中的走位，一概不抄。小托盘满了
就腾最旧的，腾过就在托盘上贴一张"有删节"的纸条。

观众回来看这出戏时，不必重来一遍。他递上两样东西：一张**书签**（我小抄抄到第几行了）
和一块**换班牌**的拓片（我记得这间提词间是第几班在值）。调度台核对三件事：

- **同一班，书签之后的行小托盘上还有**——好办：托盘增量递过去，提词员重写一张场卡，
  观众把场卡**盖**在自己的小抄上，继续看。盖上去的内容以场卡为准，重复的行以行号认领，
  誊两遍也只算一行。
- **换了班**（提词间歇业后重新开张，门口的铜牌换了号）——观众小抄里的现场描述不可信，
  但定稿部分仍然算数（场记本没变）。调度台只把新的定稿增量和新场卡给他。
- **托盘上贴着"有删节"**，或者观众报不出班次——不赌运气，直接递一本**装订好的全本**，
  让他从头看起。

最后一条规矩是给调度台自己的：核对托盘时**不许攥着整个调度台的账本不放**。递托盘、
等提词员写场卡都是慢功夫，攥着账本干等，全场所有戏的添行都得排队。正确姿势是：先在
账本上记一笔"这个观众挂了个小托盘"，把账本合上，慢功夫慢慢做，做完了再翻开账本核对
班次没变，才把东西递出去。

### 寓言元素 ↔ 系统术语对照

| 寓言元素 | 系统术语 |
|---|---|
| 提词间（一间戏一间） | sessiond 宿主进程，一会话一进程 |
| 换班牌 / 班次 | host_epoch（register 带 upid+epoch；fencing 判据） |
| 场记本 | Store 权威 transcript（messages） |
| 台词行号 | source_seq（B2 起 live 事件上行，判据唯一） |
| 场卡（演到哪、道具在哪） | TurnScene / host.scene（draft 双指针 + InflightMark + 工具投影） |
| 领看手续 | session.attach（B3） |
| 书签 | after_source_seq / SessionCache.LastSourceSeq |
| 小托盘（后台，只抄已落笔的行） | backgroundRing（durable-only，SourceSeq>0）[B4] |
| "有删节"纸条 | replay_truncated / ring 截断 → resync |
| 大托盘（前台添行） | observerStream（backlog → 有界队列 64 → gap 屏障） |
| 添行排队 / 队满贴条 | gap 帧（queue_full）→ replay → synced |
| 装订全本 | snapshot / resync=true |
| 提词间歇业告示 | host.evicted 事实帧（B4） |
| 调度台账本 | hub `f.mu`（§9.3：RPC 必须在锁外） |
| 行号认领、誊两遍只算一行 | item_id 覆盖合并（幂等，不加 delta_seq/delta_offset） |

## 9. 性能热点分析

### 9.1 写热点：本协议为什么不写盘

本协议新增的持久化写入为零。`SessionCache` 是 FE 内存（易失），`backgroundRing` 是 hub
内存（易失），`TurnScene` 是宿主现场拼装的只读投影。权威仍然只有一份：Store transcript。
唯一新增的"写"是既有 Persist 路径上把返回的 seq 塞进事件（B2），一个字段赋值，不产生
第二落盘点。写放大的老路（每个观察者一份持久缓存、每次切换写一次快照）被刻意避开。

### 9.2 读热点：attach 快照与后台环内存

- **TurnScene**：只含当前回合的内存后缀（draft 双指针已把稳定部分归并），行数与"运行中
  回合"同阶，不是全量 transcript；工具投影只有运行中条目。
- **catchup**：上限是后台环容量 512 行/会话；超过即截断转 resync，不会无界增长。
- **后台环内存估算**：FE `SessionCache` 上限 8 会话 × 每会话 512 行 × 平均行大小（含
  JSON 冗余按 2 KB 保守估计）≈ **8 MB** 量级；hub 侧 backgroundRing 与 observer 数同阶，
  同样有界。上限 8 之外的会话直接逐出 cache 并移出后台名单，不进入估算。
- **snapshot（resync 路径）**：与现有 `session.snapshot` 同价，不是新增读面；发生频率被
  cache 命中压到最低。

### 9.3 锁热点：f.mu 持有窗口与 lane 锁

- hub attach 的**锁内动作只有**：登记 observerStream/后台环、回锁后的代际校验与指针拼接。
- **host.scene 与 events 补读必须发生在 `f.mu` 之外**：sessiond RPC 是毫秒级到超时级的
  慢操作，而 `f.mu` 保护的是全部会话的扇出路径；锁内等 RPC 等于把一个会话的 attach 延迟
  转嫁成所有会话的添行停顿。正确顺序固定为：**持锁登记 → 放锁 → RPC → 回锁校验代际 →
  拼接**；校验失败降级 resync，不重试拼接。
- lane 锁（per-session stream 锁）粒度不变：B1/B4 只改往 lane 里放什么，不改锁的边界；
  后台环挂在 observer 侧，不新增跨 lane 的共享锁。
- 广播放大：每事件 × 每订阅者一次复制是既有 Fanout 的固有成本，本协议不减少也不放大它；
  B4 的贡献是让后台会话的行**不进前台队列**，把前台队列的 64 槽留给真正在看的会话，
  间接降低 queue_full→replay 的重放放大。

### 9.4 与既有探针指标的对应

探针基线见 `../../application/hub/server/live_event_probe.go` 的 ev/inc/刷 三类计数。
本协议的目标份额：**"整份刷新"从每回合约 179 次降到 attach 时 1 次**。对应关系：

| 探针 | 含义 | 预期变化 |
|---|---|---|
| ev | live 事件上行 | B2 后每事件携带 source_seq，计数不变、语义变准 |
| inc | 增量投递 | B4 后后台会话不再挤占前台增量通道，前台 inc 更连续 |
| 刷 | 整份刷新 | 主要收益项：运行期从"每回合反复整刷"收敛为"仅 attach 时 1 次 + resync 兜底" |

验收时以该探针对比改动前后在同一剧本下的三计数，作为 §1.2 验收判据之外的量化旁证。

## 10. 用户接受度分析

### 10.1 可感知的改善（改动前 → 改动后）

| 维度 | 改动前 | 改动后 |
|---|---|---|
| 重复内容 | 整份刷新与增量混流，回合内反复出现重复行 | source_seq + item_id 判重唯一，重复消失 |
| 切换会话 | 切走再切回要重新拉全量，切换瞬间丢上下文 | cache 命中时秒回，现场盖在 cache 上，不丢 |
| 长回合实时性 | 运行中回合的中间状态刷新不连续 | TurnScene 现场卡明确呈现运行中回合与工具状态 |
| loading 状态 | "先关旧订阅→拉快照→建新订阅"三段式，中间态模糊 | 单次 attach，loading 有明确语义（现场核对中 / 全量重建中） |

### 10.2 用户可能不接受 / 需要过渡的点与缓解

| 关注点 | 缓解话术 / 开关建议 |
|---|---|
| 协议字段增加（attach 参数/结果、TurnScene） | 全部是**新增只读契约**，不改既有字段；旧订阅路径在 B3 保留一层转发，行为逐字兼容，删除有里程碑 |
| 旧 resubscribe 路径删除后行为变化 | 删除前先归零验证（旧路径调用计数为 0），并在 release note 中说明"切换更快"是同一改动的正面面；必要时给一个回退 flag |
| 后台同步的内存代价（约 8 MB 量级） | 上限 8 会话硬编码为常量并可通过设置收敛；对低内存设备可把后台名单做成可关的开关（关掉即回到"切走即断"旧行为） |
| cache 作废后偶发整份加载（epoch 变/环截断/LRU 淘汰） | 话术：这是"安全优先"的一次性成本，且带明确 loading 态；可通过把 MaxLiveHosts 与 cache 上限对齐、减少无谓淘汰来降低发生频率 |

## 10.5 会话删除管理与通知链路（已实现，2026-11-07）

### 架构描述

**设计决策（用户裁定）**：会话删除是**管理操作**，不是会话事实——不为它唤醒
sessiond（为一个删除拉起整个宿主进程是凭空的性能热点）。职责重划：

```text
删除 = 三步，全部 hub 侧或既有机制，零新增进程：
  ① 运行中会话：invokeOwner（宿主清进程内状态与存储目录）
     → evict（drain/kill 那个再无用的 sessiond）；busy（回合在跑）显式拒绝
  ② 休眠会话：SessionDataDeleter（hub 新窄端口）→ Router.DeleteWorkspace
     按 project 作用域删会话目录（与子会话回收同一套机器，不另写第二份）
  ③ MemoryIndex.Remove（索引行移除）+ @board 广播 {kind:"deleted"}
```

**通知链路**（所有前端收敛，不只发起删除的那一个）：

```mermaid
sequenceDiagram
    participant FE1 as 前端 1（发起删除）
    participant HUB as Hub
    participant BOARD as @board 保留流
    participant FE2 as 前端 2（旁观）
    FE1->>HUB: session.delete(sid)
    HUB->>HUB: ①运行中? owner清理+evict / 休眠? deleter直删
    HUB->>HUB: ②Index.Remove
    HUB->>BOARD: board_event {kind:"deleted", session_id}
    BOARD-->>FE1: board.event（旁路，不进会话水位）
    BOARD-->>FE2: board.event
    FE1->>FE1: 目录刷新 → 会话条目消失
    FE2->>FE2: 目录刷新 → 会话条目消失
    FE1->>FE1: 本地缓存清理（sessionCursors / 书签）
    FE2->>FE2: 本地缓存清理（同）
```

**缓存清理的三层联动**（"删掉会话 = 它的所有派生缓存一起退场"）：

| 层 | 缓存 | 清理时机与机制 |
|---|---|---|
| hub | 索引行 | `Index.Remove`（删除流程内）；fanout lane 残留无害（无订阅者即无投递） |
| GUI Go | `sessionCursors`（推送游标） | relay 收到 `board.event(deleted)` 即删（@board 流特判，不落会话漂移检查） |
| GUI Go | `DriverView.bookmarks`（后台同步书签） | attach 回 `SESSION_NOT_FOUND`（`port.ErrAttachSessionNotFound` 哨兵）即删——前台误访问与后台轮询两条路都收敛 |
| sessiond | 全部内存态（视图/L1/draft） | 进程被淘汰即消失，无残留 |

**board.event 旁路纪律**：@board 流的 seq 是独立坐标轴——前端处理它时**不进**
`lastEventSeq`/overlay/ack 会话水位；relay 特判它在会话漂移检查之前（否则每次
板级事件都会误触发重订阅）。

### 产品描述

**用户可感知的变化**：

| 场景 | 改动前 | 改动后 |
|---|---|---|
| 删除一个休眠会话 | 点删除 → 15s 超时报错（唤醒 sessiond 20s > 客户端 15s），**删不掉** | **秒删**：hub 直删存储 + 索引，零进程拉起 |
| 删除一个运行中会话 | 同样超时 | 回合在跑 → 明确提示"会话忙"；空闲 → 删除 + 宿主进程随之退出 |
| 多前端同时在线 | 只有发起删除的前端知道 | **所有前端**的会话条目同步消失（board.event 广播） |
| 删除后的本地缓存 | 游标/书签残留，后台轮询对着不存在的会话永久退避 | 三层缓存联动清理，零残留轮询 |

**消息重复修复的产品面**（同批交付，`9f7dcb8a`）：输出完成时刻的回答重复、
loading 时刻的用户输入重复——根因是 raw 路径（无 message.added）的持久行与
流式草稿在身份/空白上漂移，前端收敛层按**规范化内容网**（空白折叠 + 回合
基线排除）收回流式行、按内容回收空闲态的陈旧 pending。组件级归因测试
（`TestHostTurnAssistantContentDeliveredOnce`）钉住：sessiond 事件流单身份、
hub 纯扇出——重复只可能出在 GUI 收敛层，且有回归屏障。

## 11. 实施批次与验证

顺序与依赖：**B1 → B2 → B3 → B4**。B1 是 B3 catchup 判准的前提（游标先准，补播才有意义）；
B2 是 B3/B4 幂等与判重的前提（source_seq 先唯一，attach 合并与 cache 合并才可信）；
B3 依赖 B1+B2；B4 依赖 B3（attach 返回的 host_epoch/watermark 是 cache 的字段来源）。
每批先红后绿（§1.2），一批未验收不启动下一批。

| 批次 | 测试命令（Windows 本地，`CGO_ENABLED=0` 时不声称 race） |
|---|---|
| B1 | `go test ./application/hub/... -count=1` |
| B2 | `go test ./boot/sessiondapp/... -count=1` |
| B3 | `go test ./contract/hub/... ./application/hub/... ./boot/sessiondapp/... ./gui/... -count=1` |
| B4 | `go test ./application/hub/... ./gui/... -count=1` |
| 每批收尾 | `gofmt -l .` → `go build ./...` → `go vet ./...` → `go test ./... -count=1 -timeout=120s` → `go test ./test/ -count=1` |

依赖方向自查（交付证据要求）：`contract/hub` 新增 DTO 不 import 任何实现层；`boot/sessiondapp`
实现 `TurnScene` 但不 import hub；`application/hub` 持 observer 侧结构；`gui` 只经
Application/协议面消费 `SessionAttachResult` 与 `host.evicted`——与根 `../../AGENTS.md`
§1、§8 的边界一致。B3 中旧 resubscribe 路径的转发层在兼容台账登记旧面、新面、调用方、
删除里程碑与归零命令，归零后删除。
