# 前端改造细化：团队看板表格 / 甘特 / WorkItem 状态条（M6 施工规格）

创建：2026-11-23 · 状态：**施工规格**，隶属 [`plan.md`](plan.md) 的 M6。
上游宪法：[`docs/gui/FRONTEND-CONSTITUTION.md`](../gui/FRONTEND-CONSTITUTION.md)。本文只收紧，不降低宪法的不可豁免条款。

---

## 0. 一句话

**表格去边框、甘特去边框；WorkItem 条改成圆角 + 不透明纯色填充 + 白色状态文案；locked 不再用透明度；所有状态文字与填充的对比度由测试现算。**

---

## 1. 范围与非目标

### 1.1 范围

- `gui/frontend/dist/team-board-view.js`：`renderTeamGantt` / `renderMilestoneRow` / `renderWorkItemRow` / `TEAM_BOARD_CSS`。
- `gui/frontend/dist/team-board-view.test.mjs`：旧样式断言翻新 + 新样式门禁。
- `gui/frontend/dist/agent-conversation-view.js`：teammate → subagent 的显示词（与 M1 同步）。
- 颜色 token 只加在 `.team-board, .team-page` 作用域；不新增全局 hex。

### 1.2 非目标

- 不改甘特几何算法（`ganttModel` / `slotOf` / `orderWorkItems` / 依赖拓扑）。
- 不改依赖闸门、状态判据（`itemStatus` / `effStatus` / `milestoneStatus`）。
- 不改加载态、流式输出、动效系统；不新增动画。
- 不改详情页页签结构；只改共享的表格/条样式。

---

## 2. 现状（代码事实）

| 位置 | 现状 | 与目标冲突 |
|---|---|---|
| `.team-gantt-scroll` | `border: 1px solid var(--border-hairline)` | 要去边框 |
| `.team-gantt-ruler` | `border-bottom: 1px solid var(--border)` | 要去边框 |
| `.team-gantt-ruler-label` / `.team-gantt-group-label` / `.team-gantt-item-label` | `border-right: 1px solid var(--border)` | 要去边框 |
| `.team-gantt-group` | `border-top: 1px solid var(--border)` | 要去边框 |
| `.team-gantt-item-row` | `border-top: 1px solid var(--border-hairline)` | 要去边框 |
| `.team-gantt-bar` | `border-radius: 0`；`background: var(--bar-surface)`（30% 混色） | 要圆角 + 不透明纯色 |
| `.team-gantt-bar[data-eff="pending"]` | `background: transparent`；虚线 | 要实色 |
| `.team-gantt-group[data-locked="true"] .team-gantt-bar` | `opacity: .55` | 要去透明度 |
| `.team-gantt-bar` 内容 | 条内零文字 | 要白色状态文案 |
| `team-board-view.test.mjs:1185` | 断言 locked `opacity: .55` | 必须改写 |
| `team-board-view.test.mjs:1187` | 断言 `team-gantt-bar-label` **不存在** | 必须改写 |
| `team-board-view.test.mjs:478-481` | 断言 done 用 `--row-line`、pending 透明、failed 2px | 必须改写 |
| `team-board-view.test.mjs:1497+` | 断言“条内零文字”的对比度 | 改为白字对比度 |

> 这些旧断言是**当时的正确口径**，不是错误；本次是产品口径变更，必须“改期望 + 保覆盖”，不能直接删用例。

---

## 3. 设计 token

### 3.1 新增 token（只加在 `.team-board, .team-page`）

```css
.team-board, .team-page {
  --team-gantt-row-h: 36px;
  --wi-radius: 6px;
  --wi-ink: #ffffff;
  --wi-grid: color-mix(in srgb, var(--border-hairline) 55%, transparent);

  /* 不透明纯色：两个输入都不含 alpha，输出 opaque。 */
  --wi-fill-done:    color-mix(in srgb, var(--status-done) 72%, #000);
  --wi-fill-running: color-mix(in srgb, var(--status-running) 68%, #000);
  --wi-fill-review:  color-mix(in srgb, var(--status-info) 76%, #000);
  --wi-fill-failed:  color-mix(in srgb, var(--status-failed) 78%, #000);
  --wi-fill-pending: color-mix(in srgb, var(--status-idle) 70%, #000);
  --wi-fill-locked:  color-mix(in srgb, var(--status-idle) 62%, #000);

  /* 进度层也是实色：比底更深一档，不用 alpha。 */
  --wi-progress: color-mix(in srgb, var(--wi-fill-done) 78%, #000);
}
```

