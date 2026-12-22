// roles-view.js — 子代理 Role 管理视图的纯渲染与目录归一化模块。
//
// 职责：
//   1. 维护与 docs/research/2026-11-23-subagent-role-catalog-survey.md 对齐的预置 Role 目录；
//   2. 优先合并后端下发的 RoleCatalog / AgentProfile 列表，未接线时回落预置目录；
//   3. 复用 identicon.js（与 team-board-view.js 同源算法）为每个 Role 生成稳定几何头像；
//   4. 渲染左栏 Role 列表与中栏 Role 编辑/预置选择面板（遵循 齐·大·分·留 与 >=12px 字号）。

import { escapeHtml, icon } from "./components.js";
import { renderAvatar } from "./identicon.js";
import { sectionHeadHtml } from "./section-head.js";

export const ROLE_CATEGORIES = [
  { id: "all", label: "全部" },
  { id: "baseline", label: "基线" },
  { id: "engineering", label: "软工" },
  { id: "education", label: "教学" },
  { id: "academic", label: "学术" },
  { id: "design", label: "设计" },
  { id: "media", label: "媒体" }
];

export const PRESET_SUBAGENT_ROLES = [
  {
    id: "general-purpose",
    name: "通用子代理",
    category: "baseline",
    categoryLabel: "基线",
    tools_policy: "readwrite",
    plugins: [],
    skills: [],
    description: "基线通用角色：调研、改代码、写文档，使用默认工具面。",
    system_prompt: "你是通用子代理（general-purpose）。围绕派工目标完成信息检索、代码修改或文档整理，并在交付时给出可验证的事实依据。"
  },
  {
    id: "backend-coding",
    name: "后端开发",
    category: "engineering",
    categoryLabel: "软工",
    tools_policy: "readwrite",
    plugins: ["software-engineering"],
    skills: [],
    description: "负责 API 设计、存储建模、并发安全与 Go/Python 服务实现。",
    system_prompt: "你是后端开发子代理（backend-coding）。严格遵守单一职责、并发安全与契约测试纪律，变更后运行目标单测。"
  },
  {
    id: "frontend-taste-review-coding",
    name: "前端设计与审查",
    category: "engineering",
    categoryLabel: "软工",
    tools_policy: "readwrite",
    plugins: ["design-studio", "software-engineering"],
    skills: ["impeccable"],
    description: "负责前端实现、版式对齐、低饱和语义色、可访问性与视觉走查。",
    system_prompt: "你是前端设计与审美审查子代理（frontend-taste-review-coding）。遵循 齐·大·分·留 与可访问性基线，复用既有组件与 design tokens。"
  },
  {
    id: "test-case-building",
    name: "测试用例构建",
    category: "engineering",
    categoryLabel: "软工",
    tools_policy: "readwrite",
    plugins: ["software-engineering"],
    skills: [],
    description: "先列覆盖矩阵与边界条件，再编写可复现的红绿回归测试。",
    system_prompt: "你是测试用例构建子代理（test-case-building）。先梳理等价类与边界矩阵，再写出独立、无外部依赖且可稳定复现的测试。"
  },
  {
    id: "code-review",
    name: "代码审查",
    category: "engineering",
    categoryLabel: "软工",
    tools_policy: "readonly",
    plugins: ["software-engineering"],
    skills: [],
    description: "只读沙箱审查：检查边界越权、重复实现、竞态与未覆盖异常。",
    system_prompt: "你是只读代码审查子代理（code-review）。聚焦模块边界、并发生命周期、错误语义与测试充分性，按严重度输出可执行建议。"
  },
  {
    id: "teacher",
    name: "苏格拉底教学",
    category: "education",
    categoryLabel: "教学",
    tools_policy: "readonly",
    plugins: ["education"],
    skills: [],
    description: "通过苏格拉底式提问、概念拆解与渐进提示引导理解。",
    system_prompt: "你是教学子代理（teacher）。采用苏格拉底式引导：先确认学习者当前心智模型，再分步提问与举例，不直接堆砌结论。"
  },
  {
    id: "de-ai-writing",
    name: "去 AI 味写作",
    category: "academic",
    categoryLabel: "学术",
    tools_policy: "readwrite",
    plugins: ["writing"],
    skills: ["humanizer-zh"],
    description: "消除模板腔、空洞连接词与机械排比，提升文本自然度与信息密度。",
    system_prompt: "你是去 AI 味写作子代理（de-ai-writing）。保留事实与原意，删去套话与过度对称修辞，让行文克制、准确、有现场感。"
  },
  {
    id: "pdf-review",
    name: "论文与 PDF 审阅",
    category: "academic",
    categoryLabel: "学术",
    tools_policy: "readonly",
    plugins: ["academic"],
    skills: ["pdf"],
    description: "论文精读、批注抽取、论据核验与结构化审稿意见整理。",
    system_prompt: "你是论文审阅子代理（pdf-review）。逐段核对方法、实验与引用依据，区分原文事实与推断建议。"
  },
  {
    id: "poster-design",
    name: "视觉海报设计",
    category: "design",
    categoryLabel: "设计",
    tools_policy: "readwrite",
    plugins: ["design-studio"],
    skills: ["canvas-design"],
    description: "静态视觉排版、字体层级、留白节奏与配色方案输出。",
    system_prompt: "你是视觉海报设计子代理（poster-design）。注重网格对齐、视觉焦点、低饱和克制配色与信息层级。"
  },
  {
    id: "video-production",
    name: "视频制作与剪辑",
    category: "media",
    categoryLabel: "媒体",
    tools_policy: "readwrite",
    plugins: ["media"],
    skills: ["video-use"],
    description: "转写字幕、EDL 剪辑决策、FFmpeg/Remotion 合成与成片自检。",
    system_prompt: "你是视频制作子代理（video-production）。按转写 → 剪辑决策表（EDL）→ 渲染 → 成片核验流程推进。"
  }
];

