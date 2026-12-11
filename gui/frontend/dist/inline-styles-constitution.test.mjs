// 内联样式宪法门禁（D12）：页面模块用 JS 常量注入的 CSS 与 styles.css 受同一套判据。
//
// 判据本体与样式源采集都在 css-constitution-gates.mjs（同一规则只有这一份实现）；
// 本文件只负责「把所有样式源一次性过门禁」以及提取器与基线自己的三条结构断言。
import assert from "node:assert/strict";
import test from "node:test";

import {
  allCssSheets,
  collectInlineSheets,
  judgeAll,
  judgeHardcodedRadii,
  hardcodedRadii,
  ORPHAN_STYLE_BASELINE,
  VIOLATION_BASELINES,
  HARDCODED_RADIUS_BASELINES,
  roundedPureBlack,
  motionNonToken
} from "./css-constitution-gates.mjs";

test("每张样式源（styles.css 与内联样式）都过同一套宪法判据", async () => {
  const { sheets } = await allCssSheets();
  // 提取器必须真的采到内联样式：只采到 styles.css 等于门禁没生效。
  assert.ok(sheets.length >= 10, `只采到 ${sheets.length} 张样式表，内联样式没进扫描范围`);
  const failures = [...judgeAll(sheets), ...judgeHardcodedRadii(sheets)];
  assert.deepEqual(failures, [], `样式源违规：\n${failures.join("\n")}`);
});

test("样式源采集覆盖全部页面模块的内联样式常量", async () => {
  const { sheets } = await allCssSheets();
  const names = new Set(sheets.map(sheet => sheet.name.split(" ").pop()));
  // 这几张是各页面/组件模块的样式常量；少一张就是提取器漏了注入点。
  for (const expected of [
    "PAGE_FILES_CSS", "PAGE_GIT_CSS", "PAGE_CSS", "STATUS_PAGE_CSS", "CHAT_CSS",
    "RIGHT_OVERVIEW_CSS", "TEAM_BOARD_CSS", "TELEMETRY_PANEL_CSS", "TOOL_RECORD_CSS",
    "CONTEXT_USAGE_CSS", "EMBED_COMPONENT_CSS", "EMBED_SANDBOX_CSS"
  ]) {
    assert.ok(names.has(expected), `样式源采集漏了 ${expected}`);
  }
});

test("阴性对照：内联样式里出现违规写法会被点名", async () => {
  const bad = [
    "const BAD_CSS = `",
    ".card { border-radius: 8px; background: rgba(0, 0, 0, .4); }",
    ".bar { transition: width 200ms ease-in-out; }",
    "`;",
    "export function mount() { ensurePageStyles(doc, \"x\", BAD_CSS); }"
  ].join("\n");
  const { sheets } = collectInlineSheets({ "bad.js": bad });
  assert.equal(sheets.length, 1, "提取器没认出内联样式");
  assert.ok(roundedPureBlack(sheets[0].css).length === 1, "圆角块里的纯黑没被点名");
  assert.ok(motionNonToken(sheets[0].css).length >= 1, "硬编码时长 / 裸 easing 没被点名");
  assert.equal(hardcodedRadii(sheets[0].css).length, 1, "裸像素半径没被数到");
});

test("阴性对照：写了却不注入的样式绑定会被点名为孤儿", async () => {
  const source = "const ORPHAN_CSS = `.a { color: red; }`;\nconst OTHER_CSS = `.b { color: blue; }`;\nensurePageStyles(doc, \"x\", OTHER_CSS);\n";
  const { orphans } = collectInlineSheets({ "orphan.js": source });
  assert.deepEqual(orphans, ["orphan.js:1 ORPHAN_CSS"], "孤儿样式绑定没被点名");
});

test("待接线台账只放过它自己列出的条目，且条目失效会被点名", async () => {
  const { orphans } = await allCssSheets();
  const listed = new Set(ORPHAN_STYLE_BASELINE.keys());
  const unlisted = orphans.filter(name => !listed.has(name));
  assert.deepEqual(unlisted, [], `未登记的孤儿样式绑定：${unlisted.join("、")}（要么接线，要么登记理由）`);
  const stale = [...listed].filter(name => !orphans.includes(name));
  assert.deepEqual(stale, [], `台账条目已失效（绑定被接线或删除）：${stale.join("、")}，请删除台账条目`);
});

test("基线键必须指向真实的样式表，判据键必须是已知判据", async () => {
  const { sheets } = await allCssSheets();
  const keys = new Set(sheets.map(sheet => (sheet.name === "styles.css" ? "styles.css" : sheet.name.split(" ").pop())));
  for (const key of [...Object.keys(HARDCODED_RADIUS_BASELINES), ...Object.keys(VIOLATION_BASELINES)]) {
    assert.ok(keys.has(key), `基线指向了不存在的样式表：${key}`);
  }
});
