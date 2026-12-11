// agent-tree.js — 主区左上角的代理树索引（project → mainagent → 里程碑 → subagent）。
//
// 生态位：主区会话页左上的"文件系统式树索引"。节点点击由 app.js 路由到中间主区的
// 子代理会话；swarm 时左栏的子代理拓扑与这棵树消费**同一份**拓扑投影。
//
// 单一实现纪律（AGENTS §8）：
//   · 归一化与里程碑分组只复用 subagent-graph.js 的 buildSubagentGraphDSL；
//   · 层级树轨只复用 tree-fork.js 的 treeRowAttrs，不画第二套字符画；
//   · 状态文案复用 subagent-graph.js 的 ganttStatusMeta（五态词表只有一份）。
//
// 边界：纯模型 + HTML 字符串；import 期不访问 window / document。节点身份
// （sessionID）只从 snapshot 的 subagent_tree / teamwork_board.work_items /
// work_table 读取，不从 label 或顺序猜。

import { escapeHtml } from "./components.js";
import { buildSubagentGraphDSL, ganttStatusMeta } from "./subagent-graph.js";
import { treeRowAttrs } from "./tree-fork.js";

const KIND_ICON = Object.freeze({
  project: "folder",
  mainagent: "subagents",
  milestone: "milestone",
  subagent: "subagents"
});

function clean(value) {
  return String(value ?? "").trim();
}

// resolveSessionLabel 是主代理标题的显示判据：别名 > 会话名 > 目录行 > 「主会话」。
// 不返回裸 session id（身份只做 binding/存储键，不做展示正文）。
function resolveSessionLabel(session, sessions) {
  const direct = clean(session?.meta?.alias) || clean(session?.name);
  if (direct) return direct;
  const id = clean(session?.id);
  const rows = Array.isArray(sessions) ? sessions : [];
  const row = id ? rows.find(item => clean(item?.id) === id) : null;
  return clean(row?.meta?.alias) || clean(row?.name) || "主会话";
}

function indexSubagentNodes(nodes, out = new Map()) {
  for (const node of Array.isArray(nodes) ? nodes : []) {
    if (!node || typeof node !== "object") continue;
    const id = clean(node.id);
    if (id) out.set(id, node);
    indexSubagentNodes(node.children, out);
  }
  return out;
}

function indexWorkItems(teamworkBoard, workTable) {
  const out = new Map();
  for (const item of Array.isArray(teamworkBoard?.work_items) ? teamworkBoard.work_items : []) {
    const id = clean(item?.id);
    if (id) out.set(id, item);
  }
  for (const row of Array.isArray(workTable) ? workTable : []) {
    if (!row || typeof row !== "object") continue;
    const sourceID = clean(row.source_id) || clean(row.id).replace(/^subagent:/, "");
    if (sourceID && !out.has(sourceID)) out.set(sourceID, row);
  }
  return out;
}

function makeNode({ kind, key, label, status, sessionID = "", nodeID = "", path, children = [] }) {
  return { kind, key, label, status, sessionID, nodeID, path, children };
}

// buildAgentTree 把快照投影成四层代理树（根 = project 节点）。
//
//   workspace/session/sessions/teamworkBoard/subagentTree/workTable 都来自**同一份**
//   Snapshot；dsl 可由调用方预先算好传入，避免同帧重复投影（app.js 与 swarm 画布共用）。
export function buildAgentTree({
  workspace = null,
  session = null,
  sessions = [],
  teamworkBoard = null,
  subagentTree = [],
  workTable = [],
  dsl: providedDSL = null
} = {}) {
  const dsl = providedDSL || buildSubagentGraphDSL({ teamworkBoard, subagentTree, workTable });
  const sessionID = clean(session?.id);
  const projectLabel = clean(workspace?.name) || "当前项目";
  const hasAnything = Boolean(sessionID) || Boolean(clean(workspace?.name)) || Boolean(clean(workspace?.id)) || dsl.mode !== "empty";
  if (!hasAnything) return null;

  const mainLabel = resolveSessionLabel(session, sessions);
  const rootStatus = dsl.root?.status || "pending";
  const project = makeNode({
    kind: "project",
    key: `project:${clean(workspace?.id) || "current"}`,
    label: projectLabel,
    status: rootStatus,
    path: [projectLabel]
  });
  const mainagent = makeNode({
    kind: "mainagent",
    key: sessionID ? `main:${sessionID}` : "main:current",
    label: mainLabel,
    status: rootStatus,
    sessionID,
    nodeID: dsl.root?.id || "",
    path: [projectLabel, mainLabel]
  });
  project.children = [mainagent];

  // 里程碑层：分组 ID 与里程碑节点一一对应（DSL 的 groups 是唯一分组判据）。
  const milestoneByGroupID = new Map();
  for (const group of Array.isArray(dsl.groups) ? dsl.groups : []) {
    const milestone = makeNode({
      kind: "milestone",
      key: group.id,
      label: group.title,
      status: group.status,
      nodeID: clean(group.detailID || group.rawID),
      path: [...mainagent.path, group.title]
    });
    milestoneByGroupID.set(group.id, milestone);
    mainagent.children.push(milestone);
  }

  // 子代理层：节点身份来自 raw 投影；分组/父子关系来自 DSL（不另做归一化）。
  const rawSubagents = indexSubagentNodes(subagentTree);
  const workItemByID = indexWorkItems(teamworkBoard, workTable);
  const hierarchyParent = new Map();
  for (const edge of Array.isArray(dsl.edges) ? dsl.edges : []) {
    if (edge?.kind !== "hierarchy") continue;
    if (!hierarchyParent.has(edge.to)) hierarchyParent.set(edge.to, edge.from);
  }
  const subagentByDSLID = new Map();
  for (const dslNode of Array.isArray(dsl.nodes) ? dsl.nodes : []) {
    if (!dslNode || dslNode.kind !== "subagent" || dslNode.id === dsl.root?.id) continue;
    const rawID = clean(dslNode.rawID || dslNode.detailID);
    const rawNode = rawSubagents.get(rawID) || workItemByID.get(rawID) || null;
    const node = makeNode({
      kind: "subagent",
      key: dslNode.id,
      label: clean(dslNode.label) || rawID || dslNode.id,
      status: dslNode.status || "pending",
      sessionID: clean(rawNode?.session_id),
      nodeID: rawID || clean(dslNode.detailID),
      path: []
    });
    subagentByDSLID.set(dslNode.id, node);

    const group = dslNode.groupID ? milestoneByGroupID.get(dslNode.groupID) : null;
    const parentKey = hierarchyParent.get(dslNode.id) || "";
    const parentSubagent = parentKey && parentKey !== dsl.root?.id ? subagentByDSLID.get(parentKey) : null;
    const parent = group || parentSubagent || mainagent;
    node.path = [...parent.path, node.label];
    parent.children.push(node);
  }

  return project;
}

