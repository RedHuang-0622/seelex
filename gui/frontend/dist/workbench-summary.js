import { escapeHtml, icon } from "./components.js";
import { renderAvatar } from "./identicon.js";
import { sessionDisplayTitle } from "./sidebar.js";
import { workItemStatusLabel, workItemStatusToken, workTableView, subagentAvatarSeed } from "./work-table.js";

const TODO_NEXT = { pending: "doing", doing: "done", done: "pending" };
const LIVE_ELAPSED_STATUSES = new Set(["doing", "running", "active", "retry", "queued", "pending", "working", "starting", "in_progress"]);

// formatLiveElapsed 把运行中后台任务的 started_at / created_at 格式化为实时耗时串。
export function formatLiveElapsed(startedAt, nowMs = Date.now()) {
  const startMs = typeof startedAt === "number" ? startedAt : Date.parse(String(startedAt || ""));
  if (!Number.isFinite(startMs) || startMs <= 0) return "";
  const elapsedMs = Math.max(0, nowMs - startMs);
  if (elapsedMs < 1000) return `${Math.round(elapsedMs)}ms`;
  const sec = elapsedMs / 1000;
  if (sec < 60) return `${sec.toFixed(1)}s`;
  const totalSec = Math.floor(sec);
  const mins = Math.floor(totalSec / 60);
  const remSec = totalSec % 60;
  if (mins < 60) return `${mins}m${String(remSec).padStart(2, "0")}s`;
  const hours = Math.floor(mins / 60);
  const remMin = mins % 60;
  return `${hours}h${String(remMin).padStart(2, "0")}m`;
}

function workbenchStatusIcon(status, size = 15) {
  switch (String(status || "").toLowerCase()) {
    case "done":
    case "completed":
    case "success":
      return icon("task-done", size);
    case "doing":
    case "running":
    case "active":
    case "retry":
      return icon("play-circle", size);
    case "failed":
    case "error":
    case "interrupted":
    case "panicked":
      return icon("error", size);
    case "queued":
      return icon("schedule", size);
    default:
      return icon("circle-outline", 15);
  }
}

function sectionIcon(kind) {
  if (kind === "todo") return icon("task-done", 14);
  if (kind === "task") return icon("terminal", 14);
  return icon("group", 14);
}

// scopedWorkRows 是右侧工作台各块共用的行投影：归一化（workTableView）→ 按行 id
// 去重 → 按视图会话收窄。摘要与「后台子代理」列表都从这里取行，不另造第二份过滤。
//
// 同一行 id 只画一次（2026-10-31，用户口径「红色方框里出现了重复组件，把下面那个多余的删了」）。
//
// 根因：工作台的行都是 **keyed 列表**——每一行在 DOM 上的身份就是
// `data-workbench-row="${row.id}"`。可身份只被用来打标记，没有任何去重：权威投影
// 一旦把同一个条目投影成两行（同一个 subagent 的「上一个状态」与「这一个状态」各成
// 一行，或 plan 节点与它自己的作业行同时到场），摘要就把同一张卡上下画两遍——那是
// **一个事实的两个快照**，不是两条。归一化点只有一个（`workTableView`），但去重放在
// 这里：`workTableView` 是表格/树两个渲染面共用的行投影，摘要与列表只对自己这一张
// 画布的重复负责，所以只在这一层收口。留第一条（投影顺序 = 权威顺序）。
function scopedWorkRows(items, options = {}) {
  const seen = new Set();
  const rows = workTableView(items).filter(row => {
    if (seen.has(row.id)) return false;
    seen.add(row.id);
    return true;
  });
  const viewSessionID = String(options.viewSessionID || "");
  if (!viewSessionID) return rows;
  return rows.filter(row => !row.session_id || row.session_id === viewSessionID);
}

// renderWorkbenchSummary 把工作表格投影压成右侧栏可读的两块：Todo 与 Task。
// 「后台子代理」已从本摘要移出，独立成 Subagent 拓扑之下的
// `#subagent-list-section`（见 renderSubagentList / createSubagentListView）：它是
// 同一份行的第二读法，不再挂在 Todo/Task 卡片流里。
export function renderWorkbenchSummary(items, options = {}) {
  const rows = scopedWorkRows(items, options);
  const todos = rows.filter(row => row.kind === "todo");
  const tasks = rows.filter(row => row.kind === "task");
  return `<div class="workbench-summary-board" data-workbench-summary>
    ${renderTodoSection(todos)}
    ${tasks.length ? renderLongRunSection("Task", "后台任务", tasks) : ""}
  </div>`;
}

