// async-notice.test.mjs — 「作业完成通知」在呈现层被忽略的判据与接线（用户口径 2026-12）。
//
// 现场：后台作业 / 子代理作业跑到终态时，application/execution 的
// CompletionApplication 会用 SubmitConversation 往会话里写一条 **role=user** 的消息
// （application/execution/completion.go 的 asyncCompletionPrompt）。它长得像用户发言，
// 于是对话区冒出一个「你」的气泡、会话标题 / 目标文本也被它顶掉——用户在界面上
// 看到的就是一堆"提醒"，而他要求的是：这类提醒前端忽略掉。
//
// 但不能删这条消息（agent 靠它才知道作业终态），所以本文件钉的是**呈现层的忽略**：
//   1) 判据本身（async-notice.js）：两种前缀 + `- handle:` 结构，且不误伤真人的话；
//   2) 对话区不画用户气泡（components.js buildConversationItems），其它消息不受影响；
//   3) 不给「编辑重发」这组动作；
//   4) 不抢会话标题（sidebar.js）、不当目标文本（app.js latestUserInput）。
//
// 跨端同源那一半（Go 常量 ↔ 本文件里的两串文案）由 Go 侧的
// application/execution/async_notice_contract_test.go 钉住。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { ASYNC_NOTICE_PREFIXES, asyncNoticeText, isAsyncCompletionNotice } from "./async-notice.js";
import { buildConversationItems, renderConversationModel } from "./components.js";
import { sessionTitleFromMessages } from "./sidebar.js";

// 下面两个造法与 Go 侧 asyncCompletionPrompt 的输出同形（逐行照抄现场，别"简化"）。
function childNotice(handle = "s-child-9") {
  return [
    ASYNC_NOTICE_PREFIXES[0],
    `- handle: ${handle}（kind=child_session）`,
    "- 状态: done",
    "- 作业: 调研模块 A",
    `取回全文用 job_output(handle="${handle}")（缺省非消费，consume:true 才推进游标）；确认不需要了用 job_close(handle="${handle}") 归档（归档不删正文）。`,
  ].join("\n");
}

function jobNotice(handle = "job-7") {
  return [
    ASYNC_NOTICE_PREFIXES[1],
    `- handle: ${handle}（kind=process）`,
    "- 状态: done · exit=0",
    "- 作业: build",
    `取回全文用 job_output(handle="${handle}")（缺省非消费，consume:true 才推进游标）；确认不需要了用 job_close(handle="${handle}") 归档（归档不删正文）。`,
  ].join("\n");
}

// ── 1. 判据：两种通知都认 ─────────────────────────────────────────────────
test("判据认出两种作业完成通知（子代理 / 后台作业）", () => {
  assert.equal(isAsyncCompletionNotice(childNotice()), true, "子代理通知必须被认出来");
  assert.equal(isAsyncCompletionNotice(jobNotice()), true, "后台作业通知必须被认出来");
  // 消息对象形态（快照里的行）与裸正文形态都认。
  assert.equal(isAsyncCompletionNotice({ role: "user", content: childNotice() }), true);
  assert.equal(isAsyncCompletionNotice(jobNotice("j2")), true, "换 handle 不影响判据");
});

test("判据是「前缀 + 结构」两条同时成立，缺一不认", () => {
  // 只有前缀、正文里没有 `- handle:` 结构行 —— 像人在说话，不认。
  assert.equal(isAsyncCompletionNotice(`${ASYNC_NOTICE_PREFIXES[1]}\n我想问一下这个是什么意思？`), false);
  // 只有结构行、首行不是通知前缀 —— 人写的表格，不认。
  assert.equal(isAsyncCompletionNotice("- handle: my-note\n- 状态: done"), false);
  // 前缀不在首行（人被引用了半句）。
  assert.equal(isAsyncCompletionNotice(`关于这句：${ASYNC_NOTICE_PREFIXES[0]}\n${childNotice()}`), false);
});

test("判据不误伤真人的话", () => {
  for (const content of [
    "",
    "真的吗",
    "后台作业已完成了吗？",
    "我刚看到「后台作业已完成，请取回结果并继续：」这句，是谁发的？",
    "- handle: 这个字段是什么意思",
    "handle: job-7",
  ]) {
    assert.equal(isAsyncCompletionNotice(content), false, `不该命中：${JSON.stringify(content)}`);
  }
});

test("判据对畸形入参容错（null / 数字 / 数组 / Map / 空对象都不抛，返回 false）", () => {
  for (const value of [null, undefined, 0, 42, true, {}, [], [childNotice()], () => {}, Symbol("x")]) {
    assert.equal(isAsyncCompletionNotice(value), false, `畸形入参必须安静地返回 false：${String(value?.toString?.() ?? value)}`);
  }
  // 数组不取首元素：误把整份 messages 传进来时不能拿第一条冒充"这一条"。
  assert.equal(asyncNoticeText([childNotice()]), "");
  // Map 形态按 content / text 取正文（payload 表同族写法）。
  assert.equal(isAsyncCompletionNotice(new Map([["content", jobNotice()]])), true);
  // 对象读 content，回退 text（快照里两种键都在用）。
  assert.equal(isAsyncCompletionNotice({ text: childNotice() }), true);
  // 前后空白 / BOM 不影响首行判定。
  assert.equal(isAsyncCompletionNotice(`\uFEFF\n  ${jobNotice()}`), true);
});

