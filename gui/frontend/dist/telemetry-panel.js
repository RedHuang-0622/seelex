import { escapeHtml } from "./components.js";

export const TELEMETRY_CONFIG_STORAGE_KEY = "seelex.telemetry.config.v1";

export const TELEMETRY_METRICS = [
  { key: "ttft", label: "TTFT（首字延迟）", group: "inference" },
  { key: "cache_hit", label: "Cache Hit（缓存命中率）", group: "inference" },
  { key: "running_sessions", label: "会话运行个数", group: "session" },
  { key: "lru_pool", label: "会话 LRU 池内个数", group: "session" },
  { key: "per_session_mem", label: "各会话内存占用", group: "session" },
  { key: "hub_mem", label: "Hub 内存占用", group: "process" },
  { key: "gui_mem", label: "GUI 内存占用", group: "process" },
  { key: "dot_mem", label: "Dot 内存占用", group: "process" },
];

export const DEFAULT_TELEMETRY_CONFIG = Object.freeze({
  enabled: false,
  mode: "builtin",
  script_cmd: "",
  interval_ms: 2000,
  metrics: TELEMETRY_METRICS.map((m) => m.key),
});

export function normalizeTelemetryConfig(raw) {
  const src = raw && typeof raw === "object" ? raw : {};
  const validKeys = new Set(TELEMETRY_METRICS.map((m) => m.key));
  const metrics = Array.isArray(src.metrics)
    ? [...new Set(src.metrics.filter((k) => validKeys.has(k)))]
    : [...DEFAULT_TELEMETRY_CONFIG.metrics];
  const interval = Number(src.interval_ms);
  return {
    enabled: Boolean(src.enabled),
    mode: src.mode === "custom" ? "custom" : "builtin",
    script_cmd: typeof src.script_cmd === "string" ? src.script_cmd.trim() : "",
    interval_ms: Number.isFinite(interval) && interval >= 250 ? Math.round(interval) : 2000,
    metrics,
  };
}

export function loadTelemetryConfig(storage = globalThis.localStorage) {
  try {
    const raw = storage?.getItem?.(TELEMETRY_CONFIG_STORAGE_KEY);
    if (!raw) return normalizeTelemetryConfig(DEFAULT_TELEMETRY_CONFIG);
    return normalizeTelemetryConfig(JSON.parse(raw));
  } catch {
    return normalizeTelemetryConfig(DEFAULT_TELEMETRY_CONFIG);
  }
}

export function saveTelemetryConfig(config, storage = globalThis.localStorage) {
  const normalized = normalizeTelemetryConfig(config);
  try {
    storage?.setItem?.(TELEMETRY_CONFIG_STORAGE_KEY, JSON.stringify(normalized));
  } catch {
    // ignore storage quota / private mode
  }
  return normalized;
}

/**
 * Push a normalized telemetry config to the Go host (`Bridge.ConfigureTelemetry`).
 * Never throws so UI controls stay responsive even if Hub is unavailable or older.
 */
export async function syncTelemetryConfigToHost(invoke, config) {
  const normalized = normalizeTelemetryConfig(config);
  if (typeof invoke !== "function") {
    return { ok: false, config: normalized, result: null, error: "invoke unavailable" };
  }
  try {
    const result = await invoke("ConfigureTelemetry", normalized);
    return { ok: true, config: normalized, result: result || null, error: null };
  } catch (error) {
    return { ok: false, config: normalized, result: null, error };
  }
}

/**
 * Query active telemetry status (running sidecar PID + latest sample) from host.
 */
export async function loadTelemetryStatusFromHost(invoke) {
  if (typeof invoke !== "function") {
    return { ok: false, result: null, error: "invoke unavailable" };
  }
  try {
    const result = await invoke("TelemetryStatus");
    return { ok: true, result: result || null, error: null };
  } catch (error) {
    return { ok: false, result: null, error };
  }
}

/**
 * Extract a TelemetrySample object from a `@board` board.event payload
 * (`{ kind: "telemetry.sample", sample: {...} }`) or direct sample payload.
 * Returns null if the payload is not a telemetry sample.
 */
