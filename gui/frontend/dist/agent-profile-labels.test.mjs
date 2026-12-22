// agent-profile-labels.test.mjs — Role 显示名翻译单一事实源门禁。
//
// 钉住四件事：
//   1. agent-profile-labels.js 零硬编码后端 Profile 名单（全部由后端 runtime.agent_profiles 下发）；
//   2. setAgentProfiles 注入出厂目录 + 用户自建 Role 后，两者都能正确翻译；
//   3. 认不出的串原样返回，空值返回空串；
//   4. 子代理页「角色」格与 Dot 派工看板 worker 角色格消费同一翻译口，且 identicon seed 仍吃 id。

import assert from "node:assert/strict";
import test from "node:test";
import { readdir, readFile } from "node:fs/promises";

import { agentProfileLabel, clearAgentProfiles, setAgentProfiles } from "./agent-profile-labels.js";
import { subagentRoleText } from "./page-subagent.js";
import { renderDotWorkerPointers, renderDotTaskBoard } from "./dot-view.js";
import { subagentAvatarSeed } from "./work-table.js";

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

test("agent-profile-labels.js 不得硬编码后端 Profile 名单", async () => {
  const src = await readFile(new URL("./agent-profile-labels.js", import.meta.url), "utf8");
  assert.doesNotMatch(src, /AGENT_PROFILE_NAMES/, "不得保留硬编码的 AGENT_PROFILE_NAMES 表");
  assert.doesNotMatch(src, /"backend-coding"/, "不得硬编码具体出厂 Profile ID");
  assert.doesNotMatch(src, /"product-manager"/, "不得硬编码具体出厂 Profile ID");
});

test("setAgentProfiles 同步出厂目录与用户自建 Role 后，agentProfileLabel 正确翻译并原样兜底未知串", async () => {
  clearAgentProfiles();
  const profiles = await builtinProfiles();
  assert.ok(profiles.length >= 20, `出厂目录读到的 profile 太少：${profiles.length}`);
  setAgentProfiles([
    ...profiles,
    { id: "my-custom-auditor", name: "安全审计专家" }
  ]);

  assert.equal(agentProfileLabel("backend-coding"), "Backend Coding");
  assert.equal(agentProfileLabel("  product-manager  "), "Product Manager");
  assert.equal(agentProfileLabel("my-custom-auditor"), "安全审计专家");

  // 未知串 / 老会话显示名：原样显示，不空白。
  assert.equal(agentProfileLabel("backend-coding-v2"), "backend-coding-v2");
  assert.equal(agentProfileLabel("Backend Coding"), "Backend Coding");
  assert.equal(agentProfileLabel("自建角色"), "自建角色");

  // 空值统一给空串。
  assert.equal(agentProfileLabel(""), "");
  assert.equal(agentProfileLabel("   "), "");
  assert.equal(agentProfileLabel(null), "");
  assert.equal(agentProfileLabel(undefined), "");
});

test("子代理页「角色」格与 Dot 派工看板消费后端同步的展示名，且 identicon seed 仍吃 id", async () => {
  const profiles = await builtinProfiles();
  setAgentProfiles(profiles);

  assert.equal(subagentRoleText({ role: "backend-coding" }, null), "Backend Coding");
  assert.equal(subagentRoleText(null, { role: "code-reviewer" }), "Code Reviewer");
  assert.equal(subagentRoleText({ role: "teacher" }, { role: "pdf-review" }), "PDF Review");
  assert.equal(subagentRoleText({ role: "Backend Coding" }, null), "Backend Coding");
  assert.equal(subagentRoleText({ role: "" }, null), "—");
  assert.equal(subagentRoleText(null, null), "—");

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
  assert.ok(html.includes(`<span class="dot-worker-role">Backend Coding</span>`));
  assert.ok(html.includes(`<span class="dot-worker-role">my-own-role</span>`));
  assert.ok(html.includes(`<span class="dot-worker-role">worker</span>`));

  const pointers = renderDotWorkerPointers(records, []);
  assert.ok(pointers.includes(`<span class="dot-worker-role">Backend Coding</span>`));

  assert.equal(subagentAvatarSeed({ role: "backend-coding", source_id: "s-1", id: "s-1" }), "backend-coding");
  assert.notEqual(
    subagentAvatarSeed({ role: "backend-coding", id: "s-1" }),
    subagentAvatarSeed({ role: agentProfileLabel("backend-coding"), id: "s-1" }),
    "seed 不能被展示名替换"
  );
  clearAgentProfiles();
});
