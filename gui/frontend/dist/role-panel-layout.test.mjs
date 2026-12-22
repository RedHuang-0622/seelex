// role-panel-layout.test.mjs — 子代理 Role 查看面板的重排契约（2026-12-18）。
//
// 用户诉求：「子代理 role 的查看面板太丑，需要优化，不要小字说明直接用 icon 解释，
// 以及优化按钮排版布局」。落到四条可判定的契约：
//
//   1. **信息分组**：详情按「标识 / 能力与策略 / 提示词」三块分组，分组头**复用**
//      section-head.js 的 sectionHeadHtml（本视图不写第二套抬头）；
//   2. **icon 化**：来源 / 沙箱档这类元信息改用**已注册**图标表达（图形来自
//      icon-registry.js），冗余解释小字删掉，但每枚图标都必须留可访问名称
//      （aria-label / title），读屏与 hover 都能拿到完整文案；
//   3. **按钮分层**：按钮收进「模板行」与「底部动作行」两组，主 / 次 / 危险用既有
//      class 分层（primary / secondary / danger-button），不新造按钮体系；
//   4. **既有契约不破**：表单控件 id、`data-optimize-prompt` 钩子、左栏行的
//      `data-role-id` / `aria-pressed` 全部保留（app.js 依赖它们）。
//
// 手法：直接断言 roles-view.js 的渲染输出（与 roles-view.test.mjs 同款），并对照
// icon-registry.js 的**已注册**图标名单——不造第二份图标名单、不自造 DOM。
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { mergeRoleCatalog, renderRoleList, renderRoleManagementPane } from "./roles-view.js";
import { sectionHeadHtml } from "./section-head.js";
import { ICON_NAMES, renderIcon } from "./icon-registry.js";

const roles = mergeRoleCatalog([
  {
    id: "backend-coding",
    name: "Backend Coding",
    domain: "engineering",
    description: "负责 API 设计、存储建模与并发安全。",
    tools_policy: "readwrite",
    plugins: ["software-engineering"],
    skills: [],
    system_prompt: "你是后端开发子代理。",
    origin: "builtin"
  },
  {
    id: "code-reviewer",
    name: "Code Reviewer",
    domain: "engineering",
    description: "只读沙箱审查。",
    tools_policy: "readonly",
    plugins: ["software-engineering"],
    skills: [],
    system_prompt: "你是只读审查子代理。",
    origin: "builtin"
  }
]);
const sample = roles.find((role) => role.id === "backend-coding");

// 面板里用到的图标语义名（分组头 + 元信息 + 按钮）。每个都必须在 icon-registry.js
// 的已注册名单里，且它的**注册渲染**必须真的出现在面板 HTML 里——名字写错时
// renderIcon 会静默回落到兜底图标，这条断言就是防那件事的。
// 按"哪块面板会出现它"分组：预置 + 读写沙箱那一屏是基准。
const BASE_ICONS = [
  ["source", 14],    // 分组头：标识
  ["shield", 14],    // 分组头：能力与策略
  ["prompt", 14],    // 分组头：提示词
  ["lock-open", 13], // 元信息：读写沙箱
  ["star", 13],      // 元信息：预置来源
  ["restore", 14],   // 按钮：载入模板
  ["pen-line", 14],  // 按钮：优化提示词
  ["check", 14]      // 按钮：保存
];

// 只读沙箱那一屏多出 lock。
const READONLY_ICONS = [["lock", 13]];
// 自定义角色多出 trash（删除 Role）。
const CUSTOM_ICONS = [["trash", 14]];

test("Role 详情按标识 / 能力与策略 / 提示词三块分组，且分组头复用 section-head.js", () => {
  const html = renderRoleManagementPane(sample, { plugins: [{ name: "software-engineering" }] });

  for (const [iconName, title] of [["source", "标识"], ["shield", "能力与策略"], ["prompt", "提示词"]]) {
    assert.ok(
      html.includes(sectionHeadHtml(iconName, title)),
      `缺少复用 sectionHeadHtml 的分组头：${title}`
    );
  }
  // 分组头只有这三处，且都来自 section-head.js（视图不自己拼 workbench-block-head）。
  const heads = html.match(/class="workbench-block-head"/g) || [];
  assert.equal(heads.length, 3, "分组头数量应为 3（且都来自 sectionHeadHtml）");
});

test("面板里的图标全部来自 icon-registry 已注册渲染", () => {
  const html = renderRoleManagementPane(sample, { plugins: [{ name: "software-engineering" }], presets: roles });
  const readonly = renderRoleManagementPane({ ...sample, tools_policy: "readonly" }, { presets: roles });
  const custom = renderRoleManagementPane({ ...sample, id: "custom-ops", origin: "user", source: "user" }, { presets: roles });

  const check = (icons, htmlFor) => {
    for (const [name, size] of icons) {
      assert.ok(ICON_NAMES.includes(name), `图标 ${name} 不在 icon-registry 已注册名单里`);
      assert.ok(
        htmlFor.includes(renderIcon(name, size)),
        `面板里必须出现 ${name} 的注册渲染（名字写错会静默回落到兜底图标）`
      );
    }
  };

  check(BASE_ICONS, html);
  check(READONLY_ICONS, readonly);
  check(CUSTOM_ICONS, custom);
});

