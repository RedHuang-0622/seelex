# 论文 fix 更新资料包（2026-11-26）

> 用途：作者做「不新增章节 / 不新增段落 / 不新增字数」的修正性更新时，直接取用本包里的截图与替换文字。
> 状态：**已于 2026-11-26 按本包口径应用至 `docs/thesis/`**（`src/03-ch3-4.md`、`src/04-ch5.md`、`make_figures.py`、`make_figures_ext.py`、`figures/ui-main.png`、`figures/fig5-2.png` 并已完成重建与全套自检；`docs/thesis/` 本身不入库，本包保留作实拍与依据归档）。
> 相关长期设计：`docs/2026-11-23-teammate2subagent-refactor/plan.md`、`docs/2026-11-25-narabe-uta-frontend-redesign/plan.md`、`docs/test/2026-11-17-compaction-async-baseline.md`、[`docs/arch/memory-system-v2.md`](../arch/memory-system-v2.md)、[`docs/research/memory-sota-comparison-2026.md`](../research/memory-sota-comparison-2026.md)。

> **2026-12-25 增量回填说明**：在原有三项修正性更新之外，已完成 **记忆系统 v2（方案 E++）** 的全量实现、54 场景压测重构、`pprof` 零分配调优、116 用例离线基准与真实 API LoCoMo 评测。完整可发表级论文回填章节、数学公式与 4 组实验对比表已沉淀为独立文档：[`memory-v2-thesis-chapter.md`](memory-v2-thesis-chapter.md)（见下方第 4.5 节摘要）。

---

## 0. 一句话结论

这次要改的是三件事，且都不是新能力：

1. **前端改版**（Narabe-uta）→ 图 5-1、图 5-2 的旧截图失效，图题里的「权限档位」也应改成「权限模式」。
2. **Goal 吸收 Teamwork**（teammate → subagent 重构）→ 图 4-9、图 5-3 仍画着 `team_*` 与「teammate / subagent 两套执行体」，与现实现相反；4.5 首段缺「为什么合并」的判据。
3. **被动压缩异步化 v2** → 4.3 / 5.4 仍写成回合内串行压缩，实际是「回合收尾登记 → 后台制备 → 下一回合边界按 transcript 行号区间原位替换」。

因此这是一次**修正性更新**：只替换图与等价段落，不新增章节、段落和图表编号。

---

## 1. 截图清单（实拍，非合成；除注明外均为 1920×1080）

拍摄环境：`dist/seelex-gui-dev` 的 GUI 开发构建，cwd 必须是该目录；演示会话为隔离仓库 `G:\Program\go\seelex-demo`，未修改任何真实项目数据。

| 文件 | 内容 | 建议用途 |
|---|---|---|
| `shots/00-goal-board-live.png` | 完整桌面：左侧按项目分组的会话、中部对话流、右侧「目标 + 团队看板」（里程碑 m1 取证 0/2、两个工作项「执行中」、m2 尚未排活）、底部权限模式 | **替换 `figures/ui-main.png`（图 5-1）** |
| `shots/01-orchestration-timeline.png` | 同一会话的「编排时间线」表：`goal_begin → goal_plan → goal_work(m1) → subagent_dispatch ×2 → goal_milestone(m1) → goal_work(m2) → subagent_dispatch → subagent_accept → goal_milestone(m2) → goal_close → goal_done`，目标已收口 | 图 5-2 的替代或图 5-3 的实拍佐证 |
| `shots/02-subagent-detail.png` | 子代理 `reader-a` 的「团队详情 / 基本信息」：角色、状态、权责 `readonly`、长期角色会话、当前 WorkItem、所属里程碑、WorkItem 会话、状态、负责 2 件已完成 2 件（1920×985，已裁掉底部悬停提示） | 4.5 / 5.6 的派发与装配说明配图 |
| `shots/03-subagent-assembly.png` | 同一子代理的「插件装配」页：`default` 插件、工具面 69/69、完整工具清单（含 `goal_*`、`subagent_*`） | 说明「派发时按 Profile 装配」的实拍证据 |
| `shots/04-team-board.png` | 从 00 右侧裁出的目标卡 + 团队看板（512×996 裁图） | **替换 `figures/fig5-2.png`（图 5-2）** 的现成裁图；版面够宽时建议直接用 00 的右栏区域重裁 |
| `shots/05-trajectory.png` | 「轨迹」视图：输入 12 / LLM 11 / 工具 37 / 错误 0，逐条时间、类型、名称、状态、耗时、大小，右侧 LLM/工具响应详情 | 替换或补充「工具过程打点」的说明 |