// ── 2. 对话区：不画用户气泡，别的消息一条不少 ──────────────────────────────
test("对话区不画通知的用户气泡（buildConversationItems 跳过它）", () => {
  const messages = [
    { id: "u1", role: "user", content: "把 build 跑起来" },
    { id: "notice", role: "user", content: jobNotice() },
    { id: "a1", role: "assistant", content: "已经跑了，等它结束。" },
  ];
  const items = buildConversationItems(messages);
  const keys = items.map(item => item.key);
  assert.deepEqual(keys, ["message:u1", "message:a1"], "通知那一行不进对话区，真人的两条照旧");
  assert.equal(items.some(item => item.message?.id === "notice"), false);
  // 原始消息数组一个字没动（转录/快照仍带它）。
  assert.equal(messages.length, 3, "过滤只发生在渲染行上，不改快照里的消息数组");
});

test("渲染模型里通知侧不产出任何用户气泡，真人消息的动作面照旧完好", () => {
  const html = renderConversationModel([
    { id: "notice", role: "user", content: childNotice() },
    { id: "u2", role: "user", content: "继续", editable: true, event_seq: 12 },
  ]).items.map(item => item.html).join("");
  assert.equal(html.includes("子代理作业已完成"), false, "通知正文不得出现在对话区");
  assert.equal(html.includes("message:notice"), false, "通知那一行的 key 不得入 DOM 键");
  assert.match(html, /data-conversation-key="message:u2"/, "真人用户行照旧渲染");
  assert.match(html, /data-edit-message="message:u2"/, "真人用户行的「编辑并分叉发送」必须还在");
  assert.match(html, /data-copy="message-copy:message:u2"/, "复制动作必须还在");
});

test("通知被跳过不打断前后块的邻接与工具域（它不进 grouped 列表）", () => {
  const items = buildConversationItems([
    { id: "t1", role: "tool", tool: { id: "c1", name: "bash", arguments: "{}", status: "success", result: "ok" } },
    { id: "notice", role: "user", content: jobNotice() },
    { id: "t2", role: "tool", tool: { id: "c2", name: "bash", arguments: "{}", status: "success", result: "ok" } },
  ]);
  assert.deepEqual(items.map(item => item.key), ["tool:c1", "tool:c2"], "两次工具调用仍是相邻两行（通知不插队）");
});

// ── 3. 不给「编辑重发」：components.js 的动作面里有一道同源兜底 ─────────────
test("renderUserMessageActions 对通知行返回空（兜底那道，判据同一份）", async () => {
  const source = await readFile(new URL("./components.js", import.meta.url), "utf8");
  const start = source.indexOf("function renderUserMessageActions(message, key, payloads) {");
  assert.ok(start > 0, "components.js 必须仍有 renderUserMessageActions");
  const body = source.slice(start, source.indexOf("// messageRoleClass", start));
  assert.match(body, /isAsyncCompletionNotice\(message\)\)\s*return ""/, "通知行不生成复制 / 编辑动作");
  assert.match(body, /if \(message\?\.role !== "user"\) return "";/, "非用户行仍按原判据退出（顺序不得颠倒）");
});

// ── 4. 会话标题与目标文本不被通知顶掉 ─────────────────────────────────────
test("sessionTitleFromMessages 跳过通知，取第一条真人发言", () => {
  assert.equal(sessionTitleFromMessages([
    { role: "user", content: childNotice() },
    { role: "user", content: "\n把子任务收口一下\n第二行" },
  ]), "把子任务收口一下");
  assert.equal(sessionTitleFromMessages([{ role: "user", content: jobNotice() }]), "", "只有通知时宁可为空（走 sessionDisplayTitle 兜底）");
});

test("app.js 的 latestUserInput 也跳过通知（目标文本不被通知正文顶掉）", async () => {
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  assert.match(app, /import \{[^}]*isAsyncCompletionNotice[^}]*\} from "\.\/async-notice\.js"/, "判据从共享模块导入，不写字面量");
  const start = app.indexOf("function latestUserInput(snapshot)");
  assert.ok(start > 0, "app.js 必须仍有 latestUserInput");
  const body = app.slice(start, app.indexOf("\n}", start));
  assert.match(body, /!isAsyncCompletionNotice\(message\)/, "通知行不参与「最近用户输入」");
  assert.match(body, /message\?\.role === "user"/, "仍只看 role=user");
  assert.match(body, /String\(message\.content\)\.trim\(\)/, "仍跳过空正文");
});
