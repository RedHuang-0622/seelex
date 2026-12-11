import { escapeHtml, icon } from "./components.js";
import { invokeBridge } from "./bridge-api.js";
import { activeGoalFrame, renderGoalPanel } from "./goal-board-view.js";
import { renderWorkbenchSummary } from "./workbench-summary.js";
import { renderToolRecordBoard, TOOL_RECORD_CSS } from "./tool-record-board.js";
import { TEAM_BOARD_CSS, formatEventTime, parseTeamPageRef, renderTeamBoard, teamEventStamp } from "./team-board-view.js";
import { workItemStatusLabel, workTableView } from "./work-table.js";

// page-workbench.js — 右栏「工作台」页（R3：目标 / 任务 / 工具记录 / 团队观察 / 打点表）。
//
// 生态位：right-pages.js 的注册表按页面 id 找到本模块的 mount，把页面内容区（一个空
// section）交给它。契约见 docs/2026-12-11-right-pages-refactor/plan.md §4（R3）：
//
//   mount(host, ports = { invoke: invokeBridge }) → { update(model), destroy() }
//
//   · update(model) 收到 app.js 推进来的**同一份**快照（model = { snapshot }）。
//     页面不订阅 seelex:event、不轮询 Snapshot 复制主循环，也不持有第二份快照状态。
//   · destroy() 之后迟到的端口结果不得再写回 DOM（页面关闭即停）。
//   · import 期不访问 window / document；DOM 只在 mount 后使用。
//
// 复用纪律（本页**只搬运**，不重算任何判据）：
//   · 目标：goal-board-view.js 的 renderGoalPanel（面板与标签同属 goal 状态机）；
//     暂停 / 继续按钮由本页自己接线（app.js 的委托只挂在旧 #goal-view 上）。
//   · 任务 / 作业行：workbench-summary.js 的 renderWorkbenchSummary（与旧摘要同一份
//     workTableView 投影、同一份去重与会话收窄）。
//   · 工具记录：tool-record-board.js 的 renderToolRecordBoard / TOOL_RECORD_CSS；
//     数据来自端口 ToolRecordBoard（不进快照）。
//   · 团队观察：team-board-view.js 的 renderTeamBoard；runtime.teamwork_board 的字段
//     形状**结构满足**它的入参（TeamworkBoardView 自带 team_id/version/members/
//     milestones/work_items/jobs/events），因此直接传 board，不另写一份搬运投影。
//     唯一消费侧的加工是审计行的 at（契约把 unix 秒的时间格式化留给消费方）。
//   · 打点表：数据只取快照已有的 runtime.work_table[].trace（at / operation / evidence）
//     + 行归属（assignee / role）。快照没有"操作者/说明"之外的第二来源，本页不自造字段。

// PAGE_CSS 是本页自己的布局（只吃 styles.css 的语义 token）。页面段样式归
// styles.css，本批次不得改 God 文件，因此与 tool-record-board.js / team-board-view.js
// 同一条既有做法：模块自带 CSS 常量，注入一次（同 id 已存在则复用）。
const PAGE_CSS = `
.page-workbench { display: grid; gap: 14px; align-content: start; min-width: 0; padding: 14px; }
.page-workbench > [data-wb="tasks"] { display: grid; gap: 14px; min-width: 0; }
`;

// WORKBENCH_DETAIL_EVENT 是「工作台页下钻 → 既有详情弹窗」的**唯一**通道。
// 事件名只有这一份：本模块分发，app.js 导入同一个常量注册监听（与 page-files.js
// 的 OPEN_FILE_PREVIEW_EVENT 同一手法）。页面不 import app.js、不自己调弹窗函数。
export const WORKBENCH_DETAIL_EVENT = "seelex:workbench-detail-open";

const STYLE_IDS = ["workbench-page-styles", "tool-record-styles", "team-board-styles"];

function injectStyles(doc) {
  const head = doc?.head;
  if (!head || typeof doc.createElement !== "function") return;
  const existing = typeof doc.getElementById === "function" ? id => doc.getElementById(id) : () => null;
  const sheets = [
    ["workbench-page-styles", PAGE_CSS],
    // 与 app.js 的 ensureTeamBoardStyles / 工具记录样式注入同 id：旧面板还在时只注入一份。
    ["tool-record-styles", TOOL_RECORD_CSS],
    ["team-board-styles", TEAM_BOARD_CSS]
  ];
  for (const [id, css] of sheets) {
    if (existing(id)) continue;
    const style = doc.createElement("style");
    style.id = id;
    style.textContent = css;
    head.appendChild(style);
  }
}