建议图题（保持原有图号，不改编号）：

- 图 5-1：**桌面界面：会话按项目分组、目标与团队看板、工具过程与权限模式**
- 图 5-2：**团队看板：里程碑—工作项甘特、成员装配面与作业行（实测数据，team_id=demo-paper）**
- 图 5-3：**目标编排与看板投影链路（计划—派发—验收—投影）**

> 注意：旧图 5-2 图题带「（演示数据）」。本次截图是真实模型跑出的真实数据（见第 4 节证据），应删掉「演示数据」或改为「实测数据」。若保留旧图题，会与第 5.6 节「编排与子代理派发」的实测叙述冲突。

---

## 2. 前端改版事实（为什么旧截图必须换）

改版方案与验收口径：`docs/2026-11-25-narabe-uta-frontend-redesign/plan.md`；落地提交：

- `a3cb8fff feat(gui): narabe-uta 工作台改版——目标看板、团队看板与工作台摘要`
- `9cba89e9 feat(gui): refine Narabe-uta flat cards, secondary page alignment, and flexible tables`

可见差异（截图可直接对照）：

1. 左栏会话仍按项目分组，但行高、字号、圆角与留白全部收窄；
2. 右栏默认是「状态 / 工作台 / 资源管理器 / 终端」四页签；工作台内才有「目标」与「团队看板」两块派生投影；
3. 底部权限控件从旧的「全权」档位文本变为四模式单选：**确认 / 自主 / 计划 / 完全**（权限 v2 两旋钮，提交 `a3cb8fff` 之前已在 `permission-model-v2` 批次落地）；
4. 对话区新增可折叠的「编排时间线」与「轨迹」两套读面，对应同一份持久事件。

这些都是**展示层**变化，不改变 4.2 / 4.4 的业务语义；但旧截图已经不能代表当前产品，图题中的「权限档位」也与当前「权限模式」不一致。

---

## 3. 资料 A：为什么从「单拎出来的 Teamwork」变成「Goal 的一部分」

### 3.1 旧结构是什么

重构前同时存在两个并列的聚合根与两套入口：

- Goal 栈：`kernel/goal`（目标正文、完成条件、状态），工具 `goal_begin` / `goal_done`；
- Teamwork：`backend/multiagent/teamwork`（团队计划、成员、里程碑），工具 `team_plan` / `team_work` / `team_dispatch` / `team_accept` / `team_fail` / `team_retire` / `team_close`；
- 执行体有两种：`teammate`（绑定工作项、成员会话 + 工作树）与 `subagent`（`fork_subagents` 同进程派生、无独立工作树）；
- 说明面有两份：`$goal` 与 `$teamwork` 两个 Skill。

这不是「文件多」的问题，而是**同一件事有两份实现**：

| 编号 | 现象 | 根因位置 | 能证明它的红测（设计稿 §3） |
|---|---|---|---|
| D4 | 无 Plan 时不能派发 teammate | `teamwork/coordinator.go` | `teamwork.TestDispatchWithoutPlan` |
| D5 | Goal 与 Plan 没有绑定，各有生命周期 | `application/goal` + `teamwork` | `assembly.TestPlanBindsActiveGoal` |
| D6 | 两份派发实现（`fork` 与 `teamwork`） | `backend/tool/fork/tool.go`、`teamwork/coordinator.go` | `assemble.TestSingleDispatchExecutionPath` |
| D15 | `$goal` 与 `$teamwork` 两份编排说明 | `plugins/default/*/SKILL.md` | `test.TestGoalSkillOwnsOrchestrationTools` |
| D19 | 工具名分裂为 `fork_subagents` + `team_*` + `goal_*` | `teamwork/tool_shapes.go`、`fork/types.go` | `test.TestSubagentToolSurfaceUnified` |
| D20 | 句柄命名分裂（`bs-` / `bt-` / `bteam-`）与两个管理工具 | `fork/README.md`、`teamwork/README.md` | `test.TestSubagentHandleNamespaceUnified` |

