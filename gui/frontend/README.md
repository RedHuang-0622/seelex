# GUI Frontend

## 生态位

本目录包含被 Go `embed.FS` 打包进 Wails 的前端源码。当前没有 bundler；`dist/` 就是可维护源文件和生产资产，而不是可随意删除的生成目录。

所有用户可见的视觉、动效、加载态和流式反馈必须遵循
[`docs/gui/FRONTEND-CONSTITUTION.md`](../../docs/gui/FRONTEND-CONSTITUTION.md)。
其中定义动作到语义的映射、统一 motion token、工具行 running 流光、流式 cadence
与 reduced-motion 门禁；模块 README 和组件注释不得降低该宪法要求。

右栏“状态”面板的 `L1 缓存` 行读取 `Snapshot.Runtime.ContextCache`：
显示本地 L1 命中率与累计复用字符量，悬停展开 hit/miss、复用事件、最近失效格和
key 水位。该口径只表示 L1 已装配前缀复用，不表示 provider `cached_tokens`；
格式化唯一实现在 `dist/context-cache.js`。

运行时实现把 CSS 时长/缓动集中在 `styles.css` 的 `--duration-*` / `--ease-*`
token（旧 `--dur-*` 只做 alias），流式的 50/100/150ms cadence 只由
runtime 交互的物理手感由 `spring-motion.js` 以 `stiffness` / `damping` / `mass`
供源：按压与状态切换用临界阻尼，进入用轻欠阻尼，退出用过阻尼，CSS `linear()`
由阶跃响应生成并钉死终值。对话尾部显示带文字 Shimmer 的 `Thinking… / Loading…`
状态，不再使用通用 spinner；工具 running 只让当前工具自己的名字字段播放
1.8s 文字流光。文字节点始终保留正常、不透明的文本色，亮光由独立伪元素复制
字形并裁切到笔画上，不出现矩形白带；父工具域运行不会让已完成子工具继承动画。
`aria-busy` 仅保留无障碍语义，Pico 自动注入的 busy 伪 spinner 必须关闭。圆角容器不得用
单侧厚 margin 定位，间距归父布局的 `gap` / `padding` 或对称 `margin-block`。

## 架构图

```mermaid
flowchart TB
    subgraph SHELL["外壳"]
        HTML["index.html"]
        APP["app.js<br/>DOM 绑定 · Bridge 调用 · 工作区/session/runtime/settings 编排"]
        STY["CSS / 主题皮肤"]
    end

    PROTO["protocol.js<br/>协议解析与字段契约"]
    STATE["client-state.js<br/>Snapshot/Event reducer · delivery_seq gap 与 resync"]
    EVENTS["runtime-events.js<br/>Wails EventsOn 就绪探测与幂等绑定"]

    subgraph VIEWS["视图模块"]
        CONV["conversation-view / chat-view<br/>变高 keyed 渲染 + 历史锚点"]
        WHEEL["conversation-wheel<br/>会话内用户输入索引"]
        TRAJ["trajectory<br/>Network 式响应日志与细水位轴"]
        PLANV["Plan / 团队 / 目标面板"]
        PERM["permission-profile<br/>四模式 chip + 允许操作电脑 / 允许联网开关"]
    end

    BRIDGE["Wails Bridge（Go）"]
    SNAP["Snapshot + seelex:event"]

    HTML --> APP
    APP --> PROTO
    APP --> STATE
    EVENTS --> STATE
    STATE --> VIEWS
    APP --> VIEWS
    PROTO --> BRIDGE
    BRIDGE --> SNAP
    SNAP --> EVENTS
    VIEWS -->|invoke| BRIDGE
```

前端不维护业务镜像：权限模式与桌面开关、运行态、会话状态一律消费后端下发的权威字段；
本地只保留光标、viewport、展开态与布局。

## 结构

| 文件 | 职责 |
|---|---|
| `dist/app.js` | DOM 绑定、Bridge 调用、工作区/session/runtime/settings 编排；一级导航（聊天 / 定时任务 / 插件管理）、任务列表列、中栏定时编辑器与项目 temp list 的视图状态也在这一层，不复制后端业务状态。仅探针构建（`app-version` 文本以 `probe-` 开头）把 `liveDiag.badge` 幂等插入标题栏 `.titlebar-drag`（`mountLiveDiagProbe`，在 `Info` 落定版本后调用），供 Computer Use 免 DevTools 观察 message.delta 是否到达并投影；「设置 → 应用 → 调试」可关闭该挂载，偏好记在 `seelex.live-diag.visible`，关闭后诊断数据仍从 `window.__seelexLiveDiag` 读取。其它构建完全不挂载。`handleIncremental` 消费 `error` 事件（2026-11-13 QA 发现 4b）：用载荷 `message` 复用既有 `showToast` 弹一次性失败提示（正文取宿主的可见失败原因，空载荷回退固定文案），不 return——默认路径继续 flush + 重渲染，对话尾部的失败带立即出现。 |
| `dist/client-state.js` | Snapshot/Event reducer、delivery_seq gap 和 resync；gap 重放与实时事件共用同一 liveTurn/pending 投影出口（`projectEventSnapshot`），权威用户行在重放阶段也必须收编乐观提交，不能只在实时 `applyEventFlow` 路径收敛；`acceptBaseline` 是**订阅换代基线**入口（`seelex:ready` 才走它：新订阅 `delivery_seq` 从 1 重计，已应用水位必须归零——不看会话 id 变没变）；保留桌面进程段（`processContext`）——会话粒度基线到达时与进程段合并渲染，session-only 的 `runtime.changed` 不抖动账户/插件/技能/模型等进程面板（G3 收口）。Live turn 的 `chat.changed(running=false)` 只进入 `terminalSeen`，必须在较新权威快照中按 `client_msg_id` / durable message id 确认用户行和非空助手行后才撤 overlay；仅剩文本相同的旧轮次不能充当确认。`item.delta` 画 `turn:<turn_id>:assistant` 临时行，`message.delta` 则按载荷携带的真实 assistant `message_id` 在 liveTurn 下立即可见建行、同 id 连续追加（身份取自 `message_id`，不用正文猜；overlay 按重复 id 过滤与权威行收敛，不复制第二条投影；增量路径与整份刷新共用同一 overlay 出口）。队列晋升不保证再发一次 raw `turn.started`：新请求的首个权威 user `message.added` 会替换已 terminal 的旧 liveTurn，新轮 delta 因此不会继续被旧 request id 挡住。`protocol.js` 同时用权威 user 行替换 `turn:<request_id>:user` 临时行；已落在当前 revision floor 内的延迟 `snapshot.changed` 只推进 delivery 水位，不再重复整份拉取，避免长工具回合出现刷新风暴。乐观提交只由真实 `message.added` / 权威队列认领：载荷带 `client_msg_ids` 时按 ID 认领（`projectOptimisticSubmissions` 的 authorityIDs + `turn.started` 的本地领取），完全漏带 client 身份且本会话内恰好只有一条同正文 pending 时，`message.added(user)` 才按正文一对一认领并删除该 pending（同文多条不认领，不存在"全局第一条同文"；认领登记进 `durableUser`，之后的权威快照即使仍不带 client ID 也不会把 pending 再追加到回答底部，`conversation-pending-submission-regression.test.mjs` 钉住）。**已认领提交的身份记忆（`claimedSubmissions`，2026-11-13 M2）**：pending 被权威事实认领（mid-turn 快照先带回本轮用户行 / 权威队列条目 / 陈旧回声回收）后就地移入这份有界 FIFO 记忆而不直接丢弃，`turn.started` 迟到时本地领取先查 pending、扑空再按「同会话 + 规范化正文相等 + 最后一笔」回取——身份链（client_msg_id）因此在"快照先认领"的窗口里不断裂，overlay 不为同一段输入补出第二条 `turn:*:user` 临时行（loading 期相邻两行同文的双渲染，`submission-claim-identity-regression.test.mjs` 钉住；回合终态清空记忆、会话切换与 pending 一并清空；它只延长身份存活期，不构成持久 ack）。`message.delta` 的 `message_id` 命中用户行时整体拒写（`deltaHitsUserRow` 是唯一判据，协议层权威路径 / 缓冲 flush 路径与 liveTurn 自举、overlay 路径共用：不污染用户正文、不另造无身份幽灵行、身份揭晓为用户行时丢弃缓冲 delta），这是对上游身份漂移的前端防线，不替代上游发送正确 ID。空闲提交遇到 `running=true` 仍留在正文，`turn.started` 会领取同文 pending，避免输入消失或重复。**排队判定以回执为准（2026-12）**：`beginSubmission` 只用提交瞬间的 `running` 做乐观预画，宿主 `ChatReceipt.queued` 一到就由 `confirmSubmission` 覆盖（对话行 ↔ 队列条立即换面，不等下一条聊天事件）；权威队列项认领时**保留** pending 直到合并用户行到达，因此“队列清空 → 合并 `message.added`”之间这笔输入仍然可见（提升空窗不再吞输入）；只有整份权威快照证明既无队列项也无用户行时才回收（急停/清队列不残留幽灵行）。**流式诊断探针**（纯诊断，不改分发语义，绝不记录 delta 正文）：`onDiag` 收到的诊断对象额外携带 `deltaEvents`/`deltaChars`（message.delta 收到次数/字符累计，进入 `applyEventFlow` 即计）、`lastKind`/`lastDeliverySeq`（最近一个事件）、`lastMessageID`/`lastDeltaChars`（最近一笔 delta 的身份与字符数）、`lastDeltaHitConversation`/`lastDeltaHitLiveTurn`（应用前该 `message_id` 在权威 conversation / `liveTurn.rows` 是否已有——探针先于 `rememberLiveTurnEvent` 建行，携带"应用前"语义），由 `client-state-stream-probe.test.mjs` 钉住。**水位语义（M4，三条路径三种证据，刻意不并）**：`sessionEvents` 补齐凭 durable 行证明抬水位（陈旧竞态由持久源自愈）；`resync.required` 没有 content 证据——整份刷新被 revision floor 拒收时不推进水位也不回执，宿主按回执差值重试直到落地；重放窗口补不齐的帧宿主不会再重推（改发 resync），抬水位保管道、缺口由随后的 resync 收编自愈。**终态兜底**：终态帧已见而权威投影始终没收编本轮行时（收尾通知先于持久提交、且后续 snapshot.changed 被吞的窗口），`reconcileTerminalTurn` 主动按 durable 源对账一次并再刷新；仍不满足交给 `onTurnUnsettled` 把状态变成可见（携带 `rowsVisible`：overlay 此刻是否仍持有本轮非空正文——横幅按画面事实分叉文案，overlay 正显示内容时不再谎称「未同步到界面」，两个分支都承认「稍后会自动补齐」；`turn-unsettled-banner.test.mjs` 钉住），不再无限 Loading。**首轮收编（2026-12-18）**：生产 `conversation.chat` 路径的流式助手临时身份 `turn:<turnID>:assistant` 在终态权威快照里会换成持久 `message-N`；收编判据按“排除回合基线的新持久行覆盖本轮流式正文”认定（不再要求临时 ID 与持久 ID 相等），终态对账走独立 `reconcileChain` 不再占用 `eventChain`（宽限轮询期间后续实时事件照常处理），pending 看门狗在 `chat.running=true` 时也会刷新一次并有限重试；`new-session-first-turn-convergence.test.mjs` 钉住。**诊断探针（M0）**：`dropped`/`lastDropped`（视图外拒收数与双方 session id）、`provisionalRemoved`（message.added(user) 清掉的临时行条数）、`pendingAliveMs`（最老乐观提交存活时长），进 live-diag 角标。 |
| `dist/session-status.js` | **会话状态点与状态表**（纯模块，零 DOM 依赖）。三层各一份实现：① `deriveSessionTone`/`sessionToneLabel` 是"这一行现在什么状态"的**唯一判据**（等决策 > 在跑 > 失败 > 未读 > 空闲，颜色只是外观）；② `createSessionStatusTable` 里有一份「会话 → 状态行」的**全局表**；③ 写入先进 **L1**（同 tick 可读，渲染期不必等落表），再由**单写者 FIFO** 一次一格地串行落进全局表（`drain` 带重入保护，落表期间的新写入进下一轮，不丢也不交错）。事实只取后端权威 `SessionInfo.status`/`approval_count`/`unread`/`failure_kind`，不从前端事件反推；`prune` 让表规模跟着可见会话走。2026-12-11 F4 起目录行**总是**由 hub 同时产出四格（`status` 在场 = 这一行来自会算状态事实的板），缺省的 `unread`/`failure_kind` 是真空值（会清掉旧红/绿点）；没有 `status` 的旧 hub 行只提交它带来的格（保留实时值，灰点不伪造）。`app.js` 的 `renderSessions` 写目录事实、`sessionRow` 行首读并画 7px 语义色点，`onBoardEvent` 认 `sessions.changed` 后重拉权威快照——后台会话的绿/红点由此出现。门禁：`session-status.test.mjs` + `session-status-live.test.mjs`（派生优先级、L1 读穿、串行落表顺序、词表互斥、后台会话绿/红点、`sessions.changed` 接线、`app.js`/`styles.css` 结构断言）。 |
| `dist/runtime-events.js` | Wails `EventsOn` 就绪探测、幂等绑定与 ready/event 转发（ready 走 `acceptBaseline`）。 |
| `dist/window-controls.js` | **窗口三键**（最小化 / 最大化-还原 / 关闭）的接线与状态：exe 走 Wails `Frameless` 之后系统标题栏整条不存在，这三个能力只能由 UI 自己提供。判据一句话——只有真桌面（`window.runtime` 同时具备 `WindowMinimise` / `WindowToggleMaximise` / `WindowIsMaximised` / `Quit`）才接线，浏览器预览与单测里三键整块保持 `hidden`，不留点了没反应的假按钮；关闭走 `Quit`（Go 侧 `OnBeforeClose` 的优雅关闭挂在那条路径上，另起退出路径等于绕过它）。最大化↔还原的图形切换只改按钮的 `data-state`（两个图标都在 DOM 里，由 CSS 决定显示哪个），双击标题栏空白处等价于切换，按钮上的双击不算。契约测试见 `window-controls.test.mjs`，顶栏结构面见 `brand-and-topbar.test.mjs`。 |
| `dist/motion.js` | 呈现层动效工具：唯一的 `prefersReducedMotion()`、数字滚动、滚动边缘、增量入场，以及 CSS token 对应的命名 JS 兜底时长；不改业务状态。 |
| `dist/spring-motion.js` | 交互弹簧的唯一物理事实源：`press/state/enter/exit/settle` 五个 `stiffness/damping/mass` preset、阻尼比与阶跃响应、CSS `linear()` easing 生成和 Web Animations 入口。`enter` 为 `ζ≈0.83` 的轻欠阻尼，`exit` 为 `ζ=1.2` 的过阻尼；不在组件里复制物理参数或手写关键帧时长。 |
| `dist/stream-cadence.js` | 流式输出节奏调度：`STREAM_TICK_MS=50`、进入滞回 100ms、退出滞回 150ms、首包下一帧、最多 50ms 合并、terminal 先 flush 尾包。只决定何时渲染，不改变 Snapshot/Event/revision。 |
| `dist/conversation-view.js` / `chat-view.js` | 变高 keyed conversation、顶部 history sentinel（自动翻更早页由 `shouldAutoLoadOlder` 把关：**停在尾部时一律不翻**）、chat activity 渲染；历史加载用「按消息 key 的锚点」保持阅读位置。会话切换是渲染边界：清空上一会话的 keyed 行缓存、立即显示 4 行消息骨架与整行 Shimmer（不显示说明文字、不播放会从 `opacity: 0` 起步的通用入场动画），整批装载后在新布局上重新贴尾。切换结束清位后按最终快照再完整重绘正文。批量恢复或历史装载一次出现很多新行时禁用逐行入场；只有小批增量（≤2 行）才播入场。`markEntering` 的兜底超时同时 cancel WAAPI，避免 WebView 丢帧后残留 `fill:both` 的透明首帧——这正是“高度被占住但正文看不见”的复现根因。`conversationRenderProbe` 记录目标会话、快照消息数、DOM 行数、实际绘制行数、透明行数、最大行高与最大行间空档，判定 `ok / loading / target-not-loaded / snapshot-empty / frontend-dropped / layout-hidden / rows-transparent / layout-gap / tall-row`；结果写到 `window.__SEELEX_CONVERSATION_PROBE__`、`#conversation[data-conversation-probe]` 与开发版顶栏徽标。用户消息编辑器在此挂载：稳定 `operation_id`、`ConversationRevision` CAS、loading 防双击、失败保留文本；DOM reconcile 后重新挂载未提交编辑器。**沙箱帧不走"整行重建"**：换行前把旧行里的 `seelex-html` 帧交给 `embed-buffering.js` 领养（内容没变的帧原样搬过去，不重载），换行后才发起离屏挂载——见下节「渲染时序」。**工具域行走 append only（2026-12-18）**：工具域那一行不再整行 `replaceWith` 重建——域行 `<details>` 节点身份不变，成员行按 `data-conversation-key` 对账（新成员只追加到窗口末尾、「加载更早/全部」按 key 插到前面、越界成员移除、既有成员就地打补丁且成员节点不重建）；域行外壳 class 逐字复制新渲染的值，因此**轮级聚合状态**（成员聚合出的失败/运行态，判据唯一在 `components.js` 的 `aggregateToolDomainStatus`）在补丁后与渲染层一致（视图层不重算状态判据）。成员内容没变时完全不碰 DOM（正在跑的流光动画不被打断），结构对不上才退回整行替换。 |
| `dist/agent-conversation-view.js` | **主会话、subagent、teammate 共用的对话与输入组件**。`ConversationRecord[]` 只在这里映射回主会话的 message/tool-run 形状；正文直接挂 `createConversationView`，因此增量入场、滚动锚点、完成态 settle、embed 帧缓冲、流式 cadence 与 reduced-motion 都是同一份逻辑。加载态直接复用主会话的四行结构骨架；输入框由 `composer-shell.js` 克隆唯一模板，并把 `ConversationChat` 固定到当前 `ConversationSessionRef`（subagent 用自身 session，teammate 必须带 WorkItem）。Work Item、团队详情与子代理详情都消费这一件，不再维护“完整执行记录”的第二套列表 UI。 |
| `dist/panel-signatures.js` | **面板渲染的输入签名**（纯函数、零 DOM），是「同一输入不写 `innerHTML`」这条幂等判据的唯一口径：左栏会话列表、插件清单 / Skill 目录 / 插件管理头、账户列表与设置概览、右栏上下文用量、状态遥测卡、审批卡各自一个签名函数，签名字段表 = 该面板这一屏实际渲染的事实（含折叠 / 菜单开合 / 停留位这类本地视图态，漏了就会"用户点了没反应"）。右栏概览是例外：输入面 = 整份快照投影，三个纯字符串子渲染件的输出串本身就是完整展示事实，`rightOverviewRender` 一次性给出子面内容与签名（手写字段表必然漏字段）。`app.js` 的 `writePanelHTML` 是唯一写入侧：签名未变不碰 DOM，签名变了才构造 HTML，写入前再比一次现有 `innerHTML`（`chat-view.js` 既有惯例）。门禁：`panel-idempotent-render.test.mjs`（签名稳定性 / 敏感面 / 写入出口结构断言）。 |
| `dist/composer-shell.js` | 输入框 DOM 的唯一模板装配器：主会话把 `#composer-template` 挂到 `#composer`，子代理会话按稳定前缀克隆同一份模板并重写 id/ARIA 引用。前缀只隔离 DOM 身份，不复制输入规则或业务状态。 |
| `dist/embed-buffering.js` | 会话内 HTML 渲染块的**帧缓冲**（治闪屏）：纯决策 `shouldDeferMount`（流式 / settle 窗口内不挂）与 `planEmbedMounts(prev, next, opts)`（按 `(key, srcdoc)` 分成 adopt / mount / defer / unmount 四类）+ DOM 适配 `createEmbedFrameBuffer`（领养、离屏挂载等 `load`、流式静态占位、**加载态状态机**、**交叉淡入淡出**、token 防串、并发 4 上限排队、行移除清理）。加载态按宪法 §2.2 走 `idle → pending（前 100ms 不显示）→ active（状态文字 + 只动 transform 的活动条 + aria-busy）→ settled`，换帧恒定"旧帧 `--duration-fast` 淡出 + 新帧 `--duration-normal` 淡入"，**没有 doubleBuffer 开关**（2026-10-29 删除：它把加载过程本身缓冲没了）。零 import、可离线单测（`embed-buffering.test.mjs`）。**不改沙箱口径**：帧属性原样克隆，唯一改动是离屏副本的 `loading`（lazy 在离屏容器里可能永不加载）。 |
| `dist/embed-theme.js` | 会话内 HTML 渲染块的**换肤通道**（宿主 → 块内，单向）：帧是 opaque origin，读不到宿主 CSS 变量，所以由宿主推。两张映射表——`EMBED_THEME_VARS`（`--sx-*` ← 皮肤/明暗驱动的 `--surface*` / `--text*` / `--accent*` / `--code-bg` / 字体 / 圆角 / 时长）与 `EMBED_SEMANTIC_VARS`（`--sx-warn/danger/ok/info` + tint/border ← 宿主的 `--status-*` / `--tint-*` / `--border-*`，**只随明暗、不随皮肤**），两表必须不相交（测试钉住）。`createEmbedThemeRelay` 在帧 `load` 时补发一次、换肤时 `broadcast()`；`readEmbedTheme` 读不到就回落到沙箱同一份缺省，`sanitizeTokenValue` 丢弃能改变声明的值。载荷只写 `--sx-*`，**不授予任何能力**。接线在 `app.js`（`themeController.onApplied`）。 |
| `dist/conversation-wheel.js` | 「会话内用户输入索引」：一条刻度 = 一条用户输入，且**覆盖整会话**（刻度表来自后端全量索引 `Bridge.SessionInputIndex`，含尚未加载到窗口的早期轮次；`app.js` 推入 + 宿主回读通道 `locateInput`）。**宿主固定在工作区左侧、垂直居中（`position: absolute`，脱流）**，不再占据对话列的流内兄弟列宽度，也不随浮岛让位或右栏伸缩移动（DOM 仍挂在对话宿主上，位置只由样式决定）。可见刻度最多 `WHEEL_WINDOW`（12）条：`inputDashWindow` 把全量刻度投影成以当前刻度为中心的一段窗口，窗口上下还有刻度时渲染 `⋯` 折叠标记；窗口内按固定步长等距铺开。静止态全列等长，刻线取当前主题的 `--text` 形成背景反色；只有指针进入轨道后才按距离用 `transform` 伸长/回缩成波浪，离开即回正，`requestAnimationFrame` 合并指针更新，reduced-motion 下静止；当前刻度保持 `--tick-hot`。摘要卡向对话列一侧展开，第一层以主文本色显示用户问题，第二层以弱文本色显示该轮最后一条非空 assistant 回复开头（`reply_summary`），无回复时写「这一轮还没有 LLM 回复」。当前输入高亮、点击跳到对应输入——未加载的目标先按页回读（`planInputLocate`/`locateInput`）再定位；键盘 ↑↓/PgUp/PgDn/Home/End 只作用于用户输入刻度。纯函数（`normalizeInputIndex`/`inputDashes`/`inputDashWindow`/`planInputLocate`/`inputAtOffset`/`activeInputIndex`/`scrollTopForFraction`/`wheelWaveStrength`）可离线单测。空态不渲染刻线，但导轨容器保留几何，避免 `display:none` 让轨道高度量成 0。 |
| `dist/trajectory.js` | 轨迹（DevTools Network 风格请求/响应检查器）纯函数：响应类型分类（input/llm/tool/error/system/notice；`role=system`/`kind=system` 独立成「系统」轨，`message.kind` 显式类别优先，无 kind 的旧数据回退 role 判定）、tool 请求/响应配对、过滤、统计、左表渲染、右侧 `renderTrajectoryInspector` 抽屉式入参/出参/THINK 详情与紧凑分轨上下文轴。左表每条工具行都显示与对话行同源的紧凑入参摘要；缺失时明确写「入参未记录」，历史完成态与 running 使用同一判据。非终态收敛判据 `settledToolStatus`（2026-11-12）：回合已结束（`turnRunning=false`）仍处于 running/pending 且没配到结果行的调用收敛为已中断（短码 STOP；Go 投影的 `unknown` 显示 UNK），不再永久 RUN。`AXIS_LANES` 是轨定义与顺序的单一事实源；六条轨各占 9px、可见条 4px。记录轨按本页槽数建立 CSS Grid，每块用 `--slot` 占据自己的完整列，因此所有块天然是横向短条；不再依赖百分比 `width` 或 `max()` 计算，避免 WebView 把横条压成刻度点。`axisRangeForDrag` / `trajectoryRecordsInRange` 支持在轴上拖拽闭区间并只查看该范围。轴还内联前缀注入、压缩刻度与分界虚线，并由 `renderAxisDetail` 展示分页读回的压缩帧正文。 |
| `dist/compaction-format.js` | 压缩记录的展示口径（纯函数、零依赖）：原因/来源标签、被压区间（`compactionRangeText`）、分界标注（`compactionCutLabel`）——轨迹压缩轨/详情使用（右栏「上下文压缩」压缩栈条目与帧正文弹框已于 2026-12 下线）。区间只取记录里已有的边界字段，绝不用 `messages_before`（装配前的引擎历史条数）冒充消息条数。还有门禁进度的累计与耗时文案：`mergeCompactionProgress`（把一帧 `compaction.progress` 并进本轮，判轮次边界、累加逐关耗时、终局沿用最后一条 running 的序号，见 `dist/compaction-format.test.mjs`）与 `compactionGateDurationText`（不足 1ms 写 `<1ms`，不写 `0ms` 也不凑成 1ms）。 |
| `dist/trajectory-view.js` | 轨迹视图组件：对话区「轨迹」子页的上下文轴、轴详情、过滤条、摘要，以及 DevTools Network 式主从区。顶部轴底部和记录表/详情之间各有可拖拽分隔条（键盘方向键也可调），高度/宽度落本地偏好；轴上横向拖拽框选范围会过滤下方记录，抬起后可用“清除选区”恢复。右侧 inspector 的工具入参/出参默认展开以填满详情区，各面板头部可点叉号收起、再次点标题重新展开；内容层使用弹簧抽屉，已手动关闭的 key 会在同一记录的增量刷新中保持关闭。THINK 仍默认收起。轴仍支持滚轮翻页、Shift+滚轮调页大小，以及 `loadMore` 回读。 |
| `dist/components.js` | message/tool/queue 等纯渲染组件。连续工具调用组成三级工具域：收束态显示最新一条的**工具类型 + 紧凑入参摘要**（入参缺失明确写「入参未记录」）；展开工具域后，该段每条子工具都显示自己的入参摘要、状态、耗时和体积；再展开单条工具才显示对应详情。工具摘要行行首只有一枚图标、没有折叠 caret（caret 已于 2026-11-11 去除，展开意图由 hover 与抽屉呈现）：图标按**权限组**判形状——渲染层按工具名查 `tool-permission-icon.js` 收到的快照目录 `runtime.tool_permission_groups`（后端权限路由组表的读数，经 `contract.ToolPermissionGroupsFor` 下发），组→形状的唯一展示表在 `tool-permission-icon.js`（ro→search、rw/rw_session→pen-line、rw_desktop→mouse-pointer-click、bash→terminal、ctl→hourglass、adm→puzzle；未分封/目录缺失/未知组回退 terminal，分组行取最新成员的名字判组），只换形状不换颜色——颜色通道留给状态。主对话先查 `tool-presenters.js` 的 presenter registry，已知工具显示时间、checklist、任务身份或结构化摘要；未注册工具回退通用 IN/OUT。`renderToolIODetail` 在轨迹 inspector 的 `mode="drawer"` 下展示完整原始 IN/OUT，因此已知工具的原始 JSON 不进入主对话。正文 article 不画外框；对话区不显示 Think，只在轨迹 inspector 保留 THINK。消息头（EXEC/轮次/时间）和路由行（agent/model）不再渲染。running 只让工具名字段播放文字 Shimmer；对话尾部按状态显示带 Shimmer 的 `Thinking… / Loading… / Loading tool…`，不再显示转圈或活动线。工具卡状态终态词表：失败/已取消/已中断/状态未知（interrupted 与 unknown 是 2026-11-12 的非终态收敛终态——回合已结束仍未配对结果的调用不再显示"正在运行"，判据唯一在导出的 `settledToolStatus`，轨迹页同源）。**行级渲染缓存（M5，2026-12-04 改 key）**：`renderMessage` 的 markdown 结果按「**行身份**（`message:<id>`）+ 值内指纹（正文/推理哈希、归属、图片、可编辑态、邻接状态、行 key）」存有界 LRU（上限 4000 **条行**；旧实现按内容指纹做 key，同一行每来一个 delta 就多一条版本条目，长会话立刻互相淘汰——实测每帧有几百行 markdown 被重跑），指纹未变的行直接复用上一次的 HTML 字符串，配合 conversation-view 的 keyed diff，整页刷新的渲染成本从 O(全部行正文) 降到 O(变化行正文)；`payloads` 的 copy 副作用命中时也重新登记。缓存有诊断面 `messageRenderCacheStats()`（size/hits/misses/max），markdown 对 (content, rowKey) 是纯函数（embed key = <行 key>#<n>），缓存不改变任何身份。对话尾部的 `renderChatActivity` 还承担**终态失败的持续呈现**（2026-11-13 QA 发现 4b）：非运行 + `chat.error` 在场即渲染 `role=alert` 的失败带（`is-error` + `--status-failed`，正文 = 失败原因原文，不参与 busy shimmer）——错误生命周期归后端 ChatState（下一回合的 `chat.changed` 不带 `error` 即清），前端不自造清除时机；持久错误行 `role="error"` 同色（`.message.error .message-body`）。**工具域抽屉只渲染一次（2026-12-18）**：`renderToolDomainParts` 是工具域抽屉（滑动窗口 + 窗口条 + 成员行）的唯一入口——成员行 HTML 在这里渲染一次，并随模型项的 `domainRows`（`[{key, html}]`）交给 `conversation-view.js` 按 key 对账；`renderToolDomainList` 只是"只要整段 HTML"时的兼容入口。**工具域轮级状态聚合（2026-12-18）**：轮级状态不再取"最后一条成员"——`aggregateToolDomainStatus` 对**全部成员**聚合一次（任一成员失败 → 轮级失败；否则任一成员在跑 → 轮级运行中；否则任一成员已取消 → 轮级已取消；否则完成），与成员顺序无关（`[success, error]` 与 `[error, success]` 得到同一轮级状态）。轮级容器**不承载成员状态类**（`is-error` / `is-success` / `is-running` / `is-cancelled`），只用域级专用类名 `tool-domain-has-error` 等，加上 `data-tool-domain-phase` / `data-tool-domain-failures` / `data-tool-domain-running` / `data-tool-domain-count` 表达——父域的 class 因此不会命中成员节点（`styles.css` 的失败染色是后代选择器），展开区里**成功的子条目不会被染红**；失败与运行态只落在各自那一条成员行上，折叠摘要用纯文本角标给出计数（如「失败 1/3」）。 |
| `dist/tool-permission-icon.js` | 工具图标判据的**前端消费面**（纯模块）：`setToolPermissionGroups` 在快照到达时收一份「工具名 → 权限组」目录（app.js 的 onSnapshot 接缝，进程级、幂等），`toolPermissionIcon(name)` 按名查组、按组查图标键；组词表 = contract/dto 权限组，判据唯一在后端权限路由组表，本模块不复制任何名字判断，未分封/缺失一律回退 terminal。 |
| `dist/interaction-card.js` | **对话区门禁卡（权限卡 / 询问卡 / 阻塞卡）的唯一渲染入口**（纯模块，零 DOM）。2026-12-18 极简化：默认视野只剩三行——标题行（工具名 + 动作类型 + 风险徽标）、关键信息行（≤2 条：命令 / 路径 / 主机；询问卡取问题本身）、操作行（落在 `#interaction-options`，由 app.js 渲染，审批语义未动）。十字段证据面（四问 / 影响面档位 / 依据 / 代价 / 到期 / 幂等键 / 执行面）**下沉**进 `<details>` 折叠详情（一个字段都没删；`approvalCardRows` / `approvalCardLines` / `approvalCardFooter` 仍是唯一投影，日志与界面同源）。动作类型只看提案自己的触面词表（`GATE_ACTION_TYPES`：commands→执行命令 / paths→文件操作 / hosts→连接主机，无触面→人工确认），不按工具名猜、不新造审批语义；图标只走 `icon-registry.js` 已注册语义名，风险标签复用 `interaction-risk.js`。提案缺席显式写「本卡没有提案」，绝不编卡。门禁：`gate-card-minimal.test.mjs`（三行结构 / 关键信息上限 / 三类卡同构 / 宽度口径 / 可访问名称）。 |

