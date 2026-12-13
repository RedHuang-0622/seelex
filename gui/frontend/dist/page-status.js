// page-status.js — 右栏「状态」页 + 「会话详情」子页。
//
// 生态位：right-pages.js 的唯一注册表按页面 id 找到本模块的 mount，把页面内容区
// （一个空 section）交给它；起始引导的「本项目主会话」通过 mountSessionPage 打开
// `session:<id>` 详情子页（与主代理对话同构的只读呈现）。
//
// 边界：
//   · 页面不持有页面清单、不做路由判定，也不引用 app.js；跨页面打开只有
//     right-pages.js 的 requestPage 一个口。
//   · 数据只有一份：model = { snapshot }（protocol.Snapshot 形状），每次 app.js
//     渲染经 setModel 推进来；页面不订阅主事件流、不建第二份快照、不轮询。
//   · 快照里没有的读数只取 docs/gui/api/frontend-ports.md §3.1 已登记端口：
//     SnapshotOf（非当前会话的详情）。端口名不新增。
//   · 复用既有渲染件：context-usage-bar.js（上下文占比与样式 CONTEXT_USAGE_CSS）、
//     components.js（icon）、session-status.js（状态词与色点）。会话详情的骨架、
//     轮分组、分页、输入区与气泡渲染统一交给 conversation-surface.js（F2 唯一实现），
//     本文件只做数据来源与展示词表适配，不复制对话渲染。
//   · 项目标识只显示 workspace.name，绝不读取项目根路径（名称与地址都不在状态页）。
//   · import 期不访问 window / document；DOM 只在 mount 之后通过宿主文档创建，
//     因此 `node --test` 可以直接 import 本模块。
//   · 动效不在本页另写：入场由 right-pages.js 统一走 animateSpring，本页只切换类与
//     文本。reduced-motion 判据也不在这里（只认 motion.js）。

import { invokeBridge } from "./bridge-api.js";
import { icon } from "./components.js";
import { createConversationSurface, DEFAULT_SURFACE_SKIN } from "./conversation-surface.js";
import { CONTEXT_USAGE_CSS, computeContextUsageMetrics, renderContextUsageBar } from "./context-usage-bar.js";
import { liveStatusFacts, sessionToneLabel } from "./session-status.js";
import { agentTreeSourceOf, countAgentTreeSessions } from "./agent-tree-source.js";

export const NO_PROJECT_LABEL = "未选择项目";

