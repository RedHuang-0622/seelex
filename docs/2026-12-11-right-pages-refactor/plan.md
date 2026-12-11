# 右栏页面体系重构（状态 / 工作台 / 资源 / Git / 子代理 / 设置 / 终端）

> 状态：**已实施**（2026-12-11）。`gui/frontend/dist/*.test.mjs` 1628/1628 绿；
> 命名门禁与 `git diff --check`（触及文件）通过；浏览器实拍走查覆盖页面切换、
> 起始引导、设置页、页签 ×、项目 chip、状态页/工作台页真实快照渲染。
> 口径来源：用户 2026-12-11 指令与截图。
> **2026-12-11 追加**：终端由用户要求改为第七个页面（原"保留停靠子页"口径作废）——
> `right-pages.js` 注册 `terminal`（Ctrl+7），`page-terminal.js` 只把既有
> `#terminal-panel` 整节点搬进页面宿主、关页归还；终端逻辑仍由 `terminal-panel.js`
> 唯一实现。`dock-layout.js` 的 `VIEW_META` / 默认布局已移除 terminal，`#right-tabs`
> 恒隐藏（无停靠子页）。门禁 `legacy-terminal-page-zero-reference.test.mjs`。
> 前置条件（**必须先满足**）：队列与子代理两个方案落地并验收——
> [`2026-12-11-queue-lifecycle-and-subagent-observability/plan.md`](../2026-12-11-queue-lifecycle-and-subagent-observability/plan.md)（M1 已落地，M2/M3/M4 实施中）。
> 端口事实源：[`docs/gui/api/frontend-ports.md`](../gui/api/frontend-ports.md)。**本方案不新增后端契约**，只用清单里已有的端口。
> 预览稿：`gui/frontend/preview/right-pages-preview.html`（页面栏 + 浮岛直达 + 拖拽队列 + 左侧刻度 + 真实拓扑 + 抽屉动效）。
> 排版纪律：[`docs/2026-11-25-narabe-uta-frontend-redesign/plan.md`](../2026-11-25-narabe-uta-frontend-redesign/plan.md) 四定式（そろえる / 大きく / あける / わける）。

## 0 工程纪律

- **契约先行**：本方案**不改**任何后端 DTO / 事件 / 端口；前端只消费 `frontend-ports.md` 里已登记的端口。若发现缺端口，**停下来报告**，不得在前端自造判据或第二份状态。
- **先红后绿**：第 3 章每条缺陷先有会失败的用例（`node --test`），确认红，再实现。
- **单一实现**：页面路由只有一份注册表（`right-pages.js`）；动效只有一份（复用 `animateSpring`）；"让位"只有一种做法（类切换 + 几何即时更新）。
- **删除顺序与编译门槛**：旧页面**先停止被引用**（浮岛跳转改指新页面、红测转绿），**再删 DOM / 样式 / 逻辑**，最后跑零引用门禁。删之前 `node --test gui/frontend/dist/*.test.mjs` 必须绿。
- **备份与危险操作**：不触碰 `.seelex/`、仓库根 `dist/`、`config/`；不执行 clean / release / rebuild-gui。`gui/frontend/dist` 是**源码目录**，不是生成物。
- **commit 边界**：不自动 commit/push；一个批次一个可解释主题。
- **迁移与告警义务**：浮岛 `data-right-jump` 的目标从旧子页 id 改成新页面 id，必须有**用例证明**不再指向旧页面（第 6 章）。

## 1 灵感 + 模型

### 1.1 外部灵感

- **NHK Eテレ《デザインあ》ならべうた**：对齐 / 强弱 / 留白 / 分区四定式（仓库已有落地口径）。
- **并列页面体系**（参考用户截图）：右栏是"页面栏 + 页面内容"，页面可新建、可展开让位、可停靠；不再是子页页签 + 二级弹窗。
- **资源管理器 `.code-split` 四态**（仓库已有）：预览 / 分隔 / 副页独占 / 28px 竖轨 —— 副页面让位的现成结构。

