import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  MAIN_AGENT_ROOT_ID,
  MAIN_AGENT_ROOT_LABEL,
  GANTT_STATUS_PALETTE,
  SUBAGENT_GRAPH_MOTION,
  normalizeGanttStatus,
  ganttStatusMeta,
  buildSubagentGraphDSL,
  layoutSubagentGraph,
  diffSubagentGraphTransitions,
} from "./subagent-graph.js";
import { buildAgentTreeSource } from "./agent-tree-source.js";

// agentTree 是 DSL 的唯一 subagent 数据源形状（hub execution.subagent_list 回执）。
function agentTreeOf(subsessions, receipts = []) {
  return buildAgentTreeSource({
    session: { id: "main" },
    sessions: [],
    subagentLists: [{ session_id: "main", subsessions }, ...receipts],
  });
}

test("甘特图状态颜色语义映射（interrupted 单列一格，与 team-board-view 只在这一格不同）", () => {
  assert.equal(normalizeGanttStatus("done"), "done");
  assert.equal(normalizeGanttStatus("completed"), "done");
  assert.equal(normalizeGanttStatus("success"), "done");
  assert.equal(normalizeGanttStatus("running"), "running");
  assert.equal(normalizeGanttStatus("active"), "running");
  assert.equal(normalizeGanttStatus("worktree_creating"), "running");
  assert.equal(normalizeGanttStatus("review"), "review");
  assert.equal(normalizeGanttStatus("failed"), "failed");
  assert.equal(normalizeGanttStatus("killed"), "failed");
  assert.equal(normalizeGanttStatus("running", true), "interrupted", "interrupted=true 抬成 interrupted（中断 ≠ 失败）");
  assert.equal(normalizeGanttStatus("pending"), "pending");
  assert.equal(normalizeGanttStatus("queued"), "pending");
  assert.equal(normalizeGanttStatus(""), "pending");

  assert.equal(ganttStatusMeta("done").colorVar, "--status-done");
  assert.equal(ganttStatusMeta("done").fillVar, "--wi-fill-done");

  // 中断与失败必须可区分（缺陷 D8）：interrupted 不再折成 failed，
  // 树上的文案/图标各自独立——"已中断" ≠ "失败"。
  assert.equal(normalizeGanttStatus("interrupted"), "interrupted", "interrupted 状态词不许折成 failed");
  assert.notEqual(normalizeGanttStatus("interrupted"), "failed");
  assert.equal(ganttStatusMeta("interrupted").label, "已中断");
  assert.equal(ganttStatusMeta("failed").label, "失败");
  assert.notEqual(ganttStatusMeta("interrupted").icon, ganttStatusMeta("failed").icon);
  assert.equal(ganttStatusMeta("running").colorVar, "--status-running");
  assert.equal(ganttStatusMeta("running").fillVar, "--wi-fill-running");
  assert.equal(ganttStatusMeta("review").colorVar, "--status-info");
  assert.equal(ganttStatusMeta("review").fillVar, "--wi-fill-review");
  assert.equal(ganttStatusMeta("failed").colorVar, "--status-failed");
  assert.equal(ganttStatusMeta("failed").fillVar, "--wi-fill-failed");
  assert.equal(ganttStatusMeta("pending").colorVar, "--status-idle");
  assert.equal(ganttStatusMeta("pending").dashed, true);
  assert.deepEqual(Object.keys(GANTT_STATUS_PALETTE).sort(), ["done", "failed", "interrupted", "pending", "review", "running"]);
});

test("空数据时返回 empty 模式，且根节点固定为 Seelex Main Agent", () => {
  const dsl = buildSubagentGraphDSL({});
  assert.equal(dsl.mode, "empty");
  assert.equal(dsl.root.id, MAIN_AGENT_ROOT_ID);
  assert.equal(dsl.root.label, "Seelex Main Agent");
  assert.equal(MAIN_AGENT_ROOT_LABEL, "Seelex Main Agent");
  assert.equal(dsl.counts.milestones, 0);
  assert.equal(dsl.counts.subagents, 0);
});