（完整 20 条见 `docs/2026-11-23-teammate2subagent-refactor/plan.md` §3；本节只引用与「为什么合并」直接相关的 6 条。）

### 3.2 判据：为什么是 Goal 吃掉 Teamwork，而不是反过来

四条判据，按优先级排列：

1. **完成判据属于目标，不属于计划。** 「这件事算不算做完」由目标的验收条件回答；计划只回答「按什么顺序做」。让计划拥有目标，等于让手段拥有目的，`goal_done` 就没有地方落。
2. **没有计划也必须能派发。** 临时子代理（`ephemeral`）是一次性任务，不需要里程碑，也不该为了派发先伪造一个计划；把派发挂在 Teamwork 下会逼出「无 plan 不能派发」（D4）。
3. **有计划时，派发必须绑定工作项。** 这要求计划与派发共享同一个所有者；两个聚合根只能靠跨包调用互相校验，最终必然出现「两边各判一次」。
4. **执行单元只能有一种。** `teammate` 与 `subagent` 的分裂，直接导致「一个同进程、一个跨进程」「一个有工作树、一个没有」「一套句柄、两套管理工具」（D6/D19/D20）。统一后只剩 `Subagent{Persistence: bound | ephemeral}`。

反方向（Plan 拥有 Goal）与「再造一个 Workstream 第三聚合根」都被否决：前者让可选结构拥有必选语义；后者只是把两个根换成一个新根，生命周期与持久化仍然重复。

### 3.3 收敛后的模型（已实现）

```text
Goal（长任务唯一聚合根）
├── Plan（可选）：milestones[] + work_items[]，顺序事实唯一来源
└── Dispatches：Subagent 的 profile 快照、句柄与终态

Subagent（唯一执行单元）
├── Persistence: ephemeral | bound
├── Profile: 不可变快照（岗位提示词 + 插件/技能 + 沙箱档位 + 预算）
├── Transport: 强制 sessiond --role=subsession（两层进程树）
└── Result: 句柄 + 有界结论 + 工作树
```

必须维持的不变式（设计稿 §1.2，逐字保留）：

| # | 不变式 |
|---|---|
| I1 | 一个 Session 至多一个 active Goal；Plan 只能挂在一个 Goal 下 |
| I2 | 计划顺序事实只有 `milestones[].depends_on` 与 `work_items[].depends_on` |
| I3 | 有 Plan 时派发必须绑定 WorkItem；未绑定默认拒绝，`allow_unplanned=true` 才放行并写审计 |
| I4 | 无 Goal 允许临时派发；临时派发不创建 Goal |
| I5 | 每次派发解析出不可变 Profile 快照（id + prompt hash + plugins/skills） |
| I6 | Subagent 不得再派 Subagent；深度闸按进程祖先层数判定 |
| I7 | `goal_done` 要求该 Goal 下所有派发终态；`force=true` 才允许带痕收口 |
| I8 | `goal_close` 只关计划与执行绑定，不关 Goal；`goal_done` 才关 Goal |

工具面收敛为两组（表 4-2 已经是新名，不需要改）：

- 计划：`goal_plan` / `goal_work` / `goal_item` / `goal_milestone` / `goal_close`；
- 执行：`subagent_dispatch` / `subagent_message` / `subagent_context` / `subagent_accept` / `subagent_fail` / `subagent_recover`。

### 3.4 与论文现文的差异与替换建议

**4.5 首段（现文）**：

