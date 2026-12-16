// session-status.test.mjs — 会话状态点的门禁：派生优先级、L1→全局表的串行落表、渲染形状，
// 以及"判据只有一处"的结构断言（读 app.js / styles.css 原文）。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  SESSION_CHIP_STATUSES,
  SESSION_DOT_STATUSES,
  SESSION_TONE,
  SESSION_TONE_LABELS,
  createSessionStatusTable,
  deriveSessionTone,
  renderSessionDot,
  sessionToneLabel
} from "./session-status.js";

// ── 派生（唯一判据）────────────────────────────────────────────

test("deriveSessionTone 优先级：待决策 > 进行中 > 失败 > 未读 > 空闲", () => {
  // 待决策最紧急：即使同时在跑也优先报黄。
  assert.equal(deriveSessionTone({ status: "awaiting_approval", failureKind: "timeout", unread: true }), SESSION_TONE.AWAITING);
  // 待批计数是同一判据的第二个事实源（approval_count > 0 也算等决策）。
  assert.equal(deriveSessionTone({ status: "running", approvalCount: 2 }), SESSION_TONE.AWAITING);
  // 在飞会话：running / queued / restoring 都是"忙"，同一个蓝。
  for (const status of ["running", "queued", "restoring"]) {
    assert.equal(deriveSessionTone({ status }), SESSION_TONE.RUNNING, status);
  }
  // 失败优先于未读：一回合跑挂了，红点比绿点更有信息量。
  assert.equal(deriveSessionTone({ status: "idle", failureKind: "server_unavailable", unread: true }), SESSION_TONE.FAILED);
  // 已完成未读。
  assert.equal(deriveSessionTone({ status: "idle", unread: true }), SESSION_TONE.UNREAD);
  // 其余一律空闲。
  assert.equal(deriveSessionTone({ status: "idle" }), SESSION_TONE.IDLE);
});

test("deriveSessionTone 容错：大小写/空白/未知词/空输入都落 idle，不抛错", () => {
  assert.equal(deriveSessionTone({ status: " RUNNING " }), SESSION_TONE.RUNNING);
  assert.equal(deriveSessionTone({ status: "Awaiting_Approval" }), SESSION_TONE.AWAITING);
  assert.equal(deriveSessionTone({ status: "archived" }), SESSION_TONE.IDLE);
  assert.equal(deriveSessionTone({ status: "某个未来才有的词" }), SESSION_TONE.IDLE);
  assert.equal(deriveSessionTone(), SESSION_TONE.IDLE);
  assert.equal(deriveSessionTone(null), SESSION_TONE.IDLE);
  // approvalCount 传字符串/负数也不得把行点成待决策。
  assert.equal(deriveSessionTone({ status: "idle", approvalCount: "0" }), SESSION_TONE.IDLE);
  assert.equal(deriveSessionTone({ status: "idle", approvalCount: -3 }), SESSION_TONE.IDLE);
});

test("sessionToneLabel 给出精确可访问词（颜色负责粗粒度，文字负责精确词）", () => {
  assert.equal(sessionToneLabel({ status: "awaiting_approval" }), "等待你的决策");
  assert.equal(sessionToneLabel({ status: "running" }), "进行中");
  assert.equal(sessionToneLabel({ status: "queued" }), "排队中");
  assert.equal(sessionToneLabel({ status: "restoring" }), "恢复中");
  assert.equal(sessionToneLabel({ status: "idle", unread: true }), "已完成，未读");
  assert.equal(sessionToneLabel({ status: "idle", failureKind: "quota_exhausted" }), "执行失败（模型原因）");
  assert.equal(sessionToneLabel({ status: "idle" }), "空闲");
  // 每个 tone 都有自己的兜底词（新增 tone 不接线就会在这里红）。
  for (const tone of Object.values(SESSION_TONE)) {
    assert.equal(typeof SESSION_TONE_LABELS[tone], "string", tone);
    assert.notEqual(SESSION_TONE_LABELS[tone], "", tone);
  }
});

// ── 全局状态表：L1 内存读写 + 串行落表 ──────────────────────────

