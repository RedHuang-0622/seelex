# 右栏页面体系重构 · 子代理任务包（提示词）

> 用法：根 Agent 逐批派发。每包**自包含**，不继承聊天历史（`fork_turns: none`）。
> 口径来源：[`plan.md`](plan.md)（设计方案）、`gui/frontend/preview/right-pages-preview.html`（**已定稿的目标形态预览**）、[`../gui/api/frontend-ports.md`](../gui/api/frontend-ports.md)（端口事实源）。
> 纪律来源：`AGENTS.md` §8（单一实现）、§11（子代理编排）、§13（文件名不得带里程碑编号）。
> **前置条件**：队列两段（M2/M3）与子代理活性（M4）已落地并验收；`node --test gui/frontend/dist/*.test.mjs` 当前全绿。R1 会动 `index.html` / `app.js` / `styles.css`，开工前确认没有别的批次在动这三个文件。

---

## 0. 共同前言（拼进每个任务包的开头）

```text
你在 Go 仓库 G:\Program\go\seelex（Windows，PowerShell 5.1，node v24.11.0，go1.26.1）做前端页面体系重构的一个批次。

必读（按顺序，读完再动手）：
1. gui/frontend/preview/right-pages-preview.html —— **已定稿的目标形态**（自包含预览，浏览器直接打开）。你的实现要落到 dist 的既有 token 体系里，不要照抄它的自包含 CSS。
2. docs/2026-12-11-right-pages-refactor/plan.md —— 设计方案（§1.2 目标模型、§1.3 可验收效果、§3.2 缺陷表、§4 里程碑、§5 验证与保障）
3. docs/gui/api/frontend-ports.md —— 前端对接的后端端口清单（**唯一端口事实源**）
4. docs/gui/FRONTEND-CONSTITUTION.md —— 视觉/动效/可访问性硬约束，不得违反
5. docs/2026-11-25-narabe-uta-frontend-redesign/plan.md —— 排版四定式（そろえる 对齐 / 大きく 强弱 / あける 留白 / わける 分区）
6. AGENTS.md §8、§11、§13

目标形态（预览已定稿，逐条对齐）：
- 页面是**可开可关的子页**：页签带 ×、**chips 可拖拽排序**、+ 打开起始引导页、展开让位、停靠；全部关掉后显示**起始引导页**（列出页面与快捷键）。
- 内置页面：状态 / 工作台 / 资源 / Git / 子代理（拓扑）。
- 详情是**独立子页**（不是弹窗、不是同页另一个视图）：子代理会话详情、主会话详情、提交 diff 预览。
- 资源页 = **内容详情（左大半，VS Code 式行号代码；未选文件时显示空态「从工作区目录树中选择文件」）+ 右侧 VS Code 式文件导航（搜索框 + 文件树，可收起成窄条）**；不另设工作树卡片。
- 会话详情与主代理对话**同构**：用户气泡（右对齐强调色）/ 助手气泡 / 工具行（图标 + 命令）/ 每条带时间 / 页尾状态行；实时内容**按轮分页**（上一页 / 下一页 + 总轮数）；自己的输入框 + 项目名 chip。
- 工作台页含**打点表**（时间 / 事件 / 操作者 / 说明）。
- 刻度导航在**左侧垂直居中、位置固定、最多 12 条窗口**（超出折叠）。
- 输入框下方按钮栏显示**项目名称**（绝不显示 `root_path`），子代理对话同理。
- 浮岛 bar 与页面栏共用一份路由判据，直达新页面。

领域不变式（违反即退回）：
- 页面清单只出现在 right-pages.js 一处；路由判据不得散落到 app.js 各处。
- 浮岛 data-right-jump 只能指向新页面 id，绝不能指向旧子页。
- 让位 = 类切换 + 几何即时更新；弹簧只动 opacity / transform；不得用 width/height/margin 做过渡。
- reduced-motion 判据只在 motion.js 一份。
- 本批次**不改任何后端契约**；端口不够就停下来报告，不得在前端自造判据或第二份状态。
- 排版：多用 icon；不用表情包；不用小字说明；一眼可辨。

硬约束：
- 不得 commit / push；不得 clean / reset / rebuild / release；不得删除或移动文件（删除只在 R9，且只删本方案点名的旧页面）；不得触碰 .seelex/、仓库根 dist/、config/。
- gui/frontend/dist 是**源码目录**（无 bundler），不是生成物。
- 仓库有未提交改动，**不得覆盖或回滚**。
- 只能改「独占文件」里列出的文件；其它文件一律不得触碰。
- 不得为了变绿放宽断言；不得新增第二份判据。

交付格式（中文，≤800 字）：
1. 首次失败证据（红测命令 + 关键输出原文）
2. 实现后测试结果（命令 + 关键输出原文）
3. 新增/变更的导出函数与 DOM 结构清单（文件:行）
4. 删除或合并的重复实现清单（没有就写"无"并说明）
5. 未触碰文件确认、阻塞、需根 Agent 裁决的语义分歧
```

