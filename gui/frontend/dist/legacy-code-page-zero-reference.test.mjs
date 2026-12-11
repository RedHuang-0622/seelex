// legacy-code-page-zero-reference.test.mjs — R9 第三步的零引用门禁。
//
// 旧 code 面板（`data-right-panel="code"` 外壳 + `code-pane-tabs` 工作树 /
// 提交记录 / 工作区更改三个平级子页）已被两个平级页面接替：资源页
// （page-files.js：右侧文件导航 + 左侧既有 file-preview 抽屉）与 Git 页
// （page-git.js）。删除顺序（plan §0）：先停止被引用（页面注册表与红测转绿），
// 再删 DOM / 样式 / 逻辑，最后跑本门禁——所以这里断言的是**删干净**。
//
// 保留面同样是门禁的一部分，且是更硬的红线：
//   · 文件详情抽屉仍由 file-preview.js 的**唯一**控制器驱动（多文件 chip + 只读
//     渲染 + 编辑 + Ctrl+S 保存 + 脏守卫 + markdown/html/pdf/图片/office 分派）；
//   · 资源页的文件树点击只能经**一个** CustomEvent 通道转调既有 openFilePreview，
//     页面不得自己读取 WorkspaceFileContent、不得自己渲染、不得自己保存；
//   · 终端停靠子页与全部弹窗（含文件保存选择弹窗）不属于本批删除对象。
//
// 判据只读源码文件（index.html / app.js / styles.css / page-files.js），
// 不 import app.js：app.js 依赖 window，node --test 里起不来。

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { OPEN_FILE_PREVIEW_EVENT } from "./page-files.js";

const read = name => readFile(new URL(`./${name}`, import.meta.url), "utf8");

// 旧 code 面板的每一种引用形态都算命中：HTML 属性/id、app.js 的 elements 注册键
// 与选择器、styles.css 的 id/class 选择器。
const RETIRED_TOKENS = [
  'data-right-panel="code"',
  "code-pane-tabs",
  "code-pane-worktree",
  "code-pane-gitlog",
  "code-pane-changes"
];

// 旧资源管理器三面板的数据面宿主：随 DOM 与 app.js 刷新链一起退场。
const RETIRED_HOST_IDS = [
  "code-panes",
  "git-repo-tabs",
  "worktree-view",
  "git-log-view",
  "changes-view",
  "file-count",
  "git-log-count",
  "changes-count"
];

// app.js 里只服务于旧三面板的刷新/页签/仓库发现链。整条退场后资源页与 Git 页
// 各自用 explore-refresh.js 拉自己的数据面，不存在第二份「同一时刻一条在飞请求」。
const RETIRED_APP_TOKENS = [
  "refreshExplorerPages",
  "explorerRefresh",
  "readExplorerState",
  "renderExplorerTabs",
  "applyExplorerPageState",
  "setExplorerPage",
  "renderGitRepoTabs",
  "refreshGitRepos",
  "syncExplorerData",
  "resetExplorerData",
  "createWorkTreeView",
  "createGitLogView",
  "createWorkspaceChangesView"
];

test("旧 code 面板外壳与三个平级子页在 index.html / app.js / styles.css 中零引用", async () => {
  const texts = Object.fromEntries(
    await Promise.all(["index.html", "app.js", "styles.css"].map(async name => [name, await read(name)]))
  );
  const hits = [];
  for (const [name, source] of Object.entries(texts)) {
    for (const token of RETIRED_TOKENS) {
      if (source.includes(token)) hits.push(`${name} 仍含 ${token}`);
    }
  }
  assert.deepEqual(hits, [], `旧 code 面板已被资源页与 Git 页接替，下列引用必须为零：\n${hits.join("\n")}`);
});