**规则**

1. `--wi-fill-*` 不得使用 `transparent` / `rgba()` / `color-mix(... transparent)`。验收时扫描 CSS。
2. 混合比例是起点；实施时以 `TestStatusLabelContrast` 现算结果为准，允许在 62%–82% 内调整。
3. 深色主题不另写 hex：`--status-*` 已按 `data-theme` 映射；若白字对比度不足，只调 `--wi-fill-*` 的混合比例（往 `#000` 多压）。
4. `--wi-ink` 固定白；不允许按状态换深色字（用户要求“白色 status 文案”）。

### 3.2 状态文案

复用 `stateText(status)` 的唯一映射（`team-board-view.js` 已有）：

| status | 文案 |
|---|---|
| done | 已完成 |
| running | 执行中 |
| review | 待验收 |
| failed / killed | 异常 |
| pending / 空 | 待开始 |

不得新增第二份词表；`stateText` 同时服务 `aria-label` / `title` / 条内文字。

---

## 4. 结构改动（HTML）

### 4.1 WorkItem 条

`renderWorkItemRow` 当前：

```js
const bar = `<span class="team-gantt-bar" data-eff="${eff}" data-item="${id}" style="--slot:${row.slot + 1}" title="${tip}"></span>`;
```

改为：

```js
const bar = `<span class="team-gantt-bar" data-eff="${eff}" data-item="${id}" style="--slot:${row.slot + 1}" title="${tip}">
  <span class="team-gantt-bar-label">${escapeHtml(stateText(status))}</span>
</span>`;
```

要求：

- `data-eff` / `data-item` / `--slot` / `title` 原样保留（不要破坏测试与事件委托）。
- 标签文本只来自 `stateText`，不拼角色、不拼耗时。
- 标签不可点击；点击仍由外层 `.team-gantt-item-plot` 的 `data-team-page-open` 承担。

### 4.2 里程碑汇总条

`renderMilestoneRow` 的 `summaryBar` 保持结构，但内部进度层与标签同口径：

```js
<span class="team-gantt-summary-bar" data-eff="${eff}" style="...">
  <span class="team-gantt-summary-progress"></span>
  <span class="team-gantt-summary-label">已完成 ${frame.done}/${frame.total}</span>
</span>
```

- `title` 保留完整百分比。
- 标签白色；进度层实色。
- 空里程碑仍显示“尚未排活”（无条）。

### 4.3 密度降级

当 `model.slots > 8` 时，给 `<section data-team-gantt>` 加 `data-dense="true"`。CSS：

```css
.team-gantt-content[data-dense="true"] .team-gantt-bar-label { display: none; }
```

- 理由：一格宽度不足以容纳 3 个汉字时，白字会被裁成半截；状态仍由行首图标 + `aria-label` 承担。
- 这是**降级**，不是默认；默认（≤8 槽）必须显示白字。

---

## 5. CSS 改动

### 5.1 去边框

```css
/* 外框 */
.team-gantt-scroll {
  border: 0;
  border-radius: var(--r-md);
  background: var(--panel-solid);
}

/* 刻度尺 / 标签列 / 行 / 分组 */
.team-gantt-ruler,
.team-gantt-ruler-label,
.team-gantt-group,
.team-gantt-group-label,
.team-gantt-item-row,
.team-gantt-item-label { border: 0; }
```

- 保留 `.team-gantt-ruler` 的 sticky 与背景。
- 行分隔改由 `--team-gantt-row-h` 与间距承担；不新增 `box-shadow` 分隔线。
- 依赖槽位网格保留为**背景线**（不是 border）：

```css
.team-gantt-group-plot,
.team-gantt-item-plot {
  background-image: linear-gradient(to right, var(--wi-grid) 1px, transparent 1px);
  background-size: calc(100% / var(--team-gantt-columns, 1)) 100%;
}
```

