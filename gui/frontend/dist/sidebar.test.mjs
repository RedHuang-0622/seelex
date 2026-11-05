import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { TITLE_TAILS_KEY, duplicateSuffix, titleSuffix, readTitleTails, writeTitleTails, sessionTitleFromMessages } from "./sidebar.js";

function fakeStorage(initial = {}) {
  const map = new Map(Object.entries(initial));
  return {
    getItem: key => (map.has(key) ? map.get(key) : null),
    setItem: (key, value) => map.set(key, String(value))
  };
}

test("duplicateSuffix appends ordinal only for repeated names", () => {
  assert.equal(duplicateSuffix(1, 1), "");
  assert.equal(duplicateSuffix(2, 1), "");
  assert.equal(duplicateSuffix(1, 3), " (1)");
  assert.equal(duplicateSuffix(2, 3), " (2)");
  assert.equal(duplicateSuffix(3, 3), " (3)");
  // 非法输入不崩溃。
  assert.equal(duplicateSuffix(0, 2), "");
  assert.equal(duplicateSuffix(null, 2), "");
});

test("titleSuffix only numbers duplicates (1 stays plain)", () => {
  assert.equal(titleSuffix(1), "");
  assert.equal(titleSuffix(2), " (2)");
  assert.equal(titleSuffix(3), " (3)");
  assert.equal(titleSuffix(0), "");
  assert.equal(titleSuffix(null), "");
});

test("sessionTitleFromMessages uses the first real user line", () => {
  assert.equal(sessionTitleFromMessages([
    { role: "system", content: "injected context" },
    { role: "user", content: "\n看看你在哪个工作目录？\n第二行" },
  ]), "看看你在哪个工作目录？");
  assert.equal(sessionTitleFromMessages([
    { role: "assistant", content: "reply" },
  ]), "");
});

test("title tails persist as name -> tail number key-value pair", () => {
  const storage = fakeStorage();
  assert.deepEqual(readTitleTails(storage), {});
  writeTitleTails({ "你好": 3, "审查": 2 }, storage);
  assert.equal(storage.getItem(TITLE_TAILS_KEY), JSON.stringify({ "你好": 3, "审查": 2 }));
  assert.deepEqual(readTitleTails(storage), { "你好": 3, "审查": 2 });
  // 损坏存档回退空。
  const broken = fakeStorage({ [TITLE_TAILS_KEY]: "not-json" });
  assert.deepEqual(readTitleTails(broken), {});
});

// 会话树的当前行补行规则（2026-07 用户报告：新建的「工作区会话」一开始落进
// 「未关联会话」）。草稿行由后端草稿槽下发并带工作区绑定，渲染层不得再自己补
// 一行——那行没有分组归属（只能进「未关联会话」），也没有标题。
test("渲染层不给草稿补当前会话行（草稿行只由后端草稿槽下发）", async () => {
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  const lines = app.split("\n");
  const hits = lines.flatMap((line, index) =>
    line.includes("items.unshift({ id: currentID") ? [index] : []
  );
  assert.equal(hits.length, 1, "「当前会话补行」应当只有一处（renderSessions）");
  assert.match(
    lines[hits[0] - 1],
    /if \(currentID && !current\.draft/,
    "补行必须排除草稿：current.draft 时草稿行只认后端草稿槽那一行",
  );
});

// 置顶/别名不再是本模块职责：它们作为会话展示元数据由后端持久化，侧栏只读快照
// 下发的 session.meta（写入经 Bridge.SetSessionMeta），因此 localStorage 辅助
// 函数已整体删除。
//
// 标题截断（原 truncateTitle，把标题砍成 5 个字）也已删除：条目改成「标题段 +
// ⋯ 段」后，标题段由 CSS 省略号按栏宽截断，完整标题与时间/token 走共享提示气泡
// （见 app.js 的 paintTip），不再在数据层砍字——砍字会让「同名前缀会话」无法区分。
