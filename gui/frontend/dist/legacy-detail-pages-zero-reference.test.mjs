// legacy-detail-pages-zero-reference.test.mjs — R9 第四步：目标 / 团队 / 角色会话三个
// **二级弹窗**改成右栏**详情子页**之后的零引用门禁。
//
// 现场：`#goal-detail-modal` / `#team-page-modal` / `#role-session-modal` 仍是
// `class="modal"` + `role="dialog"` + `aria-modal` 的浮层，app.js 用 `setModal(id, true/false)`
// 开合、Esc / 遮罩点关闭、刷新判据读 `.hidden`。右栏页面体系（right-pages.js）落地后，
// 详情必须是**页面内查看**：源节点搬进 `rightPages.openPage(pageId, ...)` 的页面宿主，
// 关页走 `rightPages.closePage(pageId)`，刷新判据是 `rightPages.isOpen(pageId)`。
//
// 本文件钉住（AGENTS §8 单一实现：开合只有一条路径、可见性只有一个判据）：
//   1. 旧容器 id 在 index.html / app.js / styles.css 中零引用（DOM、样式、逻辑一起退场）；
//   2. 新的详情页源节点存在，且**不再**带 `.modal` / `role="dialog"` / `aria-modal`；
//   3. app.js 只有一个 `openDetailPage` 助手，三个既有入口各调用它一次；
//   4. 开合走 rightPages.openPage / closePage，不再对这三个 id 调 setModal。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");
const [html, app, css] = await Promise.all([read("index.html"), read("app.js"), read("styles.css")]);

// 旧容器 id：改名前是弹窗根节点。零引用是"弹窗语义已删除"的唯一证明。
const LEGACY_IDS = ["goal-detail-modal", "team-page-modal", "role-session-modal"];

// 新的详情页源节点 id：三份源节点常驻 index.html（hidden），打开时搬进页面宿主。
// R9 最后一步又把节点详情与设置页迁成同形的 `.right-detail-source` 源节点；它们
// 各自的零引用门禁在 legacy-node-detail-and-settings-zero-reference.test.mjs。
const PAGE_SOURCES = ["goal-detail-page", "team-page", "role-session-page"];
const PAGE_SOURCE_COUNT = PAGE_SOURCES.length + 2;

test("旧详情弹窗的容器 id 在 index.html / app.js / styles.css 中零引用", () => {
  for (const id of LEGACY_IDS) {
    assert.equal(html.includes(id), false, `index.html 不得再引用旧弹窗 id：${id}`);
    assert.equal(app.includes(id), false, `app.js 不得再引用旧弹窗 id：${id}`);
    assert.equal(css.includes(id), false, `styles.css 不得再引用旧弹窗 id：${id}`);
  }
});

test("三个详情页源节点存在，且没有弹窗语义（.modal / role=dialog / aria-modal）", () => {
  for (const id of PAGE_SOURCES) {
    assert.ok(html.includes(`id="${id}"`), `index.html 缺少详情页源节点：${id}`);
    const tag = html.match(new RegExp(`<div id="${id}"[^>]*>`))?.[0] || "";
    assert.ok(tag, `找不到 ${id} 的开始标签`);
    assert.equal(/class="[^"]*\bmodal\b/.test(tag), false, `${id} 不得再是 .modal 容器`);
    assert.equal(tag.includes('role="dialog"'), false, `${id} 不得再有 role="dialog"`);
    assert.equal(tag.includes("aria-modal"), false, `${id} 不得再有 aria-modal`);
    assert.match(tag, /class="right-detail-source hidden"/, `${id} 必须是 hidden 的 .right-detail-source`);
  }
  // 这五个源节点之外不再有第六个页面壳；弹窗专用的拉伸句柄随弹窗语义一起退场。
  assert.equal((html.match(/class="right-detail-source hidden"/g) || []).length, PAGE_SOURCE_COUNT,
    "详情/页面源节点只有这五个");
});

