// dot-topology-graph.test.mjs —— Dot 放射式 Canvas 拓扑的契约测试。
//
// 覆盖 docs/2026-12-20-dot-canvas-and-im-bot-protocol/plan.md §3 C1/C2/C7：
//   C1 放射布局无时间轴、稳定排序、数量无上限；
//   C2 多 Dot 分散簇 + IM Channel 端点 + 无裸 id；
//   C7 共享 Canvas 引擎（不复制第二份 canvas 2d / viewport / hit-test 实现）。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  DOT_TOPOLOGY_GRAPH_SCHEMA,
  DOT_TOPOLOGY_LAYOUT,
  DOT_TOPOLOGY_MOTION,
  buildDotTopologyGraph,
  diffDotTopologyTransitions,
  dotTopologyAccessibleEntries,
  dotTopologyChannelDetailText,
  dotTopologyNodeAction,
  layoutDotTopologyGraph,
  mountDotTopologyGraphCanvas
} from "./dot-topology-graph.js";
import { setAgentProfiles } from "./agent-profile-labels.js";

setAgentProfiles([{ id: "backend-coding", name: "Backend Coding" }]);

const DOTS = [
  {
    id: "dot-atlas",
    name: "atlas",
    plugin: "software-engineering",
    project: "ops",
    status: "bound",
    channel: { platform: "telegram", chat_id: "chat-raw-secret-42", title: "值班群" },
    project_map: [{ workspace_id: "ws-a", project_name: "结算" }],
    master_session_ref: { kind: "main", session_id: "master-session-secret-1" },
    master_state: { state: "active", subsessions: 2 }
  },
  {
    id: "dot-vesper",
    name: "vesper",
    plugin: "atlas-pack",
    status: "bound",
    channel: { platform: "slack", chat_id: "C999secret", title: "研发群" },
    project_map: [{ workspace_id: "ws-b", project_name: "网关" }],
    master_state: { state: "idle" }
  },
  {
    id: "dot-scout",
    name: "scout",
    plugin: "",
    status: "unbound",
    master_state: { state: "dormant" }
  }
];

const DISPATCHES = [
  {
    dispatch_id: "dsp-1",
    owner_dot_id: "dot-atlas",
    key_session_id: "chat-key-session-secret-1",
    instruction_summary: "把导出链路提速",
    aggregate_state: "running",
    started_at: 1700000001,
    workers: [
      {
        worker_session_id: "worker-session-secret-a",
        role_id: "backend-coding",
        plugin: "software-engineering",
        target_workspace_id: "ws-a",
        status: "running",
        delivery_read_state: "unread",
        output_ref: "deliverable://ref-1",
        // 负向：正文/工具输出/文件内容绝不能进入 DSL。
        conversation: "SECRET WORKER CONVERSATION",
        messages: [{ role: "assistant", content: "SECRET MESSAGE" }],
        tool_output: "SECRET TOOL OUTPUT",
        files: ["SECRET FILE CONTENT"],
        body: "SECRET BODY",
        content: "SECRET CONTENT"
      },
      {
        worker_session_id: "worker-session-secret-b",
        role_id: "frontend-taste-review-coding",
        target_workspace_id: "ws-a",
        status: "done",
        delivery_read_state: "read"
      }
    ]
  },
  {
    dispatch_id: "dsp-2",
    owner_dot_id: "dot-vesper",
    key_session_id: "chat-key-session-secret-2",
    instruction_summary: "网关鉴权改造",
    aggregate_state: "running",
    finished_at: 1700000099,
    workers: [
      {
        worker_session_id: "worker-session-secret-c",
        role_id: "code-reviewer",
        target_workspace_id: "ws-b",
        status: "blocked_permission",
        delivery_read_state: "none"
      }
    ]
  }
];

function makeDSL(extra = {}) {
  return buildDotTopologyGraph({
    dots: DOTS,
    dispatches: DISPATCHES,
    sessions: [],
    ...extra
  });
}

function makeSingleDotWorkerDispatch(count) {
  return {
    dispatch_id: "dsp-bulk",
    owner_dot_id: "dot-atlas",
    key_session_id: "chat-key-bulk",
    instruction_summary: "批量派工",
    workers: Array.from({ length: count }, (_, index) => ({
      worker_session_id: `worker-${String(index + 1).padStart(3, "0")}`,
      role_id: "backend-coding",
      target_workspace_id: "ws-a",
      status: index % 3 === 0 ? "running" : index % 3 === 1 ? "done" : "failed",
      delivery_read_state: index % 4 === 0 ? "unread" : "none"
    }))
  };
}