// subagentRows 是「后台子代理」列表的唯一行选择：与摘要共用同一份投影 / 去重 /
// 会话收窄，只按 kind 取子代理。
export function subagentRows(items, options = {}) {
  return scopedWorkRows(items, options).filter(row => row.kind === "subagent");
}

// renderSubagentList 渲染「后台子代理」列表实体（独立 section 的内容区）。
// 区块标题与计数在 index.html 的 section 头上，这里只出行；行语言复用 Task 那套
// 「状态轨 + 目标 + 打点」，并为子代理补角色头像（seed 见 work-table.js 的
// subagentAvatarSeed，与拓扑图同键）。
export function renderSubagentList(items, options = {}) {
  const rows = subagentRows(items, options);
  const sessionTitle = typeof options.sessionTitle === "function" ? options.sessionTitle : null;
  return renderSubagentRowsHTML(rows, sessionTitle);
}

function renderSubagentRowsHTML(rows, sessionTitle) {
  return `<ol class="workbench-run-list workbench-subagent-list" aria-label="后台子代理">${rows.map(row => renderSubagentRow(row, sessionTitle)).join("")}</ol>`;
}

function renderTodoSection(rows) {
  const open = rows.filter(row => workItemStatusToken(row.status) !== "done").length;
  const body = rows.length
    ? `<ul class="workbench-todo-list" aria-label="Todo 待办清单">${rows.map(row => {
      const status = workItemStatusToken(row.status);
      const label = workItemStatusLabel(status);
      const traces = Array.isArray(row.trace) ? row.trace : [];
      return `<li class="workbench-todo-row is-${escapeHtml(status)}" data-workbench-row="${escapeHtml(row.id)}">
        <button type="button" class="workbench-todo-state is-${escapeHtml(status)}" data-workbench-status="${escapeHtml(row.id)}" data-status="${escapeHtml(TODO_NEXT[status] || "doing")}" title="状态：${escapeHtml(label)} · 点击切换">
          <span class="workbench-status-badge is-${escapeHtml(status)}" aria-label="${escapeHtml(label)}">${workbenchStatusIcon(status, 15)}</span>
        </button>
        <span class="workbench-todo-title" title="${escapeHtml(row.task)}">${escapeHtml(shorten(row.task, 140))}</span>
        ${traces.length > 1 ? `<span class="workbench-todo-traces">${renderTraceCount(traces)}</span>` : ""}
      </li>`;
    }).join("")}</ul>`
    : '<div class="workbench-todo-empty">暂时没有 todo 项</div>';
  return `<section class="workbench-block workbench-todo-block" data-workbench-section="todo">
    <header class="workbench-block-head"><div class="workbench-block-title"><span class="workbench-block-icon" aria-hidden="true">${sectionIcon("todo")}</span><h3>待办清单</h3></div><span class="workbench-block-count" title="${open}/${rows.length} 未完成">${open}/${rows.length}</span></header>
    ${body}
  </section>`;
}

function renderLongRunSection(kind, label, rows) {
  const key = kind.toLowerCase();
  return `<section class="workbench-block workbench-run-block" data-workbench-section="${key}">
    <header class="workbench-block-head"><div class="workbench-block-title"><span class="workbench-block-icon" aria-hidden="true">${sectionIcon(key)}</span><h3>${escapeHtml(label)}</h3></div><span class="workbench-block-count">${rows.length}</span></header>
    <ol class="workbench-run-list">${rows.map(row => renderLongRunRow(row)).join("")}</ol>
  </section>`;
}

// assigneeDisplay 把台账认领人写成展示文案（QA 2026-11-13 M3）：main:/subagent:
// 是台账身份前缀，后面跟的是会话身份 id——展示面换成标题记忆里的人话标题；
// 认领人自己的标题解析不出时退归属会话标题（row.session_id，同一判据），都
// 没有回"未命名会话"。**底层数据键保持 id 不变**（row.assignee / row.session_id
// 原样），只改展示文案；非 id 形态的认领人（人名）原样展示。
function assigneeDisplay(row, sessionTitle) {
  const assignee = String(row?.assignee || "").trim();
  if (!assignee) return "";
  const match = assignee.match(/^(?:main|subagent):(.+)$/);
  if (!match) return assignee;
  const resolve = typeof sessionTitle === "function" ? sessionTitle : () => "";
  return sessionDisplayTitle({}, resolve(match[1]) || resolve(row?.session_id));
}

