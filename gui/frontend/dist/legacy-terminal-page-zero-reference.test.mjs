// legacy-terminal-page-zero-reference.test.mjs — 终端从「旧停靠子页」迁成第七个
// 内置页的零引用门禁（2026-12-11 用户现场：「终端依旧是旧页面」）。
//
// 判据（对应 docs/2026-12-11-right-pages-refactor/plan.md §1.2 页面模型）：
//   · 终端不再是 dock 视图：dock-layout.js 的 VIEW_META / DEFAULT_DOCK_STATE 不含
//     terminal；app.js 不再按停靠视图搬动 #terminal-panel、不再 revealView("terminal")；
//   · 终端是页面：right-pages.js 注册 `terminal` + `Ctrl+7`，页面模块只搬节点、
//     不重写任何终端逻辑（不引 xterm / 不订阅 seelex:terminal / 不调 invoke）；
//   · 浮岛终端入口走 showRightPage("terminal")，不再切回旧停靠面。
//
// 判据只读源码文件（index.html / app.js / styles.css / right-pages.js /
// dock-layout.js / page-terminal.js），不 import app.js：app.js 依赖 window，
// node --test 里起不来（与其它零引用门禁同一手法）。

import assert from "node:assert/strict";
import { readFile, stat } from "node:fs/promises";
import test from "node:test";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

test("终端不再是 dock 视图：停靠布局模块已退役，app.js 不再 import", async () => {
  // 2026-12-11 M1：对话/轨迹合成会话页后，dock-layout.js 整体退役。
  await assert.rejects(
    stat(new URL("./dock-layout.js", import.meta.url)),
    /ENOENT/,
    "dock-layout.js 必须已删除（终端更不可能是它的视图）"
  );
  const app = await read("app.js");
  assert.doesNotMatch(app, /from\s+["']\.\/dock-layout\.js["']/, "app.js 不得再 import 停靠布局");
});

test("app.js 不再使用终端停靠回调（revealView / setRightPagesSurface(false) / 面板搬动）", async () => {
  const app = await read("app.js");
  assert.equal(app.includes('revealView("terminal")'), false, "不得再 revealView(\"terminal\")");
  assert.equal(app.includes("setRightPagesSurface(false)"), false, "不得再切回旧停靠面");
  assert.equal(app.includes('if (view === "terminal")'), false, "runViewActivation 不得再有 terminal 停靠分支");
  assert.doesNotMatch(app, /terminal:\s*elements\["terminal-panel"\]/, "viewPanels 不得再登记终端停靠面板");
});

test("app.js 的终端入口与面板回调改为页面语义", async () => {
  const app = await read("app.js");

  // 浮岛「终端」行：先切右栏三态，再开终端页；不再切容器角色。
  const branchAt = app.indexOf("[data-right-terminal]");
  assert.ok(branchAt >= 0, "app.js 必须接线 data-right-terminal");
  const branch = app.slice(branchAt, branchAt + 700);
  assert.match(branch, /showRightPage\("terminal"\)/, "浮岛终端入口必须打开终端页");
  assert.doesNotMatch(branch, /revealView\("terminal"\)/, "浮岛终端入口不得再 revealView");
  assert.doesNotMatch(branch, /setRightPagesSurface\(false\)/, "浮岛终端入口不得再切回旧停靠面");

  // 控制器回调：reveal / dismiss / isActive 全部走页面体系。
  assert.match(app, /reveal:\s*\(\)\s*=>\s*showRightPage\("terminal"\)/);
  assert.match(app, /dismiss:\s*\(\)\s*=>\s*showRightPage\("status"\)/);
  assert.match(app, /isActive:\s*\(\)\s*=>\s*rightPages\.activeId\(\)\s*===\s*"terminal"/);

  // 页面挂载后创建 xterm：onChange 在终端页激活且面板未展开时打开它。
  assert.match(app, /activeId === "terminal" && !terminalPanel\.state\(\)\.open/, "终端页挂载后必须按需 open");
  assert.match(app, /terminalPanel\.open\(\)/, "终端的创建仍走既有控制器");
});

test("终端是第七个内置页：注册表含 terminal + Ctrl+7，旧视图映射已无运行时面", async () => {
  const pages = await read("right-pages.js");
  assert.match(pages, /import \{ mount as mountTerminal \} from "\.\/page-terminal\.js"/);
  assert.match(pages, /id: "terminal", title: "终端", icon: "terminal", shortcut: "Ctrl\+7"/);
  assert.equal(pages.includes("pageIdForLegacyView"), false, "旧视图适配不得回到 right-pages.js");
  // F4 归零：兼容层已删除，终端页只按页面 id 解析，不再有旧视图 → 页面 id 的映射。
  await assert.rejects(
    stat(new URL("./compat.js", import.meta.url)),
    /ENOENT/,
    "旧视图适配层必须已删除（运行时不消费）"
  );
});

test("page-terminal.js 复用接管工厂，只声明源节点，不重写任何终端逻辑", async () => {
  const source = await read("page-terminal.js");
  // 注释里点名既有控制器/事件不算实现；判据只扫代码本体。
  const code = source.replace(/\/\*[\s\S]*?\*\//g, "").replace(/\/\/.*$/gm, "");
  // 节点身份与搬动/归还是 page-factory.js 的唯一实现；本页只声明源节点与页面语义。
  assert.match(code, /createAdoptedNodePage/);
  assert.match(code, /sourceId:\s*"terminal-panel"/);
  assert.match(code, /className:\s*""/);
  // 不建第二份终端：不引控制器、不碰 xterm、不订阅事件、不调后端端口。
  for (const forbidden of [
    "createTerminalPanel",
    "terminal-panel.js",
    "xterm",
    "EventsOn",
    "invoke(",
    "seelex:terminal"
  ]) {
    assert.equal(code.includes(forbidden), false, `page-terminal.js 不得重写终端逻辑：${forbidden}`);
  }
});

test("终端面板仍留在右栏宿主作为页面源节点，但不再是 tabpanel 形态", async () => {
  const html = await read("index.html");
  const rightHostAt = html.indexOf('<div id="right-host"');
  const terminalAt = html.indexOf('<div id="terminal-panel"', rightHostAt);
  assert.ok(rightHostAt >= 0 && terminalAt > rightHostAt, "终端面板源节点仍在 #right-host 内");
  const tag = html.slice(terminalAt, html.indexOf(">", terminalAt) + 1);
  assert.ok(tag.includes('data-right-panel="terminal"'), "终端面板章节标识保留");
  assert.ok(tag.includes('id="terminal-panel"'), "节点 id 是控制器绑定的身份，不得改");
  assert.doesNotMatch(tag, /role="tabpanel"/, "终端已是页面，不再以 tabpanel 形态参与 dock");
  assert.doesNotMatch(tag, /right-tabpanel/, "不得再挂停靠子页类");
});

test("页面段有终端页几何，旧「页面模式不隐藏终端」补丁退场", async () => {
  const css = await read("styles.css");
  const start = css.indexOf("right-pages:begin");
  const end = css.indexOf("right-pages:end");
  assert.ok(start >= 0 && end > start);
  const section = css.slice(start, end);
  assert.match(section, /\.right-page\s*>\s*#terminal-panel\s*\{[^}]*height:\s*100%/, "终端页必须在页面宿主内填满");
  assert.equal(section.includes(":not(#terminal-panel)"), false, "终端不再是停靠子页，旧例外补丁必须退场");
});
