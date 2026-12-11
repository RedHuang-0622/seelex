import { animateSpring } from "./spring-motion.js";
import { prefersReducedMotion } from "./motion.js";
import { mount as mountStatus, mountSessionPage, NO_PROJECT_LABEL } from "./page-status.js";
import { mount as mountWorkbench } from "./page-workbench.js";
import { mount as mountFiles } from "./page-files.js";
import { mount as mountGit } from "./page-git.js";
import { mount as mountSubagent } from "./page-subagent.js";
import { mount as mountSettings } from "./page-settings.js";
import { mount as mountTerminal } from "./page-terminal.js";
import { definePage } from "./page-factory.js";

// right-pages.js — 右栏「可开可关的子页体系」的**唯一注册表与路由判据**。
//
// 生态位：右栏页面 = 一个 id + 标题 + 图标 + 一个页面模块（mount(host)）+ 一组端口。
// 页面清单只写在这里：浮岛跳转、页面栏、快捷键、起始引导页都从这里解析，app.js
// 只做接线（把 DOM 宿主与事件交给本模块），不持有第二份页面清单。
//
// 边界：
//   · 本模块在 import 期不访问 window / document / wails——`node --test` 可直接
//     import；DOM 通过 options 注入（doc / body / tabsHost / stackHost），测试用替身。
//   · 路由判据只有 resolvePage 一处：未知 id 回落 status；详情子页（chat:<subID> /
//     session:<id> / commit:<hash>）只能由页面用 openPage 显式打开，不参与跳转解析。
//   · 动效复用一处：入场走 spring-motion.js 的 animateSpring，reduced-motion 判据
//     只认 motion.js 的 prefersReducedMotion，本文件不写第二份系统偏好查询。
//   · 让位 = body 类切换（is-pane-wide）+ 几何即时更新；弹簧只动 opacity / transform。

const ENTER_TRANSLATE_PX = 6; // 页面入场位移（宪法 A06：≤ 8px）
const WIDE_TRANSLATE_PX = 8; // 展开让位位移（宪法 A03/A06：≤ 8px）

// 起始引导的会话入口标题。会话 id 与项目名都从 setModel 推进来的同一份快照解析，
// 项目显示名只取 current_workspace.name（缺省「未选择项目」），绝不读取项目根路径。
const GUIDE_SESSION_TITLE = "本项目主会话";

// BUILTIN_PAGES 是页面体系的**唯一内置清单**。mount 直接挂在这里，避免再写一份
// id → 模块的对照表（两份清单会一起漂移）。definePage 只校验/冻结描述符，重复 id
// 的处置仍归本注册表。
export const BUILTIN_PAGES = Object.freeze([
  definePage({ id: "status", title: "状态", icon: "runtime", shortcut: "Ctrl+1", mount: mountStatus }),
  definePage({ id: "workbench", title: "工作台", icon: "board", shortcut: "Ctrl+2", mount: mountWorkbench }),
  definePage({ id: "files", title: "资源", icon: "folder", shortcut: "Ctrl+3", mount: mountFiles }),
  definePage({ id: "git", title: "Git", icon: "branch", shortcut: "Ctrl+4", mount: mountGit }),
  definePage({ id: "subagent", title: "子代理", icon: "subagents", shortcut: "Ctrl+5", mount: mountSubagent }),
  definePage({ id: "settings", title: "设置", icon: "settings", shortcut: "Ctrl+6", mount: mountSettings }),
  definePage({ id: "terminal", title: "终端", icon: "terminal", shortcut: "Ctrl+7", mount: mountTerminal })
]);

const BUILTIN_BY_ID = new Map(BUILTIN_PAGES.map(page => [page.id, page]));

// 快捷键索引从 BUILTIN_PAGES 派生（"Ctrl+1" → 键 "1"），不另写一份键表。
const SHORTCUT_PAGE = new Map(
  BUILTIN_PAGES
    .filter(page => page.shortcut)
    .map(page => [page.shortcut.split("+").pop(), page.id])
);

// isBuiltinPage 判定一个跳转目标是否属于页面体系（浮岛/页面栏/快捷键共用）。
export function isBuiltinPage(id) {
  return BUILTIN_BY_ID.has(String(id ?? ""));
}

// resolvePage 是跳转的**唯一回落判据**：只接受内置页面 id，其余一律回落 status。
// 详情子页不走这里，它们由页面用 openPage(id, { title, mount }) 显式打开。
export function resolvePage(id) {
  const key = String(id ?? "");
  return BUILTIN_BY_ID.has(key) ? key : "status";
}

