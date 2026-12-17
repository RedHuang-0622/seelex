# Right sidebar（右侧栏）

## 生态位

右侧栏是**页面体系**（2026-12 重构后）：页面是路由单位（一个 id + 标题 + 图标 +
一个页面模块 + 一组端口），不再是固定子页容器。页面清单只写在
`gui/frontend/dist/right-pages.js` 的 `BUILTIN_PAGES` 一份里；浮岛直达
（`data-right-jump`）、`Ctrl+1…7`、页面栏与起始引导都解析同一份注册表。
内置七页：**状态 / 工作台 / 资源 / Git / 子代理 / 设置 / 终端**。

主要调用方：`app.js` 负责装配控制器、推进快照（`rightPages.setModel({ snapshot })`）
与浮岛 / 快捷键接线；页面模块只实现 `mount(host, ports)` →
`{update(model), destroy()}`，不订阅 `seelex:event`、不自建快照、不轮询 `Snapshot`。
跨页打开只有 `rightPages.requestPage(id, options)` 一个口；页面自己拿不出的详情
（工作台下钻、节点详情、文件预览）只经各自的单一 document 事件通道交给 `app.js`，
由 `openDetailPage` / `openFilePreview` 打开。数据源：同一份
Application Snapshot 与已登记端口（`SnapshotOf` / `PerfStats` / `PromptLayers` /
`ToolRecordBoard` / `WorkspaceTree` / `WorkspaceFileCount` / `WorkspaceFileContent` /
`WorkspaceGitRepos` / `WorkspaceGitLog` / `WorkspaceChanges` /
`WorkspaceGitCommitDetail` / `WorkspaceGitCommitFileContent` /
`SubagentSessionDetail` 等；端口清单见 [`../api/frontend-ports.md`](../api/frontend-ports.md)）。

**终端页（第七页）**：`terminal` 由同一注册表登记（Ctrl+7），页面模块
`page-terminal.js` 只把既有 `#terminal-panel` 整节点搬进页面宿主（关页归还），
终端逻辑仍由 `terminal-panel.js` 唯一实现；经浮岛「终端」入口
（`data-right-terminal`）或 Ctrl+7 打开页面。`#right-tabs` 已恒隐藏（无停靠子页）。
详见 [`terminal-panel.md`](terminal-panel.md)。

## 页面体系

| 页面 | id / 快捷键 | 内容 | 数据源 |
|---|---|---|---|
| 状态 | `status` / Ctrl+1 | 指标卡、会话列表、上下文用量、L1 缓存、账户、性能 / 前缀注入读数 | `snapshot`；端口 `SnapshotOf` / `PerfStats` / `PromptLayers` |
| 工作台 | `workbench` / Ctrl+2 | 目标（暂停 / 继续）、Todo / Task / Subagent 摘要、工具记录柱图、团队观察、打点表 | `snapshot.runtime.*`、`task`；端口 `ToolRecordBoard` / `Snapshot` / `UpdateWorkItemStatus` |
| 资源 | `files` / Ctrl+3 | 左侧内容详情（既有 `#code-split` 文件详情抽屉）+ 右侧文件导航（搜索 + 树，可收起） | `WorkspaceTree` / `WorkspaceFileCount` / `WorkspaceFileContent` |
| Git | `git` / Ctrl+4 | 多仓库标签栏、提交列表、工作区更改 | `WorkspaceGitRepos` / `WorkspaceGitLog` / `WorkspaceChanges` / `WorkspaceGitCommitDetail` / `WorkspaceGitCommitFileContent` / `WorkspaceFileContent` |
| 子代理 | `subagent` / Ctrl+5 | 拓扑（`subagent-graph.js`）+ 所选节点信息卡 | `snapshot.runtime.subagent_tree`；端口 `SubagentSessionDetail` |
| 设置 | `settings` / Ctrl+6 | 既有设置面（分类导航 + 跨分类搜索 + 各设置控件）搬进页面 | 既有设置控制器（本页不新增端口调用） |
| 终端 | `terminal` / Ctrl+7 | 把既有 `#terminal-panel` 整节点搬进页面（关页归还）；多开标签 / 收起 / 新建 / 关闭由既有控制器负责 | `terminal-panel.js` 唯一实现：Bridge `TerminalOpen/Write/Resize/Close/List` + `seelex:terminal` 事件（本页不重写终端） |

页面栏（`#right-pages-tabs`）的每枚页签带 ×、可拖拽排序；全部关掉或点
`#right-page-new` 时显示**起始引导页**（列出七页与快捷键，不占页签）。
`#right-page-wide` 展开让位、`#right-page-dock` 回到常规停靠宽度。

## 页签、起始引导与让位

- **开 / 关 / 激活**：`openPage` 已开则带回前台，`closePage` 关闭并销毁页面句柄
  （取消定时器 / 订阅），关掉当前页后激活剩余最后一页，全关则落起始引导。
