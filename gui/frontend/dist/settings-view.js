// ── 设置中心交互状态与跨分类搜索 ──────────────────────────────────
// 承载 Codex/Cursor 风格设置页的 5 分类单点事实注册表、别名归一化、
// 跨分类即时关键词搜索、键盘导航与焦点管理。
//
// 约束：
// - 零外部依赖，导入时不触碰 document/window，可直接被 `node --test` 单测；
// - 复用 `./motion.js` 的 `viewVisibilityIntent` 与 `prefersReducedMotion`，
//   不重播重复点击的入场动画，尊重系统减少动效偏好；
// - 遵守 `docs/gui/FRONTEND-CONSTITUTION.md` §1.3 A02/A06 与 §2.5 无障碍条款。

import {
  viewVisibilityIntent,
  prefersReducedMotion as defaultPrefersReducedMotion
} from "./motion.js";

/**
 * 权威五分类注册表（单点事实）。
 * 顺序即左侧导航展示顺序与键盘上下切换顺序。
 */
export const SETTINGS_PAGES = Object.freeze([
  Object.freeze({
    id: "appearance",
    title: "外观与背景",
    icon: "appearance",
    keywords: Object.freeze(["外观", "背景", "皮肤", "主题", "深浅", "玻璃", "glass", "theme", "mode", "appearance"])
  }),
  Object.freeze({
    id: "models",
    title: "模型与账户",
    icon: "models",
    keywords: Object.freeze(["模型", "账户", "API", "Provider", "密钥", "model", "account", "models"])
  }),
  Object.freeze({
    id: "agent",
    title: "Agent 与记忆",
    icon: "agent",
    keywords: Object.freeze(["Agent", "记忆", "插件", "能力", "角色", "交互", "交互模式", "可视化", "沙盒", "图表", "interactive", "visual", "html", "plugin", "memory", "skill", "role"])
  }),
  Object.freeze({
    id: "workbench",
    title: "工作台与终端",
    icon: "workbench",
    keywords: Object.freeze(["工作台", "终端", "回滚", "布局", "scrollback", "terminal", "workbench", "layout"])
  }),
  Object.freeze({
    id: "diagnostics",
    title: "诊断与记录",
    icon: "diagnostics",
    keywords: Object.freeze(["诊断", "记录", "日志", "工具", "探针", "diagnostics", "tool", "record", "probe"])
  })
]);

/** 旧分类名到权威分类 ID 的别名映射。 */
export const SETTINGS_PAGE_ALIASES = Object.freeze({
  application: "appearance"
});

const SETTINGS_PAGE_MAP = new Map(SETTINGS_PAGES.map((page) => [page.id, page]));
const EMPTY_SEARCH_MESSAGE = "未找到匹配的设置项";

/**
 * 校验给定 ID 是否为 5 个权威分类 ID 之一（不含别名）。
 * @param {string} id
 * @returns {boolean}
 */
export function isValidSettingsPageId(id) {
  if (typeof id !== "string") return false;
  return SETTINGS_PAGE_MAP.has(id.trim().toLowerCase());
}

/**
 * 归一化分类 ID（解析旧别名并校验合法性），非法时回退到 fallback。
 * @param {string} id
 * @param {string|null} [fallback="appearance"]
 * @returns {string|null}
 */
export function normalizeSettingsPageId(id, fallback = "appearance") {
  const key = String(id ?? "").trim().toLowerCase();
  if (SETTINGS_PAGE_MAP.has(key)) return key;
  if (Object.prototype.hasOwnProperty.call(SETTINGS_PAGE_ALIASES, key)) {
    return SETTINGS_PAGE_ALIASES[key];
  }
  return fallback;
}

/**
 * 根据分类 ID（支持别名）获取权威分类元数据；非法时返回 null。
 * @param {string} id
 * @returns {Readonly<{id: string, title: string, icon: string, keywords: readonly string[]}>|null}
 */
export function getSettingsPageMeta(id) {
  const normalized = normalizeSettingsPageId(id, null);
  return normalized ? SETTINGS_PAGE_MAP.get(normalized) || null : null;
}

