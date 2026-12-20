// dot-topology-graph.js — Dot 放射式 Canvas 拓扑（schema: seelex.dot-topology-graph/v1）。
//
// 生态位：Dots 工作台「拓扑」右栏页的纯数据投影 + 纯布局 + 可插拔渲染变体。
//   · buildDotTopologyGraph 把现有读面（dot.list / dot.dispatch.list / DotChannel /
//     会话目录）折成稳定 DSL；不新增后端存储、不推导状态机、不复制 Worker 正文；
//   · layoutDotTopologyGraph 是零 DOM 纯函数：单 Dot 放射环 + 多 Dot 确定性分散簇 +
//     Channel 外圈端点；明确不使用时间/updatedAt 作坐标轴，也不产生时间/依赖边；
//   · mountDotTopologyGraphCanvas 复用 subagent-graph.js 的共享 Canvas 引擎
//     （DPR/视口/缩放按钮条/拖拽平移/hit-test/rAF/事件清理都在那一份实现里），
//     本文件只提供 Dot 布局与渲染回调；下方另建可访问 DOM 列表镜像（键盘可达）。
//
// 状态规范化、角色/工作区展示名、状态图标与头像全部复用既有单一实现：
//   normalizeGanttStatus（subagent-graph.js）、dotWorkerRoleLabel / dotWorkspaceLabel /
//   dotWorkerStatusLabel（dot-view.js）、agent-profile-labels.js。

import {
  drawArrowHead,
  drawRegistryIconOnCanvas,
  drawRoleAvatarOnCanvas,
  easeOutCubic,
  mountSubagentGraphCanvas,
  normalizeGanttStatus,
  roundRectPath,
  truncateCanvasText
} from "./subagent-graph.js";
import {
  dotStatusView,
  dotWorkerRoleLabel,
  dotWorkerStatusLabel,
  dotWorkspaceLabel
} from "./dot-view.js";

export const DOT_TOPOLOGY_GRAPH_SCHEMA = "seelex.dot-topology-graph/v1";

// 动效只走前端宪法的 Feedback / Continuity：状态切换 150ms 色/图标，新节点首次淡入 ≤6px；
// 不循环呼吸、不扫光、不旋转。引擎在 prefers-reduced-motion 下清空一次性效果。
export const DOT_TOPOLOGY_MOTION = Object.freeze({
  enterMs: 250,
  statusMs: 150,
  enterTranslatePx: 6
});

const PLATFORM_LABELS = Object.freeze({
  telegram: "Telegram",
  feishu: "飞书",
  lark: "飞书",
  slack: "Slack",
  wecom: "企业微信",
  dingtalk: "钉钉",
  discord: "Discord"
});

const CHANNEL_BINDING_LABELS = Object.freeze({
  bound: "已绑定",
  unbound: "未绑定",
  error: "绑定异常"
});

function cleanText(value, fallback = "") {
  const text = String(value ?? "").trim();
  return text || fallback;
}

function asArray(value) {
  return Array.isArray(value) ? value : [];
}

function compareText(a, b) {
  const x = String(a ?? "");
  const y = String(b ?? "");
  return x < y ? -1 : x > y ? 1 : 0;
}

// stableShortKey 把平台侧 chatKey 折成确定性短标识（FNV-1a 32-bit 8 位 hex）：
// 只用于 channel 节点 ID 与无标题渠道的展示后缀，不把原始 chat id 放上屏。
export function stableShortKey(value) {
  const text = String(value ?? "");
  let hash = 0x811c9dc5;
  for (let i = 0; i < text.length; i += 1) {
    hash ^= text.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193);
  }
  return (hash >>> 0).toString(16).padStart(8, "0");
}

function platformLabel(platform) {
  const raw = cleanText(platform);
  if (!raw) return "渠道";
  return PLATFORM_LABELS[raw.toLowerCase()] || raw;
}

function channelLabelOf(def) {
  const platform = platformLabel(def.platform);
  if (def.title) return `${platform} · ${def.title}`;
  return `${platform} · 渠道 ${def.shortKey.slice(0, 6)}`;
}

function dotGraphStatus(dot) {
  const state = cleanText(dot?.master_state?.state).toLowerCase();
  if (state === "active") return normalizeGanttStatus("running");
  if (state === "crashed") return normalizeGanttStatus("failed");
  if (cleanText(dot?.status).toLowerCase() === "bound") return normalizeGanttStatus("done");
  return normalizeGanttStatus(dot?.status);
}

function workerGraphStatus(status) {
  const raw = cleanText(status).toLowerCase();
  return normalizeGanttStatus(raw, raw === "interrupted");
}

function channelGraphStatus(bindingStatus) {
  if (bindingStatus === "bound") return normalizeGanttStatus("done");
  if (bindingStatus === "error") return normalizeGanttStatus("failed");
  return normalizeGanttStatus("pending");
}

function delegationEdgeStatus(rawStatus) {
  const s = cleanText(rawStatus).toLowerCase();
  if (s === "cancelled" || s === "canceled") return "cancelled";
  if (s === "interrupted") return "interrupted";
  if (s === "done" || s === "completed" || s === "success" || s === "skipped") return "done";
  if (s === "failed" || s === "error" || s === "killed" || s === "aborted" || s === "panicked") return "failed";
  if (s === "running" || s === "active") return "running";
  return "pending";
}

function normalizeBindingStatus(raw, boundByDot) {
  const s = cleanText(raw).toLowerCase();
  if (s === "bound" || s === "unbound" || s === "error") return s;
  return boundByDot ? "bound" : "unbound";
}

