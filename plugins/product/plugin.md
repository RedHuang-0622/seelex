---
schema_version: 1
name: product
description: 产品经理能力包（选品调研、选品数据分析、需求模型与任务拆解、PRD/用户故事、用户体验研究）
include: [get_time, read_file, grep_search, glob, web_search, "write*", "edit*", bash, bash_bg, job_list, job_output, job_kill, job_close]
exclude: []
---

# Product

产品规划与用户研究领域插件，供 `product-manager`、`ux-researcher` 等 Subagent 在派发时按需装配。

## 一条完整的产品链路（2026-12-03 补齐）

原来只有 `feature-forge`（写 PRD）与 `ux-researcher`（用户研究）——那是"需求已经定好之后"的两步。产品经理真正的起手式是**找品 → 用数据验 → 写成 agent 能执行的需求**，这三步原来一份正文都没有，现按开源正文补齐（不自己造 SOP）：

| 阶段 | Skill | 干什么 | 上游 |
|---|---|---|---|
| 选品调研 | `$ecom-product-radar` | 扫多平台热销趋势、判供给饱和度、算毛利、出 TOP3 与避坑清单 | `skillsmith-dev/ai-skills`（MIT） |
| 选品数据分析 | `$zach-product-research` | Top100 多维标注 → 交叉矩阵 → 机会空白点 → Go/No-Go 与四件套交付 | `zach22-1999/amazon-skills`（MIT） |
| 需求模型 | `$spec-driven-development` | 先写规格（目标/范围/用户故事/验收判据），再谈实现 | `addyosmani/agent-skills`（MIT） |
| 任务拆解 | `$planning-and-task-breakdown` | 把规格拆成有验收判据、有依赖顺序的可执行任务 | `addyosmani/agent-skills`（MIT） |
| PRD/用户故事 | `$feature-forge` | 成型 PRD 的写法 | `jeffallan/claude-skills`（MIT） |
| 用户研究 | `$ux-researcher` | 访谈、可用性评估、信息架构 | `VoltAgent/awesome-claude-code-subagents`（MIT） |
| 文笔 | `$prose-discipline` | 写/改 README、发布说明、产品文案时的克制纪律：禁用句式清单、加粗与比喻上限、交付前自查表 | 本仓库 |

## 工具面为什么放宽

`web_search` 是 `$ecom-product-radar` 的命门（它的红线是"每个推荐必须有搜索数据支撑"）；`bash` 是 `$zach-product-research` 的命门（`parse_top100_dimensions.py` / `scripts/analyze.py` / `render_deliverables.py`）。原来的 include 只有读写与 grep，这两个 Skill 一步都走不了。
