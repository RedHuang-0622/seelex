import test from "node:test";
import assert from "node:assert/strict";

import { buildConversationItems } from "./components.js";

test("tool_call assistant row with non-empty content preserves lead text above tool card", () => {
  const items = buildConversationItems([
    { id: "message-23", role: "user", content: "检查工作区" },
    {
      id: "message-24-0",
      role: "assistant",
      kind: "tool_call",
      content: "我先检查工作区文件列表，确认没有多余临时文件。",
      tool: { id: "call-1", name: "bash", arguments: '{"command":"ls"}', status: "success" }
    },
    {
      id: "message-25",
      role: "tool_result",
      kind: "tool_output",
      content: "calc.go",
      tool: { id: "call-1", name: "bash", result: "calc.go", status: "success" }
    },
    {
      id: "message-26",
      role: "assistant",
      kind: "llm",
      content: "已修复 calc.go 并确认无多余临时文件。"
    }
  ]);

  assert.equal(items.length, 4, "expected user + lead text + tool card + final summary");
  assert.equal(items[0].kind, "message");
  assert.equal(items[0].message.role, "user");

  assert.equal(items[1].kind, "message");
  assert.equal(items[1].message.role, "assistant");
  assert.equal(items[1].message.content, "我先检查工作区文件列表，确认没有多余临时文件。");

  assert.equal(items[2].kind, "tool");
  assert.equal(items[2].name, "bash");
  assert.equal(items[2].output, "calc.go");

  assert.equal(items[3].kind, "message");
  assert.equal(items[3].message.role, "assistant");
  assert.equal(items[3].message.content, "已修复 calc.go 并确认无多余临时文件。");
});

test("late assistant lead text on duplicate tool.id is inserted before tool card, not after summary", () => {
  const items = buildConversationItems([
    { id: "m-1", role: "user", content: "检查" },
    {
      id: "t-start",
      role: "assistant",
      content: "",
      tool: { id: "call-2", name: "bash", arguments: '{"command":"ls"}', status: "pending" }
    },
    {
      id: "m-24-0",
      role: "assistant",
      kind: "tool_call",
      content: "我先检查工作区。",
      tool: { id: "call-2", name: "bash", arguments: '{"command":"ls"}', status: "success" }
    },
    {
      id: "m-26",
      role: "assistant",
      kind: "llm",
      content: "检查完成。"
    }
  ]);

  assert.equal(items.length, 4);
  assert.equal(items[1].kind, "message");
  assert.equal(items[1].message.content, "我先检查工作区。");
  assert.equal(items[2].kind, "tool");
  assert.equal(items[3].kind, "message");
  assert.equal(items[3].message.content, "检查完成。");
});
