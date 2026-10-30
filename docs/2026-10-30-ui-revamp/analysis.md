# SeeleX 前端 UI/UX 重塑 · 现状分析（阶段 0）

> 日期：2026-10-30　范围：`gui/frontend/dist`（GUI 全部用户可见界面）
> 性质：一次性工作包的分析产物，不冒充长期事实源。
> 上游效力：[`../../docs/gui/FRONTEND-CONSTITUTION.md`](../../gui/FRONTEND-CONSTITUTION.md)（前端宪法 v1.0）> 本文。

本文是动手前的证据清单。所有数字来自 headless Chrome 的 `getComputedStyle` 实测与源码计数，
不是目测。复现脚本见 `.tmp/ui-revamp/`（临时，不入库）。

---

## 1. 当前页面结构分析

### 1.1 技术栈

| 项 | 事实 |
|---|---|
| 前端形态 | **原生 ESM + 单文件 CSS，无打包器**（`dist` 即源，浏览器直接加载） |
| 宿主 | Wails（Go）+ Chromium；`gui/assets.go` 内嵌 `gui/frontend/dist` |
| 样式来源 | `dist/styles.css`（约 348KB / 6500+ 行）+ `dist/themes/<skin>.css`（只给品牌 token） |
| 组件库 | `vendor/pico.min.css` 只做元素基线，`styles.css` 用类选择器接力 |
| 渲染方式 | 纯函数返回 HTML 字符串 + `innerHTML`；无虚拟 DOM、无框架 |
| 测试 | `node --test gui/frontend/dist/*.test.mjs`，基线 **1007 通过 / 0 失败**（约 71s） |
| 主题 | 两轴换肤：深浅（`<html data-theme>`）× 皮肤（`themes/*.css`） |

### 1.2 布局：现有"三栏"是什么

```
┌──────────────────────────────────────────────────────────────────────────┐
│ topbar（brand / 连接状态 / 终端 / 设置）                                   │
├──────┬────────────────┬───────────────────────────────┬───────────────────┤
│ nav  │ left-panel     │ workspace（中栏）              │ right-panel       │
│ rail │ 任务列表        │ 对话区 / 页面                  │ 项目 · 右栏页签    │
│聊天  │ · 会话          │ · conversation-tabs           │ · 状态            │
│定时  │ · 定时任务      │ · conversation / trajectory   │ · 工作台          │
│插件  │ · 插件 Skill    │ · scheduled-editor            │   ├ 目标           │
│      │                │                               │   ├ 团队看板 ←甘特  │
│      │                │                               │   └ 工作台         │
│      │                │                               │ · 代码（工作树…）  │
└──────┴────────────────┴───────────────────────────────┴───────────────────┘
```

**与任务书假设的偏差（必须先说清）**：

1. 任务书描述的左栏是 `Workspace / Overview / Projects / My Work / Inbox / Settings`，
   中栏是项目头部 + `Board | Timeline | Backlog | Docs | Activity` 五个页签。
   **这些在当前仓库里不存在**。实测：`Backlog` 出现 0 次、`My Work` 0 次、`Inbox` 0 次、
   `Overview` 2 次（与项目无关）。现有左栏是"聊天 / 定时任务 / 插件 Skill"三个真实业务页，
   中栏是对话工作区（会话页签），不是项目工作区。
2. 唯一存在的"项目"概念是 **右栏的 `项目` 段落**（`#project-name` / `#project-root`，
   `.project-heading`），以及右栏工作台页签里的 `团队看板`（`#team-board-view`）。
3. 因此任务书里"本次优先完成 **Timeline** 和 **Team / Activity**"在现有结构上对应的是
   **`renderTeamBoard()` 里的三节**：`renderTeamGantt()`（Timeline）、`renderTeamQueue()`
   （Team）、`renderTeamAudit()`（Activity）。这三节确实存在、确实在右栏、确实是本次改造面。
   `Board / Backlog / Docs` 没有实现 → 按任务书"不要伪造完整功能"不造。

### 1.3 实体与数据来源（只读投影，前端无写入口）

数据链：`store.TeamworkPlan` + `store.TeamworkEvent` + `jobs.Manager` → `dto.TeamworkBoardView`
→ `SessionRuntime.runtime.teamwork_board` → `app.js: teamBoardInput()` → `renderTeamBoard()`。

| 实体 | 关键字段 | UI 现状 |
|---|---|---|
| `TeamworkMemberView` | `role` `tools_policy` `worktree` `status`(只有 running/free) `queue` `current_session_id` `current_work_item` `assembly` | 右栏成员卡 |
| `TeamworkMilestoneView` | `id` `name` `depends_on`(屏障) `status` `content` | 甘特图分组抬头行 |
| `TeamworkWorkItemView` | `id` `role` `name` `status`(pending/running/review/done/failed) `depends_on` `gate` `next` `live` `interrupted` `started_at` `finished_at` | 甘特图任务行 + 任务条 |
| `TeamworkEventView` | `at`(**unix 秒**) `kind` `role` `handle` `node` `milestone` `work_item` `detail` | 右栏审计尾巴 |
| `TeamworkJobView` | `handle` `state` `exit_code` `node` `role` | 只在详情页 |

