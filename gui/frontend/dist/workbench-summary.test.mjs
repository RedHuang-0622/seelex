import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { formatLiveElapsed, renderSubagentList, renderWorkbenchSummary } from "./workbench-summary.js";
import { buildSubagentGraphDSL } from "./subagent-graph.js";
import { buildAgentTreeSource } from "./agent-tree-source.js";

const agentTreeOf = subsessions => buildAgentTreeSource({
  session: { id: "main" },
  sessions: [],
  subagentLists: [{ session_id: "main", subsessions }]
});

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

  // 拓扑只认 hub 回执（没有 role 字段）：seed 退回稳定会话 id，不冒充角色。
  const graph = buildSubagentGraphDSL({
    agentTree: agentTreeOf([{ sub_id: "n1", session_id: "n1", title: "审查安装脚本", status: "running" }])
  });
  const graphNode = graph.nodes.find(node => node.id === "subagent:n1");
  assert.equal(graphNode.avatarKey, "n1");

  // 同一会话在两个拓扑读面折成同一张图案（seed 都是稳定 id）。
  const tree = buildSubagentGraphDSL({
    agentTree: agentTreeOf([{ sub_id: "n1", session_id: "n1", title: "审查安装脚本", status: "running" }])
  });
  const treeNode = tree.nodes.find(node => node.id === "subagent:n1");
  assert.equal(treeNode.avatarKey, "n1");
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

  const graph = buildSubagentGraphDSL({
    agentTree: agentTreeOf([{ sub_id: "n1", session_id: "n1", title: "运行回归测试", status: "running" }])
  });
  assert.equal(graph.nodes.find(node => node.id === "subagent:n1").avatarKey, "n1", "拓扑 fallback 与列表同一键");
});

test("工作台与子代理读面迁进页面模块：旧 section 不再挂在 index.html", async () => {
  const [html, page, subagent] = await Promise.all([
    readFile(new URL("./index.html", import.meta.url), "utf8"),
    readFile(new URL("./page-workbench.js", import.meta.url), "utf8"),
    readFile(new URL("./page-subagent.js", import.meta.url), "utf8")
  ]);
  for (const retired of [
    'id="subagent-graph-section"',
    'id="subagent-list-section"',
    'id="team-board-section"',
    'id="work-section"',
    'id="workbench-summary-view"'
  ]) {
    assert.equal(html.includes(retired), false, `旧工作台面板的宿主已随 R9 删除：${retired}`);
  }
  // 接替面：任务/目标由工作台页渲染，拓扑与信息卡由子代理页复用图渲染件。
  assert.match(page, /renderWorkbenchSummary\(/, "工作台页必须渲染任务摘要");
  assert.equal(page.includes("renderTeamBoard("), false, "B10d 退场：工作台页不再渲染团队看板");
  assert.match(subagent, /from "\.\/subagent-graph\.js"/, "子代理页必须复用图拓扑渲染件");
  assert.match(subagent, /mountSubagentGraphCanvas/, "子代理页必须复用拓扑画布挂载件");
  assert.match(subagent, /mountGraph\(/, "子代理页必须真正挂载拓扑画布");
});

test("empty workbench rows leave the subagent list empty", () => {
  const html = renderSubagentList([], { viewSessionID: "s1" });
  assert.equal((html.match(/class="workbench-run-row/g) || []).length, 0);
});

test("running background task renders live elapsed attribute from started_at while done task keeps static elapsed", () => {
  const startedAt = new Date(Date.now() - 65_000).toISOString();
  assert.equal(formatLiveElapsed(0, 1000), "");
  assert.equal(formatLiveElapsed(1000, 1500), "500ms");
  assert.equal(formatLiveElapsed(1000, 13_400), "12.4s");
  assert.equal(formatLiveElapsed(1000, 66_000), "1m05s");

  const html = renderWorkbenchSummary([
    {
      id: "task-live",
      kind: "task",
      status: "running",
      task: "HEAD lint baseline",
      session_id: "s1",
      started_at: startedAt,
      elapsed: "1ms"
    },
    {
      id: "task-done",
      kind: "task",
      status: "done",
      task: "Full unit test",
      session_id: "s1",
      started_at: startedAt,
      elapsed: "279.91s"
    }
  ], { viewSessionID: "s1" });
  assert.match(html, /data-workbench-elapsed-live=/, "运行中后台任务必须带实时耗时刷新标记");
  assert.match(html, /279\.91s/, "已完成任务保留静态 elapsed");
  assert.doesNotMatch(html, />1ms</, "运行中后台任务不得一直停留在初始 1ms");
});
