import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import {
  activeInputIndex,
  inputAtOffset,
  inputDashWindow,
  inputDashes,
  inWindowInput,
  isUserWheelKind,
  linkInputRows,
  locateInput,
  normalizeDomUserRows,
  normalizeInputIndex,
  planInputLocate,
  scrollTopForFraction,
  wheelWaveStrength,
  wheelInputSource,
  tickBaseScale,
  wheelSignature,
  WHEEL_STEP,
  WHEEL_WINDOW
} from "./conversation-wheel.js";

// indexItems 构造后端 SessionInputIndex 载荷（只含用户输入刻度）。
function indexItems(rounds, options = {}) {
  return {
    session_id: "session-a",
    total: options.total ?? 40,
    input_count: rounds.length,
    window: {
      offset: options.windowOffset ?? 0,
      count: options.windowCount ?? 0,
      total: options.total ?? 40,
      has_more: Boolean(options.windowOffset),
      window_size: options.windowSize ?? 10
    },
    items: rounds.map((round, position) => ({
      round,
      message_id: `m${round}`,
      offset: options.offsets ? options.offsets[position] : round * 2,
      round_id: round,
      seq: round * 3,
      created_at: "2026-09-11T10:00:00Z",
      summary: `问题 ${round}`,
      reply_summary: `回答 ${round}`,
      chars: 40,
      loaded: false
    }))
  };
}

// domRow 构造一行 DOM 测量结果（kind = components.js 的 data-wheel-kind）。
function domRow(key, kind, offsetTop, height = 100, label = "") {
  return { key, kind, offsetTop, height, label };
}

test("wheel index: only user inputs are recognized (multi-kind dashes are gone)", () => {
  assert.equal(isUserWheelKind("user"), true);
  assert.equal(isUserWheelKind(" USER "), true);
  // 助手步骤 / 思考 / 工具 / 系统行都不再是刻度类别。
  assert.equal(isUserWheelKind("agent"), false);
  assert.equal(isUserWheelKind("think"), false);
  assert.equal(isUserWheelKind("tools"), false);
  assert.equal(isUserWheelKind("system"), false);
  assert.equal(isUserWheelKind(""), false);
  assert.equal(isUserWheelKind(undefined), false);

  const rows = normalizeDomUserRows([
    domRow("message:m1", "user", 0),
    domRow("roll:1", "tools", 100),
    domRow("message:m2", "agent", 400),
    domRow("message:m3", "think", 700),
    domRow("chat:activity", "system", 900)
  ]);
  assert.deepEqual(rows.map(row => row.key), ["message:m1"]);
});

test("wheel index: a window with no user row renders nothing (no assistant fallback)", () => {
  // 长会话翻到中段：窗口里全是思考/工具/助手步骤，没有任何 user 轮。
  const rows = [
    domRow("roll:9", "tools", 0),
    domRow("message:30", "think", 200),
    domRow("message:31", "agent", 400)
  ];
  const result = inputDashes([], rows, { scrollHeight: 1000, trackHeight: 400 });
  assert.equal(result.empty, true);
  assert.deepEqual(result.rounds, []);
});