生产 split 形态由 hub-owned tray 提供常驻入口：`打开 Seelex 窗口`、`关闭当前 GUI`、
`收掉全部会话宿主` 与 `完全关闭 Seelex`。GUI 收到 `SEELEX_HUB_OWNS_TRAY=1` 后
不创建第二个 systray，关窗即结束该 frontend，hub/sessiond 继续运行。单独启动
GUI 时仍保留原有 systray 语义：`关闭当前前端` 只终止自己；`全局退出` 依次关闭
全部 sessiond、全部 frontend，最后关闭 hub。Windows、Linux 与 macOS 共用这些
协议动作，不按进程名复制第二套业务。
| `dist/tool-presenters.js` | 主对话工具语义 presenter registry。presenter 只返回 `{title, summary, stats, details, checklist, preview}` 等纯数据，由 `components.js` 统一 escape 与渲染。内置 `get_time`、Todo 状态/生命周期、`task_add`、`read_file`、`grep_search`、`glob`、`bash` / `bash_bg` 结构化执行信封，以及 `read_batch` / `job_*` / `subagents_*` / `subagents_dispatch` 作业视图；作业句柄、状态、摘要进入语义视图，原始 JSON 只留在轨迹。未注册工具保留通用 IN/OUT；历史脏快照中缺少 tool 身份的 `tool_output` 只显示“工具结果缺少关联身份”错误卡，不得把 payload 当消息正文。 |
| `dist/html-embed.js` | 会话内 HTML 渲染块：`seelex-html`（别名 `html-preview`）围栏 → **沙箱 iframe**（`sandbox="allow-scripts"`，**无 `allow-same-origin`**）+ srcdoc 内嵌 CSP（`default-src 'none'`、断网、仅 data: 图片）+ 源码压缩；`title=`/`height=` 参数，高度钳制 120–640px；`interactive=1` 表示这一块自愿驱动会话（说明牌同步显示）。**跨帧动作协议**住在这里（标签、`data-seelex-action`/`data-seelex-payload`、动作表、注入脚本）；**换肤接收端**也在这里（`applyTheme`：只认父窗口、只写 `--sx-*`、二次校验名字与值）。**颜色不写死**（2026-10-29）：块内只有一组 `--sx-*` token，缺省深色 + `prefers-color-scheme: light` 兜底，真值由 `embed-theme.js` 推进来；另有一层**内置组件**（`article`/`button`/`table`/`progress`/`details`/`code`/`mark` + `.sx-card`/`.sx-btn`/`.sx-chip`/`.sx-row`/`.sx-stack`/`.sx-meter`），全部装在 `:where()` 里（特异性 0，作者样式永远优先）。零 import，测试按 data: URL 内联它。普通 ```html 仍是源码块。**另一条读者**（F-7）：文件预览的 HTML 只读态复用同一套沙箱口径（`buildHtmlPreviewDocument` / `renderSandboxFrame`，**不带跨帧桥**——预览一份磁盘上的 HTML 不该能驱动会话；也因此没有换肤通道，只有 `prefers-color-scheme` 兜底）。**资源内联辅助**（2026-12-03）：`extractHtmlResources` / `resolvePreviewResourcePath` / `buildStyleReplacement` / `buildScriptReplacement` / `applyHtmlResourceReplacements` 只做文本层的引用发现、相对路径解析与标签替换（纯函数，离线单测），读取与预算由 `file-preview.assembleHtmlPreviewResources` 决定；内联内容仍只进 srcdoc，`</style` / `</script` 会被转义防止提前闭合。 |
| `dist/embed-bridge.js` | 会话内 HTML 渲染块的**动作通道宿主侧判据**（iframe → 宿主 · postMessage）：解析 → 动作白名单（`ask-agent` / `fill-composer` / `copy-text` / `open-source`）→ 载荷上限 → 块级自愿（driving 动作要求围栏 `interactive=1`）→ 限流与同正文去重（**每个**白名单动作都过同一份限流器，非 driving 动作不豁免；没接限流器一律 fail-closed）。身份按 **`event.source`** 比对（沙箱 iframe 是 opaque origin，`event.origin` 恒为 `"null"`，按 origin 判等于不判）；有后果的动作还要求块内 1.5s 内的**真实手势**（帧内脚本按 `event.isTrusted` 记时，`onload`/timer 自动重放被丢）。落点在 `app.js`：复制 / 写输入框（不发送）/ 经 `submitComposerInput` 发一条请求（composer 提交链，与回车**同一个函数入口**：会话归属、运行中进编辑队列、在途锁、乐观行、回执对账、sigil 路由一致）/ 展开该块源码。`hasPageGestureProof` 是内置浏览器页 driving 动作的宿主侧手势证明（见 `dist/page-web.js`）。纯函数，含 `embed-bridge.test.mjs`。 |
| `dist/page-web.js` | 右栏**内置浏览器**页（`web:<url>`）：在副页 `<iframe src>` 里打开 http(s) 页面 / 技能起的本地服务，sandbox 固定 `allow-scripts allow-same-origin allow-forms allow-popups`，`referrerpolicy=no-referrer`。URL 白名单 `normalizeWebUrl` **排除宿主自身源**（宿主 `location.origin`，可注入）：网页与宿主同源即可够到 `parent.document` 与 Wails bridge。动作桥复用 `embed-bridge.js`：消息须 `event.source` 为本页 iframe 且 `event.origin` 等于被打开 URL 的源；driving 动作另需宿主侧手势证明 `hasPageGestureProof`（浏览器 `navigator.userActivation.isActive` 读数，且宿主自身 5s 内没有真实手势），`onload` / 定时器自动发的消息被丢弃——页面必须在点击 / 按键处理函数内发。落点由 `app.js` 的 `openWebPage` 注入（`applyEmbedAction(decision, null)`）。含 `page-web.test.mjs`、`web-action-bridge.test.mjs`。 |
| `dist/theme.js` | 换肤加载层（**两轴**：深浅 × 皮肤）：读 `themes/manifest.json` → 归一化 → 切 `<html data-theme>`（深浅）与皮肤 `<link>`（品牌）；id 限 `[a-z0-9-]`、路径只允许 `themes/<id>.css`（防路径逃逸）；皮肤记 `localStorage["seelex.skin"]`、深浅记 `localStorage["seelex.mode"]`，`app.js` 的 `renderThemePicker` 为 4 套皮肤渲染微缩工作台预览卡片并随浅/深实时刷新。 |
| `dist/themes/` | 内置皮肤包 + `manifest.json`（schema 2：`skins[]` + `modes[]`，默认 `glass`）：皮肤只覆盖**品牌 token**（主信号 + 阴影墨色 + 环境渐变），中性基座由深浅在 `styles.css` 提供（契约与 token 清单见 `themes/README.md`），皮肤不写选择器、不用 `!important`、不引远程资源。 |
| `dist/wallpaper.js` | 自定义背景与动图舞台控制器（`createWallpaperController`）：仅接受本地魔数校验后的二进制 Blob（IndexedDB + 受控 `objectURL`）或同源 `assets/wallpapers/`，严禁外链与 SVG/script；在 `index.html` 的 `.wallpaper-stage` 与 `app.js` 外观工作台提供模糊度（0–24px）、遮罩浓度（0–0.85）、面板透光度（0.45–0.96）与 `cover`/`contain` 填充控制；复用 `motion.js` 的唯一 `prefersReducedMotion()`（减弱动效时冻结动图首帧、暂停视频）与 `visibilitychange` 后台暂停；启用自定义背景时协同 `SetWindowAppearance` 保持前景清晰可读，并在 `pagehide` 时释放 `objectURL`。 |
| `preview/skin-v3-preview.html` | 离线可双击打开的 v3 外观静态预览台：含真实比例左导航、侧栏会话行、主对话区（含代码块语法高亮）、浮岛、胶囊与 Composer；支持一键切换 4 套皮肤 × 浅/深模式、体验内置动态流光与本地 GIF/视频上传，以及 4× 放大检视抹茶提拉米苏微粒肌理与深绿同色系阴影。 |
| `dist/vendor/` | 第三方资源落盘区（无 CDN、随包嵌入）：`pico.min.css` 组件库、`marked`、`highlight.js`、`DOMPurify`、`PDF.js`、`mermaid/`（markdown ```mermaid 围栏的图表渲染，约 3.3MB，懒加载）、`xterm/`（终端仿真器 + 容器自适应插件，见 `vendor/xterm/README.md`）。版本与许可登记、按需加载通道见 `vendor/README.md`。 |
| `dist/plan-dsl.js` | Plan JSON DSL 归一化、DAG → 树状布局（节点详情页数据面）、节点详情页内容。树轨事实是 `treeIsLast`/`treeAncestors`（末子标记 + 各层祖先是否续行），由 `tree-fork.treeRowAttrs` 画成缩进轨；子代理树同一套。 |
| `dist/role-session-view.js` | **角色会话只读观察面**（团队看板在编行「当前会话」chip 的落点）：从原 `agent-team-view.js`（**已删除**：2026-10-12 J-1a）**切出来的那一半**——Agent Team 面板本体已于 2026-10-12（J-1a，用户裁决：`@<团队>` 手动召唤直接删除）整块退场，只读的这一面随渲染件搬到本文件（面板的完整旧行文留 git 历史）。数据源 `Bridge.AgentTeamRoleSnapshot`（`dto.RoleSnapshot`，后端保留且不改名）；导出 `roleDisplayName` / `normalizeRoleSession` / `renderRoleSessionSwitcher` / `renderRoleSessionDetail` / `renderRoleLiveTools` / `renderRoleRecordTable`（纯渲染，不写状态）。入口与判定在团队看板一侧：`team-board-view.js` 写 `data-team-role-open` / `data-team-role-session` 钩子，`app.js` 的 `bindTeamBoardActions` 绑委托 → `openRoleSessionDetail`；「切员工」名册来自 `runtime.teamwork_board` 的 `members[]`（`roleSessionTargets`，不在前端另编一份名册）。用例见 `role-session-view.test.mjs` / `role-session-refresh.test.mjs`。 |
| `dist/team-board-view.js` | 团队看板纯渲染件（2026-11-07 注意力分层口径：工作台只看图标/颜色/名字，小字进悬停与详情页）：左侧里程碑/工作项表 + 右侧**依赖槽位甘特图**（一格恒等于一层依赖，不使用 execution time 或伪造工期）。**任务条 = 表格单元本身**：plot 自身是网格，条按 `--slot` 占列、`height:100%` 铺满整格，填色与描边直接长在单元格上（不再单独浮一块胶囊）；条内零文字零图标，状态由描边/填充/虚实表达（done 实心、running/review 描边+浅底、failed 加粗、pending 虚线），条体恒为不透明（`opacity: 1`，状态不借透明度表达）；三档派生色（底 30% + 填充 64%，描边 90%）只在 `TEAM_BOARD_CSS` 的一处算式里给值，对比度由 `team-board-view.test.mjs` 读 token 现算；进度填充只吃真实分数（`itemProgress`：done=1 / pending=0 / 其余状态无分数即不填、不写百分数）。里程碑抬头 = 状态图标 + 名字 + 依赖徽标（个数）+ 进度环 + `done/total`，id/deps 文字/内容摘要进 data-tip 与详情页；刻度尺只剩数字 + info 悬停。**成员排是 3×2 网格翻页**（一页 `TEAM_ROSTER_PAGE_SIZE`=6 位，多于一页出页脚 ‹ n/m ›，横向 scroll-snap，`data-team-queue-goto` 由 `app.js` 的 `bindTeamBoardActions` 委托接管，页码记在 `data-page` 上、渲染件保持无状态）；行内只剩 identicon 头像（算法见 `identicon.js`，不改）+ 状态点 + 队列徽标，Agent 与 Human 同一套行（类型判据只有 `role === "user"`）。动态是**时间线**（图标 + 谁/动作/对象 + 时间/详情），对象可点进工作项或里程碑详情页。锁、状态、成员、审计等入口通过 `components.js` 的 `materialIcon()`/`icon()` 使用离线路径子集，不以 emoji 充当图标。样式仍只由本文件导出的 `TEAM_BOARD_CSS` 提供；静态原型与自证读数见 `team-board-preview.html`。 |
| `dist/identicon.js` | **稳定身份几何头像**（Agent / Human / Project / Runtime 共用一套算法）：`seed = SHA256("<namespace>:<entityID>")`，摘要按固定偏移取 5×5 中心对称网格位、形状（square / circle / diamond / triangle / roundrect）、旋转与两个身份色槽；**无随机数、不读 Session ID、不请求外部服务**，同一身份永远同一图案。输出内联 SVG，颜色走 `style="fill: var(--role-N, …)"`，因此深浅主题由 token 映射完成。导出 `sha256Hex` / `identiconDigest` / `identiconModel` / `identiconPath` / `renderAvatar` / `normalizeSize`；带输入校验（空 ID、控制字符、非法 namespace 直接抛错）、尺寸夹取与有界缓存。调用方是 `team-board-view.js` 的成员行与详情页（24 / 28 / 32 / 40 四档）。用例见 `identicon.test.mjs`（含与 `node:crypto` 的逐字节交叉校验、命名空间隔离、对称性与唯一率）。 |
| `dist/agent-team-retirement.test.mjs` | **Agent Team 退场守卫**（2026-10-12 J-1a）：退场最容易留下的不是报错而是**半条通道**（少了监听器的入口、作废不存在的缓存、指回已删模块的 import）。这里把"退场后的形状"钉成断言——退场资产不再存在、`app.js` 只许剩 `AgentTeamRoleSnapshot` 两处调用、`index.html` 无 `#team-section`、空态/placeholder 不再提「`@` 手动召唤团队」；同时钉住**保留面**：团队看板（`#team-board-section` + `runtime.teamwork_board`）与角色会话只读观察面原样在场。 |
| `dist/agent-team-css-retirement.test.mjs` | **退场样式回流闸**（2026-10-12 J-1a / wi-j1a-css）：面板删面后，`styles.css` 里那批面板选择器成了**永远匹配不到**的死规则（DOM 已不存在），本条目按"存活侧引用数 0"（`dist/**.js` / `index.html` / `dist/themes/*.css`）逐条证明后整块摘除，并用这个文件把"已退场前缀"钉成 **0 命中**（按**选择器里的类名 token** 匹配前缀，不做整文件子串匹配——`team-board-*` 是活体、`scheduled-*` 不是 `schedule-*`），覆盖基础段 / hover / `:focus-visible` / `[hidden]` / `@media` 与 `reduced-motion`；**同时钉住脚本侧不许让类名复活**，以及保留面：`team-board-*`（`team-board-view.js` 自带 `TEAM_BOARD_CSS`）、角色会话读面仍在用的 `team-block` / `team-floor-chip` / `team-member-name` / `team-view`、看板表格件 `team-table` / `team-kv*`。 |
| `dist/dist-module-reachability.test.mjs` | **dist 模块可达性结构门禁（D11，2026-12-12）**：孤儿模块（文件还在、自测还绿、但没有任何入口沿导入链走到它）不会被 `node --check`、单元测试或 `app-imports-resolved.test.mjs` 发现。本门禁从 `dist` 下 HTML 的入口（`<script src>` 与内联模块脚本的导入）出发，沿静态 `import` / 副作用 `import` / `export … from` / 动态 `import()` 求可达集，断言每个第一方 `.js` 模块都可达（`vendor/` 是按 URL 加载的第三方脚本，不在范围；`*.test.mjs` 不是运行时模块）。**判据只认导入语句**：注释、字符串或文档里的模块名不算消费。带两条阴性对照（临时目录里的造出来的一份 dist：被提到但没被导入、只有测试在导入的模块必须被点名；入口引用不存在的脚本必须报错）。2026-12-12 首跑点名 9 个孤儿：`explorer-pages.js` / `endpoint-quota.js` / `subagent-panel.js`（右栏页面体系落地后被替换）、`history-search.js` / `read-sources.js` / `todo-view.js` / `trace-view.js` / `virtual-list.js`（从未接线），均已删除。 |
| `dist/css-constitution-gates.mjs` | **CSS 宪法判据的共享核（D12，2026-12-12）**：宪法里针对 CSS 文本的判据原先在各 `*.test.mjs` 里各抄一份 `cssRules` 解析器、只读 `styles.css`，于是页面模块用模块级常量（`*_CSS` / `*_STYLES`）内联注入的样式整体落在扫描范围之外。本模块只有两件事：`cssRules` / `px` / `marginSides` 与六条 CSS 判据（单侧厚 margin、圆角纯黑、布局属性动画、非 token 动效、keyframe 布局动画）的唯一实现，加上样式源采集 `allCssSheets`（styles.css 之外，从每个非测试 `.js` 里按绑定名与模板/数组/拼接字面量折出内联样式）。`judgeAll` 与 `judgeHardcodedRadii` 只判内联样式（styles.css 仍由 `style-baseline` / `shape-spacing` / `motion-contract` / `theme` 专管），基线是**精确值**、只许收缩；写了却不注入的样式绑定进 `ORPHAN_STYLE_BASELINE` 最小台账（当前 `CONTEXT_USAGE_CSS` / `TELEMETRY_PANEL_CSS`，写明理由与删除里程碑）。既有 `style-baseline` / `shape-spacing` / `components` / `motion-contract` / `text-button-chrome` / `user-message-bubble` 的本地 `cssRules` / `px` / `marginSides` 已删除、改为从这里导入。判据用例：`inline-styles-constitution.test.mjs`。 |
| `dist/inline-styles-constitution.test.mjs` | **内联样式宪法门禁（D12，2026-12-12）**：把所有样式源（styles.css 与各模块内联 `*_CSS`）一次性过 `css-constitution-gates.mjs` 的同一套判据；另断言提取器覆盖全部页面模块样式常量、阴性对照（违规内联样式被点名、写了不注入的绑定被点名为孤儿）、待接线台账只放过它自己列出的条目且条目失效会红、基线键必须指向真实样式表。 |
| `dist/work-table.js` | 工作表格的**归一化与状态词表**（阶段/任务/描述/状态/Assignee/Dependency/附件、`workTableView`、`workTableSignatures`、`workItemStatusToken/Label`），以及对完整多维表格的纯渲染能力。GUI 右栏不再打开表格弹窗；`workbench-summary.js` 复用这里的归一化，不重写 kind/status 判据。 |
| `dist/workbench-summary.js` | 右侧工作台的内联摘要：Todo 是纯打点表；Task 与 Subagent 分成两节但共用“状态轨 + 目标 + 打点”的后台长任务语言。数据源仍是 `snapshot.runtime.work_table`，无内容时 Todo 明确显示「暂时没有 todo 项」；不保留入口按钮或表格弹窗。后台行认领人展示经 `assigneeDisplay`（2026-11-14）：`main:`/`subagent:` 前缀的会话 id 按 `sidebar.js` 的标题记忆解析为标题，解析不出退归属会话标题，都无回「未命名会话」——裸 session id 不再出现在工作台；`row.assignee`/`row.session_id` 数据键逐字不动，只改展示文案。 |
| `dist/tree-fork.js` | 树 / 分叉的统一渲染件（VS Code 观感，纯函数）。① `treeRowAttrs` 把「层级 + 是否末子 + 祖先是否续行」折算成树轨；② `layoutCommitGraph` 把 git parents 拓扑算成泳道；③ `sessionForkOrigin` 只从显式 `forked_from` 提取会话血缘，**不把 git parents 语义冒充 session 血缘**。像素几何只有一份（`railOffset`/`laneCenter`），CSS 只负责画，换肤只换 token。 |
| `dist/branch-origin.js` | 子会话顶部血缘条模型：输入 `session.forked_from` 与权威会话目录，父标题只做展示，返回入口始终使用 `parent_session_id`；非 fork 会话不生成任何猜测血缘。 |
| `dist/worktree-view.js` | 工作树视图（现为**资源页 `page-files` 的导航列**，旧「资源管理器」子页的「工作树」面板已退场）：数据源 `Bridge.WorkspaceTree(relPath, depth)` / `Bridge.WorkspaceFileCount()`（后端权威元数据，只含名称/路径/类型/大小/计数，不含文件内容）；目录行惰性展开（首次经 `loadDir` 拉子级并缓存）、直接文件计数 badge、截断提示；文件行是可点击按钮（`data-file-open`），点击经 `options.onOpenFile` 打开文件详情（资源页内由 `page-files.js` 分发 `seelex:open-file-preview`），同时 `draggable="true" data-file-drag="<工作区相对路径>"`——可以直接拖到聊天框/消息队列发出去（落点映射见 `dist/file-drop.js`）；层级连线交给 `tree-fork` 的树轨（不再是缩进 + 字符画），行点击用容器委托（展开/收起重绘不再逐行绑监听），全部文本 escape。搜索框与选中行属于资源页本身（`page-files.js`），本模块只渲染树。 |
| `dist/file-drop.js` | 档案夹 → 会话的拖放**纯映射**（拖拽载荷 → 工作区相对路径 → 排队正文 → 动作）：`normalizeDropPath`（只接受工作区内相对路径：绝对路径、`..`、超长一律丢弃）、`dropPaths`（自定义 mime → `text/plain` → 带路径字段的 `files`；**裸文件名不接受**——发出去只会让模型去读一个不存在的文件）、`fileQueueText`（渲染成一条可执行的读取指令）、`dropPlan`（草稿非空 → `insert` 只追加引用、不替用户发出去；草稿为空 → `queue` 走 composer 的普通提交路径，会话运行中由后端排进消息队列）。DOM 与 Bridge 调用留在 `app.js`（document 级委托：消息队列每次重绘都换 DOM） |
| `dist/file-reference.js` | **文件引进的唯一载体（J-1b）**：`@文件` / composer 的 `+` 加号 / 右栏工作树拖拽**三个入口产出同一条「工作区相对路径引用」**——**不是内容、不是字节**（正文里就是路径文本，agent 自己 `read_file` / `grep`）。三件事：① 路径判据**只有一份**（`normalizeFilePath` 原样转发 `file-drop.js` 的 `normalizeDropPath`，同一函数引用）；② 候选（`fileReferenceIndex` / `fileReferenceCandidates`：从已加载的工作区树条目里筛，目录在前、子串命中、有上限，纯函数不读盘）；③ **同一枚 chip**（`fileReferenceChipHTML`）的两种宿主——composer 草稿区（可 × 删除）与对话正文（可点开右栏详情）；外加两形态识别（`fileReferenceTokens`：`@路径` 与拖拽落的裸路径，判定保守——`@someone`、「and/or」不会被认成引用）与草稿操作（`applyFileReference` 整枚替换/光标插入、`removeFileReference` 摘一枚）。 |
| `dist/composer-metrics.js` | **输入框高度与它带动的 CSS 变量的唯一实现**（2026-12-04 性能专项）。`createComposerMetrics({prompt, composer, root})` 的 `sync()` 用一条判据覆盖原来散在 `app.js` 的两处写法：① textarea 撑到固定高度后 `scrollHeight` 读不出"内容变矮"，因此**只在正文变短时**先写 `height:auto` 再量；② 目标高度与上一次相同就不写；③ `--composer-h` 只在 `composer.offsetHeight` 真的变了时才写——它挂在 `documentElement` 上，每敲一个字重写一次等于让整页继承样式每键失效一次。`stats()` 给出 reads/writes/varWrites 供台架与用例计数（一次击键最多一次布局读、CSS 变量最多写一次）。判据与用例：`composer-metrics.test.mjs`；`app.js` 的 `resizePrompt` / `syncComposerMetrics` 只是它的薄包装。 |
| `dist/composer-encoding.js` | **File/Blob → base64 的转换移出主线程**（2026-12-04）。首选内联 Worker（Blob URL，`ArrayBuffer` 以 transfer 方式零拷贝过去，Worker 内分块 `String.fromCharCode` + `btoa`）；Worker 不可用（旧宿主 / CSP 禁 `blob:` / 创建失败 / 中途挂掉）时退回**分片让步**路径（每 32 KB 让出一次事件循环），两条路返回逐字相同的 base64。`lastMainThreadBlockMs()` 是诊断读数。实测（`gui/frontend/bench`，8.5 MB 图）：主线程占用 341–570 ms → **0.1 ms**，端到端 341–588 ms → 137 ms。`app.js` 的 `fileBase64` 只剩一行转发，旧的 32 KB `String.fromCharCode(...)` 循环已删除（第二份实现即漂移源，`composer-encoding.test.mjs` 用源码断言钉住）。 |
| `dist/image-viewer.js` | **应用内看图（不依赖主机文件路径）**（2026-12-04）。现场问题：粘贴截图后点缩略图必然报「打开图片失败：split 形态下这一格没有来源：媒体原图路径（MediaFilePath）｜port.ComposerMedia 未接线」——因为唯一看图路径要求渲染层拿到主机绝对路径，而 split 形态刻意不下发。判据：图片的**可查看性**只依赖"渲染层手里有没有可显示的字节引用"（输入框附件持 `blob:` objectURL，对话区随行图片由 `message-images.js` 注水成 `data:` URL）。`openImageViewer({src,name,alt,onOpenExternal,onExternalError})` 用 `index.html` 已有的 `.modal` / `.modal-card` 外观打开一张全图（Esc / 点遮罩关闭、焦点归还），"用系统查看器打开"降级为**次要动作**，宿主不支持时把原话交回 `onExternalError`（不假装成功）。`app.js` 两处图片点击（`data-message-image-open` / `data-attachment-open`）都先走它。用例：`image-viewer.test.mjs`（假 DOM + app.js 接线断言）。 |
| `dist/composer-attachments.js` | **输入框附件（图片 + 任意文件）的纯逻辑**（与上一条刻意分工：引用传路径文本、由 agent 自己读；附件传**字节**，图片由模型直接看、其它文件交给文档解析）。五件事：① 收不收——图片有自己的白名单（`ATTACHMENT_MIME_TYPES` png/jpeg/webp/gif/bmp、`ATTACHMENT_MAX_BYTES` = 5 MiB 与 `dto.ComposerImageMaxBytes` 对齐、`ATTACHMENT_LIMIT` = 8 张），**其余任何文件都归文档链且不按格式拒绝**（`documentIsDocument` 恒真；`documentReject` 只判空文件与硬线 `DOCUMENT_MAX_BYTES` = 100 MiB，超过软线 `DOCUMENT_SOFT_LIMIT_BYTES` = 32 MiB 由 `documentSizeNotice` 只提示）；② 叫什么（`attachmentName` / `documentName`：扩展名按 MIME 归一——截图粘贴常常没有名字，而"用系统默认查看器打开"靠扩展名挑程序；只有规范扩展名唯一的类型才改写，`main.go` 不会变成 `main.txt`）；③ 怎么排（`attachmentAdd` / `documentAdd` 按 ref 去重：同一张图粘贴两次不该让模型看两遍；`attachmentRemove` / `documentRemove`）；④ 怎么画（`attachmentChipHTML` 缩略图 + 移除钮、`documentChipHTML` 类型徽标 + 名称 + 大小、`attachmentStripHTML` / `documentStripHTML`、`attachmentThumbUrl` 用本地 objectURL）。**不打开的预览**：图只在输入框里显示，点缩略图才 `Bridge.OpenComposerImage` 交给系统默认查看器。DOM 与 Bridge 接线在 `app.js`（粘贴在 `#prompt`、投放挂在文件投放区、提交时把 ref 交给 `SubmitToSession` 后再清条；`accept="*"`）。 |
| `dist/message-images.js` | **用户消息随行图片的缩略图注水**（发送后"我发了哪张图"必须看得见）。消息里只留 ref（字节不进快照与 transcript），这一层负责把 ref 换成能显示的地址：`hydrateMessageImages(root)` 扫 `img[data-message-image]`，经应用层注入的 `registerMessageImageLoader` 打一次 RPC（`Bridge.ComposerImageData(session, ref)`）读回 base64，拼成 data URL 写进 `src`。**按 ref 缓存**（内容寻址，跨消息/跨重渲染都命中，`CACHE_LIMIT` = 24 条上限，避免长会话把 data URL 攒满内存）；在读的不重发，读不回来的打 `data-message-image-state="missing"` 占位（不画破图、不静默留空白）。点缩略图 → `Bridge.OpenComposerImage`（系统默认查看器）。DOM 注水调用点在 `conversation-view.js.render`（reconcile 之后），点击委托在 `app.js`。 |
| `dist/file-preview.js` | 文件预览控制器与纯函数（现为**资源页 `page-files` 的详情位**：`index.html` 既有的 `#code-split` 节点整体搬进页面详情格，节点身份与控制器绑定不变）：数据源 `Bridge.WorkspaceFileContent(relPath, limit)`（后端受控读取：containment/敏感过滤/上限/二进制探测，原始字节 base64 带回）；按扩展名分派渲染——markdown（marked→DOMPurify→highlight.js，其中 ```mermaid 围栏交 `mermaid-diagram.js` 渲染成图，见下）、**HTML（`.html/.htm`）=沙箱 iframe 页面**（F-7：只读态渲染为页面、点「编辑」才切源码；复用 `html-embed.js` 的 `renderSandboxFrame` 口径 —— srcdoc + `allow-scripts` 无 same-origin + CSP `default-src 'none'`；**不走** purify.sanitize + innerHTML，也不是代码块；同目录 css/js/图片由预览层读取后**内联**回 srcdoc——`assembleHtmlPreviewResources` 按 html 所在目录解析相对路径（远程/协议相对/根绝对/`..` 逃逸一律拒绝，工作区读取通道再兜一道），CSS→`<style>`、JS→`<script>`、图片→`data:` URL；单文件 1 MiB、合计 4 MiB、样式/脚本各 10 / 图片 12 的数量上限，未能内联的条目在说明牌里逐条写明、不静默；没有读取面（如「提交内文件内容」）时退回"仅结构 + 内联样式"的边界说明）、代码/文本（highlight.js 高亮或纯文本）、PDF（PDF.js canvas 分页）、图片（blob `<img>`）、office（docx/xlsx/pptx 及旧格式 **不内嵌渲染**：面板只给「用 Office 打开」外部动作，经桥面 `Bridge.OpenWorkspaceFile` 与 `plugins/office` 的打开脚本起可见窗口；无套件时显式报错并给安装指引）；组件全部本地 vendor（`dist/vendor/`，随 embed 离线打包）；文本永不直接 innerHTML，markdown 输出先 DOMPurify 消毒。**代码高亮是 token 级的**：`styles.css` 的 `.file-preview-content` 段就地声明一份 `--code-*` 映射，逐条给 `.hljs-keyword`/`.hljs-string`/`.hljs-comment` 等 token 配色，颜色只由中性基座 token 与皮肤主信号（`--accent`/`--accent-strong`）派生——六套皮肤 × 深浅两轴自动跟随，文件预览代码块与 markdown 代码块共用这一份。抽屉是**多文件详情容器**：每个打开的文件一枚 chip（`renderPreviewTabsHTML`）+ 一个独立面板（切换只切显隐，不重读、不丢滚动位置）；抽屉**头部就是 chip 标签条本身**（无独立标题 / 元信息行——「文件详情 · path · size」那行已删，文件身份由 chip 承担，动作按钮贴右）；纯函数 `previewTabLabel`/`normalizePreviewTab`/`openPreviewTab`/`closePreviewTab` 给出标签生命周期（打开去重、关闭切邻居、关闭不同项保持当前激活）；最后一个 chip 关闭（容器为空）回调 `onEmpty` → 抽屉收起、资源页详情位回到空态提示（导航列占满）。**编辑面**（`canEditPreview` / `decodeEditableText` / `serializeEditableText` / `editDirty` / `baselineDriftNotice`）：只有文本类、二进制探测为真且未被截断的读取才给编辑入口（`EDITABLE_PREVIEW_KINDS` = code / text / markdown / **html**——html 只读是页面、编辑是源码；非 UTF-8 的文件不给——保存会静默改掉它的编码）；**只有 Ctrl+S（或动作条「保存」）才落盘**，落盘按原文件的 EOL / BOM 还原，随后按同一路径**读回实际文件**并把编辑器基线换成读回的那一份（外部并发改动被点名而不是被掩盖）；退出编辑 / 关闭 chip / 收起抽屉前先过脏守卫（保存 / 不保存 / 取消，chip 上以 ● 标未保存），取消与保存失败都原样保留缓冲。**chip 条溢出**（J-2）：`PREVIEW_CHIP_VISIBLE_LIMIT`（=5）枚以外折叠成一枚「还有 N 个」可展开入口（选项 `expanded` 全展开并给「收起」），当前显示的详情若落在折叠区会被换进可见区（"正在看的文件"在条上必有一席）；控制器另有 `openDeferred`（批量开 chip、只第一枚成为当前显示、其余不读盘的懒加载）+ `editing()`（是否有面板正在编辑，J-2 的 apply 路径据此不抢视线）。 |
| `dist/review-request.js` | **agent 驱动打开待审阅文件（J-2）的前端纯逻辑**：解析快照顶层键 `review_request`（契约 `contract/dto/review_request.go` / `docs/gui/schemas/session-snapshot.schema.json`——会话作用域的可重放请求，不是一次性事件），判定"新的一次召唤 / 同一份快照的补放 / 用户正在编辑"（`decideReviewApply`，返回 apply/reason/key），并把清单映射成抽屉条目（`reviewRequestEntries`：只带 path(+note)，内容仍走既有 `Bridge.WorkspaceFileContent`，**没有绕过任何边界的第二条读面**）。`MAX_REVIEW_FILES_PER_REQUEST`（=10）只作 chip 条的宽度预算基准，不做前端二次硬门（超限由后端显式拒绝）。`app.js` 的 `applyReviewRequest` 是它的消费方（在快照渲染路径上幂等补放；取舍见 §7.2——不切子页、不抢当前文件、编辑中整轮不抢）。 |
| `dist/mermaid-diagram.js` | markdown 里 ```mermaid 围栏的图表渲染（与 `markdown.js` 的围栏容器约定对齐：`.mermaid-diagram[data-mermaid-diagram]` + `.mermaid-canvas[data-mermaid-canvas]` + `pre.mermaid-source > code.language-mermaid`）：`hydrateMermaid(root)` 把容器渲染成图——库体经既有懒加载通道 `vendor-loader.js: ensureVendorScript` 注入本地 `vendor/mermaid/mermaid.min.js`（UMD 单文件、离线、无 CDN、无动态 chunk），`securityLevel: "strict"`，产出的 SVG **再经 DOMPurify 的 SVG 白名单**（`USE_PROFILES: {svg, svgFilters}`）放行后才写进画布。**任何失败都不抛错**：库缺席 / 超时 / 渲染抛错 / 净化器缺席 / 空源码，一律保留源码代码块并标 `data-mermaid-state="failed"`（不白屏）；已处理的容器不重复渲染。 |
| `dist/git-log-view.js` | 提交列表 / 提交详情渲染件（现由 **Git 页 `page-git.js`** 消费；旧「资源管理器」子页的「提交记录」面板已退场）：**三层**——提交列表（数据源 `Bridge.WorkspaceGitLog(limit)`：后端权威只读元数据，按 `--topo-order` 的提交行 + 每个提交的 `parents` 父 hash，不含 diff/文件内容；`tree-fork.layoutCommitGraph` 按 parents 算泳道，逐行 SVG 画直线/合并曲线 + 提交点；短 hash 点击复制完整 hash）→ 提交详情（`Bridge.WorkspaceGitCommitDetail(hash, limit)`：状态字母/中文标签/路径/重命名原路径/±行数，删除的行不可下钻）→ 文件内容（`Bridge.WorkspaceGitCommitFileContent(hash, path, limit)`：该文件在那个提交时的内容，字节来自 git 对象库，只读）。Git 页把提交行点击路由为 `commit:<hash>` 详情子页、工作区更改行路由为 `file:<path>` 详情子页；返回键逐层退回、迟到结果按代次丢弃、根刷新不离开已打开的提交；正文渲染复用 `file-preview.renderReadOnlyContent`；全部文本 escape。 |
| `dist/terminal-panel.js` | **右栏终端页的终端逻辑唯一实现**（VS Code 式）：纯函数（`clampTerminalHeight`/`normalizeTerminalState`/`terminalTabItems`/`nextActiveTerminal`/`decodeBase64Bytes`/`encodeBase64Bytes`/`terminalEventOf`）与 DOM 控制器 `createTerminalPanel` 同文件。终端的**权威状态在后端**（`Bridge.TerminalOpen/Write/Resize/Close/List`），前端只持有活动标签/收起态与 xterm 实例；页面归属由 `page-terminal.js` 搬节点（terminal 是第七个内置页），控制器通过 `reveal` / `dismiss` / `isActive` 回调跟随页面。多开标签（同名 shell 编号、退出划线、行尾 ✕）、`` Ctrl+` `` 切到右栏终端页、`` Ctrl+Shift+` `` 新建；输出走独立事件名 `seelex:terminal`（不进 `seelex:event` 的 seq 水位，`TerminalOpen` 返回前到达的输出按 id 暂存后补投）；尺寸唯一来自 xterm `fit()` 的 cols/rows（`onResize` → `TerminalResize`）；**量测只在可见容器里有效**——xterm 只在 `open()` 那一刻量字符格且此后不自愈，隐藏容器里 `fit` 静默失效（`proposeDimensions` 对 0×0 直接 return），终端会停在出厂默认 80×24 并在面板底部留出一条空白带。因此控制器先把页面亮出来（页面模式下 `startTerminal` 在建实例**之前** `reveal()`，`starting` 计数挡住 reveal→`open()` 回路的重入）、视图先按 `is-active` 显示（`openTerminal` 里 `term.open` 前加点亮，登记后仍由 `applyVisibility` 统一收敛），再 `term.open`+`fit`（2026-11-07 底部空白带回归修复，时序契约见 `terminal-panel-controller.test.mjs`）。终端不属于会话：切换会话/历史分页都不触碰它。xterm 的配色只在创建时从 token 取一次，换肤后由 `refreshTheme()` 把最新 token 套回全部已开终端。控制器级契约测试见 `terminal-panel-controller.test.mjs`，右栏归属见 `terminal-right-dock.test.mjs`。 |
| `dist/scheduled-tasks-view.js` | 定时/周期任务面板渲染（数据源 `runtime.scheduled_tasks` / `runtime.scheduled_commands` 权威投影）。 |
| `dist/markdown.js` | 安全 Markdown、think block 和 URL 过滤。代码围栏与文件预览共用导出的 `highlightCodeHTML`：按语言调用本地 highlight.js，未知语言走自动识别，库缺席或高亮异常时回退为已转义纯文本；块底由 `styles.css` 统一为灰色、`--r-md` 圆角，token 色同时覆盖 `.message-body` 与 `.file-preview-content`。 |
| `dist/knob-slider.js` | composer 运行参数拉条的**唯一**滑杆实现（拖动只预览 / 松手提交一次 / pending 守护 / 采纳后端返回的生效值 / 失败回滚到权威值 / 快照覆盖 / 运行中上锁）；三条差异只由停位表与 `data-*` 参数表达。 |
| `dist/composer-knobs.js` | composer 两条**独立**运行参数拉条的停位表与装配：推理强度（`low/medium/high/max` 四档）与循环次数（`1..9999`，步长恒为 1）；各改一项，互不影响。权限判定与这两个运行参数无关（权限唯一收敛在 `defaultpolicy.Judge`）。 |
| `dist/release-window.js` | **会话驻留窗口**的取值面（设置页「会话驻留」段）：`1..16` 的选项表 + 文案 + `normalizeReleaseWindow`（把不可信读数判成 `null`——区分"后端说了个数"与"这格没有权威读数"，不兜底成默认值）。边界与后端 `backend/limit` 的 `SessionReleaseWindowMin/Max` 同值，由 `settings-release-window.test.mjs` 逐值对账；DOM 与 `Bridge.SessionReleaseWindow` / `SetSessionReleaseWindow` 接线在 `app.js`。 |
| `dist/account-admin.js` | **角色下账户**的判据层（纯函数，DOM/`Bridge` 接线在 `app.js`）：`accountDraftFromForm`（新增草稿；必填缺一不提交，可选字段留空即不发送）、`formatBalanceInfo`/`balanceReadingText`（余额读数 → 文案；「不可用」与「查不到」分开）。完整增改表单在二级弹窗 `#account-add-modal`，删除有独立确认弹窗；详情走 `AccountDetails`，更新走 `AccountUpdate`（API Key 留空保留原密钥），删除走 `DeleteAccount`。快照只携带 `api_key_set`，密钥明文不进入前端。 |
| `dist/protocol.js` | protocol version 校验、conversation window 和递归 Plan 增量 reducer；不判定事件所属会话（归属由 application 在投递端过滤）。`message.added(user)` 收编临时 `turn:<turn_id>:user` 走**单一身份源优先级链**（M2）：载荷 `turn_id`（新宿主与信封同值）在场即短路——每轮权威行只清自己那一轮的临时行，跨轮交错不会误删下一轮的队列临时行；载荷缺席（旧宿主）才沿信封 `request_id` → `chat.request_id` 兜底（晋升窗口里信封漂移时只有 `chat.request_id` 还认得临时行）。收编只按轮次身份，不按用户正文猜。持久行 upsert 按 `event_seq` 有序插入（M3）：迟到的 tool 事件（重放/补投/跨批迟到）回到它的 seq 位置，不许追加到更晚的行后面——那是"先跑的工具出现在最终回复之后"的直接来源；临时行（`turn:*` / `client:*`，无持久序号）保持贴尾。`error` 事件（contract `EventError`，载荷 `{message}`，2026-11-13 QA 发现 4b）按 `team.changed` 同口径**透传 kind**（在 `INCREMENTAL_KINDS` 里、reducer 不改快照）：权威失败状态已由它前面的 `chat.changed`（整份 ChatState 含 `error` 字段）带到，事件本体是"弹一次性提示"的通知，不打穿成整份重拉。 |
| `dist/snapshot-shape.js` | 快照分型的字段归属契约（G3）：SessionRuntime/ProcessRuntime/顶层键所有权表、`splitRuntime`/`classifySnapshot`/`assertTypedShape`/`processContextOf` 纯函数。桌面仍收联合 Snapshot 时按表区分会话与进程字段；会话/进程制品到达后做泄漏校验（INV-G1 前端镜像）。另含「按会话身份认会话事实」的入口 `isDraftSession`/`stripDraftSessionFacts`：草稿会话（新建会话 / 卸载后就地新建）结构上没有任务面与已读文件，若宿主镜像还带着上一个会话的 `task`（压缩记录 `context_compactions` 挂在它上面）/`read_files`，在快照入口就地把它们去掉——用户口径「上下文压缩总是污染前端、在新开会话时带到新建会话」的渲染层闸门（`client-state.test.mjs` 钉住 `client.current()` 与 `onSnapshot` 拿到同一份已归一快照）。 |
| `dist/sidebar.js` | 左栏纯显示工具：重名消歧编号（渲染期派生）。标题截断已删除——会话条目改成「标题段 + ⋯ 段」后由 CSS 省略号按栏宽截断，完整标题 + 时间 + token 走共享提示气泡（数据层砍字会让同前缀会话无法区分）。会话置顶/别名**不再**存 `localStorage` —— 它们属于会话展示元数据，由后端持久化并随快照 `session.meta` 下发，写入经 `Bridge.SetSessionMeta(sessionID, pinned, alias, sortOrder)`。**会话身份展示判据唯一份**（2026-11-14）：`sessionDisplayTitle(session, cachedTitle)`（别名 > 行名 > 标题记忆 > 「未命名会话」，逐级 trim）与标题记忆（`rememberSessionTitle`/`sessionTitleFromMemory`/`rememberSessionFacts`，有界 FIFO 300，空 id/空标题不入）都在这里——侧栏 `sessionRow`、状态面板「会话」行、删除确认框、工作台认领人展示全部委托这一份（`data-session` 等操作键保持 id，只改展示文案）。缓存补的窗口是"同进程内新建、索引行标题尚空"的会话切走后不回退；hub 冷启动 reindex 已从转录重建标题（boot/hubapp）。回归钉子：`session-title-display.test.mjs`（12 用例）+ `session-title-fallback.test.mjs`。 |
| `dist/session-list-filter.js` | **会话列表客户端过滤的唯一判据**（2026-12-12 B8-1/E11）：hub 的 `session.list` 保留下级会话行（`is_subsession=true`，B4 已反转服务端过滤），`sessionListRows(sessions)` 剔除这些行，`app.js` 的 `renderSessions` 入口只调用一次。只认 `is_subsession === true`（字段缺失/字符串/假值按顶层，旧 hub 兼容），`pending` 行照常保留（它是名下有在跑下级的上级，状态点显示「等待中」）。与 `tui/sidebar.go` 的 `sessionRowVisible` 语义同一张输入/输出表（跨语言各自一份）；回归钉子：`session-list-filter.test.mjs`。 |
| `dist/agent-tree-source.js` | **代理树数据源与里程碑分组的唯一判据**（2026-12-12 B8-2/D23）：输入 hub `execution.subagent_list` 回执（快照运行投影 `runtime.subagent_lists`，每会话一份 `{session_id, subsessions}`）与权威会话目录（`sessions`），输出会话层 + 里程碑层的树。条目 `milestone_id` 非空挂到该里程碑节点，为空直接挂上级会话；同一子会话按 `sub_id/session_id` 去重；里程碑状态按名下下级汇总。消费点（`agent-tree.js` / `subagent-graph.js` / `page-subagent.js` / `page-status.js` / `right-overview.js` / `activity-status.js` / `app.js`）只取本模块输出，不再各自遍历一棵树；计数与活跃判定也只有这一份（`countAgentTreeSessions` / `collectActiveAgentTreeSessions`）。旧进程内内存树键已在前端归零；回归钉子：`agent-tree-source.test.mjs`。 |
| `dist/right-pages.js` | **右栏页面体系的唯一注册表 / 路由 / 页签栏 / 起始引导 / 让位**：页面清单只写在这里（`BUILTIN_PAGES`：status / workbench / files / git / subagent / settings / terminal，各带标题、图标与 `Ctrl+1…7` 快捷键），浮岛直达、`Ctrl+数字`、页签栏与起始引导都从这一份解析。对外契约：`mount(host, ports)` → `{update(model), destroy()}`（页面句柄）；`setModel({snapshot})` 是 app.js 推进页面数据的**唯一口**（页面不订阅 `seelex:event`、不自建快照）；`requestPage(id, options)` 是页面之间打开另一页的**唯一口**（经当前活动控制器转发，页面不引用 app.js）；`openPage/closePage/activatePage/reorderPages/showGuide/setWide/toggleWide/dock` 是页签开合、拖拽排序、全关后起始引导与让位。未知跳转 id 一律回落 `status`（`resolvePage`）；**旧面已归零（F4）**：旧停靠视图 → 页面 id 的适配层（`compat.js`、`legacyViewToPage`、旧 storage 键与旧 modal id 词表）运行时零消费者，已整体删除，新代码只认页面 id，不得恢复映射；页面入场与让位复用 `animateSpring`，reduced-motion 只认 `motion.js`。让位 = `body.is-pane-wide` 类切换（几何即时更新）+ 弹簧只动 `opacity`/`transform`。 |
| `dist/page-factory.js` | 右栏页面的**骨架与生命周期唯一工厂**（`definePage` 描述符校验 / `createPageHandle` 标准生命周期 / `createAdoptedNodePage` 接管既有节点 / `createViewerPage` 只读查看器骨架），外加两件页面共用的助手：`emptyHandle()` 是找不到宿主或文档时 `mount` 早退返回的空句柄（`page-git` / `page-files` / `page-settings` / `page-skill` / `page-web` 五页共用，不再各自手写同义句柄）；`ensurePageStyles(doc, id, css)` 是「同一份文档同 id 只注入一张样式表」的唯一判据（`page-git` / `page-files` / `page-settings` / `page-workbench` 四页共用，取代原先模块级布尔标记与按 id 查找两套写法）。子代理树的节点计数同样只有一份：`agent-tree-source.js` 的 `countAgentTreeSessions`，状态页与子代理页共用。判据用例：`page-factory.test.mjs`。 |
| `dist/page-status.js` | **状态页** + **会话详情子页 `session:<id>`**。状态页：指标卡、会话列表（行点击经 `requestPage` 打开会话详情）、上下文用量、L1 缓存读数、账户、性能 / 前缀注入读数；数据主源是同一份快照，快照外只读 `docs/gui/api/frontend-ports.md` §3.1 已登记端口 `SnapshotOf`（非当前会话详情）、`PerfStats`、`PromptLayers`。复用 `context-usage-bar.js` / `context-cache.js` / `components.js` / `session-status.js`，不自造词表。项目标识只显示 `workspace.name`。 |
| `dist/page-workbench.js` | **工作台页**：目标（`goal-board-view.js` 的 `renderGoalPanel`，暂停 / 继续在本页接线）、Todo / Task / Subagent 内联摘要（`workbench-summary.js`）、工具记录柱图（端口 `ToolRecordBoard`）。分区抬头复用 `section-head.js` 的 `sectionHeadHtml`（与目标详情页同一份实现）。**「打点表」已退场（2026-12-18）**：打点事实在任务行上已有一条读数（打点条数 + 悬停全文），再挂一张四列表是同一事实的第二处展示，且用的是与本页其余部分不同族的表格样式；数据仍在 `runtime.work_table[].trace`，只是不再以此形态展示。工具记录与任务不重复（前者是工具成败计数，后者是工作项），故保留。下钻（目标 / 里程碑 / Work Item / 成员 / 「当前会话」chip）只发 `seelex:workbench-detail-open` 一条事件，由 app.js 唯一转调详情（`goal-detail` / `team:<kind>:<id>` / `role:<role>`）；Todo 三态走 `UpdateWorkItemStatus`。 |
| `dist/section-head.js` | **分区抬头的唯一实现**（2026-12-18 新增）：`sectionHeadHtml(iconName, title, countText, countTitle)` 产出 `workbench-block-head` 结构（图标 + `h3` + 可选计数胶囊）。工作台页（`page-workbench.js`）与目标详情页（`goal-board-view.js`）共用这一份，抬头语言全站一致；结构落在 `styles.css` 的既有全局规则上，不新造标题样式。纯渲染，不碰 DOM；图标名只走 `icon-registry.js` 的已注册语义名。 |
| `dist/page-files.js` | **资源页**：左侧内容详情 + 右侧文件导航（搜索框 + 文件树，可收起为 28px 竖轨）。导航端口 `WorkspaceTree` / `WorkspaceFileCount`；详情位直接复用既有 `#code-split` 文件详情抽屉（整节点搬入，`page-files.js` 只用模块级引用保住节点，页面关闭再归还）。树点击只分发 `seelex:open-file-preview`（唯一事件通道），由 app.js 转调既有 `openFilePreview`；聊天里点文件引用也走同一个入口，先 `showRightPage("files")` 让详情位就位；页面不读正文、不渲染、不保存。布局复用 `.code-split` 四态，宽度记忆 `seelex.preview-pane-width`。 |
| `dist/page-git.js` | **Git 页** + 详情子页 `commit:<hash>` / `file:<path>`。提交列表 + 工作区更改常驻本页（不是子页、不弹窗）；多仓库标签栏走 `buildRepoTabs` / `resolveSelectedRepo`。端口：`WorkspaceGitRepos` / `WorkspaceGitLog` / `WorkspaceChanges` / `WorkspaceGitCommitDetail` / `WorkspaceGitCommitFileContent` / `WorkspaceFileContent`。`WorkspaceChanges` 的**唯一拉取方**是本页；成功后广播 `seelex:workspace-changes`（detail = `{repo, view}`），右栏概览的「变更」读数与文件详情 chip 的「看 diff」只消费这一条通道。本页不引 diff-view、不调 `WorkspaceDiff`（行级 patch 不在端口清单里）。 |
| `dist/page-subagent.js` | **子代理页**（拓扑 + 信息卡）+ **会话详情子页 `chat:<subID>`**。拓扑复用 `subagent-graph.js`（点节点只选中并更新信息卡，不跳转）；信息卡「查看会话」才经 `requestPage` 打开会话详情；详情端口 `SubagentSessionDetail`（≥1.5s 轮询，destroy 清理），按轮分页（`TURNS_PER_PAGE`），带自己的输入框与项目名 chip。状态词表只认 `agent-conversation-view.js`，不恢复子代理实时流式端口。 |
| `dist/dot-topology-graph.js` | **Dot 放射式 Canvas 拓扑**（schema `seelex.dot-topology-graph/v1`，2026-12-20）：纯投影 `buildDotTopologyGraph`（数据源 `dot.list` / `dot.dispatch.list` / `DotChannel` / 会话目录，只带摘要与引用、不带 Worker 正文/工具输出/文件内容，labels 不显示裸 session/ws/chat id）→ 纯布局 `layoutDotTopologyGraph`（单 Dot 同心环放射、多 Dot 确定性分散簇、Channel 外圈端点；`roots DotNode[] + nodes WorkerNode/ChannelNode[] + edges delegation/channel`，**无时间轴/无时间坐标**，Worker 稳定排序且状态变化不重排，数量无上限 bounds 自动增长）→ `mountDotTopologyGraphCanvas`：复用 `subagent-graph.js` 的共享 Canvas 引擎（`mountSubagentGraphCanvas` 的可插拔 `variant`：layout/renderFrame/diffTransitions/hit-test；DPR/视口/缩放按钮条/拖拽平移/事件清理仍只有那一份实现）并附 `role="img"` Canvas 与键盘可达 DOM 可访问文本列表镜像；点击 Worker 走既有 `jumpToWorkerSession`、Dot 打开 Dot 会话、Channel 展示绑定信息；接入 Dots 右栏 `#dot-dock` 的「拓扑」页并由 `syncDotPanels` 在 `dot.board.*` / `sessions.changed` 后刷新；动效仅 `Feedback/Continuity`（状态切换 150ms、新节点首次淡入 ≤6px、不循环呼吸）。契约测试：`dot-topology-graph.test.mjs`。 |
| `dist/page-settings.js` | **设置页**：不另建设置控制器、不复制设置 DOM——把 `index.html` 既有 `#settings-page` 源节点（`.right-detail-source`）原样搬进页面宿主（节点身份不变，app.js 启动时捕获的元素引用与设置控制器继续有效）；控制器装配由 app.js 的 `ensureSettingsView` 在页面挂载完成后经 `onChange` 触发（唯一初始化点），页面模块不调用设置端口。剥离遮罩类与 dialog 角色，`destroy` 归还节点并恢复原状。 |
| `dist/bridge-api.js` | **前端访问 Wails Bridge 的唯一出口**：`bridgeAPI()` 取 `window.go.gui.Bridge`，`invokeBridge(method, ...args)` 是端口调用的唯一入口；方法不存在或宿主未就绪 = 明确抛错，不假装成功。app.js 与各 `page-*.js` 都从这里取，不各写一份「怎么拿 bridge、失败怎么报」。 |
| `dist/workspace-changes.js` | 工作区更改的归一化与渲染（Git 页 `page-git.js` 消费）：数据源 `Bridge.WorkspaceChanges(limit)`（后端权威只读元数据：状态字符/路径/重命名原路径/统计，不含 diff/补丁/文件内容）；状态字母与中文标签只从后端 `Kind` 派生，前端不重推 git 语义；已删除文件无字节可读，行不可点。全部文本 escape。 |
| `dist/roles-view.js` | **子代理 Role 管理视图**（预置目录 + 左栏列表 + 右栏详情表单）。左栏每行是头像 + 名称 + id + **图标化元信息**（沙箱档 / 来源：图形走 `icon-registry.js` 已注册语义名，可访问名称由 `aria-label` + `title` 承载，冗余解释小字不再出现）。右栏详情按**三块语义**分组——「标识 / 能力与策略 / 提示词」——分组头复用 `section-head.js` 的 `sectionHeadHtml`（本视图不写第二套抬头）；表单控件 id（`role-edit-*` / `role-preset-select` / `role-save-btn` 等）与 `data-optimize-prompt="subagent_role"` 钩子保持不变（`app.js` 按 id 取用）。按钮分两层：模板行（选择器 + 载入模板）与底部动作行（次要 / 危险在左、主按钮在右），复用既有 `primary` / `secondary` / `danger-button` class，不新造按钮体系。判据用例：`role-panel-layout.test.mjs` + `roles-view.test.mjs`。 |
| `dist/role-panel-layout.test.mjs` | **Role 面板重排门禁**（2026-12-18）：分组头逐字等于 `sectionHeadHtml` 的输出（不写第二套抬头）、面板里的图标全部是 `icon-registry.js` 的**注册渲染**（名字写错会静默回落到兜底图标，这条断言专防它）、元信息只留图标 + 可访问名称、按钮按主 / 次 / 危险分层、既有表单 id 与优化钩子不破。 |
| `dist/horizontal-overflow-gate.test.mjs` | **横向溢出门禁**（2026-12-18）：读**真实** `styles.css`（复用 `css-constitution-gates.mjs` 的 `cssRules`），断言外壳滚动容器的有效 `overflow-x` 不是 `auto|scroll`（只写 `overflow-y` 时它会按规范计算成 `auto`）、列表行带 `min-width: 0` + 尾部省略号契约、Role 面板控件限宽、以及 `overflow-x: auto|scroll` 只出现在白名单里（新增即红，防回潮）。不造 DOM。 |
| `dist/*.test.mjs` | Node 内置 test runner 契约测试。`trajectory.test.mjs` 覆盖轨迹响应类型分类、配对、过滤、统计、上下文轴分轨布局、前缀注入轨与压缩刻度、轴详情与转义安全。 |

