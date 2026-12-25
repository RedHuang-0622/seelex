import { escapeHtml, icon } from "./components.js";
import { createExplorerRefresh } from "./explorer-refresh.js";
import { emptyHandle, ensurePageStyles } from "./page-factory.js";
import {
  gitCommitDetailView,
  gitLogView,
  renderGitCommitDetailHTML,
  renderGitLogHTML
} from "./git-log-view.js";
import { buildRepoTabs, normalizeRepoRefs, renderRepoTabs, resolveSelectedRepo } from "./git-repos.js";
import { kindLabel, renderWorkspaceChangesHTML, workspaceChangesView } from "./workspace-changes.js";
import { PREVIEW_LIMITS, previewKindForPath, renderReadOnlyContent } from "./file-preview.js";
import { requestPage } from "./right-pages.js";
import { invokeBridge } from "./bridge-api.js";

// page-git.js — 右栏「Git」页：提交列表 + 工作区更改，以及两个只读子页。
//
// 生态位：right-pages.js 的注册表按页面 id "git" 找到 mount。数据面全部来自
// frontend-ports.md §3.3：WorkspaceGitRepos / WorkspaceGitLog / WorkspaceChanges /
// WorkspaceGitCommitDetail / WorkspaceGitCommitFileContent / WorkspaceFileContent。
//
// 交互：
//   · 提交行点击 → requestPage("commit:<hash>") 打开 diff 预览子页（改动文件
//     列表 + 每个文件的增删行底色）；子页里的文件行可再读该提交时的内容。
//   · 工作区更改行点击 → requestPage("file:<path>") 打开文件详情子页（VS Code
//     式只读预览，渲染走 file-preview.js 的唯一分派）。
//   · 提交列表与工作区更改始终留在本页（不是子页、不弹窗）。
//
// 数据通道：WorkspaceChanges 的**唯一拉取方**是本页。每次成功拉取后在本页
// document 上发 WORKSPACE_CHANGES_EVENT（detail = { repo, view }，view 已由
// workspaceChangesView 归一化）——右栏概览的「变更」读数与文件详情 chip 的
// 「看 diff」入口都只消费这一条事件，不各自再拉一次（AGENTS §8 单一实现）。
//
// 边界：
//   · import 期不访问 window / document；DOM 只在 mount 后使用。
//   · 跨页只有 right-pages.requestPage 一条入口；Bridge 只走 bridge-api.js。
//   · 不订阅 seelex:event、不持有第二份快照；update(model) 只识别工作区切换。
//   · 事件只在 WorkspaceChanges 成功后发一次；页面销毁后不再发（destroyed 守卫）。
//   · diff 渲染只有 app.js 的 diff-view 一条路（diff-channel-wiring.test.mjs 钉住
//     "别处不得再引 diff-view"），所以本页不引 diff-view、不调 WorkspaceDiff。
//   · 端口清单没有「提交补丁正文」：子页只展示 git numstat 的增删行数，不伪造行级 patch。

const REPO_TAB_CLASS = "code-pane-tabs git-repo-tabs is-hidden";
const LOG_LIMIT = 20;
const CHANGES_LIMIT = 200;
const COMMIT_FILES_LIMIT = 200;

// WORKSPACE_CHANGES_EVENT 是「工作区有未提交改动」读数的**唯一**广播通道：
// app.js 的概览读数与文件详情 chip 的 Δ 入口都只监听它（事件名只有这一份）。
export const WORKSPACE_CHANGES_EVENT = "seelex:workspace-changes";

