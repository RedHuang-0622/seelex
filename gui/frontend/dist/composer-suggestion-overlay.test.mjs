import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const html = await readFile(new URL("./index.html", import.meta.url), "utf8");
const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

function rule(selector) {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const matches = [...css.matchAll(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`, "g"))];
  assert.ok(matches.length > 0, `styles.css must define ${selector}`);
  return matches.at(-1)[1];
}

test("inline candidates live in a fixed overlay boundary outside composer flow", () => {
  assert.match(
    html,
    /<div class="composer-suggestion-overlay[^"]*"[^>]*>\s*<div id="inline-suggestions"/,
    "candidate rows need one dedicated overlay boundary"
  );
  assert.match(
    rule(".composer-suggestion-overlay"),
    /position:\s*absolute/,
    "the overlay boundary must not participate in composer layout"
  );
  assert.match(
    rule(".composer-suggestion-overlay"),
    /bottom:\s*calc\(100% \+ 7px\)/,
    "the overlay must anchor above the composer"
  );
  assert.doesNotMatch(
    rule(".inline-suggestions"),
    /position:\s*absolute/,
    "the candidate list itself must stay inside the fixed overlay boundary"
  );
});

test("candidate counts only repaint the overlay and never resize the composer", () => {
  const update = app.slice(
    app.indexOf("async function updateInlineSuggestions()"),
    app.indexOf("function hideInlineSuggestions()")
  );
  assert.ok(update.length > 0, "updateInlineSuggestions must remain wired");
  assert.doesNotMatch(
    update,
    /resizePrompt\s*\(|syncComposerMetrics\s*\(/,
    "a completion response must not recalculate composer height"
  );
});
