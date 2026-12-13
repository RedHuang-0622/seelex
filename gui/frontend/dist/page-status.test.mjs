// page-status.test.mjs — R2「状态页」与「会话详情子页」的行为契约。
//
// 对应 docs/2026-12-11-right-pages-refactor/plan.md 的 R2 验收门：
//   ① 页面内容从同一份 model.snapshot 渲染（指标网格 + 会话行），页面不订阅事件流；
//   ② 会话行点击经 right-pages 的 requestPage 打开 `session:<id>` 详情子页；
//   ③ 详情与主代理对话同构：用户气泡（粗体强调色）/ 助手气泡 / 工具行（图标 + 命令）
//      / 每条带时间 / 页尾状态行，外加自己的输入框与项目名 chip；
//   ④ 项目 chip 只显示 workspace.name，绝不渲染 root_path；
//   ⑤ 只调用 frontend-ports.md §3.1 已登记端口（SnapshotOf / PerfStats / PromptLayers），
//      不新增端口名、不自建第二份快照状态。
//
// DOM 用最小替身驱动真实控制流（与 right-pages.test.mjs / conversation-view.test.mjs
// 同一手法），不依赖 jsdom。导入顺序是契约的一部分：page-status.js 静态依赖
// right-pages.js 的 requestPage，反向导入会撞上 ESM 循环初始化（TDZ），所以先导入
// 注册表模块。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { mount as mountStatus, mountSessionPage } from "./page-status.js";

const ALLOWED_PORTS = new Set(["SnapshotOf"]);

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
    this.innerHTML = "";
    this.hidden = false;
    this.disabled = false;
    this.placeholder = "";
    this.title = "";
    this.type = "";
    this.rows = 0;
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
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  append(...list) {
    for (const child of list) {
      if (typeof child === "string") {
        this.textContent += child;
        continue;
      }
      this.appendChild(child);
    }
  }
  prepend(child) {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.children.unshift(child);
  }
  insertBefore(child, reference) {
    if (child.parentNode) child.parentNode.removeChild(child);
    const index = this.children.indexOf(reference);
    child.parentNode = this;
    this.children.splice(index < 0 ? this.children.length : index, 0, child);
    return child;
  }
  replaceChildren(...list) {
    for (const child of this.children) child.parentNode = null;
    this.children = [];
    this.append(...list);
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
}

function fakeDocument() {
  return { createElement: tag => new FakeElement(tag) };
}

function textOf(node) {
  const own = node.textContent || "";
  return own + node.children.map(textOf).join("");
}

function walk(node, visit) {
  visit(node);
  for (const child of node.children) walk(child, visit);
}

function allByClass(root, name) {
  const found = [];
  walk(root, node => {
    if (node.classList?.contains(name)) found.push(node);
  });
  return found;
}

async function flush(times = 8) {
  for (let index = 0; index < times; index += 1) await Promise.resolve();
}

