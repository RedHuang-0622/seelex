import test from "node:test";
import assert from "node:assert/strict";
import { readFile, readdir } from "node:fs/promises";

const distURL = new URL("./", import.meta.url);
const registrySource = await readFile(new URL("./icon-registry.js", import.meta.url), "utf8");
const {
  ICON_SET_BUILTIN,
  ICON_SET_MATERIAL_SYMBOLS,
  ICON_SET_IDS,
  ICON_NAMES,
  ICON_ALIASES,
  FALLBACK_ICON_NAME,
  ICON_TABLES,
  canonicalIconName,
  createIconRegistry,
  iconRegistry
} = await import("./icon-registry.js");

// 非图标 SVG：身份几何（identicon）、统计图（tool-record-board）、fork 连线（tree-fork）
// 都不是"语义名 → 图标"的词表，不在本门禁的收敛范围内。
const NON_ICON_SVG = new Set(["identicon.js", "tool-record-board.js", "tree-fork.js"]);

async function distScripts() {
  const names = await readdir(distURL);
  return names.filter(name => name.endsWith(".js") && !name.endsWith(".test.mjs"));
}

test("图标路径数据只在注册表一处", async () => {
  const offenders = [];
  for (const name of await distScripts()) {
    if (name === "icon-registry.js" || NON_ICON_SVG.has(name)) continue;
    const source = await readFile(new URL(`./${name}`, import.meta.url), "utf8");
    if (source.includes('<path d="') || source.includes('<svg class="icon"')) {
      offenders.push(name);
    }
  }
  assert.deepEqual(offenders, [], `这些文件仍自带图标路径数据：${offenders.join(", ")}`);
});

test("注册表无重复键，且同一个语义名不会同时出现在两张内置表里", () => {
  const pattern = /^\s*(?:"([^"]+)"|([A-Za-z0-9_-]+))\s*:\s*'(<path|<circle|<rect|<polygon)/gm;
  const blocks = new Map();
  for (const table of ["BUILTIN_STROKE", "BUILTIN_MATERIAL", "MATERIAL_SYMBOLS"]) {
    const match = registrySource.match(new RegExp(`const ${table} = \\{([\\s\\S]*?)\\n\\};`));
    assert.ok(match, `注册表缺少 ${table} 表`);
    const keys = new Map();
    let hit;
    while ((hit = pattern.exec(match[1])) !== null) {
      const key = hit[1] || hit[2];
      keys.set(key, (keys.get(key) || 0) + 1);
    }
    blocks.set(table, keys);
  }

  const duplicated = [];
  for (const [table, keys] of blocks) {
    for (const [key, count] of keys) {
      if (count > 1) duplicated.push(`${table}.${key}`);
    }
  }
  assert.deepEqual(duplicated, [], `注册表里重复定义的键：${duplicated.join(", ")}`);

  const stroke = new Set(blocks.get("BUILTIN_STROKE").keys());
  const both = [...blocks.get("BUILTIN_MATERIAL").keys()].filter(key => stroke.has(key));
  assert.deepEqual(both, [], `同一个语义名不能既是描边默认又是 Material 默认：${both.join(", ")}`);
  assert.ok(stroke.size > 0, "扫描不到任何形状条目，注册表结构与门禁假设不符");
});

test("旧别名归一到唯一语义名", () => {
  assert.equal(canonicalIconName("chevron_left"), "chevron-left");
  assert.equal(canonicalIconName("chevron_right"), "chevron-right");
  assert.equal(ICON_ALIASES.chevron_left, "chevron-left");
  assert.equal(
    iconRegistry.render("chevron_left", 16),
    iconRegistry.render("chevron-left", 16),
    "别名与正名必须渲染出同一枚图标"
  );
  for (const alias of Object.keys(ICON_ALIASES)) {
    assert.ok(!ICON_NAMES.includes(alias), `别名 ${alias} 不应同时是正名`);
    assert.ok(ICON_NAMES.includes(ICON_ALIASES[alias]), `别名 ${alias} 指向未登记的语义名`);
  }
});