---

## R1 骨架与路由（**必须最先，单车道**）

```text
目标：把右栏从"子页容器"改成"可开可关的子页体系"，并让浮岛直达新页面。

独占文件：
- gui/frontend/dist/right-pages.js（新建）
- gui/frontend/dist/right-pages.test.mjs（新建）
- gui/frontend/dist/page-status.js / page-workbench.js / page-files.js / page-git.js / page-subagent.js（新建桩）
- gui/frontend/dist/index.html（页面宿主段）
- gui/frontend/dist/app.js（路由接线、浮岛跳转）
- gui/frontend/dist/styles.css（**仅页面体系样式段**）
- gui/frontend/dist/right-overview.js、gui/frontend/dist/right-overview-scope.test.mjs

要做：
1. right-pages.js：页面注册表（内置页 status / workbench / files / git / subagent）+ openPage / closePage / activatePage + 页签渲染（**页签带 ×**、**chips 拖拽排序**、新建、展开让位、停靠）。**全部关掉后显示起始引导页**（页面列表 + 快捷键 Ctrl+1…5）。详情子页由各页面按需 openPage 打开（id 形如 chat:<subID> / session:<id> / commit:<hash>），同样可关可拖。
2. index.html：用页面宿主替换 data-right-panel="status|workbench|code" 三个 tabpanel 的**容器角色**（内容暂由桩占位；**旧内容本批不删**，R9 删）。
3. app.js：浮岛 data-right-jump 全部改指新页面 id；页面切换接线。
4. 让位：body 类切换（如 is-pane-wide）+ animateSpring 入场（opacity + translateX ≤ 8px），reduced-motion 直接落终态。
5. 内置页面桩：各自 export mount(host) 且暂不渲染内容，供后续批次填充（设置页由 R6 补）。

红测（先写先红）：
- right-pages.test.mjs：内置页注册表含五个 id；openPage / closePage / activatePage 行为正确；页签带 × 且全关后显示起始引导页；拖拽排序后 DOM 顺序与页面顺序一致；让位是类切换且 styles.css 页面段**不含** width/height/margin 过渡。
- right-overview-scope.test.mjs 扩展：所有 data-right-jump 目标必须解析为新页面 id（现状指向 workbench:subagent 旧子页，必红）。

验证命令：
node --test gui/frontend/dist/right-pages.test.mjs gui/frontend/dist/right-overview-scope.test.mjs
node --test gui/frontend/dist/*.test.mjs
git diff --check

禁止触碰：page-*.js 的内容实现（只建桩）、subagent-graph.js、client-state.js、components.js、chat-view.js、edit-queue.js、agent-conversation-view.js、conversation-wheel.js、任何 Go 文件。
```

---

## R2 状态页（可与 R3–R6 并行）

```text
目标：把状态内容迁进页面模块 page-status.js。

独占文件：gui/frontend/dist/page-status.js、gui/frontend/dist/page-status.test.mjs（新建）

要做：指标网格（缓存命中 / 上下文 / 子代理 / 排队）+ 会话卡（会话列表与状态、上下文用量 / L1 缓存、账号、PerfStats / PromptLayers；端口见 frontend-ports.md §3.1）。
**会话行点击 → openPage 打开会话详情子页**（与主代理对话同构：气泡 + 工具行 + 状态行 + 自己的输入框 + 项目名 chip）。
项目名称与地址**不在本页**（R8 负责）。

红测：页面渲染等价于迁移前；会话行点击真的打开详情子页；无新增 invoke。
验证命令：node --test gui/frontend/dist/page-status.test.mjs && node --test gui/frontend/dist/*.test.mjs
禁止触碰：index.html、app.js、styles.css、其它 page-*.js、任何 Go 文件。
```

---

## R3 工作台页（可并行）

```text
目标：把工作台内容迁进 page-workbench.js。

独占文件：gui/frontend/dist/page-workbench.js、gui/frontend/dist/page-workbench.test.mjs（新建）

要做：目标（GoalPause / GoalContinue 端口已存在但前端未消费——本批可接）、任务 / 作业行、工具记录（ToolRecordBoard / SetToolRecordEnabled / ToolResultContent）、团队观察（TeammateInspection），并含**打点表**（时间 / 事件 / 操作者 / 说明）。
端口见 frontend-ports.md §3.2。

红测：渲染等价；接上的端口必须有"真的调用了"的用例；打点表列与行结构有断言。
验证命令：node --test gui/frontend/dist/page-workbench.test.mjs && node --test gui/frontend/dist/*.test.mjs
禁止触碰：index.html、app.js、styles.css、其它 page-*.js、任何 Go 文件。
```

