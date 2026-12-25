import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const source = await readFile(new URL("./composer-input.js", import.meta.url), "utf8");
const {
  clearSubmittedText,
  shouldRestoreDraft,
  isComposingEnter,
  isSigilInput,
  composerSubmitPlan,
  composerViewSwitch,
  COMPOSER_ACTIVITY_THROTTLE_MS,
  COMPOSER_ACTIVITY_EVENTS,
  createComposerActivityReporter,
} = await import(
  `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`
);

// ── 提交清空：只移除已发送的那段，不吞提交往返期间的新输入 ──────────

test("clears the box when it still holds exactly the submitted text", () => {
  assert.equal(clearSubmittedText("写测试", "写测试"), "");
  assert.equal(clearSubmittedText("line1\nline2", "line1\nline2"), "");
});

test("keeps text typed during the submit round-trip", () => {
  // 用户在 Submit RPC 往返里又敲了字：追加在末尾 → 只切掉已发送的前缀。
  assert.equal(clearSubmittedText("写测试继续", "写测试"), "继续");
  assert.equal(clearSubmittedText("go test\n再补一句", "go test"), "\n再补一句");
});

test("never clobbers content the user rewrote mid-flight", () => {
  // 提交后用户整段改写（不是简单追加）：保留，宁留原文也不吞新输入。
  assert.equal(clearSubmittedText("另起一行", "写测试"), "另起一行");
  // 用户手动清空后又另写。
  assert.equal(clearSubmittedText("xyz", "abc"), "xyz");
});

test("is a no-op when nothing was submitted", () => {
  assert.equal(clearSubmittedText("草稿", ""), "草稿");
  assert.equal(clearSubmittedText("", ""), "");
  assert.equal(clearSubmittedText(null, ""), "");
  assert.equal(clearSubmittedText(undefined, "abc"), "");
});

// ── 草稿回填：不覆盖未落盘的本地输入 ──────────────────────────────

test("restores only a clean, unfocused draft whose backend copy differs", () => {
  assert.equal(shouldRestoreDraft({
    draft: true, snapshotComposer: "旧草稿", current: "", focused: false, dirty: false
  }), true);
});

test("refuses to restore while the user is editing or has unsaved input", () => {
  const base = { draft: true, snapshotComposer: "旧草稿", current: "", focused: false, dirty: false };
  assert.equal(shouldRestoreDraft({ ...base, focused: true }), false);
  assert.equal(shouldRestoreDraft({ ...base, dirty: true }), false);
});

test("skips restore when there is nothing to restore or copies already agree", () => {
  assert.equal(shouldRestoreDraft({ draft: false, snapshotComposer: "x", current: "", focused: false, dirty: false }), false);
  assert.equal(shouldRestoreDraft({ draft: true, snapshotComposer: "", current: "", focused: false, dirty: false }), false);
  assert.equal(shouldRestoreDraft({ draft: true, snapshotComposer: "同", current: "同", focused: false, dirty: false }), false);
});

// ── IME：合成中的 Enter 不是发送 ────────────────────────────────

test("treats composition-confirm Enter as non-submitting", () => {
  assert.equal(isComposingEnter({ key: "Enter", isComposing: true }), true);
  assert.equal(isComposingEnter({ key: "Enter", keyCode: 229 }), true);
  assert.equal(isComposingEnter({ key: "Enter" }, true), true);
});

test("lets a plain Enter submit", () => {
  assert.equal(isComposingEnter({ key: "Enter", isComposing: false, keyCode: 13 }), false);
  assert.equal(isComposingEnter(null), false);
  assert.equal(isComposingEnter(undefined, false), false);
});

// ── 提交路由：显式钉死目标会话，运行中会话不再"吸"走别人的输入 ─────────

test("普通对话输入走 SubmitToSession + 当前视图会话 ID", () => {
  assert.deepEqual(
    composerSubmitPlan({ text: "帮我跑一遍测试", viewedSessionID: "sess-4" }),
    { rpc: "SubmitToSession", args: ["sess-4", "帮我跑一遍测试", []] }
  );
});

