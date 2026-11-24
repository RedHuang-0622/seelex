# 前端动画语言设计：从「过渡 token」到「事件动效语言」

> 状态：设计（未实施，未改任何代码）
> 依据：`gui/frontend/dist/styles.css`（7,648 行）、`spring-motion.js`（76 行）、`motion.js`（233 行）、`docs/gui/FRONTEND-CONSTITUTION.md`（523 行）
> 一句话：**这个项目的动画不缺规范，缺的是「说得出话」——它只有一套扫光词汇表。**

---

## 0. 先给结论

现状是**三好三缺**：

| 好 | 证据 |
|---|---|
| 有真实的物理引擎 | `spring-motion.js` 用解析解算二阶常微分方程（`springStepResponse`），并把阶跃采样成 CSS `linear()`（`springEasing`），末端钉死 `1` 保证终态正确 |
| 有语义动作表 | `FRONTEND-CONSTITUTION.md` §1.3 的 A01–A16，每条都有 Purpose / Trigger / 表达 / 降级 |
| 有降级纪律 | §5.4 + CSS 中 6 处 `prefers-reduced-motion`，且禁止"以 reduced-motion 为由隐藏内容" |

| 缺 | 证据 |
|---|---|
| **两套物理轨道并存** | JS 弹簧只接了 9 个调用点（`app.js` L518/531/2864/5059/5063/5090/5094/6989、`conversation-view.js` L755）；CSS 侧 56 处 `transition` 全是固定 `cubic-bezier`，`linear()` 在 7648 行 CSS 里出现 **0 次** |
| **动画词表只有"扫光"** | 全部 3 个 `@keyframes` 是同一个母题的三份复制：`conversation-skeleton-sheen`、`loading-text-shimmer`、`html-embed-activity` |
| **用关闭代替设计** | `styles.css` L4558 一条 `transition: none !important` 一次性关掉 9 个组件：`.syringe-piston`、`.plan-board-bar`、`.reasoning-chevron`、`.side-more-summary::before`、`.collapse-chevron`、`.session-group-chevron`、`.plan-dot`、`.plan-node-card`、`.perm-profile-chip` |

第三条最说明问题：**当一个组件的过渡被整体禁掉，通常不是因为它不需要动，而是因为它动起来不对。** 关掉是止损，不是设计。

---

## 1. 根本诊断：宪法覆盖「交互」，不覆盖「事件」

A01–A16 描述的是**通用 UI 交互**：按下、悬停、展开、弹窗、切页、列表插入、数字滚动。

但 Seelex 的核心界面不是聊天框，是**看板 + 会话 + 轨迹**。它真正需要被"说出来"的是**时间性事件**：

```
工作项 ready → dispatched → running → merge → review → accept
里程碑屏障开闸        子代理 spawn → progress → reclaim
审批闸 open → closed   目标 goal_begin → goal_done
```

这些事件在 README 里被定义为产品本身——「看板是头、会话是身、computer use 是手」——**却在动效宪法里一条都没有**。

所以现状是：按钮按下去有 1px 下沉（A01 严谨到位），但**一个工作项从派发到验收的七个小时里，界面对这件事一句话都没说**。

这就是本方案要补的那一层：**E 系列（Event）动效语义**，与 A 系列并列，不替换。

---

## 2. 分层设计

```
L3  降级层   每个 E 动作的终态（reduced-motion）
L2  编排层   一帧一动作 / 序列 ≤500ms / 因果方向单向
L1  语义层   A01–A16（通用交互） + E01–E12（harness 事件）   ← 新增
L0  物理层   SPRING_PRESETS 5 档（已存在，扩展到 7 档）
```

### 2.1 L1：E 系列事件动作表（新增）

每条沿用宪法 A 表的五列格式，便于并入门禁。

