// workspace-changes-channel.test.mjs — R9 修复批次：恢复「工作区变更读数」的唯一数据通道。
//
// 现场（R9b 删旧 explorer 链之后）：
//   · page-git.js 是 WorkspaceChanges 的唯一拉取方，但它只把结果画在自己的页面里；
//   · 右栏概览的「变更」读数写死 `changes: null`（app.js），没有数据源；
//   · 文件详情 chip 的「看 diff」入口（file-preview.js 的 diffPaths / onDiff）
//     app.js 没传 → 入口消失。
//
// 本文件钉住修复后的形态（单一生产者 / 单消费者，AGENTS §8）：
//   1) WorkspaceChanges 只有 page-git.js 一个调用点；
//   2) page-git 每次成功拉取后在 document 上发 WORKSPACE_CHANGES_EVENT，detail 是
//      { repo, view }，view 已由 workspaceChangesView 归一化；页面销毁后不再发；
//   3) app.js 只有一处监听，只接受工作区根仓库（"." / ""）；写 lastWorkspaceChanges
//      与 changedPaths（clear + add 保持 Set 身份）；
//   4) renderRightOverview 消费 lastWorkspaceChanges；file-preview 接回
//      diffPaths / onDiff；工作区切换清空旧读数；
//   5) 归一化只有一份：app.js 不再 import / 调用 workspaceChangesView。
//
// DOM 用最小替身驱动真实控制流（与 page-git.test.mjs 同一手法），不依赖 jsdom。

