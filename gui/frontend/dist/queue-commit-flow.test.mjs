import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { createGUIClient } from "./client-state.js";

// ── U7 队列提交修复：共享文件补丁的行为门禁（先红后绿）──────────────────────
//
// 本文件钉住两处**共享文件**（由 root/A 收尾应用）的修复语义；补丁未应用前本文件
// 预期为红：
//   1) client-state.js：confirmQueueCommit 只确认回执、保留 pending，直到权威
//      用户行按 client_msg_ids 认领；回执确认期间把条目投影到对话区（pending
//      用户行，pending_queue: true），并把 pending 生命周期判定收敛到 queue-lifecycle.js；
//   2) app.js：commitEditQueueToReadyQueue 回执后不再调用 refresh（整页闪屏来源）。
// 补丁应用后本文件必须全绿，且不得靠放宽断言转绿。

// components.js 以 data: URL 装载（它 import 多个兄弟模块，相对路径需换成绝对 URL）。
const embedURL = `data:text/javascript;base64,${Buffer.from(await readFile(new URL("./html-embed.js", import.meta.url), "utf8")).toString("base64")}`;
const markdownSource = (await readFile(new URL("./markdown.js", import.meta.url), "utf8"))
  .replace('"./html-embed.js"', `"${embedURL}"`)
  .replace('"./file-reference.js"', `"${new URL("./file-reference.js", import.meta.url).href}"`);
const markdownURL = `data:text/javascript;base64,${Buffer.from(markdownSource).toString("base64")}`;
const toolPresentersURL = new URL("./tool-presenters.js", import.meta.url).href;
const toolPermissionIconURL = new URL("./tool-permission-icon.js", import.meta.url).href;
const componentSource = (await readFile(new URL("./components.js", import.meta.url), "utf8"))
  .replace('"./markdown.js"', `"${markdownURL}"`)
  .replace('"./tool-presenters.js"', `"${toolPresentersURL}"`)
  .replace('"./tool-permission-icon.js"', `"${toolPermissionIconURL}"`)
  .replace('"./icon-registry.js"', `"${new URL("./icon-registry.js", import.meta.url).href}"`)
  .replace('"./composer-attachments.js"', `"${new URL("./composer-attachments.js", import.meta.url).href}"`)
  .replace('"./async-notice.js"', `"${new URL("./async-notice.js", import.meta.url).href}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`);
const { renderConversationModel } = await import(`data:text/javascript;base64,${Buffer.from(componentSource).toString("base64")}`);

const SESSION = "sess-queue-fix";
const ID = "client-queue-fix-1";
const TEXT = "排队里这条";

function snap(revision, { running = true, conversation = [], queue = [] } = {}) {
  return {
    protocol_version: 1,
    revision,
    session: { id: SESSION },
    conversation,
    chat: {
      running,
      request_id: running ? "turn-1" : "",
      queued_count: queue.length,
      input_queue_items: queue
    },
    runtime: {}
  };
}

function makeClient() {
  return createGUIClient({
    loadSnapshot: async () => snap(1),
    onSnapshot() {},
    onIncremental() {},
    onError: error => { throw error; }
  });
}

function userRows(client) {
  return client.current().conversation.filter(message => message.role === "user");
}

test("回执只确认窗口、不撤 pending：队列提交在对话区形成 pending 用户行，等权威认领才消失", async () => {
  const client = makeClient();
  await client.refresh();
  assert.equal(client.beginQueueCommit(ID, TEXT), true);
  assert.deepEqual(
    client.current().chat.optimistic_queue_items.map(item => item.content),
    [TEXT],
    "请求在途时仍是就绪段乐观桥接行（既有口径）"
  );

  client.confirmQueueCommit(ID);
  // 回执后：队列段桥接行撤掉（既有口径），但对话区出现 pending 用户行——不再有空窗。
  assert.deepEqual(client.current().chat.optimistic_queue_items, []);
  assert.deepEqual(client.current().chat.input_queue_items, [], "权威队列面仍不得被前端回写");
  const pending = userRows(client);
  assert.equal(pending.length, 1, "回执确认后内容必须仍在画面上（对话区 pending 用户行）");
  assert.equal(pending[0].id, `client:${ID}`);
  assert.equal(pending[0].content, TEXT);
  assert.equal(pending[0].pending_queue, true);
  assert.deepEqual(pending[0].client_msg_ids, [ID]);

  // 权威队列项认领：仍保留 pending 行直到合并用户行到达（不吞输入）。
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 2, request_id: "turn-1",
    kind: "chat.changed",
    payload: {
      running: true, request_id: "turn-1", queued_count: 1,
      input_queue_items: [{ content: TEXT, client_msg_ids: [ID] }]
    }
  });
  assert.equal(userRows(client).filter(message => message.pending_queue).length, 1, "权威队列项认领时 pending 行仍在");

  // 权威用户行到达并按 client_msg_ids 认领：pending 及时撤掉，只留权威行。
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 2, revision: 3, request_id: "turn-1",
    kind: "message.added",
    payload: { id: "msg-user-1", role: "user", content: TEXT, client_msg_ids: [ID] }
  });
  const rows = userRows(client);
  assert.equal(rows.filter(message => message.pending_queue).length, 0, "权威认领后 pending 标识必须去掉");
  assert.equal(rows.length, 1);
  assert.equal(rows[0].id, "msg-user-1");
});

