# Narabe-uta（ならべうた / 排列之歌）前端排版重构方案

> 日期：2026-11-25
> 范围：Goal 面板、团队看板（依赖槽位甘特图 / 团队成员 / 动态）、子代理面板，以及全站二级详情页（团队详情：里程碑 / Work Item / Teammate、目标详情、子代理/节点详情、角色会话、运行状态、Diff 证据、压缩帧、新建会话、账户弹窗等）。
> 上游约束：[`docs/gui/FRONTEND-CONSTITUTION.md`](../gui/FRONTEND-CONSTITUTION.md) · `gui/frontend/dist/styles.css` B0 视觉基线规则。

---

## 0. 工程纪律

1. **零业务语义变更**：不改动任何后端 DTO、事件流、状态判据（`effStatus` / `milestoneEff` / `slotOf` / `hasUndoneDep`）或交互路由钩子（`data-team-*` / `data-goal-*` / `data-workbench-*`）。
2. **严格遵守前端宪法与 B0 基线**：
   - 圆角只走 `--r-sm / --r-md / --r-lg / --r-xl / --r-2xl / --r-pill` token（`style-baseline.test.mjs` 硬编码半径只减不增）。
   - 层叠只走 `--layer-*`（`layer-scale.test.mjs`）。
   - 间距归父容器 `gap` / `padding` / 对称 `margin-block`，禁止圆角容器单侧厚 margin。
   - 甘特图 `.team-gantt-*` 保持无硬边框（`border: 0`），白字对比度全档 `>= 4.5:1`，三档混色对比度过线（`team-board-view.test.mjs`）。
   - 动效仅限白名单属性（`opacity` / `transform` / `color` / `background-color` / `box-shadow`），尊重 `prefers-reduced-motion`。
3. **单一实现**：二级页（Modal / Detail Page）共用统一的 **Narabe-uta 二级页排布语法**（表面底色统一、抬头-页签-正文三段分明、属性表分组对齐、可展开区块清晰），不在各弹窗各写一套割裂样式。
4. **先测后改、全绿交付**：每批改动运行 `node --test gui/frontend/dist/*.test.mjs`，新增排版结构与肤色一致性断言。

---

## 1. 灵感来源与领域视觉模型（NHK『デザインあ』ならべうた）

### 1.1 外部灵感：ならべうた（排列之歌）四大动作

NHK Eテレ《デザインあ》的经典曲目《ならべうた》（野村律子 企划作词 / Cornelius 作曲）用四个直觉动词概括了信息排版的全部根基：

| ならべうた 动词 | 排版定式 | Seelex 前端落地准则 |
|---|---|---|
| **そろえる（对齐）** | 轴线、左沿、基线、列宽严格成一直线 | ① 所有二级页头部、标签栏、属性表键列（`132px` 固定轨道）、表格列头对齐同一条左基准线；② 团队成员排左对齐网格卡片，消除孤立居中漂浮感；③ 甘特图标签列与槽位列比例自适应容器宽度，消除 1 槽位撑出横向滚动条导致的裁切。 |
| **大きく（强弱对比）** | 重要信息放大/提亮，次级信息退后降噪 | ① 看板头拆分「主体标识（团队名+版本）」与「指标网格（KPI 块）」，取代一长串居中/折行小字；② 二级页标题升格为清晰视觉锚点（`18px` / `600`），状态/计数退居轻量语义徽标；③ 等宽长 ID 降噪为次级等宽文字并给足呼吸感。 |
| **あける（留白 · 間 Ma）** | 宏观间距区分板块，微观间距收紧同类 | ① 板块之间用 `16px–20px`（`--sp-4` / `--sp-5`）明确呼吸，同类字段行间用 `6px–8px` 收紧；② 二级页内容区增加舒适内边距（`20px 24px`）与分组卡片间隔，不再贴边窒息；③ 历史目标与治理块消除多余水平滚动条，垂直清爽排列。 |
| **わける（分区与归类）** | 不同性质的信息用表面层级、发丝线与容器明确切分 | ① 消除 `--panel-solid` 在特色皮肤（如抹茶提拉米苏深色）下呈现脏灰 `#1f1f1f` 的割裂感，让二级页顶部与甘特图容器融合当前皮肤色相；② 甘特条改用日本传统低饱和沉稳色（*日本の伝統色*：深松绿、琥珀赭、绀青、深茜、墨铁灰），兼顾 `>= 4.5:1` 对比度与精密仪器气质；③ 二级页头部、页签栏、属性分组区、折叠 Prompt 区形成四层清晰秩序。 |

