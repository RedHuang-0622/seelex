import { treeRowAttrs } from "./tree-fork.js";

const NODE_STATUSES = new Set([
  "pending", "queued", "running", "worktree_creating", "rebasing", "merging", "completed", "failed", "aborted",
  "skipped", "canceled", "panicked"
]);

// PLAN_TREE_INDENT 是 Plan 树 / 子代理树的层距（树轨由 tree-fork 画，12px 在
// 窄栏与弹窗里都不会把节点卡推得太靠右）。
const PLAN_TREE_INDENT = 12;

const PLAN_STATUSES = new Set(["pending", "running", "completed", "failed", "aborted"]);
const FAILURE_STATUSES = new Set(["failed", "aborted", "canceled", "panicked"]);
const DONE_STATUSES = new Set(["completed", "skipped"]);
const ACTIVE_STATUSES = new Set(["queued", "running", "worktree_creating", "rebasing", "merging"]);

// 工具消息前的小型内联 SVG（避免在数据密集的终端气质界面里引入 emoji）。
const TOOL_ICON = '<svg class="node-msg-tool-icon" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z"/></svg>';

export function planToDSL(plan) {
  if (!isRecord(plan)) return null;

  const nodes = [];
  const nodeByID = new Map();
  const keyCounts = new Map();

  const visit = (input, parentKey = "", inheritedDepth = 0) => {
    if (!Array.isArray(input)) return;
    input.forEach((rawNode, index) => {
      if (!isRecord(rawNode)) return;
      const id = textValue(rawNode.id);
      const baseKey = id || `${parentKey || "root"}/${index + 1}`;
      const key = uniqueKey(baseKey, keyCounts);
      const explicitDepth = finiteNumber(rawNode.depth);
      const node = {
        type: "node",
        key,
        id,
        parentKey,
        label: textValue(rawNode.label, id || `Step ${nodes.length + 1}`),
        kind: textValue(rawNode.kind, "auto"),
        status: normalizeStatus(rawNode.status, NODE_STATUSES),
        depth: Math.max(0, Math.min(explicitDepth ?? inheritedDepth, 12)),
        elapsed: textValue(rawNode.elapsed),
        output: textValue(rawNode.output),
        events: normalizeNodeEvents(rawNode.events),
        toolEvents: normalizeToolEvents(rawNode.tool_events),
        incoming: [],
        outgoing: []
      };
      nodes.push(node);
      if (id && !nodeByID.has(id)) nodeByID.set(id, node);
      visit(rawNode.children, key, node.depth + 1);
    });
  };
  visit(plan.nodes);

  const edgeCounts = new Map();
  const edges = [];
  if (Array.isArray(plan.edges)) {
    plan.edges.forEach((rawEdge, index) => {
      if (!isRecord(rawEdge)) return;
      const from = textValue(rawEdge.from);
      const to = textValue(rawEdge.to);
      if (!from && !to) return;
      const label = textValue(rawEdge.label);
      const condition = structuredText(rawEdge.condition);
      const source = nodeByID.get(from);
      const target = nodeByID.get(to);
      const baseKey = `${from || "?"}->${to || "?"}${label ? `:${label}` : ""}`;
      const edge = {
        type: "edge",
        key: uniqueKey(baseKey || `edge-${index + 1}`, edgeCounts),
        from,
        to,
        label,
        condition,
        targetLabel: target?.label || "", // 节点内嵌分支的目标名（Dify 树语义）
        status: edgeDisplayStatus(source?.status, target?.status),
        dangling: !source || !target
      };
      edges.push(edge);
      // Dify 式图语义：节点持有完整上下游边对象（非 key 摘要）——
      // 渲染时节点内嵌分支（outgoing 目标/条件/并行）与依赖（incoming）。
      if (source) source.outgoing.push(edge);
      if (target) target.incoming.push(edge);
    });
  }

  // 树状布局（W2）：DAG 归一化为树——拓扑分层 + 主路径树 + 旁路标记。
  layoutPlanTree(nodes, edges);

  const progress = clamp(finiteNumber(plan.progress) ?? 0, 0, 1);
  const entryNodeID = textValue(plan.entry_node_id);
  const name = textValue(plan.name, entryNodeID || "Plan");
  const status = normalizeStatus(plan.status, PLAN_STATUSES);
  // 门禁模式：plan_run 在途（status=running）时节点打勾来自执行事件投影，徽标
  // 显示 PLAN RUN；其余状态是 tasklist 门禁——主代理串行执行，节点打勾来自
  // task_check_node，徽标显示 TASKLIST。
  const mode = status === "running" ? "plan" : "tasklist";
  return {
    schema: "seelex.plan/v1",
    type: "plan",
    key: entryNodeID || name || "plan",
    name,
    entryNodeID,
    mode,
    status,
    progress,
    progressPercent: Math.round(progress * 100),
    elapsed: textValue(plan.elapsed),
    nodes,
    edges
  };
}

