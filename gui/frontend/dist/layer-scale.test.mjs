// 层叠阶梯（z-index 的唯一事实）的守卫用例。
//
// 背景（2026-10-30）：跨组件的 z-index 长期是随手写的数字（0/1/2/3/4/6/8/10/20/30/
// 40/90/96/100/120/130/140 共 143 处），于是真的判反了三处——光标提示(90)在模态(100)
// 之下、toast(30)被下拉菜单(40/96)与提示层压住、会话轮盘的悬停摘要(6)输给就地浮层(8)。
// 这类问题不是"调参"，是**选错了层**；所以判据从"每个组件自己写一个数"收敛到 styles.css
// `:root` 里的一张表，并由这三组用例守住。
//
//   1) 表本身：名字、数值、严格递增 —— 数值就是契约，改它必须同时改这里与注释。
//   2) 引用面：styles.css 与本目录所有组件 CSS（含 JS 模板里的）只能用 var(--layer-*)
//      不许再出现裸数字（否则下一处判反又只能靠肉眼发现）。
//   3) 关键叠放关系：把三处判反的"谁压谁"钉成断言（提示 > 模态、toast 最高、
//      悬停提示 > 就地浮层、可拖拽接缝 > 顶栏 > 粘性表头）。
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";

const DIST = fileURLToPath(new URL("./", import.meta.url));
const read = (name) => readFileSync(new URL(`./${name}`, import.meta.url), "utf8");
const STYLES = read("styles.css");

// 阶梯的契约值：**这不是快照**：它是"谁压谁"的语义，改一个数就是改一次叠放行为，
// 所以必须连注释（styles.css 的阶梯说明）与这里的断言一起改。
const LADDER = [
  ["--layer-behind", -1],
  ["--layer-base", 0],
  ["--layer-local-1", 1],
  ["--layer-local-2", 2],
  ["--layer-local-3", 3],
  ["--layer-local-4", 4],
  ["--layer-sticky", 10],
  ["--layer-nav", 20],
  ["--layer-panel-seam", 24],
  ["--layer-inflow", 40],
  ["--layer-hint", 60],
  ["--layer-menu", 90],
  ["--layer-modal", 100],
  ["--layer-modal-nested", 120],
  ["--layer-modal-deep", 130],
  ["--layer-tooltip", 140],
  ["--layer-toast", 150],
  ["--layer-window", 160]
];

// SEMANTIC —— 跨组件的那一段（--layer-sticky）；--layer-local-* 只在一个容器里
// 有意义，参与跨组件比较是误用，所以单独列出来。
const SEMANTIC_FLOOR = 10;

function stripComments(css) {
  return css.replace(/\/\*[\s\S]*?\*\//g, "");
}

function cssRules(css) {
  const bare = stripComments(css);
  const rules = [];
  for (const match of bare.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const selector = match[1].trim();
    if (selector.startsWith("@")) continue;
    rules.push({ selector, body: match[2] });
  }
  return rules;
}

const ROOT = (() => {
  const bare = stripComments(STYLES);
  const match = bare.match(/:root\s*\{([\s\S]*?)\n\}/);
  assert.ok(match, "styles.css 必须有浅层 :root 块（阶梯定义在这里）");
  return match[1];
})();

const LAYER_VALUES = (() => {
  const table = new Map();
  for (const match of ROOT.matchAll(/(--layer-[a-z0-9-]+)\s*:\s*(-?\d+)\s*;/g)) {
    assert.equal(table.has(match[1]), false, `${match[1]} 在 :root 里只能声明一次`);
    table.set(match[1], Number(match[2]));
  }
  return table;
})();

function layerOf(token) {
  assert.ok(LAYER_VALUES.has(token), `${token} 必须在 :root 的阶梯里声明`);
  return LAYER_VALUES.get(token);
}

// zIndexOf 取某条规则的 z-index 原文：同一个选择器可能有好几条规则（几何 / 状态 /
// 叠放各写一条），所以按"精确匹配优先 + 这条规则里真的有 z-index"来挑。
function zIndexOf(css, selector) {
  const rules = cssRules(css);
  const exact = rules.filter(rule => rule.selector === selector);
  const pool = exact.length ? exact : rules.filter(rule => rule.selector.includes(selector));
  assert.ok(pool.length, `找不到规则 ${selector}`);
  const hit = pool.find(rule => /z-index\s*:/.test(rule.body));
  assert.ok(hit, `${selector} 娌℃湁 z-index锛堝€欓€?${pool.length} 鏉¤鍒欓噷閮芥病鏈夛級`);
  const match = hit.body.match(/z-index\s*:\s*([^;}]+)/);
  return match[1].trim();
}