test("wheel index: the full index yields one dash per user input, early rounds included", () => {
  const payload = indexItems([1, 2, 3, 4, 5], { windowOffset: 6, windowCount: 4, total: 12, windowSize: 4, offsets: [0, 2, 4, 6, 8] });
  const { items, window } = normalizeInputIndex(payload);
  assert.equal(items.length, 5);
  assert.equal(window.windowSize, 4);
  // 只有第 4/5 条落在已加载窗口里（窗口 = 偏移 [6,10)）。
  assert.deepEqual(items.map(item => inWindowInput(item, window)), [false, false, false, true, true]);

  const result = inputDashes(items, [domRow("message:m4", "user", 100), domRow("message:m5", "user", 900)], {
    scrollHeight: 1000, trackHeight: 500, window
  });
  assert.equal(result.empty, false);
  assert.equal(result.rounds.length, 5);
  assert.equal(result.loaded, 2);
  assert.equal(result.rounds[3].loaded, true);
  assert.equal(result.rounds[3].key, "message:m4");
  assert.equal(result.rounds[3].replySummary, "回答 4");
  // 位置与真实几何无关：第 i 条恒在 i * WHEEL_STEP，已加载与否一律等距。
  assert.equal(result.step, WHEEL_STEP);
  assert.deepEqual(result.rounds.map(round => round.top), [0, 1, 2, 3, 4].map(index => index * WHEEL_STEP));
  // 刻度尺总高 = (n-1) * STEP；轨道内容高再多一条刻线（最后一条刻线自己也有厚度）。
  assert.equal(result.span, (result.rounds.length - 1) * WHEEL_STEP);
  assert.equal(result.contentHeight, result.span + result.dashHeight);
  // 真实几何没有丢：它留在 anchorTop（内容坐标）上，供"读到第几条"判定。
  assert.equal(result.rounds[3].anchorTop, 100);
  assert.equal(result.rounds[4].anchorTop, 900);
  // 未加载的早期轮次同样成刻度（不再因为没测量到几何就没有位置）。
  assert.deepEqual(result.rounds.slice(0, 3).map(round => round.loaded), [false, false, false]);
  for (let index = 1; index < result.rounds.length; index += 1) {
    assert.equal(result.rounds[index].top - result.rounds[index - 1].top, WHEEL_STEP, `dash ${index} not evenly spaced`);
  }
});

test("wheel index: dashes in a window without any loaded user input use deterministic interpolation", () => {
  const { items, window } = normalizeInputIndex(indexItems([1, 2, 3], { windowOffset: 12, windowCount: 4, total: 16, windowSize: 4 }));
  const rows = [domRow("message:x9", "agent", 0, 300), domRow("roll:9", "tools", 300, 700)];
  const first = inputDashes(items, rows, { scrollHeight: 1000, trackHeight: 400, window });
  const second = inputDashes(items, rows, { scrollHeight: 1000, trackHeight: 400, window });
  assert.equal(first.rounds.length, 3);
  assert.equal(first.loaded, 0);
  // 没有任何已加载锚点：在 (0, 0) → (N+1, 1) 之间等距插值（0.25 / 0.5 / 0.75）。
  assert.deepEqual(first.rounds.map(round => round.progress), [0.25, 0.5, 0.75]);
  assert.deepEqual(first, second, "same inputs must give the same layout");
});

test("wheel index: a stale loaded flag cannot move a dash that the window offsets exclude", () => {
  const payload = indexItems([1, 2, 3], { windowOffset: 10, windowCount: 4, total: 20, windowSize: 4, offsets: [0, 2, 12] });
  payload.items[0].loaded = true; // 后端逐项标志过期：窗口偏移区间才是准的
  const { items, window } = normalizeInputIndex(payload);
  assert.equal(inWindowInput(items[0], window), false);
  assert.equal(inWindowInput(items[2], window), true);
  // 没有窗口信息时退回逐项标志。
  assert.equal(inWindowInput(items[0], null), true);
});

test("wheel index: linking prefers message id, then falls back to ordered pairing", () => {
  const { items, window } = normalizeInputIndex(indexItems([1, 2, 3], { windowOffset: 0, windowCount: 3, total: 3, windowSize: 3, offsets: [0, 1, 2] }));
  const rows = normalizeDomUserRows([
    domRow("message:m1", "user", 0),
    domRow("message:8", "user", 300),
    domRow("message:9", "user", 600)
  ]);
  const links = linkInputRows(items, rows, window);
  // 第 1 条按 message_id 精确命中；剩余两条按顺序补配（旧数据 key 是窗口序号）。
  assert.equal(links.get(1).key, "message:m1");
  assert.equal(links.get(2).key, "message:8");
  assert.equal(links.get(3).key, "message:9");

  // 剩余条目数与剩余行数不等时不做位置配对：宁可不标（点击时回读），也不错位。
  const partial = linkInputRows(items, normalizeDomUserRows([domRow("message:8", "user", 0)]), window);
  assert.equal(partial.size, 0);
});

