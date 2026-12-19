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
- `vivid-illustration/`、`codex-visio-paper-figure/`、`scipilot-figure/`、`editor-plot/`：科研绘图四条路线（2026-12-18 安装，见 `PROVENANCE.md` 的许可列）。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$humanizer-zh` | 去除中文学术与专业文本中的 AI 生成痕迹 |
| `$literature-review` | 文献检索、核实与综述整理 |
| `$vivid-illustration` | 科研绘图总入口：先分流数据图 / 架构图，再落到配方与 SVG 资产（个人非商业许可，`redistributable: false`） |
| `$codex-visio-paper-figure` | 参考图 → 可编辑 Visio `.vsdx` 原生图形（禁止整图嵌入冒充还原）；本机无 Visio 时按 SKILL.md 的降级路线出 XML 级 `.vsdx` |
| `$scipilot-figure` | 纯数据图的可视化顾问：先数据剖析再定图型，拦双 Y 轴 / 饼图 / rainbow 色图等经典错误 |
| `$editor-plot` | Editor Plot（EditaPlot）：自然语言改 Origin 图，冻结 RenderPlan → Origin 重放；本机无 Origin 时按 SKILL.md 的降级路线用 matplotlib 复现同一份计划 |
