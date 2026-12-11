// 会话内「全量用户输入索引」刻度（2026-09-11 SA-D 重做；2026-12-11 R7
// 改为工作区左侧、垂直居中、位置固定、最多 12 条可视窗口）。
//
// 设计要点：
//   1. **刻度 = 用户输入**：一条刻度 = 会话里的一条用户输入。助手步骤 /
//      思考 / 工具 / 系统行都不再产生刻度；窗口里没有 user 轮时也不退回
//      助手步骤——没有用户输入就没有刻度（轨道隐藏）。
//   2. **全量 + 等距 + 12 条窗口**：刻度集合来自后端全量索引（SessionInputIndex，
//      含尚未加载到前端的早期轮次）。第 i 条刻度的 y 恒为 i * WHEEL_STEP——等距
//      才是"尺子"的读法。可见刻度最多 WHEEL_WINDOW（12）条：inputDashWindow 把
//      全量刻度投影成以当前刻度为中心的一段窗口，窗口上下还有刻度时渲染 ⋯ 折叠
//      标记。真实几何（offsetTop 占内容高度的比例）只保留在 anchorTop/progress 上，
//      用来判断"当前读到第几条"以及给未加载轮次一个可点击的确定性位置。
//   3. **宿主固定**：导轨以 position:absolute 挂在 .conversation-shell 里，CSS 放
//      在工作区左侧、垂直居中——不随浮岛或右栏宽度变化移动，也不再是对话列的
//      流内兄弟列（DOM 仍挂在对话宿主上，位置只由样式决定）。
//   4. **点击即定位**：DOM 里已有目标行 → 滚动 + 高亮；DOM 里没有才按页回读
//      （宿主注入的 locateInput）再滚动 + 高亮。判定看 DOM 事实（domPresent），
//      不看索引的 loaded：索引窗口可能比 GUI 窗口小，反之后端 loaded=true 的行
//      也可能尚未挂载。定位路径由纯函数 planInputLocate 决策，locateInput 执行
//      （两者都可脱离 DOM 单测）。
//   5. 视觉沿用既有轮轴语言：静止时全列等长短线，当前输入用主信号色加长；
//      未加载刻度走次要文字色。只有指针进入时才产生波浪。键盘 ↑/↓ 在输入刻度间移动、
//      PgUp/PgDn 跨 5 条、Home/End 到首/末条、Enter/Space 跳到当前条（只作用
//      于用户输入刻度）。
//
// 纯函数（normalizeInputIndex / inWindowInput / dashLoaded / linkInputRows /
// inputDashes / inputDashWindow / inputAtOffset / activeInputIndex /
// planInputLocate / scrollTopForFraction / wheelSignature / wheelWaveStrength）
// 可脱离 DOM 单测，见 conversation-wheel.test.mjs。

const DASH = 2;
// WHEEL_STEP 是相邻刻度的固定步长：第 i 条刻度的 y = i * WHEEL_STEP，内容总高
// = (n-1) * WHEEL_STEP。旧实现按 offsetTop/内容高度比例布点，间距不等（短消息
// 挤在一起、长回复拉得很开），既读不出"尺子"也不好在窗口里滚。
export const WHEEL_STEP = 12;
// WHEEL_WINDOW 是刻度轨可见的刻度条数上限。旧实现把全量输入一次铺开、轨道自己
// 滚窗口；R7 改为最多 12 条的可视窗口，超出部分在上下折叠成省略标记。
export const WHEEL_WINDOW = 12;

// inputDashWindow 把全量刻度表投影成**最多 WHEEL_WINDOW 条**的可视窗口（纯函数）。
//   - start 由当前刻度决定：把当前刻度放在窗口中部，并夹在 [0, total - size]；
//   - 窗口内的位置从 0 重新等距排布（top = 原 top - 窗口首条 top），尺子只画这一格
//     窗口，内容高 = 最后一条的 top + 刻线粗细；
//   - moreAbove / moreBelow 表示窗口上下是否还有被折叠的刻度（渲染成 ⋯ 标记）。
export function inputDashWindow(rounds, active = 0, max = WHEEL_WINDOW) {
  const list = Array.isArray(rounds) ? rounds : [];
  const total = list.length;
  const limit = Math.max(1, Math.trunc(toNumber(max, WHEEL_WINDOW)));
  const size = Math.min(limit, total);
  if (size === 0) {
    return { start: 0, end: 0, size: 0, items: [], moreAbove: false, moreBelow: false, contentHeight: 0, total: 0 };
  }
  const focus = Math.min(Math.max(Math.trunc(toNumber(active, 0)), 0), total - 1);
  const start = total > size ? Math.min(Math.max(focus - Math.floor(size / 2), 0), total - size) : 0;
  const base = toNumber(list[start]?.top, 0);
  const items = list.slice(start, start + size).map((item, offset) => ({
    ...item,
    // index 是这条刻度在全量 round 表里的下标（键盘导航/高亮用）。
    index: start + offset,
    top: round2(toNumber(item?.top, 0) - base)
  }));
  const last = items[items.length - 1];
  return {
    start,
    end: start + size,
    size,
    items,
    moreAbove: start > 0,
    moreBelow: start + size < total,
    contentHeight: round2(last.top + toNumber(last.height, 0)),
    total
  };
}
const ACTIVE_LINE = 0.4;
// PAGE_JUMP 是键盘 PgUp/PgDn 一次跨过的输入刻度数。
const PAGE_JUMP = 5;
// MAX_READ_BACK_PAGES 是单次点击允许回读的页数上限（防御性：不无限翻页）。
const MAX_READ_BACK_PAGES = 40;
// HIGHLIGHT_MS 是定位后高亮的持续时间（与 .is-wheel-target 动画时长一致）。
const HIGHLIGHT_MS = 1400;
// WAVE_RADIUS 是鼠标波浪的影响半径：刻度越接近指针，向内容侧伸得越长。
const WAVE_RADIUS = 78;
// KEY_PREFIX 与 components.js 的 data-conversation-key 约定同源。
const KEY_PREFIX = "message:";

