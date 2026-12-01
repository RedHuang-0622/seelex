// dot-view.js —— Dot 管理面板的纯渲染件（v29）。
//
// 与 scheduled-tasks-view.js 同一取向：本文件只做"数据 → HTML"与"表单 → 入参"，
// 不持状态、不调 Bridge（接线在 app.js）。图标全部复用 components.js 的单色 SVG icon，
// 不使用 emoji。

import { icon } from "./components.js";
import { renderAvatar } from "./identicon.js";

const DOT_STATUS_LABELS = {
  bound: "已绑定",
  unbound: "未绑定"
};

// DOT_STATE_LABELS：master 会话状态机六态（contract/hub.SessionStates 词表）的
// 展示名（词表搬运，不新增判据）。
const DOT_STATE_LABELS = {
  active: "运行中",
  idle: "空闲",
  dormant: "未驻留",
  starting: "启动中",
  crashed: "崩溃",
  stopping: "收尾中"
};

const DOT_BUSY_LABELS = {
  turn_active: "回合进行中",
  background_jobs: "有后台作业",
  awaiting_approval: "等审批",
  subsession_alive: "worker 在跑",
  user_pinned: "已钉住"
};

export function dotMasterStateView(dot) {
  if (!dot || !dot.master_state) return null;
  if (dot.master_state.missing) return "会话缺失";
  return DOT_STATE_LABELS[dot.master_state.state] || dot.master_state.state || null;
}

export function dotBusyView(masterState) {
  if (!masterState || !Array.isArray(masterState.busy_reasons)) return [];
  return masterState.busy_reasons.map(reason => DOT_BUSY_LABELS[reason] || reason);
}

const DOT_CHANNEL_PLATFORMS = ["telegram"];

export function dotStatusView(dot) {
  const status = dot && dot.status ? String(dot.status) : "unbound";
  return DOT_STATUS_LABELS[status] || status;
}

export function dotChannelView(dot) {
  if (!dot || !dot.channel || !dot.channel.platform) return "未绑定渠道";
  const chat = dot.channel.chat_id ? `:${dot.channel.chat_id}` : "";
  const title = dot.channel.title ? `（${dot.channel.title}）` : "";
  return `${dot.channel.platform}${chat}${title}`;
}

export function dotMasterView(dot) {
  if (!dot || !dot.master_session_ref || !dot.master_session_ref.session_id) return "—";
  const sessionID = dot.master_session_ref.session_id;
  // 防裸 id（GUI QA 三轮教训）：展示名遮蔽 id。
  return `${dot.name} · ${String(sessionID).slice(0, 10)}…`;
}

// renderDots 把 Dot（masteragent）列表折成**按用户语义分组**的面板 HTML（工作台
// 改造 2026-11-21）：分组键是项目（Dot 的 project 字段，用户语义的既有载体；空 =
// 未分组）。行级 data-dot-open 携带 master 会话 id（仅 attribute——防裸 id 纪律），
// 点击行的跳转判据在 app.js（复用 resumeSessionFromList 切换骨架）；actions 仍由
// 调用方注入 data-action 事件。
export function renderDots(dots, pinnedLimit, selectedID = "") {
  if (!Array.isArray(dots) || dots.length === 0) {
    return `<div class="dot-view muted">还没有 Dot。新建一个 Dot（名字 + 身份包），点击即可直接在工作台开启独立会话并派发任务。</div>`;
  }
  const groups = new Map();
  for (const dot of dots) {
    const key = String(dot?.project || "").trim() || "未分组";
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(dot);
  }
  const blocks = [];
  for (const [project, members] of groups) {
    blocks.push(`<div class="dot-group-title muted">${escapeHtml(project)}</div>`);
    blocks.push(members.map(dot => renderDotRow(dot, selectedID)).join(""));
  }
  return `<div class="dot-view">${blocks.join("")}</div>`;
}

function renderDotRow(dot, selectedID) {
  const status = dotStatusView(dot);
  const bound = dot.status === "bound";
  const masterState = dotMasterStateView(dot);
  const busyList = dotBusyView(dot.master_state);
  const stateBadge = masterState
    ? `<span class="badge${dot.master_state?.state === "active" ? " dot-state-active" : ""}">${escapeHtml(masterState)}</span>`
    : "";
  const busyBadge = busyList.length
    ? `<span class="badge dot-busy">${escapeHtml(busyList.join(" · "))}</span>`
    : "";
  const selected = selectedID && selectedID === dot.id ? " is-selected" : "";
  const masterSessionID = bound ? String(dot?.master_session_ref?.session_id || "") : "";
  const avatar = renderAvatar("agent", dot.name || dot.id || "dot", 24, { decorative: true });
  const channelSummary = dot?.channel?.platform ? ` · IM ${dotChannelView(dot)}` : "";
  const workspaceHint = bound ? "工作台会话就绪" : "点击开启会话";
  const actions = [
    `<button class="icon-button" type="button" data-dot-action="open" data-dot-id="${escapeHtml(dot.id)}" title="打开工作台对话">${icon("message", 14)}</button>`,
    bound
      ? `<button class="icon-button" type="button" data-dot-action="stop" data-dot-id="${escapeHtml(dot.id)}" title="停止 master">${icon("stop", 14)}</button>`
      : `<button class="icon-button" type="button" data-dot-action="start" data-dot-id="${escapeHtml(dot.id)}" title="启动 master">${icon("play", 14)}</button>`,
    bound ? `<button class="icon-button" type="button" data-dot-action="board" data-dot-id="${escapeHtml(dot.id)}" title="任务看板">${icon("board", 14)}</button>` : "",
    `<button class="icon-button subtle" type="button" data-dot-action="settings" data-dot-id="${escapeHtml(dot.id)}" title="可选：IM 渠道与设置">${icon("settings", 14)}</button>`,
    `<button class="icon-button" type="button" data-dot-action="delete" data-dot-id="${escapeHtml(dot.id)}" title="删除">${icon("trash", 14)}</button>`
  ].filter(Boolean).join("");
  return `<div class="dot-row${selected}" data-dot-id="${escapeHtml(dot.id)}"${masterSessionID ? ` data-dot-open="${escapeHtml(masterSessionID)}"` : ""}>
      <span class="dot-row-avatar">${avatar}</span>
      <div class="dot-row-main">
        <div class="dot-row-title">${escapeHtml(dot.name)} <span class="badge">${escapeHtml(status)}</span>${stateBadge}${busyBadge}</div>
        <div class="dot-row-sub muted">${escapeHtml(dot.plugin ? `身份包 ${dot.plugin}` : "默认身份")} · ${escapeHtml(workspaceHint)}${escapeHtml(channelSummary)}${masterState?.worker_note ? ` · ${escapeHtml(masterState.worker_note)}` : ""}</div>
      </div>
      <div class="dot-row-actions">${actions}</div>
    </div>`;
}

