import { createConversationWheel } from "./conversation-wheel.js";
import { QUEUE_PENDING_BADGE } from "./queue-lifecycle.js";
import { createEmbedFrameBuffer } from "./embed-buffering.js";
import { hydrateMessageImages } from "./message-images.js";
import { hydrateMermaid } from "./mermaid-diagram.js";
import { markEntering, prefersReducedMotion } from "./motion.js";
import { animateSpring } from "./spring-motion.js";
import { normalizeText } from "./protocol.js";
import { isToolTurnMessage } from "./client-state.js";
import {
  TOOL_DOMAIN_EXPAND_STEP,
  TOOL_DOMAIN_WINDOW_SIZE,
  renderToolDomainParts
} from "./components.js";

// PROBE_BUDGET_MS 是"流式期间多久量一次几何"的预算（不是渲染节拍）。
//
// 渲染探针（每行 getBoundingClientRect/getComputedStyle + 最大行/最大间隙判定）
// 是**诊断面**，不是呈现的一部分：它每帧跑一次，就把"这一帧要不要重排"变成
// "每帧都要同步整页布局"——1050 行会话实测每帧 4204 次强制布局、1051 次样式
// 计算，帧耗时 p50 62ms（见 gui/frontend/bench）。结构变了（新行/换行/换会话/
// 收尾）必须立刻量；纯正文增长期间按这个预算节流，读数照样可查（每秒 4 次足够
// 看清布局是否劣化），而不再是把整页布局挂在每个 delta 上。
const PROBE_BUDGET_MS = 250;

// BOTTOM_THRESHOLD 是"贴底"的容差：小于它就算用户仍停在最新内容上。
const BOTTOM_THRESHOLD = 72;
// AUTO_HISTORY_STEP_DIVISOR 决定「滚到顶自动翻更早」一次读回多少行：窗口的
// 1/4。**必须小于整窗**——可见窗口是固定条数的连续区间，装新页时会丢掉尾部
// 同样多的行；只有留出重叠，旧窗口的行（以及 captureScrollAnchor 记下的锚点
// 行）才还在 DOM 里，视口位置才能被精确还原。走整窗（limit=0）时新旧窗口零
// 重叠，锚点行整批消失，只剩「按 scrollHeight 增量」的补偿可用，而整窗后退时
// 新旧高度几乎相等、增量≈0 —— 用户被留在新窗口**顶部**，也就是整整一页之前
// 的内容（"往上滚一点就跳到很早的会话记录"）。
const AUTO_HISTORY_STEP_DIVISOR = 4;

// incrementalHistoryLimit 给出自动翻页的步长（行数）。
//
// windowSize 取宿主快照的 conversation_window（后端 limits.history_window），
// 拿不到时退回可见窗口条数：两者在生产里是同一个数。返回 0 表示"让后端按整窗
// 处理"，只用于极短窗口（没有重叠可言，翻一次就到最早一页）。
export function incrementalHistoryLimit({ windowSize = 0, visible = 0, remaining = 0 } = {}) {
  const size = Number(windowSize) > 0 ? Number(windowSize) : Number(visible);
  if (!Number.isFinite(size) || size <= 1) return 0;
  const step = Math.max(1, Math.round(size / AUTO_HISTORY_STEP_DIVISOR));
  const rem = Number(remaining);
  if (Number.isFinite(rem) && rem > 0 && rem < step) return Math.trunc(rem);
  return step;
}

// computeConversationWindow 计算对话渲染视图的精确消息窗口（start/end/total/
// loaded/remaining/trailing/hasMore/atTail），与 client-state 同口径：
// 去重统计持久对话消息行（排除 system、tool/tool_result/纯 tool_call 与临时行），
// 消除 off-by-one 与陈旧 hasMoreHistory。
export function computeConversationWindow(options = {}, model = {}) {
  const items = Array.isArray(model?.items) ? model.items : [];
  const seenKeys = new Set();
  let modelDurableCount = 0;
  let hasNonLoadingModelItems = false;
  for (const item of items) {
    if (item?.meta?.kind !== "loading") hasNonLoadingModelItems = true;
    const key = String(item?.key || "");
    if (key.startsWith("turn:") || key.startsWith("client:")) continue;
    if (item?.message) {
      if (item.message.role === "system" || isToolTurnMessage(item.message)) continue;
    } else if (item?.meta?.kind === "message") {
      const role = String(item.meta.role || "").trim().toLowerCase();
      if (role === "system" || role === "tool" || role === "tool_result") continue;
    } else {
      continue;
    }
    if (key !== "") {
      if (seenKeys.has(key)) continue;
      seenKeys.add(key);
    }
    modelDurableCount += 1;
  }
  const hasExplicitLoaded = options.loadedCount !== undefined;
  const loaded = hasExplicitLoaded
    ? Math.max(0, Math.trunc(Number(options.loadedCount || 0) || 0))
    : (hasNonLoadingModelItems ? modelDurableCount : Math.max(0, Math.trunc(Number(options.conversationCount || 0) || 0)));
  const rawTotal = Math.max(0, Math.trunc(Number(options.totalMessages || 0) || 0));
  const rawOffset = Math.max(0, Math.trunc(Number(options.historyOffset || 0) || 0));
  const total = rawTotal > 0 ? Math.max(rawTotal, rawOffset + loaded) : loaded;
  const start = rawTotal > 0 ? Math.min(rawOffset, Math.max(0, total - loaded)) : rawOffset;
  const end = Math.min(total, start + loaded);
  const remaining = start;
  const trailing = Math.max(0, total - end);
  const windowSize = Math.max(0, Math.trunc(Number(options.windowSize || 0) || 0));
  const hasMore = rawTotal > 0 ? start > 0 : Boolean(options.hasMoreHistory);
  return {
    start,
    end,
    total,
    loaded,
    loadedCount: loaded,
    remaining,
    trailing,
    windowSize,
    hasMore,
    atTail: trailing === 0
  };
}

// shouldAutoLoadOlder 判定"顶部 sentinel 的自动触发"是否真的应当翻更早一页。
//
// 抽成纯函数是为了让这条纪律可测（view 本身要真 DOM + 轮轴）：它是"看不到最新消息"
// 那类问题的唯一判据——**用户停在尾部时一律不自动翻页**。
export function shouldAutoLoadOlder(state) {
  if (!state?.hasLoader) return false;
  if (state.followsTail) return false;
  if (!state.canLoadMore || state.loadingOlder) return false;
  return Boolean(state.sentinelArmed);
}

// conversationRenderProbe 区分“后端没给内容”和“前端拿到却没显示”。它只生成
// 诊断读数，不参与布局或状态：F12 里看 window.__SEELEX_CONVERSATION_PROBE__，
// 或直接看 #conversation[data-conversation-probe]。
export function conversationRenderProbe({
  targetSessionID = "",
  viewSessionID = "",
  snapshotCount = 0,
  renderedCount = 0,
  visibleCount = 0,
  maxRowHeight = 0,
  containerHeight = 0,
  maxRowKind = "",
  maxGap = 0,
  gapAfterKind = "",
  hiddenRowCount = 0,
  loading = false
} = {}) {
  const targetMatched = !targetSessionID || targetSessionID === viewSessionID;
  let verdict = "ok";
  if (loading) verdict = "loading";
  else if (!targetMatched) verdict = "target-not-loaded";
  else if (snapshotCount <= 0) verdict = "snapshot-empty";
  else if (renderedCount <= 0) verdict = "frontend-dropped";
  else if (visibleCount <= 0) verdict = "layout-hidden";
  else if (hiddenRowCount > 0) verdict = "rows-transparent";
  else if (maxGap > Math.max(containerHeight * 0.4, 300)) verdict = "layout-gap";
  else if (maxRowHeight > Math.max(containerHeight * 1.6, 1000)) verdict = "tall-row";
  return {
    at: Date.now(),
    verdict,
    targetSessionID,
    viewSessionID,
    targetMatched,
    snapshotCount,
    renderedCount,
    visibleCount,
    maxRowHeight: Math.max(Number(maxRowHeight) || 0, 0),
    containerHeight: Math.max(Number(containerHeight) || 0, 0),
    maxRowKind: String(maxRowKind || ""),
    maxGap: Math.max(Number(maxGap) || 0, 0),
    gapAfterKind: String(gapAfterKind || ""),
    hiddenRowCount: Math.max(Math.trunc(Number(hiddenRowCount)) || 0, 0)
  };
}

// countGenuineArrivals 从"本帧新 key 行"里扣除**身份换装**行：内容与上一帧
// 已有行完全一致（role+规范化正文同指纹）、只是换了 key 的行（M2 收编瞬间
// turn:*:user → message-N）是同一事实换了身份，不是新内容到达。
// 为什么不比 html：行 html 内嵌 key/元数据，换 key 必然 html 不同——按内容
// 指纹判，normalizeText 与 client-state 同源（判据单一实现）。
export function countGenuineArrivals(newItems, previousMessageSignatures) {
  const items = Array.isArray(newItems) ? newItems : [];
  const signatures = previousMessageSignatures instanceof Set
    ? previousMessageSignatures
    : new Set();
  let messageArrivals = 0;
  let swapped = 0;
  for (const item of items) {
    // 只数**消息行**：运行时活动带 / 草稿行 / 压缩分界不是"新内容到达"。
    // 旧口径用 items.length 连活动带一起数——回合开始活动带出现就凑够 1-2 条，
    // 触发入场淡入（用户报告的"开始闪一下"）。
    if (!item?.message) continue;
    messageArrivals += 1;
    const signature = `${item.message.role}\u0000${normalizeText(item.message?.content)}`;
    if (signatures.has(signature)) swapped += 1;
  }
  return messageArrivals - swapped;
}

