import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const protocolSource = await readFile(new URL("./protocol.js", import.meta.url), "utf8");
const protocolURL = `data:text/javascript;base64,${Buffer.from(protocolSource).toString("base64")}`;
const shapeSource = await readFile(new URL("./snapshot-shape.js", import.meta.url), "utf8");
const shapeURL = `data:text/javascript;base64,${Buffer.from(shapeSource).toString("base64")}`;
const clientSource = (await readFile(new URL("./client-state.js", import.meta.url), "utf8"))
  .replace('"./protocol.js"', `"${protocolURL}"`)
  .replace('"./snapshot-shape.js"', `"${shapeURL}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`);
const {
  catalogForRender,
  createGUIClient,
  computeMessageWindow,
  normalizeHistoryWindow,
  prependHistorySnapshot
} = await import(`data:text/javascript;base64,${Buffer.from(clientSource).toString("base64")}`);
// ── 会话目录的"暂时不可用"纪律（2026-12-04）───────────────────────────────
// 现场：Session Attach 超时 15s 时，会话列表先消失再恢复。判据落在
// catalogForRender：空数组只有在载荷**权威**时才允许清空列表。
test("空目录 + 退化载荷：沿用上一次的会话列表（不因 attach 超时清空）", () => {
  const previous = [{ id: "session-a" }, { id: "session-b" }];
  assert.deepEqual(
    catalogForRender({ previous, incoming: [], degraded: true }),
    previous,
    "宿主唤醒窗口里的空壳载荷不是'会话都没了'的证据"
  );
});

test("空目录 + 权威载荷：确实采纳空（删光了要从列表里消失）", () => {
  const previous = [{ id: "session-a" }];
  assert.deepEqual(catalogForRender({ previous, incoming: [], degraded: false }), []);
});

test("非空目录一律采纳；非数组一律沿用旧值", () => {
  const previous = [{ id: "session-a" }];
  const next = [{ id: "session-b" }, { id: "session-c" }];
  assert.deepEqual(catalogForRender({ previous, incoming: next, degraded: true }), next);
  assert.deepEqual(catalogForRender({ previous, incoming: undefined }), previous);
  assert.deepEqual(catalogForRender({ previous: undefined, incoming: [{ id: "x" }] }), [{ id: "x" }]);
  assert.deepEqual(catalogForRender({}), []);
});

function makeSnapshot(revision = 1, content = "A") {
  return {
    protocol_version: 1,
    revision,
    session: { id: "session-a" },
    conversation: [{ id: "assistant-1", role: "assistant", content }],
    chat: { running: true, request_id: "chat-1" },
    runtime: {}
  };
}

