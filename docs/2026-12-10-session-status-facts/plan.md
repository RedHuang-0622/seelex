# 会话状态事实：hub 成为唯一 owner 并广播到前端（F4）

创建：2026-12-10
状态：**已实现（2026-12-11）**。前置工作包：[`../2026-12-10-session-status-indicator/plan.md`](../2026-12-10-session-status-indicator/plan.md)
的 M1（前端状态点）与 M2（未读/失败事实）已落地；本文件只改 M2 的**所有权与传输**，
不重写判据。红→绿证据与改动面见本文件 §4/§6 与交付说明。

用户裁决（本文件的判据来源）：**hub 做状态事实的 management/owner，广播到前端**。
目标是让后台会话的绿点（已完成未读）/ 红点（模型原因失败）真正出现，并让所有显示面
（GUI、TUI、其它观察者）拿到同一份权威事实。

## 0 工程纪律

1. **契约先行**：先改 `contract/hub`（新增可选字段与宿主事件 kind）、`application/hub`
   （新增账本端口）与红测，再改生产实现。wire 变更一律 `omitempty` / 可选，旧驱动忽略未知
   字段，旧 hub 忽略未知事件 kind。
2. **先红后绿**：本文件 §4 的 7 条红测必须先跑到失败（行为级失败；纯缺字段导致的编译失败不算
   红测证据），再实现、再绿。禁止改测试迁就实现，禁止放宽门禁。
3. **单一实现**：未读/失败的**转换判据**只允许一份，仍在 `store/sessionstatus.Table.NoteChat`；
   本批只把它的**调用者**从每个 sessiond 改成 hub。禁止在 hub、driver、frontend 各写一份
   "跑完了没有"或"算不算模型失败"的判据。
4. **单一写者**：`store/sessionstatus` 的 `NewTable` + `Flush`（写盘）只允许在 `boot/hubapp`
   装配；`boot/sessiondapp` 不得再构造账本、不得写 `session-status.jsonl`。结构门禁钉住
   （§4-3）。
5. **删除顺序**：先让 hub 装配账本并回填 `session.list`（新路径可读），再切 sessiond 为
   "只上报"，最后删 sessiond 的本地账本装配与 `Facts` 兜底。每步可独立回退。
6. **备份/数据**：本批不删除、不移动任何用户数据。`session-status.jsonl` 的路径与格式不变
   （`<store>/session-status.jsonl`），hub 启动时读回同一份文件；滚动升级期间新旧进程可能同时
   写该文件（见 §3 缺陷 D5 的兼容说明）。
7. **commit 边界**：不 commit、不 push。改动面限定见 §1-⑥。
8. **迁移与告警**：新增宿主事件 kind 不在旧 hub 的 `IsHostEventKind` 词表内，但
   `host.event.publish` 的传输校验只要求 kind 非空 + payload 为合法 JSON，所以新 sessiond
   → 旧 hub 不会断连：旧 hub 把它当普通 live 事件扇出（前端最多多一次整份刷新）。旧
   sessiond → 新 hub：hub 不收到上报，`session.list` 的行只带**账本里已有的持久事实**
   （hub 启动时读回），不会为无事实的会话伪造绿/红点；代价是旧 sessiond 在 hub 启动之后
   的新转换（打开清未读、重试清红）hub 看不到，直到 sessiond 升级。该限制写入 release notes。
   前端兼容规则（实现时定谳）：新 hub 的行**总是**同时产出四格，所以 `status` 在场即
   "这一行来自会算状态事实的板"，缺省的 `unread`/`failure_kind` 是真空值（显式清旧值）；
   没有 `status` 的旧行只提交它带来的格（保留实时合并值）。这条规则在
   `session-status.js:writeRows` 一处实现，用例 `后台会话：重试后的目录行...` 钉住。

## 1 灵感 + 模型

### ① 外部灵感

