// horizontal-overflow-gate.test.mjs — 全局横向滚动条门禁（2026-12-18）。
//
// 用户裁决：「全局审查红框出现的横向滚轮支持的问题，我们不欢迎这个布局，并且不要让
// 内容越界，需要做的是自适应布局以及在空间不够的情况下通过省略号省略 tail n 个字」。
//
// 三条契约，全部基于**真实文件内容**（gui/frontend/dist/styles.css），**不造 DOM**：
//
//   ① 外壳滚动容器**只滚纵向**：凡是"内容应该放得下"的滚动容器，overflow-x 必须
//      显式声明且不是 auto|scroll。原先只写 `overflow-y: auto` 的容器，overflow-x 会按
//      CSS 规范计算成 auto（visible 与非 visible 混用时 visible 计算成 auto）——
//      左栏 Role / 联系人列表底部那条横向滚动条就是这么来的（容器 224px / 内容 279px）。
//   ② 省略号契约：列表行与长文本元素带 min-width: 0 / overflow: hidden /
//      text-overflow: ellipsis / white-space: nowrap，完整文案由 title 承载（不删功能）。
//   ③ 白名单：`overflow-x: auto|scroll` 只允许出现在"内容本来就比容器宽"的地方
//      （代码块 / 页签行 / 宽表 / 差异视图 / 窄屏设置导航），新增即红（防回潮）。
//
// 手法：复用 css-constitution-gates.mjs 的 cssRules（同一份解析器，不另写一份）。
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { cssRules } from "./css-constitution-gates.mjs";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

// props 把一条声明体拆成 { 属性: 值 }（同名属性取最后一次声明）。
function props(body) {
  const out = {};
  body.replace(/([a-z-]+)\s*:\s*([^;{}]+)/g, (_, key, value) => {
    out[key] = value.trim();
    return "";
  });
  return out;
}

// selectorList 把规则的选择器拆成单条（styles.css 里有多选择器合并的规则）。
function selectorList(selector) {
  return selector.split(",").map((part) => part.trim()).filter(Boolean);
}

// rulesFor 取出命中该选择器的全部规则（按源码顺序 = 层叠顺序的近似）。
function rulesFor(rules, selector) {
  return rules.filter((rule) => selectorList(rule.selector).includes(selector));
}

// effectiveOverflowX 算某个选择器的**有效** overflow-x：
//   · 规则按源码顺序叠加，后写的覆盖先写的（同特异性下层叠就是这样）；
//   · `overflow` 简写同时写 x 与 y（单值写两轴，两值时前者是 x、后者是 y）；
//   · 没有显式 overflow-x 时，若 overflow-y 是 auto|scroll，则按 CSS 规范
//     overflow-x 由 visible 计算成 auto —— 这正是横向滚动条的来源。
function effectiveOverflowX(rules, selector) {
  let x = null;
  let y = null;
  for (const rule of rulesFor(rules, selector)) {
    const p = props(rule.body);
    if (p.overflow) {
      const parts = p.overflow.split(/\s+/);
      if (parts.length === 1) {
        x = parts[0];
        y = parts[0];
      } else {
        x = parts[0];
        y = parts[1];
      }
    }
    if (p["overflow-x"]) x = p["overflow-x"];
    if (p["overflow-y"]) y = p["overflow-y"];
  }
  if (x === null && (y === "auto" || y === "scroll")) x = "auto";
  return x;
}

// declarationsOf 收集某个选择器上某属性的最后一次取值。
function lastValue(rules, selector, property) {
  let value = null;
  for (const rule of rulesFor(rules, selector)) {
    const found = props(rule.body)[property];
    if (found) value = found;
  }
  return value;
}

// SHELL_CONTAINERS 是"内容应该放得下"的滚动容器：它们只滚纵向。
// 左栏联系人 / Role 列表（用户红框处）在第一位。
const SHELL_CONTAINERS = [
  ".contacts-scroll",
  ".left-page-section",
  ".sessions-section .stack-list",
  ".plugin-management",
  ".settings-pages",
  ".command-results",
  ".inline-suggestions",
  ".new-project-drafts",
  ".composer-file-results",
  ".account-add-card",
  ".dot-ops-grid",
  ".dot-dock-panel",
  ".dot-stage-form-body",
  ".dot-task-strip",
  "#dot-section > .dot-view",
  "#dot-windows",
  "#team-view"
];

// ELLIPSIS_ROWS 是必须带省略号契约的元素：行本体可收缩，文本走尾部省略号。
const ELLIPSIS_ROWS = [
  [".role-entry", ["min-width", "overflow"]],
  [".role-entry-copy", ["min-width", "overflow"]],
  [".role-entry-title", ["overflow", "text-overflow", "white-space"]],
  [".role-entry-id", ["overflow", "text-overflow", "white-space"]]
];