- **排序**：页签 `draggable`，拖到另一枚页签上按目标位置重排；顺序只在本页控制器
  内存里，无后端调用。
- **快捷键**：`Ctrl+1…7` 的键位表从 `BUILTIN_PAGES` 派生（`pageIdForShortcut`），
  app.js 不持有第二份清单。
- **让位**：`body.is-pane-wide` 类切换（右栏列宽即时变宽，几何不写过渡）+
  `animateSpring` 只动 `opacity` / `transform`；reduced-motion 下直接落终态。
- **未知目标**：`resolvePage` 只接受内置页 id，其余回落 `status`；旧停靠视图
  （`status` / `workbench` / `code` / `terminal`）经 `pageIdForLegacyView` 单向适配到页面 id。

## 详情子页

详情不再走二级弹窗，由页面用 `openPage(id, { title, mount })` 显式打开：

| 子页 id | 打开方 | 数据源 |
|---|---|---|
| `session:<id>` | 状态页会话行 | 同一份快照（当前会话）或 `SnapshotOf` 一次 |
| `chat:<subID>` | 子代理页「查看会话」 | `SubagentSessionDetail`（≥1.5s 轮询） |
| `commit:<hash>` | Git 页提交行 | `WorkspaceGitCommitDetail` / `WorkspaceGitCommitFileContent` |
| `file:<path>` | Git 页工作区更改行 | `WorkspaceFileContent` |
| `goal-detail` | 工作台页目标卡 | `index.html` 的 `.right-detail-source` 源节点 |
| `team:<kind>:<id>` | 工作台页里程碑 / Work Item / 成员 | 同上 |
| `role:<role>` | 工作台页「当前会话」chip | 同上（`AgentTeamRoleSnapshot`） |
| `node:<key>` | 计划 / 子代理节点详情入口 | 同上（`SubagentSessionDetail`） |

`goal-detail` / `team:*` / `role:*` / `node:*` 的内容都是 `index.html` 的
`.right-detail-source` 常驻源节点，`app.js` 的 `openDetailPage` 在页面挂载时把整个
节点搬入、关页归还；同一时刻只保留一个详情页。`node:*` 的页面 id 由
`nodeDetailPageId` 从节点 key 稳定生成。

## 状态页

自上而下：指标卡 → 会话列表（行点击经 `requestPage` 打开 `session:<id>`）→
上下文用量 → L1 缓存 → 账户 → 性能 / 前缀注入读数。项目名称显示在输入框下方
按钮栏，状态页不画项目标题、**不显示项目根路径**。

### 上下文用量（状态页，2026-11-07）

横向堆叠柱 + 图例表（部分｜颜色｜占比｜tokens）：一眼看清会话上下文花在哪。
数据随快照到达（`runtime.context_usage`，会话粒度回合级投影，owner =
`kernel/context`，viewstate 收集）——零 RPC、零轮询；未装配时整块退场。

- 分段顺序是**契约**（system → compacted → tool_schema → history → current_input →
  board），前端不重排不插段；剩余、压缩触发线（`hard_line`）与幻觉缓冲
  （`safety_gap`）由渲染件从 Window 推导，不进 zones。
- board 段未注入时斜纹渲染、图例占比为「—」（粗估可见，不计占用与触发线判定）。
- 缓存命中读数本期不展示（2026-11-07 裁决），渲染件留预留位。
- 「工具记录」现属工作台页（同会话同时间窗的柱状图）：上下文用量看花在哪，
  工具记录看调用与失败原因。设计与裁决：`docs/2026-11-07-context-usage-panel/plan.md`。

### 上下文压缩（状态页）

> **状态（2026-12：前端已下线）**：压缩栈表格、逐关耗时清单与「压缩帧正文」弹框
> （含 `context-summary.js`、`#compaction-frame-modal` 与按 ref 分页读取）已从前端
> 删除。前端只保留对话区底部状态栏的 `compacting / async compact` 徽标
> （`#composer-compact-status`，由 `compaction.progress` 瞬态驱动，见
> `app.js: applyCompactionProgress` / `repaintCompactionStatus`）。
>
> 压缩记录与压缩帧的**检索能力留在后端**：快照仍带 `task.context_compactions`
> （版本 / 原因 / 来源 / 被压区间 / 估算 / 时间），引擎侧 `CompactionStack` 负责
> 推帧与按 (会话, ref) 读回；需要按压缩栈检索时走后端，不再经前端渲染。


### 账户栏（状态页）

账户从左侧栏底部搬到「状态」页：状态区显示的就是当前账户的 provider/model，
账户列表贴在它下面，一眼对得上「现在是谁在跑」。**本页只读**——条目化列表显示
名字、provider · model 与「当前」标记，数据来自 `runtime.accounts` /
`runtime.account`；切账户与余额读数不在本页（余额读数面已随 R9 删除，账户增删改
仍在设置页 / 账号管理面）。渲染在 `page-status.js` 的 `buildAccountsCard`。

