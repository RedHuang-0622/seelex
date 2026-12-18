# docs/issue —— 已知问题登记处

本目录登记**已确认但暂不修复**的缺陷，供后来人接手。每条问题一个文件，文件名单独用语义化命名
（不得用里程碑 / 阶段编号命名，见仓库 AGENTS.md §13）。

## 约束

1. 本目录**不是长期事实来源**：这里的条目描述"当时的现状"，一旦修复，请把结论迁到
   `docs/arch/`（长期设计结论）、`docs/devlog/`（变更记录）或对应模块 README，并删除本条目。
2. 每条问题必须写清：现象、复现、根因假设（含 `文件:行` 证据）、影响面、测试空白。
3. 证据行号以登记时的 HEAD 为准，文件改动后行号会漂移——引用时以符号名 + 文件名为准。
4. 修复前必须先补红测（仓库 AGENTS.md §9「先红后绿」）。

## 当前条目

无（`new-session-state-stall.md` 已于 2026-12-18 修复，结论见
[`docs/devlog/2026-12-18-new-session-first-turn-convergence.md`](../devlog/2026-12-18-new-session-first-turn-convergence.md)）。
