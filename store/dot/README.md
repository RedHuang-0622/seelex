# dot — Dot 绑定注册表

## 生态位

`store/dot` 持久化 Dot 聚合：一个常驻 master 会话 + 一个身份包（plugin）+ 一个
IM 渠道绑定的三元关系（plan.md §1）。物理位置 `<数据根>/dots/<dot_id>/dot.json`
与 `<数据根>/dots/_audit/dot-events.jsonl`（旧 `<数据根>/dot/` 仅保留只读导入兼容）。

主要调用方：`boot/hubapp`（板侧 `apphub.DotRegistry` 端口的真实现——dot.list/dot.edit
的持久化后端；master 唤醒时按会话反查身份）。它**不是**会话作用域模块：Dot 是
数据根级实体（跨项目显式派发是升级项，不在本设计内）。

## 职责与非职责

**做**：注册表读写（整份原子替换 + Normalize 结构校验）、审计流水追加/读取
（崩溃残尾容忍）、`CountBound`（N4 预算的判据函数）。

**刻意不做**：

- 业务判据（渠道防串线 / master 唯一 / N4 上限的**拒绝时机** / master 会话活性）
  归板侧端口实现（`boot/hubapp.hubDotRegistry`）——本包只钉**结构不变式**
  （bound ⇔ MasterSessionID 非空、名字/ID 唯一、词表封闭）；
- 不做会话 layout head（不占 `module_heads.go` 名额——Dot 不是会话作用域事实，
  与 store/role 的 roles.json 同为"注册表形态"的既有一份实现）；
- 不碰会话消息、不派生身份包内容（身份包是 plugin.md，归 `backend/engine/plugin`）。

## 目录结构

| 文件 | 职责 |
|---|---|
| `dot.go` | Dot 聚合 / Registry / Event / Store（Read 聚合 `dots/*/dot.json`、AppendEvent/ReadEvents 读写 `dots/_audit/dot-events.jsonl`）。v30：Dot 增 `CustomPrompt`/`ProjectMap []DotProjectRoute`/`RoutingSummary`（多项目派工路由说明，D9/D10；字面量在本包声明，不 import contract） |
| `dot_test.go` | 往返、不变式、残尾、计数判据、以及旧 `dot/` 零写路径退场门禁 `TestNoWritePathToLegacyDotDir` |
| `pointer.go` | Pointer 聚合 / 封闭状态与 grants 词表 / `AuthorizePointerOp` 唯一管辖权判定链 / `JurisdictionError` |
| `pointer_store.go` | `PointerStore`：`dots/<owner>/dots_pointer.jsonl` 追加 + `dots_pointer_owner.json` 原子 KV（`Register`/`FindBySession`/`ListForDot`/`Share`/`Revoke`/`End`/`MarkSessionGone`/`OrphanByOwner`/`RebuildOwnerKV`/`ReadOwnerKV`） |
| `pointer_io.go` | JSONL 解码（残尾容忍）、owner KV 编码与确定性排序辅助 |
| `pointer_test.go` | D5 墓碑、100 并发单活指针、12 格矩阵、grants 禁删、断电残尾与 KV 重建 |
| `migrate.go` | T5/M2 旧 `dot/dots.json`（只读）幂等导入 `dots/<id>/dot.json`（`DotRecord`/`LegacyImportMark`/`ReadDotRecord`/`WriteDotRecord`/`DeleteDotRecord`/`ReadLegacyRegistry`/`MigrateLegacyRegistry`） |
| `ownership.go` | v30 M1 主观所有权账本（裁决 1/2）：`Ownership`（`OwnershipHash`=sha256(dot+session+role) 确权唯一键）、主观 `SubjectiveDreamDigest`（唯一写入口 `UpdateOwnershipDigest`；仅供跨会话查询工具读，禁入聊天前缀）、`EnsureOwnership` 幂等登记；`dots/<id>/session_ownership.{jsonl,json}` 追加+折叠 |
| `ownership_lru.go` | 热脏候选池（S11）：`SelectHotDirtySessions`——脏=内容指纹未巩固、热=LastTouchedAt 在 TTL 内、LRU Top-K；`DefaultDirtyTTL=24h`/`DefaultMaxDirtyLRU=8` |
| `dispatch_kv.go` | v30 M3 任务派发 KV 账本（裁决 8/11/12，D7/S13/S21/S22/S23）：`TaskDispatch`（K=聊天指令锚点 → V=`[]WorkerAssignment`）物理落 `dots/<owner>/task_dispatch_kv.{jsonl,json}`——同 Dot 跨窗口共享直读（读面无窗口参数）、跨 Dot 物理隔离；磁盘反向索引 `FindDispatchByWorker`（订阅只在磁盘，hub 重启不丢）；S13 交付状态机（none→unread→read，唯一写入口 `SetWorkerTerminal`/`MarkDispatchRead`）；S22 刹停 `MarkDispatchCancelledAndRead`（cancelled 拒绝后续完工写）；S23 提权续跑 `MarkWorkerResumed`（仅 blocked_permission→running）；T-RESUME 自愈 `RecoverInflightDispatches`（宿主已死的 running→interrupted+unread，幂等）；聚合态唯一判据 `DeriveAggregateState` |
| `migrate_v2.go` | v30 M1 旧对话无损迁移：`MigrateConversationToChatSessions` 把 `dots/<id>/dots_message/` 幂等复制到 `chat_sessions/s-<id>/`（原文件只读冻结）；`MigratedChatSessionPath` 是迁移目标路径的唯一判据 |

