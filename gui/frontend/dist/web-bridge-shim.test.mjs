import assert from "node:assert/strict";
import test from "node:test";

import { installWebBridgeShim } from "./web-bridge-shim.js";

function createFakeStorage() {
  const store = new Map();
  return {
    getItem(key) { return store.has(key) ? store.get(key) : null; },
    setItem(key, value) { store.set(key, String(value)); }
  };
}

function createFakeEventSourceClass() {
  const instances = [];
  class FakeEventSource {
    constructor(url) {
      this.url = url;
      this.listeners = new Map();
      this.closed = false;
      instances.push(this);
    }
    addEventListener(name, fn) {
      if (!this.listeners.has(name)) this.listeners.set(name, new Set());
      this.listeners.get(name).add(fn);
    }
    emit(name, data) {
      const set = this.listeners.get(name);
      if (!set) return;
      const evt = { data: typeof data === "string" ? data : JSON.stringify(data) };
      for (const fn of set) fn(evt);
    }
    close() {
      this.closed = true;
    }
  }
  return { FakeEventSource, instances };
}

test("Wails 环境中已存在 window.go.gui.Bridge 时 100% no-op", () => {
  const existingBridge = { Info: async () => ({ title: "Wails" }) };
  const existingRuntime = { EventsOn: () => {}, Quit: () => {} };
  const fakeWindow = {
    go: { gui: { Bridge: existingBridge } },
    runtime: existingRuntime,
    location: { href: "http://127.0.0.1:17777/?token=abc", reloadCalled: false, reload() { this.reloadCalled = true; } },
    history: { replaceState() { throw new Error("must not touch history in Wails"); } },
    sessionStorage: createFakeStorage()
  };
  const { FakeEventSource, instances } = createFakeEventSourceClass();

  const res = installWebBridgeShim({
    window: fakeWindow,
    EventSource: FakeEventSource,
    fetch: () => { throw new Error("must not call fetch in Wails"); }
  });

  assert.equal(res.installed, false);
  assert.equal(fakeWindow.go.gui.Bridge, existingBridge);
  assert.equal(fakeWindow.runtime, existingRuntime);
  assert.equal(instances.length, 0);
});

test("非 Wails 浏览器环境提取 ?token= 存入 sessionStorage、清洗 URL 并代理 Bridge RPC", async () => {
  const historyCalls = [];
  const fetchCalls = [];
  const fakeStorage = createFakeStorage();
  const fakeWindow = {
    location: {
      href: "http://127.0.0.1:17777/?token=secret-123&mode=dots#anchor",
      reload() {}
    },
    history: {
      replaceState(state, title, url) {
        historyCalls.push({ state, title, url });
      }
    },
    sessionStorage: fakeStorage
  };
  const { FakeEventSource } = createFakeEventSourceClass();
  const fakeFetch = async (url, init) => {
    fetchCalls.push({ url, init });
    if (url.endsWith("/FailMethod")) {
      return {
        ok: true,
        status: 200,
        json: async () => ({ result: null, error: "boom" })
      };
    }
    return {
      ok: true,
      status: 200,
      json: async () => ({ result: { title: "Seelex Web", ok: true }, error: "" })
    };
  };

  const res = installWebBridgeShim({
    window: fakeWindow,
    EventSource: FakeEventSource,
    fetch: fakeFetch
  });

  assert.equal(res.installed, true);
  assert.equal(fakeStorage.getItem("seelex.web.token"), "secret-123");
  assert.deepEqual(historyCalls, [{ state: null, title: "", url: "/?mode=dots#anchor" }]);

  // Proxy forwards arguments and X-Seelex-Token header.
  const info = await fakeWindow.go.gui.Bridge.Snapshot("a", 2);
  assert.deepEqual(info, { title: "Seelex Web", ok: true });
  assert.equal(fetchCalls.length, 1);
  assert.equal(fetchCalls[0].url, "/api/bridge/Snapshot");
  assert.equal(fetchCalls[0].init.method, "POST");
  assert.equal(fetchCalls[0].init.credentials, "same-origin");
  assert.equal(fetchCalls[0].init.headers["X-Seelex-Token"], "secret-123");
  assert.equal(fetchCalls[0].init.body, JSON.stringify({ args: ["a", 2] }));

  // Proxy is not treated as a Promise thenable.
  assert.equal(fakeWindow.go.gui.Bridge.then, undefined);

  // Error field rejects promise.
  await assert.rejects(
    () => fakeWindow.go.gui.Bridge.FailMethod(),
    /boom/
  );
});

test("window.runtime 通过 EventSource 分发事件、支持 EventsOff、不伪造窗口三键并响应 seelex:reload", () => {
  let reloaded = false;
  const fakeWindow = {
    location: {
      href: "http://127.0.0.1:17777/",
      reload() { reloaded = true; }
    },
    sessionStorage: createFakeStorage()
  };
  const { FakeEventSource, instances } = createFakeEventSourceClass();

  installWebBridgeShim({
    window: fakeWindow,
    EventSource: FakeEventSource,
    fetch: async () => ({ ok: true, status: 200, json: async () => ({ result: null }) })
  });

  // Must not fake desktop window control methods.
  for (const forbidden of ["WindowMinimise", "WindowToggleMaximise", "WindowIsMaximised", "Quit", "OnFileDrop"]) {
    assert.equal(fakeWindow.runtime[forbidden], undefined, `不得伪造 ${forbidden}`);
  }

  assert.equal(instances.length, 1);
  assert.equal(instances[0].url, "/api/events");

  const received = [];
  const off = fakeWindow.runtime.EventsOn("seelex:event", payload => received.push(payload));
  instances[0].emit("seelex:event", { kind: "runtime.changed", delivery_seq: 1 });
  assert.deepEqual(received, [{ kind: "runtime.changed", delivery_seq: 1 }]);

  // Unsubscribe via EventsOff stops delivery.
  fakeWindow.runtime.EventsOff("seelex:event");
  instances[0].emit("seelex:event", { kind: "runtime.changed", delivery_seq: 2 });
  assert.equal(received.length, 1);

  // Returned unsubscribe function also works.
  const ready = [];
  const unsub = fakeWindow.runtime.EventsOn("seelex:ready", snap => ready.push(snap));
  unsub();
  instances[0].emit("seelex:ready", { revision: 1 });
  assert.equal(ready.length, 0);

  // Reload event triggers location.reload().
  assert.equal(reloaded, false);
  instances[0].emit("seelex:reload", { reason: "file_changed" });
  assert.equal(reloaded, true);

  void off;
});

test("EventSource 断线重连后必须向 seelex:event 派发 resync.required，防静默漏帧", () => {
  const fakeWindow = {
    location: { href: "http://127.0.0.1:17777/" },
    sessionStorage: createFakeStorage()
  };
  const { FakeEventSource, instances } = createFakeEventSourceClass();
  installWebBridgeShim({
    window: fakeWindow,
    EventSource: FakeEventSource,
    fetch: async () => ({ ok: true, status: 200, json: async () => ({ result: null }) })
  });
  const received = [];
  fakeWindow.runtime.EventsOn("seelex:event", payload => received.push(payload));

  // 首次 open 不发 resync；error 后再次 open（重连）必须派发 resync.required。
  instances[0].emit("open", "");
  assert.equal(received.length, 0);
  instances[0].emit("error", "");
  instances[0].emit("open", "");
  assert.equal(received.length, 1);
  assert.equal(received[0]?.kind, "resync.required");
  assert.equal(received[0]?.payload?.reason, "sse_reconnected");
});
