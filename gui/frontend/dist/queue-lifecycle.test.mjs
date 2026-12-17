import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  QUEUE_PENDING_BADGE,
  confirmQueueCommitPending,
  createQueueCommitPending,
  queueCommitPendingConversationRow,
  queueCommitPendingSurface
} from "./queue-lifecycle.js";
import { canAdoptMessageRow } from "./conversation-view.js";

// ── 队列整批提交的 pending 生命周期（纯判据）────────────────────────────────
//
// 背景（2026-12-17 用户报告「消息队列发送后整屏刷新、新一轮内容消失」）：
// QueueCommit 回执只是「后端已收下这一批」，不等于权威队列/用户行已投影到前端。
// 旧实现收到回执就把 pending 条目 splice 掉，编辑队列又已清空，三个位置都没有这批
// 输入 → 必现空窗。修复后的唯一生命周期：
//   inflight  （commit 已发出、回执未到）→ 就绪段乐观桥接行
//   queued    （回执已确认、权威未认领）→ 对话区 pending 用户行（pending_queue: true）
//   claimed   （权威用户行按 client_msg_ids 认领）→ 撤 pending，只留权威行
//   cancelled （提交失败 / 切会话）→ 撤 pending
// 本文件钉住这段判据的纯函数与渲染层领养守卫（均落在本批独占文件内）。

test("queue-lifecycle 零依赖：不 import 任何模块，也不碰桥面", async () => {
  const raw = await readFile(new URL("./queue-lifecycle.js", import.meta.url), "utf8");
  const source = raw.replace(/\/\*[\s\S]*?\*\//g, "").replace(/(^|\s)\/\/[^\n]*/g, "$1");
  assert.equal(/\bimport\s/.test(source), false, "queue-lifecycle.js 必须零依赖（契约/判定层）");
  assert.equal(source.includes("invoke("), false, "纯判据不得调用桥面");
  for (const port of ["QueueCommit", "SubmitToSession"]) {
    assert.equal(new RegExp(`["']${port}["']`).test(source), false, `纯判据不得引用端口 ${port}`);
  }
});

test("createQueueCommitPending 造出 inflight 条目；空身份/空正文返回 null", () => {
  const entry = createQueueCommitPending({
    clientMsgID: "c-1", content: "整批提交", sessionID: "s-1", submittedAt: 123,
    documents: [{ ref: "d-1" }], images: [{ ref: "i-1" }]
  });
  assert.equal(entry.clientMsgID, "c-1");
  assert.equal(entry.text, "整批提交");
  assert.equal(entry.sessionID, "s-1");
  assert.equal(entry.submittedAt, 123);
  assert.equal(entry.queued, true);
  assert.equal(entry.queuedConfirmed, false);
  assert.equal(entry.queueCommit, true);
  assert.deepEqual(entry.documents, [{ ref: "d-1" }]);
  assert.deepEqual(entry.images, [{ ref: "i-1" }]);
  assert.equal(queueCommitPendingSurface(entry), "queue-optimistic");
  assert.equal(createQueueCommitPending({ clientMsgID: "", content: "x" }), null);
  assert.equal(createQueueCommitPending({ clientMsgID: "c-2", content: "   " }), null);
  assert.equal(createQueueCommitPending(), null);
});

test("confirmQueueCommitPending 是唯一回执迁移：只确认不删除，重复确认幂等", () => {
  const entry = createQueueCommitPending({ clientMsgID: "c-1", content: "A", sessionID: "s-1", submittedAt: 1 });
  const confirmed = confirmQueueCommitPending(entry);
  assert.notEqual(confirmed, entry, "纯函数不得就地改入参");
  assert.equal(confirmed.queuedConfirmed, true);
  assert.equal(confirmed.queued, true);
  assert.equal(confirmed.text, "A");
  assert.equal(queueCommitPendingSurface(confirmed), "conversation-pending");
  assert.equal(confirmQueueCommitPending(confirmed), null, "重复确认不产生第二次迁移");
  assert.equal(confirmQueueCommitPending(null), null);
  assert.equal(confirmQueueCommitPending({ clientMsgID: "x", text: "x" }), null, "非 queueCommit 条目不由本模块接管");
  assert.equal(queueCommitPendingSurface({ clientMsgID: "x", queued: true }), "");
  assert.equal(queueCommitPendingSurface(null), "");
});

test("queueCommitPendingConversationRow 只在回执确认后产出对话区 pending 行（身份/标识/附件齐备）", () => {
  const entry = createQueueCommitPending({
    clientMsgID: "c-9", content: "整批提交", sessionID: "s-1", submittedAt: 1,
    documents: [{ ref: "d-1", name: "a.txt" }], images: [{ ref: "i-1" }]
  });
  assert.equal(queueCommitPendingConversationRow(entry), null, "回执未到不得进对话区");
  const confirmed = confirmQueueCommitPending(entry);
  const row = queueCommitPendingConversationRow(confirmed);
  assert.deepEqual(row, {
    id: "client:c-9",
    role: "user",
    content: "整批提交",
    client_msg_ids: ["c-9"],
    optimistic_client_msg_id: "c-9",
    pending_queue: true,
    documents: [{ ref: "d-1", name: "a.txt" }],
    images: [{ ref: "i-1" }]
  });
  assert.notEqual(row.documents, entry.documents, "附件必须复制，调用方拿不到内部引用");
  assert.equal(queueCommitPendingConversationRow({ clientMsgID: "x", queued: true }), null);
});

test("pending 标识词表只有一份：标签/提示/选择器是冻结常量", () => {
  assert.equal(QUEUE_PENDING_BADGE.text, "排队中");
  assert.ok(QUEUE_PENDING_BADGE.title.includes("等待"));
  assert.equal(QUEUE_PENDING_BADGE.selector, '[data-pending-queue="true"]');
  assert.equal(Object.isFrozen(QUEUE_PENDING_BADGE), true);
});

function stubRow({ pending = null } = {}) {
  return {
    querySelector(selector) {
      if (selector === ".message-body") return { tagName: "DIV" };
      if (selector === ".message-documents" || selector === ".message-images") return null;
      if (selector === QUEUE_PENDING_BADGE.selector) return pending;
      return null;
    }
  };
}

test("领养守卫：pending 标识出现/消失/内容变化时禁止局部领养，标识不得残留到权威行", () => {
  const marker = { outerHTML: '<span class="queued-message-flag" data-pending-queue="true">排队中</span>' };
  const rowWith = stubRow({ pending: marker });
  const rowWithout = stubRow();
  assert.equal(canAdoptMessageRow(rowWith, rowWithout), false, "pending 标识消失必须整行换代（只 patch body 会把标识留在权威行上）");
  assert.equal(canAdoptMessageRow(rowWithout, rowWith), false);
  assert.equal(canAdoptMessageRow(rowWithout, rowWithout), true, "两边都没有 pending 标识时照常领养");
  assert.equal(canAdoptMessageRow(rowWith, stubRow({ pending: marker })), true);
  const changed = stubRow({ pending: { outerHTML: '<span data-pending-queue="true">其它</span>' } });
  assert.equal(canAdoptMessageRow(rowWith, changed), false, "标识内容变化同样不得领养");
});
