# Product Plugin

## 生态位

`product` 是产品经理与用户体验研究领域插件：从**选品调研**、**选品数据分析**，到**需求模型与任务拆解**，再到 PRD/用户故事与用户研究。

主要消费方：`plugin.Loader`（读取 `plugin.md`）、`skill.Registry`（计算可见 Skill 集合）、Subagent 派发装配。

## 目录结构

- `plugin.md`：插件契约与工具白名单（2026-12-03 增补了 `web_search` / `bash`，理由写在文件末尾）。
- `PROVENANCE.md`：上游来源、许可证与每条 Skill 正文的 sha256。
- `ecom-product-radar/`：选品雷达（抖音/淘宝/拼多多/1688/小红书），含 `references/category-trends.md`、`references/margin-calc.md`。
- `zach-product-research/`：选品分析——多维标注 → 交叉矩阵 → 机会空白点 → Go/No-Go，含 `scripts/`（3 个 Python）、`references/`（payload schema 与分析模式）、`assets/`（HTML/Dashboard 模板）、`agents/`（三个写作角色，非 Skill）。
- `spec-driven-development/`：先写规格再写代码的需求模型。
- `planning-and-task-breakdown/`：规格 → 可执行任务（含 `references/shared/definition-of-done.md`）。
- `feature-forge/`：需求拆解与 PRD 编写。
- `ux-researcher/`：用户体验研究与可用性评估。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$ecom-product-radar` | 选品调研：趋势扫描 → 竞争格局 → 毛利测算 → TOP3 与避坑清单（必须联网搜索） |
| `$zach-product-research` | 选品数据分析：Top100 多维标注 + 交叉分析 + Go/No-Go 决策 + 四件套交付（MD/HTML/Dashboard/Excel） |
| `$spec-driven-development` | 需求模型：SPECIFY → PLAN → TASKS → IMPLEMENT，四段各自有人工确认关卡 |
| `$planning-and-task-breakdown` | 任务拆解：依赖图 → 原子任务 → 每任务验收判据 |
| `$feature-forge` | 需求拆解、用户故事与 PRD 编写 |
| `$ux-researcher` | 用户研究与交互体验评估 |

## 使用前置与已知缺口（读之前先看这一节）

- **`$ecom-product-radar`**：不需要 API Key，靠 `web_search` 取数；红线是"不许编造 1688 价格与销量"，搜不到的写「待核实」。
- **`$zach-product-research`**：上游把数据源绑在 **Sorftime MCP**（付费数据服务）上，本包**没有**装配那个 MCP。两条可用路径：
  1. 自己把导出的选品数据整理成 `references/payload_schema_v2.md` 描述的 payload JSON，再跑 `scripts/render_deliverables.py`——分析逻辑与渲染完全可用，与 MCP 无关；
  2. 有 Sorftime/西柚/SIF 等 MCP 时另装（属使用者自己的凭据与装配）。
  它在正文里写的命令前缀是上游布局 `skills/zach-product-research/scripts/...`，在本包里对应 `plugins/product/zach-product-research/scripts/...`——正文逐字保留未改，路径按本包布局换算。
- **`$spec-driven-development`**：Phase IMPLEMENT 会指向上游的兄弟 Skill `incremental-implementation` / `test-driven-development` / `context-engineering`，这三份**没有**随包——实现阶段请切到 `software-engineering`（`$test-master`、`$code-reviewer`），或另装上游那三份。
