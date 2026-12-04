// bench-page.mjs —— 渲染/输入/粘贴基准台架的浏览器侧驱动。
//
// 纪律（这份台架的全部价值都在这里）：
//  1. 测的是**生产模块**：createConversationView / createChatView / renderConversationModel
//     以及 styles.css 都是 GUI 实际加载的那几份文件，不复制实现；
//  2. 只在"尚未抽出模块"时复制过期实现，并逐字标注出处行号（`legacy*`），
//     那种拷贝只作为**修改前对照**，一旦抽出模块就改测模块本体；
//  3. 每一帧的耗时用 performance.now() 夹住生产调用序列，并同时统计该帧的
//     强制布局次数（getBoundingClientRect / getComputedStyle）与 innerHTML 写入次数
//     ——耗时是结论，计数是根因，两者必须一起报告。
import { createConversationView } from "/dist/conversation-view.js";
import { createChatView } from "/dist/chat-view.js";
import { mountComposerTemplate } from "/dist/composer-shell.js";

const counters = { rect: 0, computed: 0, innerHTML: 0, setProperty: 0 };
const longTasks = [];

// ── 计装（只数不拦）：把强制布局与 innerHTML 写入按帧记账 ──────────────────
function installCounters() {
  const rect = Element.prototype.getBoundingClientRect;
  Element.prototype.getBoundingClientRect = function patchedRect(...args) {
    counters.rect += 1;
    return rect.apply(this, args);
  };
  const computed = globalThis.getComputedStyle;
  globalThis.getComputedStyle = function patchedComputed(...args) {
    counters.computed += 1;
    return computed.apply(this, args);
  };
  const innerHTML = Object.getOwnPropertyDescriptor(Element.prototype, "innerHTML");
  if (innerHTML?.set && innerHTML?.get) {
    Object.defineProperty(Element.prototype, "innerHTML", {
      configurable: true,
      enumerable: innerHTML.enumerable,
      get: innerHTML.get,
      set(value) {
        counters.innerHTML += 1;
        innerHTML.set.call(this, value);
      }
    });
  }
  // CSS 变量写入：每次都会让整个文档的继承样式失效，是"输入一次就整页重算"的常见来源。
  const cssText = CSSStyleDeclaration.prototype.setProperty;
  CSSStyleDeclaration.prototype.setProperty = function patchedSetProperty(...args) {
    counters.setProperty += 1;
    return cssText.apply(this, args);
  };
}

function resetCounters() {
  counters.rect = 0;
  counters.computed = 0;
  counters.innerHTML = 0;
  counters.setProperty = 0;
}

function observeLongTasks() {
  if (typeof PerformanceObserver !== "function") return;
  try {
    new PerformanceObserver(list => {
      for (const entry of list.getEntries()) {
        longTasks.push({ start: Math.round(entry.startTime * 100) / 100, duration: Math.round(entry.duration * 100) / 100 });
      }
    }).observe({ entryTypes: ["longtask"] });
  } catch {
    // 浏览器不支持 longtask：留空，不伪造数字。
  }
}

// ── 会话内容生成：真实形状（role/content/id），长度按场景参数化 ─────────────
function buildMessages({ count = 140, assistantChars = 620, userChars = 180, firstChars = 0 } = {}) {
  const messages = [];
  for (let index = 0; index < count; index += 1) {
    const user = index % 2 === 0;
    const chars = user ? userChars : assistantChars;
    const body = `第 ${index + 1} 段。` + "内容填充 ".repeat(Math.max(1, Math.round(chars / 5)));
    messages.push({
      id: `m-${index + 1}`,
      role: user ? "user" : "assistant",
      content: body,
      round_id: Math.floor(index / 2) + 1,
      event_seq: index + 1
    });
  }
  if (firstChars > 0 && messages.length > 0) {
    // 超长上下文：把总量堆到指定字符数（模拟百万字符级历史）。
    const lead = Math.floor(firstChars / messages.length);
    for (const message of messages) {
      message.content = message.content + "长文 ".repeat(Math.max(1, Math.floor(lead / 2)));
    }
  }
  return messages;
}

