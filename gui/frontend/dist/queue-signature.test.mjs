import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// 队列叠的**重画判据**（chat-view.js `messageQueueSignature`）必须覆盖**两段**：
//   - 编辑段（前端本地队列，条目带 client_msg_id）；
//   - 就绪段（服务端权威队列 + 乐观桥接行）。
// 同一条正文从「乐观桥接（还没被后端确认）」翻成「权威队列项」时，条目形态变了，
// 队列叠必须重画——签名不变就会停在旧 DOM 上。

function dataURL(source) {
  return `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`;
}

const chatSource = (await readFile(new URL("./chat-view.js", import.meta.url), "utf8"))
  .replace('"./components.js"', `"${dataURL("export function renderConversationModel() { return { items: [] }; } export function renderConversationLoading() { return ''; } export function renderMessageQueue() { return ''; }")}"`)
  .replace('"./compaction-format.js"', `"${dataURL("export function conversationCompactionAnchor() { return null; }")}"`)
  .replace('"./activity-status.js"', `"${dataURL("export function deriveActivityStatus() { return null; } export function renderActivityBanner() { return ''; }")}"`)
  // 编辑队列（前端本地队列）是队列区的第一段：桩掉渲染入口，签名判据仍按真实语义测。
  // 但 queueCommitVisible（「提交」按钮可见性的唯一判据）必须是**真的那个**——签名就是
  // 按它决定要不要重画，桩掉它这条用例就成了自证。
  .replace('"./edit-queue.js"', `"${dataURL(`export { queueCommitVisible } from "${new URL("./edit-queue.js", import.meta.url).href}"; export function renderEditQueueSegment() { return ''; }`)}"`)
  .replace('"./protocol.js"', `"${dataURL("export function historyWindowed() { return false; }")}"`);
const { messageQueueSignature } = await import(dataURL(chatSource));

test("queue signature 覆盖编辑段：本地队列变了必须重画", () => {
  const empty = messageQueueSignature({ input_queue_items: [{ content: "ready" }] }, []);
  const withEdit = messageQueueSignature({ input_queue_items: [{ content: "ready" }] }, [
    { clientMsgID: "edit-1", content: "待提交" }
  ]);
  assert.notEqual(empty, withEdit, "编辑段多一条就必须换签名");
  assert.notEqual(
    withEdit,
    messageQueueSignature({ input_queue_items: [{ content: "ready" }] }, [
      { clientMsgID: "edit-1", content: "改了" }
    ]),
    "编辑段正文变了必须换签名"
  );
  assert.equal(
    withEdit,
    messageQueueSignature({ input_queue_items: [{ content: "ready" }] }, [
      { clientMsgID: "edit-1", content: "待提交" }
    ]),
    "编辑段没变不得换签名（否则每帧都重画）"
  );
});

test("queue signature 区分乐观桥接行与权威行（同正文换形态必须重画）", () => {
  const authoritative = { content: "next", client_msg_ids: ["c-1"] };
  const optimistic = { content: "next", client_msg_ids: ["c-1"], optimistic: true };

  assert.notEqual(
    messageQueueSignature({ input_queue_items: [authoritative] }),
    messageQueueSignature({ optimistic_queue_items: [optimistic] }),
    "权威 → 乐观桥接必须换签名"
  );
  // 反向同理：乐观桥接行出现 / 撤掉都必须换签名，否则就绪段会停在旧 DOM 上。
  assert.notEqual(
    messageQueueSignature({ input_queue_items: [authoritative] }),
    messageQueueSignature({ input_queue_items: [authoritative], optimistic_queue_items: [optimistic] }),
    "乐观桥接行出现必须换签名"
  );
  assert.notEqual(
    messageQueueSignature({ input_queue_items: [authoritative], optimistic_queue_items: [optimistic] }),
    messageQueueSignature({ input_queue_items: [authoritative] }),
    "乐观桥接行撤掉必须换签名"
  );
});

test("queue signature 对纯字符串投影保持稳定，正文变化仍然换签名", () => {
  assert.equal(messageQueueSignature({ input_queue: ["a"] }), messageQueueSignature({ input_queue: ["a"] }));
  assert.notEqual(messageQueueSignature({ input_queue: ["a"] }), messageQueueSignature({ input_queue: ["a", "b"] }));
  assert.notEqual(messageQueueSignature({ input_queue: ["a"] }), messageQueueSignature({ input_queue: ["b"] }));
  assert.equal(messageQueueSignature({}), "edit:0|#ready:0|");
});
