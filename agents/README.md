# Seelex Agent Profile 目录

本目录存放产品预置（`origin: builtin`）的 Agent Profile。每个子目录 `<id>/agent.md` 由 YAML front matter 与岗位说明书正文组成，在 Subagent 派发时装配为不可变快照。

- `main-agent`：主代理（`kind: main`，不可派发，供目录展示与主代理 overlay 复用）。
- `general-purpose`：通用子代理基线（`kind: subagent`）。
- 其余领域角色在 M7 统一填充（覆盖产品、软工、硬件、教学、论文、设计、视频与元能力）。

覆盖优先级：`project (.seelex/agents) > user (~/.seelex/agents) > builtin (agents/)`；`builtin` 角色不可删除。
