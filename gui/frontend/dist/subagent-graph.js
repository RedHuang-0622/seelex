// subagent-graph.js — Subagent 与 Goal 里程碑治理的轻量 DSL + Canvas 2D 节点连线图。
//
// 生态位：工作台右侧栏的拓扑可视化面，统一覆盖两种场景：
//   1. Goal 里程碑治理（拓扑表 milestones + `agent-tree-source.js` 分组节点）：
//      每个里程碑渲染为分组容器框，框内承载归属该里程碑的 subagent 节点，
//      里程碑框之间按 depends_on 绘制带箭头的依赖连线；
//   2. 纯粹 subagent（`agent-tree-source.js` 的代理树：hub `execution.subagent_list`
//      回执 + 权威会话目录）：以固定根节点 `Seelex Main Agent` 为起点，向下展开
//      subagent 层级节点连线；条目带的里程碑按树里的里程碑节点分组。
//
// 设计纪律：
//   - 根节点固定为 `Seelex Main Agent`；全处术语统一使用 `subagent`；
//   - 状态色严格沿用甘特图（team-board-view.js 的 effStatus / milestoneEff）五态语义；
//   - 节点头像直接复用 identicon.js 的 5×5 确定性几何算法与 `--role-0..5` 色槽；
//   - DSL 构建与几何布局为纯函数（零 DOM），可被 node:test 完整覆盖；
//   - Canvas 2D 渲染支持 DPR 高分屏清晰度、悬停提示、点击打开既有详情页、缩放/适应。

import { identiconModel, ROLE_SLOT_COUNT } from "./identicon.js";
import { renderIcon, iconPreferences, subscribeIconPreferences } from "./icon-registry.js";
import { subagentAvatarSeed } from "./work-table.js";

export const MAIN_AGENT_ROOT_ID = "root:main";
export const MAIN_AGENT_ROOT_LABEL = "Seelex Main Agent";

// 甘特图状态颜色语义（与 team-board-view.js / styles.css 唯一同源）：
//   done    → --status-done    / --wi-fill-done
//   running → --status-running / --wi-fill-running
//   review  → --status-info    / --wi-fill-review
//   failed  → --status-failed  / --wi-fill-failed
//   pending → --status-idle    / --wi-fill-pending（虚线框）
//   interrupted → 沿用失败色（没跑成一族），但**图标、虚线与文案独立**：
//     中断 ≠ 失败（缺陷 D8，2026-12-11）——文案说"已中断"，图标与失败不是同一个，
//     框线是虚线（可重派的现场），一眼能与"失败"分开。
//     （前端目前只有五个状态色槽；等拿到独立的 --status-interrupted 色槽再换色。）
export const GANTT_STATUS_PALETTE = Object.freeze({
  done: Object.freeze({
    eff: "done",
    label: "完成",
    icon: "task-done",
    colorVar: "--status-done",
    fillVar: "--wi-fill-done",
    borderVar: "--border-done",
    tintVar: "--tint-done",
    fallbackColor: "#2f855a",
    fallbackFill: "#2f855a",
    fallbackBorder: "#48bb78",
    fallbackTint: "rgba(47, 133, 90, 0.12)",
    dashed: false,
  }),
  running: Object.freeze({
    eff: "running",
    label: "运行",
    icon: "play-circle",
    colorVar: "--status-running",
    fillVar: "--wi-fill-running",
    borderVar: "--border-running",
    tintVar: "--tint-running",
    fallbackColor: "#c05621",
    fallbackFill: "#dd6b20",
    fallbackBorder: "#ed8936",
    fallbackTint: "rgba(221, 107, 32, 0.12)",
    dashed: false,
  }),
  review: Object.freeze({
    eff: "review",
    label: "审查",
    icon: "info",
    colorVar: "--status-info",
    fillVar: "--wi-fill-review",
    borderVar: "--border-info",
    tintVar: "--tint-info",
    fallbackColor: "#2b6cb0",
    fallbackFill: "#3182ce",
    fallbackBorder: "#4299e1",
    fallbackTint: "rgba(49, 130, 206, 0.12)",
    dashed: false,
  }),
  failed: Object.freeze({
    eff: "failed",
    label: "失败",
    icon: "error",
    colorVar: "--status-failed",
    fillVar: "--wi-fill-failed",
    borderVar: "--border-failed",
    tintVar: "--tint-failed",
    fallbackColor: "#c53030",
    fallbackFill: "#e53e3e",
    fallbackBorder: "#f56565",
    fallbackTint: "rgba(229, 62, 62, 0.12)",
    dashed: false,
  }),
  pending: Object.freeze({
    eff: "pending",
    label: "待命",
    icon: "hourglass",
    colorVar: "--status-idle",
    fillVar: "--wi-fill-pending",
    borderVar: "--border-strong",
    tintVar: "--surface-2",
    fallbackColor: "#718096",
    fallbackFill: "#a0aec0",
    fallbackBorder: "#cbd5e0",
    fallbackTint: "rgba(113, 128, 150, 0.10)",
    dashed: true,
  }),
  interrupted: Object.freeze({
    eff: "interrupted",
    label: "已中断",
    icon: "close",
    colorVar: "--status-failed",
    fillVar: "--wi-fill-failed",
    borderVar: "--border-failed",
    tintVar: "--tint-failed",
    fallbackColor: "#c53030",
    fallbackFill: "#e53e3e",
    fallbackBorder: "#f56565",
    fallbackTint: "rgba(229, 62, 62, 0.12)",
    // 虚线：中断的现场还在，可以重派——与"失败"的实线框一眼分开。
    dashed: true,
  }),
});

const ROLE_FALLBACK = Object.freeze({
  0: "#5b6b8c",
  1: "#8a5f7a",
  2: "#3f7378",
  3: "#6b7539",
  4: "#5a5fa0",
  5: "#6b6a66",
});

// normalizeGanttStatus 将任意里程碑 / 工作项 / subagent 状态归一到甘特图状态面。
//
// 与 team-board-view.js 的 effStatus / milestoneEff **只在 interrupted 这一格不同**：
// 中断不再折成失败（缺陷 D8，2026-12-11）——"已中断"与"失败"必须能分开看，
// 否则用户分不清"这件事还留着现场、可以重派"与"这件事彻底跑砸了"。
export function normalizeGanttStatus(status, interrupted = false) {
  if (interrupted === true) return "interrupted";
  const s = String(status ?? "").trim().toLowerCase();
  if (s === "done" || s === "completed" || s === "success" || s === "skipped") return "done";
  if (s === "running" || s === "active" || s === "doing" || s === "retry" ||
      s === "worktree_creating" || s === "rebasing" || s === "merging") return "running";
  if (s === "review") return "review";
  if (s === "interrupted") return "interrupted";
  if (s === "failed" || s === "killed" || s === "error" || s === "aborted" ||
      s === "canceled" || s === "cancelled" || s === "panicked") return "failed";
  return "pending";
}

export function ganttStatusMeta(status, interrupted = false) {
  const eff = normalizeGanttStatus(status, interrupted);
  return GANTT_STATUS_PALETTE[eff] || GANTT_STATUS_PALETTE.pending;
}

function cleanText(value, fallback = "") {
  const s = String(value ?? "").trim();
  return s || fallback;
}

function stringList(value) {
  if (!Array.isArray(value)) return [];
  return value.map(item => String(item ?? "").trim()).filter(Boolean);
}

