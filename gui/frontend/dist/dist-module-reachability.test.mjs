import assert from "node:assert/strict";
import { mkdtemp, mkdir, readdir, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join, relative, sep } from "node:path";
import { fileURLToPath } from "node:url";
import test from "node:test";

// dist-module-reachability.test.mjs —— dist 模块可达性结构门禁（D11）。
//
// 缺陷：模块文件还在、自测还绿，但没有任何入口沿导入链走到它——它是孤儿。
// 孤儿不会被 node --check、单元测试或 app-imports-resolved 发现（后者只查 app.js
// 自己引用了却没导入的名字，不查"没人引用的模块"），只会随仓库一直漂移。
//
// 不变式：
//   dist 下每个第一方 .js 模块，都必须从某个入口（HTML 的 <script src> 或内联
//   module 脚本）出发，沿 静态 import / 副作用 import / export … from / 动态
//   import() 可达。
//
// 唯一的例外是下面的 PENDING_REWIRE_LEDGER（"待接线模块"兼容台账）。它不是白名单：
//   · 只收"有人有意留着、等前端重建时接回入口"的模块，每条写明理由与删除里程碑；
//   · 只许收缩：条目的模块一旦变得可达，或文件已不存在，本门禁就红，逼着删条目；
//   · 不在台账里的不可达模块照常被点名，台账不能替新孤儿兜底。
//
// 判据只认导入语句，不认"文件名被提到"：注释、CSS 注释、文档或字符串里的模块名
// 不是运行时消费。所以删模块前仍要人工搜动态引用（new URL / 事件名 / Wails 绑定 /
// HTML id），那一类证据不在本门禁的判据内，见同目录各 legacy-*-zero-reference 门禁。
//
// 范围：vendor/ 是第三方非 ES 模块脚本，按 URL 字符串加载（file-preview.js /
// terminal-panel.js / mermaid-diagram.js），不参与 ES 模块图，不在扫描范围内。
// *.test.mjs 是门禁与用例，不是运行时模块，既不是入口也不算被检查对象。
//
// 实现不引第三方解析器（与 app-imports-resolved.test.mjs 同一约束）。

const DIR = dirname(fileURLToPath(import.meta.url));
const THIRD_PARTY = "vendor";

// 待接线模块台账（只许收缩）。键是相对 dist 的模块路径，值写理由与删除里程碑。
const PENDING_REWIRE_LEDGER = new Map([
  [
    "account-window.js",
    "「每账号上下文窗口」的取值面。d553092f（权限 v2 S3c）有意移除了它的界面接线，" +
      "保留模块等前端重建时接回；其测试 account-window.test.mjs 被 " +
      "backend/limit/accountwindow/README.md 登记为「挡位表两端同源」的机械门禁，删模块会连带丢掉。" +
      "删除里程碑：前端重建设置面时要么从入口接回它，要么连同测试一起删除并同步该 README。" +
      "本条目随二者之一落地而删除。",
  ],
]);

// 把"实际不可达的模块"与台账对账。返回两类问题，两类都必须为空：
//   unlisted    不可达却不在台账里（新孤儿）；
//   staleLedger 台账里的条目已经可达，或文件已不存在（台账该收缩了）。
export function auditOrphans(unreachable, ledger, existing = null) {
  const listed = new Set(ledger.keys());
  const present = new Set(existing ?? unreachable);
  return {
    unlisted: unreachable.filter((name) => !listed.has(name)).sort(),
    staleLedger: [...listed]
      .filter((name) => !unreachable.includes(name))
      .sort()
      .map((name) => (present.has(name) ? `${name}（已可达，请删除台账条目）` : `${name}（文件不存在，请删除台账条目）`)),
  };
}

function toPosix(path) {
  return sep === "/" ? path : path.split(sep).join("/");
}

// 抹掉注释、保留字符串字面量（模块路径在字符串里）。
function stripComments(source) {
  let out = "";
  let i = 0;
  const n = source.length;
  while (i < n) {
    const ch = source[i];
    const next = source[i + 1];
    if (ch === "/" && next === "/") {
      const end = source.indexOf("\n", i);
      i = end === -1 ? n : end;
      continue;
    }
    if (ch === "/" && next === "*") {
      const end = source.indexOf("*/", i + 2);
      i = end === -1 ? n : end + 2;
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "`") {
      let j = i + 1;
      while (j < n && source[j] !== ch) {
        if (source[j] === "\\") j += 1;
        j += 1;
      }
      out += source.slice(i, j + 1);
      i = j + 1;
      continue;
    }
    out += ch;
    i += 1;
  }
  return out;
}

