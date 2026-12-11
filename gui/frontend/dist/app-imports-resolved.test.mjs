import { test } from "node:test";
import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

// app-imports-resolved.test.mjs —— app.js 的**兄弟模块标识符导入结构门禁**。
//
// 2026-12-12 现场（F1 详细对话查看）：app.js 代理树「查看会话」点击处调用
// `requestPage(...)`（right-pages.js 的唯一跨页面入口），但文件头导入块没导入它
// → `ReferenceError: requestPage is not defined`，点击毫无反应。
// 当时全量用例仍绿——node --check 只查语法，未声明的自由标识符要到点击那一刻
// 才在浏览器里抛错；没有任何用例执行 app.js 的点击处理链。
//
// 结构不变式（本门禁钉住）：
//   app.js 里作为**值**被引用的标识符，只要它是 dist 下兄弟模块的导出、且 app.js
//   自己没有声明同名绑定，就必须出现在 `import { ... } from "./<兄弟模块>.js"` 里。
//
// 判据是通用的（不是只查 requestPage 一个名字）：以后任何「调了兄弟模块的导出却
// 忘了导入」都会在这里红，而不是等用户点击。
//
// 实现不引第三方解析器（与 app-runtime-syntax.test.mjs 同一约束）：先剥掉注释与
// 字符串字面量，再用词边界匹配。已知取舍：
//   · 只覆盖「兄弟模块导出名」这一个词表，不做通用自由变量分析——通用分析需要
//     完整解析器，正则近似会产生大量假阳性；
//   · app.js 自身以 function / class / let / const / var / 解构 / 形参声明过的名字视为
//     已声明（可能与兄弟导出同名但语义不同，例如局部变量 icon）。

const DIR = dirname(fileURLToPath(import.meta.url));

// 剥掉注释与字符串字面量（模板字面量的 ${…} 内部保留，其余换成空格以保位置）。
function stripLiterals(source) {
  let out = "";
  let i = 0;
  const n = source.length;
  let prev = "";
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
      const stop = end === -1 ? n : end + 2;
      out += source.slice(i, stop).replace(/[^\n]/g, " ");
      i = stop;
      continue;
    }
    if (ch === '"' || ch === "'") {
      let j = i + 1;
      while (j < n && source[j] !== ch) {
        if (source[j] === "\\") j += 1;
        if (source[j] === "\n") break;
        j += 1;
      }
      out += " ";
      i = j + 1;
      continue;
    }
    if (ch === "`") {
      // 模板字面量：跳到未转义的反引号；遇到 ${ 进入表达式（保留），按括号深度回来。
      let j = i + 1;
      let depth = 0;
      let inExpr = false;
      const keep = [];
      let text = [];
      while (j < n) {
        const c = source[j];
        if (!inExpr) {
          if (c === "\\") {
            text.push("  ");
            j += 2;
            continue;
          }
          if (c === "`") break;
          if (c === "$" && source[j + 1] === "{") {
            inExpr = true;
            depth = 1;
            keep.push(" ", ...text, "  ");
            text = [];
            j += 2;
            continue;
          }
          text.push(c === "\n" ? "\n" : " ");
          j += 1;
          continue;
        }
        if (c === "{") depth += 1;
        if (c === "}") {
          depth -= 1;
          if (depth === 0) {
            inExpr = false;
            j += 1;
            continue;
          }
        }
        keep.push(c);
        j += 1;
      }
      out += keep.join("");
      i = j + 1;
      continue;
    }
    out += ch;
    prev = ch;
    i += 1;
  }
  return out;
}

const IDENT = /[A-Za-z_$][\w$]*/;

// 解析 `import … from "./x.js"` 的本地绑定名；副作用导入（无绑定）不产生名字。
function importedNames(code) {
  const names = new Set();
  const importRe = /\bimport\s+([\s\S]*?)\s*from\s*["'][^"']+["']/g;
  let m;
  while ((m = importRe.exec(code)) !== null) {
    const clause = m[1];
    const braces = clause.match(/\{([\s\S]*)\}/);
    if (braces) {
      for (const part of braces[1].split(",")) {
        const spec = part.match(new RegExp(`^\\s*(?:${IDENT.source})(?:\\s+as\\s+(${IDENT.source}))?\\s*$`));
        if (spec) names.add(spec[1] || part.trim());
        else if (part.trim()) names.add(part.trim().split(/\s+as\s+/).pop());
      }
    } else {
      // 默认导入 / 命名空间导入：整段最后一个标识符是本地名。
      const last = clause.match(new RegExp(`(${IDENT.source})\\s*$`));
      if (last) names.add(last[1]);
    }
  }
  return names;
}

