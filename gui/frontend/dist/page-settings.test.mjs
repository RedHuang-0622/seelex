// page-settings.test.mjs — 右栏「设置」页（R6）契约测试。
//
// 判据只认 page-settings.js 的 mount 契约与它**不重新接线**这一件事：
//   · 设置以页面渲染：设置分类与面板真的出现在页面宿主里，且不保留 modal
//     （.modal / role=dialog / aria-modal）容器语义；
//   · 设置控制器仍只有既有那一份：页面**移动** index.html 里既有的 #settings-page
//     节点进宿主（节点身份不变）；控制器装配由 app.js 的 ensureSettingsView 经
//     rightPages 的 onChange 触发，页面模块自己不调用任何设置端口、不 import
//     settings-view.js，也不点击顶栏入口（那会在 openPage 登记前递归开页）；
//   · 关闭页面时节点归还原位并恢复 modal 原状（destroy 可重复调用）。
//
// 红测对应 docs/2026-12-11-right-pages-refactor/plan.md §3.2 的 D4：
//   设置是二级弹窗（index.html 的 #settings-page 曾是 #settings-modal）→ R9 改为页面内查看。
//
// DOM 用最小替身驱动真实控制流（与 right-pages.test.mjs / page-workbench.test.mjs
// 同一手法），不依赖 jsdom；页面模块 import 期不访问 window / document。

import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { mount } from "./page-settings.js";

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
    this.id = "";
    this.classList = new FakeClassList();
    this.children = [];
    this.parentNode = null;
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.textContent = "";
    this.innerHTML = "";
    this.hidden = false;
    this.type = "";
  }
  set className(value) {
    this.classList = new FakeClassList();
    for (const name of String(value).split(/\s+/).filter(Boolean)) this.classList.add(name);
  }
  get className() {
    return this.classList.value;
  }
  get nextSibling() {
    if (!this.parentNode) return null;
    const index = this.parentNode.children.indexOf(this);
    return index >= 0 ? this.parentNode.children[index + 1] || null : null;
  }
  setAttribute(name, value) {
    this.attributes[name] = String(value);
    if (name === "id") this.id = String(value);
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
    if (name === "id") this.id = "";
    if (name.startsWith("data-")) {
      const key = name.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      delete this.dataset[key];
    }
  }
  appendChild(child) {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    child.ownerDocument = this.ownerDocument;
    this.children.push(child);
    return child;
  }
  insertBefore(child, reference) {
    if (child.parentNode) child.parentNode.removeChild(child);
    const index = this.children.indexOf(reference);
    child.parentNode = this;
    child.ownerDocument = this.ownerDocument;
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
  click() {
    return this.fire("click");
  }
}

function fakeDocument() {
  const doc = {};
  doc.head = new FakeElement("head", doc);
  doc.body = new FakeElement("body", doc);
  doc.createElement = tag => new FakeElement(tag, doc);
  doc.getElementById = id => {
    const stack = [doc.body, doc.head];
    while (stack.length) {
      const node = stack.pop();
      if (node.id === id) return node;
      for (const child of node.children) stack.push(child);
    }
    return null;
  };
  return doc;
}

// contains 走 parentNode 链判断节点是否落在宿主子树里（节点身份判据，不看文本）。
function contains(host, node) {
  for (let current = node; current; current = current.parentNode) {
    if (current === host) return true;
  }
  return false;
}

