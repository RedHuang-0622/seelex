import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { renderSubagentList, renderWorkbenchSummary } from "./workbench-summary.js";
import { buildSubagentGraphDSL } from "./subagent-graph.js";

const rows = [
  { id: "todo-1", kind: "todo", task: "核对发布清单", description: "检查 artifacts", status: "doing", trace: [
    { at: "2026-10-20T10:00:00Z", status: "completed", operation: "inspect" }
  ] },
  { id: "task-1", kind: "task", task: "构建 Windows 包", description: "产出 exe", status: "running", session_id: "s1" },
  { id: "sub-1", kind: "subagent", role: "code-review", assignee: "code-review", task: "审查安装脚本", description: "并行审查", status: "completed", session_id: "s1" }
];

test("todo is rendered as a flat hairline list with subtle status badges", async () => {
  const html = renderWorkbenchSummary(rows, { viewSessionID: "s1" });
  assert.match(html, /data-workbench-section="todo"/);
  assert.match(html, /class="workbench-todo-list"/);
  assert.match(html, /class="workbench-status-badge is-doing"/);
  assert.doesNotMatch(html, /workbench-todo-dot/);
  assert.doesNotMatch(html, /workbench-run-rail/);
  assert.match(html, /核对发布清单/);

  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(css, /\.workbench-todo-row\s*\{[^}]*min-height:\s*var\(--row-min-h\)[^}]*border-bottom:\s*1px solid var\(--border-hairline\)/s);
});

test("workbench summary keeps todo/task only; subagent moved out to its own list", () => {
  const html = renderWorkbenchSummary(rows, { viewSessionID: "s1" });
  assert.match(html, /data-workbench-section="task"/);
  assert.doesNotMatch(html, /data-workbench-section="subagent"/, "后台子代理不再挂在 Todo/Task 摘要里");
  assert.doesNotMatch(html, /data-identicon/, "摘要不再画子代理头像");
});

test("subagent list renders avatar, role name and current task in the shared row language", () => {
  const html = renderSubagentList(rows, { viewSessionID: "s1" });
  assert.match(html, /class="workbench-run-list workbench-subagent-list"/);
  assert.equal((html.match(/class="workbench-run-row/g) || []).length, 1);
  assert.match(html, /data-identicon="agent:code-review"/, "头像 seed 必须是 role 名");
  assert.match(html, /class="workbench-agent-name">code-review<\/span>/, "行上显示角色名");
  assert.match(html, /class="workbench-run-task"><strong>审查安装脚本<\/strong><\/span>/, "行上显示当前任务");
});

test("subagent list keeps session-title display but seeds the avatar from role", () => {
  const html = renderSubagentList([
    { id: "sub-2", kind: "subagent", role: "tester", assignee: "subagent:s2", task: "运行回归测试", status: "running", session_id: "s1" }
  ], {
    viewSessionID: "s1",
    sessionTitle: (id) => (id === "s2" ? "测试助手" : "")
  });
  // 展示名仍然解析成会话标题；头像 seed 只认 role，不跟标题漂移。
  assert.match(html, /class="workbench-agent-name">测试助手<\/span>/);
  assert.match(html, /data-identicon="agent:tester"/);
  assert.doesNotMatch(html, /data-identicon="agent:测试助手"/);
  assert.match(html, /运行回归测试/);
});

test("same role yields the same avatar seed in the list and in the graph topology", () => {
  const row = {
    id: "subagent:n1", kind: "subagent", source_id: "n1", role: "code-review",
    assignee: "subagent:s2", task: "审查安装脚本", status: "running"
  };
  const listHTML = renderSubagentList([row]);
  assert.match(listHTML, /data-identicon="agent:code-review"/);

  // work_table 兜底节点（subagent_tree 里没有的条目）。
  const graph = buildSubagentGraphDSL({ workTable: [row] });
  const graphNode = graph.nodes.find(node => node.id === "subagent:n1");
  assert.equal(graphNode.avatarKey, "code-review");

  // subagent_tree 节点：同一角色同样折成同一个 seed。
  const tree = buildSubagentGraphDSL({ subagentTree: [{ id: "n1", role: "code-review", task: "审查安装脚本", status: "running" }] });
  const treeNode = tree.nodes.find(node => node.id === "subagent:n1");
  assert.equal(treeNode.avatarKey, "code-review");
});

test("empty role falls back to the stable subagent id on every surface", () => {
  const row = {
    id: "subagent:n1", kind: "subagent", source_id: "n1",
    assignee: "subagent:s2", task: "运行回归测试", status: "running"
  };
  const html = renderSubagentList([row], { sessionTitle: () => "测试助手" });
  // 展示名仍是会话标题，但 seed 退回稳定 id：不许拿标题当身份。
  assert.match(html, /class="workbench-agent-name">测试助手<\/span>/);
  assert.match(html, /data-identicon="agent:n1"/);
  assert.doesNotMatch(html, /data-identicon="agent:测试助手"/);

  const graph = buildSubagentGraphDSL({ workTable: [row] });
  assert.equal(graph.nodes.find(node => node.id === "subagent:n1").avatarKey, "n1", "拓扑 fallback 与列表同一键");
});

test("background subagent section sits right after the topology and before the team board", async () => {
  const html = await readFile(new URL("./index.html", import.meta.url), "utf8");
  const graph = html.indexOf('id="subagent-graph-section"');
  const list = html.indexOf('id="subagent-list-section"');
  const team = html.indexOf('id="team-board-section"');
  assert.ok(graph > 0 && list > graph, "后台子代理 section 必须排在 Subagent 拓扑之后");
  assert.ok(team > list, "后台子代理 section 必须排在团队看板之前");
  assert.match(html, /id="subagent-list-section"[^>]*data-workbench-section="subagent"/, "保留右栏跳转锚点");
  assert.match(html, /id="subagent-list-view"/);
  assert.match(html, /<span>后台子代理<\/span>/);

  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  assert.match(app, /createSubagentListView/, "app.js 必须注册独立列表视图");
  assert.match(app, /subagentListView\.render\(rows\)/, "renderWorkTable 路径必须同时渲染列表（task.changed 会刷新）");
});

test("empty workbench rows leave the subagent list empty", () => {
  const html = renderSubagentList([], { viewSessionID: "s1" });
  assert.equal((html.match(/class="workbench-run-row/g) || []).length, 0);
});
