// session-status-live.test.mjs — 当前视图会话的**实时状态事实**门禁。
//
// 事实源：chat.changed（running / queued_count）与 interaction.opened|closed
// （审批卡是否占着决策槽）。为什么必须有这条通路：后端
// publishSessionStateChanged 对视图会话提前返回（application/assembly/session_scope.go），
// 审批/运行事实只经会话级增量到达、不触发目录刷新；前端若不把增量折成状态事实，
// 行首点就永远停在目录行的旧值（实测：审批卡已显示，行首仍报「空闲」）。
//
// 判据只有一处：本文件只验证 liveStatusFacts 的出事实与合并语义；颜色与词仍由
// session-status.js 的 deriveSessionTone / sessionToneLabel 决定，app.js 不得
// 再写第二份映射。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  SESSION_TONE,
  createSessionStatusTable,
  deriveSessionTone,
  liveStatusFacts,
  renderSessionDot,
  sessionToneLabel
} from "./session-status.js";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

function functionBody(name) {
  const start = app.indexOf(`function ${name}(`);
  assert.ok(start >= 0, `app.js 缺少 ${name}`);
  const end = app.indexOf("\nfunction ", start + 1);
  return app.slice(start, end === -1 ? app.length : end);
}

// ── 实时事实 → 行状态（颜色仍由 deriveSessionTone 判）───────────

test("running：实时事实走唯一的颜色判据，行首点报「进行中」", () => {
  const facts = liveStatusFacts({ chat: { running: true, queued_count: 0 }, interaction: null });
  assert.equal(facts.status, "running");
  assert.equal(facts.approvalCount, 0);
  assert.equal(deriveSessionTone(facts), SESSION_TONE.RUNNING);
  assert.equal(sessionToneLabel(facts), "进行中");
});

test("queued：有排队输入且不在跑时报「排队中」", () => {
  const facts = liveStatusFacts({ chat: { running: false, queued_count: 2 }, interaction: null });
  assert.equal(facts.status, "queued");
  assert.equal(deriveSessionTone(facts), SESSION_TONE.RUNNING);
  assert.equal(sessionToneLabel(facts), "排队中");
});

test("审批卡占着决策槽：报「等待你的决策」，黄点优先于运行态", () => {
  const facts = liveStatusFacts({
    chat: { running: true, queued_count: 1 },
    interaction: { id: "i-1", kind: "approval", title: "操作审批" }
  });
  assert.equal(facts.status, "awaiting_approval");
  assert.equal(facts.approvalCount, 1);
  assert.equal(deriveSessionTone(facts), SESSION_TONE.AWAITING);
  assert.equal(sessionToneLabel(facts), "等待你的决策");
});

test("interaction.closed：清掉等决策，回到运行或空闲", () => {
  const running = liveStatusFacts({ chat: { running: true, queued_count: 0 }, interaction: null });
  assert.equal(running.status, "running");
  assert.equal(running.approvalCount, 0);
  assert.equal(deriveSessionTone(running), SESSION_TONE.RUNNING);
  assert.equal(sessionToneLabel(running), "进行中");

  const idle = liveStatusFacts({ chat: { running: false, queued_count: 0 }, interaction: null });
  assert.equal(idle.status, "idle");
  assert.equal(idle.approvalCount, 0);
  assert.equal(deriveSessionTone(idle), SESSION_TONE.IDLE);
  assert.equal(sessionToneLabel(idle), "空闲");
});

test("非审批类单格交互（选择会话/切换账号）不冒充审批事实", () => {
  const facts = liveStatusFacts({ chat: { running: false, queued_count: 0 }, interaction: { kind: "session" } });
  assert.equal(facts.status, "idle");
  assert.equal("approvalCount" in facts, false, "非审批卡不得在事实里报 approvalCount，否则会清掉目录侧的待批事实");
  assert.equal(deriveSessionTone(facts), SESSION_TONE.IDLE);
});

// ── 合并顺序：目录行的零值事实不得覆盖实时事实 ─────────────────

test("目录刷新（旧 hub 只带 id/name）不得覆盖实时事实", () => {
  const table = createSessionStatusTable();
  const live = liveStatusFacts({ chat: { running: false }, interaction: { id: "i-1", kind: "approval" } });
  table.write("s-1", live);
  table.drain();
  // 旧 hub / 未上报组合的真实目录行：Status / ApprovalCount / Unread / FailureKind
  // 全是零值（契约字段带 omitempty，wire 上这些键直接缺席）。
  table.writeRows([{ id: "s-1", name: "会话", updated_at: "2026-12-10T00:00:00Z", token_count: 0 }]);
  table.drain();
  const row = table.committed("s-1");
  assert.equal(row?.status, "awaiting_approval");
  assert.equal(row?.approvalCount, 1);
  assert.equal(deriveSessionTone(row), SESSION_TONE.AWAITING);
});

// ── 后台会话（非视图）的绿点 / 红点：事实来自目录行 ──────────────
//
// F4：hub 成为状态事实的唯一 owner 后，session.list 的每一行都带
// status/approval_count/unread/failure_kind。前端不再依赖"当前会话的实时增量"
// 才画得出状态点——后台会话跑完/失败也会在目录刷新后出绿/红点。

