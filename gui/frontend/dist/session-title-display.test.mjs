import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

// QA 2026-11-13 第二轮 M3 遗留（三处裸 session id 展示）+ 发现 3（切走会话标题回退）。
//
// 判据唯一份：sessionDisplayTitle（sidebar.js）——别名 > 目录行名 > 本地标题记忆
// > "未命名会话"。三处展示点（状态面板「会话」行 / 工作台 SUBAGENT 行认领人 /
// 删除确认框）与侧栏 sessionRow 一律收敛到它，任何一处不得再写第二份无标题
// 回退，更不得回退裸 session id（裸 id 只属于 tooltip/调试面）。
//
// 标题记忆是数据通路（不是判据）：hub 运行期索引行标题不回填，快照 Title 只发
// 给当前会话；按 session id 记忆最近一次已知标题，切走后目录行名仍为空时展示面
// 靠它兜住（发现 3）。

import {
  compareSessionRows,
  sessionActivityTime,
  rememberSessionFacts,
  rememberSessionTitle,
  sessionDisplayTitle,
  sessionTitleFromMemory
} from "./sidebar.js";
import { renderSubagentList } from "./workbench-summary.js";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

// ── 判据（行为式）：无标题回退唯一份 ─────────────────────────────

test("sessionDisplayTitle 是无标题判据唯一份：别名 > 行名 > 记忆 > 未命名会话", () => {
  assert.equal(sessionDisplayTitle({ meta: { alias: "别名" }, name: "行名" }, "记忆标题"), "别名");
  assert.equal(sessionDisplayTitle({ name: "行名" }, "记忆标题"), "行名");
  assert.equal(sessionDisplayTitle({ name: "" }, "记忆标题"), "记忆标题");
  assert.equal(sessionDisplayTitle({}, ""), "未命名会话");
  assert.equal(sessionDisplayTitle(null, ""), "未命名会话");
  // 空白行名/空白记忆与缺失同等对待，不渲染空白。
  assert.equal(sessionDisplayTitle({ name: "   " }, "  "), "未命名会话");
});

test("标题记忆按 session id 记最近一次已知标题（数据通路）", () => {
  rememberSessionTitle("s-mem-0001", "第一次标题");
  rememberSessionTitle("s-mem-0001", "第二次标题");
  assert.equal(sessionTitleFromMemory("s-mem-0001"), "第二次标题");
  // 空 id / 空标题不入记忆。
  rememberSessionTitle("", "无效");
  rememberSessionTitle("s-mem-0002", "");
  assert.equal(sessionTitleFromMemory(""), "");
  assert.equal(sessionTitleFromMemory("s-mem-0002"), "");
  // 未知的 id 返回空串（不返回裸 id，也不编造标题）。
  assert.equal(sessionTitleFromMemory("s-unknown9999"), "");
});

test("切走场景：目录行名空 + 记忆有值 → 行显示记忆标题", () => {
  // 会话在查看期学到标题（快照名/首条用户行任何来源）；目录行（hub 索引行）
  // 标题始终为空。切走后行展示仍应是人话标题。
  rememberSessionFacts(
    [{ id: "s-switch-0001", name: "" }, { id: "s-other-0001", name: "别的会话" }],
    "s-switch-0001",
    "来自快照的标题"
  );
  assert.equal(sessionTitleFromMemory("s-switch-0001"), "来自快照的标题");
  assert.equal(sessionTitleFromMemory("s-other-0001"), "别的会话");
  const rowTitle = sessionDisplayTitle(
    { id: "s-switch-0001", name: "" },
    sessionTitleFromMemory("s-switch-0001")
  );
  assert.equal(rowTitle, "来自快照的标题");
});

// ── 工作台 SUBAGENT 行（行为式）──────────────────────────────────

const SUBAGENT_ROW = {
  id: "subagent:node-1",
  kind: "subagent",
  task: "审查安装脚本",
  status: "running",
  session_id: "s-main-11112222",
  assignee: "main:s-814a55a11bc10cf3",
  trace: [
    { at: "2026-11-13T00:00:00Z", status: "completed", operation: "fork" },
    { at: "2026-11-13T00:00:01Z", status: "running", operation: "chat" },
    { at: "2026-11-13T00:00:02Z", status: "running", operation: "tool" },
    { at: "2026-11-13T00:00:03Z", status: "running", operation: "tool" }
  ]
};

function summaryHTML(rows, options = {}) {
  // 「后台子代理」已独立成自己的 section（2026-12-09），展示口径不变，仍走同一份
  // 行渲染与 sessionDisplayTitle 判据。
  return renderSubagentList(rows, { viewSessionID: "s-main-11112222", ...options });
}

test("SUBAGENT 行认领人是 main:<id> 时显示标题，不裸显 session id", () => {
  const html = summaryHTML([SUBAGENT_ROW], {
    sessionTitle: id => (id === "s-814a55a11bc10cf3" ? "主会话标题" : "")
  });
  assert.match(html, /主会话标题/);
  assert.doesNotMatch(html, /s-814a55a11bc10cf3/, "认领人不得裸显 session id");
  assert.match(html, /4 打点/);
});

test("SUBAGENT 行认领人是 subagent:<id> 时优先显示该子代理自身标题", () => {
  const html = summaryHTML([{ ...SUBAGENT_ROW, assignee: "subagent:s-sub-33334444" }], {
    sessionTitle: id => (id === "s-sub-33334444" ? "子代理自己的标题" : "")
  });
  assert.match(html, /子代理自己的标题/);
  assert.doesNotMatch(html, /s-sub-33334444/, "认领人不得裸显 session id");
});