### 1.2 目标领域模型的愿景

右栏从"子页容器"变成"**页面体系**"：

| 概念 | 现状 | 目标 |
|---|---|---|
| 页面模型 | 固定四个 `right-tabpanel` 子页 | **可开可关的子页**（页签带 ×、可新建、可展开让位、可停靠）；全部关掉后显示**起始引导页**（列出页面与快捷键） |
| 内置页面 | status / workbench / code / terminal | 状态 / 工作台 / 资源 / Git / 子代理（拓扑）/ 终端（第七页） |
| 终端 | 右栏停靠子页 `terminal`（`#terminal-panel`） | terminal 面板**保留、但作为页面承载**：`page-terminal.js` 只搬 `#terminal-panel` 整节点（关页归还），不重写终端；`terminal-panel.js` 仍是唯一实现 |
| 详情 | 二级弹窗（`node-detail-modal` / `settings-modal` / `goal-detail-modal` / `team-page-modal` / `role-session-modal`） | **各自是独立子页**（不再弹窗）：会话详情、文件详情（VS Code 式预览）、提交 diff（VS Code 式预览） |
| 子代理 | 拓扑只是右栏里的一个 section | **拓扑页**（拓扑 + 子代理信息卡，点节点 = 选中不跳转）与**会话详情页**是**两个页面**；信息卡上的「查看会话」打开会话详情子页（实时内容分页 + 自己的输入框 + 项目名 chip） |
| 导航 | 浮岛 `data-right-jump` 指向旧子页 | 浮岛 **直达新页面**，有用例证明 |
| 让位 | 无 | 主页面**整体收缩**腾出空间（类切换 + 几何即时更新） |
| 资源 / Git | 挤在同一个 `code` 子页的页签里 | 两个平级页面 |
| 刻度导航 | 右侧、位置随浮岛与侧栏变化、刻度过长 | **左侧、垂直居中、位置固定、最多 12 条窗口** |
| 项目标识 | 状态子页顶部显示名称 + 地址 | **输入框下方按钮栏显示项目名称**（不显示地址），子代理对话同理 |

**页面是路由单位，不是布局单位**：一个页面 = 一个 id + 一个标题 + 一个模块 + 一组端口。

### 1.3 需要达到的效果（可验收）

1. 七个页面都能从页面栏与浮岛 bar 直达；浮岛跳转**不再**解析到旧子页（有用例）。
2. 子代理详情、设置、目标详情、团队详情、角色会话都是**页面内查看**，旧弹窗删除且零引用。
3. 资源查看与 Git 查看是两个平级页面。
4. 展开让位时主页面收缩，副页面以弹簧入场（只动 opacity/transform），reduced-motion 直接落终态。
5. 刻度导航在左侧垂直居中、位置固定、最多 12 条窗口（超出折叠）。
6. 输入框下方按钮栏显示**项目名称**；子代理对话同样显示项目名称。
7. 全站图标化：无表情包、无小字说明，一眼可辨。
8. 子代理拓扑保留（图拓扑复用 `subagent-graph.js`），不再是子页里的一个 section。

### 1.4 伪代码（关键分支）

```text
# 页面路由（唯一注册表）
PAGES = {
  status, workbench, files, git, subagent, settings
}
resolvePage(jump):            # 浮岛 / 页面栏 / 返回键共用
    id = PAGES.has(jump) ? jump : fallback("status")
    show(id); pushHistory(id)

# 让位（抽屉 pull/push）
toggleWide():
    body.classList.toggle("is-pane-wide")   # 几何即时更新（不得动画宽度）
    springIn(pane, direction)                # 只动 opacity + translateX(≤8px)

# 刻度窗口
visible = clamp(active - 6, 0, total - 12) .. +12     # 最多 12 条
if visible.start > 0: show("⋯")
if visible.end < total: show("⋯")

# 项目标识
chip.text = workspace.name ?? "未选择项目"     # 绝不显示 root_path
```