test("纯粹 subagent 树构建：根节点 Seelex Main Agent + 嵌套子 subagent 连线", () => {
  const dsl = buildSubagentGraphDSL({
    agentTree: agentTreeOf(
      [
        { sub_id: "sa-1", session_id: "sa-1", title: "后端接口实现", status: "running" },
        { sub_id: "sa-2", session_id: "sa-2", title: "代码审查", status: "completed" },
      ],
      [{
        session_id: "sa-1",
        subsessions: [{ sub_id: "sa-1-1", session_id: "sa-1-1", title: "编写单测", status: "pending" }],
      }]
    ),
  });

  assert.equal(dsl.mode, "subagent");
  assert.equal(dsl.root.label, "Seelex Main Agent");
  assert.equal(dsl.root.status, "running");
  assert.equal(dsl.groups.length, 0);
  assert.equal(dsl.counts.subagents, 3);
  assert.ok(dsl.edges.some(e => e.from === MAIN_AGENT_ROOT_ID && e.to === "subagent:sa-1"));
  assert.ok(dsl.edges.some(e => e.from === "subagent:sa-1" && e.to === "subagent:sa-1-1"));
  assert.ok(dsl.edges.some(e => e.from === MAIN_AGENT_ROOT_ID && e.to === "subagent:sa-2"));

  const sa1 = dsl.nodes.find(n => n.id === "subagent:sa-1");
  assert.equal(sa1.label, "后端接口实现");
  assert.equal(sa1.detailKind, "subagent");
  assert.equal(sa1.detailID, "sa-1");

  const layout = layoutSubagentGraph(dsl);
  const rootBox = layout.nodeByID.get(MAIN_AGENT_ROOT_ID);
  const sa1Box = layout.nodeByID.get("subagent:sa-1");
  const childBox = layout.nodeByID.get("subagent:sa-1-1");
  assert.ok(rootBox.y < sa1Box.y, "根节点位于一级 subagent 之上");
  assert.ok(sa1Box.y < childBox.y, "父 subagent 位于子 subagent 之上");
});

test("Goal 里程碑治理图：里程碑外框包含归属 subagent，且支持里程碑框间依赖连线与分层", () => {
  const dsl = buildSubagentGraphDSL({
    goalTitle: "重构存储与前端体验",
    teamworkBoard: {
      milestones: [
        { id: "M0", title: "契约冻结", status: "done", depends_on: [] },
        { id: "M1", title: "核心迁移", status: "active", depends_on: ["M0"] },
        { id: "M2", title: "验收收口", status: "pending", depends_on: ["M1"] },
      ],
      work_items: [
        { id: "wi-1", milestone: "M0", name: "补特征测试", role: "test-case-building", status: "done" },
        { id: "wi-2", milestone: "M1", name: "后端拆分", role: "backend-coding", status: "running" },
        { id: "wi-3", milestone: "M1", name: "前端适配", role: "frontend-taste-review-coding", status: "review", depends_on: ["wi-2"] },
        { id: "wi-4", milestone: "M2", name: "终审门禁", role: "code-review", status: "pending" },
      ],
    },
  });

  assert.equal(dsl.mode, "goal");
  assert.equal(dsl.root.label, "Seelex Main Agent");
  assert.equal(dsl.root.subtitle, "重构存储与前端体验");
  assert.equal(dsl.counts.milestones, 3);
  assert.equal(dsl.counts.subagents, 4);

  const m0 = dsl.groups.find(g => g.rawID === "M0");
  const m1 = dsl.groups.find(g => g.rawID === "M1");
  const m2 = dsl.groups.find(g => g.rawID === "M2");
  assert.equal(m0.status, "done");
  assert.equal(m0.doneCount, 1);
  assert.equal(m0.totalCount, 1);
  assert.equal(m1.status, "running");
  assert.equal(m2.locked, true, "依赖未完成的里程碑标记为 locked");

  // 里程碑间依赖连线：M0 -> M1，M1 -> M2；根节点连向根里程碑 M0
  assert.ok(dsl.groupEdges.some(e => e.from === MAIN_AGENT_ROOT_ID && e.to === "ms:M0" && e.kind === "root-milestone"));
  assert.ok(dsl.groupEdges.some(e => e.from === "ms:M0" && e.to === "ms:M1" && e.kind === "milestone-dep"));
  assert.ok(dsl.groupEdges.some(e => e.from === "ms:M1" && e.to === "ms:M2" && e.kind === "milestone-dep"));
  // 里程碑内部工作项依赖
  assert.ok(dsl.edges.some(e => e.from === "wi:wi-2" && e.to === "wi:wi-3" && e.kind === "subagent-dep"));

  // 布局：M0 在 M1 之上，M1 在 M2 之上，且归属节点落在各自里程碑容器框内部
  const layout = layoutSubagentGraph(dsl);
  const g0 = layout.groupByID.get("ms:M0");
  const g1 = layout.groupByID.get("ms:M1");
  const g2 = layout.groupByID.get("ms:M2");
  assert.ok(g0.y + g0.h <= g1.y, "前置里程碑 M0 位于 M1 上方");
  assert.ok(g1.y + g1.h <= g2.y, "前置里程碑 M1 位于 M2 上方");

  const wi2Box = layout.nodeByID.get("wi:wi-2");
  assert.ok(wi2Box.x >= g1.x && wi2Box.x + wi2Box.w <= g1.x + g1.w, "wi-2 水平位于 M1 框内");
  assert.ok(wi2Box.y >= g1.y && wi2Box.y + wi2Box.h <= g1.y + g1.h, "wi-2 垂直位于 M1 框内");
});

