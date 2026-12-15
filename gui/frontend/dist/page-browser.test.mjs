import test from "node:test";
import assert from "node:assert/strict";
import {
  createBrowserProjectionStore,
  createCoalescedSender,
  formatBrowserStateLabel,
  mapStageClientToNormalized,
  normalizeCursorPercent,
} from "./page-browser.js";

test("formatBrowserStateLabel 映射状态与动作说明", () => {
  assert.equal(formatBrowserStateLabel("clicking", "点击登录"), "正在点击 · 点击登录");
  assert.equal(formatBrowserStateLabel("waiting_human", ""), "等待人工接管");
  assert.equal(formatBrowserStateLabel("unknown", ""), "就绪");
});

test("normalizeCursorPercent 兼容归一化与像素坐标并钳制在 [0%, 100%]", () => {
  assert.deepEqual(normalizeCursorPercent({ x: 640, y: 400, viewport_w: 1280, viewport_h: 800 }), {
    left: "50.00%",
    top: "50.00%",
  });
  assert.deepEqual(normalizeCursorPercent({ x: 0.25, y: 0.75, viewport_w: 1280, viewport_h: 800 }), {
    left: "25.00%",
    top: "75.00%",
  });
  assert.deepEqual(normalizeCursorPercent({ x: 9999, y: -50, viewport_w: 1280, viewport_h: 800 }), {
    left: "100.00%",
    top: "0.00%",
  });
});

test("createBrowserProjectionStore 隔离多子代理/多标签页的并发投影帧与 Seq", () => {
  const store = createBrowserProjectionStore();

  // 子代理 A 打开 tab-1（seq=10）
  const r1 = store.ingest({
    session_id: "subagent-a",
    tab_id: "tab-1",
    url: "https://a.example",
    title: "Site A",
    state: "idle",
    frame_data_url: "data:image/jpeg;base64,AAA",
    seq: 10,
  });
  assert.equal(r1.changedActive, true);
  assert.equal(store.current().url, "https://a.example");

  // 子代理 B 并发打开 tab-2（seq=2 < tab-1 的 10，绝不能被误丢弃，也不得覆盖当前画布）
  const r2 = store.ingest({
    session_id: "subagent-b",
    tab_id: "tab-2",
    url: "https://b.example",
    title: "Site B",
    state: "clicking",
    frame_data_url: "data:image/jpeg;base64,BBB",
    seq: 2,
  });
  assert.equal(r2.changedActive, false, "后台子代理帧不得抢占当前查看画布");
  assert.equal(store.current().url, "https://a.example");
  assert.equal(store.list().length, 2);

  // tab-1 乱序旧帧 (seq=5 < 10) 被丢弃
  store.ingest({
    session_id: "subagent-a",
    tab_id: "tab-1",
    url: "https://stale.example",
    seq: 5,
  });
  assert.equal(store.current().url, "https://a.example");

  // 切换到子代理 B 的标签页，立即呈现 tab-2 的最新画面
  const switched = store.select("subagent-b::tab-2");
  assert.equal(switched.url, "https://b.example");
  assert.equal(switched.frame_data_url, "data:image/jpeg;base64,BBB");

  // 新帧未带 action_label 时不继承旧帧残留动作说明
  store.ingest({ session_id: "subagent-b", tab_id: "tab-2", action_label: "正在点击", seq: 3 });
  assert.equal(store.current().action_label, "正在点击");
  store.ingest({ session_id: "subagent-b", tab_id: "tab-2", url: "https://b.example/next", seq: 4 });
  assert.equal(store.current().action_label, "");
});

test("mapStageClientToNormalized 正确扣除 object-fit: contain 留白映射坐标", () => {
  // 容器 1000x1000，画面 1280x800 (16:10)：绘制宽 1000、高 625，上下各留白 187.5px
  const rect = { left: 0, top: 0, width: 1000, height: 1000 };
  const center = mapStageClientToNormalized(500, 500, rect, 1280, 800);
  assert.ok(Math.abs(center.x - 0.5) < 0.001);
  assert.ok(Math.abs(center.y - 0.5) < 0.001);
  // 留白区返回 null
  assert.equal(mapStageClientToNormalized(500, 50, rect, 1280, 800), null);
});

test("createCoalescedSender 单飞合并连续滚轮与打字输入，防止请求雪崩", async () => {
  const sent = [];
  let releaseFirst;
  const firstPending = new Promise(resolve => { releaseFirst = resolve; });

  const enqueue = createCoalescedSender(async req => {
    sent.push(req);
    if (sent.length === 1) await firstPending;
    return { tab_id: req.tab_id, frame_data_url: "data:image/jpeg;base64,OK" };
  });

  enqueue({ tab_id: "t1", kind: "wheel", x: 0.5, y: 0.5, delta_x: 0, delta_y: 100 });
  enqueue({ tab_id: "t1", kind: "wheel", x: 0.5, y: 0.5, delta_x: 0, delta_y: 200 });
  enqueue({ tab_id: "t1", kind: "wheel", x: 0.5, y: 0.5, delta_x: 0, delta_y: 300 });
  // 此时只有第 1 个在飞
  assert.equal(sent.length, 1);

  releaseFirst();
  await new Promise(r => setTimeout(r, 20));
  assert.equal(sent.length, 2);
  assert.equal(sent[1].delta_y, 500, "在飞期间的两次滚轮应当合并为 delta_y=500");
});

