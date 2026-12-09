import test from "node:test";
import assert from "node:assert/strict";
import { inputIndexSignature } from "./conversation-wheel.js";

// inputIndexSignature：只在用户输入/翻页/回合开始收尾时变，tool 行增长不变。
test("input index signature ignores tool-row growth", () => {
  const base = {
    session: { id: "s-1" },
    conversation: [
      { id: "u-1", role: "user", content: "q" },
      { id: "a-1", role: "assistant", content: "a" }
    ],
    history_offset: 538,
    conversation_window: 200,
    has_more_history: true,
    chat: { running: true }
  };
  const first = inputIndexSignature(base);
  const withTool = inputIndexSignature({
    ...base,
    conversation: [...base.conversation, { id: "t-1", role: "tool", content: "x" }]
  });
  assert.equal(withTool, first, "tool 行增长不得触发全量索引重拉");

  const withUser = inputIndexSignature({
    ...base,
    conversation: [...base.conversation, { id: "u-2", role: "user", content: "q2" }]
  });
  assert.notEqual(withUser, first, "新用户输入必须重拉");

  const finished = inputIndexSignature({ ...base, chat: { running: false } });
  assert.notEqual(finished, first, "回合收尾必须重拉（reply_summary 落定）");

  const paged = inputIndexSignature({ ...base, history_offset: 338 });
  assert.notEqual(paged, first, "翻页必须重拉（loaded/window 变化）");

  assert.equal(inputIndexSignature({}), "", "没有会话身份时为空指纹");
});
