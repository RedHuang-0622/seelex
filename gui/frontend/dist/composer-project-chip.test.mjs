// composer-project-chip.test.mjs — R8 / D5：输入框下方按钮栏的项目名 chip。
//
// 事实源：docs/2026-12-11-right-pages-refactor/plan.md §1.2（项目标识从状态页顶部
// 迁到「输入框下方按钮栏」）、§1.4（`chip.text = workspace.name ?? "未选择项目"`，
// 绝不显示 root_path）、§4 R8、§6 D5。
//
// 本批只钉三件事：
//   1. composer 按钮栏有项目 chip，文本只来自 workspace.name，缺省「未选择项目」；
//   2. chip 任何情况下都不渲染 root_path——源码（唯一写入点）与真实渲染双断言，
//      快照里即使带着 root_path 也不落到 chip；
//   3. 子代理会话详情子页的输入区（page-subagent.js 的 [data-project-chip]）同样
//      只读 workspace.name（该实现本批不改，只做防回归断言）。
//
// DOM 用最小替身驱动真实控制流（与 page-subagent.test.mjs 同一手法），不依赖 jsdom。

import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";

import { mountSubagentConversation } from "./page-subagent.js";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

const NO_PROJECT = "未选择项目";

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
  constructor(tag = "div") {
    this.tagName = String(tag).toUpperCase();
    this.classList = new FakeClassList();
    this.children = [];
    this.parentNode = null;
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.style = {};
    this.textContent = "";
    this.innerHTML = "";
    this.hidden = false;
    this.disabled = false;
    this.value = "";
    this.clientWidth = 520;
    this.ownerDocument = null;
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
  appendChild(child) {
    if (!child) return child;
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  append(...nodes) {
    for (const node of nodes) this.appendChild(node);
  }
  removeChild(child) {
    const index = this.children.indexOf(child);
    if (index >= 0) this.children.splice(index, 1);
    child.parentNode = null;
    return child;
  }
  replaceChildren(...nodes) {
    for (const child of this.children) child.parentNode = null;
    this.children = [];
    this.innerHTML = "";
    for (const node of nodes) this.appendChild(node);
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
    const event = { target: this, currentTarget: this, preventDefault() {}, stopPropagation() {}, ...extra };
    for (const handler of this.listeners[type] || []) handler(event);
    return event;
  }
}

function walk(node, out = []) {
  out.push(node);
  for (const child of node.children || []) walk(child, out);
  return out;
}

function findByDataset(host, key) {
  return walk(host).find(node => node.dataset && Object.prototype.hasOwnProperty.call(node.dataset, key)) || null;
}

function textOf(node) {
  if (!node) return "";
  return `${node.textContent || ""}${node.innerHTML || ""}${(node.children || []).map(textOf).join("")}`;
}

function flush() {
  return new Promise(resolve => setTimeout(resolve, 0));
}

const WORKER = {
  id: "sub-1",
  session_id: "sub-session-1",
  goal: "Worker",
  role: "backend-coding",
  status: "running",
  elapsed: "09:41"
};

function mountConversation(projectName) {
  const doc = { createElement: tag => new FakeElement(tag) };
  const host = new FakeElement("section");
  host.ownerDocument = doc;
  const invoke = async () => ({});
  const handle = mountSubagentConversation(host, {
    doc,
    invoke,
    nodeID: "sub-1",
    sessionID: "main-1",
    node: WORKER,
    projectName
  });
  return { host, handle };
}

function renderProjectBody(app) {
  const match = app.match(/function renderProject\(snapshot\) \{([\s\S]*?)\n\}/);
  assert.ok(match, "app.js 必须保留 renderProject(snapshot)");
  return match[1];
}

test("composer 按钮栏的项目 chip 取 workspace.name，缺省「未选择项目」", async () => {
  const [html, app] = await Promise.all([read("index.html"), read("app.js")]);

  const toolsAt = html.indexOf('<div class="composer-tools"');
  const statusAt = html.indexOf('<span id="composer-status"');
  const chipAt = html.indexOf('id="composer-project-chip"');
  assert.ok(toolsAt > 0 && statusAt > 0, "composer 按钮栏必须仍在（composer-tools / composer-status）");
  assert.ok(
    chipAt > toolsAt && chipAt < statusAt,
    "项目 chip 必须落在输入框下方按钮栏里（composer-tools 内、composer-status 之前）"
  );

  const chipTag = html.match(/<[^>]*id="composer-project-chip"[^>]*>/)?.[0] || "";
  assert.match(chipTag, /class="chip\b/, "chip 必须复用既有的 .chip 类");
  // chip 内含图标 + 标签：文案只在标签节点上，图标是字形不承载文字。
  assert.match(html.slice(chipAt, chipAt + 320), /data-icon="folder"/, "项目 chip 带 folder 图标");
  const chipText = html.match(/data-project-chip-label[^>]*>([^<]*)<\/span>/)?.[1] || "";
  assert.equal(chipText.trim(), "未选择项目", "chip 缺省文案必须是「未选择项目」");

  const fn = app.match(/function renderComposerProjectChip\(workspace\) \{([\s\S]*?)\n\}/);
  assert.ok(fn, "app.js 必须有 renderComposerProjectChip(workspace) 作为 chip 的唯一写入点");
  assert.match(fn[1], /elements\["composer-project-chip"\]/, "写入点必须登记并读 composer-project-chip");
  assert.match(fn[1], /data-project-chip-label/, "写入点只写标签节点，不把图标一起冲掉");
  assert.match(
    fn[1],
    /workspace\?\.name\s*\|\|\s*"未选择项目"/,
    "chip 文本只取 workspace.name，缺省「未选择项目」"
  );
  assert.match(
    renderProjectBody(app),
    /renderComposerProjectChip\(workspace\)/,
    "renderProject 必须调用 chip 写入点（快照更新时 chip 跟着更新）"
  );
});

test("composer chip 任何情况下都不渲染 root_path（源码 + 渲染双断言）", async () => {
  const app = await read("app.js");
  const fn = app.match(/function renderComposerProjectChip\(workspace\) \{([\s\S]*?)\n\}/);
  assert.ok(fn, "缺少 renderComposerProjectChip，无法证明 chip 不读地址");
  assert.doesNotMatch(fn[1], /root_path/, "chip 唯一写入点绝不能读 root_path");

  const html = await read("index.html");
  const chipTag = html.match(/<[^>]*id="composer-project-chip"[^>]*>/)?.[0] || "";
  assert.doesNotMatch(chipTag, /root_path|project-root|root-path/, "chip 标记里不得出现地址字段");

  // 真实执行写入点：快照带 root_path，也只落到 workspace.name。
  // app.js 依赖模块级 DOM 无法 import，这里只把唯一的写入函数拿出来跑（不复制逻辑）。
  const chip = { textContent: NO_PROJECT };
  const writeChip = new Function(
    "elements",
    `${fn[0]}\nreturn renderComposerProjectChip;`
  )({ "composer-project-chip": chip });
  writeChip({ name: "flashMaker", root_path: "C:/private/secret-root" });
  assert.equal(chip.textContent, "flashMaker", "chip 必须显示 workspace.name");
  assert.equal(chip.textContent.includes("secret-root"), false, "chip 绝不能渲染 root_path");
  writeChip(null);
  assert.equal(chip.textContent, "未选择项目", "没有工作区时缺省「未选择项目」");

  // 真实渲染：快照带 root_path，子代理会话输入区也只显示名称。
  const { host, handle } = mountConversation("flashMaker");
  await flush();
  handle.update({
    snapshot: { current_workspace: { name: "另一个项目", root_path: "C:/private/secret-root" } }
  });
  await flush();
  const subagentChip = findByDataset(host, "projectChip");
  assert.ok(subagentChip, "子代理会话输入区必须有 [data-project-chip]");
  assert.match(textOf(subagentChip), /另一个项目/, "chip 必须显示 workspace.name");
  assert.equal(textOf(host).includes("secret-root"), false, "渲染结果绝不能出现 root_path");
  handle.destroy();
});

test("子代理会话输入区的 [data-project-chip] 只读 workspace.name，不读 root_path", async () => {
  const source = await read("page-subagent.js");
  assert.match(
    source,
    /projectChip\.dataset\.projectChip\s*=\s*""/,
    "子代理会话 chip 必须带 data-project-chip 标记（[data-project-chip] 的唯一宿主）"
  );
  assert.match(source, /current_workspace\?\.name/, "子代理会话 chip 的项目名必须来自 current_workspace.name");
  assert.doesNotMatch(source, /root_path/, "page-subagent.js 不得读 root_path");

  const { host, handle } = mountConversation("flashMaker");
  await flush();
  const chip = findByDataset(host, "projectChip");
  assert.ok(chip);
  assert.match(textOf(chip), /flashMaker/);
  handle.destroy();
});

test("右栏顶部项目名 / 地址已删除：composer chip 是唯一项目标识入口", async () => {
  const html = await read("index.html");
  const app = await read("app.js");
  assert.ok(html.includes('id="composer-project-chip"'), "composer 按钮栏必须持有项目名入口");
  assert.equal(html.includes('id="project-name"'), false, "R9 已删除状态页顶部 project-name（唯一入口是 composer chip）");
  assert.equal(html.includes('id="project-root"'), false, "R9 已删除状态页顶部 project-root（绝对地址不进界面）");
  assert.equal(html.includes("project-heading"), false, "右栏项目头整块删除，不留空壳");
  assert.doesNotMatch(app, /elements\["project-name"\]|elements\["project-root"\]/,
    "app.js 不得再写旧项目头节点；项目名只由 renderComposerProjectChip 写入");
});
