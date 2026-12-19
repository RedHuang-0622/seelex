---
schema_version: 1
name: impeccable
description: 前端设计纪律与确定性检测器（Impeccable 移植）
include: []
exclude: []
---

# Impeccable 前端设计纪律

`$impeccable` 是**设计垂直面**的专业能力：把「AI 生成前端」最容易犯的
模板化套路，变成**写在纪律里、可被 61 条确定性规则机械检测**的东西。

三件事：

1. **纪律**（`impeccable/SKILL.md` + `impeccable/reference/craft-floor.md`）——
   工艺底线（对比度/间距/字阶/动效/状态/浏览器原生表面）与「拒绝清单」
   （卡片套卡片、章节 eyebrow、渐变文字、侧条纹边框、emoji 当图标……）。
2. **命令路由**——24 条命令（`shape`/`critique`/`audit`/`polish`/`distill`/
   `harden`/`animate`/`typeset`/`layout`/`bolder`/`quieter`/`clarify`…），
   各自有 playbook，按需从上游取。
3. **确定性检测器**——`npx -y impeccable detect <path>`：零 LLM、零 API key，
   退出码可进 CI。它是**证据**，不是审美裁判：干净 ≠ 好看。

## Seelex GUI 前端宪法（动效 / 加载态 / 流式 / 层叠 / 间距）

下面是**本项目已生效的前端宪法正文**。做 Seelex GUI 的改动时直接按这里的条款写，
不需要再去翻文档；与任何模块文档或单次提示词冲突时，以本节为准（可访问性 > 本节）。

### 1. 语义：一个 purpose，一个 trigger

每一处动效必须且只能属于一类：

| 类 | 含义 | 典型场景 |
|---|---|---|
| `Feedback` | 用户动作已被接收 / 系统仍在持续产出 | 按压、提交确认、工具运行、流式输出、成功/失败 |
| `Continuity` | 状态变化时维持空间、层级或对象身份 | 页签切换、弹层开合、列表增量、面板收起 |
| `Delight` | 品牌表达 | **默认禁用**；新增须有产品理由并单独评审 |

每处动效声明**唯一主触发源**：`load` / `enters viewport` / `hover` / `focus` /
`click` / `scroll` / `state change` / `route change`。"页面在那儿所以循环呼吸"不是
触发源：运行中扫光的主触发源是父对象的 `state change`——进入 running 开始，离开 running
立刻停。

状态先于装饰：执行中优先显示**可读的任务状态与局部活动**，不用全屏旋转器代替状态说明；
反馈发生在操作对象附近；同一视口只保留一个主要活动信号。

### 2. 硬禁止（写进生产代码直接算缺陷）

- 全屏持续旋转的通用 spinner 代替任务状态；
- 同一视口同时出现多个 shimmer / 呼吸点 / 扫光；
- 用 `width`、`height`、`top`、`left`、`margin`、`padding` 做过渡动画；
- 3D 旋转、纸张卷曲、粒子、震动、音效表达普通状态变化；
- 每个 token 触发一次 DOM 重建或一次 CSS 入场动画；
- 无运行状态仍持续播放的循环动画；
- 以 reduced-motion 为由隐藏内容、跳过状态或禁用操作。

### 3. 加载态：按等待时长选形态

| 预计等待 | 允许 | 不允许 |
|---|---|---|
| `< 100ms` | 什么都不显示 | 闪现 spinner / 骨架 / toast |
| `100ms–1s` | 原位状态文字、局部 activity、轻微 opacity | 全屏遮罩、假骨架 |
| `1s–10s` | 结构已知→零 CLS 骨架（3–5 项）；结构未知→状态文字或不确定进度 | 用灰块伪造未确认布局 |
| `> 10s` | 确定性进度、阶段说明、耗时、取消或后台入口 | 无数值无出口的无限转圈 |

状态机统一：`idle → pending`（100ms 内不显示）`→ active → settled | error`。
短于 100ms 的操作只产生终态，不播放"出现又消失"的 loader。
文案先说明在做什么再给视觉活动：`正在连接` / `正在恢复会话` / `正在读取 <filename>` /
`正在运行 <tool>` / `<阶段> · <已用时间>`——**不许只写"加载中"**。
骨架只在结构已由真实 DTO 或固定页面结构确认时用：3–5 项、与真实内容共用容器与尺寸、
切换瞬间 CLS 预算 0、不用通用灰块冒充未知布局。

