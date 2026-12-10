# 会话状态点（session status indicator）设计与验收清单

创建：2026-12-10
状态：**M1 已实现**；M2（后端事实：未读 / 模型原因失败）已在 486be70c 落地，并由 F4
（2026-12-11）把事实 owner 从各 sessiond 收口到 hub、广播到前端。所有权、传输、兼容矩阵
与红测见 [`../2026-12-10-session-status-facts/plan.md`](../2026-12-10-session-status-facts/plan.md)；
本文件 §4 M2 的"谁写账本"描述以那份文件为准（转换判据本身未变）。

本文件按 `AGENTS.md` §12 的固定章节编写，是执行者的验收清单，不是说明书。

## 0 工程纪律

本变更的硬约束：

1. **契约先行**：M1 不改任何后端契约、JSON、持久化或 wire 形状——它只消费 `contract/protocol`
   已经下发的 `SessionInfo.status` / `approval_count`。M2 若要引入 `unread` / `failure_kind`，
   必须先改 `contract/protocol/state.go` 与红测，再改生产代码（§4 已登记）。
2. **先红后绿**：`gui/frontend/dist/session-status.test.mjs` 的结构门禁先跑到红（M1 前 `app.js`
   的行首图标还是 `icon("message", 13)`、派生器不存在），实现后转绿。
3. **单一实现**：状态点的**唯一判据**是 `deriveSessionTone`（`session-status.js`）。渲染层不得
   再写第二份 `if status === "running"` 的颜色判断；`sessionStatusLabel`（`app.js`）只服务文字
   chip，与状态点词表**互斥**（用例钉住：两者不同时覆盖同一个 `status` 词）。
4. **删除顺序**：先接线新渲染（`sessionRow` 读状态表），再删旧行首图标，最后跑全量前端用例；
   编译门槛是 `node --test gui/frontend/dist/`（ES module 无构建步骤，语法错误即红）。
5. **备份/数据**：本批不删除、不移动任何用户数据（无 `.seelex`/`dist` 清理动作）。
6. **commit 边界**：不 commit、不 push；改动面 = 新增 2 个前端文件 + 修改 `app.js`/`styles.css`
   + 本文件 + `gui/frontend/README.md`。
7. **迁移与告警**：M1 无破坏性变更；M2 若新增 wire 字段必须是**可选字段**（`omitempty`），
   旧前端忽略未知字段、旧后端缺字段时状态点退化为 `idle`。

## 1 灵感 + 模型

### ① 外部灵感

| 来源 | 抄哪一条 |
|---|---|
| Slack / Teams 的 presence dot | 行首一个 7–8px 语义色点，颜色即状态，不占标题宽度 |
| VS Code 的 SCM / 运行装饰徽标 | 同一行只允许一个活动信号，不叠两套（对应本仓宪法 §0.2-6） |
| Linear 的 issue state dot | 状态色固定成一小套语义色，token 化，不在组件里写死色值 |
| 本仓 `docs/gui/FRONTEND-CONSTITUTION.md` §6「左侧会话行」 | 状态点允许存在，但**静止行不得持续动画** |

### ② 目标领域模型（愿景）

会话列表是"Agent 工作过程的观察面"（宪法 §0.1）。用户切走以后，没有任何一处告诉
他"这一行现在在跑、在等我拍板、已经跑完但我没看、还是模型挂了"。愿景是：

> 侧栏每一行会话在行首有一个语义色点。**不看标题、不点开、不 hover**，就能判断这一行
> 现在处于哪种状态，以及是否需要我立刻介入。

### ③ 可验收效果

1. `running` / `queued` / `restoring` → 蓝点（`--status-info`）；
2. `waiting for user decision`（`awaiting_approval` 或 `approval_count > 0`）→ 黄点（`--status-running`）；
3. 已完成但用户未读 → 绿点（`--status-done`）；
4. 模型原因失败（宕机 / 欠费 / 超时 / 额度耗尽）→ 红点（`--status-failed`）；
5. 其余（`idle` / `archived` / 未知词）→ 中性灰点（`--status-idle`），低强调；
6. 状态点是**静止**元素：不在静止行循环动画，只做一次语义色切换（宪法 `A08`）；
7. 文字 chip **只**保留状态点表达不了的两个词（`草稿` / `已归档`），其余状态不再有文字徽标
   ——同一个状态不同时出现色点与徽标（宪法 §0.2-6 低装饰密度）。

