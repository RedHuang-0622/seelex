# 会话渲染与内容安全模块详细设计

> 状态：已实现
> 总体架构：[`../architecture.md`](../architecture.md)

## 1. 职责与边界

该模块把已归并的 Conversation/Chat DTO 转换为可维护的视图节点，负责：

- 消息、工具调用和运行/队列状态的 presentation model；
- keyed DOM 协调；
- 滚动跟随和历史锚点；
- think/工具 OUT 展开状态；
- Markdown 安全渲染；
- 工具完整 payload 的复制和按需展开。

它不调用 Bridge，不决定 Chat 业务状态，也不修改客户端 Snapshot。

对话区由「对话 / 轨迹」两个会话子页组成，与右栏三个子页共享停靠布局
（`dock-layout.js` + `app.js` 的 `applyDockState`，`seelex.dock.v1` 本地
记忆）；会话子页在主视图与右栏间拖拽置换后，内容 DOM 随视图迁移、局部滚动
状态保留。「轨迹」子页基于同一份 `Snapshot.conversation` 派生 Network
风格响应日志，见 [`trajectory-view.md`](trajectory-view.md)。

## 2. Presentation model

实现位置：`gui/frontend/dist/components.js:45-128`。

`renderConversationModel` 输出：

```text
{
  items: [{ key, html }],
  payloads: Map<payloadKey, fullText>
}
```

稳定 key：

| 实体 | key |
|------|-----|
| 普通消息 | `message:<message.id>` |
| 工具调用 | `tool:<tool.id>` |
| 运行/队列尾部 | `chat:activity` |

`buildConversationItems` 先记录 tool start，再用 tool ID 把 tool_result 附加到同一卡片。仅在历史数据缺 ID 时回退 message index；Core 当前加载路径会补稳定 ID。

## 3. 工具卡片

实现位置：`gui/frontend/dist/components.js:152-201`。

### 结构

- Header：工具图标、短名称、耗时、RUN/OK/ERR；
- IN panel：格式化后的 arguments；
- OUT panel：result 或 error；
- copy：复制完整 payload；
- expand：把完整 payload 按需写入当前 `<pre>`。

### 输出限制

| 面板 | 最大字符 | 最大行 |
|------|---------:|-------:|
| IN | 1400 | 28 |
| OUT | 2400 | 40 |

限制只影响默认 DOM preview，不截断 payload Map 中的完整值。JSON 字符串优先 pretty print，解析失败保留原文。

## 4. Keyed DOM 协调

实现位置：`gui/frontend/dist/conversation-view.js:3-89`。

算法：

1. 从 container children 建立 `key → node` Map；
2. 依次遍历目标 items；
3. key 不存在则创建；HTML 未变化则复用原节点；
4. HTML 变化时捕获 details/open 和 OUT expanded 状态后替换；
5. 用 `insertBefore` 调整顺序；
6. 删除目标集合外的尾部/旧节点；
7. 清理 HTML cache。

HTML 只进入离屏 `<template>` 创建单个 renderer 已生成节点，不接受未经 Markdown/escape 路径处理的业务字符串。

## 5. 滚动策略

实现位置：`gui/frontend/dist/conversation-view.js:97-117`。

- `auto`：更新前用户距底部不超过 72px 才跟随；
- `bottom`：新建/恢复/主动提交后强制到底部；
- `preserve`：保持当前 scrollTop；
- `anchor`：加载更早历史时**按消息 key 锚定**——更新前记住视口顶部第一条可见
  消息（key + 相对位置），更新后把它按回原位（`captureScrollAnchor` /
  `restoreScrollAnchor`）；锚点被窗口截掉时退回 `scrollHeight` 增量算法。
  仅靠增量算法不可用：分页把窗口整体后退一页时前后高度几乎不变，增量恒为 0，
  用户会被甩到别的位置。

所有程序化定位都走 `setScrollInstantly`（临时置 `scroll-behavior: auto`）：
`.conversation` 声明 `scroll-behavior: smooth`，直接赋值会变成动画（锚点恢复
与轮轴拖拽会「飘」、跟不住手）。跨消息跳转仍由 `scrollIntoView({behavior:
"smooth"})` 显式声明。

scroll listener 只更新 `followsTail` 等本地状态，不写 Core。

## 5.1 用户输入刻度（conversation-wheel.js）

实现位置：`gui/frontend/dist/conversation-wheel.js`（纯函数可单测，见
`conversation-wheel.test.mjs`）。

- **刻度 = 用户输入**：一条刻度 = 会话里的一条用户输入（助手步骤 / 思考 / 工具 /
  系统行不产生刻度）。刻度来源是后端全量索引 `Bridge.SessionInputIndex`（含尚未加载
  到窗口的早期轮次），`app.js` 推入，点击未加载轮次时经宿主注入的 `locateInput` 按页
  回读；定位判据是 `planInputLocate`（看 DOM 事实，不看索引的 `loaded`）。
- **宿主固定**：导轨以 `position: absolute` 挂在 `.conversation-shell` 里，由 CSS 放在
  **工作区左侧、垂直居中**；DOM 仍挂在对话宿主上，位置只由样式决定。它不再占据对话列
  的流内宽度，因此浮岛让位与右栏伸缩都不会挪动它。