test("输入框图片随普通对话一起交给后端（第三参 = ref 列表）", () => {
  // 图片属于**这一条消息**：ref 跟着同一次提交下去，后端据此把它写进用户消息
  // （对话区才能在消息下面画出缩略图）。去空白、保序、空串丢掉。
  assert.deepEqual(
    composerSubmitPlan({ text: "看这张图", viewedSessionID: "sess-4", imageRefs: ["media:aa", " media:bb ", ""] }),
    { rpc: "SubmitToSession", args: ["sess-4", "看这张图", ["media:aa", "media:bb"]] }
  );
  // 只有图没有字：正文空串照发（"看这张截图"是完整的一句请求）。
  assert.deepEqual(
    composerSubmitPlan({ text: "", viewedSessionID: "sess-4", imageRefs: ["media:aa"] }),
    { rpc: "SubmitToSession", args: ["sess-4", "", ["media:aa"]] }
  );
  // 非数组/缺省都归一成空数组：形状固定，"有没有图"由后端按 refs 判。
  assert.deepEqual(
    composerSubmitPlan({ text: "hi", viewedSessionID: "sess-4", imageRefs: null }),
    { rpc: "SubmitToSession", args: ["sess-4", "hi", []] }
  );
});

test("sigil 输入不夹带图片（后端路由器不吃图，chip 必须留在框里）", () => {
  assert.deepEqual(
    composerSubmitPlan({ text: "/compact", viewedSessionID: "sess-4", imageRefs: ["media:aa"] }),
    { rpc: "Submit", args: ["/compact"] }
  );
});

test("sigil 输入仍走后端路由器（Submit），不把命令当对话发出去", () => {
  for (const text of ["/compact", "#default", "#software-engineering", "$code"]) {
    assert.equal(isSigilInput(text), true, `${text} 应判为 sigil`);
    assert.deepEqual(composerSubmitPlan({ text, viewedSessionID: "sess-4" }), { rpc: "Submit", args: [text] });
  }
  assert.equal(isSigilInput("   /compact"), true, "前导空白不影响前缀判定");
  assert.equal(isSigilInput("  #software-engineering  "), true, "前后空白不影响单 token 插件切换");
  assert.equal(isSigilInput("先看 /compact"), false, "前缀只在开头才拥有输入");
  assert.equal(isSigilInput(""), false);
  assert.equal(isSigilInput(null), false);
});

test("Markdown 标题（# / ## 开头）不是插件激活 sigil，按普通对话走 SubmitToSession", () => {
  for (const text of [
    "# 标题\n内容",
    "# 编码评测任务（盲测模式）\n请修复问题",
    "# Heading",
    "## Heading",
    "### Subheading",
    "#",
    "#   ",
    "#1234 fix this issue"
  ]) {
    assert.equal(isSigilInput(text), false, `${JSON.stringify(text)} 不该判为插件激活 sigil`);
    assert.deepEqual(
      composerSubmitPlan({ text, viewedSessionID: "sess-4" }),
      { rpc: "SubmitToSession", args: ["sess-4", text, []] }
    );
  }
  for (const text of ["#software-engineering", "#default"]) {
    assert.equal(isSigilInput(text), true, `${text} 仍应作为插件激活 sigil`);
    assert.deepEqual(composerSubmitPlan({ text, viewedSessionID: "sess-4" }), { rpc: "Submit", args: [text] });
  }
});

test("文件引用输入不是 sigil：`@路径` 与普通对话走同一条 SubmitToSession", () => {
  // J-1b：`@` 让给文件指代后就不再是前缀（后端 sigils 表里也只剩 / # $）。
  // 它必须走**显式钉死视图会话**的那条路：引用是正文文本的一部分，不是一条命令。
  for (const text of ["@src/app.js 看看这里", "@", "@gui/frontend/dist"]) {
    assert.equal(isSigilInput(text), false, `${text} 不该判为 sigil`);
    assert.deepEqual(
      composerSubmitPlan({ text, viewedSessionID: "sess-4" }),
      { rpc: "SubmitToSession", args: ["sess-4", text, []] }
    );
  }
});

