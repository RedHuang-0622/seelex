import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

// right-overview-scope.test.mjs —— 右栏概览「工作台与管辖」的**两份清单不共用**判据
// （2026-11-30 用户口径）：
//   · 聊天页（tasks）：Todo / 子代理 / 后台任务——工程会话自己的工作台与管辖；
//     不得出现「Dot 指针」，也不出现「状态与用量」（状态只在右栏状态页提供）。
//   · Agent 工作台页（dots）：Dot 指针（workeragent 会话）+ 本 Dot 的 Todo；
//     不出现子代理/后台任务（那是 workeragent 的活）。
// 判据落在 index.html 的 data-overview-scope 与 app.js 的 applyOverviewScope。

const DIR = dirname(fileURLToPath(import.meta.url));

function scopeRows(html, scope) {
  const rows = [];
  for (const match of html.matchAll(/<button[^>]*data-overview-scope="([a-z]+)"[^>]*>([\s\S]*?)<\/button>/g)) {
    if (match[1] !== scope) continue;
    const label = /right-overview-label">([^<]*)</.exec(match[2]);
    rows.push(label ? label[1] : "?");
  }
  return rows;
}

test("聊天页概览：只有 Todo / 子代理 / 后台任务，没有 Dot 指针与状态与用量", async () => {
  const html = await readFile(join(DIR, "index.html"), "utf8");
  assert.deepEqual(scopeRows(html, "tasks"), ["Todo", "子代理", "后台任务"]);
  // 概览里不得再有「状态与用量」这一行（注释里提到不算，判据是行的展示标签）。
  assert.ok(
    !html.includes('right-overview-label">状态与用量<'),
    "概览不得再有「状态与用量」入口（状态只在右栏状态页提供）"
  );
});

test("Agent 工作台页概览：只有 Dot 指针（workeragent）与本 Dot 的 Todo", async () => {
  const html = await readFile(join(DIR, "index.html"), "utf8");
  assert.deepEqual(scopeRows(html, "dots"), ["Dot 指针", "Todo"]);
  // Dot 指针必须标明它代表 workeragent 会话；Todo 必须标明是本 Dot 的。
  assert.ok(html.includes("workeragent 会话"), "Dot 指针需要标注 workeragent 语义");
  assert.ok(html.includes(">本 Dot<"), "工作台页 Todo 需要标注「本 Dot」");
  // 工作台页的 Todo 走专用跳转（先切回 Dot master 会话再开 Todo 子页）。
  assert.ok(html.includes('data-right-jump="dot-todo"'), "工作台页 Todo 必须是 dot-todo 跳转");
});

test("作用域切换是唯一判据，且在两处页面切换时被调用", async () => {
  const app = await readFile(join(DIR, "app.js"), "utf8");
  assert.ok(app.includes("function applyOverviewScope("), "必须有 applyOverviewScope 唯一判据");
  assert.ok(
    app.includes("applyOverviewScope(active)"),
    "showLeftPage 里必须调用 applyOverviewScope(active)——否则切页不清清单"
  );
  assert.ok(
    app.includes('row.dataset.overviewScope !== scope'),
    "判据必须比对 data-overview-scope（不得在别处另写一份）"
  );
  // dot-todo 跳转要先回 Dot master 会话，否则读到 workeragent 的待办。
  assert.ok(app.includes('targetSpec === "dot-todo"'), "dot-todo 跳转分支");
  assert.ok(
    app.includes("master_session_ref?.session_id"),
    "dot-todo 必须解析选中 Dot 的 master 会话"
  );
});

test("左侧导航：Agent 工作台用 group 图标且标签与页名一致", async () => {
  const html = await readFile(join(DIR, "index.html"), "utf8");
  const nav = /<button[^>]*data-left-page="dots"[^>]*>([\s\S]*?)<\/button>/.exec(html);
  assert.ok(nav, "未找到 dots 导航项");
  assert.ok(nav[1].includes('data-icon="team"'), "Agent 工作台图标应为 team（线框集内的人群字形）");
  assert.ok(nav[1].includes("Agent 工作台"), "导航文案应与左页标题一致（不再叫 Dots）");
});
