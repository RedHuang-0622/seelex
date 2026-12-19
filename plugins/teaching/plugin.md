---
schema_version: 1
name: teaching
description: 教学与辅导能力包（水平诊断、苏格拉底式引导、练习与讲义设计、论文/出版级图表与知识表达）
include: [get_time, read_file, grep_search, glob, "write*", "edit*", bash, bash_bg, job_list, job_output, job_kill, job_close]
exclude: []
---

# Teaching

教学与辅导领域插件，供 `teacher` Subagent 在派发时装配（默认不替学生代写答案）。

## 两个来源合并而来（2026-12-03）

原来 `teacher` 与 `teaching` 是两个插件，一个装着"讲"的 Skill、一个装着"画"的 Skill，而讲义、课件、论文配图本来就是教学产出的一部分。现合并成一个插件：

- 原 `teaching`：`ai-socratic-tutor`（苏格拉底式引导）、`ai-novice`（初学者概念拆解）——保留；
- 原 `teacher`：`scientific-figure-making`、`scipilot-figure-skill`、`bioinformatics-plotting-standards`、`nice-figures`、`diagram`——整体并入，出处与许可见 `PROVENANCE.md`（其中 `scientific-figure-making` 是 CC BY-NC 4.0，**禁止商用**，已在表里标 `redistributable: false`）。

## 工具面为什么从"只读"放宽（这是合并的代价，写在这里备查）

合并前 `teaching` 的 include 只有 `get_time / read_file / grep_search / glob`——那是一个"只讲不写"的教学插件，学生答案不能被代写。并入的五份图表 Skill 需要落 `.py`、跑 `python`/`node`、导出 PNG/HTML/SVG，只读面下它们一步都走不了，等于把五份正文变成装饰。

所以 include 现在同时含 `write*` / `edit*` / `bash`：

- **讲**（`ai-*`）：仍然只在对话里提问、诊断、拆解，不代写学生的答案——这条纪律是正文约束，不靠工具面兜底；
- **画**（图表五件套）：允许写文件与执行脚本，产物落在用户指定的工作目录。