// flattenAgentTree 深度优先给出渲染行：depth / isLast / ancestorHasMore
// （最后一项直接喂 tree-fork 的 treeRowAttrs，轨道几何只有一份）。
export function flattenAgentTree(tree, out = []) {
  if (!tree) return out;
  const walk = (node, depth, isLast, ancestorHasMore) => {
    out.push({ node, depth, isLast, ancestorHasMore });
    const children = Array.isArray(node.children) ? node.children : [];
    for (let index = 0; index < children.length; index += 1) {
      const childIsLast = index === children.length - 1;
      const childAncestors = depth === 0 ? [] : [...ancestorHasMore, !isLast];
      walk(children[index], depth + 1, childIsLast, childAncestors);
    }
  };
  walk(tree, 0, true, []);
  return out;
}

// agentTreeSignature 是幂等 DOM 写入的输入签名：只含可见字段与结构（不含 path）。
export function agentTreeSignature(tree) {
  if (!tree) return "";
  return JSON.stringify(tree, ["kind", "key", "label", "status", "sessionID", "nodeID", "children"]);
}

// findAgentNode 是节点路由的唯一查找口（树 key = DSL 节点 id；点击与 canvas 共用）。
export function findAgentNode(tree, key) {
  const target = clean(key);
  if (!tree || !target) return null;
  for (const row of flattenAgentTree(tree)) {
    if (row.node.key === target) return row.node;
  }
  return null;
}

// agentTreeHasSwarm 是「swarm 是否活跃」的唯一判据：树里出现里程碑或 subagent。
// 左栏 swarm 导航项的显隐、首次自动激活都只读这一处。
export function agentTreeHasSwarm(tree) {
  if (!tree) return false;
  return flattenAgentTree(tree).some(row => row.node.kind === "milestone" || row.node.kind === "subagent");
}

// renderAgentTreeHTML 渲染文件系统式树行；空树返回空串（不留空壳）。
export function renderAgentTreeHTML(tree, { activeKey = "" } = {}) {
  if (!tree) return "";
  const active = clean(activeKey);
  return flattenAgentTree(tree).map(({ node, depth, isLast, ancestorHasMore }) => {
    const attrs = treeRowAttrs({ depth, isLast, ancestorHasMore });
    const style = attrs.style ? `${attrs.style};--tf-pad:8px` : "--tf-pad:8px";
    const current = active && node.key === active ? ' aria-current="true"' : "";
    const statusLabel = ganttStatusMeta(node.status).label;
    return `<button type="button" class="${attrs.className} agent-tree-row is-${escapeHtml(node.kind)}" style="${style}" data-agent-kind="${escapeHtml(node.kind)}" data-agent-key="${escapeHtml(node.key)}" data-agent-session="${escapeHtml(node.sessionID)}" data-agent-node="${escapeHtml(node.nodeID)}" aria-level="${depth + 1}"${current}>`
      + `<span class="agent-tree-icon" data-icon="${KIND_ICON[node.kind] || "subagents"}" data-icon-size="13" aria-hidden="true"></span>`
      + `<span class="agent-tree-label">${escapeHtml(node.label)}</span>`
      + `<span class="agent-tree-status is-${escapeHtml(node.status)}" title="${escapeHtml(statusLabel)}"></span>`
      + "</button>";
  }).join("");
}
