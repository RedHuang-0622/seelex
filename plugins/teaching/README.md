# Teaching Plugin

## 生态位

`teaching` 是教学与辅导领域插件，提供水平诊断、苏格拉底式引导、练习设计，以及讲义/课件/论文配图所需的生产级图表与知识表达能力（默认不替学生代写答案）。

主要消费方：`plugin.Loader`（读取 `plugin.md`）、`skill.Registry`（计算可见 Skill 集合）、Subagent 派发装配。

**边界（2026-12-03 合并）**：原来的 `teacher` 插件已并入本插件——"讲"与"画"是同一件事的两半，拆成两个插件只会让派发时要在两个名字之间猜。`teacher` 目录本身已删除（含 `dist/` 里的运行副本）。

## 目录结构

- `plugin.md`：插件契约与工具白名单（含 `write*`/`edit*`/`bash`，理由见该文件末尾）。
- `PROVENANCE.md`：上游来源、许可证与每条 Skill 正文的 sha256。
- `ai-socratic-tutor/`：苏格拉底式提问与启发式辅导。
- `ai-novice/`：面向初学者的概念拆解。
- `scientific-figure-making/`：论文级 matplotlib 图表（分组柱状、趋势、热力、多面板）+ house style 与矢量导出规范。
- `scipilot-figure-skill/`：科研可视化顾问——数据剖析、选图、期刊规范（栏宽/字号/DPI）、出图后视觉自检、CJK 字体配置。
- `bioinformatics-plotting-standards/`：生信出版级图——火山图、热图、聚类、UMAP/t-SNE、violin、dotplot、Manhattan/GWAS、spatial；`qc.py` 质检。
- `nice-figures/`：柔和粉彩 + 暖土色的 research-blog 风格，6 个可运行图型配方。
- `diagram/`：29 种图表（流程图、泳道、时序、架构、状态机、ER、类图、思维导图、甘特、Kanban、Git Graph 及常用统计图），输出 PNG/HTML/Mermaid DSL。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$ai-socratic-tutor` | 苏格拉底式启发与追问辅导 |
| `$ai-novice` | 面向初学者的分步概念讲解 |
| `$scientific-figure-making` | 论文级图表与 house style（**CC BY-NC 4.0，禁止商用**） |
| `$scipilot-figure-skill` | 科研数据可视化顾问（选图 → 期刊规范 → 视觉自检） |
| `$bioinformatics-plotting-standards` | 生信出版级单图与多 panel |
| `$nice-figures` | 柔和粉彩 / research-blog 风格图型 |
| `$diagram` | 29 种图表模板（流程图/时序/架构/思维导图等） |

## 至少三套风格（选用时先对齐）

| 风格 | 来自哪个 Skill | 关键特征 |
|---|---|---|
| 期刊中性 / Nature 系 | `scipilot-figure-skill` + `bioinformatics-plotting-standards` | 白底、Okabe–Ito 配色、7 pt 字号、栏宽出图、灰度可读 |
| 柔和粉彩 / research-blog | `nice-figures` | 粉彩暖土、圆角柱、平滑趋势 + 置信带、极简坐标轴 |
| 现代简约 / 信息图 | `diagram` | 统一配色/字体/组件/间距，PNG/HTML/Mermaid DSL |

（外加 `scientific-figure-making` 的 figures4papers house style。）

## 运行前置

- Python + `matplotlib seaborn numpy pandas`（`scipilot` / `bioinformatics` / `nice-figures`）。
- `diagram` 需要 Node（npx）或 Python 桥；按它自己的 `SKILL.md` 安装。
- Graphviz / Mermaid CLI / PlantUML 等外部工具按需自行安装，不随插件分发。