// isProvisionalRowKey 是"这一行是不是回合内临时身份"的唯一判据（供身份领养用）。
//
// 渲染键的形状由 components.js 给定：`message:${message.id}`。临时行的 row.id
// 来自 client-state：`turn:<turnID>:user|assistant`（live turn 的流式/占位行）或
// `client:<clientMsgID>`（乐观提交行）。因此真实临时行键是
// `message:turn:...` / `message:client:...`，而持久行是 `message:<message id>`。
//
// 旧判据只认裸 `turn:` 前缀（对合成键成立、对真实键永不命中）：实测
// turn key = `message:turn:t1:user` → 领养候选为空，于是每次发送都把用户行
// 整行重建（2026-12-10 W3 复现）。这里去掉可选前缀再判，真实键与旧合成键都成立。
function isProvisionalRowKey(key) {
  const value = String(key || "");
  const id = value.startsWith("message:") ? value.slice("message:".length) : value;
  return id.startsWith("turn:") || id.startsWith("client:");
}

// identitySwapCandidate 找出"同一事实换身份"时**应当领养的旧行 key**：
// 收编瞬间 liveTurn 的临时行（message:turn:<turnID>:user / :assistant）或乐观
// 提交行（message:client:<clientMsgID>）被权威持久行（message:<id>）替换——
// key 换了、内容没变。旧实现走 replaceWith 整行重建，即使不播动画也会重绘一次
// （用户报告的"结束闪一下"）。
//
// 判据（唯一实现）：
//   - 新行必须是持久 message 行，旧行必须是临时行（isProvisionalRowKey）；
//   - 角色相同，正文指纹相同（assistant 允许旧流式正文是新正文的前缀：最终
//     持久正文可能补上最后一个未作为 delta 下发的分片）；
//   - 候选必须**唯一**；同文多行（重复 prompt）不领养，宁可重建也不认错行。
export function identitySwapCandidate(item, removedKeys, previousItems) {
  if (!item?.message || !String(item?.key || "").startsWith("message:")) return "";
  const nextText = normalizeText(item.message.content);
  if (nextText === "") return "";
  const role = item.message.role;
  let found = "";
  for (const key of removedKeys || []) {
    if (!isProvisionalRowKey(key)) continue;
    const previous = previousItems?.get?.(key);
    if (!previous || previous.role !== role) continue;
    const previousText = normalizeText(previous.text);
    if (previousText === "") continue;
    const same = previousText === nextText ||
      (role === "assistant" && nextText.startsWith(previousText));
    if (!same) continue;
    if (found !== "") return ""; // 多个候选 → 不领养
    found = key;
  }
  return found;
}

// conversationRenderSignature 是"对话区是否真的变了"的幂等签名（append-only
// 渲染路径，2026-11-14 用户裁决）：快照内容一致时跳过整份对话区渲染——
// snapshot.changed / 兜底刷新拉回的快照若与当前帧一致，重渲一遍纯属浪费
// （"插入一次就刷新一次组件"的实感来源）。签名覆盖对话区可见面：每行的
// id/role/正文长度 + 行序 + chat 运行态 + 队列深度 + 交互卡身份。行序参与
// 签名（append-only 语义下错位也是变化）。
export function conversationRenderSignature(snapshot) {
  const rows = Array.isArray(snapshot?.conversation) ? snapshot.conversation : [];
  const parts = [];
  for (const message of rows) {
    parts.push(`${message?.id || ""}|${message?.role || ""}|${String(message?.content || "").length}`);
  }
  const chat = snapshot?.chat || {};
  parts.push(`running=${Boolean(chat.running)}`);
  parts.push(`queued=${Number(chat.queued_count || 0)}`);
  parts.push(`interaction=${snapshot?.interaction?.id || ""}`);
  return `${snapshot?.session?.id || ""}#${parts.join("|")}`;
}

// shouldAnimateEnter 是入场动画的唯一判据：真到达 1-2 行才播（新内容出现的
// 既有体验）；0 条真到达（纯换装帧）与批量到达（翻页/换会话整帧）不播。
export function shouldAnimateEnter({ repaintBoundary, existingKeyCount, arrivalCount }) {
  return !repaintBoundary &&
    Number(existingKeyCount || 0) > 0 &&
    Number(arrivalCount || 0) > 0 &&
    Number(arrivalCount || 0) <= 2;
}

// messageSignature 给一条消息算"内容指纹"（role + 规范化正文）。
//
// 它原来每帧对**全部**消息现算一遍：`normalizeText` 要遍历整段正文，所以长会话
// 里每帧的代价是 O(全部可见字符)——百万字符级历史实测把帧耗时从 62ms 推到 112ms
// （见 gui/frontend/bench 的 stream-1050-longctx）。
//
// 这里按**对象身份 + 正文身份**记忆：reducer 只在消息真的变化时换新对象，未变的
// 行对象身份不变，指纹直接复用；即使有人原地改了 content，`cached.content === content`
// 这一格也会把它判成未命中并重算（不靠"对象没变就是内容没变"的假设）。
const messageSignatureCache = new WeakMap();

export function messageSignature(message) {
  if (!message || typeof message !== "object") return "";
  const content = message.content;
  const role = message.role;
  const cached = messageSignatureCache.get(message);
  if (cached && cached.content === content && cached.role === role) return cached.signature;
  const signature = `${role}\u0000${normalizeText(content)}`;
  messageSignatureCache.set(message, { content, role, signature });
  return signature;
}

// nowMs 取单调时钟（诊断/节流只关心"过了多久"，不该被系统时间调整影响）。
function nowMs() {
  const perf = globalThis.performance;
  if (perf && typeof perf.now === "function") return perf.now();
  return Date.now();
}

// measureRows 一次遍历量完整窗的行几何（对话区与轮轴共用这一份）。
//
// 之前是两处各扫一遍：conversation-view 为了探针扫一次（每行 rect + style），
// 轮轴 refresh 自己再扫两遍（rowsFromDOM 在 refresh 与 domFallbackInputs 里各调用
// 一次）。1050 行会话实测每帧 4204 次 getBoundingClientRect —— 就是 1+2+1 次整窗
// 扫描叠出来的。测量一次、两侧复用，几何事实仍然只来自 DOM。
function measureRows(container) {
  const containerTop = Number(container.getBoundingClientRect?.().top) || 0;
  const scrollTop = Number(container.scrollTop) || 0;
  const rows = [];
  for (const node of container.children || []) {
    if (!node?.dataset || !node.dataset.conversationKey) continue;
    const rect = node.getBoundingClientRect?.();
    rows.push({
      node,
      key: String(node.dataset.conversationKey || ""),
      kind: String(node.dataset.wheelKind || node.className || "row"),
      label: String(node.dataset.wheelLabel || ""),
      top: Number(rect?.top) || 0,
      bottom: Number(rect?.bottom) || 0,
      height: Number(rect?.height) || 0,
      offsetTop: (Number(rect?.top) || 0) - containerTop + scrollTop,
      // "这一行画出来了吗"优先用 checkVisibility（一次调用判 opacity/visibility，
      // 不用为每行解一份 CSSStyleDeclaration）；不支持时退回 getComputedStyle。
      // 千行窗口里这一项原本是每帧 1051 次样式解析（探针帧 p95 30ms+ 的主因）。
      painted: rowPainted(node)
    });
  }
  return rows;
}

// rowPainted 判定一行是否真的可见（唯一判据，measureRows 与诊断面共用）。
function rowPainted(node) {
  if (typeof node.checkVisibility === "function") {
    return node.checkVisibility({ opacityProperty: true, visibilityProperty: true });
  }
  const style = globalThis.getComputedStyle?.(node);
  return !style || (Number(style.opacity || 1) > 0.01 && style.visibility !== "hidden");
}

// wheelRowsFrom 把同一份测量结果折算成轮轴要的行形状（它只读 key/kind/label/
// offsetTop/height），不再回头扫 DOM。
function wheelRowsFrom(rowMetrics) {
  return rowMetrics.map(row => ({
    key: row.key,
    kind: row.kind,
    label: row.label,
    offsetTop: row.offsetTop,
    height: row.height
  }));
}

// buildProbe 把测量结果折成诊断读数（纯计算，不再碰 DOM）。
function buildProbe({ rowMetrics, container, options, sessionID, animateEnter, loading }) {
  const tallestRow = rowMetrics.reduce((max, row) => row.height > max.height ? row : max, { height: 0, kind: "", key: "" });
  let largestGap = { gap: 0, afterKind: "", afterKey: "" };
  for (let index = 1; index < rowMetrics.length; index += 1) {
    const previous = rowMetrics[index - 1];
    const gap = rowMetrics[index].top - previous.bottom;
    if (gap > largestGap.gap) {
      largestGap = { gap, afterKind: previous.kind, afterKey: previous.key };
    }
  }
  const probe = conversationRenderProbe({
    targetSessionID: String(container?.dataset?.targetSessionId || ""),
    viewSessionID: sessionID,
    snapshotCount: Number(options.conversationCount || 0),
    renderedCount: rowMetrics.length,
    visibleCount: rowMetrics.filter(row => row.height > 0 && row.painted).length,
    maxRowHeight: tallestRow.height,
    containerHeight: Number(container?.clientHeight) || 0,
    maxRowKind: tallestRow.kind,
    maxGap: largestGap.gap,
    gapAfterKind: largestGap.afterKind,
    hiddenRowCount: rowMetrics.filter(row => row.height > 0 && !row.painted).length,
    loading: Boolean(loading)
  });
  probe.maxRowKey = tallestRow.key;
  probe.gapAfterKey = largestGap.afterKey;
  probe.animateEnter = animateEnter;
  return probe;
}

