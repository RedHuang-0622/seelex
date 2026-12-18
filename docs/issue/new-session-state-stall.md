# 新建会话后界面状态停在等待态，需切换会话才刷新

状态：**未修复（已知问题，登记待接手）**
登记日期：2026-12-18
证据基线：HEAD `8698c1fe`（行号以该提交为准）
发现方式：用户复现 + 只读代码审查（未修改任何生产代码）

## 现象

1. 新建一个会话（草稿 → 物化 → 首轮）；
2. 发送首条消息后，界面状态（会话状态点 / 活动横幅 `Waiting…`）**不推进**，对话区也不刷新；
3. **切换到别的会话再切回来**（或整页刷新）后状态恢复正常，之后不再复发。

用户口径：刷新掉那个 waiting 状态之后就能自然更新了。

## 影响

- 首轮体验：看起来"卡死"，需要手动切一次会话才推进；
- 不丢数据：切回来后消息与状态完整，属于**显示层不收敛**，不是后端没跑；
- 触发面：新建会话首轮最容易复现；已存在的会话首轮偶发。

## 根因假设（三个机制，按可能性排序）

### 机制 1｜首轮"整份刷新 vs 增量事件"竞态，帧被静默丢弃（最可能）

新会话首轮在极短时间内连续产生 `snapshot.changed`、`chat.changed`、`message.added`、`message.delta`，
而前端同时会因 `snapshot.changed` 触发一次异步整份刷新，二者赛跑：

- `gui/frontend/dist/protocol.js:78-86`：`snapshot.changed` → `needsRefresh`；
- `gui/frontend/dist/client-state.js:271`：刷新落地后 `snapshotRevisionFloor = candidate.revision`；
- `gui/frontend/dist/protocol.js:96-119`：随后到达的 `message.added` / `message.delta` 若 `revision <= floor`
  被**静默丢弃**（仅 lifecycle / state 事件允许 `== floor`）；
- `gui/frontend/dist/protocol.js:83-86`：`snapshot.changed` 自身 `revision <= floor` 也直接吞掉，不刷新；
- `gui/frontend/dist/protocol.js:411-424`：`message.delta` 的 `message_id` 不在当前 conversation 时
  **只缓冲、不触发刷新**；冲刷需要匹配的 `message.added`（`:571-605`）；
- `gui/frontend/dist/protocol.js:297-303`：终态 `turn.completed` / `interrupted` / `failed` 是 no-op；
- `gui/frontend/dist/client-state.js:1095-1125`：看门狗在 `snapshot.chat.running === true` 时直接 return，
  等待态没有自愈路径。

可疑的 id 形态不一致（可能导致缓冲永远冲不掉）：

- 宿主直路：`turn:<turnID>:assistant`（`application/assembly/sessiond_assembly.go:152-172`）；
- 应用路：`AppendAssistantDelta` 返回的行 id（`application/conversation/stream_runtime.go:132-174`）。

### 机制 2｜split 侧目录 / 状态首帧有洞

- `application/hub/server/methods.go:274-450`：`session.create` **不广播板事件**；
  对比 `application/hub/server/session_lifecycle_rpc.go:137,287`：`session.resume` 会发 `board.event`；
- `gui/bridge.go:746-757`（`settleCatalog`）假设"BeginNewSession 返回前目录已刷新"，
  但 split 驱动的 `WaitCatalogRefresh` 直接返回 `UnwiredError`（`gui/driver_deps.go:2060-2066`）
  ——**并没有等目录收敛**；
- 目录读有 1s 缓存 `cachedRead("sessions")`（`gui/driver_deps.go:284-315, 997-1010`）；
- `gui/bridge.go:477-491`：`syncSubscriptionToView` **先读快照、后重订阅**，此时 hub 的
  `attachedSessionIDs` 仍指向旧会话，而 `session.list` 对空草稿按"attached 优先 + 最新优先"去重
  （`application/hub/session_catalog.go:20-84`）→ 新草稿首帧可能被旧草稿压掉；
- `gui/frontend/dist/app.js:2418`：前端 `renderSessions` 对草稿**不补行**，侧栏行 / 状态随之缺失或滞后。

### 机制 3｜新草稿首帧 `View` 缺失

