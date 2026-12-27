import { renderMarkdown } from "./markdown.js";
import { presentTool } from "./tool-presenters.js";
import { toolPermissionIcon } from "./tool-permission-icon.js";
import { renderIcon } from "./icon-registry.js";
import { documentStripHTML } from "./composer-attachments.js";
import { isAsyncCompletionNotice } from "./async-notice.js";
import { QUEUE_PENDING_BADGE } from "./queue-lifecycle.js";

// icon() 是注册表的**转发口**：语义名 → 渲染方式只有 icon-registry.js 一处判据，
// 这里不持有任何路径数据、也不做任何回退判断。
// options.className 供少数自带类名的场景使用（plan-dsl 的 node-msg-tool-icon）。
export function icon(name, size = 16, options = {}) {
  return renderIcon(name, size, options);
}

export function hydrateIcons(root = document) {
  root.querySelectorAll("[data-icon]").forEach(element => {
    element.innerHTML = icon(element.dataset.icon, Number(element.dataset.iconSize || 16));
  });
}

export function escapeHtml(value = "") {
  return String(value)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#039;");
}

export const markdown = renderMarkdown;

// renderSeqBadge 渲染「序号徽标」：一个大号等宽数字 + 下面一行小字单位。
//
// 出处是 goal 看板的 active seq（goal-board-view.js）：那里用同一形态说"这是本会话
// 第几个目标"。它的价值不在像素，而在**一种视觉只写一份**：字号/间距/大写单位一旦
// 两处各写一份，改配色时必然只改一处（本仓库反复防的漂移）。
//
// tone 只换颜色，不换结构：goal 看板用强调色（--accent），压缩条目用压缩帧那档灰
// （--compaction-frame-latest，与轨迹刻度、对话区分界同一份色）——同一个徽标在两块
// 面板里读起来仍然是同一件东西。
export function renderSeqBadge({ seq, unit, title = "", tone = "", failed = false } = {}) {
  const classes = ["seq-badge"];
  if (tone) classes.push(`is-${tone}`);
  if (failed) classes.push("is-failed");
  return `<span class="${classes.join(" ")}"${title ? ` title="${escapeHtml(title)}"` : ""}>
      <span class="seq-badge-num">${escapeHtml(String(seq ?? ""))}</span>
      <span class="seq-badge-unit">${escapeHtml(String(unit ?? ""))}</span>
    </span>`;
}

export function renderConversationComponent(messages = [], chat = {}, draft = "", anchor = null) {
  const model = renderConversationModel(messages, chat, draft, anchor);
  return { html: model.items.map(item => item.html).join(""), payloads: model.payloads };
}

// DRAFT_ROW_KEY 是页面 context 里「未发送草稿」那一行的稳定 key（渲染层据此对账
// DOM，见 conversation-view.js reconcile）。它不属于任何 message：草稿是投影、
// 不是消息，所以用独立的 chat: 前缀而不是 message:<id>。
export const DRAFT_ROW_KEY = "chat:draft";

// COMPACTION_FRONTIER_KEY 是对话页里「压缩分界」那一行的稳定 key。它不属于任何
// message：分界是会话级事实（单例），所以用独立的 chat: 前缀（同草稿行），渲染层
// 据此对账 DOM。
export const COMPACTION_FRONTIER_KEY = "chat:compaction-frontier";

// insertCompactionFrontier 在分界所在的那条消息之后插入一行「以上已压缩」虚线。
//
// anchor 是 compaction-format.js 里的 conversationCompactionAnchor 返回值（已算好
// 落点与文案；null = 本页不画线）。分界是**会话单例**，因此每个对话页最多一行——
// 历次压缩各插一行，读者会以为两条分界之间的对话还发给模型。
function insertCompactionFrontier(items, anchor) {
  if (!anchor || !anchor.messageID) return items;
  const at = items.findIndex(item => item.messageID && item.messageID === anchor.messageID);
  if (at < 0) return items;
  const rows = items.slice();
  rows.splice(at + 1, 0, { kind: "frontier", key: COMPACTION_FRONTIER_KEY, html: renderCompactionFrontierRow(anchor) });
  return rows;
}

// renderCompactionFrontierRow 渲染「以上已压缩」分界行：左右两条虚线夹一枚说明牌，
// 牌上是三件事——线在哪（label）、上方原文还能不能读（hint，明写不靠悬停）、以及
// 额外的 note。**不再提供帧正文入口**（2026-12）：前端不保留压缩栈组件与帧正文
// 读取能力，压缩帧的检索由后端按栈/ref 负责；这里只陈述"分界在哪"。
function renderCompactionFrontierRow(anchor) {
  const label = String(anchor.label || "");
  const note = String(anchor.note || "");
  return `<div class="conversation-compaction-frontier" data-conversation-key="${COMPACTION_FRONTIER_KEY}" data-wheel-kind="system" data-wheel-label="${escapeHtml(label)}" title="${escapeHtml(String(anchor.title || label))}">
      <span class="conversation-compaction-frontier-line" aria-hidden="true"></span>
      <span class="conversation-compaction-frontier-chip">
        <strong class="conversation-compaction-frontier-label">${escapeHtml(label)}</strong>
        <em class="conversation-compaction-frontier-hint">分界以上的原文仍在下方，可继续上翻阅读；只是不再随请求发给模型</em>
        ${note ? `<span class="conversation-compaction-frontier-note">${escapeHtml(note)}</span>` : ""}
      </span>
      <span class="conversation-compaction-frontier-line" aria-hidden="true"></span>
    </div>`;
}

// ── F-6 消息块 / 工具过程块：按邻接决定顶底圆角（融合 vs 分割）─────────────
//
// 用户口径（2026-10-12 拍板）："没有 llm→llm；相同元素如果需要分割，那么就是圆角
// 相对；如果不分割，就是两边都没有圆角"。落成渲染层的判据只有三条：
//   · 不同类（llm 正文块 ↔ 工具过程块）**始终融合** ⇒ 交界两侧圆角都置 0、间距归零；
//   · 同类默认**不分割** ⇒ 同样是"两边都没有圆角"（外侧角保留圆角）；
//   · **分割判据必须显式**：换轮次（round_id）或换角色归属（role_name）＝ 分割
//     ⇒ 两枚块圆角相对（上块下圆角 + 下块上圆角）、中间保留间距。
//   （"没有 llm→llm"= llm→llm 不是一种**独立**情形，走的就是上面这条同类判据。）
//
// 这里写类名同时写 data-*：宿主与测试按数据判，而不是按像素量。
//   is-joined-above / is-joined-below / is-joined-both
//   ⇒ data-joined-above / data-joined-below（"true" / "false"，三枚类只出一枚）
//
// D4 信号条（已按"做不到就写明"的口径登记）：融合只作用于**顶/底圆角与间距**；
// `.message::before` / `.plan-card::before` 仍是按块各自画的信号点，按块保留
// （做成贯通竖条要把点改线，超出本次融合口径，见 styles.css 同段注释）。

// conversationBlockFamily 给出渲染行的"块族"：llm（LLM 正文块）/ tools（工具过程块）
// / other（压缩分界行、草稿行、运行时活动带——它们自成一段，不参与融合）。
function conversationBlockFamily(item) {
  if (item?.kind === "message") return "llm";
  if (item?.kind === "tool" || item?.kind === "tools" || item?.kind === "axis") return "tools";
  return "other";
}

// blockAttribution 取一块的"归属"：llm 块的归属 = 轮次 + 角色归属（round_id /
// role_name，两个字段都已长在元素上）；工具过程块没有这两样（恒为空），因此相邻两
// 段工具过程默认不分割（与同类判据一致）。
function blockAttribution(item) {
  if (item?.kind !== "message") return "";
  return `${Number(item.message?.round_id || 0)}|${String(item.message?.role_name || "")}`;
}

// blocksFuse 判定上下相邻两行是否融合（融合 = 交界处圆角置 0、块间距归零）。
function blocksFuse(previous, next) {
  const previousFamily = conversationBlockFamily(previous);
  const nextFamily = conversationBlockFamily(next);
  if (previousFamily === "other" || nextFamily === "other") return false;
  if (previousFamily !== nextFamily) return true; // 不同类：llm ↔ 工具过程始终融合
  return blockAttribution(previous) === blockAttribution(next); // 同类：默认不分割
}

// joinedAttrs 把"上 / 下是否融合"翻成类名后缀与 data-* 片段（无融合时两者都空，
// 块的既有属性一字不动）。
function joinedAttrs(above = false, below = false) {
  const className = above && below
    ? " is-joined-both"
    : above ? " is-joined-above" : below ? " is-joined-below" : "";
  return {
    className,
    dataAttrs: ` data-joined-above="${above ? "true" : "false"}" data-joined-below="${below ? "true" : "false"}"`
  };
}

export const TOOL_DOMAIN_WINDOW_SIZE = 20;
export const TOOL_DOMAIN_EXPAND_STEP = 30;

