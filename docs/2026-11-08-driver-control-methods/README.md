# 驱动控制面 · 方法契约冻结（`ProtoVersion` 5 → 6）

状态：**契约冻结稿（待实现）**。实现前不改本文件的方法名、参数名、回执字段名。

## 0. 这份文档解决什么

TUI 已经能走驱动形态（`SEELEX_TUI_HUB=1`），但 `tui.Dependencies` 的十行里有**四行在线上没有任何方法**，
一旦切过去只能绑 `nil`，界面会整块退场：

| `tui.Dependencies` 字段 | 接口 | 现有线上方法 |
|---|---|---|
| `Completion` | `SuggestReader.Suggestions(input) []dto.Suggestion` | ❌ 无 |
| `Effort` | `EffortSwitcher.SwitchEffort(level) error` | ❌ 无 |
| `Queue` | `QueueEditor.ReorderQueuedInput` / `RecallQueuedInput` | ❌ 无 |
| `ToolRecord` | `ToolRecordReader.Board() protocol.ToolRecordBoard` | ❌ 无 |

本文把这四条的能力、方法名、帧形状、错误码、幂等性、超时**一次定死**，分两批实现。

## 1. 架构定位（实现时不得越层）

```
   gui        tui        bot          ← 前端层：只渲染，不含业务
    │          │          │
    └──────────┴──────────┘
               │  driver/*（hubclient：一帧一次调用）
               ▼
            ┌──────┐
            │ hub  │  ← 网关：登记 worker 从属关系（session → host）、路由、持有索引与只读投影
            └──────┘
               │  host.*（下行）/ host.*（上行）
               ▼
        sessiond（worker，一会话一进程）  ← 引擎、策略、队列、补全都在这里
```

三条硬约束：

1. **前端不碰 worker**：`tui/`、`gui/` 不得 import `application/*`、`backend/*`、`store/*`（`test/tui_imports_test.go` 判据 1 = 0）。
2. **hub 是网关不是引擎**：hub 不做补全、不排队、不切换档位；它只做「查归属 → 转发 → 翻译回执」。
   但 hub 可以读**持久投影**（`store/record`、`store/session_reads`），因为那是已落盘的事实，不是运行时状态。
3. **worker 从属关系由 hub 登记**：`sendHostFrame(sessionID, ...)` 已经是「按会话找到哪个 worker」的唯一入口
   （`application/hub/server/hostlink.go`）。新方法一律复用它，不得自建会话→进程查找。

## 2. 方法契约（冻结）

新增 **8 个方法名**。方法名是身份，**改一个字母就是新增方法**，因此下面这些字符串逐字实现。

### 2.1 阶段 A（先做，不引入新协议语义）

#### A1 `execution.tool_record` — 驱动 → 板（只读）

```jsonc
// params
{"session_id": "ws_xxx_1"}
// result
{
  "session_id": "ws_xxx_1",
  "board": {
    "enabled": true,
    "total": 12, "success": 10, "failure": 2,
    "tools": [{"name": "bash", "count": 7, "success": 6, "failure": 1}]
  },
  "generated_at": "2026-11-02T12:00:00Z"
}
```

- **数据源是持久事实，不是 worker**：`store/record`（`tool-record.jsonl`，`store/record/store.go:1`
  自述 "owns session-scoped tool-record snapshots"）；引擎按会话 `Append` 整份 snapshot（`boot/runtime.go:257`）。
  hub 经 `boot/hub_reads.go` 的端口读它，**不向 worker 发任何帧**。
- `enabled=false` = 该会话没开工具记录。这是**事实不是错误**，回完整空 board（`total=0`、`tools` 为空），不报错。
- 错误码：`SESSION_NOT_FOUND`（索引里没有该会话）。文件缺失但会话存在 → 仍返回 `enabled=false`。
- 幂等：**是**（纯读）。

#### A2 `policy.switch_effort` — 驱动 → 板（写命令）

```jsonc
// params
{"session_id": "ws_xxx_1", "level": "high", "client_msg_id": "c-7"}
// result
{"accepted": true, "session_id": "ws_xxx_1", "level": "high", "client_msg_id": "c-7"}
```

- 板侧动作：`sessionEntry` 校验归属 → `sendHostFrame(sessionID, host.switch_effort, …)` → 回 `accepted:true`。
- **回执只表示受理**（与 `turn.on` 同一取向，D16）。档位真的换了，证据是随后的快照或事件，不是这条 accepted。
- `level` 取值不在此处枚举：合法性由 **worker 侧**判定（策略是她的领域知识），板子只做非空校验。
  非法档位 → worker 回 `CAPABILITY_MISSING` 并带 remedy，板子原样转给驱动。
