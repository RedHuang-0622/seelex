// page-skill.test.mjs — 侧页「技能页」契约（docs/2026-12-11-main-agent-tree-and-region-pages/plan.md §3 D4 / §4 M4）。
//
// 判据：
//   1. SKILL.md 渲染**只有一份实现**：复用 plugin-doc-view.js 的 renderPluginDocView，
//      本模块不得自写 markdown / DOMPurify / innerHTML 原始 HTML 渲染；
//   2. 读文档走既有端口 ReadPluginDocument，kind 是后端登记值 skill_md（backend/engine/plugin/doc.go），
//      且一次 mount 只调用一次；
//   3. 加载失败必须渲染错误行（plugin-doc-view 的 is-error），不留空壳；
//   4. import 期不访问 window / document（node --test 可直接 import）。
//
// DOM 用最小替身驱动真实控制流（与 page-git.test.mjs 同一手法），不依赖 jsdom。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { mount } from "./page-skill.js";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");
const tick = (ms = 0) => new Promise(resolve => setTimeout(resolve, ms));

class FakeClassList {
  constructor() { this.names = new Set(); }
  add(...list) { for (const name of list) this.names.add(name); }
  remove(...list) { for (const name of list) this.names.delete(name); }
  contains(name) { return this.names.has(name); }
  toggle(name, force) {
    const on = force === undefined ? !this.names.has(name) : Boolean(force);
    if (on) this.names.add(name); else this.names.delete(name);
    return on;
  }
  get value() { return [...this.names].join(" "); }
}

class FakeElement {
  constructor(tag = "div") {
    this.tagName = String(tag).toUpperCase();
    this.nodeType = 1;
    this.classList = new FakeClassList();
    this.childNodes = [];
    this.parentNode = null;
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.textContent = "";
    this._html = "";
    this.ownerDocument = null;
  }
  set className(value) {
    this.classList = new FakeClassList();
    for (const name of String(value).split(/\s+/).filter(Boolean)) this.classList.add(name);
  }
  get className() { return this.classList.value; }
  set innerHTML(value) { this._html = String(value ?? ""); this.childNodes = []; this.textContent = ""; }
  get innerHTML() { return this._html; }
  setAttribute(name, value) {
    this.attributes[name] = String(value);
    if (name.startsWith("data-")) {
      const key = name.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      this.dataset[key] = String(value);
    }
  }
  getAttribute(name) { return this.attributes[name] ?? null; }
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
    this.childNodes.push(child);
    return child;
  }
  append(...nodes) {
    for (const node of nodes) this.appendChild(typeof node === "string" ? fakeText(node) : node);
  }
  insertBefore(child, reference) {
    if (child.parentNode) child.parentNode.removeChild(child);
    const index = this.childNodes.indexOf(reference);
    child.parentNode = this;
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
  addEventListener(type, handler) { this.listeners[type] = [...(this.listeners[type] || []), handler]; }
  fire(type, extra = {}) {
    const event = { target: this, currentTarget: this, preventDefault() {}, stopPropagation() {}, ...extra };
    for (const handler of this.listeners[type] || []) handler(event);
    return event;
  }
}

function fakeText(value) {
  return { nodeType: 3, nodeValue: String(value), textContent: String(value), parentNode: null };
}

function fakeDocument() {
  const doc = {
    createElement(tag) {
      const node = new FakeElement(tag);
      node.ownerDocument = doc;
      return node;
    },
    createTextNode(value) { return fakeText(value); }
  };
  doc.head = doc.createElement("head");
  doc.body = doc.createElement("body");
  doc.documentElement = doc.createElement("html");
  return doc;
}

function findTag(node, tag) {
  const wanted = String(tag).toUpperCase();
  for (const child of node.childNodes || []) {
    if (child.tagName === wanted) return child;
    const nested = findTag(child, wanted);
    if (nested) return nested;
  }
  return null;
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
  if (node.nodeType === 3) return node.nodeValue || "";
  let out = node._html || "";
  if (!(node.childNodes || []).length && node.textContent) out += node.textContent;
  for (const child of node.childNodes || []) out += textOf(child);
  return out;
}

function fixture() {
  const doc = fakeDocument();
  const host = doc.createElement("section");
  return { doc, host };
}

test("SKILL.md 复用 plugin-doc-view.js 唯一实现，不自写 markdown 渲染", async () => {
  const source = await read("page-skill.js");
  assert.match(source, /from\s+"\.\/plugin-doc-view\.js"/, "技能页必须复用 plugin-doc-view.js");
  assert.match(source, /renderPluginDocView\s*\(/, "文档渲染必须调用 renderPluginDocView");
  assert.match(source, /createViewerPage/, "抬头/内容区骨架必须复用 page-factory.js 的 viewer 工厂");
  assert.doesNotMatch(source, /skill-page-head/, "技能页不得手写第二份查看器骨架");
  assert.doesNotMatch(source, /from\s+"\.\/markdown\.js"/, "不得再建第二份 markdown 渲染依赖");
  assert.doesNotMatch(source, /DOMPurify|renderMarkdown\s*\(/, "不得自写 markdown/净化管线");

  const app = await read("app.js");
  assert.match(app, /from\s+"\.\/page-skill\.js"/, "app.js 必须从 page-skill.js 引入挂载件");
  assert.match(app, /mountSkillPage/, "app.js 必须复用 page-skill.js 的 mount");
});

test("mount 只调用一次 ReadPluginDocument(skill_md) 并渲染 SKILL.md", async () => {
  const { host } = fixture();
  const calls = [];
  const handle = mount(host, {
    plugin: "demo-plugin",
    skill: "review",
    invoke: async (...args) => {
      calls.push(args);
      return { exists: true, kind: "skill_md", skill: "review", title: "SKILL.md", content: "# 审查指南\n\n正文内容" };
    }
  });
  assert.equal(typeof handle.update, "function");
  assert.equal(typeof handle.destroy, "function");

  await tick(150); // 越过 MOTION_FEEDBACK_MS 的加载态窗口
  assert.deepEqual(calls, [["ReadPluginDocument", "demo-plugin", "skill_md", "review"]], "只允许既有端口 + 后端登记的 kind");
  assert.equal(calls.length, 1, "一次 mount 只读一次文档");

  const text = textOf(host);
  assert.match(text, /review/, "抬头必须显示 skill 名");
  assert.match(text, /demo-plugin/, "抬头必须显示来源 plugin");
  assert.match(text, /审查指南/, "SKILL.md 正文必须渲染到页面");
  assert.match(text, /plugin-doc-markdown/, "正文必须由 renderPluginDocView 产出");
});

test("加载失败显示错误行，不留空壳", async () => {
  const { host } = fixture();
  const handle = mount(host, {
    plugin: "demo-plugin",
    skill: "broken",
    invoke: async () => { throw new Error("读取 SKILL.md 失败"); }
  });
  await tick(150);
  const text = textOf(host);
  assert.match(text, /读取 SKILL.md 失败/, "失败必须把错误正文显示出来");
  assert.match(text, /is-error/, "错误必须是 plugin-doc-view 的错误态");
  assert.doesNotMatch(text, /plugin-doc-markdown/, "失败时不得留下空正文壳");

  handle.destroy();
  assert.equal(host.childNodes.length, 0, "destroy 必须清空页面宿主");
});