> M1 已落地 1/2/5 与 6（事实来自后端权威 `session.status` + `approval_count`）；
> 3 和 4 需要后端新事实，见 §4 M2。

### ④ 伪代码

```text
# 写入侧（每次快照/目录刷新一次，来自 renderSessions）
for row in directory_rows:
    write_l1(row.id, {status, approvalCount})     # 合并进内存 L1，同 tick 可读
prune_l1(keep = ids(directory_rows))              # 有界：不在册的行丢掉

# 串行落表（单写者，FIFO，一次一格）
while order not empty:
    id = order.shift()
    table[id] = l1[id]                            # 全局表 = 一份记录
    commits += 1
# 落表完成后才允许读表；渲染期读的是 L1（读穿）

# 派生（唯一判据）
def tone(facts):
    if facts.status == "awaiting_approval" or facts.approvalCount > 0: return awaiting
    if facts.status in {running, queued, restoring}:                  return running
    if facts.failureKind != "":                                       return failed
    if facts.unread:                                                  return unread
    return idle

# 渲染（sessionRow 行首）
<span class="session-status-dot is-{tone}" role="img" aria-label="{label}">
```

### ⑤ 设计模式

| 模式 | 解决什么问题 |
|---|---|
| 派生器（derived projection） | 状态点不是第二份状态源，只是权威事实的展示派生；词表只有一处，避免漂移 |
| 写回缓存（write-behind L1） | 渲染期同 tick 写入即可读到（不会出现"本次刷新还是旧颜色"），且不要求调用方等待落表 |
| 单写者 FIFO（串行落表） | 同一会话被多个写作方（目录刷新 / 当前会话实时事实）先后写入时，落表顺序 = 写入顺序，收敛确定；一次刷新只对齐一次，不产生 O(n²) 重算 |
| 词表互斥（dot vs chip） | 同一个"状态"不会既有色点又有文字徽标 —— 低装饰密度（宪法 §0.2-6） |

### ⑥ 需要改动的文件

| 层 | 文件 | 动作 |
|---|---|---|
| 前端派生器（新增） | `gui/frontend/dist/session-status.js` | 全局状态表 + L1 + 串行落表 + `deriveSessionTone` + `renderSessionDot` |
| 前端用例（新增） | `gui/frontend/dist/session-status.test.mjs` | 派生优先级 / L1 读写 / 串行落表 / prune / 渲染 / 结构门禁 |
| 前端渲染 | `gui/frontend/dist/app.js` | `renderSessions` 写事实；`sessionRow` 行首画状态点；chip 收窄 |
| 前端样式 | `gui/frontend/dist/styles.css` | `.session-status-dot` + 4 个语义色（全部复用既有 `--status-*` token） |
| 文档 | `gui/frontend/README.md` | 登记新模块的生态位 |
| 后端（M2，待裁决） | `contract/protocol/state.go`、`application/session/viewstate`、`application/session/state` | 新增 `unread` / `failure_kind` 事实 |

## 2 调研依据与架构

### 2.1 现有条款摘要（本批直接引用的）

- `AGENTS.md` §1：`gui/` 只能通过 Application API 消费状态与提交操作，不复制业务状态机
  → 状态点只能消费 `SessionInfo`，不得在前端推断"这一轮跑完了没有"。
- `AGENTS.md` §8-1：动手前先找既有实现 → 已有 `activity-status.js`（**当前会话**的活动派生）
  与 `protocol.SessionInfo.status`（**目录行**的可见状态）。本批不新建第二套状态机。
- `FRONTEND-CONSTITUTION.md` §1.3 `A08`（running → done/failed 只切语义色）、§1.5（禁止呼吸点
  代替状态）、§6（左侧会话行状态点静止不循环）、§7.3（不新增第二份 status 映射）。

### 2.2 包级架构（前端 dist 内，M1）

```mermaid
graph LR
    snapshot["client-state.js<br/>Snapshot / 事件 reducer"] --> app["app.js<br/>renderSessions / sessionRow"]
    app -->|writeRows / prune / drain| table["session-status.js<br/>全局表 + L1 + 串行落表"]
    table -->|read + deriveSessionTone| app
    app -->|renderSessionDot HTML| dom["#session-list"]
    css["styles.css<br/>.session-status-dot + --status-*"] -.-> dom
    proto["contract/protocol.SessionInfo<br/>status / approval_count"] --> snapshot
```

