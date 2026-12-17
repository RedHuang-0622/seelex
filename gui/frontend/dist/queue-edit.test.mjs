import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// 队列区（两段）的形态与动作面（设计稿 docs/2026-12-11-queue-lifecycle-and-subagent-observability/plan.md
// §1.2、缺陷 D3 / D4）：
//   - **编辑段**：前端本地事实，可排序 / 退回编辑 / 删除，全程不打后端；
//   - **就绪段**：服务端权威、append-only，条目只读，没有任何动作入口。
//
// 编辑队列的 store 与它的单测在 edit-queue.test.mjs；这里钉的是**队列区**（两段的
// 组装、就绪段的只读性、app.js 的动作面与废弃端口的停用）。

const embedURL = `data:text/javascript;base64,${Buffer.from(await readFile(new URL("./html-embed.js", import.meta.url), "utf8")).toString("base64")}`;
// markdown.js 现在也 import ./file-reference.js（引用 chip 的渲染）：data: URL 模块
// 解析不了相对路径，两个 specifier 都要换成可解析的 URL。
const fileReferenceURL = new URL("./file-reference.js", import.meta.url).href;
const markdownSource = (await readFile(new URL("./markdown.js", import.meta.url), "utf8"))
  .replace('"./html-embed.js"', `"${embedURL}"`)
  .replace('"./file-reference.js"', `"${fileReferenceURL}"`);
const markdownURL = `data:text/javascript;base64,${Buffer.from(markdownSource).toString("base64")}`;
const toolPresentersURL = new URL("./tool-presenters.js", import.meta.url).href;
const toolPermissionIconURL = new URL("./tool-permission-icon.js", import.meta.url).href;
const componentSource = (await readFile(new URL("./components.js", import.meta.url), "utf8"))
  .replace('"./markdown.js"', `"${markdownURL}"`)
  .replace('"./tool-presenters.js"', `"${toolPresentersURL}"`).replace('"./tool-permission-icon.js"', `"${toolPermissionIconURL}"`).replace('"./icon-registry.js"', `"${new URL("./icon-registry.js", import.meta.url).href}"`).replace('"./composer-attachments.js"', `"${new URL("./composer-attachments.js", import.meta.url).href}"`)
  .replace('"./async-notice.js"', `"${new URL("./async-notice.js", import.meta.url).href}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`);
const { renderChatActivity, renderMessageQueue } = await import(`data:text/javascript;base64,${Buffer.from(componentSource).toString("base64")}`);
const { renderEditQueueSegment, createEditQueueItem } = await import("./edit-queue.js");

function editSegment(items) {
  return renderEditQueueSegment(items.map(item => createEditQueueItem(item)));
}

