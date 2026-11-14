import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";

import { createGUIClient } from "./client-state.js";
import { canPatchMessageBody, countGenuineArrivals, shouldAnimateEnter } from "./conversation-view.js";

const viewSource = await readFile(new URL("./conversation-view.js", import.meta.url), "utf8");

// ---------------------------------------------------------------------------
// 一、身份换装不入场（闪屏根因，2026-11-14 用户复核报告"对话区域刷新闪屏"）
//
// 收编瞬间：乐观/临时行（turn:*:user）被同文的权威行（message-N）替换——
// **key 换了、内容没变**。render 的 animateEnter 判据原来看"新增 1-2 行"，
// 把这次身份换装也当成"新内容到达"播入场动画：同文行整行淡入替换，用户
// 感知为对话区闪屏。判据（countGenuineArrivals）必须排除"内容与上一帧已有
// 的行完全一致"的换装行——它是同一事实换了身份，不是新到达。
// ---------------------------------------------------------------------------

const PROVISIONAL = { id: "turn:turn-9:user", role: "user", content: "帮我把这段日志分类" };
const AUTHORITY = { id: "message-2", role: "user", content: "帮我把这段日志分类" };
const signaturesOf = messages => new Set(messages.map(m => `${m.role}\u0000${m.content.replace(/\s+/g, " ").trim()}`));

test("同文换 key 的行不算新到达（countGenuineArrivals=0）", () => {
  const previous = signaturesOf([PROVISIONAL]);
  const arrivals = countGenuineArrivals(
    [{ key: AUTHORITY.id, message: AUTHORITY, html: "<div>x</div>" }],
    previous
  );
  assert.equal(arrivals, 0,
    "同文换 key（身份换装）不是新到达——入场动画不得触发");
});

test("shouldAnimateEnter：纯换装帧不入场，真到达帧入场", () => {
  assert.equal(shouldAnimateEnter({ repaintBoundary: false, existingKeyCount: 3, arrivalCount: 0 }),
    false, "0 条真到达（纯换装）不入场——闪屏根因");
  assert.equal(shouldAnimateEnter({ repaintBoundary: false, existingKeyCount: 3, arrivalCount: 2 }),
    true, "1-2 条真到达保留入场动画（既有体验不回退）");
  assert.equal(shouldAnimateEnter({ repaintBoundary: false, existingKeyCount: 3, arrivalCount: 3 }),
    false, "3 条以上批量到达（翻页/换会话）不逐行入场（既有口径）");
  assert.equal(shouldAnimateEnter({ repaintBoundary: true, existingKeyCount: 3, arrivalCount: 1 }),
    false, "会话边界整帧重绘不入场（既有口径）");
});

// 对照组：重复 prompt（同文新行但上一帧没有同文行）是真到达——9f7dcb8a 判例
// 场景下新输入行必须可见且按新到达处理。
test("重复 prompt 的新行是真到达（上一帧无同文行）", () => {
  const previous = signaturesOf([{ role: "user", content: "别的输入" }]);
  const arrivals = countGenuineArrivals(
    [{ key: "message-5", message: { id: "message-5", role: "user", content: "帮我把这段日志分类" }, html: "<div>x</div>" }],
    previous
  );
  assert.equal(arrivals, 1, "上一帧无同文行 → 新到达");
});

