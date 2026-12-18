import { invokeBridge } from "./bridge-api.js";
import { activeGoalFrame, renderGoalPanel } from "./goal-board-view.js";
import { formatLiveElapsed, renderWorkbenchSummary } from "./workbench-summary.js";
import { renderToolRecordBoard, TOOL_RECORD_CSS } from "./tool-record-board.js";
import { ensurePageStyles } from "./page-factory.js";
import { sectionHeadHtml } from "./section-head.js";

// page-workbench.js — 右栏「工作台」页（R3：目标 / 任务 / 工具记录）。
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
//   · 分区抬头：section-head.js 的 sectionHeadHtml（与目标详情页共用同一份实现）。
//
// 「打点表」已退场（2026-12-18 用户诉求）：打点事实在任务行上已经有一条读数
// （workbench-summary.js 的打点条数 + 悬停全文），再挂一张四列表是同一事实的第二处
// 展示，且用的是与本页其余部分不同族的表格样式。数据仍在快照里
// （runtime.work_table[].trace），只是不再以此形态展示；工具记录与任务不是同一件事
// （前者是工具成败计数，后者是工作项），故保留。

// PAGE_CSS 是本页自己的布局（只吃 styles.css 的语义 token）。页面段样式归
// styles.css，本批次不得改 God 文件，因此与 tool-record-board.js / team-board-view.js
// 同一条既有做法：模块自带 CSS 常量，注入一次（同 id 已存在则复用）。
const PAGE_CSS = `
.page-workbench {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 14px;
  align-content: start;
  width: 100%;
  max-width: 100%;
  min-width: 0;
  box-sizing: border-box;
  padding: 14px;
}
.page-workbench > section { min-width: 0; max-width: 100%; }
.page-workbench > [data-wb="tasks"] { display: grid; grid-template-columns: minmax(0, 1fr); gap: 14px; min-width: 0; }
/* seelex-motion:
   purpose=feedback
   cast=wb-marquee-text; static=wb-marquee
   choreography=single
   reduced-motion=instant-state
*/
.page-workbench .wb-marquee {
  display: block;
  width: 100%;
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.page-workbench .wb-marquee-text {
  display: inline;
}
.page-workbench .wb-marquee.is-marquee-active {
  text-overflow: clip;
}
.page-workbench .wb-marquee.is-marquee-active > .wb-marquee-text {
  display: inline-block;
  will-change: transform;
  animation: wb-marquee-pan var(--wb-marquee-duration, var(--duration-slow)) var(--ease-standard) var(--duration-fast) infinite alternate;
}
@keyframes wb-marquee-pan {
  0%, 12% { transform: translateX(0); }
  88%, 100% { transform: translateX(calc(-1 * var(--wb-marquee-shift, 0px))); }
}
@media (prefers-reduced-motion: reduce) {
  .page-workbench .wb-marquee.is-marquee-active > .wb-marquee-text {
    animation: none;
    transform: none;
  }
}
`;

// WORKBENCH_DETAIL_EVENT 是「工作台页下钻 → 既有详情弹窗」的**唯一**通道。
// 事件名只有这一份：本模块分发，app.js 导入同一个常量注册监听（与 page-files.js
// 的 OPEN_FILE_PREVIEW_EVENT 同一手法）。页面不 import app.js、不自己调弹窗函数。
export const WORKBENCH_DETAIL_EVENT = "seelex:workbench-detail-open";

// 两张表各只注入一份；第二张与工具记录样式注入同 id，注入判据归页面工厂的
// ensurePageStyles（本页不另写一份）。
const PAGE_STYLES = [
  ["workbench-page-styles", PAGE_CSS],
  ["tool-record-styles", TOOL_RECORD_CSS]
];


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

