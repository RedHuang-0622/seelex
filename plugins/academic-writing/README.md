# Academic Writing Plugin

## 生态位

`academic-writing` 是学术论文与文档核查领域插件，提供论文写作、学术评审、PDF/Word 批注、文献核实与去 AI 味能力。

主要消费方：`plugin.Loader`（读取 `plugin.md`）、`skill.Registry`（计算可见 Skill 集合）、Agent Profile 派发装配。

## 职责与非职责

- **负责**：声明学术写作与文档核查工具白名单（`include`）并打包领域 Skill。
- **不负责**：不管理权限模式或跨插件调度。

## 目录结构

- `plugin.md`：插件契约与工具白名单。
- `PROVENANCE.md`：上游来源与版权说明。
- `humanizer-zh/`：中文去 AI 味 Skill。
- `literature-review/`：文献核实与综述 Skill。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$humanizer-zh` | 去除中文学术与专业文本中的 AI 生成痕迹 |
| `$literature-review` | 文献检索、核实与综述整理 |
