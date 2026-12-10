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

test("目录刷新（split 形态只带 id/name）不得覆盖实时事实", () => {
  const table = createSessionStatusTable();
  const live = liveStatusFacts({ chat: { running: false }, interaction: { id: "i-1", kind: "approval" } });
  table.write("s-1", live);
  table.drain();
  // split 形态的真实目录行：Status / ApprovalCount / Unread / FailureKind 全是零值
  // （gui/driver_deps.go 的 ListSessions 只填 ID/Name/UpdatedAt，且契约字段带
  // omitempty，wire 上这些键直接缺席）。
  table.writeRows([{ id: "s-1", name: "会话", updated_at: "2026-12-10T00:00:00Z", token_count: 0 }]);
  table.drain();
  const row = table.committed("s-1");
  assert.equal(row?.status, "awaiting_approval");
  assert.equal(row?.approvalCount, 1);
  assert.equal(deriveSessionTone(row), SESSION_TONE.AWAITING);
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