- 若后续产品要求“连网格也不要”，只把 `--wi-grid` 设为 `transparent`，不改结构。

### 5.2 WorkItem 条

```css
.team-gantt-bar {
  grid-row: 1;
  grid-column: var(--slot) / span var(--slot-span, 1);
  box-sizing: border-box;
  min-height: var(--team-gantt-row-h, 36px);
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  padding: 0 6px;
  border: 0;
  border-radius: var(--wi-radius, 6px);
  opacity: 1;
  background: var(--wi-fill-pending);
  color: var(--wi-ink);
  transition: box-shadow var(--duration-fast) var(--ease-out);
}

.team-gantt-bar[data-eff="done"]    { background: var(--wi-fill-done); }
.team-gantt-bar[data-eff="running"] { background: var(--wi-fill-running); }
.team-gantt-bar[data-eff="review"]  { background: var(--wi-fill-review); }
.team-gantt-bar[data-eff="failed"]  { background: var(--wi-fill-failed); }
.team-gantt-bar[data-eff="pending"] { background: var(--wi-fill-pending); }

.team-gantt-bar-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11px;
  font-weight: 600;
  line-height: 1;
  letter-spacing: .02em;
  color: var(--wi-ink);
}
```

- **不再**用 `border` 表达状态；状态只由填充色 + 白字 + 行首图标表达。
- **不再**有 `border-style: dashed` 的 pending；pending 用实色 `--wi-fill-pending`。
- `failed` 不再靠 2px 描边；用 `--wi-fill-failed`。

### 5.3 locked（里程碑未解锁）

```css
.team-gantt-group[data-locked="true"] .team-gantt-bar,
.team-gantt-group[data-locked="true"] .team-gantt-summary-bar {
  /* 不使用 opacity：实色 + 锁图标 + 虚线外框（外框是 outline，不是 border） */
  background: var(--wi-fill-locked);
  outline: 1px dashed var(--wi-ink);
  outline-offset: -3px;
}
```

- 删除 `opacity: .55`。
- 锁图标仍在里程碑抬头；条内文案仍显示状态，避免“灰掉就看不懂”。
- `outline` 不占盒模型，不影响几何。

### 5.4 里程碑汇总条

```css
.team-gantt-summary-bar {
  border: 0;
  border-radius: var(--wi-radius, 6px);
  background: var(--wi-fill-pending);
  color: var(--wi-ink);
  position: relative;
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;
}
.team-gantt-summary-progress {
  position: absolute;
  inset: 0 auto 0 0;
  width: calc(var(--progress, 0) * 100%);
  background: var(--wi-progress);
}
.team-gantt-summary-label {
  position: relative;
  z-index: 1;
  color: var(--wi-ink);
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
}
```

- 进度层是实色，不是 alpha。
- 标签压在进度层上；两种实色都要过白字对比度（测试覆盖底与进度两档）。

### 5.5 表格优化

```css
.team-gantt-group-row,
.team-gantt-item-row { min-height: var(--team-gantt-row-h, 36px); }

.team-gantt-group-row:hover,
.team-gantt-item-row:hover { background: color-mix(in srgb, var(--text-strong) 3%, transparent); }

.team-dag-wi-open:focus-visible,
.team-dag-ms-open:focus-visible,
.team-gantt-item-plot:focus-visible {
  outline: 2px solid var(--focus-ring, var(--status-info));
  outline-offset: 2px;
  border-radius: var(--r-sm);
}
```

- 不使用 `width/height/top/left/margin/padding` 做过渡（前端宪法 §1.5）。
- 行 hover 仅底色；不移动几何。
- 焦点环必须可见，不能 `outline: none`。

### 5.6 详情页表格（WorkItem / 成员 / 依赖）

- 结构不变，只统一样式：`border-collapse: separate; border-spacing: 0`；外框与列分隔去掉，行分隔用 `--border-hairline` 的**背景**或行间距，不用 `border`。
- 表头 sticky；表头文字 `--text-dim`，字重 600；数值列右对齐 + `font-variant-numeric: tabular-nums`。
- 单元格 `padding: 6px 8px`；行高与甘特一致 `--team-gantt-row-h`。
- 行 hover 只改底色；可点击行的 `:focus-visible` 用同一焦点环。
- 空态文案不用骨架；沿用现状。

