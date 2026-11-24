import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { renderWorkbenchSummary } from "./workbench-summary.js";

const rows = [
  { id: "todo-1", kind: "todo", task: "核对发布清单", description: "检查 artifacts", status: "doing", trace: [
    { at: "2026-10-20T10:00:00Z", status: "completed", operation: "inspect" }
  ] },
  { id: "task-1", kind: "task", task: "构建 Windows 包", description: "产出 exe", status: "running", session_id: "s1" },
  { id: "sub-1", kind: "subagent", assignee: "code-review", task: "审查安装脚本", description: "并行审查", status: "completed", session_id: "s1" }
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

test("subagent rows clearly show avatar, subagent name/role, and current task", () => {
  const html = renderWorkbenchSummary(rows, { viewSessionID: "s1" });
  assert.match(html, /data-workbench-section="task"/);
  assert.match(html, /data-workbench-section="subagent"/);
  assert.match(html, /class="workbench-run-list"/);
  assert.equal((html.match(/class="workbench-run-row/g) || []).length, 2);
  assert.match(html, /data-identicon="agent:code-review"/, "subagent 行必须带 identicon 头像");
  assert.match(html, /class="workbench-agent-name">code-review<\/span>/, "subagent 行必须显示子代理名称/角色");
  assert.match(html, /class="workbench-run-task"><strong>审查安装脚本<\/strong><\/span>/, "subagent 行必须明确显示当前任务");
});

test("subagent resolves session title when assignee uses subagent:id prefix", () => {
  const html = renderWorkbenchSummary([
    { id: "sub-2", kind: "subagent", assignee: "subagent:s2", task: "运行回归测试", status: "running", session_id: "s1" }
  ], {
    viewSessionID: "s1",
    sessionTitle: (id) => (id === "s2" ? "测试助手" : "")
  });
  assert.match(html, /data-identicon="agent:测试助手"/);
  assert.match(html, /class="workbench-agent-name">测试助手<\/span>/);
  assert.match(html, /运行回归测试/);
});

test("empty todo keeps an explicit actionable empty state", () => {
  const html = renderWorkbenchSummary([], { viewSessionID: "s1" });
  assert.match(html, /暂时没有 todo 项/);
  assert.doesNotMatch(html, /data-workbench-section="task"/);
  assert.doesNotMatch(html, /data-workbench-section="subagent"/);
});