// renderConversationModel 把一页的内容组装成渲染行：既定 message + （可选）本页
// 未发送的草稿行 + 运行时活动带。draft 为空/全空白时绝不插行——页面不会凭空多出
// 一条空白草稿（判据同 draft-lifecycle.js composerDraftRows）。
// anchor 是会话单例压缩分界（conversationCompactionAnchor 的返回值；null = 本会话
// 没压缩过、或分界不在本页），只决定「以上已压缩」那一行的落点。
export function renderConversationModel(messages = [], chat = {}, draft = "", anchor = null, streamPhase = "receiving", options = {}) {
  const payloads = new Map();
  const domainLimits = options?.domainLimits instanceof Map ? options.domainLimits : null;
  const items = insertCompactionFrontier(
    buildConversationItems(messages, { turnRunning: chat?.running === true }), anchor);
  const grouped = groupConversationItems(items);
  const rendered = grouped.map((item, index) => {
    const key = item.key || `${item.kind}-${index}`;
    // F-6：邻接在渲染期算（只有这里同时看得见上一条与下一条的 kind + 归属）。
    const joinedAbove = index > 0 && blocksFuse(grouped[index - 1], item);
    const joinedBelow = index < grouped.length - 1 && blocksFuse(item, grouped[index + 1]);
    const visibleLimit = item.kind === "tools"
      ? (domainLimits?.get(item.key) ?? TOOL_DOMAIN_WINDOW_SIZE)
      : TOOL_DOMAIN_WINDOW_SIZE;
    // 工具域的抽屉（窗口条 + 成员行）只渲染一次：模型把行 HTML 与成员行
    // 一起交给视图层，视图层按 key 对账时复用同一份成员 HTML。
    const domainParts = item.kind === "tools"
      ? renderToolDomainParts(item.members, payloads, visibleLimit, item.key)
      : null;
    const html = item.kind === "frontier"
      ? item.html
      : item.kind === "tools"
        ? renderToolCall(item.current, item.current.key, joinedAbove, joinedBelow, payloads, item.members.length, item.key, item.members, visibleLimit, domainParts)
      : item.kind === "tool"
        ? renderToolCall(item, key, joinedAbove, joinedBelow, payloads)
        : cachedMessageHTML(item.message, key, joinedAbove, joinedBelow, payloads);
    const meta = item.kind === "message"
      ? {
        kind: "message",
        role: item.message?.role || "",
        hasReasoning: Boolean(String(item.message?.reasoning_content || "").trim()),
        hasContent: Boolean(String(item.message?.content || "").trim())
      }
      : item.kind === "tool" || item.kind === "tools"
        ? { kind: "tool", toolCount: item.kind === "tools" ? item.members.length : 1, motion: item.kind === "tools" ? "tool-update" : "" }
        : { kind: item.kind };
    return item.kind === "tools"
      ? { key, html, meta, domainMembers: item.members, domainRows: domainParts?.rows ?? [] }
      : { key, html, meta };
  });
  // 页面 context = 既定 message + 本页未发送的草稿：草稿排在既有消息之后、
  // 运行时活动带之前——它是"这一页还没提交出去的那一份"（正文由壳层给出，判据
  // 见 draft-lifecycle.js composerDraftRows）。
  const draftText = String(draft ?? "");
  if (draftText.trim() !== "") {
    rendered.push({ key: DRAFT_ROW_KEY, html: renderDraftMessage(draftText, DRAFT_ROW_KEY), meta: { kind: "draft" } });
  }
  const hasRunningTool = grouped.some(item => item.kind === "tools"
    ? item.members.some(member => isToolRunningStatus(member.status))
    : item.kind === "tool" && isToolRunningStatus(item.status));
  const hasCustomActivity = typeof options?.activityHTML === "string";
  const activity = hasCustomActivity
    ? options.activityHTML
    : renderChatActivity(chat, streamPhase, { hasRunningTool });
  if (activity) {
    const key = "chat:activity";
    const wheelLabel = String(options?.activityLabel || "") || (chat.running ? "执行中" : chat.activation_pending ? "启动会话宿主" : "等待发送");
    rendered.push({ key, html: `<div class="chat-activity-tail" data-conversation-key="${key}" data-wheel-kind="system" data-wheel-label="${escapeHtml(wheelLabel)}">${activity}</div>` });
  }
  return { items: rendered, payloads };
}

// renderChatActivity 渲染对话流尾部的「运行时活动带」——状态文字始终可读，
// 只有调度器确认已进入持续流（100ms 滞回）后才附加局部活动线。
// 排队叠**不在这里**，见 renderMessageQueue：队列是贴着输入框上沿的一叠，宿主是
// #message-queue（输入框正上方），不进对话滚动区。
export function renderChatActivity(chat = {}, streamPhase = "receiving", options = {}) {
  const running = Boolean(chat.running);
  const activating = Boolean(chat.activation_pending);
  // 终态失败的持续呈现（2026-11-13 QA 发现 4b）：非运行 + chat.error 在场 =
  // 后端已终态失败（ChatState.Error，随 chat.changed 整份到达，下一回合的
  // chat.changed 不带 error 即清）。对话尾部必须有一块 role=alert 的失败带，
  // 不能只靠一闪而过的 toast——错误生命周期归后端，前端不自造清除时机。
  const failure = !running && !activating ? String(chat.error || "").trim() : "";
  if (failure !== "") {
    return `<section class="runtime-activity is-error" role="alert" data-motion-purpose="feedback" data-motion-trigger="state-change">
      <strong class="runtime-activity-copy runtime-activity-error">${escapeHtml(failure)}</strong>
    </section>`;
  }
  if (!running && !activating) return "";
  const hasRunningTool = Boolean(options.hasRunningTool);
  const receiving = streamPhase === "receiving" && !hasRunningTool;
  const label = activating ? "正在确认会话宿主…"
    : hasRunningTool ? "Loading tool…" : (receiving ? "Thinking…" : "Loading…");
  return `<section class="runtime-activity" role="status" aria-live="polite" aria-busy="true" data-motion-purpose="feedback" data-motion-trigger="state-change" data-motion-phase="${activating ? "waiting" : receiving ? "receiving" : "waiting"}">
    <strong class="runtime-activity-copy loading-shimmer" data-shimmer-text="${label}">${label}</strong>
  </section>`;
}

// renderConversationLoading 渲染会话切换/冷恢复时的局部结构占位。对话区已经
// 知道消息行的大致结构，因此使用 4 条与真实消息同宽的骨架，而不是通用 spinner
// 或整块空白；标题文字为无障碍与低动效环境提供确定的当前状态。
export function renderConversationLoading(mode = "switching") {
  const restoring = mode === "restoring";
  const label = restoring ? "正在恢复会话…" : "正在切换会话…";
  const rows = [
    "is-assistant is-long",
    "is-user is-short",
    "is-assistant is-medium",
    "is-assistant is-short"
  ].map((className, index) => `<div class="conversation-loading-row ${className}" style="--loading-index:${index}"><span></span><span></span></div>`).join("");
  return `<section class="conversation-switch-loading" data-session-loading="${restoring ? "restoring" : "switching"}" role="status" aria-label="${label}" aria-live="polite" aria-busy="true">
    <div class="conversation-loading-stack" aria-hidden="true">${rows}</div>
    <strong class="conversation-loading-caption loading-shimmer" data-shimmer-text="Loading…">Loading…</strong>
  </section>`;
}

// ── 队列区（两段） ────────────────────────────────────────────────────────
//
// 两段队列（设计稿 docs/2026-12-11-queue-lifecycle-and-subagent-observability/plan.md
// §1.2）：**编辑队列**在前端（本地事实：可排序、可退回编辑、可删除，全程不打后端，
// 由 edit-queue.js 拥有）；**就绪队列**在服务端（权威、append-only：只有 commit 入口
// 追加，loop 只读并清空）。本模块负责队列区的外框与就绪段；编辑段由 edit-queue.js
// 渲染好、从 options.editSegmentHTML 接入——两段各有各的主人，判据不重复。
//
// 就绪段条目**只读**：没有下标、没有拖拽把手、没有任何动作按钮——服务端权威队列是
// append-only 的，排序 / 撤回在它上面根本不存在。身份（client_msg_ids）仍带在 data 上。
export function renderMessageQueue(chat = {}, options = {}) {
  const editSegmentHTML = String(options.editSegmentHTML || "");
  const ready = renderReadyQueueSegment(chat, options);
  if (!editSegmentHTML && !ready) return "";
  const { authority, optimistic } = readyQueueItems(chat);
  return `<section class="message-queue" aria-label="等待发送的消息" data-queue-edit-count="${Number(options.editCount || 0)}" data-queue-ready-count="${authority.length + optimistic.length}">
    ${editSegmentHTML}
    ${ready}
  </section>`;
}

// readyQueueItems 收集就绪段的两个来源：服务端权威队列（input_queue_items /
// input_queue）与前端乐观桥接行（optimistic_queue_items，只在「commit 已发出、回执
// 未到」这一小段窗口里存在，撤掉之后这一段就空了）。
function readyQueueItems(chat = {}) {
  const authority = Array.isArray(chat.input_queue_items)
    ? chat.input_queue_items
    : (Array.isArray(chat.input_queue) ? chat.input_queue : []).map(content => ({ content: String(content) }));
  const optimistic = Array.isArray(chat.optimistic_queue_items) ? chat.optimistic_queue_items : [];
  return { authority, optimistic };
}

