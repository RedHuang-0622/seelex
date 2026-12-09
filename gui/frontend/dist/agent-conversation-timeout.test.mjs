import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

// 子代理会话记录读面必须有界：sessiond 被长流/板/文件锁拖住时，面板不能永远停在
// 「加载会话记录…」。判据是源码里 ConversationView 的两处读都走统一起时包装，
// 超时以可展示错误收场（不是静默返回空页）。
const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

test("ConversationView 读面带兜底超时", () => {
  assert.match(app, /function invokeWithTimeout\(name, timeoutMs, \.\.\.args\)/, "统一超时包装必须存在");
  const calls = app.match(/invokeWithTimeout\(\s*"ConversationView"/g) || [];
  assert.equal(calls.length, 2, "首页与尾页两次 ConversationView 读都必须有超时");
  assert.doesNotMatch(app, /await invoke\("ConversationView"/, "不得绕过超时包装直接读");
});