export function extractTelemetrySampleFromBoardEvent(payload) {
  if (!payload || typeof payload !== "object") return null;
  if (payload.kind !== "telemetry.sample") return null;
  if (payload.sample && typeof payload.sample === "object") return payload.sample;
  return payload;
}

/**
 * Derive chat-area status bar badge for compaction.
 * Passive/background compaction is async and non-blocking ("async compact");
 * explicit/manual compaction displays "compacting".
 */
export function compactionStatusBadge(progress) {
  if (!progress || typeof progress !== "object") {
    return { visible: false, mode: "", label: "", title: "" };
  }
  const state = String(progress.state || progress.status || "").toLowerCase();
  if (state === "done" || state === "completed" || state === "failed" || state === "idle") {
    return { visible: false, mode: "", label: "", title: "" };
  }
  const origin = String(progress.origin || progress.mode || "").toLowerCase();
  const isAsync = origin === "auto" || origin === "passive" || origin === "async" || Boolean(progress.async);
  return {
    visible: true,
    mode: isAsync ? "async" : "active",
    label: isAsync ? "async compact" : "compacting",
    title: isAsync
      ? "后台异步无感压缩上下文中，不影响当前输入与对话"
      : "正在压缩上下文窗口",
  };
}

function fmtNum(val, digits = 0) {
  if (val === null || val === undefined || !Number.isFinite(Number(val))) return "—";
  return Number(val).toFixed(digits);
}

/**
 * Render the right-sidebar Status telemetry cards (replacing the legacy key-value table).
 * Settings only controls switches; live telemetry renders here from Hub Fanout broadcasts.
 */