> “无边框”是甘特与详情表格的统一口径；不是把整页所有 `border` 全局清零（输入框、按钮、焦点环、弹窗仍需边界）。

---

## 6. 对比度与无障碍

### 6.1 对比度

- 白字 `#fff` 对五种 `--wi-fill-*` 与 `--wi-progress` 全部 ≥ 4.5:1（WCAG AA 正文）。
- 测试 `TestStatusLabelContrast`：
  1. 从 `styles.css` 读 `--status-*`（light/dark 两套）；
  2. 按 CSS 里的 `color-mix` 比例算出实际 fill；
  3. 算 `contrastRatio(fill, #fff)`；
  4. 五个状态 + 进度层 + locked 全部断言 ≥ 4.5。
- 若某状态不达标，只调该状态的混合比例，不换白字、不降字号。

### 6.2 不靠颜色单一通道

- 条内：白字状态词。
- 行首：状态图标（已有 `stateIcon`）。
- `aria-label` / `title`：完整状态（已有）。
- 里程碑：进度环 + `done/total` + 白字汇总。

### 6.3 动效

- 不新增动画；只保留既有 `transition: box-shadow`（A02/A08 允许）。
- 状态变化时颜色瞬时切换；不做缩放/弹跳。
- `prefers-reduced-motion` 下不新增例外。

---

## 7. 测试改动（必须先改期望，再改 CSS）

### 7.1 改写旧断言

| 位置 | 旧断言 | 新断言 |
|---|---|---|
| `team-board-view.test.mjs:1185` | locked 条 `opacity: .55` | 不存在 `opacity` 作用于条；locked 用 `--wi-fill-locked` + `outline` |
| `:1187` | `team-gantt-bar-label` 不存在 | 存在，且文本 = `stateText(status)` |
| `:478` | done 条 `background: var(--row-line)` | `background: var(--wi-fill-done)` |
| `:479-480` | pending 虚线 + `transparent` | pending 实色 `--wi-fill-pending`；无 `transparent` |
| `:481` | failed `border-width: 2px` | failed 实色 `--wi-fill-failed`；无 2px 描边 |
| `:1497+` | 条内零文字对比度 | 白字对五种 fill + 进度层 ≥4.5:1 |

### 7.2 新增门禁

| 用例 | 断言 |
|---|---|
| `TestGanttHasNoBorderDeclarations` | `TEAM_BOARD_CSS` 的 `.team-gantt-*` 规则无 `border` / `border-*`（`outline` 允许） |
| `TestWorkItemBarIsRoundedSolid` | `border-radius` 非 0；`background` 不是 `transparent` / `rgba(` |
| `TestWorkItemBarHasWhiteStatusLabel` | HTML 含 `.team-gantt-bar-label`；CSS 含 `--wi-ink: #ffffff` |
| `TestWorkItemBarNoOpacity` | 条规则不含 `opacity: <1` |
| `TestStatusLabelContrast` | 五种 fill + progress + locked 对白字 ≥4.5 |
| `TestSummaryBarRoundedSolid` | 汇总条圆角、实色、白字 |
| `TestGanttDenseHidesLabel` | `data-dense="true"` 时标签隐藏；默认显示 |

### 7.3 保留的旧覆盖

- 一行一件事（4 件 = 4 条）。
- 槽位几何（`--slot` / `--slot-span`）。
- 不作绝对定位、不切不叠。
- 依赖拓扑与屏障判据。
- 空里程碑不画汇总条。
- 提示 `title` 全文。

---

## 8. 验收

### 8.1 自动

```text
node --test gui/frontend/dist/team-board-view.test.mjs
node --test gui/frontend/dist/agent-conversation-view.test.mjs
node --test gui/frontend/dist/*.test.mjs
```

### 8.2 手工走查（GUI）

1. 打开团队看板：甘特无外框、无行/列边框；槽位网格仍能读出依赖层。
2. 五种状态的 WorkItem：条为圆角实色；白字状态词可读；深浅主题各看一遍。
3. locked 里程碑：无半透明；有锁图标与虚线外框；文字仍可读。
4. 里程碑汇总条：圆角实色；`已完成 n/m` 白字压在进度层上仍可读。
5. 键盘 Tab：里程碑头、WorkItem 行都有可见焦点环。
6. 窄栏（右栏 ~360px）与 8 槽以上：标签降级为图标，不出现半截字。
7. 关闭/重开、切换会话：无布局跳动；无新动画。

