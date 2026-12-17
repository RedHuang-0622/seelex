# GUI / Agent Workbench 设计变更记录

本文件记录会改变模块边界、跨模块契约、兼容性、持久化或运行流程的重要设计。纯文字修正不记录。

## 2026-12-17

### Fixed

- **查看子代理时的侧栏闪烁 / 子代理行回流（U5）**：`renderSessions` 的「当前会话补行」
  此前会把刚被 `sessionListRows` 按 E11/B8-1 剔掉的下级会话又补回侧栏，且补行行名
  取自实时对话（会话窗口翻页时翻转），导致子代理每来一次事件整块 `#session-list` 重写、
  ⋯ 浮层菜单反复重建。现在补行以 `isChildSessionRow`（过滤前目录行）为前置条件并排除
  下级会话，行名留空改由标题记忆兜住（`session-list-child-view.test.mjs`）。
- **打开子代理后的溯源与状态稳定（U6）**：`page-subagent.js` 识别视图会话为已知子会话后
  保留主会话拓扑（不再清空成 0 个）并在拓扑页与 `chat:<subID>` 详情子页提供「回到主会话」
  入口，复用既有 `SUBAGENT_OPEN_SESSION_EVENT`。详情子页的耗时从会话面渲染签名里拆出，
  由 `data-subagent-elapsed` 状态行落点直接更新，轮询不再整块重建会话 DOM（`page-subagent.test.mjs`）。

### Changed

- **子代理并发上限默认放开（U6c）**：`limits.child_spawn_max_per_parent` 出厂值由 8 改为
  0（不设上限），`hubsrv.Options.ChildSpawnMaxPerParent <= 0` 一律视为不设上限；显式正
  整数仍可收紧，负数在 `LoadLimits` 仍显式报错（`kernel/limit/limits.go`、
  `application/hub/server/lineage_sources.go`；用例 `TestChildSpawnQuotaDefaultIsOpen`、
  `TestChildSpawnMaxPerParentConfigAndDefaults`）。

## 2026-12-10

### Added

- **会话状态点 + 会话状态全局表（`dist/session-status.js`）**：左侧会话行行首改为
  一个 7px 语义色点，回答"这一行现在什么状态"——蓝=在跑（`running`/`queued`/`restoring`）、
  黄=等你决策（`awaiting_approval` 或 `approval_count > 0`）、绿=已完成未读、红=模型原因
  失败、灰=空闲。颜色只取既有 `--status-*` token（深浅两轴自动跟随），圆点静止不循环
  （宪法 `A08`：状态切换只换语义色，§1.5 禁止呼吸点代替状态）。
  结构上按用户要求给出三层且各只有一份实现：① **全局表**（会话 → 状态行，整个前端一份）；
  ② **L1 内存读写**（写先进内存、同 tick 可读，渲染期不必等落表）；③ **串行落表**
  （单写者 FIFO 一次一格 `drain`，落表期间的新写入进下一轮，不丢不交错）。
  判据只有一个 `deriveSessionTone`，渲染层不再写第二份 status → 颜色映射；
  文字徽标（`.session-status`）随之收窄到状态点表达不了的 `draft`/`archived`，
  避免"同一状态既有色点又有徽标"。事实源仍是后端权威 `SessionInfo.status`/`approval_count`
  （未读与模型原因失败两端事实待后端补，见 `docs/2026-12-10-session-status-indicator/plan.md` §4 M2）。
  门禁：`dist/session-status.test.mjs`（派生优先级、L1 读穿、落表顺序、词表互斥、
  `app.js`/`styles.css` 结构断言）；`session-pin-ui.test.mjs` 的一条前导图标断言随之翻新
  （置顶行 = 星标 + 状态点，非置顶行只留状态点）。
- **未读 + 模型原因失败的**后端事实链路（M2，前端状态点的绿/红由此点亮）**：
  ① 契约：`contract/protocol.SessionInfo` 增 `unread` / `failure_kind`（均 `omitempty`，
  未装配时 wire 逐字不变）；② 持久账本：新 store 域 `store/sessionstatus`（全局
  `session-status.jsonl`，一行一变更 + 墓碑删除，范式同 `store/schedule`；内存 L1 读写 +
  `Flush` 单写者串行落表）；③ 唯一写入点 `publishChatStateFor`：只在 `running → idle` 的
  **真终态转换**且该会话不是视图会话时标未读，同一转换上带分类才点红，`running = true`
  （用户重试/又发一条）**立刻**清红点；打开会话只清绿点、删除会话清整格；
  ④ 分类判据不新建词表：组合根 `boot/sessiondapp` 把 `account.ClassifyFailure`
  （额度/凭据）与 `contract.ClassifyProviderFailure`（上游/超时/上下文/记录）合并注入——
  应用层不 import backend。`context_exhausted` 计入（用户裁决：压缩也没兜住的极端兜底）。
  门禁：`go test ./store/sessionstatus/ ./application/assembly/ ./boot/sessiondapp/`
  （账本转换语义 / 目录行投影 / 合并判据 / "写入点唯一"结构断言）。

## 2026-11-07

### Added

- **上下文用量读面（runtime.context_usage）+「上下文用量」面板**：会话上下文的
  分段占用随快照到达（会话粒度回合级投影，owner = `kernel/context`，viewstate
  收集，与 `context_cache` 同一条投影线）——横向堆叠柱渲染在右栏状态子页，
  零 RPC、零轮询。分段顺序是契约（system → compacted → tool_schema → history
  → current_input → board），预算各线（窗口/预算/触发线/目标线/幻觉缓冲）取自
  装配同一份 ContextBudget；board 段未注入时斜纹粗估、不计占用与触发线判定；
  缓存命中读数本期不展示（只留预留位）。用户裁决：传输走快照投影（单写者读
  模型，不走存储读写）、口径会话粒度、缓存命中暂缓、board 直接粗估——见
  `docs/2026-11-07-context-usage-panel/plan.md` §11。前端归属表
  `snapshot-shape.js` 同步登记 `context_usage`，并顺带补齐早已存在但漏登的
  `context_cache`/`boards`/`reasoning_effort`/`loop_limit`（漂移修复）。
- **M2 计量精度（同日追加）**：工具信封从「64 token/工具常数」换为「信封预留 +
  wire schema 实测估算」——`summarizeTools` 在冻结目录折叠处一次序列化
  Parameters 计成 `Tool.SchemaTokens`（随目录缓存），经 `model.Tool.SchemaTokens`
  （`json:"-"`，不进前端 wire）透传给 `CountFixed`；生产者未填时逐字回退旧常数
  口径。board 粗估加行级信封（+4/行）。依赖边
  `assemble → seelectx/tokens` 显式登记进冻结依赖预算。

## 2026-10-30

### Changed

- **层叠阶梯：43 处 z-index 收敛成一张表，顺手修掉三处判反的叠放**：跨组件的「谁压谁」
  此前是随手写的数字（`0/1/2/3/4/6/8/10/20/30/40/90/96/100/120/130/140`），其中三处
  真的压错了层——光标提示（`.ui-tooltip` 90）埋在模态（`.modal` 100）下面，模态里的
  `title` 永远看不见；toast（30）被权限菜单（40）与下拉菜单（96）压住，一次性反馈在最
  该看见的时刻消失；会话轮盘的悬停摘要卡（`.conversation-wheel` 6）输给就地浮层（8）。
  现在 `styles.css` 的 `:root` 给出 18 个语义层 `--layer-*`（`behind / base / local-1..4 /
  sticky 10 / nav 20 / panel-seam 24 / inflow 40 / hint 60 / menu 90 / modal 100 /
  modal-nested 120 / modal-deep 130 / tooltip 140 / toast 150 / window 160`），
  `styles.css` 43 条声明与 `TEAM_BOARD_CSS` 8 条声明全部改成 `var(--layer-*)`
  （组件 CSS 带字面回退，供脱离 `styles.css` 的静态预览页）。新增
  `dist/layer-scale.test.mjs`（8 条）：表本身（名字 / 数值 / 严格递增）、引用面
  （`styles.css` 与 `dist/*.js` 里不许再出现裸数字、引用的 token 必须已声明）、以及关键
  叠放关系（提示 > 模态、toast 最高、悬停提示 > 就地浮层、可拖拽接缝 > 顶栏 > 粘性表头）。
  口径写进 `docs/gui/FRONTEND-CONSTITUTION.md` §7.4。
- **甘特任务条更鲜明：底色 12% → 30%、填充 45% → 64%（深色 56%）、描边 82% → 90%，
  条上文字改用 `--text-bright`**：上一版把条体底色压到 12% 混色，验收读数里写着
  "条体 vs 纸面只有 1.02–1.09:1"——形状几乎看不见，只剩一条 1px 描边在撑，读到的就是
  "条不鲜明"。这次三档一起上调，文字改走 `--text-bright`（浅色近黑 / 深色纯白）换回
  对比度余量；深色基座单独把填充收到 56%（64% 时 `running` 只剩 3.9:1），这是唯一一处
  按深浅分档的派生比例，仍不写第二套色值。实测（`team-board-view.test.mjs` 读 token 现算，
  两轴 × 五态）：文字对填充 ≥4.75:1、文字对底色 ≥8.19:1、描边对纸面 ≥3.01:1、
  条体底色对纸面 1.24–2.01:1（上一版 1.02–1.40）、填充对纸面 1.71–3.47:1、
  底色↔填充台阶 1.38–1.72:1。判据从"注释里的承诺"改成用例里的现算，换色 / 换肤重跑即可。
  证据：`docs/2026-10-30-ui-revamp/evidence/bar-vividness-{before,after-light,after-dark}.png`（headless Chrome 无窗口渲染 `team-board-preview.html`，560px 宽，浅/深两轴）。量到的像素与算式逐值一致：`done` 填充 light `45% → 64%` 的实渲色从 `#9ad2b9` 变成 `#70c09b`（对纸面 1.64:1 → 2.07:1）；`running` 条体底色 light 从 `#f6ede0` 变成 `#e8d2b3`（对纸面 1.11:1 → 1.41:1）；深色基座 `done` 填充实渲为 `#3b7e5e`（56% 档，对纸面 3.40:1）。