// layoutPlanTree 把 Plan DAG 归一化为树状布局（层级缩进 + 连线渲染）：
//
//  1. 分层：从无入边根节点做 Kahn 拓扑遍历，level = 到根的最长路径层数；
//  2. 主路径：多入边节点（菱形 join）的树父节点取"入边源中层最深者"（并列
//     取边序第一个），其余入边记为旁路（sideRefs → 渲染"旁路"chip）——节点
//     只渲染一次（主路径树 + 旁路引用），不死循环；
//  3. 深度沿主路径递推（visited 防环；Kahn 未访问的环内节点按根处理）；
//  4. 树轨：treeIsLast（末子 → 圆角弯头）+ treeAncestors（各层祖先是否续行），
//     由 tree-fork.js 画成缩进轨（不再生成竖线与分支符号拼的字符画）。
//
// 无 edges 时保留 children 嵌套深度（旧契约：嵌套 children 即层级）。
// 副作用：改写每个 node 的 depth/treeParentID/sideRefs/treeIsLast/treeAncestors，
// 并按 (depth, 原序) 稳定排序 nodes（树序渲染；reconcile key 不受影响）。
function layoutPlanTree(nodes, edges) {
  const byID = new Map();
  nodes.forEach(node => byID.set(node.id, node));
  // 没有"可用边"（全悬垂）时回退 children 嵌套深度（旧契约）。
  if (!edges.some(edge => byID.has(edge.from) && byID.has(edge.to))) return;
  const indegree = new Map(nodes.map(node => [node.id, 0]));
  const out = new Map(nodes.map(node => [node.id, []]));
  edges.forEach(edge => {
    if (!byID.has(edge.from) || !byID.has(edge.to)) return;
    indegree.set(edge.to, indegree.get(edge.to) + 1);
    out.get(edge.from).push(edge);
  });

  // 1) 拓扑分层（Kahn；level = 到根的最长路径）。
  const level = new Map(nodes.map(node => [node.id, 0]));
  const queue = nodes.filter(node => !indegree.get(node.id)).map(node => node.id);
  const visited = new Set();
  while (queue.length) {
    const id = queue.shift();
    if (visited.has(id)) continue;
    visited.add(id);
    out.get(id).forEach(edge => {
      const remaining = indegree.get(edge.to) - 1;
      indegree.set(edge.to, remaining);
      level.set(edge.to, Math.max(level.get(edge.to), level.get(id) + 1));
      if (remaining === 0) queue.push(edge.to);
    });
  }

  // 2) 主路径父节点 + 旁路入边。
  const treeParentOf = new Map(); // id → 树父节点 id
  const sideRefsOf = new Map();   // id → [旁路边]
  nodes.forEach(node => {
    const incoming = edges.filter(edge => edge.to === node.id && byID.has(edge.from));
    if (!incoming.length) return;
    let best = incoming[0];
    let bestLevel = -1;
    const rest = [];
    incoming.forEach(edge => {
      const fromLevel = level.get(edge.from) ?? -1;
      if (fromLevel > bestLevel) {
        if (bestLevel >= 0) rest.push(best);
        best = edge;
        bestLevel = fromLevel;
      } else {
        rest.push(edge);
      }
    });
    treeParentOf.set(node.id, best.from);
    sideRefsOf.set(node.id, rest);
  });

  // 3) 深度沿主路径递推（visited 防环 → 环内节点按根处理）。
  const depth = new Map();
  const computeDepth = (id, path) => {
    if (depth.has(id)) return depth.get(id);
    if (path.has(id)) return 0;
    path.add(id);
    const parent = treeParentOf.get(id);
    const value = parent ? computeDepth(parent, path) + 1 : 0;
    depth.set(id, value);
    path.delete(id);
    return value;
  };
  nodes.forEach(node => computeDepth(node.id, new Set()));

  // 4) 树轨：父级续行（父有后继兄弟 → 该层竖线穿透子树）+ 自身"是否末子"
  //    （末子圆角弯头 / 非末子整行竖线）。拓扑一律交给 tree-fork 画，不再生成
  //    竖线与分支符号拼的字符画——字符画既撑不出真实分叉，也没法随主题换色。
  const childrenOf = new Map();
  treeParentOf.forEach((parent, id) => {
    if (!childrenOf.has(parent)) childrenOf.set(parent, []);
    childrenOf.get(parent).push(id);
  });
  const rails = new Map(); // id → {isLast, ancestorHasMore}
  nodes.forEach(node => {
    if (!visited.has(node.id)) return; // 环内/不可达：扁平处理（无树轨）
    const continuations = []; // 逐层往上：第 k 项 = 深度 (depth-k) 的节点是否还有后继兄弟
    let isLast = true;
    let id = node.id;
    let parent = treeParentOf.get(id);
    const seen = new Set(); // 防环：主路径链进入环时截断
    let first = true;
    while (parent && !seen.has(id)) {
      seen.add(id);
      const siblings = childrenOf.get(parent) || [];
      if (first) {
        isLast = siblings[siblings.length - 1] === id;
        first = false;
      }
      continuations.push(siblings.some(sibling => sibling !== id));
      id = parent;
      parent = treeParentOf.get(id);
    }
    // continuations[0] 是自身层，[1..] 依次是父级、祖父级……；树轨关心的是
    // 「祖先是否续行」，按深度升序排（level 0 = 最外层祖先）。
    rails.set(node.id, { isLast, ancestorHasMore: continuations.slice(1).reverse() });
  });

  nodes.forEach(node => {
    if (!visited.has(node.id)) {
      // 环内/不可达节点：按根扁平处理（不参与主路径树，避免死循环）。
      node.depth = 0;
      node.treeParentID = "";
      node.sideRefs = [];
      node.treeIsLast = true;
      node.treeAncestors = [];
      return;
    }
    const rail = rails.get(node.id) || { isLast: true, ancestorHasMore: [] };
    node.depth = Math.min(depth.get(node.id) ?? 0, 12);
    node.treeParentID = treeParentOf.get(node.id) || "";
    node.sideRefs = (sideRefsOf.get(node.id) || []).map(edge => ({
      key: edge.key,
      from: edge.from,
      label: edge.label || edge.condition || ""
    }));
    node.treeIsLast = rail.isLast;
    node.treeAncestors = rail.ancestorHasMore;
  });
  // 树序渲染：按 (depth, 原序) 稳定排序（reconcile key 不变，仅移动 DOM）。
  const order = new Map(nodes.map((node, index) => [node.key, index]));
  nodes.sort((left, right) => (left.depth - right.depth) || (order.get(left.key) - order.get(right.key)));
}

export function renderPlanDSL(dsl) {
  if (!dsl) return "";
  const status = statusToken(dsl.status);
  return `<section class="plan-board is-${status}" data-plan-board data-plan-key="${escapeHTML(dsl.key)}" data-plan-status="${status}">
    <header class="plan-board-header">
      <span class="plan-board-icon" aria-hidden="true">◇</span>
      <strong data-plan-field="name">${escapeHTML(dsl.name)}</strong>
      <span class="plan-mode is-${statusToken(dsl.mode)}" data-plan-field="mode" title="${modeTitle(dsl.mode)}">${escapeHTML(modeLabel(dsl.mode))}</span>
      <span class="plan-status is-${status}" data-plan-field="status">${escapeHTML(statusLabel(dsl.status))}</span>
      <span class="plan-board-meta" data-plan-field="progress-label">${dsl.progressPercent}%</span>
      <span class="plan-board-elapsed${dsl.elapsed ? "" : " hidden"}" data-plan-field="elapsed">${escapeHTML(dsl.elapsed)}</span>
    </header>
    <div class="plan-board-progress" role="progressbar" aria-label="Plan progress" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${dsl.progressPercent}">
      <div class="plan-board-bar" data-plan-field="progress-bar" style="width:${dsl.progressPercent}%"></div>
    </div>
    <div class="plan-dsl-summary"><span>${dsl.nodes.length} nodes</span><span>${dsl.edges.length} edges</span><span data-plan-field="entry">entry: ${escapeHTML(dsl.entryNodeID || "—")}</span></div>
    <div class="plan-dsl-nodes" data-plan-nodes>${dsl.nodes.map(renderNode).join("") || '<div class="plan-dsl-empty">No plan nodes</div>'}</div>
    ${renderPlanInstrumentation(dsl)}
    <section class="plan-edge-section${dsl.edges.length ? "" : " hidden"}" data-plan-edge-section>
      <div class="plan-edge-title">Dependencies</div>
      <div class="plan-edge-list" data-plan-edges>${dsl.edges.map(renderEdge).join("")}</div>
    </section>
  </section>`;
}

export function reconcilePlanDSL(container, dsl) {
  if (!container) return;
  if (!dsl) {
    container.className = "plan-view muted";
    container.removeAttribute("data-plan-key");
    container.textContent = "暂无执行计划";
    return;
  }

  container.className = "plan-view";
  const board = container.querySelector("[data-plan-board]");
  if (!board || board.dataset.planKey !== dsl.key) {
    container.innerHTML = renderPlanDSL(dsl);
    container.dataset.planKey = dsl.key;
    return;
  }

  container.dataset.planKey = dsl.key;
  updateBoard(board, dsl);
}