function fixtureSnapshot() {
  return {
    revision: 12,
    session: { id: "s1", name: "整理后端端口", status: "running" },
    sessions: [
      { id: "s1", name: "整理后端端口", status: "running", token_count: 1300000 },
      { id: "s2", name: "总结近三日提交", status: "idle", unread: true, token_count: 4200 }
    ],
    chat: {
      running: true,
      queued_count: 2,
      input_queue_items: [{ client_msg_ids: ["q1"] }, { client_msg_ids: ["q2"] }]
    },
    conversation: [
      { id: "m1", role: "user", content: "继续最近三日工作审查", created_at: "2026-12-11T16:10:00+08:00" },
      { id: "m2", role: "assistant", content: "四个勘察任务在跑，我等它们收敛。", created_at: "2026-12-11T16:11:00+08:00" },
      {
        id: "m3",
        role: "assistant",
        content: "",
        created_at: "2026-12-11T16:12:00+08:00",
        tool: { id: "t1", name: "bash", arguments: "git log --oneline -20", result: "ok", status: "success" }
      }
    ],
    runtime: {
      account: "agent-1",
      accounts: [{ name: "agent-1", provider: "anthropic", model: "claude-sonnet", role: "main" }],
      subagent_lists: [{
        session_id: "s1",
        subsessions: [
          { sub_id: "a", session_id: "a", status: "running" },
          { sub_id: "b", session_id: "b", status: "done" }
        ]
      }],
      context_cache: {
        available: true,
        hits: 3,
        misses: 1,
        rebuilt: 1,
        reused_events: 5,
        reused_chars: 20503,
        last_reused_chars: 9000,
        last_changed: [],
        prefix_key: { retained_from: 10, compact_seq: 2, tools_epoch: 1 }
      },
      context_usage: {
        available: true,
        window: 200000,
        budget: 180000,
        hard_line: 160000,
        target_line: 120000,
        safety_gap: 40000,
        estimated_prompt: 120000,
        actual_prompt: 100000,
        cached_input_tokens: 94000,
        cache_hit_ratio: 0.94,
        zones: [
          { kind: "system", injected: true, tokens: 20000 },
          { kind: "history", injected: true, tokens: 80000 },
          { kind: "board", injected: false, tokens: 5000 }
        ]
      },
      context_compaction_stats: { samples: 4, p50_ms: 120, p90_ms: 300, p99_ms: 420 }
    },
    current_workspace: { id: "w1", name: "flashMaker", root_path: "C:/private/secret-root" },
    workspaces: [{ id: "w1", name: "flashMaker", root_path: "C:/private/secret-root" }],
    session_workspaces: { s1: "w1", s2: "w1" }
  };
}

function portStub(overrides = {}) {
  const calls = [];
  const invoke = async (method, ...args) => {
    calls.push({ method, args });
    if (Object.hasOwn(overrides, method)) return overrides[method](...args);
    if (method === "PerfStats") {
      return {
        snapshot_bytes: 2048,
        conversation_messages: 3,
        conversation_chars: 120,
        largest_message_chars: 80,
        tool_results: 1,
        archived_bytes: 512,
        truncated_outputs: 0,
        history_window: 200,
        revision: 12
      };
    }
    if (method === "PromptLayers") {
      return [
        { kind: "identity", name: "main", text: "x" },
        { kind: "base", name: "base", text: "y" }
      ];
    }
    return null;
  };
  return { invoke, calls, methods: () => calls.map(call => call.method) };
}

