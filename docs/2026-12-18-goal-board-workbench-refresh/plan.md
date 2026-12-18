# 目标看板 + 右栏工作台 刷新（详情页关闭唯一化 / 层级压平 / 组件统一 / 图标化 / 工作台删打点表）

> 一次性工作包：实现记录与阶段性验收用。长期事实仍以代码与测试为准。
> 范围：**只做「目标看板 + 右栏工作台」这一张能力面**（右栏「目标详情」详情页 + 右栏「工作台」页）。

## 0 工程纪律

- **契约先行、先红后绿**：先写红测（新增 `gui/frontend/dist/goal-detail-layout.test.mjs`；翻新 `gui/frontend/dist/page-workbench.test.mjs` 的打点表断言），贴出首次失败命令原文，再改实现。
- **单一实现**：分区抬头（图标 + 标题 + 计数）当前只有一份实现，在 `page-workbench.js` 的 `sectionHeadHtml`。目标详情页要用同一套抬头，就必须**复用**它而不是再写一份 → 抽到新模块 `gui/frontend/dist/section-head.js`，两个页面共用。
- **图标只走注册表**：只用 `icon-registry.js` 的 `ICON_NAMES` 已注册语义名，不新增未注册名；图标必须配可访问名称（`sr-only` 文本 / `aria-label` / `title`），不得用图标吞掉可访问名称。
- **删除顺序**：先让红测转绿（停引用），再删实现（工作台打点表、目标详情页内 ✕），最后跑零引用门禁（`legacy-detail-pages-zero-reference.test.mjs` / `legacy-workbench-page-zero-reference.test.mjs`）。
- **破坏性变更必须写迁移口径**：见 §4「破坏性变更与迁移」。
- **边界（硬约束）**：
  - 本批**不改任何 Go 文件**；
  - 不碰他人独占文件：`components.js` / `conversation-view.js` / `chat-view.js` / `client-state.js` / `tool-presenters.js`；
  - 不 commit / 不 push；不 `make clean|release|rebuild-gui`；不删改 `.seelex/`、`config/*.yaml`、`dist/` 内配置副本；
  - `docs/gui/CHANGELOG.md` 由根 Agent 统一收口，本批不改。
- **编码**：UTF-8 无 BOM、LF 换行（仓库 `.gitattributes` 统一 `eol=lf`），注释用中文，代码标识保持原文。

## 1 灵感 + 模型

### 1.1 外部灵感来源

| 来源 | 抄哪一条 | 落到本仓库的哪一处 |
|---|---|---|
| VS Code / JetBrains 的 **secondary page**（详情子页） | 页签栏自带关闭，页内**不再**放第二个 ✕（两个关闭会让用户犹豫按哪个） | 目标详情页关页只走右栏页签 `×`（`right-pages.js` 的 `openPage` 生成的 `.right-page-tab-close`） |
| Narabe-uta（选 / 齐 / 分 / 开） | 「齐」= 抬头语言全站一致；「开」= 留白与分组靠发丝线，不靠卡片套卡片 | 目标详情分区头复用 `workbench-block-head`（图标 + 标题 + 计数），卡片壳退场 |
| 单一事实一处（信息架构） | 同一事实不在两处各写一遍展示 | 工作台任务行已有「打点条数」，再挂一张打点表是同一事实的第二处展示 → 删表，条数留在行上 |

### 1.2 目标领域模型（愿景描述）

目标详情页是**右栏的一个详情子页**（不是浮层，也不是「卡片里的卡片」）：

- **壳**：右栏页签（自带 `×`）→ 详情源节点 `#goal-detail-page`（页头 + 内容区）。
- **内容区结构只有两级**：**分组容器**（分区 / 帧）+ **直属内容**（抬头、表格、列表）。禁止「容器 → 容器 → 容器」。
- **元信息表达**：能用已注册图标表达的（状态、时间、类型、当前标记）一律图标化；文字只保留真正要读的正文（标题、目标正文、完成条件、非目标范围、打点内容）。
- **工作台页**：目标 / 任务 / 工具记录三块，分区头同一套语言；不再有第四块「打点表」。

### 1.3 需要达到的效果（可验收）