> 编排设计回答三个问题：长任务计划用什么结构表达顺序；子代理如何跨进程派生、装配与回收；长命令、批量读取与子代理如何共享同一套作业语义。设计结论是：目标（Goal）作为长任务的唯一聚合根吸收计划与派发能力，顺序事实归计划，执行单元统一为强制跨进程的子代理（Subagent），回收顺序固定可复现。

现文只有结论、没有取舍。若需要把「为什么」写进正文且尽量不增字数，可替换为（约 +55 字，供作者按字数预算取舍）：

> 编排设计回答三个问题：长任务计划用什么结构表达顺序；子代理如何跨进程派生、装配与回收；长命令、批量读取与子代理如何共享同一套作业语义。早期实现把团队编排做成与目标并列的独立领域，目标只负责收口，于是计划与派发各有生命周期、各有工具入口，执行体也分成两套。设计据此收敛为：目标（Goal）作为长任务的唯一聚合根吸收计划与派发能力，计划是目标下的可选顺序事实，执行单元统一为强制跨进程的子代理（Subagent），回收顺序固定可复现。

**更短版本（约 +20 字）**：

> 编排设计回答三个问题：长任务计划用什么结构表达顺序；子代理如何跨进程派生、装配与回收；长命令、批量读取与子代理如何共享同一套作业语义。设计结论是：目标（Goal）作为长任务的唯一聚合根吸收计划与派发能力（计划是目标下的可选顺序事实，避免两套生命周期与两种执行体），顺序事实归计划，执行单元统一为强制跨进程的子代理（Subagent），回收顺序固定可复现。

**5.6 需要同步的一句话**：现文写「工具面按权限面与插件集合交集收窄」。本次实测中，`readonly` 成员的插件装配页仍显示「工具面 69/69」（命令类工具仍在目录里），但该成员实际无法执行 `bash`，改用 `read_file` 取证。两者说明**目录可见性**与**执行判定**是两层。建议改为：

> 工具目录由插件集合装配，读写权限由执行网关按声明判定；只读成员的目录仍可见命令类工具，但调用被拒绝。

（这是本次实拍的观察结论；若作者认为应改成「只读成员从目录里移除命令类工具」，那属于产品语义变更，需要另行实现，不能只改论文。）

---

## 4. 资料 B：被动压缩异步化（不再串行、后台制备、按行号区间无损替换）

### 4.1 旧行为与新行为

| | 旧（串行） | 新（异步 v2） |
|---|---|---|
| 触发 | 回合内/回合边界同步判断并压缩 | 回合收尾（Publish 后、StartNext 前）按软线登记，不阻塞回合 |
| 慢活 | 摘要模型调用落在回合里，用户等待 | 后台 Phase A 只读制备（L1 快速估算 + 摘要 readback 走账号池既有租约） |
| 替换 | 当场平移历史 | 下一回合边界原子兑换：按制备时刻的 **transcript 行号**锚定区间，只替换该区间，增长尾部原样保留 |
| 失败 | 压缩失败影响本回合 | 版本不符（D14）→ Stale 丢弃；显式 `/compact` 与兜底永远优先 |
| 可观测 | 无统一耗时 | `runtime.context_compaction_stats` p50/p90/p99 + 上下文面板「压缩耗时」行 |

权威实现：提交 `d1aa36ab feat(context,gui): 被动压缩异步化 v2——会话中无感后台压缩 + 状态机去重 + 下一轮兑换`；基线：`docs/test/2026-11-17-compaction-async-baseline.md`。

### 4.2 三阶段（可直接写进 5.4）

1. **调度（turn tail）**：回合收尾按对话流软线评估；`asyncPreparing` 不挡回合（无感），`compacting` 只挡显式压缩，两者互斥防止双份摘要调用。
2. **制备（Phase A，后台）**：只读；产出摘要与 `precomputed` 三元组（同一次压缩只有一次模型调用）；记录锚点 = 制备时刻的 transcript 长度。
3. **兑换（下一回合边界）**：装配入口或收尾评估点先到先兑；`swapAnchor` 锚定区间，D14 校验（`ContextVersion` + `RetainedFrom` 版本对、锚事件 Seq、baseSeq 越界）不过即 Stale 丢弃；兑换复用 `compactTaskContextFor` 全链。

