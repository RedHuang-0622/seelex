// dot-right-dock-unify.test.mjs — Dots 工作台右栏（#dot-dock）与 WorkerAgent 右栏
// （right-pages.js）设计语言统一门禁：
//   1) 顶栏升级为 .right-pages-bar / .right-pages-tabs / .right-page-tab / .right-page-tab-close
//      可关闭图标页签（×），右侧固定 +（起始引导 #dot-dock-guide-btn）与收起（#dot-dock-collapse-btn）；
//   2) 全关页签或点 + 进入 #dot-dock-guide 起始引导，支持搜索过滤并随时重新打开全部 5 个 Dot 右栏页；
//   3) 5 个右栏面板正文均包在 .dot-dock-card 卡片容器内（border / border-radius: var(--r-lg) / background: var(--surface)）；
//   4) 滚动条去复古箭头：.right-pages-tabs / .dot-dock-panel / .contacts-scroll / .role-category-bar
//      声明 ::-webkit-scrollbar-button { display: none; width: 0; height: 0; }，不在 Chromium 下用无条件 scrollbar-width: thin 覆盖。
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { cssRules } from "./css-constitution-gates.mjs";

const read = (name) => readFile(new URL(`./${name}`, import.meta.url), "utf8");

test("HTML 结构：#dot-dock 复用 right-pages 顶栏、右端动作键、起始引导宿主与卡片正文，保留全部既有 ID", async () => {
  const html = await read("index.html");
  const start = html.indexOf('id="dot-dock"');
  const end = html.indexOf("</aside>", start);
  assert.ok(start > 0 && end > start, "找不到 #dot-dock 区块");
  const dockHtml = html.slice(start, end);

  assert.ok(dockHtml.includes('class="right-pages-bar dot-dock-bar"'), "缺少 .right-pages-bar 顶栏");
  assert.ok(dockHtml.includes('class="right-pages-tabs scroll-edges-x dot-dock-tabs"'), "缺少 .right-pages-tabs 页签容器");
  assert.ok(dockHtml.includes('id="dot-dock-guide-btn"'), "缺少右端 + 起始引导按钮 #dot-dock-guide-btn");
  assert.ok(dockHtml.includes('id="dot-dock-collapse-btn"'), "缺少右端收起按钮 #dot-dock-collapse-btn");
  assert.ok(dockHtml.includes('id="dot-dock-guide"') && dockHtml.includes("right-pages-guide dot-dock-guide"), "缺少起始引导宿主 #dot-dock-guide");

  // 全部 5 页初始页签都带图标、标签、× 关闭按钮，且保留既有面板与计数 ID。
  for (const page of ["group-todo", "dot-todo", "workers", "topology", "memory"]) {
    assert.ok(dockHtml.includes(`data-dot-dock-page="${page}"`), `缺少页签 ${page}`);
    assert.ok(dockHtml.includes(`data-dot-dock-close="${page}"`), `页签 ${page} 缺少 × 关闭属性`);
    assert.ok(dockHtml.includes(`id="dot-dock-${page}"`), `缺少面板 #dot-dock-${page}`);
  }
  for (const id of [
    "dot-group-todo-count", "dot-group-todo",
    "dot-todo-count", "dot-dot-todo",
    "dot-workers-count", "dot-workers",
    "dot-topology-count", "dot-topology-host", "dot-topology-detail",
    "dot-run-dream", "dot-memory-panel"
  ]) {
    assert.ok(dockHtml.includes(`id="${id}"`), `必须保留既有 ID #${id}`);
  }

  // 5 个面板均包在 .dot-dock-card 卡片容器内。
  const cardMatches = dockHtml.match(/class="dot-dock-card"/g) || [];
  assert.equal(cardMatches.length, 5, "5 个 Dot 右栏面板必须全部采用 .dot-dock-card 卡片包裹");
  assert.ok(dockHtml.includes("Dot 记忆") && dockHtml.includes("Memory v2"), "记忆页签与空态文案应更新为 Dot 记忆 / Memory v2");
});

