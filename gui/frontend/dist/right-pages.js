import { animateSpring } from "./spring-motion.js";
import { prefersReducedMotion } from "./motion.js";
import { icon } from "./components.js";
import { agentTreeSourceOf, flattenAgentTreeSource } from "./agent-tree-source.js";
import { mount as mountStatus, mountSessionPage, NO_PROJECT_LABEL } from "./page-status.js";
import { mount as mountWorkbench } from "./page-workbench.js";
import { mount as mountFiles } from "./page-files.js";
import { mount as mountGit } from "./page-git.js";
import { mount as mountSubagent } from "./page-subagent.js";
import { mountSubagentConversation } from "./page-subagent.js";
import { mount as mountSettings } from "./page-settings.js";
import { mount as mountTerminal } from "./page-terminal.js";
import { mount as mountBrowserPage } from "./page-browser.js";
import { findPluginForSkill, mount as mountSkillPage, skillPageId, skillPageTitle } from "./page-skill.js";
import { mount as mountWebPage, webPageId, webPageTitle } from "./page-web.js";
import { definePage, ensurePageStyles } from "./page-factory.js";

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
const MAX_GUIDE_GROUP_ITEMS = 4; // 引导页子页拓展分组默认折叠阈值

// 起始引导的会话入口标题。会话 id 与项目名都从 setModel 推进来的同一份快照解析，
// 项目显示名只取 current_workspace.name（缺省「未选择项目」），绝不读取项目根路径。
const GUIDE_SESSION_TITLE = "本项目主会话";