test("三档优先级：自定义 > 图标集 > 内置默认", () => {
  const registry = createIconRegistry({
    builtin: {
      send: { shape: "stroke", paths: '<path d="BUILTIN-SEND"/>' },
      star: { shape: "stroke", paths: '<path d="BUILTIN-STAR"/>' }
    },
    material: { send: '<path d="MATERIAL-SEND"/>' }
  });

  registry.setPreferences({ set: ICON_SET_BUILTIN, overrides: {} });
  assert.equal(registry.resolve("send").tier, "builtin");
  assert.match(registry.render("send", 16), /BUILTIN-SEND/);

  registry.setPreferences({ set: ICON_SET_MATERIAL_SYMBOLS, overrides: {} });
  assert.equal(registry.resolve("send").tier, "set");
  assert.match(registry.render("send", 16), /MATERIAL-SEND/);

  registry.setPreferences({
    set: ICON_SET_MATERIAL_SYMBOLS,
    overrides: { send: { spec: "builtin:star", status: "ok" } }
  });
  const overridden = registry.resolve("send");
  assert.equal(overridden.tier, "override");
  assert.match(registry.render("send", 16), /BUILTIN-STAR/);
});

test("material 档缺名显式降级并记 note", () => {
  const registry = createIconRegistry({
    builtin: { star: { shape: "stroke", paths: '<path d="BUILTIN-STAR"/>' } },
    material: {}
  });
  registry.setPreferences({ set: ICON_SET_MATERIAL_SYMBOLS, overrides: {} });

  const resolved = registry.resolve("star");
  assert.equal(resolved.tier, "builtin", "缺名必须落到内置默认，不许空白");
  assert.match(registry.render("star", 16), /BUILTIN-STAR/);
  assert.ok(registry.notes().some(note => note.includes("star")), "降级必须出声");
});

test("未知语义名显式降级并记 note", () => {
  const registry = createIconRegistry({
    builtin: { source: { shape: "stroke", paths: '<path d="FALLBACK"/>' } },
    material: {}
  }, {}, "source");

  const resolved = registry.resolve("prompt");
  assert.equal(resolved.slot, "source");
  assert.equal(resolved.tier, "fallback");
  assert.match(registry.render("prompt", 16), /FALLBACK/);
  assert.ok(registry.notes().some(note => note.includes("prompt")), "未知语义名必须出声");
});

test("未知图标集显式降级并记 note（读路径宽容）", () => {
  const registry = createIconRegistry({
    builtin: { send: { shape: "stroke", paths: '<path d="BUILTIN-SEND"/>' } },
    material: { send: '<path d="MATERIAL-SEND"/>' }
  });
  registry.setPreferences({ set: ICON_SET_MATERIAL_SYMBOLS, overrides: {} });
  registry.setPreferences({ set: "cdn", overrides: {} });

  assert.equal(registry.preferences().set, ICON_SET_MATERIAL_SYMBOLS, "未知图标集不得顶掉当前档位");
  assert.equal(registry.resolve("send").tier, "set");
  assert.ok(registry.notes().some(note => note.includes("cdn")), "未知图标集必须出声");
});

test("畸形覆盖规格降级并记 note", () => {
  const registry = createIconRegistry({
    builtin: { send: { shape: "stroke", paths: '<path d="BUILTIN-SEND"/>' } },
    material: {}
  });
  registry.setPreferences({
    set: ICON_SET_BUILTIN,
    overrides: { send: { spec: "rocket_launch", status: "ok" } }
  });

  assert.equal(registry.resolve("send").tier, "builtin");
  assert.ok(registry.notes().some(note => note.includes("rocket_launch")), "畸形规格必须出声");
});