## 核心实现

- `Dot{ID, Name, PluginName, ProjectID, ChannelRef, MasterSessionID, Status}`；
  ID 写侧盖章（`NewID()` = `"dot-" + store/root.RandomID()`），唯一键纪律：
  channel 身份只是路由索引，binding 唯一键是 ID 与 SessionID。
- `Status`：`bound` / `unbound`；不变式由 `normalizeDot` 钉（bound 必须有
  master，unbound 必须没有）。
- `Registry` 整份替换：`Write` = 先 Normalize（校验失败零落盘）→ `WriteAtomic`
  0600；行按 Name 排序（同一内容写出稳定）。
- `Event`：`created/deleted/bound/unbound` 四词表，追加一行一事实；读面容忍
  末尾残尾、中间坏行显式报错。

## 数据流与生命周期

```
创建（dot.edit create）→ unbound 行 + created 事件
换绑渠道（bind/unbind）→ ChannelRef 变更 + bound/unbound 渠道事件
启动/停止 master（start/stop）→ MasterSessionID 变更 + master 事件
master 会话删除（hub session.delete）→ 强制置 unbound + unbound 事件
删除（dot.edit delete）→ 行移除 + deleted 事件
```

hub 是唯一写者（单实例锁 + 数据根级实体）；launcher 只读。

## 依赖方向

允许：标准库 + `store/root`（WriteAtomic/RandomID）。禁止：根 `store`、
`application`、`backend`、contract（词表字面量在本包内声明，避免领域包反向
依赖契约层——e2e 门禁 `TestStoreBoundaryEnumeratesEveryStorePackage` 自动覆盖）。

## 并发、存储与错误语义

- 按路径 `sync.Map` 锁（store/role 同款）；WriteAtomic 同目录临时文件 + rename。
- 校验失败零落盘；读：不存在 = 空注册表（未配置不是错误），损坏显式报错
  不返回半份。
- 账本 append + Sync；残尾（末尾无换行半行）跳过不报错。

## 扩展方式

新增状态/事件 kind：先在 `Status`/`EventKind` 词表加字面量 + Normalize/Append
校验同步收紧；投影变更（dto.DotView）走 contract/dto。新增跨域写序（如"创建
即启动"）不进本包——那是板侧端口的编排。

## Review 指南

- 不变式（bound ⇔ master）是否仍只在 `normalizeDot` 一处？
- 上限判据（N4）是否仍只在板侧（本包只有 `CountBound` + `DefaultMaxBoundDots`
  两个事实）？
- 有没有人把业务拒绝时机塞回 Normalize（读旧文件必须可读）？

## 测试与验证

```text
go test ./store/dot/ -count=1
go test ./e2e/ -run TestStoreBoundary -count=1      # 领域包 import 门禁
go test ./boot/hubapp/ -run "TestHubDot" -count=1   # 端口实现 + 不变式 + N4
```
