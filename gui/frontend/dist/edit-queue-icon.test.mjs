import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { createEditQueueItem, renderEditQueueSegment } from "./edit-queue.js";

// ── U8：队列发送入口的图标指引（替代小字指引）──────────────────────────────
//
// 用户口径（2026-12-16）：「消息队列的发送前端处理逻辑需要给出足够明确的图标 icon
// 指引而不是小字指引」。编辑段的「提交」键此前是一枚 send 图标 + 小字「提交」，
// 现在收成纯图标键：可见图标（svg）承担主体语义，title/aria-label 承担可读名与
// 计数。按钮仍是无 hidden / 无内联样式的原生 <button type="button">，键盘可聚焦，
// 视觉背景沿用 styles.css 里既有的 color-mix 悬停/聚焦规则，不新增动效。

function item(id, content) {
  return createEditQueueItem({ clientMsgID: id, content });
}

function buttonTag(html, action) {
  return (html.match(new RegExp(`<button[^>]*data-queue-action="${action}"[^>]*>`)) || [""])[0];
}

function buttonMarkup(html, action) {
  return (html.match(new RegExp(`<button[^>]*data-queue-action="${action}"[^>]*>[\\s\\S]*?<\\/button>`)) || [""])[0];
}

test("编辑段发送键是纯图标键：send 图标 + title/aria-label 计数，不再有小字「提交」", () => {
  const html = renderEditQueueSegment([item("c-1", "A"), item("c-2", "B")]);
  const tag = buttonTag(html, "commit");
  assert.ok(tag, "发送队列按钮必须存在");
  assert.match(tag, /class="queue-action queue-commit-button"/);
  assert.match(tag, /type="button"/, "必须是可键盘聚焦的原生按钮");
  assert.match(tag, /title="发送队列（2 条）"/, "悬停提示必须说明动作与条数");
  assert.match(tag, /aria-label="发送队列（2 条待提交）"/, "可访问名必须说明动作与条数");
  assert.match(tag, /data-queue-commit-count="2"/);
  for (const hiding of [/hidden/, /display\s*:/, /visibility\s*:/, /opacity\s*:/, /\bstyle\s*=/]) {
    assert.equal(hiding.test(tag), false, `按钮标签不得带隐藏/内联样式手段：${hiding}`);
  }
  const markup = buttonMarkup(html, "commit");
  assert.match(markup, /<svg[^>]*width="15"[^>]*aria-hidden="true"/, "发送键必须有明确的 send 图标（15px svg）");
  assert.doesNotMatch(markup, />\s*提交\s*</, "不得再用小字「提交」作为指引");
  assert.doesNotMatch(markup, /<span>\s*提交\s*<\/span>/);
});

test("编辑段行内动作全部是图标键：title + aria-label + svg，无文字标签", () => {
  const html = renderEditQueueSegment([item("c-1", "A")]);
  for (const action of ["up", "down", "recall", "remove"]) {
    const tag = buttonTag(html, action);
    const markup = buttonMarkup(html, action);
    assert.ok(tag && markup, `${action} 按钮必须存在`);
    assert.match(tag, /type="button"/);
    assert.match(tag, /aria-label="[^"]+"/, `${action} 必须有可访问名`);
    assert.match(tag, /title="[^"]+"/, `${action} 必须有悬停提示`);
    assert.match(markup, /<svg/, `${action} 必须是图标键`);
  }
});

test("同一份编辑队列连画两帧：图标按钮 DOM 逐字节一致（不闪烁）", () => {
  const items = [item("c-1", "A")];
  const first = renderEditQueueSegment(items);
  const second = renderEditQueueSegment(items);
  assert.equal(second, first);
});

test("composer 发送键在静态 DOM 里已是图标键：send 图标 + title/aria-label、无小字", async () => {
  const index = await readFile(new URL("./index.html", import.meta.url), "utf8");
  const tag = (index.match(/<button id="send-button"[^>]*>/) || [""])[0];
  assert.ok(tag, "composer 发送键必须存在");
  assert.match(tag, /type="submit"/);
  assert.match(tag, /data-icon="send"/, "发送键必须使用明确的 send 图标");
  assert.match(tag, /title="发送"/);
  assert.match(tag, /aria-label="发送"/);
  assert.match(tag, /primary-button/);
  assert.doesNotMatch(tag, />[^<]*发送[^<]*</, "键体不得塞小字指引");
});