function collectChannelDefs(scopedDots, dotByID, explicitChannels, requestedScope, focusDotID) {
  const map = new Map();
  const ensure = ({ platform, chatKey, title, bindingStatus }) => {
    const p = cleanText(platform);
    const key = cleanText(chatKey);
    if (!p || !key) return null;
    const shortKey = stableShortKey(`${p}:${key}`);
    const id = `channel:${p}:${shortKey}`;
    let def = map.get(id);
    if (!def) {
      def = {
        id,
        platform: p,
        chatKey: key,
        shortKey,
        title: cleanText(title),
        bindingStatus: cleanText(bindingStatus),
        dotIDs: new Set(),
        explicitDotIDs: []
      };
      map.set(id, def);
    } else {
      if (!def.title && cleanText(title)) def.title = cleanText(title);
      if (!def.bindingStatus && cleanText(bindingStatus)) def.bindingStatus = cleanText(bindingStatus);
    }
    return def;
  };

  // 1) Dot 自身的渠道绑定投影（dot.channel）
  for (const dot of scopedDots) {
    const dotID = String(dot.id);
    const channel = dot?.channel && typeof dot.channel === "object" ? dot.channel : null;
    if (!channel) continue;
    const def = ensure({
      platform: channel.platform,
      chatKey: channel.chat_id ?? channel.chatKey ?? channel.chatID,
      title: channel.title,
      bindingStatus: ""
    });
    if (def) def.dotIDs.add(dotID);
  }

  // 2) 显式 channels 列表（未来多端 / 未绑定端点）；与 dot.channel 按同一平台+key 合并
  for (const raw of asArray(explicitChannels)) {
    if (!raw || typeof raw !== "object") continue;
    const platform = cleanText(raw.platform);
    const chatKey = cleanText(raw.chat_id ?? raw.chatKey ?? raw.chatID ?? raw.id);
    if (!platform || !chatKey) continue;
    const binding = cleanText(raw.bindingStatus ?? raw.binding_status ?? raw.status);
    const listed = asArray(raw.dot_ids ?? raw.dotIDs ?? raw.dot_id ?? raw.dotID)
      .map(id => cleanText(id))
      .filter(Boolean);
    if (requestedScope === "dot" && listed.length > 0 && !listed.includes(focusDotID)) continue;
    const def = ensure({ platform, chatKey, title: raw.title, bindingStatus: binding });
    if (!def) continue;
    if (listed.length > 0) {
      def.explicitDotIDs = listed;
      for (const id of listed) {
        if (dotByID.has(id)) def.dotIDs.add(id);
      }
    }
  }
  return map;
}

