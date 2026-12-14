import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { deriveActivityStatus } from "./activity-status.js";
import { createGUIClient } from "./client-state.js";
import { createEditQueue, createEditQueueItem, renderEditQueueSegment } from "./edit-queue.js";
import { applyEvent } from "./protocol.js";

// ── 队列两段生命周期 + 发送反馈 + 事件流停滞 回归门禁（Red Tests）──────────
//
// 本测试文件钉住 2026-12-15 实测暴露的 5 类核心回归，防止后续性能优化把关键
// 状态反馈、队列隔离或实时事件通道静默优化掉：
//   R1: 编辑队列（queued）必须有显式提交按钮，且非运行态也能把编辑队列提交到后端
//   R2: 编辑队列必须按 sessionID 隔离，切会话不得把 A 会话的队列带到 B 会话
//   R3: 空闲发送（beginSubmission / confirmSubmission）必须立刻有可见状态反馈，
//       不得停在「就绪」且无活动带
//   R4: 第二轮同文提交不得被陈旧回声当场吞掉；上一轮旧 assistant 文本不得在新回合
//       running 期间被误判为 "Generating…"
//   R5: 同 revision 内的增量事件（chat.changed / message.added / message.delta /
//       turn.started）不得被 snapshotRevisionFloor 静默吞掉导致前端停滞

const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");

function baseSnapshot(overrides = {}) {
  return {
    protocol_version: 1,
    revision: 10,
    conversation_revision: 10,
    session: { id: "sess-1", name: "测试会话", status: "idle" },
    chat: { running: false, request_id: "", queued_count: 0, input_queue: [], input_queue_items: [] },
    conversation: [
      { id: "u-1", role: "user", turn_id: "turn-1", content: "咋说" },
      { id: "a-1", role: "assistant", turn_id: "turn-1", content: "第一轮的完整回复内容" }
    ],
    runtime: {},
    ...overrides
  };
}

test("R1-1: 编辑队列头部必须渲染显式的提交按钮（用户不能只能靠猜右下角发送键）", () => {
  const html = renderEditQueueSegment([
    createEditQueueItem({ clientMsgID: "eq-1", content: "待提交的第一条消息" })
  ]);
  assert.match(
    html,
    /data-queue-action="commit"/,
    "编辑段头部必须提供显式的提交队列按钮（data-queue-action=\"commit\"）"
  );
});

test("R1-2: 空闲态（chat.running=false）时编辑队列仍可被提交，不得锁死在 running===true 分支", () => {
  // 检查 submitComposerInput：commitQueue===true 且 editQueue 非空时，不能只在 chat.running===true 内处理
  const fnMatch = appSource.match(/async function submitComposerInput\([\s\S]*?\n\}/);
  assert.ok(fnMatch, "app.js 应包含 submitComposerInput");
  const body = fnMatch[0];
  const runningGate = body.indexOf("client.current()?.chat?.running === true");
  const commitCall = body.indexOf("commitEditQueueToReadyQueue()");
  assert.ok(runningGate >= 0 && commitCall >= 0, "应存在 running 判断与 commitEditQueueToReadyQueue 调用");
  // 若 editQueue.size() > 0 的提交入口被完全包在 running === true 里面，则回合结束后队列永远发不出去
  const commitOutsideRunning = /if\s*\([^)]*editQueue\.size\(\)\s*>\s*0[\s\S]*?commitEditQueueToReadyQueue\(\)/.test(body)
    && body.indexOf("editQueue.size()") < runningGate;
  assert.equal(
    commitOutsideRunning,
    true,
    "当 editQueue 非空且用户触发提交时，即使 chat.running 已变为 false 也必须允许提交编辑队列"
  );
});

test("R2-1: editQueue 按 sessionID 隔离，切会话不串台、切回原会话不丢失", () => {
  const queue = createEditQueue();
  assert.equal(
    typeof queue.setSession,
    "function",
    "createEditQueue 必须提供 setSession(sessionID) 以按会话分桶隔离编辑队列"
  );
  queue.setSession("sess-A");
  queue.append(createEditQueueItem({ clientMsgID: "a-1", content: "属于会话 A" }));
  assert.equal(queue.size(), 1);

  queue.setSession("sess-B");
  assert.equal(queue.size(), 0, "切到会话 B 后不得看到会话 A 的编辑队列");

  queue.setSession("sess-A");
  assert.equal(queue.size(), 1, "切回会话 A 后原编辑队列应保留");
  assert.equal(queue.items[0].content, "属于会话 A");
});

