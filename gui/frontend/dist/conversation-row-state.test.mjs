// conversation-row-state.test.mjs —— 展开态在数据刷新后不得被缩回。
//
// 现场：用户点开一条工具调用行（或工具域里某个成员行）正在看，队列/轮次数据一刷新
// （快照或增量事件送来一帧新数据），该行又退回折叠态，视线被打断。
//
// 根因（两处，同一处断点）：
//   1) 工具调用行与工具域行**自身**就是一枚 <details>（components.js renderToolCall），
//      而 captureUIState/restoreUIState 只用 querySelectorAll("details") 收**后代**——
//      节点自身的 open 从头到尾没被记过。key 一变就走整行 replaceWith 重建，
//      新节点因此拿不到 open。
//   2) 后代里的 details 按**序号**复原：工具域滑动窗口在一帧内把首条成员挤出窗口时
//      序号整体左移一格，展开态被写到下一行上——用户那一行照样折叠，还顺手展开了
//      另一行。
// 修法：采集把容器自身算进来，展开态按行身份（data-conversation-key）复原，
// 无身份的（正文里的 reasoning 块）退回序号；同一帧里焦点也按位置链找回。
//
// DOM 用最小替身（同 conversation-view.test.mjs / workbench-detail-wiring.test.mjs
// 的手法），HTML 只按标签与属性解析成骨架——本测试关心的状态全挂在 <details open>
// 与焦点位置上，不需要完整 HTML 解析器，也不依赖 jsdom。
import assert from "node:assert/strict";
import test from "node:test";

import { createConversationView } from "./conversation-view.js";
import { renderConversationModel } from "./components.js";

const VOID_TAGS = new Set(["area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr"]);

// 当前替身文档（focus() 只写它的 activeElement）。
let fakeDocument = null;

class FakeNode {
  constructor(tag = "div") {
    this.tagName = String(tag).toUpperCase();
    this.children = [];
    this.parentNode = null;
    this.dataset = {};
    this.attrs = {};
    this.style = {};
    this._classes = [];
    this.open = false;
    this.textContent = "";
    this.title = "";
    this.disabled = false;
    this.scrollTop = 0;
    this.scrollHeight = 0;
    this.clientHeight = 240;
    this.listeners = new Map();
    this.classList = {
      add: (...names) => {
        for (const name of names) if (name && !this._classes.includes(name)) this._classes.push(name);
      },
      remove: (...names) => { this._classes = this._classes.filter(name => !names.includes(name)); },
      toggle: (name, on) => {
        const want = on === undefined ? !this._classes.includes(name) : Boolean(on);
        if (want) this.classList.add(name);
        else this.classList.remove(name);
      },
      contains: name => this._classes.includes(String(name))
    };
  }

  get className() { return this._classes.join(" "); }
  set className(value) { this._classes = String(value || "").split(/\s+/).filter(Boolean); }
  get parentElement() { return this.parentNode; }
  get attributes() { return Object.entries(this.attrs).map(([name, value]) => ({ name, value })); }
  get firstElementChild() { return this.children[0] || null; }

  get nextElementSibling() {
    const siblings = this.parentNode?.children || [];
    const index = siblings.indexOf(this);
    return index < 0 ? null : (siblings[index + 1] || null);
  }

  setAttribute(name, value) {
    const key = String(name);
    this.attrs[key] = String(value);
    if (key === "class") this.className = value;
    else if (key === "title") this.title = String(value);
    else if (key === "open") this.open = true;
    else if (key.startsWith("data-")) {
      this.dataset[key.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = String(value);
    }
  }

  getAttribute(name) {
    const value = this.attrs[String(name)];
    return value === undefined ? null : value;
  }

  appendChild(child) {
    child.parentNode = this;
    this.children.push(child);
    return child;
  }

  append(...kids) { for (const kid of kids) this.appendChild(kid); }
  prepend(...kids) { for (const kid of kids.reverse()) this.insertBefore(kid, this.children[0] || null); }
  replaceChildren(...kids) {
    for (const old of this.children) old.parentNode = null;
    this.children = [];
    for (const kid of kids) this.appendChild(kid);
  }

  insertBefore(child, ref) {
    const index = ref ? this.children.indexOf(ref) : -1;
    child.parentNode = this;
    if (index < 0) this.children.push(child);
    else this.children.splice(index, 0, child);
    return child;
  }

  remove() {
    const parent = this.parentNode;
    if (!parent) return;
    const index = parent.children.indexOf(this);
    if (index >= 0) parent.children.splice(index, 1);
    this.parentNode = null;
  }

  replaceWith(next) {
    const parent = this.parentNode;
    if (!parent) return;
    const index = parent.children.indexOf(this);
    if (index < 0) return;
    next.parentNode = parent;
    parent.children.splice(index, 1, next);
    this.parentNode = null;
  }

  querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }

  querySelectorAll(selector) {
    const found = [];
    const walk = node => {
      for (const child of node.children) {
        if (matchesSelector(child, selector)) found.push(child);
        walk(child);
      }
    };
    walk(this);
    return found;
  }

