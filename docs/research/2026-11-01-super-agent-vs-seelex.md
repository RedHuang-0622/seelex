# Super-agent 调研 × Seelex 对照与拓展路径

> 调研日期：2026-11-01
> 外部对象：DeepSeek Harness 团队《Super-agent 设计探索：迈向更自主的 Agent 系统》（2026-10-31 发布）
> 与其配套开源原型 [`deepseek-ai/dsh-superagent-prototype`](https://github.com/deepseek-ai/dsh-superagent-prototype)（MIT，研究原型，非正式产品）
> 取证方式：原型仓库 `docs/000–008`（约 150 KB，已逐篇读取）+ `prompts/*`（15 份）+ 中文一手报道与三篇独立评论；Seelex 侧为本人仓库代码与 `docs/arch/*`
> 性质：调研 + 架构对照 + 拓展路线（**未改代码**）。凡"已具备"必须在 Seelex 仓库里点得开。

---

## 0. 三句话结论

1. **Super-agent 不是"更聪明的 Agent"，是"把会话从用户眼前拿走的运行时"**：四个特征（连续 / 高效 / 主动 / 持久）只是验收面，真正的落点是五个模块（双层架构、事件驱动、面向人的交互、存算分离、Watchdog）——它把调度、缓存、存算分离、看门狗这些计算机系统老概念搬进 Agent。

2. **Seelex 与它的共同点不在"都是 Agent"，而在"骨架同构"**：Seelex 的 `leader + teammate`（团队作业面）、`jobs` 消费式作业句柄、一 worktree 一会话的场地隔离、Snapshot/Event 投影、会话 JSON 持久化、goal 轮边界续跑——这些**正好是 super-agent 双层架构与持久层的中段**。两者差的不是执行内核，而是**入口层（Source / Trigger / Channel）**与**授权层（Mandate）**，以及**常驻自愈**。

3. **拓展方向不是"再加功能"，而是"把内核接上一个头和一个尾巴"**：头 = 事件源与准入（把"人开一个会话"换成"环境产生一个 Trigger"），尾巴 = 交付与静默（把"渲染一段回答"换成"在正确的渠道说最少的话"）。而在做这件事之前必须先做一个产品分流决定：Seelex 现有形态是**人的工作台**（看板、审批、可视化，注意力成本高但可控），super-agent 是**常驻同事**（静默、主动、少打扰）。两者可共用同一个运行时，但不能共用同一套界面哲学。

---

## 1. Super-agent 是什么（一手口径）

### 1.1 它想解决的具体问题

Agent 以**单个 Session** 为基本单位，Session 之间互不相通。于是：

- 单任务上限取决于模型能力；
- **多任务上限取决于人的注意力**——团队实测观察，一个人通常只能同时跟进 **3–5 个活跃 Session**。

典型失控场景（原型文档举的就是这个）：先在 IM 群里定了方案 A，后来在 GitHub PR 评论里改成方案 B。这两条信息落在两个会话里，得人自己去搬上下文。

原型给出的解法是：让 Agent 不再是"一次手动会话"，而是**跨会话保持上下文、同时推进多件事且互不干扰的连续实体**。

### 1.2 四个特征（验收面）

| 特征 | 含义 | 反面（它要治的病） |
|---|---|---|
| 连续 | 在 IM、GitHub 评论等熟悉界面交互，**始终只有一个 Agent** | 人要在窗口间搬运上下文 |
| 高效 | 新指令不必等上一个任务做完 | 长任务挡住新消息（ReAct 串行） |
| 主动 | 持续观察环境事件，值得做的自己推进，不需要时**保持安静** | 每条都要人写提示词 |
| 持久 | 长期在线、直连真实工作环境、异常自愈 | 关窗即停、挂了要人重启 |

### 1.3 五个模块（实现面）

| # | 模块 | 机制要点（来自 `docs/007-architecture.md`） |
|---|---|---|
| 1 | **双层架构** | 常驻 `Router`（主 Session，轻量模型，小工具集，甚至可不配 Bash）只分派；`Worker`（执行 Session，`worker-<ticket-id>`，最强模型，满工具）只干活，不直接对外说话，结果由 Router 统一回复。**Router 管连续性，Worker 管吞吐** |
| 2 | **事件驱动** | 一切输入是 `Trigger`：群聊消息、PR 评论、CI 结果。两级过滤——程序层 Fast Path（来源/白名单/群组，确定性筛掉噪音）+ 语义层 Slow Path（模型按策略研判）。**主动候选有 observe（默认，只记录"本来会做什么"，不动手）/ auto 三档准入** |
| 3 | **面向人的交互** | 确认一次、干活时闭嘴、有结果或需要拍板才说话；IM 里短（验证过单条不超过 100 词），GitHub/邮件写结构化长文；问人**一次只问一个结构化问题** |
| 4 | **计算 / 状态 / 环境分离** | 计算进无状态容器，会话状态进数据库，代码与凭据留在原处，设备上只装轻量 daemon 执行命令（BYOM：Bring Your Own Machine）——于是 Agent 不受单台电脑开关机影响 |
| 5 | **Watchdog** | 外部看门狗负责长期运行中的异常恢复；重启后 Source 从 git 历史 / webhook offset 恢复读位，**不重放事件** |

### 1.4 领域模型：抽象是"授权"，不是"任务+工具+记忆"

这是它最容易被读错、也最值得抄的一点。十个概念里，四个是核心：

| 概念 | 一句话 | 关键纪律 |
|---|---|---|
| `Source` | 事件流（kind + 实例配置） | 自己持读位与 bot 身份；**重启不重放**；进域前就丢掉 bot 自己的消息 |
| `Trigger` | 一条不可变事件 | 同一条 Trigger 接受两次只创建一张工单（幂等单元） |
| `Thread` | 时间序的 Trigger 线；同一 Thread 上一次只跑一个 Eval | 给 Eval 一致视图；可以有多张工单 |
| `Eval` | 对一批 Trigger 的研判（Gate 确定性准入 + Assessment 模型研判） | **无状态**：不持有队列、定时器、轮询状态；"等外部事件"被建模成普通 Source |
| `Mandate` | 一次 accept 授予的东西：策略版本、范围、强度、匹配规则、发送者身份 | **不可变**；范围变宽 = 新工单；只有人的 stop 能撤回 |
| `Ticket` | 一个被授权的工作单元 | 只有 Eval 能建；自己定义状态，不跟随执行器 |
| `Assignment` | 工单与一个执行器实例的绑定 | 工单可多次派工；执行器在领域之外，靠 Assignment 进来 |
| `Subscription` | 工单与 Thread 的多对多订阅 | 相关消息**扇出**成上下文直达执行器，**绕开 Eval 但不放大授权** |

两条反直觉但很硬的取舍：

- **等待不建模成调度状态，建模成 Source**。所以 Eval 无状态、可随时重启，没有"等待中/已撤销"这类状态；
- **上下文投递与授权判定彻底分开**。订阅扇出只加证据、不加权限；越界请求由 Worker 交回 Router，而不是自我升级（这条直接防"修个 bug 悄悄变成多文件重构"）。

### 1.5 它自己的数字（初步实验，非正式基准）

| 指标 | 双层架构 | 对照（带 Subagent 工具的单会话） |
|---|---|---|
| 任务完成时间 p50 / p95 | **12.4 / 15.7 分钟** | — / **29.5 分钟** |
| 读缓存 token | 2323 万 | 605 万（**3–4 倍成本**） |
| 去掉"订阅直通" | Router 决策 +30%、token +37% | — |
| Router 批处理 | 单决定推理 6.4s → **1.6s** | — |

工程细节：Worker 的 shell 超过 **5 秒**自动转后台作业（这样新消息能在下一步被接住），**30 分钟**硬上限杀作业；工单目录用 `git worktree` 建（"独立目录 ≠ 独立仓库"，要配 prepare 命令）；并发用"worker 槽位"，并**额外留一个槽位给真人的消息/状态查询**——新活儿不能挤掉人。

### 1.6 外部批评（不能只看官方口径）

- **"主动性"先是一道授权题**：谁的消息能启动任务？群聊讨论算请求还是背景？一条评论能让 Agent 改代码，是否也能让它对外发消息？原型的答案是"默认不接、observe 先试跑"——这是克制，不是能力。
- **状态与授权不能只留在会话记忆里**：所以 Mandate 是数据结构、Policy 有版本。
- **执行安全是开放问题**：部署文档自己承认执行预设拥有**操作系统用户级**权限，"仅靠系统账户包装不能实现进程隔离"；提示词注入、凭据泄露、跨设备控制仍开放。
- **成本账**：3–4 倍 token 意味着目前只在高价值任务上算得过来；实验基于合成负载与简化环境。
- **一个横向观察**（外部测评）："什么都能干"的 super-agent 品类，**演示比无人值守生产更亮眼**；真正可靠的是窄而具体的编码/研究/客服 Agent。

---

## 2. Seelex 现状盘点（按同一维度，带锚点）

| 维度 | Seelex 今天有什么 | 锚点 |
|---|---|---|
| 双层编排 | `team_plan`（里程碑 + Work Item DAG）→ `team_dispatch` → teammate（一角色一 teammate，一会话一 worktree）；leader 只管派活与验收 | `docs/arch/teamwork-leader-worker-architecture.md` §4.2/§4.6 + `team_*` 工具面 |
| 作业面 | `bash_bg` / `read_batch` / `fork_subagents` → `handle` → `bg_manage(observe/fetch/kill/done)`；**派发只回执、取回是消费式、observe 不消费、句柄自带来源** | `backend/tool/registry/job_contract.go`；`docs/research/2026-10-28-seelex-vs-peer-harnesses.md` §3.3 |
| 场地隔离 | 每个 teammate 绑 git worktree；`team_close` 统一回收作业 → 释放 worktree → 清会话内容 | 同上 §4.4；`backend/tool/worktree` |
| 会话持久化 | sessions-json（v8）+ 冷/热恢复 + 会话分叉；Snapshot/Event 投影 | `docs/arch/README.md`「会话数据流」 |
| 权限 | 主体（root/sub/emp_ro/emp_rw）× 路由组 × 位 + 档位阶梯；越权折回宿主会话审批 | `docs/arch/agent-permission-subjects.md`；`permission-assembly.md` |
| 主动（时间） | 定时任务：创建/编辑/跳过，到点投递成**新会话**并提交 | `application/admin/scheduler`（README：`run.go` = 到点装配任务并提交） |
| 主动（回合） | goal 未收口 → **轮边界自动续跑**（推进型/重试型两类，上限与退避只作用于重试型） | `docs/arch/goal-auto-continue.md`（已施工） |
| 记忆 | `memory_write/read/search`（project / global 双作用域，append-only 账本） | 本会话工具面 + `.seelex/memory/` |
| 可观测 | 项目看板派生投影（`worktable.jsonl` / `teamwork.jsonl` / `BOARD.md`）+ 会话渲染探针 | `docs/arch/seelex-project-board.md` |
| 远端执行 | 六个内置工具**同名双执行面**（本机 / SSH），回执里显式上报 `execution_surface` 与 `env` | `docs/arch/ssh-tool-transport.md` |
| 入口 | TUI / Wails GUI / headless RPC / 诊断台 | `gui/`、`tui/`、`headless/` |
| 事件源 | **只有人**（+ 定时器）。没有 IM / GitHub / CI / 邮件 / webhook 任何外部事件源 | 全仓检索无对应实现 |
| 沙箱 / 预算 | 无 OS 级沙箱；有 effort 档位约束循环数，无 token/金额硬顶 | `docs/research/2026-10-28-seelex-vs-peer-harnesses.md` §4（差距 1、3） |

---

## 3. 共同之处：骨架同构，位置不同

### 3.1 逐条对照（super-agent 五模块 × Seelex）

| Super-agent 模块 | Seelex 对应物 | 判定 |
|---|---|---|
| ① Router 只分派 / Worker 只干活 | `team_*`：leader 派活不干活（工具面被收窄），teammate 领活干活、干完回执 | **已具备**（形态几乎同构，差别是 Seelex 的 leader 还兼"跟人对话"） |
| ① Worker 上下文隔离 + 独立场地 | 一会话一 worktree + `emp_<role>` 主体 | **已具备** |
| ① Router 用轻模型 / Worker 用强模型 | 账号池按 agent/subagent/goalplan 角色分流 | **已具备**（角色化账号池是 Seelex 的加分项） |
| ② 事件驱动输入 | 只有"人输入"与"定时器" | **缺**（见 §4 第 1 层） |
| ② 两级过滤（程序层 + 语义层） | 无（`ask_approve` 是执行期审批，不是准入研判） | **缺** |
| ② 幂等（一个 Trigger 只建一张工单） | 作业有 `BatchID` 盖印章、team work item 有 id；但**没有事件级去重** | **部分**（机制齐、语义缺） |
| ③ 面向人的交互：少说、结构化提问 | 有 GUI 对话/审批/看板；但输出是"回答式"，无"静默预算" | **反向**（Seelex 偏多说话） |
| ③ 异步不阻塞、长命令转后台 | shell 转后台（`bash_bg`）+ 作业终态唤醒回合 | **已具备**（甚至更细：消费式取回） |
| ④ 计算/状态/环境分离 | 有会话状态持久化、有远端执行面；但**进程与桌面绑定**，关掉 GUI 即停 | **部分**（`docs/arch/remote-agent-node-feasibility.md` 已指路） |
| ⑤ Watchdog 自愈 | 有冷恢复、`team_recover`、重试与退避、连断诊断；无外部看门狗 | **部分** |
| — 授权（Mandate / Policy 版本） | 有权限向量与审批档位；**没有"这次工作凭什么可以做、能做多远"的不可变凭据** | **缺**（最值得补的一条） |
| — 订阅直通（扇出加证据不加权限） | 无（teammate 之间靠 leader 组织；`team_message` 是点对点） | **缺** |
| — 面板只显示等人项 | 有看板 + goal 面板 + 待办；但**所有状态都可见**（注意力成本高） | **反向** |

### 3.2 三条更本质的共同点

1. **两者都把"会话"从用户面前拿走。** Seelex 的做法是"人只面对 leader"，super-agent 的做法是"人只面对 Router"。连理由都一样：单 Session 串行 + 多会话记忆负担 = 人的注意力成为瓶颈。
2. **两者都用"作业句柄 + 上下文隔离 + 场地隔离"解决并发。** Seelex：`handle` + 会话/worktree 双绑定；super-agent：`Assignment` + `worker-<ticket-id>` 会话 + worktree 目录。连"派发只回执、结果要另取"这种反直觉设计都一致。
3. **两者都把"失败"当接口而不是日志。** Seelex 有作业状态机、`team_fail` 保留现场与记忆、`team_recover` 重派；super-agent 有 Report 六态（progress/waiting/ready/blocked/failed/dropped）与"失败即交接给人"。

**一句话**：super-agent 是 Seelex **已经长出来的那截中段**（编排 + 作业 + 隔离 + 持久）**加上一个头（事件源）、一个尾巴（交付/静默）和一张证（授权）**。

---

## 4. 差距按层拆（这才是拓展清单）

| 层 | 差距 | 为什么它挡路 | Seelex 现有可复用的东西 |
|---|---|---|---|
| **入口层** | 没有 `Source / Trigger / Channel` | 没有事件源，"主动"永远只能是"人再说一句"；定时器只能到点开新会话，接不住"一条评论属于哪件事" | `application/admin/scheduler`（时间源原型）、`runtime-events` 事件投影、插件/技能装载面（Source 天然是插件） |
| **授权层** | 没有 `Policy` 版本 + `Mandate` 不可变凭据 | 多 Agent 一旦能自己开工，"凭什么做、能做多远"必须落成数据；否则主动 = 失控 | 权限向量（主体×路由组×位）、`ask_approve`、角色权限登记 |
| **连续层** | 没有 `Thread` 与 `Subscription` | 跨渠道/跨会话把同一件事串起来，是"人感觉只面对一个 Agent"的唯一实现路径；也是防止两条工作线互相干扰的隔离单元 | 会话分叉与血缘 meta、项目看板按会话分目录、`team_message` 点对点通道 |
| **常驻层** | 进程与桌面绑定，无外部 Watchdog | 关掉 GUI 就停，谈不上"持久"；异常恢复停在进程内 | `docs/arch/remote-agent-node-feasibility.md`（L0–L3 暴露阶梯）、SSH 双执行面、冷恢复链路 |
| **注意力层** | 没有"静默预算"与"只显示等人项" | 这是 super-agent 的第一性指标（少占注意力）。Seelex 现在每个状态都要露出来，方向相反 | 看板派生投影（可以派生一个"只含等人项"的面）、goal 面板、通知面 |

另外两条**继承自既有调研**、与 super-agent 无关但会直接卡住它落地的硬差距：**无 OS 级沙箱**、**无 token/金额硬预算**（见 `docs/research/2026-10-28-seelex-vs-peer-harnesses.md` §4）。super-agent 让 Worker 满权限跑 shell，这两条在 Seelex 上会立刻变成"主动 + 无人看守 + 无沙箱"的三重风险。

---

## 5. 拓展路径（分期，每期都有可验收判据）

> 原则：**复用既有实现，不新造第二份状态机**（`docs/arch/workunit-single-lifecycle-one-implementation.md` 的教训）；新概念只有在"现成概念的属性表达不了"时才引入（借用 dsh 的"few concepts"纪律）。

### S0（前置，1 周量级）：先决定产品分流，再动代码

- **决策题**：Seelex 要长出的是「工作台的自动化」还是「常驻的同事」？两者共用运行时，但界面哲学相反：
  - 工作台：人始终在场，看板全可见，**主动 = 提醒**；
  - 常驻同事：人不在场，**主动 = 动手 + 静默**，只在需要决策时发一条。
- **判据**：写清"默认模式"（建议对齐 dsh：**主动默认 observe，只记录本来会做什么**）。这条不写清，后面每个模块都会摇摆。
- 产出：一页 `docs/arch/` 决策记录（不是研究件）。

### S1：Source / Trigger（把入口接上，最小可用）

- **落点**：`backend/tool/` 同级新增 `backend/source/`（kind + 实例配置），装配进 `application/` 的用例层；GUI 只加"事件源"页。
- **第一批 kind**：`timer`（把 `application/admin/scheduler` 就地改造为一种 Source，而不是并行两套）、`github`（issue/PR 评论/CI，走 webhook + offset 落盘）、`im`（飞书或任一 IM，先做只读+回复）。
- **纪律**（照抄 dsh 且都对 Seelex 有用）：
  1. Source 自持读位，**重启不重放**；
  2. 进域前丢掉 bot 自己的消息；
  3. Trigger 不可变 + 幂等键（同一条 Trigger 接受两次只建一件活）。
- **判据**：断网重启后不重复处理；同一条 PR 评论重复投递只产生一件活；`timer` 与 `github` 在同一个面板可见。

### S2：准入与授权（Mandate）——这一期决定"主动"是资产还是负债

- **落点**：`Policy` 版本化（一组规则 + 每个 Source 的白名单/机器人名单）＋ `Mandate`（不可变：范围 / 强度 / 依赖的 Policy 版本 / 发起人身份）。
- **与现有权限的关系**：权限向量管"**能调用什么**"，Mandate 管"**这件事凭什么做、能做多远**"。两者正交，不要合并——合并会让"授权"变成权限位的函数，丢失"发起人是谁、依据哪条规则"。
- **三档准入**：`off`（不接/不评）→ `observe`（默认，只记录"本来会接"）→ `auto`（匹配启用规则才真接）。
- **判据**：observe 模式下跑一周，能回答"如果放开，它会做哪些事"，且没有一条越权（越界请求必须交回 leader，不能自我升级）。

### S3：Thread 与 Subscription（连续性的实现）

- **落点**：`Thread` 作为 Source 的派生（一条 PR/一个群聊话题即一条 Thread）；`Subscription` 是"活 ↔ Thread"的多对多；扇出只送上下文、不加权限。
- **复用**：会话分叉的血缘 meta 已经是"同一件事的多个分支"的载体；`team_message` 是现成的点对点投递面，扩成"按 Thread 投递"即可。
- **判据**：同一件事在 IM 定的方案 A、在 PR 评论改成方案 B，Agent 调整方向且**不需要人搬运上下文**；两个 worker 订阅同一 PR 时能看到彼此操作并自行发现冲突。

### S4：常驻与自愈（持久）

- **落点**：按 `remote-agent-node-feasibility.md` 的 L0–L3 阶梯：先把"执行面"从 GUI 进程里解耦（daemon），再接外部 Watchdog（进程外定时健康检查 + 重启 + 读位恢复）。
- **判据**：拔掉 GUI 进程、隔一段时间拉起来，未完成的活自动继续且不重放已处理事件；异常退出后 5 分钟内自愈。
- **注意**：这一期必须与"OS 级沙箱 + 硬预算"同批做，否则"常驻 + 满权限 + 无预算"就是事故模板。

### S5：注意力层（把"少占注意力"变成可测指标）

- **落点**：看板派生一个"只含等人项"的面（dsh 的 panel 语义）；给每条对外消息定"注意力成本"判据（能不能不打扰？能不能合并？能不能只在结果可用时说？）；IM 渠道限长（dsh 验证过 100 词量级）。
- **判据**（建议直接采纳为产品指标）：每次交付的"人工介入次数"、"人必须读的消息条数"、"误报率"。这三项降不下来，主动就是负资产。

### 不建议做（明确排除）

1. **不要为 super-agent 另起一套编排**：`team_*` 已经是 leader/worker；再加一套"Router/Scheduler"会让两套状态机打架（Seelex 已在席位制上付过一次代价）。
2. **不要把 prompt 当权限**：dsh 的教训写得很清楚——提示词是产品资产，不是权限；授权必须在数据结构里。
3. **不要让 leader/Router 亲自下场干重活**：它一旦开始干活，就会重新变成队列里最慢的那个人（dsh 原文的警告）。
4. **不要用"群聊/PR 评论"当不可信输入的免责理由**：外部渠道把提示词注入直接送到满权限 worker 面前，这是 S4 之前必须补的门（dsh 自己也把这条列为开放问题）。
5. **不要为了"主动"牺牲单任务的正确性**：外部测评的横向结论是"什么都能干"的品类演示好看、生产难；窄而可验证才是可靠区。

---

## 6. 与 Seelex 既有定位的关系（不要自我否定）

`docs/research/2026-10-28-seelex-vs-peer-harnesses.md` §6 给 Seelex 的定位是「把并行当事务、把权限当 UNIX、把远端当本机」的**personal agent harness**，「给一个人的、可审计的多 agent 工作台」。

super-agent 拓展**不改变这个定位**，它改变的是"谁来触发工作":

- 现在：**人触发**（我打开会话说一句）；
- 拓展后：**环境也可以触发**（一条评论、一次 CI 失败、一个定时条件），但**每一次触发都要过授权**，且默认只观察不动手。

也就是说：Seelex 的目标不是变成 Manus/Devin 那种"什么都能干"的云端 super-agent，而是变成「**能被人放手、但随时能被人查账的个人 super-agent**」。它的差异化仍在两处别人没有的东西上：**权限判定细度**与**作业契约的消费式取回**——这两条恰好是"主动 + 常驻"时代最缺的地基。

---

## 7. 未确认 / 别当事实用

- dsh 原型的**性能数字**（p50/p95、token 3–4 倍）来自官方初步实验，负载合成、环境简化，无第三方复现。
- 原型的**公开版与内部版不一致**（README 自述），文中部分设计（存算分离、Watchdog）在原型里未实现——所以"它做到了"要按具体文件核对，不能按文章推断。
- 本报告对 Seelex 的判断均为**本仓代码/文档可点开**的部分；"缺 Source/事件源"是按全仓检索得出的，若存在未合并的分支实现则需重新判定。
- 外部批评（授权、安全、成本）来自第三方评论与原型自述，不构成对 DeepSeek 内部实例的评价。

## 8. 来源

- 一手：`dsh-superagent-prototype` 仓库 `docs/000-philosophy.md`、`001-domain.md`、`003-execution.md`、`007-architecture.md`、`prompts/*`（2026-11-01 拉取，commit 单一提交）
- 一手：DeepSeek Harness 团队文章《Super-agent 设计探索：迈向更自主的 Agent 系统》（2026-10-31，经多家转载）
- 二手：[qiniu 技术解读](https://news.qiniu.com/archives/1793499698327)、[虎嗅/申飞评论](https://m.huxiu.com/article/4902022.html)、[博客园《重点不是自治，是授权》](https://www.cnblogs.com/itech/p/23508901)、[量子位](https://www.qbitai.com/2026/10/506904.html)、[dev.to 英文解读](https://dev.to/ali_82f3409ed625e8ba8515b/deepseek-super-agent-coding-agents-on-an-attention-budget-35of)
- 内部：`docs/arch/teamwork-leader-worker-architecture.md`、`docs/arch/goal-auto-continue.md`、`docs/arch/seelex-project-board.md`、`docs/arch/remote-agent-node-feasibility.md`、`docs/arch/ssh-tool-transport.md`、`docs/arch/agent-permission-subjects.md`、`docs/research/2026-10-28-seelex-vs-peer-harnesses.md`