### Agent Team（历史：已退场，2026-10-12）

> **状态（2026-10-12 J-1a：已退场）**：本节描述的 Agent Team 面板（员工库 / 团队库 / 员工栏 /
> 发言调度）连同它的桥接（`Bridge.AgentTeam*`）、headless `team.*`、前端 `agent-team-view.js`
> 与 `@<团队>` 手动召唤**已整条删除**（`@` 让给文件指代）。以下是**退场前的 UI 设计正文**，
> 作为历史保留、**不再描述当前实现**；那个位置的现行团队面是 **teamwork 看板**
> （`snapshot.runtime` 的 `TeamworkBoardView`，见
> [`../design/teamwork-dag/README.md`](../design/teamwork-dag/README.md) 与
> [`../../arch/teamwork-leader-worker-architecture.md`](../../arch/teamwork-leader-worker-architecture.md)）。
> 退场判据见 [`../../2026-10-15-product-architecture-pre-design/legacy-capability-audit.md`](../../2026-10-15-product-architecture-pre-design/legacy-capability-audit.md)（A11）。

面板拆成四块，**一块只管一份事实**（用户口径：语意弄清楚、别功能耦合），各自条目化
（`role=table` 的网格表格 `.team-table/.team-table-row`）：

| 块 | 唯一职责 | 事实域（谁写、写哪） | 行内动作 |
|---|---|---|---|
| **员工库** | 员工是谁 + **档案（提示词 / 权限 / 类型）的唯一编辑入口** | 全局母本 `<root>/team/employees.json`（`AgentTeamSaveEmployee` / `AgentTeamDeleteEmployee`） | 库里的行：入职（装进本会话 / `AgentTeamInstantiateRole`）/ 修改 / ✕；只在本会话在编的行：入库（写母本、不装配）。**没有拖拽**（2026-10-01：「入职」取代了"拖进顺序"） |
| **团队库** | 用户自己的团队（有谁、装配后谁在编） | 全局母本 `<root>/team/library.json`（`AgentTeamMaterializeTeam` / `AgentTeamDeleteTeam`） | 点团队名开团队面板 / 装配（当前那支显示"已装配"）/ ✕。**没有内置形态**：形态目录已删（2026-10-01），面板上既没有形态 chip 行，也没有任何"按形态装配"的按钮 |
| **员工栏** | 本会话**在编名单**（次序 = 登记先后） | 会话副本 `session/team/roles.json` + `lifecycle.order_roles`（`AgentTeamSetOrder` / `AgentTeamDeleteRole`） | ✕ 摘除（出顺序、留角色）/ 删除（连会话注册表一起删）/ 点名字看独立会话 / `+ 入职`。**面板不提供任何调序通道**（拖拽调序、位置列、↑/↓ 已删，2026-10-01：顺序归 leader 的 team plan） |
| **发言调度（Team 栏）** | 运行态：轮次 / 下一个 / 收束 | `TeamView.schedule`（权威投影，前端不推演） | 无（只读串珠条） |

**耦合点已按口径删掉（2026-09-24）**：员工栏行内原来的「编辑」打开的是**会话作用域**的
入职/修改面板——同一个人在两处（员工库 / 员工栏）各有一套"改提示词 / 权限 / 类型"的按钮，
写两份事实、必然要漂移（视图侧因此还得有 `teamGlobalDrift` + 「入库」+ 漂移提示兜着）。
现在档案的唯一编辑入口是员工库；员工栏只**回显**本副本现状（权限 / 提示词 chip 的 title
写明"本会话在编副本"），要改就回员工库改、再「入职」一次（同 `role_name` 幂等覆盖）。
`app.js` 里接 `data-team-edit` 的分支随之删除（没有读者的契约不留）。
三块栏头的 `title` 各自写明事实域（员工库=全局、团队库=全局、员工栏=本会话）；上一轮已钉住
"栏头不摆注解文字"，所以域只在 hover 里说，不占版面（测试见 `agent-team-view.test.mjs`
的 "head carries no annotation text" 与 "员工栏只写本会话"）。

**人工编排已整体撤掉（2026-10-01）**：面板不再给任何"编排手势"——「团队形态」不是设定
（内置形态目录已随 Go 侧 `agentteam/presets.go` 删除，`team_kind` 只是团队名的别名），
`order_policy` 面板连只读展示都不给（它是只回读、不驱动轮次的历史字段），发言顺序的唯一
来源是**登记（入职 / 装配）的先后**。目标态里顺序归 leader 的 team plan
（`stages[].depends_on`），人在面板上要做的只是"谁在编"。

顺序的唯一事实是会话 `lifecycle.order_roles`：前端只在**摘除**（`AgentTeamSetOrder`
带上既有 `order_policy`）时提交整张顺序表，不缓存、不乐观重排，每次动作后重拉视图
（`Bridge.AgentTeam*`）。