const RIGHT_PAGES_GUIDE_CSS = `
.right-pages-guide {
  display: flex;
  flex-direction: column;
  gap: 14px;
  width: 100%;
  min-width: 0;
  min-height: 0;
  box-sizing: border-box;
  padding: 14px 16px 20px;
  overflow-x: hidden;
  overflow-y: auto;
}
.right-pages-guide[hidden] { display: none; }
/* seelex-motion:
   purpose=feedback
   trigger=focus
   cast=right-pages-guide-search, right-pages-guide-search-icon; static=right-pages-guide
   choreography=simultaneous
   reduced-motion=instant-state
*/
.right-pages-guide-search {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-width: 0;
  box-sizing: border-box;
  padding: 6px 10px;
  border-radius: var(--r-md);
  border: 1px solid var(--border);
  background: var(--surface);
  transition:
    background-color var(--duration-fast) var(--ease-out),
    box-shadow var(--duration-fast) var(--ease-out);
}
.right-pages-guide-search:focus-within {
  border-color: var(--accent);
  background: var(--surface-2);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--accent) 18%, transparent);
}
.right-pages-guide-search-icon,
.right-pages-guide-search-icon svg {
  width: 15px;
  height: 15px;
  flex: none;
  color: var(--muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
.right-pages-guide-search-icon {
  transition: color var(--duration-fast) var(--ease-out);
}
.right-pages-guide-search:focus-within .right-pages-guide-search-icon {
  color: var(--accent);
}
.right-pages-guide-search .right-pages-guide-input[type="text"] {
  flex: 1 1 auto;
  min-width: 0;
  width: 100%;
  height: auto;
  border: 0;
  margin: 0;
  padding: 0;
  background: transparent;
  color: var(--text);
  font: inherit;
  font-size: 13px;
  line-height: 1.4;
  outline: none;
  box-shadow: none;
}
.right-pages-guide-search .right-pages-guide-input[type="text"]:focus {
  border: 0;
  background: transparent;
  outline: none;
  box-shadow: none;
}
.right-pages-guide-search .right-pages-guide-input[type="text"]::placeholder { color: var(--faint); }
.right-pages-guide-clear {
  flex: none;
  border: 0;
  padding: 2px 5px;
  border-radius: var(--r-sm);
  background: transparent;
  color: var(--muted);
  font: inherit;
  font-size: 14px;
  line-height: 1;
  cursor: pointer;
  box-shadow: none;
  transition:
    color var(--duration-fast) var(--ease-out),
    background-color var(--duration-fast) var(--ease-out),
    transform var(--duration-fast) var(--ease-out);
}
.right-pages-guide-clear[hidden] { display: none; }
.right-pages-guide-clear:hover { color: var(--text); background: var(--surface-3); }
.right-pages-guide-clear:active {
  transform: scale(.94);
  transition-duration: var(--duration-micro);
}
.right-pages-guide-section {
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 100%;
  min-width: 0;
  box-sizing: border-box;
}
.right-pages-guide-section[hidden] { display: none; }
.right-pages-guide-group-head {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px 2px;
  min-width: 0;
}
.right-pages-guide-group-title {
  font-size: 12px;
  font-weight: 500;
  color: var(--muted);
  letter-spacing: .01em;
}
.right-pages-guide-group-count {
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--faint);
  padding: 1px 6px;
  border-radius: var(--r-sm);
  background: var(--surface-2);
}
.right-pages-guide-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 100%;
  min-width: 0;
}
/* seelex-motion:
   purpose=feedback
   trigger=hover
   cast=right-pages-guide-row, right-pages-guide-icon; static=right-pages-guide-list
   choreography=simultaneous
   reduced-motion=instant-state
*/
.right-pages-guide-row {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-width: 0;
  box-sizing: border-box;
  padding: 7px 10px;
  margin: 0;
  border: 0;
  box-shadow: none;
  border-radius: var(--r-md);
  background: transparent;
  color: var(--text-mid, var(--text));
  font: inherit;
  font-size: 13px;
  line-height: 1.35;
  text-align: left;
  cursor: pointer;
  transition:
    color var(--duration-fast) var(--ease-out),
    background-color var(--duration-fast) var(--ease-out),
    transform var(--duration-fast) var(--ease-out);
}
.right-pages-guide-row[hidden] { display: none; }
.right-pages-guide-row:hover {
  background: var(--surface-2);
  color: var(--text);
  border: 0;
  box-shadow: none;
}
.right-pages-guide-row:focus-visible {
  background: var(--surface-2);
  color: var(--text);
  border: 0;
  box-shadow: inset 0 0 0 1px var(--focus-ring);
  outline: none;
}
.right-pages-guide-row:active {
  background: var(--surface-3);
  transform: translateY(1px) scale(.985);
  transition-duration: var(--duration-micro);
}
.right-pages-guide-icon,
.right-pages-guide-icon svg {
  width: 16px;
  height: 16px;
  flex: none;
  color: var(--muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
.right-pages-guide-icon {
  transition:
    color var(--duration-fast) var(--ease-out),
    transform var(--duration-fast) var(--ease-out);
}
.right-pages-guide-row:hover .right-pages-guide-icon {
  color: var(--text);
  transform: translateX(1px);
}
.right-pages-guide-name {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.right-pages-guide-meta {
  flex: none;
  max-width: 40%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11px;
  color: var(--faint);
}
.right-pages-guide-key {
  flex: none;
  padding: 1px 4px;
  border: 0;
  background: transparent;
  color: var(--faint);
  font: 11px var(--font-mono);
}
.right-pages-guide-more {
  align-self: flex-start;
  border: 0;
  background: transparent;
  color: var(--muted);
  font: inherit;
  font-size: 12px;
  padding: 4px 10px;
  border-radius: var(--r-sm);
  cursor: pointer;
  box-shadow: none;
  transition:
    color var(--duration-fast) var(--ease-out),
    background-color var(--duration-fast) var(--ease-out),
    transform var(--duration-fast) var(--ease-out);
}
.right-pages-guide-more:hover { color: var(--text); background: var(--surface-2); }
.right-pages-guide-more:active {
  transform: translateY(1px) scale(.98);
  transition-duration: var(--duration-micro);
}
.right-pages-guide-more[hidden] { display: none; }
.right-pages-guide-empty {
  padding: 10px;
  font-size: 12px;
  color: var(--faint);
}
.right-pages-guide-empty[hidden] { display: none; }
@media (prefers-reduced-motion: reduce) {
  .right-pages-guide-search,
  .right-pages-guide-search-icon,
  .right-pages-guide-clear,
  .right-pages-guide-row,
  .right-pages-guide-icon,
  .right-pages-guide-more { transition: none; }
  .right-pages-guide-clear:active,
  .right-pages-guide-row:active,
  .right-pages-guide-more:active,
  .right-pages-guide-row:hover .right-pages-guide-icon { transform: none; }
}
`;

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
  definePage({ id: "terminal", title: "终端", icon: "terminal", shortcut: "Ctrl+7", mount: mountTerminal }),
  definePage({ id: "browser", title: "后台浏览器", icon: "globe", shortcut: "Ctrl+8", mount: mountBrowserPage })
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