事件词表（`store/teamwork/model.go`，12 个权威取值）：
`plan` `dispatch` `join` `milestone` `retire` `close` `item` `accept` `fail` `settle` `recover` `message`。

**成员类型（Agent/Human）没有字段**。唯一可用的判据是契约常量
`dto.TeamworkRoleUser = "user"`（`main`/`user` 是内建角色，`team_plan` 拒绝把它们编入
`members[]`）。所以"Human 成员"在数据上只可能以 `role === "user"` 出现。

### 1.4 状态 → UI 映射现状

| 后端事实 | 前端折算 | 落在哪 |
|---|---|---|
| `item.status` | `effStatus(item)` → `running/done/review/failed/pending` | `[data-eff]` → CSS 变量 `--row-line` |
| `milestone.status` + 名下 done/total | `milestoneStatus()` / `milestoneEff()` | `[data-eff]` + 汇总条 `--progress` |
| `member.status` | `running` / `free`（两值） | 成员卡 `is-running` 描边 |
| `job.state` | `running/done/failed/killed` | 详情页作业行 |
| 依赖槽位 | `slotOf()` → `slot / slots` | 任务条 `--start / --span` |

时间轴语义：**横轴是"依赖槽位"，不是时间**（渲染件里写着
`横轴 = 依赖槽位（非时间）· 1 格 = 1 层依赖`，并有测试钉住"一个时间词都不许出现"）。
所以"Today 竖线 / 周末底色"在当前几何里**没有定义**，加上去就是伪造时间语义。

---

## 2. 当前 UI 的主要问题（实测）

### 2.1 甘特图任务条：形状不可见 + 假进度层（P0）

实测（headless Chrome，`getComputedStyle`，light/dark × 760/360px）：

| 指标 | light | dark | 判读 |
|---|---|---|---|
| 任务条底色 vs 纸面 对比度 | **1.08 – 1.16 : 1** | **1.31 – 1.40 : 1** | 低到"看不出有一条任务条" |
| 任务条文字 vs 条底色 | 11.1 – 13.0 : 1 | 8.3 – 9.3 : 1 | 文字可读（问题不在字色） |
| 任务条字号 | **9.5px/700** | 同 | 低于 `--text-xs: 11px` token |
| `.team-gantt-bar-fill` 宽度 | **126 / 130px（恒满宽）** | 同 | 宽度与状态/进度**无关** |
| `.team-gantt-bar-fill` 透明度 | **0.10** | 0.10 | 唯一的 opacity，纯装饰 |
| 任务条 opacity 链乘积 | **1** | 1 | **没有**祖先 opacity 压暗 |

结论（与任务书的偏差也要说清）：

- 任务书推测的"`opacity: 0.5` 表示未开始 / `0.6` 表示等待"**在本组件里不存在**；
  实测 opacity 链乘积恒为 1，没有任何状态用整体透明度表达。
- 真正的病根是两条：
  1. 任务条底色 = `color-mix(状态色 14%, panel-solid)`，与纸面几乎同色（1.1:1），
     形状只剩 1px 描边 + 3px 左沿；
  2. `.team-gantt-bar-fill` 用 `inset: 0` **恒满宽 + 10% 透明度**覆盖整条 —— 既不是进度
     （宽度恒定），也不承载状态（状态由 `--row-line` 单独给），纯粹把条再洗淡一层。
- 进度事实：**工作项没有 progress 字段**。真实分数只有两处 —— 里程碑 `done/total`、
  成员 `done/owned`。任务条上写 `68%` 只能是编造。

### 2.2 颜色体系被"模块私有调色板"切碎（P1）

`TEAM_BOARD_CSS` 自造 **22 个硬编码 hex**：`--team-dag-role-0..5`（12 个，浅深两套）
+ `--team-dag-ms-tone-0..4`（10 个，浅深两套）。这些值：

- 不属于 `styles.css` 的 token 层，`--r-*` 之外的模块私有色；
- 深色模式是**手写第二套 hex**，而不是走 token 映射（违反任务书"深色通过 Token 映射"）；
- `--team-dag-role-*` 在 `:root` 上解析为空（实测 `""`），只在 `.team-board` / `.team-page`
  作用域里有值 —— 换一个消费面就没色。

### 2.3 卡片堆叠 + badge 泛滥（P1）

