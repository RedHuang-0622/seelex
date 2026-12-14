import test from "node:test";
import assert from "node:assert/strict";
import { formatBrowserStateLabel, normalizeCursorPercent } from "./page-browser.js";

test("formatBrowserStateLabel 映射状态与动作说明", () => {
  assert.equal(formatBrowserStateLabel("clicking", "点击登录"), "正在点击 · 点击登录");
  assert.equal(formatBrowserStateLabel("waiting_human", ""), "等待人工接管");
  assert.equal(formatBrowserStateLabel("unknown", ""), "就绪");
});

test("normalizeCursorPercent 兼容归一化与像素坐标并钳制在 [0%, 100%]", () => {
  assert.deepEqual(normalizeCursorPercent({ x: 640, y: 400, viewport_w: 1280, viewport_h: 800 }), {
    left: "50.00%",
    top: "50.00%",
  });
  assert.deepEqual(normalizeCursorPercent({ x: 0.25, y: 0.75, viewport_w: 1280, viewport_h: 800 }), {
    left: "25.00%",
    top: "75.00%",
  });
  assert.deepEqual(normalizeCursorPercent({ x: 9999, y: -50, viewport_w: 1280, viewport_h: 800 }), {
    left: "100.00%",
    top: "0.00%",
  });
});