角色会话详情里，**未同步草稿独立成区**（`renderRoleDraftBlock`，见
`docs/devlog/2026-09-22-team-role-draft.md`）：草稿不混进"已发布"车道，而是排在既有
行之后、按 `round/unit` 成列，每行带 `is-draft` 类 + 「未同步」chip +
`data-draft-round/-unit/-kind` 凭据；记录表里对应的行同样标成草稿
（`.role-record-seq.is-draft` / `.role-record-cell.is-draft`，样式在 `styles.css`）。

记录表本身是**竖排**的（2026-10-03）：一条回合一行（行号 = `seq`，时间自上而下），
两栏 = main 车道 / 它自己那条车道；末尾接「草稿N」行（草稿还没有发布 `seq`，
不能冒充第 0 回合）。四类归属不变（`.role-record-cell.is-main/-own/-shared/-outside`）。
修前是"车道当行、回合号当列"的横向 `excel-grid`——回合一多，窄弹窗里要横向滚动才读得完，
而这块记录要回答的恰恰是"这位在时间轴上依次经历了什么"。

运行详情里还有一节**「正在做（实时）」**（`renderRoleLiveTools`，2026-10-03）：数据来自
`teammate.tool.started/completed` 事件的载荷（**不进快照**的瞬态，逐帧推送），一条一步、
最新在下。它是"此刻在做什么"，与下面的记录表（权威投影，拉取面）分工——两者不互相冒充。

判据只来自后端投影，前端不推演：会话工作区把 `draft_rows` 与 `main_rows/role_rows`
分列返回（`store/role_session.go` 的 `syncRoleDraft` / `readRoleSnapshot`），
**一轮结束时**的 `SyncRoleDraft` 才把草稿发布成 message（草稿行不带 seq，发布后
draft 文件删除）。所以「本轮完成」= 草稿变成已发布行、「本轮取消」= 草稿按未同步
原样留着——前端只渲染这份权威投影，不做回写。

## 主视图与右栏页面体系的分工

- 主视图（`对话 / 轨迹`）为会话页内分段（原 `dock-layout.js`、`seelex.dock.v1` 与
  `pageIdForLegacyView` 已随 F4 删除）；右栏全部七页由 `right-pages.js`
  的 `BUILTIN_PAGES` 统一注册与切换，不再维护第二份右栏页签表。
- `terminal` 是页面体系的第七页（`page-terminal.js`，Ctrl+7）：页面模块只搬
  `#terminal-panel` 节点；浮岛「终端」入口与 `Ctrl+7` 都经 `showRightPage("terminal")` 打开页面。
- 页面切换不写 localStorage；打开哪一页由 `rightPages.activeId()` 唯一持有。

## 工作台页

「目标」分区展示当前任务的工程目标证据面：

- **目标文本**：会话最近一条非空用户消息（本地派生，截断 120 字展示，title 全文）。
- **任务状态**：`snapshot.task.status` + `summary`（权威 TaskState）。
- **激活 skill**：`runtime.active_skills`（任务级 skill 激活权威投影）+ GOAL badge
  （`runtime.goal_skill_active`）。

无目标文本、无任务且无激活 skill 时整个分区隐藏；暂停 / 继续按钮由本页接线。
同页还有 Todo / Task / Subagent 内联摘要（`workbench-summary.js`）、工具记录柱图
（端口 `ToolRecordBoard`，按需拉取、不进快照）、团队观察（`team-board-view.js`）
与打点表（`runtime.work_table[].trace`）。下钻（目标 / 里程碑 / Work Item / 成员 /
「当前会话」chip）只发 `seelex:workbench-detail-open`，由 `app.js` 唯一转调详情子页。

## 资源页

整页是既有 `.code-split` 四态（预览 / 分隔 / 副页独占 / 28px 竖轨）：左侧内容详情
（`#code-split` 整节点搬入页面详情格，`page-files.js` 用模块级引用保住节点、关页
归还），右侧文件导航（搜索框 + 工作树，可收起为 28px 竖轨）。导航数据源
`Bridge.WorkspaceTree` / `Bridge.WorkspaceFileCount`（惰性目录展开）；搜索只遍历
已加载的树，目录不进入结果。树点击不读正文，只分发 `seelex:open-file-preview`
（唯一事件通道），由 `app.js` 转调既有 `openFilePreview`；聊天里点文件引用也走同一个
入口，且先 `showRightPage("files")` 让详情位就位。宽度记忆仍是
`seelex.preview-pane-width`（无固定上限，只受页面宽封顶），最后一个文件详情关闭后
详情位显示空态提示。旧的「隐藏工作树 / 提交记录」动作随三面板删除。文件预览的
渲染分派、沙箱 HTML、编辑面与 Ctrl+S 落盘仍归 `gui/frontend/dist/file-preview.js`
（模块说明见 [`../../../gui/frontend/README.md`](../../../gui/frontend/README.md)）。

## Git 页

