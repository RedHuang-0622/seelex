// message-documents.test.mjs — 用户消息随行文档（docx/pdf/txt/md 等）的渲染、
// 缓存指纹、领养替换与乐观回显回归测试。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { renderConversationComponent, renderConversationModel } from "./components.js";
import { documentChipHTML, documentStripHTML } from "./composer-attachments.js";
import { createGUIClient } from "./client-state.js";
import { canAdoptMessageRow, canPatchMessageBody } from "./conversation-view.js";
import { cssRules } from "./css-constitution-gates.mjs";

const DOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document";
const PDF = "application/pdf";

const SAMPLE_DOCS = [
  { ref: "doc:aaa", name: "需求说明.docx", mime_type: DOCX, bytes: 18432, kind: "document" },
  { ref: "doc:bbb", name: "设计稿.pdf", mime_type: PDF, bytes: 204800, kind: "document" }
];

test("documentChipHTML / documentStripHTML 支持 removable=false 只读模式（复用同一套文档芯片）", () => {
  const editable = documentChipHTML(SAMPLE_DOCS[0]);
  assert.match(editable, /data-document-remove="doc:aaa"/, "默认输入框模式保留移除按钮");

  const readonly = documentStripHTML(SAMPLE_DOCS, { removable: false });
  assert.match(readonly, /class="composer-attachment is-document is-readonly"/);
  assert.match(readonly, /data-document="doc:aaa"/);
  assert.match(readonly, /data-document="doc:bbb"/);
  assert.match(readonly, />DOCX</);
  assert.match(readonly, />PDF</);
  assert.match(readonly, /需求说明\.docx/);
  assert.match(readonly, /设计稿\.pdf/);
  assert.doesNotMatch(readonly, /data-document-remove/, "对话消息里的文档芯片不能带移除按钮");
});

