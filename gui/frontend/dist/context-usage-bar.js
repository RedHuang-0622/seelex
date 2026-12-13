import { escapeHtml } from "./components.js";

// context-usage-bar.js — **会话上下文用量**占比条的纯渲染件（横向堆叠柱 + 图例表）。
//
// 生态位：数据源 = 快照 `runtime.context_usage`（会话粒度，回合级派生投影；
// owner 是 kernel/context，经 viewstate 投影随 snapshot.changed 到达——零 RPC、
// 零轮询）。app.js 只做搬运（从快照取数 + innerHTML），排布、配色、比例、文案
// 全在这里——渲染件可单测，面板不重算事实。设计与裁决见
// docs/2026-11-07-context-usage-panel/plan.md。
//
// 图形口径（2026-11-07 裁决）：
//   - 总宽 = 上下文窗口 Window；分段顺序是**契约**（system → compacted →
//     tool_schema → history → current_input → board），前端不重排、不插段；
//   - board 段未注入（Injected=false）：斜纹渲染 + 图例不计占比——粗估可见，
//     不计入占用与压缩触发线判定；
//   - 剩余上下文、压缩触发线（HardLine）、幻觉缓冲（SafetyGap）不进 zones，
//     由本渲染件从 Window/Budget/HardLine **推导**（同一公式，唯一实现仍在
//     DTO 字段语义里；这里只做一次除法换算成宽度）；
//   - 缓存命中读数本期不展示（裁决）：只留一行预留位。
//
// 颜色：分段按 kind 固定配色（与工具记录看板同一饱和度系）；同一 kind 每次
// 同色，词表改了颜色跟着变——那是"分段词表改了"的可视信号。

const ZONE_COLORS = {
  system: "var(--text-mid)",
  compacted: "var(--muted)",
  tool_schema: "var(--status-running)",
  history: "var(--status-info)",
  current_input: "var(--status-done)",
  board: "var(--faint)",
};
const ZONE_LABELS = {
  system: "系统提示词",
  compacted: "压缩栈",
  tool_schema: "工具 schema",
  history: "历史",
  current_input: "draft 当轮",
  board: "board（粗估）",
};
const HARD_COLOR = "var(--status-failed)";
// 占比 ≥ 8% 的段才在段内直标文字（右栏窄，小段标了也放不下）。
const INLINE_LABEL_SHARE = 0.08;

export const CONTEXT_USAGE_CSS = `
.context-usage-view { display: flex; flex-direction: column; gap: 8px; }
.context-usage-head { display: flex; flex-wrap: wrap; gap: 2px 12px; font-size: 12px; color: var(--muted); font-variant-numeric: tabular-nums; }
.context-usage-head strong { color: var(--text, inherit); font-weight: 500; }
.context-usage-barwrap { position: relative; padding-top: 16px; }
.context-usage-bar { display: flex; height: 22px; border-radius: var(--r-sm); overflow: hidden; background: var(--surface-2); position: relative; }
/* seelex-motion:
   purpose=feedback
   trigger=hover
   cast=context-usage-seg, context-usage-legend-row; static=context-usage-bar
   choreography=simultaneous
   reduced-motion=instant-state
*/
.context-usage-seg { min-width: 1px; position: relative; transition: opacity var(--duration-fast) var(--ease-out); }
.context-usage-bar:hover .context-usage-seg:not(:hover) { opacity: .78; }
.context-usage-seg.is-hatched { background-image: repeating-linear-gradient(45deg, transparent 0 3px, rgba(128,128,128,.28) 3px 5px); }
.context-usage-seg-label { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; font-size: 12px; color: #fff; text-shadow: 0 1px 2px rgba(0,0,0,.35); white-space: nowrap; overflow: hidden; font-variant-numeric: tabular-nums; }
.context-usage-hardline { position: absolute; top: 16px; bottom: 0; width: 2px; background: ${HARD_COLOR}; }
.context-usage-hardlabel { position: absolute; top: 0; transform: translateX(-50%); font-size: 12px; color: ${HARD_COLOR}; white-space: nowrap; font-variant-numeric: tabular-nums; }
.context-usage-lines { display: flex; flex-wrap: wrap; gap: 2px 12px; font-size: 12px; color: var(--muted); font-variant-numeric: tabular-nums; }
.context-usage-legend { width: 100%; border-collapse: collapse; font-size: 12px; font-variant-numeric: tabular-nums; }
.context-usage-legend th { text-align: left; font-weight: 400; color: var(--muted); font-size: 12px; padding: 2px 4px; border-bottom: 1px solid var(--border); }
.context-usage-legend td { padding: 2px 4px; border-bottom: 1px solid var(--border); }
.context-usage-legend tbody tr { transition: background-color var(--duration-fast) var(--ease-out); }
.context-usage-legend tbody tr:hover { background: var(--surface-2); }
.context-usage-legend .num { text-align: right; white-space: nowrap; }
.context-usage-swatch { display: inline-block; width: 12px; height: 9px; border-radius: 2px; vertical-align: -1px; }
.context-usage-swatch.is-hatched { background-image: repeating-linear-gradient(45deg, transparent 0 3px, rgba(128,128,128,.4) 3px 5px); }
@media (prefers-reduced-motion: reduce) {
  .context-usage-seg,
  .context-usage-legend tbody tr { transition: none; }
}
`;