1. 目标详情页**只有一个关闭入口**（右栏页签 `×`）；面板内不再有 `✕`。
2. 目标详情内容区的**容器嵌套 ≤ 2**（DOM 结构断言钉住）。
3. 目标详情与工作台页**共用同一套分区抬头**（图标 + 标题 + 计数）。
4. 目标详情里的**状态 / 时间 / 类型**改为图标 + 可访问名称；冗余小字说明行删除。
5. 工作台页**不再有打点表**；工具记录保留（与任务不重复，见 §1.5）。

### 1.4 伪代码（判定与调用链的关键分支）

```text
openGoalDetail():
  openDetailPage("goal-detail", "goal-detail-page", "目标详情")   # 页签自带 ×，页内不再放第二个 ×
  refreshGoalDetail()

refreshGoalDetail():
  if not rightPages.isOpen("goal-detail"): return                  # 可见性判据只有一处
  body = lastGoalView.governance ? renderGoalDetail(...) : ""
  view.innerHTML = body                                           # 空态不留旧内容

renderGoalDetail(governance, goalText, activeTab):
  frames = governance.stack
  if frames is empty: return ""
  parts = []
  if len(frames) > 1:
    parts += section( head(sectionHead("layer", "活动栈", count=len(frames))), body(stackTable(frames)) )
  for index, frame in frames:
    parts += frameSection(frame, isTop = index == last, activeTab)
  if goalText != "":
    parts += section( head(sectionHead("prompt", "最近一次输入")), body(text(goalText)) )
  return div.goal-detail(parts)          # 容器 → 直属内容；容器不再套容器

frameSection(frame, isTop, activeTab):
  return section.goal-detail-frame(
    header.goal-detail-frame-head( seq, title, flags(status icon, current icon), tabs ),
    div.goal-detail-panel[overview|criteria|marks]   # tabpanel 是内容区，不是分组容器
  )
```

### 1.5 采用的设计模式

| 模式 | 解决什么问题 |
|---|---|
| Adapter（`openDetailPage` 既有助手） | 目标详情是右栏页面而非浮层：源节点搬进页面宿主、关页归还，node-detail / role-session 的同构语义原样保留 |
| Extract Module（新 `section-head.js`） | 「分区抬头」是跨页共享原语；不抽出来就会有两份实现（§8 单一实现） |
| Null Object / 常驻面板 | 三个 tabpanel 恒定渲染，靠 `is-active` 切换：切页零 DOM 重排，判据只有 CSS 一处 |
| Facade（`right-pages.js` 的 `.right-page-tab-close`） | 页面关闭语义只有一份：页签 `×`；页内不再复制第二份 |

### 1.6 需要改动的文件（分层清单）

**生产实现**

| 文件 | 改动 |
|---|---|
| `gui/frontend/dist/section-head.js`（新增） | 抽出分区抬头唯一实现 `sectionHeadHtml(iconName, title, countText, countTitle)` |
| `gui/frontend/dist/page-workbench.js` | 删打点表（`tracePoints` / `traceHtml` / trace 分区宿主 / `[data-wb-trace-table]` 样式）；删随之无用的 import（`team-board-view.formatEventTime`、`work-table.workItemStatusLabel/workTableView`）；本地 `sectionHeadHtml` 改为 import 共享实现 |
| `gui/frontend/dist/goal-board-view.js` | 目标详情重构：删 `goal-detail-frame-top` / `goal-detail-panels` 两层包装；分区头改用共享 `sectionHeadHtml`；状态 / 时间 / 类型 / 当前标记图标化（保留可访问名称）；删 `goal-detail-section-title` 小字说明行 |
| `gui/frontend/dist/app.js` | 删 `goal-detail-close` 元素注册与面板内关闭按钮接线；删 `closeGoalDetail`（第二份关闭路径）；详情页头去掉冗余 eyebrow 小字 |
| `gui/frontend/dist/index.html` | 目标详情源节点删 `#goal-detail-close` 按钮 |
| `gui/frontend/dist/styles.css` | 删 `.goal-detail-frame-top` / `.goal-detail-panels` / `.goal-detail-section-title` 规则；新增 `.goal-detail-flag` 等图标件规则；不加裸 px 圆角、不给 `.goal-detail-frame` 加单侧 border-left |

**测试**

