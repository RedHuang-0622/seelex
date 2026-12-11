// web-action-bridge.test.mjs — 内置浏览器页（web:*）复用会话沙箱动作桥的契约。
//
// 判据：
//   1. page-web 只处理**自己 iframe** 的消息（`event.source === frame.contentWindow`），
//      伪造 source / 其它窗口一律忽略——与 embed-bridge.js 的「按 source 不按 origin」
//      同一条边界（远程页是独立源，origin 不可作身份）；
//   2. 判据只有一份：协议、动作白名单、载荷上限、driving 限流全部由 embed-bridge.js 的
//      `resolveEmbedAction` / `createEmbedActionGate` 决定；未知动作与超长载荷被拒，
//      `ask-agent` 在该页（用户显式打开的页面）里作为 interactive 放行并交给 onAction；
//   3. destroy 必须摘掉 window 的 message 监听：关闭后再发消息不回调；
//   4. 落点也只有一份：页面自身不 invoke、不实现落点；app.js 的 openWebPage 注入
//      `applyEmbedAction(decision, null)`，`applyEmbedAction` 仍只有一份实现。
//
// DOM 用最小替身驱动真实控制流（与 page-web.test.mjs 同一手法）。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { mount } from "./page-web.js";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

class FakeClassList {
  constructor() { this.names = new Set(); }
  add(...list) { for (const name of list) this.names.add(name); }
  remove(...list) { for (const name of list) this.names.delete(name); }
  contains(name) { return this.names.has(name); }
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
    this.src = "";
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
    if (name === "src") this.src = String(value);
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
  removeChild(child) {
    const index = this.childNodes.indexOf(child);
    if (index >= 0) this.childNodes.splice(index, 1);
    child.parentNode = null;
    return child;
  }
  remove() { this.parentNode?.removeChild(this); }
  addEventListener(type, handler) { this.listeners[type] = [...(this.listeners[type] || []), handler]; }
  removeEventListener(type, handler) {
    this.listeners[type] = (this.listeners[type] || []).filter(entry => entry !== handler);
  }
}

function fakeText(value) {
  return { nodeType: 3, nodeValue: String(value), textContent: String(value), parentNode: null };
}

// fakeWindow 是宿主 window 的最小替身：只保留 message 监听的注册/摘除/派发，
// 并暴露 handlerCount 让用例能断言「destroy 真的摘掉了监听」。
function fakeWindow() {
  const listeners = new Map();
  return {
    addEventListener(type, handler) {
      listeners.set(type, [...(listeners.get(type) || []), handler]);
    },
    removeEventListener(type, handler) {
      listeners.set(type, (listeners.get(type) || []).filter(entry => entry !== handler));
    },
    fire(type, event) {
      for (const handler of [...(listeners.get(type) || [])]) handler(event);
    },
    handlerCount(type) { return (listeners.get(type) || []).length; }
  };
}