// buildDotTopologyGraph 是纯投影：只白名单字段进入 DSL，不拷贝 Worker 正文/工具输出/文件内容。
export function buildDotTopologyGraph({
  dots = [],
  dispatches = [],
  sessions = [],
  channels = [],
  scope = "",
  revision = null,
  workspaceNames = {},
  selectedDotID = ""
} = {}) {
  const sessionByID = new Map();
  for (const row of asArray(sessions)) {
    if (typeof row === "string") {
      const id = cleanText(row);
      if (id) sessionByID.set(id, {});
    } else if (row && typeof row === "object") {
      const id = cleanText(row.session_id ?? row.id ?? row.sessionID);
      if (id) sessionByID.set(id, row);
    }
  }

  const wsNames = { ...(workspaceNames && typeof workspaceNames === "object" ? workspaceNames : {}) };
  for (const dot of asArray(dots)) {
    for (const route of asArray(dot?.project_map)) {
      const id = cleanText(route?.workspace_id);
      const name = cleanText(route?.project_name);
      if (id && name && !cleanText(wsNames[id])) wsNames[id] = name;
    }
  }

  const validDots = asArray(dots).filter(dot => dot && cleanText(dot.id));
  const resolvedScope = scope === "dot" || scope === "board"
    ? scope
    : (validDots.length <= 1 ? "dot" : "board");
  let scopedDots = validDots;
  let focusDotID = "";
  if (resolvedScope === "dot") {
    const focus = validDots.find(dot => String(dot.id) === String(selectedDotID)) || validDots[0] || null;
    focusDotID = focus ? String(focus.id) : "";
    scopedDots = focus ? [focus] : [];
  }
  scopedDots = [...scopedDots].sort((a, b) => compareText(a.id, b.id));

  const dotByID = new Map(scopedDots.map(dot => [String(dot.id), dot]));
  const channelDefs = collectChannelDefs(scopedDots, dotByID, channels, resolvedScope, focusDotID);

  const roots = [];
  const dotRootByID = new Map();
  for (const dot of scopedDots) {
    const dotID = String(dot.id);
    const plugin = cleanText(dot.plugin);
    const root = {
      id: `dot:${dotID}`,
      kind: "dot",
      rawID: dotID,
      label: cleanText(dot.name, "未命名 Dot"),
      subtitle: plugin ? `身份包 ${plugin}` : "默认身份",
      sessionID: cleanText(dot.master_session_ref?.session_id ?? dot.conversation_ref?.session_id),
      plugin,
      project: cleanText(dot.project),
      status: cleanText(dot.status, "unbound"),
      masterState: cleanText(dot.master_state?.state),
      graphStatus: dotGraphStatus(dot),
      counts: { workers: 0, running: 0, failed: 0, unread: 0 },
      channelIDs: [],
      detailKind: "dot",
      detailRef: { kind: "dot", dotID }
    };
    roots.push(root);
    dotRootByID.set(dotID, root);
  }

  const workers = [];
  const seenWorkerIDs = new Set();
  const delegationEdges = [];
  for (const record of asArray(dispatches)) {
    if (!record || typeof record !== "object") continue;
    const dispatchID = cleanText(record.dispatch_id ?? record.dispatchID);
    let dotID = cleanText(record.owner_dot_id ?? record.ownerDotID ?? record.dot_id ?? record.dotID);
    if (!dotID && dotByID.size === 1) dotID = [...dotByID.keys()][0];
    if (!dotID || !dotByID.has(dotID)) continue;
    const recordSummary = cleanText(record.instruction_summary ?? record.instructionSummary);
    const keySessionID = cleanText(record.key_session_id ?? record.keySessionID);
    for (const worker of asArray(record.workers)) {
      if (!worker || typeof worker !== "object") continue;
      const sessionID = cleanText(worker.worker_session_id ?? worker.workerSessionID ?? worker.session_id);
      if (!sessionID) continue;
      const nodeID = `worker:${sessionID}`;
      if (seenWorkerIDs.has(nodeID)) continue;
      seenWorkerIDs.add(nodeID);
      const role = cleanText(worker.role_id ?? worker.roleID ?? worker.role);
      const roleLabel = dotWorkerRoleLabel(role, "Worker");
      const workspaceID = cleanText(worker.target_workspace_id ?? worker.workspaceID ?? worker.workspace_id);
      const workspaceLabel = dotWorkspaceLabel({ target_workspace_id: workspaceID }, wsNames);
      const label = [roleLabel, workspaceLabel].filter(Boolean).join(" · ") || "Worker";
      const sessionRow = sessionByID.get(sessionID) || null;
      const status = cleanText(worker.status, cleanText(sessionRow?.status, "pending"));
      const deliveryReadState = cleanText(worker.delivery_read_state ?? worker.deliveryReadState, "none");
      const unread = deliveryReadState === "unread";
      const outputRef = cleanText(worker.output_ref ?? worker.outputRef);
      const workerNode = {
        id: nodeID,
        kind: "worker",
        rawID: sessionID,
        dotID,
        dispatchID,
        label,
        role,
        roleLabel,
        plugin: cleanText(worker.plugin),
        workspaceID,
        workspaceLabel,
        status,
        graphStatus: workerGraphStatus(status),
        deliveryReadState,
        unread,
        outputRef,
        keySessionID,
        dispatchSummary: recordSummary,
        detailKind: "worker",
        detailRef: { kind: "worker", sessionID }
      };
      workers.push(workerNode);
      const root = dotRootByID.get(dotID);
      if (root) {
        root.counts.workers += 1;
        if (workerNode.graphStatus === "running") root.counts.running += 1;
        if (workerNode.graphStatus === "failed" || workerNode.graphStatus === "interrupted") root.counts.failed += 1;
        if (unread) root.counts.unread += 1;
      }
      delegationEdges.push({
        id: `dot->worker:${sessionID}`,
        from: `dot:${dotID}`,
        to: nodeID,
        kind: "delegation",
        direction: "out",
        status: delegationEdgeStatus(status),
        dispatchID,
        label: ""
      });
    }
  }
  workers.sort((a, b) => compareText(a.id, b.id));
  delegationEdges.sort((a, b) => compareText(a.id, b.id));

  const channelNodes = [];
  const channelEdges = [];
  const sortedChannelDefs = [...channelDefs.values()].sort((a, b) => compareText(a.id, b.id));
  for (const def of sortedChannelDefs) {
    const dotIDs = [...def.dotIDs].filter(id => dotByID.has(id)).sort(compareText);
    if (resolvedScope === "dot" && def.explicitDotIDs.length > 0 && dotIDs.length === 0) continue;
    const bindingStatus = normalizeBindingStatus(def.bindingStatus, dotIDs.length > 0);
    const channelNode = {
      id: def.id,
      kind: "channel",
      platform: def.platform,
      label: channelLabelOf(def),
      bindingStatus,
      dotIDs,
      external: true,
      graphStatus: channelGraphStatus(bindingStatus),
      detailKind: "channel",
      detailRef: { kind: "channel", platform: def.platform, chatKey: def.chatKey }
    };
    channelNodes.push(channelNode);
    for (const dotID of dotIDs) {
      const root = dotRootByID.get(dotID);
      if (root) root.channelIDs.push(def.id);
      channelEdges.push({
        id: `dot:${dotID}<->channel:${def.platform}:${def.shortKey}`,
        from: `dot:${dotID}`,
        to: def.id,
        kind: "channel",
        direction: "bidirectional",
        status: bindingStatus === "bound" ? "done" : bindingStatus === "error" ? "failed" : "pending",
        label: ""
      });
    }
  }
  channelEdges.sort((a, b) => compareText(a.id, b.id));

  const byStatusRaw = {};
  for (const worker of workers) {
    const key = worker.status || "pending";
    byStatusRaw[key] = (byStatusRaw[key] || 0) + 1;
  }
  const byStatus = {};
  for (const key of Object.keys(byStatusRaw).sort(compareText)) byStatus[key] = byStatusRaw[key];

  const dsl = {
    schema: DOT_TOPOLOGY_GRAPH_SCHEMA,
    scope: resolvedScope,
    roots,
    nodes: [...workers, ...channelNodes],
    edges: [...delegationEdges, ...channelEdges],
    counts: {
      dots: roots.length,
      workers: workers.length,
      channels: channelNodes.length,
      byStatus
    }
  };
  if (revision !== null && revision !== undefined) dsl.revision = revision;
  return dsl;
}

// ── 纯布局（零 DOM）：径向环 + 确定性分散簇 + 渠道外圈端点 ─────────────────

export const DOT_TOPOLOGY_LAYOUT = Object.freeze({
  pad: 40,
  minWidth: 320,
  minHeight: 180,
  dotW: 216,
  dotH: 64,
  workerW: 188,
  workerH: 44,
  channelW: 196,
  channelH: 48,
  nodeGap: 14,
  workerGap: 18,
  ringBaseSlots: 8,
  ringBaseRadius: 220,
  ringRadialGap: 130,
  channelGap: 72,
  clusterGap: 96
});

function boundaryAnchor(rect, targetX, targetY) {
  const cx = rect.x + rect.w / 2;
  const cy = rect.y + rect.h / 2;
  const dx = targetX - cx;
  const dy = targetY - cy;
  if (Math.abs(dx) < 1e-6 && Math.abs(dy) < 1e-6) return { x: Math.round(cx), y: Math.round(cy) };
  const tx = Math.abs(dx) > 1e-6 ? (rect.w / 2) / Math.abs(dx) : Infinity;
  const ty = Math.abs(dy) > 1e-6 ? (rect.h / 2) / Math.abs(dy) : Infinity;
  const t = Math.min(tx, ty);
  return {
    x: Math.round(cx + dx * t),
    y: Math.round(cy + dy * t)
  };
}

