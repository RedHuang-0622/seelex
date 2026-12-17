// page-subagent.js — 右栏「子代理」页：拓扑页 + 会话详情子页。
//
// 生态位：右栏页面体系里的两个页面共用这一个模块。
//   1. 拓扑页（注册表里的 subagent）：拓扑直接复用 subagent-graph.js
//      （buildSubagentGraphDSL + mountSubagentGraphCanvas），下方是所选节点的
//      信息卡。点节点只**选中并更新信息卡**，不跳转；信息卡上的「查看会话」
//      才打开 `chat:<subID>` 子页。
//   2. 会话详情子页（chat:<subID>）：与主代理对话同构（气泡 + 工具行 + 时间 +
//      状态行），内容按轮分页（上一页 / 下一页 + 总轮数），带自己的输入框与
//      项目名 chip。骨架/轮分组/分页/输入/渲染统一走 conversation-surface.js，
//      本页只提供数据源（SubagentSessionDetail + 轮分组）与展示词表。
//
// 边界：
//   · 数据只有两条：拓扑与信息卡取 agent-tree-source.js 的代理树投影（app.js
//     经 rightPages.setModel 推进来的同一份快照），详情经 ports.invoke
//     ("SubagentSessionDetail", nodeID, sessionID) 轮询（≥1.5s，destroy 清理）。
//   · 不订阅 seelex:event、不建第二份快照、不恢复子代理实时流式端口。
//   · 状态词表只有 agent-conversation-view.js 一份（RECOVERY_LABEL /
//     STATUS_LABEL）；reduced-motion 判据只有 motion.js 一份。
//   · import 期不访问 window/document；DOM 只在 mount 后创建。

import { invokeBridge } from "./bridge-api.js";
import { agentProfileLabel } from "./agent-profile-labels.js";
import { prefersReducedMotion } from "./motion.js";
import { animateSpring } from "./spring-motion.js";
import { createConversationSurface, DEFAULT_SURFACE_SKIN } from "./conversation-surface.js";
import {
  agentConversationMessages,
  RECOVERY_LABEL,
  STATUS_LABEL
} from "./agent-conversation-view.js";
import {
  agentTreeSourceOf,
  countAgentTreeSessions,
  findAgentTreeSourceNode,
  flattenAgentTreeSource
} from "./agent-tree-source.js";
import {
  buildSubagentGraphDSL,
  GRAPH_ZOOM_MIN,
  layoutSubagentGraph,
  mountSubagentGraphCanvas
} from "./subagent-graph.js";
import { requestPage } from "./right-pages.js";
import { isChildSessionRow } from "./session-list-filter.js";

// 详情轮询间隔：页面自有定时器；低于 1.5s 会把宿主读面当流式端口用。
export const SUBAGENT_DETAIL_POLL_MS = 1500;
// 会话详情按轮分页，一页最多几轮。
export const TURNS_PER_PAGE = 3;
// 「查看会话」通知宿主直接把主对话区重定向到该子会话（不套叠层）。
export const SUBAGENT_OPEN_SESSION_EVENT = "seelex:subagent-open-session";

function clean(value) {
  return String(value ?? "").trim();
}

function resolveDoc(host, injected) {
  if (injected) return injected;
  if (host?.ownerDocument) return host.ownerDocument;
  return typeof document !== "undefined" ? document : null;
}

function element(doc, tag, className = "", text = "") {
  if (!doc?.createElement) return null;
  const node = doc.createElement(tag);
  if (className) node.className = className;
  if (text) node.textContent = text;
  return node;
}

function clear(node) {
  if (!node) return;
  if (typeof node.replaceChildren === "function") {
    node.replaceChildren();
    return;
  }
  while (node.firstChild) node.removeChild(node.firstChild);
}

function on(node, type, handler) {
  node?.addEventListener?.(type, handler);
}

// dispatchOpenSession 复用既有 SUBAGENT_OPEN_SESSION_EVENT 路由（app.js 的
// openAgentConversation / closeAgentConversation 是唯一落点）：子代理页的「查看会话」
// 与「回到主会话」都走这一条事件，不再造第二条路由或第二份页面清单。
function dispatchOpenSession(host, detail) {
  if (!host || typeof host.dispatchEvent !== "function" || typeof CustomEvent !== "function") {
    return false;
  }
  const event = new CustomEvent(SUBAGENT_OPEN_SESSION_EVENT, {
    bubbles: true,
    cancelable: true,
    detail
  });
  host.dispatchEvent(event);
  return Boolean(event.defaultPrevented);
}

