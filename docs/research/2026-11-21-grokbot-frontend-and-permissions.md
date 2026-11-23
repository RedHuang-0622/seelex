# Grok Bot 前端形态与权限模型调研（对 Seelex 工作台的可借鉴点）

调研日期：2026-11-21　状态：调研结论（未实施）
调研触发：用户裁决「工作台现在还是太扎啤」+「不要让用户做关于权限选择的决定，这是 master agent 自己做的东西」+「定时任务要有一个全局看板，所有 agent 都能用（含 masteragent）」

---

## 0. 结论摘要（先看这一段）

**Grok Bot（xAI，2026-08-11 发布）与 Seelex Dot-IM 是同一品类**：常驻 agent、有自己的云端电脑、长期记忆、7×24 干活、只在需要判断时回来找用户。它的前端形态是**对话优先（conversation-first）**，而不是面板优先。

三条可以直接抄的形态判据：

1. **左列是"线程列表"而不是"实体管理表"**：每行 = 头像 + 两行文字（标题 / 结果摘要），点击直接进对话。没有徽标墙、没有 emoji 动作键、没有"预算 1/8"这种运维读数占主视线。
2. **产物是对话里的卡片，不是另一个面板**：bot 干活时把"正在产出的东西"（一份 slides、一个浏览器窗口）以**行内卡片**形式贴在回复里，卡片自带窗口框架与操作；点开才是全屏。这就是"让用户注意力在派活 → 看返回结果 → 决定下一步"的物理形态。
3. **子代理/子任务在对话里是"可点开的卡片"**（Cursor Agents Window/移动端口径：「tap a subagent card to read its child transcript」），而不是主区顶部的状态条。

权限口径的一条决定性事实：**Grok Bot 的默认模型是 agent 侧自动审核（Auto Review）**——「会检查 Bot 即将执行的每个动作……大多数操作会自动执行」，用户只在**命中 Ask-first 规则**时才看到审批卡。也就是用户裁决的"权限决定由 master agent 自己做"在工业实现里就是**默认值**，不是特殊要求。而 Seelex 现在把每个 bash 都弹成审批卡，正好反着。

---

## 1. 事实来源

| 来源 | 用途 |
|---|---|
| https://x.ai/news/introducing-grok-bot | 产品定位与能力（常驻 agent 团队、自有电脑、只在需要时找人） |
| https://grok.docs-zh.com/zh-CN/grok-bot/get-started | 主界面与首次流程（侧栏 New Bot、Bot 详情页标签、市场、移动端） |
| https://grok.docs-zh.com/zh-CN/grok-bot/skills-routines-and-automations | 例行任务（routines）的完整运维模型与限额 |
| https://grok.docs-zh.com/zh-CN/grok-bot/approvals-security-and-privacy | Auto Review / Ask-first 规则 / 审批卡选项 / 过期语义 |
| https://cursor.com/docs/cloud-agent/mobile.md | 同品类（Cursor 云 agent）的界面形态：inbox、子代理卡、review 并排、8 并发 |
| https://cursor.com/docs/agent/agents-window.md | agent-first 窗口：多工作区、并行 agent、diffs/review、worktree |
| 截图（本目录 `assets-2026-11-21-grokbot/`） | 产品真实界面帧 |

截图说明：
- `01-bot-chat-surface.png` — x.ai 官方发布视频中的真实产品帧（Grok Bot / Cursor Bots 界面）。可读出：左列两行式线程列表（头像 + 标题 + 摘要）、主区对话、**回复里内嵌的产物卡片**（slide 预览、浏览器窗口预览，各自带窗口框架与小控件）、底部 composer「Write follow-up to …」。
- `02-mobile-app.png` — 移动端形态：同一个 bot 的线程在手机上可续、可审、可接管。

