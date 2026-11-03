# M2 · 板侧方法面三处对照（session / turn）

> 判据来源：`WORK-PLAN.md` §2 D25（按 GUI 按键链搬运、非必要不新增方法）、§4.2。
> 本表是 `wi-m2-session-turn` 的交付物之一：**每一格都要能落到文件/行**，不许写"应该没问题"。
> 三处 = ①板侧 handler（`application/hub/server/methods.go` + `lru_rpc.go` 的方法表）
> ②驱动 wire 实现（`driver/hubclient/*.go`）③端口声明（`driver/port/*.go`）。

## 1. 现状对照（2026-11-03，改动前）

| 面 | 板侧方法常量 | 板侧 handler | 驱动 wire 实现 | 端口声明 | 结论 |
|---|---|---|---|---|---|
| 会话目录 | `session.list` | ✓ `handleSessionList` | ✓ `Client.ListSessions` | `port.Catalog` | 三处齐 |
| 会话一屏 | `session.snapshot` | ✓ | ✓ `Client.Snapshot` | `port.Reads` | 三处齐 |
| 事件翻页 | `session.history` | ✓ | ✓ `Client.History` | `port.Reads` | 三处齐 |
| 新建会话 | `session.create` | ✓ `handleSessionCreate` | **✗ 无** | `port.DraftStarter.Begin`（只回 error） | **缺驱动面** |
| 唤醒会话 | `session.resume` | ✓ `handleSessionResume` | **✗ 无** | `port.SessionResumer.Resume`（只回 error） | **缺驱动面** |
| 显式淘汰 | `session.evict` | ✓ `handleSessionEvict` | **✗ 无** | `port.SessionDeleter.Delete`（名字对不上） | **缺驱动面 + 命名不一致** |
| 钉住 | `session.pin` | ✓ `setPinned(true)` | **✗ 无** | 无（`SessionMetaWriter` 只管别名/排序） | **缺驱动面** |
| 取消钉住 | `session.unpin` | ✓ `setPinned(false)` | **✗ 无** | 同上 | **缺驱动面** |
| 展示元数据 | `session.meta`（板侧字面量，**无 contract 常量**） | ✓ | **✗ 无** | `port.SessionMetaWriter.SetSessionMeta` | **协议常量缺失** |
| 起回合 | `turn.on` | ✓ | ✓ `Client.StartTurn` | `port.Turns` | 三处齐 |
| 停回合 | `turn.off` | ✓ | ✓ `Client.StopTurn` | `port.Turns` | 三处齐 |
| 裁决待决 | `interaction.answer` | ✓ | ✓ `Client.AnswerInteraction` | `port.Answers` | 三处齐 |
| 会话分叉 | 无板侧方法 | — | — | `port.SessionForker.ForkLatest` | 端口有声明、板上无方法（早于此轮） |
| 会话归档 | 无板侧方法 | — | — | `port.SessionArchiver.Archive` | 同上 |

## 2. 本轮处置

**做**：把这五个已存在的板侧方法在驱动面补齐，形状集中到 `contract/hub/session.go`
（原来是板侧私有 `sessionCreateResult` 之类，只有板知道；驱动接上之后同一份 JSON
有第二个读者，按 §5.2-2 搬到契约里，json tag 逐字不变 ⇒ 不动协议版本）。

- `contract/hub/session.go`（新）：`SessionCreateParams/Result`、`SessionRefParams`、
  `SessionEvictResult`、`SessionPinParams/Result`、`SessionResumeResult`。
- `driver/port/session.go`：新增 `port.SessionLifecycle`（四条：
  `CreateSession` / `ResumeSession` / `EvictSession` / `SetSessionPinned`）。
  它与同文件那八个 owner 接口**故意不同形**：进程内 owner 只回 `error` 是因为
  owner 自己就是被问的那份状态；跨进程驱动问不到内部状态，压成 error 等于让它猜。
- `driver/hubclient/session.go`（新）：四条实现 + `var _ port.SessionLifecycle = (*Client)(nil)`。
- `test/driver_session_lifecycle_test.go`（新）：真 hub + 真驱动连接，跑
  create → 重复 create（拒）→ pin → unpin → evict → resume → 不存在会话（拒）。

**不做（本轮明确不碰，避免踩 C3“不许新造协议方法”）**：

- `session.meta` 在契约里**没有方法常量**，板侧是字符串字面量。要接驱动面必须先
  补常量；补常量属于协议面变更，与本轮"搬运不新增"冲突 ⇒ 记入待决策（见 §3）。
- `SessionForker` / `SessionArchiver` 端口有声明、板上无方法：**不许**为了"三处齐"
  去新造 `session.fork` / `session.archive`（D25）。它们的驱动实现等板上真有方法再说。

## 3. 顺带修掉的一处真缺陷

`Server.Wake` 原来先判 `Launcher == nil` 再查索引：没装启动器的板子会把
"这个会话 ID 不存在"报成 `HOST_UNREACHABLE`（"没有活宿主且本板拉不起宿主"）。
已改为**索引先于能否拉起**：不存在的会话回 `SESSION_NOT_FOUND`，存在但无启动器才回
`HOST_UNREACHABLE`。判据见新用例的最后一条负向断言（改动前实测错误码是
`HOST_UNREACHABLE`，改动后是 `SESSION_NOT_FOUND`）。

## 4. 待决策（进 §2 台账前先记在这里）

| 编号 | 问题 | 选项 |
|---|---|---|
| Q1 | `session.meta` 无契约常量，驱动面接不上 | A) 补 `contract/hub.MethodSessionMeta` + 常量（协议只增不改，C3 允许）；B) 用 `session.pin` 承载置顶，别名/排序留本地 |
| Q2 | `port.SessionDeleter.Delete` 与板侧 `session.evict` 语义不完全同（evict 不删记录） | A) 改名对齐 `EvictSession`（改 owner 侧调用点）；B) 保留两义，注释写清"delete = evict + 删索引行" |
| Q3 | `SessionForker` / `SessionArchiver` 板上无方法 | A) 板上补（新造协议方法，需 C3 记账）；B) 撤掉端口声明（GUI 若有按键再说） |