/**
 * 纯函数：大小写无关、多词空格交集（AND）匹配。
 * 空或纯空白 query 返回 true。
 * @param {string} query
 * @param {string} [itemText=""]
 * @param {string|readonly string[]} [keywords=""]
 * @returns {boolean}
 */
export function matchSettingsQuery(query, itemText = "", keywords = "") {
  const tokens = String(query ?? "")
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean);
  if (tokens.length === 0) return true;

  const kwText = Array.isArray(keywords) ? keywords.join(" ") : String(keywords ?? "");
  const haystack = `${String(itemText ?? "")} ${kwText}`.toLowerCase();
  return tokens.every((token) => haystack.includes(token));
}

function getPageIdFromElement(el) {
  if (!el) return "";
  return (
    el.dataset?.settingsPage ??
    el.getAttribute?.("data-settings-page") ??
    el.dataset?.settingsPanel ??
    el.getAttribute?.("data-settings-panel") ??
    ""
  );
}

function getKeywordsFromElement(el) {
  if (!el) return "";
  return el.dataset?.settingsKeywords ?? el.getAttribute?.("data-settings-keywords") ?? "";
}

function isEditableTarget(target) {
  if (!target) return false;
  if (target.isContentEditable) return true;
  const tag = String(target.tagName ?? "").toUpperCase();
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
}

function queryAll(root, selector) {
  if (!root?.querySelectorAll) return [];
  return Array.from(root.querySelectorAll(selector));
}

function filterLeafElements(elements, query) {
  let matchedCount = 0;
  for (const el of elements) {
    const matched = matchSettingsQuery(query, el.textContent, getKeywordsFromElement(el));
    el.hidden = !matched;
    if (matched) matchedCount += 1;
  }
  return matchedCount;
}

function filterPanel(panel, query) {
  const sections = queryAll(panel, ".settings-section");
  if (sections.length === 0) {
    const rows = queryAll(panel, ".settings-row");
    const items = rows.length > 0 ? rows : queryAll(panel, "[data-settings-keywords]");
    const count = filterLeafElements(items, query);
    panel.hidden = count === 0;
    return count;
  }

  let panelMatches = 0;
  for (const section of sections) {
    const groups = queryAll(section, ".settings-group");
    if (groups.length > 0) {
      let sectionMatches = 0;
      for (const group of groups) {
        const rows = queryAll(group, ".settings-row");
        const items = rows.length > 0 ? rows : queryAll(group, "[data-settings-keywords]");
        const groupMatches = items.length > 0
          ? filterLeafElements(items, query)
          : (matchSettingsQuery(query, group.textContent, getKeywordsFromElement(group)) ? 1 : 0);
        group.hidden = groupMatches === 0;
        sectionMatches += groupMatches;
      }
      section.hidden = sectionMatches === 0;
      panelMatches += sectionMatches;
      continue;
    }

    const rows = queryAll(section, ".settings-row");
    const items = rows.length > 0 ? rows : queryAll(section, "[data-settings-keywords]");
    const sectionMatches = items.length > 0
      ? filterLeafElements(items, query)
      : (matchSettingsQuery(query, section.textContent, getKeywordsFromElement(section)) ? 1 : 0);
    section.hidden = sectionMatches === 0;
    panelMatches += sectionMatches;
  }

  panel.hidden = panelMatches === 0;
  return panelMatches;
}

function resetPanelVisibility(panel, visible) {
  panel.hidden = !visible;
  for (const el of queryAll(panel, ".settings-section, .settings-group, .settings-row, [data-settings-keywords]")) {
    el.hidden = false;
  }
}

/**
 * 创建可注入 DOM 的设置中心交互控制器。
 * @param {object} [options]
 */
