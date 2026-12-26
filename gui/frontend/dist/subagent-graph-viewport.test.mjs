// subagent-graph-viewport.test.mjs —— 拓扑画布视口（拖拽平移 + 缩放按钮条）契约测试。
//
// 视口状态 { scale, tx, ty } 是绘制与命中测试的**唯一**变换来源：
//   正变换  v = g * scale + (tx, ty)   —— paint() 里 ctx.setTransform 落地一次
//   逆变换  g = (v - (tx, ty)) / scale —— graphViewportInverse / graphViewportPoint 一份实现
// 纯函数在这里直接断言；按钮的 aria-label / title / disabled 与拖拽平移用最小 DOM 替身
// 驱动**真实** mountSubjectGraphCanvas（Node 里没有 canvas，2D 上下文用无操作 Proxy 顶上）。
//
// 手法照 subagent-graph.test.mjs：DSL 只从 agentTree（hub execution.subagent_list 回执）来。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  buildSubagentGraphDSL,
  clampGraphViewport,
  clampGraphZoom,
  createGraphViewport,
  fitGraphViewport,
  graphViewportInverse,
  graphViewportLocalPoint,
  graphViewportPoint,
  mountSubagentGraphCanvas,
  panGraphViewport,
  resetGraphViewport,
  zoomGraphViewport,
  GRAPH_VIEWPORT_MAX_HEIGHT,
  GRAPH_ZOOM_MAX,
  GRAPH_ZOOM_MIN,
  GRAPH_ZOOM_STEP,
} from "./subagent-graph.js";
import { buildAgentTreeSource } from "./agent-tree-source.js";

// ── 纯函数：上下限 / 锚点不变量 / 平移 / 夹取 / 适应 / 逆变换 ──────────────

test("缩放上下限单一来源：连续放大停在 1.6，连续缩小停在 0.6", () => {
  assert.equal(GRAPH_ZOOM_MIN, 0.6);
  assert.equal(GRAPH_ZOOM_MAX, 1.6);

  // 默认视口 = 恒等（scale=1, tx=0, ty=0）
  assert.deepEqual(createGraphViewport(), { scale: 1, tx: 0, ty: 0 });

  let view = createGraphViewport();
  for (let i = 0; i < 20; i += 1) view = zoomGraphViewport(view, GRAPH_ZOOM_STEP, { x: 0, y: 0 });
  assert.equal(view.scale, GRAPH_ZOOM_MAX, "连续放大多次仍停在 1.6");
  for (let i = 0; i < 40; i += 1) view = zoomGraphViewport(view, 1 / GRAPH_ZOOM_STEP, { x: 0, y: 0 });
  assert.equal(view.scale, GRAPH_ZOOM_MIN, "连续缩小多次仍停在 0.6");

  assert.equal(clampGraphZoom(9), GRAPH_ZOOM_MAX);
  assert.equal(clampGraphZoom(0.01), GRAPH_ZOOM_MIN);
  // 旧的 `zoom` 入参语义原地保留：非数值 / 0 落回 1 再夹取
  assert.equal(clampGraphZoom(undefined), 1);
  assert.equal(clampGraphZoom(0), 1);
  assert.equal(clampGraphZoom("abc"), 1);
  // 已经顶到上限时再放大：视口原地不动（不是把 scale 抬到 2 再夹回来）
  const atMax = zoomGraphViewport({ scale: GRAPH_ZOOM_MAX, tx: -18, ty: 6 }, 1.25, { x: 120, y: 90 });
  assert.deepEqual(atMax, { scale: GRAPH_ZOOM_MAX, tx: -18, ty: 6 });
});

