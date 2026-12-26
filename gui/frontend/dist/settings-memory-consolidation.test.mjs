// 设置页「异步记忆收敛（Memory v2）」开关契约测试。
import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const dir = path.dirname(fileURLToPath(import.meta.url));
const html = fs.readFileSync(path.join(dir, "index.html"), "utf8");
const app = fs.readFileSync(path.join(dir, "app.js"), "utf8");
const css = fs.readFileSync(path.join(dir, "styles.css"), "utf8");
const dotView = fs.readFileSync(path.join(dir, "dot-view.js"), "utf8");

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

test("applyMemoryConsolidationSetting supports idle_cooldown_seconds and Go duration nanoseconds", () => {
  const fnMatch = app.match(/function applyMemoryConsolidationSetting\(cfg\) \{[\s\S]*?\n\}/);
  assert.ok(fnMatch, "应定义 applyMemoryConsolidationSetting");
  assert.match(fnMatch[0], /cfg\.idle_cooldown_seconds/);
  assert.match(fnMatch[0], /cfg\.idle_cooldown/);
  assert.match(fnMatch[0], /1e9/);
});

test("app.js binds createComposerActivityReporter to #prompt with NotifyComposerActivity", () => {
  assert.match(app, /import \{[^}]*createComposerActivityReporter[^}]*\} from "\.\/composer-input\.js";/);
  assert.match(app, /createComposerActivityReporter\([\s\S]*?invoke\("NotifyComposerActivity",\s*payload\.session_id\)\.catch\(\(\) => \{\}\)/);
  assert.match(app, /composerActivityReporter\.bind\(elements\.prompt\);/);
});

test("openSettings reveals Settings when invoked outside tasks view or with collapsed right pane", () => {
  const fnMatch = app.match(/function openSettings\(\) \{[\s\S]*?\n\}/);
  assert.ok(fnMatch, "应定义 openSettings");
  assert.match(fnMatch[0], /showLeftPage\("tasks"\)/, "非聊天视图打开设置时应切回 tasks 以展示 #right-host");
  assert.match(fnMatch[0], /setRightMode\("docked"\)/, "右栏收起时打开设置应展开右栏");
});

test("dot-view.js renderDotMemoryPanel uses Memory v2 copy without retired Dream strings", () => {
  assert.doesNotMatch(dotView, /最近 Dream 巩固/);
  assert.doesNotMatch(dotView, /立即运行 Dream 巩固/);
  assert.match(dotView, /最近记忆收敛/);
  assert.match(dotView, /热缓存异步收敛/);
});

test("narrow docked toolbar and settings account buttons prevent label wrapping", () => {
  assert.match(css, /\.settings-account-btn\s*\{[^}]*white-space:\s*nowrap;[^}]*flex-shrink:\s*0;/);
  assert.match(css, /\.subagent-graph-zoom-bar button\.subagent-graph-zoom-btn\s*\{[^}]*white-space:\s*nowrap;[^}]*flex-shrink:\s*0;/);
  assert.match(css, /#dot-dock \.section-title button[\s\S]*?white-space:\s*nowrap;[\s\S]*?flex-shrink:\s*0;/);
});
