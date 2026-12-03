# Test Documents

本目录存放测试策略、覆盖基线、手工验证步骤、兼容矩阵和非自动化验收记录。

自动化测试的事实来源仍是测试代码和 CI workflow。测试报告应注明 commit、平台、命令、跳过项和失败项，不能把未执行的 race、外部 LLM smoke 或平台测试写成通过。

## 文档索引

| 文档 | 说明 |
|------|------|
| [2026-11-05-live-smoke-matrix.md](2026-11-05-live-smoke-matrix.md) | **待执行基线**：会话管理、流式/工具/团队可用性、定时任务/Skill/插件/Todo/统计/Git/终端实机冒烟矩阵，以及 test-first、数据流取证和安全替换流程 |
| [REPORT-a2a-agentteam-subagent-recovery-2026-09-10.md](REPORT-a2a-agentteam-subagent-recovery-2026-09-10.md) | **历史基线（Agent Team 用户面退场前，2026-09-10）**：A2A AgentTeam 装配/角色管理与 subagent 断点恢复真实 API 冒烟——过程断言表、mutex/block/goroutine 热点归因、race 与死锁结论（commit `589c6e1`）。当时的团队装配入口已随 2026-10-12 J-1a 删除；现行角色会话与恢复口径见 [`../../store/README.md`](../../store/README.md) 与 [`../arch/teamwork-leader-worker-architecture.md`](../arch/teamwork-leader-worker-architecture.md) |
| [REPORT-govern-live-api-2026-09-08.md](REPORT-govern-live-api-2026-09-08.md) | **历史基线（席位轮转退场前，2026-09-08）**：治理循环真实 API 验收报告——mainAgent 发起→TL 裁决收口、headless `goal_gov_*` 驱动、治理快照与 TL 状态一致性（deepseek 兼容端点）。**当时的 `goal_gov_next` / `goal_gov_break` 已随 2026-10-03 阶段三 W3 退场**（只剩只读 `goal.gov_snapshot`）；现行 goal 驱动见 [`../devlog/2026-10-03-seat-rotation-retired.md`](../devlog/2026-10-03-seat-rotation-retired.md) 与 [`../2026-10-15-product-architecture-pre-design/legacy-capability-audit.md`](../2026-10-15-product-architecture-pre-design/legacy-capability-audit.md)（A09/A11） |
| [2026-07-27-test-report.md](2026-07-27-test-report.md) | 本地复测报告（go vet/build/test + TUI、e2e、seelebridge 全量） |
| [2026-11-06-computer-use-long-session.md](2026-11-06-computer-use-long-session.md) | Computer Use 长会话测试方案与验收项 |
| [2026-11-06-computer-use-long-session-result.md](2026-11-06-computer-use-long-session-result.md) | Computer Use 长会话实测结果记录 |
| [2026-11-17-cold-switch-wallclock.md](2026-11-17-cold-switch-wallclock.md) | 冷切换会话端到端耗时基线 |
| [2026-11-17-compaction-async-baseline.md](2026-11-17-compaction-async-baseline.md) | 被动压缩异步化 v2 兑换链路耗时基线（fake 摘要口径） |
