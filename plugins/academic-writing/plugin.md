---
schema_version: 1
name: academic-writing
description: 学术论文与文档审校能力包（写作、评审、PDF/Word 批注、文献核实、去 AI 味、科研绘图美化）
include: [get_time, read_file, grep_search, glob, "write*", "edit*", bash, web_search]
exclude: []
---

# Academic Writing

学术论文与文档核查领域插件，供 `paper-writing`、`paper-review`、`pdf-review`、`word-review`、`literature-verification`、`de-ai-writing` 在派发时装配。

## 科研绘图技能（2026-12-18 安装）

论文插图从"能跑"到"能投"的四条互补路线，按图件性质选一条，不要四条一起上：

| skill | 定位 | 适用图件 |
|---|---|---|
| `vivid-illustration` | 带海量模板的全能绘图入口（数据图 145 配方 + 架构图 SVG 资产，先分流再画） | 结构示意图、方法框架、技术路线、整题图集规划 |
| `codex-visio-paper-figure` | 参考图 → 可编辑 Visio `.vsdx` 原生图形（禁止整图嵌入冒充还原） | 模型图、架构图、流程图、多面板科学图的重建与改色改版 |
| `scipilot-figure` | 先剖析数据再定图型的"可视化顾问"，专拦科研画图经典错误 | 纯数据图：折线、柱状、分布、箱线/小提琴、热图、误差棒、多面板 |
| `editor-plot` | 自然语言改 Origin 图（EditaPlot）：冻结改图计划 → Origin 重放 → `.opju`/PNG/PDF/TIF | Origin 可编辑工程、期刊投稿图、XPS/XRD/DSC/NMR 等谱学图 |

出处与许可见 `PROVENANCE.md`；其中 `vivid-illustration` 是个人非商业许可（`redistributable: false`），不得进发行包。