// isUserWheelKind 判定 DOM 行/数据项的类别是否为用户输入（其余类别一律不成
// 刻度：多类别刻度语义已下线）。
export function isUserWheelKind(raw) {
  return String(raw ?? "").trim().toLowerCase() === "user";
}

// inputIndexSignature 是「何时需要重拉全量用户输入索引」的唯一判据。
//
// 旧指纹用 `conversation.length`，一次长回合里每个 tool 行都会变，导致每条工具行
// 都重拉一次全量索引（800 行会话约 14ms/次）。索引的刻度只随**用户输入**、窗口
// 位置与回合收尾（reply_summary 落定）变化，所以指纹取：
//   session id + 最后一条用户行 id + history_offset + conversation_window +
//   has_more_history + chat.running。
// tool / assistant 流式增长不改变指纹；新用户输入、翻页、回合开始/结束才变。
export function inputIndexSignature(snapshot = {}) {
  const sessionID = String(snapshot?.session?.id || "").trim();
  if (!sessionID) return "";
  const conversation = Array.isArray(snapshot?.conversation) ? snapshot.conversation : [];
  let lastUserID = "";
  for (let index = conversation.length - 1; index >= 0; index -= 1) {
    const message = conversation[index];
    if (message?.role === "user") {
      lastUserID = String(message?.id || "");
      break;
    }
  }
  const historyOffset = Math.max(0, Math.trunc(Number(snapshot?.history_offset || 0) || 0));
  const window = Math.max(0, Math.trunc(Number(snapshot?.conversation_window || 0) || 0));
  const hasMore = snapshot?.has_more_history ? 1 : 0;
  const running = snapshot?.chat?.running ? 1 : 0;
  return [sessionID, lastUserID, historyOffset, window, hasMore, running].join(":");
}

// normalizeInputIndex 归一化后端 SessionInputIndex 载荷（也接受裸 items 数组）：
// 字段类型收敛 + 只保留合法用户输入刻度 + 按轮次序号升序。返回
// { items, window }，window 为空表示后端没给窗口信息（全部按未加载处理）。
export function normalizeInputIndex(payload) {
  const source = Array.isArray(payload) ? payload : (Array.isArray(payload?.items) ? payload.items : []);
  const window = payload && !Array.isArray(payload) ? normalizeIndexWindow(payload.window) : null;
  const items = [];
  for (const [position, raw] of source.entries()) {
    if (!raw || typeof raw !== "object") continue;
    const round = toNumber(raw.round, position + 1);
    if (!Number.isFinite(round) || round <= 0) continue;
    items.push({
      round,
      messageID: typeof raw.message_id === "string" ? raw.message_id : "",
      offset: toNumber(raw.offset, -1),
      roundID: toNumber(raw.round_id, 0),
      seq: toNumber(raw.seq, 0),
      summary: clampSummary(raw.summary),
      chars: toNumber(raw.chars, 0),
      replySummary: clampSummary(raw.reply_summary, 80),
      replyChars: toNumber(raw.reply_chars, 0),
      loaded: Boolean(raw.loaded)
    });
  }
  items.sort((left, right) => left.round - right.round);
  return { items, window };
}

function normalizeIndexWindow(raw) {
  if (!raw || typeof raw !== "object") return null;
  return {
    offset: toNumber(raw.offset, 0),
    count: toNumber(raw.count, 0),
    total: toNumber(raw.total, 0),
    hasMore: Boolean(raw.has_more),
    windowSize: toNumber(raw.window_size, 0)
  };
}

// inWindowInput 判定一条索引项是否落在「当前已加载窗口」：优先用随索引下发的
// 窗口偏移区间（比逐项 loaded 标志更不易过期），缺省退回逐项 loaded。
export function inWindowInput(input, window) {
  if (!input) return false;
  if (window && Number.isFinite(window.offset) && Number.isFinite(window.count) &&
      Number.isFinite(input.offset) && input.offset >= 0) {
    return input.offset >= window.offset && input.offset < window.offset + window.count;
  }
  return Boolean(input.loaded);
}

// dashLoaded 是「这条索引刻度算不算已加载」的**唯一判据**：
//   后端 loaded（sessiond 自己的已加载窗口，生产上是 200 条）OR DOM 里存在对应
//   行（GUI 可能已经翻出比 sessiond 窗口更大的窗口：那些早期刻度在索引里是
//   loaded=false，在 DOM 里却真实存在）。
// 判据只看这两个事实，不在这里做任何窗口算术；索引项上的 loaded 原值不被改写，
// DOM 覆盖只发生在刻度表（inputDashes 的输出）里。
export function dashLoaded(input, row) {
  return Boolean(input?.loaded) || Boolean(row && row.key);
}

// normalizeDomUserRows 只保留 DOM 测量结果里的用户输入行（其余类别不成刻度）。
export function normalizeDomUserRows(rows) {
  const list = Array.isArray(rows) ? rows : [];
  return list
    .filter(row => row && row.key && isUserWheelKind(row.kind))
    .map(row => ({
      key: String(row.key),
      label: typeof row.label === "string" ? row.label : "",
      offsetTop: Math.max(toNumber(row.offsetTop, 0), 0),
      height: Math.max(toNumber(row.height, 0), 0)
    }));
}

// linkInputRows 把全量索引项与「窗口内真实存在的用户行」配对：
//   1) message_id → data-conversation-key（`message:<id>`）精确匹配：生产路径，
//      ID 稳定且与窗口滑动无关；
//   2) 剩余项按顺序补配（仅当剩余项数与剩余行数相等时——避免错位匹配）。
// 返回 round → row（未命中的刻度按插值布点，并在点击时走回读）。
export function linkInputRows(inputs, rows, window) {
  const list = Array.isArray(inputs) ? inputs : [];
  const domRows = Array.isArray(rows) ? rows : [];
  const links = new Map();
  const consumed = new Set();
  for (const input of list) {
    if (!input.messageID) continue;
    const key = `${KEY_PREFIX}${input.messageID}`;
    const row = domRows.find(item => item.key === key && !consumed.has(item.key));
    if (!row) continue;
    links.set(input.round, row);
    consumed.add(row.key);
  }
  const pending = list.filter(input => !links.has(input.round) && inWindowInput(input, window));
  const rest = domRows.filter(row => !consumed.has(row.key));
  if (pending.length > 0 && pending.length === rest.length) {
    for (let index = 0; index < pending.length; index += 1) links.set(pending[index].round, rest[index]);
  }
  return links;
}

