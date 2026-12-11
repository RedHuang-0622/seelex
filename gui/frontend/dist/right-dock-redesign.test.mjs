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

test("右栏概览悬浮窗与页面/停靠子页接线完整（零 emoji）", async () => {
  const html = await read("index.html");
  const app = await read("app.js");
  const css = await read("styles.css");
  const page = await read("page-workbench.js");

  for (const id of [
    'id="right-overview-capsule"',
    'id="right-overview-popover"',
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
  // R9：旧工作台面板与它的分页宿主已删，工作台读面由页面模块承载。
  assert.equal(html.includes('id="workbench-pane-tabs"'), false, "旧工作台分页宿主必须删除");
  assert.match(page, /renderGoalPanel\(/, "工作台页必须渲染目标分区");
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

  // 2026-12-11 右栏页面体系（R1）：快捷入口改指新页面 id；Dot 看板走 data-dot-jump，
  // 终端仍是停靠子页（裸属性 data-right-terminal），不再伪装成页面跳转。
  for (const jump of [
    'data-right-jump="git"',
    'data-right-jump="files"',
    'data-right-jump="workbench"',
    'data-right-jump="subagent"',
    'data-dot-jump="dot-workers"',
    'data-dot-jump="dot-todo"',
    'data-right-terminal'
  ]) {
    assert.ok(html.includes(jump), `概览快捷入口缺少 ${jump}`);
  }
  assert.equal(app.includes("setWorkbenchSubpage("), false, "旧工作台分页接线必须删除（页面自带分区）");
  assert.ok(app.includes("showRightPage("), "app.js 必须把旧子页激活落到页面体系");
  assert.ok(app.includes("syncDotPanels("), "app.js 必须同步 Dot 左栏运维/会话与右栏三页");
  assert.ok(app.includes("applyDotDock("), "app.js 必须按形态切换 #dot-dock / #right-host");
  assert.ok(app.includes("setRightMode("), "app.js 必须接线三态互斥 setRightMode(capsule|island|docked)");
  assert.ok(app.includes("openDotCreateInStage(") && app.includes("renderDotCreateStage("), "新建 Dot 必须在中栏 #dot-ops-stage 渲染宽敞表单（不挤在左侧栏）");

  assert.match(css, /\.right-overview-popover\s*\{[^}]*z-index:\s*var\(--layer-menu\)/, "悬浮窗 z-index 走 --layer-menu token");
  assert.match(css, /html\[data-right-mode="docked"\]\s+\.right-overview-popover[\s\S]*?display:\s*none\s*!important/, "展开侧边栏态必须隐藏浮岛概览");
  assert.match(css, /html\[data-right-mode="island"\]\s+\.right-panel[\s\S]*?display:\s*none\s*!important/, "浮岛概览态必须隐藏展开侧边栏");
  assert.match(css, /html\[data-right-mode="capsule"\]\s+\.right-panel[\s\S]*?display:\s*none\s*!important/, "缩略胶囊态必须隐藏展开侧边栏");
  // R9：旧 status / workbench / code 三个 tabpanel 都已删除；资源页与 Git 页由
  // right-pages.js 的页面模块承载，旧资源管理器面板样式随外壳一起退场。
  assert.equal(css.includes('data-right-panel="code"'), false, "旧资源管理器面板样式必须随 R9 删除");
  assert.ok(css.includes(".code-split.is-preview-open"), "资源页仍复用既有 .code-split 四态");

  // 概览悬浮窗段落零 emoji
  const popSlice = html.slice(popStart, popStart + 1800);
  assert.ok(!/[⏹▶📋🔗🗑⚙⏰⚠]/u.test(popSlice), "概览悬浮窗不得含 emoji");
});
