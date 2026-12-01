import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

// right-dock-redesign.test.mjs —— 锁住 SeelexAgent ↔ Dots 形态切换、右栏三大子页扁平布局、
// 工作台分页与概览悬浮窗的接线契约（2026-11-24）。

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

test("顶栏具备 SeelexAgent ↔ Dots 切换与 #mode=dots 重定向接线", async () => {
  const html = await read("index.html");
  const app = await read("app.js");
  assert.ok(html.includes('id="workspace-mode-switch"'), "index.html 必须有顶栏形态切换按钮");
  assert.ok(html.includes('id="right-overview-toggle"'), "index.html 必须有概览悬浮窗开关");
  assert.ok(app.includes('resolveInitialLeftPage'), "app.js 必须解析 #mode=dots / ?mode=dots 重定向");
  assert.ok(app.includes('#mode=dots'), "app.js 必须支持 #mode=dots 重定向");
  assert.ok(app.includes('dataset.workspaceMode'), "app.js 必须同步 html[data-workspace-mode]");
});

test("右栏概览悬浮窗与三大子页分页完整接线（零 emoji）", async () => {
  const html = await read("index.html");
  const app = await read("app.js");
  const css = await read("styles.css");

  for (const id of [
    'id="right-overview-capsule"',
    'id="right-overview-popover"',
    'id="workbench-pane-tabs"',
    // v30：Dot 的看板不再寄生在 workeragent 的工作台页里，改由 #dot-dock 承载
    // （三个页签：群聊 Todo / Dot Todo / Worker 指针）。
    'id="dot-dock"',
    'id="dot-dock-tabs"',
    'id="dot-group-todo"',
    'id="dot-dot-todo"',
    'id="dot-workers"'
  ]) {
    assert.ok(html.includes(id), `index.html 缺少 ${id}`);
  }
  // 反向钉子：dot 数据不得再注入 workeragent 的状态页/工作台页。
  for (const retired of ['id="dot-right-overview"', 'id="dot-right-pointers-section"', 'id="dot-task-board-section"']) {
    assert.ok(!html.includes(retired), `${retired} 已退场：Dot 看板只在 #dot-dock 出现`);
  }
  assert.ok(!html.includes('id="right-overview-nav"'), "展开侧边栏的状态子页不得重复渲染子页导航列表");
  assert.ok(!/<div id="right-overview-capsule"[^>]*role="group"/.test(html), "胶囊容器不得带 role=group（防止被 Pico 撑满 100% 宽度）");
  const mainEnd = html.indexOf("</main>");
  const rightAsideStart = html.indexOf('<aside class="right-panel panel">');
  const popStart = html.indexOf('id="right-overview-popover"');
  const capStart = html.indexOf('id="right-overview-capsule"');
  assert.ok(popStart > 0 && popStart < mainEnd && popStart < rightAsideStart, "浮岛概览必须位于 main.workspace 内、right-panel 之外");
  assert.ok(capStart > 0 && capStart < mainEnd && capStart < rightAsideStart, "缩略胶囊必须位于 main.workspace 内、right-panel 之外");

  for (const jump of [
    'data-right-jump="code:changes"',
    'data-right-jump="code:worktree"',
    'data-right-jump="code:gitlog"',
    'data-right-jump="terminal"',
    'data-right-jump="workbench:todo"',
    'data-right-jump="workbench:subagent"',
    'data-right-jump="workbench:task"',
    'data-right-jump="dot-workers"'
  ]) {
    assert.ok(html.includes(jump), `概览快捷入口缺少 ${jump}`);
  }
  assert.ok(app.includes("setWorkbenchSubpage("), "app.js 必须接线工作台分页");
  assert.ok(app.includes("syncDotPanels("), "app.js 必须同步 Dot 左栏运维/会话与右栏三页");
  assert.ok(app.includes("applyDotDock("), "app.js 必须按形态切换 #dot-dock / #right-host");
  assert.ok(app.includes("setRightMode("), "app.js 必须接线三态互斥 setRightMode(capsule|island|docked)");
  assert.ok(app.includes("openDotCreateInStage(") && app.includes("renderDotCreateStage("), "新建 Dot 必须在中栏 #dot-ops-stage 渲染宽敞表单（不挤在左侧栏）");

  assert.match(css, /\.right-overview-popover\s*\{[^}]*z-index:\s*var\(--layer-menu\)/, "悬浮窗 z-index 走 --layer-menu token");
  assert.match(css, /html\[data-right-mode="docked"\]\s+\.right-overview-popover[\s\S]*?display:\s*none\s*!important/, "展开侧边栏态必须隐藏浮岛概览");
  assert.match(css, /html\[data-right-mode="island"\]\s+\.right-panel[\s\S]*?display:\s*none\s*!important/, "浮岛概览态必须隐藏展开侧边栏");
  assert.match(css, /html\[data-right-mode="capsule"\]\s+\.right-panel[\s\S]*?display:\s*none\s*!important/, "缩略胶囊态必须隐藏展开侧边栏");
  assert.match(css, /\.right-tabpanel\s+\.collapse-section\s*\{[^}]*border:\s*0/, "右栏折叠块去嵌套卡片边框");
  assert.match(css, /\.right-tabpanel\[data-right-panel="code"\]\s+\.code-pane\s*\{[^}]*border:\s*0/, "资源管理器去嵌套卡片边框");

  // 概览悬浮窗段落零 emoji
  const popSlice = html.slice(popStart, popStart + 1800);
  assert.ok(!/[⏹▶📋🔗🗑⚙⏰⚠]/u.test(popSlice), "概览悬浮窗不得含 emoji");
});