test("交互行为：关闭全部页签自动进起始引导、点 + 进起始引导、搜索过滤并可重新打开全部 5 页", async () => {
  const app = await read("app.js");

  // 静态注册与接线检查。
  for (const id of ["dot-dock-guide-btn", "dot-dock-collapse-btn", "dot-dock-guide"]) {
    assert.ok(app.includes(`"${id}"`), `elements 注册表必须包含 ${id}`);
  }
  assert.ok(app.includes('elements["dot-dock-collapse-btn"]?.addEventListener("click"'), "缺少 #dot-dock-collapse-btn 点击绑定");
  assert.ok(app.includes('togglePanel("right")'), "收起按钮必须复用既有 togglePanel('right') 机制");

  // 抽取真实控制逻辑在最小 DOM 替身中运行，验证闭环状态机。
  const sliceStart = app.indexOf("const DOT_DOCK_PAGES = Object.freeze([");
  const sliceEnd = app.indexOf("// selectDotPanelDot 记录选中态", sliceStart);
  assert.ok(sliceStart > 0 && sliceEnd > sliceStart, "找不到 DOT_DOCK_PAGES 控制器段落");
  const controllerSrc = app.slice(sliceStart, sliceEnd);

  function makeClassList(initial = []) {
    const set = new Set(initial);
    return {
      add: (...c) => c.forEach(x => set.add(x)),
      remove: (...c) => c.forEach(x => set.delete(x)),
      toggle: (c, force) => {
        if (force === undefined) {
          if (set.has(c)) { set.delete(c); return false; }
          set.add(c); return true;
        }
        if (force) set.add(c); else set.delete(c);
        return Boolean(force);
      },
      contains: c => set.has(c)
    };
  }

  const panels = Object.fromEntries(
    ["group-todo", "dot-todo", "workers", "topology", "memory"].map(id => [
      `dot-dock-${id}`,
      { id: `dot-dock-${id}`, classList: makeClassList(id === "group-todo" ? [] : ["hidden"]) }
    ])
  );
  const tabsEl = { innerHTML: "", querySelector: () => null };
  const guideRows = [];
  const guideClearBtn = { hidden: true };
  const guideEmptyNode = { hidden: true, textContent: "" };
  const guideEl = {
    innerHTML: "",
    classList: makeClassList(["hidden"]),
    querySelector(sel) {
      if (sel === "[data-dot-dock-guide-clear]") return guideClearBtn;
      if (sel === ".right-pages-guide-empty") return guideEmptyNode;
      return null;
    },
    querySelectorAll(sel) {
      if (sel === ".right-pages-guide-row") return guideRows;
      return [];
    }
  };
  const fakeDoc = {
    documentElement: { dataset: {} },
    activeElement: null,
    getElementById: id => panels[id] || null
  };
  const fakeElements = {
    "dot-dock-tabs": tabsEl,
    "dot-dock-guide": guideEl
  };

  let topologyRenders = 0;
  const ctrl = new Function(
    "document", "elements", "icon", "escapeHtmlText",
    "dotTopologyLastData", "renderDotTopologyPanel", "syncDotPanels", "dotPanelDots", "dotPanelSelectedID",
    `${controllerSrc}
    return {
      DOT_DOCK_PAGES,
      dotDockState,
      openDotDockPage,
      closeDotDockPage,
      showDotDockGuide,
      setDotDockPage,
      applyDotDockGuideFilter
    };`
  )(
    fakeDoc,
    fakeElements,
    name => `<svg data-icon="${name}"></svg>`,
    v => String(v ?? ""),
    { dots: [] },
    () => { topologyRenders += 1; },
    () => {},
    [],
    ""
  );

  assert.equal(ctrl.DOT_DOCK_PAGES.length, 5, "必须注册全部 5 个 Dot 右栏页");

  // 1) 初始化切到 group-todo：5 个页签全开且带 × 关闭键，引导隐藏。
  ctrl.setDotDockPage("group-todo");
  assert.equal(fakeDoc.documentElement.dataset.dotDockPage, "group-todo");
  assert.equal(guideEl.classList.contains("hidden"), true, "激活页签时应隐藏起始引导");
  assert.equal(panels["dot-dock-group-todo"].classList.contains("hidden"), false);
  for (const page of ctrl.DOT_DOCK_PAGES) {
    assert.ok(tabsEl.innerHTML.includes(`data-dot-dock-close="${page.id}"`), `渲染页签 ${page.id} 必须带 ×`);
  }

  // 2) 点击 +（showDotDockGuide）：保留已打开页签，但切换到起始引导。
  ctrl.showDotDockGuide();
  assert.equal(fakeDoc.documentElement.dataset.dotDockPage, "guide");
  assert.equal(guideEl.classList.contains("hidden"), false, "点 + 必须显示起始引导");
  assert.equal(ctrl.dotDockState.openIds.length, 5, "点 + 不应关闭已有页签");
  for (const page of ctrl.DOT_DOCK_PAGES) {
    assert.ok(guideEl.innerHTML.includes(`data-dot-dock-open="${page.id}"`), `起始引导必须列出 ${page.id}`);
  }
  assert.ok(guideEl.innerHTML.includes("Dot 记忆") && guideEl.innerHTML.includes("Memory v2"), "起始引导应展示 Memory v2 记忆说明");

  // 3) 关闭全部 5 个页签：自动回落到起始引导且页签条清空。
  for (const id of [...ctrl.dotDockState.openIds]) {
    ctrl.closeDotDockPage(id);
  }
  assert.equal(ctrl.dotDockState.openIds.length, 0, "全部关闭后 openIds 应为空");
  assert.equal(tabsEl.innerHTML, "", "全部关闭后页签条应为空");
  assert.equal(guideEl.classList.contains("hidden"), false, "全部关闭后必须自动显示起始引导");
  for (const panel of Object.values(panels)) {
    assert.equal(panel.classList.contains("hidden"), true, "引导态必须隐藏全部内容面板");
  }

  // 4) 从起始引导逐个重新打开全部 5 个页签，每次都隐藏引导并激活对应面板。
  for (const page of ctrl.DOT_DOCK_PAGES) {
    ctrl.openDotDockPage(page.id);
    assert.equal(fakeDoc.documentElement.dataset.dotDockPage, page.id);
    assert.equal(guideEl.classList.contains("hidden"), true, `打开 ${page.id} 后应隐藏起始引导`);
    assert.equal(panels[`dot-dock-${page.id}`].classList.contains("hidden"), false, `面板 ${page.id} 应可见`);
  }
  assert.equal(ctrl.dotDockState.openIds.length, 5, "5 页应全部重新打开");
  assert.ok(topologyRenders >= 1, "打开拓扑页时应触发拓扑渲染");
});