// buildSettingsFixture 复刻 index.html 的设置页源节点骨架：`.right-detail-source`
// 外壳 + 分类导航 + 面板。既有设置控制器的监听绑在**节点**上（不是页面复制出来的
// 第二份 DOM），页面移动节点后它们必须继续生效。
function buildSettingsFixture() {
  const doc = fakeDocument();
  const page = new FakeElement("div", doc);
  page.id = "settings-page";
  page.className = "right-detail-source hidden";

  const card = new FakeElement("div", doc);
  card.className = "modal-card settings-card settings-card--wide";
  const header = new FakeElement("div", doc);
  header.className = "modal-header";
  header.id = "settings-page-title";
  card.appendChild(header);

  const layout = new FakeElement("div", doc);
  layout.className = "settings-layout";
  const nav = new FakeElement("nav", doc);
  nav.id = "settings-nav";
  nav.className = "settings-nav";
  const search = new FakeElement("input", doc);
  search.id = "settings-search-input";
  const navItem = new FakeElement("button", doc);
  navItem.className = "settings-nav-item";
  navItem.dataset.settingsPage = "appearance";
  nav.appendChild(search);
  nav.appendChild(navItem);
  const pages = new FakeElement("div", doc);
  pages.className = "settings-pages";
  const panel = new FakeElement("section", doc);
  panel.className = "settings-page";
  panel.dataset.settingsPagePanel = "appearance";
  pages.appendChild(panel);
  layout.appendChild(nav);
  layout.appendChild(pages);
  card.appendChild(layout);
  page.appendChild(card);
  doc.body.appendChild(page);

  const wires = { navClicks: 0, queries: [] };
  // 既有 settings-view 控制器装配的行为替身：导航与搜索的监听绑在**节点**上，
  // 页面移动节点后它们必须继续生效（节点身份不变）。
  navItem.addEventListener("click", () => {
    wires.navClicks += 1;
  });
  search.addEventListener("input", () => {
    wires.queries.push(search.value);
  });

  return { doc, page, header, nav, navItem, search, panel, wires };
}

function readSource() {
  return readFile(join(DIR, "page-settings.js"), "utf8");
}

test("设置以页面渲染：既有设置节点被移进页面宿主，分类与面板随之可见", () => {
  const fixture = buildSettingsFixture();
  const host = new FakeElement("section", fixture.doc);
  host.ownerDocument = fixture.doc;
  fixture.doc.body.appendChild(host);

  const handle = mount(host, {});
  assert.equal(typeof handle?.update, "function", "mount 必须返回 update(model)");
  assert.equal(typeof handle?.destroy, "function", "mount 必须返回 destroy()");

  // 页面不借用顶栏入口：控制器装配归 app.js 的 ensureSettingsView（rightPages 的
  // onChange 触发），在 openPage 登记前再走 openSettings 会递归挂载。
  assert.equal(fixture.doc.getElementById("settings-button"), null, "页面模块不得依赖 settings-button 入口");

  // 节点身份不变：同一个设置页源节点换了父节点，页面宿主里能拿到分类与面板。
  assert.equal(contains(host, fixture.page), true, "设置面必须落在页面宿主内");
  assert.ok(fixture.page.parentNode !== fixture.doc.body, "设置节点必须离开原位");
  assert.equal(contains(host, fixture.nav), true, "分类导航必须在页面内");
  assert.equal(contains(host, fixture.panel), true, "设置面板必须在页面内");

  // 页面语义：不保留 modal 容器语义。
  assert.equal(fixture.page.classList.contains("modal"), false, "页面不得保留 .modal 遮罩语义");
  assert.equal(fixture.page.getAttribute("role"), null, "页面不得保留 role=dialog");
  assert.equal(fixture.page.getAttribute("aria-modal"), null, "页面不得保留 aria-modal=true");

  // 既有接线仍在：移动后的节点上的监听照常触发（没有第二份控制器）。
  fixture.navItem.fire("click");
  assert.equal(fixture.wires.navClicks, 1, "分类导航的既有 click 接线必须仍生效");
  fixture.search.value = "主题";
  fixture.search.fire("input");
  assert.deepEqual(fixture.wires.queries, ["主题"], "搜索框的既有 input 接线必须仍生效");
});

test("destroy 归还节点并恢复原状：父节点与源节点 class 都回到隐藏的页面源位", () => {
  const fixture = buildSettingsFixture();
  const host = new FakeElement("section", fixture.doc);
  host.ownerDocument = fixture.doc;
  fixture.doc.body.appendChild(host);

  const handle = mount(host, {});
  handle.destroy();

  assert.equal(fixture.page.parentNode, fixture.doc.body, "destroy 必须把节点归还原父节点");
  assert.equal(contains(host, fixture.page), false, "destroy 后页面宿主不得继续持有设置节点");
  assert.equal(fixture.page.className, "right-detail-source hidden", "destroy 必须恢复源节点 class");
  assert.equal(fixture.page.classList.contains("hidden"), true, "destroy 后恢复为隐藏的页面源节点");
  assert.equal(fixture.page.getAttribute("role"), null);
  assert.equal(fixture.page.getAttribute("aria-modal"), null);
  // 重复 destroy 不得抛错或把节点搬错位置。
  handle.destroy();
  assert.equal(fixture.page.parentNode, fixture.doc.body);
});