提交列表 + 工作区更改常驻本页（不是子页、不弹窗）；一个工作区有多棵仓库时共用
一条仓库标签栏（`#git-repo-tabs`，模型与选中收敛在 `git-repos.js` 的
`buildRepoTabs` / `resolveSelectedRepo`；选择按工作区 ID 记忆、工作区切换即重置）。
提交行打开 `commit:<hash>` 详情子页（改动文件列表 + 每个文件的增删行数，只读，
不伪造行级 patch）；工作区更改行打开 `file:<path>` 只读预览子页；已删除文件不可点。
`WorkspaceChanges` 的唯一拉取方是本页，成功后广播 `seelex:workspace-changes`
（detail = `{repo, view}`），右栏概览的「变更」读数与文件详情 chip 的「看 diff」
只消费这一条事件；diff 渲染仍只有 `app.js` 的 `diff-view` 一条路。

## 子代理页

拓扑复用 `subagent-graph.js`；点节点只选中并更新信息卡（不跳转），信息卡上的
「查看会话」才经 `requestPage` 打开 `chat:<subID>` 会话详情子页（按轮分页、
自己的输入框、项目名 chip；端口 `SubagentSessionDetail` ≥1.5s 轮询，destroy 清理）。
不恢复子代理实时流式端口。

主区切到子会话后，`snapshot.session` 就是子会话、驱动也只按子会话根取回执；本页
按 `session-list-filter.js` 的 `isChildSessionRow` 识别「视图会话是已知子会话」，保留上
一份主会话模型继续渲染拓扑，并显示「回到主会话」入口。入口与「查看会话」共用同一条
`SUBAGENT_OPEN_SESSION_EVENT`（app.js 的 `openAgentConversation` / `closeAgentConversation`
是唯一路由）。详情子页的耗时是活体读数（运行中每轮询都会变），不进入会话面渲染签名，
由状态行的 `data-subagent-elapsed` 落点直接更新，避免每次轮询整页重建闪烁。app.js 随右栏模型推进主会话血缘 `mainSessionID`（`rightPages.setModel({ snapshot, mainSessionID })`），
并在切换在途（父快照残留 / 子快照刚到）保留父树缓存；主区顶部代理树条另有一个
“回到主会话”按钮（`#agent-tree-back`），只在子会话视图显示，点击复用 `closeAgentConversation`
回到主会话（与点击代理树主代理行同一条路由）。

## 设置页

`page-settings.js` 把 `index.html` 既有设置面（`#settings-page` 源节点，`.right-detail-source`）
搬进页面宿主；控制器装配由 `app.js` 的 `ensureSettingsView` 在页面挂载完成后经
`rightPages` 的 `onChange` 触发（唯一初始化点），页面模块不点击顶栏入口、不新建设置
控制器、不复制 DOM、不新增端口调用。页面剥离遮罩与 dialog 角色，`destroy` 归还节点
并恢复原状。

## 已退场的旧结构（历史）

- 旧 `right-tabpanel` 三面板（`status` / `workbench` / `code`）与旧
  `code-pane-tabs` 三平级页签（工作树 / 提交记录 / 工作区更改）**已删除**；
  零引用门禁：`legacy-status-page-zero-reference.test.mjs` /
  `legacy-workbench-page-zero-reference.test.mjs` /
  `legacy-code-page-zero-reference.test.mjs`。
- 旧二级弹窗（`goal-detail-modal` / `team-page-modal` / `role-session-modal`）已删除，
  三份内容改为 `.right-detail-source` 详情子页；门禁
  `legacy-detail-pages-zero-reference.test.mjs`。
- `#node-detail-modal` 与 `#settings-modal` 也已退场：节点详情改为 `node:<key>` 详情
  子页，设置改为设置页（`#settings-page` 源节点）；门禁
  `legacy-node-detail-and-settings-zero-reference.test.mjs` 钉住旧 id 在
  `index.html` / `app.js` / `styles.css` / `page-settings.js` 中零引用。

### 数据面刷新与仓库选择

- 资源页导航与 Git 页在**工作区切换**时重置并按需重拉；会话切换 / 快照刷新不重拉
  仓库清单（`WorkspaceGitRepos` 是 BFS + git 子进程，不挂在会话切换链上）。
- Git 页的提交列表与工作区更改由页面自己的刷新入口拉取；结果按「工作区根 + 代次」
  提交，过期响应不回写；失败保留旧数据并提示，不清空。
- 仓库选择按工作区 ID 记忆，工作区切换即重置；下钻（提交详情 / 提交内文件内容）
  沿用同一个选中仓库，四条 git 查询都带 `repo` 参数（`""`=工作区根）。
- 资源页文件详情按路径去重（同一文件重复点开只是激活，不重复读盘），工作区切换时
  随树清空。

### 提交记录数据面（后端）