### 1.2 需要达到的效果（可验收）

1. **肤色完全统一**：在「抹茶提拉米苏」「毛玻璃」「VS Code」「GitHub Copilot」的浅色与深色模式下，甘特图、团队详情粘性抬头、所有二级页卡片不再出现突兀的硬编码灰底 `#1f1f1f` 补丁。
2. **甘特图不裁切、不刺眼**：在 ~320px–420px 右栏中，1–2 个槽位不再强制 `min-width: label + 520px` 撑出丑陋滚动条；标签列与槽位列自适应铺满，条体圆润纤细（26px 高）、沉稳低饱和实色 + 清晰白字，无截断。
3. **团队成员排与动态有序**：成员排采用左对齐的紧凑卡片槽位，头像/状态点/队列数/会话入口对齐成规整单元；动态时间线轴线、图标、操作者、时间严格对齐。
4. **全站二级页气质一致**：
   - `团队详情`（里程碑 / Work Item / Teammate）：取消「双头叠罗汉」压迫感，顶部与正文同色系自然分层；面包屑与页签栏采用下划线/胶囊清爽切换；属性表按发丝线分隔成规整 2 列规格表；`System Prompt` 折叠块增加清晰展开箭头、悬停态与等宽代码块内衬。
   - `目标详情`、`子代理/节点详情`、`角色会话`、`运行状态`、`Diff 证据`、`压缩帧`、`新建会话`、`账户弹窗`：统一 `.modal-card` 顶栏、内边距、发丝线分隔、属性表、代码块与底部动作条的节奏。

---

## 2. 架构与涉及文件

```mermaid
flowchart LR
    TOKENS["styles.css (:root / dark)<br/>--panel-solid 皮肤桥接<br/>--wi-fill-* 日本传统色"] --> THEME["themes/matcha-tiramisu.css<br/>--skin-panel-solid-*"]
    TOKENS --> BOARD["team-board-view.js<br/>TEAM_BOARD_CSS 排版重构<br/>甘特 / 成员 / 动态 / 团队详情页"]
    TOKENS --> GOAL["styles.css Goal & Secondary Modals<br/>goal-board / goal-history / goal-detail<br/>node-detail / role-session / runtime / diff / modal-card"]
    BOARD --> TESTS["dist/*.test.mjs<br/>contrast + radius + layer + layout 门禁"]
    GOAL --> TESTS
```

改动文件清单：
1. `gui/frontend/dist/styles.css`：
   - `--panel-solid` 改为皮肤可桥接 token（`var(--skin-panel-solid-light/dark, ...)`），兼容对比度测试解析；
   - `--wi-fill-*` 调整为低饱和沉稳传统色（全部严格 `>= 4.5:1` 对比度）；
   - Goal 看板、历史目标（消除横向滚动溢出的单行挤压）、Goal 详情弹窗样式升级；
   - 全站 `.modal-card` / `.modal-header` / `.node-detail-*` / `.role-session-*` / `.runtime-card` / `.diff-modal-card` / `.compaction-frame-card` / `.subagent-panel` / `.subagent-tree` 统一 Narabe-uta 排布语法。
2. `gui/frontend/dist/themes/matcha-tiramisu.css`：
   - 补齐 `--skin-panel-solid-light` / `--skin-panel-solid-dark`，彻底消除抹茶深色模式下的灰黑补丁块。