// renderReadyQueueSegment 渲染就绪段：折叠头（N 条排队中）+ 只读条目。
export function renderReadyQueueSegment(chat = {}, options = {}) {
  const { authority, optimistic } = readyQueueItems(chat);
  const count = authority.length + optimistic.length;
  if (!count) return "";
  const collapsed = options.collapsed === true;
  const rows = [
    ...authority.map((item, index) => renderReadyQueueRow(item, index, false)),
    ...optimistic.map((item, index) => renderReadyQueueRow(item, authority.length + index, true))
  ].join("");
  return `<div class="message-queue-segment" data-queue-segment="ready">
    ${renderQueueSegmentHead({ segment: "ready", count, label: "条排队中", collapsed })}
    <div class="message-queue-rows" data-queue-rows="ready"${collapsed ? " hidden" : ""}>${rows}</div>
  </div>`;
}

// renderReadyQueueRow 渲染一条就绪队列条目：单行正文 + 身份，**没有任何动作入口**。
// 乐观桥接行（optimistic）多一个 is-optimistic 记号：它还没被后端确认，但同样没有
// 下标、没有编辑动作（编辑队列才是可编辑的那一段）。
function renderReadyQueueRow(item, index, optimistic) {
  const label = String(index + 1).padStart(2, "0");
  const row = queueRowText(item?.content);
  const clientIDs = Array.isArray(item?.client_msg_ids) ? item.client_msg_ids.join(" ") : "";
  return `<article class="queued-message${optimistic ? " is-optimistic" : ""}" data-queue-segment="ready"${optimistic ? ' data-optimistic="true"' : ""}${clientIDs ? ` data-client-msg-ids="${escapeHtml(clientIDs)}"` : ""} aria-label="排队 ${label}，等待发送">
      <span class="queued-message-lead" aria-hidden="true">${icon("corner-down-right", 14)}</span>
      <span class="queued-message-text"${row.tip ? ` data-tip="${escapeHtml(row.tip)}"` : ""}>${escapeHtml(row.line)}</span>
    </article>`;
}

// renderQueueSegmentHead 渲染队列区两段共用的折叠头（N 条 + 折叠箭头）。折叠状态由
// 宿主（chat-view.js）持有：头是一个按钮，点了就收起 / 展开对应那段。
export function renderQueueSegmentHead({ segment = "", count = 0, label = "", collapsed = false } = {}) {
  const name = String(segment || "");
  const text = `${Number(count || 0)} ${label}`;
  // 两枚箭头都在 DOM 里，折起 / 展开只切 hidden：折叠状态是宿主的 DOM 状态，不靠
  // 重画推导，也不需要额外动效（动效只走 opacity / transform 白名单）。
  // 类名：text-button 负责"抹掉组件库的按钮皮"（透明底、无描边，见
  // text-button-chrome.test.mjs），collapse-summary 复用全站折叠头的既有视觉语言
  // （灰字、小号、字距与箭头位），queue-segment-head 是本模块的钩子。
  return `<button type="button" class="text-button collapse-summary queue-segment-head" data-queue-collapse="${escapeHtml(name)}" aria-expanded="${collapsed ? "false" : "true"}" aria-controls="queue-rows-${escapeHtml(name)}">
      <span class="queue-segment-title">${escapeHtml(text)}</span>
      <span class="queue-segment-chevron" data-queue-chevron="${escapeHtml(name)}" aria-hidden="true">
        <span data-queue-chevron-open"${collapsed ? " hidden" : ""}>${icon("chevron-down", 13)}</span>
        <span data-queue-chevron-closed"${collapsed ? "" : " hidden"}>${icon("chevron-up", 13)}</span>
      </span>
    </button>`;
}

// queueRowText 把排队正文压成单行条要的两份文本：line 是条上显示的那一行（连续
// 空白压缩成单个空格，免得换行把一行撕出空洞），tip 是完整原文（保留换行，交给
// data-tip）。两份都原样交给 escapeHtml，正文里的标签不会被当成 HTML。
export function queueRowText(value) {
  const original = String(value ?? "");
  return { line: original.replace(/\s+/g, " ").trim(), tip: original.trim() };
}

// renderDraftMessage 渲染「未发送草稿」行：本会话当前还没提交出去的正文（仍活在
// 输入框里，生命周期见 draft-lifecycle.js）。形状与排队条同族（单行条），差别用
// 强调色 + 右侧「待发送」标签表达。身份有三处可判：meta.kind="draft"、`is-draft`
// 类、`data-draft`/`data-unsent` 标记——渲染层与测试都不靠正文猜。
// 它是投影：不进 conversation、不派 message id、也不回写输入框（输入框正文才是
// 本地事实源）。
function renderDraftMessage(text, key) {
  const row = queueRowText(text);
  return `<article class="queued-message draft-message is-draft" data-conversation-key="${escapeHtml(key)}" data-draft="true" data-unsent="true" aria-label="未发送草稿，待发送">
      <span class="queued-message-lead" aria-hidden="true">${icon("message", 14)}</span>
      <span class="queued-message-text"${row.tip ? ` data-tip="${escapeHtml(row.tip)}"` : ""}>${escapeHtml(row.line)}</span>
      <span class="queued-message-flag">待发送</span>
    </article>`;
}

// settledToolStatus 是"没有结果的工具调用什么时候必须停止转圈"的唯一判据，
// 对话页（buildConversationItems）与轨迹页（buildTrajectory）共用这一份：
//   - 回合还在跑（turnRunning=true）→ 保持运行中（调用可能真的在执行）；
//   - 结果已配对（outputAttached=true）→ 原状态说话（success/error 不改写）；
//   - 其余（回合已结束、结果从没到）→ interrupted（已中断）。2026-11-12 事故：
//     被杀回合的调用在对话页/轨迹页永久显示"运行中"，用户无法判断卡死还是已结束。
// terminal 状态（success/error/cancelled/interrupted/unknown…）一律原样返回。
export function settledToolStatus(status, { outputAttached = true, turnRunning = false } = {}) {
  const value = String(status ?? "").trim().toLowerCase();
  if (value !== "running" && value !== "pending") return value;
  if (outputAttached || turnRunning) return value;
  return "interrupted";
}

export function buildConversationItems(messages = [], options = {}) {
  const turnRunning = options.turnRunning === true;
  const items = [];
  // 配对键 = 框架 tool-call id（tool.started 与 tool_result 同源）；不按名字回退
  // 猜配对，否则同名并发工具会被并成一行。
  const pendingByID = new Map();
  for (const [messageIndex, message] of messages.entries()) {
    if (isInternalConversationMessage(message)) continue;
    // 应用自动提交的作业完成通知（后台作业 / 子代理作业终态）不是人说的话：
    // 不在对话区画用户气泡（判据唯一在 async-notice.js）。行本身不动——agent 靠它
    // 知道作业终态，轨迹页（trajectory.js）也照旧全文可查。
    if (isAsyncCompletionNotice(message)) continue;
    if (!message.tool) {
      // 历史快照可能残留没有 tool 身份的工具输出正文（role=tool/tool_result 或
      // kind=tool_output）。它从不是对话消息：渲染成安全的 error 工具占位卡，
      // 原始 payload 只留在轨迹数据，绝不外溢进对话区。
      const orphanRole = String(message.role || "").trim().toLowerCase();
      const orphanKind = String(message.kind || "").trim().toLowerCase();
      if (orphanKind === "tool_output" || orphanRole === "tool" || orphanRole === "tool_result") {
        const placeholderName = orphanRole === "tool_result" ? "tool_result"
          : orphanRole === "tool" ? "tool"
          : orphanKind === "tool_output" ? "tool_output" : "tool";
        items.push({
          kind: "tool",
          key: `tool-orphan:${message.id || messageIndex}`,
          messageID: String(message.id || ""),
          id: "",
          name: placeholderName,
          input: "",
          output: "工具结果缺少关联身份",
          error: "工具结果缺少关联身份",
          status: "error",
          duration: 0,
          outputAttached: false,
          resultRef: "",
          truncated: false,
          totalChars: 0
        });
        continue;
      }
      // messageID：分界行要按事件序号与消息行对位（判据见 compaction-format.js 的
      // messageOrdinal / conversationCompactionAnchor），
      // 因此每条渲染行都带上自己的消息 id，不靠渲染层回查 messages。
      items.push({ kind: "message", key: `message:${message.id || messageIndex}`, messageID: String(message.id || ""), message });
      continue;
    }
    const tool = message.tool;
    const isOutput = message.role === "tool_result";
    if (isOutput) {
      const target = tool.id ? pendingByID.get(tool.id) : null;
      if (target) {
        target.output = tool.error || tool.result || message.content || "";
        target.error = tool.error || "";
        target.status = tool.error ? "error" : (tool.status || "success");
        target.duration = tool.duration || target.duration;
        target.outputAttached = true;
        target.resultRef = tool.result_ref || "";
        target.truncated = Boolean(tool.truncated);
        target.totalChars = Number(tool.total_chars) || 0;
        continue;
      }
    }
    const isAssistantLead = !isOutput &&
      String(message.role || "").trim().toLowerCase() === "assistant" &&
      String(message.content || "").trim() !== "";
    // tool.id 是框架调用身份。旧快照可能同时含 live start 与冷加载 start；
    // 同身份只保留第一条可见行，等待 result 合并，不把重复 start 计入工具域。
    if (!isOutput && tool.id && pendingByID.has(tool.id)) {
      const existing = pendingByID.get(tool.id);
      existing.input = existing.input || tool.arguments || "";
      if (isAssistantLead && !existing._leadEmitted) {
        const idx = items.indexOf(existing);
        const leadItem = {
          kind: "message",
          key: `message:${message.id || messageIndex}:lead`,
          messageID: String(message.id || ""),
          message: { ...message, tool: undefined }
        };
        if (idx >= 0) items.splice(idx, 0, leadItem);
        else items.push(leadItem);
        existing._leadEmitted = true;
      }
      if (!existing.outputAttached) {
        existing.status = tool.status || "pending";
        existing.duration = tool.duration || existing.duration;
      }
      continue;
    }
    const item = {
      kind: "tool",
      key: `tool:${tool.id || message.id || messageIndex}`,
      messageID: String(message.id || ""),
      turnKey: String(message.turn_id || message.request_id || tool.turn_id || tool.request_id || "").trim(),
      id: tool.id || "",
      name: tool.name || "tool",
      // 工具分类不逐行携带（kind 已退役）：渲染层按 name 查快照目录
      // （tool-permission-icon.js）。item.kind 是渲染行类型（"tool"/"message"），
      // 与权限组互不相干。
      input: tool.arguments || "",
      output: tool.error || tool.result || (isOutput ? message.content || "" : ""),
      error: tool.error || "",
      status: tool.status || (isOutput ? "success" : "pending"),
      duration: tool.duration || 0,
      outputAttached: isOutput || Boolean(tool.result || tool.error),
      resultRef: tool.result_ref || "",
      truncated: Boolean(tool.truncated),
      totalChars: Number(tool.total_chars) || 0,
      _leadEmitted: isAssistantLead
    };
    if (isAssistantLead) {
      items.push({
        kind: "message",
        key: `message:${message.id || messageIndex}:lead`,
        messageID: String(message.id || ""),
        message: { ...message, tool: undefined }
      });
    }
    items.push(item);
    if (item.id) pendingByID.set(item.id, item);
  }
  // 配对全部结束后统一收敛：没有结果行、回合也已结束的调用停在已中断，
  // 不再永久"正在运行"（判据唯一在 settledToolStatus，轨迹页同源）。
  for (const item of items) {
    if (item.kind !== "tool") continue;
    item.status = settledToolStatus(item.status, {
      outputAttached: item.outputAttached === true,
      turnRunning
    });
  }
  return items;
}