function tokenOfDeclaration(value) {
  const match = value.match(/^var\((--layer-[a-z0-9-]+)\)$/);
  assert.ok(match, `z-index 只许引用阶梯 token，实际是 ${value}`);
  return match[1];
}

// 鈹€鈹€ 1. 琛ㄦ湰韬?鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€

test("层叠阶梯：8 个语义层各声明一次，数值严格递增（数值即契约）", () => {
  for (const [token, value] of LADDER) {
    assert.equal(LAYER_VALUES.get(token), value, `${token} 的契约值是 ${value}`);
  }
  assert.equal(
    LAYER_VALUES.size,
    LADDER.length,
    `阶梯里多声明了 token：${[...LAYER_VALUES.keys()].filter(key => !LADDER.some(([token]) => token === key))}`
  );

  let previous = Number.NEGATIVE_INFINITY;
  for (const [token, value] of LADDER) {
    assert.ok(value > previous, `${token}(${value}) 必须严格大于上一层(${previous})`);
    previous = value;
  }

  // 跨组件的一段（--layer-sticky）不许落在 0..9 的局部带里，也不许出现并列。
  const semantic = LADDER.filter(([, value]) => value >= SEMANTIC_FLOOR);
  assert.equal(new Set(semantic.map(([, value]) => value)).size, semantic.length, "语义层不许并列");
  for (const [token, value] of LADDER) {
    if (value >= SEMANTIC_FLOOR) continue;
    assert.ok(!/--layer-(nav|inflow|hint|menu|modal|tooltip|toast|window|panel-seam|sticky)/.test(token), `${token} 不该落到局部带`);
  }
});

// 鈹€鈹€ 2. 寮曠敤闈?鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€鈹€

test("styles.css 的每一处 z-index 都引用阶梯，不再有裸数字", () => {
  const offenders = [...stripComments(STYLES).matchAll(/z-index\s*:\s*([^;}]+)/g)]
    .map(match => match[1].trim())
    .filter(value => !/^var\(--layer-[a-z0-9-]+\)$/.test(value));
  assert.deepEqual(offenders, [], "裸数字 z-index 一律换成 var(--layer-*)：层由语义决定，不由手感决定");
});