3. `gui/frontend/dist/team-board-view.js`：
   - 重构 `TEAM_BOARD_CSS`（保持所有测试依赖的选择器、无硬边框、`--bar-*` 混色算式与零文字/白字契约）：
     - 看板头：标识行与计数指标清晰分层；
     - 甘特图：自适应列宽（`minmax(120px, 1fr)` 按槽位数动态最小宽 `calc(var(--team-gantt-columns, 1) * 96px)`），不再在 1 槽位时强撑 520px 导致文字裁切；容器与粘性列使用当前皮肤表面色；
     - 团队成员：左对齐规整单元卡片，状态点与队列角标比例精致，消除空旷漂浮感；
     - 动态时间线：对齐竖轨与双行节奏；
     - 团队详情二级页（`.team-page*`）：统一色系粘性顶栏、清晰层级抬头、下划线式/精简页签条、分隔清晰的属性规格表（`.team-kv`）、精致卡片式 Work Item 条目、带展开指示的 System Prompt 折叠块。
4. `gui/frontend/dist/narabe-uta-layout.test.mjs`（新增）：
   - 锁定 Narabe-uta 排版契约：抹茶皮肤下 `--skin-panel-solid-*` 存在且被 `styles.css` 桥接；甘特图不再硬编码 `minmax(520px, 1fr)`；二级页统一表面与分组发丝线规范。

---

## 3. 现状缺陷表

| # | 现状现象 | 根因位置 | 修复方案 |
|---|---|---|---|
| D1 | 抹茶深色模式下，甘特图与团队详情顶栏是一块突兀的深灰 `#1f1f1f` 补丁 | `styles.css:322` `--panel-solid: rgba(31, 31, 31, .97)` 未桥接皮肤变量 | 改为 `var(--skin-panel-solid-dark, rgba(31, 31, 31, .97))` 并在 `matcha-tiramisu.css` 提供同色系实心面 |
| D2 | 1 个依赖槽位时甘特图强行撑出横向滚动条，且 `已完成 0/1` 在右沿被截断 | `team-board-view.js:1825-1826` 硬写 `min-width: calc(... + 520px)` 与 `minmax(520px, 1fr)` | 改为按 `--team-gantt-columns` 动态计算槽宽 `minmax(calc(var(--team-gantt-columns, 1) * 96px), 1fr)`，窄栏自动贴合不截断 |
| D3 | 甘特条过厚且橙/蓝高饱和刺眼，像粗糙的警告条 | `styles.css:282-287` 高饱和亮橙 `#b45309` / 亮蓝 `#2563eb`；条高 30px 无呼吸 | 换为沉稳日式低饱和高对比色板（全档 >= 5:1），条高收至 26px，字距与行高微调 |
| D4 | 团队成员排仅 1 人时孤零零浮在 3 列网格中央，角标与小按钮错位 | `team-board-view.js:1941-1955` 居中 `justify-content: center` 无容器边界 | 改为左对齐卡片单元，柔和底色 + 悬停反馈，角标与会话图标精确对齐 |
| D5 | 历史目标列表窄栏下出现横向滚动条，`ACTIVE` 徽标孤立悬浮 | `styles.css:7491-7524` `.goal-history-row` 单行不折行溢出 | 改为双行紧凑网格（编号+标题 / 状态+摘要），杜绝横向溢出 |
| D6 | 团队详情及所有二级页抬头压迫、页签与面包屑混杂、KV 列表无分组无分隔线、Prompt 折叠框像死黑条 | `team-board-view.js:1984-2029`、`styles.css:4259-4285, 5006-5108, 7549-7586` | 全站二级页统一 Narabe-uta 排布：清晰顶栏、分隔线属性表、精致页签、带展开提示的折叠面板、舒适留白 |

---

## 4. 里程碑与验证

- **M1**：更新 `styles.css`（tokens + Goal + 全站二级页）与 `themes/matcha-tiramisu.css`
- **M2**：更新 `team-board-view.js`（`TEAM_BOARD_CSS` 甘特 / 成员 / 动态 / 团队详情页）
- **M3**：新增 `narabe-uta-layout.test.mjs`，运行全部 `node --test gui/frontend/dist/*.test.mjs` 与 `git diff --check`
