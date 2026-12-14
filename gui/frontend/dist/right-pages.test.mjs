// right-pages.test.mjs — 右栏「可开可关的子页体系」契约测试（R1 骨架与路由）。
//
// 判据只认 right-pages.js 的注册表与控制器，不读 app.js：页面清单若在别处再写
// 一份，这里会因未知 id 回落 status 而失败。DOM 用最小替身驱动真实控制流
// （与 file-preview-render.test.mjs 同一手法），不依赖 jsdom。
//
// 红测对应 docs/2026-12-11-right-pages-refactor/plan.md §3.2 的 D1 / D8：
//   D1 右栏是子页不是页面、资源与 Git 挤在同一子页页签 → 六个内置页 + 可关页签 + 起始引导；
//   D8 副页面让位无实现 → 让位是类切换，页面段不含 width/height/margin 过渡。

import assert from "node:assert/strict";
import test from "node:test";
import { readdir, readFile, stat } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import {
  BUILTIN_PAGES,
  createRightPages,
  isBuiltinPage,
  pageIdForShortcut,
  requestPage,
  resolvePage
} from "./right-pages.js";

const DIR = dirname(fileURLToPath(import.meta.url));

class FakeClassList {
  constructor() {
    this.names = new Set();
  }
  add(...list) {
    for (const name of list) this.names.add(name);
  }
  remove(...list) {
    for (const name of list) this.names.delete(name);
  }
  toggle(name, force) {
    const on = force === undefined ? !this.names.has(name) : Boolean(force);
    if (on) this.names.add(name);
    else this.names.delete(name);
    return on;
  }
  contains(name) {
    return this.names.has(name);
  }
  get value() {
    return [...this.names].join(" ");
  }
}

