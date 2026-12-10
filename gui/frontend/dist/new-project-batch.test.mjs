import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const html = await readFile(new URL("./index.html", import.meta.url), "utf8");
const app = await readFile(new URL("./app.js", import.meta.url), "utf8");

test("new project dialog keeps a temporary draft list before creating", () => {
  assert.match(html, /id="new-project-drafts"/, "必须有待创建项目列表");
  assert.match(html, /id="new-project-create"/, "必须有批量创建动作");
  assert.match(app, /let newProjectDrafts\s*=\s*\[\]/, "前端必须持有新建项目 temp list");
  assert.match(app, /function renderNewProjectDrafts\(/);
  assert.match(app, /function addNewProjectDraft\(/);
});

test("project creation is sent to one backend batch call", () => {
  assert.match(app, /invoke\("CreateWorkspaces",/);
  assert.doesNotMatch(
    app.match(/elements\["new-session-pick-folder"\][\s\S]*?\n\}\);/)?.[0] || "",
    /invoke\("CreateWorkspace",/,
    "选择文件夹只能进入 temp list，不能在每次选择时立即创建"
  );
});

test("project creation has a routable session before the split write", () => {
  const createBlock = app.match(/elements\["new-project-create"\]\.addEventListener\("click",[\s\S]*?\n\}\);/)?.[0] || "";
  const ensureDraft = createBlock.indexOf("await beginNewSession()");
  const createWorkspaces = createBlock.indexOf('invoke("CreateWorkspaces"');
  assert.ok(ensureDraft >= 0, "空实例创建项目前必须先建立可路由的草稿会话");
  assert.ok(createWorkspaces > ensureDraft, "草稿会话必须先于 CreateWorkspaces");
});

test("binding a project refreshes the authoritative workspace projection", () => {
  const bindBlock = app.match(/async function beginNewSessionInWorkspace\(workspaceID\)[\s\S]*?\n\}/)?.[0] || "";
  // 加载态经由共用开关 enterSessionSwitchLoading（内部含 renderSessionLoading
  // 与切换在途守卫，见 new-session-switch-loading.test.mjs）。
  const loading = bindBlock.indexOf("enterSessionSwitchLoading()");
  const begin = bindBlock.indexOf("await beginNewSession(workspaceID)");
  assert.ok(loading >= 0, "切换工作区必须先显示会话切换加载态");
  assert.ok(begin > loading, "加载态必须在一步新建/绑定会话动作之前立即出现");
  assert.ok(!bindBlock.includes('invoke("BindWorkspace"'), "工作区新建必须一步成型，不得再走 Begin + BindWorkspace 两步");
});

test("new project dialog uses the Codex-like stacked project rows", () => {
  assert.match(html, /新建任务或项目/);
  assert.match(html, /新建项目/);
  assert.match(app, /class="new-project-draft-row"/);
  assert.match(app, /class="new-project-draft-path"/);
  assert.match(app, /class="icon-button subtle new-project-draft-remove"/);
});

// 这段收尾过去被错放在「队列编辑」的失败路径里（见 queue-edit.test.mjs 的反残留用例），
// 批量建项目自己反而没有：部分成功 + I/O 错误时，用户点重试会拿同一目录再创建一次。
test("partial batch failure resyncs authority instead of replaying the same roots", () => {
  const createBlock = app.match(/elements\["new-project-create"\]\.addEventListener\("click",[\s\S]*?\n\}\);/)?.[0] || "";
  assert.ok(createBlock.includes("await refresh({ scroll: false })"), "失败后必须先取权威项目表");
  assert.ok(createBlock.includes("newProjectDrafts = newProjectDrafts.filter"), "已建成的根路径必须从 temp list 移除");
  assert.ok(createBlock.includes("renderNewSessionWorkspaces()"), "项目表要跟着权威读数重画");
  const catchBlock = createBlock.slice(createBlock.indexOf("} catch (error) {"));
  assert.ok(catchBlock.length > 0, "批量创建必须有失败路径");
  assert.ok(!catchBlock.includes("newProjectDrafts = [];"), "失败路径不得清空用户还没建的草稿");
});