test("元信息采用「图标 + 简明文字标签」表达：拒绝孤立 icon 猜谜并保留可访问名称", () => {
  const html = renderRoleManagementPane(sample, { plugins: [{ name: "software-engineering" }] });

  // 沙箱档：图标 + 直接可读的「读写」标签，无需 hover 即可读懂。
  assert.ok(html.includes('<span class="role-meta-label">读写</span>'), "沙箱档必须直接展示可读标签（读写）");
  assert.ok(html.includes('aria-label="沙箱策略：读写"'), "沙箱档必须留可访问名称（aria-label）");
  assert.ok(html.includes('title="沙箱策略：读写"'), "沙箱档必须留 hover 全文（title）");

  // 来源：图标 + 直接可读的「预置」标签，无需 hover 猜星星图标含义。
  assert.ok(html.includes('<span class="role-meta-label">预置</span>'), "来源必须直接展示可读标签（预置）");
  assert.ok(html.includes('aria-label="来源：预置目录"'), "来源必须留可访问名称（aria-label）");
});

test("左栏 Role 行的状态徽标采用「图标 + 简明标签」，且每行仍带 data-role-id / aria-pressed", () => {
  const html = renderRoleList(roles, "code-reviewer", "all");

  assert.ok(html.includes('data-role-id="code-reviewer"'), "行的角色 id 钩子必须保留");
  assert.ok(html.includes('aria-pressed="true"'), "选中态钩子必须保留");
  assert.ok(html.includes('aria-label="沙箱策略：只读"'), "行上的沙箱徽标必须留可访问名称");
  assert.ok(html.includes('<span class="role-meta-label">只读</span>'), "行上必须直接展示可读策略标签（只读）");
  assert.ok(html.includes(renderIcon("lock", 13)), "只读徽标必须是已注册的 lock 图标");
});

test("按钮收进模板行与底部动作行，并按主 / 次 / 危险分层", () => {
  const html = renderRoleManagementPane(sample, { plugins: [{ name: "software-engineering" }], presets: roles });

  // 模板行：选择器 + 载入模板同属一组。
  const toolbar = html.slice(html.indexOf("role-preset-toolbar"), html.indexOf("role-editor-form"));
  assert.ok(toolbar.includes('id="role-preset-select"'), "预置选择器必须在模板行里");
  assert.ok(toolbar.includes('id="role-apply-preset"'), "载入模板按钮必须在模板行里");

  // 底部动作行：主按钮固定在右侧动作位。
  const actions = html.slice(html.indexOf("role-editor-actions"));
  assert.ok(actions.includes('id="role-save-btn"'), "保存按钮必须在底部动作行里");
  assert.ok(/id="role-save-btn"[^>]*class="[^"]*primary/.test(html), "保存必须是主按钮");

  // 危险按钮：自定义角色 → "删除 Role"，且不与次按钮样式混用。
  const custom = renderRoleManagementPane({ ...sample, id: "custom-ops", origin: "user", source: "user" }, { presets: roles });
  assert.ok(/id="role-delete-btn"[^>]*class="[^"]*danger-button/.test(custom), "删除必须是危险按钮");
  assert.ok(!/id="role-delete-btn"[^>]*class="[^"]*secondary/.test(custom), "危险按钮不该同时挂 secondary");
});

test("既有表单契约不破：控件 id 与提示词优化钩子全部保留", () => {
  const html = renderRoleManagementPane(sample, { plugins: [{ name: "software-engineering" }] });

  for (const id of [
    "role-preset-select", "role-apply-preset", "role-editor-form",
    "role-edit-id", "role-edit-name", "role-edit-category", "role-edit-policy",
    "role-edit-plugin", "role-edit-skills", "role-edit-desc", "role-edit-prompt",
    "role-save-btn"
  ]) {
    assert.ok(html.includes(`id="${id}"`), `控件 ${id} 必须保留（app.js 按 id 取用）`);
  }
  assert.ok(html.includes('data-optimize-prompt="subagent_role"'), "提示词优化钩子必须保留");
  // 面板不得内联固定宽度（横向溢出的来源之一）。
  assert.ok(!/style="[^"]*width:\s*\d+px/.test(html), "面板不得内联固定像素宽度");
});

test("非对话管理页（Role/Plugin/定时/运维）在默认浮岛模式下自动隐藏概览浮岛，避免遮挡右侧内容", async () => {
  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(
    css,
    /html\[data-right-mode="island"\]\s+\.workspace\.is-plugin-manager\s*>\s*\.right-overview-popover[\s\S]*?display:\s*none\s*!important/,
    "Role/Plugin 管理页在 island 模式下必须隐藏 .right-overview-popover，避免压住右侧徽标与表单"
  );
  assert.match(
    css,
    /html\[data-right-mode="island"\]\s+\.workspace\.is-task-schedule\s*>\s*\.right-overview-popover/,
    "定时任务编辑页在 island 模式下必须隐藏 .right-overview-popover"
  );
  assert.match(
    css,
    /html\[data-right-mode="island"\]\s+\.workspace\.is-dot-ops\s*>\s*\.right-overview-popover/,
    "Dot 运维资料卡在 island 模式下必须隐藏 .right-overview-popover"
  );
});
