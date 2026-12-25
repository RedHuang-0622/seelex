// 设置页「异步记忆收敛（Memory v2）」开关契约测试。
import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const dir = path.dirname(fileURLToPath(import.meta.url));
const html = fs.readFileSync(path.join(dir, "index.html"), "utf8");
const app = fs.readFileSync(path.join(dir, "app.js"), "utf8");

test("settings page exposes memory consolidation switch and status slot", () => {
  assert.match(html, /id="memory-consolidation-enabled-setting"[^>]*type="checkbox"[^>]*class="ui-switch"/);
  assert.match(html, /id="memory-consolidation-status"/);
  assert.doesNotMatch(html, /长期记忆 \/ Dream 巩固/, "旧 Dream 规划占位应已替换为 Memory v2 开关");
});

test("app.js registers memory consolidation elements and binds change with rollback", () => {
  assert.match(app, /"memory-consolidation-enabled-setting",\s*"memory-consolidation-status"/);
  assert.match(app, /await syncMemoryConsolidationSetting\(\);/);
  const handler = app.match(/elements\["memory-consolidation-enabled-setting"\]\?\.addEventListener\("change",[\s\S]*?\n\}\);/);
  assert.ok(handler, "应绑定 change 事件处理器");
  assert.match(handler[0], /invoke\("SetMemoryConsolidationEnabled", wanted\)/);
  assert.match(handler[0], /catch \(error\)[\s\S]*checkbox\.checked = !wanted;/, "失败必须回滚开关状态");
});
