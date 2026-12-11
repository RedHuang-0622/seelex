# Shell、命令和交互模块详细设计

> 状态：已实现（单 active session）
> 总体架构：[`../architecture.md`](../architecture.md)

## 1. 职责与边界

Shell 模块组装页面布局、调用 Bridge、路由客户端状态到各视图，并处理用户输入。它是 composition root，不承载协议 reducer 或会话 DOM 算法。

主要文件：

- `index.html`：语义结构和固定挂载点；
- `app.js`：Bridge 调用、组件组装、事件绑定和非会话区域渲染；
- `knob-slider.js` / `composer-knobs.js`：composer 两条运行参数拉条（推理强度 / 循环次数）的交互 Controller 与停位表；
- `styles.css`：三栏布局、弹层、状态、响应式和动效。

## 2. 页面信息架构

实现位置：`gui/frontend/dist/index.html`（app-shell 三栏骨架与各 modal 挂载点：顶栏 / 左栏 `#session-list` / 中区 `#conversation` 与 `#composer` / 右栏概览胶囊与抽屉）。

| 区域 | 内容 | 数据源 |
|------|------|-------|
| Topbar | 应用版本、常驻 Effort、连接、provider/model、token | Info + Runtime |
| 左栏 | Sessions（条目 = 标题段 + ⋯ 段） | Snapshot |
| 中区 | 历史分页、Conversation、Composer | Snapshot/Event |
| 右栏 | Project 状态（键值表）、概要、账户栏、团队看板、资料来源 | Info + Snapshot |
| Runtime modal | Runtime、Plugins、Plan、Skills | Runtime |
| Command modal | `/`、`#`、`$` 前缀搜索与选择（`@` 是文件引用，不是前缀） | Suggestions |
| Interaction modal | 审批/选择问题与选项 | Interaction |

Plugin/Skill 不常驻右栏：它们在输入框同生态位的 runtime button 中打开；右栏保留项目事实。账号是进程级事实，落在右栏「状态」子页的状态一栏之下（模块文档见
[右栏](right-sidebar.md)）；左栏只承载会话树。运行参数（推理强度 / 循环次数）是高频设置，作为两条独立拉条常驻 composer 底部，详细设计见 [composer 运行参数拉条](composer-knobs.md)。

### 2.1 会话条目（两段式）

会话条目固定两段，别再把信息塞回单行：

- **标题段**（`.session-title`）：状态点 + 完整标题（CSS 省略号按栏宽截断）+ 状态徽标。
  条目里**不出现**时间与 token——数据层也不再砍标题（`sidebar.js` 的截断函数已删）。
- **⋯ 段**（`.session-more`）：省略号按钮，点开显示原来的三个操作（置顶 ★ / 分支 ⑂ /
  删除 ✕）；同一时刻只开一条，点空白、Esc 或执行动作即收起（`openSessionMenu`）。

完整标题、时间与 token 由共享提示气泡给出：`#ui-tooltip` 一条 DOM，`[data-tip]`
（`\n` 分行，首行标题、次行「时间 · tokens」）委托触发，320ms 延迟出现，滚动/
失焦/Esc 收起。鼠标常驻与键盘聚焦都能拿到同样信息。

### 2.2 焦点与按压（拟物但克制）

- 焦点只作用于**外框**：`1px solid var(--focus-ring)` + `box-shadow: var(--focus-glow)`
  （`0 0 12px 1px`，零偏移、纯发散模糊），不描内框；输入区由容器
  `.composer:focus-within` 聚光，内部 `textarea` 的 ring 显式清掉。
- 按压是「陷进去再弹回来」：`:active` 用 0 偏移内阴影 `--press-shadow` +
  `translateY(1px) scale(.985)`（图标键 .94）；开关态（全权 / 已装配 / 已置顶）也用
  内阴影表示已经按进去。位移 1~2px、时长走 `--dur-*`，`prefers-reduced-motion`
  全关。