### 1.5 设计模式（每条注明解决什么问题）

- **注册表 / 装配表**：页面清单只出现在 `right-pages.js`，解决"路由判据散落在 app.js 各处"。
- **结构满足**：副页面让位复用 `.code-split` 四态与 `animateSpring`，不新写一套动效。
- **策略收敛**：reduced-motion 判据只在 `motion.js` 一份（宪法 §7.3）。
- **模块外壳（Module Shell）**：每个页面一个模块文件，R1 铺桩、后续批次各填自己的文件——解决 God 文件（`index.html` / `app.js` / `styles.css`）的多车道冲突。

### 1.6 需要改动的文件（分层清单）

- **新增**：`gui/frontend/dist/right-pages.js`（注册表 + 路由 + 页面栏渲染）、`page-status.js` / `page-workbench.js` / `page-files.js` / `page-git.js` / `page-subagent.js` / `page-settings.js`、`right-pages.test.mjs`、各页面测试。
  - **2026-12-11 追加**：`page-terminal.js`（终端页：搬 `#terminal-panel` 节点）、`page-terminal.test.mjs`、`legacy-terminal-page-zero-reference.test.mjs`；`right-pages.js` 注册表加 `terminal` + `Ctrl+7`，`dock-layout.js` 移除 terminal 视图。
- **改**：`index.html`（页面宿主替换 `right-tabpanel`）、`app.js`（路由接线、浮岛跳转、详情改页面、composer 项目名）、`styles.css`（页面体系样式段、刻度导航定位）、`right-overview.js`（浮岛跳转目标）、`conversation-wheel.js`（窗口化）。
- **删（R9）**：旧 `right-tabpanel`（status / workbench / code）、`node-detail-modal` / `settings-modal` / `goal-detail-modal` / `team-page-modal` / `role-session-modal` 及其样式与逻辑；**`#terminal-panel` 不删**，保留并作为页面承载。
- **不改**：任何 Go 文件、`contract/**`、`subagent-graph.js`（复用）、`client-state.js` 队列投影（属 M3）。

## 2 调研依据与架构

### 2.1 外部条款摘要

- 前端宪法 `docs/gui/FRONTEND-CONSTITUTION.md`：§1.3 A03/A06（展开收起：opacity + ≤6px translate，容器几何即时更新）、§4.3 规则 6（弹簧只动画 opacity/transform，不得改变容器布局）、§4.5 属性白名单、§7.1 动效声明、§7.3 reduced-motion 唯一判据。
- 排版之歌四定式（对齐 / 强弱 / 留白 / 分区）。
- 端口清单 `docs/gui/api/frontend-ports.md` §2（子代理）、§3（其余页面）。

### 2.2 包级架构图

```mermaid
flowchart TB
    subgraph SHELL["外壳（God 文件，单车道）"]
        HTML["index.html<br/>页面宿主"]
        APP["app.js<br/>路由接线 / 浮岛跳转 / composer 项目名"]
        CSS["styles.css<br/>页面体系段 / 刻度段"]
    end

    subgraph REG["right-pages.js（唯一注册表）"]
        ROUTE["resolvePage / show / 返回键"]
        TABS["页面栏渲染"]
    end

    subgraph PAGES["页面模块（各占一个文件）"]
        P1["page-status.js"]
        P2["page-workbench.js"]
        P3["page-files.js"]
        P4["page-git.js"]
        P5["page-subagent.js"]
        P6["page-settings.js"]
    end

    subgraph REUSE["复用（不改）"]
        GRAPH["subagent-graph.js<br/>图拓扑"]
        SPLIT[".code-split 四态<br/>文件预览"]
        SPRING["animateSpring<br/>动效唯一实现"]
        WHEEL["conversation-wheel.js<br/>刻度"]
    end

    OVER["right-overview.js<br/>浮岛 data-right-jump"]

    HTML --> REG
    APP --> REG
    REG --> PAGES
    OVER --> ROUTE
    P5 --> GRAPH
    P3 --> SPLIT
    REG --> SPRING
    CSS --> WHEEL
```