- **团队看板视觉重塑（甘特条不透明化 + 身份头像 + 紧凑成员行 + 动态时间线）**：
  1. **任务条整改（核心验收项）**：删除 `.team-gantt-bar-fill`（`inset:0` + `opacity:.1`，
     恒满宽、不承载进度也不承载状态，只把条再洗淡一层）。任务条改为**底层不透明条
     + 上层 `--progress` 覆盖**，`opacity` 显式为 `1`；形状由 1px 状态描边
     （`--bar-edge` = 状态色 82% + 文字色 18% 压暗，实测 light 4.2:1 / dark 8.5:1）
     + 3px 身份左沿 + 层叠填充共同承载。文字从 9.5px 提到 `--text-xs`（11px），
     实测对比度 light 9.3–13.6:1 / dark 4.8–10.0:1。
  2. **进度只吃真实数据**：新增 `itemProgress(item)`——工作项 DTO 无 progress 字段，
     因此只有 done=100% / pending=0% 填进度层与百分数；running / review / failed
     返回 `kind="none"`，**不填假进度**（真实分数仍在里程碑 `done/total` 与成员
     `done/owned` 上照实显示）。
  3. **身份色族进 token**：`styles.css` 新增 `--role-0..5`（浅/深两处映射），
     看板自己的 22 个自造 hex（12 个 teammate + 10 个里程碑，浅深各一套）整条删除；
     色槽由 `identicon` 的 SHA-256 决定（`roleSlotOf` 不再按"登记序"分配），
     头像与任务条左沿因此跨刷新、跨增减成员都稳定。
  4. **新增 `dist/identicon.js`**：同步 SHA-256 + 5×5 中心对称网格 + 5 种几何 + 有界缓存，
     内联 SVG，颜色走 `--role-N`（深浅由 token 映射）。成员行头像由通用 `person` 图标
     换成身份图（实测 5 位成员 5 张不同图案；改造前全站唯一 1 张 person 图标）。
  5. **团队面板与动态**：成员从"一位一张卡"（行高 69–73px）改为紧凑行（40–41px），
     Agent / Human 同一套行、类型只由 `role === "user"` 判定；动态从"每行一枚彩色 chip"
     改为时间线（图标表事件类型、谁/动作/对象一行、时间/详情一行），工作项与里程碑
     对象可点进既有详情页。`AUDIT_LIMIT` 4 → 6。
  6. **顺手修掉的判据缺陷**：`stateIcon("review")` 用的 `materialIcon("fact_check")`
     **未注册**（`MATERIAL_ICONS` 只有 49 个键，未知名回退 `account_tree`），
     "待验收"一直在显示组织树图标；改用已注册的 `check`，`failed` 同时从
     `pending_actions` 改为语义正确的 `error`。
  - 边界：**零后端改动**（`contract/` / `store/` / `backend/` 未触碰），
    `app.js` 只做搬运，`runtime.teamwork_board` 契约与事件词表逐字不变。

### Added

- **目标面板内的续跑操作条（⏸ 暂停 / ⟳ 继续）**：照契约
  `contract/goal_continuation.go` 落地。渲染件是 `goal-board-view.js` 的
  `renderGoalContinuation(frame)`，挂在看板块里、**看板卡片这个 `<button>` 之后**
  （HTML 不允许 button 嵌 button：嵌进去按 ⏸ 会先冒泡到 `data-goal-board-open`
  变成点开详情）。可点性只读投影 `frame.continuation` 的
  `can_pause` / `can_continue`，前端不做任何状态推断；`continuation` 缺失
  （能力未装配）时整条不渲染，而不是画两个永远禁用的按钮。
  接线在 `app.js` 的 `#goal-view` 点击委托里：`data-goal-pause` /
  `data-goal-continue` 分支先 `preventDefault` + `stopPropagation` 再
  `invoke("GoalPause")` / `invoke("GoalContinue")`（pull 通道：只写位，不打断
  回合、不立即起一轮），写完重拉快照让按钮回到后端说的状态，失败走 `showToast`。
  接线断言见 `gui/goal_board_wiring_test.go`（Go）与
  `gui/frontend/dist/goal-continuation-wiring.test.mjs`（node），判据/位置的渲染
  用例在 `goal-board-view.test.mjs`。

## 2026-10-29

### Changed

- **沙箱渲染块接入内置组件与主题 token**：`seelex-html` 块内的颜色不再写死（旧的
  `#e9e4d8` / `#3c4a56` 已清除），改用一组 `--sx-*` 变量：base 那套（surface / border /
  text / accent / code / 字体 / 圆角 / 时长）跟随**皮肤 × 明暗**两条轴，而警告 / 危险 /
  成功 / 信息四族语义色只随明暗、不随皮肤——它们在宿主里本来就是 skin-independent 的
  `--status-*`，换个皮肤不能把"警告"染成品牌色。真值由新增的 `embed-theme.js` 在帧
  load 后与每次换肤时用 `postMessage` 推入（帧是 opaque origin，读不到宿主 CSS 变量），
  因此换肤**不重建 srcdoc、不重载帧、块内交互状态不丢**；载荷只允许写 `--sx-*`，块内
  接收端二次校验名字与值，这条通道不承载任何能力。
- **块内新增内置组件层**：`<article>`（卡片）/ `<button>` / `<table>` / `<progress>` /
  `<details>` / `<code>` / `<mark>` 按应用口径出形，另有 `.sx-card` / `.sx-btn` /
  `.sx-chip`（含 `.is-warn` 等语义变体）/ `.sx-row` / `.sx-stack` / `.sx-meter` 别名。
  组件规则一律装在 `:where()` 里（特异性 0），作者自己的样式永远优先；提示词资产
  （`kernel/prompt/assets`）同步写入用法，并用 harness 用例锁住。
- **沙箱换帧改为"加载态可见 + 交叉淡入淡出"**：删掉 `doubleBuffer` 开关（不留第二套
  兼容路径）。新帧离屏加载期间，加载层按宪法 §2.2 走 `idle → pending → active`：前
  100ms 不显示任何指示器，之后露出状态文字（"正在渲染图形" / 流式期间"等待内容稳定"）
  与一条只动 `transform` 的不确定活动条，容器同时暴露 `aria-busy`；落帧时旧帧以
  `--duration-fast` / `ease-in` 淡出、新帧以 `--duration-normal` / `ease-out` 淡入，
  全程在固定高度落位台内，零 CLS。reduced-motion 下直接到终态并保留状态文字与活动条。
- **右侧用户输入索引改为波浪刻度轨**：一条刻度仍对应一条用户输入，但视觉从独立短条
  改为贴内容基线的细刻线。指针进入后，刻度按与指针的距离通过 `transform: scaleX()`
  形成连续波浪，离开时回缩；刻线与基线取当前主题的 `--text`，因此深色背景用亮线、
  浅色背景用深线，轨道仍可用点击、拖拽和键盘完成定位。
- **刻度摘要增加该轮最终 LLM 开头**：摘要卡第一层以 `--text` 显示用户问题，第二层以
  `--muted` 显示下一条用户输入之前最后一条非空 assistant 回复。无回复时明确写
  「这一轮还没有 LLM 回复」。后端 `SessionInputIndexRow` 新增
  `reply_summary` / `reply_chars`，旧索引缺字段时前端自然回退。
- **波浪与摘要动效守住宪法边界**：指针跟随只写 `transform` 与既有颜色/透明度；
  `prefers-reduced-motion` 下刻度保持静止且摘要直接落终态，不隐藏任何选择入口。

## 2026-10-28

### Added

- **Seelex 项目级前端宪法生效**：新增
  [`FRONTEND-CONSTITUTION.md`](FRONTEND-CONSTITUTION.md)，把用户可见动作映射到
  `Feedback` / `Continuity` / `Delight` 三类 Purpose，并冻结统一时长、缓动、加载阈值、
  shimmer、reduced-motion 和可访问性规则。
- **流式输出的 cadence 成为表现层契约**：持续流按 50ms tick 合并刷新，进入流态使用
  100ms 滞回，退出使用 150ms 滞回；terminal 事件必须先 flush 尾包再稳定。该规则约束
  内容出现节奏，不把每个 token 的视觉入场当作流畅度。

### Changed

- **动效 token 与交互节奏落地**：`styles.css` 以
  `--duration-micro/fast/normal/slow/slower` 和 `--ease-out/in/in-out/linear`
  供源，旧 `--dur-*` 只保留 alias；按压 100ms、hover/focus/tooltip 150ms、
  进入 250ms、退出 150ms。通用 spinner、Plan `top` 扫动、弹窗 `rotateX` /
  `perspective`、分隔条 `left/width` transition 已删除。