// 页内错误行：暂停 / 继续失败的**唯一可见出口**（不依赖 window，也不弹应用级 toast）。
function showError(errorLine, error) {
  if (!errorLine) return;
  const message = String(error?.message || error || "").trim() || "未知错误";
  errorLine.textContent = `操作失败：${message}`;
  errorLine.hidden = false;
}

function clearError(errorLine) {
  if (!errorLine) return;
  errorLine.textContent = "";
  errorLine.hidden = true;
}

// sectionHeadHtml 是页内各分区的统一抬头（图标 + 标题 + 可选计数），复用
// workbench-block-head 的既有排版语言，不新造一套标题样式。
function sectionHeadHtml(iconName, title, countText = "") {
  const count = countText
    ? `<span class="workbench-block-count">${escapeHtml(countText)}</span>`
    : "";
  return `<div class="workbench-block-head"><div class="workbench-block-title"><span class="workbench-block-icon" aria-hidden="true">${icon(iconName, 14)}</span><h3>${escapeHtml(title)}</h3></div>${count}</div>`;
}

// goalHtml 渲染「目标」分区：判据只有一处（goal-board-view 的 activeGoalFrame），
// 本页不另写"目标在不在跑"的第二次判断。
function goalHtml(snapshot) {
  const governance = snapshot?.runtime?.goal_governance || null;
  const live = governance && activeGoalFrame(governance) ? governance : null;
  const activeSkills = Array.isArray(snapshot?.runtime?.active_skills) ? snapshot.runtime.active_skills : [];
  const panel = renderGoalPanel({ governance: live, activeSkills });
  // 目标结束 = 整块正文退场（与旧面板同口径），只留一行说明，不留空壳。
  const body = panel.hidden
    ? '<p class="team-caption" data-wb-goal-empty>当前没有进行中的目标</p>'
    : `<div data-wb-goal-body>${panel.html}</div>`;
  return `${sectionHeadHtml("board", "目标")}${body}`;
}

// tasksHtml 渲染「任务 / 作业行」：Todo 与后台 Task 两种读法都来自同一份
// workTableView 投影（renderWorkbenchSummary 内部统一归一化 + 去重 + 会话收窄）。
function tasksHtml(snapshot) {
  const rows = snapshot?.runtime?.work_table;
  const viewSessionID = String(snapshot?.session?.id || "");
  return `${sectionHeadHtml("task-done", "任务")}<div class="workbench-summary" data-wb-tasks-body>${renderWorkbenchSummary(rows, { viewSessionID })}</div>`;
}

// teamBoardView 把快照里的只读投影结构满足成 renderTeamBoard 的入参。
//
// 为什么不像 app.js 那样逐字段重搬一遍：TeamworkBoardView 与渲染件要的 plan/jobs
// 字段同名同形（结构满足优先于适配层，AGENTS §8.1），逐字段复制只会多一份会漂移的
// 投影。唯一需要消费侧加工的是 events[].at：契约（dto.TeamworkEventView）写明
// "时间格式化留给消费方"，渲染件只认 "YYYY-MM-DDTHH:MM"。
function teamBoardView(board) {
  if (!board || typeof board !== "object") return null;
  return {
    plan: board,
    jobs: Array.isArray(board.jobs) ? board.jobs : [],
    events: Array.isArray(board.events)
      ? board.events.map(event => ({ ...event, at: teamEventStamp(event?.at) }))
      : [],
    maxMembers: Number(board.max_members) || 0,
    maxJobs: Number(board.max_jobs) || 0,
    stale: board.stale === true,
    recovered: board.recovered === true
  };
}

// teamHtml 渲染「团队观察」：没有计划（或计划里没有里程碑与工作项）→ 整块退场，
// 与旧看板同一口径（没有就是没有了，不留空壳）。
function teamHtml(snapshot) {
  const board = teamBoardView(snapshot?.runtime?.teamwork_board || null);
  if (!board) return "";
  const html = renderTeamBoard(board);
  if (!html) return "";
  return `${sectionHeadHtml("group", "团队观察")}<div data-wb-team-body>${html}</div>`;
}

