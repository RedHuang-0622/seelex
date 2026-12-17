import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";

// 渲染件测试：与 tool-record-board.test.mjs 同一手法（data: URL 替掉相对 import）。
const dataURL = (source) => `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`;
const componentsSource = await readFile(new URL("./components.js", import.meta.url), "utf8");
const markdownSource = (await readFile(new URL("./markdown.js", import.meta.url), "utf8"))
  .replace('"./html-embed.js"', `"${new URL("./html-embed.js", import.meta.url).href}"`)
  .replace('"./file-reference.js"', `"${new URL("./file-reference.js", import.meta.url).href}"`);
const componentsURL = dataURL(
  componentsSource
    .replace('"./markdown.js"', `"${dataURL(markdownSource)}"`)
    .replace('"./tool-presenters.js"', `"${new URL("./tool-presenters.js", import.meta.url).href}"`).replace('"./tool-permission-icon.js"', `"${new URL("./tool-permission-icon.js", import.meta.url).href}"`).replace('"./icon-registry.js"', `"${new URL("./icon-registry.js", import.meta.url).href}"`).replace('"./composer-attachments.js"', `"${new URL("./composer-attachments.js", import.meta.url).href}"`)
    .replace('"./async-notice.js"', `"${new URL("./async-notice.js", import.meta.url).href}"`)
  .replace('"./queue-lifecycle.js"', `"${new URL("./queue-lifecycle.js", import.meta.url).href}"`),
);
const barSource = (await readFile(new URL("./context-usage-bar.js", import.meta.url), "utf8")).replace(
  '"./components.js"',
  `"${componentsURL}"`,
);
const { renderContextUsageBar, computeContextUsageMetrics } = await import(dataURL(barSource));

const usage = () => ({
  available: true,
  window: 200000,
  budget: 179488,
  hard_line: 161539,
  target_line: 116667,
  safety_gap: 20000,
  compact_seq: 2,
  estimated: 77020,
  actual_prompt: 75100,
  counter: "calibrated-char",
  zones: [
    { kind: "system", tokens: 9000, messages: 3, injected: true, source: "estimated" },
    { kind: "compacted", tokens: 4000, messages: 1, injected: true, source: "estimated" },
    { kind: "tool_schema", tokens: 3200, injected: true, source: "estimated" },
    { kind: "history", tokens: 60000, messages: 40, injected: true, source: "estimated" },
    { kind: "current_input", tokens: 120, messages: 1, injected: true, source: "estimated" },
    { kind: "board", tokens: 1500, messages: 5, injected: false, source: "estimated" },
  ],
});

test("未装配 → 空串（调用方整块退场，不渲染空壳）", () => {
  assert.equal(renderContextUsageBar(null), "");
  assert.equal(renderContextUsageBar(undefined), "");
  assert.equal(renderContextUsageBar({ available: false }), "");
  assert.equal(renderContextUsageBar({ available: true, window: 0 }), "");
});