- 错误码：`SESSION_NOT_FOUND`、`HOST_UNREACHABLE`（worker 没起）、`CAPABILITY_MISSING`。
- 幂等：**是**（同一 `(session, level)` 重复执行结果相同）。

#### A3 `host.switch_effort` — 板 → worker（下行）

```jsonc
{"session_id": "ws_xxx_1", "level": "high", "client_msg_id": "c-7"}
```

- worker 侧落点：`boot/sessiond_host.go:314` 的 `switch frame.Method` 加一个 `case`，调策略端口。
- 无回执帧：结局由 worker 的既有上行事实（事件/快照）体现。

### 2.2 阶段 B（需要新协议语义：板 → worker 请求/回执）

现有四个方向的方法表里，**没有任何「板子问、worker 答」的通道**：
`host.deliver` / `interrupt` / `resolve` / `drain` / `kill` 全是只发不等（`sendHostFrame` 只返回 `*ProtocolError`）。

补全和队列撤回没法靠投影解决——补全的输入空间无限，撤回要把内容带回。因此新增一对方法：

> **⚠️ 这一对已被砍（2026-11-02 决定），B1/B2 不要实现**：`host.query` / `host.query_result` 在代码里不存在（`contract/hub/methods.go` 无 `MethodHostQuery`，`contract/**`、`application/hub/server/**`、`boot/**` 全无该字符串）。方法名总数以 `contract/hub/methods.go` 为唯一真相，现在 43 个（判据 `contract/hub/hub_test.go:364`）。下面的 B1/B2 只作历史稿读；`suggest.list` / `queue.recall` 作为**驱动方法名**仍然有效，但它们的落地路径不再经问答通道，需独立工作项重定。

#### B1 `host.query` — 板 → worker（请求）（**已砍，不要实现**）

```jsonc
{"query_id": "q-3f9a", "session_id": "ws_xxx_1", "op": "suggest.list", "payload": {"input": "git "}}
```

- `query_id` 由**板**生成（`crypto/rand`，与既有帧 id 同法），用于关联回执。
- `op` 首批只允许 `suggest.list`、`queue.recall`。**未知 op 必须显式拒绝**，不得回空结果。
- 超时：**5s**（板侧常量 `hostQueryTimeout`）。超时后向下游回 `HOST_UNREACHABLE` 并带 remedy；
  pending 表条目必须清掉，不得泄漏。

#### B2 `host.query_result` — worker → 板（回执，上行）（**已砍，不要实现**）

```jsonc
{"query_id": "q-3f9a", "ok": true, "payload": {"items": [...]}}
{"query_id": "q-3f9a", "ok": false, "code": "CAPABILITY_MISSING", "message": "..."}
```

- 板收到后按 `query_id` 唤醒等待者并**翻译成对应驱动方法的回执**。
- 迟到的回执（已超时）**丢弃并记一行日志**，不得重放给驱动。

#### B3 `suggest.list` — 驱动 → 板

```jsonc
// params
{"session_id": "ws_xxx_1", "input": "git "}
// result
{"session_id": "ws_xxx_1", "items": [{"text": "git status", "detail": "command"}]}
```

- 空 `input` → 返回空 `items`（**不是错误**：输入框空着时没有补全很正常）。
- 板侧：查归属 → `host.query{op:"suggest.list"}` → 等回执 → 翻译。（**这条路径已砍，不要实现**：`host.query` 在代码里不存在。）
- 错误码：`SESSION_NOT_FOUND`、`HOST_UNREACHABLE`、`CAPABILITY_MISSING`。

#### B4 `queue.reorder` — 驱动 → 板

```jsonc
// params
{"session_id": "ws_xxx_1", "from": 0, "to": 1}
// result
{"accepted": true, "session_id": "ws_xxx_1", "from": 0, "to": 1}
```

- `from` / `to` 必须 ≥ 0；负值是**本地就能判死的参数错误**，不回 `SESSION_*`，回本地 `BAD_FRAME`（同 `Validate()` 惯例）。
- 幂等：**是**。

#### B5 `queue.recall` — 驱动 → 板

```jsonc
// params
{"session_id": "ws_xxx_1", "index": 0}
// result
{"session_id": "ws_xxx_1", "text": "被撤回的那条输入"}
```

- **不幂等**：它把一项从队列取走。驱动**不得自动重试**（重试会撤走两条）。这条要写进客户端注释。
- 队列不存在该项：见 §5 未决项 1（错误码缺口）。

## 3. 版本与兼容

- `ProtoVersion` **5 → 6**（`contract/hub/version.go`）。理由：**只因为有新方法名**。
  规则不变：字段只加不删、旧的 43 个方法名与 13 个错误码**一字不改**
  （方法名总数以 `contract/hub/methods.go` 为唯一真相；判据 `contract/hub/hub_test.go:364` 断言 43）。
