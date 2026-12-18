// gui/frontend/dist/conversation-tool-domain-append.test.mjs —— 工具轮（工具域）更新必须走 append-only 落地。
//
// 现场：一次工具过程（对话区里的"工具域"）里连续跑几十次工具。旧实现里，工具域
// 那一行的 HTML 一变，就用 replaceWith 把整行 <details class="tool-run tool-domain">
// 重建一次，再对整行播一次 translateY(10px) 的 spring——用户看到的是"对话区闪一下"。
//
// 判据（append-only 落地）：
//   1) 域行节点身份在更新前后不变（不整块重建 DOM）；
//   2) 新增的工具条目只追加，既有成员节点身份不变；
//   3) 既有成员状态变化时就地打补丁（成员节点不重建）；
//   4) 滑动窗口与「加载更早 / 全部」按 key 对账，不整块换列表。
//
// DOM 用最小替身（同 conversation-row-state.test.mjs 的手法）：本仓库没有
// jsdom/node_modules，DOM 相关用例一律自带替身；文本节点保留，因为本用例要断言
// 状态文案（"已完成" / 摘要文案）。
import assert from "node:assert/strict";
import test from "node:test";

import { createConversationView } from "./conversation-view.js";
import { renderConversationModel } from "./components.js";

const VOID_TAGS = new Set(["area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr"]);

// 整块替换日志：任何 replaceWith 都会留下"被替换节点的行 key"，
// 用来证明工具域更新路径不再重建 DOM。
const replaceLog = [];

let fakeDocument = null;

class FakeNode {
  constructor(tag = "div") {
    this.tagName = String(tag).toUpperCase();
    this.childNodes = [];
    this.parentNode = null;
    this.dataset = {};
    this.attrs = {};
    this.style = {};
    this._classes = [];
    this.open = false;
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

  get nodeType() { return this.tagName === "#TEXT" ? 3 : 1; }
  get children() { return this.childNodes.filter(node => node.nodeType === 1); }
  get className() { return this._classes.join(" "); }
  set className(value) { this._classes = String(value || "").split(/\s+/).filter(Boolean); }
  get parentElement() { return this.parentNode; }
  get attributes() { return Object.entries(this.attrs).map(([name, value]) => ({ name, value })); }
  get firstElementChild() { return this.children[0] || null; }

  get textContent() {
    if (this.nodeType === 3) return this._text || "";
    return this.childNodes.map(node => node.textContent).join("");
  }

  set textContent(value) {
    this.childNodes = [];
    this.appendChild(new FakeText(String(value ?? "")));
  }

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
    this.childNodes.push(child);
    return child;
  }

  append(...kids) { for (const kid of kids) this.appendChild(kid); }

  prepend(...kids) {
    for (const kid of kids.reverse()) this.childNodes.unshift(kid);
    for (const kid of kids) kid.parentNode = this;
  }

  replaceChildren(...kids) {
    for (const old of this.childNodes) old.parentNode = null;
    this.childNodes = [];
    for (const kid of kids) this.appendChild(kid);
  }

  insertBefore(child, ref) {
    const index = ref ? this.childNodes.indexOf(ref) : -1;
    child.parentNode = this;
    if (index < 0) this.childNodes.push(child);
    else this.childNodes.splice(index, 0, child);
    return child;
  }

  remove() {
    const parent = this.parentNode;
    if (!parent) return;
    const index = parent.childNodes.indexOf(this);
    if (index >= 0) parent.childNodes.splice(index, 1);
    this.parentNode = null;
  }

