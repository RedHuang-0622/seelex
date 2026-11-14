import assert from "node:assert/strict";
import test from "node:test";

import { createGUIClient } from "./client-state.js";

function liveSnapshot(revision, { conversation = [], running = false, chat = {} } = {}) {
  return {
    protocol_version: 1,
    revision,
    session: { id: "session-dup" },
    conversation,
    chat: { running, ...chat },
    runtime: {}
  };
}

const INPUT = "帮我看一下这段日志";

// M2（2026-11-13 QA run2）：loading 期用户消息双渲染。
//
// 真实到达序（split 形态实测，见 gui/driver_draft_first_turn_live_test.go 的事件
// 导出）：提交 → 权威快照先带回本轮用户行（client_msg_ids 认领 pending）→
// turn.started（带 input）迟到到达。此时 pending 已被快照认领走，turn.started
// 的本地领取扑空，liveTurn 与权威行之间的身份链（client_msg_id）断裂——
// overlay 认不出快照行就是本轮用户行（正文兜底又被回合基线排除），补出第二条
// turn:<turn_id>:user 临时行：相邻两行同文，正好是 QA 拍到的双渲染。
test("快照先认领后到达的 turn.started 不得补出第二条同文用户行", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return liveSnapshot(1);
      // mid-turn 权威快照：已含本轮用户行（带提交身份）。
      return liveSnapshot(5, {
        conversation: [
          { id: "message-2", role: "user", content: INPUT, client_msg_ids: ["submit-1"] }
        ],
        running: true,
        chat: { request_id: "turn-9" }
      });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onError: error => { throw error; }
  });
  await client.refresh();
  assert.equal(client.beginSubmission("submit-1", INPUT), true);

  // 权威快照先到（snapshot.changed 触发的整份刷新）：pending 应被 client_msg_ids
  // 认领，会话里只有一条用户行。
  await client.refresh();
  assert.deepEqual(
    client.current().conversation.filter(m => m.role === "user").map(m => m.id),
    ["message-2"],
    "快照认领后只应画权威用户行"
  );

  // turn.started 迟到到达：liveTurn 不得再补出第二条同文行。
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 6,
    request_id: "turn-9",
    session_id: "session-dup",
    kind: "turn.started",
    payload: { turn_id: "turn-9", input: INPUT }
  });
  const userRows = client.current().conversation
    .filter(m => m.role === "user")
    .map(m => `${m.id}:${m.content}`);
  assert.deepEqual(userRows, ["message-2:" + INPUT],
    `turn.started 迟到不得复制用户行，实际：${userRows.join(" | ")}`);
});

// 同一机制的持久形态：message.added(user) 全程缺席（raw 路径/事件丢失）时，
// 双行会撑满整个 loading 期——这正是 QA 里“回合结束才收敛”的形状。
test("快照认领 + turn.started 迟到 + 无 message.added：整个 loading 期单行", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return liveSnapshot(1);
      return liveSnapshot(5, {
        conversation: [
          { id: "message-2", role: "user", content: INPUT, client_msg_ids: ["submit-1"] }
        ],
        running: true,
        chat: { request_id: "turn-9" }
      });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onError: error => { throw error; }
  });
  await client.refresh();
  client.beginSubmission("submit-1", INPUT);
  await client.refresh();

  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 6,
    request_id: "turn-9", session_id: "session-dup",
    kind: "turn.started", payload: { turn_id: "turn-9", input: INPUT }
  });
  // 回合中的增量（item.delta）不得让双行回来。
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 2, revision: 7,
    request_id: "turn-9", session_id: "session-dup",
    kind: "item.delta", payload: { turn_id: "turn-9", delta: "日志显示…" }
  });
  const userRows = client.current().conversation
    .filter(m => m.role === "user")
    .map(m => `${m.id}:${m.content}`);
  assert.deepEqual(userRows, ["message-2:" + INPUT],
    `loading 期全程只应有一条用户行，实际：${userRows.join(" | ")}`);
});

