import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import { lintFile, lintFiles } from "./check_frontend_lint.mjs";

test("rejects UTF-8 BOM and CRLF line endings", () => {
  const bomBuf = Buffer.concat([Buffer.from([0xef, 0xbb, 0xbf]), Buffer.from("const a = 1;\n")]);
  const bomErrors = lintFile("/tmp/sample.js", bomBuf, { checkSyntax: false, checkImports: false });
  assert.ok(bomErrors.some(e => e.rule === "no-bom"));

  const crlfBuf = Buffer.from("const a = 1;\r\nconst b = 2;\r\n");
  const crlfErrors = lintFile("/tmp/sample.js", crlfBuf, { checkSyntax: false, checkImports: false });
  assert.ok(crlfErrors.some(e => e.rule === "lf-only"));
});

test("rejects debugger, eval, var, console.log, and direct snapshot.conversation mutation", () => {
  const src = [
    "var legacy = 1;",
    "debugger;",
    "eval('1+1');",
    "console.log('leftover');",
    "snapshot.conversation = [];"
  ].join("\n") + "\n";
  const errors = lintFile("/tmp/feature-view.js", Buffer.from(src), { checkSyntax: false, checkImports: false });
  const rules = new Set(errors.map(e => e.rule));
  assert.ok(rules.has("no-var"));
  assert.ok(rules.has("no-debugger"));
  assert.ok(rules.has("no-eval"));
  assert.ok(rules.has("no-console-log"));
  assert.ok(rules.has("reducer-owns-conversation"));
});

test("allows snapshot.conversation mutation inside protocol.js and client-state.js", () => {
  const src = "export function reset(snapshot) { snapshot.conversation = []; }\n";
  assert.deepEqual(lintFile("/tmp/protocol.js", Buffer.from(src), { checkSyntax: false, checkImports: false }), []);
  assert.deepEqual(lintFile("/tmp/client-state.js", Buffer.from(src), { checkSyntax: false, checkImports: false }), []);
});

test("enforces dot-view.js isolation and relative import existence", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "seelex-fe-lint-"));
  try {
    fs.writeFileSync(path.join(dir, "protocol.js"), "export const x = 1;\n");
    const dotPath = path.join(dir, "dot-view.js");
    fs.writeFileSync(dotPath, 'import { x } from "./protocol.js";\nimport { y } from "./missing.js";\nexport const z = x + y;\n');
    const errors = lintFiles([dotPath]);
    const rules = new Set(errors.map(e => e.rule));
    assert.ok(rules.has("dot-view-isolation"));
    assert.ok(rules.has("import-exists"));
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
