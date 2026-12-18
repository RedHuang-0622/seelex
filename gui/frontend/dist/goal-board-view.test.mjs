import assert from "node:assert/strict";
import test from "node:test";

import { activeGoalFrame, goalActiveSeq, renderGoalBoard, renderGoalContinuation, renderGoalDetail, renderGoalFrameDetail, renderGoalHistory, renderGoalPanel } from "./goal-board-view.js";

// goal-board-view.test.mjs 钉住五件事：
//   0. 面板（标签的状态机）：栈上还有 active 帧（目标在跑）→ 面板可见 + GOAL 徽标
//      亮 + 看板/治理块/chips 一起出；目标结束（收口 / 归档）→ 整块退场，**哪怕
//      `$goal`/`$teamwork` 仍在激活态**也不留标签（2026-10-02 现场口径）；
//   1. 看板：大的 active seq 取自 goal 记录自己的序号（g-<n>），小字那一行是最近
//      一次用户输入；没有 active 帧（目标结束）→ 空串，不留空壳；
//   2. active seq 不是打点条数，也不是栈位置——id 解析不出来才回退位置；
//   3. 详情：属性表逐项列出全部字段（正文/完成条件/非目标范围/**完整**打点流水/
//      时间戳），多帧逐节，栈顶标"当前目标"；
//   4. 纯渲染：内容一律转义，不把目标文本当结构。
//   5. 续跑操作条（契约 contract/goal_continuation.go）：看板块内、看板卡片**之后**
//      的一行按钮；disabled 分别只读 frame.continuation 的 can_pause / can_continue；
//      视图缺失（nil = 未装配）时整条不渲染——不是渲染成两个永远禁用的按钮。
// 纯渲染函数：不碰 DOM，也不需要后端。

const GOVERNANCE = {
  active: true,
  goal_id: "g-3",
  title: "把 goal 看板搬到工作台",
  status: "active",
  stack: [
    { id: "g-2", title: "外层目标", status: "paused", statement: "先做外层", acceptance: ["a"], active: false },
    {
      id: "g-3", title: "把 goal 看板搬到工作台", status: "active", active: true,
      statement: "看板出到工作台的「目标」子页", acceptance: ["看板可见", "点开有详情"],
      out_of_scope: ["不做动画"], created_at: 1700000000, updated_at: 1700000123,
      progress: [{ at: 1700000100, kind: "milestone", content: "最近一条打点" }],
      progress_all: [
        { at: 1700000001, kind: "milestone", content: "起手" },
        { at: 1700000050, kind: "finding", content: "发现投影缺字段" },
        { at: 1700000100, kind: "decision", content: "最近一条打点" }
      ]
    }
  ]
};

test("renderGoalPanel 目标在跑：面板可见 + GOAL 徽标亮 + 看板/治理块/chips 一起出", () => {
  const panel = renderGoalPanel({ governance: GOVERNANCE, goalText: "把 goal 看板搬到工作台", activeSkills: ["goal", "teamwork"] });
  assert.equal(panel.live, true);
  assert.equal(panel.hidden, false);
  assert.equal(panel.badgeHidden, false);
  assert.equal(panel.badgeTitle, "目标进行中");
  assert.match(panel.html, /data-goal-board data-goal-seq="3"/);
  assert.match(panel.html, /class="goal-governance"/);
  assert.match(panel.html, /class="goal-skills"/);
  assert.match(panel.html, /<span class="chip">\$goal<\/span>/);
  assert.match(panel.html, /<span class="chip">\$teamwork<\/span>/);
});

test("renderGoalPanel 目标结束：面板与标签一起退场（skill 还在激活态也不留）", () => {
  // 现场（2026-10-02）：goal 已收口归档，而 `$goal`/`$teamwork` 仍处于激活态——
  // 旧接线拿 skill 激活态当判据，于是 GOAL 徽标与 chips 一直在工作台上贴着。
  for (const governance of [null, { active: false, stack: [] }, { active: true, stack: [] }]) {
    const panel = renderGoalPanel({ governance, goalText: "我发出的最近一次任务", activeSkills: ["goal", "teamwork"] });
    assert.equal(panel.live, false, `governance=${JSON.stringify(governance)} 不该判成"目标在跑"`);
    assert.equal(panel.hidden, true);
    assert.equal(panel.badgeHidden, true);
    assert.equal(panel.badgeTitle, "");
    assert.equal(panel.html, "", "结束就是没有了：不留空壳");
    assert.ok(!panel.html.includes("goal-skills"), "chips 跟着目标退场");
  }
});