test("自定义覆盖缺失/不安全时降级并记 note", () => {
  const registry = createIconRegistry({
    builtin: { send: { shape: "stroke", paths: '<path d="BUILTIN-SEND"/>' } },
    material: {}
  });

  registry.setPreferences({
    set: ICON_SET_BUILTIN,
    overrides: { send: { spec: "custom:ghost", status: "missing", note: "自定义图标不存在: ghost.svg" } }
  });
  assert.equal(registry.resolve("send").tier, "builtin");
  assert.ok(registry.notes().some(note => note.includes("ghost")));

  registry.setPreferences({
    set: ICON_SET_BUILTIN,
    overrides: { send: { spec: "custom:logo", status: "ok", svg: '<svg viewBox="0 0 24 24"><path d="CUSTOM"/></svg>' } }
  });
  assert.equal(registry.resolve("send").tier, "override");
  assert.match(registry.render("send", 16), /CUSTOM/);
});

test("离线不变式：注册表不得含外链", () => {
  for (const [name, entry] of Object.entries(ICON_TABLES.builtin)) {
    const paths = typeof entry === "string" ? entry : entry.paths;
    assert.doesNotMatch(paths, /https?:\/\/|@import|url\(/, `${name} 的内置形状含外链`);
  }
  for (const [name, paths] of Object.entries(ICON_TABLES.material)) {
    assert.doesNotMatch(paths, /https?:\/\/|@import|url\(/, `${name} 的 Material 形状含外链`);
  }
});

test("可访问性不退化：aria-hidden + icon 类 + 尺寸生效", () => {
  for (const name of ICON_NAMES) {
    const html = iconRegistry.render(name, 17);
    assert.match(html, /aria-hidden="true"/, `${name} 丢了 aria-hidden`);
    assert.match(html, /class="icon/, `${name} 丢了 icon 类`);
    assert.match(html, /width="17"/, `${name} 尺寸未生效`);
  }
});

test("默认档零回归：今天在用的形状逐字保持", () => {
  assert.match(iconRegistry.render("send", 16), /m5 12 14-7-4 14-3-6-7-1Z/);
  assert.match(iconRegistry.render("command", 16), /M4 6h16M4 12h10M4 18h7/);
  assert.match(iconRegistry.render("copy", 13), /<rect x="8" y="8" width="11" height="11" rx="2"/);
  // 这些语义名的内置默认本来就是 Material 形状（团队看板的锁 / 状态 / 成员入口）。
  assert.match(iconRegistry.render("lock", 13), /class="icon material-icon"/);
  assert.match(iconRegistry.render("lock", 13), /viewBox="0 -960 960 960"/);
});

test("换档后订阅者收到通知（供全文档重注水）", () => {
  const registry = createIconRegistry({
    builtin: { send: { shape: "stroke", paths: '<path d="BUILTIN-SEND"/>' } },
    material: { send: '<path d="MATERIAL-SEND"/>' }
  });
  const seen = [];
  const off = registry.subscribe(prefs => seen.push(prefs.set));
  registry.setPreferences({ set: ICON_SET_MATERIAL_SYMBOLS, overrides: {} });
  off();
  registry.setPreferences({ set: ICON_SET_BUILTIN, overrides: {} });
  assert.deepEqual(seen, [ICON_SET_MATERIAL_SYMBOLS]);
});

test("词表自洽：每个语义名都有内置默认与 Material 960 坐标系路径，图标集 id 闭合", () => {
  assert.deepEqual([...ICON_SET_IDS].sort(), [ICON_SET_BUILTIN, ICON_SET_MATERIAL_SYMBOLS].sort());
  for (const name of ICON_NAMES) {
    assert.ok(ICON_TABLES.builtin[name], `${name} 缺内置默认`);
    const mat = ICON_TABLES.material[name];
    assert.ok(mat, `${name} 缺 Material Symbols 路径`);
    assert.match(mat, /-\d{2,3}/, `${name} 的 Material Symbols 路径不在 0 -960 960 960 坐标系内`);
  }
  assert.ok(ICON_NAMES.includes(FALLBACK_ICON_NAME), "fallback 槽位必须在词表内");
});