// PAGE_GIT_CSS 只补页面自身需要的骨架：两行卡片布局、子页滚动容器。
// 行/卡片的观感仍复用 styles.css 的 .code-pane* / .git-* / .diff-* 族。
const PAGE_STYLES_ID = "right-page-git-styles";
const PAGE_GIT_CSS = `
[data-page-git] { display: flex; flex-direction: column; min-width: 0; min-height: 0; height: 100%; }
[data-page-git] .git-page {
  display: flex;
  flex-direction: column;
  gap: 10px;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  padding: 10px;
  overflow: hidden;
}
[data-page-git] .git-page-body {
  display: grid;
  grid-template-rows: minmax(0, 1.4fr) minmax(0, 1fr);
  gap: 10px;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
}
[data-page-git] .git-page-card { min-height: 0; }
[data-page-git] .git-page-empty { padding: 8px 10px; color: var(--faint); font-size: 12px; }
[data-page-git] .git-commit-preview {
  display: flex;
  flex-direction: column;
  gap: 10px;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  padding: 10px;
  overflow: auto;
}
[data-page-git] .git-commit-stats { display: grid; gap: 8px; }
[data-page-git] .git-commit-file-body { min-height: 160px; flex: none; }
[data-page-git] .git-diff-preview {
  display: flex;
  flex-direction: column;
  gap: 8px;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  padding: 10px;
  overflow: hidden;
}
[data-page-git] [data-git-file-view]:not(.muted) {
  display: block;
  overflow: auto;
}
`;

async function copyText(text) {
  try {
    await globalThis.navigator?.clipboard?.writeText?.(text);
  } catch {
    /* 复制失败静默：hash 已展示，不影响视图 */
  }
}

// renderCommitStatLines 渲染提交子页的「增删行」段：一个文件一段，增行/删行各自
// 是既有 .diff-line.is-add / .is-del（底色与统一 diff 同一套），行数来自
// WorkspaceGitCommitDetail 的 git numstat。端口没有提交补丁正文，这里不编行内容。
function renderCommitStatLines(view) {
  if (!view || view.error) return "";
  const files = Array.isArray(view.files) ? view.files : [];
  if (files.length === 0) return "";
  const sections = files.map(file => {
    const lines = [];
    if (file.binary) {
      lines.push('<span class="diff-line is-meta">二进制文件（git 不提供行数）</span>');
    } else {
      if (file.additions) lines.push(`<span class="diff-line is-add">+${file.additions} 行</span>`);
      if (file.deletions) lines.push(`<span class="diff-line is-del">−${file.deletions} 行</span>`);
      if (!file.additions && !file.deletions) {
        lines.push('<span class="diff-line is-context">无文本行增删</span>');
      }
    }
    const badges = [];
    if (file.kind) badges.push(`<span class="diff-badge">${escapeHtml(kindLabel(file.kind))}</span>`);
    if (file.oldPath) badges.push(`<span class="diff-old">← ${escapeHtml(file.oldPath)}</span>`);
    return `<section class="diff-file">
      <div class="diff-head"><span class="diff-path">${escapeHtml(file.path)}</span>${badges.join("")}</div>
      <pre class="diff-body">${lines.join("")}</pre>
    </section>`;
  }).join("");
  return `<div class="diff-summary">增删行数（git numstat）</div>${sections}`
    + '<div class="diff-note">端口只提供每个文件的增删行数，没有提交补丁正文。</div>';
}