function updateBoard(board, dsl) {
  const status = statusToken(dsl.status);
  board.className = `plan-board is-${status}`;
  board.dataset.planStatus = status;
  setText(board, "name", dsl.name);
  setMode(board, dsl.mode);
  setText(board, "status", statusLabel(dsl.status));
  const statusElement = board.querySelector('[data-plan-field="status"]');
  if (statusElement) statusElement.className = `plan-status is-${status}`;
  setText(board, "progress-label", `${dsl.progressPercent}%`);
  setText(board, "elapsed", dsl.elapsed);
  const elapsed = board.querySelector('[data-plan-field="elapsed"]');
  elapsed?.classList.toggle("hidden", !dsl.elapsed);
  setText(board, "entry", `entry: ${dsl.entryNodeID || "—"}`);

  const progress = board.querySelector(".plan-board-progress");
  progress?.setAttribute("aria-valuenow", String(dsl.progressPercent));
  const bar = board.querySelector('[data-plan-field="progress-bar"]');
  if (bar) bar.style.width = `${dsl.progressPercent}%`;

  const summary = board.querySelector(".plan-dsl-summary");
  if (summary) {
    const spans = summary.querySelectorAll("span");
    if (spans[0]) spans[0].textContent = `${dsl.nodes.length} nodes`;
    if (spans[1]) spans[1].textContent = `${dsl.edges.length} edges`;
  }

  const nodeList = board.querySelector("[data-plan-nodes]");
  if (nodeList) reconcileKeyedList(nodeList, dsl.nodes, "planNodeKey", renderNode, updateNode);
  const instrumentation = board.querySelector("[data-plan-instrumentation]");
  if (instrumentation) instrumentation.outerHTML = renderPlanInstrumentation(dsl);
  const edgeSection = board.querySelector("[data-plan-edge-section]");
  edgeSection?.classList.toggle("hidden", dsl.edges.length === 0);
  const edgeList = board.querySelector("[data-plan-edges]");
  if (edgeList) reconcileKeyedList(edgeList, dsl.edges, "planEdgeKey", renderEdge, updateEdge);
}

function reconcileKeyedList(list, items, datasetKey, renderItem, updateItem) {
  const existing = new Map(Array.from(list.children)
    .filter(element => element.dataset?.[datasetKey])
    .map(element => [element.dataset[datasetKey], element]));
  const used = new Set();

  items.forEach(item => {
    let element = existing.get(item.key);
    if (!element) element = elementFromHTML(list.ownerDocument, renderItem(item));
    if (!element) return;
    updateItem(element, item);
    list.append(element);
    used.add(item.key);
  });

  existing.forEach((element, key) => {
    if (!used.has(key)) element.remove();
  });

  const empty = list.querySelector(":scope > .plan-dsl-empty");
  if (items.length) empty?.remove();
  else if (!empty) list.insertAdjacentHTML("beforeend", '<div class="plan-dsl-empty">No plan nodes</div>');
}

function renderNode(node) {
  const status = statusToken(node.status);
  const output = outputSummary(node.output);
  const branches = renderOutgoing(node);
  const sideRefs = renderSideRefs(node);
  const rail = planNodeRail(node);
  return `<article class="${rail.className} plan-dsl-node is-${status}" data-plan-node-key="${escapeHTML(node.key)}" data-plan-node-open="${escapeHTML(node.key)}" data-plan-status="${status}" data-plan-tree-depth="${node.depth}" style="${rail.style}" tabindex="0" role="button" aria-label="查看节点 ${escapeHTML(node.label)} 的详情">
    <span class="plan-dot">${escapeHTML(statusSymbol(node.status))}</span>
    <div class="plan-node-card">
      <header class="plan-node-head">
        <strong data-plan-node-field="label" title="${escapeHTML(node.label)}">${escapeHTML(node.label)}</strong>
        <span class="plan-kind" data-plan-node-field="kind">${escapeHTML(node.kind)}</span>
        <span class="plan-branch${node.outgoing.length > 1 ? "" : " hidden"}" data-plan-node-field="branch">fork ×${node.outgoing.length}</span>
        <span class="plan-dur${node.elapsed ? "" : " hidden"}" data-plan-node-field="elapsed">${escapeHTML(node.elapsed)}</span>
        <span data-plan-node-detail-slot>${renderDetailButton(node)}</span>
      </header>
      <div class="plan-node-deps${node.incoming.length ? "" : " hidden"}" data-plan-node-field="deps">${renderDependencies(node)}</div>
      ${branches ? `<div class="plan-node-branches" data-plan-node-field="branches">${branches}</div>` : ""}
      <div class="plan-node-side${sideRefs ? "" : " hidden"}" data-plan-node-field="side">${sideRefs}</div>
      <div class="plan-node-output${output ? "" : " hidden"}" data-plan-node-field="output" title="${escapeHTML(node.output)}">${escapeHTML(output)}</div>
    </div>
  </article>`;
}

// planNodeRail 把节点的树轨事实（depth/treeIsLast/treeAncestors）折算成
// tree-fork 需要的 class + 行内 style（Plan 面板用 12px 层距）。
function planNodeRail(node) {
  return treeRowAttrs({
    depth: node?.depth,
    isLast: node?.treeIsLast !== false,
    ancestorHasMore: node?.treeAncestors,
    indent: PLAN_TREE_INDENT
  });
}

// renderSideRefs 渲染多入边节点的旁路标记（树主路径之外的其他入边来源）。
// DAG 菱形 join 只出现在主路径树中一次，旁路入边以 chip 引用呈现，不复制节点。
// label 来自边条件/标签（未信任输入），必须 escape。
function renderSideRefs(node) {
  if (!node.sideRefs?.length) return "";
  return node.sideRefs.map(ref => {
    const detail = ref.label ? ` · ${escapeHTML(ref.label)}` : "";
    return `<span class="plan-side-ref" data-plan-side-ref="${escapeHTML(ref.from)}" title="旁路来源 ${escapeHTML(ref.from)}${detail}">旁路 ${escapeHTML(ref.from)}${detail}</span>`;
  }).join("");
}

// renderOutgoing 渲染节点下游分支（Dify 树语义核心）：每个 outgoing 边一行
// 箭头 + 目标节点名 + 条件标签；并行分支（同层多出边）标 ⇉，条件边显示条件。
function renderOutgoing(node) {
  if (!node.outgoing?.length) return "";
  return node.outgoing.map(edge => {
    const targetLabel = edge.targetLabel || edge.to || "?";
    const parallel = node.outgoing.length > 1;
    const condition = edge.condition || edge.label;
    return `<div class="plan-branch-row is-${statusToken(edge.status)}" data-plan-edge-key="${escapeHTML(edge.key)}" title="${escapeHTML(condition || `流向 ${targetLabel}`)}">
      <span class="branch-arrow" aria-hidden="true">${parallel ? "⇉" : "→"}</span>
      <span class="branch-target" data-branch-target="${escapeHTML(edge.to || "")}">${escapeHTML(targetLabel)}</span>
      ${condition ? `<span class="branch-condition">${escapeHTML(condition)}</span>` : ""}
    </div>`;
  }).join("");
}

