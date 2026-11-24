import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  SPRING_PRESETS,
  dampingRatio
} from "./spring-motion.js";
import {
  MOTION_DRAG_GUARD_MS,
  MOTION_ENTER_MS,
  MOTION_EXIT_MS,
  MOTION_FEEDBACK_MS,
  MOTION_ONE_SHOT_MS,
  MOTION_SLOW_MS,
  MOTION_STATE_MS,
  markEntering,
  viewVisibilityIntent
} from "./motion.js";

const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");

function rootBlock() {
  const match = css.match(/:root\s*\{[\s\S]*?\n\}/);
  assert.ok(match, "styles.css 必须保留浅色 :root token 基座");
  return match[0];
}

function cssRules(source) {
  const bare = source.replace(/\/\*[\s\S]*?\*\//g, "");
  const rules = [];
  for (const match of bare.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    rules.push({ selector: match[1].trim(), body: match[2] });
  }
  return rules;
}

function motionDeclarations() {
  return cssRules(css)
    .flatMap(rule => [...rule.body.matchAll(/\b((?:transition|animation)(?:-(?:duration|delay|timing-function))?)\s*:\s*([^;]+)/g)]
      .map(match => ({ selector: rule.selector, property: match[1], value: match[2].trim() })));
}

test("motion token：宪法时长、缓动、stagger 只由 :root 单一供源", () => {
  const root = rootBlock();
  const expected = {
    "--duration-micro": "100ms",
    "--duration-fast": "150ms",
    "--duration-normal": "250ms",
    "--duration-slow": "400ms",
    "--duration-slower": "600ms",
    "--duration-shimmer": "1.8s",
    "--motion-stagger": "40ms",
    "--motion-sequence-max": "500ms"
  };
  for (const [token, value] of Object.entries(expected)) {
    assert.match(root, new RegExp(`${token}:\\s*${value.replace(".", "\\.")}\\s*;`), `${token} 必须为 ${value}`);
  }
  for (const token of ["--ease-out", "--ease-in", "--ease-in-out", "--ease-linear"]) {
    assert.match(root, new RegExp(`${token}:\\s*[^;]+;`), `${token} 必须在 :root 定义`);
  }
});

test("入场动画的兜底超时必须 cancel，不能留下 opacity:0 的 fill 帧", async () => {
  let cancelled = 0;
  const classes = new Set();
  const element = {
    classList: {
      add: name => classes.add(name),
      remove: name => classes.delete(name)
    },
    addEventListener() {},
    animate() {
      return {
        finished: new Promise(() => {}),
        cancel() { cancelled += 1; }
      };
    }
  };
  assert.equal(markEntering(element, "is-entering-row", 0), true);
  await new Promise(resolve => setTimeout(resolve, 5));
  assert.equal(classes.has("is-entering-row"), false);
  assert.equal(cancelled, 1);
});

test("motion token：旧 --dur-* 只作为新 token 的 alias", () => {
  const root = rootBlock();
  const aliases = {
    "--dur-fast": "--duration-fast",
    "--dur-med": "--duration-normal",
    "--dur-slow": "--duration-slow"
  };
  for (const [legacy, canonical] of Object.entries(aliases)) {
    assert.match(root, new RegExp(`${legacy}:\\s*var\\(${canonical}\\)\\s*;`), `${legacy} 只能是 ${canonical} 的 alias`);
    assert.doesNotMatch(root, new RegExp(`${legacy}:\\s*[0-9.]+m?s\\s*;`), `${legacy} 不得保留第二份数值`);
  }
});

test("motion contract：不出现通用 spinner、3D 旋转或布局属性动画", () => {
  assert.doesNotMatch(css, /runtime-spin/, "对话尾部不得保留通用 spinner keyframe");
  assert.doesNotMatch(css, /rotate(?:X|Y|Z)\s*\(|rotate3d\s*\(/i, "禁止 3D/翻转式状态动画");
  assert.doesNotMatch(css, /perspective\s*:/i, "禁止为普通状态变化引入 3D perspective");
  for (const declaration of motionDeclarations()) {
    assert.doesNotMatch(
      declaration.value,
      /\b(width|height|top|left|right|bottom|margin|padding|display)\b/,
      `${declaration.selector} 不得以 ${declaration.property} 动画布局/离散属性`
    );
  }
});

test("motion contract：所有 transition/animation 使用 token，不写任意时长或裸 easing", () => {
  for (const declaration of motionDeclarations()) {
    if (declaration.value === "none") continue;
    assert.doesNotMatch(
      declaration.value,
      /\b\d+(?:\.\d+)?m?s\b/,
      `${declaration.selector} 的 ${declaration.property} 含硬编码时长：${declaration.value}`
    );
    const withoutTokens = declaration.value.replace(/var\([^)]*\)/g, "");
    assert.doesNotMatch(
      withoutTokens,
      /(^|[\s,])(ease(?:-in|-out|-in-out)?|linear)(?=$|[\s,])/,
      `${declaration.selector} 的 ${declaration.property} 含裸 easing：${declaration.value}`
    );
  }
});

test("motion contract：工具名文字 shimmer 是唯一 1.8s、linear 的局部循环", () => {
  const shimmer = css.match(/@keyframes\s+loading-text-shimmer\s*\{([\s\S]*?)\n\}/);
  assert.ok(shimmer, "必须存在唯一文字 shimmer");
  assert.match(shimmer[1], /background-position:/);
  assert.doesNotMatch(shimmer[1], /\b(width|height|top|left|right|bottom|margin|padding|display)\s*:/);
  assert.match(css, /animation:\s*loading-text-shimmer\s+var\(--duration-shimmer\)\s+var\(--ease-linear\)/);
  assert.equal((css.match(/@keyframes\s+loading-text-shimmer/g) || []).length, 1);
  assert.doesNotMatch(css, /\.tool-run-activity/);
});

test("motion contract：shimmer 只在可读文字上叠加亮光，不把整段文字变透明", () => {
  const base = css.match(/\.loading-shimmer,\s*\.tool-run\.is-running > \.tool-call-summary \.tool-call-name\s*\{([^}]*)\}/);
  assert.ok(base, "文字 shimmer 必须保留稳定底色层");
  assert.doesNotMatch(base[1], /color:\s*transparent/, "底层文字不得透明");
  assert.doesNotMatch(base[1], /-webkit-text-fill-color:\s*transparent/, "底层文字不得被透明填充");

  const overlay = css.match(/\.loading-shimmer::after,\s*\.tool-run\.is-running > \.tool-call-summary \.tool-call-name::after\s*\{([^}]*)\}/);
  assert.ok(overlay, "亮光必须由独立伪元素叠加");
  assert.match(overlay[1], /background-clip:\s*text/, "亮光必须裁切为字形，不能出现矩形白带");
  assert.match(overlay[1], /-webkit-text-fill-color:\s*transparent/, "亮光层只保留文字蒙版");
  assert.match(overlay[1], /linear-gradient\([\s\S]*transparent[\s\S]*var\(--shimmer-highlight\)[\s\S]*transparent/, "亮光两端必须透明，不能出现暗色扫尾");
  assert.doesNotMatch(overlay[1], /\b(?:width|height|left|right|mix-blend-mode)\s*:/, "亮光不得退化为矩形滤镜或独立色带");
  assert.doesNotMatch(overlay[1], /var\(--muted\)/, "亮光渐变不得混入会遮字的暗色");
  assert.match(css, /\.loading-shimmer::after\s*\{[^}]*content:\s*attr\(data-shimmer-text\)/s);
  assert.match(css, /\.tool-run\.is-running > \.tool-call-summary \.tool-call-name::after\s*\{[^}]*content:\s*attr\(data-tool-label\)/s);
  assert.doesNotMatch(css, /\.tool-run\.is-running \.tool-call-name/, "父工具域运行态不得让已完成子工具继承 shimmer");
});

test("motion contract：reduced-motion 保留静态活动线与焦点终态", () => {
  const reduced = css.match(/@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{([\s\S]*?)\n\}/g)?.join("\n") || "";
  assert.match(reduced, /\.loading-shimmer/);
  assert.match(reduced, /animation:\s*none/);
  assert.match(css, /:focus-visible/);
  assert.doesNotMatch(reduced, /outline:\s*none/, "reduced-motion 不得移除焦点可见性");
  assert.match(css, /\.trajectory-row:focus-visible\s*\{[^}]*outline:\s*1px solid var\(--focus-ring\)/s);
});

test("motion contract：keyframes 只动画白名单属性，不移动布局", () => {
  const bare = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const marker = "@keyframes";
  let from = 0;
  while (true) {
    const start = bare.indexOf(marker, from);
    if (start < 0) break;
    const open = bare.indexOf("{", start);
    assert.ok(open > start, "@keyframes 必须有声明体");
    let depth = 0;
    let end = -1;
    for (let index = open; index < bare.length; index += 1) {
      if (bare[index] === "{") depth += 1;
      if (bare[index] === "}") depth -= 1;
      if (depth === 0) {
        end = index;
        break;
      }
    }
    assert.ok(end > open, "@keyframes 声明体必须闭合");
    const name = bare.slice(start + marker.length, open).trim();
    const body = bare.slice(open + 1, end);
    assert.doesNotMatch(
      body,
      /\b(width|height|top|left|right|bottom|margin|padding|display)\s*:/,
      `${name} 不得动画布局/离散属性`
    );
    from = end + 1;
  }
});

test("motion contract：JS 兜底时长与 CSS token 同名同值，交互节奏固定", async () => {
  assert.deepEqual(
    {
      MOTION_FEEDBACK_MS,
      MOTION_STATE_MS,
      MOTION_ENTER_MS,
      MOTION_SLOW_MS,
      MOTION_ONE_SHOT_MS
    },
    {
      MOTION_FEEDBACK_MS: 100,
      MOTION_STATE_MS: 150,
      MOTION_ENTER_MS: 250,
      MOTION_SLOW_MS: 400,
      MOTION_ONE_SHOT_MS: 500
    }
  );
  assert.equal(MOTION_EXIT_MS, MOTION_STATE_MS);
  assert.equal(MOTION_DRAG_GUARD_MS, 300);
  assert.match(css, /\.app-shell button:active[\s\S]*?transition-duration:\s*var\(--duration-micro\)/);
  assert.doesNotMatch(css, /@keyframes\s+(tooltip-in|view-enter|view-exit|card-draw|pane-draw)/);
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  assert.match(app, /animateSpring\(el, "state"/);
  assert.match(app, /animateSpring\(card, "enter"/);
  assert.match(app, /animateSpring\(card, "exit"/);
  assert.match(app, /animateSpring\(panel, "enter"/);
  assert.match(app, /animateSpring\(panel, "exit"/);
});

test("视图弹簧结束后释放 fill 层，避免 WebView2 缓存旧空白帧", async () => {
  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  const start = app.indexOf("function setAnimatedViewVisibility");
  const end = app.indexOf("function syncSessionChrome", start);
  assert.ok(start >= 0 && end > start, "必须找到视图可见性状态机");
  const section = app.slice(start, end);
  assert.match(
    section,
    /animateSpring\(panel,\s*"enter",[\s\S]*?\{\s*fill:\s*"none"\s*\}/,
    "进入动画结束后必须回到元素自身的终态，不能留下 fill:both 合成层",
  );
  assert.match(
    section,
    /animation\?\.cancel\?\.\(\)/,
    "退出动画落 hidden 前必须取消 fill，避免旧帧继续占据合成层",
  );
});

test("视图动效只作用于真正进入或退出的区域", async () => {
  assert.equal(viewVisibilityIntent({ visible: true, hidden: true, exiting: false }), "enter");
  assert.equal(viewVisibilityIntent({ visible: true, hidden: false, exiting: true }), "enter");
  assert.equal(viewVisibilityIntent({ visible: true, hidden: false, exiting: false }), "settle");
  assert.equal(viewVisibilityIntent({ visible: false, hidden: false, exiting: false }), "exit");
  assert.equal(viewVisibilityIntent({ visible: false, hidden: true, exiting: false }), "settle");

  const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
  assert.match(app, /const intent = viewVisibilityIntent\(/);
  assert.match(app, /if \(intent !== "enter"\)/);
  assert.match(app, /if \(intent !== "exit"\)/);
});

test("reduced-motion 判据只在 motion.js 保留一份", async () => {
  for (const name of ["app.js", "trajectory-view.js", "components.js", "conversation-view.js", "chat-view.js"]) {
    const source = await readFile(new URL(`./${name}`, import.meta.url), "utf8");
    assert.doesNotMatch(source, /matchMedia[^\n]*prefers-reduced-motion/, `${name} 不得复制 reduced-motion 判据`);
  }
});

test("motion contract：精密仪器阻尼比（settle >= 0.90，enter >= 0.85）", () => {
  assert.ok(
    dampingRatio(SPRING_PRESETS.settle) >= 0.90,
    `settle 阻尼比必须 >= 0.90 以消除明显回弹，实际 ${dampingRatio(SPRING_PRESETS.settle).toFixed(4)}`
  );
  assert.ok(
    dampingRatio(SPRING_PRESETS.enter) >= 0.85 && dampingRatio(SPRING_PRESETS.enter) < 0.95,
    `enter 阻尼比应在 [0.85, 0.95) 保持微欠阻尼精密手感，实际 ${dampingRatio(SPRING_PRESETS.enter).toFixed(4)}`
  );
});

test("motion contract：A17 后台静默巩固态存在原子类且 reduced-motion 下退化为静态", () => {
  const pulse = css.match(/@keyframes\s+dream-consolidating-pulse\s*\{([\s\S]*?)\n\}/);
  assert.ok(pulse, "必须存在 A17 后台静默巩固态 keyframe");
  assert.match(pulse[1], /opacity\s*:/, "A17 只允许低频 opacity 节拍");
  assert.doesNotMatch(pulse[1], /\b(transform|width|height|top|left|right|bottom|margin|padding|display)\s*:/);
  assert.match(css, /\.dream-consolidating\s*\{[^}]*animation:\s*dream-consolidating-pulse\b/s);

  const reduced = css.match(/@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{([\s\S]*?)\n\}/g)?.join("\n") || "";
  assert.match(reduced, /\.dream-consolidating\s*\{[^}]*animation:\s*none/s, "A17 在 reduced-motion 下必须退化为静态");
});