// mountCommitPage 是 "commit:<hash>" 子页：改动文件列表（复用 git-log-view.js 的
// 唯一文件清单渲染器）+ 增删行底色 + 「该提交时的文件内容」只读视图。
function mountCommitPage(host, { hash, repo, invoke }) {
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!host || !doc) return emptyHandle();

  ensurePageStyles(doc, PAGE_STYLES_ID, PAGE_GIT_CSS);
  host.dataset.pageGit = "true";
  host.dataset.gitCommitPage = "true";
  host.innerHTML = "";

  const el = (tag, className = "") => {
    const node = doc.createElement(tag);
    if (className) node.className = className;
    return node;
  };

  const wrap = el("div", "git-commit-preview");
  const detailHost = el("div", "git-commit-detail");
  detailHost.dataset.gitCommitDetail = "true";
  detailHost.innerHTML = '<div class="git-commit-busy">正在读取提交详情…</div>';
  const statsHost = el("div", "git-commit-stats");
  statsHost.dataset.gitCommitStats = "true";
  const fileView = el("div", "file-preview-view git-commit-file-body muted");
  fileView.dataset.gitCommitFileView = "true";
  wrap.append(detailHost, statsHost, fileView);
  host.appendChild(wrap);

  let destroyed = false;
  let generation = 0;
  const cleanups = [];

  function runCleanups() {
    while (cleanups.length) {
      const task = cleanups.pop();
      try {
        task();
      } catch {
        /* 单项回收失败不影响切换 */
      }
    }
  }

  async function openCommitFile(path, commitHash) {
    if (!path) return;
    const kind = previewKindForPath(path);
    const token = ++generation;
    runCleanups();
    fileView.classList.add("muted");
    fileView.innerHTML = `<div class="file-preview-notice">正在读取 ${escapeHtml(path)}</div>`;
    let payload = null;
    let failure = "";
    try {
      payload = await invoke(
        "WorkspaceGitCommitFileContent",
        repo,
        commitHash || hash,
        path,
        PREVIEW_LIMITS[kind] || PREVIEW_LIMITS.text
      );
    } catch (error) {
      failure = error?.message || String(error);
    }
    if (destroyed || token !== generation) return;
    if (failure) {
      fileView.innerHTML = `<div class="git-commit-error">${escapeHtml(failure)}</div>`;
      return;
    }
    fileView.innerHTML = "";
    fileView.classList.remove("muted");
    try {
      await renderReadOnlyContent(fileView, payload, {
        path,
        kind,
        isCurrent: () => !destroyed && token === generation,
        addCleanup: task => cleanups.push(task)
      });
    } catch (error) {
      if (destroyed || token !== generation) return;
      fileView.innerHTML = `<div class="git-commit-error">${escapeHtml(error?.message || String(error))}</div>`;
    }
  }

  detailHost.addEventListener("click", event => {
    const back = event.target?.closest?.("[data-git-back]");
    if (back) {
      requestPage("git");
      return;
    }
    const hashButton = event.target?.closest?.("[data-git-hash]");
    if (hashButton) {
      void copyText(hashButton.dataset.gitHash || "");
      return;
    }
    const fileRow = event.target?.closest?.("[data-git-file]");
    if (fileRow) {
      void openCommitFile(fileRow.dataset.gitFile || "", fileRow.dataset.gitCommit || hash);
    }
  });

  void (async () => {
    let payload = null;
    let failure = "";
    try {
      payload = await invoke("WorkspaceGitCommitDetail", repo, hash, COMMIT_FILES_LIMIT);
    } catch (error) {
      failure = error?.message || String(error);
    }
    if (destroyed) return;
    if (failure) {
      detailHost.innerHTML = `<div class="git-commit-error">${escapeHtml(failure)}</div>`;
      return;
    }
    const view = gitCommitDetailView(payload);
    detailHost.innerHTML = renderGitCommitDetailHTML(view);
    statsHost.innerHTML = renderCommitStatLines(view);
  })();

  function destroy() {
    destroyed = true;
    generation += 1;
    runCleanups();
    host.innerHTML = "";
  }

  return { update() {}, destroy };
}