### 4.3 「无损」的准确含义

- **不是**「摘要无损」，摘要当然是有损的；
- 是「**替换不丢原文**」：原文仍在消息分片里，压缩帧只保存摘要 + 原始区间引用（`[From..To]` 行号），读回走历史检索；
- 是「**替换不动尾部**」：锚点之后新增的消息不参与本次替换，原样保留；
- 是「**替换可回退**」：版本不符或失败即丢弃，不半途覆盖；显式压缩永远是兜底。

### 4.4 与论文现文的差异与替换建议

**4.3 压缩段（现文）**：

> 压缩采用保留区、候选区、压缩区和不可压缩区四区模型。保留区优先保存近期上下文和关键决策；候选区按预算选择；压缩区生成摘要与原始区间引用；工具配对和用户明确保留的事实不能删除。压缩帧可由历史检索读回，因此压缩移动的是访问指针，不是事实本身。

建议替换为（约 +25 字）：

> 压缩采用保留区、候选区、压缩区和不可压缩区四区模型。保留区优先保存近期上下文和关键决策；候选区按预算选择；压缩区生成摘要与原始区间引用；工具配对和用户明确保留的事实不能删除。被动压缩改为后台制备、下一回合边界按 transcript 行号区间原位替换，压缩帧仍可由历史检索读回，移动的是访问指针而非事实。

**5.4 压缩段（现文）**：

> 压缩器把保留区、候选区、压缩区和不可压缩区作为显式结构。压缩帧保存摘要、证据和原始区间引用；读回走历史检索，不把压缩正文重新常驻。分片压缩只在被压区间自身装不下时启用，每片只处理自己的区间，避免一次压缩跨越多个事实源。

建议替换为（约 +90 字；若严格控字数，可只保留前半句异步描述）：

> 压缩器把保留区、候选区、压缩区和不可压缩区作为显式结构。被动路径在回合收尾按软线登记，后台只读制备摘要，下一回合边界再原子兑换：按制备时刻的 transcript 行号锚定区间，只替换该区间，增长尾部原样保留；版本不符则丢弃，显式压缩与串行兜底优先。压缩帧保存摘要、证据和原始区间引用，读回走历史检索，不把压缩正文重新常驻。分片压缩只在被压区间自身装不下时启用，每片只处理自己的区间，避免一次压缩跨越多个事实源。

**图 4-6 是否要改**：四区边界与时序无关，可以不改。若希望图上体现异步，只在现有图上加一条虚线注记即可（不新增图）：`make_figures_ext.py` 的 `fig_4_6_compaction()`（第 209 行起）中，在「折出并推帧（CompactStack）」旁加 `后台 Phase A 制备 → 下一回合边界兑换` 一行小字。

---

## 4.5 资料 C：记忆系统 v2（方案 E++）论文回填总览（2026-12-25 新增）

原论文及开题报告（[`2026-09-14-seelex-thesis-proposal-v3.md`](../research/2026-09-14-seelex-thesis-proposal-v3.md)）中关于「无跨会话长期记忆」或早期离线 Dream 构想的表述已由 **Memory System v2（方案 E++）** 正式取代。完整成稿素材、8 组数学公式推导与 4 组实验数据表见 [`memory-v2-thesis-chapter.md`](memory-v2-thesis-chapter.md)，核心结论摘录如下：