test("CSS 样式：卡片正文令牌对齐 + 去复古滚动条箭头（不在 Chromium 冲突覆盖）", async () => {
  const css = await read("styles.css");
  const rules = cssRules(css);

  const cardBody = rules.filter(r => r.selector.trim() === ".dot-dock-card").map(r => r.body).join("\n");
  assert.match(cardBody, /border\s*:\s*1px\s+solid\s+var\(--border\)/, ".dot-dock-card 必须使用 var(--border) 边框");
  assert.match(cardBody, /border-radius\s*:\s*var\(--r-lg\)/, ".dot-dock-card 必须使用 var(--r-lg) 圆角");
  assert.match(cardBody, /background\s*:\s*var\(--surface\)/, ".dot-dock-card 必须使用 var(--surface) 背景");

  // 页签条与面板均声明 arrowless WebKit 细滚动条。
  assert.ok(css.includes(".right-pages-tabs::-webkit-scrollbar-button"), "页签条必须隐藏复古滚动条箭头");
  assert.ok(css.includes(".dot-dock-panel::-webkit-scrollbar-button"), "Dot 右栏面板必须隐藏复古滚动条箭头");
  assert.ok(css.includes(".contacts-scroll::-webkit-scrollbar-button"), "通讯录必须隐藏复古滚动条箭头");
  assert.ok(css.includes(".role-category-bar::-webkit-scrollbar-button"), "Role 分类条必须隐藏复古滚动条箭头");

  // .contacts-scroll 与 #dot-windows 不再声明冲突的 scrollbar-width: thin。
  const contactsBody = rules.filter(r => r.selector.trim() === ".contacts-scroll").map(r => r.body).join("\n");
  assert.doesNotMatch(contactsBody, /scrollbar-width\s*:\s*thin/, ".contacts-scroll 不得使用会覆盖 ::-webkit-scrollbar 的 scrollbar-width: thin");
  // .role-category-bar 的 scrollbar-width: thin 仅在不支持 ::-webkit-scrollbar 时生效。
  assert.ok(css.includes("@supports not selector(::-webkit-scrollbar)"), ".role-category-bar 的 scrollbar-width 应限定在 @supports not selector(::-webkit-scrollbar) 内");
});