import assert from "node:assert/strict";
import test from "node:test";
import { readdir, readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { WORKSPACE_CHANGES_EVENT, mount } from "./page-git.js";

const DIR = dirname(fileURLToPath(import.meta.url));
const [pageGitSource, appSource] = await Promise.all([
  readFile(join(DIR, "page-git.js"), "utf8"),
  readFile(join(DIR, "app.js"), "utf8")
]);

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
    this.textContent = "";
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
  appendChild(child) {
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
}

function fakeDocument() {
  const events = [];
  const doc = {
    events,
    createElement(tag) {
      const node = new FakeElement(tag);
      node.ownerDocument = doc;
      return node;
    },
    dispatchEvent(event) {
      events.push(event);
      return true;
    }
  };
  doc.head = doc.createElement("head");
  doc.body = doc.createElement("body");
  doc.documentElement = doc.createElement("html");
  return doc;
}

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

function createInvoke(repos = {}) {
  const calls = [];
  const record = (method, handler) => async (...args) => {
    calls.push({ method, args });
    return handler(...args);
  };
  const invoke = record("dispatch", () => null);
  const bridge = {
    WorkspaceGitRepos: record("WorkspaceGitRepos", () => ({
      root: "",
      repos: [
        { rel: ".", name: "seelex", primary: true, branch: "main" },
        { rel: "sub", name: "sub", primary: false, branch: "dev" }
      ],
      truncated: false,
      scanned: 2,
      error: ""
    })),
    WorkspaceGitLog: record("WorkspaceGitLog", repo => ({
      commits: [{ hash: "abc1234def5678", short_hash: "abc1234", parents: [], subject: `commit@${repo}` }],
      truncated: false,
      error: "",
      root: ""
    })),
    WorkspaceChanges: record("WorkspaceChanges", () => repos.changes || CHANGES)
  };
  return { invoke: (...args) => bridge[args[0]] ? bridge[args[0]](...args.slice(1)) : invoke(...args), calls };
}

function mountPage() {
  const doc = fakeDocument();
  const host = doc.createElement("section");
  const { invoke, calls } = createInvoke();
  const handle = mount(host, { invoke });
  return { doc, host, handle, calls };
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

function changeEvents(doc) {
  return doc.events.filter(event => event.type === WORKSPACE_CHANGES_EVENT);
}

function sourceBody(source, header, span = 1600) {
  const start = source.indexOf(header);
  assert.ok(start >= 0, `没找到 ${header}`);
  return source.slice(start, start + span);
}

test("WorkspaceChanges 只有一个调用点：page-git.js（其它 .js 零调用）", async () => {
  const files = (await readdir(DIR)).filter(name => name.endsWith(".js"));
  const callers = [];
  for (const name of files) {
    const source = await readFile(join(DIR, name), "utf8");
    if (source.includes('invoke("WorkspaceChanges"')) callers.push(name);
  }
  assert.deepEqual(callers, ["page-git.js"], "第二个调用点就是第二份读数来源");
  assert.equal(
    (pageGitSource.match(/invoke\("WorkspaceChanges"/g) || []).length,
    1,
    "page-git.js 内也只能有一个调用点"
  );
});

test("page-git 在每次成功拉取后广播归一化视图（repo + view）", async () => {
  assert.equal(WORKSPACE_CHANGES_EVENT, "seelex:workspace-changes", "事件名由页面导出唯一常量");
  assert.match(pageGitSource, /export const WORKSPACE_CHANGES_EVENT = "seelex:workspace-changes"/);
  assert.match(pageGitSource, /new CustomEvent\(WORKSPACE_CHANGES_EVENT/, "只发事件，不直接调 app.js");

  const { doc, handle } = mountPage();
  await settle();

  const events = changeEvents(doc);
  assert.equal(events.length, 1, "首次拉取成功必须广播一次");
  const detail = events[0].detail;
  assert.equal(detail.repo, ".", "repo 用 repoRoot() 的返回值（工作区根仓库）");
  assert.equal(detail.view.total, 1);
  assert.equal(detail.view.totalAdded, 3);
  assert.equal(detail.view.totalDeleted, 1);
  assert.equal(detail.view.entries[0].path, "gui/frontend/dist/app.js");
  assert.equal(detail.view.entries[0].oldPath, "", "view 是 workspaceChangesView 的归一化结果");
  assert.equal(detail.view.total_added, undefined, "不得把原始 DTO 直接广播（归一化只有一份）");

  handle.destroy();
});

test("切换仓库按该 rel 广播；页面销毁后不再广播", async () => {
  const { doc, host, handle } = mountPage();
  await settle();

  const repoHost = findByDataset(host, "gitRepos");
  repoHost.fire("click", {
    target: { closest: selector => (selector === "[data-git-repo]" ? { dataset: { gitRepo: "sub" } } : null) }
  });
  await settle();

  const events = changeEvents(doc);
  assert.equal(events.length, 2, "每次成功拉取都广播");
  assert.equal(events.at(-1).detail.repo, "sub", "repo 跟着选中的仓库走（消费者只收工作区根）");

  // destroy() 会清空 host 子树，刷新按钮要在销毁前拿到引用。
  const refreshButton = findByDataset(host, "gitRefresh");
  handle.destroy();
  const before = changeEvents(doc).length;
  refreshButton.fire("click");
  await settle();
  assert.equal(changeEvents(doc).length, before, "销毁后不得再 dispatch（destroyed 守卫）");
});

test("app.js 只有一处监听，只接受工作区根仓库并写 lastWorkspaceChanges/changedPaths", () => {
  assert.match(
    appSource,
    /import \{[^}]*WORKSPACE_CHANGES_EVENT[^}]*\} from "\.\/page-git\.js"/,
    "事件名从页面模块导入，不写字面量"
  );
  assert.equal(appSource.includes('"seelex:workspace-changes"'), false, "app.js 不得复制事件名字面量");
  const registrations = [...appSource.matchAll(/document\.addEventListener\(\s*WORKSPACE_CHANGES_EVENT/g)];
  assert.equal(registrations.length, 1, "监听只能有一处（第二处就是第二份判据）");

  const body = sourceBody(appSource, "document.addEventListener(WORKSPACE_CHANGES_EVENT");
  assert.match(body, /repo !== "\." && repo !== ""/, "只接受工作区根仓库：其它 repo 的读数不冒充全局");
  assert.match(body, /lastWorkspaceChanges = /, "概览读数只有一个写处（事件监听）");
  assert.match(body, /changedPaths\.clear\(\)/, "沿用同一个 Set 身份（clear + add）");
  assert.match(body, /changedPaths\.add\(/, "改动路径集合由事件填充");
  assert.match(body, /renderRightOverview\(\)/, "读数到了就重画概览");
});

test("renderRightOverview 消费 lastWorkspaceChanges，不再写死 null", () => {
  assert.match(appSource, /let lastWorkspaceChanges = null;/, "模块级读数缓存必须存在");
  assert.match(appSource, /const changedPaths = new Set\(\);/, "改动路径集合必须存在");
  const body = sourceBody(appSource, "function renderRightOverview(");
  assert.match(body, /changes:\s*lastWorkspaceChanges/, "概览读数来自唯一通道");
  assert.equal(body.includes("changes: null"), false, "没值时按无变更渲染，但不得写死 null");
});

test("file-preview 的看 diff 入口接回：diffPaths + onDiff（复用 openDiffModal）", () => {
  const start = appSource.indexOf("createFilePreviewController({");
  assert.ok(start >= 0);
  const end = appSource.indexOf("\n});", start);
  const options = appSource.slice(start, end);
  assert.match(options, /diffPaths:\s*\(\)\s*=>\s*changedPaths/, "chip 的 Δ 入口需要改动路径集合");
  assert.match(options, /onDiff:\s*path\s*=>\s*openDiffModal\(\[\{ path \}\]/, "点击转给唯一 diff 弹层");
  assert.match(options, /改动：\$\{path\}/, "标题带路径");
});

test("工作区切换清空旧工作区读数并重画概览", () => {
  const body = sourceBody(appSource, "function syncPreviewWorkspace(");
  assert.match(body, /current_workspace\?\.id/, "按工作区 id 判切换（不是只按根路径）");
  assert.match(body, /lastWorkspaceChanges = null/, "旧工作区读数不得串到新工作区");
  assert.match(body, /changedPaths\.clear\(\)/);
  assert.match(body, /renderRightOverview\(/, "清空后重画概览");
});

test("归一化只有一份：app.js 不再 import / 调用 workspaceChangesView", () => {
  assert.equal(appSource.includes("workspaceChangesView"), false, "归一化只在 page-git.js（workspaceChangesView）");
  assert.equal(appSource.includes('invoke("WorkspaceChanges"'), false, "app.js 不是第二个拉取方");
});