1. **核心动机**：离线 Dream 在数小时后冷扫历史导致 Prompt KV-Cache 命中率为 0%（输入成本放大 $10\times$）；外部向量库每轮动态 RAG 破坏前缀稳定性且增加运维负担。Seelex 采用独立常驻进程 `seelex-memoryd` + `seelex-hub` 调度，在回合结束 3 分钟无交互（5 分钟热窗内）透传只读 `ReplayHistory` 快照做无状态前缀重放，主会话 `prefix_key` 零失效。
2. **数学与算法模型**：EDF×$c\mu$ 项目串行优先队列 + AoI 队内合并 + Little's Law 并发槽；并半格 `left_cursors` 单调水位；2-adic 梅森素数（$2^{61}-1$）64-bit 位图区间索引；Stern-Brocot 有理序键；32 字节 16×`uint16` b-bit MinHash（L1 `OpAdd` 与 L2 单 FIFO 统一判重）；ACT-R 幂律冷归档；自动压实空间界 $R \ge \max(64, \lceil 2.5 \cdot \max(N,1) \rceil)$ + `MaxRefsPerEntry=32` + stat 校验 64-scope LRU 读缓存。
3. **量化实验证据**：
   - **54 场景压测重构**：`l2_fifo_flood_200` 膨胀 **200.0× → 2.0×**、磁盘 **493.9 KB → 4.0 KB (-99.2%)**；`scale_200_heavy_revise_3x` TotalAlloc **4.2×–7.0× ↓**、查询 P50 **12.0ms → <1ms**；L1 近重复对 **-98.1%**。
   - **`pprof` 零分配调优**：`DyadicRangeSearch` **12.2× 提速**（allocs -87%），`MinHashDedupe` **5.7× 提速**且 **0 B / 0 allocs/op**。
   - **116 用例离线评估**：**110/116 PASS**，**0 Dot 管辖违规**，**0 SecretGuard 凭证泄漏**，**100% 字节级无损回滚**。
   - **真实 API LoCoMo 与 9 系统 SOTA 对比**：`deepseek-chat` Round 1 **76.7%**（30 QA，P50 5.6ms）→ Round 2 显式主语/绝对日期修复后 **92.9%**（13/14 QA，遇 402 余额上限中止，P50 5.1ms），详见 [`docs/research/memory-sota-comparison-2026.md`](../research/memory-sota-comparison-2026.md)。

---

## 5. 必须一起改的图源（否则图文互相矛盾）

论文里有两张图仍画着旧模型，属于「机制讲解」的硬伤；只改正文不改图，评审对照图会直接看出矛盾。

### 5.1 图 4-9「固定编排结构」（`docs/thesis/make_figures.py`，第 440–500 行）

现状：左侧卡片标题是「teammate（团队成员）」，右侧是「subagent（子代理）」，并写着：

- teammate：插件集合 / 权限路由组 × 位值 / 执行政策与回合上限 / 独立 worktree；
- subagent：`fork_subagents` 按条派发 / 继承父会话装配 / 无独立 worktree。

这与「唯一执行单元」直接冲突。建议改成两张并列卡片（不新增图）：

- 左：**Subagent · bound** —— 绑定 WorkItem；独立会话 + 独立 worktree；Profile 快照（提示词 / 插件 / 沙箱 / 预算）；验收后合并并释放工作树。
- 右：**Subagent · ephemeral** —— 临时派发；不绑定计划；同样跨进程、同样独立上下文；跑完即清。

底部「对 plan-act 的改进」可保留。

### 5.2 图 5-3「团队编排与看板投影链路」（`make_figures_ext.py`，第 543 行起）

需要改的字符串（逐处）：

| 行 | 现文 | 改为 |
|---|---|---|
| 563 | `team_plan /\nteam_work` | `goal_plan /\ngoal_work` |
| 568 | `team_dispatch\n立即返回句柄` | `subagent_dispatch\n立即返回句柄` |
| 573 | `teammate：成员会话 + 工作树` | `subagent（bound）：会话 + 工作树` |
| 577 | `工具调用逐次上报：teammate.tool.* 事件` | `工具调用逐次上报：subagent.tool.* 事件` |
| 595–596 | `team_accept` / `team_fail` / `team_retire` / `team_close` | `subagent_accept` / `subagent_fail` / `subagent_recover` / `goal_close` |

标题与副标题建议同步：`团队编排与看板投影链路` → `目标编排与看板投影链路`；`顺序事实归计划，执行事实归作业面` 保留。

### 5.3 图 4-5「记忆与工具集的纪元法」（`make_figures_ext.py`，第 178–180 行）