## 会话切换耗时与角色权限面板退场（2026-11-14 / 2026-11-22）

- **切会话不触发资源 / Git 扫描**（旧 `syncExplorerData` 已随三面板退场）：Git 页
  （`page-git.js`）的 `update(model)` 只识别**工作区切换**，会话切换或快照刷新不会
  重拉仓库清单；`WorkspaceGitRepos` 是 20k 目录预算的 BFS + git 子进程，挂在
  `ResumeSession` 的调用链上会把切换拖慢。
- **角色权限面板退场（权限 v2 S3c）**：`role-permission-board.js` / `role-settings.js`
  及其测试、设置里的「角色与权限」页、运行状态里的向量只读镜像、输入框下方的权限
  芯片与本会话覆盖弹窗全部删除。判定唯一收敛到 `defaultpolicy.Judge`（工具声明 +
  两旋钮 + 被委派面 mandate），角色级权限向量不再有判定消费者。S4 会在同一位置
  换成四模式单选；账户增删改/余额/窗口的入口随角色卡退场，桥调用仍在。

## 流式收编与动效（2026-11-14 闪屏收口）

- **只数消息行**：`countGenuineArrivals` 用消息行数（不是 `items.length`）判定"真到达"；
  运行时活动带（Thinking…/Loading…）、草稿、压缩分界出现都不再触发入场动画。
