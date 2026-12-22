// dot-view.js —— Dot 管理面板的纯渲染件（v29）。
//
// 与 scheduled-tasks-view.js 同一取向：本文件只做"数据 → HTML"与"表单 → 入参"，
// 不持状态、不调 Bridge（接线在 app.js）。图标全部复用 components.js 的单色 SVG icon，
// 不使用 emoji。

import { icon } from "./components.js";
import { agentProfileLabel } from "./agent-profile-labels.js";
import { renderAvatar } from "./identicon.js";

// workerRoleLabel 把派工账本里的 role_id（**Agent Profile id**）翻成展示名：这是
// 渲染层的事（后端只写 id）。认不出的 id 原样显示（老账本 / 用户自建 profile），
// 只有空串才回落占位词——不显示空白。
export function dotWorkerRoleLabel(roleID, fallback = "worker") {
  const raw = String(roleID ?? "").trim();
  return raw ? (agentProfileLabel(raw) || raw) : fallback;
}

// dotWorkspaceLabel 把 Worker 的 target_workspace_id 翻成工作区展示名：看板上不展示
// 裸 ws-* 技术 id（打点项：不裸泄漏原始 id 到主要展示位）；映射缺失时给中性占位。
export function dotWorkspaceLabel(worker, workspaceNames = {}) {
  const id = String(worker?.target_workspace_id || "").trim();
  if (!id) return "";
  const name = String(workspaceNames?.[id] || "").trim();
  return name || "工作区";
}

// dotWorkerStatusLabel 是 Worker 状态词表（账本权威词）的唯一展示翻译。
export function dotWorkerStatusLabel(status, fallback = "") {
  const raw = String(status ?? "").trim();
  return WORKER_STATE_LABELS[raw] || raw || fallback;
}

function workerTitle(worker, workspaceNames = {}) {
  const role = dotWorkerRoleLabel(worker?.role_id, "Worker");
  const label = WORKER_STATE_LABELS[worker?.status] || String(worker?.status || "");
  const workspace = dotWorkspaceLabel(worker, workspaceNames);
  return [role, workspace, label].filter(Boolean).join(" · ");
}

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
  const stateCode = String(dot.master_state?.state || "");
  const dotLightClass = stateCode === "crashed"
    ? "is-error"
    : (bound && !dot.master_state?.missing ? "is-online" : "is-idle");
  const stateBadge = masterState
    ? `<span class="badge${stateCode === "active" ? " dot-state-active" : ""}">${escapeHtml(masterState)}</span>`
    : "";
  const busyBadge = busyList.length
    ? `<span class="badge dot-busy">${escapeHtml(busyList.join(" · "))}</span>`
    : "";
  const selected = selectedID && selectedID === dot.id ? " is-selected" : "";
  const masterSessionID = bound ? String(dot?.master_session_ref?.session_id || "") : "";
  const avatar = renderAvatar("agent", dot.name || dot.id || "dot", 30, { decorative: true });
  const channelSummary = dot?.channel?.platform ? ` · IM ${dotChannelView(dot)}` : "";
  const workspaceHint = bound ? "工作台会话就绪" : "点击开启会话";
  // 行内不悬浮遮挡式按钮条（动作统一收敛到右键菜单 renderDotContactContextMenu 与中栏资料卡）。
  return `<div class="dot-row${selected}" data-dot-id="${escapeHtml(dot.id)}"${masterSessionID ? ` data-dot-open="${escapeHtml(masterSessionID)}"` : ""}>
      <span class="dot-row-avatar">${avatar}<span class="dot-avatar-status ${dotLightClass}" aria-hidden="true"></span></span>
      <div class="dot-row-main">
        <div class="dot-row-title"><span class="dot-row-name">${escapeHtml(dot.name)}</span><span class="badge">${escapeHtml(status)}</span>${stateBadge}${busyBadge}</div>
        <div class="dot-row-sub muted">${icon("plugin", 12)}<span>${escapeHtml(dot.plugin ? `身份包 ${dot.plugin}` : "默认身份")} · ${escapeHtml(workspaceHint)}${escapeHtml(channelSummary)}</span></div>
      </div>
    </div>`;
}

// renderDotContactContextMenu 渲染微信风格的联系人右键菜单（替代原行内悬浮 5 图标条）。
export function renderDotContactContextMenu(dot) {
  if (!dot || !dot.id) return "";
  const id = escapeHtml(String(dot.id));
  const bound = dot.status === "bound";
  const items = [
    `<button class="wechat-menu-item" type="button" role="menuitem" data-dot-action="open" data-dot-id="${id}">${icon("message", 14)}<span>发消息</span></button>`,
    bound
      ? `<button class="wechat-menu-item" type="button" role="menuitem" data-dot-action="stop" data-dot-id="${id}">${icon("stop", 14)}<span>停止</span></button>`
      : `<button class="wechat-menu-item" type="button" role="menuitem" data-dot-action="start" data-dot-id="${id}">${icon("play", 14)}<span>启动</span></button>`,
    bound
      ? `<button class="wechat-menu-item" type="button" role="menuitem" data-dot-action="board" data-dot-id="${id}">${icon("board", 14)}<span>任务看板</span></button>`
      : "",
    `<button class="wechat-menu-item" type="button" role="menuitem" data-dot-action="settings" data-dot-id="${id}">${icon("settings", 14)}<span>运维资料</span></button>`,
    `<div class="wechat-menu-sep"></div>`,
    `<button class="wechat-menu-item is-danger" type="button" role="menuitem" data-dot-action="delete" data-dot-id="${id}">${icon("trash", 14)}<span>删除</span></button>`
  ].filter(Boolean);
  return items.join("");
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
      const live = item.live ? ' <span class="badge dot-task-live" title="实时活跃">实时</span>' : "";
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
  failed: "is-failed",
  interrupted: "is-failed"
};