// findDatasetNode 是页面自建 DOM 的最小查找器（不依赖 querySelector，测试替身与
// 真实 DOM 走同一条路径）：用来拿到会话面工厂建出的耗时格。
function findDatasetNode(root, key) {
  if (!root) return null;
  if (root.dataset && Object.prototype.hasOwnProperty.call(root.dataset, key)) return root;
  for (const child of Array.isArray(root.children) ? root.children : []) {
    const hit = findDatasetNode(child, key);
    if (hit) return hit;
  }
  return null;
}

// isChildSessionView 判定「当前视图会话是不是已知子会话」：判据复用会话列表的同一份
// isChildSessionRow（session-list-filter.js，只认 is_subsession===true），再加上
// 「它出现在主会话代理树的下级节点里」这一格，避免目录慢一拍时把子会话当新主会话。
function isChildSessionView(model, activeID, mainModel) {
  if (!activeID) return false;
  const sessions = Array.isArray(model?.snapshot?.sessions) ? model.snapshot.sessions : [];
  if (isChildSessionRow(sessions, activeID)) return true;
  if (!mainModel) return false;
  const mainTree = subagentTreeOf(mainModel);
  if (!mainTree) return false;
  return flattenAgentTreeSource(mainTree).some(node =>
    node !== mainTree && node.kind === "session" && clean(node.sessionID) === activeID
  );
}

function subagentTreeOf(model) {
  return agentTreeSourceOf(model?.snapshot || null);
}

// indexSubagentNodes 把树里的下级会话节点折成 id → 节点（里程碑与根不参与
// 选中；遍历本身复用 agent-tree-source.js 的 flattenAgentTreeSource）。
function indexSubagentNodes(tree) {
  const out = new Map();
  for (const node of flattenAgentTreeSource(tree)) {
    if (node === tree || node.kind !== "session") continue;
    const id = clean(node.id);
    if (id) out.set(id, node);
    const nodeID = clean(node.nodeID);
    if (nodeID && !out.has(nodeID)) out.set(nodeID, node);
  }
  return out;
}

function findSubagentNode(tree, id) {
  return findAgentTreeSourceNode(tree, id);
}

function subagentName(node) {
  return clean(node?.goal) || clean(node?.label) || clean(node?.task) || clean(node?.name) || clean(node?.id) || "子代理";
}

// subagentStatusText 是信息卡/会话页状态文案的**唯一**出口：
//   · 中断（interrupted）与失败（failed）各自一格——中断**不折成失败**；
//   · 终态（完成/失败/中断）先按状态词落定，不让 recovery 的 cold/missing
//     把「已完成」误写成「冷恢复」；
//   · 只有非终态才用权威恢复态区分 live / unobserved / interrupted：
//     unobserved 显示「在跑 · 内容不在本进程」，不会冒充「已中断」。
export function subagentStatusText(node = null, detail = null) {
  const status = clean(detail?.status || node?.status).toLowerCase();
  if (node?.interrupted === true || status === "interrupted") return STATUS_LABEL.interrupted;
  if (status === "failed" || status === "error" || status === "panicked" ||
      status === "aborted" || status === "canceled" || status === "cancelled") {
    return STATUS_LABEL[status] || "失败";
  }
  if (status === "done" || status === "completed" || status === "success" || status === "skipped") {
    return STATUS_LABEL[status] || "已完成";
  }
  const recovery = clean(detail?.recovery || node?.recovery).toLowerCase();
  if (recovery === "unobserved" || recovery === "interrupted") return RECOVERY_LABEL[recovery];
  if (recovery === "live") return RECOVERY_LABEL.live;
  if (STATUS_LABEL[status]) return STATUS_LABEL[status];
  return status || "—";
}

// subagentRoleText 先认详情（SubagentDetail.Role 是权威 role），再回落树节点。
//
// 两个来源给的都已经是 **Agent Profile id**（`backend-coding`）：后端只写 id，
// 名字在这里翻（agent-profile-labels.js）。认不出的串原样显示——老会话档案里可能
// 存着旧口径的显示名（"Backend Coding"），那种串照原样给人看，不许显示空白或
// undefined（用户裁决：不迁移旧数据）。
export function subagentRoleText(node = null, detail = null) {
  const raw = clean(detail?.role) || clean(node?.role);
  if (!raw) return "—";
  return agentProfileLabel(raw) || raw;
}