function updateNode(element, node) {
  const status = statusToken(node.status);
  const rail = planNodeRail(node);
  element.className = `${rail.className} plan-dsl-node is-${status}`;
  element.dataset.planStatus = status;
  element.dataset.planNodeOpen = node.key;
  element.dataset.planTreeDepth = String(node.depth);
  element.setAttribute("aria-label", `查看节点 ${node.label} 的详情`);
  element.style.cssText = rail.style;
  const dot = element.querySelector(".plan-dot");
  if (dot) dot.textContent = statusSymbol(node.status);
  setNodeText(element, "label", node.label);
  const label = element.querySelector('[data-plan-node-field="label"]');
  if (label) label.title = node.label;
  setNodeText(element, "kind", node.kind);
  setNodeText(element, "branch", `fork ×${node.outgoing.length}`);
  element.querySelector('[data-plan-node-field="branch"]')?.classList.toggle("hidden", node.outgoing.length <= 1);
  setNodeText(element, "elapsed", node.elapsed);
  element.querySelector('[data-plan-node-field="elapsed"]')?.classList.toggle("hidden", !node.elapsed);
  const detailSlot = element.querySelector("[data-plan-node-detail-slot]");
  if (detailSlot) detailSlot.innerHTML = renderDetailButton(node);

  const deps = element.querySelector('[data-plan-node-field="deps"]');
  if (deps) {
    const markup = renderDependencies(node);
    if (deps.innerHTML !== markup) deps.innerHTML = markup;
    deps.classList.toggle("hidden", node.incoming.length === 0);
  }
  const output = element.querySelector('[data-plan-node-field="output"]');
  if (output) {
    const summary = outputSummary(node.output);
    output.textContent = summary;
    output.title = node.output;
    output.classList.toggle("hidden", !summary);
  }
  const branches = element.querySelector('[data-plan-node-field="branches"]');
  if (branches) {
    const markup = renderOutgoing(node);
    if (branches.innerHTML !== markup) branches.innerHTML = markup;
    branches.classList.toggle("hidden", !markup);
  }
  const side = element.querySelector('[data-plan-node-field="side"]');
  if (side) {
    const markup = renderSideRefs(node);
    if (side.innerHTML !== markup) side.innerHTML = markup;
    side.classList.toggle("hidden", !markup);
  }
}

function renderDependencies(node) {
  return node.incoming.map(edge => `<span class="plan-dependency is-${statusToken(edge.status)}" title="${escapeHTML(edge.condition || edge.label)}">${escapeHTML(edge.from || "?")} →</span>`).join("");
}

function renderEdge(edge) {
  const status = statusToken(edge.status);
  const detail = edge.label || edge.condition;
  return `<div class="plan-edge is-${status}${edge.dangling ? " is-dangling" : ""}" data-plan-edge-key="${escapeHTML(edge.key)}" data-plan-status="${status}">
    <span data-plan-edge-field="from">${escapeHTML(edge.from || "?")}</span><i aria-hidden="true">→</i><span data-plan-edge-field="to">${escapeHTML(edge.to || "?")}</span>
    <small class="${detail ? "" : "hidden"}" data-plan-edge-field="detail">${escapeHTML(detail)}</small>
  </div>`;
}

function updateEdge(element, edge) {
  const status = statusToken(edge.status);
  element.className = `plan-edge is-${status}${edge.dangling ? " is-dangling" : ""}`;
  element.dataset.planStatus = status;
  setEdgeText(element, "from", edge.from || "?");
  setEdgeText(element, "to", edge.to || "?");
  const detail = edge.label || edge.condition;
  setEdgeText(element, "detail", detail);
  element.querySelector('[data-plan-edge-field="detail"]')?.classList.toggle("hidden", !detail);
}

function edgeDisplayStatus(sourceStatus, targetStatus) {
  if (FAILURE_STATUSES.has(sourceStatus) || FAILURE_STATUSES.has(targetStatus)) return "failed";
  if (DONE_STATUSES.has(targetStatus)) return "completed";
  if (ACTIVE_STATUSES.has(targetStatus) || ACTIVE_STATUSES.has(sourceStatus)) return "active";
  return "pending";
}

function normalizeStatus(value, allowed) {
  const status = textValue(value).toLowerCase();
  return allowed.has(status) ? status : "unknown";
}

function statusToken(status) {
  return /^[a-z][a-z0-9_-]*$/.test(status || "") ? status : "unknown";
}

function statusLabel(status) {
  return ({ pending: "PENDING", queued: "QUEUED", running: "RUNNING", worktree_creating: "WORKTREE", rebasing: "REBASING", merging: "MERGING", completed: "DONE", failed: "FAILED", aborted: "ABORTED", skipped: "SKIPPED", canceled: "CANCELED", interrupted: "INTERRUPTED", panicked: "PANICKED", active: "ACTIVE", success: "SUCCESS", error: "ERROR" })[status] || "UNKNOWN";
}

function modeLabel(mode) {
  return mode === "plan" ? "PLAN RUN" : "TASKLIST";
}

function modeTitle(mode) {
  return mode === "plan"
    ? "plan_run 执行中：节点打勾来自执行事件投影"
    : "tasklist 门禁：主代理串行执行，节点打勾来自 task_check_node";
}

function setMode(root, mode) {
  const element = root.querySelector('[data-plan-field="mode"]');
  if (!element) return;
  element.textContent = modeLabel(mode);
  element.title = modeTitle(mode);
  element.className = `plan-mode is-${statusToken(mode)}`;
}

function statusSymbol(status) {
  return ({ pending: "·", queued: "○", running: "●", worktree_creating: "◇", rebasing: "↻", merging: "⋈", completed: "✓", skipped: "↷", failed: "!", aborted: "×", canceled: "×", interrupted: "×", panicked: "!", success: "✓", error: "!" })[status] || "?";
}

function renderDetailButton(node) {
  const eventCount = (node.events?.length || 0) + (node.toolEvents?.length || 0);
  const title = eventCount > 0 ? `${eventCount} 个活动；点击查看详情` : "查看节点详情";
  return `<span class="plan-detail-btn${eventCount ? " has-events" : ""}" title="${escapeHTML(title)}" aria-hidden="true">详情</span>`;
}

function renderPlanInstrumentation(dsl) {
  const rows = instrumentationRows(dsl.nodes, dsl.mode);
  const source = dsl.mode === "tasklist" ? "task_check_node 与节点完成事件" : "子代理生命周期与工具事件";
  return `<section class="plan-instrumentation" data-plan-instrumentation>
    <header class="instrumentation-head">
      <strong>功能打点</strong><span class="instrumentation-count">${rows.length}</span>
      <small>${escapeHTML(source)}</small>
    </header>
    ${renderInstrumentationTable(rows, "暂无打点；任务清单完成节点或子代理开始调用工具后会显示在这里。")}
  </section>`;
}

function nodeInstrumentationRows(node, mode) {
  return instrumentationRows([node], mode);
}

