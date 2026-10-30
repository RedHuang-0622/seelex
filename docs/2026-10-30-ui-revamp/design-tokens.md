# Design Tokens 规范（2026-10-30 重塑）

> 事实源：`gui/frontend/dist/styles.css` 顶部 `:root` 与 `:root[data-theme="dark"]`。
> 本文是读法说明，不另立数值；两者冲突时以 CSS 为准。

## 1. 两轴换肤（沿用，不新建）

| 轴 | 载体 | 谁写 |
|---|---|---|
| 深浅 | `<html data-theme="light|dark">` → `:root` / `:root[data-theme="dark"]` | `styles.css`（中性基座） |
| 皮肤 | `<html data-skin="…">` → `dist/themes/<id>.css` | 皮肤包（**只**覆盖品牌 token：主信号 + 环境渐变） |

组件（含看板 `TEAM_BOARD_CSS`）只允许消费语义 token，不得自造色值。
本次把看板最后 22 个自造 hex 清成 0，正是这条规则的执行。

## 2. 通道划分（本次新增的唯一一族）

语义按"回答什么问题"分通道，一条通道只回答一个问题：

| 通道 | Token | 回答 | 允许出现在 |
|---|---|---|---|
| 状态 | `--status-running/-done/-failed/-info/-idle` + `--tint-*` / `--border-*` | 这件事好不好 / 到哪一步 | 任务条描边、状态词、状态图标、汇总条 |
| 身份 | **`--role-0..5`**（新增） | 这是谁（归属） | 任务条 3px 左沿、归属色点、成员头像 |
| 面 | `--bg / --panel / --surface / --surface-2 / --surface-3 / --panel-solid` | 谁在上面 | 所有容器 |
| 边 | `--border / --border-hairline / --border-strong / --border-field` | 层级与分隔 | 所有容器 |
| 文本 | `--text-strong / --text / --text-mid / --text-dim / --faint / --muted` | 主次 | 全部文字 |
| 主信号 | `--accent / --accent-strong / --on-accent`（皮肤桥接） | 品牌 | 只给选中态与焦点 |

### 2.1 `--role-*` 的取值

| Token | 浅色 | 深色 | 用途 |
|---|---|---|---|
| `--role-0` | `#5b6b8c` | `#93a3c4` | 身份槽 0 |
| `--role-1` | `#8a5f7a` | `#c08fa8` | 身份槽 1 |
| `--role-2` | `#3f7378` | `#6fb3b4` | 身份槽 2 |
| `--role-3` | `#6b7539` | `#a8b573` | 身份槽 3 |
| `--role-4` | `#5a5fa0` | `#9a9ede` | 身份槽 4 |
| `--role-5` | `#6b6a66` | `#a3a29c` | 身份槽 5 |

约束：

1. **低饱和**：6 色同屏只用来区分"这是谁"，不承担"好不好"，因此不取状态色相邻的高饱和色。
2. **深浅各定义一次**：`styles.css` 里 `--role-N:` 恰好出现 12 次（6 + 6），
   由 `team-board-view.test.mjs` 的 (u) 用例钉住。
3. **槽位由身份决定**：`roleSlotOf(role) = SHA256("agent:role")[18] % 6`，
   与"进入渲染的次序"无关 —— 计划里增减成员不会让其他人换色。
4. 派生色只由 token 混色得到，不另写 hex：`--bar-surface`(12%) / `--bar-progress`(45%) /
   `--bar-edge`(状态色 82% + `--text-strong` 18%)。

## 3. 几何与排版（沿用既有档位，看板本次收口）

| 属性 | Token | 值 | 看板用在哪 |
|---|---|---|---|
| 圆角 | `--r-sm` | 6px | 任务条、成员行、会话 chip、进度条、记数框 |
| 圆角 | `--r-md` | 8px | 甘特滚动容器（大型面板） |
| 间距 | `--sp-1..5` | 4 / 8 / 12 / 16 / 24 | 行内 gap 走 4/5/6/8px 档 |
| 字号 | `--text-xs` | 11px | 任务条状态词与百分数、成员次级行、动态两行 |
| 字号 | `--text-sm` | 12px | 成员名、看板基础字号 |
| 边框 | `--border-hairline` | 1px | 行间分隔、网格线（**永不比任务条更醒目**） |
| 动效 | `--duration-fast` + `--ease-out` | 150ms | 任务条悬停阴影、成员行背景 |

本次收口（看板 CSS 计数）：

| 指标 | 前 | 后 |
|---|---:|---:|
| 裸像素 `font-size`（9/9.5/10/10.5px 四档） | 27 | **0**（全部 `--text-xs`） |
| 自造 hex | 22 | **0** |
| `opacity` 声明 | 1（`.1`） | 2（都是 `1`） |
| `!important` | 0 | 0 |
| 裸像素圆角 | 23 | 13（全在详情页；本批未动） |

## 4. 使用纪律（硬约束）

1. **不新增第二套色**：任何组件要颜色，先找语义 token；找不到就报告，不自造。
2. **透明度不承担语义**：任务条 `opacity` 恒 1；状态只用颜色 / 线型 / 图标 / 进度。
   （唯一允许的透明层是头像底片的 `fill-opacity: .14` —— 它是"纸面"，不是状态。）
3. **状态色只有一处判据**：`[data-eff]` → `--row-line` 五条映射；派生色只由它推一次。
4. **不用 Emoji 当业务图标**：只用 `components.js` 的 `materialIcon()` 已注册键
   （未注册会静默回退 `account_tree`，那是"看起来有图标其实语义错"，
   本次因此修掉了 `fact_check` 的误用）。
5. **圆角走 token**：`--r-sm` / `--r-md`；不写 `border-radius: 5px`。
6. **深色不写第二套样式**：只写 `:root[data-theme="dark"]` 里那一段 token 覆盖。