  matches(selector) { return matchesSelector(this, selector); }

  closest(selector) {
    let current = this;
    while (current) {
      if (matchesSelector(current, selector)) return current;
      current = current.parentNode;
    }
    return null;
  }

  getBoundingClientRect() { return { top: 0, bottom: 0, height: 0, left: 0, right: 0, width: 0 }; }
  addEventListener(type, handler) { this.listeners.set(type, handler); }
  focus() { if (fakeDocument) fakeDocument.activeElement = this; }
}

// matchesSelector 只认本项目渲染层真的用到的形态：`tag`、`.class`、`[attr]`、
// `[attr="v"]`（可叠加），不支持组合子——遇到组合子一律不匹配（宁可少命中，
// 让测试显式写出它到底依赖哪几个选择器）。
function matchesSelector(node, selector) {
  const text = String(selector || "").trim();
  if (!text || /[\s>+~]/.test(text)) return false;
  const tag = /^[a-zA-Z][\w-]*/.exec(text);
  let rest = text;
  if (tag) {
    if (node.tagName !== tag[0].toUpperCase()) return false;
    rest = rest.slice(tag[0].length);
  }
  const tokenPattern = /\.([\w-]+)|\[([\w-]+)(?:(\^)?="([^"]*)")?\]/g;
  let consumed = 0;
  let token;
  while ((token = tokenPattern.exec(rest))) {
    consumed += token[0].length;
    if (token[1]) {
      if (!node.classList.contains(token[1])) return false;
      continue;
    }
    const value = attrValue(node, token[2]);
    if (value === undefined) return false;
    if (token[4] !== undefined) {
      if (token[3] === "^" ? !value.startsWith(token[4]) : value !== token[4]) return false;
    }
  }
  return consumed === rest.length;
}

function attrValue(node, name) {
  if (Object.prototype.hasOwnProperty.call(node.attrs, name)) return node.attrs[name];
  if (name.startsWith("data-")) {
    const camel = name.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
    if (Object.prototype.hasOwnProperty.call(node.dataset, camel)) return String(node.dataset[camel]);
  }
  return undefined;
}

