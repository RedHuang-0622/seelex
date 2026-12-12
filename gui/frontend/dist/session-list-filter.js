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