test("分段顺序是契约：后端给的序原样渲染，不重排不插段", () => {
  const html = renderContextUsageBar(usage());
  const order = [...html.matchAll(/class="context-usage-seg[^"]*" style="width:[^"]+%;background:[^"]+" title="([^"]+)"/g)]
    .map(m => m[1].split("｜")[0]);
  assert.deepEqual(order, ["系统提示词", "压缩栈", "工具 schema", "历史", "draft 当轮", "board（粗估）（未注入，粗估）"]);
});

test("board 未注入段：斜纹 + 图例占比为 —（不计占用，2026-11-07 裁决）", () => {
  const html = renderContextUsageBar(usage());
  assert.match(html, /context-usage-seg is-hatched[^"]*" style="width:[^"]*%;background:var\(--faint\)"/);
  // 图例行：board 的占比格是占位符而不是数字。
  assert.match(html, /<td>board（粗估）（未注入）<\/td>[\s\S]*?<td class="num">—<\/td>/);
});

test("压缩触发线按 HardLine/Window 定位，幻觉缓冲 = Window − HardLine", () => {
  const html = renderContextUsageBar(usage());
  assert.match(html, /context-usage-hardline" style="left:80\.770%/);
  assert.match(html, /压缩触发线 80\.8%/);
  // 幻觉缓冲 = 200000 − 161539 = 38461（19.2%）。
  assert.match(html, /幻觉缓冲（触发线后空缺）[\s\S]*?<td class="num">19\.2%<\/td>[\s\S]*?<td class="num">38,461<\/td>/);
});

test("头行：已用占比只按已注入分段合计（board 粗估未计入）", () => {
  const html = renderContextUsageBar(usage());
  // 已注入合计 = 9000+4000+3200+60000+120 = 76320 → 38.2%。
  assert.match(html, /已用 <strong>38\.2%<\/strong>/);
  assert.match(html, /已用占比按已注入分段合计（board 粗估未计入）/);
});

test("缓存命中读数：无字段时显示诚实占位，有字段时展示命中率与失效归因", () => {
  const emptyHtml = renderContextUsageBar(usage());
  assert.match(emptyHtml, /缓存命中：—（暂无 provider 读数）/);
  assert.doesNotMatch(emptyHtml, /命中 <strong>/);

  const activeHtml = renderContextUsageBar({
    ...usage(),
    cached_input_tokens: 60080,
    cache_creation_input_tokens: 1200,
    cache_hit_ratio: 0.8,
    prefix_miss_fields: ["MemoryEpoch", "CompactSeq"]
  });
  assert.match(activeHtml, /缓存命中 <strong>80\.0%<\/strong>（60,080 tok，写入 1,200 tok · 失效 MemoryEpoch, CompactSeq）/);
});

test("compact_seq 与估算/实测读数进头行", () => {
  const html = renderContextUsageBar(usage());
  assert.match(html, /compact_seq 2/);
  assert.match(html, /估算 77,020 \/ 实测 75,100 tok · calibrated-char/);
});

test("压缩耗时行：p50/p90/p99 + 样本数（runtime.context_compaction_stats）", () => {
  const html = renderContextUsageBar(usage(), { samples: 12, p50_ms: 1234, p90_ms: 5678, p99_ms: 91011 });
  assert.match(html, /压缩耗时 p50 <strong>1,234<\/strong> \/ p90 <strong>5,678<\/strong> \/ p99 <strong>91,011<\/strong> ms（12 样本，自动路径）/);
});

test("压缩耗时行：stats 存在但空样本 → —（防御性契约；wire 正常不带空样本）", () => {
  const html = renderContextUsageBar(usage(), { samples: 0, p50_ms: 0, p90_ms: 0, p99_ms: 0 });
  assert.match(html, /压缩耗时：—（暂无自动路径样本）/);
});

test("压缩耗时行：stats 未到（旧快照/未装配）→ 不渲染该行", () => {
  const html = renderContextUsageBar(usage(), undefined);
  assert.doesNotMatch(html, /压缩耗时/);
});

test("恢复会话快照：支持 estimated_prompt 与 zones 为空时的 used_tokens/budget 推导", () => {
  const resumedFromZones = {
    available: true,
    window: 200000,
    budget: 180000,
    hard_line: 0,
    estimated_prompt: 42000,
    actual_prompt: 41500,
    zones: [
      { kind: "system", tokens: 8000, injected: true },
      { kind: "history", tokens: 34000, injected: true }
    ]
  };
  const m1 = computeContextUsageMetrics(resumedFromZones);
  assert.equal(m1.used, 42000);
  assert.equal(m1.hardLine, 180000);
  assert.equal(m1.remaining, 138000);
  assert.equal(m1.safety, 20000);
  const html1 = renderContextUsageBar(resumedFromZones);
  assert.match(html1, /已用 <strong>21\.0%<\/strong>（42,000 tok）/);
  assert.match(html1, /估算 42,000 \/ 实测 41,500 tok/);

  const resumedSummaryOnly = {
    available: true,
    window: 100000,
    used_tokens: 25000,
    budget: 80000,
    zones: []
  };
  const m2 = computeContextUsageMetrics(resumedSummaryOnly);
  assert.equal(m2.used, 25000);
  assert.equal(m2.hardLine, 80000);
  assert.equal(m2.remaining, 55000);
  assert.equal(m2.safety, 20000);
  const html2 = renderContextUsageBar(resumedSummaryOnly);
  assert.match(html2, /已用 <strong>25\.0%<\/strong>（25,000 tok）/);
  assert.match(html2, /剩到触发线 55,000 tok/);
});

test("恢复会话快照：仅有 window 与 zones（无 hard_line/budget）时不误报 100% 幻觉缓冲", () => {
  const minimal = {
    available: true,
    window: 100000,
    zones: [{ kind: "history", tokens: 30000, injected: true }]
  };
  const metrics = computeContextUsageMetrics(minimal);
  assert.equal(metrics.used, 30000);
  assert.equal(metrics.hardLine, 0);
  assert.equal(metrics.remaining, 70000);
  assert.equal(metrics.safety, 0);
});
