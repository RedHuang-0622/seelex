// page-files.test.mjs — 资源页（R4 + R9 详情位复用）契约测试。
//
// 红测对应 docs/2026-12-11-right-pages-refactor/plan.md §4 R4 / R9：
//   1) 两栏结构：左侧内容详情 + 右侧文件导航（复用 .code-split 四态）；
//   2) 内容详情位就是既有的 `#code-split` 抽屉节点（节点身份不变）；
//   3) 文件导航搜索过滤 + 收起为窄条（.is-preview-collapsed = 既有 28px 竖轨）；
//   4) 树点击只发 OPEN_FILE_PREVIEW_EVENT（单一通道），不自己读取/渲染/保存；
//   5) 宽度记忆 seelex.preview-pane-width、分隔条键盘 ±24px；
//   6) 源码门禁：没有第二份预览器/编辑器，四态仍归 styles.css。
//
// DOM 用最小替身驱动真实控制流（与 right-pages.test.mjs 同一手法），不依赖 jsdom。

import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { createRightPages } from "./right-pages.js";
import { OPEN_FILE_PREVIEW_EVENT } from "./page-files.js";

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
    if (name === "id") this.id = String(value);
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
  // matches / closest 只覆盖测试与页面用到的简单选择器：属性存在、.class。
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

// drawerSplit 模拟 index.html 里既有的 #code-split：一个带 .code-split 的容器，
// 里面是文件详情抽屉节点（身份在移动中保持不变）。
function fakeDrawer(doc) {
  const split = doc.createElement("div");
  split.className = "code-split";
  split.setAttribute("id", "code-split");
  const pane = doc.createElement("section");
  pane.className = "file-preview-pane is-closed";
  pane.setAttribute("id", "file-preview-pane");
  split.appendChild(pane);
  return split;
}

function fakeDocument() {
  const doc = {
    listeners: {},
    events: [],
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
    },
    dispatchEvent(event) {
      doc.events.push(event);
      return true;
    }
  };
  doc.head = doc.createElement("head");
  doc.body = doc.createElement("body");
  doc.documentElement = doc.createElement("html");
  doc.drawer = fakeDrawer(doc);
  doc.getElementById = id => (id === "code-split" ? doc.drawer : null);
  doc.defaultView = {
    addEventListener() {},
    removeEventListener() {}
  };
  return doc;
}

const FILE_TEXT = {
  "src/app.js": "const a = 1;\nconst b = 2;\n",
  "src/page-home.js": "export const home = 1;\n"
};

function base64(text) {
  return Buffer.from(text, "utf8").toString("base64");
}

