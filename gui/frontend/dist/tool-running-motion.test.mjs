import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const embedURL = `data:text/javascript;base64,${Buffer.from(await readFile(new URL("./html-embed.js", import.meta.url), "utf8")).toString("base64")}`;
const fileReferenceURL = new URL("./file-reference.js", import.meta.url).href;
const markdownSource = (await readFile(new URL("./markdown.js", import.meta.url), "utf8"))
  .replace('"./html-embed.js"', `"${embedURL}"`)
  .replace('"./file-reference.js"', `"${fileReferenceURL}"`);
const markdownURL = `data:text/javascript;base64,${Buffer.from(markdownSource).toString("base64")}`;
const toolPresentersURL = new URL("./tool-presenters.js", import.meta.url).href;
const toolPermissionIconURL = new URL("./tool-permission-icon.js", import.meta.url).href;
const componentSource = (await readFile(new URL("./components.js", import.meta.url), "utf8"))
  .replace('"./markdown.js"', `"${markdownURL}"`)
  .replace('"./tool-presenters.js"', `"${toolPresentersURL}"`).replace('"./tool-permission-icon.js"', `"${toolPermissionIconURL}"`).replace('"./icon-registry.js"', `"${new URL("./icon-registry.js", import.meta.url).href}"`).replace('"./composer-attachments.js"', `"${new URL("./composer-attachments.js", import.meta.url).href}"`)
  .replace('"./async-notice.js"', `"${new URL("./async-notice.js", import.meta.url).href}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`);
const { renderConversationComponent } = await import(`data:text/javascript;base64,${Buffer.from(componentSource).toString("base64")}`);

function toolHTML(status, extra = {}) {
  return renderConversationComponent([
    {
      id: `tool-${status}`,
      role: "tool",
      tool: { id: `call-${status}`, name: "read_file", arguments: "{}", status, ...extra }
    }
  ], { running: status === "running" }).html;
}

function textOf(html) {
  return html.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim();
}

test("running 工具行只在工具名字段上播放 shimmer", () => {
  const html = toolHTML("running");
  assert.match(html, /class="tool-run is-running tool-call-row/);
  assert.equal((html.match(/class="tool-run-activity"/g) || []).length, 0);
  assert.match(html, /data-tool-label="read_file"/);
  assert.match(html, /data-motion-purpose="feedback"/);
  assert.match(html, /data-motion-trigger="state-change"/);
  assert.match(html, /data-motion-phase="running"/);
  assert.match(textOf(html), /read_file/);
  assert.match(textOf(html), /正在运行/);
});

test("工具域只看最新调用时，running 状态的宪法 shimmer 仍然保留", () => {
  const html = renderConversationComponent([
    { id: "tool-old", role: "tool", tool: { id: "call-old", name: "read_file", arguments: "{}", status: "success", result: "ok" } },
    { id: "tool-live", role: "tool", tool: { id: "call-live", name: "bash", arguments: "{\"command\":\"pwd\"}", status: "running" } }
  ], { running: true }).html;
  assert.match(html, /data-tool-count="2"/);
  assert.match(html, /data-tool-domain="true"/);
  assert.match(html, /data-tool-label="read_file 了 1 次、bash 了 1 次"/);
  assert.match(html, /data-motion-phase="running"/);
  assert.match(html, /aria-busy="true"/);
  assert.match(textOf(html), /正在运行/);
  assert.match(html, /class="tool-domain-list"/);
  assert.match(html, /read_file/, "旧工具条目必须在展开后的工具列表中可见");
});

test("success/error/canceled 立即停止工具 shimmer", () => {
  for (const [status, className] of [["success", "is-success"], ["error", "is-error"], ["canceled", "is-cancelled"]]) {
    const html = toolHTML(status, status === "error" ? { error: "boom" } : {});
    assert.match(html, new RegExp(`class="tool-run ${className} tool-call-row`), `${status} 应使用 ${className}`);
    assert.doesNotMatch(html, /tool-run-activity/, `${status} 后不得残留 running activity`);
    assert.match(html, /正在运行|已完成|失败|已取消/);
  }
});

test("对话尾部使用 Thinking 文字 shimmer，不再注入 spinner", async () => {
  const html = renderConversationComponent([], { running: true }).html;
  assert.match(html, /aria-busy="true"/);
  assert.match(html, /role="status"/);
  assert.match(html, /data-shimmer-text="Thinking…"/);
  assert.doesNotMatch(html, /runtime-activity-line/);
  assert.doesNotMatch(html, /runtime-spinner/);
});

test("工具名与尾部文字共用文字 shimmer，Pico busy spinner 被关闭", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.doesNotMatch(css, /\.tool-run-activity/);
  assert.match(css, /\.loading-shimmer::after,\s*\.tool-run\.is-running > \.tool-call-summary \.tool-call-name::after\s*\{[^}]*linear-gradient\([^}]*var\(--shimmer-highlight\)[^}]*background-clip:\s*text/s);
  assert.doesNotMatch(css, /\.tool-run\.is-running > \.tool-call-summary \.tool-call-name\s*\{[^}]*color:\s*transparent/s);
  assert.doesNotMatch(css, /\.tool-run\.is-running \.tool-call-name/, "运行中的工具域不能让所有子工具继承 shimmer");
  assert.match(css, /\.conversation\[aria-busy="true"\]::before[\s\S]{0,500}display:\s*none/s);
  assert.match(css, /\.conversation\[aria-busy="true"\][\s\S]{0,220}white-space:\s*normal/s);
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*?\.loading-shimmer[\s\S]{0,120}animation:\s*none/s);
});

test("工具运行与对话运行同时存在时，同一视口只保留工具卡 activity", () => {
  const html = renderConversationComponent([
    {
      id: "tool-running",
      role: "tool",
      tool: { id: "call-running", name: "bash", arguments: "{}", status: "running" }
    }
  ], { running: true }).html;
  assert.equal((html.match(/class="tool-run-activity"/g) || []).length, 0);
  assert.equal((html.match(/class="runtime-activity-line"/g) || []).length, 0);
  assert.match(html, /data-shimmer-text="Loading tool…"/);
});