### 2.3 数据流 / 时序图

```mermaid
sequenceDiagram
    participant U as 用户
    participant ISL as 浮岛 bar
    participant R as right-pages.js
    participant P as 页面模块
    participant B as Bridge（既有端口）

    U->>ISL: 点图标
    ISL->>R: resolvePage(id)
    Note over R: 判定点：id 必须在新注册表里<br/>旧子页 id 一律不再被解析
    R->>P: mount(host)
    P->>B: invoke(既有端口)
    B-->>P: 数据 / 快照
    P-->>U: 渲染（图标化、无小字）
    U->>R: 展开让位
    Note over R: 判定点：类切换 + 几何即时更新<br/>弹簧只动 opacity/transform
```

## 3 现状与缺陷

### 3.1 现状结构

- 右栏是四个 `right-tabpanel`：`status`（`index.html:499`）、`workbench`（`:544`）、`code`（`:596`，内含 `code-pane-tabs`：工作树 / 提交记录 / 工作区更改）、`terminal`（`:651`）。
- 详情与设置都是二级弹窗：`node-detail-modal`（`index.html:304`，`app.js` `openNodeDetail`）、`settings-modal`（`:282`）、`goal-detail-modal` / `team-page-modal` / `role-session-modal`。
- 浮岛是右栏概览三态（`app.js:534-540` `RIGHT_MODES = ["capsule","island","docked"]`），跳转入口 `data-right-jump="workbench:subagent"`（`index.html:474`、`app.js:679`）指向**旧子页**。
- 项目名称与地址显示在状态子页顶部：`index.html:487-492`（`project-name` + `project-root`），`app.js:2471-2473` 写入。
- 刻度导航在右侧：`conversation-wheel.js`（`WHEEL_STEP = 12`，全量 + 等距 + 滑动窗口），样式 `styles.css:6436-6514`。

### 3.2 缺陷表（每条必须能被红测证明）

| # | 现象 | 根因（文件:行） | 能证明它的红测 |
|---|---|---|---|
| D1 | 右栏是子页不是页面，资源与 Git 挤在同一子页页签 | `index.html:499/544/596` | `right-pages.test.mjs`：内置页注册表含五个 id（设置页由 R6 补），且页签可关、全关后显示起始引导页 |
| D2 | 浮岛跳转指向旧子页 | `index.html:474`、`app.js:679` | `right-overview-scope.test.mjs` 扩展：所有 `data-right-jump` 目标必须解析为新页面 id |
| D3 | 子代理详情是二级弹窗，不是页面内查看 | `index.html:304`、`app.js` `openNodeDetail` | `page-subagent.test.mjs`：详情在页面内容区渲染、不打开 modal；且拓扑与信息卡留在本页，会话详情由「查看会话」跳转进入并带返回键 |
| D4 | 设置是二级弹窗 | `index.html:282` `settings-modal` | `page-settings.test.mjs` |
| D5 | 项目标识显示在状态子页顶部且带地址 | `index.html:487-492`、`app.js:2471-2473` | `composer-project-chip.test.mjs`：composer 按钮栏显示 `workspace.name`，且不渲染 `root_path` |
| D6 | 刻度导航在右侧、位置随浮岛与侧栏变化、刻度过长 | `conversation-wheel.js`、`styles.css:6436-6514` | `conversation-wheel.test.mjs`：可见刻度 ≤ 12、宿主位于左侧居中 |
| D7 | 旧页面与旧弹窗没有删除条件（无零引用门禁） | 缺门禁 | `legacy-pages-zero-reference.test.mjs`（当前红） |
| D8 | 副页面让位无实现 | 无 `.code-split` 同构 | `right-pages.test.mjs`：让位是类切换，且不含宽度过渡 |

