import { escapeHtml, icon, queueRowText, renderQueueSegmentHead } from "./components.js";

// edit-queue.js — 编辑队列（queued 态）的**本地** store 与渲染。
//
// 两段队列（设计稿 docs/2026-12-11-queue-lifecycle-and-subagent-observability/plan.md
// §1.2）：
//   - 编辑队列（queued）：前端本地事实。可排序、可退回编辑、可删除，**全程不打后端**。
//   - 就绪队列（pending）：服务端权威、append-only，只有 commit 入口能追加。
//
// 本文件是编辑队列的**唯一实现**：判据（追加 / ↑↓ 换序 / 拖拽落点 / 删除 / 退回编辑 /
// 整批取出 / 提交载荷）各只有一份，且**不持有任何传输依赖**——不 import 桥面、不调用
// invoke、不知道后端队列的存在。编辑段的下标只在本段内有效；就绪段没有下标。
//
// 形状约定：条目字段与后端契约 contract/protocol/queue_commit.go 的 QueueCommitItem 对齐
// （client_msg_id / content / image_refs / document_refs）；附件的 UI 附件（缩略图、
// 文件名）另存在 attachments / documents，退回编辑时才能把 chip 还原回输入框。

// EDIT_QUEUE_LIMIT 是编辑队列的条数上限：超过就不再收（前端不静默丢用户的输入）。
export const EDIT_QUEUE_LIMIT = 50;

// createEditQueueItem 造一条编辑队列条目。正文为空的不算一条输入（与提交口径一致：
// 没有正文也没有附件 = 什么都没发生）。
export function createEditQueueItem({
  clientMsgID = "",
  content = "",
  imageRefs = [],
  documentRefs = [],
  attachments = [],
  documents = []
} = {}) {
  return {
    clientMsgID: String(clientMsgID || ""),
    content: String(content ?? ""),
    imageRefs: listOf(imageRefs),
    documentRefs: listOf(documentRefs),
    attachments: Array.isArray(attachments) ? attachments.slice() : [],
    documents: Array.isArray(documents) ? documents.slice() : []
  };
}

function listOf(value) {
  return (Array.isArray(value) ? value : []).map(entry => String(entry ?? "")).filter(Boolean);
}

// editQueueAppend 追加一条（落在尾部）。空正文或超过上限时不收。
export function editQueueAppend(items, item) {
  const list = Array.isArray(items) ? items : [];
  if (!item || String(item.content ?? "").trim() === "") return list.slice();
  if (list.length >= EDIT_QUEUE_LIMIT) return list.slice();
  return [...list, item];
}

// editQueueStep 是 ↑ / ↓ 的**唯一判据**：把第 index 条挪一格。边界动作（首行上移 /
// 末行下移）与非法下标都不产生一次假搬家。
export function editQueueStep(items, action, index) {
  const list = Array.isArray(items) ? items : [];
  if (action !== "up" && action !== "down") return { items: list.slice(), moved: false, from: index, to: index };
  if (!Number.isInteger(index) || index < 0 || index >= list.length) return { items: list.slice(), moved: false, from: index, to: index };
  const to = action === "up" ? index - 1 : index + 1;
  if (to < 0 || to >= list.length) return { items: list.slice(), moved: false, from: index, to: index };
  return { ...editQueueMove(list, index, to), moved: true, from: index, to };
}

// editQueueMove 把第 from 条挪到第 to 位（拖拽换序的落点）。
export function editQueueMove(items, from, to) {
  const list = Array.isArray(items) ? items : [];
  if (!Number.isInteger(from) || !Number.isInteger(to)) return { items: list.slice(), moved: false };
  if (from < 0 || from >= list.length || to < 0 || to >= list.length || from === to) {
    return { items: list.slice(), moved: false };
  }
  const next = list.slice();
  const [moved] = next.splice(from, 1);
  next.splice(to, 0, moved);
  return { items: next, moved: true };
}

// editQueueDropTarget 把一次拖拽落点折算成 (from, to)。落点是**插入缝**：第 hoverIndex
// 条的上半 = 插到它前面，下半 = 插到它后面；to 是条目最终落到的位置（把条目抽出去
// 这一步会让缝之后的序号前移一位，所以 from 在缝前面时 to 要减 1）。原地落下返回 null：
// 不必产生一次真实搬家。
export function editQueueDropTarget(from, hoverIndex, length, after = false) {
  if (!Number.isInteger(from) || !Number.isInteger(hoverIndex) || !Number.isInteger(length)) return null;
  if (from < 0 || from >= length || hoverIndex < 0 || hoverIndex >= length) return null;
  const seam = after ? hoverIndex + 1 : hoverIndex;
  const to = from < seam ? seam - 1 : seam;
  if (to < 0 || to >= length || to === from) return null;
  return { from, to };
}

// editQueueRemove 删除一条（编辑队列的本地动作，不打后端）。
export function editQueueRemove(items, index) {
  const list = Array.isArray(items) ? items : [];
  if (!Number.isInteger(index) || index < 0 || index >= list.length) return { items: list.slice(), removed: null };
  const next = list.slice();
  const [removed] = next.splice(index, 1);
  return { items: next, removed };
}

// editQueueRecall 退回编辑：把一条移出编辑队列，原文与身份一起交回调用方（写回输入框）。
export function editQueueRecall(items, index) {
  const result = editQueueRemove(items, index);
  return { items: result.items, recalled: result.removed };
}

// editQueueTakeAll 整批取出（点发送键时把编辑队列整批交给后端 commit）。
export function editQueueTakeAll(items) {
  const list = Array.isArray(items) ? items : [];
  return { items: [], taken: list.slice() };
}

