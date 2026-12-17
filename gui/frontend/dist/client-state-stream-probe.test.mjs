// message.delta 流式探针（纯诊断，不改分发语义）：
//   ① 每个进入 applyEventFlow 的事件都更新 lastKind/lastDeliverySeq；
//   ② message.delta 进入即统计收到次数（deltaEvents）/字符数（deltaChars），
//      并在应用前按 message_id 判定 lastDeltaHitConversation / lastDeltaHitLiveTurn；
//   ③ 任何诊断字段都不得携带 delta 正文。
// 同时静态钉住 app.js 的 Computer Use 可见探针挂载：仅当 app-version 文本以
// "probe-" 开头才把 liveDiag.badge 挂进 .titlebar-drag（幂等），其它构建不挂载。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const protocolSource = await readFile(new URL("./protocol.js", import.meta.url), "utf8");
const protocolURL = `data:text/javascript;base64,${Buffer.from(protocolSource).toString("base64")}`;
const shapeSource = await readFile(new URL("./snapshot-shape.js", import.meta.url), "utf8");
const shapeURL = `data:text/javascript;base64,${Buffer.from(shapeSource).toString("base64")}`;
const clientSource = (await readFile(new URL("./client-state.js", import.meta.url), "utf8"))
  .replace('"./protocol.js"', `"${protocolURL}"`)
  .replace('"./snapshot-shape.js"', `"${shapeURL}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`);
const { createGUIClient } = await import(`data:text/javascript;base64,${Buffer.from(clientSource).toString("base64")}`);

function ev(seq, revision, kind, payload, extra = {}) {
  return { protocol_version: 1, seq, delivery_seq: seq, revision, request_id: "chat-1", kind, payload, ...extra };
}

function makeSnapshot() {
  return {
    protocol_version: 1,
    revision: 1,
    session: { id: "session-a" },
    conversation: [{ id: "assistant-1", role: "assistant", content: "A" }],
    chat: { running: true, request_id: "chat-1" },
    runtime: {}
  };
}

function assertNoDeltaBody(diags, nonces) {
  const dump = JSON.stringify(diags);
  for (const nonce of nonces) {
    assert.ok(!dump.includes(nonce), "诊断对象不得携带 delta 正文");
  }
}

// 诊断正文禁令用可识别 nonce 钉住：delta 用 nonce 文本发出，任何诊断字段只要
// 出现 nonce 即视为把正文记进了诊断（差一个字符都会在计数字段暴露，正文禁令
// 看 nonce 而不看计数）。
const NONCE_B = "DELTA-NONCE-圈-B";
const NONCE_CD = "DELTA-NONCE-圈-CD";
const NONCE_X = "DELTA-NONCE-圈-X";
const NONCE_YY = "DELTA-NONCE-圈-YY";

test("message.delta 进入即统计次数/字符，并按应用前状态判定 conversation 命中", async () => {
  const diags = [];
  const client = createGUIClient({
    loadSnapshot: async () => makeSnapshot(),
    onSnapshot() {},
    onIncremental() {},
    onDiag: stats => diags.push(stats),
    onError: error => { throw error; }
  });
  await client.refresh();

  await client.handleEvent(ev(1, 2, "message.delta", { message_id: "assistant-1", delta: NONCE_B }));
  await client.handleEvent(ev(2, 3, "message.delta", { message_id: "assistant-1", delta: NONCE_CD }));

  const diag = diags.at(-1);
  assert.equal(diag.deltaEvents, 2);
  assert.equal(diag.deltaChars, NONCE_B.length + NONCE_CD.length);
  assert.equal(diag.lastKind, "message.delta");
  assert.equal(diag.lastDeliverySeq, 2);
  assert.equal(diag.lastMessageID, "assistant-1");
  assert.equal(diag.lastDeltaChars, NONCE_CD.length);
  assert.equal(diag.lastDeltaHitConversation, true, "该 id 已在权威 conversation 中");
  assert.equal(diag.lastDeltaHitLiveTurn, true, "首个 delta 已自举 liveTurn 行");
  assertNoDeltaBody(diags, [NONCE_B, NONCE_CD]);
});