// wheelInputSource 决定刻度的**取数来源**：
//   后端全量索引只有在**真有条目**时才用它；索引为空（旧数据未标注 user_text、
//   会话刚建、后端索引面未装配）时一律退回 DOM 用户行。
// 为什么必须回退：refresh() 之前写成 `indexReady ? items : domFallback()`，
// 一旦索引返回空数组而 indexReady 已为 true，DOM 回退就被永久关掉，刻度表恒为空，
// 轨道停在 .is-empty —— 表现为"一条刻度都看不见"（实测事故）。
export function wheelInputSource(indexed, domInputs) {
  const items = Array.isArray(indexed?.items) ? indexed.items : [];
  if (items.length > 0) return { inputs: items, window: indexed?.window ?? null, source: "index" };
  const fallback = Array.isArray(domInputs) ? domInputs : [];
  return { inputs: fallback, window: null, source: "dom" };
}

// inputDashes 生成刻度表（纯函数）：
//   - 位置 = 固定步长：第 i 条 y = i * step，内容总高 span = (n-1) * step。
//     位置与真实几何无关，因此密集会话不会互相重叠，也不需要收敛夹挤；
//   - loaded = 后端事实 OR DOM 事实（dashLoaded）：索引的 loaded 来自 sessiond
//     自己的窗口，GUI 可能已经翻出更大的窗口，DOM 里真实存在的行必须覆盖它；
//     domPresent 单独记录"DOM 此刻有没有这一行"，点击时据此决定滚动还是回读；
//   - anchorTop/progress 仍是内容坐标（已加载取真实 offsetTop，未加载取确定性
//     插值），只服务于"读到第几条"与回读决策。
export function inputDashes(inputs, rows, geometry = {}) {
  const list = Array.isArray(inputs) ? inputs : [];
  const scrollHeight = Math.max(toNumber(geometry.scrollHeight, 0), 0);
  const trackHeight = Math.max(toNumber(geometry.trackHeight, 0), 0);
  const dash = Math.max(toNumber(geometry.dashHeight, DASH), 1);
  const step = Math.max(toNumber(geometry.step, WHEEL_STEP), dash);
  const empty = {
    empty: true, rounds: [], scrollHeight, trackHeight,
    dashHeight: dash, step, span: 0, contentHeight: 0, loaded: 0, total: list.length
  };
  if (list.length === 0 || scrollHeight <= 0 || trackHeight <= 0) return empty;

  const domRows = normalizeDomUserRows(rows);
  const window = geometry.window || null;
  const links = linkInputRows(list, domRows, window);
  const progress = progressKnots(list, links, scrollHeight);

  const rounds = list.map((input, index) => {
    const row = links.get(input.round) || null;
    const value = clamp01(progress.get(input.round) ?? 0);
    return {
      round: input.round,
      loaded: dashLoaded(input, row),
      // domPresent = DOM 事实（不是后端窗口事实）：点击"能不能直接滚过去"只看它。
      domPresent: Boolean(row),
      key: row ? row.key : "",
      messageID: input.messageID,
      summary: input.summary || (row && row.label) || `第 ${input.round} 条输入`,
      replySummary: input.replySummary || "",
      offset: input.offset,
      top: round2(index * step),
      height: round2(dash),
      // anchorTop 是「高亮当前输入」用的内容坐标：已加载取真实 offsetTop，
      // 未加载取插值比例换算的估算位置（比 0 更接近真实阅读位置）。
      anchorTop: round2(row ? row.offsetTop : value * scrollHeight),
      progress: value
    };
  });
  const span = rounds.length > 1 ? (rounds.length - 1) * step : 0;
  return {
    empty: rounds.length === 0,
    rounds,
    scrollHeight,
    trackHeight,
    dashHeight: dash,
    step,
    span: round2(span),
    contentHeight: round2(span + dash),
    window,
    loaded: rounds.filter(item => item.loaded).length,
    total: rounds.length
  };
}

// progressKnots 计算每条输入在内容里的比例位置：已加载项是真实锚点，未加载项
// 在相邻锚点（含 0 与 N+1 两端）之间线性插值（确定性：同一输入/几何必得同一
// 位置，不随滚动或渲染次数变化）。
function progressKnots(inputs, links, scrollHeight) {
  const knots = [{ round: 0, progress: 0 }];
  for (const input of inputs) {
    const row = links.get(input.round);
    if (row) knots.push({ round: input.round, progress: clamp01(row.offsetTop / scrollHeight) });
  }
  knots.push({ round: inputs[inputs.length - 1].round + 1, progress: 1 });
  for (let index = 1; index < knots.length; index += 1) {
    knots[index].progress = Math.max(knots[index].progress, knots[index - 1].progress);
  }
  const result = new Map();
  let cursor = 0;
  for (const input of inputs) {
    while (cursor + 1 < knots.length && knots[cursor + 1].round <= input.round) cursor += 1;
    const start = knots[cursor];
    const end = knots[Math.min(cursor + 1, knots.length - 1)];
    let value = start.progress;
    if (input.round > start.round && end.round > start.round) {
      const ratio = (input.round - start.round) / (end.round - start.round);
      value = start.progress + (end.progress - start.progress) * ratio;
    }
    result.set(input.round, clamp01(value));
  }
  return result;
}

// inputAtOffset 返回轨道 y 处命中的刻度：优先命中，其次最近的一条（2px 的线
// 也要点得中）。y 是**刻度内容坐标**（= 可视 y + 轨道滚动偏移），由调用方换算。
export function inputAtOffset(rounds, y) {
  const list = Array.isArray(rounds) ? rounds : [];
  if (list.length === 0) return null;
  const offset = Number(y) || 0;
  let nearest = null;
  let best = Infinity;
  for (const round of list) {
    if (offset >= round.top && offset <= round.top + round.height) return round;
    const distance = Math.min(Math.abs(offset - round.top), Math.abs(offset - (round.top + round.height)));
    if (distance < best) {
      best = distance;
      nearest = round;
    }
  }
  return nearest;
}