test("L1 写入后同 tick 可读，落表前全局表保持未变", () => {
  const table = createSessionStatusTable();
  table.write("s-1", { status: "running" });
  // 读穿 L1：渲染期不必等落表。
  assert.equal(table.read("s-1")?.status, "running");
  // 全局表还没被写。
  assert.equal(table.committed("s-1"), null);
  assert.equal(table.pending(), 1);
  // 串行落表之后两边一致。
  assert.equal(table.drain(), 1);
  assert.equal(table.pending(), 0);
  assert.equal(table.committed("s-1")?.status, "running");
});

test("串行落表按写入顺序逐格进全局表，一次 drain 只走一轮", () => {
  const table = createSessionStatusTable();
  table.write("s-b", { status: "idle" });
  table.write("s-a", { status: "running" });
  table.write("s-c", { status: "awaiting_approval" });
  assert.equal(table.drain(), 3);
  // 全局表键序 = 写入顺序（不是字典序）——落表是 FIFO，不是批量乱写。
  assert.deepEqual(table.committedIDs(), ["s-b", "s-a", "s-c"]);
  assert.equal(table.pending(), 0);
  // 第二次 drain 没有待落表项。
  assert.equal(table.drain(), 0);
});

test("同一会话连续写只落一格，值是最后一次（L1 合并）", () => {
  const table = createSessionStatusTable();
  table.write("s-1", { status: "running" });
  table.write("s-1", { status: "awaiting_approval" });
  table.write("s-1", { approvalCount: 1 });
  assert.equal(table.pending(), 1);
  assert.equal(table.drain(), 1);
  assert.deepEqual(table.committedIDs(), ["s-1"]);
  assert.equal(table.committed("s-1")?.status, "awaiting_approval");
  assert.equal(table.committed("s-1")?.approvalCount, 1);
});

test("write 是合并而不是整行替换：没给的字段保留原值", () => {
  const table = createSessionStatusTable();
  table.writeRows([{ id: "s-1", status: "running", approval_count: 2 }]);
  table.write("s-1", { unread: true });
  table.drain();
  const row = table.committed("s-1");
  assert.equal(row?.status, "running");
  assert.equal(row?.approvalCount, 2);
  assert.equal(row?.unread, true);
});

test("writeRows 直接把目录行落进 L1（一次刷新一次写入路径）", () => {
  const table = createSessionStatusTable();
  table.writeRows([
    { id: "s-1", status: "running" },
    { id: "s-2", status: "awaiting_approval", approval_count: 3 },
    { id: "", status: "running" }, // 无 id 的行不得进表
    null
  ]);
  assert.equal(table.pending(), 2);
  table.drain();
  assert.deepEqual(table.committedIDs(), ["s-1", "s-2"]);
  assert.equal(table.committed("s-2")?.approvalCount, 3);
});

test("prune 只保留在册会话（内存有界，删掉的会话不留行）", () => {
  const table = createSessionStatusTable();
  table.writeRows([{ id: "s-1", status: "running" }, { id: "s-2", status: "idle" }, { id: "s-3", status: "idle" }]);
  table.drain();
  table.prune(["s-1", "s-3"]);
  assert.deepEqual(table.committedIDs(), ["s-1", "s-3"]);
  // prune 也只作用于 L1：未落表的行同样被丢掉。
  table.write("s-9", { status: "running" });
  table.prune(["s-1"]);
  assert.equal(table.read("s-9"), null);
  assert.equal(table.drain(), 0);
});

// ── 渲染形状 ──────────────────────────────────────────────────

test("renderSessionDot 只画语义色点：tone class + 可访问名 + 无动画", () => {
  const html = renderSessionDot({ status: "running" });
  assert.match(html, /class="session-status-dot is-running"/);
  assert.match(html, /data-session-tone="running"/);
  assert.match(html, /role="img"/);
  assert.match(html, /aria-label="进行中"/);
  // 宪法 §1.5：静止行不得有呼吸/循环动画，也不得用布局属性伪造状态。
  assert.doesNotMatch(html, /animation|transform|shimmer|transition/);
});

