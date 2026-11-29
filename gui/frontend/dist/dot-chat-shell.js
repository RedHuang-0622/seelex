// dot-chat-shell.js —— Dot IM 形态与工程形态的**界面外壳切分**（v30 M4/D13，S19）。
//
// 设计事实源：docs/arch/dots-v2-session-centric-im.md §2.5.1 界面布局切分表。
// 纯函数件：owns「工程形态专属控件」的清单与 K→Worker 跨态跳转的面包屑渲染；
// DOM 应用只有 applyModeShell 一个入口（app.js 在 showLeftPage 里调一次）。
// CSS 兜底（styles.css 的 html[data-workspace-mode="dots"] 规则）与 JS 显隐用
// 同一份清单——单一判据，改清单两处同步。

export const MODE_DOTS = "dots";
export const MODE_AGENT = "agent";

// agentOnlySelectors 是**只在工程（agent）形态可见**的控件/页签清单：
//   顶栏终端按钮、权限四档、允许操作电脑、思考强度（Dot 物理无代码/桌面权限，
//   IM 形态不提供）；轨迹页签；右栏资源管理器与集成终端两页。
export function agentOnlySelectors() {
  return [
    "#terminal-button",
    "#perm-profile-group",
    "#perm-desktop-toggle",
    "#reasoning-effort-control",
    "[data-agent-only]"
  ];
}

// agentOnlyDockPages 是右栏在 dots 形态要隐藏的两个工程页（资源管理器/终端），
// 与 agentOnlySelectors 分列是因为它们的隐藏单位是整页容器（right-dock 分页）。
export function agentOnlyDockPages() {
  return ["explorer-page", "terminal-page"];
}

// isDotsMode 读当前形态（dataset.workspaceMode 是 app.js showLeftPage 写的唯一事实源）。
export function isDotsMode(root = (typeof document !== "undefined" ? document.documentElement : null)) {
  return Boolean(root && root.dataset && root.dataset.workspaceMode === MODE_DOTS);
}

// applyModeShell 把形态写到 root 的 data-workspace-mode 并按清单切换工程专属
// 控件的显隐（返回被隐藏的元素数；对测试环境无 DOM 时返回 0）。
//   - CSS 兜底负责主流路径（html[data-workspace-mode="dots"] 选择器）；
//   - 这里对带 hidden 语义的控件再做一轮显式 toggle，兜住不受 CSS 管辖的
//     data-agent-only 动态元素（app.js 生成时按属性标记）。
export function applyModeShell(root, mode) {
  if (!root || !root.dataset) return 0;
  root.dataset.workspaceMode = mode === MODE_DOTS ? MODE_DOTS : MODE_AGENT;
  let hidden = 0;
  if (typeof document === "undefined") return hidden;
  const dots = mode === MODE_DOTS;
  for (const selector of agentOnlySelectors()) {
    for (const element of document.querySelectorAll(selector)) {
      if (dots) {
        if (!element.dataset.modeHidden) {
          element.dataset.modeHidden = "dots";
          if ("hidden" in element && !element.classList.contains("hidden")) {
            element.classList.add("hidden");
            element.dataset.modeHiddenToggle = "1";
          }
          hidden += 1;
        }
      } else if (element.dataset.modeHidden === "dots") {
        delete element.dataset.modeHidden;
        if (element.dataset.modeHiddenToggle === "1") {
          element.classList.remove("hidden");
          delete element.dataset.modeHiddenToggle;
        }
      }
    }
  }
  for (const page of agentOnlyDockPages()) {
    const container = document.querySelector(`[data-right-page="${page}"]`);
    if (!container) continue;
    container.classList.toggle("hidden", dots);
  }
  return hidden;
}

// renderWorkerJumpBreadcrumb 渲染 K→Worker 跨态跳转的返回面包屑（S19）：
// 从 Dot 任务 KV 看板点开一个 Worker 的工程会话时，顶栏渲染
// 「← 返回原聊天窗口（指令 K 摘要）」；点击发 data-worker-jump-back 事件
// （接线在 app.js：切回 dots 形态并恢复 key 会话）。无跳转来路 = null（不渲染）。
export function renderWorkerJumpBreadcrumb(jump) {
  if (!jump || !jump.keySessionID) return null;
  const summary = String(jump.summary || "").trim();
  const label = summary
    ? `← 返回原聊天窗口（指令：${escapeShellText(summary)}）`
    : "← 返回原聊天窗口";
  return `<button type="button" class="worker-jump-back" data-worker-jump-back="${escapeShellText(jump.keySessionID)}"` +
    ` title="返回发起派工的聊天窗口">${label}</button>`;
}

function escapeShellText(text) {
  return String(text)
    .replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}