test("accepts a new session whose local revision restarts at zero", async () => {
  const snapshots = [
    { ...makeSnapshot(12, "old"), session: { id: "session-old" } },
    { ...makeSnapshot(0, "new"), session: { id: "session-new" }, conversation: [], chat: { running: false } }
  ];
  const rendered = [];
  const client = createGUIClient({
    loadSnapshot: async () => snapshots.shift(),
    onSnapshot: snapshot => rendered.push(snapshot.session.id),
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.refresh();

  assert.deepEqual(rendered, ["session-old", "session-new"],
    "revision 是会话局部版本；新会话从 0 开始时不能被旧会话的高 revision 当成陈旧快照丢掉");
  assert.equal(client.current().session.id, "session-new");
});

test("整份快照里的薄审批卡不得抹掉同 id 已经拿到的提案（换卡/切会话不继承）", async () => {
  const card = {
    id: "approval-1",
    kind: "approval",
    title: "操作审批",
    question: "允许执行 session_spawn？",
    options: [{ id: "allow", label: "允许执行" }, { id: "deny", label: "拒绝" }],
    proposal: { intent: "派一个子代理", reversibility: "unknown" }
  };
  const snapshots = [
    // 第一帧：增量交互（线上视图）已经带过十字段提案与标题。
    { ...makeSnapshot(1, "A"), interaction: card },
    // 第二帧：整份刷新回来的是同一张卡的薄投影（没有 proposal / title / kind）。
    {
      ...makeSnapshot(2, "A"),
      interaction: {
        id: "approval-1",
        session_id: "session-a",
        question: "允许执行 session_spawn？",
        options: [{ id: "allow", label: "允许执行" }, { id: "deny", label: "拒绝" }]
      }
    },
    // 第三帧：卡结案 —— null 就是没有卡，不能把上一张卡留下来。
    { ...makeSnapshot(3, "A"), interaction: null }
  ];
  const seen = [];
  const client = createGUIClient({
    loadSnapshot: async () => snapshots.shift(),
    onSnapshot: snapshot => seen.push(snapshot.interaction),
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.refresh();
  await client.refresh();

  assert.deepEqual(seen[1].proposal, { intent: "派一个子代理", reversibility: "unknown" },
    "同 id 的薄投影不得把已经拿到的提案抹掉（卡片会变成「本卡没有提案」）");
  assert.equal(seen[1].title, "操作审批", "标题同理：不得退回默认的「需要确认」");
  assert.equal(seen[1].session_id, "session-a", "薄投影带来的新事实仍然生效（互补，不是旧值一律优先）");
  assert.equal(seen[2], null, "结案就是结案：不得把上一张卡留下来");
});

test("会话切换不继承上一会话的审批卡提案", async () => {
  const snapshots = [
    {
      ...makeSnapshot(4, "A"),
      session: { id: "session-a" },
      interaction: { id: "approval-1", title: "操作审批", proposal: { intent: "上一会话的提案" } }
    },
    {
      ...makeSnapshot(5, "B"),
      session: { id: "session-b" },
      interaction: { id: "approval-1", question: "同一张卡的薄投影" }
    }
  ];
  const seen = [];
  const client = createGUIClient({
    loadSnapshot: async () => snapshots.shift(),
    onSnapshot: snapshot => seen.push(snapshot.interaction),
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.refresh();

  assert.equal(seen[1].proposal, undefined, "跨会话不合并：上一会话的证据不得带到新会话的卡上");
  assert.equal(seen[1].title, undefined);
});

test("uses event deltas without reloading snapshots", async () => {
  let loads = 0;
  const incrementals = [];
  const client = createGUIClient({
    loadSnapshot: async () => { loads += 1; return makeSnapshot(); },
    onSnapshot() {},
    onIncremental: (snapshot, kind) => incrementals.push([snapshot.conversation[0].content, kind]),
    onError: error => { throw error; }
  });

  await client.refresh({ scroll: "bottom" });
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 2, request_id: "chat-1", kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "B" }
  });

  assert.equal(loads, 1);
  assert.deepEqual(incrementals, [["AB", "message.delta"]]);
});

test("keeps the live user turn and assistant reply across an authoritative refresh", async () => {
  const snapshots = [
    {
      protocol_version: 1,
      revision: 1,
      session: { id: "session-live" },
      conversation: [],
      chat: { running: false },
      runtime: {}
    },
    {
      protocol_version: 1,
      revision: 4,
      session: { id: "session-live" },
      // sessiond 的持久行要等回合收尾才出现：中途权威刷新看到的是空会话，
      // 但事件流已经收到了问题和流式正文。它们不能被这次刷新冲掉。
      conversation: [],
      chat: { running: true, request_id: "turn-1" },
      runtime: {}
    },
    {
      protocol_version: 1,
      revision: 5,
      session: { id: "session-live" },
      conversation: [
        { id: "user-durable", role: "user", content: "第一问" },
        { id: "assistant-durable", role: "assistant", content: "第一答" }
      ],
      chat: { running: false },
      runtime: {}
    }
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
    seq: 1,
    delivery_seq: 1,
    revision: 2,
    request_id: "turn-1",
    kind: "turn.started",
    payload: { turn_id: "turn-1", input: "第一问" }
  });
  await client.handleEvent({
    protocol_version: 1,
    seq: 2,
    delivery_seq: 2,
    revision: 3,
    request_id: "turn-1",
    kind: "item.delta",
    payload: { turn_id: "turn-1", delta: "第一答" }
  });

  await client.refresh();
  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["user:第一问", "assistant:第一答"],
    "中途刷新只能替换历史基线，不能把本轮用户行和正在增长的助手行冲掉"
  );

  await client.refresh();
  assert.deepEqual(
    client.current().conversation.map(message => message.id),
    ["user-durable", "assistant-durable"],
    "回合结束后应丢弃乐观行，完全使用 sessiond 的持久事实"
  );
});

test("idle submission paints immediately and authoritative message.added replaces the temporary row", async () => {
  const rendered = [];
  const client = createGUIClient({
    loadSnapshot: async () => ({
      protocol_version: 1, revision: 1, session: { id: "session-submit" },
      conversation: [], chat: { running: false }, runtime: {}
    }),
    onSnapshot() {},
    onIncremental: (snapshot, kind) => rendered.push({ snapshot, kind }),
    onError: error => { throw error; }
  });
  await client.refresh();

  assert.equal(client.beginSubmission("client-idle-1", "hello"), true);
  assert.deepEqual(client.current().conversation.map(message => ({
    id: message.id, content: message.content, client_msg_ids: message.client_msg_ids
  })), [{
    id: "client:client-idle-1", content: "hello", client_msg_ids: ["client-idle-1"]
  }]);
  assert.equal(rendered.at(-1).kind, "submission.pending");

  await client.handleEvent({
    protocol_version: 1, seq: 2, delivery_seq: 1, revision: 2, request_id: "turn-1",
    kind: "message.added",
    payload: {
      id: "user-authoritative-1", role: "user", content: "hello",
      client_msg_ids: ["client-idle-1"]
    }
  });
  assert.deepEqual(client.current().conversation.map(message => message.id), ["user-authoritative-1"]);
});

test("running submission appears in the queue immediately and authority clears the optimistic marker", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => ({
      ...makeSnapshot(1, "streaming"),
      chat: { running: true, request_id: "chat-1", queued_count: 0, input_queue_items: [] }
    }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();

  client.beginSubmission("client-queued-1", "next");
  // 乐观队列条只落在**本地字段** optimistic_queue_items 上：权威队列面（input_queue_items /
  // queued_count）是后端事实，前端不得回写（设计稿缺陷 D2）。
  assert.deepEqual(client.current().chat.optimistic_queue_items, [{
    client_msg_ids: ["client-queued-1"], content: "next", optimistic: true
  }]);
  assert.deepEqual(client.current().chat.input_queue_items, [], "权威队列不得被本地投影覆盖");
  assert.equal(client.current().chat.queued_count, 0, "权威计数不得被本地长度改写");

  await client.handleEvent({
    protocol_version: 1, seq: 2, delivery_seq: 1, revision: 2,
    kind: "chat.changed",
    payload: {
      running: true, request_id: "chat-1", queued_count: 1,
      input_queue: ["next"],
      input_queue_items: [{ client_msg_ids: ["client-queued-1"], content: "next" }]
    }
  });
  assert.deepEqual(client.current().chat.input_queue_items, [{
    client_msg_ids: ["client-queued-1"], content: "next"
  }]);
  assert.equal(client.current().chat.input_queue_items[0].optimistic, undefined);
  assert.deepEqual(client.current().chat.optimistic_queue_items, [], "权威认领后乐观条必须撤掉");
});

test("failed submission withdraws only its optimistic row", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => ({
      ...makeSnapshot(1, "streaming"),
      chat: { running: true, request_id: "chat-1", queued_count: 0, input_queue_items: [] }
    }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();

  client.beginSubmission("client-failed-1", "retry me");
  client.cancelSubmission("client-failed-1");
  assert.deepEqual(client.current().chat.optimistic_queue_items, []);
  assert.deepEqual(client.current().chat.input_queue_items, []);
  assert.equal(client.current().chat.queued_count, 0);
});

// 缺陷 D2（设计稿 §3.2）：前端此前把 chat.input_queue_items / chat.queued_count 回写成
// 「权威队列 + 乐观队列」的拼接结果，徽标数字因此不是后端事实。两段队列落地后权威面
// 只能由后端写：前端有多少乐观行都不得改动它。
test("权威 queued_count 与 input_queue_items 不得被前端改写", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => ({
      ...makeSnapshot(1, "streaming"),
      chat: {
        running: true,
        request_id: "chat-1",
        queued_count: 3,
        input_queue: ["a", "b", "c"],
        input_queue_items: [
          { client_msg_ids: ["srv-1"], content: "a" },
          { client_msg_ids: ["srv-2"], content: "b" },
          { client_msg_ids: ["srv-3"], content: "c" }
        ]
      }
    }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();

  client.beginSubmission("client-local-1", "本地乐观行");
  client.beginSubmission("client-local-2", "本地乐观行二");

  assert.equal(client.current().chat.queued_count, 3, "权威计数不得被本地长度改写");
  assert.equal(client.current().chat.input_queue_items.length, 3, "权威队列不得被前端拼接");
  assert.deepEqual(client.current().chat.input_queue, ["a", "b", "c"], "权威字符串队列也不得被改写");
  assert.equal(client.current().chat.optimistic_queue_items.length, 2, "乐观行只落在本地字段上");
});

test("提交回执的 queued 是唯一权威：本地快照误判空闲时也立刻改走队列", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => ({
      ...makeSnapshot(1, "streaming"),
      chat: { running: false, queued_count: 0, input_queue_items: [] }
    }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();

  // 本地快照还停在空闲：先按"空闲提交"乐观画进对话。
  client.beginSubmission("client-auth-1", "next");
  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["assistant:streaming", "user:next"]
  );

  // 宿主回执说"已排队"：同一批投影里立刻搬到队列条，不等下一条聊天事件。
  client.confirmSubmission("client-auth-1", { queued: true });
  assert.deepEqual(
    client.current().conversation.map(message => `${message.role}:${message.content}`),
    ["assistant:streaming"],
    "回执判定排队后，对话里不得留下乐观用户行"
  );
  assert.deepEqual(client.current().chat.optimistic_queue_items, [{
    client_msg_ids: ["client-auth-1"], content: "next", optimistic: true
  }]);
  assert.deepEqual(client.current().chat.input_queue_items, []);
  assert.equal(client.current().chat.queued_count, 0, "权威计数不得被前端改写");
});

test("权威队列项认领后不重复：队列条只留权威那一行", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => makeSnapshot(1, "streaming"),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();

  client.beginSubmission("client-dup-1", "next");
  client.confirmSubmission("client-dup-1", { queued: true });
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 2,
    kind: "chat.changed",
    payload: {
      running: true, request_id: "chat-1", queued_count: 1,
      input_queue: ["next"],
      input_queue_items: [{ client_msg_ids: ["client-dup-1"], content: "next" }]
    }
  });
  assert.deepEqual(client.current().chat.input_queue_items, [{
    client_msg_ids: ["client-dup-1"], content: "next"
  }]);
  assert.deepEqual(client.current().chat.optimistic_queue_items, [], "权威认领后不得留乐观条");
});

test("提升窗口内排队项不消失：队列清空到合并用户行之间保持可见", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => makeSnapshot(1, "streaming"),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();

  client.beginSubmission("client-gap-1", "A");
  client.confirmSubmission("client-gap-1", { queued: true });
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 2,
    kind: "chat.changed",
    payload: {
      running: true, request_id: "chat-1", queued_count: 1,
      input_queue: ["A"],
      input_queue_items: [{ client_msg_ids: ["client-gap-1"], content: "A" }]
    }
  });

  // 回合收尾：队列先被清空、合并用户行还没到——此刻输入不得凭空消失。
  await client.handleEvent({
    protocol_version: 1, seq: 2, delivery_seq: 2, revision: 3,
    kind: "chat.changed",
    payload: {
      running: false, request_id: "chat-2", queued_count: 0,
      input_queue: [], input_queue_items: []
    }
  });
  assert.deepEqual(
    client.current().chat.optimistic_queue_items.map(item => item.content),
    ["A"],
    "清队列与合并用户行之间必须保持可见（否则就是吞输入）"
  );
  assert.deepEqual(client.current().chat.input_queue_items, [], "权威队列面不得被前端回写");

  // 合并用户行到达（多条排队项合并、client_msg_ids 全量保留）：交接成一条消息。
  await client.handleEvent({
    protocol_version: 1, seq: 3, delivery_seq: 3, revision: 4,
    request_id: "chat-2",
    kind: "message.added",
    payload: {
      id: "user-merged",
      role: "user",
      content: "A\n---\nB",
      client_msg_ids: ["client-gap-1", "client-gap-2"]
    }
  });
  assert.equal(client.current().chat.optimistic_queue_items.length, 0);
  assert.equal(client.current().chat.input_queue_items.length, 0);
  const userRows = client.current().conversation.filter(message => message.role === "user");
  assert.equal(userRows.length, 1, "合并只产生一条用户行");
  assert.equal(userRows[0].content, "A\n---\nB");
});

