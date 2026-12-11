// page-terminal.test.mjs — 右栏「终端」页契约测试。
//
// 判据：页面模块只换宿主，不重写终端。mount 把既有 `#terminal-panel` 整节点搬进
// 页面内容区（节点身份不变，terminal-panel.js 的实例与已绑监听继续有效），destroy
// 归还原父节点并恢复 hidden。DOM 用最小替身驱动真实控制流，不依赖 jsdom。
//
// 页面逻辑的准据在 terminal-panel.js（本批不改）；这里只钉住宿主迁移契约。

import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { mount } from "./page-terminal.js";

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
    this.classList = new FakeClassList();
    this.children = [];
    this.parentNode = null;
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.id = "";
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
    return index < 0 ? null : this.parentNode.children[index + 1] || null;
  }
  setAttribute(name, value) {
    this.attributes[name] = String(value);
  }
  getAttribute(name) {
    return this.attributes[name] ?? null;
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
  addEventListener(type, handler) {
    this.listeners[type] = [...(this.listeners[type] || []), handler];
  }
}

function fakeDocument() {
  const byId = new Map();
  const doc = {
    createElement(tag) {
      return new FakeElement(tag, doc);
    },
    getElementById(id) {
      return byId.get(id) || null;
    },
    documentElement: null
  };
  doc.documentElement = doc.createElement("html");
  doc.register = (id, node) => {
    node.id = id;
    byId.set(id, node);
    return node;
  };
  return doc;
}

function setup() {
  const doc = fakeDocument();
  const rightHost = doc.register("right-host", doc.createElement("div"));
  const panel = doc.createElement("div");
  panel.className = "terminal-panel hidden";
  panel.dataset.rightPanel = "terminal";
  // 节点身份标记：模拟 terminal-panel.js 绑定在节点上的实例/监听。
  panel.controllerState = { open: true, sessions: new Set(["t1"]) };
  doc.register("terminal-panel", panel);
  rightHost.appendChild(panel);
  const pageHost = doc.createElement("section");
  pageHost.className = "right-page";
  return { doc, rightHost, panel, pageHost };
}

test("mount 把 #terminal-panel 整节点搬进页面宿主并显示", () => {
  const { panel, pageHost } = setup();
  const controllerState = panel.controllerState;
  const handle = mount(pageHost);

  assert.equal(pageHost.children.includes(panel), true, "终端面板必须搬进页面内容区");
  assert.equal(panel.parentNode, pageHost);
  assert.equal(panel.classList.contains("hidden"), false, "页面挂载后必须移除 hidden");
  assert.equal(panel.controllerState, controllerState, "节点身份不变：控制器实例与监听仍有效");
  assert.equal(typeof handle.update, "function");
  assert.equal(typeof handle.destroy, "function");
  // update 是空操作：终端读数不来自页面快照。
  assert.doesNotThrow(() => handle.update({ snapshot: { revision: 1 } }));
});

test("destroy 把节点归还原父节点（原位置）并恢复 hidden", () => {
  const { rightHost, panel, pageHost } = setup();
  const sibling = pageHost.ownerDocument.createElement("div");
  rightHost.appendChild(sibling);
  const handle = mount(pageHost);
  handle.destroy();

  assert.equal(panel.parentNode, rightHost, "关页后必须归还 #right-host");
  assert.equal(rightHost.children.indexOf(panel), 0, "归还时保持原位置");
  assert.equal(panel.classList.contains("hidden"), true, "归还后恢复 hidden，停靠面不残留");
  assert.equal(rightHost.children.includes(sibling), true);
});

test("找不到终端面板时显示缺失行，不重造第二份面板", () => {
  const doc = fakeDocument();
  const pageHost = doc.createElement("section");
  const handle = mount(pageHost);
  assert.equal(typeof handle.update, "function");
  assert.equal(typeof handle.destroy, "function");
  assert.equal(pageHost.children.length, 1, "缺节点时留一行说明，不留空壳");
  assert.equal(pageHost.children[0].textContent, "源节点不存在");
  assert.equal(pageHost.children.some(node => node.dataset?.rightPanel === "terminal"), false, "不得自造终端面板");
  handle.destroy();
  assert.deepEqual(pageHost.children, [], "destroy 必须移除说明行");
});

test("终端页复用接管工厂：不保留第二份搬节点实现", async () => {
  const source = await readFile(join(DIR, "page-terminal.js"), "utf8");
  assert.match(source, /createAdoptedNodePage/, "终端页必须复用 page-factory.js 的接管工厂");
  assert.match(source, /sourceId:\s*"terminal-panel"/, "必须按 id 接管既有终端面板");
  assert.doesNotMatch(source, /appendChild\(panel\)/, "搬节点不得在终端页里出现第二份实现");
  assert.doesNotMatch(source, /classList\?\.(?:remove|add)\?\.\("hidden"\)/, "hidden 切换归工厂唯一实现");
});

test("mount 不接收也别无守卫：空宿主安全返回", () => {
  assert.doesNotThrow(() => mount(null).update({}));
});

test("import 期不访问 window / document（node --test 可直接 import）", async () => {
  const source = await readFile(join(DIR, "page-terminal.js"), "utf8");
  const importBody = source.slice(0, source.indexOf("export function mount"));
  assert.ok(!importBody.includes("window."), "import 期不得访问 window");
  assert.ok(!importBody.includes("document."), "import 期不得访问 document");
  assert.ok(!importBody.includes("getElementById("), "模块顶层不得取 DOM 节点");
});