class FakeElement {
  constructor(tag = "div", doc = null) {
    this.tagName = String(tag).toUpperCase();
    this.ownerDocument = doc;
    this.nodeType = 1;
    this.classList = new FakeClassList();
    this.children = [];
    this.parentNode = null;
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.style = { setProperty(k, v) { this[k] = v; }, removeProperty(k) { delete this[k]; } };
    this.textContent = "";
    this.hidden = false;
    this.draggable = false;
    this.type = "";
    this.disabled = false;
  }
  get childNodes() {
    return this.children;
  }
  get firstChild() {
    return this.children[0] || null;
  }
  append(...nodes) {
    for (const node of nodes) {
      if (typeof node === "string") continue;
      this.appendChild(node);
    }
  }
  replaceChildren(...nodes) {
    for (const child of [...this.children]) this.removeChild(child);
    this.append(...nodes);
  }
  querySelectorAll() {
    return [];
  }
  querySelector() {
    return null;
  }
  set className(value) {
    this.classList = new FakeClassList();
    for (const name of String(value).split(/\s+/).filter(Boolean)) this.classList.add(name);
  }
  get className() {
    return this.classList.value;
  }
  setAttribute(name, value) {
    this.attributes[name] = String(value);
    if (name.startsWith("data-")) {
      const key = name.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      this.dataset[key] = String(value);
    }
  }
  getAttribute(name) {
    return this.attributes[name] ?? null;
  }
  removeAttribute(name) {
    delete this.attributes[name];
    if (name.startsWith("data-")) {
      const key = name.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      delete this.dataset[key];
    }
  }
  appendChild(child) {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  insertBefore(child, reference) {
    if (child.parentNode) child.parentNode.removeChild(child);
    const index = this.children.indexOf(reference);
    child.parentNode = this;
    this.children.splice(index < 0 ? this.children.length : index, 0, child);
    return child;
  }
  removeChild(child) {
    const index = this.children.indexOf(child);
    if (index >= 0) this.children.splice(index, 1);
    child.parentNode = null;
    return child;
  }
  remove() {
    this.parentNode?.removeChild(this);
  }
  scrollIntoView(options) {
    this.scrolledInto = options;
  }
  addEventListener(type, handler) {
    this.listeners[type] = [...(this.listeners[type] || []), handler];
  }
  removeEventListener(type, handler) {
    this.listeners[type] = (this.listeners[type] || []).filter(item => item !== handler);
  }
  fire(type, extra = {}) {
    const event = {
      target: this,
      currentTarget: this,
      preventDefault() {},
      stopPropagation() {},
      ...extra
    };
    for (const handler of this.listeners[type] || []) handler(event);
    return event;
  }
}

function fakeDocument() {
  const doc = { createElement: tag => new FakeElement(tag, doc) };
  return doc;
}

function setup() {
  const doc = fakeDocument();
  const body = new FakeElement("body");
  const tabsHost = new FakeElement("div");
  const stackHost = new FakeElement("div");
  const pages = createRightPages({ doc, body, tabsHost, stackHost });
  return { doc, body, tabsHost, stackHost, pages };
}

function tabIds(tabsHost) {
  return tabsHost.children.map(tab => tab.dataset.pageId);
}

function findCloseButton(tab) {
  return tab.children.find(child => child.classList.contains("right-page-tab-close"));
}

// 页面数据只有一个推进口：app.js 每次渲染把同一份快照经 setModel 推进来，
// 页面拿到的 update(model) 就是这份快照；关闭页面必须调用 destroy（取消定时器），
// 页面不得自己订阅事件流或轮询快照。
test("setModel 把同一份快照推给已挂载页面，关闭时调用 destroy", () => {
  const { pages } = setup();
  const seen = [];
  const destroyed = [];
  const handle = id => ({
    update(model) {
      seen.push([id, model]);
    },
    destroy() {
      destroyed.push(id);
    }
  });

  pages.openPage("status", { title: "状态", mount: () => handle("status") });
  // 页面打开早于首个快照：此时不应收到空 model。
  assert.deepEqual(seen, []);
  const model = { snapshot: { revision: 7 } };
  pages.setModel(model);
  assert.deepEqual(seen, [["status", model]]);

  // 后开的页面立刻补一次当前 model，不需要自己拉。
  pages.openPage("git", { title: "Git", mount: () => handle("git") });
  assert.deepEqual(seen[seen.length - 1], ["git", model]);

  const next = { snapshot: { revision: 8 } };
  pages.setModel(next);
  assert.deepEqual(seen.map(([id]) => id), ["status", "git", "status", "git"]);
  assert.equal(pages.model(), next);

  pages.closePage("git");
  assert.deepEqual(destroyed, ["git"]);
});

// 页面之间打开另一个页面只有一入口：requestPage 转发给当前活动控制器，
// 页面模块（状态页 → 会话详情、Git 页 → diff）不引用 app.js、不新建控制器。
test("requestPage 转发给最后装配的控制器", () => {
  const first = setup();
  const second = setup();
  const opened = [];
  second.pages.openPage("status", { title: "状态", mount: () => ({ update() {}, destroy() {} }) });
  requestPage("chat:worker", { title: "Worker", mount: host => host.appendChild(new FakeElement("div")) });
  assert.deepEqual(second.pages.openIds(), ["status", "chat:worker"]);
  assert.deepEqual(first.pages.openIds(), [], "不得转发给旧控制器");
  assert.equal(opened.length, 0);
});

// 与浏览器一致地聚合子树文本（替身的 textContent 只记录自身文字）。
function textOf(node) {
  const own = node.textContent || "";
  return own + node.children.map(textOf).join("");
}

test("内置页注册表恰好是八个页面，未知跳转回落 status", () => {
  assert.deepEqual(
    BUILTIN_PAGES.map(page => page.id),
    ["status", "workbench", "files", "git", "subagent", "settings", "terminal", "browser"]
  );
  assert.ok(isBuiltinPage("git"));
  assert.ok(isBuiltinPage("settings"));
  assert.ok(isBuiltinPage("terminal"));
  assert.ok(isBuiltinPage("browser"));
  assert.ok(!isBuiltinPage("code:changes"));
  assert.equal(resolvePage("workbench:subagent"), "status");
  assert.equal(resolvePage("code:changes"), "status");
  assert.equal(resolvePage("git"), "git");
  assert.equal(resolvePage("settings"), "settings");
  assert.equal(resolvePage("terminal"), "terminal", "终端是页面，必须被路由解析");
  assert.equal(resolvePage("browser"), "browser", "后台浏览器是页面，必须被路由解析");
  // 快捷键 Ctrl+1…8 与注册表同源，不得在 app.js 另写一份页面清单。
  assert.deepEqual(
    ["1", "2", "3", "4", "5", "6", "7", "8"].map(pageIdForShortcut),
    ["status", "workbench", "files", "git", "subagent", "settings", "terminal", "browser"]
  );
});

test("openPage / activatePage / closePage 行为正确，页签带 ×", () => {
  const { tabsHost, stackHost, pages } = setup();
  pages.openPage("status");
  pages.openPage("workbench");
  assert.deepEqual(tabIds(tabsHost), ["status", "workbench"]);
  assert.equal(pages.activeId(), "workbench");

  const statusTab = tabsHost.children[0];
  assert.equal(findCloseButton(statusTab)?.textContent, "×", "每个页签必须带 ×");
  statusTab.fire("click");
  assert.equal(pages.activeId(), "status");
  // 页签条可横向滚动：激活/新开的页签必须自己滚进可视区。
  assert.deepEqual(statusTab.scrolledInto, { block: "nearest", inline: "nearest" });
  const workbenchBody = stackHost.children.find(node => node.dataset.pageId === "workbench");
  assert.equal(workbenchBody.hidden, true, "非激活页隐藏");
  const statusBody = stackHost.children.find(node => node.dataset.pageId === "status");
  assert.equal(statusBody.hidden, false, "激活页可见");

  pages.closePage("status");
  assert.deepEqual(tabIds(tabsHost), ["workbench"]);
  assert.equal(pages.activeId(), "workbench", "关闭激活页后回落到剩余的最后一页");
});

function collectVisibleRows(node, out = []) {
  for (const child of node?.children || []) {
    if (child.hidden) continue;
    if (child.classList?.contains("right-pages-guide-row")) out.push(child);
    else collectVisibleRows(child, out);
  }
  return out;
}

function findDescendant(node, predicate) {
  for (const child of node?.children || []) {
    if (predicate(child)) return child;
    const nested = findDescendant(child, predicate);
    if (nested) return nested;
  }
  return null;
}

function guideRows(guide) {
  return collectVisibleRows(guide);
}

test("全部关掉后显示起始引导页（八个页面 + Ctrl+1…8）", () => {
  const { tabsHost, stackHost, pages } = setup();
  pages.openPage("status");
  pages.openPage("git");
  pages.closePage("git");
  pages.closePage("status");

  assert.equal(tabsHost.children.length, 0, "全关后不得留空页签");
  const guide = stackHost.children.find(node => node.classList.contains("right-pages-guide"));
  assert.ok(guide, "全关后必须显示起始引导页");
  assert.equal(guide.hidden, false);
  const rows = guideRows(guide);
  assert.equal(rows.length, 8, "引导页列出八个内置页面");
  const text = rows.map(textOf).join(" ");
  for (const key of ["Ctrl+1", "Ctrl+2", "Ctrl+3", "Ctrl+4", "Ctrl+5", "Ctrl+6", "Ctrl+7", "Ctrl+8"]) {
    assert.ok(text.includes(key), `引导页缺少快捷键 ${key}`);
  }
  // 点引导行直接打开对应页面。
  rows[3].fire("click");
  assert.equal(pages.activeId(), "git");
  assert.equal(guide.hidden, true);
  // 第七行 = 终端页；第八行 = 后台浏览器页。
  rows[6].fire("click");
  assert.equal(pages.activeId(), "terminal");
  rows[7].fire("click");
  assert.equal(pages.activeId(), "browser");
});

// 起始引导的会话入口：session 存在时在七页之后追加「本项目主会话」，不存在时不得多一行。
// 项目名只取 current_workspace.name；root_path 永远不进引导。
function sessionSnapshot(extra = {}) {
  return {
    revision: 21,
    session: { id: "s1", name: "整理后端端口", status: "running" },
    current_workspace: { id: "w1", name: "flashMaker", root_path: "C:/private/secret-root" },
    ...extra
  };
}

test("有会话时起始引导在八页之后追加「本项目主会话」入口", async () => {
  const { stackHost, pages } = setup();
  pages.setModel({ snapshot: { revision: 1 } });
  pages.openPage("status");
  pages.closePage("status");

  const guide = stackHost.children.find(node => node.classList.contains("right-pages-guide"));
  assert.equal(guideRows(guide).length, 8, "无会话时只有八个内置页");

  pages.setModel({ snapshot: sessionSnapshot() });
  const rows = guideRows(guide);
  assert.equal(rows.length, 9, "有会话时必须在八页之后追加一行");
  const row = rows[8];
  assert.equal(row.dataset.page, "session:s1", "行 key 必须是 session:<id>");
  assert.ok(textOf(row).includes("本项目主会话"), "行标题必须是「本项目主会话」");
  const iconHost = row.children.find(child => child.classList.contains("right-pages-guide-icon"));
  assert.equal(iconHost?.dataset.icon, "message", "入口 icon 必须是 message");
  assert.ok(!textOf(guide).includes("secret-root"), "引导绝不能渲染 root_path");

  // 会话切换（或退出）时该行跟随唯一事实源更新。
  pages.setModel({ snapshot: sessionSnapshot({ session: { id: "s2", name: "另一个会话" } }) });
  assert.equal(guideRows(guide)[8].dataset.page, "session:s2");
  pages.setModel({ snapshot: { revision: 22 } });
  assert.equal(guideRows(guide).length, 8, "无当前会话时该行必须退场");

  const source = await readFile(join(DIR, "right-pages.js"), "utf8");
  assert.ok(source.includes("mountSessionPage(host"), "会话页 mount 必须走 page-status.js 的页面壳");
  assert.ok(!/\.root_path|\[["']root_path["']\]/.test(source), "right-pages.js 不得读取项目根路径");
});

test("点「本项目主会话」打开 session:<id> 页并激活，带 ×，关闭后引导行仍在", () => {
  const { tabsHost, stackHost, pages } = setup();
  pages.setModel({ snapshot: sessionSnapshot() });
  pages.openPage("status");
  pages.closePage("status");

  const guide = stackHost.children.find(node => node.classList.contains("right-pages-guide"));
  guideRows(guide)[8].fire("click");

  assert.deepEqual(pages.openIds(), ["session:s1"], "入口打开 session:<id> 页面");
  assert.equal(pages.activeId(), "session:s1");
  assert.equal(guide.hidden, true, "打开页面后起始引导隐藏");

  const tab = tabsHost.children[0];
  assert.equal(tab.dataset.pageId, "session:s1");
  assert.ok(textOf(tab).includes("本项目主会话"), "页签标题是「本项目主会话」");
  assert.ok(findCloseButton(tab), "会话页页签必须带 ×");
  assert.equal(tab.draggable, true, "会话页必须与其它页签一样可拖排序");

  // 与其它页签一致的拖排序。
  pages.openPage("git");
  const dataTransfer = { data: "", setData(_, value) { this.data = value; }, getData() { return this.data; } };
  tabsHost.children[0].fire("dragstart", { dataTransfer });
  tabsHost.children[1].fire("drop", { dataTransfer });
  assert.deepEqual(pages.openIds(), ["git", "session:s1"]);

  pages.closePage("session:s1");
  assert.deepEqual(pages.openIds(), ["git"], "关闭会话页只关掉这一页");
  pages.closePage("git");
  assert.equal(guide.hidden, false, "全关后起始引导回来");
  assert.equal(guideRows(guide).length, 9, "关闭后引导必须重建该行");
  assert.equal(guideRows(guide)[8].dataset.page, "session:s1");
});

test("页签 chips 拖拽排序后 DOM 顺序与页面顺序一致", () => {  const { tabsHost, pages } = setup();
  pages.openPage("status");
  pages.openPage("workbench");
  pages.openPage("files");

  const [statusTab, , filesTab] = tabsHost.children;
  const dataTransfer = { data: "", setData(_, value) { this.data = value; }, getData() { return this.data; } };
  statusTab.fire("dragstart", { dataTransfer });
  filesTab.fire("drop", { dataTransfer });

  assert.deepEqual(pages.openIds(), ["workbench", "files", "status"]);
  assert.deepEqual(tabIds(tabsHost), pages.openIds(), "页签 DOM 顺序必须等于页面顺序");
});

test("详情子页可开可关可拖，id 形如 chat:<subID>", () => {
  const { tabsHost, pages } = setup();
  const host = pages.openPage("chat:worker", { title: "Worker · 会话", mount: node => node.appendChild(new FakeElement("div")) });
  assert.ok(host);
  assert.equal(tabsHost.children[0].dataset.pageId, "chat:worker");
  assert.equal(textOf(tabsHost.children[0]).includes("Worker · 会话"), true);
  assert.ok(findCloseButton(tabsHost.children[0]));

  pages.openPage("git");
  const [chatTab, gitTab] = tabsHost.children;
  const dataTransfer = { data: "", setData(_, value) { this.data = value; }, getData() { return this.data; } };
  chatTab.fire("dragstart", { dataTransfer });
  gitTab.fire("drop", { dataTransfer });
  assert.deepEqual(pages.openIds(), ["git", "chat:worker"]);
  assert.deepEqual(tabIds(tabsHost), ["git", "chat:worker"]);

  pages.closePage("chat:worker");
  assert.deepEqual(pages.openIds(), ["git"]);
});

test("让位是类切换，页面段不含 width / height / margin 过渡", async () => {
  const { body, pages } = setup();
  assert.equal(body.classList.contains("is-pane-wide"), false);
  pages.toggleWide();
  assert.equal(body.classList.contains("is-pane-wide"), true, "展开让位必须是 body 类切换");
  pages.toggleWide();
  assert.equal(body.classList.contains("is-pane-wide"), false);

  const source = await readFile(join(DIR, "right-pages.js"), "utf8");
  // reduced-motion 判据只在 motion.js：页面模块导入它，不得自己写 matchMedia。
  assert.ok(source.includes('from "./motion.js"'), "right-pages.js 必须复用 motion.js 的 reduced-motion 判据");
  assert.ok(!source.includes("matchMedia"), "不得复制第二份 reduced-motion 判据");
  // 弹簧只动 opacity / transform。
  assert.ok(source.includes("animateSpring("), "入场必须复用 animateSpring 唯一实现");
  assert.ok(source.includes("translateX("), "让位入场用 translateX");
  assert.ok(!/style\.(width|height|margin)/.test(source), "不得用布局属性做入场");

  const css = await readFile(join(DIR, "styles.css"), "utf8");
  const start = css.indexOf("right-pages:begin");
  const end = css.indexOf("right-pages:end");
  assert.ok(start >= 0 && end > start, "styles.css 必须有 right-pages:begin / end 标记段");
  const section = css.slice(start, end);
  const transitions = [...section.matchAll(/transition(?:-property)?\s*:([^;}]+)/g)]
    .map(match => match[1]);
  for (const declaration of transitions) {
    assert.ok(
      !/\b(width|height|margin|padding|top|left)\b/.test(declaration),
      `页面段不得用布局属性做过渡：transition: ${declaration.trim()}`
    );
  }
  assert.ok(section.includes(".is-pane-wide"), "让位靠类切换，页面段要有 .is-pane-wide 规则");

  // 回归（2026-12-11 用户现场）：页签 × 曾被 Pico 的裸 button 深色底画成黑块。
  // × 必须先重置按钮外观；选中页签上跟 --hl-ink，不落回 --muted。
  const closeRule = /\.right-page-tab-close\s*\{([^}]*)\}/.exec(section);
  assert.ok(closeRule, "页面段必须有 .right-page-tab-close 规则");
  const closeBody = closeRule[1];
  assert.match(closeBody, /border:\s*0/, "页签 × 必须去掉 Pico 的按钮边框");
  assert.match(closeBody, /background:\s*transparent/, "页签 × 不得继承 Pico 的深色按钮底");
  assert.match(closeBody, /padding:\s*0/, "页签 × 的尺寸由自身控制，不吃按钮默认内边距");
  assert.match(
    section,
    /\.right-page-tab\.is-active\s+\.right-page-tab-close\s*\{[^}]*color:\s*var\(--hl-ink\)/,
    "选中页签的 × 必须跟随 --hl-ink（深色页签上不能是黑色字）"
  );
});

// 用户现场（2026-12-11）：「终端依旧是旧页面」。终端从右栏停靠子页改成**第七个
// 内置页**：注册表登记 terminal + Ctrl+7，app.js 的入口与面板回调统一走页面体系，
// 不再有 revealView("terminal") / setRightPagesSurface(false) 的旧停靠补丁。
test("终端是第七个内置页面，入口与面板回调走页面体系", async () => {
  const pages = await readFile(join(DIR, "right-pages.js"), "utf8");
  assert.ok(pages.includes('id: "terminal", title: "终端", icon: "terminal", shortcut: "Ctrl+7"'));
  assert.ok(pages.includes("mountTerminal"), "终端页必须由注册表挂载");
  assert.ok(!pages.includes("pageIdForLegacyView"), "旧视图适配已无运行时面（F4 已删兼容层）");

  const app = await readFile(join(DIR, "app.js"), "utf8");
  const terminalIndex = app.indexOf("[data-right-terminal]");
  assert.ok(terminalIndex >= 0, "app.js 必须接线 data-right-terminal");
  const branch = app.slice(terminalIndex, terminalIndex + 700);
  assert.ok(branch.includes('showRightPage("terminal")'), "浮岛终端入口必须打开终端页");
  assert.ok(!branch.includes('revealView("terminal")'), "不得再 revealView 终端");
  assert.ok(!branch.includes("setRightPagesSurface(false)"), "不得再切回旧停靠面");

  assert.ok(!app.includes('revealView("terminal")'), "app.js 不得再保留终端停靠 reveal");
  assert.ok(!app.includes("setRightPagesSurface(false)"), "app.js 不得再保留旧停靠面切换");
  assert.ok(!app.includes('if (view === "terminal")'), "runViewActivation 不得再有终端停靠分支");
  assert.ok(app.includes('rightPages.activeId() === "terminal"'), "isActive 判据必须走页面注册表");
  assert.ok(
    app.includes('activeId === "terminal" && !terminalPanel.state().open'),
    "终端页挂载后必须按需 open（防重入）"
  );

  const css = await readFile(join(DIR, "styles.css"), "utf8");
  const start = css.indexOf("right-pages:begin");
  const end = css.indexOf("right-pages:end");
  const section = css.slice(start, end);
  assert.ok(section.includes(".right-page > #terminal-panel"), "页面段必须有终端页几何");
  assert.ok(!section.includes(":not(#terminal-panel)"), "旧「页面模式不隐藏终端」补丁必须退场");
});

// F4 兼容台账归零：`compat.js` 曾携带旧视图 → 页面 id 的唯一适配、旧 storage 键与
// 旧 modal id 词表，但它的唯一消费者是它自己的用例（运行时零 import）。兼容层整体
// 删除后，这里钉住归零的结构事实：文件不存在、dist 下任何运行时代码都不得再提它。
// 旧 storage 键在 app.js 零读取由 conversation-page.test.mjs 钉住；旧 modal id 与
// 旧停靠视图 id 的零引用由 legacy-*-zero-reference.test.mjs 钉住；#right-tabs 的
// DOM 已删（`.right-tabs` 只是 dot-dock-tabs 的样式类，必须保留）。
test("旧面归零：compat 兼容层已删除，运行时代码零消费者", async () => {
  await assert.rejects(
    stat(new URL("./compat.js", import.meta.url)),
    /ENOENT/,
    "compat.js 必须已删除（运行时零消费者）"
  );

  const modules = (await readdir(DIR)).filter(name => name.endsWith(".js"));
  assert.ok(modules.length > 50, "运行时代码扫描面不得退化");
  for (const name of modules) {
    const source = await readFile(join(DIR, name), "utf8");
    assert.equal(source.includes("compat.js"), false, `${name} 不得再引用已删除的兼容层`);
  }
});

test("起始引导页顶部搜索过滤下方条目，输入 URL 回车直接打开网页页", () => {
  const { stackHost, pages } = setup();
  pages.openPage("status");
  pages.closePage("status");
  const guide = stackHost.children.find(node => node.classList.contains("right-pages-guide"));
  const input = findDescendant(guide, node => node.classList?.contains("right-pages-guide-input"));
  const clearBtn = findDescendant(guide, node => node.classList?.contains("right-pages-guide-clear"));
  const emptyNode = findDescendant(guide, node => node.classList?.contains("right-pages-guide-empty"));
  assert.ok(input, "引导页必须有顶部搜索/URL 输入框");

  input.value = "git";
  input.fire("input");
  const filtered = guideRows(guide);
  assert.equal(filtered.length, 1);
  assert.equal(filtered[0].dataset.page, "git");
  assert.equal(clearBtn.hidden, false);

  clearBtn.fire("click");
  assert.equal(input.value, "");
  assert.equal(guideRows(guide).length, 8);

  input.value = "not-existing-keyword-xyz";
  input.fire("input");
  assert.equal(guideRows(guide).length, 0);
  assert.equal(emptyNode.hidden, false);

  input.value = "https://example.com/docs";
  input.fire("input");
  const urlRows = guideRows(guide);
  assert.equal(urlRows.length, 1);
  assert.equal(urlRows[0].dataset.webUrl, "https://example.com/docs");
  input.fire("keydown", { key: "Enter" });
  assert.equal(pages.activeId(), "web:https://example.com/docs");
});

test("起始引导页下方子页拓展：子代理 / 会话与任务 / 已用 Skills 分组与查看全部跳转", () => {
  const { stackHost, pages } = setup();
  pages.setModel({
    snapshot: sessionSnapshot({
      sessions: [
        { id: "s1", name: "整理后端端口", status: "running" },
        { id: "s2", name: "前端排查", status: "idle" }
      ],
      session_workspaces: { s1: "w1", s2: "w1" },
      runtime: {
        plugin: "core-tools",
        plugins: [
          { name: "core-tools", skills: [{ name: "devplan" }, { name: "finish-review" }] }
        ],
        active_skills: ["devplan"],
        subagent_lists: [
          {
            session_id: "s1",
            subsessions: [
              { sub_id: "sub-1", session_id: "sub-1", title: "Worker 1", status: "running" },
              { sub_id: "sub-2", session_id: "sub-2", title: "Worker 2", status: "done" },
              { sub_id: "sub-3", session_id: "sub-3", title: "Worker 3", status: "done" },
              { sub_id: "sub-4", session_id: "sub-4", title: "Worker 4", status: "pending" },
              { sub_id: "sub-5", session_id: "sub-5", title: "Worker 5", status: "running" }
            ]
          }
        ],
        work_table: [
          { id: "wt-1", title: "构建产物", status: "running" }
        ]
      }
    })
  });
  pages.openPage("status");
  pages.closePage("status");

  const guide = stackHost.children.find(node => node.classList.contains("right-pages-guide"));
  const groupsHost = findDescendant(guide, node => node.classList?.contains("is-groups"));
  assert.equal(groupsHost.children.length, 3, "应渲染子代理、会话/任务、Skills 三个分组");

  const [subagentGroup, sessionGroup, skillGroup] = groupsHost.children;
  assert.equal(subagentGroup.dataset.groupCount, "5");
  const subagentVisible = collectVisibleRows(subagentGroup);
  assert.equal(subagentVisible.length, 4, "超过阈值默认只展示 4 条");
  assert.equal(subagentVisible[0].dataset.page, "chat:sub-1");

  const moreBtn = findDescendant(subagentGroup, node => node.classList?.contains("right-pages-guide-more"));
  assert.ok(moreBtn && !moreBtn.hidden, "超过阈值必须显示查看全部");
  moreBtn.fire("click");
  assert.equal(pages.activeId(), "subagent", "点击查看全部跳转到子代理总页");

  pages.showGuide();
  subagentVisible[0].fire("click");
  assert.equal(pages.activeId(), "chat:sub-1", "点击子代理行直达 chat:<id> 副页");

  pages.showGuide();
  const skillVisible = collectVisibleRows(skillGroup);
  assert.equal(skillVisible[0].dataset.page, "skill:core-tools/devplan");
  skillVisible[0].fire("click");
  assert.equal(pages.activeId(), "skill:core-tools/devplan", "点击 Skill 行直达对应 Skill 页");

  pages.showGuide();
  const sessionVisible = collectVisibleRows(sessionGroup);
  assert.ok(sessionVisible.some(r => r.dataset.page === "session:s2"), "列出同项目会话");
  assert.ok(sessionVisible.some(r => r.dataset.page === "workbench:wt-1"), "列出工作台任务");
});

test("起始引导页样式无厚重边框且宽度完全自适应右栏", async () => {
  const source = await readFile(join(DIR, "right-pages.js"), "utf8");
  assert.ok(source.includes("ensurePageStyles(doc, \"right-pages-guide-styles\", RIGHT_PAGES_GUIDE_CSS)"));
  assert.match(source, /\.right-pages-guide-row\s*\{[^}]*border:\s*0/);
  assert.match(source, /\.right-pages-guide\s*\{[^}]*width:\s*100%/);
  assert.match(source, /\.right-pages-guide\s*\{[^}]*min-width:\s*0/);
  assert.match(source, /\.right-pages-guide\s*\{[^}]*box-sizing:\s*border-box/);
  assert.match(source, /\.right-pages-guide\s*\{[^}]*overflow-x:\s*hidden/);
});

test("真实 DOM 的 HTMLCollection children（无 filter/find 方法）下起始引导页与过滤不报错", () => {
  // 真实浏览器中 element.children 是 HTMLCollection（类数组，无 .filter / .find）。
  // 启动时 app.js 调 showRightPage("status") 会触发 ensureGuide → syncGuide → applyGuideFilter；
  // 若直接调 children.filter/find 会在模块顶层抛 TypeError，导致整页图标/窗口控制/分隔条全部中断。
  function asHTMLCollection(arr) {
    return new Proxy(arr, {
      get(target, prop) {
        if (prop === "filter" || prop === "find" || prop === "map" || prop === "forEach" || prop === "some" || prop === "every") {
          return undefined;
        }
        if (prop === "item") return index => target[index] || null;
        const val = Reflect.get(target, prop);
        return typeof val === "function" ? val.bind(target) : val;
      }
    });
  }

  class HtmlCollectionFakeElement extends FakeElement {
    constructor(tag = "div", doc = null) {
      super(tag, doc);
      this._childList = [];
      this._htmlChildren = asHTMLCollection(this._childList);
    }
    get children() {
      return this._htmlChildren;
    }
    set children(next) {
      this._childList = Array.isArray(next) ? next : [];
      this._htmlChildren = asHTMLCollection(this._childList);
    }
    appendChild(child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this._childList.push(child);
      return child;
    }
    insertBefore(child, reference) {
      if (child.parentNode) child.parentNode.removeChild(child);
      const index = this._childList.indexOf(reference);
      child.parentNode = this;
      this._childList.splice(index < 0 ? this._childList.length : index, 0, child);
      return child;
    }
    removeChild(child) {
      const index = this._childList.indexOf(child);
      if (index >= 0) this._childList.splice(index, 1);
      child.parentNode = null;
      return child;
    }
  }

  const doc = { createElement: tag => new HtmlCollectionFakeElement(tag, doc) };
  const body = new HtmlCollectionFakeElement("body", doc);
  const tabsHost = new HtmlCollectionFakeElement("div", doc);
  const stackHost = new HtmlCollectionFakeElement("div", doc);
  const pages = createRightPages({ doc, body, tabsHost, stackHost });

  pages.setModel({
    snapshot: {
      session: { id: "s1", name: "主会话" },
      sessions: [{ id: "s1", name: "主会话" }, { id: "s2", name: "次会话" }],
      current_workspace: { id: "w1", name: "seelex" },
      session_workspaces: { s1: "w1", s2: "w1" },
      runtime: {
        plugin: "core-tools",
        plugins: [{ name: "core-tools", skills: [{ name: "devplan" }] }],
        active_skills: ["devplan"],
        subagent_lists: [{ session_id: "s1", subsessions: [{ sub_id: "sub-1", session_id: "sub-1", title: "Worker", status: "running" }] }],
        work_table: [{ id: "wt-1", title: "任务1", status: "running" }]
      }
    }
  });
  pages.openPage("status");
  pages.showGuide();

  const guide = [...stackHost.children].find(node => node.classList.contains("right-pages-guide"));
  const input = findDescendant(guide, node => node.classList?.contains("right-pages-guide-input"));
  assert.ok(input);
  input.value = "https://example.com";
  input.fire("input");
  const webRow = [...guide.children].find(node => node.classList?.contains("is-web-action"));
  assert.equal(webRow.hidden, false);
});
