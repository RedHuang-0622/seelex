// agent-tree.test.mjs — 主区左上角代理树索引的契约测试（M2 / 缺陷 D2）。
//
// 判据（对应 docs/2026-12-11-main-agent-tree-and-region-pages/plan.md §3 D2）：
//   1. 四层路径：project → mainagent → 里程碑 → subagent；label 可读；
//   2. 拓扑投影与分组必须复用 subagent-graph.js 的 buildSubagentGraphDSL
//      （不得对 raw snapshot 另写第二套归一化）；
//   3. 空树渲染为空串（不留空壳）；
//   4. 树行是 <button>，带 data-agent-kind / key / session / node 与 tree-fork 的层级轨；
//   5. 节点身份（sessionID）来自代理树数据源（execution.subagent_list 回执），不伪造。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  agentTreeHasSwarm,
  agentTreeSignature,
  buildAgentTree,
  findAgentNode,
  flattenAgentTree,
  renderAgentBreadcrumbHTML,
  renderAgentTreeHTML
} from "./agent-tree.js";
import { buildAgentTreeSource } from "./agent-tree-source.js";

const INPUT = {
  workspace: { id: "ws-1", name: "seelex" },
  session: { id: "main-1", name: "实现代理树" },
  sessions: [
    { id: "main-1", name: "实现代理树" },
    { id: "other-1", name: "别的会话" }
  ],
  // 代理树数据源（hub execution.subagent_list 回执 + 拓扑表 milestones + 权威会话目录）
  agentTree: buildAgentTreeSource({
    session: { id: "main-1", name: "实现代理树" },
    sessions: [{ id: "main-1", name: "实现代理树" }],
    subagentLists: [{
      session_id: "main-1",
      milestones: [
        { id: "M1", title: "核心迁移", status: "running", depends_on: [] },
        { id: "M2", title: "契约 <冻结>", status: "pending", depends_on: ["M1"] }
      ],
      subsessions: [
        {
          sub_id: "wi-1",
          session_id: "wi-sess-1",
          title: "后端拆分",
          role: "backend-coding",
          milestone_id: "M1",
          status: "running"
        },
        { sub_id: "sa-1", session_id: "sub-sess-1", title: "独立子代理", status: "done" }
      ]
    }]
  })
};

test("四层路径与 label：project → mainagent → 里程碑 → subagent", () => {
  const tree = buildAgentTree(INPUT);
  assert.ok(tree, "有会话与编排时必须产出树");
  assert.equal(tree.kind, "project");
  assert.equal(tree.label, "seelex");
  assert.deepEqual(tree.path, ["seelex"]);

  const main = tree.children[0];
  assert.equal(main.kind, "mainagent");
  assert.equal(main.label, "实现代理树", "主代理取当前会话标题");
  assert.equal(main.sessionID, "main-1");

  const milestone = main.children.find(node => node.kind === "milestone" && node.label === "核心迁移");
  assert.ok(milestone, "里程碑必须挂在主代理下");
  assert.equal(milestone.key, "ms:M1");
  assert.deepEqual(milestone.path, ["seelex", "实现代理树", "核心迁移"]);

  const workItem = flattenAgentTree(tree).map(row => row.node).find(node => node.key === "subagent:wi-sess-1");
  assert.ok(workItem, "里程碑内子代理必须挂在该里程碑下");
  assert.equal(workItem.kind, "subagent");
  assert.equal(workItem.label, "后端拆分");
  assert.equal(workItem.sessionID, "wi-sess-1", "会话号来自代理树回执");
  assert.equal(workItem.nodeID, "wi-sess-1");
  assert.deepEqual(workItem.path, ["seelex", "实现代理树", "核心迁移", "后端拆分"]);
  assert.ok(
    milestone.children.some(node => node.key === "subagent:wi-sess-1"),
    "子代理必须是里程碑的子节点（不是平铺到主代理）"
  );

  const standalone = flattenAgentTree(tree).map(row => row.node).find(node => node.key === "subagent:sub-sess-1");
  assert.ok(standalone, "独立 subagent 必须出现在树中");
  assert.equal(standalone.sessionID, "sub-sess-1");
  assert.deepEqual(standalone.path, ["seelex", "实现代理树", "独立子代理"]);
  assert.ok(
    main.children.some(node => node.key === "subagent:sub-sess-1"),
    "无里程碑归属的 subagent 直接挂在主代理下"
  );
});

test("主代理标题缺省「主会话」，项目缺省「当前项目」", () => {
  const tree = buildAgentTree({
    session: { id: "main-x" },
    agentTree: buildAgentTreeSource({
      session: { id: "main-x" },
      subagentLists: [{
        session_id: "main-x",
        subsessions: [{ sub_id: "sa-x", session_id: "sub-x", title: "Worker", status: "running" }]
      }]
    })
  });
  assert.equal(tree.label, "当前项目");
  assert.equal(tree.children[0].label, "主会话");
});