test("R2-2: app.js 会话切换（syncComposerSession）必须同步切换 editQueue 归属", () => {
  const fnMatch = appSource.match(/function syncComposerSession\([\s\S]*?\n\}/);
  assert.ok(fnMatch, "app.js 应包含 syncComposerSession");
  assert.match(
    fnMatch[0],
    /editQueue\.setSession\(/,
    "syncComposerSession 在切换会话时必须调用 editQueue.setSession(sessionID)"
  );
});

test("R3: 空闲发送（beginSubmission + confirmSubmission）必须立刻给出可见活跃状态，不得停在就绪无状态", () => {
  const emitted = [];
  const client = createGUIClient({
    loadSnapshot: async () => baseSnapshot(),
    onSnapshot: () => {},
    onIncremental: (snap, kind) => emitted.push({ snap, kind }),
    onError: () => {}
  });
  client.acceptSnapshot(baseSnapshot());

  // 刚按下发送：已有历史的活跃会话应显示 Waiting…（绝不误报 Starting session…）
  client.beginSubmission("submit-2", "你会如何评价这个codingagent");
  const afterBegin = client.current();
  const statusAfterBegin = deriveActivityStatus({ snapshot: afterBegin, streamPhase: "waiting" });
  assert.equal(
    statusAfterBegin.active,
    true,
    "刚发送输入时（beginSubmission 后）必须立刻显示活跃状态，不能停在 idle/无状态显示"
  );
  assert.equal(
    statusAfterBegin.label,
    "Waiting…",
    "已有历史的活跃会话发送新消息时应显示 Waiting…，不能误报 Starting session…"
  );

  // 后端返回非排队回执（已受理开轮），在 turn.started / chat.changed(running=true) 到达前仍需保持活跃态
  client.confirmSubmission("submit-2", { queued: false, turnID: "turn-2" });
  const afterConfirm = client.current();
  const statusAfterConfirm = deriveActivityStatus({ snapshot: afterConfirm, streamPhase: "waiting" });
  assert.equal(
    statusAfterConfirm.active,
    true,
    "confirmSubmission(queued=false) 确认已开轮后，在首帧事件到达前必须维持活跃状态"
  );
  assert.equal(statusAfterConfirm.label, "Waiting…");
  client.cancelSubmission("submit-2");
});

test("R4-1: 第二轮发送与历史同文的消息时，beginSubmission 不得被陈旧回声回收当场吞掉", () => {
  const client = createGUIClient({
    loadSnapshot: async () => baseSnapshot(),
    onSnapshot: () => {},
    onIncremental: () => {},
    onError: () => {}
  });
  // baseSnapshot 的历史中已有一条 user 消息 "咋说"
  client.acceptSnapshot(baseSnapshot());

  // 第二轮再次发送 "咋说"
  client.beginSubmission("submit-repeat-2", "咋说");
  const userRows = (client.current()?.conversation || []).filter(
    msg => msg.role === "user" && msg.content === "咋说"
  );
  assert.equal(
    userRows.length,
    2,
    "第二轮新提交的同文输入不得被陈旧回声回收当场删掉（应保留历史行 + 新乐观行共 2 条）"
  );
});

test("R4-2: 新回合 running 期间若新 user 行尚未到位，不得把上一轮旧 assistant 正文误判为 Generating…", () => {
  const status = deriveActivityStatus({
    snapshot: baseSnapshot({
      chat: { running: true, request_id: "turn-2", queued_count: 0 }
      // 注意：conversation 尾部仍是 turn-1 的 assistant 回复（a-1, turn_id="turn-1"）
    }),
    streamPhase: "waiting"
  });
  assert.notEqual(
    status.label,
    "Generating…",
    "turn-2 尚未产生任何本轮 assistant 内容，不得拿 turn-1 的旧回复显示 Generating…"
  );
  assert.equal(status.label, "Waiting…");
});

test("R5: 同 revision 的实时增量事件不得被 snapshotRevisionFloor 静默吞掉导致前端停滞", () => {
  const snap = baseSnapshot({ revision: 10 });
  const chatChangedEvent = {
    protocol_version: 1,
    delivery_seq: 1,
    revision: 10,
    session_id: "sess-1",
    kind: "chat.changed",
    payload: JSON.stringify({ running: true, request_id: "turn-2", queued_count: 0 })
  };

  const result = applyEvent(snap, chatChangedEvent, 0, 10);
  assert.equal(
    result.changed,
    "chat.changed",
    "同一 revision 下的 chat.changed 实时增量事件不得被 snapshotRevisionFloor 静默吞掉"
  );
  assert.equal(result.snapshot?.chat?.running, true, "chat.running 应被更新为 true");
});
