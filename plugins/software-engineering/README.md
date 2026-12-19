# Software Engineering Plugin

## 生态位

`software-engineering` 是软件工程领域插件，提供后端实现与代码库理解（知识图谱/架构分析）、前端工程、测试矩阵与自动化、代码审查能力。

主要消费方：`plugin.Loader`（读取 `plugin.md`）、`skill.Registry`（计算可见 Skill 集合）、Subagent 派发装配。

**边界（2026-12-03 合并）**：原来的 `backend` 插件已并入本插件——后端与代码理解本来就是软件工程的一部分，拆成两个插件只会让派发时要在两个名字之间猜。`backend` 目录本身已删除（含 `dist/` 里的运行副本），不再存在第二条入口。

## 目录结构

- `plugin.md`：插件契约与工具白名单。
- `PROVENANCE.md`：上游来源与版权说明（每一条 Skill 正文的 sha256 都在表里）。
- `code-reviewer/`：代码审查与风险核查 Skill。
- `test-master/`：测试矩阵设计与自动化验证 Skill。
- `understand/`：把代码库扫成 knowledge-graph.json（含 11 个脚本、`frameworks/`、`languages/`、`locales/`）。
- `understand-chat/`、`understand-explain/`、`understand-onboard/`：基于图谱问答、讲解、上手导览。
- `understand-diff/`、`understand-domain/`、`understand-knowledge/`：增量分析、领域分析、知识库。
- `understand-dashboard/`、`understand-figma/`：图谱面板与 Figma 设计理解。
- `agents/`：上游十个分析角色说明（`architecture-analyzer.md` 等）——**不是** Skill：目录里没有 `SKILL.md`，加载器会跳过，不会被算进可见 Skill 集合。
- `understand-anything-LICENSE`：`understand*` 九个 Skill 的上游 LICENSE（MIT）。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$code-reviewer` | 代码变更审查与缺陷定位 |
| `$test-master` | 测试策略设计与覆盖率验证 |
| `$understand` | 代码库扫描 → knowledge-graph.json（产物写在被分析项目的 `.ua/` 下） |
| `$understand-chat` | 基于知识图谱回答"这块代码怎么工作" |
| `$understand-explain` | 对指定文件/模块做逐层讲解 |
| `$understand-onboard` | 生成新人上手的阅读路线 |
| `$understand-diff` | 只对改动范围增量更新图谱 |
| `$understand-domain` | 按业务领域切分并命名边界 |
| `$understand-knowledge` | 把图谱沉淀成可检索的知识库 |
| `$understand-dashboard` | 起本地图谱面板看架构 |
| `$understand-figma` | 把 Figma 设计与代码结构对齐 |

## 运行前置

- `understand*` 需要 `node`（跑 `*.mjs`）与 `python3`（跑 `merge-batch-graphs.py` 等）；产物写进**被分析项目**的 `.ua/`，不写插件目录。
- 全部 Skill 只在被激活时读正文，装配期只占 `name + description` 的上下文成本。