function dotTaskBadge(status) {
  const label = WORK_ITEM_STATUS_LABELS[status] || (status === "interrupted" ? "已中断" : status) || "未知";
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
    const live = item?.live ? ` <span class="badge dot-task-live" title="实时活跃">实时</span>` : "";
    const mark = item?.interrupted ? ` <span class="badge dot-task-interrupted" title="上次中断，可重派">${icon("error", 12)} ${item?.status === "interrupted" ? "可重派" : "上次中断"}</span>` : "";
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
      ? `<button class="dot-pointer-btn" type="button" data-jump-session="${escapeHtml(sessionID)}" title="继续任务会话">${icon("arrow-up-right", 13)}<span>继续</span></button>`
      : "";
    const endBtn = isActive && sessionID
      ? `<button class="dot-pointer-btn" type="button" data-pointer-action="end" data-dot-id="${escapeHtml(dotID)}" data-session-id="${escapeHtml(sessionID)}" title="结束指针">${icon("stop", 13)}<span>结束</span></button>`
      : "";
    const deleteBtn = isOwner
      ? `<button class="dot-pointer-btn is-danger" type="button" data-pointer-action="delete" data-dot-id="${escapeHtml(dotID)}" data-session-id="${escapeHtml(sessionID)}" title="删除任务会话"${state === "session_gone" || state === "orphan" ? " disabled" : ""}>${icon("trash", 13)}<span>删除</span></button>`
      : `<button class="dot-pointer-btn is-disabled" type="button" data-pointer-action="delete" data-dot-id="${escapeHtml(dotID)}" data-session-id="${escapeHtml(sessionID)}" disabled title="客场地不能删除会话">${icon("trash", 13)}<span>删除</span></button>`;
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
export function renderDotTaskBoard(records = [], dotID = "", workspaceNames = {}) {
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
      const workspace = dotWorkspaceLabel(worker, workspaceNames);
      return `<button type="button" class="dot-worker-chip is-${escapeHtml(worker.status || "")}"
        data-jump-worker="${escapeHtml(String(worker.worker_session_id || ""))}"
        data-jump-key-session="${keySession}"
        data-jump-summary="${escapeHtml(summary)}"
        title="${escapeHtml(workerTitle(worker, workspaceNames))}">
        <span class="dot-worker-role">${escapeHtml(dotWorkerRoleLabel(worker.role_id))}</span>
        ${workspace ? `<span class="dot-worker-project">${escapeHtml(workspace)}</span>` : ""}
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

// renderDotChatHeader 渲染 dots 形态的 WeChat 风格 IM 对话顶栏（NHK 网格对齐、
// 单行无嵌套卡片框）：左侧展示当前会话（私聊 Dot 头像+名+状态+身份包，或群聊名+成员数+
// 驻群头像组）；右侧放清晰的横向操作按钮（群管理 / 运维资料 / 刷新）。
export function renderDotChatHeader({ dot, sessions, activeSessionID = "" } = {}) {
  if (!dot || !dot.id) return "";
  const list = Array.isArray(sessions) ? sessions : [];
  const activeSid = String(activeSessionID || "").trim();
  const activeSession = (activeSid && list.find(s => String(s?.session_id || "") === activeSid)) || null;
  const isGroup = Boolean(activeSession && String(activeSession.kind || "") === "group");
  const name = String(dot.name || dot.id);
  const masterState = dot.master_state?.state || "";
  const isRunning = masterState === "active" || masterState === "busy";
  const statusLabel = isRunning ? "运行中" : (dot.status === "bound" ? "工作台就绪" : "待开启");
  const statusTone = isRunning ? "is-live" : "is-idle";

  let leftBlock = "";
  let groupActions = "";
  if (isGroup) {
    const title = String(activeSession.title || "").trim() || "群聊";
    const members = Array.isArray(activeSession.members) ? activeSession.members : [];
    const avatar = renderAvatar("agent", title, 28, { decorative: true });
    const memberAvatars = members.slice(0, 5).map(id => renderAvatar("agent", String(id), 18, { decorative: true })).join("");
    const isOwner = String(activeSession.owner_dot_id || "") === String(dot.id);
    const sid = escapeHtml(String(activeSession.session_id || ""));
    leftBlock = `<div class="dot-chat-header-left">
      <span class="dot-chat-header-avatar">${avatar}</span>
      <div class="dot-chat-header-title-wrap">
        <div class="dot-chat-header-title-row">
          <span class="dot-chat-header-name">${escapeHtml(title)}</span>
          <span class="dot-chat-header-count">(${members.length})</span>
        </div>
        ${memberAvatars ? `<div class="dot-chat-members">${memberAvatars}</div>` : ""}
      </div>
    </div>`;
    groupActions = `<button type="button" class="dot-btn is-sm" data-chat-action="invite" data-chat-session="${sid}" title="拉 Dot 入群">${icon("plus", 12)}<span>拉人</span></button>
      <button type="button" class="dot-btn is-sm" data-chat-action="leave" data-chat-session="${sid}" title="退出群聊">${icon("close", 12)}<span>退群</span></button>
      <button type="button" class="dot-btn is-sm is-danger${isOwner ? "" : " is-disabled"}" data-chat-action="delete" data-chat-session="${sid}"${isOwner ? "" : " disabled"} title="${isOwner ? "解散群聊" : "仅群主可解散"}">${icon("trash", 12)}<span>解散</span></button>`;
  } else {
    const avatar = renderAvatar("agent", name, 28, { decorative: true });
    const pluginPill = dot.plugin
      ? `<span class="dot-chat-header-meta">${icon("plugin", 12)}<span>${escapeHtml(dot.plugin)}</span></span>`
      : "";
    let summaryStrip = "";
    if (!activeSid) {
      if (list.length) {
        const windows = list.slice(0, 4).map(session => {
          const kind = CHAT_KIND_LABELS[session.kind] || session.kind || "";
          const title = String(session.title || "").trim() || kind;
          const members = (session.members || []).slice(0, 5).map(id => renderAvatar("agent", String(id), 16, { decorative: true })).join("");
          return `<span class="dot-chat-window" title="${escapeHtml(String(session.session_id || ""))}">
            <span class="chip">${escapeHtml(kind)}</span>
            <span class="dot-chat-window-title">${escapeHtml(title)}</span>
            ${members ? `<span class="dot-chat-members">${members}</span>` : ""}
          </span>`;
        }).join("");
        summaryStrip = `<div class="dot-chat-windows">${windows}</div>`;
      } else {
        summaryStrip = `<div class="dot-chat-windows muted">还没有聊天窗口</div>`;
      }
    }
    leftBlock = `<div class="dot-chat-header-left">
      <span class="dot-chat-header-avatar">${avatar}</span>
      <div class="dot-chat-header-title-wrap">
        <div class="dot-chat-header-title-row">
          <span class="dot-chat-header-name">${escapeHtml(name)}</span>
          <span class="dot-chat-header-state ${statusTone}"><span class="dot-chat-state-dot" aria-hidden="true"></span>${escapeHtml(statusLabel)}</span>
          ${pluginPill}
        </div>
        ${summaryStrip}
      </div>
    </div>`;
  }

  return `<div class="dot-chat-header" data-chat-header-dot="${escapeHtml(String(dot.id))}">
    ${leftBlock}
    <div class="dot-chat-header-actions">
      ${groupActions}
      <button type="button" class="dot-btn is-sm" data-chat-header-ops="${escapeHtml(String(dot.id))}" title="查看 Dot 运维资料">${icon("settings", 13)}<span>资料</span></button>
      <button type="button" class="dot-icon-btn" data-chat-header-refresh="${escapeHtml(String(dot.id))}" title="刷新状态" aria-label="刷新状态">${icon("refresh", 13)}</button>
    </div>
  </div>`;
}

// ── v30：Agent 工作台左栏三段（Dot 运维 / Dots 列表 / 会话）与右栏 dot 三页 ─────
//
// 判据全部是纯函数（数据 → HTML），接线在 app.js。这里刻意不含任何 workeragent
// 的对象：左栏只描述 Dot 自己的能力/项目/会话，右栏只消费 dispatch 账本、
// dot.chat.list 与 dot.session.list。

// renderDotRouteRow 渲染单条受管辖工作区路由行（不暴露裸 workspace_id 输入框；
// 与「新建项目」批量选文件夹同款体验：展示可编辑名称 + 文件夹路径 + 职责说明）。
export function renderDotRouteRow(route = {}, index = 0) {
  const wsID = String(route?.workspace_id || "").trim();
  const rootPath = String(route?.root_path || "").trim();
  const fallbackName = rootPath ? (rootPath.replace(/[\\/]+$/, "").split(/[\\/]/).pop() || "workspace") : wsID;
  const projectName = String(route?.project_name || fallbackName || "工作区").trim();
  const note = String(route?.responsibility_note ?? "").trim();
  return `<div class="dot-route-row" data-dot-route-row="${index}">
      <input type="hidden" class="dot-route-workspace" value="${escapeHtml(wsID)}" />
      <input type="hidden" class="dot-route-root" value="${escapeHtml(rootPath)}" />
      <div class="dot-route-ws-cell">
        <div class="dot-route-ws-title">
          ${icon("folder", 13)}
          <input class="dot-route-name" type="text" aria-label="工作区名称" value="${escapeHtml(projectName)}" spellcheck="false" />
        </div>
        ${rootPath ? `<div class="dot-route-path muted" title="${escapeHtml(rootPath)}">${escapeHtml(rootPath)}</div>` : ""}
      </div>
      <input class="dot-route-note" type="text" aria-label="路由说明" placeholder="职责与路由说明（可空）" value="${escapeHtml(note)}" />
      <button class="icon-button subtle" type="button" data-dot-route-remove="${index}" title="移除该工作区" aria-label="移除该工作区">${icon("close", 14)}</button>
    </div>`;
}

// renderDotWorkspacePickerSection 是「Dot 运维资料卡」与「新建 Dot」共用的唯一工作区管辖组件：
// 以「工作区 | 职责与路由说明」表格呈现受管辖工作区，底部提供「+」按钮打开二级弹窗
// （支持从已有工作区选择或调用系统文件夹选择器加入新目录）。
export function renderDotWorkspacePickerSection(routes = [], workspaces = []) {
  const wsMap = new Map();
  for (const ws of Array.isArray(workspaces) ? workspaces : []) {
    if (ws?.id) wsMap.set(String(ws.id), ws);
  }
  const enrichedRoutes = (Array.isArray(routes) ? routes : []).map(route => {
    const known = wsMap.get(String(route?.workspace_id || ""));
    if (!known) return route;
    return {
      ...route,
      project_name: route?.project_name || known.name || "",
      root_path: route?.root_path || known.root_path || ""
    };
  });
  const routeRows = enrichedRoutes.length
    ? enrichedRoutes.map((route, index) => renderDotRouteRow(route, index)).join("")
    : `<div class="dot-route-empty muted">${icon("folder", 14)}<span>点击下方「+」将工作区交给该 Dot 管辖</span></div>`;
  return `<div class="dot-ops-col-head">
      <span class="dot-ops-icon" aria-hidden="true">${icon("folder", 15)}</span>
      <strong>项目管理</strong>
    </div>
    <div class="dot-route-table">
      <div class="dot-route-table-head">
        <span>工作区</span>
        <span>职责与路由说明</span>
        <span aria-hidden="true"></span>
      </div>
      <div class="dot-route-rows" id="dot-route-rows">${routeRows}</div>
    </div>
    <div class="dot-route-add-bar">
      <button type="button" class="dot-route-add-btn" data-dot-route-add title="添加受管辖工作区" aria-label="添加受管辖工作区">${icon("plus", 15)}</button>
    </div>`;
}

// renderDotWorkspacePickerList 渲染 Dot 项目管理二级弹窗的「已有项目」清单：
// 与「新建任务或项目」弹窗同款列表样式；已在当前表格里的工作区置灰并标「已加入」。
export function renderDotWorkspacePickerList(workspaces = [], existingRoutes = []) {
  const list = Array.isArray(workspaces) ? workspaces.filter(ws => ws?.id) : [];
  if (!list.length) {
    return `<div class="list-empty muted">暂无已登记工作区，请点击上方「选择文件夹…」添加。</div>`;
  }
  const norm = p => String(p || "").trim().replace(/[\\/]+$/, "").toLowerCase();
  const existingIDs = new Set();
  const existingRoots = new Set();
  for (const r of Array.isArray(existingRoutes) ? existingRoutes : []) {
    if (r?.workspace_id) existingIDs.add(String(r.workspace_id).trim());
    const root = norm(r?.root_path);
    if (root) existingRoots.add(root);
  }
  return list.map(ws => {
    const id = String(ws.id);
    const name = String(ws.name || ws.id);
    const root = String(ws.root_path || "");
    const added = existingIDs.has(id) || (root && existingRoots.has(norm(root)));
    return `<button class="stack-button dot-ws-picker-item${added ? " is-added" : ""}" type="button" data-dot-ws-pick-id="${escapeHtml(id)}" data-dot-ws-pick-name="${escapeHtml(name)}" data-dot-ws-pick-root="${escapeHtml(root)}"${added ? " disabled" : ""}>
      <span class="entry-name">${icon("folder", 14)}<span>${escapeHtml(name)}</span>${added ? '<span class="chip">已加入</span>' : ""}</span>
      ${root ? `<small>${escapeHtml(root)}</small>` : ""}
    </button>`;
  }).join("");
}

// renderDotOpsPanel 渲染中栏「Dot 运维资料卡」（NHK 排列之歌双栏网格 + 通用图标，去掉冗余小字）。
// plugins 为已安装身份包名称列表，workspaces 为已登记工作区目录。
export function renderDotOpsPanel(dot, plugins = [], workspaces = []) {
  if (!dot || !dot.id) {
    return `<div class="dot-ops-empty">
      <div class="dot-ops-empty-icon" aria-hidden="true">${icon("user", 26)}</div>
      <h3>选中一个 Dot</h3>
    </div>`;
  }
  const name = String(dot.name || dot.id);
  const plugin = String(dot.plugin || "");
  const pluginList = Array.isArray(plugins) ? plugins.map(p => String(typeof p === "string" ? p : (p?.name || ""))).filter(Boolean) : [];
  const pluginMissing = Boolean(plugin && pluginList.length && !pluginList.includes(plugin));
  const pluginOptions = [
    `<option value=""${plugin === "" ? " selected" : ""}>（默认身份）</option>`,
    pluginMissing ? `<option value="${escapeHtml(plugin)}" selected>${escapeHtml(plugin)}（未定义，请重选）</option>` : "",
    ...pluginList.map(p => `<option value="${escapeHtml(p)}"${p === plugin ? " selected" : ""}>${escapeHtml(p)}</option>`)
  ].filter(Boolean).join("");
  const customPrompt = String(dot.custom_prompt || "");
  const summary = String(dot.merged_routing_summary || "");
  const routes = Array.isArray(dot.project_map) ? dot.project_map : [];
  const bound = dot.status === "bound";
  const masterState = dotMasterStateView(dot);
  const avatar = renderAvatar("agent", name, 44, { decorative: true });
  const channel = dot.channel?.platform ? `${dot.channel.platform}:${dot.channel.chat_id || ""}` : "";
  const dotID = escapeHtml(String(dot.id));
  return `<div class="dot-ops-card" data-dot-ops-for="${dotID}">
    <header class="dot-ops-hero">
      <div class="dot-ops-hero-id">
        <span class="dot-ops-hero-avatar">${avatar}</span>
        <div class="dot-ops-hero-meta">
          <h2>${escapeHtml(name)}</h2>
          <div class="dot-ops-hero-badges">
            <span class="chip${pluginMissing ? " is-warn" : ""}">${icon("plugin", 12)}<span>${escapeHtml(plugin || "（未绑定身份包）")}</span></span>
            <span class="chip ${bound ? "is-on" : ""}">${icon("dot", 10)}<span>${escapeHtml(bound ? "工作台就绪" : "待开启")}</span></span>
            ${masterState ? `<span class="chip">${escapeHtml(masterState)}</span>` : ""}
          </div>
        </div>
      </div>
      <div class="dot-ops-hero-actions">
        <button class="dot-btn is-primary" type="button" data-dot-action="open" data-dot-id="${dotID}">${icon("message", 14)}<span>发消息</span></button>
        <button class="dot-btn" type="button" data-dot-action="${bound ? "stop" : "start"}" data-dot-id="${dotID}">${icon(bound ? "stop" : "play", 14)}<span>${escapeHtml(bound ? "停止" : "启动")}</span></button>
        <button class="dot-btn is-danger" type="button" data-dot-action="delete" data-dot-id="${dotID}">${icon("trash", 14)}<span>删除</span></button>
        <button class="icon-button subtle" type="button" data-dot-ops-close title="返回会话" aria-label="返回会话">${icon("close", 14)}</button>
      </div>
    </header>

    <div class="dot-ops-grid">
      <section class="dot-ops-col">
        <div class="dot-ops-col-head">
          <span class="dot-ops-icon" aria-hidden="true">${icon("user", 15)}</span>
          <strong>身份与口吻</strong>
        </div>

        <label class="dot-settings-field">
          <span class="dot-field-label">${icon("plugin", 13)}<span>身份包</span></span>
          <select id="dot-ops-plugin-select" aria-label="身份包">${pluginOptions}</select>
        </label>

        <label class="dot-settings-field">
          <span class="dot-field-head">
            <span class="dot-field-label">${icon("edit", 13)}<span>自定义提示词</span></span>
            <button type="button" class="dot-pill-btn dot-optimize-prompt" data-optimize-prompt="dot_system">${icon("pen-line", 13)}<span>优化提示词</span></button>
          </span>
          <textarea id="dot-custom-prompt-input" data-dot-custom-prompt rows="6" placeholder="追加个性化口径（可空）">${escapeHtml(customPrompt)}</textarea>
        </label>

        <label class="dot-settings-field">
          <span class="dot-field-label">${icon("branch", 13)}<span>合并路由说明</span></span>
          <textarea id="dot-routing-summary-input" rows="4" placeholder="职责边界与统筹口径（可空）">${escapeHtml(summary)}</textarea>
        </label>
      </section>

      <div class="dot-ops-splitter" role="separator" aria-orientation="vertical" aria-label="拖拽调整左右栏宽度" title="拖拽调整宽度，双击恢复默认" tabindex="0" data-dot-ops-splitter></div>

      <section class="dot-ops-col">
        ${renderDotWorkspacePickerSection(routes, workspaces)}

        <div class="dot-ops-divider"></div>

        <div class="dot-ops-col-head">
          <span class="dot-ops-icon" aria-hidden="true">${icon("globe", 15)}</span>
          <strong>外部渠道</strong>
        </div>
        <div class="dot-ops-channel">
          <label class="dot-inline-field"><span>平台</span><input class="dot-bind-platform" type="text" placeholder="telegram" aria-label="平台" value="${escapeHtml(String(dot.channel?.platform || "telegram"))}" /></label>
          <label class="dot-inline-field"><span>Chat ID</span><input class="dot-bind-chat" type="text" placeholder="chat id" aria-label="chat id" value="${escapeHtml(String(dot.channel?.chat_id || ""))}" /></label>
          <label class="dot-inline-field dot-inline-field-wide"><span>备注</span><input class="dot-bind-title" type="text" placeholder="值班群（可空）" aria-label="备注" value="${escapeHtml(String(dot.channel?.title || ""))}" /></label>
          <div class="dot-channel-actions">
            <span class="dot-ops-hint muted">${icon("link", 12)}<span>${channel ? escapeHtml(channel) : "未绑定"}</span></span>
            <button class="dot-btn dot-bind-submit" type="button" data-dot-ops-bind="${dotID}">${icon("link", 13)}<span>保存绑定</span></button>
          </div>
        </div>
      </section>
    </div>

    <footer class="dot-ops-footer">
      <button type="button" class="dot-btn is-primary dot-ops-save" data-dot-ops-save="${dotID}">${icon("check", 14)}<span>保存运维设定</span></button>
    </footer>
  </div>`;
}

// renderDotCreateStage 渲染中栏宽敞的「新建 Dot」表单（身份包下拉直选 + 批量文件夹管辖）。
export function renderDotCreateStage(plugins = [], workspaces = []) {
  const pluginList = Array.isArray(plugins) ? plugins.map(p => String(typeof p === "string" ? p : (p?.name || ""))).filter(Boolean) : [];
  const pluginOptions = [
    `<option value="">（默认身份）</option>`,
    ...pluginList.map(p => `<option value="${escapeHtml(p)}">${escapeHtml(p)}</option>`)
  ].join("");
  return `<div class="dot-ops-card dot-stage-form-card" id="dot-create-form">
    <header class="dot-ops-hero">
      <div class="dot-ops-hero-id">
        <span class="dot-ops-empty-icon" aria-hidden="true">${icon("user", 22)}</span>
        <div class="dot-ops-hero-meta">
          <h2>新建 Dot</h2>
        </div>
      </div>
      <div class="dot-ops-hero-actions">
        <button id="dot-create-cancel" class="icon-button subtle" type="button" title="关闭" aria-label="取消新建">${icon("close", 14)}</button>
      </div>
    </header>
    <div class="dot-ops-grid">
      <section class="dot-ops-col">
        <div class="dot-ops-col-head">
          <span class="dot-ops-icon" aria-hidden="true">${icon("user", 15)}</span>
          <strong>基本身份</strong>
        </div>
        <div class="dot-stage-form-grid">
          <label class="dot-inline-field">
            <span class="dot-field-label">${icon("user", 12)}<span>名字（必填）</span></span>
            <input id="dot-create-name" type="text" placeholder="atlas" aria-label="Dot 名字" autocomplete="off" />
          </label>
          <label class="dot-inline-field">
            <span class="dot-field-label">${icon("plugin", 12)}<span>身份包（可选）</span></span>
            <select id="dot-create-plugin" aria-label="身份包">${pluginOptions}</select>
          </label>
        </div>
      </section>
      <div class="dot-ops-splitter" role="separator" aria-orientation="vertical" aria-label="拖拽调整左右栏宽度" title="拖拽调整宽度，双击恢复默认" tabindex="0" data-dot-ops-splitter></div>
      <section class="dot-ops-col">
        ${renderDotWorkspacePickerSection([], workspaces)}
      </section>
    </div>
    <footer class="dot-ops-footer">
      <div class="dot-ops-hero-actions">
        <button id="dot-create-cancel" type="button" class="dot-btn" data-dot-create-cancel>取消</button>
        <button id="dot-create-submit" type="button" class="dot-btn is-primary">${icon("check", 14)}<span>创建</span></button>
      </div>
    </footer>
  </div>`;
}

// renderContactsGroupList 渲染通讯录「群聊（默认收起）」内的常驻项目群聊列表。
export function renderContactsGroupList(groups = []) {
  const list = Array.isArray(groups) ? groups : [];
  if (!list.length) {
    return `<div class="contacts-empty muted">暂无常驻群聊（在会话页点右上角「+」发起群聊）</div>`;
  }
  return list.map(session => {
    const sid = escapeHtml(String(session?.session_id || ""));
    const title = String(session?.title || "").trim() || "未命名群聊";
    const members = Array.isArray(session?.members) ? session.members : [];
    const avatar = members.length > 1
      ? `<span class="dot-group-avatar-grid">${members.slice(0, 4).map(id => renderAvatar("agent", String(id), 14, { decorative: true })).join("")}</span>`
      : `<span class="dot-window-avatar">${renderAvatar("agent", title, 30, { decorative: true })}</span>`;
    return `<button class="contacts-group-row" type="button" data-contact-group="${sid}" title="${sid}">
      ${avatar}
      <span class="contacts-group-main">
        <span class="contacts-group-title">${escapeHtml(title)}</span>
        <span class="contacts-group-sub muted">${members.length || 1} 位 Dot 成员</span>
      </span>
    </button>`;
  }).join("");
}

// renderDotChatContextMenu 渲染微信风格的会话右键菜单（置顶 / 拉人 / 退群 / 解散 / 不显示）。
export function renderDotChatContextMenu(session, { isPinned = false, isOwner = false } = {}) {
  const sid = escapeHtml(String(session?.session_id || ""));
  const isGroup = String(session?.kind || "") === "group";
  const items = [
    `<button class="wechat-menu-item" type="button" role="menuitem" data-ctx-action="pin" data-chat-session="${sid}">
      ${icon("star", 13)}<span>${isPinned ? "取消置顶" : "置顶"}</span>
    </button>`
  ];
  if (isGroup) {
    items.push(`<div class="wechat-menu-sep"></div>`);
    items.push(`<button class="wechat-menu-item" type="button" role="menuitem" data-chat-action="invite" data-chat-session="${sid}">
      ${icon("plus", 13)}<span>拉 Dot 入群</span>
    </button>`);
    items.push(`<button class="wechat-menu-item" type="button" role="menuitem" data-chat-action="leave" data-chat-session="${sid}">
      ${icon("recall", 13)}<span>退出群聊</span>
    </button>`);
    items.push(`<button class="wechat-menu-item is-danger${isOwner ? "" : " is-disabled"}" type="button" role="menuitem" data-chat-action="delete" data-chat-session="${sid}"${isOwner ? "" : " disabled"} title="${isOwner ? "解散群聊" : "仅群主（Owner）可解散群聊"}">
      ${icon("trash", 13)}<span>解散群聊</span>
    </button>`);
  }
  items.push(`<div class="wechat-menu-sep"></div>`);
  items.push(`<button class="wechat-menu-item" type="button" role="menuitem" data-ctx-action="hide" data-chat-session="${sid}">
    ${icon("close", 13)}<span>不显示</span>
  </button>`);
  return items.join("");
}

// DOT_CHAT_KIND_GROUPS 是会话列表的分组顺序与展示名（词表搬运，不新增判据）。
const DOT_CHAT_KIND_GROUPS = [
  ["direct", "私聊"],
  ["group", "项目群聊"],
  ["dot_a2a", "传唤"]
];

// renderDotChatCreateForm 渲染中栏「发起项目群聊 / 新建会话」表单（宽敞卡片布局）。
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
      return `<label class="dot-chat-member-check"><input type="checkbox" name="member_dot_ids" value="${escapeHtml(String(d.id))}"${checked} /><span>${escapeHtml(String(d.name || d.id))}</span></label>`;
    }).join("")}</div>
  </div>
  <label class="dot-chat-form-field"><span>统筹 Coordinator Dot（可选）</span>
    <select name="coordinator_dot_id"><option value="">（不指定）</option>${list.map(d => `<option value="${escapeHtml(String(d.id))}">${escapeHtml(String(d.name || d.id))}</option>`).join("")}</select>
  </label>` : "";
  return `<form class="dot-chat-create-form dot-ops-card" data-chat-create-kind="${escapeHtml(resolvedKind)}">
    <header class="dot-ops-hero">
      <div class="dot-ops-hero-id">
        <span class="dot-ops-empty-icon" aria-hidden="true">${icon("team", 22)}</span>
        <div class="dot-ops-hero-meta">
          <h2 class="dot-chat-form-title">${resolvedKind === "group" ? "发起项目群聊" : "新建私聊"}</h2>
        </div>
      </div>
      <button type="button" class="icon-button subtle" data-dot-chat-create-cancel aria-label="取消">${icon("close", 14)}</button>
    </header>
    <div class="dot-stage-form-body">
      <div class="dot-stage-form-grid">
        <label class="dot-chat-form-field"><span class="dot-field-label">${icon("user", 12)}<span>群主 / Owner Dot</span></span>
          <select name="owner_dot_id">${ownerOptions}</select>
        </label>
        <label class="dot-chat-form-field"><span class="dot-field-label">${icon("message", 12)}<span>群名称</span></span>
          <input type="text" name="title" placeholder="${resolvedKind === "group" ? "登录联调群" : "日常沟通"}" />
        </label>
      </div>
      ${memberChecks}
    </div>
    <footer class="dot-ops-footer">
      <div class="dot-chat-form-actions">
        <button type="button" class="dot-btn" data-dot-chat-create-cancel>取消</button>
        <button type="submit" class="dot-btn is-primary" data-dot-chat-create-submit>${icon("check", 14)}<span>创建</span></button>
      </div>
    </footer>
  </form>`;
}

// renderDotWindowList 渲染「会话」：微信式聊天窗口列表，支持置顶、搜索过滤、
// 隐藏过滤、1:1 私聊与 m:n 群聊，以及右键菜单属性（data-chat-kind / data-chat-owner）。
export function renderDotWindowList(dot, sessions = [], options = "") {
  const opts = typeof options === "string" ? { activeSessionID: options } : (options || {});
  const activeSessionID = String(opts.activeSessionID || "");
  const pinnedIDs = opts.pinnedIDs instanceof Set ? opts.pinnedIDs : new Set(Array.isArray(opts.pinnedIDs) ? opts.pinnedIDs : []);
  const hiddenIDs = opts.hiddenIDs instanceof Set ? opts.hiddenIDs : new Set(Array.isArray(opts.hiddenIDs) ? opts.hiddenIDs : []);
  const query = String(opts.query || "").trim().toLowerCase();
  const dotMap = new Map();
  for (const d of Array.isArray(opts.dots) ? opts.dots : []) {
    if (d?.id) dotMap.set(String(d.id), d);
  }
  if (dot?.id && !dotMap.has(String(dot.id))) dotMap.set(String(dot.id), dot);

  const rawList = Array.isArray(sessions) ? sessions : [];
  if (!dot?.id && !rawList.length) return `<div class="dot-windows-empty muted">（选中一个 Dot 后显示它的会话）</div>`;

  // 搜索时忽略隐藏表，方便用户找回「不显示」的会话。
  const visible = rawList.filter(session => {
    const sid = String(session?.session_id || "");
    if (!sid) return false;
    if (!query && hiddenIDs.has(sid)) return false;
    if (!query) return true;
    const owner = dotMap.get(String(session?.owner_dot_id || ""));
    const hay = `${session?.title || ""} ${owner?.name || ""} ${session?.owner_dot_id || ""} ${(session?.members || []).join(" ")}`.toLowerCase();
    return hay.includes(query);
  });

  if (!visible.length) {
    return query
      ? `<div class="dot-windows-empty muted">没有匹配「${escapeHtml(query)}」的会话</div>`
      : `<div class="dot-windows-empty muted">还没有会话（点右上角「+」发起群聊，或在「联系人」添加 Dot）</div>`;
  }

  const renderRow = (session, fallbackLabel) => {
    const kind = String(session?.kind || "direct");
    const ownerDot = dotMap.get(String(session?.owner_dot_id || "")) || dot;
    const ownerName = String(ownerDot?.name || session?.owner_dot_id || "");
    const title = String(session?.title || "").trim() || (kind === "direct" && ownerName && opts.unified ? ownerName : fallbackLabel);
    const memberList = Array.isArray(session?.members) ? session.members : [];
    const members = memberList.slice(0, 5)
      .map(id => renderAvatar("agent", String(id), 16, { decorative: true })).join("");
    const unread = Number(session?.unread_count || 0);
    const sid = String(session?.session_id || "");
    const escSid = escapeHtml(sid);
    const isGroup = kind === "group";
    const isPinned = pinnedIDs.has(sid);
    const isOwner = dot?.id ? String(session?.owner_dot_id || "") === String(dot.id) : true;
    const isActive = activeSessionID && sid === activeSessionID;
    const leadAvatar = isGroup && memberList.length > 1
      ? `<span class="dot-group-avatar-grid">${memberList.slice(0, 4).map(id => renderAvatar("agent", String(id), 14, { decorative: true })).join("")}</span>`
      : `<span class="dot-window-avatar">${renderAvatar("agent", ownerName || title || sid, 34, { decorative: true })}</span>`;
    const subtitle = isGroup
      ? `${memberList.length || 1} 位 Dot 成员${isOwner ? " · 群主" : ""}`
      : (kind === "dot_a2a" ? "Dot 间传唤会话" : (ownerDot?.plugin ? `1:1 私聊 · ${ownerDot.plugin}` : "1:1 私聊"));
    const actions = isGroup ? `<div class="dot-window-actions">
      <button type="button" class="dot-pill-btn is-xs" data-chat-action="invite" data-chat-session="${escSid}" title="拉 Dot 入群">+ 拉人</button>
      <button type="button" class="dot-pill-btn is-xs" data-chat-action="leave" data-chat-session="${escSid}" title="退出群聊">退群</button>
      <button type="button" class="dot-pill-btn is-xs${isOwner ? "" : " is-disabled"}" data-chat-action="delete" data-chat-session="${escSid}"${isOwner ? "" : " disabled"} title="${isOwner ? "解散群聊" : "仅群主（Owner）可解散群聊"}">解散</button>
    </div>` : "";
    return `<div class="dot-window-item${isActive ? " is-active" : ""}${isPinned ? " is-pinned" : ""}" data-chat-session="${escSid}" data-chat-kind="${escapeHtml(kind)}" data-chat-owner="${escapeHtml(String(session?.owner_dot_id || ""))}">
      <button class="dot-window-row" type="button" data-dot-window="${escSid}" data-dot-owner-id="${escapeHtml(String(session?.owner_dot_id || ""))}" title="${escSid}">
        ${leadAvatar}
        <span class="dot-window-body">
          <span class="dot-window-head">
            <span class="dot-window-title">${escapeHtml(title)}</span>
            ${isPinned ? `<span class="dot-pin-mark" title="已置顶">${icon("star", 11)}</span>` : ""}
            ${unread ? `<span class="dot-dispatch-unread">未读 ${unread}</span>` : ""}
          </span>
          <span class="dot-window-meta">
            <span class="dot-window-sub muted">${escapeHtml(subtitle)}</span>
            ${members ? `<span class="dot-chat-members">${members}</span>` : ""}
          </span>
        </span>
      </button>
      ${actions}
    </div>`;
  };

  // 微信式统一列表模式（opts.unified = true）：置顶排最上，其余私聊+群聊+传唤自然顺序展示。
  if (opts.unified) {
    const pinned = visible.filter(s => pinnedIDs.has(String(s?.session_id || "")));
    const regular = visible.filter(s => !pinnedIDs.has(String(s?.session_id || "")));
    const parts = [];
    if (pinned.length) {
      parts.push(`<div class="dot-window-group is-pinned-group">${pinned.map(s => renderRow(s, CHAT_KIND_LABELS[s.kind] || "会话")).join("")}</div>`);
    }
    if (regular.length) {
      parts.push(`<div class="dot-window-group">${regular.map(s => renderRow(s, CHAT_KIND_LABELS[s.kind] || "会话")).join("")}</div>`);
    }
    return `<div class="dot-window-groups" data-dot-windows-for="${escapeHtml(String(dot?.id || "all"))}">${parts.join("")}</div>`;
  }

  // 默认分组模式（保留既有三组私聊/项目群聊/传唤口径与测试兼容）。
  const groups = DOT_CHAT_KIND_GROUPS.map(([kind, label]) => {
    const items = visible.filter(session => String(session?.kind || "") === kind);
    if (!items.length) return "";
    const sorted = [
      ...items.filter(s => pinnedIDs.has(String(s?.session_id || ""))),
      ...items.filter(s => !pinnedIDs.has(String(s?.session_id || "")))
    ];
    return `<div class="dot-window-group"><div class="dot-window-group-title"><span>${escapeHtml(label)}</span><span class="badge">${sorted.length}</span></div>${sorted.map(s => renderRow(s, label)).join("")}</div>`;
  }).join("");
  return `<div class="dot-window-groups" data-dot-windows-for="${escapeHtml(String(dot?.id || ""))}">${groups}</div>`;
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
export function renderDotDispatchList(records = [], { emptyText = "（暂无派发单）", workspaceNames = {} } = {}) {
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
      const workspace = dotWorkspaceLabel(worker, workspaceNames);
      return `<span class="dot-worker-chip-wrap"><button type="button" class="dot-worker-chip is-${escapeHtml(String(worker?.status || ""))}"
        data-jump-worker="${workerSession}"
        data-jump-key-session="${keySession}"
        data-jump-summary="${escapeHtml(summary)}"
        title="${escapeHtml(workerTitle(worker, workspaceNames))}">
        <span class="dot-worker-role">${escapeHtml(dotWorkerRoleLabel(worker?.role_id))}</span>
        ${workspace ? `<span class="dot-worker-project">${escapeHtml(workspace)}</span>` : ""}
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
export function renderDotWorkerPointers(records = [], pointers = [], { workspaceNames = {} } = {}) {
  const rows = [];
  for (const record of Array.isArray(records) ? records : []) {
    const summary = String(record?.instruction_summary || "").trim();
    for (const worker of record?.workers || []) {
      const status = String(worker?.status || "");
      const label = WORKER_STATE_LABELS[status] || status;
      const workspace = dotWorkspaceLabel(worker, workspaceNames) || "工作区";
      rows.push(`<button class="dot-worker-row" type="button"
        data-jump-worker="${escapeHtml(String(worker?.worker_session_id || ""))}"
        data-jump-key-session="${escapeHtml(String(record?.key_session_id || ""))}"
        data-jump-summary="${escapeHtml(summary)}"
        title="${escapeHtml(workerTitle(worker, workspaceNames))}">
        <span class="dot-worker-role">${escapeHtml(dotWorkerRoleLabel(worker?.role_id))}</span>
        <span class="dot-worker-project">${escapeHtml(workspace)}</span>
        <span class="dot-worker-state is-${escapeHtml(status)}">${escapeHtml(label)}</span>
        ${worker?.delivery_read_state === "unread" ? `<span class="dot-worker-unread" title="有新交付"></span>` : ""}
      </button>`);
    }
  }
  const pointerRows = (Array.isArray(pointers) ? pointers : [])
    .filter(pointer => pointer?.session_id)
    .map(pointer => `<button class="dot-worker-row" type="button"
        data-jump-session="${escapeHtml(String(pointer.session_id))}"
        title="${escapeHtml([pointer.role, pointer.state].filter(Boolean).join(" · ") || "受管指针")}">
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
