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
  const bindBlock = app.match(/async function bindWorkspaceAndStart\(workspaceID\)[\s\S]*?\n\}/)?.[0] || "";
  // 加载态经由共用开关 enterSessionSwitchLoading（内部含 renderSessionLoading
  // 与切换在途守卫，见 new-session-switch-loading.test.mjs）。
  const loading = bindBlock.indexOf("enterSessionSwitchLoading()");
  const begin = bindBlock.indexOf("await beginNewSession()");
  const bind = bindBlock.indexOf("await invoke(\"BindWorkspace\"");
  const refresh = bindBlock.indexOf("await refresh(");
  assert.ok(loading >= 0, "切换工作区必须先显示会话切换加载态");
  assert.ok(begin > loading, "加载态必须在新建/切换会话动作之前立即出现");
  assert.ok(bind >= 0, "工作区绑定必须调用 BindWorkspace");
  assert.ok(refresh > bind, "绑定成功后必须重拉权威快照，不能等可丢失的事件");
});

test("new project dialog uses the Codex-like stacked project rows", () => {
  assert.match(html, /新建任务或项目/);
  assert.match(html, /新建项目/);
  assert.match(app, /class="new-project-draft-row"/);
  assert.match(app, /class="new-project-draft-path"/);
  assert.match(app, /class="icon-button subtle new-project-draft-remove"/);
});
