// roles-view.js — 子代理 Role 管理视图的纯渲染与目录归一化模块。
//
// 职责（单一事实源，零硬编码后端业务条目）：
//   1. 直接消费后端下发的 `dto.AgentProfile[]`（`runtime.agent_profiles` / `AgentProfileList`），
//      不再硬编码预置 Role 数组或固定分类表；
//   2. 按后端数据动态派生领域分类（`deriveRoleCategories`）；
//   3. 复用 identicon.js（与 team-board-view.js 同源算法）为每个 Role 生成稳定几何头像；
//   4. 渲染左栏 Role 列表与中栏 Role 编辑/模板面板（NHK 齐·大·分·留，拒绝孤立 icon 猜谜）。

import { escapeHtml, icon } from "./components.js";
import { renderAvatar } from "./identicon.js";
import { sectionHeadHtml } from "./section-head.js";

// 仅作常见 domain slug 的展示词翻译（未知 domain 原样展示，绝不硬编码目录列表）。
const DOMAIN_LABELS = Object.freeze({
  general: "通用",
  baseline: "基线",
  engineering: "工程",
  software: "软工",
  hardware: "硬件",
  product: "产品",
  design: "设计",
  academic: "学术",
  education: "教学",
  teaching: "教学",
  writing: "写作",
  media: "媒体",
  video: "媒体",
  ops: "运维"
});

function clean(value) {
  return String(value ?? "").trim();
}

export function roleDomainLabel(domain) {
  const key = clean(domain);
  if (!key) return "通用";
  return DOMAIN_LABELS[key.toLowerCase()] || key;
}

// deriveRoleCategories 从后端 Role 列表动态派生领域分类筛选条（零硬编码分类名单）。
export function deriveRoleCategories(roles = []) {
  const list = Array.isArray(roles) ? roles : [];
  const seen = new Map();
  for (const role of list) {
    const key = clean(role?.domain || role?.category) || "general";
    if (!seen.has(key)) {
      seen.set(key, clean(role?.categoryLabel) || roleDomainLabel(key));
    }
  }
  return [
    { id: "all", label: "全部" },
    ...[...seen.entries()].map(([id, label]) => ({ id, label }))
  ];
}

// ── 清晰可读的元信息徽标（NHK 排版之歌：齐·大·分·留，拒绝孤立 icon 猜谜）──────
const ROLE_POLICY_META = {
  readonly: { icon: "lock", text: "只读", label: "沙箱策略：只读", modifier: "is-readonly" },
  readwrite: { icon: "lock-open", text: "读写", label: "沙箱策略：读写", modifier: "is-readwrite" }
};

function roleSourceMeta(role) {
  const origin = clean(role?.origin || role?.source).toLowerCase();
  if (origin === "builtin" || origin === "preset") {
    return { icon: "star", text: "预置", label: "来源：预置目录" };
  }
  return { icon: "user", text: "自定义", label: "来源：自定义" };
}

function roleMetaChip(iconName, text, label, className = "") {
  return `<span class="chip role-meta-chip${className ? ` ${className}` : ""}" aria-label="${escapeHtml(label)}" title="${escapeHtml(label)}">${icon(iconName, 13)}<span class="role-meta-label">${escapeHtml(text)}</span></span>`;
}

function normalizeRoleEntry(entry) {
  if (!entry || typeof entry !== "object") return null;
  const id = clean(entry.id || entry.name);
  if (!id) return null;
  const domain = clean(entry.domain || entry.category) || "general";
  const policy = clean(entry.tools_policy || entry.toolsPolicy).toLowerCase() === "readonly" ? "readonly" : "readwrite";
  const plugins = Array.isArray(entry.plugins) ? entry.plugins.map(clean).filter(Boolean) : [];
  const skills = Array.isArray(entry.skills) ? entry.skills.map(clean).filter(Boolean) : [];
  const origin = clean(entry.origin || entry.source).toLowerCase() === "builtin" ? "builtin" : "user";
  return {
    id,
    name: clean(entry.name) || id,
    domain,
    category: domain,
    categoryLabel: clean(entry.categoryLabel) || roleDomainLabel(domain),
    kind: clean(entry.kind) || "subagent",
    tools_policy: policy,
    plugins,
    skills,
    description: clean(entry.description),
    system_prompt: clean(entry.system_prompt || entry.systemPrompt),
    origin,
    source: origin
  };
}

// mergeRoleCatalog 归一化后端下发的 AgentProfile 目录（单一事实源，无硬编码预置回落）。
export function mergeRoleCatalog(backendProfiles = []) {
  const map = new Map();
  if (Array.isArray(backendProfiles)) {
    for (const item of backendProfiles) {
      const norm = normalizeRoleEntry(item);
      if (norm) map.set(norm.id, norm);
    }
  }
  return [...map.values()];
}