// tracePoints 是打点表的**唯一**行投影：时间 / 事件 / 操作者 / 说明 四列如实映射
// runtime.work_table 的既有字段，不合成任何第二来源。
//
//   时间   = trace[].at（RFC3339，取 HH:MM，与团队审计同一格式）
//   事件   = trace[].operation（后端写 node.lifecycle / task_check_node / tool 名等）
//   操作者 = 行归属 assignee（main:<id> / subagent:<id> / role:<id>），缺失退 role
//   说明   = trace[].evidence（后端已截断的证据文本）
function tracePoints(snapshot) {
  const points = [];
  for (const row of workTableView(snapshot?.runtime?.work_table)) {
    const actor = String(row.assignee || row.role || "").trim() || "—";
    for (const point of row.trace || []) {
      points.push({
        id: row.id,
        time: formatEventTime(point.at),
        event: String(point.operation || "").trim() || workItemStatusLabel(point.status),
        actor,
        detail: String(point.evidence || "").trim() || "—"
      });
    }
  }
  return points;
}

function traceHtml(snapshot) {
  const points = tracePoints(snapshot);
  const head = "<thead><tr>"
    + '<th scope="col" data-wb-trace-col="time">时间</th>'
    + '<th scope="col" data-wb-trace-col="event">事件</th>'
    + '<th scope="col" data-wb-trace-col="actor">操作者</th>'
    + '<th scope="col" data-wb-trace-col="detail">说明</th>'
    + "</tr></thead>";
  const body = points.length
    ? `<tbody>${points.map(point => `<tr data-wb-trace-row data-wb-trace-id="${escapeHtml(point.id)}">
        <td data-wb-trace-col="time">${escapeHtml(point.time)}</td>
        <td data-wb-trace-col="event">${escapeHtml(point.event)}</td>
        <td data-wb-trace-col="actor">${escapeHtml(point.actor)}</td>
        <td data-wb-trace-col="detail">${escapeHtml(point.detail)}</td>
      </tr>`).join("")}</tbody>`
    : '<tbody><tr><td colspan="4"><p class="team-caption" data-wb-trace-empty>还没有打点</p></td></tr></tbody>';
  return `${sectionHeadHtml("timeline", "打点表", points.length ? String(points.length) : "")}<table class="team-table" data-wb-trace-table aria-label="打点表">${head}${body}</table>`;
}

