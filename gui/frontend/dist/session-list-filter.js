// session-list-filter.js — 会话列表的**客户端过滤**（纯函数、零 DOM、零 import）。
//
// 判据（plan E11，docs/2026-12-12-child-session-management/plan.md）：hub 的
// `session.list` 保留下级会话行（`is_subsession=true`，B4 已反转服务端过滤）；
// 过滤是客户端的事。GUI 的唯一入口是 `app.js` 的 `renderSessions`，那里只调用
// 本函数一次；TUI 的同一语义在 `tui/sidebar.go` 的 `sessionRowVisible`。
//
// 词法（与协议/驱动逐字一致）：
//   - 只认 `is_subsession === true`；字段缺失、false、字符串 "true" 都按顶层处理
//     （旧 hub 没有这一格，不能把一切会话都当成下级）；
//   - `pending` 行照常保留：它是"名下有在跑的下级"的上级会话，必须可见。
export function sessionListRows(sessions = []) {
  if (!Array.isArray(sessions)) return [];
  return sessions.filter(row => row && row.is_subsession !== true);
}

// isChildSessionRow 报告"某个会话在**过滤前**的目录行里是不是下级会话"。
//
// 为什么只问这一句、又问在过滤前：侧栏的「当前会话补行」（app.js 的 renderSessions）
// 本意是"目录慢一拍时，让视图会话在侧栏里有自己"。但当前会话若是下级会话（子代理），
// 它那一行**正是上面 sessionListRows 按 E11/B8-1 刚剔掉的**——再补回来等于把
// 「下级会话不进侧栏」反过来执行一遍：侧栏多出一条子代理行（还带着完整 ⋯ 菜单，
// 里面有「置顶会话」），而这条行的事实来自活体快照（会话名由实时对话派生、状态点
// 来自实时事实），子代理每来一次事件整块侧栏就重写一次。
//
// Go 侧同一条口径：application/session/viewstate/session_runtime.go 的
// WithLiveSessionRowsLocked 对子代理会话**不补行**（2026-10-30 用户口径：子代理会话
// 也不能被补进左侧列表）；判据同源 contract/hub.IsDerivedSessionID。
// 词法与 sessionListRows 逐字一致：只认布尔 true，字段缺失按顶层处理。
export function isChildSessionRow(sessions = [], sessionID = "") {
  const id = String(sessionID ?? "").trim();
  if (!id || !Array.isArray(sessions)) return false;
  return sessions.some(row => row && String(row.id ?? "") === id && row.is_subsession === true);
}

// hasWorkspaceGroupingFacts 报告"工作区分组依据"（工作区目录 + 会话→工作区绑定表）
// 是否**至少有一份到位**。判据只有这一处：app.js 的 renderSessions（沿用上一帧已
// 到位的依据）与 renderSessionGroups（中性占位）都读它。
//
// 为什么需要这一格：后端这两个字段都是 `omitempty`，整份 catalog 没赶上（冷启动
// 首帧的附加读面还没回）时线上就等于"字段缺席"，与"真的没有任何工作区 / 没有任何
// 绑定"完全同形。分组层把这两种情况折进同一个「未关联会话」桶，就把"还不知道"渲染
// 成了"真的没绑工作区"（QA 首屏现场：整屏会话落进未关联，后续快照才分组正确）。
//
// 口径：只回答"这两份事实到了没有"，**不判断**某个具体会话的绑定是否还有效——
// "工作区已消失"（绑定的 workspaceID 不在目录里）仍然照样落「未关联会话」。
// 第一参接受 Map（app.js 建的 workspaceNames）或数组/对象，两处调用点都能直接用；
// 非数组、空值、缺字段一律按"没有依据"处理，不抛错。
export function hasWorkspaceGroupingFacts(workspaces, sessionWorkspaces) {
  const workspaceCount = workspaces instanceof Map
    ? workspaces.size
    : Array.isArray(workspaces)
      ? workspaces.length
      : (workspaces && typeof workspaces === "object" ? Object.keys(workspaces).length : 0);
  if (workspaceCount > 0) return true;
  const bindings = sessionWorkspaces && typeof sessionWorkspaces === "object" && !Array.isArray(sessionWorkspaces)
    ? Object.keys(sessionWorkspaces).filter(key => String(sessionWorkspaces[key] ?? "").trim() !== "").length
    : 0;
  return bindings > 0;
}
