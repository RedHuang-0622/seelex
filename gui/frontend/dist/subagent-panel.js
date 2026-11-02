import { escapeHtml } from "./components.js";

// subagent-panel.js 是**子代理读面**的渲染件（2026-11-09，wi-m3-front）。
//
// 数据源只有一条：驱动回执 `execution.subagent_list`（`contract/hub.SubagentListResult`），
// 也就是板上索引行 `SessionEntry.Subsessions` 的那份摘要投影
// （`board.state` 的 `sessions[].subsessions` 与它同源同形）。三条口径：
//
//  1. **不自造字段**：行里只出现 `SubsessionSummary` 的那几格——身份段
//     （sub_id / pid / role / kind / work_item_id）+ state / seq / updated_at。
//     身份段缺席（老宿主只报 sub_id）时写占位符，不补、不猜；
//  2. **详情不另开通道**：`host.query{op:"subagent.detail"}` 已砍（2026-11-02），
//     选中那条的进度摘要就是详情——state / seq / updated_at 直接取那一行；
//  3. **空态与"没接线"是两句话**：`subsessions: []` 是常态（这个会话没起过子代理），
//     回执缺席/读失败是装配问题——把它们画成同一行，人就会把"缺接线"读成"没起过"。
//
// 本件是**纯渲染**：不调 bridge、不缓存、不自己累加 seq（进度由 hub 侧维护投影，
// 视图每读一次就是板上此刻的那一格）。样式落点是 styles.css，本轮不动它。

const SESSION_ROW_LIMIT = 40;

// subagentStateLabel 把契约词表（contract/hub.SubsessionStates()）翻成界面短标签。
// 认不得的取值原样显示——吞掉它等于把"板上出现了词表外的状态"藏起来。
export function subagentStateLabel(state) {
  const value = String(state ?? "").trim();
  switch (value) {
    case "queued": return "排队";
    case "running": return "运行";
    case "done": return "完成";
    case "failed": return "失败";
    case "": return "未上报";
    default: return value;
  }
}

// subagentRows 把回执折成行列表（缺字段一律空，不改形状）。
export function subagentRows(receipt) {
  const subsessions = Array.isArray(receipt?.subsessions) ? receipt.subsessions : [];
  return subsessions
    .filter(item => item && typeof item === "object" && String(item.sub_id || "").trim() !== "")
    .map(item => ({
      subID: String(item.sub_id || ""),
      pid: Number(item.pid || 0),
      role: String(item.role || ""),
      kind: String(item.kind || ""),
      workItemID: String(item.work_item_id || ""),
      state: String(item.state || ""),
      seq: Number(item.seq || 0),
      updatedAt: String(item.updated_at || ""),
    }));
}

// subagentCounts 数四种运行态（表头用；词表外的取值不计入任何一格）。
export function subagentCounts(rows) {
  const counts = { running: 0, queued: 0, done: 0, failed: 0 };
  for (const row of rows) {
    if (Object.prototype.hasOwnProperty.call(counts, row.state)) counts[row.state] += 1;
  }
  return counts;
}