test("状态页只渲染核心指标、上下文用量（含水平柱状图与色块）与账号，不列会话/L1缓存/性能层", async () => {
  const doc = fakeDocument();
  globalThis.document = doc;
  const host = new FakeElement("section");
  const stub = portStub();
  const handle = mountStatus(host, { invoke: stub.invoke });
  handle.update({ snapshot: fixtureSnapshot() });
  await flush();

  const tiles = allByClass(host, "status-stat");
  assert.equal(tiles.length, 4, "指标网格必须是四项（缓存命中 / 上下文 / 子代理 / 排队）");
  assert.deepEqual(tiles.map(textOf), ["94%缓存命中", "50%上下文", "2子代理", "2排队"]);

  // 1. 去掉多余的「会话」列表区块
  assert.equal(allByClass(host, "status-session-row").length, 0, "状态页不得重复渲染会话列表");

  // 2. 上下文用量卡包含水平分段柱状图与图例色块，且注入了 CONTEXT_USAGE_CSS
  const contextHosts = allByClass(host, "status-context-usage");
  assert.equal(contextHosts.length, 1, "上下文用量卡必须存在");
  const contextHTML = contextHosts[0].innerHTML;
  assert.ok(contextHTML.includes("context-usage-bar"), "上下文用量必须渲染水平分段柱状图");
  assert.ok(contextHTML.includes("context-usage-seg"), "水平柱状图必须包含分段元素");
  assert.ok(contextHTML.includes("context-usage-swatch"), "明细表必须包含颜色色块");

  const styles = host.children[0].children.filter(child => child.tagName === "STYLE").map(el => el.textContent).join("\n");
  assert.ok(styles.includes(".context-usage-bar"), "必须注入 CONTEXT_USAGE_CSS 以确保柱状图与色块可见");
  assert.ok(styles.includes(".context-usage-swatch"), "必须注入 CONTEXT_USAGE_CSS 中的色块样式");

  // 4. 宽度自适应：根容器、卡片、明细表均约束在 100% 宽度内且禁用横向溢出
  assert.match(styles, /\.right-page-status\s*\{[^}]*box-sizing:\s*border-box/);
  assert.match(styles, /\.right-page-status\s*\{[^}]*width:\s*100%/);
  assert.match(styles, /\.right-page-status\s*\{[^}]*min-width:\s*0/);
  assert.match(styles, /\.right-page-status\s*\{[^}]*max-width:\s*100%/);
  assert.match(styles, /\.right-page-status\s*\{[^}]*overflow-x:\s*hidden/);
  assert.match(styles, /\.status-card\s*\{[^}]*min-width:\s*0/);
  assert.match(styles, /\.status-context-usage\s+\.context-usage-legend\s*\{[^}]*table-layout:\s*fixed/);

  // 3. 删除「L1 缓存」与「性能与提示词层」两个多余卡片，保留账号信息
  const pageText = textOf(host);
  assert.ok(!pageText.includes("L1 缓存"), "不得渲染 L1 缓存卡片");
  assert.ok(!pageText.includes("L1 75%"), "不得渲染 L1 缓存读数");
  assert.ok(!pageText.includes("性能与提示词层"), "不得渲染性能与提示词层卡片");
  assert.ok(pageText.includes("agent-1"), "账号卡必须渲染 runtime.accounts");
  assert.equal(allByClass(host, "status-account-row").length, 1);
  assert.deepEqual(stub.methods(), [], "状态页不再请求 PerfStats / PromptLayers");

  handle.destroy();
});

test("mountSessionPage 渲染同构会话详情（用户/助手/工具/时间/状态行/输入框/项目chip）", async () => {
  const doc = fakeDocument();
  globalThis.document = doc;
  const host = new FakeElement("section");
  const stub = portStub();
  const handle = mountSessionPage(host, {
    sessionID: "s1",
    projectName: "flashMaker",
    invoke: stub.invoke,
    model: { snapshot: fixtureSnapshot() }
  });
  await flush();

  const turns = allByClass(host, "status-chat-turn");
  assert.ok(turns.length >= 3, "详情必须渲染用户 / 助手 / 工具行");
  const userTurn = turns.find(node => node.innerHTML.includes("message user") || allByClass(node, "status-chat-message").some(child => child.innerHTML.includes("message user")));
  assert.ok(userTurn, "用户消息必须是 message.user 气泡（右对齐强调色由既有样式承载）");
  const userHTML = allByClass(userTurn, "status-chat-message").map(node => node.innerHTML).join("");
  assert.ok(userHTML.includes("继续最近三日工作审查"));

  const toolHTML = turns.map(node => allByClass(node, "status-chat-message").map(child => child.innerHTML).join("")).join("");
  assert.ok(toolHTML.includes("tool-run"), "工具行必须复用 components.js 的工具渲染件");
  assert.ok(toolHTML.includes("bash"), "工具行必须显示工具名");
  assert.ok(toolHTML.includes("git log --oneline -20"), "工具行必须显示命令");

  const times = allByClass(host, "status-chat-time").map(textOf);
  assert.ok(times.length >= 3, "每条消息都要带时间");
  assert.ok(times.every(text => /^\d{2}:\d{2}$/.test(text)), `时间格式必须是 HH:MM，实际 ${times.join("|")}`);

  const statusline = allByClass(host, "status-chat-statusline");
  assert.equal(statusline.length, 1, "页尾必须有一行状态");
  assert.ok(textOf(statusline[0]).includes("进行中"));
  assert.ok(textOf(statusline[0]).includes("2 排队"));

  const inputs = allByClass(host, "status-chat-input");
  assert.equal(inputs.length, 1, "详情子页必须有自己的输入框");
  const chips = allByClass(host, "status-chat-project-chip");
  assert.equal(chips.length, 1, "详情子页必须有项目名 chip");
  assert.ok(textOf(chips[0]).includes("flashMaker"), "chip 必须显示 workspace.name");

  const detailHTML = host.children.map(textOf).join("") + turns.map(node => node.innerHTML).join("");
  assert.ok(!detailHTML.includes("C:/private/secret-root"), "chip 绝不能渲染 root_path");
  assert.ok(!detailHTML.includes("secret-root"));
  handle.destroy();
});

