import assert from "node:assert/strict";
import test from "node:test";

import { createGUIClient } from "./client-state.js";

// 新会话首轮收敛回归门禁（docs/issue/new-session-state-stall.md）。
//
// 生产形态（split + conversation.chat）里，首轮流式正文的临时身份是
// `turn:<turnID>:assistant`（message.added assistant 与 message.delta 都指向它），
// 而回合收尾后的权威快照把助手行换成持久身份 `message-N`。旧收编判据把
// `durableAssistant.id` 钉死在临时身份上，导致：
//   1. durableTurnAcked 永远为假 → live turn 从不收编 → 终态对账在 eventChain 里
//      宽限轮询 8 秒、每轮都记 unsettledShown，且期间后续事件（新回合/新会话首轮）
//      全部被串行链堵住，界面停在等待态，切会话/整页刷新才恢复；
//   2. 终态对账挂在 eventChain 上，宽限轮询本身阻塞了实时事件处理。

const SESSION = "s-new-first-turn";
const TURN = "turn-first-1";

function snapshot(revision, { conversation = [], running = false } = {}) {
  return {
    protocol_version: 1,
    revision,
    session: { id: SESSION },
    conversation,
    chat: { running },
    runtime: {}
  };
}

function event(deliverySeq, revision, kind, payload = null, requestID = TURN) {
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

function finalConversation() {
  return [
    {
      id: "message-2",
      role: "user",
      content: "草稿首句",
      turn_id: TURN,
      client_msg_ids: ["submit-first"]
    },
    { id: "message-3", role: "assistant", content: "收到：草稿首句" }
  ];
}

test("首轮临时 assistant 身份在权威快照换持久 id 后仍能收编，不停在等待态", async () => {
  const diags = [];
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      return snapshot(8, { conversation: finalConversation(), running: false });
    },
    onSnapshot() {},
    onIncremental() {},
    onDiag: stats => diags.push({ ...stats }),
    onTurnUnsettled: () => {},
    onError: error => { throw error; },
    terminalChatWaitMs: 150,
    terminalChatPollMs: 50,
    terminalReconcileRetries: 1,
    terminalReconcileDelayMs: 5
  });

  await client.acceptBaseline(snapshot(0));
  assert.equal(client.beginSubmission("submit-first", "草稿首句"), true);
  client.confirmSubmission("submit-first", { queued: false });

  await client.handleEvent(event(1, 0, "chat.changed", { running: true, request_id: TURN }));
  await client.handleEvent(event(2, 3, "message.added", {
    id: "message-2",
    role: "user",
    content: "草稿首句",
    turn_id: TURN,
    client_msg_ids: ["submit-first"]
  }));
  await client.handleEvent(event(3, 3, "message.added", {
    id: `turn:${TURN}:assistant`,
    role: "assistant",
    turn_id: TURN
  }));
  await client.handleEvent(event(4, 4, "message.delta", {
    message_id: `turn:${TURN}:assistant`,
    delta: "收到：草稿首句"
  }));
  await client.handleEvent(event(5, 0, "chat.changed", { running: false, request_id: TURN }));

  // 终态对账应立即刷新并收编；不再把临时 assistant 身份当成永久身份。
  await new Promise(resolve => setTimeout(resolve, 250));

  const current = client.current();
  assert.equal(current.chat.submission_pending ?? false, false,
    "终态收敛后不得继续挂着 submission_pending（否则活动横幅停在 Waiting…）");
  assert.equal(current.conversation.filter(m => m.role === "user").length, 1,
    "权威用户行应认领乐观提交，不得留下第二条乐观行");
  assert.deepEqual(
    current.conversation.map(m => [m.role, m.content]),
    [["user", "草稿首句"], ["assistant", "收到：草稿首句"]],
    "权威快照的持久行应收编临时流式行"
  );
  const last = diags.at(-1) || {};
  assert.ok(Number.isFinite(last.terminalToAbsorbMs),
    `临时 assistant 身份换持久 id 后必须完成收编，实际 terminalToAbsorbMs=${last.terminalToAbsorbMs}`);
  assert.equal(last.unsettledShown || 0, 0,
    "已完成收编的回合不得累计 unsettledShown");
});