function subagentIdentity(row, sessionTitle) {
  const assigneeText = assigneeDisplay(row, sessionTitle);
  const rawAssignee = String(row?.assignee || "").replace(/^(?:main|subagent):/, "").trim();
  const displayName = assigneeText || rawAssignee || String(row?.source_id || "").trim() || String(row?.id || "").trim() || "Subagent";
  // 头像 seed 的唯一判据在 work-table.js：role 优先，缺 role 退稳定 id。
  // 展示名（会话标题）只用于文字，不许进入 seed——否则换标题就换脸。
  const avatarKey = subagentAvatarSeed(row) || displayName;
  return { displayName, avatarKey };
}

function safeAgentAvatar(rawKey, size = 20) {
  const cleaned = String(rawKey || "")
    .replace(/[\u0000-\u001f\u007f]/g, "")
    .trim()
    .slice(0, 120);
  return renderAvatar("agent", cleaned || "subagent", size, { decorative: true });
}

// runRowChrome 汇总 Task 与 Subagent 两种长任务行共用的读数（状态 / 标题 / 悬停
// 摘要 / 耗时 chip）：两种行只差"有没有角色头像与认领人"，语言必须是同一套。
function runRowChrome(row, nowMs = Date.now()) {
  const status = workItemStatusToken(row.status);
  const label = workItemStatusLabel(status);
  const traces = Array.isArray(row.trace) ? row.trace : [];
  const taskTitle = shorten(row.task || row.description || row.id, 140);
  const isLive = LIVE_ELAPSED_STATUSES.has(status);
  const startedAtRaw = isLive ? String(row.started_at || row.created_at || "").trim() : "";
  const liveElapsed = startedAtRaw ? formatLiveElapsed(startedAtRaw, nowMs) : "";
  const displayElapsed = liveElapsed || row.elapsed || "";
  const tipParts = [
    taskTitle,
    `状态：${label}`,
    displayElapsed ? `耗时 ${displayElapsed}` : "",
    traces.length ? `${traces.length} 打点` : "",
    row.description && row.description !== row.task ? row.description : "",
  ].filter(Boolean);
  const liveAttr = liveElapsed ? ` data-workbench-elapsed-live="${escapeHtml(startedAtRaw)}"` : "";
  const elapsedChip = displayElapsed
    ? `<span class="workbench-run-elapsed"${liveAttr} title="耗时 ${escapeHtml(displayElapsed)}">${icon("schedule", 12)}<span>${escapeHtml(displayElapsed)}</span></span>`
    : "";
  return { status, label, taskTitle, fullTip: tipParts.join(" · "), elapsedChip };
}

// renderLongRunRow 渲染后台任务行（Task 语气：状态徽标 + 标题 + 耗时）。
function renderLongRunRow(row) {
  const { status, label, taskTitle, fullTip, elapsedChip } = runRowChrome(row);
  return `<li class="workbench-run-row is-${escapeHtml(status)}" data-workbench-row="${escapeHtml(row.id)}">
    <button type="button" class="workbench-run-main" data-workbench-detail="${escapeHtml(row.source_id || row.id)}" title="${escapeHtml(fullTip)}">
      <span class="workbench-run-head">
        <em class="workbench-status-badge is-${escapeHtml(status)}" title="${escapeHtml(label)}" aria-label="${escapeHtml(label)}">${workbenchStatusIcon(status, 15)}</em>
        <strong class="wb-marquee" data-wb-marquee><span class="wb-marquee-text" data-wb-marquee-text>${escapeHtml(taskTitle)}</span></strong>
        ${elapsedChip}
      </span>
    </button>
  </li>`;
}