  replaceWith(next) {
    const parent = this.parentNode;
    if (!parent) return;
    const index = parent.childNodes.indexOf(this);
    if (index < 0) return;
    replaceLog.push(String(this.dataset?.conversationKey || this.tagName || ""));
    next.parentNode = parent;
    parent.childNodes.splice(index, 1, next);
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

class FakeText extends FakeNode {
  constructor(text = "") {
    super("#text");
    this._text = String(text);
  }
  get textContent() { return this._text; }
  set textContent(value) { this._text = String(value ?? ""); }
}

// matchesSelector 只认本项目渲染层真的用到的形态：`tag`、`.class`、`[attr]`、
// `[attr="v"]`（可叠加），不支持组合子——遇到组合子一律不匹配。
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

// parseHTML 把行 HTML 解析成替身节点树：标签 + 属性 + 文本节点齐全。
function parseHTML(html) {
  const root = new FakeNode("#fragment");
  const stack = [root];
  const tokenPattern = /<!--[\s\S]*?-->|<\/?([a-zA-Z][\w:-]*)((?:"[^"]*"|'[^']*'|[^>"'])*)>|([^<]+)/g;
  let match;
  while ((match = tokenPattern.exec(html))) {
    if (match[0].startsWith("<!--")) continue;
    if (match[3] !== undefined) {
      const text = match[3];
      if (text.trim()) stack[stack.length - 1].appendChild(new FakeText(text));
      continue;
    }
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

function mountConversation() {
  const previous = globalThis.document;
  const document = {
    activeElement: null,
    createElement: tag => (String(tag).toLowerCase() === "template" ? makeTemplate() : new FakeNode(tag)),
    createTextNode: text => new FakeText(String(text))
  };
  fakeDocument = document;
  globalThis.document = document;
  const wrapper = new FakeNode("div");
  const container = new FakeNode("div");
  container.setAttribute("data-session-id", "s-append");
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

// toolFrame 造一帧对话：一条用户消息 + N 条工具调用（连续工具调用会收敛成一个工具域）。
function toolFrame(statuses) {
  const list = Array.isArray(statuses) ? statuses : [statuses];
  const messages = [{ id: "m-1", role: "user", content: "跑工具" }];
  list.forEach((status, index) => {
    messages.push({
      id: `m-tool-${index + 1}`,
      role: "tool",
      tool: { id: `call-${index + 1}`, name: "bash", status, result: `r${index + 1}` }
    });
  });
  return renderConversationModel(messages);
}

function rowOf(container, key) {
  return container.querySelector(`[data-conversation-key="${key}"]`);
}

// domainMembers 取工具域抽屉里的成员行（带 data-conversation-key 的元素子节点）。
function domainMembers(domain) {
  const list = domain?.querySelector?.(".tool-domain-list");
  return list ? Array.from(list.children).filter(child => String(child.dataset?.conversationKey || "")) : [];
}

function memberKeys(domain) {
  return domainMembers(domain).map(node => String(node.dataset.conversationKey));
}

function domainReplacements() {
  return replaceLog.filter(key => key.startsWith("tools:") || key.startsWith("tool:"));
}

const DOMAIN_KEY = "tools:tool:call-1";

test("工具域更新不整块重建：域行节点身份保持且整块替换计数不增", () => {
  const mounted = mountConversation();
  try {
    const { container, view } = mounted;
    view.render(toolFrame(["running", "running"]), { conversationCount: 3 });
    const domain = rowOf(container, DOMAIN_KEY);
    assert.ok(domain, "连成一段的工具调用收敛成一个工具域");
    assert.equal(domain.tagName, "DETAILS");
    // 轮级状态是**成员聚合**的结果（2026-12-18 轮级状态聚合）：轮级容器不再
    // 承载成员状态类（is-error / is-success / is-running / is-cancelled），
    // 失败与运行态只落在成员行自己身上；轮级相用 data-tool-domain-phase 表达。
    assert.ok(!domain.classList.contains("is-running"), "轮级容器不承载成员状态类");
    assert.equal(domain.getAttribute("data-tool-domain-phase"), "running", "任一成员在跑 → 轮级运行中");
    replaceLog.length = 0;

    view.render(toolFrame(["running", "success"]), { conversationCount: 3 });

    const next = rowOf(container, DOMAIN_KEY);
    assert.equal(next, domain, "工具域更新必须就地打补丁：域行节点身份不变");
    assert.deepEqual(domainReplacements(), [], "工具域更新不得整块替换 DOM");
    assert.ok(!domain.classList.contains("is-success"), "轮级容器不承载成员状态类");
    assert.ok(!domain.classList.contains("is-running"), "轮级容器不承载成员状态类");
    assert.equal(
      domain.getAttribute("data-tool-domain-phase"),
      "running",
      "仍有一条成员在跑 → 轮级保持运行中（不随最后一条静默翻转）"
    );
    assert.match(
      domain.querySelector(".tool-domain-status").textContent,
      /正在运行 1\/2/,
      "轮级角标给出仍在运行的成员数（append-only 补丁只复制 textContent）"
    );
    assert.match(
      domain.querySelector(".tool-domain-summary-text").textContent,
      /bash 了 2 次/,
      "折叠摘要仍显示该域的调用统计"
    );
  } finally {
    mounted.restore();
  }
});

test("工具域新成员只追加到窗口末尾，既有成员身份不变", () => {
  const mounted = mountConversation();
  try {
    const { container, view } = mounted;
    view.render(toolFrame(["success", "success"]), { conversationCount: 3 });
    const domain = rowOf(container, DOMAIN_KEY);
    const before = new Map(domainMembers(domain).map(node => [String(node.dataset.conversationKey), node]));
    assert.deepEqual([...before.keys()], ["tool:call-1", "tool:call-2"]);
    replaceLog.length = 0;

    view.render(toolFrame(["success", "success", "success"]), { conversationCount: 4 });

    const next = rowOf(container, DOMAIN_KEY);
    assert.equal(next, domain, "域行不得整块重建");
    assert.deepEqual(memberKeys(next), ["tool:call-1", "tool:call-2", "tool:call-3"], "新成员追加到窗口末尾");
    for (const [key, node] of before) {
      assert.equal(
        domainMembers(next).find(item => String(item.dataset.conversationKey) === key),
        node,
        `既有成员 ${key} 的节点身份不变`
      );
    }
    assert.deepEqual(domainReplacements(), [], "新增成员只追加，不得整块替换 DOM");
  } finally {
    mounted.restore();
  }
});

test("既有成员状态变化时就地打补丁，不重建成员节点", () => {
  const mounted = mountConversation();
  try {
    const { container, view } = mounted;
    view.render(toolFrame(["success", "running"]), { conversationCount: 3 });
    const domain = rowOf(container, DOMAIN_KEY);
    const member = rowOf(container, "tool:call-2");
    assert.ok(member, "成员行渲染在工具域抽屉里");
    assert.ok(member.classList.contains("is-running"));
    replaceLog.length = 0;

    view.render(toolFrame(["success", "success"]), { conversationCount: 3 });

    const nextDomain = rowOf(container, DOMAIN_KEY);
    assert.equal(nextDomain, domain, "域行不得整块重建");
    const nextMember = rowOf(container, "tool:call-2");
    assert.equal(nextMember, member, "成员节点不得重建");
    assert.deepEqual(domainReplacements(), [], "成员状态变化不得整块替换 DOM");
    assert.ok(nextMember.classList.contains("is-success"), "成员状态类就地更新");
    assert.ok(!nextMember.classList.contains("is-running"));
    assert.match(nextMember.querySelector(".tool-state").textContent, /已完成/, "成员状态文案就地更新");
  } finally {
    mounted.restore();
  }
});

test("窗口滑动与加载更早/全部：成员集合按 key 对账", () => {
  const mounted = mountConversation();
  try {
    const { container, view } = mounted;
    const many = count => Array.from({ length: count }, () => "success");
    view.render(toolFrame(many(60)), { conversationCount: 61 });
    const domain = rowOf(container, DOMAIN_KEY);
    assert.deepEqual(
      memberKeys(domain).slice(0, 2),
      ["tool:call-41", "tool:call-42"],
      "滑动窗口默认只渲染最近 20 条"
    );
    assert.equal(memberKeys(domain).length, 20);
    const kept = rowOf(container, "tool:call-42");
    replaceLog.length = 0;

    // 再来一条：窗口右移，call-41 被挤出，call-61 进入。
    view.render(toolFrame(many(61)), { conversationCount: 62 });
    const next = rowOf(container, DOMAIN_KEY);
    assert.equal(next, domain, "域行不得整块重建");
    assert.deepEqual(
      memberKeys(next).slice(0, 2),
      ["tool:call-42", "tool:call-43"],
      "窗口滑动按 key 对账：最早的一条被挤出"
    );
    assert.equal(rowOf(container, "tool:call-42"), kept, "窗口内既有成员身份不变");
    assert.equal(rowOf(container, "tool:call-41"), null, "被挤出窗口的成员已离开 DOM");
    assert.deepEqual(domainReplacements(), [], "窗口滑动不得整块替换 DOM");

    // 「加载更早」：窗口扩到 20+30，早期成员按 key 补回，既有成员不得重建。
    const click = container.listeners.get("click");
    assert.ok(click, "对话列挂了 click 委托");
    click({
      preventDefault() {},
      target: { closest: sel => (sel === "[data-tool-domain-more]" ? { dataset: { toolDomainMore: DOMAIN_KEY } } : null) }
    });
    assert.equal(view.domainLimit(DOMAIN_KEY), 50, "加载更早把窗口扩到 20+30");
    const expanded = rowOf(container, DOMAIN_KEY);
    assert.equal(expanded, domain, "展开不得整块替换域行");
    assert.equal(memberKeys(expanded).length, 50, "展开后窗口里是 50 条");
    assert.deepEqual(
      memberKeys(expanded).slice(0, 3),
      ["tool:call-12", "tool:call-13", "tool:call-14"],
      "更早的成员按 key 补回窗口"
    );
    assert.equal(
      rowOf(container, "tool:call-42"),
      kept,
      "展开后既有成员仍不得重建"
    );
    assert.deepEqual(domainReplacements(), [], "加载更早不得整块替换 DOM");
  } finally {
    mounted.restore();
  }
});

test("工具域补丁兼容真实 HTMLCollection（children 没有数组 .filter）", () => {
  const mounted = mountConversation();
  try {
    const { container, view } = mounted;
    view.render(toolFrame(["success", "success"]), { conversationCount: 3 });
    const domain = rowOf(container, DOMAIN_KEY);
    const list = domain.querySelector(".tool-domain-list");
    assert.ok(list, "工具域抽屉列表存在");
    // 真浏览器里 Element.children 是 HTMLCollection（可索引/可迭代但没有 .filter）；
    // 假 DOM 用数组模拟，故在实例上覆写一个无数组方法的集合，钉住数组转换。
    Object.defineProperty(list, "children", {
      configurable: true,
      get() {
        const arr = this.childNodes.filter(node => node.nodeType === 1);
        const coll = { length: arr.length, indexOf: item => arr.indexOf(item) };
        arr.forEach((node, i) => { coll[i] = node; });
        coll[Symbol.iterator] = function* () { yield* arr; };
        return coll;
      }
    });
    view.render(toolFrame(["success", "running"]), { conversationCount: 3 });
    const next = rowOf(container, DOMAIN_KEY);
    assert.equal(next, domain, "HTMLCollection 下仍走就地补丁而不是抛错/整行替换");
    assert.equal(memberKeys(domain).length, 2, "补丁后成员仍对账完整");
  } finally {
    mounted.restore();
  }
});
