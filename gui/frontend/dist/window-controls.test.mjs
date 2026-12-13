// 窗口三键的接线判据：只有真桌面（window.runtime 具备四个窗口调用）才接线；
// 点哪个按钮调哪个原生窗口操作；最大化/还原的图形跟着窗口状态走而不是自己猜。
import assert from "node:assert/strict";
import test from "node:test";

import {
  bindTitlebarDoubleClick,
  createWindowControls,
  hasDesktopWindow,
  windowStateLabel
} from "./window-controls.js";

// fakeElement 只实现本模块真正用到的那几条 DOM 面：事件登记、dataset、
// setAttribute、hidden。不引入 DOM 依赖，测试才能跟着 node --test 跑。
function fakeElement() {
  const listeners = new Map();
  return {
    hidden: true,
    dataset: {},
    title: "",
    attributes: {},
    listeners,
    addEventListener(type, handler) {
      listeners.set(type, [...(listeners.get(type) || []), handler]);
    },
    setAttribute(name, value) {
      this.attributes[name] = value;
    },
    fire(type, event = {}) {
      for (const handler of listeners.get(type) || []) handler(event);
    }
  };
}

function fakeDesktop(overrides = {}) {
  const calls = [];
  const desktop = {
    calls,
    maximised: false,
    WindowMinimise() { calls.push("minimise"); },
    WindowToggleMaximise() { calls.push("toggle"); this.maximised = !this.maximised; },
    async WindowIsMaximised() { calls.push("isMaximised"); return this.maximised; },
    Quit() { calls.push("quit"); },
    ...overrides
  };
  return desktop;
}

test("没有桌面运行时就不接线（浏览器预览里不许出现假按钮）", () => {
  assert.equal(hasDesktopWindow(null), false);
  assert.equal(hasDesktopWindow({}), false);
  // 缺一个调用也算不可用：宁可整块不显示，也不要留一个点了会抛的键。
  assert.equal(hasDesktopWindow({ WindowMinimise() {}, WindowToggleMaximise() {}, WindowIsMaximised() {} }), false);
  assert.equal(hasDesktopWindow(fakeDesktop()), true);

  const controls = fakeElement();
  const min = fakeElement();
  const bound = createWindowControls({ controls, min, max: fakeElement(), close: fakeElement(), desktop: null });
  assert.equal(bound.available, false);
  assert.deepEqual(bound.bind(), { available: false });
  assert.equal(controls.hidden, true, "没有桌面时窗口三键必须继续藏着");
  min.fire("click");
  assert.deepEqual(bound.sync === undefined, false, "sync 仍然可调用（返回假值，不抛）");
});

test("窗口状态决定图形语义：最大化后按钮变成还原", () => {
  assert.equal(windowStateLabel(false), "maximise");
  assert.equal(windowStateLabel(true), "restore");
});

test("三个按钮各接各的原生窗口操作，绑定即摘掉 hidden", async () => {
  const desktop = fakeDesktop();
  const controls = fakeElement();
  const min = fakeElement();
  const max = fakeElement();
  const close = fakeElement();
  const bound = createWindowControls({ controls, min, max, close, desktop });
  assert.equal(bound.available, true);

  bound.bind();
  assert.equal(controls.hidden, false, "真桌面下窗口三键必须显示");
  assert.equal(max.dataset.state, "maximise");
  assert.equal(max.title, "最大化");

  min.fire("click");
  close.fire("click");
  assert.deepEqual(desktop.calls.filter(call => call !== "isMaximised"), ["minimise", "quit"]);

  max.fire("click");
  // toggleMaximise 是异步收尾（要等 WindowIsMaximised），让出一拍再断言。
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(desktop.calls.includes("toggle"), true);
  assert.equal(max.dataset.state, "restore", "最大化之后按钮要变成还原");
  assert.equal(max.title, "还原");
  assert.equal(max.attributes["aria-label"], "还原");
});

test("bind 幂等：重复调用不会把点击接成两次", () => {
  const desktop = fakeDesktop();
  const min = fakeElement();
  const bound = createWindowControls({ controls: fakeElement(), min, max: fakeElement(), close: fakeElement(), desktop });
  bound.bind();
  bound.bind();
  min.fire("click");
  assert.equal(desktop.calls.filter(call => call === "minimise").length, 1);
});

test("读不到窗口状态时保持上一次读数，不把图形抖回去", async () => {
  let fail = false;
  const desktop = fakeDesktop({
    async WindowIsMaximised() { if (fail) throw new Error("boom"); return true; }
  });
  const max = fakeElement();
  const bound = createWindowControls({ controls: fakeElement(), min: fakeElement(), max, close: fakeElement(), desktop });
  await bound.sync();
  assert.equal(max.dataset.state, "restore");
  fail = true;
  await bound.sync();
  assert.equal(max.dataset.state, "restore", "读失败不该把已最大化的窗口画成可最大化");
});

test("双击标题栏空白处切最大化，按钮上的双击不算", () => {
  const calls = [];
  const dragArea = fakeElement();
  const brand = fakeElement();
  const toggle = () => { calls.push("toggle"); };
  assert.equal(bindTitlebarDoubleClick(dragArea, toggle, brand), 2);

  // 空白拖动区 / 品牌位：切最大化。
  dragArea.fire("dblclick", { target: { closest: () => null } });
  brand.fire("dblclick", { target: { closest: () => null } });
  // 按钮（或按钮里的图标）：不切。
  dragArea.fire("dblclick", { target: { closest: selector => (selector.includes("button") ? { tagName: "BUTTON" } : null) } });
  assert.equal(calls.length, 2);
});

test("顶栏容器与品牌位同时传入时不重复绑定冒泡导致切两次还原，且忽略 topbar-actions", () => {
  const calls = [];
  const topbar = fakeElement();
  const brand = fakeElement();
  topbar.contains = node => node === topbar || node === brand;
  brand.contains = node => node === brand;
  const toggle = () => { calls.push("toggle"); };

  bindTitlebarDoubleClick(topbar, toggle, brand);
  // 模拟从 brand 冒泡到 topbar：只应触发一次。
  const event = { target: { closest: () => null } };
  brand.fire("dblclick", event);
  topbar.fire("dblclick", event);
  assert.equal(calls.length, 1, "祖先与后代同时传入时不得重复触发 toggle");

  // 模拟双击 .topbar-actions 内部空白（非 button）：也应被忽略。
  topbar.fire("dblclick", {
    target: { closest: selector => (selector.includes(".topbar-actions") ? { className: "topbar-actions" } : null) }
  });
  assert.equal(calls.length, 1, "topbar-actions 内部空白双击不得触发最大化切换");
});