// roleAvatar 使用与 team-board-view.js 相同的 identicon.js 算法生成稳定几何头像。
export function roleAvatar(roleID, size = 22) {
  const id = clean(roleID) || "general-purpose";
  return renderAvatar("agent", id, size, { decorative: true });
}

export function renderRoleList(roles = [], selectedID = "", categoryFilter = "all") {
  const list = Array.isArray(roles) ? roles : [];
  const categories = deriveRoleCategories(list);
  const activeCat = categories.some(c => c.id === categoryFilter) ? categoryFilter : "all";
  const filtered = activeCat !== "all"
    ? list.filter(role => (role.domain || role.category) === activeCat)
    : list;

  const filterChips = `<div class="role-category-bar" role="tablist" aria-label="Role 分类">${
    categories.map(cat => {
      const active = activeCat === cat.id;
      return `<button class="role-cat-chip${active ? " is-active" : ""}" type="button" data-role-category="${escapeHtml(cat.id)}" aria-selected="${active}">${escapeHtml(cat.label)}</button>`;
    }).join("")
  }</div>`;

  if (!filtered.length) {
    const emptyText = list.length ? "该分类下暂无子代理 Role。" : "暂无子代理 Role，可点击「+」新建。";
    return `${filterChips}<div class="role-list-empty muted">${emptyText}</div>`;
  }

  const rows = filtered.map(role => {
    const isSelected = role.id === selectedID;
    const policy = ROLE_POLICY_META[role.tools_policy] || ROLE_POLICY_META.readwrite;
    return `<button class="stack-button role-entry${isSelected ? " selected" : ""}" type="button" data-role-id="${escapeHtml(role.id)}" aria-pressed="${isSelected}" title="${escapeHtml(`${role.name}（${role.id}）`)}">
      <span class="role-entry-avatar">${roleAvatar(role.id, 24)}</span>
      <span class="role-entry-copy">
        <span class="role-entry-title" title="${escapeHtml(role.name)}">${escapeHtml(role.name)}</span>
        <span class="role-entry-id muted" title="${escapeHtml(`${role.categoryLabel} · ${role.id}`)}">${escapeHtml(role.categoryLabel)}</span>
      </span>
      <span class="role-entry-meta">
        ${roleMetaChip(policy.icon, policy.text, policy.label, `role-policy-chip ${policy.modifier}`)}
      </span>
    </button>`;
  }).join("");

  return `${filterChips}<div class="stack-list role-entries">${rows}</div>`;
}