test("用户消息随行文档画在用户消息气泡上方，并复用 composer-attachments 文档芯片", () => {
  const rendered = renderConversationComponent([
    {
      id: "u-doc",
      role: "user",
      content: "根据这两个文档的内容总结一下",
      event_seq: 11,
      editable: true,
      documents: SAMPLE_DOCS
    }
  ], { running: false });

  const article = rendered.html.match(/<article class="message user[\s\S]*?<\/article>/)?.[0] || "";
  assert.match(article, /class="message-documents"/, "用户消息必须渲染文档芯片容器");
  assert.match(article, /data-document="doc:aaa"/);
  assert.match(article, /data-document="doc:bbb"/);
  assert.match(article, />DOCX</);
  assert.match(article, />PDF</);
  assert.doesNotMatch(article, /data-document-remove/, "已发送消息中的文档芯片不可移除");

  // 位置顺序：文档芯片条在消息气泡（.message-body）上方。
  assert.ok(
    article.indexOf("message-documents") < article.indexOf("message-body"),
    "文档芯片必须渲染在用户消息气泡上方"
  );

  // 普通纯文字用户消息与助手消息不渲染 .message-documents。
  const plain = renderConversationComponent([
    { id: "u-plain", role: "user", content: "纯文字" },
    { id: "a-doc", role: "assistant", content: "回复", documents: SAMPLE_DOCS }
  ], { running: false });
  assert.doesNotMatch(plain.html, /message-documents/);
});

test("用户消息只有文档没有字时，轮轴标签写文档份数而不是「（空）」", () => {
  const model = renderConversationModel([
    { id: "u-doc-only", role: "user", content: "", documents: SAMPLE_DOCS }
  ], { running: false });
  assert.match(model.items[0].html, /data-wheel-label="你 · 文档 ×2"/);
});

test("同 key 用户消息后补 documents 时，行渲染缓存指纹必须失效并重绘文档芯片", () => {
  const first = renderConversationComponent([
    { id: "u-cache-doc", role: "user", content: "帮我看下", event_seq: 20, editable: true }
  ], { running: false });
  assert.doesNotMatch(first.html, /message-documents/);

  const second = renderConversationComponent([
    { id: "u-cache-doc", role: "user", content: "帮我看下", event_seq: 20, editable: true, documents: SAMPLE_DOCS }
  ], { running: false });
  assert.match(second.html, /class="message-documents"/, "documents 出现后缓存必须失效");
  assert.match(second.html, /data-document="doc:aaa"/);
});

test("client-state 乐观提交与 turn.started 认领保留 documents，空正文带文档也允许乐观回显", async () => {
  const snapshots = [];
  const client = createGUIClient({
    loadSnapshot: async () => null,
    onSnapshot: value => snapshots.push(value),
    onIncremental: value => snapshots.push(value),
    onError: error => { throw error; }
  });
  client.acceptBaseline({
    protocol_version: 1,
    revision: 1,
    session: { id: "s-doc-1", status: "idle" },
    chat: { running: false },
    conversation: [],
    runtime: {}
  });

  const started = client.beginSubmission("c-doc-1", "根据这两个文档分析", { documents: SAMPLE_DOCS });
  assert.equal(started, true);
  const optimisticRow = client.current().conversation.find(m => m.id === "client:c-doc-1");
  assert.ok(optimisticRow, "乐观用户行应立即出现");
  assert.equal(optimisticRow.documents?.length, 2, "乐观用户行必须携带 documents");

  // turn.started 认领后，临时 turn:*:user 行也应延续 documents，避免闪烁消失。
  await client.handleEvent({
    protocol_version: 1,
    delivery_seq: 1,
    revision: 2,
    session_id: "s-doc-1",
    request_id: "turn-1",
    kind: "turn.started",
    payload: { turn_id: "turn-1", input: "根据这两个文档分析" }
  });
  const provisionalRow = client.current().conversation.find(m => m.id === "turn:turn-1:user");
  assert.ok(provisionalRow, "turn.started 后应有临时用户行");
  assert.equal(provisionalRow.documents?.length, 2, "turn.started 认领后应延续 documents");

  // 空正文 + 文档提交也必须允许 beginSubmission。
  const docOnly = client.beginSubmission("c-doc-2", "", { documents: [SAMPLE_DOCS[0]] });
  assert.equal(docOnly, true, "仅文档无正文时也应允许乐观回显");
});

test("conversation-view 领养无文档临时行时，新权威行带文档必须拒绝局部 patch 而触发整行替换", () => {
  const makeNode = (html) => {
    const hasDocs = html.includes('class="message-documents"');
    const docsMatch = html.match(/<div class="message-documents"[^>]*>([\s\S]*?)<\/div>/);
    const bodyMatch = html.match(/<div class="message-body"[^>]*>([\s\S]*?)<\/div>/);
    return {
      querySelector(selector) {
        if (selector === ".message-body") return bodyMatch ? { innerHTML: bodyMatch[1] } : null;
        if (selector === ".message-documents") return hasDocs ? { innerHTML: docsMatch ? docsMatch[1] : "" } : null;
        if (selector === ".message-images") return null;
        return null;
      }
    };
  };

  const provisional = renderConversationModel(
    [{ id: "turn:t1:user", role: "user", content: "根据这两个文档分析" }],
    { running: true }
  );
  const authoritative = renderConversationModel(
    [{ id: "message-10", role: "user", content: "根据这两个文档分析", documents: SAMPLE_DOCS }],
    { running: true }
  );
  const authoritativeSame = renderConversationModel(
    [{ id: "message-10", role: "user", content: "根据这两个文档分析", documents: SAMPLE_DOCS }],
    { running: false }
  );

  assert.equal(
    canPatchMessageBody(provisional.items[0].html, authoritative.items[0].html),
    false,
    "文档条在 body 之前出现属于结构变化，canPatchMessageBody 必须返回 false"
  );
  assert.equal(
    canAdoptMessageRow(makeNode(provisional.items[0].html), makeNode(authoritative.items[0].html)),
    false,
    "领养无文档临时行 → 有文档权威行时必须返回 false（整行替换，不得吞掉 .message-documents）"
  );
  assert.equal(
    canAdoptMessageRow(makeNode(authoritative.items[0].html), makeNode(authoritativeSame.items[0].html)),
    true,
    "文档条相同时允许局部领养 patch"
  );
});

test("styles.css 为 .message-documents 提供右对齐气泡上方布局与只读芯片收紧内边距", async () => {
  const rules = cssRules(await readFile(new URL("./styles.css", import.meta.url), "utf8"));
  const docStrip = rules.find(rule => rule.selector === ".message-documents");
  assert.ok(docStrip, "styles.css 必须定义 .message-documents");
  assert.match(docStrip.body, /justify-content:\s*flex-end/, "用户消息文档条必须贴右对齐");
  assert.match(docStrip.body, /margin:\s*0 0 8px/, "文档条在气泡上方，留底部间距与气泡隔开");
});
