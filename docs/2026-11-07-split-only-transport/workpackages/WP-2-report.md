# WP-2 交付报告：前端收敛——身份认领 + liveTurn 卡死解除（G1c）

执行代理：根 Agent 单车道完成（未派遣子代理）。
车道：`gui/frontend/dist/client-state.js` + `running-identity-convergence-regression.test.mjs`（新建）。
未触碰：`protocol.js`（本包未触发"如需"，见 §6）、`components.js`、`app.js`、任何 Go 文件。
未 commit/push/clean/reset。

## 1. 红测首跑输出（先红后绿）

新建 `gui/frontend/dist/running-identity-convergence-regression.test.mjs`（§6 的 5 例），首跑输出：

```text
✔ 运行中事件丢失:回合结束后用户输入只画一行 (5.0316ms)
✖ liveTurn 卡死不阻塞回收:assistant delta 自举 + 回合终态后可回收 (2.7954ms)
✔ 身份认领:权威 client_msg_ids 命中即收编 pending（不依赖正文） (1.5356ms)
✖ 重放不重置认领:同回合 turn.started 重发后权威确认照常生效 (1.1484ms)
✔ 空白差异:overlay 用户行判定经空白规范化,尾随空白不得重复画行 (0.4611ms)
ℹ tests 5  pass 3  fail 2
```

- **首跑红 2 例**：
  - #2 `liveTurn 卡死不阻塞回收`（2 !== 1，空闲回收被 `input=""` 的滞留 liveTurn 阻死）；
  - #4 `重放不重置认领`（2 !== 1，同回合重发 `turn.started` 重建 liveTurn，清掉 durable 身份、把基线换成"此刻全表"，权威确认永远失败 → 重复行 + 回收失效）。
- **首跑即绿 3 例的说明**（诚实记录，非凑数）：
  - #1（事件丢失只画一行）、#3（`client_msg_ids` 身份认领）的乐观投影/身份收编路径本就已存在于 `projectOptimisticSubmissions`，本包把既有内联判据收敛为 `claimPendingByIdentity` 并加红测钉住（防回归钉，未先红）。二者按 WP §6 原样落地并保留为回归钉。
  - #5（空白差异）首跑即绿的原因：用户行重复恰好被既有 `contentCoveredByAuthority`（`normalizeText` 覆盖判定，9f7dcb8a 已有用途）拦截。该例保留为病灶回归钉——它不再依赖"先红"，防止未来把该兜底改窄。
- 修复后同文件 5/5 全绿。

## 2. 变更函数清单（client-state.js）

| 函数/位置 | 变更 | 对应契约（WP §4） |
|---|---|---|
| `acceptSnapshot` | 新增第二放行口：`running=false && terminalSeen && !liveTurnProtectsUnsettledRows(candidate, liveTurn)` 即清 liveTurn（终态后 overlay 无未落盘行时不再滞留） | 不变式 3（liveTurn 终态，任何分支不永久滞留） |
| `durableTurnAcked` | 增加身份命中分支：自举回合（`turn.input` 为空且无乐观用户行）豁免用户侧确认只等助手行；非自举回合统一走 `userRowOnAuthority`（durable 身份 → `client_msg_ids` 命中提交链身份 `submissionClientMsgID` → 无任何身份才正文兜底） | §4-2 "增加身份命中分支" |
| `overlayLiveTurn` | `userPresent` 判定统一走 `userRowOnAuthority`（与权威确认同一判据，确认与去重不会给出两套答案） | §4-3（textUserMatch 调用点改判据） |
| `rememberLiveTurnEvent`（turn.started 分支） | 同 turn 重放守卫：`liveTurn.turnID === turnID` 直接返回，不重建 liveTurn/不重置 durableUser/baselineIDs | 红测 #4 |
| `projectOptimisticSubmissions` | 空闲回收条件 `!running && !liveTurn` → `!running && (!liveTurn \|\| liveTurn.terminalSeen)`（终态即放行；`running=true` 仍绝对阻挡）；pending 身份过滤改走 `claimPendingByIdentity`；回收正文判据折叠空白 | §4-4 + 判据唯一化 |
| 新增 `claimPendingByIdentity(authorityIDs, messageID)` | 唯一新增判定函数：client_msg_id 命中权威集合即认领，绝不按正文 | §4-1 |
| 新增 `userRowTextMatch` / `userRowOnAuthority` / `liveTurnProtectsUnsettledRows` | 支持 | — |
| `rememberLiveTurnEvent`（turn.started/正文一对一兜底）| 既有**字节**正文认领判据收敛为 `normalizeText` 比较 | §8.3 判据一处化（无新判定） |

