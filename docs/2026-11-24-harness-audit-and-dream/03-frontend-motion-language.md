# 前端动画语言描述与统一设计规范

> 状态：**只读代码审计与设计规范（未修改代码）**　日期：2026-11-24
>
> 审计对象：[`docs/gui/FRONTEND-CONSTITUTION.md`](../gui/FRONTEND-CONSTITUTION.md)、[`gui/frontend/dist/styles.css`](../../gui/frontend/dist/styles.css)、[`gui/frontend/dist/motion.js`](../../gui/frontend/dist/motion.js)、[`gui/frontend/dist/spring-motion.js`](../../gui/frontend/dist/spring-motion.js)、[`gui/frontend/dist/motion-contract.test.mjs`](../../gui/frontend/dist/motion-contract.test.mjs)。

---

## 1. 现状代码审计：已有基座与真实缺口

### 1.1 技术栈与实测指标

Seelex 桌面 GUI 基于 Wails + 原生 ES Modules（无 React/Vue/打包器），所有样式集中在单文件 `gui/frontend/dist/styles.css`（7,648 行 / 380KB），动效逻辑收口在 `motion.js`（274 行）与 `spring-motion.js`（76 行），由 `node --test gui/frontend/dist/*.test.mjs` 做自动化契约守护。

实测代码扫描结果非常干净：
- `@keyframes` 数量：仅 **3 个**（`conversation-skeleton-sheen`、`loading-text-shimmer`、`html-embed-activity`），克制程度极高；
- `transition` 声明总数：**56 处**，其中 `transition: all` 为 **0 处**，涉及 `width/height/top/left/margin/padding` 的布局重排动画为 **0 处**；
- `prefers-reduced-motion` 统一收口在 `motion.js:25`（且由 `motion-contract.test.mjs:256` 禁止其他文件重复写 `matchMedia`）；
- 层叠秩序统一由 `--layer-behind(-1)` 至 `--layer-window(160)` 16 级 token 管控（`styles.css:159-176`）。

### 1.2 实测发现的 4 处细节缺口