| 文件 | 改动 |
|---|---|
| `gui/frontend/dist/goal-detail-layout.test.mjs`（新增） | 本批红测：关闭入口唯一 / 容器嵌套 ≤ 2 / 分区头统一 / 图标化 / 工作台打点表退场 |
| `gui/frontend/dist/page-workbench.test.mjs`（翻新） | 打点表断言改为「已退场」断言；保留 marquee 与端口接线断言 |
| `gui/frontend/dist/legacy-detail-pages-zero-reference.test.mjs`（翻新） | 「关闭函数改成关页面」断言改为「目标详情不得有第二个关闭入口」 |

**文档**

| 文件 | 改动 |
|---|---|
| `gui/frontend/README.md` | 工作台页 / 目标详情页描述同步（打点表退场、详情页层级与图标化、`section-head.js` 新模块行） |
| `docs/gui/CHANGELOG.md` | **不改**（根 Agent 收口） |

## 2 调研依据与架构

### 2.1 外部条款 / 仓库既有事实摘要

- **右栏页签自带关闭**：`right-pages.js` 的 `openPage` 为每个页面生成 `button.right-page-tab-close`（`×`，`aria-label="关闭 <title>"`），点击走 `closePage(key)`。这是页面体系的既有关闭语义，**覆盖全部页面**。
- **目标详情页是右栏页面**：`app.js` 的 `openDetailPage("goal-detail", "goal-detail-page", "目标详情")` 把源节点搬进 `rightPages.openPage` 的页面宿主；可见性判据是 `rightPages.isOpen("goal-detail")`。因此页签 `×` 必然可用 → 页内 `✕` 是重复入口。
- **同一份抬头已有实现**：`page-workbench.js` 的 `sectionHeadHtml` 生成 `workbench-block-head`（图标 + `h3` + 计数胶囊）；`workbench-summary.js` 的两块摘要用同一 class；`styles.css` 里 `.workbench-block-head` 是全局规则。
- **图标注册表**：`icon-registry.js` 的 `ICON_NAMES` 已注册约 90 个语义名（含 `layer` / `clock` / `milestone` / `star` / `check` / `info` / `error` / `timeline` / `source` / `prompt` 等），语义名 → 形状只有这一处判据。

### 2.2 包级架构图（依赖方向）

```mermaid
graph TD
  subgraph dist["gui/frontend/dist"]
    APP["app.js<br/>（装配 / 接线）"]
    RP["right-pages.js<br/>（页面注册表 / 页签 ×）"]
    PW["page-workbench.js<br/>（工作台页）"]
    GV["goal-board-view.js<br/>（目标面板 / 详情渲染件）"]
    SH["section-head.js<br/>（分区抬头唯一实现 · 新增）"]
    GS["goal-stack-view.js<br/>（活动栈表）"]
    TR["tool-record-board.js<br/>（工具记录柱图）"]
    WS["workbench-summary.js<br/>（待办 / 后台任务摘要）"]
    COMP["components.js<br/>（escapeHtml / icon）"]
    IR["icon-registry.js<br/>（图标语义名注册表）"]
  end

  APP --> RP
  APP --> GV
  RP --> PW
  RP --> COMP
  PW --> GV
  PW --> WS
  PW --> TR
  PW --> SH
  GV --> SH
  GV --> GS
  GV --> COMP
  SH --> COMP
  COMP --> IR
  PW -. "删除打点表后不再依赖" .-> TBV["team-board-view.js"]
```

> 依赖方向保持单向：`app.js → right-pages.js → page-workbench.js → goal-board-view.js → section-head.js → components.js`。
> `section-head.js` 只依赖 `components.js`（零业务依赖），不反向依赖任何页面模块。

### 2.3 数据流 / 时序图（判定发生点）

```mermaid
sequenceDiagram
  participant U as 用户
  participant WB as page-workbench.js
  participant GB as goal-board-view.js
  participant AP as app.js
  participant RP as right-pages.js

  U->>WB: 点「目标」看板卡片
  WB->>WB: emitDetail({kind:"goal"})
  WB-->>AP: seelex:workbench-detail-open
  AP->>RP: openPage("goal-detail", …)
  RP->>AP: 生成页签（含 × 关闭按钮）
  AP->>AP: openDetailPage 搬源节点 → refreshGoalDetail
  AP->>GB: renderGoalDetail(governance, goalText, tab)
  GB->>GB: ① 容器嵌套 ≤ 2（§1.4 结构）
  GB->>GB: ② 分区头 = sectionHeadHtml（共享实现）
  GB->>GB: ③ 状态/时间/类型 → 已注册图标 + 可访问名称
  GB-->>AP: HTML
  AP->>AP: view.innerHTML = body
  U->>RP: 点页签 ×（唯一关闭入口）
  RP->>AP: closePage("goal-detail") → destroy 归还源节点
```