test("组件 CSS（含 JS 模板里的）也只引用阶梯：允许字面回退，不许裸数字", () => {
  const files = readdirSync(DIST).filter(name => name.endsWith(".js") && !name.endsWith(".test.mjs"));
  const offenders = [];
  for (const name of files) {
    const source = readFileSync(new URL(`./${name}`, import.meta.url), "utf8");
    for (const match of source.matchAll(/z-index\s*:\s*([^;}"']+)/g)) {
      const value = match[1].trim();
      if (/^var\(--layer-[a-z0-9-]+(,\s*-?\d+)?\)$/.test(value)) continue;
      offenders.push(`${name}: z-index: ${value}`);
    }
  }
  assert.deepEqual(offenders, [], "看板等组件 CSS 也走同一张表（回退值写在 var() 的第二个参数里）");
});

test("每个被引用的 token 都在阶梯里（写错名字会静默变成 auto）", () => {
  const used = new Set();
  const walk = (css) => {
    for (const match of stripComments(css).matchAll(/var\((--layer-[a-z0-9-]+)(?:,[^)]*)?\)/g)) used.add(match[1]);
  };
  walk(STYLES);
  for (const name of readdirSync(DIST).filter(entry => entry.endsWith(".js") && !entry.endsWith(".test.mjs"))) {
    walk(readFileSync(new URL(`./${name}`, import.meta.url), "utf8"));
  }
  assert.ok(used.size > 0, "至少要有一处引用");
  for (const token of used) {
    assert.ok(LAYER_VALUES.has(token), `${token} 未在 :root 中声明（层阶梯只有一处来源）`);
  }
});

// ── 3. 关键叠放关系（三处判反过的都在这里）────────────────────────────────────

test("曾经判反的三处：光标提示在模态之上、toast 最高、悬停提示高于就地浮层", () => {
  const tooltip = layerOf(tokenOfDeclaration(zIndexOf(STYLES, ".ui-tooltip")));
  const modal = layerOf(tokenOfDeclaration(zIndexOf(STYLES, ".modal")));
  const toast = layerOf(tokenOfDeclaration(zIndexOf(STYLES, ".toast")));
  const menu = layerOf(tokenOfDeclaration(zIndexOf(STYLES, ".session-menu")));
  const inflow = layerOf(tokenOfDeclaration(zIndexOf(STYLES, ".inline-suggestions")));

  assert.ok(tooltip > modal, `光标提示(${tooltip}) 必须在模态(${modal}) 之上：模态里的 title 也要看得见`);
  assert.ok(toast > tooltip, "一次性反馈是应用内最高层：不许被提示压住");
  assert.ok(menu < modal, "下拉菜单在模态之下：模态开着时菜单先关，不能穿到上面");
  // 导览轨自 2026-10-31 起是流内固定宽列（.conversation-body 的 flex 兄弟），不再覆盖在
  // 对话之上，因此不参与层叠、也没有 z-index：旧的 absolute + --layer-hint 口径随浮层一起
  // 废弃。这里守住新口径——导轨在流内（relative），且整组规则没有 z-index。
  // 2026-12-11 右栏页面体系重构 D6 显式改变定位语义：导览轨改为工作区左侧、
  // 垂直居中、位置固定（.conversation-wheel 用 position:absolute；fixed 同样
  // 认可），旧“必须是 relative 流内列”的断言随旧形态退场；层叠口径不变——
  // 整组规则仍不得出现 z-index。
  assert.ok(inflow < menu, "就地浮层（队列面板 / 输入建议 / 权限菜单）低于下拉菜单与模态");
  const wheelRules = cssRules(STYLES).filter(rule => /\.conversation-wheel\b/.test(rule.selector));
  assert.ok(wheelRules.length > 0, "找不到导览轨的 CSS 规则");
  for (const rule of wheelRules) {
    assert.ok(
      !/z-index\s*:/.test(rule.body),
      `导览轨已改流内列，不应再有 z-index：${rule.selector.trim()} ${rule.body}`
    );
  }
  assert.ok(
    wheelRules.some(rule => /position\s*:\s*(?:absolute|fixed|relative)/.test(rule.body)),
    "导览轨必须是定位宿主（position: absolute / fixed，允许 relative），且整组规则不得有 z-index"
  );
});

test("面板骨架：可拖拽接缝 > 顶栏 > 粘性表头 > 内容", () => {
  const seam = layerOf(tokenOfDeclaration(zIndexOf(STYLES, ".panel-divider")));
  const nav = layerOf(tokenOfDeclaration(zIndexOf(STYLES, ".topbar")));
  const sticky = layerOf(tokenOfDeclaration(zIndexOf(STYLES, ".work-grid-head")));
  assert.ok(seam > nav, "接缝是把手：上半截被顶栏吃掉就拖不动了");
  assert.ok(nav > sticky, "顶栏压在面板内的粘性表头之上");

  // 面板内所有粘性表头共用一层：五个组件各写一个数，正是这次要收掉的东西。
  const stickyRules = cssRules(STYLES).filter(rule => /position\s*:\s*sticky/.test(rule.body) && /z-index\s*:/.test(rule.body));
  assert.ok(stickyRules.length >= 5, "粘性表头不止一处，正好用来验证它们共用一层");
  for (const rule of stickyRules) {
    const value = rule.body.match(/z-index\s*:\s*([^;}]+)/)[1].trim();
    assert.match(value, /^var\(--layer-sticky\)$/, `${rule.selector.trim()} 的 z-index 应为 --layer-sticky，实际：${value}`);
  }
});

test("就地浮层共用一层：输入建议 / composer 选择器 / 队列面板", () => {
  for (const selector of [".inline-suggestions", ".composer-file-picker", ".message-queue-host"]) {
    const token = tokenOfDeclaration(zIndexOf(STYLES, selector));
    assert.equal(token, "--layer-inflow", `${selector} 属于"就地展开的浮层"那一层`);
  }
});

test("离屏挂载台永远在内容之后（-1），不靠 DOM 顺序", () => {
  const token = tokenOfDeclaration(zIndexOf(STYLES, ".html-embed-mount"));
  assert.equal(token, "--layer-behind");
  assert.ok(layerOf(token) < layerOf("--layer-base"));
});

test("�Ի����ݲ��Գ�һ�㣺ɳ�� iframe �� z-index Խ�����Ի�����ѹ����������", () => {
  // �¹��ֳ���seelex-html ��ɳ�俨Ƭ��iframe ���Զ�λ��z-index:auto���ǵ���
  // ���Զ�λ�� .composer �ϡ���������ֵ��������**�Ի�������û�в�**����
  // .conversation ֮ǰ��û�� position Ҳû�� z-index���ڲ��κβ㼶��ֱ����
  // ��������ͬһ���������ﰴ DOM ˳����������
  assert.equal(tokenOfDeclaration(zIndexOf(STYLES, ".conversation")), "--layer-base");
  assert.match(STYLES, /\.conversation\s*\{[^}]*isolation:\s*isolate/s, "�Ի���Ҫ����ɶ�������������");
  assert.equal(tokenOfDeclaration(zIndexOf(STYLES, ".composer")), "--layer-inflow");
  assert.ok(
    layerOf("--layer-inflow") > layerOf("--layer-base"),
    "������������ڶԻ����ݲ�"
  );
});