`workspace.GitLog(root, limit)` 在 workspace root 内执行**固定 argv** 的
`git log --all --topo-order`（不经过 shell、带 5s 超时），取
`%H %h %an %ad %P %s`（`\x01` 分隔，主题放最后故可含任意字符），解析为结构化
`dto.GitLogResult`（`Commits[]`：hash/短 hash/作者/时间/`Parents[]`/标题，按拓扑序
新→旧）。不再取 `--graph` 的字符画前缀——泳道由前端按 `Parents` 算，拓扑事实
只有一份。非 git 仓库 / git 不可用时以 `Result.Error` 返回展示文案（不是 Go
error），避免 GUI toast 噪音。limit 默认 20、钳制上限 200。
接线：`workspace.Repo.GitLog` → `WorkspaceTreePort.GitLog` →
`application.Service.WorkspaceGitLog` → `Bridge.WorkspaceGitLog`。

### 提交详情数据面（后端）

`workspace.GitCommitDetail(root, hash, limit)` 回答"这次提交改了哪些文件"，
`workspace.GitCommitFileContent(root, hash, relPath, limit)` 回答"这个文件在这个
提交时是什么内容"。两者共用同一组收敛（路径基准、hash 形状校验、超时与失败文案、
可见性边界），所以放在同一个文件（`store/workspace/gitcommit.go`）里：

- **清单**由三条固定 argv 查询拼出：头部事实（`show --no-patch
  --pretty=format:` + 提交列表同一条字段口径）+ `show --format= --name-status -z
  --find-renames --diff-merges=first-parent --end-of-options <hash> -- .` +
  同参数换 `--numstat` 取 ±行数（按新路径与名状态对齐）。`--format=` 抑制头部是必需的：
  `--name-status`/`--numstat` 与 `--no-patch` 不能同时出现（git 直接报错），而
  `--diff-merges=first-parent` 让合并提交按首父给出差异（默认合并提交什么都不给）。
- **内容**读 git 对象库：`cat-file -t` 先确认是 blob（目录 tree 与子模块 gitlink
  不是文件，明确失败而不是把目录清单当正文），`cat-file -s` 取真实字节数（截断提示
  要说总数），`show` 读前 limit 字节并在读够后关掉读端。返回形状与工作树预览**完全
  相同**（`dto.FileContent`），因此前端两条通道共用一套渲染分派。
- **参数形状**：hash 必须是 4~64 位十六进制（修订表达式不受理；`--output=` 之类
  会被 git 当选项解析），进程侧再叠加 `--end-of-options` 与路径前的 `--`。
- **路径与可见性**：清单路径剥掉仓库根前缀（工作区根可能是仓库子目录），命中敏感
  文件名计入 `Filtered`（面板显式提示）；内容读取走 `sanitizeWorkspaceRelPath`
  ——与 `ReadFile` 同一条边界（相对路径、containment、忽略目录、敏感文件名）。

接线：`workspace.Repo.GitCommitDetail` → `WorkspaceTreePort.GitCommitDetail` →
`application.Service.WorkspaceGitCommitDetail` → `Bridge.WorkspaceGitCommitDetail`；
`workspace.Repo.GitCommitFileContent` → `WorkspaceFilePort.GitCommitFileContent` →
`application.Service.WorkspaceGitCommitFileContent` → `Bridge.WorkspaceGitCommitFileContent`。
（内容读取与预览读取同属文件端口：Application 侧 `workspaceFilePort()` 一处解析 root，
两条通道不可能解析到不同的工作区。）

### 工作区更改数据面（后端）

`workspace.GitChanges(root, limit)` 在 workspace root 内执行**固定 argv** 的
`git --no-optional-locks -C <root> status --porcelain=v1 -b -z -uall -- .`
（不经过 shell、带 8s 超时；`--no-optional-locks` 以只读方式取状态，不刷新索引、
不抢 index 锁）。用 `-z` 而不是默认输出：NUL 分隔且**不做引号转义**，含空格/中文
的路径原样返回，重命名是「新路径 NUL 旧路径」两条记录（默认输出会把非 ASCII
路径写成 `\344\270...` 转义序列，前端还得反解一套 C 风格转义）。`-- .` 把范围钉在
工作区子树内——只给 `-C 子目录` 时 git 仍会带出仓库里工作区之外的改动。

两处收敛都在 workspace 层做掉，不让展示层各自实现：

1. **路径基准**：git status 的路径以**仓库根**为基准，而面板以**工作区根**为基准
   （绑定的目录可能是仓库子目录）。这里按 `rev-parse --show-toplevel` 剥掉前缀，
   工作区之外的兄弟路径直接丢弃并计入 `Result.Filtered`。
2. **可见性边界**：与 ListTree/ReadFile 一致——路径任一环节命中敏感文件名
   （`accounts.yaml`、`*.local.yaml`）不展示并计入 `Filtered`（面板显式提示「另有 N
   条未展示」，不静默）。目录噪音边界交给 git 自己的 `.gitignore`：把
   `ignoreDirNames`（node_modules/dist/tmp…）也套上去，会连「被仓库跟踪的 dist/
   改动」一起藏掉，那是误报而不是降噪。