// buildSubagentGraphDSL 将代理树数据源（agent-tree-source.js 的 `agentTree`）
// 归一化为统一的轻量拓扑 DSL：
//   - schema: "seelex.subagent-graph/v1"
//   - mode: "goal" | "subagent" | "mixed" | "empty"
//   - root: 固定根节点 Seelex Main Agent
//   - groups: 里程碑容器框数组（含 dependsOn、locked、进度）
//   - groupEdges: 里程碑框之间的依赖连线
//   - nodes: 全部节点（root + 里程碑内 subagent + 独立 subagent）
//   - edges: 节点间连线（root -> subagent、父 subagent -> 子 subagent）
export function buildSubagentGraphDSL({
  agentTree = null,
  goalTitle = "",
} = {}) {
  const groups = [];
  const groupByRawID = new Map();
  const groupEdges = [];
  const nodes = [];
  const nodeByID = new Map();
  const edges = [];
  const edgeKeys = new Set();

  const addEdge = (from, to, kind = "hierarchy", label = "") => {
    if (!from || !to || from === to) return;
    const key = `${from}->${to}:${kind}`;
    if (edgeKeys.has(key)) return;
    edgeKeys.add(key);
    edges.push({ id: key, from, to, kind, label });
  };

  // 1. 根节点固定为 Seelex Main Agent
  const rootNode = {
    id: MAIN_AGENT_ROOT_ID,
    kind: "root",
    label: MAIN_AGENT_ROOT_LABEL,
    subtitle: cleanText(goalTitle),
    role: "main",
    avatarKey: MAIN_AGENT_ROOT_LABEL,
    status: "pending",
    groupID: "",
    elapsed: "",
    detailKind: null,
    detailID: "",
  };
  nodes.push(rootNode);
  nodeByID.set(rootNode.id, rootNode);

  // 2. 代理树里程碑容器框 + 里程碑依赖连线（分组与标题判据只在 agent-tree-source.js，
  //    这里只把已分好组的里程碑节点映射成组框，同一 rawID 不重复建框）。
  const agentTreeMilestones = [];
  const collectMilestones = node => {
    if (!node || typeof node !== "object") return;
    if (node.kind === "milestone" && cleanText(node.id)) agentTreeMilestones.push(node);
    for (const child of Array.isArray(node.children) ? node.children : []) collectMilestones(child);
  };
  collectMilestones(agentTree);
  const milestoneDoneMap = new Map();
  for (const ms of agentTreeMilestones) {
    const rawID = cleanText(ms.id);
    if (!rawID || milestoneDoneMap.has(rawID)) continue;
    milestoneDoneMap.set(rawID, normalizeGanttStatus(ms.status, false) === "done");
  }
  for (const ms of agentTreeMilestones) {
    const rawID = cleanText(ms.id);
    if (!rawID || groupByRawID.has(rawID)) continue;
    const dependsOn = stringList(ms.dependsOn);
    const eff = normalizeGanttStatus(ms.status, false);
    const blockedBy = dependsOn.filter(dep => milestoneDoneMap.has(dep) && !milestoneDoneMap.get(dep));
    const group = {
      id: `ms:${rawID}`,
      rawID,
      title: cleanText(ms.label, rawID),
      status: eff,
      dependsOn,
      locked: blockedBy.length > 0 && eff === "pending",
      blockedBy,
      doneCount: 0,
      totalCount: 0,
      detailKind: "milestone",
      detailID: rawID,
    };
    groups.push(group);
    groupByRawID.set(rawID, group);
  }

  for (const group of groups) {
    for (const depRawID of group.dependsOn) {
      const depGroup = groupByRawID.get(depRawID);
      if (!depGroup) continue;
      groupEdges.push({
        id: `${depGroup.id}->${group.id}:milestone-dep`,
        from: depGroup.id,
        to: group.id,
        kind: "milestone-dep",
        status: depGroup.status === "done" ? "done" : depGroup.status === "failed" ? "failed" : "pending",
      });
    }
  }

  // 3. 代理树数据源（agent-tree-source.js）：会话节点 → subagent 节点，
  //    里程碑节点 → 组框归属（分组已在数据源里判定，这里只搬运）。
  const seenSubagentIDs = new Set();
  const visitAgentNode = (raw, parentNodeID, inheritedGroupID) => {
    if (!raw || typeof raw !== "object") return;
    if (raw.kind === "milestone") {
      const groupID = `ms:${cleanText(raw.id)}`;
      for (const child of Array.isArray(raw.children) ? raw.children : []) {
        visitAgentNode(child, parentNodeID, groupID);
      }
      return;
    }
    const rawID = cleanText(raw.sessionID || raw.id);
    if (!rawID || seenSubagentIDs.has(rawID)) return;
    seenSubagentIDs.add(rawID);
    const nodeID = `subagent:${rawID}`;
    const role = cleanText(raw.role, "subagent");
    const avatarKey = subagentAvatarSeed({ role: raw.role, source_id: rawID, id: rawID }) || role;
    const status = normalizeGanttStatus(raw.status, raw.interrupted === true);
    const msRawID = cleanText(raw.milestoneID);
    const groupID = msRawID ? `ms:${msRawID}` : inheritedGroupID || "";
    const resolvedRawMS = groupID.startsWith("ms:") ? groupID.slice(3) : "";
    const group = resolvedRawMS ? groupByRawID.get(resolvedRawMS) : null;
    if (group) {
      group.totalCount += 1;
      if (status === "done") group.doneCount += 1;
    }
    const node = {
      id: nodeID,
      rawID,
      kind: "subagent",
      label: cleanText(raw.label, rawID),
      subtitle: role,
      role,
      avatarKey,
      status,
      sessionID: cleanText(raw.sessionID),
      interrupted: raw.interrupted === true,
      groupID,
      dependsOn: [],
      elapsed: cleanText(raw.elapsed),
      detailKind: "subagent",
      detailID: cleanText(raw.nodeID) || rawID,
    };
    nodes.push(node);
    nodeByID.set(nodeID, node);
    // 组内节点由组框承载，不再从根拉一条线；嵌套在父 subagent 下时始终画层级线。
    if (parentNodeID && parentNodeID !== MAIN_AGENT_ROOT_ID) addEdge(parentNodeID, nodeID, "hierarchy");
    else if (!groupID) addEdge(MAIN_AGENT_ROOT_ID, nodeID, "hierarchy");
    for (const child of Array.isArray(raw.children) ? raw.children : []) {
      visitAgentNode(child, nodeID, groupID);
    }
  };
  if (agentTree && typeof agentTree === "object") {
    for (const item of Array.isArray(agentTree.children) ? agentTree.children : []) {
      visitAgentNode(item, MAIN_AGENT_ROOT_ID, "");
    }
  }

  // 根节点连接到所有无前置依赖的根里程碑框
  for (const group of groups) {
    const hasInGraphDep = group.dependsOn.some(dep => groupByRawID.has(dep));
    if (!hasInGraphDep) {
      groupEdges.push({
        id: `${MAIN_AGENT_ROOT_ID}->${group.id}:root-milestone`,
        from: MAIN_AGENT_ROOT_ID,
        to: group.id,
        kind: "root-milestone",
        status: group.status,
      });
    }
  }

  // 汇总根节点状态（反映整体运行态势）
  const childNodes = nodes.filter(n => n.id !== MAIN_AGENT_ROOT_ID);
  const allStatuses = [...childNodes.map(n => n.status), ...groups.map(g => g.status)];
  if (allStatuses.some(s => s === "running")) rootNode.status = "running";
  else if (allStatuses.some(s => s === "failed")) rootNode.status = "failed";
  // 中断单列一格（与后端 subagentMainStatus 同一口径）：全是中断的树不许显示"待命"。
  else if (allStatuses.some(s => s === "interrupted")) rootNode.status = "interrupted";
  else if (allStatuses.some(s => s === "review")) rootNode.status = "review";
  else if (allStatuses.length > 0 && allStatuses.every(s => s === "done")) rootNode.status = "done";
  else rootNode.status = "pending";

  const hasMilestones = groups.length > 0;
  const hasStandaloneSubagents = childNodes.some(n => !n.groupID);
  const mode = !hasMilestones && childNodes.length === 0
    ? "empty"
    : hasMilestones && hasStandaloneSubagents
      ? "mixed"
      : hasMilestones
        ? "goal"
        : "subagent";

  return {
    schema: "seelex.subagent-graph/v1",
    mode,
    root: rootNode,
    groups,
    groupEdges,
    nodes,
    edges,
    counts: {
      milestones: groups.length,
      subagents: childNodes.length,
    },
  };
}

// ── 确定性层次布局（纯函数，零 DOM） ─────────────────────────────────────

const LAYOUT = Object.freeze({
  padX: 24,
  padY: 20,
  rootW: 208,
  rootH: 44,
  nodeW: 198,
  nodeH: 44,
  nodeGapX: 16,
  nodeGapY: 14,
  groupPadX: 14,
  groupPadTop: 38,
  groupPadBottom: 14,
  groupGapX: 24,
  groupGapY: 38,
  layerGapY: 42,
  maxColsPerGroup: 2,
  maxColsStandalone: 3,
});

// topologicalLayers 对里程碑框按 dependsOn 做 Kahn 拓扑分层，环依赖安全兜底不死循环。
function topologicalGroupLayers(groups) {
  const byID = new Map(groups.map(g => [g.rawID, g]));
  const indeg = new Map(groups.map(g => [g.rawID, 0]));
  const adj = new Map(groups.map(g => [g.rawID, []]));
  for (const g of groups) {
    for (const dep of g.dependsOn || []) {
      if (!byID.has(dep) || dep === g.rawID) continue;
      adj.get(dep).push(g.rawID);
      indeg.set(g.rawID, (indeg.get(g.rawID) || 0) + 1);
    }
  }
  const layerOf = new Map();
  const queue = [];
  for (const g of groups) {
    if ((indeg.get(g.rawID) || 0) === 0) {
      queue.push(g.rawID);
      layerOf.set(g.rawID, 0);
    }
  }
  const visited = new Set();
  while (queue.length > 0) {
    const id = queue.shift();
    visited.add(id);
    const cur = layerOf.get(id) || 0;
    for (const next of adj.get(id) || []) {
      layerOf.set(next, Math.max(layerOf.get(next) || 0, cur + 1));
      const rem = (indeg.get(next) || 1) - 1;
      indeg.set(next, rem);
      if (rem === 0) queue.push(next);
    }
  }
  // 环或不可达兜底
  const maxL = Math.max(0, ...layerOf.values());
  for (const g of groups) {
    if (!visited.has(g.rawID)) layerOf.set(g.rawID, maxL + 1);
  }
  const layers = [];
  for (const g of groups) {
    const l = layerOf.get(g.rawID) || 0;
    while (layers.length <= l) layers.push([]);
    layers[l].push(g);
  }
  return layers;
}

// topologicalNodeLayers 对同一里程碑内的 workitem 按 dependsOn 做时间线分层：
// 无依赖/同层并发的 workitem 水平并排，有先后依赖的 workitem 垂直分层（被依赖者在上方）。
function topologicalNodeLayers(members) {
  if (!Array.isArray(members) || members.length === 0) return [];
  const byRawID = new Map(members.map(n => [n.rawID, n]));
  const indeg = new Map(members.map(n => [n.rawID, 0]));
  const adj = new Map(members.map(n => [n.rawID, []]));
  for (const n of members) {
    for (const dep of n.dependsOn || []) {
      if (!byRawID.has(dep) || dep === n.rawID) continue;
      adj.get(dep).push(n.rawID);
      indeg.set(n.rawID, (indeg.get(n.rawID) || 0) + 1);
    }
  }
  const layerOf = new Map();
  const queue = [];
  for (const n of members) {
    if ((indeg.get(n.rawID) || 0) === 0) {
      queue.push(n.rawID);
      layerOf.set(n.rawID, 0);
    }
  }
  const visited = new Set();
  while (queue.length > 0) {
    const id = queue.shift();
    visited.add(id);
    const cur = layerOf.get(id) || 0;
    for (const next of adj.get(id) || []) {
      layerOf.set(next, Math.max(layerOf.get(next) || 0, cur + 1));
      const rem = (indeg.get(next) || 1) - 1;
      indeg.set(next, rem);
      if (rem === 0) queue.push(next);
    }
  }
  const maxL = Math.max(0, ...layerOf.values());
  for (const n of members) {
    if (!visited.has(n.rawID)) layerOf.set(n.rawID, maxL + 1);
  }
  const layers = [];
  for (const n of members) {
    const l = layerOf.get(n.rawID) || 0;
    while (layers.length <= l) layers.push([]);
    layers[l].push(n);
  }
  return layers;
}

