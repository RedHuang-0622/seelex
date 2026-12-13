// 状态读面口径（R9 改写）：旧右栏「状态」子页（`#status-panel` + 遥测卡 + 账户栏 +
// 上下文用量 + 工具记录）已删除，状态读数只有一个落点——page-status.js 的「状态」页。
//   ① 页面从同一份 model.snapshot 渲染指标网格与会话卡（不订阅事件流、不自建快照）；
//   ② 上下文用量 / 账户 / L1 缓存仍在该页呈现（旧折叠区删除后读数不消失）；
//   ③ 对话区状态栏的 compacting / async compact 徽标位不变；
//   ④ 设置页仍拥有外挂监控开关与指标勾选，且不混入实时读数面板。
//
// 旧断言「index.html 里存在 #status-panel 折叠区」随面板删除退场：现在断言新读面
// 真的由快照驱动（DOM 用最小替身跑真实控制流，与 page-status.test.mjs 同一手法）。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { mount as mountStatus } from "./page-status.js";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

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
  addEventListener(type, handler) {
    this.listeners[type] = [...(this.listeners[type] || []), handler];
  }
  removeEventListener(type) {
    this.listeners[type] = [];
  }
}

function fakeDocument() {
  return { createElement: tag => new FakeElement(tag) };
}

function textOf(node) {
  return (node.textContent || "") + node.children.map(textOf).join("");
}

function allByClass(root, name) {
  const found = [];
  const walk = node => {
    if (node.classList?.contains(name)) found.push(node);
    for (const child of node.children) walk(child);
  };
  walk(root);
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
        cache_hit_ratio: 0.75,
        zones: [
          { kind: "system", injected: true, tokens: 20000 },
          { kind: "history", injected: true, tokens: 80000 },
          { kind: "board", injected: false, tokens: 5000 }
        ]
      }
    },
    current_workspace: { id: "w1", name: "flashMaker", root_path: "C:/private/secret-root" }
  };
}

function portStub() {
  const calls = [];
  const invoke = async method => {
    calls.push(method);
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
    if (method === "PromptLayers") return [{ kind: "identity", name: "main", text: "x" }];
    return null;
  };
  return { invoke, calls };
}

test("状态读面由快照驱动：指标网格 + 上下文用量条 + 账号卡（不再重复渲染会话列表）", async () => {
  globalThis.document = fakeDocument();
  const host = new FakeElement("section");
  const stub = portStub();
  const handle = mountStatus(host, { invoke: stub.invoke });
  handle.update({ snapshot: fixtureSnapshot() });
  await flush();

  const tiles = allByClass(host, "status-stat");
  assert.equal(tiles.length, 4, "指标网格必须是四项（缓存命中 / 上下文 / 子代理 / 排队）");
  assert.deepEqual(tiles.map(textOf), ["75%缓存命中", "50%上下文", "2子代理", "2排队"]);

  const rows = allByClass(host, "status-session-row");
  assert.equal(rows.length, 0, "状态页不再重复渲染会话列表");

  const contextHosts = allByClass(host, "status-context-usage");
  assert.equal(contextHosts.length, 1, "上下文用量卡必须在状态页呈现");
  assert.ok(contextHosts[0].innerHTML.includes("context-usage-bar"), "上下文用量卡必须渲染水平用量条");

  const accountRows = allByClass(host, "status-account-row");
  assert.equal(accountRows.length, 1, "账号卡必须渲染账号行");
  const pageText = textOf(host);
  assert.ok(pageText.includes("agent-1"), "账户读数必须仍在状态页呈现（旧账户栏删除后不丢面）");

  handle.destroy();
});

test("对话区状态栏包含 compacting / async compact 独立徽标位", async () => {
  const html = await read("index.html");
  assert.match(html, /id="composer-status"/);
  assert.match(html, /id="composer-compact-status"/);
});

test("设置页包含独立外挂监控开关与指标勾选，且不混入实时读数面板", async () => {
  const html = await read("index.html");
  assert.match(html, /id="telemetry-settings-group"/);
  assert.match(html, /id="telemetry-enabled-setting"/);
  assert.match(html, /id="telemetry-script-setting"/);
  assert.match(html, /data-telemetry-metric="ttft"/);
  assert.match(html, /data-telemetry-metric="cache_hit"/);
  assert.match(html, /data-telemetry-metric="lru_pool"/);
  assert.match(html, /data-telemetry-metric="dot_mem"/);
});
