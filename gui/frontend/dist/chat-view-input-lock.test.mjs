import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

// 输入区锁（chat-view.js `renderControls`）的行为边界。锁有两种形态：
//   - restoring（目标会话恢复中）：整块 composer 只读壳；
//   - switching（本端已发起切换、渲染层还没拿到 restoring 快照）：**只锁输入**，
//     不得连带锁死当前会话的「停止」与历史栏。
//
// 语义背景与修法：docs/devlog/2026-09-17-submit-during-cold-restore-repro.md。
// 前端锁只是呈现；restoring 期间的权威判据在应用层（ErrSessionRestoring，
// application/core/session_submit_restoring_test.go）。

function dataURL(source) {
  return `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`;
}

const chatSource = (await readFile(new URL("./chat-view.js", import.meta.url), "utf8"))
  .replace('"./components.js"', `"${dataURL("export function renderConversationModel(messages, chat, draft) { return { messages, chat, draft, items: [] }; } export function renderConversationLoading(mode) { return '<section data-session-loading=\"' + mode + '\"></section>'; } export function renderMessageQueue() { return ''; }")}"`)
  // 压缩分界（会话单例的那条虚线）不参与输入区锁：这里只钉住导入解析，返回"无分界"。
  .replace('"./compaction-format.js"', `"${dataURL("export function conversationCompactionAnchor() { return null; }")}"`)
  // 活动状态横幅同样不参与输入区锁：桩掉（chat-view.js 新增的 import 必须在这里登记，
  // 否则 data: URL 无法解析相对 import，整个用例连跑都跑不到）。
  .replace('"./activity-status.js"', `"${dataURL("export function deriveActivityStatus() { return null; } export function renderActivityBanner() { return ''; }")}"`)
  // 编辑队列（前端本地队列）不参与输入区锁：桩掉（chat-view.js 新增的 import 必须在这里
  // 登记，否则 data: URL 无法解析相对 import，整个用例连跑都跑不到）。queueCommitVisible
  // 仍指向真实现：队列签名要按它算「提交」按钮的可见性，桩掉就不成其为判据了。
  .replace('"./edit-queue.js"', `"${dataURL(`export { queueCommitVisible } from "${new URL("./edit-queue.js", import.meta.url).href}"; export function renderEditQueueSegment() { return ''; }`)}"`)
  .replace('"./protocol.js"', `"${dataURL("export function historyWindowed() { return false; }")}"`);
const { createChatView } = await import(dataURL(chatSource));

function makeClassList() {
  const set = new Set();
  return {
    add: (...names) => names.forEach(name => set.add(name)),
    remove: (...names) => names.forEach(name => set.delete(name)),
    toggle: (name, force) => {
      const on = force === undefined ? !set.has(name) : Boolean(force);
      if (on) set.add(name); else set.delete(name);
      return on;
    },
    contains: name => set.has(name)
  };
}

function makeElement() {
  const element = {
    textContent: "",
    placeholder: "",
    title: "",
    disabled: false,
    value: "",
    attributes: {},
    dataset: {},
    classList: makeClassList(),
    setAttribute(name, value) { element.attributes[name] = String(value); }
  };
  return element;
}

const ELEMENT_NAMES = [
  "empty-state", "composer-status", "send-button", "prompt", "composer",
  "stop-button", "connection-dot", "history-bar", "load-history", "latest-history"
];

function makeView() {
  const elements = {};
  for (const name of ELEMENT_NAMES) elements[name] = makeElement();
  const renders = [];
  const view = createChatView(elements, { render: (model, options) => renders.push({ model, options }) });
  return { view, elements, renders };
}

function snapshot({ status = "idle", running = false, queued = 0, hasMoreHistory = false, conversation } = {}) {
  return {
    session: { id: "s1", status },
    chat: { running, queued_count: queued },
    conversation: conversation || [{ id: "m1", role: "user", content: "hi" }],
    has_more_history: hasMoreHistory
  };
}

test("restoring 锁整块 composer（输入、停止、历史栏）", () => {
  const { view, elements } = makeView();
  view.renderControls(snapshot({ status: "restoring", running: true, hasMoreHistory: true }));
  assert.equal(elements.prompt.disabled, true);
  assert.equal(elements["send-button"].disabled, true);
  assert.equal(elements["composer-status"].textContent, "正在恢复会话…");
  assert.equal(elements.prompt.placeholder, "会话内容恢复中…");
  assert.equal(elements["stop-button"].classList.contains("hidden"), true);
  assert.equal(elements["history-bar"].classList.contains("hidden"), true);
});

test("switching 只锁输入，不锁停止 / 历史栏", () => {
  const { view, elements } = makeView();
  view.renderControls(snapshot({ status: "running", running: true, queued: 2, hasMoreHistory: true }), true);
  assert.equal(elements.prompt.disabled, true);
  assert.equal(elements["send-button"].disabled, true);
  assert.equal(elements["composer-status"].textContent, "正在切换会话…");
  assert.equal(elements.prompt.placeholder, "正在切换会话…");
  assert.equal(elements["send-button"].title, "正在切换会话");
  assert.equal(elements["send-button"].attributes["aria-label"], "正在切换会话");
  // 关键：切换窗口里当前运行回合的停止与历史回看必须继续可用。
  assert.equal(elements["stop-button"].classList.contains("hidden"), false);
  assert.equal(elements["history-bar"].classList.contains("hidden"), false);
});

