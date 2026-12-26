import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const DIST = path.dirname(fileURLToPath(import.meta.url));
const html = fs.readFileSync(path.join(DIST, "index.html"), "utf8");
const appJs = fs.readFileSync(path.join(DIST, "app.js"), "utf8");
const css = fs.readFileSync(path.join(DIST, "styles.css"), "utf8");

test("设置 → 模型与账户：HTML 保留按角色配置入口与完整添加/编辑表单（角色/模型/API Key/供应商/接口地址/思考强度）", () => {
  assert.match(html, /id="settings-account-overview"[^>]*class="settings-role-accounts-host"/);
  assert.match(html, /id="settings-account-add-btn"/);
  assert.match(html, /id="account-add-role"/);
  assert.match(html, /id="account-add-model"/);
  assert.match(html, /id="account-add-api-key"/);
  assert.match(html, /id="account-add-provider"/);
  assert.match(html, /id="account-add-base-url"/);
  assert.match(html, /id="account-add-effort"/);
});

test("设置 → 模型与账户：app.js 按角色分组渲染，支持各角色添加、编辑、删除与优先账户切换", () => {
  assert.match(appJs, /async function syncRoleAccounts\(\)/);
  assert.match(appJs, /invoke\("RoleAccounts"\)/);
  assert.match(appJs, /invoke\("AccountRoles"\)/);
  assert.match(appJs, /data-role-account-add=/);
  assert.match(appJs, /data-account-edit=/);
  assert.match(appJs, /data-account-delete=/);
  assert.match(appJs, /data-role-account-select=/);
  assert.match(appJs, /invoke\("SetRoleAccount", role, account\)/);
  assert.match(appJs, /openAccountEdit\(editBtn\.dataset\.accountEdit/);
  assert.match(appJs, /openAccountDelete\(deleteBtn\.dataset\.accountDelete/);
});

test("设置 → 模型与账户：CSS 包含角色分组卡片与操作按钮样式", () => {
  assert.match(css, /\.settings-role-account-group\s*\{/);
  assert.match(css, /\.settings-role-account-head\s*\{/);
  assert.match(css, /\.settings-role-account-select\s*\{/);
  assert.match(css, /\.settings-account-card-actions\s*\{/);
});