export function mount(host, ports = { invoke: invokeBridge }) {
  const invoke = typeof ports?.invoke === "function" ? ports.invoke : invokeBridge;
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!host || !doc) {
    return { update() {}, destroy() {} };
  }
  injectStyles(doc);

  const root = doc.createElement("div");
  root.className = "page-workbench";
  root.dataset.wbPage = "workbench";

  const goalHost = doc.createElement("section");
  goalHost.dataset.wb = "goal";
  // 错误行紧跟目标分区：暂停 / 继续就在这里发生，反馈也在同一视线内。
  const errorLine = doc.createElement("p");
  errorLine.className = "team-caption";
  errorLine.dataset.wb = "error";
  errorLine.setAttribute("role", "alert");
  errorLine.hidden = true;
  const tasksHost = doc.createElement("section");
  tasksHost.dataset.wb = "tasks";
  const toolsHost = doc.createElement("section");
  toolsHost.dataset.wb = "tools";
  const teamHost = doc.createElement("section");
  teamHost.dataset.wb = "team";
  const traceHost = doc.createElement("section");
  traceHost.dataset.wb = "trace";
  for (const node of [goalHost, errorLine, tasksHost, toolsHost, teamHost, traceHost]) {
    root.appendChild(node);
  }
  host.appendChild(root);

  let destroyed = false;
  let model = null;
  // toolBoard / selectedTool 是端口读数与本页的纯 UI 态（选中哪根柱子），不是快照状态。
  let toolBoard = null;
  let selectedTool = "";

  function paintTools() {
    const enabled = Boolean(toolBoard?.enabled);
    const total = Number(toolBoard?.total) || 0;
    // 计数关着且没有历史读数 → 整块退场（关就是关，不留空壳）——与旧面板同口径。
    if (!toolBoard || (!enabled && total === 0)) {
      toolsHost.hidden = true;
      toolsHost.innerHTML = "";
      return;
    }
    toolsHost.hidden = false;
    toolsHost.innerHTML = `${sectionHeadHtml("terminal", "工具记录", String(total))}<div data-wb-tools-body>${renderToolRecordBoard(toolBoard, { selectedTool })}</div>`;
  }

  function paint() {
    const snapshot = model?.snapshot || null;
    goalHost.innerHTML = goalHtml(snapshot);
    tasksHost.innerHTML = tasksHtml(snapshot);
    paintTools();
    const team = teamHtml(snapshot);
    teamHost.hidden = !team;
    teamHost.innerHTML = team;
    traceHost.innerHTML = traceHtml(snapshot);
  }

  // update 是页面数据的**唯一**推进口：只认 app.js 推进来的同一份 model。
  function update(next) {
    if (destroyed) return;
    model = next || null;
    paint();
  }

  // loadToolBoard 只在 mount 与用户动作之后拉取：它是会话级只读读数，不进快照；
  // 页面不在渲染循环里轮询它（不复制主循环）。
  async function loadToolBoard() {
    try {
      const board = await invoke("ToolRecordBoard");
      if (destroyed) return;
      toolBoard = board || null;
      if (selectedTool && !(toolBoard?.tools || []).some(row => row.tool === selectedTool)) {
        selectedTool = "";
      }
      paintTools();
    } catch {
      // 只读读数拿不到 ≠ 用户做错了什么：保持现状，不弹错误（旧面板同口径）。
    }
  }

  // pullSnapshot 是"写位之后重拉一次快照"的唯一口：返回的 snapshot 走同一个 update
  // 渲染，页面不自己改按钮可点性（那是后端投影的事）。
  async function pullSnapshot() {
    const snapshot = await invoke("Snapshot");
    if (!destroyed) update({ snapshot });
  }

  async function runGoalAction(method) {
    clearError(errorLine);
    try {
      await invoke(method);
      // 暂停 / 继续只写位：按钮可点性由后端投影（frame.continuation）决定，
      // 前端不自己改 disabled——自己改就是把合并规则抄了第二遍。
      await pullSnapshot();
    } catch (error) {
      showError(errorLine, error);
    }
  }

  async function submitWorkStatus(id, status) {
    clearError(errorLine);
    try {
      await invoke("UpdateWorkItemStatus", id, status);
      await pullSnapshot();
    } catch (error) {
      showError(errorLine, error);
    }
  }

  async function selectToolBar(bar) {
    const tool = String(bar?.dataset?.toolRecordTool ?? bar?.getAttribute?.("data-tool-record-tool") ?? "");
    selectedTool = selectedTool === tool ? "" : tool;
    paintTools();
  }

  // emitDetail 是「页面 → 既有详情弹窗」的**唯一**事件出口：页面只描述"要开什么"，
  // 打开哪个弹窗由 app.js 的唯一监听决定（页面不 import app.js、不调弹窗函数）。
  function emitDetail(detail) {
    if (typeof doc.dispatchEvent !== "function" || typeof CustomEvent !== "function") return;
    doc.dispatchEvent(new CustomEvent(WORKBENCH_DETAIL_EVENT, { detail }));
  }

  // paginateTeamQueue 是成员排 3×2 网格页脚 ‹ › 的**页内**翻页（旧看板同一份逻辑）：
  // 翻页不是下钻，因此不发事件。页号记在 section[data-team-queue] 的 data-page 上
  // （重渲后回第一页，渲染件保持无状态），滚动走原生 scroll-snap + is-current 标记
  // + 页码文本同步。
  function paginateTeamQueue(button) {
    const queue = button.closest?.("[data-team-queue]");
    const pages = queue?.querySelector?.(".team-roster-pages");
    if (!queue || !pages) return;
    const total = Number(pages.children?.length) || 0;
    if (total <= 0) return;
    const delta = Number(button.dataset?.teamQueueGoto || 0);
    const current = Math.min(Math.max(Number(queue.dataset.page || 0), 0), total - 1);
    const next = Math.min(Math.max(current + delta, 0), total - 1);
    queue.dataset.page = String(next);
    pages.scrollTo?.({ left: next * (Number(pages.clientWidth) || 0), behavior: "smooth" });
    for (const [index, page] of [...pages.children].entries()) {
      page.classList?.toggle?.("is-current", index === next);
    }
    const count = queue.querySelector?.("[data-team-queue-count]");
    if (count) count.textContent = `${next + 1}/${total}`;
  }

  // 事件委托挂在页面根上：目标暂停/继续、Todo 状态、工具记录柱子三处共用一次绑定。
  root.addEventListener("click", event => {
    const pause = event.target.closest?.("[data-goal-pause]");
    const resume = pause ? null : event.target.closest?.("[data-goal-continue]");
    if (pause || resume) {
      event.preventDefault?.();
      event.stopPropagation?.();
      runGoalAction(pause ? "GoalPause" : "GoalContinue");
      return;
    }
    const statusButton = event.target.closest?.("[data-workbench-status]");
    if (statusButton?.dataset.workbenchStatus) {
      event.preventDefault?.();
      submitWorkStatus(statusButton.dataset.workbenchStatus, statusButton.dataset.status || "doing");
      return;
    }
    const bar = event.target.closest?.("[data-tool-record-tool]");
    if (bar) {
      selectToolBar(bar);
      return;
    }
    // 团队观察 / 目标卡上的下钻钩子（旧看板的 bindTeamBoardActions 与 #goal-view
    // 委托随面板在 R9 删除，本批接回页面根）：渲染件写了钩子，这里不认领就是
    // **点不动的入口**（比没有入口更坏）。
    //
    // 成员排页脚 ‹ › 先认领：它是页内翻页，不进入下钻分支。
    const queueGoto = event.target.closest?.("[data-team-queue-goto]");
    if (queueGoto) {
      event.preventDefault?.();
      paginateTeamQueue(queueGoto);
      return;
    }
    if (event.target.closest?.("[data-goal-board-open]")) {
      event.preventDefault?.();
      emitDetail({ kind: "goal" });
      return;
    }
    const milestone = event.target.closest?.("[data-team-ms-open]");
    if (milestone?.dataset?.teamMsOpen) {
      event.preventDefault?.();
      emitDetail({ kind: "milestone", id: milestone.dataset.teamMsOpen });
      return;
    }
    // 工作项行 / 甘特格 / 活动目标 / 详情页内链共用同一个下钻钩子：ref → { kind, id }
    // 只认 team-board-view.js 的 parseTeamPageRef（"该看哪一页"没有第二份判据）。
    const pageOpen = event.target.closest?.("[data-team-page-open]");
    if (pageOpen?.dataset?.teamPageOpen) {
      const spec = parseTeamPageRef(pageOpen.dataset.teamPageOpen);
      if (spec) {
        event.preventDefault?.();
        emitDetail({ kind: spec.kind, id: spec.id });
      }
      return;
    }
    const member = event.target.closest?.("[data-team-member-open]");
    if (member?.dataset?.teamMemberOpen) {
      event.preventDefault?.();
      emitDetail({ kind: "teammate", id: member.dataset.teamMemberOpen });
      return;
    }
    // 「当前会话」chip：带角色名 + 会话号 + 当前工作项（app.js 的
    // openRoleSessionDetail 就是这三个入参，口径不在这里重写）。
    const role = event.target.closest?.("[data-team-role-open]");
    if (role?.dataset?.teamRoleOpen) {
      event.preventDefault?.();
      emitDetail({
        kind: "role",
        role: role.dataset.teamRoleOpen,
        session: role.dataset.teamRoleSession || "",
        item: role.dataset.teamItem || ""
      });
    }
  });

  // 柱子是 role=button + tabindex=0：回车 / 空格等价于点击。
  root.addEventListener("keydown", event => {
    if (event.key !== "Enter" && event.key !== " ") return;
    const bar = event.target.closest?.("[data-tool-record-tool]");
    if (!bar) return;
    event.preventDefault?.();
    selectToolBar(bar);
  });

  loadToolBoard();

  return {
    update,
    destroy() {
      destroyed = true;
      toolBoard = null;
      model = null;
    }
  };
}