test("非当前会话的详情走 §3.1 的 SnapshotOf，且只调用登记端口", async () => {
  const doc = fakeDocument();
  globalThis.document = doc;
  const host = new FakeElement("section");
  const fetched = {
    revision: 3,
    session: { id: "s2", name: "总结近三日提交", status: "idle" },
    conversation: [
      { id: "f1", role: "user", content: "昨天的提交", created_at: "2026-12-10T09:00:00+08:00" },
      { id: "f2", role: "assistant", content: "已汇总 6 个提交。", created_at: "2026-12-10T09:01:00+08:00" }
    ],
    chat: { running: false, queued_count: 0 }
  };
  const seen = [];
  const stub = portStub({
    SnapshotOf: id => {
      seen.push(id);
      return fetched;
    }
  });
  const handle = mountSessionPage(host, {
    sessionID: "s2",
    projectName: "flashMaker",
    invoke: stub.invoke,
    model: { snapshot: fixtureSnapshot() }
  });
  await flush();

  assert.deepEqual(seen, ["s2"], "非当前会话必须用登记的 SnapshotOf 端口取该会话快照");
  const pageText = allByClass(host, "status-chat-message").map(node => node.innerHTML).join("");
  assert.ok(pageText.includes("昨天的提交"));
  assert.ok(textOf(allByClass(host, "status-chat-project-chip")[0]).includes("flashMaker"));
  assert.ok(textOf(allByClass(host, "status-chat-statusline")[0]).includes("空闲"));

  for (const method of stub.methods()) {
    assert.ok(ALLOWED_PORTS.has(method), `不得调用 §3.1 清单外的端口：${method}`);
  }
  handle.destroy();
});