// 收尾刷新定谳（2026-11-14 用户复核"最后输出完了依然会有一次刷新"，硬读数
// rk:message:message-2）：用户行的操作按钮块（.message-actions）在流式期是
// "不可编辑"、回合收尾后变"编辑"——这是**内容面状态**，不是行身份。它若参与
// 外壳比较，收尾就会整行 replaceWith（整行重建 = 视觉刷新一次）。
// 判据：actions 块的差异必须走局部 patch；其它外壳差异仍必须整行替换。
test("用户行仅操作按钮可编辑态变化：放行局部 patch，不整行重建", () => {
  const body = text => `<div class="message-body" data-message-body="true">${text}</div><!--/seelex-message-body-->`;
  const actions = editable => `<div class="message-actions" role="group">` +
    `<button data-copy="k" title="复制原文">复制</button>` +
    `<button data-edit-message="k" data-edit-disabled="${editable ? "false" : "true"}" ` +
    `aria-label="${editable ? "编辑这条用户消息并分叉" : "不能编辑：这条消息不能编辑"}">` +
    `<span>${editable ? "编辑" : "不可编辑"}</span></button></div><!--/seelex-message-actions-->`;
  const row = editable => `<article class="message is-user" data-conversation-key="message:message-2">` +
    body("帮我看一下这段日志") + actions(editable) + `</article>`;

  assert.equal(canPatchMessageBody(row(false), row(true)), true,
    "仅 actions 可编辑态变化时必须允许局部 patch（否则收尾整行重建 = 刷新一下）");
  assert.equal(canPatchMessageBody(row(false), row(false).replace('class="message is-user"', 'class="message is-assistant"')), false,
    "角色/外壳类变化必须整行替换");
  assert.equal(canPatchMessageBody(row(false), row(false).replace("<!--/seelex-message-actions-->", "")), false,
    "actions 块从有到无是结构变化，必须整行替换");
  const legacy = `<article class="message is-user">${body("x")}</article>`;
  const legacyNext = `<article class="message is-user">${body("x 增长")}</article>`;
  assert.equal(canPatchMessageBody(legacy, legacyNext), true,
    "无 actions 标记的旧行仍按 body-only 语义可 patch");
});

