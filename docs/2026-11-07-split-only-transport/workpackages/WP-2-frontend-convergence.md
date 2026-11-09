# WP-2：前端收敛——身份认领 + liveTurn 卡死解除（G1c）

> 工作包契约：一波流完成，不问后续问题；遇到"未决语义/文件冲突"立即停止并报告（AGENTS §11.8）。
> Token 预算：~200k。**禁止 commit/push**。**硬约束：不新增任何"按正文猜身份"的判据**（用户已定案），文本匹配判据只许收敛为一处。

## 1. 目标（一句话）

会话运行中，用户刚提交的输入在会话流**只出现一次**：乐观行被权威行按身份（client_msg_ids/message_id）收编，liveTurn 不再卡死，文本匹配判据全仓只剩 `normalizeText` 一处。

## 2. 寓言（当前 vs 目标）

当前：剧场里，提词员替演员先喊了一遍台词（乐观回显），正式字幕机稍后也打出同一句（权威行）。两个台词必须"一字不差"剧院才肯认是同一句——可是 split 剧场里提词员喊话时不带文稿（liveTurn.input 为空），逐字比对永远失败，于是**谢幕铃（空闲回收）永远不响，提词员那句台词永远挂在台上**；观众看到同一句话出现两次，还配着"这一轮还没有 LLM 回复"的空提示牌。

目标：每句台词都带**页码**（client_msg_id）。字幕机打出第 42 页，提词员手里的也是第 42 页——页码一对上就收编，不需要逐字背台词；就算字幕机丢了帧，回合终态钟一响，没被认领的提词稿也会被撤下台。全剧院只有一种比对规则（normalizeText），且只当页码缺失时的最后兜底。

## 3. 领域模型

- 归属：**前端收敛层（client-state）**——权威事实（快照/事件）与本地乐观投影的合并。
- 不变式：
  1. 认领优先级：`client_msg_ids` 命中（身份，权威）→ 无身份时退化为既有"一对一正文认领"（已钉于 `conversation-pending-submission-regression.test.mjs`，不改其判据）；
  2. 内容网（normalizeText）**不得扩大使用范围**——只保持 9f7dcb8a 已有的 overlay 覆盖判定 + 空闲回收两个用途；
  3. liveTurn 生命周期必须有终态：回合完成（turn.completed / turn.failed / 权威用户行落地 / running→false）即清，任何分支不得让它永久滞留；
  4. 重复的判定永远是"同一身份出现两次"，不是"相同文字出现两次"。
- 刻意不属于：后端身份贯通（WP-1）、持久队列（G1a 已完成）。

## 4. 契约

无新增 wire 契约。前端消费的身份来源已经存在：
- 权威用户行的 `client_msg_ids`（`contract/protocol/message.go:21-24`）；
- WP-1 落地后提交链会携带真实 id（本包按"id 可能缺席"编程，缺席走退化路径）。

内部契约（JS 模块内）：
- `client-state.js` 新增 `claimPendingByIdentity(authorityIDs, messageID)`——唯一新增判定函数；
- `textUserMatch`（逐字节，:636-641）**删除**，其唯一调用点改用 `normalizeText`（:647 附近已存在）——同一判据一处函数（AGENTS §8.3）；
- `durableTurnAcked`（:469-474）增加身份命中分支，`durableUser == nil` 时的 textUserMatch 兜底改走 normalizeText；
- 空闲回收条件 `!running && !liveTurn`（:561-568）改为 liveTurn 有终态即清（保留"运行中绝不按内容回收"的队列语义边界——9f7dcb8a 判例不得回退）。

## 5. 文件面（独占车道）

| 文件 | 动作 | 效果 |
|---|---|---|
| `gui/frontend/dist/client-state.js` | 改 | 身份认领 + liveTurn 终态 + textUserMatch 并入 normalizeText |
| `gui/frontend/dist/protocol.js`（:130-155，如需） | 改 | `turn:X:user` 临时行的收编允许按身份（不强制依赖 request_id 对齐） |
| `gui/frontend/dist/client-state.test.mjs`（或新建 `running-identity-convergence-regression.test.mjs`） | 先红后绿 | 见 §6 红测 |

**不碰**：`components.js`、`app.js`（渲染层）、任何 Go 文件。

## 6. 红测（先红后绿，全在 node --test）

1. **运行中事件丢失只画一行**：`beginSubmission(id,T)` → 扣下 `message.added(user)` → `chat.changed(running=true)` → 带权威用户行（**不带** client_msg_ids）的快照刷新 → `chat.changed(running=false)` → 断言 role=user 含 T 的行 === 1；
2. **liveTurn 卡死不阻塞回收**：`beginLiveTurn(input="")` 自举路径 → 回合终态事件 → 断言 liveTurn 清空、空闲回收可执行；
3. **身份认领**：权威行带 `client_msg_ids:["c1"]` → 对应 pending 被认领（不依赖正文）；
4. **重放不重置认领**：重发 `turn.started`/`message.added` 过 `rememberLiveTurnEvent` → 不重置 baselineIDs、不产生重复行；
5. **空白差异**：`turn.started.input` 带尾随空白 vs 权威行规范文本 → overlay 后 user 行 === 1（textUserMatch 逐字节病灶的回归钉）。

既有回归必须同绿：`duplicate-convergence-regression.test.mjs`（4 例）、`conversation-pending-submission-regression.test.mjs`（5 例）。

## 7. 验证命令

```text
node --test gui/frontend/dist/*.test.mjs        # 1157 用例基线全绿
```

## 8. 交付格式（写入本目录 `WP-2-report.md`）

红测首跑输出、变更函数清单、删除清单（textUserMatch）、既有回归同绿证明、阻塞项。

## 9. 红线

- 不碰任何 Go 文件（WP-1 车道）；
- 不扩大 normalizeText 的使用范围（判据唯一化是收敛不是扩张）；
- "运行中绝不按内容回收"的 9f7dcb8a 边界不得回退；
- 收敛若依赖 WP-1 的 id（尚未合入），按"id 可能缺席"编程，不得假设它一定在。