`可用: bash, read_file, team_dispatch` / `本纪元新增: team_dispatch` → 把 `team_dispatch` 改为 `subagent_dispatch`。

---

## 6. 「更新原因」的建议写法（可直接用作脚注或修订说明）

> 本次为修正性更新，不新增章节、段落与图表编号。更新原因有三：其一，前端完成 Narabe-uta 排版改版，原图 5-1、图 5-2 的界面与当前产品不一致；其二，编排模型已从「Goal 与 Teamwork 并列」收敛为「Goal 吸收计划与派发、Subagent 为唯一执行单元」，原图 4-9、图 5-3 与 4.5、5.6 的措辞落后于实现；其三，被动上下文压缩已由回合内串行改为后台制备、下一回合边界按行号区间原位替换，原 4.3、5.4 未反映该时序。上述更新只替换图片与等价段落，论证结构、章节与结论不变。

若要求更短：**「因前端改版与 Goal/压缩两处机制收敛，图 5-1、5-2、4-9、5-3 及 4.3、4.5、5.4、5.6 的等价描述同步修正；不新增章节与段落。」**

---

## 7. 本次 goal_plan 演示的实测证据

演示仓库：`G:\Program\go\seelex-demo`（独立 git 仓库，仅 `README.md` 与 `docs/nodes.md`，未改动任何真实项目）。
演示会话：`s-a35f6395638f4ba5`，项目 `seelex-demo`。

### 7.1 计划与结果（来自会话落盘 `metadata/teamwork.json`）

```json
{
  "team_id": "demo-paper",
  "members": [
    {"role": "reader-a", "tools_policy": "readonly", "plugins": ["default"]},
    {"role": "reader-b", "tools_policy": "readonly", "plugins": ["default"]}
  ],
  "milestones": [
    {"id": "m1", "name": "取证", "status": "done"},
    {"id": "m2", "name": "汇总", "status": "done"}
  ],
  "work_items": [
    {"id": "wi-root", "milestone": "m1", "role": "reader-a", "status": "done"},
    {"id": "wi-list", "milestone": "m1", "role": "reader-b", "status": "done"},
    {"id": "wi-sum",  "milestone": "m2", "role": "reader-a", "status": "done"}
  ]
}
```

时间线（GUI「编排时间线」原样，共 7 步）：

| 步骤 | 工具 | 结果 |
|---|---|---|
| 1 | `goal_begin` | g-1「论文演示：里程碑与子代理派发」，4 条完成条件 |
| 2 | `goal_plan` | `team_id=demo-paper`；reader-a / reader-b（readonly）；m1 取证 → m2 汇总（depends_on m1） |
| 3 | `goal_work(m1)` | 排 wi-root（reader-a）、wi-list（reader-b），无依赖 |
| 4 | `subagent_dispatch ×2` | `bteam-1` / `bteam-2` 并行派发；均终态 → `subagent_accept` 销项 |
| 5 | `goal_milestone(m1)` | 写入取证结论 |
| 6 | `goal_work(m2) → subagent_dispatch → subagent_accept → goal_milestone(m2)` | wi-sum 产出恰好三行并验收 |
| 7 | `goal_close → goal_done` | 回收 6 条执行绑定并封板 → 目标 completed |

### 7.2 只读纪律（可直接引用）

- `git status --porcelain` 为空；
- `git log -1` 仍为 `bd03268 init demo workspace`；
- `git worktree list` 只剩主工作区，派发用的 worktree 已随验收/关计划回收。

### 7.3 一处需要如实记录的观察

`reader-a` 的 Profile 是 `tools_policy=readonly`、`plugins=default`。它的插件装配页显示「工具面 69/69」（含 `bash` / `write_file`），但它**未能执行** `bash git rev-parse --show-toplevel`，改用 `read_file(".git")` 读到 `gitdir` 指针完成取证。主代理随后用自己的只读命令交叉校验，结论一致。