const RELATIVE = /^\.\/|^\.\.\//;

// 解析一份 JS 源码里的相对模块说明符：静态 import、副作用 import、
// export … from、动态 import()。
export function moduleSpecifiers(source) {
  const code = stripComments(source);
  const found = new Set();
  const patterns = [
    // import x from "…" / import { a } from "…" / export … from "…"
    /\b(?:import|export)\b[^;"'`]*?\bfrom\s*["']([^"']+)["']/g,
    // 副作用导入 import "./x.js"（没有 from 子句）
    /\bimport\s*["']([^"']+)["']/g,
    /\bimport\s*\(\s*["']([^"']+)["']/g,
  ];
  for (const pattern of patterns) {
    let m;
    while ((m = pattern.exec(code)) !== null) {
      if (RELATIVE.test(m[1])) found.add(m[1]);
    }
  }
  return [...found];
}

// HTML 的入口：任何 <script src>，以及内联脚本里的相对导入。
export function htmlEntries(html) {
  const entries = new Set();
  for (const m of html.matchAll(/<script\b[^>]*\bsrc\s*=\s*["']([^"']+)["']/g)) entries.add(m[1]);
  for (const m of html.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/g)) {
    for (const specifier of moduleSpecifiers(m[1])) entries.add(specifier);
  }
  return [...entries];
}

async function listFiles(root, keep) {
  const out = [];
  for (const entry of await readdir(root, { withFileTypes: true })) {
    const full = join(root, entry.name);
    if (entry.isDirectory()) out.push(...(await listFiles(full, keep)));
    else if (keep(entry.name)) out.push(full);
  }
  return out;
}

