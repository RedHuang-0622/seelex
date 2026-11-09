import assert from "node:assert/strict";
import test from "node:test";

import { createGUIClient } from "./client-state.js";

function liveSnapshot(revision, { conversation = [], running = false } = {}) {
  return {
    protocol_version: 1,
    revision,
    session: { id: "session-dup" },
    conversation,
    chat: { running },
    runtime: {}
  };
}

const INPUT = "你好啊，你是谁";
const STREAMED = "我是运行在这个 Seele 代理环境里的 AI 助手。";
const FINAL = "我是运行在这个 Seele 代理环境里的 AI 助手。具体说几点。";

// 变体 1:身份无漂移——所有事件 request_id === turn_id。
async function runTurn({ drift }) {
  const finalSnapshot = liveSnapshot(9, {
    conversation: [
      { id: "message-4", role: "user", content: INPUT },
      { id: "message-5", role: "assistant", content: FINAL }
    ],
    running: false
  });
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => (++calls === 1 ? liveSnapshot(1) : finalSnapshot),
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onError: error => { throw error; }
  });
  await client.refresh();
  const rid = drift ? "req-promotion-9" : "turn-2";
  await client.handleEvent({ protocol_version: 1, delivery_seq: 1, revision: 2,
    request_id: "turn-2", session_id: "session-dup",
    kind: "turn.started", payload: { turn_id: "turn-2", input: INPUT } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 2, revision: 3,
    request_id: "turn-2", session_id: "session-dup",
    kind: "message.delta", payload: { message_id: "turn:turn-2:assistant", delta: STREAMED } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 3, revision: 4,
    request_id: rid, session_id: "session-dup",
    kind: "message.added", payload: { id: "message-4", role: "user", content: INPUT } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 4, revision: 5,
    request_id: rid, session_id: "session-dup",
    kind: "message.added", payload: { id: "message-5", role: "assistant", content: FINAL } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 5, revision: 6,
    request_id: "turn-2", session_id: "session-dup",
    kind: "chat.changed", payload: { running: false } });
  // 终局权威快照(turn.completed → snapshot.changed → refresh)。
  client.setCurrentSnapshotForTest?.();
  await client.refresh();
  return client.current().conversation.map(m => `${m.role}:${m.id}:${m.content}`);
}

test("无漂移:回合完成后 assistant 只画一条", async () => {
  const rows = await runTurn({ drift: false });
  const assistantRows = rows.filter(r => r.startsWith("assistant:"));
  const userRows = rows.filter(r => r.startsWith("user:"));
  assert.equal(userRows.length, 1, `user 行数 ${userRows.length}: ${rows.join(" | ")}`);
  assert.equal(assistantRows.length, 1, `assistant 行数 ${assistantRows.length}: ${rows.join(" | ")}`);
});

test("request_id 漂移:回合完成后 user/assistant 各只画一条", async () => {
  const rows = await runTurn({ drift: true });
  const assistantRows = rows.filter(r => r.startsWith("assistant:"));
  const userRows = rows.filter(r => r.startsWith("user:"));
  assert.equal(userRows.length, 1, `user 行数 ${userRows.length}: ${rows.join(" | ")}`);
  assert.equal(assistantRows.length, 1, `assistant 行数 ${assistantRows.length}: ${rows.join(" | ")}`);
});

// 病灶 A:loading 时用户输入重复——raw 路径的持久用户行不带 client_msg_ids,
// pending 提交永远等不到认领,乐观行与持久行同屏。
test("loading 时未认领的 pending 不与持久用户行重复", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => liveSnapshot(3, {
      conversation: [{ id: "turn-s-1#input", role: "user", content: "帮我看看日志" }]
    }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();
  client.beginSubmission("client-1", "帮我看看日志");
  assert.equal(
    client.current().conversation.filter(m => m.role === "user" && m.content === "帮我看看日志").length,
    1, "提交后乐观行 + 持久行同 id 内容只应画一条"
  );
});

test("gap 重放中的权威用户行必须收编乐观提交", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => liveSnapshot(1),
    onSnapshot() {},
    onIncremental() {},
    replay: async () => ({
      covered: true,
      events: [
        {
          protocol_version: 1,
          delivery_seq: 2,
          revision: 2,
          request_id: "turn-replay-dup",
          session_id: "session-dup",
          kind: "turn.started",
          payload: { turn_id: "turn-replay-dup", input: "咋说" }
        },
        {
          protocol_version: 1,
          delivery_seq: 3,
          revision: 3,
          request_id: "turn-replay-dup",
          session_id: "session-dup",
          kind: "message.added",
          payload: { id: "user-replay-dup", role: "user", content: "咋说" }
        }
      ]
    }),
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    session_id: "session-dup",
    kind: "message.added",
    payload: { id: "user-earlier", role: "user", content: "早先输入" }
  });
  assert.equal(client.beginSubmission("client-replay-dup", "咋说"), true);

  // delivery_seq=3 出现缺口，宿主用 2..3 的重放窗口补齐。
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 3,
    revision: 4,
    request_id: "turn-replay-dup",
    session_id: "session-dup",
    kind: "message.added",
    payload: { id: "user-replay-dup", role: "user", content: "咋说" }
  });

  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["user:早先输入", "user:咋说"],
    "gap 重放必须走与实时事件相同的乐观提交收编出口，不能把 pending 与权威行同时保留"
  );
});