## 3 现状与缺陷

### 3.1 现状结构

- 目标详情（`index.html:1055-1060`）：`.right-detail-source > .modal-card.goal-detail-card > (.modal-header > 标题槽 + #goal-detail-close ✕) + #goal-detail-view`。
- 详情正文（`goal-board-view.js` 的 `renderGoalDetail`）：
  `.goal-detail > (.goal-detail-section > .goal-detail-section-title + 栈表) + (.goal-detail-frame > .goal-detail-frame-top > (.goal-detail-frame-head + .goal-detail-tabs) + .goal-detail-panels > .goal-detail-panel > table.goal-detail-table > tbody > tr > th/td) + (.goal-detail-section > .goal-detail-section-title + .goal-detail-text)`。
- 工作台页（`page-workbench.js`）：`goal / error / tasks / tools / trace` 五个宿主；`trace` 分区用 `team-table` + `[data-wb-trace-table]` 专属列宽样式（与工作台其余部分的 `workbench-block` 语言不同族）。

### 3.2 缺陷表

| # | 现象 | 根因（文件:行） | 能证明它的红测 |
|---|---|---|---|
| D1 | 目标详情有两个关闭入口：右栏页签上的 `×` 与面板内容里的 `✕`，两者都关同一页 | `index.html:1057` 的 `#goal-detail-close` 与 `right-pages.js` 的 `.right-page-tab-close` 并存；`app.js:4196` 另有一份 `closeGoalDetail` | `goal-detail-layout.test.mjs` › 「目标详情只有一个关闭入口：页内 ✕ 与第二份关闭路径都退场」 |
| D2 | 目标详情多层嵌套：页壳 → 内容 → 帧 → 帧头 / 面板容器 → 面板 → 表 → 表行 | `goal-board-view.js:271-295` 的 `.goal-detail-frame-top` 与 `.goal-detail-panels` 两层纯包装 | `goal-detail-layout.test.mjs` › 「目标详情的分组容器嵌套不超过两层」 |
| D3 | 目标详情分区头是另一套小字样式（全大写等宽小字 + 说明括号），与工作台页的图标抬头不同族 | `goal-board-view.js` 的 `goal-detail-section-title` | `goal-detail-layout.test.mjs` › 「分区头复用工作台那套图标 + 标题 + 计数抬头」 |
| D4 | 元信息写成大写英文文字胶囊（`ACTIVE`）与冗余说明小字（「活动栈总览（2 帧，栈底 → 栈顶）」），窄栏里全是小字 | `goal-board-view.js:218`、`:250` 的状态 chip | `goal-detail-layout.test.mjs` › 「状态 / 时间 / 类型改用已注册图标，并保留可访问名称」 |
| D5 | 工作台页挂了一张与右栏其它页不同族的打点表（`team-table` + 专属列宽样式），且与任务行的「打点条数」是同一事实的第二处展示 | `page-workbench.js:157` `tracePoints` / `:197` `traceHtml` / `:66-79` 的 `[data-wb-trace-table]` 样式 | `page-workbench.test.mjs` › 「打点表已退场：页面不再渲染 trace 分区」；`goal-detail-layout.test.mjs` › 「工作台页不再保留打点表实现」 |

> 没有红测的缺陷不算缺陷：上表每条都给出将会失败的用例名。

## 4 里程碑与测试

### 4.1 里程碑（每步带验收门）

| 步骤 | 内容 | 验收门 |
|---|---|---|
| M1 | 写红测（新增 `goal-detail-layout.test.mjs`；翻新 `page-workbench.test.mjs` 的打点表断言；翻新 `legacy-detail-pages-zero-reference.test.mjs` 的关闭入口断言） | 红测全红，且失败原因逐条对应 §3.2 的 D1…D5 |
| M2 | 抽出 `section-head.js`，`page-workbench.js` 改为 import（不再本地留一份） | `page-workbench.test.mjs` 仍绿；`section-head.js` 可达（`dist-module-reachability.test.mjs` 绿） |
| M3 | 目标详情重构：删两层包装 + 分区头统一 + 图标化 | 新增红测转绿；`goal-board-view.test.mjs` 同步翻新后绿 |
| M4 | 关闭入口唯一化：删 `#goal-detail-close`、删 `closeGoalDetail`、删 elements 注册 | 新增红测转绿；`element-registry.test.mjs` / `legacy-detail-pages-zero-reference.test.mjs` 绿 |
| M5 | 工作台删打点表（含样式与随之无用的 import） | `page-workbench.test.mjs` 绿；`goal-detail-layout.test.mjs` 绿 |
| M6 | 文档同步（`gui/frontend/README.md`） | README 与实现一致（不再提「打点表」）；链接存在 |

