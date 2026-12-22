// ui-view-lru.test.mjs — UI 节点按需订阅 LRU 状态机与 cursor.ack 节流契约（Milestone D 前置纯模块）。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  createUIViewLRU,
  DEFAULT_ACK_THROTTLE_MS,
  DEFAULT_IDLE_LRU_CAPACITY,
  DEFAULT_LEASE_TTL_MS
} from "./ui-view-lru.js";

function createFakeClock() {
  let nextID = 1;
  let now = 0;
  const timers = new Map();
  return {
    now: () => now,
    setTimeout(fn, delay) {
      const id = nextID++;
      timers.set(id, { fn, at: now + Math.max(0, Number(delay) || 0) });
      return id;
    },
    clearTimeout(id) {
      timers.delete(id);
    },
    advance(ms) {
      now += ms;
      while (true) {
        const ready = [...timers.entries()]
          .filter(([, t]) => t.at <= now)
          .sort((a, b) => a[1].at - b[1].at);
        if (!ready.length) break;
        const [id, timer] = ready[0];
        timers.delete(id);
        timer.fn();
      }
    },
    pendingCount: () => timers.size
  };
}

test("导出默认常量符合 docs/arch/agent-topology-messaging.md 规范", () => {
  assert.equal(DEFAULT_IDLE_LRU_CAPACITY, 4);
  assert.equal(DEFAULT_ACK_THROTTLE_MS, 150);
  assert.equal(DEFAULT_LEASE_TTL_MS, 30_000);
});

test("① attach 订阅、onPushActivity 移出 LRU 免淘汰、onPushIdle 从队尾插回 LRU", () => {
  const attached = [];
  const evicted = [];
  const lru = createUIViewLRU({
    capacity: 2,
    onAttach: (id, meta) => attached.push({ id, ...meta }),
    onEvict: (id) => evicted.push(id)
  });

  // 订阅 A（空闲入队）与 B（空闲入队）：idleOrder = [A, B]
  lru.attach("s-a", { fromCursor: 10 });
  lru.attach("s-b", { fromCursor: 20 });
  assert.deepEqual(attached, [
    { id: "s-a", fromCursor: 10 },
    { id: "s-b", fromCursor: 20 }
  ]);
  assert.deepEqual(lru.idleOrder(), ["s-a", "s-b"]);
  assert.deepEqual(evicted, []);

  // A 收到推送更新 → 立即移出 LRU 淘汰队列（免淘汰）
  assert.equal(lru.onPushActivity("s-a"), true);
  assert.equal(lru.isProtected("s-a"), true);
  assert.deepEqual(lru.idleOrder(), ["s-b"]);

  // 此时再订阅 C（空闲入队）：idleOrder = [B, C]，A 受保护不被淘汰
  lru.attach("s-c");
  assert.deepEqual(lru.idleOrder(), ["s-b", "s-c"]);
  assert.equal(lru.isSubscribed("s-a"), true);
  assert.deepEqual(evicted, []);

  // A 推送停止 → 从队尾插入 LRU（最新位），触发容量超限（3 > 2），从队头淘汰 B
  const idleRes = lru.onPushIdle("s-a");
  assert.deepEqual(idleRes, { idle: true, evicted: ["s-b"] });
  assert.equal(lru.isProtected("s-a"), false);
  assert.deepEqual(lru.idleOrder(), ["s-c", "s-a"]);
  assert.deepEqual(evicted, ["s-b"]);
  assert.equal(lru.isSubscribed("s-b"), false);
  assert.equal(lru.isSubscribed("s-a"), true);
  assert.equal(lru.isSubscribed("s-c"), true);
});

test("② 重复 attach / onPushIdle / detach 幂等，且不会重复触发回调", () => {
  let attachCalls = 0;
  const detachCalls = [];
  const lru = createUIViewLRU({
    capacity: 3,
    onAttach: () => { attachCalls += 1; },
    onDetach: (id, meta) => detachCalls.push({ id, reason: meta.reason })
  });

  const first = lru.attach("s-1", { fromCursor: 5 });
  const second = lru.attach("s-1", { fromCursor: 12 });
  assert.equal(first.attached, true);
  assert.equal(second.attached, false);
  assert.equal(second.alreadySubscribed, true);
  assert.equal(attachCalls, 1);
  assert.equal(lru.cursorOf("s-1"), 12);

  // 重复 idle 保持单实例且刷新到队尾
  lru.attach("s-2");
  assert.deepEqual(lru.idleOrder(), ["s-1", "s-2"]);
  lru.onPushIdle("s-1");
  lru.onPushIdle("s-1");
  assert.deepEqual(lru.idleOrder(), ["s-2", "s-1"]);

  // 重复 detach 幂等
  assert.equal(lru.detach("s-1"), true);
  assert.equal(lru.detach("s-1"), false);
  assert.deepEqual(detachCalls, [{ id: "s-1", reason: "manual" }]);

  // 未订阅节点的 push 活动 / idle 静默忽略
  assert.equal(lru.onPushActivity("s-cold"), false);
  assert.deepEqual(lru.onPushIdle("s-cold"), { idle: false, evicted: [] });
});

