// session-list-child-view.test.mjs — 查看子代理（子会话视图）时左侧栏的两条判据。
//
// 用户报告（原话）：「查看子代理的时候，置顶会话现在在闪烁，之前置顶会话是没有出现的。」
// 两半根因都在侧栏渲染入口 app.js 的 renderSessions：
//
//   ① 补行把刚被 sessionListRows 剔掉的下级会话又补了回来。E11/B8-1 的口径是
//      「下级会话不进侧栏」（session-list-filter.js:1-11、docs/2026-12-12-child-session-
//      management/plan.md:950、Go 侧 application/session/viewstate/session_runtime.go 的
//      WithLiveSessionRowsLocked 对子代理会话不补行 + live_session_rows_test.go 的
//      2026-10-30 用户口径）。侧栏因此多出一条子代理行，带着完整 ⋯ 菜单——用户口语里
//      的「置顶会话」就是那个菜单项的唯一文案（app.js 的 sessionMenuHTML）。
//   ② 那条补行行的事实来自活体快照（行名由实时对话派生 / 状态点来自实时事实），
//      sessionsRenderSignature 于是每来一次子代理事件就判定「变了」→ writePanelHTML
//      重写 #session-list 的整个 innerHTML → syncSessionMenu() 重建挂在 body 上的
//      ⋯ 浮层并 visibility:hidden→visible 重贴位 → 菜单/那一行在闪。
//
// 顶层会话视图不会闪：当前会话本来就在目录行里（稳定行名 + updated_at），不走补行。
//
// app.js 依赖模块级 DOM 不能 import，所以照 session-group-first-frame.test.mjs 的做法
// 从源码里取出**唯一的实现**（不复制逻辑），只补它真正需要的依赖跑起来。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { hasWorkspaceGroupingFacts, isChildSessionRow, sessionListRows } from "./session-list-filter.js";
import { sessionsRenderSignature } from "./panel-signatures.js";
import {
  compareSessionRows,
  duplicateSuffix,
  rememberSessionFacts,
  sessionDisplayTitle,
  sessionTitleFromMessages,
  sessionTitleFromMemory
} from "./sidebar.js";
import { createSessionStatusTable } from "./session-status.js";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

// ── ① 判据本体：过滤前问"这个会话是不是下级会话行" ─────────────────────────
test("isChildSessionRow：只认得过滤前的 is_subsession===true 那一行", () => {
  const rows = [
    { id: "parent", is_subsession: false },
    { id: "child", is_subsession: true },
    { id: "legacy" },
    { id: "stringy", is_subsession: "true" }
  ];
  assert.equal(isChildSessionRow(rows, "child"), true);
  assert.equal(isChildSessionRow(rows, "parent"), false);
  assert.equal(isChildSessionRow(rows, "legacy"), false, "字段缺失按顶层会话处理（旧 hub）");
  assert.equal(isChildSessionRow(rows, "stringy"), false, "字符串 \"true\" 不算下级（与 sessionListRows 同词法）");
  assert.equal(isChildSessionRow(rows, "missing"), false);
  assert.equal(isChildSessionRow(rows, ""), false);
  assert.equal(isChildSessionRow(null, "child"), false);
  assert.equal(isChildSessionRow(undefined, "child"), false);
  // 反查的一致性：被 sessionListRows 剔掉的那一行，正是 isChildSessionRow 为真的那一行。
  assert.equal(sessionListRows(rows).some(row => row.id === "child"), false);
});