### 4.2 新增测试设置

**新增 `gui/frontend/dist/goal-detail-layout.test.mjs`**（纯渲染件 + 源码级断言，不依赖 jsdom）：

| 用例 | 判据 |
|---|---|
| 目标详情只有一个关闭入口 | `index.html` 目标详情源节点内无 `#goal-detail-close`、无 `data-icon="close"`；`app.js` 不再注册/引用 `goal-detail-close`、不再定义 `closeGoalDetail`；`node-detail-close` / `role-session-close` 原样保留（未误伤） |
| 目标详情的分组容器嵌套不超过两层 | 自写标签栈解析器统计「分组容器」祖先链，最大长度 ≤ 2（容器白名单：`goal-detail` / `goal-detail-section` / `goal-detail-frame` / `goal-detail-frame-top` / `goal-detail-panels`） |
| 目标详情不再有纯包装层 | 输出不含 `goal-detail-frame-top` / `goal-detail-panels` |
| 分区头复用工作台那套抬头 | 分区头结构为 `workbench-block-head` + `workbench-block-title` + 图标 + `h3` + 可选 `workbench-block-count`；不再出现 `goal-detail-section-title` |
| 状态 / 时间 / 类型改用已注册图标 | 状态位输出图标 + `sr-only`/title；时间行带 `clock` 图标；kind 用图标；源码里用到的图标名全部在 `ICON_NAMES` 内 |
| 工作台页不再保留打点表实现 | `page-workbench.js` 不含 `tracePoints` / `traceHtml` / `data-wb-trace-table`；渲染结果无 trace 分区 |

**结构断言怎么算**（写进用例注释，避免口径漂移）：
「分组容器」= **承担视觉分组**（自带边框 / 底色 / 留白分组）的元素；表格本身与 `tabpanel`（内容切换区）不是分组容器，只算内容。

### 4.3 旧测试翻新清单（逐个文件）

| 文件 | 动作 | 说明 |
|---|---|---|
| `gui/frontend/dist/page-workbench.test.mjs` | **改写** | 「打点表列结构固定为 时间/事件/操作者/说明」整条删除，改为「打点表已退场」断言（页面不再渲染 trace 分区、源码不再有打点表实现）；「从 model.snapshot 渲染等价」里删 `section(host,"trace")` 断言；自适应用例删 `[data-wb-trace-table]{table-layout:fixed}` 断言，保留 marquee / 单列网格 / reduced-motion 断言 |
| `gui/frontend/dist/legacy-detail-pages-zero-reference.test.mjs` | **改写** | 「关闭函数改成关页面」中关于 `closeGoalDetail` 的断言改为「目标详情页不得有第二个关闭入口」；`closeRoleSessionDetail` 断言保留 |
| `gui/frontend/dist/goal-board-view.test.mjs` | **改写（最小）** | 详情用例的标签断言从 `<th scope="row">X</th>` 改为「键列仍是属性名」的新写法（键名与取值事实不变）；「当前目标」标记改为图标 + 可访问文本后同步断言 |
| `gui/frontend/dist/narabe-uta-layout.test.mjs` | **保留** | 断言的 `.goal-detail-tab.is-active` / `.goal-detail-table--split` / `.goal-detail-mark` 网格 / `.goal-detail-card > .modal-header` 均保留不动 |
| `gui/frontend/dist/shape-spacing.test.mjs` | **保留** | `.goal-detail-frame` 不得有单侧 border-left、`.goal-governance` 必须 transparent —— 本批不触碰 |
| `gui/frontend/dist/element-registry.test.mjs` | **保留** | 删掉 `goal-detail-close` 后注册表与 `index.html` 仍然一一对应（两侧同时删） |

### 4.4 破坏性变更与迁移