// STATUS_PAGE_CSS 只作用于本页根节点（.right-page-status）。styles.css 是 God 文件、
// 本批次不得触碰，因此页面自己的网格 / 卡片排布随模块走；颜色与圆角全部使用全局
// token，不复制主题判据，也不写任何过渡（动效唯一实现仍在 spring-motion.js）。
const STATUS_PAGE_CSS = `
.right-page-status { display: flex; flex-direction: column; flex: 1; box-sizing: border-box; width: 100%; min-width: 0; max-width: 100%; min-height: 0; overflow-x: hidden; }
.right-page-status *, .right-page-status *::before, .right-page-status *::after { box-sizing: border-box; }
.status-head { display: flex; align-items: center; gap: 12px; width: 100%; min-width: 0; max-width: 100%; padding: 16px 18px 12px; border-bottom: 1px solid var(--border); }
.status-head-title { font-size: 18px; font-weight: 600; color: var(--text); min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.status-head-count { flex: none; color: var(--muted); font-size: 12px; font-variant-numeric: tabular-nums; white-space: nowrap; }
.status-body { display: grid; grid-template-columns: minmax(0, 1fr); flex: 1; width: 100%; min-width: 0; max-width: 100%; min-height: 0; gap: 12px; padding: 16px 18px 24px; align-content: start; overflow-x: hidden; overflow-y: auto; }
.status-metrics { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); width: 100%; min-width: 0; max-width: 100%; gap: 10px; }
.status-stat { display: flex; flex-direction: column; gap: 2px; min-width: 0; max-width: 100%; padding: 12px; border: 1px solid var(--border); border-radius: var(--r-md); background: var(--surface); overflow: hidden; }
.status-stat b { font-size: 24px; font-weight: 600; color: var(--text); font-variant-numeric: tabular-nums; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.status-stat span { color: var(--muted); font-size: 12px; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.status-card { display: grid; grid-template-columns: minmax(0, 1fr); gap: 10px; width: 100%; min-width: 0; max-width: 100%; padding: 14px; border: 1px solid var(--border); border-radius: var(--r-lg); background: var(--surface); overflow-x: hidden; }
.status-card-title { display: flex; align-items: center; gap: 8px; min-width: 0; max-width: 100%; margin: 0; font-size: 14px; font-weight: 600; color: var(--text); }
.status-card-title > span:not(.status-card-badge) { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.status-card-badge { flex: none; margin-left: auto; color: var(--muted); font-size: 12px; font-weight: 400; font-variant-numeric: tabular-nums; white-space: nowrap; }
.status-note { color: var(--muted); font-size: 12px; min-width: 0; overflow-wrap: anywhere; }
.status-context-usage { width: 100%; min-width: 0; max-width: 100%; overflow-x: hidden; }
.status-context-usage .context-usage-view,
.status-context-usage .context-usage-barwrap,
.status-context-usage .context-usage-bar { width: 100%; min-width: 0; max-width: 100%; }
.status-context-usage .context-usage-head,
.status-context-usage .context-usage-lines { min-width: 0; max-width: 100%; overflow-wrap: anywhere; }
.status-context-usage .context-usage-legend { width: 100%; max-width: 100%; table-layout: fixed; }
.status-context-usage .context-usage-legend th,
.status-context-usage .context-usage-legend td { overflow-wrap: anywhere; word-break: break-word; }
.status-account-row { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; width: 100%; min-width: 0; max-width: 100%; color: var(--text); font-size: 12px; }
.status-account-name { font-weight: 600; min-width: 0; overflow-wrap: anywhere; }
.status-account-meta { color: var(--muted); min-width: 0; overflow-wrap: anywhere; }
.status-account-tag { flex: none; margin-left: auto; padding: 1px 8px; border-radius: var(--r-pill); background: var(--surface-2); color: var(--muted); font-size: 11px; white-space: nowrap; }
.status-kv { display: grid; grid-template-columns: 96px minmax(0, 1fr); gap: 4px 12px; margin: 0; font-size: 12px; min-width: 0; max-width: 100%; }
.status-kv dt { color: var(--muted); min-width: 0; }
.status-kv dd { margin: 0; color: var(--text); font-variant-numeric: tabular-nums; min-width: 0; overflow-wrap: anywhere; }
`;

// CHAT_CSS 只作用于会话详情页根节点（.status-chat）。对话内容本身复用主对话的
// `.message` / `.tool-run` 结构（renderConversationModel）；这里只补「气泡 + 右对齐
// 强调色 + 每条时间 + 页尾状态行 + 自己的输入框」这层页面外壳。
const CHAT_CSS = `
.status-chat { display: flex; flex-direction: column; flex: 1; min-height: 0; }
.status-chat-head { display: flex; align-items: center; gap: 12px; padding: 14px 18px 10px; border-bottom: 1px solid var(--border); }
.status-chat-title { font-size: 16px; font-weight: 600; color: var(--text); }
.status-chat-pill { flex: none; padding: 1px 8px; border-radius: var(--r-pill); background: var(--surface-2); color: var(--muted); font-size: 11px; }
.status-chat-turns { flex: 1; min-height: 0; display: flex; flex-direction: column; gap: 10px; padding: 16px 18px; overflow: auto; }
.status-chat-turn { display: flex; flex-direction: column; gap: 4px; max-width: 92%; }
.status-chat-turn.is-user { align-self: flex-end; align-items: flex-end; }
.status-chat-message { width: 100%; }
.status-chat-turn .message { padding: 8px 12px; border-radius: var(--r-lg); background: var(--surface-2); }
.status-chat-turn .message::before { display: none; }
.status-chat-turn.is-user .message { background: var(--accent); color: var(--surface); }
.status-chat-turn.is-user .message .message-body,
.status-chat-turn.is-user .message .message-head,
.status-chat-turn.is-user .message .message-head strong { color: inherit; }
.status-chat-turn.is-user .message .message-user-cluster .message-body { background: transparent; padding: 0; }
.status-chat-time { color: var(--muted); font-size: 11px; font-variant-numeric: tabular-nums; }
.status-chat-statusline { display: flex; align-items: center; gap: 12px; padding-top: 6px; color: var(--muted); font-size: 12px; font-variant-numeric: tabular-nums; }
.status-chat-empty, .status-chat-error { padding: 12px; color: var(--muted); font-size: 12px; }
.status-chat-composer { display: grid; gap: 8px; margin: 0 18px 18px; padding: 10px 12px; border: 1px solid var(--border); border-radius: var(--r-lg); background: var(--surface); }
.status-chat-input { width: 100%; min-height: 56px; resize: vertical; border: 0; outline: 0; background: transparent; color: var(--text); font: inherit; }
.status-chat-bar { display: flex; align-items: center; gap: 8px; }
.status-chat-icon, .status-chat-send { display: grid; place-items: center; width: 28px; height: 28px; padding: 0; border: 0; border-radius: var(--r-pill); background: var(--surface-2); color: var(--text); cursor: pointer; }
.status-chat-send { background: var(--accent); color: var(--surface); }
.status-chat-send:disabled { opacity: .55; cursor: default; }
.status-chat-project-chip { display: inline-flex; align-items: center; gap: 6px; height: 28px; padding: 0 10px; border-radius: var(--r-pill); background: var(--surface-2); color: var(--text); font-size: 12px; }
`;

