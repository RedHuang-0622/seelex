import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// ── 编辑队列（queued 态）：前端本地事实 ─────────────────────────────────
//
// 两段队列（设计稿 docs/2026-12-11-queue-lifecycle-and-subagent-observability/plan.md
// §1.2）：编辑队列在前端（可排序、可退回编辑、可删除，**全程不打后端**），就绪队列在
// 服务端（权威、append-only）。这份用例把编辑队列这一半钉死：追加 / 拖拽换序 /
// ↑↓ / 退回编辑 / 删除 / 整批取出，且**全程零 invoke**（设计稿缺陷 D4）。

const source = await readFile(new URL("./edit-queue.js", import.meta.url), "utf8");
const {
  EDIT_QUEUE_LIMIT,
  createEditQueue,
  createEditQueueItem,
  editQueueAppend,
  editQueueStep,
  editQueueMove,
  editQueueDropTarget,
  editQueueRemove,
  editQueueRecall,
  editQueueTakeAll,
  editQueueCommitItems,
  renderEditQueueSegment
} = await import("./edit-queue.js");

function entry(id, content) {
  return createEditQueueItem({ clientMsgID: id, content });
}

test("编辑队列的 store 是纯本地的：全链路零 invoke", () => {
  let invokes = 0;
  globalThis.invoke = () => { invokes += 1; throw new Error("编辑队列不得打后端"); };
  try {
    const queue = createEditQueue();
    queue.append(entry("c-1", "第一条"));
    queue.append(entry("c-2", "第二条"));
    queue.append(entry("c-3", "第三条"));
    queue.step("down", 0);
    queue.move(2, 0);
    queue.recall(0);
    queue.remove(0);
    queue.takeAll();
  } finally {
    delete globalThis.invoke;
  }
  assert.equal(invokes, 0, "编辑队列的任何操作都不得触发后端调用");
  assert.equal(source.includes("invoke("), false, "edit-queue.js 不得出现任何 invoke 调用");
  // 桥面方法名（带引号的调用面）一个都不许出现：编辑队列只活在本地。
  for (const port of ["ReorderQueuedInput", "RecallQueuedInput", "QueueCommit", "SubmitToSession"]) {
    assert.equal(
      new RegExp(`["']${port}["']`).test(source),
      false,
      `edit-queue.js 不得引用后端端口 ${port}`
    );
  }
});

test("追加：条目按进入顺序排好，正文与身份一起带进来", () => {
  const items = editQueueAppend(editQueueAppend([], entry("c-1", "第一条")), entry("c-2", "第二条"));
  assert.deepEqual(items.map(item => item.clientMsgID), ["c-1", "c-2"]);
  assert.deepEqual(items.map(item => item.content), ["第一条", "第二条"]);
  // 空正文不是一条输入（与提交口径一致：附件为空、正文为空 = 什么都没发生）。
  assert.equal(editQueueAppend([], entry("c-3", "   ")).length, 0);
  // 队列上限：超限不再收（前端不静默丢用户的输入）。
  const many = Array.from({ length: EDIT_QUEUE_LIMIT }, (_, index) => entry(`c-${index}`, `第${index}条`));
  assert.equal(editQueueAppend(many, entry("c-overflow", "再多一条")).length, EDIT_QUEUE_LIMIT);
});

test("↑ / ↓ 换序：只动一条，边界动作不动", () => {
  const items = [entry("c-1", "A"), entry("c-2", "B"), entry("c-3", "C")];
  const down = editQueueStep(items, "down", 0);
  assert.equal(down.moved, true);
  assert.deepEqual(down.items.map(item => item.clientMsgID), ["c-2", "c-1", "c-3"]);
  const up = editQueueStep(items, "up", 2);
  assert.equal(up.moved, true);
  assert.deepEqual(up.items.map(item => item.clientMsgID), ["c-1", "c-3", "c-2"]);
  // 边界：首行不能上移、末行不能下移——不产生一次假搬家。
  assert.equal(editQueueStep(items, "up", 0).moved, false);
  assert.equal(editQueueStep(items, "down", 2).moved, false);
  // 非法下标与非法动作一律拒绝。
  assert.equal(editQueueStep(items, "up", 3).moved, false);
  assert.equal(editQueueStep(items, "up", -1).moved, false);
  assert.equal(editQueueStep(items, "up", 0.5).moved, false);
  assert.equal(editQueueStep(items, "recall", 0).moved, false);
});