| 来源 | 抄哪一条 |
|---|---|
| VS Code 的 window/state service | 每个窗口只**观察**状态，状态由主进程（owner）持有并广播；观察者不各自落盘 |
| Kubernetes 的 informer + watch | 单一写入方（apiserver/etcd）持久化，客户端只收 watch 事件后重读列表 |
| Slack 的 unread/failed 标记 | 标记是**服务端**事实（跨设备一致），不是某个客户端的本地缓存 |
| 本仓 `application/hub` 的 index/residency | 板侧已有"派生观察面只在返回值上并、不写索引"的范式（`enrich`/`busy_reasons`） |

### ② 目标领域模型（愿景）

会话状态事实是一个**跨项目、进程级**的观察面聚合：

```text
SessionStatusFacts（每会话一格）
  unread        bool    # 真终态转换（running → idle）且观察时刻不是视图会话
  failure_kind  string  # 同一终态转换上的"模型原因"分类（空 = 没有）
  running       bool    # 运行期事实，只用于识别转换；不落盘
```

它的 owner 是**控制板**（hub 进程），不是每个会话宿主进程：

- sessiond 是**观察者**：它知道 ChatState 的 `running` / `error`、知道该会话此刻是不是自己的
  视图会话，于是把"观察到的事实"上报；
- hub 是**唯一写者与 owner**：它持有全局账本（`store/sessionstatus`）、执行唯一的转换判据、
  串行落盘、把事实并进 `session.list` 的行，并广播"目录变了"；
- 前端是**纯消费者**：只读 `session.list` 行（`status` / `approval_count` / `unread` /
  `failure_kind`），颜色判据仍只有 `session-status.js` 的 `deriveSessionTone`。

愿景：切到别处、甚至重启 GUI 之后，侧栏仍能正确显示"哪个会话跑完了我没看""哪个会话是模型
挂了"；后台会话的转换不需要用户点开它。

### ③ 需要达到的效果（可验收）

1. 后台会话 A：`running → idle`（观察时刻不是视图会话）→ hub 账本 `unread=true` →
   `session.list` 行带 `unread` → 侧栏绿点。
2. 后台会话 B：`running → idle` 且 `failure_kind=timeout` → 红点；用户重试（`running=true`）
   → 红点立刻消失。
3. 用户打开会话 A → 绿点消失，红点（若有）保留。
4. 删除会话 → 账本行删除（墓碑），任何界面不再显示该行的点。
5. hub 重启 → 从 `session-status.jsonl` 读回未读/失败事实，绿/红点在重启后仍在。
6. 全仓只有一个进程写 `session-status.jsonl`（hub）。
7. 旧 sessiond（不上报）时，没有事实的会话行不带 `unread`/`failure_kind`；前端退化为灰点，
   不伪造。

### ④ 伪代码

```text
# sessiond（观察者；每个 chat 状态变化一次，锁外）
syncSessionStatus(sessionID, chat):
    failure = (not chat.running and chat.error != "") ? ModelFailureKind(chat.error) : ""
    publish_host_event("session.status", {running: chat.running,
                                          active: isViewSession(sessionID),
                                          failure_kind: failure})

# user opens session
markSessionStatusViewed(sessionID):
    publish_host_event("session.status.viewed", {})

# user deletes session（sessiond 侧）
forgetSessionStatus(sessionID):
    publish_host_event("session.status.forget", {})

# hub 收到 host.event.publish：先消费状态事实，再把其余事件放进 live lane
apply_session_status_facts(host_session_id, events):
    changed = false
    for e in events:
        if e.kind == "session.status":
            obs = decode(e.payload)
            changed |= ledger.NoteChat(host_session_id, obs.running, obs.active, obs.failure_kind)
        elif e.kind == "session.status.viewed":
            changed |= ledger.MarkViewed(host_session_id)
        elif e.kind == "session.status.forget":
            changed |= ledger.Forget(host_session_id)
        else:
            forwarded.append(e)
    if changed:
        ledger.Flush()                       # 单写者、串行落盘；失败保留待落表
        schedule_broadcast(host_session_id)  # 合并窗口内的同一会话，推 @board 一条 sessions.changed

# session.list（读面）
for entry in index.list():
    entry = enrich(entry)                    # existing: busy reasons
    entry.status = approval_count > 0 ? awaiting_approval
                 : turn_active        ? running
                 : idle
    entry.approval_count = residency.ApprovalCount(entry.id)
    if ledger.Facts(entry.id): entry.unread, entry.failure_kind = ...
    return entry

# 前端
on board.event payload.kind == "sessions.changed":
    refresh(scroll=false)                    # 重拉权威快照；session.list 行已带事实
```