test("后台会话：目录行带 unread → 绿点", () => {
  const table = createSessionStatusTable();
  table.writeRows([
    { id: "s-bg-done", name: "后台跑完", status: "idle", unread: true }
  ]);
  table.drain();
  const facts = table.committed("s-bg-done");
  assert.equal(facts?.unread, true);
  assert.equal(facts?.failureKind, "");
  assert.equal(deriveSessionTone(facts), SESSION_TONE.UNREAD);
  assert.match(renderSessionDot(facts), /class="session-status-dot is-unread"/);
  assert.match(renderSessionDot(facts), /aria-label="已完成，未读"/);
});

test("后台会话：目录行带 failure_kind → 红点，且优先于未读", () => {
  const table = createSessionStatusTable();
  table.writeRows([
    { id: "s-bg-failed", name: "后台失败", status: "idle", unread: true, failure_kind: "quota_exhausted" }
  ]);
  table.drain();
  const facts = table.committed("s-bg-failed");
  assert.equal(facts?.failureKind, "quota_exhausted");
  assert.equal(deriveSessionTone(facts), SESSION_TONE.FAILED);
  assert.match(renderSessionDot(facts), /class="session-status-dot is-failed"/);
  assert.match(renderSessionDot(facts), /aria-label="执行失败（模型原因）"/);
});

test("后台会话：重试后的目录行（failure_kind 清空）把红点换回绿点/空闲", () => {
  const table = createSessionStatusTable();
  table.writeRows([{ id: "s-bg-retry", status: "idle", failure_kind: "timeout" }]);
  table.drain();
  assert.equal(deriveSessionTone(table.committed("s-bg-retry")), SESSION_TONE.FAILED);
  // hub 的账本在 running=true 时清 failure_kind；目录刷新原样带来"没有失败"。
  table.writeRows([{ id: "s-bg-retry", status: "idle" }]);
  table.drain();
  const facts = table.committed("s-bg-retry");
  assert.equal(facts?.failureKind, "");
  assert.equal(deriveSessionTone(facts), SESSION_TONE.IDLE);
});

test("后台会话：旧 hub 缺字段时保持灰点（不伪造未读/失败）", () => {
  const table = createSessionStatusTable();
  table.writeRows([{ id: "s-bg-legacy", name: "旧板子" }]);
  table.drain();
  const facts = table.committed("s-bg-legacy");
  assert.equal(facts?.unread, false);
  assert.equal(facts?.failureKind, "");
  assert.equal(facts?.status, "");
  assert.equal(deriveSessionTone(facts), SESSION_TONE.IDLE);
});

// ── 未读与忙态共存：目录行同时带 status=pending/running 与 unread ──
//
// 这一格是用户反馈的主场景：会话跑完了（账本 unread=true），但目录行的 status 还是
// 忙家族（名下有在跑的下级 → pending；驻留仍报 turn_active → running）。颜色优先级
// 归忙态（蓝点），未读必须经正交标记 + 可访问名称出来。

test("后台会话：目录行 pending + unread → 蓝点同时带未读标记", () => {
  const table = createSessionStatusTable();
  table.writeRows([{ id: "s-bg-pending", name: "有下级在跑", status: "pending", unread: true }]);
  table.drain();
  const facts = table.committed("s-bg-pending");
  assert.equal(facts?.status, "pending");
  assert.equal(facts?.unread, true);
  assert.equal(deriveSessionTone(facts), SESSION_TONE.RUNNING, "pending 属忙家族 → tone 仍是 running");
  const html = renderSessionDot(facts);
  assert.match(html, /class="session-status-dot is-running"/, "颜色仍是忙态的蓝（优先级裁决不变）");
  assert.match(html, /data-session-unread="true"/, "未读不得被忙态吞掉");
  assert.match(html, /aria-label="等待中 · 未读"/, "可访问名称必须同时说出忙态的精确词与未读");
});

test("后台会话：目录行 running + unread → 与纯 running 的渲染不同", () => {
  const table = createSessionStatusTable();
  table.writeRows([
    { id: "s-live", name: "在跑未读", status: "running", unread: true },
    { id: "s-plain", name: "在跑已读", status: "running", unread: false }
  ]);
  table.drain();
  const unreadHTML = renderSessionDot(table.committed("s-live"));
  const plainHTML = renderSessionDot(table.committed("s-plain"));
  assert.notEqual(unreadHTML, plainHTML, "未读必须画得出与纯 running 的差别");
  assert.match(unreadHTML, /is-running/);
  assert.match(unreadHTML, /data-session-unread="true"/);
  assert.doesNotMatch(plainHTML, /data-session-unread/);
  assert.equal(sessionToneLabel(table.committed("s-live")), "进行中 · 未读");
});

