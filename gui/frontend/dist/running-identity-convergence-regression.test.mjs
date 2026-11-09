// WP-2 前端收敛红测（fact: docs/2026-11-07-split-only-transport/workpackages/WP-2-frontend-convergence.md §6）：
//   1. 运行中事件丢失（message.added 缺席）只画一行；
//   2. liveTurn 卡死不阻塞回收（回合终态即放行）；
//   3. 权威 client_msg_ids 命中即身份认领，不依赖正文；
//   4. 重放不重置认领（同回合重发 turn.started 不得清掉 durable 身份/基线）；
//   5. 空白差异不得靠逐字节判据把流式回显重复画出（textUserMatch 逐字节病灶回归钉）。
import assert from "node:assert/strict";
import test from "node:test";

import { createGUIClient } from "./client-state.js";

const SESSION = "session-convergence";

function liveSnapshot(revision, { conversation = [], running = false } = {}) {
  return {
    protocol_version: 1,
    revision,
    session: { id: SESSION },
    conversation,
    chat: { running },
    runtime: {}
  };
}

function normalizedUserRowCount(client, text) {
  const expected = String(text || "").replace(/\s+/g, " ").trim();
  return client.current().conversation.filter(message =>
    message?.role === "user" &&
    String(message?.content || "").replace(/\s+/g, " ").trim() === expected).length;
}

function event(deliverySeq, revision, kind, payload, requestID) {
  return {
    protocol_version: 1,
    delivery_seq: deliverySeq,
    revision,
    session_id: SESSION,
    request_id: requestID,
    kind,
    payload
  };
}

// 1. 运行中事件丢失只画一行：turn.started 到达并认领提交链，message.added(user)
//    整条丢失，权威用户行只随快照刷新到来（且不带 client_msg_ids）。运行中权威
//    刷新与回合终态后都必须只画一行。
test("运行中事件丢失:回合结束后用户输入只画一行", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return liveSnapshot(1);
      if (calls === 2) {
        return liveSnapshot(5, {
          running: true,
          conversation: [{ id: "m-auth", role: "user", content: "只应出现一次" }]
        });
      }
      return liveSnapshot(9, {
        conversation: [
          { id: "m-auth", role: "user", content: "只应出现一次" },
          { id: "m-reply", role: "assistant", content: "回答完成" }
        ]
      });
    },
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  assert.equal(client.beginSubmission("c-loss-1", "只应出现一次"), true);
  await client.handleEvent(event(1, 2, "turn.started",
    { turn_id: "turn-lost", input: "只应出现一次" }, "turn-lost"));
  // message.added(user) 被扣下：事件通道整条丢失。
  await client.handleEvent(event(2, 3, "chat.changed",
    { running: true, request_id: "turn-lost" }, "turn-lost"));
  await client.refresh();
  assert.equal(normalizedUserRowCount(client, "只应出现一次"), 1,
    "运行中权威刷新（乐观行 + 权威行仅差身份）只能画一行");

  await client.handleEvent(event(3, 6, "chat.changed", { running: false }, "turn-lost"));
  await client.refresh();
  assert.equal(normalizedUserRowCount(client, "只应出现一次"), 1,
    "回合终态后乐观行必须被收编，不得留在会话尾部");
});

// 2. liveTurn 卡死不阻塞回收：turn.started 缺席（assistant delta 自举）建立
//    input="" 的 liveTurn；它永远等不到逐字节正文确认，旧判据会让空闲回收
//    （陈旧回声回收）从此失效——晚来的同文 pending 回收不了就是未修复。
test("liveTurn 卡死不阻塞回收:assistant delta 自举 + 回合终态后可回收", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return liveSnapshot(1);
      return liveSnapshot(7, {
        conversation: [
          { id: "m-earlier", role: "user", content: "早先输入" },
          { id: "m-boot", role: "assistant", content: "自举流式" }
        ]
      });
    },
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  // 无 turn.started：delta 借 message.added 式自举建立 input="" 的 liveTurn。
  await client.handleEvent({
    ...event(1, 2, "message.delta", { message_id: "m-boot", delta: "自举流式" }, "turn-boot")
  });
  await client.handleEvent(event(2, 3, "turn.completed", { turn_id: "turn-boot" }, "turn-boot"));
  await client.refresh();

  assert.equal(normalizedUserRowCount(client, "自举流式"), 0, "权威快照里没有自举的临时回显行");
  assert.equal(client.current().conversation.filter(m => m.role === "user").length, 1,
    "权威用户行只画一次");

  // 空闲回收可执行：晚来的同文 pending 属于陈旧回声，终态钟响即撤台。
  client.beginSubmission("c-late-recycle", "早先输入");
  assert.equal(normalizedUserRowCount(client, "早先输入"), 1,
    "liveTurn 卡死（或终态后滞留）不得阻塞空闲回收");
  assert.deepEqual(client.current().chat.input_queue_items, []);
});