- 列表行级动作一律**容器委托**（会话列表、账户栏、插件列表、建议列表、提交记录、
  工作树），列表重绘不重建行级监听——这是内存口径的一部分。

## 3. Composition root

实现位置：`gui/frontend/dist/app.js`（`createConversationView` / `createChatView` / `createGUIClient` / `createComposerKnobs` 的构造点）。

app.js 在启动时构造：

- ConversationView：接收 container、clipboard adapter 和 toast adapter；
- ChatView：接收 DOM elements 与 ConversationView；
- GUIClient：接收 Snapshot loader、全量/增量 render callback 和 error callback。
- EffortControl：接收 DOM ports、`SwitchEffort` adapter 和统一错误回调。

这些依赖通过构造参数组合，协议模块不反向 import app.js。

## 4. 全量与增量渲染

实现位置：`gui/frontend/dist/app.js`（`render` / `renderIncremental` / `renderIncrementalBuffered` / `handleIncremental`）。

全量 render 更新 sessions、project、runtime、plugins、accounts、chat、plan、skills 和 interaction。

增量路由：

| kind | 更新范围 |
|------|---------|
| message/tool | Conversation、composer controls；非 delta 时更新 project count |
| runtime.changed | Runtime modal、plugins/accounts/plan/skills、project |
| interaction open/close | Interaction modal |

未知或不能归并的事件不会到此处，由 client-state 先做 Snapshot refresh。

### 4.1 消息块与工具过程块的邻接圆角（F-6）

对话列里的"块"只有两类：**llm 正文块**（`components.js` 的 `renderMessage` →
`.message`，它的"框"长在 `.message-body` 上）与**工具过程块**（`renderToolAxis` →
`.conversation-axis.is-tools`；卡内 `.tool-run` 已被 `styles.css` 抹平圆角与边框，
chip 不是块）。块与块之间是"融合成一块"还是"两枚块圆角相对"，由**邻接**在渲染期算
（只有渲染层同时看得见上一条与下一条）：`renderConversationModel` 逐行调
`blocksFuse(上一行, 本行)`，产出中介类 `is-joined-above` / `is-joined-below` /
`is-joined-both`，并同时写 `data-joined-above` / `data-joined-below`（`"true"` /
`"false"`）——宿主与测试按数据判，不靠像素量。

判据只有三条（别再加第四条）：

| 相邻两块 | 结果 |
|---|---|
| 不同类：llm ↔ 工具过程 | **始终融合**：交界两侧圆角都置 0、块间距归零 |
| 同类：同轮次（`round_id`）且同角色归属（`role_name`） | 默认**不分割**：同样是交界两侧都没有圆角 |
| 同类：换轮次 / 换角色归属 | **分割**：两枚块各自全圆角、中间保留间距 |

融合组的**外侧角**永远保留圆角——CSS 只削交界那一侧（`styles.css` 的
`.message, .tool-run` 段内就地写的邻接规则，半径仍只取 `--r-*`）。压缩分界行、未发送
草稿行、运行时活动带自成一段，不参与融合。左侧信号条按块各自保留（D4 口径：融合只
作用于顶/底圆角与间距，不做贯通竖条）。回归面：`components.test.mjs`（邻接类与
`data-*`、以及 CSS 确实消费这些类）、`consistency.test.mjs`（chip ↔ 轨迹行口径不受
中介类影响）。

## 5. 会话和历史操作

实现位置：

- 会话列表：`gui/frontend/dist/app.js`（`renderSessions` / `rerenderSessions` / `sessionListSnapshot`）；
- 提交：`gui/frontend/dist/app.js`（提交分支按 `composerSubmitPlan` 选 RPC，普通对话走 `SubmitToSessionWithReceipt`）；
- cancel/history/new：`gui/frontend/dist/app.js`（`CancelChat` / `ResumeSession` / `BeginNewSession` 调用点）。

选择旧会话统一提交 `/resume <id>`，由 Core 完成 Engine history replacement。加载更多历史调用专用 Bridge 方法并使用 anchor scroll。提交完成后清空输入（只移除**已发送的那段**——`Submit` 是异步 RPC，往返期间用户可能已继续输入；整框清空会把这段新输入一起吞掉）；运行中提交由 Core 加入队列。

