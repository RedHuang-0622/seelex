import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// 队列叠的**重画判据**（chat-view.js `messageQueueSignature`）必须把「这一条是乐观行还是
// 权威行」和它的身份算进去：同一条正文从乐观翻成权威时，可操作的下标空间变了，DOM 必须
// 重画。否则队列条停在旧形态——旧形态的按钮按下标打后端，正是 queued input index out of
// range 的一处来源（越界回归见 queue-edit.test.mjs）。

function dataURL(source) {
  return `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`;
}

const chatSource = (await readFile(new URL("./chat-view.js", import.meta.url), "utf8"))
  .replace('"./components.js"', `"${dataURL("export function renderConversationModel() { return { items: [] }; } export function renderConversationLoading() { return ''; } export function renderMessageQueue() { return ''; }")}"`)
  .replace('"./compaction-format.js"', `"${dataURL("export function conversationCompactionAnchor() { return null; }")}"`)
  .replace('"./activity-status.js"', `"${dataURL("export function deriveActivityStatus() { return null; } export function renderActivityBanner() { return ''; }")}"`)
  .replace('"./protocol.js"', `"${dataURL("export function historyWindowed() { return false; }")}"`);
const { messageQueueSignature } = await import(dataURL(chatSource));

test("queue signature 区分乐观行与权威行（同正文换形态必须重画）", () => {
  const authoritative = { content: "next", client_msg_ids: ["c-1"] };
  const optimistic = { content: "next", client_msg_ids: ["c-1"], optimistic: true };

  assert.notEqual(
    messageQueueSignature({ input_queue_items: [authoritative] }),
    messageQueueSignature({ input_queue_items: [optimistic] }),
    "权威 → 乐观必须换签名"
  );
  // 反向同理：乐观 → 权威不换签名的话，行会一直停在「没有后端下标」的旧 DOM 上。
  assert.notEqual(
    messageQueueSignature({ input_queue_items: [optimistic, authoritative] }),
    messageQueueSignature({ input_queue_items: [authoritative, authoritative] }),
    "乐观 → 权威必须换签名"
  );
});

test("queue signature 对纯字符串投影保持稳定，正文变化仍然换签名", () => {
  assert.equal(messageQueueSignature({ input_queue: ["a"] }), messageQueueSignature({ input_queue: ["a"] }));
  assert.notEqual(messageQueueSignature({ input_queue: ["a"] }), messageQueueSignature({ input_queue: ["a", "b"] }));
  assert.notEqual(messageQueueSignature({ input_queue: ["a"] }), messageQueueSignature({ input_queue: ["b"] }));
  assert.equal(messageQueueSignature({}), "0|");
});
