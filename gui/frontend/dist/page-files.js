import { escapeHtml, icon } from "./components.js";
import { createExplorerRefresh } from "./explorer-refresh.js";
import { createWorkTreeView, renderWorkTreeHTML } from "./worktree-view.js";
import { flashResizePill, hideResizePill, showResizePill } from "./resize-pill.js";
import { invokeBridge } from "./bridge-api.js";

// page-files.js — 右栏「资源」页：左侧内容详情 + 右侧文件导航（R4 两栏）。
//
// 生态位：right-pages.js 的注册表按页面 id "files" 找到本模块的 mount，把页面
// 内容区（一个空 section）交给它。数据只有两个面：导航 = WorkspaceTree /
// WorkspaceFileCount；详情 = 既有文件详情抽屉（file-preview.js 的控制器，正文读取
// 与落盘端口都由它消费）。
//
// 详情位**不另建预览器**：index.html 里既有的 `#code-split`（多文件 chip、只读
// 渲染、编辑、Ctrl+S 保存、脏守卫、markdown/html/pdf/图片/office 分派）整节点
// 被移进本页的 `.files-detail`。app.js 的控制器绑定在节点身份上，移动不破坏；
// 页面关闭后节点由本模块的模块级引用保住，下次挂载原样放回。
//
// 布局不新写一套：整页就是既有 `.code-split` 四态（预览 / 分隔 / 副页独占 /
// 28px 竖轨）。外层 split 的 `preview` 格放文件导航、`panes` 格放内容详情，
// 二者用 `dir="rtl"` 翻转栅格行内方向，于是导航落在右侧、内容详情占据左侧剩余
// 宽度；收起导航 = 既有 `.is-preview-collapsed`（28px 竖轨），宽度记忆与拖拽/
// 键盘 ±24px 沿用 `seelex.preview-pane-width` 与 `--preview-w`。
//
// 边界：
//   · import 期不访问 window / document；DOM 只在 mount 后使用。
//   · 不订阅 seelex:event、不持有第二份快照：update(model) 只用来识别工作区切换。
//   · 树点击只做一件事：在 document 上分发 OPEN_FILE_PREVIEW_EVENT，由 app.js
//     的唯一监听转调既有 openFilePreview。页面不读取正文、不渲染、不保存。
//   · 不另设工作树卡片：导航容器只有一个（worktree-view.js 的树）。

// OPEN_FILE_PREVIEW_EVENT 是「资源页树点击 → 既有文件详情抽屉」的**唯一**通道。
// 事件名只有这一份：本模块分发，app.js 导入同一个常量注册监听。页面不引用
// app.js、不自己 new 控制器，也不复制任何读取/渲染/保存逻辑。
export const OPEN_FILE_PREVIEW_EVENT = "seelex:open-file-preview";

// 宽度记忆与旧「文件详情」抽屉同一键：宽度语义 = split 的 preview 列。
const WIDTH_KEY = "seelex.preview-pane-width";
// 导航列的下限/上限：上限保证内容详情始终是「左大半」（不随拖拽变成窄条）。
const NAV_MIN_WIDTH = 180;
const NAV_MAX_WIDTH = 320;
const NAV_DEFAULT_WIDTH = 220;
const NAV_STEP_PX = 24;
// 拖拽时给内容详情留的最小宽度（容器过窄时按下限兜底，不把详情压成 0）。
const DETAIL_MIN_WIDTH = 220;