function fakeDocument(win) {
  const doc = {
    defaultView: win,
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

function envelope(action, text) {
  return { source: "seelex-embed", action, payload: { text } };
}

// mountWeb 挂载真实页面控制流，并把 iframe 的 contentWindow 换成可控句柄：
// 用例随后可以伪造不同 source 的 message 事件。
function mountWeb(onAction) {
  const win = fakeWindow();
  const doc = fakeDocument(win);
  const host = doc.createElement("section");
  const handle = mount(host, { url: "http://127.0.0.1:8123/report", title: "报告", onAction });
  const frame = findTag(host, "iframe");
  assert.ok(frame, "必须创建 iframe");
  const pageSource = { name: "web-page-frame" };
  frame.contentWindow = pageSource;
  return { win, host, handle, frame, pageSource };
}

test("只接受自己 iframe 的消息：伪造 source 被忽略", () => {
  const seen = [];
  const { win, handle, pageSource } = mountWeb(decision => seen.push(decision));

  win.fire("message", { source: { name: "other-window" }, data: envelope("fill-composer", "别人的窗口") });
  win.fire("message", { source: null, data: envelope("fill-composer", "没有 source") });
  assert.equal(seen.length, 0, "非本页 iframe 的消息必须静默丢弃");

  win.fire("message", { source: pageSource, data: envelope("fill-composer", "这条要进来") });
  assert.equal(seen.length, 1, "本页 iframe 的合法动作必须交给 onAction");
  assert.equal(seen[0].action, "fill-composer");
  assert.equal(seen[0].payload.text, "这条要进来");

  handle.destroy();
});

test("未知动作与超长载荷被拒，ask-agent 通过并调用 onAction", () => {
  const seen = [];
  const { win, handle, pageSource } = mountWeb(decision => seen.push(decision));

  win.fire("message", { source: pageSource, data: envelope("run-shell", "rm -rf /") });
  assert.equal(seen.length, 0, "白名单外的动作必须被拒");

  win.fire("message", { source: pageSource, data: envelope("ask-agent", "x".repeat(4001)) });
  assert.equal(seen.length, 0, "超过 4000 字符的载荷必须被拒（拒绝而不是截断）");

  win.fire("message", { source: pageSource, data: { source: "not-seelex", action: "ask-agent", payload: { text: "协议不对" } } });
  assert.equal(seen.length, 0, "协议标签不对的消息必须被拒");

  win.fire("message", { source: pageSource, data: envelope("ask-agent", "  解释这张图  ") });
  assert.equal(seen.length, 1, "该页是用户显式打开的页面，driving 动作放行");
  assert.equal(seen[0].action, "ask-agent");
  assert.equal(seen[0].driving, true);
  assert.equal(seen[0].payload.text, "解释这张图", "载荷按既有判据 trim");

  handle.destroy();
});

test("destroy 摘掉 window message 监听，关闭后不再回调", () => {
  const seen = [];
  const { win, handle, pageSource } = mountWeb(decision => seen.push(decision));
  assert.equal(win.handlerCount("message"), 1, "挂载后必须有一条 message 监听");

  handle.destroy();
  assert.equal(win.handlerCount("message"), 0, "destroy 必须移除自己挂的监听");

  win.fire("message", { source: pageSource, data: envelope("fill-composer", "关闭之后") });
  assert.equal(seen.length, 0, "destroy 之后不得再回调");
});

test("源码门禁：判据与落点各只有一份", async () => {
  const web = await read("page-web.js");
  assert.match(
    web,
    /import\s*\{[^}]*createEmbedActionGate[^}]*resolveEmbedAction[^}]*\}\s*from\s*"\.\/embed-bridge\.js"/s,
    "page-web 必须复用 embed-bridge.js 的判据与限流器"
  );
  assert.match(web, /event\.source\s*!==?\s*frame\.contentWindow/, "来源身份按 source 与本页 iframe 比对");
  assert.match(web, /resolveEmbedAction\(/);
  assert.match(web, /createEmbedActionGate\(\)/);
  assert.match(web, /interactive:\s*true/, "该页是用户显式打开的页面，interactive=true");
  assert.equal((web.match(/addEventListener\("message"/g) || []).length, 1, "页面只挂一条 message 监听");

  assert.doesNotMatch(web, /EMBED_ACTION_SPECS/, "不得自持第二份动作表");
  for (const action of ["ask-agent", "fill-composer", "copy-text", "open-source"]) {
    assert.doesNotMatch(web, new RegExp(action), `page-web 不得自列动作：${action}`);
  }
  assert.doesNotMatch(web, /applyEmbedAction/, "页面不得实现落点");
  assert.doesNotMatch(web, /\binvoke\(/, "页面不得直接调用宿主端口");
  assert.match(web, /seelex-embed/, "页面注释必须写明发送端自带的协议标签");

  const app = await read("app.js");
  assert.match(
    app,
    /function openWebPage\([\s\S]*?onAction:\s*decision\s*=>\s*applyEmbedAction\(decision,\s*null\)/,
    "openWebPage 必须把落点注入为 onAction（frame=null）"
  );
  assert.equal(
    (app.match(/async function applyEmbedAction\(/g) || []).length,
    1,
    "applyEmbedAction 只能有一份实现"
  );
  assert.match(
    app,
    /if \(decision\.action === "open-source"\) \{[\s\S]*?if \(!frame\) return;/,
    "open-source 在没有 frame 时静默返回"
  );
  assert.doesNotMatch(app, /function resolveEmbedAction\(/, "app.js 不得复制判据");
  assert.doesNotMatch(app, /function parseEmbedAction\(/, "app.js 不得复制协议解析");
});