依赖方向：`app.js → session-status.js`（单向）；`session-status.js` 不 import 任何 DOM/状态模块
（与 `activity-status.js` 同一纪律：纯函数 + 内部内存表）。

### 2.3 数据流（一次目录刷新）

```mermaid
sequenceDiagram
    participant B as 后端 (sessions.changed → 重拉快照)
    participant A as app.js renderSessions
    participant T as session-status.js
    participant R as sessionRow
    B->>A: snapshot.sessions[]（权威 status / approval_count）
    A->>T: writeRows(items)  # 进 L1
    A->>T: prune(ids)        # 有界
    A->>T: drain()           # 串行落全局表，单写者
    A->>R: 每行渲染
    R->>T: read(id)          # 读穿 L1
    R->>R: deriveSessionTone → renderSessionDot
```

判定发生点：`deriveSessionTone`（唯一）。跨包边界：`contract/protocol.SessionInfo` →
`client-state.js` → `app.js` → `session-status.js`。

## 3 现状与缺陷

### 3.1 现状结构

| 事实 | 位置 | 形状 |
|---|---|---|
| 目录行可见状态 | `contract/protocol/state.go` `SessionInfo.Status` | `draft/idle/running/queued/awaiting_approval/archived/restoring` |
| 待批数 | 同上 `ApprovalCount` | int |
| 状态唯一判据（后端） | `application/session/state/visible_status.go` `ProjectVisibleStatus` | 纯函数 |
| 目录行富化 | `application/session/viewstate/session_runtime.go` `EnrichDirectoryRowsLocked` | 逐行叠加 status/approval/resident |
| 后台会话状态推送 | `application/assembly/session_scope.go` `publishSessionStateChanged` | 进程级 `sessions.changed` → 前端重拉 |
| 会话行渲染 | `gui/frontend/dist/app.js:3163` `sessionRow` | 行首 `icon("message", 13)` + 标题 + 右侧文字 chip |

### 3.2 编号缺陷表

| # | 现象 | 根因 | 证明它的红测 |
|---|---|---|---|
| D1 | 侧栏会话行**看不到状态色**：只有右侧一个文字 chip，且 `idle` 完全没有信号；行首是一个与状态无关的 `message` 图标 | `app.js:3163` `sessionRow` 行首固定 `icon("message", 13)`，状态只走 `sessionStatusLabel` 文字 | `session-status.test.mjs::app.js 会话行首必须是状态点（不再画 message 图标）` |
| D2 | 状态→颜色的判据若散在渲染层，会与 `activity-status.js`/`sessionStatusLabel` 形成**第二份状态映射** | 无单一派生器；`sessionStatusLabel` 与颜色映射天然会漂移 | `::状态点词表与文字 chip 词表互斥` |
| D3 | 一次刷新里"写事实"与"读事实"没有共同承载：渲染期只能读快照原字段，多写作方（目录刷新 / 当前会话实时事实）先后写入无确定顺序 | 没有全局状态表，也没有落表顺序 | `::L1 写入后同 tick 可读，落表前全局表不变`、`::串行落表按写入顺序，一次一格` |
| D4 | 未读状态**根本不存在**：`SessionInfo` 没有 `unread` 字段，全仓 Go 只有 dot 派发账本有 `UnreadCount` | 缺后端事实（M2） | 见 §4 M2（本批不实现，故不列为已修缺陷） |
| D5 | 模型原因失败在目录行**不可见**：`chat.error` 只随**当前会话**快照下发 | 缺后端逐会话终态失败事实 + 归类（M2） | 见 §4 M2 |

D1–D3 在本批转绿；D4/D5 需要后端契约变更，按 §9 设计门禁留给 M2 并先向用户报告冲突与候选项。

### 3.3 缺陷 ↔ 用例对应

- D1 → 结构门禁（`app.js` 里 `renderSessionDot(` 恰好 1 处，`sessionRow` 不再出现 `icon("message"`）；
- D2 → 词表互斥用例 + `surface` 检查（颜色只出现在 `styles.css`）；
- D3 → 状态表三条行为用例（L1 读穿 / 串行落表 / 同会话合并）。

## 4 里程碑与测试

### M1 前端状态点（本批，已实现）

验收门（全部通过才进下一步）：