// subagentSessionID 是「查看会话」的路由身份：子代理自己的会话号优先，
// 树节点还没回填会话号时才退回节点 id（详情读仍用节点 id）。
export function subagentSessionID(node = null, detail = null) {
  return clean(node?.session_id) || clean(node?.sessionID) || clean(detail?.session_id) || clean(node?.nodeID) || clean(node?.id);
}

export function subagentElapsed(node = null, detail = null) {
  return clean(detail?.elapsed) || clean(node?.elapsed) || "—";
}

// subagentConversationRecords 把 protocol.Message[] 折成会话记录形状
// （agent-conversation-view.agentConversationMessages 的唯一输入形状）：
// 工具调用拆成 tool_call + tool_result 两条，时间与 turn_id 原样保留。
export function subagentConversationRecords(conversation = []) {
  const records = [];
  for (const [index, message] of (Array.isArray(conversation) ? conversation : []).entries()) {
    if (!message || typeof message !== "object") continue;
    const id = clean(message.id) || `message-${index + 1}`;
    const at = clean(message.created_at);
    const turnID = clean(message.turn_id);
    const kind = clean(message.kind).toLowerCase();
    const text = clean(message.content);
    const reasoning = clean(message.reasoning_content);
    if (kind === "reasoning" || (reasoning && !text)) {
      if (reasoning || text) {
        records.push({
          id, kind: "reasoning", role: "assistant", content: "",
          reasoning_content: reasoning || text, at, turn_id: turnID
        });
      }
      continue;
    }
    const tool = message.tool && typeof message.tool === "object" ? message.tool : null;
    if (tool && (clean(tool.name) || clean(tool.id))) {
      const toolName = clean(tool.name) || "tool";
      const toolCallID = clean(tool.id);
      records.push({
        id: `${id}:call`, kind: "tool_call", role: "assistant",
        content: clean(tool.arguments), tool_name: toolName, tool_call_id: toolCallID,
        status: clean(tool.status) || "success", at, turn_id: turnID
      });
      if (clean(tool.result) || clean(tool.error)) {
        records.push({
          id: `${id}:result`, kind: "tool_result", role: "tool",
          content: clean(tool.result), error: clean(tool.error),
          tool_name: toolName, tool_call_id: toolCallID,
          status: clean(tool.status) || (clean(tool.error) ? "error" : "success"),
          truncated: tool.truncated === true, at, turn_id: turnID
        });
      }
      continue;
    }
    const role = clean(message.role).toLowerCase();
    if (role !== "user" && role !== "assistant") continue;
    if (!text) continue;
    records.push({
      id, kind: role, role, content: text,
      reasoning_content: reasoning, at, turn_id: turnID
    });
  }
  return records;
}

// groupSubagentTurns 按回合分组：有 turn_id 按它分，没有就以 user 行开新回合。
export function groupSubagentTurns(records = []) {
  const turns = [];
  let current = null;
  for (const record of Array.isArray(records) ? records : []) {
    const turnID = clean(record.turn_id);
    if (!current) {
      current = { id: turnID || "turn-1", records: [] };
      turns.push(current);
    } else if (turnID && current.id !== turnID) {
      current = { id: turnID, records: [] };
      turns.push(current);
    } else if (!turnID && record.kind === "user") {
      current = { id: `turn-${turns.length + 1}`, records: [] };
      turns.push(current);
    }
    current.records.push(record);
  }
  return turns;
}

// readSubagentRecovery 读**权威恢复态**那一格。
//
// SubagentSessionDetail 不带 recovery（wire 上只有 status/running），而
// live / unobserved / interrupted 的唯一判据在后端 liveness.go，经
// ConversationView 的 SessionRecordPage.recovery 摆上 wire。这里只取 recovery
// 一格、不消费它的 records——内容仍由 SubagentSessionDetail 提供，避免第二份
// 内容状态；读不到（端口未接线）就如实留空，不猜"已中断"。
async function readSubagentRecovery(invoke, nodeID, mainSessionID, node = null) {
  if (!nodeID || !mainSessionID) return "";
  try {
    const page = await invoke("ConversationView", {
      kind: "subagent", bound: false,
      session_id: nodeID, main_session_id: mainSessionID,
      team_id: "", role: clean(node?.role), work_item_id: ""
    }, 0, 1);
    return clean(page?.recovery).toLowerCase();
  } catch {
    return "";
  }
}

function firstRecordAt(records) {
  for (const record of Array.isArray(records) ? records : []) {
    const at = clean(record?.at) || clean(record?.created_at);
    if (at) return at;
  }
  return "";
}

