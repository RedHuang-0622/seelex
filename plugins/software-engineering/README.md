# Software Engineering Plugin

## 生态位

`software-engineering` 是软件工程领域插件，提供后端/前端工程实现、测试矩阵与自动化、代码审查能力。

主要消费方：`plugin.Loader`（读取 `plugin.md`）、`skill.Registry`（计算可见 Skill 集合）、Subagent 派发装配。

## 目录结构

- `plugin.md`：插件契约与工具白名单。
- `PROVENANCE.md`：上游来源与版权说明。
- `code-reviewer/`：代码审查与风险核查 Skill。
- `test-master/`：测试矩阵设计与自动化验证 Skill。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$code-reviewer` | 代码变更审查与缺陷定位 |
| `$test-master` | 测试策略设计与覆盖率验证 |