test("wheel index: fixed step makes short and long rounds equidistant and never overlaps", () => {
  const rounds = indexItems(Array.from({ length: 20 }, (_, index) => index + 1), { total: 40 }).items;
  const { rounds: dashes, step, span, contentHeight } = inputDashes(normalizeInputIndex({ items: rounds }).items, [], {
    scrollHeight: 10000, trackHeight: 300
  });
  assert.equal(dashes.length, 20);
  assert.equal(step, WHEEL_STEP);
  // 第 i 条 = i * STEP：间距恒等（旧实现按 offsetTop 比例布点，间距不等）。
  for (const [index, dash] of dashes.entries()) assert.equal(dash.top, index * WHEEL_STEP, `dash ${index} off the step`);
  assert.equal(span, (dashes.length - 1) * WHEEL_STEP);
  assert.equal(contentHeight, span + dashes[0].height);
});

test("wheel index: a crowded rail scrolls its window instead of compressing the gap", () => {
  const payload = normalizeInputIndex({
    items: Array.from({ length: 60 }, (_, index) => ({ round: index + 1, offset: index, summary: `q${index}` }))
  });
  const { rounds, span, contentHeight } = inputDashes(payload.items, [], { scrollHeight: 6000, trackHeight: 200 });
  assert.equal(rounds.length, 60);
  for (const [index, round] of rounds.entries()) assert.equal(round.top, index * WHEEL_STEP);
  // 60 条刻度放不进 200px 的窗口：内容比窗口高，轨道内部滚动（等价于滑动窗口），
  // 不再把间距压小挤在窗口里。
  assert.equal(span, 59 * WHEEL_STEP);
  assert.equal(contentHeight, span + rounds[0].height);
  assert.ok(contentHeight > 200, "刻度尺总高必须能超过窗口高度（窗口才需要滚）");
});

test("wheel window: at most 12 visible ticks, folded with ellipsis markers", () => {
  const rounds = Array.from({ length: 30 }, (_, index) => ({
    round: index + 1, top: index * WHEEL_STEP, height: 2, loaded: true, summary: `q${index}`
  }));
  // R7/D6：可见刻度最多 12 条；超出部分折叠成上/下省略标记。
  assert.equal(WHEEL_WINDOW, 12);
  const head = inputDashWindow(rounds, 0);
  assert.equal(head.items.length, 12);
  assert.equal(head.start, 0);
  assert.equal(head.moreAbove, false);
  assert.equal(head.moreBelow, true);
  // 窗口内从 0 重新等距排布：尺子只画当前这 12 格。
  assert.deepEqual(head.items.map(item => item.top), Array.from({ length: 12 }, (_, index) => index * WHEEL_STEP));
  assert.equal(head.contentHeight, 11 * WHEEL_STEP + 2);

  const middle = inputDashWindow(rounds, 15);
  assert.equal(middle.items.length, 12);
  assert.equal(middle.start, 9);
  assert.equal(middle.moreAbove, true);
  assert.equal(middle.moreBelow, true);
  assert.equal(middle.items[0].round, 10);
  assert.equal(middle.items[6].round, 16, "当前刻度保持在窗口中部");

  const tail = inputDashWindow(rounds, 29);
  assert.equal(tail.items.length, 12);
  assert.equal(tail.items[tail.items.length - 1].round, 30);
  assert.equal(tail.moreAbove, true);
  assert.equal(tail.moreBelow, false);
  assert.equal(tail.start, 18);

  // 不足 12 条：全量显示、无折叠标记。
  const small = inputDashWindow(rounds.slice(0, 5), 2);
  assert.equal(small.items.length, 5);
  assert.equal(small.moreAbove, false);
  assert.equal(small.moreBelow, false);
  // 空表 / 非法 active 不抛错。
  assert.deepEqual(inputDashWindow([], -1).items, []);
  assert.equal(inputDashWindow(rounds, -1).items.length, 12);
  assert.equal(inputDashWindow(rounds, 999).start, 18);
});