function layoutCluster(root, workers, localChannels) {
  const L = DOT_TOPOLOGY_LAYOUT;
  const sortedWorkers = [...workers].sort((a, b) => compareText(a.id, b.id));
  const sortedChannels = [...localChannels].sort((a, b) => compareText(a.id, b.id));
  const workerW = L.workerW;
  const workerH = L.workerH;
  const chord = Math.hypot(workerW + L.workerGap, workerH + L.workerGap);
  const localNodes = [];

  // Dot 中心固定在簇坐标原点 (0, 0)
  localNodes.push({
    node: root,
    kind: "dot",
    x: Math.round(-L.dotW / 2),
    y: Math.round(-L.dotH / 2),
    w: L.dotW,
    h: L.dotH
  });

  let cursor = 0;
  let ringIndex = 0;
  let prevRadius = 0;
  let maxWorkerRadius = 0;
  while (cursor < sortedWorkers.length) {
    const capacity = L.ringBaseSlots * (ringIndex + 1);
    const count = Math.min(capacity, sortedWorkers.length - cursor);
    const neededRadius = (count * chord) / (2 * Math.PI);
    const minRadius = ringIndex === 0 ? L.ringBaseRadius : prevRadius + L.ringRadialGap;
    const radius = Math.max(minRadius, neededRadius);
    for (let i = 0; i < count; i += 1) {
      const angle = -Math.PI / 2 + (2 * Math.PI * i) / count;
      const cx = radius * Math.cos(angle);
      const cy = radius * Math.sin(angle);
      localNodes.push({
        node: sortedWorkers[cursor + i],
        kind: "worker",
        x: Math.round(cx - workerW / 2),
        y: Math.round(cy - workerH / 2),
        w: workerW,
        h: workerH,
        ring: ringIndex,
        angle
      });
    }
    cursor += count;
    prevRadius = radius;
    maxWorkerRadius = Math.max(maxWorkerRadius, radius + Math.hypot(workerW, workerH) / 2);
    ringIndex += 1;
  }

  let minX = -L.dotW / 2;
  let maxX = L.dotW / 2;
  let minY = -L.dotH / 2;
  let maxY = L.dotH / 2;
  for (const item of localNodes) {
    if (item.kind !== "worker") continue;
    minX = Math.min(minX, item.x);
    maxX = Math.max(maxX, item.x + item.w);
    minY = Math.min(minY, item.y);
    maxY = Math.max(maxY, item.y + item.h);
  }

  // 只绑定本簇的渠道放在簇外侧（右扇区竖排），不压在 Worker 环上
  if (sortedChannels.length > 0) {
    const stackStep = L.channelH + L.nodeGap;
    const centerY = (minY + maxY) / 2;
    const firstCenterY = centerY - ((sortedChannels.length - 1) * stackStep) / 2;
    const centerX = maxX + L.channelGap + L.channelW / 2;
    sortedChannels.forEach((node, index) => {
      const yCenter = firstCenterY + index * stackStep;
      localNodes.push({
        node,
        kind: "channel",
        x: Math.round(centerX - L.channelW / 2),
        y: Math.round(yCenter - L.channelH / 2),
        w: L.channelW,
        h: L.channelH
      });
    });
    for (const item of localNodes) {
      if (item.kind !== "channel") continue;
      minX = Math.min(minX, item.x);
      maxX = Math.max(maxX, item.x + item.w);
      minY = Math.min(minY, item.y);
      maxY = Math.max(maxY, item.y + item.h);
    }
  }

  return {
    root,
    localNodes,
    workerCount: sortedWorkers.length,
    maxWorkerRadius,
    minX,
    maxX,
    minY,
    maxY,
    width: maxX - minX,
    height: maxY - minY
  };
}

