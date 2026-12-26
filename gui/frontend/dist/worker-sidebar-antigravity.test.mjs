// worker-sidebar-antigravity.test.mjs — WorkerAgent 左栏（Antigravity 工作区优先设计语言）与
// 输入框底部初始化前项目选择器门禁。
// 验证：
//   1) 顶部单条全宽「+ 新建会话」（#new-session），不再与「添加项目」并排；
//   2) 「已固定」置顶会话区块位于「+ 新建会话」与「项目」之间，支持折叠并只在有置顶会话时展示；
//   3) 「项目」分组头右侧对齐「+」添加项目按钮（#add-project-button），直达项目登记页（Step 2）；
//   4) 工作区优先的无框可折叠项目分组（文件夹图标 + 单行省略项目名 + 右侧 + 一键新建会话），
//      会话行展示右对齐相对时间（1d / 19h 等），hover 切换为紧凑置顶/删除/更多操作；
//   5) 输入框底部项目胶囊（#composer-project-chip）在会话初始化前（空 session.id / 草稿态）
//      也可直接点击选择项目并绑定（空 session.id 走 BeginNewSessionInWorkspace，已有会话走 BindWorkspace）。
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { cssRules } from "./css-constitution-gates.mjs";
import { hasWorkspaceGroupingFacts } from "./session-list-filter.js";
import { duplicateSuffix, formatRelativeSessionTime } from "./sidebar.js";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

test("左栏层级：顶部单条全宽「+ 新建会话」→「已固定」→「项目」头右侧「+」添加项目", async () => {
  const [html, app, css] = await Promise.all([read("index.html"), read("app.js"), read("styles.css")]);

  const tasksStart = html.indexOf('id="left-page-tasks"');
  const tasksEnd = html.indexOf('id="left-page-scheduled"');
  assert.ok(tasksStart > 0 && tasksEnd > tasksStart, "找不到 #left-page-tasks 区块");
  const tasksHtml = html.slice(tasksStart, tasksEnd);

  const quickStart = tasksHtml.indexOf('class="sidebar-quick-actions"');
  const pinnedStart = tasksHtml.indexOf('id="pinned-sessions-section"');
  const projectsHeadStart = tasksHtml.indexOf('class="section-title sessions-list-head"');
  const sessionListStart = tasksHtml.indexOf('id="session-list"');
  assert.ok(quickStart >= 0, "左栏缺少顶部动作条 .sidebar-quick-actions");
  assert.ok(pinnedStart > quickStart, "「已固定」区块必须位于顶部新建按钮下方");
  assert.ok(projectsHeadStart > pinnedStart, "「项目」分组头必须位于「已固定」区块下方");
  assert.ok(sessionListStart > projectsHeadStart, "#session-list 必须位于「项目」分组头下方");

  const quickBlock = tasksHtml.slice(quickStart, pinnedStart);
  assert.ok(quickBlock.includes('id="new-session"') && quickBlock.includes("新建会话"), "顶部动作条必须保留全宽 #new-session「新建会话」");
  assert.equal(quickBlock.includes('id="add-project-button"'), false, "顶部动作条不再并排放置 #add-project-button");

  const pinnedBlock = tasksHtml.slice(pinnedStart, projectsHeadStart);
  assert.ok(pinnedBlock.includes("已固定"), "置顶会话区标题必须为「已固定」");
  assert.ok(pinnedBlock.includes('id="pinned-sessions-toggle"'), "「已固定」区必须支持折叠切换");
  assert.ok(pinnedBlock.includes('id="pinned-session-list"'), "「已固定」区必须提供 #pinned-session-list 容器");

  const projectsHeadBlock = tasksHtml.slice(projectsHeadStart, sessionListStart);
  assert.ok(projectsHeadBlock.includes(">项目<"), "项目分组头文案必须简洁为「项目」");
  assert.ok(projectsHeadBlock.includes('id="add-project-button"'), "「项目」分组头右侧必须放置 #add-project-button");

  // 样式：顶部动作条为单列全宽。
  const rules = cssRules(css);
  const lastBody = (selector) => {
    const matched = rules.filter(r => r.selector.split(",").map(s => s.trim()).includes(selector));
    return matched.length ? matched[matched.length - 1].body : "";
  };
  assert.match(lastBody(".sidebar-quick-actions"), /grid-template-columns\s*:\s*minmax\(0,\s*1fr\)/, "顶部动作条应为单列全宽布局");

  // JS 接线：#add-project-button 直接打开项目登记步骤（Step 2），不经过混合第一步。
  assert.ok(app.includes('"add-project-button"'), "app.js elements 注册表必须包含 add-project-button");
  assert.ok(app.includes('elements["add-project-button"].addEventListener("click", openAddProjectModal)'), "#add-project-button 必须绑定 openAddProjectModal");
  const openAddSrc = app.match(/function openAddProjectModal\(\) \{[\s\S]*?\n\}/)?.[0] || "";
  assert.ok(openAddSrc.length > 0, "找不到 openAddProjectModal");
  assert.ok(openAddSrc.includes("showNewSessionStep(2)"), "openAddProjectModal 必须直达 Step 2 项目添加页");
  assert.ok(openAddSrc.includes("renderNewSessionWorkspaces()"), "openAddProjectModal 必须刷新已有项目列表");
});