- **最多 12 条可视窗口**：第 i 条刻度的 y 恒为 `i * WHEEL_STEP`（等距才是「尺子」）。
  `inputDashWindow` 把全量刻度投影成以当前刻度为中心、最多 `WHEEL_WINDOW`（12）条的
  窗口；窗口上下还有刻度时渲染 `⋯` 折叠标记（`.wheel-more`，纯视觉、不可点、不进
  键盘 / 读屏顺序）。
- **点击与键盘**：点击刻度跳到对应输入并闪烁定位；未加载的目标先按页回读再定位。
  键盘 ↑/↓ 在用户输入刻度间移动、PgUp/PgDn 跨 5 条、Home/End 到首/末条、
  Enter/Space 跳到当前条，只作用于用户输入刻度。
- **波浪与命中区**：静止时全部刻度等长；只有指针进入轨道后才按距离用 `transform`
  伸长 / 回缩形成波浪，`requestAnimationFrame` 合并指针更新，指针离开立即回正；
  reduced-motion 下静止。每枚刻度是真实按钮，命中区由 `::after` 外扩（约 42–50px），
  刻度可见面只占其中一部分。摘要卡从导轨向对话列一侧展开，第一层显示用户问题，
  第二层显示该轮最后一条非空 assistant 回复开头。
- **当前刻度**：保持 `--tick-hot`；窗口滑动后折叠标记与当前刻度一起更新。
- **空态**：不渲染刻线，但导轨容器保留几何（`opacity` 维持可见、不 `display: none`），
  避免轨道高度量成 0 后永远判空。
- **F-1（2026-10-12）可发现性**：轨道默认 `opacity: .92`（不再只靠
  `.conversation-shell:hover` 点亮），刻度走 `--r-md` + `--surface`/`--border` 的
  可点 / 可悬停形态，悬停出带轮次号的摘要浮窗；当前刻度与定位高亮用与左栏
  `.session-row.is-active` 同族的 `--tick-hot`/`--border-running`。回归见
  `style-baseline.test.mjs`「F-1 对话轴默认可见」与 `conversation-wheel.test.mjs`
  （窗口上限 12 / 折叠标记 / 宿主定位断言）。

## 6. Chat 控件与活动尾部

实现位置：

- `gui/frontend/dist/chat-view.js:3-31`；
- `gui/frontend/dist/components.js:68-84`。

ChatView 负责空状态、会话 model 和 composer controls。运行中 send 不禁用，而是改为“加入队列”；stop 只在 running 时显示。活动尾部展示 WORKING 动效和真实 `input_queue` 卡片。

## 7. Markdown 与 think

实现位置：`gui/frontend/dist/markdown.js:6-279`。

支持：标题、段落、引用、列表/任务列表、表格、分隔线、围栏代码、行内代码、强调/删除线、链接和图片。

安全顺序：

1. 原始 NUL 替换，避免 token 占位碰撞；
2. 代码/链接转为内部 token；
3. 普通文本统一 HTML escape；
4. 只恢复 renderer 自己生成的 token；
5. URL 仅允许 http、https、受限 mailto 和相对路径；拒绝 javascript/data。

`<think>` 只在 block 起始识别：

- 已闭合：生成默认折叠 `<details>`；
- 未闭合：生成 open + LIVE 的流式块；
- fenced code 中的 think 标签保持纯代码文本。

## 8. 局部 UI 状态

替换 keyed node 前捕获：

- 节点内所有 details 的 open 序列；
- `.io-panel.expanded` 的 payload key 集合。

替换后按相同 details 顺序恢复，并从最新 payload Map 恢复完整 OUT。滚动、展开、复制都属于客户端交互态，不进入 Snapshot。

### 用户消息复制与编辑分叉

- 用户行 hover/focus 时显示“复制”和“编辑”；移动端与 `hover: none` 环境常显。
- 复制 payload 是该消息的原始 `content`，走既有 `data-copy` → `copyText` 通道；
  不复制 Markdown DOM、ID、角色或隐藏标记。
- 编辑按钮只在后端 `editable=true && event_seq>0` 时可进入；不可编辑时保留按钮并显示
  `edit_disabled_reason`，仅复制仍可用。
- 编辑器预填原文，提供取消、重新复制原文和“编辑并分叉发送”。提交按钮 loading，
  防止双击；失败保留 textarea 与稳定 `operation_id`。
- 成功只调用一次 `Bridge.EditUserMessageAndFork`；`expected_revision` 取打开编辑器时
  的 `Snapshot.ConversationRevision`。成功后 app refresh 并显示 child 血缘条。
- 编辑器状态由 conversation view 自有：reconcile 前捕获 textarea，重建行后按原 key
  重新挂载；loading 期间行暂时消失也不丢弃提交状态。

## 9. 自动化证据

- `components.test.mjs:9-51`：activity、队列安全 Markdown、稳定 message/tool keys。
- `markdown.test.mjs:9-58`：block/inline、表格、XSS、code、closed/live think。
- `protocol/client-state` tests 间接保证 message/tool model 输入稳定。
- 真实 DOM reconciliation 尚无 jsdom/WebView 自动测试，是当前非阻塞缺口。

## 10. 审查清单

- 新 renderer 字段是否 escape 或经过安全 Markdown？
- 稳定 key 是否来自业务实体 ID？
- 大输出是否只默认进入受限 preview？
- 替换节点是否保存必要局部状态和滚动？
- Markdown 新语法是否覆盖危险 URL、原始 HTML和代码边界？