test("设置控制器只有既有那一份：页面不新建 invoke 接线、不 import 第二份设置渲染件", async () => {
  const source = await readSource();
  assert.ok(!/\binvoke\s*\(/.test(source), "page-settings.js 不得直接发起设置项 invoke 调用");
  assert.ok(!source.includes("bridge-api.js"), "page-settings.js 不得自建 Bridge 出口");
  assert.ok(!source.includes("settings-view.js"), "page-settings.js 不得 import 第二份设置控制器");
  assert.ok(!source.includes("createSettingsViewController"), "不得由页面新建设置控制器");
  assert.ok(!source.includes("settings-nav"), "不得在页面里重建设置分类导航");
  assert.ok(!source.includes("data-settings-page"), "不得在页面里重建分类/面板 DOM");
  assert.ok(!source.includes("cloneNode"), "必须移动既有节点，不得复制一份设置 DOM");
  assert.ok(source.includes("createAdoptedNodePage"), "必须复用 page-factory.js 的接管工厂");
  assert.match(source, /sourceId:\s*"settings-page"/, "必须按 id 接管既有设置节点");
  assert.doesNotMatch(source, /appendChild\(page\)|insertBefore\(page/, "搬节点只能由工厂实现，页面不得保留第二份");
  assert.ok(source.includes("right-page-settings-surface"), "页面移动后要有页面侧的选择器标记");
});

test("settings 已注册进 right-pages 唯一注册表（Ctrl+6，六页之一）", async () => {
  const source = await readFile(join(DIR, "right-pages.js"), "utf8");
  assert.match(source, /import \{ mount as mountSettings \} from "\.\/page-settings\.js";/);
  assert.match(source, /id: "settings", title: "设置", icon: "[^"]+", shortcut: "Ctrl\+6", mount: mountSettings/);
});

// 设置布局是「分类导航 + 内容」两栏，默认窄栏会被挤成竖排（2026-12-11 浏览器实拍）。
// 进入设置页自动让位借宽、离开时只收回这次自动让的宽；用户手动展开/收起不被纠正。
test("设置页进入自动让位、离开收回，且只在进入/离开那一刻判定", async () => {
  const app = await readFile(join(DIR, "app.js"), "utf8");
  assert.match(app, /let settingsAutoWide = false;/, "自动让位状态必须显式记账");
  assert.match(app, /wasActivePage !== "settings" && !wide/, "只在进入设置页且未展开时借宽");
  assert.match(app, /settingsAutoWide = true;\s*rightPages\.setWide\(true\);/, "进入设置页走让位");
  assert.match(app, /settingsAutoWide && wide\)\s*\{\s*settingsAutoWide = false;\s*rightPages\.setWide\(false\);/, "离开设置页收回自动让位");
});

test("页面可见性由页面接管、滚动可达：modal header 退场，settings-pages 仍是滚动容器", async () => {
  const source = await readSource();
  // app.js 的 Escape / 关闭路径把 class hidden 当作“弹窗已关闭”的读数；页面侧用
  // 作用域 CSS 接管 display，避免整页被旧弹窗逻辑藏掉。
  assert.match(source, /\.right-page-settings-surface\.hidden\s*\{[^}]*display:\s*flex\s*!important/);
  assert.match(source, /\.modal-header\s*\{[^}]*display:\s*none/, "页面内旧弹窗抬头退场（改用页面抬头）");
  assert.match(source, /\.settings-pages\s*\{[^}]*overflow-y:\s*auto/, "页面内仍是 settings-pages 自己滚");
  assert.match(source, /overscroll-behavior:\s*contain/, "滚到底不把滚动传给左栏/对话区");
  assert.match(source, /right-page-settings-head/, "页面有自己的抬头");
  assert.match(source, /icon\("settings"/, "页面抬头用图标而不是小字说明");
});
