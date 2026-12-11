import { invokeBridge } from "./bridge-api.js";
import { MOTION_FEEDBACK_MS } from "./motion.js";
import { renderPluginDocView } from "./plugin-doc-view.js";
import { createViewerPage } from "./page-factory.js";

// page-skill.js — 右栏「技能页」：只读展示一个 Skill 的 SKILL.md。
//
// 生态位：right-pages.js 的页面体系按 id `skill:<plugin>/<skill>` 打开本页。页面只做
// 三件事：解析 id、经既有端口 ReadPluginDocument 读 SKILL.md、把文档交给
// plugin-doc-view.js 的 renderPluginDocView 渲染。它不新增后端能力，也不复制
// 文档渲染管线（那是 plugin-doc-view.js 的唯一职责）。
//
// 边界：
//   · 文档 kind 只有后端登记值 skill_md（见 backend/engine/plugin/doc.go），
//     不自己发明 kind；
//   · import 期不访问 window / document / wails；DOM 只在 mount 后通过 host 的
//     ownerDocument 创建，node --test 可直接 import；
//   · 一次 mount 只读一次文档；加载失败显示错误行，不留空壳；
//   · 技能名 → 插件解析只从 snapshot.runtime.plugins 找（findPluginForSkill），
//     解析不到返回空串——调用方不得猜插件。

export const SKILL_DOC_KIND = "skill_md";
export const SKILL_PAGE_PREFIX = "skill:";
export const SKILL_CHIP_CLASS = "chat-skill-chip";

// SKILL_REF_PATTERN 是对话正文里 `$skill` 引用的唯一词法：$ 后跟字母/数字开头，
// 其余允许字母、数字、下划线与连字符（与仓库 Skill 命名一致）。
const SKILL_REF_PATTERN = /\$([A-Za-z0-9][A-Za-z0-9_-]*)/g;
// 这些祖先里的 `$skill` 是代码/链接文本，不是可点击引用。
const SKIP_TAGS = new Set(["CODE", "PRE", "A", "SCRIPT", "STYLE", "TEXTAREA", "BUTTON"]);

// skillPageId 是技能页 id 的唯一拼法；插件或技能缺失返回空串（不造半个 id）。
export function skillPageId(plugin, skill) {
  const pluginName = String(plugin ?? "").trim();
  const skillName = String(skill ?? "").trim();
  if (!pluginName || !skillName) return "";
  return `${SKILL_PAGE_PREFIX}${pluginName}/${skillName}`;
}

export function skillPageTitle(plugin, skill) {
  const pluginName = String(plugin ?? "").trim();
  const skillName = String(skill ?? "").trim();
  return pluginName ? `${skillName} · ${pluginName}` : skillName;
}

// parseSkillRef 解析对话里的 `skill:<plugin>/<skill>` 链接；其它值返回 null。
export function parseSkillRef(value) {
  const match = /^skill:([^/]+)\/(.+)$/.exec(String(value ?? "").trim());
  if (!match) return null;
  const plugin = match[1].trim();
  const skill = match[2].trim();
  return plugin && skill ? { plugin, skill } : null;
}

// findPluginForSkill 是技能名 → 插件的唯一判据：只看 snapshot.runtime.plugins
// 里每个插件自己的 skills 数组。runtime.skills 是当前激活插件的合并视图，
// 不携带插件归属，所以不做兜底（猜插件会把技能页打开到错误插件）。
export function findPluginForSkill(runtime, skill) {
  const skillName = String(skill ?? "").trim();
  if (!skillName) return "";
  const plugins = Array.isArray(runtime?.plugins) ? runtime.plugins : [];
  for (const plugin of plugins) {
    if (!plugin || typeof plugin !== "object") continue;
    const skills = Array.isArray(plugin.skills) ? plugin.skills : [];
    const has = skills.some(item => {
      const name = item && typeof item === "object" ? item.name : item;
      return String(name ?? "") === skillName;
    });
    if (has) return String(plugin.name ?? "").trim();
  }
  return "";
}

function noopHandle() {
  return { update() {}, destroy() {} };
}

function element(doc, tag, className = "") {
  const node = doc.createElement(tag);
  if (className) node.className = className;
  return node;
}

function buildChip(doc, skill, plugin) {
  const chip = element(doc, "button", SKILL_CHIP_CLASS);
  chip.type = "button";
  chip.setAttribute("data-skill-ref", skill);
  chip.setAttribute("data-skill-plugin", plugin);
  chip.textContent = `$${skill}`;
  const label = `查看 ${plugin} / ${skill} 的 SKILL.md`;
  chip.title = label;
  chip.setAttribute("aria-label", label);
  return chip;
}