| 变更 | 影响面 | 迁移口径 |
|---|---|---|
| 工作台页删除「打点表」分区 | 右栏工作台页少一块；打点数据仍在 `snapshot.runtime.work_table[].trace`（未删数据，只是不再以此形态展示）；任务行的「打点条数」与悬停全文仍在 | 无配置项、无持久化格式变化；旧 `data-wb-trace-table` / `data-wb-trace-row` DOM 选择器若被外部脚本依赖需改用 `[data-workbench-row]`（仓库内已无其它引用） |
| 目标详情页删除面板内 `✕` | 关页改由右栏页签 `×` 完成（同一页、同一语义） | `node-detail-close` / `role-session-close` **不变**；本批不通用化（通用化需覆盖测试，另行裁决） |
| 目标详情 `#goal-detail-close` id 退场 | `app.js` elements 注册表同步删除；`index.html` 同步删除 | `element-registry.test.mjs` 保证两侧不再悬空 |

## 5 验证与保障

### 5.1 lint 与结构门禁清单

```text
node --test gui/frontend/dist/*.test.mjs     # PowerShell: Get-ChildItem gui/frontend/dist/*.test.mjs | % { $_.FullName } 传给 node
gofmt -l .                                  # 本批不改 Go，仅作基线声明
go build ./...                               # 同上（基线）
```

### 5.2 性能

- 目标详情渲染件数不增：删掉两层包装后节点数减少（每帧少 2 个包裹元素），DOM 规模下降。
- 图标化不引入新请求：图标走 `icon-registry.js` 内嵌路径数据。

### 5.3 锁竞争 / 数据竞争

- 本批只改纯渲染件与静态标记，无并发面变更（渲染件无状态、无订阅）。
- `-race` 属 Go 侧范围，本批未改 Go，不声称已执行。

### 5.4 上游接入口（谁消费新能力）

- 分区抬头共享实现：`page-workbench.js`（目标 / 任务 / 工具记录三块）与 `goal-board-view.js`（活动栈 / 最近一次输入两块）共用 `section-head.js` → 由 `goal-detail-layout.test.mjs` 断言「两处都 import 同一份，且源码里不再有第二份 `sectionHeadHtml` 定义」。
- 关闭入口唯一：`right-pages.js` 的 `.right-page-tab-close` → 由 `right-pages.test.mjs` 既有断言 + 新增断言「目标详情页的页签确实带 `×`」共同证明。
- 图标化：`goal-board-view.js` 产出的详情 HTML → 由 `goal-board-view.test.mjs`（值仍可见）+ 新增断言（图标 + 可访问名称）共同证明。

### 5.5 反孤立门禁

- 新增符号 `sectionHeadHtml` 必须有 ≥ 2 个消费者 → 由「源码里 `sectionHeadHtml` 的定义只有一处、引用至少两处」断言钉住。
- 被删符号（`tracePoints` / `traceHtml` / `closeGoalDetail` / `goal-detail-close` / `goal-detail-frame-top` / `goal-detail-panels` / `goal-detail-section-title`）必须零引用 → 由 §4.3 的翻新断言 + `legacy-*-zero-reference` 门禁钉住。

## 6 红测复跑

| 缺陷 | 红测 | 期望结果 | 未转绿时的归属 |
|---|---|---|---|
| D1 | `goal-detail-layout.test.mjs` › 「目标详情只有一个关闭入口」 | 页内无 `✕`、`app.js` 无第二份关闭路径 | 目标详情 / app.js 接线 |
| D2 | 同文件 › 「目标详情的分组容器嵌套不超过两层」 | 最大容器链 ≤ 2 | `goal-board-view.js` 结构 |
| D3 | 同文件 › 「分区头复用工作台那套抬头」 | 分区头 = `workbench-block-head` 结构 | `goal-board-view.js` + `section-head.js` |
| D4 | 同文件 › 「状态 / 时间 / 类型改用已注册图标」 | 图标 + 可访问名称，图标名已注册 | `goal-board-view.js` + `icon-registry` |
| D5 | `page-workbench.test.mjs` › 「打点表已退场」 | 无 trace 分区、无打点表实现 | `page-workbench.js` |

复跑命令：

```text
node --test gui/frontend/dist/goal-detail-layout.test.mjs gui/frontend/dist/page-workbench.test.mjs
```