// ── 拓扑页 ────────────────────────────────────────────────────────────

export function mount(host, ports = {}) {
  const doc = resolveDoc(host, ports.doc);
  const invoke = typeof ports.invoke === "function" ? ports.invoke : invokeBridge;
  const mountGraph = typeof ports.mountGraph === "function" ? ports.mountGraph : mountSubagentGraphCanvas;
  if (!host || !doc) return { update() {}, destroy() {} };

  const state = {
    model: null,
    activeSessionID: "",
    mainSessionID: "",
    tree: [],
    nodes: new Map(),
    selectedID: "",
    selectedNode: null,
    detail: null,
    detailNodeID: "",
    detailError: "",
    graphHandle: null,
    graphKey: "",
    graphWidth: 0
  };

  clear(host);
  const root = element(doc, "div", "panel");
  root.dataset.subagentPage = "topology";
  const head = element(doc, "header", "agent-conversation-head");
  head.appendChild(element(doc, "strong", "", "子代理"));
  const countBadge = element(doc, "span", "subagent-panel-counts", "0 个");
  head.appendChild(countBadge);
  // 回到主会话：只在视图会话是已知子会话时显示；事件沿用 SUBAGENT_OPEN_SESSION_EVENT。
  const backButton = element(doc, "button", "chip", "回到主会话");
  backButton.type = "button";
  backButton.dataset.backToMain = "";
  backButton.setAttribute?.("aria-label", "回到主会话");
  backButton.hidden = true;
  backButton.disabled = true;
  head.appendChild(backButton);
  root.appendChild(head);

  // 拓扑宿主：复用 subagent-graph.js 的 Canvas；横向只由 fit-zoom 收，
  // 不让浏览器再长出第二根横向滚动条。
  // 平移 / 缩放交互由画布自己接管（.subagent-graph-zoom-bar 按钮条 + 拖拽），
  // 这里的 fit-zoom 只是**初始视口**的 scale。
  const graphHost = element(doc, "div", "");
  graphHost.dataset.subagentGraphHost = "";
  if (graphHost.style) graphHost.style.overflowX = "hidden";
  root.appendChild(graphHost);

  const card = element(doc, "section", "subagent-panel");
  card.dataset.subagentCard = "";
  const cardHead = element(doc, "div", "subagent-panel-head");
  const cardName = element(doc, "span", "subagent-detail-id", "未选择子代理");
  const cardHint = element(doc, "span", "subagent-panel-counts", "点节点查看");
  cardHead.appendChild(cardName);
  cardHead.appendChild(cardHint);
  card.appendChild(cardHead);

  const kv = (label, initial) => {
    const row = element(doc, "div", "subagent-detail");
    row.appendChild(element(doc, "span", "subagent-panel-counts", label));
    const value = element(doc, "span", "", initial);
    row.appendChild(value);
    card.appendChild(row);
    return value;
  };
  const statusValue = kv("状态", "—");
  statusValue.dataset.subagentStatus = "";
  const roleValue = kv("角色", "—");
  const sessionValue = kv("会话", "—");
  const elapsedValue = kv("耗时", "—");

  const openButton = element(doc, "button", "chip", "查看会话");
  openButton.type = "button";
  openButton.dataset.action = "open-conversation";
  openButton.disabled = true;
  card.appendChild(openButton);
  root.appendChild(card);
  host.appendChild(root);

  const mainSessionID = () => clean(state.mainSessionID) || clean(state.activeSessionID) || clean(state.model?.snapshot?.session?.id);
  const canReturnToMain = () => clean(state.mainSessionID) !== "" && state.activeSessionID !== state.mainSessionID;
  const projectName = () => clean(state.model?.snapshot?.current_workspace?.name);
  const currentDetail = () => (state.detailNodeID === state.selectedID ? state.detail : null);

  function nodeForChat() {
    const node = state.selectedNode;
    if (!node) return null;
    return {
      nodeID: clean(node.nodeID) || clean(node.id),
      subID: subagentSessionID(node, currentDetail()),
      name: subagentName(node)
    };
  }

  function renderCard() {
    const node = state.selectedNode;
    if (!node) {
      cardName.textContent = "未选择子代理";
      cardHint.textContent = "点节点查看";
      statusValue.textContent = "—";
      roleValue.textContent = "—";
      sessionValue.textContent = "—";
      elapsedValue.textContent = "—";
      openButton.disabled = true;
      return;
    }
    const detail = currentDetail();
    cardName.textContent = subagentName(node);
    statusValue.textContent = subagentStatusText(node, detail);
    roleValue.textContent = subagentRoleText(node, detail);
    sessionValue.textContent = subagentSessionID(node, detail) || "—";
    elapsedValue.textContent = subagentElapsed(node, detail);
    cardHint.textContent = state.detailError
      ? `读取失败：${state.detailError}`
      : (detail ? "详情已读取" : "点节点查看");
    openButton.disabled = !nodeForChat()?.subID || !mainSessionID();
  }

  function renderGraph() {
    const dsl = buildSubagentGraphDSL({ agentTree: state.tree });
    const layout = dsl.mode === "empty" ? null : layoutSubagentGraph(dsl);
    const width = Number(host.clientWidth) || 0;
    const zoom = layout && width > 0 && layout.width > width
      ? Math.max(GRAPH_ZOOM_MIN, Math.min(1, width / layout.width))
      : 1;
    // 用户手动缩放/平移过的视口要跨重渲染保留（只换数据不换视角）；
    // 但几何一动（宿主变宽 / 节点增删）就放弃旧视角，回到按新宿主宽度 fit 的 zoom。
    const previous = state.graphHandle;
    const previousViewport = previous?.viewport?.() || null;
    const previousLayout = previous?.layout || null;
    const keepViewport = Boolean(previousViewport && previousLayout && layout)
      && Math.round(width) === state.graphWidth
      && previousLayout.width === layout.width
      && previousLayout.height === layout.height;
    const key = `${JSON.stringify(state.tree)}|${Math.round(width)}|${zoom.toFixed(3)}`;
    if (key === state.graphKey) return;
    state.graphKey = key;
    state.graphWidth = Math.round(width);
    previous?.destroy?.();
    state.graphHandle = null;
    clear(graphHost);
    if (!layout) {
      graphHost.appendChild(element(doc, "div", "subagent-panel-empty-note", "当前没有子代理拓扑"));
      return;
    }
    try {
      state.graphHandle = mountGraph(graphHost, dsl, {
        zoom,
        viewport: keepViewport ? previousViewport : null,
        reducedMotion: prefersReducedMotion(),
        playbackRate: 1,
        onSelectNode: payload => selectNode(payload)
      });
    } catch (error) {
      state.graphHandle = null;
      graphHost.appendChild(element(doc, "div", "subagent-panel-error-note", `拓扑不可用：${error?.message || error}`));
    }
  }

  async function loadDetail(id) {
    const node = state.nodes.get(id);
    if (!node) return;
    const sessionID = mainSessionID();
    if (!sessionID) {
      state.detailError = "没有主会话，读不到详情";
      renderCard();
      return;
    }
    try {
      const detailNodeID = clean(node.nodeID) || clean(node.id) || id;
      const [detailResult, recovery] = await Promise.all([
        invoke("SubagentSessionDetail", detailNodeID, sessionID)
          .then(value => ({ value }))
          .catch(error => ({ error })),
        readSubagentRecovery(invoke, detailNodeID, sessionID, node)
      ]);
      if (state.selectedID !== id) return;
      if (detailResult.error) throw detailResult.error;
      const detail = detailResult.value || null;
      state.detail = (detail || recovery) ? { ...(detail || {}), recovery: clean(detail?.recovery) || recovery } : null;
      state.detailNodeID = id;
      state.detailError = "";
    } catch (error) {
      if (state.selectedID !== id) return;
      state.detail = null;
      state.detailNodeID = "";
      state.detailError = error?.message || String(error);
    }
    renderCard();
  }

  // selectNode 是拓扑点击的唯一落点：只选中并更新信息卡，**不**打开页面。
  function selectNode(payload) {
    const raw = payload?.node || payload || {};
    const id = clean(raw.rawID || String(raw.id ?? "").replace(/^subagent:/, "")) || clean(raw.detailID);
    if (!id) return;
    const changed = state.selectedID !== id;
    state.selectedID = id;
    state.selectedNode = state.nodes.get(id) || findSubagentNode(state.tree, id) || raw;
    state.detail = null;
    state.detailNodeID = "";
    state.detailError = "";
    renderCard();
    if (changed && !prefersReducedMotion()) {
      animateSpring(card, "settle", [
        { opacity: 0.72, transform: "translateY(4px)" },
        { opacity: 1, transform: "translateY(0)" }
      ], { fill: "none" });
    }
    void loadDetail(id);
  }

  on(openButton, "click", () => {
    const target = nodeForChat();
    if (!target?.subID || !target.nodeID) return;
    if (dispatchOpenSession(host, {
      sessionID: target.subID,
      nodeID: target.nodeID,
      name: target.name,
      node: state.selectedNode
    })) return;
    requestPage(`chat:${target.subID}`, {
      title: `${target.name} · 会话`,
      icon: "subagents",
      mount: chatHost => mountSubagentConversation(chatHost, {
        doc,
        invoke,
        nodeID: target.nodeID,
        sessionID: mainSessionID(),
        node: state.selectedNode,
        projectName: projectName()
      })
    });
  });

  on(backButton, "click", () => {
    const mainID = clean(state.mainSessionID);
    if (!mainID || state.activeSessionID === mainID) return;
    dispatchOpenSession(host, { sessionID: mainID, nodeID: "", name: "" });
  });

  // 让位 / 窗口变化时按新宿主宽度重新 fit：只改 zoom，不改布局实现。
  let resizeObserver = null;
  let resizeTimer = 0;
  if (typeof ResizeObserver === "function") {
    resizeObserver = new ResizeObserver(() => {
      clearTimeout(resizeTimer);
      resizeTimer = setTimeout(() => {
        state.graphKey = "";
        renderGraph();
      }, 60);
    });
    resizeObserver.observe(graphHost);
  }

  function update(model) {
    const next = model || null;
    const activeID = clean(next?.snapshot?.session?.id);
    state.activeSessionID = activeID;
    const sessions = Array.isArray(next?.snapshot?.sessions) ? next.snapshot.sessions : [];
    const catalogChild = isChildSessionRow(sessions, activeID);
    // app.js 可随模型推进主会话编号（cachedParentSessionID，见 root 收尾补丁）；
    // 页面在子会话上首次挂载（刷新/重开右栏）时只有它能把「回到主会话」接回根。
    const declaredMain = clean(next?.mainSessionID);
    if (declaredMain && declaredMain !== activeID) state.mainSessionID = declaredMain;
    // 打开子代理（主对话区切到子会话）后 snapshot.session 变成子会话，驱动也只按
    // 子会话根取 execution.subagent_list 回执。子代理页必须仍展示主会话的拓扑：
    // 视图会话是已知子会话时保留上一份主模型，直到切回顶层会话再换。
    const hasKnownMain = clean(state.mainSessionID) !== "";
    const childView = hasKnownMain && Boolean(activeID) && activeID !== state.mainSessionID
      && isChildSessionView(next, activeID, state.model);
    if (!state.model || !childView) {
      state.model = next;
      if (!declaredMain || declaredMain === activeID) {
        // 目录明确说它是子会话时不能把它认成主会话（主会话编号未知，回到主会话入口不显示）。
        state.mainSessionID = catalogChild ? "" : activeID;
      }
    }
    const canBack = canReturnToMain();
    backButton.hidden = !canBack;
    backButton.disabled = !canBack;
    state.tree = subagentTreeOf(state.model);
    state.nodes = indexSubagentNodes(state.tree);
    countBadge.textContent = `${countAgentTreeSessions(state.tree)} 个`;
    if (state.selectedID) {
      const nextNode = state.nodes.get(state.selectedID) || null;
      state.selectedNode = nextNode;
      if (!nextNode) {
        state.detail = null;
        state.detailNodeID = "";
        state.detailError = "";
        state.selectedID = "";
      }
    }
    if (!state.selectedID) {
      const first = [...state.nodes.values()][0] || null;
      if (first) {
        state.selectedID = clean(first.id);
        state.selectedNode = first;
        void loadDetail(state.selectedID);
      }
    }
    renderGraph();
    renderCard();
  }

  function destroy() {
    state.graphHandle?.destroy?.();
    state.graphHandle = null;
    resizeObserver?.disconnect?.();
    resizeObserver = null;
    clearTimeout(resizeTimer);
    clear(host);
  }

  return { update, destroy };
}