输入框的编辑规则集中在 `gui/frontend/dist/composer-input.js`（纯函数 + `composer-input.test.mjs`），`app.js` 只把 DOM 事件接上去，避免"吞输入"的三个坑各写一遍：

- `clearSubmittedText(current, sent)`：提交成功后只切掉已发送前缀，保留往返期间追加的新输入；
- `shouldRestoreDraft({draft, snapshotComposer, current, focused, dirty})`：整份快照回填草稿正文时，输入框聚焦或**有未落盘的本地输入**（`composerDirty`）一律不回填——后端草稿副本可能更旧，回填等于吞掉刚敲的字；
- `isComposingEnter(event, composing)`：输入法合成中的 Enter（`compositionstart/end` 跟踪 + `event.isComposing` + `keyCode === 229`）不是发送，只有普通 Enter 才 `requestSubmit`；
- `composerViewSwitch({fromSessionID, toSessionID, current, dirty, stash})`：**输入框正文按会话归属**。整份渲染发现视图会话 ID 变了时才动手（同一会话的渲染/事件密集期是 no-op）；离开会话的未发送正文按 ID 留存（LRU 上限 24，空串不占位），进入会话有自己的留存就用它并置脏，没有则清空正文、**清脏位**（留出草稿回填位）；`switched=false` 表示 ID 未变、不碰输入框。

为什么必须有归属这一条：`composerSubmitPlan` 只认「当前视图会话」。正文要是没跟着视图切，在运行中的 A 里写下的插话（或撤回的 A 的排队消息）就会被当成空闲 B 的内容提交出去——「运行中会话污染了空闲会话的输入框内容提交」；而跨会话延续的脏位又会把 B 自己的草稿回填挡在门外（B 的框里显示的是 A 的字）。顺序也有讲究：先归属、后回填（`render` 里 `syncComposerSession` 在 `restoreComposerDraft` 之前）。

草稿的**输入框侧规则**集中在 `gui/frontend/dist/composer-input.js`（纯函数 + `composer-input.test.mjs`，不碰 DOM / Bridge）：`clearSubmittedText`（提交成功后只切掉已发送那段）/ `shouldRestoreDraft`（整份快照要不要回填草稿正文）/ `composerViewSwitch`（正文按会话归属）/ `isComposingEnter`（输入法合成期不发送）。壳层接线在 `app.js`：`markComposerEdited`（置脏位）、`syncComposerSession`（正文按视图会话归属）、`restoreComposerDraft`（整份快照渲染时回填后端草稿正文，仅在"没有本地未落盘输入"时回填）。

> **`gui/frontend/dist/draft-lifecycle.js` 已退役**：那套 `draftLifecycle` / `draftLifecycleFromSnapshot` / `composerDraftRows` / `draftRoundEvent` 状态机随草稿语义撤回一并删除（见 `docs/devlog/2026-09-22-draft-semantics-retraction.md`）。`app.js` 的 `composerDraftPageText` 恒返回空串——**未发送输入不再作为对话区的草稿行出现**，草稿语义改由「未完成会话」承担。

后端侧对应：草稿正文就是会话记录的 `Composer` 字段（`application/session/state/ports.go`，随 record 持久化、跨重启恢复，提交成功后清空；slot 级写入点 `SessionUnit.SetComposerText`，`application/session/state/runtime_slot.go`）。`SaveComposerDraft` / `clearComposerDraft` 两个专用桥面方法与 `application/core/composer_draft.go` 已删除，不要再按它们写文档或代码。

## 6. 指令模式

实现位置：`gui/frontend/dist/app.js`（`INLINE_TRIGGERS` / `SIGIL_PATTERN` / `renderSuggestionList` 与提交分支里的 sigil 路由）。