test("C1 DSL 投影：schema/roots/workers/channels/edges/counts 字段与状态规范化", () => {
  const dsl = makeDSL();
  assert.equal(dsl.schema, DOT_TOPOLOGY_GRAPH_SCHEMA);
  assert.equal(dsl.schema, "seelex.dot-topology-graph/v1");
  assert.equal(dsl.scope, "board");
  assert.equal(dsl.roots.length, 3);
  assert.deepEqual(dsl.roots.map(root => root.id), ["dot:dot-atlas", "dot:dot-scout", "dot:dot-vesper"]);
  assert.equal(dsl.roots[0].label, "atlas");
  assert.equal(dsl.roots[0].kind, "dot");
  assert.equal(dsl.roots[0].rawID, "dot-atlas");
  assert.equal(dsl.roots[0].plugin, "software-engineering");
  assert.equal(dsl.roots[0].status, "bound");
  assert.equal(dsl.roots[0].graphStatus, "running");
  assert.equal(dsl.roots[0].subtitle, "身份包 software-engineering");
  assert.deepEqual(dsl.roots[0].counts, { workers: 2, running: 1, failed: 0, unread: 1 });
  assert.equal(dsl.roots[0].channelIDs.length, 1);
  assert.match(dsl.roots[0].channelIDs[0], /^channel:telegram:/);
  assert.equal(dsl.roots[0].detailRef.kind, "dot");
  assert.equal(dsl.roots[0].detailRef.dotID, "dot-atlas");

  const workerA = dsl.nodes.find(node => node.id === "worker:worker-session-secret-a");
  assert.ok(workerA);
  assert.equal(workerA.kind, "worker");
  assert.equal(workerA.dotID, "dot-atlas");
  assert.equal(workerA.dispatchID, "dsp-1");
  assert.equal(workerA.role, "backend-coding");
  assert.equal(workerA.plugin, "software-engineering");
  assert.equal(workerA.workspaceID, "ws-a");
  assert.equal(workerA.workspaceLabel, "结算");
  assert.equal(workerA.label, "Backend Coding · 结算");
  assert.equal(workerA.status, "running");
  assert.equal(workerA.graphStatus, "running");
  assert.equal(workerA.deliveryReadState, "unread");
  assert.equal(workerA.unread, true);
  assert.equal(workerA.outputRef, "deliverable://ref-1");
  assert.deepEqual(workerA.detailRef, { kind: "worker", sessionID: "worker-session-secret-a" });

  const workerC = dsl.nodes.find(node => node.id === "worker:worker-session-secret-c");
  assert.equal(workerC.status, "blocked_permission");
  assert.equal(workerC.graphStatus, "pending");
  assert.equal(workerC.unread, false);

  const channelNodes = dsl.nodes.filter(node => node.kind === "channel");
  assert.equal(channelNodes.length, 2);
  const telegram = channelNodes.find(node => node.platform === "telegram");
  assert.ok(telegram);
  assert.equal(telegram.label, "Telegram · 值班群");
  assert.equal(telegram.bindingStatus, "bound");
  assert.deepEqual(telegram.dotIDs, ["dot-atlas"]);
  assert.equal(telegram.external, true);
  assert.deepEqual(telegram.detailRef, { kind: "channel", platform: "telegram", chatKey: "chat-raw-secret-42" });

  const delegation = dsl.edges.filter(edge => edge.kind === "delegation");
  assert.equal(delegation.length, 3);
  assert.ok(delegation.every(edge => edge.direction === "out"));
  assert.ok(delegation.every(edge => edge.id.startsWith("dot->worker:")));
  assert.ok(delegation.some(edge => edge.from === "dot:dot-atlas" && edge.to === "worker:worker-session-secret-a" && edge.dispatchID === "dsp-1"));
  const channelEdges = dsl.edges.filter(edge => edge.kind === "channel");
  assert.equal(channelEdges.length, 2);
  assert.ok(channelEdges.every(edge => edge.direction === "bidirectional"));
  assert.ok(channelEdges.every(edge => edge.kind === "channel" && edge.direction === "bidirectional"));
  assert.deepEqual([...new Set(dsl.edges.map(edge => edge.kind))].sort(), ["channel", "delegation"]);

  assert.deepEqual(dsl.counts, {
    dots: 3,
    workers: 3,
    channels: 2,
    byStatus: { blocked_permission: 1, done: 1, running: 1 }
  });
});