## 4 里程碑与测试

> 里程碑只出现在本章。每步带验收门，不通过不进下一步。
> **God 文件单车道**：`index.html` / `app.js` / `styles.css` 同一时刻只能有一个批次修改。

| 里程碑 | 内容 | 独占文件 | 验收门 |
|---|---|---|---|
| **R1 骨架与路由** | `right-pages.js`（页面注册表 + 打开/关闭/激活 + 页签带 × 且**可拖拽排序** + **起始引导页**）、页面宿主替换 tabpanel、浮岛跳转改指新页面、内置页面桩、让位类切换 + 弹簧入场 | `right-pages.js`（新）、`right-pages.test.mjs`（新）、六个 `page-*.js` 桩（新）、`index.html`、`app.js`、`styles.css`（页面段）、`right-overview.js`、`right-overview-scope.test.mjs` | D1/D2/D8 红测转绿；`node --test` 全绿 |
| **R2 状态页** | 状态内容迁进 `page-status.js`（会话、上下文用量、账号、性能）；会话行点击 → 打开**会话详情子页** | `page-status.js`、`page-status.test.mjs`（新） | 页面渲染等价；不新增端口调用 |
| **R3 工作台页** | 目标 / 任务 / 工具记录迁进 `page-workbench.js`，并含**打点表**（时间 / 事件 / 操作者 / 说明） | `page-workbench.js`、`page-workbench.test.mjs`（新） | 同上 |
| **R4 资源页 + Git 页** | `code` 子页拆成两个平级页面；**资源页 = 内容详情（左大半，VS Code 式预览）+ 右侧 VS Code 式文件导航（搜索框 + 文件树，可收起）**，不另设工作树卡片、不开子页；Git 提交行 → **diff 预览子页**（VS Code 式）；沿用 `.code-split` 四态 | `page-files.js`、`page-git.js`、对应测试（新） | 两页平级；预览四态不回归 |
| **R5 子代理页** | **拓扑页**（复用 `subagent-graph.js` + 信息卡）与**会话详情页**是两个页面；「查看会话」打开会话详情子页（**实时内容分页**：上一页/下一页 + 自己的输入框 + 项目名 chip） | `page-subagent.js`、`page-subagent.test.mjs`（新）、`agent-conversation-view.js` | D3 红测转绿；不恢复流式端口 |
| **R6 设置页** | 设置从弹窗改成页面 | `page-settings.js`、`page-settings.test.mjs`（新） | D4 红测转绿 |
| **R7 刻度导航** | 左侧垂直居中、固定位置、最多 12 条窗口 | `conversation-wheel.js`、`conversation-wheel.test.mjs`、`styles.css`（刻度段） | D6 红测转绿；滚动与波浪不回归 |
| **R8 项目名 chip** | composer 按钮栏显示项目名称（不显示地址）；子代理对话同理 | `index.html`（composer 段）、`app.js`（composer 段）、`composer-project-chip.test.mjs`（新） | D5 红测转绿 |
| **R9 删除旧页面** | 删除已迁移的旧 tabpanel 与旧弹窗（DOM / 样式 / 逻辑），加零引用门禁；`#terminal-panel` 保留、但作为页面承载（`page-terminal.js` 搬节点，不删面板、不重写终端） | `index.html`、`app.js`、`styles.css`、`legacy-pages-zero-reference.test.mjs`（新）、`legacy-terminal-page-zero-reference.test.mjs` | D7 红测转绿；`node --test` 全绿；`git diff --check` 干净 |

**依赖顺序**：R1 →（R2 ∥ R3 ∥ R4 ∥ R5 ∥ R6，受并发上限分批）→ R7 → R8 → R9。
R2–R6 只改自己的 `page-*.js`（R1 已铺桩），因此**互不冲突、可并行**；R7/R8/R9 触碰 God 文件，必须串行。

### 4.1 新增测试设置

