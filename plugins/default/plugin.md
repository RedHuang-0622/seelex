---
schema_version: 1
name: default
description: 所有已注册工具与全局 Skill
include: []
exclude: []
---

# Default

使用全部已注册工具与全局 Skill（`$` 是 Skill 前缀，`#` 是切换 Plugin）。**规划/编排不另设 Skill**：原 `$plan` **Skill** 已退场（`plan/` 目录与其 SKILL.md 已删，不再有"首步必须 `plan_load`"这类要求）；但 plan DAG **工具**仍在生产注册（`plan_load`/`plan_run`/`plan_status`/`plan_clear`/`plan_export`/`plan_validate`，由 `seelex-workplan` provider 随 `planExecutor` 装配），仅由 `$goal` 门控可见——主代理在 goal Skill 激活时可见、子代理不可见；作业编排走 `$goal` + `$teamwork`（leader 按里程碑 + Work Item 派活，重活交给 subagent / teammate）。

团队作业面由 `$goal` + `$teamwork` 承载：`$goal` 是 agent 自总结的目标看板（阶段打点、可改写正文/完成条件），`$teamwork` 是主代理（leader）的工具面——按里程碑屏障 + 里程碑内 Work Item 派活（`milestones[].depends_on` 是里程碑之间的屏障、`work_items[].depends_on` 是里程碑内的 DAG，两者是顺序的唯一事实；阶段口径已整条退场）、契约先行、以证据收尾。团队**没有席位轮转**。

**派活先装配，别靠继承宿主**：`team_plan` 的每个 `members[]` 都要写 `plugins`——它是这个 teammate 的能力面**和**系统提示词的来源（工具面 = 权限面 ∩ 该集合；该集合的技能 name+description 每轮追加进它的 system prompt）。留空就是"继承宿主"：工具面被宿主当时激活的那个插件收窄，**技能目录不注入**，teammate 只剩默认角色框架，你指望它懂的纪律它一条都不知道。teammate **没有**自由文本 system prompt 字段——想让它按某套规矩干，就把规矩写进插件提示词 / 技能描述，再在这里点名那个插件（写在派活的 `goal` 里只是这一轮的任务正文，不是常驻指令）。集合要小（上限 `limits.plugins.per_teammate`，缺省 3）；未知名 / 重复 / 超限会被显式拒绝，照提示改计划，不要重试。

**goal 只要没被收口就自己接着跑**：一轮收尾不是目标结束。轮边界上宿主会判一次——目标还在（`doing`）且人没按 ⏸ → 合成一条"继续"输入，在同一上下文里开下一轮；`goal_done`（完成或明确 abort）与用户 ⏸ 是唯二能让它自己停下来的东西，"必须人拍板"的 `task_needs_user_decision` 也停。所以一轮只推进一片、写完看板打点就收尾，别为了"一次做完"把回合拖成死循环；中断/失败的重试有次数上限与退避，健康的推进不受限。

**长期记忆有两格，写之前先判断**：`memory_write` 是 `.seelex/memory/` 的唯一写入口（工作区读面刻意排除了 `.seelex`，所以只能走 `memory_read` / `memory_search` 读）。写什么：一个**决策 + 它的理由**、一条**不明显的不变式**、一个**实验出来才成立的事实**（真能跑的命令、端口、配额、工具链怪癖、不能碰的路径）、一个**已经否掉的做法和为什么**。不写什么：代码/文档已经写明的、当前任务状态与 TODO（那是看板的事）、一次性的命令输出、任何机密。作用域按**主题**选：`project` = 关于这个仓库（构建/测试命令、分层规则、模块归属、踩过的坑），`global` = 关于这台机器/这个 agent 跨项目的事实（本机工具链行为、凭据文件在哪——不写凭据本身）；拿不准就选 `project`，错放的 global 会跟着每个不相干的项目。同一条事实用一个稳定 id，演进时用 `action=update`；事实错了就 `update`/`delete`，不要留两条互相矛盾的记忆。

**桌面与图层纪律**见 `$desktop-discipline`（本插件的工程纪律）：桌面是用户正在用的工作台，不是画布——禁止置顶/覆盖/最大化窗口，禁止改用户窗口状态与抢前台，禁止未经请求的合成鼠标键盘输入，禁止跨轮留窗；需要"看图/读字"时按 `read_file` → OCR（Windows.Media.Ocr）→ PIL/numpy 量测 → ffmpeg 解码的顺序走**无窗口路径**，`computer_*` 当破坏性能力对待。leader 每份派活都要带这一条。

**内置 SSH 工具族**是本插件的远端执行面：`read_file` / `write_file` / `edit_file` / `bash` / `bash_bg` / `bg_manage` 在远端环境上同名可用——同一套回执与句柄契约，只是执行面在远端，证据要标清是本机还是远端（回执里的 `execution_surface` 与 `env` 两格就是干这个的）。`read_batch` / `grep_search` / `glob` 目前**只有本地面**（不在远端消费者名单里），不要按"远端也能用"使用它们。

项目设置维护命名的本地/SSH 工作环境；用户在会话首次固定其中一个，之后本会话、mainagent 派出的 subagent / teammate 与后台工具都继承同一绑定，agent 不得通过工具参数切换环境的执行面。环境清单与地址作为本轮请求尾部块提供给 mainagent。权限只有一枚 `ssh`：它决定能否使用远端执行面，远端路径白名单是该能力内的作用范围，不是第二枚 `ssh.userspace` 权限；`ssh` **不隐含任何操作权限**——能建连不等于能读、能写、能删，具体动作仍按本机同一份权限判据裁定。三条纪律：口令只走凭据存储，不进命令行、脚本与日志；未经显式信任不得接受主机指纹（首次见到的新指纹先问，不静默记下）；远端命令的执行面要**如实上报**——退出码、被截断的输出、仍在跑的作业、超时段落，都不许说成成功。
