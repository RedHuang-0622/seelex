---
description: goal = 长任务唯一聚合根：目标看板（阶段打点）+ 里程碑/Work Item 计划与 Subagent 跨进程派发收口口径
---

# goal：目标看板 + 里程碑计划 + Subagent 派发

**Goal 是长任务的唯一聚合根**；不再存在独立的编排技能（旧 `$teamwork` 已退场并吸收进 `$goal`）。主代理（Main Agent）通过以下两件事推进长任务：

1. **目标看板**——目标正文 + 完成条件 + 每阶段打点，钉在上下文固定位置。
2. **计划与派发能力**——用 `goal_*` 管里程碑/工作项依赖，用 `subagent_*` 派发与验收跨进程 Subagent，收尾读证据、写里程碑、回填看板。

## 1. 看板与自动续跑

- **内容**：目标正文、可验证的完成条件、左腿与右腿验证配对、打点流水（`步骤 id + 结论 + 证据锚点 + 未决项`）。
- **active seq**：指向当前焦点条目；只在每次有证据推进后前移，位置钉住不再移动。
- **自动续跑**：`goal_begin` 后一轮收尾不等于目标结束；仅 `goal_done(action=finish|abort)`、用户按 ⏸ 或 `task_needs_user_decision` 会停。
- **在飞门禁**：`goal_done` 要求该 Goal 下所有 Subagent 派发已终态；有在飞派发时默认拒绝，仅传 `force=true` 才允许强制收口并留痕。

## 2. 计划与顺序事实（V 模型）

- 顺序事实只有两层：`milestones[].depends_on`（里程碑屏障）与 `work_items[].depends_on`（里程碑内 DAG）。
- `goal_plan` 声明计划标识（`team_id`）、在编成员 `members[]`（含 `plugins[]`）与里程碑骨架 `milestones[]`；`goal_work` 一次只排一个里程碑；`goal_item` 调整未开始工作项。
- **派发时装配**：每个 Subagent 必须通过 Agent Profile 或显式 `plugins[]` 装配能力面与系统提示词；禁止靠继承宿主猜纪律。

## 3. Subagent 派发、对话与收尾

1. **派发**：绑定 WorkItem 的持久化 Subagent 用 `subagent_dispatch(item=...)`（或 `role`+`goal`）；临时并发批次用 `fork_subagents`；子代理强制跨进程，不得再派生子代理。
2. **观察与取回**：优先 `subagent_context`（非消费读）；后台作业句柄统一使用 `bg_manage(op=observe|fetch|kill|done)`（`bt-` 后台工具作业 / `bs-` 子代理作业；旧 `bteam-` 团队作业在过渡期兼容 `jobs_manage`）。
3. **对话与汇合**：`subagent_message` 向指定 WorkItem 的持久会话追加一轮对话；`subagent_items` 查看工作项；`goal_join` 有界汇合等待。
4. **核对与验收**：以 `git diff` 与测试输出为事实；`goal_milestone` 写里程碑结论；`subagent_accept` 验收通过（释放 worktree、开下游闸门），`subagent_fail` 判失败保留现场，`subagent_recover` 中断恢复。
5. **收口顺序**：全部右腿证据齐 → `goal_close` 回收全部执行绑定与计划 → `goal_done` 收目标。

## 4. 工具面（唯一口径）

| 工具 | 职责 |
|---|---|
| `goal_begin` / `goal_update` / `goal_status` / `goal_done` | 目标栈注册、看板打点、状态回读、收口（带在飞门禁） |
| `goal_plan` / `goal_work` / `goal_item` / `goal_milestone` / `goal_join` / `goal_close` | 绑定当前 Goal 的里程碑与 WorkItem 计划、汇合与计划收口（旧名 `team_plan`/`team_work`/`team_item`/`team_milestone`/`team_join`/`team_close` 已退场，仅过渡期别名） |
| `subagent_dispatch` / `subagent_message` / `subagent_context` / `subagent_items` / `subagent_accept` / `subagent_fail` / `subagent_recover` | Subagent 跨进程派发、对话、非消费观察、验收、失败与恢复（旧名 `team_dispatch`/`team_message`/`team_context`/`team_items`/`team_accept`/`team_fail`/`team_recover` 已退场，仅过渡期别名） |
| `bg_manage` / `jobs_manage` | 句柄观测、取回与终止（`bt-1` / `bs-1` / 过渡期 `bteam-1`） |

节奏：`goal_begin` → `goal_plan` → `goal_work` → `subagent_dispatch` → `subagent_context` / `bg_manage` → `goal_milestone` + `subagent_accept` → `goal_close` → `goal_done`。
