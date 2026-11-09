# 工作包索引（split-only 传输 goal）

调度层：ZCode（派发/冻结验收/测试/代码审查）｜执行器：opencode（GLM-5.3-Flash）

## 里程碑

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M1 | G1a 持久队列身份贯通 | ✅ 已完成（见 ../code-changes.md，未 commit） |
| M2 | WP-1 提交链身份 ∥ WP-2 前端收敛（文件不相交，可并行） | 待派发（Wave 1） |
| M3 | WP-3 mono 退役 + 宽接口裁决 | 待派发（Wave 2，M2 验收后） |
| M4 | WP-4 guidev 实机探针（需用户在场） | 待派发（Wave 3） |
| M5 | finish-review + 经验沉淀 | 收尾 |

## 通用执行纪律（每个工作包开头都已内嵌，此处为调度层备忘）

- 扁平派遣：执行器不得再派子代理、不新建 worktree（AGENTS §11.1）；
- 文件单车道：各包"文件面"即车道，交叉即冲突，先停后报；
- 先红后绿：首次失败证据必须进报告；不许改测试迁就实现；
- 权限收紧：不 commit/push、不 clean/reset、不动 `.seelex`/`config`；
- 冻结验收：执行器停止后，调度层先核对 `git status` 文件面，再跑受影响测试与门禁，一个批次未验收不启动依赖它的下一批；
- 最小上下文：执行器只读自己的 WP 文档 + WP 里点名的文件，不读完整聊天史。

## 派发记录

| 包 | 派发时间 | 执行器 | 结果 |
|---|---|---|---|
| WP-1 | 2026-11-07 23:55（首轮：§11.8 正确停标，零生产改动）→ 2026-11-08 二轮（车道扩充后重派） | opencode glm-5.3-flash-free | ✅ 已验收（2026-11-08）：四腿贯通（gui startTurn 透传→p4 Receipt（静态 id 仅回退+打点）→板幂等→宿主 ctx 透传→RunHostTurn→Request.ClientMsgIDs）；红测保留为回归；偏离裁决：TurnRunner 不增参改 ctx 透传（调度层采纳，8 假身零触碰）；受影响包测试调度层亲跑全绿 |
| WP-2 | 2026-11-07 23:55（Wave 1，后台） | opencode glm-5.3-flash-free | ✅ 已验收（2026-11-08）：5 例红测（首跑 2 红）+ 1179/1179 全绿；textUserMatch 删除、claimPendingByIdentity 唯一身份入口、terminalSeen 终态；protocol.js "如需"项正确拒做（撞"勿按正文猜身份"硬约束）；文件面核对仅 client-state.js + 新测试文件 |
| WP-3 | 2026-11-08（opencode 额度未重置，按用户兜底裁决调度层亲自执行） | 调度层 | ✅ 已验收：删除 14 文件、拒绝面翻转、live 冒烟降级直连 owner、文档同步；boot/driver/gui/test 全绿+生产 tag 构建过。两项裁决已由调度层落地（用户授权"你负责这块吧"）：①宽接口台账保留+失真注释修正（split 组合实现现状写明，负向门禁与删除里程碑不变）；②装配层预算 6813→6820 例外登记（+4 context-usage 既有 / +3 WP-1 身份参数，回收里程碑写入 architecture_budget_test.go 注释） |
| WP-4 | （Wave 3，规格 2026-11-08 由用户给定：10 阶段冒烟 + 执行宪法，见 WP-4 文档） | opencode 优先（§六 PTY/stream-json 断言可自动化），不行则调度层亲自 | — |
