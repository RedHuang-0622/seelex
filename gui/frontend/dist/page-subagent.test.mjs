// page-subagent.test.mjs — 右栏「子代理」页契约测试（R5：拓扑页 + 会话详情子页）。
//
// 红测对应 docs/2026-12-11-right-pages-refactor/plan.md §3.2 的 D3：
//   子代理详情是二级弹窗 → 必须是 `chat:<subID>` 子页；
// 以及 R5 的四个硬判据：
//   · 「查看会话」经 requestPage 打开 chat:<subID>，不打开 node-detail-modal；
//   · 点拓扑节点只选中并更新信息卡，不触发跳转；
//   · unobserved 不显示成「已中断」，interrupted 不折成「失败」；
//   · 拓扑复用 subagent-graph.js，page-subagent.js 不自写 canvas 布局。
//
// DOM 用最小替身驱动真实控制流（与 right-pages.test.mjs 同一手法），不依赖 jsdom；
// 拓扑挂载走注入的 mountGraph 替身，但选择/信息卡/子页打开都是本模块的真实逻辑。

import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import {
  SUBAGENT_DETAIL_POLL_MS,
  TURNS_PER_PAGE,
  groupSubagentTurns,
  mount,
  mountSubagentConversation,
  subagentConversationRecords,
  subagentStatusText
} from "./page-subagent.js";
import { layoutSubagentGraph } from "./subagent-graph.js";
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
  return {
    createElement: tag => {
      const node = new FakeElement(tag);
      node.ownerDocument = null;
      return node;
    }
  };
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

// cardFieldValue 读信息卡里某一格 kv 行的值（行 = `.subagent-detail`，首格是标签）。
function cardFieldValue(host, label) {
  const card = findByDataset(host, "subagentCard");
  if (!card) return "";
  const row = (card.children || []).find(node =>
    String(node.className).split(/\s+/).includes("subagent-detail")
    && String(node.children?.[0]?.textContent ?? "") === label
  );
  return String(row?.children?.[1]?.textContent ?? "");
}

function flush() {
  return new Promise(resolve => setTimeout(resolve, 0));
}

function setupController() {
  const doc = fakeDocument();
  const body = new FakeElement("body");
  const tabsHost = new FakeElement("div");
  const stackHost = new FakeElement("div");
  const pages = createRightPages({ doc, body, tabsHost, stackHost });
  pages.openPage("status", { title: "状态", mount: () => ({ update() {}, destroy() {} }) });
  return { doc, pages };
}

function mountTopology({ tree = [], detail = null, recovery = "", project = "flashMaker", mainSession = "main-1" } = {}) {
  const doc = fakeDocument();
  const host = new FakeElement("section");
  host.ownerDocument = doc;
  const calls = [];
  const graphCalls = [];
  const invoke = async (method, ...args) => {
    calls.push([method, ...args]);
    if (method === "SubagentSessionDetail") return detail;
    if (method === "ConversationView") return { recovery };
    return {};
  };
  const mountGraph = (graphHost, dsl, options) => {
    graphCalls.push({ graphHost, dsl, options });
    return { destroy() {} };
  };
  const handle = mount(host, { invoke, mountGraph });
  handle.update({
    snapshot: {
      session: { id: mainSession },
      current_workspace: { name: project },
      runtime: {
        subagent_lists: [{
          session_id: mainSession,
          subsessions: (Array.isArray(tree) ? tree : []).map(node => ({
            sub_id: node.id,
            session_id: node.session_id || node.id,
            title: node.goal || node.label || node.id,
            status: node.status,
            role: node.role,
            elapsed: node.elapsed,
            interrupted: node.interrupted === true
          }))
        }]
      }
    }
  });
  return { doc, host, handle, calls, graphCalls };
}

const WORKER = {
  id: "sub-1",
  session_id: "sub-session-1",
  goal: "Worker",
  role: "backend-coding",
  status: "running",
  elapsed: "09:41"
};

