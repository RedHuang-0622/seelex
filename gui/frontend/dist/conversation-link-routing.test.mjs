// conversation-link-routing.test.mjs — 对话链接路由与 $skill 指引（plan.md §3 D5 / §4 M4）。
//
// 判据：
//   1. http(s) 链接在副页内置浏览器打开，不导航 WebView；skill: 链接打开技能页；
//      其它协议/相对链接保持现状（不接管）；
//   2. `$skill` 只有在 snapshot.runtime.plugins 里能解析到插件时才渲染成
//      button.chat-skill-chip[data-skill-ref]，解析不到就不造链接、不猜插件；
//   3. chip pass 幂等：同一节点不重复包裹，code/pre/a 内不包裹；
//   4. 不存在第二份 markdown / iframe 渲染：技能文档只有 plugin-doc-view.js，
//      远程页面只有 page-web.js。
//
// app.js 是 DOM 装配文件，node:test 不启动整页；链接判据用纯函数行为 + app.js
// 源码契约验证（与 agent-conversation-routing.test.mjs 同一手法）。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { decorateSkillChips, findPluginForSkill, parseSkillRef, skillPageId } from "./page-skill.js";
import { normalizeWebUrl, webPageId } from "./page-web.js";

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
    this.textContent = "";
    this._html = "";
    this.ownerDocument = null;
  }
  set className(value) {
    this.classList = new FakeClassList();
    for (const name of String(value).split(/\s+/).filter(Boolean)) this.classList.add(name);
  }
  get className() { return this.classList.value; }
  set innerHTML(value) { this._html = String(value ?? ""); this.childNodes = []; }
  get innerHTML() { return this._html; }
  setAttribute(name, value) {
    this.attributes[name] = String(value);
    if (name.startsWith("data-")) {
      const key = name.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      this.dataset[key] = String(value);
    }
  }
  getAttribute(name) { return this.attributes[name] ?? null; }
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

function collect(node, predicate, out = []) {
  for (const child of node.childNodes || []) {
    if (predicate(child)) out.push(child);
    collect(child, predicate, out);
  }
  return out;
}

function chips(root) {
  return collect(root, node => node.classList?.contains("chat-skill-chip"));
}

const RUNTIME = {
  plugins: [
    { name: "asset-data-skill", skills: [{ name: "asset-data-skill" }, { name: "review" }] },
    { name: "empty-plugin", skills: [] }
  ]
};

test("http(s) 只进内置浏览器页，skill: 只解析成技能页", () => {
  assert.equal(webPageId("https://example.com/a"), "web:https://example.com/a");
  assert.equal(webPageId("http://127.0.0.1:9000/live"), "web:http://127.0.0.1:9000/live");
  assert.equal(normalizeWebUrl("javascript:alert(1)"), "");
  assert.equal(normalizeWebUrl("data:text/html,x"), "");
  assert.equal(normalizeWebUrl("file:///C:/x"), "");

  assert.deepEqual(parseSkillRef("skill:asset-data-skill/review"), { plugin: "asset-data-skill", skill: "review" });
  assert.equal(parseSkillRef("skill:"), null);
  assert.equal(parseSkillRef("https://example.com"), null);
  assert.equal(skillPageId("asset-data-skill", "review"), "skill:asset-data-skill/review");
});

test("技能名只从 snapshot.runtime.plugins 解析，解析不到不猜", () => {
  assert.equal(findPluginForSkill(RUNTIME, "review"), "asset-data-skill");
  assert.equal(findPluginForSkill(RUNTIME, "asset-data-skill"), "asset-data-skill");
  assert.equal(findPluginForSkill(RUNTIME, "missing"), "");
  assert.equal(findPluginForSkill({ skills: [{ name: "review" }] }, "review"), "", "runtime.skills 合并视图不是解析依据");
  assert.equal(findPluginForSkill(null, "review"), "");
});