`NoteChat` 判据（不新写，逐字沿用 `store/sessionstatus`）：

| 观察 | 效果 |
|---|---|
| `running = true` | 立刻清 `failure_kind`（用户重试 / 又发一条） |
| `running → idle` 且 `active = false` | `unread = true` |
| `running → idle` 且 `active = true` | 不标未读（人就在看它） |
| 首次观察到空闲（冷启动 / 刚打开） | 只对齐已有失败事实，不凭它标未读 |

### ⑤ 设计模式

| 模式 | 解决什么问题 |
|---|---|
| 单一写者 / single-writer aggregate | 消除多 sessiond 并发写同一 JSONL；账本只有一个 owner，判据只有一处 |
| 观察者上报（observer report）+ owner 决策 | sessiond 只报"我观察到什么"，不自行落盘、不自行判"该不该绿"；判据留在 owner |
| 事件 + 重读（event → re-read list） | 广播只表达"目录变了"，前端重读权威 `session.list`；不把事实复制进广播载荷，避免第二条事实通道 |
| 派生观察面（read-time enrichment） | 状态事实只在 `session.list`/`board.state` 的返回值上并，不写回索引行（与既有 `enrich` 同范式） |
| 合并窗口（coalescing broadcast） | 同一会话在一个窗口内的多次转换只广播一次，避免刷新风暴 |
| 可选字段 + 未知事件忽略 | 新旧进程任意组合都能工作；缺字段 = 灰点，不伪造 |

### ⑥ 需要改动的文件

| 层 | 文件 | 动作 |
|---|---|---|
| 契约（wire） | `contract/hub/board.go` | `SessionEntry` 增可选 `status` / `approval_count` / `unread` / `failure_kind` |
| 契约（host 事件） | `contract/hub/hostevents.go` | 新增 `session.status` / `session.status.viewed` / `session.status.forget` 三个 kind + 观察载荷 |
| 契约（应用端口） | `application/hub/units.go` | `SessionResidency` 增 `ApprovalCount`；新增 `SessionStatusLedger` 端口 |
| 账本机制 | `store/sessionstatus/table.go` | 文件名常量、`Facts` 投影、`Forget` 幂等化 |
| 板侧驻留 | `application/hub/units/sessionunit/residency.go` | `ApprovalCount` 实现（内存 + 持久身份的并集） |
| 板侧服务 | `application/hub/server/{server.go,lease.go,methods.go,session_lifecycle_rpc.go}` + 新 `session_status_facts.go` | 消费状态事实、并进 `session.list`/`board.state`、删除即墓碑、合并广播 |
| 板侧装配 | `boot/hubapp/hub.go` | 构造并 `Load` 账本（唯一写者）；注入 server |
| 宿主上报 | `boot/sessiondapp/{session_status_ports.go,live_bridge.go,application.go}` | 删除本地账本装配；改为主播上报 |
| 驱动端口 | `driver/port/port.go`、`driver/hubclient/{client.go,session.go}` | `SessionSummary` 增事实字段；`summaryOf` 成为唯一映射 |
| GUI 驱动 | `gui/driver_deps.go` | `ListSessions` 真实映射（不再留零） |
| 前端 | `gui/frontend/dist/app.js` | `onBoardEvent` 认 `sessions.changed` → `refresh({scroll:false})` |
| 测试 | 见 §4 | 红→绿 |
| 文档 | `store/sessionstatus/README.md`、`boot/hubapp/README.md`、`boot/sessiondapp/README.md`、`application/hub/server/README.md`、`gui/README.md`（按需要） | owner 与数据流同步 |

