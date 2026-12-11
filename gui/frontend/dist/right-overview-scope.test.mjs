import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { BUILTIN_PAGES, isBuiltinPage } from "./right-pages.js";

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
  assert.ok(html.includes('data-dot-jump="dot-todo"'), "工作台页 Todo 必须是 dot-todo 跳转");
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
  assert.ok(app.includes("handleDotDockJump("), "dot-todo 跳转分支");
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

// D2：浮岛直达新页面——所有 data-right-jump 必须解析为 right-pages.js 注册表里
// 的页面 id；旧子页形式（workbench:subagent / code:changes / terminal / status:xxx）
// 一律不再被解析。判据只认注册表，不在测试里另存一份页面清单。
test("浮岛 data-right-jump 全部解析为新页面 id，不得再指向旧子页", async () => {
  const html = await readFile(join(DIR, "index.html"), "utf8");
  const overview = await readFile(join(DIR, "right-overview.js"), "utf8");
  const targets = new Set();
  for (const source of [html, overview]) {
    for (const match of source.matchAll(/data-right-jump="([^"]+)"/g)) targets.add(match[1]);
  }
  assert.ok(targets.size > 0, "浮岛没有 data-right-jump，判据失效");
  for (const target of targets) {
    assert.ok(
      isBuiltinPage(target),
      `data-right-jump="${target}" 不是新页面 id；只能是 ${BUILTIN_PAGES.map(page => page.id).join(" / ")}`
    );
    assert.ok(!target.includes(":"), `data-right-jump="${target}" 仍是旧子页形式`);
  }
  // 终端是第七个内置页（2026-12-11），入口保留裸属性 data-right-terminal
  // （不占用 data-right-jump），但路由同样落到页面注册表。
  assert.ok(html.includes("data-right-terminal"), "终端入口必须保留，但不占用 data-right-jump");
  assert.ok(isBuiltinPage("terminal"), "终端必须是注册表里的内置页");
});

test("Dot 概览行只走 data-dot-jump，不混入页面路由", async () => {
  const html = await readFile(join(DIR, "index.html"), "utf8");
  const app = await readFile(join(DIR, "app.js"), "utf8");
  for (const match of html.matchAll(/data-dot-jump="([^"]+)"/g)) {
    assert.ok(["dot-todo", "dot-workers"].includes(match[1]), `未知 dot 跳转：${match[1]}`);
  }
  assert.ok(app.includes("[data-dot-jump]"), "app.js 必须接线 data-dot-jump");
});

test("app.js 的路由判据收敛到 right-pages.js，不保留旧子页跳转分支", async () => {
  const app = await readFile(join(DIR, "app.js"), "utf8");
  assert.ok(app.includes("resolveRightPage("), "浮岛跳转必须经 right-pages.js 的 resolvePage");
  assert.ok(!app.includes('targetSpec === "workbench:subagent"'), "不得保留旧子页精确匹配");
  assert.ok(!app.includes('split(":")'), "不得再按冒号拆旧子页 id");
});
