import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

import {
  ICON_SET_BUILTIN,
  ICON_SET_MATERIAL_SYMBOLS,
  ICON_NAMES,
  createIconRegistry
} from "./icon-registry.js";

const {
  ICON_SET_OPTIONS,
  ICON_OVERRIDE_GROUPS,
  buildOverridePayload,
  formatIconStatus,
  createIconSettingsController
} = await import("./icon-settings.js");

test("设置面暴露内置默认与 Google Material Symbols 两套图标集，以及工具/按钮两组覆盖槽位", () => {
  assert.deepEqual(
    ICON_SET_OPTIONS.map(item => item.id),
    [ICON_SET_BUILTIN, ICON_SET_MATERIAL_SYMBOLS]
  );
  assert.deepEqual(
    ICON_OVERRIDE_GROUPS.map(group => group.id),
    ["tool", "button"]
  );
  for (const group of ICON_OVERRIDE_GROUPS) {
    assert.ok(group.items.length > 0, `分组 ${group.id} 不能为空`);
    for (const item of group.items) {
      assert.ok(ICON_NAMES.includes(item.slot), `设置面槽位 ${item.slot} 必须在唯一注册表内`);
      assert.ok(item.label && item.label.trim().length > 0, `槽位 ${item.slot} 必须有可读中文名`);
    }
  }
});

test("buildOverridePayload 保留既有覆盖，更新目标槽位，空值删除该槽位", () => {
  const base = {
    send: { spec: "material-symbols:send", status: "ok" },
    terminal: { spec: "custom:my-term", status: "ok" }
  };
  assert.deepEqual(buildOverridePayload(base, "send", "builtin:star"), {
    send: "builtin:star",
    terminal: "custom:my-term"
  });
  assert.deepEqual(buildOverridePayload(base, "send", ""), {
    terminal: "custom:my-term"
  });
});

test("formatIconStatus 在降级或写入失败时显式出声，绝不静默", () => {
  const okText = formatIconStatus({ set: ICON_SET_BUILTIN, overrides: {} }, [], "");
  assert.match(okText, /内置默认/);
  assert.match(okText, /离线/);

  const degradedText = formatIconStatus(
    { set: ICON_SET_MATERIAL_SYMBOLS, overrides: { send: { spec: "custom:ghost", status: "missing", note: "自定义图标不存在: ghost.svg" } } },
    ["自定义图标不存在: ghost.svg"],
    ""
  );
  assert.match(degradedText, /降级/);
  assert.match(degradedText, /ghost\.svg/);

  const errText = formatIconStatus({ set: ICON_SET_BUILTIN, overrides: {} }, [], "未知图标集 \"cdn\"");
  assert.match(errText, /未生效/);
  assert.match(errText, /cdn/);
});

test("设置面读写：启动读回、切换图标集、逐项覆盖工具/按钮图标并即时重注水", async () => {
  const registry = createIconRegistry({
    builtin: {
      send: { shape: "stroke", paths: '<path d="B-SEND"/>' },
      terminal: { shape: "stroke", paths: '<path d="B-TERM"/>' },
      search: { shape: "stroke", paths: '<path d="B-SEARCH"/>' },
      star: { shape: "stroke", paths: '<path d="B-STAR"/>' }
    },
    material: {
      send: '<path d="M-SEND"/>',
      terminal: '<path d="M-TERM"/>',
      search: '<path d="M-SEARCH"/>',
      star: '<path d="M-STAR"/>'
    }
  });

  const calls = [];
  let hydrated = 0;
  let stored = { set: ICON_SET_BUILTIN, overrides: {} };
  const invoke = async (method, ...args) => {
    calls.push([method, ...args]);
    if (method === "IconPreferences") {
      return structuredClone(stored);
    }
    if (method === "SetIconPreferences") {
      const [set, overrides] = args;
      if (set !== ICON_SET_BUILTIN && set !== ICON_SET_MATERIAL_SYMBOLS) {
        throw new Error(`未知图标集 "${set}"`);
      }
      const nextOverrides = {};
      for (const [slot, spec] of Object.entries(overrides || {})) {
        if (!String(spec).includes(":")) {
          throw new Error(`图标覆盖规格 "${spec}" 必须是 <source>:<name>`);
        }
        if (spec === "custom:ghost") {
          nextOverrides[slot] = { spec, status: "missing", note: "自定义图标不存在: ghost.svg" };
        } else {
          nextOverrides[slot] = { spec, status: "ok" };
        }
      }
      stored = { set, overrides: nextOverrides };
      return structuredClone(stored);
    }
    throw new Error(`unexpected method ${method}`);
  };

  const controller = createIconSettingsController({
    registry,
    invoke,
    onHydrate: () => { hydrated += 1; }
  });

  await controller.load();
  assert.equal(calls[0][0], "IconPreferences");
  assert.equal(registry.preferences().set, ICON_SET_BUILTIN);
  assert.equal(hydrated, 1);

  // 整体切换到 Google Material Symbols
  const switched = await controller.selectSet(ICON_SET_MATERIAL_SYMBOLS);
  assert.equal(switched.ok, true);
  assert.equal(registry.preferences().set, ICON_SET_MATERIAL_SYMBOLS);
  assert.equal(registry.resolve("send").tier, "set");
  assert.equal(hydrated, 2);

  // 逐项覆盖按钮图标 send → builtin:star
  const overrideRes = await controller.setOverride("send", "builtin:star");
  assert.equal(overrideRes.ok, true);
  assert.equal(registry.resolve("send").tier, "override");
  assert.match(registry.render("send", 16), /B-STAR/);
  assert.equal(hydrated, 3);

  // 自定义图标指向不存在 → 显式降级并出声
  const missingRes = await controller.setOverride("terminal", "custom:ghost");
  assert.equal(missingRes.ok, true);
  assert.equal(registry.resolve("terminal").tier, "set");
  assert.match(controller.statusText(), /ghost\.svg/);

  // 未知图标集 → 显式失败，档位保持不变
  const badSet = await controller.selectSet("cdn");
  assert.equal(badSet.ok, false);
  assert.equal(registry.preferences().set, ICON_SET_MATERIAL_SYMBOLS);
  assert.match(controller.statusText(), /cdn/);

  // 畸形覆盖规格 → 显式失败，覆盖保持不变
  const badSpec = await controller.setOverride("send", "rocket_launch");
  assert.equal(badSpec.ok, false);
  assert.equal(registry.resolve("send").tier, "override");
  assert.match(controller.statusText(), /<source>:<name>/);
});

test("上游接线门禁：index.html 挂点与 app.js 启动读回 + 订阅重注水", async () => {
  const html = await readFile(new URL("./index.html", import.meta.url), "utf8");
  const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");

  assert.match(html, /id="icon-set-picker"/, "index.html 缺少图标集选择器挂点");
  assert.match(html, /id="icon-override-workbench"/, "index.html 缺少逐项覆盖工作台挂点");
  assert.match(html, /id="icon-settings-status"/, "index.html 缺少图标设置状态行");
  assert.match(appSource, /icon-settings\.js/, "app.js 未引入 icon-settings.js");
  assert.match(appSource, /subscribeIconPreferences/, "app.js 未订阅注册表变更以即时重注水");
});