const percent = (tokens, window) => (tokens / window * 100).toFixed(1) + "%";
const fmt = (n) => Number(n || 0).toLocaleString("en-US");

// computeContextUsageMetrics 统一推导上下文用量读数（支持实时快照与恢复会话快照）：
//   - used：优先按已注入分段（injected !== false）tokens 合计；若恢复快照未带
//     zones（或全 0）但带了 used_tokens / actual_prompt / estimated_prompt，则
//     从快照恢复数值推导，不误报为 0；
//   - hardLine：优先取 usage.hard_line；恢复快照未带 hard_line 时按 budget 或
//     window - safety_gap 推导；
//   - remaining / safety：hardLine > 0 时按触发线切分，否则剩余为 window - used。
export function computeContextUsageMetrics(usage) {
  if (!usage || !usage.available || !(Number(usage.window) > 0)) return null;
  const window = Number(usage.window);
  const zones = Array.isArray(usage.zones) ? usage.zones : [];
  const injected = zones.filter(zone => zone && zone.injected !== false);
  const zoneUsed = injected.reduce((sum, zone) => sum + Math.max(0, Number(zone.tokens || 0) || 0), 0);
  const estimated = Math.max(0, Number(usage.estimated_prompt ?? usage.estimated ?? 0) || 0);
  const actual = Math.max(0, Number(usage.actual_prompt || 0) || 0);
  const explicitUsed = Math.max(0, Number(usage.used_tokens ?? usage.used ?? 0) || 0);
  const hasInjectedZoneTokens = injected.some(zone => Number(zone.tokens || 0) > 0);
  const used = hasInjectedZoneTokens
    ? zoneUsed
    : (explicitUsed > 0 ? explicitUsed : (zones.length === 0 ? (actual > 0 ? actual : estimated) : 0));
  const rawSafetyGap = Math.max(0, Number(usage.safety_gap || 0) || 0);
  const rawBudget = Math.max(0, Number(usage.budget || 0) || 0);
  const budget = rawBudget > 0
    ? Math.min(rawBudget, window)
    : (rawSafetyGap > 0 ? Math.max(0, window - rawSafetyGap) : 0);
  const rawHardLine = Math.max(0, Number(usage.hard_line || 0) || 0);
  const hardLine = rawHardLine > 0 ? Math.min(rawHardLine, window) : budget;
  const remaining = hardLine > 0 ? Math.max(0, hardLine - used) : Math.max(0, window - used);
  const safety = hardLine > 0 ? Math.max(0, window - hardLine) : 0;
  return {
    window,
    zones,
    used,
    budget,
    hardLine,
    remaining,
    safety,
    estimated,
    actual,
    usedShare: used / window
  };
}

