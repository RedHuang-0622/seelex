import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { contextCacheStatus, formatContextCacheChars } from "./context-cache.js";

test("context cache formats only L1 reuse facts", () => {
  assert.equal(formatContextCacheChars(999), "999");
  assert.equal(formatContextCacheChars(20503), "20.5k");
  assert.equal(formatContextCacheChars(1250000), "1.3m");

  const hit = contextCacheStatus({
    available: true,
    status: "hit",
    hits: 3,
    misses: 1,
    rebuilt: 1,
    reused_events: 7,
    reused_chars: 20503,
    last_reused_chars: 9000,
    last_changed: [],
    prefix_key: { retained_from: 12, compact_seq: 4, tools_epoch: 2 }
  });
  assert.equal(hit.value, "L1 75% · 复用 20.5k 字符");
  assert.match(hit.title, /非 provider usage/);
  assert.match(hit.title, /retained_from=12/);
});

test("context cache names invalidation and empty state", () => {
  const miss = contextCacheStatus({
    available: true,
    status: "miss",
    hits: 0,
    misses: 1,
    rebuilt: 1,
    reused_chars: 0,
    last_changed: ["compact_seq", "retained_from"]
  });
  assert.equal(miss.value, "L1 0% · 复用 0 字符");
  assert.match(miss.title, /changed=compact_seq,retained_from/);
  assert.deepEqual(contextCacheStatus(null), {
    value: "尚未建立",
    title: "当前会话尚未发生 L1 前缀复用判定"
  });
});

test("状态读面的 Cache Hit 落在状态页（旧遥测面板已随 R9 删除）", () => {
  const here = path.dirname(fileURLToPath(import.meta.url));
  const app = fs.readFileSync(path.join(here, "app.js"), "utf8");
  const page = fs.readFileSync(path.join(here, "page-status.js"), "utf8");
  // 旧状态子页的遥测卡（含它那份 Cache Hit 行）已删：app.js 不再持有该渲染链。
  assert.doesNotMatch(app, /renderStatusTelemetryPanel/);
  // 读数没有消失，而是成了「状态」页的指标块：只读 context_usage.cache_hit_ratio，
  // 读不到显示 —（不做前端估算）——判据同 context-cache.js 的 L1 口径。
  assert.match(page, /function cacheHitValue\(snapshot\)/);
  assert.match(page, /context_usage\?\.cache_hit_ratio/);
  assert.match(page, /label: "缓存命中"/);
});