function createBridge() {
  const calls = [];
  const record = (method, handler) => async (...args) => {
    calls.push({ method, args });
    return handler(...args);
  };
  const bridge = {
    WorkspaceFileCount: record("WorkspaceFileCount", () => ({ files: 2, dirs: 1, truncated: false })),
    WorkspaceTree: record("WorkspaceTree", (relPath) => {
      if (!relPath) {
        return {
          entries: [
            { name: "src", path: "src", type: "dir", count: 2 },
            { name: "README.md", path: "README.md", type: "file", size: 12 }
          ],
          truncated: false
        };
      }
      if (relPath === "src") {
        return {
          entries: [
            { name: "app.js", path: "src/app.js", type: "file", size: 22 },
            { name: "page-home.js", path: "src/page-home.js", type: "file", size: 23 }
          ],
          truncated: false
        };
      }
      return { entries: [], truncated: false };
    }),
    WorkspaceFileContent: record("WorkspaceFileContent", (path, limit) => {
      const text = FILE_TEXT[path];
      if (!text) throw new Error(`未找到 ${path}`);
      return {
        name: String(path).split("/").pop(),
        path,
        size: Buffer.byteLength(text),
        base64: base64(text),
        limit,
        truncated: false,
        text_like: true
      };
    })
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
  const storage = {
    data: new Map(),
    getItem(key) {
      return this.data.has(key) ? this.data.get(key) : null;
    },
    setItem(key, value) {
      this.data.set(key, String(value));
    },
    removeItem(key) {
      this.data.delete(key);
    }
  };
  globalThis.window = {
    go: { gui: { Bridge: bridge } },
    matchMedia: () => ({ matches: false }),
    addEventListener() {},
    removeEventListener() {}
  };
  globalThis.localStorage = storage;
  return { doc, body, tabsHost, stackHost, pages, bridge, calls, storage };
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

function byClass(root, name) {
  return collect(root, node => node.classList?.contains(name));
}

function textOf(node) {
  const own = node.textContent || "";
  return own + (node.children || []).map(textOf).join("");
}

function openFilesPage() {
  const env = setup();
  const pageBody = env.pages.openPage("files");
  return { ...env, pageBody };
}

test("资源页两栏结构：内容详情在左、文件导航在右，详情位复用既有抽屉节点", async () => {
  const env = openFilesPage();
  await settle();

  const split = findByDataset(env.pageBody, "filesSplit");
  assert.ok(split, "资源页必须有 .code-split 容器");
  assert.ok(split.classList.contains("code-split"), "必须复用既有 .code-split");
  assert.ok(split.classList.contains("is-preview-open"), "两栏常开 = .is-preview-open 状态");
  assert.equal(split.getAttribute("dir"), "rtl", "翻转栅格行内方向，让既有 preview 列落在右侧（文件导航）");

  const nav = findByDataset(env.pageBody, "filesNav");
  const detail = findByDataset(env.pageBody, "filesDetail");
  assert.ok(nav, "必须有文件导航");
  assert.ok(detail, "必须有内容详情位");
  assert.ok(nav.classList.contains("file-preview-pane"), "文件导航占用既有 preview 格（可收成 28px 竖轨）");
  assert.ok(findByDataset(env.pageBody, "filesDivider"), "必须复用既有拖拽分隔条");

  // 详情位 = index.html 里既有的 #code-split 整节点（节点身份不变 → 控制器继续生效）。
  assert.equal(env.doc.drawer.parentNode, detail, "既有 #code-split 必须被移进内容详情位");
  assert.ok(detail.children.includes(env.doc.drawer), "详情位的第一层必须有抽屉节点");
  assert.ok(collect(env.doc.drawer, node => node.attributes?.id === "file-preview-pane").length === 1,
    "抽屉里的 #file-preview-pane 必须原样保留");
  assert.ok(findByDataset(env.pageBody, "filesEmpty"), "抽屉未展开时有页面自己的空态提示");

  const tree = findByDataset(env.pageBody, "filesTree");
  assert.ok(tree.innerHTML.includes("src"), "导航必须渲染工作区目录");
  assert.ok(tree.innerHTML.includes("README.md"), "导航必须渲染工作区文件");
  assert.ok(textOf(findByDataset(env.pageBody, "filesCount")).includes("2"), "导航头部显示文件统计");
  // 不另设工作树卡片：页内只有一个导航容器。
  assert.equal(byClass(env.pageBody, "worktree-view").length, 1);
});

test("文件导航搜索过滤（已加载树）与清空恢复", async () => {
  const env = openFilesPage();
  await settle();

  const tree = findByDataset(env.pageBody, "filesTree");
  // 展开 src，让子级进入「已加载树」。
  tree.fire("click", {
    target: { closest: selector => (selector === "[data-tree-dir]" ? { dataset: { treeDir: "src" } } : null) }
  });
  await settle();
  assert.ok(tree.innerHTML.includes("app.js"), "展开目录后应看到子文件");

  const search = findByDataset(env.pageBody, "filesSearch");
  search.value = "page";
  search.fire("input");
  assert.ok(tree.innerHTML.includes("page-home.js"), "搜索 page 应保留匹配文件");
  assert.ok(!tree.innerHTML.includes("app.js"), "不匹配的文件必须被过滤");
  assert.ok(!tree.innerHTML.includes("README.md"), "根层不匹配文件必须被过滤");

  search.value = "";
  search.fire("input");
  assert.ok(tree.innerHTML.includes("README.md"), "清空搜索必须恢复目录树");
  assert.ok(tree.innerHTML.includes("app.js"), "清空搜索后子级仍在");
});

test("文件导航可收起为窄条；分隔条键盘 ±24px 且记忆宽度", async () => {
  const env = openFilesPage();
  await settle();

  const split = findByDataset(env.pageBody, "filesSplit");
  findByDataset(env.pageBody, "filesNavCollapse").fire("click");
  assert.ok(split.classList.contains("is-preview-collapsed"), "收起必须落到既有 .is-preview-collapsed（28px 竖轨）");
  findByDataset(env.pageBody, "filesNavExpand").fire("click");
  assert.ok(!split.classList.contains("is-preview-collapsed"), "点竖轨必须展开文件导航");

  const divider = findByDataset(env.pageBody, "filesDivider");
  const start = parseFloat(split.style.getPropertyValue("--preview-w"));
  assert.ok(start > 0, "初始宽度必须落到 --preview-w");

  divider.fire("keydown", { key: "ArrowLeft" });
  assert.equal(parseFloat(split.style.getPropertyValue("--preview-w")), start + 24, "ArrowLeft（向左拖）加宽导航 24px");
  assert.equal(globalThis.localStorage.getItem("seelex.preview-pane-width"), String(start + 24));

  divider.fire("keydown", { key: "ArrowRight" });
  assert.equal(parseFloat(split.style.getPropertyValue("--preview-w")), start, "ArrowRight 收窄 24px");
  assert.equal(globalThis.localStorage.getItem("seelex.preview-pane-width"), String(start));
});

test("点文件只发单一 CustomEvent：由 app.js 转调既有 openFilePreview", async () => {
  const env = openFilesPage();
  await settle();

  const tree = findByDataset(env.pageBody, "filesTree");
  tree.fire("click", {
    target: { closest: selector => (selector === "[data-tree-dir]" ? { dataset: { treeDir: "src" } } : null) }
  });
  await settle();

  tree.fire("click", {
    target: {
      closest: selector => (selector === "[data-file-open]"
        ? { dataset: { fileOpen: "src/app.js", fileName: "app.js", fileSize: "22" } }
        : null)
    }
  });
  await settle();

  assert.equal(env.doc.events.length, 1, "一次点击只发一个通道事件");
  const [event] = env.doc.events;
  assert.equal(event.type, OPEN_FILE_PREVIEW_EVENT);
  assert.equal(event.detail.path, "src/app.js");
  assert.equal(event.detail.name, "app.js");
  assert.equal(
    env.calls.some(call => call.method === "WorkspaceFileContent"),
    false,
    "页面不得自己读取文件正文（读取/渲染/保存归 file-preview.js 的控制器）"
  );
  assert.deepEqual(env.pages.openIds(), ["files"], "点文件不得打开子页/新页面");
  assert.equal(env.calls.filter(call => call.method === "WorkspaceFileCount").length, 1, "文件统计只拉一次");
});

test("复用既有预览布局与唯一出口（源码门禁）", async () => {
  const source = await readFile(join(DIR, "page-files.js"), "utf8");
  for (const token of [
    "code-split",
    "is-preview-open",
    "is-preview-collapsed",
    "file-split-divider",
    "seelex.preview-pane-width",
    "createWorkTreeView",
    "renderWorkTreeHTML",
    "OPEN_FILE_PREVIEW_EVENT",
    "CustomEvent",
    "dispatchEvent",
    "WorkspaceTree",
    "WorkspaceFileCount"
  ]) {
    assert.ok(source.includes(token), `page-files.js 应复用/使用 ${token}`);
  }
  assert.ok(!source.includes("matchMedia"), "reduced-motion 判据只在 motion.js，不得复制");
  assert.ok(!source.includes("window.go"), "Bridge 唯一出口是 bridge-api.js");
  assert.ok(!/addEventListener\(\s*["']seelex:event/.test(source), "页面不得自己订阅事件流");
  assert.ok(!source.includes("EventsOn("), "页面不得自己订阅事件流");
  // 单一实现：读取 / 渲染 / 保存都不许在本页重写。
  for (const forbidden of ["WorkspaceFileContent", "renderReadOnlyContent", "WorkspaceWriteFile", "base64ToBytes"]) {
    assert.ok(!source.includes(forbidden), `page-files.js 不得出现第二份预览实现：${forbidden}`);
  }

  // 四态仍是 styles.css 那一份（本页不复制布局判据）。
  const css = await readFile(join(DIR, "styles.css"), "utf8");
  for (const rule of [
    ".code-split.is-preview-open {",
    ".code-split.is-preview-open.is-panes-hidden {",
    ".code-split.is-preview-open.is-preview-collapsed {",
    ".file-split-divider {"
  ]) {
    assert.ok(css.includes(rule), `styles.css 必须仍保留 ${rule}`);
  }
  assert.ok(/\.file-split-divider\s*\{[^}]*grid-area:\s*divider/.test(css), "分隔条仍归 .code-split 的 divider 格");
  assert.ok(/\.is-preview-collapsed\s*\{[^}]*grid-template-columns:\s*28px/.test(css), "竖轨态仍是 28px");

  // 回归（2026-12-11 用户现场）：搜索框旁的「收起文件导航」是裸 button，未重置
  // Pico 的深色底/大内边距 → 被画成又黑又大的块。图标键几何必须由 .code-pane-refresh 唯一决定。
  const refreshRule = /\.code-pane-refresh\s*\{([^}]*)\}/.exec(css);
  assert.ok(refreshRule, "styles.css 必须有 .code-pane-refresh 规则");
  assert.match(refreshRule[1], /border:\s*0/, "收起键必须去掉 Pico 按钮边框");
  assert.match(refreshRule[1], /background:\s*transparent/, "收起键不得继承 Pico 深色按钮底");
  assert.match(refreshRule[1], /padding:\s*0/, "收起键不吃按钮默认内边距");
  assert.match(refreshRule[1], /width:\s*24px/, "收起键是 24px 图标键，不是撑满的按钮");
});