test("C1 负向：无 Worker 正文/工具输出/文件内容泄漏；无时间/依赖边；无裸 session/ws/chat id 上屏", () => {
  const dsl = makeDSL({ channels: [{ platform: "feishu", chat_id: "oc_multi_secret", title: "跨簇群", dot_ids: ["dot-atlas", "dot-vesper"] }] });
  const serialized = JSON.stringify(dsl);
  for (const secret of ["SECRET WORKER CONVERSATION", "SECRET MESSAGE", "SECRET TOOL OUTPUT", "SECRET FILE CONTENT", "SECRET BODY", "SECRET CONTENT"]) {
    assert.equal(serialized.includes(secret), false, `DSL 不得夹带 Worker 正文/工具输出/文件内容：${secret}`);
  }
  assert.equal(dsl.edges.some(edge => /timeline|dependency|depends|milestone|time/i.test(edge.kind)), false, "只有 delegation/channel 两类边");

  // 展示文本（label/accessible 文本/渠道 detail）不得出现裸内部 id
  const rawIDs = [
    ...DOTS.flatMap(dot => [dot.id, dot.master_session_ref?.session_id, dot.channel?.chat_id]).filter(Boolean),
    ...DISPATCHES.flatMap(record => [record.key_session_id, ...record.workers.map(worker => worker.worker_session_id)]),
    "ws-a",
    "ws-b",
    "oc_multi_secret"
  ];
  const visibleTexts = [
    ...dsl.roots.map(root => `${root.label} ${root.subtitle}`),
    ...dsl.nodes.map(node => node.label),
    ...dotTopologyAccessibleEntries(dsl).map(entry => entry.text)
  ];
  for (const rawID of rawIDs) {
    for (const text of visibleTexts) {
      assert.equal(text.includes(rawID), false, `可见文本不得出现裸 id ${rawID}：${text}`);
    }
  }
  // Channel id 本身也不用原始 chat key（不可逆短标识）
  for (const channel of dsl.nodes.filter(node => node.kind === "channel")) {
    assert.equal(String(channel.id).includes("chat-raw-secret-42"), false);
    assert.equal(String(channel.id).includes("oc_multi_secret"), false);
  }
  const multi = dsl.nodes.find(node => node.kind === "channel" && node.platform === "feishu");
  assert.ok(multi);
  assert.equal(multi.label, "飞书 · 跨簇群");
  assert.deepEqual(multi.dotIDs, ["dot-atlas", "dot-vesper"]);
  const multiEdges = dsl.edges.filter(edge => edge.to === multi.id && edge.kind === "channel");
  assert.equal(multiEdges.length, 2, "多绑定 channel 形成多条 channel 边");
  assert.deepEqual(multiEdges.map(edge => edge.from).sort(), ["dot:dot-atlas", "dot:dot-vesper"]);
});