| ID | 事件 | Purpose | Trigger | 动效表达 | 降级 |
|---|---|---|---|---|---|
| `E01` | 工作项被派发 | `Continuity` | `state change` | 行底色 `ready`→`dispatched`（150ms `--ease-out`）；行内 `[data-status]` 标记向右移出 4px 并 `settle` 落位 | 直接改底色与状态文字 |
| `E02` | 里程碑屏障开闸 | `Continuity` | `state change` | 屏障轨 `clip-path` 从上向下收至 0（400ms `--ease-out`）；**下游节点不 stagger**（见 §2.2 预算），只统一换描边色 | 直接移除屏障轨 |
| `E03` | worktree 合并入主线 | `Continuity` | `state change` | 节点到主线之间生成一条"缝合"描边，`clip-path` 左→右生长（200ms `--ease-linear`）；**节点本身不位移** | 直接显示缝合线终态 |
| `E04` | 等待人工裁决 | `Feedback` | `state change` | 只播**一次**双向扫光（1.8s，与 A09 shimmer 同源），**不循环** | 静态等待文字 |
| `E05` | 验收通过 | `Feedback` | `state change` | 勾选描边闭合 + 行底色转 `done` 语义色，`settle` 300ms；行高/列宽不变 | 直接转色 |
| `E06` | 判定失败 | `Feedback` | `state change` | 行左移 2px 单次回弹（≤1 次）；底色转 `failed`（150ms） | 直接转色，不位移 |
| `E07` | 回合结算 | `Continuity` | `state change` | 最后一条 assistant 正文 250ms `settle`（复用 `conversation-view.js` L755 既有调用，统一到 E07 语义名） | 不播 |
| `E08` | 审批闸打开 | `Continuity` | `state change` | composer 上方条 `opacity` 0→1 + `translateY` 6px→0（250ms `enter`）；**不得动画 height**（宪法 §1.5） | 直接显示 |
| `E09` | 子代理 spawn | `Continuity` | `state change` | 子会话行从父行位置 `translateY(-6px)` + `opacity` 入场（250ms `enter`） | 直接出现 |
| `E10` | 子代理 reclaim | `Continuity` | `state change` | 子会话行 `opacity`→0 + 向父行方向 4px（150ms `exit`） | 直接消失 |
| `E11` | 工具运行 → 收束 | `Feedback` | `state change` | 沿用 A09：**只让工具名字段 shimmer**，收束时 shimmer 停止、状态色切换（150ms）；`.tool-run[aria-busy]` 已有承载 | 去掉 shimmer |
| `E12` | 目标收口 | `Continuity` | `state change` | 看板区一次性容器级揭示（600ms，`--duration-slower` 的**唯一**合法用途） | 直接显示 |

**E04 的设计说明**：宪法 §1.5 明令禁止"无运行状态仍持续播放的循环动画"。所以"等待裁决"不能做成呼吸灯。改成**一次性扫光**——它在说"这里在等你"，说一遍就够，反复说是骚扰。

---

### 2.2 L2：编排规则（新增三条硬约束）

| 规则 | 内容 | 理由 |
|---|---|---|
| **一帧一动作** | 同一动画帧内，只允许一个 E 动作驱动视觉变化；其余排队 | 防止"派发 + 开闸 + 合并"同时发生时的画面打架 |
| **因果单向** | 动效方向只允许 左→右 / 上→下；不得反向 | 时间的因果方向应该被看出，而不是被猜出 |
| **动效预算** | 单次交互的动效总时长 ≤ 500ms；序列 ≤ 3 个动作；交错间隔 40ms、交错项 ≤ 5 | 沿用宪法 §4.4，扩大到 E 系列 |

**为什么 E02 明确禁止 stagger**：一个里程碑下可能有 20 个工作项。宪法 §4.4 写的是"交错项 3–5 个"，20 项逐个点亮会变成 800ms 的烟花——**那是表演，不是信息**。批量状态变化只做容器级变化。

---

### 2.3 L0：物理层扩容（5 → 7 档）

现有 `SPRING_PRESETS`（`spring-motion.js` L20-25）：

```js
press:   { stiffness: 1200, damping: 69.282, mass: 1, durationMs: 100 }  // ζ=1.00
state:   { stiffness:  800, damping: 56.569, mass: 1, durationMs: 150 }  // ζ=1.00
enter:   { stiffness:  500, damping: 37,     mass: 1, durationMs: 250 }  // ζ=0.83
exit:    { stiffness:  900, damping: 72,     mass: 1, durationMs: 150 }  // ζ=1.20
settle:  { stiffness:  420, damping: 30,     mass: 1, durationMs: 300 }  // ζ=0.73
```

建议**只加两档，不加更多**：

| 新档 | 用途 | stiffness | damping | mass | ζ | 时长 |
|---|---|---:|---:|---:|---:|---:|
| `barrier` | E02 屏障开闸：要"缓慢而确定"，比 enter 更重 | 320 | 35.8 | 1 | **1.00** | 400ms |
| `stitch` | E03 缝合线生长：要"匀速推移"，不用弹簧语义 | — | — | — | linear | 200ms |

`barrier` 用临界阻尼（ζ=1.00）：开闸必须是**确定的事实**，不能回弹。
`stitch` 刻意不给弹簧参数——它是线性生长，用 `--ease-linear`，不进 `SPRING_PRESETS`。**不要为了统一而把线性动作用弹簧模拟，那样反而失真。**

---

### 2.4 统一两套轨道：CSS 变量注入法（关键实现建议）

这是本方案里唯一需要写代码的地方，而且是**一次性的**：

`spring-motion.js` 已经有 `springEasing(preset, samples)`，它返回一个 `linear(...)` 字符串。在应用启动时把采样结果写成 CSS 自定义属性：

```js
// 伪代码：启动时执行一次
const root = document.documentElement;
for (const [name, preset] of Object.entries(SPRING_PRESETS)) {
  root.style.setProperty(`--spring-${name}`, springEasing(preset, 36));
}
```