// mountFilePage 是 "file:<path>" 子页：工作区某个改动的**文件详情**（VS Code 式
// 只读预览）。渲染走 file-preview.js 的唯一只读分派；diff 通道仍归 app.js 的
// diff-view 唯一实现（diff-channel-wiring.test.mjs 钉住"别处不得再引 diff-view"）。
function mountFilePage(host, { path, invoke }) {
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!host || !doc) return emptyHandle();

  ensurePageStyles(doc, PAGE_STYLES_ID, PAGE_GIT_CSS);
  host.dataset.pageGit = "true";
  host.dataset.gitFilePage = "true";
  host.innerHTML = "";

  const el = (tag, className = "") => {
    const node = doc.createElement(tag);
    if (className) node.className = className;
    return node;
  };

  const wrap = el("div", "git-diff-preview");
  const head = el("div", "code-pane-head");
  const title = el("span", "code-pane-title");
  title.textContent = path;
  head.appendChild(title);
  const view = el("div", "file-preview-view muted");
  view.dataset.gitFileView = "true";
  view.innerHTML = `<div class="file-preview-notice">正在读取 ${escapeHtml(path)}</div>`;
  wrap.append(head, view);
  host.appendChild(wrap);

  let destroyed = false;
  const cleanups = [];

  function runCleanups() {
    while (cleanups.length) {
      const task = cleanups.pop();
      try {
        task();
      } catch {
        /* 单项回收失败不影响视图 */
      }
    }
  }

  void (async () => {
    const kind = previewKindForPath(path);
    let payload = null;
    let failure = "";
    try {
      payload = await invoke("WorkspaceFileContent", path, PREVIEW_LIMITS[kind] || PREVIEW_LIMITS.text);
    } catch (error) {
      failure = error?.message || String(error);
    }
    if (destroyed) return;
    if (failure) {
      view.innerHTML = `<div class="files-error">${escapeHtml(failure)}</div>`;
      return;
    }
    view.innerHTML = "";
    view.classList.remove("muted");
    try {
      await renderReadOnlyContent(view, payload, {
        path,
        kind,
        isCurrent: () => !destroyed,
        addCleanup: task => cleanups.push(task)
      });
    } catch (error) {
      if (destroyed) return;
      view.innerHTML = `<div class="files-error">${escapeHtml(error?.message || String(error))}</div>`;
    }
  })();

  function destroy() {
    destroyed = true;
    runCleanups();
    host.innerHTML = "";
  }

  return { update() {}, destroy };
}