function instrumentationRows(nodes, mode) {
  const rows = [];
  let order = 0;
  for (const node of nodes || []) {
    const source = node.label || node.id || "node";
    for (const event of node.events || []) {
      const status = event.status || "unknown";
      rows.push({
        source,
        operation: mode === "tasklist" && status === "completed" ? "task_check_node" : "node.lifecycle",
        status,
        at: event.at,
        detail: event.output || "",
        order: order += 1
      });
    }
    for (const event of node.toolEvents || []) {
      rows.push({
        source,
        operation: event.name || "tool",
        status: event.status || "unknown",
        at: event.startedAt,
        detail: event.error || event.result || event.arguments || "",
        order: order += 1
      });
    }
  }
  return rows.sort((left, right) => {
    const delta = Date.parse(right.at || "") - Date.parse(left.at || "");
    return Number.isFinite(delta) && delta !== 0 ? delta : right.order - left.order;
  });
}

function renderInstrumentationTable(rows, emptyText) {
  if (!rows.length) return `<div class="instrumentation-empty">${escapeHTML(emptyText)}</div>`;
  const visible = rows.slice(0, 24);
  return `<div class="instrumentation-table" role="table" aria-label="功能打点表">
    <div class="instrumentation-row is-head" role="row"><span>节点</span><span>函数 / 阶段</span><span>状态</span><span>时间</span><span>证据</span></div>
    ${visible.map(row => `<div class="instrumentation-row is-${statusToken(row.status)}" role="row">
      <span title="${escapeHTML(row.source)}">${escapeHTML(row.source)}</span>
      <strong>${escapeHTML(row.operation)}</strong>
      <span>${escapeHTML(statusLabel(row.status))}</span>
      <time datetime="${escapeHTML(row.at || "")}">${escapeHTML(formatEventTime(row.at))}</time>
      <small title="${escapeHTML(row.detail)}">${escapeHTML(outputSummary(row.detail) || "—")}</small>
    </div>`).join("")}
  </div>`;
}

function outputSummary(value) {
  const normalized = String(value || "").replace(/\s+/g, " ").trim();
  return normalized.length > 180 ? `${normalized.slice(0, 177)}…` : normalized;
}

// normalizeNodeEvents 归一化节点事件时间线（详情页数据源）：
// 保序、字段清洗；时间戳保留原始 ISO 串，状态经 NODE_STATUSES 校验。
function normalizeNodeEvents(rawEvents) {
  if (!Array.isArray(rawEvents)) return [];
  const events = [];
  for (const raw of rawEvents) {
    if (!isRecord(raw)) continue;
    const status = normalizeStatus(raw.status, NODE_STATUSES);
    if (status === "unknown") continue;
    events.push({
      status,
      at: textValue(raw.at),
      output: textValue(raw.output)
    });
  }
  return events;
}

function normalizeToolEvents(rawEvents) {
  if (!Array.isArray(rawEvents)) return [];
  return rawEvents.filter(isRecord).map(raw => ({
    id: textValue(raw.id),
    nodeID: textValue(raw.node_id),
    name: textValue(raw.name, "tool"),
    arguments: textValue(raw.arguments),
    result: textValue(raw.result),
    error: textValue(raw.error),
    status: textValue(raw.status, "unknown").toLowerCase(),
    startedAt: textValue(raw.started_at),
    duration: finiteNumber(raw.duration) ?? 0
  }));
}

function setText(root, field, value) {
  const element = root.querySelector(`[data-plan-field="${field}"]`);
  if (element) element.textContent = value;
}

function setNodeText(root, field, value) {
  const element = root.querySelector(`[data-plan-node-field="${field}"]`);
  if (element) element.textContent = value;
}

function setEdgeText(root, field, value) {
  const element = root.querySelector(`[data-plan-edge-field="${field}"]`);
  if (element) element.textContent = value;
}

function elementFromHTML(ownerDocument, markup) {
  const template = ownerDocument.createElement("template");
  template.innerHTML = markup.trim();
  return template.content.firstElementChild;
}

function uniqueKey(base, counts) {
  const count = counts.get(base) || 0;
  counts.set(base, count + 1);
  return count === 0 ? base : `${base}#${count + 1}`;
}

function finiteNumber(value) {
  const number = Number(value);
  return Number.isFinite(number) ? number : null;
}

function clamp(value, minimum, maximum) {
  return Math.min(Math.max(value, minimum), maximum);
}