test("工作区项目分组：带文件夹图标、折叠态持久化、右侧 + 一键在该项目新建会话", async () => {
  const app = await read("app.js");

  const body = app.match(/function renderSessionGroups\([\s\S]*?\n\}\n/);
  assert.ok(body, "找不到 renderSessionGroups");

  const collapsed = new Set(["ws-b"]);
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
    id => String(id || "").startsWith("s-dot-"),
    "__unbound__",
    "__workspace_pending__",
    (a, b) => String(a.id).localeCompare(String(b.id)),
    session => `<div data-session-row="${session.id}"></div>`,
    value => String(value ?? ""),
    (name) => `<svg data-mock-icon="${name}"></svg>`,
    duplicateSuffix,
    collapsed,
    () => ({}),
    () => {}
  );

  const items = [
    { id: "s1", name: "任务一" },
    { id: "s2", name: "任务二" },
    { id: "s3", name: "草稿" }
  ];
  const html = renderSessionGroups(
    items,
    "s1",
    { s1: "ws-a", s2: "ws-b" },
    new Map([["ws-a", "Seelex"], ["ws-b", "Seele"]]),
    new Map([["Seelex", 1], ["Seele", 1]])
  );

  assert.ok(html.includes('data-project-new-session="ws-a"'), "项目分组头必须带 data-project-new-session 一键新建会话按钮");
  assert.ok(html.includes('data-workspace-new-session="ws-a"'), "保持 data-workspace-new-session 兼容属性");
  assert.ok(html.includes('data-mock-icon="folder"'), "工作区分组头必须渲染文件夹图标");
  assert.ok(html.includes('class="session-group is-collapsed" data-workspace-group="ws-b"'), "已折叠的项目分组必须带 is-collapsed 类");
  assert.ok(html.includes('aria-expanded="false"'), "已折叠分组按钮必须标注 aria-expanded=false");
  assert.ok(html.includes('data-add-project="1"'), "未关联会话分组头提供轻量的添加项目入口");

  // 事件分派同时支持 data-project-new-session 与 data-add-project，折叠态写入 localStorage。
  assert.ok(app.includes("data.workspaceNewSession || data.projectNewSession"), "dispatchSessionListAction 必须响应 data-project-new-session");
  assert.ok(app.includes("data.addProject !== undefined"), "dispatchSessionListAction 必须响应 data-add-project");
  assert.ok(app.includes('storageSet("seelex.collapsed-workspace-groups"'), "分组折叠状态必须持久化到 localStorage");
});

test("极简会话行：柔和 --hl-fill 选中态、右对齐相对时间（1d / 19h）与 hover 快捷操作、4px 细滚动条", async () => {
  const [app, css] = await Promise.all([read("app.js"), read("styles.css")]);
  const rules = cssRules(css);

  // 相对时间格式化覆盖 <1m / m / h / d / mo / y。
  const now = Date.parse("2026-12-26T12:00:00Z");
  assert.equal(formatRelativeSessionTime("2026-12-26T11:59:40Z", now), "<1m");
  assert.equal(formatRelativeSessionTime("2026-12-26T11:45:00Z", now), "15m");
  assert.equal(formatRelativeSessionTime("2026-12-25T17:00:00Z", now), "19h");
  assert.equal(formatRelativeSessionTime("2026-12-25T10:00:00Z", now), "1d");
  assert.equal(formatRelativeSessionTime("", now), "");

  // 会话行包含紧凑相对时间与 hover 快捷置顶/删除按钮，并给当前行标注 is-active。
  const rowFn = app.match(/function sessionRow\([\s\S]*?\n\}/)?.[0] || "";
  assert.ok(rowFn.includes('active ? " is-active" : ""'), "当前活动会话行必须在 .session-row 上标注 is-active");
  assert.ok(rowFn.includes("formatRelativeSessionTime("), "会话行必须调用 formatRelativeSessionTime 计算相对时间");
  assert.ok(rowFn.includes('class="session-row-time"'), "会话行必须渲染右对齐相对时间节点 .session-row-time");
  assert.ok(rowFn.includes("session-row-actions"), "会话行必须包含 hover 显现的 .session-row-actions 容器");
  assert.ok(rowFn.includes("data-pin-session="), "会话行必须包含紧凑快捷置顶按钮");
  assert.ok(rowFn.includes("data-session-del="), "会话行必须包含紧凑快捷删除按钮");

  // CSS：无框项目分组 + 柔和 --hl-fill 选中态 + 4px 现代细滚动条无箭头。
  const lastBody = (selector) => {
    const matched = rules.filter(r => r.selector.split(",").map(s => s.trim()).includes(selector));
    return matched.length ? matched[matched.length - 1].body : "";
  };

  const groupBody = lastBody(".session-group");
  assert.match(groupBody, /border\s*:\s*0/, ".session-group 应为无框 Antigravity 风格");
  assert.match(groupBody, /background\s*:\s*transparent/, ".session-group 应去掉厚重卡片底色");

  const activeRowBody = lastBody(".session-row.is-active");
  assert.match(activeRowBody, /background\s*:\s*var\(--hl-fill\)/, ".session-row.is-active 必须使用统一的 --hl-fill 柔和选中态");
  assert.match(activeRowBody, /border-color\s*:\s*transparent/, ".session-row.is-active 不得使用硬边框");

  assert.ok(css.includes(".session-row-time"), "styles.css 必须定义 .session-row-time 样式");
  assert.ok(css.includes(".sessions-section .stack-list::-webkit-scrollbar"), "会话列表必须定义现代 4px 细滚动条");
  assert.ok(css.includes(".sessions-section .stack-list::-webkit-scrollbar-button"), "会话列表必须隐藏复古滚动条上下箭头");
  assert.ok(css.includes(".session-group-body::-webkit-scrollbar-button"), "项目分组体必须隐藏复古滚动条上下箭头");
});

