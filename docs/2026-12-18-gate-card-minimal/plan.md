# 门禁卡极简化（对话区拦截：权限卡 / 询问卡 / 阻塞卡）

> 日期：2026-12-18
> 状态：**设计已定，实现按第 4 章里程碑推进**。
> 范围：`gui/frontend/dist` 的**对话区门禁卡**（`#interaction-modal` 这一张卡）。
> 触发：用户口径「所有的拦截门禁卡包括询问和阻塞还有权限卡交互拦截区域仅限于对话区域的大小，
> 需要极简对应的门禁卡片尤其是权限卡，那个权限卡老鼻子长了又臭又长，啥都往上写。」

## 0 工程纪律

1. **契约先行**：本批不动 wire 形状（`contract/protocol.Interaction` 不变），不动审批语义
   （选项、`ResolveInteraction`、broker 一律不改）；只改**读面**：卡片**怎么画**。
2. **先红后绿**：先写 `gui/frontend/dist/gate-card-minimal.test.mjs`（红），
   再实现（绿）。不允许"改测试迁就实现"。
3. **单一实现**：门禁卡正文只有 `interaction-card.js` 一处渲染入口（`gateCardHtml`）；
   宽度口径只有一处（app.js 实测对话列 → `--gate-card-max-width`）；
   动作类型词表只有一处（`interaction-card.js` 的 `GATE_ACTION_TYPES`）。
4. **复用既有**：图标走 `icon-registry.js` 已注册语义名；风险标签走 `interaction-risk.js`；
   提案投影（`approvalCardRows/approvalCardLines/approvalCardFooter`）保持唯一一份，
   不因"卡变短"而删数据层。
5. **删除顺序**：不删数据层（提案十字段、档位、依据、执行面全部保留），
   只把它们**下沉**进 `<details>` 折叠区；可见面收敛到三行。
6. **破坏性口径**：HITL `5 H0「一屏一卡回答四问」被本批**显式改为**
   「默认三行 + 一键展开看四问」。这是用户裁决的产品变更，不是实现偷懒，
   证据面一个字段都没删，折叠区永远可达。
7. **不动他人文件**：本批只碰 `interaction-card.js` /（读面复核，代码未改）`panel-signatures.js` /
   `app.js`（门禁卡相关区段）/ `styles.css`（文件末尾追加门禁卡区块）/
   两个既有卡片刻用例 + 新增用例 + `gui/frontend/README.md` 定点替换。
   工作区在途改动（Go 权限模型 / 目标看板 / 工具轮 append-only）一律保留。

## 1 灵感 + 模型

### 1.1 外部灵感来源

- **Codex / Claude Code 的终端确认条**：确认条只有三行——做什么、关键参数、允许/拒绝；
  详细证据在 `<details>` 里（同一份信息，折叠而不是删除）。抄的是"**默认视野极简、
  证据不丢**"这一条。
- **VS Code 的 quick-pick / 单行 diff 头**：标题行承载"哪一类动作"，参数行承载
  "最关键的那一两条"，其余靠 hover / 展开。抄的是"**一行一件事**"。

### 1.2 目标领域模型（愿景描述）

一张门禁卡 = **一次等待人拍板的对话**。人在这张卡上只需要回答一个问题：
"这次动作要不要放行？"因此卡片默认视野必须能一眼给出：

1. **哪个工具**（工具名 + 动作类型图标）；
2. **做什么**（最多一两条关键参数：命令 / 路径 / 主机，或询问卡的问题）；
3. **怎么答**（允许 / 拒绝）。

其余一切（四问投影、影响面档位、依据、代价、幂等键、到期、执行面、原始预览）
都是**证据**，默认收起、需要时一键展开。证据不删——删了就把审批变成橡皮章。

### 1.3 需要达到的效果（可验收）

- 门禁卡可见部分只有三行：**标题行 / 关键信息行 / 操作行**；
- 关键信息条目 ≤ 2（超出部分折叠或"另有 N 项"）；
- 卡片宽度 ≤ 对话区可用宽度（实测写入 `--gate-card-max-width`），不撑破对话区、
  不产生横向滚动；窄宽度下换行/省略，不越界；
- 权限卡、询问卡、阻塞卡共用**同一套结构**（同一渲染入口、同一套类名）；
- 可访问名称不丢（`#interaction-title` 仍写、仍被 `aria-labelledby` 引用；
  图标 `aria-hidden`；折叠区键盘可达）。