// 源码断言：render 装配必须用 countGenuineArrivals/shouldAnimateEnter，且
// probe 暴露 animateEnter 供诊断（闪屏报告可对照打点）。
test("render 装配使用换装判据并暴露 probe.animateEnter", () => {
  assert.match(viewSource, /countGenuineArrivals\(/,
    "render 必须经 countGenuineArrivals 计算真到达数");
  assert.match(viewSource, /shouldAnimateEnter\(/,
    "render 必须经 shouldAnimateEnter 决定入场动画");
  assert.match(viewSource, /probe\.animateEnter = animateEnter/,
    "probe 必须暴露 animateEnter（闪屏诊断读数）");
  assert.match(viewSource, /previousMessageSignatures/,
    "上一帧内容指纹必须随帧更新");
});

// ---------------------------------------------------------------------------
// 二、终态兜底宽限窗（瞬态横幅抑制 + 打点）
//
// 终态通知先于最终持久提交是已知竞争窗口（M4 注释）：亚秒级收编是常态。
// 立刻弹横幅把常态变成打扰。横幅只在宽限窗内仍未收编时出现——真停滞
// （QA run2 P1 的 30-50s 迟到）依然如实上报，只是晚 ~1s。
// 打点：terminalReconciles / unsettledShown / terminalToAbsorbMs。
// ---------------------------------------------------------------------------

function bannerSnap(revision, { conversation = [], running = false } = {}) {
  return {
    protocol_version: 1, revision,
    session: { id: "session-grace" },
    conversation, chat: { running }, runtime: {}
  };
}

test("宽限窗内收编到达：不弹横幅，diag 记录收编延迟", async () => {
  const unsettled = [];
  const diags = [];
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls <= 3) {
        // 终态后前三拍：权威行缺席（收编未落地——修复前的单次对账刷在这里
        // 就会弹横幅；宽限重试的第三刷才能等到收编）
        return bannerSnap(calls === 1 ? 1 : 9, { conversation: [], running: false });
      }
      // 第四拍（宽限重试内）：权威行到位
      return bannerSnap(20, {
        conversation: [
          { id: "message-2", role: "user", content: "帮我把这段日志分类", client_msg_ids: ["submit-1"] },
          { id: "message-3", role: "assistant", content: "日志分为三类：…" }
        ],
        running: false
      });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onTurnUnsettled: payload => unsettled.push(payload),
    onDiag: stats => diags.push({ ...stats }),
    terminalReconcileRetries: 2,
    terminalReconcileDelayMs: 5,
    terminalChatWaitMs: 0,
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({ protocol_version: 1, delivery_seq: 1, revision: 2,
    request_id: "turn-b", session_id: "session-grace",
    kind: "turn.started", payload: { turn_id: "turn-b", input: "帮我把这段日志分类" } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 2, revision: 3,
    request_id: "turn-b", session_id: "session-grace",
    kind: "item.delta", payload: { turn_id: "turn-b", delta: "日志分为三类：…" } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 3, revision: 4,
    request_id: "turn-b", session_id: "session-grace",
    kind: "turn.completed", payload: { turn_id: "turn-b" } });

  // 对账已排到链尾：排空链再断言。
  await new Promise(resolve => setTimeout(resolve, 60));

  assert.equal(unsettled.length, 0,
    `宽限窗内收编到达不得弹横幅，实际 ${unsettled.length} 次`);
  const last = diags.at(-1) || {};
  assert.equal(last.unsettledShown || 0, 0, "打点：横幅次数应为 0");
  assert.ok(Number.isFinite(last.terminalToAbsorbMs) && last.terminalToAbsorbMs >= 0,
    "打点：终态→收编延迟应已记录");
  assert.ok((last.terminalReconciles || 0) >= 1, "打点：终态对账次数应 ≥1");
});

test("宽限窗耗尽仍未收编：横幅如实出现一次，diag.unsettledShown=1", async () => {
  const unsettled = [];
  const diags = [];
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      // 始终收编失败（真停滞现场）
      return bannerSnap(calls === 1 ? 1 : 9, { conversation: [], running: false });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onTurnUnsettled: payload => unsettled.push(payload),
    onDiag: stats => diags.push({ ...stats }),
    terminalReconcileRetries: 2,
    terminalReconcileDelayMs: 5,
    terminalChatWaitMs: 0,
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({ protocol_version: 1, delivery_seq: 1, revision: 2,
    request_id: "turn-b", session_id: "session-grace",
    kind: "turn.started", payload: { turn_id: "turn-b", input: "帮我把这段日志分类" } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 2, revision: 3,
    request_id: "turn-b", session_id: "session-grace",
    kind: "item.delta", payload: { turn_id: "turn-b", delta: "日志分为三类：…" } });
  // chat.changed(running=false) 先到（Publish 在 Commit 后）= 提交完成信号。
  await client.handleEvent({ protocol_version: 1, delivery_seq: 3, revision: 4,
    request_id: "turn-b", session_id: "session-grace",
    kind: "chat.changed", payload: { running: false } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 4, revision: 5,
    session_id: "session-grace",
    kind: "turn.completed", payload: { turn_id: "turn-b" } });

  // 对账已排到链尾：排空链再断言。
  await new Promise(resolve => setTimeout(resolve, 60));

  assert.equal(unsettled.length, 1,
    `宽限窗耗尽后横幅应如实出现一次，实际 ${unsettled.length} 次`);
  const last = diags.at(-1) || {};
  assert.equal(last.unsettledShown, 1, "打点：横幅次数应为 1");
});

// 触发时机纪律（2026-11-14 闪屏根因）：turn.completed 先于 Commit 发布，
// chat.changed(running=false) 后于 Commit——对账必须等后者。turn.completed
// 先到时不横幅不误报；chat.changed 到达后一刷即吸收。
test("turn.completed 先到：等 chat.changed 信号，到达即吸收不横幅", async () => {
  const unsettled = [];
  const diags = [];
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      if (calls <= 2) {
        // turn.completed 刚到、Commit 还没落地：快照缺最终行
        return bannerSnap(calls === 1 ? 1 : 9, { conversation: [], running: false });
      }
      // chat.changed 到达后的刷新：最终行已提交，吸收
      return bannerSnap(20, {
        conversation: [
          { id: "message-2", role: "user", content: "帮我把这段日志分类", client_msg_ids: ["submit-1"] },
          { id: "message-3", role: "assistant", content: "日志分为三类：…" }
        ],
        running: false
      });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onTurnUnsettled: payload => unsettled.push(payload),
    onDiag: stats => diags.push({ ...stats }),
    terminalReconcileRetries: 2,
    terminalReconcileDelayMs: 5,
    terminalChatWaitMs: 0,
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({ protocol_version: 1, delivery_seq: 1, revision: 2,
    request_id: "turn-b", session_id: "session-grace",
    kind: "turn.started", payload: { turn_id: "turn-b", input: "帮我把这段日志分类" } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 2, revision: 3,
    request_id: "turn-b", session_id: "session-grace",
    kind: "item.delta", payload: { turn_id: "turn-b", delta: "日志分为三类：…" } });
  // turn.completed 先到（Commit 前）
  await client.handleEvent({ protocol_version: 1, delivery_seq: 3, revision: 4,
    request_id: "turn-b", session_id: "session-grace",
    kind: "turn.completed", payload: { turn_id: "turn-b" } });

  // 对账已排到链尾：排空链再断言。
  await new Promise(resolve => setTimeout(resolve, 60));
  // chat.changed 后到（Publish，Commit 后）——等信号循环应在此后吸收
  await client.handleEvent({ protocol_version: 1, delivery_seq: 4, revision: 5,
    request_id: "turn-b", session_id: "session-grace",
    kind: "chat.changed", payload: { running: false } });

  // 给等待/吸收循环留出时间（terminalChatWaitMs 默认 3s 内 chat.changed 已注入）
  await new Promise(r => setTimeout(r, 50));
  assert.equal(unsettled.length, 0,
    `turn.completed 先到 + chat.changed 到达吸收，不得横幅，实际 ${unsettled.length} 次`);
  const last = diags.at(-1) || {};
  assert.ok(Number.isFinite(last.terminalToAbsorbMs) && last.terminalToAbsorbMs >= 0,
    "打点：终态→收编延迟应已记录");
});

// 吞帧保护：chat.changed(running=false) 超时未到（terminalChatWaitMs 耗尽），
// 宽限流程照常走完并横幅——吞帧不能让"内容未同步"静默。
test("chat.changed 吞帧超时：宽限后横幅如实出现", async () => {
  const unsettled = [];
  let calls = 0;
  const client = createGUIClient({
    loadSnapshot: async () => {
      calls += 1;
      return bannerSnap(calls === 1 ? 1 : 9, { conversation: [], running: false });
    },
    onSnapshot() {},
    onIncremental() {},
    sessionEvents: async () => ({ events: [] }),
    onTurnUnsettled: payload => unsettled.push(payload),
    onDiag() {},
    terminalReconcileRetries: 1,
    terminalReconcileDelayMs: 5,
    terminalChatWaitMs: 0,
    terminalChatWaitMs: 30,
    onError: error => { throw error; }
  });
  await client.refresh();
  await client.handleEvent({ protocol_version: 1, delivery_seq: 1, revision: 2,
    request_id: "turn-b", session_id: "session-grace",
    kind: "turn.started", payload: { turn_id: "turn-b", input: "帮我把这段日志分类" } });
  await client.handleEvent({ protocol_version: 1, delivery_seq: 2, revision: 3,
    request_id: "turn-b", session_id: "session-grace",
    kind: "item.delta", payload: { turn_id: "turn-b", delta: "日志分为三类：…" } });
  // 只有 turn.completed，chat.changed 永不到（吞帧现场）
  await client.handleEvent({ protocol_version: 1, delivery_seq: 3, revision: 4,
    request_id: "turn-b", session_id: "session-grace",
    kind: "turn.completed", payload: { turn_id: "turn-b" } });

  // 对账在链尾轮询（chatWaitMs=30 后宽限重试）：排空链（含轮询+重试）再断言。
  await new Promise(resolve => setTimeout(resolve, 400));

  assert.equal(unsettled.length, 1,
    `chat.changed 吞帧超时后横幅应出现（吞帧保护），实际 ${unsettled.length} 次`);
});