// layoutSubagentGraph 计算所有节点、里程碑容器框与连线的确定性几何坐标：
//   - 垂直轴 = 时间线（先后依赖，从上到下）
//   - 水平轴 = 并发工作（同时间线高度从左到右并排）
// 里程碑、独立 subagent 与里程碑内部 workitem 均严格遵守同一二维时间线坐标系。
export function layoutSubagentGraph(dsl) {
  if (!dsl || dsl.mode === "empty") {
    return { width: 320, height: 120, nodes: [], groups: [], edges: [], groupEdges: [] };
  }

  const nodeLayouts = new Map();
  const groupLayouts = new Map();

  // 分离里程碑成员与独立 subagent
  const groupMembers = new Map(dsl.groups.map(g => [g.id, []]));
  const standaloneNodes = [];
  for (const node of dsl.nodes) {
    if (node.id === MAIN_AGENT_ROOT_ID) continue;
    if (node.groupID && groupMembers.has(node.groupID)) {
      groupMembers.get(node.groupID).push(node);
    } else {
      standaloneNodes.push(node);
    }
  }

  // 1. 测算每个里程碑框内部时间线分层尺寸（同层并发水平并排，依赖项垂直排在下方）
  const groupBoxSize = new Map();
  for (const group of dsl.groups) {
    const members = groupMembers.get(group.id) || [];
    const memberLayers = topologicalNodeLayers(members);
    const layerRows = [];
    let maxRowW = 0;
    for (const layer of memberLayers) {
      const cols = Math.max(1, Math.min(LAYOUT.maxColsPerGroup, layer.length));
      for (let i = 0; i < layer.length; i += cols) {
        const rowNodes = layer.slice(i, i + cols);
        const rw = rowNodes.length * LAYOUT.nodeW + (rowNodes.length - 1) * LAYOUT.nodeGapX;
        if (rw > maxRowW) maxRowW = rw;
        layerRows.push(rowNodes);
      }
    }
    const innerH = layerRows.length > 0
      ? layerRows.length * LAYOUT.nodeH + (layerRows.length - 1) * (LAYOUT.nodeGapY + 8)
      : 32;
    const w = Math.max(220, maxRowW + LAYOUT.groupPadX * 2);
    const h = LAYOUT.groupPadTop + innerH + LAYOUT.groupPadBottom;
    groupBoxSize.set(group.id, { w, h, layerRows, members });
  }

  // 2. 里程碑按依赖拓扑分层（时间线层 L = 0, 1, 2...）
  const groupLayers = topologicalGroupLayers(dsl.groups);

  // 3. 独立 subagent 按层级深度分层（与里程碑共享同一时间线层 L = 0, 1, 2...）
  const childrenOf = new Map();
  for (const edge of dsl.edges) {
    if (edge.kind !== "hierarchy") continue;
    if (!childrenOf.has(edge.from)) childrenOf.set(edge.from, []);
    childrenOf.get(edge.from).push(edge.to);
  }
  const standaloneByID = new Map(standaloneNodes.map(n => [n.id, n]));
  const subLayers = [];
  const placedSub = new Set();
  const bfsQueue = [];
  for (const childID of childrenOf.get(MAIN_AGENT_ROOT_ID) || []) {
    if (standaloneByID.has(childID)) bfsQueue.push([childID, 0]);
  }
  for (const n of standaloneNodes) {
    if (!bfsQueue.some(([id]) => id === n.id)) {
      const hasParent = dsl.edges.some(e => e.kind === "hierarchy" && e.to === n.id && standaloneByID.has(e.from));
      if (!hasParent) bfsQueue.push([n.id, 0]);
    }
  }
  while (bfsQueue.length > 0) {
    const [id, depth] = bfsQueue.shift();
    if (placedSub.has(id)) continue;
    placedSub.add(id);
    while (subLayers.length <= depth) subLayers.push([]);
    subLayers[depth].push(standaloneByID.get(id));
    for (const nextID of childrenOf.get(id) || []) {
      if (standaloneByID.has(nextID) && !placedSub.has(nextID)) {
        bfsQueue.push([nextID, depth + 1]);
      }
    }
  }

  // 4. 合并同一时间线层上的里程碑与并发独立 subagent（同层水平并排）
  const totalTimelineLayers = Math.max(groupLayers.length, subLayers.length);
  const combinedLayers = [];
  const combinedWidths = [];
  for (let li = 0; li < totalTimelineLayers; li += 1) {
    const gItems = (groupLayers[li] || []).map(group => {
      const sz = groupBoxSize.get(group.id);
      return { kind: "group", group, w: sz.w, h: sz.h, layerRows: sz.layerRows };
    });
    const sItems = (subLayers[li] || []).map(node => ({
      kind: "node", node, w: LAYOUT.nodeW, h: LAYOUT.nodeH,
    }));
    const items = [...gItems, ...sItems];
    const rowW = items.reduce((sum, it, idx) => sum + it.w + (idx > 0 ? LAYOUT.groupGapX : 0), 0);
    combinedLayers.push(items);
    combinedWidths.push(rowW);
  }

  const contentW = Math.max(LAYOUT.rootW, ...combinedWidths, 280);
  const totalW = contentW + LAYOUT.padX * 2;

  // 放置根节点 Seelex Main Agent（顶部居中）
  let cursorY = LAYOUT.padY;
  nodeLayouts.set(MAIN_AGENT_ROOT_ID, {
    node: dsl.root,
    x: Math.round((totalW - LAYOUT.rootW) / 2),
    y: cursorY,
    w: LAYOUT.rootW,
    h: LAYOUT.rootH,
  });
  cursorY += LAYOUT.rootH + LAYOUT.layerGapY;

  // 按时间线层从上到下放置；同层内的并发里程碑与并发 subagent 水平居中对齐
  for (let li = 0; li < combinedLayers.length; li += 1) {
    const items = combinedLayers[li];
    if (items.length === 0) continue;
    const rowW = combinedWidths[li];
    let x = Math.round((totalW - rowW) / 2);
    let maxH = 0;
    for (const item of items) {
      if (item.kind === "group") {
        const { group, w, h, layerRows } = item;
        groupLayouts.set(group.id, { group, x, y: cursorY, w, h });
        let innerY = cursorY + LAYOUT.groupPadTop;
        for (const rowNodes of layerRows) {
          const innerRowW = rowNodes.length * LAYOUT.nodeW + (rowNodes.length - 1) * LAYOUT.nodeGapX;
          let nx = x + Math.round((w - innerRowW) / 2);
          for (const member of rowNodes) {
            nodeLayouts.set(member.id, { node: member, x: nx, y: innerY, w: LAYOUT.nodeW, h: LAYOUT.nodeH });
            nx += LAYOUT.nodeW + LAYOUT.nodeGapX;
          }
          innerY += LAYOUT.nodeH + LAYOUT.nodeGapY + 8;
        }
        if (h > maxH) maxH = h;
      } else {
        // 并发独立 subagent 与同层里程碑顶部基线对齐（向下对齐时间线起点）
        const ny = cursorY + (items.some(it => it.kind === "group") ? LAYOUT.groupPadTop : 0);
        nodeLayouts.set(item.node.id, { node: item.node, x, y: ny, w: item.w, h: item.h });
        const bottomOffset = (ny - cursorY) + item.h;
        if (bottomOffset > maxH) maxH = bottomOffset;
      }
      x += item.w + LAYOUT.groupGapX;
    }
    cursorY += maxH + LAYOUT.groupGapY;
  }

  const totalH = Math.max(140, cursorY - LAYOUT.groupGapY + LAYOUT.padY + 12);

  return {
    width: totalW,
    height: totalH,
    nodes: [...nodeLayouts.values()],
    groups: [...groupLayouts.values()],
    nodeByID: nodeLayouts,
    groupByID: groupLayouts,
    edges: dsl.edges,
    groupEdges: dsl.groupEdges,
  };
}

// ── Canvas 2D 渲染器（高分屏 DPR + 主题 Token + 头像 + 悬停/点击交互） ────

export function readThemePalette() {
  const doc = globalThis.document;
  const style = doc && typeof globalThis.getComputedStyle === "function"
    ? globalThis.getComputedStyle(doc.documentElement)
    : null;
  const css = (name, fallback) => {
    const val = style?.getPropertyValue?.(name)?.trim();
    return val || fallback;
  };
  const statuses = {};
  for (const [key, meta] of Object.entries(GANTT_STATUS_PALETTE)) {
    statuses[key] = {
      ...meta,
      color: css(meta.colorVar, meta.fallbackColor),
      fill: css(meta.fillVar, meta.fallbackFill),
      border: css(meta.borderVar, meta.fallbackBorder),
      tint: css(meta.tintVar, meta.fallbackTint),
    };
  }
  const roles = [];
  for (let i = 0; i < ROLE_SLOT_COUNT; i += 1) {
    roles.push(css(`--role-${i}`, ROLE_FALLBACK[i]));
  }
  return {
    bg: css("--surface", "#ffffff"),
    surface2: css("--surface-2", "#f6f7f9"),
    panel: css("--panel", "#ffffff"),
    border: css("--border", "#e2e5ea"),
    borderStrong: css("--border-strong", "#cbd2dc"),
    text: css("--text", "#1e2430"),
    textStrong: css("--text-strong", "#11161f"),
    muted: css("--muted", "#526072"),
    faint: css("--faint", "#7b8794"),
    accent: css("--accent", "#2563eb"),
    fontUI: css("--font-ui", "system-ui, -apple-system, sans-serif"),
    fontMono: css("--font-mono", "ui-monospace, monospace"),
    statuses,
    roles,
  };
}

export function roundRectPath(ctx, x, y, w, h, r) {
  const radius = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + radius, y);
  ctx.arcTo(x + w, y, x + w, y + h, radius);
  ctx.arcTo(x + w, y + h, x, y + h, radius);
  ctx.arcTo(x, y + h, x, y, radius);
  ctx.arcTo(x, y, x + w, y, radius);
  ctx.closePath();
}

export function truncateCanvasText(ctx, text, maxWidth) {
  const str = String(text ?? "");
  if (!str || maxWidth <= 8) return "";
  if (ctx.measureText(str).width <= maxWidth) return str;
  let lo = 0;
  let hi = str.length;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (ctx.measureText(`${str.slice(0, mid)}…`).width <= maxWidth) lo = mid;
    else hi = mid - 1;
  }
  return lo > 0 ? `${str.slice(0, lo)}…` : "…";
}

// drawRoleAvatarOnCanvas 直接复用 identicon.js 的 5×5 模型在 Canvas 2D 上绘制角色头像。
export function drawRoleAvatarOnCanvas(ctx, roleKey, x, y, size, palette, isRoot = false) {
  const key = cleanText(roleKey, isRoot ? MAIN_AGENT_ROOT_LABEL : "subagent");
  ctx.save();
  roundRectPath(ctx, x, y, size, size, 6);
  ctx.clip();
  try {
    const model = identiconModel("agent", key);
    const fg = palette.roles[model.roleSlot % palette.roles.length] || ROLE_FALLBACK[0];
    const plate = palette.roles[model.plateSlot % palette.roles.length] || ROLE_FALLBACK[0];
    ctx.fillStyle = palette.surface2;
    ctx.fillRect(x, y, size, size);
    ctx.globalAlpha = 0.16;
    ctx.fillStyle = plate;
    ctx.fillRect(x, y, size, size);
    ctx.globalAlpha = 1;
    ctx.fillStyle = fg;
    const cell = size / 5;
    for (let row = 0; row < 5; row += 1) {
      for (let col = 0; col < 5; col += 1) {
        if (!model.cells[row][col]) continue;
        const cx = x + col * cell;
        const cy = y + row * cell;
        const pad = cell * 0.1;
        const side = cell * 0.8;
        if (model.shape === "circle") {
          ctx.beginPath();
          ctx.arc(cx + cell / 2, cy + cell / 2, cell * 0.38, 0, Math.PI * 2);
          ctx.fill();
        } else if (model.shape === "diamond") {
          ctx.beginPath();
          ctx.moveTo(cx + cell / 2, cy + pad);
          ctx.lineTo(cx + cell - pad, cy + cell / 2);
          ctx.lineTo(cx + cell / 2, cy + cell - pad);
          ctx.lineTo(cx + pad, cy + cell / 2);
          ctx.closePath();
          ctx.fill();
        } else {
          ctx.fillRect(cx + pad, cy + pad, side, side);
        }
      }
    }
  } catch {
    // 兜底简洁首字母徽章
    ctx.fillStyle = palette.surface2;
    ctx.fillRect(x, y, size, size);
    ctx.fillStyle = palette.textStrong;
    ctx.font = `600 ${Math.round(size * 0.5)}px ${palette.fontMono}`;
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillText(key.slice(0, 1).toUpperCase(), x + size / 2, y + size / 2 + 0.5);
  }
  ctx.restore();
  // 细描边
  roundRectPath(ctx, x, y, size, size, 6);
  ctx.strokeStyle = palette.border;
  ctx.lineWidth = 1;
  ctx.stroke();
}

// ── Canvas 动效 Token 与状态迁移 Diff（ui-polish 集中时序表） ──────────────
//
// 动效人格（Precision Dispatch Console）：
//   - 克制、确定性、无弹跳、绝不 scale(0) 弹出；
//   - 仅在存在一次性状态迁移或活跃 running/review 节点时驱动 rAF，收口后零空转；
//   - prefers-reduced-motion: reduce 下所有一次性迁移立即落定，仅保留语义色与静态徽标。
export const SUBAGENT_GRAPH_MOTION = Object.freeze({
  spawnMs: 280,           // subagent 新增入场（0.94 -> 1.0 + 6px 落位 + 入边绘制）
  workitemAssignMs: 520,  // 添加 workitem 到 subagent（派发光球沿曲线飞入 + 落位光环）
  startWorkMs: 360,       // 开始工作点火（左侧状态条扫入 + 描边实化）
  awaitReviewMs: 650,     // 做好工作等待审查（双环静谧信标脉冲）
  finishDoneMs: 420,      // 结束工作·完成（翡翠绿扫光封缄 + ✓ 徽标落定）
  finishFailedMs: 320,    // 结束工作·失败/中断（克制绛红描边高亮 + × 徽标）
  runningFlowCycleMs: 2000,   // 运行中入边能量脉冲周期
  avatarBreathCycleMs: 2200,  // 运行中角色头像呼吸环周期
  reviewBeaconCycleMs: 2600,  // 等待审查微光呼吸周期
});