test("术语与宿主接线门禁：不使用 swarm 术语，且已接入子代理页", async () => {
  const [src, html, page] = await Promise.all([
    readFile(new URL("./subagent-graph.js", import.meta.url), "utf8"),
    readFile(new URL("./index.html", import.meta.url), "utf8"),
    readFile(new URL("./page-subagent.js", import.meta.url), "utf8"),
  ]);
  assert.equal(/\bswarm\b/i.test(src), false, "subagent-graph.js 不得使用 swarm 术语");
  // R9：旧工作台面板的 #subagent-graph-section 宿主已删，拓扑的挂载点是子代理页。
  assert.equal(html.includes('id="subagent-graph-section"'), false, "index.html 不得再有旧拓扑 section");
  assert.equal(html.includes('id="subagent-graph-view"'), false, "index.html 不得再有旧拓扑宿主");
  assert.match(page, /import \{[\s\S]*?buildSubagentGraphDSL,[\s\S]*?mountSubagentGraphCanvas[\s\S]*?\} from "\.\/subagent-graph\.js"/);
  assert.match(page, /mountSubagentGraphCanvas/);
  assert.match(page, /mountGraph\(/);
});

test("生命周期动效 diff：覆盖 subagent 添加、workitem 派发、开始工作、等待审查与结束（完成/失败）", () => {
  assert.ok(SUBAGENT_GRAPH_MOTION.spawnMs > 0 && SUBAGENT_GRAPH_MOTION.spawnMs <= 400);
  assert.ok(SUBAGENT_GRAPH_MOTION.workitemAssignMs > 0);
  assert.ok(SUBAGENT_GRAPH_MOTION.awaitReviewMs > 0);
  assert.ok(SUBAGENT_GRAPH_MOTION.finishDoneMs > 0);

  // 帧 0：初始基线（首次挂载不播入场闪烁）
  const layout0 = layoutSubagentGraph(buildSubagentGraphDSL({
    teamworkBoard: {
      milestones: [{ id: "M1", title: "核心实现", status: "pending" }],
      work_items: [],
    },
    agentTree: null,
  }));
  const d0 = diffSubagentGraphTransitions(new Map(), layout0, 100);
  assert.equal(d0.transitions.length, 0, "首帧基线不触发迁移");

  // 帧 1：添加纯粹 subagent + 添加 workitem 到里程碑
  const layout1 = layoutSubagentGraph(buildSubagentGraphDSL({
    teamworkBoard: {
      milestones: [{ id: "M1", title: "核心实现", status: "pending" }],
      work_items: [{ id: "wi-1", name: "补齐探针", milestone: "M1", role: "engineer", status: "pending" }],
    },
    agentTree: agentTreeOf([{ sub_id: "sub-1", session_id: "sub-1", title: "代码审计", status: "pending" }]),
  }));
  const d1 = diffSubagentGraphTransitions(d0.nextSnapshot, layout1, 200);
  assert.ok(d1.transitions.some(t => t.nodeID === "subagent:sub-1" && t.kind === "spawn"), "subagent 新增触发 spawn");
  assert.ok(d1.transitions.some(t => t.nodeID === "wi:wi-1" && t.kind === "spawn"), "workitem 新增触发 spawn");
  assert.ok(d1.transitions.some(t => t.nodeID === "wi:wi-1" && t.kind === "workitem-assign"), "workitem 归属里程碑触发 workitem-assign 派发光球");

  // 帧 2：开始工作（pending -> running）
  const layout2 = layoutSubagentGraph(buildSubagentGraphDSL({
    teamworkBoard: {
      milestones: [{ id: "M1", title: "核心实现", status: "running" }],
      work_items: [{ id: "wi-1", name: "补齐探针", milestone: "M1", role: "engineer", status: "running" }],
    },
    agentTree: agentTreeOf([{ sub_id: "sub-1", session_id: "sub-1", title: "代码审计", status: "running" }]),
  }));
  const d2 = diffSubagentGraphTransitions(d1.nextSnapshot, layout2, 600);
  assert.ok(d2.transitions.some(t => t.nodeID === "wi:wi-1" && t.kind === "start-work"), "wi-1 开始工作触发 start-work");
  assert.ok(d2.transitions.some(t => t.nodeID === "subagent:sub-1" && t.kind === "start-work"), "sub-1 开始工作触发 start-work");

  // 帧 3：做好工作等待审查（running -> review）
  const layout3 = layoutSubagentGraph(buildSubagentGraphDSL({
    teamworkBoard: {
      milestones: [{ id: "M1", title: "核心实现", status: "review" }],
      work_items: [{ id: "wi-1", name: "补齐探针", milestone: "M1", role: "engineer", status: "review" }],
    },
    agentTree: agentTreeOf([{ sub_id: "sub-1", session_id: "sub-1", title: "代码审计", status: "review" }]),
  }));
  const d3 = diffSubagentGraphTransitions(d2.nextSnapshot, layout3, 1200);
  assert.ok(d3.transitions.some(t => t.nodeID === "wi:wi-1" && t.kind === "await-review"), "wi-1 进入等待审查触发 await-review");

  // 帧 4：结束子代理工作（wi-1 完成 done，sub-1 失败 failed）
  const layout4 = layoutSubagentGraph(buildSubagentGraphDSL({
    teamworkBoard: {
      milestones: [{ id: "M1", title: "核心实现", status: "done" }],
      work_items: [{ id: "wi-1", name: "补齐探针", milestone: "M1", role: "engineer", status: "done" }],
    },
    agentTree: agentTreeOf([{ sub_id: "sub-1", session_id: "sub-1", title: "代码审计", status: "failed" }]),
  }));
  const d4 = diffSubagentGraphTransitions(d3.nextSnapshot, layout4, 1800);
  assert.ok(d4.transitions.some(t => t.nodeID === "wi:wi-1" && t.kind === "finish-done"), "wi-1 完成触发 finish-done");
  assert.ok(d4.transitions.some(t => t.nodeID === "subagent:sub-1" && t.kind === "finish-failed"), "sub-1 失败触发 finish-failed");
});

test("二维时间线×并发坐标系：并发 subagent 与 M1 同高并排，里程碑内 workitem 依赖垂直分层，且无表情包与单边粗条", async () => {
  const dsl = buildSubagentGraphDSL({
    teamworkBoard: {
      milestones: [
        { id: "M1", title: "阶段一", status: "running" },
        { id: "M2", title: "阶段二", status: "pending", depends_on: ["M1"] },
      ],
      work_items: [
        { id: "wi-0", name: "前置基线", milestone: "M1", role: "architect", status: "done" },
        { id: "wi-1", name: "并发分支 A", milestone: "M1", role: "backend", status: "running", depends_on: ["wi-0"] },
        { id: "wi-2", name: "并发分支 B", milestone: "M1", role: "frontend", status: "running", depends_on: ["wi-0"] },
        { id: "wi-3", name: "集成验收", milestone: "M2", role: "qa", status: "pending" },
      ],
    },
    agentTree: agentTreeOf([
      { sub_id: "sub-audit", session_id: "sub-audit", title: "并发独立审计", status: "running" },
    ]),
  });
  const layout = layoutSubagentGraph(dsl);
  const g1 = layout.groupByID.get("ms:M1");
  const g2 = layout.groupByID.get("ms:M2");
  const sub = layout.nodeByID.get("subagent:sub-audit");
  const wi0 = layout.nodeByID.get("wi:wi-0");
  const wi1 = layout.nodeByID.get("wi:wi-1");
  const wi2 = layout.nodeByID.get("wi:wi-2");

  // 1. 并发独立 subagent 与 M1 在同一时间线层（位于 M1 右侧、且在 M2 上方）
  assert.ok(sub.x >= g1.x + g1.w, "并发 subagent 排在 M1 右侧水平并排");
  assert.ok(sub.y >= g1.y && sub.y < g2.y, "并发 subagent 与 M1 处于同一时间线高度，不落在 M2 下方");

  // 2. 里程碑内 workitem 遵守时间线：wi-1/wi-2 依赖 wi-0，必须排在 wi-0 下方且二者水平并发并排
  assert.ok(wi1.y >= wi0.y + wi0.h, "依赖项 wi-1 位于被依赖项 wi-0 下方");
  assert.ok(wi2.y >= wi0.y + wi0.h, "依赖项 wi-2 位于被依赖项 wi-0 下方");
  assert.equal(wi1.y, wi2.y, "同层并发 workitem wi-1 与 wi-2 处于同一高度水平并排");
  assert.ok(wi2.x > wi1.x, "并发 workitem wi-2 在 wi-1 右侧");

  // 3. 禁止 🔒 表情包，改用 icon-registry.js 的五态与锁图标
  const src = await readFile(new URL("./subagent-graph.js", import.meta.url), "utf8");
  assert.equal(src.includes("🔒"), false, "不得使用 🔒 表情包");
  assert.match(src, /drawRegistryIconOnCanvas\(ctx,\s*"lock"/, "锁图标必须经 icon-registry.js 绘制");
  assert.equal(GANTT_STATUS_PALETTE.pending.icon, "hourglass");
  assert.equal(GANTT_STATUS_PALETTE.running.icon, "play-circle");
  assert.equal(GANTT_STATUS_PALETTE.review.icon, "info");
  assert.equal(GANTT_STATUS_PALETTE.done.icon, "task-done");
  assert.equal(GANTT_STATUS_PALETTE.failed.icon, "error");
});