// renderSubagentPanel 渲染整个面板。
//
//   receipt = null            → "读面没接线"（驱动没答上来，不是没有子代理）
//   receipt.error 非空        → 读失败（错误原文照登）
//   subsessions 为 []          → 空态自述（这个会话名下没有子代理）
//   否则                       → 列表 + 选中那条的进度摘要
//
// options.selectedIndex 是选中行（钳进列表范围；越界回落到 0）。
export function renderSubagentPanel(receipt, options = {}) {
  if (receipt === null || receipt === undefined) {
    return `<div class="subagent-panel is-unwired" data-subagent-panel data-subagent-unwired>
      <div class="subagent-panel-head">子代理</div>
      <p class="subagent-panel-empty-note">读面未接线：execution.subagent_list 没有取到回执（驱动形态待装配）</p>
    </div>`;
  }
  const error = typeof receipt.error === "string" ? receipt.error.trim() : "";
  if (error) {
    return `<div class="subagent-panel is-error" data-subagent-panel data-subagent-error>
      <div class="subagent-panel-head">子代理</div>
      <p class="subagent-panel-error-note">读取失败：${escapeHtml(error)}（这不是「没有子代理」）</p>
    </div>`;
  }
  const sessionID = String(receipt.session_id || "");
  const rows = subagentRows(receipt);
  if (rows.length === 0) {
    return `<div class="subagent-panel is-empty" data-subagent-panel data-subagent-empty>
      <div class="subagent-panel-head">子代理</div>
      <p class="subagent-panel-empty-note">会话 ${escapeHtml(sessionID || "—")} 名下没有子代理（没起过 subagent / teammate 子进程）</p>
    </div>`;
  }
  const counts = subagentCounts(rows);
  const selectedIndex = clampIndex(options.selectedIndex, rows.length);
  const selected = rows[selectedIndex];
  const visible = rows.slice(0, SESSION_ROW_LIMIT);
  const head = `会话 ${escapeHtml(sessionID || "—")} · ${rows.length} 个 · 跑 ${counts.running}/排 ${counts.queued}/完 ${counts.done}/败 ${counts.failed}`;
  return `<div class="subagent-panel" data-subagent-panel data-subagent-session="${escapeHtml(sessionID)}">
      <div class="subagent-panel-head" data-subagent-head>子代理 <span class="subagent-panel-counts">${head}</span></div>
      <table class="subagent-table" aria-label="子代理列表">
        <thead><tr>
          <th>子代理</th><th>角色</th><th>种类</th><th>pid</th><th>工作项</th><th>状态</th><th>seq</th>
        </tr></thead>
        <tbody>${visible.map((row, index) => renderRow(row, index, index === selectedIndex)).join("")}</tbody>
      </table>
      ${renderDetail(selected)}
    </div>`;
}

// renderRow 是列表里的一行：七格全部来自摘要本身。
function renderRow(row, index, isSelected) {
  return `<tr class="subagent-row${isSelected ? " is-selected" : ""}" data-subagent-row="${escapeHtml(row.subID)}" data-subagent-index="${index}" data-subagent-state="${escapeHtml(row.state)}">
        <td class="subagent-cell-id">${escapeHtml(row.subID)}</td>
        <td class="subagent-cell-role">${escapeHtml(row.role || "—")}</td>
        <td class="subagent-cell-kind">${escapeHtml(row.kind || "—")}</td>
        <td class="subagent-cell-pid">${row.pid > 0 ? row.pid : "—"}</td>
        <td class="subagent-cell-workitem">${escapeHtml(row.workItemID || "—")}</td>
        <td class="subagent-cell-state">${escapeHtml(subagentStateLabel(row.state))}</td>
        <td class="subagent-cell-seq">${row.seq}</td>
      </tr>`;
}

// renderDetail 是选中那条的进度摘要（state / seq / updated_at）。
//
// 这里**没有**第二条读端：详情就是这一行，进度前进靠下一次读回执。
function renderDetail(row) {
  return `<div class="subagent-detail" data-subagent-detail="${escapeHtml(row.subID)}">
      <span class="subagent-detail-id">${escapeHtml(row.subID)}</span>
      <span class="subagent-detail-state">${escapeHtml(subagentStateLabel(row.state))}</span>
      <span class="subagent-detail-seq">seq ${row.seq}</span>
      <span class="subagent-detail-updated">更新 ${escapeHtml(subsessionTime(row.updatedAt))}</span>
    </div>`;
}

// subsessionTime 把回执里的 RFC3339 时刻压成 "YYYY-MM-DD HH:MM"。
//
// 不转本地时区、不猜：板子报的就是那一刻（UTC），渲染层不做第二遍换算。
export function subsessionTime(at) {
  const value = String(at ?? "").trim();
  if (!value) return "—";
  const match = value.match(/^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2})/);
  return match ? `${match[1]} ${match[2]}` : value;
}

function clampIndex(selected, length) {
  const value = Number(selected || 0);
  if (!Number.isFinite(value) || value < 0) return 0;
  return value >= length ? length - 1 : value;
}
