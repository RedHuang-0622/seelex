// page-git.test.mjs — Git 页（R4）契约测试。
//
// 红测对应 docs/2026-12-11-right-pages-refactor/plan.md §4 R4：
//   1) 提交列表与工作区更改都在本页保留；
//   2) 提交行点击经 right-pages.requestPage 打开 commit:<hash> diff 子页，
//      子页渲染改动文件列表与增删行底色；
//   3) 工作区更改行打开 diff 子页（WorkspaceDiff + diff-view.js 唯一渲染器）；
//   4) 端口只允许 frontend-ports.md §3.3 清单内的方法。
//
// DOM 用最小替身驱动真实控制流（与 right-pages.test.mjs 同一手法）。

import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { createRightPages } from "./right-pages.js";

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

class FakeStyle {
  constructor() {
    this.props = new Map();
  }
  setProperty(name, value) {
    this.props.set(name, String(value));
  }
  getPropertyValue(name) {
    return this.props.get(name) || "";
  }
}

class FakeElement {
  constructor(tag = "div") {
    this.tagName = String(tag).toUpperCase();
    this.classList = new FakeClassList();
    this.style = new FakeStyle();
    this.children = [];
    this.parentNode = null;
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.textContent = "";
    this.hidden = false;
    this.draggable = false;
    this.type = "";
    this.value = "";
    this.placeholder = "";
    this.title = "";
    this.ownerDocument = null;
    this._html = "";
  }
  set className(value) {
    this.classList = new FakeClassList();
    for (const name of String(value).split(/\s+/).filter(Boolean)) this.classList.add(name);
  }
  get className() {
    return this.classList.value;
  }
  set innerHTML(value) {
    this._html = String(value ?? "");
    this.children = [];
    this.textContent = "";
  }
  get innerHTML() {
    return this._html;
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
    this.children.push(child);
    return child;
  }
  append(...nodes) {
    for (const node of nodes) this.appendChild(typeof node === "string" ? { textContent: node } : node);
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
  matches(selector) {
    const attr = /^\[data-([\w-]+)\]$/.exec(selector);
    if (attr) {
      const key = attr[1].replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      return this.dataset[key] !== undefined;
    }
    if (selector.startsWith(".")) return this.classList.contains(selector.slice(1));
    return this.tagName === String(selector).toUpperCase();
  }
  closest(selector) {
    let node = this;
    while (node) {
      if (typeof node.matches === "function" && node.matches(selector)) return node;
      node = node.parentNode;
    }
    return null;
  }
  getBoundingClientRect() {
    return { left: 0, right: 600, width: 600, top: 0, height: 400 };
  }
}

function fakeDocument() {
  const doc = {
    listeners: {},
    createElement(tag) {
      const node = new FakeElement(tag);
      node.ownerDocument = doc;
      return node;
    },
    addEventListener(type, handler) {
      doc.listeners[type] = [...(doc.listeners[type] || []), handler];
    },
    removeEventListener(type, handler) {
      doc.listeners[type] = (doc.listeners[type] || []).filter(item => item !== handler);
    }
  };
  doc.head = doc.createElement("head");
  doc.body = doc.createElement("body");
  doc.documentElement = doc.createElement("html");
  doc.defaultView = {
    addEventListener() {},
    removeEventListener() {}
  };
  return doc;
}

const COMMIT = {
  hash: "abc1234def5678",
  short_hash: "abc1234",
  author: "worker",
  date: "12-11 16:21",
  parents: ["parent000"],
  subject: "fix(gui): scope queue action indices"
};

const COMMIT_DETAIL = {
  hash: COMMIT.hash,
  short_hash: COMMIT.short_hash,
  author: COMMIT.author,
  date: COMMIT.date,
  parents: COMMIT.parents,
  subject: COMMIT.subject,
  files: [
    {
      path: "gui/frontend/dist/client-state.js",
      kind: "modified",
      status: "M",
      letter: "M",
      additions: 12,
      deletions: 3
    },
    {
      path: "store/queue_consume.go",
      kind: "added",
      status: "A",
      letter: "A",
      additions: 4,
      deletions: 0
    }
  ],
  total: 2,
  truncated: false,
  error: "",
  root: ""
};

const CHANGES = {
  entries: [
    {
      path: "gui/frontend/dist/app.js",
      kind: "modified",
      status: "M",
      letter: "M",
      old_path: "",
      staged: false,
      added: 3,
      deleted: 1
    }
  ],
  branch: "main",
  total: 1,
  total_added: 3,
  total_deleted: 1,
  error: "",
  root: ""
};

function createBridge() {
  const calls = [];
  const record = (method, handler) => async (...args) => {
    calls.push({ method, args });
    return handler(...args);
  };
  const repos = [
    { rel: ".", name: "seelex", primary: true, branch: "main" },
    { rel: "sub", name: "sub", primary: false, branch: "dev" }
  ];
  const bridge = {
    WorkspaceGitRepos: record("WorkspaceGitRepos", () => ({ root: "", repos, truncated: false, scanned: 2, error: "" })),
    WorkspaceGitLog: record("WorkspaceGitLog", (repo) => ({
      commits: repo === "sub"
        ? [{ hash: "def5678aaaa", short_hash: "def5678", parents: [], subject: "second repo commit" }]
        : [COMMIT],
      truncated: false,
      error: "",
      root: ""
    })),
    WorkspaceChanges: record("WorkspaceChanges", () => CHANGES),
    WorkspaceGitCommitDetail: record("WorkspaceGitCommitDetail", () => COMMIT_DETAIL),
    WorkspaceGitCommitFileContent: record("WorkspaceGitCommitFileContent", (repo, hash, path, limit) => ({
      name: String(path).split("/").pop(),
      path,
      size: 4,
      base64: Buffer.from("x\n").toString("base64"),
      limit,
      truncated: false,
      text_like: true
    })),
    WorkspaceFileContent: record("WorkspaceFileContent", (path, limit) => ({
      name: String(path).split("/").pop(),
      path,
      size: 4,
      base64: Buffer.from("x\n").toString("base64"),
      limit,
      truncated: false,
      text_like: true
    }))
  };
  return { bridge, calls };
}

function setup() {
  const doc = fakeDocument();
  const body = new FakeElement("body");
  const tabsHost = new FakeElement("div");
  const stackHost = new FakeElement("div");
  const pages = createRightPages({ doc, body, tabsHost, stackHost });
  const { bridge, calls } = createBridge();
  globalThis.window = {
    go: { gui: { Bridge: bridge } },
    matchMedia: () => ({ matches: false }),
    addEventListener() {},
    removeEventListener() {}
  };
  return { doc, body, tabsHost, stackHost, pages, bridge, calls };
}

const tick = () => new Promise(resolve => setTimeout(resolve, 0));
async function settle(times = 8) {
  for (let index = 0; index < times; index += 1) await tick();
}

function collect(root, predicate, out = []) {
  if (!root) return out;
  if (predicate(root)) out.push(root);
  for (const child of root.children || []) collect(child, predicate, out);
  return out;
}

function findByDataset(root, key) {
  return collect(root, node => node.dataset && node.dataset[key] !== undefined)[0] || null;
}

function pageBodyOf(env, id) {
  return env.stackHost.children.find(node => node.dataset.pageId === id) || null;
}

test("Git 页保留提交列表与工作区更改，并在页内渲染仓库标签", async () => {
  const env = setup();
  env.pages.openPage("git");
  await settle();

  const log = findByDataset(pageBodyOf(env, "git"), "gitLog");
  assert.ok(log.innerHTML.includes("fix(gui): scope queue action indices"), "提交列表必须在页内");
  const changes = findByDataset(pageBodyOf(env, "git"), "gitChanges");
  assert.ok(changes.innerHTML.includes("app.js"), "工作区更改必须在页内");

  const repoHost = findByDataset(pageBodyOf(env, "git"), "gitRepos");
  assert.ok(repoHost.innerHTML.includes("data-git-repo"), "多仓库时渲染仓库标签");

  assert.ok(
    env.calls.some(call => call.method === "WorkspaceGitLog" && call.args[0] === "."),
    "提交列表经 WorkspaceGitLog 拉取"
  );
  assert.ok(env.calls.some(call => call.method === "WorkspaceChanges" && call.args[0] === "."));
  assert.ok(env.calls.some(call => call.method === "WorkspaceGitRepos"));
});

test("提交行点击经 requestPage 打开 commit:<hash> 子页：改动文件列表 + 增删行底色", async () => {
  const env = setup();
  env.pages.openPage("git");
  await settle();

  const log = findByDataset(pageBodyOf(env, "git"), "gitLog");
  log.fire("click", {
    target: {
      closest: selector => (selector === "[data-git-commit]" ? { dataset: { gitCommit: COMMIT.hash } } : null)
    }
  });
  await settle();

  assert.ok(env.pages.openIds().includes(`commit:${COMMIT.hash}`), "提交行必须经 requestPage 打开 commit:<hash> 子页");
  const sub = pageBodyOf(env, `commit:${COMMIT.hash}`);
  assert.ok(sub, "子页必须真实挂到页面堆栈");
  await settle();

  const detail = findByDataset(sub, "gitCommitDetail");
  assert.ok(detail.innerHTML.includes("gui/frontend/dist/client-state.js"), "子页渲染改动文件列表");
  assert.ok(detail.innerHTML.includes("store/queue_consume.go"));

  const stats = findByDataset(sub, "gitCommitStats");
  assert.ok(stats.innerHTML.includes("diff-line is-add"), "增行必须有 add 底色");
  assert.ok(stats.innerHTML.includes("+12"), "增行行数来自 git numstat");
  assert.ok(stats.innerHTML.includes("diff-line is-del"), "删行必须有 del 底色");
  assert.ok(stats.innerHTML.includes("−3"), "删行行数来自 git numstat");

  assert.ok(
    env.calls.some(call => call.method === "WorkspaceGitCommitDetail" && call.args[1] === COMMIT.hash),
    "提交详情经 WorkspaceGitCommitDetail 拉取"
  );
});

test("工作区更改行打开文件详情子页（WorkspaceFileContent + file-preview 唯一分派）", async () => {
  const env = setup();
  env.pages.openPage("git");
  await settle();

  const changes = findByDataset(pageBodyOf(env, "git"), "gitChanges");
  changes.fire("click", {
    target: {
      closest: selector => (selector === "[data-change-path]"
        ? { dataset: { changePath: "gui/frontend/dist/app.js", changeName: "app.js" } }
        : null)
    }
  });
  await settle();

  const id = "file:gui/frontend/dist/app.js";
  assert.ok(env.pages.openIds().includes(id), "工作区更改行必须打开文件详情子页");
  assert.ok(
    env.calls.some(call => call.method === "WorkspaceFileContent" && call.args[0] === "gui/frontend/dist/app.js"),
    "文件详情必须经 WorkspaceFileContent 端口读取"
  );
});

test("切换仓库标签按 rel 重新拉取", async () => {
  const env = setup();
  env.pages.openPage("git");
  await settle();

  const repoHost = findByDataset(pageBodyOf(env, "git"), "gitRepos");
  repoHost.fire("click", {
    target: { closest: selector => (selector === "[data-git-repo]" ? { dataset: { gitRepo: "sub" } } : null) }
  });
  await settle();

  const log = findByDataset(pageBodyOf(env, "git"), "gitLog");
  assert.ok(log.innerHTML.includes("second repo commit"), "切换仓库后提交列表必须换成该仓库的数据");
  assert.ok(
    env.calls.some(call => call.method === "WorkspaceGitLog" && call.args[0] === "sub"),
    "必须以选中的 rel 调 WorkspaceGitLog"
  );
});

test("页面只经 requestPage 跨页、Bridge 只走 bridge-api、只用清单内端口（源码门禁）", async () => {
  const source = await readFile(join(DIR, "page-git.js"), "utf8");
  assert.ok(source.includes('from "./right-pages.js"'), "跨页唯一入口是 right-pages.requestPage");
  assert.ok(!source.includes("window.go"), "Bridge 唯一出口是 bridge-api.js");
  assert.ok(!/addEventListener\(\s*["']seelex:event/.test(source), "页面不得自己订阅事件流");
  assert.ok(!source.includes("EventsOn("), "页面不得自己订阅事件流");
  assert.ok(!source.includes("matchMedia"), "reduced-motion 判据只在 motion.js");
  for (const method of [
    "WorkspaceGitRepos",
    "WorkspaceGitLog",
    "WorkspaceChanges",
    "WorkspaceGitCommitDetail",
    "WorkspaceGitCommitFileContent",
    "WorkspaceFileContent"
  ]) {
    assert.ok(source.includes(method), `page-git.js 必须使用 ${method}`);
  }
  // diff 渲染只有 app.js 的 diff-view 一条路（见 diff-channel-wiring.test.mjs）。
  assert.ok(!source.includes('from "./diff-view.js"'), "page-git.js 不得再引 diff-view.js");
  // 端口清单外的方法不得出现。
  for (const forbidden of ["WorkspaceWriteFile", "TeammateSessionLive", "SubagentSessionDetail"]) {
    assert.ok(!source.includes(forbidden), `不得调用清单外方法 ${forbidden}`);
  }
});