// parseHTML 把行 HTML 解析成替身节点树：标签 + 属性齐全，文本节点丢弃。
function parseHTML(html) {
  const root = new FakeNode("#fragment");
  const stack = [root];
  const tokenPattern = /<!--[\s\S]*?-->|<\/?([a-zA-Z][\w:-]*)((?:"[^"]*"|'[^']*'|[^>"'])*)>|([^<]+)/g;
  let match;
  while ((match = tokenPattern.exec(html))) {
    if (match[1] === undefined) continue;
    const name = match[1];
    if (match[0].startsWith("</")) {
      for (let index = stack.length - 1; index > 0; index -= 1) {
        if (stack[index].tagName === name.toUpperCase()) {
          stack.length = index;
          break;
        }
      }
      continue;
    }
    const node = new FakeNode(name);
    applyAttributes(node, match[2]);
    stack[stack.length - 1].appendChild(node);
    if (/\/\s*$/.test(match[2]) || VOID_TAGS.has(name.toLowerCase())) continue;
    stack.push(node);
  }
  return root;
}

function applyAttributes(node, text) {
  const pattern = /([\w:.-]+)(?:=(?:"([^"]*)"|'([^']*)'))?/g;
  let match;
  while ((match = pattern.exec(text))) {
    const name = match[1];
    const value = match[2] !== undefined ? match[2] : (match[3] !== undefined ? match[3] : "");
    node.setAttribute(name, value);
  }
}

function makeTemplate() {
  const holder = { content: { firstElementChild: null } };
  Object.defineProperty(holder, "innerHTML", {
    set(value) {
      const fragment = parseHTML(String(value));
      const first = fragment.children[0] || null;
      if (first) first.parentNode = null;
      holder.content.firstElementChild = first;
    }
  });
  return holder;
}

// mountConversation 造一个装了替身文档的对话列（rails 挂在 wrapper 上，跟真机一致：
// 轮轴导轨不在滚动列的 children 里，否则对账会把它当成一行）。
function mountConversation() {
  const previous = globalThis.document;
  const document = {
    activeElement: null,
    createElement: tag => (String(tag).toLowerCase() === "template" ? makeTemplate() : new FakeNode(tag)),
    createTextNode: text => {
      const node = new FakeNode("#text");
      node.textContent = String(text);
      return node;
    }
  };
  fakeDocument = document;
  globalThis.document = document;
  const wrapper = new FakeNode("div");
  const container = new FakeNode("div");
  container.setAttribute("data-session-id", "s-row-state");
  wrapper.appendChild(container);
  const view = createConversationView(container, {
    loadMore: () => {},
    loadResultRef: () => {}
  });
  return {
    document,
    container,
    view,
    restore() {
      globalThis.document = previous;
      fakeDocument = null;
    }
  };
}

function toolFrame(status, count = 1) {
  const messages = [{ id: "m-1", role: "user", content: "跑工具" }];
  for (let index = 1; index <= count; index += 1) {
    messages.push({
      id: `m-tool-${index}`,
      role: "tool",
      tool: { id: `call-${index}`, name: "bash", status, result: `r${index}` }
    });
  }
  return renderConversationModel(messages);
}

function rowOf(container, key) {
  return container.querySelector(`[data-conversation-key="${key}"]`);
}

test("展开的单条工具调用行在一帧新数据后仍然展开（整行重建必须把 open 带过去）", () => {
  const mounted = mountConversation();
  try {
    const { container, view } = mounted;
    view.render(toolFrame("running"), { conversationCount: 2 });
    const row = rowOf(container, "tool:call-1");
    assert.ok(row, "单条工具调用渲染成自身为 <details> 的行");
    assert.equal(row.tagName, "DETAILS");
    assert.equal(row.open, false, "默认折叠");

    row.open = true; // 用户点开了这一行
    // 喂一帧新数据：状态 running → success，行 HTML 变了 → 走整行重建。
    view.render(toolFrame("success"), { conversationCount: 2 });
    const next = rowOf(container, "tool:call-1");
    assert.notEqual(next, row, "工具行没有原地 patch 通道：这一帧确实是整行重建");
    assert.equal(next.open, true, "用户正在看的这一行不得被缩回折叠态");
  } finally {
    mounted.restore();
  }
});

test("工具域行自身展开后跨帧保持，且成员行按身份复原（滑动窗口移位时不写到别的行上）", () => {
  const mounted = mountConversation();
  try {
    const { container, view } = mounted;
    // 21 条工具调用 → 一个工具域，滑动窗口只渲染最近 20 条（第一条 call-1 被折叠）。
    view.render(toolFrame("running", 21), { conversationCount: 22 });
    const domain = rowOf(container, "tools:tool:call-1");
    assert.ok(domain, "连成一段的工具调用收敛成一个工具域");
    assert.equal(domain.tagName, "DETAILS");
    const before = domain.querySelector('[data-conversation-key="tool:call-3"]');
    assert.ok(before, "窗口内的成员行都在 DOM 里");

    domain.open = true;            // 用户展开了工具域
    before.open = true;            // 又点开了其中一个成员行
    view.render(toolFrame("success", 21), { conversationCount: 22 });

    const nextDomain = rowOf(container, "tools:tool:call-1");
    // 2026-12-18：工具域行走 append-only 补丁（域行节点身份不变），不再整行重建。
    assert.equal(nextDomain, domain, "工具域行就地打补丁：域行节点身份不变");
    assert.equal(nextDomain.open, true, "域行自身的展开态必须还在");
    assert.equal(
      nextDomain.querySelector('[data-conversation-key="tool:call-3"]').open,
      true,
      "窗口没移位时成员行的展开态按身份还原"
    );
  } finally {
    mounted.restore();
  }
});

test("滑动窗口把展开的成员挤出窗口后：展开态不写到邻行，消失的行自然清理", () => {
  const mounted = mountConversation();
  try {
    const { container, view } = mounted;
    view.render(toolFrame("running", 21), { conversationCount: 22 });
    // 这一帧窗口 = call-2..call-21（第一条被折叠进窗栏）。
    const first = rowOf(container, "tools:tool:call-1");
    const opened = first.querySelector('[data-conversation-key="tool:call-2"]');
    assert.ok(opened, "call-2 在这一帧的窗口里，序号为 0");
    opened.open = true;

    // 再喂一帧（多了一条调用）：窗口变成 call-3..call-22，call-2 被挤出窗口。
    view.render(toolFrame("success", 22), { conversationCount: 23 });
    const next = rowOf(container, "tools:tool:call-1");
    assert.equal(
      next.querySelector('[data-conversation-key="tool:call-2"]'),
      null,
      "被挤出窗口的那一行已经不在 DOM 里"
    );
    assert.equal(
      next.querySelector('[data-conversation-key="tool:call-3"]').open,
      false,
      "消失行的展开态不得顺延写到下一行上（旧实现按序号复原会这么干）"
    );
    const openMembers = next.querySelectorAll("details").filter(details => details.open);
    assert.deepEqual(openMembers, [], "没有残留的展开态：消失的行自然清理");
  } finally {
    mounted.restore();
  }
});

test("展开那一行的焦点在整行重建后回到同一枚元素（摘要）", () => {
  const mounted = mountConversation();
  try {
    const { container, view, document } = mounted;
    view.render(toolFrame("running"), { conversationCount: 2 });
    const row = rowOf(container, "tool:call-1");
    const summary = row.firstElementChild;
    assert.equal(summary.tagName, "SUMMARY", "行首是摘要（键盘展开入口）");
    row.open = true;
    document.activeElement = summary; // 键盘用户回车展开这一行

    view.render(toolFrame("success"), { conversationCount: 2 });
    const next = rowOf(container, "tool:call-1");
    assert.notEqual(next, row, "整行重建（焦点本应被打回 body）");
    assert.equal(document.activeElement, next.firstElementChild, "焦点回到新行的同一枚元素上");
  } finally {
    mounted.restore();
  }
});
