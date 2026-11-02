# 板 ↔ 宿主 请求/回执通道（设计）

状态：**设计冻结稿（已被推翻，仅作历史稿）**。与 `docs/2026-11-08-driver-control-methods/README.md` 的 B 阶段合并实施。

> **⚠️ 整条通道已被砍（2026-11-02 决定），不要实现。** `host.query` / `host.query_result` 在代码里不存在：`contract/hub/methods.go` 没有 `MethodHostQuery`，`contract/**`、`application/hub/server/**`、`boot/**` 全无这个字符串。本文件保留只为记录"当初为什么这么设计、后来为什么不要它"；§3 / §4 / §5 / §6 / §7 / §8.2 / §9 里的方法名、帧形状、pending 表、`op` 白名单**一律不要落地**。读面现状见 `docs/2026-11-09-subsession-dataflow/README.md` §1.1 / §6.4：**列表与详情都走索引投影 + `host.subsession.progress` 推送增量**，没有问答通道。

## 1. 为什么需要这类通道

现状只有两条路，四条需求一条都落不进去：

| 现有路径 | 机制 | 不适用的原因 |
|---|---|---|
| `host.deliver` / `interrupt` / `resolve` / `drain` / `kill` | `sendHostFrame`，只返回 `*ProtocolError`，**只发不等** | 拿不到任何返回值，`queue.recall` 要带回内容、`suggest.list` 要带回候选，都做不到 |
| `session.snapshot` / `session.history` | 板子持有持久投影，自己答 | 只对**可重放、有界、无参数**的状态成立。补全的输入空间无限；队列撤回是一次性副作用，投影里没有 |

而 `protocol.Snapshot`（`contract/protocol/state.go:15-37`）里**没有** `ToolRecordBoard` 字段，
也没有任何子代理维度，所以"什么都塞进快照"这条路同样走不通。

**结论：需要一条第三种能力——板子发问、宿主回答、带关联与超时。**

## 2. 适用准则（先定边界，否则一切退化成一问一答）

**用投影（板子持有、自己答）当且仅当三条同时成立：**
1. 状态可重放（宿主重推一次能还原）
2. 大小有界（不会随输入膨胀）
3. 无请求参数（或参数只用于截取，如 `limit` / `before_seq`）

**用通道（板问宿主）当且仅当至少一条成立：**
1. 请求带**业务参数**（补全的输入串、撤回的索引）
2. 结果是**一次性副作用**（撤回把项取走了，重放会取走两条）
3. 数据量随输入变化（补全候选数不确定）

**两条都不许用的情况**：需要跨会话聚合的、需要历史全量的 → 那是存储读面的事（`store/*`），
既不要问宿主，也不要板子自己憋。

> 一句话：**状态走投影，问答走通道，历史走存储。**

## 3. 帧形状（冻结）

### 3.1 `host.query` — 板 → 宿主（**已砍，不要实现**）

```jsonc
{
  "query_id": "q-3f9a1c",        // 板生成，crypto/rand 12 hex；全局唯一
  "session_id": "ws_xxx_1",      // 归属校验的锚点（必填）
  "target": {"kind": "session"},  // 见 §4；缺省 = session
  "op": "suggest.list",          // 白名单见 §4.3
  "payload": {"input": "git "},  // op 自定义，原样透传
  "deadline_ms": 5000            // 可选，缺省 5000，上限 30000
}
```

### 3.2 `host.query_result` — 宿主 → 板（**已砍，不要实现**）

```jsonc
{"query_id": "q-3f9a1c", "ok": true,  "payload": {"items": [...]}}
{"query_id": "q-3f9a1c", "ok": false, "code": "CAPABILITY_MISSING", "message": "..."}
```

- `code` 必须取自 `contract/hub/errors.go` 的 13 个协议错误码之一（**不扩表**）。宿主内部异常一律折成
  `CAPABILITY_MISSING` 并带 `message`（内部细节进宿主日志，不上线）。
- `payload` 是 `op` 的私有形状，板子**不解释**，只做透传与形状校验。

## 4. 路由与归属

### 4.1 两种 target