test("「查看会话」经 requestPage 打开 chat:<subID> 子页，不再打开 node-detail-modal", async () => {
  const { pages } = setupController();
  const { host, handle, calls } = mountTopology({ tree: [WORKER] });
  await flush();

  const openButton = findByDataset(host, "action");
  assert.ok(openButton, "信息卡必须有「查看会话」入口");
  assert.equal(openButton.disabled, false);
  assert.ok(
    calls.some(([method]) => method === "SubagentSessionDetail"),
    "选中节点必须经 SubagentSessionDetail 读详情"
  );

  openButton.fire("click");
  assert.deepEqual(pages.openIds(), ["status", "chat:sub-session-1"]);
  assert.equal(
    pages.openIds().some(id => id.includes("node-detail")),
    false,
    "不得再打开 node-detail-modal"
  );
  pages.closePage("chat:sub-session-1");
  handle.destroy();

  const source = await readFile(join(DIR, "page-subagent.js"), "utf8");
  assert.doesNotMatch(source, /node-detail-modal/, "page-subagent.js 不得引用旧详情弹窗");
});

test("点拓扑节点只选中并更新信息卡，不触发跳转", async () => {
  const { pages } = setupController();
  const explore = {
    id: "sub-a", session_id: "sub-session-a", goal: "Explore",
    role: "general-purpose", status: "running", elapsed: "12:04"
  };
  const worker = {
    id: "sub-b", session_id: "sub-session-b", goal: "Worker",
    role: "backend-coding", status: "running", elapsed: "09:41"
  };
  const { host, handle, graphCalls } = mountTopology({ tree: [explore, worker] });
  await flush();

  const before = pages.openIds().slice();
  const graph = graphCalls[graphCalls.length - 1];
  assert.ok(graph, "拓扑必须已挂载");
  graph.options.onSelectNode({ id: "subagent:sub-b", rawID: "sub-b", detailKind: "subagent" });
  await flush();

  const cardText = textOf(findByDataset(host, "subagentCard"));
  assert.match(cardText, /Worker/);
  // role 是 Agent Profile id，信息卡写它的展示名（2026-12 裁决：名字只在前端翻译）。
  assert.match(cardText, /Backend Coding/);
  assert.match(cardText, /sub-session-b/);
  assert.deepEqual(pages.openIds(), before, "点节点不得自动打开任何页面");
  handle.destroy();
});

test("信息卡「耗时」列：给了 elapsed 就显示它，没给就显示 —（不许猜 0s）", async () => {
  // 假绿补洞：此前对信息卡的耗时列零断言——改成恒显示「—」也全绿。
  const { host, handle } = mountTopology({ tree: [WORKER] });
  await flush();
  assert.equal(cardFieldValue(host, "耗时"), "09:41", "回执带了 elapsed 就必须显示在信息卡上");
  handle.destroy();

  // 详情带 elapsed 时以详情为权威（subagentElapsed 的取值顺序）。
  const withDetail = mountTopology({
    tree: [WORKER],
    detail: { status: "running", role: "backend-coding", elapsed: "01:02", conversation: [] }
  });
  await flush();
  assert.equal(cardFieldValue(withDetail.host, "耗时"), "01:02", "详情里的 elapsed 优先于树节点");
  withDetail.handle.destroy();

  // 两处都没给 → 如实显示「—」，不得补成 0s/0ms 之类的具体数值。
  const blank = mountTopology({
    tree: [{ id: "sub-2", session_id: "sub-session-2", goal: "Worker", role: "backend-coding", status: "running" }]
  });
  await flush();
  assert.equal(cardFieldValue(blank.host, "耗时"), "—", "没有 elapsed 时必须显示「—」");
  blank.handle.destroy();
});

test("unobserved 如实说「在跑 · 内容不在本进程」，不冒充「已中断」", async () => {
  // 恢复态的唯一权威读面是 ConversationView.recovery（SubagentSessionDetail 不带它）；
  // 页面只取这一格，不消费 ConversationView 的 records。
  const { host, handle, calls } = mountTopology({
    tree: [{
      id: "sub-u", session_id: "sub-session-u", goal: "Explore",
      role: "general-purpose", status: "running"
    }],
    detail: { status: "running", role: "general-purpose", conversation: [] },
    recovery: "unobserved"
  });
  await flush();

  const cardText = textOf(findByDataset(host, "subagentCard"));
  assert.match(cardText, /在跑 · 内容不在本进程/);
  assert.doesNotMatch(cardText, /已中断/);
  assert.ok(
    calls.some(([method]) => method === "ConversationView"),
    "恢复态必须从已登记的 ConversationView 端口读取"
  );
  assert.equal(subagentStatusText({ status: "running", recovery: "unobserved" }), "在跑 · 内容不在本进程");
  handle.destroy();
});

