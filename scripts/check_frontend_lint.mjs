#!/usr/bin/env node
// check_frontend_lint.mjs —— GUI 前端静态规范与边界门禁（零外部依赖，供 pre-commit 与 CI 共用）。
//
// 用法：
//   node scripts/check_frontend_lint.mjs                     # 扫描 gui/frontend/dist/*.{js,mjs,css,html}
//   node scripts/check_frontend_lint.mjs <file1> <file2>...  # 仅扫描指定文件（pre-commit 暂存区模式）
//
// 约束清单：
//   1. no-bom                    UTF-8 无 BOM（.js/.mjs/.css/.html）
//   2. lf-only                   统一 LF 换行，禁止 CRLF
//   3. syntax                    .js/.mjs 通过 `node --check` 语法校验
//   4. import-exists             相对 ES import/export 路径必须指向存在的文件
//   5. no-debugger               生产脚本禁止 debugger
//   6. no-eval                   生产脚本禁止 eval( / new Function( / document.write(
//   7. no-var                    生产脚本禁止 var 声明（统一 const/let）
//   8. no-console-log            生产脚本禁止遗留 console.log(（保留 warn/error）
//   9. reducer-owns-conversation 禁止在 protocol.js / client-state.js 之外直接覆写 snapshot.conversation =
//  10. dot-view-isolation        dot-view.js 禁止耦合主会话投影/轨迹/协议模块

import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const SUPPORTED_EXT = /\.(?:js|mjs|css|html)$/i;
const JS_EXT = /\.(?:js|mjs)$/i;
const TEST_FILE = /\.test\.mjs$/i;

const DOT_FORBIDDEN_IMPORTS = new Set([
  "./protocol.js",
  "./client-state.js",
  "./conversation-view.js",
  "./trajectory.js",
  "./trajectory-view.js"
]);