### 4. 流式 cadence（这是调度，不是 CSS）

| 参数 | 基线 | 规则 |
|---|---:|---|
| `STREAM_TICK_MS` | 50ms | 持续流期间最多每 50ms 合并提交一次 DOM 更新 |
| `STREAM_ENTER_HYSTERESIS_MS` | 100ms | 连续两个 tick 或显式 running 才切"接收中" |
| `STREAM_EXIT_HYSTERESIS_MS` | 150ms | 连续 150ms 无新 chunk 才退出；显式 terminal 立即收尾 |
| `STREAM_MAX_COALESCE_MS` | 50ms | 尾包不得因合并超过 50ms 才可见 |

- 来源 chunk 先进缓冲，再按 tick 合并渲染；第一个 chunk 下一帧可见，不等完整周期。
- terminal 事件**先 flush 尾包再**切 done/failed/idle，绝不丢字。
- 正文本身不做逐 token 淡入/缩放/位移；"接收中"只用局部状态文字或工具卡 shimmer 表达。
- 用户接管滚动后不抢回尾部；只有明确回到尾部才恢复跟随。
- cadence 不得改变最终文本、消息 key、event revision 或持久化事实。

### 5. token：时长 / 缓动 / 弹簧 / 位移

时长：`micro 100ms`（按压确认）/ `fast 150ms`（hover、focus、tooltip、退出）/
`normal 250ms`（展开、弹层进入、视图进入）/ `slow 400ms`（大面板）/ `slower 600ms`
（一次性页面揭示，默认不用）。组件不得写任意毫秒值；JS 里只有宪法命名的 cadence 常量
可以存在，并由测试锁定。

缓动：进入 `ease-out`、退出 `ease-in`、场景内移动 `ease-in-out`、循环 `linear`。
退出时长 ≈ 进入的 75%（如进 250ms / 退 150ms）。

弹簧只在一处定义、组件按语义名引用：`press`（ζ=1.00 临界）、`state`（ζ=1.00 临界）、
`enter`（ζ≈0.83 轻欠阻尼，只允许克制过冲）、`exit`（ζ=1.20 过阻尼，不越过终值）、
`settle`（ζ≈0.73 轻微回弹后收敛）。`ζ<1` 欠阻尼、`ζ=1` 临界、`ζ>1` 过阻尼；组件不得
另写 `cubic-bezier()`、第二套刚度/阻尼/质量数值。弹簧只动画 `opacity` / `transform`。

位移：按压最多 1px 下沉（图标键 scale ≥ 0.94）；普通入场 ≤ 6px、视图入场 ≤ 8px；
交错 40ms、3–5 项、整段 ≤ 500ms；同一动作只允许一个承接件（阴影/描边/背景不同时强调）；
外壳、顶栏、左右栏、composer 的 bounding rect 永不变。

### 6. 作用域：动效只属于实际变化的最小区域

| 变化 | 范围 | 初始化揭示 | 增量更新 |
|---|---|---|---|
| 首次装载 | 首个可见内容容器 | 允许一次容器级淡入，不逐行 stagger | — |
| 切会话 | 对话内容与尾部滚动 | 允许一次场景切换 | 左栏只改选中态；右栏不变就静止 |
| 列表首次得到数据 | 该列表容器 | 一次容器级揭示；批量历史不逐行 | 只给首次插入的新 key 行进 |
| 列表刷新 | 被替换的行/值 | 不重播容器入场 | 同 key 内容替换保留身份，不重播 |
| running → done/error | 对应状态文字/图标/局部底色 | — | 不推动父面板 |
| 回合结束 | 最后一条 assistant 正文 | — | 只对它做一次轻微 settle，不刷会话/页签/侧栏 |
| 右栏刷新 | 右栏实际更新的内容 | 不重播右栏入场 | 对话区完全静止 |

同一个可见性状态被重复声明时必须收敛为 `settle`，不重播入场；dock 与左栏页签共用一处
`viewVisibilityIntent()`，返回 `settle` 时只更新内容。

### 7. 可访问性不是降级模式

