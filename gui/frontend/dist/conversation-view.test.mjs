import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import {
  canAdoptMessageRow,
  canPatchMessageBody,
  computeConversationWindow,
  conversationRenderProbe,
  countGenuineArrivals,
  createConversationView,
  identitySwapCandidate,
  incrementalHistoryLimit,
  settleConversationTailAtSessionBoundary,
  shouldRepaintConversationBoundary,
  shouldAutoLoadOlder,
  shouldFollowTail
} from "./conversation-view.js";
import { renderConversationModel, TOOL_DOMAIN_EXPAND_STEP, TOOL_DOMAIN_WINDOW_SIZE } from "./components.js";
import { inputIndexSignature } from "./conversation-wheel.js";

// 这一份钉的是「顶部 sentinel 自动翻更早页」的准入纪律：**用户停在尾部时一律不翻**。
//
// 背景（2026-09-27 定位）：可见窗口是"从 history_offset 起的连续一段"，翻更早页会把
// 窗口整体后退，尾部那一段随之离开 DOM。sentinel 的 IntersectionObserver 只看几何
// （rootMargin 160px），于是"容器从 display:none 重新显示 / 侧栏压缩 / 布局抖动"都会
// 在用户根本没滚到顶时触发它——最新消息就这样被静默移出窗口。这条纪律是唯一判据，
// 因此单独抽成纯函数在这里钉住；显式的「加载更早」按钮走宿主命令，不受此限制。

const tailState = {
  hasLoader: true,
  canLoadMore: true,
  loadingOlder: false,
  sentinelArmed: true,
  followsTail: true
};

test("停在尾部时不自动翻更早页（最新消息不得被移出窗口）", () => {
  assert.equal(shouldAutoLoadOlder(tailState), false);
  // 关键回归：sentinel 被几何变化"叫醒"（armed）也不能翻——尾部才是判据。
  assert.equal(shouldAutoLoadOlder({ ...tailState, sentinelArmed: true, followsTail: true }), false);
});

test("离开尾部且有更早历史时才自动翻页", () => {
  assert.equal(shouldAutoLoadOlder({ ...tailState, followsTail: false }), true);
});

test("没有更早历史 / 正在翻页 / 未武装 / 无加载器时都不翻", () => {
  assert.equal(shouldAutoLoadOlder({ ...tailState, followsTail: false, canLoadMore: false }), false);
  assert.equal(shouldAutoLoadOlder({ ...tailState, followsTail: false, loadingOlder: true }), false);
  assert.equal(shouldAutoLoadOlder({ ...tailState, followsTail: false, sentinelArmed: false }), false);
  assert.equal(shouldAutoLoadOlder({ ...tailState, followsTail: false, hasLoader: false }), false);
});

test("缺省/畸形状态按不翻处理（绝不因为状态缺失就去翻页）", () => {
  assert.equal(shouldAutoLoadOlder(undefined), false);
  assert.equal(shouldAutoLoadOlder({}), false);
});

// 背景（2026-10-31）：可见窗口是"固定条数的连续区间"，装更早一页时会丢掉尾部
// 同样多的行。整窗翻页（limit=0）与旧窗口零重叠 → 用户正在读的那一段整批消失、
// captureScrollAnchor 记下的锚点行也一起没了 → 只剩"按 scrollHeight 增量"的
// 补偿，而整窗后退时新旧高度几乎相等、增量≈0 → 视口被留在新窗口顶部，即整整
// 一页之前的内容（现象："往上滚一点就跳到很早的会话记录"）。
// 自动翻页因此必须走**增量步长**（小于窗口），留出重叠让锚点存活。
test("自动翻页的步长必须小于窗口（留出重叠，锚点行才不会整批消失）", () => {
  const limit = incrementalHistoryLimit({ windowSize: 200, visible: 200 });
  assert.equal(limit, 50);
  assert.ok(limit < 200, "步长必须小于窗口，否则新旧窗口零重叠");
  // 拿不到 conversation_window 时退回可见条数（生产里两者是同一个数）。
  assert.equal(incrementalHistoryLimit({ windowSize: 0, visible: 100 }), 25);
  // 极短窗口没有重叠可言；0 = 交回后端按整窗处理。
  assert.equal(incrementalHistoryLimit({ windowSize: 1, visible: 1 }), 0);
  assert.equal(incrementalHistoryLimit({}), 0);
  assert.equal(incrementalHistoryLimit(), 0);
  assert.equal(incrementalHistoryLimit({ windowSize: Number.NaN, visible: 8 }), 2);
});

