// session-list-filter.test.mjs — 会话列表客户端过滤（D21）的行为与结构门禁。
//
// 判据（E11）：hub 的 `session.list` **不再**剔除下级会话行（B4 已反转服务端过滤）；
// GUI 与 TUI 各自按 `is_subsession` 过滤。GUI 侧的唯一判据是
// `session-list-filter.js` 的 `sessionListRows`，`app.js` 只在侧栏渲染入口调用一次。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { sessionListRows } from "./session-list-filter.js";
import { sessionToneLabel } from "./session-status.js";

test("下级会话行（is_subsession=true）被剔除，顶层行保留", () => {
  const rows = sessionListRows([
    { id: "parent", status: "idle", is_subsession: false },
    { id: "child", status: "running", is_subsession: true }
  ]);
  assert.deepEqual(rows.map(row => row.id), ["parent"]);
});

test("pending 行保留，并显示为「等待中」", () => {
  const rows = sessionListRows([
    { id: "parent", status: "pending", is_subsession: false },
    { id: "child", status: "running", is_subsession: true }
  ]);
  assert.deepEqual(rows.map(row => row.id), ["parent"]);
  assert.equal(sessionToneLabel(rows[0]), "等待中");
});

test("字段缺失按顶层处理（旧 hub / 非下级会话）", () => {
  const rows = sessionListRows([{ id: "legacy", status: "idle" }]);
  assert.deepEqual(rows.map(row => row.id), ["legacy"]);
});

test("is_subsession 只认布尔 true：字符串/假值都不当子会话", () => {
  const rows = sessionListRows([
    { id: "a", is_subsession: "true" },
    { id: "b", is_subsession: false },
    { id: "c", is_subsession: 0 }
  ]);
  assert.deepEqual(rows.map(row => row.id), ["a", "b", "c"]);
});

test("非数组与空值安全：返回空数组，不抛错", () => {
  assert.deepEqual(sessionListRows(null), []);
  assert.deepEqual(sessionListRows(undefined), []);
  assert.deepEqual(sessionListRows("nope"), []);
});

test("app.js 只在侧栏渲染入口调用一次过滤（判据唯一、接线唯一）", async () => {
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  const hits = app.split("\n").filter(line => line.includes("sessionListRows("));
  assert.equal(hits.length, 1, "sessionListRows 在 app.js 里必须恰好一处调用");
  const lines = app.split("\n");
  const index = lines.findIndex(line => line.includes("sessionListRows("));
  const start = lines.findIndex(line => line.startsWith("function renderSessions("));
  assert.notEqual(start, -1, "找不到 renderSessions");
  assert.ok(index > start, "过滤必须发生在 renderSessions 内部（侧栏唯一入口）");
  assert.match(lines[index], /sessions\s*=\s*sessionListRows\(sessions\)/, "过滤必须直接产出渲染用的行数组");
});
