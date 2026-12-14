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