const percentiles = values => {
  if (!values.length) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const at = q => sorted[Math.min(sorted.length - 1, Math.max(0, Math.ceil(q * sorted.length) - 1))];
  const mean = sorted.reduce((sum, value) => sum + value, 0) / sorted.length;
  return { n: sorted.length, p50: at(0.5), p90: at(0.9), p95: at(0.95), p99: at(0.99), max: sorted[sorted.length - 1], mean };
};

// ── 页面装配：把真实 index.html 的 DOM 与真实 composer 模板搬进来 ───────────
let chatView = null;
let conversationView = null;
let elements = null;

async function mountShell() {
  const html = await fetch("/dist/index.html", { cache: "no-store" }).then(response => response.text());
  const parsed = new DOMParser().parseFromString(html, "text/html");
  const shell = document.getElementById("bench-shell");
  shell.innerHTML = parsed.body.innerHTML;
  // 脚本不执行（innerHTML 不跑 <script>），同时把残留的 script 标签清掉，
  // 免得读者以为台架还加载了 app.js。
  shell.querySelectorAll("script").forEach(node => node.remove());
  mountComposerTemplate(document.getElementById("composer"));
  const conversation = document.getElementById("conversation");
  conversation.dataset.sessionId = "bench-session";
  conversation.dataset.targetSessionId = "bench-session";
  const ids = [
    "empty-state", "message-queue", "composer", "composer-status", "send-button",
    "stop-button", "history-bar", "load-history", "latest-history", "prompt"
  ];
  elements = {};
  for (const id of ids) elements[id] = document.getElementById(id);
  conversationView = createConversationView(conversation, {});
  chatView = createChatView(elements, conversationView);
  return { messages: 0 };
}

// renderOnce 走**生产调用序列**（chat-view.renderConversation），返回该帧耗时与计数。
function renderOnce(messages, chat, options = {}) {
  resetCounters();
  const started = performance.now();
  chatView.renderConversation(
    messages,
    chat,
    options.scrollMode || "auto",
    false,
    false,
    false,
    "",
    [],
    Number(options.revision || 0),
    options.streamPhase || "receiving"
  );
  const duration = performance.now() - started;
  return { duration, ...counters };
}

// ── 场景 1：流式帧（TTFT 之后的每帧渲染能力）────────────────────────────────
//
// 每帧 = 一次真实 delta 的形状：最后一条 assistant 的正文增长十几个字符，其余
// 消息对象与正文**完全不共享引用变化**（与 reducer 的行为一致：只有变了的那条
// 是新对象）。这样量出来的就是"这一帧真需要做的活"。
async function runStreamFrames({ count = 140, frames = 30, deltaChars = 13, firstChars = 0 } = {}) {
  const messages = buildMessages({ count, firstChars });
  const chat = { running: true, input_queue: [] };
  // 预热：首帧包含整页插入与首次布局，单独记账，不混进稳态分布。
  const warm = renderOnce(messages, chat, { revision: 1 });
  const { messageRenderCacheStats } = await import("/dist/components.js");
  const cacheBase = messageRenderCacheStats();
  const last = messages[messages.length - 1];
  const samples = [];
  for (let frame = 0; frame < frames; frame += 1) {
    const next = messages.slice();
    next[next.length - 1] = { ...last, content: last.content + "流".repeat(deltaChars) };
    last.content = next[next.length - 1].content;
    const sample = renderOnce(next, chat, { revision: frame + 2 });
    samples.push(sample);
  }
  const rows = document.querySelectorAll("#conversation [data-conversation-key]").length;
  const cacheAfter = messageRenderCacheStats();
  return {
    scenario: "stream",
    messages: count,
    frames,
    rows,
    warmupMs: Math.round(warm.duration * 100) / 100,
    duration: percentiles(samples.map(sample => Math.round(sample.duration * 100) / 100)),
    rectPerFrame: percentiles(samples.map(sample => sample.rect)),
    computedPerFrame: percentiles(samples.map(sample => sample.computed)),
    innerHTMLPerFrame: percentiles(samples.map(sample => sample.innerHTML)),
    // deterministic counters (machine-noise free)
    markdownRendersPerFrame: Math.round(((cacheAfter.misses - cacheBase.misses) / frames) * 100) / 100,
    markdownHitsPerFrame: Math.round(((cacheAfter.hits - cacheBase.hits) / frames) * 100) / 100,
    cacheSize: cacheAfter.size,
    domNodes: document.getElementsByTagName("*").length
  };
}

