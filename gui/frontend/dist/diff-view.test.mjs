import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const read = relative => readFile(new URL(`./${relative}`, import.meta.url), "utf8");
const asModule = source => `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`;
const componentsURL = asModule(
  (await read("./components.js"))
    .replace('"./markdown.js"', '"data:text/javascript,export%20const%20renderMarkdown%3D(s)%3D%3Es%3B"')
    .replace('"./tool-presenters.js"', `"${new URL("./tool-presenters.js", import.meta.url).href}"`).replace('"./tool-permission-icon.js"', `"${new URL("./tool-permission-icon.js", import.meta.url).href}"`).replace('"./icon-registry.js"', `"${new URL("./icon-registry.js", import.meta.url).href}"`).replace('"./composer-attachments.js"', `"${new URL("./composer-attachments.js", import.meta.url).href}"`)
    .replace('"./async-notice.js"', `"${new URL("./async-notice.js", import.meta.url).href}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`)
);
const source = (await read("diff-view.js"))
  .replace('"./components.js"', `"${componentsURL}"`);
const {
  normalizeDiffResult,
  diffOriginLabel,
  diffLineClass,
  diffSummaryText,
  renderDiffHTML
} = await import(asModule(source));

function diffFile(path, extra = {}) {
  return { path, origin: "head", text: "", lines: 0, bytes: 0, truncated: false, binary: false, ...extra };
}

test("normalizeDiffResult 归一化载荷并丢弃无路径条目", () => {
  const view = normalizeDiffResult({
    diffs: [
      diffFile("src/main.go", { text: "diff --git a/src/main.go b/src/main.go\n--- a/src/main.go\n+++ b/src/main.go\n@@ -1 +1 @@\n-a\n+b\n", lines: 5, bytes: 96 }),
      { origin: "head", text: "缺 path" }
    ],
    filtered: 1,
    truncated: false,
    limit_lines: 2000,
    error: ""
  });
  assert.equal(view.diffs.length, 1);
  assert.equal(view.diffs[0].path, "src/main.go");
  assert.equal(view.filtered, 1);
  assert.equal(view.limitLines, 2000);
  // 畸形载荷退回空视图，不抛（渲染层不该因为一个坏字段整块消失）。
  assert.deepEqual(normalizeDiffResult(null).diffs, []);
  assert.deepEqual(normalizeDiffResult("nope").diffs, []);
});

test("diffLineClass 只按行首字符分类，不改字节", () => {
  assert.equal(diffLineClass("+added"), "is-add");
  assert.equal(diffLineClass("-removed"), "is-del");
  assert.equal(diffLineClass("@@ -1,2 +1,3 @@"), "is-hunk");
  assert.equal(diffLineClass("+++ b/a.go"), "is-meta");
  assert.equal(diffLineClass("--- a/a.go"), "is-meta");
  assert.equal(diffLineClass("diff --git a/a.go b/a.go"), "is-meta");
  assert.equal(diffLineClass(" context"), "is-context");
});

test("diffOriginLabel 说清基准，未知值原样标注不猜", () => {
  assert.equal(diffOriginLabel("head"), "相对上次提交");
  assert.equal(diffOriginLabel("untracked"), "未跟踪文件（与空文件比）");
  assert.equal(diffOriginLabel("index"), "仓库还没有提交（暂存区基准）");
  assert.equal(diffOriginLabel("weird"), "基准：weird");
  assert.equal(diffOriginLabel(""), "");
});

test("renderDiffHTML 渲染补丁正文并转义内容", () => {
  const html = renderDiffHTML(normalizeDiffResult({
    diffs: [diffFile("a<b>.go", {
      text: "@@ -1 +1 @@\n-<script>\n+safe\n",
      lines: 3,
      bytes: 30
    })]
  }));
  assert.match(html, /class="diff-path"/);
  assert.match(html, /a&lt;b&gt;\.go/);
  assert.match(html, /class="diff-line is-del"/);
  assert.match(html, /-&lt;script&gt;/);
  assert.match(html, /class="diff-line is-add"/);
  // 原样字节：不出现未转义的标签。
  assert.equal(html.includes("<script>"), false);
  assert.equal(html.includes("相对上次提交"), true);
});

test("renderDiffHTML 显式告知过滤与截断，不静默省略", () => {
  const html = renderDiffHTML(normalizeDiffResult({
    diffs: [diffFile("big.txt", { text: "a\nb\n", lines: 2, bytes: 4, truncated: true })],
    filtered: 3,
    truncated: true
  }));
  // 「另有 N 条未展示」是判据的一部分：拦截不静默。
  assert.match(html, /另有 3 条未展示（敏感路径或工作区之外）/);
  assert.match(html, /改动条数超过上限，已截断/);
  // 逐条的截断说明也要在。
  assert.match(html, /diff 已截断：仅显示前 2 行/);
  assert.match(html, /已截断/);
});

test("renderDiffHTML 处理二进制、空改动与错误态", () => {
  const binary = renderDiffHTML(normalizeDiffResult({
    diffs: [diffFile("blob.bin", { text: "Binary files a/blob.bin and b/blob.bin differ\n", binary: true, lines: 1, bytes: 46 })]
  }));
  assert.match(binary, /二进制/);
  assert.match(binary, /is-binary/);

  const empty = renderDiffHTML(normalizeDiffResult({ diffs: [diffFile("unchanged.txt")] }));
  assert.match(empty, /这个文件没有未提交改动/);

  const failed = renderDiffHTML(normalizeDiffResult({ error: "不是 git 仓库" }));
  assert.match(failed, /diff-error/);
  assert.match(failed, /不是 git 仓库/);
});

test("diffSummaryText 给出一行读数（chip 悬停与卡片标题共用）", () => {
  assert.equal(diffSummaryText(normalizeDiffResult({ diffs: [] })), "没有可显示的改动");
  assert.equal(diffSummaryText(normalizeDiffResult({ diffs: [], filtered: 2 })), "另有 2 条未展示");
  assert.equal(
    diffSummaryText(normalizeDiffResult({ diffs: [diffFile("a.go", { lines: 12 }), diffFile("b.bin", { binary: true })], filtered: 1 })),
    "a.go（12 行） · b.bin（二进制） · 另有 1 条未展示"
  );
});