export function renderRoleManagementPane(role, { plugins = [], presets = [], isCreating = false } = {}) {
  const catalog = Array.isArray(presets) ? presets : [];
  const target = role || catalog[0] || {
    id: "",
    name: "",
    domain: "general",
    category: "general",
    tools_policy: "readwrite",
    plugins: [],
    skills: [],
    description: "",
    system_prompt: "",
    origin: "user"
  };
  const isBuiltin = !isCreating && (target.origin === "builtin" || target.source === "builtin");
  const pluginNames = Array.isArray(plugins) ? plugins.map(p => clean(p?.name)).filter(Boolean) : [];
  const selectedPlugin = (target?.plugins && target.plugins[0]) || "";
  const presetOptions = catalog.length
    ? catalog.map(p =>
      `<option value="${escapeHtml(p.id)}"${target?.id === p.id ? " selected" : ""}>${escapeHtml(p.name)} (${escapeHtml(p.id)})</option>`
    ).join("")
    : `<option value="">（当前无可用模板）</option>`;
  const pluginOptions = [
    `<option value="">（不绑定插件 / 默认工具面）</option>`,
    ...pluginNames.map(name => `<option value="${escapeHtml(name)}"${selectedPlugin === name ? " selected" : ""}>${escapeHtml(name)}</option>`),
    ...(selectedPlugin && !pluginNames.includes(selectedPlugin)
      ? [`<option value="${escapeHtml(selectedPlugin)}" selected>${escapeHtml(selectedPlugin)}</option>`]
      : [])
  ].join("");

  const categories = deriveRoleCategories(catalog).filter(c => c.id !== "all");
  const targetDomain = clean(target?.domain || target?.category) || "general";
  if (!categories.some(c => c.id === targetDomain)) {
    categories.push({ id: targetDomain, label: roleDomainLabel(targetDomain) });
  }
  const categoryOptions = categories.map(c =>
    `<option value="${escapeHtml(c.id)}"${targetDomain === c.id ? " selected" : ""}>${escapeHtml(c.label)}</option>`
  ).join("");

  const avatar = roleAvatar(target?.id || "custom-role", 40);
  const policy = ROLE_POLICY_META[target?.tools_policy] || ROLE_POLICY_META.readwrite;
  const source = isCreating ? { icon: "plus", text: "新建", label: "来源：新建自定义" } : roleSourceMeta(target);

  return `<header class="plugin-management-head role-management-head">
      <div class="role-head-identity">
        <span class="role-head-avatar">${avatar}</span>
        <div class="role-head-text">
          <span class="eyebrow">Subagent Role</span>
          <h2 id="role-management-title">${isCreating ? "新建子代理 Role" : escapeHtml(target?.name || "子代理 Role 管理")}</h2>
          <p id="role-management-description">${escapeHtml(target?.description || "从后端目录选择子代理 Role 模板，或按项目需求定制系统提示词与能力包。")}</p>
        </div>
      </div>
      <div class="role-head-badges">
        ${roleMetaChip(source.icon, source.text, source.label)}
        ${roleMetaChip(policy.icon, policy.text, policy.label, `role-policy-chip ${policy.modifier}`)}
      </div>
    </header>
    <div class="role-preset-toolbar">
      <label class="role-preset-picker">
        <span class="role-toolbar-label">已有 Role 模板</span>
        <select id="role-preset-select" aria-label="从后端 Role 目录选择模板">
          ${presetOptions}
        </select>
      </label>
      <button id="role-apply-preset" class="secondary" type="button"${catalog.length ? "" : " disabled"}>${icon("restore", 14)} 载入模板</button>
    </div>
    <form id="role-editor-form" class="role-editor-form" data-role-editing-id="${escapeHtml(isCreating ? "" : (target?.id || ""))}">
      <div class="role-form-section">
        ${sectionHeadHtml("source", "标识")}
        <div class="role-editor-grid">
          <label class="settings-field">Role 标识（ID）
            <input id="role-edit-id" type="text" value="${escapeHtml(isCreating ? "" : (target?.id || ""))}" placeholder="例如：security-auditor" ${isBuiltin ? "readonly" : ""} autocomplete="off" />
          </label>
          <label class="settings-field">展示名称
            <input id="role-edit-name" type="text" value="${escapeHtml(isCreating ? "" : (target?.name || ""))}" placeholder="例如：安全审计专家" autocomplete="off" />
          </label>
          <label class="settings-field">领域分类
            <select id="role-edit-category">${categoryOptions}</select>
          </label>
        </div>
      </div>
      <div class="role-form-section">
        ${sectionHeadHtml("shield", "能力与策略")}
        <div class="role-editor-grid">
          <label class="settings-field">沙箱策略
            <select id="role-edit-policy">
              <option value="readwrite"${target?.tools_policy !== "readonly" ? " selected" : ""}>readwrite（读写）</option>
              <option value="readonly"${target?.tools_policy === "readonly" ? " selected" : ""}>readonly（只读）</option>
            </select>
          </label>
          <label class="settings-field">默认挂载插件（Plugin）
            <select id="role-edit-plugin">${pluginOptions}</select>
          </label>
          <label class="settings-field">技能白名单（Skills，逗号分隔）
            <input id="role-edit-skills" type="text" value="${escapeHtml((target?.skills || []).join(", "))}" placeholder="可空，例如：impeccable, pdf" autocomplete="off" />
          </label>
        </div>
      </div>
      <div class="role-form-section">
        ${sectionHeadHtml("prompt", "提示词")}
        <label class="settings-field">职责简介
          <input id="role-edit-desc" type="text" value="${escapeHtml(isCreating ? "" : (target?.description || ""))}" placeholder="一句话说明该子代理的职责边界" autocomplete="off" />
        </label>
        <label class="settings-field">岗位系统提示词（System Prompt）
          <textarea id="role-edit-prompt" rows="6" placeholder="定义该子代理的角色定位、工作纪律与交付标准">${escapeHtml(isCreating ? "" : (target?.system_prompt || ""))}</textarea>
        </label>
        <div class="role-prompt-actions">
          <button type="button" class="secondary role-optimize-prompt" data-optimize-prompt="subagent_role">${icon("pen-line", 14)} 优化提示词</button>
        </div>
      </div>
      <footer class="role-editor-actions">
        <div class="role-action-group">
          ${!isCreating && !isBuiltin && target?.id ? `<button id="role-delete-btn" class="danger-button" type="button">${icon("trash", 14)} 删除 Role</button>` : ""}
        </div>
        <span class="role-editor-spacer"></span>
        <button id="role-save-btn" class="primary" type="submit">${icon("check", 14)} ${isCreating ? "创建 Role" : "保存配置"}</button>
      </footer>
    </form>`;
}