## 2 调研依据与架构

### 2.1 现有条款摘要（本批直接引用）

- `AGENTS.md` §8-3：「一份判据 = 一处函数」。`NoteChat` 的转换判据只能有一份，本批不复制到
  hub；hub 直接调用同一份 `Table` 方法。
- `AGENTS.md` §10-6：「跨领域事务归应用层」。账本的持久化机制留在 `store/sessionstatus`；
  "什么时候观察"属于 sessiond 会话域；"事实如何投影到目录"属于 hub 传输域。
- `AGENTS.md` §1：`gui/` 只消费 Application/契约 DTO；前端不推断状态。
- 既有 `application/hub/server/lru.go` 的 `enrich`：Busy/Pin 理由只在返回值上并、不写索引行。
  状态事实沿用同一范式。

### 2.2 包级架构

```mermaid
graph LR
    subgraph sessiond["sessiond（会话宿主，每个会话一进程）"]
        APP["application/assembly<br/>publishChatStateFor"]
        PORT["boot/sessiondapp<br/>SessionStatusPorts（上报）"]
        LB["LiveBridge<br/>host.event.publish"]
        APP --> PORT --> LB
    end

    subgraph hubprocess["hub（控制板，单进程、单实例锁）"]
        HS["application/hub/server<br/>handleHostEventPublish"]
        LEDGER["store/sessionstatus.Table<br/>唯一写者 + 判据"]
        RES["sessionunit.Residency<br/>ApprovalCount"]
        LIST["session.list / board.state<br/>read-time enrichment"]
        BC["status broadcast<br/>合并窗口 → @board"]
        HS --> LEDGER
        HS --> BC
        LIST --> LEDGER
        LIST --> RES
    end

    subgraph frontends["前端"]
        HC["driver/hubclient"]
        DD["gui/driver_deps.go"]
        FE["gui/frontend/dist<br/>session-status.js + app.js"]
        HC --> DD --> FE
    end

    LB -- "host.event.publish(session.status)" --> HS
    LEDGER -- "session-status.jsonl" --> DISK[(数据根)]
    BC -- "board.event {kind:sessions.changed}" --> HC
    LIST -- "session.list rows" --> HC
```

依赖方向：`sessiondapp → contract/hub`；`hub/server → application/hub + contract/hub`；
`hubapp → store/sessionstatus`（装配）；`store/sessionstatus` 不 import 任何上层；
`driver/hubclient → contract/hub + driver/port`；`gui → driver/port + contract/protocol`。

### 2.3 数据流 / 时序

```mermaid
sequenceDiagram
    participant SD as sessiond
    participant HUB as hub/server
    participant L as sessionstatus.Table
    participant OBS as observer(GUI)
    participant GUI as 前端

    SD->>HUB: host.event.publish(upid, [{kind:"session.status", payload:{running:false, active:false, failure_kind:"timeout"}}])
    HUB->>HUB: fenceWrite（写权判定，沿用）
    HUB->>L: NoteChat(upid.session_id, false, false, "timeout")
    L-->>HUB: changed=true
    HUB->>L: Flush()（单写者追加 + sync）
    HUB->>HUB: scheduleStatusBroadcast(session_id)（合并窗口）
    Note over HUB: 其余事件才进 live lane；状态事实不进 lane
    HUB-->>OBS: board.event {kind:"sessions.changed", session_ids:[...]}（@board 流）
    OBS-->>GUI: protocol.Event(kind=board.event)
    GUI->>HUB: ViewSnapshot → session.list
    HUB->>L: Facts(session_id)
    HUB-->>GUI: SessionEntry{status:"idle", unread:true, failure_kind:"timeout", ...}
    GUI->>GUI: deriveSessionTone → 红点
```