function resolveDocument(host) {
  const doc = host?.ownerDocument || (typeof document !== "undefined" ? document : null);
  return doc && typeof doc.createElement === "function" ? doc : null;
}

function resolveInvoke(ports) {
  return typeof ports?.invoke === "function" ? ports.invoke : invokeBridge;
}

function node(doc, tag, className = "", text = null) {
  const element = doc.createElement(tag);
  if (className) element.className = className;
  if (text !== null && text !== undefined) element.textContent = String(text);
  return element;
}

function styleNode(doc, css) {
  const style = doc.createElement("style");
  style.textContent = css;
  return style;
}

function runtimeOf(snapshot) {
  return snapshot && typeof snapshot.runtime === "object" && snapshot.runtime ? snapshot.runtime : {};
}

function sessionList(snapshot) {
  return Array.isArray(snapshot?.sessions) ? snapshot.sessions.filter(Boolean) : [];
}

function findSession(snapshot, sessionID) {
  const id = String(sessionID ?? "");
  return sessionList(snapshot).find(session => String(session.id ?? "") === id) || null;
}

function queuedCountOfChat(chat) {
  const value = Math.trunc(Number(chat?.queued_count ?? 0));
  return Number.isFinite(value) && value > 0 ? value : 0;
}

// cacheHitValue 直接读 ContextUsageView 的 cache_hit_ratio（provider 口径）。
// 不做「用 cached/actual 估算」的兜底：估算口径的唯一实现留在 context-usage-bar.js，
// 本页再写一份就会和上下文卡显示的数字漂移；读不到就写 "—"。
function cacheHitValue(snapshot) {
  const usage = runtimeOf(snapshot).context_usage;
  const ratio = Number(usage?.cache_hit_ratio);
  if (!Number.isFinite(ratio) || ratio <= 0) return "—";
  return `${Math.round(Math.min(1, ratio) * 100)}%`;
}

function contextShareValue(snapshot) {
  const metrics = computeContextUsageMetrics(runtimeOf(snapshot).context_usage);
  return metrics ? `${Math.round(metrics.usedShare * 100)}%` : "—";
}

function formatTokens(value) {
  const tokens = Math.max(0, Number(value) || 0);
  return tokens.toLocaleString("en-US");
}