export function easeOutCubic(t) {
  const x = Math.max(0, Math.min(1, t));
  return 1 - Math.pow(1 - x, 3);
}

function easeOutQuart(t) {
  const x = Math.max(0, Math.min(1, t));
  return 1 - Math.pow(1 - x, 4);
}

function easeInOutSine(t) {
  const x = Math.max(0, Math.min(1, t));
  return -(Math.cos(Math.PI * x) - 1) / 2;
}

// cubicPoint / cubicTangent 在三次贝塞尔曲线上按 t ∈ [0, 1] 取点与切线。
function cubicPoint(p0, p1, p2, p3, t) {
  const mt = 1 - t;
  const mt2 = mt * mt;
  const t2 = t * t;
  return {
    x: mt2 * mt * p0.x + 3 * mt2 * t * p1.x + 3 * mt * t2 * p2.x + t2 * t * p3.x,
    y: mt2 * mt * p0.y + 3 * mt2 * t * p1.y + 3 * mt * t2 * p2.y + t2 * t * p3.y,
  };
}

function bezierFor(x1, y1, x2, y2, detourX = null, horizontal = false) {
  if (horizontal) {
    const dx = Math.max(12, Math.abs(x2 - x1) * 0.45);
    const dir = x2 >= x1 ? 1 : -1;
    return {
      p0: { x: x1, y: y1 },
      p1: { x: x1 + dx * dir, y: y1 },
      p2: { x: x2 - dx * dir, y: y2 },
      p3: { x: x2 - 5 * dir, y: y2 },
      end: { x: x2, y: y2 },
    };
  }
  if (typeof detourX === "number") {
    return {
      p0: { x: x1, y: y1 },
      p1: { x: detourX, y: y1 + Math.max(28, (y2 - y1) * 0.18) },
      p2: { x: detourX, y: y2 - Math.max(28, (y2 - y1) * 0.22) },
      p3: { x: x2, y: y2 - 5 },
      end: { x: x2, y: y2 },
    };
  }
  const dy = Math.max(24, Math.abs(y2 - y1) * 0.48);
  return {
    p0: { x: x1, y: y1 },
    p1: { x: x1, y: y1 + dy },
    p2: { x: x2, y: y2 - dy },
    p3: { x: x2, y: y2 - 5 },
    end: { x: x2, y: y2 },
  };
}

// diffSubagentGraphTransitions 对比前后两帧布局，派生语义级一次性动效事件（纯函数）。
// 返回：{ transitions: Array<{ kind, nodeID, fromID, startedAt, durationMs }>, nextSnapshot: Map }
export function diffSubagentGraphTransitions(prevSnapshot, nextLayout, now = 0) {
  const nextSnapshot = new Map();
  const transitions = [];
  if (!nextLayout || !Array.isArray(nextLayout.nodes)) {
    return { transitions, nextSnapshot };
  }

  const incomingFrom = new Map();
  for (const edge of nextLayout.edges || []) {
    if (!incomingFrom.has(edge.to)) incomingFrom.set(edge.to, edge.from);
  }

  const hasPrev = prevSnapshot instanceof Map && prevSnapshot.size > 0;

  for (const item of nextLayout.nodes) {
    const node = item.node;
    if (!node) continue;
    nextSnapshot.set(node.id, {
      status: node.status,
      label: node.label,
      groupID: node.groupID || "",
      detailKind: node.detailKind || "",
    });
    if (node.kind === "root" || !hasPrev) continue;

    const prev = prevSnapshot.get(node.id);
    const fromID = incomingFrom.get(node.id) || (node.groupID ? node.groupID : MAIN_AGENT_ROOT_ID);

    if (!prev) {
      // 新增节点：workitem 归属里程碑/subagent 时播放派发光球 + 节点入场；纯 subagent 播放入场。
      transitions.push({
        kind: "spawn",
        nodeID: node.id,
        fromID,
        startedAt: now,
        durationMs: SUBAGENT_GRAPH_MOTION.spawnMs,
      });
      if (node.groupID) {
        transitions.push({
          kind: "workitem-assign",
          nodeID: node.id,
          fromID,
          startedAt: now + 40,
          durationMs: SUBAGENT_GRAPH_MOTION.workitemAssignMs,
        });
      }
      if (node.status === "running") {
        transitions.push({
          kind: "start-work",
          nodeID: node.id,
          fromID,
          startedAt: now + 120,
          durationMs: SUBAGENT_GRAPH_MOTION.startWorkMs,
        });
      }
      continue;
    }

    // 已有节点：切换归属里程碑 → 派发光球
    if (node.groupID && prev.groupID !== (node.groupID || "")) {
      transitions.push({
        kind: "workitem-assign",
        nodeID: node.id,
        fromID,
        startedAt: now,
        durationMs: SUBAGENT_GRAPH_MOTION.workitemAssignMs,
      });
    }

    // 状态跃迁：pending/review/failed -> running（开始工作）
    if (prev.status !== "running" && node.status === "running") {
      transitions.push({
        kind: "start-work",
        nodeID: node.id,
        fromID,
        startedAt: now,
        durationMs: SUBAGENT_GRAPH_MOTION.startWorkMs,
      });
    }
    // 状态跃迁：running/pending -> review（做好工作等待审查）
    else if (prev.status !== "review" && node.status === "review") {
      transitions.push({
        kind: "await-review",
        nodeID: node.id,
        fromID,
        startedAt: now,
        durationMs: SUBAGENT_GRAPH_MOTION.awaitReviewMs,
      });
    }
    // 状态跃迁：-> done（结束该子代理工作·完成）
    else if (prev.status !== "done" && node.status === "done") {
      transitions.push({
        kind: "finish-done",
        nodeID: node.id,
        fromID,
        startedAt: now,
        durationMs: SUBAGENT_GRAPH_MOTION.finishDoneMs,
      });
    }
    // 状态跃迁：-> failed（结束该子代理工作·失败/中断）
    else if (prev.status !== "failed" && node.status === "failed") {
      transitions.push({
        kind: "finish-failed",
        nodeID: node.id,
        fromID,
        startedAt: now,
        durationMs: SUBAGENT_GRAPH_MOTION.finishFailedMs,
      });
    }
  }

  return { transitions, nextSnapshot };
}

// drawArrowHead 是连线箭头的唯一画法（Subagent 曲线与 Dot 放射连线共用）：
// 给定端点/方向/颜色/尺寸，画一枚实心三角箭头；alpha 为 null 时沿用当前 globalAlpha。
export function drawArrowHead(ctx, x, y, angle, color, size = 6, alpha = null) {
  ctx.save();
  if (alpha !== null) ctx.globalAlpha = alpha;
  ctx.fillStyle = color;
  ctx.beginPath();
  ctx.moveTo(x, y);
  ctx.lineTo(x - size * Math.cos(angle - Math.PI / 6), y - size * Math.sin(angle - Math.PI / 6));
  ctx.lineTo(x - size * Math.cos(angle + Math.PI / 6), y - size * Math.sin(angle + Math.PI / 6));
  ctx.closePath();
  ctx.fill();
  ctx.restore();
}

function drawCurvedArrow(ctx, x1, y1, x2, y2, color, dashed = false, options = {}) {
  const { reveal = 1, lineWidth = 1.5, alpha = 1, flowProgress = null, packetProgress = null, packetColor = color, detourX = null, horizontal = false } = options;
  const curve = bezierFor(x1, y1, x2, y2, detourX, horizontal);
  const clampedReveal = Math.max(0, Math.min(1, reveal));
  if (clampedReveal <= 0.01) return;

  ctx.save();
  ctx.globalAlpha = alpha;
  ctx.strokeStyle = color;
  ctx.lineWidth = lineWidth;
  if (dashed) ctx.setLineDash([4, 3]);

  if (clampedReveal >= 0.995) {
    ctx.beginPath();
    ctx.moveTo(curve.p0.x, curve.p0.y);
    ctx.bezierCurveTo(curve.p1.x, curve.p1.y, curve.p2.x, curve.p2.y, curve.p3.x, curve.p3.y);
    ctx.stroke();
  } else {
    // 渐进绘制曲线（用于 subagent 新增入场）
    const steps = 20;
    ctx.beginPath();
    ctx.moveTo(curve.p0.x, curve.p0.y);
    for (let i = 1; i <= steps; i += 1) {
      const pt = cubicPoint(curve.p0, curve.p1, curve.p2, curve.p3, (i / steps) * clampedReveal);
      ctx.lineTo(pt.x, pt.y);
    }
    ctx.stroke();
  }
  ctx.setLineDash([]);

  // 箭头在曲线展开至 70% 以上时淡入
  if (clampedReveal >= 0.7) {
    const tipAlpha = Math.min(1, (clampedReveal - 0.7) / 0.3) * alpha;
    const angle = Math.atan2(curve.end.y - curve.p2.y, curve.end.x - curve.p2.x);
    drawArrowHead(ctx, curve.end.x, curve.end.y, angle, color, 6, tipAlpha);
  }

  // 运行中持续流动的细微能量脉冲点
  if (flowProgress !== null && clampedReveal >= 0.98) {
    const ft = flowProgress % 1;
    const pt = cubicPoint(curve.p0, curve.p1, curve.p2, curve.p3, ft);
    const fadeEdge = Math.sin(ft * Math.PI);
    ctx.globalAlpha = 0.85 * fadeEdge;
    ctx.fillStyle = color;
    ctx.beginPath();
    ctx.arc(pt.x, pt.y, 2.7, 0, Math.PI * 2);
    ctx.fill();
    ctx.globalAlpha = 0.25 * fadeEdge;
    ctx.beginPath();
    ctx.arc(pt.x, pt.y, 6, 0, Math.PI * 2);
    ctx.fill();
  }

  // WorkItem 派发到 Subagent 的一次性光球尾迹
  if (packetProgress !== null && packetProgress > 0 && packetProgress < 1) {
    const t = easeOutCubic(packetProgress);
    const pt = cubicPoint(curve.p0, curve.p1, curve.p2, curve.p3, t);
    const tail = cubicPoint(curve.p0, curve.p1, curve.p2, curve.p3, Math.max(0, t - 0.14));
    const grad = ctx.createLinearGradient(tail.x, tail.y, pt.x, pt.y);
    grad.addColorStop(0, "rgba(255,255,255,0)");
    grad.addColorStop(1, packetColor);
    ctx.globalAlpha = 0.95;
    ctx.strokeStyle = grad;
    ctx.lineWidth = 3.2;
    ctx.lineCap = "round";
    ctx.beginPath();
    ctx.moveTo(tail.x, tail.y);
    ctx.lineTo(pt.x, pt.y);
    ctx.stroke();

    ctx.fillStyle = packetColor;
    ctx.beginPath();
    ctx.arc(pt.x, pt.y, 4.2, 0, Math.PI * 2);
    ctx.fill();
    ctx.globalAlpha = 0.28;
    ctx.beginPath();
    ctx.arc(pt.x, pt.y, 9.5, 0, Math.PI * 2);
    ctx.fill();
  }

  ctx.restore();
}

// 极克制微弹（无明显 overshoot，仅 1.03 落位感）
function easeOutBackSubtle(t) {
  const x = Math.max(0, Math.min(1, t));
  if (x >= 1) return 1;
  const c1 = 0.65;
  const c3 = c1 + 1;
  return 1 + c3 * Math.pow(x - 1, 3) + c1 * Math.pow(x - 1, 2);
}