判定发生点只有两处，且互不重叠：**转换判据**在 `Table.NoteChat`（hub 调用），
**颜色判据**在 `session-status.js:deriveSessionTone`（前端）。

## 3 现状与缺陷

### 3.1 现状结构

- `application/assembly/service_session_status.go` 的 `syncSessionStatus` 在
  `publishChatStateFor` 里调用 `NoteChat`，随后 `Flush`；`markSessionStatusViewed` /
  `forgetSessionStatus` 同样直接写本地账本。
- `boot/sessiondapp/session_status_ports.go` 的 `NewSessionStatusPorts(storePath)` 为**每个
  sessiond 进程**构造一份 `sessionstatus.NewTable(path)` 并 `Load`、写同一个
  `<store>/session-status.jsonl`。
- `enrichSessionStatusFacts` 只把事实并进 sessiond 自己的 `View.Sessions`（`session.snapshot`
  的目录段）。split 形态下 GUI 的目录来自 hub `session.list`，那里没有这两格。
- `gui/driver_deps.go:ListSessions` 只填 `ID/Name/UpdatedAt`（注释明说 Status/
  ApprovalCount/TokenCount/Resident 留零）。
- hub `session.list` 只返回索引行 + busy/pin 理由；hub 不读 `session-status.jsonl`。

### 3.2 缺陷表

| 编号 | 现象 | 根因（现状） | 能证明它的红测 |
|---|---|---|---|
| D1 | 后台会话跑完/失败后，侧栏永远没有绿点/红点 | hub `session.list` 行没有 `unread`/`failure_kind`；`driver_deps.go` 留零 | §4-1、§4-4 |
| D2 | 后台会话的运行/待批事实也不出现 | hub 行没有 `status`/`approval_count`，driver 留零 | §4-1、§4-4 |
| D3 | 同一份 JSONL 被 N 个 sessiond 并发写 | `boot/sessiondapp/session_status_ports.go:33` 每进程 `NewTable` + `Flush` | §4-3（结构门禁） |
| D4 | hub 重启后绿/红点需要重新"跑一轮"才回来 | hub 从不 `Load` 账本 | §4-2 |
| D5 | 删除会话后，其他进程/重启后的账本仍可能显示该行 | 只有执行删除的那个 sessiond `Forget`；hub 删除路径不知道账本 | §4-7 |
| D6 | 事实变化不通知显示面（后台会话） | `publishSessionStateChanged` 只发 sessiond 进程内 `sessions.changed`，且不在 `forwardApplicationEventKind` 白名单 → 到不了 hub/GUI | §4-1（广播一次） |
| D7 | 旧 sessiond 组合下前端可能伪造状态 | 无（当前根本没事实）；但改造时若在 driver 兜底填 "idle" 就会伪造 | §4-6（旧组合灰点） |

### 3.3 缺陷与用例的对应

- D1/D2/D6 → hub 服务端用例（`application/hub/server`）+ driver 映射用例 + 前端行 tone 用例。
- D3/D4/D5 → `e2e` 结构门禁 + `store/sessionstatus` 持久化用例 + hub 服务端墓碑用例。
- D7 → hub 服务端"未上报"用例（行不带事实；不出现 `unread`/`failure_kind`）。

## 4 里程碑与测试

### 4.1 里程碑

