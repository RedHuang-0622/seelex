// agent-profile-labels.test.mjs — 「role 一律写 id，显示名只在前端翻译」这条裁决的
// 前端判据（用户裁决 2026-12）。
//
// 钉住三件事：
//   1. 表本身与出厂目录 `agents/<id>/agent.md` 的 name **逐个对齐**（后端改真名而
//      前端没跟上必须在这里红，不靠人记）；
//   2. 认不出的串原样返回——老会话档案里存的可能是旧口径显示名，那种串照原样给人
//      看，不许空白、不许 undefined；
//   3. 渲染层真的翻译了：子代理页的「角色」格与 Dot 派工看板的 worker 角色格都按 id
//      翻成名字，且 identicon seed 仍然吃 id（重启后头像不换人）。

import assert from "node:assert/strict";
import test from "node:test";
import { readdir, readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";

import { AGENT_PROFILE_NAMES, agentProfileLabel } from "./agent-profile-labels.js";
import { subagentRoleText } from "./page-subagent.js";
import { renderDotWorkerPointers, renderDotTaskBoard } from "./dot-view.js";
import { subagentAvatarSeed } from "./work-table.js";

// 出厂目录在仓库根：本文件在 gui/frontend/dist/，向上三级是仓库根。
async function builtinProfiles() {
  const root = new URL("../../../agents/", import.meta.url);
  const entries = await readdir(root, { withFileTypes: true });
  const out = [];
  for (const entry of entries) {
    if (!entry.isDirectory()) continue;
    const raw = await readFile(new URL(`${entry.name}/agent.md`, root), "utf8");
    const id = (raw.match(/^id:\s*(.+)$/m) || [])[1];
    const name = (raw.match(/^name:\s*(.+)$/m) || [])[1];
    out.push({ id: String(id || "").trim(), name: String(name || "").trim() });
  }
  return out;
}

test("Agent Profile 展示名表与出厂 agents/ 目录逐个对齐（漂移即红）", async () => {
  const profiles = await builtinProfiles();
  assert.ok(profiles.length >= 20, `出厂目录读到的 profile 太少：${profiles.length}`);

  const missing = profiles.filter(p => !(p.id in AGENT_PROFILE_NAMES)).map(p => p.id);
  assert.deepEqual(missing, [], `这些出厂 profile 没进前端展示名表：${missing.join(", ")}`);

  const stale = Object.keys(AGENT_PROFILE_NAMES).filter(id => !profiles.some(p => p.id === id));
  assert.deepEqual(stale, [], `前端表里有出厂目录已经没有的 id：${stale.join(", ")}`);

  const wrong = profiles
    .filter(p => p.id in AGENT_PROFILE_NAMES && AGENT_PROFILE_NAMES[p.id] !== p.name)
    .map(p => `${p.id}: 前端=${AGENT_PROFILE_NAMES[p.id]} 后端=${p.name}`);
  assert.deepEqual(wrong, [], `展示名与出厂目录不一致：\n${wrong.join("\n")}`);
});

test("agentProfileLabel 认得出 id 就翻，认不出原样返回", () => {
  assert.equal(agentProfileLabel("backend-coding"), "Backend Coding");
  assert.equal(agentProfileLabel("  backend-coding  "), "Backend Coding");
  assert.equal(agentProfileLabel("general-purpose"), "General Purpose Subagent");

  // 老数据 / 用户自建 profile / 后端新加的 profile：原样显示，不空白。
  assert.equal(agentProfileLabel("backend-coding-v2"), "backend-coding-v2");
  assert.equal(agentProfileLabel("Backend Coding"), "Backend Coding");
  assert.equal(agentProfileLabel("自建角色"), "自建角色");

  // 空值统一给空串（调用点自己决定占位符）。
  assert.equal(agentProfileLabel(""), "");
  assert.equal(agentProfileLabel("   "), "");
  assert.equal(agentProfileLabel(null), "");
  assert.equal(agentProfileLabel(undefined), "");
});

test("子代理页「角色」格：id 翻成名字，老显示名原样显示不空白", () => {
  // 新口径：详情/树节点给的都是 id。
  assert.equal(subagentRoleText({ role: "backend-coding" }, null), "Backend Coding");
  assert.equal(subagentRoleText(null, { role: "code-reviewer" }), "Code Reviewer");
  // 详情优先于树节点（权威顺序不变）。
  assert.equal(subagentRoleText({ role: "teacher" }, { role: "pdf-review" }), "PDF Review");
  // 历史兼容：老会话存的是显示名，原样显示，不显示空白/undefined。
  assert.equal(subagentRoleText({ role: "Backend Coding" }, null), "Backend Coding");
  // 两处都没有才给占位符（既有口径）。
  assert.equal(subagentRoleText({ role: "" }, null), "—");
  assert.equal(subagentRoleText(null, null), "—");
});

test("Dot 派工看板 worker 角色格：role_id 翻成名字，认不出原样", () => {
  const records = [{
    dispatch_id: "d-1",
    owner_dot_id: "dot-1",
    key_session_id: "chat-1",
    instruction_summary: "把导出提速",
    aggregate_state: "running",
    workers: [
      { worker_session_id: "w-1", role_id: "backend-coding", status: "running", target_workspace_id: "proj-a", delivery_read_state: "none" },
      { worker_session_id: "w-2", role_id: "my-own-role", status: "running", target_workspace_id: "proj-b", delivery_read_state: "none" },
      { worker_session_id: "w-3", role_id: "", status: "running", target_workspace_id: "proj-c", delivery_read_state: "none" }
    ]
  }];
  const html = renderDotTaskBoard(records, "dot-1");
  assert.ok(html.includes(`<span class="dot-worker-role">Backend Coding</span>`), "role_id=backend-coding 没翻成展示名");
  assert.ok(html.includes(`<span class="dot-worker-role">my-own-role</span>`), "认不出的 role_id 必须原样显示");
  assert.ok(html.includes(`<span class="dot-worker-role">worker</span>`), "空 role_id 才回落占位词");
  assert.ok(!html.includes(`<span class="dot-worker-role">backend-coding</span>`), "role_id 不该原样出现在角色格里");

  const pointers = renderDotWorkerPointers(records, []);
  assert.ok(pointers.includes(`<span class="dot-worker-role">Backend Coding</span>`));
});

test("identicon seed 仍然吃 id：翻译只发生在显示上，头像键不变", () => {
  // 头像 seed 的唯一判据（work-table.js subagentAvatarSeed）优先取 role 原值——
  // role 现在是 id，所以重启/reindex 后同一子代理的头像稳定不换人。
  assert.equal(subagentAvatarSeed({ role: "backend-coding", source_id: "s-1", id: "s-1" }), "backend-coding");
  assert.notEqual(
    subagentAvatarSeed({ role: "backend-coding", id: "s-1" }),
    subagentAvatarSeed({ role: agentProfileLabel("backend-coding"), id: "s-1" }),
    "seed 不能被展示名替换（换名就换脸）"
  );
});
