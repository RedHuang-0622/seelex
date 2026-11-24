// 设置作用域必须能从结构上区分：应用设置、账户新增二级窗口。
// 这些断言钉住 DOM 归属，不替代 Go 侧的 scope/权限判据。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

function modal(html, id) {
  return html.match(new RegExp(`<div id="${id}"[\\s\\S]*?\\n  </div>`))?.[0] || "";
}

test("设置中心升级为五分类白名单；旧 application 与角色权限分类已退场", async () => {
  const html = await read("index.html");
  const app = await read("app.js");
  const settings = modal(html, "settings-modal");
  assert.match(settings, /id="settings-nav"/);
  assert.match(settings, /id="settings-search-input"/);
  assert.match(settings, /class="settings-search-clear"/);
  assert.match(settings, /class="settings-search-empty"/);

  const expectedPages = ["appearance", "models", "agent", "workbench", "diagnostics"];
  const navPages = Array.from(settings.matchAll(/data-settings-page="([^"]+)"/g), (m) => m[1]);
  const panelPages = Array.from(settings.matchAll(/data-settings-page-panel="([^"]+)"/g), (m) => m[1]);
  assert.deepEqual(navPages, expectedPages, "左侧导航必须精确匹配五分类白名单");
  assert.deepEqual(panelPages, expectedPages, "右侧面板必须精确匹配五分类白名单");

  assert.match(settings, /id="settings-account-overview"/);
  assert.match(settings, /id="settings-account-add-btn"/);
  assert.match(app, /from "\.\/settings-view\.js"/);
  assert.match(app, /createSettingsViewController/);

  assert.doesNotMatch(settings, /data-settings-page="application"/, "旧 application 分类已拆分为五分类");
  assert.doesNotMatch(settings, /data-settings-page="roles"/, "角色与权限一级分类已随面板退场");
  assert.doesNotMatch(settings, /data-settings-page-panel="roles"/);
  assert.doesNotMatch(settings, /id="permission-role-board"/, "全局设置不再出现角色权限板");
  assert.doesNotMatch(html, /id="session-permission-modal"/, "本会话权限弹窗已退场");
  assert.doesNotMatch(settings, /id="account-add-api-key"/, "API Key 表单不得平铺在一级设置");
  assert.doesNotMatch(settings, /id="ssh-env-host"/, "项目 SSH 连接表单不得平铺在应用设置");
});

test("添加账户是独立二级弹窗，凭据字段只在弹窗内", async () => {
  const html = await read("index.html");
  const add = modal(html, "account-add-modal");
  assert.ok(add, "必须有 account-add-modal");
  for (const id of ["account-add-role", "account-add-model", "account-add-api-key", "account-add-submit"]) {
    assert.match(add, new RegExp(`id="${id}"`));
  }
  assert.match(add, /aria-modal="true"/);
  const remove = modal(html, "account-delete-modal");
  for (const id of ["account-delete-close", "account-delete-cancel", "account-delete-confirm"]) {
    assert.match(remove, new RegExp(`id="${id}"`));
  }
});

test("项目环境管理与 SSH 设置已整体退场", async () => {
  const html = await read("index.html");
  const settings = modal(html, "settings-modal");
  for (const gone of [
    "project-settings-modal", "project-settings-button", "ssh-env-list", "ssh-env-add",
    "environment-editor-modal", "ssh-userspace-modal", "session-environment-select",
    "session-ssh-allowed",
  ]) {
    assert.doesNotMatch(html, new RegExp(gone), `${gone} 必须随远端能力一起删除`);
  }
  assert.doesNotMatch(settings, /SSH|ssh-env|session-environment/, "全局设置不得包含 SSH 设置");
});

test("角色权限面板与其渲染模块已退场（权限 v2 S3c）", async () => {
  const html = await read("index.html");
  const app = await read("app.js");
  const settings = modal(html, "settings-modal");
  assert.doesNotMatch(settings, /id="role-settings-section"/, "角色设置段已删除");
  assert.doesNotMatch(settings, /id="role-settings-status"/, "角色设置状态行已删除");
  assert.doesNotMatch(html, /id="perm-toggle"/, "主代理权限向量芯片已删除");
  assert.doesNotMatch(html, /id="permission-tier-list"/, "运行状态里的向量只读镜像已删除");
  assert.doesNotMatch(html, /id="session-permission-board"/, "本会话权限板已删除");
  assert.doesNotMatch(app, /data-role-inherit|data-role-perm-add|data-open-session-permissions/);
  assert.doesNotMatch(app, /SetRoleSessionPermission/, "会话覆盖提交已退场");
  // 面板与取值面模块整份删除：文件不存在即概念消失（不是"留着不用"）。
  await assert.rejects(read("role-permission-board.js"));
  await assert.rejects(read("role-settings.js"));
  // 与权限无关的默认 plugin 下拉仍在应用页。
  assert.match(app, /rolePluginOptionsHTML/);
});

test("弹窗关闭按钮固定在弹窗上沿，不随内容滚动", async () => {
  const css = await read("styles.css");
  assert.match(css, /\.settings-card > \.modal-header,[\s\S]*?position: sticky;[\s\S]*?top: 0;/);
});