// ── 会话详情子页（chat:<subID>）────────────────────────────────────────

// SUBAGENT_SURFACE_SKIN 把会话面工厂的中性骨架映射回子代理页既有词表与标记：
// 编号抬头 / 状态行 / 按轮分页 / composer。工厂代码不认识这些类名与 dataset，
// 差异只在本装配表（AGENTS §8.5）。
const SUBAGENT_SURFACE_SKIN = {
  ...DEFAULT_SURFACE_SKIN,
  root: { tag: "section", className: "agent-conversation-panel", dataset: "subagentConversationPage" },
  headClass: "agent-conversation-head",
  titleBoxClass: "agent-conversation-title",
  titleTag: "strong",
  titleClass: "",
  kind: { className: "agent-conversation-kind", text: "子代理" },
  windowClass: "agent-conversation-window",
  headGrow: false,
  chipsClass: "agent-conversation-chips",
  statusLine: { className: "subagent-detail", dataset: "subagentStatusLine", placement: "after-head" },
  streamClass: "conversation agent-conversation-stream",
  streamAriaLive: "polite",
  turnTag: "section",
  turnClass: "",
  turnDataset: "subagentTurn",
  clockClass: "subagent-panel-counts",
  clockBeforeBody: true,
  bodyClass: "",
  emptyClass: "subagent-panel-empty-note",
  errorClass: "subagent-panel-error-note",
  pager: {
    className: "subagent-detail",
    dataset: "subagentPager",
    buttonClass: "chip",
    infoClass: "subagent-panel-counts",
    infoDataset: "pageInfo",
    prevDataset: "pagePrev",
    nextDataset: "pageNext",
    totalClass: "subagent-panel-counts",
    totalDataset: "subagentTurnTotal"
  },
  formClass: "composer agent-conversation-composer",
  formDataset: "subagentChatForm",
  inputClass: "",
  inputRows: 2,
  barClass: "composer-actions",
  barGrow: false,
  attach: null,
  chip: null,
  send: {
    className: "icon-button primary-button",
    label: "发送",
    icon: "",
    iconSize: 14,
    disabled: false,
    title: "",
    ariaLabel: "发送到子代理会话"
  }
};