// workspaceNameFor 只解析展示名：先按 session_workspaces 找绑定项目，当前会话再退化到
// current_workspace。名称与地址都不在本页——详情 chip 也只要 name。
function workspaceNameFor(snapshot, sessionID) {
  if (!snapshot) return NO_PROJECT_LABEL;
  const workspaceID = snapshot.session_workspaces
    ? snapshot.session_workspaces[String(sessionID ?? "")]
    : "";
  const workspaces = Array.isArray(snapshot.workspaces) ? snapshot.workspaces : [];
  const bound = workspaceID ? workspaces.find(workspace => workspace && String(workspace.id) === String(workspaceID)) : null;
  if (bound && bound.name) return String(bound.name);
  const isCurrent = String(snapshot.session?.id ?? "") === String(sessionID ?? "");
  const current = snapshot.current_workspace;
  if (isCurrent && current && current.name) return String(current.name);
  return NO_PROJECT_LABEL;
}

function statusSignature(snapshot) {
  const runtime = runtimeOf(snapshot);
  return JSON.stringify([
    snapshot?.revision ?? "",
    sessionList(snapshot).length,
    queuedCountOfChat(snapshot?.chat),
    countAgentTreeSessions(agentTreeSourceOf(snapshot)),
    runtime.context_usage?.updated_at || "",
    runtime.context_usage?.cache_hit_ratio ?? "",
    runtime.context_compaction_stats?.samples ?? "",
    Array.isArray(runtime.accounts) ? runtime.accounts.length : 0,
    runtime.account || ""
  ]);
}

function createStatusShell(doc) {
  const root = node(doc, "div", "right-page-status");
  const head = node(doc, "header", "status-head");
  const title = node(doc, "span", "status-head-title", "状态");
  const grow = node(doc, "span", "grow");
  const count = node(doc, "span", "status-head-count", "0 会话");
  head.append(title, grow, count);
  const body = node(doc, "div", "status-body");
  root.append(styleNode(doc, STATUS_PAGE_CSS), styleNode(doc, CONTEXT_USAGE_CSS), head, body);
  return { root, count, body };
}

function card(doc, iconName, title, badgeText) {
  const section = node(doc, "section", "status-card");
  const head = node(doc, "h3", "status-card-title");
  head.innerHTML = icon(iconName, 14);
  head.append(node(doc, "span", "", title));
  if (badgeText !== undefined && badgeText !== null) {
    head.append(node(doc, "span", "status-card-badge", badgeText));
  }
  section.append(head);
  return section;
}

function buildMetrics(doc, snapshot) {
  const grid = node(doc, "div", "status-metrics");
  const tiles = [
    { value: cacheHitValue(snapshot), label: "缓存命中", title: "provider cache_hit_ratio；读不到显示 —（不做前端估算）" },
    { value: contextShareValue(snapshot), label: "上下文", title: "已注入分段占上下文窗口的比例" },
    { value: String(countAgentTreeSessions(agentTreeSourceOf(snapshot))), label: "子代理", title: "代理树里的下级会话数（hub execution.subagent_list）" },
    { value: String(queuedCountOfChat(snapshot?.chat)), label: "排队", title: "chat.queued_count（后端权威）" }
  ];
  for (const tile of tiles) {
    const stat = node(doc, "div", "status-stat");
    stat.title = tile.title;
    stat.append(node(doc, "b", "", tile.value), node(doc, "span", "", tile.label));
    grid.append(stat);
  }
  return grid;
}

function buildContextCard(doc, snapshot) {
  const runtime = runtimeOf(snapshot);
  const section = card(doc, "layer", "上下文用量");
  const host = node(doc, "div", "status-context-usage muted");
  const html = renderContextUsageBar(runtime.context_usage, runtime.context_compaction_stats);
  host.innerHTML = html || '<span class="status-note">未装配上下文用量读数</span>';
  section.append(host);
  return section;
}

function buildAccountsCard(doc, snapshot) {
  const runtime = runtimeOf(snapshot);
  const accounts = Array.isArray(runtime.accounts) ? runtime.accounts.filter(Boolean) : [];
  const section = card(doc, "user", "账号", String(accounts.length));
  if (!accounts.length) {
    section.append(node(doc, "div", "status-note", "未装配账号列表"));
    return section;
  }
  for (const account of accounts) {
    const row = node(doc, "div", "status-account-row");
    const meta = [account.provider, account.model].filter(Boolean).join(" · ");
    row.append(
      node(doc, "span", "status-account-name", String(account.name || "—")),
      node(doc, "span", "status-account-meta", meta || "—")
    );
    if (runtime.account && String(runtime.account) === String(account.name)) {
      row.append(node(doc, "span", "status-account-tag", "当前"));
    }
    section.append(row);
  }
  return section;
}