分类与统计只在后端解释一次：porcelain 的 XY → `dto.Change*`（modified/added/
deleted/renamed/copied/type_changed/conflicted/untracked，暂存侧优先），`Index`/
`Worktree` 两个单字符与 `Staged` 如实下发。`Total` 与四个计数统计的是**过滤后的
全部条目**（含被 limit 截断、未出现在 `Entries` 里的部分）——头部说的是工作区状态，
不是"本屏列了多少行"，列表自身的截断另有 `Truncated` 提示。limit 默认 200、钳制
上限 1000；解析预算 20000 条（`-uall` 在未收敛的仓库上能一次吐出上百 MB）。非 git
仓库 / git 不可用时以 `Result.Error` 返回展示文案（不是 Go error），避免 GUI toast
噪音；空仓库的分支头（`## No commits yet on main`）与分离头指针（`## HEAD (no
branch)`）都归一化成可展示的分支名。

接线：`workspace.Repo.GitChanges` → `WorkspaceTreePort.GitChanges` →
`application.Service.WorkspaceChanges` → `Bridge.WorkspaceChanges`。

## 历史检索

历史检索保留在 `#side-more` 折叠区（跨页面常驻），不并入任何页面：它是低频
检索操作，不应占据页面主空间。数据源 `Bridge.SearchHistory`（压缩栈索引 →
真实记录）。

## 依赖方向

```text
app.js（装配 + 快照推进 + 浮岛/快捷键接线）
  ├── right-pages.js（唯一注册表 / 路由 / 页签栏 / 起始引导 / 让位）
  │     ├── page-status.js ──► SnapshotOf / PerfStats / PromptLayers ──► requestPage("session:<id>")
  │     ├── page-workbench.js ──► ToolRecordBoard / Snapshot / UpdateWorkItemStatus
  │     │     └── seelex:workbench-detail-open ──► app.js ──► goal-detail / team:* / role:*
  │     ├── page-files.js ──► WorkspaceTree / WorkspaceFileCount
  │     │     └── seelex:open-file-preview ──► app.js ──► file-preview（#code-split）
  │     ├── page-git.js ──► WorkspaceGit* / WorkspaceChanges
  │     │     ├── requestPage("commit:<hash>" / "file:<path>")
  │     │     └── seelex:workspace-changes ──► 概览「变更」/ 文件 chip「看 diff」
  │     ├── page-subagent.js ──► SubagentSessionDetail ──► requestPage("chat:<subID>")
  │     ├── page-settings.js（搬运既有设置面，不新增端口）
  │     └── page-terminal.js（搬 #terminal-panel 节点；终端逻辑在 terminal-panel.js）
  └── bridge-api.js（Bridge 的唯一出口）
```

页面模块不反向 import app.js，也不互相 import；跨页打开只经 `requestPage`，
页面 → 宿主动作只经各自的单一 document 事件通道。让位与入场只经 `animateSpring`。
页面切换是本地 UI 状态，不进入 Snapshot；数据面全部来自后端权威源。

## Review 指南

- 页面清单是否仍只有 `right-pages.js` 一份；`data-right-jump` / 快捷键 / 起始引导
  是否都解析同一注册表，未知 id 是否回落 `status`。
- 新页面是否遵守 `mount(host, ports)` → `{update(model), destroy()}`；有没有订阅
  `seelex:event`、自建快照或轮询 `Snapshot`；`destroy` 是否取消定时器 / 订阅。
- 终端页是否只搬 `#terminal-panel` 节点、不重建 xterm 或复制会话状态；
  `legacy-terminal-page-zero-reference.test.mjs` 钉住"终端已不是旧停靠视图"。
- 跨页打开是否只走 `requestPage`；页面是否 import 了 app.js 或别的页面模块。
- 让位是否仍是类切换 + 几何即时更新；页面/页面段样式是否写了 `width` / `height` /
  `margin` 过渡（必须为零，弹簧只动 `opacity` / `transform`）。
- 主视图停靠布局必须保持“每个视图恰好属于一栏、激活页属于所在栏”不变量；脏存储
  回退默认布局（`normalizeDockState` 契约测试覆盖）。
- 页面不激活时不得继续拉数据；`destroy` 之后迟到的端口结果不得写回 DOM。
- 旧面板 / 旧弹窗是否真的零引用（`legacy-*-zero-reference.test.mjs` 全绿）。
- git log 查询是只读元数据：不得暴露 diff/补丁/文件内容；参数必须固定 argv。
- 提交详情（点开某条提交）同样是只读元数据：不得暴露补丁；hash 必须按形状校验
  （修订表达式与选项形状一律拒绝，进程侧叠加 `--end-of-options`）；提交内文件内容
  只走 `WorkspaceGitCommitFileContent`，且必须与工作树预览共用同一条可见性边界与
  同一套渲染分派——**不得**把历史版本塞进带编辑面的文件详情抽屉（同名文件会串台，
  一次 Ctrl+S 就能把历史版本写回工作区）。
