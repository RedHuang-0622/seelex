# Teaching Plugin

## 生态位

`teaching` 是教学与辅导领域插件，提供水平诊断、苏格拉底式引导与练习设计能力（默认只读，不替学生代写答案）。

主要消费方：`plugin.Loader`（读取 `plugin.md`）、`skill.Registry`（计算可见 Skill 集合）、Subagent 派发装配。

## 目录结构

- `plugin.md`：插件契约与工具白名单。
- `PROVENANCE.md`：上游来源与版权说明。
- `ai-novice/`：面向初学者的概念拆解与引导 Skill。
- `ai-socratic-tutor/`：苏格拉底式提问与启发式辅导 Skill。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$ai-novice` | 面向初学者的分步概念讲解 |
| `$ai-socratic-tutor` | 苏格拉底式启发与追问辅导 |