- 成员：一位一张卡（`1px 描边 + 8px 圆角 + 9px padding`，行高 **69–73px**）。
  6 位成员 = 约 **440px** 竖向卡片堆，右栏只有一个 360px 宽的窄栏。
- 渲染件里 `class="chip` 出现 **33 次**，另有 `team-badge` / `team-status` / `team-count` 4 处。
  **状态、权责、事件类型全部走 chip** —— 正是任务书点名的"每个状态都套一个彩色 Badge"。
- 审计行：4/4 行有 `.chip`，颜色却只对 `milestone` 生效（其余中性）→ chip 既多余又不成体系。

### 2.4 头像无身份（P1，本次最高优先级模块）

- 成员头像 = `materialIcon("person")` 放在 32px 圆形底里，5 个成员实测
  **distinctAvatarCount = 1**（全等）。
- 仓库内**没有任何 identicon / 头像生成实现**（文件名、dist 源码 grep 均为 0）。
- 头像不绑定任何持久标识：`role` 已是稳定键，但没被用来生成图形。

### 2.5 审计流水不是"过程追溯入口"（P1）

- 0/4 行可点击（`clickable=false`）：`work_item` / `role` 就在字段里，却没挂入口。
- 时间靠 `app.js: localMinuteStamp()` 把 unix 秒转成 `YYYY-MM-DDTHH:MM`（正确，实测显示 `10:05`）；
  但行内没有"谁 · 做了什么 · 对象"的结构化读法，只有 `kind` chip + 拼接字符串。
- 事件只有 `detail` 一个字符串，**没有 before/after 结构化字段** → 任务书要求的
  "- progress: 52% / + progress: 68%" 无法从真实数据生成。

### 2.6 其它实测缺陷

| # | 问题 | 证据 |
|---|---|---|
| 1 | `stateIcon("review")` 用 `materialIcon("fact_check")`，但 `fact_check` **未注册** | `components.js` 只有 49 个键，无 `fact_check`；`materialIcon` 对未知名回退 `account_tree` → "待验收"显示成组织树图标 |
| 2 | `.chip` 有两处**形状冲突**的定义（全局，非看板） | 一处 `border: 0 / --r-md / 10px mono`，另一处 `1px border / 999px 胶囊 / 10.5px`；同特异性后者胜 → 谁后加谁说了算 |
| 3 | 裸像素圆角 23 处、直写字号 4 种（9/9.5/10/10.5px）都在 `TEAM_BOARD_CSS` | `style-baseline.test.mjs` 只扫 `styles.css`，看板 CSS 在 JS 字符串里**绕过了半径闸** |
| 4 | `.badge` 两处定义 | 第二处是 `.app-shell .badge`（作用域化，**不是**重复缺陷，此条为排除项） |

`!important` 计数：`styles.css` 14（存量）、`TEAM_BOARD_CSS` **0**、`app.js` 0 → 本次不得新增。

---

## 3. 涉及的组件与文件

| 文件 | 角色 | 本次是否改 |
|---|---|---|
| `gui/frontend/dist/team-board-view.js` | 看板渲染件（甘特 / 成员 / 审计 / 详情页）+ `TEAM_BOARD_CSS` | **主改** |
| `gui/frontend/dist/team-board-view.test.mjs` | 79KB，钉住 DOM 与 CSS 字符串 | **改（同步契约）** |
| `gui/frontend/dist/styles.css` | token 事实源 | **加**角色色族 token（深色走既有 dark 基座） |
| `gui/frontend/dist/identicon.js` | 新增：稳定身份头像 | **新增** |
| `gui/frontend/dist/identicon.test.mjs` | 新增：算法不变量 | **新增** |
| `gui/frontend/dist/app.js` | 只做搬运（`teamBoardInput` / `ensureTeamBoardStyles` / 详情页栈） | 小改：搬 `gate`/`next`，无其它 |
| `gui/frontend/dist/components.js` | `materialIcon` 图标注册表 | **不改**（缺 `fact_check` 用已注册名替代） |
| `gui/frontend/dist/team-board-preview.html` | 静态预览（亦引用渲染件） | 跟随断言核对 |
| `gui/frontend/preview/team-board-gantt.html` | 手工预览页 | 作为改造前后截图 harness |
| `docs/2026-10-30-ui-revamp/*` | 分析 / token / 交付记录 | 新增 |

**不动**：`application/`、`backend/`、`store/`、`contract/`（零后端改动）、左栏导航、
对话区、轨迹、文件预览、定时任务、设置、插件页。

---

## 4. 预计修改范围

