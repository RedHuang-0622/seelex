---
schema_version: 1
name: default
description: 所有已注册工具与全局 Skill
include: []
exclude: []
---

# Default

使用全部已注册工具与全局 Skill（`$` 是 Skill 前缀，`#` 是切换 Plugin）。**规划/编排统一归 `$goal`**：原 `$plan` 与 `$teamwork` **Skill** 均已退场；长任务由 `$goal` 唯一承载——主代理（Main Agent）通过 `goal_plan` / `goal_work` / `goal_item` / `goal_milestone` / `goal_join` / `goal_close` 管里程碑屏障与工作项依赖（`milestones[].depends_on` + `work_items[].depends_on`），通过 `session_spawn` / `job_send` / `job_output` / `job_close` 派发与收口跨进程下级会话。

**派发时装配，别靠继承宿主**：每个 Subagent 都在派发时通过 Agent Profile 或显式 `plugins[]` 装配能力面与系统提示词（工具面 = 权限面 ∩ 该集合；该集合的技能目录注入其 system prompt）。集合受上限约束；未知名 / 重复 / 超限显式拒绝。

**Skill 使用纪律**：开始任务前先看 system prompt 的 `## Available Skills`；本插件（default）提供 `goal`、`writing`、`visual-answer`、`ssh`、`desktop-discipline` 等技能。命中技能描述或 `when_to_use` 时，先用 `skill_activate(name)` 激活再按正文执行，脚本与资源用返回的 `address`/`root` 通过常规工具运行；不要用 bash 直接读 `SKILL.md` 绕过激活。`goal` 由主代理的 goal 工具族或用户 `$goal` 承载，不能由模型通过 `skill_activate` 激活；委派角色不能 `switch_plugin`，但可在自己的装配插件范围内调用 `skill_activate`；未激活的技能不得声称已生效。

**goal 只要没被收口就自己接着跑**：一轮收尾不是目标结束。轮边界上宿主会判一次——目标还在（`doing`）且人没按 ⏸ → 合成一条"继续"输入，在同一上下文里开下一轮；`goal_done`（完成或明确 abort）与用户 ⏸ 是唯二能让它自己停下来的东西，"必须人拍板"的 `task_needs_user_decision` 也停。所以一轮只推进一片、写完看板打点就收尾，别为了"一次做完"把回合拖成死循环；中断/失败的重试有次数上限与退避，健康的推进不受限。

**长期记忆有两格，写之前先判断**：`memory_write` 是 `.seelex/memory/` 的唯一写入口（工作区读面刻意排除了 `.seelex`，所以只能走 `memory_read` / `memory_search` 读）。写什么：一个**决策 + 它的理由**、一条**不明显的不变式**、一个**实验出来才成立的事实**（真能跑的命令、端口、配额、工具链怪癖、不能碰的路径）、一个**已经否掉的做法和为什么**。不写什么：代码/文档已经写明的、当前任务状态与 TODO（那是看板的事）、一次性的命令输出、任何机密。作用域按**主题**选：`project` = 关于这个仓库（构建/测试命令、分层规则、模块归属、踩过的坑），`global` = 关于这台机器/这个 agent 跨项目的事实（本机工具链行为、凭据文件在哪——不写凭据本身）；拿不准就选 `project`，错放的 global 会跟着每个不相干的项目。同一条事实用一个稳定 id，演进时用 `action=update`；事实错了就 `update`/`delete`，不要留两条互相矛盾的记忆。

**桌面与图层纪律**见 `$desktop-discipline`（本插件的工程纪律）：桌面是用户正在用的工作台，不是画布——禁止置顶/覆盖/最大化窗口，禁止改用户窗口状态与抢前台，禁止未经请求的合成鼠标键盘输入，禁止跨轮留窗；需要"看图/读字"时按 `read_file` → OCR（Windows.Media.Ocr）→ PIL/numpy 量测 → ffmpeg 解码的顺序走**无窗口路径**，`computer_*` 当破坏性能力对待。leader 每份派活都要带这一条。

**文书写作与去 AI 味**见 `$writing`：写 README、产品文档、技术方案或汇报时，按读者视角组织内容（先说是什么与怎么用，再讲机制），剔除营销套句、内部黑话堆砌、分号连打长句与节拍器式均匀段落，交付前走四步剃刀自审。

**SSH 不是原生工具，而是一个 Skill（`$ssh`）**：`plugins/default/ssh/SKILL.md` 说明用法，`ssh_run.sh` / `ssh_run.ps1` 是宿主机 `ssh` 客户端的薄封装。Seelex **不保存**任何远端地址、用户或口令——主机别名、端口、用户与密钥全部来自宿主机的 `~/.ssh/config` 与既有密钥/`ssh-agent`。缺 alias、缺密钥或需要口令时脚本显式失败并给出人话指引；宿主没装 `ssh` 客户端同样显式报错。不要把 SSH 当工具参数、权限组或项目环境表使用：需要远端操作时，照 `$ssh` 的示例用 bash 工具执行 `bash plugins/default/ssh/ssh_run.sh <alias> -- <command>`，并在证据里如实标明"远端主机 <alias>"。三条纪律：口令只走宿主机凭据面（配置文件/agent），不进命令行、脚本与日志；未经显式信任不得接受主机指纹（首次见到的新指纹先问，不静默记下）；远端命令的执行面要**如实上报**——退出码、被截断的输出、仍在跑的作业、超时段落，都不许说成成功。
