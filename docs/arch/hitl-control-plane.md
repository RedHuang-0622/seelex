# HITL 控制面：让人用最少注意力掌控最全面的信息（目标设计）

> 状态：**目标设计（target design），未改代码。**
> 定位：Seelex 的「人在环」从"弹窗点同意"升级为**控制面**——决定在哪、看什么、怎么撤、怎么复用。
> 上游输入：`docs/research/2026-11-01-super-agent-vs-seelex.md`（super-agent 对照）、`docs/research/approve-research.md`（审批节点选型）、`docs/arch/agent-permission-subjects.md`（权限判定）。
> 外部锚点：2026 年 HITL 事实标准是 **propose-then-commit**（提案落durable store + 幂等键 + 结构化元数据：意图/数据血缘/触及权限/影响面/回滚方案；正 ack 才提交；执行后回读验证副作用真的发生）；公认失败模式是**橡皮章审批**（rubber-stamp），缓解手段是挑战式复核与证据前置。

---

## 0. 三句话结论

1. **人的注意力不是越少越好，而是"每单位注意力换来的控制力"越大越好。** super-agent 优化的是"少占注意力"，Seelex 该优化的是**注意力收益率**：不打搅的地方彻底不打搅，一旦打搅就必须给出足以让他一句话拍板的全部信息。
2. **黑盒不是模型的问题，是缺四样东西**：看得见（可见）、说得清（可解）、撤得回（可逆）、查得到（可复现）。今天 Seelex 的审批只有"一句话 + 三档风险 + 一坨预览"，四样全缺或半缺。
3. **落地顺序必须是「先能撤，再放权」**：可逆点（checkpoint）与决策账本（ledger）比"更聪明的自动化"优先。没有可逆，主动就是负债；没有账本，人的判断无法沉淀成策略，只能被反复打扰。

---

## 1. 问题定义：自动化为什么是黑盒

| 不可信 | 具体表现（Seelex 今天） | 后果 |
|---|---|---|
| **不可见** | 派出去的子代理/作业在跑什么，只有轮询 `bg_manage(op=observe)` 或翻对话才知道 | 人无法判断"现在该不该介入" |
| **不可解** | agent 的叙述（"已修复""应该没问题"）与事实（探针读数、退出码、diff）在同一个语言面上，没有区分 | 人只能凭语气判断可信度 |
| **不可逆** | 批准后改动落在主工作区；worktree 能整体丢弃，但没有"回到批准前"的语义 | 一次误批 = 一次事故 |
| **不可复现** | 决策上下文（当时看到什么）不进任何账本；会话重开会丢 | 事后无法回答"谁在什么信息下拍的板" |

**注意力成本模型（这是设计的判据，不是修辞）**：

```
注意力收益率 = 这次介入避免/修正的损失 ÷ (读到信息的时间 × 认知负担)
```

三个反方向的力：
- **件数**：一天问 30 次 → 人开始盲批（rubber-stamp），收益率趋近 0；
- **单价**：每次要读 500 字报告 → 单次成本高，人会拖；
- **不可逆**：没有撤销 → 每次都必须读满，无法用"先放行，错了再退"交换速度。

所以设计目标是三条同时成立：**件数少（分级）、单价低（一卡决策）、可撤销（checkpoint）**。

---

## 2. 现状盘点（每条都能在仓库里点开）

| 面 | 今天有什么 | 锚点 |
|---|---|---|
| 审批契约 | `ApprovalRequest{ID, SessionID, Question, Options[], Risk(low/medium/high), ToolName, Preview, Timeout, PermissionRequest}` | `contract/approval.go` |
| 审批 broker | 会话归属的待批集合、`Resolve`/`ResolveAllFor`（按会话结案，不跨会话放行）、超时、会话级「全权」自动放行 | `backend/limit/approval/broker.go` |
| 会话面 | `awaiting_approval` 是**会话状态**，进目录与快照；待批按 sid 分格补放 | `application/assembly/service_interaction.go`、`application/assembly/integration/approval_session_ownership_test.go` |
| 前端 | 审批弹层（选项按钮）+ 风险中文标签（low/medium/high = **操作风险**，不是思考强度）+ 权限档位板 | `gui/frontend/dist/app.js`（interaction modal）、`interaction-risk.js`、`permission-tier.js`、`role-permission-board.js` |
| 变更面 | 工作区更改视图：**只有状态字符/路径/统计，明确不含 diff 与文件内容** | `contract/dto/gitchanges.go`、`gui/frontend/dist/workspace-changes.js` 头注 |
| 证据面 | 「打开待审阅文件」= 只带路径的召唤，字节走既有读盘通道（有 containment） | `contract/dto/review_request.go`、`gui/frontend/dist/review-request.js` |
| 作业面 | 派发只回执、`observe` 不消费、`fetch` 消费式、句柄自带来源；`BatchID` 盖印章 | `backend/tool/registry/job_contract.go` |
| 看板 | 派生投影（`worktable.jsonl`/`teamwork.jsonl`/`BOARD.md`）只读、可 grep | `docs/arch/seelex-project-board.md` |
| 权限 | 主体 × 路由组 × 位 + 档位；越权折回宿主会话 | `docs/arch/agent-permission-subjects.md` |