- **交互动效改为弹簧物理**：新增 `spring-motion.js`，以
  `stiffness/damping/mass` 与阻尼比 `ζ` 供源。按压、状态切换采用临界阻尼，
  进入采用 `ζ≈0.83` 的轻欠阻尼，退出采用 `ζ=1.2` 的过阻尼，列表落位采用
  `ζ≈0.73` 的轻微回弹；CSS `linear()` 由阶跃响应采样生成并钉死终值。弹层、
  抽屉、视图和新增行的“直接关键帧闪现”已删除，reduced-motion 直接落终态。
- **对话与工具活动语义收敛**：对话尾部改为可读“正在生成回复/等待模型响应”
  状态加局部活动线；工具 running 在整条摘要行上播放唯一 1.8s
  `transform` 流光，success/error/cancelled 后立即停止，reduced-motion
  保留静态状态文字。运行容器补齐 `aria-busy`。
- **流式 cadence 与滚动接管**：新增 `stream-cadence.js`，delta 最多每 50ms
  合并刷新，首包下一帧可见，进入滞回 100ms、退出滞回 150ms；显式 terminal
  先 flush 尾包再稳定。稳定消息的流式更新只 patch `.message-body`，用户离开
  尾部后不再抢回滚动位置。
- **轨迹改为 Network 主从检查器**：左侧为可选条目表，右侧固定详情头并展示
  可滚动入参/出参 JSON（可解析时格式化）、THINK 与结果分页读回；移除
  `details` 行内展开。`FRONTEND-CONSTITUTION.md` 同时新增“圆角容器不得与
  单侧厚外边距叠加”的通用空间规则。
- **轨迹轴压缩为 Network 式细水位图**：六条类型轨各 9px、可见条 6px，记录表
  获得主要纵向空间；轴块颜色改为高对比中性色，只有真实错误保留失败色。轴上
  支持横向拖拽框选记录范围，轴头给出区间并可一键清除；轴、记录表、详情之间
  的分隔条可拖拽或用方向键调整并记住尺寸。
- **轨迹轴块改为横向短条**：轨高保持 9px，可见条收至 4px；每个记录块显式保留
  至少 4px 宽并去掉右缘描边；实机复核后记录轨改为按本页槽数的 CSS Grid，
  每块用 `--slot` 占满整列，不再用百分比宽度叠加计算，避免 WebView 把横条
  压回刻度点。
- **会话切换补充局部加载态**：点击会话后立即把消息区替换为 4 行消息骨架，
  标题区分“正在切换会话”与“正在恢复会话”；骨架用 transform sheen，切换完成
  即撤掉，不刷新侧栏、不显示通用 spinner，reduced-motion 下保持静态占位。
  首帧不参与通用入场动画，且切换结束清位后会按最终快照再完整重绘一次正文，
  避免骨架停留在 `opacity:0` 或恢复完成后仍为空。可见区域只显示骨架与
  Shimmer，不显示左上角说明文字。
- **会话渲染探针**：记录目标会话、当前快照会话、快照消息数、DOM 行数、可见
  行、透明行、最大行高与最大行间空档，并判定后端未返回、前端丢弃、布局隐藏、
  透明行、异常空档、超高行、加载中或正常。探针写入
  `window.__SEELEX_CONVERSATION_PROBE__`、`#conversation[data-conversation-probe]`
  和开发版顶栏徽标，方便在 F12 中区分前后端。
- **恢复会话的透明行根因修复**：实机探针发现同一恢复窗口有 `201` 条快照消息、
  `102` 行 DOM，但其中 `30` 行保持透明；这些行仍占高度，造成正文之间出现大段
  空白。根因是入场动画使用 `fill:both`，WebView 丢帧时 `finished` 不触发，原兜底
  只摘 class 未 cancel 动画，首帧 `opacity:0` 永久驻留。现在兜底超时同时 cancel，
  并且批量恢复（新行大于 2）不播放逐行入场；修复后同一会话为 `隐 0`、正文连续。
- **加载反馈改为尾部文字 Shimmer**：关闭 Pico 对 `aria-busy=true` 自动注入的
  三处旋转圏（会话容器、运行中工具行、runtime activity），保留无障碍语义；尾部
  按状态显示 `Thinking… / Loading… / Loading tool…`，工具调用只让工具名字段播放
  1.8s 文字 Shimmer。文字节点保持正常不透明色，流光由独立伪元素绘制两端透明的
  字形蒙版，只提亮经过的笔画，不出现矩形白带，也不再替换底层文字材质。
  shimmer 作用域收紧到 running 工具自己的摘要行，父工具域运行不会让展开区里的
  completed/error/cancelled 子工具继承动画。
  对话容器与正文显式恢复 `white-space: normal`、
  `overflow-wrap:anywhere` 与容器宽高约束，修复 busy 状态继承 `nowrap` 导致的
  横向裁切和自动换行失效。
- **目标状态信号收进条目内部**：目标看板、目标活动栈、目标详情帧与历史目标行
  全部移除左侧粗色轨，圆角容器只保留完整四边描边或文字层级；目标治理块不再铺
  整行状态底，`ACTIVE` 改为行内中性状态胶囊。相关回归同时门禁目标族的
  `border-left` 状态轨与整块背景。
- **会话内工具调用改为三级工具域**：连续工具调用使用稳定 key，折叠时只渲染该域
  最新一条单行 `<details>`，角标显示调用次数；收束态只显示工具类型，命令、状态、
  耗时与体积均隐藏，展开域后列出该段全部工具条目；再展开单条工具才显示入参/出参。
  IN/OUT 共用一个圆角容器、上下两个独立滚动区，并提供复制、超长输出读回和
  “在轨迹中查看/定位”入口。新调用到达时摘要从下方滚入并阻尼落位。
- **正文代码块接入语法高亮**：`markdown.js` 的围栏与文件预览共用本地
  highlight.js 入口，按语言着色并在库缺席时安全回退为转义纯文本；对话代码块统一
  使用灰色 `--surface-2` 底与 `--r-md` 圆角，不再是一整块近黑背景和统一白字。
- **轨迹 IN/OUT/THINK 改为点击抽屉**：右侧 inspector 默认只显示三行折叠头，
  点击后内容以 opacity + translate 弹簧展开；容器几何即时更新，reduced-motion
  直接落终态。对话抽屉仍保持一次展开即见入参/出参，不新增二次点击。后续实机
  收口：工具的入参/出参默认展开以填满详情区，每个展开面板提供独立叉号收起；
  THINK 保持按需展开，手动关闭状态在同一记录的增量刷新中保留。
- **正文与 Think 降噪**：消息 `article` 的组件库外框、底色、内边距和阴影全部
  归零；对话区不再显示 Think 行，只有轨迹页保留可按需展开的完整 THINK。消息 ID /
  seq ID、EXEC/ADVISOR、轮次/时间以及 agent/model 路由角标都不再渲染；逻辑字段
  仍保留在 `data-*` 与轨迹/轮轴摘要中。
- **局部增量动效补齐**：工具域更新只让工具摘要滚入，Think 增量只更新 Think 行；
  LLM 回合从流式转稳定时只对最后一条 assistant 正文和 Think 做一次局部 `settle`，
  不刷新整个对话容器或侧栏。
- **刷新动效增加作用域判据**：新增 `viewVisibilityIntent()`，只有容器真正
  `hidden` ↔ 可见时才播放 enter/exit；同一可见性重复声明只 settle。切换会话
  不再让左栏列表重播初始化，右栏刷新不再带动对话区，切轨迹也不再给右栏重播
  入场；初始化、会话切换、增量插入、状态变化与数据刷新的边界已写入前端宪法
  §1.4。
- **会话置顶视觉收敛**：删除置顶/当前会话的左侧 2px 内阴影，圆角条目不再
  拼接单侧状态轨；置顶只使用单一前导星标、较强文字层级和可访问的“已置顶”
  名称。
- **空草稿与恢复空壳 Snapshot 保持 conversation 数组**：消息编辑注解可能把空
  切片重新收成 typed nil；前端 Snapshot 组合边界在全部富化完成后统一收敛为
  `[]`，避免 Wails 发送 `null` 时被误判为缺少字段。
- **权限与编辑请求契约对齐**：权限面板改用后端规范标签
  `ro/rw/rw_desktop/ctl/bash/ssh`；编辑分叉请求改用
  `target_event_seq/new_text/expected_revision/operation_id`，修复“已给权限仍询问”
  与“缺少 EventSeq”。
- **用户消息与工具条目布局收敛**：复制/编辑缩成跟随气泡的小按钮；工具行采用
  Codex 式紧凑摘要并允许自然换行，对话列禁止横向越界；点击工具行会同时选中
  轨迹右侧详情。
- **会话列表标题改为单行省略**：长会话名不再按正文折成多行，完整标题继续由
  共享提示气泡承担，列表恢复为可快速扫读的导航密度。
- **恢复会话不再复用上一会话的渲染行**：会话切换按边界清空 keyed DOM，整批历史
  不播放逐行入场动画，避免不可见窗口把新消息停在 `opacity: 0`；新 DOM 布局完成
  后再按实际 `scrollHeight` 贴尾。
- **折叠工具轴退出布局高度**：关闭的 `details` 内容显式 `display: none`，不再让
  不可见工具行参与 `scrollHeight` 计算并制造大块空白。