### 8.3 退回条件

- 任一状态白字对比度 <4.5。
- 仍存在 `opacity` 表达状态。
- 仍有 `border` 参与甘特几何。
- 旧断言被删除而不是改写（覆盖减少）。
- 引入 width/height 过渡或新循环动画。

---

## 9. 风险

| # | 风险 | 缓解 |
|---|---|---|
| F1 | 纯色填充让五种状态在色盲下难分 | 保留状态图标 + 白字；不靠色相单一通道 |
| F2 | 深色主题状态色变亮，白字不达标 | 只调混合比例；测试现算 |
| F3 | 窄槽白字被裁 | `data-dense` 降级为图标；`title`/`aria-label` 保留全文 |
| F4 | 去边框后行与行粘连 | 36px 行高 + hover 底色；不加回 border |
| F5 | 旧测试被误删 | 先改写断言，再改 CSS；覆盖清单见 §7.3 |

---

## 10. teammate → subagent 前端改名（与 M1 同步）

### 10.1 唯一解码点

新增 `gui/frontend/dist/protocol.js`：

```js
// normalizeAgentKind 是 teammate → subagent 的唯一兼容解码。
// 新 wire 只发 subagent + bound；旧事件/旧快照里的 teammate 在这里归一。
export function normalizeAgentKind(kind, bound) {
  if (kind === "teammate") return { kind: "subagent", bound: true };
  return { kind: kind === "subagent" ? "subagent" : kind, bound: Boolean(bound) };
}
```

要求：

- **新代码不得再写 `kind === "teammate"`**；所有读点经 `normalizeAgentKind`。
- `bound` 由 wire 字段提供；旧值解码时补 `true`。
- 事件名：新发 `subagent.tool.started` / `subagent.tool.completed`；旧 `teammate.tool.*` 在事件入口归一，UI 只认新名。

### 10.2 显示词

| 位置 | 旧 | 新 |
|---|---|---|
| `agent-conversation-view.js` 类型标签 | `TEAMMATE` / `SUBAGENT` 两值 | 统一 `SUBAGENT`；bound 加“绑定”chip |
| 详情页标题/占位 | “对 teammate 说” | “对子代理说” |
| `subagent-panel.js` 表头 | “子代理”已正确 | 保留；kind 列显示 `subagent` + bound |
| 团队看板成员行 | “teammate” | “子代理” |
| 角色会话视图 | “teammate 会话” | “子代理会话” |

### 10.3 需要改的文件

| 文件 | 改动 |
|---|---|
| `protocol.js` | 新增 `normalizeAgentKind` / 事件名归一 |
| `agent-conversation-view.js` | kind 判据、标签、占位 |
| `app.js` | `teammate.tool.*` 事件、`teammate:` 页 ref、角色会话详情 |
| `team-board-view.js` | `parseTeamPageRef` 的 `teammate`、成员行文案、`memberCurrentSessionOf` |
| `subagent-panel.js` | kind 列/文案 |
| `role-session-view.js` | 标题/文案 |
| `dot-view.js` | 若引用 teammate 文案 |
| 对应 `*.test.mjs` | 更新断言；保留旧值解码用例 |

### 10.4 测试

- `TestNormalizeAgentKindLegacyTeammate`：旧值 → subagent+bound。
- `TestAgentConversationViewRendersSubagent`：不再出现 `TEAMMATE` 标签。
- `TestTeamPageRefTeammateLegacy`：旧 `teammate:role` 页 ref 仍可解析（映射到 subagent）。
- `TestSubagentToolEventAlias`：旧事件名归一。
- `TestNoDirectTeammateKindChecks`：`grep` 门禁，只允许 `protocol.js` 与测试出现 `"teammate"`。

> 改名与样式是两个独立批次：M1 只做改名与解码；M6 只做视觉。不要把两批混在一个 diff 里，否则 review 无法判断哪条断言对应哪个意图。