test("页面不订阅事件流、不建第二份快照状态、不读 root_path", async () => {
  const source = await readFile(new URL("./page-status.js", import.meta.url), "utf8");
  assert.ok(!source.includes("seelex:event"), "页面不得自行订阅 seelex:event");
  assert.ok(!source.includes("matchMedia"), "reduced-motion 判据只认 motion.js");
  assert.ok(!source.includes("root_path"), "页面不得读取 root_path（项目地址不在本页）");
  assert.ok(source.includes('from "./context-usage-bar.js"'), "上下文用量必须复用既有渲染件");
  assert.ok(source.includes("CONTEXT_USAGE_CSS"), "必须复用 context-usage-bar.js 的样式常量");
  assert.ok(source.includes('from "./session-status.js"'), "会话状态词必须复用 session-status.js");
  const invoked = [...source.matchAll(/invoke\(\s*"([^"]+)"/g)].map(match => match[1]);
  for (const method of invoked) {
    assert.ok(ALLOWED_PORTS.has(method), `源码出现清单外端口：${method}`);
  }
});

// 起始引导的「本项目主会话」入口只需要一个**页面壳**：把既有的会话详情挂到页面宿主上，
// 不复制对话渲染、不自建快照、不新增端口。判据是结构性的——整个文件只有一份
// mountSessionDetail 实现，页面壳内部只调用它。
test("mountSessionPage 是详情页壳：只复用 mountSessionDetail，不复制渲染", async () => {
  const source = await readFile(new URL("./page-status.js", import.meta.url), "utf8");
  assert.ok(source.includes("export function mountSessionPage(host, options = {})"), "必须导出页面壳 mountSessionPage");
  const start = source.indexOf("export function mountSessionPage");
  assert.ok(start >= 0);
  const shell = source.slice(start);
  assert.ok(shell.includes("mountSessionDetail(host, sessionID"), "页面壳内部只能调用既有 mountSessionDetail");
  assert.ok(!shell.includes("createChatShell("), "页面壳不得自建对话外壳");
  assert.ok(!shell.includes("renderConversationModel("), "页面壳不得复制对话渲染");
  assert.ok(!shell.includes('invoke("SnapshotOf"'), "页面壳不得自己拉快照");
  assert.equal(
    (source.match(/function mountSessionDetail\s*\(/g) || []).length,
    1,
    "会话详情实现只能有一份"
  );
});

// F2：会话详情退化为薄适配——快照来源与记录映射留在本页，骨架/分页/输入/状态行
// 与气泡渲染统一交给 conversation-surface.js；本页不得再出现第二份会话壳。
test("会话详情薄适配：数据来源留在本页，骨架与对话渲染交给会话面工厂", async () => {
  const source = await readFile(new URL("./page-status.js", import.meta.url), "utf8");
  assert.match(
    source,
    /import\s*\{[^}]*createConversationSurface[^}]*\}\s*from\s*"\.\/conversation-surface\.js"/,
    "会话详情必须复用会话面工厂"
  );
  assert.match(source, /createConversationSurface\(/, "必须真正实例化工厂");
  assert.match(source, /skin:\s*STATUS_SURFACE_SKIN/, "差异只能在装配表上");
  assert.doesNotMatch(source, /renderConversationModel\s*\(/, "气泡/工具行渲染只能由工厂调用");
  assert.doesNotMatch(source, /function\s+createChatShell\s*\(/, "不得维护第二份会话壳");
  assert.doesNotMatch(source, /function\s+renderTurns\s*\(/, "不得维护第二份对话渲染");
  const start = source.indexOf("function mountSessionDetail");
  const end = source.indexOf("export function mountSessionPage");
  assert.ok(start >= 0 && end > start);
  const detail = source.slice(start, end);
  assert.match(detail, /recordsForPage/, "记录来源留在本页数据适配");
  assert.match(detail, /invoke\("SnapshotOf"/, "非当前会话的快照读取留在本页");
});

test("mountSessionPage 用已有快照初绘，update 推进新内容，destroy 后不再重绘", async () => {
  const doc = fakeDocument();
  globalThis.document = doc;
  const host = new FakeElement("section");
  const stub = portStub();
  const model = { snapshot: fixtureSnapshot() };
  const handle = mountSessionPage(host, {
    sessionID: "s1",
    projectName: "flashMaker",
    invoke: stub.invoke,
    model
  });
  await flush();

  assert.ok(!stub.methods().includes("SnapshotOf"), "当前会话直接用推进来的同一份快照，不调 SnapshotOf");
  assert.ok(allByClass(host, "status-chat-turn").length >= 3, "挂载即用 model 绘制与主对话同构的气泡/工具行");
  assert.ok(textOf(allByClass(host, "status-chat-project-chip")[0]).includes("flashMaker"));
  assert.ok(!textOf(host).includes("secret-root"), "项目 chip 仍不渲染 root_path");

  const next = fixtureSnapshot();
  next.revision = 13;
  next.conversation = [
    ...next.conversation,
    { id: "m4", role: "assistant", content: "第四个回合", created_at: "2026-12-11T16:13:00+08:00" }
  ];
  handle.update({ snapshot: next });
  const messageHTML = allByClass(host, "status-chat-message").map(item => item.innerHTML).join("");
  assert.ok(messageHTML.includes("第四个回合"), "update 必须把同一份 model 转给详情重绘");

  handle.destroy();
  assert.equal(allByClass(host, "status-chat-turn").length, 0, "destroy 清空详情节点（释放定时器/代次）");
  handle.update({ snapshot: { ...next, revision: 14 } });
  assert.equal(allByClass(host, "status-chat-turn").length, 0, "destroy 后不得再重绘");
});