// layoutDotTopologyGraph 是零 DOM 纯布局。坐标只由节点 ID/数量/稳定顺序决定：
// 不读 updatedAt/started_at/finished_at，不按状态重排；状态只影响颜色/图标。
export function layoutDotTopologyGraph(dsl, { width: requestedWidth = 0, height: requestedHeight = 0 } = {}) {
  const L = DOT_TOPOLOGY_LAYOUT;
  const roots = asArray(dsl?.roots);
  const nodes = asArray(dsl?.nodes);
  if (roots.length === 0) {
    return {
      width: Math.max(L.minWidth, Number(requestedWidth) || 0),
      height: Math.max(L.minHeight, Number(requestedHeight) || 0),
      nodes: [],
      edges: [],
      clusters: [],
      hitboxes: [],
      nodeByID: new Map(),
      groupByID: new Map(),
      groups: []
    };
  }

  const workers = nodes.filter(node => node?.kind === "worker");
  const channels = nodes.filter(node => node?.kind === "channel");
  const rootIDs = new Set(roots.map(root => root.rawID));
  const localChannelByDot = new Map();
  const globalChannels = [];
  for (const channel of channels) {
    const dotIDs = asArray(channel.dotIDs).filter(id => rootIDs.has(id));
    if (dotIDs.length === 1) {
      const dotID = dotIDs[0];
      if (!localChannelByDot.has(dotID)) localChannelByDot.set(dotID, []);
      localChannelByDot.get(dotID).push(channel);
    } else {
      globalChannels.push(channel);
    }
  }
  globalChannels.sort((a, b) => compareText(a.id, b.id));

  const clusters = roots.map(root => {
    const rootWorkers = workers.filter(worker => worker.dotID === root.rawID);
    return layoutCluster(root, rootWorkers, localChannelByDot.get(root.rawID) || []);
  });

  const columns = clusters.length <= 1 ? 1 : Math.ceil(Math.sqrt(clusters.length));
  const maxW = Math.max(1, ...clusters.map(cluster => cluster.width));
  const maxH = Math.max(1, ...clusters.map(cluster => cluster.height));
  const cellW = maxW + L.clusterGap;
  const cellH = maxH + L.clusterGap;

  const preLayouts = [];
  const clusterInfo = [];
  clusters.forEach((cluster, index) => {
    const col = index % columns;
    const row = Math.floor(index / columns);
    const cellX = col * cellW;
    const cellY = row * cellH;
    const dotCenterX = cellX + (maxW - cluster.width) / 2 - cluster.minX;
    const dotCenterY = cellY + (maxH - cluster.height) / 2 - cluster.minY;
    for (const local of cluster.localNodes) {
      preLayouts.push({
        ...local,
        x: local.x + dotCenterX,
        y: local.y + dotCenterY,
        clusterID: cluster.root.rawID
      });
    }
    clusterInfo.push({
      dotID: cluster.root.rawID,
      dotNodeID: cluster.root.id,
      label: cluster.root.label,
      cx: dotCenterX,
      cy: dotCenterY,
      radius: cluster.maxWorkerRadius,
      workerCount: cluster.workerCount,
      localNodes: cluster.localNodes,
      dotCenterX,
      dotCenterY
    });
  });

  // 多绑定 / 未绑定渠道放全局外圈（所有簇的最右侧），避免压在 Worker 环上
  let clusterMinX = Infinity;
  let clusterMaxX = -Infinity;
  let clusterMinY = Infinity;
  let clusterMaxY = -Infinity;
  for (const item of preLayouts) {
    clusterMinX = Math.min(clusterMinX, item.x);
    clusterMaxX = Math.max(clusterMaxX, item.x + item.w);
    clusterMinY = Math.min(clusterMinY, item.y);
    clusterMaxY = Math.max(clusterMaxY, item.y + item.h);
  }
  if (globalChannels.length > 0) {
    const stackStep = L.channelH + L.nodeGap;
    const centerY = (clusterMinY + clusterMaxY) / 2;
    const firstCenterY = centerY - ((globalChannels.length - 1) * stackStep) / 2;
    const centerX = clusterMaxX + L.channelGap + L.channelW / 2;
    globalChannels.forEach((channel, index) => {
      const yCenter = firstCenterY + index * stackStep;
      preLayouts.push({
        node: channel,
        kind: "channel",
        x: centerX - L.channelW / 2,
        y: yCenter - L.channelH / 2,
        w: L.channelW,
        h: L.channelH,
        clusterID: ""
      });
    });
  }

  let contentMinX = Infinity;
  let contentMaxX = -Infinity;
  let contentMinY = Infinity;
  let contentMaxY = -Infinity;
  for (const item of preLayouts) {
    contentMinX = Math.min(contentMinX, item.x);
    contentMaxX = Math.max(contentMaxX, item.x + item.w);
    contentMinY = Math.min(contentMinY, item.y);
    contentMaxY = Math.max(contentMaxY, item.y + item.h);
  }
  const contentW = contentMaxX - contentMinX;
  const contentH = contentMaxY - contentMinY;
  const targetW = Math.max(Number(requestedWidth) || 0, contentW + L.pad * 2, L.minWidth);
  const targetH = Math.max(Number(requestedHeight) || 0, contentH + L.pad * 2, L.minHeight);
  const shiftX = L.pad + (targetW - L.pad * 2 - contentW) / 2 - contentMinX;
  const shiftY = L.pad + (targetH - L.pad * 2 - contentH) / 2 - contentMinY;

  const layoutNodes = preLayouts.map(item => {
    const x = Math.round(item.x + shiftX);
    const y = Math.round(item.y + shiftY);
    return {
      ...item,
      x,
      y,
      cx: Math.round(x + item.w / 2),
      cy: Math.round(y + item.h / 2)
    };
  });
  const nodeByID = new Map(layoutNodes.map(item => [item.node.id, item]));

  const layoutClusters = clusterInfo.map(cluster => {
    const items = layoutNodes.filter(item => item.clusterID === cluster.dotID);
    let x1 = Infinity;
    let y1 = Infinity;
    let x2 = -Infinity;
    let y2 = -Infinity;
    for (const item of items) {
      x1 = Math.min(x1, item.x);
      y1 = Math.min(y1, item.y);
      x2 = Math.max(x2, item.x + item.w);
      y2 = Math.max(y2, item.y + item.h);
    }
    const dotLayout = layoutNodes.find(item => item.node.id === cluster.dotNodeID);
    return {
      dotID: cluster.dotID,
      dotNodeID: cluster.dotNodeID,
      label: cluster.label,
      x: x1,
      y: y1,
      w: x2 - x1,
      h: y2 - y1,
      cx: dotLayout ? dotLayout.cx : Math.round(cluster.cx + shiftX),
      cy: dotLayout ? dotLayout.cy : Math.round(cluster.cy + shiftY),
      radius: cluster.radius,
      workerCount: cluster.workerCount
    };
  });

  const layoutEdges = [];
  for (const edge of asArray(dsl?.edges)) {
    const fromItem = nodeByID.get(edge.from);
    const toItem = nodeByID.get(edge.to);
    if (!fromItem || !toItem) continue;
    const fromCenter = { x: fromItem.x + fromItem.w / 2, y: fromItem.y + fromItem.h / 2 };
    const toCenter = { x: toItem.x + toItem.w / 2, y: toItem.y + toItem.h / 2 };
    const start = boundaryAnchor(fromItem, toCenter.x, toCenter.y);
    const end = boundaryAnchor(toItem, fromCenter.x, fromCenter.y);
    let path;
    let arrow;
    if (edge.kind === "channel") {
      const dx = end.x - start.x;
      const dy = end.y - start.y;
      const dist = Math.max(1, Math.hypot(dx, dy));
      const px = -dy / dist;
      const py = dx / dist;
      const bend = Math.min(72, Math.max(22, dist * 0.18));
      path = {
        shape: "cubic",
        start,
        c1: { x: Math.round(start.x + dx * 0.33 + px * bend), y: Math.round(start.y + dy * 0.33 + py * bend) },
        c2: { x: Math.round(start.x + dx * 0.67 + px * bend), y: Math.round(start.y + dy * 0.67 + py * bend) },
        end
      };
      arrow = "both";
    } else {
      path = { shape: "line", start, end };
      arrow = "end";
    }
    layoutEdges.push({
      ...edge,
      path,
      fromAnchor: start,
      toAnchor: end,
      arrow,
      fromBox: { x: fromItem.x, y: fromItem.y, w: fromItem.w, h: fromItem.h },
      toBox: { x: toItem.x, y: toItem.y, w: toItem.w, h: toItem.h }
    });
  }

  const hitboxes = layoutNodes.map(item => ({
    id: item.node.id,
    kind: item.node.kind,
    x: item.x,
    y: item.y,
    w: item.w,
    h: item.h,
    width: item.w,
    height: item.h
  }));

  return {
    width: Math.round(targetW),
    height: Math.round(targetH),
    nodes: layoutNodes,
    edges: layoutEdges,
    clusters: layoutClusters,
    hitboxes,
    nodeByID,
    groupByID: new Map(),
    groups: []
  };
}