test("interrupted 不折成 failed：信息卡显示「已中断」而不是「失败」", async () => {
  const { host, handle } = mountTopology({
    tree: [{
      id: "sub-i", session_id: "sub-session-i", goal: "Worker",
      role: "backend-coding", status: "interrupted", interrupted: true
    }]
  });
  await flush();

  const cardText = textOf(findByDataset(host, "subagentCard"));
  assert.match(cardText, /已中断/);
  assert.doesNotMatch(cardText, /失败/);
  assert.equal(subagentStatusText({ status: "interrupted" }), "已中断");
  assert.equal(subagentStatusText({ status: "failed" }), "失败");
  // 终态优先于恢复态：完成的节点不能因为 recovery=cold 被写成「冷恢复」。
  assert.equal(subagentStatusText({ status: "done" }, { recovery: "cold" }), "已完成");
  handle.destroy();
});

test("拓扑复用 subagent-graph.js：导入 DSL 与 Canvas 挂载，不自写布局", async () => {
  const source = await readFile(join(DIR, "page-subagent.js"), "utf8");
  const graphImport = /import\s*\{([\s\S]*?)\}\s*from\s*"\.\/subagent-graph\.js"/.exec(source);
  assert.ok(graphImport, "page-subagent.js 必须从 subagent-graph.js 导入");
  assert.match(graphImport[1], /buildSubagentGraphDSL/);
  assert.match(graphImport[1], /mountSubagentGraphCanvas/);
  assert.doesNotMatch(source, /getContext\s*\(/, "不得自写 Canvas 2D 布局/绘制");
  assert.doesNotMatch(source, /createElement\(\s*["']canvas["']\s*\)/, "不得自建拓扑 canvas");
  assert.doesNotMatch(source, /SubagentDetailStream|seelex:subagent_live/, "不得恢复子代理流式端口");
});

// 画布交互接线：缩放下限读 subagent-graph.js 的常量，用户手动缩放/平移过的视口
// 在「只换数据不换几何」的重渲染里保留；几何一变（宿主变宽 / 节点增删）照旧回到 fit-zoom。
test("拓扑挂载接线：视口跨重渲染保留，几何一变就回到 fit-zoom", async () => {
  const doc = fakeDocument();
  const host = new FakeElement("section");
  host.ownerDocument = doc;
  const graphCalls = [];
  let userViewport = { scale: 1.4, tx: -30, ty: 12 };
  const mountGraph = (graphHost, dsl, options) => {
    graphCalls.push({ options, dsl });
    return { destroy() {}, layout: layoutSubagentGraph(dsl), viewport: () => userViewport };
  };
  const handle = mount(host, { invoke: async () => ({}), mountGraph });
  const modelOf = status => ({
    snapshot: {
      session: { id: "main-1" },
      current_workspace: { name: "flashMaker" },
      runtime: {
        subagent_lists: [{
          session_id: "main-1",
          subsessions: [{
            sub_id: "sub-1", session_id: "sub-1", title: "Worker",
            role: "backend-coding", status
          }]
        }]
      }
    }
  });

  handle.update(modelOf("running"));
  await flush();
  assert.equal(graphCalls.length, 1);
  assert.equal(graphCalls[0].options.viewport ?? null, null, "首次挂载没有旧视角，走 fit-zoom");

  // 只换状态（布局几何没变）→ 把用户视口传回新挂载
  handle.update(modelOf("done"));
  await flush();
  assert.equal(graphCalls.length, 2, "数据变了要重挂画布");
  assert.deepEqual(
    graphCalls[1].options.viewport,
    userViewport,
    "几何没变：用户缩放/平移过的视口必须跨重渲染保留"
  );

  // 几何一变（这里用宿主变宽模拟）→ 放弃旧视角，回到按新宽度 fit 的 zoom
  userViewport = { scale: 1.6, tx: -8, ty: 0 };
  host.clientWidth = 300;
  handle.update(modelOf("done"));
  await flush();
  assert.equal(graphCalls.length, 3);
  assert.equal(graphCalls[2].options.viewport, null, "几何变了要回到 fit-zoom");
  assert.ok(graphCalls[2].options.zoom <= 1, "fit-zoom 仍按新宿主宽度收");
  handle.destroy();
});

test("会话详情按轮分页：上一页 / 下一页 + 总轮数；项目名 chip 与会话轮询清理", async () => {
  const doc = fakeDocument();
  const host = new FakeElement("section");
  host.ownerDocument = doc;
  const conversation = Array.from({ length: 7 }, (_, index) => ({
    id: `m-${index + 1}`,
    role: "user",
    kind: "user",
    content: `第 ${index + 1} 轮`,
    turn_id: `t-${index + 1}`,
    created_at: "2026-12-11T10:00:00Z"
  }));
  const detail = { status: "running", role: "backend-coding", elapsed: "09:41", conversation };
  const invoke = async method => (method === "SubagentSessionDetail" ? detail : {});
  const handle = mountSubagentConversation(host, {
    doc,
    invoke,
    nodeID: "sub-1",
    sessionID: "main-1",
    node: WORKER,
    projectName: "flashMaker"
  });
  await flush();

  assert.equal(TURNS_PER_PAGE, 3);
  assert.ok(SUBAGENT_DETAIL_POLL_MS >= 1500, "轮询间隔不得低于 1.5s");
  assert.match(textOf(findByDataset(host, "subagentTurnTotal")), /7 轮/);
  assert.match(textOf(findByDataset(host, "pageInfo")), /1 \/ 3/);
  assert.equal(findByDataset(host, "pagePrev").disabled, true);
  assert.match(textOf(findByDataset(host, "projectChip")), /flashMaker/);

  findByDataset(host, "pageNext").fire("click");
  assert.match(textOf(findByDataset(host, "pageInfo")), /2 \/ 3/);
  assert.equal(findByDataset(host, "pagePrev").disabled, false);

  const source = await readFile(join(DIR, "page-subagent.js"), "utf8");
  assert.match(source, /clearInterval\(timer\)/, "destroy 必须清理轮询定时器");

  handle.destroy();
  assert.equal(host.children.length, 0, "destroy 必须清空页面 DOM");
});

test("消息记录映射保留回合、时间与工具行", () => {
  const records = subagentConversationRecords([
    { id: "u1", role: "user", content: "开始", turn_id: "t1", created_at: "2026-12-11T10:00:00Z" },
    {
      id: "a1", role: "assistant", content: "",
      tool: { id: "call-1", name: "bash", arguments: "go test ./...", result: "ok", status: "success" },
      turn_id: "t1", created_at: "2026-12-11T10:01:00Z"
    },
    { id: "u2", role: "user", content: "继续", turn_id: "t2" }
  ]);
  assert.deepEqual(records.map(record => record.kind), ["user", "tool_call", "tool_result", "user"]);
  assert.equal(records[1].tool_name, "bash");
  assert.equal(records[0].at, "2026-12-11T10:00:00Z");
  const turns = groupSubagentTurns(records);
  assert.deepEqual(turns.map(turn => turn.id), ["t1", "t2"]);
  assert.equal(turns[0].records.length, 3);
});

// F2：子代理会话详情退化为“数据源 + 会话面工厂”。轮分组、记录映射与轮询仍在
// 本页；骨架/分页/输入/状态行/气泡渲染统一由 conversation-surface.js 承担。
test("子代理会话详情：数据源留在本页，骨架与渲染交给会话面工厂", async () => {
  const source = await readFile(join(DIR, "page-subagent.js"), "utf8");
  assert.match(
    source,
    /import\s*\{[^}]*createConversationSurface[^}]*\}\s*from\s*"\.\/conversation-surface\.js"/,
    "子代理会话必须复用会话面工厂"
  );
  assert.match(source, /createConversationSurface\(/, "必须真正实例化工厂");
  assert.match(source, /skin:\s*SUBAGENT_SURFACE_SKIN/, "差异只能在装配表上");
  assert.doesNotMatch(source, /renderConversationModel\s*\(/, "气泡/工具行渲染只能由工厂调用");
  assert.doesNotMatch(source, /function\s+renderConversation\s*\(/, "不得维护第二份会话渲染");
  assert.doesNotMatch(source, /createElement\(\s*["']form["']\s*\)/, "输入区骨架由工厂创建");
  const detail = source.slice(source.indexOf("export function mountSubagentConversation"));
  assert.match(detail, /recordsForPage/, "按页记录仍由本页数据源提供");
  assert.match(detail, /turnsOf\(\)|groupSubagentTurns/, "轮分组仍留在本页数据源");
  assert.match(detail, /subagentConversationRecords/, "记录映射仍留在本页");
});