- **流式期间不播入场**：`markEntering` 被 `!streaming` 守住——回合开始新出现的助手行是
  append-only 增量追加，不是页面切入；淡入会被感知为"开始闪一下"。
- **身份领养而非重建**：收编瞬间 `turn:<turnID>:user/assistant` → `message:<id>` 且角色 +
  规范化正文一致（assistant 允许旧文是新文前缀、候选唯一）时，`identitySwapCandidate`
  返回旧 key，reconcile 把原 DOM 节点改挂到持久 key、只 patch body/actions——结束时不
  整行 `replaceWith`，不再"结束闪一下"。
- **失败回合不弹收编横幅**：`turn.failed/interrupted`（或 `chat.error` 在场）没有待收编的
  助手正文，`reconcileTerminalTurn` 直接返回，不再承诺"存储已落盘，稍后会自动稳定"。

## 会话内 HTML 渲染块的渲染时序（帧缓冲）

`seelex-html` 围栏渲染的是 `<iframe sandbox="allow-scripts" srcdoc=…>`。**帧的重建成本不是零**：新帧要重新解析 srcdoc、重排版、重算字体，重建期间那块区域是空的——流式输出时每帧都在重建，于是看起来一直在闪。所以渲染规则不是"内容变了就重建"，而是：

1. **稳定帧身份**：`markdown.js` 按每条消息内的 `seelex-html` 围栏序号给帧一个 key（`<行 key>#<序号>`，没有行 key 时退回内容哈希），写进 `data-embed-key`（`html-embed.js`）。内容一直在变的流式期间，只有这个 key 是稳的。
2. **帧领养**：`conversation-view.js` 的 reconcile 在**换行之前**把旧行里的帧按 `(key, srcdoc)` 交给 `embed-buffering.js`；srcdoc 完全一致的帧原样搬进新行，**不重新加载**（滚动位置与帧内交互因此自然保留）。
3. **缓冲挂载**：内容真的变了时，新帧先在离屏容器 `.html-embed-mount` 里建好、赋 srcdoc、等 `load` + 一帧 rAF，再换进可视位；交换之前旧帧仍在原位，落位台 `.html-embed-stage` 用 `--embed-height` 兜住高度，所以既不塌陷也不露白。
4. **流式延迟挂载**：会话还在跑（`chat-view.js` 传 `chat.running` → `render` 的 `streaming`）时**一帧都不新建**，只留同高占位（`data-embed-loading="defer"`，静态文字「等待内容稳定」——流式有它自己的 cadence，不放活动条）；内容稳定（定稿或 `settleMs≈150ms` 无变化）后一次性挂上，连续变更只挂最后一版。
5. **防串**：每次挂载带自增 token，`load` 回来时 token 已过期就丢弃并卸载；行被移出（换会话 / 历史窗口回退）时撤在途帧、摘监听；在途帧并发上限 4（超出排队）。
6. **加载态可见（2026-10-29）**：`data-embed-loading` 挂在 `.html-embed-body`（块里实际变化的最小区域）上，按宪法 §2.2 走 `idle → pending → active → settled`：前 100ms 视觉为空（短加载因此只有最终内容、不闪一下 loader），之后才露出状态文字「正在渲染图形」+ 一条只动 `transform` 的不确定活动条，容器同时暴露 `aria-busy="true"`；落帧即摘掉标记、文字清空，加载层淡出。reduced-motion 下过渡全 `none`、活动条变静态填充条，状态文字照常可读。
7. **换帧恒定交叉淡入淡出（唯一一条路径）**：新帧以 `opacity:0`（`data-embed-fade="in"`）叠进落位台，下一帧切 `settled` → `opacity:1`（`--duration-normal` / `ease-out`）；旧帧同时切 `out`（`--duration-fast` / `ease-in`），过渡结束由脚本撤离。两层都在固定高度的 `.html-embed-stage` 里绝对定位，**落位台几何不动** → 零 CLS。2026-10-29 删除了 `doubleBuffer` 开关：双缓冲把**加载过程本身**缓冲没了（离屏期间只有一块不动的旧画面，帧换上去才"啪"地出现），宪法 §9 也不许留第二套兼容路径。

判据（`shouldDeferMount` / `planEmbedMounts`）是纯函数，`embed-buffering.test.mjs` 用最小 DOM 假体覆盖领养 / 挂载 / 延迟 / 卸载 / token 过期 / 流式期间零挂载。**安全口径不受缓冲影响**：帧的 `sandbox`、`referrerpolicy`、srcdoc 与 CSP 一律原样搬运（克隆只复制属性，不拼文档），离屏副本唯一改动的属性是 `loading`（`lazy` 在离屏容器里可能永不触发加载，那样帧永远挂不上）。

## 视觉设计系统

样式全部集中在 `dist/styles.css`，遵循 Tracebench（轨迹台架）设计体系：本地 Agent 工程验证台架，铁蓝石墨 + 暖纸白 + 黄铜信号灯，会话/工具/Plan 全部打在一条时间基线上。

- token 层分两条轴：**深浅**（`:root` 浅色 / `:root[data-theme="dark"]` 深色）给表面色（`--bg/panel/surface`）、文本色、描边、语义色（`--status-running/done/failed/info`）、刻度线（`--tick`）、半透明面与投影；**皮肤**（`themes/<skin>.css`）只给品牌（主信号 + 环境渐变，8 个 `--skin-*`），由 styles.css 桥接成 `--accent`/`--on-accent`/`--shell-gradient`。字阶、圆角与间距属基座，不分轴。组件不得硬编码色值；同义状态只允许使用对应语义变量，禁止色值漂移。
- 字体三角色：界面正文 `--font-ui`，数据/时间戳/状态 `--font-mono`，标签与数字 `--font-display`（Bahnschrift 系测量字）；最小可见字号 10px，数据行 ≥11px，正文不低于 12px。
- **横向溢出契约（2026-12-18 用户裁决）**：全局不欢迎横向滚动条。两条规则写在 `styles.css` 末尾的「横向溢出契约 + 子代理 Role 面板重排」区块里，**只有这一处**：① 外壳滚动容器**只滚纵向**——原先只写 `overflow-y: auto` 的容器，`overflow-x` 会按 CSS 规范计算成 `auto`（左栏 Role / 联系人列表底部那条横向滚动条就是这么来的：容器 224px、内容 279px），现在显式声明 `overflow-x: hidden`；② 内容**自适应**——网格 / 弹性项补 `min-width: 0`（网格项的 `min-width: auto` 会解析成最小内容尺寸，长 id / 长标题把轨道撑宽），长文本补 `overflow: hidden` + `text-overflow: ellipsis` + `white-space: nowrap`，完整文案由 `title` / hover / 详情页承载（**不删功能**）。故意保留横向滚动的地方只有一处名单：代码块、页签行、宽表、差异视图，以及窄屏下变成横向页签行的设置导航 `.settings-nav`。门禁：`dist/horizontal-overflow-gate.test.mjs`（读真实 `styles.css`，不造 DOM）。
- 中栏签名：`#trace-rail` 是一条垂直时间基线，消息与 Plan 卡片以打点（`::before` 圆点）挂线；运行中的 Plan 节点只用静态语义线，唯一的循环活动信号是工具名字段上的 1.8s 文字 Shimmer。
- 界面词统一为中文：就绪 / 执行中 / 排队 / 手动 / 自动改文件 / 自动执行 / 全权；弹窗 eyebrow 不再使用英文机器词。
- 图标管线：静态按钮以 `data-icon` 占位，启动时由 `components.js` 的
  `hydrateIcons()` 注入统一 stroke SVG（ICONS 注册表）；顶部连接点
  `.status-dot` 由 `chat-view.js` 追加 `online` 类切换语义色。需要在渲染件里直接
  输出的语义图标用 `materialIcon()`；它是同一 `components.js` 管线内的离线
  Google Material Symbols Rounded 子集，不引 CDN，也不用 emoji 代替图标。