test("拿不到视图会话 ID 时退回 Submit（不往空 ID 上投）", () => {
  assert.deepEqual(composerSubmitPlan({ text: "hi", viewedSessionID: "" }), { rpc: "Submit", args: ["hi"] });
  assert.deepEqual(composerSubmitPlan({ text: "hi", viewedSessionID: "  " }), { rpc: "Submit", args: ["hi"] });
  assert.deepEqual(composerSubmitPlan({ text: "hi", viewedSessionID: null }), { rpc: "Submit", args: ["hi"] });
  assert.deepEqual(composerSubmitPlan({ text: "hi", viewedSessionID: " sess-9 " }), { rpc: "SubmitToSession", args: ["sess-9", "hi", []] });
});

// ── 输入框正文按会话归属：运行中会话里写的字不得被发给空闲会话 ──────────
// 复现（用户报告）：一个会话运行中（A），用户在它的输入框里写了插话/撤回了
// 排队消息，接着切到一个**没在运行**的会话（B）继续干活——输入框正文此前不
// 按会话归属，A 的字跟着视图留了下来，于是按 Enter 时它被当成 B 的内容提交
// （`composerSubmitPlan` 只认当前视图会话）。同一处脏位还挡住 B 自己的草稿
// 回填（shouldRestoreDraft 要求非脏）。

// switchOf 是按 composerViewSwitch 的真实调用序列驱动一次会话切换的小夹具：
// 起点是「已经在 from 会话、输入框里是 current」。
function switchOf({ from, to, current = "", dirty = false, stash = new Map() }) {
  return composerViewSwitch({ fromSessionID: from, toSessionID: to, current, dirty, stash });
}

test("写在一个会话里的未发送正文不会跟着视图切到另一个会话", () => {
  // A 运行中，用户在 A 的输入框里留了一句话（还没发）。
  const leaving = switchOf({ from: "", to: "A", current: "", stash: new Map() });
  const leavingA = switchOf({ from: "A", to: "B", current: "给 A 的插话", dirty: true, stash: leaving.stash });

  assert.equal(leavingA.switched, true, "视图会话变了，必须走一次归属切换");
  assert.equal(leavingA.text, "", "切到空闲会话 B 后输入框必须是空的（A 的字不能留给 B 提交）");
  assert.equal(leavingA.dirty, false, "新会话不继承上一个会话的脏位（否则它自己的草稿回填被挡住）");
  assert.equal(leavingA.stash.get("A"), "给 A 的插话", "A 的正文按会话留存，切回去还在");

  // 切回 A：属于 A 的正文回来，且是「本地内容」（可继续编辑/发送）。
  const backToA = switchOf({ from: "B", to: "A", current: "", stash: leavingA.stash });
  assert.equal(backToA.text, "给 A 的插话");
  assert.equal(backToA.dirty, true, "切回来的本地正文必须置脏：草稿会话的后端旧副本不得覆盖它");
});

test("切到空闲会话后提交的只能是该会话自己的内容", () => {
  // 端到端判据：归属切换 + 提交路由合起来看「这一次 Enter 到底发什么」。
  const stash = switchOf({ from: "", to: "A", current: "" }).stash;
  const atB = switchOf({ from: "A", to: "B", current: "给 A 的插话", dirty: true, stash });

  const afterSwitch = atB.text.trim();
  assert.equal(afterSwitch, "", "切换后的空输入框：回车是 no-op，不会把 A 的字发给 B");
  assert.equal(composerSubmitPlan({ text: "写给 B 的话", viewedSessionID: "B" }).args[0], "B");
});

