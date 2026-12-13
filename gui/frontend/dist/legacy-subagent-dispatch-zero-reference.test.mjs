// legacy-subagent-dispatch-zero-reference.test.mjs —— plan §5.2 前端零引用门禁（B10d）。
//
// 判据：旧子代理派发工具、旧句柄命名空间与已退役运行时投影字段
// （`runtime.subagent_tree` / `runtime.teamwork_board`）在前端存活代码中必须零引用。
//
// 扫描范围：gui/frontend/dist 下全部第一方 .js 与 .html（排除 *.test.mjs 与 vendor/）。

import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import test from "node:test";

const DIST_DIR = new URL(".", import.meta.url);

const RETIRED_DISPATCH_PATTERNS = [
  { label: "subagents_dispatch", pattern: /\bsubagents_dispatch\b/ },
  { label: "subagents_list", pattern: /\bsubagents_list\b/ },
  { label: "subagents_output", pattern: /\bsubagents_output\b/ },
  { label: "subagents_send", pattern: /\bsubagents_send\b/ },
  { label: "subagents_settle", pattern: /\bsubagents_settle\b/ },
  { label: "subagents_kill", pattern: /\bsubagents_kill\b/ },
  { label: "subagents_close", pattern: /\bsubagents_close\b/ },
  { label: "subagent_dispatch", pattern: /\bsubagent_dispatch\b/ },
  { label: "subagent_message", pattern: /\bsubagent_message\b/ },
  { label: "subagent_context", pattern: /\bsubagent_context\b/ },
  { label: "subagent_items", pattern: /\bsubagent_items\b/ },
  { label: "subagent_accept", pattern: /\bsubagent_accept\b/ },
  { label: "subagent_fail", pattern: /\bsubagent_fail\b/ },
  { label: "subagent_recover", pattern: /\bsubagent_recover\b/ },
  { label: "goal_plan", pattern: /\bgoal_plan\b/ },
  { label: "goal_work", pattern: /\bgoal_work\b/ },
  { label: "goal_item", pattern: /\bgoal_item\b/ },
  { label: "goal_join", pattern: /\bgoal_join\b/ },
  { label: "goal_close", pattern: /\bgoal_close\b/ },
  { label: "bs-*", pattern: /\bbs-[0-9]+\b/ },
  { label: "bteam-*", pattern: /\bbteam-[0-9]+\b/ },
  { label: "runtime.subagent_tree", pattern: /runtime(?:\?\.)?\.subagent_tree\b/ },
  { label: "subagent_tree", pattern: /\bsubagent_tree\b/ },
  { label: "runtime.teamwork_board", pattern: /runtime(?:\?\.)?\.teamwork_board\b/ },
  { label: "teamwork_board", pattern: /\bteamwork_board\b/ }
];

async function collectLiveDistFiles(dir = DIST_DIR, prefix = "") {
  const entries = await readdir(dir, { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const rel = prefix ? `${prefix}/${entry.name}` : entry.name;
    if (entry.isDirectory()) {
      if (entry.name === "vendor") continue;
      files.push(...await collectLiveDistFiles(new URL(`${entry.name}/`, dir), rel));
      continue;
    }
    if (/\.test\.mjs$/i.test(entry.name)) continue;
    if (!/\.(?:js|html)$/i.test(entry.name)) continue;
    files.push(rel);
  }
  return files.sort();
}

export function findRetiredDispatchOffenders(filesWithSource) {
  const offenders = [];
  for (const { name, source } of filesWithSource) {
    const lines = source.split("\n");
    for (let i = 0; i < lines.length; i += 1) {
      const line = lines[i];
      for (const { label, pattern } of RETIRED_DISPATCH_PATTERNS) {
        if (pattern.test(line)) {
          offenders.push(`${name}:${i + 1}: [${label}] ${line.trim()}`);
        }
      }
    }
  }
  return offenders;
}

test("旧派发工具与 runtime.subagent_tree / runtime.teamwork_board 在前端存活代码零引用", async () => {
  const names = await collectLiveDistFiles();
  const filesWithSource = await Promise.all(
    names.map(async (name) => ({
      name,
      source: await readFile(new URL(`./${name}`, DIST_DIR), "utf8")
    }))
  );
  const offenders = findRetiredDispatchOffenders(filesWithSource);
  assert.deepEqual(
    offenders,
    [],
    `前端存活代码仍引用已退役旧派发或 runtime.subagent_tree / runtime.teamwork_board：\n${offenders.join("\n")}`
  );
});

test("阴性对照：重新引入旧派发或 runtime.subagent_tree / runtime.teamwork_board 必须判红", () => {
  const bad = findRetiredDispatchOffenders([
    { name: "app.js", source: "const t = snapshot?.runtime?.subagent_tree;" },
    { name: "page-workbench.js", source: "const b = snapshot?.runtime?.teamwork_board;" },
    { name: "tool.js", source: 'call("subagents_dispatch", { handle: "bteam-1" });' }
  ]);
  assert.equal(bad.length, 4, `阴性对照应命中 4 处，实得 ${bad.length}：${bad.join("; ")}`);
});