function clearNode(node) {
  if (!node) return;
  if (typeof node.replaceChildren === "function") {
    node.replaceChildren();
    return;
  }
  while (node.children?.length) node.removeChild(node.children[0]);
}

function resolveGuideWebUrl(raw) {
  const text = String(raw ?? "").trim();
  if (!text) return "";
  const direct = webPageId(text);
  if (direct) return direct.slice(4);
  if (/\s/.test(text)) return "";
  if (/^(?:localhost|\d{1,3}(?:\.\d{1,3}){3})(?::\d+)?(?:\/.*)?$/i.test(text)) {
    const id = webPageId(`http://${text}`);
    return id ? id.slice(4) : "";
  }
  if (/^[a-z0-9-]+(?:\.[a-z0-9-]+)+(?::\d+)?(?:\/.*)?$/i.test(text)) {
    const id = webPageId(`https://${text}`);
    return id ? id.slice(4) : "";
  }
  return "";
}

function collectGuideSubagents(snapshot) {
  const tree = agentTreeSourceOf(snapshot);
  if (!tree) return [];
  const list = [];
  for (const node of flattenAgentTreeSource(tree)) {
    if (node === tree || node.kind !== "session") continue;
    const nodeID = String(node.nodeID || node.id || "").trim();
    if (!nodeID) continue;
    list.push({
      node,
      nodeID,
      label: String(node.label || nodeID).trim(),
      status: String(node.status || "").trim()
    });
  }
  return list;
}

function collectGuideSessionsAndTasks(snapshot, currentSession) {
  const items = [];
  const seenSessionIDs = new Set();
  if (currentSession) {
    seenSessionIDs.add(currentSession.sessionID);
    items.push({
      kind: "current-session",
      pageId: currentSession.id,
      title: GUIDE_SESSION_TITLE,
      meta: currentSession.projectName,
      icon: "message",
      target: currentSession
    });
  }
  const workspaceID = String(snapshot?.current_workspace?.id ?? "").trim();
  const projectName = snapshot?.current_workspace?.name ? String(snapshot.current_workspace.name) : NO_PROJECT_LABEL;
  const sessionWorkspaces = snapshot?.session_workspaces || {};
  const sessions = Array.isArray(snapshot?.sessions) ? snapshot.sessions : [];
  for (const session of sessions) {
    if (!session || typeof session !== "object" || session.is_subsession) continue;
    const sid = String(session.id ?? "").trim();
    if (!sid || seenSessionIDs.has(sid)) continue;
    if (workspaceID && sessionWorkspaces[sid] && sessionWorkspaces[sid] !== workspaceID) continue;
    seenSessionIDs.add(sid);
    const title = String(session.meta?.alias || session.name || sid).trim();
    items.push({
      kind: "session",
      pageId: `session:${sid}`,
      title,
      meta: String(session.status || "").trim(),
      icon: "message",
      sessionID: sid,
      projectName
    });
  }
  const workTable = Array.isArray(snapshot?.runtime?.work_table) ? snapshot.runtime.work_table : [];
  for (const row of workTable) {
    if (!row || typeof row !== "object") continue;
    const wid = String(row.id ?? "").trim();
    const title = String(row.title || row.goal || row.name || wid).trim();
    if (!title) continue;
    items.push({
      kind: "task",
      pageId: `workbench:${wid || title}`,
      title,
      meta: String(row.status || "任务").trim(),
      icon: "board"
    });
  }
  return items;
}