test("browser_handoff 继续/取消按钮携带当前投影会话 ID 调用桥面", async () => {
  const { mount } = await import("./page-browser.js");
  const doc = createFakeDocument();
  const host = doc.createElement("div");
  doc.body.appendChild(host);

  const listeners = [];
  const calls = [];
  mount(host, {
    subscribe(fn) {
      listeners.push(fn);
      return () => {};
    },
    onRefresh: async () => null,
    onResolveHandoff: (...args) => calls.push(args),
  });
  assert.equal(listeners.length, 1, "页面应订阅 browser.projection");

  listeners[0]({
    session_id: "sess-handoff",
    tab_id: "tab-1",
    url: "http://127.0.0.1/login",
    title: "Login",
    state: "waiting_human",
    seq: 1,
    handoff: { request_id: "req-1", reason: "请完成登录" },
  });

  const buttons = [];
  const walk = node => {
    if (!node) return;
    if (node.tagName === "BUTTON") buttons.push(node);
    for (const child of node.children || []) walk(child);
  };
  walk(host);
  const resume = buttons.find(btn => btn.textContent === "已完成，继续");
  const abort = buttons.find(btn => btn.textContent === "取消");
  assert.ok(resume && abort, "handoff 横幅应包含继续/取消按钮");

  resume.fire("click");
  abort.fire("click");
  assert.deepEqual(calls, [
    ["req-1", "resume", "sess-handoff"],
    ["req-1", "abort", "sess-handoff"],
  ]);
});

test("app.js 的 BrowserResolveHandoff 桥接把 sessionID 放在首个参数传给 Bridge", async () => {
  const { readFile } = await import("node:fs/promises");
  const source = await readFile(new URL("./app.js", import.meta.url), "utf8");
  const line = source.split(/\r?\n/).find(text => text.includes('invoke("BrowserResolveHandoff"'));
  assert.ok(line, "app.js 应包含 BrowserResolveHandoff invoke");
  assert.match(
    line,
    /invoke\("BrowserResolveHandoff",\s*sessionID[^,]*,\s*requestID,\s*action\)/,
    "BrowserResolveHandoff 必须把当前/所属会话 ID 作为首个参数传给 Bridge（否则 hub 无法路由到会话宿主）"
  );
});

function createFakeDocument() {
  class FakeClassList {
    constructor() { this.names = new Set(); }
    add(...list) { for (const name of list) this.names.add(name); }
    remove(...list) { for (const name of list) this.names.delete(name); }
    contains(name) { return this.names.has(name); }
    get value() { return [...this.names].join(" "); }
  }
  class FakeElement {
    constructor(tag, owner) {
      this.tagName = String(tag).toUpperCase();
      this.ownerDocument = owner;
      this.classList = new FakeClassList();
      this.children = [];
      this.parentNode = null;
      this.dataset = {};
      this.attributes = {};
      this.listeners = {};
      this.style = {};
      this.textContent = "";
      this.hidden = false;
      this.id = "";
      this._html = "";
    }
    set className(value) {
      this.classList = new FakeClassList();
      for (const name of String(value).split(/\s+/).filter(Boolean)) this.classList.add(name);
    }
    get className() { return this.classList.value; }
    set innerHTML(value) {
      this._html = String(value ?? "");
      this.children = [];
    }
    get innerHTML() { return this._html; }
    setAttribute(name, value) {
      this.attributes[name] = String(value);
      if (name === "id") this.id = String(value);
    }
    getAttribute(name) { return this.attributes[name] ?? null; }
    append(...nodes) {
      for (const node of nodes) this.appendChild(node);
    }
    appendChild(child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.children.push(child);
      return child;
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
    fire(type, extra = {}) {
      const event = { target: this, currentTarget: this, preventDefault() {}, stopPropagation() {}, ...extra };
      for (const handler of this.listeners[type] || []) handler(event);
    }
  }
  const doc = {
    defaultView: { setTimeout, clearTimeout },
    createElement(tag) { return new FakeElement(tag, doc); },
    getElementById(id) {
      const walk = node => {
        if (node.id === id) return node;
        for (const child of node.children || []) {
          const found = walk(child);
          if (found) return found;
        }
        return null;
      };
      return walk({ children: [doc.head, doc.body] });
    },
  };
  doc.head = new FakeElement("head", doc);
  doc.body = new FakeElement("body", doc);
  return doc;
}