function isInternalConversationMessage(message) {
  if (!message) return false;
  if (message.kind === "internal") return true;
  return message.role === "system" && String(message.content || "").includes("⟦");
}

function hasVisibleAssistantOutput(message) {
  if (!message || message.role !== "assistant") return false;
  return String(message.content || "").trim().length > 0;
}

// 连续工具调用组成一个“工具域”：对话区只露出该域最新的那一条，历史工具仍在
// 轨迹页完整可查。消息、压缩分界与空 assistant 占位都会切断工具域。
//
// current 只是该域的**身份代表**（折叠摘要、轨迹锚点、权限图标取它）；轮级状态
// 不再取代表，而是由 aggregateToolDomainStatus 对全部成员聚合得出。
function groupConversationItems(items) {
  const grouped = [];
  let pendingTools = [];
  const flushTools = () => {
    if (!pendingTools.length) return;
    if (pendingTools.length === 1) {
      grouped.push(pendingTools[0]);
    } else {
      const latest = pendingTools.at(-1);
      grouped.push({
        kind: "tools",
        key: `tools:${pendingTools[0].key}`,
        members: pendingTools.slice(),
        current: latest
      });
    }
    pendingTools = [];
  };
  for (const item of items) {
    if (item.kind === "frontier") {
      flushTools();
      grouped.push(item);
      continue;
    }
    if (item.kind === "tool") {
      if (pendingTools.length > 0) {
        const prevTurn = pendingTools[pendingTools.length - 1].turnKey || "";
        const currTurn = item.turnKey || "";
        if (prevTurn !== "" && currTurn !== "" && prevTurn !== currTurn) {
          flushTools();
        }
      }
      pendingTools.push(item);
      continue;
    }
    if (item.kind !== "message") {
      flushTools();
      grouped.push(item);
      continue;
    }
    const message = item.message;
    if (message.role === "user") {
      flushTools();
      grouped.push(item);
      continue;
    }
    if (message.role === "assistant" && !hasVisibleAssistantOutput(message)) {
      // 结构性空 assistant 占位 / 仅含 reasoning_content 的思考步骤都不显示：
      // 思考步骤不是用户可见的对话分隔，不得切断前后工具域（否则一次 ReAct 里
      // 每个隐藏思考步都把工具调用拆成一串独立容器，同轮工具不收敛）。
      // 可见正文的 assistant 消息仍会走下面的 flushTools 正常切分。
      continue;
    }
    flushTools();
    grouped.push(item);
  }
  flushTools();
  return grouped;
}

export function renderSources(sources = []) {
  if (!sources.length) return '<span class="muted list-empty">暂无 Agent 已读文件</span>';
  return sources.map(source => {
    const sourceIcon = source.kind === "capability" ? "folder" : "file";
    return `<article class="source-item">
      <span class="source-icon">${icon(sourceIcon, 15)}</span>
      <div><strong>${escapeHtml(source.name || source.path)}</strong><small title="${escapeHtml(source.path || "")}">${escapeHtml(source.path || "")}</small></div>
      <span class="source-kind">${escapeHtml(shortKind(source.kind))}</span>
    </article>`;
  }).join("");
}

// wheelSnippet 把消息正文压成轮轴标签用的一行摘要。
export function wheelSnippet(text = "", limit = 32) {
  const flat = String(text).replace(/\s+/g, " ").trim();
  if (!flat) return "（空）";
  return flat.length > limit ? `${flat.slice(0, limit)}…` : flat;
}

// renderMessageBody 渲染消息正文：**用户消息**把「用户附的文件引用」（`@路径` / 裸路径）
// 渲染成 chip（file-reference.js 的同一枚 chip，正文宿主），其余角色保持原样。
// chip 只是渲染层的识别：正文文本一个字都不改，roll/wheel/agent 看到的仍是完整路径
// （用户附的文件因此能在正文里被看见，agent 据此自己 read_file/grep）。
//
// `key` 是这一行的对话 key：随正文一起传给 markdown，让沙箱渲染块拿到稳定身份
// `<行 key>#<围栏序号>`（见 markdown.js 的 nextEmbedKey 与 embed-buffering.js）。
function renderMessageBody(message, role, key = "") {
  const content = message.content || "";
  const options = { rowKey: String(key || "") };
  return role === "user" ? markdown(content, { ...options, fileRefs: true }) : markdown(content, options);
}

// ── 行级渲染缓存（M5 + 2026-12-04 重定 key）──────────────────────────────────
// renderMessageBody 的 markdown 渲染是快照/增量重应用的热点：每条事件、每帧
// cadence 都会重建整页模型，长会话一页上百行、单行正文上万字符。
//
// **2026-12-04 修的是 key 的选法，不是"要不要缓存"**：旧实现按"行指纹"做 key，
// 于是同一行每来一个 delta 就多一条**新条目**（旧版本还占着位子），1050 行窗口
// 在 600 条上限里立刻开始互相淘汰——实测每帧有几百行 markdown 被重新渲染
// （CPU profile：isHorizontalRule 8.7% + renderInline 6.8% + escapeHtml 9.1%，
// 见 gui/frontend/bench/profile.mjs）。现在 key = **行身份**（message:<id>），
// 值里存指纹与 html：一行只占一条，指纹不变就命中，变了就地替换。容量因此有
// 明确上界（= 活着的行数），流式增长不再制造垃圾条目。
//
// 指纹仍必须覆盖 renderMessage 读取的全部输入（正文/推理/归属/图片/可编辑态/
// 邻接状态/行 key）；markdown() 对 (content, rowKey) 是纯函数（embed key =
// <行 key>#<n>，确定性），缓存不改变任何身份。
const messageHTMLCache = new Map();
// MESSAGE_HTML_CACHE_MAX 是行缓存条数上限（按**行**计，不再按版本计）。千行级
// 窗口要装得下，否则又退化成上面的互相淘汰；超出的按 LRU 逐出。
const MESSAGE_HTML_CACHE_MAX = 4000;
const messageHTMLCacheCounters = { hits: 0, misses: 0 };

// contentFingerprint 是正文的廉价指纹（长度 + djb2），按**正文串身份**记忆。
//
// 它每帧对每一行的正文各算一次，是 O(总字符) 的：千行会话里光这一项就是每帧
// 数十万次 charCodeAt（profile 里 9.3%）。记忆之后，未变的行直接复用上一次的
// 读数（同一字符串对象的哈希由运行时缓存，查表近似 O(1)）。
const contentFingerprintCache = new Map();
const CONTENT_FINGERPRINT_CACHE_MAX = 4096;