### Tests

- 新增 `motion-contract.test.mjs`、`stream-cadence.test.mjs`、
  `spring-motion.test.mjs`、`tool-running-motion.test.mjs`、
  `shape-spacing.test.mjs`；扩展
  `components.test.mjs`、`conversation-view.test.mjs`、
  `chat-view-input-lock.test.mjs`、`trajectory.test.mjs`。
- 迁移前/后的完整动画、transition、硬编码时长、布局动画与移除清单见
  [`2026-10-28-frontend-motion/audit.md`](../2026-10-28-frontend-motion/audit.md)。

## 2026-10-25

### Added

- **用户消息复制与编辑分叉**：用户行 hover/focus 提供复制、编辑；复制复用既有
  `copyText` 通道和原始文本 payload，编辑由后端 `event_seq/editable/reason` 授权。
- **`Bridge.EditUserMessageAndFork`**：一次 RPC 完成“上一完整段落边界 fork +
  切换到 child + 提交修改文本”，前端不再拼 `ForkSession` 与 `Submit`。
  `operation_id` 收口双击，`Snapshot.ConversationRevision` 做父事件流 CAS。
- **子会话血缘条**：只消费 `session.forked_from`，展示父会话并提供返回入口；
  不使用会话列表顺序或 git commit parents 推导 session 血缘。

### Compatibility

- Session Snapshot 新增可选 `conversation_revision`；Message 新增可选
  `event_seq/editable/edit_disabled_reason`；SessionState 新增可选 `forked_from`。
  旧快照缺字段时按“不可编辑/无血缘”处理。

## 2026-10-08

### Changed

- **composer 的运行参数只剩两条各自独立的拉条**。一次同时改三项（prompt 层 / plan 策略 /
  ReAct 预算）的 Effort 档位滑杆从界面下线：档位只经 `/effort` 命令切换
  （`Bridge.SwitchEffort` / `Service.SwitchEffort` 与两条读数入口一个都不删）。模块边界
  随之改名：`modules/effort-control.md` → `modules/composer-knobs.md`，
  `module_dotting.json` 的模块 id 与依赖边同步（`effort-control` → `composer-knobs`），
  ADR-GUI-011 由 ADR-GUI-023 取代。
- **运行参数重排：思考强度贴发送键，循环次数进运行状态弹窗（含「无限循环」勾选）**。
  输入框底部并排两条拉条的那一行（`.composer-knobs`）整块退场：
  `#reasoning-effort-control` 挪进 composer 动作行、发送键之左；`#loop-limit-control`
  挪进 `#runtime-modal` 的 `.runtime-knobs` 段，旁边是 `#loop-limit-infinite`。循环次数的
  **有限上限从 9999 收到 768**（= max 档默认 loops），"≈无上限"改由勾选表达——勾上复用
  既有哨兵 `limits.input_loop_limit`（9999），取消回到最后一份有限值。后端入口与运行守卫
  不变。由 ADR-GUI-024 记录。

### Fixed

- **两条独立拉条此前没有可见的滑轨**（后由本轮重排取代，`.composer-knobs` 行已退场）。
  `.composer-knobs .knob-slider` 只声明了 3 列，而拉条根元素有 5 个直接子元素
  （标签 / 起点 / 滑轨 / 终点 / 数值）：多出来的两个被自动排到第二行，滑轨落进 `auto` 列
  后宽度塌成 0 —— 界面上只剩两行小字，既看不到滑轨也没有可拖的命中区（用户报告的"有且
  只有一个 effort 滑杆 / 根本没有一条能拖的滑杆"）。当时的钉法是
  `bridge_test.go::TestEmbeddedComposerKnobGridMatchesChildren`（本轮重排后由
  `TestEmbeddedLoopLimitBounds` + 嵌入布局用例取代）。
- **滑轨没有底色**：`.syringe-barrel` 用了 `background: var(--ink)`，而 `--ink` 是旧设计
  原型（`docs/2026-08-16-frontend-aesthetic`）里的 token，早已不在 `styles.css` 的 token
  表里——轨道实际透明、只剩一条 1px 描边，读起来像一根淡虚线。改用 `--surface-3`，并加
  一枚可见滑块 `.syringe-handle`（纯指示物，`pointer-events: none`，不吃指针事件）。
- **毛玻璃"透不出桌面"：窗让了，画布没让**。窗那一侧是对的——实机 `GetWindowLongPtr`
  读到 `WS_EX_NOREDIRECTIONBITMAP` 已置位、`DwmGetWindowAttribute(38)=3`（acrylic），
  说明 `run_wails` 的建窗条件确实生效；盖住它的是**页面画布**：`styles.css` 的浅色基座
  写着 `:root { background: var(--bg) }`（`:root` 是伪类，特异性 0-1-0），组件库又把
  `--pico-background-color`（= `--bg`）铺在 `:where(:root)` 上——`<html>` 整块实色，
  位置正好在窗之上、壳之下，`backdrop-filter` 只糊到一片平地，观感塌回"半透明的纯色
  面板"。修法：材质皮肤的 `:root` 里加一条 `background-color: transparent`；**只能写在
  那里**（`html` / `body` 是类型选择器，0-0-1 压不过 0-1-0 的基座，另起选择器还会破坏
  "皮肤包里只有一个 `:root`"的契约）。契约与判据写进 `themes/README.md`，
  `theme.test.mjs` 加静态断言：材质皮肤必须让画布、其余皮肤不许动画布。

## 2026-10-07

### Added

- **定时任务带装配：权限档位 + 插件集合**。任务定义新增两格跨层字段
  `ScheduledTaskSpec.PermissionTier` / `Plugins`（面板上 `#sched-permission` 单选 +
  `#sched-plugins` 多选，选项分别来自快照的 `runtime.permission_tiers` 与
  `runtime.plugins`——前端不自造档位名与插件名）。触发时由
  `Service.AssembleScheduledRun` 落地：**档位**写进那次会话的档位槽 + 执行门 +
  审批自动放行并按会话级设置落盘（空 = **默认 full access**：后台跑没人能在审批
  弹窗上点"同意"），**插件**带进这一轮的执行 ctx（复用 teammate 的
  `seeltools.WithRolePlugins` → `PluginFace` 收口：工具面每轮现算，不切宿主全局
  激活插件、不在句柄上缓存）。未知插件名 / 未知档位在创建与编辑时就显式拒绝。
  `PromptExecutor` 的入参因此收成**一整份任务定义**（`func(ctx, ScheduledTaskSpec)`），
  不再随字段增加而加参数。

- **定时任务可以编辑了**：列表与表格每行加「编辑」（`data-sched-edit`，ID 是操作键），
  点开的是**同一个弹窗**并填好那条任务的值（标题/提交按钮/启用勾的文案切到编辑态）。
  新增跨层契约 `Bridge.UpdateScheduledTask(id, spec)` → `Service.UpdateScheduledTask` →
  `Runtime.UpdateScheduledTask` → `scheduler.Update`：**整体替换**定义（PUT 语义），ID
  不变、运行账目保留（`run_count` / 上次结果 / 上次落点），下次运行按新定义重算；校验
  与创建共用同一份 `normalizeSpec`（不存在"创建拦得住、编辑漏得过"）。持久化上编辑是
  同一 ID 的**追加定义行**（不是墓碑、不是新 ID），冷启动按后写的那行恢复。前端两条腿
  都是纯函数：`scheduledTaskFormFields`（任务快照 → 表单）与 `buildScheduledTaskSpec`
  （表单 → 载荷），node 用例钉住来回等价。

### Changed

- **定时任务的落点从「投给当前主会话」改成「默认新建会话」**，并支持**工作区装配**：
  触发时新建的会话可以绑到一个工作区（新建弹窗加了 `#sched-workspace` 下拉，选项来自
  快照的 `workspaces`，默认跟随当前会话绑定的工作区，空 = 不绑项目）。跨层契约改了两处：
  ① `ScheduledTaskSpec` 加 `WorkspaceID`（Wails 载荷字段 `workspaceId`，与既有
  `periodUnit` 一样走 encoding/json 的字段名匹配）；② `PromptExecutor` 从
  `(ctx, prompt, sessionID) (string, error)` 变成
  `(ctx, prompt, sessionID, workspaceID) (PromptOutcome, error)`——落点判据只有一条
  （`sessionID` 空 = 新建会话，非空 = 投递该会话），实现只有 `main.scheduledPromptExecutor`
  一份，`PromptOutcome.SessionID` 回填状态的 `last_session_id`，面板与冒烟据此指认落点。
  新建会话走 `application.StartScheduledSession`：在**后台**开回合，不切用户正在看的视图
  指针，也不改全局工程根（工具根由 `runChat` 起点的按会话绑定处理）。
  **持久化粒度同时定死：任务定义落一条全局 JSONL**（`<store>/scheduled-tasks.jsonl`，
  append-only，一行一条变更，取消写墓碑），不按项目分区、不按会话分片；触发产生的**会话
  记录**照旧按会话自己的存储与读写纪律落盘。冷启动 `Runtime.RestoreScheduledTasks()` 在
  装配完成后恢复排期（周期重算、错过的触发点不追补、过期的一次性任务不恢复、坏记录逐条
  跳过）。详见 `docs/devlog/2026-10-07-scheduled-task-new-session-workspace-and-global-store.md`。

## 2026-09-29

### Added

