# teammate → subagent 重构：Goal 吸收 Teamwork + Subagent 统一 + Agent Profile 目录（详细设计）

创建：2026-11-23 · 状态：**实施中（M1–M4、M6–M7 与生产接线已落地；M5 领域插件框架与 Provenance 门禁已就位，待按 `scripts/vendor_skill.py` 引入外部开源 SKILL 正文；M8 旧 alias 保留一版过渡窗口）**
主题：`teammate2subagent-refactor`。本文取代 [`docs/2026-11-23-teamwork-subagent-unification/plan.md`](../2026-11-23-teamwork-subagent-unification/plan.md) 的模型部分；旧稿保留为“第一版设计门禁记录”，其缺陷编号与红测名仍有效，本文在其上按新裁决重排。

- 外部调研：[`docs/research/2026-11-23-subagent-role-catalog-survey.md`](../research/2026-11-23-subagent-role-catalog-survey.md)
- 前端宪法：[`docs/gui/FRONTEND-CONSTITUTION.md`](../gui/FRONTEND-CONSTITUTION.md)
- 团队基线：[`docs/arch/teamwork-leader-worker-architecture.md`](../arch/teamwork-leader-worker-architecture.md)
- 子进程基线：[`boot/README.md`](../../boot/README.md) §子进程委派

---

## 0. 一句话口径

**Goal 是长任务的唯一聚合根；Teamwork 不再是并列领域，而是 Goal 下的“计划 + 派发”能力；执行单元只有 Subagent（跨进程）；Subagent 的角色由 Agent Profile 在派发时装配；`teammate` 这个词从代码、wire、工具和文档中退役，留给未来的 workeragent。**

四条由它推导的硬决定：

1. **Goal 吃掉 Teamwork**：删除 `$teamwork` skill；`goal_plan` / `goal_work` / `goal_item` / `goal_milestone` / `goal_close` 成为 Goal 的计划能力；`subagent_dispatch` / `subagent_message` / `subagent_context` / `subagent_accept` / `subagent_fail` / `subagent_recover` 成为 Goal 下的执行能力。顺序事实仍只有 `milestones[].depends_on` + `work_items[].depends_on`。
2. **Subagent 是唯一执行单元**：`teammate` 不再是第二种执行体。原来的“绑定 WorkItem、现场/会话托管”只是 `Subagent{Persistence: bound}`；临时派发是 `Subagent{Persistence: ephemeral}`。
3. **跨进程是强制路径**：hub 管主代理 sessiond；主代理 sessiond 派生 subagent sessiond；subagent 不能再派生。树只有两层，深度闸是唯一判据。没有产品级“回退同进程”开关。
4. **派发时装配**：`plugins`/`skills`/`tools_policy`/`model_policy`/预算全部来自 Agent Profile 的不可变快照；用户输入（`goal` 字段）仍由主代理写。领域插件不全局激活，只在派发时装配。

### 0.1 用户裁决记录（2026-11-23）

| # | 裁决 | 本设计落点 |
|---|---|---|
| 1 | Goal 一旦使用大概率使用 Teamwork；Teamwork 作为 Goal 的支撑；前端支持设里程碑、里程碑下派多个子代理、管子代理依赖；**直接干掉 teamwork skill** | §1.2 聚合模型；§3 D15；§4 M3 |
| 2 | teammate 就是后续的 subagent；改名防止未来 teammate（workeragent）混淆 | §1.3 命名；§4 M1；附录 A 改名映射 |
| 3 | 派发时装配 | §1.4；§3 D3；§4 M2 |
| 4 | 预置角色覆盖产品/软工/硬件/teacher/视频/论文等全部领域；主代理系统提示词必须有；dots 随便；plugin/权限/tool/skill 由本设计负责 | §1.5 角色目录；§4 M4–M7 |
| 5 | 跨进程默认且必须；hub→main sessiond→subagent sessiond 是图遍历；测试也开多进程，CI 不允许另说 | §1.6 拓扑；§3 D18；§4 M2 |
| 6 | 技能作为产品一部分打包进发行包（像 ZCode 的子代理管理） | §1.7 发行；§4 M5 |

### 0.2 实施门禁（顺序不可颠倒）

1. 先完成本设计的 §3 缺陷表与红测清单；每条缺陷必须有会失败的用例。
2. 再做契约/端口/工具改名（M1–M3），**不填任何角色**。
3. 再做 Profile 目录与领域插件（M4–M5），最后填全部领域角色（M7）。
4. 前端改色/去边框/圆角/白字态在 M6 单独成批，先改测试期望再改 CSS。
5. 任何一步 `go build ./...` 必须绿；删除顺序只能是“新路径接线 → 用例绿 → 删旧路径”。

### 0.3 本设计的风险与未决点

| # | 风险/未决 | 处理 |
|---|---|---|
| R1 | `team_*` 工具改名会打断现有模型提示词与历史回放 | 保留 `team_*` 为 deprecated alias 一个版本；`$goal` skill 只教新名 |
| R2 | wire `kind: teammate` 改写影响持久化与前端 | 旧值解码为 `subagent+bound`；前端同版本切换；不做双发 |
| R3 | 删除 `$teamwork` 后，历史会话仍引用它 | skill 删除后加载器忽略未知 skill；回放正文不报错；README 记录 |
| R4 | 跨进程强制后，CI 无进程权限 | 测试用真实子进程；CI 单独 job；不允许产品回退 |
| R5 | 全领域 20+ profile 的上下文成本 | 每 profile 只装配 1–3 个 plugin；技能目录按需；M5 记录字节预算 |
| R6 | 白色状态文案在浅色 running 上对比度不足 | 用不透明 `--wi-fill-*` 加深色阶；node 测试现算 ≥4.5:1 |

---

## 1. 灵感 + 模型

### 1.1 外部灵感