// editQueueCommitItems 把编辑队列条目折成后端契约 QueueCommitItem 的形状（整批保序）。
export function editQueueCommitItems(items) {
  return (Array.isArray(items) ? items : []).map(item => ({
    client_msg_id: String(item?.clientMsgID || ""),
    content: String(item?.content ?? ""),
    image_refs: Array.isArray(item?.imageRefs) ? item.imageRefs.slice() : [],
    document_refs: Array.isArray(item?.documentRefs) ? item.documentRefs.slice() : []
  }));
}

// createEditQueue 造一个按会话分桶的编辑队列 store。每个 sessionID 持有独立的
// 条目数组，切换会话（setSession）不会把上一会话的编辑队列带到新会话；每次变更都
// 换新数组（调用方拿不到内部引用，也不会出现"改了数组却没通知"的漂移）。
export function createEditQueue(options = {}) {
  const buckets = new Map();
  let currentSessionID = String(options.sessionID || "");
  const onChange = typeof options.onChange === "function" ? options.onChange : null;
  const read = () => buckets.get(currentSessionID) || [];
  const commit = next => {
    const list = Array.isArray(next) ? next : [];
    if (list.length > 0) buckets.set(currentSessionID, list);
    else buckets.delete(currentSessionID);
    onChange?.(list.slice());
    return list.slice();
  };
  return {
    get sessionID() { return currentSessionID; },
    get items() { return read().slice(); },
    size() { return read().length; },
    setSession(sessionID) {
      const nextID = String(sessionID || "");
      if (nextID === currentSessionID) return read().slice();
      currentSessionID = nextID;
      const list = read().slice();
      onChange?.(list);
      return list;
    },
    append(item) {
      const items = read();
      const next = editQueueAppend(items, item);
      const added = next.length !== items.length;
      commit(next);
      return { items: read().slice(), added };
    },
    step(action, index) {
      const result = editQueueStep(read(), action, index);
      commit(result.items);
      return { ...result, items: read().slice() };
    },
    move(from, to) {
      const result = editQueueMove(read(), from, to);
      commit(result.items);
      return { ...result, items: read().slice() };
    },
    remove(index) {
      const result = editQueueRemove(read(), index);
      commit(result.items);
      return { ...result, items: read().slice() };
    },
    recall(index) {
      const result = editQueueRecall(read(), index);
      commit(result.items);
      return { ...result, items: read().slice() };
    },
    takeAll() {
      const result = editQueueTakeAll(read());
      commit(result.items);
      return { ...result, items: read().slice() };
    }
  };
}

// renderEditQueueSegment 渲染**编辑段**：折叠头（N 条待提交 + 显式提交按钮）+ 单行条目。
// 条目带拖拽把手、↑/↓、退回编辑、删除四颗图标键——编辑队列是前端本地事实，这些动作全部
// 就地改本地数组，不打后端（用户口径：多用图标，不用表情包，也不加小字说明）。
export function renderEditQueueSegment(items, options = {}) {
  const list = Array.isArray(items) ? items : [];
  if (!list.length) return "";
  const collapsed = options.collapsed === true;
  const rows = list.map((item, index) => renderEditQueueRow(item, index, list.length)).join("");
  return `<div class="message-queue-segment" data-queue-segment="edit">
    <div class="message-queue-segment-bar">
      ${renderQueueSegmentHead({ segment: "edit", count: list.length, label: "条待提交", collapsed })}
      <button type="button" class="queue-action queue-commit-button" data-queue-action="commit" title="提交待发送队列" aria-label="提交待发送队列">${icon("send", 13)}<span>提交</span></button>
    </div>
    <div class="message-queue-rows" data-queue-rows="edit"${collapsed ? " hidden" : ""}>${rows}</div>
  </div>`;
}

// renderEditQueueRow 渲染一条编辑队列条目：拖拽把手 + 单行正文 + 四颗图标键。正文走
// 纯文本（单行省略号要求这段内容属于该元素本身），完整原文挂在 data-tip 上。
function renderEditQueueRow(item, index, length) {
  const label = String(index + 1).padStart(2, "0");
  const row = queueRowText(item?.content);
  const clientID = String(item?.clientMsgID || "");
  const move = (action, disabled) => `<button type="button" class="queue-action" data-queue-action="${action}" data-queue-edit-index="${index}"
        title="${action === "up" ? "上移" : "下移"}" aria-label="${action === "up" ? "上移" : "下移"}待提交 ${label}"${disabled ? " disabled" : ""}>${icon(action === "up" ? "arrow-up" : "arrow-down", 13)}</button>`;
  return `<article class="queued-message" data-queue-segment="edit" data-queue-edit-index="${index}"${clientID ? ` data-client-msg-ids="${escapeHtml(clientID)}"` : ""} aria-label="待提交 ${label}">
      <span class="queued-drag-handle" draggable="true" data-queue-drag="${index}" title="拖拽调整顺序" aria-label="拖拽调整待提交 ${label} 的顺序">${icon("grip", 13)}</span>
      <span class="queued-message-lead" aria-hidden="true">${icon("corner-down-right", 14)}</span>
      <span class="queued-message-text"${row.tip ? ` data-tip="${escapeHtml(row.tip)}"` : ""}>${escapeHtml(row.line)}</span>
      <span class="queued-message-actions">
        ${move("up", index === 0)}
        ${move("down", index === length - 1)}
        <button type="button" class="queue-action" data-queue-action="recall" data-queue-edit-index="${index}"
          title="退回编辑" aria-label="退回编辑待提交 ${label}">${icon("recall", 13)}</button>
        <button type="button" class="queue-action" data-queue-action="remove" data-queue-edit-index="${index}"
          title="删除" aria-label="删除待提交 ${label}">${icon("trash", 13)}</button>
      </span>
    </article>`;
}
