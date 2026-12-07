import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// D12 / S18 的守卫（docs/arch/dots-v2-session-centric-im.md §3.2 D12）：
// `#composer-template` 左下角的「命令面板（#command-button）」与「运行状态
// （#runtime-button）」两个图标按钮彻底退场。删面最容易留下的是半条通道——
// 模板里删了按钮、app.js 还留着元素登记或 click 绑定（或反之），都会在启动期
// 或点击时炸。所以这里同时钉三面：模板、元素登记、事件绑定。
//
// 保留面（阴性断言）：`+` 号（#file-button）、权限四档组、允许操作电脑开关、
// 思考强度控件功能完好；命令面板（Ctrl+K）与运行状态弹窗本体不随按钮退场。

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

const COMPOSER_TOOLBAR_RETIRED_IDS = ["command-button", "runtime-button"];

test("TestComposerToolbarRemovesCommandAndRuntimeButtons", async () => {
  const html = await read("./index.html");
  const app = await read("./app.js");

  for (const id of COMPOSER_TOOLBAR_RETIRED_IDS) {
    // ① 模板面：按钮不存在（连 title 文案一起退，防改名复辟）。
    assert.equal(html.includes(`id="${id}"`), false, `index.html 不得再渲染 #${id}`);
    // ② 元素登记面：app.js 的 elements 表不再登记它。
    assert.equal(app.includes(`"${id}"`), false, `app.js elements 表不得再登记 ${id}`);
    // ③ 事件绑定面：不再有 click 绑定残留。
    assert.equal(
      app.includes(`elements["${id}"]`),
      false,
      `app.js 不得再绑定 elements["${id}"]`,
    );
  }

  // 命令面板本体（Ctrl+K 与弹窗内触发器）仍在：退场的是按钮，不是面板。
  assert.ok(html.includes('id="command-modal"'), "命令面板弹窗本体保留");
  assert.ok(app.includes("openCommandPalette"), "Ctrl+K 入口保留");
  // 运行参数弹窗本体保留（M4 双形态切分时再决定运行参数的落位）。
  assert.ok(html.includes('id="runtime-modal"'), "运行状态弹窗本体保留");

  // 其余 composer 控件完好：+ 号、权限四档容器、允许操作电脑、思考强度。
  for (const token of [
    'id="file-button"',
    'id="perm-selector-trigger"',
    'id="perm-selector-popover"',
    'id="perm-profile-group"',
    'id="allow-desktop"',
    'id="reasoning-effort-control"',
  ]) {
    assert.ok(html.includes(token), `保留控件不得被误删：${token}`);
  }

  // 精简底栏门禁：文档上传入口整合进 `+` 文件选择器内，不再在工具栏与 `+` 并排占第二枚图标。
  const toolsBlock = html.match(/<div class="composer-tools"[^>]*>([\s\S]*?)<\/div>\s*<span id="composer-status"/)?.[1] || "";
  assert.ok(toolsBlock.includes('id="file-button"'), "工具栏保留唯一 + 文件入口");
  assert.equal(toolsBlock.includes('id="composer-document-button"'), false, "文档上传按钮应整合到 + 选择器面板内，不再在工具栏并排占位");
  const pickerBlock = html.match(/<div id="composer-file-picker"[^>]*>([\s\S]*?)<\/div>\s*<\/template>/)?.[1] || "";
  assert.ok(pickerBlock.includes('id="composer-document-button"'), "文档上传功能必须在 + 选择器面板内保留");
});