export function mount(host, ports = { invoke: invokeBridge }) {
  const invoke = typeof ports?.invoke === "function" ? ports.invoke : invokeBridge;
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  if (!host || !doc) return emptyHandle();

  ensurePageStyles(doc, PAGE_STYLES_ID, PAGE_GIT_CSS);
  host.dataset.pageGit = "true";
  host.innerHTML = "";

  const el = (tag, className = "") => {
    const node = doc.createElement(tag);
    if (className) node.className = className;
    return node;
  };

  const page = el("div", "git-page");
  const repoTabs = el("div", REPO_TAB_CLASS);
  repoTabs.dataset.gitRepos = "true";
  repoTabs.setAttribute("role", "tablist");
  repoTabs.setAttribute("aria-label", "git 仓库");

  const bodyWrap = el("div", "git-page-body");

  const logCard = el("section", "code-pane git-page-card");
  const logHead = el("div", "code-pane-head");
  const logTitle = el("span", "code-pane-title");
  logTitle.textContent = "提交";
  const refreshButton = el("button", "code-pane-refresh");
  refreshButton.type = "button";
  refreshButton.dataset.gitRefresh = "true";
  refreshButton.title = "刷新提交与工作区更改";
  refreshButton.setAttribute("aria-label", "刷新提交与工作区更改");
  refreshButton.innerHTML = icon("refresh", 14);
  logHead.append(logTitle, refreshButton);
  const logHost = el("div", "code-pane-body git-log-view");
  logHost.dataset.gitLog = "true";
  logHost.innerHTML = '<div class="git-page-empty">正在读取提交记录…</div>';
  logCard.append(logHead, logHost);

  const changesCard = el("section", "code-pane git-page-card");
  const changesHead = el("div", "code-pane-head");
  const changesTitle = el("span", "code-pane-title");
  changesTitle.textContent = "工作区更改";
  changesHead.appendChild(changesTitle);
  const changesHost = el("div", "code-pane-body changes-view");
  changesHost.dataset.gitChanges = "true";
  changesHost.innerHTML = '<div class="git-page-empty">正在读取工作区更改…</div>';
  changesCard.append(changesHead, changesHost);

  bodyWrap.append(logCard, changesCard);
  page.append(repoTabs, bodyWrap);
  host.appendChild(page);

  let destroyed = false;
  let repos = [];
  let selectedRepo = "";
  let logView = null;
  let changesView = null;

  function repoRoot() {
    return selectedRepo || ".";
  }

  // publishWorkspaceChanges 广播一次归一化读数：在 document 上发事件，而不是直接
  // 调 app.js（页面不反向依赖外壳）。后端返回 error 时不算「成功」，不广播（否则
  // 概览会把一次读取失败显示成「工作区干净」）。repo 用 repoRoot()：消费者的仓库
  // 判据只认 "." / ""（工作区根），子仓库的读数由消费者自己忽略。
  function publishWorkspaceChanges(view) {
    if (destroyed || !view || view.error) return;
    if (typeof doc.dispatchEvent !== "function" || typeof CustomEvent !== "function") return;
    doc.dispatchEvent(new CustomEvent(WORKSPACE_CHANGES_EVENT, {
      detail: { repo: repoRoot(), view }
    }));
  }

  function renderRepoError(error) {
    repoTabs.innerHTML = "";
    repoTabs.classList.add("is-hidden");
    const raw = error?.message || String(error);
    if (/no workspace bound/i.test(raw)) {
      logHost.innerHTML = '<div class="git-log-empty">当前会话尚未绑定本地项目工作区，选择或新建项目后即可查看 Git 提交历史。</div>';
      changesHost.innerHTML = '<div class="changes-empty">绑定本地项目工作区后即可查看工作区更改。</div>';
      return;
    }
    const message = escapeHtml(raw);
    logHost.innerHTML = `<div class="git-log-error">${message}</div>`;
    changesHost.innerHTML = "";
  }

  async function loadRepos() {
    let result = null;
    try {
      result = await invoke("WorkspaceGitRepos");
    } catch (error) {
      if (destroyed) return;
      renderRepoError(error);
      return;
    }
    if (destroyed) return;
    repos = normalizeRepoRefs(result?.repos);
    selectedRepo = resolveSelectedRepo(repos, selectedRepo);
    const tabs = buildRepoTabs(repos, selectedRepo);
    repoTabs.innerHTML = renderRepoTabs(tabs);
    repoTabs.classList.toggle("is-hidden", !tabs.show);
    if (result?.error) {
      logHost.innerHTML = `<div class="git-log-error">${escapeHtml(result.error)}</div>`;
    }
    reload();
  }

  function renderLog() {
    if (!logView) {
      logHost.innerHTML = '<div class="git-log-empty">暂无提交记录</div>';
      return;
    }
    if (logView.error) {
      if (/no workspace bound/i.test(logView.error)) {
        logHost.innerHTML = '<div class="git-log-empty">当前会话尚未绑定本地项目工作区，选择或新建项目后即可查看 Git 提交历史。</div>';
        return;
      }
      logHost.innerHTML = `<div class="git-log-error">${escapeHtml(logView.error)}</div>`;
      return;
    }
    if (logView.commits.length === 0) {
      logHost.innerHTML = '<div class="git-log-empty">仓库暂无提交</div>';
      return;
    }
    logHost.innerHTML = renderGitLogHTML(logView);
  }

  function renderChanges() {
    if (!changesView) {
      changesHost.innerHTML = '<div class="changes-empty">暂无改动信息</div>';
      return;
    }
    if (changesView.error) {
      if (/no workspace bound/i.test(changesView.error)) {
        changesHost.innerHTML = '<div class="changes-empty">绑定本地项目工作区后即可查看工作区更改。</div>';
        return;
      }
      changesHost.innerHTML = `<div class="changes-error">${escapeHtml(changesView.error)}</div>`;
      return;
    }
    if (changesView.entries.length === 0) {
      changesHost.innerHTML = '<div class="changes-empty">工作区干净：没有未提交改动</div>';
      return;
    }
    changesHost.innerHTML = renderWorkspaceChangesHTML(changesView);
  }

  const refresh = createExplorerRefresh({
    load: pageId => (pageId === "log"
      ? invoke("WorkspaceGitLog", repoRoot(), LOG_LIMIT)
      : invoke("WorkspaceChanges", repoRoot(), CHANGES_LIMIT)),
    commit: entries => {
      if (destroyed) return;
      for (const { page: pageId, data } of entries) {
        if (pageId === "log") {
          logView = gitLogView(data);
          renderLog();
        } else {
          changesView = workspaceChangesView(data);
          renderChanges();
          // 初始装载 / 切仓库 / 手动刷新都经这一个 commit 分支落地，因此广播也只有
          // 这一处（不会出现第二份读数来源）。
          publishWorkspaceChanges(changesView);
        }
      }
    },
    onError: error => {
      if (destroyed) return;
      const raw = error?.message || String(error);
      if (/no workspace bound/i.test(raw)) {
        logHost.innerHTML = '<div class="git-log-empty">当前会话尚未绑定本地项目工作区，选择或新建项目后即可查看 Git 提交历史。</div>';
        changesHost.innerHTML = '<div class="changes-empty">绑定本地项目工作区后即可查看工作区更改。</div>';
        return;
      }
      const message = escapeHtml(raw);
      logHost.innerHTML = `<div class="git-log-error">${message}</div>`;
      changesHost.innerHTML = `<div class="changes-error">${message}</div>`;
    }
  });

  function reload() {
    refresh.setRoot(repoRoot());
    void refresh.refresh(["log", "changes"]);
  }

  refreshButton.addEventListener("click", () => {
    void loadRepos();
  });

  repoTabs.addEventListener("click", event => {
    const tab = event.target?.closest?.("[data-git-repo]");
    if (!tab) return;
    const rel = tab.dataset.gitRepo || "";
    if (!rel || rel === selectedRepo) return;
    selectedRepo = rel;
    const tabs = buildRepoTabs(repos, selectedRepo);
    repoTabs.innerHTML = renderRepoTabs(tabs);
    reload();
  });

  // 提交行点击 → diff 预览子页。复制 hash 的按钮（data-git-hash）不触发跳转。
  function openCommitPage(hash) {
    if (!hash) return;
    const commit = (logView?.commits || []).find(item => item.hash === hash) || null;
    requestPage(`commit:${hash}`, {
      title: commit?.shortHash || hash.slice(0, 8),
      icon: "branch",
      mount: node => mountCommitPage(node, { hash, repo: repoRoot(), invoke })
    });
  }

  logHost.addEventListener("click", event => {
    const hashButton = event.target?.closest?.("[data-git-hash]");
    if (hashButton) {
      void copyText(hashButton.dataset.gitHash || "");
      return;
    }
    const commitRow = event.target?.closest?.("[data-git-commit]");
    if (commitRow) openCommitPage(commitRow.dataset.gitCommit || "");
  });

  function openChangeFile(path) {
    if (!path) return;
    requestPage(`file:${path}`, {
      title: path.split("/").pop() || path,
      icon: "file",
      mount: node => mountFilePage(node, { path, invoke })
    });
  }

  changesHost.addEventListener("click", event => {
    const row = event.target?.closest?.("[data-change-path]");
    if (!row) return;
    openChangeFile(row.dataset.changePath || "");
  });

  let workspaceID = "";

  function update(model) {
    const id = String(model?.snapshot?.current_workspace?.id || "");
    if (!id) return;
    if (!workspaceID) {
      workspaceID = id;
      return;
    }
    if (id === workspaceID) return;
    workspaceID = id;
    selectedRepo = "";
    repos = [];
    logView = null;
    changesView = null;
    refresh.setRoot("workspace-reset");
    void loadRepos();
  }

  function destroy() {
    destroyed = true;
    host.innerHTML = "";
  }

  void loadRepos();
  return { update, destroy };
}
