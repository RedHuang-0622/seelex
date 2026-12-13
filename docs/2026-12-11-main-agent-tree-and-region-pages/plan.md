# 主区会话页、代理树与侧页技能查看

> 状态：**已实施**（2026-12-11 落地 M1–M4b；2026-12-12 B8 将代理树数据源切换至 `execution.subagent_list` + 拓扑表里程碑，见 [`../2026-12-12-child-session-management/plan.md`](../2026-12-12-child-session-management/plan.md) §4.9）。
> 用户口径（已两次校正）：
> 1) **不恢复跨区拖拽**：侧页不能拖到中间，旧 dock 拖拽逻辑作废；
> 2) 对话/轨迹合成**一个会话页**，页内分段切换，不再两个页签；
> 3) mainagent/subagent 有**文件系统式树索引**（`project / mainagent / 里程碑 / subagent`）：树在主区左上角；swarm 时左栏是子代理拓扑，canvas 点节点 → 中间主区看该子代理会话详情，"详细对话查看" → 打开可 × 的副页会话；
> 4) 副页起始引导含一个与当前会话页同形的"同项目侧边会话（主会话）"入口，可 × 关闭；
> 5) 侧页支持**插件 Skill 的网页查看**（内置查看器，沙箱 iframe 口径），对话页要有指引，并支持**对话里的超链接在副页打开**。
> 前置事实源：`docs/2026-12-11-right-pages-refactor/plan.md`（七页注册表/详情子页/共享契约）、`docs/gui/api/frontend-ports.md`。
> **不改后端契约**；技能文档走既有 `ReadPluginDocument`，网页内容复用 `html-embed.js` 的沙箱口径。

## 0 工程纪律

- 契约先行：只动前端；数据读不到就停下来报告，不在前端自造第二份状态。
- 先红后绿：§3 每条缺陷/新能力必须先有会失败的 `node --test`。
- 单一实现：页面注册表只有 `right-pages.js`；代理树只有一份（复用 `subagent-graph.js` 投影与 `team-board-view` 里程碑判据）；技能文档渲染只有 `plugin-doc-view.js` 一份；网页沙箱只有 `html-embed.js` 的 `renderSandboxFrame` 一份。
- 分批边界：M1 动 `app.js`/`index.html`/`styles.css`（God 文件单车道，已运行）；M2/M3 动页面模块与左栏；M4 动技能查看与链接路由。每批全量绿再进下一批。
- 不 commit / push；不删用户数据；不触碰 `.seelex/`、`config/`、仓库根 `dist/`。

## 1 灵感 + 模型

### 1.1 外部灵感

- **Google Antigravity 的 Agent Manager**：左栏是代理/子代理树与拓扑，中间是当前代理会话，右侧是可关详情；节点选择切换中间会话。
- 既有 `subagent-graph.js`（拓扑 + 里程碑）与 `team-board-view.js`（里程碑/工作项）已是同一份树数据，只差"树形索引 + 点击路由"。
- **VS Code 的内置网页预览 / 文档面板**：第三方扩展文档可在侧面板打开，主区对话里的引用可跳转。

### 1.2 目标领域模型

| 概念 | 现状 | 目标 |
|---|---|---|
| 视图归属 | 右栏页面体系（七页 + 详情子页），中间是会话/轨迹 dock | 中间 = **一个会话页**（对话/轨迹分段）；右栏 = 页面体系；**两区不做拖拽交换**（用户裁决） |
| 对话/轨迹 | 两个 dock 视图、可各自拖走 | 一个会话页，页内分段 `对话 / 轨迹` |
| 代理树 | 仅子代理页拓扑 + 工作台列表 | 主区左上角**树索引**：`project / mainagent / 里程碑 / subagent`；swarm 时左栏为子代理拓扑，canvas 选节点驱动中间会话页 |
| 节点路由 | 无 | 节点 → 中间会话页；"详细对话查看" → 副页可 × 会话 |
| 起始引导 | 只列七页 | 追加"同项目主会话"入口（与当前会话页同形，可 ×） |
| Skill 文档 / 网页 | 只在左栏插件页内读 SKILL.md | 侧页**技能页**：`SKILL.md` 用 `plugin-doc-view.js`；**内置浏览器页**（`web:<url>`）用 iframe 打开 skill 起的本地服务页面（可视化/数据分析等实时页面），支持页面 → 本体会话的回传动作；对话里的 skill 引用与链接打开它们 |

### 1.3 可验收效果