test("wheel window: the rail renderer consumes the 12-tick projection", async () => {
  const src = await readFile(new URL("./conversation-wheel.js", import.meta.url), "utf8");
  // 反孤立门禁：投影只有被 renderRounds 真正消费才算实现。
  assert.match(src, /inputDashWindow\(nextRounds, active, WHEEL_WINDOW\)/);
  assert.match(src, /className = "wheel-more"/);
  assert.match(src, /moreAbove\.hidden = !view\.moreAbove/);
  assert.match(src, /moreBelow\.hidden = !view\.moreBelow/);
});

test("wheel index: empty geometry or an empty index hides the rail", () => {
  assert.equal(inputDashes([], [], { scrollHeight: 100, trackHeight: 100 }).empty, true);
  assert.equal(inputDashes([{ round: 1, offset: 0 }], [], { scrollHeight: 0, trackHeight: 100 }).empty, true);
  assert.equal(inputDashes([{ round: 1, offset: 0 }], [], { scrollHeight: 100, trackHeight: 0 }).empty, true);
  const empty = inputDashes([], [], { scrollHeight: 100, trackHeight: 100 });
  assert.equal(empty.rounds.length, 0);
  assert.equal(empty.empty, true);
});

test("wheel index: hover hit-tests the dash then the nearest one", () => {
  const { items } = normalizeInputIndex(indexItems([1, 2], { offsets: [0, 2] }));
  const { rounds } = inputDashes(items, [domRow("message:m1", "user", 0), domRow("message:m2", "user", 1000)], {
    scrollHeight: 2000, trackHeight: 400
  });
  assert.equal(inputAtOffset(rounds, rounds[0].top).round, 1);
  assert.equal(inputAtOffset(rounds, rounds[0].top + rounds[0].height).round, 1);
  // 紧贴刻度下方的空白仍算第一条（2px 的线要点击得中）。
  assert.equal(inputAtOffset(rounds, rounds[0].top + rounds[0].height + 1).round, 1);
  assert.equal(inputAtOffset(rounds, rounds[1].top + 30).round, 2);
  assert.equal(inputAtOffset([], 10), null);
});

test("wheel index: active dash follows the reading position", () => {
  const { items } = normalizeInputIndex(indexItems([1, 2, 3], { offsets: [0, 1, 2] }));
  const { rounds } = inputDashes(items, [
    domRow("message:m1", "user", 0), domRow("message:m2", "user", 1000), domRow("message:m3", "user", 2000)
  ], { scrollHeight: 3000, trackHeight: 400 });
  assert.equal(activeInputIndex(rounds, { scrollTop: 0, clientHeight: 500 }), 0);
  // 参考线 = scrollTop + 40% 视口：800 + 200 = 1000 才越过第二条输入。
  assert.equal(activeInputIndex(rounds, { scrollTop: 799, clientHeight: 500 }), 0);
  assert.equal(activeInputIndex(rounds, { scrollTop: 800, clientHeight: 500 }), 1);
  assert.equal(activeInputIndex(rounds, { scrollTop: 1800, clientHeight: 500 }), 2);
  assert.equal(activeInputIndex([], { scrollTop: 0, clientHeight: 500 }), -1);
});

test("wheel index: locate decision picks scroll inside the window, read-back outside", () => {
  const { items } = normalizeInputIndex(indexItems([1, 2, 3], { windowOffset: 40, windowCount: 10, total: 60, windowSize: 10, offsets: [1, 21, 45] }));
  const { rounds } = inputDashes(items, [domRow("message:m3", "user", 100)], { scrollHeight: 1000, trackHeight: 400 });
  // 第 3 条在窗口里 → 直接滚动。
  const inside = planInputLocate(rounds, 3, { windowOffset: 40, windowSize: 10 });
  assert.equal(inside.action, "scroll");
  assert.equal(inside.key, "message:m3");
  // 第 2 条在窗口外（偏移 21，窗口从 40 开始）→ 回读 ceil((40-21)/10) = 2 页。
  const outside = planInputLocate(rounds, 2, { windowOffset: 40, windowSize: 10 });
  assert.equal(outside.action, "read-back");
  assert.equal(outside.pages, 2);
  assert.equal(outside.messageID, "m2");
  assert.equal(outside.offset, 21);
  // 第 1 条同样在窗口外，且页数被上限截断。
  assert.equal(planInputLocate(rounds, 1, { windowOffset: 40, windowSize: 10 }).pages, 4);
  assert.equal(planInputLocate(rounds, 1, { windowOffset: 40, windowSize: 10, maxPages: 3 }).pages, 3);
  // 没有窗口信息 → 至少回读一页（而不是干脆不定位）。
  assert.equal(planInputLocate(rounds, 1, {}).pages, 1);
  assert.equal(planInputLocate(rounds, 99, {}).action, "missing");
});

