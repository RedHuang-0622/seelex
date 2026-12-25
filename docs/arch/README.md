# Architecture Documents

本目录存放跨模块、长期有效的架构事实与设计原则，例如依赖方向、协议语义、并发模型、存储模型和已知结构性缺陷。

适合放置：

- 多个代码模块共同遵循的边界。
- 已接受且仍有效的架构决策和演进路线。
- 需要长期维护的调用链、状态机和安全模型。

不适合放置单一模块的当前实现细节（写入模块 README）、一次性实施计划（写入日期工作包）或外部方案调研（写入 `docs/research/`）。文档必须标明哪些是当前实现、哪些是目标设计。

## 文档索引

| 文档 | 说明 |
|------|------|
| [`engineering-deep-dive.md`](engineering-deep-dive.md) | **工程档案（2026-12-07 快照）**：原仓库根 `README.md` 全文——跨进程 split 拓扑、事件与驻留状态机、11 条关键技术决策、Computer Use 媒体通道、性能历史基线、覆盖率口径、图标替换与项目结构。根 README 已改为产品叙事，机制事实以本篇为准 |
| [`seele-v2-runtime-architecture.md`](seele-v2-runtime-architecture.md) | Seelex 使用 Seele v0.1.1 远程模块边界的稳定架构（迁移完成） |
| [`application-middle-backend-boundaries.md`](application-middle-backend-boundaries.md) | Application / Middle / Backend / Store 的依赖矩阵、Session 聚合所有权与迁移期例外 |
| [`ARCHITECTURE_REVIEW.md`](ARCHITECTURE_REVIEW.md) | 上下文控制/数据流架构评审（历史，待与当前代码同步刷新） |
| [`plan.md`](plan.md) | 上下文、Skill、Plugin 与 Seele 薄封装实现方案 |
| [`design-decisions-mcp-storage.md`](design-decisions-mcp-storage.md) | MCP 中间件从 CAD 专属→通用→存储解耦的设计推演 |
| [`mcp-call-chain-flowchart.md`](mcp-call-chain-flowchart.md) | Agent 调用 MCP 全链路函数流 + 熔断事件通道 |
| [`agent-permission-subjects.md`](agent-permission-subjects.md) | **已退役（2026-11-22）**：旧"主体 × 路由组 × 位 + sudo"模型的迁移映射与历史锚点；现行口径见 [`permission-model-v2.md`](permission-model-v2.md) |
| [`context-improvement-plan.md`](context-improvement-plan.md) | Context 包拆分为 snapshot/provider/compactor/merger 方案 |
| [`skill-effort-architecture.md`](skill-effort-architecture.md) | Effort system prompt 与 Skill 用户上下文的当前实现设计 |
| [`agent-workbench-architecture.md`](agent-workbench-architecture.md) | DSL 对话卡片、Agent E2E、Workspace 沙盒与多会话并行总体架构 |
| [`subagent-visibility-design.md`](subagent-visibility-design.md) | 子代理详情查看系统设计方案 |
| [`session-snapshot-liveness.md`](session-snapshot-liveness.md) | Session、Snapshot、Runtime 投影与子代理回流的数据流及无死锁边界 |
| [`frontend-event-stream.md`](frontend-event-stream.md) | 前端实时链路：sessiond→hub→GUI/TUI 的事件转发、持久连接、ack/replay 与“快照仅恢复”边界 |
| [`readme-spec.md`](readme-spec.md) | 模块 README 编写规范：生态位/文件与函数索引/分卷/链接与编码约定 |
| [`context-prefix-chain.md`](context-prefix-chain.md) | 上下文前缀链路：稳定前缀 + 累积 context + plan/task 后置（已实现）；含压缩四区模型与边界判据（共识 + 已落地） |
| [`a2a-agent-team-factory.md`](a2a-agent-team-factory.md) | A2A AgentTeam 与角色工厂：subagent 外包边界、goal TL 第一实例、RoleSpec/TeamSpec 泛化设计（目标态） |
| [`agent-team-seat-vs-claim.md`](agent-team-seat-vs-claim.md) | 席位制 team work（order_roles/环/座位/裁决 gate）与认领式 teamwork（任务池/Assignee/并行节点）的机制对照、优势与代价、扬长避短；面向作品集的叙事与证据映射。**席位制那一半已于 2026-10-03 整条退场**（见 `docs/devlog/2026-10-03-seat-rotation-retired.md`），本篇按历史口径阅读 |
| [`agent-team-phase2-and-goal-vs-vmodel.md`](agent-team-phase2-and-goal-vs-vmodel.md) | Agent Team 第二阶段反思：市面多代理做法对照、现状「玩具感」诊断（带代码锚点）、改动清单，以及 goal 与 V 模型的范畴澄清（goal 是流程无关宿主，V 模型是团队顺序拓扑；goal 域只需把 acceptance 升级为阶段配对）；含待商榷 fork。**讨论输入，未改代码** |
| [`teamwork-leader-worker-architecture.md`](teamwork-leader-worker-architecture.md) | **历史设计（已实施后被 Goal 吸收 Teamwork / Subagent 统一重构取代，现行口径见 [`../2026-11-23-teammate2subagent-refactor/plan.md`](../2026-11-23-teammate2subagent-refactor/plan.md)）**：早期「leader + 异步 worker」重构方案，保留作演进追溯 |
| [`absent-state-reads.md`](absent-state-reads.md) | 模块 head 的读面口径：**"还没有这份数据"是状态，"读不出来"才是错误**——三档合法表达（空值档 / 哨兵档 / 退役档）、消费方义务与 contract test 登记 |
| [`workunit-single-lifecycle-one-implementation.md`](workunit-single-lifecycle-one-implementation.md) | 一件活的生命周期只有一份实现：接口先行 + 两个注册点只做转发（含 §8 交集与析构函数、§10 红灯先行）|
| [`workunit-ports-and-assembly.md`](workunit-ports-and-assembly.md) | 父（端口）清单与装配矩阵：作业面/现场/会话/读面四类端口 + 两步计划（① 只定作业端口 / ② 两张作业表合一）|
| [`workunit-duplication-inventory.md`](workunit-duplication-inventory.md) | 只读盘点：同一件事在仓库里有几份实现（worktree / 会话 / 作业面），含归并建议与不确定项 |
| [`seelex-project-board.md`](seelex-project-board.md) | 项目看板：会话级任务/里程碑的派生投影（`<项目根>/.seelex/board/<会话 ID>/{worktable,teamwork}.jsonl` + 汇总人读件 `BOARD.md`）与按需读取面；含行信封、`FoldProjectBoardRows`、同步器、装配门与按会话分目录契约（M1–M9 已落地） |
| [`remote-agent-node-feasibility.md`](remote-agent-node-feasibility.md) | 远程 agent 节点（员工节点）可行性：依赖倒置的三处可用缝（`roleEngine` / workunit 作业端口 / 契约-装配分离）、暴露阶梯 L0–L3、跨进程缺口清单、三桌面后端能力对照（含 macOS `ScrollTargets=false` 与 Linux 非 ASCII 注入缺陷）、灰度/金丝雀的载体选择（VM 池 + 真机对照）。**评估，未改代码** |
| [`permission-assembly.md`](permission-assembly.md) | 权限装配：把「主体 × 路由组 × 位 + 档位阶梯」改成**用户组 × 权限类型矩阵**，支持任意正交子集与默认拒绝。契约先行（`AssemblyPort`/`Gate`/`Requirement`）避免依赖倒置。角色权限向量已落地，早期矩阵 MVP 保留为历史验证。 |
| [`agent-team-work-vs-market.md`](agent-team-work-vs-market.md) | Agent Team「team work」与市场常见多代理方案的机制差异、收益与数据依据（含实测/静态度量/外部未复核口径的分层标注与局限清单）。**席位制部分已于 2026-10-03 退场，按历史口径阅读** |
| [`effort-system-design.md`](effort-system-design.md) | Effort 系统完整设计方案。**历史设计稿**：Effort Provider 扩展未实现；当前 Effort profile 与预算以 `application/prompt/effort.go` 为准，Skill 传输见 [`skill-effort-architecture.md`](skill-effort-architecture.md) |
| [`permission-v2-program.md`](permission-v2-program.md) | **跨仓总览（部分实施）**：权限改造三阶段 P1 上游机制（`Policy/Chain/AlwaysAsk`，上游代码完成未发版）→ P2 默认体系（两旋钮 + Effect/Risk + 四模式，上游代码完成未发版）→ P3 下游应用（S0–S4 已实施；S5 迁移与文档进行中）；含版本矩阵、退出门与成本估算 |
| [`dots-storage-jurisdiction.md`](dots-storage-jurisdiction.md) | **历史基线（T1–T5 已实施，单会话假设由 v2 演进取代）**：Dot 自己的对话（`dots/<id>/dots_message/`，复用会话引擎）+ 任务会话指针（`dots_pointer.jsonl` + 所有权 KV）+ 管辖权（owner 可删、guest 只能继续/中止）+ Dot 记忆独占作用域 |
| [`dots-v2-session-centric-im.md`](dots-v2-session-centric-im.md) | **已裁决（Decision-Complete，M0–M4 全部实施）**：会话中心的常驻聊天管家（Dot 物理剥离代码工具只管聊天与多项目派工路由、`ChatSession` 单份共享账本、群聊未 `@` 静默记上下文不揽活、个人主观 `DreamDigest` + `LRU+TTL` 热脏池 + `grep` + 聊天子代理三阶检索且零上下文污染、消息引用与 `@`、`K(关键指令) → V([]WorkerAgents)` 任务 KV 表、可编辑对比预览提示词优化卡与输入框底栏净化；外部公共 IM 仅冻结外联方案暂不实装；含 D1–D12 红测与 M0–M4 里程碑） |
| [`memory-system-v2.md`](memory-system-v2.md) | **目标设计（已定稿，暂未施工）**：记忆系统 v2（方案 E+）——正式下线离线 Dream，采用独立记忆进程 `seelex-memoryd` + `seelex-hub` 调度、回合结束 3 分钟无交互透传 `ReplayHistory` 热快照、项目粒度 EDF×$c\mu$ 优先串行队列 + AoI 同会话队内合并、并半格左指针水位、L1 整理即升格 L2（单 FIFO + 32B MinHash 1ms 同义判重）、Dot 双源管辖收敛、2-adic 梅森素数位图索引 + Stern-Brocot 有理序键 + ACT-R 冷归档；含寓言、8 组公式符号一对一拆解、D1–D10 红测与 M0–M5 里程碑 |
| [`permission-model-v2.md`](permission-model-v2.md) | 权限模型 v2（**破坏性替换，已实施 S0–S4**）：两个旋钮（`SandboxMode` × `ApprovalPolicy`）+ 工具自带声明（`Effect/Risk/AlwaysAsk/PathArgs`）+ 委派面 mandate + 四模式与「允许操作电脑」收窄开关；含 10 条缺陷与红测、里程碑与旧用例翻新清单、lint/性能/锁/race/上游接入口验证 |
| [`seele-permission-pluggable.md`](seele-permission-pluggable.md) | **上游 Seele 提案（已实施，未发版）**：权限体系插件化——`Policy` 接口 + `Chain`（`deny>ask>allow>pass`）+ `ToolMeta.AlwaysAsk` 结构化不变量 + 合规测试套件；含 U0–U4 上游里程碑、D0–D4 默认体系与下游采纳顺序 |
| [`permission-path-gating.md`](permission-path-gating.md) | Permission Gate 路径归属判定详细设计 |
| [`role-permission-registry.md`](role-permission-registry.md) | 角色权限登记（目标设计）：权限向量词表（含 UI 别名）、五级优先级 `user_allow > agent_dispatch > session_default > role_default > global_default` 的逐标签语义、登记键 `(sessionID, role)` 与并发纪律、会话加载恢复顺序与降级、账号维度三格（`context_window`/`permission_vector`/`default_plugin`）、与权限矩阵的子集关系、判据 A1–A10 与分期 R0–R5 |
| [`plan-executor.md`](plan-executor.md) | Plan Executor（plan 执行域组件）架构（已实现） |
| [`plan-visualization-design.md`](plan-visualization-design.md) | Plan 可视化系统设计（设计稿） |
| [`plugin-skill-restructure.md`](plugin-skill-restructure.md) | Plugin / Skill 文件架构重构方案（2026-07-19） |
| [`session-board-metadata-lifecycle.md`](session-board-metadata-lifecycle.md) | 会话粒度看板元数据与生命周期（goal 看板 / 团队看板）；已裁决（2026-10-02） |
| [`state-machine-inventory.md`](state-machine-inventory.md) | 状态机总表：状态枚举统一口径与现存零散字符串比较的地图 |
| [`team-board-gui-tui-contract.md`](team-board-gui-tui-contract.md) | 团队看板接 GUI + TUI 同源同步契约（draft） |
| [`context-prefix-stability-l1.md`](context-prefix-stability-l1.md) | 上下文前缀稳定性根治方案（**已实现**）：五条不变量（字节冻结 / 只追加 / 指针而非平移 / 前缀有键 / L1 派生）+ L1–draft–actor 三层（轮尾提交、ack 后清空）+ `prefix_key` 六格 + 双纪元表（`memory_update` / `tools_update` + `⟦toolset⟧` 哨兵）+ **字符级前缀探针（draft 每次追加即采样，cum/last/byTurn 三口径计数叠加，与 `prefix_key` 对撞分出预期/意外失效）**；替换 `context-prefix-chain.md` 的"每轮重投影"部分 |
| [`workunit-progress-read-surface.md`](workunit-progress-read-surface.md) | workunit 进度读面（后端接口形状）只读勘定 |
| [`hitl-control-plane.md`](hitl-control-plane.md) | HITL 控制面（**部分实施**：审批事实、决策账本与可逆点用例层已落地，可逆点尚未接入审批放行路径）：三个不变式（一屏一决 / 无证据不请求 / 批准即可逆）、五件套（Proposal · Checkpoint · Ledger · Guard · Board）、三元分级与信息三档 |
| [`session-process-split.md`](session-process-split.md) | Session 的进程 / 场地 / 执行面拆分（**已落地**，唯一实施口径见 [`session-split-implementation-spec.md`](session-split-implementation-spec.md)）：四条约束（写权唯一 `SessionLease+epoch` / 场地独占 `Site` / 执行面不可变 `Surface` / 客户端无状态）与领域状态机 |
| [`control-board-and-driver-api.md`](control-board-and-driver-api.md) | 控制板与驱动 API（**已落地**，唯一实施口径见 [`session-split-implementation-spec.md`](session-split-implementation-spec.md)）：`hub` 索引/路由/租约仲裁/LRU、`HubUPID`、观察者 push 模型与 `turn.on/off` ack 语义 |
| [`infra-binaries-and-entries.md`](infra-binaries-and-entries.md) | Infra 二进制拆分与根目录入口（**已落地**，唯一实施口径见 [`session-split-implementation-spec.md`](session-split-implementation-spec.md)）：`seelex-hub` / `seelex-sessiond`（`--role=session\|subsession`）/ `seelex_gui` / `seelex_tui` 边界与孤儿治理 |
| [`session-split-implementation-spec.md`](session-split-implementation-spec.md) | **实现口径（decision-complete，唯一实施依据）**：把 session 拆分 / 控制板与驱动 API / infra 二进制与根入口 / HITL 控制面 / 常驻与托盘五份设计稿压成一份实施规格——D1–D26 决策表（全部已定，无待决项）、终态契约冻结项、P0–P6 里程碑与 19 个工作项（各带判据）、端到端总验收脚本、非目标与回退表。执行期与其它文档冲突以本文为准 |
| [`goal-auto-continue.md`](goal-auto-continue.md) | goal 未收口时**在轮边界**的自动续跑：现状核对（goal 栈/`Continuation`/`IsContinuableStatus`/四个中断入口/既有 `CompletionApplication` 触发链）+ 五条结论（触发条件、合成"继续"输入、防呆四条、可观测落点、与 sessionpolicy/continuation 的关系）+ 排除掉的已有机制清单。**已施工**（2026-11 口径：C2 从"被硬中断"改为"走到轮边界"，续跑分推进型/重试型两类，上限与退避只作用于重试型） |