test("自动翻页走增量步长，显式回读仍按整窗（页数估算与整窗对齐）", async () => {
  const source = await readFile(new URL("./conversation-view.js", import.meta.url), "utf8");
  assert.match(source, /await options\.loadMore\(\{ incremental: true \}\)/, "sentinel 自动翻页必须请求增量步长");
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  assert.match(app, /loadMore: options => loadOlderHistory\(options\)/);
  assert.match(app, /invoke\("LoadMoreHistory", limit\)/);
  // 轮轴回读按整窗估算页数，必须仍传 0（整窗），否则一次回读读不到目标轮次。
  assert.match(app, /async function locateInputByReadBack\(\)[\s\S]{0,200}loadOlderHistory\(\)/);
});

test("锚点行整批离开窗口时不得退回高度增量（会留在新窗口顶部）", async () => {
  const source = await readFile(new URL("./conversation-view.js", import.meta.url), "utf8");
  const body = source.slice(source.indexOf("function restoreScroll("), source.indexOf("function settleConversationTailAtSessionBoundary"));
  assert.doesNotMatch(
    body,
    /before\.top \+ Math\.max\(container\.scrollHeight - before\.height, 0\)/,
    "整窗后退时高度增量≈0，会把视口留在新窗口顶部（整整一页之前）"
  );
  assert.match(body, /if \(restoreScrollAnchor\(container, anchor\)\) return;[\s\S]{0,600}setScrollInstantly\(container, container\.scrollHeight\)/,
    "锚点失效时必须落到与新阅读位置相邻的地方（新窗口末尾）");
});

