# store/chatsession

## 生态位

`store/chatsession` 是 **ChatSession 聚合的持久化 owner**（v30 M1，
[docs/arch/dots-v2-session-centric-im.md](../../docs/arch/dots-v2-session-centric-im.md) §2.4）：
所有单聊（direct）/ 群聊（group）/ Dot 传唤（dot_a2a）会话的元数据与成员账本
唯一写者，物理位置 `<数据根>/chat_sessions/<chat_session_id>/`（正文分片）与
`<数据根>/chat_sessions/_index/`（本包的索引账本）。主要调用方：hub 装配层
（`boot/hubapp` 的迁移编排与后续 `dot.chat.*` handler）、宿主（经 layout seam
`chat:<id>` 复用会话引擎写正文）。

## 职责与非职责

职责：

- 会话索引：`_index/sessions.jsonl` 追加账本（权威事实源）+ `sessions.json`
  原子折叠表（崩溃可从账本完整重建）；写序 = 追加 + Sync → 原子替换折叠表。
- 结构不变式：形态词表封闭（direct|group|dot_a2a）、owner 恒在成员表头部、
  coordinator 必须同时在成员表、成员去重、ID 词法匹配 `chat:` 前缀。
- 成员生命周期：`Invite`（owner/coordinator 才可 manage）、`Leave`（**S25 顺位
  继承**：owner 退群 → coordinator 优先 → 最早加入 member 次之；全员退群转
  `orphan` 只读归档）、`SetCoordinator`、`Touch`。
- 会话状态：`active` 可写 / `orphan` 只读（结构性拒绝全部写操作）。

非职责：

- 不写消息正文分片：正文由宿主进程按 layout seam `chat:<id>` 经既有会话引擎写
  （一会话一进程持 epoch 单写者租约），本包不复制第二套消息存储。
- 不做管辖权的协议翻译（`guest_cannot_delete` 等拒绝码的 HTTP/RPC 语义归 handler 层）。
- 不做跨会话检索：`grep`（分片确定性词法检索）属 M2 的 `dot_chat_grep` 工具链，
  随其消费者落地，M1 不建孤立实现。

## 文件结构

| 文件 | 职责 |
|---|---|
| `session.go` | 全部内容：Session/LedgerRow 形状、词表、Create/Get/List/Invite/Leave/SetCoordinator/Touch、追加+折叠写序、崩溃自愈 |
| `pending.go` | v30 D4 群聊静默记账旁路缓冲：`AppendPendingContext`（追加+Sync）/`DrainPendingContext`（宿主首步幂等清空；崩溃残尾随截断丢弃）；`chat_sessions/<id>/pending_context.jsonl` |
| `pending` 消费链 | Hub（仲裁判据 application/hub.ResolveChatTurn）写入；宿主（sessiondapp pendingMergeTurnRunner）回合开始时归并进正式分片 |

## 数据流或生命周期

```text
dot.chat.create / 迁移编排 ─> Create（owner 恒在头部、coordinator ∈ members）
宿主收发消息 ─> Touch（LastActiveAt）
群成员变动 ─> Invite / Leave（owner 退群触发顺位继承；全员退群 → orphan 只读）
所有写 ─> sessions.jsonl 追加+Sync ─> sessions.json 原子替换（账本缺失/损坏可从账本重建）
正文 ─> 宿主经 layout.SessionRoot(chat:<id>) ─> chat_sessions/<id>/metadata/...（会话引擎）
```

## 依赖方向

允许：标准库 + `store/root`（WriteAtomic/RandomID/目录词源）。
禁止：根 `store`、`application`、`backend`、`contract`（词表字面量在本包声明，
e2e 门禁 `TestStoreBoundaryEnumeratesEveryStorePackage` 覆盖）、其它 store 领域包。

## 并发与错误语义

- 按 dataRoot 折叠表路径的互斥锁串行化全部写；读走折叠表（原子替换保证一致）。
- 账本末尾半行 = 崩溃残尾，读侧跳过（该行从未提交）；中间行损坏显式报错。
- `orphan` 是终态：写操作一律显式拒绝，不静默复活。

## 扩展方式

新增会话级判据先落在本包（结构不变式）；跨会话/跨域编排归 boot/hubapp 或
application 层。M2 的 `grep.go`（确定性分片检索）加入时按"消费者先定义窄端口"
落地：分片读经端口注入（root store 的既有读路径），本包不自己解析引擎分片。

## Review 指南

- 成员表顺序即继承顺序：任何排序/去重改动都会改变 S25 的继承结果。
- `Leave` 的继承候选序（coordinator 优先、其余按加入序）只此一处，不得在
  handler 里重算第二份。
- 折叠表永不手改：它可随时从账本重建；修数据 = 修账本。

## 测试与验证

```bash
go test ./store/chatsession/ -count=1 -v
go test ./boot/hubapp/ -run "TestSingleDotMaintainsIsolatedSessionsPerChatTarget|TestDotLifecycleNoIdentityCap" -v -count=1
```