test("同一会话重复渲染不动输入框（切换只在 ID 真的变了时发生）", () => {
  const same = switchOf({ from: "sess-1", to: "sess-1", current: "正在打字", dirty: true });
  assert.equal(same.switched, false);
  assert.equal(same.text, "正在打字");
  assert.equal(same.dirty, true);
  assert.equal(same.stash.size, 0);
});

test("首次挂载（还没有前置会话）保留已敲进去的内容，不吞字", () => {
  const first = switchOf({ from: "", to: "sess-1", current: "启动竞态里敲的字", dirty: true });
  assert.equal(first.text, "启动竞态里敲的字");
  assert.equal(first.switched, true);
  assert.equal(first.stash.get("sess-1"), "启动竞态里敲的字", "首次挂载的内容归到该会话名下");
});

test("目标会话 ID 缺失时不动输入框（快照未就绪）", () => {
  const missing = switchOf({ from: "sess-1", to: "", current: "写了一半", dirty: true });
  assert.equal(missing.switched, false);
  assert.equal(missing.text, "写了一半");
  assert.equal(missing.dirty, true);
});

test("空正文不留占位，切换后回到「没有本地内容」的干净态", () => {
  const stash = switchOf({ from: "", to: "A", current: "" }).stash;
  const away = switchOf({ from: "A", to: "B", current: "", dirty: false, stash });
  assert.equal(away.stash.has("A"), false, "空正文不占位子");
  assert.equal(away.text, "");
  assert.equal(away.dirty, false);
  const idle = switchOf({ from: "B", to: "D", current: "", dirty: false, stash: away.stash });
  assert.equal(idle.dirty, false, "空闲草稿会话（无本地留存）必须留出回填位");
});

test("留存表有上限（LRU）：正文只是未发送的本地草稿，不随会话数无限长", () => {
  let stash = new Map();
  for (let index = 0; index < 30; index++) {
    stash = switchOf({ from: `sess-${index}`, to: `sess-${index + 1}`, current: `第 ${index} 句`, stash }).stash;
  }
  assert.equal(stash.size, 24, `留存表必须收在上限内，实际 ${stash.size}`);
  assert.equal(stash.has("sess-5"), false, "最早的那几条被 LRU 淘汰");
  assert.equal(stash.has("sess-6"), true, "最近用过的会话仍在表里");
  assert.equal(stash.get("sess-29"), "第 29 句", "最新一条完整保留");
});

// app.js 是 DOM 绑定脚本，node 侧按仓库既有口径做源码级断言（见
// chat-view-input-lock.test.mjs）：只钉「哪条路径 / 哪个规则被接上」，行为边界
// 由上面 composerSubmitPlan / composerViewSwitch 的用例覆盖。
const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");

test("app.js：composer 提交经 composerSubmitPlan 显式钉会话，不裸调会被后端 current 带偏的 Submit", () => {
  assert.ok(
    appSource.includes("composerSubmitPlan({ text, viewedSessionID: client.current()?.session?.id, imageRefs })"),
    "提交必须显式取当前视图会话（await 之前取，不是 RPC 回来时取），并把图片 ref 一并交给后端"
  );
  assert.ok(appSource.includes("await invoke(plan.rpc, ...plan.args)"), "提交必须走 plan 决定的 RPC");
  assert.ok(
    !appSource.includes('invoke("Submit"'),
    "不得回退到 ambient Submit——它重读后端「当前会话」，正是运行中会话吸走输入的那条路"
  );
});

test("app.js：整份渲染按视图会话对齐输入框正文，且先于草稿回填", () => {
  assert.ok(
    appSource.includes("composerViewSwitch({\n    fromSessionID: composerSessionID,"),
    "输入框正文归属切换必须经 composerViewSwitch（规则不在壳层重写一遍）"
  );
  const syncIndex = appSource.indexOf("syncComposerSession(snapshot);");
  const restoreIndex = appSource.indexOf("restoreComposerDraft(snapshot);");
  const renderIndex = appSource.indexOf("function render(snapshot, options = {})");
  assert.ok(syncIndex > renderIndex && restoreIndex > syncIndex,
    "render 里必须先对齐归属（syncComposerSession）再谈草稿回填（restoreComposerDraft）");
  assert.ok(
    appSource.includes("composerStash = new Map()"),
    "留存表必须是壳层持有的会话级状态（跨渲染保留）"
  );
});