// activeInputIndex 返回当前输入刻度的下标：视口参考线（视口 40% 处）落在哪条
// 输入之后，就高亮哪一条；还没滚过第一条时给 0。
export function activeInputIndex(rounds, geometry = {}) {
  const list = Array.isArray(rounds) ? rounds : [];
  if (list.length === 0) return -1;
  const reference = (Number(geometry.scrollTop) || 0) + Math.max(Number(geometry.clientHeight) || 0, 0) * ACTIVE_LINE;
  let active = 0;
  for (let index = 0; index < list.length; index += 1) {
    if ((Number(list[index].anchorTop) || 0) <= reference) active = index;
    else break;
  }
  return active;
}

// planInputLocate 是「点击第 round 条输入端刻度」的定位决策（纯函数）：
//   - 目标不在索引里 → missing；
//   - DOM 里已有目标行（domPresent）→ scroll（不触发回读）；
//   - 否则 → read-back（先回读 pages 页，再定位）。
// 动作判据看 DOM 事实而不是 loaded：loaded 可能是后端窗口事实（DOM 里并没有可
// 滚动的行，例如流式期间尚未挂载），那时必须先回读。手工构造的刻度没有
// domPresent 时退回 loaded（保持旧调用方语义）。
// windowSize/windowOffset 来自索引载荷（一页消息数 / 窗口起始偏移），用它把
// 「目标与窗口的偏移差」换算成回读页数。
export function planInputLocate(rounds, round, options = {}) {
  const list = Array.isArray(rounds) ? rounds : [];
  const wanted = toNumber(round, 0);
  const index = list.findIndex(item => item.round === wanted);
  if (index < 0) return { action: "missing", round: wanted, index: -1, pages: 0 };
  const target = list[index];
  const base = {
    round: target.round,
    index,
    key: target.key || "",
    messageID: target.messageID || "",
    summary: target.summary || "",
    offset: target.offset
  };
  const domPresent = typeof target.domPresent === "boolean" ? target.domPresent : Boolean(target.loaded);
  if (domPresent) return { ...base, action: "scroll", pages: 0 };
  const maxPages = Math.max(toNumber(options.maxPages, MAX_READ_BACK_PAGES), 1);
  const windowSize = Math.max(toNumber(options.windowSize, 0), 1);
  const windowOffset = toNumber(options.windowOffset, NaN);
  const targetOffset = toNumber(target.offset, -1);
  let pages = 1;
  if (Number.isFinite(windowOffset) && targetOffset >= 0 && windowOffset > targetOffset) {
    pages = Math.min(Math.ceil((windowOffset - targetOffset) / windowSize), maxPages);
  }
  return { ...base, action: "read-back", pages, windowSize };
}

// locateInput 执行定位决策（可注入依赖，便于单测）：
//   - DOM 里已经有目标节点 → 直接滚动 + 高亮（比回读更准更快）；
//   - 否则按决策回读：每读一页就重新查一次节点，命中即定位；
//   - 回读通道未装配 / 页数用尽仍未命中 → false（调用方保持原视图不动）。
export async function locateInput(decision, deps = {}) {
  if (!decision || decision.action === "missing") return false;
  const findNode = typeof deps.findNode === "function" ? deps.findNode : () => null;
  const present = findNode(decision);
  if (present) {
    scrollToNode(present, deps);
    return true;
  }
  if (decision.action !== "read-back" || typeof deps.loadPage !== "function") return false;
  const pages = Math.max(toNumber(decision.pages, 0), 1);
  for (let page = 0; page < pages; page += 1) {
    const progressed = await deps.loadPage(page, decision);
    const node = findNode(decision);
    if (node) {
      scrollToNode(node, deps);
      return true;
    }
    if (progressed === false) break; // 没有更早的页可读：不再空翻
  }
  return false;
}

function scrollToNode(node, deps) {
  const behavior = deps.smooth === false ? "auto" : "smooth";
  if (typeof deps.scrollTo === "function") deps.scrollTo(node, behavior);
  else if (typeof node.scrollIntoView === "function") node.scrollIntoView({ behavior, block: "start" });
  node.classList?.add("is-wheel-target");
  const schedule = typeof deps.schedule === "function" ? deps.schedule : (fn, ms) => setTimeout(fn, ms);
  schedule(() => node.classList?.remove("is-wheel-target"), Math.max(toNumber(deps.highlightMs, HIGHLIGHT_MS), 0));
}

// scrollTopForFraction 由轨道比例反解滚动位置（点击轨道空白处/拖拽用）。
export function scrollTopForFraction(fraction, geometry = {}) {
  const maxScroll = Math.max((Number(geometry.scrollHeight) || 0) - (Number(geometry.clientHeight) || 0), 0);
  const value = clamp01(Number(fraction) || 0);
  return value * maxScroll;
}

// wheelWaveStrength 把指针与刻度的距离映射成 0..1 的连续波峰：指针正下方为 1，
// 到影响半径处平滑回到 0。前端只用它驱动 transform，不读取布局、不改刻度位置。
export function wheelWaveStrength(distance, radius = WAVE_RADIUS) {
  const span = Math.max(Number(radius) || 0, 0);
  if (span <= 0) return 0;
  const ratio = clamp01(Math.abs(Number(distance) || 0) / span);
  return round2(0.5 + 0.5 * Math.cos(ratio * Math.PI));
}

// tickBaseScale 是刻度的**静止基线长度**：**恒为 1（全列等长）**。
//
// 这里曾经按余弦起伏算出 0.55..1 的"波形基线"，于是静止时就自己摆出一条
// 波浪——那是画死的装饰，不是动效。波浪必须由**指针位置**产生：鼠标不在这
// 条尺上时，它就是安静的一列等长短线；指针靠近哪一段，哪一段才伸长、提亮、
// 左移（见 paintWave）。基线恒定后，波浪才是长度变化的唯一来源。
//
// 保持原导出名，调用方无需同时改测试。
export function tickBaseScale() {
  return 1;
}

