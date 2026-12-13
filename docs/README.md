# Seelex 文档索引

> 文档按长期维护设计、研发过程和研究资料组织。GUI 的当前事实以 `gui/` 目录为准。

---

文档创建与放置规则以根目录 [`AGENTS.md`](../AGENTS.md) 为准；分类目录的维护约定见 [`arch/README.md`](arch/README.md)、[`product/README.md`](product/README.md)、[`research/README.md`](research/README.md)、[`test/README.md`](test/README.md) 和 [`devlog/README.md`](devlog/README.md)。

## 📐 arch/ — 架构与设计

| 文档 | 说明 |
|------|------|
| [`seele-v2-runtime-architecture.md`](arch/seele-v2-runtime-architecture.md) | Seelex 使用 Seele v0.1.1 远程模块边界的稳定架构；迁移历史见 [`2026-08-01-seele-v2-underlying-refactor`](2026-08-01-seele-v2-underlying-refactor/plan.md) |
| [`design-decisions-mcp-storage.md`](arch/design-decisions-mcp-storage.md) | MCP 中间件从 CAD 专属→通用→存储解耦的设计推演 |
| [`mcp-call-chain-flowchart.md`](arch/mcp-call-chain-flowchart.md) | Agent 调用 MCP 全链路函数流 + 熔断事件通道 |
| [`agent-permission-subjects.md`](arch/agent-permission-subjects.md) | **已退役（2026-11-22）**：旧"主体 × 路由组 × 位 + sudo"模型的迁移映射与历史锚点；现行口径见 [`permission-model-v2.md`](arch/permission-model-v2.md) |
| [`permission-model-v2.md`](arch/permission-model-v2.md) | 权限模型 v2（**已实施**）：`SandboxMode` × `ApprovalPolicy` 两旋钮、工具自带声明与四模式（确认/自主/计划/完全） |
| [`context-improvement-plan.md`](arch/context-improvement-plan.md) | Context 包拆分为 snapshot/provider/compactor/merger 方案 |
| [`context-prefix-chain.md`](arch/context-prefix-chain.md) | 上下文前缀链路与压缩四区模型（**已实现**） |
| [`context-prefix-stability-l1.md`](arch/context-prefix-stability-l1.md) | 上下文前缀稳定性 L1 / 草稿 / 纪元表与字符级前缀探针（**已实现**） |
| [`skill-effort-architecture.md`](arch/skill-effort-architecture.md) | Effort system prompt 与 Skill 用户上下文的当前实现设计 |
| [`agent-workbench-architecture.md`](arch/agent-workbench-architecture.md) | DSL 对话卡片、Agent E2E、Workspace 沙盒与多会话并行总体架构 |
| [`frontend-event-stream.md`](arch/frontend-event-stream.md) | 前端实时链路：`sessiond → hub → GUI/TUI` 事件转发、持久连接、ack/replay 与"快照仅恢复"边界（**已实现**） |
| [`session-split-implementation-spec.md`](arch/session-split-implementation-spec.md) | 多进程运行拓扑实施规格（`hub` / `sessiond` / driver / HITL / 托盘，D1–D26，**已实施**） |
| [`seelex-project-board.md`](arch/seelex-project-board.md) | 项目看板：会话级任务/里程碑派生投影（`.seelex/board/<session>/` + `BOARD.md`，**已实现**） |
| [`goal-auto-continue.md`](arch/goal-auto-continue.md) | 目标未收口时在轮边界的自动续跑机制（**已实现**） |
| [`agent-team-work-vs-market.md`](arch/agent-team-work-vs-market.md) | Agent Team「team work」与市场常见多代理方案的机制差异、收益与数据依据（**席位制部分已于 2026-10-03 退场，按历史口径阅读**） |
| [`agent-team-seat-vs-claim.md`](arch/agent-team-seat-vs-claim.md) | 席位制 team work 与认领式 teamwork 的优势、代价与扬长避短（**席位制部分已于 2026-10-03 退场，按历史口径阅读**） |
| [`agent-team-phase2-and-goal-vs-vmodel.md`](arch/agent-team-phase2-and-goal-vs-vmodel.md) | Agent Team 第二阶段反思与 goal / V 模型范畴澄清（**历史讨论输入**） |
| [`teamwork-leader-worker-architecture.md`](arch/teamwork-leader-worker-architecture.md) | Teamwork leader + 异步 worker 架构设计（**历史设计**：已由 Goal 吸收 Teamwork / Subagent 统一重构取代，现行口径见 [`2026-11-23-teammate2subagent-refactor/plan.md`](2026-11-23-teammate2subagent-refactor/plan.md)） |
| [`absent-state-reads.md`](arch/absent-state-reads.md) | 模块 head 的读面口径：**"还没有这份数据"是状态，"读不出来"才是错误**——三档合法表达（空值档 / 哨兵档 / 退役档）、消费方义务、不适用边界，以及逐条登记的 contract test |
| [`dots-storage-jurisdiction.md`](arch/dots-storage-jurisdiction.md) | Dots 存储域与管辖权 v1（**已实施**，单会话假设由 v2 演进取代）：`dots/<id>/` 子树、指针所有权与 `ScopeDot` 记忆隔离 |
| [`dots-v2-session-centric-im.md`](arch/dots-v2-session-centric-im.md) | Dots v2 会话中心架构详细设计（**已裁决；M0–M4 全部实施**）：纯管家 Dot（物理剥离代码工具）+ 单份共享 `ChatSession`（群聊未 `@` 静默不揽活）+ 个人主观 `DreamDigest`（含 `LRU+TTL` 热脏池）三阶白盒检索 + `K→[]Workers` 任务 KV 账本 + 可编辑对比预览提示词优化卡与外部 IM 外联方案备忘 |
| [`session-lineage.md`](arch/session-lineage.md) | 会话指针、双向无环图与 hub 服务发现（**已实现，B1–B11 已落地**）：下级溯源与上级拓扑表双向落盘、hub 图索引、`pending` 状态推导与深度优先启动/关闭级联 |