这说明：**目录可见性 ≠ 执行许可**。论文若写「工具面按权限面与插件集合交集收窄」，与本次实拍不符；建议采用第 3.4 节的改法，或明确写成「工具目录按插件集合装配，执行网关按只读策略拒绝写与命令」。

---

## 8. 复现步骤（供作者或复核者使用）

```powershell
# 1) 启动开发版 GUI（cwd 必须是 dist/seelex-gui-dev）
cd G:\Program\go\seelex\dist\seelex-gui-dev
.\seelex-gui.exe

# 2) 新建项目会话，指向隔离演示仓库
#    + → 新建项目 / 项目会话 → 选择文件夹 G:\Program\go\seelex-demo → 创建 1 个项目 → 选中

# 3) 发送演示任务（原文见 docs/2026-11-26-thesis-update-materials/prompt-demo.txt）
#    六个步骤：goal_begin → goal_plan → goal_work(m1) → subagent_dispatch×2
#    → subagent_accept → goal_work(m2) → subagent_accept → goal_close → goal_done

# 4) 截图（1920×1080，整窗）
powershell -ExecutionPolicy Bypass -File _tmp/capture-seelex.ps1 -Out <输出路径>
```

> 本仓库的 `_tmp/capture-seelex.ps1` 是本次用的临时抓图脚本，未入库；论文构建不依赖它。

---

## 9. 不要写进论文的内容（边界）

1. **「前端改版是机制变更」**：Narabe-uta 只改展示层（排版、色板、二级页语法），不改 DTO、事件与判据；不要把它写成产品能力升级。
2. **「readonly 会从工具目录移除命令」**：本次实测相反，见 7.3。
3. **「异步压缩的 52/54/55ms 是真实模型读数」**：那是 fake 摘要的兑换链路基线（`docs/test/2026-11-17-compaction-async-baseline.md`），真实 LLM 的 prepare 段是秒级到几十秒；论文若要写读数，必须注明口径。
4. **目标未收口时的自动续跑**：本次演示中，声明完 g-2 后系统按「目标未收口」连续生成继续输入（第 5/6/8 轮），这是目标续跑机制的真实行为，但**不适合作为机制优点写进论文**；它说明「收口是人的决定」，写进「不足与后续工作」更合适。
5. **不要把 g-2 的「只声明不派发」当成目标能力**：它只是为了留面板截图，最终通过 `goal_done` 出栈；计划骨架留在面板上是显示层的退场语义，不是新契约。

---

## 10. 文件与证据索引

| 类型 | 路径 |
|---|---|
| 截图 | `docs/2026-11-26-thesis-update-materials/shots/00..05-*.png` |
| 演示提示词 | `docs/2026-11-26-thesis-update-materials/prompt-demo.txt` |
| Goal 吸收 Teamwork 设计 | `docs/2026-11-23-teammate2subagent-refactor/plan.md`（§0 裁决、§1.2 不变式、§3 缺陷 D1–D20） |
| 第一版设计门禁（被取代，缺陷编号仍有效） | `docs/2026-11-23-teamwork-subagent-unification/plan.md` |
| 前端改版方案 | `docs/2026-11-25-narabe-uta-frontend-redesign/plan.md` |
| 异步压缩基线 | `docs/test/2026-11-17-compaction-async-baseline.md` |
| 记忆系统 v2（方案 E++）论文回填章节与实验表 | [`memory-v2-thesis-chapter.md`](memory-v2-thesis-chapter.md) |
| 记忆系统 v2（方案 E++）权威架构文档 | [`docs/arch/memory-system-v2.md`](../arch/memory-system-v2.md) |
| 2026 九大 Agent 记忆系统 SOTA 横向对比 | [`docs/research/memory-sota-comparison-2026.md`](../research/memory-sota-comparison-2026.md) |
| 实现提交 | `1018d1db`（工具改名）、`a3cb8fff` / `9cba89e9`（前端）、`d1aa36ab`（异步压缩）、`440ddaa6` / `a86e7545`（Memory v2 方案 E++） |
| 论文图源 | `docs/thesis/make_figures.py`、`docs/thesis/make_figures_ext.py` |
