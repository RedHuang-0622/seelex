// legacy-status-page-zero-reference.test.mjs — R9 零引用门禁（旧「状态」子页 / 右栏项目头）。
//
// 对应 docs/2026-12-11-right-pages-refactor/plan.md §4 的 R9 验收门与 §5 的反孤立门禁：
//   · 旧 `right-tabpanel[data-right-panel="status"]`（状态 / 账户 / 装配端口 / 上下文用量 /
//     工具记录五块折叠区）已被 page-status.js 的「状态」页接替，DOM、渲染链与样式必须
//     零引用——留着就是第二份状态面，页面体系与旧子页会各说一套；
//   · 右栏顶部 `project-heading`（`#project-name` / `#project-root`）已被 composer 的
//     `#composer-project-chip` 接替（R8），项目名只留一个入口，地址不再进界面；
//   · 反向钉子：本批只删 status 一面，工作台 / 资源 / 终端三个旧容器与它们的页面资产
//     必须原样在册——删多了等于把未迁移的能力一起砍掉。
//
// 判据只读三份事实源文件（index.html / app.js / styles.css），不 import app.js：
// app.js 依赖 window，node --test 里起不来（与其它零引用门禁同一手法）。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

// 被删除的旧面板标识。三份文件里每一种引用形态都算命中：
// HTML 的 id 属性、app.js 的 elements 注册键与选择器、CSS 的 id 选择器。
const REMOVED_IDS = [
  "status-panel",
  "project-name",
  "project-root",
  "project-status",
  "account-list",
  "account-count",
  "endpoint-quota-section",
  "context-usage-section",
  "tool-record-section"
];

const FILES = ["index.html", "app.js", "styles.css"];

function referencesIn(name, text, id) {
  const needles = {
    "HTML id": `id="${id}"`,
    "elements 注册": `elements["${id}"]`,
    "id 选择器": `#${id}`
  };
  return Object.entries(needles)
    .filter(([, needle]) => text.includes(needle))
    .map(([kind]) => `${name} 仍含 ${kind}：${needles[kind]}`);
}

test("旧状态面板与右栏项目头在 index.html / app.js / styles.css 中零引用", async () => {
  const texts = Object.fromEntries(await Promise.all(FILES.map(async name => [name, await read(name)])));
  const hits = [];
  for (const id of REMOVED_IDS) {
    for (const name of FILES) hits.push(...referencesIn(name, texts[name], id));
  }
  assert.deepEqual(hits, [], `旧「状态」子页已被 page-status.js 取代，下列引用必须为零：\n${hits.join("\n")}`);
});

test("旧 status 容器与项目头标题区不再有任何宿主标记", async () => {
  const [html, app, css] = await Promise.all(FILES.map(read));
  assert.equal(html.includes('data-right-panel="status"'), false,
    "index.html 不得再有 data-right-panel=\"status\" 的旧状态容器（页面体系由 right-pages.js 渲染）");
  assert.equal(html.includes("project-heading"), false,
    "index.html 不得再有右栏项目头（项目名唯一入口是 composer 的 #composer-project-chip）");
  assert.equal(app.includes('data-right-panel="status"'), false,
    "app.js 不得再按旧 status 容器取样（viewPanels 里那一条随面板删除）");
  assert.equal(css.includes("project-heading"), false, "styles.css 不得再留项目头样式");
  assert.equal(css.includes("project-root"), false, "styles.css 不得再留地址行样式");
});

test("终端页面源节点与项目名新入口原样在册（status / workbench / code 三批已删）", async () => {
  const [html, app] = await Promise.all([read("index.html"), read("app.js")]);
  for (const kept of [
    'id="terminal-panel"',
    'id="composer-project-chip"',
    'id="settings-account-overview"',
    'id="code-split"'
  ]) {
    assert.ok(html.includes(kept), `index.html 缺少保留资产 ${kept}`);
  }
  // 终端已是第七个内置页（2026-12-11）：节点身份保留，但不再以 tabpanel 形态参与 dock。
  const terminalTag = /<div[^>]*id="terminal-panel"[^>]*>/.exec(html)?.[0] || "";
  assert.ok(terminalTag.includes('data-right-panel="terminal"'), "终端面板章节标识保留");
  assert.doesNotMatch(terminalTag, /role="tabpanel"/, "终端不得再是停靠 tabpanel");
  assert.doesNotMatch(terminalTag, /right-tabpanel/, "终端不得再挂停靠子页类");
  // 工作台旧面板已随 R9 删除：它的宿主与分页不再在册。
  for (const retired of ['data-right-panel="workbench"', 'id="workbench-pane-tabs"', 'data-right-panel="code"']) {
    assert.equal(html.includes(retired), false, `旧面板宿主必须删除：${retired}`);
  }
  assert.ok(app.includes("renderComposerProjectChip"), "项目名仍必须由 composer chip 的唯一写入点渲染");
  assert.ok(app.includes('elements["settings-account-overview"]'), "设置页账户总览仍是账户展示的唯一落点");
});
