// legacy-node-detail-and-settings-zero-reference.test.mjs — R9 最后一步：
// 节点详情（子代理）与设置从二级弹窗改成右栏页面之后的零引用 + 单一实现门禁。
//
// 现场：`#node-detail-modal` / `#settings-modal` 是 `class="modal"` +
// `role="dialog"` + `aria-modal` 的浮层，app.js 用 `setModal(id, true/false)`
// 开合、Esc / 遮罩点关闭。R9 把它们改成**详情子页**：
//   · 源节点常驻 index.html（`.right-detail-source hidden`），打开时搬进
//     rightPages 的页面宿主；
//   · 节点详情经唯一助手 `openDetailPage`（与其他详情页同一条路径）；
//   · 设置经 `showRightPage("settings")` 进入页面，控制器仍只有 app.js 的
//     `createSettingsViewController` 一份，page-settings.js 只移动既有节点。
//
// 本文件钉住：
//   1. 旧弹窗 id 在 index.html / app.js / styles.css / page-settings.js 中零引用；
//   2. 新容器是 `.right-detail-source`，没有 `.modal` / role=dialog / aria-modal；
//   3. 打开走 openDetailPage / showRightPage，不再对二者 setModal；
//   4. 设置控制器仍只有一份（页面模块不 import settings-view、不新建控制器）。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

const [html, app, css, pageSettings] = await Promise.all([
  read("index.html"),
  read("app.js"),
  read("styles.css"),
  read("page-settings.js")
]);

const LEGACY_IDS = ["node-detail-modal", "settings-modal"];
const PAGE_IDS = ["node-detail-page", "settings-page"];

test("旧弹窗 id 在 index.html / app.js / styles.css / page-settings.js 中零引用", () => {
  for (const [name, source] of [["index.html", html], ["app.js", app], ["styles.css", css], ["page-settings.js", pageSettings]]) {
    for (const legacy of LEGACY_IDS) {
      assert.equal(source.includes(legacy), false, `${name} 不得再引用旧弹窗 id：${legacy}`);
    }
  }
});

test("新容器是右栏详情子页源节点，且没有弹窗语义", () => {
  for (const id of PAGE_IDS) {
    const tag = html.match(new RegExp(`<div id="${id}"[^>]*>`))?.[0] || "";
    assert.ok(tag, `index.html 缺少页面源节点：${id}`);
    assert.match(tag, /class="right-detail-source hidden"/, `${id} 必须是 hidden 的 .right-detail-source`);
    assert.equal(/class="[^"]*\bmodal\b/.test(tag), false, `${id} 不得再是 .modal 容器`);
    assert.equal(tag.includes('role="dialog"'), false, `${id} 不得再有 role="dialog"`);
    assert.equal(tag.includes("aria-modal"), false, `${id} 不得再有 aria-modal`);
    assert.equal(tag.includes("aria-labelledby"), false, `${id} 不得再有 aria-labelledby`);
  }
});

test("节点详情经 openDetailPage 打开、经 rightPages.closePage 关闭，不再 setModal", () => {
  // 唯一助手 + 页面 id 由 nodeKey 稳定生成（同一 surface 单实例互斥）。
  assert.match(app, /function openNodeDetail\(/, "openNodeDetail 必须保留");
  assert.match(app, /openDetailPage\(\s*nodeDetailPageId\(nodeKey\),\s*"node-detail-page",\s*(?:"子代理详情"|detailTitle)\s*\)/,
    "节点详情必须走唯一 openDetailPage 助手");
  assert.match(app, /function nodeDetailPageId\(/, "页面 id 只能由一处生成");
  assert.match(app, /`node:\$\{/, "节点详情页 id = node:<key>");
  assert.match(app, /function closeNodeDetail\(\)[\s\S]{0,900}?rightPages\.closePage\(/, "closeNodeDetail 必须关页面");
  assert.doesNotMatch(app, /setModal\(\s*"node-detail-modal"/, "不得再对节点详情调 setModal");
  // 可见性 / 轮询 / 代次判据统一收敛到一个 helper（rightPages.isOpen）。
  assert.match(app, /function nodeDetailPageOpen\(\)[\s\S]{0,200}?rightPages\.isOpen\(/,
    "页面是否打开只能由 rightPages.isOpen 判定");
  assert.match(app, /nodeDetailPageOpen\(\)/, "轮询与刷新必须使用页面打开判据");
  // Plan DSL / 子代理树的数据逻辑仍在（只换宿主，不重写）。
  assert.match(app, /renderNodeDetail\(/, "Plan DSL 详情渲染必须保留");
  assert.match(app, /bindNodeDetailTabs\(/, "详情标签接线必须保留");
  assert.match(app, /SubagentSessionDetail/, "详情数据面端口调用必须保留");
});

test("设置经 showRightPage('settings') 打开，关闭走 closePage，入口不再 setModal", () => {
  assert.match(app, /showRightPage\("settings"\)/, "设置必须作为页面打开");
  assert.match(app, /function closeSettings\(\)\s*\{\s*rightPages\.closePage\("settings"\);/,
    "closeSettings 必须关闭设置页");
  assert.doesNotMatch(app, /setModal\(\s*"settings-modal"/, "不得再对设置调 setModal");
  // 顶栏点击一次 = 打开/激活设置页；再次点击复用同一页面与控制器。
  assert.match(app, /elements\["settings-button"\]\.addEventListener\("click", openSettings\)/,
    "顶栏设置键仍只有 openSettings 一条入口");
  assert.match(app, /function openSettings\(\)[\s\S]{0,400}?showRightPage\("settings"\)/,
    "openSettings 必须先路由到设置页");
  // 设置页的就绪（控制器装配 + 读数）只有一份：ensureSettingsView。
  assert.match(app, /function ensureSettingsView\(/, "设置页就绪必须收敛为一个入口");
  assert.match(app, /ensureSettingsView\(\)/, "openSettings / onChange 必须共同使用它");
});

test("设置控制器仍只有一份：页面模块不新建控制器、不 import 第二份设置渲染件、不发端口调用", () => {
  assert.match(app, /createSettingsViewController/, "控制器唯一实现仍在 app.js");
  assert.match(pageSettings, /getElementById\("settings-page"\)/, "页面模块必须按新 id 找到既有设置节点");
  assert.ok(!pageSettings.includes("createSettingsViewController"), "页面模块不得新建设置控制器");
  assert.ok(!pageSettings.includes("settings-view.js"), "页面模块不得 import 第二份设置控制器");
  assert.ok(!/\binvoke\s*\(/.test(pageSettings), "页面模块不得直接发起设置端口调用");
  assert.ok(!pageSettings.includes("cloneNode"), "必须移动既有节点，不得复制设置 DOM");
});
