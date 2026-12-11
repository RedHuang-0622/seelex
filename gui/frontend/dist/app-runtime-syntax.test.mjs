import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { readFile } from "node:fs/promises";
import test from "node:test";

// app.js 是**唯一不被任何 node --test 直接 import 的前端入口**（它依赖 window）。
// 因此语法错误 / 重复声明这类“整份模块不执行”的早期错误不会被普通用例发现：
// 2026-12-11 现场（M2 代理树）就出现过 `Identifier 'agentConversationKey'
// has already been declared`，页面整个空白而全量用例仍绿。
//
// 判据用 node 自己的 ES module 早期错误检查（--check + --input-type=module），
// 不引第三方解析器；错误原文进断言消息，定位直接可读。
test("app.js 是合法 ES module（早期错误会让整份前端不执行）", async () => {
  const source = await readFile(new URL("./app.js", import.meta.url), "utf8");
  const result = spawnSync(process.execPath, ["--input-type=module", "--check"], {
    input: source,
    encoding: "utf8"
  });
  assert.equal(
    result.status,
    0,
    `app.js 存在语法/重复声明错误，浏览器会整份不执行：\n${result.stderr || result.error}`
  );
});