test("旧三面板宿主 id 与刷新链退出 index.html / app.js", async () => {
  const [html, app] = await Promise.all([read("index.html"), read("app.js")]);
  for (const id of RETIRED_HOST_IDS) {
    assert.equal(html.includes(`id="${id}"`), false, `index.html 不得再保留旧三面板宿主 id="${id}"`);
    assert.equal(app.includes(`elements["${id}"]`), false, `app.js 不得再登记旧三面板宿主 ${id}`);
  }
  for (const token of RETIRED_APP_TOKENS) {
    assert.equal(app.includes(token), false, `app.js 不得再驱动旧三面板刷新链：${token}`);
  }
});

test("文件详情资产仍在：唯一编辑器、Ctrl+S 保存与保存选择弹窗", async () => {
  const [html, app, preview] = await Promise.all([read("index.html"), read("app.js"), read("file-preview.js")]);
  for (const kept of [
    'id="file-preview-pane"',
    'id="file-preview-view"',
    'id="file-preview-tabs"',
    'id="file-preview-rail"',
    'id="file-preview-divider"',
    'id="file-save-modal"',
    'data-right-panel="terminal"'
  ]) {
    assert.ok(html.includes(kept), `index.html 缺少保留资产 ${kept}`);
  }
  // 编辑与保存仍然是 file-preview.js 的唯一实现：app.js 只注入落盘通道与保存选择弹窗。
  assert.match(app, /createFilePreviewController\(/, "app.js 必须装配既有文件详情控制器");
  assert.match(app, /invoke\("WorkspaceWriteFile"/, "保存仍经 WorkspaceWriteFile 落盘");
  assert.match(app, /confirmPreviewSave\(/, "未保存守卫仍由 app.js 注入的保存选择实现");
  assert.match(app, /elements\["file-save-modal"\]/, "保存选择弹窗仍是唯一脏守卫出口");
  assert.match(preview, /Ctrl\+S/, "Ctrl+S 保存语义仍由 file-preview.js 唯一实现");
  assert.match(preview, /WorkspaceWriteFile|writer\(/, "落盘只走注入的 writer");
});

test("资源页文件树点击只经一个 CustomEvent 通道转调既有 openFilePreview", async () => {
  const [page, app] = await Promise.all([read("page-files.js"), read("app.js")]);

  // 通道名只有一份：页面导出常量，app.js 导入同一个常量。
  assert.equal(OPEN_FILE_PREVIEW_EVENT, "seelex:open-file-preview");
  assert.match(page, /export const OPEN_FILE_PREVIEW_EVENT/, "事件名必须由资源页导出唯一常量");
  assert.match(page, /new CustomEvent\(OPEN_FILE_PREVIEW_EVENT/, "树点击只发事件，不自己开预览");
  assert.match(page, /dispatchEvent\(/, "页面必须在 document 上分发该事件");
  assert.match(app, /import \{ OPEN_FILE_PREVIEW_EVENT \} from "\.\/page-files\.js"/, "app.js 必须复用同一事件常量");
  assert.match(app, /addEventListener\(OPEN_FILE_PREVIEW_EVENT/, "app.js 只加一个监听转调 openFilePreview");

  // 没有第二份预览器/编辑器：页面不得读取文件正文、不得调用只读渲染器、不得写盘。
  for (const forbidden of ["WorkspaceFileContent", "renderReadOnlyContent", "WorkspaceWriteFile", "base64ToBytes"]) {
    assert.equal(page.includes(forbidden), false, `资源页不得重写读取/渲染/保存：${forbidden}`);
  }
});

test("资源页详情位复用既有 #code-split 抽屉节点，openFilePreview 先打开资源页", async () => {
  const [page, app] = await Promise.all([read("page-files.js"), read("app.js")]);
  assert.match(page, /getElementById\?\.\("code-split"\)|getElementById\("code-split"\)/, "页面必须按节点身份取既有 #code-split");
  assert.match(page, /files-detail/, "页面必须有内容详情位");
  assert.match(app, /showRightPage\("files"\)/, "openFilePreview 必须确保资源页已打开");
  assert.match(app, /function openFilePreview[\s\S]*?showRightPage\("files"\)/, "打开资源页发生在 openFilePreview 内部");
});