1. `node --test gui/frontend/dist/session-status.test.mjs` 全绿；
2. `node --test gui/frontend/dist/` 全量绿（无回归）；
3. `sessionRow` 行首是状态点，置顶星标仍在；
4. chip 只覆盖状态点不表达的词（`draft`/`archived`）；`queued`/`restoring` 的精确词由状态点的
   可访问名称承担（`排队中`/`恢复中`），不再另起徽标。

新增测试矩阵：

| 用例 | 断言 |
|---|---|
| 派生优先级 | awaiting > running > failed > unread > idle；`approval_count>0` 也落到 awaiting |
| 词表容错 | 大小写/空白、未知词 → `idle`；缺字段不抛错 |
| L1 读穿 | `write` 后 `read` 立即可见；`committed()` 仍为空 |
| 串行落表 | `drain()` 后按写入顺序逐格进全局表；`pending()===0` |
| 同会话合并 | 同一 id 连写 3 次 → 全局表 1 格、值 = 最后一次 |
| prune | 不在册的行被丢弃，`size` 收缩 |
| 渲染 | 含 `is-<tone>`、`data-session-tone`、`aria-label`；**不含** `animation`/`transform` |
| 结构门禁 | `app.js` 行首状态点唯一；`sessionRow` 无 `icon("message"` |
| 词表互斥 | 状态点覆盖的 `status` 词与文字 chip 的 `status` 词不重叠（chip 只剩 `draft`/`archived`） |

旧测试翻新清单：

| 文件 | 动作 |
|---|---|
| `session-title-display.test.mjs` | 保留（读 `sessionDisplayTitle`，与本批无交集） |
| `sidebar.test.mjs` | 保留（结构门禁读 `app.js` 文本，行首图标不属于它的断言行） |
| `style-baseline.test.mjs` | 保留；本批新增 CSS 只用既有 token 与 `var(--dur-fast)` |
| `layer-scale.test.mjs` | 保留（本批不新增浮层） |
| `session-pin-ui.test.mjs` | **改一条断言**（不删用例）：第 2 个用例原本逐字钉住 `… : icon("message", 13)}`（非置顶行的前导图标）。前导图标现在恒为状态点，断言改成「置顶行 = 星标 + 状态点；非置顶行 = 只有状态点」——判据仍是"置顶行只有一个额外前导信号"，没有放宽。同名用例第 1 条（`doesNotMatch` 反向断言）保持原样且仍然成立。 |

### M2 后端事实：未读 + 模型原因失败（已实现，2026-12-10 用户裁决后落地）

**用户裁决（本条即判据来源）**

1. 未读**跨重启持久**；
2. `context_exhausted` **算**模型原因（窗口满了会自动压缩，走到这里说明压缩也没兜住，
   属极端情况兜底，红点比静默失败诚实）；
3. 红点清除时机 = **用户重试 / 删除会话**；打开会话只清绿点，**不清**红点。

**契约**

`contract/protocol/state.go` `SessionInfo` 增：
`Unread bool \`json:"unread,omitempty"\``、`FailureKind string \`json:"failure_kind,omitempty"\``。
两者 `omitempty`：未装配账本 / 无事实时 wire 逐字不变。

**持久账本（新 store 域，一份）**

`store/sessionstatus`：全局 JSONL（`<store>/session-status.jsonl`），一行一变更、墓碑删除、
残尾丢弃——范式照抄 `store/schedule`（不新增第二套持久化机制）。内存 **L1** + **串行落表**：
`NoteChat/MarkViewed/Forget` 只改内存（可在任何锁内调用、不做 IO），`Flush()` 是单写者，
一次拼行、一次追加、一次 sync，失败保留队列重试。

**唯一写入点与转换判据**

`application/assembly/session_scope.go` 的 `publishChatStateFor`（每次 chat 状态变化、**锁外**）
→ `syncSessionStatus` → `NoteChat`。规则：

- `running → idle` 的**真转换**且该会话不是视图会话 → `Unread = true`；
- 同一转换上带分类 → `FailureKind`；`running = true`（重试/又发一条）→ **立刻**清 `FailureKind`；
- 打开会话（`MarkViewIntent`）→ 只清 `Unread`；删除会话（`DeleteRecord` 成功后）→ `Forget`。

**失败归类：不新建词表，只在组合根合并**

