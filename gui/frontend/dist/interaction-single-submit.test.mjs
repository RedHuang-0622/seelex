// interaction-single-submit.test.mjs —— 同一审批决策只提交一次的回归判据。
//
// 现场（pass5 GUI Web 真实预检 attempt-1/cli__cli-10043）：
//   approval.open 54 次，interaction.answer 55 次；appr-1797278658885239500-8
//   被提交两次（client_msg=...:8 与 ...:9），第二次在 sessiond 报
//   `host.resolve 失败 ... interaction not found`。
//   证据：console.json 里该 id 的 `[interaction] opened:` 连续出现两次
//   （21ms 间隔，一次来自 interaction.opened 增量、一次来自 approval.opened
//   触发的整份快照刷新）；两次渲染之间选项按钮 HTML 相同，writePanelHTML
//   因 innerHTML 相同没有替换按钮节点，但 renderInteraction 仍对同一批按钮
//   重新 addEventListener("click") → 单次真实鼠标点击发出两条
//   ResolveInteraction 请求（hub 日志产生两个不同 client_msg id）。
//
// 这里钉住结构契约（仓库无 DOM 运行时栈，采用与既有前端契约测试同款的
// 源码结构断言）：
//   1) 选项点击只在容器上委托绑定一次，不在每次 renderInteraction 里逐按钮
//      重新 addEventListener；
//   2) 提交按 interaction.id 锁存：在飞期间（含成功后卡尚未被新快照收走）
//      按钮禁用，同一 id 的第二次点击直接返回；
//   3) 既有的跨会话 currentInteraction.id 校验与 ResolveInteraction 调用保留。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

function sectionBetween(startNeedle, endNeedle) {
  const start = app.indexOf(startNeedle);
  assert.notEqual(start, -1, `app.js 缺少锚点：${startNeedle}`);
  const end = app.indexOf(endNeedle, start);
  assert.notEqual(end, -1, `app.js 缺少结束锚点：${endNeedle}`);
  return app.slice(start, end);
}

const renderInteractionBody = sectionBetween("function renderInteraction(interaction)", "\nfunction setModal(");

test("审批选项点击不在每次 renderInteraction 里逐按钮绑定 addEventListener", () => {
  assert.doesNotMatch(
    renderInteractionBody,
    /addEventListener\(\s*["']click["']/,
    "renderInteraction 重渲染时不得对同一批按钮重复 addEventListener（应改为容器一次性委托或等价单绑定）"
  );
});

test("审批选项点击走容器一次性委托，并由 in-flight 锁防重复提交", () => {
  assert.match(
    app,
    /function bindInteractionOptionsClick\(\)[\s\S]*?const host = elements\["interaction-options"\][\s\S]*?host\.addEventListener\("click"/,
    "必须存在 #interaction-options 容器的一次性 click 委托绑定"
  );
  assert.match(
    app,
    /interactionOptionsClickBound\s*=\s*true/,
    "容器委托必须用 once 标志防止重复绑定"
  );
  const handler = sectionBetween("async function onInteractionOptionClick", "\nfunction setInteractionOptionsDisabled");
  assert.match(
    handler,
    /if\s*\(\s*interactionResolvingID\s*===\s*interaction\.id\s*\)\s*return;/,
    "同一 interaction id 在飞期间再次点击必须直接返回"
  );
  assert.match(
    handler,
    /button\.disabled/,
    "已禁用的选项按钮点击不得触发第二次提交"
  );
  assert.match(
    handler,
    /invoke\("ResolveInteraction", interaction\.id, button\.dataset\.option\)/,
    "提交仍发往发出卡片的 interaction id 与所选 option"
  );
});

test("resolve 期间与成功后卡未换人时选项按钮保持禁用", () => {
  assert.match(
    renderInteractionBody,
    /interactionResolvingID\s*===\s*interaction\.id/,
    "renderInteraction 必须读取在飞锁并据此设置选项禁用态"
  );
  assert.match(
    renderInteractionBody,
    /button\.disabled\s*=\s*(?:true|isResolving|resolving)/,
    "renderInteraction 必须把在飞态的选项按钮标成 disabled"
  );
  const handler = sectionBetween("async function onInteractionOptionClick", "\nfunction setInteractionOptionsDisabled");
  // 成功后不得立刻解锁：若快照尚未收走同一张卡，仍要挡住第二次提交；
  // 锁只随卡变（renderInteraction 收到不同 id / null）释放。
  assert.doesNotMatch(
    handler,
    /finally\s*\{[\s\S]*?interactionResolvingID\s*=\s*""/,
    "成功路径不得在 finally 里立即解锁（卡未换人时可再点出第二次提交）"
  );
  assert.match(
    renderInteractionBody,
    /if\s*\(\s*nextID\s*!==\s*renderedInteractionID\s*\)/,
    "锁必须随渲染卡 id 变化释放，而不是固定超时/无条件清空"
  );
});

test("保留跨会话审批卡校验与既有可访问性结构", () => {
  assert.match(
    app,
    /const currentInteraction = client\.current\(\)\?\.interaction;/,
    "点击时仍须读取当前客户端快照的待决 interaction"
  );
  assert.match(
    app,
    /!currentInteraction \|\| currentInteraction\.id !== interaction\.id/,
    "当前快照 interaction 与发卡 id 不一致时必须关卡提示"
  );
  assert.match(
    renderInteractionBody,
    /querySelectorAll\("button"\)\.forEach\(button\s*=>\s*\{[\s\S]*?button\.disabled/,
    "禁用态通过既有按钮循环设置，保持原生 button 键盘可访问性"
  );
});
