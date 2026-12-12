// page-factory.test.mjs — 页面工厂契约（F1）。
//
// 判据：
//   · definePage 校验 id/title/mount 并冻结描述符；重复 id 由调用方处理；
//   · createPageHandle 是标准生命周期：destroyed 标志、定时器回收、幂等 destroy；
//   · createAdoptedNodePage 让既有 DOM 节点换宿主而身份不变，destroy 归还原位/原状；
//     找不到源节点时留下「源节点不存在」一行，不留空壳；
//   · createViewerPage 只建「抬头 + 内容区」骨架，内容由 render 负责，destroy 清空；
//   · 页面助手只有一份：空句柄（emptyHandle）与页面样式注入（ensurePageStyles）
//     都由工厂提供，page-*.js 不再各抄一份（AGENTS §8：同一判据只许一处）；
//   · import 期不访问 window / document（node --test 可直接 import）。
//
// DOM 用最小替身驱动真实控制流（与 right-pages.test.mjs / page-terminal.test.mjs
// 同一手法），不依赖 jsdom。

import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import test from "node:test";

import {
  createAdoptedNodePage,
  createPageHandle,
  createViewerPage,
  definePage,
  emptyHandle,
  ensurePageStyles
} from "./page-factory.js";

const DIR = dirname(fileURLToPath(import.meta.url));

const tick = (ms = 0) => new Promise(resolve => setTimeout(resolve, ms));

class FakeClassList {
  constructor() { this.names = new Set(); }
  add(...list) { for (const name of list) this.names.add(name); }
  remove(...list) { for (const name of list) this.names.delete(name); }
  toggle(name, force) {
    const on = force === undefined ? !this.names.has(name) : Boolean(force);
    if (on) this.names.add(name); else this.names.delete(name);
    return on;
  }
  contains(name) { return this.names.has(name); }
  get value() { return [...this.names].join(" "); }
}

class FakeElement {
  constructor(tag = "div", doc = null) {
    this.tagName = String(tag).toUpperCase();
    this.ownerDocument = doc;
    this.nodeType = 1;
    this.classList = new FakeClassList();
    this.childNodes = [];
    this.parentNode = null;
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.id = "";
    this.textContent = "";
    this._html = "";
    this.hidden = false;
    this.type = "";
    this.title = "";
    this.src = "";
  }
  get children() { return this.childNodes; }
  get firstChild() { return this.childNodes[0] || null; }
  set className(value) {
    const text = String(value ?? "");
    this.classList = new FakeClassList();
    for (const name of text.split(/\s+/).filter(Boolean)) this.classList.add(name);
    if (text) this.attributes.class = text;
    else delete this.attributes.class;
  }
  get className() { return this.classList.value; }
  get nextSibling() {
    if (!this.parentNode) return null;
    const index = this.parentNode.childNodes.indexOf(this);
    return index < 0 ? null : this.parentNode.childNodes[index + 1] || null;
  }
  set innerHTML(value) {
    this._html = String(value ?? "");
    this.childNodes = [];
    this.textContent = "";
  }
  get innerHTML() { return this._html; }
  setAttribute(name, value) {
    this.attributes[name] = String(value);
    if (name === "id") this.id = String(value);
    if (name === "class") this.className = String(value);
    if (name.startsWith("data-")) {
      const key = name.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      this.dataset[key] = String(value);
    }
  }
  getAttribute(name) { return this.attributes[name] ?? null; }
  getAttributeNames() { return Object.keys(this.attributes); }
  removeAttribute(name) {
    delete this.attributes[name];
    if (name === "id") this.id = "";
    if (name === "class") this.className = "";
    if (name.startsWith("data-")) {
      const key = name.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      delete this.dataset[key];
    }
  }
  appendChild(child) {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    child.ownerDocument = this.ownerDocument;
    this.childNodes.push(child);
    return child;
  }
  insertBefore(child, reference) {
    if (child.parentNode) child.parentNode.removeChild(child);
    const index = this.childNodes.indexOf(reference);
    child.parentNode = this;
    child.ownerDocument = this.ownerDocument;
    this.childNodes.splice(index < 0 ? this.childNodes.length : index, 0, child);
    return child;
  }
  removeChild(child) {
    const index = this.childNodes.indexOf(child);
    if (index >= 0) this.childNodes.splice(index, 1);
    child.parentNode = null;
    return child;
  }
  remove() { this.parentNode?.removeChild(this); }
  append(...nodes) { for (const node of nodes) this.appendChild(node); }
  addEventListener(type, handler) { this.listeners[type] = [...(this.listeners[type] || []), handler]; }
  fire(type, extra = {}) {
    const event = { target: this, currentTarget: this, preventDefault() {}, stopPropagation() {}, ...extra };
    for (const handler of this.listeners[type] || []) handler(event);
    return event;
  }
}