test("切换会话立即在消息区显示局部骨架", () => {
  const { view, renders } = makeView();
  view.renderSessionLoading("switching");
  assert.equal(renders.length, 1);
  assert.deepEqual(renders[0].model.items.map(item => item.key), ["chat:session-loading"]);
  assert.match(renders[0].model.items[0].html, /data-session-loading="switching"/);
});

test("switching 结束（快照已到位）后恢复可发送与运行态文案", () => {
  const { view, elements } = makeView();
  view.renderControls(snapshot({ status: "running", running: true }), true);
  view.renderControls(snapshot({ status: "running", running: true }));
  assert.equal(elements.prompt.disabled, false);
  assert.equal(elements["send-button"].disabled, false);
  assert.equal(elements["composer-status"].textContent, "执行中");
  assert.equal(elements.prompt.placeholder, "继续输入，Enter 加入队列");
});

test("空闲且非切换时可发送", () => {
  const { view, elements } = makeView();
  view.renderControls(snapshot({ status: "idle" }));
  assert.equal(elements.prompt.disabled, false);
  assert.equal(elements["send-button"].disabled, false);
  assert.equal(elements["composer-status"].textContent, "就绪");
  assert.equal(elements.composer.attributes["aria-busy"], "false");
});

test("恢复/运行期间 composer 暴露 aria-busy，结束后复位", () => {
  const { view, elements } = makeView();
  view.renderControls(snapshot({ status: "restoring", running: true }));
  assert.equal(elements.composer.attributes["aria-busy"], "true");
  view.renderControls(snapshot({ status: "running", running: true }));
  assert.equal(elements.composer.attributes["aria-busy"], "true");
  view.renderControls(snapshot({ status: "idle", running: false }));
  assert.equal(elements.composer.attributes["aria-busy"], "false");
});

test("单调 OR：restoring 与 switching 同时成立时锁不提前解除", () => {
  const { view, elements } = makeView();
  // 两者同时成立 → 取射程更大的 restoring（整块只读壳）。
  view.renderControls(snapshot({ status: "restoring", running: true, hasMoreHistory: true }), true);
  assert.equal(elements.prompt.disabled, true);
  assert.equal(elements["composer-status"].textContent, "正在恢复会话…");
  // restoring 已清、switching 仍在途 → 仍锁输入：不得因为快照回到 running 就解锁。
  view.renderControls(snapshot({ status: "running", running: true }), true);
  assert.equal(elements.prompt.disabled, true);
  assert.equal(elements["composer-status"].textContent, "正在切换会话…");
  // 两个条件都清 → 才解锁。
  view.renderControls(snapshot({ status: "running", running: true }), false);
  assert.equal(elements.prompt.disabled, false);
  assert.equal(elements["composer-status"].textContent, "执行中");
});

const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");

