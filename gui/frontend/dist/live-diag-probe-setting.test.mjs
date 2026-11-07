// 顶栏会话探针只在 `probe-*` 构建可见；用户可在「设置 → 应用」关闭显示。
// 关闭只影响 DOM 挂载，诊断数据仍保留在 window.__seelexLiveDiag。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  LIVE_DIAG_PROBE_STORAGE_KEY,
  liveDiagProbeVisible,
} from "./live-diag.js";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

test("探针显隐只认探针构建，默认显示，可持久关闭", () => {
  assert.equal(LIVE_DIAG_PROBE_STORAGE_KEY, "seelex.live-diag.visible");
  assert.equal(liveDiagProbeVisible("probe-regression", null), true);
  assert.equal(liveDiagProbeVisible("probe-regression", "off"), false);
  assert.equal(liveDiagProbeVisible("probe-regression", "unexpected"), true);
  assert.equal(liveDiagProbeVisible("v0.1.2", null), false);
  assert.equal(liveDiagProbeVisible("v0.1.2", "on"), false);
});

test("设置弹窗提供探针开关，app 接线即时移除/重新挂载角标", async () => {
  const html = await read("index.html");
  const app = await read("app.js");
  const modal = html.match(/<div id="settings-modal"[\s\S]*?\n  <\/div>/)?.[0] || "";

  assert.match(modal, /id="live-diag-probe-setting-section"/);
  assert.match(modal, /id="live-diag-probe-enabled-setting"[^>]*type="checkbox"/);
  assert.match(modal, /仅.*探针构建/);
  assert.match(app, /"live-diag-probe-setting-section", "live-diag-probe-enabled-setting"/);
  assert.match(app, /localStorage\.setItem\(LIVE_DIAG_PROBE_STORAGE_KEY/);
  assert.match(app, /liveDiag\.badge\.remove\(\)/);
  assert.match(app, /mountLiveDiagProbe\(\)/);
});