function contentFingerprint(value) {
  const text = String(value ?? "");
  const cached = contentFingerprintCache.get(text);
  if (cached !== undefined) return cached;
  let hash = 5381;
  for (let index = 0; index < text.length; index++) {
    hash = ((hash << 5) + hash + text.charCodeAt(index)) | 0;
  }
  const fingerprint = `${text.length}:${hash}`;
  if (contentFingerprintCache.size >= CONTENT_FINGERPRINT_CACHE_MAX) {
    contentFingerprintCache.delete(contentFingerprintCache.keys().next().value);
  }
  contentFingerprintCache.set(text, fingerprint);
  return fingerprint;
}

function messageHTMLFingerprint(message, key, above, below) {
  const images = message?.role === "user" ? messageImages(message) : [];
  const imageSignature = images
    .map(image => `${String(image.ref)}|${String(image.name)}|${Number(image.width) || 0}|${Number(image.height) || 0}`)
    .join(",");
  const documents = message?.role === "user" ? messageDocuments(message) : [];
  const documentSignature = documents
    .map(doc => `${String(doc.ref)}|${String(doc.name)}|${String(doc.mime_type || "")}|${Number(doc.bytes) || 0}`)
    .join(",");
  return [
    String(key), String(message?.role || ""),
    contentFingerprint(message?.content), contentFingerprint(message?.reasoning_content),
    String(message?.role_name || ""), Number(message?.round_id || 0), Number(message?.unit_seq || 0),
    String(message?.config_role || ""), String(message?.config_model || ""), String(message?.config_provider || ""),
    message?.editable === true ? "e" : "n", Number(message?.event_seq || 0),
    String(message?.edit_disabled_reason || ""), above ? "a" : "-", below ? "b" : "-", imageSignature, documentSignature,
    message?.pending_queue === true ? "p" : "-"
  ].join("~");
}

// cachedMessageHTML 返回 renderMessage 的缓存结果（key = 行身份，值 = 指纹 + html）。
// payloads 的副作用（用户行 copyKey）不参与缓存：命中时也必须重新登记，点击动作
// 读的是本次调用的 payloads。
function cachedMessageHTML(message, key, above, below, payloads) {
  const fingerprint = messageHTMLFingerprint(message, key, above, below);
  const cached = messageHTMLCache.get(key);
  if (cached !== undefined && cached.fingerprint === fingerprint) {
    // 命中即刷新 LRU 序（删了再插），保证热行不被冷行挤掉。
    messageHTMLCache.delete(key);
    messageHTMLCache.set(key, cached);
    messageHTMLCacheCounters.hits += 1;
    const content = String(message?.content ?? "");
    if (message?.role === "user" && content.trim() !== "") {
      payloads.set(`message-copy:${key}`, content);
    }
    return cached.html;
  }
  const html = renderMessage(message, key, above, below, payloads);
  messageHTMLCacheCounters.misses += 1;
  messageHTMLCache.delete(key);
  if (messageHTMLCache.size >= MESSAGE_HTML_CACHE_MAX) {
    messageHTMLCache.delete(messageHTMLCache.keys().next().value);
  }
  messageHTMLCache.set(key, { fingerprint, html });
  return html;
}

// messageRenderCacheStats 是渲染缓存的诊断面（live-diag 同款口径：只读、
// 不参与业务状态）：供测试与控制台核对命中率与容量边界。
export function messageRenderCacheStats() {
  return {
    size: messageHTMLCache.size,
    hits: messageHTMLCacheCounters.hits,
    misses: messageHTMLCacheCounters.misses,
    max: MESSAGE_HTML_CACHE_MAX
  };
}

function renderMessage(message, key, above = false, below = false, payloads = new Map()) {
  const role = message.role || "assistant";
  const joined = joinedAttrs(above, below);
  const label = roleIdentity(message, role);
  const reasoning = String(message.reasoning_content || "").trim();
  const roundID = Number(message.round_id || 0);
  const images = role === "user" ? messageImages(message) : [];
  const documents = role === "user" ? messageDocuments(message) : [];
  const wheelKind = role === "user" ? "user" : role === "system" ? "system" : role === "assistant" ? (String(message.content || "").trim() ? "agent" : "think") : "other";
  // 轮轴标签：正文为空但带了图片/文档时不能写成「（空）」——用户确实发了附件。
  const attachmentFallback = [
    images.length ? `图片 ×${images.length}` : "",
    documents.length ? `文档 ×${documents.length}` : ""
  ].filter(Boolean).join(" · ");
  const wheelText = String(message.content || "").trim() || reasoning || attachmentFallback;
  const wheelLabel = `${role === "user" ? "你" : role === "system" ? "系统" : label} · ${wheelSnippet(wheelText)}`;
  const actions = renderUserMessageActions(message, key, payloads);
  const body = `<div class="message-body" data-message-body="true">${renderMessageBody(message, role, key)}</div><!--/seelex-message-body-->`;
  // 文档芯片挂在用户消息气泡**上方**（复用 composer-attachments.js 的只读文档芯片）；
  // 图片挂在正文**下面**，缩略图字节由 message-images.js 注水。
  const documentStrip = role === "user" ? renderMessageDocuments(documents) : "";
  const imageStrip = role === "user" ? renderMessageImages(images) : "";
  // 队列整批提交后的 pending 标识（词表来自 queue-lifecycle.js 的 QUEUE_PENDING_BADGE，
  // 放在 body 之外；conversation-view 的领养守卫按同一 selector 比较，标识消失时整行换代）。
  const pendingFlag = role === "user" && message?.pending_queue === true
    ? `<span class="queued-message-flag message-pending-flag" data-pending-queue="true" title="${escapeHtml(QUEUE_PENDING_BADGE.title)}" role="status">${escapeHtml(QUEUE_PENDING_BADGE.text)}</span>`
    : "";
  const content = role === "user"
    ? `<div class="message-user-cluster">${documentStrip}${pendingFlag}${body}${imageStrip}${actions}</div>`
    : `${body}${actions}`;
  return `<article class="message ${escapeHtml(role)}${messageRoleClass(message)}${joined.className}" data-conversation-key="${escapeHtml(key)}" data-trajectory-key="${escapeHtml(key)}" data-wheel-kind="${wheelKind}" data-wheel-label="${escapeHtml(wheelLabel)}" data-role-name="${escapeHtml(String(message.role_name || ""))}" data-round-id="${roundID}"${joined.dataAttrs}>
    ${content}
  </article>`;
}

// messageDocuments 取一条消息随行的文档（只有用户行会有；其它角色一律空）。
// 判据唯一：`message.documents`（protocol.Message.Documents）。
function messageDocuments(message) {
  const list = Array.isArray(message?.documents) ? message.documents : [];
  return list.filter(document => String(document?.ref ?? "") !== "");
}

// renderMessageDocuments 画用户消息气泡上方的文档芯片条；复用 composer-attachments.js
// 的只读文档芯片（单一实现），空列表整块收起。
function renderMessageDocuments(documents) {
  if (!documents.length) return "";
  const chips = documentStripHTML(documents, { removable: false });
  if (!chips) return "";
  return `<div class="message-documents" role="group" aria-label="随这条消息发送的文档">${chips}</div>`;
}

// messageImages 取一条消息随行的图片（只有用户行会有；其它角色一律空）。
//
// 判据只有一处：`message.images`（后端把用户消息随行图片写在这里，见
// protocol.Message.Images）。前端不从正文、不从队列、不从输入框状态猜"这条消息
// 是不是带了图"——猜出来的东西在刷新后一定对不上。
function messageImages(message) {
  const list = Array.isArray(message?.images) ? message.images : [];
  return list.filter(image => String(image?.ref ?? "") !== "");
}

// renderMessageImages 画用户消息的图片条；空列表整块收起（不吃高度、不吃指针）。
function renderMessageImages(images) {
  if (!images.length) return "";
  const figures = images.map(image => {
    const ref = String(image.ref);
    const name = String(image?.name ?? "") || "图片";
    const dimensions = Number(image?.width) > 0 && Number(image?.height) > 0
      ? `${Number(image.width)}×${Number(image.height)}`
      : "";
    const title = dimensions === "" ? name : `${name}（${dimensions}）`;
    return `<figure class="message-image" data-message-image-figure="${escapeHtml(ref)}">`
      + `<button type="button" class="message-image-open" data-message-image-open="${escapeHtml(ref)}"`
      + ` title="点击用系统默认查看器打开 ${escapeHtml(title)}" aria-label="打开图片 ${escapeHtml(title)}">`
      + `<img class="message-image-thumb" data-message-image="${escapeHtml(ref)}" alt="${escapeHtml(name)}" loading="lazy" draggable="false" />`
      + `</button>`
      + `</figure>`;
  }).join("");
  return `<div class="message-images" role="group" aria-label="随这条消息发送的图片">${figures}</div>`;
}

