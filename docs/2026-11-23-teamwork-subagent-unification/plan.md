# 长任务与子代理统一：Workstream + Subagent + Agent Profile 详细设计（第一版设计门禁稿）

> **已被取代（2026-11-23）**：用户对 N1–N6 拍板后，模型改为“Goal 吸收 Teamwork、teammate 正式改名 subagent、跨进程强制、全领域 Profile、技能随发行包”，见
> [`docs/2026-11-23-teammate2subagent-refactor/plan.md`](../2026-11-23-teammate2subagent-refactor/plan.md)。
> 本文保留为第一版设计门禁记录：**缺陷编号 D1–D14 与红测名仍然有效**；模型章节（§1–§2）以新稿为准，不再按本文实施。

创建：2026-11-23 · 状态：**已被新稿取代**。本文是 [`AGENTS.md`](../../AGENTS.md) §9 与 §12 的产出：领域归属 → 聚合与不变式 → 契约 → struct → 下游影响 → 红测 → 迁移，全部先于生产代码。

- 外部调研：[`docs/research/2026-11-23-subagent-role-catalog-survey.md`](../research/2026-11-23-subagent-role-catalog-survey.md)
- 既有执行面基线：[`docs/arch/teamwork-leader-worker-architecture.md`](../arch/teamwork-leader-worker-architecture.md)
- 既有子进程基线：[`boot/README.md`](../../boot/README.md) §子进程委派
- 插件/技能基线：[`backend/engine/plugin/README.md`](../../backend/engine/plugin/README.md)、[`backend/engine/skill/README.md`](../../backend/engine/skill/README.md)

---

## 0. 一句话口径

**把「长任务执行面」收敛成一个模型：一个 Workstream（目标 + 可选里程碑计划）+ 一种执行单元 Subagent（跨进程）+ 一套可管理的 Agent Profile（固定角色 × 固定插件/技能搭配）。**

三条由它推导的硬决定：

1. **Subagent 是唯一执行单元**。`teammate` 不再是第二种执行体，只是“绑定到 WorkItem、现场与会话由团队托管”的 Subagent 的**兼容标签**（wire 值保留，前端不改）。
2. **Goal 与 Teamwork 在应用层合并成一个聚合**。目标栈与计划/派发仍是各自领域的唯一实现，但生命周期、工具入口、门禁由 `application/workstream` 一处编排；不得把两个状态机物理复制进一个大包。
3. **派发只有一条执行路径**。`fork_subagents`（临时/批量）与 `team_dispatch`/`team_item`（里程碑绑定）都落到同一个 `Dispatcher` 端口，再落到同一个 `SubsessionSpawner`；不再有“一个同进程、一个跨进程”的双实现。

### 0.1 待拍板（实施前必须回答）

| # | 问题 | 起草倾向 | 影响 |
|---|---|---|---|
| N1 | Goal + Teamwork 的“合并”是**应用层聚合**还是物理包合并？ | 应用层聚合（`application/workstream` 拥有不变式，`kernel/goal` 与 `backend/multiagent/teamwork` 各自保留唯一实现） | 决定是否会产生上帝包；物理合并会触碰 §10 红线 |
| N2 | `teammate` 是否允许只作为 wire/持久化兼容值保留？ | 是；内部统一 `Subagent{Persistence: bound}`，用一个映射函数出 wire | 决定前端是否必须改（用户要求不改） |
| N3 | 领域插件是否默认全局激活？ | 否；只由 Agent Profile 在派发时装配 | 保住现有“全局插件单选”语义，避免主代理工具面被领域能力污染 |
| N4 | 预置角色范围：用户点名的 18 个一次做，还是先 6 个？ | 先 6 个主干（general-purpose / backend-coding / frontend-taste-review-coding / test-case-building / teacher / de-ai-writing），其余按 M6 分批 | 决定 M5/M6 的交付体积 |
| N5 | 跨进程默认开启、测试/无 spawner 时回退同进程，是否接受？ | 接受；回退必须显式告警并出现在诊断读数里 | 决定 hermetic 测试与 headless 的可用性 |
| N6 | 上游许可证策略：NC / source-available 是否排除出发行包？ | 排除；`redistributable: false` 只能本机使用 | 决定哪些预置 agent 能随 `make release` 分发 |

---

## 0.2 工程纪律（本变更的硬约束）

1. **契约先行**：先加 DTO/端口/红测，再改实现；任何一步没有会红的用例，视为没有开始。
2. **先红后绿**：每条缺陷在 §3 都有编号与红测名；修完必须复跑同一用例（§6），不许放宽断言。
3. **单一实现**：派发执行、profile 解析、goal 生命周期、teammate 映射各自只能有一处判据；交付必须列删除清单（文件:行 → 新唯一位置）。
4. **删除顺序与编译门槛**：先让新路径接线并过用例，再删旧路径；每一步 `go build ./...` 必须绿，禁止“先删后补”。
5. **备份与 commit 边界**：不执行 `make clean/release`、`rebuild-gui`、`git clean/reset`；不动 `.seelex`、`config/*.yaml`、`dist/` 内用户数据。按 `MEMORY.md` 危险操作铁律先中文预警。
6. **迁移与告警义务**：所有保留的兼容面（`teammate` wire、`--kind=teammate`、旧 `fork_subagents` schema）必须登记旧面、新面、首调用方、删除里程碑、归零命令。
7. **不碰前端**：`gui/frontend/` 不修改；只允许在后端投影层做 wire 兼容映射，并加 golden 门禁。
8. **文档同步**：改契约/工具/JSON/持久化格式时，同步改对应模块 README、`plugins/curated.yaml` 与测试。

---

## 1. 灵感 + 模型

### 1.1 外部灵感（谁这么做过、抄哪一条）