1. 会话页只有一个页签（对话/轨迹是页内分段），不能被拆成两个视图。
2. 侧页拖到中间**不发生任何换区/交换**（保持现状；旧拖拽能力不恢复）。
3. 主区左上角出现代理树，路径可读（项目 > 主代理 > 里程碑 > 子代理），点节点切换中间会话页。
4. swarm（存在子代理）时左栏显示子代理拓扑；canvas 点节点 → 中间会话页显示该子代理会话；"详细对话查看" → 副页会话可 ×。
5. 副页起始引导有"同项目主会话"入口，点开是与当前会话页同形的侧边会话，可 × 关闭。
6. 副页内置浏览器可打开 skill 起的本地页面（如 `http://127.0.0.1:<port>/…`）：实时更新的可视化/数据分析页面在副页 iframe 里显示；SKILL.md 仍走既有文档渲染（`skill:<plugin>/<skill>`）。
7. 对话页对可查看的 Skill 给出指引：skill 引用渲染成可点击 chip（打开技能页），http(s)/localhost 链接点击后在副页内置浏览器打开，不离开当前会话。
8. 内置浏览器页面可通过受控 `postMessage` 向宿主回传动作（如"选择某个选项"→ 触发本体会话交互）；只接受来自当前查看器内文档的消息，协议与白名单在页面打开时固定。

### 1.4 伪代码

```text
# 会话页（M1）
conversationMode = "chat" | "trajectory"      # 页内分段，不再是 dock 视图
setMode(m): toggle panels; persist "seelex.conversation.mode"

# 代理树（M2）
paths = project -> mainagent(session) -> milestone(teamwork) -> subagent(subagent_tree)
selectNode(path): openAgentConversation(path)          # 中间会话页
detail(node): openPage("chat:"+subID, {region:"right"}) # 可 × 副页

# 起始引导（M3）
guide = pages + [{ title: "本项目主会话", mount: conversationPage(mainSession) }]

# 技能查看 + 内置浏览器 + 链接路由（M4）
openSkill(plugin, skill):
  doc  = invoke("ReadPluginDocument", plugin, "skill", skill)   # 既有端口
  openPage("skill:"+plugin+"/"+skill, region:"right")            # plugin-doc-view 渲染
openWeb(url):
  # 只允许 http(s) 与 localhost；skill 起的本地服务页面走这里
  page = openPage("web:"+url, {region:"right"})
  page.mount: iframe src=url（独立 origin；不写 allow-same-origin 之外的越权）
  page → host: postMessage({type:"seelex.action", ...}) 受控回传（仅当前 viewer 文档）
conversationLink(click):
  if skillRef: openSkill(...)
  else if allowedUrl: openWeb(url)
  else: 保持现状（不接管）
```

### 1.5 设计模式

- **聚合根 / 单一状态源**：会话页模式归会话页模块；页面与详情归 `right-pages.js`。
- **注册表**：代理树节点类型（project/mainagent/milestone/subagent）只在树模块一处枚举。
- **结构满足**：会话页复用既有 `#conversation-shell` / `#trajectory` 节点；技能网页复用 `html-embed.js`，不写第二套沙箱。
- **策略收敛**：链接路由只在会话页一处判定（skill / http(s) / 其它），其它模块不各写一份。

## 2 架构

```mermaid
flowchart TB
    subgraph MAIN["主区"]
        CONV["会话页<br/>对话|轨迹 分段"]
        TREE["代理树（左上角，swarm 时左栏拓扑）"]
    end
    subgraph RIGHT["副区（右栏）"]
        PAGES["状态/工作台/资源/Git/子代理/设置/终端"]
        DETAIL["详情子页（可 ×）"]
        SKILL["技能查看页 skill:*"]
        WEB["网页查看页 web:*（沙箱 iframe）"]
        GUIDE["起始引导（页面 + 本项目主会话）"]
    end
    REG["right-pages.js<br/>页面注册表/详情子页"]
    APP["app.js<br/>装配/数据推进/链接路由"]
    SNAP["Snapshot<br/>sessions/subagent_tree/teamwork_board/work_table"]
    DOC["plugin-doc-view.js<br/>SKILL.md 渲染（唯一）"]
    EMBED["html-embed.js<br/>renderSandboxFrame（唯一沙箱）"]
    SUBG["subagent-graph.js<br/>拓扑投影（复用）"]

    APP --> REG
    REG --> PAGES
    REG --> DETAIL
    REG --> SKILL
    REG --> WEB
    REG --> GUIDE
    MAIN --> CONV
    MAIN --> TREE
    APP --> SNAP
    TREE --> SNAP
    TREE --> SUBG
    CONV --> SNAP
    SKILL --> DOC
    WEB --> EMBED
```

```mermaid
sequenceDiagram
    participant U as 用户
    participant T as 代理树
    participant C as 会话页
    participant R as right-pages.js
    participant B as Bridge（既有端口）
    U->>T: 点 subagent 节点
    T->>R: openPage("agent:<subID>", region="main")
    R->>C: mount(host) + update(model)
    C->>B: ConversationChat / GetSessionTranscript（既有）
    U->>T: 详细对话查看
    T->>R: openPage("chat:<subID>", region="right")
    U->>C: 点技能引用 / 链接
    C->>R: openPage("skill:<plugin>/<skill>", region="right")
    R->>B: ReadPluginDocument（既有）
```

