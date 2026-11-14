import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

// 2026-11-12 事故回归：会话列表对没有标题的会话（定时任务创建后没跑成、
// GUI 启动的草稿槽位）回退显示**裸 session id**——用户看到一串
// `s-16df2f3c…`，既读不懂也点不开。回退必须是"未命名会话"这类人话；
// 短 id 只属于 tooltip/调试面，不进条目正文。
//
// QA 2026-11-13 二轮 M3 收敛：无标题判据只剩**一份**（sidebar.js 的
// sessionDisplayTitle：别名 > 行名 > 标题记忆 > "未命名会话"）；sessionRow
// 不再内联判据，而是委托它并喂入标题记忆（切走后索引行名仍为空的兜底）。

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
const sidebar = await readFile(new URL("./sidebar.js", import.meta.url), "utf8");

test("sessionRow 无标题回退委托共享判据，不再裸显 session id", () => {
  const rowBodies = app.match(/function sessionRow\([\s\S]*?\n\}/g) || [];
  assert.equal(rowBodies.length, 1, "sessionRow 只有一份定义");
  const body = rowBodies[0] || "";
  assert.match(
    body,
    /sessionDisplayTitle\(session, sessionTitleFromMemory\(session\.id\)\)/,
    "sessionRow 委托唯一判据并查标题记忆，不写第二份无标题回退"
  );
  assert.doesNotMatch(
    body,
    /shortSessionID\(session\.id\)/,
    "条目正文不得回退到裸 session id（短 id 只许出现在 tooltip/确认弹窗等调试面）"
  );
  assert.doesNotMatch(
    body.replace(/\/\/[^\n]*/g, ""),
    /未命名会话/,
    "回退词本身只准出现在共享判据里，sessionRow 不得内联第二份"
  );
});

test("无标题判据唯一份落在 sidebar.sessionDisplayTitle，兜底未命名会话", () => {
  const criterionBodies = sidebar.match(/export function sessionDisplayTitle\([\s\S]*?\n\}/g) || [];
  assert.equal(criterionBodies.length, 1, "sessionDisplayTitle 只有一份定义");
  const body = criterionBodies[0] || "";
  assert.match(body, /"未命名会话"/, "共享判据的兜底是人话标签");
  assert.doesNotMatch(body, /shortSessionID/, "共享判据不得回退裸 session id");
});