// runStreamBreakdown 把一帧拆成三段计时：模型构建 / 视图对账 / 队列条。
//
// 与 runStreamFrames 走**同一批生产函数**（renderConversationModel /
// conversationView.render），只是分开计时——用来回答"44ms 到底花在哪一段"，
// 而不是靠猜。
async function runStreamBreakdown({ count = 1050, frames = 20 } = {}) {
  const { renderConversationModel } = await import("/dist/components.js");
  const messages = buildMessages({ count });
  const chat = { running: true, input_queue: [] };
  const conversation = document.getElementById("conversation");
  conversation.dataset.sessionId = `breakdown-${count}`;
  conversation.dataset.targetSessionId = `breakdown-${count}`;
  const renderOptions = revision => ({
    scrollMode: "auto",
    hasMoreHistory: false,
    streaming: true,
    streamPhase: "receiving",
    revision,
    conversationCount: messages.length,
    loading: false
  });
  const model = renderConversationModel(messages, chat, "", null, "receiving");
  conversationView.render(model, renderOptions(1));
  const last = messages[messages.length - 1];
  const samples = [];
  for (let frame = 0; frame < frames; frame += 1) {
    const next = messages.slice();
    next[next.length - 1] = { ...last, content: last.content + "流".repeat(13) };
    last.content = next[next.length - 1].content;
    resetCounters();
    const started = performance.now();
    const built = renderConversationModel(next, chat, "", null, "receiving");
    const modelMs = performance.now() - started;
    const viewStart = performance.now();
    conversationView.render(built, renderOptions(frame + 2));
    const viewMs = performance.now() - viewStart;
    samples.push({
      total: performance.now() - started,
      modelMs,
      viewMs,
      rect: counters.rect,
      computed: counters.computed
    });
  }
  return {
    scenario: "stream-breakdown",
    messages: count,
    rows: document.querySelectorAll(`#conversation [data-conversation-key]`).length,
    total: percentiles(samples.map(sample => Math.round(sample.total * 100) / 100)),
    modelMs: percentiles(samples.map(sample => Math.round(sample.modelMs * 100) / 100)),
    viewMs: percentiles(samples.map(sample => Math.round(sample.viewMs * 100) / 100)),
    rectPerFrame: percentiles(samples.map(sample => sample.rect))
  };
}

// ── 场景 2：击键 → 输入框高度同步 ───────────────────────────────────────────
//
// 生产路径（app.js）在每次 input 事件里做三件事：resizePrompt 量高、写 --composer-h、
// 以及（命中前缀时）发 Suggestions RPC。这里量的是前两件的**布局成本**：同一段
// 文本反复写入 textarea 并同步高度，模拟连续击键。
//
// composer-metrics.js 是本轮抽出的唯一实现；抽出前台架测 legacySyncComposerMetrics
// （逐字复制自 app.js:8617-8634，抽出后即改为测模块本体）。
async function runKeystroke({ typed = 40, baseText = "请帮我核对这段代码的边界条件" } = {}) {
  const prompt = elements.prompt;
  const composer = elements.composer;
  const module_ = await import("/dist/composer-metrics.js").catch(() => null);
  const metrics = module_ ? module_.createComposerMetrics({ prompt, composer }) : null;
  const apply = () => (metrics ? metrics.sync() : legacySyncComposerMetrics({ prompt, composer }));
  prompt.value = baseText;
  apply();
  const samples = [];
  for (let index = 0; index < typed; index += 1) {
    // 换行会让 textarea 长高，这是 resizePrompt 真正需要重算的情形；
    // 普通字符不改变高度，理想实现应当**一次布局都不做**。
    prompt.value = baseText + "字".repeat(index + 1) + (index % 10 === 9 ? "\n" : "");
    resetCounters();
    const started = performance.now();
    apply();
    samples.push({ duration: performance.now() - started, ...counters });
  }
  return {
    scenario: "keystroke",
    typed,
    source: metrics ? "composer-metrics.js" : "legacy(app.js:8617)",
    duration: percentiles(samples.map(sample => Math.round(sample.duration * 1000) / 1000)),
    rectPerKeystroke: percentiles(samples.map(sample => sample.rect)),
    setPropertyPerKeystroke: percentiles(samples.map(sample => sample.setProperty))
  };
}

