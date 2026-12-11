import assert from "node:assert/strict";
import test from "node:test";

import { createGUIClient } from "./client-state.js";
import { renderConversationModel } from "./components.js";
import { applyEvent } from "./protocol.js";

function liveSnapshot(revision, { conversation = [], running = false } = {}) {
  return {
    protocol_version: 1,
    revision,
    session: { id: "session-live" },
    conversation,
    chat: { running },
    runtime: {}
  };
}

function toolHTML(name, input, output, status = "success") {
  const callID = `call-${name}`;
  return renderConversationModel([
    {
      id: `start-${name}`,
      role: "tool",
      tool: { id: callID, name, arguments: JSON.stringify(input) }
    },
    {
      id: `end-${name}`,
      role: "tool_result",
      tool: {
        id: callID,
        name,
        result: typeof output === "string" ? output : JSON.stringify(output),
        status
      }
    }
  ]).items.map(item => item.html).join("");
}

test("terminal chat.changed keeps streamed rows until a durable snapshot acknowledges them", async () => {
  const snapshots = [
    liveSnapshot(1),
    // The terminal notification can beat the final persistence commit. This
    // refresh is authoritative for "not running", but not yet authoritative
    // for the turn's rows.
    liveSnapshot(5)
  ];
  const client = createGUIClient({
    loadSnapshot: async () => snapshots.shift(),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-1",
    kind: "turn.started",
    payload: { turn_id: "turn-1", input: "不要吞掉这句话" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 2,
    revision: 3,
    request_id: "turn-1",
    kind: "item.delta",
    payload: { turn_id: "turn-1", delta: "也不要吞掉这段流式正文" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 3,
    revision: 4,
    request_id: "turn-1",
    kind: "chat.changed",
    payload: { running: false }
  });

  await client.refresh();

  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["user:不要吞掉这句话", "assistant:也不要吞掉这段流式正文"],
    "running=false only closes the live status; it must not erase rows before the durable snapshot contains them"
  );
});

test("message.delta paints the assistant body before a durable message.added arrives", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => liveSnapshot(1),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-stream",
    session_id: "session-live",
    kind: "turn.started",
    payload: { turn_id: "turn-stream", input: "请开始流式回答" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 2,
    revision: 3,
    request_id: "turn-stream",
    session_id: "session-live",
    kind: "message.delta",
    // The production Application projection publishes the real assistant
    // message id before message.added/snapshot has taught the renderer that id.
    payload: { message_id: "message-stream-1", delta: "第一段实时正文" }
  });

  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.id}:${message.content}`),
    [
      "user:turn:turn-stream:user:请开始流式回答",
      "assistant:message-stream-1:第一段实时正文"
    ],
    "message.delta must create a visible provisional assistant row; buffering it invisibly leaves only the Loading activity"
  );

  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 3,
    revision: 4,
    request_id: "turn-stream",
    session_id: "session-live",
    kind: "message.delta",
    payload: { message_id: "message-stream-1", delta: "，第二段" }
  });
  assert.equal(
    client.current().conversation.find(message => message.id === "message-stream-1")?.content,
    "第一段实时正文，第二段",
    "subsequent deltas with the same stable id must append to the visible provisional row"
  );
});

test("a refresh cannot consume an optimistic submission before authority acknowledges it", async () => {
  const client = createGUIClient({
    // The submission has been accepted, but the authoritative turn rows have
    // not reached this snapshot yet.
    loadSnapshot: async () => liveSnapshot(1),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  assert.equal(client.beginSubmission("client-refresh-1", "这条还在等待权威回执"), true);
  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["user:这条还在等待权威回执"]
  );

  // app.js refreshes immediately after SubmitToSessionWithReceipt returns.
  // That refresh must repaint the same optimistic fact, not consume it.
  await client.refresh();
  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["user:这条还在等待权威回执"],
    "the client's own optimistic projection is not backend authority"
  );
});

test("chat.changed running cannot swallow an optimistic idle submission", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => liveSnapshot(1),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  assert.equal(client.beginSubmission("client-running-1", "提交后不要消失"), true);

  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-running-1",
    kind: "chat.changed",
    payload: {
      running: true,
      request_id: "turn-running-1",
      queued_count: 0,
      input_queue_items: []
    }
  });

  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["user:提交后不要消失"],
    "a fresh idle submission becomes the active turn, not a queued item, until authority says otherwise"
  );
  assert.deepEqual(client.current().chat.input_queue_items, []);
});

test("turn.started replaces the optimistic user row when the accepted turn is the same submission", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => liveSnapshot(1),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  assert.equal(client.beginSubmission("client-turn-1", "只显示一次"), true);
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-accepted-1",
    kind: "turn.started",
    payload: { turn_id: "turn-accepted-1", input: "只显示一次" }
  });

  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["user:只显示一次"],
    "the accepted live turn and the optimistic submission are the same user fact"
  );
});

test("turn.started claims a queued submission when it is promoted to active", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => liveSnapshot(1, { running: true }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  assert.equal(client.beginSubmission("client-promoted-1", "轮到我了"), true);
  // 本地乐观投影只落在 optimistic_queue_items（commit 回执窗口）；权威面
  // chat.input_queue_items 由后端独占，前端不得回写。
  assert.equal(client.current().chat.optimistic_queue_items.length, 1);
  assert.deepEqual(client.current().chat.input_queue_items, [], "权威队列面此时为空");

  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-promoted-1",
    kind: "turn.started",
    payload: { turn_id: "turn-promoted-1", input: "轮到我了" }
  });

  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["user:轮到我了"],
    "the promoted queued input becomes the active live user row"
  );
  assert.deepEqual(
    client.current().chat.optimistic_queue_items,
    [],
    "the same local submission must not remain visible in the queue after promotion"
  );
  assert.deepEqual(
    client.current().chat.input_queue_items,
    [],
    "权威队列面不得被本地投影污染"
  );
});

test("a repeated prompt cannot be acknowledged by an older turn with the same text", async () => {
  const oldConversation = [
    { id: "user-old", role: "user", content: "继续" },
    { id: "assistant-old", role: "assistant", content: "好的，我会继续检查。" }
  ];
  const snapshots = [
    liveSnapshot(1, { conversation: oldConversation }),
    // The durable commit for the new turn has not landed yet. The only rows
    // carrying the same words belong to the previous turn.
    liveSnapshot(5, { conversation: oldConversation })
  ];
  const client = createGUIClient({
    loadSnapshot: async () => snapshots.shift(),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-new",
    kind: "turn.started",
    payload: { turn_id: "turn-new", input: "继续" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 2,
    revision: 3,
    request_id: "turn-new",
    kind: "item.delta",
    payload: { turn_id: "turn-new", delta: "好的" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 3,
    revision: 4,
    request_id: "turn-new",
    kind: "chat.changed",
    payload: { running: false, request_id: "turn-new" }
  });

  await client.refresh();

  assert.deepEqual(
    client.current().conversation.map(message => `${message.id}:${message.content}`),
    [
      "user-old:继续",
      "assistant-old:好的，我会继续检查。",
      "turn:turn-new:user:继续",
      "turn:turn-new:assistant:好的"
    ],
    "text from the previous turn is not an acknowledgement for the new turn"
  );
});

test("a live snapshot with a durable user row and empty assistant does not duplicate the user turn", async () => {
  const snapshots = [
    liveSnapshot(1),
    liveSnapshot(5, {
      running: true,
      conversation: [
        {
          id: "user-durable",
          role: "user",
          content: "不要重复我",
          client_msg_ids: ["client-live-1"]
        },
        { id: "assistant-placeholder", role: "assistant", content: "" }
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
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-live",
    kind: "turn.started",
    payload: { turn_id: "turn-live", input: "不要重复我" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 2,
    revision: 3,
    request_id: "turn-live",
    kind: "message.added",
    payload: {
      id: "user-durable",
      role: "user",
      content: "不要重复我",
      client_msg_ids: ["client-live-1"]
    }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 3,
    revision: 4,
    request_id: "turn-live",
    kind: "message.added",
    payload: { id: "assistant-placeholder", role: "assistant", content: "" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 4,
    revision: 5,
    request_id: "turn-live",
    kind: "item.delta",
    payload: { turn_id: "turn-live", delta: "正在回答" }
  });

  await client.refresh();

  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["user:不要重复我", "assistant:", "assistant:正在回答"],
    "the durable user row may appear anywhere; the live overlay must not append it again"
  );
});

test("a durable assistant identity wins even when final text differs from the streamed draft", async () => {
  const snapshots = [
    liveSnapshot(1),
    liveSnapshot(6, {
      running: false,
      conversation: [
        {
          id: "user-durable-2",
          role: "user",
          content: "回答后整理",
          client_msg_ids: ["client-final-1"]
        },
        {
          id: "assistant-durable-2",
          role: "assistant",
          content: "整理后的最终正文"
        }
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
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-final",
    kind: "turn.started",
    payload: { turn_id: "turn-final", input: "回答后整理" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 2,
    revision: 3,
    request_id: "turn-final",
    kind: "message.added",
    payload: {
      id: "user-durable-2",
      role: "user",
      content: "回答后整理",
      client_msg_ids: ["client-final-1"]
    }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 3,
    revision: 4,
    request_id: "turn-final",
    kind: "message.added",
    payload: { id: "assistant-durable-2", role: "assistant", content: "" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 4,
    revision: 5,
    request_id: "turn-final",
    kind: "item.delta",
    payload: { turn_id: "turn-final", delta: "流式草稿" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 5,
    revision: 6,
    request_id: "turn-final",
    kind: "chat.changed",
    payload: { running: false, request_id: "turn-final" }
  });

  await client.refresh();

  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["user:回答后整理", "assistant:整理后的最终正文"],
    "the durable assistant id is authoritative; streamed text is only a provisional preview"
  );
});

test("a promoted queued turn starts a new live pane without waiting for another turn.started", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => liveSnapshot(1, {
      running: true,
      conversation: [
        { id: "message-1", role: "user", content: "第一条" },
        { id: "message-2", role: "assistant", content: "第一条回答" }
      ]
    }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();

  // The previous live turn is still overlayed because its terminal notification
  // can beat the durable snapshot acknowledgement.
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-old",
    kind: "turn.started",
    session_id: "session-live",
    payload: { turn_id: "turn-old", input: "第一条" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 2,
    revision: 3,
    request_id: "turn-old",
    kind: "message.added",
    session_id: "session-live",
    payload: { id: "message-1", role: "user", content: "第一条" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 3,
    revision: 4,
    request_id: "turn-old",
    kind: "message.added",
    session_id: "session-live",
    payload: { id: "message-2", role: "assistant", content: "第一条回答" }
  });
  assert.deepEqual(
    client.current().conversation.map(message => `${message.id}:${message.role}:${message.content}`),
    ["message-1:user:第一条", "message-2:assistant:第一条回答"],
    "the old live pane must retire once its durable rows are acknowledged"
  );
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 4,
    revision: 5,
    request_id: "turn-old",
    kind: "chat.changed",
    session_id: "session-live",
    payload: { running: false, request_id: "turn-old" }
  });

  // Queue promotion is an Application-internal turn: it publishes the accepted
  // user row and body deltas, but no second raw turn.started frame.
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 5,
    revision: 6,
    request_id: "turn-queued",
    kind: "message.added",
    session_id: "session-live",
    payload: { id: "message-3", role: "user", content: "第二条" }
  });
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 6,
    revision: 7,
    request_id: "turn-queued",
    kind: "message.delta",
    session_id: "session-live",
    payload: { message_id: "message-4", delta: "第二条正在回答" }
  });

  assert.deepEqual(
    client.current().conversation.map(message => `${message.id}:${message.role}:${message.content}`),
    [
      "message-1:user:第一条",
      "message-2:assistant:第一条回答",
      "message-3:user:第二条",
      "message-4:assistant:第二条正在回答"
    ],
    "the promoted turn must replace the terminal live pane and paint its delta immediately"
  );
});

test("bash structured output is summarized without spilling its JSON envelope", () => {
  const html = toolHTML(
    "bash",
    { command: "python -m unittest discover -s tests -v" },
    {
      exit_code: 1,
      stderr: "one test failed",
      stdout: ""
    },
    "error"
  );

  assert.match(html, /data-tool-presenter="true"/);
  assert.match(html, /退出码[\s\S]*1|失败|命令/);
  assert.doesNotMatch(html, /&quot;exit_code&quot;/);
});

test("orphan tool output rows never render their payload as a conversation message", () => {
  for (const [role, kind] of [
    ["tool", "tool_output"],
    ["tool_result", "tool_output"],
    ["assistant", "tool_output"]
  ]) {
    const model = renderConversationModel([{
      id: `orphan-${role}`,
      role,
      kind,
      content: JSON.stringify({ env: "local", exit_code: 1, stderr: "boom" })
    }]);
    const html = model.items.map(item => item.html).join("");

    assert.doesNotMatch(
      html,
      /&quot;env&quot;|&quot;exit_code&quot;|&quot;stderr&quot;/,
      `${role}/${kind} without tool identity must not become a message body`
    );
    assert.match(html, /工具结果缺少关联身份/, `${role}/${kind} must explain the missing identity`);
  }
});

test("background job tools expose semantic state instead of raw result envelopes", () => {
  for (const [name, input, output] of [
    ["read_batch", { paths: ["README.md", "src/app.py"] }, {
      count: 2,
      status: "accepted",
      jobs: [
        { handle: "bt-1", path: "README.md", state: "running" },
        { handle: "bt-2", path: "src/app.py", state: "running" }
      ]
    }],
    ["bg_manage", { op: "fetch", handle: "bs-1" }, {
      count: 1,
      status: "finished",
      jobs: [{
        handle: "bs-1",
        kind: "subagent",
        state: "done",
        exit_code: 0,
        summary: "done · exit=0 · 12 行"
      }]
    }],
    ["fork_subagents", { subagents: [{ role: "root-cause" }] }, {
      count: 1,
      status: "accepted",
      jobs: [{
        handle: "bs-7",
        kind: "subagent",
        state: "running",
        summary: "只读侦察"
      }]
    }]
  ]) {
    const html = toolHTML(name, input, output);
    assert.match(html, /data-tool-presenter="true"/, `${name} needs a semantic presenter`);
    assert.match(html, /作业|任务|bt-1|bs-1|bs-7|running|done/, `${name} keeps the meaningful job identity`);
    assert.doesNotMatch(
      html,
      /&quot;status&quot;|&quot;jobs&quot;|&quot;handle&quot;|&quot;summary&quot;|&quot;paths&quot;|&quot;subagents&quot;/,
      `${name} must not spill input or result JSON into the collapsed conversation row`
    );
  }
});

test("board/runtime/task events cannot mutate the conversation slice", () => {
  const base = liveSnapshot(10, {
    conversation: [{ id: "message-1", role: "assistant", content: "keep me" }]
  });
  const foreign = { content: "board payload", role: "assistant", message: "foreign" };
  const events = [
    {
      protocol_version: 1,
      delivery_seq: 1,
      revision: 11,
      session_id: "session-live",
      kind: "board.changed",
      payload: {
        board: "task",
        session_id: "session-live",
        mutation: "reset",
        rows: [{ id: "task:1", title: "board only", ...foreign }]
      }
    },
    {
      protocol_version: 1,
      delivery_seq: 2,
      revision: 12,
      session_id: "session-live",
      kind: "runtime.changed",
      payload: { ...foreign, work_table: [] }
    },
    {
      protocol_version: 1,
      delivery_seq: 3,
      revision: 13,
      session_id: "session-live",
      kind: "task.changed",
      payload: {
        task_id: "task:1",
        task: { id: "task:1", title: "task only", ...foreign }
      }
    }
  ];

  let snapshot = base;
  for (let index = 0; index < events.length; index += 1) {
    const result = applyEvent(snapshot, events[index], index, 10);
    assert.equal(result.changed, events[index].kind);
    snapshot = result.snapshot;
    assert.deepEqual(snapshot.conversation, base.conversation,
      `${events[index].kind} must stay in its own projection`);
  }
});