- `application/hub/server/read_rpc.go:41-77, 353-363`、`attach_rpc.go:41-85`：
  "未物化空草稿"短路返回空 rows 且**不带 `View`**；
- `gui/driver_deps.go:1385-1437`：split 驱动只有 `snapshot.View` 非空才反序列化
  `session.draft / status / chat`，否则 `Draft=false`、`Status=""`、`Chat={}`；
- `application/assembly/session_scope.go:425-431`：视图会话的状态发布在应用层被提前返回，
  状态点只能靠增量事件或 `sessions.changed` 补回来。

## 为什么"切换会话"能修好

`resumeSessionFromList` → `ResumeSession`（`gui/driver_deps.go:2409-2425`，含 `session.resume` 板事件 +
`view.Select` 清读缓存）→ 整份 `refresh()`，revision floor 与 delivery_seq 水位重置，状态被整份快照纠正。
整页刷新同理（`floor=0`、`lastEventSeq=0`）。

## 复现与验证建议

1. **前端 reducer 级复现**（最容易钉住机制 1）：
   在 `gui/frontend/dist` 造真实首轮序列——草稿基线 `acceptBaseline(rev0)` → 物化
   `snapshot.changed(rev2)` → `chat.changed(rev0, running=true)` → `message.added`(user+assistant, rev3) →
   `message.delta`(rev4…) → 终态；断言 `deriveActivityStatus` **不长期停在** `Waiting… / Starting session…`，
   并探测 `snapshotRevisionFloor` 吞帧条件（`revision <= floor` 的 `message.added` / `message.delta`）。
2. **Go 真进程复现**：扩展 `gui/driver_draft_first_turn_live_test.go`（现只断言"10s 内出现含用户文本的事件"），
   记录 Bridge emit 序列，检查是否出现 `snapshot.changed(rev=R)` 之后 `message.added/delta(rev<=R)` 的丢帧组合；
   并在 `snapshot.changed` 后 1s 内查 `Snapshot()` 的 `sessions` 是否含新会话行、`chat.running` 是否置位。
3. **手动冒烟**：按 AGENTS.md §14 起隔离 gui-web/hub/sessiond + fake LLM，新建会话后**不切换**，
   用 `window.__seelexLiveDiag`（dropped / lastDropped / refreshes / gaps）区分"事件没到 / 被丢"与"状态点没写"。

## 测试空白

1. 没有前端 reducer 级用例按真实新会话首轮序列断言最终收敛；
2. 没有用例覆盖 `message.added` / `message.delta` 在 `revision <= floor` 被吞后能否靠终态收敛；
3. 没有用例覆盖 split 下 `session.create`（无板事件）+ 1s 读缓存窗口内新会话行 / 状态的可见性，
   以及 `syncSubscriptionToView` 先读快照后注册 observer 对 `VisibleCatalogEntries(attached)` 的影响；
4. 没有用例覆盖"空草稿首帧 `View` 为空 → `session.draft/status/chat` 为空"对前端补行 / 状态点 / `isDraftSession` 的影响。

现有相关前端测试（`new-session-switch-loading`、`session-status-live`、`session-status`、
`multi-session-switch-freshness`、`session-switch-stale-event`、`queue-and-stream-stall-regression`、
`session-events-recovery`）共 51 条**全部通过**——它们没有覆盖上面四种空白。

## 建议修复顺序

1. 先补机制 1 的前端 reducer 红测（纯前端，最容易复现与钉死）；
2. 再补机制 2 / 3 的 split 侧可见性用例（Go 侧，需真进程 rig）；
3. 修复优先级：让**终态事件能够强制一次收敛**（例如终态 `chat.changed(false)` 允许突破 revision floor 触发刷新），
   比逐个事件放宽 floor 更安全。

## 附：调查过程中已排除项

- 后端没有"新会话永不刷新"的证据：首轮事件在 sessiond 侧确实发布（`application/conversation/turn_start.go:312-331`、
  `application/conversation/stream_runtime.go:132-174`）；
- Go 侧真进程用例 `gui/driver_draft_first_turn_live_test.go:456` 会被 `pluginstest.SkipIfMissing(t)`
  与 `-short` 跳过，常见本地 / CI 环境里并不真正执行。
