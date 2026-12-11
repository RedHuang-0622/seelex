import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  TEAM_BOARD_CSS,
  effStatus,
  formatEventTime,
  ganttModel,
  itemDepsOf,
  itemProgress,
  itemStatus,
  itemsOfMilestone,
  memberCurrentSessionOf,
  memberAvatar,
  memberKindOf,
  memberMessagesOf,
  memberOf,
  memberQueueOf,
  memberStatusOf,
  memberWorkOf,
  milestoneDepsOf,
  milestoneEff,
  milestoneStatus,
  milestonesOf,
  orderMilestones,
  orderWorkItems,
  parseTeamPageRef,
  renderMilestoneDetail,
  renderTeamAudit,
  renderTeamBoard,
  renderTeamGantt,
  renderTeammateDetail,
  renderTeamPage,
  renderTeamQueue,
  renderWorkItemDetail,
  roleSlotOf,
  summarizeTeam,
  teamPageRef,
  teamPageTitle,
  teammateSessionEntry,
  workItemsOf,
} from "./team-board-view.js";

const SRC = readFileSync(new URL("./team-board-view.js", import.meta.url), "utf8");
const APP = readFileSync(new URL("./app.js", import.meta.url), "utf8");
const PAGE = readFileSync(new URL("./page-workbench.js", import.meta.url), "utf8");
const INDEX = readFileSync(new URL("./index.html", import.meta.url), "utf8");
const STYLES = readFileSync(new URL("./styles.css", import.meta.url), "utf8");

// 夹具一：里程碑 + 工作项口径的计划（**没有 stages**，2026-10-03 Work Item 形状）。
// 一个 Work Item 一个 teammate 一套 Session + worktree。
//
// 覆盖：里程碑屏障（m-ship 依赖 m-build）+ 里程碑内 DAG（wi-impl←wi-req、wi-test←wi-impl）
// + 一条 interrupted（抬红的线框色，仍是"可重派"）。
const MS_PLAN = {
  team_id: "v-model",
  version: 7,
  members: [
    { role: "pm", role_session_id: "s-v-model-pm", worktree: "seelex/pm", status: "idle" },
    {
      role: "exec",
      role_session_id: "s-v-model-exec",
      worktree: "seelex/exec",
      status: "running",
      queue: ["实现"],
      messages: [{ at: "2026-10-03T09:12:00", role: "exec", work_item: "wi-impl", text: "[wi-impl] 实现：跑完，等待 leader 评估" }],
    },
    { role: "test_case", role_session_id: "s-v-model-test", worktree: "seelex/test-case", tools_policy: "readonly", status: "idle" },
  ],
  milestones: [
    { id: "m-build", name: "构建", status: "active", content: "构建通过：四件工作项全部落地" },
    { id: "m-ship", name: "发布", depends_on: ["m-build"], status: "pending", after: ["accept"] },
  ],
  work_items: [
    {
      id: "wi-req", milestone: "m-build", role: "pm", name: "需求澄清",
      description: "把需求拆成可验收的条目", goal: "需求条目与验收用例逐条对应", status: "done",
    },
    {
      id: "wi-impl", milestone: "m-build", role: "exec", name: "实现",
      description: "改 team-board-view.js 的渲染口径", goal: "看板能看见里程碑下的工作项",
      status: "running", depends_on: ["wi-req"], session_id: "s-v-model-exec-wi-wi-impl",
      worktree: "seelex/exec-wi-impl", live: true, interrupted: true, handle: "a7", note: "实现：跑完，等 leader 评估",
    },
    { id: "wi-test", milestone: "m-build", role: "test_case", name: "用例跟进", status: "pending", depends_on: ["wi-impl"] },
    { id: "wi-ship", milestone: "m-ship", role: "exec", name: "发布", status: "pending" },
  ],
};

// 依赖槽位甘特夹具：横轴仍然是 DAG 槽位，不读取 started_at / finished_at，也不编工期。
const TIME_PLAN = {
  team_id: "timed-team",
  version: 3,
  members: [
    { role: "pm", status: "free", worktree: "seelex/pm" },
    { role: "exec", status: "running", worktree: "seelex/exec", tools_policy: "readwrite" },
  ],
  milestones: [
    { id: "m-build", name: "构建", status: "active", content: "把执行过程放进时间轴" },
    { id: "m-ship", name: "发布", depends_on: ["m-build"], status: "pending" },
  ],
  work_items: [
    {
      id: "wi-req", milestone: "m-build", role: "pm", name: "需求澄清",
      status: "done",
    },
    {
      id: "wi-impl", milestone: "m-build", role: "exec", name: "实现时间轴",
      status: "running", depends_on: ["wi-req"],
    },
    {
      id: "wi-test", milestone: "m-build", role: "exec", name: "回归验证",
      status: "pending", depends_on: ["wi-impl"],
    },
    {
      id: "wi-ship", milestone: "m-ship", role: "exec", name: "发布",
      status: "pending",
    },
  ],
};

// 夹具二：老口径（阶段制时代）的计划——**只有 stages、没有里程碑也没有工作项**。
// 阶段口径已整条退场：这份计划在看板上就是"没有可看的编排"（整块退场）。
const STAGES_ONLY = {
  team_id: "legacy",
  version: 1,
  stages: [
    { id: "fix", roles: ["impl"], depends_on: [] },
    { id: "verify", roles: ["verify"], depends_on: ["fix"] },
  ],
  members: [{ role: "impl", role_session_id: "s-legacy-impl" }],
};

// 夹具三：**数组序不是拓扑序**的计划（里程碑与工作项都倒着声明）。
// 用它钉住口径 1：行序只能是依赖拓扑序，不许按数组序硬排。
const SHUFFLED = {
  team_id: "shuffled",
  version: 1,
  milestones: [{ id: "m2", depends_on: ["m1"] }, { id: "m1" }],
  work_items: [
    { id: "b2", milestone: "m2", role: "r2", status: "pending", depends_on: ["b1"] },
    { id: "b1", milestone: "m2", role: "r2", status: "pending" },
    { id: "a2", milestone: "m1", role: "r1", status: "pending", depends_on: ["a1"] },
    { id: "a1", milestone: "m1", role: "r1", status: "pending" },
  ],
};

// 夹具四：空里程碑（名下没有工作项）——它不画空条，画一枚零宽菱形，落在屏障前驱的右端那一格。
const MS_EMPTY = {
  team_id: "empty-ms",
  milestones: [{ id: "m-a", name: "有活的一块" }, { id: "m-b", name: "还没排活的一块", depends_on: ["m-a"] }],
  work_items: [{ id: "a1", milestone: "m-a", role: "r", name: "甲", status: "done" }],
};

// panelsOf 只取详情页**面板**那一段（返回键之外的全部内容）。用它证明"Work Item 页被两种父页
// 复用的是同一个渲染件"：从里程碑进来与从 teammate 进来，面板逐字节相同。
function panelsOf(html) {
  const at = html.indexOf('<div class="team-page-panels">');
  assert.ok(at > 0, "详情页必须有面板容器");
  return html.slice(at);
}

// tilesOf 取出详情页里的页签 key（顺序 = 渲染顺序）。
function tilesOf(html) {
  return [...html.matchAll(/data-team-tab="([^"]+)"/g)].map(match => match[1]);
}

// styleAttrs 取出渲染结果里所有 style="…"（用于钉"渲染件不写像素"）。
function styleAttrs(html) {
  return [...html.matchAll(/style="([^"]*)"/g)].map(match => match[1]);
}

// ── 纯函数：里程碑 / 工作项 ──────────────────────────────────────

test("milestonesOf / workItemsOf / itemStatus 只搬事实（空状态 = pending）", () => {
  assert.equal(milestonesOf(MS_PLAN).length, 2);
  assert.equal(workItemsOf(MS_PLAN).length, 4);
  assert.equal(itemsOfMilestone(MS_PLAN, "m-build").length, 3);
  assert.equal(itemStatus({}), "pending");
  assert.equal(itemStatus({ status: "RUNNING" }), "running");
  assert.equal(milestoneStatus({}), "pending");
  assert.equal(milestoneStatus({ status: "ACTIVE" }), "active");
  assert.deepEqual(milestoneDepsOf({ depends_on: [" m1 ", "", "m2"] }), ["m1", "m2"]);
  assert.deepEqual(itemDepsOf({ depends_on: [" a ", null] }), ["a"]);
});

test("(c) effStatus 是**工作项**线框色的唯一判据：四色映射 + interrupted 抬红 + killed 同一条红", () => {
  assert.equal(effStatus({ status: "running" }), "running");
  assert.equal(effStatus({ status: "done" }), "done");
  assert.equal(effStatus({ status: "review" }), "review");
  assert.equal(effStatus({ status: "pending" }), "pending");
  assert.equal(effStatus({ status: "failed" }), "failed");
  assert.equal(effStatus({ status: "killed" }), "failed");
  assert.equal(effStatus({ status: "running", interrupted: true }), "failed", "中断先抬红");
  assert.equal(effStatus({}), "pending");
});

test("(c2) milestoneEff 是**里程碑**线框色的唯一判据：active 不能落成 pending", () => {
  // 里程碑的状态字面量只有 pending / active / done（sessionstore 的白名单）——比工作项少一个
  // review、也没有 interrupted。复用 effStatus 会把 active 读成"还没开始"，所以两者分开。
  assert.equal(milestoneEff({ status: "active" }), "running");
  assert.equal(milestoneEff({ status: "done" }), "done");
  assert.equal(milestoneEff({ status: "pending" }), "pending");
  assert.equal(milestoneEff({}), "pending");
  assert.equal(milestoneEff({ status: "failed" }), "failed");
});

test("orderMilestones 按屏障依赖排层号；缺依赖与成环都显形（不静默丢里程碑）", () => {
  const ordered = orderMilestones({
    milestones: [
      { id: "m3", depends_on: ["m2"] },
      { id: "m2", depends_on: ["m1"] },
      { id: "m1" },
      { id: "m-missing", depends_on: ["nope"] },
      { id: "m-loop-a", depends_on: ["m-loop-b"] },
      { id: "m-loop-b", depends_on: ["m-loop-a"] },
    ],
  });
  // 指向不存在的里程碑那条边**被忽略**（它在计划里画不出来）：m-missing 因此与 m1 同层，
  // 按声明序排在同一批里 —— 缺依赖只在这里显形成 missing_deps，不改排序。
  assert.deepEqual(ordered.filter(item => !item.cyclic).map(item => item.id), ["m1", "m-missing", "m2", "m3"]);
  assert.deepEqual(ordered.map(item => item.depth), [0, 0, 1, 2, 0, 0]);
  assert.deepEqual(ordered.find(item => item.id === "m-missing").missing_deps, ["nope"]);
  assert.equal(ordered.filter(item => item.cyclic).length, 2, "成环的两个接在末尾（层号归 0），不静默丢");
});

test("orderWorkItems 只在里程碑内排 DAG，并把「前置没验收」标成被卡住", () => {
  const ordered = orderWorkItems(itemsOfMilestone(MS_PLAN, "m-build"), new Map(workItemsOf(MS_PLAN).map(item => [item.id, item])));
  assert.deepEqual(ordered.map(item => item.id), ["wi-req", "wi-impl", "wi-test"]);
  assert.equal(ordered.find(item => item.id === "wi-impl").blocked, false, "wi-req 已 done：不被卡住");
  assert.equal(ordered.find(item => item.id === "wi-test").blocked, true, "wi-impl 还在跑：被卡住");
});

test("memberQueueOf / memberStatusOf / memberMessagesOf / memberWorkOf：队列 = 没完成的工作项（销项即出队）", () => {
  assert.deepEqual(memberQueueOf(MS_PLAN, "exec"), ["实现"]);
  assert.deepEqual(memberQueueOf(MS_PLAN, "pm"), []);
  assert.equal(memberStatusOf(MS_PLAN, "exec"), "running");
  assert.equal(memberStatusOf(MS_PLAN, "pm"), "free", "idle 不是第二个词：收敛到 free");
  assert.equal(memberStatusOf(MS_PLAN, "nobody"), "free");
  assert.equal(memberMessagesOf(MS_PLAN, "exec").length, 1);
  assert.deepEqual(memberMessagesOf(MS_PLAN, "pm"), []);
  // memberWorkOf 是**全部**名下工作项（含已销项）：侧边栏报的是"负责几件事、做完几件"。
  assert.deepEqual(memberWorkOf(MS_PLAN, "exec").map(item => item.id), ["wi-impl", "wi-ship"]);
  assert.deepEqual(memberWorkOf(MS_PLAN, "pm").map(item => item.id), ["wi-req"]);
  assert.equal(memberOf(MS_PLAN, "exec").worktree, "seelex/exec");
  assert.equal(memberOf(MS_PLAN, "nobody"), null);
});

test("summarizeTeam 只报事实计数（里程碑 / 工作项 / 在编 / 作业；不报阶段）", () => {
  const summary = summarizeTeam(MS_PLAN, [
    { handle: "a1", state: "running" },
    { handle: "a2", state: "done" },
    { handle: "a3", state: "failed" },
    { handle: "a4", state: "killed" },
    { handle: "a5" },
  ]);
  assert.deepEqual(summary, {
    members: 3,
    milestones_total: 2,
    milestones_done: 0,
    items_total: 4,
    items_done: 1,
    items_running: 1,
    items_review: 0,
    items_failed: 0,
    jobs_running: 1,
    jobs_failed: 2,
    jobs_done: 1,
  });
  assert.equal(Object.keys(summary).some(key => key.includes("stage")), false, "阶段口径不得回流");
});

test("(timeline) 依赖槽位甘特轴：一格一层，不把执行时间读成工期", () => {
  const model = ganttModel(TIME_PLAN);
  assert.equal(model.axis.mode, "sequence");
  assert.equal(model.axis.start, 0);
  assert.equal(model.axis.end, model.slots);
  const byID = new Map(model.rows.map(row => [row.id, row]));
  const req = byID.get("wi-req");
  const impl = byID.get("wi-impl");
  assert.ok(req.offset >= 0 && req.offset < req.span);
  assert.equal(impl.slot, 1);
  assert.equal(byID.get("wi-test").slot, 2);
  assert.equal(req.span, 1 / model.slots);
  const html = renderTeamGantt(TIME_PLAN);
  assert.match(html, /data-axis-mode="sequence"/);
  assert.match(html, /依赖槽位甘特图/);
  assert.match(html, /data-item="wi-impl"[^>]*data-slot="1"/);
  assert.doesNotMatch(html, /执行时间轴|工期|开始时间|结束时间/);
  assert.doesNotMatch(html, /🔒|🔓|✅|👥|🧩|⏱/, "看板不使用表情包充当图标");
  assert.match(html, /class="icon material-icon"/, "锁 / 状态 / 成员入口使用 Material 图标");
});