- 信息层级：主视图仍是 `对话 / 轨迹` 的停靠布局；**右栏是页面体系**（七个内置页
  `状态 / 工作台 / 资源 / Git / 子代理 / 设置 / 终端`，清单只在 `dist/right-pages.js`）。
  页面栏的页签可开关、可拖拽排序，全关后显示**起始引导页**（列出页面与
  `Ctrl+1…7`）；浮岛直达与快捷键走同一个 `resolvePage`。旧的三面板
  （`right-tabpanel` 的 status / workbench / code）与旧二级弹窗已退场。
  「历史检索」收进 `#side-more` 折叠区常驻右栏页面之下；左侧栏只承载会话树
  （工作区绑定在会话树的行内动作里），三栏宽度可拖拽调整（`--left-w`/`--right-w`，
  localStorage 记忆；**无固定上限**，只按视口宽封顶，窗口越大越能拉开）。
- 资源页（`page-files`）的**文件详情位**：既有 `#code-split` 抽屉整节点搬进页面，
  详情收成 28px 竖轨（`.is-preview-collapsed`）让出导航列；打开文件自动解除收起。
  旧「隐藏工作树 / 提交记录」动作随 `code-pane-tabs` 三面板一起退场（详情位里
  没有可隐蔽的另一侧），`.code-split` 四态布局本身保留。
- **终端是页面体系的第七个内置页**（`dist/page-terminal.js`，Ctrl+7）：页面模块把
  既有 `#terminal-panel` 整节点搬进页面宿主，关页时归还 `#right-host`；终端逻辑
  （xterm / 会话 / 输出 / resize / 退出码）仍由 `dist/terminal-panel.js` 唯一实现，
  页面只搬节点、不重写终端。经浮岛「终端」入口（`data-right-terminal`）或 Ctrl+7
  打开页面；`#right-tabs` 已删除（旧停靠页签条无调用方）。头部左侧是
  收起/展开，中间是**多开标签条**（同名 shell 自动编号、退出态划线、行尾 ✕
  关单个），右侧是 新建 / 关闭当前 / 返回右侧栏。快捷键与 VS Code 对齐：
  `` Ctrl+` `` 切到终端页或返回，`` Ctrl+Shift+` `` 新建；顶栏 `#terminal-button`
  是同一入口。终端会话与输出全部来自后端
  （见 [`../README.md`](../README.md) 的「右栏终端」），前端只持有布局与 xterm 实例。
- 右栏「状态」页自上而下：指标卡 → 会话列表（行点击开会话详情子页）→
  上下文用量 → L1 缓存读数 → 账户 → 性能 / 前缀注入读数。项目名称显示在
  输入框下方按钮栏，**不显示地址**（状态页本身不画项目标题）。账户栏从
  左侧栏底部搬到这里：状态区显示的就是当前账户的 provider/model，账户列表贴在
  它下面，一眼能对上「现在是谁在跑」。（这一栏下面原来还有一块 `Agent Team` 折叠
  面板，见「右栏页面体系」一节的退场说明：2026-10-12 已整块删除，团队面只剩「工作台」
  页的 teamwork 看板。）
- 会话条目（左栏）固定两段：**标题段**（状态点 + 完整标题，CSS 省略号按栏宽
  截断，条目里不再出现时间/token）+ **⋯ 段**（省略号按钮，点开才是置顶 / 分支 /
  删除三个操作）。时间、token 与完整标题在鼠标常驻（或键盘聚焦）时由共享提示
  气泡（`#ui-tooltip`，一条 DOM、`[data-tip]` 委托触发、`\n` 分行）一起给出；
  ⋯ 段同一时刻只开一条，点空白 / Esc / 执行动作即收起。置顶行只把前导图标换成
  单一星标并提高标题层级，不再附加左侧竖条，也不与消息图标叠用。
- 动效克制：对话尾部是带文字 Shimmer 的 `Thinking… / Loading… / Loading tool…`，只有真正 running 的工具名字段会出现字形流光；底层文字保持不透明，亮光层通过 `background-clip: text` 只提亮笔画。父工具域不会把动画传给已完成子条目。通用 spinner、底部光条、3D 翻转、`top`/`width`/`left` 等布局属性动画已移除。`prefers-reduced-motion` 下文字动画静态化，状态、焦点与操作保持可用。
- 交互口径（拟物但克制：北欧家居式极简 + 锤子式短促回弹）：
  - 焦点提示只作用于**外框**：`1px solid var(--focus-ring)` + `box-shadow: var(--focus-glow)`（`0 0 12px 1px`，零偏移、纯发散模糊）；内部 `textarea` 的 focus ring 显式清掉。
    **例外（用户口径）**：聊天框是**卡片**，它的「点击激活」不再加聚光——卡片一旦发光就像"被选中/报错"，不像"正在输入"。`.composer:focus-within` 改成卡片抬升 `--shadow-lift`（两套皮肤各一档）＋ 一点点 accent 描边提示焦点在哪；
  - 消息队列 = 叠在聊天框上沿的一叠卡片：`.message-queue` 是列，卡片之间用 `--queue-peek` 相互压边（每张卡底部预留同样高度的内边距，压边吃掉的是留白而不是正文），最下面一条（最新排队）紧贴聊天框上沿；被指到/键盘进入的那张浮到最上面；作为文件拖放目标时高亮同一套强调边；
  - 档案夹 → 会话的拖拽：工作树文件行 `draggable`（`data-file-drag` = 工作区相对路径），聊天框与消息队列是落点，映射逻辑在 `dist/file-drop.js`（纯函数）：草稿非空只**追加**引用（不替用户发出去），草稿为空就走 composer 的普通提交路径（会话运行中由后端排进消息队列——上方那叠卡片就是这么来的）；
  - 文件引用的三入口（J-1b）：`@文件`（内联候选来自已加载的工作区树索引）、composer 工具条上的 `+` 加号（路径选择器）、上面的拖拽 —— 三者只产出**工作区相对路径**，共用 `file-drop.js` 的 `normalizeDropPath` 判据与 `file-reference.js` 的**同一枚 chip**；草稿区（`#composer-file-refs`，可 × 删除）与对话正文（user 消息，点击开右栏详情）是同一枚 chip 的两种宿主，正文文本一个字都不改（引用就是路径，agent 自己 `read_file`/`grep`）；
  - 按压是「陷进去再弹回来」：`:active` 用 0 偏移内阴影 `--press-shadow` + `translateY(1px) scale(.985)`（图标键 .94），开关态（`perm-chip.is-on`）用内阴影表示"已经按进去"；置顶只使用星标与文字层级；位移都在 1~2px，不做弹跳；
  - 层次靠 1px 外框 + 极轻投影，不堆厚描边；`prefers-reduced-motion` 关闭全部 transition/animation。
  - 轨迹采用 DevTools Network 式主从检查：左侧可选条目表，右侧固定详情头与可滚动入参/出参 JSON；选中行由背景与焦点环表达，不做行内详情展开。
- 内存口径（前端只做减法的三件事）：
  - **事件委托**：会话列表、账户栏、插件列表、命令/内联建议、提交记录、工作树的行级动作都挂在容器上一条监听，列表重绘不再重建 N 个闭包与监听器，也不留孤儿监听；
  - **一条共享提示气泡**替代每行 `title`/子元素提示（#ui-tooltip）；
  - **拓扑只传一次**：git log 只下发 `commits`（含 parents），不再同时下发 `lines`（同一份数据发两遍）；Plan/子代理树的树轨是布尔标记而不是每节点一个引导字符串。
  - 度量看顶部性能徽标（`perf-hooks.js` 采集 DOM 节点数等无内容指标，点击展开）。
- 层叠口径（2026-10-30）：跨组件的「谁压谁」只认 `styles.css` `:root` 里的 18 个 `--layer-*`（`behind / base / local-1..4 / sticky / nav / panel-seam / inflow / hint / menu / modal / modal-nested / modal-deep / tooltip / toast / window`），组件样式一律 `z-index: var(--layer-*)`，不再写裸数字；曾经判反的三处（光标提示在模态之下、toast 被下拉菜单与提示层压住、轮盘摘要卡输给就地浮层）由 `dist/layer-scale.test.mjs` 钉住。口径与理由见 [`../../docs/gui/FRONTEND-CONSTITUTION.md`](../../docs/gui/FRONTEND-CONSTITUTION.md) §7.4。
- 语义色映射以 `:root` token 为唯一事实来源；新增组件时先查 token，不新增同义色。
- 会话树：会话按工作区（`session_workspaces` 投影）分组，未绑定或工作区已消失的会话收进「未关联会话」置底；工作区组头可点击折叠（localStorage 记忆）；工具 in/out 面板支持展开/收回切换。每行带可见状态徽标（`session.status`：运行中/排队/草稿/恢复中），保留的「新建会话」草稿槽位以草稿行常驻列表（点击恢复，物化后消失）。草稿行**从新建那一刻就在自己的工作区组里**：草稿的绑定是视图级事实，后端把它补进 `session_workspaces`（存储绑定要等物化才写），前端只照着分组。运行中但还没落盘的会话（首轮、定时任务新建的后台会话）由后端补成 `running` 行，左侧栏立刻可见，不等到这一轮跑完（判据见 `application/assembly` 的 `withLiveSessionRowsLocked`）。`restoring` 表示运行中切换到未驻留会话时后台冷加载中：视图已切到目标空壳，输入区禁用，装载完成后由 `snapshot.changed` 发布内容基线并回到就绪。
- 目录形状（G6）：后端目录缓存按 projectID 分格枚举（`SessionsOf` 是唯一
  持久枚举源头），`sessions[]`/`session_workspaces` 是落到快照的**联合镜像**
  （跨项目按会话 ID 去重）+ 一格内存态补行（活着但尚未落盘的 running/queued/
  awaiting_approval 会话）。前端按工作区分组属渲染层派生，不拥有存储归属
  事实；同 ID 会话在多个项目格重复出现（迁移/旧布局）时以后端最近更新为准。
- 去线框原则：主面板与内容面（状态、概要、工作区、定时任务、历史检索、
  用户消息等）默认不画边框，靠底色/留白/字阶分层；数据密集视图（工作表格、
  Plan/节点详情）保留细边框作数据分隔。

## 状态流

快照分型（G3，契约先行）：`middle/protocol/model` 已把 DTO 拆成
`SessionSnapshot`/`SessionRuntime`（会话粒度、传输完备）与
`ProcessSnapshot`/`ProcessRuntime`（进程目录/能力清单）。桌面 Workbench
现阶段仍以联合 Snapshot 下发（进程字段内联在 `runtime`），`snapshot-shape.js`
是前端唯一的字段归属事实表：进程面板（账户/插件/技能/定时任务/模型）与
会话面板（effort/plan/work_table/子代理树）各自按所有权提取；会话制品若泄漏
进程字段或进程制品泄漏会话字段，`assertTypedShape` 直接拒绝（INV-G1）。
`createGUIClient` 在快照边界经 `processContextOf` 记录进程上下文（联合
Workbench 快照或进程制品）；会话粒度基线（`capabilities.session_snapshot`）
到达时与进程段合并成渲染快照，`runtime.changed` 只携带会话运行字段时进程
段照常保留——桌面进程面板不随会话载荷抖动。联合快照自身已带进程字段，
按原样渲染（无重复合并）。

1. 初始化先等待并幂等绑定 Wails `EventsOn`，再通过 Bridge `Snapshot` 获取权威状态；runtime 尚未就绪时整个初始化按既有重试机制继续，不能静默进入无事件模式。
2. `client-state` 应用连续 `seelex:event` 增量。
3. seq 缺口先向宿主 `ReplayEvents` 增量补取；补不齐、协议不兼容或未知状态才触发完整 Snapshot resync。
4. render functions 根据 state 投影 DOM；所有 mutation 通过 Bridge 返回 Application。

主输入框的 admission RPC 在途时（sessiond 可能正被 hub 唤醒）只允许一个提交：
前端立即画乐观 user 行，并在对话尾与 composer 状态显示“正在确认会话宿主…”，
重复 Enter 不会生成第二条同文提交。RPC 成功或失败后统一清除该临时阶段；
`chat.running` 仍只由后端 `chat.changed` 宣告，不能把“正在激活”伪装成已开始执行。

权限模式控件不维护本地状态：composer 里是**四模式单选**（`#perm-profile-group`，`role="radiogroup"`，每个 chip 带 `data-permission-profile`）。选中态来自 `snapshot.runtime.permission_profile`，选项/标签/说明来自后端目录 `snapshot.runtime.permission_profiles`（前端**不自造**模式名）；纯计算口径抽在 `permission-profile.js`（`profileOrder` / `currentProfile` / `profileOptions` / `profileHint` / `desktopToggleAppliesTo` / `netToggleAppliesTo` / `netToggleHint`，`node --test` 用例 `permission-profile.test.mjs`），app.js 只负责 DOM 写入与提交。点一条即调用 `Bridge.SetPermissionProfile`，按返回的**生效模式**重绘并重新拉取 Snapshot；`setPermissionChipsDisabled` 在请求在途时锁住单选，避免连点产生交错回执。键盘 `←/→/↑/↓` 按 `profileOrder()` 循环移动焦点（顺序取同一份词表，不读 DOM 顺序），回车/空格由 chip 按钮原生提交。`#allow-desktop` 是作用在模式之上的**收窄开关**（`checked ← snapshot.runtime.allow_desktop`，缺字段 = false；不是第五个模式）：始终可编辑，只有 `full` 模式下真正影响桌面效果，`desktopToggleAppliesTo` 只改 `is-applicable` / `is-inactive` 观感；切换走 `Bridge.SetAllowDesktop`，失败时拨回快照值。「允许联网」开关由 app.js 在 `#perm-desktop-toggle` 之后就**创建**并列 DOM（复用同一 `perm-desktop-toggle` class 与 CSS token，不改 index.html / elements 白名单）：`checked ← snapshot.runtime.allow_net`（缺字段 = false；旧后端降级为关），切换走 `Bridge.SetAllowNet`；`netToggleAppliesTo` 标记仅 `confirm` / `auto_high` 由开关决定（`plan` 永不可联网、`full` 恒可联网且开关无实际作用），`netToggleHint` 如实给出三态说明。`#perm-plan-hint` 是计划模式静态提示，只按 `currentProfile(runtime) === "plan"` 显隐，不新增后端调用。旧 `full_access` 保留为派生位（`full` 模式 ⇒ true）。

事件是状态更新的唯一快路径。渲染层每应用一批事件就向宿主回报应用水位
（`Bridge.AckEvents`，密集期按 150ms 合并）；`delivery_seq` 出现缺口时先向宿主
`ReplayEvents` 增量补取，补不齐才整份重拉 Snapshot。因此 `chat.running=true` 期间
不再有每秒轮询：桌面 WebView 丢掉 terminal event 遗留的 `RUN`/`Waiting for output…`
由宿主重推未确认事件收敛（`gui/bridge.go` 的 `armResend`/`catchUpRenderer`，重推封顶
`eventResendMaxTries` 次，超出窗口则投递带水位的 `resync.required`）。原
`active-chat-sync.js` 已删除。

视图会话切换（ResumeSession/ActivateSession/新建/分支）会使 Bridge 重建订阅：
新订阅的 `delivery_seq` 从 1 重新计，因此**订阅换代基线**（`seelex:ready`）到达时，
`client-state.acceptBaseline` 一律复位已应用水位（不看会话 id 变没变），`app.js`
同步复位待发回执游标——否则新订阅 seq<=旧水位的首段事件会被当作重复静默丢弃，
会话正文停在基线，且回执会把旧订阅的高水位报给宿主，宿主据此停止补投（永久静默）。
归零只走 `acceptBaseline` 这一个入口：同一订阅内的整份 refresh 必须保留水位，否则
宿主从重放窗口补投的旧序号事件会被重复应用（流式 delta 叠两遍）。

`resync.required` 是宿主的**指令**（"整份重拉，并把水位抬到这个序号"），因此
`protocol.js` 在 `delivery_seq` 的连续性/去重判定**之前**处理它：它的序号可能是
本订阅的投递水位（等于甚至小于渲染层已应用水位），先走去重判定会把它当迟到事件
吞掉——整份重拉永不发生，视图停在旧内容上。

右侧工作台由内联摘要统一接管：冷快照先读取 `snapshot.runtime.boards`，
再由前端组合出 `runtime.work_table`；实时增量来自 `board.changed` 与
`task.changed`。`board.changed` 只更新一个领域 Board，并携带
`revision/active_seq/persisted_seq`；Teamwork 独立渲染，不混入主 WorkTableView。
`runtime.changed` 到达时也必须用 payload 中的 `boards` 重新组合
`work_table`；后端不再生成统一 WorkTable，直接替换 runtime 会让刚更新的表格
退回空表。
摘要按三个信息语言分区：Todo 是打点表，
Task 与 Subagent 是同一套后台长任务行；Todo 空态始终可读，Task/Subagent 无内容时退场。
Todo 三态更新仍走 `Bridge.UpdateWorkItemStatus`，Task/Subagent 行保留详情入口。

todo 项（kind=todo）进入工作表格的 `tasklist` 阶段；三态（pending/doing/
done）只读权威 `work_table` 状态，行内按钮经 `Bridge.UpdateWorkItemStatus`
回写后端（成功路径发布 `runtime.changed` + `board.changed`），渲染不做
本地猜测。状态迁移按 kind 限定（todo 仅三态；task/plan/subagent 维持通用
迁移），非法状态由后端拒绝。
Plan DSL（`plan-dsl.js`）保留为节点详情页的数据面：`refreshPlanDetailData`
只算 DSL 不改面板 DOM。详情入口按 Plan DSL → 子代理树 → 工作表格行
（`workItemToDetailNode`）→ 仅身份节点逐级兜底打开：同一批次还有子代理在跑
时，行会先经 `board.changed`/`task.changed` 到达，而树只由整份快照与
`runtime.changed` 携带，早期版本在这种时序下会静默不弹窗；弹窗只保留三块
数据面——会话记录 / 上下文 / 功能打点，全部由 `SubagentSessionDetail` 单一
权威载荷提供（第一视角流式通道 `SubagentDetailStreamStart/Stop` 与
`seelex:subagent_live` 订阅已删除）。弹窗与会话记录区可拖拽调整大小
（复用工作表格弹窗的 `data-resizable` + `.modal-resize-handle` 交互），会话
记录内容按框内宽度自适应（`width:100%` + `overflow-wrap:anywhere` +
`min-width:0`），长行/代码块/URL 不横向溢出。

task 即 worktable 条目（单一注册表 actor，保护粒度=task）：主动 `taskadd`
工具、被动 plan/subagent 生命周期同步都落到同一数据面；增量事件
`task.changed` 按 task_id 单行 upsert，`board.changed` 按领域 upsert/remove/reset；
retry 状态展示 `RETRY n`（retry_count）。

## 门禁卡（对话区拦截）

对话区的所有拦截门禁卡（权限卡 / 询问卡 / 阻塞卡）共用**一张卡、一套结构**
（`#interaction-modal` → `#interaction-card` + `#interaction-options`）：

- **三行**：标题行（`[icon] 工具名 · 动作类型` + 风险徽标）、关键信息行（≤2 条）、
  操作行（允许 / 拒绝，选项来自 wire，审批语义未动）。
- **证据下沉**：HITL 十字段、影响面档位、依据、代价、到期、幂等键、执行面全部收进
  折叠详情 `<details>`（默认收起，一个字段都没删）；HITL §5 H0 的「一屏回答四问」
  改为「默认三行 + 一键展开看四问」（用户裁决的可见性变更，不是删除）。
- **宽度不宽过对话区**：门禁卡是浮在整窗上的弹层，而对话列有自己的宽度上限
  （对话列 max-width 860px，窄窗口 / 右栏展开时更窄）。宽度由 app.js 的
  `syncGateCardWidth()` **实测对话列内容宽**写进 `--gate-card-max-width`
  （ResizeObserver 观察列宽变化，不在每帧渲染里读布局），CSS 只消费这一个变量。
- **可访问名称不丢**：弹窗头部的风险 chip / 问题 / 预览不再单独渲染（内容已进卡面），
  `#interaction-title` 仍写门禁卡标题并走 `.sr-only`（它是 `role=dialog` 的
  `aria-labelledby`，视觉隐藏但保留在可访问性树里）。
- 提示条（提交被拒 / 已失效）仍**就地**写在卡面上（`interactionNoticeHtml`），
  兜底时钟与失效态清理路径见 `interaction-card-liveness.test.mjs`。

设计说明：[docs/2026-12-18-gate-card-minimal/plan.md](../../docs/2026-12-18-gate-card-minimal/plan.md)。

## 一级导航与任务列表

界面是四个独立纵向区域：`一级导航 | 任务列表 | 会话/定时编辑区 | 右栏`。
一级导航只有 `聊天 / 定时任务 / 插件管理` 三项，不是会话列表的一部分；第二列
随导航切换列表内容：

- `聊天`：按项目分组的会话列表；下级会话（`is_subsession`）不进这一列——hub
  保留它们，由 `session-list-filter.js` 在渲染入口剔除（B8-1/E11）；
- `定时任务`：每条计划只占一行，显示节奏、名称和状态；其余信息进入中栏编辑器；
- `插件管理`：第二列只列插件条目，当前插件的 `Skill 管理`显示在中栏。

页面切换与导航收缩分别记忆在 `seelex.left-page` /
`seelex.left-nav.collapsed`，都不进 Snapshot。

导航底色由深浅轴独占：浅色纯白、深色纯黑，不接受皮肤主信号或环境渐变。
运行状态弹窗不再重复展示 Plugin/Skill，避免同一能力面出现两处入口。

## 右栏页面体系（状态 / 工作台 / 资源 / Git / 子代理 / 设置 / 终端）

右栏从「子页容器」变成「**页面体系**」：页面是**路由单位**（一个 id + 标题 + 图标 +
一个页面模块 + 一组端口），不是布局单位。页面清单只写在 `dist/right-pages.js` 的
`BUILTIN_PAGES` 一份里；浮岛直达（`data-right-jump`）、`Ctrl+1…7`、页面栏与起始
引导都从这一份解析，未知 id 回落 `status`。

- **页签栏**（`#right-pages-tabs`）：每页一枚页签（图标 + 标题 + ×），可拖拽排序、
  点击激活；全部关掉（或点 `#right-page-new`）显示**起始引导页**，列出七个内置页与
  各自快捷键。`#right-page-wide` 是展开让位开关，`#right-page-dock` 回到常规停靠宽度。
- **让位**：`body.is-pane-wide` 类切换（右栏列宽即时变宽，几何不写过渡）+ 弹簧只动
  `opacity` / `transform`；reduced-motion 下直接落终态。
- **页面数据只有一个推进口**：app.js 每次渲染调 `rightPages.setModel({ snapshot })`，
  只有已挂载页面收到 `update(model)`；页面**不订阅 `seelex:event`、不自建快照、不轮询
  Snapshot**。页面之间的打开动作只有 `rightPages.requestPage(id, options)` 一个口，
  页面不引用 app.js。
- **终端页（第七页）**：`page-terminal.js` 只把既有 `#terminal-panel` 整节点搬进页面
  宿主（关页归还），终端逻辑仍由 `terminal-panel.js` 唯一实现；经浮岛「终端」入口
  （`data-right-terminal`）或 Ctrl+7 打开页面。`#right-tabs` 已删除（旧停靠页签条无调用方，`.right-tabs` 仅作为 dot-dock-tabs 的样式类保留）。