test("wheel index: locate runs the read-back loop then scrolls and highlights", async () => {
  const timeline = [];
  const classes = new Set();
  const node = {
    classList: {
      add: value => classes.add(value),
      remove: value => classes.delete(value)
    },
    scrollIntoView: options => timeline.push(options)
  };
  const decision = { action: "read-back", round: 2, index: 1, key: "", messageID: "m2", offset: 21, pages: 2 };
  let pages = 0;
  let available = null;
  const ok = await locateInput(decision, {
    findNode: () => available,
    loadPage: () => { pages += 1; available = pages >= 2 ? node : null; return true; },
    schedule: () => {},
    scrollTo: (target, behavior) => timeline.push(`${behavior}:${target === node}`)
  });
  assert.equal(ok, true);
  assert.equal(pages, 2);
  assert.deepEqual(timeline, ["smooth:true"]);
  assert.equal(classes.has("is-wheel-target"), true);

  // DOM 里已经有目标：不回读，直接滚动。
  let directPages = 0;
  const direct = await locateInput({ action: "scroll", round: 1, messageID: "m1", pages: 0 }, {
    findNode: () => node,
    loadPage: () => { directPages += 1; return true; },
    schedule: () => {}
  });
  assert.equal(direct, true);
  assert.equal(directPages, 0);

  // 没有回读通道 / 页数用尽：返回 false（视图不动），不抛错。
  const blocked = await locateInput({ action: "read-back", round: 1, pages: 3 }, { findNode: () => null });
  assert.equal(blocked, false);
  let exhausted = 0;
  const gone = await locateInput({ action: "read-back", round: 1, pages: 5 }, {
    findNode: () => null,
    loadPage: () => { exhausted += 1; return false; },
    schedule: () => {}
  });
  assert.equal(gone, false);
  assert.equal(exhausted, 1);
  assert.equal(await locateInput({ action: "missing", round: 9 }, { findNode: () => node }), false);
});

test("wheel index: rail fractions map onto the scroll range", () => {
  const box = { scrollHeight: 1000, clientHeight: 200 };
  assert.equal(scrollTopForFraction(0, box), 0);
  assert.equal(scrollTopForFraction(0.5, box), 400);
  assert.equal(scrollTopForFraction(1, box), 800);
  assert.equal(scrollTopForFraction(2, box), 800);
  assert.equal(scrollTopForFraction(-1, box), 0);
  assert.equal(scrollTopForFraction(0.5, { scrollHeight: 100, clientHeight: 100 }), 0);
});

test("wheel index: signature changes only when the dash geometry changes", () => {
  const base = [
    { round: 1, top: 0, loaded: true, summary: "第一问", replySummary: "第一答" },
    { round: 2, top: 120, loaded: false, summary: "第二问", replySummary: "" }
  ];
  assert.equal(wheelSignature(base), wheelSignature([...base.map(round => ({ ...round }))]));
  assert.notEqual(wheelSignature(base), wheelSignature([base[0], { ...base[1], top: 130 }]));
  assert.notEqual(wheelSignature(base), wheelSignature([base[0], { ...base[1], loaded: true }]));
  assert.notEqual(wheelSignature(base), wheelSignature([base[0], { ...base[1], summary: "改了摘要" }]));
  assert.notEqual(wheelSignature(base), wheelSignature([{ ...base[0], replySummary: "换了回答" }, base[1]]));
  assert.notEqual(wheelSignature(base), wheelSignature([base[0]]));
  assert.equal(wheelSignature(undefined), "");
});

