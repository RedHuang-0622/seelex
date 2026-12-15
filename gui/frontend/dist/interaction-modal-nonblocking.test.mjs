// interaction-modal-nonblocking.test.mjs —— 审批卡不得阻断侧栏会话切换的回归判据。
//
// 现场（GUI Web 操作员探针 probe_modal_switch.py）：
//   `#interaction-modal.modal` 是 `position: fixed; inset: 0; pointer-events: auto` 的
//   全屏遮罩。审批卡可见时，侧栏会话行被它盖住，真实鼠标点击落到遮罩上，用户无法
//   切换到另一个会话。审批是**会话级**待处理交互，不是全局模态：它不能把查看/切换
//   其它会话的入口一并锁死；同时卡片本体仍须可点、可键盘操作，其它 `.modal`
//   （新建任务、设置、命令面板等）的模态阻断语义也不能被全局削弱。
//
// 因此这里钉住两条结构契约：
//   1) 只有 `#interaction-modal` 作用域放行指针事件：遮罩 `pointer-events: none`，
//      卡片 `.interaction-modal-card` 保持 `pointer-events: auto`；`.modal` 基类
//      本身不改（其它模态继续按其语义吞点击）。
//   2) 审批提交仍绑定发出卡片的那个 interaction id：点击前核对当前会话快照里的
//      interaction id，不一致就关卡并提示，绝不把裁决发给别的会话。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { cssRules } from "./css-constitution-gates.mjs";

const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
const html = await readFile(new URL("./index.html", import.meta.url), "utf8");
const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
const rules = cssRules(css);

function declarationMatches(body, property, value) {
  return new RegExp(`(?:^|[;{\\s])${property}\\s*:\\s*${value}(?:\\s*!important)?(?:\\s*[;}])`).test(body);
}

function hasRule(selector, property, value) {
  return rules.some(rule =>
    rule.selector.split(",").map(item => item.trim()).includes(selector)
    && declarationMatches(rule.body, property, value)
  );
}

test("审批卡遮罩全屏但不吞指针事件，卡片本体仍可点击", () => {
  assert.ok(
    hasRule("#interaction-modal", "pointer-events", "none"),
    "#interaction-modal 遮罩必须 pointer-events: none，否则侧栏会话行收不到真实点击"
  );
  assert.ok(
    hasRule("#interaction-modal .interaction-modal-card", "pointer-events", "auto"),
    "审批卡片本体必须 pointer-events: auto，否则同意/拒绝按钮不可点"
  );
  // 卡片结构仍在（可访问的对话框语义与滚动容器保留）。
  assert.match(
    html,
    /id="interaction-modal"[^>]*role="dialog"[^>]*>[\s\S]*?class="modal-card interaction-modal-card"[\s\S]*?interaction-modal-scroll[\s\S]*?interaction-options/
  );
});

test("全局 .modal 基类不被改成放行指针事件（其它模态语义不降级）", () => {
  const baseRules = rules.filter(rule =>
    rule.selector.split(",").map(item => item.trim()).includes(".modal")
  );
  assert.ok(baseRules.length > 0, "样式表必须保留 .modal 基类规则");
  for (const rule of baseRules) {
    assert.doesNotMatch(
      rule.body,
      /pointer-events\s*:\s*none/,
      ".modal 不得全局 pointer-events: none——新建任务/设置/命令面板等模态仍须阻断背景点击"
    );
  }
});

test("审批提交绑定当前会话的 interaction id，不跨会话串提交", () => {
  assert.match(app, /const currentInteraction = client\.current\(\)\?\.interaction;/);
  assert.match(app, /!currentInteraction \|\| currentInteraction\.id !== interaction\.id/);
  assert.match(app, /invoke\("ResolveInteraction", interaction\.id, button\.dataset\.option\)/);
});
