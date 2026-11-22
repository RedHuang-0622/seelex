// 「每账号上下文窗口」在设置弹窗里的接线（index.html 的落点 + app.js 的读写 + 取值
// 面与后端口径一致）。
//
// 现场：窗口的优先级在后端（账号级 > seelex.yaml 全局 > 账号档），所以前端**不自己算**，
// 只渲染快照下发的生效值；挡位表也来自后端。最容易漏的三处：注册表漏登记
// （`elements["account-windows"]` 静默为 undefined）、提交失败不回滚（控件停在一个其实
// 没生效的值上）、挡位表前端另抄一份（改后端不生效）。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { ACCOUNT_WINDOW_CUSTOM, accountWindowLabel, accountWindowOptions, normalizeAccountWindowInput } from "./account-window.js";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

test("取值面：短标签 / 挡位选项 / 自定义输入归一", () => {
  assert.equal(accountWindowLabel(400000), "400k");
  assert.equal(accountWindowLabel(1000000), "1M");
  assert.equal(accountWindowLabel(0), "未设置");
  assert.equal(accountWindowLabel("x"), "未设置");

  const options = accountWindowOptions([200000, 400000, 600000, 1000000]);
  assert.deepEqual(options.map(option => option.value), ["200000", "400000", "600000", "1000000", ACCOUNT_WINDOW_CUSTOM]);
  assert.equal(options[0].label, "200k");
  assert.equal(options.at(-1).label, "自定义…");
  // 脏挡位（后端给错东西）被滤掉，但「自定义」永远在。
  assert.deepEqual(accountWindowOptions([0, -1, "x", 200000]).map(option => option.value), ["200000", ACCOUNT_WINDOW_CUSTOM]);

  assert.equal(normalizeAccountWindowInput("500000"), 500000);
  assert.equal(normalizeAccountWindowInput(" 500000 "), 500000);
  for (const bad of ["", "   ", "0", "-1", "4e5", "400k", "abc"]) {
    assert.equal(normalizeAccountWindowInput(bad), null, `"${bad}" 不该被当成合法窗口`);
  }
});

test("每账号上下文窗口的界面入口随角色权限面板退场（权限 v2 S3c）", async () => {
  const html = await read("index.html");
  const app = await read("app.js");
  const modal = html.match(/<div id="settings-modal"[\s\S]*?\n  <\/div>/);
  assert.ok(modal, "要找得到 #settings-modal");
  const body = modal[0];
  assert.doesNotMatch(body, /id="role-settings-section"/, "角色页已退场");
  assert.doesNotMatch(body, /id="permission-role-board"/, "角色卡（账户行宿主）已退场");
  assert.doesNotMatch(app, /data-role-account-window/);
  assert.doesNotMatch(app, /role-permission-board/, "渲染模块与调用点都已删除");
  // 纯取值面与后端挡位表仍在（下面两条用例继续钉）；接线等 S4 重建前端时恢复。
  const valueSurface = await read("account-window.js");
  assert.match(valueSurface, /export function accountWindowOptions/);
});

test("app.js 不再接线上下文窗口（面板退场后无宿主）", async () => {
  const app = await read("app.js");
  assert.doesNotMatch(app, /AccountWindowPresets/, "挡位表拉取随面板退场");
  assert.doesNotMatch(app, /invoke\("SetAccountWindow"/, "提交随面板退场");
});

test("挡位表两端同源（contract/dto 是唯一事实源）", async () => {
  const go = await readFile(
    new URL("../../../contract/dto/account_window.go", import.meta.url),
    "utf8",
  );
  const validator = await readFile(
    new URL("../../../backend/limit/accountwindow/accountwindow.go", import.meta.url),
    "utf8",
  );
  const presets = go.match(/func AccountWindowPresets\(\) \[\]int \{\s*return \[\]int\{([^}]*)\}/);
  assert.ok(presets, "要在 contract/dto/account_window.go 里找到挡位表");
  const values = presets[1].split(",").map(part => Number(part.replace(/_/g, "").trim())).filter(value => Number.isFinite(value));
  assert.deepEqual(values, [200000, 400000, 600000, 1000000], "挡位表就是这四挡（后端下发，前端不另抄）");
  assert.match(validator, /func Validate\(/, "校验面归后端（判据在 accountwindow，用例在 application/core）");
});
