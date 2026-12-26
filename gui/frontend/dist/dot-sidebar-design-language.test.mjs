// dot-sidebar-design-language.test.mjs — Dot / Contacts 左栏与中栏设计语言统一门禁。
// 验证与 WorkerAgent（right-pages.js）一致的现代交互范式：
//   1) 中栏可关闭页签（×）+ 起始引导（全关或点 + 兜底，支持搜索与随时重新打开）；
//   2) Dots 置顶首屏 + 分组头右侧对齐「+」创建入口（移除独立大按钮栏）；
//   3) Role 分类条收敛为单行横向可滚胶囊条 + 现代 4px 细滚动条；
//   4) 窄栏行去冗余（柔和无框选中态 + 轻量微徽标）；
//   5) 动态 eyebrow（通讯录 / Dot 工作台）+ Agent 工作台内联 Dot 快捷切换条。
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { cssRules } from "./css-constitution-gates.mjs";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

test("Dot / Contacts 中栏具备可关闭页签条（×）与起始引导（起始引导可重新打开已关页）", async () => {
  const [html, app] = await Promise.all([read("index.html"), read("app.js")]);

  // HTML 宿主结构复用 right-pages 现代页签与引导容器。
  assert.ok(html.includes('id="dot-stage-bar"') && html.includes("right-pages-bar dot-stage-bar"), "中栏缺少页签顶栏 #dot-stage-bar");
  assert.ok(html.includes('id="dot-stage-tabs"') && html.includes("right-pages-tabs scroll-edges-x dot-stage-tabs"), "中栏缺少页签容器 #dot-stage-tabs");
  assert.ok(html.includes('id="dot-stage-guide-btn"'), "中栏缺少「+ / 起始引导」入口按钮");
  assert.ok(html.includes('id="dot-stage-guide"') && html.includes("dot-stage-guide right-pages-guide"), "中栏缺少 Dot 起始引导宿主 #dot-stage-guide");

  // JS 控制器实现开页、关页（×）、全关回落起始引导、以及从引导重新打开 Dot/Role/群聊/新建页。
  assert.ok(app.includes("function openDotStageTab("), "缺少 openDotStageTab");
  assert.ok(app.includes("function closeDotStageTab("), "缺少 closeDotStageTab");
  assert.ok(app.includes("function showDotStageGuide("), "缺少 showDotStageGuide");
  assert.ok(app.includes("right-page-tab-close") && app.includes("data-dot-stage-close"), "页签必须带 × 关闭按钮");
  assert.ok(app.includes("function renderDotStageGuide("), "缺少 Dot 起始引导渲染函数");
  for (const needle of [
    'data-dot-guide-action="create-dot"',
    'data-dot-guide-action="create-role"',
    'data-dot-guide-action="create-group"',
    'data-dot-guide-action="workbench"',
    "data-dot-guide-dot=",
    "data-dot-guide-role=",
    "data-dot-guide-group=",
    "data-dot-guide-search"
  ]) {
    assert.ok(app.includes(needle), `起始引导缺少可重开/搜索契约：${needle}`);
  }
});

test("通讯录左栏：Dots 置顶首屏、移除独立大条、三分组头右侧对齐 + 创建入口", async () => {
  const html = await read("index.html");
  const contactsStart = html.indexOf('id="left-page-contacts"');
  const contactsEnd = html.indexOf('id="left-page-dots"');
  assert.ok(contactsStart > 0 && contactsEnd > contactsStart, "找不到 #left-page-contacts 区块");
  const contactsHtml = html.slice(contactsStart, contactsEnd);

  assert.ok(!contactsHtml.includes("contacts-manage-bar"), "笨重的独立「新建 Dot（通讯录管理）」大条必须移除");
  const dotIdx = contactsHtml.indexOf('id="dot-section"');
  const groupIdx = contactsHtml.indexOf('id="contacts-groups-section"');
  const roleIdx = contactsHtml.indexOf('id="role-section"');
  assert.ok(dotIdx > 0 && groupIdx > dotIdx && roleIdx > groupIdx, "Dots 联系人必须是 #left-page-contacts 的第一个首屏分组");

  // 三个分组头都有右侧对齐的 + 创建按钮。
  for (const id of ["new-dot", "new-contact-group", "new-role"]) {
    assert.ok(contactsHtml.includes(`id="${id}"`), `分组头缺少右侧 + 创建按钮 #${id}`);
  }
});

