# 客户端状态与事件归并模块详细设计

> 状态：已实现（protocol v1）
> 总体架构：[`../architecture.md`](../architecture.md)

## 1. 职责与边界

客户端状态层位于 Wails Bridge 与视图之间：

- `protocol.js` 是无 DOM 的纯协议 reducer；
- `client-state.js` 管理 Snapshot 刷新、事件序列和并发竞争；
- 视图只接收已校验的 Snapshot 与 changed kind。

该层不直接访问 `window.go` 或 DOM，因此可以在 Node test runner 中执行。

## 2. 协议校验

实现位置：`gui/frontend/dist/protocol.js:1-13`。

`validateSnapshot` 检查对象、协议版本和 conversation 数组。协议版本不匹配不会静默刷新，因为同一客户端无法证明能解释新 schema；它返回可见错误。

Event kinds 白名单只包含 reducer 能安全归并的类型。`snapshot.changed`、`resync.required`、`error` 和未来未知类型统一要求 Snapshot refresh。

## 3. Event reducer

实现位置：`gui/frontend/dist/protocol.js:15-97`。

处理顺序：

1. 校验 event 对象和 protocol version；
2. 校验会话归属（视图外迟到事件丢弃且不推进水位）；
3. **权威对齐事件 `resync.required` 先于去重判定处理**：它是宿主的指令（"整份重拉并
   把水位抬到这个序号"），序号可能等于甚至小于已应用水位，先走去重会被当迟到事件
   吞掉——整份重拉永不发生；
4. 验证 delivery_seq 非零、检测向前缺口（缺口只标记 `gap` 并**不推进**水位）；
5. 丢弃重复/乱序旧 seq；
6. 未知 kind 或缺少 Snapshot → refresh；
7. revision 不高于权威 Snapshot floor → 只推进 seq；
8. decode payload；
9. clone 必需的 Snapshot 分支并应用增量；
10. 无法应用 payload → refresh。

`handleEvent` 把每条事件排进一条 promise 链：缺口补取与快照重拉都是异步的，两
条事件并发落地会让水位和 snapshot 交叉写坏。链本身吞掉失败，一次抛错不会永久卡
住后续事件。

`message.added(user)` 收编 `turn:<turn_id>:user` 临时行时，不能只认 event envelope
的 `request_id`。队列晋升/累计上下文路径可能让 envelope request_id、payload
turn_id 与当前 `chat.request_id` 发生漂移；reducer 用这组身份共同匹配并删除临时
user 行，否则 loading 阶段会同时显示临时行和权威 user 行。这里只按轮次身份收敛，
不按正文文本猜。

### 3.1 缺口增量补取（replay）

`applyEvent` 判定缺口时，客户端先调用宿主的 `replay(sinceSeq)`（桌面实现
`Bridge.ReplayEvents`，见 [`application-protocol.md`](application-protocol.md)）：
补得齐就按序应用补回来的事件并继续增量路径，**不重拉快照**；返回
`covered=false`（窗口已淘汰、宿主不支持补取）或补取途中又不一致，才整份重拉并
把水位落到 `gapSeq`。

重放事件与实时事件必须经过同一份本地身份与投影出口：先更新 `liveTurn` / pending
认领，再执行 overlay 与 `projectOptimisticSubmissions`。重放若只调用
`protocol.applyEvent`，会绕过 pending 收编，使乐观用户行和重放出的权威用户行同时
留在会话里，表现为 loading 阶段的用户输入重复。

每次应用结束（含重拉后）客户端向宿主回报应用水位（`Bridge.AckEvents`）。宿主
因此不需要用轮询猜自己漏没漏事件；重复投递由第 3 步的去重规则吸收。

### 增量规则

