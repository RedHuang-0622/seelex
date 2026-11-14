import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { createGUIClient } from "./client-state.js";

const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");
const clientSource = await readFile(new URL("./client-state.js", import.meta.url), "utf8");

function snap(revision, { conversation = [], running = false } = {}) {
  return {
    protocol_version: 1,
    revision,
    session: { id: "session-banner" },
    conversation,
    chat: { running },
    runtime: {}
  };
}

const INPUT = "帮我把这段日志分类";
const STREAMED = "日志分为三类：…";

// 横幅误报（2026-11-13 QA run2 发现 3）：终态兜底在“权威投影没收编、但实时
// overlay 正在显示本轮内容”时也弹“内容未同步到界面”——与用户看到的画面
// 矛盾。reconcileTerminalTurn 必须把“overlay 是否正拿着本轮内容”作为事实
// （rowsVisible）交给 onTurnUnsettled，让横幅按事实说话。
test("overlay 仍持有本轮内容时，onTurnUnsettled 携带 rowsVisible=true", async () => {
  const unsettled = [];
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      // 终态后的权威快照：本轮行全部缺席（收编失败现场）。
      return snap(calls === 1 ? 1 : 9, { conversation: [], running: false });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onTurnUnsettled: payload => unsettled.push(payload),
    terminalChatWaitMs: 0,
    terminalReconcileRetries: 0,
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({ protocol_version: 1, delivery_seq: 1, revision: 2,
    request_id: "turn-b", session_id: "session-banner",
    kind: "turn.started", payload: { turn_id: "turn-b", input: INPUT } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 2, revision: 3,
    request_id: "turn-b", session_id: "session-banner",
    kind: "item.delta", payload: { turn_id: "turn-b", delta: STREAMED } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 3, revision: 4,
    request_id: "turn-b", session_id: "session-banner",
    kind: "chat.changed", payload: { running: false } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 4, revision: 5,
    session_id: "session-banner",
    kind: "snapshot.changed", payload: {} });

  // 对账已排到链尾（chatWait=0）：排空链再断言。
  await new Promise(resolve => setTimeout(resolve, 40));

  // overlay 仍在保护本轮内容（用户此刻看得到这两行）……
  const visibleRows = client.current().conversation
    .map(m => `${m.role}:${m.content}`);
  assert.ok(visibleRows.some(row => row.includes(STREAMED)),
    `overlay 应仍显示流式内容，实际：${visibleRows.join(" | ")}`);
  assert.equal(unsettled.length, 1, "终态兜底应恰好上报一次");
  assert.equal(unsettled[0].turnID, "turn-b");
  assert.equal(unsettled[0].rowsVisible, true,
    "overlay 正显示本轮内容时 rowsVisible 必须为 true（横幅据此不说“未同步”）");
});

// 反向：overlay 没有拿住任何正文（权威缺席、实时行也为空）时，rowsVisible=false，
// “尚未同步”这句才是真话。
test("overlay 未持有正文时，onTurnUnsettled 携带 rowsVisible=false", async () => {
  const unsettled = [];
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      return snap(calls === 1 ? 1 : 9, { conversation: [], running: false });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onTurnUnsettled: payload => unsettled.push(payload),
    terminalChatWaitMs: 0,
    terminalReconcileRetries: 0,
    onError: error => { throw error; }
  });
  await client.refresh();
  // 自举回合：只有一条空正文 assistant 占位（message.added 无 content）。
  await client.handleEvent({ protocol_version: 1, delivery_seq: 1, revision: 2,
    request_id: "turn-c", session_id: "session-banner",
    kind: "message.added", payload: { id: "assistant-p", role: "assistant", content: "" } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 2, revision: 3,
    request_id: "turn-c", session_id: "session-banner",
    kind: "chat.changed", payload: { running: false } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 3, revision: 4,
    session_id: "session-banner",
    kind: "snapshot.changed", payload: {} });

  // 对账已排到链尾（chatWait=0）：排空链再断言。
  await new Promise(resolve => setTimeout(resolve, 40));

  assert.equal(unsettled.length, 1, "终态兜底应恰好上报一次");
  assert.equal(unsettled[0].rowsVisible, false,
    "overlay 未持有正文时 rowsVisible 必须为 false");
});

// 源码断言：app.js 的横幅文案必须按 rowsVisible 分叉——overlay 正显示内容时
// 不再说“未同步到界面”；两个分支都要说“稍后会自动补齐”（QA：内容 30-50s 后
// 迟到自行恢复，旧文案与实际不符）。
test("app.js 横幅按 rowsVisible 分叉且两个分支都承认自动补齐", async () => {
  const handlerStart = appSource.indexOf("onTurnUnsettled:");
  assert.ok(handlerStart >= 0, "app.js 必须装配 onTurnUnsettled");
  const handler = appSource.slice(handlerStart, appSource.indexOf("onDiag:", handlerStart));
  assert.ok(handler.includes("rowsVisible"),
    "onTurnUnsettled 必须消费 rowsVisible（按画面事实分叉文案）");
  assert.match(handler, /稍后[会要].{0,6}自动/,
    "两个分支都必须说“稍后会自动补齐/落定”，不许只让用户重开会话");
  // rowsVisible=true 的分支不得出现“未同步到界面”。
  const visibleBranch = handler.split("rowsVisible").slice(1).join("rowsVisible");
  const truthfulBranch = handler.slice(handler.indexOf("?"), handler.indexOf(":"));
  assert.ok(!truthfulBranch.includes("未同步到界面"),
    "overlay 正显示内容时的文案不得声称“未同步到界面”");
});