// PAGE_FILES_CSS 只补本页自身需要的表现：导航列卡片伸缩、搜索、选中行、详情位，
// 以及把既有 `#code-split`（抽屉）收成详情位的单列形态。四态布局仍归 styles.css；
// 这里不复制色值/半径，全部只吃语义 token。
const PAGE_FILES_CSS = `
[data-page-files] { display: flex; flex: 1 1 auto; flex-direction: column; min-width: 0; min-height: 0; height: 100%; }
[data-page-files] .files-page { display: flex; flex-direction: column; flex: 1 1 auto; min-width: 0; min-height: 0; }
[data-page-files] .files-split { flex: 1 1 auto; min-width: 0; min-height: 0; }
[data-page-files] .files-nav-card { flex: 1 1 auto; min-width: 0; min-height: 0; }
/* 导航头一行放下：标题不换行、搜索框吃掉剩余宽度、收起键固定 24px。
   窄栏下标题曾被压成竖排（2026-12-11 实拍）。 */
[data-page-files] .code-pane-head { flex-wrap: nowrap; }
[data-page-files] .code-pane-title { flex: none; white-space: nowrap; }
[data-page-files] .files-search {
  flex: 1 1 60px;
  min-width: 60px;
  height: 26px;
  padding: 0 8px;
  border: 1px solid var(--border);
  border-radius: var(--r-sm);
  background: var(--bg);
  color: var(--text);
  font: 12px var(--font-ui);
}
[data-page-files] .files-search:focus-visible { outline: none; border-color: var(--accent); }
[data-page-files] .files-count { color: var(--faint); font: 12px var(--font-mono); white-space: nowrap; }
/* 详情位：既有 #code-split 与空态提示叠在同一格；抽屉展开时提示隐藏。 */
[data-page-files] .files-detail {
  grid-area: panes;
  display: grid;
  grid-template-areas: "detail";
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}
[data-page-files] .files-detail > * { grid-area: detail; min-width: 0; min-height: 0; }
[data-page-files] .files-empty {
  display: none;
  place-items: center;
  padding: 14px;
  color: var(--faint);
  text-align: center;
  font: 12px var(--font-ui);
}
[data-page-files] #code-split:not(.is-preview-open) + .files-empty { display: grid; }
[data-page-files] #code-split { width: 100%; height: 100%; min-height: 0; }
/* 抽屉在详情位里只有一个面：预览列独占（内容详情的多文件 chip / 编辑器）。
   panes 格（旧工作树 / 提交记录 / 工作区更改）随 R9 删除，宽度算式收成一列。 */
[data-page-files] #code-split.is-preview-open { grid-template-areas: "preview"; grid-template-columns: minmax(0, 1fr); }
[data-page-files] #code-split.is-preview-open.is-preview-collapsed { grid-template-areas: "preview"; grid-template-columns: 28px; }
[data-page-files] #code-split #file-preview-divider { display: none; }
[data-page-files] #code-split .file-preview-pane { border-left: 0; padding: 6px 0 0; }
/* 「隐藏工作树与提交记录」随三面板一起退场：详情位里没有可隐蔽的另一侧。 */
[data-page-files] #file-preview-hide-panes { display: none; }
[data-page-files] .tree-row.is-selected { background: var(--hl-fill); }
`;

// 搜索态渲染用的空树状态（只含文件，不展开目录，也就没有可点的 dir 行）。
const FILTERED_TREE_STATE = {
  expanded: new Set(),
  children: new Map(),
  loading: new Set(),
  truncated: new Map(),
  error: ""
};

// 页面样式表只注入一次（同一份定义，多个宿主共用）。
let stylesInjected = false;
function ensurePageStyles(doc) {
  if (stylesInjected || !doc) return;
  const style = doc.createElement("style");
  style.setAttribute("data-page-styles", "files");
  style.textContent = PAGE_FILES_CSS;
  (doc.head || doc.documentElement || doc.body)?.appendChild?.(style);
  stylesInjected = true;
}

// filterLoadedFiles 是搜索过滤的唯一判据：只遍历「已加载」的树（根列表 + 已展开
// 目录的缓存子级），按完整路径或文件名做大小写不敏感子串匹配；目录本身不进入
// 结果（搜索给的是文件清单，展开态不参与）。返回扁平文件列表。
export function filterLoadedFiles(entries, state, query) {
  const needle = String(query ?? "").trim().toLowerCase();
  const out = [];
  const walk = list => {
    for (const entry of Array.isArray(list) ? list : []) {
      if (!entry || typeof entry !== "object") continue;
      if (entry.type === "dir") {
        walk(state?.children?.get?.(entry.path));
        continue;
      }
      const path = String(entry.path ?? "").toLowerCase();
      const name = String(entry.name ?? "").toLowerCase();
      if (!needle || path.includes(needle) || name.includes(needle)) out.push(entry);
    }
  };
  walk(entries);
  return out;
}

