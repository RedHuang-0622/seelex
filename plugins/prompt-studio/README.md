# Prompt Studio Plugin

## 生态位

`prompt-studio` 是提示词工程与系统指令优化领域插件（元能力），供 `prompt-optimizer` Subagent 在派发时装配。

主要消费方：`plugin.Loader`（读取 `plugin.md`）、`skill.Registry`（计算可见 Skill 集合）、Subagent 派发装配。

## 目录结构

- `plugin.md`：插件契约与工具白名单。
- `PROVENANCE.md`：上游来源与版权说明。
- `prompt-engineer/`：提示词工程与优化 Skill。
- `skill-creator/`：Skill 编写与结构校验 Skill。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$prompt-engineer` | 系统提示词与任务指令优化 |
| `$skill-creator` | Skill 文档设计与规范生成 |