// ALLOWED_HORIZONTAL_SCROLL 是**故意**保留横向滚动的容器：代码块、页签行、宽表、
// 差异视图，以及窄屏下变成横向页签行的设置导航。它们的横向滚动是功能本身。
const ALLOWED_HORIZONTAL_SCROLL = new Set([
  ".message-body .table-wrap",
  ".file-preview-tabs",
  ".git-repo-tabs",
  ".file-preview-plain, .file-preview-code",
  ".file-preview-content.is-markdown pre",
  ".file-preview-content.is-markdown pre.mermaid-source",
  ".plugin-doc-frontmatter pre",
  ".plugin-doc-raw",
  ".settings-nav",
  ".excel-sheets",
  ".conversation-tabs, .right-tabs",
  ".goal-detail-tabs",
  ".terminal-tabs",
  ".diff-body",
  ".right-pages-tabs"
]);

test("外壳滚动容器不再产生横向滚动条（overflow-x 显式且不是 auto|scroll）", async () => {
  const rules = cssRules(await read("styles.css"));
  const offenders = [];

  for (const selector of SHELL_CONTAINERS) {
    const matched = rulesFor(rules, selector);
    if (!matched.length) {
      offenders.push(`${selector}：styles.css 里找不到这条选择器（容器改名了？）`);
      continue;
    }
    const x = effectiveOverflowX(rules, selector);
    if (x === "auto" || x === "scroll") {
      offenders.push(`${selector}：有效 overflow-x = ${x}（内容会撑出横向滚动条）`);
    }
    if (x === null) {
      offenders.push(`${selector}：没有显式声明 overflow-x（只写 overflow-y 时它会计算成 auto）`);
    }
  }

  assert.deepEqual(offenders, [], `外壳滚动容器必须只滚纵向：\n${offenders.join("\n")}`);
});

test("Role 面板自身不产生横向溢出：表单控件与工具条都可收缩", async () => {
  const rules = cssRules(await read("styles.css"));

  for (const selector of [".role-management-pane", ".role-preset-toolbar", ".role-editor-grid", ".role-form-section"]) {
    const x = effectiveOverflowX(rules, selector);
    assert.ok(
      x !== "auto" && x !== "scroll",
      `${selector} 不该声明横向滚动（有效 overflow-x = ${x}）`
    );
  }

  // 预置模板的 <select>：option 文本很长，不加 max-width 就会把工具条撑宽。
  assert.equal(lastValue(rules, ".role-preset-picker select", "max-width"), "100%", "模板选择器必须限宽");
  assert.equal(lastValue(rules, ".role-preset-picker", "min-width").replace(/px$/, ""), "0", "模板选择器容器必须可收缩");
  // 表单控件整体限宽。
  assert.equal(lastValue(rules, ".role-editor-form input", "max-width"), "100%", "输入框必须限宽");
  assert.equal(lastValue(rules, ".role-editor-form select", "max-width"), "100%", "下拉必须限宽");
  assert.equal(lastValue(rules, ".role-editor-form textarea", "max-width"), "100%", "文本域必须限宽");
});

test("列表行具备省略号契约：min-width: 0 + 尾部省略号", async () => {
  const rules = cssRules(await read("styles.css"));

  for (const [selector, properties] of ELLIPSIS_ROWS) {
    for (const property of properties) {
      const value = lastValue(rules, selector, property);
      assert.ok(value !== null, `${selector} 必须声明 ${property}`);
      if (property === "min-width") {
        assert.equal(value.replace(/px$/, ""), "0", `${selector} 的 min-width 必须是 0（网格项的 auto 会撑宽轨道）`);
      }
      if (property === "overflow") {
        assert.equal(value, "hidden", `${selector} 的 overflow 必须是 hidden`);
      }
      if (property === "text-overflow") {
        assert.equal(value, "ellipsis", `${selector} 必须用尾部省略号截断`);
      }
      if (property === "white-space") {
        assert.equal(value, "nowrap", `${selector} 的 white-space 必须是 nowrap`);
      }
    }
  }
});

test("overflow-x: auto|scroll 只允许出现在白名单里（防回潮）", async () => {
  const rules = cssRules(await read("styles.css"));
  const offenders = [];

  for (const rule of rules) {
    const p = props(rule.body);
    if (!/^(auto|scroll)$/.test(p["overflow-x"] || "")) continue;
    const normalized = rule.selector.replace(/\s+/g, " ").trim();
    if (!ALLOWED_HORIZONTAL_SCROLL.has(normalized)) {
      offenders.push(normalized);
    }
  }

  assert.deepEqual(
    offenders,
    [],
    `新增横向滚动容器必须先想清楚：内容放不下就用自适应 + 省略号，不要长出横向滚动条。\n offenders: ${JSON.stringify(offenders)}`
  );
});