### 1.4 伪代码（判定 / 调用链的关键分支）

~~~text
gateCardHtml(interaction):
    if interaction 不是对象: return ""            # 没有交互就没有卡
    action  = gateCardActionType(interaction)     # 触面 → 动作类型（唯一词表）
    args    = gateCardArgs(interaction)           # 关键信息条目（≤2 + "另有 N 项"）
    title   = gateCardTitle(interaction)          # "工具名 · 动作类型"
    return
      <section class="gate-card">
        <div class="gate-card-head">   icon(action) + 工具名 + 动作类型 + 风险徽标 </div>
        <div class="gate-card-args">   args.map(条目) </div>
        <details class="gate-card-detail">
          <summary>展开详情</summary>
          问题 / 预览 / 证据面(approvalCardRows) / 来由(approvalCardFooter) / 执行面
        </details>
      </section>

gateCardActionType(interaction):
    touches = interaction.proposal.touches
    if touches.commands 非空: return { label:"执行命令", icon:"terminal", argLabel:"命令" }
    if touches.paths    非空: return { label:"文件操作", icon:"file",     argLabel:"路径" }
    if touches.hosts    非空: return { label:"连接主机", icon:"globe",    argLabel:"主机" }
    return { label:"人工确认", icon:"message" }     # 询问卡 / 无触面的人工门

gateCardArgs(interaction):
    all = [commands…, paths…, hosts…].map(条目)     # 提案自己的触面词表
    if all 为空:
        all = [问题(interaction.question)] 或 [预览(interaction.preview 首行)]
    visible = all[0:2]
    if all 长度 > 2: visible.push("另有 N 项")
    return visible