// 求一份 dist 目录树的模块可达性。返回全部第一方模块与其中不可达的那部分。
export async function analyzeDist(root) {
  const inScope = (full) => !toPosix(relative(root, full)).split("/").includes(THIRD_PARTY);
  const modules = (await listFiles(root, (name) => name.endsWith(".js"))).filter(inScope);
  const known = new Set(modules);
  const pages = await listFiles(root, (name) => name.endsWith(".html"));

  // 已知模块、范围外（第三方）与不存在的文件三者必须分开：第三种是坏引用，要报错。
  const resolve = (from, specifier) => {
    const target = join(dirname(from), specifier.split(/[?#]/)[0]);
    if (!target.endsWith(".js") || !inScope(target)) return null;
    return known.has(target) ? target : undefined;
  };

  const edges = new Map();
  const link = (from, specifier) => {
    const target = resolve(from, specifier);
    assert.notEqual(target, undefined, `${rel(from)} 导入了不存在的模块：${specifier}`);
    if (target === null) return;
    if (!edges.has(from)) edges.set(from, new Set());
    edges.get(from).add(target);
  };

  const rel = (full) => toPosix(relative(root, full));
  const entries = new Set();
  for (const page of pages) {
    const html = await readFile(page, "utf8");
    for (const entry of htmlEntries(html)) {
      const target = resolve(page, entry);
      if (target === null) continue; // 第三方 <script src>（vendor），不在范围内
      assert.notEqual(target, undefined, `${rel(page)} 引用了不存在的脚本：${entry}`);
      entries.add(target);
    }
  }
  for (const file of modules) {
    for (const specifier of moduleSpecifiers(await readFile(file, "utf8"))) link(file, specifier);
  }

  const reached = new Set();
  const queue = [...entries];
  while (queue.length > 0) {
    const current = queue.pop();
    if (reached.has(current)) continue;
    reached.add(current);
    for (const next of edges.get(current) || []) queue.push(next);
  }

  return {
    entries: [...entries].map(rel).sort(),
    modules: modules.map(rel).sort(),
    unreachable: modules.filter((full) => !reached.has(full)).map(rel).sort(),
  };
}

test("dist 下每个第一方 .js 模块都从入口可达（待接线台账里的除外）", async () => {
  const { entries, modules, unreachable } = await analyzeDist(DIR);
  assert.ok(entries.length > 0, "没找到任何入口，分析失效");
  assert.ok(modules.length > 0, "没找到任何模块，分析失效");
  const { unlisted, staleLedger } = auditOrphans(unreachable, PENDING_REWIRE_LEDGER, modules);
  const list = (names) => names.map((name) => `  ${name}`).join("\n");
  assert.deepEqual(
    unlisted,
    [],
    `以下模块从任何入口都不可达（零导入，或只有测试在导入），且不在待接线台账里：\n${list(unlisted)}`
  );
  assert.deepEqual(
    staleLedger,
    [],
    `待接线台账只许收缩，以下条目已不成立：\n${list(staleLedger)}`
  );
});

test("阴性对照：台账只放过它自己列出的模块，且条目失效时会被点名", () => {
  const ledgerKeys = [...PENDING_REWIRE_LEDGER.keys()].sort();
  // 不在台账里的孤儿照常被点名；台账里的条目不算问题。
  assert.deepEqual(
    auditOrphans([...ledgerKeys, "new-orphan.js"], PENDING_REWIRE_LEDGER, [...ledgerKeys, "new-orphan.js"]),
    { unlisted: ["new-orphan.js"], staleLedger: [] },
    "台账不得替未登记的孤儿兜底"
  );
  // 台账里的模块一旦被接回入口（可达），条目必须删。
  assert.deepEqual(
    auditOrphans([], PENDING_REWIRE_LEDGER, ledgerKeys),
    { unlisted: [], staleLedger: ledgerKeys.map((name) => `${name}（已可达，请删除台账条目）`) },
    "台账模块变得可达时必须报红"
  );
  // 台账里的模块被删了，条目也必须删。
  assert.deepEqual(
    auditOrphans([], PENDING_REWIRE_LEDGER, []),
    { unlisted: [], staleLedger: ledgerKeys.map((name) => `${name}（文件不存在，请删除台账条目）`) },
    "台账模块已不存在时必须报红"
  );
});

test("阴性对照：造出来的不可达模块会被点名，可达链与动态导入不被误报", async () => {
  const root = await mkdtemp(join(tmpdir(), "dist-reachability-"));
  try {
    await mkdir(join(root, "vendor"));
    await writeFile(join(root, "vendor", "lib.js"), "// 第三方，不在范围\n");
    await writeFile(join(root, "entry.js"), 'import { a } from "./a.js";\n');
    // 静态 import、副作用导入、动态 import() 都是边；
    // 文件名只出现在注释/字符串里不是边；只有测试在导入也不算运行时消费。
    await writeFile(
      join(root, "a.js"),
      'import "./side.js";\nexport const a = 1;\nif (a) import("./lazy.js");\n' +
        '// 见 ./mentioned.js\nconst note = "./mentioned.js";\n'
    );
    await writeFile(join(root, "side.js"), "export {};\n");
    await writeFile(join(root, "lazy.js"), "export const lazy = 1;\n");
    await writeFile(join(root, "mentioned.js"), "export const mentioned = 1;\n");
    await writeFile(join(root, "test-only.js"), "export const testOnly = 1;\n");
    await writeFile(join(root, "test-only.test.mjs"), 'import { testOnly } from "./test-only.js";\n');
    await writeFile(
      join(root, "index.html"),
      '<script src="./vendor/lib.js"></script>\n<script type="module" src="./entry.js"></script>\n'
    );
    await writeFile(
      join(root, "preview.html"),
      '<script type="module">\nimport { a } from "./a.js";\n</script>\n'
    );

    const { entries, unreachable } = await analyzeDist(root);
    assert.deepEqual(entries, ["a.js", "entry.js"], "HTML 的 <script src> 与内联导入都是入口（第三方 vendor 脚本不算入口）");
    assert.deepEqual(
      unreachable,
      ["mentioned.js", "test-only.js"],
      "被提到但没被导入、以及只有测试在导入的模块必须被点名；静态 / 副作用 / 动态导入的模块不得误报"
    );
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test("阴性对照：入口引用了不存在的脚本时报错而不是静默放过", async () => {
  const root = await mkdtemp(join(tmpdir(), "dist-reachability-"));
  try {
    await writeFile(join(root, "app.js"), 'import "./missing.js";\n');
    await writeFile(join(root, "index.html"), '<script type="module" src="./app.js"></script>\n');
    await assert.rejects(
      analyzeDist(root),
      /app\.js 导入了不存在的模块：\.\/missing\.js/,
      "坏引用必须点名是哪一份文件导入了哪个不存在的模块"
    );
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
