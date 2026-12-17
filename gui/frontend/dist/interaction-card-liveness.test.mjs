// interaction-card-liveness.test.mjs —— 「卡一旦存在就要能点、能看出状态、能收掉」的回归判据。
//
// 现场（2026-12-1x，主会话权限档 = 完全，主代理调 session_spawn 派子代理）：
//   GUI 弹出一张高风险审批卡（工具 session_spawn），卡面红字「本卡没有提案……」，
//   下沿两颗按钮「允许执行 / 拒绝」。用户点不动、关不掉，结论是「这个权限确认窗口
//   为什么卡死了」「我权限都给满了还有弹窗卡我」。同一轮还报过「查看子代理时置顶
//   会话闪烁」。
//
// 三条前端侧的事实（都是**读面**，后端是否该开这张卡由产品/后端裁决）：
//   1. 提交被受理后，`interactionResolvingID` 只随"卡换人 / 结案"释放。卡如果永远
//      不结案（归属会话已失败/退出、镜像不走），两颗按钮就**永久 disabled**——界面
//      上就是一扇点不动的窗。（旧代码没有任何兜底时钟。）
//   2. 提交失败只有一条 4.2s 就消失的 toast（app.js showToast），卡面上一个字都不写，
//      也没有任何关闭入口：用户只能反复点同一颗必然失败的按钮。
//   3. 每帧重绘都 `firstOption.focus()`：卡的签名在薄投影/厚投影交替时会跳变，
//      于是每帧抢一次焦点，用户正在输入框里打的字被吞掉——"像卡死"的另一个来源。
//
// 这里钉住的结构契约：
//   A) 提交成功后有一条**兜底解锁**路径（到点仍在同一张卡上就重新放开按钮 + 写状态）；
//   B) 失败/失效「就地」写在卡上（interactionNoticeHtml 进卡片正文、进签名）；
//   C) 「已失效」有明确态 + 能被用户收掉（dismiss），且收掉后不每帧重新弹出；
//   D) 焦点只对首次出现的这张卡抢一次。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
const signatures = await readFile(new URL("./panel-signatures.js", import.meta.url), "utf8");

function sectionBetween(startNeedle, endNeedle) {
  const start = app.indexOf(startNeedle);
  assert.notEqual(start, -1, `app.js 缺少锚点：${startNeedle}`);
  const end = app.indexOf(endNeedle, start);
  assert.notEqual(end, -1, `app.js 缺少结束锚点：${endNeedle}`);
  return app.slice(start, end);
}

const renderInteractionBody = sectionBetween("function renderInteraction(interaction)", "\nfunction setModal(");
const clickHandlerBody = sectionBetween("async function onInteractionOptionClick", "\nfunction onInteractionCardClick");
const livenessBody = sectionBetween("async function onInteractionOptionClick", "\nfunction setInteractionOptionsDisabled");