| # | 代码位置 | 现状问题 | 改进建议 |
|---|---|---|---|
| **M1** | [`styles.css:846`](../../gui/frontend/dist/styles.css#L846) | 全文件唯一残留的硬编码时长：`animation-delay: calc(var(--loading-index) * 80ms);` | 替换为 `calc(var(--loading-index) * var(--motion-stagger) * 2)` 或统一收口到 token |
| **M2** | [`spring-motion.js:11`](../../gui/frontend/dist/spring-motion.js#L11) | `settle` 预设 `stiffness: 420, damping: 30, mass: 1` 的阻尼比 $\zeta = \frac{30}{2\sqrt{420}} \approx 0.732$（约 3.4% 过冲），用于对话行首次入场 `markEntering` 与回合结束落位时略带「弹跳感」，与精密仪器克制气质有轻微张力 | 收紧 `settle` 至 `damping: 37`（$\zeta \approx 0.90$）或临界阻尼 `damping: 40.99`（$\zeta = 1.0$），让消息落位像机械指针「稳稳刹停」而非回弹 |
| **M3** | `styles.css:193-204` vs `spring-motion.js:6-12` | CSS 缓动（`cubic-bezier`）与 JS WAAPI（`linear(...)` 物理弹簧）双轨并存，缺少明确的「何时用 CSS、何时用 Spring」选型矩阵 | 确立唯一分工：**颜色/阴影/微位移 hover·active 走 CSS token；空间进出/模态/抽屉/列表增量落位走 WAAPI Spring** |
| **M4** | `FRONTEND-CONSTITUTION.md` §1.3 | 动作表 `A01–A16` 覆盖了前台交互与流式输出，但缺少 **Dream / 后台静默任务** 的低打扰动效语义 | 增补 `A17`（后台静默巩固态）：仅托盘/状态栏微弱节奏信号，严禁向主对话视口泄漏动画 |

---

## 2. 动画语言定位：「精密仪器 · 阻尼机械」（Precision Instrument Motion）

### 2.1 视觉与物理隐喻

Seelex 的界面基调是**暖纸上的精密工程工作台**（浅色基座 `#f7f6f2` / 面板 `#fbfaf6` / 纯白卡片 `#ffffff` + 低饱和身份色 `--role-0..5` + 4 组语义状态色 `running/done/failed/info`）。与之匹配的动效语言不是消费级 App 的「弹性果冻」，而是**高级游标卡尺与机械快门的阻尼质感**：

1. **快起稳停（Decisive Start, Dead-Stop Settle）**：起势果断，落位无多余晃动，绝不让用户等动画播完才能点下一个按钮。
2. **锚点恒静（Anchored Chrome）**：外壳、顶栏、左导航、右栏边框、输入框外框在一切常规交互中保持绝对静止；只有**发生状态变化的最小局部区域**在动。
3. **单主信号（Single Activity Channel）**：同一视口内同时只存在一个运行中活动信号（工具 Shimmer 或流式接收），终止后立即收敛为静态终态。
4. **物理可中断（Interruptible by Input）**：任何用户的点击、切会话、滚动或取消都能立即打断未完成的过渡，按 `viewVisibilityIntent()` 收敛到目标终态，绝不重播或卡死在 `opacity: 0`。

### 2.2 统一时间标尺（Duration Scale）

| Token | 时长 | 物理角色 | 适用场景 |
|---|---:|---|---|
| `--duration-micro` | `100ms` | 触觉微反馈 | 按钮按压下沉（1px / scale 0.98）、勾选态 |
| `--duration-fast` | `150ms` | 态切与退场 | hover/focus 变色、状态切换（running→done）、弹窗/视图退出、滚动边缘阴影 |
| `--duration-normal` | `250ms` | 空间进入 | 弹窗打开、视图/页签切入、列表新行增量入场、数字里程表 `rollNumber` |
| `--duration-slow` | `400ms` | 大幅面过渡 | 复杂面板切换兜底（慎用） |
| `--duration-shimmer` | `1.8s` | 持续运行节拍 | 唯一允许循环的节拍：工具运行中文字扫光、已知结构骨架屏 |
| `--motion-stagger` | `40ms` | 微错峰步长 | 小批增量入场错峰（总序列硬上限 `--motion-sequence-max: 500ms`） |

### 2.3 弹簧物理矩阵（Spring Physics Presets）

二阶弹簧阻尼方程 $\ddot{x} + \frac{c}{m}\dot{x} + \frac{k}{m}(x - 1) = 0$，阻尼比 $\zeta = \frac{c}{2\sqrt{km}}$：

| 预设名 | 刚度 $k$ | 阻尼 $c$（建议值） | 阻尼比 $\zeta$ | 物理特性 | 时长 | 唯一用途 |
|---|---:|---:|---:|---|---:|---|
| `press` | `1200` | `69.28` | `1.00`（临界阻尼） | 干脆下陷、零回弹 | `100ms` | 按钮/菜单项按压 |
| `state` | `800` | `56.57` | `1.00`（临界阻尼） | 迅速收敛、无抖动 | `150ms` | 遮罩淡入、状态高亮切换 |
| `exit` | `900` | `72.00` | `1.20`（过阻尼） | 利落退场、绝不拖泥带水 | `150ms` | 弹窗关闭、旧视图退出 |
| `enter` | `500` | `39.35`（原 37） | `0.88`（微欠阻尼） | 极轻微呼吸感（<0.3% 过冲） | `250ms` | 模态卡片、抽屉内容、新视图进入 |
| `settle` | `420` | `38.94`（原 30） | `0.95`（近临界） | 稳重刹停、不弹跳 | `280ms` | 对话新行首次插入、回合正文收尾落位 |

> **选型铁律**：
> - **CSS Transition（`--ease-out` / `--ease-in`）**：只做 `color`、`background-color`、`border-color`、`box-shadow`、`opacity` 与纯 hover/active 微位移。
> - **WAAPI `animateSpring`（36 点 `linear()` 采样）**：专司「节点出现 / 消失 / 视图切入 / 模态开合 / 回合落位」，并配合 `animation.cancel()` 兜底防止丢帧残留 `opacity: 0`。

---

## 3. 核心交互节奏规范（Cadence & State Machine）

### 3.1 加载态 4 档等待协议（Anti-Flash）

```text
0ms ─────── 100ms ─────────────────── 1s ───────────────────────── 10s ────────────►
│  静默期    │      轻量原位反馈       │     已知结构→零CLS骨架     │   确定性进度   │
│ 不出任何   │ 动词+对象文案+局部活动  │     未知结构→状态文案      │ 阶段·耗时·取消 │
│  loader    │ ("正在读取 config.go") │  (3-5 行，共用真实容器类)  │   或转后台入口 │
```

### 3.2 流式输出节奏（Streaming Cadence）

- **合批窗口**：`STREAM_TICK_MS = 50ms`（20fps 文本刷新节拍，把高频 SSE token 与 DOM 写入彻底解耦，杜绝每 token 重排）。
- **进入滞回**：`STREAM_ENTER_HYSTERESIS_MS = 100ms`（短于 100ms 的瞬时响应不切入「接收中」视觉态）。
- **退出滞回**：`STREAM_EXIT_HYSTERESIS_MS = 150ms`（避免网络微抖动造成状态闪烁；终态事件到达时**立即刷清尾包**并执行局部 `settle`）。
- **滚动锚定**：用户未手动上滚时吸附底部；一旦用户向上滚动超过阈值，立即让出滚动控制权，禁止「抢滚轮」。

### 3.3 增补语义动作表（A17 · Dream 后台静默巩固态）

| 动作 ID | 场景 | Purpose | Trigger | 动效表达 | 静止元素 | Reduced-Motion 降级 |
|---|---|---|---|---|---|---|
| `A17` | Dream 空闲期记忆巩固运行中 / 完成 | `Feedback` | `state change` | 仅状态栏/托盘图标显示低频柔和状态点（周期 `3.6s` 仅 `opacity: 0.45↔1`，不抢占主视口 shimmer 预算）；完成后 150ms 切为静态徽标并可选 `+N 条记忆` 里程表滚动（`A14`） | 对话区、左右栏、composer、滚动条 | 静态图标 + 状态文案「记忆整理中 / 已巩固 N 条」 |

---

## 4. 无障碍与降级铁律

当 `@media (prefers-reduced-motion: reduce)` 或 `prefersReducedMotion() === true` 时：
1. **所有位移动画归零**（`transform: none`），所有时长归零，直接落终态；
2. **禁止借降级之名隐藏信息**：`rollNumber` 直接写终值、Shimmer 去掉扫光但保留「正在运行 `<tool>`」文案与 `aria-busy="true"`、模态立即关闭并将焦点归还触发按钮；
3. **自动化守门**：所有新增动效必须登记进 `motion-contract.test.mjs`，由 `node --test` 持续验证零回归。

> 可在同目录 [`preview.html`](preview.html) 的 **「前端动画实验室」** 页签中直接交互体验上述全部物理参数、曲线对比、50ms 流式 cadence 与 Reduced-Motion 一键降级。