test("权威快照里既无队列项也无用户行时回收确认过的排队项（急停/清队列不残留）", async () => {
  const snapshots = [
    makeSnapshot(1, "streaming"),
    { ...makeSnapshot(5, "streaming"), chat: { running: false, request_id: "" } }
  ];
  const client = createGUIClient({
    loadSnapshot: async () => snapshots.shift() || { ...makeSnapshot(5, "streaming"), chat: { running: false } },
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();
  client.beginSubmission("client-drop-1", "gone");
  client.confirmSubmission("client-drop-1", { queued: true });
  assert.equal(client.current().chat.optimistic_queue_items.length, 1);

  await client.refresh();
  assert.equal(
    client.current().chat.optimistic_queue_items.length, 0,
    "权威快照证明这条排队项已不存在（急停两次/清队列）时必须回收，留成幽灵行就是反方向的错"
  );
});

test("reloads a snapshot when an event sequence has a gap", async () => {
  let loads = 0;
  const snapshots = [];
  const client = createGUIClient({
    loadSnapshot: async () => { loads += 1; return makeSnapshot(loads, `S${loads}`); },
    onSnapshot: snapshot => snapshots.push(snapshot.conversation[0].content),
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({ protocol_version: 1, seq: 3, delivery_seq: 3, revision: 3, kind: "message.delta" });

  assert.equal(loads, 2);
  assert.deepEqual(snapshots, ["S1", "S2"]);
});

test("replays a delivery_seq gap from the host instead of reloading the snapshot", async () => {
  let loads = 0;
  const applied = [];
  const acked = [];
  const client = createGUIClient({
    loadSnapshot: async () => { loads += 1; return makeSnapshot(); },
    onSnapshot() {},
    onIncremental: (snapshot, kind) => applied.push(kind),
    onApplied: seq => acked.push(seq),
    // 宿主的重放窗口覆盖 2..3：即 Bridge.ReplayEvents 的返回形状。revision 必须
    // 高于快照 floor（1），否则会被协议层判为"已由权威快照表示"而丢弃。
    replay: async since => ({
      covered: true,
      events: [
        { protocol_version: 1, seq: 2, delivery_seq: 2, revision: 3, kind: "message.delta",
          payload: { message_id: "assistant-1", delta: "B" } },
        { protocol_version: 1, seq: 3, delivery_seq: 3, revision: 4, kind: "message.delta",
          payload: { message_id: "assistant-1", delta: "C" } }
      ]
    }),
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 2, kind: "message.added",
    payload: { id: "user-1", role: "user", content: "hi" }
  });
  await client.handleEvent({
    protocol_version: 1, seq: 3, delivery_seq: 3, revision: 4, kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "C" }
  });

  assert.equal(loads, 1, "缺口能增量补取时不得整份重拉快照");
  assert.deepEqual(applied, ["message.added", "message.delta", "message.delta"]);
  assert.deepEqual(client.current().conversation.map(message => `${message.id}:${message.content}`),
    ["assistant-1:ABC", "user-1:hi"]);
  assert.deepEqual(acked, [1, 3]);
});

test("reloads the snapshot when the host replay cannot cover the gap", async () => {
  let loads = 0;
  let replayedSince = null;
  const client = createGUIClient({
    loadSnapshot: async () => { loads += 1; return makeSnapshot(loads, `S${loads}`); },
    onSnapshot() {},
    onIncremental() {},
    replay: async since => { replayedSince = since; return { covered: false, events: [] }; },
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 1, kind: "message.added",
    payload: { id: "user-1", role: "user", content: "hi" }
  });
  await client.handleEvent({
    protocol_version: 1, seq: 4, delivery_seq: 4, revision: 4, kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "Z" }
  });

  assert.equal(replayedSince, 1, "补取必须从缺口起点请求");
  assert.equal(loads, 2, "窗口覆盖不了时退回权威快照");
  assert.equal(client.appliedSeq(), 4, "重拉后水位落到 gapSeq，避免对补不回来的区间反复触发");
});

test("keeps applying events after one apply fails", async () => {
  let loads = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      loads += 1;
      if (loads === 1) return makeSnapshot();
      throw new Error("bridge busy");
    },
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 1, kind: "message.added",
    payload: { id: "user-1", role: "user", content: "hi" }
  });
  // 缺口触发重拉，重拉抛错并被 onError 再抛：这一次应用以失败结束。
  await assert.rejects(client.handleEvent({
    protocol_version: 1, seq: 3, delivery_seq: 3, revision: 3, kind: "message.added",
    payload: { id: "user-2", role: "user", content: "again" }
  }));
  // 链不能被一次失败永久卡住：后续事件仍要落地。
  await client.handleEvent({
    protocol_version: 1, seq: 4, delivery_seq: 4, revision: 4, kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "B" }
  });

  assert.equal(client.current().conversation[0].content, "AB");
  assert.equal(client.appliedSeq(), 4);
});

test("ignores stale ready snapshots", () => {
  const rendered = [];
  const client = createGUIClient({
    loadSnapshot: async () => makeSnapshot(),
    onSnapshot: snapshot => rendered.push(snapshot.revision),
    onIncremental() {},
    onError: error => { throw error; }
  });

  assert.equal(client.acceptSnapshot(makeSnapshot(4), "bottom"), true);
  assert.equal(client.acceptSnapshot(makeSnapshot(3), "bottom"), false);
  assert.deepEqual(rendered, [4]);
});

test("does not replay a delta already included in a loaded snapshot", async () => {
  const incrementals = [];
  const client = createGUIClient({
    loadSnapshot: async () => makeSnapshot(4, "AB"),
    onSnapshot() {},
    onIncremental: (_snapshot, kind) => incrementals.push(kind),
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 4, request_id: "chat-1", kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "B" }
  });

  assert.equal(client.current().conversation[0].content, "AB");
  assert.deepEqual(incrementals, []);
});

test("switch resync: acceptSnapshot resets the baseline and view increments keep applying", async () => {
  const incrementals = [];
  const snapshots = [];
  let loads = 0;
  const client = createGUIClient({
    loadSnapshot: async () => { loads += 1; return makeSnapshot(1, "A"); },
    onSnapshot: snapshot => snapshots.push(snapshot.session?.id),
    onIncremental: (snapshot, kind) => incrementals.push([snapshot.session?.id, kind]),
    onError: error => { throw error; }
  });

  await client.refresh({ scroll: "bottom" });

  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 2, session_id: "session-a",
    kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "B" }
  });
  assert.deepEqual(incrementals, [["session-a", "message.delta"]]);

  // 切换到会话 B：权威基线重置（acceptSnapshot）。
  const baselineB = {
    protocol_version: 1, revision: 10,
    session: { id: "session-b" },
    conversation: [{ id: "b-1", role: "assistant", content: "hi from B" }],
    chat: { running: true, request_id: "chat-b" },
    runtime: {}
  };
  client.acceptSnapshot(baselineB, "bottom");
  assert.equal(client.current().session.id, "session-b");

  // 基线之后视图会话的增量继续生效，且不额外触发快照重载。
  await client.handleEvent({
    protocol_version: 1, seq: 12, delivery_seq: 2, revision: 12, session_id: "session-b",
    kind: "message.delta",
    payload: { message_id: "b-1", delta: "!" }
  });
  assert.equal(client.current().conversation[0].content, "hi from B!");
  assert.deepEqual(incrementals.at(-1), ["session-b", "message.delta"]);
  assert.equal(loads, 1, "切换后的增量不得回落到快照重载");

  // 旧会话 A 的迟到事件不会出现在这里：会话归属由 application 在投递端
  // 过滤，前端不判定 session_id（正向防线见 gui/bridge_session_test.go）。
});