// pageIdForShortcut 把 Ctrl+数字 的键位翻成页面 id（无绑定返回空串）。
export function pageIdForShortcut(key) {
  return SHORTCUT_PAGE.get(String(key ?? "")) || "";
}

function resolveDocument(doc) {
  if (doc) return doc;
  return typeof document !== "undefined" ? document : null;
}

function createElement(doc, tag) {
  return doc.createElement(tag);
}

// 页面模块之间（状态页 → 会话详情、子代理页 → 会话详情、Git 页 → diff 预览）
// 需要打开另一个页面，但控制器实例归 app.js 所有。requestPage 是**唯一**的
// 跨模块打开口：转发给当前活动控制器，页面不引用 app.js、不自己 new 控制器。
let activeController = null;
export function requestPage(id, pageOptions = {}) {
  return activeController ? activeController.openPage(id, pageOptions) : null;
}

// createRightPages 组装一个页面控制器：页签条、页面堆栈、起始引导页和让位开关。
// 返回的对象是应用层唯一页面状态；调用方（app.js）只通过它开/关/激活页面。
export function createRightPages(options = {}) {
  const doc = resolveDocument(options.doc);
  const body = options.body || null;
  const tabsHost = options.tabsHost || null;
  const stackHost = options.stackHost || null;
  const onChange = typeof options.onChange === "function" ? options.onChange : null;

  const nodes = new Map(); // 页面 id → { tab, body, title, handle }
  let activeId = "";
  let wide = false;
  let guide = null;
  // 引导里的「本项目主会话」行是唯一随快照变化的行：按 page key + 项目名的签名
  // 增量重建，避免每次 setModel 都重排七行静态入口。
  let guideSessionRow = null;
  let guideSessionSignature = "";
  let draggingId = "";
  // model 是 app.js 推给页面的**同一份快照读数**（不是第二份状态）：页面不订阅
  // 事件流、不维护自己的 snapshot，只按收到的 model 渲染。
  let model = null;

  function notify() {
    if (onChange) onChange({ activeId, wide, openIds: [...nodes.keys()] });
  }

  // guideSessionTarget 从同一份 model.snapshot 解析引导的会话入口；没有当前会话
  // 就没有这一行，不做任何推断或兜底会话。
  function guideSessionTarget() {
    const snapshot = model?.snapshot || null;
    const sessionID = String(snapshot?.session?.id ?? "");
    if (!sessionID) return null;
    const name = snapshot?.current_workspace?.name;
    return {
      sessionID,
      id: `session:${sessionID}`,
      projectName: name ? String(name) : NO_PROJECT_LABEL
    };
  }

  // openGuideSession 打开与当前会话页同形的副页会话：mount 只转给 page-status.js
  // 的页面壳（唯一会话详情实现），model 由控制器在打开时立即补推同一份快照。
  function openGuideSession(target) {
    openPage(target.id, {
      title: GUIDE_SESSION_TITLE,
      icon: "message",
      mount: host => mountSessionPage(host, {
        sessionID: target.sessionID,
        projectName: target.projectName,
        model
      })
    });
  }

  // syncGuideSessionRow 把引导末尾的会话入口对齐到当前快照：有会话就追加一行
  // （icon 与详情页一致用 message，key 为 session:<id>），没有就退场。签名不变时
  // 保留原节点，避免每次渲染重排静态入口。
  function syncGuideSessionRow() {
    if (!guide || !doc) return;
    const target = guideSessionTarget();
    const signature = target ? `${target.id}\u0000${target.projectName}` : "";
    if (signature === guideSessionSignature) return;
    if (guideSessionRow) guideSessionRow.remove?.();
    guideSessionRow = null;
    guideSessionSignature = "";
    if (!target) return;
    const row = createElement(doc, "button");
    row.type = "button";
    row.className = "right-pages-guide-row is-session";
    row.dataset.page = target.id;
    row.setAttribute("aria-label", `${GUIDE_SESSION_TITLE}：${target.projectName}`);
    const iconHost = createElement(doc, "span");
    iconHost.className = "right-pages-guide-icon";
    iconHost.dataset.icon = "message";
    const name = createElement(doc, "span");
    name.className = "right-pages-guide-name";
    name.textContent = GUIDE_SESSION_TITLE;
    row.appendChild(iconHost);
    row.appendChild(name);
    row.addEventListener("click", () => openGuideSession(target));
    guide.appendChild(row);
    guideSessionRow = row;
    guideSessionSignature = signature;
  }

  // ensureGuide 惰性创建起始引导页：全关（或显式 +）时显示，列出七个内置页面
  // 与各自快捷键。它是页面堆栈里的一个常驻节点，不占页签，因此不会被 × 关掉。
  function ensureGuide() {
    if (guide || !doc || !stackHost) return guide;
    guide = createElement(doc, "div");
    guide.className = "right-pages-guide";
    guide.setAttribute("role", "region");
    guide.setAttribute("aria-label", "起始引导");
    for (const page of BUILTIN_PAGES) {
      const row = createElement(doc, "button");
      row.type = "button";
      row.className = "right-pages-guide-row";
      row.dataset.page = page.id;
      row.setAttribute("aria-label", `${page.title} ${page.shortcut}`);
      const iconHost = createElement(doc, "span");
      iconHost.className = "right-pages-guide-icon";
      iconHost.dataset.icon = page.icon;
      const name = createElement(doc, "span");
      name.className = "right-pages-guide-name";
      name.textContent = page.title;
      const key = createElement(doc, "kbd");
      key.className = "right-pages-guide-key";
      key.textContent = page.shortcut;
      row.appendChild(iconHost);
      row.appendChild(name);
      row.appendChild(key);
      row.addEventListener("click", () => openPage(page.id));
      guide.appendChild(row);
    }
    stackHost.appendChild(guide);
    syncGuideSessionRow();
    return guide;
  }

  // refreshChrome 把「激活页 / 页签选中态 / 页面可见性 / 引导页可见性」一次收敛，
  // 页面状态只有 activeId 一处事实。
  function refreshChrome() {
    const active = nodes.get(activeId) || null;
    for (const [id, entry] of nodes) {
      const on = id === activeId;
      entry.tab.classList.toggle("is-active", on);
      entry.tab.setAttribute("aria-selected", String(on));
      entry.body.hidden = !on;
    }
    const guideNode = ensureGuide();
    if (guideNode) guideNode.hidden = Boolean(active);
    notify();
  }

  function springIn(element, direction) {
    if (!element || prefersReducedMotion()) return;
    animateSpring(element, "enter", [
      { opacity: 0, transform: `translateX(${direction * ENTER_TRANSLATE_PX}px)` },
      { opacity: 1, transform: "translateX(0)" }
    ], { fill: "none" });
  }

  function bindDrag(tab, id) {
    tab.draggable = true;
    tab.addEventListener("dragstart", event => {
      draggingId = id;
      tab.classList.add("is-dragging");
      event.dataTransfer?.setData?.("text/plain", id);
    });
    tab.addEventListener("dragend", () => {
      draggingId = "";
      tab.classList.remove("is-dragging");
    });
    tab.addEventListener("dragover", event => event.preventDefault());
    tab.addEventListener("drop", event => {
      event.preventDefault();
      const fromId = draggingId || event.dataTransfer?.getData?.("text/plain") || "";
      draggingId = "";
      if (fromId && fromId !== id) reorderPages(fromId, id);
    });
  }

  function openPage(id, pageOptions = {}) {
    const key = String(id ?? "").trim();
    if (!key || !doc || !tabsHost || !stackHost) return null;
    const existing = nodes.get(key);
    if (existing) {
      activatePage(key);
      return existing.body;
    }
    const builtin = BUILTIN_BY_ID.get(key) || null;
    const title = pageOptions.title || builtin?.title || key;
    const iconName = pageOptions.icon || builtin?.icon || "";

    const tab = createElement(doc, "div");
    tab.className = "right-page-tab";
    tab.dataset.pageId = key;
    tab.setAttribute("role", "tab");
    tab.setAttribute("tabindex", "0");
    tab.setAttribute("title", title);

    if (iconName) {
      const iconHost = createElement(doc, "span");
      iconHost.className = "right-page-tab-icon";
      iconHost.dataset.icon = iconName;
      tab.appendChild(iconHost);
    }
    const label = createElement(doc, "span");
    label.className = "right-page-tab-label";
    label.textContent = title;
    tab.appendChild(label);

    const closeButton = createElement(doc, "button");
    closeButton.type = "button";
    closeButton.className = "right-page-tab-close";
    closeButton.setAttribute("aria-label", `关闭 ${title}`);
    closeButton.textContent = "×";
    closeButton.addEventListener("click", event => {
      event.stopPropagation();
      closePage(key);
    });
    tab.appendChild(closeButton);

    tab.addEventListener("click", () => activatePage(key));
    tab.addEventListener("keydown", event => {
      if (event.key !== "Enter" && event.key !== " ") return;
      event.preventDefault();
      activatePage(key);
    });
    bindDrag(tab, key);

    const pageBody = createElement(doc, "section");
    pageBody.className = "right-page";
    pageBody.dataset.pageId = key;
    pageBody.setAttribute("role", "tabpanel");
    pageBody.setAttribute("aria-label", title);
    pageBody.hidden = true;

    const mount = typeof pageOptions.mount === "function" ? pageOptions.mount : builtin?.mount;
    // mount 可以返回一个页面句柄：{ update(model), destroy() }。update 只接收
    // app.js 推进来的同一份快照；destroy 在页面关闭时取消定时器 / 订阅，避免泄漏。
    const mounted = typeof mount === "function" ? mount(pageBody) : null;
    const handle = typeof mounted === "function"
      ? { destroy: mounted }
      : (mounted && typeof mounted === "object" ? mounted : null);

    tabsHost.appendChild(tab);
    stackHost.appendChild(pageBody);
    nodes.set(key, { tab, body: pageBody, title, handle });
    activeId = key;
    refreshChrome();
    // 页签条可横向滚动：新开/激活的页签必须自己滚进可视区，否则从浮岛/引导页
    // 打开的页会在右端看不见（用户只看到旧页签）。
    tab.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    // 页面打开比首次快照晚时，立即补一次当前 model（页面不必自己轮询）。
    if (model) handle?.update?.(model);
    springIn(pageBody, 1);
    return pageBody;
  }

  function activatePage(id) {
    if (!nodes.has(id)) return false;
    activeId = id;
    refreshChrome();
    // 激活别的页签同理：切到被滚动条挡住的页时，页签条跟到可视区。
    nodes.get(id).tab.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    springIn(nodes.get(id).body, 1);
    return true;
  }

  function closePage(id) {
    const entry = nodes.get(id);
    if (!entry) return false;
    entry.handle?.destroy?.();
    entry.tab.remove?.();
    entry.body.remove?.();
    nodes.delete(id);
    if (activeId === id) {
      const ids = [...nodes.keys()];
      activeId = ids.length ? ids[ids.length - 1] : "";
    }
    refreshChrome();
    return true;
  }

  function reorderPages(fromId, toId) {
    const entries = [...nodes.entries()];
    const fromIndex = entries.findIndex(([key]) => key === fromId);
    const toIndex = entries.findIndex(([key]) => key === toId);
    if (fromIndex < 0 || toIndex < 0 || fromIndex === toIndex) return false;
    const [moved] = entries.splice(fromIndex, 1);
    entries.splice(toIndex, 0, moved);
    nodes.clear();
    for (const [key, entry] of entries) {
      nodes.set(key, entry);
      tabsHost.appendChild(entry.tab);
    }
    refreshChrome();
    return true;
  }

  // setModel 是页面数据的**唯一推进口**：app.js 每次渲染把同一份快照推进来，
  // 只有已挂载页面收到 update(model)，页面不自行订阅事件流或轮询快照。
  function setModel(next) {
    model = next || null;
    syncGuideSessionRow();
    for (const entry of nodes.values()) entry.handle?.update?.(model);
    return model;
  }

  // showGuide 让页面堆栈回到起始引导（打开页签保留，只是没有激活页）。
  function showGuide() {
    activeId = "";
    refreshChrome();
  }

  function setWide(on) {
    wide = Boolean(on);
    body?.classList.toggle("is-pane-wide", wide);
    if (stackHost && !prefersReducedMotion()) {
      const direction = wide ? 1 : -1;
      animateSpring(stackHost, "enter", [
        { opacity: 0, transform: `translateX(${direction * WIDE_TRANSLATE_PX}px)` },
        { opacity: 1, transform: "translateX(0)" }
      ], { fill: "none" });
    }
    notify();
    return wide;
  }

  function toggleWide() {
    return setWide(!wide);
  }

  // dock 回到常规停靠宽度（取消让位）。几何即时更新仍然只有类切换一条路。
  function dock() {
    return setWide(false);
  }

  // 控制器实例登记在返回前完成：requestPage 只转发给最后装配的那个控制器
  // （app.js 只装配一个；测试可以各自装配）。
  const controller = {
    openPage,
    closePage,
    activatePage,
    reorderPages,
    showGuide,
    setModel,
    setWide,
    toggleWide,
    dock,
    openIds: () => [...nodes.keys()],
    activeId: () => activeId,
    isOpen: id => nodes.has(id),
    isWide: () => wide,
    model: () => model
  };
  activeController = controller;
  return controller;
}
