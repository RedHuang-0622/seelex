import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// legacy-workbench-page-zero-reference.test.mjs —— R9 第二步的零引用门禁。
//
// 旧「工作台」面板（`data-right-panel="workbench"`）的内容已分别由
// page-workbench.js（目标 / 任务 / 工具记录 / 团队观察 / 打点表）与
// page-subagent.js（拓扑 + 信息卡，复用 subagent-graph.js）接替。
// 删除顺序（plan §0）：先停止被引用（页面注册表与红测转绿），再删 DOM /
// 样式 / 逻辑，最后跑本门禁——所以这里断言的是**删干净**，不是"暂时隐藏"。
//
// 保留面同样是门禁的一部分：资源旧停靠子页、终端页面源节点、全部详情弹窗与
// 左栏定时任务面都不属于本批删除对象，谁顺手带走它们，这条立刻红。

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

const RETIRED_IDS = [
  'data-right-panel="workbench"',
  'id="workbench-pane-tabs"',
  'id="goal-view"',
  'id="subagent-graph-section"',
  'id="subagent-list-section"',
  'id="team-board-section"',
  'id="work-section"',
  'id="workbench-summary-view"'
];

test("旧工作台面板的宿主 id 在 index.html / app.js / styles.css 中零引用", async () => {
  const [html, app, css] = await Promise.all([read("index.html"), read("app.js"), read("styles.css")]);
  for (const [name, source] of [["index.html", html], ["app.js", app], ["styles.css", css]]) {
    for (const retired of RETIRED_IDS) {
      assert.equal(source.includes(retired), false, `${name} 不得再引用已删宿主 ${retired}`);
    }
  }
  // 旧面板专属的过滤分页类与控件类也不许留下（样式跟着宿主一起退场）。
  assert.equal(css.includes(".workbench-pane-tabs"), false, "styles.css 不得再留旧工作台分页样式");
  assert.equal(css.includes(".is-wb-filtered"), false, "styles.css 不得再留旧分页过滤类");
  assert.equal(css.includes(".subagent-graph-view"), false, "styles.css 不得再留旧拓扑宿主规则");
});

test("旧面板的分页与拓扑/团队/摘要渲染链不再由 app.js 驱动", async () => {
  const app = await read("app.js");
  for (const token of [
    "setWorkbenchSubpage",
    "renderSubagentGraph(",
    "renderWorkTable(",
    "createWorkbenchSummaryView(",
    "createSubagentListView(",
    "function renderGoal(",
    "function renderTeam(",
    'elements["goal-view"]',
    'elements["subagent-graph-view"]',
    'elements["team-board-view"]'
  ]) {
    assert.equal(app.includes(token), false, `app.js 不得再驱动旧面板渲染链：${token}`);
  }
});

test("接替页面仍在册：工作台页与子代理页由注册表挂载", async () => {
  const pages = await read("right-pages.js");
  assert.match(pages, /import \{ mount as mountWorkbench \} from "\.\/page-workbench\.js"/);
  assert.match(pages, /import \{ mount as mountSubagent \} from "\.\/page-subagent\.js"/);
  assert.match(pages, /id: "workbench"/);
  assert.match(pages, /id: "subagent"/);

  const workbench = await read("page-workbench.js");
  assert.match(workbench, /renderGoalPanel\(/, "目标分区仍由 goal 渲染件承载");
  assert.match(workbench, /renderWorkbenchSummary\(/, "任务分区仍由工作台摘要渲染件承载");
  assert.equal(workbench.includes("renderTeamBoard("), false, "B10d 退场：工作台页不再渲染团队看板");
  assert.match(workbench, /renderToolRecordBoard\(/, "工具记录仍由工具记录渲染件承载");

  const subagent = await read("page-subagent.js");
  assert.match(subagent, /from "\.\/subagent-graph\.js"/, "子代理页仍复用图拓扑渲染件");
});

test("保留面原样在册：终端页面源节点、文件详情抽屉、全部详情弹窗与左栏定时任务", async () => {
  const [html, css] = await Promise.all([read("index.html"), read("styles.css")]);
  for (const kept of [
    'id="terminal-panel"',
    'id="code-split"',
    'id="file-preview-pane"',
    'id="scheduled-task-section"',
    'id="scheduled-task-view"'
  ]) {
    assert.ok(html.includes(kept), `index.html 缺少保留资产 ${kept}`);
  }
  // 终端章节标识仍在，但节点已是页面源（非 tabpanel，2026-12-11）。
  const terminalTag = /<div[^>]*id="terminal-panel"[^>]*>/.exec(html)?.[0] || "";
  assert.ok(terminalTag.includes('data-right-panel="terminal"'), "终端面板章节标识保留");
  assert.doesNotMatch(terminalTag, /role="tabpanel"/, "终端已是页面，不再以 tabpanel 形态参与 dock");
  // 资源管理器旧面板已随 R9 第三步删除：外壳与三平级子页都不在册。
  for (const retired of ['data-right-panel="code"', 'code-pane-tabs', 'code-pane-worktree']) {
    assert.equal(html.includes(retired), false, `旧 code 面板资产必须删除：${retired}`);
  }
  // 详情保留面：节点详情与目标 / 角色会话是右栏详情子页的源节点（team-page 随 B10d 退场）。
  for (const source of ["node-detail-page", "goal-detail-page", "role-session-page"]) {
    assert.ok(html.includes(`id="${source}"`), `详情子页源节点必须保留：${source}`);
  }
  assert.equal(html.includes('id="team-page"'), false, "B10d 退场：team-page 已删除");
  assert.ok(css.includes(".code-split.is-preview-open"), "资源页详情位仍复用 .code-split 四态");
  // 拓扑 Canvas 的样式归 subagent-graph.js 的消费者（page-subagent），不许跟着旧宿主删掉。
  assert.ok(css.includes(".subagent-graph-canvas"), "拓扑画布样式必须保留");
});