---

## R4 资源页 + Git 页（可并行）

```text
目标：把 code 子页拆成两个平级页面。

独占文件：gui/frontend/dist/page-files.js、gui/frontend/dist/page-git.js、gui/frontend/dist/page-files.test.mjs、gui/frontend/dist/page-git.test.mjs（新建）

要做：
1. 资源页 = **内容详情（左大半，VS Code 式预览：行号 + 代码；未选文件时显示空态「从工作区目录树中选择文件」）+ 右侧 VS Code 式文件导航（搜索框过滤 + 文件 / 目录树，可收起成窄条）**。**不另设工作树卡片**；点文件**就地换内容详情**，不开子页。
2. 复用现有 .code-split 四态（预览 / 分隔 / 副页独占 / 28px 竖轨）、宽度记忆 seelex.preview-pane-width、拖拽分隔条 + 键盘 ±24px；不得新写一套预览布局。
3. Git 页：提交行点击 → **openPage 打开 diff 预览子页**（VS Code 式：改动文件列表 + 增删行底色）；保留提交列表与工作区更改。
端口见 frontend-ports.md §3.3。

红测：资源页两栏结构与空态；文件导航搜索过滤与收起；提交行打开 diff 子页；.code-split 四态不回归（file-preview-*.test.mjs 仍绿）。
验证命令：node --test gui/frontend/dist/page-files.test.mjs gui/frontend/dist/page-git.test.mjs gui/frontend/dist/file-preview-controller.test.mjs gui/frontend/dist/file-preview-render.test.mjs && node --test gui/frontend/dist/*.test.mjs
禁止触碰：index.html、app.js、styles.css、其它 page-*.js、任何 Go 文件。
```

---

## R5 子代理：拓扑页 + 会话详情子页（可并行）

```text
目标：拓扑页与子代理会话详情页是两个页面。

独占文件：gui/frontend/dist/page-subagent.js、gui/frontend/dist/page-subagent.test.mjs（新建）、gui/frontend/dist/agent-conversation-view.js

要做：
1. 拓扑页：拓扑（**直接复用 subagent-graph.js**：buildSubagentGraphDSL + mountSubagentGraphCanvas，含 onSelectNode / reducedMotion / playbackRate；画布按宿主宽度自适应，不裁切、不出横向滚动条）+ 子代理信息卡（状态 / 角色 / 会话 / 耗时）。**点节点 = 选中并更新信息卡，不跳转**。不得复制拓扑实现。
2. 「查看会话」→ **openPage 打开会话详情子页**（可关、可拖），形状与主代理对话同构（气泡 + 工具行 + 时间 + 状态行），实时内容**按轮分页**（上一页 / 下一页 + 总轮数）+ 自己的输入框 + 项目名 chip；不再打开 node-detail-modal。
3. 信息卡展示 role（SubagentDetail.Role，M4 已补）、状态如实（live / unobserved「在跑 · 内容不在本进程」 / interrupted「已中断」）；**不得**把 interrupted 折成 failed。
4. **不得恢复**子代理实时流式端口（跨进程事件上行未解；gui/bridge_test.go 的禁流式断言保持）。

红测：详情以子页渲染、不打开 modal；点节点只选中不跳转；unobserved 不得显示成"已中断"；interrupted 不得折成 failed。
验证命令：node --test gui/frontend/dist/page-subagent.test.mjs gui/frontend/dist/agent-conversation-view.test.mjs gui/frontend/dist/subagent-graph.test.mjs && node --test gui/frontend/dist/*.test.mjs
禁止触碰：index.html、app.js、styles.css、subagent-graph.js、其它 page-*.js、任何 Go 文件。
```

---

## R6 设置页（可并行）

```text
目标：设置从二级弹窗改成页面。

独占文件：gui/frontend/dist/page-settings.js、gui/frontend/dist/page-settings.test.mjs（新建）

要做：迁移 settings-modal 的全部设置面（账号、权限档、推理强度、循环上限、外观、图标、插件、计划任务、遥测）。端口见 frontend-ports.md §3.4。

红测：设置以页面渲染，不再出现 modal 容器；settings-hierarchy / settings-modal-scroll 相关断言相应改写。
验证命令：node --test gui/frontend/dist/page-settings.test.mjs && node --test gui/frontend/dist/*.test.mjs
禁止触碰：index.html、app.js、styles.css、其它 page-*.js、任何 Go 文件。
```