// 同 id 重订阅（桥接层重建订阅、视图会话没变）：新订阅的 delivery_seq 从 1 重计，
// 因此权威基线必须走 acceptBaseline 复位已应用水位；只按"会话 id 变没变"判断会漏掉
// 这一种，症状是新订阅 1..N 全被当"重复"吞掉、视图停在基线、且回执把旧高水位报给
// 宿主，宿主据此停止补投（永久静默）。
test("same-id resubscription: the ready baseline resets the applied watermark", async () => {
  const incrementals = [];
  let loads = 0;
  const client = createGUIClient({
    loadSnapshot: async () => { loads += 1; return makeSnapshot(1, "A"); },
    onSnapshot() {},
    onIncremental: (_snapshot, kind) => incrementals.push(kind),
    onError: error => { throw error; }
  });

  await client.refresh({ scroll: "bottom" });
  // 旧订阅已经应用到 5。
  await client.handleEvent({
    protocol_version: 1, seq: 5, delivery_seq: 5, revision: 2, session_id: "session-a",
    kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "B" }
  });
  assert.equal(client.appliedSeq(), 5);
  assert.deepEqual(incrementals, ["message.delta"]);

  // 宿主重建订阅（会话 id 不变），发出换代基线。
  assert.equal(client.acceptBaseline(makeSnapshot(6, "AB"), "bottom"), true);
  assert.equal(client.appliedSeq(), 0, "换代基线必须把已应用水位归零（新订阅从 1 重计）");

  // 新订阅 seq 从 1 开始：必须被应用，而不是被旧水位吞成"重复"。
  await client.handleEvent({
    protocol_version: 1, seq: 9, delivery_seq: 1, revision: 7, session_id: "session-a",
    kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "C" }
  });
  assert.equal(client.current().conversation[0].content, "ABC");
  assert.deepEqual(incrementals, ["message.delta", "message.delta"]);
  assert.equal(loads, 1, "订阅换代本身不该额外拉快照");
});

// G3 收口：桌面 Workbench 收到联合快照后保留进程段（目录 + 进程运行原件）；
// 会话粒度基线（capabilities.session_snapshot）与 session-only 的
// runtime.changed 不得让账户/插件/技能/模型等进程面板数据抖动。
test("keeps the desktop process segment across session-scoped baselines and events", async () => {
  const rendered = [];
  const incrementals = [];
  let loads = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      loads += 1;
      // 第一次拉取返回桌面联合 Workbench 快照（现状传输形状）。
      if (loads === 1) {
        return {
          protocol_version: 1,
          revision: 10,
          session: { id: "sess-a", name: "A" },
          sessions: [{ id: "sess-a", name: "A", updated_at: "2026-09-03T00:00:00Z", token_count: 0 }],
          conversation: [{ id: "m1", role: "assistant", content: "hi" }],
          chat: { running: false },
          runtime: {
            model: "gpt-5",
            provider: "openai",
            account: "default",
            effort: "medium",
            full_access: false,
            tokens: "120",
            visible_tools: [{ name: "bash", description: "run" }],
            skills: [{ name: "web", description: "search" }],
            plugins: [],
            accounts: [{ name: "default", provider: "openai", model: "gpt-5" }]
          },
          capabilities: { session_resume: true },
          session_workspaces: { "sess-a": "proj-a" },
          workspaces: [{ id: "proj-a", name: "P", root_path: "G:/p" }],
          current_workspace: null
        };
      }
      // 之后是会话粒度基线：只描述会话事实，不含目录与进程运行原件。
      return {
        protocol_version: 1,
        revision: 12,
        session: { id: "sess-b", name: "B" },
        conversation: [{ id: "b1", role: "assistant", content: "from B" }],
        chat: { running: true, request_id: "chat-b" },
        runtime: { effort: "lite", full_access: false, tokens: "10", replan: { in_flight: 0 } },
        capabilities: { session_resume: true, session_snapshot: true },
        history_offset: 0,
        total_messages: 1,
        has_more_history: false
      };
    },
    onSnapshot: snapshot => rendered.push([snapshot.session?.id, snapshot.runtime?.model, snapshot.runtime?.effort, Boolean(snapshot.sessions)]),
    onIncremental: (_snapshot, kind) => incrementals.push(kind),
    onError: error => { throw error; }
  });

  await client.refresh({ scroll: "bottom" });
  assert.deepEqual(rendered.at(-1), ["sess-a", "gpt-5", "medium", true]);

  // 切换到会话 B（session-scoped 基线）：进程字段由保留的进程段继续提供。
  await client.refresh({ scroll: "bottom" });
  const baseline = client.current();
  assert.equal(baseline.session.id, "sess-b");
  assert.equal(baseline.conversation[0].content, "from B");
  assert.equal(baseline.runtime.effort, "lite");
  assert.equal(baseline.runtime.model, "gpt-5", "会话基线不得清空桌面模型显示");
  assert.equal(baseline.runtime.visible_tools.length, 1);
  assert.equal(baseline.runtime.skills.length, 1);
  assert.equal(baseline.runtime.accounts.length, 1);
  assert.deepEqual(baseline.sessions.map(item => item.id), ["sess-a"], "会话目录来自进程段而非会话载荷");
  assert.deepEqual(rendered.at(-1), ["sess-b", "gpt-5", "lite", true]);

  // session-only 的 runtime.changed 增量只替换会话运行字段，进程段保留。
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 13, session_id: "sess-b", kind: "runtime.changed",
    payload: { effort: "high", full_access: true, tokens: "30", replan: { in_flight: 0 } }
  });
  const current = client.current();
  assert.deepEqual(incrementals, ["runtime.changed"]);
  assert.equal(current.runtime.effort, "high");
  assert.equal(current.runtime.full_access, true);
  assert.equal(current.runtime.model, "gpt-5", "进程字段必须穿过 session-only 增量");
  assert.equal(current.runtime.accounts.length, 1);
  assert.equal(loads, 2, "session-scoped 基线之间不得因进程字段缺失触发额外重拉");
});