- **提交记录长成三层：点开某条提交看它改了哪些文件，再点开某个文件看它「在那个提交时」
  的内容。** 这条新增了两个跨层契约：`Bridge.WorkspaceGitCommitDetail(hash, limit)`
  （只读元数据：状态字母/路径/重命名原路径/±行数）与
  `Bridge.WorkspaceGitCommitFileContent(hash, relPath, limit)`（该提交时的字节，来源是
  git 对象库）。端口归属按"数据是什么"分：清单挂 `WorkspaceTreePort`（与 GitLog/
  GitChanges 同级），字节挂 `WorkspaceFilePort`（与 ReadFile 同级）——Application 侧
  `workspaceFilePort()` 一处解析工作区 root，两条读取通道不可能解析到不同的工作区。
  三处必须在后端收敛的事实：① 路径基准（清单剥掉仓库根前缀、内容补齐前缀，工作区根
  可能是仓库子目录）；② 参数形状（hash 必须 4~64 位十六进制，进程侧叠加
  `--end-of-options` 与路径前的 `--`）；③ 可见性边界（`sanitizeWorkspaceRelPath` 是
  工作区可见性边界的唯一实现，磁盘与对象库两条读取共用，敏感文件名与越界路径一律拒绝）。
  前端 `git-log-view.js` 从一屏列表变成三层视图（列表 → 提交详情 → 文件内容），共用容器与
  一条委托监听、下钻代次丢弃迟到结果；**历史版本刻意不进「文件详情」抽屉**（抽屉按路径
  认身份会与工作区同名文件串台，且它带编辑面，一次 Ctrl+S 就能把历史版本写回工作区），
  但渲染分派仍共用从 `renderLoaded` 抽出的 `file-preview.renderReadOnlyContent`。
  接线钉子：`gui/bridge_test.go::TestEmbeddedGitCommitDrilldownWiring`（必须经这两个
  Bridge 方法、必须复用共用渲染器、不得出现任何写回/编辑入口）。详见
  `docs/devlog/2026-09-29-commit-detail-and-file-content.md`。

## 2026-09-27

### Fixed

- **顶栏两个诊断徽标此前从不渲染：`elements` 注册表缺 `perf-badge-host` /
  `live-diag-host`，两处 `if (elements["..."])` 永远为假。** 数据一直在采
  （`window.__seelexPerf` 的样本环、`__seelexLiveDiag` 的缺口计数都在），但渲染进程
  自己看不见——"谁在吃内存 / 事件有没有缺口"的口径被一个注册表漏项静默掐掉。
  补注册表，并加 `element-registry.test.mjs` 把这类静默失效钉住：`elements["x"]` 用到的
  key 必须都注册、注册的 id 必须都在 `index.html` 里、两个徽标宿主必须真的被 append。
- **顶栏两个诊断徽标把运行状态挤没了**（`provider · model` 被截成 `openai · deep…`、用量
  标签整个消失）。病根是宽度算术：徽标各自 `max-width: 22vw` / `26vw`，而它们所在的
  `.runtime-summary` 上限只有 `32vw`——徽标一渲染就吃满甚至超过整行预算。改为：预算放到
  `min(64vw, 1040px)`；两个徽标封顶 `240px`（固定像素）并带 `flex: 0 6 auto` —— 空间不够
  时先缩徽标而不是缩运行信息；再按视口分级收起（≤1500px 收会话新鲜度、≤1180px 收性能
  徽标；≤780px 沿用"整行只留状态点"的原规则）。运行信息在任何宽度下都比诊断优先，
  `brand-and-topbar.test.mjs` 把这条顺序钉住。

### Added

- **顶栏品牌位从字母占位换成品牌图。** `brand-mark` 由 `<span>S</span>` 换成
  `<img src="./assets/seelex-logo.png">`（同一份图的 128px 小图，`<link rel="icon">` 也指
  它）；CSS 从"字母盒"（accent 实心块 + 居中排版）改为图片式（保留 26px 尺寸与圆角、
  `object-fit: contain`）。品牌源图 `gui/icons/seelex-logo.png` 四周有透明留白，前端小图与
  `.ico` 都先按 alpha 裁到图形本体再补 4% 边距——不裁的话 26px 处只是一个缩小的白块。
- **Windows 图标资源链（exe / 快捷方式 / 任务栏 / 窗口图标）。** `gui/icons/` 收品牌源图 +
  多尺寸 `seelex.ico`（16/24/32/48/64/128/256，Pillow 生成）+ `icon.rc`；`scripts/make-icon.sh`
  是唯一再生成入口，`windres` 出的 `rsrc_windows_amd64.syso` **入库放在仓库根目录**——根目录
  是 package main，Go 工具链按文件名在 windows/amd64 构建时自动链接，于是"任何构建入口
  （build-dev.sh / build.ps1 / build-gui.ps1 / flow / CI）都不用改"。缺 Pillow / windres 时
  脚本降级跳过并说明（图标是表现层资源，不该挡住任何平台的构建）。`icon_resource_test.go`
  把这条链钉住：`.rc` 引用 `.ico`、`.ico` 各档齐全、`.syso` 是 x86-64 COFF 且**内容里能原样
  找到 `.ico` 最大一档**——用内容包含而不是时间戳（git 不保留 mtime，克隆后时间戳不可信）。

### Changed

- **重型 vendor 从"启动同步加载"改为"首次真用到时注入"。** PDF.js（368KB）、
  docx-preview（69KB）、xterm.js（277KB）+ addon-fit 过去都在 `index.html` 尾部同步
  加载，任何一次启动都为它们付 parse/compile 与内部缓存的内存，哪怕用户从不打开对应
  预览/终端。现在统一走 `vendor-loader.js`：首次走到该类型预览（或第一次真的开终端）
  才注入；同一 src 并发共用 in-flight、失败/超时不缓存可重试、已就绪直接返回（与
  "仍同步加载"的写法兼容）。终端刻意保持**同步启动语义**：组件已就绪（第二次起，以及
  注入了 `createTerminal`/`createFit` 的调用方）走同步路径，只有首次开终端才 `then` 到
  `openTerminal`——`terminal-panel-controller.test.mjs` 那条「Open 未返回时先到的输出
  要按 id 暂存」就是这条语义的护栏（第一版把它改成 `async newTerminal()` 时确实红了）。
  仍同步：highlight 核心+语言包、marked、DOMPurify、xterm.css。
- **诊断钩子自身不再制造开销。** `perf-hooks.domNodes` 由 `querySelectorAll` 全量快照
  改为 `getElementsByTagName` 的 live `length`（它被 10s 轮询与每次 `markRender` 调用）；
  `start`/`stop` 幂等，`stop()` 清掉轮询定时器，视图重建不再叠表。
- **终端回滚行数从常量变成设置项（默认 2000，可改 1000/2000/5000/10000）。** 回滚缓冲
  是**每个终端实例各留一份**（按标签、按后端会话），所以它是"内存 × 标签数"的乘数项：
  5000 → 2000 是这一批的默认取值（VS Code 同量级）。设置面板新增「终端」区
  （`#terminal-scrollback`），落盘键 `seelex.terminal.scrollback.v1`。
  `setScrollback()` 一次做两件事：落盘 + 立刻作用到已打开的标签（xterm 允许运行时改
  `options.scrollback`，缓冲就地收缩，不用重开标签）；开新标签时由面板统一给值
  （`applyScrollback`），不依赖工厂自己设——默认工厂与注入工厂同口径。输入归一
  （`normalizeTerminalScrollback`：非法回落 2000、越界钳到 [100, 100000]），因为
  localStorage 与下拉框都是外部输入。
- **弹窗遮罩去掉 `backdrop-filter: blur(8px)`，只留 `--overlay` 半透明色。** 遮罩是
  全窗 `fixed` 层，blur 让每次合成都得把身后内容渲进纹理再跑一遍全窗模糊——弹窗开着
  而身后在流式刷新就是每帧一次。浅 `.34` / 深 `.62` 的遮罩本身已经够暗，视觉差异很小。
  （pico 的 `--pico-modal-overlay-backdrop-filter` 保持原样：本仓没有 `<dialog>`，
  弹窗都是 `div.modal`，那条是死配置。）

### 暂不改（记下判据，免得下一个人重做同一份分析）

- **不为会话行加 `content-visibility: auto`。** `conversation-wheel.rowsFromDOM()` 逐个测
  真实 `getBoundingClientRect()`（注释写明"不靠模型里的估算值"），会话锚点恢复又用
  `container.scrollHeight` 增量；被跳过渲染的行只报 `contain-intrinsic-size` 占位高度 →
  轮轴刻度比例偏、行首次渲染时容器高度突变可能顶动滚动。要做得和窗口化同一批。
- **不给 `htmlByKey` 加条数上限。** 它已按 desired key 剪枝到"窗口内的行"；上限若小于
  窗口，未命中的行每帧都会被判成"html 变了"→ 走 `reconcile` 的 `replaceWith` 整行重建，
  抖动反而放大。真正的杠杆是**物化行数**的上限（窗口化），不是缓存条数。
- **GPU 常驻不是模糊/图层提升造成的。** 现皮肤已把 `.topbar`/`.left-panel`/`.right-panel`
  的 `backdrop-filter` 覆盖成 `none`，全仓无 `will-change`、无 `contain:`；本批又把
  `.modal` 打开时那层全窗 `blur(8px)` 去掉了。要压 GPU 得压"失效面积与层数"（窗口化 +
  就地更新），不是找哪条 CSS 没关。

