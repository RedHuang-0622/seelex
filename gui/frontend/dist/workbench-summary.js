import { escapeHtml, icon, materialIcon } from "./components.js";
import { renderAvatar } from "./identicon.js";
import { sessionDisplayTitle } from "./sidebar.js";
import { workItemStatusLabel, workItemStatusToken, workTableView } from "./work-table.js";

const TODO_NEXT = { pending: "doing", doing: "done", done: "pending" };

// 扁平线框圆 SVG（pending 待办图标，与 components.js 的 stroke 图标同口径）
const CIRCLE_OUTLINE_ICON = '<svg class="icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="12" cy="12" r="8.5"/></svg>';

function workbenchStatusIcon(status, size = 15) {
  switch (String(status || "").toLowerCase()) {
    case "done":
    case "completed":
    case "success":
      return materialIcon("task_alt", size);
    case "doing":
    case "running":
    case "active":
    case "retry":
      return materialIcon("play_circle", size);
    case "failed":
    case "error":
    case "interrupted":
    case "panicked":
      return icon("error", size);
    case "queued":
      return materialIcon("schedule", size);
    default:
      return CIRCLE_OUTLINE_ICON;
  }
}

function sectionIcon(kind) {
  if (kind === "todo") return materialIcon("task_alt", 14);
  if (kind === "task") return icon("terminal", 14);
  return materialIcon("group", 14);
}

// renderWorkbenchSummary 把工作表格投影压成右侧栏可读的三块：
// Todo 是纯打点表；Task 与 Subagent 是后台长任务，共用一套“状态轨 + 目标 + 打点”语言。
// 三块的数据都来自 workTableView，不另造归一化或状态词表。
export function renderWorkbenchSummary(items, options = {}) {
  // 同一行 id 只画一次（2026-10-31，用户口径「红色方框里出现了重复组件，把下面那个多余的删了」）。
  //
  // 根因：工作台的三块都是 **keyed 列表**——每一行在 DOM 上的身份就是
  // `data-workbench-row="${row.id}"`（Todo 表 / 长任务卡 / 详情解析
  // `workbenchSummaryView.current()` 三处共用这一列）。可身份只被用来打标记，
  // 没有任何去重：权威投影一旦把同一个条目投影成两行（同一个 subagent 的
  // 「上一个状态」与「这一个状态」各成一行，或 plan 节点与它自己的作业行同时到场），
  // 摘要就把同一张卡上下画两遍——那是**一个事实的两个快照**，不是两条。
  // 归一化点只有一个（`workTableView`），但去重放在这里：`workTableView` 是
  // 表格/树两个渲染面共用的行投影（另有 agent 在改那几处 id 归并），摘要只对
  // 自己这一张画布的重复负责，所以只在这一层收口。留第一条（投影顺序 = 权威顺序）。
  const seen = new Set();
  const rows = workTableView(items).filter(row => {
    if (seen.has(row.id)) return false;
    seen.add(row.id);
    return true;
  });
  const viewSessionID = String(options.viewSessionID || "");
  const sessionTitle = typeof options.sessionTitle === "function" ? options.sessionTitle : null;
  const scoped = viewSessionID
    ? rows.filter(row => !row.session_id || row.session_id === viewSessionID)
    : rows;
  const todos = scoped.filter(row => row.kind === "todo");
  const tasks = scoped.filter(row => row.kind === "task");
  const subagents = scoped.filter(row => row.kind === "subagent");
  return `<div class="workbench-summary-board" data-workbench-summary>
    ${renderTodoSection(todos)}
    ${tasks.length ? renderLongRunSection("Task", "后台任务", tasks, sessionTitle) : ""}
    ${subagents.length ? renderLongRunSection("Subagent", "后台子代理", subagents, sessionTitle) : ""}
  </div>`;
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

function renderLongRunSection(kind, label, rows, sessionTitle) {
  const key = kind.toLowerCase();
  return `<section class="workbench-block workbench-run-block" data-workbench-section="${key}">
    <header class="workbench-block-head"><div class="workbench-block-title"><span class="workbench-block-icon" aria-hidden="true">${sectionIcon(key)}</span><h3>${escapeHtml(label)}</h3></div><span class="workbench-block-count">${rows.length}</span></header>
    <ol class="workbench-run-list">${rows.map(row => renderLongRunRow(row, sessionTitle)).join("")}</ol>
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
  const avatarKey = displayName;
  return { displayName, avatarKey };
}

function safeAgentAvatar(rawKey, size = 20) {
  const cleaned = String(rawKey || "")
    .replace(/[\u0000-\u001f\u007f]/g, "")
    .trim()
    .slice(0, 120);
  return renderAvatar("agent", cleaned || "subagent", size, { decorative: true });
}

function renderLongRunRow(row, sessionTitle) {
  const status = workItemStatusToken(row.status);
  const label = workItemStatusLabel(status);
  const traces = Array.isArray(row.trace) ? row.trace : [];
  const taskTitle = shorten(row.task || row.description || row.id, 140);
  const tipParts = [
    taskTitle,
    `状态：${label}`,
    row.elapsed ? `耗时 ${row.elapsed}` : "",
    traces.length ? `${traces.length} 打点` : "",
    row.description && row.description !== row.task ? row.description : "",
  ].filter(Boolean);
  const fullTip = tipParts.join(" · ");
  const elapsedChip = row.elapsed
    ? `<span class="workbench-run-elapsed" title="耗时 ${escapeHtml(row.elapsed)}">${materialIcon("schedule", 12)}<span>${escapeHtml(row.elapsed)}</span></span>`
    : "";

  if (row.kind === "subagent") {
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

  return `<li class="workbench-run-row is-${escapeHtml(status)}" data-workbench-row="${escapeHtml(row.id)}">
    <button type="button" class="workbench-run-main" data-workbench-detail="${escapeHtml(row.source_id || row.id)}" title="${escapeHtml(fullTip)}">
      <span class="workbench-run-head">
        <em class="workbench-status-badge is-${escapeHtml(status)}" title="${escapeHtml(label)}" aria-label="${escapeHtml(label)}">${workbenchStatusIcon(status, 15)}</em>
        <strong>${escapeHtml(taskTitle)}</strong>
        ${elapsedChip}
      </span>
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

function hydrateTraceNumbers() {
  // 打点数量是静态文本；保留钩子便于以后接入与工作表相同的数字滚动而不改 API。
}

function shorten(value, limit) {
  const text = String(value || "").replace(/\s+/g, " ").trim();
  if (text.length <= limit) return text;
  return `${text.slice(0, Math.max(limit - 1, 0))}…`;
}
