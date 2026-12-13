import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const html = await readFile(new URL("./index.html", import.meta.url), "utf8");
const css = await readFile(new URL("./styles.css", import.meta.url), "utf8");
const glass = await readFile(new URL("./themes/glass.css", import.meta.url), "utf8");
const app = await readFile(new URL("./app.js", import.meta.url), "utf8");
const summary = await readFile(new URL("./workbench-summary.js", import.meta.url), "utf8");

test("shell removes reserved divider gutters and the content-paper radius", () => {
  const shell = css.match(/\.app-shell\s*\{([\s\S]*?)\}/)?.[1] || "";
  assert.match(
    shell,
    /grid-template-columns:\s*var\(--nav-w,\s*112px\)\s+var\(--left-w,\s*268px\)\s+minmax\(0,\s*1fr\)\s+var\(--right-w,\s*300px\)/,
    "一级导航、任务列表、会话区、右栏必须是四个独立列"
  );
  assert.doesNotMatch(shell, /6px/, "主布局不得继续预留 6px 沟槽");

  const divider = css.match(/#left-divider\s*\{([\s\S]*?)\}/)?.[1] || "";
  assert.match(divider, /grid-column:\s*2/, "任务列表分隔条应覆盖在第二列边界");

  const workspace = [...css.matchAll(/\.workspace\s*\{([\s\S]*?)\}/g)]
    .map(match => match[1])
    .find(body => /border-radius/.test(body)) || "";
  assert.match(workspace, /border-radius:\s*0/, "对话区不应再有圆角纸面");
});

test("glass material uses a left-to-right opacity ramp", () => {
  assert.match(glass, /--glass-left-alpha:\s*38%/, "左栏玻璃透明度最低");
  assert.match(glass, /--glass-center-alpha:\s*66%/, "对话区玻璃透明度居中");
  assert.match(glass, /--glass-right-alpha:\s*88%/, "右栏玻璃透明度最高");
  assert.match(glass, /\.left-panel\s*\{[\s\S]*?var\(--glass-left-alpha\)/, "左栏必须消费左档透明度");
  assert.match(glass, /\.workspace\s*\{[\s\S]*?var\(--glass-center-alpha\)/, "对话区必须消费中档透明度");
  assert.match(glass, /\.right-panel\s*\{[\s\S]*?var\(--glass-right-alpha\)/, "右栏必须消费右档透明度");
});

test("left navigation is a standalone rail beside the task list", () => {
  const nav = html.match(/<nav[^>]+id="left-nav"[\s\S]*?<\/nav>/)?.[0] || "";
  assert.ok(nav, "左侧顶部导航必须存在");
  for (const page of ["tasks", "scheduled", "plugins"]) {
    assert.match(nav, new RegExp(`data-left-page="${page}"`), `缺少 ${page} 导航项`);
  }
  assert.match(nav, />聊天</);
  assert.match(nav, />定时任务</);
  assert.match(nav, />插件 Skill</);
  // 收起/展开开关已删（用户口径 2026-10-31：「左侧的图标栏不需要展开」）：
  // 导航栏固定成只放图标的窄轨，没有第二个状态，也就不该再有那个开关。
  assert.doesNotMatch(html, /id="toggle-left-nav"/, "主导航不再有收起/展开开关");
  assert.doesNotMatch(html, /nav-panel-head/, "导航列顶部那条开关带已删");
  assert.match(html, /<aside class="nav-panel"/, "一级导航必须独立成一列");
  assert.match(html, /<aside class="left-panel task-panel panel"/, "任务列表必须是第二列");
  const navStart = html.indexOf('<aside class="nav-panel"');
  const taskStart = html.indexOf('<aside class="left-panel task-panel panel"');
  assert.ok(navStart >= 0 && taskStart > navStart, "导航列必须在任务列表左侧");
  assert.match(html, /id="left-page-tasks"/);
  assert.match(html, /id="left-page-scheduled"/);
  assert.match(html, /id="left-page-plugins"/);
  assert.doesNotMatch(html, /id="left-page-skills"/, "Skill 不再占第四个一级页面");
  assert.match(app, /function showLeftPage\(/);
  // 折叠状态与它的 localStorage 键随开关一起退场：导航栏只有一个状态（图标窄轨），
  // 没有可记忆的展开/收起。
  assert.doesNotMatch(app, /seelex\.left-nav\.collapsed/, "导航已固定为图标窄轨，不再记忆折叠状态");
});

test("会话页分段控件挂在主区顶部：对话 / 轨迹 是页内模式", () => {
  const tabs = html.match(/<nav[^>]+id="conversation-tabs"[^>]*>[\s\S]*?<\/nav>/)?.[0] || "";
  assert.ok(tabs, "中栏顶部必须保留会话页分段控件宿主");
  assert.match(tabs, /role="tablist"/);
  assert.match(tabs, /aria-label="会话页视图"/);
  assert.match(tabs, /data-conversation-mode="chat"/);
  assert.match(tabs, /data-conversation-mode="trajectory"/);
  assert.doesNotMatch(tabs, /draggable=/, "页内分段不可拖拽");
  const workspaceStart = html.indexOf('<main class="workspace">');
  const tabsStart = html.indexOf(tabs);
  const mainHostStart = html.indexOf('id="main-host"');
  assert.ok(workspaceStart >= 0 && tabsStart > workspaceStart && tabsStart < mainHostStart,
    "分段控件必须在 workspace 顶部、主视图内容之前");

  assert.match(app, /"conversation-tabs"/, "app.js 必须取得会话页分段控件宿主");
  assert.match(app, /function bindConversationModes\(/, "分段按钮必须绑定点击与键盘切换");
  assert.doesNotMatch(app, /bindDockTabs/, "停靠页签绑定已随 dock 布局退役");
});

test("left navigation stays mode-owned black or white, not skin-owned", () => {
  assert.match(css, /--left-nav-bg:\s*#ffffff/, "浅色导航必须是纯白");
  assert.match(
    css,
    /:root\[data-theme="dark"\]\s*\{[\s\S]*?--left-nav-bg:\s*#000000/,
    "深色导航必须是纯黑"
  );
  const rule = [...css.matchAll(/\.nav-panel\s*\{([\s\S]*?)\}/g)]
    .map(match => match[1])
    .find(body => /background/.test(body)) || "";
  assert.match(rule, /background:\s*var\(--left-nav-bg\)/);
  assert.doesNotMatch(rule, /--accent|--skin-|gradient/, "导航底色不得被皮肤或渐变接管");
});

test("plugin entries live in the task list while skill management lives in the middle", () => {
  const runtime = html.slice(html.indexOf('id="runtime-modal"'));
  assert.doesNotMatch(runtime, /id="plugin-list"/, "运行状态不再显示插件");
  assert.doesNotMatch(runtime, /id="skill-list"/, "运行状态不再显示 Skill");
  const pluginPage = html.slice(html.indexOf('id="left-page-plugins"'));
  assert.match(pluginPage, /id="plugin-list"/);
  const pluginManagement = html.slice(html.indexOf('id="plugin-management"'));
  assert.match(pluginManagement, /id="skill-list"/);
  assert.match(pluginManagement, /plugin-skill-section/);
  assert.match(app, /function openPluginManagement\(/);
  assert.match(app, /classList\.add\("is-plugin-manager"\)/);
  // 插件页面只看不切：点插件只改本页停留位（state.selectedPlugin）并重画，
  // 绝不 invoke SwitchPlugin（改进程级激活态只走 `#` 命令）。
  assert.doesNotMatch(app, /invoke\("SwitchPlugin"/, "插件页面不许做插件切换");
  assert.match(app, /state\.selectedPlugin/, "插件页面必须有本页停留位");
  assert.match(app, /renderSelectedPluginSkills/, "Skill 列表必须跟着停留位走");
});

test("plugin page refresh rescans the plugin roots instead of only repainting", () => {
  const pluginPage = html.slice(html.indexOf('id="left-page-plugins"'));
  assert.match(pluginPage, /id="plugin-refresh"/, "插件页要有刷新键");
  assert.match(
    pluginPage,
    /<span class="section-actions"><span id="plugin-count"/,
    "刷新键与计数徽标同在同一行（标题行靠右）"
  );
  // 刷新 = 重扫磁盘（plugins_reload 的线上落点），不是只重拉快照：
  // 只重拉快照会把"磁盘上新增/删除的插件"永远留在旧视图里。
  assert.match(app, /invoke\("ReloadPlugins"\)/, "刷新键必须重扫插件根");
  assert.match(app, /showToast\(error\)/, "刷新失败要把后端错误原样提示");
  // 插件清单吃满左栏剩余高度：不再属于"320px 块内限高"那一组。
  // 判据直接取 styles.css 里含 max-height: min(38vh, 320px) 的那条规则块（分块限高的
  // 唯一口径），断言它的选择器列表不含 #plugin-list；不拿任何会被后续批次删除的
  // 选择器当切片锚点（旧锚点 #account-list 已随 R9 删除，切片会退化成空串）。
  const capBlock = css.match(/([^{}]+)\{[^{}]*max-height:\s*min\(38vh,\s*320px\)[^{}]*\}/);
  assert.ok(capBlock, "「第 24 节分块限高」规则块必须存在（max-height: min(38vh, 320px)）");
  // 只判选择器列表（去掉紧挨着的段注释），注释里提到插件不算命中。
  const capSelectors = capBlock[1].replace(/\/\*[\s\S]*?\*\//g, "").trim();
  assert.ok(capSelectors.length > 0, "限高块必须带选择器列表");
  assert.doesNotMatch(capSelectors, /#plugin-list/, "插件清单不再套块内限高（office 会被藏到首屏外）");
  assert.match(css, /\.left-page-section > \.stack-list \{ flex: none; max-height: none; overflow: visible; \}/);
  assert.match(css, /\.plugin-refresh \{[^}]*color: var\(--faint\)/, "刷新键空闲时是低对比");
});

test("scheduled task editing lives inside the middle session workspace", () => {
  assert.doesNotMatch(html, /id="scheduled-task-modal"/, "定时任务不再使用弹窗");
  assert.doesNotMatch(html, /id="scheduled-table-modal"/, "定时任务不再使用表格弹窗");
  const workspaceStart = html.indexOf('<main class="workspace">');
  const editor = html.indexOf('id="scheduled-editor"');
  const workspaceEnd = html.indexOf('</main>', workspaceStart);
  assert.ok(editor > workspaceStart && editor < workspaceEnd, "编辑器必须在会话主区内部");
  assert.match(html, /class="scheduled-editor-body"/);
  assert.match(html, /id="scheduled-task-cancel"/);
  assert.match(app, /classList\.add\("is-task-schedule"\)/);
  assert.match(app, /classList\.remove\("is-task-schedule"\)/);
});

test("workbench renders in its page module and separates todo from task and subagent", async () => {
  const page = await readFile(new URL("./page-workbench.js", import.meta.url), "utf8");
  assert.doesNotMatch(html, /id="work-table-open"/, "工作台不再保留打开表格按钮");
  assert.doesNotMatch(html, /id="work-table-modal"/, "工作台不再保留表格弹窗");
  // R9：旧内联摘要宿主随工作台面板删除，摘要由工作台页模块渲染。
  assert.doesNotMatch(html, /id="workbench-summary-view"/, "旧工作台摘要宿主必须删除");
  assert.match(page, /renderWorkbenchSummary\(/, "工作台页必须渲染任务摘要");
  assert.equal(page.includes("renderTeamBoard("), false, "B10d 退场：工作台页不再渲染团队看板");
  assert.match(summary, /renderWorkbenchSummary\(/);
  assert.match(summary, /暂时没有 todo 项/);
  assert.doesNotMatch(app, /function openWorkTable\(/);
  assert.doesNotMatch(app, /setModal\("work-table-modal"/);
});
