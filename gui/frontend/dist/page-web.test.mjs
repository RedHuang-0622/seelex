// page-web.test.mjs — 侧页「内置浏览器」契约（docs/2026-12-11-main-agent-tree-and-region-pages/plan.md §1.3-6 / §3 D4 / §4 M4）。
//
// 判据：
//   1. 只接受 http:/https:；javascript:/data:/file: 一律拒绝并显示错误行；
//   2. 页面用独立 <iframe src> 打开（技能起的本地 Python 服务/网页），
//      sandbox 固定、referrerpolicy=no-referrer、loading=lazy；
//   3. 头部有标题、URL、刷新；关闭复用 right-pages 页签的 ×，不重复造关闭键；
//   4. destroy 清空 src 断开页面；
//   5. 不复制 html-embed.js 的 srcdoc/CSP 沙箱（那是不可信内联 HTML 的渲染器；
//      远程页面必须跑在自己的源里，两者的威胁模型不同）。
//
// DOM 用最小替身驱动真实控制流（与 page-git.test.mjs 同一手法）。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { mount, normalizeWebUrl, webPageId, webPageTitle } from "./page-web.js";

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

function findAttr(node, name, value) {
  for (const child of node.childNodes || []) {
    if (child.attributes?.[name] !== undefined && (value === undefined || child.attributes[name] === value)) return child;
    const nested = findAttr(child, name, value);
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

test("URL 白名单：只接受 http(s)，拒绝 javascript:/data:/file:", () => {
  assert.equal(normalizeWebUrl("http://127.0.0.1:8000/report"), "http://127.0.0.1:8000/report");
  assert.equal(normalizeWebUrl("https://example.com/a?b=1"), "https://example.com/a?b=1");
  assert.equal(normalizeWebUrl("javascript:alert(1)"), "");
  assert.equal(normalizeWebUrl("data:text/html,<b>x</b>"), "");
  assert.equal(normalizeWebUrl("file:///C:/secret.txt"), "");
  assert.equal(normalizeWebUrl(""), "");
  assert.equal(webPageId("http://127.0.0.1:8000/x"), "web:http://127.0.0.1:8000/x");
  assert.equal(webPageId("javascript:alert(1)"), "");
  assert.equal(webPageId("http://127.0.0.1:8000/x"), webPageId("http://127.0.0.1:8000/x"), "同一 URL 必须映射到同一页 id（重复点 = 激活已有页）");
  assert.equal(webPageTitle("http://127.0.0.1:8000/x", "报告"), "报告");
  assert.equal(webPageTitle("http://127.0.0.1:8000/x"), "127.0.0.1:8000");
});

test("http(s) 页面用独立源 iframe 打开，sandbox/referrerpolicy 固定", () => {
  const { host } = fixture();
  const handle = mount(host, { url: "http://127.0.0.1:8123/report?step=2", title: "数据分析" });
  const frame = findTag(host, "iframe");
  assert.ok(frame, "必须创建 iframe");
  assert.equal(frame.src, "http://127.0.0.1:8123/report?step=2");
  const sandbox = frame.getAttribute("sandbox") || "";
  for (const token of ["allow-scripts", "allow-same-origin", "allow-forms", "allow-popups"]) {
    assert.match(sandbox, new RegExp(token), `sandbox 必须包含 ${token}`);
  }
  assert.equal(frame.getAttribute("referrerpolicy"), "no-referrer");
  assert.equal(frame.getAttribute("loading"), "lazy");
  assert.equal(frame.getAttribute("srcdoc"), null, "远程页面不得走 srcdoc 内联文档");

  const text = textOf(host);
  assert.match(text, /数据分析/, "头部显示标题");
  assert.match(text, /127\.0\.0\.1:8123\/report\?step=2/, "头部显示 URL");

  const refresh = findAttr(host, "data-web-refresh");
  assert.ok(refresh, "必须提供刷新键");
  assert.equal(findAttr(host, "data-web-close"), null, "关闭复用页签 ×，不重复造关闭键");
  refresh.fire("click");
  assert.equal(frame.src, "http://127.0.0.1:8123/report?step=2", "刷新后仍指向同一页面");

  handle.destroy();
  assert.equal(frame.getAttribute("src"), null, "destroy 必须清空 src 断开页面");
  assert.equal(host.childNodes.length, 0);
});

test("拒绝的协议不创建 iframe，只显示错误行", () => {
  for (const url of ["javascript:alert(1)", "data:text/html,<b>x</b>", "file:///C:/secret.txt"]) {
    const { host } = fixture();
    const handle = mount(host, { url });
    assert.equal(findTag(host, "iframe"), null, `${url} 不得创建 iframe`);
    const text = textOf(host);
    assert.match(text, /仅支持 http\(s\)/, `${url} 必须显示错误行`);
    assert.ok(findClass(host, "web-page-error"), "拒绝态必须有错误行样式");
    handle.destroy();
  }
});

test("D4：URL 白名单排除宿主自身源（网页不得与宿主同源后够到宿主 DOM / bridge）", () => {
  const hostOrigin = "http://wails.localhost";
  assert.equal(normalizeWebUrl(`${hostOrigin}/`, hostOrigin), "", "宿主源本身必须被拒");
  assert.equal(normalizeWebUrl(`${hostOrigin}/index.html#x`, hostOrigin), "", "宿主源下的任意路径都被拒");
  assert.equal(normalizeWebUrl("http://WAILS.localhost/", hostOrigin), "", "比较按规范化后的 origin，不按字符串前缀");
  assert.equal(webPageId(`${hostOrigin}/`, hostOrigin), "", "宿主源 URL 不得得到页 id");
  assert.equal(normalizeWebUrl("http://wails.localhost.evil.example/", hostOrigin), "http://wails.localhost.evil.example/", "只拒同一个 origin，不做前缀匹配");
  assert.equal(normalizeWebUrl("http://127.0.0.1:8000/report", hostOrigin), "http://127.0.0.1:8000/report", "其它源不受影响");

  const { host } = fixture();
  const handle = mount(host, { url: `${hostOrigin}/`, hostOrigin });
  assert.equal(findTag(host, "iframe"), null, "宿主源 URL 不得创建 iframe");
  assert.match(textOf(host), /仅支持 http\(s\)/);
  handle.destroy();
});

test("不复制 html-embed 的 srcdoc/CSP 沙箱，app.js 只接线不造 iframe", async () => {
  const web = await read("page-web.js");
  assert.match(web, /export function mount\(/);
  assert.match(web, /createElement\("iframe"\)/);
  assert.match(web, /createViewerPage/, "抬头/内容区骨架必须复用 page-factory.js 的 viewer 工厂");
  assert.doesNotMatch(web, /web-page-head/, "网页页不得手写第二份查看器骨架");
  assert.doesNotMatch(web, /srcdoc|renderSandboxFrame|buildHtmlPreviewDocument/, "远程页面不得复用内联 HTML 沙箱管线");
  assert.doesNotMatch(web, /allow-top-navigation/, "不得允许 iframe 导航宿主页面");

  const app = await read("app.js");
  assert.doesNotMatch(app, /createElement\("iframe"\)/, "app.js 不得自建第二份 iframe 渲染");
  assert.doesNotMatch(app, /renderSandboxFrame\(/, "app.js 不得复制沙箱渲染");
});