### 七个内置页

| 页面 | 内容与入口 | 数据源 / 端口 |
|---|---|---|
| **状态**（`page-status.js`） | 指标卡 → 会话列表（行点击经 `requestPage` 打开 `session:<id>`）→ 上下文用量 → L1 缓存 → 账户 → 性能 / 前缀注入读数 | 同一份 `snapshot`；快照外只读 `SnapshotOf`（非当前会话）、`PerfStats`、`PromptLayers` |
| **工作台**（`page-workbench.js`） | 目标（暂停 / 继续在此接线）、Todo / Task / Subagent 内联摘要、工具记录柱图；分区抬头 = 图标 + 标题 + 计数（`section-head.js`，与目标详情页共用）；目标 / 里程碑 / Work Item / 成员 / 「当前会话」chip 下钻 | `snapshot.runtime.*`、`task`；端口 `ToolRecordBoard`、`Snapshot`、`UpdateWorkItemStatus`；下钻发 `seelex:workbench-detail-open` 一条事件 |
| **资源**（`page-files.js`） | 左侧内容详情（既有 `#code-split` 文件详情抽屉整节点搬入）+ 右侧文件导航（搜索框 + 树，可收起为 28px 竖轨）；树点击分发 `seelex:open-file-preview` | `WorkspaceTree`、`WorkspaceFileCount`；详情正文由既有 `file-preview` 控制器经 `WorkspaceFileContent` 读取 |
| **Git**（`page-git.js`） | 多仓库标签栏 + 提交列表 + 工作区更改；提交行打开 `commit:<hash>`、更改行打开 `file:<path>` | `WorkspaceGitRepos` / `WorkspaceGitLog` / `WorkspaceChanges` / `WorkspaceGitCommitDetail` / `WorkspaceGitCommitFileContent` / `WorkspaceFileContent`；成功后广播 `seelex:workspace-changes` |
| **子代理**（`page-subagent.js`） | 拓扑（复用 `subagent-graph.js`，点节点只选中并更新信息卡）+ 信息卡；「查看会话」打开 `chat:<subID>` | `agent-tree-source.js` 的代理树（hub `execution.subagent_list` 回执 + 权威会话目录）；详情端口 `SubagentSessionDetail`（≥1.5s 轮询） |
| **设置**（`page-settings.js`） | 把 `index.html` 既有设置面（`#settings-page` 源节点：分类导航 + 跨分类搜索 + 各设置控件）搬进页面，剥离遮罩与 dialog 角色；不新增任何设置端口调用 | 既有设置控制器（app.js 一份） |
| **终端**（`page-terminal.js`，Ctrl+7） | 把既有 `#terminal-panel` 整节点搬进页面宿主（关页归还 `#right-host`）；多开标签 / 收起 / 新建 / 关闭由既有控制器负责，页面不重写终端 | `terminal-panel.js` 唯一实现：Bridge `TerminalOpen/Write/Resize/Close/List` + `seelex:terminal` 事件；页面不新增端口 |

**详情子页**（页面显式打开，不参与跳转解析）：

- `session:<id>`（状态页）：会话详情，当前会话直接取同一份快照，其它会话读 `SnapshotOf` 一次，不轮询。
- `chat:<subID>`（子代理页）：会话详情，按轮分页，带自己的输入框与项目名 chip。
- `commit:<hash>` / `file:<path>`（Git 页）：提交改动文件列表（只读、不伪造行级 patch）与工作区更改文件的只读预览。
- `goal-detail` / `team:<kind>:<id>` / `role:<role>` / `node:<key>`（工作台页 / 计划与子代理详情入口）：内容仍是 `index.html` 的 `.right-detail-source` 常驻节点，`app.js` 的 `openDetailPage` 在页面挂载时整节点搬入、关页归还；同一时刻只保留一个详情页。`node:<key>` 的页面 id 由 `nodeDetailPageId` 从节点 key 稳定生成，渲染与端口调用沿用原节点详情（`SubagentSessionDetail`）。
- **目标详情页（`goal-detail`）的读面口径**（2026-12-18）：关页**只有一个入口**——右栏页签上的 `×`（面板内原有的 `✕` 与 `closeGoalDetail` 已退场：两个关闭入口只会让用户犹豫按哪个）；正文**嵌套不超过两层**（容器 = 分区 / 帧；tabpanel 与表格是内容，不是分组容器），旧的 `.goal-detail-frame-top` / `.goal-detail-panels` 两层纯包装已删除；分区头复用 `section-head.js` 的图标抬头；状态 / 时间 / 打点类型改用 `icon-registry.js` 已注册图标表达，可访问名称由 `sr-only` + `title` 承担。回归钉子：`goal-detail-layout.test.mjs`。

**资源 / Git 的布局**：资源页整页就是一页 `.code-split` 四态（预览 / 分隔 / 副页独占 / 28px 竖轨）；导航列在右、内容详情占左大半，宽度记忆仍是 `seelex.preview-pane-width`（无固定上限，只受页面宽封顶）。旧「隐藏工作树 / 提交记录」随三面板删除。Git 页的「工作区更改」读数只由 `page-git.js` 拉取一次并广播 `seelex:workspace-changes`，右栏概览的「变更」读数与文件详情 chip 的「看 diff」都只消费这一条事件；diff 渲染仍只有 app.js 的 `diff-view` 一条路。

**已退场（零引用门禁钉住）**：旧 `right-tabpanel` 三面板（`status` / `workbench` / `code`）、`code-pane-tabs` 的三个平级页签（工作树 / 提交记录 / 工作区更改）与旧二级弹窗（`goal-detail-modal` / `team-page-modal` / `role-session-modal` / `node-detail-modal` / `settings-modal`）均已删除。门禁测试：`legacy-status-page-zero-reference.test.mjs`、`legacy-workbench-page-zero-reference.test.mjs`、`legacy-code-page-zero-reference.test.mjs`、`legacy-detail-pages-zero-reference.test.mjs`、`legacy-node-detail-and-settings-zero-reference.test.mjs`。节点详情与设置现在都是 `.right-detail-source` 详情子页（`node-detail-page` / `settings-page`），旧弹窗 id 在 `index.html` / `app.js` / `styles.css` / `page-settings.js` 中零引用。

历史检索保留在 `#side-more` 折叠区常驻。

### 页面契约（新增页面时必须满足）

1. **页面清单只有一处**：新页面登记到 `dist/right-pages.js` 的 `BUILTIN_PAGES`（id / 标题 / 图标 / 快捷键 / mount），浮岛、页面栏、快捷键与起始引导自动获得入口；不得在 app.js 或页面里再写一份 id 表。
2. **页面模块只实现 `mount(host, ports)` → `{update(model), destroy()}`**：`update` 只接收 app.js 经 `setModel` 推进的同一份快照；`destroy` 必须取消定时器 / 订阅 / ResizeObserver，迟到的端口结果不得再写 DOM。
3. **页面不订阅 `seelex:event`、不自建快照、不轮询 `Snapshot`**；快照里没有的读数只取 [`../../docs/gui/api/frontend-ports.md`](../../docs/gui/api/frontend-ports.md) 已登记的端口，缺端口时停下来报告，不在前端自造判据。
4. **跨页打开只有 `requestPage` 一个口**；页面之间不得互相 import，也不得引用 app.js。页面自己拿不出的详情（工作台下钻、节点详情、文件预览）经各自的单一 document 事件通道交给 app.js，再由 `openDetailPage` / `openFilePreview` 打开；事件名常量只有一份。
5. **动效只走 `animateSpring` / `prefersReducedMotion`**（`spring-motion.js` / `motion.js`）；页面自带 CSS 只吃语义 token，不写过渡、不复制主题判据。
6. **删除旧面板的零引用门禁**：`legacy-status-page-zero-reference.test.mjs`、`legacy-workbench-page-zero-reference.test.mjs`、`legacy-code-page-zero-reference.test.mjs`、`legacy-terminal-page-zero-reference.test.mjs`、`legacy-detail-pages-zero-reference.test.mjs`、`legacy-node-detail-and-settings-zero-reference.test.mjs` 钉住旧 id / 选择器在 `index.html` / `app.js` / `styles.css`（以及 `page-settings.js`）中零引用；`legacy-terminal-page-zero-reference.test.mjs` 另外钉住 terminal 已从 dock 视图表移除、`#terminal-panel` 由页面（非停靠回调）承载。

### 团队面：Agent Team 面板已退场（2026-10-12 J-1a），只剩 teamwork 看板 + 角色会话只读观察面

**Agent Team 面板整块退场**（用户裁决：`@<团队>` 手动召唤**直接删除**，`@` 让给文件指代；
问题与依据见 [docs/2026-10-12-frontend-consistency-and-fixes/README.md](../../docs/2026-10-12-frontend-consistency-and-fixes/README.md) §3 J-1）。
面板的完整旧行文（员工库 / 团队库 / 员工栏 / 发言调度四块各自的事实源、交互口径、冷加载
编辑面板的字段表、提示词优化、权限边界）留 git 历史与 `docs/devlog/2026-09-15-*` /
`docs/devlog/2026-10-01-*` 各篇——下面不再复述一个已经不存在的界面。

- **删掉的**：「状态」页的 Agent Team 折叠块（`#team-section` / `#team-view` / `#team-count`）；
  渲染件 `dist/agent-team-view.js`（**已删除**：2026-10-12 J-1a）（四块表格 + 冷加载面板 + `hirePanel` / `teamEditorPanel` /
  `renderTeamMemberList` / `employeePool` 等）与它的两条测试（`agent-team-view.test.mjs`（**已删除**） /
  `agent-team-refresh.test.mjs`（**已删除**））；`app.js` 的面板状态族（`agentTeamView` / `agentTeamLibrary` /
  `agentTeamGlobal` / `agentTeamDirty` / `agentTeamError` / `agentTeamLoading` /
  `agentTeamSessionID`）与 `AgentTeam*` 面板调用（View / Library / GlobalConfig /
  MaterializeTeam / SaveTeam / SaveEmployee / InstantiateRole / SetOrder / DeleteRole /
  DeleteEmployee / OptimizePrompt 等，连同 `agentTeamRolePayload` 与「逐格装配」读数）；
  `index.html` / `chat-view.js` 里「`@` 手动召唤团队」那句提示（空态提示与 composer placeholder）。
- **保留的（团队面只剩这两处）**：
  1. **teamwork 看板**：「工作台」页的 `#team-board-section` / `#team-board-view` /
     `#team-board-badge`（数据源 `runtime.teamwork_board`，渲染件 `dist/team-board-view.js`，
     与 TUI `Alt+T` 同源投影）——**id 与数据源都不许动**；里程碑 / Work Item / teammate
     详情页与成员入口原样在此。
  2. **角色会话只读观察面**（下面两节）：入口 = 看板在编行的「当前会话」chip，渲染件
     `dist/role-session-view.js`，读数仍是 `Bridge.AgentTeamRoleSnapshot`。
- **`@` 的口径**：前端不再有任何团队口径的 `@` 文案（空态 / placeholder / sheet 注释都改了）；
  前缀位（`SIGIL_TEAM`、`SIGILS`、`SIGIL_PATTERN` 与提交路由）本轮不动——`@` 归**文件指代**，
  候选源与提交载荷的改造是后续条目 **J-1b** 的落点，本条目不建任何新入口。
- **后端面不在本条目**：`AgentTeam*` RPC 的收口归后端条目 wi-j1a-be；`AgentTeamRoleSnapshot`
  **保留且不改名**（它是角色会话读面的权威读数，与面板存亡无关）。
- **测试**：新增 `agent-team-retirement.test.mjs` 作**退场守卫**（退场资产不复存在、
  `app.js` 只许剩 `AgentTeamRoleSnapshot` 两处调用、看板与角色会话读面在场）；原面板的两条
  文件删除，其中与面板无关的 12 条（角色会话渲染 / 竖排记录表 / 草稿区 / 实时区 / 刷新键 /
  切员工）**原样搬进** `role-session-view.test.mjs`，接线口径搬进
  `role-session-refresh.test.mjs`——退场不等于把读面的覆盖一起删掉；`plugin-source.test.mjs`
  的两条面板用例（`normalizePluginNames` 对照、`hirePanel` 上限提示）随对象消失而删除，
  「两条提交路带装配」那条改写成退场守卫。
- **样式**：删面那一轮（J-1a）只删面、**不动 `styles.css`**（团队看板的样式由
  `team-board-view.js` 自带的 `TEAM_BOARD_CSS` 提供，不在 `styles.css` 里）；面板专属的死
  样式随后由 **wi-j1a-css** 收口：13.5 / 18.3 / 21 / 24 / E3 各节的退场选择器（`team-table-row`
  / `team-toolbar` / `team-rail-*` / `team-hire-*` / `team-order-*` / `team-editor-*` /
  `team-library-*` / `team-perm-*` / `team-prompt-*` / `team-member-list|item|label|drop|add|empty|edit|actions`
  / `team-cell-*` / `team-kv-list` / `team-meta-row` / `team-panel-toolbar` / `schedule-*` 等）
  按"存活侧 JS+HTML 引用数 0"**逐条证明**后整块摘除（112 条规则、净 −342 行 / −14.5KB），
  含 hover / `:focus-visible` / `[hidden]` / `@media` 内的同名规则；`team-board-*` 与角色会话
  读面仍在用的类名（`team-block` / `team-floor` / `team-floor-chip` / `team-member-name` /
  `team-table` / `team-kv*` / `team-panel`）保留。**新规则不得再造 `team-*` 前缀的"面板类"
  选择器**——面板已不在 DOM 里，那样的规则永远匹配不到；回流闸见
  `dist/agent-team-css-retirement.test.mjs`（已退场前缀在 `styles.css` 与存活 JS/HTML 里 0 命中）。

**角色会话只读观察面：刷新与切员工**：这一面是**拉取**面（权威读数是角色会话投影），配手动
刷新键；"这位此刻在干什么"另走推送路（见下）。两者不互相冒充。

- 运行详情（`renderRoleSessionDetail`）自带一枚刷新键（`data-role-session-refresh`，键上带
  `role_name` / `role_session_id` 身份，刷新原样重放）；`team.changed` 到达时若视图开着就
  重取当前目标（`refreshRoleSessionDetail`），关着则什么都不做。面板退场后，这条事件在前端
  **只剩**这一个消费方。
- 「切员工」（`renderRoleSessionSwitcher`，多名员工时才摆）：把**已存在的会话视图**的目标换成
  另一位员工，不用关掉再回列表点下一位。名册 = 团队看板的在编名单（`roleSessionTargets` 读
  `runtime.teamwork_board` 的 `members[]`，配 `teammateSessionEntry` 判定），不在前端另编一份。

**员工在做什么：实时区（2026-10-03 口径修正）**：权威读数是拉取面、配刷新键；但"这位此刻在
干什么"**不该**等这一轮跑完才看得到：

- 后端：员工做工回合（`team_dispatch` 派出的 teammate）的每次工具调用 → `RoleToolActivity`
  → 装配根（`RuntimeDeps.RoleToolCallback` = `app.HandleRoleToolActivity`）→ 会话级事件
  `teammate.tool.started` / `teammate.tool.completed`（载荷不进快照，`revision=0`）；它就是
  `subagent.tool.*` 的员工侧对称面。
- 前端：`app.js` 的 `applyTeammateToolActivity` 把帧并进按角色会话分组的**有界**缓存
  （`roleSessionLiveTools`，上限 `ROLE_LIVE_TOOL_LIMIT`），开着的正是这一位时立刻重绘
  （不跑 RPC）；`renderRoleLiveTools` 把它画成「正在做（实时）」一节（一条一步、最新在下），
  排在记录表之前。切员工时各自带出自己的那一份。
- 边界：实时区是**瞬态**（不进快照、不落盘、关掉视图即不再更新），权威记录仍是角色会话投影。
- 「这件事的会话」可分页：对话区（`renderTeammateLiveSession`）读的 `TeammateSessionLive` 是
  默认页，底部按后端读数画翻页条（`第 X–Y 条 / 共 N 条` + 上一页/下一页，`offset` / `total` /
  `has_more` 全是后端算的，前端只搬）；翻页走
  `Bridge.TeammateSessionLivePage(role_session_id, offset, limit)`，刷新键 / 实时重绘时
  **停在用户翻到的那一页**（在尾巴按默认页再读，新消息自然露出来）。判据只有一份
  （`backend/engine/assemble/runtime_teammate_session_live.go` 的 `teammateSessionLiveSlice`），前端不
  推算"还有没有下一页"。

**员工记录表：竖排（2026-10-03）**：`role-record-table` 从"车道当行、回合号当列"的横向
excel-grid 改成**一条回合一行**（行号 = seq，时间自上而下；末尾是「草稿N」行——草稿还没有
发布 seq，不能冒充第 0 回合）。两栏 = main 车道 / 它自己那条车道，四类归属不变：
`is-main` / `is-own` / `is-shared` / `is-outside`（入伙前或已被压缩掉的回合两栏都是占位 `—`）。
样式在 `styles.css` 的 `.role-record-*`（不再依赖 `.excel-grid`）。

### 页签与压缩口径（2026-09 交互改版）

- **选中页签 = 静止胶囊（2026-09-24 换代，取代纸质笔记本书签拟物）**：选中态统一成
  "同色系薄底 + 同色系重字"（`--hl-fill` / `--hl-ink`，`styles.css` 第 27 节 j），
  不描边、不加下条、不投影、不做位移——用户口径是"高亮既不是黑块 / 黑外框，也不是
  圆角 + 单边黑条"。同一套口径覆盖页签家族的五处：对话区子页、右栏页面页签、工作表页签、
  终端页签、发言调度胶囊（第 27 节 o）；库内 `inset 0 -Npx 0` 的写法已清零，
  `rgba(0, 0, 0` 只剩深色主题里的两个投影 token。
- **工作表页签并入表头（2026-10-12，F-2）**：批次"分片"从表格**底部**那条独立灰条
  （`border-top` + `--surface-2`）搬进 `.work-table-head`，成为第 4 个筛选维度
  （`.work-filter-group.is-batch` + `data-work-batch-filters`，见 `work-table.js`
  的 `renderSheetTabsHTML` / `ensureSheetsBar`）：整行占满表头宽度、与表格同宽同源，
  底部灰挡板随之消失；筛选状态与计数仍走 `batchesInScope` / `scopedRows`（裁剪逻辑
  只有一份），`activeBatch` 语义不变。`.excel-sheets` 是弹窗内**唯一的横向滚动源**，
  边缘阴影（`scroll-edges-x`）就挂在它自己身上。`.excel-sheet` 的定义/覆盖从 4 处
  收敛为 3 段职责分明（基础 / 动效 / reduced-motion），末段不再合并覆盖。
- **上下文压缩块在 状态 折叠区里，且概要有且仅有它（两轮口径叠加）**：
  2026-09-24 把 `#context-compactions` 挂回 `#status-panel` 里、紧随概要（用户口径：
  "上下文压缩内容需要放到状态的概要下面"）；2026-09-26 再收窄为"概要有且仅有压缩栈
  表格"——同区的英文作用域说明删除，卡片改表格。折叠区默认收起，所以"按下回车到底
  动没动"改由视图侧兜住：`app.js: repaintCompactions` 见到本轮门禁进度就
  `revealStatusPanel()` 打开折叠区（只开不收），历次记录不自动弹开（免得跟用户手动
  收起打架）；两条口径都由 `gui/frontend/dist/status-panel.test.mjs` 钉住。
  2026-10-12（F-4）再收窄条目本体：右栏只留**一行元数据摘要**（seq + 「栈顶」+ 原因，
  其余事实进 hover `title`），详细正文改走 `#compaction-frame-modal` 弹框（行内
  `compaction-stack-detail` 展开下线，`data-compact-open` 只用来取该行的 `frame_ref`）；
  门禁过程删掉借来的 Plan 轨道，只留逐关耗时清单。
- **状态 / 账户两个折叠块默认收起**：`index.html` 里 `#status-panel`、
  `#accounts-section` 都不带 `open`，展开才拉数据。避免右栏一进来就被两张长表占满。
  （第三块 `#team-section` 已随 Agent Team 面板退场删除，见「右栏页面体系」一节。）
- **设置按作用域分层（2026-10-25；2026-12 页面化）**：全局设置收在设置页面里，
  分类导航为 外观与背景 / 模型与账户 / Agent 与记忆 / 工作台与终端 / 诊断与记录。
  账户增改走 `#account-add-modal`、删除走 `#account-delete-modal`。项目工作环境表与
  SSH / 远端项目管理已随远端能力删除，不再有对应前端入口。
- **对话里的 EXEC / ADVISOR 元数据（2026-10-28：视觉角标退场）**：两个 agent
  的 provider role 都是 `assistant`，`components.js` 仍保留 `role_name` / `round_id`
  供轮轴摘要、排序与测试使用，但对话正文不再显示 EXEC/ADVISOR、轮次、时间、
  message id 或 agent/model 路由行。**用户自己的输入气泡
  无边框、无实色，只有一层极淡的半透明底**（2026-07 用户口径，两版试错后定稿）：
  `.message.user .message-body` 不声明 `border`、不铺 `var(--surface)` 实色，改用
  `color-mix(in srgb, var(--surface) 45%, transparent)`——深色皮肤下比背景亮一档，
  浅色下比背景白一档，轮廓由那层淡底自己透出来。用户的原话是"两侧不要那两条
  竖线"：①只删 background 什么都不补 → 容器不存在（"你把气泡删了"）；②补 1px
  边框 → 就是那两条竖线。见 `dist/user-message-bubble.test.mjs` 的三条闸
  （无 border / 非实色 / 透明度 ≤50%）。
- **会话条目紧凑 + ⋯ 浮层菜单（2026-09-15 二改）**：条目只留"标题 + 状态"两段，
  行高 24px、内边距 1px 4px（`--row-min-h` 只管团队表格，不跟着一起缩）；⋯ 按钮
  **常驻**在行尾（不再 hover 才显形），点开的是挂在 `document.body` 上的浮层菜单
  `#session-menu`（`position: fixed`，所以不被左栏滚动容器裁掉；下方放不下会翻到
  上方，左右夹在视口内）：置顶 / 取消置顶、分支出新会话、删除会话三项带文字标签。
  菜单项与行内动作同源（同一批 `data-*` 键），点击经
  `dispatchSessionListAction` 走同一条分派；`state.openSessionMenu` 仍是唯一开合
  状态，重绘后 `syncSessionMenu()` 按新的 ⋯ 按钮重新贴位，滚动/缩放/Esc/点外部一律
  关闭。
- **左右栏收起按钮在栏内（2026-09-15 改版）**：收起/展开不在顶栏，而在每条栏自己
  的 `.panel-rail-head` 一行里，图标是 `chevron-left` / `chevron-right`（展开态与
  收起态各一枚，`html[data-left-collapsed]` / `[data-right-collapsed]` 由 CSS 切换
  显隐）。收起后每条栏仍保留 26px 窄脊 + 那枚按钮（可达、不占位），Ctrl+B /
  Ctrl+J 与 `seelex.*.collapsed` 记忆不变。
- **外壳承载环境渐变（2026-09-24 换代后）**：`.app-shell` 铺一条等亮度竖向渐变
  （`--shell-gradient`，每套皮肤深浅各一条），顶栏与左右栏透明透出它、中栏是盖在
  渐变上的"纸"；面板之间的层次仍靠各自的 `surface` 与 1px 发丝接缝，不靠辉光。
  右栏页面页签条没有装饰性渐变。

## 输入前缀（sigil）与命令面板

composer 的输入前缀是一份**跨前后端契约**，前端只消费不发明（权威表与理由见
[docs/gui/modules/shell-and-interactions.md](../../docs/gui/modules/shell-and-interactions.md)
第 6 节与 `docs/gui/decisions.md` 的 ADR-GUI-021）：

| 前缀 | 作用 | 候选来源 |
|---|---|---|
| `/` | 补全列表列命令 + Skill；当前会话可见工具可按 `/tool <JSON>` 直接执行 | `Bridge.Suggestions` / Application InputRouter |
| `#` | 切换 Plugin（含 `off`） | 同上 |
| `$` | 召回 Skill（激活） | 同上 |
| `@` | 文件指代（**尚未落地**：候选源与提交载荷的改造是后续条目 J-1b 的落点） | — |

- 内联候选由 `#inline-suggestions` 的 `.composer-suggestion-overlay` 边界绝对定位在
  composer 上方；候选数量只改变浮层自身高度，不参与表单排版，也不触发
  `--composer-h` / 对话可视区重算。回归见 `composer-suggestion-overlay.test.mjs`。