---

## R7 刻度导航（串行，R2–R6 之后）

```text
目标：刻度导航放左侧、垂直居中、位置固定、刻度变短。

独占文件：gui/frontend/dist/conversation-wheel.js、gui/frontend/dist/conversation-wheel.test.mjs、gui/frontend/dist/styles.css（**仅刻度段**）

要做：
1. 宿主定位改为左侧垂直居中且位置固定（absolute；不得受浮岛与右栏宽度变化影响）。
2. 可见刻度最多 12 条窗口（超出上下折叠为省略标记）；保留既有"刻度 = 用户输入"语义、键盘 ↑/↓、波浪动效与 scrollTopForFraction / wheelSignature / wheelWaveStrength 纯函数。
3. 不得动画宽度；动效只用 opacity / transform。

红测：可见刻度 ≤ 12；宿主位于左侧居中；原有滚动与波浪用例不回归。
验证命令：node --test gui/frontend/dist/conversation-wheel.test.mjs && node --test gui/frontend/dist/*.test.mjs
禁止触碰：index.html、app.js、page-*.js、right-pages.js、任何 Go 文件。
```

---

## R8 项目名 chip（串行，R7 之后）

```text
目标：输入框下方按钮栏显示项目名称（不是地址）；子代理对话同理。

独占文件：gui/frontend/dist/index.html（composer 段）、gui/frontend/dist/app.js（composer 段）、gui/frontend/dist/composer-project-chip.test.mjs（新建）

要做：
1. composer 按钮栏加项目 chip，文本 = workspace.name（缺省「未选择项目」）；**绝不**渲染 root_path。
2. 子代理会话详情子页的输入区同样显示项目名称。
3. 状态页顶部的 project-name / project-root 展示本批**保留**（R9 一并删除），但不得再是唯一入口。

红测：chip 显示 name 且不含 root_path；子代理会话输入区同样。
验证命令：node --test gui/frontend/dist/composer-project-chip.test.mjs && node --test gui/frontend/dist/*.test.mjs
禁止触碰：page-*.js、right-pages.js、conversation-wheel.js、styles.css（除 composer 段）、任何 Go 文件。
```

---

## R9 删除旧页面（串行，最后）

```text
目标：删除已被新页面体系取代的旧页面与旧弹窗，并加零引用门禁。

独占文件：gui/frontend/dist/index.html、gui/frontend/dist/app.js、gui/frontend/dist/styles.css、gui/frontend/dist/legacy-pages-zero-reference.test.mjs（新建）

要删（只删这些，不得扩大范围）：
- 旧右栏 tabpanel：data-right-panel="status" / "workbench" / "code" 及其样式与逻辑
- 旧二级弹窗：node-detail-modal、settings-modal、goal-detail-modal、team-page-modal、role-session-modal
- 状态页顶部的 project-name / project-root 展示
保留：terminal 面板、diff / interaction / command / new-session / account / file-save 等不在本方案范围的弹窗。

红测（先写先红）：legacy-pages-zero-reference.test.mjs —— 被删 id 在 index.html / app.js / styles.css 中零引用。
验证命令：
node --test gui/frontend/dist/legacy-pages-zero-reference.test.mjs
node --test gui/frontend/dist/*.test.mjs
git diff --check
禁止触碰：page-*.js、right-pages.js、conversation-wheel.js、任何 Go 文件。
```

---

## 派发顺序与并发

| 轮 | 批次 | 并发 | 说明 |
|---|---|---|---|
| 1 | R1 | 1 | God 文件单车道，必须独占 |
| 2 | R2 / R3 / R4 / R5 / R6 | ≤4（分两轮） | 各改自己的 page-*.js，互不冲突 |
| 3 | R7 | 1 | 触碰 styles.css 刻度段 |
| 4 | R8 | 1 | 触碰 index.html / app.js composer 段 |
| 5 | R9 | 1 | 触碰 God 文件，删除与门禁 |

每轮结束后根 Agent 先核对 `git status` 与文件面，再跑受影响测试与结构门禁；**一个批次未验收前不启动依赖它的下一批**。

## 已知遗留（不在本方案范围，需另行派单）

- `gui/frontend/dist/app.js:7179` 注释仍写 `application/core/completion.go`
- `docs/gui/module_dotting.json` 与 `docs/gui/decisions.md` ADR-GUI-020 仍登记已退役的 `worktable.changed`
- `docs/gui/examples/work-table.json` 示例文案同上
- `store` 包 README 函数索引因 7 个文件未归属分卷而无法同步（`scripts/gen_core_readme_index.py` 的 `STORE_VOLUMES`）