### 验证与生效

- 前端口径：`cd gui/frontend/dist && node --test` → 494 passed / 0 failed。
- 图标链：`go test -run TestWindowsIconResourcePipeline .` 通过；重建 GUI 后
  `[System.Drawing.Icon]::ExtractAssociatedIcon` 取到 32×32 图标、均色与品牌图一致，
  `.ico` 最大档负载可在 exe 里按原字节找到。
- 前端是 `embed.FS` 打进二进制的：以上改动**重建 GUI 后**才生效；实机前后对比需重建后
  由顶栏徽标（DOM 节点 / JS 堆 / 快照体积，10s 一条）给出基线。

## 2026-09-23

### Added

- **一轮上下文压缩在右栏边走边报进度，生命周期只有一轮。** 前端消费新事件
  `compaction.progress`（会话级、`revision=0`、载荷不进快照，与 `team.changed` 同口径）：
  起手帧（`phase=begin`，仅显式压缩）→ 六关收口（判据估算→装配→替换 provider 历史→渲染帧→
  存帧→写记录）→ 恰好一个终局。渲染复用 Plan 面板同款轨道 `.plan-board-progress` /
  `.plan-board-bar`，**不自造第二套进度组件**；轨道下挂逐关耗时清单——整轮只有几十毫秒，
  进度条不可能被肉眼看出"在走"，能回答"它干了什么、慢在哪一关"的只有每关自己的墙钟。
  逐帧累计是纯函数 `compaction-format.mergeCompactionProgress`；撤条由视图侧定时
  （终局后 2.5s、失败 6s）。这条 kind 刻意**不**进 `BUFFERED_INCREMENTAL_KINDS`
  的 120ms 尾随合并：latest-wins 会把中间关吃掉，只剩首尾两帧，而"走到哪一关了"正是它
  唯一的信息。契约见 `modules/right-sidebar.md` §上下文压缩，
  动因与 PROBE 见 `docs/devlog/2026-09-23-compaction-progress-visible-from-first-instant.md`。
- **折叠帧正文可以在面板里直接读，不再是一句占位话。** 压缩记录条目上的「查看帧正文」经
  `Bridge.ToolResultContent(frame_ref, offset, 12000)` 按 ref 分页读回正文（正文不进快照，
  与工具大输出同一条读回路径），复用轨迹详情的同一容器与分页交互
  （`.axis-detail` / `data-compact-frame-load`），不另开面板；没有 `frame_ref` 的条目直说
  「本次没有可回读正文」。同一条记录的展示口径（区间/原因/来源）此前在右栏与轨迹「压缩」轨
  各写一份、已经漂成两种读法，现收敛到 `compaction-format.js` 一处。见
  `docs/devlog/2026-09-23-compaction-frame-visibility-and-panel-drift.md`。

## 2026-09-20

### Fixed

- **运行中会话不再吸走本该发给另一个会话的输入。** composer 提交此前走 ambient
  `Submit`：它由后端按「当前视图会话」路由，而 `ResumeSession` 的切换在途存在
  TOCTOU 窗口（后端视图指针已动、渲染层还没拿到目标快照）。「一个会话在跑、我想
  发给另一个空闲会话」的输入因此可能落进运行中会话的队列
  （`application/core/session_scope.go` 的 `SubmitToSession` 注释记录的压力场景：
  `TestStressConcurrentSessionsDoNotPollute` 抓到 queued-2 进 sess-4 视图）。
  现在普通对话输入经 `SubmitToSession(<当前视图会话 ID>, text)` 显式路由——会话 ID
  在 RPC **之前**取，绝不重读后端 current；sigil 输入（`/` `#` `$` `@`）仍交回后端
  输入路由器（前缀→用例的映射是路由器的职责，输入区锁覆盖切换在途窗口）。规则住在
  `composer-input.js` 的 `composerSubmitPlan`（纯函数，`node --test` 覆盖），口径见
  `modules/multi-session-pages.md` §6「新前端一律使用显式 session ID」。
- **输入框正文按会话归属：运行中会话里未发送的字不再被当成空闲会话的提交内容。**
  路由钉对了会话还不够——输入框正文此前是全进程共享的一份：在运行中的 A 里写了插话
  （或撤回了 A 的排队消息），切到空闲的 B 后字还留在框里，下一次 Enter 就把它当成 B
  的内容发出去。同一处脏位（`composerDirty`）也跨会话延续，把 B 自己的草稿正文挡在
  `shouldRestoreDraft` 门外（用户看到 B 的框里是 A 的字）。现在正文按会话归属：
  `composer-input.js` 新增 `composerViewSwitch`（纯函数，LRU 上限 24），app.js 的整份
  渲染先对齐正文归属与脏位、再谈草稿回填；切回原会话时属于自己的未发送正文还在。

### Added

- **工作区更改面板（资源管理器子页第三块）**：未提交改动此前落在两块面板的夹缝里——
  工作树是当前磁盘快照（无状态），提交记录是已入库历史，而"我改了什么"两块都不说。
  新增 `Bridge.WorkspaceChanges(limit)` → `application.Service.WorkspaceChanges` →
  `WorkspaceTreePort.GitChanges` → `workspace.Repo.GitChanges(root, limit)`，前端新模块
  `gui/frontend/dist/workspace-changes.js` + `code-pane[data-pane="changes"]`
  （接进 `CODE_PANES`，与另两块面板同族的拖拽换序/按需刷新）。

  只读元数据边界与另两块一致：状态字符、路径、重命名原路径、计数，**不含 diff、补丁
  或文件内容**；命令固定 argv、不经过 shell、带 8s 超时、`--no-optional-locks` 不刷新
  索引；非 git 仓库以 `Result.Error` 返回展示文案。三处容易做歪的地方在后端一次收敛：
  （1）`-z` 而非默认输出——默认 porcelain 会把中文/空格路径写成 `\344\270...` 转义序列，
  `-z` 原样返回且重命名是「新路径 NUL 旧路径」两条记录；（2）路径基准——git status 以
  仓库根为基准，面板以工作区根为基准（绑定目录可能是仓库子目录），按
  `rev-parse --show-toplevel` 剥前缀，工作区之外的兄弟路径丢弃并计入 `Filtered`；
  （3）`-- .` 把范围钉在工作区子树内，否则 `-C 子目录` 仍会带出工作区之外的改动。
  可见性边界与 `ListTree`/`ReadFile` 一致（敏感文件名过滤 + 面板显式提示「另有 N 条未
  展示」，不静默）；目录噪音刻意交给 git 自己的 `.gitignore`——套用 `ignoreDirNames`
  会连被跟踪的 `dist/` 改动一起藏掉。`Total` 与四个计数覆盖过滤后的全部条目（含被
  `limit` 截断的部分），头部说的是工作区状态而不是本屏行数。

  见 `docs/devlog/2026-09-20-workspace-changes-pane.md`；契约写在
  `docs/gui/modules/right-sidebar.md` §资源管理器与 `workspace/README.md`。

- **细节动效（拟物）**：新增 `gui/frontend/dist/motion.js`（纯规则 + 只读 DOM 应用器），
  把三类"细节"接进真实界面：
  - **数字变更**：计数（工作表格 `N 项` / `N 打点` / 类型·会话·实发计数 / 未读角标）
    从旧值滚到新值（里程表；`is-rolling` 期间提一档色温并用 tabular-nums 防抖）；
  - **增量入场**：**首次插入**的表格行 / trace 展开行闪一道黄铜底、会话与轨迹条目
    自下"抽出"；keyed reconcile 的内容替换不重播（类由 JS 一次性挂上，避免流式更新里
    反复闪）；
  - **滚动边缘与横向滚轴**：限高滚动块滚到中间时上/下浮出内阴影、到边即隐；sheet 栏与
    页签栏的纵向滚轮翻译成横向滚动、按住拖动即"拨滚轴"（拖动过阈值才算，随后那次 click
    被吞掉，不会误切页签）。
  全部遵守 `prefers-reduced-motion`（减少动效时不接管滚轮/拖动、数字直接落终值）。

### Changed

- `.excel-sheets`（工作表格批次 sheet 栏）由 `flex-wrap: wrap` 改为横向滚动条
  （`nowrap` + `overflow-x: auto`）：批次多了不再把弹窗撑高，滚轮/拖动可翻。
- `prefersReducedMotion` 收敛为一处实现（`motion.js`）：app.js 不再自带一份，
  减少动效判据只有唯一事实。

## 2026-09-17

### Added

- 新增会话级事件 `team.changed`（载荷为空、revision=0）：装配/工作顺序/入职/编辑成员后
  由后端发布，Agent Team 面板据此作废缓存并重取。此前面板只能靠调用方自觉刷新（GUI 靠
  composer 文本以 `@` 开头猜、TUI 靠用户再按一次 Alt+T），漏掉 goal 自动装配与面板收起时
  发起的召唤。见 `docs/gui/decisions.md` ADR-GUI-022。

### Fixed

