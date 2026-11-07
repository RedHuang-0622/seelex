import assert from "node:assert/strict";
import test from "node:test";

import { createGUIClient } from "./client-state.js";

function snapshot() {
  return {
    protocol_version: 1,
    revision: 1,
    session: { id: "s-1" },
    conversation: [],
    chat: {},
    runtime: {}
  };
}

test("delivery gap prefers durable session.events recovery before live replay", async () => {
  let loads = 0;
  let durableCalls = 0;
  let liveReplayCalls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      loads += 1;
      return snapshot();
    },
    onSnapshot: () => {},
    onIncremental: () => {},
    sessionEvents: async (sessionID, afterSeq, limit) => {
      durableCalls += 1;
      assert.equal(sessionID, "s-1");
      assert.equal(afterSeq, 5);
      assert.equal(limit, 200);
      return {
        session_id: "s-1",
        events: [{ source_seq: 6, kind: "user_input", payload: { seq: 6 } }],
        next_after_seq: 6,
        has_more: false
      };
    },
    replay: async () => {
      liveReplayCalls += 1;
      return { covered: false, events: [] };
    },
    onApplied: () => {},
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 1, source_seq: 5, revision: 2,
    session_id: "s-1", kind: "message.added",
    payload: { id: "m-1", role: "user", content: "hello" }
  });
  await client.handleEvent({
    protocol_version: 1, delivery_seq: 3, revision: 3,
    session_id: "s-1", kind: "message.added",
    payload: { id: "m-2", role: "assistant", content: "world" }
  });

  assert.equal(durableCalls, 1);
  assert.equal(liveReplayCalls, 0);
  assert.equal(loads, 2, "durable recovery reconciles one authoritative snapshot");
  assert.equal(client.appliedSeq(), 3);
});
