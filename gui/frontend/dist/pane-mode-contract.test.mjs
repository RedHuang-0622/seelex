import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));

test("Max/Mini Pane 契约：styles.css、index.html 与 app.js 同步且无几何过渡动画", async () => {
  const [css, html, app] = await Promise.all([
    readFile(path.join(here, "styles.css"), "utf8"),
    readFile(path.join(here, "index.html"), "utf8"),
    readFile(path.join(here, "app.js"), "utf8"),
  ]);

  assert.match(html, /id="right-mode-max"[^>]*data-right-mode-btn="max"/);
  assert.match(html, /id="right-page-max"/);
  assert.match(html, /id="right-page-mini"/);
  assert.match(html, /id="browser-use-enabled-setting"/);
  assert.match(html, /id="computer-use-enabled-setting"/);

  assert.match(css, /html\[data-right-mode="max"\]\s+\.right-panel\s*\{[\s\S]*grid-column:\s*3\s*\/\s*5;/);
  const maxBlock = css.slice(css.indexOf('html[data-right-mode="max"]'));
  assert.doesNotMatch(maxBlock, /transition\s*:[^;]*(width|height|top|left)/i, "Max Pane 不得对几何属性做过渡动画");

  assert.match(app, /RIGHT_MODES\s*=\s*\["capsule",\s*"island",\s*"docked",\s*"max"\]/);
  assert.match(app, /if \(mode === "mini"\) return "capsule"/);
  assert.match(app, /toggleMaxPane\(\)/);
  assert.match(app, /key === "f" && event\.shiftKey/);
});