test("C1 单 Dot 放射布局：无时间轴/无时间坐标、稳定排序、状态变化不重排、ring 与 bounds 增长", () => {
  const singleDot = [DOTS[0]];
  const count = 30;
  const dispatch = makeSingleDotWorkerDispatch(count);
  const dsl = buildDotTopologyGraph({ dots: singleDot, dispatches: [dispatch], scope: "dot" });
  const layout = layoutDotTopologyGraph(dsl, { width: 640 });

  const dotItem = layout.nodes.find(item => item.node.kind === "dot");
  assert.ok(dotItem);
  const workers = layout.nodes.filter(item => item.node.kind === "worker");
  assert.equal(workers.length, count, "Worker 数量无上限，不截断");
  assert.equal(layout.hitboxes.length, layout.nodes.length);

  // 放射：每个 Worker 都围绕 Dot 中心；没有时间轴字段/坐标
  for (const worker of workers) {
    const dx = worker.cx - dotItem.cx;
    const dy = worker.cy - dotItem.cy;
    assert.ok(Math.hypot(dx, dy) > 0, "Worker 必须围绕 Dot 中心放射");
    assert.equal(Number.isFinite(worker.x) && Number.isFinite(worker.y), true);
  }
  assert.equal("timeline" in layout, false);
  assert.equal("timeAxis" in layout, false);
  for (const item of layout.nodes) {
    assert.equal("updatedAt" in item, false);
    assert.equal("startedAt" in item, false);
    assert.equal("time" in item, false);
  }
  assert.equal(layout.edges.some(edge => /timeline|dependency|time/i.test(edge.kind)), false);

  // 稳定排序：所有 Worker 按 ID 排序进入环（结果与输入顺序无关）
  const reversed = buildDotTopologyGraph({
    dots: singleDot,
    dispatches: [{ ...dispatch, workers: [...dispatch.workers].reverse() }],
    scope: "dot"
  });
  const layoutReversed = layoutDotTopologyGraph(reversed, { width: 640 });
  const coordsOf = lay => Object.fromEntries(lay.nodes.map(item => [item.node.id, [item.x, item.y]]));
  assert.deepEqual(coordsOf(layout), coordsOf(layoutReversed), "输入顺序不影响稳定坐标");

  // 状态变化不重排：同一批 Worker 只改状态，坐标保持一致
  const statusChanged = buildDotTopologyGraph({
    dots: singleDot,
    dispatches: [{
      ...dispatch,
      workers: dispatch.workers.map((worker, index) => ({
        ...worker,
        status: index % 2 === 0 ? "failed" : "running"
      }))
    }],
    scope: "dot"
  });
  assert.deepEqual(coordsOf(layoutDotTopologyGraph(statusChanged, { width: 640 })), coordsOf(layout), "状态只改颜色/图标，不重排");

  // 时间字段变化不参与坐标：updatedAt/started_at/finished_at 改掉，布局逐点一致
  const timeChanged = buildDotTopologyGraph({
    dots: singleDot,
    dispatches: [{
      ...dispatch,
      started_at: 1900000000,
      finished_at: 1900000999,
      updated_at: "2099-01-01T00:00:00Z",
      workers: dispatch.workers.map(worker => ({ ...worker, updated_at: "2099-02-02T00:00:00Z", finished_at: 1900000500 }))
    }],
    scope: "dot"
  });
  assert.deepEqual(coordsOf(layoutDotTopologyGraph(timeChanged, { width: 640 })), coordsOf(layout), "布局不得把时间当坐标轴");

  // 同心环：ring 0 最多 8 个槽，后续按 ring 序号增长；大数量自动扩大 bounds
  const ringCounts = new Map();
  for (const worker of workers) ringCounts.set(worker.ring, (ringCounts.get(worker.ring) || 0) + 1);
  assert.ok(ringCounts.has(0) && ringCounts.has(1), "30 个 Worker 至少铺开两圈");
  assert.ok((ringCounts.get(0) || 0) <= DOT_TOPOLOGY_LAYOUT.ringBaseSlots);
  assert.ok((ringCounts.get(1) || 0) <= DOT_TOPOLOGY_LAYOUT.ringBaseSlots * 2);

  const small = layoutDotTopologyGraph(
    buildDotTopologyGraph({ dots: singleDot, dispatches: [makeSingleDotWorkerDispatch(2)], scope: "dot" }),
    { width: 640 }
  );
  const large = layoutDotTopologyGraph(
    buildDotTopologyGraph({ dots: singleDot, dispatches: [makeSingleDotWorkerDispatch(80)], scope: "dot" }),
    { width: 640 }
  );
  assert.ok(large.width > small.width || large.height > small.height, "大量 Worker 时 bounds 自动增长");
  assert.ok(large.height > small.height, "同心环向外扩张高度");
  assert.equal(large.nodes.filter(item => item.node.kind === "worker").length, 80);
});

