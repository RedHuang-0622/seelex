// conversation-page.test.mjs — 会话页（对话 / 轨迹 页内分段）与 dock 布局退役的
// 结构门禁（2026-12-11 M1，对应 docs/2026-12-11-main-agent-tree-and-region-pages
// plan.md §3 D2 / §4 M1）。
//
// 判据：
//   · 对话与轨迹是**同一个会话页**的两种模式（页内分段控件），不是两个停靠视图；
//   · 模式判据只有一处 `state.conversationMode`，持久化键 `seelex.conversation.mode`；
//     切换只改 `#conversation-shell` / `#trajectory` 显隐与 aria-selected；
//   · `dock-layout.js` 已退役：文件不存在，仓库内零 import；
//   · 旧停靠符号（停靠状态、页签渲染、跨区置换、旧 localStorage 键）在 app.js 零残留。
//
// 判据只读源码（app.js / index.html / styles.css 与同目录 JS），不 import app.js：
// app.js 依赖 window，node --test 里起不来（与其它零引用门禁同一手法）。

import assert from "node:assert/strict";
import { readdir, readFile, stat } from "node:fs/promises";
import test from "node:test";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");
const SELF = "conversation-page.test.mjs";

test("dock-layout 已退役：文件不存在且同目录零 import", async () => {
  await assert.rejects(
    stat(new URL("./dock-layout.js", import.meta.url)),
    /ENOENT/,
    "dock-layout.js 必须已删除，不能留下第二套视图表"
  );

  const files = (await readdir(new URL("./", import.meta.url)))
    .filter(name => (name.endsWith(".js") || name.endsWith(".mjs")) && name !== SELF);
  const importers = [];
  for (const name of files) {
    const source = await read(name);
    if (/from\s+["']\.\/dock-layout\.js["']|import\(\s*["']\.\/dock-layout\.js["']\s*\)/.test(source)) {
      importers.push(name);
    }
  }
  assert.deepEqual(importers, [], `这些文件仍在 import dock-layout.js：${importers.join(", ")}`);
});

test("会话页只有一个视图语义：#conversation-tabs 是页内分段控件", async () => {
  const html = await read("index.html");
  const nav = html.match(/<nav[^>]+id="conversation-tabs"[^>]*>[\s\S]*?<\/nav>/)?.[0] || "";
  assert.ok(nav, "index.html 必须保留 #conversation-tabs 宿主");
  assert.match(nav, /role="tablist"/, "分段控件必须是 tablist");
  assert.doesNotMatch(nav, /draggable=/, "页内分段不再可拖拽，不得留 draggable");

  const modes = [...nav.matchAll(/data-conversation-mode="([^"]+)"/g)].map(match => match[1]);
  assert.deepEqual(modes, ["chat", "trajectory"], "分段控件必须恰好两个模式按钮：对话 / 轨迹");

  const chat = nav.match(/<button[^>]*data-conversation-mode="chat"[^>]*>/)?.[0] || "";
  const trajectory = nav.match(/<button[^>]*data-conversation-mode="trajectory"[^>]*>/)?.[0] || "";
  assert.match(chat, /role="tab"/);
  assert.match(trajectory, /role="tab"/);
  assert.match(chat, /aria-selected="true"/, "默认模式是对话");
  assert.match(trajectory, /aria-selected="false"/);
  assert.ok(nav.includes("对话") && nav.includes("轨迹"), "按钮文案必须是 对话 / 轨迹");

  // 右栏旧停靠页签条已退役（右栏页面体系在 #right-pages-tabs）。
  assert.doesNotMatch(html, /id="right-tabs"/, "#right-tabs 只服务旧停靠页签，已随 dock 退役删除");
});

test("app.js 不再保留 dock 布局符号，模式判据只有 conversationMode 一处", async () => {
  const app = await read("app.js");

  for (const retired of [
    "dockState",
    "renderTabBars",
    "renderTabBar(",
    "applyDockState",
    "bindDockTabs",
    "setDockTab",
    "readDockState",
    "persistDockState",
    "isViewActive",
    "swapViews",
    "normalizeDockState",
    "pageIdForLegacyView",
    "seelex.dock.v1"
  ]) {
    assert.equal(app.includes(retired), false, `app.js 不得再出现停靠布局符号：${retired}`);
  }
  assert.doesNotMatch(app, /state\.(tab|rightTab)\b/, "只服务 dock 的 state.tab / state.rightTab 必须删除");
  assert.doesNotMatch(app, /dock-layout\.js/, "app.js 不得再 import dock-layout.js");
  assert.doesNotMatch(app, /mainShowsSession/, "会话页两种模式都在主区，composer 不再有按模式隐藏的判据");

  assert.match(app, /conversationMode/, "模式状态必须叫 conversationMode");
  assert.match(app, /"seelex\.conversation\.mode"/, "模式持久化键必须是 seelex.conversation.mode");
  assert.match(app, /function setConversationMode\(/, "切换入口必须收敛到 setConversationMode");
  assert.match(app, /function applyConversationMode\(/, "落态入口必须收敛到 applyConversationMode");
  assert.match(app, /function isTrajectoryMode\(/, "轨迹判据必须只有 isTrajectoryMode 一处");
  assert.match(app, /active\s*=\s*isTrajectoryMode\(\)/, "renderTrajectory 的默认 active 必须读会话页模式");
  assert.doesNotMatch(app, /revealView\("trajectory"\)/, "轨迹入口改为 setConversationMode(\"trajectory\")");

  const revealCalls = (app.match(/setConversationMode\("trajectory"\)/g) || []).length;
  assert.ok(revealCalls >= 2, `工具抽屉与 chip 两个轨迹入口都必须切模式，实际 ${revealCalls} 处`);
});

test("切换模式只改显隐与 aria-selected，不重播视图动效", async () => {
  const app = await read("app.js");
  const start = app.indexOf("function applyConversationMode");
  const end = app.indexOf("function setConversationMode");
  assert.ok(start >= 0 && end > start, "applyConversationMode 必须存在且在 setConversationMode 之前");
  const body = app.slice(start, end);
  assert.match(body, /conversation-shell/, "必须切换 #conversation-shell");
  assert.match(body, /elements\.trajectory/, "必须切换 #trajectory");
  assert.match(body, /aria-selected/, "必须同步 aria-selected");
  assert.match(body, /classList\.toggle\("hidden"/, "切换只落 hidden 显隐");
  assert.doesNotMatch(body, /setAnimatedViewVisibility/, "页内模式切换不得复用停靠视图的入场/退场动效");
});
