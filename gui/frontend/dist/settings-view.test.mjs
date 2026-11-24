import assert from "node:assert/strict";
import test from "node:test";

import {
  SETTINGS_PAGES,
  SETTINGS_PAGE_ALIASES,
  isValidSettingsPageId,
  normalizeSettingsPageId,
  getSettingsPageMeta,
  matchSettingsQuery,
  createSettingsViewController
} from "./settings-view.js";

function createMockClassList() {
  const set = new Set();
  return {
    add: (...names) => names.forEach((n) => set.add(n)),
    remove: (...names) => names.forEach((n) => set.delete(n)),
    toggle: (name, force) => {
      if (force === undefined) {
        if (set.has(name)) {
          set.delete(name);
          return false;
        }
        set.add(name);
        return true;
      }
      if (force) set.add(name);
      else set.delete(name);
      return Boolean(force);
    },
    contains: (name) => set.has(name)
  };
}

function createMockElement(tagName = "div", props = {}) {
  const attrs = new Map(Object.entries(props.attrs || {}));
  const listeners = new Map();
  const children = [];
  const el = {
    tagName: tagName.toUpperCase(),
    dataset: { ...(props.dataset || {}) },
    style: {},
    hidden: Boolean(props.hidden),
    scrollTop: props.scrollTop ?? 0,
    value: props.value ?? "",
    textContent: props.textContent ?? "",
    isContentEditable: Boolean(props.isContentEditable),
    parentElement: null,
    children,
    classList: createMockClassList(),
    focused: false,
    focusCount: 0,
    getAttribute(name) {
      if (name.startsWith("data-")) {
        const key = name
          .slice(5)
          .replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        if (key in el.dataset) return String(el.dataset[key]);
      }
      return attrs.has(name) ? attrs.get(name) : null;
    },
    setAttribute(name, value) {
      const str = String(value);
      attrs.set(name, str);
      if (name.startsWith("data-")) {
        const key = name
          .slice(5)
          .replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        el.dataset[key] = str;
      }
    },
    removeAttribute(name) {
      attrs.delete(name);
      if (name.startsWith("data-")) {
        const key = name
          .slice(5)
          .replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        delete el.dataset[key];
      }
    },
    hasAttribute(name) {
      return attrs.has(name);
    },
    append(...nodes) {
      for (const node of nodes) {
        node.parentElement = el;
        children.push(node);
      }
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatchEvent(event) {
      const evt = {
        target: el,
        currentTarget: el,
        defaultPrevented: false,
        propagationStopped: false,
        preventDefault() {
          this.defaultPrevented = true;
        },
        stopPropagation() {
          this.propagationStopped = true;
        },
        ...event
      };
      for (const fn of listeners.get(evt.type) || []) {
        fn(evt);
      }
      return evt;
    },
    focus() {
      el.focused = true;
      el.focusCount += 1;
      if (props.onFocus) props.onFocus(el);
    },
    closest(selector) {
      let cur = el;
      while (cur) {
        if (matchesSelector(cur, selector)) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
    querySelector(selector) {
      return el.querySelectorAll(selector)[0] || null;
    },
    querySelectorAll(selector) {
      const out = [];
      const visit = (node) => {
        for (const child of node.children) {
          if (matchesSelector(child, selector)) out.push(child);
          visit(child);
        }
      };
      visit(el);
      return out;
    }
  };
  for (const cls of props.classes || []) {
    el.classList.add(cls);
  }
  return el;
}

function matchesSelector(el, selector) {
  return selector.split(",").some((part) => {
    const s = part.trim();
    if (!s) return false;
    if (s.startsWith(".")) return el.classList.contains(s.slice(1));
    if (s.startsWith("[") && s.endsWith("]")) {
      const inner = s.slice(1, -1);
      return el.getAttribute(inner) !== null;
    }
    return el.tagName === s.toUpperCase();
  });
}

function createFixture(options = {}) {
  let activeElement = null;
  const setFocused = (el) => {
    if (activeElement && activeElement !== el) activeElement.focused = false;
    activeElement = el;
  };

  const root = createMockElement("div", { classes: ["settings-card"] });
  const navContainer = createMockElement("div", {
    classes: ["settings-nav"],
    attrs: { role: "tablist" }
  });
  const scrollContainer = createMockElement("div", {
    classes: ["settings-body"],
    scrollTop: 180
  });
  const searchInput = createMockElement("input", {
    classes: ["settings-search-input"],
    onFocus: setFocused
  });
  const emptyState = createMockElement("div", {
    classes: ["settings-empty"],
    hidden: true
  });
  const emptyText = createMockElement("p", {
    classes: ["settings-empty-text"],
    textContent: ""
  });
  const clearButton = createMockElement("button", {
    classes: ["settings-empty-clear"],
    textContent: "清空搜索"
  });
  emptyState.append(emptyText, clearButton);

  const navItems = SETTINGS_PAGES.map((page) => {
    const btn = createMockElement("button", {
      classes: ["settings-nav-item"],
      dataset: { settingsPage: page.id },
      textContent: page.title,
      onFocus: setFocused
    });
    navContainer.append(btn);
    return btn;
  });

  const makeRow = (text, keywords = "") =>
    createMockElement("div", {
      classes: ["settings-row"],
      textContent: text,
      dataset: keywords ? { settingsKeywords: keywords } : {}
    });

  const makeSection = (pageId, title, rows) => {
    const panel = createMockElement("section", {
      classes: ["settings-page"],
      dataset: { settingsPanel: pageId }
    });
    const section = createMockElement("div", {
      classes: ["settings-section"]
    });
    const heading = createMockElement("h3", {
      classes: ["settings-section-title"],
      textContent: title
    });
    const group = createMockElement("div", {
      classes: ["settings-group"]
    });
    group.append(...rows);
    section.append(heading, group);
    panel.append(section);
    scrollContainer.append(panel);
    return panel;
  };

  const pageElements = [
    makeSection("appearance", "外观与背景", [
      makeRow("主题皮肤", "theme skin glass 玻璃"),
      makeRow("深浅模式", "mode light dark")
    ]),
    makeSection("models", "模型与账户", [
      makeRow("默认模型", "model provider api"),
      makeRow("账户配置", "account key")
    ]),
    makeSection("agent", "Agent 与记忆", [
      makeRow("默认能力插件", "plugin skill role 能力"),
      makeRow("记忆巩固", "memory dream")
    ]),
    makeSection("workbench", "工作台与终端", [
      makeRow("终端回滚行数", "terminal scrollback 回滚 终端"),
      makeRow("工作区布局", "workbench layout")
    ]),
    makeSection("diagnostics", "诊断与记录", [
      makeRow("工具调用记录", "tool record 工具 记录"),
      makeRow("实时探针", "live probe diagnostics")
    ])
  ];

  root.append(navContainer, searchInput, scrollContainer, emptyState);

  const closedCalls = [];
  const pageChanges = [];
  const controller = createSettingsViewController({
    root,
    navContainer,
    navItems,
    pageElements,
    scrollContainer,
    searchInput,
    emptyState,
    clearButton,
    initialPage: options.initialPage,
    prefersReducedMotion: options.prefersReducedMotion || (() => false),
    onPageChange: (info) => pageChanges.push(info),
    onClose: () => closedCalls.push(true)
  });

  return {
    root,
    navContainer,
    navItems,
    pageElements,
    scrollContainer,
    searchInput,
    emptyState,
    emptyText,
    clearButton,
    controller,
    closedCalls,
    pageChanges,
    getActiveElement: () => activeElement
  };
}

test("1. 五分类注册表、别名归一化与重复点击 settle 幂等", () => {
  assert.equal(SETTINGS_PAGES.length, 5);
  assert.deepEqual(
    SETTINGS_PAGES.map((p) => p.id),
    ["appearance", "models", "agent", "workbench", "diagnostics"]
  );
  for (const page of SETTINGS_PAGES) {
    assert.ok(page.title, `${page.id} 必须有 title`);
    assert.ok(page.icon, `${page.id} 必须有 icon`);
    assert.ok(Array.isArray(page.keywords) && page.keywords.length > 0, `${page.id} 必须有 keywords`);
  }

  assert.equal(SETTINGS_PAGE_ALIASES.application, "appearance");
  assert.equal(normalizeSettingsPageId("application"), "appearance");
  assert.equal(normalizeSettingsPageId("WORKBENCH"), "workbench");
  assert.equal(normalizeSettingsPageId("unknown-page"), "appearance");
  assert.equal(isValidSettingsPageId("models"), true);
  assert.equal(isValidSettingsPageId("application"), false);
  assert.equal(getSettingsPageMeta("application")?.id, "appearance");

  const { controller, navItems, pageElements, scrollContainer } = createFixture({
    initialPage: "application"
  });

  assert.equal(controller.getState().activePageId, "appearance");
  assert.equal(navItems[0].getAttribute("aria-selected"), "true");
  assert.equal(navItems[0].getAttribute("aria-current"), "page");

  // 切换到 workbench：scrollTop 归零，intent 为 enter
  scrollContainer.scrollTop = 240;
  const switchRes = controller.selectPage("workbench");
  assert.equal(switchRes.pageId, "workbench");
  assert.equal(switchRes.intent, "enter");
  assert.equal(scrollContainer.scrollTop, 0);
  assert.equal(pageElements[3].hidden, false);
  assert.equal(pageElements[0].hidden, true);
  assert.equal(navItems[3].getAttribute("aria-selected"), "true");
  assert.equal(navItems[3].getAttribute("aria-current"), "page");
  assert.equal(navItems[0].getAttribute("aria-selected"), "false");

  // 重复点击当前已激活分类：按 viewVisibilityIntent 收敛为 settle，不重播入场
  const repeatRes = controller.selectPage("workbench");
  assert.equal(repeatRes.intent, "settle");
  assert.equal(repeatRes.changed, false);
  assert.equal(pageElements[3].getAttribute("data-motion-intent"), "settle");
});

test("2. matchSettingsQuery 与跨分类多关键词即时过滤与空态", () => {
  assert.equal(matchSettingsQuery("", "任意文本", ["k1"]), true);
  assert.equal(matchSettingsQuery("   ", "任意文本", ["k1"]), true);
  assert.equal(matchSettingsQuery("回滚 终端", "终端回滚行数", ["terminal", "scrollback"]), true);
  assert.equal(matchSettingsQuery("GLASS", "主题皮肤", "theme glass"), true);
  assert.equal(matchSettingsQuery("工具", "工具调用记录", ["tool"]), true);
  assert.equal(matchSettingsQuery("PLUGIN", "默认能力插件", ["plugin", "skill"]), true);
  assert.equal(matchSettingsQuery("回滚 不存在", "终端回滚行数", ["terminal"]), false);

  const { controller, pageElements, emptyState } = createFixture();
  controller.selectPage("appearance");

  // 搜索 "回滚 终端" 跨分类命中 workbench 下的设置行
  controller.setSearchQuery("回滚 终端");
  assert.equal(controller.getState().isSearching, true);
  assert.equal(controller.getState().matchCount, 1);
  assert.equal(emptyState.hidden, true);
  assert.equal(pageElements[0].hidden, true);
  assert.equal(pageElements[3].hidden, false);

  const workbenchRows = pageElements[3].querySelectorAll(".settings-row");
  assert.equal(workbenchRows[0].hidden, false);
  assert.equal(workbenchRows[1].hidden, true);

  // 无命中时显示克制空态提示 + 清空按钮
  controller.setSearchQuery("完全不存在的设置xyz");
  assert.equal(controller.getState().matchCount, 0);
  assert.equal(emptyState.hidden, false);
  assert.match(emptyState.textContent, /未找到匹配的设置项/);
});

test("3. 搜索清空后精确恢复原激活页签（包括点击空态清空按钮）", () => {
  const { controller, pageElements, searchInput, emptyState, clearButton } = createFixture();
  controller.selectPage("agent");
  assert.equal(controller.getState().activePageId, "agent");

  searchInput.value = "glass";
  searchInput.dispatchEvent({ type: "input" });
  assert.equal(controller.getState().isSearching, true);
  assert.equal(pageElements[0].hidden, false);
  assert.equal(pageElements[2].hidden, true);

  // 搜索无命中后点击清空按钮
  searchInput.value = "no-such-setting";
  searchInput.dispatchEvent({ type: "input" });
  assert.equal(emptyState.hidden, false);

  clearButton.dispatchEvent({ type: "click" });
  assert.equal(searchInput.value, "");
  assert.equal(controller.getState().isSearching, false);
  assert.equal(controller.getState().activePageId, "agent");
  assert.equal(emptyState.hidden, true);
  assert.equal(pageElements[2].hidden, false);
  assert.equal(pageElements[0].hidden, true);
});

test("4. 首次 Escape 清搜索不关窗，空搜索 Escape 触发关窗回调", () => {
  const { root, controller, searchInput, closedCalls } = createFixture();
  searchInput.value = "plugin";
  searchInput.dispatchEvent({ type: "input" });

  // 第一次 Escape：清空搜索词，不触发 onClose
  const firstEsc = root.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(firstEsc.defaultPrevented, true);
  assert.equal(searchInput.value, "");
  assert.equal(controller.getState().isSearching, false);
  assert.equal(closedCalls.length, 0);

  // 第二次 Escape（搜索框已空）：触发 onClose
  const secondEsc = root.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(secondEsc.defaultPrevented, true);
  assert.equal(closedCalls.length, 1);
});

test("5. 上下方向键切换分类与 / / Ctrl+F 聚焦搜索框", () => {
  const { root, navContainer, navItems, searchInput, controller, getActiveElement } = createFixture();

  assert.equal(navContainer.getAttribute("role"), "tablist");
  assert.equal(navItems[0].getAttribute("role"), "tab");

  // 左侧分类导航上下方向键切换
  navItems[0].focus();
  const downEvt = navContainer.dispatchEvent({
    type: "keydown",
    key: "ArrowDown",
    target: navItems[0]
  });
  assert.equal(downEvt.defaultPrevented, true);
  assert.equal(controller.getState().activePageId, "models");
  assert.equal(getActiveElement(), navItems[1]);

  const upEvt = navContainer.dispatchEvent({
    type: "keydown",
    key: "ArrowUp",
    target: navItems[1]
  });
  assert.equal(upEvt.defaultPrevented, true);
  assert.equal(controller.getState().activePageId, "appearance");
  assert.equal(getActiveElement(), navItems[0]);

  // 非输入框聚焦时按 / 聚焦搜索框
  const slashEvt = root.dispatchEvent({
    type: "keydown",
    key: "/",
    target: navItems[0]
  });
  assert.equal(slashEvt.defaultPrevented, true);
  assert.equal(getActiveElement(), searchInput);

  // 在输入框聚焦时按 / 不拦截（正常输入字符）
  const slashInInput = root.dispatchEvent({
    type: "keydown",
    key: "/",
    target: searchInput
  });
  assert.equal(slashInInput.defaultPrevented, false);

  // 即使在输入框聚焦时按 Ctrl+F 也始终拦截并聚焦搜索框
  navItems[2].focus();
  const ctrlFEvt = root.dispatchEvent({
    type: "keydown",
    key: "f",
    ctrlKey: true,
    target: navItems[2]
  });
  assert.equal(ctrlFEvt.defaultPrevented, true);
  assert.equal(getActiveElement(), searchInput);
});