// renderContextUsageBar 渲染整块读面：头（窗口/已用/compact_seq）+ 占比条 +
// 触发线 + 预留位行 + 图例表（部分｜颜色｜占比｜tokens）。usage 为空 → ""，
// 调用方整块退场（未装配 = 结构事实，不渲染空壳）。
//
// stats（可选）是被动压缩兑换时延聚合（runtime.context_compaction_stats，
// 进程级样本环；owner = kernel/context）：在说明行区渲染一行
// 「压缩耗时 p50/p90/p99（N 样本）」。stats 存在但 samples≤0 → "—"（wire
// 正常不带空样本；这个分支是防御性契约）。
export function renderContextUsageBar(usage, stats) {
  const metrics = computeContextUsageMetrics(usage);
  if (!metrics) return "";
  const { window, zones, used, hardLine, remaining, safety, estimated, actual } = metrics;

  const segments = zones.map(zone => {
    const tokens = Math.max(0, Number(zone.tokens || 0) || 0);
    const share = tokens / window;
    const kind = zone.kind || "";
    const color = ZONE_COLORS[kind] || "#94a3b8";
    const uninjected = zone.injected === false;
    const label = `${ZONE_LABELS[kind] || kind}${uninjected ? "（未注入，粗估）" : ""}`;
    const inline = !uninjected && share >= INLINE_LABEL_SHARE
      ? `<span class="context-usage-seg-label">${escapeHtml(percent(tokens, window))}</span>`
      : "";
    return `<div class="context-usage-seg${uninjected ? " is-hatched" : ""}" style="width:${(share * 100).toFixed(3)}%;background:${color}" title="${escapeHtml(label)}｜${fmt(tokens)} tok（${percent(tokens, window)}）${uninjected ? "｜粗估可见，不计占用与触发线判定" : ""}">${inline}</div>`;
  }).join("");
  const hatch = safety > 0
    ? `<div class="context-usage-seg is-hatched" style="width:${(safety / window * 100).toFixed(3)}%" title="幻觉缓冲（触发线后空缺）｜${fmt(safety)} tok（${percent(safety, window)}）"></div>`
    : "";

  const legendRows = zones.map(zone => {
    const tokens = Math.max(0, Number(zone.tokens || 0) || 0);
    const uninjected = zone.injected === false;
    const kind = zone.kind || "";
    const color = ZONE_COLORS[kind] || "#94a3b8";
    return `<tr>
      <td>${escapeHtml(ZONE_LABELS[kind] || kind)}${uninjected ? "（未注入）" : ""}</td>
      <td><span class="context-usage-swatch${uninjected ? " is-hatched" : ""}" style="background:${color}"></span></td>
      <td class="num">${uninjected ? "—" : escapeHtml(percent(tokens, window))}</td>
      <td class="num">${fmt(tokens)}${uninjected ? "*" : ""}</td>
    </tr>`;
  }).join("") + `
    <tr>
      <td>剩余上下文</td>
      <td><span class="context-usage-swatch" style="background:transparent;border:1px solid var(--border,#2a2f3a)"></span></td>
      <td class="num">${escapeHtml(percent(remaining, window))}</td>
      <td class="num">${fmt(remaining)}</td>
    </tr>
    <tr>
      <td>幻觉缓冲（触发线后空缺）</td>
      <td><span class="context-usage-swatch is-hatched" style="background:var(--surface-muted,rgba(128,128,128,.2))"></span></td>
      <td class="num">${escapeHtml(percent(safety, window))}</td>
      <td class="num">${fmt(safety)}</td>
    </tr>`;

  const cachedTokens = Math.max(0, Number(usage.cached_input_tokens || 0) || 0);
  const cacheCreationTokens = Math.max(0, Number(usage.cache_creation_input_tokens || 0) || 0);
  const hasCacheFields = usage.cached_input_tokens !== undefined
    || usage.cache_creation_input_tokens !== undefined
    || usage.cache_hit_ratio !== undefined
    || (Array.isArray(usage.prefix_miss_fields) && usage.prefix_miss_fields.length > 0);
  const rawRatio = Number(usage.cache_hit_ratio);
  const ratio = Number.isFinite(rawRatio) && rawRatio > 0
    ? Math.min(1, rawRatio)
    : (actual > 0 && cachedTokens > 0 ? Math.min(1, cachedTokens / actual) : 0);
  const missFields = Array.isArray(usage.prefix_miss_fields)
    ? usage.prefix_miss_fields.filter(Boolean)
    : [];
  const cacheLine = hasCacheFields
    ? `<span>缓存命中 <strong>${escapeHtml((ratio * 100).toFixed(1))}%</strong>（${fmt(cachedTokens)} tok${cacheCreationTokens > 0 ? `，写入 ${fmt(cacheCreationTokens)} tok` : ""}${missFields.length > 0 ? ` · 失效 ${escapeHtml(missFields.join(", "))}` : ""}）</span>`
    : `<span>缓存命中：—（暂无 provider 读数）</span>`;

  const compactSeq = Number(usage.compact_seq || 0);
  const latencyLine = stats && Number(stats.samples) > 0
    ? `<span>压缩耗时 p50 <strong>${fmt(stats.p50_ms)}</strong> / p90 <strong>${fmt(stats.p90_ms)}</strong> / p99 <strong>${fmt(stats.p99_ms)}</strong> ms（${fmt(stats.samples)} 样本，自动路径）</span>`
    : stats
      ? `<span>压缩耗时：—（暂无自动路径样本）</span>`
      : "";
  return `<div class="context-usage-view">
    <div class="context-usage-head">
      <span>窗口 <strong>${fmt(window)}</strong> tok</span>
      <span>已用 <strong>${escapeHtml(percent(used, window))}</strong>（${fmt(used)} tok）</span>
      <span>剩到触发线 ${fmt(remaining)} tok</span>
      ${compactSeq > 0 ? `<span>compact_seq ${fmt(compactSeq)}</span>` : ""}
      <span>估算 ${fmt(estimated)}${actual > 0 ? ` / 实测 ${fmt(actual)} tok` : " tok"}${usage.counter ? ` · ${escapeHtml(usage.counter)}` : ""}</span>
    </div>
    <div class="context-usage-barwrap">
      <div class="context-usage-bar" role="img" aria-label="上下文分段占比：${escapeHtml(zones.map(zone =>
        `${ZONE_LABELS[zone.kind] || zone.kind} ${percent(Number(zone.tokens || 0), window)}${zone.injected === false ? "（未注入粗估）" : ""}`
      ).join("，"))}，剩余 ${percent(remaining, window)}，幻觉缓冲 ${percent(safety, window)}">${segments}${hatch}
        ${hardLine > 0 ? `<div class="context-usage-hardline" style="left:${(hardLine / window * 100).toFixed(3)}%"></div>` : ""}
      </div>
      ${hardLine > 0 ? `<div class="context-usage-hardlabel" style="${(hardLine / window) >= 0.65 ? "right:0;left:auto;transform:none" : `left:${(hardLine / window * 100).toFixed(3)}%`}">压缩触发线 ${percent(hardLine, window)}</div>` : ""}
    </div>
    <div class="context-usage-lines">
      <span>已用占比按已注入分段合计（board 粗估未计入）</span>
      ${cacheLine}
      ${latencyLine}
    </div>
    <table class="context-usage-legend">
      <thead><tr><th>部分</th><th>颜色</th><th class="num">占比</th><th class="num">tokens</th></tr></thead>
      <tbody>${legendRows}</tbody>
    </table>
  </div>`;
}