test("③ 多个活跃推送节点全部免淘汰，待停止推送后按停止顺序进入 LRU 并从队头淘汰", () => {
  const evicted = [];
  const lru = createUIViewLRU({
    capacity: 1,
    onEvict: (id) => evicted.push(id)
  });

  lru.attach("s-1", { active: true });
  lru.attach("s-2", { active: true });
  lru.attach("s-3", { active: true });
  assert.deepEqual(lru.idleOrder(), []);
  assert.deepEqual(evicted, []);

  // s-1 先停 → idle=[s-1]（未超 1）
  lru.onPushIdle("s-1");
  assert.deepEqual(lru.idleOrder(), ["s-1"]);
  assert.deepEqual(evicted, []);

  // s-2 再停 → idle=[s-2]，淘汰队头 s-1
  lru.onPushIdle("s-2");
  assert.deepEqual(lru.idleOrder(), ["s-2"]);
  assert.deepEqual(evicted, ["s-1"]);

  // s-3 再停 → idle=[s-3]，淘汰队头 s-2
  lru.onPushIdle("s-3");
  assert.deepEqual(lru.idleOrder(), ["s-3"]);
  assert.deepEqual(evicted, ["s-1", "s-2"]);
});

test("④ cursor.ack 150ms 节流合并、单调递增、detach/dispose 清理定时器", () => {
  const clock = createFakeClock();
  const acks = [];
  const lru = createUIViewLRU({
    capacity: 2,
    ackThrottleMs: 150,
    setTimeout: clock.setTimeout,
    clearTimeout: clock.clearTimeout,
    onAck: (id, payload) => acks.push({ id, ...payload })
  });

  lru.attach("s-stream", { fromCursor: 10, active: true });
  // 高频增量在 150ms 窗口内只合并发 1 次，且乱序旧 seq 被忽略
  lru.onPushActivity("s-stream", { seq: 11 });
  lru.onPushActivity("s-stream", { seq: 15 });
  lru.onPushActivity("s-stream", { seq: 13 }); // 旧 seq 不回退
  assert.equal(acks.length, 0);

  clock.advance(149);
  assert.equal(acks.length, 0);

  clock.advance(1);
  assert.deepEqual(acks, [{ id: "s-stream", appliedSeq: 15, leaseTtlMs: DEFAULT_LEASE_TTL_MS }]);
  assert.equal(lru.cursorOf("s-stream"), 15);

  // 新一波增量在 detach 前自动 flush，不丢最后水位，且不残留定时器
  lru.recordAppliedSeq("s-stream", 19);
  assert.equal(clock.pendingCount(), 2); // ackTimer + renewTimer
  lru.detach("s-stream");
  assert.equal(clock.pendingCount(), 0);
  assert.deepEqual(acks, [
    { id: "s-stream", appliedSeq: 15, leaseTtlMs: DEFAULT_LEASE_TTL_MS },
    { id: "s-stream", appliedSeq: 19, leaseTtlMs: DEFAULT_LEASE_TTL_MS }
  ]);

  lru.dispose();
  assert.equal(clock.pendingCount(), 0);
});

test("⑤ 空闲 LRU 节点按 leaseTtlMs/2 半周期保活续租，淘汰或销毁后立即停止续租", () => {
  const clock = createFakeClock();
  const acks = [];
  const evicted = [];
  const lru = createUIViewLRU({
    capacity: 1,
    leaseTtlMs: 30_000,
    setTimeout: clock.setTimeout,
    clearTimeout: clock.clearTimeout,
    onAck: (id, payload) => acks.push({ id, ...payload }),
    onEvict: (id) => evicted.push(id)
  });

  lru.attach("s-idle", { fromCursor: 7 });
  clock.advance(14_999);
  assert.equal(acks.length, 0);

  // 15s 半周期到达 → 补发一次 keepalive cursor.ack(7)，防 30s Lease 误摘边
  clock.advance(1);
  assert.deepEqual(acks, [{ id: "s-idle", appliedSeq: 7, leaseTtlMs: 30_000, keepalive: true }]);

  // 新节点入队淘汰 s-idle → s-idle 的续租定时器必须立刻清除，不再触发续租
  lru.attach("s-next", { fromCursor: 2 });
  assert.deepEqual(evicted, ["s-idle"]);
  acks.length = 0;
  clock.advance(15_000);
  assert.deepEqual(acks, [{ id: "s-next", appliedSeq: 2, leaseTtlMs: 30_000, keepalive: true }]);

  lru.dispose();
  assert.equal(clock.pendingCount(), 0);
});

test("⑥ 反孤立接线门禁：app.js 已接入 createUIViewLRU 与 ViewAttach / CursorAck / ViewDetach / pagehide 清理", async () => {
  const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");
  assert.match(appSource, /import\s*\{\s*createUIViewLRU\s*\}\s*from\s*"\.\/ui-view-lru\.js"/, "app.js 必须导入 createUIViewLRU");
  assert.match(appSource, /invoke\("ViewAttach"/, "app.js 必须接线 Bridge.ViewAttach");
  assert.match(appSource, /invoke\("CursorAck"/, "app.js 必须接线 Bridge.CursorAck");
  assert.match(appSource, /invoke\("ViewDetach"/, "app.js 必须接线 Bridge.ViewDetach");
  assert.match(appSource, /uiViewLRU\.dispose\(\)/, "pagehide 必须调用 uiViewLRU.dispose() 清理定时器");
});
