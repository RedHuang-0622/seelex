import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

// app-appended-state-var.test.mjs —— app.js 的**顶层暂时性死区（TDZ）结构门禁**。
//
// 2026-11-30 的真实事故：`showLeftPage` 在模块顶层被调用（初始化形态，第 346 行），
// 它的分支经 `clearQuoteBar()` 读到文件末尾才用 `let` 声明的 `composerQuote`
// → `ReferenceError: Cannot access 'composerQuote' before initialization`，
// 整份 app.js 顶层执行中断：图标不水合、右栏页签不建、权限组不填，界面成"骨架"。
// 当时所有门禁全绿——node --check 只查语法，纯函数用例只 import 各模块 export，
// 没有一条执行 app.js 的顶层。
//
// 结构不变式（本门禁钉住）：
//   1. 追加区（标记注释之后的模块尾段）**不得声明顶层 let/const 状态**；
//   2. 追加区用到的状态必须声明在初始化调用 `showLeftPage(resolveInitialLeftPage())`
//      之前（见「M4 追加区状态」块）。函数声明留在底部无碍——函数提升，读到的一定
//      是已初始化的绑定。
//
// 为什么不写通用的"顶层调用闭包 vs 声明行"静态分析：条件分支里的调用（例如
// `if (active === "dots") refreshDotPanel()`）静态上无法判定初始执行是否经过，
// 那种分析会产出大量假阳性（refreshDotPanel 引用的 dotPanelDots 等其实安全）。

const DIR = dirname(fileURLToPath(import.meta.url));

// 追加区起点标记：新增块必须挂在这条注释之后（保持"一块新代码"的可读边界）。
const APPENDED_MARKER = "// ── v30 M4/D13 + D11";

// 追加区用到的模块级状态（必须声明在初始化调用之前）。
const APPENDED_STATE = ["composerQuote", "optimizerCardState", "optimizerCardTarget", "workerJumpOrigin"];

function lineOf(source, offset) {
  return source.slice(0, offset).split("\n").length;
}

test("app.js 追加区不得声明顶层 let/const 状态（TDZ 门禁）", async () => {
  const source = await readFile(join(DIR, "app.js"), "utf8");
  const index = source.indexOf(APPENDED_MARKER);
  assert.ok(index > 0, `未找到追加区标记：${APPENDED_MARKER}`);

  const offenders = [];
  for (const line of source.slice(index).split("\n")) {
    // 只认首列声明（模块作用域）；缩进行是函数内部的局部变量，不受此规则约束。
    const match = /^(let|const)\s+([A-Za-z_$][\w$]*)/.exec(line);
    if (match) offenders.push(`${match[1]} ${match[2]} —— ${line.trim()}`);
  }
  assert.deepEqual(
    offenders,
    [],
    "追加区是模块尾段，晚声明的 let/const 会落进顶层调用链的暂时性死区：" +
      "showLeftPage 在模块顶层被调用，读到它之后的绑定会抛 ReferenceError 并让整份 " +
      "app.js 不执行（图标/页签/权限组全空）。状态请提到初始化调用之前的「M4 追加区状态」块。" +
      `\n违规项：\n${offenders.join("\n")}`
  );
});

test("追加区状态必须声明在初始化调用之前（顺序不变式）", async () => {
  const source = await readFile(join(DIR, "app.js"), "utf8");
  const bootstrapOffset = source.search(/^showLeftPage\(resolveInitialLeftPage\(\)/m);
  assert.ok(bootstrapOffset > 0, "未找到 showLeftPage 的初始化调用");
  for (const name of APPENDED_STATE) {
    const declaredOffset = source.search(new RegExp(`^let ${name}\\b`, "m"));
    assert.ok(declaredOffset > 0, `${name} 必须在模块作用域用 let 声明`);
    assert.ok(
      declaredOffset < bootstrapOffset,
      `${name}（第 ${lineOf(source, declaredOffset)} 行）必须声明在初始化调用` +
        `（第 ${lineOf(source, bootstrapOffset)} 行）之前——否则顶层调用链读到它会抛 TDZ`
    );
  }
});