- `@` 召唤团队不再把名字后面的文字吞进团队名：`@goal-a2a 这次启动团队…` 此前
  整句去查团队库，回执是「未知团队: goal-a2a 这次启动团队…」且那句话被静默丢弃。
  现在路由仍原样下发整段余量（团队名可以含空格），切分改按「最长可命中前缀 = 名字、
  余下 = 附言」在 `application/core/input_team.go` 完成；命中后附言按
  `$<skill> <args>` 的同一条口径作为一条输入下发（用户原文进入会话）。未命中时
  只报最可能的名字（首个 token）。用户可见行为：`@<团队>` 只装配（不变）、
  `@<团队> <附言>` 装配 + 把附言作为输入。口径见 `modules/shell-and-interactions.md`
  第 6 节、ADR-GUI-021。

### Changed

- 输入前缀（sigil）改为**一字符一含义**：`/` 命令与工具、`#` 切换 Plugin、
  `$` 召回 Skill、`@` 手动召唤团队。此前 `#` 是 Skill、`@` 是 Plugin；`@` 让位给
  「手动召唤团队」是因为团队此前只能由 goal 上线时自动装配，人没有显式入口。
  前端 `SIGILS`/`SIGIL_PATTERN`、面板 `data-trigger`、composer 占位提示同步更新；
  旧前缀不静默兜底，未命中时后端补一句迁移提示（`#review` → "召回 Skill 用 $review"）。
  决策与后果见 `docs/gui/decisions.md` ADR-GUI-021，模块口径见
  `modules/shell-and-interactions.md` 第 6 节。

- `@` 召唤从"只装配"变成"召唤即干活、干完就走人"：带附言的召唤（`@<团队> <附言>`）
  在装配后把附言**落成一个 goal**——团队里非内置的席位（`tl`/ADVISOR、员工座位）
  只由 goal 治理驱动，只装配不落 goal 会停在"在编但没人开工"（用户实测：`@goal-a2a …`
  后 tl 的角色会话 `total_rows=0`）。目标收口（栈里没有 active goal）后团队**离场**
  （删角色注册表 + 复位顺序，角色会话子树保留）。不带附言仍是只装配（待命）。
  见 `docs/devlog/2026-09-17-summon-starts-goal.md`、ADR-GUI-021。

## 2026-09-13

### Fixed

- 修复"同一批次还有子代理在跑时详情打不开"：详情入口此前只从 Plan DSL /
  子代理树投影解析节点，而树只由整份快照与 `runtime.changed` 携带，表格行却
  先经 `worktable.changed`/`task.changed` 到达，`resolveNodeForDetail` 取不到
  节点便静默返回（点「详情」无任何反应），回合结束整份刷新后才恢复。前端入口
  改为 Plan DSL → 子代理树 → 工作表格行（`workItemToDetailNode`）→ 仅身份
  节点逐级兜底；后端让 `worktable.changed` 在树内容变化时附带 `subagent_tree`
  （发送侧按内容签名去重，空数组表示已清空，缺省/null 表示保留既有树），
  前端 reducer 同步 `snapshot.runtime.subagent_tree`。payload 契约见
  `schemas/work-table.schema.json`；A/B 阈值与基线见 `docs/test/worktable-ab.md`。

## 2026-09-07

### Changed

- 会话区子页与右栏子页改为统一停靠布局：对话/轨迹（会话区）与状态/工作台/
  资源管理器（右栏）共五个视图，默认主视图两页、右栏三页；页签点击切换，
  同栏拖拽换序，跨栏拖拽与目标页签置换（拖入页成为目标栏激活页，原栏激活页
  由移入页接管）。布局与激活持久化到 `seelex.dock.v1`（旧 `seelex.right.tab`
  只作一次迁移读取），纯演算下沉到 `gui/frontend/dist/dock-layout.js`
  （`normalizeDockState`/`swapViews`），由 `app.js` 统一渲染 DOM 归属、页签条、
  激活钩子与会话专属悬浮件显隐；不新增后端/Bridge 契约。
- `index.html` 会话区重构为 `#main-host`（内含 `#conversation-shell` 与
  `#trajectory`），右栏三面板收进 `#right-host`；面板随布局在两个宿主间移动，
  会话局部状态（滚动/过滤/展开）随 DOM 迁移保留。聊天区 chip 跳轨迹与文件
  预览打开都改为先 `revealView` 让目标子页在所在栏激活。
- 拖拽可靠性修复：跨栏置换的 `drop` 改为下一帧再重建页签条，并增加全局
  `dragend` 兜底清理——避免 drop 同步删除拖动源导致 WebView2 收不到
  `dragend`、残留拖拽鼠标状态（表现为拖拽后文件预览/目录展开等点击失灵）。

### Added

- `gui/frontend/dist/dock-layout.js` + `dock-layout.test.mjs`：默认分区、
  同栏换序、跨栏置换、脏存储收敛与持久化 round-trip 单测。

### Design decisions

- 主视图固定两个页签、右栏固定三个页签（置换不改变两栏容量），避免空白栏与
  输入框归属歧义；输入框只在主视图处于会话类子页时显示，防止遮挡全宽工作台。

## 2026-08-16

### Changed

- 会话树折叠箭头方向修正：展开组显示下箭头（∨）、折叠组显示右箭头（›），
  与账户/更多面板的 `<details>` 箭头语义一致（`styles.css`）；此前旋转角度
  与状态接反，导致展开状态误显示 `>`，点击反而折叠隐藏整组会话。
- 左侧栏工作区/会话条目尺寸与对齐统一：条目内边距收敛为 6px 10px；工作区
  列表条目补齐 folder 图标并与会话条目共用 `.entry-name` 布局，详情行缩进
  统一到图标文本起点（30px），工作区列表间距与会话列表一致（gap 3px）。
- 新建会话流程防御：`BeginNewSession` 后若首轮快照因异步目录刷新竞态返回
  空 `sessions`，保留上一次可见会话列表并安排一次权威重拉，避免左侧栏会话
  「全部消失」的假象（`app.js`）。
- 定时任务面板从「周期任务」更名为「定时任务」，新建弹窗增加「执行方式」：
  - **周期重复**：原「每 n 小时/天/周/月」路径不变；
  - **定时执行（一次性）**：`datetime-local` 选择执行时间，提交 `runAt`
    （RFC3339），后端校验晚于当前时间、创建即启用、执行后自动停用并保留
    记录（`index.html` + `app.js` + `scheduled-tasks-view.js`）。

### Added

- 调度器一次性定时任务：`dto.ScheduledTaskSpec` 新增 `RunAt`，
  `ScheduledTaskStatus` 新增 `run_at`/`one_shot`；`nextScheduledAt` 优先
  返回 `RunAt`，执行完成后自动停用并清除下次排期
  （`backend/engine/schedule/scheduler.go` + `scheduler_test.go`）。
- 定时任务面板一次性任务展示：任务行显示「定时 MM-dd HH:mm」与「一次性」
  chip，空态文案统一为「暂无定时任务」（`scheduled-tasks-view.js` +
  `scheduled-tasks-view.test.mjs`）。

### Design decisions

- 一次性任务不支持「创建后停用」（后端创建即启用），避免出现无法再次启用的
  死胡同；执行后保留记录供面板查看，用户可手动取消移除。

## 2026-08-15

### Changed

- 依据 `design-taste-frontend`（taste-skill）完成第二轮前端精修
  （`gui/frontend/dist/styles.css` + `index.html` + `components.js` + `plan-dsl.js`）：
  - 修复顶部连接状态点无样式问题：新增 `.status-dot` / `.status-dot.online`
    （`chat-view.js` 始终追加 `online`，此前整条规则缺失导致指示点隐形）；
  - 移除界面 emoji：并行分支箭头 `⚡→` 改为 `⇉`，子代理工具消息的 `🛠`
    改为内联 SVG（`node-msg-tool-icon`）；终端状态字形（`✓ ✕ ○ ●` 等）保留；
  - 字体栈移除 `Inter` 首选项，改用 Windows 原生 `Segoe UI Variable` +
    CJK 回退（桌面应用不再默认加载通用 web 字体）；
  - 硬编码色值收敛：新增 `--text-bright/strong/soft/mid/dim`、
    `--code-bg`、`--tint-running/done/failed/info`、
    `--border-running/done/failed` 派生 token，组件内 160+ 处硬编码色
    替换为 token（保留 effort 四档渐变、风险金、链接蓝等语义色）；
  - 交互触觉反馈：按钮 `:active` 统一 `translateY(1px)` 按压位移；
  - 动效参数 token 化：`--ease-out`（cubic-bezier(.16,1,.3,1)）与
    `--dur-fast/med/slow`，过渡统一走 token，`prefers-reduced-motion`
    覆盖新增过渡项；
  - 工作表格入口的 `▣` 字形改为 `data-icon="table"` SVG（ICONS 注册表
    新增 `table`）；补全 `new-scheduled-task`、`new-workspace`、
    `perm-toggle` 的 `aria-label`。
- 使用习惯与文案一致性修正（`app.js` + `index.html` + `styles.css`）：
  - 中文输入法（IME）合成期间按 Enter 确认候选词不再误发送
    （`event.isComposing` 守卫）；
  - 发送（含失败路径）后焦点回归输入框，连续输入无需重新点击；
  - 「解除项目绑定」增加确认弹窗，与删除会话/取消定时任务保持一致；
  - 账户列表空态补「暂无账户」占位（与会话空态对齐）；
  - 界面标签统一中文：Sessions→会话、Accounts→账户、Project→项目、
    Unbind project→解除项目绑定、初始状态 Ready→READY；
  - 圆角收敛：新增 `--r-2xl`（14px）token，tool-run 由 10px 归一到
    `--r-xl`，composer/modal-card/空状态 orb 统一 `--r-2xl`。