## 🧭 product/ — 产品规划

| 文档 | 说明 |
|------|------|
| [`agent-workbench/prd.json`](product/agent-workbench/prd.json) | Agent Workbench 机器可读 PRD、里程碑、验收标准与指标 |
| [`pmstory.md`](product/pmstory.md) | 基于历史文档的决策叙事：各阶段产品/工程决策的权衡、代价与复盘 |
| [`roadmap-2026.md`](product/roadmap-2026.md) | 产品规划（2026-08 → v1.x）：一句话定位、3 个 Persona、MVP 定义、四阶段路线图与商业化策略。**规划草案，非现状**；其中阶段 3 的团队/企业/云方向标注为"须按个人 agent 口径重新评估" |

## GUI — Wails 客户端设计与审查

| 文档 | 说明 |
|------|------|
| [`gui/README.md`](gui/README.md) | GUI 架构总览、模块边界和维护规则 |
| [`gui/architecture.md`](gui/architecture.md) | Agent Workbench 权威总体架构、并发与 generation 发布模型 |
| [`gui/module_dotting.json`](gui/module_dotting.json) | 模块职责、状态、接口、输入输出和依赖 DAG |
| [`gui/schemas/`](gui/schemas/) | 对外及跨模块 JSON Schema 契约与维护规则 |
| [`gui/api/`](gui/api/) | 规划 HTTP API、安全、分页、错误和快照语义 |
| [`gui/api/frontend-ports.md`](gui/api/frontend-ports.md) | **前端对接的后端端口清单**（Bridge 方法 / 事件 / Snapshot 字段三表 + 缺失与漂移）：前端页面重构子代理的交接件 |
| [`gui/recipes/`](gui/recipes/) | generation 提交、回滚、重建与故障恢复 |
| [`gui/architecture-review.md`](gui/architecture-review.md) | 并发、循环依赖、模块边界与解耦审查 |
| [`gui/decisions.md`](gui/decisions.md) | Wails、协议、reducer、keyed DOM、Markdown 和 CI 决策记录 |
| [`gui/ci-and-testing.md`](gui/ci-and-testing.md) | GUI 分支 CI、测试分层和本地等价命令 |
| [`gui/code-review.md`](gui/code-review.md) | 功能打点到详设、源码位置、测试证据的审查追溯矩阵 |
| [`gui/modules/shell-and-interactions.md`](gui/modules/shell-and-interactions.md) | 外壳布局、左右栏收起、焦点/按压态、共享提示气泡与快捷键 |
| [`gui/modules/right-sidebar.md`](gui/modules/right-sidebar.md) | 右栏 Files/Changes/Artifacts/索引/状态子页；提交记录与工作树走 tree-fork 树轨与泳道 |
| [`gui/modules/dsl-card-runtime.md`](gui/modules/dsl-card-runtime.md) | JSON DSL 卡片在 Conversation 中的协议、渲染与安全设计 |
| [`gui/modules/agent-e2e-interaction.md`](gui/modules/agent-e2e-interaction.md) | 确定性 Core scenario、Playwright 与 Wails smoke 设计 |
| [`gui/modules/workspace-sandbox.md`](gui/modules/workspace-sandbox.md) | 右栏 Files/Changes/Artifacts 与后端路径沙盒设计 |
| [`gui/modules/multi-session-pages.md`](gui/modules/multi-session-pages.md) | 多会话页签、独立 SessionActor、有界并发与后台状态设计 |
| [`gui/design/qoder-skin/README.md`](gui/design/qoder-skin/README.md) | Qoder 皮肤设计语言（银/玻璃皮肤权威口径、动效语言、复刻页与量测工具；2026-10-15 由 `docs/design/` 迁入） |
| [`gui/design/teamwork-gantt/README.md`](gui/design/teamwork-gantt/README.md) | teamwork 看板甘特设计稿与自证工具；上一版 [`teamwork-dag/`](gui/design/teamwork-dag/README.md) 保留作前后对比 |

