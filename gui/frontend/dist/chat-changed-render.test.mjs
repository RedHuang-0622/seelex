import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

function incrementalConversationBranch() {
  const start = app.indexOf("function renderIncremental(");
  const end = app.indexOf('if (kind === "runtime.changed")', start);
  assert.ok(start >= 0 && end > start, "app.js must expose the incremental render branch");
  return app.slice(start, end);
}

test("chat.changed drives the same conversation, queue and controls render path", () => {
  const branch = incrementalConversationBranch();
  assert.match(branch, /CONVERSATION_INCREMENTAL_KINDS/, "conversation event kinds must have one closed vocabulary");
  const surface = app.slice(
    app.indexOf("const CONVERSATION_INCREMENTAL_KINDS"),
    app.indexOf("function renderIncremental(", app.indexOf("const CONVERSATION_INCREMENTAL_KINDS"))
  );
  assert.match(surface, /"chat\.changed"/, "chat.changed must repaint the live conversation surface");
  // 对话区渲染收敛到统一出口 renderConversationSurface（D3）：增量分支不再自己
  // 调 chatView.renderConversation，但仍必须真正重画对话体（不是只重算 composer）。
  assert.match(branch, /renderConversationSurface\(/, "chat.changed must patch the conversation body through the single render exit");
  assert.match(branch, /chatView\.renderControls\(/, "chat.changed must repaint composer and stop controls");
});

test("terminal chat.changed reaches the buffered renderer instead of being dropped", () => {
  const start = app.indexOf("function handleIncremental(");
  const end = app.indexOf("function renderStreamPhase(", start);
  assert.ok(start >= 0 && end > start, "app.js must expose the incremental event dispatcher");
  const dispatcher = app.slice(start, end);
  assert.match(dispatcher, /kind === "chat\.changed"/, "terminal chat.changed needs an explicit branch");
  assert.match(dispatcher, /streamCadence\.terminal/, "terminal chat.changed must flush the final body first");
});

test("main composer paints an optimistic submission before the receipt and withdraws it on failure", () => {
  const start = app.indexOf('elements.composer.addEventListener("submit"');
  const end = app.indexOf('elements.prompt.addEventListener("keydown"', start);
  assert.ok(start >= 0 && end > start, "main composer submit handler must exist");
  const submit = app.slice(start, end);
  assert.match(submit, /state\.mainSubmissionInFlight/, "a pending admission RPC must reject duplicate Enter submissions");
  assert.match(submit, /renderMainSubmissionPending\(true\)/, "submission must show sessiond activation feedback before the receipt");
  assert.match(submit, /client\.beginSubmission\(optimisticClientMsgID, text\)/, "submit must paint before awaiting RPC");
  assert.match(submit, /SubmitToSessionWithReceipt/, "regular chat must use the receipt-preserving RPC");
  assert.match(submit, /client\.cancelSubmission\(optimisticClientMsgID\)/, "failed RPC must withdraw only the optimistic row");
  assert.match(submit, /finally\s*\{[^}]*renderMainSubmissionPending\(false\)/, "activation feedback must clear on success or failure");
});