输入前缀（sigil）契约 = 一条前缀一条含义，前端只消费、后端是唯一事实源
（`contract/dto/suggestion.go` 的 `SigilCommand/SigilPlugin/SigilSkill`
与路由表 `backend/engine/input/router.go`）。三个 trigger：

- `/`：补全列表只列命令与 Skill（Skill 也可用 `$<name>`），但**当前会话可见工具**
  可按 `/tool <JSON参数>` 显式执行。工具执行仍由 Application InputRouter 准入，
  经 sessiond 同一工具注册表、权限审批、tracing、`tool.started/completed`、
  `tool_result` 与落盘链，不把原文降级成模型 prompt；未注册或不可见名称显式报错；
- `#`：切换 Plugin（含 `#off` = 停用全部）；
- `$`：召回 Skill（激活到当前会话）；
- `@`：**不是输入前缀**（2026-10-12 J-1a 用户拍板"手动召唤团队直接删除"，J-1b 把
  这个字符落实成**文件引用**）。`@路径` 是**正文文本**的一部分，不与后端路由器发生
  关系：`@src/app.js 看看这里` 按普通对话下发（`SubmitToSession` + 显式视图会话 ID），
  引用因此留在正文里给 agent 看，agent 自己 `read_file` / `grep`。
  前端多做两件事：给候选（来自已加载的工作区树索引，不逐键读盘）与渲染 chip
  （`gui/frontend/dist/file-reference.js`）。**不登记成 sigil** 的三条理由（引用必须留在
  正文、无需后端分派、三入口同一载体）写在 `gui/frontend/dist/app.js` 的 sigil 契约
  注释里（后端权威词表只有 `contract/dto/suggestion.go` 的三个常量，`@` 不在其中）。随 J-1a 退场的是 Agent Team 的召唤面 / 团队库 / 员工库 / 全局母本 / 面板 /
  `team.*` RPC；退场前的口径（`@<团队>` 只装配、`@<团队> <附言>` = 召唤即干活）
  见 `docs/devlog/2026-09-17-input-sigils-and-manual-team-summon.md` 与 J-1a 的 CHANGELOG 条目。
- `+` 加号（J-1b）：composer 工具条上的「添加文件引用」按钮（`index.html` 的
  `.composer-tools` / `#file-button`），点开一个**路径选择器**（`#composer-file-picker`）。
  它与 `@文件`、右栏工作树拖拽是**同一件事的三个入口**：都只产出**工作区相对路径**，
  共用 `file-drop.js` 的 `normalizeDropPath`（绝对路径 / `..` / 超长一律拒绝，判据只有
  一份）与**同一枚 chip**（`file-reference.js` 的 `fileReferenceChipHTML`）。

路径引用的两处渲染（**同一枚 chip 的两种宿主**）：

- **composer 草稿区**：`#composer-file-refs` 一条 chip 行（`@路径`，可 × 删除，
  悬停看完整路径）。正文每次变化都从正文重新识别引用，所以三个入口落进草稿后
  长出的是同一枚 chip；
- **对话正文**：user 消息里同样的 chip（`markdown.js` 的 `fileRefs` 通道，走 stash 机制，
  不会与强调/链接/代码段的规则互相破坏），**正文文本一个字都不改**——chip 只是渲染层
  的识别，agent 看到的仍是路径；点击 chip 打开右栏文件详情（只读预览按 F-7），
  目录引用只提示"内容由 agent 自行列目录读取"（不抢当前详情、不自动切换：§7.2 第 2 条
  的保守默认）。

Command modal 和 inline suggestions 都调用 Bridge.Suggestions，并共享 `renderSuggestionList/acceptSuggestion`。输入内容不在前端执行，选中项只写回 composer，最终仍走 Submit。**唯一例外是 `@`**（J-1b）：它不是前缀，后端建议面里没有它，候选由前端从已加载的工作区树索引里筛（`fileReferenceCandidates`），命中后经 `applyFileReference` 插成 `@路径 `——与 `+` 选择器走的是同一段插入代码（面板行、键盘规则、`renderSuggestionList` 都复用）。