加载容器暴露 `aria-busy="true"` 或等价语义；状态变化用 `role="status"` +
克制的 `aria-live="polite"`；加载期间焦点保持可见、结束不抢用户正在编辑的焦点；
`prefers-reduced-motion: reduce` **直接提交终态**，状态文字、进度数值、焦点、取消/
展开入口一个都不能少。

### 8. 层叠阶梯：z-index 只认一张表

不许写裸数字，先挑层：`behind(-1)` 离屏挂载台 / `base(0)` 静态内容之上 /
`local-1..4` 同容器兄弟叠放 / `sticky(10)` 表头列头 / `nav(20)` 顶栏页签 /
`panel-seam(24)` 可拖拽接缝（必须高于顶栏）/ `inflow(40)` 就地浮层（权限菜单、输入建议、
队列面板）/ `hint(60)` 悬停提示 / `menu(90)` 挂 body 的下拉菜单 / `modal(100)`、
`nested(120)`、`deep(130)` / `tooltip(140)` 光标提示（**任何模态之上**）/
`toast(150)` 一次性反馈（应用内最高）/ `window(160)` 缩放把手。
组件 CSS 写在 JS 模板里的用 `var(--layer-x, <字面回退>)`，回退值只服务脱离
`styles.css` 的静态预览页。三条曾被判反的关系：提示 > 模态、toast 最高、
悬停提示 > 就地浮层。

### 9. 空间与圆角

间距是布局责任，不是形状责任：优先由父容器的 `gap` / `padding` / grid-flex 承担，
不用 `margin-top/right/bottom/left` 把元素"推到看起来对的位置"。
**禁止"单侧厚外边距 + 圆角"同时出现**：圆角容器任一侧外边距超过 8px 时，其对侧不得为 0；
需要垂直节奏用对称的 `margin-block`。单侧 `border-left/right` 状态轨不得与圆角拼成
"括号形"——要么通栏方角，要么把状态信号放进容器内部。这条同样约束响应式覆盖与内联 CSS。

### 10. 声明与交付前自检

每处动效就近声明（CSS 注释）：`purpose= / trigger= / cast= / static= / choreography= /
reduced-motion=`；确需豁免写 `constitution-exempt: <动作 ID> reason= owner= expiry=`，
不可豁免条款没有豁免入口。时长、缓动、stagger 只在 token 区定义一次；reduced-motion 判据、
流式 cadence 常量各只有一处。

交付前逐条过：purpose/trigger 齐 → 只动画白名单属性 → 时长取 token → reduced-motion
路径核过 → 加载形态与等待时长匹配 → 骨架零 CLS → terminal 先 flush 尾包 →
工具运行态有可读状态文字 → 层选用 token → 圆角容器没有单侧厚 margin → 焦点与操作可达。

## 使用口径

- 入口：`$impeccable`（`$` = Skill 前缀）。首次使用先把当前 Plugin 切到本 plugin
  （`#` = 切 Plugin 的前缀 + plugin 名；`#` 与 `$` 一字符一含义，别混）。
- **动效 / 加载态 / 流式 cadence / 层叠 / 间距一律照上文第 1–10 节写**，那些条款已经
  在提示词里，不需要再去翻项目文档；工艺底线（对比度、间距、字阶、浏览器原生表面、
  「拒绝清单」：卡片套卡片、章节 eyebrow、渐变文字、侧条纹边框、emoji 当图标……）在
  `impeccable/reference/craft-floor.md`，首次做 UI 前扫一遍，按其 Verify 清单在
  **一轮批量检查**里核完，不做无限自 QA。
- 改动 UI 后按项目纪律取证：`npx -y impeccable detect --json <改动路径>`
  + 真实渲染截图（`computer_screenshot`）+ 关键路径点一遍。
- 不接后端与非 UI 任务；`live` 模式只对本地 checkout，不碰线上站点。

## 生态位

`plugins/default` 是「全工具入口」，`plugins/impeccable` 是**设计这一垂直面的
专业 plugin**：工具面不裁剪（视觉工作要用到 bash 跑检测器、computer use 取渲染
证据、plan/goal 做长任务），差别在**注入的纪律与 skill**。

出处与许可：上游 `pbakaus/impeccable`（Apache-2.0），详见 `README.md`。