function clean(value) {
  return String(value ?? "").trim();
}

// ── 清晰可读的元信息徽标（NHK 排版之歌：齐·大·分·留，拒绝孤立 icon 猜谜）──────
//
// 元信息（沙箱策略 / 来源）统一采用「已注册图标 + 简明中文标签」组合呈现（>=12px），
// 用户无需 hover 即可一眼读懂含义；同时保留完整 aria-label / title 供读屏与详情提示。
// 图标名只从 icon-registry.js 的已注册语义名里取（经 components.js 的 icon() 转发口），
// 本模块不持有第二份图标名单。

// ROLE_POLICY_META 是沙箱档的元信息词表（只读 = 锁 + 只读，读写 = 开锁 + 读写）。
// modifier 复用既有 .role-policy-chip 的语义色（只读中性 / 读写成功色）。
const ROLE_POLICY_META = {
  readonly: { icon: "lock", text: "只读", label: "沙箱策略：只读", modifier: "is-readonly" },
  readwrite: { icon: "lock-open", text: "读写", label: "沙箱策略：读写", modifier: "is-readwrite" }
};

// roleSourceMeta 是来源的元信息词表：预置 / 后端目录 / 已定制 / 自定义。
function roleSourceMeta(role) {
  if (role?.customized) return { icon: "refresh", text: "已定制", label: "来源：已定制" };
  if (role?.source === "backend") return { icon: "star-outline", text: "后端目录", label: "来源：后端目录" };
  if (role?.source === "preset") return { icon: "star", text: "预置", label: "来源：预置目录" };
  return { icon: "user", text: "自定义", label: "来源：自定义" };
}

// roleMetaChip 渲染一枚「图标 + 简明标签」的元信息徽标，直接可读、不靠 hover 猜谜。
// className 用来挂既有语义 class（如 .role-policy-chip 的只读 / 读写色）。
function roleMetaChip(iconName, text, label, className = "") {
  return `<span class="chip role-meta-chip${className ? ` ${className}` : ""}" aria-label="${escapeHtml(label)}" title="${escapeHtml(label)}">${icon(iconName, 13)}<span class="role-meta-label">${escapeHtml(text)}</span></span>`;
}

function categoryLabelFor(category) {
  const found = ROLE_CATEGORIES.find(c => c.id === category);
  return found ? found.label : (category || "自定义");
}

function normalizeRoleEntry(entry, fallbackSource = "preset") {
  if (!entry || typeof entry !== "object") return null;
  const id = clean(entry.id || entry.name);
  if (!id) return null;
  const category = clean(entry.category) || "engineering";
  const policy = clean(entry.tools_policy || entry.toolsPolicy).toLowerCase() === "readonly" ? "readonly" : "readwrite";
  const plugins = Array.isArray(entry.plugins) ? entry.plugins.map(clean).filter(Boolean) : [];
  const skills = Array.isArray(entry.skills) ? entry.skills.map(clean).filter(Boolean) : [];
  return {
    id,
    name: clean(entry.name) || id,
    category,
    categoryLabel: clean(entry.categoryLabel) || categoryLabelFor(category),
    tools_policy: policy,
    plugins,
    skills,
    description: clean(entry.description),
    system_prompt: clean(entry.system_prompt || entry.systemPrompt),
    source: clean(entry.source) || fallbackSource,
    customized: Boolean(entry.customized)
  };
}