test("后台会话：未读清掉（MarkViewed → 目录行 unread=false）后标记消失，颜色仍是忙态", () => {
  const table = createSessionStatusTable();
  table.writeRows([{ id: "s-bg-viewed", status: "pending", unread: true }]);
  table.drain();
  assert.match(renderSessionDot(table.committed("s-bg-viewed")), /data-session-unread="true"/);
  // 新 hub 的读时投影四格一起给出：unread 缺省 = false，必须清掉旧标记。
  table.writeRows([{ id: "s-bg-viewed", status: "pending" }]);
  table.drain();
  const facts = table.committed("s-bg-viewed");
  assert.equal(facts?.unread, false);
  const html = renderSessionDot(facts);
  assert.doesNotMatch(html, /data-session-unread/, "未读被清掉后不得残留标记");
  assert.match(html, /class="session-status-dot is-running"/);
  assert.doesNotMatch(html, /未读/, "词里也不得再提未读");
});

// ── 接线门禁：hub 广播 sessions.changed → 前端重拉权威目录 ────────

test("结构：onBoardEvent 认 sessions.changed 并触发目录刷新", () => {
  // onBoardEvent 是 createRuntimeEventBinder 的配置项（对象属性箭头函数），不是
  // 顶层 function 声明——按属性切片，末尾止于下一个配置项 onError。
  const start = app.indexOf("onBoardEvent:");
  assert.ok(start >= 0, "app.js 缺少 onBoardEvent 配置项");
  const end = app.indexOf("onError:", start);
  const body = app.slice(start, end === -1 ? app.length : end);
  assert.match(body, /sessions\.changed/, "后台会话的状态事实变化只能经 @board 的 sessions.changed 到达前端");
  assert.match(body, /refresh\(\s*\{\s*scroll:\s*false\s*\}\s*\)/,
    "收到 sessions.changed 后必须重拉权威快照（session.list 行已带事实），不得本地伪造");
});


test("interaction.closed 的事实经全局表清黄，而不是只改返回值", () => {
  const table = createSessionStatusTable();
  table.write("s-1", liveStatusFacts({ chat: { running: false }, interaction: { kind: "approval" } }));
  table.drain();
  assert.equal(deriveSessionTone(table.committed("s-1")), SESSION_TONE.AWAITING);
  table.write("s-1", liveStatusFacts({ chat: { running: false, queued_count: 0 }, interaction: null }));
  table.drain();
  const row = table.committed("s-1");
  assert.equal(row?.approvalCount, 0);
  assert.equal(deriveSessionTone(row), SESSION_TONE.IDLE);
});

// ── 结构门禁：唯一写入入口 / 单行重绘 / 唯一颜色判据 ────────────

test("结构：app.js 只有一处写实时事实的入口，且三种增量都接线", () => {
  const writes = app.match(/sessionStatus\.write\(/g) || [];
  assert.equal(writes.length, 1, "实时事实写入只许有一个入口（sessionStatus.write）");
  const writer = functionBody("syncLiveSessionStatus");
  assert.match(writer, /sessionStatus\.write\(/, "唯一写入必须发生在 syncLiveSessionStatus 里");
  assert.match(writer, /liveStatusFacts\(/, "事实折算只许调用 session-status.js 的纯函数");

  const dispatcher = functionBody("handleIncremental");
  assert.match(dispatcher, /syncLiveSessionStatus\(snapshot\)/);
  for (const kind of ["chat.changed", "interaction.opened", "interaction.closed"]) {
    assert.ok(dispatcher.includes(`"${kind}"`), `增量分派必须认 ${kind}`);
  }

  const renderBody = functionBody("render");
  assert.match(renderBody, /syncLiveSessionStatus\(snapshot\)/, "整份快照也要先把实时事实落表（冷恢复时 chat.running 已在快照里）");
  assert.ok(
    renderBody.indexOf("syncLiveSessionStatus(snapshot)") < renderBody.indexOf("renderSessions("),
    "实时事实必须先落表，再让目录行读取"
  );

  // 切走时收回上一会话的实时事实（视图会话的增量不会投递给后台订阅），
  // 也必须走同一个写入入口，不许第二处 sessionStatus.write。
  const clearBody = functionBody("clearLiveSessionStatus");
  assert.doesNotMatch(clearBody, /sessionStatus\.write\(/, "收回事实也必须走唯一写入入口");
  assert.match(clearBody, /syncLiveSessionStatus\(/);
  assert.match(app, /clearLiveSessionStatus\(lastViewSessionID\)/, "视图切换必须收回上一会话的实时事实");
});

test("结构：单行重绘只替换状态点，不重建列表，也不引入第二份颜色判据", () => {
  const patch = functionBody("patchSessionRowDot");
  assert.match(patch, /session-status-dot/);
  assert.match(patch, /renderSessionDot\(/, "复用唯一派生器，不自己拼 tone/label");
  assert.doesNotMatch(patch, /session-list"?\]\.innerHTML/, "只改这一行/该区域，不得整列表重建");
  assert.doesNotMatch(patch, /is-(awaiting|running|unread|failed|idle)/, "颜色只由 renderSessionDot 决定");
  // 派生判据只住在 session-status.js：app.js 不得调用 deriveSessionTone（注释提及不算）。
  assert.equal((app.match(/deriveSessionTone\s*\(/g) || []).length, 0, "app.js 不得自己调颜色判据");
});