export function mount(host, ports = { invoke: invokeBridge }) {
  const invoke = typeof ports?.invoke === "function" ? ports.invoke : invokeBridge;
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!host || !doc) {
    return { update() {}, destroy() {} };
  }
  for (const [id, css] of PAGE_STYLES) ensurePageStyles(doc, id, css);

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
  for (const node of [goalHost, errorLine, tasksHost, toolsHost]) {
    root.appendChild(node);
  }
  host.appendChild(root);

  let destroyed = false;
  let model = null;
  // toolBoard / selectedTool 是端口读数与本页的纯 UI 态（选中哪根柱子），不是快照状态。
  let toolBoard = null;
  let selectedTool = "";
  let elapsedTimer = null;

  function syncElapsedTimer() {
    const nodes = typeof root.querySelectorAll === "function"
      ? root.querySelectorAll("[data-workbench-elapsed-live]")
      : [];
    if (!nodes.length || destroyed) {
      if (elapsedTimer !== null) {
        clearInterval(elapsedTimer);
        elapsedTimer = null;
      }
      return;
    }
    if (elapsedTimer !== null || typeof setInterval !== "function") return;
    elapsedTimer = setInterval(() => {
      if (destroyed) {
        clearInterval(elapsedTimer);
        elapsedTimer = null;
        return;
      }
      const liveNodes = root.querySelectorAll("[data-workbench-elapsed-live]");
      if (!liveNodes.length) {
        clearInterval(elapsedTimer);
        elapsedTimer = null;
        return;
      }
      const nowMs = Date.now();
      for (const el of liveNodes) {
        const startedAt = el.dataset?.workbenchElapsedLive || el.getAttribute?.("data-workbench-elapsed-live") || "";
        const nextText = formatLiveElapsed(startedAt, nowMs);
        if (!nextText) continue;
        const textNode = el.querySelector?.("span");
        if (textNode && textNode.textContent !== nextText) {
          textNode.textContent = nextText;
          el.setAttribute?.("title", `耗时 ${nextText}`);
        }
      }
    }, 1000);
  }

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
    syncElapsedTimer();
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

  // 事件委托挂在页面根上：目标暂停/继续、Todo 状态、工具记录柱子、活动目标下钻共用一次绑定。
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
    const runDetail = event.target.closest?.("[data-workbench-detail]");
    if (runDetail?.dataset.workbenchDetail) {
      event.preventDefault?.();
      emitDetail({ kind: "node", id: runDetail.dataset.workbenchDetail });
      return;
    }
    const bar = event.target.closest?.("[data-tool-record-tool]");
    if (bar) {
      selectToolBar(bar);
      return;
    }
    if (event.target.closest?.("[data-goal-board-open]")) {
      event.preventDefault?.();
      emitDetail({ kind: "goal" });
      return;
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

  function resolveMarqueeTarget(node) {
    if (!node || typeof node.closest !== "function") return { marquee: null, scope: null };
    const direct = node.closest("[data-wb-marquee]");
    if (direct) return { marquee: direct, scope: direct };
    const rowButton = node.closest(".workbench-run-main");
    if (rowButton) {
      return { marquee: rowButton.querySelector?.("[data-wb-marquee]") || null, scope: rowButton };
    }
    return { marquee: null, scope: null };
  }

  function startMarquee(marquee) {
    if (!marquee) return;
    const overflow = Math.ceil((Number(marquee.scrollWidth) || 0) - (Number(marquee.clientWidth) || 0));
    if (overflow <= 2) {
      stopMarquee(marquee);
      return;
    }
    const durationSec = Math.max(2.2, Math.min(14, overflow / 48 + 1.2)).toFixed(2);
    marquee.style?.setProperty?.("--wb-marquee-shift", `${overflow}px`);
    marquee.style?.setProperty?.("--wb-marquee-duration", `${durationSec}s`);
    marquee.classList?.add?.("is-marquee-active");
  }

  function stopMarquee(marquee) {
    if (!marquee) return;
    marquee.classList?.remove?.("is-marquee-active");
    marquee.style?.removeProperty?.("--wb-marquee-shift");
    marquee.style?.removeProperty?.("--wb-marquee-duration");
  }

  root.addEventListener("mouseover", event => {
    const { marquee } = resolveMarqueeTarget(event.target);
    if (marquee) startMarquee(marquee);
  });

  root.addEventListener("mouseout", event => {
    const { marquee, scope } = resolveMarqueeTarget(event.target);
    if (!marquee) return;
    if (scope && typeof scope.contains === "function" && event.relatedTarget && scope.contains(event.relatedTarget)) {
      return;
    }
    stopMarquee(marquee);
  });

  loadToolBoard();

  return {
    update,
    destroy() {
      destroyed = true;
      if (elapsedTimer !== null) {
        clearInterval(elapsedTimer);
        elapsedTimer = null;
      }
      toolBoard = null;
      model = null;
    }
  };
}