test("request_id 漂移时权威用户行收编 turn 临时行", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => liveSnapshot(1),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();
  assert.equal(client.beginSubmission("client-live-user", "只应显示一次"), true);

  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-live-user",
    session_id: "session-dup",
    kind: "turn.started",
    payload: { turn_id: "turn-live-user", input: "只应显示一次" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 2,
    revision: 3,
    request_id: "promoted-request-drifted",
    session_id: "session-dup",
    kind: "message.added",
    payload: { id: "message-67", role: "user", content: "只应显示一次" }
  });

  assert.deepEqual(
    client.current().conversation.filter(message => message.role === "user").map(message => `${message.id}:${message.content}`),
    ["message-67:只应显示一次"],
    "envelope request_id 漂移不得让 turn 临时用户行留在权威用户行旁边"
  );
});

// 病灶 B:输出完成时 assistant 重复——raw 路径(item.delta→turn.completed)没有
// message.added;持久正文与流式草稿存在空白差异时,逐字节 includes 判"未到位",
// overlay 把流式行再画一遍(截图里的双份回答)。
test("turn 完成后权威快照(空白规范差异)应收回流式行", async () => {
  const STREAMED = "我是运行在这个 Seele 代理环境里的 AI 助手。\n\n具体说几点:";
  const DURABLE = "我是运行在这个 Seele 代理环境里的 AI 助手。\n具体说几点:";
  let call = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      call += 1;
      return call === 1
        ? liveSnapshot(1)
        : liveSnapshot(9, {
            conversation: [
              { id: "turn-s-1#input", role: "user", content: "你好啊,你是谁" },
              { id: "turn-s-1#reply", role: "assistant", content: DURABLE }
            ],
            running: false
          });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({ protocol_version: 1, delivery_seq: 1, revision: 2,
    request_id: "turn-s-1", session_id: "session-dup",
    kind: "turn.started", payload: { turn_id: "turn-s-1", input: "你好啊,你是谁" } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 2, revision: 3,
    request_id: "turn-s-1", session_id: "session-dup",
    kind: "item.delta", payload: { turn_id: "turn-s-1", delta: STREAMED } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 3, revision: 4,
    request_id: "turn-s-1", session_id: "session-dup",
    kind: "turn.completed", payload: { turn_id: "turn-s-1" } });
  await client.refresh();

  const assistantRows = client.current().conversation.filter(m => m.role === "assistant");
  assert.equal(assistantRows.length, 1,
    `assistant 行数 ${assistantRows.length}: ${client.current().conversation.map(m => m.id).join(" | ")}`);
  assert.match(assistantRows[0]?.content || "", /具体说几点/);
});

// 板级事实旁路:board.event 不进会话管线(水位/overlay 不动),交给 onBoardEvent。
test("board.event 走旁路并交给 onBoardEvent", async () => {
  const boardEvents = [];
  const client = createGUIClient({
    loadSnapshot: async () => liveSnapshot(1, {
      conversation: [{ id: "message-1", role: "user", content: "已有内容" }]
    }),
    onSnapshot() {},
    onIncremental() {},
    onBoardEvent: payload => boardEvents.push(payload),
    onError: error => { throw error; }
  });
  await client.refresh();
  const before = JSON.stringify(client.current().conversation);
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, seq: 7,
    kind: "board.event", session_id: "s-deleted",
    payload: { kind: "deleted", session_id: "s-deleted" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 2, seq: 8,
    kind: "board.event", session_id: "s-deleted",
    payload: JSON.stringify({ kind: "deleted", session_id: "s-deleted" })
  });
  assert.deepEqual(boardEvents, [
    { kind: "deleted", session_id: "s-deleted" },
    { kind: "deleted", session_id: "s-deleted" }
  ], "board.event 的载荷要交给 onBoardEvent（字符串与对象两种到达形状都收）");
  assert.equal(JSON.stringify(client.current().conversation), before,
    "板级事件不得改动会话投影");
  assert.equal(client.appliedSeq(), 0, "板级 seq 是 @board 流坐标，不得推进会话回执水位");
});