// renderUserMessageActions 只给真实用户行生成复制/编辑动作。复制正文进入既有
// payload Map（由 conversation-view 的 copyText 通道消费）；编辑是否可用只认
// 后端字段 editable/event_seq，前端不按窗口条数推断。
function renderUserMessageActions(message, key, payloads) {
  if (message?.role !== "user") return "";
  // 作业完成通知是应用提交的，不是用户发的：不给「编辑并分叉发送」这一组动作
  // （它与气泡同源，正常路径上这条行已经被 buildConversationItems 挡掉；这一道是
  // 任何绕过那条过滤的渲染点的兜底，判据同一份）。
  if (isAsyncCompletionNotice(message)) return "";
  const content = String(message.content ?? "");
  if (!content.trim()) return "";
  const copyKey = `message-copy:${key}`;
  payloads.set(copyKey, content);
  const eventSeq = Number(message.event_seq || 0);
  const editable = message.editable === true && Number.isSafeInteger(eventSeq) && eventSeq > 0;
  const reason = String(message.edit_disabled_reason || "").trim();
  const editTitle = editable ? "编辑并分叉发送" : (reason || "这条消息不能编辑");
  return `<div class="message-actions" role="group" aria-label="用户消息操作">
    <button type="button" class="message-action" data-copy="${escapeHtml(copyKey)}" title="复制原文" aria-label="复制这条用户消息">${icon("copy", 14)}<span>复制</span></button>
    <button type="button" class="message-action" data-edit-message="${escapeHtml(key)}" data-event-seq="${eventSeq}" data-edit-disabled="${editable ? "false" : "true"}" title="${escapeHtml(editTitle)}" aria-label="${editable ? "编辑这条用户消息并分叉" : escapeHtml(`不能编辑：${editTitle}`)}" aria-disabled="${editable ? "false" : "true"}">${icon("edit", 14)}<span>${editable ? "编辑" : "不可编辑"}</span></button>
  </div><!--/seelex-message-actions-->`;
}

// messageRoleClass 给群聊归属加一层视觉分区（CSS class 后缀）：同一轮对话里
// EXEC（main）与 ADVISOR（tl）都是 provider role=assistant，光看 role 分不出来；
// 背景色于是成为"谁在说话"的第一线索。无归属的消息（普通 assistant）不加类，
// 保持既有观感不变。
export function messageRoleClass(message) {
  const roleName = String(message?.role_name || "").trim();
  if (roleName === "main") return " is-exec";
  if (roleName === "tl" || roleName === "techlead") return " is-advisor";
  if (roleName === "user") return " is-user";
  if (roleName) return " is-role";
  return "";
}

// roleIdentity 返回消息所属 agent 的展示身份：群聊角色归属优先
// （main → EXEC、tl/techlead → ADVISOR），无归属时回退到 provider role 文案。
// 两个 agent 都渲染成同一个 AGENT/Seelex 会让"主持该轮次的 agent"不可辨。
export function roleIdentity(message, role = message?.role || "assistant") {
  const roleName = String(message?.role_name || "").trim();
  if (roleName && roleName !== "user") {
    if (roleName === "main") return "EXEC";
    if (roleName === "tl" || roleName === "techlead") return "ADVISOR";
    return roleName.toUpperCase();
  }
  return role === "user" ? "YOU" : role === "assistant" ? "AGENT" : role.toUpperCase();
}

// renderToolDomainParts 渲染工具域抽屉的**唯一入口**：滑动窗口（默认最近
// TOOL_DOMAIN_WINDOW_SIZE 条）+ 顶部的窗口条 + 窗口内的成员行。
//
// 成员行的 HTML 在这里只渲染一次：模型（renderConversationModel）把 rows 交给
// 视图层（conversation-view），视图层按 key 对账时复用同一份，不再重渲染
// （单一实现：窗口条文案与成员标记规则只有这一处）。
//
// 返回：rows = [{ key, html }]（窗口内成员，按窗口顺序）、listHTML = 抽屉整体
// HTML、hiddenCount = 被折叠的更早调用数。
export function renderToolDomainParts(members, payloads = new Map(), visibleLimit = TOOL_DOMAIN_WINDOW_SIZE, domainKey = "") {
  const list = Array.isArray(members) ? members : [];
  const limit = visibleLimit === Infinity
    ? Infinity
    : (Number.isFinite(Number(visibleLimit)) && Number(visibleLimit) > 0
      ? Math.trunc(Number(visibleLimit))
      : TOOL_DOMAIN_WINDOW_SIZE);
  const visibleMembers = list.length > limit ? list.slice(-limit) : list;
  const hiddenCount = list.length - visibleMembers.length;
  const resolvedDomainKey = domainKey || (list[0]?.key ? `tools:${list[0].key}` : "");
  const windowBar = hiddenCount > 0
    ? `<div class="tool-domain-window-bar" data-tool-domain-window="${escapeHtml(resolvedDomainKey)}">
      <span class="tool-domain-window-summary">更早 ${hiddenCount} 次调用已折叠（当前显示最近 ${visibleMembers.length}/${list.length}）</span>
      <div class="tool-domain-window-actions">
        <button type="button" class="tool-domain-window-btn" data-tool-domain-more="${escapeHtml(resolvedDomainKey)}">加载更早 ${Math.min(TOOL_DOMAIN_EXPAND_STEP, hiddenCount)} 次</button>
        <button type="button" class="tool-domain-window-btn" data-tool-domain-all="${escapeHtml(resolvedDomainKey)}">全部</button>
      </div>
    </div>`
    : "";
  const rows = visibleMembers.map(member => ({
    key: String(member?.key || ""),
    html: renderToolCall(member, member.key, false, false, payloads)
  }));
  const listHTML = `<div class="tool-domain-list" data-scroll-window="tool-domain" tabindex="0">${windowBar}${rows.map(row => row.html).join("")}</div>`;
  return { rows, listHTML, hiddenCount, visibleCount: visibleMembers.length, total: list.length };
}

// renderToolDomainList 渲染工具域的抽屉列表（只要整段 HTML 的调用方用它）：
// 默认使用滑动窗口只渲染最近 visibleLimit（20）条，更早的调用折叠在顶部的
// .tool-domain-window-bar 中，用户可按需本地展开（+30 / 全部），不触发后端
// RPC 也不撑爆 DOM。
export function renderToolDomainList(members, payloads = new Map(), visibleLimit = TOOL_DOMAIN_WINDOW_SIZE, domainKey = "") {
  return renderToolDomainParts(members, payloads, visibleLimit, domainKey).listHTML;
}

// formatToolDomainSummary 按工具名统计本段内各工具调用次数，产出自然语言摘要：
//   - 单种工具：`bash 了 24 次`
//   - 多种工具混合（按频次降序，同频次按首次出现序）：`bash 了 18 次、read_file 了 6 次`
//   - 工具种类超过 maxItems（默认 3）时展示前几项 + `等 N 项工具`
export function formatToolDomainSummary(members, maxItems = 3) {
  const list = Array.isArray(members) ? members : [];
  if (list.length === 0) return "";
  const counts = new Map();
  for (const member of list) {
    const name = String(member?.name || "tool").trim() || "tool";
    counts.set(name, (counts.get(name) || 0) + 1);
  }
  const entries = [...counts.entries()].sort((a, b) => b[1] - a[1]);
  const limit = Number.isFinite(Number(maxItems)) && Number(maxItems) > 0 ? Math.trunc(Number(maxItems)) : 3;
  const shown = entries.slice(0, limit).map(([name, count]) => `${name} 了 ${count} 次`).join("、");
  if (entries.length > limit) {
    return `${shown}等 ${entries.length} 项工具`;
  }
  return shown;
}

// aggregateToolDomainStatus 聚合工具域（工具轮）的**轮级状态**：轮级状态的唯一
// 实现——视图层不重算，成员状态各算各的。
//
// 语义（2026-12-18）：轮级状态与成员顺序**无关**——
//   任一成员失败 → 轮级失败；否则任一成员运行中 → 轮级运行中；
//   否则任一成员已取消 → 轮级已取消；否则 → 轮级完成。
// 旧实现取"最后一条成员"的状态给整轮染色（[success, error] 与 [error, success]
// 的轮级状态相反），并且 styles.css 的后代选择器会把展开区里成功的子条目一起
// 染红。
//
// 轮级 class 用**域级专用**类名（tool-domain-has-error 等），与成员状态类
// （is-error / is-success / is-running / is-cancelled）不重名：父域的 class 不会
// 命中成员节点，失败信息只落在成员行自己身上。折叠摘要用"失败 N/M"计数表达
// 本轮失败（角标是纯文本：append-only 补丁只复制 textContent，内嵌图标会被丢掉）。
function aggregateToolDomainStatus(members = []) {
  const list = Array.isArray(members) ? members : [];
  const counts = { total: list.length, error: 0, running: 0, cancelled: 0, success: 0 };
  for (const member of list) {
    const phase = statusMeta(member?.status, member?.error).phase;
    if (phase === "error") counts.error += 1;
    else if (phase === "running") counts.running += 1;
    else if (phase === "cancelled") counts.cancelled += 1;
    else counts.success += 1;
  }
  // 轮级相：失败优先，其次运行中，再次已取消，最后完成（与成员顺序无关）。
  const phase = counts.error > 0
    ? "error"
    : counts.running > 0
      ? "running"
      : counts.cancelled > 0
        ? "cancelled"
        : "success";
  // 标签与图标仍走 statusMeta（状态词表只有那一份），只把 class 换成域级专用类名。
  const meta = statusMeta(phase, "");
  const notes = [];
  if (phase === "error") notes.push(`本轮 ${counts.error} 次失败`);
  else if (phase === "cancelled") notes.push(`本轮 ${counts.cancelled} 次已取消`);
  if (counts.running > 0) notes.push(`${counts.running} 次仍在运行`);
  return {
    phase,
    counts,
    // busy：本轮还有工具在跑（与轮级相无关——失败优先时轮级相仍是 error）。
    busy: counts.running > 0,
    status: {
      phase: meta.phase,
      label: meta.label,
      icon: meta.icon,
      className: phase === "success" ? "" : `tool-domain-has-${phase}`
    },
    // 折叠摘要角标（纯文本）与提示语（写进 summary 的 title）。
    badge: phase === "success" ? "" : `${meta.label} ${counts[phase]}/${counts.total}`,
    note: notes.length ? `（${notes.join("，")}）` : ""
  };
}