test("(members) teammate 成员排：头像 + 状态点 + 队列徽标在同一行，不套卡片、零文字", () => {
  const html = renderTeamQueue(TIME_PLAN);
  assert.match(html, /class="team-roster-row is-running"/);
  assert.match(html, /class="team-roster-avatar"/);
  assert.match(html, /class="team-roster-dot" data-s="running"/, "状态点仍在（running 染 running 色）");
  // 头像必须是生成的 SVG 身份图，而不是通用 person 图标。
  assert.match(html, /class="identicon"/);
  assert.doesNotMatch(html, /class="team-roster-avatar"><svg class="icon material-icon"/, "头像不许再用通用 person 图标");
  // 没有卡片外壳：行本身不带 border/radius 以外的"卡片"类名。
  assert.doesNotMatch(html, /team-member-card|team-member-main|team-member-workload/);
  // 零文字（2026-11-07 口径）：被撤下的小字进头像 title。
  assert.doesNotMatch(html, /team-roster-body|team-roster-name|team-roster-state"|team-roster-work/);
  assert.match(html, /data-team-member-open="exec"[^>]*title="[^"]*@exec[^"]*"/, "归属与负担在头像 title 里");
});

// ── 侧边栏 ①：里程碑格栅（只画里程碑；WI 编号 / 内容摘要 / 一格一层）────────────

test("① 格栅：一块里程碑 = 抬头一行 + 名下工作项**各占一行**（没有边、没有箭头）", () => {
  const html = renderTeamGantt(MS_PLAN);
  assert.equal((html.match(/<section class="team-gantt-group"/g) || []).length, 2, "两个里程碑两块");
  assert.equal((html.match(/class="team-gantt-item-row"/g) || []).length, 4, "四件工作项 = 四行");
  assert.equal((html.match(/class="team-gantt-bar(?: is-wrapped)?" data-eff=/g) || []).length, 4, "一行一件事（4 件工作项 = 4 条）");
  assert.doesNotMatch(html, /team-dag-frame|team-dag-cell|team-dag-gate/, "大框 / 旧格子 / 闸门带都随旧结构退场");
  assert.doesNotMatch(html, /team-dag-edge|-arrow/, "不画箭头：依赖不在几何里表达");
  assert.match(renderTeamGantt(SHUFFLED), /data-milestone-id="m1"/);
  assert.equal(renderTeamGantt({ milestones: [] }), "");
});

test("① 一行一件事：一行恒有且只有一个格子，宽度恒等于一层（不切、不叠、不挤）", () => {
  // 口径校正（2026-10-08）：上一版把同槽并行的几件**横切成 n 小格**（--n / --k），一件工作项
  // 在屏幕上只剩半格宽——"两件事"与"一件事被切开"就分不出来了。工作项在工作项这一级是不可
  // 再分的单位：一件一行、一行一格。
  const html = renderTeamGantt(MS_PLAN);
  const rows = html.split('<div class="team-gantt-item-plot').slice(1);
  assert.equal(rows.length, 4, "每一件工作项一行");
  for (const row of rows) {
    assert.equal((row.split("</div>")[0].match(/class="team-gantt-bar(?: is-wrapped)?" data-eff=/g) || []).length, 1, "一行里只有一个条");
  }
  assert.doesNotMatch(html, /--n:|--k:|data-same-slot/, "槽内等分那一套已退场");
  assert.doesNotMatch(TEAM_BOARD_CSS, /var\(--n,|var\(--k,/, "CSS 里也不再有 --n / --k");
  assert.match(html, /class="team-gantt-summary-bar"/, "里程碑汇总条有明确标签与进度");
});

test("① 里程碑抬头行读得到状态图标 / 名字 / 依赖徽标 / 进度环 / n/m（id 与摘要进 tooltip）", () => {
  const html = renderTeamGantt(MS_PLAN);
  assert.match(html, /data-milestone-id="m-build"[^>]*data-status="active"[^>]*data-eff="running"[^>]*data-locked="false"[^>]*data-layer="0"[^>]*data-sum-start="0"[^>]*data-sum-end="3"[^>]*data-empty="false"[^>]*data-items="3"/);
  assert.match(html, /data-milestone-id="m-ship"[^>]*data-status="pending"[^>]*data-eff="pending"[^>]*data-locked="true"/);
  // 抬头可读文字只有人类名字；id 在入口的 data-tip 里（点开才是详情页抬头的那两格）。
  assert.match(html, /data-team-ms-open="m-build"[^>]*data-tip="打开里程碑详情页：m-build/);
  assert.match(html, /team-gantt-group-name[^>]*>构建</);
  assert.match(html, /team-gantt-group-name[^>]*>发布</);
  // 进度 = 名下工作项的 done/total（不是"这个人几件事"），数字 + 进度环同源。
  assert.match(html, /title="名下工作项：1 已完成 \/ 共 3">1\/3</);
  assert.match(html, /title="名下工作项：0 已完成 \/ 共 1">0\/1</);
  assert.match(html, /class="team-gantt-ring"/, "抬头有进度环");
  // 名下工作项**一件一行**（行序 = 里程碑内拓扑序），每行读得到名字 / 状态 / 归属头像；
  const build = html.slice(html.indexOf('data-milestone-id="m-build"'), html.indexOf('data-milestone-id="m-ship"'));
  assert.deepEqual([...build.matchAll(/<button type="button" class="team-dag-wi-open is-openable" data-team-page-open="item:([^"]+)"/g)].map(m => m[1]),
    ["wi-req", "wi-impl", "wi-test"]);
  assert.match(build, /team-dag-wi-open[^>]*>实现</, "行里读得到工作项名字");
  assert.match(build, /依赖槽 1/, "行内读得到依赖槽位（任务条 title：位置是几何事实，不占左列）");
  assert.doesNotMatch(build, /team-dag-ms-wis/, "抬头行的编号串已退场");
  // 里程碑内容是**整句正文**：挂在里程碑入口的悬停说明里，正文归详情页。
  assert.match(html, /data-team-ms-open="m-build"[^>]*data-tip="[^"]*· 内容：构建通过：四件工作项全部落地"/);
  assert.doesNotMatch(html, /team-dag-ms-summary|team-dag-ms-meta/, "抬头第二行 meta / 内容摘要已退场");
});

test("① 左列只读「这是什么」：头像 + 名字 + 状态图标；编号 / 归属 / 状态词都让给别处", () => {
  // 注意力分层口径（2026-11-07）：左列要回答的只有一个问题——"这一行是什么"。可读文字只剩
  // 事项名；编号在 tooltip 与详情页，归属由行首 identicon 头像承担，状态词在图标 aria-label 里。
  const html = renderTeamGantt(MS_PLAN);
  const labelStart = html.indexOf('<div class="team-gantt-item-label">');
  const label = html.slice(labelStart, html.indexOf('<div class="team-gantt-item-plot', labelStart));
  assert.match(label, /data-identicon="agent:pm"/, "行首是归属头像（可点开详情页的入口仍是这一行）");
  assert.match(label, /data-team-page-open="item:wi-req"[^>]*>需求澄清</, "左列可读文字 = 名字（可点开详情页）");
  // 可见文字只有事项名：编号 / 归属 / 状态词 / 位置都只在属性（tooltip、aria）与详情页里。
  assert.equal(label.replace(/<[^>]+>/g, "").trim(), "需求澄清", "左列可见文字只有事项名");
  assert.doesNotMatch(label, /team-gantt-item-position|team-gantt-item-role|team-gantt-bar-state/, "旧左列文字结构退场");
  // 状态在左列只剩图标：语义必须仍在（role=img + aria-label + title），不是"删掉了事"。
  assert.match(label, /class="team-gantt-item-state" data-eff="done" role="img" aria-label="已完成" title="工作项状态：done"/);
  // 被移走的信息仍在原处可读：任务条 title（悬停全文，含编号 / 归属 / 位置 / 进度口径）+ 详情页。
  assert.match(html, /title="wi-req · 需求澄清 · 已完成 · 100% · @pm · 依赖槽 0"/);
});

test("① 屏障：locked 里程碑 = 锁图标；依赖徽标 = link 图标 + 个数（全文进 title）", () => {
  const html = renderTeamGantt(MS_PLAN);
  const build = html.slice(html.indexOf('data-milestone-id="m-build"'), html.indexOf('data-milestone-id="m-ship"'));
  const ship = html.slice(html.indexOf('data-milestone-id="m-ship"'));
  // 抬头行图标即状态（2026-11-07）：active 且已放行 = 状态图标（进行中），不再是锁；
  // locked = lock。materialIcon 只输出路径不输出键名，判据落在 data-eff + aria-label 上。
  assert.match(build, /class="team-gantt-item-state" data-eff="running" role="img" aria-label="进行中"/);
  assert.doesNotMatch(build, /team-dag-lock/, "已放行的 active 里程碑不再画锁");
  assert.match(ship, /class="team-dag-lock" role="img" aria-label="屏障未放行"/);
  // 依赖徽标只画 link 图标 + 个数；"等 X 全部完成才放行"全文在 title 与详情页。
  assert.match(ship, /team-dag-ms-dep-badge" title="屏障：等 m-build 全部完成才放行"/);
  assert.doesNotMatch(ship, /team-dag-ms-deps/, "deps 文字（旧第二行）退场");
});

test("① 里程碑行序 = 屏障拓扑序（数组序倒着声明也一样）", () => {
  const html = renderTeamGantt(SHUFFLED);
  assert.ok(html.indexOf('data-milestone-id="m1"') < html.indexOf('data-milestone-id="m2"'), "m1 必须排在 m2 之前");
  const drawn = html.slice(html.indexOf('data-milestone-id="m1"'), html.indexOf('data-milestone-id="m2"'));
  assert.match(drawn, /data-layer="0"/);
  assert.match(html, /data-milestone-id="m2"[^>]*data-layer="1"/);
});

test("① 刻度尺：横轴写的是依赖槽位（不是时间），刻度 0..slots，零文字 + info 图标", () => {
  const html = renderTeamGantt(MS_PLAN);
  // basis 文案收进 info 图标的 title / aria-label（2026-11-07 口径：刻度尺零文字）。
  assert.match(html, /title="横轴 = 依赖槽位（非时间）· 1 格 = 1 层依赖"/);
  assert.doesNotMatch(html, /里程碑 \/ 工作项|状态 · 成员 · 依赖槽/, "刻度尺左列文字退场");
  const ticks = [...html.matchAll(/data-tick="([^"]+)"/g)].map(match => Number(match[1]));
  assert.deepEqual(ticks.map(value => Math.round(value * 3)), [0, 1, 2, 3], "slots = 3");
  assert.match(html, /style="--team-gantt-columns:3"/);
  assert.doesNotMatch(html, /工期|开始时间|结束时间|日期/, "格栅不许被读成工期：一个时间词都不出现");
});

test("② 甘特条的 x/宽只有槽位比例变量，像素几何由 CSS 给", () => {
  const html = renderTeamGantt(MS_PLAN);
  const styles = styleAttrs(html);
  assert.ok(styles.length > 0);
  for (const style of styles) {
    assert.doesNotMatch(style, /px/, `渲染件不写像素（几何只有 CSS 一份）：${style}`);
    assert.doesNotMatch(style, /width|height|left|top/, `渲染件不写定位：${style}`);
  }
  assert.match(html, /class="team-gantt-bar" data-eff="done" data-item="wi-req" style="--slot:1"/);
  // 2026-11-07 真机口径：条 = 表格单元本身。格子（plot）自己就是网格，条是格子里的
  // 占位单元——填色与描边直接长在单元格上，不再浮一个独立小块出来。
  assert.match(TEAM_BOARD_CSS, /\.team-gantt-item-plot\s*\{[^}]*display:\s*grid/);
  assert.match(TEAM_BOARD_CSS, /\.team-gantt-bar\s*\{[^}]*grid-column:\s*var\(--slot\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-gantt-bar\s*\{[^}]*height:\s*100%/);
  assert.doesNotMatch(TEAM_BOARD_CSS, /\.team-gantt-bar\s*\{[^}]*position:\s*absolute/, "条不许再绝对定位浮在格子里");
});

test("(a) 槽位 = max(end(deps))（finish→start 紧贴前驱右端）；倒序声明也一样", () => {
  const model = ganttModel(SHUFFLED);
  const byID = new Map(model.rows.map(row => [row.id, row]));
  assert.equal(byID.get("a1").slot, 0);
  assert.equal(byID.get("a2").slot, 1);
  assert.equal(byID.get("b1").slot, 0);
  assert.equal(byID.get("b2").slot, 1);
  for (const row of model.rows) {
    for (const dep of row.depends_on) {
      const source = byID.get(dep);
      if (source) assert.ok(row.slot >= source.end, `${row.id} 必须紧贴在 ${dep} 右端之后`);
    }
  }
});

test("(b) 跨度 = 名下工作项的 min(slot)..max(end)：事实在 model 里，抬头行用**文字**说", () => {
  const model = ganttModel(MS_PLAN);
  const build = model.frames.find(frame => frame.id === "m-build");
  assert.deepEqual(build.sum, { s: 0, e: 3, empty: false });
  assert.equal(build.total, 3);
  assert.equal(build.done, 1);
  const ship = model.frames.find(frame => frame.id === "m-ship");
  assert.deepEqual(ship.sum, { s: 0, e: 1, empty: false });
  const html = renderTeamGantt(MS_PLAN);
  assert.ok(build.window);
  assert.match(html, /class="team-gantt-summary-bar"[^>]*--slot:1;--slot-span:3;--progress:0\.33/, "汇总条按列占位覆盖这一块的依赖槽位跨度");
});

test("(c) 空里程碑：只写「尚未排活」，不画任何几何", () => {
  const model = ganttModel(MS_EMPTY);
  const empty = model.frames.find(frame => frame.id === "m-b");
  assert.deepEqual(empty.sum, { s: 1, e: 1, empty: true }, "事实照旧算得出（接在屏障前驱的右端）");
  const html = renderTeamGantt(MS_EMPTY);
  assert.match(html, /data-milestone-id="m-b"[^>]*data-empty="true"/);
  const emptyGroup = html.slice(html.indexOf('data-milestone-id="m-b"'));
  assert.match(emptyGroup, /尚未排活/);
  assert.doesNotMatch(emptyGroup, /team-gantt-summary-bar/, "空里程碑不画汇总条");
});

test("(d) 两条颜色通道正交：甘特条只吃状态令牌（描边/填充/虚实），归属走行首头像", () => {
  const html = renderTeamGantt(MS_PLAN);
  const bar = html.match(/<span class="team-gantt-bar" data-eff="([^"]+)" data-item="([^"]+)" style="([^"]*)"/);
  assert.ok(bar);
  assert.doesNotMatch(bar[3], /status-|role-/, "条上只写几何变量，状态色与身份色都由别的通道承担");
  assert.match(TEAM_BOARD_CSS, /\.team-board \[data-eff="running"\]\s*\{\s*--row-line:\s*var\(--status-running\)/);
  // 五状态各一条（描边只引既有令牌）；pending 另加虚线。
  assert.match(TEAM_BOARD_CSS, /\.team-board \[data-eff="done"\]\s*\{\s*--row-line:\s*var\(--status-done\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-board \[data-eff="review"\]\s*\{\s*--row-line:\s*var\(--status-info\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-board \[data-eff="failed"\]\s*\{\s*--row-line:\s*var\(--status-failed\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-board \[data-eff="pending"\]\s*\{\s*--row-line:\s*var\(--status-idle\)/);
  // M6 新口径：实色 token + 圆角 + 白字状态文案（不再透明底 / 不再描边加粗）。
  assert.match(TEAM_BOARD_CSS, /\.team-gantt-bar\[data-eff="done"\]\s*\{[^}]*background:\s*var\(--wi-fill-done\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-gantt-bar\[data-eff="pending"\]\s*\{[^}]*background:\s*var\(--wi-fill-pending\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-gantt-bar\[data-eff="failed"\]\s*\{[^}]*background:\s*var\(--wi-fill-failed\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-gantt-bar\s*\{[^}]*border-radius:\s*var\(--r-sm\)/);
  // 身份左沿退场：条不再承载归属，行首头像承担（同一 role 的头像跨行一致，见 (e)）。
  assert.equal(/border-left:\s*3px solid var\(--team-dag-role-color/.test(TEAM_BOARD_CSS), false);
});

test("(e) 同一位 teammate 的头像跨行一致、跨重渲染不变；不同位不同图", () => {
  const plan = {
    milestones: [{ id: "m", name: "M" }],
    work_items: [
      { id: "x1", milestone: "m", role: "colour-alpha", name: "甲" },
      { id: "x2", milestone: "m", role: "colour-beta", name: "乙" },
      { id: "x3", milestone: "m", role: "colour-alpha", name: "丙" },
    ],
  };
  const first = renderTeamGantt(plan);
  const second = renderTeamGantt(plan);
  assert.equal(first, second, "同一份输入连渲两次逐字节相同");
  const avatar = (html, id) => html.match(new RegExp(`data-item="${id}"[\\s\\S]*?data-identicon="([^"]+)"`))[1];
  assert.equal(avatar(first, "x1"), avatar(first, "x3"), "同一位 teammate 的头像相同");
  assert.notEqual(avatar(first, "x1"), avatar(first, "x2"), "不同位不同图");
});

test("(f) 身份由 role 名哈希决定：跨刷新/跨顺序稳定，不再按登记序漂移", () => {
  // 上一版用"首次进入渲染的次序"登记色槽，于是计划里增减一位就把后面所有人的颜色整体挤一位。
  // 现在身份只吃 role 名（identicon 的 SHA-256 摘要），与调用顺序、列表长度、会话号都无关。
  const first = renderTeamGantt({
    milestones: [{ id: "m", name: "M" }],
    work_items: [{ id: "w1", milestone: "m", role: "alpha", name: "甲" }],
  });
  const afterOther = renderTeamGantt({
    milestones: [{ id: "m", name: "M" }],
    work_items: [
      { id: "w0", milestone: "m", role: "beta", name: "乙" },
      { id: "w1", milestone: "m", role: "alpha", name: "甲" },
    ],
  });
  const avatar = (html) => html.match(/data-item="w1"[\s\S]*?data-identicon="([^"]+)"/)[1];
  assert.equal(avatar(first), avatar(afterOther), "前面多了一位，alpha 的身份不许变");
  // 同一 role 的身份令牌（--role-*，成员排仍在用）由 roleSlotOf 单点折算。
  assert.match(renderTeamQueue({ members: [{ role: "alpha", status: "free" }] }), /--team-dag-role-color:var\(--role-\d\)/);
  assert.equal(roleSlotOf("alpha"), roleSlotOf("alpha"));
  assert.ok(roleSlotOf("alpha") >= 0 && roleSlotOf("alpha") < 6);
  assert.equal(roleSlotOf(""), 0, "空 role 有确定的落点，不是随机的");
  // 斜纹那条防撞色通道随"登记序"一起退场：识别冗余改由头像几何承担。
  assert.equal(TEAM_BOARD_CSS.includes("is-wrapped"), false);
});

test("(f2) 同槽并行 = 两行同一列（工作项不被切开，也不会互相盖住）", () => {
  // 上一版为了"后画的盖住先画的"把一格横切成 n 小格（--n / --k）。口径校正（2026-10-08）：
  // 工作项是**行**这个轴上的单位——一件一行，同槽的两件就是两行同一列（x 相同、y 不同），
  // 既不互相遮挡，也不会把"一件事"画成半格。
  const plan = {
    milestones: [{ id: "m", name: "M" }],
    work_items: [
      { id: "z1", milestone: "m", role: "pm", name: "甲", status: "done" },
      { id: "z2", milestone: "m", role: "pm", name: "乙", status: "failed", depends_on: ["z1"] },
      { id: "z3", milestone: "m", role: "pm", name: "丙", status: "running", depends_on: ["z1"] },
    ],
  };
  const html = renderTeamGantt(plan);
  const rows = html.split('<div class="team-gantt-item-plot').slice(1);
  assert.equal(rows.length, 3, "三件 = 三行");
  assert.deepEqual(rows.map(row => Number((row.match(/data-slot="(\d)"/) || [])[1])), [0, 1, 1], "z2 / z3 同槽：两行同一列");
  for (const row of rows) {
    assert.equal((row.split("</div>")[0].match(/class="team-gantt-bar(?: is-wrapped)?" data-eff=/g) || []).length, 1, "一行恒一条");
  }
  const bar = id => html.match(new RegExp(`class="team-gantt-bar(?: is-wrapped)?" data-eff="[^"]*" data-item="${id}" style="([^"]*)"`));
  assert.match(bar("z1")[1], /--slot:1/);
  assert.match(bar("z2")[1], /--slot:2/);
  assert.match(bar("z3")[1], /--slot:2/);
  assert.match(html, /依赖槽 1 · 同槽 2 件并行/, "同槽只报在提示里，不横切任务");
  assert.doesNotMatch(html, /--k:|--n:/);
});

// ── 侧边栏 ②：teammate 条目（一行一位）+ 会话入口 ─────────────────────────

test("③ teammate 成员排（零文字）：头像入口 / 队列徽标 / title 全文，一位一位", () => {
  const html = renderTeamQueue(MS_PLAN);
  assert.equal((html.match(/class="team-roster-row/g) || []).length, 3, "一位一行");
  assert.match(html, /data-team-member-open="exec"[^>]*data-tip="打开 exec 的详情页/);
  // 被撤下的小字全在头像 title 里（2026-11-07 口径）：负担 / 队列 / 工作区 / 权责。
  assert.match(html, /title="[^"]*@exec[^"]*负责 2 件事：已完成 0 件 · 1 件在跑[^"]*队列 1 件[^"]*工作区 seelex\/exec[^"]*"/);
  assert.match(html, /title="[^"]*@test_case[^"]*工具权责 只读[^"]*"/);
  assert.match(html, /class="team-roster-queue" title="队列 1 件">1<\/span>/, "队列数 = 未完成工作项数");
  assert.match(html, /在编 3 位/);
  // 侧边栏不再铺开装配 / 队列明细 / 回执：那些都在详情页里。
  assert.doesNotMatch(html, /team-member-assembly|team-queue-item|team-member-message/);
  assert.equal(renderTeamQueue({ members: [] }), "");
  assert.equal(renderTeamQueue({ plan: MS_PLAN }), "", "没有在编成员 = 这一节退场");
});

test("③b 成员排 3×2 网格翻页：一页六位，多于六位出页脚 ‹ n/m ›，横向 snap", () => {
  const members = Array.from({ length: 8 }, (_, index) => ({ role: `role${index}`, status: "free" }));
  const html = renderTeamQueue({ members });
  assert.equal((html.match(/class="team-roster-page(?: is-current)?"/g) || []).length, 2, "8 位 = 两页（一页 3×2=6 位）");
  assert.equal((html.match(/class="team-roster-row/g) || []).length, 8, "8 位都在（翻页不裁人）");
  assert.match(html, /data-team-queue-goto="-1"/, "页脚上一页按钮");
  assert.match(html, /data-team-queue-goto="1"/, "页脚下一页按钮");
  assert.match(html, /data-team-queue-count>1\/2</, "页码从第一页起");
  assert.match(html, /data-page="0"[^>]*class="team-roster-page is-current"|class="team-roster-page is-current" data-page="0"/, "当前页有标记");
  assert.match(TEAM_BOARD_CSS, /\.team-roster-page \.team-roster\s*\{[^}]*grid-template-columns:\s*repeat\(3,\s*1fr\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-roster-pages\s*\{[^}]*scroll-snap-type:\s*x\s*mandatory/);
  // 六位以内（默认 maxMembers=6）不出页脚：网格直接摆满，不为小队付翻页税。
  const small = renderTeamQueue(MS_PLAN);
  assert.doesNotMatch(small, /data-team-queue-goto/);
  assert.match(small, /class="team-roster-page(?: is-current)?"/, "单页也走同一网格结构");
});

test("③ 每位成员的头像由稳定身份生成：同一位跨渲染一致，不同位不同图", () => {
  const html = renderTeamQueue(MS_PLAN);
  const avatars = [...html.matchAll(/data-identicon="([^"]+)"/g)].map(match => match[1]);
  assert.deepEqual(avatars, ["agent:pm", "agent:exec", "agent:test_case"], "头像绑定 role 身份，不绑会话");
  assert.equal(new Set(avatars).size, avatars.length, "不同成员不许同图");
  assert.equal(renderTeamQueue(MS_PLAN), html, "同一份输入连渲两次逐字节相同");
  // 会话号绝不出现在头像身份里（否则每次启动换头像）。
  assert.doesNotMatch(avatars.join(","), /s-v-model/);
  assert.equal(memberAvatar("exec", 28), memberAvatar("exec", 28));
  assert.notEqual(memberAvatar("exec", 28), memberAvatar("pm", 28));
});

test("③ 成员类型只有一个判据：role=user 是 Human，其余在编 teammate 都是 Agent", () => {
  assert.equal(memberKindOf("user"), "human", "契约常量 TeamworkRoleUser 是唯一 Human 判据");
  assert.equal(memberKindOf("backend"), "agent");
  assert.equal(memberKindOf("Human Reviewer"), "agent", "名字里有 Human 也不算——计划里它仍是 teammate");
  const plan = { members: [{ role: "user", status: "free" }, { role: "backend", status: "free" }], milestones: [], work_items: [] };
  const html = renderTeamQueue(plan);
  assert.match(html, /data-role="user" data-status="free" data-kind="human"/);
  assert.match(html, /data-role="backend" data-status="free" data-kind="agent"/);
  assert.match(html, /Agent 1 · Human 1/, "同一列表里报出两类编制，不拆成两个组件体系");
});

test("③ teammate 会话入口只指向「这件事自己的会话」，绝不回退到员工的历史角色会话", () => {
  const html = renderTeamQueue(MS_PLAN);
  // exec 有在跑的工作项（带 session_id）→ 挂入口（图标 + aria-label，零文字）；pm / test_case 没有 → 不挂。
  assert.match(html, /data-team-role-open="exec" data-team-role-session="s-v-model-exec-wi-wi-impl" data-team-item="wi-impl"/);
  assert.match(html, /class="team-roster-session is-openable"[^>]*aria-label="打开 exec 此刻那件事的会话"/);
  assert.doesNotMatch(html, /data-team-role-open="pm"/);
  assert.doesNotMatch(html, /s-v-model-pm/, "没有自己的会话时连长期角色会话号都不写进去");
  assert.doesNotMatch(html, /s-v-model-exec"/, "入口不是长期角色会话号");
  assert.match(html, /is-openable/, "入口必须与纯文本区分（否则用户看不出这一格可以点）");
});

test("memberCurrentSessionOf：在跑 > 等验收 > 最近开过工；一个都没开过 → 空", () => {
  const plan = {
    members: [{ role: "r" }],
    work_items: [
      { id: "w-old", role: "r", status: "done", session_id: "s-old" },
      { id: "w-review", role: "r", status: "review", session_id: "s-review" },
      { id: "w-run", role: "r", status: "running", session_id: "s-run" },
    ],
  };
  assert.equal(memberCurrentSessionOf(plan, "r").session_id, "s-run");
  const noRunning = {
    members: [{ role: "r" }],
    work_items: [
      { id: "w-old", role: "r", status: "done", session_id: "s-old" },
      { id: "w-review", role: "r", status: "review", session_id: "s-review" },
    ],
  };
  assert.equal(memberCurrentSessionOf(noRunning, "r").session_id, "s-review");
  assert.equal(memberCurrentSessionOf({ members: [{ role: "r" }], work_items: [] }, "r").session_id, "");
  // 后端给了权威字段就认后端（前端只是降级兜底）。
  const provided = { members: [{ role: "r", current_session_id: "s-authority", current_work_item: "w-x" }], work_items: [] };
  assert.deepEqual(memberCurrentSessionOf(provided, "r"), { session_id: "s-authority", work_item: "w-x", name: "" });
});

test("teammateSessionEntry：teammate 只开「这件事自己的会话」，没有就不开；非 teammate 才走角色会话", () => {
  const live = teammateSessionEntry(MS_PLAN, "exec");
  assert.equal(live.kind, "live");
  assert.equal(live.session_id, "s-v-model-exec-wi-wi-impl");
  assert.equal(live.work_item, "wi-impl");
  const none = teammateSessionEntry(MS_PLAN, "pm");
  assert.equal(none.kind, "none");
  assert.match(none.reason, /pm 这一位此刻没有自己的会话/);
  assert.equal(teammateSessionEntry(MS_PLAN, "outsider").kind, "role", "不是 teammate：照旧走角色会话");
  assert.equal(teammateSessionEntry(MS_PLAN, "").kind, "none");
});

// ── 侧边栏 ③：看板整体 / 头部 / 审计 / 转义 / 痕迹 ────────────────────

test("④ 里程碑口径的计划照常出图：里程碑格栅 + teammate 条目都在（装配不在这里）", () => {
  const html = renderTeamBoard({ plan: MS_PLAN, jobs: [], events: [], maxMembers: 6 });
  assert.match(html, /data-team-board data-team-id="v-model"/);
  assert.match(html, /data-team-gantt/);
  assert.match(html, /data-team-queue/);
  assert.doesNotMatch(html, /team-member-assembly/, "装配在 teammate 详情页里");
});

test("④ 老口径（只有 stages）的计划 → 退场：阶段不再是可看的编排", () => {
  assert.equal(renderTeamBoard({ plan: STAGES_ONLY, jobs: [] }), "");
  assert.equal(renderTeamBoard({ plan: null, jobs: [] }), "");
  assert.equal(renderTeamBoard({ plan: { milestones: [], work_items: [] }, jobs: [] }), "");
  assert.equal(renderTeamBoard({}), "");
});

test("④ 渲染件没有阶段口径的残留（jobsByStage / orderStages / roleOwnerStage / stagesOf）", () => {
  for (const ghost of ["jobsByStage", "orderStages", "roleOwnerStage", "stagesOf", "team-stage"]) {
    assert.equal(SRC.includes(ghost), false, `${ghost} 必须随阶段口径一起退场`);
  }
});

test("④ 上一版真甘特的几何随「不画箭头」一起退场（不留没人调的死代码）", () => {
  for (const ghost of [
    "export function layoutTeamGanttEdges", "export function scheduleTeamGanttLayout",
    "export function renderTeamWorkItem", "export function renderWorkItemSessionPanel",
    "edgeSegs", "patchEdgeY", "observeTeamGanttContents",
  ]) {
    assert.equal(SRC.includes(ghost), false, `${ghost} 必须删除（边已不在几何里表达，留着就是第二套几何）`);
  }
  assert.equal(APP.includes("layoutTeamGanttEdges"), false);
  assert.equal(APP.includes("scheduleTeamGanttLayout"), false);
  assert.equal(APP.includes("data-team-item-open"), false, "旧的工作项行入口随行一起退场");
  for (const ghost of ["team-dag-edge", "team-dag-frame", "team-dag-gate", ".team-dag-row ", ".team-dag-bar", "team-dag-grid"]) {
    assert.equal(TEAM_BOARD_CSS.includes(ghost), false, `样式里的 ${ghost} 必须退场`);
  }
});

test("看板头报工作项口径的计数，不再写「阶段」", () => {
  const html = renderTeamBoard({ plan: MS_PLAN, jobs: [{ handle: "a7", state: "running" }], maxMembers: 6, maxJobs: 4 });
  assert.match(html, /工作项 1\/4 完成/);
  assert.match(html, /在编 3\/6/);
  assert.match(html, /1\/4 运行作业/, "active job 上限与 role 上限分开显示");
  assert.match(html, /里程碑 0\/2/);
  assert.doesNotMatch(html, /阶段/);
});

test("句柄投影过期 / 自快照恢复都显形，且与 stale 同屏而不互斥", () => {
  const stale = renderTeamBoard({ plan: MS_PLAN, jobs: [], stale: true });
  assert.match(stale, /句柄投影可能过期/);
  assert.doesNotMatch(renderTeamBoard({ plan: MS_PLAN, jobs: [] }), /句柄投影可能过期/);
  const recovered = renderTeamBoard({ plan: MS_PLAN, jobs: [], recovered: true });
  assert.match(recovered, /自快照恢复/);
  const both = renderTeamBoard({ plan: MS_PLAN, jobs: [], recovered: true, stale: true });
  assert.match(both, /自快照恢复/);
  assert.match(both, /句柄投影可能过期/);
});

test("动态只显示最近 6 条且最新在最上面，时间取 HH:MM 且带 datetime", () => {
  const events = Array.from({ length: 10 }, (_, index) => ({ at: `2026-10-03T13:0${index}:00`, kind: "dispatch", work_item: `wi-${index}` }));
  const html = renderTeamAudit(events);
  const shown = [...html.matchAll(/data-kind="dispatch"/g)].length;
  assert.equal(shown, 6, "侧边栏是尾巴，不是台账");
  assert.doesNotMatch(html, /wi-3</);
  assert.match(html, /wi-9/);
  assert.match(html, /<time class="team-event-at" datetime="2026-10-03T13:09:00">13:09<\/time>/);
  assert.equal(formatEventTime("not-a-time"), "not-a-time");
  assert.equal(formatEventTime(""), "—");
  assert.equal(formatEventTime("2026-10-03T09:05:00Z"), "09:05");
});

test("动态是紧凑时间线：图标表事件类型、一行零 chip、对象可点进详情", () => {
  const events = [
    { at: "2026-10-03T09:00", kind: "plan", detail: "全量计划" },
    { at: "2026-10-03T09:30", kind: "dispatch", role: "exec", work_item: "wi-impl", detail: "派给 exec" },
    { at: "2026-10-03T09:40", kind: "fail", role: "exec", work_item: "wi-ship", detail: "用例红" },
    { at: "2026-10-03T09:50", kind: "milestone", milestone: "m-build", detail: "里程碑完成" },
    { at: "2026-10-03T09:55", kind: "weird-kind", detail: "未知事件" },
  ];
  const html = renderTeamAudit(events);
  // 结构与语义：一条竖轨 + 每行一枚图标，没有逐条彩色 chip。
  assert.equal((html.match(/class="team-activity-item/g) || []).length, 5);
  assert.equal((html.match(/team-activity-icon/g) || []).length, 5);
  assert.equal((html.match(/class="chip/g) || []).length, 0, "事件不再套 chip");
  assert.doesNotMatch(html, /team-event-kind/);
  // 谁 · 做了什么 · 对象，三段各就各位。
  assert.match(html, /<span class="team-activity-actor" title="操作者">exec<\/span>/);
  assert.match(html, /<span class="team-activity-verb">派活<\/span>/);
  assert.match(html, /class="team-activity-target is-openable" data-team-page-open="item:wi-impl"/);
  assert.match(html, /data-team-page-open="milestone:m-build"/);
  // 异常类才强调；普通事件不染色。
  assert.match(html, /class="team-activity-item is-emphasis" data-kind="fail"/);
  assert.doesNotMatch(html, /class="team-activity-item is-emphasis" data-kind="dispatch"/);
  // 未知 kind 不猜语义：原样显示词、图标退到 dot。
  assert.match(html, /<span class="team-activity-verb">weird-kind<\/span>/);
  // 没有对象的行不造假链接。
  const planRow = html.slice(html.indexOf('data-kind="plan"'), html.indexOf('data-kind="dispatch"'));
  assert.doesNotMatch(planRow, /team-activity-target/);
});

test("转义所有外部文本（team_id / 里程碑名 / 工作项名 / 描述都不能注入）", () => {
  const plan = {
    team_id: '<img src=x onerror="boom">',
    version: 1,
    members: [{ role: '<i>r</i>', role_session_id: "s", worktree: '<b>w</b>' }],
    milestones: [{ id: '<b>m</b>', name: '<em>n</em>', content: '<script>c</script>' }],
    work_items: [{
      id: "wi-1", milestone: "<b>m</b>", role: '<i>r</i>', name: "<u>n</u>", description: "<script>x</script>",
      goal: "<svg/>", session_id: "s", worktree: "<b>w</b>", note: "<hr>",
    }],
  };
  const html = renderTeamBoard({ plan, jobs: [] });
  assert.doesNotMatch(html, /<img/);
  assert.doesNotMatch(html, /<script|<\/script>/);
  assert.doesNotMatch(html, /<u>n<\/u>|<em>n<\/em>/);
  assert.doesNotMatch(html, /<svg\/>/, "工作项里的 <svg/> 必须转义");
  assert.match(html, /&lt;u&gt;n&lt;\/u&gt;/, "工作项名要转义");
  assert.match(html, /&lt;em&gt;n&lt;\/em&gt;/, "里程碑名要转义");
  assert.match(html, /&lt;b&gt;m&lt;\/b&gt;/, "里程碑 id 里的标签要转义");
  assert.match(html, /&lt;img src=x onerror=&quot;boom&quot;&gt;/);
  // 详情页读的是同一份外部文本，转义一条都不能少。
  const page = renderTeamPage({ plan, ref: "milestone:<b>m</b>" });
  assert.doesNotMatch(page, /<script|<\/script>|<img/);
  const item = renderTeamPage({ plan, ref: "item:wi-1" });
  assert.doesNotMatch(item, /<svg\/>|<u>n<\/u>|<hr>/);
  assert.match(item, /&lt;svg\/&gt;/);
});

// ── 详情页 ①：ref 解析 / 标题 / 分发 ────────────────────────────────

test("(g) parseTeamPageRef / teamPageRef / teamPageTitle：只有三种页，认不出来就不猜", () => {
  assert.deepEqual(parseTeamPageRef("milestone:M1"), { kind: "milestone", id: "M1", ref: "milestone:M1" });
  assert.deepEqual(parseTeamPageRef("item:WI-3"), { kind: "item", id: "WI-3", ref: "item:WI-3" });
  assert.deepEqual(parseTeamPageRef("teammate:impl"), { kind: "teammate", id: "impl", ref: "teammate:impl" });
  for (const bad of ["", "item:", ":x", "stage:s1", "item", "milestone", null, undefined]) {
    assert.equal(parseTeamPageRef(bad), null, `${String(bad)} 不是一页`);
  }
  assert.equal(parseTeamPageRef("item:x:y").id, "x:y", "id 里可以有冒号（只有第一个冒号是分隔符）");
  assert.equal(teamPageRef("item", "WI-3"), "item:WI-3");
  assert.equal(teamPageRef("milestone", "M1"), "milestone:M1");
  assert.equal(teamPageTitle({ plan: MS_PLAN, ref: "milestone:m-build" }), "m-build · 构建");
  assert.equal(teamPageTitle({ plan: MS_PLAN, ref: "item:wi-impl" }), "wi-impl · 实现");
  assert.equal(teamPageTitle({ plan: MS_PLAN, ref: "teammate:exec" }), "exec");
  assert.equal(teamPageTitle({ plan: MS_PLAN, ref: "milestone:gone" }), "gone", "取不到名字就退回 id");
  assert.match(renderTeamPage({ plan: MS_PLAN, ref: "stage:s1" }), /这一页认不出来/);
  assert.match(renderTeamPage({}), /这一页认不出来/);
});

// ── 详情页 ②：里程碑 ──────────────────────────────────────────────

test("(h) 里程碑详情页：五个页签，基本信息的字段与 Work Item 表都在", () => {
  const html = renderTeamPage({ plan: MS_PLAN, ref: "milestone:m-build" });
  assert.deepEqual(tilesOf(html), ["basic", "items", "members", "deps", "events"]);
  assert.match(html, /data-team-page="milestone:m-build"/);
  assert.match(html, /<span class="team-page-kind">里程碑<\/span>/);
  assert.match(html, /data-team-tab="items"[^>]*><span class="team-page-tab-label">Work Item<\/span><span class="team-page-tab-count">3<\/span>/);
  assert.match(html, /data-team-tab="members"[^>]*><span class="team-page-tab-label">成员<\/span><span class="team-page-tab-count">3<\/span>/);
  for (const key of ["里程碑名称", "状态", "计划进度", "依赖槽位", "屏障层号", "屏障", "判据", "工作项编号", "内容"]) {
    assert.match(html, new RegExp(`team-kv-key">${key}<`), `基本信息要读得到「${key}」`);
  }
  assert.match(html, /1\/3 已完成/);
  assert.match(html, /槽 0–3（1 格 = 1 层依赖；\*\*不是工期\*\*）/, "槽位口径要在详情页里写明");
  assert.match(html, /L0/);
  assert.match(html, /wi-req wi-impl wi-test/, "工作项编号串按拓扑序");
  // Work Item 表：ID / 名称 / 负责人 / 依赖 / 状态，ID 与名称都是下钻入口。
  assert.match(html, /<th>ID<\/th><th>名称<\/th><th>负责人<\/th><th>依赖<\/th><th>状态<\/th>/);
  assert.match(html, /data-team-page-open="item:wi-impl"[^>]*>wi-impl</);
  assert.match(html, /data-team-page-open="teammate:exec"[^>]*>exec</);
});

test("(h2) 里程碑 Work Item 页签增量整合四字段条目，不删除原表", () => {
  const plan = structuredClone(MS_PLAN);
  const impl = plan.work_items.find(item => item.id === "wi-impl");
  impl.gate = "job_interrupted";
  impl.next = "redispatch";
  impl.workspace_mode = "main";
  const html = renderTeamPage({ plan, ref: "milestone:m-build", tab: "items" });
  assert.match(html, /<table class="team-table">/, "既有 Work Item 表必须保留");
  assert.match(html, /四字段条目视图/);
  assert.match(html, /team-wi-entry[^>]*data-item="wi-impl"/);
  for (const label of ["前置依赖", "工作内容", "负责 teammate", "工作状态"]) {
    assert.match(html, new RegExp(`team-label">${label}<`), `条目必须显示 ${label}`);
  }
  assert.match(html, /wi-req · done/, "前置依赖要带依赖状态");
  assert.match(html, /改 team-board-view\.js 的渲染口径/, "工作内容要保留 description");
  assert.match(html, /看板能看见里程碑下的工作项/, "工作内容要保留 goal");
  assert.match(html, /data-team-page-open="teammate:exec"/, "负责 teammate 必须可下钻");
  assert.match(html, /gate: job_interrupted/, "work status 要解释 gate");
  assert.match(html, /live: 现场在册/, "work status 要解释 live");
  assert.match(html, /interrupted: 可重派/, "work status 要解释 interrupted");
  assert.match(renderTeamPage({ plan, ref: "item:wi-impl" }), /主工作区（已批准）/, "显式主工作区批准必须可见");
  assert.doesNotMatch(html, /\bsprint\b|story point|燃尽|预计工时/i);
});

test("(i) 里程碑详情页：依赖页签逐条列全（含状态与反向边），不画箭头", () => {
  const build = renderTeamPage({ plan: MS_PLAN, ref: "milestone:m-build" });
  assert.match(build, /无屏障：这一块不挡在任何里程碑后面/);
  assert.match(build, /data-team-page="milestone:m-build"/);
  assert.match(build, /被依赖（谁在等它）[\s\S]*?m-ship · pending/, "反向依赖带状态");
  assert.match(build, /wi-req → wi-impl/, "里程碑内的工作项依赖写成一行文字（不画成折线）");
  assert.match(build, /wi-impl → wi-test/);
  assert.doesNotMatch(build, /team-dag-edge|-arrow/);
  const ship = renderTeamPage({ plan: MS_PLAN, ref: "milestone:m-ship" });
  assert.match(ship, /屏障（这些里程碑全 done 才放行）[\s\S]*?m-build · active/, "屏障也带那头的状态");
  assert.match(ship, /判据 after[\s\S]*?accept/, "判据 after 单独一栏");
  assert.match(ship, /还没有与这块里程碑相关的审计行/, "空动态不画空壳");
});

test("(j) 里程碑详情页：动态只收与这一块相关的审计行", () => {
  const events = [
    { at: "2026-10-03T09:00:00", kind: "plan", detail: "全量" },
    { at: "2026-10-03T09:10:00", kind: "milestone", milestone: "m-build", detail: "构建开工" },
    { at: "2026-10-03T09:20:00", kind: "dispatch", work_item: "wi-impl", detail: "派活" },
    { at: "2026-10-03T09:30:00", kind: "dispatch", work_item: "wi-ship", detail: "另一块" },
  ];
  const html = renderTeamPage({ plan: MS_PLAN, ref: "milestone:m-build", events });
  assert.match(html, /构建开工/);
  assert.match(html, /派活/);
  assert.doesNotMatch(html, /另一块/);
  assert.doesNotMatch(html, /全量/, "整份计划的流水（plan，没有里程碑归属）不属于这一页：动态只收这一页自己的行");
});

// ── 详情页 ③：Work Item（被两种父页复用的那一页）─────────────────────

test("(k) Work Item 详情页：五个页签，字段带下钻链接与两种标记", () => {
  const html = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl" });
  assert.deepEqual(tilesOf(html), ["basic", "deps", "session", "jobs", "events"]);
  assert.match(html, /data-team-page="item:wi-impl"/);
  assert.match(html, /<span class="team-page-kind">Work Item<\/span>/);
  assert.match(html, /可重派/, "interrupted 要显形（可重派）");
  assert.match(html, /现场在/, "live 要显形");
  const basic = html.slice(html.indexOf('data-team-panel="basic"'), html.indexOf('data-team-panel="deps"'));
  assert.match(basic, /data-team-page-open="milestone:m-build"/);
  assert.match(basic, /data-team-page-open="teammate:exec"/);
  assert.match(basic, /槽 1（1 格 = 1 层依赖；\*\*不是工期\*\*）/);
  assert.match(basic, /s-v-model-exec-wi-wi-impl/);
  assert.match(basic, /看板能看见里程碑下的工作项/, "达成目标");
  assert.match(basic, /改 team-board-view.js 的渲染口径/, "描述");
  assert.match(basic, /实现：跑完，等 leader 评估/, "结论");
});

test("(l) Work Item 详情页：依赖页签把三条判据分开写（缺失 / 跨里程碑 / 被卡住）", () => {
  const plan = {
    milestones: [{ id: "m1" }, { id: "m2", depends_on: ["m1"] }],
    work_items: [
      { id: "a", milestone: "m1", status: "running" },
      { id: "b", milestone: "m2", status: "pending", depends_on: ["a"], name: "跨里程碑" },
      { id: "c", milestone: "m2", status: "pending", depends_on: ["nope"], name: "写错 id" },
      { id: "d", milestone: "m2", status: "pending", name: "被等的人" },
      { id: "e", milestone: "m2", status: "pending", depends_on: ["d"], name: "等人的人" },
    ],
  };
  const cross = renderTeamPage({ plan, ref: "item:b" });
  assert.match(cross, /a · running · 跨里程碑/, "跨里程碑是「存在但在别的块里」，不是「缺失」");
  assert.doesNotMatch(cross, /依赖缺失/);
  assert.match(cross, /跨里程碑依赖：a（编排口径只允许同里程碑内/, "两句话都摆出来");
  assert.match(cross, /前置还没验收通过/, "被卡住也要说");
  const missing = renderTeamPage({ plan, ref: "item:c" });
  assert.match(missing, /依赖缺失：nope/);
  assert.doesNotMatch(missing, /跨里程碑依赖：/);
  const waited = renderTeamPage({ plan, ref: "item:d" });
  assert.match(waited, /被依赖（谁在等它）[\s\S]*?e · pending/, "反向依赖读得到");
  assert.match(waited, /无依赖：可以立刻派/);
});

test("(m) Work Item 详情页：执行会话页签复用主会话面板（加载 / 就绪 / 缺路由）", () => {
  const none = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-test" });
  assert.match(none, /这件事还没有自己的会话（未派发 \/ 已销项）/);
  const agentRef = {
    kind: "teammate", session_id: "s-v-model-exec-wi-wi-impl", main_session_id: "s-main",
    team_id: "v-model", role: "exec", work_item_id: "wi-impl",
  };
  const loading = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl", tab: "session", agentRef, agentLoading: true });
  assert.match(loading, /conversation-switch-loading/);
  const live = renderTeamPage({
    plan: MS_PLAN, ref: "item:wi-impl", tab: "session", agentRef,
    agentConversation: {
      status: "live", recovery: "live", total: 2,
      records: [
        { id: "u1", kind: "user", role: "user", content: "开始" },
        { id: "a1", kind: "assistant", role: "assistant", content: "好" },
      ],
    },
  });
  assert.match(live, /class="conversation agent-conversation-stream"/);
  assert.match(live, /class="composer agent-conversation-composer"/);
  assert.match(live, />好</);
  const missing = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl", tab: "session" });
  assert.match(missing, /缺少会话路由引用/);
});

test("(n) Work Item 详情页：作业与回执行只收属于这件事的（作业行 / 尾插回执）", () => {
  const jobs = [
    { handle: "a7", state: "running", node: "wi-impl", bytes: 2048, exit_code: 0, role: "exec" },
    { handle: "a9", state: "done", node: "wi-ship", bytes: 10, exit_code: 0 },
  ];
  const html = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl", jobs });
  assert.match(html, /<th>句柄<\/th><th>状态<\/th><th>字节<\/th><th>退出码<\/th><th>归属<\/th>/);
  assert.match(html, /<code class="team-dag-id">a7<\/code>/);
  assert.match(html, /2048 B/);
  assert.doesNotMatch(html, />a9</, "别的节点的作业行不许串进来");
  assert.match(html, /尾插回执[\s\S]*?\[wi-impl\] 实现：跑完，等待 leader 评估/);
  const bare = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-ship" });
  assert.match(bare, /wi-ship 名下没有作业行/, "没有作业行就直说，不画空表");
});

test("(o) Work Item 详情页被两种父页复用**同一个渲染件**：面板逐字节相同，只有返回键不同", () => {
  const fromMilestone = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl", parent: { ref: "milestone:m-build", label: "m-build · 构建" } });
  const fromTeammate = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl", parent: { ref: "teammate:exec", label: "exec" } });
  const bare = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl" });
  assert.equal(panelsOf(fromMilestone), panelsOf(fromTeammate), "两种父页进来的是同一页");
  assert.equal(panelsOf(fromTeammate), panelsOf(bare));
  assert.match(fromMilestone, /data-team-page-back="milestone:m-build"[^>]*>← m-build · 构建</);
  assert.match(fromTeammate, /data-team-page-back="teammate:exec"[^>]*>← exec</);
  assert.doesNotMatch(bare, /data-team-page-back/, "没有上一层就不画返回键（不画一个点了没用的键）");
  assert.match(bare, /class="team-page-root"[^>]*>团队看板</);
  // 直接调三个子渲染件与走分发得到的是同一份（分层不是第二份实现）。
  assert.equal(renderWorkItemDetail({ plan: MS_PLAN, spec: { kind: "item", id: "wi-impl", ref: "item:wi-impl" } }), bare);
  assert.equal(renderMilestoneDetail({ plan: MS_PLAN, spec: { kind: "milestone", id: "m-build", ref: "milestone:m-build" } }),
    renderTeamPage({ plan: MS_PLAN, ref: "milestone:m-build" }));
  assert.equal(renderTeammateDetail({ plan: MS_PLAN, spec: { kind: "teammate", id: "exec", ref: "teammate:exec" } }),
    renderTeamPage({ plan: MS_PLAN, ref: "teammate:exec" }));
});

test("(o2) 子页上栏统一：三页共用同一套抬头 + 切换行（类种 / 标题 / chips / 返回 / 页签）", () => {
  // 口径（2026-10-08）：子页的上栏只有**一种形状**，三种页逐字同形 ——
  //   抬头两行：类种 chip + 标题（等宽 id · 名字）／状态与标记 chips；
  //   切换行一行：返回（长了截断）+ 页签（横向滚动、不换行）。
  // 统一之前三页各拼一串（teammate 页连标题元素都没有），"标题在哪、状态在哪"每换一页都要重找。
  const pages = [
    renderTeamPage({ plan: MS_PLAN, ref: "milestone:m-build", parent: { ref: "teammate:exec", label: "exec" } }),
    renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl", parent: { ref: "milestone:m-build", label: "m-build · 构建" } }),
    renderTeamPage({ plan: MS_PLAN, ref: "teammate:exec" }),
  ];
  for (const html of pages) {
    assert.equal((html.match(/class="team-page-top"/g) || []).length, 1, "上栏只有一处");
    assert.equal((html.match(/class="team-page-head-line"/g) || []).length, 1);
    assert.equal((html.match(/class="team-page-head-chips"/g) || []).length, 1);
    assert.equal((html.match(/role="tablist"/g) || []).length, 1, "切换行只有一处");
    // 顺序固定：抬头标题行 → 抬头 chips 行 → 切换行 → 页签 → 面板。
    const marks = ["team-page-head-line", "team-page-head-chips", "team-page-bar", "team-page-tabs", "team-page-panels"].map(mark => html.indexOf(mark));
    assert.deepEqual(marks.slice().sort((a, b) => a - b), marks, "上栏各段的先后顺序三页一致");
    assert.match(html, /team-page-head-chips"><span class="team-status/, "状态 chip 永远是 chips 行第一枚");
    assert.equal((html.match(/<h3 class="team-page-name">/g) || []).length, 1, "标题只有一个");
    assert.equal((html.match(/<h2>/g) || []).length, 0, "上栏不写第二份标题（弹窗头只写「团队详情」）");
  }
  // 返回键是同一枚控件（同一个类、同一个钩子），只有标签不同；没有上一层就画「团队看板」。
  assert.match(pages[0], /class="team-page-back is-openable" data-team-page-back="teammate:exec"[^>]*>← exec</);
  assert.match(pages[1], /class="team-page-back is-openable" data-team-page-back="milestone:m-build"[^>]*>← m-build · 构建</);
  assert.match(pages[2], /class="team-page-root"/);
  // 页签是同一个写法：标签一定包在 .team-page-tab-label 里，计数一定走 .team-page-tab-count。
  for (const html of pages) {
    const tabs = (html.match(/class="team-page-tab(?: is-active)?"/g) || []).length;
    assert.equal((html.match(/class="team-page-tab-label"/g) || []).length, tabs, "每一枚页签都有标签元素");
    assert.doesNotMatch(html, /data-team-tab="[^"]*"[^>]*>\s*[^<]*\(\d+\)/, "计数不再拼进标签文本");
  }
  // CSS 也只此一份：上栏钉住、页签横向滚动、返回可截断。
  assert.match(TEAM_BOARD_CSS, /\.team-page-top\s*\{[^}]*position:\s*sticky/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-tabs\s*\{[^}]*overflow-x:\s*auto/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-back\s*\{[^}]*text-overflow:\s*ellipsis/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-tab-count\s*\{/);
  // app.js 的弹窗头只写「团队详情」，标题归页自己的抬头（之前两处都写 = 同一句话出现两遍）。
  assert.match(APP, /const title = '<span class="eyebrow">团队详情<\/span>'/);
  assert.doesNotMatch(APP, /eyebrow">团队详情<\/span><h2>/);
});

test("(p) 页签：tab 原样带回（刷新不把用户拽回第一页），认不出来的 tab 退回第一页", () => {
  const deps = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl", tab: "deps" });
  assert.match(deps, /data-team-tab="deps"[^>]*is-active|is-active"[^>]*data-team-tab="deps"/);
  assert.match(deps, /<section class="team-page-panel is-active" data-team-panel="deps"/);
  assert.doesNotMatch(deps, /<section class="team-page-panel is-active" data-team-panel="basic"/);
  assert.equal((deps.match(/is-active/g) || []).length, 2, "只有一个页签 + 一块面板是 active");
  const weird = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl", tab: "nope" });
  assert.match(weird, /<section class="team-page-panel is-active" data-team-panel="basic"/);
  // 面板全部渲染出来（切页签只加类，不重算）——所以每块面板的内容在任何 tab 下都在。
  for (const tab of ["basic", "deps", "session", "jobs", "events"]) {
    assert.match(deps, new RegExp(`data-team-panel="${tab}"`));
  }
});

// ── 详情页 ④：teammate（含插件装配）──────────────────────────────

test("(q) teammate 详情页：六个页签，保留原有能力并整合会话与 Limit/权限", () => {
  const html = renderTeamPage({ plan: MS_PLAN, ref: "teammate:exec" });
  assert.deepEqual(tilesOf(html), ["basic", "items", "session", "assembly", "limits", "events"]);
  assert.match(html, /data-team-page="teammate:exec"/);
  assert.match(html, /<span class="team-page-kind">teammate<\/span>/);
  assert.match(html, /data-team-tab="items"[^>]*><span class="team-page-tab-label">负责的 Work Item<\/span><span class="team-page-tab-count">2<\/span>/);
  for (const key of ["角色", "状态", "权责", "工作区", "长期角色会话", "当前 WorkItem", "所属里程碑", "当前 WorkItem 会话", "当前 WorkItem 状态", "负责"]) {
    assert.match(html, new RegExp(`team-kv-key">${key}<`), `基本信息要读得到「${key}」`);
  }
  assert.match(html, /s-v-model-exec/, "长期角色会话号照写（那是员工的历史会话，与「此刻那件事」是两码事）");
  assert.match(html, /s-v-model-exec-wi-wi-impl/, "此刻那件事的会话");
  // 负责的 Work Item 表带「所属里程碑」一列，每一行都是同一个 Work Item 详情页的入口。
  assert.match(html, /<th>ID<\/th><th>名称<\/th><th>所属里程碑<\/th><th>依赖<\/th><th>状态<\/th>/);
  assert.match(html, /data-team-page-open="item:wi-impl"/);
  assert.match(html, /data-team-page-open="item:wi-ship"/);
  assert.match(html, /data-team-page-open="milestone:m-ship"/);
  assert.match(html, /data-team-role-open="exec" data-team-role-session="s-v-model-exec-wi-wi-impl"/, "「当前会话」是同一个入口");
  const noSession = renderTeamPage({ plan: MS_PLAN, ref: "teammate:pm" });
  assert.doesNotMatch(noSession, /data-team-role-open/, "没有自己的会话就不挂入口");
  assert.match(noSession, /pm 这一位此刻没有自己的会话/);
  assert.match(renderTeamPage({ plan: MS_PLAN, ref: "teammate:nobody" }), /不在编/);
});

test("(r) teammate 详情页：装配页签 = 同一个 renderMemberAssembly + teammate 级口径", () => {
  const plan = {
    members: [{
      role: "exec", status: "running", tools_policy: "readwrite", worktree: "seelex/exec",
      plugins: ["impeccable"],
      assembly: { mode: "replace", plugin_count: 1, skill_count: 2, skill_catalog_runes: 900, skill_catalog_tokens_est: 300, plugin_face_tools: 4, total_tools: 12 },
    }],
    milestones: [{ id: "m" }],
    work_items: [
      { id: "wi-1", milestone: "m", role: "exec", name: "实现", status: "running" },
      { id: "wi-2", milestone: "m", role: "exec", name: "另一件", status: "pending" },
    ],
  };
  const html = renderTeamPage({ plan, ref: "teammate:exec", jobs: [{ handle: "a1", state: "running", node: "wi-1", bytes: 5, exit_code: 0 }] });
  assert.match(html, /data-assembly-mode="replace"/);
  assert.match(html, /<span class="chip team-assembly-plugin" title="impeccable">impeccable<\/span>/);
  assert.match(html, /技能 2 \/ 目录 900B · ≈300 tok \/ 工具面 4\/12/);
  assert.match(html, /teammate 级 · 对这位每个工作项会话都生效/);
  assert.match(html, /装配是 <b>teammate 级<\/b>/);
  // 名下每一件有作业行的都列出来（装配对哪些会话生效 = 这一串工作项）。
  assert.match(html, /wi-1 · 实现[\s\S]*?<code class="team-dag-id">a1<\/code>/);
  assert.doesNotMatch(html, /wi-2 · 另一件/, "没有作业行的工作项不画空表");
});

test("(r2) teammate 详情整合 prompt / 插件能力 / limit / 权限，并复用 WorkItemExecution 组件", () => {
  const execution = {
    work_item: { id: "wi-impl", name: "实现", role: "exec", milestone: "m-build", session_id: "s-v-model-exec-wi-wi-impl", status: "running" },
    progress: {
      kind: "teammate", node_id: "exec-wi-impl", session_id: "s-v-model-exec-wi-wi-impl",
      goal: "实现", status: "running", in_flight: true, summary: "正在实现",
      stages: [{ stage: "running", preview: "已读取文件" }],
    },
    session: {
      session_id: "s-v-model-exec-wi-wi-impl", recovery: "live", status: "running",
      offset: 0, limit: 40, total: 8, has_more: false, truncated: true,
      records: [
        { kind: "system", role: "system", content: "base" },
        { kind: "user", role: "user", content: "实现" },
        { kind: "assistant", role: "assistant", content: "开始" },
        { kind: "reasoning", role: "assistant", reasoning_content: "分析" },
        { kind: "tool_call", role: "assistant", tool_name: "read_file", tool_call_id: "c1", content: "{\"path\":\"x\"}" },
        { kind: "tool_result", role: "tool", tool_name: "read_file", tool_call_id: "c1", content: "ok", status: "success" },
        { kind: "stage", content: "running", reasoning: "已读取文件" },
        { kind: "recovery_note", role: "system", content: "恢复说明" },
      ],
    },
  };
  const inspection = {
    team_id: "v-model", role: "exec", role_session_id: "s-v-model-exec",
    current_work_item: execution.work_item,
    base_system_prompt: "BASE_ROLE_PROMPT", effective_system_prompt: "EFFECTIVE_ROLE_PROMPT",
    plugins: [{
      name: "docs", description: "文档能力", include: ["read_*"], exclude: ["write_*"],
      tools: ["read_file"], skills: [{ name: "docs-guide", description: "guide" }],
      mcp_servers: [{ name: "safe-mcp", transport: "stdio" }], source: "builtin",
      command: "SECRET_COMMAND", env: "SECRET_ENV", url: "https://secret.example", prompt: "SECRET_PROMPT",
    }],
    limits: { max_jobs: 6, max_turns_configured: 9, max_turns_effective: 9, max_plugins_per_member: 3 },
    permissions: {
      tools_policy: "readwrite", groups: { ro: 4, rw: 6 },
      grants: [
        { group: "ro", bits: 4, abilities: ["r"], explicit: true },
        { group: "rw", bits: 6, abilities: ["r", "w"], explicit: true },
      ],
      effective_tools: ["read_file"],
    },
    current_execution: execution,
  };
  const html = renderTeamPage({ plan: MS_PLAN, ref: "teammate:exec", inspection, tab: "limits" });
  assert.match(html, /BASE_ROLE_PROMPT/);
  assert.match(html, /EFFECTIVE_ROLE_PROMPT/);
  assert.match(html, /插件能力（安全投影）/);
  assert.match(html, /safe-mcp · stdio/);
  assert.match(html, /configured max_turns[\s\S]*?9/);
  assert.match(html, /effective max_turns[\s\S]*?9/);
  assert.match(html, /max_jobs[\s\S]*?6/);
  assert.match(html, /<td>rw<\/td>[\s\S]*?<td>6<\/td>[\s\S]*?<td>r \/ w<\/td>/);
  assert.match(html, /plugin ∩ permission[\s\S]*?read_file/);
  assert.match(html, /插件面与权限面的交集/);
  for (const secret of ["SECRET_COMMAND", "SECRET_ENV", "https://secret.example", "SECRET_PROMPT"]) {
    assert.doesNotMatch(html, new RegExp(secret), "插件能力不得泄漏 command/env/url/prompt");
  }
  const agentRef = {
    kind: "teammate", session_id: "s-v-model-exec-wi-wi-impl", main_session_id: "s-main",
    team_id: "v-model", role: "exec", work_item_id: "wi-impl",
  };
  const itemHTML = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl", execution, agentRef, agentConversation: execution.session, tab: "session" });
  const teammateSession = renderTeamPage({ plan: MS_PLAN, ref: "teammate:exec", inspection, agentRef, agentConversation: execution.session, tab: "session" });
  assert.match(itemHTML, /data-execution-item="wi-impl"/);
  assert.match(teammateSession, /data-execution-item="wi-impl"/);
  for (const htmlPart of [itemHTML, teammateSession]) {
    assert.match(htmlPart, /class="conversation agent-conversation-stream"/, "复用主会话对话区");
    assert.match(htmlPart, /class="composer agent-conversation-composer"/, "复用主会话输入框模板");
    assert.match(htmlPart, /实现/);
    assert.match(htmlPart, /开始/);
    assert.match(htmlPart, /read_file/);
    assert.match(htmlPart, /恢复说明/);
    assert.match(htmlPart, /data-agent-session-id="s-v-model-exec-wi-wi-impl"/);
    assert.doesNotMatch(htmlPart, /完整执行记录/, "不再保留第二份执行记录 UI");
  }
  assert.match(itemHTML, /已裁剪/);
  const loadingHTML = renderTeamPage({ plan: MS_PLAN, ref: "item:wi-impl", execution, agentRef, tab: "session" });
  assert.match(loadingHTML, /conversation-switch-loading/, "加载时复用主会话骨架");
});

// ── 任务条：不透明 / 进度层 / 文字层（本次改造的核心验收项）────────────────────

test("任务条恒为不透明：opacity 不表达工作项状态（locked 降透明是唯一显式例外）", () => {
  const html = renderTeamGantt(MS_PLAN);
  // 五态的状态色仍然只有一处判据（--row-line），样式里不许再出现第二套状态色算术。
  for (const eff of ["done", "running", "review", "failed", "pending"]) {
    assert.ok(
      TEAM_BOARD_CSS.includes(`.team-board [data-eff="${eff}"] { --row-line: var(--status-`),
      `${eff} 的状态色必须仍只由 --row-line 一处映射`,
    );
  }
  // M6：彻底禁止任何 opacity < 1 作用于任务条/汇总条（locked 改用实色 --wi-fill-locked + 虚线轮廓）。
  const opacityDecls = [...TEAM_BOARD_CSS.matchAll(/opacity:\s*([^;}]+)/g)].map((match) => match[1].trim());
  assert.deepEqual(opacityDecls, ["1", "1"], "bar / summary 恒 1，不再有任何 opacity < 1");
  assert.doesNotMatch(TEAM_BOARD_CSS, /opacity:\s*\.55/);
  assert.equal(/\.team-gantt-bar-fill\s*\{/.test(TEAM_BOARD_CSS), false, "上一版那条 opacity: .1 的恒宽填充层已删除");
  assert.equal(html.includes("team-gantt-bar-label"), true, "M6：条内必须渲染 .team-gantt-bar-label 白色状态文案");
});

test("itemProgress：只有 done/pending 是真实分数，其余状态不编造百分比（真实分数留在 tooltip）", () => {
  assert.deepEqual(itemProgress({ status: "done" }), { kind: "exact", value: 1 });
  assert.deepEqual(itemProgress({ status: "pending" }), { kind: "exact", value: 0 });
  assert.deepEqual(itemProgress({ status: "" }), { kind: "exact", value: 0 }, "空状态读成 pending");
  for (const status of ["running", "review", "failed", "killed"]) {
    assert.deepEqual(itemProgress({ status }), { kind: "none", value: 0 }, `${status} 没有进度事实`);
  }
  const html = renderTeamGantt(MS_PLAN);
  // 条内零文字（2026-11-07 口径）：进度层 / 百分数节点都不再渲染——done 实心、pending 虚线
  // 已表达两个端点，running/review/failed 本来就没有进度事实（纪律不变，去向改为 tooltip）。
  assert.doesNotMatch(html, /team-gantt-bar-progress|team-gantt-bar-percent|data-progress=/);
  // 真实分数仍在悬停全文里：done=100%、pending=0%。
  assert.match(html, /title="wi-req · 需求澄清 · 已完成 · 100% · @pm · 依赖槽 0"/);
  assert.match(html, /title="wi-test · 用例跟进 · 待开始 · 0% · @test_case · 依赖槽 2"/);
});

test("条内零文字零图标：状态全由描边/填充/虚实表达，行尾图标替状态词", () => {
  // 条体形状由状态描边给出；五个状态同一几何。
  assert.ok(TEAM_BOARD_CSS.includes("height: 16px"), "五个状态同一几何高度");
  assert.ok(TEAM_BOARD_CSS.includes("border-radius: var(--r-sm)"), "任务条圆角走 token（4–6px 档）");
  assert.ok(TEAM_BOARD_CSS.includes(".team-gantt-summary-progress { position: absolute; inset: 0 auto 0 0; width: calc(var(--progress, 0) * 100%)"));
  assert.ok(TEAM_BOARD_CSS.includes("font-size: var(--text-xs)"), "小字字号走 token");
  // 整个看板 CSS 里不再有裸像素字号：四档自造小字（9 / 9.5 / 10 / 10.5px）已收口到 token。
  assert.equal(/font-size:\s*[0-9.]+px/.test(TEAM_BOARD_CSS), false, "看板 CSS 不许再写裸像素字号");
  // 行尾状态图标语义不降级（role=img + aria-label + title）。
  const html = renderTeamGantt(MS_PLAN);
  assert.match(html, /class="team-gantt-item-state" data-eff="(done|pending|running|review|failed)"/);
});

test("没有归属的行不画头像：身份通道在无主体时退场，条上也不再有身份变量", () => {
  const html = renderTeamGantt({
    milestones: [{ id: "m", name: "M" }],
    work_items: [{ id: "u1", milestone: "m", name: "还没人接活", status: "pending" }],
  });
  const labelStart = html.indexOf('data-item="u1"');
  const label = html.slice(html.lastIndexOf("<div", labelStart), html.indexOf('<div class="team-gantt-item-plot', labelStart));
  assert.doesNotMatch(label, /identicon/, "未指派的工作项没有头像");
  assert.doesNotMatch(html, /data-item="u1"[^>]*--team-dag-role-color/, "条上不再承载身份变量（未指派不许落到某个身份色槽）");
  // 有归属时行首是身份头像。
  const owned = renderTeamGantt({
    milestones: [{ id: "m", name: "M" }],
    work_items: [{ id: "u2", milestone: "m", role: "backend", name: "有主", status: "pending" }],
  });
  assert.match(owned, /data-identicon="agent:backend"/, "有归属就有头像");
});

test("任务条带悬停全文：编号 / 名字 / 状态 / 归属 / 位置都在 title 里", () => {
  const html = renderTeamGantt(MS_PLAN);
  const bar = html.match(/<span class="team-gantt-bar" data-eff="[^"]+" data-item="wi-impl"[^>]*title="([^"]*)"/);
  assert.ok(bar, "任务条必须有 title");
  assert.match(bar[1], /wi-impl/);
  assert.match(bar[1], /@exec/);
  assert.match(bar[1], /依赖槽/);
});

// ── 样式与接线 ───────────────────────────────────────────────────

test("(s) TEAM_BOARD_CSS：定值滚动上限 + 刻度尺 sticky + 窄栏容器查询 + 可调整详情页", () => {
  assert.match(TEAM_BOARD_CSS, /\.team-gantt-scroll\s*\{[^}]*max-height:\s*380px/);
  assert.match(TEAM_BOARD_CSS, /\.team-gantt-ruler\s*\{[^}]*position:\s*sticky/);
  assert.match(TEAM_BOARD_CSS, /\.team-board\s*\{[^}]*container-type:\s*inline-size/);
  assert.match(TEAM_BOARD_CSS, /@container \(max-width:\s*520px\)/);
  assert.match(TEAM_BOARD_CSS, /@container \(max-width:\s*520px\)\s*\{[\s\S]*?--team-gantt-label-w:\s*188px/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-card\s*\{[^}]*width:\s*min\(1120px,\s*calc\(100vw - 48px\)\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-card\s*\{[^}]*height:\s*min\(86dvh,\s*900px\)/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-panel\s*\{\s*display:\s*none/);
  assert.match(TEAM_BOARD_CSS, /\.team-page-panel\.is-active\s*\{\s*display:\s*block/);
  const maxHeightLine = TEAM_BOARD_CSS.split("\n").filter(line => /\.team-gantt-scroll.*max-height/.test(line));
  assert.ok(maxHeightLine.length > 0);
  for (const line of maxHeightLine) assert.doesNotMatch(line, /vh/, "滚动上限是定值 px，不跟 vh");
});

test("(t) 几何只有一份：CSS 定义甘特尺寸，渲染件只写槽位比例、不写像素", () => {
  const code = SRC.slice(0, SRC.indexOf("export const TEAM_BOARD_CSS"));
  for (const name of ["--team-gantt-label-w"]) {
    assert.match(TEAM_BOARD_CSS, new RegExp(`${name}:\\s*\\d+px`), `CSS 必须定义 ${name}`);
    assert.equal(code.includes(`${name}:`), false, `渲染件不得复写 ${name}（第二份数字 = 改一处漏一处）`);
  }
  assert.equal(code.includes("X_VARS"), false, "上一版的 x 系数表随边一起退场");
  assert.equal(code.includes("calc("), false, "渲染件里不再有任何几何算式（只有槽位比例变量）");
});

test("(u) TEAM_BOARD_CSS 一个自造色值都不许有：身份色走 styles.css 的 --role-*，深色走 token 映射", () => {
  const offenders = TEAM_BOARD_CSS.split("\n").filter(line => /#[0-9a-fA-F]{3,8}\b/.test(line));
  assert.deepEqual(offenders, [], "看板 CSS 不许再出现 hex（上一版是 22 个自造色，浅深各一套）");
  const styles = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  for (let slot = 0; slot < 6; slot += 1) {
    const token = `--role-${slot}:`;
    assert.equal(styles.split(token).length - 1, 2, `${token} 必须恰好在浅色 :root 与深色基座各定义一次`);
  }
  assert.equal(TEAM_BOARD_CSS.includes("--team-dag-ms-tone"), false, "里程碑私有淡色整条退场");
  // 深色不写第二套色值：唯一允许的 [data-theme="dark"] 块只能调**混色比例**
  // （--bar-progress 的百分比），因为深色基座里的状态色更亮，白字的上限更低；
  // 一旦有人在这里写 hex / rgb() / 新状态色，就是又长回了第二套色板。
  const darkBlocks = [...TEAM_BOARD_CSS.matchAll(/\[data-theme="dark"\][^{]*\{([^}]*)\}/g)].map((m) => m[1]);
  assert.deepEqual(darkBlocks.length, 1, "看板只允许一处深色覆盖");
  assert.match(darkBlocks[0], /--bar-progress:\s*color-mix\(in srgb, var\(--row-line[^)]*\)[^;]*\);/, "深色只调填充比例");
  assert.doesNotMatch(darkBlocks[0], /#[0-9a-fA-F]{3,8}|rgba?\(|--status-/, "深色覆盖里不许出现色值或新状态色");
});

test("(v) styles.css 里没有第二份看板 CSS（唯一来源是 TEAM_BOARD_CSS）", () => {
  for (const token of ["team-dag-", "team-board-head", "team-member-assembly", "team-page-card", "team-stage {"]) {
    assert.equal(STYLES.includes(token), false, `styles.css 不得出现 ${token}（两份口径 = 改一处漏一处）`);
  }
  assert.match(TEAM_BOARD_CSS, /\.team-page-card\s*\{/);
  assert.match(TEAM_BOARD_CSS, /\.team-gantt-bar\s*\{/);
});

test("(v2) TEAM_BOARD_CSS 自身结构完整：模板没有被反引号提前截断、花括号配平", () => {
  // 现场（2026-10-08）：CSS 注释里写 `` `b→a` `` 这种行内代码，第一个反引号就把模板字符串
  // 截断了——`node --check` 因为后面那个反引号又开了一个新模板而**照样通过**，只有浏览器
  // 加载时才炸（Unexpected identifier 'b'）。所以这条守卫看的是**值本身的结构**：
  // 被截断的值不会以 `}` 收尾，花括号也不配平。
  const css = TEAM_BOARD_CSS.trim();
  assert.ok(css.startsWith("/*"), "CSS 必须以注释开头（被截断的值不会）");
  assert.ok(css.endsWith("}"), "CSS 必须以规则收尾：模板被提前截断时结尾是一段注释或半句中文");
  const opens = (css.match(/\{/g) || []).length;
  const closes = (css.match(/\}/g) || []).length;
  assert.equal(opens, closes, `花括号必须配平（{ ${opens} 个 / } ${closes} 个）`);
  assert.equal(css.includes("*/"), true);
});

test("(w) 接线：三个入口都有钩子，且 app.js 真的挂上了监听", () => {
  // 渲染件写钩子。
  assert.match(SRC, /data-team-ms-open=/);
  assert.match(SRC, /data-team-member-open=/);
  assert.match(SRC, /data-team-page-open=/);
  assert.match(SRC, /data-team-tab=/);
  assert.match(SRC, /data-team-page-back=/);
  assert.match(SRC, /is-openable/);
  // 详情弹窗绑监听（写在渲染件上却不绑 = 点不动的按钮，比没有入口更坏）。
  // 旧看板宿主 #team-board-view 的入口委托随工作台面板在 R9 删除；看板的渲染与
  // 入口钩子由 page-workbench.js 承接，详情页自己的四个钩子仍由 app.js 处理。
  for (const hook of ["data-team-page-open", "data-team-tab", "data-team-page-back", "data-team-role-open"]) {
    assert.ok(APP.includes(hook), `app.js 必须处理 ${hook}`);
  }
  assert.match(PAGE, /renderTeamBoard\(/, "看板渲染必须迁到工作台页");
  assert.match(PAGE, /from "\.\/team-board-view\.js"/, "工作台页必须引看板渲染件");
  assert.equal(APP.includes('elements["team-board-view"]'), false, "旧看板宿主引用必须删除");
  assert.equal(APP.includes("bindTeamBoardActions"), false, "旧看板入口委托必须删除");
  assert.match(APP, /elements\["team-page-view"\]\?\.addEventListener/);
  assert.match(APP, /renderTeamPage\(/);
  assert.match(APP, /openRoleSessionDetail\(openRole\.dataset\.teamRoleOpen/, "会话入口复用同一个 openRoleSessionDetail");
  assert.match(APP, /currentTeamBoardInput = input/, "详情页读的是同一份只读投影");
  // R9 第四步：团队详情从弹窗改成右栏详情子页——关闭走 closePage（不再有遮罩可点），
  // 壳仍是同一套（同一个 renderTeamPage 画进同一个 #team-page-view）。
  assert.match(APP, /function closeTeamPage\(\)[\s\S]{0,400}?rightPages\.closePage\(teamPagePageId\(top\)\)/, "关页走页面控制器");
  assert.match(APP, /elements\["team-page-close"\]\?\.addEventListener\("click", closeTeamPage\)/, "✕ 关闭仍必须挂上");
  assert.match(APP, /"team-page", "team-page-close", "team-page-title", "team-page-view"/, "详情页的 id 必须登记进 elements");
  for (const id of ["team-page", "team-page-close", "team-page-title", "team-page-view"]) {
    assert.ok(INDEX.includes(`id="${id}"`), `index.html 缺少详情页挂载点 ${id}`);
  }
  assert.match(INDEX, /id="team-page" class="right-detail-source hidden"/, "详情页源节点由 openDetailPage 搬进页面宿主");
});

test("(w2) 工作项行可点：整行（左列编号 + 右列格子）都是热区，走详情页同一条下钻钩子", () => {
  const html = renderTeamGantt(MS_PLAN);
  assert.match(html, /<button type="button" class="team-dag-wi-open is-openable" data-team-page-open="item:wi-req"/, "编号可点");
  assert.match(html, /<div class="team-gantt-item-plot is-openable" data-item="wi-req" data-slot="0" data-team-page-open="item:wi-req"/, "右侧甘特条可点");
  assert.equal((html.match(/is-openable/g) || []).length, 10, "两块抬头 + 四行两处热区");
  // 「该开哪一页」只有 parseTeamPageRef 一处判据：看板行与详情页里的下钻链走同一个钩子、同一个函数。
  assert.match(SRC, /data-team-page-open="\$\{escapeHtml\(teamPageRef\("item", id\)\)\}"/);
  assert.match(APP, /\[data-team-page-open\]/);
  assert.match(APP, /parseTeamPageRef\(open\.dataset\.teamPageOpen\)/);
});

// ── ⑧ 装配契约（2026-10-05 冻结）：声明面 chips + 生效读数 + 黄牌 / 失灵 ──────────
//
// 装配从侧边栏那一行搬到 **teammate 详情页**的「插件装配」页签。断言一条不删：契约没变，
// 变的只是它显示在哪儿。

function assemblyPage(member, jobs = []) {
  return renderTeamPage({
    plan: { members: [{ role: "exec", ...member }], milestones: [{ id: "m" }], work_items: [{ id: "wi-1", milestone: "m", role: "exec", name: "实现", status: "running" }] },
    ref: "teammate:exec",
    jobs,
  });
}

test("⑤ replace 装配：每个插件一枚 chip + 技能/目录/token/工具面一行读数 + teammate 级文案", () => {
  const html = assemblyPage({
    plugins: ["impeccable", "board-kit"],
    assembly: {
      mode: "replace", plugin_count: 2,
      skill_count: 3, skill_catalog_runes: 1200, skill_catalog_tokens_est: 400,
      plugin_face_tools: 5, total_tools: 12,
    },
  });
  assert.match(html, /data-assembly-mode="replace"/);
  assert.match(html, /<span class="chip team-assembly-plugin" title="impeccable">impeccable<\/span>/);
  assert.match(html, /<span class="chip team-assembly-plugin" title="board-kit">board-kit<\/span>/);
  assert.match(html, /技能 3 \/ 目录 1200B · ≈400 tok \/ 工具面 5\/12/);
  // 窄栏会被省略号吃掉（审查 Hypothesis）：title 里放同一句话的全文，悬停可读全。
  assert.match(html, /title="技能 3 \/ 目录 1200B · ≈400 tok \/ 工具面 5\/12（生效读数：插件面工具数是上界/);
  assert.match(html, /teammate 级 · 对这位每个工作项会话都生效/);
});

test("⑤ inherit-host：显式写「继承宿主」，不靠字段缺失暗示，也不给读数行", () => {
  const html = assemblyPage({ plugins: [], assembly: { mode: "inherit-host" } });
  assert.match(html, /data-assembly-mode="inherit-host"/);
  assert.match(html, /team-assembly-inherit[^>]*>继承宿主</);
  assert.doesNotMatch(html, /技能 \d+ \/ 目录/, "继承宿主没有目录段读数");
  assert.doesNotMatch(html, /team-assembly-plugin/, "空集不装插件：没有声明 chips");
});

// 2026-10-05 审查 P0 修正：`dto/teamwork_board.go` 的 Assembly 注释写的是
// "Assembly 为 nil 表示**桥这一侧给不出读数**（未装配插件域 / 成员行不在读数里）：
//  前端据此**不显示装配格**，而不是把缺失读成'0 个工具、0 份技能'"。
// 所以"缺失"既不许写成「按不覆盖处理」（那是把缺失当读数），也不许写成「继承宿主」
// （那是替后端断言前端无从知道的语义——"空集 = 不覆盖"只能由 mode=inherit-host 回答）。
test("⑤ assembly 为 nil → 不显示装配格（钉住「没有装配格」，不留空壳也不自称继承宿主）", () => {
  const html = assemblyPage({ plugins: [] });
  assert.doesNotMatch(html, /team-member-assembly/, "读数给不出：整格退场");
  assert.doesNotMatch(html, /继承宿主/, "缺失 ≠ 空集，不许自称继承宿主");
  assert.doesNotMatch(html, /装配读数缺失|按不覆盖处理/, "降级文案连同降级分支一起删掉");
  assert.doesNotMatch(html, /data-assembly-mode/, "没有读数就没有 mode 结论");
  assert.doesNotMatch(html, /技能 \d+ \/ 目录/);
  assert.match(html, /既没有声明面，也没有生效读数/, "整格退场时给一句说明（不是空面板）");
});

test("⑤ 声明非空 + assembly 为 nil → 只列声明 chips，不写任何 mode 结论（不同屏自相矛盾）", () => {
  const html = assemblyPage({ plugins: ["impeccable", "board-kit"] });
  assert.match(html, /<span class="chip team-assembly-plugin" title="impeccable">impeccable<\/span>/);
  assert.match(html, /<span class="chip team-assembly-plugin" title="board-kit">board-kit<\/span>/);
  assert.doesNotMatch(html, /继承宿主/, "声明了插件就不许再自称继承宿主（两句互斥，同屏即自相矛盾）");
  assert.doesNotMatch(html, /data-assembly-mode/, "读数缺失：不下 mode 结论");
  assert.doesNotMatch(html, /team-assembly-readout|team-assembly-inherit/);
});

test("⑤ 读数在但没写明 mode → 同样不下 mode 结论（不靠字段缺失暗示）", () => {
  const declared = assemblyPage({ plugins: ["impeccable"], assembly: {} });
  assert.match(declared, /team-assembly-plugin/);
  assert.doesNotMatch(declared, /继承宿主/);
  assert.doesNotMatch(declared, /data-assembly-mode/);
  assert.doesNotMatch(assemblyPage({ plugins: [], assembly: {} }), /team-member-assembly/);
});

test("⑤ 黄牌：显式标记且 title = yellow_reason；只报不拒，与读数/插件 chips 同屏", () => {
  const html = assemblyPage({
    plugins: ["big"],
    assembly: { mode: "replace", skill_count: 9, yellow: true, yellow_reason: "技能目录超阈值：≈8200 tok > 6k" },
  });
  assert.match(html, /<span class="chip team-assembly-yellow" title="技能目录超阈值：≈8200 tok &gt; 6k">黄牌<\/span>/);
  assert.match(html, /team-assembly-plugin/, "黄牌只报不拒：插件 chips 仍在");
  assert.match(html, /技能 9 \/ 目录 0B · ≈0 tok/, "黄牌不替换读数");
});

test("⑤ 失灵 / 已撤：显式标记，且**不得**被渲染成「没装配」（继承宿主）", () => {
  const html = assemblyPage({
    plugins: ["gone", "moved"],
    assembly: {
      mode: "replace", plugin_face_tools: 0, total_tools: 12,
      plugin_face_faulted: true, plugin_face_missing: ["gone"],
      plugin_face_note: "声明 gone / moved，现已失灵，工具面为空",
    },
  });
  assert.match(html, /data-assembly-mode="replace"/, "失灵仍是 replace：不许落进继承宿主那一支");
  assert.match(html, /<span class="chip team-assembly-faulted"[^>]*>失灵<\/span>/);
  assert.match(html, /<span class="chip team-assembly-missing"[^>]*>已撤 1<\/span>/);
  assert.match(html, /声明 gone \/ moved，现已失灵，工具面为空/);
  assert.doesNotMatch(html, /继承宿主/, "失灵与没装配语义相反，不许混渲染");
});

test("⑤ 长插件名不撑破行：chips 容器换行 + 单枚限宽截断（title 留全名）", () => {
  const long = "a-very-long-plugin-name-that-would-overflow-the-member-row-".repeat(2);
  const html = assemblyPage({ plugins: [long], assembly: { mode: "replace" } });
  assert.match(html, new RegExp(`title="${long}"`), "title 里保留全名");
  const visible = html.match(/<span class="chip team-assembly-plugin"[^>]*>([^<]*)<\/span>/)[1];
  assert.ok(visible.length < long.length, "行内可见文本要截断");
  assert.match(TEAM_BOARD_CSS, /\.team-assembly-plugin\s*\{[^}]*max-width:\s*160px/);
  assert.match(TEAM_BOARD_CSS, /\.team-assembly-plugin\s*\{[^}]*text-overflow:\s*ellipsis/);
  assert.match(TEAM_BOARD_CSS, /\.team-member-assembly\s*\{[^}]*flex-wrap:\s*wrap/);
});

test("⑤ 装配读数转义（注入 <img onerror=...> 不许出裸标签）", () => {
  const html = assemblyPage({
    plugins: ['<img src=x onerror="boom">'],
    assembly: { mode: "replace", yellow: true, yellow_reason: '<img src=x onerror="boom">' },
  });
  assert.doesNotMatch(html, /<img/);
  assert.match(html, /&lt;img src=x onerror=&quot;boom&quot;&gt;/);
});

// ── 幂等（口径 8）───────────────────────────────────────────────

test("(x) 幂等：同一份夹具连渲两次逐字节相同（无时间戳/随机数/自增 id）", () => {
  assert.equal(renderTeamGantt(MS_PLAN), renderTeamGantt(MS_PLAN));
  assert.equal(renderTeamGantt(SHUFFLED), renderTeamGantt(SHUFFLED));
  assert.equal(renderTeamBoard({ plan: MS_PLAN, jobs: [] }), renderTeamBoard({ plan: MS_PLAN, jobs: [] }));
  for (const ref of ["milestone:m-build", "item:wi-impl", "teammate:exec"]) {
    assert.equal(renderTeamPage({ plan: MS_PLAN, ref }), renderTeamPage({ plan: MS_PLAN, ref }), `${ref} 幂等`);
  }
});

test("(y) 恶意名字/依赖名零注入（格子、机读属性、title、详情页都不例外）", () => {
  const bad = '"><img src=x onerror="alert(1)">';
  const plan = {
    team_id: bad,
    milestones: [{ id: bad, name: bad, content: bad }],
    work_items: [{ id: "w1", milestone: bad, role: bad, name: bad, status: "pending", depends_on: [bad], session_id: bad, worktree: bad, goal: bad, description: bad, note: bad }],
  };
  const html = renderTeamGantt(plan);
  assert.doesNotMatch(html, /<img/);
  assert.match(html, /&lt;img src=x onerror=&quot;alert\(1\)&quot;&gt;/, "名字要转义（进 title 也不许出裸标签）");
  const page = renderTeamPage({ plan, ref: `item:w1` });
  assert.doesNotMatch(page, /<img/);
  const msPage = renderTeamPage({ plan, ref: `milestone:${bad}` });
  assert.doesNotMatch(msPage, /<img/);
  // raw 通道只有两处（teamLink 造出来的下钻链接）：坏角色名走同一条路，也不许出裸标签。
  const teamPage = renderTeamPage({ plan, ref: `teammate:${bad}` });
  assert.doesNotMatch(teamPage, /<img/);
  assert.doesNotMatch(teamPage, /<script/);
  assert.match(teamPage, /&lt;img src=x onerror=&quot;alert\(1\)&quot;&gt;/);
});

// ── 任务条的鲜明度：三档混色的对比度按 token 现算 ────────────────────────────
//
// 上一版把条体底色压到 12% 混色，验收读数如实写着"条体 vs 纸面只有 1.02–1.09:1"——
// 也就是**形状几乎看不见**，只剩一条 1px 描边在撑。这次的判据不再是"某个数看着行"，
// 而是把 styles.css 的 token 与 TEAM_BOARD_CSS 的混色比例读出来现算对比度：
//   · 文字 < 4.5:1 就红：白/黑字压在两档填充上都必须读得出状态词与百分数；
//   · 描边 vs 纸面 < 2.9:1 就红：形状靠这条线，它不许退到看不见；
//   · 底色 vs 纸面 < 1.18:1 就红："有个条在那儿"这件事必须有底色的功劳；
//   · 底色 ↔ 填充的台阶落在 1.3–2.2:1：读得出"填了多少"，又不把两档染成一色。
// 数值全部来自 token，换肤/换色只需重跑，不会出现注释里写着 4.2、实际只有 1.2 的情况。
function boardCssBlock(css, selector) {
  const bare = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const index = bare.indexOf(selector);
  assert.notEqual(index, -1, `找不到规则 ${selector}`);
  const open = bare.indexOf("{", index);
  return bare.slice(open + 1, bare.indexOf("}", open));
}

function boardToken(block, name) {
  const match = block.match(new RegExp(`${name}\\s*:\\s*([^;]+);`));
  assert.ok(match, `缺 token ${name}`);
  return match[1].trim();
}

function parseColorValue(value) {
  let text = String(value).trim();
  const varFallback = text.match(/^var\(\s*--[a-zA-Z0-9_-]+\s*,\s*(.+)\s*\)$/);
  if (varFallback) text = varFallback[1].trim();
  const hex = text.match(/^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/);
  if (hex) {
    const raw = hex[1].length === 3 ? hex[1].split("").map((ch) => ch + ch).join("") : hex[1];
    return [0, 2, 4].map((offset) => parseInt(raw.slice(offset, offset + 2), 16)).concat([1]);
  }
  const rgba = text.match(/^rgba\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)\s*\)$/);
  assert.ok(rgba, `认不出色值 ${text}`);
  return [Number(rgba[1]), Number(rgba[2]), Number(rgba[3]), Number(rgba[4])];
}

function compositeOver(background, foreground) {
  const alpha = foreground[3];
  return [0, 1, 2].map((index) => Math.round(foreground[index] * alpha + background[index] * (1 - alpha)));
}

function mixWith(foreground, background, ratio) {
  return [0, 1, 2].map((index) => Math.round(foreground[index] * ratio + background[index] * (1 - ratio)));
}

function channelLuminance(value) {
  const channel = value / 255;
  return channel <= 0.03928 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
}

function relativeLuminance(rgb) {
  return 0.2126 * channelLuminance(rgb[0]) + 0.7152 * channelLuminance(rgb[1]) + 0.0722 * channelLuminance(rgb[2]);
}

function contrastRatio(a, b) {
  const high = Math.max(relativeLuminance(a), relativeLuminance(b));
  const low = Math.min(relativeLuminance(a), relativeLuminance(b));
  return (high + 0.05) / (low + 0.05);
}

// barMix 读"状态色 X% + 混进哪个 token"两件事：底色/填充混进 --surface，描边混进
// --text-strong（压暗一档）。比例与去向都由 CSS 说了算，用例只负责现算对比度。
function barMix(block, name) {
  const value = boardToken(block, name);
  const match = value.match(/(\d+(?:\.\d+)?)%\s*,\s*var\((--[a-z-]+)\)/);
  assert.ok(match, `${name} 应当是"状态色 X% + 某个 token"的混色，实际 ${value}`);
  return { percent: Number(match[1]) / 100, into: match[2] };
}

test("任务条鲜明度：底色 / 填充 / 描边三档的对比度由 token 现算，两轴都过线", () => {
  // 2026-11-07 口径：条内零文字，文字对比度两条断言随文字层一起退役；形状可见性的判据不变
  //   · 描边 vs 纸面 ≥2.9：五个状态的形状全靠它（含 pending 虚线）；
  //   · 汇总条底色 vs 纸面 ≥1.18、填充 vs 纸面 ≥1.6、底↔填台阶 1.3–2.2：进度读得出来；
  //   · done 工作条 = 实心状态色：状态色本身对纸面 ≥2.9（"有个条"不能靠猜）。
  const lightRoot = STYLES.match(/:root\s*\{([\s\S]*?)\n\}/)[1];
  const darkRoot = STYLES.match(/:root\[data-theme="dark"\]\s*\{([\s\S]*?)\n\}/)[1];
  const boardBase = boardCssBlock(TEAM_BOARD_CSS, ".team-board [data-eff] {");
  const boardDark = boardCssBlock(TEAM_BOARD_CSS, '[data-theme="dark"] .team-board [data-eff]');

  const surfaceMix = barMix(boardBase, "--bar-surface");
  const progressMixBase = barMix(boardBase, "--bar-progress");
  const edgeMix = barMix(boardBase, "--bar-edge");
  const darkProgressMix = barMix(boardDark, "--bar-progress");

  assert.equal(surfaceMix.into, "--surface", "底色混进纸面侧 → 用 --surface");
  assert.equal(progressMixBase.into, "--surface", "填充混进纸面侧 → 用 --surface");
  assert.equal(edgeMix.into, "--text-strong", "描边向文字色压暗 → 用 --text-strong");
  const surfacePercent = surfaceMix.percent;
  const progressPercent = progressMixBase.percent;
  const edgePercent = edgeMix.percent;
  const darkProgressPercent = darkProgressMix.percent;

  // 不许悄悄退回洗淡档（上一版是 12% / 45%）。
  assert.ok(surfacePercent >= 0.28, `底色档位 ${surfacePercent} 太低：条体在纸上又会看不见`);
  assert.ok(progressPercent >= 0.5, `填充档位 ${progressPercent} 太低：填了多少读不出来`);

  const modes = [
    ["light", lightRoot, progressPercent],
    ["dark", darkRoot, darkProgressPercent],
  ];
  const statuses = ["--status-running", "--status-done", "--status-failed", "--status-info", "--status-idle"];

  for (const [mode, root, progressMix] of modes) {
    const surface = parseColorValue(boardToken(root, "--surface"));
    const panel = parseColorValue(boardToken(root, "--panel"));
    const panelSolid = parseColorValue(boardToken(root, "--panel-solid"));
    // 纸面 = 看板滚动容器的真实底色（--panel-solid 以 .97 盖在 --panel 上，要合成）
    const paper = compositeOver(panel, panelSolid);

    for (const status of statuses) {
      const line = parseColorValue(boardToken(root, status));
      const body = mixWith(line, surface, surfacePercent);
      const fill = mixWith(line, surface, progressMix);
      const edge = mixWith(line, parseColorValue(boardToken(root, "--text-strong")), edgePercent);

      assert.ok(
        contrastRatio(edge, paper) >= 2.9,
        `${mode} ${status}：描边对纸面只有 ${contrastRatio(edge, paper).toFixed(2)}:1（形状全靠它，要 ≥2.9）`
      );
      assert.ok(
        contrastRatio(body, paper) >= 1.18,
        `${mode} ${status}：条体底色对纸面只有 ${contrastRatio(body, paper).toFixed(2)}:1（要 ≥1.18，上一版只有 1.02）`
      );
      assert.ok(
        contrastRatio(fill, paper) >= 1.6,
        `${mode} ${status}：填充对纸面只有 ${contrastRatio(fill, paper).toFixed(2)}:1（要 ≥1.6）`
      );
      const step = contrastRatio(body, fill);
      assert.ok(step >= 1.3 && step <= 2.2, `${mode} ${status}：底色↔填充的台阶 ${step.toFixed(2)}:1 不在 1.3–2.2`);
      // done 工作条是实心状态色（新口径），状态色本身必须对纸面可辨。
      if (status === "--status-done") {
        assert.ok(
          contrastRatio(line, paper) >= 2.9,
          `${mode} done：实心条 = 状态色本身，对纸面只有 ${contrastRatio(line, paper).toFixed(2)}:1（要 ≥2.9）`
        );
      }
    }
  }
});

// ── 注意力分层（2026-11-07 静态稿口径）：工作台零小字，细节进 tooltip 与详情页 ──
//
// 口径事实源：teammate-glance-board.html（用户认可的静态稿）。工作台只回答"安危 / 大概"，
// 小字全部退到悬停与二级页；本组用例钉住四件事：条内零文字、行首头像、里程碑抬头新形状、
// 成员排无文字。几何 / 槽位 / 幂等的既有断言原样保留（上面各条不动）。

test("（M6 新口径）甘特条渲染圆角实色 + 白色状态文案（无边框/无透明/≥4.5:1 对比度）", () => {
  const html = renderTeamGantt(MS_PLAN);
  const barStart = html.indexOf('<span class="team-gantt-bar"');
  const barHtml = html.slice(barStart, html.indexOf("</div>", barStart));
  assert.match(barHtml, /<span class="team-gantt-bar-label">已完成<\/span>/, "条内必须呈现 stateText(status)");
  assert.doesNotMatch(barHtml, /material-icon|<svg/, "条内不得有图标");
  assert.doesNotMatch(html, /team-gantt-bar-progress|team-gantt-bar-percent/, "进度层/百分数节点仍退场");
  // TestGanttHasNoBorderDeclarations: .team-gantt-* 容器与条不得使用 border: 1px / 1.5px / 2px（border: 0 允许）。
  const ganttRules = [...TEAM_BOARD_CSS.matchAll(/\.team-gantt-[^{]+\{[^}]+\}/g)].map(m => m[0]);
  for (const rule of ganttRules) {
    if (rule.includes("::-webkit-scrollbar")) continue;
    assert.doesNotMatch(rule, /border(?:-(?:top|right|bottom|left))?:\s*[1-9]/, `M6 无边框：${rule}`);
  }
  // TestWorkItemBarHasWhiteStatusLabel & TestStatusLabelContrast（令牌归 styles.css，TEAM_BOARD_CSS 零自造 hex）
  const stylesCss = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(stylesCss, /--wi-ink:\s*#ffffff/i);
  const hexContrast = (hex) => {
    const rgb = [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16) / 255)
      .map(c => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
    const lum = 0.2126 * rgb[0] + 0.7152 * rgb[1] + 0.0722 * rgb[2];
    return (1.0 + 0.05) / (lum + 0.05);
  };
  const fillMatches = [...stylesCss.matchAll(/--wi-fill-(done|running|review|failed|pending|locked):\s*(#[0-9a-fA-F]{6})/g)];
  assert.ok(fillMatches.length >= 12, `应在 styles.css 定义浅/深两套 --wi-fill-* 令牌，实际找到 ${fillMatches.length} 条`);
  for (const [, state, hex] of fillMatches) {
    const ratio = hexContrast(hex);
    assert.ok(ratio >= 4.5, `--wi-fill-${state} (${hex}) 对白字对比度 ${ratio.toFixed(2)}:1 < 4.5:1`);
  }
});

test("（新口径）工作项行：行首 identicon 头像 + 事项名 + 行尾状态图标；id/角色名/状态词退场", () => {
  const html = renderTeamGantt(MS_PLAN);
  const labelStart = html.indexOf('<div class="team-gantt-item-label">');
  const label = html.slice(labelStart, html.indexOf('<div class="team-gantt-item-plot', labelStart));
  assert.match(label, /data-identicon="agent:pm"/, "行首必须是成员 identicon 头像（算法不改）");
  assert.match(label, /data-team-page-open="item:wi-req"[^>]*>需求澄清</, "唯一可读文字是事项名（可点进详情页）");
  assert.match(label, /class="team-gantt-item-state" data-eff="done" role="img" aria-label="已完成" title="工作项状态：done"/, "行尾状态图标语义不降级");
  // 可见文字只有事项名：编号 / 归属（@pm）/ 状态词都退到属性（tooltip、aria）与详情页。
  assert.equal(label.replace(/<[^>]+>/g, "").trim(), "需求澄清", "行内可见文字只有事项名");
  assert.doesNotMatch(label, /team-gantt-item-role|team-dag-wi-name/, "角色名文字结构退场（归属由头像承担）");
  assert.match(html, /title="wi-req · 需求澄清 · 已完成 · 100% · @pm · 依赖槽 0"/, "悬停全文仍在任务条 title 里");
});

test("（新口径）里程碑抬头：状态图标 + 名字 + 依赖徽标 + 进度环 + n/m；id/deps 文字/摘要退场", () => {
  const html = renderTeamGantt(MS_PLAN);
  const build = html.slice(html.indexOf('data-milestone-id="m-build"'), html.indexOf('data-milestone-id="m-ship"'));
  const ship = html.slice(html.indexOf('data-milestone-id="m-ship"'));
  assert.match(build, /data-team-ms-open="m-build"[^>]*data-tip="打开里程碑详情页：m-build/, "id 进 tooltip");
  assert.match(build, /team-gantt-group-name[^>]*>构建</, "抬头可读文字是人类名字（加粗）");
  assert.match(build, /class="team-gantt-item-state" data-eff="running" role="img" aria-label="进行中"/, "active 里程碑抬头 = 状态图标（进行中），不再是锁");
  assert.doesNotMatch(build, /team-dag-lock/);
  assert.match(ship, /class="team-dag-lock" role="img" aria-label="屏障未放行"/, "locked 里程碑抬头 = lock 图标");
  assert.match(ship, /team-dag-ms-dep-badge" title="屏障：等 m-build 全部完成才放行">[\s\S]*?<\/svg>1</, "依赖徽标 = link 图标 + 个数");
  assert.doesNotMatch(html, /team-dag-ms-deps|>等 m-build</, "deps 文字退场（全文在 title 与详情页）");
  assert.match(build, /class="team-gantt-ring"/, "抬头有进度环（小 SVG donut）");
  assert.match(build, /title="名下工作项：1 已完成 \/ 共 3">1\/3</, "done/total 数字仍在");
  assert.doesNotMatch(build, /team-dag-ms-meta/, "抬头第二行 meta 退场");
  assert.match(html, /data-tip="[^"]*· 内容：构建通过：四件工作项全部落地/, "内容摘要挂在 tooltip");
});

test("（新口径）刻度尺只留数字刻度 + 一个 info 图标（basis 文案进 title/aria-label）", () => {
  const html = renderTeamGantt(MS_PLAN);
  assert.doesNotMatch(html, /里程碑 \/ 工作项|状态 · 成员 · 依赖槽/, "刻度尺左列文字退场");
  assert.match(html, /class="team-gantt-ruler-info" role="img" aria-label="横轴 = 依赖槽位（非时间）· 1 格 = 1 层依赖" title="横轴 = 依赖槽位（非时间）· 1 格 = 1 层依赖"/);
  assert.equal((html.match(/team-gantt-ruler-info/g) || []).length, 1, "只有一个信息图标");
});

test("（新口径）成员排：identicon 头像 + 状态点 + 队列徽标，无文字（信息进 title）", () => {
  const html = renderTeamQueue(MS_PLAN);
  assert.match(html, /data-identicon="agent:exec"/, "头像仍是 identicon 算法");
  assert.match(html, /class="team-roster-dot" data-s="running"/, "状态点仍在");
  assert.match(html, /class="team-roster-queue"[^>]*>1</, "队列数小徽标");
  assert.doesNotMatch(html, /team-roster-name|team-roster-state|team-roster-work|team-roster-bar|team-roster-pct|team-roster-body/, "旧文字行的整套结构退场");
  const at = html.indexOf('data-role="exec"');
  const row = html.slice(html.lastIndexOf("<li", at), html.indexOf("</li>", at));
  assert.match(row.replace(/<[^>]+>/g, "").trim(), /^\d*$/, "成员行可见文字只有队列徽标的数字（其余全在 title）");
  assert.match(row, /title="[^"]*@exec[^"]*队列 1 件[^"]*点击打开详情页"/, "信息全在 title");
});
