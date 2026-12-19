---
schema_version: 1
name: software-engineering
description: 软件工程能力包（后端与代码库理解/知识图谱、前端工程、测试矩阵与自动化、代码审查）
include: [get_time, read_file, grep_search, glob, "write*", "edit*", bash, bash_bg, job_list, job_output, job_kill, job_close]
exclude: []
---

# Software Engineering

软件工程领域插件，供 `backend-coding`、`frontend-taste-review-coding`、`test-case-building`、`code-reviewer` 在派发时装配。

## 两个来源合并而来（2026-12-03）

原来 `backend` 与 `software-engineering` 是两个插件，边界靠"谁更像服务端"划，落地上常常要靠使用者猜。现按"软件工程 = 一件事"合并成一个插件：

- 原 `software-engineering`：`code-reviewer`（代码审查）、`test-master`（测试矩阵）——保留；
- 原 `backend`：`understand*` 九个代码库理解 Skill + `agents/` 十个分析角色说明——整体并入本插件，出处见 `PROVENANCE.md` 与 `understand-anything-LICENSE`。

合并只动「插件边界」，不动任何一条 Skill 正文：文件是逐字节搬过来的，`PROVENANCE.md` 里记的 sha256 就是搬过来之后的值。