- 表在前端只落一处：`app.js` 的 `SIGIL_COMMAND/SIGIL_PLUGIN/SIGIL_SKILL/SIGIL_TEAM`
  与 `SIGILS`、`SIGIL_PATTERN`（内联建议"该不该弹"的判定）。命令面板触发器按钮
  （`index.html` 的 `data-trigger`）与内联建议共用同一组字符。
- `@` 曾用于「手动召唤团队」：该口径已随 Agent Team 面板退场删除（2026-10-12 J-1a，
  用户裁决 `@<团队>` 直接删除，`@` 让给文件指代）；`@` 提交后由后端 `team.changed`
  通告团队事实变化的那条老路因此不再有 GUI 触发点，前端也不再从提交文本里猜团队。
- 选中的建议只写回 composer，最终统一走 `Submit`；前端不执行任何前缀语义。
- `suggestionIcon` 为 `team` 类建议映射 `components.js` 的 `team` 图标。

## 定时周期任务

一级导航切到「定时任务」后，第二列展示计划票据（含「新建定时任务」按钮）：
数据来自 `snapshot.runtime.scheduled_tasks`（seelebridge 调度器状态变化经
observer → `RefreshRuntimeSnapshot` → `runtime.changed` 增量投影，见
`backend/engine/schedule/` 与 `application/assembly/service_scheduler.go`）。每条
计划固定一行（节奏 / 名称 / 状态 / 取消），提示词、工作区、权限、插件和执行参数
只在点击后进入的中栏编辑器显示；取消按钮以
`data-sched-cancel` 携带任务 ID 并调用 `Bridge.CancelScheduledTask`。

新建/编辑器落在中栏 `#scheduled-editor`，左侧计划列表保持可见。字段由
`Bridge.ScheduleTask` 提交（`scheduled-tasks-view` 不直接持有 Bridge）：
**类型只有提示词**（2026-10-07 起，`任务类型`/`命令` 两个控件已删除）；
执行方式分「周期重复」与「定时执行（一次性）」两种。

**载荷契约（别在 `app.js` 里就地拼 spec）**：字段 → `scheduled-tasks-view.js` 的
`buildScheduledTaskSpec()`（纯函数，`scheduled-tasks-view.test.mjs` 钉住）→ `Bridge.ScheduleTask`。
Wails 的绑定层用 `encoding/json` 反序列化参数（`vendor/…/dispatcher/calls.go` → `BoundMethod.ParseArgs`），
而 DTO 的 `RunAt` 是 `time.Time`：**周期模式的 `runAt` 必须是 `null`，不能是空串**——空串会让整次调用在
Go 侧执行之前就报
`error parsing arguments: parsing time "" as "2006-01-02T15:04:05Z07:00"`（2026-10-07 现场）。
两头都有钉子：`scheduled-tasks-view.test.mjs`（`spec.runAt === null`）+ `gui/bridge_test.go` 的
`TestScheduledTaskRunAtWireContract` / `TestEmbeddedScheduledPayloadDelegatedToView`。

中栏编辑器分三块：任务内容、节奏、运行装配；打开时 `.workspace.is-task-schedule`
隐藏对话、composer 和终端，关闭后恢复原会话视图。`scheduled-task-view` 的票据
主体本身是编辑入口，取消仍是独立动作；`data-sched-edit` / `data-sched-cancel`
仍以任务 ID 为操作键。

插件管理同样采用“左列条目、中栏详情”：`#plugin-list` 每行只放插件名与来源，
`#plugin-management` 展示当前插件描述、来源和 Skill 列表。这一页**只看不切**（2026 用户定调）：
点击插件只是把页面停到它上面并刷新中栏 Skill，不改进程级激活态；切回聊天时恢复原会话界面。
插件清单吃满左栏剩余高度、由 `.left-page-section` 单层滚动，**不再套 320px 块内限高**——
块内限高会把第 10 个之后的插件（例如 `office`）藏到首屏外，而界面上看不出下面还有内容。
标题行右侧的刷新键走 `Bridge.ReloadPlugins`（线上 `policy.write{op:"plugins.reload"}`），
与 agent 的 `plugins_reload` 工具同一实现：**重扫插件根**、事务式应用新增/删除/修改，
不改当前激活插件；成功后前端再拉一次权威快照。重扫面是可选端口（`contract.PluginReloadPort`），
宿主没装时刷新键返回可展示错误，不画"刷新成功"。

- **命令任务（只在 API 面）**：白名单命令的 argv 固定、不经 shell 展开，前端无法注入任意命令；`snapshot.runtime.scheduled_commands` 仍是它的展示数据源。**弹窗入口已不再暴露它**（2026-10-07：本机 dev 包里白名单为空，命令类任务根本发布不了，留着只是让人多点一次）——要看它得走 `Bridge.ScheduleTask`/`Runtime.ScheduleTask` 的 `kind="command"`，后端能力与登记（`main.go` 的 `auto_get_jobs`）原样保留。脚本依赖（`.env`、`user_requirements.txt`、`city_list.json`、chromedriver）均按其自身目录解析，调度器只提供固定工作目录与超时。
- **提示词任务（扩展点）**：提交后由后端注入的 executor 触发一次 agent 会话。落点默认**新建会话**（`session_id` 留空）：不打断用户正在看的会话，也不切视图指针；显式绑定会话时投递到那个会话。弹窗里的**工作区**下拉（`#sched-workspace`，选项来自快照的 `workspaces`，默认跟随当前会话绑定的工作区）决定新会话装配到哪个项目——空 = 不绑项目。每次触发的落点会话号回传在快照的 `last_session_id`。结果回传为「已提交/已新建会话 X 发起」状态字；异步会话的完整输出请从会话记录/事件库查询，这是当前实现的有意取舍。
- **编辑既有任务（`data-sched-edit`）**：点击计划票据主体，在中栏打开**同一个编辑器**并填好那条任务（标题/提交按钮/启用勾的文案切成编辑态）。表单回填的唯一映射是 `scheduled-tasks-view.js` 的 `scheduledTaskFormFields(task)`，提交仍走 `buildScheduledTaskSpec` —— 两条腿都是纯函数、node 用例钉住来回。提交时按编辑态分派到 `Bridge.UpdateScheduledTask(id, spec)`：后端整体替换定义（ID 不变、运行账目保留）。`session_id` 面板上不编辑，但编辑提交会原样带回，改个名字不会顺手清掉绑定。
- **装配（`#sched-permission` / `#sched-plugins`）**：任务定义里声明"这次触发用什么权限模式、装配哪些插件"。`#sched-permission` 的选项来自快照的 `runtime.permission_profiles`（后端下发，前端**不自造**模式名），默认空 = 后端按 **confirm** 处理（没人可问不等于全放行）；插件是**多选**，选项来自 `runtime.plugins`，空选 = 继承宿主当前激活插件。两格都由 `renderScheduledAssemblyOptions` 填充、经 `buildScheduledTaskSpec` 原样送出（载荷字段 `permission_profile` / `plugins`），判据与默认值只在后端一份；任务票据只展示节奏/名称/状态，装配在编辑弹窗里改。

- **周期重复**：以「每 n 分钟/小时/天/周/月」表达（`period-row`：数值 + 单位下拉；
  提交时换算为 `interval` 纳秒并附带 `periodUnit`/`periodValue`）。month 由
  调度器按日历月推进、月末日期自动钳制；无周期单位的旧任务回退到
  `interval_seconds` 秒级展示。
  - **周期锚点**：`开始时间`（`HH:MM`）对 day/week/month 开放，`每周` 另给
    `星期几`（ISO 1=周一…7=周日）。给了锚点 → 触发落在锚点墙钟上（「每天 09:00」
    在 08:00 建就是今天 09:00，在 10:00 建就是明天 09:00）；**没给就必须勾
    「每个周期按当前时间」**（提交时缺这条会提示，不静默按当前时间发出去）。
    minute/hour 是子日周期，锚点行整体隐藏（后端也拒收），勾选框随之出现/隐藏。
    锚点与周期单位的搭配由后端二次校验，非法即拒（不静默降级）。
- **定时执行（一次性）**：以 `datetime-local` 选择执行时间，提交时转为
  RFC3339 `runAt`；后端要求晚于当前时间，创建即启用，执行后自动停用并保留
  记录（面板展示「定时 MM-dd HH:mm」与「一次性」标记）。

勾选框（`创建后立即启用` / `每个周期按当前时间`）是**原生控件 + `accent-color`**
（`.settings-field.sched-toggle input[type="checkbox"]`）。别让它再吃文本输入框的皮：
Pico 给"包着 checkbox 的 label"写了 `width: fit-content`、又给 `[type=checkbox]` 写
`appearance: none` + 白色勾图，两头都会被 `.settings-field input` 的
`width:100%` / `min-height:32px` / `background` 简写搅成"67×32 的浅色空方块、勾看不见"。
现场量测与修法见 `docs/devlog/2026-10-07-scheduled-task-anchor-and-toggle.md`；
钉子见 `gui/bridge_test.go` 的 `TestEmbeddedScheduledToggleHasOwnSkin`。

任务状态、白名单命令均为公开元数据，不含 secret；渲染文本全部 escape。

`Snapshot.Conversation` 是后端提供的有界窗口；**窗口截断与游标（`total_messages`/`history_offset`/`has_more_history`）全部是后端 `view_state` 的投影，增量 reducer 只负责 upsert 消息**（阶段 B2：旧实现曾在 JS 里复刻一份截断+计数规则，两边一旦漂移就会出现客户端少显示历史）。回合边界的 `snapshot.changed` 会把权威窗口带回，因此一次回合内数组最多增长该回合新增的消息数。消息 DOM 使用真实内容高度的 keyed reconciliation（2026-08-04 的 `virtual-list.js` 固定行高模型从未接入会话视图，已于 2026-12-12 随 `dist-module-reachability.test.mjs` 清理删除）。

历史分页契约（2026-09-11 收口，前后端同口径）：

- 窗口 = `[history_offset, history_offset + 窗口条数)` 的**连续区间**，窗口条数上限
  `limits.history_window`；初始窗口贴尾（`history_offset = total - 窗口条数`）。
- 顶部 sentinel 接近视口或点「加载更早」→ `LoadMoreHistory(0)`：**一页 = 一整窗**
  （页大小由后端单点决定；半页会把「窗口」和「页」两个尺寸混在一起），
  窗口整体后退一页，分页态写进后端会话可见投影（不再只写 Snapshot 镜像，
  否则新消息/工具事件一次镜像就把分页结果抹回尾部，表现为「点了加载更早，
  内容回卷，再点还是同一页」）。
- **自动翻页只在用户离开尾部时发生**（`conversation-view.js` 的
  `shouldAutoLoadOlder`）：窗口整体后退会把尾部那段移出 DOM，所以用户停在尾部时
  sentinel 的任何几何触发（容器 `display:none` 后重新显示、侧栏压缩、布局抖动
  把 sentinel 带进 `rootMargin`）都不得翻页——否则"最新消息"会在用户没做任何
  操作的情况下从 DOM 消失。「加载更早」按钮走宿主命令，不受这条限制。
- 回看更早历史期间（`history_offset + 窗口条数 < total_messages`，前端判据
  `historyWindowed()`）：尾部新消息不再把窗口拽回尾部，也**不会**被追加进
  列表（那会在窗口与尾巴之间插出断层）；`message.added` 只记为已应用。
- 历史栏因此常驻两个动作：「加载更早」（`has_more_history`）与「回到最新」
  （`LoadLatestHistory`，窗口重新贴尾并带回回看期间的新消息）。
- 滚动恢复按**消息 key 锚定**（记住视口顶部第一条消息，更新后按回原位），
  而不是 `scrollHeight` 增量——窗口整体后退时高度几乎不变，增量算法会把
  用户甩到别的位置。锚点已被截掉时退回增量算法。

对话区聊天视图（`components.js` + `conversation-view.js`）按 Codex/Qoder 式
分离「对话与轨迹」：LLM 正文保持内联且不使用卡片外框；Think 不在对话区显示，
只在轨迹页按需展开。连续工具调用组成一个稳定 key 的工具域：折叠时只露最新一条
（角标显示该域调用次数）；新工具到达时旧摘要被最新摘要从下方滚入替换，整块
不重建。展开域后整段工具条目都在这一个**固定高度的滚动窗口**里（约 7 行高 + 右侧细
滚动条，`overscroll-behavior: contain`）——一段连续工具过程能长到几十次（后台测试轮询、
大目录扫描、修复循环），条目一条都不藏、按执行顺序排着，用户上下滑着看；窗口高度有界，
对话流因此不会被一堵墙顶走。增量重绘会把滚动位置还回去（贴底就继续跟最新，翻到上面看
历史就不打扰）。再点单条才看到圆角容器内上下排列的 IN/OUT 滚动区。消息 ID / seq ID、
EXEC/ADVISOR、轮次/时间和 agent/model 路由行都不再出现在正文。抽屉内可直接跳到轨迹页并定位记录；聊天区右侧的对话导航轮轴是一条
**问答刻度**（对齐 Codex 右侧滚动导航）：**一条刻度 = 一条用户输入**，全量索引
按固定步长等距铺开，当前输入用主信号色加长、其余压暗；点击刻度即跳到该问题
（回答正好在它下面铺开）并闪烁定位、悬停出问题摘要、键盘支持上下/翻页/首尾，
拖动或点击轨道空白处按内容比例滚动。静止时所有刻线等长，只有指针进入轨道时
才产生局部波浪；指针离开后立即回到静态尺身。没有用户输入时不渲染刻线，但保留
导轨几何，避免容器高度塌成 0。类型与摘要来自渲染层写入的
`data-wheel-kind`/`data-wheel-label`。
轨迹子页仍保留全部工具 IN/OUT 与思考全文，不做压缩。

块与块之间的**邻接圆角**（F-6）：对话列里的块就是 llm 正文块（`.message`）与工具调用
行（`.tool-run.tool-call-row`）。渲染期按邻接算出融合与否——不同类（llm ↔ 工具
调用）始终融合（交界两侧圆角置 0、间距归零，外侧角保留圆角）；同类默认不分割，换轮次
（`round_id`）或换角色归属（`role_name`）才算分割（两枚块圆角相对、保留间距）。判据挂
成中介类 `is-joined-above` / `is-joined-below` / `is-joined-both`，同时写
`data-joined-above` / `data-joined-below`，`styles.css` 只消费这些类、不认别的信号。

回答里需要图表/示意图时，用显式标记的围栏块让前端渲染 HTML：

````text
```seelex-html title="任务耗时分布" height=320
<svg viewBox="0 0 100 40">…</svg>
```
````

