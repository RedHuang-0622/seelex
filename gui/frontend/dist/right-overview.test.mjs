import assert from "node:assert/strict";
import test from "node:test";
import {
  RIGHT_OVERVIEW_CSS,
  renderRightCapsuleSummary,
  renderRightIslandSummary,
  selectRelevantTodos
} from "./right-overview.js";

test("RIGHT_OVERVIEW_CSS 导出非空样式且不含裸数字 z-index", () => {
  assert.ok(typeof RIGHT_OVERVIEW_CSS === "string" && RIGHT_OVERVIEW_CSS.length > 100);
  assert.equal(/z-index\s*:\s*-?\d+/.test(RIGHT_OVERVIEW_CSS), false);
});

test("renderRightCapsuleSummary 渲染无变更与带行级增删统计的变更", () => {
  const empty = renderRightCapsuleSummary({ changes: null });
  assert.ok(empty.includes("无变更"));

  const zero = renderRightCapsuleSummary({ changes: { total: 0, totalAdded: 0, totalDeleted: 0, entries: [] } });
  assert.ok(zero.includes("无变更"));

  const active = renderRightCapsuleSummary({
    changes: {
      total: 3,
      totalAdded: 42,
      totalDeleted: 18,
      entries: [{ path: "a.go", added: 42, deleted: 18 }]
    }
  });
  assert.ok(active.includes("变更 3"));
  assert.ok(active.includes("+42"));
  assert.ok(active.includes("-18"));

  const filesOnly = renderRightCapsuleSummary({
    changes: { total: 2, entries: [{ path: "a.go" }, { path: "b.go" }] }
  });
  assert.ok(filesOnly.includes("变更 2"));
  assert.ok(!filesOnly.includes("+0"));
});

test("selectRelevantTodos 最多返回 3 条并围绕进行中项取上下文", () => {
  const todos = [
    { id: "t1", kind: "todo", status: "done", task: "第一步" },
    { id: "t2", kind: "todo", status: "done", task: "第二步" },
    { id: "t3", kind: "todo", status: "doing", task: "第三步（进行中）" },
    { id: "t4", kind: "todo", status: "pending", task: "第四步" },
    { id: "t5", kind: "todo", status: "pending", task: "第五步" }
  ];
  const picked = selectRelevantTodos(todos);
  assert.equal(picked.length, 3);
  assert.deepEqual(picked.map(t => t.id), ["t2", "t3", "t4"]);
});

test("renderRightIslandSummary 渲染 6 项缩略摘要且不含冗长图例表", () => {
  const html = renderRightIslandSummary({
    snapshot: {
      runtime: {
        goal_governance: {
          active: true,
          stack: [{ id: "g-1", active: true, title: "重构右栏浮岛\n第二行不应出现在单行标题里" }]
        },
        subagent_tree: [
          { id: "sub-1", role: "前端", status: "running", goal: "实现胶囊组件" },
          { id: "sub-2", role: "测试", status: "done", goal: "补全单测" }
        ],
        teamwork_board: {
          jobs: [
            { handle: "j1", state: "running" },
            { handle: "j2", state: "done" }
          ]
        },
        context_usage: {
          available: true,
          window: 100000,
          hard_line: 80000,
          zones: [
            { kind: "system", tokens: 10000, injected: true },
            { kind: "history", tokens: 25000, injected: true }
          ]
        },
        work_table: [
          { id: "td-1", kind: "todo", status: "done", task: "阅读源码" },
          { id: "td-2", kind: "todo", status: "doing", task: "编写 right-overview.js" },
          { id: "td-3", kind: "todo", status: "pending", task: "接线 app.js" },
          { id: "td-4", kind: "todo", status: "pending", task: "跑 node:test" },
          { id: "tk-1", kind: "task", status: "running", task: "后台构建" }
        ]
      }
    },
    changes: {
      total: 3,
      totalAdded: 42,
      totalDeleted: 18,
      entries: [{ path: "a.js" }]
    }
  });

  // 1. Goal：只取第一行
  assert.ok(html.includes("重构右栏浮岛"));
  assert.ok(!html.includes("第二行不应出现在单行标题里"));

  // 2. Subagent：1/2 活跃 + identicon SVG + 谁在做什么
  assert.ok(html.includes("1/2 活跃"));
  assert.ok(html.includes('class="identicon"'));
  assert.ok(html.includes("前端: 实现胶囊组件"));

  // 3. Changes
  assert.ok(html.includes("3 文件"));
  assert.ok(html.includes("+42"));
  assert.ok(html.includes("-18"));

  // 4. Background jobs (1 running from board.jobs + 1 running from work_table task = 2/3)
  assert.ok(html.includes("2/3 运行中"));

  // 5. Context usage bar：紧凑条，不含 8 行图例表
  assert.ok(html.includes("right-overview-usage-bar"));
  assert.ok(html.includes("35.0%"));
  assert.ok(!html.includes("context-usage-legend"));

  // 6. Todo：最多 3 条 + 查看全部跳转 workbench:todo
  const todoItems = html.match(/class="right-ov-todo-item/g) || [];
  assert.equal(todoItems.length, 3);
  assert.ok(html.includes('data-right-jump="workbench:todo"'));
  assert.ok(html.includes("查看全部"));
});

test("renderRightIslandSummary 转义恶意文本防注入", () => {
  const html = renderRightIslandSummary({
    snapshot: {
      runtime: {
        goal_governance: { active: true, stack: [{ active: true, title: "<script>alert(1)</script>" }] },
        subagent_tree: [{ id: "s1", role: "<img src=x>", status: "running", goal: "<b>xss</b>" }],
        work_table: [{ id: "t1", kind: "todo", status: "doing", task: "<svg onload=alert(1)>" }]
      }
    }
  });
  assert.ok(!html.includes("<script>alert(1)</script>"));
  assert.ok(!html.includes("<img src=x>"));
  assert.ok(!html.includes("<b>xss</b>"));
  assert.ok(!html.includes("<svg onload=alert(1)>"));
  assert.ok(html.includes("&lt;script&gt;"));
});
