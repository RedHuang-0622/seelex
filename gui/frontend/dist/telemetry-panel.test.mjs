import assert from "node:assert/strict";
import test from "node:test";

import {
  DEFAULT_TELEMETRY_CONFIG,
  TELEMETRY_PANEL_CSS,
  compactionStatusBadge,
  normalizeTelemetryConfig,
  renderStatusTelemetryPanel,
} from "./telemetry-panel.js";

test("监控关闭时状态面板显示零占用提示，不渲染假数据卡片", () => {
  const html = renderStatusTelemetryPanel({}, false, { ...DEFAULT_TELEMETRY_CONFIG, enabled: false }, null);
  assert.match(html, /data-telemetry-state="off"/);
  assert.match(html, /独立外挂进程未启动/);
  assert.doesNotMatch(html, /tp-kpi-grid/);
});

test("监控开启时按用户勾选渲染 KPI 与进程/会话内存条", () => {
  const cfg = normalizeTelemetryConfig({
    enabled: true,
    metrics: ["ttft", "cache_hit", "running_sessions", "lru_pool", "hub_mem", "gui_mem", "dot_mem", "per_session_mem"],
  });
  const sample = {
    seq: 12,
    ttft_ms: 412,
    cache_hit_pct: 97.6,
    running_sessions: 2,
    lru_pool: { current: 5, limit: 8 },
    memory: { hub_mb: 28.4, gui_mb: 118.2, dot_mb: 42.6, sessions_mb: { "sess-alpha": 54.1 } },
  };
  const html = renderStatusTelemetryPanel({}, true, cfg, sample);
  assert.match(html, /412/);
  assert.match(html, /97\.6/);
  assert.match(html, /5 \/ 8/);
  assert.match(html, /seelex-hub/);
  assert.match(html, /seelex-gui/);
  assert.match(html, /dot-sessiond/);
  assert.match(html, /sess-alpha/);
});

test("对话区压缩状态徽标区分主动 compacting 与被动无感 async compact", () => {
  const passive = compactionStatusBadge({ state: "running", origin: "passive" });
  assert.equal(passive.visible, true);
  assert.equal(passive.label, "async compact");
  assert.equal(passive.mode, "async");

  const active = compactionStatusBadge({ state: "running", origin: "manual" });
  assert.equal(active.visible, true);
  assert.equal(active.label, "compacting");
  assert.equal(active.mode, "active");

  const done = compactionStatusBadge({ state: "done", origin: "passive" });
  assert.equal(done.visible, false);
});

test("动效样式遵守 ui-polish 与前端宪法：包含 prefers-reduced-motion 且无 transition: all", () => {
  assert.match(TELEMETRY_PANEL_CSS, /prefers-reduced-motion:\s*reduce/);
  assert.doesNotMatch(TELEMETRY_PANEL_CSS, /transition:\s*all/);
});