// ── icon-registry.js Canvas 桥（支持 Google Material Symbols / 内置原版 / 自定义替换，零表情包）──
const canvasIconCache = new Map();

function iconPreferencesKey() {
  try {
    const prefs = iconPreferences();
    return `${prefs?.set || "builtin"}|${JSON.stringify(prefs?.overrides || {})}`;
  } catch {
    return "builtin";
  }
}

export function drawRegistryIconOnCanvas(ctx, name, x, y, size, color, onReady = null) {
  if (typeof globalThis.Image !== "function") return false;
  const cacheKey = `${iconPreferencesKey()}|${name}|${size}|${color}`;
  let entry = canvasIconCache.get(cacheKey);
  if (!entry) {
    let svg = renderIcon(name, size);
    if (!svg || !svg.includes("<svg")) return false;
    if (!svg.includes("xmlns=")) {
      svg = svg.replace("<svg", '<svg xmlns="http://www.w3.org/2000/svg"');
    }
    svg = svg.replaceAll("currentColor", color);
    const img = new globalThis.Image();
    entry = { img, loaded: false, failed: false };
    canvasIconCache.set(cacheKey, entry);
    img.onload = () => {
      entry.loaded = true;
      onReady?.();
    };
    img.onerror = () => {
      entry.failed = true;
    };
    img.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
  }
  if (entry.loaded && !entry.failed) {
    ctx.drawImage(entry.img, x, y, size, size);
    return true;
  }
  return false;
}

export function detectReducedMotion(override) {
  if (typeof override === "boolean") return override;
  try {
    return Boolean(globalThis.window?.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches);
  } catch {
    return false;
  }
}

// ── 视口（拖拽平移 + 缩放）：画布绘制与命中测试共用的唯一变换状态 ──────────
//
// 变换约定（内容坐标 g → 画布局部 CSS 像素 v）： v = g * scale + (tx, ty)。
//   · 正向变换只在 paint() 里经 ctx.setTransform 落地一次；
//   · 逆向变换只由 graphViewportInverse / graphViewportPoint 提供——命中测试、按钮缩放的
//     锚点、Ctrl+滚轮缩放全部走它，不在第二处各算一遍；
//   · 默认视口是恒等（scale=1, tx=0, ty=0）：`zoom` 入参退化成"初始 scale"，没有交互过的
//     画布与旧版本逐像素一致。

// 缩放上下限（原先内联在 mount 里的 0.6 / 1.6）：全仓唯一来源，
// page-subagent 的 fit-zoom 与视口按钮都读这两格。
export const GRAPH_ZOOM_MIN = 0.6;
export const GRAPH_ZOOM_MAX = 1.6;
// 按钮条每次点击的缩放倍率
export const GRAPH_ZOOM_STEP = 1.25;
// 画布视口的最大高度（CSS px）：超过这条线画布自己成为可拖拽的窗口，不再无限长高
export const GRAPH_VIEWPORT_MAX_HEIGHT = 480;

export function clampGraphZoom(value) {
  const n = Number(value) || 1;
  return Math.max(GRAPH_ZOOM_MIN, Math.min(GRAPH_ZOOM_MAX, n));
}

function normalizeGraphViewport(view) {
  const raw = view && typeof view === "object" ? view : {};
  return {
    scale: clampGraphZoom(raw.scale ?? raw.zoom),
    tx: Number(raw.tx) || 0,
    ty: Number(raw.ty) || 0,
  };
}

// 视口盒子尺寸：既接受 { width, height } 的纯盒子，也接受 DOM 宿主（clientWidth/clientHeight）。
function graphViewportBoxDims(box) {
  const width = Number(box?.width ?? box?.clientWidth) || 0;
  const height = Number(box?.height ?? box?.clientHeight) || 0;
  return { width: Math.max(0, width), height: Math.max(0, height) };
}

// createGraphViewport 建一个视口状态；默认恒等（scale=1, tx=0, ty=0）。
export function createGraphViewport(initial = {}) {
  return normalizeGraphViewport(initial);
}

// resetGraphViewport 复位到恒等视口（「复位 100%」按钮的落点）。
export function resetGraphViewport() {
  return { scale: 1, tx: 0, ty: 0 };
}

// panGraphViewport 平移累加（纯函数，不做夹取；夹取交给 clampGraphViewport）。
export function panGraphViewport(view, dx, dy) {
  const v = normalizeGraphViewport(view);
  return { scale: v.scale, tx: v.tx + (Number(dx) || 0), ty: v.ty + (Number(dy) || 0) };
}

// zoomGraphViewport 以 anchor（画布局部 CSS 像素）为锚点缩放。
// 不变量：锚点下的内容坐标在缩放前后映射回同一点——
//   tx' = ax - (ax - tx) * (scale'/scale)  ⟹  (ax - tx') / scale' === (ax - tx) / scale
export function zoomGraphViewport(view, factor, anchor = null) {
  const v = normalizeGraphViewport(view);
  const nextScale = clampGraphZoom(v.scale * (Number(factor) || 1));
  const ratio = nextScale / v.scale;
  const ax = Number(anchor?.x) || 0;
  const ay = Number(anchor?.y) || 0;
  return {
    scale: nextScale,
    tx: ax - (ax - v.tx) * ratio,
    ty: ay - (ay - v.ty) * ratio,
  };
}

// clampGraphViewport 把平移夹在「内容仍留在视口里」的范围：
//   · 内容比视口大 → tx ∈ [视口 - 内容, 0]（两端对齐，不露出图纸外的空洞）
//   · 内容比视口小 → tx ∈ [0, 视口 - 内容]（左对齐到右对齐之间，含居中，恒等 0 合法）
export function clampGraphViewport(view, content, box) {
  const v = normalizeGraphViewport(view);
  const contentW = (Number(content?.width) || 0) * v.scale;
  const contentH = (Number(content?.height) || 0) * v.scale;
  const { width: boxW, height: boxH } = graphViewportBoxDims(box);
  const clampAxis = (offset, contentExtent, boxExtent) => {
    if (!(contentExtent > 0) || !(boxExtent > 0)) return offset;
    const slack = boxExtent - contentExtent;
    return Math.max(Math.min(0, slack), Math.min(Math.max(0, slack), offset));
  };
  return {
    scale: v.scale,
    tx: clampAxis(v.tx, contentW, boxW),
    ty: clampAxis(v.ty, contentH, boxH),
  };
}

// fitGraphViewport 把整张图收进可视区并居中（「适应画布」按钮的落点）。
// content 是未缩放的布局尺寸；不放大超过 100%（小图不会被放大成巨型图）。
export function fitGraphViewport(view, content, box) {
  const v = normalizeGraphViewport(view);
  const contentW = Number(content?.width) || 0;
  const contentH = Number(content?.height) || 0;
  const { width: boxW, height: boxH } = graphViewportBoxDims(box);
  if (!(contentW > 0) || !(contentH > 0) || !(boxW > 0) || !(boxH > 0)) return v;
  const scale = clampGraphZoom(Math.min(1, boxW / contentW, boxH / contentH));
  return {
    scale,
    tx: (boxW - contentW * scale) / 2,
    ty: (boxH - contentH * scale) / 2,
  };
}

// graphViewportLocalPoint：client 坐标 + 画布矩形 → 画布局部 CSS 像素（相对画布左上角）。
export function graphViewportLocalPoint(clientPoint, rect) {
  const left = Number(rect?.left) || 0;
  const top = Number(rect?.top) || 0;
  const clientX = Number(clientPoint?.clientX ?? clientPoint?.x) || 0;
  const clientY = Number(clientPoint?.clientY ?? clientPoint?.y) || 0;
  return { x: clientX - left, y: clientY - top };
}

// graphViewportInverse：画布局部像素 → 内容坐标（逆变换的唯一实现）。
export function graphViewportInverse(view, localPoint) {
  const v = normalizeGraphViewport(view);
  const x = Number(localPoint?.x) || 0;
  const y = Number(localPoint?.y) || 0;
  return { x: (x - v.tx) / v.scale, y: (y - v.ty) / v.scale };
}

// graphViewportPoint：命中测试入口 —— client 坐标 + getBoundingClientRect() → 内容坐标。
export function graphViewportPoint(view, clientPoint, rect) {
  return graphViewportInverse(view, graphViewportLocalPoint(clientPoint, rect));
}

