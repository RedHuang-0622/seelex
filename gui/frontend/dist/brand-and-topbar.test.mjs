// 顶栏 = 窗口标题栏的契约，外加品牌位资产的静态护栏。
//
// 用户口径（2026-10-31）：把 exe 自带的系统标题栏删掉（Wails `Frameless`），顶栏自己
// 就是标题栏；原来挂在顶栏右边的那一串读数（连接点、provider · model、用量、性能与
// 会话新鲜度两个诊断徽标）一并删掉。于是这里有四条约定要钉住：
//   ① 读数与徽标宿主真的不在了（只从 CSS 藏起来不算删）；
//   ② 顶栏整体是拖动区（`--wails-draggable: drag`），按钮块必须 no-drag，否则
//      "点设置"会变成"拖窗口"；
//   ③ 窗口三键存在、贴边、且没桌面运行时时整块 hidden；
//   ④ 品牌位是图片而不是字母占位，且前端用的就是脚本裁过的同一张图。
// 行为面（原生窗口调用、最大化↔还原的图形切换）在 window-controls.test.mjs 里。
import assert from "node:assert/strict";
import { readFile, stat } from "node:fs/promises";
import test from "node:test";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

// ruleOf 取出某条顶层规则的声明块（注释已剥离），找不到就返回空串——
// "规则不存在"和"规则里没写那条声明"是两类失败，断言信息要分得开。
function ruleOf(css, selector) {
  const bare = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return bare.match(new RegExp(`^${escaped} \\{[^}]*\\}`, "m"))?.[0] || "";
}