判定标准是**行为变正确**（页内真的没有 ✕、容器真的不超两层、抬头真的是共享实现、打点表真的不见了），不是把断言放宽。

### 6.1 执行记录（2026-12-18）

**红测首次失败（实现前）** — `node --test gui/frontend/dist/goal-detail-layout.test.mjs`：

```text
✖ 目标详情只有一个关闭入口：页内 ✕ 与第二份关闭路径都退场 (24.6569ms)
  AssertionError: index.html 的目标详情源节点里不得再放第二个关闭按钮（右栏页签已经有一个 ×）
✖ 目标详情的分组容器嵌套不超过两层（容器 + 直属内容） (3.7625ms)
  AssertionError: 分组容器嵌套 3 层，超过 2 层：goal-detail:1 | goal-detail-section:2 | goal-detail-frame:2
  | goal-detail-frame-top:3 | goal-detail-panels:3 | goal-detail-frame is-active:2 | goal-detail-frame-top:3
  | goal-detail-panels:3 | goal-detail-section:2
✖ 分区头复用工作台那套抬头（图标 + 标题 + 计数），不新造第二套小字样式 (1.6319ms)
  AssertionError: 旧的分区小字标题（全大写等宽小字 + 括号说明）必须退场
✖ 状态 / 时间 / 类型改用已注册图标，并保留可访问名称 (37.7869ms)
  AssertionError: 状态位不得再是大写文字胶囊
✖ 工作台页不再保留打点表实现（打点数据仍在快照里，只是不再展示） (9.6109ms)
  AssertionError: 工作台页不得再保留打点表实现
ℹ tests 5   ℹ pass 0   ℹ fail 5
```

全量基线（同一次红测加入后）：`tests 1826 / pass 1821 / fail 5` —— 失败项**只有**本批新增的 5 条，既有 1821 条全绿。

**绿测（实现后）** — `node --test gui/frontend/dist/*.test.mjs`（PowerShell 下用 `Get-ChildItem gui/frontend/dist/*.test.mjs` 展开）：

```text
✔ 目标详情只有一个关闭入口：页内 ✕ 与第二份关闭路径都退场 (35.8946ms)
✔ 目标详情的分组容器嵌套不超过两层（容器 + 直属内容） (7.9447ms)
✔ 分区头复用工作台那套抬头（图标 + 标题 + 计数），不新造第二套小字样式 (5.7621ms)
✔ 状态 / 时间 / 类型改用已注册图标，并保留可访问名称 (77.235ms)
✔ 工作台页不再保留打点表实现（打点数据仍在快照里，只是不再展示） (2.2599ms)
ℹ tests 1826   ℹ pass 1826   ℹ fail 0   ℹ skipped 0
```

**其它门禁**：

```text
gofmt（tracked Go 文件）：0 diffs（本批未改任何 Go 文件）
go build ./...          ：exit 0
node --experimental-vm-modules（app.js / page-workbench.js / goal-board-view.js / section-head.js / right-pages.js）
                        ：全部按 ESM 解析通过
```

**里程碑状态**：M1 红测 ✅ → M2 抽 `section-head.js` ✅ → M3 目标详情重构 ✅ → M4 关闭入口唯一化 ✅ → M5 工作台删打点表 ✅ → M6 文档同步 ✅（`gui/frontend/README.md`；`docs/gui/CHANGELOG.md` 按约定由根 Agent 收口，未改）。

### 6.2 需要产品裁决的点（本批未自行扩大范围）

1. **同构重复是否通用化**：`role-session-page` / `node-detail-page` 仍各带一个面板内 `✕`（与右栏页签 `×` 重复）。本批只处理用户点名的目标详情页；通用化会改变另两个详情页的关闭语义（`closeRoleSessionDetail` / `closeNodeDetail`），需先裁决并补覆盖测试。
2. **工具记录是否保留**：结论是**保留**——它读端口 `ToolRecordBoard`（按工具的成功/失败计数与失败原因占比），与任务分区读 `runtime.work_table`（工作项）不是同一份事实、也不是同一个问题（"工具好不好用" vs "活干到哪了"）；删掉会丢掉唯一的失败原因视图。
3. **`.goal-mark-kind` 的图标形态**：打点类型（milestone / finding / decision / risk）改为图标 + 悬停 / 读屏文字；若产品希望类型词始终可见，需要回退这一格（当前按"多用图标、少用小字"的口径处理）。