function collectGuideSkills(snapshot) {
  const runtime = snapshot?.runtime || {};
  const plugins = Array.isArray(runtime.plugins) ? runtime.plugins : [];
  const items = [];
  const seen = new Set();

  const pushSkill = (pluginName, skillName) => {
    const s = String(skillName ?? "").trim();
    if (!s) return;
    const p = String(pluginName || findPluginForSkill(runtime, s) || "").trim();
    const id = p ? skillPageId(p, s) : `skill-local:${s}`;
    if (!id || seen.has(id)) return;
    seen.add(id);
    items.push({
      pageId: id,
      plugin: p,
      skill: s,
      title: s,
      meta: p || "已激活",
      icon: "skill"
    });
  };

  for (const entry of Array.isArray(runtime.active_skills) ? runtime.active_skills : []) {
    if (typeof entry === "string") pushSkill("", entry);
    else if (entry && typeof entry === "object") pushSkill(entry.plugin, entry.skill || entry.name);
  }
  for (const entry of Array.isArray(runtime.skills) ? runtime.skills : []) {
    if (typeof entry === "string") pushSkill(runtime.plugin || "", entry);
    else if (entry && typeof entry === "object") pushSkill(entry.plugin || runtime.plugin || "", entry.name || entry.skill);
  }
  const activePluginName = String(runtime.plugin ?? "").trim();
  if (activePluginName) {
    const activePlugin = plugins.find(p => p && String(p.name ?? "").trim() === activePluginName);
    for (const sk of Array.isArray(activePlugin?.skills) ? activePlugin.skills : []) {
      const sName = sk && typeof sk === "object" ? sk.name : sk;
      pushSkill(activePluginName, sName);
    }
  }
  return items;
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
  let guideSearchInput = null;
  let guideClearBtn = null;
  let guideWebRow = null;
  let guideBasicSection = null;
  let guideGroupsHost = null;
  let guideEmptyNode = null;
  let guideFilter = "";
  let guideLastSignature = "";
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
  function openGuideSession(target, title = GUIDE_SESSION_TITLE) {
    openPage(target.id, {
      title,
      icon: "message",
      mount: host => mountSessionPage(host, {
        sessionID: target.sessionID,
        projectName: target.projectName,
        model
      })
    });
  }

  function openGuideWeb(url) {
    const pageID = webPageId(url);
    if (!pageID) return null;
    return openPage(pageID, {
      title: webPageTitle(url),
      icon: "globe",
      mount: host => mountWebPage(host, { url, title: webPageTitle(url) })
    });
  }

  function buildGuideRow({ pageId, iconName, title, meta = "", shortcut = "", extraClass = "", onClick }) {
    const row = createElement(doc, "button");
    row.type = "button";
    row.className = extraClass ? `right-pages-guide-row ${extraClass}` : "right-pages-guide-row";
    row.dataset.page = pageId;
    row.dataset.searchText = `${title} ${meta} ${shortcut} ${pageId}`.toLowerCase();
    row.setAttribute("aria-label", [title, meta, shortcut].filter(Boolean).join(" "));

    const iconHost = createElement(doc, "span");
    iconHost.className = "right-pages-guide-icon";
    iconHost.dataset.icon = iconName;
    iconHost.innerHTML = icon(iconName, 16);

    const name = createElement(doc, "span");
    name.className = "right-pages-guide-name";
    name.textContent = title;

    row.appendChild(iconHost);
    row.appendChild(name);

    if (meta) {
      const metaNode = createElement(doc, "span");
      metaNode.className = "right-pages-guide-meta";
      metaNode.textContent = meta;
      row.appendChild(metaNode);
    }
    if (shortcut) {
      const key = createElement(doc, "kbd");
      key.className = "right-pages-guide-key";
      key.textContent = shortcut;
      row.appendChild(key);
    }

    row.addEventListener("click", onClick);
    return row;
  }

  function buildGuideGroup(title, items, moreTarget, buildItemRow) {
    if (!items.length) return null;
    const section = createElement(doc, "div");
    section.className = "right-pages-guide-section is-group";
    section.dataset.groupCount = String(items.length);

    const head = createElement(doc, "div");
    head.className = "right-pages-guide-group-head";
    const titleNode = createElement(doc, "span");
    titleNode.className = "right-pages-guide-group-title";
    titleNode.textContent = title;
    const countNode = createElement(doc, "span");
    countNode.className = "right-pages-guide-group-count";
    countNode.textContent = String(items.length);
    head.appendChild(titleNode);
    head.appendChild(countNode);
    section.appendChild(head);

    const list = createElement(doc, "div");
    list.className = "right-pages-guide-list";
    items.forEach((item, index) => {
      const row = buildItemRow(item);
      if (index >= MAX_GUIDE_GROUP_ITEMS) {
        row.dataset.overflow = "true";
        row.hidden = true;
      }
      list.appendChild(row);
    });
    section.appendChild(list);

    if (items.length > MAX_GUIDE_GROUP_ITEMS && moreTarget) {
      const more = createElement(doc, "button");
      more.type = "button";
      more.className = "right-pages-guide-more";
      more.textContent = "查看全部";
      more.addEventListener("click", () => openPage(moreTarget));
      section.appendChild(more);
    }
    return section;
  }

  function applyGuideFilter() {
    if (!guide) return;
    const q = guideFilter.trim().toLowerCase();
    const resolvedUrl = resolveGuideWebUrl(guideFilter);
    if (guideClearBtn) guideClearBtn.hidden = !guideFilter;

    if (guideWebRow) {
      guideWebRow.hidden = !resolvedUrl;
      if (resolvedUrl) {
        const nameNode = Array.from(guideWebRow.children || []).find(c => c.classList?.contains("right-pages-guide-name"));
        if (nameNode) nameNode.textContent = `打开网页：${resolvedUrl}`;
        guideWebRow.dataset.webUrl = resolvedUrl;
      }
    }

    let visibleCount = resolvedUrl ? 1 : 0;

    if (guideBasicSection) {
      const rows = Array.from(guideBasicSection.children || []).filter(c => c.classList?.contains("right-pages-guide-row"));
      let basicVisible = 0;
      for (const row of rows) {
        const match = !q || (row.dataset.searchText || "").includes(q);
        row.hidden = !match;
        if (match) basicVisible += 1;
      }
      guideBasicSection.hidden = basicVisible === 0;
      visibleCount += basicVisible;
    }

    if (guideGroupsHost) {
      for (const section of Array.from(guideGroupsHost.children || [])) {
        const sectionChildren = Array.from(section.children || []);
        const list = sectionChildren.find(c => c.classList?.contains("right-pages-guide-list"));
        const more = sectionChildren.find(c => c.classList?.contains("right-pages-guide-more"));
        const rows = list ? Array.from(list.children || []).filter(c => c.classList?.contains("right-pages-guide-row")) : [];
        let groupVisible = 0;
        for (const row of rows) {
          if (!q) {
            const isOverflow = row.dataset.overflow === "true";
            row.hidden = isOverflow;
            if (!isOverflow) groupVisible += 1;
          } else {
            const match = (row.dataset.searchText || "").includes(q);
            row.hidden = !match;
            if (match) groupVisible += 1;
          }
        }
        if (more) more.hidden = Boolean(q);
        section.hidden = groupVisible === 0;
        visibleCount += groupVisible;
      }
    }

    if (guideEmptyNode) {
      guideEmptyNode.hidden = !q || visibleCount > 0;
      if (!guideEmptyNode.hidden) guideEmptyNode.textContent = `没有匹配「${guideFilter.trim()}」的页面`;
    }
  }

  function syncGuide() {
    if (!guide || !doc || !guideGroupsHost) return;
    const snapshot = model?.snapshot || null;
    const currentSession = guideSessionTarget();
    const subagents = collectGuideSubagents(snapshot);
    const sessionsAndTasks = collectGuideSessionsAndTasks(snapshot, currentSession);
    const skills = collectGuideSkills(snapshot);

    const signature = JSON.stringify([
      currentSession ? [currentSession.id, currentSession.projectName] : null,
      subagents.map(s => [s.nodeID, s.label, s.status]),
      sessionsAndTasks.map(s => [s.kind, s.pageId, s.title, s.meta]),
      skills.map(s => [s.pageId, s.title, s.meta])
    ]);
    if (signature === guideLastSignature) return;
    guideLastSignature = signature;

    clearNode(guideGroupsHost);

    const subagentGroup = buildGuideGroup("子代理", subagents, "subagent", item => buildGuideRow({
      pageId: `chat:${item.nodeID}`,
      iconName: "subagents",
      title: item.label,
      meta: item.status,
      onClick: () => openPage(`chat:${item.nodeID}`, {
        title: `${item.label} · 会话`,
        icon: "subagents",
        mount: host => mountSubagentConversation(host, {
          doc,
          nodeID: item.nodeID,
          sessionID: String(snapshot?.session?.id || ""),
          node: item.node,
          projectName: currentSession?.projectName || NO_PROJECT_LABEL
        })
      })
    }));
    if (subagentGroup) guideGroupsHost.appendChild(subagentGroup);

    const sessionGroup = buildGuideGroup(
      "当前项目会话 / 后台任务",
      sessionsAndTasks,
      sessionsAndTasks.some(i => i.kind === "task") ? "workbench" : "status",
      item => buildGuideRow({
        pageId: item.pageId,
        iconName: item.icon,
        title: item.title,
        meta: item.meta,
        extraClass: item.kind === "current-session" ? "is-session" : "",
        onClick: () => {
          if (item.kind === "current-session") openGuideSession(item.target, GUIDE_SESSION_TITLE);
          else if (item.kind === "session") openGuideSession({ id: item.pageId, sessionID: item.sessionID, projectName: item.projectName }, item.title);
          else openPage("workbench");
        }
      })
    );
    if (sessionGroup) guideGroupsHost.appendChild(sessionGroup);

    const skillGroup = buildGuideGroup("已用 Skills / 插件", skills, "status", item => buildGuideRow({
      pageId: item.pageId,
      iconName: item.icon,
      title: item.title,
      meta: item.meta,
      onClick: () => {
        if (item.plugin) {
          openPage(item.pageId, {
            title: skillPageTitle(item.plugin, item.skill),
            icon: "skill",
            mount: host => mountSkillPage(host, { plugin: item.plugin, skill: item.skill })
          });
        } else {
          openPage("status");
        }
      }
    }));
    if (skillGroup) guideGroupsHost.appendChild(skillGroup);

    applyGuideFilter();
  }

  // ensureGuide 惰性创建起始引导页：全关（或显式 +）时显示，顶部搜索/URL 栏 +
  // 上方基础功能区 + 下方子页拓展分组。它是页面堆栈里的一个常驻节点，不占页签。
  function ensureGuide() {
    if (guide || !doc || !stackHost) return guide;
    ensurePageStyles(doc, "right-pages-guide-styles", RIGHT_PAGES_GUIDE_CSS);
    guide = createElement(doc, "div");
    guide.className = "right-pages-guide";
    guide.setAttribute("role", "region");
    guide.setAttribute("aria-label", "起始引导");

    const searchBox = createElement(doc, "div");
    searchBox.className = "right-pages-guide-search";
    const searchIcon = createElement(doc, "span");
    searchIcon.className = "right-pages-guide-search-icon";
    searchIcon.dataset.icon = "search";
    searchIcon.innerHTML = icon("search", 15);
    guideSearchInput = createElement(doc, "input");
    guideSearchInput.type = "text";
    guideSearchInput.className = "right-pages-guide-input";
    guideSearchInput.placeholder = "搜索页面、子页或输入 URL…";
    guideSearchInput.setAttribute("aria-label", "搜索或输入 URL");
    guideClearBtn = createElement(doc, "button");
    guideClearBtn.type = "button";
    guideClearBtn.className = "right-pages-guide-clear";
    guideClearBtn.setAttribute("aria-label", "清空搜索");
    guideClearBtn.textContent = "×";
    guideClearBtn.hidden = true;
    guideClearBtn.addEventListener("click", () => {
      guideFilter = "";
      if (guideSearchInput) guideSearchInput.value = "";
      applyGuideFilter();
    });
    guideSearchInput.addEventListener("input", () => {
      guideFilter = String(guideSearchInput.value ?? "");
      applyGuideFilter();
    });
    guideSearchInput.addEventListener("keydown", event => {
      if (event.key !== "Enter") return;
      const url = resolveGuideWebUrl(guideSearchInput.value);
      if (url) {
        event.preventDefault();
        openGuideWeb(url);
      }
    });
    searchBox.appendChild(searchIcon);
    searchBox.appendChild(guideSearchInput);
    searchBox.appendChild(guideClearBtn);
    guide.appendChild(searchBox);

    guideWebRow = buildGuideRow({
      pageId: "web:preview",
      iconName: "globe",
      title: "打开网页",
      shortcut: "Enter",
      extraClass: "is-web-action",
      onClick: () => {
        const url = guideWebRow?.dataset?.webUrl || resolveGuideWebUrl(guideFilter);
        if (url) openGuideWeb(url);
      }
    });
    guideWebRow.hidden = true;
    guide.appendChild(guideWebRow);

    guideBasicSection = createElement(doc, "div");
    guideBasicSection.className = "right-pages-guide-section is-basic";
    for (const page of BUILTIN_PAGES) {
      guideBasicSection.appendChild(buildGuideRow({
        pageId: page.id,
        iconName: page.icon,
        title: page.title,
        shortcut: page.shortcut,
        onClick: () => openPage(page.id)
      }));
    }
    guide.appendChild(guideBasicSection);

    guideGroupsHost = createElement(doc, "div");
    guideGroupsHost.className = "right-pages-guide-section is-groups";
    guide.appendChild(guideGroupsHost);

    guideEmptyNode = createElement(doc, "div");
    guideEmptyNode.className = "right-pages-guide-empty";
    guideEmptyNode.hidden = true;
    guide.appendChild(guideEmptyNode);

    stackHost.appendChild(guide);
    syncGuide();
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
    if (active?.tab && typeof active.tab.scrollIntoView === "function") {
      active.tab.scrollIntoView({ inline: "nearest", block: "nearest" });
    }
    const guideNode = ensureGuide();
    if (guideNode) {
      const wasHidden = Boolean(guideNode.hidden);
      const nextHidden = Boolean(active);
      guideNode.hidden = nextHidden;
      if (wasHidden && !nextHidden && !prefersReducedMotion()) {
        animateSpring(guideNode, "settle", [
          { opacity: 0, transform: `translateY(${ENTER_TRANSLATE_PX}px)` },
          { opacity: 1, transform: "translateY(0)" }
        ], { fill: "none" });
      }
    }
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
    syncGuide();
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