// legacySyncComposerMetrics 是 app.js 改动前的逐字拷贝（resizePrompt + syncComposerMetrics），
// 仅用于"修改前"对照。app.js 改为 import composer-metrics.js 之后不再走这里。
function legacySyncComposerMetrics({ prompt, composer }) {
  prompt.style.height = "auto";
  prompt.style.height = `${Math.min(prompt.scrollHeight, 180)}px`;
  if (!composer) return;
  document.documentElement.style.setProperty("--composer-h", `${composer.offsetHeight}px`);
}

// ── 场景 3：粘贴大图 → base64（主线程阻塞）─────────────────────────────────
//
// 生产路径（app.js 旧的 fileBase64）：整份读进内存 → 32KB 一段 String.fromCharCode
// 拼接 → 一次性 btoa。这里按同样的形状重放，量"主线程被占住多久"。
// 新实现在 composer-encoding.js（Worker 转换 + 不阻塞回退），存在就一起量。
async function runPaste({ sizes = [100 * 1024, 1 << 20, 2 << 20, 8 << 20] } = {}) {
  const encoding = await import("/dist/composer-encoding.js").catch(() => null);
  const results = [];
  for (const size of sizes) {
    const file = await makeImageFile(size);
    const legacy = await measureLegacyBase64(file);
    const next = encoding ? await measureModuleBase64(encoding, file) : null;
    // bytes 报**实际文件大小**（台架按目标量级造图，压缩率并不由我们控制）。
    results.push({ scenario: "paste", targetBytes: size, bytes: file.size, legacy, next });
  }
  return results;
}

// makeImageFile 生成**真图片**（canvas 编码的 PNG，字节数落在目标量级附近）：
// 用零字节伪造 File 会让 img 解码必然失败，那样量出来的"预览可见"没有意义。
// 像素填伪随机噪点，使 PNG 无法压缩——否则渐变图会被压到目标的几分之一，
// "8MB 图片"其实只有几百 KB，测出来的阻塞时长不成立。
async function makeImageFile(targetBytes) {
  const side = Math.max(8, Math.round(Math.sqrt(targetBytes / 3)));
  const canvas = document.createElement("canvas");
  canvas.width = side;
  canvas.height = side;
  const context = canvas.getContext("2d");
  const image = context.createImageData(side, side);
  let seed = 0x9e3779b9;
  for (let index = 0; index < image.data.length; index += 4) {
    seed = (seed * 1664525 + 1013904223) >>> 0;
    image.data[index] = seed & 0xff;
    image.data[index + 1] = (seed >>> 8) & 0xff;
    image.data[index + 2] = (seed >>> 16) & 0xff;
    image.data[index + 3] = 255;
  }
  context.putImageData(image, 0, 0);
  const blob = await new Promise(resolve => canvas.toBlob(resolve, "image/png"));
  return new File([blob], `bench-${blob.size}.png`, { type: "image/png" });
}