test("提交失败 cancelQueueCommit 必须撤掉对话区 pending 行，不留幽灵", async () => {
  const client = makeClient();
  await client.refresh();
  client.beginQueueCommit(ID, TEXT);
  client.confirmQueueCommit(ID);
  assert.equal(userRows(client).filter(message => message.pending_queue).length, 1);
  client.cancelQueueCommit(ID);
  assert.equal(userRows(client).length, 0, "失败取消后画面上不得残留这条输入");
});

test("单一实现：client-state 通过 queue-lifecycle 的纯函数做提交回执迁移与呈现判定", async () => {
  const source = await readFile(new URL("./client-state.js", import.meta.url), "utf8");
  assert.match(source, /from "\.\/queue-lifecycle\.js"/, "client-state 必须复用 queue-lifecycle 的判据");
  assert.match(source, /confirmQueueCommitPending\(/, "回执迁移必须走唯一纯函数");
  assert.match(source, /queueCommitPendingSurface\(/, "pending 呈现面判定必须走唯一纯函数");
  const start = source.indexOf("function confirmQueueCommit(");
  const end = source.indexOf("// cancelQueueCommit", start);
  assert.ok(start >= 0 && end > start, "confirmQueueCommit 必须存在");
  const confirm = source.slice(start, end);
  assert.doesNotMatch(confirm, /splice\(/, "回执到达不得提前 splice 掉 pending（造成内容消失空窗）");
  assert.equal(confirm.includes("claimedSubmissions.push"), false, "未认领前不进入身份记忆");
});

test("app.js：整批提交回执后不再整份 refresh（整页闪屏来源）", async () => {
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  const start = app.indexOf("async function commitEditQueueToReadyQueue(");
  const end = app.indexOf("// submitComposerInput", start);
  assert.ok(start >= 0 && end > start, "commitEditQueueToReadyQueue 必须存在");
  const body = app.slice(start, end);
  assert.doesNotMatch(body, /\brefresh\s*\(/, "回执 + 增量事件已表达结果，提交编辑队列不得整份 refresh");
  assert.match(body, /client\.beginQueueCommit\(/, "提交发出即进入乐观窗口");
  assert.match(body, /client\.confirmQueueCommit\(/, "回执到达走确认迁移");
  assert.match(body, /client\.cancelQueueCommit\(/, "失败撤掉乐观行并回填编辑队列");
});

test("对话区 pending 用户行渲染唯一标识（components 补丁依赖）：权威认领去掉 pending_queue 后标识消失", async () => {
  const { QUEUE_PENDING_BADGE } = await import("./queue-lifecycle.js");
  const pendingModel = renderConversationModel([{
    id: "client:c-1", role: "user", content: "排队里这条",
    client_msg_ids: ["c-1"], optimistic_client_msg_id: "c-1", pending_queue: true
  }], { running: true }, "", null, "receiving", {});
  const pendingRow = pendingModel.items.find(item => item.key === "message:client:c-1");
  assert.ok(pendingRow, "对话区必须渲染 pending 用户行");
  assert.ok(pendingRow.html.includes(QUEUE_PENDING_BADGE.selector.replace("[", "").replace("]", "")), "pending 行必须带唯一标识属性（data-pending-queue=\"true\"）");
  assert.match(pendingRow.html, new RegExp(QUEUE_PENDING_BADGE.text), "标识文案来自唯一词表");
  assert.ok(pendingRow.html.includes(QUEUE_PENDING_BADGE.title), "标识必须带可读提示");

  const authorityModel = renderConversationModel([{
    id: "message-1", role: "user", content: "排队里这条", client_msg_ids: ["c-1"]
  }], { running: true }, "", null, "receiving", {});
  const authorityRow = authorityModel.items.find(item => item.key === "message:message-1");
  assert.ok(authorityRow, "权威用户行必须渲染");
  assert.equal(authorityRow.html.includes('data-pending-queue="true"'), false, "权威行不得残留 pending 标识");
});