function noopHandle() {
  return { update() {}, destroy() {} };
}

// drawerSplit 是既有 `#code-split` 的模块级引用：页面关闭时 innerHTML 会把它从
// 文档里摘下，但节点身份不能丢（app.js 的控制器与 elements 登记仍指向它）。
// 下次挂载按同一个 doc 直接放回详情位，不再按 id 重新查找。
let drawerSplit = null;

function resolveDrawerSplit(doc) {
  if (drawerSplit && drawerSplit.ownerDocument === doc) return drawerSplit;
  const found = typeof doc?.getElementById === "function" ? doc.getElementById("code-split") : null;
  drawerSplit = found || null;
  return drawerSplit;
}

export function mount(host, ports = { invoke: invokeBridge }) {
  const invoke = typeof ports?.invoke === "function" ? ports.invoke : invokeBridge;
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!host || !doc) return noopHandle();

  ensurePageStyles(doc);
  host.dataset.pageFiles = "true";
  host.innerHTML = "";

  const el = (tag, className = "") => {
    const node = doc.createElement(tag);
    if (className) node.className = className;
    return node;
  };

  // ── 骨架：.code-split 四态（内容详情 / 分隔条 / 文件导航）──────────────
  const page = el("div", "files-page");
  const split = el("div", "code-split is-preview-open files-split");
  split.dataset.filesSplit = "true";
  // 栅格行内方向翻转：preview 列（文件导航）落在右侧，panes 列（内容详情）拿左侧
  // 剩余宽度。四态类名与列宽算式仍是 styles.css 那一份，这里只改方向。
  split.setAttribute("dir", "rtl");
  split.setAttribute("role", "group");
  split.setAttribute("aria-label", "资源：内容详情与文件导航");

  const nav = el("section", "file-preview-pane");
  nav.dataset.filesNav = "true";
  nav.setAttribute("dir", "ltr");
  nav.setAttribute("aria-label", "文件导航");

  const rail = el("button", "file-preview-rail");
  rail.type = "button";
  rail.dataset.filesNavExpand = "true";
  rail.title = "展开文件导航";
  rail.setAttribute("aria-label", "展开文件导航");
  const railLabel = el("span", "file-preview-rail-label");
  railLabel.textContent = "文件";
  rail.appendChild(railLabel);

  const navCard = el("div", "code-pane files-nav-card");
  const navHead = el("div", "code-pane-head");
  const navTitle = el("span", "code-pane-title");
  navTitle.textContent = "文件";
  const countEl = el("span", "files-count");
  countEl.dataset.filesCount = "true";
  const search = el("input", "files-search");
  search.type = "search";
  search.placeholder = "搜索文件";
  search.dataset.filesSearch = "true";
  search.setAttribute("aria-label", "搜索文件");
  const collapse = el("button", "code-pane-refresh");
  collapse.type = "button";
  collapse.dataset.filesNavCollapse = "true";
  collapse.title = "收起文件导航";
  collapse.setAttribute("aria-label", "收起文件导航");
  collapse.innerHTML = icon("chevron-right", 14);
  navHead.append(navTitle, countEl, search, collapse);

  const treeHost = el("div", "code-pane-body worktree-view");
  treeHost.dataset.filesTree = "true";
  navCard.append(navHead, treeHost);
  nav.append(rail, navCard);

  const divider = el("div", "file-split-divider");
  divider.dataset.filesDivider = "true";
  divider.setAttribute("role", "separator");
  divider.setAttribute("aria-orientation", "vertical");
  divider.setAttribute("aria-label", "调整文件导航宽度");
  divider.setAttribute("tabindex", "0");

  // 详情位：既有 #code-split 抽屉整节点移进来（节点身份不变，控制器继续生效）。
  const detail = el("section", "files-detail");
  detail.dataset.filesDetail = "true";
  detail.setAttribute("dir", "ltr");
  detail.setAttribute("aria-label", "内容详情");
  const drawer = resolveDrawerSplit(doc);
  if (drawer) detail.appendChild(drawer);
  const empty = el("div", "files-empty");
  empty.dataset.filesEmpty = "true";
  empty.textContent = "从文件列表选择文件";
  detail.appendChild(empty);

  split.append(nav, divider, detail);
  page.appendChild(split);
  host.appendChild(page);

  // ── 文件导航：工作树 + 搜索过滤 + 选中行 ───────────────────────────────
  let selectedPath = "";
  let query = "";

  // requestPreview 是树点击的唯一出口：只分发事件，打开/读取/渲染/保存全部归
  // app.js 转调的既有 openFilePreview 与 file-preview.js 控制器。
  function requestPreview(entry) {
    const path = String(entry?.path || "");
    if (!path) return;
    selectedPath = path;
    paintSelection();
    const detail = { path, name: String(entry?.name || path.split("/").pop() || path) };
    if (typeof doc.dispatchEvent !== "function" || typeof CustomEvent !== "function") return;
    doc.dispatchEvent(new CustomEvent(OPEN_FILE_PREVIEW_EVENT, { detail }));
  }

  const tree = createWorkTreeView(treeHost, {
    loadDir: relPath => invoke("WorkspaceTree", relPath, 1),
    onOpenFile: entry => requestPreview(entry)
  });

  function paintSelection() {
    if (typeof treeHost.querySelectorAll !== "function") return;
    for (const button of treeHost.querySelectorAll("[data-file-open]")) {
      const row = button.closest?.(".tree-row");
      row?.classList?.toggle?.("is-selected", button.dataset.fileOpen === selectedPath);
    }
  }

  function renderNav() {
    const needle = query.trim().toLowerCase();
    if (!needle) {
      tree.renderRoot(tree.current());
      paintSelection();
      return;
    }
    const matches = filterLoadedFiles(tree.current(), tree.state, needle);
    if (matches.length === 0) {
      treeHost.innerHTML = '<div class="worktree-empty">没有匹配的文件</div>';
      return;
    }
    treeHost.innerHTML = renderWorkTreeHTML(matches, FILTERED_TREE_STATE);
  }

  search.addEventListener("input", () => {
    query = String(search.value || "");
    renderNav();
  });
  search.addEventListener("keydown", event => {
    if (event.key !== "Escape" || !query) return;
    event.preventDefault();
    search.value = "";
    query = "";
    renderNav();
  });

  // ── 数据面：single-flight 刷新（explorer-refresh.js）────────────────────
  let count = null;

  function renderCount() {
    if (!count) {
      countEl.textContent = "";
      return;
    }
    const files = Number(count.files) || 0;
    countEl.textContent = `${files} 文件${count.truncated ? "…" : ""}`;
  }

  // root 只是陈旧读数的隔离键：工作区由宿主/Bridge 解析，页面拿不到根路径，
  // 也就没有第二份根判据；工作区切换时用 setRoot 递增代次作废旧响应。
  const refresh = createExplorerRefresh({
    load: pageId => (pageId === "count" ? invoke("WorkspaceFileCount") : invoke("WorkspaceTree", "", 1)),
    commit: entries => {
      for (const { page: pageId, data } of entries) {
        if (pageId === "tree") tree.renderRoot(data?.entries);
        else {
          count = data || null;
          renderCount();
        }
      }
      if (query.trim()) renderNav();
      else paintSelection();
    },
    onError: error => {
      treeHost.innerHTML = `<div class="worktree-error">${escapeHtml(error?.message || String(error))}</div>`;
    }
  });

  function reload() {
    void refresh.refresh(["tree", "count"]);
  }

  // ── 宽度记忆 + 拖拽分隔条 + 键盘 ±24px ────────────────────────────────
  function readStoredWidth() {
    try {
      const raw = Number(globalThis.localStorage?.getItem(WIDTH_KEY));
      return Number.isFinite(raw) && raw > 0 ? raw : 0;
    } catch {
      return 0;
    }
  }

  function storeWidth(value) {
    try {
      globalThis.localStorage?.setItem(WIDTH_KEY, String(value));
    } catch {
      /* 无存储环境忽略 */
    }
  }

  function clampNavWidth(value) {
    const rect = split.getBoundingClientRect?.();
    const room = rect && rect.width > 0 ? Math.max(NAV_MIN_WIDTH, rect.width - 6 - DETAIL_MIN_WIDTH) : NAV_MAX_WIDTH;
    const max = Math.min(NAV_MAX_WIDTH, room);
    return Math.min(max, Math.max(NAV_MIN_WIDTH, Math.round(Number(value) || 0)));
  }

  function applyWidth() {
    split.style.setProperty("--preview-w", `${navWidth}px`);
  }

  let navWidth = clampNavWidth(readStoredWidth() || NAV_DEFAULT_WIDTH);
  applyWidth();

  collapse.addEventListener("click", () => split.classList.add("is-preview-collapsed"));
  rail.addEventListener("click", () => split.classList.remove("is-preview-collapsed"));

  divider.addEventListener("pointerdown", event => {
    if (event.button !== 0) return;
    event.preventDefault();
    const win = doc.defaultView || (typeof window !== "undefined" ? window : null);
    if (!win?.addEventListener) return;
    divider.classList.add("is-dragging");
    const move = moveEvent => {
      const rect = split.getBoundingClientRect?.();
      navWidth = clampNavWidth((rect?.right || 0) - moveEvent.clientX);
      applyWidth();
      showResizePill(`${navWidth} px`, moveEvent.clientX, moveEvent.clientY);
    };
    const up = () => {
      divider.classList.remove("is-dragging");
      storeWidth(navWidth);
      hideResizePill();
      win.removeEventListener("pointermove", move);
      win.removeEventListener("pointerup", up);
    };
    win.addEventListener("pointermove", move);
    win.addEventListener("pointerup", up);
  });

  divider.addEventListener("keydown", event => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    event.preventDefault();
    // 导航在右：ArrowLeft（把分隔条向左拖）加宽导航，ArrowRight 收窄。
    const step = event.key === "ArrowLeft" ? NAV_STEP_PX : -NAV_STEP_PX;
    navWidth = clampNavWidth(navWidth + step);
    applyWidth();
    storeWidth(navWidth);
    const rect = divider.getBoundingClientRect?.();
    flashResizePill(`${navWidth} px`, (rect?.left || 0) + (rect?.width || 0) / 2, (rect?.top || 0) + (rect?.height || 0) / 2);
  });

  // ── 生命周期 ──────────────────────────────────────────────────────────
  refresh.setRoot("workspace");
  reload();

  let workspaceID = "";

  function update(model) {
    const id = String(model?.snapshot?.current_workspace?.id || "");
    if (!id) return;
    if (!workspaceID) {
      workspaceID = id;
      // 首份快照只建立基线（挂载时已拉过一次）；若那次因未绑定工作区而失败，
      // 这里补一次。
      if (!refresh.inFlight() && count === null) {
        refresh.setRoot(`workspace:${id}`);
        reload();
      }
      return;
    }
    if (id === workspaceID) return;
    workspaceID = id;
    selectedPath = "";
    tree.reset();
    count = null;
    renderCount();
    refresh.setRoot(`workspace:${id}`);
    reload();
  }

  function destroy() {
    // 抽屉节点不销毁：只从本页摘下（模块级引用保住节点身份），下次挂载放回详情位。
    host.innerHTML = "";
  }

  return { update, destroy };
}