test("C2 多 Dot 分散簇 + Channel 端点：确定性簇位、簇不重叠、簇间无时间/依赖边", () => {
  const dsl = makeDSL({
    channels: [{ platform: "feishu", chat_id: "oc_multi_secret", title: "跨簇群", dot_ids: ["dot-atlas", "dot-vesper"] }]
  });
  const layout = layoutDotTopologyGraph(dsl, { width: 900 });

  assert.equal(layout.clusters.length, 3);
  const centers = layout.clusters.map(cluster => `${cluster.cx},${cluster.cy}`);
  assert.equal(new Set(centers).size, 3, "每个 Dot 簇占独立位置");
  for (let i = 0; i < layout.clusters.length; i += 1) {
    for (let j = i + 1; j < layout.clusters.length; j += 1) {
      const a = layout.clusters[i];
      const b = layout.clusters[j];
      const overlap = a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
      assert.equal(overlap, false, "Dot 簇包围盒互不重叠");
    }
  }

  // 簇间不画时间/依赖边：delegation 边只从本簇 Dot 指向本 Dot 的 Worker
  for (const edge of layout.edges) {
    if (edge.kind === "delegation") {
      const from = layout.nodeByID.get(edge.from);
      const to = layout.nodeByID.get(edge.to);
      assert.equal(to.node.dotID, from.node.rawID, "delegation 边只在同一 Dot 簇内");
    }
    assert.notEqual(/timeline|dependency|milestone|time/i.test(edge.kind), true);
  }

  // Channel 放在簇外侧：单绑定渠道不压在自己的 Worker 环上
  const atlasCluster = layout.clusters.find(cluster => cluster.dotID === "dot-atlas");
  const telegram = layout.nodes.find(item => item.node.kind === "channel" && item.node.platform === "telegram");
  const atlasWorkers = layout.nodes.filter(item => item.node.kind === "worker" && item.node.dotID === "dot-atlas");
  const workerMaxX = Math.max(...atlasWorkers.map(item => item.x + item.w));
  assert.ok(telegram.x >= workerMaxX, "单绑定 Channel 位于关联簇的 Worker 环外侧");
  assert.ok(telegram.cx > atlasCluster.cx);

  // 多绑定 Channel 放全局外圈（所有簇最右侧之外）
  const feishu = layout.nodes.find(item => item.node.kind === "channel" && item.node.platform === "feishu");
  assert.ok(feishu);
  const clusterMaxX = Math.max(...layout.clusters.map(cluster => cluster.x + cluster.w));
  assert.ok(feishu.x >= clusterMaxX, "多绑定 Channel 放在全局外圈");
  const feishuEdges = layout.edges.filter(edge => edge.to === feishu.node.id && edge.kind === "channel");
  assert.equal(feishuEdges.length, 2);
  assert.ok(feishuEdges.every(edge => edge.direction === "bidirectional" && edge.path.shape === "cubic" && edge.arrow === "both"));

  // 边锚点落在节点包围盒边界上/内，且路径起止与锚点一致
  for (const edge of layout.edges) {
    const fromBox = edge.fromBox;
    const toBox = edge.toBox;
    assert.ok(edge.fromAnchor.x >= fromBox.x - 1 && edge.fromAnchor.x <= fromBox.x + fromBox.w + 1);
    assert.ok(edge.fromAnchor.y >= fromBox.y - 1 && edge.fromAnchor.y <= fromBox.y + fromBox.h + 1);
    assert.ok(edge.toAnchor.x >= toBox.x - 1 && edge.toAnchor.x <= toBox.x + toBox.w + 1);
    assert.ok(edge.toAnchor.y >= toBox.y - 1 && edge.toAnchor.y <= toBox.y + toBox.h + 1);
    assert.deepEqual(edge.path.start, edge.fromAnchor);
    assert.deepEqual(edge.path.end, edge.toAnchor);
  }

  // 同一输入洗牌后布局完全一致（确定性打包）
  const shuffled = buildDotTopologyGraph({
    dots: [...DOTS].reverse(),
    dispatches: [...DISPATCHES].reverse(),
    sessions: [],
    channels: [{ platform: "feishu", chat_id: "oc_multi_secret", title: "跨簇群", dot_ids: ["dot-vesper", "dot-atlas"] }]
  });
  const layoutShuffled = layoutDotTopologyGraph(shuffled, { width: 900 });
  assert.deepEqual(layout.nodes.map(item => [item.node.id, item.x, item.y]).sort(), layoutShuffled.nodes.map(item => [item.node.id, item.x, item.y]).sort());
});

test("可访问列表镜像、Channel 绑定信息与点击路由映射（无裸内部 id）", () => {
  const dsl = makeDSL();
  const entries = dotTopologyAccessibleEntries(dsl);
  assert.equal(entries.length, dsl.roots.length + dsl.nodes.length);
  assert.ok(entries.some(entry => entry.kind === "dot" && entry.text.includes("atlas")));
  assert.ok(entries.some(entry => entry.kind === "worker" && entry.text.includes("Backend Coding") && entry.text.includes("在跑") && entry.text.includes("未读")));
  const channelEntry = entries.find(entry => entry.kind === "channel" && entry.label.includes("值班群"));
  assert.ok(channelEntry);

  const channelNode = dsl.nodes.find(node => node.kind === "channel" && node.platform === "telegram");
  const detail = dotTopologyChannelDetailText(dsl, channelNode);
  assert.ok(detail.includes("Telegram · 值班群"));
  assert.ok(detail.includes("已绑定"));
  assert.ok(detail.includes("atlas"));
  assert.equal(detail.includes("chat-raw-secret-42"), false, "绑定信息不显示裸 chat id");
  assert.equal(detail.includes("dot-atlas"), false, "绑定信息不显示裸 Dot id");

  const workerNode = dsl.nodes.find(node => node.kind === "worker" && node.id === "worker:worker-session-secret-a");
  assert.deepEqual(dotTopologyNodeAction(workerNode), {
    type: "open-worker",
    sessionID: "worker-session-secret-a",
    origin: { keySessionID: "chat-key-session-secret-1", summary: "把导出链路提速" }
  });
  assert.deepEqual(dotTopologyNodeAction(dsl.roots[0]), { type: "open-dot", dotID: "dot-atlas" });
  const channelAction = dotTopologyNodeAction(channelNode);
  assert.equal(channelAction.type, "show-channel");
  assert.equal(channelAction.platform, "telegram");
  assert.equal(dotTopologyNodeAction(null), null);
  assert.equal(dotTopologyNodeAction({ kind: "unknown" }), null);
});

