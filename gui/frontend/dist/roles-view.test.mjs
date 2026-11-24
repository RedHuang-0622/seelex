import { test } from "node:test";
import assert from "node:assert/strict";
import { PRESET_SUBAGENT_ROLES, mergeRoleCatalog, renderRoleList, renderRoleManagementPane, roleAvatar } from "./roles-view.js";
import { memberAvatar } from "./team-board-view.js";

test("PRESET_SUBAGENT_ROLES 包含核心预置子代理目录", () => {
  const ids = PRESET_SUBAGENT_ROLES.map(r => r.id);
  for (const required of [
    "general-purpose",
    "backend-coding",
    "frontend-taste-review-coding",
    "test-case-building",
    "code-review",
    "teacher"
  ]) {
    assert.ok(ids.includes(required), `缺少预置角色 ${required}`);
  }
});

test("roleAvatar 复用与 team-board-view.js 相同的 identicon.js 算法", () => {
  assert.equal(roleAvatar("backend-coding", 28), memberAvatar("backend-coding", 28));
  assert.equal(roleAvatar("general-purpose", 22), memberAvatar("general-purpose", 22));
});

test("mergeRoleCatalog 合并后端下发与本地定制，且保留预置回落", () => {
  const merged = mergeRoleCatalog(
    [{ id: "custom-ops", name: "运维专家", category: "engineering", tools_policy: "readonly" }],
    { "backend-coding": { description: "定制后端说明" } }
  );
  const backend = merged.find(r => r.id === "backend-coding");
  const custom = merged.find(r => r.id === "custom-ops");
  assert.equal(backend.description, "定制后端说明");
  assert.equal(backend.customized, true);
  assert.equal(custom.name, "运维专家");
  assert.equal(custom.tools_policy, "readonly");
});

test("renderRoleList 按分类过滤并输出 identicon 头像与低饱和策略徽标", () => {
  const roles = mergeRoleCatalog();
  const html = renderRoleList(roles, "code-review", "engineering");
  assert.ok(html.includes('data-role-id="code-review"'));
  assert.ok(html.includes('class="identicon"'));
  assert.ok(html.includes('data-identicon="agent:code-review"'));
  assert.ok(html.includes("只读"));
  assert.ok(!html.includes('data-role-id="teacher"'), "软工分类不应包含教学角色");
});

test("renderRoleManagementPane 渲染预置选择器与编辑表单并转义输入", () => {
  const roles = mergeRoleCatalog();
  const html = renderRoleManagementPane(
    { ...roles[0], name: '<script>alert(1)</script>' },
    { plugins: [{ name: "software-engineering" }, { name: "design-studio" }] }
  );
  assert.ok(html.includes('id="role-preset-select"'));
  assert.ok(html.includes('id="role-editor-form"'));
  assert.ok(html.includes('id="role-edit-plugin"'));
  assert.ok(html.includes("software-engineering"));
  assert.ok(!html.includes("<script>alert(1)</script>"));
  assert.ok(html.includes("&lt;script&gt;alert(1)&lt;/script&gt;"));
});
