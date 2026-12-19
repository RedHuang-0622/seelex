# 来源与许可 —— backend

| 项 | 值 |
|---|---|
| upstream | `Egonex-AI/Understand-Anything` |
| ref | `main` |
| commit | `1d7418b8abfa`（2026-10-02） |
| license | MIT（上游 LICENSE 已随包保留为 `LICENSE`） |
| 安装时间 | 2026-10-05 |
| 安装路径 | `plugins/backend/<skill>/` 与 `plugins/backend/agents/` |

## 拷贝了什么

上游 `understand-anything-plugin/skills/` 下的 **9 个 skill** 原样落盘（含各自的脚本与子目录）：
`understand`（含 `scan-project.mjs`/`extract-import-map.mjs`/`merge-batch-graphs.py` 等 11 个脚本 + `frameworks/` 10 + `languages/` 22 + `locales/` 6）、
`understand-chat`、`understand-dashboard`、`understand-diff`、`understand-domain`、`understand-explain`、`understand-figma`、`understand-knowledge`、`understand-onboard`；
另加 `understand-anything-plugin/agents/` 的 10 个 agent 说明（落盘为 `plugins/backend/agents/`）。共 80 个文件。

## 为什么不用改写路径

上游 `understand/SKILL.md` 用 `<SKILL_DIR>` 占位定位同目录脚本（`<SKILL_DIR>/compute-batches.mjs` 等），
与我们 `plugins/backend/understand/` 的布局天然一致；仓库里 `skills/` 前缀的引用只出现在一句关于 `~/.agents/skills/understand` 软链的说明里，不影响执行。

## 跳过了什么

- 仓库根的 `understand-anything-plugin/packages/`（dashboard/core 的 TS 源码与测试，30k+ 行）：那是插件面板的构建产物，不是 skill 运行必需品。
- `hooks/`（`post-tool-use-auto-update.mjs` 等）：属于插件级 hooks 声明面，按「② 不带权限面」不落盘。

## 运行前置

- 需要 `node`（跑 `*.mjs`）与 `python3`（跑 `merge-batch-graphs.py` 等）。
- 产物写在**被分析项目**的 `<project>/.ua/` 下，不写插件目录。

## 可装载性四问自检

① **可装载性**：9 个 skill 目录名均匹配 `^[a-z0-9][a-z0-9_-]*$` 且有 `SKILL.md`；`agents/` 无 `SKILL.md`，加载器自动跳过（不会变成一个坏 skill）。
② **不带权限面**：未落盘任何 hooks / MCP / 权限档声明。
③ **许可证**：MIT，允许再分发，`LICENSE` 已保留。
④ **成本**：见 `plugins/README.md` 的上下文成本表（9 条 description 合计偏大，是本组里最大的一份）。