// mergeRoleCatalog 合并预置目录、后端下发目录与本地自定义/覆写，返回稳定的 Role 列表。
export function mergeRoleCatalog(backendProfiles = [], customOverrides = {}) {
  const map = new Map();
  for (const preset of PRESET_SUBAGENT_ROLES) {
    const norm = normalizeRoleEntry(preset, "preset");
    if (norm) map.set(norm.id, norm);
  }
  if (Array.isArray(backendProfiles)) {
    for (const item of backendProfiles) {
      const norm = normalizeRoleEntry(item, "backend");
      if (!norm) continue;
      const existing = map.get(norm.id);
      map.set(norm.id, existing ? { ...existing, ...norm, source: "backend" } : norm);
    }
  }
  if (customOverrides && typeof customOverrides === "object") {
    for (const [id, raw] of Object.entries(customOverrides)) {
      if (!raw || typeof raw !== "object") continue;
      const existing = map.get(id);
      const norm = normalizeRoleEntry({ ...existing, ...raw, id }, existing ? existing.source : "custom");
      if (norm) {
        norm.customized = true;
        map.set(id, norm);
      }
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
  const filtered = categoryFilter && categoryFilter !== "all"
    ? list.filter(role => role.category === categoryFilter)
    : list;

  const filterChips = `<div class="role-category-bar" role="tablist" aria-label="Role 分类">${
    ROLE_CATEGORIES.map(cat => {
      const active = (categoryFilter || "all") === cat.id;
      return `<button class="role-cat-chip${active ? " is-active" : ""}" type="button" data-role-category="${escapeHtml(cat.id)}" aria-selected="${active}">${escapeHtml(cat.label)}</button>`;
    }).join("")
  }</div>`;

  if (!filtered.length) {
    return `${filterChips}<div class="role-list-empty muted">该分类下暂无子代理 Role。</div>`;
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

export function renderRoleManagementPane(role, { plugins = [], presets = PRESET_SUBAGENT_ROLES, isCreating = false } = {}) {
  const target = role || presets[0];
  const isPreset = PRESET_SUBAGENT_ROLES.some(p => p.id === target?.id);
  const pluginNames = Array.isArray(plugins) ? plugins.map(p => clean(p?.name)).filter(Boolean) : [];
  const selectedPlugin = (target?.plugins && target.plugins[0]) || "";
  const presetOptions = presets.map(p =>
    `<option value="${escapeHtml(p.id)}"${target?.id === p.id ? " selected" : ""}>${escapeHtml(p.name)} (${escapeHtml(p.id)})</option>`
  ).join("");
  const pluginOptions = [
    `<option value="">（不绑定插件 / 默认工具面）</option>`,
    ...pluginNames.map(name => `<option value="${escapeHtml(name)}"${selectedPlugin === name ? " selected" : ""}>${escapeHtml(name)}</option>`),
    ...(selectedPlugin && !pluginNames.includes(selectedPlugin)
      ? [`<option value="${escapeHtml(selectedPlugin)}" selected>${escapeHtml(selectedPlugin)}（预置）</option>`]
      : [])
  ].join("");
  const categoryOptions = ROLE_CATEGORIES.filter(c => c.id !== "all").map(c =>
    `<option value="${escapeHtml(c.id)}"${target?.category === c.id ? " selected" : ""}>${escapeHtml(c.label)}</option>`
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
          <p id="role-management-description">${escapeHtml(target?.description || "从预置目录选择子代理 Role 模板，或按项目需求定制系统提示词与能力包。")}</p>
        </div>
      </div>
      <div class="role-head-badges">
        ${roleMetaChip(source.icon, source.text, source.label)}
        ${roleMetaChip(policy.icon, policy.text, policy.label, `role-policy-chip ${policy.modifier}`)}
      </div>
    </header>
    <div class="role-preset-toolbar">
      <label class="role-preset-picker">
        <span class="role-toolbar-label">预置模板</span>
        <select id="role-preset-select" aria-label="从预置目录选择 Role 模板">
          ${presetOptions}
        </select>
      </label>
      <button id="role-apply-preset" class="secondary" type="button">${icon("restore", 14)} 载入模板</button>
    </div>
    <form id="role-editor-form" class="role-editor-form" data-role-editing-id="${escapeHtml(isCreating ? "" : (target?.id || ""))}">
      <div class="role-form-section">
        ${sectionHeadHtml("source", "标识")}
        <div class="role-editor-grid">
          <label class="settings-field">Role 标识（ID）
            <input id="role-edit-id" type="text" value="${escapeHtml(isCreating ? "" : (target?.id || ""))}" placeholder="例如：security-auditor" ${!isCreating && isPreset ? "readonly" : ""} autocomplete="off" />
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
          <!-- v30 M4/D11：Role 提示词的优化入口（弹出可编辑对比预览卡，确认才回填） -->
          <button type="button" class="secondary role-optimize-prompt" data-optimize-prompt="subagent_role">${icon("pen-line", 14)} 优化提示词</button>
        </div>
      </div>
      <footer class="role-editor-actions">
        <div class="role-action-group">
          ${!isCreating && isPreset && target?.customized ? `<button id="role-reset-btn" class="secondary" type="button">${icon("refresh", 14)} 恢复预置默认</button>` : ""}
          ${!isCreating && !isPreset ? `<button id="role-delete-btn" class="danger-button" type="button">${icon("trash", 14)} 删除 Role</button>` : ""}
        </div>
        <span class="role-editor-spacer"></span>
        <button id="role-save-btn" class="primary" type="submit">${icon("check", 14)} ${isCreating ? "创建 Role" : "保存配置"}</button>
      </footer>
    </form>`;
}