- 工作区更改查询同样是只读元数据：不得暴露 diff/补丁/文件内容/blob；参数必须
  固定 argv，路径一律以**工作区根**为基准下发（仓库子目录即工作区根时要剥前缀），
  敏感文件名与工作区之外的路径必须过滤并计入 `Filtered`（不许静默丢弃）。
- 面板渲染文本全部 escape（commits 的 author/subject、改动路径/原路径、错误
  文案）；分叉只走 `tree-fork`（不许再引入字符画连线）。
- 文件预览的 **HTML 只读态**必须走沙箱 iframe（复用 `html-embed.js` 口径）：
  正文只进 `srcdoc`、`sandbox="allow-scripts"` 且**不给** `allow-same-origin`、srcdoc
  内嵌 CSP `default-src 'none'`；**不得**经 `purify.sanitize` + `innerHTML` 注入宿主
  DOM（会抹掉页面样式，也不再是沙箱）。编辑态仍是源码（`html` 在
  `EDITABLE_PREVIEW_KINDS` 里）。
- Agent Team 的旧两栏口径是历史：面板已退场，现行团队面只有工作台页的 teamwork 看板
  与 `role:<role>` 只读观察面。
- 工作区切换 / chat 结束时资源页导航与 Git 页提交 / 更改按需刷新；会话切换不重拉
  仓库清单，避免与 `ResumeSession` 抢宿主调用链。
- Git 页「工作区更改」只允许一个拉取方（`page-git.js`），其它读者只消费
  `seelex:workspace-changes`；不得新增第二次 `WorkspaceChanges` 调用。

## 测试

```text
node --test gui/frontend/dist/right-pages.test.mjs
node --test gui/frontend/dist/page-status.test.mjs gui/frontend/dist/page-workbench.test.mjs
node --test gui/frontend/dist/page-files.test.mjs gui/frontend/dist/page-git.test.mjs
node --test gui/frontend/dist/page-subagent.test.mjs gui/frontend/dist/page-settings.test.mjs
node --test gui/frontend/dist/legacy-*-zero-reference.test.mjs
node --test gui/frontend/dist/git-log-view.test.mjs gui/frontend/dist/file-preview.test.mjs
node --test gui/frontend/dist/workspace-changes.test.mjs gui/frontend/dist/tree-fork.test.mjs
go test ./store/workspace ./gui ./application/assembly/... -count=1
```

关键测试：`right-pages.test.mjs`（七页注册表 / 未知 id 回落 / Ctrl+1…7 映射 /
页签可关 / 全关起始引导 / 让位是类切换且无宽度过渡）、各 `page-*.test.mjs`
（页面消费端口、不订阅事件流、详情子页在页面内渲染、`destroy` 清理）、
`legacy-*-zero-reference.test.mjs`（旧面板 / 旧弹窗在 `index.html` / `app.js` /
`styles.css` 中零引用；`legacy-terminal-page-zero-reference.test.mjs` 钉住 terminal
已从 dock 视图移除、作为第七个内置页由 `page-terminal.js` 承载）、`git-log-view.test.mjs`（归一化/parents 泳道/SVG 渲染/
escape/截断/复制回调 + 提交详情归一化与渲染、三层下钻与返回、迟到结果丢弃、
没有加载器时不产生死链接）、`file-preview-render.test.mjs`（共用只读渲染入口：
分派、空/二进制/截断提示、认调用方给的 kind，mermaid 围栏换容器 + 库缺席时降级为
源码代码块；**F-7：`.html` 只读态 kind=html + 沙箱 iframe + 离线 CSP/无外链**）、
`file-preview.test.mjs`（分派/上限/编码基线/编辑资格；**F-7：`.html`.htm 移出
CODE_EXTENSIONS 且 `canEditPreview` 收 html**）、`file-preview-controller.test.mjs`
（Ctrl+S 是唯一写入、编辑态是源码），`mermaid-diagram.test.mjs`（mermaid 库缺席/渲染抛错/净化器缺席都降级为
源码代码块不白屏；在位时写入净化后的 SVG 并收起源码块）、`tree-fork.test.mjs`（树轨几何 +
泳道算法）、`store/workspace/gitlog_test.go`（解析、%P 父提交、非 git 仓库、limit 钳制、
集成）、`store/workspace/gitcommit_test.go`（名状态/numstat 解析、hash 形状、提交详情集成、
对象库读取与截断、目录与敏感路径拒绝）、`gui/bridge_test.go`（Bridge 转发 +
前端契约断言，含提交记录下钻接线）、
`application/assembly/integration/workspace_tree_usecase_test.go` 与
`application/assembly/integration/workspace_file_usecase_test.go`
（用例转发与后端能力缺失时的显式报错）。