## 3 现状与缺陷

| # | 现象 | 根因 | 红测 |
|---|---|---|---|
| D1 | 对话/轨迹是两个视图 | `dock-layout.js` `VIEW_META` / `DEFAULT_DOCK_STATE` 把它们当两个视图 | `conversation-page.test.mjs`：会话页只有一个页面 id，页内模式切换 `chat/trajectory` |
| D2 | 无代理树索引 | 只有 `subagent-graph.js` 的拓扑画布与工作台列表 | `agent-tree.test.mjs`：树含 project/mainagent/milestone/subagent 四层与路径；点节点发打开事件 |
| D3 | 副页引导无会话入口 | `right-pages.js` 引导只遍历 `BUILTIN_PAGES` | `right-pages.test.mjs`：引导含"本项目主会话"入口 |
| D4 | 技能只有左栏内读 SKILL.md、无网页查看 | 无技能查看页；`html-embed` 只服务文件预览 | `skill-viewer.test.mjs`：SKILL.md 与 HTML 资源都能在副页打开；沙箱参数正确 |
| D5 | 对话里的链接离开当前会话/不可点 | 对话渲染未拦截链接与技能引用 | `conversation-link-routing.test.mjs`：skill 引用与 http(s) 打开副页，不外跳 |

**用户裁决（非缺陷）**：侧页拖到中间**保持不支持**；旧 dock 跨区拖拽能力不再恢复。

## 4 里程碑

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| **M1 会话页 + dock 退役**（已实施） | 对话/轨迹合成一个会话页（分段控件）；移除 `dock-layout.js` 的 trajectory/右栏假视图；dock 状态机退役 | D1 转绿；全量 `node --test` 绿 |
| **M2 代理树 + swarm 联动** | 主区左上角树索引（project/mainagent/里程碑/subagent，复用 subagent_graph/team_board 投影）；swarm 时左栏拓扑；节点 → 中间会话页；"详细对话查看" → 副页可 × | D2 转绿；浏览器节点点击/详情打开 |
| **M3 起始引导主会话** | 引导追加"本项目主会话"入口，打开与当前会话页同形的侧边会话页（可 ×） | D3 转绿 |
| **M4 技能页 + 内置浏览器 + 链接路由** | `skill:<plugin>/<skill>` 技能页（`SKILL.md` 用 `plugin-doc-view`）；`web:<url>` 内置浏览器页（iframe 打开 skill 起的本地服务/网页，带刷新/关闭）；对话页 skill 引用 chip 与 http(s) 链接在副页打开 | D4/D5 转绿；浏览器实拍打开与关闭 |
| **M4b 页面 → 宿主回传动作** | 内置浏览器页经受控 `postMessage` 回传"用户选项"等动作，宿主把它映射为本体会话交互（写 composer / 提交一轮）；只接受当前 viewer 文档的消息，动作白名单 | 用例：伪造来源被拒；白名单动作触发一次会话提交 |

**依赖**：M1 →（M2 ∥ M3 ∥ M4）。M2/M3/M4 共用右栏页面体系，互不冲突（各自动自己的页面模块）。

## 5 验证与保障

- 全量 `node --test gui/frontend/dist/*.test.mjs`；`git diff --check`；命名门禁。
- 浏览器实拍：分段切换、树节点切换、副页 ×、技能页打开、对话链接在副页打开。
- 安全：内置浏览器页用独立 `<iframe src>`（本地 skill 服务/网页），**不得**把宿主页面脚本注入其中、不得给宿主同源能力；页面 → 宿主只接受 `event.source === iframe.contentWindow` 的消息，动作走白名单（如 `seelex.submit` / `seelex.selectOption`），不暴露任意 invoke；对话链接只接管 http(s) 与 localhost，其它协议保持现状。
- 安全（文档）：`SKILL.md` 仍走 `plugin-doc-view.js` 的 markdown→DOMPurify 口径，不直接 innerHTML 原始 HTML。
- 反孤立：新页面必须注册进 `right-pages.js`；`plugin-doc-view.js` / `html-embed.js` 不得出现第二份。

## 6 红测复跑

| 缺陷 | 红测 | 改后 |
|---|---|---|
| D1 | `conversation-page.test.mjs` | 绿 |
| D2 | `agent-tree.test.mjs` | 绿 |
| D3 | `right-pages.test.mjs`（引导会话入口） | 绿 |
| D4 | `skill-viewer.test.mjs` | 绿 |
| D5 | `conversation-link-routing.test.mjs` | 绿 |

复跑：`node --test gui/frontend/dist/*.test.mjs`。
判定标准：行为变正确，不是断言被放宽。