test("动效契约：首帧基线不播、新节点 spawn ≤6px、状态切换 150ms、无循环效果", () => {
  assert.ok(DOT_TOPOLOGY_MOTION.enterTranslatePx > 0 && DOT_TOPOLOGY_MOTION.enterTranslatePx <= 6);
  assert.equal(DOT_TOPOLOGY_MOTION.statusMs, 150);

  const baseDSL = buildDotTopologyGraph({
    dots: [DOTS[0]],
    dispatches: [{
      dispatch_id: "dsp-1",
      owner_dot_id: "dot-atlas",
      workers: [{ worker_session_id: "w-1", role_id: "backend-coding", status: "running" }]
    }],
    scope: "dot"
  });
  const baseLayout = layoutDotTopologyGraph(baseDSL);
  const first = diffDotTopologyTransitions(new Map(), baseLayout, 100);
  assert.equal(first.transitions.length, 0, "首帧基线不逐节点播入场");

  const nextDSL = buildDotTopologyGraph({
    dots: [DOTS[0]],
    dispatches: [{
      dispatch_id: "dsp-1",
      owner_dot_id: "dot-atlas",
      workers: [
        { worker_session_id: "w-1", role_id: "backend-coding", status: "done" },
        { worker_session_id: "w-2", role_id: "backend-coding", status: "running" }
      ]
    }],
    scope: "dot"
  });
  const nextLayout = layoutDotTopologyGraph(nextDSL);
  const second = diffDotTopologyTransitions(first.nextSnapshot, nextLayout, 200);
  const spawn = second.transitions.find(eff => eff.kind === "spawn" && eff.nodeID === "worker:w-2");
  assert.ok(spawn, "新节点触发一次 spawn");
  assert.equal(spawn.durationMs, DOT_TOPOLOGY_MOTION.enterMs);
  const status = second.transitions.find(eff => eff.kind === "status-change" && eff.nodeID === "worker:w-1");
  assert.ok(status, "状态变化触发 status-change");
  assert.equal(status.durationMs, 150);
  assert.equal(status.fromStatus, "running");
  assert.equal(status.toStatus, "done");
  assert.deepEqual([...new Set(second.transitions.map(eff => eff.kind))].sort(), ["spawn", "status-change"], "只允许一次性过渡，不产生循环效果");
});

// ── 共享 Canvas 引擎：结构门禁 + 最小 DOM 替身真实挂载 ─────────────────────