// stripCommentsAndStrings 粗粒度剔除注释，保留换行符以维持行号；避免注释里的示例触发规则。
function stripLineComments(source) {
  return source
    .replace(/\/\*[\s\S]*?\*\//g, match => match.replace(/[^\n]/g, " "))
    .replace(/(^|[^:\\])\/\/[^\n]*/g, (match, prefix) => prefix + " ".repeat(match.length - prefix.length));
}

function lineNumberAt(text, index) {
  let line = 1;
  for (let i = 0; i < index; i += 1) {
    if (text.charCodeAt(i) === 10) line += 1;
  }
  return line;
}

export function lintFile(filePath, buffer, options = {}) {
  const errors = [];
  const normalized = filePath.replace(/\\/g, "/");
  const baseName = path.basename(filePath);
  const isJS = JS_EXT.test(baseName);
  const isTest = TEST_FILE.test(baseName);
  const checkSyntax = options.checkSyntax !== false;
  const checkImports = options.checkImports !== false;

  const push = (rule, line, message) => {
    errors.push({ file: normalized, rule, line, message });
  };

  if (buffer.length >= 3 && buffer[0] === 0xef && buffer[1] === 0xbb && buffer[2] === 0xbf) {
    push("no-bom", 1, "文件包含 UTF-8 BOM，前端源码必须为 UTF-8 无 BOM");
  }

  const text = buffer.toString("utf8");
  const crlfIndex = text.indexOf("\r\n");
  if (crlfIndex >= 0) {
    push("lf-only", lineNumberAt(text, crlfIndex), "文件包含 CRLF 换行，请统一为 LF");
  }

  if (!isJS) return errors;

  if (checkSyntax && fs.existsSync(filePath)) {
    try {
      execFileSync(process.execPath, ["--check", filePath], { stdio: "pipe" });
    } catch (err) {
      const stderr = String(err?.stderr || err?.message || "").trim().split("\n")[0];
      push("syntax", 1, `JS 语法检查失败：${stderr}`);
    }
  }

  const stripped = stripLineComments(text);

  if (checkImports) {
    const dir = path.dirname(filePath);
    const importRe = /(?:^|\n)\s*(?:import|export)\s+(?:[^'"\n]*?\s+from\s+)?["'](\.[^"']+)["']/g;
    for (const match of stripped.matchAll(importRe)) {
      const spec = match[1];
      const line = lineNumberAt(stripped, match.index);
      const target = path.resolve(dir, spec);
      if (!fs.existsSync(target)) {
        push("import-exists", line, `相对模块引用目标不存在：${spec}`);
      }
      if (baseName === "dot-view.js" && DOT_FORBIDDEN_IMPORTS.has(spec)) {
        push("dot-view-isolation", line, `dot-view.js 不得耦合主会话/轨迹模块：${spec}`);
      }
    }
  }

  if (isTest) return errors;

  const patterns = [
    {
      rule: "no-debugger",
      re: /\bdebugger\b/g,
      message: "生产脚本禁止保留 debugger 语句"
    },
    {
      rule: "no-eval",
      re: /\b(?:eval|document\.write)\s*\(|\bnew\s+Function\s*\(/g,
      message: "生产脚本禁止 eval / new Function / document.write"
    },
    {
      rule: "no-var",
      re: /(?:^|[;{\n])\s*var\s+[A-Za-z_$]/g,
      message: "生产脚本禁止使用 var，请使用 const 或 let"
    },
    {
      rule: "no-console-log",
      re: /\bconsole\.log\s*\(/g,
      message: "生产脚本禁止遗留 console.log（告警/错误请用 console.warn / console.error）"
    }
  ];

  for (const { rule, re, message } of patterns) {
    for (const match of stripped.matchAll(re)) {
      push(rule, lineNumberAt(stripped, match.index), message);
    }
  }

  if (baseName !== "protocol.js" && baseName !== "client-state.js") {
    const mutateRe = /\bsnapshot\.conversation\s*=(?!=)/g;
    for (const match of stripped.matchAll(mutateRe)) {
      push(
        "reducer-owns-conversation",
        lineNumberAt(stripped, match.index),
        "禁止在 protocol.js / client-state.js 之外直接覆写 snapshot.conversation"
      );
    }
  }

  return errors;
}

export function collectDefaultFiles(repoRoot) {
  const dir = path.join(repoRoot, "gui", "frontend", "dist");
  if (!fs.existsSync(dir)) return [];
  return fs.readdirSync(dir)
    .filter(name => SUPPORTED_EXT.test(name))
    .sort()
    .map(name => path.join(dir, name));
}

export function lintFiles(filePaths, options = {}) {
  const allErrors = [];
  for (const filePath of filePaths) {
    const normalized = filePath.replace(/\\/g, "/");
    if (normalized.includes("/vendor/")) continue;
    if (!SUPPORTED_EXT.test(filePath)) continue;
    if (!fs.existsSync(filePath)) continue;
    const buffer = fs.readFileSync(filePath);
    allErrors.push(...lintFile(filePath, buffer, options));
  }
  return allErrors;
}

function main() {
  const scriptDir = path.dirname(fileURLToPath(import.meta.url));
  const repoRoot = path.resolve(scriptDir, "..");
  const args = process.argv.slice(2).filter(Boolean);
  const targets = args.length > 0
    ? args.map(arg => path.resolve(arg))
    : collectDefaultFiles(repoRoot);

  const errors = lintFiles(targets);
  if (errors.length > 0) {
    for (const item of errors) {
      const rel = path.relative(repoRoot, item.file).replace(/\\/g, "/");
      console.error(`[frontend-lint] ${rel}:${item.line} (${item.rule}) ${item.message}`);
    }
    console.error(`[frontend-lint] 共发现 ${errors.length} 处违规（检查了 ${targets.length} 个文件）`);
    process.exit(1);
  }
  console.log(`[frontend-lint] OK (${targets.length} files checked)`);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main();
}
