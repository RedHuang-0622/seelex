import { escapeHtml } from "./components.js";
import { agentTreeSourceOf } from "./agent-tree-source.js";
import { computeContextUsageMetrics } from "./context-usage-bar.js";
import { renderAvatar } from "./identicon.js";
import { subagentAvatarSeed, workItemStatusToken, workTableView } from "./work-table.js";
import { workspaceChangesView } from "./workspace-changes.js";

// right-overview.js — 右栏胶囊（#right-overview-capsule）与浮岛（#right-overview-popover）
// 缩略摘要的纯渲染件与样式源。
//
// 生态位：纯函数、零 DOM，可直接在 node:test 单测；app.js 负责注入 RIGHT_OVERVIEW_CSS
// 并把快照 / 工作区变更 / 工作台投影传入 renderRightCapsuleSummary 与 renderRightIslandSummary。

const ACTIVE_STATUSES = new Set([
  "running", "queued", "pending", "doing", "active",
  "starting", "worktree_creating", "rebasing", "merging", "retry"
]);

const ZONE_COLORS = {
  system: "var(--text-mid)",
  compacted: "var(--muted)",
  tool_schema: "var(--status-running)",
  history: "var(--status-info)",
  current_input: "var(--status-done)",
  board: "var(--faint)"
};

export const RIGHT_OVERVIEW_CSS = `
.right-capsule-summary { display: inline-flex; align-items: center; gap: 5px; font-size: 12px; font-variant-numeric: tabular-nums; white-space: nowrap; }
.right-capsule-empty { color: var(--muted); }
.right-capsule-count { color: var(--text); font-weight: 500; }
.right-capsule-diff { display: inline-flex; align-items: center; gap: 4px; }
.right-capsule-plus, .right-ov-plus { color: var(--status-done, #2ea043); font-weight: 500; }
.right-capsule-minus, .right-ov-minus { color: var(--status-failed, #cf222e); font-weight: 500; }

.right-overview-summary { display: flex; flex-direction: column; gap: 6px; padding: 4px 6px 6px; font-size: 12px; font-variant-numeric: tabular-nums; }
.right-ov-card { display: flex; flex-direction: column; gap: 3px; padding: 5px 7px; border-radius: var(--r-md); background: var(--surface-2); border: 1px solid var(--border); min-width: 0; }
.right-ov-card[data-right-jump] { cursor: pointer; text-align: left; width: 100%; font: inherit; color: inherit; }
.right-ov-card[data-right-jump]:hover { border-color: var(--text-mid, var(--muted)); }
.right-ov-head { display: flex; align-items: center; justify-content: space-between; gap: 6px; min-width: 0; }
.right-ov-kicker { font-size: 11px; font-weight: 600; color: var(--faint); letter-spacing: .02em; flex: none; }
.right-ov-meta { font-size: 11px; color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.right-ov-line { font-size: 12px; color: var(--text); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.right-ov-muted { font-size: 12px; color: var(--faint); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.right-ov-split { display: grid; grid-template-columns: 1fr 1fr; gap: 6px; }

.right-ov-avatars { display: inline-flex; align-items: center; gap: 3px; flex: none; }
.right-ov-avatars svg.identicon { border-radius: 4px; flex: none; }
.right-ov-subagent-meta { display: inline-flex; align-items: center; gap: 6px; min-width: 0; }
.right-ov-avatars-strip { display: inline-flex; align-items: center; gap: 3px; max-width: 92px; overflow: hidden; flex: none; -webkit-mask-image: linear-gradient(90deg, #000 74%, transparent 100%); mask-image: linear-gradient(90deg, #000 74%, transparent 100%); }
.right-ov-avatars-strip svg.identicon { border-radius: 4px; flex: none; }
.right-ov-subagent-row { display: flex; align-items: center; gap: 6px; min-width: 0; }

.right-overview-usage-bar { position: relative; height: 8px; border-radius: var(--r-sm); overflow: hidden; background: var(--surface); display: flex; border: 1px solid var(--border); }
.right-overview-usage-seg { min-width: 1px; height: 100%; }
.right-overview-usage-seg.is-hatched { background-image: repeating-linear-gradient(45deg, transparent 0 3px, rgba(128,128,128,.28) 3px 5px); }
.right-overview-usage-hard { position: absolute; top: 0; bottom: 0; width: 2px; background: var(--status-failed); }

.right-ov-link { background: transparent; border: 0; padding: 0; font: inherit; font-size: 11px; color: var(--status-info, var(--accent)); cursor: pointer; flex: none; }
.right-ov-link:hover { text-decoration: underline; }
.right-ov-todo-list { display: flex; flex-direction: column; gap: 3px; margin: 0; padding: 0; list-style: none; }
.right-ov-todo-item { display: flex; align-items: center; gap: 6px; min-width: 0; font-size: 12px; color: var(--text); }
.right-ov-todo-item.is-done { color: var(--muted); text-decoration: line-through; }
.right-ov-todo-dot { width: 6px; height: 6px; border-radius: 50%; flex: none; background: var(--faint); }
.right-ov-todo-item.is-doing .right-ov-todo-dot { background: var(--status-running); }
.right-ov-todo-item.is-done .right-ov-todo-dot { background: var(--status-done); }
.right-ov-todo-text { flex: 1 1 auto; min-width: 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
`;