渲染规则是固定的安全契约（实现见 `html-embed.js`）：HTML **只进沙箱 iframe**，
永不注入应用 DOM；`sandbox` 只给 `allow-scripts`，不给 `allow-same-origin`
（两者同给等于没有沙箱），因此块内脚本拿不到宿主 DOM / storage，也够不到
Wails bridge；srcdoc 自带 CSP（`default-src 'none'`、`connect-src 'none'`、
只允许内联样式/脚本与 `data:` 图片）断掉网络出口；不给表单/弹窗/顶层跳转。
块内附「查看源码」（转义文本）供用户核对。普通 ```html 围栏仍然是源码块，
不会被执行。

### 块内交互与跨帧动作

块内交互默认**留在帧内**，不需要任何协议：CSS `:hover/:focus`、点击改类、内联脚本改 SVG
DOM、SMIL/CSS 动画、`<foreignObject>` 里的真控件、指针拖拽都实测可用（探针页
`tmp/svg-interactive-probe{,2,3}.html`，结论见 devlog `2026-10-03-svg-embed-interactivity`）。
两条兜底默认写在 `EMBED_BASE_CSS`，都用 `:where()`（特异性 0，作者写自己的规则即可覆盖）：
`:where(svg text){pointer-events:none}`（标签压在图形上会**吃掉**点击）与
`:where(svg rect,…){transform-box:fill-box}`（CSS `transform` 的参考框，否则 `rotate()`
绕画布中心转）。

要"画布里的动作变成宿主动作"，反方向只有 `postMessage` 一条路，且只能是白名单动作：
`ask-agent`（向本会话发一条请求）、`fill-composer`（只写输入框，绝不发送）、`copy-text`、
`open-source`。声明式写法
`<rect data-seelex-action="ask-agent" data-seelex-payload='{"text":"…"}'>` 由桥的文档级委托
接住，模型不必为"点一下"写脚本；也可用 `seelex.emit(action, payload)`。`ask-agent` 是"有后果"
的动作，要三道闸门同时过：围栏写 `interactive=1`、块内刚发生过真实点击/按键（1.5s 内）、
宿主限流未触发。内置浏览器页（`page-web.js`）没有围栏这一层，换成宿主侧手势证明 `hasPageGestureProof`（浏览器手势读数，页面脚本伪造不了）。限流对 `copy-text` / `fill-composer` / `open-source` 同样生效。约束没变：不联网、够不到宿主 DOM / storage / bridge、`window.open` 无效——
白名单之外没有第二条路。

### 块内配色与内置组件（2026-10-29）

块里**不要写死颜色**。宿主的颜色只有一处供源（`styles.css` + `themes/*.css`），沙箱里是
一组 `--sx-*` 缺省，真值由 `embed-theme.js` 在帧 `load` 后与每次换肤时 `postMessage` 推进来
（帧是 opaque origin，读不到宿主变量）。因此**换肤不重建 srcdoc、不重载帧**，块里的滚动
位置、选中态与正在播的动画都留着。

- **跟随皮肤 × 明暗**：`--sx-bg` / `--sx-panel` / `--sx-surface` / `--sx-surface-2` /
  `--sx-border` / `--sx-border-strong` / `--sx-text` / `--sx-text-strong` / `--sx-text-soft` /
  `--sx-muted` / `--sx-faint` / `--sx-accent` / `--sx-on-accent` / `--sx-code-bg` /
  `--sx-radius*` / `--sx-font-ui` / `--sx-font-mono` / `--sx-duration-*` / `--sx-ease-*`。
- **只随明暗、不随皮肤**：`--sx-warn` / `--sx-danger` / `--sx-ok` / `--sx-info` 及
  `--sx-tint-*` / `--sx-border-*`。它们在宿主里就是 skin-independent 的 `--status-*` 一族——
  "警告"换皮肤也还是那个警告色，不会被品牌主信号染掉。两张映射表必须不相交（测试钉住）。

**内置组件**：`<article>`（卡片，带 `<header>/<footer>`）、`<button>`/`role="button"`、
`<table>`、`<progress>`、`<details>`、`<code>/<pre>/<kbd>/<mark>` 直接按应用口径出形；别名
`.sx-card` / `.sx-btn`(+`-primary`/`-ghost`) / `.sx-chip`(+`.is-warn`/`.is-ok`/`.is-danger`/
`.is-info`) / `.sx-row` / `.sx-stack` / `.sx-meter`(+`.sx-meter-fill`)。每条规则都在
`:where()` 里（特异性 0），作者写自己的样式永远赢——预置只兜底、不夺权。

用例：`html-embed.test.mjs`（token 两套、语义色不由品牌色派生、组件层存在且都是 `:where()`）、
`embed-theme.test.mjs`（映射表、读取回落、值清洗、继电器）、`embed-buffering.test.mjs`
（加载态时序与淡入淡出）。

样式分三层，改外观前先确认改哪一层（顺序不能换）：

1. **组件库**（`vendor/pico.min.css`）= 元素基线与通用组件皮。它只作用于没被
   类选择器覆盖的元素，所以引入它不会推翻既有外观；
2. **Seelex 样式**（`styles.css`）= 语义 token + 组件样式，并把 `--pico-*`
   桥接到 token（"组件库桥接"段），因此第三方组件跟随皮肤换色；
3. **皮肤包**（`themes/<skin>.css`）= 只覆盖**品牌 token** 的换肤层（"皮肤"与
   "深浅"在设置的「外观」区各自一排卡片，两条轴互不耦合：深浅给中性基座，
   皮肤给主信号与环境渐变）。组件结构不动。

控件尺寸走 token（`--control-h-sm/--control-h/--control-h-lg`、`--row-min-h`），
图标按钮、徽标、输入框、页签、主次按钮、列表行统一取这几个值——同排控件不再
高低不齐；右栏团队区的动作按钮固定最小宽度，窄栏里不会把"删除"挤成竖排。
微标签（数据/序号）下限 10.5px，正文 13.5px。

**引入组件库必须注意 role 语义冲突**：Pico 把 `[role=group]` / `[role=search]`
当作它的"输入组合"组件（`display:inline-flex` + `width:100%` + 子项
`flex:1 1 auto`），而 Seelex 用同一个 role 表达语义分组。凡是自绘的分组容器
（`.context-axis`、`.effort-control`、`.work-todo-status`）都要在"Pico 的 role
组件归位"段里显式还原布局，否则会出现"标题与轨道被排成左右两栏、轨道塌成窄
条"这类比例错乱。新增带 role 的容器时，先检查它是否被组件库命中。

对话列与上下文轴同样按这套节奏收口：消息块间距 26px、折叠头 34px；对话区
不再展示 Think，只保留回复正文与最新工具类型（30px 高）。上下文轴用 40px 标签列
+ 9px 轨（可见条 4px），记录块至少 4px 宽；拖拽选区覆盖整条轴，并在轴头报告记录区间。

**不要用高特异性通配链剥按钮样式**：``.app-shell button:not(...):not(...) { border:0;
background:transparent }`` 这类规则特异性高于自绘控件的类规则，会把上下文轴块
`.axis-segment`、关闭按钮 `.axis-detail-close` 的底色边框一起剥掉（表现为"轴上有
内容却看不见"）。要归零就归零"外边距/默认宽度"，颜色与边框交给各自的类。
上下文轴块的颜色用高对比中性 `color-mix(--text-mid, --code-bg)` 实色而不是
10% 透明度的 `--tint-*`：一条轨道可能装几十上百个窄块，透明底色在浅色/深色
皮肤下都会退化成点。选中范围用 `--accent` 薄底 + 两侧边界表达。

**反过来，自绘的"文本按钮"必须自己抹掉组件库那张皮**：pico 的 `button` 背景走
`--pico-primary-background`，而 Seelex 把它桥接到 `--accent`。所以一枚只有裸类名
（没有 `.text-button` / `.stack-button` / `.tree-file` 这类皮肤类兜底）的按钮，实际
拿到的是一块 `--accent` 实心底；它的文字色若是 `--text-strong`，整枚按钮就是一块
读不出字的色块。现场：提交记录的「提交标题」（`.git-log-subject`，浅色皮肤下
`--accent` 与 `--text-strong` 同为 #1f2328）在右栏渲染成一条黑条——点得开、hover
有反应，就是没有字。口径：文本按钮一律写
`padding: 0; border: 0; background: transparent`（`.git-log-hash` /
`.git-commit-path` / `.changes-path` / `button.team-library-name` 都这么写）；
`text-button-chrome.test.mjs` 会扫出所有"裸类名 + 没有任何 background 规则"的按钮，
新加一枚忘了抹皮的按钮会当场失败。

**弹窗卡片要自己封顶 + 自己滚**：`.modal` 是 `place-items: center` 的 `fixed` 网格、
自己不带 `overflow`，卡片一旦高过视口，上下两端就被切在屏幕外，滚轮没有落点、底部
按钮永远点不着。设置面板（`.settings-card`：存储 / 外观 / 终端 三段）就踩过这条——
`max-height: min(760px, calc(100vh - 48px))` + `overflow-y: auto`
（口径同 `.runtime-card`）是能滚到「保存并切换」的唯一路径；遮罩不再复制第二份滚动。
`settings-modal-scroll.test.mjs` 钉住这三件套。

对话区顶部是主视图页签条（`.conversation-tabs`，本地 UI 状态）；「对话 / 轨迹」
两个会话子页可以留在主视图，也可以与右栏任一子页置换后停靠到右栏。会话类
页面在主视图激活时显示底部输入框，其它主视图全宽展示时不遮挡。
「轨迹」子页把同一份 `Snapshot.conversation` 投影为 Network 风格的响应日志：
先按响应类型分类（输入 / LLM / 工具 / 错误 / 系统 / 通知；`role=system` 与
`kind=system` 独立成「系统」轨），工具请求与 `tool_result`
按 tool id 配对为一行（IN/OUT、状态、耗时、大小、`result_ref` 截断读回）；
同一 `tool.id` 的重复 start（旧 live/cold 投影残留）只保留一条，不能膨胀工具域；
窗口信息使用 durable 坐标，`role=system` 引导行不参与「已加载窗口 / 会话共」
的比较；
过滤条按类型筛选并带计数，展开详情复用 `io-panel` 交互契约（复制/展开/
`ToolResultContent` 分页读回）。轨迹数据纯前端派生，不新增后端契约；子页
未激活时只缓存数据面（懒渲染），增量事件到达时重新投影。顶部上下文轴在
六条响应类型轨之外内联两条元数据轨：「前缀注入」轨（Bridge.PromptLayers
的会话级当前层，段宽=层文本占比、横跨整轴，点击开详情看全文——替代旧独立
「前缀注入」面板）、「压缩」轨（`snapshot.task.context_compactions` 的压缩帧刻度，
锚定压缩发生时会话推进位置；**每段是竖向虚线**，栈顶/当前前沿用
`--compaction-frame-latest`（浅底深灰）、被更晚压缩取代的用
`--compaction-frame-stale`（浅底浅灰）——两个 token 只是中性 ramp 的别名，
所以深色模式的倒置由深浅基座自己完成，不写第二套色值）与「分界」轨（**会话单例**：
只画当前前沿那一条竖向虚线 + 「以上 消息 …（事件 …）已被压缩」标注，历次压缩各画
一条会让读者以为两条线之间那段还发给模型）。刻度与虚线都可点：详情按公开元数据
（版本/原因/来源/被压区间/时间）如实展开，并给出「压缩帧正文」入口——正文不进快照，
前端按记录里的 `frame_ref` 经 `Bridge.ToolResultContent` 分页读回（同一个分页组件，
不再把用户指向模型侧工具）。system prompt 与压缩的注入/压缩均可 trace 到轴上，
粒度到会话级当前层与每次压缩事件）。

右栏「状态」页的压缩概览**已从前端下线**（2026-12）：压缩栈表格、逐关耗时清单与
「压缩帧正文」弹框都已删除，前端只保留对话区底部状态栏的 `compacting / async compact`
徽标；压缩记录仍随快照下发，按栈/ref 检索走 `Bridge.ToolResultContent` 的后端能力。
轨迹压缩详情与对话区分界共用同一份口径函数（`dist/compaction-format.js`，含栈序
`compactionStackOrder` 与前沿 `compactionFrontier`）：区间只取记录里的边界字段
（`message_from/to`、`event_from/to`），绝不用 `messages_before`（装配前的引擎历史
条数）冒充"压缩前 N 条消息"。

子代理增量递归更新 `runtime.plan.nodes`：`subagent.changed` 替换完整节点，
工具 started/completed 按 ID upsert `node.tool_events`。Plan 支持
`worktree_creating`、`rebasing`、`merging`；工作表格子代理行经「详情」打开
节点详情页（会话、上下文快照、节点时间线、工具输入/结果/错误与功能打点
表——tasklist 的 `task_check_node` 检查点和子代理工具活动由同一事件投影
驱动）。reducer 采用路径级结构共享（`mapPlanNodePath`）：未命中分支复用原
对象，不整树深拷贝；WorkView 组合只重建领域 Board 对应的行。

详情页另有「上下文」标签：展示 `SubagentSessionDetail` 返回的子代理结构化上下文快照（Goal/Progress/Findings/Decisions/Constraints/PendingWork/MessageCount/TokenEstimate，运行中实时导出、结束后快照），与会话记录、工具活动共同构成运行过程的可核验证据面；快照只含公开证据，不含 prompt 原文或秘密。

后台作业行（工作表格里 `async:<句柄>`，例如 `bash_bg` 跑起来的后台测试）的「会话记录」画的是 `SubagentDetail.async` 这一格：状态 / 已输出字节 / 行数 / 退出码 / 命令行 / 日志路径，加一段**有界实时输出**（执行域日志末尾的 16KiB 窗口，每 1.5s 跟随刷新；不推进 fetch 游标、不进模型上下文）。这类行没有会话也没有上下文快照，所以「上下文」标签如实说明原因；句柄已不在登记表（结束被驱逐/已销项/进程重启）时显示「不在登记表里」，**不编造读数**。取不到详情时面板画的是失败原因，绝不停在「加载会话记录…」——占位当终态就是界面在撒谎（2026-10-29 用户实测回归）。

Plan 渲染是树状布局（不是扁平 DAG）：`plan-dsl.js` 的 `layoutPlanTree` 从无入边根节点做 Kahn 拓扑分层（level = 到根最长路径），节点按 `treeIsLast`/`treeAncestors`（末子标记 + 各层祖先是否续行）交给 `tree-fork` 画缩进轨——末子是圆角弯头、非末子整行竖线、祖先还有后继兄弟才续行，**不再用字符画连线**；多入边节点（菱形 join）采用「主路径树 + 旁路标记」策略——树父节点取入边源中层最深者，其余入边渲染为「旁路」chip 引用，节点只出现一次、不死循环。无 edges 的 Plan（纯 children 嵌套）保留旧缩进契约；Kahn 未访问的环内节点按根扁平处理（环防御，深度有界）。节点卡片能力（打点表、详情页、工具活动）原样保留。子代理树（`renderSubagentTree`）共用同一套树轨。

工作表格的 `subagent` 阶段与左栏代理树/拓扑同源：节点来自 `agent-tree-source.js`
（hub `execution.subagent_list` 回执 + 权威会话目录），前端不再读进程内内存树。
行显示状态着色（running/done/failed）、标题、Assignee 与 parent dependency；
行「详情」打开节点详情页。里程碑条目按回执的 `milestone_id` 分组：非空挂里程碑
节点，为空直接挂上级会话。节点不在活跃 Plan 里时（计划已清除）详情页回退到
同一份代理树投影，会话记录/上下文仍由 `SubagentSessionDetail` 承载。

`subagents_dispatch` 是**后台作业派发**：调用立刻返回每个子代理的句柄，工具卡不会停在"等结果"上。产出按句柄取回（`job_output(handle, consume=true)`；一批一次等用 `handles`），过程用 `op=observe` 看、提前终止用 `op=kill`；Plan 节点则是更细的进度证据面。renderer 不把兜底的整批正文（summary 节点输出）当作完整审查结果的替代品——单个子代理的完整产出在它自己的句柄里。

点击新建会话只调用 `BeginNewSession` 进入编辑草稿：草稿从新建即持有早分配
的真实 SID（`HasSession=false`，不建引擎 bundle）。「任务会话」是真正未关联
的会话——`BeginNewSession` 会清空上一个会话继承的项目绑定（项目地址、资源
管理器文件树/提交记录不再显示），第一次提交真实对话后 Application 用同一
草稿 ID 物化，并以首个问题作为列表标题。「工作区会话」先进入未关联草稿、
再在草稿上 `BindWorkspace` 绑定所选工作区，首次提交物化到该项目。草稿
未发送正文由渲染层输入防抖写后端（`SaveComposerDraft`），重启后随
`seelex:ready` 的 `snapshot.session.composer` 回填输入框。

`beginNewSession` 只做「调命令 + 重拉快照」：会话目录的收敛由 Bridge 在命令返回前等刷新回执保证（见 `gui/README.md` 的 Bridge 契约），前端不再在列表为空时回填上一次目录并延时重拉——那是在 renderer 里伪造业务状态掩盖异步竞态。

「任务会话」与「工作区会话」共用同一对切换呈现开关（`enterSessionSwitchLoading` / `exitSessionSwitchLoading`，判据仍是既有 `state.resumingSessionID` 守卫）：点击瞬间就把旧会话正文换成 switching 骨架并锁输入——切换的第一帧就有反馈，长会话的整树拆除发生在等待窗口最前面；守卫窗口里旧会话的流式增量经既有 `switching` 分支全部落到骨架行上，不再按 50ms cadence 逐帧全量重绘长会话。窗口结束按权威快照恢复正文与侧栏（失败同样恢复到旧会话）。回归钉子：`new-session-switch-loading.test.mjs`。

右栏「后台浏览器」页（`dist/page-browser.js`）消费 `browser.projection` 实时帧；
人工接管横幅的「已完成，继续 / 取消」把投影帧所属 `session_id` 一并交给
`__seelexBrowserBridge.onResolveHandoff(requestID, action, sessionID)`，`app.js`
再以 `invoke("BrowserResolveHandoff", sessionID || 当前会话, requestID, action)`
调用 Bridge——会话 ID 不得丢失，否则板无法路由到拥有浏览器的会话宿主。
回归：`page-browser.test.mjs`。

## 安全和身份规则

- 所有模型/工具/用户文本在进入 HTML 前 escape 或经过受控 Markdown renderer。
- 禁止执行 raw HTML、危险 URL 或任意脚本。
- session/project 名称只显示；按钮 `data-session`、`data-ws` 必须保存 ID。
- 草稿 session 从新建即持有早分配真实 ID；只有输入过 composer 才随 record
  落盘并常驻左侧列表（`status=draft` 行，点击恢复同一草稿）；草稿行不允许
  delete/binding，物化后按正式 Session 处理。
- DSN、API key 等秘密不能进入 renderer state。
- system prompt、其装配结果和层摘要不能进入 renderer state；Runtime 面板只显示模型、Provider、Plugin、Effort、工具和 Plan 等可公开诊断信息。

## Review 指南

- Event delta 是否可能重复应用或越过 revision floor。
- DOM key 是否稳定，streaming 时是否无意义重建大列表。
- `innerHTML` 数据是否全部 escape。
- Plan 点状态更新是否来自权威 JSON，而非仅靠 CSS 本地猜测。
- 新 Bridge 调用是否处理 rejection 并恢复 optimistic UI。

## 测试

```text
Get-ChildItem gui/frontend/dist -Filter *.js | ForEach-Object { node --check $_.FullName }
node --test gui/frontend/dist/*.test.mjs
go test ./gui -count=1
```

右栏页面体系的最小门禁：`right-pages.test.mjs`（七页注册表 / 未知 id 回落 /
Ctrl+1…7 / 页签可关 / 起始引导 / 让位无宽度过渡）、七个 `page-*.test.mjs`
（页面消费端口、不订阅事件流、详情子页在页面内渲染、`destroy` 清理）与
`legacy-*-zero-reference.test.mjs`（旧面板 / 旧弹窗零引用，其中
`legacy-terminal-page-zero-reference.test.mjs` 钉住 terminal 已迁成第七个内置页）、
`app-imports-resolved.test.mjs`（`app.js` 引用的兄弟模块导出必须出现在导入块，
钉住「详细对话查看」漏导入 `requestPage` 的回归）。

**渲染性能台架（真实浏览器）**：```node --test``` 里的假 DOM 只能证明逻辑对不对，证明不了用户等多久。
帧耗时、强制布局次数与主线程阻塞时长一律在**真 Chrome/Edge** 里量（真实布局/样式/合成）：

```text
node gui/frontend/bench/run-bench.mjs --label before   # 帧耗时/击键/粘贴分位 + JSON 落盘
node gui/frontend/bench/profile.mjs --count 1050      # 单帧 CPU profile（谁在吃时间）
```

台架加载**真实 index.html DOM + 真实 styles.css + 生产模块**（```createChatView``` / ```createConversationView``` / ```renderConversationModel```），只把后端换成合成快照；结果写到 ```gui/frontend/bench/results/*.json```，口径与前后对比见 [```docs/2026-12-04-gui-perf-e2e/report.md```](../../docs/2026-12-04-gui-perf-e2e/report.md)。

`runtime-events.test.mjs` 验证 Wails runtime 延迟就绪时不会漏绑或重复绑定。`event-chain.test.mjs` mock Wails `seelex:event` 并验证主代理/子代理工具完成状态和权威 `runtime.full_access` 通过 `createGUIClient`/`protocol.js` 后可见，且连续事件不会退化为 Snapshot reload；主代理工具卡明确断言完成后不再显示 `Waiting for output…`。
`agent-conversation-view.test.mjs` 钉住三类 agent 会话共用主会话消息/工具组件、同一
`createConversationView` 动效入口、同一四行加载骨架和唯一 composer 模板；并静态断言
Work Item / 子代理详情已切到统一面板、不再恢复第二份执行记录列表。
`motion-contract.test.mjs` / `shape-spacing.test.mjs` 钉住 token、属性白名单、
圆角与单侧 margin 禁令、reduced-motion 和视图进入/退出节奏；
`spring-motion.test.mjs` 钉住阻尼比分类、进入的受控过冲、退出不回弹和
`linear()` 曲线终值；`motion-contract.test.mjs` 同时确认弹层、抽屉和视图
进入退出调用 `animateSpring`，不再使用普通关键帧闪现。
`stream-cadence.test.mjs` 覆盖 50ms 合并、100ms 进入、150ms 退出、terminal 尾包
与 app 接线；`tool-running-motion.test.mjs` 覆盖唯一 activity 与终止态停表；
`trajectory.test.mjs` 覆盖左表右详情、JSON 入参/出参、过滤/分轨/分页与转义。
`multi-session-switch-freshness.test.mjs` 复现「多会话 + 单会话进行」的正文冻结：
切到另一会话后新订阅 `delivery_seq=1..N` 的流式增量必须落地并回报宿主，不得被
旧会话水位吞掉或退化为整份刷新。
`session-switch-stale-event.test.mjs` 复现「热会话切换时而灵时不灵」的迟到事件
竞态（热→热 与 热→冷）：切换竞态中旧订阅/旧视图的迟到事件不得推进新订阅的
applied 水位——否则新会话 `delivery_seq=1..N` 会被误判为重复静默丢弃，正文冻结
在基线直到下一次整份刷新或再切换一次。配套 `protocol.test.mjs` 断言视图外事件
丢弃但不推进水位。
`work-table.test.mjs` 覆盖工作表格归一化、多维表格渲染（含转义）、todo 三态
控件与打点表；`board-domains.test.mjs` 断言四个领域的增量组合与水位传播，
`protocol.test.mjs` 覆盖旧 `worktable.changed` 已退出增量白名单；
子代理事件复用未命中分支节点
（结构共享，无整树深拷贝）。`git-log-view.test.mjs` 覆盖提交记录归一化
（提交行/畸形载荷）、parents 泳道布局（merge 分叉与 join 收口）、SVG 分叉渲染、
截断与泳道上限提示、全部文本 escape 与复制回调，以及两层下钻（提交详情归一化与
渲染、三层推进与返回、迟到结果不覆盖新画面、没有加载器时不产生死链接、根刷新不
离开已打开的提交）；`tree-fork.test.mjs` 覆盖树轨
几何（末子弯头 / 续行轨 / 深度与缩进钳制）与泳道算法（分叉、合并、空闲泳道复用、
泳道打满丢弃、畸形载荷不出 NaN）。
`file-preview.test.mjs` 覆盖预览分派（扩展名→类型/语言）、大小格式、UTF-8/
UTF-16/GBK 解码、base64 往返与截断语义、多文件详情标签的纯函数（标签名、
打开去重、关闭切邻居/保持当前项、chip 渲染与转义），以及 `styles.css` 的 hljs
token 配色口径（至少一条 `.hljs-keyword` 规则、一份就地声明的 `--code-*` 映射、
配色只由皮肤主信号与状态 token 派生不硬编码颜色）；`file-preview-render.test.mjs`
覆盖共用的只读渲染入口（按路径分派、空/二进制/截断提示、认调用方给的 kind、
mermaid 围栏换成图表容器且库缺席时降级为源码代码块）；`mermaid-diagram.test.mjs`
覆盖 mermaid 水合契约（库缺席/渲染抛错/净化器缺席一律降级为源码代码块不白屏，
在位时写入经 DOMPurify 放行的 SVG 并收起源码块，已处理容器不重复渲染）；
`worktree-view.test.mjs`
断言文件行渲染为带路径元数据的打开按钮；`file-drop.test.mjs` 覆盖拖放纯映射（只接受工作区内相对路径——绝对路径/`..`/超长丢弃、mime 与 `text/plain` 的读取优先级、裸文件名拒绝、读取指令正文、"草稿非空只追加"的落点判定）；`file-preview-controller.test.mjs` 覆盖编辑面的控制器契约（Ctrl+S 是唯一的写盘动作、保存后读回并把基线换成磁盘的那一份、脏关闭与收起抽屉的保存选择守卫）。后端侧：`workspace/readfile_test.go` 覆盖
containment/敏感过滤/符号链接拒绝/上限钳制/截断/二进制探测，
`workspace/gitcommit_test.go` 覆盖名状态与 numstat 解析、hash 形状、提交详情集成
（改/删/增/重命名/二进制/敏感过滤、根提交、合并提交按首父、子目录剥前缀、limit
截断），以及对象库读取（工作区已改而提交内仍是旧内容、已删除文件在历史提交里可读、
大文件截断早停、目录/敏感/越界路径拒绝），
`application/assembly/integration/workspace_file_usecase_test.go` 覆盖当前工作区 root 转发与
后端缺文件端口时的降级，`gui/bridge_test.go` 覆盖 Bridge 参数转发与提交记录下钻
的前端接线。

## Context compression summary

> 2026-12 状态：右栏状态页的压缩概览（压缩栈表格 / 逐关耗时 / `#compaction-frame-modal`）
> 已从前端**下线**，本节保留为历史口径；现行前端只保留对话区底部的 compact 徽标。

Overview in the status sub-page holds **only** the compaction stack, rendered as a table: one row per successful compression, newest first, the frontier row flagged 栈顶. Each row is a **single metadata line** — seq badge (the compaction version), the 栈顶 flag, and the reason — with time, origin, compacted range and token estimate moved into the hover `title`; a single 「查看帧正文」 button opens the resizable `#compaction-frame-modal`, where the body is read back by reference (the body stays in the session content store and is paged through `Bridge.ToolResultContent` / `frame_ref`). There is **no inline expansion** any more: the `compaction-stack-detail` row-drop path is retired, and `data-compact-open` only carries the array index used to resolve that row's `frame_ref` at click time — the open state itself is keyed by (session, `frame_ref`). The English scope sentence that used to sit in the same section is gone (the project name, root path and the status table already carry it), and the card list it shared the section with is replaced, because free-layout cards misalign in a ~300px rail. Prompt text, tool payloads and raw conversation history are still not part of the snapshot.
The trajectory axis marks each frame with a **dashed** vertical tick — frontier frame in `--compaction-frame-latest`, superseded frames in `--compaction-frame-stale`; both alias the neutral ramp, so the dark-mode inversion needs no second palette — plus exactly one cut line for the current frontier, captioned `以上 消息 …（事件 …）已被压缩`, so the compacted prefix reads as a boundary rather than a bare tick. In the conversation column the same frontier is a dashed separator whose chip states in visible text that the messages above it remain readable and are simply no longer sent to the model.

A compression round is also visible **while it runs**. The backend publishes `compaction.progress` (one frame per gate, exactly one terminal frame; session-routed, `revision=0`, so it never enters the snapshot) and the right column renders the **per-gate duration list as the only gate presentation** — the plan-board track it used to borrow is gone, since a round is over in tens of milliseconds and a bar would only flash full. The block itself lives **inside the 状态 fold, right after 概要** (user口径: “上下文压缩内容需要放到状态的概要下面”); because that fold starts collapsed, `repaintCompactions` reveals it (`revealStatusPanel`) whenever a round is in flight — records alone never force it open, so a manual collapse is not fought back (`gui/frontend/dist/status-panel.test.mjs` pins both halves). Two properties make the round readable rather than a single green flash: the explicit path (`/compact`, `compact_context`) emits a **begin frame before the first expensive step** — the round has two silent stretches otherwise, the judge gate (22–40 ms on a 640 KB fixture: two whole-request token estimates, full accumulated context + engine cache peak) and the frame gate (15–19 ms) — so pressing Enter gives feedback immediately instead of "no reaction"; and every frame carries the wall-clock milliseconds of the segment that just finished (`elapsed_ms`, 0 for the begin frame), so the list answers "which gate was slow" for a round that is over in tens of milliseconds. The automatic path deliberately has no begin frame (whether to fold *is* the outcome of that estimate), which keeps the older rule intact: no fold, no progress. Gates whose segment is under a millisecond print `<1ms`; the begin frame's gate prints `进行中` and never takes a checklist row of its own — the UI never invents a duration it does not have.

The command palette (`/`) lists only what the input box can actually submit: commands and
skills. Tools are not suggestions at all (`SuggestionKindTool` and the alias-folding
`toolSuggestions` were removed) — they are called by the model behind the permission gate,
so a capability only gets a `/name` entry once it is registered as a command (compaction:
command `/compact`, model-side tool `compact_context`). Typing a tool name still gets an
unknown-command notice that says so and points at the same-capability command.

The right-column 资源页（`page-files`）的文件导航 shows the bound workspace's file tree via
`Bridge.WorkspaceTree` / `Bridge.WorkspaceFileCount` (metadata only: name,
path, type, size, counts). It replaces the former flat “Agent read files”
list; the backend `read_files` archive is still persisted as session evidence
but is no longer a main panel. 点击文件行会在页面详情位打开文件预览：内容经
`Bridge.WorkspaceFileContent` 受控读取（containment/敏感文件/忽略目录过滤、
64 MiB 硬上限 + 截断标记、二进制探测），原始字节只进预览抽屉，不进入
Snapshot/业务状态；accounts.yaml 等敏感名与 .git/node_modules/.seelex 等
忽略路径在 workspace 层直接拒绝。Git 页（`page-git`）的提交列表经
`Bridge.WorkspaceGitLog` 展示最近 20 条提交的拓扑泳道图（按 `--topo-order` 的
提交行 + 每个提交的 parents；分叉由前端 tree-fork 画 SVG，hash/作者/时间/标题
为只读元数据，不含 diff/文件内容），并可再下钻两层：点开某一条提交经
`Bridge.WorkspaceGitCommitDetail` 看这次改了哪些文件（状态/路径/重命名原路径/
±行数），点开某个文件经 `Bridge.WorkspaceGitCommitFileContent` 看它**在那个提交
时**的内容（字节读的是 git 对象库，工作区怎么改都影响不到它，也不会写回工作区）。


## 视觉换代：Qoder 基座 + 两轴换肤（2026-09-24）

默认外观从 `graphite`（铁蓝石墨 + 黄铜）换成 `qoder` + 浅色（象牙暖白外壳 + 纯白内容面，
墨黑主信号），并在 `dist/styles.css` 末尾新增**第 27 节「Qoder 基座」**（几何、密度、层级、
标签字号——只走 token，不写硬编码色值），同时把**环境渐变**（壳承载 `--shell-gradient`）
落进第 27 节 a)。

**换肤拆成两条正交的轴**（用户要求"皮肤和深浅色分开来做"）：

- **深浅（mode）** = 中性基座：`styles.css` 的 `:root`（浅色）与 `:root[data-theme="dark"]`
  （深色）给面 / 文本 / 描边 / 状态 / 半透明面 / 投影；由 `<html data-theme>` 选择；
- **皮肤（skin）** = 品牌：`themes/<skin>.css` 只给**主信号 + 环境渐变**共 8 个 `--skin-*`
  token，styles.css 桥接成 `--accent`/`--on-accent`/`--shell-gradient`；
- 两者可自由组合（5 皮肤 × 2 深浅 = 10 种外观），"加一套皮肤 = 加一个 CSS 文件 + 一条登记"，
  不改任何 JS，也不改深浅。设置页「外观」区因此有**两排卡片**（`#theme-picker` 皮肤 /
  `#mode-picker` 深浅）；`theme.js` 的落点从「6 套整皮肤」变成「皮肤 `<link>` + `data-theme`」，
  记忆也拆成 `localStorage["seelex.skin"]` 与 `localStorage["seelex.mode"]`；
- **契约收紧**：皮肤包仍"只覆盖 `:root`、不写选择器、不用 `!important`"，但覆盖面从
  "全部语义 token"收窄到 8 个品牌 token；中性 token 由深浅基座负责，`theme.test.mjs`
  对**两条轴各自的 token 清单**都有校验；
- **5 套皮肤**：`qoder`（默认）/ `graphite` / `verdigris` / `paper` / `silver`，
  **每套都有自己的环境渐变**（深浅各一条，见 `themes/README.md` 的皮肤表）；
- **文档与证据**：成因分析（五条可复现规则）、渐变色皮肤设计、逐文件改动表、静态复刻页
  与实机截图都在 [`docs/gui/design/qoder-skin/`](../../docs/gui/design/qoder-skin/README.md)。

**四栏齐边贴合（2026-10-21）**：主网格是
`一级导航 | 任务列表 | 会话/定时编辑区 | 右栏` 四个真实列；分隔条改成覆盖在
边界上的命中层，不再预留沟槽。`.workspace` 取消外圆角，列之间只保留发丝线；
边距由各自容器负责，组件不再用 `margin` 制造“缝”。

`glass` 材质皮肤按同一方向分三档：左栏 38%、对话区 66%、右栏 88%，模糊半径
同步增大，避免三块同质玻璃。所有不透明度只由材质皮肤的壳/纸规则控制，不改
深浅基座和纯色皮肤。