function fakeDocument() {
  const byId = new Map();
  const doc = {
    createElement(tag) {
      const node = new FakeElement(tag, doc);
      node.ownerDocument = doc;
      return node;
    },
    createTextNode(value) {
      return { nodeType: 3, nodeValue: String(value), textContent: String(value), parentNode: null };
    },
    getElementById(id) { return byId.get(String(id)) || null; },
    register(id, node) { node.id = String(id); byId.set(String(id), node); return node; }
  };
  doc.head = doc.createElement("head");
  doc.body = doc.createElement("body");
  doc.documentElement = doc.createElement("html");
  return doc;
}

function findClass(node, className) {
  for (const child of node.childNodes || []) {
    if (child.classList?.contains(className)) return child;
    const nested = findClass(child, className);
    if (nested) return nested;
  }
  return null;
}

function textOf(node) {
  if (!node) return "";
  let out = node.textContent || "";
  for (const child of node.childNodes || []) out += textOf(child);
  return out;
}

test("definePage 校验 id/title/mount 并冻结描述符", () => {
  const mount = () => ({ update() {}, destroy() {} });
  const page = definePage({ id: "status", title: "状态", icon: "runtime", shortcut: "Ctrl+1", mount });
  assert.equal(page.id, "status");
  assert.equal(page.title, "状态");
  assert.equal(page.icon, "runtime");
  assert.equal(page.shortcut, "Ctrl+1");
  assert.equal(page.mount, mount);
  assert.ok(Object.isFrozen(page), "描述符必须冻结");

  assert.throws(() => definePage({ id: "", title: "X", mount }), /id/);
  assert.throws(() => definePage({ id: "x", title: "", mount }), /title/);
  assert.throws(() => definePage({ id: "x", title: "X" }), /mount/);
  assert.throws(() => definePage({ id: "x", title: "X", mount: "nope" }), /mount/);
  // icon / shortcut 可缺省，但缺省值固定为空串（不造半个描述符）。
  const minimal = definePage({ id: "x", title: "X", mount });
  assert.equal(minimal.icon, "");
  assert.equal(minimal.shortcut, "");
});

test("createPageHandle：update 只在未销毁时推进，destroy 幂等并回收定时器", async () => {
  const seen = [];
  const destroyed = [];
  const late = [];
  const handle = createPageHandle({
    onModel: model => seen.push(model),
    onDestroy: () => destroyed.push(1)
  });

  handle.update({ revision: 1 });
  handle.setTimer(() => late.push("should-not-run"), 5);
  handle.destroy();
  handle.destroy();
  handle.update({ revision: 2 });

  assert.deepEqual(seen, [{ revision: 1 }], "destroy 后 update 不得再推进");
  assert.equal(destroyed.length, 1, "destroy 必须幂等，只回调一次");
  assert.equal(handle.destroyed(), true);
  await tick(25);
  assert.deepEqual(late, [], "destroy 必须清掉未触发的定时器");

  // clearTimers 可单独回收，且不会误伤之后的定时器。
  const manual = createPageHandle({});
  const fired = [];
  manual.setTimer(() => fired.push("a"), 5);
  manual.clearTimers();
  manual.setTimer(() => fired.push("b"), 5);
  await tick(25);
  assert.deepEqual(fired, ["b"], "clearTimers 只回收当前集合");
  manual.destroy();
});

function adoptedFixture() {
  const doc = fakeDocument();
  const parent = doc.createElement("div");
  const sibling = doc.createElement("div");
  const node = doc.createElement("div");
  node.className = "source-surface hidden";
  node.setAttribute("role", "dialog");
  node.setAttribute("aria-modal", "true");
  node.setAttribute("aria-labelledby", "source-title");
  parent.appendChild(node);
  parent.appendChild(sibling);
  doc.register("source-node", node);
  doc.body.appendChild(parent);
  const host = doc.createElement("section");
  doc.body.appendChild(host);
  return { doc, parent, sibling, node, host };
}