test("wheel index: payload normalization tolerates the bridge JSON shape", () => {
  const { items, window } = normalizeInputIndex({
    session_id: "s", total: 9, input_count: 2, window: { offset: 3, count: 3, total: 9, has_more: true, window_size: 6 },
    items: [
      {
        round: 2, message_id: null, offset: "5",
        summary: " 多   空白\n摘要 ", reply_summary: " 最后   回答\n开头 ", reply_chars: 9,
        chars: 12, loaded: 1
      },
      { round: 1, message_id: "m1", offset: 2, summary: "第一问", loaded: false },
      null
    ]
  });
  assert.equal(items.length, 2);
  assert.deepEqual(items.map(item => item.round), [1, 2]);
  assert.equal(items[1].messageID, "");
  assert.equal(items[1].offset, 5);
  assert.equal(items[1].summary, "多 空白 摘要");
  assert.equal(items[1].replySummary, "最后 回答 开头");
  assert.equal(items[1].replyChars, 9);
  assert.equal(items[1].loaded, true);
  assert.equal(window.hasMore, true);
  assert.equal(window.windowSize, 6);
  assert.deepEqual(normalizeInputIndex(null), { items: [], window: null });
});

test("wheel index: pointer wave peaks under the cursor and fades to zero", () => {
  assert.equal(wheelWaveStrength(0, 80), 1);
  assert.equal(wheelWaveStrength(40, 80), 0.5);
  assert.equal(wheelWaveStrength(80, 80), 0);
  assert.equal(wheelWaveStrength(120, 80), 0);
  assert.equal(wheelWaveStrength(-40, 80), 0.5);
  assert.equal(wheelWaveStrength(10, 0), 0);
});

test("wheel guide: rest is equal-length dashes, the wave comes from the pointer", () => {
  // 静止基线必须**平**：过去按余弦起伏算出 0.55..1，静止就摆出一条假波浪，
  // 那是画死的装饰而不是动效。现在基线恒为 1，长度变化只能来自 paintWave
  // 依据指针距离写入的悬停波。
  const lengths = Array.from({ length: 7 }, (_, i) => tickBaseScale(i, 20));
  assert.deepEqual(new Set(lengths), new Set([1]), `静止必须等长，实际 ${[...new Set(lengths)]}`);
  // 条数多少不再影响基线（旧的 taper 压柱子逻辑一并退场）。
  assert.equal(tickBaseScale(0, 3), 1);
  assert.equal(tickBaseScale(0, 20), 1);
  // 边界：乱序/非数字入参也不改变静止长度。
  for (const [i, total] of [[-3, 20], [0, 0], [Number.NaN, Number.NaN], [99, 1]]) {
    assert.equal(tickBaseScale(i, total), 1);
  }
  // 波浪的唯一来源是指针距离：正下方最强，到影响半径处归零。
  assert.equal(wheelWaveStrength(0, 80), 1);
  assert.equal(wheelWaveStrength(80, 80), 0);
});