// ── 可访问文本镜像 + 点击路由映射（纯函数） ───────────────────────────────

export function dotTopologyChannelDetailText(dsl, channelNode) {
  if (!channelNode || channelNode.kind !== "channel") return "";
  const label = cleanText(channelNode.label, "渠道");
  const binding = CHANNEL_BINDING_LABELS[channelNode.bindingStatus] || cleanText(channelNode.bindingStatus, "状态未知");
  const rootByID = new Map();
  for (const root of asArray(dsl?.roots)) {
    rootByID.set(root.id, root);
    if (root.rawID) rootByID.set(root.rawID, root);
  }
  const names = asArray(channelNode.dotIDs)
    .map(id => cleanText(rootByID.get(id)?.label))
    .filter(Boolean);
  const bound = names.length > 0 ? `绑定 Dot：${names.join("、")}` : "尚未绑定 Dot";
  return `渠道绑定：${label} · ${binding} · ${bound}`;
}

export function dotTopologyAccessibleEntries(dsl) {
  const entries = [];
  for (const root of asArray(dsl?.roots)) {
    entries.push({
      id: root.id,
      kind: "dot",
      label: root.label,
      text: `Dot · ${root.label} · ${dotStatusView({ status: root.status })} · ${Number(root.counts?.workers) || 0} 个 Worker`
    });
  }
  for (const node of asArray(dsl?.nodes)) {
    if (node.kind === "worker") {
      const status = dotWorkerStatusLabel(node.status, "状态未知");
      const unread = node.unread ? " · 未读" : "";
      entries.push({
        id: node.id,
        kind: "worker",
        label: node.label,
        text: `Worker · ${node.label} · ${status}${unread}`
      });
    } else if (node.kind === "channel") {
      const binding = CHANNEL_BINDING_LABELS[node.bindingStatus] || node.bindingStatus || "状态未知";
      entries.push({
        id: node.id,
        kind: "channel",
        label: node.label,
        text: `渠道 · ${node.label} · ${binding}`
      });
    }
  }
  return entries;
}

// dotTopologyNodeAction 是点击/键盘选择的唯一路由映射（DOM 只在调用处落地）：
//   Worker -> 既有 jumpToWorkerSession（带 K 会话锚/摘要，保留返回面包屑）；
//   Dot    -> 打开 Dot 会话；Channel -> 展示绑定信息（不显示裸内部 id）。
export function dotTopologyNodeAction(node) {
  if (!node || typeof node !== "object") return null;
  if (node.kind === "worker") {
    const sessionID = cleanText(node.detailRef?.sessionID ?? node.rawID);
    if (!sessionID) return null;
    const keySessionID = cleanText(node.keySessionID);
    const origin = keySessionID
      ? { keySessionID, summary: cleanText(node.dispatchSummary) }
      : null;
    return { type: "open-worker", sessionID, origin };
  }
  if (node.kind === "dot") {
    const dotID = cleanText(node.detailRef?.dotID ?? node.rawID);
    if (!dotID) return null;
    return { type: "open-dot", dotID };
  }
  if (node.kind === "channel") {
    return {
      type: "show-channel",
      channelID: node.id,
      platform: cleanText(node.platform),
      detailRef: node.detailRef || null
    };
  }
  return null;
}

// ── 动效 diff（只含一次性 Feedback/Continuity，不产生循环效果） ─────────────

export function diffDotTopologyTransitions(prevSnapshot, layout, now = 0) {
  const nextSnapshot = new Map();
  const transitions = [];
  const items = asArray(layout?.nodes);
  const hasPrev = prevSnapshot instanceof Map && prevSnapshot.size > 0;
  for (const item of items) {
    const node = item?.node;
    if (!node) continue;
    nextSnapshot.set(node.id, {
      status: node.status,
      graphStatus: node.graphStatus,
      kind: node.kind
    });
    if (!hasPrev) continue;
    const prev = prevSnapshot.get(node.id);
    if (!prev) {
      transitions.push({
        kind: "spawn",
        nodeID: node.id,
        startedAt: now,
        durationMs: DOT_TOPOLOGY_MOTION.enterMs
      });
      continue;
    }
    if (prev.status !== node.status || prev.graphStatus !== node.graphStatus) {
      transitions.push({
        kind: "status-change",
        nodeID: node.id,
        fromStatus: prev.graphStatus,
        toStatus: node.graphStatus,
        startedAt: now,
        durationMs: DOT_TOPOLOGY_MOTION.statusMs
      });
    }
  }
  return { transitions, nextSnapshot };
}

// ── 渲染变体（只画 Dot 拓扑内容；视口/DPR/交互/清理全部由共享引擎负责） ─────