### Added

- 工具 in/out 面板支持展开/收回切换（`conversation-view.js` 把原「展开后移除
  按钮」改为可折叠 toggle，`prefers-reduced-motion` 不受影响）。
- 会话树：左侧栏会话按工作区（`session_workspaces`）分组渲染，未绑定/已消失
  工作区的会话收进「未关联会话」组并置底（`app.js renderSessionGroups`）。
- 账户区改为可折叠 `<details>`（`collapse-section`，无需 JS 状态）。
- 左右栏手动调宽：`app-shell` 改为
  `var(--left-w) 6px 1fr 6px var(--right-w)` 五列网格，拖拽/键盘调整并
  localStorage 记忆（`--left-w` 200–420px、`--right-w` 220–480px）。
- 工作区绑定/新建从右栏 `#side-more` 移到左侧栏（工作区 section），左侧栏
  现支持新建会话与新建工作区；右栏保留项目/状态/工作表格/周期任务常驻。
- 周期任务配置：`周期（分钟）` 改为「每 n 小时/天/周/月」组件
  （`sched-period-value` + `sched-period-unit`）。
- 后端 `ScheduledTaskSpec/Status` 增加 `period_unit`/`period_value`；
  调度器支持日历月周期（`addCalendarMonths` 月末钳制），小时/天/周为
  固定时长；旧任务以 `interval_seconds` 回退展示
  （`backend/engine/schedule/scheduler.go` + `scheduler_test.go`）。
- 会话树工作区组可折叠：点击组头收起/展开其下会话（`app.js`
  `toggleWorkspaceGroup`，折叠状态 localStorage 记忆，重渲染保持）。
- 全局去线框：badge/chip/icon-button 默认去边框（hover 再出现），
  status-item/project-overview/ws-current/sched-item/history-search-hit/
  node-detail-meta/用户消息气泡等卡片去边框，改用底色或留白分组。

### Design decisions

- 语义色（含 Effort `max` 紫、subagent 淡紫）保留：四档/多阶段状态是
  功能性编码而非装饰性 AI 色调，继续遵守 `docs/gui/modules/effort-control.md`
  的「克制、无光效」契约；反 emoji 只针对装饰性 emoji，终端字形保留。
- 颜色 token 化以「常用中性色 + 状态底色/描边」为界，避免对一次性
  hover/警示微调色过度抽象导致视觉回退。
- 「每 n 月」必须走日历月语义（月末钳制），前端只负责把 `period_unit/value`
  透传给后端，不把月份近似成 30 天。
- 去线框的边界：主面板与内容面去框、以间距和字阶分层；work table/Plan/
  节点详情等数据密集视图保留细边框作为数据分隔（密度需要）。

## 2026-08-14

### Changed

- 前端视觉系统重做（`gui/frontend/dist/styles.css` + `index.html`）：
  - 建立 `:root` token 层（表面色/文本色/品牌色/语义色/字阶/圆角/间距），
    同义状态收敛到 `--status-running/done/failed/info`，组件不再硬编码色值；
  - 右栏信息层级主/次拆分：Project/状态/工作表格/定时任务常驻，
    历史检索/概要/工作区/Agent 已读文件收进 `#side-more` 折叠区；
  - Effort 控件改为紧凑分段滑轨，移除针筒装饰、紫色辉光与常驻动画；
  - 动效收敛：只保留 `runtime-spinner` 加载指示，移除扫光/连点/呼吸动画；
  - 最小可见字号提升到 9.5px、正文不低于 12px，`--faint` 对比度达标；
  - 空状态改为终端开场（`>_` + 命令提示），品牌标记统一为品牌色。
- 同步更新 `docs/gui/modules/effort-control.md`（视觉契约改为「克制、无光效」），
  `gui/frontend/README.md` 增加视觉设计系统章节。

### Design decisions

- 纯视觉改版不动 Bridge API 与 Snapshot/Event Schema；`gui/bridge_test.go:641-652`
  的 Effort 常驻 composer 契约保持不变。
- 语义色以 `:root` token 为唯一事实来源；新增组件必须复用 token，禁止新增同义色。
- 未来如需浅色模式，只需在 token 层扩展 `data-theme`，不改变组件结构。

## 2026-08-09

### Added

- 新增 `worktable.changed` 轻量增量事件与 `schemas/work-table.schema.json`
  （工作表格行 + 任务打点，只带表格不整份 runtime）。
- 新增 Work Table 模块（`modules/work-table.md`）：右侧工作台统一表格视图，
  替换 Plan 树 / 待办 / 子代理三个分区；节点详情弹窗保留。
- `application/core/work_table.go`：plan/todo/subagent → 扁平 WorkItem 读模型
  （有界：`work_table_rows` / `plan_node_events` / `evidence_chars`）。
- `middle/view/worktable_publisher.go`：CSP 汇聚发布器（latest-wins，
  生产者阻塞背压，关闭排空尾态）。
- `seelebridge/todo_tool.go`：todoState 改为 Actor + Mailbox；TodoItem 增加
  三态 `status`（pending/doing/done），`Done` 为派生字段；新增
  `Runtime.SetTodoStatus`（不新增工具族）。
- Bridge 新增 `UpdateWorkItemStatus`（v1 仅 todo 三态）。
- 前端 `work-table.js`：条目展开多维表格、筛选、行内打点、todo 三态按钮、
  plan/subagent 详情入口；keyed reconciliation + html 缓存（只重建变化行）。
- 前端 reducer 内存优化：`runtime.changed` 不再预克隆 plan；
  `subagent.*` 改为路径级结构共享（`protocol.js`）。
- 子代理树生命周期被动触发：`SetSubagentTreeObserver` → 
  `Service.RefreshWorkTableSnapshot`，fork 注册/完成自动发布
  `worktable.changed`（无需模型调用工具）；done 节点有界保留
  （`subagentTreeRetainDone`=50，超限清最旧，`ClearSubagentTree` 显式清空）。
- worktable task 状态体系：task 就是 worktable 条目，单一 task 注册表
  （Actor + Mailbox，保护粒度=task）；todolist 融合为 kind=todo 的 task
  （打点表，无独立 todo 实体）；主动 `taskadd` 工具 + 被动 plan/subagent
  生命周期同步（CSP channel 通知）；retry 状态 + retry_count；幂等去重
  （归一化 goal 精确键 + 提示词约束 + 可注入审判钩子，B6 装配件只绑
  task_id）；`task.changed` 逐任务增量 + `worktable.changed` 结构增量；
  task 快照随 SessionRecord 复用 stack 存储（T4）。

### Changed

- 右侧工作台 `index.html`：`plan-section` / `subagent-section` / `todo-section`
  合并为 `work-section`（`work-table-view`）。
- 运行上限新增 `limits.work_table_rows`（默认 200）。
- `event.schema.json` 的 `kind` 允许 `worktable.changed`（pattern 兼容）。

### Design decisions

- worktable.changed 只携带表格投影，不整份 runtime；revision 与 items 在同一
  临界区生成。
- plan/subagent 状态由执行器权威管理，手动状态更新仅开放 todo 三态。
- todolist 保持 harness 默认工具族，三态只经 `SetTodoStatus` 落地。
- 工作表格是子代理的被动观察者：数据面只依赖后端生命周期投影，不依赖
  模型主观意愿打点。
- 事件语义按责任链拆分：task 内部变更 → task.changed；worktable 增删 →
  worktable.changed；todo 状态在 task 注册表内流转（todo:done 映射）。

## 2026-07-24

### Added

- 建立 `architecture.md` 作为 GUI/Agent Workbench 权威总体架构入口。
- 建立机器可读 `module_dotting.json`，登记模块状态、职责、接口、实现路径、输入输出和依赖。
- 冻结 protocol v2 的 Snapshot、Event、Page、Error、Card 和 Generation Manifest JSON Schema。
- 增加与 Schema 对应的可执行示例和 Go 契约测试。
- 定义规划中的 HTTP API、安全、分页、错误、幂等、条件请求和 Snapshot 语义。
- 定义 generation 提交、回滚、重建和故障恢复 recipes。
- 增加 Generation Repository 与 HTTP API Adapter 模块详细设计。
- 增加证据门禁驱动的需求到 Dev 自迭代模块、运行 recipe、Evidence Assessment 与 Dev Iteration Schema/示例。

### Changed

- `docs/arch/agent-workbench-architecture.md` 降为方案推演材料；字段、依赖和发布语义以 `docs/gui/` 为准。
- 规划模块的总体架构链接统一指向 `docs/gui/architecture.md`。
- 明确当前实现仍为 protocol v1/单 Engine；v2/多 SessionActor/HTTP/generation repository 均为规划状态。

### Design decisions

- Event sequence 改为 per-scope，不采用全局高频序列。
- 大型 Workspace/历史数据使用 cursor Query Page，不进入 Workbench Snapshot。
- generation 采用不可变资源目录、manifest hash 和原子 current 指针，不允许原地覆盖。
- HTTP 与 Wails 是并列 adapter，共享 Application ports，但不共享 transport DTO。
- 模块依赖必须为 DAG，并纳入自动化验证。
- RAG 从辅助上下文升级为工程证据获取机制；在线使用 evidence readiness，低证据条目不删除，E2E 反馈按需求/架构/详设/Dev/Test 层精确重开。