> 取图限制（供后续复用）：x.ai / cursor.com 对 Bash 直连返回超时，站内截图在 IAB 里抓取也多次失败；可用的两条路是 **IAB 打开媒体 mp4 后 `video.currentTime` 定位 + 截图**（`media.x.ai` 域名截图正常），以及文档站正文（WebFetch 可读）。x.ai 媒体的 canvas 抽帧会被 CORS 污染（`toDataURL` 抛 SecurityError），不要走那条路。

---

## 2. Grok Bot 的前端形态分解

### 2.1 信息架构

```
侧栏（Bots）
 ├─ New Bot（+）─┬─ Create a Bot
 │               └─ Browse shared Bots（市场：Overheard / Tradbot / Meeting Recap Deck …）
 └─ 线程列表（每个 bot 一条线程；两行式：标题 + 摘要）
主区
 └─ 与某个 bot 的对话
     ├─ 顶部：Bot 名称（点击 → 详情；再点改名）
     ├─ 对话流：用户消息（右侧气泡）/ bot 回复 + **行内产物卡片** + **子代理卡片**
     └─ composer：「Write follow-up to …」+ 发送
Bot 详情（点击标题进入）
 ├─ 资料库（Library）
 ├─ 电脑（Computer：Open computer / Take control）
 └─ 详情（Details）→ Routines（例行任务列表）
```

### 2.2 关键界面判据

- **线程列表行 = 头像 + 标题 + 一行摘要**。摘要回答"这个 agent 最近干出了什么"，不是"状态徽标有几个"。
- **对话里能直接看到产物**：卡片是"活的结果"（预览/截图/diff），不是"工具调用日志"。想看细节才展开。
- **子代理是卡片**，点开看子转录——这是"worker 状态"的正确承载位置，不是主区顶部的窄条。
- **顶栏只放搜索 + 少量全局入口**；运维读数（用量、并发上限）不占主视线。
- **移动端同线程续接**：手机可发消息、看/接管电脑、审批、暂停/恢复例行任务。
- **cache-first**：界面先读本地数据秒开，再同步——"打开就转圈"被明确当成缺陷对待。

### 2.3 例行任务（routines）的运维模型

| 维度 | Grok Bot 事实 |
|---|---|
| 归属 | 例行任务属于**某个 bot 的私有列表**（桌面：Bot 详情 → Details → Routines）；删除 bot 一并删除 |
| 列表行 | 任务名 + 运行时间；**暂停**的显示 `Paused`；行内开关切换启停 |
| 打开任务 | Instruction / When to run / （webhook 触发时）Webhook；底部动作：Pause·Resume / Test / Edit / Delete（需确认） |
| 运行记录 | 移动端任务详情有 **Run history**：`Running / Succeeded / Failed` + 失败原因；无记录显示 `No runs yet` |
| 新建 | 在**对话里**说需求（负责 bot / 计划与时区 / 输入来源 / 预期结果 / 审批边界 / 来源缺失怎么办），bot 自己建任务并进自己的列表；移动端有 `Add routine` 起草消息 |
| 首跑 | 新建等到下一个计划时间；想立刻验证用 **Test**（也计用量） |
| 限额 | 每 bot ≤50 个任务；每任务保留最近 20 次运行；最小间隔 5 分钟；全局 300 次/小时、单任务 200 次/小时；超限报 rate limit 且**不自动重试** |
| 无全局视图 | 文档只有"bot 详情下的列表"，**没有跨 bot 的全局看板** |

**这是 Seelex 可以直接超越的点**：用户要的是**全局定时任务看板**（所有 agent 共用一张），而 Grok Bot 恰恰只有 per-bot 私有列表、没有全局视图。Seelex 的定时任务台账本来就是全局单一 JSONL（`contract.ScheduledTaskPersistence` / `store/schedule.FileStore`），把它做成全局看板 + 运维 tool 是顺势而为，不是新造。

### 2.4 权限与审批模型（对本次裁决最关键）