test("renderGoalPanel 没有激活 skill 时看板照旧，只是没有 chips", () => {
  const panel = renderGoalPanel({ governance: GOVERNANCE, goalText: "", activeSkills: [] });
  assert.equal(panel.live, true);
  assert.ok(!panel.html.includes("goal-skills"));
  assert.match(panel.html, /data-goal-board/);
});

test("renderGoalPanel 转义 skill 名，不把 skill 名当结构", () => {
  const panel = renderGoalPanel({ governance: GOVERNANCE, activeSkills: ['<img src=x onerror=1>'] });
  assert.ok(!panel.html.includes("<img"), "skill 名必须被转义");
  assert.match(panel.html, /<span class="chip">\$&lt;img src=x onerror=1&gt;<\/span>/);
});

test("renderGoalBoard 上面是大 active seq，下面是最近一次输入的小字", () => {
  const html = renderGoalBoard(GOVERNANCE, "把 goal 看板搬到工作台，点开能看详情");
  assert.match(html, /data-goal-board data-goal-seq="3"/);
  assert.match(html, /class="seq-badge is-goal-board"/);
  assert.match(html, /active seq/);
  assert.match(html, /class="goal-board-title"[^>]*>把 goal 看板搬到工作台</);
  assert.match(html, /打点 3 条/);
  assert.match(html, /data-goal-board-open/);
  // 小字那一行 = 最近一次用户输入
  assert.match(html, /class="goal-board-task"[^>]*>把 goal 看板搬到工作台，点开能看详情</);
});

test("renderGoalBoard 目标结束（无 active 帧）时没有看板", () => {
  assert.equal(renderGoalBoard({ active: false, stack: [] }, "某条输入"), "");
  assert.equal(renderGoalBoard(null, "某条输入"), "");
  assert.equal(renderGoalBoard({ active: true }, "某条输入"), "");
});

