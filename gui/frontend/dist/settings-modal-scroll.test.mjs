// 设置页必须「滚得动 + 装得下」。
//
// 现场（R6 之前）：设置面板叠了 存储 / 外观（皮肤 + 深浅两排选择器）/ 终端 / 会话
// 驻留 / 诊断 / 工具记录 多段，比小窗口还高；`.modal` 是 `position: fixed` 的网格
// 遮罩（place-items: center）、自己不滚，卡片一高过视口，上下两端就被切在屏幕外。
//
// R6 起设置不再是弹窗：整张设置面被搬进右栏页面宿主（.right-page），页面给出
// 高度链（卡片铺满宿主），滚动容器仍是 `.settings-pages`（自己滚、滚到底不把滚动
// 传给左栏/对话区）。本文件钉住页面侧三件套（宽度铺满 / 高度链传下去 / 内层自己滚）
// 与「设置面确实是多段高内容」——内容变矮回到一屏内时，这条护栏该一起改。
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");
const rule = (css, selector) => {
  const bare = css.replace(/\/\*[\s\S]*?\*\//g, "");
  return bare.match(new RegExp(`^${selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")} \\{[^}]*\\}`, "m"))?.[0] || "";
};
const sourceRule = (source, selector) =>
  source.match(new RegExp(`${selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")} \\{[^}]*\\}`))?.[0] || "";

test("设置页：卡片铺满页面宿主，滚动容器仍是 settings-pages", async () => {
  const [page, css] = await Promise.all([read("page-settings.js"), read("styles.css")]);

  // 宽度：页面里卡片铺满宿主，不再按窗口写死 500/860px。
  const card = sourceRule(page, ".right-page-settings-surface > .settings-card");
  assert.ok(card, "页面里要找得到设置卡片规则");
  assert.match(card, /width:\s*100%/, "卡片要铺满页面宿主宽度");
  assert.match(card, /max-width:\s*none/, "页面里不保留弹窗宽度上限");
  // 高度：高度链从 .right-page 传到卡片，卡片不封顶（页面视口就是上限）。
  assert.match(card, /height:\s*100%/, "卡片要吃满页面高度");
  assert.match(card, /min-height:\s*0/, "高度链要能收缩，不能把父级撑破");
  assert.match(card, /max-height:\s*none/, "页面里不保留弹窗的视口封顶");
  assert.match(card, /overflow:\s*hidden/, "卡片本身不是滚动容器，滚动交给内层");

  // 内层滚动：唯一滚动容器仍是 settings-pages，且滚到底不把滚动传给身后区域。
  const pages = sourceRule(page, ".right-page-settings-surface .settings-pages");
  assert.ok(pages, "页面里要找得到 settings-pages 规则");
  assert.match(pages, /overflow-y:\s*auto/, "settings-pages 自己滚");
  assert.match(pages, /min-height:\s*0/, "滚动容器要能在 flex 高度链里收缩");
  assert.match(pages, /overscroll-behavior:\s*contain/, "滚到底不把滚动传给身后的对话区");

  // 共享规则（styles.css）里的滚动容器口径没有被本批次放宽。
  const shared = rule(css, ".settings-pages");
  assert.ok(shared, "styles.css 里仍要有 .settings-pages 规则");
  assert.match(shared, /overflow-y:\s*auto/);
  assert.match(shared, /overscroll-behavior:\s*contain/);
});

test("设置页不是遮罩：没有 fixed 网格层，节点被移进页面宿主", async () => {
  const page = await read("page-settings.js");
  assert.doesNotMatch(page, /position:\s*fixed/, "页面不得复制弹窗遮罩的 fixed 定位");
  assert.doesNotMatch(page, /inset:\s*0/, "页面不得复制全窗遮罩层");
  assert.doesNotMatch(page, /background:\s*var\(--overlay\)/, "页面不得复制遮罩底色");
  assert.match(page, /\.remove\?\.\("modal"\)/, "挂载时必须剥离 .modal 遮罩语义");
  assert.match(page, /\.right-page-settings-surface\.hidden\s*\{[^}]*display:\s*flex\s*!important/, "页面可见性由页面作用域接管");
  assert.match(page, /getElementById\("settings-page"\)/, "设置面来自既有节点，不重造");
});

test("设置面板确实是「多段」的高内容（能力面默认值 + 外观 + 终端 + 会话驻留 + 调试 + 工具记录）", async () => {
  const html = await read("index.html");
  const modal = html.match(/<div id="settings-page"[\s\S]*?\n  <\/div>/);
  assert.ok(modal, "要找得到 #settings-page");
  assert.match(modal[0], /id="settings-page-title"/, "标题还在");
  for (const marker of ["role-default-plugin", "theme-picker", "mode-picker", "terminal-scrollback", "live-diag-probe-setting-section"]) {
    assert.match(modal[0], new RegExp(`id="${marker}"`), `设置面板要保留 ${marker}`);
  }
  // 最下面那一段也要在（正是小窗口里会被切掉的那一头）。
  assert.match(modal[0], /id="tool-record-enabled-setting"/, "末段（工具记录）要在");
});

test("工具记录开关按 Bridge 的布尔回执更新，而不是误读 enabled 字段", async () => {
  const app = await read("app.js");
  assert.match(app, /typeof applied === "object" \? Boolean\(applied\?\.enabled\) : Boolean\(applied\)/);
});