## 📓 devlog/ — 研发过程

| 文档 | 说明 |
|------|------|
| [`test-report.md`](devlog/test-report.md) | 测试报告（已更新至 7ed72fb） |
| [`finish-review.md`](devlog/finish-review.md) | 机械设计方向最终审查 + 后续重构更新 |
| [`code-changes.md`](devlog/code-changes.md) | 代码变更摘要（2026-07-17） |
| [`CODE_EVALUATION_REPORT.md`](devlog/CODE_EVALUATION_REPORT.md) | 一次性代码评估报告 |
| [`2026-07-28-finish-review.md`](devlog/2026-07-28-finish-review.md) | 整体项目审查报告（不通过生产发布；Alpha 内测前置条件） |
| [`2026-08-05-code-changes.md`](devlog/2026-08-05-code-changes.md) | Session 存储层模块化变更摘要 |
| [`README-dev.md`](devlog/README-dev.md) | 开发态 GUI 包说明 |
| [`2026-07-17-seelex-runtime-plugin-refactor-front-review.md`](devlog/2026-07-17-seelex-runtime-plugin-refactor-front-review.md) | Plugin 重构前置审查 |
| [`2026-07-17-tui-application-core-separation-front-review.md`](devlog/2026-07-17-tui-application-core-separation-front-review.md) | TUI/Application 分离前置审查 |
| [`2026-07-17-tui-application-core-separation-plan.md`](devlog/2026-07-17-tui-application-core-separation-plan.md) | TUI 分离实施方案 |
| [`2026-09-15-team-work-computer-use.md`](devlog/2026-09-15-team-work-computer-use.md) | team work 接入 computer use 证据面（截图句柄/尺寸/前台窗口进 ADVISOR 输入）+ 真实 API 真机探针 |
| [`2026-09-15-agentteam-instantiation-and-speak-schedule.md`](devlog/2026-09-15-agentteam-instantiation-and-speak-schedule.md) | Agent Team 员工一步实例化 + 发言调度运行态（含治理轮次上限与前端两栏） |
| [`2026-09-15-agentteam-panel-optimization.md`](devlog/2026-09-15-agentteam-panel-optimization.md) | Agent Team 面板与相邻面板的可优化之处：只读审计（带证据）+ 行业对照 + 分批建议；含员工面板去小字备注的落地记录 |
| [`2026-09-15-frontend-render-and-memory.md`](devlog/2026-09-15-frontend-render-and-memory.md) | 前端渲染与内存减负（事件委托 / 共享提示气泡 / 拓扑单传 / tree-fork 统一树轨与泳道） |
| [`2026-09-16-frontend-tables-and-chip-dropdown.md`](devlog/2026-09-16-frontend-tables-and-chip-dropdown.md) | Goal 活动栈与角色记录改专用表格（一行一帧 / 一行一车道一列一回合）、权限档 chip 就地下拉切换、Dev GUI 包归档根目录修正 |
| [`2026-08-11-agent-self-review.md`](devlog/2026-08-11-agent-self-review.md) | Agent 自评：一次批量 fork 评测的复盘（含 CRLF 幻影脏检查根因等真实教训；2026-10-15 由 `docs/self_judgement.md`（**已删除**，内容迁入本目录）迁入） |
| [`2026-10-15-legacy-capability-retirement-a04-a06.md`](devlog/2026-10-15-legacy-capability-retirement-a04-a06.md) | 遗留能力退场 A04–A06：发言环（`Runtime`/`TurnScheduler`）整条删除清单、旧顺序/调度字段的 read-compat 裁决与 `TeamSchedule` wire 兼容期限、角色注册表 legacy 数据兼容政策 |
| [`2026-10-15-legacy-capability-retirement-a07-a10.md`](devlog/2026-10-15-legacy-capability-retirement-a07-a10.md) | 遗留能力退场 A07–A10：角色执行/权限保留裁决、提示词与插件读面标 legacy 可选能力、`goal.gov_snapshot` 只读观察面定性、旧 plan `stages` 与 `retire` 审计的冷读 fixture 及"计划阶段退场 ≠ 执行进度打点存活"区分 |
| [`2026-10-15-legacy-capability-retirement-a11-a15.md`](devlog/2026-10-15-legacy-capability-retirement-a11-a15.md) | 遗留能力退场 A11–A15：历史报告/数据流工作包/产品片截图的"历史基线"标注与 GUI 权威文档纠偏、两个角色会话号派生的不合并裁决 + 跨实现一致性用例、恒空 TL 记录写路径的删除清单、workunit 唯一实现复核、架构文档状态矩阵收口 |
| [`2026-11-25-goalplan-chain-probe.md`](devlog/2026-11-25-goalplan-chain-probe.md) | `goal_plan` 编排链路实机探针记录 |
| [`2026-11-25-worktree-baseline-gate.md`](devlog/2026-11-25-worktree-baseline-gate.md) | worktree 基线门禁与验证记录 |