export function renderStatusTelemetryPanel(snapshot, running, config, sample = null) {
  const cfg = normalizeTelemetryConfig(config);
  const enabledSet = new Set(cfg.metrics);
  const active = cfg.enabled;

  // Fallback counts from snapshot when sidecar hasn't emitted yet.
  const sessions = Array.isArray(snapshot?.sessions) ? snapshot.sessions : [];
  const runningCount = sample?.running_sessions ?? (running ? Math.max(1, sessions.filter((s) => s.running).length) : 0);
  const lruCurrent = sample?.lru_pool?.current ?? sessions.filter((s) => s.resident).length;
  const lruLimit = sample?.lru_pool?.limit ?? Number(snapshot?.runtime?.limits?.resident_sessions || 0);

  const statusText = active
    ? (sample?.seq ? `外挂监控 · #${sample.seq}` : "外挂监控 · 等待首帧")
    : "监控已关闭 · 设置页开启";

  if (!active) {
    return `<div class="tp-root is-off" data-telemetry-state="off">
      <div class="tp-header">
        <span class="tp-dot"></span>
        <span class="tp-status-text">${escapeHtml(statusText)}</span>
        <span class="tp-run-pill ${running ? "is-busy" : ""}">${running ? "执行中" : "就绪"}</span>
      </div>
      <div class="tp-off-hint">独立外挂进程未启动（0 占用）。前往「设置 → 平台数据监控」开启并勾选指标。</div>
    </div>`;
  }

  const kpis = [];
  if (enabledSet.has("ttft")) {
    kpis.push({
      key: "ttft",
      label: "TTFT (最新)",
      val: fmtNum(sample?.ttft_ms, 0),
      unit: sample?.ttft_ms != null ? "ms" : "",
    });
  }
  if (enabledSet.has("cache_hit")) {
    kpis.push({
      key: "cache_hit",
      label: "Cache Hit",
      val: fmtNum(sample?.cache_hit_pct, 1),
      unit: sample?.cache_hit_pct != null ? "%" : "",
    });
  }
  if (enabledSet.has("running_sessions")) {
    kpis.push({
      key: "running_sessions",
      label: "运行会话",
      val: String(runningCount),
      unit: "个",
    });
  }
  if (enabledSet.has("lru_pool")) {
    kpis.push({
      key: "lru_pool",
      label: "LRU 池驻留",
      val: lruLimit > 0 ? `${lruCurrent} / ${lruLimit}` : String(lruCurrent),
      unit: "",
    });
  }

  const mem = sample?.memory || {};
  const memRows = [];
  if (enabledSet.has("hub_mem")) {
    memRows.push({ cls: "is-hub", name: "seelex-hub", mb: mem.hub_mb });
  }
  if (enabledSet.has("gui_mem")) {
    memRows.push({ cls: "is-gui", name: "seelex-gui", mb: mem.gui_mb });
  }
  if (enabledSet.has("dot_mem")) {
    memRows.push({ cls: "is-dot", name: "dot-sessiond", mb: mem.dot_mb });
  }
  if (enabledSet.has("per_session_mem")) {
    const sessMap = mem.sessions_mb && typeof mem.sessions_mb === "object" ? mem.sessions_mb : {};
    const entries = Object.entries(sessMap);
    if (entries.length > 0) {
      for (const [sid, mb] of entries.slice(0, 6)) {
        memRows.push({ cls: "is-session", name: sid, mb });
      }
    } else {
      memRows.push({ cls: "is-session", name: "sessiond", mb: null });
    }
  }

  const maxMB = Math.max(
    120,
    ...memRows.map((r) => (Number.isFinite(Number(r.mb)) ? Number(r.mb) : 0)),
  );

  const kpiHtml = kpis.length > 0
    ? `<div class="tp-kpi-grid">${kpis.map((k) => `<div class="tp-kpi" data-tp-kpi="${escapeHtml(k.key)}">
        <div class="tp-kpi-label">${escapeHtml(k.label)}</div>
        <div class="tp-kpi-val">${escapeHtml(k.val)}${k.unit ? `<span class="tp-kpi-unit">${escapeHtml(k.unit)}</span>` : ""}</div>
      </div>`).join("")}</div>`
    : "";

  const memHtml = memRows.length > 0
    ? `<div class="tp-mem-card">
        <div class="tp-mem-title">进程与会话内存 (MB)</div>
        <div class="tp-mem-list">${memRows.map((r) => {
          const hasVal = r.mb !== null && r.mb !== undefined && Number.isFinite(Number(r.mb));
          const pct = hasVal ? Math.max(4, Math.min(100, (Number(r.mb) / maxMB) * 100)) : 0;
          return `<div class="tp-mem-row">
            <span class="tp-mem-name" title="${escapeHtml(r.name)}">${escapeHtml(r.name)}</span>
            <div class="tp-mem-track"><div class="tp-mem-bar ${r.cls}" style="width:${pct.toFixed(1)}%"></div></div>
            <span class="tp-mem-val">${hasVal ? `${Number(r.mb).toFixed(1)}` : "—"}</span>
          </div>`;
        }).join("")}</div>
      </div>`
    : "";

  return `<div class="tp-root is-live" data-telemetry-state="live">
    <div class="tp-header">
      <span class="tp-dot is-live"></span>
      <span class="tp-status-text">${escapeHtml(statusText)}</span>
      <span class="tp-run-pill ${running ? "is-busy" : ""}">${running ? "执行中" : "就绪"}</span>
    </div>
    ${kpiHtml}
    ${memHtml}
  </div>`;
}

/**
 * Scoped styles following NHK 排版之歌 + Seelex FRONTEND-CONSTITUTION.md + ui-polish motion tokens:
 * - Named property transitions only (never transition: all)
 * - Tactile 120ms hover / 100ms press / 200ms state settle
 * - Calm opacity-only pulse for async compact (respects prefers-reduced-motion)
 */
