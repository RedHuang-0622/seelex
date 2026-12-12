import assert from "node:assert/strict";
import test from "node:test";
import {
  RIGHT_OVERVIEW_CSS,
  computeRightOverviewMeta,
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

test("renderRightIslandSummary 无活跃 Goal 时不渲染 GOAL，有活跃 Goal 时显示单行标题与紧凑上下文条", () => {
  const idleHtml = renderRightIslandSummary({ snapshot: { runtime: {} } });
  assert.ok(!idleHtml.includes("GOAL"));
  assert.ok(!idleHtml.includes("暂无运行中目标"));

  const payload = {
    snapshot: {
      session: { id: "main-1" },
      runtime: {
        goal_governance: {
          active: true,
          stack: [{ id: "g-1", active: true, title: "重构右栏浮岛\n第二行不应出现在单行标题里" }]
        },
        subagent_lists: [{
          session_id: "main-1",
          subsessions: [
            { sub_id: "sub-1", session_id: "sub-1", title: "实现胶囊组件", status: "running" },
            { sub_id: "sub-2", session_id: "sub-2", title: "补全单测", status: "done" }
          ]
        }],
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
  };

  const html = renderRightIslandSummary(payload);
  assert.ok(html.includes("重构右栏浮岛"));
  assert.ok(!html.includes("第二行不应出现在单行标题里"));
  assert.ok(html.includes("right-overview-usage-bar"));
  assert.ok(html.includes("35.0%"));
  assert.ok(!html.includes("context-usage-legend"));
  assert.ok(!html.includes("SUBAGENT"), "重复项应整合进下方导航行");

  const meta = computeRightOverviewMeta(payload);
  assert.ok(meta.changesMetaHtml.includes("+42"));
  assert.ok(meta.changesMetaHtml.includes("-18"));
  assert.equal(meta.filesMetaHtml, "3 个文件");
  assert.equal(meta.todoMetaHtml, "4");
  assert.ok(meta.subagentMetaHtml.includes(">2<"));
  assert.ok(meta.subagentMetaHtml.includes("right-ov-avatars-strip"));
  assert.ok(meta.subagentMetaHtml.includes('class="identicon"'));
  assert.equal(meta.jobsMetaHtml, "3");
});

test("右栏概览的子代理头像 seed 取稳定会话 id（回执没有 role）", () => {
  const fromTree = computeRightOverviewMeta({
    snapshot: {
      session: { id: "main-1" },
      runtime: {
        subagent_lists: [{
          session_id: "main-1",
          subsessions: [{ sub_id: "s1", session_id: "s1", title: "代码审查", status: "running" }]
        }],
        work_table: []
      }
    }
  });
  assert.ok(fromTree.subagentMetaHtml.includes('data-identicon="agent:s1"'));

  // role 缺失时才退稳定 id（source_id），不拿展示名 / 会话标题当身份。
  const fromWorkTable = computeRightOverviewMeta({
    snapshot: {
      runtime: {
        subagent_lists: [],
        work_table: [{ id: "subagent:n1", kind: "subagent", source_id: "n1", assignee: "subagent:s2", status: "running", task: "x" }]
      }
    }
  });
  assert.ok(fromWorkTable.subagentMetaHtml.includes('data-identicon="agent:n1"'));
  assert.ok(!fromWorkTable.subagentMetaHtml.includes('data-identicon="agent:s2"'));
});

test("renderRightIslandSummary 转义恶意文本防注入", () => {
  const html = renderRightIslandSummary({
    snapshot: {
      session: { id: "main-1" },
      runtime: {
        goal_governance: { active: true, stack: [{ active: true, title: "<script>alert(1)</script>" }] },
        subagent_lists: [{
          session_id: "main-1",
          subsessions: [{ sub_id: "s1", session_id: "s1", title: "<img src=x><b>xss</b>", status: "running" }]
        }],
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