test("终态 snapshot.changed 被 revision floor 吞掉时，终态 chat.changed 仍强制收敛", async () => {
  const diags = [];
  const finalSnap = snapshot(10, { conversation: finalConversation(), running: false });
  const client = createGUIClient({
    loadSnapshot: async () => finalSnap,
    onSnapshot() {},
    onIncremental() {},
    onDiag: stats => diags.push({ ...stats }),
    onTurnUnsettled: () => {},
    onError: error => { throw error; },
    terminalChatWaitMs: 150,
    terminalChatPollMs: 50,
    terminalReconcileRetries: 1,
    terminalReconcileDelayMs: 5
  });

  // 基线已经抬到 revision floor=10：随后 revision<=10 的 message.added/delta 与
  // 终态 snapshot.changed 都会被陈旧过滤吞掉；只有终态 chat.changed（revision=0）
  // 能触发一次权威刷新把持久行收编回来。
  await client.acceptBaseline(snapshot(10, { running: true }));
  assert.equal(client.beginSubmission("submit-first", "草稿首句"), true);
  client.confirmSubmission("submit-first", { queued: false });

  await client.handleEvent(event(1, 10, "message.added", {
    id: `turn:${TURN}:assistant`,
    role: "assistant",
    turn_id: TURN
  }));
  await client.handleEvent(event(2, 10, "message.delta", {
    message_id: `turn:${TURN}:assistant`,
    delta: "收到：草稿首句"
  }));
  await client.handleEvent(event(3, 10, "snapshot.changed"));
  await client.handleEvent(event(4, 0, "chat.changed", { running: false, request_id: TURN }));

  await new Promise(resolve => setTimeout(resolve, 250));

  assert.deepEqual(
    client.current().conversation.map(m => [m.role, m.content]),
    [["user", "草稿首句"], ["assistant", "收到：草稿首句"]],
    "revision floor 吞掉终态 snapshot.changed 时，终态 chat.changed 必须强制刷新收敛出最终行"
  );
  const last = diags.at(-1) || {};
  assert.ok(Number.isFinite(last.terminalToAbsorbMs),
    "强制收敛后 live turn 必须完成收编（terminalToAbsorbMs 为数值）");
});

test("终态对账宽限轮询不得阻塞事件链上的后续事件", async () => {
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      // 权威行始终缺席：对账进入宽限轮询，验证它不占用 eventChain。
      return snapshot(1, { conversation: [], running: false });
    },
    onSnapshot() {},
    onIncremental() {},
    onDiag() {},
    onTurnUnsettled: () => {},
    sessionEvents: async () => ({ events: [] }),
    onError: error => { throw error; },
    terminalChatWaitMs: 300,
    terminalChatPollMs: 100,
    terminalReconcileRetries: 0
  });

  await client.acceptBaseline(snapshot(1));
  await client.handleEvent(event(1, 2, "turn.started", { turn_id: TURN, input: "首轮输入" }));
  await client.handleEvent(event(2, 3, "item.delta", { turn_id: TURN, delta: "流式" }));
  await client.handleEvent(event(3, 4, "chat.changed", { running: false }));

  // 终态对账已在宽限轮询中；下一条实时事件必须马上被处理，而不是等 300ms 宽限结束。
  let settled = false;
  const processed = client.handleEvent(event(4, 5, "chat.changed", {
    running: true,
    request_id: "turn-second"
  }, "turn-second")).then(() => { settled = true; });
  await Promise.race([
    processed,
    new Promise(resolve => setTimeout(resolve, 80))
  ]);
  assert.equal(settled, true,
    "终态对账挂在 eventChain 上会阻塞后续实时事件；宽限轮询期间事件必须继续被应用");
  assert.equal(client.current().chat.running, true,
    "后续 chat.changed 必须落地（界面不能停在上一回合的等待态）");
});