test("输入框底部项目选择器：初始化前（空会话/草稿）与已有会话均可点击选择项目", async () => {
  const [html, app] = await Promise.all([read("index.html"), read("app.js")]);

  // DOM：#composer-project-chip 为可点击按钮并关联 #composer-project-popover。
  assert.ok(html.includes('id="composer-project-selector"'), "composer 按钮栏必须包含 #composer-project-selector 容器");
  const chipTag = html.match(/<button[^>]*id="composer-project-chip"[^>]*>/)?.[0] || "";
  assert.ok(chipTag.length > 0, "#composer-project-chip 必须是可点击的 <button>");
  assert.ok(chipTag.includes('aria-controls="composer-project-popover"'), "#composer-project-chip 必须关联 #composer-project-popover");
  assert.ok(html.includes('id="composer-project-popover"'), "必须提供项目选择弹层 #composer-project-popover");
  assert.ok(html.includes('id="composer-project-list"'), "项目选择弹层必须包含 #composer-project-list");
  assert.ok(html.includes('id="composer-project-add"'), "项目选择弹层必须提供添加本地项目入口 #composer-project-add");

  // 真实运行 selectComposerProject：验证初始化前（无 session.id）走 BeginNewSessionInWorkspace，
  // 已有草稿/会话（有 session.id）走 BindWorkspace，相同项目不重复发 RPC。
  const selectFn = app.match(/async function selectComposerProject\(workspaceID\) \{[\s\S]*?\n\}/)?.[0] || "";
  assert.ok(selectFn.length > 0, "app.js 必须定义 selectComposerProject(workspaceID)");

  const calls = [];
  let currentSnapshot = { session: { id: "", draft: true }, current_workspace: null };
  const selectComposerProject = new Function(
    "client",
    "closeComposerProjectPopover",
    "invoke",
    "refresh",
    "showToast",
    `${selectFn}\nreturn selectComposerProject;`
  )(
    { current: () => currentSnapshot },
    () => { calls.push(["close"]); },
    async (...args) => { calls.push(["invoke", ...args]); },
    async (opts) => { calls.push(["refresh", opts]); },
    (msg) => { calls.push(["toast", msg]); }
  );

  // 1) 初始化前（无 session.id）：走 BeginNewSessionInWorkspace 一步绑定。
  await selectComposerProject("ws-seelex");
  assert.deepEqual(calls, [
    ["close"],
    ["invoke", "BeginNewSessionInWorkspace", "ws-seelex"],
    ["refresh", { scroll: false }]
  ]);

  // 2) 已有草稿会话（有 session.id 且 draft=true）：走 BindWorkspace 原地绑定，不丢草稿。
  calls.length = 0;
  currentSnapshot = { session: { id: "s-draft-1", draft: true }, current_workspace: { id: "ws-seelex", name: "Seelex" } };
  await selectComposerProject("ws-seele");
  assert.deepEqual(calls, [
    ["close"],
    ["invoke", "BindWorkspace", "ws-seele"],
    ["refresh", { scroll: false }]
  ]);

  // 3) 点击已选中的同一项目：只关闭弹层，不发多余 RPC。
  calls.length = 0;
  await selectComposerProject("ws-seelex");
  assert.deepEqual(calls, [["close"]]);
});
