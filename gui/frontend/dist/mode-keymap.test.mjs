import { test } from "node:test";
import assert from "node:assert/strict";
import { KEYMAP_ACTIONS, escDismissChain, mentionTriggerFor, routeShortcut } from "./mode-keymap.js";

// mode-keymap.test.mjs —— 双形态快捷键切分判据（v30 M4/D13，S20）：
//   dots 页 Ctrl+` 物理拦截绝不弹终端；Ctrl+K 双形态分家；Ctrl+Shift+R 只在
//   dots 有引用条；@ 触发器形态分流；Esc 关闭链按形态分化；Ctrl+Shift+M 双向切换。

function key(key, { ctrl = true, shift = false, alt = false } = {}) {
  return { key, ctrlKey: ctrl, metaKey: false, shiftKey: shift, altKey: alt };
}

test("S20：dots 页 Ctrl+` 物理拦截（blocked），agent 页展开终端", () => {
  const dots = routeShortcut(key("`"), "dots");
  assert.equal(dots.action, KEYMAP_ACTIONS.blocked);
  const agent = routeShortcut(key("`"), "agent");
  assert.equal(agent.action, KEYMAP_ACTIONS.terminal);
  // Shift+`（新建终端实例）同样在 dots 页被拦截。
  assert.equal(routeShortcut(key("`", { shift: true }), "dots").action, KEYMAP_ACTIONS.blocked);
  assert.equal(routeShortcut(key("`", { shift: true }), "agent").action, KEYMAP_ACTIONS.terminal);
});

test("S20：Ctrl+K 双形态分家（IM 快速跳转 vs 工程命令面板）", () => {
  assert.equal(routeShortcut(key("k"), "dots").action, KEYMAP_ACTIONS.chatJump);
  assert.equal(routeShortcut(key("k"), "agent").action, KEYMAP_ACTIONS.commandPalette);
});

test("S20：Ctrl+Shift+R 只在 dots 页挂引用条；agent 页放行（null）", () => {
  assert.equal(routeShortcut(key("r", { shift: true }), "dots").action, KEYMAP_ACTIONS.quoteReply);
  assert.equal(routeShortcut(key("r", { shift: true }), "agent"), null);
  assert.equal(routeShortcut(key("r"), "dots"), null, "无 Shift 的 Ctrl+R 不算引用");
});

test("S20：@ 触发器按形态分流（群成员点名 vs 工作区文件路径）", () => {
  assert.equal(mentionTriggerFor("dots"), "mentions");
  assert.equal(mentionTriggerFor("agent"), "files");
});

test("S20：Esc 关闭链按形态分化（dots 含引用条；agent 含未保存文件提示）", () => {
  const dots = escDismissChain("dots");
  assert.deepEqual(dots, ["mention-popover", "prompt-optimizer-card", "quote-bar"]);
  const agent = escDismissChain("agent");
  assert.deepEqual(agent, ["file-ref-popover", "command-palette", "prompt-optimizer-card", "file-unsaved-hint"]);
});

test("S20：Ctrl+Shift+P 优化卡与 Ctrl+Shift+M 形态切换双形态可用；未知按键放行", () => {
  for (const mode of ["dots", "agent"]) {
    assert.equal(routeShortcut(key("p", { shift: true }), mode).action, KEYMAP_ACTIONS.optimizerCard);
    assert.equal(routeShortcut(key("m", { shift: true }), mode).action, KEYMAP_ACTIONS.modeToggle);
  }
  assert.equal(routeShortcut(key("p"), "agent"), null, "无 Shift 的 Ctrl+P 不进优化卡");
  assert.equal(routeShortcut(key("x"), "dots"), null);
  assert.equal(routeShortcut({ key: "Escape" }, "dots"), null, "无修饰键不放行进路由表");
});