export function createConversationView(container, options = {}) {
  const htmlByKey = new Map();
  const domainLimits = new Map();
  // domainMemberCache 记"每个成员行当前展示的 HTML"：内容没变就完全不碰
  // 成员节点（正在跑的流光动画不被打断）。换会话时清空。
  const domainMemberCache = new Map();
  let lastModelItems = new Map();
  // renderedKeys 是**上一帧实际放进容器的行 key**（对账表的镜像）。它替掉了
  // "每帧 querySelectorAll 扫一遍 DOM 再建 Set"——那一步是 O(全部节点) 的 DOM
  // 查询，在千行会话里既是分配热点，也让后续几何测量每次都从脏布局树起步。
  let renderedKeys = new Set();
  // 探针节流状态：lastProbe 保留最后一次读数（跳帧时返回它，调用方不必判空）。
  let lastProbe = null;
  let lastProbeAt = Number.NEGATIVE_INFINITY;
  let hasRenderedOnce = false;
  let payloads = new Map();
  let followsTail = true;
  let canLoadMore = false;
  let loadingOlder = false;
  let sentinelArmed = true;
  let currentRevision = 0;
  let currentWindow = computeConversationWindow();
  let activeSessionID = "";
  let activeHadContent = false;
  let previousStreaming = false;
  let editor = null;
  // 上一帧的消息内容指纹（role+规范化正文）：识别「身份换装」——同文行换了
  // key（M2 收编：turn:*:user → message-N）。换装是同一事实换了身份，不是
  // 新内容到达，入场动画会把同文行整行闪一遍（2026-11-14 用户报告的对话区
  // 刷新闪屏）。会话切换时随 htmlByKey 一并清空。
  let previousMessageSignatures = new Set();
  // 上一帧每行 key → {role, text}：身份换装领养（identitySwapCandidate）要按
  // key 找到"被替换掉的临时行"正文。会话切换时随 htmlByKey 一并清空。
  let previousItemsByIdentity = new Map();
  // 行级重建计数（诊断面，读法见 dataset.renderStats）。
  const renderStats = { last: { patched: 0, replaced: 0, appended: 0 }, total: { patched: 0, replaced: 0, appended: 0, renders: 0 } };
  const sentinel = document.createElement("div");
  sentinel.className = "conversation-sentinel";
  sentinel.dataset.conversationSentinel = "top";
  sentinel.setAttribute("aria-hidden", "true");
  container.prepend(sentinel);
  // 右侧「会话内全量用户输入索引」：索引本身由宿主（app.js）经
  // invoke("SessionInputIndex", sessionID) 拉回后写入（inputIndex(...)）；
  // 点击到尚未加载的早期输入时，轮轴经 locateInput 让宿主先回读那一页。
  const wheel = createConversationWheel(container, { locateInput: options.locateInput });

  // 沙箱渲染块的帧缓冲（embed-buffering.js）。这里只做接线：换行前 adopt、换行后
  // attach、行被移出时 release。**缓冲算法一概不写进 reconcile** —— 闪屏的根因是
  // "行 html 一变就整行重建、iframe 跟着重建"，判据（领养/挂载/延迟/卸载）在
  // embed-buffering.js 里是纯函数，可离线单测。
  const embedBuffer = options.embedBuffer || createEmbedFrameBuffer({
    mountRoot: options.embedMountRoot || null
  });

  // loadOlder 翻更早的一页。
  //
  // **只在用户真的离开尾部时**才自动翻：可见窗口是"从 history_offset 起的连续一段"
  // （后端 history_window），翻更早页会把窗口整体后退，最新的那一段随之离开 DOM。
  // 用户停在尾部时他看的就是最新内容，此时任何自动触发（IntersectionObserver 在容器
  // display:none 后重新显示、布局变化把 sentinel 带进 rootMargin、侧栏压缩改变可用
  // 高度）都会把最新消息静默移出窗口——这正是"看不到最新消息"最容易复现的一条。
  // 显式的「加载更早」按钮走宿主命令（invoke LoadMoreHistory），不受这里限制。
  //
  // 自动翻页一律按**增量步长**请求（incremental），不是整窗：整窗零重叠会让用户
  // 正在读的那一页整批消失，滚动位置只能靠高度增量猜（见 AUTO_HISTORY_STEP_DIVISOR）。
  async function loadOlder() {
    if (!shouldAutoLoadOlder({
      canLoadMore,
      followsTail,
      loadingOlder,
      sentinelArmed,
      hasLoader: typeof options.loadMore === "function"
    })) return;
    sentinelArmed = false;
    loadingOlder = true;
    try { await options.loadMore({ incremental: true }); }
    finally { loadingOlder = false; }
  }

  if (typeof IntersectionObserver === "function") {
    const observer = new IntersectionObserver(entries => {
      const visible = entries.some(entry => entry.isIntersecting);
      if (!visible) sentinelArmed = true;
      else void loadOlder();
    }, { root: container, rootMargin: "160px 0px 0px" });
    observer.observe(sentinel);
  }
  container.addEventListener("scroll", () => {
    followsTail = isNearBottom(container);
    wheel.updateViewport();
    if (container.scrollTop > 240) sentinelArmed = true;
    else if (typeof IntersectionObserver !== "function") void loadOlder();
  }, { passive: true });
  container.addEventListener("click", event => {
    const moreButton = event.target.closest?.("[data-tool-domain-more]");
    if (moreButton) {
      event.preventDefault();
      const domainKey = String(moreButton.dataset.toolDomainMore || "");
      if (domainKey) expandToolDomain(domainKey, "more");
      return;
    }
    const allButton = event.target.closest?.("[data-tool-domain-all]");
    if (allButton) {
      event.preventDefault();
      const domainKey = String(allButton.dataset.toolDomainAll || "");
      if (domainKey) expandToolDomain(domainKey, "all");
      return;
    }
    const editButton = event.target.closest?.("[data-edit-message]");
    if (editButton) {
      event.preventDefault();
      if (editButton.disabled || editButton.dataset.editDisabled === "true") {
        options.notify?.(editButton.title || "这条消息不能编辑");
        return;
      }
      openMessageEditor(editButton);
      return;
    }
    return handleAction(event, () => payloads, options);
  });

  function openMessageEditor(button) {
    const key = String(button.dataset.editMessage || "");
    const article = button.closest?.(".message");
    if (!key || !article) return;
    captureEditorText();
    closeMessageEditor();
    const original = payloads.get(`message-copy:${key}`) || "";
    editor = {
      key,
      original,
      text: original,
      eventSeq: Number(button.dataset.eventSeq || 0),
      expectedRevision: currentRevision,
      operationID: newEditOperationID(),
      loading: false,
      status: ""
    };
    mountMessageEditor(article);
  }

  function closeMessageEditor() {
    container.querySelectorAll(".message-edit-panel").forEach(panel => panel.remove());
    editor = null;
  }

  function captureEditorText() {
    if (!editor) return;
    const panel = container.querySelector(".message-edit-panel");
    const textarea = panel?.querySelector("textarea");
    if (textarea) editor.text = textarea.value;
  }

  function mountMessageEditor(article) {
    if (!editor || !article) return;
    article.querySelectorAll(".message-edit-panel").forEach(panel => panel.remove());
    const panel = document.createElement("section");
    panel.className = "message-edit-panel";
    panel.dataset.editKey = editor.key;
    panel.innerHTML = `<div class="message-edit-head"><strong>编辑并分叉</strong><span>原会话保持不变，新输入会提交到子会话</span></div>
      <textarea aria-label="编辑用户消息原文"></textarea>
      <div class="message-edit-actions">
        <span class="message-edit-status" role="status"></span>
        <button type="button" class="message-action" data-edit-cancel>取消</button>
        <button type="button" class="message-action" data-edit-copy>重新复制原文</button>
        <button type="button" class="message-edit-submit" data-edit-submit>${editor.loading ? "正在创建分支…" : "编辑并分叉发送"}</button>
      </div>`;
    const textarea = panel.querySelector("textarea");
    textarea.value = editor.text;
    const status = panel.querySelector(".message-edit-status");
    if (status) status.textContent = editor.status;
    panel.querySelector("[data-edit-cancel]")?.addEventListener("click", closeMessageEditor);
    panel.querySelector("[data-edit-copy]")?.addEventListener("click", async () => {
      try {
        await options.copyText(editor.original);
        options.notify?.("已复制原文");
      } catch (error) {
        options.notify?.(error);
      }
    });
    panel.querySelector("[data-edit-submit]")?.addEventListener("click", () => {
      void submitMessageEditor(panel, textarea);
    });
    const submit = panel.querySelector("[data-edit-submit]");
    if (submit) submit.disabled = Boolean(editor.loading);
    article.appendChild(panel);
    textarea.focus();
    textarea.setSelectionRange(textarea.value.length, textarea.value.length);
  }

  async function submitMessageEditor(panel, textarea) {
    if (!editor || editor.loading) return;
    const currentEditor = editor;
    const text = String(textarea.value || "").trim();
    const status = panel.querySelector(".message-edit-status");
    const submit = panel.querySelector("[data-edit-submit]");
    if (!text) {
      if (status) status.textContent = "编辑后的输入不能为空";
      textarea.focus();
      return;
    }
    if (typeof options.editFork !== "function") {
      if (status) status.textContent = "当前宿主未装配编辑分叉能力";
      return;
    }
    currentEditor.text = textarea.value;
    currentEditor.loading = true;
    currentEditor.status = "";
    if (submit) {
      submit.disabled = true;
      submit.textContent = "正在创建分支…";
    }
    if (status) status.textContent = "";
    try {
      const result = await options.editFork({
        target_event_seq: currentEditor.eventSeq,
        new_text: text,
        expected_revision: currentEditor.expectedRevision,
        operation_id: currentEditor.operationID
      });
      options.notify?.(`已创建分支 ${shortSessionID(result?.child_session_id || result?.ChildSessionID || "")}`);
      closeMessageEditor();
    } catch (error) {
      currentEditor.loading = false;
      currentEditor.status = `提交失败：${error?.message || String(error)}；编辑内容已保留`;
      if (submit) {
        submit.disabled = false;
        submit.textContent = "编辑并分叉发送";
      }
      const article = container.querySelector(`[data-conversation-key="${CSS.escape(currentEditor.key)}"]`);
      if (article) mountMessageEditor(article);
      else if (status) status.textContent = currentEditor.status;
    }
  }

  function replaceToolDomainListHTML(html, listHTML) {
    const startMarker = "<!--seelex-tool-domain-list-->";
    const endMarker = "<!--/seelex-tool-domain-list-->";
    const start = String(html || "").indexOf(startMarker);
    const end = String(html || "").indexOf(endMarker, start + startMarker.length);
    if (start >= 0 && end >= 0) {
      return `${html.slice(0, start + startMarker.length)}${listHTML}${html.slice(end)}`;
    }
    return html;
  }

  function applyDomainLimits(items, itemPayloads) {
    const list = Array.isArray(items) ? items : [];
    return list.map(item => {
      if (!item?.domainMembers || item.domainMembers.length <= 1) return item;
      const limit = domainLimits.get(item.key);
      if (limit === undefined) return item;
      // 抽屉只渲染一次：窗口条 + 成员行一起交给视图层（成员行按 key 对账）。
      const parts = renderToolDomainParts(item.domainMembers, itemPayloads, limit, item.key);
      const nextHTML = replaceToolDomainListHTML(item.html, parts.listHTML);
      if (nextHTML === item.html) return item;
      return { ...item, html: nextHTML, domainRows: parts.rows };
    });
  }

  function expandToolDomain(domainKey, mode) {
    const item = lastModelItems.get(domainKey);
    const members = item?.domainMembers;
    if (!Array.isArray(members) || members.length <= 1) return false;
    const currentLimit = domainLimits.get(domainKey) ?? TOOL_DOMAIN_WINDOW_SIZE;
    const nextLimit = mode === "all"
      ? Infinity
      : Math.min(members.length, currentLimit + TOOL_DOMAIN_EXPAND_STEP);
    domainLimits.set(domainKey, nextLimit);
    const parts = renderToolDomainParts(members, payloads, nextLimit, domainKey);
    const nextItemHTML = replaceToolDomainListHTML(item.html, parts.listHTML);
    const nextItem = { ...item, html: nextItemHTML, domainRows: parts.rows };
    lastModelItems.set(domainKey, nextItem);
    htmlByKey.set(domainKey, nextItemHTML);
    const escapedKey = typeof globalThis.CSS?.escape === "function" ? globalThis.CSS.escape(domainKey) : domainKey;
    const row = container.querySelector?.(`[data-conversation-key="${escapedKey}"]`);
    if (row) {
      const replacement = elementFromHTML(nextItemHTML);
      // 展开同样走 append only：更早的成员按 key 插到前面，既有成员不重建。
      if (!patchToolDomainRow(row, replacement, nextItem, payloads, domainMemberCache)) {
        const uiState = captureUIState(row);
        row.replaceWith(replacement);
        restoreUIState(replacement, uiState, payloads);
        seedToolDomainMemberCache(nextItem, domainMemberCache);
      }
    }
    return true;
  }

  return {
    render(model, options = {}) {
      captureEditorText();
      const mode = options.scrollMode || "auto";
      const before = scrollState(container, followsTail);
      // 锚点只在真的要用它的一侧量（preserve / anchor）。贴在尾部时 restoreScroll
      // 走的是 scrollHeight，抓锚点纯属浪费——而它要按行 getBoundingClientRect
      // 一路扫到"视口顶部第一条可见行"，用户停在尾部时那一扫就是整个窗口：1050 行
      // 会话里单这一项就是每帧上千次强制布局。
      const anchor = mode === "preserve" || mode === "anchor" ? captureScrollAnchor(container) : null;
      payloads = model.payloads;
      currentRevision = Number(options.revision || 0);
      currentWindow = computeConversationWindow(options, model);
      canLoadMore = currentWindow.hasMore;
      const sessionID = String(container.dataset?.sessionId || "");
      const hasContent = model.items.length > 0;
      const repaintBoundary = shouldRepaintConversationBoundary({
        previousSessionID: activeSessionID,
        nextSessionID: sessionID,
        hadContent: activeHadContent,
        hasContent
      });
      const sessionChanged = activeSessionID !== "" && sessionID !== "" && sessionID !== activeSessionID;
      if (sessionChanged) {
        // message IDs are only unique inside one session. Reusing keyed rows across
        // sessions can preserve the previous conversation's DOM, payloads and
        // expanded states under colliding IDs. A session boundary is therefore a
        // full row rebuild, never a keyed patch.
        htmlByKey.clear();
        domainLimits.clear();
        domainMemberCache.clear();
        lastModelItems.clear();
        previousMessageSignatures = new Set();
        previousItemsByIdentity = new Map();
        renderedKeys = new Set();
        for (const node of container.querySelectorAll?.("[data-conversation-key]") || []) {
          embedBuffer.release(node);
          node.remove();
        }
      }
      const resolvedItems = applyDomainLimits(model.items, payloads);
      lastModelItems = new Map(resolvedItems.map(item => [item.key, item]));
      const streaming = Boolean(options.streaming);
      const streamPhase = String(options.streamPhase || (options.streaming ? "receiving" : "idle"));
      // 上一帧实际在行里的 key 集合由**我们自己的对账表**给出，不再每帧扫一遍
      // DOM（querySelectorAll 在大窗口上是 O(全部节点)，且会顺手把布局树走一遍）。
      const previousKeys = renderedKeys;
      const newItems = resolvedItems.filter(item => !previousKeys.has(item.key));
      const existingKeyCount = previousKeys.size;
      const arrivalCount = countGenuineArrivals(newItems, previousMessageSignatures);
      const animateEnter = shouldAnimateEnter({
        repaintBoundary, existingKeyCount, arrivalCount
      });
      // 流式标记：会话还在跑的时候一帧都不许新建（见 embed-buffering.js 的
      // shouldDeferMount）。chat-view.js 传的是 chat.running。
      embedBuffer.setStreaming(Boolean(options.streaming));
      const ariaBusy = options.streaming ? "true" : "false";
      // 只在值真的变了时写属性：aria-busy / data-stream-phase 上挂着样式与
      // aria 变化观察者，每个 delta 都重写一遍等于每帧都让它们白白跑一次。
      if (container.getAttribute?.("aria-busy") !== ariaBusy) container.setAttribute?.("aria-busy", ariaBusy);
      if (container.dataset.streamPhase !== streamPhase) container.dataset.streamPhase = streamPhase;
      const reconcileStats = reconcile(container, resolvedItems, htmlByKey, payloads, {
        streaming,
        streamPhase,
        embedBuffer,
        animateEnter,
        previousItems: previousItemsByIdentity,
        domainMembers: domainMemberCache
      }) || { patched: 0, replaced: 0, appended: 0 };
      renderedKeys = new Set(resolvedItems.map(item => item.key));
      // 行级重建计数暴露给诊断面（AX/控制台可读）：本帧与累计两套读数，
      // "收尾还有一次刷新"从此有硬读数可查（patched 是增量，replaced 是整行重建）。
      renderStats.last = reconcileStats;
      renderStats.total.patched += reconcileStats.patched;
      renderStats.total.replaced += reconcileStats.replaced;
      renderStats.total.renders += 1;
      // 结构真的变了才量几何（新行入场 / 整行重建 / 换会话 / 收尾边界）；
      // 其余帧按 PROBE_BUDGET_MS 节流。诊断读数因此仍然新鲜，但不再是每帧固定成本。
      const structureChanged = repaintBoundary || reconcileStats.appended > 0 || reconcileStats.replaced > 0;
      const settleBoundary = previousStreaming && !options.streaming && !repaintBoundary;
      const probeDue = options.probe !== false && (
        structureChanged || settleBoundary || !hasRenderedOnce || nowMs() - lastProbeAt >= PROBE_BUDGET_MS
      );
      let probe = lastProbe;
      if (probeDue) {
        lastProbeAt = nowMs();
        hasRenderedOnce = true;
        // 用户消息随行图片：结构渲染完就把 ref 注水成可显示的缩略图。注水按 ref
        // 缓存（message-images.js），流式期间每帧调一次也不会重复打 RPC；第一次
        // 进会话/换会话时同理。**只在结构变了时扫**——纯正文增长的帧上它一格都不会
        // 命中，却要扫一遍全窗的 [data-message-image]。
        hydrateMessageImages(container);
        const rowMetrics = measureRows(container);
        probe = buildProbe({
          rowMetrics,
          container,
          options,
          sessionID,
          animateEnter,
          loading: Boolean(options.loading)
        });
        const previousProbe = globalThis.__SEELEX_CONVERSATION_PROBE__;
        globalThis.__SEELEX_CONVERSATION_PROBE__ = {
          current: probe,
          history: [...(previousProbe?.history || []), probe].slice(-20)
        };
        lastProbe = probe;
        container.dataset.conversationProbe = `${probe.verdict}:${probe.snapshotCount}/${probe.renderedCount}/${probe.visibleCount}`;
        container.dataset.renderStats =
          `last:p${reconcileStats.patched}/r${reconcileStats.replaced}` +
          `;total:p${renderStats.total.patched}/r${renderStats.total.replaced}/n${renderStats.total.renders}` +
          `;rk:${(reconcileStats.replacedKeys || []).join(",") || "-"}` +
          `;pk:${(reconcileStats.patchedKeys || []).join(",") || "-"}`;
        // 同一读数也进轮轴的可访问名（AX 可读面：计算机使用的黑盒验收靠它取数，
        // data-* 在纯 div 上不进 AX 树）。
        const statsRail = (container.parentElement || container)
          .querySelector('[aria-label^="会话内用户输入索引"]');
        if (statsRail) {
          statsRail.setAttribute("aria-label",
            `会话内用户输入索引：rs last:p${reconcileStats.patched}/r${reconcileStats.replaced} total:p${renderStats.total.patched}/r${renderStats.total.replaced}/n${renderStats.total.renders} rk:${(reconcileStats.replacedKeys || []).join(",") || "-"} pk:${(reconcileStats.patchedKeys || []).join(",") || "-"}`);
        }
        // 几何来自 DOM：加载更早历史/增量新消息/换行后线表自动重建。轮轴复用本次
        // 测量结果，不再自己重扫一遍 DOM（它原来一次 refresh 要扫两遍）。
        wheel.refresh(wheelRowsFrom(rowMetrics));
      } else if (structureChanged) {
        wheel.refresh();
      }
      // 指纹随本帧落定：下一帧的换装判定拿它当基线。
      previousMessageSignatures = new Set(
        model.items.filter(item => item.message).map(item => messageSignature(item.message))
      );
      // 行身份基线（供下一帧身份领养）：只记消息行，key 必须是本帧实际使用的 key。
      previousItemsByIdentity = new Map(
        model.items.filter(item => item.message)
          .map(item => [item.key, { role: item.message.role, text: item.message.content }])
      );
      if (settleBoundary) settleCompletedTurn(container);
      previousStreaming = streaming && !repaintBoundary;
      restoreScroll(container, before, mode, anchor);
      activeSessionID = sessionID;
      activeHadContent = hasContent;
      if (editor) {
        const article = container.querySelector(`[data-conversation-key="${CSS.escape(editor.key)}"]`);
        if (article) mountMessageEditor(article);
        else if (!editor.loading) closeMessageEditor();
      }
      // 收尾不播动画（2026-11-14 用户裁决 append-only）：streaming→idle 的
      // 转换本身不是内容变化——最后一行的 opacity/位移 spring 被用户感知为
      // "最后输出完了还有一次刷新/闪屏"。终态呈现由 keyed 渲染的幂等 diff
      // 完成（内容没变行不动），animateThinkingUpdate 保留（它只清 thinking
      // 折叠态，不动正文行）。
      followsTail = isNearBottom(container);
      if (repaintBoundary && shouldFollowTail(mode, before.followsTail)) {
        const settleTail = () => settleConversationTailAtSessionBoundary(container, true);
        if (typeof globalThis.requestAnimationFrame === "function") {
          globalThis.requestAnimationFrame(() => globalThis.requestAnimationFrame(settleTail));
        } else {
          settleTail();
        }
      }
      return {
        repaintBoundary,
        followTail: shouldFollowTail(mode, before.followsTail),
        probe,
        probeFresh: probeDue,
        window: { ...currentWindow }
      };
    },
    payload(key) { return payloads.get(key) || ""; },
    messageWindow() { return { ...currentWindow }; },
    domainLimit(key) { return domainLimits.get(key) ?? TOOL_DOMAIN_WINDOW_SIZE; },
    // inputIndex 写入全量用户输入索引（后端 SessionInputIndex 载荷；null =
    // 退回「窗口内用户行」临时模式）。返回本次刻度表。
    inputIndex(payload) { return wheel.setIndex(payload); },
    // wheelRounds 返回当前刻度表（宿主定位编排/诊断用）。
    wheelRounds() { return wheel.rounds(); }
  };
}