test("以锚点缩放的不变量：锚点下的内容坐标缩放前后映射回同一点", () => {
  const view = createGraphViewport({ scale: 1.2, tx: -40, ty: 26 });
  const anchor = { x: 180, y: 96 };
  const before = graphViewportInverse(view, anchor);

  for (const factor of [1.25, 1 / 1.25, 1.5, 0.8]) {
    const next = zoomGraphViewport(view, factor, anchor);
    const after = graphViewportInverse(next, anchor);
    assert.ok(Math.abs(after.x - before.x) < 1e-9, `x 锚点在 factor=${factor} 下必须钉住（${after.x} vs ${before.x}）`);
    assert.ok(Math.abs(after.y - before.y) < 1e-9, `y 锚点在 factor=${factor} 下必须钉住（${after.y} vs ${before.y}）`);
  }

  // 缩放确实改变了 scale，且非锚点处的画面会动（不是整体平移的假缩放）
  const zoomed = zoomGraphViewport(view, 1.25, anchor);
  assert.equal(zoomed.scale, 1.2 * 1.25);
  assert.notEqual(graphViewportInverse(zoomed, { x: anchor.x + 200, y: anchor.y }).x, graphViewportInverse(view, { x: anchor.x + 200, y: anchor.y }).x);
  // 锚点在画布原点（左上角）时就是"左上不动"：tx/ty 恒为原值
  const topLeft = zoomGraphViewport({ scale: 1, tx: 0, ty: 0 }, 1.25, { x: 0, y: 0 });
  assert.deepEqual(topLeft, { scale: 1.25, tx: 0, ty: 0 });
});

test("平移累加与复位回恒等", () => {
  let view = createGraphViewport();
  view = panGraphViewport(view, 12, -8);
  view = panGraphViewport(view, -5, 3);
  assert.deepEqual(view, { scale: 1, tx: 7, ty: -5 });

  // 平移不改 scale
  assert.equal(panGraphViewport({ scale: 1.4, tx: 0, ty: 0 }, 3, 4).scale, 1.4);

  assert.deepEqual(resetGraphViewport(), { scale: 1, tx: 0, ty: 0 }, "「复位 100%」的落点是恒等视口");
  assert.deepEqual(createGraphViewport(resetGraphViewport()), { scale: 1, tx: 0, ty: 0 });
});

test("平移夹取：内容始终留在视口里，装得下时允许居中但不许飘出去", () => {
  const content = { width: 400, height: 200 };
  const box = { width: 400, height: 200 };

  // 内容 == 视口：只有恒等 0 合法（保证默认视口原样不动）
  const identity = clampGraphViewport({ scale: 1, tx: 90, ty: -90 }, content, box);
  assert.deepEqual(identity, { scale: 1, tx: 0, ty: 0 });

  // 放大到上限后内容 640×320 > 视口 400×200：tx ∈ [400-640, 0]、ty ∈ [200-320, 0]
  const zoomed = clampGraphViewport({ scale: GRAPH_ZOOM_MAX, tx: 500, ty: -5000 }, content, box);
  assert.equal(zoomed.scale, GRAPH_ZOOM_MAX, "夹取不改 scale");
  assert.equal(zoomed.tx, 0, "不许把内容推到视口右侧露出空洞");
  assert.equal(zoomed.ty, 200 - 200 * GRAPH_ZOOM_MAX, "向下拖到边就停在内容底边与视口底边对齐处");
  assert.equal(clampGraphViewport({ scale: GRAPH_ZOOM_MAX, tx: -9999, ty: 1 }, content, box).tx, 400 - 400 * GRAPH_ZOOM_MAX);

  // 内容比视口小：居中点是合法点（适应画布居中后不会被夹取打回左上角）
  const small = { width: 100, height: 50 };
  const centered = clampGraphViewport({ scale: 1, tx: (400 - 100) / 2, ty: (200 - 50) / 2 }, small, box);
  assert.deepEqual(centered, { scale: 1, tx: 150, ty: 75 });
});

test("适应画布：整张图收进可视区并居中，且不放大超过 100%", () => {
  // 等比收口：750×500 进 450×300（正好是缩放下限 0.6）
  const fitted = fitGraphViewport({ scale: 1, tx: 30, ty: 40 }, { width: 750, height: 500 }, { width: 450, height: 300 });
  assert.deepEqual(fitted, { scale: 0.6, tx: 0, ty: 0 });

  // 高瘦内容：按高度收口，横向居中
  const tall = fitGraphViewport(createGraphViewport(), { width: 200, height: 800 }, { width: 400, height: 480 });
  assert.equal(tall.scale, 0.6);
  assert.equal(tall.tx, (400 - 200 * 0.6) / 2, "横向居中");
  assert.equal(tall.ty, 0, "纵向正好铺满");

  // 小图不放大（适应画布不是"放大到铺满"）
  assert.equal(fitGraphViewport(createGraphViewport(), { width: 100, height: 50 }, { width: 400, height: 480 }).scale, 1);

  // 极端比例也不突破缩放下限（全仓同一组常量）
  assert.equal(fitGraphViewport(createGraphViewport(), { width: 10000, height: 10000 }, { width: 400, height: 480 }).scale, GRAPH_ZOOM_MIN);

  // 宿主可直接当 box 传（clientWidth / clientHeight 口径）
  const viaHost = fitGraphViewport(createGraphViewport(), { width: 750, height: 500 }, { clientWidth: 450, clientHeight: 300 });
  assert.deepEqual(viaHost, { scale: 0.6, tx: 0, ty: 0 });

  // 视口盒子高度上限是常量，别在别处再写一遍数字
  assert.ok(GRAPH_VIEWPORT_MAX_HEIGHT > 0 && GRAPH_VIEWPORT_MAX_HEIGHT <= 600);
});