## 会话数据流：架构层与方法

一次会话操作（提交 / 新建 / 恢复 / 分支 / 持久化）经过的层与方法：

```mermaid
flowchart LR
    FE["前端（GUI / TUI）"] -->|invoke| BR["gui.Bridge"]
    BR -->|Submit / BeginNewSession / ResumeSession / ForkSessionLatest| SVC["application.Service"]
    SVC -->|TransitionLock + 会话用例（materialize / resume / fork）| CRD["session_runtime.Coordinator"]
    CRD -->|LocateSession / LoadSessionRecord / LoadHistoryTailWindow / PrepareFork| ST["store.Router"]
    SVC -->|BindProjectRoot / SwitchSessionTasks / AttachSessionContext| RT["seelebridge.Runtime"]
    SVC -->|startChat → runChat| EP["adapters.EnginePort"]
    EP -->|ChatStreamFor / ResumeSession / SetSystemPromptFor（按会话路由）| SESS["framework session.Session"]
    RT -->|按会话 bundle 创建/持有引擎| EP
    SESS -->|流式 chunk / tool hooks| SVC
    SVC -->|bumpLocked + publishSessionEvent| HUB["EventHub"]
    HUB -->|seelex:event / Snapshot| FE
```

关键方法（真实签名见各模块 README 的函数索引）：

- 提交：`Service.Submit` → `submitConversation` → `materializeDraftSession` → `startChat` → `runChat` → `EnginePort.ChatStreamFor`
- 新建：`Service.BeginNewSession`（草稿槽位）→ 首次提交物化
- 恢复：`Service.ResumeSession` → `resumeSession`（三读 + 会话级 `SetSystemPromptFor`）
- 分支：`Service.ForkSessionLatest` → `forkSessionLocked` → `Coordinator.PrepareFork` → `SaveCommitWorkspace`
  （**会话分叉 ForkSession**：独立子会话 + tool-results 物理复制 + 可达 ref 裁剪，口径见
  `kernel/session/fork.go` 头部；**子代理派发 ForkSubagent** 不走这条——
  它经 workplan DAG 落 `subagent_<hash>/` 子树并复用主会话 `big_tool_result`，无独立 refs 索引）
- 持久化：`Coordinator.PersistCurrentSession` → `SessionPort.SaveCommit` → `Router.SaveCommit`（原子写 sessions-json）
