// session-group-first-frame.test.mjs — 首屏（冷启动第一帧）会话分组的两个判据：
// 「分组依据没到」不得被渲染成「未关联会话」，以及依据到位后签名必须变。
//
// QA 首屏现场：冷启动第一帧所有会话都落进「未关联会话」，后续快照到了才分组正确。
// 后端那一半（首帧快照必须带出 workspaces / session_workspaces，且不得为此唤醒空闲
// sessiond）由 gui/driver_deps_test.go 的
// TestDriverFirstSnapshotKeepsWorkspaceGroupingFacts 与
// application/hub/server 的 TestWorkspaceCatalogReadIsAnsweredByBoardWithoutWaking 钉。
// 本文件钉渲染层那一半。
//
// app.js 依赖模块级 DOM 不能 import，所以照 session-list-filter.test.mjs /
// composer-project-chip.test.mjs 的做法：从源码里**取出唯一的实现**（不复制逻辑），
// 用 new Function 只补它真正需要的依赖跑起来。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { hasWorkspaceGroupingFacts } from "./session-list-filter.js";
import { duplicateSuffix } from "./sidebar.js";
import { sessionsRenderSignature } from "./panel-signatures.js";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

// 分组键的词法（`__unbound__` / 未到占位）也从源码取：判据变了这里跟着变，不会
// 因为测试自己写死一个字符串而"永远绿"。
function constValue(name) {
  const match = app.match(new RegExp(`const ${name} = "([^"]+)";`));
  assert.ok(match, `app.js 里找不到 const ${name}`);
  return match[1];
}
const UNBOUND_WORKSPACE = constValue("UNBOUND_WORKSPACE");
const WORKSPACE_GROUP_PENDING = constValue("WORKSPACE_GROUP_PENDING");

const body = app.match(/function renderSessionGroups\([\s\S]*?\n\}\n/);
assert.ok(body, "找不到 renderSessionGroups（分组唯一实现）");

// 只补依赖，不改实现：行渲染本身用最小替身（本文件判的是"哪一行落在哪个组里"）。
const renderSessionGroups = new Function(
  "hasWorkspaceGroupingFacts",
  "isDotConversationSession",
  "UNBOUND_WORKSPACE",
  "WORKSPACE_GROUP_PENDING",
  "compareSessionRows",
  "sessionRow",
  "escapeHtml",
  "icon",
  "duplicateSuffix",
  "collapsedWorkspaceGroups",
  "readTitleTails",
  "writeTitleTails",
  `${body[0]}\nreturn renderSessionGroups;`
)(
  hasWorkspaceGroupingFacts,
  id => String(id || "").startsWith("s-dot-") || String(id || "").startsWith("cs-"),
  UNBOUND_WORKSPACE,
  WORKSPACE_GROUP_PENDING,
  (a, b) => String(a.id).localeCompare(String(b.id)),
  session => `<div data-session-row="${session.id}"></div>`,
  value => String(value ?? ""),
  () => "",
  duplicateSuffix,
  new Set(),
  () => ({}),
  () => {}
);

const items = [
  { id: "s1", name: "会话一" },
  { id: "s2", name: "会话二" }
];

// 判据本体（纯函数）先单钉一遍：空目录 + 空绑定表 = 依据未到；只要有任一份就到位。
test("hasWorkspaceGroupingFacts：两份事实都空才算「未到」", () => {
  assert.equal(hasWorkspaceGroupingFacts([], {}), false);
  assert.equal(hasWorkspaceGroupingFacts(new Map(), {}), false);
  assert.equal(hasWorkspaceGroupingFacts(undefined, undefined), false);
  assert.equal(hasWorkspaceGroupingFacts([], []), false, "sessionListSnapshot 的空缺省是数组，也按未到处理");
  assert.equal(hasWorkspaceGroupingFacts([{ id: "ws-a", name: "项目 A" }], {}), true);
  assert.equal(hasWorkspaceGroupingFacts([], { s1: "ws-a" }), true);
  assert.equal(hasWorkspaceGroupingFacts(new Map([["ws-a", "项目 A"]]), {}), true);
});

// ① 首帧：workspaces=[] + session_workspaces={} + 2 行会话 → 中性平铺。
// 既不许写「未关联会话」（那是在宣称"真的没绑"），也不许出现 __unbound__ 桶。
test("首帧分组依据整体未到：不写「未关联会话」，不产生 __unbound__ 组", () => {
  const html = renderSessionGroups(items, "", {}, new Map(), new Map());
  assert.equal(html.includes("未关联会话"), false, `依据未到时不得渲染「未关联会话」：${html}`);
  assert.equal(
    html.includes(`data-workspace-group="${UNBOUND_WORKSPACE}"`),
    false,
    `依据未到时不得出现 __unbound__ 分组：${html}`
  );
  assert.equal(html.includes("data-workspace-group="), false, "中性占位不画组头（不知道该叫什么就不起名字）");
  assert.match(html, /data-session-row="s1"/, "行本身照常渲染");
  assert.match(html, /data-session-row="s2"/, "行本身照常渲染");
});