| 阶段 | 内容 | 预估改动 |
|---|---|---|
| P1 | 角色色族 token 进 `styles.css`（浅/深两处映射），删除 `TEAM_BOARD_CSS` 22 个 hex | ~30 行 CSS |
| P2 | 任务条 DOM/CSS 重写：不透明底 + 独立进度覆盖层 + 状态图标 + 11px 文字 + hover 全文；汇总条填充改实色 | ~60 行 JS + ~40 行 CSS |
| P3 | `identicon.js`（SHA-256 + 5×5 中心对称 + 5 种几何 + 缓存 + 校验）+ 接线成员头像 | 新增 ~230 行 |
| P4 | 成员列表改紧凑行；审计改时间线 + 可点对象 | ~90 行 JS + ~50 行 CSS |
| P5 | hover / focus-visible / 空态 / `@container` 收口 | ~30 行 CSS |
| P6 | 测试同步 + 新不变量 | ~120 行测试 |

总量级：**生产代码约 450 行、测试约 120 行、CSS token 30 行**，单文件单车道串行落地。

---

## 5. 可能影响现有交互的地方

| 交互 | 现状 | 本次处理 | 风险 |
|---|---|---|---|
| 点里程碑名 → 里程碑详情弹窗 | `data-team-ms-open` | 保留原钩子 | 低 |
| 点工作项编号 / 点任务条绘图区 → WI 详情 | `data-team-page-open="item:<id>"` | 保留原钩子 | 低 |
| 点成员名 → 成员详情 | `data-team-member-open` | 保留原钩子 | 低 |
| 点"当前会话"chip → 实时执行面 | `data-team-role-open` + `data-team-role-session` | 保留原钩子 | 低 |
| 任务行 hover → `data-tip` 摘要 | 已实现 | 保留并补全文 | 低 |
| 详情页返回栈 | `app.js` 管 | 不动 | — |
| `.chip` 的全局外观 | 两处冲突定义 | **本次不动全局 chip**，只让看板不再依赖它做状态 | 中（若别处依赖后者） |
| 类名 `team-member-card` / `team-event` 等 | 测试与静态预览引用 | 重命名时同步测试与预览 | 中 |

---

## 6. 分阶段实施方案

1. **P1 Tokens**：`styles.css` 增 `--role-0..5`（浅色低饱和 6 色）+ 深色基座内映射；
   看板 CSS 改为 `var(--role-N)`，删除私有 hex 与深色第二套。验收：看板 CSS 硬编码 hex = 0。
2. **P2 甘特条**：`opacity` 归位为 `1`；底层不透明面 + 1px 状态描边；进度用**独立覆盖层**
   `width: calc(var(--progress) * 100%)`，数据只取真实分数（done=1 / pending=0 / 其余为
   `none` 不填），字色 `--text-strong` 覆盖在两层之上；字号 `--text-xs`。验收：条 vs 纸面
   对比度 ≥ 3:1；无 opacity 承担状态；进度层宽度随真实数据变化。
3. **P3 Identicon**：`identicon.js`（`sha256` + 对称网格 + palette + SVG + cache），
   `renderAvatar(namespace, id, size)`；接线成员头像（24/28/32/40 四档）。
4. **P4 Team / Activity**：成员改紧凑行（头像 + 名字 + 角色/权责 + 右侧状态 + 工作量）；
   审计改时间线（图标 + 谁 + 动作 + 对象按钮 + 时间/详情两行）。
5. **P5 状态与响应式**：hover / `:focus-visible` / 空态文案 / 窄栏 `@container`。
6. **P6 验证**：`node --test dist/*.test.mjs`、`go build ./...`、headless 前后测量与截图。

### 设计妥协（业务优先，先声明）

| 任务书要求 | 妥协与理由 |
|---|---|
| 项目头部 `Projects / Agent Runtime` + 5 个页签 | **不存在即不造**。现有"项目"只有右栏 heading；新建一整套项目工作区属于重写前端，违反"不推倒重建"。`Board/Backlog/Docs` 未实现，不伪造。 |
| 左栏 `Workspace/Overview/Projects/My Work/Inbox/Settings` | 现左栏三项是真实业务（聊天/定时任务/插件）。替换会删功能，保留原样。 |
| 任务条 `68%` 进度 | 工作项**无 progress 数据**。仅 done=100% / pending=0% 为真；running/review/failed 走状态语义（不填假数）。 |
| Activity 的 `-52% / +68%` 前后对比 | 事件只有 `detail` 字符串，无结构化 diff。改为忠实展示 `detail`，不造对比。 |
| Today 竖线 / 周末底色 | 横轴是依赖槽位而非时间，加时间标记会伪造语义。尺寸/刻度/网格线只做对比度收口。 |
| 依赖连接线 | 上一版边线几何已被**有意删除**并写进注释；恢复要重做 y 轴测量，属"推倒重建甘特图视觉"。依赖信息仍由槽位顺序 + `等 M1 + M2` + hover 全文承载。 |
| Agent / Human 分区 | 不用两套组件。成员统一一行，类型只由 `role === "user"` 判定（契约常量），其余为 Agent。 |