// STATUS_SURFACE_SKIN 把会话面工厂的中性骨架映射回「状态」页既有词表：
// 抬头 pill、逐条时间的右对齐气泡、页尾状态行、只读预览输入框。工厂代码不认识
// 这些类名，差异只在本装配表（AGENTS §8.5）。
const STATUS_SURFACE_SKIN = {
  ...DEFAULT_SURFACE_SKIN,
  root: { tag: "div", className: "status-chat", dataset: "" },
  headClass: "status-chat-head",
  titleBoxClass: "",
  titleTag: "span",
  titleClass: "status-chat-title",
  kind: null,
  windowClass: "",
  headGrow: true,
  chipsClass: "",
  statusLine: { className: "status-chat-statusline", dataset: "", placement: "stream-end" },
  streamClass: "status-chat-turns",
  streamAriaLive: "",
  turnTag: "div",
  turnClass: "status-chat-turn",
  turnDataset: "",
  clockClass: "status-chat-time",
  clockBeforeBody: false,
  bodyClass: "status-chat-message",
  emptyClass: "status-chat-empty",
  errorClass: "status-chat-error",
  pager: null,
  formClass: "status-chat-composer",
  inputClass: "status-chat-input",
  barClass: "status-chat-bar",
  barGrow: true,
  attach: { className: "status-chat-icon", icon: "plus", size: 14, title: "附件", label: "附件" },
  chip: { className: "status-chat-project-chip", icon: "folder", iconSize: 13, labelClass: "status-chat-project-name" },
  send: {
    className: "status-chat-send",
    label: "",
    icon: "send",
    iconSize: 14,
    disabled: true,
    title: "只读预览：发送键由会话页接线",
    ariaLabel: "发送（只读预览）"
  }
};

// mountSessionDetail 是详情子页的**薄适配**：快照来源（当前会话直接取
// model.snapshot，其它会话用 §3.1 的 SnapshotOf 读一次）与记录映射留在本页，
// 骨架/轮分组/分页/输入/状态行/销毁统一交给 conversation-surface.js。
// 不订阅事件流、不轮询、不建第二份快照。
function mountSessionDetail(host, sessionID, ports, getModel) {
  const doc = resolveDocument(host);
  const invoke = resolveInvoke(ports);
  if (!doc) return { update() {}, destroy() {} };
  let source = null;
  let fetchError = "";
  let sourceLoaded = false;

  const processSnapshot = () => getModel?.()?.snapshot || null;
  const info = () => findSession(processSnapshot(), sessionID);
  const currentSession = () => source?.session || null;
  const conversation = () => (Array.isArray(source?.conversation) ? source.conversation : []);
  const chat = () => source?.chat || {};
  const name = () => {
    const session = info() || currentSession();
    return String((session && session.name) || sessionID);
  };
  const project = () => workspaceNameFor(processSnapshot(), sessionID);

  const initial = processSnapshot();
  if (initial?.session && String(initial.session.id ?? "") === String(sessionID)) {
    source = initial;
    sourceLoaded = true;
  }

  const surface = createConversationSurface({
    doc,
    host,
    skin: STATUS_SURFACE_SKIN,
    source: {
      paged: false,
      totalTurns: () => 1,
      // 状态页把整段会话作为单组记录交给工厂：renderConversationModel 仍对整个
      // 会话分组一次（tool-run 归并与邻接圆角不变），工厂再按渲染行分条。
      recordsForPage: () => conversation(),
      rowPerItem: true,
      renderOptions: () => ({
        chat: chat(),
        phase: chat().running === true ? "receiving" : "idle"
      }),
      title: name,
      projectName: project,
      statusLine: () => [
        { text: sessionToneLabel(liveStatusFacts({ chat: chat() })) },
        { text: "", grow: true },
        { text: `${conversation().length} 条` },
        { text: `${queuedCountOfChat(chat())} 排队` }
      ],
      chips: () => {
        const session = currentSession();
        return [{
          text: sessionToneLabel(info() || { status: (session && session.status) || "idle" }),
          className: "status-chat-pill"
        }];
      },
      loading: () => !sourceLoaded && fetchError === "",
      loadingText: "正在读取会话记录…",
      error: () => (fetchError ? `会话快照不可用：${fetchError}` : ""),
      emptyText: "还没有对话内容",
      signature: () => JSON.stringify([
        source?.revision ?? "",
        conversation().length,
        conversation().length ? String(conversation()[conversation().length - 1]?.id ?? "") : "",
        chat().running === true ? 1 : 0,
        queuedCountOfChat(chat()),
        name(),
        project(),
        fetchError
      ])
    },
    input: {
      enabled: true,
      onSubmit: null,
      readOnly: true,
      sendDisabled: true,
      placeholder: () => `给 ${name()} 发消息`,
      ariaLabel: () => `给 ${name()} 发消息`
    }
  });
  // 页面自己的布局 CSS 仍随模块走（styles.css 不在本批次范围内）；工厂只负责结构。
  host.appendChild(styleNode(doc, CHAT_CSS));

  function update(model) {
    const snapshot = model?.snapshot || null;
    if (snapshot?.session && String(snapshot.session.id ?? "") === String(sessionID)) {
      source = snapshot;
      sourceLoaded = true;
      surface.update(model);
    }
  }

  function destroy() {
    surface.destroy();
  }

  if (!sourceLoaded) {
    invoke("SnapshotOf", sessionID)
      .then(snapshot => {
        if (snapshot) {
          source = snapshot;
          fetchError = "";
        } else {
          fetchError = "SnapshotOf 返回空快照";
        }
        sourceLoaded = true;
        surface.update(null);
      })
      .catch(error => {
        fetchError = String(error?.message || error || "读取失败");
        sourceLoaded = true;
        surface.update(null);
      });
  }

  return { update, destroy };
}