- 升版动作是一次性的，覆盖阶段 A + B 的 8 个名字（不要在阶段 A 先升 6、阶段 B 再升 7——那会让现场出现
  三档版本并存，排查成本翻倍）。
- `hello` 回执的 `implemented_methods`（`server.ImplementedMethods()`）会自动反映新表；
  驱动**按它探测能力**，不要靠「试一下报不报未实现」。

## 4. 分层落地清单（实现时按此顺序，每步可独立验证）

### 阶段 A

| # | 层 | 文件 | 动作 | 判据 |
|---|---|---|---|---|
| A1 | 契约 | `contract/hub/methods.go` | 加 3 个常量 + 进 `DriverToBoardMethods()` / `BoardToHostMethods()` | `MethodsByDirection` 计数 +3 |
| A2 | 契约 | `contract/hub/control.go`（新） | `ToolRecordParams/Result`、`SwitchEffortParams/Result`、`HostSwitchEffortParams` + `Validate()` | 参数校验用例 |
| A3 | 网关端口 | `application/hub/ports.go` | `ToolRecordReads` 端口（`ToolRecord(ctx, sessionID) (dto.ToolRecordBoard, bool, error)`） | 未装配时返回明确错误，不静默空 |
| A4 | 网关实现 | `boot/hub_reads.go` | 包装 `store/record.Store.Read` | 读到引擎写的 snapshot |
| A5 | 网关分发 | `application/hub/server/methods.go` | 注册两个 handler | `ImplementedMethods()` 含两个新名 |
| A6 | 网关逻辑 | `application/hub/server/control_rpc.go`（新） | `execution.tool_record` 读投影；`policy.switch_effort` 转发 | 单元用例：读到/转发/会话不存在 |
| A7 | worker | `boot/sessiond_host.go` | `switch` 加 `case MethodHostSwitchEffort` | 下行帧被消费 |
| A8 | 驱动端口 | `driver/port/control.go`（新） | `ToolRecords` / `Policy` 接口 | 端口包**不 import** `contract/hub` |
| A9 | 驱动实现 | `driver/hubclient/control.go`（新） | 两个方法，走既有 `c.call` + `DecodeResult` | 回执形状转换用例 |
| A10 | 装配 | `boot/tui_hub_ports.go` + `frontend_tui.go` | 两个适配器；`tuiDependencies` 对应两行换成线上实现 | TUI 驱动形态下这两块不再退场 |

### 阶段 B

| # | 层 | 文件 | 动作 |
|---|---|---|---|
| B1 | 契约 | `methods.go` + `control.go` | `host.query` / `host.query_result` / `suggest.list` / `queue.reorder` / `queue.recall` —— **前两个（`host.query` / `host.query_result`）已砍，不要实现**；`methods.go` 里现在没有它们，43 个方法名里也不该出现它们 |
| B2 | 网关 | `application/hub/server/control_rpc.go` | pending 表（`map[query_id]chan 结果`）+ 5s 超时 + 迟到丢弃 |
| B3 | worker | `boot/sessiond_host.go` | 处理 `host.query`，按 `op` 分发，回 `host.query_result` —— **已砍，不要实现**（`boot/sessiond_host.go` 里没有 `MethodHostQuery` 的 `case`） |
| B4 | 驱动 | `driver/port` + `hubclient` + `boot` | 三条方法的端口/实现/适配 |
| B5 | 版本 | `contract/hub/version.go` | 5 → 6，四处产物 + `scripts/version-surface-check.sh` |

## 5. 未决项（实现前必须有人拍板）

1. **`queue.recall` 的「队列里没有第 N 项」用什么码表达**。
   协议错误码是「13 个，不多不少」（`contract/hub/errors.go` 明确写死，且有判据）。
   选项：(a) 复用 `CAPABILITY_MISSING` + remedy 说明"队列里没有这一项"；
   (b) 扩第 14 个码并改判据。**我倾向 (a)**，但这是契约语义，得确认。
2. **`host.query` 超时值 5s 是否要进 `limits`**。（**已作废**：`host.query` 已被砍，这条不需要拍板。）倾向写死常量并在文档记数，不新增配置口径。
3. **`switch_effort` 的 `level` 枚举由谁定义**。本稿定为 worker 侧裁决（板子只查非空），
   实现时若发现板子需要提前校验，得把枚举提到 `contract/`。

## 6. 明确不做

- 不新增业务方法之外的协议语义（不引入流式、不做批量、不做订阅式补全）。
- 不改既有 43 个方法名的任何字节（方法名总数以 `contract/hub/methods.go` 为唯一真相）。
- 不在 `tui/` 里写任何线上类型（形状转换只在 `boot/`）。
- 不为这四个端口新增第二个数据源（如既读 store 又读 worker）——**一份事实只有一个来源**。