test("wheel guide: question and final LLM summary have distinct contrast layers", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(css, /\.wheel-tip-question\s*\{[^}]*color:\s*var\(--text\)/s);
  assert.match(css, /\.wheel-tip-reply\s*\{[^}]*color:\s*var\(--muted\)/s);
  assert.match(css, /\.wheel-dash\s*\{[^}]*background:\s*var\(--text\)/s);
  // 静止基线 × 悬停波：两者相乘，静止也有起伏，悬停在其上叠加。
  // One-layer scale: the resting length and the hover wave are both folded into
  // --wheel-scale by JS, so CSS performs a single multiplication.
  // scaleX(calc(var(--a) * var(--b))) is forbidden: nested var multiplication
  // resolves to scaleX(0) in some WebViews, collapsing every tick to zero width.
  assert.match(css, /\.wheel-dash\s*\{[^}]*transform:\s*translateX\(var\(--wheel-wave-shift[^}]*scaleX\(var\(--wheel-scale/s);
  assert.doesNotMatch(css, /scaleX\(calc\(/);
  const wheelJS = await readFile(new URL("./conversation-wheel.js", import.meta.url), "utf8");
  assert.match(wheelJS, /setProperty\("--wheel-scale"/);
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*?\.wheel-dash\s*\{[^}]*transform:\s*none/s);
  // 基线竖线已删除：导轨只由刻度构成。
  assert.doesNotMatch(css, /\.conversation-wheel::before/);
});

test("wheel index: 后端索引为空时必须退回 DOM 用户行，而不是关掉回退", () => {
  const dom = [{ round: 1, messageID: "m1", summary: "a" }, { round: 2, messageID: "m2", summary: "b" }];
  // 事故口径：indexReady=true 但索引返回 0 条 → 过去走索引分支 = 刻度表恒空。
  const empty = wheelInputSource({ items: [], window: { offset: 0, count: 0 } }, dom);
  assert.equal(empty.source, "dom");
  assert.equal(empty.inputs.length, 2);
  assert.equal(empty.window, null);
  // 索引有条目 → 用索引（它覆盖未加载的早期轮次）。
  const indexed = wheelInputSource({ items: [{ round: 1, messageID: "m1" }], window: { offset: 0, count: 5 } }, dom);
  assert.equal(indexed.source, "index");
  assert.equal(indexed.inputs.length, 1);
  assert.deepEqual(indexed.window, { offset: 0, count: 5 });
  // 索引面没装配（null）→ 退回 DOM。
  assert.equal(wheelInputSource(null, dom).source, "dom");
  assert.equal(wheelInputSource(undefined, []).inputs.length, 0);
});

test("wheel guide: the rail host is anchored to the workspace's left edge", async () => {
  const src = await readFile(new URL("./conversation-wheel.js", import.meta.url), "utf8");
  // 导轨仍挂在对话宿主上（不插进对话列之前）；左右位置由 CSS 绝对定位决定，
  // 不再靠 flex 兄弟列顺序（R7：左侧、垂直居中、位置固定）。
  assert.match(src, /parent\.appendChild\(rail\)/, "导轨必须挂在对话宿主上");
  assert.doesNotMatch(src, /insertBefore\(rail, container\)/, "不得插进对话列之前");
  // 轨道可视高三层兜底：track → rail → container，避免 trackHeight=0 判空。
  assert.match(src, /trackHeight:\s*track\.clientHeight \|\| rail\.clientHeight \|\| container\.clientHeight/);
});

test("wheel guide: the host sits on the left, vertically centered and position-locked", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  const sectionStart = css.indexOf("对话导航刻度轨");
  const sectionEnd = css.indexOf("12. 组件库桥接");
  assert.ok(sectionStart > 0 && sectionEnd > sectionStart, "刻度导航段必须可定位");
  const section = css.slice(sectionStart, sectionEnd);
  const host = section.match(/\.conversation-shell \.conversation-wheel \{[^}]*\}/);
  assert.ok(host, "要找得到刻度宿主基础规则");
  // 宿主：相对工作区（.conversation-shell）左侧固定、垂直居中。
  assert.match(host[0], /position:\s*absolute/);
  assert.match(host[0], /left:\s*12px/);
  assert.match(host[0], /top:\s*50%/);
  assert.match(host[0], /translateY\(calc\(-50%\s*-\s*28px\)\)/);
  // 浮岛（island）与右栏规则不得覆盖刻度定位：任何 .conversation-wheel 选择器
  // 都不许挂在浮岛/右栏命名空间下。
  for (const block of css.matchAll(/([^{}]+)\{/g)) {
    if (!block[1].includes(".conversation-wheel")) continue;
    assert.doesNotMatch(block[1], /island|right-host|right-panel|right-pages|right-overview|data-right-mode/);
  }
  // 动效只许 opacity / transform，不得动画宽度或布局（宪法 §4.3 规则 6）。
  assert.doesNotMatch(section, /transition:[^;}]*\b(?:width|height|left|top|margin|padding)\b/);
  // 折叠标记必须有可见样式，且不得参与宽度动画。
  assert.match(section, /\.wheel-more\s*\{[^}]*color:\s*var\(--faint\)/);
});

test("wheel index: a dash the index window excludes is loaded when the DOM has its row", async () => {
  // 前提：索引的 loaded 只反映 sessiond 自己的窗口（生产里是 200 条），GUI 可能
  // 已经翻出更大的窗口。于是索引说 loaded=false，DOM 里其实已经有这一行——
  // DOM 是"这条输入现在能不能直接定位"的唯一事实来源。
  const { items, window } = normalizeInputIndex(indexItems([1, 2, 3], {
    windowOffset: 40, windowCount: 10, total: 60, windowSize: 10, offsets: [1, 2, 45]
  }));
  assert.deepEqual(items.map(item => item.loaded), [false, false, false]);
  const { rounds } = inputDashes(items, [domRow("message:m1", "user", 0), domRow("message:m2", "user", 300)], {
    scrollHeight: 2000, trackHeight: 400, window
  });
  assert.deepEqual(rounds.map(round => round.loaded), [true, true, false]);
  assert.deepEqual(rounds.map(round => round.domPresent), [true, true, false]);
  // 点击已被 DOM 覆盖的刻度：直接滚动定位，不进入回读通道（locateInput 不被调用）。
  const decision = planInputLocate(rounds, 1, { windowOffset: 40, windowSize: 10 });
  assert.equal(decision.action, "scroll");
  let reads = 0;
  const node = { classList: { add() {}, remove() {} }, scrollIntoView() {} };
  const ok = await locateInput(decision, {
    findNode: () => node,
    loadPage: () => { reads += 1; return true; },
    schedule: () => {}
  });
  assert.equal(ok, true);
  assert.equal(reads, 0, "DOM 里已经有这条输入，点击不得触发回读");
});

test("wheel index: a dash outside both the index window and the DOM still reads back", async () => {
  const { items, window } = normalizeInputIndex(indexItems([1, 2, 3], {
    windowOffset: 40, windowCount: 10, total: 60, windowSize: 10, offsets: [1, 2, 45]
  }));
  const { rounds } = inputDashes(items, [domRow("message:m1", "user", 0), domRow("message:m2", "user", 300)], {
    scrollHeight: 2000, trackHeight: 400, window
  });
  assert.equal(rounds[2].loaded, false);
  assert.equal(rounds[2].domPresent, false);
  const decision = planInputLocate(rounds, 3, { windowOffset: 40, windowSize: 10 });
  assert.equal(decision.action, "read-back");
  let reads = 0;
  const node = { classList: { add() {}, remove() {} }, scrollIntoView() {} };
  const ok = await locateInput(decision, {
    findNode: () => (reads >= 1 ? node : null),
    loadPage: () => { reads += 1; return true; },
    schedule: () => {}
  });
  assert.equal(ok, true);
  assert.equal(reads, 1, "DOM 里没有这条输入，点击必须走回读");
});

test("wheel index: a backend-loaded dash keeps that fact without breaking read-back", () => {
  // 反向覆盖：DOM 只决定"能不能直接滚过去"，不能把后端"已加载"的事实抹成未加载。
  const payload = indexItems([1, 2], { windowOffset: 0, windowCount: 2, total: 2, windowSize: 2 });
  payload.items[0].loaded = true;
  const { items, window } = normalizeInputIndex(payload);
  const { rounds } = inputDashes(items, [domRow("message:m2", "user", 400)], {
    scrollHeight: 1000, trackHeight: 400, window
  });
  assert.equal(rounds[0].loaded, true, "后端 loaded 必须保留，不能被 DOM 覆盖成未加载");
  assert.equal(rounds[0].domPresent, false);
  // 但 DOM 里没有可滚动的行：点击照旧回读，后端 loaded=true 的点击行为不变。
  assert.equal(planInputLocate(rounds, 1, { windowOffset: 0, windowSize: 2 }).action, "read-back");
  // 后端 loaded=true 且 DOM 有行：仍是直接滚动（行为不变）。
  assert.equal(rounds[1].loaded, true);
  assert.equal(rounds[1].domPresent, true);
  assert.equal(planInputLocate(rounds, 2, { windowOffset: 0, windowSize: 2 }).action, "scroll");
});