// buildDotCreateSpec 是"新建表单 → Bridge.DotCreate 入参"的唯一形状。
export function buildDotCreateSpec(fields) {
  const name = String(fields?.name || "").trim();
  const plugin = String(fields?.plugin || "").trim();
  const projectID = String(fields?.project || "").trim();
  return { name, plugin, projectID };
}

// buildDotBindSpec 是"换绑表单 → Bridge.DotBindChannel 入参"的唯一形状。
export function buildDotBindSpec(fields) {
  return {
    id: String(fields?.id || "").trim(),
    platform: String(fields?.platform || "").trim() || "telegram",
    chatID: String(fields?.chatID || "").trim(),
    title: String(fields?.title || "").trim()
  };
}

function escapeHtml(value) {
  return String(value ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

// WORK_ITEM_STATUS_LABELS：teamwork work item 状态词表（store 侧权威）的展示名。
// 只搬运词表，不分组、不判据——分组是 IM 侧 /activity 的展示策略，GUI 直接渲染
// 权威状态（两处消费同一份投影，状态字面量一字不改）。
const WORK_ITEM_STATUS_LABELS = {
  pending: "待派发",
  running: "进行中",
  review: "待验收",
  done: "已完成",
  failed: "失败"
};

// renderDotBoard 把 DotBoard 桥的回执折成看板 HTML（在 dot-row 之后展开）。
export function renderDotBoard(result) {
  const master = result?.master;
  const lines = [];
  if (master) {
    const state = master.missing ? "会话缺失（索引里没有这一行）" : (DOT_STATE_LABELS[master.state] || master.state || "未知");
    const busy = dotBusyView(master);
    const busyText = busy.length ? `；忙：${busy.join("、")}` : "";
    const workers = master.subsessions ? `；worker ${master.subsessions} 个` : "";
    lines.push(`<div class="dot-board-state">master：${escapeHtml(state)}${busyText}${workers}</div>`);
  }
  if (result?.board_error) {
    lines.push(`<div class="dot-board-error">看板读不到：${escapeHtml(result.board_error)}</div>`);
  }
  const board = result?.board || {};
  const items = Array.isArray(board.work_items) ? board.work_items : [];
  const milestones = Array.isArray(board.milestones) ? board.milestones : [];
  const jobs = Array.isArray(board.jobs) ? board.jobs : [];
  const scheduled = Array.isArray(board.scheduled_tasks) ? board.scheduled_tasks : [];
  if (board.recovered) {
    lines.push(`<div class="dot-board-note">（存档快照：活体看板暂不可读）</div>`);
  }
  if (items.length) {
    lines.push('<div class="dot-board-group">任务</div>');
    lines.push(items.map(item => {
      const statusLabel = WORK_ITEM_STATUS_LABELS[item.status] || item.status || "未知";
      const live = item.live ? " ●" : "";
      const note = item.note ? ` — ${escapeHtml(item.note)}` : "";
      return `<div class="dot-board-row"><span class="badge">${escapeHtml(statusLabel)}</span> ${escapeHtml(item.name || item.id)}${item.role ? `（${escapeHtml(item.role)}）` : ""}${live}${note}</div>`;
    }).join(""));
  }
  if (milestones.length) {
    lines.push('<div class="dot-board-group">里程碑</div>');
    lines.push(milestones.map(milestone => `<div class="dot-board-row">${icon("milestone", 13)} ${escapeHtml(milestone.content || milestone.id)}${milestone.status ? `（${escapeHtml(milestone.status)}）` : ""}</div>`).join(""));
  }
  if (jobs.length) {
    lines.push('<div class="dot-board-group">运行中作业</div>');
    lines.push(jobs.map(job => `<div class="dot-board-row">${icon("terminal", 13)} ${escapeHtml(job.title || job.id)}${job.kind ? `（${escapeHtml(job.kind)}）` : ""}</div>`).join(""));
  }
  if (scheduled.length) {
    lines.push('<div class="dot-board-group">定时任务</div>');
    lines.push(scheduled.map(task => `<div class="dot-board-row">${icon("clock", 13)} ${escapeHtml(task.title || task.id)}</div>`).join(""));
  }
  if (!items.length && !milestones.length && !jobs.length && !scheduled.length && !result?.board_error) {
    lines.push('<div class="dot-board-row muted">（当前没有派发的任务；在聊天里派活即可）</div>');
  }
  return `<div class="dot-board">${lines.join("")}</div>`;
}

// ── 任务会话进程状态条（主区，工作台改造 2026-11-21）──────────────────
// 用户拍板的布局：主区 = masteragent 会话区域 + 上方的任务会话进程运行状态条。
// 这条带消费与 renderDotBoard 同一份 DotBoard 回执，但按"进程条"重排：每行一个
// 任务会话（状态徽标 + 名称 + 角色），hover 展开上下文详情（worktree / gate /
// next / note），点击行跳进该任务会话（data-jump-session 交给 app.js 的切换骨架）。
// 防裸 id 纪律不变：会话 id 只出现在 data-* 属性。

// DOT_TASK_STATUS_CLASS：任务状态徽标的色档（展示词表 WORK_ITEM_STATUS_LABELS 不动）。
const DOT_TASK_STATUS_CLASS = {
  pending: "is-pending",
  running: "is-running",
  review: "is-review",
  done: "is-done",
  failed: "is-failed"
};

function dotTaskBadge(status) {
  const label = WORK_ITEM_STATUS_LABELS[status] || status || "未知";
  return `<span class="badge dot-task-badge ${DOT_TASK_STATUS_CLASS[status] || ""}">${escapeHtml(label)}</span>`;
}

// dotTaskHover 折一行的 hover 详情（只在有内容时输出；一行一条，分号连接）。
function dotTaskHover(parts) {
  const line = parts.filter(Boolean).map(part => String(part).trim()).filter(Boolean).join(" · ");
  return line ? `<div class="dot-task-hover muted">${escapeHtml(line)}</div>` : "";
}

function formatTaskStamp(unixSeconds) {
  const value = Number(unixSeconds) || 0;
  if (value <= 0) return "";
  try {
    return new Date(value * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  } catch {
    return "";
  }
}

export function renderDotTaskStrip(result, activeSessionID = "") {
  const master = result?.master;
  const board = result?.board || {};
  const items = Array.isArray(board.work_items) ? board.work_items : [];
  const members = Array.isArray(board.members) ? board.members : [];
  const jobs = Array.isArray(board.jobs) ? board.jobs : [];
  const scheduled = Array.isArray(board.scheduled_tasks) ? board.scheduled_tasks : [];

  const lines = [];
  // 头一行：master 运行态 + 打开 master 会话的入口（点击跳转由 app.js 接）。
  if (master) {
    const state = master.missing ? "会话缺失（索引里没有这一行）" : (DOT_STATE_LABELS[master.state] || master.state || "未知");
    const busy = dotBusyView(master);
    const busyText = busy.length ? `忙：${busy.join("、")}` : "";
    const workers = master.subsessions ? `worker ${master.subsessions} 个` : "";
    const meta = [busyText, workers].filter(Boolean).join(" · ");
    const jump = String(result?.dot?.master_session_ref?.session_id || "");
    lines.push(`<div class="dot-task-master">
      <span class="dot-task-master-label">masteragent ${escapeHtml(result?.dot?.name || "")}</span>
      <span class="badge${master.state === "active" ? " dot-state-active" : ""}">${escapeHtml(state)}</span>
      ${meta ? `<span class="muted">${escapeHtml(meta)}</span>` : ""}
      ${jump ? `<button class="icon-button" type="button" data-jump-session="${escapeHtml(jump)}" title="打开 masteragent 会话">${icon("arrow-up-right", 14)} 会话</button>` : ""}
      <button class="icon-button" type="button" data-strip-refresh="1" title="刷新任务进程">${icon("refresh", 14)}</button>
    </div>`);
  }
  if (result?.board_error) {
    lines.push(`<div class="dot-board-error">任务进程读不到：${escapeHtml(result.board_error)}</div>`);
  }
  if (board.recovered) {
    lines.push(`<div class="dot-board-note">（存档快照：活体看板暂不可读）</div>`);
  }
  // 任务会话行：hover 展开上下文（worktree/gate/next/note/时间），点击跳会话；
  // 当前正在查看的那一行（activeSessionID）高亮（从进程条跳进会话后仍知道自己在哪）。
  for (const item of items) {
    const jumpID = String(item?.session_id || "");
    const title = item?.name || item?.id || "未命名任务";
    const role = item?.role ? `（${item.role}）` : "";
    const live = item?.live ? ` <span class="dot-task-live" title="进行中">●</span>` : "";
    const mark = item?.interrupted ? ` <span class="dot-task-interrupted" title="上次中断，可重派">${icon("error", 13)}</span>` : "";
    const current = jumpID && jumpID === activeSessionID ? " is-current" : "";
    const hover = dotTaskHover([
      item?.worktree ? `worktree ${item.worktree}` : "",
      item?.workspace_mode && item.workspace_mode !== "main" ? `工作区 ${item.workspace_mode}` : "",
      item?.gate ? `卡点 ${item.gate}` : "",
      item?.next ? `下一步 ${item.next}` : "",
      item?.note,
      formatTaskStamp(item?.started_at) ? `开始 ${formatTaskStamp(item.started_at)}` : "",
      formatTaskStamp(item?.finished_at) ? `结束 ${formatTaskStamp(item.finished_at)}` : ""
    ]);
    lines.push(`<div class="dot-task-row${current}"${jumpID ? ` data-jump-session="${escapeHtml(jumpID)}"` : ""}>
      ${dotTaskBadge(item?.status)}
      <span class="dot-task-name">${escapeHtml(title)}${escapeHtml(role)}${live}${mark}</span>
      ${hover}
    </div>`);
  }
  // worker 段（在编 teammate）：此刻在不在干活 + 手上的活。
  for (const member of members) {
    const running = member?.status === "running";
    const jumpID = String(member?.current_session_id || "");
    const current = jumpID && jumpID === activeSessionID ? " is-current" : "";
    const hover = dotTaskHover([
      member?.worktree ? `worktree ${member.worktree}` : "",
      member?.tools_policy ? `权限 ${member.tools_policy}` : "",
      Array.isArray(member?.queue) && member.queue.length ? `队列 ${member.queue.join("、")}` : ""
    ]);
    lines.push(`<div class="dot-task-row dot-task-member${current}"${jumpID ? ` data-jump-session="${escapeHtml(jumpID)}"` : ""}>
      <span class="badge dot-task-badge ${running ? "is-running" : ""}">${running ? "干活中" : "空闲"}</span>
      <span class="dot-task-name">${escapeHtml(member?.role || "未名成员")}${member?.current_work_item ? ` → ${escapeHtml(member.current_work_item)}` : ""}</span>
      ${hover}
    </div>`);
  }
  // 作业段：跑着的命令/进程（jobs 的 state 是开放词表，照字面显示）。
  for (const job of jobs) {
    lines.push(`<div class="dot-task-row dot-task-job">
      <span class="badge dot-task-badge ${String(job?.state) === "running" ? "is-running" : ""}">${escapeHtml(job?.state || "job")}</span>
      <span class="dot-task-name">${icon("terminal", 13)} ${escapeHtml(job?.title || job?.handle || "")}${job?.role ? `（${escapeHtml(job.role)}）` : ""}</span>
    </div>`);
  }
  for (const task of scheduled) {
    lines.push(`<div class="dot-task-row dot-task-job">
      <span class="badge dot-task-badge">定时</span>
      <span class="dot-task-name">${icon("clock", 13)} ${escapeHtml(task?.title || task?.id || "")}</span>
    </div>`);
  }
  if (!items.length && !members.length && !jobs.length && !scheduled.length && !result?.board_error) {
    lines.push('<div class="dot-task-row muted">（当前没有派发的任务；在聊天里派活即可）</div>');
  }
  return `<div class="dot-task-strip-inner">${lines.join("")}</div>`;
}

const DOT_POINTER_STATE_LABELS = {
  active: "进行中",
  end: "已结束",
  orphan: "已孤立",
  session_gone: "会话已删"
};

// renderDotPointers 渲染一个 Dot 管辖或被分享的任务会话指针列表（v29，T4）。
//
// 客场地动作置灰：role === "guest" 时删除按钮带 disabled（结构性禁止删除），
// 仅保留 continue（跳转会话）与 end（当 active 且具备授权时）；owner 可 end / delete。
export function renderDotPointers(pointers, dotID = "") {
  if (!Array.isArray(pointers) || pointers.length === 0) {
    return `<div class="dot-pointers muted">（暂无受管辖的任务会话指针）</div>`;
  }
  const rows = pointers.map(ptr => {
    const state = String(ptr?.state || "active");
    const stateLabel = DOT_POINTER_STATE_LABELS[state] || state;
    const role = String(ptr?.role || (ptr?.owner === dotID ? "owner" : "guest"));
    const isOwner = role === "owner";
    const isActive = state === "active";
    const sessionID = String(ptr?.session_id || "");
    const maskedSession = sessionID ? `${sessionID.slice(0, 10)}…` : "—";
    const grantCount = ptr?.grants && typeof ptr.grants === "object" ? Object.keys(ptr.grants).length : 0;
    const shareBadge = grantCount > 0 ? `<span class="badge dot-pointer-shared">已分享 ${grantCount}</span>` : "";
    const roleBadge = `<span class="badge dot-pointer-role ${isOwner ? "is-owner" : "is-guest"}">${isOwner ? "主场" : "客场"}</span>`;
    const continueBtn = isActive && sessionID
      ? `<button class="icon-button" type="button" data-jump-session="${escapeHtml(sessionID)}" title="继续任务会话">${icon("arrow-up-right", 14)}</button>`
      : "";
    const endBtn = isActive && sessionID
      ? `<button class="icon-button" type="button" data-pointer-action="end" data-dot-id="${escapeHtml(dotID)}" data-session-id="${escapeHtml(sessionID)}" title="结束指针">${icon("stop", 14)}</button>`
      : "";
    const deleteBtn = isOwner
      ? `<button class="icon-button" type="button" data-pointer-action="delete" data-dot-id="${escapeHtml(dotID)}" data-session-id="${escapeHtml(sessionID)}" title="删除任务会话"${state === "session_gone" || state === "orphan" ? " disabled" : ""}>${icon("trash", 14)}</button>`
      : `<button class="icon-button is-disabled" type="button" data-pointer-action="delete" data-dot-id="${escapeHtml(dotID)}" data-session-id="${escapeHtml(sessionID)}" disabled title="客场地不能删除会话">${icon("trash", 14)}</button>`;
    return `<div class="dot-pointer-row" data-pointer-id="${escapeHtml(ptr?.id || "")}" data-pointer-role="${escapeHtml(role)}">
      <div class="dot-pointer-main">
        ${icon("subagents", 14)}
        <span class="dot-pointer-session">${escapeHtml(maskedSession)}</span>
        ${roleBadge}
        <span class="badge">${escapeHtml(stateLabel)}</span>
        ${shareBadge}
      </div>
      <div class="dot-pointer-actions">${continueBtn}${endBtn}${deleteBtn}</div>
    </div>`;
  });
  return `<div class="dot-pointers">${rows.join("")}</div>`;
}

// ── v30 M4/S19：任务 KV 看板与 IM 群头栏（dots 形态的两块真数据面）─────────────
//
// 数据源：板 dot.dispatch.list（同 Dot 跨窗口共享直读；跨 Dot 由板侧拒绝）与
// dot.chat.list（该 Dot 的聊天窗口）。本文件只渲染，管辖权与状态词表都在板侧。

const DISPATCH_STATE_LABELS = {
  running: "进行中",
  review: "待查阅",
  settled: "已结案",
  partial_failed: "部分失败",
  cancelled: "已刹停"
};

const WORKER_STATE_LABELS = {
  running: "在跑",
  done: "完成",
  failed: "失败",
  cancelled: "已刹停",
  blocked_permission: "撞权限墙",
  interrupted: "已中断"
};

const CHAT_KIND_LABELS = {
  direct: "私聊",
  group: "群聊",
  dot_a2a: "传唤"
};

// renderDotTaskBoard 渲染右栏「本 Dot 任务 KV 看板」：每条派发单一行，
// 行内 Worker 可点（data-jump-worker → 切到 agent 工程页并带返回面包屑）。
export function renderDotTaskBoard(records = [], dotID = "") {
  const rows = Array.isArray(records) ? records : [];
  if (!rows.length) {
    return `<div class="dot-task-board muted" data-board-dot="${escapeHtml(String(dotID))}">还没有派发单：让管家派活后，这里按 K（指令）→ V（Workers）列出进度。</div>`;
  }
  const items = rows.map(record => {
    const state = DISPATCH_STATE_LABELS[record.aggregate_state] || record.aggregate_state || "";
    const unread = Number(record.unread_count || 0);
    const summary = String(record.instruction_summary || "").trim() || "（未写摘要）";
    const keySession = escapeHtml(String(record.key_session_id || ""));
    const workers = (record.workers || []).map(worker => {
      const label = WORKER_STATE_LABELS[worker.status] || worker.status || "";
      const unreadDot = worker.delivery_read_state === "unread" ? `<span class="dot-worker-unread" title="有新交付"></span>` : "";
      return `<button type="button" class="dot-worker-chip is-${escapeHtml(worker.status || "")}"
        data-jump-worker="${escapeHtml(String(worker.worker_session_id || ""))}"
        data-jump-key-session="${keySession}"
        data-jump-summary="${escapeHtml(summary)}"
        title="${escapeHtml(String(worker.role_id || "") || "Worker")} · ${escapeHtml(label)}${worker.target_workspace_id ? " · " + escapeHtml(String(worker.target_workspace_id)) : ""}">
        <span class="dot-worker-role">${escapeHtml(String(worker.role_id || "worker"))}</span>
        <span class="dot-worker-state">${escapeHtml(label)}</span>${unreadDot}
      </button>`;
    }).join("");
    return `<div class="dot-dispatch-row" data-dispatch-id="${escapeHtml(String(record.dispatch_id || ""))}">
      <div class="dot-dispatch-head">
        <span class="dot-dispatch-summary" title="${escapeHtml(summary)}">${escapeHtml(summary)}</span>
        <span class="chip dot-dispatch-state is-${escapeHtml(record.aggregate_state || "")}">${escapeHtml(state)}</span>
        ${unread ? `<span class="dot-dispatch-unread">未读 ${unread}</span>` : ""}
      </div>
      <div class="dot-dispatch-workers">${workers}</div>
    </div>`;
  }).join("");
  return `<div class="dot-task-board" data-board-dot="${escapeHtml(String(dotID))}">${items}</div>`;
}

// renderDotChatHeader 渲染 dots 形态的 IM 头栏：当前 Dot（头像+名+状态）与它的
// 聊天窗口（私聊/群聊/传唤）；群聊额外展示驻群 Dot 头像组（"驻群 Dots" 的唯一
// 数据面是 dot.chat.list 的 members）。
export function renderDotChatHeader({ dot, sessions } = {}) {
  if (!dot || !dot.id) return "";
  const name = String(dot.name || dot.id);
  const avatar = renderAvatar("agent", name, 26, { decorative: true });
  const status = dot.status === "bound" ? "工作台就绪" : "待开启";
  const list = Array.isArray(sessions) ? sessions : [];
  const windows = list.slice(0, 6).map(session => {
    const kind = CHAT_KIND_LABELS[session.kind] || session.kind || "";
    const title = String(session.title || "").trim() || kind;
    const members = (session.members || []).slice(0, 5).map(id => renderAvatar("agent", String(id), 16, { decorative: true })).join("");
    const isGroup = String(session.kind || "") === "group";
    const isOwner = String(session.owner_dot_id || "") === String(dot.id);
    const sid = escapeHtml(String(session.session_id || ""));
    const groupActions = isGroup ? `<span class="dot-chat-window-actions">
      <button type="button" class="icon-button subtle" data-chat-action="invite" data-chat-session="${sid}" title="拉 Dot 入群">+ 拉入群</button>
      <button type="button" class="icon-button subtle" data-chat-action="leave" data-chat-session="${sid}" title="退出群聊">退群</button>
      <button type="button" class="icon-button subtle${isOwner ? "" : " is-disabled"}" data-chat-action="delete" data-chat-session="${sid}"${isOwner ? "" : " disabled"} title="${isOwner ? "解散群聊" : "仅群主（Owner）可解散群聊"}">解散群</button>
    </span>` : "";
    return `<span class="dot-chat-window" title="${sid}">
      <span class="chip">${escapeHtml(kind)}</span>
      <span class="dot-chat-window-title">${escapeHtml(title)}</span>
      ${members ? `<span class="dot-chat-members">${members}</span>` : ""}
      ${groupActions}
    </span>`;
  }).join("");
  const windowsBlock = list.length
    ? `<div class="dot-chat-windows">${windows}</div>`
    : `<div class="dot-chat-windows muted">还没有聊天窗口（在 Dots 面板开启会话或建群）</div>`;
  return `<div class="dot-chat-header" data-chat-header-dot="${escapeHtml(String(dot.id))}">
    <span class="dot-chat-header-avatar">${avatar}</span>
    <div class="dot-chat-header-id">
      <span class="dot-chat-header-name">${escapeHtml(name)}</span>
      <span class="dot-chat-header-status">${escapeHtml(status)}</span>
    </div>
    ${windowsBlock}
  </div>`;
}

// ── v30：Agent 工作台左栏三段（Dot 运维 / Dots 列表 / 会话）与右栏 dot 三页 ─────
//
// 判据全部是纯函数（数据 → HTML），接线在 app.js。这里刻意不含任何 workeragent
// 的对象：左栏只描述 Dot 自己的能力/项目/会话，右栏只消费 dispatch 账本、
// dot.chat.list 与 dot.session.list。

// renderDotOpsPanel 渲染「Dot 运维」：能力面（身份包 + 自定义提示词 + 优化入口）
// 与项目管理（逐项目路由行 + 合并说明）、渠道绑定、启停。
// 保存键 data-dot-ops-save；路由行用 data-dot-route-row / data-dot-route-remove。
export function renderDotOpsPanel(dot) {
  if (!dot || !dot.id) {
    return `<div class="dot-ops muted">先在上面选中一个 Dot（或在 Dots 列表点一行）。</div>`;
  }
  const plugin = String(dot.plugin || "");
  const customPrompt = String(dot.custom_prompt || "");
  const summary = String(dot.merged_routing_summary || "");
  const routes = Array.isArray(dot.project_map) ? dot.project_map : [];
  const routeRows = routes.map((route, index) => `<div class="dot-route-row" data-dot-route-row="${index}">
      <input class="dot-route-workspace" type="text" aria-label="项目工作区" placeholder="workspace_id" value="${escapeHtml(String(route?.workspace_id || ""))}" />
      <input class="dot-route-note" type="text" aria-label="路由说明" placeholder="什么样的活派给这个项目" value="${escapeHtml(String(route?.responsibility_note || route?.project_name || ""))}" />
      <button class="icon-button" type="button" data-dot-route-remove="${index}" title="删除这一行" aria-label="删除这一行">${icon("close", 14)}</button>
    </div>`).join("");
  const bound = dot.status === "bound";
  const channel = dot.channel?.platform ? `${dot.channel.platform}:${dot.channel.chat_id || ""}` : "";
  return `<div class="dot-ops-body" data-dot-ops-for="${escapeHtml(String(dot.id))}">
    <div class="dot-ops-capability">
      <div class="dot-ops-row"><span>身份包</span><span class="dot-ops-value">${escapeHtml(plugin || "（未绑定身份包）")}</span></div>
      <div class="dot-ops-row"><span>状态</span><span class="dot-ops-value">${escapeHtml(bound ? "工作台就绪" : "待开启")}</span>
        <button class="icon-button subtle" type="button" data-dot-action="${bound ? "stop" : "start"}" data-dot-id="${escapeHtml(String(dot.id))}">${escapeHtml(bound ? "停止" : "启动")}</button>
      </div>
    </div>
    <label class="dot-settings-field">自定义提示词
      <textarea id="dot-custom-prompt-input" data-dot-custom-prompt rows="4" placeholder="在这具 Dot 的身份包之上追加的个性化口径（可空）">${escapeHtml(customPrompt)}</textarea>
    </label>
    <button type="button" class="secondary dot-optimize-prompt" data-optimize-prompt="dot_system">${icon("pen-line", 14)} 优化提示词</button>
    <div class="dot-ops-subhead">项目管理（多项目派工路由）</div>
    <div class="dot-route-rows" id="dot-route-rows">${routeRows}</div>
    <button type="button" class="secondary dot-route-add" data-dot-route-add>${icon("plus", 14)} 加一个项目</button>
    <label class="dot-settings-field">合并路由说明
      <textarea id="dot-routing-summary-input" rows="3" placeholder="职责边界与统筹口径（可空）">${escapeHtml(summary)}</textarea>
    </label>
    <div class="dot-ops-subhead">外部渠道绑定（可选）</div>
    <div class="dot-ops-channel">
      <input class="dot-bind-platform" type="text" placeholder="平台（telegram）" aria-label="平台" value="${escapeHtml(String(dot.channel?.platform || "telegram"))}" />
      <input class="dot-bind-chat" type="text" placeholder="chat id" aria-label="chat id" value="${escapeHtml(String(dot.channel?.chat_id || ""))}" />
      <input class="dot-bind-title" type="text" placeholder="备注（可空）" aria-label="备注" value="${escapeHtml(String(dot.channel?.title || ""))}" />
      <button class="secondary dot-bind-submit" type="button" data-dot-ops-bind="${escapeHtml(String(dot.id))}">保存绑定</button>
    </div>
    <div class="dot-create-actions">
      <button type="button" class="primary dot-ops-save" data-dot-ops-save="${escapeHtml(String(dot.id))}">保存运维设定</button>
    </div>
    <div class="dot-ops-hint muted">${channel ? "当前渠道：" + escapeHtml(channel) : "未绑定外部渠道（不影响在 Agent 工作台内对话）"}</div>
  </div>`;
}

// DOT_CHAT_KIND_GROUPS 是会话列表的分组顺序与展示名（词表搬运，不新增判据）。
const DOT_CHAT_KIND_GROUPS = [
  ["direct", "私聊"],
  ["group", "项目群聊"],
  ["dot_a2a", "传唤"]
];

// renderDotChatCreateForm 渲染左栏「会话」的新建私聊 / 新建项目群聊表单（Batch 2）。
export function renderDotChatCreateForm(dots = [], ownerDotID = "", kind = "group") {
  const list = Array.isArray(dots) ? dots : [];
  const resolvedKind = kind === "direct" ? "direct" : "group";
  const ownerOptions = list.map(d => {
    const selected = String(d.id) === String(ownerDotID) ? " selected" : "";
    return `<option value="${escapeHtml(String(d.id))}"${selected}>${escapeHtml(String(d.name || d.id))}</option>`;
  }).join("");
  const memberChecks = resolvedKind === "group" ? `<div class="dot-chat-form-field">
    <span class="dot-chat-form-label">入群成员 Dot</span>
    <div class="dot-chat-member-checks">${list.map(d => {
      const checked = String(d.id) === String(ownerDotID) ? " checked" : "";
      return `<label class="dot-chat-member-check"><input type="checkbox" name="member_dot_ids" value="${escapeHtml(String(d.id))}"${checked} /> ${escapeHtml(String(d.name || d.id))}</label>`;
    }).join("")}</div>
  </div>
  <label class="dot-chat-form-field">统筹 Coordinator Dot（可选）
    <select name="coordinator_dot_id"><option value="">（不指定）</option>${list.map(d => `<option value="${escapeHtml(String(d.id))}">${escapeHtml(String(d.name || d.id))}</option>`).join("")}</select>
  </label>` : "";
  return `<form class="dot-chat-create-form" data-chat-create-kind="${escapeHtml(resolvedKind)}">
    <div class="dot-chat-form-title">${resolvedKind === "group" ? "新建项目群聊" : "新建私聊"}</div>
    <label class="dot-chat-form-field">群主 / Owner Dot
      <select name="owner_dot_id">${ownerOptions}</select>
    </label>
    <label class="dot-chat-form-field">标题
      <input type="text" name="title" placeholder="${resolvedKind === "group" ? "例如：登录联调群" : "例如：日常沟通"}" />
    </label>
    ${memberChecks}
    <div class="dot-create-actions">
      <button type="submit" class="primary" data-dot-chat-create-submit>创建</button>
      <button type="button" class="secondary" data-dot-chat-create-cancel>取消</button>
    </div>
  </form>`;
}

// renderDotWindowList 渲染「会话」：该 Dot 的聊天窗口按私聊/群聊/传唤分组，
// 点一行切到该会话（data-dot-window）。群聊额外展示驻群 Dot 头像组与管理操作。
export function renderDotWindowList(dot, sessions = []) {
  if (!dot || !dot.id) return `<div class="muted">（选中一个 Dot 后显示它的会话）</div>`;
  const list = Array.isArray(sessions) ? sessions : [];
  if (!list.length) return `<div class="muted">还没有会话（点上方 + 私聊 / + 群聊，或在 Dots 列表点「开启」）</div>`;
  const groups = DOT_CHAT_KIND_GROUPS.map(([kind, label]) => {
    const items = list.filter(session => String(session?.kind || "") === kind);
    if (!items.length) return "";
    const rows = items.map(session => {
      const title = String(session?.title || "").trim() || label;
      const members = (session?.members || []).slice(0, 5)
        .map(id => renderAvatar("agent", String(id), 16, { decorative: true })).join("");
      const unread = Number(session?.unread_count || 0);
      const sid = escapeHtml(String(session?.session_id || ""));
      const isGroup = kind === "group";
      const isOwner = String(session?.owner_dot_id || "") === String(dot.id);
      const actions = isGroup ? `<span class="dot-window-actions">
        <button type="button" class="icon-button subtle" data-chat-action="invite" data-chat-session="${sid}" title="拉 Dot 入群">+ 拉人</button>
        <button type="button" class="icon-button subtle" data-chat-action="leave" data-chat-session="${sid}" title="退出群聊">退群</button>
        <button type="button" class="icon-button subtle${isOwner ? "" : " is-disabled"}" data-chat-action="delete" data-chat-session="${sid}"${isOwner ? "" : " disabled"} title="${isOwner ? "解散群聊" : "仅群主（Owner）可解散群聊"}">解散</button>
      </span>` : "";
      return `<div class="dot-window-item">
        <button class="dot-window-row" type="button" data-dot-window="${sid}" title="${sid}">
          <span class="dot-window-title">${escapeHtml(title)}</span>
          ${members ? `<span class="dot-chat-members">${members}</span>` : ""}
          ${unread ? `<span class="dot-dispatch-unread">未读 ${unread}</span>` : ""}
        </button>
        ${actions}
      </div>`;
    }).join("");
    return `<div class="dot-window-group"><div class="dot-window-group-title">${escapeHtml(label)} <span class="badge">${items.length}</span></div>${rows}</div>`;
  }).join("");
  return `<div data-dot-windows-for="${escapeHtml(String(dot.id))}">${groups}</div>`;
}

// groupDispatchesByChat 是「群聊 Todo」的**唯一过滤判据**：把派发账本按 K 锚点
// 所在的聊天会话类型归类。chats 来自 dot.chat.list（session_id → kind）。
// 返回 { group: [...], other: [...] }（other = 私聊/传唤锚定的派发）。
export function groupDispatchesByChat(records = [], chats = []) {
  const kindOf = new Map();
  for (const chat of Array.isArray(chats) ? chats : []) {
    if (chat?.session_id) kindOf.set(String(chat.session_id), String(chat.kind || ""));
  }
  const group = [];
  const other = [];
  for (const record of Array.isArray(records) ? records : []) {
    const kind = kindOf.get(String(record?.key_session_id || "")) || "";
    if (kind === "group") group.push(record);
    else other.push(record);
  }
  return { group, other };
}

// renderDotDispatchList 是两个 Todo 看板共用的渲染件（群聊 Todo / Dot Todo 只差
// 传进来的记录集）。每条派发单显示指令摘要 / 聚合态 / 未读；Worker chip 的点击
// 只做重定向（干预的两种主体见 sessiond_dot_dispatch.go 与聊天页）。
export function renderDotDispatchList(records = [], { emptyText = "（暂无派发单）" } = {}) {
  const rows = Array.isArray(records) ? records : [];
  if (!rows.length) return `<div class="muted">${escapeHtml(emptyText)}</div>`;
  const items = rows.map(record => {
    const state = DISPATCH_STATE_LABELS[record?.aggregate_state] || String(record?.aggregate_state || "");
    const unread = Number(record?.unread_count || 0);
    const summary = String(record?.instruction_summary || "").trim() || "（未写摘要）";
    const keySession = escapeHtml(String(record?.key_session_id || ""));
    const workers = (record?.workers || []).map(worker => {
      const label = WORKER_STATE_LABELS[worker?.status] || String(worker?.status || "");
      const unreadDot = worker?.delivery_read_state === "unread" ? `<span class="dot-worker-unread" title="有新交付"></span>` : "";
      const workerSession = escapeHtml(String(worker?.worker_session_id || ""));
      const resumeGuide = String(worker?.status || "") === "blocked_permission"
        ? `<button type="button" class="secondary dot-worker-resume-guide"
            data-worker-resume-guide="${workerSession}"
            data-jump-key-session="${keySession}"
            title="前往派发会话回复同意以提权续跑">去会话确认 / 提权续跑</button>`
        : "";
      return `<span class="dot-worker-chip-wrap"><button type="button" class="dot-worker-chip is-${escapeHtml(String(worker?.status || ""))}"
        data-jump-worker="${workerSession}"
        data-jump-key-session="${keySession}"
        data-jump-summary="${escapeHtml(summary)}"
        title="${escapeHtml(String(worker?.role_id || "worker"))} · ${escapeHtml(label)}${worker?.target_workspace_id ? " · " + escapeHtml(String(worker.target_workspace_id)) : ""}">
        <span class="dot-worker-role">${escapeHtml(String(worker?.role_id || "worker"))}</span>
        <span class="dot-worker-state">${escapeHtml(label)}</span>${unreadDot}
      </button>${resumeGuide}</span>`;
    }).join("");
    const isRunning = String(record?.aggregate_state || "") === "running";
    const cancelBtn = isRunning
      ? `<button type="button" class="secondary dot-dispatch-cancel"
          data-dispatch-cancel="${escapeHtml(String(record?.dispatch_id || ""))}"
          data-dispatch-owner="${escapeHtml(String(record?.owner_dot_id || ""))}"
          title="刹停在途 Worker 并回收未合并现场">刹停</button>`
      : "";
    return `<div class="dot-dispatch-row" data-dispatch-id="${escapeHtml(String(record?.dispatch_id || ""))}">
      <div class="dot-dispatch-head">
        <span class="dot-dispatch-summary" title="${escapeHtml(summary)}">${escapeHtml(summary)}</span>
        <span class="chip dot-dispatch-state is-${escapeHtml(String(record?.aggregate_state || ""))}">${escapeHtml(state)}</span>
        ${unread ? `<span class="dot-dispatch-unread">未读 ${unread}</span>` : ""}
        ${cancelBtn}
      </div>
      <div class="dot-dispatch-workers">${workers}</div>
    </div>`;
  }).join("");
  return `<div class="dot-dispatch-list">${items}</div>`;
}

// renderDotWorkerPointers 渲染「Worker 指针」：dispatch 账本里的 workers（真实在跑
// 的 agent 会话）+ dot.session.list 的受管辖指针（非空时）。状态徽标**直接取自
// 账本**，不在这里推断；点击只做重定向（data-jump-worker / data-jump-session）。
export function renderDotWorkerPointers(records = [], pointers = []) {
  const rows = [];
  for (const record of Array.isArray(records) ? records : []) {
    const summary = String(record?.instruction_summary || "").trim();
    for (const worker of record?.workers || []) {
      const status = String(worker?.status || "");
      const label = WORKER_STATE_LABELS[status] || status;
      rows.push(`<button class="dot-worker-row" type="button"
        data-jump-worker="${escapeHtml(String(worker?.worker_session_id || ""))}"
        data-jump-key-session="${escapeHtml(String(record?.key_session_id || ""))}"
        data-jump-summary="${escapeHtml(summary)}"
        title="${escapeHtml(String(worker?.worker_session_id || ""))}">
        <span class="dot-worker-role">${escapeHtml(String(worker?.role_id || "worker"))}</span>
        <span class="dot-worker-project">${escapeHtml(String(worker?.target_workspace_id || ""))}</span>
        <span class="dot-worker-state is-${escapeHtml(status)}">${escapeHtml(label)}</span>
        ${worker?.delivery_read_state === "unread" ? `<span class="dot-worker-unread" title="有新交付"></span>` : ""}
      </button>`);
    }
  }
  const pointerRows = (Array.isArray(pointers) ? pointers : [])
    .filter(pointer => pointer?.session_id)
    .map(pointer => `<button class="dot-worker-row" type="button"
        data-jump-session="${escapeHtml(String(pointer.session_id))}"
        title="${escapeHtml(String(pointer.session_id))}">
        <span class="dot-worker-role">指针</span>
        <span class="dot-worker-project">${escapeHtml(String(pointer.role || ""))}</span>
        <span class="dot-worker-state">${escapeHtml(String(pointer.state || ""))}</span>
      </button>`);
  const all = rows.concat(pointerRows);
  if (!all.length) return `<div class="muted">（还没有 workeragent 指针：Dot 派活后会出现在这里）</div>`;
  return `<div class="dot-worker-list">${all.join("")}</div>`;
}

// renderDotMemoryPanel 渲染右栏第 4 页「专属记忆与 Dream」（§2.5.1 / Batch 3）：
// 展示 dots/<id>/dots_memory 条目列表、最近一次 /dream --scope=dot 报告时间与主观摘要。
export function renderDotMemoryPanel(dot, summary = null) {
  if (!dot || !dot.id) {
    return `<div class="muted">（选中一个 Dot 后显示其专属记忆与 Dream 摘要）</div>`;
  }
  const memories = Array.isArray(summary?.memories) ? summary.memories : [];
  const digests = Array.isArray(summary?.digests) ? summary.digests : [];
  const lastDream = String(summary?.last_dream_at || "").trim();
  const dreamLine = `<div class="dot-dream-status">最近 Dream 巩固：${escapeHtml(lastDream || "尚未运行")}</div>`;
  const memBlock = memories.length
    ? memories.map(item => `<div class="dot-memory-item">
        <div class="dot-memory-name">${escapeHtml(String(item?.name || ""))} <span class="muted">${escapeHtml(String(item?.updated_at || ""))}</span></div>
        <div class="dot-memory-snippet muted">${escapeHtml(String(item?.snippet || ""))}</div>
      </div>`).join("")
    : `<div class="muted">（dots_memory 暂无记忆条目）</div>`;
  const digestBlock = digests.length
    ? digests.map(item => `<div class="dot-digest-item">
        <div class="dot-digest-head"><span class="chip">${escapeHtml(String(item?.role || ""))}</span> <span class="muted">${escapeHtml(String(item?.session_id || "").slice(0, 12))}…</span></div>
        <div class="dot-digest-body">${escapeHtml(String(item?.digest || ""))}</div>
      </div>`).join("")
    : `<div class="muted">（尚未生成跨会话主观摘要；点击上方「立即运行 Dream 巩固」）</div>`;
  return `<div class="dot-memory-view" data-memory-dot="${escapeHtml(String(dot.id))}">
    ${dreamLine}
    <div class="dot-ops-subhead">专属记忆条目（dots_memory）</div>
    ${memBlock}
    <div class="dot-ops-subhead">主观 Dream 摘要（仅供检索，不注入聊天前缀）</div>
    ${digestBlock}
  </div>`;
}