// headless 定谳（2026-11-14 用户复核"依旧闪一下"，真板序列回放 #17）：
// message.added(user) 到达时 protocol.js 清了 snapshot 侧的 turn:*:user，
// 但 liveTurn.rows 侧的临时行没清——权威快照缺本轮行的窗口（turn.completed
// 的兜底刷新 / 会话切换帧）里 overlay 把临时行+持久行都 push：双行并存。
// 判据：持久用户行到位即随行移除 liveTurn.rows 临时行（同一语义同一时机）。
test("持久用户行到位后，权威快照缺行窗口里不得出现临时行+持久行并存", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return liveSnapshot(1);
      // 权威快照缺本轮行（收编窗口/陈旧帧）：只含上一轮内容
      return liveSnapshot(9, {
        conversation: [
          { id: "message-0", role: "user", content: "更早的输入" },
          { id: "message-1", role: "assistant", content: "更早的回答" }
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
  assert.equal(client.beginSubmission("submit-1", INPUT), true);
  await client.handleEvent({ protocol_version: 1, delivery_seq: 1, revision: 2,
    request_id: "turn-9", session_id: "session-dup",
    kind: "turn.started", payload: { turn_id: "turn-9", input: INPUT } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 2, revision: 3,
    request_id: "turn-9", session_id: "session-dup",
    kind: "item.delta", payload: { turn_id: "turn-9", delta: "回答流式…" } });
  // 持久用户行到位（带 turn_id 与提交身份，headless 回放 #10 同形）
  await client.handleEvent({ protocol_version: 1, delivery_seq: 3, revision: 4,
    request_id: "turn-9", session_id: "session-dup",
    kind: "message.added", payload: { id: "message-2", role: "user", content: INPUT,
      turn_id: "turn-9", client_msg_ids: ["submit-1"] } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 4, revision: 5,
    request_id: "turn-9", session_id: "session-dup",
    kind: "message.added", payload: { id: "message-3", role: "assistant", content: "回答流式…",
      turn_id: "turn-9" } });
  // turn.completed 触发的兜底刷新拉到"缺本轮行"的权威快照
  await client.handleEvent({ protocol_version: 1, delivery_seq: 5, revision: 6,
    request_id: "turn-9", session_id: "session-dup",
    kind: "turn.completed", payload: { turn_id: "turn-9" } });
  await client.refresh();

  const userRows = client.current().conversation
    .filter(m => m.role === "user").map(m => `${m.id}:${m.content}`);
  const dupTexts = userRows.filter(row => row.includes(INPUT));
  assert.equal(dupTexts.length, 1,
    `持久行到位后权威缺行窗口不得双行并存，实际：${userRows.join(" | ")}`);
});

// 反向保护（既有判例不得回退）：重复 prompt 时，旧行不得被当成新回合的权威行
// 而吞掉新输入的临时行——新输入在 loading 期必须可见。
test("重复 prompt：旧行不算本轮确认，新输入临时行保留", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return liveSnapshot(1);
      return liveSnapshot(5, {
        // 上一轮的同文行（身份是上一轮提交的）+ 已结束。
        conversation: [
          { id: "message-2", role: "user", content: INPUT, client_msg_ids: ["submit-0"] },
          { id: "message-3", role: "assistant", content: "上一轮回答" }
        ],
        running: true,
        chat: { request_id: "turn-9" }
      });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onError: error => { throw error; }
  });
  await client.refresh();
  client.beginSubmission("submit-1", INPUT);
  await client.refresh();

  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 6,
    request_id: "turn-9", session_id: "session-dup",
    kind: "turn.started", payload: { turn_id: "turn-9", input: INPUT }
  });
  const userRows = client.current().conversation
    .filter(m => m.role === "user")
    .map(m => `${m.id}:${m.content}`);
  assert.ok(userRows.includes(`turn:turn-9:user:${INPUT}`),
    `重复 prompt 时新输入的临时行必须可见，实际：${userRows.join(" | ")}`);
  assert.equal(userRows.length, 2,
    `旧行 + 新输入临时行共两条（新行可见、不冒充旧行），实际：${userRows.join(" | ")}`);
});

// M2 残留（2026-11-14 QA run3，C1/B2/A4 闪现）：权威行带 **turn_id** 但
// client_msg_ids 缺席（raw/恢复路径）+ 快照先于 turn.started 到达时的窗口。
// turn_id 是 contract/protocol/message.go 设计的**单一身份源**（"前端据此清理
// turn:<turn_id>:user 临时行"），事件载荷（publishStart/turn_publication）都带它；
// 权威行识别链（userRowOnAuthority）必须认它——否则快照行的身份链断裂，
// overlay 补出第二条同文行（QA 闪现）。
// 本用例同时钉住第二段窗口：turn.started 到达后（正文兜底被回合基线排除）
// 权威行必须仍被认出，临时行不得补回。
test("快照行带 turn_id（无 client_msg_ids）：loading 期全程单行", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return liveSnapshot(1);
      // mid-turn 权威快照：raw 形态用户行（无 client_msg_ids，带 turn_id）
      return liveSnapshot(5, {
        conversation: [
          { id: "message-2", role: "user", content: INPUT, turn_id: "turn-9" }
        ],
        running: true,
        chat: { request_id: "turn-9" }
      });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onError: error => { throw error; }
  });
  await client.refresh();
  assert.equal(client.beginSubmission("submit-1", INPUT), true);

  // 快照先于 turn.started：权威行按 turn_id 认出本轮行，不得与乐观行并存。
  await client.refresh();
  const afterSnapshot = client.current().conversation
    .filter(m => m.role === "user").map(m => `${m.id}:${m.content}`);
  assert.deepEqual(afterSnapshot, ["message-2:" + INPUT],
    `快照先行（turn_id 身份）不得出现乐观行+权威行并存，实际：${afterSnapshot.join(" | ")}`);

  // turn.started 迟到：正文兜底被基线排除后，turn_id 身份仍要认出权威行。
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 6,
    request_id: "turn-9", session_id: "session-dup",
    kind: "turn.started", payload: { turn_id: "turn-9", input: INPUT }
  });
  const afterStarted = client.current().conversation
    .filter(m => m.role === "user").map(m => `${m.id}:${m.content}`);
  assert.deepEqual(afterStarted, ["message-2:" + INPUT],
    `turn.started 迟到（turn_id 身份）不得补出第二条同文行，实际：${afterStarted.join(" | ")}`);
});