- **Auto Review（默认开启）**：agent 侧逐项判断"直接执行 / 先问用户"，**大多数动作自动执行**。关闭后执行前不做这层检查。
- **Ask-first 规则**：用自然语言描述动作（"When Grok Bot wants to: …"，"It should: Allow automatically | Ask first"），每类最多 20 条；两类同时命中时 **Ask first 优先**。
- **适合设边界的动作**（原文口径）：发消息/邀请、发布内容、购买与转账、删除或覆盖数据、改权限、生产环境变更、接受法律条款。
- **审批卡选项**：常规 `Allow once / Always allow / Deny`（选 Always allow 显示 `Saved to Custom Rules`）；终端命令卡 `Allow / Skip / Manage settings`；被 Ask-first 规则拦时 `Allow / Not now / Edit rule`。**群聊卡片不提供 Always allow**。
- **拒绝语义**：Deny 之后、用户发新消息之前，bot **不会重试也不再问**。
- **过期语义**：聊天里发起的卡片一直等；**后台工作发起的卡片 30 分钟过期**；发新消息或改设置会让待答卡片显示 `Expired`。
- **本地电脑执行**三档：Ask every time / Always allow / Never allow（默认 Ask every time）。
- **审批只管"拟执行的动作"，不逆转已完成的工作**——所以把审批放到沙盒之前是对的，放到沙盒之后毫无意义。

**对 Seelex 的含义（用户裁决落地口径）**：
1. 默认值必须是**agent 自己审**——即 master agent 对 worker/teammate/subagent 的动作做裁决，**不把权限选择题摆给用户**（这正是用户重复强调的那条）。
2. 用户只在**判断类**动作上被打扰：不可逆（删除/覆盖）、对外（发消息/发布/购买）、跨边界（改权限/生产变更）。这与既有裁决"worker 运行不该有审批判定"一致，只是把它推进到 master 自身。
3. 审批卡在**后台/异步**场景必须有过期语义（Grok Bot 给 30 分钟），否则卡片会永久悬挂并阻塞回合——我们在 IM 侧已经踩过一次（模型被拒后重试再弹卡，单次拍板把回合吊死）。

---

## 3. 与 Seelex 现状的差距（"扎啤"具体差在哪）

| 维度 | Grok Bot / Cursor | Seelex 当前 | 差距性质 |
|---|---|---|---|
| 左列 | 线程列表：头像 + 标题 + 结果摘要 | masteragent 管理表：分组标题 + 名称 + 绑定/运行/busy 徽标 + emoji 动作键 + "master 预算 1/8" | 把"运维面板"放在了用户注意力的入口 |
| 主区 | 对话 + 行内产物卡 + 子代理卡 | 对话 + 顶部窄状态条（换行重叠）+ 右栏多标签 | 产物不可见；状态挤在一条窄带里 |
| 任务状态 | 对话里的子代理卡，点开看子转录 | 顶部进程条逐行列出 | 承载位置错了 |
| 定时任务 | per-bot 列表（详情页） | 左侧「定时任务」页（全局）但无 agent 运维 tool | 我们有更好的底座，但 agent 够不着 |
| 权限 | Auto Review 默认放行，边界规则化 | 每个 bash 都弹卡到用户（GUI/IM 都是） | 方向相反 |
| 视觉 | 大量留白、单一强调色、无边框卡片、圆角统一 | 徽标叠加、emoji 图标、虚线/实线混用、密度高 | "扎啤"的主要来源 |

---

## 4. 建议的 Seelex 工作台形态（供实施）

### 4.1 信息架构（保留我们的语义，换掉皮肤与承载）