// 解析兄弟模块的导出名（声明式导出 + export 列表）。
function exportedNames(code) {
  const names = new Set();
  const declRe = /\bexport\s+(?:async\s+)?(?:function\s*\*?|const|let|var|class)\s+([A-Za-z_$][\w$]*)/g;
  let m;
  while ((m = declRe.exec(code)) !== null) names.add(m[1]);
  const listRe = /\bexport\s*\{([^}]*)\}/g;
  while ((m = listRe.exec(code)) !== null) {
    for (const part of m[1].split(",")) {
      const seg = part.trim().split(/\s+as\s+/);
      const exported = (seg[1] || seg[0]).trim();
      if (exported) names.add(exported);
    }
  }
  return names;
}

// app.js 自身声明的顶层/局部名字（近似：声明关键字 + 解构头 + 形参列表不展开）。
function locallyDeclaredNames(code) {
  const names = new Set();
  const declRe = /\b(?:async\s+)?(?:function\s*\*?|class|const|let|var)\s+([A-Za-z_$][\w$]*)/g;
  let m;
  while ((m = declRe.exec(code)) !== null) names.add(m[1]);
  // 解构声明：const { a, b: c, ...d } = / const [x, ...y] = …；按括号深度截取一层。
  const headRe = /\b(?:const|let|var)\s*([\{[])/g;
  while ((m = headRe.exec(code)) !== null) {
    const open = m[1];
    const close = open === "{" ? "}" : "]";
    let depth = 0;
    let end = -1;
    for (let i = headRe.lastIndex - 1; i < code.length; i += 1) {
      if (code[i] === open) depth += 1;
      else if (code[i] === close) {
        depth -= 1;
        if (depth === 0) {
          end = i;
          break;
        }
      }
    }
    if (end === -1) continue;
    for (const part of code.slice(headRe.lastIndex, end).split(",")) {
      const seg = part
        .trim()
        .replace(/^\.\.\./, "")
        .split("=")[0]
        .trim()
        .split(":")
        .pop()
        .trim();
      if (new RegExp(`^${IDENT.source}$`).test(seg)) names.add(seg);
    }
  }
  return names;
}

// 把 import 语句整体换成等长空白（保留行号），但不触碰其余源码。
function blankImports(source) {
  return source.replace(/\bimport\s+[\s\S]*?\s*from\s*["'][^"']+["']/g, (text) =>
    text.replace(/[^\n]/g, " ")
  );
}

test("app.js 引用的兄弟模块导出都在导入块里有对应导入", async () => {
  // 导入语句只能在原始源码上解析（stripLiterals 会抹掉模块路径字符串）。
  const raw = await readFile(join(DIR, "app.js"), "utf8");
  const imported = importedNames(raw);
  const app = stripLiterals(blankImports(raw));
  const declared = locallyDeclaredNames(app);

  // 词表：dist 下每个兄弟 .js 的导出名 → 模块文件名。
  const files = (await readdir(DIR)).filter((name) => name.endsWith(".js") && name !== "app.js");
  const exportOwner = new Map();
  for (const name of files) {
    const code = stripLiterals(await readFile(join(DIR, name), "utf8"));
    for (const exported of exportedNames(code)) {
      if (!exportOwner.has(exported)) exportOwner.set(exported, new Set());
      exportOwner.get(exported).add(name);
    }
  }
  assert.ok(exportOwner.size > 0, "未收集到任何兄弟模块导出，词表解析失效");

  // 导入块里的 a / b / c 是绑定而不是调用，已在上文抹掉，不参与「引用」扫描。
  const body = app;
  const used = new Map();
  // app.js 里作为值被引用的标识符：不是属性访问（.name / ?.name），不是对象键（{ name: … }）。
  const useRe = new RegExp(`(^|[^.\\w$])(${IDENT.source})`, "g");
  let m;
  while ((m = useRe.exec(body)) !== null) {
    const name = m[2];
    const nameStart = useRe.lastIndex - name.length;
    const isObjectKey =
      /^[ \t]*:(?!:)/.test(body.slice(useRe.lastIndex)) && /[{,][ \t\n]*$/.test(body.slice(0, nameStart));
    if (isObjectKey) continue;
    if (!exportOwner.has(name) || declared.has(name) || imported.has(name)) continue;
    if (!used.has(name)) used.set(name, m.index);
  }

  const missing = [...used].map(([name, index]) => {
    const line = body.slice(0, index).split("\n").length;
    const owners = [...exportOwner.get(name)].join(" / ");
    return `  ${name}  (app.js:${line}, 导出于 ${owners})`;
  });
  assert.deepEqual(
    missing,
    [],
    `app.js 引用了兄弟模块的导出却没有导入（运行到该处会抛 ReferenceError）：\n${missing.join("\n")}`
  );
});

test("requestPage 在 app.js 的导入块里（详细对话查看的唯一跨页面入口）", async () => {
  const app = await readFile(join(DIR, "app.js"), "utf8");
  assert.ok(
    importedNames(app).has("requestPage"),
    'app.js 必须从 "./right-pages.js" 导入 requestPage'
  );
});