test("app.js：composer 提交链只有一个入口，其它来源（图形视图 / 网页的 ask-agent）也走它", () => {
  assert.equal(
    (appSource.match(/composerSubmitPlan\(/g) || []).length,
    1,
    "提交规划只能出现在 composer 提交链里一次；ask-agent 自己拼 composerSubmitPlan + invoke 就是第二条链"
  );
  assert.equal(
    (appSource.match(/invoke\(\s*(plan\.rpc|"SubmitToSessionWithReceipt"|"SubmitToSessionWithAttachments")/g) || []).length,
    3,
    "提交 RPC（sigil / 回执 / 带文档）各只在一处发起"
  );
});

// ── 输入框交互心跳（composer_activity）：15s 节流、零阻塞、可清理 ──────────

function createFakeClockAndTimers(startMs = 1_700_000_000_000) {
  let currentMs = startMs;
  let nextID = 1;
  const activeTimers = new Map();
  return {
    now: () => currentMs,
    advance(ms) {
      currentMs += ms;
      for (const [id, entry] of Array.from(activeTimers.entries())) {
        if (entry.fireAt <= currentMs) {
          activeTimers.delete(id);
          entry.fn();
        }
      }
    },
    setTimer(fn, ms) {
      const id = nextID++;
      activeTimers.set(id, { fn, fireAt: currentMs + ms });
      return id;
    },
    clearTimer(id) {
      activeTimers.delete(id);
    },
    activeTimerCount() {
      return activeTimers.size;
    },
  };
}

function createFakeEventTarget() {
  const listeners = new Map();
  return {
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatch(type) {
      for (const fn of listeners.get(type) ?? []) fn({ type });
    },
    listenerCount() {
      let total = 0;
      for (const set of listeners.values()) total += set.size;
      return total;
    },
  };
}

test("composer_activity：15s 窗口内多次敲击仅上报 1 次，满 15s 后再次敲击才重新上报", () => {
  assert.equal(COMPOSER_ACTIVITY_THROTTLE_MS, 15_000);
  const clock = createFakeClockAndTimers();
  const reports = [];
  const reporter = createComposerActivityReporter({
    onReport: (payload) => reports.push(payload),
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
  });

  // 第 0ms 首次输入：立即上报
  assert.equal(reporter.notify({ sessionID: "sess-1", projectID: "proj-a" }), true);
  assert.equal(reports.length, 1);
  assert.equal(reports[0].type, "composer_activity");
  assert.equal(reports[0].session_id, "sess-1");
  assert.equal(reports[0].project_id, "proj-a");

  // 15s 内连续多次敲击：全部节流抑制
  clock.advance(1_000);
  assert.equal(reporter.notify({ sessionID: "sess-1", projectID: "proj-a" }), false);
  clock.advance(8_000);
  assert.equal(reporter.notify({ sessionID: "sess-1", projectID: "proj-a" }), false);
  clock.advance(5_999); // 累计 14_999ms
  assert.equal(reporter.notify({ sessionID: "sess-1", projectID: "proj-a" }), false);
  assert.equal(reports.length, 1, "15s 内多次输入只能上报一次");

  // 满 15_000ms：下一次输入重新上报
  clock.advance(1);
  assert.equal(reporter.notify({ sessionID: "sess-1", projectID: "proj-a" }), true);
  assert.equal(reports.length, 2, "超过 15s 后的下一次输入必须再次上报");

  // 新窗口内再次抑制，再过 15s 再放行
  clock.advance(14_999);
  assert.equal(reporter.notify({ sessionID: "sess-1" }), false);
  assert.equal(reports.length, 2);
  clock.advance(1);
  assert.equal(reporter.notify({ sessionID: "sess-1" }), true);
  assert.equal(reports.length, 3);

  reporter.dispose();
  assert.equal(clock.activeTimerCount(), 0, "dispose 必须清理活跃定时器");
});

test("composer_activity：切换会话立即上报，缺失 sessionID 静默跳过", () => {
  const clock = createFakeClockAndTimers();
  const reports = [];
  const reporter = createComposerActivityReporter({
    onReport: (payload) => reports.push(payload),
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
  });

  assert.equal(reporter.notify({ sessionID: "" }), false);
  assert.equal(reporter.notify({ sessionID: "   " }), false);
  assert.equal(reports.length, 0);

  assert.equal(reporter.notify({ sessionID: "sess-a" }), true);
  clock.advance(2_000);
  assert.equal(reporter.notify({ sessionID: "sess-b", dotID: "dot-1" }), true, "切到新会话不受旧会话节流窗口阻塞");
  assert.equal(reports.length, 2);
  assert.equal(reports[1].session_id, "sess-b");
  assert.equal(reports[1].dot_id, "dot-1");

  reporter.dispose();
});

test("composer_activity：bind 覆盖 typing/paste/composition 事件，dispose 彻底解绑并清定时器", () => {
  const clock = createFakeClockAndTimers();
  const target = createFakeEventTarget();
  const reports = [];
  const reporter = createComposerActivityReporter({
    onReport: (payload) => reports.push(payload),
    getContext: () => ({ sessionID: "sess-dom" }),
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
  });

  const unbind = reporter.bind(target);
  assert.equal(target.listenerCount(), COMPOSER_ACTIVITY_EVENTS.length);

  // 各类输入事件共享 15s 节流窗口
  target.dispatch("keydown");
  target.dispatch("input");
  target.dispatch("paste");
  target.dispatch("compositionstart");
  target.dispatch("compositionupdate");
  target.dispatch("compositionend");
  assert.equal(reports.length, 1);

  clock.advance(15_000);
  target.dispatch("paste");
  assert.equal(reports.length, 2);
  assert.equal(clock.activeTimerCount(), 1);

  // unbind 移除事件监听；dispose 清理定时器并永久停止上报
  unbind();
  assert.equal(target.listenerCount(), 0);
  reporter.dispose();
  assert.equal(clock.activeTimerCount(), 0);
  clock.advance(20_000);
  assert.equal(reporter.notify({ sessionID: "sess-dom" }), false, "dispose 后不得再上报");
  assert.equal(reports.length, 2);
});

test("composer_activity：零阻塞——回调同步抛错或异步 reject 均不影响输入流程", async () => {
  const clock = createFakeClockAndTimers();
  const throwingReporter = createComposerActivityReporter({
    onReport: () => { throw new Error("sync boom"); },
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
  });
  assert.equal(throwingReporter.notify({ sessionID: "sess-1" }), true);
  throwingReporter.dispose();

  const rejectingReporter = createComposerActivityReporter({
    onReport: () => Promise.reject(new Error("async boom")),
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
  });
  assert.equal(rejectingReporter.notify({ sessionID: "sess-1" }), true);
  // 等待微任务排空，确认不会触发未处理拒绝
  await new Promise((resolve) => setImmediate(resolve));
  rejectingReporter.dispose();
});

test("composer_activity：reset 清空节流状态与定时器，允许下一次立即上报", () => {
  const clock = createFakeClockAndTimers();
  const reports = [];
  const reporter = createComposerActivityReporter({
    onReport: (payload) => reports.push(payload),
    now: clock.now,
    setTimer: clock.setTimer,
    clearTimer: clock.clearTimer,
  });

  assert.equal(reporter.notify({ sessionID: "sess-1" }), true);
  assert.equal(clock.activeTimerCount(), 1);
  reporter.reset();
  assert.equal(clock.activeTimerCount(), 0);
  assert.equal(reporter.notify({ sessionID: "sess-1" }), true);
  assert.equal(reports.length, 2);
  reporter.dispose();
});
