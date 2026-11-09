# Snapshot、Event 与 Generation 语义

## 三类版本

| 字段 | 变化原因 | 用途 |
|---|---|---|
| `protocol_version` | 不兼容契约升级 | 能否解析 |
| `revision` | scope 内权威内存状态提交 | 条件 mutation、reducer 一致性 |
| `generation_id` | 成功发布持久化 checkpoint | 崩溃恢复、回滚、分页基线 |

三者不能互换。多个 revision 可以尚未 checkpoint；一次 checkpoint 对应某个已提交 revision。generation rollback 会恢复出新的内存 revision，而不是把 revision 数字倒退。

## Snapshot

Snapshot 是某 scope 的权威、深拷贝、可序列化状态。Workbench Snapshot 只含页摘要和 limits；Session Snapshot 包含有界 transcript window；Workspace 大数据使用 Query Page。Snapshot 不包含 token、绝对路径、完整 Workspace 树或无界历史。

客户端接受 Snapshot 时记录 revision floor 和起始 seq。网络 adapter 可用 ETag 缓存；`304` 只在协议版本、scope 和授权上下文相同的情况下返回。

## 会话运行读面：`runtime.context_usage`（2026-11-07）

会话上下文分段占用的**回合级派生投影**（owner = `kernel/context`，viewstate 收集；
先例与口径同 `runtime.context_cache`）。它随 `snapshot.changed` 事件到达，零 RPC、
零轮询；未装配（从未跑过回合）时键缺席，前端整块退场。

- **口径**：会话粒度，只报当前会话；不跨会话聚合（其他会话沿用目录
  `token_count` 的"累计消耗"口径，两者不得混读）。
- **分段顺序是契约**：`system → compacted → tool_schema → history → current_input
  → board`；消费方按序渲染，不重排、不插段，新段只能追加尾部。
- **推导段不进 zones**：剩余上下文、压缩触发线（`hard_line`）、幻觉缓冲
  （`safety_gap`）由消费方从 `window/hard_line` 推导；预算各线（`window/budget/
  hard_line/target_line/safety_gap/output_reserve`）取自装配时同一份
  ContextBudget，消费方不得重算第二份公式。
- **`injected=false` 的分段**（board 粗估）：粗估可见，但**不计入**占用百分比与
  触发线判定；占用 = 已注入分段 tokens 合计。
- **诚实标注**：本视图只含事前估算（`source=estimated`）；provider 真实
  `cached_tokens` / 缓存命中读数不在本视图（M3 前该数据在 Seele vendor 解析层
  即不存在），缓存命中展示本期不做（2026-11-07 裁决）。
- **传输线**：desktop 联合快照 runtime 的会话侧键（`snapshot-shape.js` 归属表
  `SESSION_RUNTIME_KEYS`）；v2 会话粒度快照落在 `runtime.context_usage`（schema：
  `schemas/session-snapshot.schema.json`，示例：`examples/session-snapshot.json`）。

设计裁决与缺口盘点：`docs/2026-11-07-context-usage-panel/plan.md`。

## Event

Event 的 seq 在 scope 内严格单调。客户端处理规则：

1. 无基线、seq gap、未知 kind 或 payload 无效 → 拉同 scope Snapshot。
2. Event revision 低于 Snapshot floor → 只推进 seq，不重复归并。
3. 同 revision 的兄弟事件按 seq 分别处理。
4. session A gap 不刷新 session B 或 Workbench。
5. `resync.required` 不携带补丁，客户端必须拉 Snapshot。

## Generation

generation 只有在 manifest 和资源完成校验、最终目录原子发布后才存在。`current` 更新是单独 CAS 步骤。API 只列出 committed generation，不暴露 staging。

Rollback 操作：校验目标完整兼容 → CAS current → 从目标恢复领域状态 → 分配新的内存 revision → 发布 snapshot changed。目标 generation 本身不修改，也不创建伪造的父链。

## 一致性级别

- 单 scope action 后读：使用 response revision 或 `If-None-Match` 轮询，可获得 read-your-writes。
- 跨 session/workspace：不提供全局串行化；通过各 scope revision、precondition 和事件关联实现明确一致性。
- generation：提供单 session 原子发布；不同 session generation 无全局事务。
