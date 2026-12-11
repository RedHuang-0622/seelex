import assert from "node:assert/strict";
import test from "node:test";

import { createGUIClient } from "./client-state.js";

const SESSION_ID = "session-pending-ack";
const REQUEST_ID = "chat-pending-ack-1";
const CLIENT_MSG_ID = "client-pending-ack-1";
const USER_TEXT = "底部不应再次出现这句话";

function snapshot(revision, { conversation = [], running = false } = {}) {
  return {
    protocol_version: 1,
    revision,
    session: { id: SESSION_ID },
    conversation,
    chat: { running },
    runtime: {}
  };
}

function event(deliverySeq, revision, kind, payload) {
  return {
    protocol_version: 1,
    delivery_seq: deliverySeq,
    revision,
    request_id: REQUEST_ID,
    kind,
    payload
  };
}

function userRows(client) {
  return client.current().conversation.filter(message => message.role === "user");
}

test("authoritative user message.added claims the optimistic submission when client ids are absent", async () => {
  const snapshots = [
    snapshot(1),
    snapshot(4, {
      conversation: [
        { id: "message-76", role: "user", content: USER_TEXT },
        { id: "message-77", role: "assistant", content: "回答完成" }
      ]
    })
  ];
  const client = createGUIClient({
    loadSnapshot: async () => snapshots.shift(),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  assert.equal(client.beginSubmission(CLIENT_MSG_ID, USER_TEXT), true);
  assert.equal(userRows(client).length, 1, "提交发出后先显示一条乐观用户行");

  await client.handleEvent(event(1, 2, "chat.changed", { running: true, request_id: REQUEST_ID }));
  await client.handleEvent(event(2, 3, "message.added", {
    id: "message-76",
    role: "user",
    content: USER_TEXT
  }));

  assert.equal(
    userRows(client).length,
    1,
    "同一会话、同一回合正文的权威用户行必须认领乐观提交，即使载荷漏了 client_msg_ids"
  );

  await client.handleEvent(event(3, 4, "message.added", {
    id: "message-77",
    role: "assistant",
    content: "回答完成"
  }));
  await client.refresh();

  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    [`user:${USER_TEXT}`, "assistant:回答完成"],
    "最终快照必须只保留一条权威用户行，不得把 pending 投影再次追加到回答底部"
  );
});

test("message.delta addressed to a user row never mutates user text", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => snapshot(1, {
      conversation: [
        { id: "message-76", role: "user", content: USER_TEXT },
        { id: "message-77", role: "assistant", content: "" }
      ],
      running: true
    }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent(event(1, 2, "message.delta", {
    message_id: "message-76",
    delta: "这段是助手正文，不是用户输入"
  }));

  assert.equal(
    client.current().conversation.find(message => message.id === "message-76")?.content,
    USER_TEXT,
    "delta 的身份指向用户行时必须拒写，不能污染用户气泡"
  );
  assert.equal(
    client.current().conversation.filter(message => message.content.includes("这段是助手正文")).length,
    0,
    "错误身份不能通过 live overlay 再造一条幽灵消息"
  );
});

test("authoritative user row does not claim by text when two same-text submissions are pending", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => snapshot(1, { running: true }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  assert.equal(client.beginSubmission(CLIENT_MSG_ID, USER_TEXT), true);
  assert.equal(client.beginSubmission("client-pending-ack-2", USER_TEXT), true);
  assert.equal(client.current().chat.optimistic_queue_items.length, 2, "同文两条提交各自留在队列");

  await client.handleEvent(event(1, 2, "message.added", {
    id: "message-a",
    role: "user",
    content: USER_TEXT
  }));

  assert.equal(
    client.current().chat.optimistic_queue_items.length,
    2,
    "同文多条时一对一边界不成立，权威行不得认领任何一条 pending"
  );
  assert.equal(userRows(client).length, 1, "权威用户行本身仍只显示一次");
});

test("an authoritative row with foreign client ids never claims by text either", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => snapshot(1, { running: true }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  assert.equal(client.beginSubmission(CLIENT_MSG_ID, USER_TEXT), true);

  await client.handleEvent(event(1, 2, "message.added", {
    id: "message-b",
    role: "user",
    content: USER_TEXT,
    client_msg_ids: ["client-other-turn"]
  }));

  assert.equal(
    client.current().chat.optimistic_queue_items.length,
    1,
    "载荷已带别的 client 身份时退回 ID 认领，正文不参与认领"
  );
});

// 乐观投影只允许出现在 **commit 回执窗口**（设计稿 §4.2：乐观投影收窄为
// 「commit 已发出、回执未到」）：窗口之前没有桥接行，回执一到窗口就关——之后
// 就绪队列由后端投影接管，前端不再自己画。
test("乐观投影只出现在 commit 回执窗口", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => ({
      ...snapshot(1),
      chat: { running: true, queued_count: 0, input_queue_items: [] }
    }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  assert.deepEqual(client.current().chat.optimistic_queue_items, [], "commit 还没发出时不得有乐观投影");

  // commit 已发出、回执未到：桥接行出现（它在就绪段里只读：无下标、无编辑动作）。
  client.beginQueueCommit(CLIENT_MSG_ID, "整批提交");
  assert.deepEqual(client.current().chat.optimistic_queue_items, [{
    client_msg_ids: [CLIENT_MSG_ID], content: "整批提交", optimistic: true
  }]);
  assert.equal(client.current().chat.queued_count, 0, "权威计数始终是后端的事实");

  // 回执到了：窗口关闭，桥接行撤掉。
  client.confirmQueueCommit(CLIENT_MSG_ID);
  assert.deepEqual(client.current().chat.optimistic_queue_items, [], "回执到了窗口就必须关");
  assert.deepEqual(client.current().chat.input_queue_items, [], "权威队列面不得被前端回写");
});

test("buffered deltas revealed to target a user row are dropped, not flushed into its text", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => snapshot(1, { running: true }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  // 缓冲窗口：delta 先于 added 到达时身份未知，只能缓冲；added 揭晓它是用户行。
  await client.handleEvent(event(1, 2, "message.delta", {
    message_id: "message-76",
    delta: "这段是助手正文，不是用户输入"
  }));
  await client.handleEvent(event(2, 3, "message.added", {
    id: "message-76",
    role: "user",
    content: USER_TEXT
  }));

  assert.equal(
    client.current().conversation.find(message => message.id === "message-76")?.content,
    USER_TEXT,
    "身份揭晓为用户行后，缓冲的 delta 必须整体丢弃而不写入正文"
  );
  assert.equal(
    client.current().conversation.filter(message => message.content.includes("这段是助手正文")).length,
    0,
    "丢弃的缓冲 delta 也不得借助 overlay 留下幽灵行"
  );
});