test("$skill 仅在可解析时包成 chip，且 pass 幂等", () => {
  const doc = fakeDocument();
  const root = doc.createElement("div");
  root.appendChild(fakeText("先跑 $review 再跑 $missing，$review 重复也只包一次。"));

  const first = decorateSkillChips(root, RUNTIME);
  assert.equal(first, 2, "两处可解析的 $review 各包一次，$missing 不包");
  const found = chips(root);
  assert.equal(found.length, 2);
  for (const chip of found) {
    assert.equal(chip.tagName, "BUTTON");
    assert.equal(chip.dataset.skillRef, "review");
    assert.equal(chip.dataset.skillPlugin, "asset-data-skill");
    assert.equal(chip.textContent, "$review");
  }

  const second = decorateSkillChips(root, RUNTIME);
  assert.equal(second, 0, "已包裹节点不得重复处理");
  assert.equal(chips(root).length, 2, "重复 pass 不新增 chip");
});

test("code / pre / a 内的 $skill 不包裹", () => {
  const doc = fakeDocument();
  const root = doc.createElement("div");
  for (const tag of ["code", "pre", "a"]) {
    const holder = doc.createElement(tag);
    if (tag === "a") holder.setAttribute("href", "https://example.com");
    holder.appendChild(fakeText("$review"));
    root.appendChild(holder);
  }
  root.appendChild(fakeText("$review"));
  assert.equal(decorateSkillChips(root, RUNTIME), 1, "只有正文里的那一处被包裹");
  assert.equal(chips(root).length, 1);
});

test("app.js 是链接路由唯一入口：拦截 http(s)/skill:，不让 WebView 导航", async () => {
  const app = await read("app.js");
  assert.match(app, /from\s+"\.\/page-web\.js"/);
  assert.match(app, /from\s+"\.\/page-skill\.js"/);
  assert.match(app, /function openSkillPage\(/, "技能页只有 openSkillPage 一个入口");
  assert.match(app, /function openWebPage\(/, "网页页只有 openWebPage 一个入口");
  assert.match(app, /const pageID = skillPageId\([\s\S]*?rightPages\.openPage\(\s*pageID/, "技能页必须经页面注册表打开");
  assert.match(app, /const pageID = webPageId\([\s\S]*?rightPages\.openPage\(\s*pageID/, "网页页必须经页面注册表打开");
  assert.match(app, /mount:\s*host\s*=>\s*mountSkillPage\(host/, "技能页 mount 复用 page-skill.js");
  assert.match(app, /mount:\s*host\s*=>\s*mountWebPage\(host/, "网页页 mount 复用 page-web.js");

  // 对话区 click 委托：a[href] → web/skill 分流，命中才 preventDefault。
  assert.match(app, /elements\.conversation\.addEventListener\("click"[\s\S]*?closest\?\.\("a\[href\]"\)/);
  assert.match(app, /const webId = webPageId\(href\);[\s\S]*?event\.preventDefault\(\);[\s\S]*?openWebPage\(/);
  assert.match(app, /const skillRef = parseSkillRef\(href\);[\s\S]*?event\.preventDefault\(\);[\s\S]*?openSkillPage\(/);
  assert.doesNotMatch(app, /window\.open\(/, "不得把任意 URL 交给 WebView 新窗口导航");
  assert.doesNotMatch(app, /location\.href\s*=/, "不得让 WebView 直接导航离开");

  // 渲染后做一次幂等 chip pass（从同一份 runtime 解析插件）。
  assert.match(app, /decorateSkillChips\(\s*elements\.conversation,\s*client\.current\(\)\?\.runtime\s*\)/);
});

test("不存在第二份 markdown / iframe 渲染", async () => {
  const skill = await read("page-skill.js");
  assert.match(skill, /renderPluginDocView/);
  assert.doesNotMatch(skill, /DOMPurify|from\s+"\.\/markdown\.js"|renderMarkdown\s*\(/);

  const web = await read("page-web.js");
  const iframeCreations = web.match(/createElement\("iframe"\)/g) || [];
  assert.equal(iframeCreations.length, 1, "远程页面 iframe 只有 page-web.js 一处");
  assert.doesNotMatch(web, /srcdoc/, "不得复制 html-embed 的内联文档渲染");
  assert.doesNotMatch(web, /renderSandboxFrame/);

  const app = await read("app.js");
  assert.doesNotMatch(app, /createElement\("iframe"\)/);
  assert.doesNotMatch(app, /srcdoc/);
});