// ── ② 源码门禁：补行必须以这条判据为前置条件，且行名不得来自活体对话 ────────
test("app.js：补行必须排除下级会话，且行名不得用活体派生的 currentName", () => {
  const line = app.split("\n").find(text => text.includes("items.unshift({ id: currentID"));
  assert.ok(line, "找不到「当前会话补行」这一处（renderSessions）");
  assert.match(line, /name:\s*""/,
    "补行行名必须留空：用 currentName（实时对话派生）会让会话窗口翻页时签名每帧翻转，整块侧栏重画");
  const guard = app.split("\n")[app.split("\n").indexOf(line) - 1];
  assert.match(guard, /!isChildSessionRow\(catalogRows, currentID\)/,
    "补行必须排除下级会话（E11/B8-1：下级会话不进侧栏；Go 侧 WithLiveSessionRowsLocked 同口径）");
  assert.match(guard, /if \(currentID && !current\.draft/, "草稿不补行的既有口径不得放宽");
  const hits = app.split("\n").filter(text => text.includes("sessionListRows("));
  assert.equal(hits.length, 1, "过滤判据仍只调用一次");
});

// ── ③④ 行为：用源码里取出的 renderSessions 跑「查看子代理」帧序列 ───────────
const body = app.match(/function renderSessions\(sessions, current, capabilities, sessionWorkspaces, workspaces\) \{[\s\S]*?\n\}\n/);
assert.ok(body, "找不到 renderSessions（侧栏渲染唯一入口）");
const lastRenderLine = app.match(/let lastSessionsRender = null;\n/);
assert.ok(lastRenderLine, "找不到 lastSessionsRender（沿用上一帧分组依据的那一格）");

// renderSessions 会读的模块级状态：分组依据沿用（lastSessionsRender）、状态表、DOM 宿主、
// 幂等写入口、分组渲染、折叠态。全部用最小替身，只判"哪一行落进 DOM"与"写了几次"。
const sessionStatus = createSessionStatusTable();
const elements = {
  "session-count": { textContent: "" },
  "session-list": { innerHTML: "", querySelector: () => null }
};
const state = { resumingSessionID: "", openSessionMenu: "" };
const collapsedWorkspaceGroups = new Set();
let writes = 0;
let menuSyncs = 0;
const panelSignatures = new WeakMap();
let lastSignature = "";

function writePanelHTML(host, signature, html = signature) {
  if (!host) return false;
  if (panelSignatures.get(host) === signature) return false;
  panelSignatures.set(host, signature);
  lastSignature = signature;
  if (host.innerHTML !== html) host.innerHTML = html;
  writes += 1;
  return true;
}

// 行渲染替身：本文件判的是"哪一行在不在 DOM 里"，行内 HTML 不是判据。
const sessionRow = (session, currentID) =>
  `<div data-session-row="${session.id}" data-pinned="${session.meta?.pinned ? "1" : "0"}"></div>`;

const groupsBody = app.match(/function renderSessionGroups\(items, currentID, sessionWorkspaces, workspaceNames, workspaceNameCounts\) \{[\s\S]*?\n\}\n/);
assert.ok(groupsBody, "找不到 renderSessionGroups（分组唯一实现）");
const renderSessionGroups = new Function(
  "hasWorkspaceGroupingFacts", "isDotConversationSession", "UNBOUND_WORKSPACE", "WORKSPACE_GROUP_PENDING",
  "compareSessionRows", "sessionRow", "escapeHtml", "icon", "duplicateSuffix",
  "collapsedWorkspaceGroups", "readTitleTails", "writeTitleTails",
  `${groupsBody[0]}\nreturn renderSessionGroups;`
)(
  hasWorkspaceGroupingFacts,
  () => false,
  "__unbound__",
  "__workspace_pending__",
  compareSessionRows,
  sessionRow,
  value => String(value ?? ""),
  () => "",
  duplicateSuffix,
  collapsedWorkspaceGroups,
  () => ({}),
  () => {}
);

const client = { current: () => ({ conversation: clientConversation }) };
let clientConversation = [];

const renderSessions = new Function(
  "sessionListRows", "hasWorkspaceGroupingFacts", "isChildSessionRow", "sessionTitleFromMessages",
  "rememberSessionFacts", "sessionStatus", "elements", "sessionDisplayTitle",
  "sessionTitleFromMemory", "writePanelHTML", "sessionsRenderSignature",
  "renderSessionGroups", "bindSessionListActions", "state", "syncSessionMenu", "client",
  "collapsedWorkspaceGroups",
  `${lastRenderLine[0]}${body[0]}\nreturn renderSessions;`
)(
  sessionListRows, hasWorkspaceGroupingFacts, isChildSessionRow, sessionTitleFromMessages,
  rememberSessionFacts, sessionStatus, elements, sessionDisplayTitle,
  sessionTitleFromMemory, writePanelHTML, sessionsRenderSignature,
  renderSessionGroups, () => {}, state,
  () => { menuSyncs += 1; }, client, collapsedWorkspaceGroups
);

const workspaces = [{ id: "ws-a", name: "项目 A" }];

const domRows = () => (elements["session-list"].innerHTML.match(/data-session-row="[^"]*"/g) || [])
  .map(text => text.slice('data-session-row="'.length, -1));

// 每个场景从"这份面板还没写过"开始：签名缓存必须清掉，否则第二次渲染天然不写。
function resetSidebar() {
  panelSignatures.delete(elements["session-list"]);
  elements["session-list"].innerHTML = "";
  writes = 0;
  menuSyncs = 0;
  lastSignature = "";
}

// 子代理视图的帧序列：父会话已置顶在同一工作区组，子代理在跑（每帧都在推进活体事实）。
function childFrames() {
  const frames = [];
  for (let index = 0; index < 5; index += 1) {
    frames.push({
      // 子代理的会话窗口第 2 帧起才把第一条真人输入带回来（翻页/流式期间的真实形态）
      conversation: index < 2 ? [] : [{ role: "user", content: "子任务一" }],
      running: index % 2 === 0,
      sessions: [
        { id: "parent", name: "父会话", status: "idle", updated_at: "2026-12-16T10:00:00Z", meta: { pinned: true } },
        { id: "child-1", name: "", status: "running", is_subsession: true, updated_at: "2026-12-16T10:00:05Z" }
      ],
      current: { id: "child-1", name: "" },
      sessionWorkspaces: { parent: "ws-a", "child-1": "ws-a" }
    });
  }
  return frames;
}

test("查看子代理：侧栏不得出现子代理行，已置顶的父会话行照常在内", () => {
  resetSidebar();
  for (const frame of childFrames()) {
    clientConversation = frame.conversation;
    sessionStatus.write("child-1", {
      status: frame.running ? "running" : "idle", approvalCount: 0, unread: false, failureKind: ""
    });
    renderSessions(frame.sessions, frame.current, {}, frame.sessionWorkspaces, workspaces);
  }
  const rows = domRows();
  assert.deepEqual(rows, ["parent"],
    `侧栏里不得出现下级会话行（E11/B8-1：下级会话不进侧栏）：${rows.join(", ")}`);
  assert.match(elements["session-list"].innerHTML, /data-session-row="parent"[^>]*data-pinned="1"/,
    "已置顶的父会话行必须照旧渲染（置顶的组内排序没被这条修复动过）");
});

test("查看子代理：子代理事件流不得让侧栏重画（那一屏本来就与子会话无关）", () => {
  resetSidebar();
  const frames = childFrames();
  for (const frame of frames) {
    clientConversation = frame.conversation;
    sessionStatus.write("child-1", {
      status: frame.running ? "running" : "idle", approvalCount: 0, unread: false, failureKind: ""
    });
    renderSessions(frame.sessions, frame.current, {}, frame.sessionWorkspaces, workspaces);
  }
  assert.equal(writes, 1,
    `子代理每来一次事件都不该重写 #session-list（一屏里实际写了 ${writes} 次）`);
  assert.equal(menuSyncs, 1,
    `⋯ 浮层菜单不该跟着重贴位（syncSessionMenu 只在列表真被重写时才跑，实际跑了 ${menuSyncs} 次）`);
});

test("补行行名不得来自活体对话：会话窗口翻页不得让侧栏重画", () => {
  resetSidebar();
  const sessions = [
    { id: "parent", name: "父会话", status: "idle", updated_at: "2026-12-16T10:00:00Z", meta: { pinned: true } }
  ];
  const bindings = { parent: "ws-a", "fresh-3": "ws-a" };
  const current = { id: "fresh-3", name: "" };
  const frame = conversation => {
    clientConversation = conversation;
    const before = writes;
    renderSessions(sessions, current, {}, bindings, workspaces);
    return writes - before;
  };
  // 第 1 帧：目录慢一拍 + 实时对话还是空的 → 补行，展示"未命名会话"。
  frame([]);
  // 第 2 帧：会话窗口把第一条真人输入带回来 → 行名/展示都变成"第一问"（这一帧该重画）。
  const titled = frame([{ role: "user", content: "第一问" }]);
  assert.equal(titled, 1, "标题第一次出现时该重画这一屏");
  assert.ok(lastSignature.includes("第一问"), "展示标题进了签名");
  // 第 3 帧：窗口翻页把那一行换出去了（currentName 又变空）——**展示没变**（标题记忆兜住），
  // 于是这一帧一次都不该重写（行名若取活体值，签名会翻回去 → 整块侧栏白闪一次）。
  const flipped = frame([]);
  assert.equal(flipped, 0, `会话窗口翻页不得让侧栏重画（实际写了 ${flipped} 次）`);
  assert.ok(lastSignature.includes("第一问"), "展示标题仍由标题记忆兜住，不得退回「未命名会话」");
});

test("口径不放宽：顶层会话缺席目录时照旧补行（新建会话不至于在侧栏里没有自己）", () => {
  resetSidebar();
  // 目录慢一拍：当前会话（顶层，不是下级会话）还没进目录行。
  const sessions = [
    { id: "parent", name: "父会话", status: "idle", updated_at: "2026-12-16T10:00:00Z", meta: { pinned: true } }
  ];
  const current = { id: "fresh-1", name: "新会话" };
  renderSessions(sessions, current, {}, { parent: "ws-a", "fresh-1": "ws-a" }, workspaces);
  const rows = domRows();
  assert.ok(rows.includes("fresh-1"), `缺席的当前顶层会话必须补一行：${rows.join(", ")}`);
  assert.ok(rows.includes("parent"), "目录行照旧渲染");
  // 补行行名留空，展示走标题记忆（rememberSessionFacts 已记下 current.name）。
  assert.equal(rememberSessionFacts(sessions, "fresh-1", current.name), undefined);
  assert.equal(sessionTitleFromMemory("fresh-1"), "新会话");
  assert.equal(lastSignature.includes("fresh-1"), true, "补行行进了签名");
});

test("补行行名留空后，标题仍由标题记忆兜住（不退回「未命名会话」）", () => {
  resetSidebar();
  const sessions = [
    { id: "parent", name: "父会话", status: "idle", updated_at: "2026-12-16T10:00:00Z", meta: { pinned: true } }
  ];
  renderSessions(sessions, { id: "fresh-2", name: "新会话二" }, {}, { "fresh-2": "ws-a" }, workspaces);
  assert.match(elements["session-list"].innerHTML, /data-session-row="fresh-2"/);
  // 与 sessionRow 的展示判据同源：行名（空）之外查标题记忆。
  assert.equal(sessionDisplayTitle({ id: "fresh-2", name: "" }, sessionTitleFromMemory("fresh-2")), "新会话二");
});
