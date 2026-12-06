// 状态子页与对话区压缩状态栏口径（2026-12-06 重构）：
//   ① 设置页只负责平台数据监控的开关与脚本配置，不承载实时读数；
//   ② 右侧「状态」折叠区去掉旧键值表与前端压缩 seq 占位，改为遥测卡片与进程/会话内存视图；
//   ③ 后端上下文压缩加载保持不变，前端改为在对话区底部状态栏显示 compacting / async compact。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

test("右侧状态区已移除压缩 seq 占位，只保留遥测状态容器", async () => {
  const html = await read("index.html");
  const start = html.indexOf('id="status-panel"');
  assert.ok(start > 0, "状态折叠区必须存在");
  const details = html.slice(start, html.indexOf("</details>", start));
  assert.ok(details.includes('id="project-status"'), "状态遥测容器必须存在");
  assert.equal(details.indexOf('id="context-compactions"'), -1, "前端状态区不得再保留压缩 seq 占位");
  assert.equal(details.indexOf(">概要<"), -1, "旧概要占位标题应移除");
});

test("对话区状态栏包含 compacting / async compact 独立徽标位", async () => {
  const html = await read("index.html");
  assert.match(html, /id="composer-status"/);
  assert.match(html, /id="composer-compact-status"/);
});

test("设置页包含独立外挂监控开关与指标勾选，且不混入实时读数面板", async () => {
  const html = await read("index.html");
  assert.match(html, /id="telemetry-settings-group"/);
  assert.match(html, /id="telemetry-enabled-setting"/);
  assert.match(html, /id="telemetry-script-setting"/);
  assert.match(html, /data-telemetry-metric="ttft"/);
  assert.match(html, /data-telemetry-metric="cache_hit"/);
  assert.match(html, /data-telemetry-metric="lru_pool"/);
  assert.match(html, /data-telemetry-metric="dot_mem"/);
});