| 里程碑 | 内容 | 验收门（不通过不进下一步） |
|---|---|---|
| **M1 契约** | `contract/hub` 可选字段 + 三个宿主事件 kind + 观察载荷；`application/hub` 账本端口 + `ApprovalCount` | `go build ./...`；契约字段为零时 JSON 与现状逐字相同（omitempty） |
| **M2 红测** | 新增 §4.2 全部用例 | 7 条红测全部失败且失败原因是**行为**而不是编译缺字段；贴原文 |
| **M3 hub 唯一 owner** | hubapp 构造/`Load` 账本；hub 消费状态事件、`Flush`、`session.list`/`board.state` 富化、删除墓碑、合并广播 | §4-1/2/5/7 转绿；`go test ./application/hub/server/ ./boot/hubapp/ ./store/sessionstatus/` |
| **M4 sessiond 只上报** | 删 `NewSessionStatusPorts(storePath)` 本地账本；`LiveBridge.PublishSessionFact`；`application.go` 接线 | §4-3 转绿；`go test ./boot/sessiondapp/`；`grep -rn "sessionstatus.NewTable"` 只剩 hubapp |
| **M5 驱动 + 前端** | `SessionSummary`/hubclient/`driver_deps.go` 真实映射；`app.js` 认广播；前端后台行用例 | §4-4/5/6 转绿；`node --test gui/frontend/dist/*.test.mjs` |
| **M6 文档与门禁** | README 同步；`go vet`；全量验证命令 | §5 全绿 |

### 4.2 红测清单（先全部跑红）

1. **hub 状态事件 → 行事实 + 广播恰好一次**（`application/hub/server`）：
   `host.event.publish` 一条 `session.status`（running=false, active=false,
   failure_kind=timeout）→ `session.list` 行 `unread=true`、`failure_kind=timeout`；
   同一会话再发一条相同观察 → `session.list` 仍只有一份事实、**不产生第二次广播**；
   另一会话 `running=true` + `host.approval.open` → 行 `status=awaiting_approval`、
   `approval_count=1`。合并广播的用例断言：窗口内两次转换只收到一条
   `board.event{kind:sessions.changed}`。
2. **账本写入 / 重启重载**（`store/sessionstatus` + `boot/hubapp`）：
   `Table` 落盘后新进程 `Load` 读回 unread/failure；hub 冷启动装配后 `session.list`
   仍带事实（用同一个 JSONL 路径构造第二个 hub 装配，或用 store 层用例 + hubapp
   装配用例各一）。
3. **多 sessiond 不再各写一份账本**（`e2e` 结构门禁，测试名含 `SessionStatus`）：
   扫全仓生产 `.go`，`sessionstatus.NewTable(` 只允许出现在 `boot/hubapp/`；
   `boot/sessiondapp/` 不得 import `store/sessionstatus`。
4. **driver 真实映射**（`gui`）：
   `stubCatalog` 给一条带 `Status/ApprovalCount/Unread/FailureKind` 的 summary，
   `ListSessions` 之后 `protocol.SessionInfo` 四格非零且与 summary 一致（替换"留零"）。
5. **前端后台会话绿/红点**（`gui/frontend/dist/session-status-live.test.mjs`）：
   目录行 `{status:"idle", unread:true}` → tone `unread`；`{status:"idle",
   failure_kind:"quota_exhausted"}` → tone `failed`；并且 `renderSessionDot` 输出
   `is-unread` / `is-failed`。
6. **端到端两会话 tone**（hub 服务端 + 前端用例组合）：
   hub 侧两个会话 A（running→idle，非 active）、B（running→idle + failure）→
   `session.list` 两行事实 → 前端 `writeRows` 后 A=`unread`、B=`failed`。
   旧组合（无 `session.status` 上报、账本无行）→ 行不带事实 → tone `idle`（灰点，
   不伪造）。
7. **删除 / 墓碑**（hub 服务端 + store）：
   hub `session.delete` 成功后账本该行消失（重启重载后也不出现）；`session.status.forget`
   同样生效；墓碑行在 `Load` 时被丢弃。

### 4.3 新增测试设置

- `application/hub/server`：用现有 `newHarnessWithOptions` + `Options.SessionStatus`
  注入内存账本（真实 `sessionstatus.NewTable("")` 或测试内 fake，两者都要能结构满足端口）；
  `Options.StatusBroadcastInterval` 设 1–5ms 让广播用例确定。
- `store/sessionstatus`：持久化/墓碑/幂等 `Forget`。
- `boot/hubapp`：装配后账本路径 = `<StorePath>/session-status.jsonl`，重启读回。
- `gui`：`driver_deps_test.go` 增映射用例（或新文件）。
- `gui/frontend/dist`：`session-status-live.test.mjs` 增后台行用例；结构断言
  `app.js` 的 `onBoardEvent` 认 `sessions.changed`。