test("renderGoalBoard 没有用户输入时只显示看板本身，不编造小字", () => {
  const html = renderGoalBoard(GOVERNANCE, "");
  assert.ok(!html.includes("goal-board-task"), "没有输入就不留小字壳");
  assert.match(html, /seq-badge-num">3</);
});

test("renderGoalBoard 的 recovered 标记：存档兜底出来的那一帧显形，活体帧不显", () => {
  const recovered = renderGoalBoard({ ...GOVERNANCE, recovered: true }, "");
  assert.match(recovered, /自快照恢复/);
  assert.match(recovered, /class="chip goal-recovered"/);
  // 活体投影（默认）不带这个痕迹：它不是常驻装饰，只有真从存档兜底时才出现。
  assert.doesNotMatch(renderGoalBoard(GOVERNANCE, ""), /自快照恢复/);
});

test("renderGoalHistory：history 单成一节（只追加的收口账本），不混进看板卡片", () => {
  const governance = {
    active: true,
    history: [
      { goal_id: "g-2", title: "上一轮目标", status: "completed", closed_at: 1700000200, closed_reason: "goal.finish", progress_count: 5 },
      { goal_id: "g-1", title: "更早的目标", status: "aborted", closed_at: 1700000100, closed_reason: "goal.abort", progress_count: 0 },
    ],
  };
  const html = renderGoalHistory(governance);
  assert.match(html, /data-goal-history-count="2"/);
  assert.match(html, /历史目标 · 2/);
  assert.match(html, /data-goal-history="g-2" data-goal-history-status="completed"/);
  assert.match(html, /data-goal-history="g-1" data-goal-history-status="aborted"/);
  assert.match(html, /COMPLETED/);
  assert.match(html, /goal\.finish/);
  assert.match(html, /打点 5 条/);
  // progress_count=0 时不写"打点 0 条"（那是"没记到"而不是"没做过"）
  assert.doesNotMatch(html, /打点 0 条/);
  // 账本不得混进看板卡片：卡片只写 active seq
  const board = renderGoalBoard(governance, "");
  assert.ok(!board.includes("g-1"), "已收口目标不得出现在看板主体");
  assert.ok(!board.includes("g-2"), "已收口目标不得出现在看板主体");
});

test("renderGoalHistory：空账本 / 缺 id 的条目都不留空壳，内容一律转义", () => {
  assert.equal(renderGoalHistory(null), "");
  assert.equal(renderGoalHistory({ history: [] }), "");
  assert.equal(renderGoalHistory({ history: [{ title: "没有编号" }] }), "");
  const html = renderGoalHistory({ history: [{ goal_id: "<b>g-1</b>", title: "<i>标题</i>", status: "completed" }] });
  assert.ok(!html.includes("<i>标题</i>"), "标题必须转义");
  assert.match(html, /&lt;b&gt;g-1&lt;\/b&gt;/);
});

test("renderGoalPanel 把「历史目标」放在看板之后、治理块之前（两者分开显示）", () => {
  const panel = renderGoalPanel({
    governance: { ...GOVERNANCE, history: [{ goal_id: "g-2", title: "上一轮", status: "completed", closed_reason: "goal.finish" }] },
    goalText: "",
    activeSkills: [],
  });
  const board = panel.html.indexOf("data-goal-board");
  const history = panel.html.indexOf("data-goal-history-count");
  const governance = panel.html.indexOf("goal-governance");
  assert.ok(board >= 0 && history > board && governance > history, "顺序：看板 → 历史目标 → 治理块");
});

test("goalActiveSeq 取 goal 记录自己的序号，不是打点条数也不是栈位置", () => {
  const frame = GOVERNANCE.stack[1];
  assert.equal(goalActiveSeq(frame, 1), 3, "g-3 → 3（打点有 3 条只是巧合）");
  assert.equal(goalActiveSeq({ id: "g-11" }, 0), 11);
  assert.equal(goalActiveSeq({ id: "自定义" }, 1), 2, "id 解析不出来才回退栈位置");
  assert.equal(goalActiveSeq({ id: "" }, 4), 5);
});

test("activeGoalFrame 取栈上 active 帧；后端没标时退回栈顶", () => {
  assert.equal(activeGoalFrame(GOVERNANCE).id, "g-3");
  assert.equal(activeGoalFrame({ stack: [{ id: "g-1" }, { id: "g-2" }] }).id, "g-2", "顺序事实在栈本身");
  assert.equal(activeGoalFrame({ stack: [] }), null);
  assert.equal(activeGoalFrame(null), null);
});

test("renderGoalDetail 用属性表逐帧列全字段，栈顶标当前目标", () => {
  const html = renderGoalDetail(GOVERNANCE, "把 goal 看板搬到工作台，点开能看详情");
  assert.match(html, /data-goal-frames="2"/);
  assert.equal((html.match(/<section class="goal-detail-frame(?: is-active)?"/g) || []).length, 2, "两帧各一节");
  assert.equal((html.match(/<section class="goal-detail-frame is-active"/g) || []).length, 1, "只有栈顶标当前");
  for (const label of ["序号", "状态", "标题", "目标正文", "完成条件", "非目标范围", "打点流水", "创建", "更新"]) {
    assert.match(html, new RegExp(`<th scope="row">${label}</th>`), `属性表缺行：${label}`);
  }
  assert.match(html, /3（g-3）/);
  assert.match(html, /看板出到工作台的「目标」子页/);
  assert.match(html, /不做动画/);
  assert.match(html, /<h3>最近一次输入<\/h3>/);
  // 嵌套压栈（2 帧）时详情前面有栈总览；单帧不给冗余的一行表
  assert.match(html, /<h3>活动栈<\/h3>/);
  assert.match(html, /class="workbench-block-count"[^>]*>2 帧</);
  assert.match(html, /goal-stack-table/);
  const single = renderGoalDetail({ active: true, stack: [GOVERNANCE.stack[1]] }, "");
  assert.ok(!single.includes("goal-stack-table"), "单帧不渲染只含一行的栈总览表");
});

test("renderGoalDetail 的打点流水是完整的（不是卡片那一行的最近 3 条）", () => {
  const frame = {
    id: "g-1", title: "流水", status: "active", active: true,
    progress: [{ content: "p3" }],
    progress_all: [{ kind: "milestone", content: "p1" }, { kind: "finding", content: "p2" }, { kind: "decision", content: "p3" }, { kind: "risk", content: "p4" }]
  };
  const html = renderGoalDetail({ active: true, stack: [frame] }, "");
  for (const mark of ["p1", "p2", "p3", "p4"]) {
    assert.match(html, new RegExp(mark), `完整流水缺 ${mark}`);
  }
  assert.equal((html.match(/class="goal-detail-mark"/g) || []).length, 4);
});

test("renderGoalFrameDetail 空字段写 —，不编造内容", () => {
  const html = renderGoalFrameDetail({ id: "g-0", status: "paused" }, false, 0);
  assert.match(html, /data-goal-detail-status="paused"/);
  assert.match(html, /<span class="muted">—<\/span>/);
  assert.ok(!html.includes("当前目标"), "非栈顶帧不标当前目标");
});

test("renderGoalDetail 空栈返回空串", () => {
  assert.equal(renderGoalDetail({ active: false, stack: [] }), "");
  assert.equal(renderGoalDetail(null), "");
});

test("renderGoalBoard / renderGoalDetail 转义目标内容，不把文本当结构", () => {
  const frame = {
    id: "g-1", title: "<img src=x onerror=1>", status: "active", active: true,
    statement: "<script>alert(1)</script>",
    acceptance: ["<b>验收</b>"],
    progress_all: [{ kind: "milestone", content: "<i>打点</i>" }]
  };
  const board = renderGoalBoard({ stack: [frame] }, "<u>输入</u>");
  assert.ok(!board.includes("<img"), "标题必须被转义");
  assert.ok(!board.includes("<u>输入</u>"), "输入必须被转义");
  const detail = renderGoalDetail({ stack: [frame] }, "<u>输入</u>");
  assert.ok(!detail.includes("<script>"), "正文必须被转义");
  assert.ok(!detail.includes("<b>验收</b>"), "完成条件必须被转义");
  assert.ok(!detail.includes("<i>打点</i>"), "打点内容必须被转义");
});

// ── 续跑操作条（契约 contract/goal_continuation.go）────────────────────
// 这一组用例管住三件事：位置（面板内、卡片之后、不在卡片这个 button 里）、
// 可点性（只读 can_pause / can_continue）、缺失即不渲染（nil = 未装配）。
function frameWithContinuation(continuation) {
  const frame = { id: "g-3", title: "目标", status: "active", active: true };
  if (continuation !== undefined) frame.continuation = continuation;
  return { active: true, goal_id: "g-3", status: "active", stack: [frame] };
}

function strip(html) {
  const match = /<div class="goal-continuation"[^>]*>([\s\S]*?)<\/div>/.exec(html);
  return match ? match[0] : "";
}

// boardDivEnd 找出 `<div class="goal-board">` 的**配对**闭合位置（按 div 深度走），
// 用来证明操作条真的在这个 div 里面，而不是只"看起来在附近"。
function boardDivEnd(html) {
  const start = html.indexOf('<div class="goal-board"');
  if (start < 0) return -1;
  const tag = /<div\b|<\/div>/g;
  tag.lastIndex = start;
  let depth = 0;
  let match;
  while ((match = tag.exec(html))) {
    if (match[0] === "</div>") {
      depth -= 1;
      if (depth === 0) return match.index;
    } else {
      depth += 1;
    }
  }
  return -1;
}

test("renderGoalContinuation：can_pause / can_continue 分别决定两个按钮的 disabled", () => {
  const canPause = strip(renderGoalBoard(frameWithContinuation({ enabled: true, paused: false, can_pause: true, can_continue: false, attempts: 1, max_attempts: 3 }), ""));
  assert.match(canPause, /data-goal-continuation/);
  assert.match(canPause, /data-goal-pause title=/, "can_pause=true → ⏸ 可点");
  assert.match(canPause, /data-goal-continue disabled title=/, "can_continue=false → ⟳ 禁用");
  assert.match(canPause, /续跑 1\/3/);
  assert.match(canPause, /data-goal-continuation-paused="false"/);

  const canContinue = strip(renderGoalBoard(frameWithContinuation({ enabled: true, paused: true, can_pause: false, can_continue: true, attempts: 3, max_attempts: 3 }), ""));
  assert.match(canContinue, /data-goal-pause disabled title=/, "can_pause=false → ⏸ 禁用");
  assert.match(canContinue, /data-goal-continue title=/, "can_continue=true → ⟳ 可点");
  assert.match(canContinue, /data-goal-continuation-paused="true"/);

  // 两个都不可点（能力整块关掉 / 已收口）也必须照视图渲染，不做"没得按就不画"。
  const neither = strip(renderGoalBoard(frameWithContinuation({ enabled: false, paused: false, can_pause: false, can_continue: false, attempts: 0, max_attempts: 3 }), ""));
  assert.match(neither, /data-goal-pause disabled title=/);
  assert.match(neither, /data-goal-continue disabled title=/);
});

test("renderGoalContinuation：disabled 只读投影，不自己推断（can_pause=true 时 paused 也不拦）", () => {
  // 前端若自己写一句 "paused 了就不能暂停"，这里就会红：判据只有视图字段。
  const html = strip(renderGoalContinuation({
    continuation: { enabled: true, paused: true, can_pause: true, can_continue: true, attempts: 0, max_attempts: 3 }
  }));
  assert.match(html, /data-goal-pause title=/);
  assert.match(html, /data-goal-continue title=/);
  assert.ok(!/disabled/.test(html), "两个按钮都不该带 disabled");
});

test("renderGoalContinuation：continuation 为 null / 缺失 → 整条不渲染（不留死按钮）", () => {
  for (const governance of [frameWithContinuation(undefined), frameWithContinuation(null)]) {
    const html = renderGoalBoard(governance, "我发出的最近一次任务");
    assert.ok(!html.includes("data-goal-continuation"), "未装配续跑能力时不渲染操作条");
    assert.ok(!html.includes("data-goal-pause"));
    assert.ok(!html.includes("data-goal-continue"));
  }
  assert.equal(renderGoalContinuation(null), "");
  assert.equal(renderGoalContinuation({}), "");
  assert.equal(renderGoalContinuation({ continuation: "enabled" }), "", "非对象也不当成视图");
  // 面板层同样：操作条不得绕过 renderGoalBoard 从别处冒出来。
  assert.ok(!renderGoalPanel({ governance: frameWithContinuation(undefined), goalText: "" }).html.includes("data-goal-continuation"));
});

test("操作条在目标面板内部：看板块里、看板卡片之后、card 这个 button 之外", () => {
  const html = renderGoalPanel({
    governance: frameWithContinuation({ enabled: true, paused: true, can_pause: false, can_continue: true, attempts: 0, max_attempts: 3 }),
    goalText: "任务",
    activeSkills: ["goal"]
  }).html;
  const boardStart = html.indexOf('<div class="goal-board"');
  const boardEnd = boardDivEnd(html);
  const cardEnd = html.indexOf("</button>");
  const stripAt = html.indexOf("data-goal-continuation");
  assert.ok(boardStart >= 0 && boardEnd > boardStart, "看板块必须闭合在面板内");
  assert.ok(cardEnd > boardStart, "看板卡片（data-goal-board-open）必须在看板块内");
  // 卡片这个 button 先闭合、操作条才出现 → 它是卡片的**兄弟节点**，不是子节点。
  // （HTML 不允许 button 嵌 button：嵌进去按 ⏸ 会先冒泡到卡片，变成点开详情。）
  assert.ok(stripAt > cardEnd, "操作条必须在 data-goal-board-open 这个 button 之外、之后");
  assert.ok(stripAt < boardEnd, "操作条必须在看板块里面（不是挂在面板另一处）");
});

test("操作条内容一律转义（attempts 之类也走 escapeHtml）", () => {
  const html = renderGoalContinuation({
    continuation: { enabled: true, paused: false, can_pause: true, can_continue: false, attempts: "<b>1</b>", max_attempts: 3 }
  });
  assert.ok(!html.includes("<b>1</b>"), "数字字段被塞字符串时也不能当结构");
});