// mountSubagentConversation 的对外签名与返回 { update, destroy } 不变：内部改为
// “数据源（SubagentSessionDetail + 轮分组）+ conversation-surface.js”。
// 主区会话层与副页两个调用点都只认这个签名，因此 app.js 不需要改。
export function mountSubagentConversation(host, options = {}) {
  const doc = resolveDoc(host, options.doc);
  const invoke = typeof options.invoke === "function" ? options.invoke : invokeBridge;
  if (!host || !doc) return { update() {}, destroy() {} };

  const detailNodeID = clean(options.nodeID);
  const routeSessionID = clean(options.sessionID);
  let node = options.node || null;
  let projectName = clean(options.projectName);
  let detail = null;
  let loadError = "";
  let timer = 0;
  let destroyed = false;

  // 子代理页的 chip 节点由本页创建（[data-project-chip] 的唯一宿主标记在
  // page-subagent.js 上），工厂负责把它放进输入区并随 projectName 更新文案。
  const projectChip = element(doc, "span", "chip", projectName || "未选择项目");
  projectChip.dataset.projectChip = "";

  // 回到主会话入口：routeSessionID 是打开详情时捕获的主会话 ID；事件复用
  // SUBAGENT_OPEN_SESSION_EVENT（app.js 的唯一会话路由）。
  const backButton = element(doc, "button", "chip", "回到主会话");
  backButton.type = "button";
  backButton.dataset.backToMain = "";
  backButton.setAttribute?.("aria-label", "回到主会话");
  backButton.hidden = !routeSessionID;
  on(backButton, "click", () => {
    if (!routeSessionID) return;
    dispatchOpenSession(host, { sessionID: routeSessionID, nodeID: "", name: "" });
  });

  const recordsOf = () => subagentConversationRecords(detail?.conversation || []);
  const turnsOf = () => groupSubagentTurns(recordsOf());
  const recordsForPage = page => turnsOf()
    .slice(page * TURNS_PER_PAGE, (page + 1) * TURNS_PER_PAGE)
    .map(turn => ({ id: turn.id, at: firstRecordAt(turn.records), records: turn.records }));

  const surface = createConversationSurface({
    doc,
    host,
    skin: SUBAGENT_SURFACE_SKIN,
    source: {
      paged: true,
      turnsPerPage: TURNS_PER_PAGE,
      totalTurns: () => turnsOf().length,
      recordsForPage,
      messages: records => agentConversationMessages({ records }),
      renderOptions: () => ({ chat: { running: false }, phase: "idle" }),
      title: () => subagentName(node),
      projectName: () => projectName,
      window: page => {
        const turns = turnsOf();
        if (!turns.length) return "尚无记录";
        const from = page * TURNS_PER_PAGE + 1;
        const to = Math.min(turns.length, (page + 1) * TURNS_PER_PAGE);
        return `第 ${from}–${to} 轮 / 共 ${turns.length} 轮`;
      },
      statusLine: () => [
        { text: subagentStatusText(node, detail), dataset: "subagentStatus" },
        // 耗时是活体读数（运行中 bridge 侧 time.Since 现算，每 1.5s 轮询都会变）：
        // 不把它放进会话面的渲染签名，否则每次轮询都会 clear(stream) 重建整页 DOM。
        // 这里只占位（dataset 落点），真实读数由 paintElapsed 直接写 textContent。
        { text: "", className: "subagent-panel-counts", dataset: "subagentElapsed" }
      ],
      chips: () => {
        const status = subagentStatusText(node, detail);
        const chips = [{ text: status, className: "chip agent-conversation-status" }];
        const recovery = clean(detail?.recovery || node?.recovery).toLowerCase();
        if (recovery && RECOVERY_LABEL[recovery] && RECOVERY_LABEL[recovery] !== status) {
          chips.push({ text: RECOVERY_LABEL[recovery], className: `chip agent-conversation-recovery is-${recovery}` });
        }
        return chips;
      },
      loading: () => !detail && !loadError,
      loadingText: "正在读取会话记录…",
      error: () => (loadError && !detail ? `会话读取失败：${loadError}` : ""),
      emptyText: "这个子代理还没有对话记录。",
      signature: () => JSON.stringify([
        clean(detail?.status), clean(detail?.recovery), clean(detail?.elapsed),
        clean(node?.status), node?.interrupted === true, clean(node?.recovery),
        subagentName(node), projectName, loadError
      ])
    },
    input: {
      enabled: true,
      chip: projectChip,
      placeholder: () => `给 ${subagentName(node)} 发消息`,
      ariaLabel: "子代理会话输入",
      onSubmit: (text, controls) => {
        if (!text || !detailNodeID) return;
        const ref = {
          kind: "subagent", bound: false, session_id: detailNodeID,
          main_session_id: routeSessionID, team_id: "", role: "", work_item_id: ""
        };
        // 自己的输入框：发送走统一会话写面（不是子代理流式端口）。
        void invoke("ConversationChat", ref, text, 0).then(() => {
          if (destroyed) return;
          controls.clear();
          controls.note("已发出，等待刷新…", "subagent-panel-counts");
          void poll();
        }).catch(error => {
          if (destroyed) return;
          controls.note(`发送失败：${error?.message || error}`, "subagent-panel-error-note");
        });
      }
    }
  });

  // 会话面工厂 clear(host) 后只放了 root；把返回入口插到它前面（真实 DOM 用
  // insertBefore，测试替身没有该方法时 appendChild 兜底）。
  if (typeof host.insertBefore === "function") host.insertBefore(backButton, host.firstChild);
  else host.appendChild(backButton);

  function paintElapsed() {
    const span = findDatasetNode(host, "subagentElapsed");
    if (!span) return;
    const text = subagentElapsed(node, detail);
    if (span.textContent !== text) span.textContent = text;
  }

  async function poll() {
    if (destroyed || !detailNodeID) return;
    let nextDetail = null;
    let nextError = "";
    const recovery = await readSubagentRecovery(invoke, detailNodeID, routeSessionID, node);
    try {
      nextDetail = await invoke("SubagentSessionDetail", detailNodeID, routeSessionID);
    } catch (error) {
      nextError = error?.message || String(error);
    }
    if (destroyed) return;
    detail = (nextDetail || recovery) ? { ...(nextDetail || {}), recovery: clean(nextDetail?.recovery) || recovery } : null;
    loadError = nextError;
    surface.update(null);
    paintElapsed();
  }

  function update(model) {
    if (destroyed) return;
    const tree = subagentTreeOf(model);
    const next = findSubagentNode(tree, detailNodeID);
    if (next) node = next;
    const nextProject = clean(model?.snapshot?.current_workspace?.name);
    if (nextProject) projectName = nextProject;
    surface.update(model);
    paintElapsed();
  }

  function destroy() {
    if (destroyed) return;
    destroyed = true;
    if (timer) clearInterval(timer);
    timer = 0;
    surface.destroy();
  }

  surface.update(null);
  void poll();
  timer = setInterval(() => { void poll(); }, SUBAGENT_DETAIL_POLL_MS);
  // node:test 里未关闭的定时器会拖住进程；浏览器环境没有 unref，安全跳过。
  timer?.unref?.();

  return { update, destroy };
}