// 3. 身份认领：权威用户行带 client_msg_ids 时，pending 按身份收编（正文只差
//    空白也必须认领，不得依赖逐字节正文）。
test("身份认领:权威 client_msg_ids 命中即收编 pending（不依赖正文）", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return liveSnapshot(1);
      return liveSnapshot(4, {
        running: true,
        conversation: [
          { id: "m-i3", role: "user", content: "正文不重要  ", client_msg_ids: ["c-id-3"] },
          { id: "m-a3", role: "assistant", content: "回答" }
        ]
      });
    },
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  assert.equal(client.beginSubmission("c-id-3", "正文不重要"), true);
  await client.refresh();
  assert.equal(normalizedUserRowCount(client, "正文不重要"), 1,
    "client_msg_ids 命中即收编，乐观行不得与权威行同屏");
  assert.deepEqual(client.current().chat.input_queue_items, [],
    "被身份认领的 pending 不再出现在队列");
});

// 4. 重放不重置认领：重放窗口重发同回合的 turn.started（同一 delivery_seq，
//    applyEvent 会丢弃，但 rememberLiveTurnEvent 先于丢弃运行）不得重建
//    liveTurn——否则 durable 身份被清空、回合开始基线被换成"此刻全表"，
//    权威确认永远失败，重放后终态都会重复画行且回收失效。
test("重放不重置认领:同回合 turn.started 重发后权威确认照常生效", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return liveSnapshot(1);
      return liveSnapshot(9, {
        conversation: [
          { id: "m-rp", role: "user", content: "重复触发也只一次" },
          { id: "m-rp-a", role: "assistant", content: "回答完毕" }
        ]
      });
    },
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent(event(1, 2, "turn.started",
    { turn_id: "turn-rp", input: "重复触发也只一次" }, "turn-rp"));
  await client.handleEvent(event(2, 3, "message.added",
    { id: "m-rp", role: "user", content: "重复触发也只一次" }, "turn-rp"));
  await client.handleEvent(event(3, 4, "message.delta",
    { message_id: "m-rp-a", delta: "回答完毕" }, "turn-rp"));
  // 重放：同回合 turn.started 重发（delivery_seq 与首发相同，会被 seq 判重丢弃）。
  await client.handleEvent(event(1, 2, "turn.started",
    { turn_id: "turn-rp", input: "重复触发也只一次" }, "turn-rp"));
  await client.handleEvent(event(4, 5, "chat.changed", { running: false }, "turn-rp"));
  await client.refresh();

  assert.equal(normalizedUserRowCount(client, "重复触发也只一次"), 1,
    "重放不得重复画行：durable 身份未被重置即可被权威快照收编");

  client.beginSubmission("c-rp-late", "重复触发也只一次");
  assert.equal(normalizedUserRowCount(client, "重复触发也只一次"), 1,
    "liveTurn 未被重放卡死，空闲回收可执行");
});

// 5. 空白差异（textUserMatch 逐字节病灶回归钉）：turn.started.input 带尾随空
//    白、权威行是规范文本时，overlay 判定必须走空白规范化判据，不得再画一行。
test("空白差异:overlay 用户行判定经空白规范化,尾随空白不得重复画行", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return liveSnapshot(1);
      return liveSnapshot(5, {
        running: true,
        conversation: [{ id: "m-ws", role: "user", content: "句子带尾随空白" }]
      });
    },
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent(event(1, 2, "turn.started",
    { turn_id: "turn-ws", input: "句子带尾随空白 " }, "turn-ws"));
  await client.refresh();
  assert.equal(normalizedUserRowCount(client, "句子带尾随空白"), 1,
    "空白差异不得让 overlay 把同一句话画成两行");
});