test("队列区渲染两段：编辑段（可操作）与就绪段（只读）", () => {
  const html = renderMessageQueue({
    running: true,
    input_queue_items: [{ content: "ready", client_msg_ids: ["srv-1"] }]
  }, {
    editSegmentHTML: editSegment([{ clientMsgID: "edit-1", content: "待提交" }])
  });

  assert.match(html, /data-queue-segment="edit"/, "编辑段必须在场");
  assert.match(html, /data-queue-segment="ready"/, "就绪段必须在场");
  // 两段各有自己的折叠头（N 条 + 箭头），不用小字说明段落是什么。
  assert.match(html, /1 条待提交/);
  assert.match(html, /1 条排队中/);
  assert.equal((html.match(/data-queue-collapse="/g) || []).length, 2);
});

test("就绪段条目只读：没有排序 / 撤回入口", () => {
  const html = renderMessageQueue({
    running: true,
    input_queue_items: [{ content: "ready", client_msg_ids: ["srv-1"] }]
  });
  assert.match(html, /data-client-msg-ids="srv-1"/, "就绪段条目必须保留身份");
  assert.doesNotMatch(html, /data-queue-index=/, "就绪段条目不得带后端下标");
  assert.doesNotMatch(html, /data-queue-drag=/, "就绪段条目不得带拖拽把手");
  assert.doesNotMatch(html, /data-queue-action=/, "就绪段条目不得带任何动作入口");
});

test("编辑段条目可操作：拖拽把手 + ↑↓ + 退回编辑 + 删除，且不带后端下标", () => {
  const html = editSegment([{ clientMsgID: "edit-1", content: "待提交" }]);
  assert.equal((html.match(/data-queue-action="up"/g) || []).length, 1);
  assert.equal((html.match(/data-queue-action="down"/g) || []).length, 1);
  assert.equal((html.match(/data-queue-action="recall"/g) || []).length, 1);
  assert.equal((html.match(/data-queue-action="remove"/g) || []).length, 1);
  assert.equal((html.match(/data-queue-drag="/g) || []).length, 1);
  assert.match(html, /data-queue-edit-index="0"/);
  assert.doesNotMatch(html, /data-queue-index=/, "编辑段的下标只在本段内有效");
});

test("乐观桥接行（commit 已发出、回执未到）只读：无下标、无编辑动作", () => {
  const html = renderMessageQueue({
    running: true,
    input_queue_items: [{ content: "ready", client_msg_ids: ["srv-1"] }],
    optimistic_queue_items: [{ content: "inflight", client_msg_ids: ["local-1"], optimistic: true }]
  });
  assert.match(html, /data-optimistic="true"/);
  assert.match(html, /data-client-msg-ids="local-1"/);
  assert.doesNotMatch(html, /data-queue-action=/);
  assert.doesNotMatch(html, /data-queue-index=/);
});

test("队列条仍在输入框正上沿的宿主里，不进对话滚动区", () => {
  // 活动带只剩"执行中"：排队条搬去输入框上沿的宿主（#message-queue），
  // 否则它会随对话滚动跑掉、与输入框之间还隔着一整段底部留白。
  assert.equal(renderChatActivity({ running: false }), "");
  const activity = renderChatActivity({ running: true, input_queue: ["next"] });
  assert.match(activity, /class="runtime-activity"/);
  assert.doesNotMatch(activity, /queued-message/);
  assert.match(renderMessageQueue({ running: true, input_queue: ["next"] }), /排队 01/);
  assert.equal(renderMessageQueue({ running: false }), "");
  assert.equal(renderMessageQueue({ running: true, input_queue: [] }), "");
});

test("app.js 停用已废弃的队列端口：只走整批 commit", async () => {
  const script = await readFile(new URL("./app.js", import.meta.url), "utf8");

  // 旧口径的排序 / 撤回端口随两段队列停用（它们已被 M2 降级为废弃别名壳）：
  // 调用面（带引号的方法名）一个都不许再出现。
  for (const port of ["ReorderQueuedInput", "RecallQueuedInput"]) {
    assert.equal(
      new RegExp(`["']${port}["']`).test(script),
      false,
      `app.js 不得再调用 ${port}`
    );
  }
  // 新的唯一入口：整批 commit 进就绪队列。
  assert.ok(script.includes('invoke("QueueCommit"'), "app.js must call QueueCommit");
  assert.ok(script.includes("editQueueCommitItems"), "app.js must build the commit batch from the edit queue");
  assert.ok(script.includes("[data-queue-action]"), "app.js must delegate queue actions");
  assert.ok(script.includes("[data-queue-drag]"), "app.js must delegate the queue drag handle");
  assert.ok(script.includes("elements.prompt.value"), "recall must write the original text back into the composer");
  // 落点行可能不是编辑段的行：必须先折到最近的编辑段行，否则落点算不出来。
  assert.ok(script.includes("queueDropAnchor"), "app.js must fold drop rows onto an edit-queue anchor");
  // 队列拖拽必须用自己的 mime：写 text/plain 会被 file-drop 当成工作树路径读走。
  assert.ok(script.includes("application/x-seelex-queue"), "queue drag must carry its own mime");
  // 宿主是输入框正上方那一层（chat-view.js 渲染，#message-queue 在 index.html）。
  const chatView = await readFile(new URL("./chat-view.js", import.meta.url), "utf8");
  assert.ok(chatView.includes("renderMessageQueue"), "chat-view.js must render the queue strip");
  assert.ok(chatView.includes('elements["message-queue"]'), "chat-view.js must target the queue host");
  const markup = await readFile(new URL("./index.html", import.meta.url), "utf8");
  assert.match(markup, /id="message-queue"/);
});

test("运行中 Enter 进编辑队列、发送键整批 commit：两条路都不打后端（除 commit 本身）", async () => {
  const script = await readFile(new URL("./app.js", import.meta.url), "utf8");
  // Enter（运行中）→ 编辑队列：本地事实，不发任何请求。
  assert.ok(script.includes("enqueueComposerToEditQueue"), "running Enter must land in the edit queue");
  // 发送键 → 整批 commit。
  assert.ok(script.includes("commitEditQueueToReadyQueue"), "the send key must commit the whole batch");
  // 编辑队列这一段没有任何后端调用（唯一实现见 edit-queue.js）。
  const editQueueSource = await readFile(new URL("./edit-queue.js", import.meta.url), "utf8");
  assert.equal(editQueueSource.includes("invoke("), false, "the edit queue must not touch the bridge");
});

// 动作按钮的 click 委托必须挂在队列宿主上，而不是对话区。排队条是贴输入框上沿的
// 绝对定位浮层：#message-queue 在 index.html 里是 #conversation / #conversation-shell
// 的兄弟节点，压根不进对话滚动区——委托挂在 elements.conversation 上时，那几颗按钮的
// click 不会冒泡到对话区，动作会静默失效（「队列的东西回退不了」）。
// 这条断言钉的是**宿主元素表达式**本身（不只是选择器字符串，否则搬不搬家都能过）：
// 从动作选择器往回找最近的那条 click 委托，看它挂在谁身上。
test("delegates queue actions on the queue host, not the conversation transcript", async () => {
  const script = await readFile(new URL("./app.js", import.meta.url), "utf8");
  const marker = script.indexOf("[data-queue-action]");
  assert.ok(marker > 0, "app.js must delegate queued message actions");
  const hosts = [...script.slice(0, marker).matchAll(/elements(?:\["[^"]+"\]|\.[A-Za-z0-9_]+)\.addEventListener\("click"/g)];
  const host = hosts.at(-1)?.[0];
  assert.equal(
    host,
    'elements["message-queue"].addEventListener("click"',
    "queue actions must be delegated from the queue host (#message-queue), not from #conversation"
  );
  // 队列宿主与对话区在 index.html 里是兄弟节点：这也是「委托必须挂在队列宿主上」的物理理由。
  const markup = await readFile(new URL("./index.html", import.meta.url), "utf8");
  const conversationStart = markup.indexOf('id="conversation-shell"');
  const conversationEnd = markup.indexOf('id="trajectory"', conversationStart);
  const queueIndex = markup.indexOf('id="message-queue"');
  const composerIndex = markup.indexOf('id="composer"');
  assert.ok(conversationStart >= 0 && conversationEnd > conversationStart, "conversation shell must exist");
  assert.ok(queueIndex > conversationEnd, "#message-queue must sit outside the conversation scroll area");
  assert.ok(queueIndex < composerIndex, "#message-queue must stay adjacent to the composer layer");
});

// 反残留：队列点击处理器过去带着一整块从「批量建项目」复制过来的失败收尾（刷新项目表 +
// 从 newProjectDrafts 里剔除已建成的根路径）。它既与队列无关，又会在队列编辑失败时
// 去改别的流程的状态。编辑队列的动作全部是本地的，处理器里更不许有别处流程的状态。
test("队列编辑的失败收尾不带别处流程的残留", async () => {
  const script = await readFile(new URL("./app.js", import.meta.url), "utf8");
  const start = script.indexOf('elements["message-queue"].addEventListener("click"');
  assert.ok(start > 0, "队列点击处理器必须还在 app.js");
  const end = script.indexOf("\n});", start);
  assert.ok(end > start, "队列点击处理器必须正常闭合");
  const handler = script.slice(start, end);
  for (const residue of ["newProjectDrafts", "renderNewSessionWorkspaces", "existingRoots"]) {
    assert.equal(handler.includes(residue), false, `队列处理器里不许出现别处流程的状态：${residue}`);
  }
  assert.ok(handler.includes("editQueue"), "编辑队列的动作必须走本地 store");
  assert.equal(handler.includes("invoke("), false, "编辑队列的动作不许打后端");
});