test("workbench joint snapshots keep their inline process fields untouched", async () => {
  const workbench = {
    protocol_version: 1,
    revision: 10,
    session: { id: "sess-a" },
    sessions: [{ id: "sess-a", name: "A", updated_at: "2026-09-03T00:00:00Z", token_count: 0 }],
    conversation: [],
    chat: {},
    runtime: { model: "gpt-5", effort: "medium", accounts: [] },
    capabilities: { session_resume: true }
  };
  const rendered = [];
  const client = createGUIClient({
    loadSnapshot: async () => workbench,
    onSnapshot: snapshot => rendered.push(snapshot),
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();
  assert.equal(rendered[0].runtime.model, "gpt-5");
  assert.equal(rendered[0].runtime.effort, "medium");
  assert.ok(rendered[0].runtime.accounts !== undefined);
  assert.equal(rendered[0], client.current());
});

// 用户现场（2026-10-01）：「上下文压缩总是污染前端，然后在新开会话的时候带到新建
// 会话」。压缩记录挂在 task.context_compactions 上；进草稿（新建会话）时宿主若没把
// 上一个会话的 Snapshot.Task 镜像清掉，前端就会把旧会话的压缩栈画成新会话的事实。
// 渲染层因此在快照入口就按下会话身份归一（草稿会话没有任务面/已读文件），
// client.current() 与 onSnapshot 看到的是同一份干净快照。
test("draft sessions drop the previous session's task and read files", async () => {
  const rendered = [];
  let loads = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      loads += 1;
      if (loads === 1) {
        const resident = makeSnapshot(1, "A");
        resident.task = { request_id: "task-a", status: "progressing", context_compactions: [{ version: 3, frame_ref: "tr-old" }] };
        return resident;
      }
      return {
        protocol_version: 1,
        revision: 2,
        session: { id: "draft_9_1", name: "新会话", draft: true, status: "draft" },
        conversation: [],
        chat: { running: false },
        // 宿主镜像滞后：上一个会话的任务面（压缩记录挂在这里）与已读文件还在。
        task: {
          request_id: "task-from-session-a",
          status: "progressing",
          context_compactions: [{ version: 4, reason: "context_budget", frame_ref: "tr-old", message_to: "message-522" }]
        },
        read_files: [{ path: "application/core/session_draft.go", read_at: "2026-10-01T00:00:00Z" }],
        runtime: {}
      };
    },
    onSnapshot: snapshot => rendered.push(snapshot),
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh({ scroll: "bottom" });
  assert.equal(client.current().task.context_compactions.length, 1, "非草稿会话的任务面照常保留");

  await client.refresh({ scroll: "bottom" });
  const draft = client.current();
  assert.equal(draft.session.draft, true);
  assert.equal(draft.task, undefined, "草稿会话不得显示上一个会话的压缩记录");
  assert.equal(draft.read_files, undefined, "草稿会话不得显示上一个会话的已读文件");
  assert.equal(rendered.at(-1).task, undefined, "onSnapshot 拿到的必须是同一份已归一快照");
});

// ── M4：水位语义 ──────────────────────────────────────────────────────────
// 症状（第三轮输出被吞 + Loading 卡死）：缺口补取/resync 把 lastEventSeq 抬过
// 未应用内容的帧并回执宿主，宿主据此停止补投，终态帧永不到达。
// 三条路径三种证据，语义刻意不并（AGENTS §8-2）：
//   · sessionEvents 补齐：durable 行证明内容已落盘 → 抬水位；陈旧竞态由持久
//     源自愈；若被吞帧含终态帧，终态兜底 reconcileTerminalTurn 主动对账。
//   · resync.required：没有内容证据 → 整份刷新被拒（候选更旧）就不抬水位，
//     宿主按回执差值重试，直到刷新真正落地。
//   · 重放窗口补不齐：帧宿主不会再重推（改发 resync），抬水位保管道，
//     缺口内容由随后的 resync 收编、自愈。

test("durable gap refill advances the watermark on durable proof even when its snapshot lost the race (M4)", async () => {
  let loads = 0;
  const applied = [];
  const client = createGUIClient({
    loadSnapshot: async () => {
      loads += 1;
      // 第二次（缺口补取途中）读到比当前视图更旧的快照：revision floor 拒收。
      // durable 行已证明缺口内容落盘：水位照样抬（宿主不必重推），投影由
      // 下一条被接受的权威快照收敛。
      return loads === 1 ? makeSnapshot(5, "A") : makeSnapshot(4, "stale");
    },
    sessionEvents: async () => ({ events: [{ source_seq: 2, kind: "llm", content: "row" }] }),
    onSnapshot() {},
    onIncremental() {},
    onApplied: seq => applied.push(seq),
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 6, request_id: "chat-1", kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "B" }
  });
  assert.equal(client.appliedSeq(), 1);

  // delivery_seq 3 形成缺口（2 丢失）：durable 对账行存在 → 抬到 3。
  await client.handleEvent({
    protocol_version: 1, seq: 3, delivery_seq: 3, revision: 8, request_id: "chat-1", kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "D" }
  });
  assert.equal(client.appliedSeq(), 3, "durable 行证明内容已落盘：水位抬到 gapSeq，宿主不再重推");
  // 宿主按旧水位重推的帧被水位去重（幂等），不再重复应用。
  await client.handleEvent({
    protocol_version: 1, seq: 2, delivery_seq: 2, revision: 7, request_id: "chat-1", kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "C" }
  });
  await client.handleEvent({
    protocol_version: 1, seq: 3, delivery_seq: 3, revision: 8, request_id: "chat-1", kind: "message.delta",
    payload: { message_id: "assistant-1", delta: "D" }
  });
  assert.equal(client.appliedSeq(), 3, "重推帧按水位去重，不产生重复应用");
  assert.ok(applied.at(-1) <= 3);
});

test("rejected resync.required does not advance the applied watermark (M4)", async () => {
  let loads = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      loads += 1;
      return loads === 1 ? makeSnapshot(5, "A") : makeSnapshot(4, "stale");
    },
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({ protocol_version: 1, delivery_seq: 4, kind: "resync.required" });
  assert.equal(client.appliedSeq(), 0,
    "resync 指令的整份刷新被 revision floor 拒收时，水位不得前进到宿主水位——内容没落地就不能 ack");
});

test("terminal seen with unsettled authority rows forces one durable reconcile (M4)", async () => {
  let loads = 0;
  let sessionEventsCalls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      loads += 1;
      if (loads === 1) return makeSnapshot(1, "A");
      if (loads === 2) {
        // 终态刷新先于最终持久提交：权威快照还没带本轮行（收尾窗口）。
        return {
          protocol_version: 1,
          revision: 5,
          session: { id: "session-a" },
          conversation: [],
          chat: { running: false },
          runtime: {}
        };
      }
      // 强制对账后的权威快照：用户行与助手行都已在（running=false），
      // liveTurn 应被收编清空。
      return {
        protocol_version: 1,
        revision: 9,
        session: { id: "session-a" },
        conversation: [
          { id: "message-2", role: "user", content: "看看这个仓库，是干啥的" },
          { id: "message-3", role: "assistant", content: "这是仓库综述" }
        ],
        chat: { running: false },
        runtime: {}
      };
    },
    sessionEvents: async () => {
      sessionEventsCalls += 1;
      return { events: [{ source_seq: 3 }] };
    },
    onSnapshot() {},
    onIncremental() {},
    terminalChatWaitMs: 0,
    terminalReconcileRetries: 0,
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 2, request_id: "T1", kind: "turn.started",
    payload: { turn_id: "T1", input: "看看这个仓库，是干啥的" }
  });
  await client.handleEvent({
    protocol_version: 1, seq: 2, delivery_seq: 2, revision: 3, request_id: "T1", kind: "message.delta",
    // 生产口径：message.delta 携带的就是权威投影将使用的真实持久 id（message-N），
    // 不是临时 turn:* id。
    payload: { message_id: "message-3", delta: "流式中" }
  });
  // 终态帧到达，但权威快照里还没有本轮持久行（收尾通知先于持久提交的窗口）。
  await client.handleEvent({
    protocol_version: 1, seq: 3, delivery_seq: 3, revision: 4, request_id: "T1", kind: "turn.completed",
    payload: { turn_id: "T1" }
  });
  // 对账已排到链尾（chatWait=0）：排空链再断言。
  await new Promise(resolve => setTimeout(resolve, 40));
  assert.ok(sessionEventsCalls >= 1, "终态已见但权威行未到位时，必须主动按 durable 源对账一次");
  assert.equal(client.current().conversation.length, 2, "对账后的权威快照收编本轮行");
  assert.equal(client.current().session.id, "session-a");
});

test("失败回合不弹“稍后会自动落定”横幅（错误面已说明，不存在待收编正文）", async () => {
  const unsettled = [];
  const client = createGUIClient({
    loadSnapshot: async () => ({
      protocol_version: 1,
      revision: 1,
      session: { id: "session-a" },
      // 用户行已持久化；助手行因为 provider 400 永远不会存在。
      conversation: [{ id: "message-2", role: "user", content: "咋说？" }],
      chat: { running: false, error: "HTTP 400 invalid_request_error" },
      runtime: {}
    }),
    onSnapshot() {},
    onIncremental() {},
    terminalChatWaitMs: 0,
    terminalReconcileRetries: 0,
    onTurnUnsettled: payload => unsettled.push(payload),
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 2, request_id: "T1", kind: "turn.started",
    payload: { turn_id: "T1", input: "咋说？" }
  });
  await client.handleEvent({
    protocol_version: 1, seq: 2, delivery_seq: 2, revision: 3, request_id: "T1", kind: "message.delta",
    payload: { message_id: "message-3", delta: "流式中" }
  });
  await client.handleEvent({
    protocol_version: 1, seq: 3, delivery_seq: 3, revision: 4, request_id: "T1", kind: "chat.changed",
    payload: { running: false, error: "HTTP 400 invalid_request_error" }
  });
  await client.handleEvent({
    protocol_version: 1, seq: 4, delivery_seq: 4, revision: 5, request_id: "T1", kind: "turn.failed",
    payload: { turn_id: "T1", error: "HTTP 400 invalid_request_error" }
  });
  await new Promise(resolve => setTimeout(resolve, 60));

  assert.equal(unsettled.length, 0,
    "失败/中断回合没有待收编的助手正文，横幅不得承诺“稍后自动落定”");
});