// renderSubagentRow 渲染后台子代理行（Subagent 语气：角色头像 + 展示名 + 状态 + 目标）。
// 它被「后台子代理」独立 section 复用，行外观与搬位置前的摘要行逐字一致。
function renderSubagentRow(row, sessionTitle) {
  const { status, label, taskTitle, fullTip, elapsedChip } = runRowChrome(row);
  const { displayName, avatarKey } = subagentIdentity(row, sessionTitle);
  const avatar = safeAgentAvatar(avatarKey, 18);
  return `<li class="workbench-run-row is-subagent is-${escapeHtml(status)}" data-workbench-row="${escapeHtml(row.id)}">
    <button type="button" class="workbench-run-main" data-workbench-detail="${escapeHtml(row.source_id || row.id)}" title="${escapeHtml(fullTip)}">
      <span class="workbench-run-who">
        <span class="workbench-agent-avatar" aria-hidden="true">${avatar}</span>
        <span class="workbench-agent-name">${escapeHtml(displayName)}</span>
        ${elapsedChip}
        <em class="workbench-status-badge is-${escapeHtml(status)}" title="${escapeHtml(label)}" aria-label="${escapeHtml(label)}">${workbenchStatusIcon(status, 15)}</em>
      </span>
      <span class="workbench-run-task"><strong>${escapeHtml(taskTitle)}</strong></span>
    </button>
  </li>`;
}

// renderTraceCount 把打点写成**条数文字**（不再画一排状态圆点）。
//
// 为什么删掉那排圆点（2026-10-31，用户口径「子代理会话子页的圆圈部分删掉」）：
// 它是一行纯装饰——颜色重复的是同一行已经写着的状态词与「N 打点」，形状不承载任何
// 点击、读数或无障碍语义（aria-label 与状态文字重复），却把窄栏里的视觉重量压在了
// 一处没有信息的位置。条数是这个格子真正的读数，所以要留的是数字，不是圆。
function renderTraceCount(traces) {
  const points = Array.isArray(traces) ? traces : [];
  if (!points.length) return '<span class="workbench-no-traces">—</span>';
  const tip = points.map(point => `${point.operation || point.status || "打点"}${point.at ? ` · ${point.at}` : ""}`).join("\n");
  return `<span class="workbench-trace-count" title="${escapeHtml(tip)}">${points.length}</span>`;
}

export function createWorkbenchSummaryView(container, options = {}) {
  let items = [];

  function render(nextItems = items) {
    items = workTableView(nextItems);
    const sessionID = typeof options.viewSessionID === "function" ? options.viewSessionID() : "";
    container.classList.remove("muted");
    container.innerHTML = renderWorkbenchSummary(items, {
      viewSessionID: sessionID,
      sessionTitle: typeof options.sessionTitle === "function" ? options.sessionTitle : null
    });
    hydrateTraceNumbers(container);
  }

  container.addEventListener("click", event => {
    const status = event.target.closest?.("[data-workbench-status]");
    if (status?.dataset.workbenchStatus) {
      options.onStatus?.(status.dataset.workbenchStatus, status.dataset.status || "doing");
      return;
    }
    const detail = event.target.closest?.("[data-workbench-detail]");
    if (detail?.dataset.workbenchDetail) options.onDetail?.(detail.dataset.workbenchDetail);
  });

  return { render, current: () => items };
}

// createSubagentListView 持有「后台子代理」独立 section 的行缓存与事件委托。
// 数据与 createWorkbenchSummaryView 同源同帧：app.js 的 renderWorkTable 在**同一次**
// task.changed 里同时喂两个视图，所以拓扑、列表、摘要不会各停在旧帧上。
// 刻意不放进 renderSubagentGraph：Canvas 拓扑只在快照键变化时重绘，行级 task.changed
// 走的是工作表格投影那条路（见 app.js 的 renderWorkTable 调用点）。
export function createSubagentListView(container, options = {}) {
  let rows = [];

  function render(nextItems = []) {
    const sessionID = typeof options.viewSessionID === "function" ? options.viewSessionID() : "";
    const sessionTitle = typeof options.sessionTitle === "function" ? options.sessionTitle : null;
    rows = subagentRows(nextItems, { viewSessionID: sessionID });
    container.classList.remove("muted");
    container.innerHTML = renderSubagentRowsHTML(rows, sessionTitle);
  }

  container.addEventListener("click", event => {
    const detail = event.target.closest?.("[data-workbench-detail]");
    if (detail?.dataset.workbenchDetail) options.onDetail?.(detail.dataset.workbenchDetail);
  });

  return { render, current: () => rows };
}

function hydrateTraceNumbers() {
  // 打点数量是静态文本；保留钩子便于以后接入与工作表相同的数字滚动而不改 API。
}

function shorten(value, limit) {
  const text = String(value || "").replace(/\s+/g, " ").trim();
  if (text.length <= limit) return text;
  return `${text.slice(0, Math.max(limit - 1, 0))}…`;
}