// isSkippedSubtree 判断一个元素子树是否整体排除在 chip pass 之外。
function isSkippedSubtree(node) {
  if (!node || node.nodeType !== 1) return false;
  if (SKIP_TAGS.has(String(node.tagName ?? "").toUpperCase())) return true;
  if (node.classList?.contains?.(SKILL_CHIP_CLASS)) return true;
  if (node.dataset?.skillRef !== undefined) return true;
  return false;
}

function collectTextNodes(node, out) {
  for (const child of node?.childNodes || []) {
    if (isSkippedSubtree(child)) continue;
    if (child.nodeType === 3) out.push(child);
    else collectTextNodes(child, out);
  }
  return out;
}

// decorateSkillChips 是对话正文 `$skill` 指引的**唯一幂等 pass**：把能解析到插件的
// `$skill` 文本节点包成 button.chat-skill-chip[data-skill-ref]，解析不到就原样保留。
// 已包裹的节点（chip 内部、code/pre/a）由 isSkippedSubtree 排除，重复调用不新增 chip。
// 返回本次新包裹的数量。
export function decorateSkillChips(root, runtime) {
  if (!root) return 0;
  const doc = root.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!doc) return 0;

  let wrapped = 0;
  for (const textNode of collectTextNodes(root, [])) {
    const text = String(textNode.nodeValue ?? textNode.textContent ?? "");
    if (!text.includes("$")) continue;
    const matches = [];
    SKILL_REF_PATTERN.lastIndex = 0;
    let match = SKILL_REF_PATTERN.exec(text);
    while (match) {
      const plugin = findPluginForSkill(runtime, match[1]);
      if (plugin) matches.push({ start: match.index, end: match.index + match[0].length, skill: match[1], plugin });
      match = SKILL_REF_PATTERN.exec(text);
    }
    if (!matches.length) continue;

    const parent = textNode.parentNode;
    if (!parent || typeof parent.insertBefore !== "function") continue;
    let cursor = 0;
    for (const hit of matches) {
      if (hit.start > cursor) parent.insertBefore(doc.createTextNode(text.slice(cursor, hit.start)), textNode);
      parent.insertBefore(buildChip(doc, hit.skill, hit.plugin), textNode);
      cursor = hit.end;
      wrapped += 1;
    }
    if (cursor < text.length) parent.insertBefore(doc.createTextNode(text.slice(cursor)), textNode);
    parent.removeChild(textNode);
  }
  return wrapped;
}

// mount 挂载一个技能页。options = { plugin, skill, invoke }：
//   · 抬头/内容区骨架统一由 page-factory.js 的 createViewerPage 建；本页只负责
//     解析 id、读文档、渲染 SKILL.md；
//   · invoke 缺省走 bridge-api.js 的 invokeBridge（与其它页面模块同一默认口）；
//   · 加载期按前端宪法 A12 延迟 MOTION_FEEDBACK_MS 才显示 loading，避免本地瞬时返回闪烁。
export function mount(host, options = {}) {
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!host || !doc) return noopHandle();

  const plugin = String(options?.plugin ?? "").trim();
  const skill = String(options?.skill ?? "").trim();
  const invoke = typeof options?.invoke === "function" ? options.invoke : invokeBridge;

  host.dataset.pageSkill = "true";

  const viewer = createViewerPage({
    title: skill || "技能",
    icon: "skill",
    className: "skill-page",
    titleClass: "skill-page-name",
    bodyClass: "skill-page-doc",
    render: ({ doc: renderDoc, heading, body, setTimer, clearTimers, isDestroyed }) => {
      const origin = element(renderDoc, "span", "skill-page-plugin");
      origin.textContent = plugin || "未知插件";
      heading.appendChild(origin);

      if (!plugin || !skill) {
        body.innerHTML = renderPluginDocView({
          kind: SKILL_DOC_KIND,
          plugin,
          skill,
          error: "缺少插件或 Skill 名称，无法读取 SKILL.md。"
        });
        return;
      }

      setTimer(() => {
        if (isDestroyed()) return;
        body.innerHTML = renderPluginDocView({ kind: SKILL_DOC_KIND, plugin, skill, loading: true });
      }, MOTION_FEEDBACK_MS);

      invoke("ReadPluginDocument", plugin, SKILL_DOC_KIND, skill)
        .then(docData => {
          clearTimers();
          if (isDestroyed()) return;
          body.innerHTML = renderPluginDocView({ kind: SKILL_DOC_KIND, plugin, skill, doc: docData });
        })
        .catch(error => {
          clearTimers();
          if (isDestroyed()) return;
          body.innerHTML = renderPluginDocView({
            kind: SKILL_DOC_KIND,
            plugin,
            skill,
            error: error?.message || String(error || "读取 SKILL.md 失败")
          });
        });
    }
  });

  return viewer(host);
}