test("逆变换 round-trip：graphViewportPoint 与正变换互逆，恒等视口退化成 client - rect", () => {
  const view = { scale: 1.375, tx: -62, ty: 21 };
  const rect = { left: 120, top: 48 };

  for (const contentPoint of [{ x: 260, y: 140 }, { x: 0, y: 0 }, { x: 812.5, y: 431.25 }]) {
    // 正变换：内容坐标 → 画布局部 CSS 像素 → client 坐标（与 paint 的 ctx.setTransform 同一份状态）
    const local = {
      x: contentPoint.x * view.scale + view.tx,
      y: contentPoint.y * view.scale + view.ty,
    };
    const back = graphViewportPoint(view, { clientX: local.x + rect.left, clientY: local.y + rect.top }, rect);
    assert.ok(Math.abs(back.x - contentPoint.x) < 1e-9, `x round-trip：${back.x} vs ${contentPoint.x}`);
    assert.ok(Math.abs(back.y - contentPoint.y) < 1e-9, `y round-trip：${back.y} vs ${contentPoint.y}`);
  }

  // 恒等视口：命中测试口径与改造前完全一致（client - rect 再除 1）
  assert.deepEqual(graphViewportPoint(createGraphViewport(), { clientX: 300, clientY: 200 }, rect), { x: 180, y: 152 });
  assert.deepEqual(graphViewportLocalPoint({ clientX: 300, clientY: 200 }, rect), { x: 180, y: 152 });
  // 平移等价于 client 抵消：tx/ty 就是"画布局部坐标的平移量"
  assert.deepEqual(graphViewportPoint({ scale: 1, tx: 40, ty: -30 }, { clientX: 300, clientY: 200 }, rect), { x: 140, y: 182 });
});

// ── 最小 DOM 替身：驱动真实 mountSubagentGraphCanvas 断言按钮条与拖拽平移 ──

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
  contains(name) {
    return this.names.has(name);
  }
  get value() {
    return [...this.names].join(" ");
  }
}

// Node 里没有 canvas 2D 上下文：无操作 Proxy 顶上，measureText / createLinearGradient 给值。
function fakeContext() {
  const store = {};
  return new Proxy(store, {
    get(target, prop) {
      if (prop in target) return target[prop];
      if (prop === "measureText") return text => ({ width: String(text).length * 7 });
      if (prop === "createLinearGradient") return () => ({ addColorStop() {} });
      return () => {};
    },
    set(target, prop, value) {
      target[prop] = value;
      return true;
    },
  });
}