function nonNegInt(value) {
  const n = Number(value);
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
}

function firstLine(text, limit = 56) {
  const line = String(text ?? "").split(/\r?\n/)[0].trim();
  if (!line) return "";
  if (line.length <= limit) return line;
  return `${line.slice(0, Math.max(1, limit - 1))}…`;
}

function normalizeChangesSummary(changes) {
  if (!changes || typeof changes !== "object") {
    return { total: 0, totalAdded: 0, totalDeleted: 0 };
  }
  if (Array.isArray(changes.entries) && typeof changes.totalAdded === "number" && typeof changes.totalDeleted === "number") {
    return {
      total: nonNegInt(changes.total || changes.entries.length),
      totalAdded: nonNegInt(changes.totalAdded),
      totalDeleted: nonNegInt(changes.totalDeleted)
    };
  }
  const view = workspaceChangesView(changes);
  return {
    total: nonNegInt(view.total || changes.total),
    totalAdded: nonNegInt(view.totalAdded || changes.totalAdded || changes.added),
    totalDeleted: nonNegInt(view.totalDeleted || changes.totalDeleted || changes.deleted)
  };
}

// renderRightCapsuleSummary 渲染胶囊的极简实时读数：变更文件数与 +N -M 行数，
// 无变更时显示「无变更」。
export function renderRightCapsuleSummary(data = {}) {
  const { total, totalAdded, totalDeleted } = normalizeChangesSummary(data?.changes);
  if (total === 0 && totalAdded === 0 && totalDeleted === 0) {
    return '<span class="right-capsule-summary"><span class="right-capsule-empty">无变更</span></span>';
  }
  const diff = (totalAdded > 0 || totalDeleted > 0)
    ? `<span class="right-capsule-diff"><span aria-hidden="true">·</span><span class="right-capsule-plus">+${totalAdded}</span><span class="right-capsule-minus">-${totalDeleted}</span></span>`
    : "";
  return `<span class="right-capsule-summary"><span class="right-capsule-count">变更 ${total}</span>${diff}</span>`;
}

function activeGoalTitle(snapshot) {
  const gov = snapshot?.runtime?.goal_governance;
  if (!gov || !gov.active) return "";
  const stack = Array.isArray(gov.stack) ? gov.stack : [];
  let frame = null;
  for (let i = stack.length - 1; i >= 0; i -= 1) {
    if (stack[i] && typeof stack[i] === "object" && stack[i].active) {
      frame = stack[i];
      break;
    }
  }
  if (!frame && stack.length > 0 && typeof stack[stack.length - 1] === "object") {
    frame = stack[stack.length - 1];
  }
  const raw = frame?.title || frame?.goal || frame?.task || frame?.prompt || "";
  return firstLine(raw, 56);
}