test("createAdoptedNodePage：节点身份不变，destroy 归还原位与原状", () => {
  const { parent, sibling, node, host } = adoptedFixture();
  const identity = { controller: true };
  node.controllerState = identity;

  const mount = createAdoptedNodePage({
    sourceId: "source-node",
    className: "page-source",
    pageRole: "region",
    title: "来源页"
  });
  const handle = mount(host);

  const root = host.childNodes[0];
  assert.ok(root, "页面必须有页面根节点");
  assert.equal(root.className, "page-source");
  assert.equal(root.getAttribute("role"), "region");
  assert.equal(root.getAttribute("aria-label"), "来源页");
  assert.equal(root.childNodes.includes(node), true, "源节点必须被搬进页面根");
  assert.equal(node.parentNode, root);
  assert.equal(node.controllerState, identity, "节点身份不变");
  assert.equal(node.classList.contains("hidden"), false, "挂页必须移除 hidden");
  assert.equal(handle.node, node);
  assert.equal(handle.root, root);

  handle.destroy();
  handle.destroy();
  assert.equal(node.parentNode, parent, "destroy 必须归还原父节点");
  assert.equal(parent.childNodes.indexOf(node), 0, "destroy 必须还原原位置");
  assert.equal(parent.childNodes.includes(sibling), true);
  assert.equal(node.className, "source-surface hidden", "destroy 必须恢复原 class");
  assert.equal(node.getAttribute("role"), "dialog");
  assert.equal(node.getAttribute("aria-modal"), "true");
  assert.equal(node.getAttribute("aria-labelledby"), "source-title");
  assert.deepEqual(host.childNodes, [], "destroy 后页面根必须退场");
});

test("createAdoptedNodePage：className 为空时不造包装层，直接接管节点", () => {
  const { parent, node, host } = adoptedFixture();
  const mount = createAdoptedNodePage({ sourceId: "source-node", pageRole: "region", title: "裸节点" });
  const handle = mount(host);

  assert.equal(node.parentNode, host, "无 className 时节点直接落在宿主里");
  assert.equal(host.childNodes.includes(node), true);
  assert.equal(node.getAttribute("role"), "region");
  assert.equal(node.getAttribute("aria-label"), "裸节点");
  assert.equal(handle.root, null);

  handle.destroy();
  assert.equal(node.parentNode, parent);
  assert.equal(node.getAttribute("role"), "dialog", "工厂改过的 aria 必须恢复");
});

test("createAdoptedNodePage：源节点不存在时留下说明行，不留空壳", () => {
  const doc = fakeDocument();
  const host = doc.createElement("section");

  const mount = createAdoptedNodePage({ sourceId: "missing-node", className: "page-missing", title: "缺失" });
  const handle = mount(host);

  assert.equal(host.childNodes.length, 1, "必须显示一行说明");
  const row = host.childNodes[0];
  assert.match(textOf(row), /源节点不存在/);
  assert.equal(row.dataset.sourceMissing, "missing-node");
  assert.equal(handle.node, null);
  assert.equal(handle.root, null);

  handle.destroy();
  handle.destroy();
  assert.deepEqual(host.childNodes, [], "destroy 必须移除说明行");
});

test("createViewerPage：统一抬头 + 内容区骨架，render 负责内容，destroy 清空", async () => {
  const doc = fakeDocument();
  const host = doc.createElement("section");
  const cleaned = [];

  const mount = createViewerPage({
    title: "查看器",
    icon: "globe",
    className: "viewer-page",
    render: ({ doc: renderDoc, heading, body, setTimer }) => {
      const subtitle = renderDoc.createElement("span");
      subtitle.className = "viewer-page-url";
      subtitle.textContent = "http://127.0.0.1:8123";
      heading.appendChild(subtitle);
      const content = renderDoc.createElement("div");
      content.className = "viewer-content";
      content.textContent = "正文";
      body.appendChild(content);
      setTimer(() => cleaned.push("timer"), 5);
      return () => cleaned.push("cleanup");
    }
  });
  const handle = mount(host);

  const root = host.childNodes[0];
  assert.equal(root.className, "viewer-page");
  const head = findClass(root, "viewer-page-head");
  assert.ok(head, "必须有抬头");
  assert.equal(findClass(root, "viewer-page-icon")?.innerHTML.includes("<svg"), true, "抬头必须有图标");
  assert.equal(findClass(root, "viewer-page-title")?.textContent, "查看器");
  assert.equal(findClass(root, "viewer-page-url")?.textContent, "http://127.0.0.1:8123", "render 可追加抬头副标题");
  const body = findClass(root, "viewer-page-body");
  assert.ok(body, "必须有内容区");
  assert.equal(findClass(body, "viewer-content")?.textContent, "正文");
  assert.equal(handle.body, body);

  handle.destroy();
  await tick(25);
  assert.deepEqual(cleaned, ["cleanup"], "destroy 必须调用 render 返回的清理并回收定时器");
  assert.deepEqual(host.childNodes, [], "destroy 必须清空宿主");
});