function isRecord(value) {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

function textValue(value, fallback = "") {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return fallback;
}

function structuredText(value) {
  if (value === undefined || value === null || value === "") return "";
  if (typeof value === "string") return value;
  try { return JSON.stringify(value); }
  catch { return String(value); }
}

export function escapeHTML(value) {
  return String(value ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

// renderNodeDetail 渲染节点详情页（弹窗内容）：身份信息 + 三块数据面
// （会话记录 / 上下文 / 功能打点）。三块数据都由 app.js 经
// invoke("SubagentSessionDetail") 拉取后交给 setNodeDetailConversation 注入；
// 弹窗内已无任何实时查看通道——第一视角(live)/事件时间线(timeline)/
// 工具活动(tools)/最终输出(output)/worktree 现场标签及其渲染分支全部删除。
export function renderNodeDetail(node) {
  const status = statusToken(node.status);
  const instrumentation = renderInstrumentationTable(
    nodeInstrumentationRows(node, node.mode),
    "暂无节点打点；子代理运行或任务清单勾选后会显示在这里。"
  );
  return `<div class="node-detail" data-node-detail>
    <div class="node-detail-bar">
      <div class="node-detail-head">
        <h2 class="node-detail-title">${escapeHTML(node.label || node.id || "节点详情")}</h2>
        <span class="plan-status is-${status}">${escapeHTML(statusLabel(node.status))}</span>
        <span class="plan-mode is-${statusToken(node.mode)}">${escapeHTML(modeLabel(node.mode))}</span>
      </div>
      <div class="node-detail-tabs">
        <button class="node-tab is-active" data-node-tab="conversation" type="button">会话记录</button>
        <button class="node-tab" data-node-tab="context" type="button">上下文</button>
        <button class="node-tab" data-node-tab="instrumentation" type="button">功能打点</button>
      </div>
    </div>
    <div class="node-detail-error" data-node-detail-error${node.error ? "" : " hidden"}>
      ${node.error ? renderDetailErrorText(node.error) : ""}
    </div>
    <div class="node-tab-panel is-active" data-node-panel="conversation">
      <div class="node-conversation" data-node-conversation>
        <div class="node-timeline-empty">加载会话记录…</div>
      </div>
    </div>
    <div class="node-tab-panel" data-node-panel="context">
      <dl class="node-detail-meta">
        <div><dt>ID</dt><dd>${escapeHTML(node.id || "—")}</dd></div>
        <div><dt>类型</dt><dd>${escapeHTML(node.kind || "auto")}</dd></div>
        <div><dt>耗时</dt><dd>${escapeHTML(node.elapsed || "—")}</dd></div>
        <div><dt>事件</dt><dd>${node.events ? node.events.length : 0}</dd></div>
      </dl>
      <div class="node-context" data-node-context>
        <div class="node-timeline-empty">加载上下文快照…</div>
      </div>
    </div>
    <div class="node-tab-panel" data-node-panel="instrumentation" data-node-instrumentation>
      ${instrumentation}
    </div>
  </div>`;
}

// renderDetailErrorText 渲染节点失败原文（账号/HTTP 错误、未绑定工作区等；
// 全文本转义 + pre 保留换行）。
function renderDetailErrorText(text) {
  return `<strong class="node-detail-error-title">执行失败</strong><pre>${escapeHTML(text)}</pre>`;
}

// setNodeDetailConversation 渲染三块数据面：会话记录（detail.conversation）、
// 上下文快照（detail.context）与功能打点（detail.trace + detail.tool_events）。
// 数据来自 invoke SubagentSessionDetail（唯一详情数据面）。
// 口径说明：详情弹窗的「工具活动」不再单独成 tab——它与「功能打点」是同一
// 类节点执行打点，统一并入功能打点表（工作台 trace 与子代理工具调用合并、
// 按时间倒序），避免同一事实两处渲染。
export function setNodeDetailConversation(detail, agentConversation = null, agentRef = null, options = {}) {
  const container = document.querySelector("[data-node-detail] [data-node-conversation]");
  const contextContainer = document.querySelector("[data-node-detail] [data-node-context]");
  const errorContainer = document.querySelector("[data-node-detail] [data-node-detail-error]");
  if (errorContainer) {
    const error = detail?.error || "";
    errorContainer.hidden = !error;
    if (error) errorContainer.innerHTML = renderDetailErrorText(error);
  }
  if (!container && !contextContainer) return;
  if (container) {
    if (agentRef) {
      // 渲染件保持零 DOM 依赖；app.js 在这个稳定宿主里挂统一 agent 会话面板。
      // data 属性只携带宿主身份，真正的 ConversationView / composer 共用件不在这里复制。
      if (!container.querySelector?.("[data-agent-conversation-embed]")) {
        container.innerHTML = '<div class="agent-conversation-embed" data-agent-conversation-embed></div>';
      }
    } else {
      container.innerHTML = nodeConversationHTML(detail, options);
    }
  }
  if (contextContainer) {
    contextContainer.innerHTML = nodeContextHTML(detail, options);
  }
  // 功能打点 tab：工作台任务打点（派工/认领/状态/终态）+ 子代理工具活动
  // 合并同一张表，不依赖会话正文。
  const instrumentationContainer = document.querySelector("[data-node-detail] [data-node-instrumentation]");
  if (instrumentationContainer) {
    instrumentationContainer.innerHTML = renderInstrumentationTable(
      subagentInstrumentationRows(detail),
      "暂无打点；任务派工/认领/状态/完成打点到达后显示在这里。"
    );
  }
}

// nodeConversationHTML 是「会话记录」页的**全部**渲染判据（纯函数，可单测）：
//
//  1. 后台作业行（detail.async）→ 作业实时输出（它不是会话，记录就是输出日志）；
//  2. 有会话消息 → 逐条渲染；
//  3. 取不到详情（options.loadError）→ **明确的错误态**，绝不留在「加载中」；
//  4. 没消息 → 空态（带 Goal/状态/Assignee 这些已知事实）。
//
// 第 3 条是这次回归的正解：把失败画成"还在加载"，界面就在说谎——用户看到的是
// 永久转圈的占位，而不是"这次读不到，原因是 X"。
export function nodeConversationHTML(detail, options = {}) {
  if (detail?.async) return renderAsyncJobDetail(detail.async, detail);
  const messages = detail?.conversation || [];
  if (messages.length) {
    return messages.map(msg => {
      const role = msg.role === "user" ? "user" : (msg.role === "assistant" ? "assistant" : "tool");
      const body = msg.tool && msg.tool.name
        ? `<span class="node-msg-tool">${TOOL_ICON}${escapeHTML(msg.tool.name)}</span>${msg.content ? `<div>${escapeHTML(msg.content)}</div>` : ""}`
        : `<div>${escapeHTML(msg.content || "")}</div>`;
      return `<div class="node-msg is-${role}"><span class="node-msg-role">${role}</span>${body}</div>`;
    }).join("");
  }
  if (options.loadError) {
    return `<div class="node-timeline-empty is-error">读不到该节点的会话记录：${escapeHTML(options.loadError)}</div>`;
  }
  const goal = detail?.goal ? `；目标 ${escapeHTML(outputSummary(detail.goal))}` : "";
  const status = detail?.status ? `；状态 ${escapeHTML(statusLabel(detail.status))}` : "";
  const assignee = detail?.assignee ? `；Assignee ${escapeHTML(detail.assignee)}` : "";
  return goal || status || assignee
    ? `<div class="node-timeline-empty">该节点暂无会话消息${goal}${status}${assignee}。阶段与打点见「功能打点」标签。</div>`
    : '<div class="node-timeline-empty">该节点无会话记录（确定性节点或会话未落盘）</div>';
}

// nodeContextHTML 是「上下文」页的渲染判据（纯函数）：作业行没有上下文快照
// （它的"上下文"就是命令行与输出），取不到详情时给错误态而不是空态。
export function nodeContextHTML(detail, options = {}) {
  if (detail?.async) {
    return '<div class="node-timeline-empty">后台作业没有上下文快照：它的记录就是输出日志（见「会话记录」）。</div>';
  }
  if (options.loadError) {
    return `<div class="node-timeline-empty is-error">读不到该节点的上下文快照：${escapeHTML(options.loadError)}</div>`;
  }
  return renderNodeContext(detail?.context);
}

// renderAsyncJobDetail 渲染后台作业行的详情（会话记录页）：身份读数 + 命令行 +
// **实时输出窗口** + 日志落点。
//
// 数据来自 SubagentSessionDetail.async（执行域只读投影 + 有界输出尾部）。输出正文
// 逐字 escape 进 <pre>——它是命令的输出，不是可以执行的标记。
export function renderAsyncJobDetail(job, detail = null) {
  if (!isRecord(job)) return '<div class="node-timeline-empty">该节点无作业读数</div>';
  const state = textValue(job.state, "unknown");
  // killed 归 failed：作业被杀就是没跑完（与后端 asyncJobNodeStatus 同一口径）。
  const chipStatus = state === "killed" ? "failed" : detailStatusFromWorkStatus(state);
  const chip = `<span class="node-async-state is-${statusToken(chipStatus)}">${escapeHTML(stateLabel(state))}</span>`;
  const kind = textValue(job.kind);
  if (job.found === false) {
    return `<div class="node-async-job" data-node-async>
      <div class="node-async-head">${chip}${kind ? `<span class="node-async-kind">${escapeHTML(kind)}</span>` : ""}</div>
      <div class="node-timeline-empty">该作业不在登记表里（已结束被驱逐 / 已销项 / 进程重启后表已清空），读数与输出都取不到了。</div>
    </div>`;
  }
  const facts = [
    `已输出 ${escapeHTML(formatBytes(job.log_bytes))}`,
    job.lines ? `${Number(job.lines)} 行` : "",
    job.state === "running" ? "" : `exit ${Number(job.exit_code)}`,
    detail?.elapsed ? `耗时 ${escapeHTML(detail.elapsed)}` : ""
  ].filter(Boolean).map(text => `<span class="node-async-fact">${text}</span>`).join("");
  const output = textValue(job.output);
  const notes = [
    job.truncated ? "输出已触执行域上限（1MiB 之后不再落盘）" : "",
    job.degraded ? "进程树挂不上：终止只打到直接子进程" : "",
    job.output_windowed ? `只显示日志末尾：完整日志 ${job.log_path ? `<code>${escapeHTML(job.log_path)}</code>` : "见附件"}` : "",
    !job.output_windowed && job.log_path ? `完整日志 <code>${escapeHTML(job.log_path)}</code>` : ""
  ].filter(Boolean).map(note => `<div class="node-async-note">${note}</div>`).join("");
  return `<div class="node-async-job" data-node-async>
    <div class="node-async-head">${chip}${kind ? `<span class="node-async-kind">${escapeHTML(kind)}</span>` : ""}${facts}</div>
    ${job.command ? `<div class="node-async-command"><code>${escapeHTML(job.command)}</code></div>` : ""}
    ${job.state === "running" ? "" : (job.summary ? `<div class="node-async-summary">${escapeHTML(job.summary)}</div>` : "")}
    ${output
      ? `<pre class="node-async-output" data-node-async-output>${escapeHTML(output)}</pre>`
      : '<div class="node-timeline-empty">还没有输出（作业刚派发，或命令没写任何东西）。末行采样：' + escapeHTML(textValue(job.tail, "—")) + "</div>"}
    ${notes}
  </div>`;
}

// stateLabel 把执行域的状态词折成界面上那一格（不猜：认不得就原样大写）。
function stateLabel(state) {
  return ({ running: "RUNNING", done: "DONE", failed: "FAILED", killed: "KILLED", unknown: "UNKNOWN" })[state] || String(state || "").toUpperCase();
}

// formatBytes 与 kernel/worktable.FormatAsyncBytes 同一口径（B / KiB / MiB）：
// 同一个数字在工作表格与详情里必须是同一个写法。
function formatBytes(bytes) {
  const value = Number(bytes) || 0;
  if (value < 1024) return `${value}B`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)}KiB`;
  return `${(value / 1024 / 1024).toFixed(1)}MiB`;
}

// subagentInstrumentationRows 把详情载荷的两类打点归一为功能打点表的行：
// trace（工作台任务打点）+ tool_events（子代理工具活动），按时间倒序；
// 无时间的行按原始次序稳定靠后（与 plan-dsl 的 instrumentationRows 同口径）。
function subagentInstrumentationRows(detail) {
  const rows = [];
  (detail?.trace || []).forEach((point, order) => {
    rows.push({
      source: "subagent",
      operation: point.operation || point.status || "task",
      status: point.status || "unknown",
      at: point.at,
      detail: point.evidence || point.duration || "",
      order
    });
  });
  normalizeToolEvents(detail?.tool_events).forEach((event, order) => {
    rows.push({
      source: "subagent",
      operation: event.name,
      status: event.status,
      at: event.startedAt,
      detail: event.error || event.result || event.arguments || "",
      order: rows.length + order
    });
  });
  return rows.sort((left, right) => {
    const delta = Date.parse(right.at || "") - Date.parse(left.at || "");
    return Number.isFinite(delta) && delta !== 0 ? delta : left.order - right.order;
  });
}

// renderNodeContext 渲染子代理结构化上下文快照（详情弹窗"上下文"标签）。
// 数据来自后端 SubagentSessionDetail.context（权威导出：Goal/Progress/
// Findings/Decisions/Constraints/PendingWork/MessageCount/TokenEstimate）；
// 全部文本 escape，缺字段显示占位。
export function renderNodeContext(context) {
  if (!context || typeof context !== "object") {
    return '<div class="node-timeline-empty">该节点无上下文快照（非 agent 节点或会话尚未导出）</div>';
  }
  const meta = [
    ["消息数", context.message_count != null ? String(context.message_count) : "—"],
    ["token 估算", context.token_estimate ? formatNumber(context.token_estimate) : "—"]
  ].filter(pair => pair[1] !== "—").map(([label, value]) => `<span><strong>${escapeHTML(label)}</strong>${escapeHTML(value)}</span>`).join("");
  const sections = [
    ["目标 Goal", context.goal],
    ["进度 Progress", context.progress],
    ["重要发现 Findings", context.findings],
    ["关键决策 Decisions", Array.isArray(context.decisions) ? context.decisions.map(decision => `${decision.what || ""}${decision.why ? ` — ${decision.why}` : ""}`) : null],
    ["约束 Constraints", context.constraints],
    ["待办 Pending", context.pending_work]
  ].filter(([, value]) => value && (Array.isArray(value) ? value.length : String(value).trim()));
  return `<div class="node-context-meta">${meta}</div>${sections.map(([title, value]) => `
    <section class="node-context-section">
      <h3>${escapeHTML(title)}</h3>
      ${Array.isArray(value)
        ? `<ul class="node-context-list">${value.map(entry => `<li title="${escapeHTML(entry)}">${escapeHTML(entry)}</li>`).join("")}</ul>`
        : `<p class="node-context-text">${escapeHTML(value)}</p>`}
    </section>`).join("") || '<div class="node-timeline-empty">上下文快照为空</div>'}`;
}

function formatNumber(value) {
  return new Intl.NumberFormat(undefined, { maximumFractionDigits: 0 }).format(value);
}

// bindNodeDetailTabs 切换详情弹窗标签（会话记录 / 上下文 / 功能打点）。
export function bindNodeDetailTabs(root) {
  root.querySelectorAll("[data-node-tab]").forEach(button => {
    button.addEventListener("click", () => {
      root.querySelectorAll("[data-node-tab]").forEach(b => b.classList.toggle("is-active", b === button));
      root.querySelectorAll("[data-node-panel]").forEach(panel => {
        const active = panel.dataset.nodePanel === button.dataset.nodeTab;
        panel.classList.toggle("is-active", active);
        if (active) {
          panel.dataset.motionPurpose = "continuity";
          panel.dataset.motionTrigger = "click";
        }
      });
    });
  });
}

// formatEventTime 把 ISO 时间戳格式化为本地 HH:MM:SS（非法/空 → "—"）。
function formatEventTime(iso) {
  if (!iso) return "—";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "—";
  return date.toLocaleTimeString([], { hour12: false });
}

// ── 子代理树（fork 内存态可视化；数据源 snapshot.runtime.subagent_tree）──

// renderSubagentTree 渲染 fork 子代理树：层级缩进（tree-fork 的缩进轨，非
// 字符画）+ 状态着色 + goal/会话摘要；树节点行整行可点开详情弹窗
// （data-plan-node-open 复用既有节点详情入口；会话记录/上下文经
// SubagentSessionDetail 拉取）。全部文本 escape；空树返回 ""（外层隐藏 section）。
export function renderSubagentTree(nodes) {
  if (!Array.isArray(nodes) || !nodes.length) return "";
  const rows = [];
  const walk = (items, depth, ancestors) => {
    items.forEach((item, index) => {
      if (!isRecord(item)) return;
      const isLast = index === items.length - 1;
      const children = Array.isArray(item.children) ? item.children : [];
      const rail = treeRowAttrs({ depth, isLast, ancestorHasMore: ancestors, indent: PLAN_TREE_INDENT });
      rows.push(renderSubagentTreeRow(item, rail));
      walk(children, depth + 1, ancestors.concat(!isLast));
    });
  };
  walk(nodes, 0, []);
  return `<section class="subagent-tree" data-subagent-tree>
    <header class="subagent-tree-head">
      <strong>子代理树</strong>
      <span class="subagent-tree-count">${rows.length} 节点</span>
      <small>fork 子代理 · 内存态实时投影</small>
    </header>
    <div class="subagent-tree-rows" data-subagent-tree-rows>${rows.join("")}</div>
  </section>`;
}

// renderSubagentTreeRow 渲染一个树节点行（id + 状态 + goal/摘要/错误 +
// 紧凑上下文）；rail 来自 tree-fork 的 treeRowAttrs。
function renderSubagentTreeRow(item, rail) {
  const status = normalizeSubagentStatus(item.status);
  const goal = outputSummary(item.goal);
  const summary = outputSummary(item.summary);
  const error = outputSummary(item.error);
  const label = item.id === "main" ? "主代理" : item.id;
  return `<div class="${rail.className} subagent-tree-row is-${status}"${rail.style ? ` style="${rail.style}"` : ""} data-subagent-row data-plan-node-open="${escapeHTML(item.id)}" data-subagent-status="${status}">
    <span class="plan-dot" aria-hidden="true">${escapeHTML(statusSymbol(subagentStatusToken(status)))}</span>
    <div class="subagent-tree-card">
      <header class="subagent-tree-headline">
        <strong title="${escapeHTML(item.id)}">${escapeHTML(label)}</strong>
        <span class="plan-kind">${escapeHTML(statusLabel(subagentStatusToken(status)))}</span>
        ${item.session_id ? `<span class="subagent-session" title="${escapeHTML(item.session_id)}">${escapeHTML(shortSessionID(item.session_id))}</span>` : ""}
        <button class="subagent-tree-detail" type="button" data-plan-node-open="${escapeHTML(item.id)}" title="查看会话记录 / 上下文 / 功能打点">详情</button>
      </header>
      ${goal ? `<div class="subagent-tree-goal" title="${escapeHTML(item.goal)}">${escapeHTML(goal)}</div>` : ""}
      ${renderSubagentTreeContext(item.context)}
      ${summary ? `<div class="subagent-tree-summary" title="${escapeHTML(item.summary)}">${escapeHTML(summary)}</div>` : ""}
      ${error ? `<div class="subagent-tree-error" title="${escapeHTML(item.error)}">${escapeHTML(error)}</div>` : ""}
    </div>
  </div>`;
}

// renderSubagentTreeContext 渲染节点的紧凑上下文（ContextSnapshot 有界投影：
// 消息数/token 估算/发现；全部 escape）。
function renderSubagentTreeContext(context) {
  if (!isRecord(context)) return "";
  const meta = [
    context.message_count != null ? `${context.message_count} 消息` : "",
    context.token_estimate ? `${formatNumber(context.token_estimate)} tok` : ""
  ].filter(Boolean);
  const findings = Array.isArray(context.findings) ? context.findings.map(outputSummary).filter(Boolean) : [];
  if (!meta.length && !findings.length && !context.progress) return "";
  return `<div class="subagent-tree-context">
    ${meta.length ? `<span class="subagent-tree-meta">${escapeHTML(meta.join(" · "))}</span>` : ""}
    ${context.progress ? `<span class="subagent-tree-meta">${escapeHTML(outputSummary(context.progress))}</span>` : ""}
    ${findings.length ? `<ul class="subagent-tree-findings">${findings.map(finding => `<li title="${escapeHTML(finding)}">${escapeHTML(finding)}</li>`).join("")}</ul>` : ""}
  </div>`;
}

// subagentTreeNodeToDSL 把子代理树投影节点转换为详情弹窗可渲染的 DSL 节点
// （fork 节点不在 Plan 快照里时（计划已清除）详情弹窗仍可打开：会话记录/
// 上下文由 SubagentSessionDetail 数据面承载）。
export function subagentTreeNodeToDSL(treeNode) {
  const id = textValue(treeNode?.id);
  const status = normalizeSubagentStatus(treeNode?.status);
  return {
    type: "node",
    key: id,
    id,
    parentKey: textValue(treeNode?.parent_id),
    label: outputSummary(treeNode?.goal) || id || "子代理",
    kind: "agent",
    status: subagentStatusToken(status),
    depth: 0,
    elapsed: "",
    output: textValue(treeNode?.summary),
    error: textValue(treeNode?.error),
    events: [],
    toolEvents: [],
    incoming: [],
    outgoing: [],
    mode: "plan"
  };
}

// workItemToDetailNode 把工作表格行映射成详情弹窗可渲染的 DSL 节点：
// 详情入口优先用 Plan DSL / 子代理树投影解析节点，但两者都只由整份快照与
// runtime.changed 携带；同一批次还有子代理在跑时，表格行会先经
// board.changed / task.changed 到达（见 app.js resolveNodeForDetail 的
// 兜底）。用行自身兜底即可照常打开弹窗——会话记录/上下文/功能打点仍由
// SubagentSessionDetail 数据面提供，行只提供身份与展示标签；渲染层统一
// escape。
export function workItemToDetailNode(row) {
  const source = isRecord(row) ? row : {};
  const id = textValue(source.source_id) || textValue(source.id);
  return {
    type: "node",
    key: id,
    id,
    parentKey: "",
    label: outputSummary(source.task) || outputSummary(source.description) || id || "任务",
    kind: textValue(source.kind, "auto"),
    status: detailStatusFromWorkStatus(source.status),
    depth: 0,
    elapsed: textValue(source.elapsed),
    output: textValue(source.description),
    error: "",
    events: [],
    toolEvents: [],
    incoming: [],
    outgoing: [],
    mode: "plan"
  };
}

// detailStatusFromWorkStatus 把工作表格状态词汇映射到节点详情状态词汇
// （工作表格 done/doing/error ↔ 节点详情 completed/running/failed）；未知
// 状态按 unknown 渲染，不猜。
function detailStatusFromWorkStatus(value) {
  const status = textValue(value).toLowerCase();
  return {
    pending: "pending", queued: "queued", running: "running", doing: "running", active: "running", retry: "running",
    completed: "completed", done: "completed", success: "completed",
    failed: "failed", error: "failed", panicked: "failed",
    aborted: "aborted", canceled: "canceled", skipped: "skipped", interrupted: "interrupted"
  }[status] || "unknown";
}

// normalizeSubagentStatus 校验子代理树状态（queued/running/done/failed/
// interrupted；非法 → unknown）。
function normalizeSubagentStatus(value) {
  const status = textValue(value).toLowerCase();
  return ["queued", "running", "done", "failed", "interrupted"].includes(status) ? status : "unknown";
}

// subagentStatusToken 把子代理树状态映射到既有节点状态 token（状态徽标/
// 符号复用 plan-dsl 的状态表）。
function subagentStatusToken(status) {
  return ({ queued: "queued", running: "running", done: "completed", failed: "failed", interrupted: "interrupted" })[status] || "unknown";
}

// shortSessionID 截断会话 ID（显示用；完整 ID 在 title 提示里）。
function shortSessionID(sessionID) {
  const value = String(sessionID || "");
  if (value.length <= 16) return value;
  return `${value.slice(0, 8)}…${value.slice(-6)}`;
}
