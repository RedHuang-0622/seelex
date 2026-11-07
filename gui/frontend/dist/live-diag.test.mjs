// live-diag 角标（纯诊断）：
//   ① label 必含 Δ（delta 收到次数/字符数）与最近 kind@delivery_seq；
//   ② latest() 以 getter 暴露最近一次 update 的完整诊断对象（更新前为 null）。
import assert from "node:assert/strict";
import test from "node:test";

import { createLiveDiag } from "./live-diag.js";

function fakeBadge() {
  return {
    className: "",
    textContent: "",
    title: "",
    attrs: {},
    setAttribute(name, value) { this.attrs[name] = value; },
    addEventListener() {}
  };
}

function withFakeDocument(run) {
  const previous = globalThis.document;
  globalThis.document = { createElement: () => fakeBadge() };
  try { return run(); } finally { globalThis.document = previous; }
}

test("label 展示 Δ 计数/字符与最近 kind@seq", () => {
  withFakeDocument(() => {
    const diag = createLiveDiag();
    diag.update({
      events: 12, incrementals: 9, refreshes: 2, gaps: 0, replays: 0, buffered: 1,
      lastSeq: 12,
      deltaEvents: 40, deltaChars: 3080,
      lastKind: "message.delta", lastDeliverySeq: 12
    });
    assert.match(diag.badge.textContent, /Δ 40\/3080/, "Δ后跟 收到次数/字符数");
    assert.match(diag.badge.textContent, /message\.delta@12/, "最近事件 kind 与投递 seq");
    assert.equal(diag.badge.title.includes("Δ"), true, "title 也要解释 Δ 读数");
  });
});

test("latest() 返回最近一次 update 的完整对象，更新前为 null", () => {
  withFakeDocument(() => {
    const diag = createLiveDiag();
    assert.equal(diag.latest, null);
    const stats = {
      events: 3, incrementals: 1, refreshes: 0, gaps: 0, replays: 0, buffered: 0,
      lastSeq: 3, deltaEvents: 2, deltaChars: 5,
      lastKind: "message.delta", lastDeliverySeq: 3,
      lastMessageID: "assistant-9", lastDeltaChars: 3,
      lastDeltaHitConversation: false, lastDeltaHitLiveTurn: true
    };
    diag.update(stats);
    assert.ok(diag.latest.at > 0, "latest 要补时间戳");
    for (const [key, value] of Object.entries(stats)) {
      assert.equal(diag.latest[key], value, `latest.${key} 必须与 update 收到的对象一致`);
    }
  });
});