`createGUIClient` 返回面（`refresh/handleEvent/acceptSnapshot/acceptBaseline/beginSubmission/cancelSubmission/current/appliedSeq`）未变，application 层调用方零改动。

## 3. 删除清单

- `textUserMatch`（原 client-state.js:636–641，逐字节正文判据）——**整函数删除**，全仓 grep 归零。其两个调用点（`durableTurnAcked` 兜底、`overlayLiveTurn.userPresent`）改走 `userRowTextMatch`（`normalizeText` 折叠空白），正文判据实现只剩 `normalizeText` 一处。
- 删旧判据行：`item.text === inputText`（turn.started 认领）、`item.text === String(payload.content)`（message.added 一对一兜底）、`durableUserTexts.has(item.text)`（空闲回收）——三处均为既有判据的字节实现，收敛到 `normalizeText`，**没有新增任何按正文猜身份的判定**。

## 4. normalizeText 使用范围审计（不变式 2）

修复后 `normalizeText` 的调用点（除定义外 12 处）全部落在既有用途的收敛面，无扩大：

- 空闲回收（2 处，9f7dcb8a 已有用途）；
- overlay 覆盖判定（`assistantSettledRow`、`contentCoveredByAuthority`，4 处，9f7dcb8a 已有用途）；
- 正文认领退化路径（turn.started 认领 / message.added 一对一兜底 / `userRowTextMatch`，6 处）——均为**既有**"无身份时一对一正文认领/确认"判据的字节实现收敛，判据数量减 3；
- `protectsUserRow` 的 `normalizeText(input) !== ""` 只判定"是否存在乐观用户行需要守护"（自举回合豁免），不参与任何内容比较。

## 5. 既有回归同绿证明

```text
node --test gui/frontend/dist/duplicate-convergence-regression.test.mjs
  gui/frontend/dist/conversation-pending-submission-regression.test.mjs
  → tests 10, pass 10, fail 0（两文件 4 例 + 5 例 + 各自既有用例同绿）

node --test gui/frontend/dist/*.test.mjs
  → tests 1179, pass 1179, fail 0, skipped 0
```

全量通过，含（关键冲突面核对）：`conversation-domain-regression.test.mjs` 的"terminal chat.changed keeps streamed rows until a durable snapshot acknowledges them"（终端通知先于持久提交流式行不消失，未回退）、"a repeated prompt cannot be acknowledged by an older turn"（9f7dcb8a 基线排除边界，未回退）、同 id 重订阅/水平线复位、message.delta 拒写用户行等全部保持绿。"运行中绝不按内容回收"边界未回退：回收仍以 `running=true` 一票否决，终态放行只发生在 `chat.running=false` 之后。

## 6. protocol.js 决议（WP §5 "如需"项）

**未修改**。§4 条目"`turn:X:user` 临时行的收编允许按身份（不强制依赖 request_id 对齐）"在本包内评估为不可落地：当前 raw 载荷（无 request_id 的 `message.added`/`turn.started`）不携带任何身份载体（`client_msg_ids`/真实 id 映射），protocol.js 又是零闭包纯函数、无 pending 提交状态——任何"按其它信号收编临时行"的判据都退化为按正文猜身份，直接撞本包硬约束（"不新增按正文猜身份的判据"）。该能力依赖 WP-1 把真实 id 送进提交链/事件载荷，届时按身份一行即可放开；本包按"id 可能缺席"的退化路径（正文一对一兜底 + 空闲终态回收）已保证无重复行。

## 7. 阻塞项与未决语义

无阻塞项。两点如实记录：

1. 红测 3 例首跑即绿（原因见 §1），其性质为回归钉；真正的先红后绿由 #2/#4 完成。
2. 工作区存在其它工作包的未提交改动（WP-1 车道 Go 文件、context-usage 面板等，见 `git status`）；本车道未触碰其中任何文件，交付边界以本报告 §1 表格为准。

## 8. 验证命令与结果汇总

```text
node --test gui/frontend/dist/running-identity-convergence-regression.test.mjs   # 5/5 绿（修复后）
node --test gui/frontend/dist/*.test.mjs                                        # 1179/1179 绿
```