`boot/sessiondapp/session_status_ports.go` 的 `ModelFailureKind(err)` =
`account.ClassifyFailure`（`quota_exhausted` / `auth_rejected`）优先，否则
`contract.ClassifyProviderFailure`（`context_exhausted` / `invalid_history` / `timeout` /
`server_unavailable`）。应用层不 import backend，所以"合并"只能在装配点发生；两份词表各只有
一份实现。分类入参是 `chat.Error` 文本——它就是 `turnErr.Error()` 的原样投影，而两套判据本身
都是文本匹配，判据一点不变。

**投影点**

目录行富化的最后一层装饰：`enrichSessionStatusFacts(EnrichDirectoryRowsLocked(rows))`，
两个 `EnrichRows` 闭包共用同一份实现（不在 viewstate 再写一次投影）。

**未装配即缺省**

`ExternalPorts.SessionStatus` 零值时不报错：目录行不带这两格事实，状态点退化为只按
`status` 上色——不伪造。

## 5 验证与保障

- **前端门禁**：`node --test gui/frontend/dist/session-status.test.mjs`；
  `node --test gui/frontend/dist/*.test.mjs` 全量（1486 pass / 0 fail）。
- **后端口禁**：`go build ./...`；`go test ./store/sessionstatus/ ./application/assembly/
  ./boot/sessiondapp/`（账本转换语义 / 目录行投影 / 合并判据 / 单写点）。
- **性能**：每个会话行一次 `Map.get`（O(1)），一次刷新一次 `writeRows` + 一次 `drain`；
  无 O(n²)。状态表以 `prune` 为界，规模 = 当前工作区会话数。后端账本读穿内存 L1，
  落表按回合边界串行，行数与"有事实的会话数"同阶。
- **锁竞争/并发**：前端单线程；`drain()` 用 `flushing` 标志防止重入，落表期间的新写入
  进下一轮 FIFO（不会丢，也不会与当前轮交错）。后端 `Table` 自持 `sync.Mutex`；
  写入点（`publishChatStateFor`）在 `ViewMu` **锁外**，不在视图锁下做磁盘 IO。
- **数据竞争**：`go test ./store/sessionstatus/ -race`（并发 `NoteChat` + `Flush`）。
- **上游接入口**：`renderSessions`（`app.js:2648`）→ `sessionRow`（`:3163`）：结构用例
  `app.js 会话行首必须是状态点` 证明消费真实发生；`SessionInfo.status` 的消费者是
  `client-state.js` 的 snapshot，不由前端推断。后端 `Unread/FailureKind` 的消费方是
  `session-status.js` 的 `writeRows`（读 `unread` / `failure_kind`）。
- **反孤立门禁**：前端 `SESSION_TONE` 的每个值都必须被 `renderSessionDot` 的 class 与
  `SESSION_TONE_LABELS` 覆盖（用例逐个枚举，新增词而没接线即红）；后端
  `TestSessionStatusHasSingleWritePoint` 钉住"写入点唯一且落在 `session_scope.go`"。

## 6 红测复跑

复跑命令：

```text
node --test gui/frontend/dist/session-status.test.mjs
node --test gui/frontend/dist/
```

| 缺陷 | 期望 | 复跑结果 |
|---|---|---|
| D1 | 结构门禁从红转绿 | 红：`renderSessionDot(` 在 `app.js` 里 0 处（`0 !== 1`）；绿：14/14 通过 |
| D2 | 词表互斥用例绿 | 绿（`SESSION_CHIP_STATUSES` 只剩 `archived`/`draft`） |
| D3 | 状态表三条行为用例绿 | 绿（L1 读穿 / FIFO 落表顺序 `["s-b","s-a","s-c"]` / 同会话合并 1 格） |

实测输出（2026-12-10）：

```text
$ node --test gui/frontend/dist/session-status.test.mjs
tests 14  pass 14  fail 0

$ node --test "gui/frontend/dist/*.test.mjs"
tests 1486  pass 1486  fail 0    (duration_ms 20782)

$ node --check <%TEMP%>/seelex-app-check.mjs      # app.js 以 .mjs 副本做 ESM 语法检查
parse ok: app.js (ESM)
```

`app.js` 里的唯一调用点（`sessionRow`）：

```js
const facts = sessionStatus.read(session.id);
const dot = renderSessionDot(resuming ? { ...facts, status: "restoring" } : facts);
```

判定标准是"行为变正确"（行首真的画出语义色点、落表顺序真的等于写入顺序），
不是"断言被放宽"。