// mountSubagentGraphCanvas 在容器内挂载并绘制 Canvas 2D 拓扑图，支持状态迁移动效、悬停与点击回调。
//
// variant 是共享引擎的可插拔渲染变体（AGENTS §8 单一实现）：
//   · layout / renderFrame / diffTransitions / hasContinuousAnimation / hitTestContent /
//     ariaLabel / canvasClassName / canvasStateKey / canvasCleanupKey / effectDurations；
//   · 不传 = 既有 Subagent 时间线/里程碑拓扑，行为与原版逐像素一致；
//   · Dot 放射拓扑（dot-topology-graph.js）只提供自己的纯布局 + 渲染回调，视口、DPR、
//     缩放按钮条、拖拽平移、命中逆变换、rAF 循环与事件清理都复用这里同一份实现。
export function mountSubagentGraphCanvas(host, dsl, {
  zoom = 1,
  viewport = null,
  onSelectNode = null,
  onSelectGroup = null,
  onHover = null,
  reducedMotion = undefined,
  playbackRate = 1,
  variant = null,
} = {}) {
  if (!host || !dsl || dsl.mode === "empty") return null;
  const layout = variant?.layout || layoutSubagentGraph(dsl);
  const palette = readThemePalette();
  const stateKey = variant?.canvasStateKey || "_subagentGraphAnimState";
  const cleanupKey = variant?.canvasCleanupKey || "_subagentGraphCleanup";
  // 单一变换状态：绘制与命中测试都只读它（`zoom` 只是初始 scale，默认视口是恒等）。
  // `viewport` 是宿主想跨重渲染保留的用户视角（几何没变时传回来），否则用 zoom。
  let view = createGraphViewport(viewport || { scale: zoom });
  const speed = Math.max(0.1, Math.min(4, Number(playbackRate) || 1));
  const isReduced = detectReducedMotion(reducedMotion);

  const doc = host.ownerDocument || globalThis.document;
  // 视口装配：画布装进 .subagent-graph-stage（overflow: hidden 的画布盒子）。
  // 画布本身在重挂载之间复用（保住 _subagentGraphAnimState 动效状态机）；
  // 工具栏每次重建——旧按钮监听跟着上一次挂载的 view/paint 闭包一起退役。
  const staleBar = host.querySelector?.(".subagent-graph-zoom-bar");
  if (staleBar?.remove) staleBar.remove();
  let canvas = host.querySelector?.("canvas.subagent-graph-canvas") || null;
  let stage = null;
  if (canvas) {
    const parent = canvas.parentElement || canvas.parentNode || null;
    if (parent && parent !== host) stage = parent;
  } else {
    host.innerHTML = "";
    canvas = doc.createElement("canvas");
    canvas.className = variant?.canvasClassName || "subagent-graph-canvas";
    canvas.setAttribute("role", "img");
  }
  if (!stage) {
    stage = doc.createElement("div");
    stage.className = "subagent-graph-stage";
    stage.appendChild(canvas);
  }
  if (stage.parentNode !== host) host.appendChild(stage);
  canvas.setAttribute(
    "aria-label",
    variant?.ariaLabel ||
      `Subagent 与领域蜂群拓扑图：根节点 ${MAIN_AGENT_ROOT_LABEL}，${dsl.counts.milestones} 个领域蜂群，${dsl.counts.subagents} 个 subagent`
  );

  // 跨重渲染保留动效状态机（同一 canvas 宿主）
  const animState = canvas[stateKey] || {
    prevSnapshot: new Map(),
    effects: [],
    rafID: null,
  };
  canvas[stateKey] = animState;

  const nowMS = () => (typeof globalThis.performance?.now === "function" ? globalThis.performance.now() : Date.now());
  const diffFn = typeof variant?.diffTransitions === "function"
    ? variant.diffTransitions
    : diffSubagentGraphTransitions;
  const { transitions, nextSnapshot } = diffFn(animState.prevSnapshot, layout, nowMS());
  animState.prevSnapshot = nextSnapshot;
  if (!isReduced && transitions.length > 0) {
    animState.effects.push(...transitions);
  } else if (isReduced) {
    animState.effects = [];
  }

  let hovered = null;

  const pruneEffects = t => {
    animState.effects = animState.effects.filter(eff => (t - eff.startedAt) * speed < eff.durationMs);
  };

  const getEffect = (nodeID, kind, t) => {
    for (let i = animState.effects.length - 1; i >= 0; i -= 1) {
      const eff = animState.effects[i];
      if (eff.nodeID === nodeID && eff.kind === kind) {
        const elapsed = (t - eff.startedAt) * speed;
        if (elapsed < 0) return { pending: true, progress: 0, eff };
        if (elapsed < eff.durationMs) return { pending: false, progress: elapsed / eff.durationMs, eff };
      }
    }
    return null;
  };

  const hasContinuousNodes = () => {
    if (isReduced) return false;
    if (typeof variant?.hasContinuousAnimation === "function") {
      return Boolean(variant.hasContinuousAnimation(layout));
    }
    return layout.nodes.some(item => item.node.kind !== "root" && (item.node.status === "running" || item.node.status === "review"));
  };

  const hasActiveAnimation = () => !isReduced && (animState.effects.length > 0 || hasContinuousNodes());

  // 视口盒子：宽 = min(内容宽 × scale, 阶段宽)，高 = min(内容高 × scale, GRAPH_VIEWPORT_MAX_HEIGHT)。
  // 内容装得下时盒子就是内容尺寸（与旧版逐像素一致）；装不下时画布自己成为可平移的窗口。
  const viewportBoxFor = scaleValue => {
    const contentW = layout.width * scaleValue;
    const contentH = layout.height * scaleValue;
    const hostW = Math.floor(Number(stage?.clientWidth) || 0);
    return {
      width: Math.max(1, Math.round(hostW > 0 ? Math.min(contentW, hostW) : contentW)),
      height: Math.max(1, Math.round(Math.min(contentH, GRAPH_VIEWPORT_MAX_HEIGHT))),
    };
  };
  const viewportBox = () => viewportBoxFor(view.scale);
  const contentSize = () => ({ width: layout.width, height: layout.height });
  // 初始视口也过一遍夹取：宿主传回来的旧视角在布局变了之后不许把图留在视口外
  view = clampGraphViewport(view, contentSize(), viewportBoxFor(view.scale));

  // 所有视口变更（按钮 / 拖拽 / 滚轮）都从这一个入口走，然后触发同一条重绘路径。
  const setViewport = next => {
    const candidate = createGraphViewport(next);
    view = clampGraphViewport(candidate, contentSize(), viewportBoxFor(candidate.scale));
    paint();
  };

  const paint = (t = nowMS()) => {
    pruneEffects(t);
    const dpr = Math.max(1, Number(globalThis.window?.devicePixelRatio || 1));
    const box = viewportBox();
    const cssW = box.width;
    const cssH = box.height;
    if (canvas.width !== Math.round(cssW * dpr) || canvas.height !== Math.round(cssH * dpr)) {
      canvas.style.width = `${cssW}px`;
      canvas.style.height = `${cssH}px`;
      canvas.width = Math.round(cssW * dpr);
      canvas.height = Math.round(cssH * dpr);
    }

    const ctx = canvas.getContext?.("2d");
    if (!ctx) return;
    ctx.save();
    // 清底在设备像素里做（不吃视口变换），之后的整份绘制只走这一条正变换：
    // 内容坐标 g → 画布局部 CSS 像素 g * scale + (tx, ty) → 设备像素 × dpr。
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.clearRect(0, 0, canvas.width, canvas.height);
    ctx.setTransform(dpr * view.scale, 0, 0, dpr * view.scale, dpr * view.tx, dpr * view.ty);

    if (typeof variant?.renderFrame === "function") {
      variant.renderFrame({
        ctx,
        layout,
        palette,
        view,
        t,
        hovered,
        isReduced,
        speed,
        effects: animState.effects,
        getEffect,
        paint,
      });
      ctx.restore();
      syncZoomControls();
      return;
    }

    // 1. 绘制里程碑容器框（外框 + 标题头 + 进度）
    for (const g of layout.groups) {
      const st = palette.statuses[g.group.status] || palette.statuses.pending;
      const isHover = hovered?.type === "group" && hovered.id === g.group.id;
      ctx.save();
      roundRectPath(ctx, g.x, g.y, g.w, g.h, 10);
      ctx.fillStyle = st.tint;
      ctx.fill();
      ctx.strokeStyle = isHover ? st.color : st.border;
      ctx.lineWidth = isHover ? 1.8 : 1.2;
      if (st.dashed || g.group.locked) ctx.setLineDash([5, 3]);
      ctx.stroke();
      ctx.setLineDash([]);

      // 里程碑头部分隔线
      ctx.beginPath();
      ctx.moveTo(g.x + 10, g.y + 30);
      ctx.lineTo(g.x + g.w - 10, g.y + 30);
      ctx.strokeStyle = palette.border;
      ctx.lineWidth = 1;
      ctx.stroke();

      // 里程碑状态图标（经 icon-registry.js 绘制五态语义图标，替代纯圆点与重复小字）
      const msIconSize = 14;
      const msIconAlpha = !isReduced && g.group.status === "running"
        ? 0.65 + 0.35 * easeInOutSine(((t * speed) % SUBAGENT_GRAPH_MOTION.avatarBreathCycleMs) / SUBAGENT_GRAPH_MOTION.avatarBreathCycleMs)
        : 1;
      ctx.save();
      ctx.globalAlpha = msIconAlpha;
      drawRegistryIconOnCanvas(ctx, st.icon, g.x + 11, g.y + 9, msIconSize, st.color, () => paint());
      ctx.restore();

      // 里程碑进度（仅在有工作项时展示简洁等宽分数，空里程碑不写冗余“待命”小字）
      const progressText = g.group.totalCount > 0 ? `${g.group.doneCount}/${g.group.totalCount}` : "";
      let progW = 0;
      if (progressText) {
        ctx.font = `600 11.5px ${palette.fontMono}`;
        progW = ctx.measureText(progressText).width;
        ctx.fillStyle = st.color;
        ctx.textAlign = "right";
        ctx.textBaseline = "middle";
        ctx.fillText(progressText, g.x + g.w - 12, g.y + 16);
      }

      ctx.font = `600 12.5px ${palette.fontUI}`;
      ctx.fillStyle = palette.textStrong;
      ctx.textAlign = "left";
      ctx.textBaseline = "middle";
      let titleX = g.x + 30;
      if (g.group.locked) {
        // 复用 icon-registry.js 的 lock 语义图标（支持 Google Material Symbols 与原版/自定义替换，零表情包）
        drawRegistryIconOnCanvas(ctx, "lock", titleX, g.y + 9.5, 13, st.color, () => paint());
        titleX += 16;
      }
      const titleMaxW = g.w - (titleX - g.x) - (progW > 0 ? progW + 18 : 12);
      ctx.fillText(truncateCanvasText(ctx, g.group.title, titleMaxW), titleX, g.y + 16);
      ctx.restore();
    }

    // 2. 绘制里程碑框间依赖连线 + 根节点到根里程碑连线
    for (const edge of layout.groupEdges) {
      const fromBox = edge.from === MAIN_AGENT_ROOT_ID
        ? layout.nodeByID.get(MAIN_AGENT_ROOT_ID)
        : layout.groupByID.get(edge.from);
      const toBox = layout.groupByID.get(edge.to);
      if (!fromBox || !toBox) continue;
      const st = palette.statuses[edge.status] || palette.statuses.pending;
      const x1 = fromBox.x + fromBox.w / 2;
      const y1 = fromBox.y + fromBox.h;
      const x2 = toBox.x + toBox.w / 2;
      const y2 = toBox.y;
      const flowProgress = !isReduced && toBox.group.status === "running"
        ? ((t * speed) % SUBAGENT_GRAPH_MOTION.runningFlowCycleMs) / SUBAGENT_GRAPH_MOTION.runningFlowCycleMs
        : null;
      drawCurvedArrow(ctx, x1, y1, x2, y2, st.color, edge.kind === "milestone-dep" && edge.status === "pending", {
        flowProgress,
      });
    }

    // 3. 绘制节点间连线（支持入场绘制、运行流光脉冲、WorkItem 派发光球）
    for (const edge of layout.edges) {
      const fromBox = layout.nodeByID.get(edge.from);
      const toBox = layout.nodeByID.get(edge.to);
      if (!fromBox || !toBox) continue;
      const targetStatus = palette.statuses[toBox.node.status] || palette.statuses.pending;
      const sameRow = Math.abs(fromBox.y - toBox.y) < 10;
      const x1 = sameRow
        ? (toBox.x >= fromBox.x ? fromBox.x + fromBox.w : fromBox.x)
        : fromBox.x + fromBox.w / 2;
      const y1 = sameRow ? fromBox.y + fromBox.h / 2 : fromBox.y + fromBox.h;
      const x2 = sameRow
        ? (toBox.x >= fromBox.x ? toBox.x : toBox.x + toBox.w)
        : toBox.x + toBox.w / 2;
      const y2 = sameRow ? toBox.y + toBox.h / 2 : toBox.y;

      const spawn = getEffect(toBox.node.id, "spawn", t);
      const reveal = spawn ? easeOutCubic(spawn.progress) : 1;
      const assign = getEffect(toBox.node.id, "workitem-assign", t);
      const flowProgress = !isReduced && toBox.node.status === "running"
        ? ((t * speed) % SUBAGENT_GRAPH_MOTION.runningFlowCycleMs) / SUBAGENT_GRAPH_MOTION.runningFlowCycleMs
        : null;

      // 当混合模式存在里程碑框挡在根节点与独立 subagent 之间时，沿右侧外缘绕行避免穿框
      let detourX = null;
      if (!sameRow && edge.from === MAIN_AGENT_ROOT_ID && !toBox.node.groupID && layout.groups.length > 0) {
        const blocksInBetween = layout.groups.filter(g => g.y < y2 && g.y + g.h > y1);
        if (blocksInBetween.length > 0) {
          const maxRight = Math.max(...blocksInBetween.map(g => g.x + g.w));
          detourX = Math.min(layout.width - 10, maxRight + 18);
        }
      }

      drawCurvedArrow(ctx, x1, y1, x2, y2, targetStatus.color, edge.kind === "subagent-dep" && toBox.node.status === "pending", {
        reveal,
        flowProgress,
        packetProgress: assign && !assign.pending ? assign.progress : null,
        packetColor: palette.accent,
        detourX,
        horizontal: sameRow,
      });
    }

    // 3b. 里程碑内 workitem 派发专属连线光球（从里程碑标题头飞入目标工作项节点）
    for (const eff of animState.effects) {
      if (eff.kind !== "workitem-assign") continue;
      const elapsed = (t - eff.startedAt) * speed;
      if (elapsed <= 0 || elapsed >= eff.durationMs) continue;
      const toBox = layout.nodeByID.get(eff.nodeID);
      if (!toBox || !toBox.node.groupID) continue;
      const groupBox = layout.groupByID.get(toBox.node.groupID);
      if (!groupBox) continue;
      const p = elapsed / eff.durationMs;
      const x1 = groupBox.x + groupBox.w / 2;
      const y1 = groupBox.y + 30;
      const x2 = toBox.x + toBox.w / 2;
      const y2 = toBox.y;
      drawCurvedArrow(ctx, x1, y1, x2, y2, palette.accent, false, {
        alpha: 0.22 * (1 - p),
        lineWidth: 1.2,
        packetProgress: p,
        packetColor: palette.accent,
      });
    }

    // 4. 绘制节点卡片（根节点 + subagent/工作项节点 + 五类生命周期动效）
    for (const item of layout.nodes) {
      const { node, x, y, w, h } = item;
      const isRoot = node.kind === "root";
      const st = palette.statuses[node.status] || palette.statuses.pending;
      const isHover = hovered?.type === "node" && hovered.id === node.id;

      const spawn = getEffect(node.id, "spawn", t);
      const assign = getEffect(node.id, "workitem-assign", t);
      const startWork = getEffect(node.id, "start-work", t);
      const awaitReview = getEffect(node.id, "await-review", t);
      const finishDone = getEffect(node.id, "finish-done", t);
      const finishFailed = getEffect(node.id, "finish-failed", t);

      const enterEase = spawn ? easeOutCubic(spawn.progress) : 1;
      const nodeAlpha = spawn ? enterEase : 1;
      const nodeScale = spawn ? 0.94 + 0.06 * enterEase : 1;
      const nodeOffsetY = spawn ? (1 - enterEase) * 6 : 0;

      ctx.save();
      ctx.globalAlpha = nodeAlpha;
      ctx.translate(x + w / 2, y + h / 2 + nodeOffsetY);
      ctx.scale(nodeScale, nodeScale);
      ctx.translate(-(x + w / 2), -(y + h / 2));

      // 4a. 外圈信标光环（WorkItem 落位 / 等待审查双环 / 完成封缄柔光）
      if (assign && !assign.pending && assign.progress > 0.65) {
        const ringP = (assign.progress - 0.65) / 0.35;
        const pad = 2 + easeOutQuart(ringP) * 9;
        ctx.save();
        ctx.globalAlpha = (1 - ringP) * 0.55;
        roundRectPath(ctx, x - pad, y - pad, w + pad * 2, h + pad * 2, 10 + pad * 0.3);
        ctx.strokeStyle = palette.accent;
        ctx.lineWidth = 1.8;
        ctx.stroke();
        ctx.restore();
      }

      if (awaitReview && !awaitReview.pending) {
        for (let ring = 0; ring < 2; ring += 1) {
          const rp = Math.max(0, Math.min(1, (awaitReview.progress - ring * 0.22) / 0.78));
          if (rp <= 0 || rp >= 1) continue;
          const pad = 2 + easeOutQuart(rp) * 11;
          ctx.save();
          ctx.globalAlpha = (1 - rp) * 0.48;
          roundRectPath(ctx, x - pad, y - pad, w + pad * 2, h + pad * 2, 10 + pad * 0.3);
          ctx.strokeStyle = palette.statuses.review.border;
          ctx.lineWidth = 1.6;
          ctx.stroke();
          ctx.restore();
        }
      }

      if (finishDone && !finishDone.pending) {
        const dp = finishDone.progress;
        const pad = 1 + easeOutQuart(dp) * 8;
        ctx.save();
        ctx.globalAlpha = (1 - dp) * 0.45;
        roundRectPath(ctx, x - pad, y - pad, w + pad * 2, h + pad * 2, 10);
        ctx.strokeStyle = palette.statuses.done.border;
        ctx.lineWidth = 2;
        ctx.stroke();
        ctx.restore();
      }

      // 卡片本体（四周均匀细描边 + 轻状态底色，杜绝圆角单边粗条设计）
      roundRectPath(ctx, x, y, w, h, 8);
      ctx.fillStyle = isRoot ? palette.panel : palette.bg;
      ctx.fill();

      // 开始工作点火 / 完成态一次性柔和扫光（整卡均匀裁剪，无单边粗条）
      if ((startWork && !startWork.pending) || (finishDone && !finishDone.pending)) {
        ctx.save();
        roundRectPath(ctx, x, y, w, h, 8);
        ctx.clip();
        if (startWork && !startWork.pending) {
          ctx.globalAlpha = nodeAlpha * (1 - startWork.progress) * 0.75;
          ctx.fillStyle = palette.statuses.running.tint;
          ctx.fillRect(x, y, w, h);
        }
        if (finishDone && !finishDone.pending) {
          const sx = x - 40 + (w + 80) * easeOutCubic(finishDone.progress);
          const sheen = ctx.createLinearGradient(sx - 28, y, sx + 28, y);
          sheen.addColorStop(0, "rgba(255,255,255,0)");
          sheen.addColorStop(0.5, palette.statuses.done.tint);
          sheen.addColorStop(1, "rgba(255,255,255,0)");
          ctx.fillStyle = sheen;
          ctx.fillRect(x, y, w, h);
        }
        ctx.restore();
      }

      // 持续等待审查微弱边框呼吸 + 四周均匀细描边
      const reviewBreath = !isReduced && !isRoot && node.status === "review"
        ? 0.55 + 0.45 * easeInOutSine(((t * speed) % SUBAGENT_GRAPH_MOTION.reviewBeaconCycleMs) / SUBAGENT_GRAPH_MOTION.reviewBeaconCycleMs)
        : 1;
      const startGlowWidth = startWork && !startWork.pending
        ? 1.25 + Math.sin(startWork.progress * Math.PI) * 0.9
        : 1.25;
      roundRectPath(ctx, x, y, w, h, 8);
      ctx.strokeStyle = isHover
        ? palette.accent
        : finishFailed
          ? palette.statuses.failed.color
          : (isRoot ? palette.borderStrong : st.border);
      ctx.lineWidth = isHover ? 2 : (isRoot ? 1.5 : (finishFailed ? 1.8 : startGlowWidth));
      if (!isRoot && st.dashed) ctx.setLineDash([4, 3]);
      ctx.globalAlpha = nodeAlpha * (node.status === "review" && !isHover ? reviewBreath : 1);
      ctx.stroke();
      ctx.setLineDash([]);
      ctx.globalAlpha = nodeAlpha;

      // Role 头像（identicon.js 同源，直接承载角色身份，不再用小字重复写 role 名）
      const avatarSize = 26;
      const ax = x + 9;
      const ay = y + Math.round((h - avatarSize) / 2);

      // 运行中角色头像柔和呼吸环
      if (!isReduced && !isRoot && node.status === "running") {
        const bp = ((t * speed) % SUBAGENT_GRAPH_MOTION.avatarBreathCycleMs) / SUBAGENT_GRAPH_MOTION.avatarBreathCycleMs;
        const glow = 0.22 + 0.48 * easeInOutSine(bp);
        ctx.save();
        ctx.globalAlpha = nodeAlpha * glow;
        roundRectPath(ctx, ax - 2.5, ay - 2.5, avatarSize + 5, avatarSize + 5, 8);
        ctx.strokeStyle = st.border;
        ctx.lineWidth = 1.6;
        ctx.stroke();
        ctx.restore();
      }

      drawRoleAvatarOnCanvas(ctx, node.avatarKey || node.role, ax, ay, avatarSize, palette, isRoot);

      // NHK 排版之歌单卡布局：强调主标题、零冗余小字、右侧用 icon-registry 五态语义图标表达状态
      const textX = ax + avatarSize + 9;
      const rightSlotW = isRoot ? 32 : 30;
      const textMaxW = w - (textX - x) - rightSlotW;
      ctx.textAlign = "left";
      ctx.textBaseline = "middle";
      ctx.font = `600 13px ${palette.fontUI}`;
      ctx.fillStyle = palette.textStrong;
      ctx.fillText(truncateCanvasText(ctx, node.label, textMaxW), textX, y + h / 2 + 0.5);

      if (isRoot) {
        // 根节点右侧仅以简洁计数胶囊表达 subagent 数量，杜绝多余小字
        const countStr = String(dsl.counts.subagents || 0);
        const pillW = Math.max(20, countStr.length * 7 + 10);
        const pillH = 18;
        const px = x + w - pillW - 9;
        const py = y + Math.round((h - pillH) / 2);
        ctx.save();
        roundRectPath(ctx, px, py, pillW, pillH, 9);
        ctx.fillStyle = palette.surface2;
        ctx.fill();
        ctx.font = `600 11px ${palette.fontMono}`;
        ctx.fillStyle = palette.muted;
        ctx.textAlign = "center";
        ctx.textBaseline = "middle";
        ctx.fillText(countStr, px + pillW / 2, py + pillH / 2 + 0.5);
        ctx.restore();
      } else {
        // 五态语义图标（pending/running/review/done/failed 全部走 icon-registry.js）
        const iconSize = 18;
        const icx = x + w - 18;
        const icy = y + h / 2;
        const iconScale = (node.status === "done" && finishDone)
          ? easeOutBackSubtle(finishDone.progress)
          : (node.status === "failed" && finishFailed)
            ? easeOutBackSubtle(finishFailed.progress)
            : (node.status === "review" && awaitReview)
              ? easeOutBackSubtle(Math.min(1, awaitReview.progress * 1.5))
              : 1;

        ctx.save();
        ctx.translate(icx, icy);
        ctx.scale(iconScale, iconScale);

        // running 状态：图标外围清晰克制的旋转轨道弧（一眼识别正在执行）
        if (!isReduced && node.status === "running") {
          const spin = (((t * speed) % 1600) / 1600) * Math.PI * 2;
          ctx.save();
          ctx.beginPath();
          ctx.arc(0, 0, 11.5, spin, spin + Math.PI * 0.85);
          ctx.strokeStyle = st.color;
          ctx.lineWidth = 1.6;
          ctx.lineCap = "round";
          ctx.globalAlpha = nodeAlpha * 0.85;
          ctx.stroke();
          ctx.restore();
        }

        // review 状态：图标外围静谧呼吸微光环（提示等待审查）
        if (!isReduced && node.status === "review") {
          const rp = ((t * speed) % SUBAGENT_GRAPH_MOTION.reviewBeaconCycleMs) / SUBAGENT_GRAPH_MOTION.reviewBeaconCycleMs;
          ctx.save();
          ctx.beginPath();
          ctx.arc(0, 0, 11, 0, Math.PI * 2);
          ctx.strokeStyle = st.border;
          ctx.lineWidth = 1.3;
          ctx.globalAlpha = nodeAlpha * (0.25 + 0.5 * easeInOutSine(rp));
          ctx.stroke();
          ctx.restore();
        }

        drawRegistryIconOnCanvas(ctx, st.icon, -iconSize / 2, -iconSize / 2, iconSize, st.color, () => paint());
        ctx.restore();
      }

      ctx.restore();
    }

    ctx.restore();
    syncZoomControls();
  };

  const stopLoop = () => {
    if (animState.rafID !== null && typeof globalThis.cancelAnimationFrame === "function") {
      globalThis.cancelAnimationFrame(animState.rafID);
    }
    animState.rafID = null;
  };

  const ensureLoop = () => {
    if (animState.rafID !== null) return;
    if (typeof globalThis.requestAnimationFrame !== "function") return;
    if (!hasActiveAnimation()) return;
    const tick = () => {
      animState.rafID = null;
      const t = nowMS();
      paint(t);
      if (hasActiveAnimation()) {
        animState.rafID = globalThis.requestAnimationFrame(tick);
      }
    };
    animState.rafID = globalThis.requestAnimationFrame(tick);
  };

  const triggerEffect = (kind, nodeID, fromID = MAIN_AGENT_ROOT_ID) => {
    if (isReduced) {
      paint();
      return;
    }
    const durationMap = {
      "spawn": SUBAGENT_GRAPH_MOTION.spawnMs,
      "workitem-assign": SUBAGENT_GRAPH_MOTION.workitemAssignMs,
      "start-work": SUBAGENT_GRAPH_MOTION.startWorkMs,
      "await-review": SUBAGENT_GRAPH_MOTION.awaitReviewMs,
      "finish-done": SUBAGENT_GRAPH_MOTION.finishDoneMs,
      "finish-failed": SUBAGENT_GRAPH_MOTION.finishFailedMs,
      ...(variant?.effectDurations || {}),
    };
    animState.effects.push({
      kind,
      nodeID,
      fromID,
      startedAt: nowMS(),
      durationMs: durationMap[kind] || 360,
    });
    paint();
    ensureLoop();
  };

  const hitTest = (clientX, clientY) => {
    const rect = canvas.getBoundingClientRect?.() || { left: 0, top: 0 };
    // 逆变换：与 paint() 的 ctx.setTransform 同一份视口状态（不是各算一遍）
    const { x: gx, y: gy } = graphViewportPoint(view, { clientX, clientY }, rect);
    if (typeof variant?.hitTestContent === "function") {
      return variant.hitTestContent(gx, gy, layout);
    }
    for (let i = layout.nodes.length - 1; i >= 0; i -= 1) {
      const item = layout.nodes[i];
      if (gx >= item.x && gx <= item.x + item.w && gy >= item.y && gy <= item.y + item.h) {
        return { type: "node", id: item.node.id, item };
      }
    }
    for (let i = layout.groups.length - 1; i >= 0; i -= 1) {
      const g = layout.groups[i];
      if (gx >= g.x && gx <= g.x + g.w && gy >= g.y && gy <= g.y + 32) {
        return { type: "group", id: g.group.id, item: g };
      }
    }
    return null;
  };

  const isClickableHit = hit => Boolean(hit) && (
    (hit.type === "node" && Boolean(hit.item.node.detailKind)) ||
    (hit.type === "group" && Boolean(hit.item.group.detailKind))
  );

  let drag = null;
  let suppressClick = false;

  // cursor：空白处 grab（可拖拽平移）/ 拖拽中 grabbing / 可点节点上 pointer
  const syncCursor = () => {
    if (drag) {
      canvas.style.cursor = "grabbing";
      return;
    }
    canvas.style.cursor = isClickableHit(hovered) ? "pointer" : "grab";
  };

  const handleMove = event => {
    if (drag) return; // 拖拽中不切悬停，平移与悬停不抢同一条重绘
    const hit = hitTest(event.clientX, event.clientY);
    const prevKey = hovered ? `${hovered.type}:${hovered.id}` : "";
    const nextKey = hit ? `${hit.type}:${hit.id}` : "";
    if (prevKey !== nextKey) {
      hovered = hit;
      syncCursor();
      paint();
      onHover?.(hit);
    }
  };

  const handleLeave = () => {
    if (drag || !hovered) return;
    hovered = null;
    syncCursor();
    paint();
    onHover?.(null);
  };

  const handleClick = event => {
    // 刚刚拖完的那一次 click 是平移的收尾，不当选中
    if (suppressClick) {
      suppressClick = false;
      return;
    }
    const hit = hitTest(event.clientX, event.clientY);
    if (!hit) return;
    if (hit.type === "node" && hit.item.node.detailKind) {
      onSelectNode?.(hit.item.node);
    } else if (hit.type === "group" && hit.item.group.detailKind) {
      onSelectGroup?.(hit.item.group);
    }
  };

  // ── 拖拽平移：只在空白处起手，节点/里程碑上的按下不进平移（点击选中、悬停、图标加载照旧）──
  const handlePointerDown = event => {
    if (event.button !== undefined && event.button !== 0) return;
    // 新的一次按下重新计：拖拽收尾只吞掉紧接着的那一次 click
    suppressClick = false;
    if (drag) return;
    if (hitTest(event.clientX, event.clientY)) return;
    const pointerId = event.pointerId;
    drag = {
      pointerId,
      x: Number(event.clientX) || 0,
      y: Number(event.clientY) || 0,
      moved: false,
    };
    try {
      canvas.setPointerCapture?.(pointerId);
    } catch {
      drag.pointerId = undefined; // 不支持指针捕获时退化成普通 drag（仍能收尾）
    }
    canvas.style.cursor = "grabbing";
    stage.classList?.add?.("is-dragging");
    event.preventDefault?.();
  };

  const handlePointerMove = event => {
    if (!drag) return;
    if (drag.pointerId !== undefined && event.pointerId !== undefined && event.pointerId !== drag.pointerId) return;
    const dx = (Number(event.clientX) || 0) - drag.x;
    const dy = (Number(event.clientY) || 0) - drag.y;
    if (dx === 0 && dy === 0) return;
    drag.x += dx;
    drag.y += dy;
    drag.moved = true;
    setViewport(panGraphViewport(view, dx, dy));
  };

  const endDrag = (event, { canceled = false } = {}) => {
    if (!drag) return;
    const { pointerId, moved } = drag;
    drag = null;
    if (pointerId !== undefined) {
      try {
        canvas.releasePointerCapture?.(pointerId);
      } catch {
        // 指针已释放（pointercancel 常见）
      }
    }
    stage.classList?.remove?.("is-dragging");
    // cancelled（pointercancel）时不算拖拽成功：不吞掉后续 click，也恢复悬停态
    suppressClick = !canceled && moved;
    if (event && moved) hovered = null;
    syncCursor();
  };

  // ── 缩放按钮条：每个按钮 aria-label + title，键盘可达，到限位由 syncZoomControls 置 disabled ──
  const makeZoomButton = (action, label, title, text) => {
    const btn = doc.createElement("button");
    btn.type = "button";
    btn.className = "subagent-graph-zoom-btn";
    btn.dataset.subagentGraphZoom = action;
    btn.setAttribute("aria-label", label);
    btn.setAttribute("title", title);
    btn.textContent = text;
    return btn;
  };
  const zoomOutBtn = makeZoomButton("out", "缩小拓扑图", "缩小拓扑图（也可按住 Ctrl 滚动滚轮）", "−");
  const zoomInBtn = makeZoomButton("in", "放大拓扑图", "放大拓扑图（也可按住 Ctrl 滚动滚轮）", "＋");
  const resetBtn = makeZoomButton("reset", "复位缩放（100%）", "复位到 100%", "100%");
  const fitBtn = makeZoomButton("fit", "适应画布", "把整张图收进可视区并居中", "适应画布");
  const zoomReadout = doc.createElement("span");
  zoomReadout.className = "subagent-graph-zoom-value";
  const zoomBar = doc.createElement("div");
  zoomBar.className = "subagent-graph-zoom-bar";
  zoomBar.setAttribute("role", "toolbar");
  zoomBar.setAttribute("aria-label", "拓扑图视口缩放");
  for (const node of [zoomOutBtn, zoomReadout, zoomInBtn, resetBtn, fitBtn]) zoomBar.appendChild(node);
  // 工具栏压在画布阶段之上（同一容器里的第一件）
  if (typeof host.insertBefore === "function") host.insertBefore(zoomBar, stage);
  else host.appendChild(zoomBar);

  const syncZoomControls = () => {
    zoomInBtn.disabled = clampGraphZoom(view.scale * GRAPH_ZOOM_STEP) <= view.scale + 1e-9;
    zoomOutBtn.disabled = clampGraphZoom(view.scale / GRAPH_ZOOM_STEP) >= view.scale - 1e-9;
    const readout = `${Math.round(view.scale * 100)}%`;
    // 动效 rAF 每帧都会重绘：读数没变就不碰 DOM，免得白抖一次布局
    if (zoomReadout.textContent !== readout) zoomReadout.textContent = readout;
  };

  // 按钮缩放以视口中心为锚点（图表不跳）
  const zoomBy = factor => {
    const box = viewportBox();
    setViewport(zoomGraphViewport(view, factor, { x: box.width / 2, y: box.height / 2 }));
  };
  zoomOutBtn.addEventListener("click", () => zoomBy(1 / GRAPH_ZOOM_STEP));
  zoomInBtn.addEventListener("click", () => zoomBy(GRAPH_ZOOM_STEP));
  resetBtn.addEventListener("click", () => setViewport(resetGraphViewport()));
  fitBtn.addEventListener("click", () =>
    setViewport(fitGraphViewport(view, contentSize(), viewportBoxFor(GRAPH_ZOOM_MAX))));

  // Ctrl（⌘）+ 滚轮：以指针位置为锚点缩放，preventDefault 掉页面滚动；与按钮共用同一状态与上下限
  const wheelOptions = { passive: false };
  const handleWheel = event => {
    if (!event.ctrlKey && !event.metaKey) return;
    event.preventDefault?.();
    const delta = Number(event.deltaY) || 0;
    const factor = Math.max(0.5, Math.min(2, Math.exp(-delta * 0.002)));
    if (Math.abs(factor - 1) < 1e-4) return;
    const rect = canvas.getBoundingClientRect?.() || { left: 0, top: 0 };
    setViewport(zoomGraphViewport(view, factor, graphViewportLocalPoint(event, rect)));
  };

  // 解绑旧监听与旧 rAF 避免重渲染泄漏
  if (typeof canvas[cleanupKey] === "function") {
    canvas[cleanupKey]();
  }
  const handlePointerUp = event => endDrag(event);
  const handlePointerCancel = event => endDrag(event, { canceled: true });
  const unsubIcons = subscribeIconPreferences(() => paint());
  canvas.addEventListener("mousemove", handleMove);
  canvas.addEventListener("mouseleave", handleLeave);
  canvas.addEventListener("click", handleClick);
  canvas.addEventListener("pointerdown", handlePointerDown);
  canvas.addEventListener("pointermove", handlePointerMove);
  canvas.addEventListener("pointerup", handlePointerUp);
  canvas.addEventListener("pointercancel", handlePointerCancel);
  canvas.addEventListener("wheel", handleWheel, wheelOptions);
  canvas[cleanupKey] = () => {
    endDrag(null, { canceled: true });
    stopLoop();
    unsubIcons?.();
    canvas.removeEventListener("mousemove", handleMove);
    canvas.removeEventListener("mouseleave", handleLeave);
    canvas.removeEventListener("click", handleClick);
    canvas.removeEventListener("pointerdown", handlePointerDown);
    canvas.removeEventListener("pointermove", handlePointerMove);
    canvas.removeEventListener("pointerup", handlePointerUp);
    canvas.removeEventListener("pointercancel", handlePointerCancel);
    canvas.removeEventListener("wheel", handleWheel, wheelOptions);
    zoomBar.remove?.();
  };

  canvas.style.cursor = "grab";
  paint();
  ensureLoop();
  return {
    layout,
    paint,
    triggerEffect,
    destroy: canvas[cleanupKey],
    hasActiveAnimation,
    viewport: () => ({ ...view }),
  };
}