- `e2e`：结构门禁（唯一写者 / sessiond 不 import store/sessionstatus）。

### 4.4 旧测试翻新清单

| 文件 | 动作 |
|---|---|
| `boot/sessiondapp/session_status_ports_test.go` | **改写**：`ModelFailureKind` 用例保留；`TestNewSessionStatusPortsMemoryMode` 改为验证"上报 kind + 载荷字段 + 非本会话丢弃"（不再测本地账本） |
| `application/assembly/service_session_status_test.go` | **保留**（判据未变；`Facts`/`NoteChat` 仍由装配注入） |
| `gui/driver_deps_test.go` | **保留** + 新增映射用例（原断言仍成立） |
| `gui/frontend/dist/session-status-live.test.mjs` | **改一条注释/断言**：split 目录行不再"只带 id/name"；原"零值目录不得覆盖实时事实"仍保留（旧 hub 组合），新增后台行事实用例 |
| `application/hub/server/server_test.go` | **保留**（`session.list` 计数/行断言不受可选字段影响，omitempty） |

## 5 验证与保障

- **lint/结构门禁**：`gofmt -l .`、`go vet ./...`；`e2e` 唯一写者门禁。
- **性能**：`session.list` 每行一次 `Table.Get`（O(1)）+ 一次 `ApprovalCount`（O(approvals)），
  与既有 `enrich` 同阶。广播合并窗口把 N 次转换压成每窗口 ≤1 条 `@board` 事件。
- **锁竞争**：`Table` 自持一把 `sync.Mutex`；hub handler 调用 `NoteChat` + `Flush` 时不在
  连接锁内（handler 本身不持 `s.mu`）。广播定时器只持自己的 `statusBroadcast.mu`，
  触发时调用 `publishBoardEvent`（`Fanout` 自己加锁），不嵌套 handler 锁。
- **数据竞争**：`go test ./store/sessionstatus/ -race`；`go test ./application/hub/server/ -race`
  （hub 侧新增并发用例：并行 `session.list` + 状态事件）。
- **上游接入口**：
  - 新字段的消费者：`driver/hubclient.summaryOf` → `gui.driverSessionCatalog.ListSessions`
    → `session-table.writeRows` → `deriveSessionTone`。用例 §4-4/5/6 证明消费真实发生。
  - 新 host 事件 kind 的消费者：`hub/server.applySessionStatusFacts`；结构门禁用例
    §4-3 证明 sessiond 不再写盘、hub 是唯一装配点。
  - 广播的消费者：`app.js onBoardEvent` 的 `sessions.changed` 分支；结构断言 +
    `client-state` 的 board.event 路由（已有用例）。
- **反孤立门禁**：`SessionStatusLedger` 的每个方法都必须有调用点（NoteChat/MarkViewed/
  Forget/Flush 在 hub 事件/删除/关闭路径，Facts 在 `session.list`）；三个 host event kind
  都必须被 `applySessionStatusFacts` 消费。

## 6 红测复跑

复跑命令（贴 `-v` 原文）：

```text
go test ./application/hub/server/ -run 'SessionStatus' -count=1 -v
go test ./store/sessionstatus/ -count=1 -v
go test ./boot/hubapp/ -run 'SessionStatus' -count=1 -v
go test ./boot/sessiondapp/ -run 'SessionStatus' -count=1 -v
go test ./gui/ -run 'SessionStatus|ListSessions' -count=1 -v
go test ./e2e -run 'SessionStatus' -count=1 -v
node --test gui/frontend/dist/session-status-live.test.mjs
```

判定标准是"行为变正确"而不是"断言被放宽"：每条红测在 M2 阶段必须失败并记录失败原因；
M3–M5 后逐条转绿。若某条红测在实现前无法编译（缺字段），先落契约（M1）再取失败原文。
