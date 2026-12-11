// CSS 宪法门禁的共享核（非测试文件、不进生产二进制：gui/assets.go 只嵌 *.js/*.html/*.css）。
//
// 缺陷（2026-12-12 子会话管理计划 D12）：宪法里针对 CSS 文本的判据原先散落在各
// *.test.mjs 里，每份各自 readFile("styles.css")、各自抄一份 cssRules 解析器。于是
// 页面模块用模块级常量内联注入的样式（`ensurePageStyles(doc, id, PAGE_CSS)`、
// `createElement("style")` 的 textContent、`<style>` 片段）整体落在扫描范围之外。
//
// 本文件只有两件事，各一份实现：
//   1) 样式源采集：styles.css + 所有模块级 CSS 常量（名字以 CSS / STYLES 结尾）；
//   2) 针对一段 CSS 文本的宪法判据（输入 CSS，输出违规字符串数组）。
// 用例在各 *.test.mjs 里：判据对每种样式源只被调用一遍，styles.css 与内联样式一视同仁。

// ── CSS 文本判据（同一宪法规则只有这一份）────────────────────────────────────

// RULE_PATTERN 只认「选择器 { 声明体 }」（本仓库的样式表没有嵌套规则）。
const RULE_PATTERN = /([^{}]+)\{([^{}]*)\}/g;
const DECLARATION_PATTERN = /(?:^|[;{\s])(?:--)?[A-Za-z][\w-]*\s*:\s*[^;{}]+/;

export function stripCssComments(css) {
  return css.replace(/\/\*[\s\S]*?\*\//g, "");
}

// ruleCount 数「至少有一条声明」的规则块；拿它判断一段文本是不是样式表。
export function ruleCount(css) {
  let count = 0;
  for (const match of stripCssComments(css).matchAll(RULE_PATTERN)) {
    if (DECLARATION_PATTERN.test(match[2])) count += 1;
  }
  return count;
}

// cssRules 把样式表展开成 { 选择器, 声明体 }；@media / @supports 等块内的规则递归展开
// （styles.css 的响应式规则藏在这些块里，不递归就会整体漏判）。
export function cssRules(css) {
  const rules = [];
  walkRules(stripCssComments(css), rules);
  return rules;
}

function walkRules(css, rules) {
  for (const match of css.matchAll(RULE_PATTERN)) {
    const selector = match[1].trim();
    const body = match[2];
    if (selector.startsWith("@")) {
      // @media / @supports / @keyframes：展开块内的规则（keyframes 的帧选择器也照常展开，
      // 它们的声明体同样适用 radius / 颜色判据）。
      walkRules(body, rules);
      continue;
    }
    rules.push({ selector, body });
  }
}

// px 把间距 token 或像素值折成数字；折不了（表达式、auto、百分比）返回 null。
const SPACING_TOKENS = { "var(--sp-1)": 4, "var(--sp-2)": 8, "var(--sp-3)": 12, "var(--sp-4)": 16, "var(--sp-5)": 24 };
export function px(value) {
  const text = String(value).trim();
  if (text === "auto" || text === "0") return 0;
  if (SPACING_TOKENS[text] !== undefined) return SPACING_TOKENS[text];
  const match = text.match(/^(-?\d+(?:\.\d+)?)px$/);
  return match ? Number(match[1]) : null;
}

// marginSides 把声明体里的 margin 展开成四边像素值。
export function marginSides(body) {
  const sides = { top: 0, right: 0, bottom: 0, left: 0 };
  for (const match of body.matchAll(/\bmargin(?:-(top|right|bottom|left))?\s*:\s*([^;]+)/g)) {
    const property = match[1];
    const values = match[2].trim().split(/\s+/);
    if (property) {
      sides[property] = px(values[0]);
      continue;
    }
    const expanded = values.length === 1
      ? [values[0], values[0], values[0], values[0]]
      : values.length === 2
        ? [values[0], values[1], values[0], values[1]]
        : values.length === 3
          ? [values[0], values[1], values[2], values[1]]
          : values;
    sides.top = px(expanded[0]);
    sides.right = px(expanded[1]);
    sides.bottom = px(expanded[2]);
    sides.left = px(expanded[3]);
  }
  return sides;
}

// 宪法 §4.6 / §8 #15：圆角容器的任一侧外边距超过 --sp-2（8px）时，对侧不得为 0。
export function roundedSingleSideMargin(css) {
  const failures = [];
  for (const rule of cssRules(css)) {
    if (!/border-radius\s*:\s*(?!0(?:px)?\s*(?:;|$))/.test(rule.body)) continue;
    const sides = marginSides(rule.body);
    for (const [first, opposite] of [["top", "bottom"], ["left", "right"]]) {
      if (sides[first] > 8 && sides[opposite] === 0) {
        failures.push(`${rule.selector}: margin-${first}=${sides[first]}px, margin-${opposite}=0`);
      }
      if (sides[opposite] > 8 && sides[first] === 0) {
        failures.push(`${rule.selector}: margin-${opposite}=${sides[opposite]}px, margin-${first}=0`);
      }
    }
  }
  return failures;
}

// 主题口径「无黑块」：带圆角的规则块里出现纯黑（描边 / 投影）就是用户读到的「黑外框」。
export function roundedPureBlack(css) {
  const failures = [];
  for (const match of stripCssComments(css).matchAll(RULE_PATTERN)) {
    const selector = match[1].trim().split("\n").pop().trim();
    if (/border-radius/.test(match[2]) && /rgba\(0,\s*0,\s*0/.test(match[2])) {
      failures.push(`带圆角的规则块里出现纯黑：${selector}`);
    }
  }
  return failures;
}

// 宪法 §8 #6：半径走 token，不写裸像素。返回命中清单（计数型判据）。
export function hardcodedRadii(css) {
  const hits = [];
  for (const rule of cssRules(css)) hits.push(...(rule.body.match(/\bborder-radius\s*:\s*[0-9.]+px/g) || []));
  return hits;
}

// motionDeclarations 取出每条 transition / animation 声明。
export function motionDeclarations(css) {
  return cssRules(css)
    .flatMap(rule => [...rule.body.matchAll(/\b((?:transition|animation)(?:-(?:duration|delay|timing-function))?)\s*:\s*([^;]+)/g)]
      .map(match => ({ selector: rule.selector, property: match[1], value: match[2].trim() })));
}

// 宪法 §1.5 / §4.3 / §4.5：不得以布局或离散属性做动画。
export function motionLayoutAnimations(css) {
  const failures = [];
  for (const declaration of motionDeclarations(css)) {
    if (/\b(width|height|top|left|right|bottom|margin|padding|display)\b/.test(declaration.value)) {
      failures.push(`${declaration.selector} 不得以 ${declaration.property} 动画布局/离散属性`);
    }
  }
  return failures;
}

// 宪法 §4.1 / §4.2：transition / animation 只用 token，不写任意时长或裸 easing。
export function motionNonToken(css) {
  const failures = [];
  for (const declaration of motionDeclarations(css)) {
    if (declaration.value === "none") continue;
    if (/\b\d+(?:\.\d+)?m?s\b/.test(declaration.value)) {
      failures.push(`${declaration.selector} 的 ${declaration.property} 含硬编码时长：${declaration.value}`);
    }
    const withoutTokens = declaration.value.replace(/var\([^)]*\)/g, "");
    if (/(^|[\s,])(ease(?:-in|-out|-in-out)?|linear)(?=$|[\s,])/.test(withoutTokens)) {
      failures.push(`${declaration.selector} 的 ${declaration.property} 含裸 easing：${declaration.value}`);
    }
  }
  return failures;
}

// 宪法 §4.5：keyframes 只动画白名单属性。
export function keyframeLayoutAnimations(css) {
  const failures = [];
  const bare = stripCssComments(css);
  const marker = "@keyframes";
  let from = 0;
  for (;;) {
    const start = bare.indexOf(marker, from);
    if (start < 0) break;
    const open = bare.indexOf("{", start);
    if (open < 0) break;
    let depth = 0;
    let end = -1;
    for (let at = open; at < bare.length; at += 1) {
      if (bare[at] === "{") depth += 1;
      if (bare[at] === "}") depth -= 1;
      if (depth === 0) { end = at; break; }
    }
    if (end < 0) break;
    const name = bare.slice(start + marker.length, open).trim();
    const body = bare.slice(open + 1, end);
    for (const match of body.matchAll(/\b(width|height|top|left|right|bottom|margin|padding|display)\s*:/g)) {
      failures.push(`${name} 不得动画布局/离散属性：${match[0]}`);
    }
    from = end + 1;
  }
  return failures;
}

// JUDGES 是「针对 CSS 文本的布尔判据」总表：每项 = 宪法条款 + 唯一实现 + 专管用例。
// 计数型判据（半径基线）不在此表：它对每张表有自己的基线，见 HARDCODED_RADIUS_BASELINES。
export const JUDGES = [
  { id: "rounded-single-side-margin", constitution: "§4.6 / §8#15", judge: roundedSingleSideMargin, gate: "shape-spacing.test.mjs" },
  { id: "rounded-pure-black", constitution: "主题口径·无黑块", judge: roundedPureBlack, gate: "theme.test.mjs" },
  { id: "motion-layout-animation", constitution: "§1.5 / §4.3 / §4.5", judge: motionLayoutAnimations, gate: "motion-contract.test.mjs" },
  { id: "motion-non-token", constitution: "§4.1 / §4.2", judge: motionNonToken, gate: "motion-contract.test.mjs" },
  { id: "keyframe-layout-animation", constitution: "§4.5", judge: keyframeLayoutAnimations, gate: "motion-contract.test.mjs" }
];

// 基线：本仓库已有大量内联样式从未过门禁，这次只收口「新增」——每张表按实测违规
// 数记一个**精确**基线（不是上限）。违规数变了这条断言就红：变多说明新增了违规，
// 变少说明修掉了一条、应把基线同批调小。基线只许收缩，见 inline-styles-constitution.test.mjs。
// 删除里程碑：内联样式并入 styles.css（或其页面迁走）时，对应条目随之删除。
// 键是样式绑定名（sheets 的 name 以「名字」结尾）；styles.css 不在此表（专管用例负责）。
export const HARDCODED_RADIUS_BASELINES = {
  "CONTEXT_USAGE_CSS": 1,
  "EMBED_COMPONENT_CSS": 5,
  "EMBED_SANDBOX_CSS": 5,
  "RIGHT_OVERVIEW_CSS": 2,
  "TELEMETRY_PANEL_CSS": 7,
  "TOOL_RECORD_CSS": 1
};

// 布尔判据的基线：{ 样式绑定名: { 判据 id: 实测条数 } }，语义同上（精确值）。
export const VIOLATION_BASELINES = {
  "EMBED_COMPONENT_CSS": { "rounded-single-side-margin": 1 },
  "EMBED_SANDBOX_CSS": { "rounded-single-side-margin": 1 },
  "CHAT_CSS": { "rounded-single-side-margin": 1 },
  "TELEMETRY_PANEL_CSS": { "motion-layout-animation": 1, "motion-non-token": 2 }
};

// 孤儿样式绑定：导出但没有任何模块注入它（写了却没接线）。只许收缩，每条写明理由与
// 删除里程碑，由用例断言「条目仍然成立（确实无人引用）」。
export const ORPHAN_STYLE_BASELINE = new Map([
  ["context-usage-bar.js:43 CONTEXT_USAGE_CSS", "组件当前全靠行内 style 上色；这份表的接线在前端重建时补回，或随迁移删除。"],
  ["telemetry-panel.js:264 TELEMETRY_PANEL_CSS", "遥测配置面尚未接样式注入；telemetry-panel.test.mjs 仍断言其 reduced-motion 口径，删除前需一并处置。"],
]);

// sheetKey 取样式表对应的基线键：styles.css 用文件名，内联表用绑定名。
export function sheetKey(sheetName) {
  const text = String(sheetName);
  if (text === "styles.css") return text;
  const parts = text.split(" ");
  return parts[parts.length - 1];
}

export function hardcodedRadiusBaseline(sheetName) {
  return HARDCODED_RADIUS_BASELINES[sheetKey(sheetName)] ?? 0;
}

export function violationBaseline(sheetName, judgeId) {
  return VIOLATION_BASELINES[sheetKey(sheetName)]?.[judgeId] ?? 0;
}

// ── 样式源采集 ──────────────────────────────────────────────────────────────

// 模块级样式绑定：名字以 CSS / STYLES 结尾（`PAGE_CSS`、`EMBED_BASE_CSS`、`PAGE_STYLES`）。
const STYLE_BINDING = /^[A-Z][A-Z0-9_]*(?:CSS|STYLES)$/;

// parseStyleSources 从一份 JS 源码里收集模块级样式绑定：名字 → 片段数组。
//   - 模板字面量：取反引号内容，`${…}` 插值抹成空串（插值不是本仓库的样式口径）；
//   - 字符串数组：拼接数组里的字符串字面量（`PAGE_STYLES` 的 [id, css] 表也走这条，
//     但它引用的是别的绑定，靠 resolveBinding 再折一次）；
//   - 标识符 / `A + B`：按名字递归折。
// 解析不了（函数、对象字面量等）的绑定直接跳过：它不是样式表。
function parseStyleSources(file, source, bindings) {
  const pattern = /(?:^|\n)[ \t]*(?:export\s+)?const\s+([A-Za-z_$][\w$]*)\s*=\s*/g;
  for (const match of source.matchAll(pattern)) {
    const name = match[1];
    if (!STYLE_BINDING.test(name)) continue;
    const parts = parseInitializer(source, match.index + match[0].length);
    if (!parts) continue;
    const line = source.slice(0, match.index).split("\n").length;
    bindings.set(name, { file, name, line, parts });
  }
}

// parseInitializer 解析一个样式绑定的初始化表达式；返回片段数组（字符串或引用）。
function parseInitializer(source, offset) {
  let at = skipSpace(source, offset);
  const parts = [];
  for (;;) {
    at = skipSpace(source, at);
    const ch = source[at];
    if (ch === "`") {
      const { text, end } = readTemplate(source, at);
      parts.push({ text });
      at = end;
    } else if (ch === '"' || ch === "'") {
      const { text, end } = readQuoted(source, at);
      parts.push({ text });
      at = end;
    } else if (ch === "[") {
      const { text, end } = readArray(source, at);
      parts.push({ text });
      at = end;
    } else if (ch && /[A-Za-z_$]/.test(ch)) {
      const name = readIdentifier(source, at);
      parts.push({ ref: name });
      at += name.length;
    } else {
      return null;
    }
    at = skipSpace(source, at);
    if (source[at] === "+") { at += 1; continue; }
    break;
  }
  return parts.length ? parts : null;
}

function skipSpace(source, at) {
  while (at < source.length && /\s/.test(source[at])) at += 1;
  return at;
}

function readIdentifier(source, at) {
  let end = at;
  while (end < source.length && /[\w$]/.test(source[end])) end += 1;
  return source.slice(at, end);
}

// readTemplate 读一个模板字面量：转义保留、`${…}` 抹成空串。
function readTemplate(source, at) {
  let cursor = at + 1;
  let text = "";
  while (cursor < source.length) {
    const ch = source[cursor];
    if (ch === "\\") { text += source[cursor + 1] ?? ""; cursor += 2; continue; }
    if (ch === "`") return { text, end: cursor + 1 };
    if (ch === "$" && source[cursor + 1] === "{") {
      cursor = skipBalanced(source, cursor + 1, "{", "}");
      continue;
    }
    text += ch;
    cursor += 1;
  }
  return { text, end: cursor };
}

function readQuoted(source, at) {
  const quote = source[at];
  let cursor = at + 1;
  let text = "";
  while (cursor < source.length) {
    const ch = source[cursor];
    if (ch === "\\") { text += source[cursor + 1] ?? ""; cursor += 2; continue; }
    if (ch === quote) return { text, end: cursor + 1 };
    text += ch;
    cursor += 1;
  }
  return { text, end: cursor };
}

// readArray 读一个数组字面量的字符串项（`PAGE_STYLES` 的 [id, css] 表）。
function readArray(source, at) {
  const end = skipBalanced(source, at, "[", "]");
  const body = source.slice(at + 1, end - 1);
  let text = "";
  for (const match of body.matchAll(/"([^"\\]*(?:\\.[^"\\]*)*)"|'([^'\\]*(?:\\.[^'\\]*)*)'|`([^`]*)`/g)) {
    text += match[1] ?? match[2] ?? match[3] ?? "";
  }
  return { text, end };
}

function skipBalanced(source, at, open, close) {
  let depth = 0;
  for (let cursor = at; cursor < source.length; cursor += 1) {
    const ch = source[cursor];
    if (ch === "\\") { cursor += 1; continue; }
    if (ch === open) depth += 1;
    else if (ch === close) {
      depth -= 1;
      if (depth === 0) return cursor + 1;
    }
  }
  return source.length;
}

// resolveBinding 把片段折成 CSS 文本；引用的绑定没定义时按空串算。
function resolveBinding(name, bindings, seen = new Set()) {
  const binding = bindings.get(name);
  if (!binding || seen.has(name)) return "";
  seen.add(name);
  return binding.parts
    .map(part => ("text" in part ? part.text : resolveBinding(part.ref, bindings, seen)))
    .join("");
}

// collectInlineSheets 从「文件名 → 源码」表里收集全部模块级样式表。
// 返回 sheets（name / file / line / css）与 orphans（绑定名在全部源码里只出现在定义处，
// 即写了却没人引用——提取器或代码本身漏了接线的信号）。
export function collectInlineSheets(sources) {
  const bindings = new Map();
  for (const [file, source] of Object.entries(sources)) parseStyleSources(file, source, bindings);
  const sheets = [];
  const orphans = [];
  for (const [name, binding] of bindings) {
    const css = resolveBinding(name, bindings);
    if (!ruleCount(css)) continue;
    sheets.push({ name: `${binding.file}:${binding.line} ${name}`, file: binding.file, line: binding.line, css, binding: name });
    let mentions = 0;
    for (const source of Object.values(sources)) {
      for (const found of source.matchAll(new RegExp(`\\b${name}\\b`, "g"))) mentions += 1;
    }
    if (mentions <= 1) orphans.push(`${binding.file}:${binding.line} ${name}`);
  }
  sheets.sort((a, b) => (a.name < b.name ? -1 : 1));
  return { sheets, orphans };
}

// allCssSheets 采集全部样式源：styles.css 加每个非测试模块的内联样式常量。
export async function allCssSheets() {
  const { readFile, readdir } = await import("node:fs/promises");
  const dir = new URL("./", import.meta.url);
  const names = (await readdir(dir)).filter(name => name.endsWith(".js")).sort();
  const sources = {};
  for (const name of names) sources[name] = await readFile(new URL(`./${name}`, import.meta.url), "utf8");
  const inline = collectInlineSheets(sources);
  const sheets = [
    { name: "styles.css", file: "styles.css", line: 1, css: await readFile(new URL("./styles.css", import.meta.url), "utf8") },
    ...inline.sheets
  ];
  return { sheets, orphans: inline.orphans };
}

// judgeAll 对每张样式表跑每条布尔判据，按表与判据的基线比对，返回超基线的违规。
export function judgeAll(sheets) {
  const failures = [];
  for (const sheet of sheets) {
    // styles.css 的判据由现有专管用例（style-baseline / shape-spacing / motion-contract /
    // theme）负责；本门禁只补「内联样式」这一块盲区，避免同一张表被两处判据重复维护。
    if (sheet.name === "styles.css") continue;
    for (const { id, judge } of JUDGES) {
      const hits = judge(sheet.css);
      const baseline = violationBaseline(sheet.name, id);
      if (hits.length !== baseline) {
        const verb = hits.length > baseline ? `${hits.length} 处超过基线 ${baseline}` : `${hits.length} 处少于基线 ${baseline}（修掉了一条，请把基线调小）`;
        failures.push(`[${sheet.name}] ${id}: ${verb}：${hits.join("、")}`);
      }
    }
  }
  return failures;
}

// judgeHardcodedRadii 对每张表数裸像素半径，与它的精确基线比对。
export function judgeHardcodedRadii(sheets) {
  const failures = [];
  for (const sheet of sheets) {
    if (sheet.name === "styles.css") continue;
    const hits = hardcodedRadii(sheet.css);
    const baseline = hardcodedRadiusBaseline(sheet.name);
    if (hits.length !== baseline) {
      const verb = hits.length > baseline ? `${hits.length} 处超过基线 ${baseline}` : `${hits.length} 处少于基线 ${baseline}（修掉了一条，请把基线调小）`;
      failures.push(`[${sheet.name}] hardcoded-radius: ${verb}：${hits.join("、")}`);
    }
  }
  return failures;
}
