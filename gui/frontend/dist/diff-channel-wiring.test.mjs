import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { renderPreviewTabsHTML } from "./file-preview.js";

// 这一份测的不是 diff 渲染本身（那是 diff-view.test.mjs），而是 H1 的**接线纪律**：
// 只读 diff 通道的两个落点（审批卡内联 / review chip 的改动弹层）必须共用同一套实现。
// 判据取自 docs/arch/hitl-control-plane.md §H1：「审批卡片与 review chip 共用」——
// 两套 diff 渲染就等于两种行高、两种截断提示、两种 +/- 配色，人得学两遍。

const read = relative => readFile(new URL(`./${relative}`, import.meta.url), "utf8");

test("diff 渲染只有一个出处：仅 app.js 引用 diff-view.js", async () => {
  const diffView = await read("diff-view.js");
  assert.match(diffView, /export function renderDiffHTML/);
  const app = await read("app.js");
  assert.match(app, /from "\.\/diff-view\.js"/);
  // chip 只提供"看 diff"入口，不自己渲染：它不引入 diff 渲染器。
  const chip = await read("file-preview.js");
  assert.equal(chip.includes('from "./diff-view.js"'), false);
  assert.equal(chip.includes("renderDiffHTML"), false);
  // 除了 app.js，其它模块都不许再引 diff-view（再引一份就是第二套渲染的起点）。
  const { readdir } = await import("node:fs/promises");
  const files = (await readdir(new URL(".", import.meta.url))).filter(name => name.endsWith(".js") && name !== "app.js");
  for (const name of files) {
    const source = await read(name);
    assert.equal(source.includes('from "./diff-view.js"'), false, `${name} 不该再引 diff-view.js`);
  }
});

test("审批卡与 review chip 的两个落点都走同一个拉取入口", async () => {
  const app = await read("app.js");
  // 两个落点：卡片内联（#interaction-diff）与改动弹层（#diff-modal-body）。
  assert.match(app, /function renderInteractionDiff/);
  assert.match(app, /function openDiffModal/);
  // 两个落点共用 loadDiffInto（唯一的 Bridge.WorkspaceDiff 调用点）。
  const calls = app.match(/invoke\("WorkspaceDiff"/g) || [];
  assert.equal(calls.length, 1, "diff 通道只允许有一个调用点");
  assert.match(app, /void loadDiffInto\(host, targets/);
  assert.match(app, /void loadDiffInto\(body, list/);
  // 卡片内联与弹层都必须用同一个渲染器。
  assert.equal((app.match(/renderDiffHTML\(/g) || []).length, 1);
});

test("review chip 的改动入口只在路径确有改动时出现", () => {
  const tabs = [{ path: "src/main.go", name: "main.go" }, { path: "notes.md", name: "notes.md" }];
  const withDiff = renderPreviewTabsHTML(tabs, "src/main.go", [], { diffPaths: new Set(["src/main.go"]) });
  assert.match(withDiff, /data-preview-tab-diff="src\/main\.go"/);
  assert.equal(withDiff.includes('data-preview-tab-diff="notes.md"'), false);
  // 未接线（没有改动集合）时不出入口：不做一个点了没反应的按钮。
  const without = renderPreviewTabsHTML(tabs, "src/main.go", []);
  assert.equal(without.includes("data-preview-tab-diff"), false);
  // 入口是按钮而不是新面板：chip 仍然只有一枚（关闭按钮仍在）。
  assert.equal((withDiff.match(/data-preview-tab-close/g) || []).length, 2);
});

test("审批卡容器与改动弹层都在 HTML 里落位", async () => {
  const html = await read("index.html");
  // 卡片内联的 diff 落点（H1 判据：卡片上直接看得到，不用先同意）。
  assert.match(html, /id="interaction-diff"/);
  assert.match(html, /id="diff-modal-body"/);
  assert.match(html, /id="diff-modal-close"/);
  // 两个落点都在 app.js 的元素注册表里（否则 elements[...] 拿到 null，静默不显示）。
  const app = await read("app.js");
  assert.match(app, /"interaction-diff"/);
  assert.match(app, /"diff-modal-body"/);
});
