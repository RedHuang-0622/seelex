// terminal-right-dock.test.mjs — 终端入口与宿主契约（2026-12-11 页面体系收尾）。
//
// 用户现场反馈「终端依旧是旧页面」后，终端从「右栏停靠子页」改成**第七个内置页**：
//   · dock-layout.js 不再把 terminal 当视图（VIEW_META / DEFAULT_DOCK_STATE / viewPanels）；
//   · #terminal-panel 仍是 index.html 里的节点（id 是控制器身份），但由 page-terminal.js
//     在页面挂载时整节点搬进 .right-page，关页归还；
//   · 浮岛「终端」入口与 Ctrl+7 统一走 showRightPage("terminal")。
//
// 判据读源码 + 纯函数导出，不 import app.js（依赖 window）。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const html = await readFile(new URL("./index.html", import.meta.url), "utf8");
const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");

test("terminal is not a dock view anymore", () => {
  // 2026-12-11 M1：停靠布局整体退役（对话/轨迹合成会话页），terminal 由页面体系承载。
  assert.doesNotMatch(app, /terminal:\s*elements\["terminal-panel"\]/);
  assert.doesNotMatch(app, /from\s+["']\.\/dock-layout\.js["']/);
  assert.doesNotMatch(html, /id="right-tabs"/, "旧右栏停靠页签条已删除");
});

test("terminal panel source node stays inside the right dock host", () => {
  const rightHostStart = html.indexOf('<div id="right-host"');
  const rightHostEnd = html.indexOf("</aside>", rightHostStart);
  const terminalIndex = html.indexOf('<div id="terminal-panel"', rightHostStart);
  const mainEnd = html.indexOf("</main>");
  const oldTerminal = html.indexOf('<div id="terminal-panel"', 0);

  assert.ok(rightHostStart >= 0 && rightHostEnd > rightHostStart);
  assert.ok(terminalIndex > rightHostStart && terminalIndex < rightHostEnd);
  assert.ok(oldTerminal > mainEnd || oldTerminal === terminalIndex);
  assert.match(
    html.slice(terminalIndex, terminalIndex + 260),
    /data-right-panel="terminal"/
  );
});

test("terminal page fills the page host instead of consuming main-column height", () => {
  assert.match(
    css,
    /\.right-page\s*>\s*#terminal-panel\s*\{[^}]*height:\s*100%[^}]*min-height:\s*0/s
  );
  assert.doesNotMatch(
    css,
    /#terminal-panel\s*\{[^}]*height:\s*var\(--terminal-h/s
  );
});

test("terminal entry and panel callbacks go through the page registry", () => {
  const branchAt = app.indexOf("[data-right-terminal]");
  assert.ok(branchAt >= 0, "app.js 必须接线 data-right-terminal");
  const branch = app.slice(branchAt, branchAt + 700);
  assert.match(branch, /showRightPage\("terminal"\)/);
  assert.doesNotMatch(branch, /revealView\("terminal"\)/);
  assert.doesNotMatch(branch, /setRightPagesSurface\(false\)/);

  assert.match(app, /reveal:\s*\(\)\s*=>\s*showRightPage\("terminal"\)/);
  assert.match(app, /dismiss:\s*\(\)\s*=>\s*showRightPage\("status"\)/);
  assert.match(app, /isActive:\s*\(\)\s*=>\s*rightPages\.activeId\(\)\s*===\s*"terminal"/);
  assert.match(app, /activeId === "terminal" && !terminalPanel\.state\(\)\.open/);
});