## 🔬 research/ — 调研报告

| 文档 | 说明 |
|------|------|
| [`agent-frontend-design-research.md`](research/agent-frontend-design-research.md) | AI Agent 前端界面 + DSL 卡片渲染设计调研 |
| [`codex-session-resume.md`](research/codex-session-resume.md) | Codex 会话恢复与 rollout 有序存储调研（append-only JSONL、单 writer、前缀重放） |
| [`approve-research.md`](research/approve-research.md) | Approve 节点选型（OpenCode vs Claude Code vs Seele） |
| [`context-management-review.md`](research/context-management-review.md) | 上下文管理（继承/合并/压缩）实现审查与理论依据调研 |
| [`2026-08-23-file-content-preview.md`](research/2026-08-23-file-content-preview.md) | 文件内容详情查看（File Preview）方案调研 |
| [`2026-09-14-seelex-thesis-proposal-v3.md`](research/2026-09-14-seelex-thesis-proposal-v3.md) | 开题报告 v3：面向软件工程任务的 Coding Agent Harness（**现行版**；v1/v2 已于 2026-10-15 文档治理中退役） |

> 调研目录的完整清单见 [`research/README.md`](research/README.md)。

## 📦 一次性工作包（YYYY-MM-DD-topic）

| 文档 | 说明 |
|------|------|
| [`2026-08-22-full-code-review/README.md`](2026-08-22-full-code-review/README.md) | 全仓库分层代码审阅：架构字符画、数据流图、设计决策解读、Tech Leader 质询与解答 |
| [`2026-08-22-application-split/design.md`](2026-08-22-application-split/design.md) | application 容器化重构设计（合约净化、adapters 归位、core 域包化） |
| [`2026-10-25-application-modularization/plan.md`](2026-10-25-application-modularization/plan.md) | Application 大包分阶段小修方案（**计划，未实施**）：DDD 聚合、契约驱动入站 API、查询/会话/聊天分域、兼容层 D0–D4 退场、M0–M9 周期与结构/行为门禁 |
| [`2026-10-25-backend-middle-modularization/plan.md`](2026-10-25-backend-middle-modularization/plan.md) | Backend / Middle 领域化与契约化方案（**计划，未实施**）：backend 跨域白名单、middle 去 backend、共享 DTO 契约化、assemble 迁入 wiring、BM0–BM8 周期与并行车道 |
| [`2026-08-23-worktable-sharding-filetree/README.md`](2026-08-23-worktable-sharding-filetree/README.md) | worktable 多维分片 + 工作台文件树工作包（plan + 打点表） |
| [`2026-08-14-decoupling/00-index.md`](2026-08-14-decoupling/00-index.md) | 解耦重构系列文档索引 |
| [`2026-09-07-session-order-log/README.md`](2026-09-07-session-order-log/README.md) | 会话全序日志（Session Order Log）设计与实施路线：现状审查、Codex 差距、按顺序存储、前缀 + 追加发送治理、恢复重放 |
| [`2026-09-08-context-restore-review/README.md`](2026-09-08-context-restore-review/README.md) | 会话上下文管理/存储/恢复现状描述与复现：恢复后首轮上下文乱序/重复/丢前缀、超预算收缩把最新轮整段裁掉、工具轮 LLM 输出/草稿持久化缺口（均已修复转绿；pprof 无死锁/泄漏/热点；请求顺序↔存储匹配通过，记录 hash 恢复前后一致；最新修复未提交） |
| [`2026-09-08-session-rollout-recovery/README.md`](2026-09-08-session-rollout-recovery/README.md) | Session Rollout 全序模型（历史设计）：rollout.jsonl 契约/双写/崩溃续写、生命周期 kind、resume 重放切换、P3 发送治理契约；JSON 旧链路已删除并切到 message 事件行 + 模块 head 布局，rollout 实现不再存在（文档仅作历史归档）；SQLite/Redis 等其它后端为后续项 |
| [`2026-09-08-session-storage-architecture/README.md`](2026-09-08-session-storage-architecture/README.md) | 会话存储新架构总览：message 事件行 + metadata 模块化 head、EVENT/compact、历史分页/wire 装配/续跑读取器、lifecycle（draft/queue）、fork session/subagent、LRU/retention/检索/blob GC（M1–M4 已实现并接线为唯一 JSON 链路；my_design.md 为权威明细；impact-map.md 为波及面盘点；implementation-record.md 为实施记录；benchmarks/ 含新链路优越性、冷热切换 pprof 与性能量化成果专档） |
| [`2026-09-08-interrupted-round-truncation/README.md`](2026-09-08-interrupted-round-truncation/README.md) | 中断轮截断策略更改：残缺工具链轮保留为开放单元、断点续扫不跳 next user；装配层补齐缺失 tool 结果（合成占位、provider-only、幂等）；重启 continue 续跑端到端（三处同构切分 + 装配 seam；字符画表达） |
| [`2026-10-15-teamwork-defect-audit/README.md`](2026-10-15-teamwork-defect-audit/README.md) | Teamwork 缺陷审计（2026-10-15）：8 条设计缺陷（句柄撞名静默销项、验收闸门判"在册"、读面把"还没组队"当错误、执行壳/白名单/描述三份事实、SKILL 与注册面漂移 …）+ 按性价比的最小修法与证据索引（代码锚点 / 真实会话轨迹 / headless 实调） |
| [`2026-10-15-teamwork-defect-audit/naming-identity-fix.md`](2026-10-15-teamwork-defect-audit/naming-identity-fix.md) | 作业身份层命名契约（D1 解法，**已落地**）：句柄前缀命名空间 `bt-`/`bs-`/`bteam-`（谁铸造、匹配必须带分隔符、跨表显式报错）、管理工具改名 `job_manage` → `job_*`、Seele 侧"命名改为产品注入"的加法选项、与 D2/D5 的同批关系、先红后绿用例与逐行改动清单；§8 记录实际交付与两处与原方案不同的判断（自动销项落在验收、`handleSeq` 同类缺陷） |
| [`2026-09-15-agent-permission-routing-groups/README.md`](2026-09-15-agent-permission-routing-groups/README.md) | Agent 权限分封：路由组式 Linux 权限模型（主体×组×位+sudo）设计与对 Seele 框架的需求单 R1–R8；落地差异见同目录 `seele-integration-status.md`，长期口径见 [`arch/agent-permission-subjects.md`](arch/agent-permission-subjects.md) |
| [`2026-09-26-subprocess-contract/README.md`](2026-09-26-subprocess-contract/README.md) | 子进程调用系契约（设计 + 打点表 + 测试用例三件套，2026-10-15 由 docs/ 根迁入）：P0/P1 已落地，P2 未开工 |
| [`2026-08-07-technical-blog/README.md`](2026-08-07-technical-blog/README.md) | 对外技术博客叙事稿（2026-10-15 由 `docs/blog/` 迁入）：用真实代码回答上下文/编排/扩展/安全四问 |
| [`2026-09-25-linux-vm-demo/README.md`](2026-09-25-linux-vm-demo/README.md) | Linux VM 部署演示 + computer use 真机实测方法学（含 `xev`/`xdotool` 独立裁判法）与 Linux GUI 交付手册（2026-10-15 由 `docs/linux-vm-demo/` 迁入） |
| [`2026-10-13-seelex-project-board/plan.md`](2026-10-13-seelex-project-board/plan.md) | 项目看板设计方案与评审记录（**已实现**，现行契约见 [`arch/seelex-project-board.md`](arch/seelex-project-board.md)） |
| [`2026-10-15-product-architecture-pre-design/global-review.md`](2026-10-15-product-architecture-pre-design/global-review.md) | 全局审查报告与架构重构前置设计（**待裁决**）：产品方向、冲突登记 F01–F10、契约评估、迁移门禁 M0–M6 与待裁决 D01–D12 |
| [`2026-10-15-product-architecture-pre-design/legacy-capability-audit.md`](2026-10-15-product-architecture-pre-design/legacy-capability-audit.md) | 旧口径与疑似退场能力审查清单（A01–A15）：用户面退场已证实，字段与恢复语义须分开裁决；**执行进度**：A01–A15 已逐项裁决并落地（A03/A04 删代码，A05/A06/A08 标 read-compat 与数据政策，A07/A09/A10 保留面定性 + 冷读 fixture，A11/A15 历史纠偏，A12/A13/A14 裁决 + 一致性契约）；仍待独立版本化迁移的是 A05 字段清除与 A06 写面停用 |
| [`2026-10-15-perf-observability-and-multi-binary/README.md`](2026-10-15-perf-observability-and-multi-binary/README.md) | 性能与可观测性基线 + 多二进制架构草案（**拟议，未实施**） |
| [`2026-10-19-three-defect-fixes/README.md`](2026-10-19-three-defect-fixes/README.md) | 三方向缺陷修复方案（多仓库 git 发现与切换 / HTML 沙箱渲染缓冲 / 工具记录阶梯提交与会话隔离）：现状证据、设计、边界测试矩阵与里程碑编排 |
| [`2026-10-21-deepseek-output-boundary-cache/README.md`](2026-10-21-deepseek-output-boundary-cache/README.md) | DeepSeek 模型输出缓存边界修复：工具轮 assistant content 与 reasoning/tool_calls 一起原样回放，消除每次工具调用只命中 user-input unit 的缺口；含红绿验证、删除清单与 Seele 发版要求 |
| [`2026-10-15-product-direction-doc-review/README.md`](2026-10-15-product-direction-doc-review/README.md) | 产品方向文档梳理（仅文档证据）：Seelex/SeelexDot/SeelexBoss 定位、能力→模块→文件追踪表、冲突与待裁决问题、方向建议与文档治理清单 |
| [`2026-10-28-service-split-performance-dot/README.md`](2026-10-28-service-split-performance-dot/README.md) | 当前服务边界与性能热点快照、S0–S5 开发规划、Exec Node 与 SeelexDot 的窄端口/MCP 契约（**规划，未实施**） |
| [`2026-11-02-gui-tray/README.md`](2026-11-02-gui-tray/README.md) | `wi-p4-gui-tray` 交付说明与验收手册：关窗=隐藏到托盘（D23）、托盘`退出`作唯一真退出口、`SingleInstanceLock` 二次启动唤回首实例、`--tray` 无窗口启动，并补上 P3 实报的"空闲收敛无定时器"缺口（`Options.SweepInterval`，判据不变） |
| [`2026-11-23-teammate2subagent-refactor/plan.md`](2026-11-23-teammate2subagent-refactor/plan.md) | Goal 吸收 Teamwork 与唯一执行单元 Subagent（`bound`/`ephemeral`）重构方案（**已实施**，取代早期 `teamwork-subagent-unification` 草案） |
| [`2026-11-25-narabe-uta-frontend-redesign/plan.md`](2026-11-25-narabe-uta-frontend-redesign/plan.md) | Narabe-uta 前端工作台排版改版方案与验收口径（**已实施**） |
| [`2026-11-26-thesis-update-materials/README.md`](2026-11-26-thesis-update-materials/README.md) | 毕业论文修正性更新素材包（实拍截图、Goal/Subagent 收敛与异步压缩 v2 替换口径、实测证据；**已应用至 `docs/thesis/`**） |
| [`2026-12-11-queue-lifecycle-and-subagent-observability/plan.md`](2026-12-11-queue-lifecycle-and-subagent-observability/plan.md) | 队列两段生命周期（编辑队列 queued 本地可排序 / 就绪队列 pending 服务端 append-only）与子代理可观测性如实反馈（live / unobserved / dead）设计稿（**实施中**）；前端重构所需端口见 [`gui/api/frontend-ports.md`](gui/api/frontend-ports.md) |
| [`2026-12-11-right-pages-refactor/plan.md`](2026-12-11-right-pages-refactor/plan.md) | 右栏页面体系重构（状态 / 工作台 / 资源 / Git / 子代理 / 设置 六页、浮岛直达新页面、旧页面删除、刻度导航左置、composer 显示项目名）设计稿（**未实施**）；子代理任务包见同目录 [`prompts.md`](2026-12-11-right-pages-refactor/prompts.md)，预览稿 `gui/frontend/preview/right-pages-preview.html` |
| [`2026-12-11-a2a-agent-actions/plan.md`](2026-12-11-a2a-agent-actions/plan.md) | A2A = hub 会话系统复用（父子从属关系，v33 `parent_session_id`）设计稿（**已被取代**：现行口径见 [`2026-12-12-child-session-management/plan.md`](2026-12-12-child-session-management/plan.md)） |
| [`2026-12-12-child-session-management/plan.md`](2026-12-12-child-session-management/plan.md) | 会话指针、双向无环图与 hub 服务发现：迁移与修复计划（**已实施，B1–B11 已完成，待 B12 真机验收**）：契约 v34–v35、会话指针与图索引、hub 按档案拉起下级、作业契约统一、删除执行面与 teamwork、文档同步；长期模型见 [`arch/session-lineage.md`](arch/session-lineage.md) |