**缺口（对照 propose-then-commit 的六项元数据）**：

| 应带 | 今天 | 缺口性质 |
|---|---|---|
| 意图（为什么要做这件事） | `Question` 是工具视角（"允许执行 bash？"） | **缺** |
| 数据血缘（依据哪条输入/哪个文件/哪次读数） | 只在对话里 | **缺** |
| 触及的权限与范围 | `ToolName` + 权限组隐含 | 半缺（未显式列给用户） |
| 影响面 / 最坏情况 | 3 档 `Risk` 标签 | **缺** |
| 回滚方案 | 无 | **缺** |
| 幂等键 | 作业有 `BatchID`，审批没有幂等语义 | 半缺 |
| 执行后回读验证 | 工具自己的返回值（不是独立回读） | **缺** |
| 证据（diff / 命令 / 探针读数） | `Preview` 一坨文本；无统一 diff 面 | **缺** |

结论：**今天的审批面是"工具调用许可"，不是"决策点"**。人看到的是"要不要允许某工具"，而不是"这件事该不该这么做、做完会怎样、做错了怎么退"。

---

## 3. 设计：HITL 控制面（五件套 + 一个分级器）

### 3.1 三个不变式（先立规矩）

- **I1 一屏一决**：任何需要人的判断，呈现为**一张可决策卡片**（决策点 + 证据 + 影响面 + 可逆性 + 选项），不是日志流里的一个问题。判定：卡片不展开也能拍板（默认视图即够用），展开两步内可达任何细节。
- **I2 无证据不请求**：请求拍板必须自带证据与影响面；凑不齐就**不许开审批**（要么降级为"先记录后回报"，要么缩范围重试）。判定：契约层字段必填，缺项直接拒绝。
- **I3 批准即可逆**：凡被批准的写操作，必须先落一个**恢复点**；"撤不回"的动作自动升一级（前置审批 + 双人/延时确认）。判定：每条已批准操作都能一键回到批准前，且回滚本身有记录。

### 3.2 五件套

| 件 | 作用 | 落点（复用既有） | 与现状的关系 |
|---|---|---|---|
| **Proposal**（提案） | 把 `ApprovalRequest` 升级成结构化决策对象：`intent / lineage / touches{paths, commands, hosts, permissions} / blastRadius / reversibility / rollbackPlan / evidenceRefs / cost / idempotencyKey / expiresAt` | `contract/approval.go` 扩字段（契约先行）；broker 透传；前端卡片渲染 | **改造**，不新增第二套审批 |
| **Checkpoint**（可逆点） | 批准前自动立点：worktree 的 git ref（或 `stash`）+ 会话快照 revision 绑定；一键回滚 = 恢复工作树 + 把会话标脏重放 | `backend/tool/worktree`、会话快照（`Coordinator.PersistCurrentSession`） | **新增**；worktree 已经把"场地"隔好了，缺的是"时间的点" |
| **Ledger**（决策账本） | 只追加：`{decisionID, at, actor, proposalDigest, option, reason, outcome, rollbackOf?}`；可导出、可回放、可 grep | 新增 `application/decision`（append-only 账本，落 `<项目>/.seelex/decisions/`），看板派生一列只读 | **新增**；注意：**不是** `memory`（memory 是 agent 自己写的，账本是人的裁决） |
| **Guard**（越界即停） | 计划期声明写域（路径/命令/网络/预算），执行期比对；越界**不是拒一次调用**，而是暂停整个作业并升格为一个决策点 | 权限判定（已有位集）+ 作业面（已有 handle/印章） | **升级**：从"调用级拒绝"变成"作业级暂停 + 决策" |
| **Board**（决策面） | 看板派生一列「**待你拍板**」：一行 = 一个决策点；进去 = 卡片；再进去 = 证据与回放 | `docs/arch/seelex-project-board.md` 的派生投影法（jsonl + 人读件） | **新增**，零新存储（派生） |

### 3.3 分级器：不是"全前置审批"，也不是"全自动"

外部共识是三元阈值（置信度 × 影响面 × 可逆性）。落到 Seelex：