test("renderSessionDot 对 5 种 tone 各自给出不同的 class 与词", () => {
  const cases = [
    [{ status: "running" }, "running", "进行中"],
    [{ status: "awaiting_approval" }, "awaiting", "等待你的决策"],
    [{ status: "idle", unread: true }, "unread", "已完成，未读"],
    [{ status: "idle", failureKind: "server_unavailable" }, "failed", "执行失败（模型原因）"],
    [{ status: "idle" }, "idle", "空闲"]
  ];
  for (const [facts, tone, label] of cases) {
    const html = renderSessionDot(facts);
    assert.match(html, new RegExp(`is-${tone}"`), tone);
    assert.match(html, new RegExp(`aria-label="${label}"`), label);
  }
});

// ── 未读是正交事实：忙态不得把它整条吞掉（未读 bug 的回归门禁）──────
//
// 颜色优先级（`awaiting > running > failed > unread > idle`）是用户既有裁决，不改；
// 但 tone 只画得了一种颜色，所以"未读"必须走一条**正交**通道：同一个 <span> 上的
// data-session-unread + 可访问名称里的"未读"。否则后台会话跑完但 status 还属忙家族
// （pending 有在跑的下级 / 目录行 status 还没回落）时，未读画出来与 running 一模一样。

test("未读被忙态压住时仍出正交标记：running+unread ≠ running", () => {
  const runningOnly = renderSessionDot({ status: "running" });
  const runningUnread = renderSessionDot({ status: "running", unread: true });
  assert.notEqual(runningUnread, runningOnly, "未读不得因为 tone 被压住就与纯 running 渲染成同一段 HTML");
  assert.match(runningUnread, /data-session-unread="true"/);
  assert.doesNotMatch(runningOnly, /data-session-unread/, "没有未读事实时不得伪造该标记");
  // 颜色本身不变：仍是忙态的蓝（tone 优先级裁决不变）。
  assert.match(runningUnread, /class="session-status-dot is-running"/);
  assert.match(runningUnread, /data-session-tone="running"/);
  // 可访问名称也必须把未读说出来（读屏用户同样分不开）。
  assert.match(runningUnread, /aria-label="进行中 · 未读"/);
});

test("未读与忙态共存：pending+unread 同时是 is-running 与 data-session-unread", () => {
  const html = renderSessionDot({ status: "pending", unread: true });
  // pending（名下有在跑的下级）属于忙家族 → 仍是蓝点。
  assert.match(html, /class="session-status-dot is-running"/);
  // 同时带着未读：两件事实并存，不是二选一。
  assert.match(html, /data-session-unread="true"/);
  // 4 个忙词都走同一条通路。
  for (const status of ["running", "queued", "restoring", "pending"]) {
    assert.match(renderSessionDot({ status, unread: true }), /data-session-unread="true"/, status);
  }
});

test("tone 已经是 unread 时不重复标记（绿点本身就是未读）", () => {
  const html = renderSessionDot({ status: "idle", unread: true });
  assert.match(html, /class="session-status-dot is-unread"/);
  assert.doesNotMatch(html, /data-session-unread/, "tone=unread 已表达未读，不得叠第二份标记");
  assert.match(html, /aria-label="已完成，未读"/);
});

test("sessionToneLabel：忙家族的精确词必须把未读并进可访问名称", () => {
  assert.match(sessionToneLabel({ status: "running", unread: true }), /未读/);
  assert.equal(sessionToneLabel({ status: "running", unread: true }), "进行中 · 未读");
  assert.equal(sessionToneLabel({ status: "pending", unread: true }), "等待中 · 未读");
  assert.equal(sessionToneLabel({ status: "queued", unread: true }), "排队中 · 未读");
  assert.equal(sessionToneLabel({ status: "restoring", unread: true }), "恢复中 · 未读");
  // 没有未读事实时词不变（不得给每一行都挂"未读"）。
  assert.equal(sessionToneLabel({ status: "running", unread: false }), "进行中");
  assert.equal(sessionToneLabel({ status: "running" }), "进行中");
});

// ── 结构门禁：判据只有一处 ─────────────────────────────────────

test("状态点词表与文字 chip 词表互斥（同一状态不同时出现色点与徽标）", () => {
  for (const status of SESSION_DOT_STATUSES) {
    assert.equal(SESSION_CHIP_STATUSES.includes(status), false, `status=${status} 同时被色点与 chip 覆盖`);
  }
  // chip 只剩色点表达不了的词。
  assert.deepEqual([...SESSION_CHIP_STATUSES].sort(), ["archived", "draft"]);
});