| 来源 | 抄哪一条 | 不抄哪一条 |
|---|---|---|
| Claude Code / ZCode subagent | 主代理派发、独立上下文、句柄取回 | 不抄“只在父进程内跑” |
| ZCode 子代理管理 | 预置角色目录 + 用户自建 + 固定插件搭配 | 不抄其具体 UI |
| [VoltAgent/awesome-claude-code-subagents](https://github.com/VoltAgent/awesome-claude-code-subagents) | 按领域分角色（产品/后端/前端/测试/研究/教育） | 不整包依赖 150+ |
| [anthropics/skills](https://github.com/anthropics/skills) | `SKILL.md` 可移植技能 | 不把技能正文改成私有格式 |
| Kubernetes Job/Pod | “执行单元 + 持久化策略”分离 | 不引入调度器复杂度 |
| 操作系统进程树 | hub → main → sub 两层派生，深度闸 | 不做任意网状 A2A |

### 1.2 目标领域模型

```mermaid
flowchart TB
    subgraph GOAL["Goal 聚合（长任务唯一根）"]
        G["Goal<br/>正文 / 完成条件 / 状态栈"]
        P["Plan（可选）<br/>milestones + work_items"]
        D["Dispatches<br/>Subagent 快照 + 终态"]
        G --> P
        G --> D
    end

    subgraph EXEC["执行单元"]
        S1["Subagent<br/>ephemeral（临时）"]
        S2["Subagent<br/>bound（WorkItem）"]
        PR["Agent Profile<br/>prompt + plugins + skills + sandbox + 预算"]
        S1 --> PR
        S2 --> PR
    end

    P --> S2
    G --> S1
```

**聚合与不变式**

| # | 不变式 | 违反时 |
|---|---|---|
| I1 | 一个 Session 至多一个 active Goal；Plan 只能挂在一个 Goal 下 | 第二个 Goal 进栈（现有语义）；Plan 无 Goal 显式拒绝 |
| I2 | Plan 的顺序事实只有 `milestones[].depends_on` + `work_items[].depends_on` | 任何“按调用姿势排序”的实现退回 |
| I3 | Goal 模式且存在 Plan 时，派发必须绑定 WorkItem；未绑定派发默认拒绝，只有 `allow_unplanned=true` 才放行并写审计。Goal 模式但无 Plan、或无 Goal 时，允许临时派发 | 未声明 item 的派发在“Goal+Plan”下默认拒绝 |
| I4 | 无 Goal 时允许临时派发；临时派发不创建 Goal | 临时派发不得偷偷 `goal_begin` |
| I5 | 每次派发解析出不可变 Profile 快照（id + prompt hash + plugins/skills） | 未知名/重复/超限显式拒绝 |
| I6 | Subagent 不得再派 Subagent；深度闸按进程祖先层数判定 | 工具面对子代理隐藏 + spawn 端口显式拒绝 |
| I7 | `goal_done` 要求该 Goal 下所有派发终态；`force=true` 才允许强制收口并写审计 | 有在飞则默认拒绝 |
| I8 | `goal_close` 只关计划与执行绑定，不关 Goal；`goal_done` 才关 Goal | 顺序反了显式报错 |

**生命周期**

```mermaid
stateDiagram-v2
    [*] --> Idle
    Idle --> GoalOpen: goal_begin
    GoalOpen --> Planned: goal_plan
    GoalOpen --> Working: subagent_dispatch（无 Plan 的临时派发）
    Planned --> Working: subagent_dispatch(item=…)
    Working --> Working: subagent_accept / fail / recover
    Working --> Planned: goal_work（下一个里程碑）
    Planned --> Closing: goal_close
    Working --> Closing: goal_close
    GoalOpen --> Done: goal_done（无 plan）
    Closing --> Done: goal_done
    Done --> [*]
```

### 1.3 命名与改名（teammate → subagent）

**产品词表**（唯一口径）：

| 旧词 | 新词 | 备注 |
|---|---|---|
| teammate（团队成员） | **Subagent** | 所有代码、wire、工具、文档、UI |
| lead / leader | **Main Agent** | 主代理；不再叫 leader 以外的角色 |
| worker（团队作业执行体） | **Subagent（bound）** | 绑定 WorkItem 的执行体 |
| — | **Worker Agent**（保留词） | 未来的 dots workeragent；本设计不引入 |
| teamwork | **Goal Plan** | 计划能力，不再是独立领域名；`backend/multiagent/teamwork` 与 `store/teamwork` 暂留为实现名，重命名列入 M8 可选 ratchet |

**数据面口径**：Plan 的 `members[].role` 仍是 WorkItem 的归属键（“谁负责这件事”），但**成员类型只有 Subagent**；看板、作业表、会话表不再有 `teammate` 列或 `KindTeammate` 分支。`role` 是名字，`Persistence` 是策略，二者不构成第二种执行体。

**保留 `teammate` 的位置（仅兼容解码）**：

- 旧持久化 JSON 的 `"kind": "teammate"` → 解码为 `Subagent{Persistence: bound}`。
- 旧前端 wire（同版本切换前）→ 前端同版本升级，不做双发。
- 旧 CLI `--kind=teammate` → 接受一个版本，内部归一为 `--kind=subagent --persistence=bound`；启动日志告警。

**禁止**：新代码、新 DTO、新工具描述、新文档出现 `teammate` 作为执行体名称；`grep` 门禁只允许它出现在解码/兼容函数与迁移表里。

### 1.4 Agent Profile（派发时装配）

```text
AgentProfile
├── id / name / domain / description
├── kind: main | subagent          # main 不可被 dispatch
├── system_prompt（岗位说明书；body）
├── plugins[]                      # 能力包；1..N，受 limits.plugins.per_subagent
├── skills[]                       # 可选白名单；空 = 插件全部技能
├── tools_policy                   # readonly | readwrite | full（沙箱档）
├── model_policy
├── max_turns / max_loops
├── workspace_mode: ephemeral | bound | inherit
├── origin: builtin | user | imported
└── version / prompt_hash
```

**装配顺序（唯一渲染路径）**

1. 宿主 base charter（`kernel/prompt/assets/subagent/charter.md`）
2. Profile 的 `system_prompt`
3. 插件技能目录（`name + description`）
4. 本轮 `goal` 正文（**不进 system prompt**，作为用户输入）

主代理的 system prompt 走 `kernel/prompt/assets/system/identity.md` + `instructions.md`，外加 `agents/main-agent/agent.md` 的可选 overlay；`main-agent` profile 不可派发，只用于目录展示与 dots master 复用。

### 1.5 角色目录（全领域）

> 目录是**产品预置**；每个 profile 固定 `prompt + plugins + skills + sandbox + 预算`。技能正文一律来自开源 vendored；profile 的岗位说明书由 Seelex 维护。

| 领域 | Profile ID | 主要能力 | 默认插件 | 沙箱 | 备注 |
|---|---|---|---|---|---|
| 基线 | `general-purpose` | 通用调研/改代码/写文档 | `default` | readwrite | 无领域纪律 |
| 主代理 | `main-agent` | 主循环/委派/收口 | `default` | inherit | 不可派发 |
| 产品 | `product-manager` | PRD、用户故事、验收标准、优先级 | `product` | readwrite | 不写代码 |
| 产品 | `ux-researcher` | 访谈提纲、可用性、信息架构 | `product` | readonly | 可选 |
| 软工 | `backend-coding` | Go/Python/API/DB/并发 | `software-engineering` | readwrite | 契约先行 |
| 软工 | `frontend-taste-review-coding` | 前端实现 + 设计纪律 + 可访问性 | `software-engineering` + `design-studio` | readwrite | 与 `impeccable` 判重 |
| 软工 | `test-case-building` | 测试计划、覆盖矩阵、用例、自动化 | `software-engineering` | readwrite | 先矩阵后代码 |
| 软工 | `code-reviewer` | 只读审查、风险清单 | `software-engineering` | readonly | 可选 |
| 硬件 | `hardware-cad` | 电路/PCB/CAD/FreeCAD 批处理 | `hardware` | readwrite | 需本机 FreeCAD |
| 硬件 | `firmware-embedded` | 固件/嵌入式/串口 | `hardware` | readwrite | 可选拆分 |
| 教学 | `teacher` | 诊断水平、苏格拉底式、练习设计 | `teaching` | readonly | 不替学生写答案 |
| 论文 | `paper-writing` | 结构、论证、引用、LaTeX | `academic-writing` | readwrite | 与 de-AI 分开 |
| 论文 | `paper-review` | 多视角评审、反谄媚、完整性 | `academic-writing` | readonly | NC 资产不进发行 |
| 论文 | `pdf-review` | PDF 读取/批注/OCR | `academic-writing` | readonly | 与 onlyoffice 判重 |
| 论文 | `word-review` | DOCX 读取/批注/修订 | `academic-writing` | readonly | 与 onlyoffice 判重 |
| 论文 | `literature-verification` | 检索、引用核实、claim trace | `academic-writing` | readonly | 必须外部检索 |
| 论文 | `de-ai-writing` | 去 AI 味、改写、保事实 | `academic-writing` | readwrite | 中文优先 Humanizer-zh |
| 设计 | `poster-design` | 海报、版式、主题、PDF/PNG | `design-studio` | readwrite | canvas-design/theme-factory |
| 设计 | `art-direction` | 风格、taste、品牌一致性 | `design-studio` | readonly | frontend-design |
| 设计 | `figma-operator` | Figma MCP、Code Connect、设计→代码 | `design-studio` | readwrite | 需要 Figma MCP |
| 视频 | `video-production` | 转写→EDL→渲染→自评 | `video-studio` | readwrite | FFmpeg/Remotion |
| 视频 | `video-editing` | 剪辑、字幕、去口癖 | `video-studio` | readwrite | ClipSkills |
| 元能力 | `prompt-optimizer` | 改写系统提示词 | `prompt-studio` | readonly | 开源 prompt-engineer |

**1.5.1 执行参数初值**（M7 按实测校准；`max_turns` 是角色回合上限，`max_loops` 是 ReAct 循环上限）

| Profile | tools_policy | max_turns | max_loops | workspace_mode |
|---|---|---|---|---|
| `main-agent` | inherit | 宿主默认 | 宿主默认 | inherit |
| `general-purpose` | readwrite | 16 | 64 | ephemeral |
| `product-manager` | readwrite | 12 | 48 | ephemeral |
| `ux-researcher` | readonly | 10 | 32 | ephemeral |
| `backend-coding` | readwrite | 20 | 96 | bound |
| `frontend-taste-review-coding` | readwrite | 20 | 96 | bound |
| `test-case-building` | readwrite | 16 | 64 | bound |
| `code-reviewer` | readonly | 10 | 32 | ephemeral |
| `hardware-cad` | readwrite | 16 | 64 | bound |
| `firmware-embedded` | readwrite | 16 | 64 | bound |
| `teacher` | readonly | 12 | 48 | ephemeral |
| `paper-writing` | readwrite | 20 | 96 | bound |
| `paper-review` | readonly | 12 | 48 | ephemeral |
| `pdf-review` | readonly | 10 | 32 | ephemeral |
| `word-review` | readonly | 10 | 32 | ephemeral |
| `literature-verification` | readonly | 12 | 48 | ephemeral |
| `de-ai-writing` | readwrite | 12 | 48 | ephemeral |
| `poster-design` | readwrite | 16 | 64 | ephemeral |
| `art-direction` | readonly | 10 | 32 | ephemeral |
| `figma-operator` | readwrite | 16 | 64 | bound |
| `video-production` | readwrite | 24 | 120 | bound |
| `video-editing` | readwrite | 24 | 120 | bound |
| `prompt-optimizer` | readonly | 8 | 24 | ephemeral |

> 这些是**初值，不是承诺**：M7 用 `TestProfileDispatchMatrix` 跑一遍，按真实耗时/失败率调整。任何 profile 的 `max_loops` 不得超过进程级 `limits.input_loop_limit`；工具入口拒绝，不留给执行面。

**插件与技能原则**

- 一个领域一个 plugin；profile 只选 1–3 个 plugin。
- 技能正文 = vendored 上游 `SKILL.md`；profile 的 `system_prompt` = Seelex 岗位说明书。
- 技能作为发行包一部分，运行时**不下载**；`PROVENANCE.md` 记录 upstream/commit/license/sha256/redistributable。
- NC / source-available 默认 `redistributable: false`，不进入 `make release`。
- `$goal` 吸收 `$teamwork` 时**不整份复制**：只保留一份编排流程、铁律与工具名；详细参数说明留在 tool description；长表格/模板放 `references/`，避免每轮上下文翻倍。`TestGoalSkillContextBudget` 记录 `name + description + body` 的字节数。

### 1.6 跨进程拓扑（强制）

```mermaid
flowchart TB
    HUB["hub<br/>（常驻控制面）"]
    MAIN["主代理 sessiond<br/>role=session"]
    SUB1["Subagent sessiond<br/>role=subsession, depth=1"]
    SUB2["Subagent sessiond<br/>role=subsession, depth=1"]
    HUB --> MAIN
    MAIN --> SUB1
    MAIN --> SUB2
    SUB1 -. 禁止再派生 .-> X["✕ depth>=1 拒绝"]
```

- **hub → main**：既有 residency 口径不变。
- **main → sub**：每个派发一个 `sessiond --role=subsession --kind=subagent --persistence=…`；父进程用 `SubsessionSpawner` 起进程、等收尸、读回结果。
- **sub → sub**：`SEELEX_SUBSESSION_DEPTH >= 1` 拒绝；工具面同时隐藏 `subagent_dispatch`/`fork_subagents`。
- **强制**：`SubsessionSpawner` 未装配 = `ErrSubsessionSpawnerUnavailable`，派发失败；**没有**回退同进程的产品路径。`SEELEX_SUBSESSION_PROCESS` 开关退役（只保留测试构造）。
- **测试**：默认跑真实子进程；CI 无进程权限时，用独立 job 或 `testing.Short()` 跳过并显式标记，不得用同进程替代。

### 1.7 发行与技能打包

- `plugins/`、`agents/` 随 `make release` / `make rebuild-gui` 整目录复制（沿用现有 Makefile 机制）。
- `PROVENANCE.md` 与 `redistributable` 是发行门；`make release` 前跑 `scripts/check_skill_provenance.py`。
- 技能正文、profile 提示词与二进制同版本；不依赖运行时下载。

### 1.8 需要达到的效果（可验收）

1. 主代理派发 Subagent 时，**真的起一个 `sessiond --role=subsession` 进程**；4 条并发 = 4 个 pid；父关停后无孤儿。
2. 同一个 Subagent 可以携带 Profile：系统提示词、插件/技能、沙箱档、模型档、预算全部来自 Profile；`goal` 字段仍由主代理写。
3. `subagent_dispatch` 同时支持单条与批量；4 条并发 `subagent_dispatch` 返回 4 个句柄；一次 kill 取消整批。
4. Goal + Plan 模式下，未绑定 WorkItem 的派发默认拒绝；无 Goal 或 Goal 无 Plan 时允许临时派发。
5. `goal_plan` 的 Plan 头带 `goal_id`；`goal_done` 有在飞门禁；`goal_close` 只关计划不关目标。
6. `$teamwork` skill 被删除；`$goal` 是唯一编排说明；新工具名与旧 alias 一一对应。
7. 预置 20 个领域 Profile（含主代理），用户可自建；`$prompt-optimizer` 能改写 Profile 的系统提示词。
8. 前端：甘特无边框、WorkItem 圆角 + 不透明纯色 + 白色状态文案；旧测试改写后全绿。
9. 技能随发行包包进 dist；每个 `SKILL.md` 有 `PROVENANCE.md`；许可证可审计。
10. `teammate` 只出现在旧值解码与迁移表；新代码、新 wire、新 UI 都只出现 `subagent`。

### 1.9 伪代码（关键分支）

**派发（唯一入口）**

```text
func Dispatch(ctx, req):
    goal := goalStore.Active(ctx, req.SessionID)          # 可能为 nil
    plan := planStore.ByGoal(ctx, goal.ID) if goal != nil else nil

    # I3：Goal+Plan 下必须绑定 WorkItem
    if goal != nil && plan != nil:
        if req.ItemID == "" && !req.AllowUnplanned:
            reject("goal mode with plan requires item (or allow_unplanned=true)")
        item := plan.Item(req.ItemID)
        gate(item)                                         # 里程碑屏障 + 依赖 DAG

    profile := profiles.Resolve(req.ProfileID)             # user > project > builtin
    if profile == nil: reject("profile not found")
    member := profile.Materialize(req.Overrides)           # 不可变快照
    validate(member.plugins, defined, cap, duplicates)     # 未知名/重复/超限拒绝

    if nested(ctx): reject("subagent cannot dispatch subagent")   # I6
    handle := spawner.Spawn(SubsessionSpawnRequest{
        ParentSessionID: req.SessionID,
        SubSessionID:    deriveSubSessionID(req),
        Kind:            subagent,
        Persistence:     req.Persistence,                  # ephemeral | bound
        ProfileID:       profile.ID,
        ProfileHash:     hash(member),
        GoalID:          goalID(goal),
        PlanID:          planID(plan),
        ItemID:          req.ItemID,
        BatchID:         req.BatchID,
        RoleName:        member.RoleName,
        Member:          member,
        Worktree:        worktreeFor(req),
        Task:            req.Goal,
    })
    recordDispatch(handle, profile)                        # 审计 + 看板
    return handle
```

**Goal 生命周期**

```text
goal_begin  -> goalStore.Begin(sessionID, ...)
goal_plan   -> require goal active; plan.GoalID = goal.ID; planStore.Set(plan)
goal_work   -> require goal active + plan; planStore.Work(milestone, items)
goal_close  -> settle plan + release bindings; goal stays Open
goal_done   -> if inflight(goal) && !force: reject
               if planOpen(goal): goal_close first (or force)
               goalStore.Finish(goal)
```

**改名归一（后端）**

```text
func NormalizeKind(raw string, persistence Persistence) (Kind, Persistence):
    if raw == "teammate": return KindSubagent, PersistBound
    return Kind(raw), persistence
```

**改名归一（前端）**

```text
func normalizeAgentKind(kind, bound):
    if kind == "teammate": return {kind: "subagent", bound: true}
    return {kind: kind, bound: bool(bound)}
```

### 1.10 采用的设计模式

| 模式 | 落点 | 解决什么问题 |
|---|---|---|
| Aggregates / Composite | Goal = Goal + Plan + Dispatches | 一个长任务根，Plan 不再并列 |
| Ports & Adapters | `application/goalwork` 定义 `Executor`/`ProfilePort`/`PlanPort`；`internal/host` 实现 | 应用层不依赖 backend；传输/目录可替换 |
| Strategy | `Persistence`（ephemeral/bound）+ `Transport`（仅真实子进程） | 去掉 `KindTeammate` 分支 |
| Registry | `backend/engine/agentprofile` | 预置 + 用户覆盖 + 版本 |
| Unit of Work | `application/goalwork` | Goal/Plan/Dispatch 跨聚合事务顺序唯一 |
| Facade + 兼容解码 | `NormalizeKind` / `normalizeAgentKind` / 工具 alias | 改名不破坏旧持久化与旧事件 |
| Template Method | Profile 渲染顺序（charter → profile prompt → skill catalog） | 一种系统提示词拼装路径 |

**明确不采用**：把 `kernel/goal` 搬进 `teamwork`（上帝包）；把 Profile 做成第二种插件（重复能力装配判据）；把 `teammate` 保留为第二种执行类型（双实现）。

### 1.11 需要改动的文件（分层清单）

**契约层 `contract/`**

- 新增 `contract/dto/subagent.go`、`contract/dto/goalwork.go`、`contract/dto/agentprofile.go`。
- 修改 `contract/dto/agentteam.go`：`RoleSpec` 增加 `ProfileID`；`teammate` 词表退役。
- 修改 `contract/dto/teamwork_plan.go`：Plan 头 `goal_id`；成员 `ProfileID`。
- 修改 `contract/dto/teamwork_board.go`：看板成员/工作项 `ProfileID`/`ProfileHash`。
- 新增 `contract/DispatchPort`（零依赖；backend 工具外壳唯一入口）。
- 修改 `contract/protocol/` 的 `ConversationKind` 与事件名（旧值只在解码）。

**应用层 `application/`**

- 新增 `application/goalwork/{application.go,ports.go,dispatch.go,lifecycle.go,README.md}`。
- 修改 `application/goal/application.go`：不新增门禁；`goal_done` 入口经 goalwork。
- 修改 `application/assembly/`：只做兼容门面转发。

**组合根适配 `internal/host/`**

- 新增 `internal/host/goalwork_ports.go`：`Executor`/`ProfilePort`/`PlanPort`/`GoalPort`。

**后端 `backend/`**

- 新增 `backend/engine/agentprofile/{loader.go,profile.go,registry.go,store.go,README.md}`。
- 修改 `backend/engine/assemble/{runtime.go,runtime_subagent.go,runtime_subsession_spawner.go}`：注入 `DispatchPort`；强制 spawner。
- 修改 `backend/tool/fork/{types.go,tool.go}`，新增 `batch.go`：批次调度走 `DispatchPort`；保留 schema alias。
- 修改 `backend/multiagent/teamwork/{coordinator.go,items.go,tool_shapes.go,tool_requests.go}`：`goal_id`、`DispatchProfile`、锁范围、工具新名。
- 修改 `backend/workunit/{ports.go,contract.go}`：`Kind`/`Persistence`、spawn 请求字段。
- 新增 `backend/tool/agentprofile/`：`agent_*` 工具。
- 修改 `backend/tool/registry/policy.go`、`backend/limit/policy/{decls.go,policy.go}`：新工具名/组/可见性。

**装配/启动 `boot/`**

- 修改 `boot/sessiondapp/sessiond.go`：放行 subagent 的 `--plugin`；`--persistence`。
- 修改 `boot/sessiondapp/subsession_spawn.go`：profile/goal/plan/item/batch。
- 修改 `boot/sessiondapp/sessiond_teammate.go` → `sessiond_subagent.go`：profile prompt 组合。
- 新增 `boot/sessiondapp/sessiond_agent_tools.go`。
- 修改 `boot/sessiondapp/sessiond_teamwork_assembly.go`：goal 绑定。

**存储 `store/`**

- `store/role` → `store/subagent`（M8 迁移；先双读 `roles.json`）。
- `store/teamwork`：Plan 头 `goal_id`；仍为 Goal 计划能力的实现。
- `store/workspace`：binding 字段 `teammate` → `subagent`（迁移）。

**前端 `gui/frontend/dist/`**

- `protocol.js`：`normalizeAgentKind` / 事件名归一。
- `agent-conversation-view.js`、`app.js`、`team-board-view.js`、`subagent-panel.js`、`role-session-view.js`、`dot-view.js`：kind/文案。
- `team-board-view.js`：M6 样式（见 [`frontend-spec.md`](frontend-spec.md)）。
- 对应 `*.test.mjs`。

**数据/发行**

- 新增 `agents/README.md`、`agents/main-agent/agent.md`、`agents/general-purpose/agent.md`、各领域 `agents/<id>/agent.md`。
- 新增 `plugins/product`、`software-engineering`、`design-studio`、`academic-writing`、`video-studio`、`teaching`、`prompt-studio`；扩展 `hardware`。
- 修改 `plugins/curated.yaml`；新增 `scripts/vendor_skill.py`、`scripts/check_skill_provenance.py`。
- 修改 `Makefile`、`test/release_test.go`：`agents/` 与 provenance 门。

**测试**

- `gui/frontend/dist/{team-board-view,agent-conversation-view,protocol}.test.mjs`
- `backend/tool/fork/*_test.go`、`backend/multiagent/teamwork/*_test.go`、`backend/workunit/*_test.go`
- `boot/sessiondapp/{subsession_spawn,sessiond_subagent,sessiond_record}_test.go`
- `application/assembly/integration/*`、`application/goal/*_test.go`
- `test/{tool_meta_declaration,tool_face_prompt_consistency,release}_test.go`
- `backend/engine/plugin/*_test.go`

---

## 2. 调研依据与架构

### 2.1 外部条款摘要

1. **Goal 是长任务的自然聚合**：目标/完成条件/续跑是主循环；里程碑与工作项只是目标的执行分解。
2. **Teamwork 作为能力，不作为并列领域**：Claude Code 的 plan/subagent 模型里，plan 不是独立 agent，而是主 agent 的工具面；Seelex 同理。
3. **执行单元只有一种**：绑定与临时是持久化策略差异，不是类型差异。
4. **角色目录是产品资产**：ZCode/VoltAgent 都证明“预置角色 + 用户自建”是可用形态。
5. **前端状态先于装饰**：白色状态文案必须同时满足“可读”和“不靠透明度”；对比度由测试现算。

### 2.2 包级架构图

```mermaid
flowchart TB
    subgraph FE["前端"]
        GUI["gui / tui / im"]
    end

    subgraph APP["应用层"]
        AS["application/assembly<br/>兼容门面"]
        WS["application/goalwork<br/>Goal 聚合与派发用例"]
        GA["application/goal<br/>Goal 状态机入口"]
    end

    subgraph CONTRACT["契约层"]
        DTO["contract/dto<br/>Goal / Plan / Subagent / Profile"]
        DPORT["contract.DispatchPort"]
    end

    subgraph HOST["组合根适配"]
        HOSTAD["internal/host/goalwork_ports"]
    end

    subgraph BACKEND["后端"]
        APR["backend/engine/agentprofile"]
        TW["backend/multiagent/teamwork<br/>Plan/WorkItem（Goal 能力实现）"]
        ASM["backend/engine/assemble<br/>RunWorker / 派发适配"]
        FORK["backend/tool/fork<br/>批量外形（兼容）"]
        WU["backend/workunit<br/>SubsessionSpawner"]
    end

    subgraph BOOT["组合根"]
        BOOTD["boot/sessiondapp"]
        SP["subsession_spawn"]
    end

    GUI --> AS
    AS --> WS
    WS --> GA
    WS --> DTO
    APR --> DTO
    FORK --> DPORT
    DPORT -. 实现 .-> WS
    WS -. Executor/Profile/Plan .-> HOSTAD
    HOSTAD --> TW
    HOSTAD --> ASM
    HOSTAD --> APR
    ASM --> WU
    WU --> SP
    BOOTD --> WS
    BOOTD --> APR
    BOOTD --> DPORT
```

依赖方向：前端 → 应用 → 契约；应用不 import backend；backend 只 import contract；`internal/host` 是唯一同时认识 application 与 backend 的适配层；`boot` 是组合根。

### 2.3 时序图

**A. Goal 模式：计划 → 派发 → 验收**

```mermaid
sequenceDiagram
    autonumber
    participant M as Main Agent
    participant G as goal_plan / subagent_dispatch
    participant WS as application/goalwork
    participant P as teamwork.Plan（Goal 能力）
    participant D as SubsessionSpawner
    participant S as Subagent sessiond

    M->>G: goal_begin
    G->>WS: BeginGoal
    M->>G: goal_plan(milestones, members)
    G->>WS: BindPlan(goal_id)
    WS->>P: SetPlan(goal_id)
    M->>G: subagent_dispatch(item=wi-1)
    G->>WS: Dispatch(mode=bound)
    WS->>P: ItemGate(item)
    WS->>D: Spawn(profile, persistence=bound)
    D->>S: --role=subsession --persistence=bound
    S-->>D: 终态
    D-->>WS: readback
    M->>G: subagent_accept(item)
    WS->>P: AcceptItem
```

**B. 非 Goal 模式：临时并发派发**

```mermaid
sequenceDiagram
    autonumber
    participant M as Main Agent
    participant T as subagent_dispatch
    participant WS as application/goalwork
    participant D as SubsessionSpawner
    participant S as Subagent sessiond

    M->>T: subagent_dispatch(subagents=[{profile,goal}], max_concurrency=4)
    T->>WS: DispatchBatch(mode=ad-hoc)
    WS->>WS: Resolve profiles + 快照
    WS->>D: Spawn × N
    D->>S: --role=subsession --persistence=ephemeral
    WS-->>T: handles（立即返回）
    T-->>M: 回执
    M->>M: bg_manage(op=fetch) 取回
```

**C. 跨进程树与深度闸**

```mermaid
sequenceDiagram
    autonumber
    participant HUB as hub
    participant MAIN as main sessiond
    participant SUB as subagent sessiond
    HUB->>MAIN: 宿主注册（pinned 可选）
    MAIN->>SUB: Spawn(depth=0 → child depth=1)
    SUB->>SUB: normalizeSessiond: depth>=1 拒绝再派生
    MAIN-->>HUB: host.subsession.spawned/exited（同一上报点）
```

---

## 3. 现状与缺陷

### 3.1 现状结构

| 能力 | 当前落点 | 事实 |
|---|---|---|
| Subagent 临时派发 | `backend/tool/fork` + `backend/tool/node` | 同进程 plan DAG；`SubagentSpec{id,goal,max_loops}`，无 profile |
| Teammate 派发 | `backend/multiagent/teamwork` + `boot/sessiondapp` | 默认跨进程；`KindTeammate` 是第二种执行层 |
| 子进程端口 | `backend/workunit.SubsessionSpawner` | 注释“只服务 teammate”；subagent 不进进程 |
| 插件装配 | `sessiond.go` | `--plugin` 只允许 teammate |
| Goal | `kernel/goal` + `application/goal` | 目标栈 + 自动续跑；与 plan 无绑定 |
| Teamwork | `backend/multiagent/teamwork` | 里程碑 + WorkItem + jobs；独立 skill |
| 技能/插件 | `plugins/default/{goal,teamwork}` | `$goal` 与 `$teamwork` 两份编排说明 |
| 前端甘特 | `gui/frontend/dist/team-board-view.js` | 条内零文字、`border-radius: 0`、locked 透明度 .55、表格有边框 |

### 3.2 编号缺陷表

| # | 现象 | 根因（file:line） | 红测 |
|---|---|---|---|
| D1 | Subagent 与父同进程，不能单独收尸/独活 | `backend/workunit/ports.go:66-80`；`boot/README.md` §子进程委派 | `assemble.TestSubagentUsesSubsessionSpawner` |
| D2 | Subagent 不能携带插件 | `boot/sessiondapp/sessiond.go:772` | `sessiondapp.TestSubsessionSubagentAcceptsPlugins` |
| D3 | `fork_subagents` 无 profile/系统提示词 | `backend/tool/fork/types.go` `SubagentSpec` | `fork.TestSubagentSpecCarriesProfile` |
| D4 | 无 Plan 不能派发 teammate | `teamwork/coordinator.go:156-172` | `teamwork.TestDispatchWithoutPlan` |
| D5 | Goal 与 Plan 无绑定 | `application/goal/*` + `teamwork/*` 各自生命周期 | `assembly.TestPlanBindsActiveGoal` |
| D6 | 两份派发实现（fork vs teamwork） | `backend/tool/fork/tool.go`、`teamwork/coordinator.go` | `assemble.TestSingleDispatchExecutionPath` |
| D7 | 无全局 Profile 目录；`RoleSpec` 只在会话级 | `store/role/README.md`；无 `agents/` | `test.TestAgentListToolRegistered` |
| D8 | 技能无逐条 provenance | `plugins/curated.yaml` 只到插件级 | `plugin.TestEveryVendoredSkillHasProvenance` |
| D9 | 批次 kill 依赖单 plan run | `backend/tool/fork/README.md` | `fork.TestBatchKillCancelsAllChildren` |
| D10 | 派发全程持计划锁 | `teamwork/coordinator.go:157` | `teamwork.TestDispatchDoesNotHoldPlanLockDuringSpawn` |
| D11 | 无 profile 快照/hash | `sessiond_teammate.go` 只有 SpecHash | `assemble.TestDispatchRecordsProfileHash` |
| D12 | 嵌套拒绝两套错误面 | `runtime_role_turn.go:661` + `sessiond.go` depth gate | `registry.TestNestedSubagentRejectionIsUniform` |
| D13 | wire 把 subagent/teammate 分两类，改名会断 | `gui/frontend/dist/agent-conversation-view.js:17` | `agent-conversation-view.test.mjs`（改名后） |
| D14 | `goal_done` 不看在飞派发 | `application/goal/application.go` DoneHandler | `assembly.TestGoalDoneRejectsInFlightDispatch` |
| D15 | `$goal` 与 `$teamwork` 两份编排说明 | `plugins/default/goal/SKILL.md` 第 3 行引用 `$teamwork`；`plugins/default/teamwork/SKILL.md` | `test.TestGoalSkillOwnsOrchestrationTools` |
| D16 | 前端甘特：有边框、条内零文字、圆角 0、locked 透明度 .55 | `team-board-view.js` `.team-gantt-scroll/.team-gantt-bar` + `team-board-view.test.mjs:1185,1187,478-481` | `team-board-view.test.mjs` 新增 4 条（当前失败） |
| D17 | 主代理提示词不在 Profile 目录 | `kernel/prompt/assets` 有资产；无 `agents/main-agent` | `agentprofile.TestMainAgentProfileExists` |
| D18 | 跨进程可被 `SEELEX_SUBSESSION_PROCESS=0` 关掉 | `boot/README.md`；`sessiond.go` 开关 | `sessiondapp.TestSpawnerIsMandatory` |
| D19 | 工具名分裂：`fork_subagents` + `team_*` + goal | `teamwork/tool_shapes.go`、`fork/types.go` | `test.TestSubagentToolSurfaceUnified` |
| D20 | 句柄分裂：`bs-`/`bt-`/`bteam-` 与两个管理工具 | `fork/README.md`、`teamwork/README.md` | `test.TestSubagentHandleNamespaceUnified` |

> D13/D16 是**行为/样式变更型缺陷**：现在旧测试是绿的，新测试必须红，然后按新期望转绿。D16 的旧断言必须改写，不允许直接删除覆盖。

### 3.3 缺陷与里程碑对应

- 改名/契约：D13、D17、D19、D20 → M1/M3
- 跨进程/派发：D1、D2、D3、D9、D10、D11、D12、D18 → M2
- Goal/Plan：D4、D5、D14、D15 → M3
- 目录/技能：D7、D8 → M4/M5
- 前端样式：D16 → M6
- 全领域角色：D3、D7 → M7
- 退场：D6、D19、D20 → M8

---

## 4. 里程碑与测试

### M0 — 设计复核与红测清单

- 本文 + 旧稿 + 调研附录；确认 §0.3 的 R1–R6。
- 门：每条缺陷有红测名；不改代码。

### M1 — 改名与契约（teammate → subagent）

**交付**

- `contract/dto`：`Subagent`/`Goal`/`Plan`/`AgentProfile`；`ConversationKind` 改为 `main|subagent` + `bound`；旧 `teammate` 只在解码函数。
- `backend/workunit`：`Kind` 只留 `job|subagent`；新增 `Persistence{ephemeral,bound}`；旧 `teammate` 归一。
- `SubsessionSpawnRequest`：`ProfileID/ProfileHash/GoalID/PlanID/ItemID/BatchID/Persistence`。
- `sessiond` flags：`--persistence`；`--kind=teammate` 兼容一版。
- 前端（按 [`frontend-spec.md`](frontend-spec.md) §10）：`protocol.js` 新增 `normalizeAgentKind`（唯一解码点）；`agent-conversation-view.js`、`app.js`、`team-board-view.js`、`subagent-panel.js`、`role-session-view.js`、`dot-view.js` 的 kind 判据与文案改走归一值；对应 `*.test.mjs` 更新。
- 文档/README 词表替换。

**红测**

- `TestConversationKindDecodesLegacyTeammate`（旧值 → subagent+bound）
- `TestSubagentWireHasNoTeammateKind`（新输出无 `teammate`）
- `TestSpawnRequestCarriesPersistence`
- `TestAgentConversationViewUsesBound`
- `TestNormalizeAgentKindLegacyTeammate`（前端旧值归一）
- `TestNoDirectTeammateKindChecks`（前端 grep 门禁）
- `TestNoNewTeammateIdentifier`（全仓 grep 门禁，允许解码/迁移文件）

**门**

- `go build ./...` 绿；前端 node 测试绿；旧持久化样本可读。

### M2 — 强制跨进程与单一派发执行面

**交付**

- `SubsessionSpawner` 强制装配；未装配 = 显式失败；`SEELEX_SUBSESSION_PROCESS` 退役。
- `subsession_spawn.go` 落 profile/plan/item/batch。
- `internal/host/goalwork_ports.go` 实现 `Executor`，转 `teamwork`/`assemble.RunWorker`。
- `backend/tool/fork` 改调 `contract.DispatchPort`；批次取消组；`subagent_dispatch` 批量模式。
- `sessiond.go` 放行 subagent 的 `--plugin`。
- 句柄统一 `bs-`；旧 `bteam-` 仍可读（解码保留）；`bg_manage` 为唯一作业管理工具，`jobs_manage` 兼容别名。
- 计划锁缩到“预留/校验/记账”，spawn 在锁外。

**红测**

- D1、D2、D6、D9、D10、D11、D12、D18、D19、D20。
- `TestSubagentCannotSpawnSubagent`（深度闸 + 工具面）。
- `TestBatchDispatchStartsNProcesses`（`tasklist`/pid 断言）。
- `TestSpawnerMandatoryNoFallback`。

**门**

- 4 条并发子代理起 4 个进程；父关停无孤儿；CI 多进程 job 绿或显式跳过。

### M3 — Goal 吸收 Teamwork

**交付**

- 删除 `plugins/default/teamwork/SKILL.md`；内容并入 `plugins/default/goal/SKILL.md`（唯一编排说明）。
- `plugins/default/plugin.md` 描述去掉 `$teamwork`。
- 工具：`goal_plan`/`goal_work`/`goal_item`/`goal_milestone`/`goal_join`/`goal_close`；`subagent_dispatch`/`subagent_message`/`subagent_context`/`subagent_items`/`subagent_accept`/`subagent_fail`/`subagent_recover`。
- `team_*` 保留 deprecated alias 一版。
- Plan 头增加 `goal_id`；`goal_plan` 绑定 active Goal。
- `goal_done` 在飞门禁（`force` 逃生）。
- 工具可见性：`goal_begin`/`goal_done` 常显；其他 goal/subagent 工具在 goal active 时可见；子代理一律不可见。
- `backend/limit/policy` 组表：goal/subagent 工具归 ctl；新增 `agent_manage` 窄组。

**红测**

- D4、D5、D14、D15。
- `TestGoalSkillNamesAllOrchestrationTools`（扫描 SKILL 与注册面一致）。
- `TestTeamSkillDeleted`（`plugins/default/teamwork/SKILL.md` 不存在）。
- `TestGoalPlanBindsGoalID`。
- `TestGoalModeRejectsUnplannedDispatch`（Goal+Plan 下未绑定 item 默认拒绝；`allow_unplanned` 放行并审计）。

**门**

- 旧 `team_*` alias 用例绿；新工具面用例绿；`test/tool_face_prompt_consistency_test.go` 绿。

### M4 — Agent Profile 目录与主代理提示词

**交付**

- `backend/engine/agentprofile`（loader/registry/store）。
- `agents/README.md`、`agents/main-agent/agent.md`、`agents/general-purpose/agent.md`。
- `agent_list/get/create/update/delete` 工具；`agent_manage` 组。
- 用户目录覆盖：project > user > builtin；builtin 不可删除。
- 主代理提示词组合：kernel assets + main-agent overlay。

**红测**

- D7、D17。
- `TestMainAgentProfileIsNotDispatchable`。
- `TestUserProfileOverridesBuiltin`。
- `TestAgentCreateRejectsDuplicate`。
- `TestSubagentCannotSeeAgentTools`。

**门**

- `tool_meta_declaration_test.go` 绿；profile 目录可列、可读、可改。

### M5 — 领域插件与开源技能打包

**交付**

- 7 个领域 plugin：`product`、`software-engineering`、`design-studio`、`academic-writing`、`video-studio`、`teaching`、`prompt-studio`（`hardware` 扩展）。
- `scripts/vendor_skill.py` + `PROVENANCE.md` 生成 + `curated.yaml` 登记。
- `scripts/check_skill_provenance.py` 进 `make release`。
- 许可证 allowlist；NC/source-available 不出发行包。

**红测**

- D8；`TestEveryVendoredSkillHasProvenance`、`TestVendoredLicenseAllowlist`、`TestDomainPluginLoads`、`TestNoHandwrittenSkillBody`。
- `TestReleaseExcludesNonRedistributable`。

**门**

- 每个技能有 provenance；每个 plugin 可被 loader 装载；发行清单可审计。

### M6 — 前端样式改造（表格 / 甘特 / WorkItem）

**交付**

- 表格：去边框、行高/对齐/悬停/焦点统一。
- 甘特：外框、行分隔、列分隔、刻度底边全部去 `border`；依赖槽位网格改为背景线（不占盒模型）。
- WorkItem 条：`border-radius: var(--wi-radius, 6px)`；不透明纯色填充；白色状态文案；locked 不再用透明度。
- 里程碑汇总条同步圆角/纯色/白字。
- 深/浅主题 token：`--wi-fill-*`、`--wi-ink`；白字对比度 ≥4.5:1。
- 无障碍：状态文字 + 图标 + aria-label；焦点环可见；不新增动画。

**红测（先改测试期望，再改 CSS）**

- `TestGanttHasNoBorderDeclarations`：`TEAM_BOARD_CSS` 中 `.team-gantt-*` 不含 `border:`（焦点环除外）。
- `TestWorkItemBarIsRoundedSolid`：`border-radius` 非 0；背景不是 `transparent`/`color-mix(... transparent)`。
- `TestWorkItemBarHasWhiteStatusLabel`：HTML 含 `.team-gantt-bar-label`；CSS 含 `--wi-ink: #fff`。
- `TestWorkItemBarNoOpacity`：不存在 `opacity: .55` 或 `opacity: <1` 作用于条。
- `TestStatusLabelContrast`：五种 `--wi-fill-*` 对白字 ≥4.5:1（node 现算）。
- 旧断言改写：
  - `team-board-view.test.mjs:1185`（locked opacity）→ 改为“locked 用实色 + 虚线 + 锁图标，无 opacity”。
  - `:1187`（bar-label 不存在）→ 改为“bar-label 存在且内容 = stateText”。
  - `:478-481`（done 用 `--row-line`、pending 透明、failed 2px）→ 改为“实色 token、圆角、白字”。
  - `:1497+`（无文字对比度）→ 改为“白字对比度”。
  - `:422-424`（条几何）→ 保留“不作绝对定位/不切不叠”，新增圆角断言。

**门**

- `node --test gui/frontend/dist/*.test.mjs` 全绿；真实 GUI 走查（打开团队看板、里程碑详情、WorkItem 详情、深浅主题）。
- 前端宪法 §1.5（禁止 width/height 过渡）、§2（加载态）不改动。

### M7 — 全领域角色填充

**交付**

- §1.5 的全部 profile（产品/软工/硬件/教学/论文/设计/视频/元能力）。
- `$prompt-optimizer`（vendored `prompt-engineer`）。
- 每个 profile 的 `tools_policy`、`max_turns`、`max_loops`、`workspace_mode` 落表。
- dots master 复用 `main-agent` profile（可选，不阻塞）。

**红测**

- `TestEveryBuiltinProfileResolves`（plugin 在册）。
- `TestProfileDispatchMatrix`（profile × mode × persistence）。
- `TestPromptOptimizerIsVendored`。
- `TestDotsMasterUsesMainAgentProfile`（可选）。

**门**

- 每个 profile 一条端到端派发（fake provider）；用户新建/改 prompt/再派发 hash 变化。

### M8 — 退场与 ratchet

**交付**

- 删除 fork 的 plan/node 派发路径。
- 删除 `team_*` alias（一个版本后）。
- 删除 `jobs_manage` alias（若已统一）。
- `teammate` 只留在解码/迁移表。
- 更新 README、`curated.yaml`、方法数 ratchet、结构门禁。

**红测**

- `TestRemovedForkPlanDispatchZeroRefs`
- `TestNoTeamToolAliases`
- `TestNoTeammateIdentifier`
- `TestGodTypeRatchetUnchangedOrLower`

**门**

- `go build ./...`、`go vet ./...`、`go test ./...`、`node --test` 全绿；删除清单完整。

### 4.1 新增测试矩阵

| 维度 | 取值 |
|---|---|
| Profile | general / backend / frontend / test / teacher / paper / design / video |
| Mode | goal+plan / goal+ad-hoc / no-goal ad-hoc |
| Persistence | ephemeral / bound |
| Transport | 真实子进程（默认）；CI 无权限时显式跳过 |
| 状态 | pending / running / review / done / failed |

### 4.2 旧测试翻新清单

| 文件 | 处理 |
|---|---|
| `gui/frontend/dist/team-board-view.test.mjs` | 改写 D16 相关 5 组断言；保留几何/顺序/依赖用例 |
| `gui/frontend/dist/agent-conversation-view.test.mjs` | 改 `teammate` → `subagent`/`bound` |
| `backend/tool/fork/*_test.go` | 改 Dispatcher/batch；保留 schema |
| `boot/sessiondapp/sessiond_teammate_test.go` | 重命名为 `sessiond_subagent_test.go`，扩展 profile/plugin |
| `backend/workunit/contract_test.go` | Kind→Subagent+Persistence |
| `backend/multiagent/teamwork/*_test.go` | 增加 goal 绑定/ad-hoc；保留闸门 |
| `application/goal/*_test.go` | 保留状态机；新增 Goal 用例门禁 |
| `test/tool_meta_declaration_test.go` | 新工具名 + `agent_*` |
| `test/tool_face_prompt_consistency_test.go` | `$goal` 吸收 `$teamwork` |
| `plugins/curated_test.go` | 新 plugin entries |
| `test/release_test.go` | `agents/`、provenance、redistributable |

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

新增：

- `TestSingleDispatchExecutionPath`
- `TestNoSecondProfileResolver`
- `TestNoNewTeammateIdentifier`
- `TestGoalSkillOwnsOrchestrationTools`
- `TestTeamSkillDeleted`
- `TestEveryVendoredSkillHasProvenance`
- `TestReleaseExcludesNonRedistributable`
- `TestGanttHasNoBorderDeclarations`
- `TestWorkItemBarIsRoundedSolid`
- `TestWorkItemBarHasWhiteStatusLabel`
- `TestWorkItemBarNoOpacity`
- `TestStatusLabelContrast`

### 5.2 性能

| 指标 | 目标 | 测量 |
|---|---|---|
| spawn→注册 | p95 ≤ 900ms（既有 300–700ms） | `BenchmarkSubagentSpawn` |
| 4 并发派发 | wall ≤ max(单条) + 250ms | `BenchmarkBatchDispatch4` |
| profile 解析 warm | ≤ 1ms | `BenchmarkProfileResolve` |
| 计划锁持有 | ≤ 5ms | `TestDispatchDoesNotHoldPlanLockDuringSpawn` |
| 主回合 TTFT | 不回归 | 既有 new-session 基准 |
| 前端看板渲染 | 不新增每帧布局 | `team-board-view.test.mjs` 结构断言 |

### 5.3 锁竞争

- 计划锁：只在预留/校验/记账持有；spawn/worktree/jobs 在锁外。
- 批次账：独立 mutex；`CancelGroup` 先快照再取消。
- Profile 缓存：RWMutex + 不可变快照。
- Goal 用例：按 Session 分片；`EnsureOpen` 不持 Goal 锁。
- 并发用例：`TestConcurrentDispatchAndGoalDone`、`TestConcurrentBatchCancelAndSettle`。

### 5.4 数据竞争

```text
go test -race ./backend/... ./application/goalwork/... ./boot/sessiondapp/... -count=1
```

竞态面：批次取消 vs 终态回写；profile reload vs 派发；goal 在飞集合 vs `goal_done`；看板投影 vs 派发记账；前端 store 与 `subagent.*` 事件。

### 5.5 上游接入口

| 消费者 | 用例 |
|---|---|
| Main Agent `subagent_dispatch` | `TestMainAgentDispatchUsesProfile` |
| Goal `goal_plan` | `TestGoalPlanBindsActiveGoal` |
| Dots master | `TestDotMasterUsesMainAgentProfile`（可选） |
| 定时任务 | `TestScheduledSessionCanUseProfile` |
| GUI 甘特 | `TestTeamBoardRendersSubagentBound` |
| 前端状态文案 | `TestWorkItemBarHasWhiteStatusLabel` |

### 5.6 反孤立门禁

- 每个新 DTO 字段有生产消费者（profile → materialize；hash → 首事件/看板；goal_id → plan 头）。
- 每个新工具在 `backend/limit/policy` 有组，`tool_meta_declaration_test.go` 有断言。
- 每个新 plugin 在 `curated.yaml` 有 entry。
- 被删符号零引用。
- `teammate` 只出现在解码/迁移函数。

---

## 6. 红测复跑

| # | 红测 | 修后期望 | 归属 |
|---|---|---|---|
| D1 | `assemble.TestSubagentUsesSubsessionSpawner` | spawner 被调用 | M2 |
| D2 | `sessiondapp.TestSubsessionSubagentAcceptsPlugins` | `--kind=subagent --plugin` 通过 | M2 |
| D3 | `fork.TestSubagentSpecCarriesProfile` | 子会话 prompt 含 profile | M2/M7 |
| D4 | `teamwork.TestDispatchWithoutPlan` | 无 plan 返回 handle | M2/M3 |
| D5 | `assembly.TestPlanBindsActiveGoal` | plan 头有 goal_id | M3 |
| D6 | `assemble.TestSingleDispatchExecutionPath` | fork/team 同端口 | M2 |
| D7 | `test.TestAgentListToolRegistered` | 工具已注册 | M4 |
| D8 | `plugin.TestEveryVendoredSkillHasProvenance` | 全有 | M5 |
| D9 | `fork.TestBatchKillCancelsAllChildren` | 全部取消 | M2 |
| D10 | `teamwork.TestDispatchDoesNotHoldPlanLockDuringSpawn` | 并发读不超时 | M2 |
| D11 | `assemble.TestDispatchRecordsProfileHash` | 有 hash | M2 |
| D12 | `registry.TestNestedSubagentRejectionIsUniform` | 同错误码 | M2 |
| D13 | `agent-conversation-view.test.mjs` | 读 bound，无 teammate | M1 |
| D14 | `assembly.TestGoalDoneRejectsInFlightDispatch` | 默认拒绝 | M3 |
| D15 | `test.TestGoalSkillOwnsOrchestrationTools` | 只有 goal skill | M3 |
| D16 | `team-board-view.test.mjs` 新增 5 条 | 无边框/圆角/纯色/白字/无 opacity | M6 |
| D17 | `agentprofile.TestMainAgentProfileExists` | 存在且不可派发 | M4 |
| D18 | `sessiondapp.TestSpawnerIsMandatory` | 未装配失败 | M2 |
| D19 | `test.TestSubagentToolSurfaceUnified` | 新工具名 + alias | M3 |
| D20 | `test.TestSubagentHandleNamespaceUnified` | `bs-` 单一 | M2 |

**复跑命令**

```text
go test ./backend/engine/assemble -run 'Subagent|SingleDispatch|ProfileHash' -count=1 -v
go test ./boot/sessiondapp -run 'Subagent|SpawnerMandatory|SubsessionSpawn' -count=1 -v
go test ./backend/tool/fork -run 'Profile|BatchKill' -count=1 -v
go test ./backend/multiagent/teamwork -run 'Dispatch|PlanLock|Goal' -count=1 -v
go test ./application/assembly -run 'PlanBinds|GoalDoneInFlight' -count=1 -v
go test ./backend/engine/plugin -run 'Provenance|Vendored' -count=1 -v
go test ./test -run 'ToolMeta|Curated|GoalSkill|NoTeammate' -count=1 -v
node --test gui/frontend/dist/*.test.mjs
```

**判定**：行为变正确，不是断言放宽。D16 的旧断言必须被新期望替换，且覆盖不减少。

---

## 附录 A：改名映射（teammate → subagent）

| 旧 | 新 | 处理 |
|---|---|---|
| `workunit.KindTeammate` | `KindSubagent` + `PersistenceBound` | 解码归一；新代码不再引用 |
| `dto.ConversationKindTeammate` | `Subagent` + `Bound: true` | wire 只发新值；旧值解码 |
| `teammate.session` / `teammate.tool.*` 事件 | `subagent.session` / `subagent.tool.*` | 事件别名一版；前端同版本切换 |
| `team_message` | `subagent_message` | alias 一版 |
| `team_dispatch` | `subagent_dispatch` | alias 一版 |
| `team_context` / `team_items` | `subagent_context` / `subagent_items` | alias 一版 |
| `team_accept` / `team_fail` / `team_recover` | `subagent_accept` / `subagent_fail` / `subagent_recover` | alias 一版 |
| `team_plan` / `team_work` / `team_item` / `team_milestone` / `team_join` / `team_close` | `goal_plan` / `goal_work` / `goal_item` / `goal_milestone` / `goal_join` / `goal_close` | alias 一版 |
| `$teamwork` skill | 删除；并入 `$goal` | 无 alias |
| `--kind=teammate` | `--kind=subagent --persistence=bound` | 接受一版 + 告警 |
| `roles.json`（`team/roles.json`） | `agents/<session>/subagents.json` | M8 迁移；先双读 |

## 附录 B：工具面映射

| 旧 | 新 | 归属 | 权限组 |
|---|---|---|---|
| `fork_subagents` | `subagent_dispatch`（batch） | 主代理 | ctl（AlwaysAsk） |
| `team_dispatch` | `subagent_dispatch`（single/item） | 主代理 | ctl |
| `team_plan` | `goal_plan` | 主代理 / Goal active | ctl |
| `team_work` | `goal_work` | 同上 | ctl |
| `team_item` | `goal_item` | 同上 | ctl |
| `team_milestone` | `goal_milestone` | 同上 | ctl |
| `team_join` | `goal_join` | 同上 | ctl |
| `team_close` | `goal_close` | 同上 | ctl |
| `team_message` | `subagent_message` | 主代理 | ctl |
| `team_context` | `subagent_context` | 主代理 | ro |
| `team_items` | `subagent_items` | 主代理 | ctl |
| `team_accept/fail/recover` | `subagent_accept/fail/recover` | 主代理 | ctl |
| `jobs_manage` | `bg_manage`（`bs-` 统一） | 主代理 | bash/proc |
| `agent_*` | 新增 | 主代理 | `agent_manage` |

## 附录 C：前端样式变更（M6 验收清单）

| 项 | 当前 | 目标 |
|---|---|---|
| 甘特外框 | `.team-gantt-scroll { border: 1px }` | `border: 0`；圆角保留 |
| 行分隔 | `.team-gantt-group` / `.team-gantt-item-row { border-top }` | `border: 0`；用间距/背景分隔 |
| 列分隔 | 标签列 `border-right`、刻度 `border-bottom` | `border: 0` |
| 槽位网格 | 背景渐变 1px | 保留为背景线（不占盒模型），或 `--gantt-grid` 关闭 |
| WorkItem 条 | `border-radius: 0`；`--bar-surface` 30% 混色；条内零文字 | `border-radius: var(--r-sm)`；**不透明** `--wi-fill-*`；白色状态文案 |
| 状态文案 | 无 | `stateText(status)`：已完成/执行中/待验收/异常/待开始；白色 `--wi-ink` |
| 深色 | 混色 56% | `--wi-fill-*` 深色档；白字 ≥4.5:1 |
| locked | `opacity: .55` | 去掉 opacity；实色 `--wi-fill-pending` + 虚线 + 锁图标 |
| 里程碑汇总条 | 圆角 0 / 混色 | 圆角 + 实色 + 白字（`已完成 n/m`） |
| 焦点 | 无 | `:focus-visible` 2px 焦点环 |
| 动效 | 无 | 不新增；仅颜色/阴影 transition（A08/A02） |

## 附录 D：兼容台账

| 旧面 | 新面 | 首调用方 | 删除里程碑 | 归零命令 |
|---|---|---|---|---|
| `KindTeammate` | `Subagent+bound` | workunit 解码 | M8 | `git grep KindTeammate` 仅解码 |
| `--kind=teammate` | `--kind=subagent --persistence=bound` | spawn | M8 | `git grep "kind=teammate"` |
| `team_*` 工具 | `goal_*`/`subagent_*` | 主代理 | M8 | `git grep "team_"` |
| `$teamwork` | `$goal` | 主代理 | M3 | `test -f plugins/default/teamwork/SKILL.md` |
| `jobs_manage` | `bg_manage` | 主代理 | M8 | `git grep jobs_manage` |
| `bteam-` 句柄 | `bs-` 句柄 | jobs 面 | M8 | `git grep "bteam-"` 仅解码 |
| `roles.json` | `subagents.json` | store/role | M8 | `git grep roles.json` |

---

## 附：一句话给实施者

**先把 teammate 这个名字从代码、wire、工具、前端和技能里清干净；再让 Goal 真正拥有 Plan 和派发；最后才是填 20 个领域的 Profile 和它们背后的开源技能。任何一步先写角色再改接口，都会在旧的双实现上再长一层适配器。**