renderInteraction(interaction):                   # app.js（只改门禁卡相关区段）
    卡片正文 = interactionNoticeHtml(notice) + gateCardHtml(interaction)
    # 弹窗头部那几行 chrome（风险 chip / 问题 / 预览）不再重复渲染：
    #   风险进标题行徽标，问题与预览进折叠详情。
    # #interaction-title 仍写（role=dialog 的 aria-labelledby 指向它）→ sr-only。
    writePanelHTML(#interaction-card, interactionSignature, 卡片正文)
    writePanelHTML(#interaction-options, interactionSignature, 选项按钮组)

syncGateCardWidth():                              # app.js（唯一宽度口径）
    列宽 = #conversation.clientWidth - 左右 padding
    #interaction-modal.style.setProperty("--gate-card-max-width", 列宽 + "px")
    # ResizeObserver 观察 #conversation，列宽一变即刷新（拖栏 / 收栏 / 改窗口）
~~~

### 1.5 采用的设计模式（每条注明解决什么问题）

- **Default-collapsed evidence（默认折叠证据）**：把"信息"与"默认视野"解耦——
  解决"证据不删但默认视野极简"的矛盾。
- **Single render entry（单一渲染入口）**：门禁卡正文只有 `gateCardHtml` 一处——
  解决"权限卡 / 询问卡 / 阻塞卡各画各的、长得不一样"的漂移。
- **Measured constraint（实测约束）**：宽度来自对话列实测值而不是写死像素——
  解决"卡片比对话区还宽"（窄窗口 / 右栏展开时必然发生）。
- **Projection reuse（投影复用）**：可见行与日志行共用 `approvalCardRows`——
  解决"界面一套、日志另一套"。

### 1.6 需要改动的文件（分层清单）

| 层 | 文件 | 改动 |
|---|---|---|
| 纯模块 | `gui/frontend/dist/interaction-card.js` | 新增 `gateCardHtml` / `gateCardTitle` / `gateCardArgs` / `gateCardActionType`；证据面行渲染下沉为折叠详情；行内样式搬进 CSS |
| 纯模块 | `gui/frontend/dist/panel-signatures.js` | **无需改动**（已复核）：新读面事实（动作类型 / 关键信息）都是**已签字段的纯函数派生**——`tool_name` / `risk` / `question` / `preview` / 提案触面行都已在签名里，因此"内容变了不重绘"的风险不存在；`panel-idempotent-render.test.mjs` 复核通过 |
| 接线 | `gui/frontend/dist/app.js` | 门禁卡区段：改用 `gateCardHtml(interaction)`、不再重复写弹窗头部 chrome、`#interaction-title` 写卡标题、新增 `syncGateCardWidth` + ResizeObserver |
| 样式 | `gui/frontend/dist/styles.css` | **文件末尾追加**门禁卡区块（宽度约束 / 三行结构 / 折叠区 / sr-only 化弹窗头部） |
| 测试 | `gui/frontend/dist/gate-card-minimal.test.mjs` | 新增：门禁卡极简结构 + 宽度口径 + 可访问性红线 |
| 测试 | `gui/frontend/dist/interaction-card.test.mjs` | 语义翻新：`approvalCardHtml(proposal)` → `gateCardHtml(interaction)`（签名从"提案"改成"交互"） |
| 文档 | `gui/frontend/README.md` | 定点替换：新增「门禁卡（对话区拦截）」小节 + 模块表补 `dist/interaction-card.js` 一行 |

## 2 调研依据与架构

### 2.1 外部条款摘要

- **前端宪法 `6 组件规则**：状态在最小元素上完成；`A03` 展开/收起详情 =
  内容立即显示或隐藏、保留焦点（`<details>` 原生行为即合规，无需自造动画）。
- **前端宪法 `7.3 单一事实源**：时长 / 缓动 / 半径只走 `styles.css` token；
  reduced-motion 判断只在 `motion.js`。本批不新增动效，因此不需要动效 token。
- **前端宪法 `0.2 反馈就地发生**：提交失败 / 失效提示条仍**就地**写在卡上
  （`interactionNoticeHtml` 不动）。
- **可访问性不可豁免**：删小字说明必须保留可访问名称与键盘可达。

### 2.2 包级架构（依赖方向）

~~~mermaid
graph TD
  app[app.js<br/>接线 / 写 DOM] -->|gateCardHtml interaction| IC[interaction-card.js<br/>门禁卡唯一渲染入口]
  IC -->|approvalCardRows / Footer| IC
  IC -->|approvalRiskLabel| IR[interaction-risk.js]
  IC -->|renderIcon| ICON[icon-registry.js]
  PS[panel-signatures.js] -->|approvalCardRows / Footer / executionSectionHtml| IC
  app -->|interactionRenderSignature| PS
  CSS[styles.css<br/>门禁卡区块] -.->|类名 / 宽度变量| app
  app -->|setProperty --gate-card-max-width| MODAL[#interaction-modal]
  COL[#conversation 对话列] -.->|clientWidth 实测| app
~~~

依赖方向不变：`app.js → interaction-card.js → {interaction-risk, icon-registry}`，
`panel-signatures.js → interaction-card.js`；**没有反向依赖**。

### 2.3 数据流 / 时序（跨包边界与判定发生点）

~~~mermaid
sequenceDiagram
  participant Host as 宿主快照
  participant App as app.js
  participant Sig as panel-signatures.js
  participant Card as interaction-card.js
  participant DOM as #interaction-card

  Host->>App: snapshot.interaction（含 proposal / options / risk）
  App->>Sig: interactionRenderSignature(interaction, {diffPaths, notice})
  Sig->>Card: approvalCardRows / approvalCardFooter / executionSectionHtml
  Card-->>Sig: 投影串（数据层不变）
  Sig-->>App: 签名
  App->>App: syncGateCardWidth()（实测 #conversation 列宽 → --gate-card-max-width）
  App->>Card: gateCardHtml(interaction)
  Card-->>App: 三行 HTML（标题行 / 关键信息行 / 折叠详情）
  App->>DOM: writePanelHTML(#interaction-card, 签名, HTML)
  App->>DOM: writePanelHTML(#interaction-options, 签名, 选项按钮)
~~~

判定发生点：动作类型与关键条目在 `interaction-card.js`（纯函数）；
宽度口径在 `app.js`（唯一的 DOM 实测处）；签名在 `panel-signatures.js`。

## 3 现状与缺陷

### 3.1 现状结构

- 入口：`app.js: renderInteraction()` → `approvalCardHtml(interaction.proposal)` +
  `executionSectionHtml(...)` 写进 `#interaction-card`；选项写进 `#interaction-options`。
- `interaction-card.js: approvalCardHtml(proposal)` 输出 `section.approval-card`：
  **13 行**证据投影（做什么 / 凭什么 / 最坏如何 / 能不能退 / 怎么撤 / 会跑命令 /
  会碰路径 / 会连主机 / 会用权限 / 证据 / 代价 / 到期 / 幂等键）+ 底部"来由"长句。
- 弹窗头部另有三行 chrome：风险 chip（`#interaction-risk`）、问题（`#interaction-question`）、
  预览（`#interaction-preview`，可能整段命令）。
- 宽度：`.interaction-modal-card { width: min(680px, 100%) }` —— 与对话列
  （`max-width: 860px`，窄窗口时更窄）**没有任何关系**。

### 3.2 编号缺陷表

| # | 现象 | 根因（文件:行） | 会红的用例名（`gate-card-minimal.test.mjs`） |
|---|---|---|---|
| D1 | 权限卡正文把十字段 + 影响面四格 + 依据 + 代价 + 到期 + 幂等键全量摊开，默认视野看不到"要批什么" | `interaction-card.js: approvalCardHtml` 逐行渲染 `approvalCardRows` 全部 13 行 | `门禁卡默认视野只有三行（标题 / 关键信息 / 操作）` |
| D2 | 关键信息没有上限：参数 JSON / 路径清单 / 命令全量倾倒 | `interaction-card.js: approvalCardRows` 无预算概念 | `关键信息最多两条，其余折叠或省略` |
| D3 | 卡片宽度写死 680px，窄窗口 / 右栏展开时比对话区还宽 | `styles.css: .interaction-modal-card` | `门禁卡宽度来源是对话区实测宽度` |
| D4 | 弹窗头部三行 chrome 与卡正文重复（问题 / 预览 / 风险各写两处） | `app.js: renderInteraction` 同时写头部三处与卡正文 | `弹窗头部 chrome 不再与卡正文重复` |
| D5 | 询问卡 / 阻塞卡与权限卡形状不同（没有统一结构可复用） | `interaction-card.js` 只有"审批提案"一种正文 | `三类门禁卡共用同一套结构与类名` |
| D6 | 提案缺席时只在卡外显示"本卡没有提案"，与新结构脱节 | `app.js: renderInteraction` 的 `approvalCardMissingHtml()` 分支 | `没有提案时仍给出同一套三行结构并显式说明` |

## 4 里程碑与测试

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| M0 | 红测落地（`gate-card-minimal.test.mjs`） | 全部用例**红**，且失败原因指向第 3 章缺陷 |
| M1 | `interaction-card.js` 极简结构（标题行 / 关键信息行 / 折叠详情）+ 样式搬进 CSS | M0 用例转绿；既有 `interaction-card.test.mjs`（语义翻新后）绿 |
| M2 | `app.js` 接线（弹窗头部 chrome 收口、`#interaction-title` 写卡标题、宽度实测 + ResizeObserver） | `interaction-card-liveness.test.mjs` 绿；`panel-idempotent-render.test.mjs` 绿 |
| M3 | `styles.css` 门禁卡区块（宽度约束 / 三行 / 折叠 / sr-only 头部） | CSS 宪法门禁绿（半径 / 动效 token / 圆角单侧 margin） |
| M4 | `gui/frontend/README.md` 定点替换 | 链接可达、事实与实现一致 |

### 4.1 新增测试设置

- **结构断言**：卡正文里 `.gate-card-head` / `.gate-card-args` 各一处；
  `.gate-card-args` 内条目 ≤ 2；证据面在 `<details>` 内（默认收起）。
- **语义断言**：标题行 = 工具名 + 动作类型；关键信息取命令 / 路径；询问卡取问题；
  无提案显式写"本卡没有提案"。
- **宽度断言**：`styles.css` 里门禁卡宽度取 `var(--gate-card-max-width)` 且
  `max-width: 100%`；`app.js` 里存在"实测对话列 → 写 CSS 变量"的唯一实现。
- **可访问性断言**：`#interaction-title` 仍被写入（`aria-labelledby` 不悬空）；
  弹窗头部被 `sr-only` 化而不是 `display:none`；图标走 `icon-registry` 已注册名。
- **阴性对照**：传非对象时 `gateCardHtml` 返回空串（不编卡）。

### 4.2 旧测试翻新清单

| 文件 | 处置 | 说明 |
|---|---|---|
| `interaction-card.test.mjs` | 改写（语义翻新） | `approvalCardHtml(proposal)` → `gateCardHtml(interaction)`：断言对象从"提案"改成"交互"；**数据层断言（四问标签、unknown、档位、超时默认不执行）逐字保留**——它们钉的是投影层，不是界面层 |
| `interaction-card-liveness.test.mjs` | 保留 | 提交锁 / 兜底时钟 / 失效态 / 焦点一次性 全与卡面结构无关 |
| `panel-idempotent-render.test.mjs` | 保留 | 签名与写入口径不变（只是签名内容多两项） |
| `components.test.mjs` | 保留 | `.interaction-modal-card` 的 `max-height` / `overflow` 断言仍成立（原规则不动） |

## 5 验证与保障

### 5.1 lint 与结构门禁

- `node --check gui/frontend/dist/interaction-card.js`（+ `app.js`）
- CSS 宪法门禁：`inline-styles-constitution.test.mjs`（半径 / 动效 token / 圆角单侧 margin /
  纯黑块）；本批**不新增**裸半径与裸时长。
- `app-appended-state-var.test.mjs`：新增状态声明在追加区标记**之前**。

### 5.2 性能

- 宽度实测：只在**列宽变化**时（ResizeObserver）与**开卡**时触发，
  不在每帧 `renderInteraction` 里读布局（避免强制同步布局）。
- 卡片 HTML 构造成本：默认视野 3 行 + 折叠详情（详情内容与改造前同量级），
  但默认**不展开**，渲染树更小。

### 5.3 锁竞争 / 数据竞争

- 前端单线程，无新增共享状态；宽度变量只写不读出，无竞态。
- 签名幂等：新增读面事实进签名，签名变了才重写 DOM（不引入每帧重建）。

### 5.4 上游接入口

- `gateCardHtml` 的唯一消费者是 `app.js: renderInteraction`；
  用例 `门禁卡默认视野只有三行` 直接消费 `gateCardHtml`。
- 宽度口径的唯一消费者是 `styles.css` 的 `--gate-card-max-width`；
  用例 `门禁卡宽度来源是对话区实测宽度` 同时钉 CSS 变量与 app.js 的写入点。

### 5.5 反孤立门禁

- 新词表 `GATE_ACTION_TYPES`（4 条：执行命令 / 文件操作 / 连接主机 / 人工确认）
  必须有消费者：`gateCardActionType` → `gateCardTitle` / `gateCardArgs` /
  `gateCardHtml`（用例直接断言四个分支的标签与图标）。
- 新类名 `.gate-card-*` 必须在 `styles.css` 有对应规则（用例钉住）。
- 被删的弹窗头部写入点（`#interaction-question` / `#interaction-preview` /
  `#interaction-risk`）必须在 `app.js` 零引用（用例钉住），否则等于留了第二份读面。

## 6 红测复跑

| 缺陷 | 红测用例名 | 期望结果 | 未转绿的归属 |
|---|---|---|---|
| D1 | `门禁卡默认视野只有三行（标题 / 关键信息 / 操作）` | 折叠区外不出现四问行标签 | M1 |
| D2 | `关键信息最多两条，其余折叠或省略` | `.gate-card-args` 条目 ≤ 2 | M1 |
| D3 | `门禁卡宽度来源是对话区实测宽度` | CSS 取 `--gate-card-max-width`；app.js 有实测写入点 | M2 / M3 |
| D4 | `弹窗头部 chrome 不再与卡正文重复` | app.js 不再写三处头部 chrome | M2 |
| D5 | `三类门禁卡共用同一套结构与类名` | 权限 / 询问 / 阻塞三张卡同构 | M1 |
| D6 | `没有提案时仍给出同一套三行结构并显式说明` | 显式"本卡没有提案" + 同构 | M1 |

复跑命令：

~~~text
node --test gui/frontend/dist/gate-card-minimal.test.mjs gui/frontend/dist/interaction-card.test.mjs gui/frontend/dist/interaction-card-liveness.test.mjs gui/frontend/dist/panel-idempotent-render.test.mjs
node --test (Get-ChildItem gui/frontend/dist/*.test.mjs | ForEach-Object { $_.FullName })
node --check gui/frontend/dist/interaction-card.js
git diff --check
~~~

判定标准是"行为变正确"，不是"断言被放宽"。

### 6.1 红测首跑（M0，实现之前）

~~~text
$ node --test gui/frontend/dist/gate-card-minimal.test.mjs
✖ 门禁卡默认视野只有三行（标题 / 关键信息 / 操作） (2.2575ms)
✖ 关键信息最多两条，其余折叠或省略 (0.5494ms)
✖ 标题行是工具名 + 动作类型，图标走已注册语义名 (0.3346ms)
✖ 三类门禁卡共用同一套结构与类名 (0.4371ms)
✖ 没有提案时仍给出同一套三行结构并显式说明 (0.177ms)
✖ 门禁卡宽度来源是对话区实测宽度 (1.002ms)
✖ 弹窗头部 chrome 不再与卡正文重复 (0.4292ms)
✖ 弹窗头部的可访问名称不丢（sr-only 而不是 display:none） (0.6901ms)
ℹ tests 8
ℹ pass 0
ℹ fail 8

  AssertionError [ERR_ASSERTION]: 门禁卡渲染入口缺失：interaction-card.js 必须导出 gateCardHtml
  + actual - expected
  + 'undefined'
  - 'function'
~~~

（红测指向的正是第 3 章 D1–D6：入口不存在、宽度口径不存在、弹窗头部重复渲染。）

### 6.2 绿测复跑（M1–M4 完成后）

~~~text
$ node --test gui/frontend/dist/gate-card-minimal.test.mjs gui/frontend/dist/interaction-card.test.mjs gui/frontend/dist/interaction-card-liveness.test.mjs gui/frontend/dist/panel-idempotent-render.test.mjs
✔ 门禁卡默认视野只有三行（标题 / 关键信息 / 操作） (3.8968ms)
✔ 关键信息最多两条，其余折叠或省略 (0.5249ms)
✔ 标题行是工具名 + 动作类型，图标走已注册语义名 (0.7477ms)
✔ 三类门禁卡共用同一套结构与类名 (0.6344ms)
✔ 没有提案时仍给出同一套三行结构并显式说明 (0.2168ms)
✔ 门禁卡宽度来源是对话区实测宽度 (1.7889ms)
✔ 弹窗头部 chrome 不再与卡正文重复 (1.1255ms)
✔ 弹窗头部的可访问名称不丢（sr-only 而不是 display:none） (1.9673ms)
... （既有卡片刻用例 29 条全绿）
ℹ tests 37
ℹ pass 37
ℹ fail 0

$ node --test (Get-ChildItem gui/frontend/dist/*.test.mjs | ForEach-Object { $_.FullName })
ℹ tests 1841
ℹ pass 1841
ℹ fail 0
ℹ cancelled 0
ℹ skipped 0

$ node --check gui/frontend/dist/interaction-card.js   # exit 0
$ node --check gui/frontend/dist/app.js               # exit 0
$ git diff --check -- <本批文件>                      # exit 0（无空白错误）
~~~

### 6.3 判定

- D1–D6 全部转绿，且**没有放宽任何既有断言**：数据层断言（四问标签 / unknown /
  档位 / 超时默认不执行）逐字保留，只把渲染入参从"提案"换成"交互"。
- 唯一的语义刷新是 HITL §5 H0 的可见性口径：四问从"默认摊开"改为"默认收起、
  一键展开"——这是用户裁决的产品变更，证据面一个字段都没删。