test("app.js 的会话行首必须是状态点（不再画与状态无关的 message 图标）", async () => {
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  const lines = app.split("\n");
  // 状态点只在模块里派生一次：渲染层只调用，不自己算颜色。调用点恰好两处——
  // 整行渲染（sessionRow 行首）与当前视图会话的实时点补丁（patchSessionRowDot，
  // 只替换 .session-status-dot，见 session-status-live.test.mjs 的结构门禁）。
  const dotHits = lines.filter(line => line.includes("renderSessionDot("));
  assert.equal(dotHits.length, 2, "renderSessionDot 在 app.js 里应当只有两处调用：sessionRow 行首 + 实时点补丁");
  // 两处都必须是裸调用（不许在渲染层自己拼 tone / label）。
  for (const line of dotHits) {
    assert.match(line, /renderSessionDot\(\{?\s*/, `状态点必须由唯一派生器画出：${line.trim()}`);
  }
  // sessionRow 函数体里不得再有行首 message 图标（置顶星标保留）。
  const start = lines.findIndex(line => line.startsWith("function sessionRow("));
  assert.notEqual(start, -1, "找不到 sessionRow");
  const end = lines.findIndex((line, index) => index > start && line.startsWith("function "));
  const body = lines.slice(start, end === -1 ? undefined : end).join("\n");
  assert.match(body, /renderSessionDot\(/, "整行渲染必须包含状态点");
  assert.doesNotMatch(body, /icon\("message"/, "sessionRow 行首不应再画 message 图标（状态点取代它）");
  assert.match(body, /session-pin-mark/, "置顶星标必须保留");
  // 颜色只在 CSS token 上判：app.js 里不得出现状态色字面量。
  assert.doesNotMatch(app, /--status-(done|failed|info|running)\b/, "语义色只许写在 styles.css");
});

test("styles.css 给 5 种 tone 各自一条只切语义色的规则", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(css, /\.session-status-dot\s*\{/);
  for (const tone of ["running", "awaiting", "unread", "failed", "idle"]) {
    assert.match(css, new RegExp(`\\.session-status-dot\\.is-${tone}\\s*\\{[^}]*background`), tone);
  }
  // 圆点必须用语义色 token，不许写死色值。
  const block = css.slice(css.indexOf(".session-status-dot {"));
  const rules = block.slice(0, block.indexOf("\n\n"));
  assert.doesNotMatch(rules, /#[0-9a-fA-F]{3,6}/, "状态点不得写死色值，必须走 --status-* token");
  // 只允许颜色过渡，不许布局属性参与。
  assert.doesNotMatch(rules, /transition:[^;]*(width|height|margin|padding|top|left)/);
});

test("styles.css：未读与忙态不换色，只叠一条静止的未读光环规则", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  // 语义色归属不变（未读=done 绿、忙态=info 蓝，二者不共用 class 也不共用 token）。
  assert.match(css, /\.session-status-dot\.is-unread\s*\{\s*background:\s*var\(--status-done\)\s*;?\s*\}/);
  assert.match(css, /\.session-status-dot\.is-running\s*\{\s*background:\s*var\(--status-info\)\s*;?\s*\}/);
  // 正交标记规则只有一条，且只读既有 token。
  const marks = css.match(/\.session-status-dot\[data-session-unread="true"\]\s*\{[^}]*\}/g) || [];
  assert.equal(marks.length, 1, `未读正交标记规则应当只有 1 条，现状 ${marks.length} 条`);
  assert.match(marks[0], /box-shadow:\s*0 0 0 2px color-mix\(in srgb, var\(--status-done\) 55%, transparent\)/);
  // 静止：不引入 animation / transition / 循环动画（宪法 §1.5）。
  assert.doesNotMatch(marks[0], /animation|transition|@keyframes/);
  // 括号闭合（避免把后面的 tone 规则吞进同一条规则里）。
  assert.equal((marks[0].match(/\{/g) || []).length, 1);
});