| `kind` | 含义 | 谁来答 |
|---|---|---|
| `session`（缺省） | 会话进程本身 | 该会话的 sessiond |
| `subsession` | 会话下的某个子进程（subagent / teammate） | 该子进程的 sessiond |

```jsonc
{"kind": "subsession", "id": "wi-p4-tui-swap"}   // id = 子进程登记时给的稳定标识
```

### 4.2 归属校验（不可省）

板子在转发前必须确认：`session_id` 确实归属发起查询的驱动，且 `target.subsession.id`
确实是该 `session_id` 的子进程（`parent_upid` 匹配）。

**否则就是一个越权读**：驱动 A 能拿驱动 B 的会话内容。校验失败一律回 `SESSION_NOT_FOUND`
（**不用** `SURFACE_MISMATCH`——那个码的语义是驱动类型不符，不要混用）。

### 4.3 `op` 白名单

首批只允许：

| op | target | 语义 | 幂等 |
|---|---|---|---|
| `suggest.list` | session | 输入补全 | 是 |
| `queue.recall` | session | 从队列取走一项并返回内容 | **否** |
| `subagent.detail` | subsession | 子进程当前进度/工具记录详情 | 是 |

未知 `op` **必须显式拒绝**（`CAPABILITY_MISSING` + message），不得回空结果。
白名单住在 `contract/hub`，两侧共用同一份常量。

## 5. 生命周期

### 5.1 关联

板侧维护 `pending map[query_id]*pendingQuery`，每项含 `deadline`、结果通道、发起连接。
`query_id` 由板生成（`crypto/rand`，与既有帧 id 同法），**宿主不得自行构造**——
否则宿主编不出唯一 id，两个并发查询会串。

### 5.2 超时

- 默认 5000ms，`deadline_ms` 可调但**上限 30000ms**（防驱动把板子拖死）。
- 超时后：向驱动回 `HOST_UNREACHABLE`（带 remedy「宿主未响应，可能正在冷加载或已崩溃」），
  **清掉 pending**。
- **迟到回执丢弃并记一行日志**（含 `query_id` 与已超时时长）。不得重放给驱动——
  驱动此时早已收到失败回执，重放会让它看到"先失败后成功"的错觉。

### 5.3 宿主死亡

连接断开时，把该宿主名下**所有 pending** 一次性失败（`HOST_UNREACHABLE`）。
不做自动重投：`queue.recall` 不是幂等的，重投会取走两项。

### 5.4 宿主重启

查询**不跨重启重放**。驱动若需重试，必须自己知道该 op 的幂等性（见 §4.3 表）。
板子不提供"至少一次"语义，只提供"至多一次"。

## 6. 背压与上限

- 每驱动连接 pending 上限 **64**；超限立即拒绝，回本地码 `LocalCodeTooManyQueries`
  （**本地码不是协议码**，不受"13 个不多不少"约束；与 `LocalCodeUnknownMethod` 同一性质）。
- 单帧 `payload` 上限 **256 KiB**；超限本地拒绝（`LocalCodeBadFrame`）。
- 宿主回执慢导致积压时，**拒绝新查询而不是排队**——排队会把延迟变成不可预测的雪崩。

## 7. 错误映射（不扩表）

| 情形 | 回给驱动 |
|---|---|
| 会话不存在 / 不归属该驱动 | `SESSION_NOT_FOUND` |
| 目标子进程不存在或 parent 不匹配 | `SESSION_NOT_FOUND` |
| 宿主未连接 / 已死 / 超时 | `HOST_UNREACHABLE` |
| op 不在白名单 / 宿主内部错误 | `CAPABILITY_MISSING` |
| 参数畸形（本地就能判死） | 本地 `LocalCodeBadFrame`，不发上线 |
| pending 超限 | 本地 `LocalCodeTooManyQueries` |

**13 个协议错误码一个都不新增**（`contract/hub/errors.go` 有判据守着）。本地码可加，但必须显式区分命名
（`LocalCode*` 前缀，不叫 `ErrCode*`）。

## 8. 与 subsession 三条线结合时的取舍

这是本设计最要紧的一节：**通道不是万能胶**，三条线各自走不同的路。

### 8.1 写探针 → 用 push，不用 query

