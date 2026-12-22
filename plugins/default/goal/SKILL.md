---

description: goal = 长任务唯一聚合根：目标看板（阶段打点）+ 里程碑/Work Item 计划与 Subagent 跨进程派发收口口径
runtime: native
---

# goal：目标看板 + 里程碑计划 + Subagent 派发

**Goal 是长任务的唯一聚合根**；不再存在独立的编排技能（旧 `$teamwork` 已退场并吸收进 `$goal`）。主代理（Main Agent）通过以下两件事推进长任务：

1. **目标看板**——目标正文 + 完成条件 + 每阶段打点，钉在上下文固定位置。
2. **计划与派发能力**——优先用 `domain_swarm` 管领域/模块/里程碑边界与依赖（兼容旧 `goal_milestone`），用 `session_spawn` / `job_*` 派发与收口下级会话，收尾读证据、写突破结论、回填看板。

## 1. 看板与自动续跑

- **内容**：目标正文、可验证的完成条件、左腿与右腿验证配对、打点流水（`步骤 id + 结论 + 证据锚点 + 未决项`）。
- **active seq**：指向当前焦点条目；只在每次有证据推进后前移，位置钉住不再移动。
- **自动续跑**：`goal_begin` 后一轮收尾不等于目标结束；仅 `goal_done(action=finish|abort)`、用户按 ⏸ 或 `task_needs_user_decision` 会停。
- **在飞门禁**：`goal_done` 要求该 Goal 下所有 Subagent 派发已终态；有在飞派发时默认拒绝，仅传 `force=true` 才允许强制收口并留痕。

## 2. 计划与顺序事实（V 模型）

- 顺序事实只有两层：`milestones[].depends_on`（里程碑屏障）与 `work_items[].depends_on`（里程碑内 DAG）。
- `domain_swarm` 声明或更新领域蜂群边界（`module`/`domain`/`milestone`、唯一出口网关 `gateway_node_id`、成员 `member_node_ids` 与 `depends_on`）：同域自由协作、跨域仅经网关；置 `status="breakthrough"` 时自动向依赖本域的下游网关扇出轻量 Notification-Pointer（<=200B 摘要 + 日志指针），下游按需用 `read_topology_log(session_id, seq_from, seq_to)` 并发拉取正文。旧 `goal_milestone` 仅作兼容读/写保留。
- **派发时装配**：每个 Subagent 必须通过 Agent Profile 或显式 `plugins[]` 装配能力面与系统提示词；禁止靠继承宿主猜纪律。

## 3. Subagent 派发、对话与收尾

1. **派发**：下级会话用 `session_spawn`（`title` + `input` 为首轮任务；可选 `milestone`）；不带里程碑也能直接挂到本会话。子会话强制跨进程，不得再派生子会话。
2. **观察与取回**：`job_list` / `job_output(handle, wait_ms)`（有界等待）/ `job_send`（追问）/ `job_kill` / `job_close`；其回合在下级宿主里跑，不在本进程。
3. **核对与验收**：以 `git diff` 与测试输出为事实；`goal_milestone` 写里程碑结论；确认完成后用 `job_close` 收口该下级作业。
4. **收口顺序**：全部右腿证据齐 → `job_close` 关闭下级作业 → `goal_done` 收目标。

## 4. 工具面（唯一口径）

| 工具 | 职责 |
|---|---|
| `goal_begin` / `goal_update` / `goal_status` / `goal_done` | 目标栈注册、看板打点、状态回读、收口（带在飞门禁） |
| `domain_swarm` / `topology_send` / `topology_broadcast` / `read_topology_log` | 声明领域蜂群边界（局域网隔离 + 唯一网关 + `breakthrough` 扇出）、发送轻量 Notification-Pointer 与按不可变闭区间 `[seq_from, seq_to]` 并发拉取上游日志。 |
| `goal_milestone` | 兼容旧版：声明或更新当前会话拓扑表里的里程碑（标题、依赖、状态）；新任务优先使用 `domain_swarm`。 |
| `session_spawn` / `job_send` | 下级会话派发与追问（新作业契约）：首轮任务与可选里程碑、对下级会话追加一轮。 |
| `job_list` / `job_output` / `job_kill` / `job_close` | 后台工具作业与下级会话作业的纯非阻塞管理：列表、有界/消费式取回、终止、销项。句柄形如 `bt-3`（工具作业）与 `bteam-7`（teammate 作业） |
| `project_board_read` | 按需只读 `<项目根>/.seelex/board/<session>/{worktable,teamwork}.jsonl` 派生投影（参数 `session` / `file` / `project_root` / `limit<=500`；仅用于回看或承接他会话，**不是事实源**，任何状态判定必须回活体与领域事实） |

节奏：`goal_begin` → `goal_milestone` → `session_spawn` → `job_output` / `job_send` → `goal_milestone` → `job_close` → `goal_done`。