test("Role 分类筛选收敛为单行横向可滚胶囊条，且滚动条采用现代 4px 细条无箭头", async () => {
  const css = await read("styles.css");
  const rules = cssRules(css);

  const roleBarRules = rules.filter(r => r.selector.trim() === ".role-category-bar");
  assert.ok(roleBarRules.length > 0, "styles.css 缺少 .role-category-bar");
  const roleBarBody = roleBarRules.map(r => r.body).join("\n");
  assert.match(roleBarBody, /flex-wrap\s*:\s*nowrap/, ".role-category-bar 必须是单行 flex-wrap: nowrap");
  assert.doesNotMatch(roleBarBody, /flex-wrap\s*:\s*wrap\b/, ".role-category-bar 不得退回多行换行墙");
  assert.match(roleBarBody, /scrollbar-width\s*:\s*thin/, ".role-category-bar 应使用 thin 细滚动条");

  const chipRules = rules.filter(r => r.selector.trim() === ".role-cat-chip");
  const chipBody = chipRules.map(r => r.body).join("\n");
  assert.match(chipBody, /white-space\s*:\s*nowrap/, ".role-cat-chip 必须禁止文字换行");
  assert.match(chipBody, /flex\s*:\s*none/, ".role-cat-chip 必须 flex: none 不被挤压");

  assert.ok(css.includes(".contacts-scroll::-webkit-scrollbar-button"), "必须隐藏复古滚动条上下箭头");
  assert.ok(css.includes(".role-category-bar::-webkit-scrollbar-button"), "Role 分类条必须隐藏复古滚动条箭头");
});

test("窄栏列表行采用柔和无框选中高亮（var(--hl-fill)）与轻量微徽标", async () => {
  const css = await read("styles.css");
  const rules = cssRules(css);

  const roleSelected = rules.filter(r => r.selector.trim() === ".role-entry.selected").map(r => r.body).join("\n");
  assert.match(roleSelected, /background\s*:\s*var\(--hl-fill\)/, ".role-entry.selected 必须使用柔和 --hl-fill 高亮");
  assert.match(roleSelected, /border-color\s*:\s*transparent/, ".role-entry.selected 不得使用生硬实线外框");

  const dotSelected = rules.filter(r => r.selector.trim() === ".dot-row.is-selected").map(r => r.body).join("\n");
  assert.match(dotSelected, /background\s*:\s*var\(--hl-fill\)/, ".dot-row.is-selected 必须使用 --hl-fill 高亮");

  const compactPolicy = rules.filter(r => r.selector.trim() === ".role-entry .role-policy-chip").map(r => r.body).join("\n");
  assert.match(compactPolicy, /border\s*:\s*0/, "列表行内的读写/只读徽标必须去边框轻量展示");
});

test("动态 Eyebrow 文案与 Agent 工作台内联 Dot 快捷切换条已完整接线", async () => {
  const [html, app] = await Promise.all([read("index.html"), read("app.js")]);

  assert.ok(html.includes('id="task-list-eyebrow"'), "左栏标题眉需要 id=task-list-eyebrow 以支持动态文案");
  assert.ok(app.includes("LEFT_PAGE_EYEBROWS"), "app.js 缺少 LEFT_PAGE_EYEBROWS 映射");
  assert.ok(app.includes('contacts: "通讯录"') && app.includes('dots: "Dot 工作台"'), "eyebrow 必须随通讯录/Dot 工作台动态切换");

  assert.ok(html.includes('id="dot-workbench-picker"'), "Agent 工作台左栏缺少内联 Dot 快捷切换条 #dot-workbench-picker");
  assert.ok(app.includes("function renderDotWorkbenchPicker("), "app.js 缺少 renderDotWorkbenchPicker");
  assert.ok(app.includes("data-dot-picker-id") && app.includes("data-dot-picker-new"), "内联切换条必须支持点击切 Dot 与空态新建 Dot");
});