function collectSubagents(snapshot, workRows) {
  const tree = agentTreeSourceOf(snapshot);
  const byId = new Map();
  const walk = items => {
    for (const item of items || []) {
      if (!item || typeof item !== "object") continue;
      if (item.kind !== "session") continue;
      const id = String(item.sessionID || item.id || "").trim();
      if (id && !byId.has(id)) {
        const status = workItemStatusToken(item.status || "unknown");
        byId.set(id, {
          id,
          name: String(item.label || id).trim(),
          // 头像 seed 与工作台列表 / 拓扑同源：缺 role 退稳定 id。
          avatarKey: subagentAvatarSeed({ role: item.role, source_id: item.sessionID, id }),
          goal: firstLine(item.label || "", 44),
          status,
          active: ACTIVE_STATUSES.has(status)
        });
      }
      if (Array.isArray(item.children)) walk(item.children);
    }
  };
  walk(Array.isArray(tree.children) ? tree.children : []);

  for (const row of workRows) {
    if (row.kind !== "subagent") continue;
    const id = String(row.source_id || row.id || "").trim();
    if (!id || byId.has(id)) continue;
    const status = workItemStatusToken(row.status);
    byId.set(id, {
      id,
      name: String(row.role || row.assignee || id).trim(),
      avatarKey: subagentAvatarSeed(row),
      goal: firstLine(row.task || row.description || "", 44),
      status,
      active: ACTIVE_STATUSES.has(status)
    });
  }

  const list = Array.from(byId.values());
  list.sort((a, b) => Number(b.active) - Number(a.active));
  const activeCount = list.filter(item => item.active).length;
  return { list, activeCount, totalCount: list.length };
}

function collectBackgroundJobs(snapshot, workRows) {
  const boardJobs = Array.isArray(snapshot?.runtime?.teamwork_board?.jobs)
    ? snapshot.runtime.teamwork_board.jobs
    : [];
  const seen = new Set();
  let active = 0;
  let total = 0;
  for (const job of boardJobs) {
    if (!job || typeof job !== "object") continue;
    const key = String(job.handle || job.node || total);
    if (seen.has(key)) continue;
    seen.add(key);
    total += 1;
    if (ACTIVE_STATUSES.has(String(job.state || "").toLowerCase())) active += 1;
  }
  for (const row of workRows) {
    if (row.kind !== "task") continue;
    const key = String(row.source_id || row.id || total);
    if (seen.has(key)) continue;
    seen.add(key);
    total += 1;
    if (ACTIVE_STATUSES.has(workItemStatusToken(row.status))) active += 1;
  }
  return { active, total };
}

// selectRelevantTodos 从序列中挑出最多 3 条最相关的 todo（前驱 / 当前进行中 / 已完成）。
export function selectRelevantTodos(todos) {
  const list = Array.isArray(todos) ? todos : [];
  if (list.length <= 3) return list;
  const activeIdx = list.findIndex(item => {
    const token = workItemStatusToken(item.status);
    return token === "doing" || token === "running";
  });
  if (activeIdx >= 0) {
    const start = Math.max(0, Math.min(activeIdx - 1, list.length - 3));
    return list.slice(start, start + 3);
  }
  const pendingIdx = list.findIndex(item => workItemStatusToken(item.status) !== "done" && workItemStatusToken(item.status) !== "completed");
  if (pendingIdx >= 0) {
    const start = Math.max(0, Math.min(pendingIdx - 1, list.length - 3));
    return list.slice(start, start + 3);
  }
  return list.slice(-3);
}

function renderGoalSection(snapshot) {
  const title = activeGoalTitle(snapshot);
  if (!title) return "";
  return `<button type="button" class="right-ov-card" data-right-jump="workbench">
    <div class="right-ov-head"><span class="right-ov-kicker">GOAL</span><span class="right-ov-meta">进行中</span></div>
    <div class="right-ov-line" title="${escapeHtml(title)}">${escapeHtml(title)}</div>
  </button>`;
}