test("app.js：切换在途标志贯穿 composer 的每个渲染落点与生命周期", () => {
  // app.js 是 DOM 绑定脚本，node 侧按仓库既有口径做源码级断言（见
  // role-session-refresh.test.mjs / queue-edit.test.mjs）：只钉「哪条渲染路径
  // 带没带 switching」，行为边界由上面的 renderControls 用例覆盖。
  assert.match(
    appSource,
    /const resuming = Boolean\(state\.resumingSessionID\);[\s\S]{0,240}?chatView\.render\(snapshot, mode, resuming, composerDraftPageText\(snapshot\), streamPhase\)/,
    "整份渲染必须把 resumingSessionID 作为 switching 传入，并把本页草稿与当前流态传给会话行渲染"
  );
  const calls = appSource.match(/chatView\.renderControls\(([^\n]*)\)/g) || [];
  assert.ok(calls.length >= 3, `期望至少 3 个 renderControls 落点，实际 ${calls.length}`);
  assert.ok(
    calls.some(call => call.includes("Boolean(state.resumingSessionID)")),
    "增量渲染落点必须传 switching"
  );
  assert.ok(
    calls.some(call => call === "chatView.renderControls(client.current(), true)"),
    "置位 switching 后必须显式重渲 composer（不等下一次快照）"
  );
  assert.match(
    appSource,
    /state\.resumingSessionID = sessionID;[\s\S]*?publishConversationProbe\(chatView\.renderSessionLoading\("switching"\)\);[\s\S]*?chatView\.renderControls\(client\.current\(\), true\)/,
    "置位 switching 后必须立刻把消息区切到局部骨架，再锁 composer"
  );
  assert.match(
    appSource,
    /state\.resumingSessionID = "";[\s\S]*?renderConversationSurface\(latest, \{ mode: "bottom", page: true \}\)/,
    "切换结束清位后必须按最终快照完整重绘正文，不能只重算 composer"
  );
  assert.ok(
    calls.some(call => call === "chatView.renderControls(latest)"),
    "切换结束后必须按权威快照重算解锁"
  );

  const setIndex = appSource.indexOf("state.resumingSessionID = sessionID;");
  const invokeIndex = appSource.indexOf('await invoke("ResumeSession", sessionID);');
  const clearIndex = appSource.indexOf('state.resumingSessionID = "";');
  assert.ok(setIndex >= 0 && invokeIndex > setIndex, "置位必须发生在 ResumeSession 之前");
  assert.ok(clearIndex > invokeIndex, "清位必须发生在切换结束之后");
  assert.ok(
    /finally\s*\{[\s\S]{0,200}state\.resumingSessionID = "";/.test(appSource),
    "清位必须在 finally（失败回滚也不留锁）"
  );
});

test("render 在 switching 窗口不闪「暂无消息」空态并锁输入", () => {
  const { view, elements, renders } = makeView();
  view.render(snapshot({ status: "idle", conversation: [] }), "bottom", true);
  assert.equal(elements["empty-state"].classList.contains("hidden"), true);
  assert.equal(elements.prompt.disabled, true);
  assert.equal(renders.length, 1);

  // 对照：同一份空会话、非切换 → 空态可见。
  const plain = makeView();
  plain.view.render(snapshot({ status: "idle", conversation: [] }), "bottom", false);
  assert.equal(plain.elements["empty-state"].classList.contains("hidden"), false);
  assert.equal(plain.elements.prompt.disabled, false);
});

test("草稿会话不是空页：未发送草稿让空态消失并把草稿喂给渲染模型", () => {
  const { view, elements, renders } = makeView();
  view.render(snapshot({ status: "idle", conversation: [] }), "bottom", false, "还没发出去的字");
  assert.equal(
    elements["empty-state"].classList.contains("hidden"),
    true,
    "有草稿的这一页不该显示「暂无消息」空态"
  );
  assert.equal(renders.at(-1).model.draft, "还没发出去的字");

  // 对照：同一份空会话、没有草稿 → 仍是空页。
  const plain = makeView();
  plain.view.render(snapshot({ status: "idle", conversation: [] }), "bottom", false, "");
  assert.equal(plain.elements["empty-state"].classList.contains("hidden"), false);
});

test("app.js：已撤回「未发送草稿行」——页面草稿恒为空且不再引用 draft-lifecycle", () => {
  // 会话行渲染已收敛到 renderConversationSurface 一个出口（D3），这里钉的是
  // 那个出口仍把统一草稿入参传给两条渲染分支（整页 / 增量·流式·激活）。
  const conversationCalls = appSource.match(/chatView\.renderConversation\(\s*snapshot\.conversation \|\| \[\],[\s\S]{0,600}?\);/g) || [];
  assert.equal(conversationCalls.length, 1,
    `会话行渲染只允许在统一出口调用一次，实际 ${conversationCalls.length} 处`);
  for (const call of conversationCalls) {
    assert.ok(
      call.includes("composerDraftPageText(snapshot)"),
      `会话行渲染落点必须保留统一的草稿入参：${call.slice(0, 90)}…`
    );
  }
  assert.match(appSource, /chatView\.render\(snapshot, mode, resuming, composerDraftPageText\(snapshot\), streamPhase\)/,
    "整页渲染分支同样必须带统一的草稿入参");
  // 撤回：未发送输入不再作为草稿行（composerDraftPageText 恒空），且壳层不再引用
  // 已删除的 draft-lifecycle 模块 / 草稿生命周期同步点。
  assert.match(appSource, /function composerDraftPageText\(\) \{\s*return "";\s*\}/);
  assert.doesNotMatch(appSource, /draft-lifecycle\.js/);
  assert.doesNotMatch(appSource, /syncComposerDraftState/);
});

test("红色停止键按下后立即显示「正在急停…」，回合结束自动复位", () => {
  const { view, elements } = makeView();
  view.render(snapshot({ running: true }));
  assert.equal(elements["composer-status"].textContent, "执行中");

  // 点下停止键：后端受理到 turn.interrupted 之间必须说“正在急停”，
  // 而不是继续“执行中”（否则看起来像按钮没反应）。
  view.markStopping(true);
  view.render(snapshot({ running: true }));
  assert.equal(elements["composer-status"].textContent, "正在急停…");

  // 回合真正结束：自动复位到就绪。
  view.render(snapshot({ running: false }));
  assert.equal(elements["composer-status"].textContent, "就绪");

  // 下一轮 running 不得残留 stopping。
  view.render(snapshot({ running: true }));
  assert.equal(elements["composer-status"].textContent, "执行中");
});

test("app.js：停止键先调用 markStopping 再申请取消（即时反馈不依赖后端往返）", () => {
  const handler = appSource.slice(appSource.indexOf('elements["stop-button"].addEventListener("click"'));
  const mark = handler.indexOf("chatView.markStopping(true)");
  const cancel = handler.indexOf('invoke("CancelChat"');
  assert.ok(mark >= 0 && cancel >= 0, "停止键必须同时有 markStopping 与 CancelChat");
  assert.ok(mark < cancel, "markStopping 必须在 CancelChat 之前（先改呈现，再等后端）");
});