// mountSessionPage 把会话详情包成**页面壳**（起始引导的「本项目主会话」入口用）。
// 内部唯一实现仍是上面的 mountSessionDetail：本函数不建 DOM、不渲染、不读端口，
// 只把控制器经 setModel 推进来的同一份 model 转给详情，并在 destroy 时释放详情
// （清空节点、停止后续 update），避免出现第二份对话渲染或第二份快照。
// options.projectName 由引导按 current_workspace.name 传入，是入口的展示契约；
// 详情 chip 的显示名仍取自同一份快照（workspaceNameFor），不在这里另存项目状态。
export function mountSessionPage(host, options = {}) {
  const sessionID = String(options.sessionID ?? "");
  let currentModel = options.model || null;
  let destroyed = false;
  const detail = mountSessionDetail(host, sessionID, { invoke: options.invoke }, () => currentModel);

  function update(next) {
    if (destroyed) return;
    currentModel = next || null;
    detail.update(currentModel);
  }

  function destroy() {
    if (destroyed) return;
    destroyed = true;
    currentModel = null;
    detail.destroy();
  }

  return { update, destroy };
}

export function mount(host) {
  const doc = resolveDocument(host);
  if (!doc) return { update() {}, destroy() {} };
  let destroyed = false;
  let snapshot = null;
  let lastSignature = "";

  const shell = createStatusShell(doc);
  host.replaceChildren(shell.root);

  function render() {
    if (destroyed) return;
    const signature = statusSignature(snapshot);
    if (signature === lastSignature) return;
    lastSignature = signature;
    const sessions = sessionList(snapshot);
    shell.count.textContent = `${sessions.length} 会话`;
    shell.body.replaceChildren();
    shell.body.append(buildMetrics(doc, snapshot));
    shell.body.append(buildContextCard(doc, snapshot));
    shell.body.append(buildAccountsCard(doc, snapshot));
  }

  // update 只接收 app.js 推进来的同一份快照，不做轮询。
  function update(next) {
    snapshot = next?.snapshot || null;
    render();
  }

  function destroy() {
    destroyed = true;
  }

  render();
  return { update, destroy };
}