| 档 | 条件 | 人的动作 | 现有对应 |
|---|---|---|---|
| **自主** | 高置信 + 低影响 + **可逆** | 不看，事后在账本里可查 | 权限位集允许 + 项目内只读 |
| **追认（veto 窗口）** | 中影响 或 中置信，且可逆 | 不看，N 秒内可打断；超时**不自动执行**，转为"待拍板"（安全侧默认） | 新增：延时执行 |
| **前置审批** | 高影响 或 **不可逆** 或 低置信 | 必须一卡决策 | 现有 `ask_approve` + `awaiting_approval` |

关键工程点：**"不可逆"是一等属性**，不是风险评估的副产品。判定来源优先取客观事实（是否写主工作区、是否对外发消息/提交、是否删数据），取不到才让模型声明——声明必须进账本，事后可追责。

### 3.4 信息三档：对抗"黑盒"的最低成本手段

人看到的每一条结论都要自带来源标记，三种粒度：

| 档 | 含义 | 例 |
|---|---|---|
| **Fog**（推测） | 模型判断，尚无证据 | "大概是并发问题" |
| **Fact**（事实） | 工具返回值 / 文件内容 / 退出码 | "`go test` 退出码 1，3 个失败" |
| **Proof**（证据） | 可复现的读数或差异 | probe 读到的 DOM 盒 / 一段 unified diff / 一条可重跑命令 |

要求：**卡片上的每个论断必须标档**；前置审批类卡片的"影响面"必须是 Fact 或 Proof，不能是 Fog。这条几乎零成本（对现有输出打标），但直接把"自动化黑盒"变成"可核对的账"。

---

## 4. 与 super-agent 的关系（同构但不同目标）

| | super-agent（dsh） | Seelex HITL 控制面 |
|---|---|---|
| 目标函数 | 少占注意力（默认安静、observe 先试跑） | **注意力收益率**（安静到该安静处，打搅必给全信息） |
| 授权载体 | `Mandate`（不可变：范围/强度/策略版本） | Proposal 被批准后的产物 ≈ Mandate；**同一数据结构**，语义相反（一个给机器凭据，一个给人凭据） |
| 主动的默认 | observe（只记录不做） | **同一档**：未获策略允许的主动一律 observe，并进账本供人审查 |
| 不确定性 | Report 六态 + Attention 结构化提问 | 直接采用：六态作为卡片输入；Attention 即"待拍板"行 |
| 差异 | 人不在场也能跑 | **人始终在场**，只是不必盯着；出事能一句话退回 |

也就是说：super-agent 的 `Mandate/Report/Subscription` 在这里不是竞争关系，而是**同一批数据结构的两种用法**。Seelex 不需要"无人看守"，需要的是"有人看守但不需要盯"。

---

## 5. 分期（最小增量优先，每期都有可验收判据）

### H0 — 提案卡片（1–2 天量级，纯前端 + 契约扩字段）
- 扩 `contract.ApprovalRequest`：`Intent / Impact{paths, commands, hosts, permissions} / Reversibility / RollbackPlan / EvidenceRefs / IdempotencyKey`（**均必填或显式 `unknown`**，未知要标出来而不是留空）。
- 前端把弹层改成卡片：左证据（diff/命令/读数）、右选项（接受 / **缩小范围后接受** / 改为只读 / 回滚 / 停止）、底部来由（谁发起、依据哪条策略、超时后怎样——**超时默认不执行**）。
- **判据**：任何一次 `ask_approve` 卡片上都能回答四个问题（要做什么、依据什么、最坏怎样、怎么撤）；缺字段时契约拒绝，前端不得渲染"裸问题"。

### H1 — 证据面（diff 只读面）
- `WorkspaceChanges` 只给元数据（现状自述"不含 diff"）。新增**只读** diff 通道（按路径拉 unified diff，走既有 containment/敏感过滤/上限），审批卡片与 review chip 共用。
- **判据**：审批卡上的改动可以直接看到 diff，不需要先同意再去看文件。
- **落地（2026-11）**：`store/workspace/gitdiff.go` 的 `GitDiff(root, query)`（端口
  `contract/workspace_diff.go` 的 `WorkspaceDiffPort`，optional）+ `contract/dto/gitdiff.go`
  的 `WorkspaceDiffQuery/Result`（`Diffs[]/Filtered/Truncated/Origin`）；Bridge 一条
  `WorkspaceDiff`，前端一个渲染器 `gui/frontend/dist/diff-view.js`，两个落点：审批卡内联
  （`#interaction-diff`，路径来自 `boot/approval_diffpaths.go` 从工具参数认出、
  经 `Interaction.DiffPaths` 下发）与改动弹层（`#diff-modal`，review chip 的 Δ 入口）。
  `WorkspaceChangesResult` 字段**一个没改**（`contract/dto/gitchanges_metadata_test.go` 钉住
  字段表）。被既有过滤拦下的目标计入 `Filtered`（面板写"另有 N 条未展示"）；撞字节/行数
  上限置 `Truncated` 且裁剪点落行边界。