test("拓扑投影与分组复用 subagent-graph.js 的 buildSubagentGraphDSL", async () => {
  const source = await readFile(new URL("./agent-tree.js", import.meta.url), "utf8");
  assert.match(
    source,
    /import\s*\{[^}]*buildSubagentGraphDSL[^}]*\}\s*from\s*"\.\/subagent-graph\.js"/,
    "必须从 subagent-graph.js 导入 buildSubagentGraphDSL"
  );
  assert.match(
    source,
    /import\s*\{[^}]*treeRowAttrs[^}]*\}\s*from\s*"\.\/tree-fork\.js"/,
    "层级轨必须复用 tree-fork.js 的 treeRowAttrs"
  );
  assert.doesNotMatch(
    source,
    /function\s+\w*(?:normalize|build)\w*DSL\w*\s*\(/,
    "不得自建第二套 DSL 归一化"
  );
});

test("空树渲染空串，不留空壳", () => {
  assert.equal(buildAgentTree({}), null);
  assert.equal(buildAgentTree({ workspace: null, session: null, agentTree: null }), null);
  assert.equal(renderAgentTreeHTML(null), "");
  assert.equal(renderAgentTreeHTML(buildAgentTree({})), "");
  assert.equal(agentTreeSignature(null), "");
});

test("树行是 button，带 kind/key/session/node 与 tree-fork 层级轨", () => {
  const tree = buildAgentTree(INPUT);
  const html = renderAgentTreeHTML(tree, { activeKey: "subagent:wi-sess-1" });
  assert.match(html, /<button\b/, "树行必须是可点击按钮");
  assert.match(html, /data-agent-kind="project"/);
  assert.match(html, /data-agent-kind="mainagent"/);
  assert.match(html, /data-agent-kind="milestone"/);
  assert.match(html, /data-agent-kind="subagent"/);
  assert.match(html, /data-agent-key="ms:M1"/);
  assert.match(html, /data-agent-key="subagent:wi-sess-1"/);
  assert.match(html, /data-agent-key="subagent:sub-sess-1"/);
  assert.match(html, /data-agent-session="wi-sess-1"/);
  assert.match(html, /data-agent-node="wi-sess-1"/);
  assert.match(html, /class="tf-row tf-row--child tf-row--elbow/, "子行必须是 tree-fork 的轨道行");
  assert.match(html, /--tf-depth:3/, "subagent 行是第 3 层缩进（0 基）");
  assert.match(html, /aria-current="true"/, "activeKey 必须标出当前行");
  assert.match(html, /契约 &lt;冻结&gt;/, "label 必须转义 HTML");
  assert.doesNotMatch(html, /契约 <冻结>/);
});

test("flattenAgentTree 给出深度、末子与祖先续行轨", () => {
  const tree = buildAgentTree(INPUT);
  const rows = flattenAgentTree(tree);
  assert.deepEqual(rows.map(row => row.depth), [0, 1, 2, 3, 2, 2]);
  const milestoneRows = rows.filter(row => row.node.kind === "milestone");
  assert.equal(milestoneRows[0].isLast, false, "M1 后面还有 M2，不是末子");
  assert.equal(rows[rows.length - 1].isLast, true, "主代理的最后一个子节点是末子");
  assert.equal(rows[3].ancestorHasMore[0], false, "主代理是项目的唯一子节点，不续行");
  assert.equal(rows[3].ancestorHasMore[1], true, "里程碑层还有后继兄弟，必须续行");
});

test("findAgentNode / agentTreeHasSwarm 是路由与 swarm 页的唯一判据", () => {
  const tree = buildAgentTree(INPUT);
  const workItem = findAgentNode(tree, "subagent:wi-sess-1");
  assert.equal(workItem.sessionID, "wi-sess-1");
  assert.equal(findAgentNode(tree, "nope"), null);
  assert.equal(agentTreeHasSwarm(tree), true);

  const plain = buildAgentTree({ session: { id: "main-2", name: "只有主会话" } });
  assert.equal(agentTreeHasSwarm(plain), false, "没有 subagent 与里程碑时不是 swarm");
  assert.ok(agentTreeSignature(tree).includes("subagent:wi-sess-1"));
});

test("renderAgentBreadcrumbHTML 渲染单行简洁面包屑，缺省回落主会话路径", () => {
  assert.equal(renderAgentBreadcrumbHTML(null), "");
  const tree = buildAgentTree(INPUT);
  const rootCrumb = renderAgentBreadcrumbHTML(tree);
  assert.match(rootCrumb, /seelex/);
  assert.match(rootCrumb, /实现代理树/);
  assert.match(rootCrumb, /agent-tree-crumb-sep/);

  const subCrumb = renderAgentBreadcrumbHTML(tree, { activeKey: "subagent:wi-sess-1" });
  assert.match(subCrumb, /seelex/);
  assert.match(subCrumb, /核心迁移/);
  assert.match(subCrumb, /后端拆分/);
  assert.doesNotMatch(subCrumb, /wi-sess-1/, "面包屑不得暴露裸 session id");
});