async function measureLegacyBase64(file) {
  resetCounters();
  const started = performance.now();
  const buffer = await file.arrayBuffer();
  const readMs = performance.now() - started;
  const convertStart = performance.now();
  const bytes = new Uint8Array(buffer);
  const chunkSize = 0x8000;
  let binary = "";
  for (let index = 0; index < bytes.length; index += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(index, index + chunkSize));
  }
  const encoded = btoa(binary);
  const convertMs = performance.now() - convertStart;
  return {
    source: "legacy(app.js:5103)",
    totalMs: Math.round((readMs + convertMs) * 100) / 100,
    readMs: Math.round(readMs * 100) / 100,
    convertMs: Math.round(convertMs * 100) / 100,
    base64Chars: encoded.length,
    mainThreadBlockMs: Math.round(convertMs * 100) / 100
  };
}

async function measureModuleBase64(encoding, file) {
  const started = performance.now();
  const encoded = await encoding.fileToBase64(file);
  const totalMs = performance.now() - started;
  return {
    source: "composer-encoding.js",
    totalMs: Math.round(totalMs * 100) / 100,
    mainThreadBlockMs: Math.round((encoding.lastMainThreadBlockMs?.() ?? 0) * 100) / 100,
    base64Chars: String(encoded).length
  };
}

// ── 场景 4：贴图 → 预览可见（本地 blob，200ms 预算）────────────────────────
//
// 只量**本地**这一段：File → objectURL → <img> 解码完成。远端识别不算在里面。
async function runPreview({ bytes = 1 << 20 } = {}) {
  const samples = [];
  let decoded = false;
  for (let round = 0; round < 5; round += 1) {
    const file = await makeImageFile(bytes);
    resetCounters();
    const started = performance.now();
    const url = URL.createObjectURL(file);
    const image = document.createElement("img");
    document.body.appendChild(image);
    image.src = url;
    decoded = await new Promise(resolve => {
      image.onload = () => resolve(true);
      image.onerror = () => resolve(false);
    });
    // 预览的成本必须含**首帧合成**：onload 早于绘制时用户仍看不到图，
    // 所以等到下一次绘制回调才算"可见"。
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    samples.push(Math.round((performance.now() - started) * 100) / 100);
    image.remove();
    URL.revokeObjectURL(url);
  }
  return {
    scenario: "paste-preview",
    bytes,
    decoded,
    urlMs: percentiles(samples),
    note: "本地预览只依赖 Blob；没有磁盘路径参与"
  };
}

// profileModel 只跑"模型构建"这一段（renderConversationModel），供 CPU profile
// 采样用：它回答"46ms 里到底是谁在吃时间"，而不是靠看代码猜。
async function profileModel({ count = 1050, frames = 25 } = {}) {
  const { renderConversationModel } = await import("/dist/components.js");
  const messages = buildMessages({ count });
  const chat = { running: true, input_queue: [] };
  renderConversationModel(messages, chat, "", null, "receiving");
  const last = messages[messages.length - 1];
  const started = performance.now();
  for (let frame = 0; frame < frames; frame += 1) {
    const next = messages.slice();
    next[next.length - 1] = { ...last, content: last.content + "流".repeat(13) };
    last.content = next[next.length - 1].content;
    renderConversationModel(next, chat, "", null, "receiving");
  }
  return { frames, count, elapsedMs: Math.round((performance.now() - started) * 100) / 100 };
}

// ── 对外接口 ───────────────────────────────────────────────────────────────
async function runAll(options = {}) {
  const out = { startedAt: new Date().toISOString(), userAgent: navigator.userAgent, results: [] };
  await mountShell();
  observeLongTasks();
  out.shell = { domNodes: document.getElementsByTagName("*").length };
  out.results.push(await runKeystroke(options.keystroke));
  for (const spec of options.streams || []) out.results.push(await runStreamFrames(spec));
  if (!options.quick) out.results.push(await runStreamBreakdown({ count: 1050, frames: 20 }));
  out.results.push(await runPreview(options.preview));
  out.results.push(...(await runPaste(options.paste)));
  out.longTasks = longTasks;
  return out;
}

installCounters();
globalThis.bench = { runAll, runStreamFrames, runStreamBreakdown, profileModel, runKeystroke, runPaste, runPreview, mountShell, counters };
globalThis.benchReady = true;
