import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// goal-panel-lifecycle.test.mjs 钉住「目标」读面**标签的生命周期**这一条接线。
//
// 为什么是源码级断言：页面模块是 DOM 绑定脚本，node 直接 import 会挂在 document /
// invoke 上（与 role-session-refresh.test.mjs / chat-view-input-lock.test.mjs 同口径：
// 接线用源码级断言钉，渲染逻辑放纯件里用 node:test 真跑，见 goal-board-view.test.mjs）。
//
// 现场（2026-10-02，工作台「目标」子页）：goal 已收口归档，GOAL 徽标与
// `$goal`/`$teamwork` chips 还贴着。根因是标签判据用错了事实——skill 激活态
// （`$goal` 一召回就长期为真）不是 goal 状态（栈上还有没有 active 帧）。
// 面板与它的标签必须同归 goal 状态机（goal-board-view.js renderGoalPanel）。
//
// R9：旧工作台面板（#goal-section / #goal-view / #goal-badge）已删，这段接线
// 只剩一个落点——page-workbench.js 的 goalHtml。

const pageSource = await readFile(new URL("./page-workbench.js", import.meta.url), "utf8");
const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");

function goalHtmlBody(source) {
  const start = source.indexOf("function goalHtml(");
  assert.ok(start >= 0, "page-workbench.js 必须有 goalHtml（目标分区的唯一渲染口）");
  const end = source.indexOf("// tasksHtml", start);
  assert.ok(end > start);
  return source.slice(start, end);
}

const goalBody = goalHtmlBody(pageSource);

test("「目标」分区接线走 renderGoalPanel（面板与标签只有一处事实）", () => {
  assert.match(pageSource, /import \{ activeGoalFrame, renderGoalPanel \} from "\.\/goal-board-view\.js"/);
  assert.match(goalBody, /const panel = renderGoalPanel\(\{ governance: live, activeSkills \}\)/);
  // 旧面板的 DOM 宿主与标签已删：app.js 不得再持有第二份渲染入口。
  assert.equal(/renderGoalPanel\s*\(/.test(appSource), false, "app.js 不得再调 renderGoalPanel");
  assert.equal(appSource.includes('elements["goal-view"]'), false, "app.js 不得再写旧 #goal-view");
  assert.equal(appSource.includes('elements["goal-badge"]'), false, "app.js 不得再写旧 GOAL 徽标");
});

test("标签的判据是 goal 状态机，不是 skill 激活态", () => {
  assert.ok(
    !pageSource.includes("goal_skill_active") && !appSource.includes("goal_skill_active"),
    "「目标」读面不得再拿 skill 激活态当标签判据：`$goal`/`$teamwork` 一召回就长期为真，目标收口后 GOAL 徽标与 chips 会一直贴着"
  );
  // 判据只有一处：activeGoalFrame（goal 状态机）。
  assert.match(goalBody, /activeGoalFrame\(governance\)/);
  assert.match(goalBody, /const live = governance && activeGoalFrame\(governance\) \? governance : null/);
});

test("目标结束 → 空壳退场：没有 active 帧只留一行说明，不留上一轮的正文", () => {
  assert.match(goalBody, /panel\.hidden[\s\S]*?data-wb-goal-empty/);
  assert.ok(
    !pageSource.includes("goal-task-status") && !appSource.includes("goal-task-status"),
    "非看板面的任务状态行随面板退场（任务状态在「状态」页的 project-status 表里）"
  );
  assert.ok(!pageSource.includes("truncateGoalText"), "面板件的文本截断随壳一起退场，不留死代码");
  // 旧 in-flight 轮询随面板删除：页面只吃主循环推进的同一份快照。
  assert.equal(appSource.includes("startGoalInFlightPoller"), false, "app.js 不得再留目标面板轮询");
});