test("computeMessageWindow 与 normalizeHistoryWindow 准确计算窗口并清除陈旧 has_more_history", async () => {
  const snap = {
    protocol_version: 1,
    revision: 1,
    session: { id: "s-win" },
    conversation: [
      { id: "sys-0", role: "system", content: "sys" },
      { id: "m-1", role: "user", content: "u1" },
      { id: "m-1", role: "user", content: "u1" },
      { id: "m-2", role: "assistant", content: "a1" },
      { id: "turn:t1:user", role: "user", content: "draft" }
    ],
    history_offset: 0,
    total_messages: 2,
    conversation_window: 50,
    has_more_history: true,
    chat: { running: false },
    runtime: {}
  };
  const win = computeMessageWindow(snap);
  assert.deepEqual(win, {
    start: 0,
    end: 2,
    total: 2,
    loaded: 2,
    loadedCount: 2,
    remaining: 0,
    trailing: 0,
    windowSize: 50,
    hasMoreHistory: false,
    atTail: true
  });
  const normalized = normalizeHistoryWindow(snap);
  assert.equal(normalized.conversation.length, 4, "重复 id 的消息必须被去重");
  assert.equal(normalized.has_more_history, false, "history_offset=0 时不得保留陈旧 has_more_history");
});

test("loadMoreHistory 前插更早历史：按 id 去重、精确更新偏移并用 preserve 保持滚动", async () => {
  const renderedEvents = [];
  const client = createGUIClient({
    loadSnapshot: async () => ({
      protocol_version: 1,
      revision: 10,
      session: { id: "s-hist" },
      conversation: [
        { id: "m-3", role: "user", content: "3" },
        { id: "m-4", role: "assistant", content: "4" }
      ],
      history_offset: 2,
      total_messages: 4,
      conversation_window: 2,
      has_more_history: true,
      chat: { running: false },
      runtime: {}
    }),
    loadMoreHistory: async ({ window }) => {
      assert.equal(window.start, 2);
      assert.equal(window.remaining, 2);
      // 故意包含一条重叠消息 m-3，验证去重与不重复计数
      return {
        messages: [
          { id: "m-1", role: "user", content: "1" },
          { id: "m-2", role: "assistant", content: "2" },
          { id: "m-3", role: "user", content: "3" }
        ]
      };
    },
    onSnapshot: (snapshot, meta) => renderedEvents.push({ snapshot, meta }),
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh({ scroll: "bottom" });
  assert.deepEqual(client.messageWindow(), {
    start: 2,
    end: 4,
    total: 4,
    loaded: 2,
    loadedCount: 2,
    remaining: 2,
    trailing: 0,
    windowSize: 2,
    hasMoreHistory: true,
    atTail: true
  });

  const ok = await client.loadMoreHistory();
  assert.equal(ok, true);
  assert.deepEqual(
    client.current().conversation.map(m => m.id),
    ["m-1", "m-2", "m-3", "m-4"],
    "前插后消息顺序正确且不重复"
  );
  assert.deepEqual(client.messageWindow(), {
    start: 0,
    end: 4,
    total: 4,
    loaded: 4,
    loadedCount: 4,
    remaining: 0,
    trailing: 0,
    windowSize: 2,
    hasMoreHistory: false,
    atTail: true
  });
  assert.equal(renderedEvents.at(-1).meta.scrollMode, "preserve", "前插历史必须使用 scrollMode: preserve");
});

// ── 快照回退吞掉已显示的流式正文（2026-12-09 定位）──────────────────────────
// 症状：对话区"结果被覆盖/消失"——已经流式画出的助手正文，在一次权威快照
// 刷新（同一 message id，但正文是提交前的旧值）之后退回旧版本，后续 delta 接着
// 旧值追加，中间那段正文永久丢失。
// 根因：overlayLiveTurn 对"权威里已有同一 id 的非空行"一律以权威为准
// （client-state.js 持久行分支 `if (presentIDs.has(rowID)) {... continue}`），
// 而 assistantSettledRow 只要 durableAssistant.id 命中且正文非空就判"到位"，
// durableTurnAcked 随即清空 liveTurn。两者都没有校验权威正文是否覆盖已显示的
// 流式正文（前缀关系）。
// 判据：同一行身份下，live 正文若只是权威正文的**同一段流的更远进度**（权威是
// live 的规范前缀），就不得被权威回退；最终正文被清理/改写（非前缀）时仍以权威为准。
function liveStreamSnapshot(revision, conversation, chat) {
  return {
    protocol_version: 1,
    revision,
    session: { id: "session-stream" },
    conversation,
    chat,
    runtime: {}
  };
}

test("权威快照的旧正文不得回退已流式显示的助手正文", async () => {
  const snapshots = [
    liveStreamSnapshot(1, [], { running: false }),
    liveStreamSnapshot(150, [
      { id: "message-2", role: "user", content: "q", turn_id: "T1" },
      // 提交前的旧值：前端已经流式显示到 part1part2。
      { id: "message-3", role: "assistant", content: "part1" }
    ], { running: true, request_id: "T1" })
  ];
  const client = createGUIClient({
    loadSnapshot: async () => snapshots.shift(),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 2, request_id: "T1",
    kind: "turn.started", payload: { turn_id: "T1", input: "q" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 2, revision: 3, request_id: "T1",
    kind: "message.delta", payload: { message_id: "message-3", delta: "part1" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 3, revision: 4, request_id: "T1",
    kind: "message.delta", payload: { message_id: "message-3", delta: "part2" }
  });
  assert.equal(
    client.current().conversation.find(message => message.id === "message-3")?.content,
    "part1part2"
  );

  await client.refresh();
  assert.equal(
    client.current().conversation.find(message => message.id === "message-3")?.content,
    "part1part2",
    "权威快照里的旧值（part1）不得覆盖已显示的更远流式进度（part1part2）"
  );

  await client.handleEvent({
    protocol_version: 1, delivery_seq: 4, revision: 151, request_id: "T1",
    kind: "message.delta", payload: { message_id: "message-3", delta: "part3" }
  });
  assert.equal(
    client.current().conversation.find(message => message.id === "message-3")?.content,
    "part1part2part3",
    "被回退的正文不能从后续 delta 里消失（part2 必须还在）"
  );
});

test("终态快照的旧正文不得让 liveTurn 提前收编并吞掉流式正文", async () => {
  const snapshots = [liveStreamSnapshot(1, [], { running: false })];
  const client = createGUIClient({
    loadSnapshot: async () => snapshots.shift(),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 2, request_id: "T1",
    kind: "turn.started", payload: { turn_id: "T1", input: "q" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 2, revision: 3, request_id: "T1",
    kind: "message.delta", payload: { message_id: "message-3", delta: "part1" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 3, revision: 4, request_id: "T1",
    kind: "message.delta", payload: { message_id: "message-3", delta: "part2" }
  });

  // 收尾通知先于最终持久提交：快照 running=false，但同一 id 的正文还是旧值。
  client.acceptSnapshot(liveStreamSnapshot(150, [
    { id: "message-2", role: "user", content: "q", turn_id: "T1" },
    { id: "message-3", role: "assistant", content: "part1" }
  ], { running: false }));

  assert.equal(
    client.current().conversation.find(message => message.id === "message-3")?.content,
    "part1part2",
    "durableTurnAcked 不能在权威正文尚未覆盖已显示流式正文时清空 liveTurn"
  );
});

test("同 id 的重复快照行优先保留有正文/更远进度的那一条", () => {
  const client = createGUIClient({
    loadSnapshot: async () => liveStreamSnapshot(1, [], { running: false }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  // 收编窗口里会出现同一 id 的空占位与已填正文两份投影：去重不得保留空占位。
  assert.equal(client.acceptSnapshot(liveStreamSnapshot(2, [
    { id: "message-3", role: "assistant", content: "" },
    { id: "message-3", role: "assistant", content: "finished" }
  ], { running: false })), true);
  assert.deepEqual(
    client.current().conversation.map(message => `${message.id}:${message.content}`),
    ["message-3:finished"],
    "deduplicateMessages 必须保留有正文的那一份，而不是先到先得"
  );
  assert.deepEqual(normalizeHistoryWindow({
    protocol_version: 1, revision: 3, session: { id: "session-stream" },
    conversation: [
      { id: "m", role: "assistant", content: "part1" },
      { id: "m", role: "assistant", content: "part1part2" }
    ], chat: { running: false }, runtime: {}
  }).conversation.map(message => message.content), ["part1part2"]);
});

test("computeMessageWindow 仅统计对话消息：153 次工具调用不撑大或扭曲窗口", () => {
  const toolMessages = Array.from({ length: 153 }, (_, index) => ({
    id: `tool-${index + 1}`,
    role: index % 2 === 0 ? "tool" : "tool_result",
    content: index % 2 === 0 ? "" : `result-${index + 1}`,
    tool: { id: `call-${index + 1}`, name: "bash", status: "success" }
  }));
  const snap = {
    protocol_version: 1,
    revision: 5,
    session: { id: "s-153-tools" },
    conversation: [
      { id: "sys-0", role: "system", content: "sys" },
      { id: "m-1", role: "user", content: "请跑测试" },
      ...toolMessages,
      { id: "m-tc", role: "assistant", content: "   ", tool_calls: [{ id: "tc-1", name: "bash" }] },
      { id: "m-2", role: "assistant", content: "全部完成", tool: { id: "call-154", name: "bash" } }
    ],
    history_offset: 4,
    total_messages: 6,
    conversation_window: 50,
    has_more_history: true,
    chat: { running: false },
    runtime: {}
  };
  const win = computeMessageWindow(snap);
  assert.deepEqual(win, {
    start: 4,
    end: 6,
    total: 6,
    loaded: 2,
    loadedCount: 2,
    remaining: 4,
    trailing: 0,
    windowSize: 50,
    hasMoreHistory: true,
    atTail: true
  });
});

// ── 2026-12-09 四条相邻缺口（fc940a7a 之后）───────────────────────────────
// 1) turn 级 settled 误跳过：另一条同轮 assistant 行让整轮 assistantSettled 为真，
//    于是同名临时行即使还是空占位也被跳过，live 正文丢失。改为逐行 rowSettled。
test("同轮权威另有 assistant 行且同名临时行为空时，不跳过 turn:<id>:assistant 并镜像 live 正文", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => liveStreamSnapshot(1, [], { running: true, request_id: "T1" }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 2, request_id: "T1",
    kind: "turn.started", payload: { turn_id: "T1", input: "q" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 2, revision: 3, request_id: "T1",
    kind: "item.delta", payload: { turn_id: "T1", delta: "hello" }
  });
  // 同轮另有 assistant 行（message-9）覆盖了流式正文，但同名临时行仍是空占位。
  assert.equal(client.acceptSnapshot(liveStreamSnapshot(50, [
    { id: "turn:T1:user", role: "user", content: "q" },
    { id: "turn:T1:assistant", role: "assistant", content: "" },
    { id: "message-9", role: "assistant", content: "hello there", turn_id: "T1" }
  ], { running: true, request_id: "T1" })), true);
  const rows = client.current().conversation.filter(message => message.id === "turn:T1:assistant");
  assert.equal(rows.length, 1, "同名临时行只能有一条");
  assert.equal(rows[0].content, "hello",
    "权威同名行是空占位时不得整轮跳过：必须镜像已流式显示的 live 正文");
});

// 2) 新回合无条件替换 liveTurn：上一回合终态未收编时，它的行会被下一回合顶掉。
// 改为有界 activeTurns（最多 2 条）依次叠加，并按 turn id 逐条退役。
test("T1 终态未收编时开始 T2：两轮行同时可见，T1 到位后只退役 T1", async () => {
  const client = createGUIClient({
    // 对账刷新拿到的是更旧的基线：被 revision/last_seq 门限拒收，不改变视图。
    loadSnapshot: async () => liveStreamSnapshot(1, [], { running: false }),
    onSnapshot() {},
    onIncremental() {},
    onTurnUnsettled() {},
    terminalChatWaitMs: 0,
    terminalReconcileRetries: 0,
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 2, request_id: "T1",
    kind: "turn.started", payload: { turn_id: "T1", input: "q1" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 2, revision: 3, request_id: "T1",
    kind: "item.delta", payload: { turn_id: "T1", delta: "A1" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 3, revision: 4, request_id: "T1",
    kind: "turn.completed", payload: { turn_id: "T1" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 4, revision: 5, request_id: "T2",
    kind: "turn.started", payload: { turn_id: "T2", input: "q2" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 5, revision: 6, request_id: "T2",
    kind: "item.delta", payload: { turn_id: "T2", delta: "B2" }
  });

  // 权威刷新还没有收编任何一轮：两轮的 live 行必须同时可见。
  assert.equal(client.acceptSnapshot(liveStreamSnapshot(20, [], { running: true, request_id: "T2" })), true);
  const visible = client.current().conversation.map(message => `${message.id}:${message.content}`);
  assert.ok(visible.includes("turn:T1:assistant:A1"), `T1 行不得被 T2 开始顶掉：${visible.join(" | ")}`);
  assert.ok(visible.includes("turn:T2:assistant:B2"), `T2 行必须在：${visible.join(" | ")}`);

  // 权威收编 T1（T2 仍在运行）：只退役 T1，T2 的 live 行必须保留。
  assert.equal(client.acceptSnapshot(liveStreamSnapshot(21, [
    { id: "m1", role: "user", content: "q1", turn_id: "T1" },
    { id: "m2", role: "assistant", content: "A1 done", turn_id: "T1" }
  ], { running: true, request_id: "T2" })), true);
  const after = client.current().conversation;
  assert.equal(after.some(message => message.id === "turn:T1:assistant"), false, "T1 到位后只退役 T1");
  assert.equal(after.find(message => message.id === "m2")?.content, "A1 done", "T1 的权威行必须留下");
  assert.equal(after.find(message => message.id === "turn:T2:assistant")?.content, "B2",
    "T2 还没收编，live 行不得被 T1 的退役连带清掉");
});

// 3) rememberLiveTurnEvent 在 delivery_seq 去重之前运行：同一 delta 信封投递两次
// 会在 liveTurn 里叠加两遍。改为去重之后记录，并按 (message_id, source_seq)
// 记录已应用 delta（跨 delivery_seq 的重放也只应用一次）。
test("同一条 message.delta 投递两次（含 (message_id, source_seq) 重放）正文只加一次", async () => {
  const client = createGUIClient({
    loadSnapshot: async () => ({
      protocol_version: 1, revision: 1, session: { id: "session-delta" },
      conversation: [{ id: "message-3", role: "assistant", content: "" }],
      chat: { running: true, request_id: "T1" },
      runtime: {}
    }),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 2, request_id: "T1",
    kind: "turn.started", payload: { turn_id: "T1", input: "q" }
  });
  const delta = {
    protocol_version: 1, seq: 10, source_seq: 10, delivery_seq: 2, revision: 3, request_id: "T1",
    kind: "message.delta", payload: { message_id: "message-3", delta: "hello" }
  };
  await client.handleEvent(delta);
  await client.handleEvent({ ...delta });
  await client.handleEvent({ ...delta, delivery_seq: 3 });
  assert.equal(
    client.current().conversation.find(message => message.id === "message-3")?.content,
    "hello",
    "同一 (message_id, source_seq) 的 delta 无论投递几次都只能应用一次"
  );
  assert.equal(client.appliedSeq(), 3, "重复投递按投递序号推进水位，但不能重复应用正文");
});

// 4) revision floor 只看 revision：同会话内 revision 回落但持久水位（last_seq /
// conversation_revision）更高的快照是更新的权威事实，必须接受；只有同一订阅代
// 内 revision 与 last_seq 都不更大才拒收。acceptBaseline 允许 revision 归零。
test("低 revision + 高 last_seq 快照被接受，双低仍拒收，acceptBaseline 允许 revision 归零", () => {
  const floorSnapshot = (revision, conversationRevision = 0, sessionID = "session-floor") => ({
    protocol_version: 1,
    revision,
    conversation_revision: conversationRevision,
    session: { id: sessionID },
    conversation: [],
    chat: { running: false },
    runtime: {}
  });
  const client = createGUIClient({
    loadSnapshot: async () => floorSnapshot(1, 1),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });

  assert.equal(client.acceptSnapshot(floorSnapshot(10, 100)), true, "基线快照必须接受");
  assert.equal(
    client.acceptSnapshot({ ...floorSnapshot(8), last_seq: 120 }),
    true,
    "同会话 revision 更小但 last_seq 更大的快照是更新事实，必须接受"
  );
  assert.equal(
    client.acceptSnapshot(floorSnapshot(7, 110)),
    false,
    "同一订阅代内 revision 与 last_seq 都不更大才是陈旧快照"
  );
  assert.equal(
    client.acceptBaseline(floorSnapshot(0, 0)),
    true,
    "订阅换代基线允许 revision 归零，不得被旧 revision 拦下"
  );
});

// 2b) 有界 activeTurns 的溢出口：第三回合开始时，最老的终态回合被强制退役，
// 不能无限滞留 overlay；退役事实必须进诊断（turnOverflows / lastTurnOverflow）。
test("activeTurns 超限时强制退役最老的终态回合并留下诊断", async () => {
  const diags = [];
  const client = createGUIClient({
    loadSnapshot: async () => liveStreamSnapshot(1, [], { running: false }),
    onSnapshot() {},
    onIncremental() {},
    onDiag: diag => diags.push({ ...diag }),
    onTurnUnsettled() {},
    terminalChatWaitMs: 0,
    terminalReconcileRetries: 0,
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 2, request_id: "T1",
    kind: "turn.started", payload: { turn_id: "T1", input: "q1" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 2, revision: 3, request_id: "T1",
    kind: "turn.completed", payload: { turn_id: "T1" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 3, revision: 4, request_id: "T2",
    kind: "turn.started", payload: { turn_id: "T2", input: "q2" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 4, revision: 5, request_id: "T2",
    kind: "item.delta", payload: { turn_id: "T2", delta: "B2" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 5, revision: 6, request_id: "T3",
    kind: "turn.started", payload: { turn_id: "T3", input: "q3" }
  });
  assert.equal(client.acceptSnapshot(liveStreamSnapshot(30, [], { running: true, request_id: "T3" })), true);
  const ids = client.current().conversation.map(message => message.id);
  assert.equal(ids.includes("turn:T1:user"), false, "最老的终态回合 T1 已被强制退役");
  assert.ok(ids.includes("turn:T2:assistant"), `T2 必须在：${ids.join(",")}`);
  assert.ok(ids.includes("turn:T3:user"), `T3 必须在：${ids.join(",")}`);
  const last = diags.at(-1) || {};
  assert.equal(last.turnOverflows, 1, "强制退役必须计入 turnOverflows 诊断");
  assert.match(last.lastTurnOverflow, /T1/, "诊断必须指出被退役的回合 id");
});

// 3b) 无 delivery_seq 的 delta：applyEvent 把 `!seq` 当缺口；没有 sessionEvents /
// replay 可补时走整份刷新。这段正文尚未进权威投影，刷新兜底前后都必须由 overlay
// 保护——否则 refresh 返回未含该行的快照时，刚流式出来的正文静默消失。
test("无 delivery_seq 的 message.delta 在刷新兜底路径不得丢失流式正文", async () => {
  const snapshots = [
    {
      protocol_version: 1, revision: 1, session: { id: "session-noseq" },
      conversation: [{ id: "message-3", role: "assistant", content: "" }],
      chat: { running: true, request_id: "T1" },
      runtime: {}
    },
    // 缺口兜底刷新：权威快照还没带上这条持久行（提交前窗口）。
    {
      protocol_version: 1, revision: 2, session: { id: "session-noseq" },
      conversation: [],
      chat: { running: true, request_id: "T1" },
      runtime: {}
    }
  ];
  const client = createGUIClient({
    loadSnapshot: async () => snapshots.shift(),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 2, request_id: "T1",
    kind: "turn.started", payload: { turn_id: "T1", input: "q" }
  });
  const delta = {
    protocol_version: 1, source_seq: 10, revision: 3, request_id: "T1",
    kind: "message.delta", payload: { message_id: "message-3", delta: "hello" }
  };
  await client.handleEvent(delta);
  assert.equal(
    client.current().conversation.find(message => message.id === "message-3")?.content,
    "hello",
    "无 delivery_seq 的 delta 在缺口兜底刷新后必须仍被 overlay 保护"
  );
  // 同一条持久事实随后带 delivery_seq 重放：不得把正文再叠一遍。
  await client.handleEvent({ ...delta, delivery_seq: 2 });
  assert.equal(
    client.current().conversation.find(message => message.id === "message-3")?.content,
    "hello",
    "同一 (message_id, source_seq) 的迟到重放不得二次叠加"
  );
});

// 4b) 旧语义：revision 相等的快照是接受的。revision floor 的收紧只针对
// "revision 更小且 last_seq 不更大"；同 revision 下仍可能有非 revision 推进的
// 投影更新（board/snapshot.changed 路径），不得被陈旧门限静默吞掉。
test("同一 revision 的快照仍被接受（同 revision 内容更新不得被吞）", () => {
  const sameRevisionSnapshot = conversation => ({
    protocol_version: 1,
    revision: 10,
    conversation_revision: 100,
    session: { id: "session-same-rev" },
    conversation,
    chat: { running: false },
    runtime: {}
  });
  const client = createGUIClient({
    loadSnapshot: async () => sameRevisionSnapshot([]),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
  assert.equal(client.acceptSnapshot(sameRevisionSnapshot([])), true);
  assert.equal(
    client.acceptSnapshot(sameRevisionSnapshot([
      { id: "m1", role: "assistant", content: "rev10-new" }
    ])),
    true,
    "revision 相等必须接受（保留旧语义）"
  );
  assert.equal(client.current().conversation[0].content, "rev10-new",
    "同 revision 的新内容必须落地，而不是被陈旧门限吞掉");
});

test("长会话切换/同 id 重订阅：持久补读水位从基线水位起步，不再从 seq 0 重读 200 行", async () => {
  const longSnapshot = (sessionID, conversationRevision) => ({
    protocol_version: 1,
    revision: 5,
    conversation_revision: conversationRevision,
    session: { id: sessionID },
    conversation: [{ id: "m-1", role: "assistant", content: "tail" }],
    chat: { running: false },
    runtime: {}
  });
  const durableCalls = [];
  const snapshotOptions = [];
  let loads = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      loads += 1;
      return loads === 1
        ? longSnapshot("session-a", 320)
        : longSnapshot("session-b", 738);
    },
    onSnapshot: (_snapshot, options) => snapshotOptions.push(options),
    onIncremental() {},
    sessionEvents: async (_sessionID, afterSeq) => {
      durableCalls.push(afterSeq);
      return { session_id: "session-b", events: [{ source_seq: afterSeq + 1, kind: "user_input" }], has_more: false };
    },
    onError: error => { throw error; }
  });

  await client.refresh({ scroll: "bottom" });
  // 首次基线：lastSourceSeq 应从 conversation_revision=320 起步。
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 2, source_seq: 321, revision: 6,
    session_id: "session-a", kind: "message.added",
    payload: { id: "m-2", role: "assistant", content: "after" }
  });
  // 缺口恢复必须从 321 之后取，而不是 0。
  durableCalls.length = 0;
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 4, source_seq: 322, revision: 7,
    session_id: "session-a", kind: "message.added",
    payload: { id: "m-3", role: "assistant", content: "gap" }
  });
  assert.deepEqual(durableCalls, [321], "长会话首次缺口补读的 afterSeq 必须是基线水位，不是 0");

  // 切到另一条长会话（738 行）：同样从新基线水位起步，且 onSnapshot 带 baseline 标记。
  client.acceptSnapshot(longSnapshot("session-b", 738), "bottom");
  durableCalls.length = 0;
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 8,
    session_id: "session-b", kind: "message.added",
    payload: { id: "m-b1", role: "assistant", content: "b1" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 3, revision: 9,
    session_id: "session-b", kind: "message.added",
    payload: { id: "m-b2", role: "assistant", content: "gap-b" }
  });
  assert.deepEqual(durableCalls, [738], "切换长会话后缺口补读的 afterSeq 必须从 738 起步");

  // 同 id 重订阅基线：onSnapshot 必须带 baseline，供 app.js 复位待发回执水位。
  snapshotOptions.length = 0;
  assert.equal(client.acceptBaseline(longSnapshot("session-b", 742), "bottom"), true);
  assert.equal(snapshotOptions.at(-1)?.baseline, true, "seelex:ready 基线必须把 baseline 标记传给 onSnapshot");
});