function renderDotTopologyEdges(ctx, layout, palette) {
  for (const edge of asArray(layout.edges)) {
    const path = edge.path;
    if (!path) continue;
    const statusMeta = palette.statuses[edge.status] || null;
    let color = palette.borderStrong;
    if (edge.kind === "channel") {
      color = edge.status === "done" ? palette.accent : statusMeta ? statusMeta.color : palette.muted;
    } else if (statusMeta && (edge.status === "running" || edge.status === "failed" || edge.status === "interrupted")) {
      color = statusMeta.border;
    }
    ctx.save();
    ctx.globalAlpha = edge.kind === "channel" ? 0.72 : 0.62;
    ctx.strokeStyle = color;
    ctx.lineWidth = edge.kind === "channel" ? 1.6 : 1.25;
    ctx.beginPath();
    ctx.moveTo(path.start.x, path.start.y);
    if (path.shape === "cubic") {
      ctx.bezierCurveTo(path.c1.x, path.c1.y, path.c2.x, path.c2.y, path.end.x, path.end.y);
    } else {
      ctx.lineTo(path.end.x, path.end.y);
    }
    ctx.stroke();
    const endPrev = path.shape === "cubic" ? path.c2 : path.start;
    if (Math.hypot(path.end.x - endPrev.x, path.end.y - endPrev.y) > 1) {
      drawArrowHead(ctx, path.end.x, path.end.y, Math.atan2(path.end.y - endPrev.y, path.end.x - endPrev.x), color, 5.5);
    }
    if (edge.kind === "channel") {
      const startNext = path.shape === "cubic" ? path.c1 : path.end;
      if (Math.hypot(path.start.x - startNext.x, path.start.y - startNext.y) > 1) {
        drawArrowHead(ctx, path.start.x, path.start.y, Math.atan2(path.start.y - startNext.y, path.start.x - startNext.x), color, 5.5);
      }
    }
    ctx.restore();
  }
}

function renderDotTopologyNode(frame, item) {
  const { ctx, palette, t, hovered, getEffect, paint } = frame;
  const node = item.node;
  const isDot = node.kind === "dot";
  const isChannel = node.kind === "channel";
  const isWorker = node.kind === "worker";
  const st = palette.statuses[node.graphStatus] || palette.statuses.pending;
  const isHover = hovered?.id === node.id;
  const spawn = getEffect(node.id, "spawn", t);
  const enter = spawn && !spawn.pending ? easeOutCubic(spawn.progress) : (spawn?.pending ? 0 : 1);
  const alpha = spawn ? (spawn.pending ? 0 : enter) : 1;
  const offsetY = spawn && !spawn.pending
    ? (1 - enter) * DOT_TOPOLOGY_MOTION.enterTranslatePx
    : 0;
  const statusFx = getEffect(node.id, "status-change", t);
  const activeStatusFx = statusFx && !statusFx.pending ? statusFx : null;
  const x = item.x;
  const y = item.y + offsetY;
  const w = item.w;
  const h = item.h;

  ctx.save();
  ctx.globalAlpha = alpha;

  // 卡片本体：真实状态底色 + 细描边（无单边粗条、无纯黑块）
  roundRectPath(ctx, x, y, w, h, 8);
  ctx.fillStyle = isDot ? palette.panel : palette.bg;
  ctx.fill();
  if (activeStatusFx) {
    const oldSt = palette.statuses[activeStatusFx.eff.fromStatus] || palette.statuses.pending;
    ctx.save();
    ctx.globalAlpha = alpha * (1 - activeStatusFx.progress) * 0.5;
    roundRectPath(ctx, x, y, w, h, 8);
    ctx.fillStyle = oldSt.tint;
    ctx.fill();
    ctx.restore();
    ctx.save();
    ctx.globalAlpha = alpha * activeStatusFx.progress * 0.5;
    roundRectPath(ctx, x, y, w, h, 8);
    ctx.fillStyle = st.tint;
    ctx.fill();
    ctx.restore();
  }

  const drawBorder = (color, lineWidth, borderAlpha) => {
    ctx.save();
    ctx.globalAlpha = alpha * borderAlpha;
    roundRectPath(ctx, x, y, w, h, 8);
    ctx.strokeStyle = color;
    ctx.lineWidth = lineWidth;
    if (!isDot && st.dashed) ctx.setLineDash([4, 3]);
    ctx.stroke();
    ctx.restore();
  };
  if (activeStatusFx) {
    const oldSt = palette.statuses[activeStatusFx.eff.fromStatus] || palette.statuses.pending;
    drawBorder(isHover ? palette.accent : oldSt.border, 1.25, 1 - activeStatusFx.progress);
    drawBorder(isHover ? palette.accent : st.border, isHover ? 2 : 1.25, activeStatusFx.progress);
  } else {
    drawBorder(isHover ? palette.accent : (isDot ? palette.borderStrong : st.border), isHover ? 2 : (isDot ? 1.5 : 1.25), 1);
  }

  const avatarSize = isDot ? 30 : 24;
  const ax = x + 10;
  const ay = y + Math.round((h - avatarSize) / 2);
  if (isChannel) {
    ctx.save();
    roundRectPath(ctx, ax, ay, avatarSize, avatarSize, 6);
    ctx.fillStyle = palette.surface2;
    ctx.fill();
    ctx.strokeStyle = palette.border;
    ctx.lineWidth = 1;
    ctx.stroke();
    drawRegistryIconOnCanvas(ctx, "globe", ax + 4, ay + 4, avatarSize - 8, st.color, paint);
    ctx.restore();
  } else {
    const avatarKey = node.avatarKey || (isDot ? node.label : node.role || node.label);
    drawRoleAvatarOnCanvas(ctx, avatarKey, ax, ay, avatarSize, palette, false);
  }

  const textX = ax + avatarSize + 9;
  const rightSlotW = isDot ? 54 : 26;
  const textMaxW = Math.max(18, w - (textX - x) - rightSlotW);
  ctx.textAlign = "left";
  ctx.textBaseline = "middle";
  ctx.font = `600 ${isDot ? 13 : 12}px ${palette.fontUI}`;
  ctx.fillStyle = palette.textStrong;
  const labelY = isDot && node.subtitle ? y + h / 2 - 7 : y + h / 2 + 0.5;
  ctx.fillText(truncateCanvasText(ctx, node.label, textMaxW), textX, labelY);
  if (isDot && node.subtitle) {
    ctx.font = `500 11px ${palette.fontUI}`;
    ctx.fillStyle = palette.muted;
    ctx.fillText(truncateCanvasText(ctx, node.subtitle, textMaxW), textX, y + h / 2 + 9);
  }

  if (isDot) {
    const countText = String(Number(node.counts?.workers) || 0);
    const pillW = Math.max(20, countText.length * 7 + 10);
    const pillH = 18;
    const px = x + w - 30 - pillW;
    const py = y + Math.round((h - pillH) / 2);
    ctx.save();
    roundRectPath(ctx, px, py, pillW, pillH, 9);
    ctx.fillStyle = palette.surface2;
    ctx.fill();
    ctx.font = `600 11px ${palette.fontMono}`;
    ctx.fillStyle = palette.muted;
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillText(countText, px + pillW / 2, py + pillH / 2 + 0.5);
    ctx.restore();
  }

  const iconSize = 16;
  const icx = x + w - 17;
  const icy = y + h / 2;
  ctx.save();
  ctx.translate(icx, icy);
  if (activeStatusFx) {
    const oldSt = palette.statuses[activeStatusFx.eff.fromStatus] || palette.statuses.pending;
    ctx.save();
    ctx.globalAlpha = alpha * (1 - activeStatusFx.progress);
    drawRegistryIconOnCanvas(ctx, oldSt.icon, -iconSize / 2, -iconSize / 2, iconSize, oldSt.color, paint);
    ctx.restore();
    ctx.save();
    ctx.globalAlpha = alpha * activeStatusFx.progress;
    drawRegistryIconOnCanvas(ctx, st.icon, -iconSize / 2, -iconSize / 2, iconSize, st.color, paint);
    ctx.restore();
  } else {
    drawRegistryIconOnCanvas(ctx, st.icon, -iconSize / 2, -iconSize / 2, iconSize, st.color, paint);
  }
  ctx.restore();

  if (isWorker && node.unread) {
    ctx.save();
    ctx.globalAlpha = alpha;
    ctx.beginPath();
    ctx.arc(x + w - 6, y + 8, 3, 0, Math.PI * 2);
    ctx.fillStyle = palette.accent;
    ctx.fill();
    ctx.restore();
  }

  ctx.restore();
}