function renderSubagentSection(snapshot, workRows) {
  const { list, activeCount, totalCount } = collectSubagents(snapshot, workRows);
  const avatars = list.slice(0, 3)
    .map(item => renderAvatar("agent", item.avatarKey || item.id, 18, { decorative: true }))
    .join("");
  const top = list[0];
  let summary = "暂无子代理";
  if (top) {
    summary = top.goal
      ? `${top.name}: ${top.goal}`
      : (activeCount > 0 ? `${activeCount} 个子代理执行中` : `${totalCount} 个子代理已完成`);
  }
  return `<button type="button" class="right-ov-card" data-right-jump="subagent">
    <div class="right-ov-head"><span class="right-ov-kicker">SUBAGENT</span><span class="right-ov-meta">${activeCount}/${totalCount} 活跃</span></div>
    <div class="right-ov-subagent-row">
      ${avatars ? `<span class="right-ov-avatars">${avatars}</span>` : ""}
      <span class="${top ? "right-ov-line" : "right-ov-muted"}" title="${escapeHtml(summary)}">${escapeHtml(summary)}</span>
    </div>
  </button>`;
}

function renderChangesAndJobsRow(changes, snapshot, workRows) {
  const { total, totalAdded, totalDeleted } = normalizeChangesSummary(changes);
  const jobs = collectBackgroundJobs(snapshot, workRows);
  const diffHtml = total === 0 && totalAdded === 0 && totalDeleted === 0
    ? '<span class="right-ov-muted">无变更</span>'
    : `<span class="right-ov-line">${total} 文件 <span class="right-ov-plus">+${totalAdded}</span> <span class="right-ov-minus">-${totalDeleted}</span></span>`;
  return `<div class="right-ov-split">
    <button type="button" class="right-ov-card" data-right-jump="git">
      <div class="right-ov-head"><span class="right-ov-kicker">CHANGES</span></div>
      ${diffHtml}
    </button>
    <button type="button" class="right-ov-card" data-right-jump="workbench">
      <div class="right-ov-head"><span class="right-ov-kicker">JOBS</span></div>
      <div class="${jobs.total ? "right-ov-line" : "right-ov-muted"}">${jobs.active}/${jobs.total} 运行中</div>
    </button>
  </div>`;
}

function renderCompactContextBar(snapshot) {
  const metrics = computeContextUsageMetrics(snapshot?.runtime?.context_usage);
  if (!metrics) {
    return `<button type="button" class="right-ov-card" data-right-jump="status">
      <div class="right-ov-head"><span class="right-ov-kicker">CONTEXT</span><span class="right-ov-meta">—</span></div>
      <div class="right-ov-muted">上下文用量暂不可用</div>
    </button>`;
  }
  const pct = ((metrics.used / metrics.window) * 100).toFixed(1);
  const usedK = metrics.used >= 1000 ? `${(metrics.used / 1000).toFixed(1)}k` : String(metrics.used);
  const winK = metrics.window >= 1000 ? `${(metrics.window / 1000).toFixed(0)}k` : String(metrics.window);
  const segs = metrics.zones.map(zone => {
    const tokens = Math.max(0, Number(zone?.tokens || 0) || 0);
    if (tokens <= 0) return "";
    const widthPct = Math.max(0.5, (tokens / metrics.window) * 100).toFixed(2);
    const color = ZONE_COLORS[zone.kind] || "var(--muted)";
    const hatched = zone.injected === false ? " is-hatched" : "";
    return `<span class="right-overview-usage-seg${hatched}" style="width:${widthPct}%;background:${color}"></span>`;
  }).join("");
  const hardMark = metrics.hardLine > 0 && metrics.hardLine < metrics.window
    ? `<span class="right-overview-usage-hard" style="left:${((metrics.hardLine / metrics.window) * 100).toFixed(2)}%"></span>`
    : "";
  return `<button type="button" class="right-ov-card" data-right-jump="status">
    <div class="right-ov-head"><span class="right-ov-kicker">CONTEXT</span><span class="right-ov-meta">${escapeHtml(usedK)} / ${escapeHtml(winK)} (${escapeHtml(pct)}%)</span></div>
    <div class="right-overview-usage-bar" role="progressbar" aria-valuenow="${escapeHtml(pct)}" aria-valuemin="0" aria-valuemax="100">${segs}${hardMark}</div>
  </button>`;
}