// ② 依据到位：ws-a 只包 s1，__unbound__ 只包 s2。
test("catalog 到位后：ws-a 包 s1，「未关联会话」只包 s2", () => {
  const workspaceNames = new Map([["ws-a", "项目 A"]]);
  const html = renderSessionGroups(items, "", { s1: "ws-a" }, workspaceNames, new Map([["项目 A", 1]]));
  const groupFor = key => {
    const match = html.match(
      new RegExp(`data-workspace-group="${key}"[\\s\\S]*?<div class="session-group-body">([\\s\\S]*?)</div>\\s*</div>`)
    );
    assert.ok(match, `缺少分组 ${key}：${html}`);
    return match[1];
  };
  const projectRows = groupFor("ws-a");
  assert.match(projectRows, /data-session-row="s1"/);
  assert.equal(/data-session-row="s2"/.test(projectRows), false, "s2 没绑工作区，不得出现在 ws-a 组里");
  const unboundRows = groupFor(UNBOUND_WORKSPACE);
  assert.match(unboundRows, /data-session-row="s2"/);
  assert.equal(/data-session-row="s1"/.test(unboundRows), false, "s1 已绑 ws-a，不得出现在未关联组里");
  assert.match(html, /未关联会话/);
});

// ②-b 口径**不得放宽**：「工作区已消失」（绑定的 workspaceID 不在目录里）照样落
// 「未关联会话」——中性占位只覆盖"依据整体未到"这一种情形。
test("绑定指向不存在的工作区仍落「未关联会话」（口径不放宽）", () => {
  const html = renderSessionGroups(
    [{ id: "s-gone", name: "孤儿会话" }],
    "",
    { "s-gone": "ws-deleted" },
    new Map([["ws-a", "项目 A"]]),
    new Map()
  );
  assert.match(html, new RegExp(`data-workspace-group="${UNBOUND_WORKSPACE}"`));
  assert.match(html, /未关联会话/);
});

// ③ 重绘判据：首帧空 → 第二帧带 catalog 时签名必须变。否则 writePanelHTML 判等
// 跳过重写，第一帧那屏中性占位会一直挂着（修复等于白做）。
test("首帧空 → 第二帧带 catalog：sessionsRenderSignature 必须变化", () => {
  const signature = ({ sessionWorkspaces, workspaces }) => sessionsRenderSignature({
    items,
    currentID: "",
    displayOf: session => session.name || "",
    statusFactsOf: () => null,
    sessionWorkspaces,
    workspaceNames: new Map((workspaces || []).map(workspace => [workspace.id, workspace.name])),
    workspaceNameCounts: new Map((workspaces || []).map(workspace => [workspace.name, 1])),
    collapsedKeys: [],
    resumingSessionID: "",
    openSessionMenu: ""
  });
  const firstFrame = signature({ sessionWorkspaces: {}, workspaces: [] });
  const secondFrame = signature({
    sessionWorkspaces: { s1: "ws-a" },
    workspaces: [{ id: "ws-a", name: "项目 A" }]
  });
  assert.notEqual(firstFrame, secondFrame, "catalog 到达后签名必须变化，否则重绘被判等跳过");
  // 同一份输入必须稳定（判等才有意义）。
  assert.equal(
    secondFrame,
    signature({ sessionWorkspaces: { s1: "ws-a" }, workspaces: [{ id: "ws-a", name: "项目 A" }] })
  );
});

// ④ 任务列表必须清晰呈现 Dot 对话（独立分组「Dot 对话」），不得吞掉也不得落进「未关联会话」；
// 且 showLeftPage("tasks") 不得强制踢出正在查看的 Dot 对话（防止点击被踢回与 jumpToWorkerSession 竞态）。
test("任务列表展示 Dot 对话独立分组「Dot 对话」，且不强制踢出 Dot 会话", () => {
  const workspaceNames = new Map([["ws-a", "项目 A"]]);
  const mixed = [
    { id: "s1", name: "工程会话" },
    { id: "s-dot-alpha", name: "Alpha 管家" },
    { id: "cs-group-1", name: "项目群聊" }
  ];
  const html = renderSessionGroups(
    mixed,
    "s-dot-alpha",
    { s1: "ws-a", "s-dot-alpha": "chat:s-dot-alpha", "cs-group-1": "chat:cs-group-1" },
    workspaceNames,
    new Map([["项目 A", 1]])
  );
  assert.match(html, /data-workspace-group="__dots__"/, "Dot 对话必须归入独立分组 __dots__");
  assert.match(html, /Dot 对话/, "分组标题必须可读（Dot 对话）");
  assert.match(html, /data-session-row="s-dot-alpha"/, "1:1 Dot 私聊必须在任务列表可见");
  assert.match(html, /data-session-row="cs-group-1"/, "Dot 群聊必须在任务列表可见");
  assert.equal(
    html.includes('data-workspace-new-session="__dots__"'),
    false,
    "Dot 对话分组不是工作区，不得渲染新建工作区会话按钮"
  );
  const showLeftPageSrc = app.match(/function showLeftPage\([\s\S]*?\n\}\n/);
  assert.ok(showLeftPageSrc, "找不到 showLeftPage");
  assert.equal(
    /active === "tasks" && isDotConversationSession/.test(showLeftPageSrc[0]),
    false,
    "showLeftPage('tasks') 不得强制踢出 Dot 对话（会导致点击被踢回及 jumpToWorkerSession 并发竞态）"
  );
});