// wheelSignature 是刻度表的几何指纹：内容没变就不重建 DOM（避免滚动/流式
// 期间反复 reflow）。
export function wheelSignature(rounds) {
  const list = Array.isArray(rounds) ? rounds : [];
  return list.map(round => `${round.round}:${round.top}:${round.loaded ? 1 : 0}:${round.summary}:${round.replySummary || ""}`).join("|");
}

function clampSummary(value, limit = 160) {
  const flat = String(value ?? "").replace(/\s+/g, " ").trim();
  return flat.length > limit ? `${flat.slice(0, limit)}…` : flat;
}

function clamp01(value) {
  const number = Number(value);
  if (!Number.isFinite(number)) return 0;
  return Math.min(Math.max(number, 0), 1);
}

function toNumber(value, fallback) {
  const number = Number(value);
  return Number.isFinite(number) ? number : fallback;
}

function round2(value) {
  return Math.round(value * 100) / 100;
}

function escapeKey(key) {
  const text = String(key);
  if (typeof CSS !== "undefined" && typeof CSS.escape === "function") return CSS.escape(text);
  return text.replace(/["\\]/g, "\\$&");
}

// createConversationWheel 绑定到滚动容器：导轨仍挂在容器父元素（对话宿主）上，
// 但位置由 CSS 决定——position:absolute 相对 .conversation-shell（工作区列）
// 左侧固定、垂直居中，不再是在对话列右侧的流内兄弟列。刻度位置与真实几何无关
// （固定步长），可视窗口最多 WHEEL_WINDOW 条，窗口随当前刻度移动。
//
// options.locateInput(item, decision) 是宿主的「回读那一页」通道（返回是否已
// 把目标拉进窗口）；未装配时点击未加载刻度只做提示，不静默空转。
export function createConversationWheel(container, options = {}) {
  if (!container) throw new Error("conversation wheel requires a scroll container");
  const parent = container.parentElement || container;
  const rail = document.createElement("section");
  rail.className = "conversation-wheel is-empty";
  rail.setAttribute("aria-label", "会话内用户输入索引：点击刻度跳到对应输入");
  // track 是**可视窗口**（overflow:auto 的滚动口），lane 是等距排布的刻度量尺：
  // 可见刻度最多 WHEEL_WINDOW 条，lane 高 = 窗口内 (m-1) * WHEEL_STEP + 刻线粗细。
  const track = document.createElement("div");
  track.className = "wheel-track";
  track.setAttribute("role", "scrollbar");
  track.setAttribute("aria-orientation", "vertical");
  track.setAttribute("aria-valuemin", "0");
  track.setAttribute("aria-valuemax", "100");
  track.tabIndex = 0;
  const lane = document.createElement("div");
  lane.className = "wheel-lane";
  lane.setAttribute("aria-hidden", "true");
  track.appendChild(lane);
  // 折叠标记：窗口上下还有刻度时出现的省略号（纯视觉，不进键盘/读屏顺序）。
  const moreAbove = document.createElement("span");
  moreAbove.className = "wheel-more";
  moreAbove.textContent = "⋯";
  moreAbove.setAttribute("aria-hidden", "true");
  moreAbove.hidden = true;
  const moreBelow = document.createElement("span");
  moreBelow.className = "wheel-more";
  moreBelow.textContent = "⋯";
  moreBelow.setAttribute("aria-hidden", "true");
  moreBelow.hidden = true;
  const tip = document.createElement("div");
  tip.className = "wheel-tip";
  tip.setAttribute("aria-hidden", "true");
  const tipMeta = document.createElement("span");
  tipMeta.className = "wheel-tip-meta";
  const tipQuestion = document.createElement("strong");
  tipQuestion.className = "wheel-tip-question";
  const tipReply = document.createElement("span");
  tipReply.className = "wheel-tip-reply";
  tip.append(tipMeta, tipQuestion, tipReply);
  // tip 挂在导轨列上（不在滚动窗口里），所以它既不随窗口滚走，也不会盖到刻度。
  rail.append(moreAbove, track, moreBelow, tip);
  // 导轨仍挂在对话宿主上（DOM 顺序不再决定左右）；CSS 把它绝对定位到工作区左侧。
  parent.appendChild(rail);

  const dashNodes = new Map();
  let signature = "";
  let rounds = [];
  // view 是 inputDashWindow 对 rounds 的当前投影（最多 WHEEL_WINDOW 条，坐标为
  // 窗口内坐标）。DOM 只渲染 view.items；命中测试、波浪、折叠标记都以它为准。
  let view = { start: 0, end: 0, size: 0, items: [], moreAbove: false, moreBelow: false, contentHeight: 0, total: 0 };
  let active = -1;
  let dragging = null;
  let moved = false;
  let locating = false;
  let waveY = Number.NaN;
  let waveFrame = 0;
  // indexReady = 已拿到后端全量索引（即使为空，也以后端为准）；未就绪时用
  // 窗口内的用户行临时成表（保证"只索引用户输入"在接线前也成立）。
  let indexReady = false;
  let wheelIndex = { items: [], window: null };

  function geometry() {
    return {
      scrollHeight: container.scrollHeight,
      clientHeight: container.clientHeight,
      scrollTop: container.scrollTop,
      // 轨道可视高：先量 .wheel-track；它若还没排到版（首帧/容器隐藏/被折叠），
      // 退到导轨列、再退到对话列——三层兜底，否则 trackHeight=0 会让刻度表
      // 整体判空（"一条都看不见"的另一种成因）。
      trackHeight: track.clientHeight || rail.clientHeight || container.clientHeight
    };
  }

  // hitAt 把「可视窗口里的指针 y」换算成刻度内容坐标（滚动后要加上窗口偏移），
  // 命中判定与波浪动效都用这把尺子（尺子只有当前窗口的刻度）。
  function hitAt(y) {
    return inputAtOffset(view.items, (Number(y) || 0) + track.scrollTop);
  }

  // rowsFromDOM 从容器直接子项测量几何：样式/内容/换行任何变化都以实际
  // offsetTop/height 为准，而不是靠模型里的估算值。
  function rowsFromDOM() {
    const containerTop = container.getBoundingClientRect().top - container.scrollTop;
    const rows = [];
    for (const node of container.children) {
      if (!node.dataset || !node.dataset.conversationKey) continue;
      const rect = node.getBoundingClientRect();
      if (rect.height <= 0 && rect.width <= 0) continue;
      rows.push({
        key: node.dataset.conversationKey,
        kind: node.dataset.wheelKind || "",
        label: node.dataset.wheelLabel || "",
        offsetTop: rect.top - containerTop,
        height: rect.height
      });
    }
    return rows;
  }

  // domFallbackInputs 在还没拿到后端索引时，把窗口内的用户行临时当作刻度
  // （round = 窗口内序号）：只索引用户输入，不会退回助手步骤。
  function domFallbackInputs() {
    return fallbackInputsFrom(rowsFromDOM());
  }

  // fallbackInputsFrom 是同一判据的"几何已量好"入口（宿主传入 measureRows 的结果）。
  function fallbackInputsFrom(rows) {
    return normalizeDomUserRows(rows).map((row, index) => ({
      round: index + 1,
      messageID: row.key.startsWith(KEY_PREFIX) ? row.key.slice(KEY_PREFIX.length) : "",
      offset: -1,
      roundID: 0,
      seq: 0,
      summary: clampSummary(row.label),
      chars: 0,
      loaded: true
    }));
  }

  function windowSize() {
    const size = toNumber(wheelIndex.window?.windowSize, 0);
    if (size > 0) return size;
    const count = toNumber(wheelIndex.window?.count, 0);
    return count > 0 ? count : 1;
  }

  function windowOffset() {
    const window = wheelIndex.window;
    if (!window) return NaN;
    if (Number.isFinite(window.offset)) return window.offset;
    return Math.max(toNumber(window.total, 0) - toNumber(window.count, 0), 0);
  }

  function renderRounds(nextRounds) {
    // 先投影出可见窗口（最多 12 条），DOM 只渲染这一段：折叠标记如实反映窗口
    // 上下还有没有刻度。signature 带上窗口边界，窗口滑动即重建。
    view = inputDashWindow(nextRounds, active, WHEEL_WINDOW);
    const next = `${view.start}:${view.end}:${wheelSignature(view.items)}`;
    if (next === signature) return;
    signature = next;
    lane.style.height = `${view.contentHeight}px`;
    moreAbove.hidden = !view.moreAbove;
    moreBelow.hidden = !view.moreBelow;
    const desired = new Set();
    for (const round of view.items) {
      const id = `input:${round.round}`;
      desired.add(id);
      let node = dashNodes.get(id);
      if (!node) {
        node = document.createElement("button");
        node.type = "button";
        node.className = "wheel-dash";
        node.dataset.wheelNode = id;
        node.addEventListener("click", event => {
          event.preventDefault();
          void jumpToRound(round.round);
        });
        dashNodes.set(id, node);
      }
      node.className = round.loaded ? "wheel-dash is-user" : "wheel-dash is-user is-pending";
      node.style.top = `${round.top}px`;
      // 静止基线恒为等长；--wheel-scale 只在指针进入时由 paintWave 改写。
      // 单层 scale 也避开 WebView 对多层 var 相乘求值成 0 的问题。
      // 旧写法是 scaleX(calc(var(--wheel-base-scale) * var(--wheel-wave-scale)))：两层
      // 变量相乘在部分 WebView 上会把整条 transform 求成 scaleX(0)，刻度宽度变 0，再
      // 叠加 transform-origin: 100% 50% 就从右缘缩成一条线——表现是"刻度一个都看不见"。
      // 实测证据：探针读到 d0 盒为 0x2，而 bg / opacity / visibility 全部正常。
      node.style.setProperty("--wheel-scale", String(tickBaseScale()));
      node.title = round.summary;
      const replyLabel = round.replySummary ? `；最后回复开头：${round.replySummary}` : "";
      node.setAttribute("aria-label", round.loaded
        ? `第 ${round.round} 条输入：${round.summary}${replyLabel}`
        : `第 ${round.round} 条输入（未加载，点击回读）：${round.summary}${replyLabel}`);
    }
    for (const [id, node] of [...dashNodes]) {
      if (desired.has(id)) continue;
      node.remove();
      dashNodes.delete(id);
    }
    for (const round of view.items) {
      const node = dashNodes.get(`input:${round.round}`);
      if (node) lane.appendChild(node);
    }
  }

  // paintWave 只写 transform 相关自定义属性：靠近指针的刻度伸长，离开后回落。
  // 距离必须按**可视坐标**算（减去窗口滚动偏移）：滚出窗口的刻度不能因为
  // 内容坐标还挨着指针就误触发波浪。只遍历当前窗口的刻度。
  function paintWave(y) {
    const activeWave = Number.isFinite(y);
    const offset = track.scrollTop;
    track.classList.toggle("is-waving", activeWave);
    for (const round of view.items) {
      const node = dashNodes.get(`input:${round.round}`);
      if (!node) continue;
      if (!activeWave) {
        node.style.removeProperty("--wheel-wave-shift");
        node.style.removeProperty("--wheel-wave-opacity");
        node.style.setProperty("--wheel-scale", "1");
        continue;
      }
      const center = round.top + round.height / 2 - offset;
      const strength = wheelWaveStrength(center - y, WAVE_RADIUS);
      node.style.setProperty("--wheel-scale", String(round2(1 + strength * 1.35)));
      // 导轨在工作区左侧，内容在右：波浪向内容侧（右）伸出。
      node.style.setProperty("--wheel-wave-shift", `${round2(strength * 4)}px`);
      node.style.setProperty("--wheel-wave-opacity", String(round2(0.72 + strength * 0.28)));
    }
  }

  function setWave(y) {
    waveY = Number.isFinite(y) ? y : Number.NaN;
    if (typeof globalThis.requestAnimationFrame !== "function") {
      paintWave(waveY);
      return;
    }
    if (waveFrame) return;
    waveFrame = globalThis.requestAnimationFrame(() => {
      waveFrame = 0;
      paintWave(waveY);
    });
  }

  // revealActive 把当前刻度滚进可视窗口：只在它离开舒适区时才滚到窗口中央。
  // 12 条窗口通常一屏放得下（轨道不滚），这段是窗口被 max-height 压缩时的兜底。
  function revealActive() {
    if (active < 0 || view.items.length === 0) return;
    const local = view.items.find(item => item.index === active);
    if (!local) return;
    const visible = track.clientHeight;
    if (visible <= 0) return;
    const center = local.top + local.height / 2;
    const top = track.scrollTop;
    const margin = Math.min(WHEEL_STEP * 2, visible / 4);
    if (center >= top + margin && center <= top + visible - margin) return;
    const max = Math.max(track.scrollHeight - visible, 0);
    const next = Math.min(Math.max(center - visible / 2, 0), max);
    if (Math.abs(next - top) < 0.5) return;
    track.scrollTop = next;
  }

  // updateViewport 只更新「当前输入」高亮：滚动路径（每帧触发）不重建刻度；
  // 当前刻度变化时窗口跟随（renderRounds 内部按 signature 早退）。
  function updateViewport() {
    const box = geometry();
    const next = activeInputIndex(rounds, box);
    if (next !== active) {
      const previousNode = active >= 0 ? dashNodes.get(`input:${rounds[active]?.round}`) : null;
      if (previousNode) previousNode.classList.remove("is-active");
      active = next;
      // 窗口以当前刻度为中心：越界时自动滑动，折叠标记随之更新。
      renderRounds(rounds);
      const node = active >= 0 ? dashNodes.get(`input:${rounds[active]?.round}`) : null;
      if (node) node.classList.add("is-active");
      paintWave(waveY);
    }
    revealActive();
    const percent = box.scrollHeight > box.clientHeight
      ? Math.round((box.scrollTop / (box.scrollHeight - box.clientHeight)) * 100)
      : 100;
    track.setAttribute("aria-valuenow", String(Math.min(Math.max(percent, 0), 100)));
    track.setAttribute("aria-valuetext", rounds.length > 0
      ? `第 ${Math.max(active, 0) + 1} 条输入，共 ${rounds.length} 条`
      : "暂无用户输入");
  }

  // refresh 重建刻度表与刻度几何。
  //
  // rows 参数是宿主**已经量好**的行几何（conversation-view 的 measureRows 与渲染
  // 探针共用同一份）。不传时退回自己扫 DOM——但那时一次 refresh 要扫两遍
  // （domFallbackInputs 与 inputDashes 各一次），在千行会话里是纯重复成本。
  function refresh(rows) {
    const box = geometry();
    const measured = Array.isArray(rows) ? rows : null;
    const source = wheelInputSource(
      indexReady ? wheelIndex : null,
      measured ? fallbackInputsFrom(measured) : domFallbackInputs()
    );
    const result = inputDashes(source.inputs, measured || rowsFromDOM(), {
      ...box,
      window: source.window
    });
    rounds = result.rounds;
    active = -1;
    rail.classList.toggle("is-empty", result.empty);
    // lane 高度由 renderRounds 按可见窗口写入（最多 12 条），轨道只在这个窗口里滚。
    renderRounds(rounds);
    // 自愈护栏：renderRounds 用 signature 做早退，一旦 signature 与 lane 的实际
    // 子节点脱钩（被清空/替换/半途异常），后续 refresh 会永久跳过重建，表现为
    // "刻度数在、DOM 里一个都没有"。这里按窗口结果对账，不符就强制重渲一次。
    if (lane.childElementCount !== view.items.length) {
      signature = null;
      renderRounds(rounds);
    }
    // 先让高亮/窗口追平当前阅读位置，再按最终窗口重画波浪（新节点才有波峰）。
    updateViewport();
    paintWave(waveY);
    return result;
  }

  function nodeForDecision(decision) {
    if (!decision) return null;
    const keys = [];
    if (decision.key) keys.push(decision.key);
    if (decision.messageID) keys.push(`${KEY_PREFIX}${decision.messageID}`);
    for (const key of keys) {
      const node = container.querySelector(`[data-conversation-key="${escapeKey(key)}"]`);
      if (node) return node;
    }
    return null;
  }

  function locateDecision(round) {
    return planInputLocate(rounds, round, {
      windowSize: windowSize(),
      windowOffset: windowOffset(),
      maxPages: MAX_READ_BACK_PAGES
    });
  }

  // jumpToRound 是「点击/键盘选中某条输入刻度」的唯一入口：DOM 已有 → 滚动；
  // 否则先按决策回读那一页，再滚动定位（宿主只提供回读通道，不关心定位细节）。
  async function jumpToRound(round, behavior) {
    if (locating) return false;
    let decision = locateDecision(round);
    if (decision.action === "missing") return false;
    locating = true;
    try {
      if (decision.action !== "scroll" && !nodeForDecision(decision)) {
        // 几何/索引可能落后于 DOM：先重建一次再决策，避免无谓回读。
        refresh();
        decision = locateDecision(round);
        if (decision.action === "missing") return false;
      }
      const ok = await locateInput(decision, {
        findNode: nodeForDecision,
        loadPage: typeof options.locateInput === "function"
          ? async () => {
            const progressed = await options.locateInput({
              round: decision.round,
              offset: decision.offset,
              message_id: decision.messageID || "",
              summary: decision.summary
            }, decision);
            refresh(); // 回读后窗口变了：几何来自 DOM，重建刻度表
            return progressed !== false;
          }
          : null,
        smooth: behavior !== "instant",
        schedule: typeof window !== "undefined" ? window.setTimeout.bind(window) : undefined,
        highlightMs: HIGHLIGHT_MS
      });
      return ok;
    } finally {
      locating = false;
      updateViewport();
    }
  }

  function moveActive(delta) {
    if (rounds.length === 0) return;
    const current = Math.max(active, 0);
    const next = Math.min(Math.max(current + delta, 0), rounds.length - 1);
    active = next;
    void jumpToRound(rounds[next].round);
  }

  function localY(event) {
    const rect = track.getBoundingClientRect();
    return Math.max(0, Math.min(rect.height, event.clientY - rect.top));
  }

  function showTip(round, y) {
    if (!round) {
      tip.classList.remove("is-visible");
      return;
    }
    tipMeta.textContent = `任务 ${round.round}`;
    tipQuestion.textContent = round.summary || `第 ${round.round} 条输入`;
    tipReply.textContent = round.replySummary || "这一轮还没有 LLM 回复";
    tipReply.classList.toggle("is-empty", !round.replySummary);
    // tip 是导轨列内的卡片（不再向左盖住消息）：y 与轨道同一坐标原点，
    // 只做内边距夹紧，宽度由列宽约束。
    const railHeight = track.clientHeight || rail.clientHeight;
    const halfTip = Math.max(tip.offsetHeight, 0) / 2;
    tip.style.top = `${Math.max(halfTip + 6, Math.min(railHeight - halfTip - 6, y))}px`;
    tip.classList.add("is-visible");
  }

  function scrollInstantly(top) {
    // 拖拽/锚定必须是立即定位：.conversation 上的 scroll-behavior 在这里被
    // 临时屏蔽，否则每次 pointermove 都变成一段动画（表现为「拖不动、跟不上」）。
    const previous = container.style.scrollBehavior;
    container.style.scrollBehavior = "auto";
    container.scrollTop = top;
    container.style.scrollBehavior = previous;
  }

  track.addEventListener("pointerdown", event => {
    if (event.button !== 0) return;
    // 刻度点击（无拖拽）走 click 的精确跳转；这里不起拖拽，也不先按点击
    // 比例滚动一次，避免「跳两下」。
    if (event.target instanceof Element && event.target.closest(".wheel-dash")) {
      track.focus({ preventScroll: true });
      return;
    }
    const box = geometry();
    const y = localY(event);
    setWave(y);
    moved = false;
    dragging = { id: event.pointerId, y, scrollTop: box.scrollTop };
    if (typeof track.setPointerCapture === "function") {
      try { track.setPointerCapture(event.pointerId); } catch { /* ignore */ }
    }
    // 轨道空白处：视口对到点击位置（按内容比例），随后的移动即拖拽。
    const fraction = box.trackHeight > 0 ? y / box.trackHeight : 0;
    scrollInstantly(scrollTopForFraction(fraction, box));
    dragging.scrollTop = container.scrollTop;
    updateViewport();
    event.preventDefault();
    track.focus({ preventScroll: true });
  });

  track.addEventListener("pointermove", event => {
    const y = localY(event);
    setWave(y);
    if (!dragging) {
      showTip(hitAt(y), y);
      return;
    }
    if (dragging && dragging.id === event.pointerId) {
      if (Math.abs(event.clientY - dragging.y) > 3) moved = true;
      const box = geometry();
      // 1:1 跟手：指针走过的轨道比例 = 内容比例。
      const ratio = box.trackHeight > 0 ? (y - dragging.y) / box.trackHeight : 0;
      const maxScroll = Math.max(box.scrollHeight - box.clientHeight, 0);
      scrollInstantly(dragging.scrollTop + ratio * maxScroll);
      updateViewport();
    }
    showTip(hitAt(y), y);
  });

  function endDrag(event) {
    showTip(null, 0);
    if (!dragging) return;
    if (event && dragging.id !== event.pointerId) return;
    dragging = null;
    if (!moved && event) {
      const round = hitAt(localY(event));
      if (round) void jumpToRound(round.round);
    }
  }
  track.addEventListener("pointerup", endDrag);
  track.addEventListener("pointercancel", event => {
    dragging = null;
    setWave(Number.NaN);
    if (event) showTip(null, 0);
  });
  track.addEventListener("pointerleave", () => {
    setWave(Number.NaN);
    showTip(null, 0);
  });
  track.addEventListener("wheel", event => {
    // 轨道上的滚轮直接滚动对话（不改变缩放），手感与普通滚动条一致。
    container.scrollTop += event.deltaY;
    container.dispatchEvent(new Event("scroll"));
    updateViewport();
    event.preventDefault();
  }, { passive: false });
  track.addEventListener("keydown", event => {
    // 键盘导航只作用于用户输入刻度：↑/↓ 相邻一条、PgUp/PgDn 跨 5 条、
    // Home/End 到首/末条、Enter/Space 跳到当前条。
    if (event.key === "ArrowUp") moveActive(-1);
    else if (event.key === "ArrowDown") moveActive(1);
    else if (event.key === "PageUp") moveActive(-PAGE_JUMP);
    else if (event.key === "PageDown") moveActive(PAGE_JUMP);
    else if (event.key === "Home") moveActive(-rounds.length);
    else if (event.key === "End") moveActive(rounds.length);
    else if (event.key === "Enter" || event.key === " ") {
      const round = rounds[Math.max(active, 0)];
      if (round) void jumpToRound(round.round);
      event.preventDefault();
      return;
    }
    else return;
    event.preventDefault();
  });

  // 导轨窗口自己滚：滚动后波浪必须按新的可视坐标重算（不重建刻度）。
  track.addEventListener("scroll", () => { paintWave(waveY); }, { passive: true });

  if (typeof ResizeObserver === "function") {
    const observer = new ResizeObserver(() => refresh());
    observer.observe(container);
    observer.observe(track);
  }

  return {
    // update 兼容旧调用点（模型变化）：几何来自 DOM，模型参数不再参与布局。
    update() { return refresh(); },
    refresh,
    updateViewport,
    scrollToKey(key) {
      const text = String(key ?? "");
      const round = rounds.find(item => item.key === text || (item.messageID && `${KEY_PREFIX}${item.messageID}` === text));
      if (!round) return false;
      return jumpToRound(round.round);
    },
    // setIndex 写入后端全量用户输入索引（payload = SessionInputIndex 的 JSON；
    // 传 null/undefined 退回「窗口内用户行」临时模式）。
    setIndex(payload) {
      if (payload === null || payload === undefined) {
        indexReady = false;
        wheelIndex = { items: [], window: null };
      } else {
        indexReady = true;
        wheelIndex = normalizeInputIndex(payload);
      }
      signature = "";
      return refresh();
    },
    // rounds 返回当前刻度表（宿主做定位编排/诊断）。
    rounds() { return rounds; },
    // locator 暴露定位入口（宿主在外部触发"跳到第 N 条输入"时使用）。
    locate(round) { return jumpToRound(round); }
  };
}
