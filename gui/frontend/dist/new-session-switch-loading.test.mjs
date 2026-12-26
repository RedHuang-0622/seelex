import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

// 「当前界面停在会话视图时，新建任务会话很慢」的前端判据。
//
// 症状链（2026-11-12 现场）：任务会话路径点击后直接 `await beginNewSession()`，
// 既没有切换骨架（用户看到"点了没反应"），也没有进入切换在途守卫——等待
// BeginNewSession RPC 的窗口里，旧会话的流式增量仍按 50ms cadence 对整个
// 长会话做全量重绘（renderIncremental 的 switching 分支不生效），主线程被
// 逐帧占满，切换与点击处理一起变卡。
//
// 修法口径：任务会话与工作区会话共用**同一对**切换呈现开关
// （enterSessionSwitchLoading / exitSessionSwitchLoading）——开关内部就是既有的
// `state.resumingSessionID` 守卫 + `renderSessionLoading("switching")` 骨架，
// 不新增第二份判据；旧会话正文在点击瞬间拆成骨架，流式增量在守卫窗口里
// 全部落到骨架行上，等待结束后按权威快照恢复。

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

test("switch loading is one shared pair of helpers, not two inline copies", () => {
  const enterBodies = app.match(/function enterSessionSwitchLoading\(\) \{[\s\S]*?\n\}/g) || [];
  const exitBodies = app.match(/function exitSessionSwitchLoading\(\) \{[\s\S]*?\n\}/g) || [];
  assert.equal(enterBodies.length, 1, "切换骨架开关只有一份 enter 定义");
  assert.equal(exitBodies.length, 1, "切换骨架开关只有一份 exit 定义");
  assert.match(enterBodies[0] || "", /renderSessionLoading\("switching"\)/, "enter 复用既有 switching 骨架");
  assert.match(enterBodies[0] || "", /state\.resumingSessionID/, "enter 复用既有切换在途守卫");
  assert.match(exitBodies[0] || "", /state\.resumingSessionID = ""/, "exit 清守卫");
});

test("task-session new-session shows the skeleton before the RPC wait", () => {
  const helperBlock = app.match(/async function startNewTaskSession\(\) \{[\s\S]*?\n\}/)?.[0] || "";
  const enter = helperBlock.indexOf("enterSessionSwitchLoading()");
  const begin = helperBlock.indexOf("await beginNewSession()");
  const exit = helperBlock.indexOf("exitSessionSwitchLoading()");
  assert.ok(enter >= 0, "任务会话路径必须先进入切换在途骨架（现状：点击后旧会话原样挂着）");
  assert.ok(begin > enter, "骨架必须在 BeginNewSession RPC 等待之前出现");
  assert.ok(exit >= 0, "等待结束后必须恢复权威快照渲染（成功与失败同路径）");
  assert.ok(exit > begin, "exit 必须在 beginNewSession 之后收尾");
  assert.match(app, /elements\["new-session"\]\.addEventListener\("click",.*startNewTaskSession\(\)/);
  assert.match(app, /elements\["new-session-task"\]\.addEventListener\("click",.*startNewTaskSession\(\)/);
});

test("workspace bind path shares the same switch-loading helpers", () => {
  const bindBlock = app.match(/async function beginNewSessionInWorkspace\(workspaceID\) \{[\s\S]*?\n\}/)?.[0] || "";
  assert.ok(bindBlock.includes("enterSessionSwitchLoading()"), "工作区路径与任务路径共用同一开关");
  assert.ok(bindBlock.includes("exitSessionSwitchLoading()"), "工作区路径共用同一收尾");
});