test("翻更早页后轮轴索引指纹要跟着窗口位置变（条数不变但偏移在动）", async () => {
  const snapshot = {
    session: { id: "s1" },
    conversation: [{ role: "user", id: "m1" }],
    history_offset: 0,
    conversation_window: 200,
    has_more_history: true
  };
  const before = inputIndexSignature(snapshot);
  const after = inputIndexSignature({ ...snapshot, history_offset: 200 });
  assert.notEqual(before, after, "翻页后条数不变，指纹必须带 history_offset");

  // 判据只有 conversation-wheel.js 的 inputIndexSignature 一份；app.js 必须复用它，
  // 不得再内联一份 `${sessionID}:...` 指纹（86eccaca 已迁走，这里钉住不回潮）。
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  assert.match(app, /const signature = inputIndexSignatureOf\(snapshot\)/, "app.js 必须复用唯一指纹实现");
  assert.doesNotMatch(app, /const signature = `\$\{sessionID\}:/, "不得在 app.js 复制第二份指纹判据");
});

test("流式正文只允许 patch 稳定消息的 body；外壳变化仍走 keyed 替换", () => {
  const before = `<article class="message assistant" data-conversation-key="message:a"><div class="message-head"><strong>AGENT</strong></div><div class="message-body" data-message-body="true">旧</div><!--/seelex-message-body--><div class="message-actions"></div></article>`;
  const next = `<article class="message assistant" data-conversation-key="message:a"><div class="message-head"><strong>AGENT</strong></div><div class="message-body" data-message-body="true">新正文</div><!--/seelex-message-body--><div class="message-actions"></div></article>`;
  const shellChanged = next.replace("<strong>AGENT</strong>", "<strong>EXEC</strong>");
  assert.equal(canPatchMessageBody(before, next), true);
  assert.equal(canPatchMessageBody(before, shellChanged), false);
  assert.equal(canPatchMessageBody("", next), false);
});

test("用户接管滚动后 auto/preserve 都不得抢回尾部", () => {
  assert.equal(shouldFollowTail("auto", true), true);
  assert.equal(shouldFollowTail("auto", false), false);
  assert.equal(shouldFollowTail("bottom", false), true);
  assert.equal(shouldFollowTail("preserve", true), false);
  assert.equal(shouldFollowTail("anchor", true), false);
});

test("会话边界在布局完成后按新高度重新贴尾", () => {
  const style = { display: "grid", scrollBehavior: "smooth" };
  const container = {
    style,
    scrollTop: 120,
    scrollHeight: 920,
    clientHeight: 640
  };
  settleConversationTailAtSessionBoundary(container, true);
  assert.equal(style.display, "grid");
  assert.equal(container.scrollTop, 920, "恢复后必须落到新会话真实尾部");
});

test("会话切换或空壳首次收到正文都算渲染边界", () => {
  assert.equal(shouldRepaintConversationBoundary({
    previousSessionID: "session-a",
    nextSessionID: "session-b",
    hadContent: true,
    hasContent: true
  }), true, "切换到另一会话必须刷新合成层");
  assert.equal(shouldRepaintConversationBoundary({
    previousSessionID: "session-b",
    nextSessionID: "session-b",
    hadContent: false,
    hasContent: true
  }), true, "restoring 空壳收到正文时也必须刷新");
  assert.equal(shouldRepaintConversationBoundary({
    previousSessionID: "session-b",
    nextSessionID: "session-b",
    hadContent: true,
    hasContent: true
  }), false, "普通流式/增量更新不得反复 display 抖动");
});

test("会话渲染探针区分 snapshot 为空、前端丢弃与布局隐藏", () => {
  const base = {
    targetSessionID: "target",
    viewSessionID: "target",
    snapshotCount: 12,
    renderedCount: 12,
    visibleCount: 12
  };
  assert.equal(conversationRenderProbe(base).verdict, "ok");
  assert.equal(conversationRenderProbe({ ...base, loading: true }).verdict, "loading");
  assert.equal(conversationRenderProbe({ ...base, viewSessionID: "old" }).verdict, "target-not-loaded");
  assert.equal(conversationRenderProbe({ ...base, snapshotCount: 0, renderedCount: 0, visibleCount: 0 }).verdict, "snapshot-empty");
  assert.equal(conversationRenderProbe({ ...base, renderedCount: 0, visibleCount: 0 }).verdict, "frontend-dropped");
  assert.equal(conversationRenderProbe({ ...base, visibleCount: 0 }).verdict, "layout-hidden");
  assert.equal(conversationRenderProbe({ ...base, hiddenRowCount: 2 }).verdict, "rows-transparent");
  const sized = conversationRenderProbe({ ...base, maxRowHeight: 486, containerHeight: 640 });
  assert.equal(sized.verdict, "ok");
  assert.equal(sized.maxRowHeight, 486);
  assert.equal(sized.containerHeight, 640);
  assert.equal(conversationRenderProbe({ ...base, maxRowHeight: 2000, containerHeight: 640 }).verdict, "tall-row");
  assert.equal(conversationRenderProbe({ ...base, maxGap: 360, containerHeight: 640 }).verdict, "layout-gap");
});

test("会话容器暴露 aria-busy / stream phase，局部 patch 不替换整条 article", async () => {
  const source = await readFile(new URL("./conversation-view.js", import.meta.url), "utf8");
  // 2026-12-04 改写：原来断言的是字面表达式 `setAttribute?.("aria-busy", options.streaming ? …)`。
  // 行为要求（容器把流式态暴露给 AX 树）没变，但写入改成"值变了才写"——同一帧
  // 反复重写同一属性会让属性选择器与 aria 观察者每帧白跑一次。这里改钉两件事：
  //   ① 判据仍来自 options.streaming；② 写入前确实比对旧值（幂等写）。
  assert.match(source, /const ariaBusy = options\.streaming \? "true" : "false"/);
  assert.match(source, /getAttribute\?\.\("aria-busy"\) !== ariaBusy[\s\S]{0,80}setAttribute\?\.\("aria-busy", ariaBusy\)/);
  assert.match(source, /if \(container\.dataset\.streamPhase !== streamPhase\) container\.dataset\.streamPhase = streamPhase/);
  assert.match(source, /patchMessageBody\(node, replacement/);
  const patched = source.slice(source.indexOf("const patched"), source.indexOf("const uiState = captureUIState(node);"));
  assert.doesNotMatch(patched, /node\.replaceWith/, "可 patch 的稳定消息不得走整条 replaceWith");
});

test("会话整批装载不播放逐行入场，只有后续增量行才动画", async () => {
  const source = await readFile(new URL("./conversation-view.js", import.meta.url), "utf8");
  // 判据已抽成纯函数 shouldAnimateEnter（2026-11-14 换装排除）：整批装载
  // （arrivalCount>2 / repaintBoundary）不入场，只有 1-2 条真到达才动画。
  assert.match(
    source,
    /shouldAnimateEnter\(\{[\s\S]{0,80}repaintBoundary/,
    "会话边界必须进入入场动画判据（整批装载不逐行入场）",
  );
  assert.match(
    source,
    /arrivalCount[\s\S]{0,40}<=\s*2/,
    "只有 1-2 条真到达才播入场（批量装载/换会话不逐行入场）",
  );
  assert.match(
    source,
    /countGenuineArrivals\(/,
    "入场计数必须经 countGenuineArrivals 排除同文换 key 的身份换装行（收编闪屏）",
  );
  assert.match(
    source,
    /if\s*\(buffers\.animateEnter\s*!==\s*false\s*&&[\s\S]{0,80}markEntering\(replacement,\s*"is-entering-row"\)/,
    "历史会话批量行不得停在入场动画的 opacity:0 初始帧",
  );
  assert.match(
    source,
    /item\.meta\?\.kind\s*!==\s*"loading"[\s\S]{0,80}markEntering\(replacement,\s*"is-entering-row"\)/,
    "会话切换骨架必须首帧可见，不能等待入场动画",
  );
});

test("连续工具、Think 与 LLM 收尾只做局部滚动和阻尼落位", async () => {
  const source = await readFile(new URL("./conversation-view.js", import.meta.url), "utf8");
  assert.match(source, /item\.meta\?\.motion === "tool-update"/);
  assert.match(source, /animateToolDomainUpdate\(replacement\)/);
  assert.match(source, /translateY\(10px\)/);
  assert.match(source, /animateThinkingUpdate\(assistant\)/);
  assert.match(source, /previousStreaming && !options\.streaming && !repaintBoundary/);
  assert.match(source, /settleCompletedTurn\(container\)/);
  assert.doesNotMatch(source, /animateSpring\(container, "settle"/, "回合收尾不得推动整个对话容器");
});

test("消息编辑器复用 copyText 通道，并用稳定 operation_id 调一次原子 editFork", async () => {
  const source = await readFile(new URL("./conversation-view.js", import.meta.url), "utf8");
  assert.match(source, /data-edit-message/);
  assert.match(source, /operationID:\s*newEditOperationID\(\)/);
  assert.match(source, /options\.editFork\(\{/);
  assert.match(source, /expected_revision:\s*currentEditor\.expectedRevision/);
  assert.match(source, /options\.copyText\(editor\.original\)/);
  assert.doesNotMatch(source, /navigator\.clipboard/);
  assert.match(source, /编辑内容已保留/);
});

test("app 只调用原子 EditUserMessageAndFork，不在前端拼 Fork + Submit", async () => {
  const source = await readFile(new URL("./app.js", import.meta.url), "utf8");
  assert.match(source, /invoke\("EditUserMessageAndFork", parentID, request\)/);
  assert.doesNotMatch(source, /invoke\("ForkSession",\s*parentID[\s\S]{0,200}invoke\("SubmitToSession"/);
});

test("编辑分叉请求字段使用后端 JSON 契约的 snake_case", async () => {
  const source = await readFile(new URL("./conversation-view.js", import.meta.url), "utf8");
  assert.match(source, /target_event_seq:\s*currentEditor\.eventSeq/);
  assert.match(source, /new_text:\s*text/);
  assert.match(source, /expected_revision:\s*currentEditor\.expectedRevision/);
  assert.match(source, /operation_id:\s*currentEditor\.operationID/);
  const request = source.slice(source.indexOf("options.editFork({"), source.indexOf("});", source.indexOf("options.editFork({")));
  assert.doesNotMatch(request, /targetEventSeq:|expectedRevision:|operationId:/);
});

// ---------------------------------------------------------------------------
// 开始/结束闪屏（2026-11-14 用户报告"这个会话在开始和结束时都会闪一下"）
//
// 两个残留来源：
//  1. 开始：运行时活动带（Thinking…/Loading…）没有 meta.message，旧口径用
//     items.length 计数，把"活动带出现"也算成 1-2 条真到达 → 触发入场淡入；
//  2. 结束：收编时 turn:* 临时行被 message:<id> 换 key，旧实现 replaceWith
//     整行重建（即使不播动画也会重绘一次）。
// 判据分别收敛到 countGenuineArrivals / identitySwapCandidate，渲染层据此
// 只数消息行、并在流式期间不播入场、换装时领养原节点。
// ---------------------------------------------------------------------------

test("活动带/草稿等非消息行不算新到达（开始时不再触发入场淡入）", () => {
  const previous = new Set(["user\u0000在吗"]);
  const arrivals = countGenuineArrivals([
    { key: "turn:turn-1:user", message: { role: "user", content: "在吗" }, html: "<div>user</div>" },
    { key: "chat:activity", html: "<div>Thinking…</div>" }
  ], previous);
  assert.equal(arrivals, 0,
    "同文用户行是换装、活动带不是消息——两条都不该算真到达");
});

// 真实 key 形状（2026-12-10 W3 复现）：渲染行的 key 由 components.js 的
// `message:${message.id}` 产出，因此临时行的 key 不是裸 `turn:*`，而是
// `message:turn:<turnID>:user|assistant`；乐观提交行是 `message:client:<clientMsgID>`。
// 旧用例喂的是**不带 message: 前缀**的合成 key，所以这个判据在真实 key 上
// 永不命中（实测 turn key = message:turn:t1:user → adopt = ""），每次发送都把
// 三条用户行整行重建三次。这里改用真实 key 钉住同一判据。
const REAL_PROVISIONAL_USER = "message:turn:turn-1:user";
const REAL_PROVISIONAL_ASSISTANT = "message:turn:turn-1:assistant";
const REAL_PROVISIONAL_CLIENT = "message:client:client-1";

test("identitySwapCandidate：真实 key（message:turn:* / message:client:*）同文换 key 领养原节点", () => {
  const previousItems = new Map([
    [REAL_PROVISIONAL_USER, { role: "user", text: "帮我看日志" }],
    [REAL_PROVISIONAL_ASSISTANT, { role: "assistant", text: "先说结论" }]
  ]);
  const user = identitySwapCandidate(
    { key: "message:message-2", message: { role: "user", content: "帮我看日志" } },
    new Set([REAL_PROVISIONAL_USER]),
    previousItems
  );
  assert.equal(user, REAL_PROVISIONAL_USER, "真实临时行 key 必须被领养，结束时不整行重建");

  const assistant = identitySwapCandidate(
    { key: "message:message-3", message: { role: "assistant", content: "先说结论：没问题" } },
    new Set([REAL_PROVISIONAL_ASSISTANT]),
    previousItems
  );
  assert.equal(assistant, REAL_PROVISIONAL_ASSISTANT, "assistant 最终正文补尾时仍领养原节点");

  const rename = identitySwapCandidate(
    { key: "message:message-4", message: { role: "user", content: "另一句话" } },
    new Set([REAL_PROVISIONAL_USER]),
    previousItems
  );
  assert.equal(rename, "", "正文不同不得冒认");

  const ambiguous = identitySwapCandidate(
    { key: "message:message-5", message: { role: "user", content: "同一句" } },
    new Set(["message:turn:a:user", "message:turn:b:user"]),
    new Map([
      ["message:turn:a:user", { role: "user", text: "同一句" }],
      ["message:turn:b:user", { role: "user", text: "同一句" }]
    ])
  );
  assert.equal(ambiguous, "", "同文多行无法确定身份时必须放弃领养");
});

test("identitySwapCandidate：乐观提交行（message:client:*）被权威用户行领养", () => {
  const previousItems = new Map([
    [REAL_PROVISIONAL_CLIENT, { role: "user", text: "发一条新消息" }]
  ]);
  const adopted = identitySwapCandidate(
    { key: "message:message-9", message: { role: "user", content: "发一条新消息" } },
    new Set([REAL_PROVISIONAL_CLIENT]),
    previousItems
  );
  assert.equal(adopted, REAL_PROVISIONAL_CLIENT,
    "乐观提交行与权威行同文时是同一事实换身份，必须领养而不是重建");
  // 权威行（已是 message:<id>）不得被当成临时行互相领养。
  const authorityAsPrevious = new Map([
    ["message:message-1", { role: "user", text: "旧消息" }]
  ]);
  assert.equal(identitySwapCandidate(
    { key: "message:message-2", message: { role: "user", content: "旧消息" } },
    new Set(["message:message-1"]),
    authorityAsPrevious
  ), "", "两条持久行不是身份换装，不得互相领养");
});

test("流式期间不播入场动画（开始/结束都不闪）", async () => {
  const source = await readFile(new URL("./conversation-view.js", import.meta.url), "utf8");
  assert.match(
    source,
    /animateEnter\s*!==\s*false[\s\S]{0,120}!streaming[\s\S]{0,60}markEntering\(replacement,\s*"is-entering-row"\)/,
    "markEntering 必须被 !streaming 守住——回合开始的新行是增量追加，不是页面切入"
  );
  assert.match(source, /identitySwapCandidate\(/, "渲染层必须接身份领养判据");
  assert.match(source, /adopted\.dataset\.conversationKey\s*=\s*String\(item\.key\)/,
    "领养后必须把原节点改挂到持久 key 上，而不是 replaceWith");
});

test("computeConversationWindow 精确计算窗口范围并消除重复与陈旧 hasMoreHistory", () => {
  const win = computeConversationWindow(
    {
      historyOffset: 0,
      totalMessages: 2,
      windowSize: 50,
      hasMoreHistory: true
    },
    {
      items: [
        { key: "message:m1", message: { role: "user", content: "1" } },
        { key: "message:m1", message: { role: "user", content: "1" } },
        { key: "message:m2", message: { role: "assistant", content: "2" } },
        { key: "turn:t1:user", message: { role: "user", content: "draft" } }
      ]
    }
  );
  assert.deepEqual(win, {
    start: 0,
    end: 2,
    total: 2,
    loaded: 2,
    loadedCount: 2,
    remaining: 0,
    trailing: 0,
    windowSize: 50,
    hasMore: false,
    atTail: true
  });

  const paged = computeConversationWindow(
    {
      historyOffset: 10,
      totalMessages: 30,
      windowSize: 10,
      hasMoreHistory: false
    },
    {
      items: Array.from({ length: 10 }, (_, i) => ({
        key: `message:m${10 + i}`,
        message: { role: "user", content: String(i) }
      }))
    }
  );
  assert.equal(paged.start, 10);
  assert.equal(paged.end, 20);
  assert.equal(paged.remaining, 10);
  assert.equal(paged.trailing, 10);
  assert.equal(paged.hasMore, true);
  assert.equal(paged.atTail, false);
});

test("incrementalHistoryLimit 在剩余历史不足一步时按 remaining 截断避免越界", () => {
  assert.equal(incrementalHistoryLimit({ windowSize: 200, visible: 200, remaining: 12 }), 12);
  assert.equal(incrementalHistoryLimit({ windowSize: 200, visible: 200, remaining: 100 }), 50);
});

test("restoreScroll 支持 scrollMode: preserve 通过锚点保持位置不跳尾", async () => {
  const source = await readFile(new URL("./conversation-view.js", import.meta.url), "utf8");
  const body = source.slice(source.indexOf("function restoreScroll("), source.indexOf("function settleConversationTailAtSessionBoundary"));
  assert.match(body, /if\s*\(mode\s*===\s*"preserve"\)\s*\{\s*restoreScrollAnchor\(container,\s*anchor\);\s*return;\s*\}/);
});

test("computeConversationWindow 仅统计对话消息：153 次工具调用不扭曲窗口计数", () => {
  const toolMessages = Array.from({ length: 153 }, (_, index) => ({
    id: `tool-${index + 1}`,
    role: index % 2 === 0 ? "tool" : "tool_result",
    content: index % 2 === 0 ? "" : `out-${index + 1}`,
    tool: { id: `call-${index + 1}`, name: "bash", status: "success" }
  }));
  const messages = [
    { id: "m-1", role: "user", content: "开始" },
    ...toolMessages,
    { id: "m-2", role: "assistant", content: "结束" }
  ];
  const model = renderConversationModel(messages);
  const win = computeConversationWindow(
    {
      historyOffset: 0,
      totalMessages: 2,
      windowSize: 50,
      hasMoreHistory: false,
      conversationCount: messages.length
    },
    model
  );
  assert.equal(win.loaded, 2);
  assert.equal(win.loadedCount, 2);
  assert.equal(win.total, 2);
  assert.equal(win.start, 0);
  assert.equal(win.end, 2);
  assert.equal(win.hasMore, false);

  // 即使只有 153 次工具调用、0 条对话消息，loaded 也必须是 0，不能回退成 conversationCount=153。
  const toolsOnlyModel = renderConversationModel(toolMessages);
  const toolsOnlyWin = computeConversationWindow(
    {
      historyOffset: 0,
      totalMessages: 0,
      windowSize: 50,
      conversationCount: toolMessages.length
    },
    toolsOnlyModel
  );
  assert.equal(toolsOnlyWin.loaded, 0);
  assert.equal(toolsOnlyWin.total, 0);

  // 直接传入 raw items 时也排除 tool / tool_result / 纯 tool_call 行。
  const rawWin = computeConversationWindow(
    { historyOffset: 0, totalMessages: 2, windowSize: 50 },
    {
      items: [
        { key: "message:m1", message: { role: "user", content: "hi" } },
        ...toolMessages.map((m, i) => ({ key: `message:t${i}`, message: m })),
        { key: "message:tc", message: { role: "assistant", content: "", tool_calls: [{ id: "tc-1" }] } },
        { key: "message:m2", message: { role: "assistant", content: "done" } }
      ]
    }
  );
  assert.equal(rawWin.loaded, 2);
});

test("createConversationView 本地展开工具域滑动窗口并在重绘间保留限额且不触发后端 RPC", () => {
  const listeners = new Map();
  const makeNode = (tag = "div") => {
    const node = {
      tagName: tag.toUpperCase(),
      dataset: {},
      style: {},
      children: [],
      attributes: [],
      className: "",
      classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } },
      innerHTML: "",
      textContent: "",
      scrollTop: 0,
      scrollHeight: 0,
      clientHeight: 200,
      content: null,
      get firstElementChild() { return this.children[0] || null; },
      get nextElementSibling() { return null; },
      setAttribute(name, value) {
        if (name.startsWith("data-")) {
          const key = name.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
          this.dataset[key] = String(value);
        }
      },
      prepend(child) { this.children.unshift(child); },
      append(...kids) { this.children.push(...kids); },
      appendChild(child) { this.children.push(child); },
      replaceChildren(...kids) { this.children = [...kids]; },
      replaceWith() {},
      remove() {},
      insertBefore(child, ref) {
        const idx = ref ? this.children.indexOf(ref) : -1;
        if (idx >= 0) this.children.splice(idx, 0, child);
        else this.children.push(child);
      },
      querySelector() { return null; },
      querySelectorAll() { return []; },
      closest() { return null; },
      getBoundingClientRect() { return { top: 0, bottom: 0, height: 0 }; },
      addEventListener(type, fn) { listeners.set(type, fn); }
    };
    if (tag === "template") {
      node.content = { firstElementChild: makeNode("div") };
    }
    return node;
  };
  const prevDocument = globalThis.document;
  globalThis.document = {
    createElement: tag => makeNode(tag)
  };
  try {
    let rpcCalls = 0;
    const container = makeNode("div");
    container.dataset.sessionId = "s-domain";
    const view = createConversationView(container, {
      loadMore: () => { rpcCalls += 1; },
      loadResultRef: () => { rpcCalls += 1; }
    });
    const messages = [
      { id: "m-1", role: "user", content: "跑 153 次" },
      ...Array.from({ length: 153 }, (_, index) => ({
        id: `tool-${index + 1}`,
        role: "tool",
        tool: { id: `call-${index + 1}`, name: "bash", status: "success", result: `r${index + 1}` }
      }))
    ];
    const domainKey = "tools:tool:call-1";
    view.render(renderConversationModel(messages), { conversationCount: messages.length });
    assert.equal(view.domainLimit(domainKey), TOOL_DOMAIN_WINDOW_SIZE);

    const click = listeners.get("click");
    click({
      preventDefault() {},
      target: { closest: sel => sel === "[data-tool-domain-more]" ? { dataset: { toolDomainMore: domainKey } } : null }
    });
    assert.equal(view.domainLimit(domainKey), TOOL_DOMAIN_WINDOW_SIZE + TOOL_DOMAIN_EXPAND_STEP);
    assert.equal(rpcCalls, 0, "点击加载更早工具调用绝不触发后端 RPC");

    // 同一会话重绘后，限额仍然保留。
    view.render(renderConversationModel(messages), { conversationCount: messages.length });
    assert.equal(view.domainLimit(domainKey), TOOL_DOMAIN_WINDOW_SIZE + TOOL_DOMAIN_EXPAND_STEP);

    click({
      preventDefault() {},
      target: { closest: sel => sel === "[data-tool-domain-all]" ? { dataset: { toolDomainAll: domainKey } } : null }
    });
    assert.equal(view.domainLimit(domainKey), Infinity);
    assert.equal(rpcCalls, 0);
  } finally {
    globalThis.document = prevDocument;
  }
});


// ── 队列提交后的对话区 pending 用户行：权威行领养时不得残留 pending 标识 ─────
// 背景（2026-12-17 U7）：队列整批提交在回执确认后以 pending 用户行形式留在对话区，
// 权威用户行到达后经身份换装领养同一节点。领养只 patch body/actions，若 pending
// 标识在 body 之外就会残留到权威行上——所以领养守卫必须比较标识的存在性与内容。
test("canAdoptMessageRow 拒绝 pending 标识变化：权威行领养后标识必须消失", () => {
  const marker = { outerHTML: '<span class="queued-message-flag" data-pending-queue="true">排队中</span>' };
  const stub = pending => ({
    querySelector(selector) {
      if (selector === ".message-body") return { tagName: "DIV" };
      if (selector === ".message-documents" || selector === ".message-images") return null;
      if (selector === '[data-pending-queue="true"]') return pending;
      return null;
    }
  });
  assert.equal(canAdoptMessageRow(stub(marker), stub(null)), false, "pending 标识消失必须整行换代");
  assert.equal(canAdoptMessageRow(stub(null), stub(marker)), false);
  assert.equal(canAdoptMessageRow(stub(null), stub(null)), true, "两边都没有 pending 标识时照常领养");
  assert.equal(canAdoptMessageRow(stub(marker), stub(marker)), true);
});