test("createViewerPage 不接管既有节点，adopted 不建查看器骨架（两种模式不混用）", () => {
  const doc = fakeDocument();
  const source = doc.createElement("div");
  source.className = "hidden";
  doc.register("existing", source);
  doc.body.appendChild(source);

  const viewerHost = doc.createElement("section");
  createViewerPage({ title: "V", icon: "globe", render: () => {} })(viewerHost);
  assert.equal(source.parentNode, doc.body, "查看器工厂不得搬动既有节点");
  assert.equal(viewerHost.childNodes.includes(source), false);

  const adoptedHost = doc.createElement("section");
  const adopted = createAdoptedNodePage({ sourceId: "existing" })(adoptedHost);
  assert.equal(findClass(adoptedHost, "page-viewer"), null, "接管工厂不得建查看器骨架");
  assert.equal(adoptedHost.childNodes.includes(source), true);
  adopted.destroy();
});

test("page-factory.js import 期不访问 window / document", async () => {
  const source = await readFile(new URL("./page-factory.js", import.meta.url), "utf8");
  const top = source.slice(0, source.indexOf("export function"));
  assert.ok(!/\bwindow\s*\./.test(top), "import 期不得访问 window");
  assert.ok(!/\bdocument\s*\./.test(top), "import 期不得访问 document");
});

test("emptyHandle：空页面句柄满足完整契约，update / destroy / 定时器都是空操作", () => {
  const handle = emptyHandle();
  assert.deepEqual(Object.keys(handle).sort(), ["clearTimers", "destroy", "destroyed", "setTimer", "update"]);
  assert.doesNotThrow(() => handle.update({ any: 1 }));
  assert.doesNotThrow(() => handle.setTimer(() => { throw new Error("不得执行"); }, 0));
  assert.equal(handle.destroyed(), false);
  handle.destroy();
  assert.equal(handle.destroyed(), true, "空句柄的 destroy 同样留下已销毁标志");
});

test("ensurePageStyles：同一份文档只注入一张同 id 的样式表，换文档再注入", () => {
  const doc = fakeDocument();
  ensurePageStyles(doc, "x-styles", ".a {}");
  ensurePageStyles(doc, "x-styles", ".a {}");
  ensurePageStyles(doc, "y-styles", ".b {}");
  const sheets = doc.head.childNodes.filter(node => node.id);
  assert.deepEqual(sheets.map(node => node.id), ["x-styles", "y-styles"], "同 id 只注入一次，不同 id 各一张");
  assert.equal(sheets[0].textContent, ".a {}");
  ensurePageStyles(null, "x-styles", ".a {}");
  ensurePageStyles({}, "x-styles", ".a {}");
});

test("页面助手只有一份：page-*.js 不再各自定义空句柄与样式注入", async () => {
  const pages = (await readdir(DIR)).filter(name => /^page-(?!factory)[a-z]+\.js$/.test(name));
  assert.ok(pages.length >= 8, "要找得到右栏页面模块");
  const offenders = [];
  for (const name of pages) {
    const source = await readFile(join(DIR, name), "utf8");
    if (/function\s+noopHandle\s*\(/.test(source)) offenders.push(`${name}: 本地 noopHandle（应返回工厂的 emptyHandle()）`);
    if (/function\s+(ensurePageStyles|injectStyles)\s*\(/.test(source)) offenders.push(`${name}: 本地样式注入（应调用工厂的 ensurePageStyles）`);
    if (/function\s+countSubagents\s*\(/.test(source)) offenders.push(`${name}: 本地子代理树计数（判据应只有一份）`);
  }
  assert.deepEqual(offenders, [], `页面助手出现了第二份实现：\n${offenders.join("\n")}`);
});

test("子代理树节点计数只有一份实现，在代理树数据源模块里", async () => {
  const sources = (await readdir(DIR)).filter(name => name.endsWith(".js"));
  const owners = [];
  for (const name of sources) {
    const source = await readFile(join(DIR, name), "utf8");
    if (/export function countAgentTreeSessions\(/.test(source)) owners.push(name);
  }
  assert.deepEqual(owners, ["agent-tree-source.js"], "countAgentTreeSessions 的唯一实现必须在 agent-tree-source.js");
});