于是 CSS 侧可以**逐步**把固定曲线换成弹簧采样曲线：

```css
/* 现状 */
transition: transform var(--duration-normal) var(--ease-out);

/* 迁移后（同一条规则，只是曲线来源变了） */
transition: transform var(--duration-normal) var(--spring-enter);
```

这样做的三个好处：

1. **56 处 transition 可以逐条迁移**，不必一次性重写；
2. CSS 与 JS **共用同一份物理定义**（`SPRING_PRESETS` 仍是唯一事实源，符合宪法 §4.3.3"组件不得另写第二套数值"）；
3. 现有 `--ease-out` 等 token **保留为兜底**，迁移未完成的组件不会崩。

顺带两件清理：

- **清掉 `--dur-*` 别名**。`styles.css` L205 有 `--dur-fast: var(--duration-fast);`，但 L418、L1004、L2053 等处仍在用旧名。规范是 `--duration-*` 六档（L193-198），别名应删除并把调用点改齐——**两套名字并存，等于两个事实源**。
- **重审 L4558 的 9 个 `transition: none`**。逐个归类到 E/A 动作：
  - `.plan-dot` / `.plan-node-card` → E01/E05 的承载件（应该用 `state` 弹簧，不是关掉）
  - `.perm-profile-chip` → A02（hover/focus）
  - `.collapse-chevron` / `.session-group-chevron` / `.reasoning-chevron` → A03（展开/收起）
  - `.plan-board-bar` / `.syringe-piston` → 需要单独看它们原来的动画为什么会抖，再决定

---

## 3. 视觉语言的三条"性格"

规范之外，语言需要性格。建议这三条作为 Seelex 的动效气质：

**① 一切都很轻，但都不含糊。**
位移上限 6px（宪法 §4.4 已是如此）。这个界面是长时间凝视的工作台，不是落地页。**动效的存在感应当低于内容本身**。

**② 只描述事实，不渲染情绪。**
不做庆祝、不做烟花、不做震动。E05 验收通过只是"描边闭合 + 转色"，没有彩带。**因为这里每天会有上百次验收，庆祝第一百次就是噪音。**

**③ 时间的形状要看得见。**
派发是"向右出去"，回收是"向左回来"，合并是"缝合生长"。**方向本身携带信息**——用户不看文字也能知道一件事在往前走还是往回退。

---

## 4. 落地顺序

| 序 | 动作 | 量 | 收益 |
|---|---|---|---|
| 1 | `spring-motion.js` 注入 CSS 变量 + 清 `--dur-*` 别名 | 小 | 两套轨道合一 |
| 2 | 新增 `barrier` 档、`stitch` 线性规则 | 小 | E02/E03 有物理依据 |
| 3 | E01/E05/E06（工作项三态）先落地 | 中 | 看板第一次"会说话" |
| 4 | 重审 L4558 的 9 处 `transition:none` | 中 | 消除"关掉了事" |
| 5 | E02/E03/E09/E10（屏障/缝合/spawn/reclaim） | 大 | 编排可视化 |
| 6 | 把 E 表并入 `FRONTEND-CONSTITUTION.md` §1.3 并加门禁测试 | 小 | 长期防腐 |

**先做 1+3**。第 1 项让后来的每一条 CSS 都能自动吃到弹簧；第 3 项让看板立刻有反馈。这两件加起来不到两天。

---

## 5. 验收方式（可执行，不靠肉眼）

动效最容易被"感觉还行"糊过去。建议三条机器可验的断言：

1. **词表断言**：`styles.css` 里所有 `transition` / `animation` 的时长值必须来自 `--duration-*` token，出现裸毫秒值即失败（宪法 §4.1 已要求，现在没门禁）；
2. **禁用断言**：不得新增 `transition: none`（只允许减少）；`linear()` 出现次数应随迁移单调上升；
3. **reduced-motion 覆盖率**：每个含 `animation` 的选择器，必须在 `prefers-reduced-motion` 块里有对应终态声明——否则失败。

这三条都可以写进 `e2e` 的 CSS 结构测试，与既有的 `view_lock_nesting_gate_test.go` 同族。

---

## 6. 别做的事

- **不要引入动效库**（Framer Motion / GSAP / anime.js）。这个前端是 vanilla JS + 单 CSS 文件，引入运行时动效库会同时打破"零构建"和"单一事实源"两条现有优势。现成的 `springStepResponse` 已经够用。
- **不要做"AI 在思考"的持续动画**。宪法 §1.5 已禁；如果确实需要表达"在跑"，用已有的 `aria-busy` + 单条 shimmer（A09/E11），不要发明第二种。
- **不要给 E 系列加超过 12 条**。每加一条就多一个要维护、要降级、要测的语义。**宁可少说几句，也不要说了不算。**