test("C7 共享渲染门禁：Dot 拓扑复用 subagent-graph 引擎，不复制第二份 canvas 2d/视口/命中实现", async () => {
  const [dotSrc, subSrc] = await Promise.all([
    readFile(new URL("./dot-topology-graph.js", import.meta.url), "utf8"),
    readFile(new URL("./subagent-graph.js", import.meta.url), "utf8")
  ]);
  assert.match(dotSrc, /import\s*\{[\s\S]*?mountSubagentGraphCanvas[\s\S]*?\}\s*from\s*"\.\/subagent-graph\.js"/);
  assert.match(dotSrc, /mountSubagentGraphCanvas\(host,\s*adapterDSL,/);
  assert.match(dotSrc, /export function mountDotTopologyGraphCanvas\(/);
  assert.match(dotSrc, /variant:\s*\{[\s\S]*?layout,[\s\S]*?renderFrame:/);

  for (const forbidden of [
    'getContext(',
    'setTransform(',
    'requestAnimationFrame(',
    'devicePixelRatio',
    'createGraphViewport(',
    'graphViewportPoint(',
    'addEventListener("wheel"',
    'addEventListener("pointerdown"',
    'subagent-graph-zoom-btn',
    'canvas.width =',
  ]) {
    assert.equal(dotSrc.includes(forbidden), false, `dot-topology-graph.js 不得复制共享引擎实现：${forbidden}`);
  }
  assert.match(subSrc, /export function mountSubagentGraphCanvas\(/);
  assert.match(subSrc, /variant\?\.layout \|\| layoutSubagentGraph\(dsl\)/);
  assert.match(subSrc, /typeof variant\?\.renderFrame === "function"/);
  assert.match(subSrc, /const stateKey = variant\?\.canvasStateKey/);

  // 全仓生产模块只有一份 getContext("2d") / 正变换实现
  const count2d = (dotSrc.match(/getContext\?\.\("2d"\)/g) || []).length + (subSrc.match(/getContext\?\.\("2d"\)/g) || []).length;
  assert.equal(count2d, 1, "canvas 2d 上下文只允许共享引擎一处创建");
});

class FakeClassList {
  constructor() { this.names = new Set(); }
  add(...list) { for (const name of list) this.names.add(name); }
  remove(...list) { for (const name of list) this.names.delete(name); }
  contains(name) { return this.names.has(name); }
  get value() { return [...this.names].join(" "); }
}

function fakeContext() {
  const store = {};
  return new Proxy(store, {
    get(target, prop) {
      if (prop in target) return target[prop];
      if (prop === "measureText") return text => ({ width: String(text).length * 7 });
      if (prop === "createLinearGradient") return () => ({ addColorStop() {} });
      return () => {};
    },
    set(target, prop, value) { target[prop] = value; return true; }
  });
}

class FakeNode {
  constructor(tag, doc = null) {
    this.tagName = String(tag).toUpperCase();
    this.classList = new FakeClassList();
    this.children = [];
    this.parentNode = null;
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.style = {};
    this.textContent = "";
    this.disabled = false;
    this.type = "";
    this.clientWidth = 520;
    this.ownerDocument = doc;
    this._ctx = null;
  }
  set className(value) {
    this.classList = new FakeClassList();
    for (const name of String(value).split(/\s+/).filter(Boolean)) this.classList.add(name);
  }
  get className() { return this.classList.value; }
  set innerHTML(value) {
    if (value) return;
    for (const child of this.children) child.parentNode = null;
    this.children = [];
  }
  get innerHTML() { return ""; }
  setAttribute(name, value) {
    this.attributes[name] = String(value);
    if (name.startsWith("data-")) {
      const key = name.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      this.dataset[key] = String(value);
    }
  }
  getAttribute(name) { return this.attributes[name] ?? null; }
  appendChild(child) {
    if (!child) return child;
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  insertBefore(child, reference) {
    if (!child) return child;
    const index = this.children.indexOf(reference);
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    if (index < 0) this.children.push(child);
    else this.children.splice(index, 0, child);
    return child;
  }
  removeChild(child) {
    const index = this.children.indexOf(child);
    if (index >= 0) this.children.splice(index, 1);
    child.parentNode = null;
    return child;
  }
  remove() { this.parentNode?.removeChild(this); }
  querySelector(selector) { return walk(this).slice(1).find(node => matches(node, selector)) || null; }
  addEventListener(type, handler) { this.listeners[type] = [...(this.listeners[type] || []), handler]; }
  removeEventListener(type, handler) { this.listeners[type] = (this.listeners[type] || []).filter(item => item !== handler); }
  fire(type, extra = {}) {
    const event = { target: this, currentTarget: this, preventDefault() {}, stopPropagation() {}, ...extra };
    for (const handler of this.listeners[type] || []) handler(event);
    return event;
  }
  getBoundingClientRect() { return { left: 0, top: 0, width: this.clientWidth, height: 480 }; }
  getContext() { if (!this._ctx) this._ctx = fakeContext(); return this._ctx; }
}

function walk(node, out = []) {
  out.push(node);
  for (const child of node.children || []) walk(child, out);
  return out;
}

function matches(node, selector) {
  const [tag, ...classes] = selector.split(".");
  if (tag && node.tagName !== tag.toUpperCase()) return false;
  return classes.every(name => node.classList.contains(name));
}

function fakeDocument() {
  const doc = { createElement: tag => new FakeNode(tag, doc) };
  return doc;
}

test("mountDotTopologyGraphCanvas：Canvas role=img + 缩放条 + 可访问 DOM 列表 + 点击路由", () => {
  const doc = fakeDocument();
  const host = new FakeNode("div", doc);
  const dsl = makeDSL();
  const layout = layoutDotTopologyGraph(dsl, { width: 520 });
  const selected = [];
  const handle = mountDotTopologyGraphCanvas(host, dsl, {
    layout,
    zoom: 1,
    reducedMotion: true,
    onSelectNode: node => selected.push(node)
  });
  assert.ok(handle);
  const canvas = host.querySelector("canvas.subagent-graph-canvas");
  assert.ok(canvas);
  assert.equal(canvas.getAttribute("role"), "img");
  const aria = canvas.getAttribute("aria-label");
  assert.ok(aria.includes("3 个 Dot") && aria.includes("3 个 Worker") && aria.includes("2 个渠道"));
  assert.equal(aria.includes("worker-session-secret-a"), false, "Canvas aria-label 不暴露裸 session id");

  const bar = host.querySelector(".subagent-graph-zoom-bar");
  assert.ok(bar, "复用共享缩放按钮条");
  assert.equal(bar.children.filter(node => node.tagName === "BUTTON").length, 4);

  const list = host.querySelector(".dot-topology-list");
  assert.ok(list, "必须渲染旁/下的可访问文本列表镜像");
  assert.equal(list.getAttribute("aria-label"), "Dot 拓扑节点列表");
  const buttons = walk(list).filter(node => node.tagName === "BUTTON");
  assert.equal(buttons.length, dsl.roots.length + dsl.nodes.length);
  assert.ok(buttons.every(button => button.type === "button"));
  assert.ok(buttons.every(button => button.textContent && !button.textContent.includes("worker-session-secret")));

  // 键盘可达按钮（原生 button 的 click）与 Canvas 命中走同一路由回调
  const workerButton = buttons.find(button => button.dataset.topologyNodeKind === "worker");
  assert.ok(workerButton);
  workerButton.fire("click");
  assert.equal(selected.length, 1);
  assert.equal(selected[0].kind, "worker");
  assert.equal(selected[0].id, workerButton.dataset.topologyNode);

  const workerItem = layout.nodes.find(item => item.node.id === selected[0].id);
  const view = handle.viewport();
  const rect = canvas.getBoundingClientRect();
  canvas.fire("click", {
    clientX: (workerItem.x + workerItem.w / 2) * view.scale + view.tx + rect.left,
    clientY: (workerItem.y + workerItem.h / 2) * view.scale + view.ty + rect.top
  });
  assert.equal(selected.length, 2, "Canvas 命中测试复用同一份视口逆变换");
  assert.equal(selected[1].id, selected[0].id);

  handle.destroy();
  assert.equal(host.querySelector(".dot-topology-list"), null, "destroy 收走可访问列表");
  assert.equal(host.querySelector(".subagent-graph-zoom-bar"), null, "destroy 收走缩放条");
});

test("接线：Dots 右栏新增拓扑页，数据来自 dots/dispatch/channel，事件经 syncDotPanels 刷新", async () => {
  const [app, html, css] = await Promise.all([
    readFile(new URL("./app.js", import.meta.url), "utf8"),
    readFile(new URL("./index.html", import.meta.url), "utf8"),
    readFile(new URL("./styles.css", import.meta.url), "utf8")
  ]);
  assert.ok(html.includes('data-dot-dock-page="topology"'), "右栏必须有拓扑页签");
  assert.ok(html.includes('id="dot-dock-topology"'), "拓扑页 dock panel 必须存在");
  assert.ok(html.includes('id="dot-topology-host"'), "拓扑 Canvas 宿主必须存在");
  assert.ok(html.includes('id="dot-topology-count"'));
  assert.ok(html.includes('id="dot-topology-detail"'));
  assert.match(app, /from "\.\/dot-topology-graph\.js"/);
  assert.ok(app.includes("buildDotTopologyGraph("));
  assert.ok(app.includes("mountDotTopologyGraphCanvas("));
  assert.ok(app.includes("function renderDotTopologyPanel("));
  assert.ok(app.includes('invoke("DotTaskBoard"'), "拓扑消费现有派工账本读面");
  assert.ok(app.includes("renderDotTopologyPanel({ dots: allDots, dispatches: allDispatches"), "syncDotPanels 以全量 Dot/派工重构拓扑");
  assert.ok(app.includes("jumpToWorkerSession(action.sessionID"), "点击 Worker 复用既有 Worker 会话跳转");
  assert.ok(app.includes("selectDotPanelDot(dot, { autoStart: true })"), "点击 Dot 打开 Dot 会话");
  assert.ok(app.includes("dotTopologyChannelDetailText(dotTopologyLastDSL, node)"), "点击 Channel 展示绑定信息");
  for (const kind of ["dot.board.worker_settled", "dot.board.dispatched", "dot.board.cancelled", "sessions.changed"]) {
    assert.ok(app.includes(kind), `拓扑刷新必须挂在既有事件 ${kind}`);
  }
  for (const selector of [".dot-topology-host", ".dot-topology-list-button", ".dot-topology-detail"]) {
    assert.ok(css.includes(selector), `styles.css 缺少 ${selector}`);
  }
});