### H2 — 可逆点（先能撤，再放权）
- 批准前自动 `checkpoint`：worktree 落到一个 ref（或 stash 条目）+ 记住会话 revision；一键回滚 = 恢复工作树 + 会话标脏重放该轮。
- **判据**：一次误批后 10 秒内可回到批准前，且回滚本身进账本；`git status` 干净、会话可继续。

### H3 — 决策账本 + 「待你拍板」列
- 账本：只追加、可导出、可 grep；每条带 `proposalDigest`（当时看到什么）。
- 看板：派生「待你拍板」（零新存储），并按"最坏影响 × 不可逆"排序——**不是按时间**。
- **判据**：事后能回答"谁在什么信息下拍了什么板"，且能导出一份可审计清单。

### H4 — 分级与策略复用（让人越用越轻松）
- 分级器落地（自主 / 追认 / 前置），阈值初值取自 H3 的账本。
- **决策即资产**：账本里同类决策（同一 `touches` 形状 + 同一选项 + 同一理由）达到 N 次后，提示"可升为策略"，人一键确认后同类不再问。
- **判据**：连续两周，**打搅件数下降**而**误批率不上升**；盲批率（批准但未展开证据的比例）可测且低于阈值。

---

## 6. 反模式（明确不做）

1. **每一步都确认**（human-in-every-loop）：把注意力收益率打到 0，逼出盲批。确认只发生在"高影响 / 不可逆 / 低置信"。
2. **用更长的报告替代结构化事实**：报告越长，人越不看。卡片有字数预算（外部验证过单条消息 100 词量级的纪律），细节靠"两步可达"而不是"全量铺开"。
3. **把「全权」按钮当 HITL 的答案**：它等于放弃控制。真正的答案是可逆 + 账本 + 分级。
4. **让模型自己评估自己**：风险与可逆性优先用客观事实（是否写主工作区、是否对外、是否删除），模型声明只能作为补充并留痕。
5. **审批等待室只活在内存里**：Seelex 的待批随进程消失（进程死了这一轮也没了）。长期必须把"提案"落成 durable（重启后仍能看到"上次等我拍板的那件事"），否则"随时能接回"是假的。
6. **"太久了就自动作废"**：孤儿审批（盘上未结案、而开它的宿主已死）只能由**人**处置——作废（`orphan_dispose{void}`）或重新挂上（`orphan_dispose{reattach}`）。任何"开了 N 小时就作废"的代码路径都会让人的裁决变成默认值，而默认值不是裁决。落点见 `docs/2026-11-03-orphan-approval/README.md`。
7. **把孤儿处置口当裁决口的旁路**：开卡宿主还活着时 `orphan.dispose` 显式拒绝（提示走 `interaction.answer`）。否则"作废"就是绕过正常审批的后门——而它原本只为"没人能答的卡"存在。

---

## 7. 度量（控制面自己的 KPI）

| 指标 | 定义 | 健康方向 |
|---|---|---|
| 打搅密度 | 每 100 次工具调用触发的决策点数 | 下降 |
| 单价 | 一张卡片从出现到拍板的中位时间 + 阅读字数 | 下降 |
| **盲批率** | 批准但未展开证据的比例 | **必须可测，且低于阈值**（这是 HITL 是否真在"环里"的唯一硬指标） |
| 介入收益率 | 介入避免/修正的损失 ÷ 人花的时间 | 上升 |
| 误批率 | 批准后被回滚或被人撤销的比例 | 下降 |
| 决策重复率 | 同一形状的决策被反复问的次数 | 下降（= 策略沉淀有效） |
| 回滚成功率 / MTTR | 回滚成功次数 / 平均恢复时间 | 上升 / 下降 |

---

## 8. 未确认 / 待拍板

- **提案持久化的边界**：Seelex 的审批绑在一次活跃工具调用上，进程退出即失效。要不要把"未拍板的提案"做成可续的状态（重启后仍在、点一下继续）？这是 H4 之后的一件大事，涉及 run 的可恢复性，不只是审批。
- **"追认 + veto 窗口"是否要**：它省注意力但引入"人可能没看见"的风险；建议只在**可逆**动作上开，且超时默认不执行。
- **双人确认**是否需要（对外发布、删除数据、权限变更）：个人 harness 场景可能过度，但对"团队身份对外发言"这类动作值得单列。
- **账本放哪**：`<项目>/.seelex/decisions/` 与 `memory` 并列，还是并入看板投影？建议前者（append-only 事实）→ 后者（派生视图），与 `seelex-project-board.md` 的分名分责一致。