前缀改名后旧肌肉记忆（`#review` = 曾经召回 Skill）由后端在"未命中"时补一句迁移
提示（`SigilMigrationHint`，`application/input/suggestions.go`；由 `application/assembly/input.go` 的 `submitPluginSwitch` 转发成 notice），不静默兜底：`#review` 报"未知 Plugin"并指出 `$review`。

键盘规则：ArrowUp/Down 移动，Tab 接受内联建议，Enter 提交或接受面板项，Escape 关闭，Ctrl/Cmd+K 打开命令面板。

异步 inline suggestions 使用 `inlineRequest` 序号拒绝旧请求结果，避免快速输入时结果倒序覆盖。

`team.changed` 事件仍在（`contract/protocol/event.go`，会话级、载荷为空、revision=0），但**消费面已经换过**：Agent Team 面板随 J-1a 退场，前端不再有 `invalidateAgentTeam` 这类面板缓存函数；现在 `team.changed` 的消费点是角色会话详情重取（`app.js` 的 `refreshRoleSessionDetail`）。面板数据仍不在会话快照里，后端在装配/顺序/入职/编辑成员后发一条通告，前端按会话键缓存后按需 RPC 拉取。

## 7. Runtime 运行参数与审批交互

实现位置：

- Runtime/account/plugin/plan：`gui/frontend/dist/app.js`（`renderRuntime` / `renderAccounts`）；
- 两条运行参数拉条：`gui/frontend/dist/knob-slider.js` + `composer-knobs.js`；
- Interaction：`gui/frontend/dist/app.js`（`renderInteraction` / `renderInteractionDiff`）。

Runtime controls 调用 Bridge 后显式 refresh，确保非增量 Core 动作也得到完整状态。两条拉条不在 modal 内，拖动只预览、松开才提交且失败回滚；档位只经 `/effort` 命令切换，界面上没有能同时改两项的滑杆。审批选项提交 interaction ID + option ID；UI 不自行判断审批结果。

## 8. 启动与重试

实现位置：`gui/frontend/dist/app.js`（`initialise`）。

启动顺序：hydrate icons → 恢复停靠布局 → 量 composer 高度 → 主题与图标偏好 → 绑定 Wails 事件（`bindRuntimeEvents` 与终端面板）→ Bridge.Info → initial Snapshot。任何一步失败都 toast 显示原文，并在 600ms 后重试初始化。

`seelex:ready` 与 initial Snapshot 可能交错，由 GUIClient 的 revision 检查处理；`seelex:event` 直接传入 handleEvent，不触发无条件全量刷新。

## 9. 安全和可访问性

- 动态文本优先 `textContent`；使用 innerHTML 的模板字段必须 `escapeHtml` 或安全 renderer。
- 图标按钮具有 title 和 aria-label，不使用 emoji 作为功能图标。
- Modal 使用 `role=dialog` 和 `aria-modal=true`；Conversation 使用 `aria-live=polite`。
- Effort 使用原生 range、`aria-valuetext` 和 output；Max 动效支持 reduced-motion。
- Interaction preview 用 `<pre>.textContent`，不解释 HTML。
- Clipboard 仅由用户点击触发。

## 10. 自动化证据与限制

- Bridge tests 验证绑定方法和嵌入资源。
- Node tests 验证可抽离的协议、Markdown、presentation model 和 Effort Controller。
- app.js 的真实键盘、modal、scroll 和 WebView 行为当前依赖手工验收；后续应引入 Wails/WebView E2E 或 Playwright 静态壳测试。

## 11. 审查清单

- app.js 是否保持 composition/orchestration，而非新增业务状态机？
- 新动态 HTML 是否全部有明确转义路径？
- 新按钮是否具备 icon、title、aria-label 和键盘路径？
- 新命令入口是否复用 Suggestions/Submit，而非硬编码执行？
- 新事件 kind 是否只更新必要区域，并有 Snapshot fallback？
- Effort 是否保持常驻、只在 change 提交，并在失败时恢复权威档位？
