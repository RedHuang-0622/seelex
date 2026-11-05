import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { DEFAULT_DOCK_STATE, VIEW_META } from "./dock-layout.js";

const html = await readFile(new URL("./index.html", import.meta.url), "utf8");
const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");

test("terminal is a right-side dock view", () => {
  assert.equal(VIEW_META.terminal?.label, "终端");
  assert.ok(DEFAULT_DOCK_STATE.layout.right.includes("terminal"));
  assert.ok(!DEFAULT_DOCK_STATE.layout.main.includes("terminal"));
  assert.match(app, /terminal:\s*elements\["terminal-panel"\]/);
  assert.match(app, /if \(view === "terminal"\)[\s\S]{0,180}terminalPanel\.open\(\)/);
});

test("terminal panel lives inside the right dock host, not the main workspace", () => {
  const rightHostStart = html.indexOf('<div id="right-host"');
  const rightHostEnd = html.indexOf("</aside>", rightHostStart);
  const terminalIndex = html.indexOf('<div id="terminal-panel"', rightHostStart);
  const mainEnd = html.indexOf("</main>");
  const oldTerminal = html.indexOf('<div id="terminal-panel"', 0);

  assert.ok(rightHostStart >= 0 && rightHostEnd > rightHostStart);
  assert.ok(terminalIndex > rightHostStart && terminalIndex < rightHostEnd);
  assert.ok(oldTerminal > mainEnd || oldTerminal === terminalIndex);
  assert.match(
    html.slice(terminalIndex, terminalIndex + 260),
    /data-right-panel="terminal"/
  );
});

test("right-docked terminal fills the tab body instead of consuming main-column height", () => {
  assert.match(
    css,
    /#terminal-panel\s*\{[^}]*height:\s*100%[^}]*padding:\s*0/s
  );
  assert.doesNotMatch(
    css,
    /#terminal-panel\s*\{[^}]*height:\s*var\(--terminal-h/s
  );
});