test("SUBAGENT 行认领人解析不出时回退归属会话标题", () => {
  const html = summaryHTML([SUBAGENT_ROW], {
    sessionTitle: id => (id === "s-main-11112222" ? "归属会话标题" : "")
  });
  assert.match(html, /归属会话标题/);
  assert.doesNotMatch(html, /s-814a55a11bc10cf3/, "回退也不得裸显 session id");
});

test("SUBAGENT 行标题未知时回退未命名会话，绝不裸显 session id", () => {
  const html = summaryHTML([SUBAGENT_ROW], { sessionTitle: () => "" });
  assert.match(html, /未命名会话/);
  assert.doesNotMatch(html, /s-814a55a11bc10cf3/, "未知标题也不得裸显 session id");
  // 未装配解析器（旧装配/直渲）同样不裸显。
  const htmlNoResolver = summaryHTML([SUBAGENT_ROW]);
  assert.match(htmlNoResolver, /未命名会话/);
  assert.doesNotMatch(htmlNoResolver, /s-814a55a11bc10cf3/);
});

test("非 id 形态的认领人（人名）原样展示", () => {
  const html = summaryHTML([{ ...SUBAGENT_ROW, assignee: "main" }], {
    sessionTitle: () => ""
  });
  assert.match(html, /class="workbench-agent-name">main<\/span>/);
  assert.doesNotMatch(html, /未命名会话/);
});

// ── app.js 三处展示点（源码断言式，参照 turn-unsettled-banner 先例）──

test("旧状态面板已删除；状态读面仍不裸显 session id", async () => {
  // 旧右栏「状态」子页（renderProjectStatus + 遥测卡）随 R9 删除，状态读数改由
  // page-status.js 的「状态」页承担。判据不变：展示面只写标题，不写裸 id。
  assert.equal((app.match(/function renderProjectStatus\(/g) || []).length, 0,
    "renderProjectStatus 已随旧状态面板删除，不得留第二份状态渲染链");
  const page = await readFile(new URL("./page-status.js", import.meta.url), "utf8");
  assert.match(page, /session\.name/, "状态页会话行展示取会话名");
  assert.doesNotMatch(page, /shortSessionID/, "状态页不得回退裸 session id");
});

test("删除确认框用「标题」文案，不带裸 id", () => {
  const bodies = app.match(/async function deleteSessionFromList\([\s\S]*?\n\}/g) || [];
  assert.equal(bodies.length, 1, "deleteSessionFromList 只有一份定义");
  const body = bodies[0] || "";
  assert.match(body, /确认删除会话「/, "确认文案用书名号包住标题");
  assert.match(body, /sessionDisplayTitle\(/, "标题取自共享判据");
  assert.doesNotMatch(body, /shortSessionID/, "删除确认文案不得用裸 session id");
});

test("切走不回退：renderSessions 先喂标题记忆，sessionRow 展示吃记忆", () => {
  const renderBodies = app.match(/function renderSessions\([\s\S]*?\n\}/g) || [];
  assert.equal(renderBodies.length, 1, "renderSessions 只有一份定义");
  assert.match(renderBodies[0] || "", /rememberSessionFacts\(/,
    "renderSessions 必须把目录行名/当前会话标题喂进标题记忆");
  const rowBodies = app.match(/function sessionRow\([\s\S]*?\n\}/g) || [];
  assert.equal(rowBodies.length, 1, "sessionRow 只有一份定义");
  const rowBody = rowBodies[0] || "";
  assert.match(rowBody, /sessionTitleFromMemory\(session\.id\)/,
    "行展示在行名之外必须查标题记忆（切走后行名仍为空）");
  assert.doesNotMatch(rowBody, /shortSessionID\(session\.id\)/);
});

test("工作台行投影的认领人解析来自注入的标题记忆（唯一实现）", () => {
  // 旧工作台面板的 createWorkbenchSummaryView 装配随 R9 删除；标题解析仍由
  // workbench-summary.js 的 assigneeDisplay 统一消费注入的 resolver，不再是
  // app.js 里那个视图实例。
  const html = renderSubagentList([
    { id: "subagent:n1", kind: "subagent", assignee: "subagent:s2", task: "核对发布清单", status: "running", session_id: "s-main" }
  ], {
    viewSessionID: "s-main",
    sessionTitle: id => (id === "s2" ? "测试助手" : "")
  });
  assert.match(html, /class="workbench-agent-name">测试助手<\/span>/, "认领人展示必须查标题记忆");
  assert.doesNotMatch(app, /sessionTitle: sessionTitleFromMemory/,
    "旧面板视图装配必须删除，不在 app.js 留第二份");
});

// 侧栏组内顺序（用户批注：没有遵循时间顺序排序）。
test("侧栏组内按置顶 + 最近活动时间倒序，最后 id 确定性兜底", () => {
  const older = { id: "s-old", updated_at: "2026-12-01T10:00:00Z" };
  const newer = { id: "s-new", updated_at: "2026-12-09T10:00:00Z" };
  const pinned = { id: "s-pin", updated_at: "2026-11-01T10:00:00Z", meta: { pinned: true } };
  const rows = [older, newer, pinned].sort(compareSessionRows);
  assert.deepEqual(rows.map(row => row.id), ["s-pin", "s-new", "s-old"]);
  // updated_at 缺失时退 created_at；都没有时仍不因 sort 实现抖动换序。
  assert.equal(sessionActivityTime({ created_at: "2026-12-02T00:00:00Z" }), Date.parse("2026-12-02T00:00:00Z"));
  const noTimeA = { id: "s-a" };
  const noTimeB = { id: "s-b" };
  assert.deepEqual([noTimeA, noTimeB].sort(compareSessionRows).map(row => row.id), ["s-b", "s-a"]);
});
