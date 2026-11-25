# Product Plugin

## 生态位

`product` 是产品经理与用户体验研究领域插件，提供 PRD、用户故事、验收标准与信息架构能力。

主要消费方：`plugin.Loader`（读取 `plugin.md`）、`skill.Registry`（计算可见 Skill 集合）、Subagent 派发装配。

## 目录结构

- `plugin.md`：插件契约与工具白名单。
- `PROVENANCE.md`：上游来源与版权说明。
- `feature-forge/`：需求拆解与 PRD 编写 Skill。
- `ux-researcher/`：用户体验研究与可用性评估 Skill。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$feature-forge` | 需求拆解、用户故事与 PRD 编写 |
| `$ux-researcher` | 用户研究与交互体验评估 |