test("顶栏不再挂运行状态与诊断读数（删掉，不是藏起来）", async () => {
  const html = await read("index.html");
  for (const id of ["connection-dot", "provider-label", "token-label", "perf-badge-host", "live-diag-host"]) {
    assert.doesNotMatch(html, new RegExp(`id="${id}"`), `#${id} 应已从顶栏删除`);
  }
  // 删的是 DOM，不是采集：数据仍从这两个把手取，谁也挡不住开发诊断。
  const app = await read("app.js");
  assert.match(app, /window\.__seelexPerf = perfHooks/);
  assert.match(app, /window\.__seelexLiveDiag = liveDiag/);

  // 死规则要跟着走：读数行与徽标宿主的选择器留在 CSS 里就是下一轮的误读源。
  const css = await read("styles.css");
  for (const selector of [".runtime-summary", ".status-dot", ".perf-badge-host"]) {
    assert.equal(ruleOf(css, selector), "", `${selector} 规则应随 DOM 一起删除`);
  }
  assert.doesNotMatch(css, /#perf-badge-host|#live-diag-host/, "徽标宿主的媒体查询也要删");
});

test("顶栏即标题栏：整体可拖动，按钮块不拖", async () => {
  const css = await read("styles.css");
  const topbar = ruleOf(css, ".topbar");
  assert.ok(topbar, "要找得到 .topbar 规则");
  assert.match(topbar, /--wails-draggable:\s*drag/, "顶栏必须是 Wails 的拖动区");
  assert.match(topbar, /grid-column:\s*1 \/ -1/, "标题栏要横跨整窗");

  // 自定义属性会继承，所以按钮块必须显式写回 no-drag。
  for (const selector of [".topbar-actions", ".app-shell .window-control", ".app-shell .window-controls"]) {
    assert.match(ruleOf(css, selector), /--wails-draggable:\s*no-drag/, `${selector} 必须 no-drag`);
  }

  const html = await read("index.html");
  assert.match(html, /<div class="titlebar-drag" aria-hidden="true"><\/div>/, "要有一条撑开拖动区的空白");
});

test("窗口三键：贴右上角、无桌面运行时整块 hidden", async () => {
  const html = await read("index.html");
  for (const id of ["window-controls", "window-min", "window-max", "window-close"]) {
    assert.match(html, new RegExp(`id="${id}"`), `#${id} 必须在 index.html 里`);
  }
  // 缺省必须 hidden：浏览器预览里没有 Wails 窗口运行时，留着就是三个假按钮。
  assert.match(html, /<div id="window-controls" class="window-controls" hidden>/, "窗口三键缺省隐藏");

  const css = await read("styles.css");
  for (const selector of [".app-shell .window-control", ".app-shell .window-controls[hidden]"]) {
    assert.ok(ruleOf(css, selector), `要找得到 ${selector} 规则`);
  }
  // `[hidden]` 的 UA 样式特异性低于 display:flex，这条显式规则不能省。
  assert.match(ruleOf(css, ".app-shell .window-controls[hidden]"), /display:\s*none/);
  assert.match(ruleOf(css, ".app-shell .window-control"), /width:\s*44px/, "窗口键宽度按系统标题栏取 44px");

  // 最大化 ↔ 还原：两个图形共存在 DOM 里，由按钮的 data-state 决定显示哪一个。
  assert.match(html, /class="window-glyph window-glyph-maximise"/);
  assert.match(html, /class="window-glyph window-glyph-restore"/);
  assert.match(css, /\.app-shell #window-max\[data-state="restore"\] \.window-glyph-restore \{ display: block; \}/);
});

test("品牌位换成品牌图，不再是字母占位", async () => {
  const html = await read("index.html");
  assert.match(
    html,
    /<img class="brand-mark" src="\.\/assets\/seelex-logo\.png" alt="" draggable="false">/,
    "顶栏品牌位要是图片（alt 留空：装饰图，旁边就有 Seelex 字样）"
  );
  assert.doesNotMatch(html, /class="brand-mark"[^>]*>S</, "字母占位应已移除");
  assert.match(html, /<link rel="icon" type="image\/png" href="\.\/assets\/seelex-logo\.png">/, "页面图标指向同一资产");

  // 资产本体：PNG、方图、体积可控（前端显示 26px，128 已给 HiDPI 留 4x）。
  const asset = await stat(new URL("./assets/seelex-logo.png", import.meta.url));
  assert.ok(asset.size > 0 && asset.size < 64 * 1024, `品牌图体积应在 64KB 内，实际 ${asset.size}B`);
  const head = (await readFile(new URL("./assets/seelex-logo.png", import.meta.url))).subarray(0, 24);
  assert.equal(head.subarray(0, 8).toString("hex"), "89504e470d0a1a0a", "要是 PNG");
  assert.equal(head.readUInt32BE(16), 128, "宽 128");
  assert.equal(head.readUInt32BE(20), 128, "高 128（方图，icon 复用同一份品牌图）");

  const css = (await read("styles.css")).replace(/\/\*[\s\S]*?\*\//g, "");
  const mark = css.match(/^\.brand-mark \{[^}]*\}/m);
  assert.ok(mark, "要找得到 .brand-mark 规则");
  assert.match(mark[0], /object-fit:\s*contain/, "图片式品牌位不拉变形");
  assert.doesNotMatch(mark[0], /place-items:\s*center/, "字母盒的居中排版已不再适用");

  // 品牌图自带底板与圆角，26px 的盒不再自己铺一层板：盒上一层 --surface 白底 +
  // 10px 圆角，会在图底板外圈再套一张更大的卡片（两道圆角对不上），右下角那块
  // 蓝色就被读成"贴在图标外的角标"。所以盒只负责尺寸与不拉伸。
  assert.doesNotMatch(mark[0], /border-radius/, "圆角归图，盒不二次裁形");
  assert.doesNotMatch(mark[0], /background/, "盒不铺底色：那是图底板外圈的第二张卡片");

  // 阴影必须跟着图的 alpha 轮廓走（filter），不能是盒的 box-shadow：盒比图里那张
  // 底板大一圈，box-shadow 的描边与模糊会画在盒边缘，等于给图标套一层更大的光环。
  const shadowRules = [...css.matchAll(/^\.brand-mark \{[^}]*\}/gm)].map((m) => m[0]);
  assert.ok(shadowRules.some((rule) => /filter:\s*drop-shadow\(/.test(rule)), "投影要按图形轮廓走");
  for (const rule of shadowRules) {
    assert.doesNotMatch(rule, /box-shadow/, "盒阴影会画出比图标更大的光环");
  }

  // 品牌位与左侧图标窄轨同列：顶栏左内边距由 --nav-w 推出来，图标中线落在窄轨
  // 中线上，左边缘从上到下读成一条竖列。
  const topbar = css.match(/^\.topbar \{[^}]*\}/m);
  assert.ok(topbar, "要找得到 .topbar 规则");
  assert.match(topbar[0], /padding:[^;]*var\(--nav-w\)/, "左内边距要跟窄轨宽度同源");
});
