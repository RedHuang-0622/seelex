import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { deriveRoleCategories, mergeRoleCatalog, renderRoleList, renderRoleManagementPane, roleAvatar } from "./roles-view.js";
import { memberAvatar } from "./team-board-view.js";

const SAMPLE_BACKEND_PROFILES = [
  {
    id: "backend-coding",
    name: "Backend Coding",
    domain: "engineering",
    description: "Go/Python 后端实现与并发安全",
    kind: "subagent",
    tools_policy: "readwrite",
    plugins: ["software-engineering"],
    skills: [],
    system_prompt: "你是后端开发子代理。",
    origin: "builtin"
  },
  {
    id: "code-reviewer",
    name: "Code Reviewer",
    domain: "engineering",
    description: "只读沙箱审查",
    kind: "subagent",
    tools_policy: "readonly",
    plugins: ["software-engineering"],
    skills: [],
    system_prompt: "你是只读审查子代理。",
    origin: "builtin"
  },
  {
    id: "product-manager",
    name: "Product Manager",
    domain: "product",
    description: "需求澄清与验收口径",
    kind: "subagent",
    tools_policy: "readonly",
    plugins: [],
    skills: [],
    system_prompt: "你是产品经理子代理。",
    origin: "builtin"
  },
  {
    id: "custom-ops",
    name: "运维专家",
    domain: "ops",
    description: "自建运维角色",
    kind: "subagent",
    tools_policy: "readwrite",
    plugins: [],
    skills: [],
    system_prompt: "你是自建运维角色。",
    origin: "user"
  }
];

test("roles-view.js 不得硬编码 PRESET_SUBAGENT_ROLES 或固定 ROLE_CATEGORIES", async () => {
  const src = await readFile(new URL("./roles-view.js", import.meta.url), "utf8");
  assert.doesNotMatch(src, /PRESET_SUBAGENT_ROLES/, "不得保留硬编码的 PRESET_SUBAGENT_ROLES");
  assert.doesNotMatch(src, /ROLE_CATEGORIES/, "不得保留硬编码的 ROLE_CATEGORIES");
});

test("roleAvatar 复用与 team-board-view.js 相同的 identicon.js 算法", () => {
  assert.equal(roleAvatar("backend-coding", 28), memberAvatar("backend-coding", 28));
  assert.equal(roleAvatar("general-purpose", 22), memberAvatar("general-purpose", 22));
});

test("mergeRoleCatalog 直接归一化后端 AgentProfile 目录并动态派生分类", () => {
  const merged = mergeRoleCatalog(SAMPLE_BACKEND_PROFILES);
  assert.equal(merged.length, 4);
  assert.equal(merged.find(r => r.id === "product-manager")?.origin, "builtin");
  assert.equal(merged.find(r => r.id === "custom-ops")?.origin, "user");

  const cats = deriveRoleCategories(merged);
  assert.deepEqual(cats.map(c => c.id), ["all", "engineering", "product", "ops"]);
});

test("renderRoleList 按动态分类过滤并输出 identicon 头像与可读策略徽标", () => {
  const roles = mergeRoleCatalog(SAMPLE_BACKEND_PROFILES);
  const html = renderRoleList(roles, "code-reviewer", "engineering");
  assert.ok(html.includes('data-role-id="code-reviewer"'));
  assert.ok(html.includes('class="identicon"'));
  assert.ok(html.includes('data-identicon="agent:code-reviewer"'));
  assert.ok(html.includes("只读"));
  assert.ok(!html.includes('data-role-id="product-manager"'), "工程分类不应包含产品角色");
});

test("renderRoleManagementPane 消费后端模板列表并转义输入", () => {
  const roles = mergeRoleCatalog(SAMPLE_BACKEND_PROFILES);
  const html = renderRoleManagementPane(
    { ...roles[0], name: '<script>alert(1)</script>' },
    { plugins: [{ name: "software-engineering" }, { name: "design-studio" }], presets: roles }
  );
  assert.ok(html.includes('id="role-preset-select"'));
  assert.ok(html.includes('id="role-editor-form"'));
  assert.ok(html.includes('id="role-edit-plugin"'));
  assert.ok(html.includes("software-engineering"));
  assert.ok(html.includes("product-manager"));
  assert.ok(!html.includes("<script>alert(1)</script>"));
  assert.ok(html.includes("&lt;script&gt;alert(1)&lt;/script&gt;"));
});