export const TELEMETRY_PANEL_CSS = `
:root {
  --tp-ease-out: cubic-bezier(0.2, 0, 0, 1);
  --tp-dur-micro: 120ms;
  --tp-dur-state: 200ms;
}
.tp-root {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 2px 0 4px;
}
.tp-header {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 11.5px;
  color: var(--muted, #9b9891);
}
.tp-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--muted, #78756e);
  flex-shrink: 0;
  transition: background-color var(--tp-dur-state) var(--tp-ease-out);
}
.tp-dot.is-live {
  background: #22c55e;
}
.tp-status-text {
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.tp-run-pill {
  margin-left: auto;
  font-size: 10.5px;
  padding: 1px 7px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.06);
  color: var(--text, #e6e4de);
  transition: background-color var(--tp-dur-state) var(--tp-ease-out), color var(--tp-dur-state) var(--tp-ease-out);
}
.tp-run-pill.is-busy {
  background: rgba(59, 130, 246, 0.18);
  color: #93c5fd;
}
.tp-off-hint {
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--muted, #8c8982);
  padding: 10px 11px;
  border-radius: 8px;
  background: rgba(255, 255, 255, 0.03);
  border: 1px dashed rgba(255, 255, 255, 0.09);
}
.tp-kpi-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}
.tp-kpi {
  padding: 9px 10px;
  border-radius: 8px;
  background: rgba(255, 255, 255, 0.04);
  border: 1px solid rgba(255, 255, 255, 0.07);
  transition: border-color var(--tp-dur-micro) var(--tp-ease-out), background-color var(--tp-dur-micro) var(--tp-ease-out);
}
@media (hover: hover) {
  .tp-kpi:hover {
    background: rgba(255, 255, 255, 0.065);
    border-color: rgba(255, 255, 255, 0.14);
  }
}
.tp-kpi-label {
  font-size: 10.5px;
  color: var(--muted, #9b9891);
  margin-bottom: 3px;
}
.tp-kpi-val {
  font-family: var(--font-mono, Consolas, monospace);
  font-size: 15px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--text, #f2f0ea);
  line-height: 1.2;
}
.tp-kpi-unit {
  font-size: 10.5px;
  font-weight: 500;
  color: var(--muted, #8c8982);
  margin-left: 2px;
}
.tp-mem-card {
  padding: 10px;
  border-radius: 8px;
  background: rgba(255, 255, 255, 0.035);
  border: 1px solid rgba(255, 255, 255, 0.07);
}
.tp-mem-title {
  font-size: 10.5px;
  font-weight: 600;
  color: var(--muted, #9b9891);
  margin-bottom: 8px;
}
.tp-mem-list {
  display: flex;
  flex-direction: column;
  gap: 7px;
}
.tp-mem-row {
  display: grid;
  grid-template-columns: 78px 1fr 40px;
  gap: 7px;
  align-items: center;
  font-size: 11px;
}
.tp-mem-name {
  color: var(--muted, #a8a49c);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.tp-mem-track {
  height: 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.07);
  overflow: hidden;
}
.tp-mem-bar {
  height: 100%;
  border-radius: 999px;
  background: #a8a29e;
  transition: width var(--tp-dur-state) var(--tp-ease-out);
}
.tp-mem-bar.is-hub { background: #10b981; }
.tp-mem-bar.is-gui { background: #3b82f6; }
.tp-mem-bar.is-dot { background: #f59e0b; }
.tp-mem-bar.is-session { background: #d6d3d1; }
.tp-mem-val {
  font-family: var(--font-mono, Consolas, monospace);
  font-size: 11px;
  text-align: right;
  font-variant-numeric: tabular-nums;
  color: var(--text, #e6e4de);
}

/* Chat area status bar compaction indicator (A08 / A17 compliant) */
.composer-compact-status {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  font-family: var(--font-mono, Consolas, monospace);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.01em;
  background: rgba(245, 158, 11, 0.14);
  color: #fbbf24;
  border: 1px solid rgba(245, 158, 11, 0.28);
  transition: opacity var(--tp-dur-state) var(--tp-ease-out), transform var(--tp-dur-state) var(--tp-ease-out);
}
.composer-compact-status.is-async {
  background: rgba(16, 185, 129, 0.12);
  color: #6ee7b7;
  border-color: rgba(16, 185, 129, 0.24);
  animation: tp-async-calm 3.2s ease-in-out infinite;
}
.composer-compact-status::before {
  content: "";
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
}
@keyframes tp-async-calm {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.55; }
}
@media (prefers-reduced-motion: reduce) {
  .tp-dot, .tp-run-pill, .tp-kpi, .tp-mem-bar, .composer-compact-status {
    transition: none;
  }
  .composer-compact-status.is-async {
    animation: none;
  }
}
`;