```
左列（Agent）
 ├─ + 新建 masteragent
 └─ agent 线程列表（两行式：magenta 名称 + 最近一次结果摘要；状态用一个小圆点，不用徽标墙）
       └─ 悬停：显式运维动作（启动/停止/绑定/删除）以"更多"菜单收纳，不再平铺 emoji
主区
 └─ 选中 agent 的对话
     ├─ __顶部：agent 名 + 一行运行态（运行中·忙/空闲）+ 右上「打开详情」__
     ├─ 对话流：用户消息 / agent 回复 / **任务会话卡**（worker 任务 = 一张卡：状态点 + 名称 + 角色 + 耗时，点击展开 worktree/gate/next，再点进会话）
     └─ composer
详情页（从顶部进入）
 ├─ 任务（进程/历史）
 ├─ 例行任务（全局看板的该 agent 视图 + 全量视图切换）
 └─ 电脑（worktree / 沙盒执行面读数）
```

要点：
- **进程条降级为"对话里的卡"**：worker 任务在对话中出现、状态更新在原位（不新增一条），点击进会话。这样"hover 看上下文 / 点击跳会话"的两条诉求不变，但不再挤在主区顶部。
- **左列摘要必须是"结果"**：`上次：已提交 3 个文件 / 等待派发`，不是徽标集合。
- **运维读数搬进详情页**（预算、并发、worktree 列表），主视线只留"派活 → 看结果"。

### 4.2 全局定时任务看板 + 运维 tool（用户新增需求）

- **看板**：一张全局表（跨所有 agent），列：名称 / 负责 agent / 计划（人类可读）/ 启用态 / 上次结果 / 下次运行 / 归属会话。
- **tool**：`scheduled_task_board`（读，所有 agent）+ `scheduled_task_manage`（写：create/update/enable/disable/delete/run_now）。写权的归属是**待裁决项**（现行主体表把 ctl 给 master、sub/emp 断位）。
- **运维口径抄 Grok Bot 的成熟部分**：Task 详情四件（Instruction / When to run / Run history / 动作区）、暂停用开关而不是删除、首跑要等下一个计划点但给 Test、限额显式（我们的 `minScheduledInterval` 已有 30s 底）。

### 4.3 权限改造（对齐用户裁决）

1. **撤掉"每个动作问用户"**：master 会话与 IM 通道的逐次审批卡改为 **master agent 自己裁决**（Auto Review 模式），裁决结论进上下文一行摘要，不占用户注意力。
2. **用户只保留边界规则**（Ask-first 清单 + 不可逆/对外动作），规则可读可改，而不是逐次点卡。
3. **保留不可逆动作的确认**：删除/覆盖/对外发布/资金类动作才落用户卡，且带 Grok Bot 同款警告语（"此操作不可撤销"）。
4. **给后台卡加过期语义**：后台工作发起的审批卡必须有 TTL，过期即关闭并让回合继续走既定分支（不再悬挂）。

---

## 5. 待裁决项

1. **worker 写定时任务的权限归属**：给 `scheduled_task_manage` 的写权只留 master（现状主体表），还是给 worker 放宽到可管自己派生的任务？（本次子代理实现按"读开给所有、写只给 master"落地并标注待裁决）
2. **auto-review 的裁决者身份**：master 自己审，还是需要一条可配置的"审阅策略"（例如只审不可逆动作）？建议先做后者——master 审 + 规则表，规则表就是用户唯一需要碰的权限面。
3. **是否保留"逐次审批"作为可选档位**（manual 档），还是彻底退役？建议保留为档位，不设为默认。
4. **详情页是否吃掉现有右栏**（状态/工作台/资源管理器/终端四标签）——本报告建议详情页只承载 agent 维度，右栏维持会话维度不动。

---

## 6. 一句话总结

Grok Bot 教给我们的是**注意力经济**：左列回答"我的 agent 们最近干成了什么"，对话回答"这次干到哪了、产物是什么"，运维读数退到二级页；权限上它默认让 agent 自己审、把用户留给判断类动作。Seelex 的底座（全局定时任务台账、worktree、沙盒、dot 渠道）比它更完整，缺的是**把运维暴露面让位给结果**，以及**把权限题从用户手里收回到 master 手里**。