| Event | 规则 |
|-------|------|
| `message.added` | 按 message ID upsert |
| `message.delta` | 按 `message_id` 定位并 append delta |
| `tool.started/completed` | 按 message ID upsert，渲染层再配对 tool ID |
| `runtime.changed` | 替换 Runtime DTO |
| `interaction.opened` | 设置 Interaction |
| `interaction.closed` | 清空 Interaction |

## 4. Snapshot 管理

实现位置：`gui/frontend/dist/client-state.js:3-55`。

### 刷新合并

`refreshQueued + refreshPromise` 保证同一时刻只有一个 Bridge Snapshot 调用链。刷新期间的新请求只合并 scroll mode，并在循环下一轮再拉一次，避免丢失显式操作后的刷新。

滚动模式优先级：

```text
auto < preserve < anchor < bottom
```

### 过期 Snapshot

候选 revision 小于当前客户端 revision 时拒绝，防止慢请求覆盖已消费的新事件。

### revision floor

只有接受权威 Snapshot 时更新 `snapshotRevisionFloor`。同一业务修改可能发布多个相同 revision 的合法事件，因此普通 event reducer 不能把当前 snapshot revision 直接当 floor。

### 会话侧 runtime 键归属（snapshot-shape.js）

联合快照 `runtime` 经 `splitRuntime` 按 `snapshot-shape.js` 归属表拆成
session/process 两桶；归属表之外的未来键按保守口径落 session 桶。
`context_usage`（会话上下文分段占用读面，2026-11-07）与其兄弟键
`context_cache`/`boards`/`reasoning_effort`/`loop_limit` 已正式登记进
`SESSION_RUNTIME_KEYS`——此前它们一直靠"未知键归会话"的保守口径落在 session
桶，登记不改行为，只把归属写成契约。消费方拿会话侧读面一律走
`sessionRuntimeOf(...)`，不要直接戳 `snapshot.runtime.*`。

## 5. 典型竞态

### Snapshot 先包含 delta，event 后到

Snapshot revision=4、内容=AB；随后 revision=4 的 delta B 到达。floor=4，因此只推进 seq，内容保持 AB。

### 同 revision 兄弟事件

floor=1；revision=2 先后发送 user message 和 assistant placeholder。两个事件都高于 floor，均被应用，即使第一个应用后客户端 snapshot revision 已是2。

### refresh 期间继续收到 event

event 先提高客户端 revision；慢 Snapshot 返回更低 revision 时被拒绝。若 Snapshot 包含更高状态则接受并更新 floor。

## 6. 错误策略

| 错误 | 行为 |
|------|------|
| Snapshot schema/version 无效 | `onError`，保留当前状态 |
| Event version 无效 | `onError`，不尝试按未知协议刷新 |
| seq 缺口 | 先向宿主 `ReplayEvents` 增量补取；补不齐才拉 Snapshot |
| payload 缺字段/目标不存在 | 拉 Snapshot |
| 未知 kind | 拉 Snapshot |
| Snapshot 请求失败 | `onError`，刷新循环可接收后续请求重试 |

## 7. 自动化证据

- `protocol.test.mjs:17-92`：版本、add/delta、seq gap、未知事件、旧事件、同 revision、runtime/interaction。
- `client-state.test.mjs`：无刷新 delta、gap refresh、旧 Snapshot、delta replay、
  缺口增量补取（不重拉）、补不齐时回落权威快照并落到 `gapSeq`、一次应用失败不卡死事件链。
- `duplicate-convergence-regression.test.mjs`：gap 重放中的权威用户行必须收编
  乐观提交，不得与 pending 投影同屏。
- 测试不需要 WebView、Wails 或 DOM。

## 8. 审查清单

- 新增 Event kind 是否同时加入白名单、reducer、视图路由和测试？
- payload 无法安全归并时是否回退 Snapshot，而非猜测状态？
- seq 和 revision 是否被用于不同目的？
- Snapshot refresh 是否可能并发覆盖新状态？
- reducer 是否保持纯函数边界，不访问 DOM/Bridge？
