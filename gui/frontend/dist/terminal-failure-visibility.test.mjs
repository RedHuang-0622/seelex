import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { applyEvent } from "./protocol.js";
import { createGUIClient } from "./client-state.js";

const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");
const cssSource = await readFile(new URL("./styles.css", import.meta.url), "utf8");
// components.js 的相对 import 在 data: URL 里解析不了（同 components.test.mjs 的做法）：
// 三个 specifier 都换成可解析的 URL 再内联。
const embedURL = `data:text/javascript;base64,${Buffer.from(await readFile(new URL("./html-embed.js", import.meta.url), "utf8")).toString("base64")}`;
const fileReferenceURL = new URL("./file-reference.js", import.meta.url).href;
const markdownSource = (await readFile(new URL("./markdown.js", import.meta.url), "utf8"))
  .replace('"./html-embed.js"', `"${embedURL}"`)
  .replace('"./file-reference.js"', `"${fileReferenceURL}"`);
const markdownURL = `data:text/javascript;base64,${Buffer.from(markdownSource).toString("base64")}`;
const toolPresentersURL = new URL("./tool-presenters.js", import.meta.url).href;
const toolPermissionIconURL = new URL("./tool-permission-icon.js", import.meta.url).href;
const componentSource = (await readFile(new URL("./components.js", import.meta.url), "utf8"))
  .replace('"./markdown.js"', `"${markdownURL}"`)
  .replace('"./tool-presenters.js"', `"${toolPresentersURL}"`)
  .replace('"./tool-permission-icon.js"', `"${toolPermissionIconURL}"`).replace('"./icon-registry.js"', `"${new URL("./icon-registry.js", import.meta.url).href}"`).replace('"./composer-attachments.js"', `"${new URL("./composer-attachments.js", import.meta.url).href}"`)
  .replace('"./async-notice.js"', `"${new URL("./async-notice.js", import.meta.url).href}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`);
const { renderChatActivity } = await import(
  `data:text/javascript;base64,${Buffer.from(componentSource).toString("base64")}`
);

const FAILURE = "provider 连接失败（重试已停止）：连接 api.example.com 超时";

function snap(revision, { conversation = [], running = false, error = "" } = {}) {
  return {
    protocol_version: 1,
    revision,
    session: { id: "session-fail" },
    conversation,
    chat: { running, ...(error !== "" ? { error } : {}) },
    runtime: {}
  };
}

// provider 终态失败前端可见（2026-11-13 QA 发现 4b）：后端契约面已完整——
// chat.changed 整份 ChatState 带 error 字段（contract/protocol/state.go），
// error 事件 kind=EventError 载荷 {message}（turn_publication.Publish），
// 持久错误行 role="error"。缺口全在前端消费侧：chat.error 无任何渲染，
// error 事件不在 INCREMENTAL_KINDS（走 needsRefresh 兜底、正文被丢），
// app.js 不弹任何提示。

// 1) 对话尾部的持续失败带：终态失败（非运行 + chat.error 在场）必须有
//    role=alert 的可见状态，不能只靠一闪而过的 toast。
test("终态失败时对话尾部渲染持续失败带", () => {
  const failure = renderChatActivity({ running: false, error: FAILURE });
  assert.match(failure, /runtime-activity/, "失败带复用 runtime-activity 活动带宿主");
  assert.match(failure, /is-error/, "失败带带 is-error 状态类");
  assert.match(failure, /role="alert"/, "失败带是 alert（持续可见，不由读者滚动追）");
  assert.match(failure, /provider 连接失败/, "失败带正文 = chat.error 原文");
  assert.doesNotMatch(failure, /aria-busy="true"/, "失败带不是 busy 运行态");

  // 既有观感不回退：运行/激活/空闲三态原样。
  assert.equal(renderChatActivity({ running: false }), "");
  assert.match(renderChatActivity({ running: true }), /aria-busy="true"/);
  assert.match(renderChatActivity({ running: false, activation_pending: true }), /正在确认会话宿主/);
});

// 2) error 事件必须成为已应用增量（changed="error"、不整份重拉）：
//    权威状态已由它前面的 chat.changed（整份 ChatState）带到，事件本体是
//    "给用户弹一次性提示"的通知，不是快照失效信号。
test("error 事件按已应用增量透传，不触发整份重拉", () => {
  const snapshot = snap(5, { running: false, error: FAILURE });
  const result = applyEvent(snapshot, {
    protocol_version: 1,
    delivery_seq: 6,
    revision: 6,
    session_id: "session-fail",
    kind: "error",
    payload: { message: FAILURE }
  }, 5, 0);
  assert.equal(result.needsRefresh, false,
    "error 事件不该打穿成整份重拉（权威状态已由 chat.changed 带到）");
  assert.equal(result.changed, "error", "透传 kind 让应用层弹一次性提示");
  assert.deepEqual(result.payload, { message: FAILURE });
});

// 3) 客户端管线：handleEvent(error) → onIncremental(snapshot, "error", payload)。
test("客户端把 error 事件交给 onIncremental", async () => {
  const incrementals = [];
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls === 1) return snap(1);
      return snap(9, { running: false, error: FAILURE });
    },
    onSnapshot() {},
    onIncremental: (snapshot, kind, payload) => incrementals.push({ kind, payload }),
    sessionEvents: async () => ({ events: [] }),
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, revision: 6,
    session_id: "session-fail", kind: "error", payload: { message: FAILURE }
  });
  const delivered = incrementals.filter(item => item.kind === "error");
  assert.equal(delivered.length, 1, "error 事件恰好透传一次");
  assert.deepEqual(delivered[0].payload, { message: FAILURE });
});

// 4) app.js 的一次性提示：handleIncremental 消费 kind="error"，用 payload.message
//    弹 toast（复用既有 showToast，不造第二份提示组件）；不 return，默认路径继续
//    重渲染让失败带立即出现。
test("app.js 对 error 事件弹一次性提示", () => {
  const handlerStart = appSource.indexOf("function handleIncremental");
  assert.ok(handlerStart >= 0, "app.js 必须有 handleIncremental");
  // 函数体截到下一个顶层函数（renderStreamPhase），不按首个 `}` 猜边界。
  const handlerEnd = appSource.indexOf("function renderStreamPhase", handlerStart);
  const handler = appSource.slice(handlerStart, handlerEnd);
  assert.ok(handler.includes('kind === "error"'),
    "handleIncremental 必须消费 kind=error（终态失败的一次性提示入口）");
  const errorBranch = handler.slice(handler.indexOf('kind === "error"'));
  assert.match(errorBranch, /showToast/, "error 分支复用 showToast");
  assert.match(errorBranch, /payload\?\.message|payload\.message/,
    "提示正文取载荷 message（provider 的可见失败原因）");
});

// 5) 样式：失败带与持久错误行（role="error" → class="message error"）都有
//    状态色（主题 token --status-failed），不再以普通正文样式混过去。
test("失败带与持久错误行有状态色样式", () => {
  assert.match(cssSource, /\.runtime-activity\.is-error[\s\S]{0,200}--status-failed/,
    "失败带用 --status-failed 状态色");
  assert.match(cssSource, /\.message\.error[\s\S]{0,200}--status-failed/,
    "持久错误行用 --status-failed 状态色");
});