test("app.js：唯一 openDetailPage 助手，把源节点搬进 rightPages 页面宿主", () => {
  const starts = [...app.matchAll(/function openDetailPage\(/g)];
  assert.equal(starts.length, 1, "openDetailPage 只能有一份实现（第二份就是第二套开合语义）");
  const start = app.indexOf("function openDetailPage(");
  const end = app.indexOf("\nfunction ", start + 1);
  const body = app.slice(start, end > start ? end : undefined);
  assert.match(body, /rightPages\.openPage\(pageId, \{/, "详情页由 rightPages.openPage 打开");
  assert.match(body, /mount:/, "源节点在 mount 里搬进页面宿主");
  assert.match(body, /appendChild\(node\)/, "mount 必须真正移动源节点");
  assert.match(body, /classList\.remove\("hidden"\)/, "打开时移除源节点的 hidden");
  assert.match(body, /setAttribute\("role", "region"\)/, "页面语义：region");
  assert.match(body, /aria-label/, "页面语义：aria-label");
  assert.match(body, /destroy:/, "关页必须归还源节点（不做第二份 DOM）");
  assert.match(body, /classList\.add\("hidden"\)/, "关页后源节点回到 hidden");
  assert.match(body, /closePage\(/, "同一时刻只保留一个详情页：新开先关旧的");
});

test("三个详情页都能从既有入口打开（openDetailPage 的三个调用点）", () => {
  assert.match(app, /openDetailPage\("goal-detail", "goal-detail-page", "目标详情"\)/,
    "openGoalDetail 必须打开 goal-detail 页");
  assert.equal((app.match(/openDetailPage\("goal-detail", "goal-detail-page", "目标详情"\)/g) || []).length, 1,
    "目标详情的打开点只能有一处");
  assert.match(app, /openDetailPage\(\s*teamPagePageId\(top\), "team-page", teamPageTitle\(\{/,
    "openTeamPage 必须按 team:<kind>:<id> 打开团队详情页");
  assert.match(app, /openDetailPage\(\s*roleDetailPageId\(name\), "role-session-page"/,
    "openRoleSessionDetail 必须按 role:<role> 打开角色会话页");
  // 页面 id 的口径复用既有 ref 判据（parseTeamPageRef 的 kind:id），不另写解析。
  assert.match(app, /`team:\$\{top\.ref\}`/, "团队详情页 id = team:<kind>:<id>");
  assert.match(app, /`role:\$\{/, "角色会话页 id = role:<role>");
});

test("开合与刷新走页面：不再 setModal，也不再看 .hidden", () => {
  for (const id of LEGACY_IDS) {
    assert.doesNotMatch(app, new RegExp(`setModal\\(\\s*"${id}"`), `不得再对 ${id} 调 setModal`);
  }
  // 三个关闭函数都改成关页面。
  assert.match(app, /function closeGoalDetail\(\)\s*\{\s*rightPages\.closePage\("goal-detail"\);/,
    "closeGoalDetail 关闭 goal-detail 页面");
  assert.match(app, /function closeTeamPage\(\)[\s\S]{0,400}?rightPages\.closePage\(/,
    "closeTeamPage 关闭团队详情页面");
  assert.match(app, /function closeRoleSessionDetail\(\)[\s\S]{0,200}?rightPages\.closePage\(/,
    "closeRoleSessionDetail 关闭角色会话页面");
  // 可见性判据只有 rightPages.isOpen（刷新 / 重绘 / 数据推进共用一条）。
  assert.match(app, /rightPages\.isOpen\("goal-detail"\)/, "目标详情刷新按页面是否打开判断");
  assert.match(app, /rightPages\.isOpen\(teamPagePageId\(top\)\)/, "团队详情刷新按页面是否打开判断");
  assert.match(app, /rightPages\.isOpen\(roleDetailPageId\(/, "角色会话刷新按页面是否打开判断");
});

test("styles.css：详情源节点是页面段（填满页面），不是遮罩定位", () => {
  assert.ok(css.includes(".right-detail-source"), "styles.css 必须有 .right-detail-source 页面段");
  assert.equal(css.includes("#role-session-modal"), false, "旧遮罩定位规则必须删除");
  const start = css.indexOf(".right-detail-source {");
  assert.ok(start > 0, ".right-detail-source 必须有主规则");
  const block = css.slice(start, css.indexOf("}", start));
  assert.match(block, /flex:\s*1 1 auto/, "详情页填满页面");
  assert.match(block, /min-height:\s*0/, "详情页允许内部滚动");
});