子进程上报进度/状态是**单向事实**，不是问答。走既有上行风格新增方法
（`host.subagent.progress` 等），不占用 query 通道。

理由：query 有超时与 pending 表，把高频上报塞进去会让 pending 表变成热点，
而且上报根本不需要回答。

### 8.2 读面 → 混合

| 读什么 | 走哪 |
|---|---|
| 某会话下**有哪些**子进程 | 板子索引（子进程 `register` 时按 `parent_upid` 登记）→ **投影，不问** |
| 子进程列表的**活跃度/计数** | 现有 `host.subsession.spawned/exited` 扩字段 → **投影** |
| 某个子进程的**详情**（工具调用、当前步骤） | ~~`host.query{op:"subagent.detail", target:subsession}`~~ —— **已砍（2026-11-02 决定），代码里不存在，不要实现**；详情改走索引投影（`session_id` 下的 `subsessions` 摘要）+ `host.subsession.progress` 推送增量 |

理由：列表是"有界、可重放"的（典型 §2 投影条件），详情随步骤增长且带参数（典型 §2 通道条件）。

### 8.3 结果返回 → 不走板子

子 → 父的结果**不应该经过 hub**。hub 是网关，不是数据总线；让结果穿过它会把网关变成
大对象的中转站，还引入"板子挂了结果就丢"的新故障模式。

两条可选路径（在阶段 0 文档里二选一后定死）：
- **(a) 持久化 + 父读**：子进程把结果写进 store，父进程在子进程退出事件后从 store 读。
  优点：可重放、可审计、板子无关；缺点：多一次落盘。
- **(b) 父 → 子** 走一条板子只做路由的直连（现有 `host.deliver` 风格的对称扩展）。
  优点：低延迟；缺点：结果不可重放，父进程崩了就丢。

**倾向 (a)**：与 `store/record` 的既有取向一致（引擎本来就按会话 Append 快照），
且"子进程结果"天然是可审计事实。

## 9. 版本与落地

> **本节作废（2026-11-02）**：`host.query` / `host.query_result` 已被砍，下面这张落地表**一格都不要执行**（尤其不要新建 `contract/hub/query.go`、`application/hub/server/query_rpc.go`，也不要给 `boot/sessiond_host.go` 加 `MethodHostQuery` 的 `case`）。方法名总数以 `contract/hub/methods.go` 为唯一真相，现在 43 个。

- 两个新方法名（`host.query` / `host.query_result`）+ §4.3 白名单 → **一次升版**（**已砍，不要执行**），
  与前端四端口合并成 `ProtoVersion` 5 → 6（不给现场造三档版本）。
- 落地位置：
  | 层 | 文件 | 动作 |
  |---|---|---|
  | 契约 | `contract/hub/methods.go` + `contract/hub/query.go`（新）（**已砍，不要实现**） | 两个方法名、方向表、`QueryOp` 白名单、参数/回执类型 + `Validate()` |
  | 网关 | `application/hub/server/query_rpc.go`（新）（**已砍，不要实现**） | pending 表、超时、迟到丢弃、死亡清理、归属校验 |
  | 网关 | `application/hub/server/methods.go` | 注册 `host.query_result` handler（`host.query` 是下行，走 `sendHostFrame`）——**两者都已砍，不要实现** |
  | 宿主 | `boot/sessiond_host.go` | `switch frame.Method` 加 `case MethodHostQuery`，按 `op` 分发、回执（**已砍，不要实现**） |
  | 驱动 | `driver/port/control.go` + `driver/hubclient/control.go` | `suggest.list` / `queue.recall` / `subagent.detail` 三个方法（原设计是走 `host.query` 往返，该通道已砍；它们的落地路径需独立工作项重定） |
  | 装配 | `boot/tui_hub_ports.go` | 端口适配 |

## 10. 明确不做

- 不做流式回执（一次一问一答；要流式就用 push）
- 不做批量（多个 query 合成一帧）——批量会把超时语义搅浑
- 不做跨会话查询（一次只问一个会话/子进程）
- 不让板子解释 `payload`（板子是网关，不是业务）
- 不为 query 提供重放/至少一次语义