test("拖拽换序：落点换算与 ↑↓ 共用一份语义，非法落点不动", () => {
  // 落点是**插入缝**（第 hoverIndex 条的上半 / 下半），to 是条目最终落到的位置。
  assert.deepEqual(editQueueDropTarget(0, 1, 4, true), { from: 0, to: 1 });
  assert.deepEqual(editQueueDropTarget(0, 2, 4, true), { from: 0, to: 2 });
  assert.deepEqual(editQueueDropTarget(3, 1, 4, false), { from: 3, to: 1 });
  assert.deepEqual(editQueueDropTarget(3, 1, 4, true), { from: 3, to: 2 });
  assert.deepEqual(editQueueDropTarget(2, 0, 3, false), { from: 2, to: 0 });
  // 原地落下不产生搬家。
  assert.equal(editQueueDropTarget(0, 1, 3, false), null);
  assert.equal(editQueueDropTarget(1, 1, 3, true), null);
  // 越界与非整数一律拒绝。
  assert.equal(editQueueDropTarget(-1, 0, 3, false), null);
  assert.equal(editQueueDropTarget(0, 3, 3, false), null);
  assert.equal(editQueueDropTarget(0.5, 1, 3, false), null);
  assert.equal(editQueueDropTarget(0, Number.NaN, 3, false), null);

  const items = [entry("c-1", "A"), entry("c-2", "B"), entry("c-3", "C")];
  const moved = editQueueMove(items, 2, 0);
  assert.equal(moved.moved, true);
  assert.deepEqual(moved.items.map(item => item.clientMsgID), ["c-3", "c-1", "c-2"]);
  assert.equal(editQueueMove(items, 0, 0).moved, false);
  assert.equal(editQueueMove(items, -1, 1).moved, false);
  assert.equal(editQueueMove(items, 0, 9).moved, false);
});

test("退回编辑 / 删除：条目离开编辑队列，原文与身份一起交回", () => {
  const items = [entry("c-1", "A"), entry("c-2", "B")];
  const recalled = editQueueRecall(items, 0);
  assert.equal(recalled.recalled.clientMsgID, "c-1");
  assert.equal(recalled.recalled.content, "A");
  assert.deepEqual(recalled.items.map(item => item.clientMsgID), ["c-2"]);
  const removed = editQueueRemove(items, 1);
  assert.equal(removed.removed.clientMsgID, "c-2");
  assert.deepEqual(removed.items.map(item => item.clientMsgID), ["c-1"]);
  // 越界删除不改变队列。
  assert.deepEqual(editQueueRemove(items, 5).items.map(item => item.clientMsgID), ["c-1", "c-2"]);
  assert.equal(editQueueRemove(items, 5).removed, null);
});

test("整批取出：一次拿光，顺序保持，取完队列为空", () => {
  const items = [entry("c-1", "A"), entry("c-2", "B"), entry("c-3", "C")];
  const taken = editQueueTakeAll(items);
  assert.deepEqual(taken.taken.map(item => item.clientMsgID), ["c-1", "c-2", "c-3"]);
  assert.deepEqual(taken.items, []);
});

test("整批提交载荷就是后端契约形状（client_msg_id / content / image_refs / document_refs）", () => {
  const items = [
    createEditQueueItem({ clientMsgID: "c-1", content: "A", imageRefs: ["img-1"], documentRefs: [] }),
    createEditQueueItem({ clientMsgID: "c-2", content: "B" })
  ];
  assert.deepEqual(editQueueCommitItems(items), [
    { client_msg_id: "c-1", content: "A", image_refs: ["img-1"], document_refs: [] },
    { client_msg_id: "c-2", content: "B", image_refs: [], document_refs: [] }
  ]);
});

test("store 是唯一入口：每一步都返回新的条目数组，调用方拿不到内部引用", () => {
  const queue = createEditQueue();
  queue.append(entry("c-1", "A"));
  queue.append(entry("c-2", "B"));
  assert.deepEqual(queue.items.map(item => item.clientMsgID), ["c-1", "c-2"]);
  queue.step("down", 0);
  assert.deepEqual(queue.items.map(item => item.clientMsgID), ["c-2", "c-1"]);
  assert.equal(queue.size(), 2);
  queue.takeAll();
  assert.equal(queue.size(), 0);
});

test("编辑段渲染：拖拽把手 + ↑↓ + 退回编辑 + 删除，正文单行、身份在 data 上", () => {
  const html = renderEditQueueSegment([entry("c-1", "**第一条**"), entry("c-2", "第二条")]);
  assert.equal((html.match(/data-queue-action="up"/g) || []).length, 2);
  assert.equal((html.match(/data-queue-action="down"/g) || []).length, 2);
  assert.equal((html.match(/data-queue-action="recall"/g) || []).length, 2);
  assert.equal((html.match(/data-queue-action="remove"/g) || []).length, 2);
  assert.equal((html.match(/data-queue-drag="/g) || []).length, 2);
  assert.match(html, /data-queue-edit-index="0"/);
  assert.match(html, /data-queue-edit-index="1"/);
  // 正文是纯文本（markdown 标记原样显示，标签一律逃逸）。
  assert.match(html, /\*\*第一条\*\*/);
  // 编辑段的条目**没有**后端下标：就绪队列才是服务端权威，编辑段的下标只在本段内有效。
  assert.doesNotMatch(html, /data-queue-index=/);
});