test("提交被受理后不会永久锁死：有兜底时钟在卡未结案时重新放开按钮", () => {
  assert.match(
    clickHandlerBody,
    /armInteractionResolveTimer\(interaction\.id\)/,
    "成功路径必须挂兜底时钟：卡永不结案时按钮不能永久 disabled"
  );
  const timer = sectionBetween("function armInteractionResolveTimer", "\nfunction clearInteractionResolveTimer");
  assert.match(timer, /if \(interactionResolvingID === id\) interactionResolvingID = "";/,
    "兜底到点必须释放同一张卡的提交锁（锁只挡在飞，不挡重试）");
  assert.match(timer, /setInteractionOptionsDisabled\(false\)/, "兜底到点必须把按钮重新放开");
  assert.match(timer, /setInteractionNotice\(/, "兜底到点必须把状态写在卡上，而不是静默解锁");
  assert.match(app, /const INTERACTION_RESOLVE_SETTLE_MS = \d+;/, "兜底窗口必须是有名字的常量，不能是散落的裸毫秒");
});

test("提交失败/失效就地写在卡上：提示条进卡片正文，并且进渲染签名", () => {
  assert.match(livenessBody, /setInteractionNotice\(/, "失败路径必须在卡面写状态");
  assert.match(livenessBody, /markInteractionGone\(/, "失效路径必须进「已失效」态");
  assert.match(renderInteractionBody, /interactionNoticeHtml\(notice\)/,
    "提示条必须渲染在卡片正文里（不是只发一条会消失的 toast）");
  assert.match(renderInteractionBody, /interactionRenderSignature\(interaction,\s*\{[\s\S]*?notice[\s\S]*?\}\)/,
    "notice 必须作为签名的入参传进去");
  // 签名不认 notice 的话，"无 → 有"这一帧会被签名判等吃掉，那句说明永远不出现。
  assert.match(signatures, /interactionNoticeLines\(notice\)/,
    "interactionRenderSignature 必须把提示条算进签名");
});

test("失效卡有清理路径：用户能关掉它，且关掉后不会每帧重新弹出", () => {
  const dismiss = sectionBetween("function dismissInteractionCard", "\nfunction markInteractionGone");
  assert.match(dismiss, /dismissedInteractionID = id;/, "关闭必须记下这张卡的 id");
  assert.match(dismiss, /renderInteraction\(null\)/, "关闭必须立刻收掉卡");
  assert.match(renderInteractionBody, /dismissedInteractionID === incomingID\)\s*interaction = null/,
    "已关闭的卡即使还在快照里也不得重新弹出");
  assert.match(renderInteractionBody, /dismissedInteractionID !== incomingID\) dismissedInteractionID = ""/,
    "换卡（不同 id）必须清掉上一张卡的关闭记忆");
  // 关闭入口只绑一次（容器委托），不在每次重渲染里逐按钮 addEventListener。
  assert.doesNotMatch(renderInteractionBody, /addEventListener\(\s*["']click["']/,
    "关闭入口必须走容器一次性委托，不得在渲染里重复绑定");
  assert.match(app, /function bindInteractionCardClick\(\)[\s\S]*?host\.addEventListener\("click", onInteractionCardClick\)/,
    "卡片正文容器必须有一次性 click 委托");
  assert.match(app, /interactionCardClickBound = true/, "卡片正文委托必须有 once 标志");
  assert.match(app, /\[data-interaction-dismiss\]/, "关闭入口以 data-interaction-dismiss 标出");
});

test("「已失效」是明确态：写红字 + 给关闭入口 + 保留报错原文", () => {
  const gone = sectionBetween("function markInteractionGone", "\nfunction setInteractionNotice");
  assert.match(gone, /tone: "invalid"/, "已失效必须是 invalid 态（卡面用失败色标出）");
  assert.match(gone, /dismiss: true/, "已失效必须给关闭入口");
  assert.match(gone, /interactionResolvingID = ""/, "进失效态时不得把提交锁留在原处");
  assert.match(app, /function interactionErrorIsGone\(/, "必须有「这一句错误说明卡已不能在板子上提交」的唯一判据");
  assert.match(app, /const INTERACTION_GONE_PATTERNS = \[[\s\S]*?没有待决项[\s\S]*?\];/,
    "判据必须覆盖板子的「没有待决项」（结案竞态）");
  // 板子原文必须原样带上卡面：过去这句原文只活在 toast 里，4 秒后连线索都没了。
  assert.match(livenessBody, /setInteractionNotice\(interaction\.id, \{[\s\S]*?message:[\s\S]*?message/,
    "非失效类失败也要把桥面原文写到卡面");
});

test("焦点只对首次出现的这张卡抢一次（重绘抖动不再吞掉用户输入）", () => {
  assert.match(renderInteractionBody, /focusedInteractionID !== interaction\.id/,
    "只有首次出现的卡才允许抢焦点");
  assert.match(app, /let focusedInteractionID = "";/, "必须有「已聚焦过的卡 id」记忆");
});

test("兜底时钟随卡换人/关卡清掉，不把上一张卡的时钟留给下一张", () => {
  assert.match(renderInteractionBody, /if \(nextID === ""\) clearInteractionResolveTimer\(\);/,
    "关卡必须收掉兜底时钟");
  assert.match(app, /function clearInteractionResolveTimer\(\)[\s\S]*?window\.clearTimeout\(interactionResolveTimer\)/,
    "清理必须是真 clearTimeout");
  // 卡还在快照里反复到达（同一 id）时，旧时钟不得覆盖新的一次提交。
  const arm = sectionBetween("function armInteractionResolveTimer", "\nfunction clearInteractionResolveTimer");
  assert.match(arm, /clearInteractionResolveTimer\(\);/, "挂新时钟前必须先收掉旧的");
});