- **路由门禁**：注册表 id 集合固定为七页（含 2026-12-11 追加的 terminal）；`resolvePage` 对未知 id 回落 `status`。
- **浮岛门禁**：所有 `data-right-jump` 目标必须在新注册表内（这是"不再跳旧页面"的唯一证明）。
- **结构门禁**：让位用类切换；`styles.css` 页面段不得出现 `width`/`height`/`margin` 过渡。
- **零引用门禁**：已删除的旧 id（`right-tabpanel` 旧面板、`node-detail-modal`、`settings-modal` 等）在 `index.html` / `app.js` / `styles.css` 中零引用。
- **视觉基线**：沿用 `style-baseline.test.mjs` / `layer-scale.test.mjs` / `motion-contract.test.mjs`。

### 4.2 旧测试翻新清单

| 文件 | 处置 |
|---|---|
| `right-overview-scope.test.mjs` | **改写**：跳转目标从旧子页 id 改成新页面 id（保留作用域判据） |
| `conversation-wheel.test.mjs` | **改写**：窗口上限 12；宿主定位断言 |
| `subagent-graph.test.mjs` | **保留**：拓扑复用不改语义（M4 已修 interrupted 折法） |
| `motion-contract.test.mjs` | **保留**：动效白名单与 reduced-motion 唯一判据 |
| `panel-idempotent-render.test.mjs` | **复核**：页面切换后不重复渲染 |
| `settings-hierarchy.test.mjs` / `settings-modal-scroll.test.mjs` | **改写**：设置不再是 modal |
| `file-preview-*.test.mjs` | **保留**：`code-split` 四态不回归 |
| `narabe-uta-layout.test.mjs` | **扩展**：新页面沿用同一排版语法 |

## 5 验证与保障

- **lint 与结构门禁**：`node --test gui/frontend/dist/*.test.mjs`、`gofmt -l .`（不改 Go 时可跳过）、`e2e/semantic_file_naming_gate_test.go`（新文件名不得带里程碑编号）、`git diff --check`。
- **性能**：页面切换不得整页重排；沿用内容签名判据（队列 / 刻度 / 对话区），不得每帧全量序列化。目标：切页 < 16ms（本地）。
- **锁竞争**：前端无锁；但页面切换与事件流并发时，**不得**丢弃 `delivery_seq`（沿用 `client-state.js` gap/resync 语义）。
- **数据竞争**：不适用（纯前端）；但必须保证页面卸载时取消轮询 / 订阅，不得泄漏定时器。
- **上游接入口**：每个页面必须真正消费 `frontend-ports.md` 里的端口（用例断言 invoke 发生），不得做成静态假页面。
- **反孤立门禁**：新页面模块必须被 `right-pages.js` 注册；被删旧符号必须零引用。

## 6 红测复跑

| 缺陷 | 红测 | 改前 | 改后 |
|---|---|---|---|
| D1 | `right-pages.test.mjs` | 红（无注册表） | 绿 |
| D2 | `right-overview-scope.test.mjs` | 红（跳旧子页） | 绿 |
| D3 | `page-subagent.test.mjs` | 红（详情走 modal） | 绿 |
| D4 | `page-settings.test.mjs` | 红（设置是 modal） | 绿 |
| D5 | `composer-project-chip.test.mjs` | 红（显示地址 / 位置错） | 绿 |
| D6 | `conversation-wheel.test.mjs` | 红（右侧 / 无上限） | 绿 |
| D7 | `legacy-pages-zero-reference.test.mjs` | 红（旧 id 仍在引用） | 绿 |
| D8 | `right-pages.test.mjs`（让位结构断言） | 红（无让位 / 含宽度过渡） | 绿 |

**复跑命令**：

```text
node --test gui/frontend/dist/*.test.mjs
git diff --check
```

**判定标准**：行为变正确，而不是断言被放宽——任何为了让用例变绿而删断言 / 改期望的改动，一律退回。