export function createSettingsViewController(options = {}) {
  const root = options.root || null;
  const navContainer = options.navContainer || root?.querySelector?.('[role="tablist"], .settings-nav') || null;
  const navItems = options.navItems
    ? Array.from(options.navItems)
    : queryAll(navContainer || root, "[data-settings-page]");
  const pageElements = options.pageElements
    ? Array.from(options.pageElements)
    : queryAll(root, "[data-settings-panel]");
  const scrollContainer = options.scrollContainer || root?.querySelector?.(".settings-body") || null;
  const searchInput = options.searchInput || root?.querySelector?.(".settings-search-input") || null;
  const emptyState = options.emptyState || root?.querySelector?.(".settings-empty") || null;
  const clearButton =
    options.clearButton || emptyState?.querySelector?.(".settings-empty-clear, button") || null;

  const getReducedMotion =
    typeof options.prefersReducedMotion === "function"
      ? options.prefersReducedMotion
      : defaultPrefersReducedMotion;

  let activePageId = normalizeSettingsPageId(options.initialPage, SETTINGS_PAGES[0].id);
  let query = String(searchInput?.value ?? "");
  let matchCount = 0;
  let lastIntent = "settle";

  const isSearching = () => query.trim().length > 0;

  if (navContainer) {
    navContainer.setAttribute?.("role", "tablist");
    navContainer.setAttribute?.("aria-orientation", "vertical");
  }
  for (const item of navItems) {
    item.setAttribute?.("role", "tab");
  }
  if (emptyState) {
    emptyState.setAttribute?.("role", "status");
    emptyState.setAttribute?.("aria-live", "polite");
  }

  function syncNavAria() {
    for (const item of navItems) {
      const itemId = normalizeSettingsPageId(getPageIdFromElement(item), "");
      const selected = itemId === activePageId;
      item.setAttribute?.("aria-selected", String(selected));
      item.setAttribute?.("tabindex", selected ? "0" : "-1");
      item.classList?.toggle?.("is-active", selected);
      if (selected) item.setAttribute?.("aria-current", "page");
      else item.removeAttribute?.("aria-current");
    }
  }

  function syncEmptyState(visible) {
    if (!emptyState) return;
    emptyState.hidden = !visible;
    if (!visible) return;
    const textEl = emptyState.querySelector?.(".settings-empty-text");
    if (textEl) textEl.textContent = EMPTY_SEARCH_MESSAGE;
    if (!String(emptyState.textContent || "").includes(EMPTY_SEARCH_MESSAGE)) {
      emptyState.textContent = EMPTY_SEARCH_MESSAGE;
    }
  }

  function applyPanelFilter() {
    if (!isSearching()) {
      matchCount = 0;
      syncEmptyState(false);
      for (const panel of pageElements) {
        const panelId = normalizeSettingsPageId(getPageIdFromElement(panel), "");
        resetPanelVisibility(panel, panelId === activePageId);
      }
      return;
    }

    let total = 0;
    for (const panel of pageElements) {
      total += filterPanel(panel, query);
    }
    matchCount = total;
    syncEmptyState(total === 0);
  }

  function applyPanelMotion(intent) {
    const reduced = Boolean(getReducedMotion());
    const effective = reduced && intent === "enter" ? "settle" : intent;
    for (const panel of pageElements) {
      const panelId = normalizeSettingsPageId(getPageIdFromElement(panel), "");
      if (panelId === activePageId) {
        panel.setAttribute?.("data-motion-intent", effective);
        panel.classList?.toggle?.("is-entering", effective === "enter");
      } else {
        panel.removeAttribute?.("data-motion-intent");
        panel.classList?.remove?.("is-entering");
      }
    }
  }

  function selectPage(pageId) {
    const nextId = normalizeSettingsPageId(pageId, activePageId);
    const previousPageId = activePageId;
    const changed = nextId !== previousPageId;
    const intent = viewVisibilityIntent({ visible: true, hidden: changed, exiting: false });

    activePageId = nextId;
    lastIntent = intent;

    if (changed && scrollContainer) {
      scrollContainer.scrollTop = 0;
    }

    syncNavAria();
    if (!isSearching()) {
      applyPanelFilter();
      applyPanelMotion(intent);
    }

    options.onPageChange?.({
      pageId: activePageId,
      previousPageId,
      intent,
      reducedMotion: Boolean(getReducedMotion())
    });

    return { pageId: activePageId, previousPageId, intent, changed };
  }

  function setSearchQuery(nextQuery) {
    query = String(nextQuery ?? "");
    applyPanelFilter();
    syncNavAria();
    options.onSearchChange?.({
      query,
      matchCount,
      isSearching: isSearching(),
      activePageId
    });
  }

  function clearSearch() {
    if (searchInput) searchInput.value = "";
    setSearchQuery("");
  }

  function handleNavKeyDown(event) {
    const key = event?.key;
    if (!navItems.length) return false;
    if (key !== "ArrowDown" && key !== "ArrowUp" && key !== "Home" && key !== "End") {
      return false;
    }

    event.preventDefault?.();
    const currentIdx = navItems.findIndex((item) => {
      if (event.target && item === event.target) return true;
      return normalizeSettingsPageId(getPageIdFromElement(item), "") === activePageId;
    });
    const baseIdx = currentIdx >= 0 ? currentIdx : 0;

    let nextIdx = baseIdx;
    if (key === "ArrowDown") nextIdx = (baseIdx + 1) % navItems.length;
    else if (key === "ArrowUp") nextIdx = (baseIdx - 1 + navItems.length) % navItems.length;
    else if (key === "Home") nextIdx = 0;
    else if (key === "End") nextIdx = navItems.length - 1;

    const targetTab = navItems[nextIdx];
    selectPage(getPageIdFromElement(targetTab));
    targetTab?.focus?.();
    return true;
  }

  function handleRootKeyDown(event) {
    const key = event?.key;
    if (!key) return false;

    if ((event.ctrlKey || event.metaKey) && key.toLowerCase() === "f") {
      event.preventDefault?.();
      searchInput?.focus?.();
      searchInput?.select?.();
      return true;
    }

    if (key === "/" && !event.ctrlKey && !event.metaKey && !event.altKey) {
      if (isEditableTarget(event.target)) return false;
      event.preventDefault?.();
      searchInput?.focus?.();
      return true;
    }

    if (key === "Escape") {
      event.preventDefault?.();
      const currentValue = searchInput ? String(searchInput.value ?? "") : query;
      if (currentValue.length > 0 || query.length > 0) {
        clearSearch();
      } else {
        options.onClose?.();
      }
      return true;
    }

    return false;
  }

  function handleKeyDown(event) {
    return handleNavKeyDown(event) || handleRootKeyDown(event);
  }

  const cleanups = [];
  for (const item of navItems) {
    const onClick = () => selectPage(getPageIdFromElement(item));
    item.addEventListener?.("click", onClick);
    cleanups.push(() => item.removeEventListener?.("click", onClick));
  }

  if (searchInput) {
    const onInput = () => setSearchQuery(searchInput.value);
    searchInput.addEventListener?.("input", onInput);
    cleanups.push(() => searchInput.removeEventListener?.("input", onInput));
  }

  if (clearButton) {
    const onClear = () => {
      clearSearch();
      searchInput?.focus?.();
    };
    clearButton.addEventListener?.("click", onClear);
    cleanups.push(() => clearButton.removeEventListener?.("click", onClear));
  }

  if (navContainer) {
    navContainer.addEventListener?.("keydown", handleNavKeyDown);
    cleanups.push(() => navContainer.removeEventListener?.("keydown", handleNavKeyDown));
  }

  if (root) {
    root.addEventListener?.("keydown", handleRootKeyDown);
    cleanups.push(() => root.removeEventListener?.("keydown", handleRootKeyDown));
  }

  // 初始化首次可见状态
  syncNavAria();
  applyPanelFilter();
  applyPanelMotion("settle");

  return {
    getState() {
      return {
        activePageId,
        query,
        matchCount,
        isSearching: isSearching(),
        lastIntent
      };
    },
    selectPage,
    setSearchQuery,
    clearSearch,
    handleKeyDown,
    destroy() {
      for (const fn of cleanups) fn();
    }
  };
}