function renderTodoSection(workRows) {
  const todos = workRows.filter(row => row.kind === "todo");
  const picked = selectRelevantTodos(todos);
  const open = todos.filter(row => {
    const token = workItemStatusToken(row.status);
    return token !== "done" && token !== "completed";
  }).length;
  const listHtml = picked.length
    ? `<ul class="right-ov-todo-list">${picked.map(row => {
      const token = workItemStatusToken(row.status);
      const cls = token === "done" || token === "completed"
        ? "is-done"
        : (token === "doing" || token === "running" ? "is-doing" : "is-pending");
      const text = firstLine(row.task || row.description || row.id, 48);
      return `<li class="right-ov-todo-item ${cls}"><span class="right-ov-todo-dot" aria-hidden="true"></span><span class="right-ov-todo-text" title="${escapeHtml(row.task || "")}">${escapeHtml(text)}</span></li>`;
    }).join("")}</ul>`
    : '<div class="right-ov-muted">暂无待办</div>';
  return `<div class="right-ov-card">
    <div class="right-ov-head">
      <span class="right-ov-kicker">TODO · ${open}/${todos.length}</span>
      <button type="button" class="right-ov-link" data-right-jump="workbench">查看全部</button>
    </div>
    ${listHtml}
  </div>`;
}

function collectDeduplicatedWorkRows(data, snapshot) {
  const rawWorkTable = data?.workItems ?? snapshot?.runtime?.work_table;
  const seen = new Set();
  return workTableView(rawWorkTable).filter(row => {
    if (!row.id || seen.has(row.id)) return false;
    seen.add(row.id);
    return true;
  });
}

// computeRightOverviewMeta 计算浮岛内联导航行的右侧摘要读数：
//   - 变更：+n -n
//   - 文件：x 个文件
//   - Todo：n
//   - 子代理：m + 头像横排（超出淡出省略）
//   - 后台任务：l
export function computeRightOverviewMeta(data = {}) {
  const snapshot = data?.snapshot || {};
  const workRows = collectDeduplicatedWorkRows(data, snapshot);
  const { total, totalAdded, totalDeleted } = normalizeChangesSummary(data?.changes);
  const todos = workRows.filter(row => row.kind === "todo");
  const subagents = collectSubagents(snapshot, workRows);
  const jobs = collectBackgroundJobs(snapshot, workRows);

  const changesMetaHtml = (totalAdded > 0 || totalDeleted > 0)
    ? `<span class="right-ov-plus">+${totalAdded}</span> <span class="right-ov-minus">-${totalDeleted}</span>`
    : "";
  const filesMetaHtml = total > 0 ? `${total} 个文件` : "";
  const todoMetaHtml = String(todos.length);

  const avatars = subagents.list.slice(0, 6)
    .map(item => renderAvatar("agent", item.avatarKey || item.id, 16, { decorative: true }))
    .join("");
  const subagentMetaHtml = `<span class="right-ov-count">${subagents.totalCount}</span>${avatars ? `<span class="right-ov-avatars-strip" aria-hidden="true">${avatars}</span>` : ""}`;
  const jobsMetaHtml = String(jobs.total);

  return { changesMetaHtml, filesMetaHtml, todoMetaHtml, subagentMetaHtml, jobsMetaHtml };
}

// renderRightIslandSummary 渲染浮岛顶部摘要：仅展示活跃 Goal（没有就不显示）与紧凑上下文占比条；
// 变更/文件/Todo/子代理/后台任务统一收口在下方导航行，消除重复。
export function renderRightIslandSummary(data = {}) {
  const snapshot = data?.snapshot || {};
  const goalHtml = renderGoalSection(snapshot);
  const contextHtml = renderCompactContextBar(snapshot);
  const blocks = [goalHtml, contextHtml].filter(Boolean);
  if (!blocks.length) return "";
  return `<div class="right-overview-summary">${blocks.join("")}</div>`;
}