class FakeNode {
  constructor(tag, doc = null) {
    this.tagName = String(tag).toUpperCase();
    this.classList = new FakeClassList();
    this.children = [];
    this.parentNode = null;
    this.dataset = {};
    this.attributes = {};
    this.listeners = {};
    this.style = {};
    this.textContent = "";
    this.disabled = false;
    this.type = "";
    this.clientWidth = 0;
    this.ownerDocument = doc;
    this._ctx = null;
  }
  set className(value) {
    this.classList = new FakeClassList();
    for (const name of String(value).split(/\s+/).filter(Boolean)) this.classList.add(name);
  }
  get className() {
    return this.classList.value;
  }
  set innerHTML(value) {
    if (value) return;
    for (const child of this.children) child.parentNode = null;
    this.children = [];
  }
  get innerHTML() {
    return "";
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
  insertBefore(child, reference) {
    if (!child) return child;
    const index = this.children.indexOf(reference);
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    if (index < 0) this.children.push(child);
    else this.children.splice(index, 0, child);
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
  querySelector(selector) {
    return walk(this).slice(1).find(node => matches(node, selector)) || null;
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
      ...extra,
    };
    for (const handler of this.listeners[type] || []) handler(event);
    return event;
  }
  // 画布盒子固定在视口原点 (40, 12)：逆变换的 rect 项就靠它。
  getBoundingClientRect() {
    return { left: 40, top: 12, width: this.clientWidth, height: 100 };
  }
  getContext() {
    if (!this._ctx) this._ctx = fakeContext();
    return this._ctx;
  }
}

function walk(node, out = []) {
  out.push(node);
  for (const child of node.children || []) walk(child, out);
  return out;
}

function matches(node, selector) {
  const [tag, ...classes] = selector.split(".");
  if (tag && node.tagName !== tag.toUpperCase()) return false;
  return classes.every(name => node.classList.contains(name));
}

function fakeDocument() {
  const doc = { createElement: tag => new FakeNode(tag, doc) };
  return doc;
}

function mountGraph(subsessions, options = {}) {
  const doc = fakeDocument();
  const host = new FakeNode("div", doc);
  const dsl = buildSubagentGraphDSL({
    agentTree: buildAgentTreeSource({
      session: { id: "main-1", name: "主会话" },
      sessions: [{ id: "main-1", name: "主会话" }],
      subagentLists: [{ session_id: "main-1", subsessions }],
    }),
  });
  const handle = mountSubagentGraphCanvas(host, dsl, { reducedMotion: true, ...options });
  const canvas = host.querySelector("canvas.subagent-graph-canvas");
  const stage = host.querySelector(".subagent-graph-stage");
  const bar = host.querySelector(".subagent-graph-zoom-bar");
  const button = action => bar.children.find(node => node.dataset.subagentGraphZoom === action);
  return { doc, host, handle, canvas, stage, bar, button };
}

const SUBSESSIONS = [
  { sub_id: "sa-1", session_id: "sa-1", title: "后端接口实现", status: "running" },
  { sub_id: "sa-2", session_id: "sa-2", title: "代码审查", status: "done" },
];

test("按钮条结构：每枚按钮 aria-label + title + type=button，到上下限时真置 disabled", () => {
  const { host, handle, bar, button } = mountGraph(SUBSESSIONS);
  assert.ok(handle, "画布必须挂载成功");
  assert.ok(bar, "画布容器上必须挂着缩放按钮条");
  assert.equal(bar.getAttribute("role"), "toolbar");
  assert.ok(bar.getAttribute("aria-label"), "工具栏自身也要有可读名");

  const buttons = bar.children.filter(node => node.tagName === "BUTTON");
  assert.equal(buttons.length, 4, "放大 ＋ / 缩小 − / 复位 100% / 适应画布 四枚");
  for (const btn of buttons) {
    assert.equal(btn.type, "button", "按钮必须 type=button（键盘可达、不进表单提交）");
    assert.ok(btn.getAttribute("aria-label"), "每个按钮都要有 aria-label");
    assert.ok(btn.getAttribute("title"), "每个按钮都要有 title");
  }

  const zoomIn = button("in");
  const zoomOut = button("out");
  const reset = button("reset");
  const fit = button("fit");
  assert.ok(zoomIn && zoomOut && reset && fit);

  assert.deepEqual(handle.viewport(), { scale: 1, tx: 0, ty: 0 }, "默认视口是恒等");
  assert.equal(zoomIn.disabled, false);
  assert.equal(zoomOut.disabled, false);

  // 连续放大：停在 1.6，且按钮自己 disabled（不只是视觉弱化）
  for (let i = 0; i < 12; i += 1) zoomIn.fire("click");
  assert.equal(handle.viewport().scale, GRAPH_ZOOM_MAX, "连续放大停在 1.6");
  assert.equal(zoomIn.disabled, true, "到上限：放大按钮 disabled");
  assert.equal(zoomOut.disabled, false);

  // 连续缩小：停在 0.6
  for (let i = 0; i < 30; i += 1) zoomOut.fire("click");
  assert.equal(handle.viewport().scale, GRAPH_ZOOM_MIN, "连续缩小停在 0.6");
  assert.equal(zoomOut.disabled, true, "到下限：缩小按钮 disabled");
  assert.equal(zoomIn.disabled, false);

  // 复位回恒等
  reset.fire("click");
  assert.deepEqual(handle.viewport(), { scale: 1, tx: 0, ty: 0 }, "复位回恒等视口");
  assert.equal(zoomIn.disabled, false);
  assert.equal(zoomOut.disabled, false);

  // 适应画布：仍在同一组上下限里
  fit.fire("click");
  const fitted = handle.viewport();
  assert.ok(fitted.scale >= GRAPH_ZOOM_MIN && fitted.scale <= GRAPH_ZOOM_MAX);

  handle.destroy();
  assert.equal(host.querySelector(".subagent-graph-zoom-bar"), null, "destroy 必须把工具栏一起收走");
});

test("命中测试与绘制共用同一份逆变换：非恒等视口下点内容坐标仍命中同一节点", () => {
  const picked = [];
  const { handle, canvas } = mountGraph(SUBSESSIONS, { onSelectNode: node => picked.push(node.id) });
  const rect = canvas.getBoundingClientRect();

  // 把视口推到非恒等（放大两档）
  const bar = canvas.parentNode.parentNode.querySelector(".subagent-graph-zoom-bar");
  const zoomIn = bar.children.find(node => node.dataset.subagentGraphZoom === "in");
  zoomIn.fire("click");
  zoomIn.fire("click");
  const view = handle.viewport();
  assert.notEqual(view.scale, 1, "视口已经不是恒等");

  const target = handle.layout.nodes.find(item => item.node.id === "subagent:sa-1");
  assert.ok(target, "找到要点的节点");

  // 正变换：内容中心 → 画布局部 CSS 像素 → client 坐标
  const local = {
    x: (target.x + target.w / 2) * view.scale + view.tx,
    y: (target.y + target.h / 2) * view.scale + view.ty,
  };
  canvas.fire("click", { clientX: local.x + rect.left, clientY: local.y + rect.top });
  assert.deepEqual(picked, ["subagent:sa-1"], "逆变换必须与应用在绘制上的同一份 (scale, tx, ty) 一致");
  handle.destroy();
});

test("拖拽平移：空白处 pointerdown→pointermove 平移视口，节点上按下不平移", () => {
  const picked = [];
  const { handle, canvas, stage } = mountGraph(SUBSESSIONS, { onSelectNode: node => picked.push(node.id) });
  const rect = canvas.getBoundingClientRect();
  // 视口比内容窄 → 内容超出视口，平移才有可去之处
  stage.clientWidth = 120;
  handle.paint();

  const layout = handle.layout;
  const blankContentPoint = () => {
    for (let y = 2; y < Math.min(layout.height, GRAPH_VIEWPORT_MAX_HEIGHT) - 2; y += 6) {
      for (let x = 2; x < 118; x += 6) {
        const onNode = layout.nodes.some(item => x >= item.x && x <= item.x + item.w && y >= item.y && y <= item.y + item.h);
        const onGroup = layout.groups.some(g => x >= g.x && x <= g.x + g.w && y >= g.y && y <= g.y + 32);
        if (!onNode && !onGroup) return { x, y };
      }
    }
    return null;
  };
  const blank = blankContentPoint();
  assert.ok(blank, "图上要能找到一块空白（用于起手拖拽）");

  const blankClient = { clientX: blank.x + rect.left, clientY: blank.y + rect.top };
  canvas.fire("pointerdown", { ...blankClient, pointerId: 7, button: 0 });
  assert.equal(stage.classList.contains("is-dragging"), true, "拖拽中阶段进入 is-dragging（cursor: grabbing）");
  canvas.fire("pointermove", { clientX: blankClient.clientX - 10, clientY: blankClient.clientY, pointerId: 7 });
  let view = handle.viewport();
  assert.equal(view.tx, -10, "向左拖 10px → tx 累加 -10");
  assert.equal(view.ty, 0, "纵向没有富余（画布高度跟着内容长），所以 ty 被夹在 0");
  canvas.fire("pointerup", { pointerId: 7 });
  assert.equal(stage.classList.contains("is-dragging"), false, "pointerup 必须收尾");
  assert.deepEqual(handle.viewport(), view, "pointerup 本身不再改视口");

  // 拖拽收尾的那一次 click 是平移的余震，不许顺势选中节点；下一次 click 才生效
  const node = handle.layout.nodes.find(item => item.node.id === "subagent:sa-1");
  const nodeClientAt = v => {
    const local = {
      x: (node.x + node.w / 2) * v.scale + v.tx,
      y: (node.y + node.h / 2) * v.scale + v.ty,
    };
    return { clientX: local.x + rect.left, clientY: local.y + rect.top };
  };
  const nodeClient = nodeClientAt(view);
  canvas.fire("click", nodeClient);
  assert.deepEqual(picked, [], "拖拽后的第一下 click 被吞掉（平移不该变成选中）");
  canvas.fire("click", nodeClient);
  assert.deepEqual(picked, ["subagent:sa-1"], "之后正常选中同一节点");

  // pointercancel 同样收尾
  canvas.fire("pointerdown", { ...blankClient, pointerId: 8, button: 0 });
  canvas.fire("pointercancel", { pointerId: 8 });
  assert.equal(stage.classList.contains("is-dragging"), false, "pointercancel 必须收尾");
  assert.deepEqual(handle.viewport(), view, "pointercancel 后视口保持原状");

  // 节点上按下不进平移（点击选中不该变成拖拽）
  canvas.fire("pointerdown", { ...nodeClient, pointerId: 9, button: 0 });
  canvas.fire("pointermove", { clientX: nodeClient.clientX - 30, clientY: nodeClient.clientY, pointerId: 9 });
  canvas.fire("pointerup", { pointerId: 9 });
  assert.deepEqual(handle.viewport(), view, "节点上的按下不进平移");
  handle.destroy();
});

test("源码门禁：绘制与命中测试只有一份视口状态，上下限只写在常量定义处", async () => {
  const [src, page] = await Promise.all([
    readFile(new URL("./subagent-graph.js", import.meta.url), "utf8"),
    readFile(new URL("./page-subagent.js", import.meta.url), "utf8"),
  ]);

  // 命中测试走 graphViewportPoint（同一份逆变换），不再手写 (clientX - rect.left) / scale
  assert.match(src, /graphViewportPoint\(view,/, "命中测试必须用 graphViewportPoint");
  assert.doesNotMatch(src, /\(clientX - rect\.left\) \/ scale/, "不得再留第二份只除 scale 的逆变换");

  // 绘制只用一份正变换：同一个 (scale, tx, ty) 进 ctx.setTransform
  assert.match(
    src,
    /ctx\.setTransform\(dpr \* view\.scale, 0, 0, dpr \* view\.scale, dpr \* view\.tx, dpr \* view\.ty\)/,
    "绘制必须只用同一份视口状态落地变换"
  );
  assert.equal(/ctx\.scale\(dpr \* scale/.test(src), false, "旧的 ctx.scale(dpr*scale) 必须已经退场");

  // 上下限是常量单一来源：mount 里不再内联 0.6 / 1.6，page-subagent 的 fit-zoom 也不许再写 0.6
  assert.equal(/Math\.min\(1\.6, Number\(zoom\)/.test(src), false, "mount 不得再内联上下限");
  assert.match(src, /export const GRAPH_ZOOM_MIN = 0\.6;/);
  assert.match(src, /export const GRAPH_ZOOM_MAX = 1\.6;/);
  assert.equal(/Math\.max\(0\.6, Math\.min\(1, width \/ layout\.width\)\)/.test(page), false, "page-subagent 不得再抄一份 0.6");
  assert.match(page, /Math\.max\(GRAPH_ZOOM_MIN, Math\.min\(1, width \/ layout\.width\)\)/, "fit-zoom 必须读同一个常量");

  // 视口样式只追加自己的类，且不带任何 transition / animation（降动效下天然无动画）
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(css, /\.subagent-graph-zoom-bar button\.subagent-graph-zoom-btn:disabled\s*\{[^}]*opacity/, "到限位有视觉弱化");
  const start = css.indexOf(".subagent-graph-zoom-bar");
  assert.notEqual(start, -1, "styles.css 必须包含 .subagent-graph-zoom-bar 样式块");
  const stageDraggingIdx = css.indexOf(".subagent-graph-stage.is-dragging", start);
  assert.notEqual(stageDraggingIdx, -1, "styles.css 必须包含 .subagent-graph-stage.is-dragging 规则");
  const end = css.indexOf("}", stageDraggingIdx) + 1;
  const ownRules = css.slice(start, end);
  assert.equal(/transition|animation/.test(ownRules), false, "视口样式不得加动画/过渡");
});