// renderToolCall 渲染一条工具调用：summary 是与左栏会话行同族的单行摘要，
// details 展开后才是入参/出参抽屉。摘要与抽屉共用一个 key，展开态由浏览器原生
// <details> 保存，增量重绘时由 conversation-view 的 UI state 原样恢复。
// 摘要行图标按**权限组**判形状（tool-permission-icon.js：工具名 → 快照目录 →
// 组 → 图标）；未分封 / 无目录回退 terminal。分组行取 current（最新一次）成员
// 的名字判组。行首刻意只有图标没有 caret：折叠箭头已去掉（2026-11-11），展开
// 意图由 hover 与抽屉本身呈现，图标是这一行唯一的形状通道。
function renderToolCall(tool, key, above = false, below = false, payloads = new Map(), toolCount = 1, nodeKey = key, domainMembers = null, domainVisibleLimit = TOOL_DOMAIN_WINDOW_SIZE, domainParts = null) {
  const joined = joinedAttrs(above, below);
  const invocation = toolInvocationSummary(tool);
  const invocationLabel = invocation || "入参未记录";
  const inputKey = `${key}-in`;
  const outputKey = `${key}-out`;
  const isDomain = Array.isArray(domainMembers) && domainMembers.length > 1;
  // 工具域容器不承载成员的状态类：轮级状态由**全部成员聚合**得出（唯一判据在
  // aggregateToolDomainStatus），与成员顺序无关。单条工具行仍用自己的状态。
  const domain = isDomain ? aggregateToolDomainStatus(domainMembers) : null;
  const status = domain ? domain.status : statusMeta(tool.status, tool.error);
  const running = status.phase === "running";
  // busy 是"本轮还有工具在跑"，与轮级相无关（失败优先的聚合相可能仍是 error）。
  const busy = domain ? domain.busy : running;
  const domainSummaryText = isDomain ? formatToolDomainSummary(domainMembers) : "";
  const groupLabel = toolCount > 1 ? ` · 最近 1/${toolCount}` : "";
  const wheelLabel = isDomain
    ? `${domainSummaryText} · ${domain.badge || status.label}`
    : `${tool.name} · ${status.label} · ${invocationLabel}${groupLabel}`;
  const metrics = [formatDuration(tool.duration), chatChipSize(tool)].filter(Boolean).join(" · ");
  const presented = isDomain ? null : presentTool(tool);
  const drawer = isDomain
    ? `<!--seelex-tool-domain-list-->${domainParts?.listHTML ?? renderToolDomainList(domainMembers, payloads, domainVisibleLimit, nodeKey)}<!--/seelex-tool-domain-list-->`
    : presented
      ? renderToolPresenter(presented)
      : renderToolIODetail({
        input: tool.input,
        output: tool.output,
        inputKey,
        outputKey,
        record: tool,
        statusClass: status.className,
        payloads
      });
  const summaryHTML = isDomain
    ? `<summary class="tool-call-summary" title="${escapeHtml(domainSummaryText)}${domain.note ? escapeHtml(domain.note) : ""}；展开查看 ${toolCount} 次工具调用详情">
      <span class="tool-symbol">${icon(toolPermissionIcon(tool.name), 12)}</span>
      <span class="tool-name-cluster"><span class="chat-chip-name tool-call-name tool-domain-summary-text" data-tool-label="${escapeHtml(domainSummaryText)}" data-motion-purpose="feedback" data-motion-trigger="state-change" data-motion-phase="${status.phase}">${escapeHtml(domainSummaryText)}</span></span>
      ${domain.badge ? `<span class="tool-domain-status">${escapeHtml(domain.badge)}</span>` : ""}
    </summary>`
    : `<summary class="tool-call-summary" title="${running ? `正在运行 ${escapeHtml(tool.name)}` : `${escapeHtml(tool.name)} ${escapeHtml(status.label)}`}；展开查看入参和出参">
      <span class="tool-symbol">${icon(toolPermissionIcon(tool.name), 13)}</span>
      <span class="tool-name-cluster"><strong class="chat-chip-name tool-call-name" data-tool-label="${escapeHtml(tool.name)}" data-motion-purpose="feedback" data-motion-trigger="state-change" data-motion-phase="${running ? "running" : status.phase}">${escapeHtml(tool.name)}</strong></span>
      <span class="tool-command${invocation ? "" : " is-missing"}" title="${escapeHtml(invocation ? invocation : "这条工具调用没有记录入参")}">${escapeHtml(invocationLabel)}</span>
      <span class="tool-state">${icon(status.icon, 11)} ${status.label}</span>
      <span class="tool-meta">${escapeHtml(metrics)}</span>
    </summary>`;
  // 轮级 class 与成员状态类**不重名**（tool-domain-has-error 等）：父域的 class
  // 因此不会命中成员节点——styles.css 的失败染色是后代选择器
  // （.tool-run.is-error .tool-state 等），父域带 is-error 会把展开区里成功的
  // 子条目一起染红。
  const stateClass = status.className ? ` ${status.className}` : "";
  const domainAttrs = isDomain
    ? ` data-tool-domain-phase="${domain.phase}" data-tool-domain-failures="${domain.counts.error}" data-tool-domain-running="${domain.counts.running}" data-tool-domain-count="${domain.counts.total}"`
    : "";
  return `<details class="tool-run${stateClass} tool-call-row${isDomain ? " tool-domain" : ""}${joined.className}" data-conversation-key="${escapeHtml(nodeKey)}" data-trajectory-key="${escapeHtml(key)}" data-tool-id="${escapeHtml(tool.id || key)}" data-tool-count="${toolCount}"${isDomain ? ' data-tool-domain="true"' : ""}${domainAttrs} data-wheel-kind="tools" data-wheel-label="${escapeHtml(wheelLabel)}" aria-busy="${busy ? "true" : "false"}"${joined.dataAttrs}>
    ${summaryHTML}
    <div class="tool-call-drawer${isDomain ? " tool-domain-drawer" : ""}">
      <header class="tool-call-drawer-head">
        <span>${isDomain ? `本段 ${toolCount} 次工具调用` : "工具调用"}</span>
        <code>${escapeHtml(isDomain ? "先选条目，再展开入参/出参" : (tool.id || key))}</code>
        <button type="button" class="tool-call-trajectory" data-tool-trajectory="${escapeHtml(key)}" title="在轨迹页查看并定位这条工具调用">${icon("source", 12)}<span>在轨迹中查看</span></button>
      </header>
      ${drawer}
    </div>
  </details>`;
}

// renderToolPresenter renders the bounded semantic view returned by
// tool-presenters.js. The presenter supplies data only; escaping and markup stay
// here so a tool-specific formatter cannot inject HTML.
function renderToolPresenter(view) {
  const title = escapeHtml(view.title || "工具结果");
  const summary = String(view.summary || "").trim();
  const stats = (view.stats || []).map(stat =>
    `<div class="tool-presenter-stat"><span>${escapeHtml(stat.label)}</span><strong>${escapeHtml(stat.value)}</strong></div>`
  ).join("");
  const details = (view.details || []).map(detail =>
    `<div class="tool-presenter-detail"><span>${escapeHtml(detail.label)}</span><p>${escapeHtml(detail.value)}</p></div>`
  ).join("");
  const checklist = (view.checklist || []).map(item =>
    `<li class="${item.done ? "is-done" : ""}">${icon(item.done ? "check" : "circle", 12)}<span>${escapeHtml(item.text)}</span></li>`
  ).join("");
  const checklistBlock = checklist ? `<ul class="tool-checklist">${checklist}</ul>` : "";
  const preview = String(view.preview || "").trim()
    ? `<pre class="tool-presenter-preview">${escapeHtml(view.preview)}</pre>`
    : "";
  return `<section class="tool-presenter" data-tool-presenter="true" aria-label="${title}">
    <header class="tool-presenter-head"><span>${title}</span><small>完整入参与出参请在轨迹页查看</small></header>
    ${summary ? `<p class="tool-presenter-summary">${escapeHtml(summary)}</p>` : ""}
    ${stats ? `<div class="tool-presenter-stats">${stats}</div>` : ""}
    ${details}
    ${checklistBlock}
    ${preview}
  </section>`;
}