function renderDotTopologyFrame(frame) {
  const { ctx, layout, palette } = frame;
  ctx.save();
  renderDotTopologyEdges(ctx, layout, palette);
  for (const item of asArray(layout.nodes)) renderDotTopologyNode(frame, item);
  ctx.restore();
}

function dotTopologyAriaLabel(dsl) {
  const counts = dsl?.counts || {};
  return `Dot 放射拓扑图：${Number(counts.dots) || 0} 个 Dot、${Number(counts.workers) || 0} 个 Worker、${Number(counts.channels) || 0} 个渠道；无时间轴`;
}

function buildAccessibleList(host, dsl, onSelectNode) {
  const doc = host.ownerDocument || globalThis.document;
  if (!doc?.createElement) return null;
  const nodeByID = new Map();
  for (const root of asArray(dsl?.roots)) nodeByID.set(root.id, root);
  for (const node of asArray(dsl?.nodes)) nodeByID.set(node.id, node);
  const list = doc.createElement("ul");
  list.className = "dot-topology-list";
  list.setAttribute("aria-label", "Dot 拓扑节点列表");
  for (const entry of dotTopologyAccessibleEntries(dsl)) {
    const item = doc.createElement("li");
    item.className = "dot-topology-list-item";
    const button = doc.createElement("button");
    button.type = "button";
    button.className = "dot-topology-list-button";
    button.dataset.topologyNodeKind = entry.kind;
    button.dataset.topologyNode = entry.id;
    button.setAttribute("aria-label", entry.text);
    button.title = entry.text;
    button.textContent = entry.text;
    button.addEventListener("click", () => {
      const node = nodeByID.get(entry.id);
      if (node && typeof onSelectNode === "function") onSelectNode(node);
    });
    item.appendChild(button);
    list.appendChild(item);
  }
  host.appendChild(list);
  return list;
}

// mountDotTopologyGraphCanvas 用同一份共享 Canvas 引擎挂载 Dot 拓扑：
//   · layout 由调用方传入（或现算）；renderFrame/hit-test/zoom/DPR/事件清理都走
//     subagent-graph.js 的 mountSubagentGraphCanvas 可插拔变体；
//   · 旁/下生成 DOM 可访问列表镜像（按钮键盘可达，点击走同一路由回调）；
//   · Canvas 自身 role="img" + aria-label，空态由调用方渲染。
export function mountDotTopologyGraphCanvas(host, dsl, options = {}) {
  if (!host || !dsl || asArray(dsl.roots).length === 0) return null;
  const layout = options.layout || layoutDotTopologyGraph(dsl, {
    width: options.width,
    height: options.height
  });
  const oldList = host.querySelector?.(".dot-topology-list");
  if (oldList?.remove) oldList.remove();

  const adapterDSL = {
    schema: DOT_TOPOLOGY_GRAPH_SCHEMA,
    mode: "dot",
    scope: dsl.scope,
    counts: dsl.counts
  };
  const handle = mountSubagentGraphCanvas(host, adapterDSL, {
    zoom: options.zoom ?? 1,
    viewport: options.viewport ?? null,
    reducedMotion: options.reducedMotion,
    playbackRate: 1,
    onSelectNode: options.onSelectNode,
    onSelectGroup: null,
    onHover: options.onHover,
    variant: {
      layout,
      canvasClassName: "subagent-graph-canvas dot-topology-canvas",
      canvasStateKey: "_dotTopologyAnimState",
      canvasCleanupKey: "_dotTopologyCleanup",
      ariaLabel: dotTopologyAriaLabel(dsl),
      diffTransitions: (prevSnapshot, nextLayout, now) => diffDotTopologyTransitions(prevSnapshot, nextLayout, now),
      renderFrame: frame => renderDotTopologyFrame(frame),
      hasContinuousAnimation: () => false,
      effectDurations: {
        spawn: DOT_TOPOLOGY_MOTION.enterMs,
        "status-change": DOT_TOPOLOGY_MOTION.statusMs
      }
    }
  });
  if (!handle) return null;
  const list = buildAccessibleList(host, dsl, options.onSelectNode);
  const destroy = () => {
    list?.remove?.();
    handle.destroy?.();
  };
  return {
    ...handle,
    list,
    destroy
  };
}