function newEditOperationID() {
  if (globalThis.crypto?.randomUUID) return globalThis.crypto.randomUUID();
  return `edit-${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

function shortSessionID(sessionID) {
  const value = String(sessionID || "");
  return value.length > 14 ? `${value.slice(0, 7)}…${value.slice(-5)}` : value;
}

async function handleAction(event, getPayloads, options) {
  const copyButton = event.target.closest("[data-copy]");
  if (copyButton) {
    const value = getPayloads().get(copyButton.dataset.copy) || "";
    try {
      await options.copyText(value);
      options.notify("已复制");
    } catch (error) { options.notify(error); }
    return;
  }
  const expandButton = event.target.closest("[data-expand]");
  if (expandButton) {
    const panel = expandButton.closest(".io-panel");
    const key = expandButton.dataset.expand;
    const value = getPayloads().get(key) || "";
    const pre = panel?.querySelector("pre");
    const label = expandButton.querySelector("span");
    if (panel?.classList.contains("expanded")) {
      panel.classList.remove("expanded");
      pre?.replaceChildren(document.createTextNode(expandButton.dataset.original || ""));
      if (label) label.textContent = `+${expandButton.dataset.hiddenChars || "0"} chars`;
      expandButton.title = "展开完整内容";
      return;
    }
    expandButton.dataset.original = pre?.textContent || "";
    expandButton.dataset.hiddenChars = (label?.textContent || "").replace(/\D/g, "");
    pre?.replaceChildren(document.createTextNode(value));
    panel?.classList.add("expanded");
    if (label) label.textContent = "收回";
    expandButton.title = "收回完整内容";
    return;
  }
  // 快照截断输出的"加载完整输出"：按 result_ref 从后端分页拉全文
  // （复用 read_tool_result 通道），拉回后替换预览并展开；再点收回。
  const loadButton = event.target.closest("[data-load-ref]");
  if (loadButton) {
    const panel = loadButton.closest(".io-panel");
    const ref = loadButton.dataset.loadRef;
    const details = panel?.querySelector("details.io-collapse");
    const pre = panel?.querySelector("pre");
    if (details?.open && panel?.classList.contains("expanded")) {
      details.open = false;
      panel.classList.remove("expanded");
      const label = loadButton.querySelector("span");
      if (label) label.textContent = "加载完整输出";
      loadButton.title = "加载完整输出";
      return;
    }
    if (!panel || panel.classList.contains("loading-full")) return;
    panel.classList.add("loading-full");
    const label = loadButton.querySelector("span");
    if (label) label.textContent = "加载中…";
    loadButton.disabled = true;
    try {
      const page = await options.loadResultRef(ref, 0, options.resultPageLimit || 12000);
      const text = page?.content || "";
      if (pre) pre.replaceChildren(document.createTextNode(text));
      if (details) details.open = true;
      panel.classList.add("expanded");
      panel.dataset.fullRef = ref;
      if (label) label.textContent = page?.has_more ? "加载更多" : "收回完整输出";
      loadButton.title = "收回完整输出";
      loadButton.dataset.fullLoaded = "1";
      if (page?.has_more && page.next_offset > 0 && typeof options.loadResultRef === "function") {
        loadButton.dataset.nextOffset = String(page.next_offset);
      }
    } catch (error) {
      if (label) label.textContent = "加载失败";
      options.notify?.(error);
    } finally {
      panel.classList.remove("loading-full");
      loadButton.disabled = false;
    }
    return;
  }
}

function reconcile(container, items, htmlByKey, payloads, buffers = {}) {
  const embedBuffer = buffers.embedBuffer;
  const streaming = Boolean(buffers.streaming);
  // 行级重建统计（诊断，2026-11-14 "收尾闪现一次"定位）：patched = 只换 body；
  // replaced = 整行 replaceWith（key 换代或外壳变化）；appended = 新行入场。
  const stats = { patched: 0, replaced: 0, appended: 0, replacedKeys: [], patchedKeys: [] };
  const existing = new Map([...container.children]
    .filter(node => node.dataset.conversationKey)
    .map(node => [node.dataset.conversationKey, node]));
  const desired = new Set();
  // 身份换装待领养的旧 key：本帧不再出现、且上一帧有内容指纹的临时行。
  // 领养成功就把旧节点挂到新 key 上（只 patch body/actions），不再整行重建。
  const removedKeys = new Set([...existing.keys()]);
  for (const item of items) removedKeys.delete(item.key);
  const sentinel = container.querySelector("[data-conversation-sentinel]");
  let cursor = sentinel ? sentinel.nextElementSibling : container.firstElementChild;
  for (const item of items) {
    desired.add(item.key);
    let node = existing.get(item.key);
    let adoptedRow = false;
    if (!node) {
      const adoptKey = identitySwapCandidate(item, removedKeys, buffers.previousItems);
      if (adoptKey) {
        const adopted = existing.get(adoptKey);
        if (adopted) {
          const adoptedHTML = htmlByKey.get(adoptKey) || "";
          adopted.dataset.conversationKey = String(item.key);
          existing.delete(adoptKey);
          existing.set(item.key, adopted);
          htmlByKey.delete(adoptKey);
          htmlByKey.set(item.key, adoptedHTML);
          removedKeys.delete(adoptKey);
          node = adopted;
          adoptedRow = true;
        }
      }
    }
    const hadNode = Boolean(node);
    let fresh = false;
    if (adoptedRow) {
      // 领养行：外壳属性就地同步（key/route/round 等），body/actions 局部 patch。
      // 结构不兼容（例如图片条出现/消失）时才退回整行替换。
      const replacement = elementFromHTML(item.html);
      copyMessageRowAttributes(node, replacement);
      if (canAdoptMessageRow(node, replacement) &&
        patchMessageBody(node, replacement, payloads, embedBuffer, { streaming })) {
        stats.patched += 1;
        stats.patchedKeys.push(String(item.key).slice(0, 28));
      } else {
        const wasCursor = node === cursor;
        const uiState = captureUIState(node);
        embedBuffer?.adopt(node, replacement, { streaming });
        node.replaceWith(replacement);
        restoreUIState(replacement, uiState, payloads);
        if (wasCursor) cursor = replacement;
        node = replacement;
        stats.replaced += 1;
        stats.replacedKeys.push(String(item.key).slice(0, 28));
      }
      htmlByKey.set(item.key, item.html);
      fresh = true;
    } else if (!node || htmlByKey.get(item.key) !== item.html) {
      const replacement = elementFromHTML(item.html);
      const patched = Boolean(node && canPatchMessageBody(htmlByKey.get(item.key), item.html));
      // 工具域行有自己的原地补丁（append only）：先试它——新成员只追加、既有
      // 成员就地打补丁，域行节点身份不变；结构对不上才退回整行替换。
      const domainPatched = Boolean(node && !patched &&
        patchToolDomainRow(node, replacement, item, payloads, buffers.domainMembers));
      if (patched) {
        // 流式正文更新只替换稳定消息的 body；外壳、操作按钮、reasoning 展开态
        // 和焦点所在的 article 身份都保留，绝不按 token 重建整条消息。
        patchMessageBody(node, replacement, payloads, embedBuffer, { streaming });
        stats.patched += 1;
        stats.patchedKeys.push(String(item.key).slice(0, 28));
      } else if (domainPatched) {
        stats.patched += 1;
        stats.patchedKeys.push(String(item.key).slice(0, 28));
      } else if (node) {
        const wasCursor = node === cursor;
        const uiState = captureUIState(node);
        // 换行**之前**：让缓冲区把旧行里内容没变的沙箱帧领养进新行（srcdoc 一致就
        // 原样搬过去，不重新加载），内容变了的帧继续占着可视位等新帧 load 完。
        embedBuffer?.adopt(node, replacement, { streaming });
        node.replaceWith(replacement);
        restoreUIState(replacement, uiState, payloads);
        if (wasCursor) cursor = replacement;
        stats.replaced += 1;
        stats.replacedKeys.push(String(item.key).slice(0, 28));
      } else {
        // 新出现的条目（新消息 / 一次新的工具过程）入场一次：keyed reconcile
        // 只在**首次插入**时挂类，后续流式替换不重播（否则工具面板会一直闪）。
        // 流式期间一律不播：append-only 语义下，回合开始新出现的助手行/活动带
        // 是增量追加，不是页面切入——淡入会被用户感知为"开始闪一下"。
        if (buffers.animateEnter !== false && item.meta?.kind !== "loading" && !streaming) {
          markEntering(replacement, "is-entering-row");
        }
        embedBuffer?.adopt(null, replacement, { streaming });
      }
      // 成员行的"当前 HTML"基线：新建/整行重建后补一份，补丁路径据此判断
      // 成员内容是否真的变了（没变就不碰 DOM）。
      seedToolDomainMemberCache(item, buffers.domainMembers);
      if (!patched && !domainPatched) node = replacement;
      if (hadNode && !patched && !domainPatched) {
        if (item.meta?.motion === "tool-update") animateToolDomainUpdate(replacement);
        if (item.meta?.kind === "message" && item.meta.hasReasoning) animateThinkingUpdate(replacement);
      }
      fresh = true;
      htmlByKey.set(item.key, item.html);
    }
    if (node !== cursor) container.insertBefore(node, cursor);
    // 换行**之后**（行进文档）才发起离屏挂载：流式期间只留同高占位。
    if (fresh) {
      embedBuffer?.attach(node, { streaming });
      if (!streaming) void hydrateMermaid(node);
    }
    cursor = node.nextElementSibling;
  }
  while (cursor) {
    const next = cursor.nextElementSibling;
    htmlByKey.delete(cursor.dataset.conversationKey);
    // 工具域行被移出对话流：它的成员基线一并清掉（否则成员缓存随会话无界增长）。
    if (buffers.domainMembers && String(cursor.dataset?.toolDomain || "") === "true") {
      for (const member of toolDomainMemberRows(cursor.querySelector?.(".tool-domain-list"))) {
        buffers.domainMembers.delete(String(member.dataset.conversationKey));
      }
    }
    // 行被移出对话流：撤在途挂载、摘监听、清 pending 帧（不留在离屏容器里）。
    embedBuffer?.release(cursor);
    cursor.remove();
    cursor = next;
  }
  for (const key of [...htmlByKey.keys()]) if (!desired.has(key)) htmlByKey.delete(key);
  return stats;
}

function animateToolDomainUpdate(node) {
  if (!node || prefersReducedMotion()) return;
  const target = node.querySelector?.(".tool-call-summary") || node;
  const animation = animateSpring(target, "settle", [
    { opacity: .72, transform: "translateY(10px)" },
    { opacity: 1, transform: "translateY(0)" }
  ], { fill: "none" });
  animation?.finished?.then(() => animation.cancel()).catch(() => {});
}

function animateThinkingUpdate(node) {
  if (!node || prefersReducedMotion()) return;
  const target = node.querySelector?.(".reasoning-summary");
  if (!target) return;
  const animation = animateSpring(target, "settle", [
    { opacity: .78, transform: "translateY(6px)" },
    { opacity: 1, transform: "translateY(0)" }
  ], { fill: "none" });
  animation?.finished?.then(() => animation.cancel()).catch(() => {});
}

function settleCompletedTurn(container) {
  // 收尾不再对最后一行播 spring 动画（2026-11-14 用户裁决 append-only）：
  // streaming→idle 转换不是内容变化，opacity/位移动画被感知为"输出完了又刷
  // 一次"。终态呈现由 keyed 渲染幂等 diff 完成；thinking 折叠态清理保留。
  if (!container || prefersReducedMotion()) return;
  const assistant = [...container.querySelectorAll(".message.assistant")].at(-1);
  if (!assistant) return;
  animateThinkingUpdate(assistant);
}

function messageBodyBounds(html) {
  const value = String(html || "");
  const start = value.indexOf('<div class="message-body" data-message-body="true">');
  if (start < 0) return null;
  const end = value.indexOf("<!--/seelex-message-body-->", start);
  if (end < 0) return null;
  return { start, end, endMarker: end + "<!--/seelex-message-body-->".length };
}

// messageActionsBounds 界定用户行的操作按钮块（`.message-actions`，以
// `<!--/seelex-message-actions-->` 收尾）。它的可编辑态随回合收尾变化
// （流式期「不可编辑」→ 收尾后「编辑」），是**内容面的状态**而不是行身份——
// 不该引发整行重建（2026-11-14 收尾刷新定谳：rk:message:message-2）。
function messageActionsBounds(html) {
  const value = String(html || "");
  const start = value.indexOf('<div class="message-actions"');
  if (start < 0) return null;
  const endMarker = "<!--/seelex-message-actions-->";
  const end = value.indexOf(endMarker, start);
  if (end < 0) return null;
  return { start, end, endMarker: end + endMarker.length };
}

// canPatchMessageBody 只比较 body 与 actions 以外的稳定外壳。同一 message key 的
// content 增长可以走局部 patch；actions 块的差异单独放行（由 patchMessageActions
// 原地换掉那两个按钮）；角色/元数据/邻接状态改变时仍走 keyed 替换。
export function canPatchMessageBody(previousHtml, nextHtml) {
  const previous = messageBodyBounds(previousHtml);
  const next = messageBodyBounds(nextHtml);
  if (!previous || !next) return false;
  const previousStart = String(previousHtml).slice(0, previous.start);
  const nextStart = String(nextHtml).slice(0, next.start);
  if (previousStart !== nextStart) return false;
  const previousActions = messageActionsBounds(previousHtml);
  const nextActions = messageActionsBounds(nextHtml);
  // actions 存在性必须一致（一边有、一边没有 = 结构变化，走整行替换）。
  if (Boolean(previousActions) !== Boolean(nextActions)) return false;
  const trimActions = (html, bodyBounds, actions) => {
    if (!actions) return String(html).slice(bodyBounds.endMarker);
    return String(html).slice(bodyBounds.endMarker, actions.start) +
      String(html).slice(actions.endMarker);
  };
  return trimActions(previousHtml, previous, previousActions) ===
    trimActions(nextHtml, next, nextActions);
}

// copyMessageRowAttributes 把新行的外壳属性同步到被领养的原节点（class、
// data-conversation-key、route/round/wheel 等）。领养要的是"同一行换身份"，
// 这些属性本来就该跟着权威行更新，但不需要换节点。
function copyMessageRowAttributes(node, replacement) {
  if (!node?.setAttribute || !replacement?.attributes) return;
  for (const attribute of replacement.attributes) {
    node.setAttribute(attribute.name, attribute.value);
  }
}

// ── 工具域（工具轮）的 append-only 落地 ─────────────────────────────────────
//
// 一行工具域代表一整段连续工具调用。旧实现里它每次内容变化都被整行
// replaceWith 重建，并再对整行播一次 translateY(10px) 的 spring——用户看到的
// 是"对话区闪一下"。这里改成前端缓冲 + append only：
//
//   · 域行 <details> 的节点身份不变：新渲染的值逐项写到既有节点上；
//   · 成员行按 data-conversation-key 对账：新成员只追加（或按 key 插到前面），
//     既有成员就地打补丁，成员节点不重建；
//   · 外壳 class 逐字复制新渲染的值——轮级状态类（由全体成员**聚合**得出，
//     唯一实现在 components.js 的 aggregateToolDomainStatus；域容器不再承载
//     任何成员状态类）因此保持既有语义，视图层不重算状态判据。
//
// 结构对不上时返回 false，由调用方退回整行替换（宁可重建也不白屏）。

// toolDomainMemberRows 取工具域抽屉里的成员行（带 data-conversation-key 的
// 元素子节点；窗口条没有行身份，不算成员）。
function toolDomainMemberRows(list) {
  // 真实浏览器里 children 是 HTMLCollection（可迭代但没有 .filter），
  // Node 用例的假 DOM 是数组——这里统一转成数组，不能直接 .filter。
  return Array.from(list?.children || []).filter(child => String(child?.dataset?.conversationKey || ""));
}

// seedToolDomainMemberCache 登记"这一行当前展示的成员 HTML"：域行首次落地
// （或整行重建）时成员节点是新建的，没有这份基线，下一帧会误判成"内容变了"
// 而重刷一遍成员（打断正在跑的流光动画）。
function seedToolDomainMemberCache(item, memberCache) {
  if (!memberCache) return;
  for (const row of item?.domainRows || []) {
    memberCache.set(String(row.key), String(row.html || ""));
  }
}

// patchToolDomainSummary 就地更新工具域的折叠摘要：统计文案、title 与"正在
// 运行"角标都在这一枚摘要里完成，不换摘要节点（换节点会打断正在跑的流光
// 动画，也会让折叠态闪一下）。
function patchToolDomainSummary(live, next) {
  const liveSummary = live.querySelector(".tool-call-summary");
  const nextSummary = next.querySelector(".tool-call-summary");
  if (!liveSummary || !nextSummary) return false;
  const liveText = liveSummary.querySelector(".tool-domain-summary-text");
  const nextText = nextSummary.querySelector(".tool-domain-summary-text");
  if (!liveText || !nextText) return false;
  copyMessageRowAttributes(liveSummary, nextSummary);
  copyMessageRowAttributes(liveText, nextText);
  liveText.textContent = nextText.textContent;
  const liveStatus = liveSummary.querySelector(".tool-domain-status");
  const nextStatus = nextSummary.querySelector(".tool-domain-status");
  if (liveStatus && !nextStatus) {
    liveStatus.remove();
  } else if (!liveStatus && nextStatus) {
    liveSummary.appendChild(nextStatus);
  } else if (liveStatus && nextStatus) {
    liveStatus.textContent = nextStatus.textContent;
  }
  return true;
}

// patchToolDomainDrawerHead 更新抽屉头的调用计数文案（"本段 N 次工具调用"）。
function patchToolDomainDrawerHead(live, next) {
  const liveLabel = live.querySelector(".tool-call-drawer-head")?.querySelector("span");
  const nextLabel = next.querySelector(".tool-call-drawer-head")?.querySelector("span");
  if (!liveLabel || !nextLabel) return;
  if (liveLabel.textContent !== nextLabel.textContent) liveLabel.textContent = nextLabel.textContent;
}

// patchToolDomainWindowBar 更新窗口条：折叠条数变了就改文案与按钮；条整个
// 出现/消失时增删那一枚节点。
function patchToolDomainWindowBar(liveList, nextList) {
  const liveBar = liveList.querySelector(".tool-domain-window-bar");
  const nextBar = nextList.querySelector(".tool-domain-window-bar");
  if (!liveBar && !nextBar) return;
  if (!liveBar && nextBar) {
    liveList.insertBefore(nextBar, liveList.firstElementChild);
    return;
  }
  if (liveBar && !nextBar) {
    liveBar.remove();
    return;
  }
  const selectors = [".tool-domain-window-summary", "[data-tool-domain-more]", "[data-tool-domain-all]"];
  for (const selector of selectors) {
    const liveNode = liveBar.querySelector(selector);
    const nextNode = nextBar.querySelector(selector);
    if (!liveNode || !nextNode) continue;
    if (liveNode.textContent !== nextNode.textContent) liveNode.textContent = nextNode.textContent;
  }
}

// patchToolDomainMember 就地更新一个成员行：成员 <details> 节点不重建。
//   · 状态类变了（running → success 等）：摘要整枚换新（图标与文案随状态走）；
//   · 抽屉内容（入参/出参/presenter）：换新那一枚抽屉节点；
//   · 内容没变（成员缓存命中）：完全不碰 DOM。
function patchToolDomainMember(live, row, memberCache) {
  const key = String(row.key);
  const html = String(row.html || "");
  if (memberCache?.get(key) === html) return;
  memberCache?.set(key, html);
  const next = elementFromHTML(html);
  if (!next) return;
  const statusChanged = String(live.className || "") !== String(next.className || "");
  copyMessageRowAttributes(live, next);
  if (statusChanged) {
    const liveSummary = live.querySelector(".tool-call-summary");
    const nextSummary = next.querySelector(".tool-call-summary");
    if (liveSummary && nextSummary) liveSummary.replaceWith(nextSummary);
  }
  const liveDrawer = live.querySelector(".tool-call-drawer");
  const nextDrawer = next.querySelector(".tool-call-drawer");
  if (liveDrawer && nextDrawer) liveDrawer.replaceWith(nextDrawer);
}

// patchToolDomainMembers 按 key 对账工具域的成员行：窗口滑动的"末尾追加 +
// 头部移除"与"加载更早"的"头部插入"都走这一条路径，既有成员节点不被重建。
function patchToolDomainMembers(liveList, rows, memberCache) {
  const liveMembers = toolDomainMemberRows(liveList);
  const liveByKey = new Map(liveMembers.map(node => [String(node.dataset.conversationKey), node]));
  const nextKeys = new Set(rows.map(row => String(row.key)));
  for (const member of liveMembers) {
    const key = String(member.dataset.conversationKey);
    if (nextKeys.has(key)) continue;
    member.remove();
    memberCache?.delete(key);
  }
  const desired = [];
  for (const row of rows) {
    const key = String(row.key);
    const live = liveByKey.get(key);
    if (!live) {
      const created = elementFromHTML(String(row.html || ""));
      if (!created) continue;
      memberCache?.set(key, String(row.html || ""));
      desired.push(created);
      continue;
    }
    patchToolDomainMember(live, row, memberCache);
    desired.push(live);
  }
  // 顺序对齐：新成员追加到末尾（更早的成员插到前面），既有成员不被搬动。
  const bar = liveList.querySelector(".tool-domain-window-bar");
  let cursor = bar ? bar.nextElementSibling : liveList.firstElementChild;
  for (const node of desired) {
    if (node === cursor) {
      cursor = cursor.nextElementSibling;
      continue;
    }
    liveList.insertBefore(node, cursor);
  }
  return desired;
}

// patchToolDomainRow 把新一轮渲染的工具域写回既有域行节点（append only）。
// 返回 false = 结构对不上，调用方退回整行替换。
export function patchToolDomainRow(live, next, item, payloads, memberCache) {
  if (!live?.querySelector || !next?.querySelector) return false;
  if (String(live.dataset?.toolDomain || "") !== "true") return false;
  if (String(next.dataset?.toolDomain || "") !== "true") return false;
  const rows = Array.isArray(item?.domainRows) ? item.domainRows : null;
  if (!rows) return false;
  const liveList = live.querySelector(".tool-domain-list");
  const nextList = next.querySelector(".tool-domain-list");
  if (!liveList || !nextList) return false;
  const prevHeight = liveList.scrollHeight;
  const uiState = captureUIState(live);
  if (!patchToolDomainSummary(live, next)) return false;
  // 外壳属性逐字复制（class / data-tool-count / data-wheel-label / aria-busy …）
  copyMessageRowAttributes(live, next);
  patchToolDomainDrawerHead(live, next);
  patchToolDomainWindowBar(liveList, nextList);
  patchToolDomainMembers(liveList, rows, memberCache);
  restoreUIState(live, uiState, payloads);
  // 列表高度变了（更早的成员插到前面）：补偿滚动位置，用户仍在看同一条内容。
  const pane = uiState.scrolls?.get("tool-domain");
  const delta = liveList.scrollHeight - prevHeight;
  if (delta && pane && !pane.atBottom) liveList.scrollTop = Math.max(0, pane.top + delta);
  return true;
}

// canAdoptMessageRow 判定领养行能否只做局部 patch：body 必须两边都有；
// 文档条与图片条（都在 body 之外）必须同有同无且内容一致——附件条出现/消失
// 是结构变化，只 patch body 会把它漏掉，此时退回整行替换。
export function canAdoptMessageRow(node, replacement) {
  if (!node?.querySelector || !replacement?.querySelector) return false;
  if (!node.querySelector(".message-body") || !replacement.querySelector(".message-body")) {
    return false;
  }
  const previousDocuments = node.querySelector(".message-documents");
  const nextDocuments = replacement.querySelector(".message-documents");
  if (Boolean(previousDocuments) !== Boolean(nextDocuments)) return false;
  if (previousDocuments && previousDocuments.innerHTML !== nextDocuments.innerHTML) return false;
  const previousImages = node.querySelector(".message-images");
  const nextImages = replacement.querySelector(".message-images");
  if (Boolean(previousImages) !== Boolean(nextImages)) return false;
  if (previousImages && previousImages.innerHTML !== nextImages.innerHTML) return false;
  // 队列提交后的 pending 标识（data-pending-queue，词表在 queue-lifecycle.js）挂在
  // body 之外：标识消失/变化时只 patch body 会把它留在权威行上——必须整行换代。
  if (pendingQueueMarkerSignature(node) !== pendingQueueMarkerSignature(replacement)) return false;
  return true;
}

function pendingQueueMarkerSignature(node) {
  const marker = node?.querySelector?.(QUEUE_PENDING_BADGE.selector);
  if (!marker) return "";
  return String(marker.outerHTML || marker.textContent || marker);
}

// patchMessageActions 原地换掉操作按钮块（内容面状态：可编辑/不可编辑）。
// 只重建这两个按钮，不动整行 DOM——收尾不再触发用户行整行重建。
function patchMessageActions(node, replacement) {
  const currentActions = node.querySelector?.(".message-actions");
  const nextActions = replacement?.querySelector?.(".message-actions");
  if (!currentActions || !nextActions) return false;
  if (currentActions.innerHTML === nextActions.innerHTML) return false;
  currentActions.replaceWith(nextActions);
  return true;
}

function patchMessageBody(node, replacement, payloads, embedBuffer, options = {}) {
  const currentBody = node.querySelector?.(".message-body");
  const nextBody = replacement?.querySelector?.(".message-body");
  if (!currentBody || !nextBody) return false;
  const uiState = captureUIState(node);
  embedBuffer?.adopt(node, replacement, { streaming: Boolean(options.streaming) });
  currentBody.replaceChildren(...nextBody.childNodes);
  // 操作按钮的可编辑态随回合收尾变化：原地换这两个按钮（同一行身份、同一位置），
  // 不重建整行（收尾不再闪一下）。
  patchMessageActions(node, replacement);
  restoreUIState(node, uiState, payloads);
  return true;
}

// detailsIn 收集节点**自身**与它内部的每一枚 <details>。工具调用行与工具域行
// 自身就是一枚 <details>（components.js renderToolCall），只查后代会把"用户展开的
// 正是这一行"整条漏掉：这一行没有原地 patch 通道（canPatchMessageBody 只认
// .message-body），内容一变就走整行 replaceWith 重建，而新节点拿不到 open，
// 用户正在看的那一行就被缩回折叠态。
function detailsIn(node) {
  if (!node) return [];
  const own = String(node.tagName || "").toUpperCase() === "DETAILS" ? [node] : [];
  return [...own, ...(node.querySelectorAll?.("details") || [])];
}

// detailsIdentity 取 <details> 的稳定行身份（工具行与域成员行都带
// data-conversation-key = 行 key）。没有任何身份的那几枚（正文里的 reasoning
// 块）返回空串，由序号兜底。
//
// 展开态按**身份**而不是序号复原：工具域的滑动窗口在一帧内把首条成员挤出窗口时
// 序号整体左移一格，"按序号还原"会把展开态写到下一行上——用户那一行照样被缩回，
// 还顺手展开了他这一帧才看到的新行（同一处断点的另一半）。
function detailsIdentity(details) {
  return String(details?.dataset?.conversationKey || "");
}

// activePathWithin 把"焦点落在节点内的哪一条位置链"记成一串子节点序号。整行
// replaceWith 会把焦点打回 body：键盘用户在工具行摘要上回车展开，刷新一帧焦点就
// 没了，继续按 Tab 从文档头重新数。位置链 + 同名标签/同一类名复核足够找回同一枚
// 元素；对不上（结构真变了）就放弃，绝不把焦点挪到另一枚元素上。
function activePathWithin(node) {
  const active = typeof document === "undefined" ? null : document.activeElement;
  if (!active || !node) return null;
  const describe = element => ({
    tag: String(element.tagName || "").toUpperCase(),
    className: String(element.className || "")
  });
  if (active === node) return { path: [], ...describe(node) };
  const path = [];
  let current = active;
  while (current && current !== node) {
    const siblings = current.parentElement?.children;
    if (!siblings) return null;
    const index = [...siblings].indexOf(current);
    if (index < 0) return null;
    path.unshift(index);
    current = current.parentElement;
  }
  return current === node ? { path, ...describe(active) } : null;
}

function restoreFocus(node, state) {
  if (!state) return;
  let current = node;
  for (const index of state.path || []) {
    current = current?.children?.[index];
    if (!current) return;
  }
  if (String(current.tagName || "").toUpperCase() !== state.tag) return;
  if (String(current.className || "") !== String(state.className || "")) return;
  if (typeof current.focus === "function") current.focus();
}

function captureUIState(node) {
  const details = detailsIn(node);
  return {
    // 展开态：有行身份的按身份记（见 detailsIdentity），无身份的按序号记。
    openDetails: new Set(details.filter(row => row.open).map(detailsIdentity).filter(Boolean)),
    details: details.filter(row => !detailsIdentity(row)).map(row => row.open),
    expanded: new Set([...node.querySelectorAll(".io-panel.expanded")].map(panel => panel.dataset.payload)),
    focus: activePathWithin(node),
    // 可滚动窗口（工具域抽屉）的读数：增量重绘要能把用户的滚动位置还原回去——
    // 一段工具过程几十条，用户往上翻着看历史时，新的一次调用不该把他弹回底部。
    scrolls: new Map([...node.querySelectorAll("[data-scroll-window]")].map(pane => [
      pane.dataset.scrollWindow,
      { top: pane.scrollTop, atBottom: pane.scrollHeight - pane.scrollTop - pane.clientHeight <= 24 }
    ]))
  };
}

function restoreUIState(node, state, payloads) {
  let fallback = 0;
  for (const details of detailsIn(node)) {
    const identity = detailsIdentity(details);
    if (identity) {
      if (state.openDetails?.has(identity)) details.open = true;
      continue;
    }
    const previous = state.details?.[fallback];
    fallback += 1;
    if (previous !== undefined) details.open = previous;
  }
  // 贴着底（或首次出现）就继续跟到最新一条；用户已经往上翻过就留在他看的位置。
  for (const pane of node.querySelectorAll("[data-scroll-window]")) {
    const previous = state.scrolls?.get(pane.dataset.scrollWindow);
    pane.scrollTop = !previous || previous.atBottom ? pane.scrollHeight : previous.top;
  }
  for (const panel of node.querySelectorAll(".io-panel")) {
    if (!state.expanded.has(panel.dataset.payload)) continue;
    const pre = panel.querySelector("pre");
    const toggle = panel.querySelector("[data-expand]");
    const label = toggle?.querySelector("span");
    if (toggle) toggle.dataset.hiddenChars = (label?.textContent || "").replace(/\D/g, "");
    if (toggle) toggle.dataset.original = pre?.textContent || "";
    pre?.replaceChildren(document.createTextNode(payloads.get(panel.dataset.payload) || ""));
    panel.classList.add("expanded");
    if (toggle) {
      if (label) label.textContent = "收回";
      toggle.title = "收回完整内容";
    }
  }
  restoreFocus(node, state.focus);
}

function elementFromHTML(html) {
  const template = document.createElement("template");
  template.innerHTML = html.trim();
  return template.content.firstElementChild;
}

function scrollState(container, followsTail) {
  return {
    top: container.scrollTop,
    height: container.scrollHeight,
    followsTail: followsTail || isNearBottom(container)
  };
}

// captureScrollAnchor 记住视口顶部第一条可见消息（key + 相对视口位置）。
// 加载更早历史时预置的新页会让内容整体下移，靠这条锚点把用户正在读的那一条
// 按回原处——比「按 scrollHeight 增量」稳：窗口整体后退（尾部被截）时高度几乎
// 不变，增量算法会失效并把用户甩到别的位置。
export function captureScrollAnchor(container) {
  const containerTop = container.getBoundingClientRect().top;
  for (const node of container.children) {
    if (!node.dataset || !node.dataset.conversationKey) continue;
    const rect = node.getBoundingClientRect();
    if (rect.bottom <= containerTop + 1) continue;
    return { key: node.dataset.conversationKey, top: rect.top - containerTop };
  }
  return null;
}

// restoreScrollAnchor 把锚点消息放回原来的视口位置；锚点已不在窗口内（整窗
// 翻页把旧窗口整批换掉、会话切换）时返回 false，调用方改落到「与新阅读位置
// 相邻」的地方（见 restoreScroll），不再用 scrollHeight 增量去猜。
export function restoreScrollAnchor(container, anchor) {
  if (!anchor || !anchor.key) return false;
  const node = container.querySelector(`[data-conversation-key="${CSS.escape(anchor.key)}"]`);
  if (!node) return false;
  const containerTop = container.getBoundingClientRect().top;
  const delta = node.getBoundingClientRect().top - containerTop - anchor.top;
  if (!delta) return true;
  setScrollInstantly(container, container.scrollTop + delta);
  return true;
}

export function shouldFollowTail(mode, followsTail) {
  return mode === "bottom" || (mode === "auto" && Boolean(followsTail));
}

// setScrollInstantly 立即设置滚动位置：.conversation 声明了
// scroll-behavior: smooth，直接赋值会变成动画（锚点恢复、轮轴拖拽都会「飘」）。
function setScrollInstantly(container, top) {
  const previous = container.style.scrollBehavior;
  container.style.scrollBehavior = "auto";
  container.scrollTop = top;
  container.style.scrollBehavior = previous;
}

function restoreScroll(container, before, mode, anchor) {
  if (mode === "preserve") {
    restoreScrollAnchor(container, anchor);
    return;
  }
  if (mode === "anchor") {
    if (restoreScrollAnchor(container, anchor)) return;
    // 锚点行整批离开了窗口（整窗后退：更早一页进、尾部一页出）时，绝不能退回
    // 「按 scrollHeight 增量」：新旧窗口条数一样，高度几乎相等，增量≈0，scrollTop
    // 原地不动就被留在新窗口的**顶部**——那是整整一页之前的内容（实测表现就是
    // "往上滚一点就跳到很早的会话记录"）。
    // 与新阅读位置相邻的是新窗口的**末尾**（紧挨旧窗口首行的前一行）：落到那里，
    // 用户接着往上滚读到的正是紧接着的前文。自动翻页已改走增量步长（锚点存活），
    // 这条退路只服务整窗翻页（显式按钮 / 轮轴回读）与窗口形状变化。
    setScrollInstantly(container, container.scrollHeight);
    return;
  }
  if (shouldFollowTail(mode, before.followsTail)) {
    setScrollInstantly(container, container.scrollHeight);
  }
}

// settleConversationTailAtSessionBoundary runs after the rebuilt session has
// completed layout, so it uses the new scrollHeight rather than the previous
// session's height or an intermediate markdown/embed measurement.
export function settleConversationTailAtSessionBoundary(container, followTail) {
  if (!container) return;
  setScrollInstantly(container, followTail ? container.scrollHeight : container.scrollTop);
}

export function shouldRepaintConversationBoundary({
  previousSessionID = "",
  nextSessionID = "",
  hadContent = false,
  hasContent = false
} = {}) {
  const sessionChanged = previousSessionID !== "" && nextSessionID !== "" && previousSessionID !== nextSessionID;
  return sessionChanged || (!hadContent && hasContent);
}

function isNearBottom(container) {
  return container.scrollHeight - container.scrollTop - container.clientHeight <= BOTTOM_THRESHOLD;
}
