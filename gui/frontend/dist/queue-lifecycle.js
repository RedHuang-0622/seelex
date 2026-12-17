// queue-lifecycle.js — 队列整批提交（QueueCommit）的 pending 生命周期判据。
//
// 两段队列（docs/2026-12-11-queue-lifecycle-and-subagent-observability/plan.md §1.2）：
//   编辑队列（queued，前端本地事实）→ QueueCommit → 就绪队列（服务端权威、append-only）。
// 本模块只管两段之间的**提交回执桥接窗口**：一条经 QueueCommit 发出的输入，回执到达
// 前是就绪段的乐观桥接行；回执确认后仍不能撤掉——权威队列/合并用户行还没投影过来，
// 提前撤就会在「编辑队列已清空 → 权威队列未到」之间出现内容消失的空窗（2026-12-17
// 用户报告的「发送后新一轮内容消失」根因之一）。回执确认后它进入对话区成为 pending
// 用户行，直到权威用户行按 client_msg_ids 认领它才消失。
//
// 生命周期（唯一判据，不持有状态、零依赖、不 import 桥面）：
//   inflight  queueCommit 已发出、回执未到 → 就绪段乐观桥接行（optimistic_queue_items）
//   queued    回执 accepted、权威未认领     → 对话区 pending 用户行（pending_queue: true）
//   claimed   权威用户行按 client_msg_ids 认领 → 由 client-state 移出 pending 并收编
//   cancelled 提交失败 / 会话切换            → 由 client-state 移出 pending（无残留）
//
// 这里只回答「这条 pending 现在画在哪、pending 标识是什么」；身份认领唯一判据仍是
// client-state.js 的 claimPendingByIdentity（只认 client_msg_id 命中权威集合）。

// QUEUE_PENDING_BADGE 是对话区 pending 标识的唯一词表：渲染层（components.js）写
// data-pending-queue + 文案，conversation-view.js 的领养守卫按同一 selector 判断标识
// 是否变化（标识消失时整行换代，绝不残留到权威行上）。
export const QUEUE_PENDING_BADGE = Object.freeze({
  text: "排队中",
  title: "已发送，等待本轮结束后进入上下文",
  selector: '[data-pending-queue="true"]'
});

// createQueueCommitPending 造一条「commit 已发出、回执未到」的 pending 条目。
// 空身份或空正文不是一条输入，返回 null（与编辑队列/提交契约同一口径）。
export function createQueueCommitPending({
  clientMsgID = "",
  content = "",
  sessionID = "",
  submittedAt = 0,
  documents = [],
  images = []
} = {}) {
  const id = String(clientMsgID || "").trim();
  const text = String(content ?? "");
  if (!id || text.trim() === "") return null;
  return {
    clientMsgID: id,
    text,
    sessionID: String(sessionID || ""),
    submittedAt: Number(submittedAt) || 0,
    documents: attachmentList(documents),
    images: attachmentList(images),
    // queued=true：commit 出去的输入进的就是就绪队列（append-only），不再有
    // 「它到底排不排队」的中间态。
    queued: true,
    queuedConfirmed: false,
    queueCommit: true
  };
}

// confirmQueueCommitPending 是提交回执的**唯一迁移**：只把条目标记为回执已确认，
// 条目本身保留（留给权威队列项/合并用户行认领）。重复确认返回 null（幂等，不再
// 产生第二次迁移）；非 queueCommit 条目不由本模块接管。
export function confirmQueueCommitPending(entry) {
  if (!entry || entry.queueCommit !== true) return null;
  if (entry.queuedConfirmed === true) return null;
  return { ...entry, queued: true, queuedConfirmed: true };
}

// queueCommitPendingSurface 判定这条 pending 现在应画在哪个表面：
//   "queue-optimistic"      回执未到 → 就绪段乐观桥接行（只读、无编辑动作）
//   "conversation-pending"  回执已确认、权威未认领 → 对话区 pending 用户行
//   ""                      非 queueCommit 条目 / 已取消（由各自的既有路径处理）
export function queueCommitPendingSurface(entry) {
  if (!entry || entry.queueCommit !== true || entry.cancelled === true) return "";
  if (!String(entry.clientMsgID || "").trim()) return "";
  return entry.queuedConfirmed === true ? "conversation-pending" : "queue-optimistic";
}

// queueCommitPendingConversationRow 把「回执已确认、权威未认领」的条目折成对话区
// 乐观用户行：id 用既有乐观行前缀 client:<clientMsgID>（conversation-view 的
// identitySwapCandidate 据此按同文领养权威行，不整行闪一下）；pending_queue 是
// 渲染层画 pending 标识的判据，权威认领（条目移出 pending）即自然消失。
export function queueCommitPendingConversationRow(entry) {
  if (queueCommitPendingSurface(entry) !== "conversation-pending") return null;
  const row = {
    id: `client:${entry.clientMsgID}`,
    role: "user",
    content: entry.text,
    client_msg_ids: [entry.clientMsgID],
    optimistic_client_msg_id: entry.clientMsgID,
    pending_queue: true
  };
  if (entry.documents?.length) row.documents = attachmentList(entry.documents);
  if (entry.images?.length) row.images = attachmentList(entry.images);
  return row;
}

function attachmentList(value) {
  return (Array.isArray(value) ? value : [])
    .filter(item => String(item?.ref ?? "") !== "")
    .map(item => ({ ...item }));
}
