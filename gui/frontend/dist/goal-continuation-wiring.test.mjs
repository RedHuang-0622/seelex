import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// goal-continuation-wiring.test.mjs 钉住目标面板里 ⏸ 暂停 / ⟳ 继续 这一行按钮的**接线**。
//
// 为什么是源码级断言（与 goal-panel-lifecycle.test.mjs 同口径）：app.js 是 DOM 绑定
// 脚本，node 直接 import 会挂在 document / invoke 上；渲染与判据放纯件里真跑
// （见 goal-board-view.test.mjs 的 renderGoalContinuation 用例），这里只钉住
// "点了会调用谁、会不会误触发详情弹窗、失败会不会静默"。
//
// 契约：contract/goal_continuation.go 的 GoalPauseButtonAttr / GoalContinueButtonAttr
// 与 RPCGoalPause / RPCGoalContinue（pull 通道：只写位，不打断回合、不立刻起一轮）。

const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");
const boardSource = await readFile(new URL("./goal-board-view.js", import.meta.url), "utf8");
const styles = await readFile(new URL("./styles.css", import.meta.url), "utf8");

// goalViewClick 取出 `elements["goal-view"]` 上那一个 click 委托handler 的源码切片：
// 续跑按钮与看板卡片共用这一个 handler，断言必须落在它里面才有意义（写在别处 =
// 那个分支根本不会被这条委托链触发）。
function goalViewClick(source) {
  const start = source.indexOf('elements["goal-view"]?.addEventListener("click"');
  assert.ok(start >= 0, "app.js 必须有 goal-view 的点击委托 handler");
  const end = source.indexOf('elements["goal-detail-close"]', start);
  assert.ok(end > start, "goal-view click handler 之后紧接详情弹窗的关闭按钮绑定");
  return source.slice(start, end);
}

const handler = goalViewClick(appSource);

test("暂停/继续按钮的选择器与 RPC 名接在同一个点击委托里（契约常量值）", () => {
  assert.ok(boardSource.includes('data-goal-continuation'), "渲染件必须产出操作条容器 data-goal-continuation");
  assert.ok(boardSource.includes("data-goal-pause"), "渲染件必须产出 data-goal-pause（GoalPauseButtonAttr）");
  assert.ok(boardSource.includes("data-goal-continue"), "渲染件必须产出 data-goal-continue（GoalContinueButtonAttr）");
  assert.match(handler, /closest\?\.\("\[data-goal-pause\]"\)/);
  assert.match(handler, /closest\?\.\("\[data-goal-continue\]"\)/);
  assert.match(handler, /invoke\(pause \? "GoalPause" : "GoalContinue"\)/);
  assert.match(appSource, /"GoalPause"/);
  assert.match(appSource, /"GoalContinue"/);
});

test("两条分支都 preventDefault + stopPropagation（不冒泡到看板卡片弹详情）", () => {
  assert.match(handler, /event\.preventDefault\(\)/);
  assert.match(handler, /event\.stopPropagation\(\)/);
  // 顺序：先认领（pause / resume）、再拦住、最后才 invoke —— 拦在 invoke 之后等于
  // 点击已经散出去了。
  const claim = handler.indexOf('closest?.("[data-goal-pause]")');
  const stop = handler.indexOf("event.stopPropagation()");
  const call = handler.indexOf('"GoalPause"');
  assert.ok(claim >= 0 && stop > claim, "必须先认领点击再拦默认行为/冒泡");
  assert.ok(call > stop, "拦冒泡必须在 invoke 之前");
  // 详情弹窗分支与续跑分支互斥：续跑点击不得在同一次事件里再开弹窗。
  const open = handler.indexOf("openGoalDetail()");
  assert.ok(open > 0, "看板卡片的点击落点还得在（详情弹窗不能被这次改动挤掉）");
  assert.match(handler, /if \(!pause && !resume\) \{[\s\S]*?openGoalDetail\(\);[\s\S]*?return;/);
});

test("RPC 失败不静默：走全应用同一套 showToast", () => {
  assert.match(handler, /catch \(error\) \{\s*showToast\(error\);\s*\}/);
  // 不许自造第二套报错口（写入 DOM 的 inline 提示条 / console 一把了事）。
  assert.ok(!/console\.(error|warn)\(/.test(handler), "失败提示走 showToast，不是 console");
});

test("写位之后重拉快照：可点性仍由后端投影决定，前端不改 disabled", () => {
  assert.match(handler, /renderGoal\(await invoke\("Snapshot"\)\)/);
  assert.ok(
    !/\.disabled\s*=/.test(handler) && !/\.disabled\s*=/.test(boardSource),
    "接线与渲染件都不得自己改按钮 disabled：判据只有 frame.continuation 的 can_pause / can_continue"
  );
});

test("样式跟现有 goal 看板同一套视觉语言（不用未定义 token）", () => {
  for (const selector of [".goal-continuation {", ".goal-continuation-btn {", ".goal-continuation-btn:disabled"]) {
    assert.ok(styles.includes(selector), `styles.css 缺 ${selector}`);
  }
  const block = styles.slice(styles.indexOf(".goal-continuation {"), styles.indexOf(".goal-continuation[data-goal-continuation-paused"));
  assert.ok(block.length > 0);
  assert.ok(!/var\(--paper\)/.test(block), "--paper 在 styles.css 里没有定义（既有规则里的历史遗留），新规则别跟着抄");
});
