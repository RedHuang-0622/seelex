import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { renderPluginDocView, renderPluginSkillRows, splitFrontmatter } from "./plugin-doc-view.js";

test("splitFrontmatter separates YAML frontmatter from markdown body", () => {
  const sample = "---\r\nname: feature-forge\r\ndescription: Workshop\r\n---\r\n\r\n# Heading\n\nBody";
  const parsed = splitFrontmatter(sample);
  assert.equal(parsed.frontmatter, "name: feature-forge\ndescription: Workshop");
  assert.equal(parsed.body, "# Heading\n\nBody");

  const plain = "# Plain README\n\nNo frontmatter.";
  assert.deepEqual(splitFrontmatter(plain), { frontmatter: "", body: plain });
});

test("renderPluginSkillRows renders clickable buttons with escaped text", () => {
  const html = renderPluginSkillRows([
    { name: "feature-forge", description: "Build <specs> & criteria" }
  ]);
  assert.match(html, /<button type="button" class="plugin-skill-row" data-skill="feature-forge"/);
  assert.match(html, /Build &lt;specs&gt; &amp; criteria/);
  assert.match(html, /plugin-skill-chevron/);

  const empty = renderPluginSkillRows([], "暂无 Skill");
  assert.match(empty, /plugin-skill-empty/);
  assert.match(empty, /暂无 Skill/);
});

test("renderPluginDocView handles loading, error, missing, rendered markdown, raw mode, and back button", () => {
  const loading = renderPluginDocView({ kind: "skill_md", skill: "feature-forge", loading: true, showBack: true });
  assert.match(loading, /正在读取 feature-forge \/ SKILL\.md/);
  assert.match(loading, /data-plugin-doc-back="true"/);

  const errHtml = renderPluginDocView({ kind: "readme", plugin: "product", error: "boom" });
  assert.match(errHtml, /is-error/);
  assert.match(errHtml, /boom/);

  const missing = renderPluginDocView({ kind: "readme", plugin: "product", doc: { exists: false } });
  assert.match(missing, /暂未提供 README\.md/);

  const rendered = renderPluginDocView({
    kind: "skill_md",
    plugin: "product",
    skill: "feature-forge",
    showBack: true,
    doc: {
      exists: true,
      title: "SKILL.md",
      path: "G:\\Program\\go\\seelex\\plugins\\product\\feature-forge\\SKILL.md",
      content: "---\nname: feature-forge\n---\n\n# Feature Forge\n\nHello **world**."
    }
  });
  assert.match(rendered, /plugin-doc-frontmatter/);
  assert.match(rendered, /name: feature-forge/);
  assert.match(rendered, /<h1[^>]*>Feature Forge<\/h1>/);
  assert.match(rendered, /<strong>world<\/strong>/);
  assert.match(rendered, /data-plugin-doc-toggle-raw="true"/);
  assert.match(rendered, /data-plugin-doc-back="true"/);

  const raw = renderPluginDocView({
    kind: "skill_md",
    plugin: "product",
    skill: "feature-forge",
    rawMode: true,
    doc: {
      exists: true,
      title: "SKILL.md",
      content: "---\nname: feature-forge\n---\n# Raw <tag>"
    }
  });
  assert.match(raw, /plugin-doc-raw/);
  assert.match(raw, /# Raw &lt;tag&gt;/);
  assert.match(raw, /渲染视图/);
});

test("plugin management layout removes mgmt-tab-plugins and wires plugin.md / README / Skill 管理 tabs", async () => {
  const [html, app] = await Promise.all([
    readFile(new URL("./index.html", import.meta.url), "utf8"),
    readFile(new URL("./app.js", import.meta.url), "utf8")
  ]);

  assert.doesNotMatch(html, /id="mgmt-tab-plugins"/, "右上角冗余的 Plugin 与 Skill 按钮应删除");
  assert.doesNotMatch(app, /mgmt-tab-plugins/, "app.js 不得残留已删除的 mgmt-tab-plugins 引用");

  const idxPluginMd = html.indexOf('id="plugin-subtab-plugin-md"');
  const idxReadme = html.indexOf('id="plugin-subtab-readme"');
  const idxSkills = html.indexOf('id="plugin-subtab-skills"');
  assert.ok(idxPluginMd !== -1 && idxReadme > idxPluginMd && idxSkills > idxReadme, "子页签顺序应为 plugin.md / README / Skill 管理");
  assert.match(app, /invoke\("ReadPluginDocument"/, "前端必须通过 Bridge.ReadPluginDocument 按需读取文档");
  assert.match(app, /setAnimatedViewVisibility\(docPane/, "文档面板切换应走统一连续性动效");
  assert.match(app, /setAnimatedViewVisibility\(skillDocPane/, "SKILL.md 详情切换应走统一连续性动效");
  assert.match(app, /rollNumber\(elements\["plugin-skill-count"\]/, "Skill 计数变化应复用里程表滚动");
  assert.match(app, /MOTION_FEEDBACK_MS/, "加载延迟应复用统一动效 token 常量");

  const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(css, /@media \(hover: hover\)[\s\S]*\.plugin-skill-row:hover/, "hover 微交互需限制在支持悬停的设备");
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)[\s\S]*\.plugin-doc-back-icon/, "reduced-motion 必须完整覆盖新增交互控件");
});
