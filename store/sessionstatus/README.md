# store/sessionstatus — 逐会话展示状态事实的全局账本

**职责**：记住两格**观察面事实**，供侧栏状态点投影——

| 字段 | 含义 | 谁写 | 谁清 |
|---|---|---|---|
| `unread` | 这一轮已经跑完、但我还没看过 | 回合终态（`running → idle` 且不是视图会话） | 用户打开该会话 |
| `failure_kind` | 上一轮为什么挂（**模型原因**分类） | 同一终态转换上的失败分类 | 用户重试（新回合开始）/ 删除会话 |

`UpdatedAt` 随每次变更刷新，只用来看"这格有多旧"。

**不负责**：不判"这一轮跑完没有"（`running` 由调用方从权威 `ChatState` 喂进来）、不判
失败属于哪一类（分类器由组合根注入）、不做目录投影、不碰会话正文与 `status`。

## 拥有者与写者（2026-12-11 F4）

- **owner 与唯一写者 = hub**：`boot/hubapp` 构造并 `Load` 本账本，`application/hub/server`
  在宿主上报 `session.status*` 与 `session.delete` 时调用本包方法，串行 `Flush`。
- **sessiond 只上报观察**：`boot/sessiondapp` 不再 `NewTable`、不再写
  `session-status.jsonl`——旧实现让每个会话宿主进程各开一份账本写同一个 JSONL，
  等于"同一件事 N 份写者"（AGENTS §8）。
- 结构门禁：`e2e/session_status_single_writer_test.go`（`sessionstatus.NewTable(` 只允许
  出现在 `boot/hubapp/`，`boot/sessiondapp/` 不得 import 本包）。
- 数据文件路径与格式不变（滚动升级时新 hub 读回的仍是旧 sessiond 写下的那份）；
  但旧 sessiond 不会上报观察，它写入的后续变化 hub 看不到（release notes 登记）。

端口由消费方声明：`application/hub.SessionStatusLedger`；`*Table` 结构满足它
（`Facts`/`Running`/`ResetRunning` 是读形状与运行期生命周期，判据仍只有 `NoteChat` 一份）。

## 落盘形状

一条全局 JSONL：`<store>/session-status.jsonl`（与 `scheduled-tasks.jsonl` 同级，
**不按项目分区**——这两格事实只服务跨项目的侧栏观察）。一行一变更，后写覆盖先写，
墓碑行（`deleted: true`）删除该 id，没有收尾换行的残尾按未提交丢弃。

范式照抄 `store/schedule`：**不新增第二套持久化机制**。

## 内存 L1 + 串行落表

```text
NoteChat / MarkViewed / Forget   →  只改内存 rows（可在任何锁内调用，不做 IO）
                                 →  登记一条待落表（order + dirty，按 id 去重）
Flush()                          →  单写者：按登记顺序拼整行 → 一次追加 → 一次 sync
                                 →  失败保留待落表（下次重试），成功清队列
```

- **为什么写面不做 IO**：唯一写入点（`application/hub/server` 的 `applySessionStatusFacts`）
  可能在连接收件路径上被调用，在锁下做磁盘 IO 会把一次 fsync 的延迟摊到每个实时事件上。
- **为什么不是一个 goroutine**：没有后台写者就没有关闭/泄漏面；落表由回合边界驱动，
  一次 ≤ 有事实的会话数行，量级不值一个常驻协程。
- **为什么读不落盘**：`Get/Snapshot/Facts/Running` 读穿 L1，`session.list` 投影路径零 IO。

## 转换判据（`NoteChat` 是唯一入口）

| 观察 | 效果 |
|---|---|
| `running = true` | 立刻清 `failure_kind`（用户重试 / 又发一条 → 红点马上消失） |
| `running → idle` 且**不是**视图会话 | `unread = true` |
| `running → idle` 且是视图会话 | 不标未读（人就在看它） |
| 首次观察到空闲（冷启动 / 刚打开） | 只对齐已有失败事实，**不**凭它标未读 |

`running` 是**运行期**事实（不落盘）：只用于识别"真终止转换"，重启后由第一次观察重建。
hub 的账本比单个宿主进程活得久，所以 `host.register`（宿主换代）与断连/退场会调
`ResetRunning` 清掉上一任的运行期事实——否则新宿主第一次观察到的空闲会被误判成
"跑完了"（假绿点）。`Forget` 幂等：没有事实时返回 false，不写第二份墓碑。

## 用例

```text
go test ./store/sessionstatus/ -race
```

覆盖：真转换才标未读 / 视图会话不标 / 打开只清未读不清失败 / 重试立刻清失败 /
墓碑重载后消失 / 未读与失败跨重启存活 / 同会话多次变更合并成一行 / 并发写不丢不炸 /
未绑定文件即纯内存 / `nil` 安全。