| 来源 | 抄哪一条 | 不抄哪一条 |
|---|---|---|
| Claude Code / ZCode 的 subagent 模型 | “主代理派发子代理，子代理有独立上下文与工具面，返回句柄” | 不抄“子代理只在父进程内跑”这一实现细节 |
| [VoltAgent/awesome-claude-code-subagents](https://github.com/VoltAgent/awesome-claude-code-subagents) | 按专业领域组织角色（backend/frontend/testing/research/education） | 不整包依赖其 150+ 角色 |
| [anthropics/skills](https://github.com/anthropics/skills) / agentskills.io | `SKILL.md` 作为可移植技能单元 | 不把技能正文改写成 Seelex 私有格式 |
| [Figma MCP](https://developers.figma.com/docs/figma-mcp-server/) | “设计文件 → 代码”的 MCP 能力面 | 不在 profile 里硬编码 Figma token |
| [browser-use/video-use](https://github.com/browser-use/video-use) | “转写 → EDL → 渲染 → 自评”的定式视频流水线 | 不把渲染器绑死在单一引擎 |
| Kubernetes 的 Pod/Job 模型 | “执行单元 + 持久化策略（ephemeral/bound）”分离 | 不引入 Pod 级调度复杂度 |

### 1.2 目标领域模型（愿景）

```text
Workstream（一次长任务，按 Session 唯一）
├── Goal（目标：正文、完成条件、状态；沿用 kernel/goal 的栈）
├── Plan（可选：里程碑屏障 + WorkItem DAG；沿用 teamwork）
├── Dispatches（执行事实：Subagent 的 handle、profile 快照、终态）
└── Policy（默认 profile、并发上限、预算）

Subagent（唯一执行单元）
├── Persistence: ephemeral（临时派送，跑完即清）| bound（绑定 WorkItem，现场/会话托管）
├── Profile: AgentProfile 的不可变快照（prompt + plugins + skills + sandbox + 预算）
├── Transport: 跨进程 sessiond（默认）| 同进程（仅回退/测试）
└── Result: handle + 有界结论 + 输出文件引用

AgentProfile（可管理的固定角色）
├── id / name / domain / description
├── system_prompt（岗位说明书；由 Seelex 维护）
├── plugins[] / skills[]（能力包；技能正文一律来自开源 vendored）
├── tools_policy / model_policy / max_turns / max_loops / workspace_mode
└── origin: builtin | user | imported；version
```

**必须维持的不变式**

| # | 不变式 | 违反时的行为 |
|---|---|---|
| I1 | 一个 Session 至多一个 Open 的 Workstream | 第二个 `EnsureOpen` 复用；跨 Session 不共享 |
| I2 | Plan 必须绑定当前 active Goal；无 Goal 时创建 implicit Goal | 显式审计行 `implicit=true`；不静默无目标 |
| I3 | 临时派发不要求 Plan/里程碑，但要求 Workstream Open | 无 Workstream 时先 `EnsureOpen` |
| I4 | 每次派发解析出**不可变** Profile 快照（id + prompt hash + plugins） | 解析失败/未知名/重复插件显式拒绝 |
| I5 | 执行单元只有 Subagent；`teammate` 只是 bound 的 wire 标签 | 新代码不得新增 `KindTeammate` 分支 |
| I6 | Subagent 不得再派发 Subagent（进程深度闸） | 工具面对子代理隐藏 + 派发端口显式拒绝 |
| I7 | `goal_done` 要求所有该 Goal 下的 Dispatch 已终态 | 有在飞则拒绝，`force=true` 才允许并记审计 |
| I8 | Workstream 关闭 = 可选 `team_close`（先）+ `goal_done`（后） | 顺序反了显式报错；不自动替用户收口 |

### 1.3 需要达到的效果（可验收）

1. 主代理调用 `fork_subagents` 时，每条子代理**真的起一个 `sessiond --role=subsession` 进程**（有 pid、可单独收尸、可单独超时），而不是父进程 goroutine。
2. 同一个子代理可以携带 profile：`profile: frontend-taste-review-coding` → 子会话的系统提示词、插件/技能、沙箱档与预算都来自该 profile；用户输入仍由主代理在 `goal` 字段写。
3. 同一个 profile 既能被临时派发（`fork_subagents`），也能被里程碑派发（`team_item`/`team_dispatch`）；两者走同一执行路径、同一句柄面、同一 kill 语义。
4. 没有 Plan 时也能临时派发；有 Plan 时派发自动归属当前 Goal；`goal_done` 不会在还有在飞子代理时假装收口。
5. 预置 6 个 profile 开箱可用；用户可以用 `agent_create`/`agent_update` 建自己的 profile；`$prompt-optimizer` 能改写 profile 的系统提示词。
6. 前端零改动：bound 子代理仍以 `teammate` 出现在现有会话列表/团队看板；`gui/frontend/dist/*.test.mjs` 全绿。

### 1.4 伪代码（判定/调用链的关键分支）

**派发（唯一入口）**

```text
func Dispatch(ctx, req):
    ws := workstream.EnsureOpen(ctx, req.SessionID)     # I1/I2/I3
    profile := profiles.Resolve(req.ProfileID)          # user > project > builtin（ProfilePort）
    if profile == nil: reject("profile not found")
    member := materialize(profile, req.Overrides)       # I4 快照，之后不再读文件
    validate(member.plugins, defined, cap, duplicates)  # 未知名/重复/超限显式拒绝
    if req.Mode == bound:
        item := plan.Item(req.ItemID)                   # 闸门：里程碑 + 依赖
        worktree := item.Worktree
        persistence := bound
    else:
        worktree := bindAdHoc(req.ProfileID)            # 独立现场，仍受 ProjectScope
        persistence := ephemeral
    if nested(ctx): reject("subagent cannot dispatch subagent")  # I6
    handle := dispatcher.Dispatch(DispatchRequest{
        Kind: subagent, Persistence: persistence,
        ProfileID, ProfileHash: hash(member), GoalID: ws.GoalID,
        RoleName, Member, Worktree, Task: req.Goal, BatchID: req.BatchID,
    })
    recordSnapshot(handle, profile)                     # 审计 + 看板
    return handle
```

**传输选择（唯一分支点）**

```text
func (d *DispatcherAdapter) Dispatch(req):
    if d.spawner != nil:
        return d.spawner.Spawn(req)                     # 跨进程（默认）
    warnOnce("subsession spawner unavailable: falling back to in-process")
    return d.inProcess.Run(req)                         # 仅回退/测试
```

**Goal + Teamwork 生命周期**

```text
goal_begin        -> workstream.BeginGoal
team_plan         -> workstream.EnsureOpen; bind Plan.GoalID = active Goal
team_item/dispatch-> workstream.Dispatch(mode=bound)
fork_subagents    -> workstream.Dispatch(mode=ad-hoc, batch=B)
team_close        -> settle plan; Workstream stays Open
goal_done         -> if inFlight(goal) && !force: reject; else Close
```

### 1.5 采用的设计模式（每条解决什么问题）

| 模式 | 落点 | 解决什么问题 |
|---|---|---|
| Ports & Adapters | `application/workstream` 定义 `Executor`/`ProfilePort`/`GoalPort`/`PlanPort`；`internal/host` 实现；`boot` 注入 | 应用层不依赖 backend；传输/目录可替换 |
| Strategy | `Transport`（process / in-process）与 `Persistence`（ephemeral / bound） | 去掉 `KindTeammate` 分支，差异只出现在装配表 |
| Registry | `backend/engine/agentprofile` | 固定角色目录 + 用户覆盖 + 版本 |
| Unit of Work | `application/workstream` | 跨 goal/plan/dispatch 的事务顺序唯一 |
| Facade + 兼容别名 | `teammate` wire 映射、`--kind=teammate` | 前端零改动、旧记录可读 |
| Composite | Workstream = Goal + Plan + Dispatches | 一个产品概念，两个内部领域实现 |

**明确不采用**：把 `kernel/goal` 搬进 `backend/multiagent/teamwork`（会造上帝包、破坏依赖方向）；把 profile 做成第二种插件（会重复能力装配判据）。

### 1.6 需要改动的文件（分层清单）

**契约层 `contract/`**

- 新增 `contract/dto/agentprofile.go`：`AgentProfile`、`AgentProfileSummary`、`ProfileSource`。
- 新增 `contract/dto/workstream.go`：`WorkstreamView`、`DispatchView`、`DispatchMode`。
- 新增 `contract/workstream.go`：`DispatchPort`（backend 工具外壳唯一可依赖的派发入口，零依赖）。
- 修改 `contract/dto/agentteam.go`：`RoleSpec` 增加 `ProfileID`（可选；显式字段仍优先）。
- 修改 `contract/dto/teamwork_plan.go`：成员行增加 `ProfileID`（可选）。
- 修改 `contract/dto/teamwork_board.go`：看板成员/工作项回读增加 `ProfileID` 与 `ProfileHash`（只增）。

**应用层 `application/`**

- 新增 `application/workstream/{application.go,ports.go,dispatch.go,lifecycle.go,README.md}`；它**实现** `contract.DispatchPort`，并定义自己的 `Executor`/`ProfilePort`/`GoalPort`/`PlanPort` 窄端口。
- 修改 `application/goal/application.go`：**不新增门禁**；Goal 状态机保持唯一实现。`goal_done` 工具入口改经 `workstream.Close`，在飞门禁只在 workstream 一处判。
- 修改 `application/assembly/`：只做兼容门面转发，不复制判据。

**组合根适配 `internal/host/`**

- 新增 `internal/host/workstream_ports.go`：实现 `application/workstream` 的 `Executor`/`ProfilePort`/`GoalPort`/`PlanPort`，把调用转给 `backend/multiagent/teamwork`、`backend/engine/agentprofile` 与 `backend/engine/assemble.Runtime.RunWorker`。
- 依赖方向：`internal/host` 是唯一同时 import application 与 backend 的适配层；`backend` 只 import `contract`，不 import `application`。

**后端 `backend/`**

- 新增 `backend/engine/agentprofile/{loader.go,profile.go,registry.go,store.go,README.md}`。
- 修改 `backend/engine/assemble/{runtime.go,runtime_subagent.go}`：给 `fork.Tool` 注入 `contract.DispatchPort`（`SetDispatchPort`，与既有 `SetSubsessionSpawner` 同形）。
- 修改 `backend/tool/fork/{types.go,tool.go}`，新增 `batch.go`：`SubagentSpec` 增加 `profile`/`plugins`/`skills`；批次调度改为调用**注入的** `contract.DispatchPort`；保留 schema 兼容。
- 修改 `backend/tool/node/agent_node.go`：仅作为同进程回退执行体，不再承担“默认子代理传输”。
- 修改 `backend/multiagent/teamwork/coordinator.go`：新增 `DispatchProfile`；缩小计划锁范围；profile 解析结果进 `WorkerRequest`。
- 修改 `backend/multiagent/teamwork/items.go`：WorkItem 派发继承成员 `ProfileID`。
- 修改 `backend/workunit/{ports.go,contract.go}`：`SubsessionSpawnRequest` 增加 `ProfileID`/`ProfileHash`/`GoalID`/`BatchID`/`Persistence`；`Kind` 注释改为纯标注。
- 新增 `backend/tool/agentprofile/`：`agent_list/get/create/update/delete` 工具。
- 修改 `backend/tool/registry/policy.go`：新工具对子代理隐藏；主代理可见。
- 修改 `backend/limit/policy/{decls.go,policy.go}`：新增 `agent_manage` 组。

**装配/启动 `boot/`**

- 修改 `boot/sessiondapp/sessiond.go`：放行 `--plugin` 对 `--kind=subagent`；profile 走 `--spec`。
- 修改 `boot/sessiondapp/subsession_spawn.go`：请求新字段落 spec；子进程首事件记 profile hash。
- 修改 `boot/sessiondapp/sessiond_teammate.go`：profile prompt 与既有 base prompt 的组合顺序。
- 新增 `boot/sessiondapp/sessiond_agent_tools.go`：注册 `agent_*` 工具。
- 修改 `boot/sessiondapp/sessiond_teamwork_assembly.go`：ad-hoc 派发接线。

**数据/发行**

- 新增 `agents/README.md`、`agents/<id>/agent.md`（预置 profile）。
- 新增 `plugins/software-engineering/`、`plugins/academic-writing/`、`plugins/design-studio/`、`plugins/video-studio/`、`plugins/teaching/`、`plugins/prompt-studio/`。
- 修改 `plugins/curated.yaml`：entries/presets 登记新插件与 pending。
- 新增 `scripts/vendor_skill.py`：从上游 vendored 技能正文并生成 `PROVENANCE.md`。
- 修改 `test/tool_meta_declaration_test.go`：登记 `agent_*`。

**前端**

- **业务与 UI 零修改**。只新增一个后端投影映射与一个 wire golden 测试文件（不触碰任何渲染/交互代码）。

---

## 2. 调研依据与架构

### 2.1 外部条款摘要

1. **Skill 是正文，不是配置**：`SKILL.md` 的正文按需加载，`name + description` 进系统提示词。Seelex 的 `skill.Loader` 已经支持目录化与插件 scope，新增领域技能不需要新格式。
2. **角色是“专业分工 + 固定搭配”**：VoltAgent 用 10 类 150+ 角色证明“角色数量不是问题，分类与默认搭配才是”；Seelex 用 `AgentProfile` 固定 `prompt + plugins + skills + sandbox + 预算`。
3. **跨进程是生命周期问题，不是性能问题**：`boot/README.md` 已实测 spawn→注册 300–700ms；subagent 过去不进进程的理由是“短任务多、生命周期不出父回合”。本次改变的是产品语义：临时派发也要能独活、可单独收口，因此接受 spawn 成本。
4. **许可证是发行门**：NC 与 source-available 资产不得进入发行包；`PROVENANCE.md` 的 `redistributable` 是唯一判据。
5. **提示词优化是技能，不是服务**：`prompt-engineer` 类技能提供流程（理解 → 设计 → 测试 → 迭代），Seelex 只负责把它装进 `prompt-studio` 并暴露给主代理。

### 2.2 包级架构图

```mermaid
flowchart TB
    subgraph FRONTEND["前端（零修改）"]
        GUI["gui / tui / im"]
    end

    subgraph APP["应用层"]
        AS["application/assembly<br/>兼容门面"]
        WS["application/workstream<br/>聚合与生命周期"]
        GA["application/goal<br/>Goal 用例"]
    end

    subgraph CONTRACT["契约层"]
        DTO["contract/dto<br/>AgentProfile / Workstream / Dispatch"]
        DPORT["contract.DispatchPort<br/>工具外壳唯一派发入口"]
    end

    subgraph HOST["组合根适配"]
        HOSTAD["internal/host/workstream_ports<br/>Executor / GoalPort / PlanPort"]
    end

    subgraph BACKEND["后端领域"]
        APR["backend/engine/agentprofile<br/>目录与解析"]
        DISP["backend/engine/assemble<br/>RunWorker / 进程或回退"]
        TW["backend/multiagent/teamwork<br/>Plan / WorkItem / Dispatch"]
        FORK["backend/tool/fork<br/>批量派发外形"]
        WU["backend/workunit<br/>SubsessionSpawner / Kind"]
    end

    subgraph BOOTLAYER["组合根"]
        BOOTO["boot/sessiondapp"]
        SPAWN["subsession_spawn<br/>真进程"]
    end

    GUI --> AS
    AS --> WS
    WS --> GA
    WS --> DTO
    APR --> DTO
    FORK --> DPORT
    DPORT -. 实现 .-> WS
    WS -. Executor / Profile .-> HOSTAD
    HOSTAD --> TW
    HOSTAD --> DISP
    HOSTAD --> APR
    DISP --> WU
    WU --> SPAWN
    BOOTO --> WS
    BOOTO --> APR
    BOOTO --> DPORT
```

依赖方向：前端 → 应用 → 契约；应用只依赖端口，不 import backend；`backend` 只 import `contract`，不 import `application`；`internal/host` 是唯一同时 import application 与 backend 的适配层；`boot` 是组合根。

### 2.3 数据流/时序图

**A. 临时派发（`fork_subagents`，无里程碑）**

```mermaid
sequenceDiagram
    autonumber
    participant M as 主代理
    participant F as fork_subagents
    participant WS as application/workstream
    participant D as contract.DispatchPort
    participant A as internal/host 适配器
    participant S as sessiond --role=subsession

    M->>F: fork_subagents([{profile, goal}])
    F->>D: Dispatch(mode=ad-hoc, batch=B)
    D->>WS: 结构满足（boot 注入的实现）
    WS->>WS: EnsureOpen + Resolve(profile) + 快照
    WS->>A: Executor.Dispatch(DispatchRequest)
    A->>A: 建 worktree + 登记 job(handle)
    A->>S: Spawn(spec: profile + task)
    S-->>A: 进程句柄
    A-->>WS: handle
    WS-->>F: handles
    F-->>M: 受理回执（不等待）
    M->>M: bg_manage(op=fetch) 取回
```

**B. 里程碑绑定派发（`team_item`）**

```mermaid
sequenceDiagram
    autonumber
    participant L as leader（主代理）
    participant T as team_item
    participant WS as application/workstream
    participant A as internal/host 适配器
    participant TW as teamwork.Coordinator
    participant D as assemble.Runtime.RunWorker
    participant S as sessiond

    L->>T: team_plan(goal, milestones, work_items)
    T->>WS: EnsureOpen + BindPlan(goal_id)
    L->>T: team_item(item_id)
    T->>WS: Dispatch(mode=bound, item_id)
    WS->>A: Executor.Dispatch(profile=member.profile || 默认)
    A->>TW: ItemGate + 归属校验 + jobs 派发
    TW->>D: WorkerRunner
    D->>S: Spawn(persistence=bound, work_item_id)
    S-->>D: 进程
    S-->>TW: 终态记录
    TW-->>L: 尾插回执
```

**C. Workstream 生命周期**

```mermaid
stateDiagram-v2
    [*] --> Open: goal_begin / EnsureOpen
    Open --> Planned: team_plan
    Open --> Working: ad-hoc dispatch
    Planned --> Working: team_item / team_dispatch
    Working --> Working: settle / accept / fail
    Working --> Closing: team_close（可选）
    Working --> Closed: goal_done（无 Plan）
    Closing --> Closed: goal_done
    note right of Open
        implicit Goal 由首次 EnsureOpen 创建
    end note
```

---

## 3. 现状与缺陷

### 3.1 现状结构（在哪、长什么样）

| 能力 | 当前落点 | 事实 |
|---|---|---|
| 子代理派发 | `backend/tool/fork` + `backend/tool/node` + `backend/engine/assemble/runtime_subagent.go` | `fork_subagents` 在**父进程内**用 plan DAG 跑 `AgentNode`，`AgentNode` 直接 `factory.NewAgent` + 同进程会话 |
| 团队成员派发 | `backend/multiagent/teamwork` + `runtime_role_turn.go` + `boot/sessiondapp` | `team_dispatch`/`team_item` 走 jobs.Manager + WorkerRunner；默认 `SEELEX_SUBSESSION_PROCESS=1` 时起 `sessiond --role=subsession` |
| 跨进程 | `boot/sessiondapp/subsession_spawn.go` + `backend/workunit.SubsessionSpawner` | 端口注释明确“只服务 teammate”；spawn 请求硬编码 `KindTeammate` |
| 子代理插件 | `boot/sessiondapp/sessiond.go:772` | `--plugin` 只允许 `--kind=teammate`；subagent 继承宿主装配 |
| 角色配置 | `contract/dto/agentteam.go` `RoleSpec`、`store/role` | 已有 `SystemPrompt`/`Plugins`/`ToolsPolicy`/`PermissionGroups`/`ModelPolicy`，但只在**会话级** `roles.json`，没有全局预置目录 |
| Goal | `kernel/goal` + `application/goal` | 目标栈 + 自动续跑；工具 `goal_begin/update/status/done` |
| Teamwork | `backend/multiagent/teamwork` | 里程碑屏障 + WorkItem DAG + jobs；工具 `team_*` |
| Skill/插件 | `backend/engine/skill`、`backend/engine/plugin`、`plugins/` | 目录化 `SKILL.md`；`curated.yaml` 四问；现有插件 `default/hardware/impeccable/onlyoffice` |

### 3.2 编号缺陷表

| # | 现象 | 根因（file:line） | 能证明它的红测 |
|---|---|---|---|
| D1 | `fork_subagents` 的子代理与父同进程，父退出/崩溃即失去现场，不能单独收尸 | `backend/workunit/ports.go:66-80`（端口只服务 teammate）；`boot/README.md` §子进程委派（subagent 不进进程是“产品决定”） | `backend/engine/assemble.TestForkSubagentUsesSubsessionSpawner`（fake spawner 期望被调用，当前 0 次） |
| D2 | 子代理不能携带插件/技能装配 | `boot/sessiondapp/sessiond.go:772`（`--plugin` 只用于 teammate） | `boot/sessiondapp.TestSubsessionSubagentAcceptsPlugins`（当前 normalize 报错） |
| D3 | `fork_subagents` 无法指定角色/profile，系统提示词只有通用章程 | `backend/tool/fork/types.go` `SubagentSpec{ID, Goal, MaxLoops}` | `backend/tool/fork.TestSubagentSpecCarriesProfile`（传 `profile` 后子会话 prompt 不含 profile 文本） |
| D4 | 没有 Plan 就不能派发 teammate；临时派发被 `requireTeam`/`memberFor` 挡住 | `backend/multiagent/teamwork/coordinator.go:156-172` | `backend/multiagent/teamwork.TestDispatchProfileWithoutPlan`（当前返回“不在计划里”） |
| D5 | Goal 与 Teamwork 各自生命周期，`team_plan` 不绑定 active Goal，`goal_done` 不看计划/派发 | `application/goal/application.go` DoneHandler；`backend/multiagent/teamwork/README.md` 生命周期 | `application/assembly.TestPlanBindsActiveGoal`（当前 `team_plan` 记录无 `goal_id`） |
| D6 | 同一件事有两份派发实现：fork 的 plan/node 与 teamwork 的 jobs/worker | `backend/tool/fork/tool.go`（plan DAG）vs `backend/multiagent/teamwork/coordinator.go`（jobs） | `backend/engine/assemble.TestSingleDispatchExecutionPath`（统计 fork 是否进 Dispatcher，当前否） |
| D7 | 没有全局 Agent Profile 目录；预置角色无从安装/管理 | `plugins/` 仅 4 个；`store/role` 是会话级 `roles.json`；无 `agents/` | `test/tool_meta_declaration_test.go`（断言 `agent_list` 已注册，当前未注册） |
| D8 | vendored 技能没有逐技能 provenance 强制；许可证不可审计 | `plugins/curated.yaml` 只到插件级 `source`；无 `PROVENANCE.md` 门禁 | `backend/engine/plugin.TestEveryVendoredSkillHasProvenance`（当前无文件） |
| D9 | 批次 kill 依赖“整批共用一次 plan run”，跨进程后失效 | `backend/tool/fork/README.md`（一条 kill 取消整批） | `backend/tool/fork.TestBatchKillCancelsAllChildren`（跨进程子句柄不被取消） |
| D10 | 派发全程持计划锁；跨进程 spawn 300–700ms 会阻塞所有 `team_work`/`team_context` 读 | `backend/multiagent/teamwork/coordinator.go:157` `lockPlan()` 覆盖 worktree/jobs/spawn | `backend/multiagent/teamwork.TestDispatchDoesNotHoldPlanLockDuringSpawn`（慢 spawner 下并发 `Items` 超时） |
| D11 | 派发不记录 profile 快照/hash，事后无法回答“这条子代理用的是哪份提示词” | `boot/sessiondapp/sessiond_teammate.go` 只有 `SpecHash`；fork 无 | `backend/engine/assemble.TestDispatchRecordsProfileHash`（当前无字段） |
| D12 | “子代理不能再派子代理”有两套表现：工具面隐藏 vs 进程深度拒绝，错误面不统一 | `backend/engine/assemble/runtime_role_turn.go:661` 硬移除 `fork_subagents`；`boot/sessiondapp/sessiond.go` depth gate | `backend/tool/registry.TestNestedSubagentRejectionIsUniform`（两处错误码/文案不一致） |
| D13 | 前端把 `subagent`/`teammate` 当两个展示种类，重命名可能破坏 wire | `gui/frontend/dist/agent-conversation-view.js:17` | `gui/frontend/dist/agent-conversation-wire.test.mjs`（golden；**当前通过，迁移中必须持续通过**） |
| D14 | `goal_done` 在有在飞子代理时直接收口，留下孤儿 | `application/goal/application.go` DoneHandler 直接 `FinishDirect` | `application/assembly.TestGoalDoneRejectsInFlightDispatch`（当前直接成功） |

> D13 是**保护性红测**：它现在应该是绿的；任何让 wire 值变化的改动都必须让它变红。其余 D1–D12、D14 是当前应红的行为/结构门禁。

### 3.3 缺陷与用例对应关系

- 传输类：D1、D2、D9、D10、D11。
- 角色/profile 类：D3、D4、D7、D8。
- 聚合/生命周期类：D5、D14。
- 单一实现/一致性类：D6、D12。
- 兼容类：D13。

---

## 4. 里程碑与测试

> 里程碑只出现在本章。每个里程碑带验收门，不通过不进下一步。用户要求的顺序是“设计 → 接口装配与 tool → 填充 agent”，M1–M4 对应接口/工具，M5–M6 对应 agent，M7 收口。

### M0 — 设计门禁与基线（本文）

**交付**：本文 + 调研附录 + 红测清单；用户拍板 §0.1。

**验收门**：

- 每条缺陷都有红测名与归属；D13 golden 已存在或已登记。
- `docs/research/` 与 `docs/2026-11-23-teamwork-subagent-unification/` 链接可点开。
- 不改任何生产代码。

### M1 — 契约与端口（不动行为）

**交付**：

- `contract/dto/agentprofile.go`、`contract/dto/workstream.go`；
- `application/workstream/ports.go`（`Dispatcher`/`GoalPort`/`PlanPort`）；
- `backend/workunit.SubsessionSpawnRequest` 新字段；
- `RoleSpec.ProfileID`、成员 `ProfileID`、看板 `ProfileHash`（全部只增）。

**先红**：

- `TestWorkstreamDispatchRequestRoundTrip`（新 DTO JSON 往返）。
- `TestSubsessionSpawnRequestCarriesProfile`（新字段编译/序列化）。
- `TestAgentTeamWireBackwardCompatible`（旧 JSON 解码仍通过；golden 不变）。

**验收门**：

- `go build ./...` 绿；
- `go test ./contract/... ./application/workstream/... -count=1` 绿；
- `git diff` 中 wire JSON 字段只有新增，无改名/删除；
- D13 golden 仍绿。

### M2 — 单一派发执行面（跨进程）

**交付**：

- `internal/host/workstream_ports.go`：`Executor` 适配器（把 workstream 的派发转给 teamwork/`RunWorker`）；
- `backend/tool/fork` 改调注入的 `contract.DispatchPort`，保留 schema 与回执形状；
- `boot/sessiondapp/sessiond.go` 放行 subagent 的 `--plugin`；
- `subsession_spawn.go` 落 profile 快照；
- 批次取消组。

**先红**：

- D1 `TestForkSubagentUsesSubsessionSpawner`；
- D2 `TestSubsessionSubagentAcceptsPlugins`；
- D9 `TestBatchKillCancelsAllChildren`；
- D10 `TestDispatchDoesNotHoldPlanLockDuringSpawn`；
- D11 `TestDispatchRecordsProfileHash`；
- D6 `TestSingleDispatchExecutionPath`。

**验收门**：

- 同一批 4 条子代理：`tasklist` 能看到 4 个 sessiond 子进程；父 Shutdown 后全部消失。
- `SEELEX_SUBSESSION_PROCESS=0` 时回退同进程，且诊断读数出现 warning。
- `go test ./backend/... ./boot/... -count=1` 绿。

### M3 — Workstream 聚合（Goal + Teamwork）

**交付**：

- `application/workstream/{application.go,dispatch.go,lifecycle.go}`；
- `goal_done` 在飞门禁；
- `team_plan` 绑定 active Goal（无则 implicit）；
- `team_close`/`goal_done` 顺序规则；
- `application/assembly` 只留转发。

**先红**：

- D5 `TestPlanBindsActiveGoal`；
- D14 `TestGoalDoneRejectsInFlightDispatch`；
- `TestAdHocDispatchWithoutPlan`；
- `TestImplicitGoalIsAudited`。

**验收门**：

- 旧 `application/goal` 与 teamwork 用例全绿（行为不变的部分逐字保留）。
- 新用例证明：无 Plan 可派发；有 Plan 自动归属；在飞拒绝收口。

### M4 — Agent Profile 目录与工具

**交付**：

- `backend/engine/agentprofile`（loader/registry/store）；
- `agents/README.md` + `agents/general-purpose/agent.md`；
- `agent_list/get/create/update/delete` 工具 + `agent_manage` 权限组；
- 用户目录覆盖 builtin（project > user > builtin）。

**先红**：

- D7 `TestAgentListToolRegistered`；
- `TestBuiltinProfilesLoad`；
- `TestUserProfileOverridesBuiltin`；
- `TestAgentCreateRejectsDuplicate`；
- `TestAgentDeleteRejectsBuiltin`。

**验收门**：

- `go test ./backend/engine/agentprofile/... ./backend/tool/agentprofile/... -count=1` 绿；
- `test/tool_meta_declaration_test.go` 绿；
- 子代理工具面看不到 `agent_*`（I6/权限面）。

### M5 — 领域插件与开源技能入库

**交付**：

- `plugins/software-engineering`、`academic-writing`、`design-studio`、`video-studio`、`teaching`、`prompt-studio`；
- `scripts/vendor_skill.py`：pin commit、核对 license、复制正文、生成 `PROVENANCE.md`、写 `curated.yaml`；
- `PROVENANCE.md` 门禁与许可证 allowlist。

**先红**：

- D8 `TestEveryVendoredSkillHasProvenance`；
- `TestVendoredSkillLicenseAllowlist`；
- `TestDomainPluginLoads`（每个新 plugin 可被 `LoadPluginDir` 装载）；
- `TestNoHandwrittenSkillBody`（正文必须带 upstream 头）。

**验收门**：

- 每个技能正文都有 `PROVENANCE.md`，`redistributable` 明确；
- NC/source-available 条目 `redistributable: false`，不出现在 `make release` 清单；
- 上下文成本表：每个技能 `name+description` 字节数有记录。

### M6 — 预置角色目录与用户管理

**交付**：

- 6 个主干 profile：`general-purpose`、`backend-coding`、`frontend-taste-review-coding`、`test-case-building`、`teacher`、`de-ai-writing`；
- 后续批次：论文、设计/海报/Figma、视频、提示词优化；
- `$prompt-optimizer`（来自开源 `prompt-engineer`）；
- 用户自定义 profile 文档与工具闭环。

**先红**：

- `TestEveryBuiltinProfileResolves`（profile 的 plugins 都在册）；
- `TestProfileDispatchMatrix`（每个 profile 派发一次，断言 prompt/plugins/sandbox）；
- `TestPromptOptimizerSkillIsVendored`；
- D3 `TestSubagentSpecCarriesProfile`。

**验收门**：

- 每个 profile 至少一条端到端派发用例（fake provider，不真调 API）；
- 用户新建 profile → 派发 → 修改 prompt → 再次派发，两次 prompt hash 不同；
- 前端零 diff，`node --test gui/frontend/dist/*.test.mjs` 绿。

### M7 — 退场、兼容台账与 ratchet

**交付**：

- 删除 fork 的 plan/node 派发路径；
- `teammate` 兼容映射登记（旧面/新面/首调用方/删除里程碑/归零命令）；
- `KindTeammate` 只保留在持久化/ wire 解码；
- README/README 索引/`curated.yaml` 同步；
- 方法数与包规模 ratchet 更新。

**先红**：

- `TestRemovedForkPlanDispatchZeroRefs`（grep 门禁）；
- `TestTeammateLifecycleAliasHasDeletionMilestone`（文档/注释存在性）；
- `TestGodTypeRatchetUnchangedOrLower`。

**验收门**：

- `go build ./...`、`go build -tags "gui,desktop,production" ./...`、`go vet ./...` 绿；
- `go test ./... -count=1 -timeout=120s` 绿；
- 前端 node 测试绿；
- 删除清单完整（文件:行 → 新唯一位置）。

### 4.1 新增测试设置

| 类型 | 用例 | 说明 |
|---|---|---|
| 矩阵 | `TestProfileDispatchMatrix` | profile × transport × persistence 三维；每个组合断言 prompt/plugins/sandbox |
| 结构 | `TestSingleDispatchExecutionPath` | 用 fake spawner 统计调用；fork 与 teamwork 都必须进同一端口 |
| 结构 | `TestNoSecondProfileResolver` | 全仓只允许 `agentprofile.Resolve` 一处解析 profile |
| 边界 | `TestDispatchRejectsUnknownPlugin` | 未知名/重复/超限三类显式拒绝 |
| 边界 | `TestDispatchRejectsNestedSubagent` | 工具面隐藏 + 端口拒绝，两者错误码一致 |
| 边界 | `TestGoalDoneWithInFlight` | 默认拒绝；`force` 允许并写审计 |
| 兼容 | `TestTeammateWireGolden` | bound 子代理的 wire 仍是 `kind=teammate` |
| 性能 | `BenchmarkDispatchSpawnOverhead` | spawn 开销与批次并发 |
| 泄漏 | `TestBatchCancelReapsChildren` | kill 后无孤儿进程 |

### 4.2 旧测试翻新清单

| 文件 | 处理 | 理由 |
|---|---|---|
| `backend/tool/fork/receipt_context_test.go` | 改写 | 回执仍只含引用，但执行改走 Dispatcher；断言目标不变 |
| `backend/tool/fork/per_subagent_params_test.go` | 保留 + 扩展 | `max_loops` 语义不变；新增 `profile` 参数 |
| `backend/tool/fork/bind_subagent_task_test.go` | 保留 | task 绑定仍是幂等键 |
| `backend/tool/fork/*plan*_test.go`（若有） | 删除或改写 | plan DAG 不再是子代理派发的唯一编排 |
| `backend/multiagent/teamwork/dispatch_scene_test.go` | 扩展 | 新增 ad-hoc 场景；既有绑定场景保留 |
| `backend/multiagent/teamwork/items_*_test.go` | 保留 | 闸门/依赖语义不变 |
| `backend/workunit/contract_test.go` | 改写 | `Kind` 改为描述性；新增 `Persistence` |
| `backend/workunit/recovery_test.go` / `progress_test.go` | 保留 + 扩展 | 恢复说明仍按 Kind 前缀；新增 bound/ephemeral |
| `boot/sessiondapp/sessiond_teammate_test.go` | 扩展 | 新增 subagent + plugins + profile |
| `boot/sessiondapp/subsession_spawn_test.go` | 保留 + 扩展 | 进程语义不变；新增 profile 字段 |
| `boot/sessiondapp/sessiond_record_test.go` | 扩展 | 首事件新增 profile hash（只增） |
| `application/goal/*_test.go` | 保留 | Goal 状态机不变；新增门禁用例在 workstream |
| `application/assembly/integration/legacy_service_test.go` | 改写 | 兼容门面只转发；删除复制判据 |
| `test/tool_meta_declaration_test.go` | 扩展 | 新增 `agent_*` |
| `gui/frontend/dist/*.test.mjs` | **业务代码保留不动** | 前端 UI 零修改；只新增 wire golden 测试文件 |

---

## 5. 验证与保障

### 5.1 lint 与结构门禁

```text
gofmt -l .
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./... -count=1 -timeout=120s
go test ./test/ -count=1
node --test gui/frontend/dist/*.test.mjs
git diff --check
```

新增门禁：

- `TestSingleDispatchExecutionPath`：fork 与 teamwork 必须进同一 `Dispatcher`。
- `TestNoSecondProfileResolver`：profile 解析实现只允许在 `backend/engine/agentprofile`；应用层只经 `ProfilePort`。
- `TestTeammateWireGolden`：wire 值不变。
- `TestEveryVendoredSkillHasProvenance`：每个 `SKILL.md` 同级有 `PROVENANCE.md`。
- `TestRemovedForkPlanDispatchZeroRefs`：删除的符号零引用。

### 5.2 性能（热路径基准 + 目标值）

| 指标 | 基线 | 目标 | 测量 |
|---|---|---|---|
| spawn→注册 | 300–700ms（既有实测） | p95 ≤ 900ms | `BenchmarkDispatchSpawnOverhead` |
| 4 条并发派发 | 未测 | wall ≤ max(单条) + 250ms | `BenchmarkBatchDispatch4` |
| profile 解析（warm） | 未测 | ≤ 1ms | `BenchmarkProfileResolve` |
| 计划锁持有 | 覆盖 spawn（D10） | ≤ 5ms | `TestDispatchDoesNotHoldPlanLockDuringSpawn` |
| 主回合 TTFT | 1.2s（provider 主导） | 不回归 | 既有 new-session 基准 |

说明：跨进程会让**临时派发**的首次产出变慢；这是产品语义变更的代价，必须写进 release notes，不得用“同进程更快”反推实现。

### 5.3 锁竞争（结构断言 + 并发一致性）

- 计划锁：`Dispatch` 只在“预留/校验/记账”段持锁，worktree 绑定、jobs 派发、spawn 全部在锁外；用慢 spawner 用例钉住。
- 批次账：`batchRegistry` 用独立互斥，不与计划锁嵌套；`CancelGroup` 先快照句柄再逐个取消，避免持锁回调。
- Profile 缓存：RWMutex；解析结果不可变；reload 用替换而非原地改。
- Workstream 缓存：按 Session 分片；`EnsureOpen` 不持 Goal 锁做派发。
- 并发一致性：`TestConcurrentDispatchAndGoalDone`（派发与收口并发）、`TestConcurrentBatchCancelAndSettle`。

### 5.4 数据竞争（`-race` 范围 + 竞态面）

```text
go test -race ./backend/... ./application/workstream/... ./boot/sessiondapp/... -count=1
```

竞态面：

- 批次取消 vs 子进程终态回写；
- profile reload vs 正在派发（必须用快照，不读共享指针）；
- goal 在飞集合 vs `goal_done`；
- 看板投影 vs 派发记账。

### 5.5 上游接入口（证明新能力被链路真正消费）

| 消费者 | 用例 | 证明什么 |
|---|---|---|
| 主代理 `fork_subagents` | `TestMainAgentForkDispatchUsesProfile` | 临时派发真的走 profile + 跨进程 |
| leader `team_item` | `TestLeaderItemDispatchUsesSameDispatcher` | 里程碑派发与临时派发同一条执行路径 |
| Dots master | `TestDotMasterWorkerUsesUnifiedDispatch` | dots worker 不被绕开 |
| GUI 投影 | `TestBoundSubagentStillProjectsAsTeammate` | 前端零改动仍能显示 |
| 定时任务 | `TestScheduledSessionCanUseProfile` | 主动任务也能固定角色 |

### 5.6 反孤立门禁

- 每个新 DTO 字段至少有一个生产消费者（`agentprofile` 字段 → `materialize`；`ProfileHash` → 首事件/看板）。
- 每个新工具在 `backend/limit/policy` 有组，`test/tool_meta_declaration_test.go` 有断言。
- 每个新 plugin 在 `curated.yaml` 有 entry，`TestCuratedCatalogCoversEveryDomainPlugin` 绿。
- 被删符号零引用：`TestRemovedForkPlanDispatchZeroRefs`。
- `teammate` 兼容别名有删除里程碑与归零命令。

---

## 6. 红测复跑

| # | 红测 | 期望（修后） | 未转绿时归属 |
|---|---|---|---|
| D1 | `backend/engine/assemble.TestForkSubagentUsesSubsessionSpawner` | fake spawner 被调用 N 次 | M2 派发适配器 |
| D2 | `boot/sessiondapp.TestSubsessionSubagentAcceptsPlugins` | `--kind=subagent --plugin=x` 通过 | M2 sessiond 校验 |
| D3 | `backend/tool/fork.TestSubagentSpecCarriesProfile` | 子会话 prompt 含 profile 文本 | M6 profile 解析 |
| D4 | `backend/multiagent/teamwork.TestDispatchProfileWithoutPlan` | 无 plan 返回 handle | M2/M3 ad-hoc |
| D5 | `application/assembly.TestPlanBindsActiveGoal` | plan 头含 `goal_id` | M3 Workstream |
| D6 | `backend/engine/assemble.TestSingleDispatchExecutionPath` | fork/team 都进同一端口 | M2 |
| D7 | `test/tool_meta_declaration_test.go`（`agent_list`） | 工具已注册 | M4 |
| D8 | `backend/engine/plugin.TestEveryVendoredSkillHasProvenance` | 无缺失 | M5 |
| D9 | `backend/tool/fork.TestBatchKillCancelsAllChildren` | 全部子句柄取消、无孤儿 | M2 |
| D10 | `backend/multiagent/teamwork.TestDispatchDoesNotHoldPlanLockDuringSpawn` | 并发 `Items` 不超时 | M2 |
| D11 | `backend/engine/assemble.TestDispatchRecordsProfileHash` | 首事件/记录有 hash | M2 |
| D12 | `backend/tool/registry.TestNestedSubagentRejectionIsUniform` | 两处同一错误码 | M2/M7 |
| D13 | `gui/frontend/dist/agent-conversation-wire.test.mjs` | 持续绿（保护性） | 任何改 wire 的人 |
| D14 | `application/assembly.TestGoalDoneRejectsInFlightDispatch` | 默认拒绝，`force` 允许 | M3 |

**复跑命令**

```text
go test ./backend/engine/assemble -run 'ForkSubagent|SingleDispatch|ProfileHash' -count=1 -v
go test ./boot/sessiondapp -run 'SubsessionSubagent|SubsessionSpawn' -count=1 -v
go test ./backend/tool/fork -run 'Profile|BatchKill' -count=1 -v
go test ./backend/multiagent/teamwork -run 'DispatchProfile|PlanLock' -count=1 -v
go test ./application/assembly -run 'PlanBindsGoal|GoalDoneInFlight' -count=1 -v
go test ./backend/engine/plugin -run 'Provenance|Vendored' -count=1 -v
go test ./test -run 'ToolMeta|Curated' -count=1 -v
node --test gui/frontend/dist/*.test.mjs
```

**判定标准**：行为变正确，不是断言被放宽。任何为了转绿而修改红测期望值的提交，一律退回。

---

## 附：兼容台账（本设计新增）

| 旧面 | 新面 | 首调用方 | 删除里程碑 | 归零命令 |
|---|---|---|---|---|
| `KindTeammate` 作为执行类型 | `Subagent{Persistence: bound}` | `boot/sessiondapp` spawn | 前端/持久化迁移到 `subagent+bound` 后 | `git grep -n "KindTeammate"` 仅剩解码/映射 |
| `--kind=teammate` | `--kind=subagent --persistence=bound` | `subsession_spawn.go` | 同上 | `git grep -n "kind=teammate"` 仅剩兼容分支 |
| wire `kind: "teammate"` | wire `kind: "subagent" + bound:true` | `gui/frontend/dist/agent-conversation-view.js` | 前端单独改版后 | `node --test` golden 更新并删除映射 |
| `fork_subagents` 旧 spec（无 profile） | 同 schema + `profile` 可选 | 主代理 | 永不移除（默认 `general-purpose`） | 不适用 |
| `team_dispatch(role, goal)` | `DispatchProfile`（role 视为 profile 名） | leader | 工具名保留 | 不适用 |

---

## 附：一句话给实施者

**先让“一条子代理”真的跨进程、真的带 profile、真的只有一条执行路径；再把 goal 和 plan 收进一个 Workstream；最后才灌角色和技能。顺序反了，就会在旧双实现上再长一层适配器。**
