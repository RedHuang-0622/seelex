import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// goal-continuation-wiring.test.mjs 钉住目标面板里 ⏸ 暂停 / ⟳ 继续 这一行按钮的**接线**。
//
// 为什么是源码级断言（与 goal-panel-lifecycle.test.mjs 同口径）：页面模块与 app.js
// 都是 DOM 绑定脚本，node 直接 import 会挂在 document / invoke 上；渲染与判据放纯件里
// 真跑（见 goal-board-view.test.mjs 的 renderGoalContinuation 用例），这里只钉住
// "点了会调用谁、会不会误触发别的入口、失败会不会静默"。
//
// R9：旧工作台面板已删，这两个按钮的**唯一**接线点在 page-workbench.js
// （旧 #goal-view 委托随面板删除，不在 app.js 留第二份）。
//
// 契约：contract/goal_continuation.go 的 GoalPauseButtonAttr / GoalContinueButtonAttr
// 与 RPCGoalPause / RPCGoalContinue（pull 通道：只写位，不打断回合、不立刻起一轮）。

const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");
const pageSource = await readFile(new URL("./page-workbench.js", import.meta.url), "utf8");
const boardSource = await readFile(new URL("./goal-board-view.js", import.meta.url), "utf8");
const styles = await readFile(new URL("./styles.css", import.meta.url), "utf8");

// pageRootClick 取出页面根容器上那一个 click 委托 handler 的源码切片：
// 暂停/继续、Todo 状态、工具记录柱子共用这一条委托链，断言必须落在它里面才有意义。
function pageRootClick(source) {
  const start = source.indexOf('root.addEventListener("click"');
  assert.ok(start >= 0, "page-workbench.js 必须有页面根容器的点击委托 handler");
  const end = source.indexOf("// 柱子是 role=button", start);
  assert.ok(end > start, "click 委托之后紧接键盘等价操作的注释");
  return source.slice(start, end);
}

const handler = pageRootClick(pageSource);
const actionBody = (() => {
  const start = pageSource.indexOf("async function runGoalAction(");
  assert.ok(start >= 0, "page-workbench.js 必须有 runGoalAction（暂停/继续的唯一执行口）");
  const end = pageSource.indexOf("async function submitWorkStatus", start);
  assert.ok(end > start);
  return pageSource.slice(start, end);
})();

test("暂停/继续按钮的选择器与 RPC 名接在同一个点击委托里（契约常量值）", () => {
  assert.ok(boardSource.includes('data-goal-continuation'), "渲染件必须产出操作条容器 data-goal-continuation");
  assert.ok(boardSource.includes("data-goal-pause"), "渲染件必须产出 data-goal-pause（GoalPauseButtonAttr）");
  assert.ok(boardSource.includes("data-goal-continue"), "渲染件必须产出 data-goal-continue（GoalContinueButtonAttr）");
  assert.match(handler, /closest\?\.\("\[data-goal-pause\]"\)/);
  assert.match(handler, /closest\?\.\("\[data-goal-continue\]"\)/);
  assert.match(handler, /runGoalAction\(pause \? "GoalPause" : "GoalContinue"\)/);
  assert.match(actionBody, /invoke\(method\)/);
  // 单一实现：旧面板委托已删，app.js 不得再保留第二份暂停/继续接线。
  assert.equal(appSource.includes('elements["goal-view"]'), false, "app.js 不得再持有旧 #goal-view 委托");
  assert.equal(appSource.includes('"GoalPause"'), false, "app.js 不得保留第二份 GoalPause 接线");
  assert.equal(appSource.includes('"GoalContinue"'), false, "app.js 不得保留第二份 GoalContinue 接线");
});

test("两条分支都 preventDefault + stopPropagation（不冒泡到看板卡片）", () => {
  assert.match(handler, /event\.preventDefault/);
  assert.match(handler, /event\.stopPropagation/);
  // 顺序：先认领（pause / resume）、再拦住、最后才执行 —— 拦在调用之后等于点击已经散出去了。
  const claim = handler.indexOf('closest?.("[data-goal-pause]")');
  const stop = handler.indexOf("event.stopPropagation");
  const call = handler.indexOf("runGoalAction(");
  assert.ok(claim >= 0 && stop > claim, "必须先认领点击再拦默认行为/冒泡");
  assert.ok(call > stop, "拦冒泡必须在执行之前");
});

test("RPC 失败不静默：走页内 role=alert 错误行（不 console 一把了事）", () => {
  assert.match(actionBody, /catch \(error\) \{\s*showError\(errorLine, error\);\s*\}/);
  assert.match(pageSource, /errorLine\.setAttribute\("role", "alert"\)/, "错误行必须是 role=alert");
  assert.match(pageSource, /errorLine\.hidden = false/, "失败必须让错误行可见");
  assert.ok(!/console\.(error|warn)\(/.test(handler), "失败提示不许只写 console");
});

test("写位之后重拉快照：可点性仍由后端投影决定，前端不改 disabled", () => {
  assert.match(actionBody, /await pullSnapshot\(\)/);
  assert.match(pageSource, /invoke\("Snapshot"\)/);
  assert.ok(
    !/\.disabled\s*=/.test(actionBody) && !/\.disabled\s*=/.test(boardSource),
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