test("delta 先于 added 到达：第一笔 hit 均否，liveTurn 建行后下一笔 liveTurn 命中", async () => {
  const diags = [];
  const client = createGUIClient({
    loadSnapshot: async () => ({
      protocol_version: 1,
      revision: 1,
      session: { id: "session-live" },
      conversation: [],
      chat: { running: false },
      runtime: {}
    }),
    onSnapshot() {},
    onIncremental() {},
    onDiag: stats => diags.push(stats),
    onError: error => { throw error; }
  });
  await client.refresh();

  await client.handleEvent({
    protocol_version: 1, seq: 1, delivery_seq: 1, revision: 2, request_id: "turn-1",
    kind: "turn.started", payload: { turn_id: "turn-1", input: "问" }
  });
  await client.handleEvent({
    protocol_version: 1, seq: 2, delivery_seq: 2, revision: 3, request_id: "turn-1",
    kind: "message.delta", payload: { message_id: "assistant-9", delta: NONCE_X }
  });
  await client.handleEvent({
    protocol_version: 1, seq: 3, delivery_seq: 3, revision: 4, request_id: "turn-1",
    kind: "message.delta", payload: { message_id: "assistant-9", delta: NONCE_YY }
  });

  const diag = diags.at(-1);
  assert.equal(diag.lastMessageID, "assistant-9");
  assert.equal(diag.lastDeltaChars, NONCE_YY.length);
  // 应用前口径 = 上一条事件投影完成后的状态：第一笔 delta 时 conversation 与
  // liveTurn.rows 都还没有该 id；第一笔建行后（liveTurn.rows 进 overlay，暂存
  // 临时行落进可见 conversation），第二笔应用前两处都已有该 id。
  assert.equal(diag.lastDeltaHitConversation, true,
    "overlay 已把暂存临时行画进可见 conversation，这是应用前的现状");
  assert.equal(diag.lastDeltaHitLiveTurn, true, "第一笔已在 liveTurn.rows 建行，第二笔应用前该行已存在");
  // 顺序钉住：第一笔 delta 探针记录发生在 rememberLiveTurnEvent 建行之前，
  // 否则第一笔的 hitLiveTurn 也会是 true。
  const first = diags.find(s => s.lastKind === "message.delta" && s.lastDeliverySeq === 2);
  assert.ok(first, "第一笔 delta 的探针读数要单独可见");
  assert.equal(first.lastDeltaHitLiveTurn, false, "第一笔建行前 liveTurn.rows 还没有该 id");
  assert.equal(first.lastDeltaHitConversation, false);
  assertNoDeltaBody(diags, [NONCE_X, NONCE_YY]);
});

test("message.delta without a prior turn.started still creates a visible streaming row", async () => {
  const diags = [];
  const client = createGUIClient({
    loadSnapshot: async () => makeSnapshot(),
    onSnapshot() {},
    onIncremental() {},
    onDiag: stats => diags.push(stats),
    onError: error => { throw error; }
  });
  await client.refresh();

  await client.handleEvent({
    ...ev(1, 2, "message.delta", { message_id: "assistant-9", delta: NONCE_X }),
    request_id: "turn-recovered-1"
  });
  await client.handleEvent({
    ...ev(2, 3, "message.delta", { message_id: "assistant-9", delta: NONCE_YY }),
    request_id: "turn-recovered-1"
  });

  const diag = diags.at(-1);
  const streamed = client.current().conversation.find(message => message.id === "assistant-9");
  assert.ok(streamed, "missing turn.started must not make message.delta invisible");
  assert.equal(streamed.role, "assistant");
  assert.equal(streamed.content, NONCE_X + NONCE_YY);
  assert.equal(diag.lastDeltaHitLiveTurn, true, "the first delta seeds the live turn row");
  assertNoDeltaBody(diags, [NONCE_X, NONCE_YY]);
});

test("非 delta 事件也更新 lastKind/lastDeliverySeq，且不计入 delta 流量", async () => {
  const diags = [];
  const client = createGUIClient({
    loadSnapshot: async () => makeSnapshot(),
    onSnapshot() {},
    onIncremental() {},
    onDiag: stats => diags.push(stats),
    onError: error => { throw error; }
  });
  await client.refresh();

  await client.handleEvent(ev(1, 2, "chat.changed", { running: false }));

  const diag = diags.at(-1);
  assert.equal(diag.lastKind, "chat.changed");
  assert.equal(diag.lastDeliverySeq, 1);
  assert.equal(diag.deltaEvents, 0);
  assert.equal(diag.deltaChars, 0);
  assert.equal(diag.lastMessageID, "");
  assert.equal(diag.lastDeltaChars, 0);
  assert.equal(diag.lastDeltaHitConversation, false);
  assert.equal(diag.lastDeltaHitLiveTurn, false);
});

test("app.js 仅在 probe- 前缀构建把 liveDiag.badge 幂等挂进 .titlebar-drag", async () => {
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  const start = app.indexOf("function mountLiveDiagProbe");
  assert.ok(start >= 0, "要找得到 mountLiveDiagProbe");
  const end = app.indexOf("\n}", start);
  const body = app.slice(start, end);
  const gate = body.indexOf("isLiveDiagProbeBuild(version)");
  const host = body.indexOf(".titlebar-drag");
  const insert = body.indexOf("host.appendChild(liveDiag.badge)");
  const guard = body.indexOf("liveDiag.badge.parentElement === host");
  assert.ok(gate >= 0 && gate < host && host < insert, "门禁必须先于挂载");
  assert.ok(guard >= 0 && guard < insert, "幂等守卫必须先于挂载");
  const call = app.indexOf("    mountLiveDiagProbe();");
  assert.ok(call >= 0, "initialise 里要在 app-version 落定后调用");
  const versionSet = app.indexOf('elements["app-version"].textContent = info.version');
  assert.ok(versionSet >= 0 && versionSet < call, "挂载必须发生在 app-version 文本写入之后");
});
