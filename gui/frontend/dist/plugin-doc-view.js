import { escapeHtml, icon, markdown } from "./components.js";

// splitFrontmatter 将 Markdown 开头的 YAML frontmatter（--- ... ---）与正文分离。
// plugin.md 与 SKILL.md 都带机器契约头：展示时把 frontmatter 折叠为元数据区、正文用
// renderMarkdown 正常渲染，避免 `---` 被误渲染成水平线和挤成一段的纯文本。
export function splitFrontmatter(raw = "") {
  const normalized = String(raw || "").replace(/\r\n?/g, "\n");
  const match = normalized.match(/^---\n([\s\S]*?)\n---(?:\n+|$)/);
  if (!match) {
    return { frontmatter: "", body: normalized };
  }
  return {
    frontmatter: match[1].trim(),
    body: normalized.slice(match[0].length)
  };
}

// renderPluginSkillRows 渲染插件随包携带的 Skill 列表；每一行都是可点击按钮，
// 点击后进入该 Skill 的 SKILL.md 阅读视图。
export function renderPluginSkillRows(skills = [], emptyText = "当前插件没有可召回的 Skill。") {
  if (!Array.isArray(skills) || skills.length === 0) {
    return `<div class="plugin-skill-empty">${escapeHtml(emptyText)}</div>`;
  }
  return skills.map(skill => {
    const name = String(skill?.name || "");
    const desc = String(skill?.description || "");
    return `<button type="button" class="plugin-skill-row" data-skill="${escapeHtml(name)}" aria-label="${escapeHtml(`查看 ${name} 的 SKILL.md`)}">
      <span class="plugin-skill-icon" aria-hidden="true">${icon("skill", 14)}</span>
      <span class="plugin-skill-copy">
        <strong class="plugin-skill-name">${escapeHtml(name)}</strong>
        <span class="plugin-skill-desc" title="${escapeHtml(desc)}">${escapeHtml(desc || "当前插件提供的 Skill")}</span>
      </span>
      <span class="plugin-skill-chevron" aria-hidden="true">${icon("chevron-right", 14)}</span>
    </button>`;
  }).join("");
}

// renderPluginDocView 渲染 plugin.md / README.md / SKILL.md 的只读文档区。
// 状态涵盖：加载中（由调用方在 >100ms 延迟后置 loading=true）、错误态、文件缺失态、
// 以及已加载态（支持渲染态 / 原文态切换；SKILL.md 视图附带返回列表按钮）。
export function renderPluginDocView({
  kind = "",
  plugin = "",
  skill = "",
  doc = null,
  loading = false,
  error = "",
  rawMode = false,
  showBack = false
} = {}) {
  const docLabel = kind === "plugin_md"
    ? "plugin.md"
    : kind === "readme"
      ? "README.md"
      : (skill ? `${skill} / SKILL.md` : "SKILL.md");

  const backButton = showBack
    ? `<button type="button" class="plugin-doc-back" data-plugin-doc-back="true"><span class="plugin-doc-back-icon" aria-hidden="true">${icon("chevron-left", 14)}</span><span>返回 Skill 列表</span></button>`
    : "";

  const headingTitle = doc?.title
    ? (kind === "skill_md" && skill ? `${skill} · ${doc.title}` : doc.title)
    : docLabel;

  const canToggleRaw = Boolean(doc && doc.exists && !loading && !error);
  const rawToggle = canToggleRaw
    ? `<button type="button" class="plugin-doc-mode-btn${rawMode ? " is-active" : ""}" data-plugin-doc-toggle-raw="true" aria-pressed="${rawMode}">${rawMode ? "渲染视图" : "查看原文"}</button>`
    : "";

  const pathChip = doc?.path
    ? `<span class="plugin-doc-path" title="${escapeHtml(doc.path)}">${escapeHtml(shortenDocPath(doc.path))}</span>`
    : "";

  const header = `<div class="plugin-doc-bar">
    <div class="plugin-doc-bar-left">
      ${backButton}
      <span class="plugin-doc-title">${icon("file", 14)}<strong>${escapeHtml(headingTitle)}</strong></span>
      ${pathChip}
    </div>
    <div class="plugin-doc-bar-right">${rawToggle}</div>
  </div>`;

  if (loading) {
    return `${header}<div class="plugin-doc-state" role="status" aria-live="polite" data-motion-purpose="feedback" data-motion-trigger="state-change">正在读取 ${escapeHtml(docLabel)}…</div>`;
  }
  if (error) {
    return `${header}<div class="plugin-doc-state is-error" role="alert">${escapeHtml(String(error))}</div>`;
  }
  if (!doc) {
    return `${header}<div class="plugin-doc-state">选择文档以查看内容。</div>`;
  }
  if (!doc.exists) {
    const emptyMsg = kind === "readme"
      ? `插件 ${plugin || ""} 暂未提供 README.md。`
      : kind === "skill_md"
        ? `Skill ${skill || ""} 未找到 SKILL.md 内容。`
        : `插件 ${plugin || ""} 未找到 plugin.md 内容。`;
    return `${header}<div class="plugin-doc-state">${escapeHtml(emptyMsg.trim())}</div>`;
  }

  const content = String(doc.content || "");
  if (rawMode) {
    return `${header}<pre class="plugin-doc-raw"><code>${escapeHtml(content)}</code></pre>`;
  }

  const { frontmatter, body } = splitFrontmatter(content);
  const frontmatterHtml = frontmatter
    ? `<details class="plugin-doc-frontmatter">
        <summary>Frontmatter 元数据</summary>
        <pre><code>${escapeHtml(frontmatter)}</code></pre>
      </details>`
    : "";
  const bodyHtml = body.trim()
    ? `<div class="plugin-doc-markdown markdown">${markdown(body)}</div>`
    : (!frontmatter ? `<div class="plugin-doc-state">文档内容为空。</div>` : "");

  return `${header}${frontmatterHtml}${bodyHtml}`;
}

function shortenDocPath(path) {
  const value = String(path || "").trim();
  if (!value) return "";
  const sep = value.includes("\\") ? "\\" : "/";
  const parts = value.split(/[\\/]+/).filter(Boolean);
  if (parts.length <= 3) return value;
  return `…${sep}${parts.slice(-3).join(sep)}`;
}