// renderToolIODetail is the raw IN/OUT renderer for the trajectory inspector and
// the generic fallback for tools without a presenter. Recognized conversation
// tools use renderToolPresenter above, so their raw JSON exists only in the
// trajectory view.
export function renderToolIODetail({
  input,
  output,
  inputKey,
  outputKey,
  record = {},
  statusClass = "",
  payloads = new Map(),
  mode = "inline",
  defaultOpen = false
} = {}) {
  const inputText = toolPrettyValue(input);
  const outputText = toolPrettyValue(output);
  payloads.set(inputKey, inputText);
  payloads.set(outputKey, outputText);
  const think = String(record.reasoning || "").trim();
  if (think) payloads.set(`${outputKey}-think`, think);

  const inputView = toolLimitText(inputText, 1400, 28);
  const outputView = toolLimitText(outputText, 4000, 40);
  const ref = record.resultRef || "";
  const note = record.truncated && ref
    ? `<span class="io-note">预览 ${outputView.total} 字符 · 全文 ${record.totalChars} 字符（默认折叠，点击加载）</span>`
    : outputView.truncated
      ? `<span class="io-note">预览 ${outputView.total} 字符</span>`
      : "";
  const fullButton = ref && record.truncated
    ? `<button class="io-expand" type="button" data-load-ref="${escapeHtml(ref)}" title="加载完整输出（按需拉取，默认折叠）">${icon("expand", 12)} <span>加载完整输出</span></button>`
    : outputView.truncated
      ? `<button class="io-expand" type="button" data-expand="${escapeHtml(outputKey)}" title="展开完整内容">${icon("expand", 12)} <span>+${outputView.hidden} chars</span></button>`
      : "";
  // 抽屉打开即展示有界预览；超长全文由下面的 data-expand / data-load-ref
  // 再拉取，不再多嵌一层“查看输出”折叠，避免点开工具行后仍只看到空壳。
  const outBody = `<pre class="trajectory-json-value">${escapeHtml(outputView.preview || "（无出参）")}</pre>`;
  const drawer = mode === "drawer";
  const drawerOpen = drawer && defaultOpen === true;
  const closeButton = (key, title) => drawer
    ? `<button class="icon-button subtle io-drawer-close" type="button" data-io-drawer-close="${escapeHtml(key)}" title="关闭${escapeHtml(title)}" aria-label="关闭${escapeHtml(title)}">${icon("close", 13)}</button>`
    : "";
  const panelHeader = (label, key, total, title, open = drawerOpen) => drawer
    ? `<header>
        <button class="io-drawer-toggle" type="button" data-io-drawer="${escapeHtml(key)}" aria-expanded="${open}" title="${open ? "收起" : "展开"}${escapeHtml(title)}">
          <span class="io-drawer-chevron" aria-hidden="true"></span>
          <span class="io-label">${escapeHtml(label)}</span>
          <span class="io-meta">${total} chars</span>
        </button>
        <button class="icon-button subtle" type="button" data-copy="${escapeHtml(key)}" title="复制${escapeHtml(title)}" aria-label="复制${escapeHtml(title)}">${icon("copy", 13)}</button>
        ${closeButton(key, title)}
      </header>`
    : `<header><span class="io-label">${escapeHtml(label)}</span><span class="io-meta">${total} chars</span><button class="icon-button subtle" type="button" data-copy="${escapeHtml(key)}" title="复制${escapeHtml(title)}" aria-label="复制${escapeHtml(title)}">${icon("copy", 13)}</button></header>`;
  const panelBody = (body, key, open = drawerOpen) => drawer
    ? `<div class="io-drawer-content" data-io-drawer-content="${escapeHtml(key)}"${open ? "" : " hidden"}>${body}</div>`
    : body;
  const thinkPanel = think
    ? `<section class="io-panel trajectory-think" data-payload="${escapeHtml(`${outputKey}-think`)}">
        ${panelHeader("THINK", `${outputKey}-think`, toolLimitText(think, 4000, 40).total, "思考内容", false)}
        ${panelBody(`<pre>${escapeHtml(toolLimitText(think, 4000, 40).preview)}</pre>`, `${outputKey}-think`, false)}
      </section>`
    : "";

  return `${thinkPanel}<div class="trajectory-io-grid">
    <section class="io-panel${drawerOpen ? " is-drawer-open" : ""}" data-payload="${escapeHtml(inputKey)}" data-json-kind="input" aria-label="入参 JSON">
      ${panelHeader("入参 JSON", inputKey, inputView.total, "入参")}
      ${panelBody(`<pre class="trajectory-json-value">${escapeHtml(inputView.preview || "（无入参）")}</pre>`, inputKey)}
    </section>
    <section class="io-panel ${statusClass === "is-error" ? "io-error" : ""}${drawerOpen ? " is-drawer-open" : ""}" data-payload="${escapeHtml(outputKey)}" data-json-kind="output" aria-label="出参 JSON">
      ${panelHeader("出参 JSON", outputKey, outputView.total, "出参")}
      ${panelBody(`${outBody}${note}${fullButton}`, outputKey)}
    </section>
  </div>`;
}

function toolPrettyValue(value) {
  const text = String(value || "").trim();
  if (!text) return "";
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

function toolLimitText(value, maxChars, maxLines) {
  const text = String(value || "");
  const lines = text.split("\n");
  let preview = lines.slice(0, maxLines).join("\n");
  if (preview.length > maxChars) preview = preview.slice(0, maxChars);
  const truncated = preview.length < text.length;
  return { preview, truncated, hidden: Math.max(text.length - preview.length, 0), total: text.length };
}

// structuredInvocationSummary 翻译已知结构化工具的入参形态：列表和作业操作
// payload 必须折成单句人话，绝不允许 JSON.stringify 整对象进折叠摘要。
// 返回空串表示该入参不属于已识别的已知形态，调用方退回通用摘要路径。
// 判据按工具名 + 关键入参键共同锚定，未知工具不进入任何分支。
function structuredInvocationSummary(name, parsed) {
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return "";
  if (name === "read_batch" && Array.isArray(parsed.paths)) {
    return `读取 ${parsed.paths.length} 个路径`;
  }
  if (name === "bg_job_manage" || name === "subagent_manage" || name === "bg_manage" || name === "jobs_manage") {
    if (parsed.op === undefined && parsed.handle === undefined && !Array.isArray(parsed.handles)) return "";
    const op = String(parsed.op ?? "").trim();
    const handle = String(parsed.handle ?? "").trim();
    const handles = Array.isArray(parsed.handles) ? `${parsed.handles.length} 个句柄` : "";
    const tail = [handle, handles].filter(Boolean).join(" · ");
    return [op, tail].filter(Boolean).join(" · ");
  }
  if (name === "fork_subagents" && Array.isArray(parsed.subagents)) {
    return `派发 ${parsed.subagents.length} 个子代理`;
  }
  return "";
}

export function toolInvocationSummary(tool) {
  const raw = String(tool.input || "").trim();
  if (!raw) return "";
  let summary = "";
  try {
    const parsed = JSON.parse(raw);
    const name = String(tool.name || "").trim().toLowerCase();
    summary = structuredInvocationSummary(name, parsed);
    if (!summary) {
      summary = String(
        parsed?.command || parsed?.cmd || parsed?.path || parsed?.file_path ||
        parsed?.pattern || parsed?.query || parsed?.url || ""
      ).trim();
    }
  } catch {
    // Non-JSON tool arguments remain visible as their original compact text.
  }
  if (!summary) summary = raw;
  summary = summary.replace(/\s+/g, " ").trim();
  return summary.length > 180 ? `${summary.slice(0, 177)}…` : summary;
}

function chatChipSize(tool) {
  const chars = Number(tool.totalChars) || String(tool.output || "").length;
  if (chars <= 0) return "";
  return chars < 1024 ? `${chars} B` : `${(chars / 1024).toFixed(chars < 10240 ? 1 : 0)} KB`;
}

function statusMeta(status, error) {
  if (error || status === "error" || status === "failed") return { phase: "error", label: "失败", icon: "error", className: "is-error" };
  if (status === "cancelled" || status === "canceled" || status === "aborted") {
    return { phase: "cancelled", label: "已取消", icon: "stop", className: "is-cancelled" };
  }
  // interrupted 是 settledToolStatus 给"回合已结束、结果从没到"的终态；
  // unknown 是 Go 历史投影（kernel/session 投影）给"没有结果行"的终态。
  // 两者都不是完成态，绝不落进"已完成"。
  if (status === "interrupted") {
    return { phase: "cancelled", label: "已中断", icon: "stop", className: "is-cancelled" };
  }
  if (status === "unknown") {
    return { phase: "cancelled", label: "状态未知", icon: "stop", className: "is-cancelled" };
  }
  if (isToolRunningStatus(status)) return { phase: "running", label: "正在运行", icon: "source", className: "is-running" };
  return { phase: "success", label: "已完成", icon: "check", className: "is-success" };
}

function isToolRunningStatus(status) {
  return status === "running" || status === "pending";
}

function formatDuration(duration) {
  const milliseconds = Number(duration) / 1e6;
  if (!Number.isFinite(milliseconds) || milliseconds <= 0) return "";
  return milliseconds >= 1000 ? `${(milliseconds / 1000).toFixed(1)}s` : `${Math.round(milliseconds)}ms`;
}

function shortKind(kind = "source") {
  return ({ documentation: "DOC", configuration: "CFG", capability: "CAP", read: "READ" })[kind] || String(kind).slice(0, 3).toUpperCase();
}
