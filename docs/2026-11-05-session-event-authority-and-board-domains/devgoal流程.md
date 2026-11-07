# Workflow: Session live-event path 与前端状态收口

## 元信息

- 日期：2026-11-06
- 规模：深度
- 需求：按 `goal.md` 完成 split 会话实时链、前端状态、冷恢复、工具 presenter 与团队收口
- Goal 预算：450k tokens
- 子 Skill 清单：
  - G: front-review → [front-review.md](./front-review.md)
  - O: devplan → [plan.md](./plan.md)（既有权威方案，本轮做增量设计核对）
  - A: code-impl / test-suite
  - L: finish-review

## G: Goal

> 委托：front-review｜输出：[front-review.md](./front-review.md)

### 主目标

在 split 拓扑下形成一条可观测、可恢复、无重复语义的会话实时链路，并满足
`goal.md` 的 9 项验收定义。

### 子目标

| # | 子目标 | 验收标准 | 优先级 |
|---|---|---|---|
| G1 | 提交乐观回显与队列 | 空闲/运行中提交立即可见；权威消息到达后不重复；失败保留正文 | P0 |
| G2 | phase 与 terminal 收口 | thinking/streaming/tool/finalizing/idle 同步驱动 chat activity 与 composer | P0 |
| G3 | 唯一正文流 | split 新生产序列无 `item.delta`；兼容解码最多一个协议版本 | P0 |
| G4 | Todo/Task 冷恢复 | sessiond 两次换代后 ID、顺序、状态、批次一致 | P0 |
| G5 | 工具语义展示 | `get_time`/`todo_status`/`task_add` 等结构化展示，未知工具回退 JSON | P1 |
| G6 | Board/团队收口 | 只刷新受影响 Board；teammate 有真实最终输出；关闭走受控 hub RPC | P1 |
| G7 | 结构证据 | 删除重复实现；唯一 owner 明确；精确/全量测试和实机日志可复核 | P0 |

### 成功标准

- [ ] `goal.md` 的 9 项验收全部满足。
- [ ] 先红后绿：每个缺口有失败证据，修复后保留回归用例。
- [ ] `gofmt`、Go build/vet/test、production build、Node 全量用例通过。
- [ ] split 实机存在 GUI、hub、sessiond，长会话与冷恢复路径通过。
- [ ] 交付列出新增/修改契约、删除的重复路径、唯一 owner 和结构门禁。

### 非目标

- 不把模型、工具、队列或 L1 搬进 hub。
- 不让 hub 直接伪造已入队/已执行。
- 不重新引入 hub event journal。
- 不把 Board 或前端文本当作 Todo/Task 事实源。
- 不为每个 token 写持久事件。
- 不通过清理 `.seelex` 或重写 head 掩盖恢复缺陷。

### 基线

- Go 定向测试：sessiond 通过；assembly integration 通过。
- Node 定向测试：62/62 通过。
- 当前测试未覆盖本轮剩余验收，因此不能据此宣称目标完成。
