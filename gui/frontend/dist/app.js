import { escapeHtml, hydrateIcons, icon } from "./components.js";
import {
  agentTreeSignature,
  buildAgentTree,
  findAgentNode,
  flattenAgentTree,
  renderAgentBreadcrumbHTML,
  renderAgentTreeHTML
} from "./agent-tree.js";
import { buildSubagentGraphDSL, GRAPH_ZOOM_MIN } from "./subagent-graph.js";
import { buildDotTopologyGraph, dotTopologyChannelDetailText, dotTopologyNodeAction, layoutDotTopologyGraph, mountDotTopologyGraphCanvas } from "./dot-topology-graph.js";
import { agentTreeSourceOf, findAgentTreeSourceNode } from "./agent-tree-source.js";
import { SUBAGENT_OPEN_SESSION_EVENT } from "./page-subagent.js";
import {
  createRightPages,
  pageIdForShortcut,
  requestPage,
  resolvePage as resolveRightPage
} from "./right-pages.js";
import { createEditQueue, createEditQueueItem, editQueueCommitItems, editQueueDropTarget } from "./edit-queue.js";
import { bridgeAPI, invokeBridge } from "./bridge-api.js";
import { createUIViewLRU } from "./ui-view-lru.js";
import { renderPluginDocView, renderPluginSkillRows } from "./plugin-doc-view.js";
// 技能页 / 内置浏览器页：页面模块只负责挂载，打开路由与对话链接判据都只在本文件。
import {
  decorateSkillChips,
  mount as mountSkillPage,
  parseSkillRef,
  skillPageId,
  skillPageTitle
} from "./page-skill.js";
import { mount as mountWebPage, webPageId, webPageTitle } from "./page-web.js";
import { FILE_DRAG_MIME, dropPaths, dropPlan, fileDragPayload } from "./file-drop.js";
import {
  COMPOSER_VIRTUAL_FILE_SUMMARY,
  DROP_URI_LIST_SUMMARY,
  SUPPORTED_ATTACHMENT_SUMMARY,
  ATTACHMENT_ACCEPT,
  attachmentAdd,
  attachmentChipHTML,
  attachmentName,
  attachmentReject,
  attachmentRemove,
  attachmentResolve,
  attachmentStripHTML,
  attachmentThumbUrl,
  composerDropDiagnostic,
  composerDropFallback,
  composerPathFailureMessage,
  composerPendingChipHTML,
  composerPendingStripHTML,
  createComposerDropLedger,
  documentAdd,
  documentChipHTML,
  documentFileKey,
  documentIsDuplicate,
  documentMime,
  documentName,
  documentReject,
  documentRemove,
  documentSizeNotice,
  documentStripHTML
} from "./composer-attachments.js";
import {
  FILE_REF_CANDIDATE_LIMIT,
  FILE_REF_TRIGGER,
  applyFileReference,
  fileReferenceCandidates,
  fileReferenceIndex,
  fileReferenceQuery,
  fileReferenceStripHTML,
  removeFileReference
} from "./file-reference.js";
import { KEYMAP_ACTIONS, escDismissChain, mentionTriggerFor, routeShortcut } from "./mode-keymap.js";
import { MODE_AGENT, MODE_DOTS, applyModeShell, renderWorkerJumpBreadcrumb } from "./dot-chat-shell.js";
import {
  applyOptimizerResult,
  applyOptimizerStreamDelta,
  cancelOptimizerCard,
  confirmOptimizerCard,
  createOptimizerCardState,
  renderPromptOptimizerCard
} from "./prompt-optimizer-card.js";
import { createChatView } from "./chat-view.js";
import { computeMessageWindow, createGUIClient } from "./client-state.js";
import { registerMessageImageLoader } from "./message-images.js";
import { clearSubmittedText, composerSubmitPlan, composerViewSwitch, createComposerActivityReporter, isComposingEnter, shouldRestoreDraft } from "./composer-input.js";
import { createConversationView, incrementalHistoryLimit } from "./conversation-view.js";
import { inputIndexSignature as inputIndexSignatureOf } from "./conversation-wheel.js";
import { branchOriginModel } from "./branch-origin.js";
import { createEmbedActionGate, resolveEmbedAction } from "./embed-bridge.js";
import { createEmbedThemeRelay } from "./embed-theme.js";
import { INTERACTIVE_MODE_STORAGE_KEY, parseInteractiveMode } from "./html-embed.js";
import { createTrajectoryView } from "./trajectory-view.js";
import { buildTrajectory } from "./trajectory.js";
import { createComposerKnobs, REASONING_EFFORT_LEVELS, REASONING_EFFORT_LABELS } from "./composer-knobs.js";
// 权限 v2 四模式的纯计算口径（顺序 / 当前态 / 目录标签 / 开关适用性）。
import { currentProfile, desktopToggleAppliesTo, isValidProfile, netToggleAppliesTo, netToggleHint, profileHint, profileOptions, profileOrder } from "./permission-profile.js";
import { conversationRenderSignature } from "./conversation-view.js";
import {
  accountsRenderSignature,
  interactionRenderSignature,
  pluginSkillsRenderSignature,
  pluginsRenderSignature,
  rightOverviewRender,
  runtimeRenderSignature,
  sessionsRenderSignature
} from "./panel-signatures.js";
import { gateCardHtml, gateCardTitle, interactionNoticeHtml } from "./interaction-card.js";
import { setToolPermissionGroups } from "./tool-permission-icon.js";
import {
  planToDSL, renderNodeDetail, setNodeDetailConversation, bindNodeDetailTabs, subagentTreeNodeToDSL, workItemToDetailNode
} from "./plan-dsl.js";
// H1 证据面：只读 unified diff 通道的**唯一**渲染实现（审批卡与 review chip 共用）。
import { diffSummaryText, diffTargetsFromInteraction, normalizeDiffResult, renderDiffHTML } from "./diff-view.js";
import { createFilePreviewController } from "./file-preview.js";
// 资源页树点击 → 既有文件详情抽屉的唯一事件通道（事件名只有 page-files.js 一份）。
import { OPEN_FILE_PREVIEW_EVENT } from "./page-files.js";
// 工作台页下钻 → 既有详情子页的唯一事件通道（事件名只有 page-workbench.js 一份）。
import { WORKBENCH_DETAIL_EVENT } from "./page-workbench.js";
// Git 页的 WorkspaceChanges 读数 → 概览「变更」与文件详情 chip 的 Δ 入口的
// 唯一数据通道（事件名只有 page-git.js 一份；app.js 不是第二个拉取方）。
import { WORKSPACE_CHANGES_EVENT } from "./page-git.js";
import { decideReviewApply, reviewRequestEntries } from "./review-request.js";
// 压缩：前端只保留"压缩门禁进度"的瞬态徽标；压缩栈组件与帧正文读取能力已下线
// （压缩帧的检索由后端按栈/ref 负责）。
import { mergeCompactionProgress } from "./compaction-format.js";
import { contextCacheStatus } from "./context-cache.js";
import { renderGoalDetail } from "./goal-board-view.js";
import { createRuntimeEventBinder } from "./runtime-events.js";
import { buildScheduledTaskSpec, renderScheduledTasks, scheduledTaskFormFields } from "./scheduled-tasks-view.js";
import { buildDotBindSpec, buildDotCreateSpec, renderContactsGroupList, renderDotContactContextMenu, renderDots, renderDotBoard, renderDotChatContextMenu, renderDotChatCreateForm, renderDotChatHeader, renderDotCreateStage, renderDotDispatchList, renderDotMemoryPanel, renderDotOpsPanel, renderDotPointers, renderDotRouteRow, renderDotTaskStrip, renderDotWindowList, renderDotWorkerPointers, renderDotWorkspacePickerList, groupDispatchesByChat } from "./dot-view.js";
import { renderAvatar } from "./identicon.js";
import { mergeRoleCatalog, renderRoleList, renderRoleManagementPane } from "./roles-view.js";
import { setAgentProfiles } from "./agent-profile-labels.js";
import { compactionStatusBadge, loadTelemetryConfig, saveTelemetryConfig, syncTelemetryConfigToHost } from "./telemetry-panel.js";
import { RIGHT_OVERVIEW_CSS } from "./right-overview.js";
import { renderRoleSessionDetail, roleDisplayName } from "./role-session-view.js";
// 提交侧的装配（按会话插件）规整：**只 trim + 丢空项，不去重**（重复由后端显式拒绝）。
import { escapePluginSourceText, pluginSourceBadge } from "./plugin-source.js";
import { createThemeController, loadThemeManifest } from "./theme.js";
import { subscribeIconPreferences } from "./icon-registry.js";
import { createIconSettingsController } from "./icon-settings.js";
import { createWallpaperController } from "./wallpaper.js";
import { resolveWindowTreatment, WINDOW_TREATMENT_OPAQUE } from "./window-treatment.js";
import { bindTitlebarDoubleClick, createWindowControls } from "./window-controls.js";
import { normalizeReleaseWindow, releaseWindowLabel, releaseWindowOptions } from "./release-window.js";
import { createSettingsViewController, SETTINGS_PAGES } from "./settings-view.js";
// 角色卡下账户的增删改查与查余额：判据是纯函数，DOM 与 invoke 接线在本文件。
import { accountDraftFromForm } from "./account-admin.js";
import {
  bindHorizontalDragDelegate,
  bindHorizontalWheelDelegate,
  bindScrollShadows,
  MOTION_EXIT_MS,
  MOTION_FEEDBACK_MS,
  prefersReducedMotion,
  rollNumber,
  syncAllScrollShadows,
  viewVisibilityIntent
} from "./motion.js";
import { createStreamCadence } from "./stream-cadence.js";
import { SPRING_PRESETS, animateSpring, springEasing } from "./spring-motion.js";
import { flashResizePill, hideResizePill, showResizePill } from "./resize-pill.js";
import {
  compareSessionRows,
  duplicateSuffix,
  formatRelativeSessionTime,
  rememberSessionFacts,
  sessionDisplayTitle,
  sessionTitleFromMemory,
  titleSuffix,
  readTitleTails,
  writeTitleTails,
  sessionTitleFromMessages
} from "./sidebar.js";
// 会话列表的客户端过滤：hub 的 session.list 保留下级会话行，GUI 自己剔除
// （判据唯一在 session-list-filter.js；sidebar 渲染入口只调用一次）。
import { hasWorkspaceGroupingFacts, isChildSessionRow, sessionListRows } from "./session-list-filter.js";
// 「应用自动提交的作业完成通知」判据（唯一一份）：目标文本等呈现面按它跳过。
import { isAsyncCompletionNotice } from "./async-notice.js";
// 节点详情弹窗的行兜底：与工作台页同一份行投影（work-table.js），不另写过滤。
import { workTableView } from "./work-table.js";
// 会话状态点：颜色与精确词的**唯一判据**在 session-status.js，渲染层只调用；
// 全局状态表（目录行 → L1 → 串行落表）也归它。
// 设计事实源：docs/2026-12-10-session-status-indicator/plan.md。
import { SESSION_CHIP_STATUSES, createSessionStatusTable, liveStatusFacts, renderSessionDot } from "./session-status.js";
import { createPerfHooks } from "./perf-hooks.js";
import {
  createLiveDiag,
  isLiveDiagProbeBuild,
  LIVE_DIAG_PROBE_STORAGE_KEY,
  liveDiagProbeVisible,
} from "./live-diag.js";
import { createTerminalPanel } from "./terminal-panel.js";
import {
  agentConversationKey,
  agentConversationTargetFromForm,
  mountAgentConversationPanel,
  normalizeAgentConversationRef,
  refreshAgentConversationPanel,
  renderAgentConversationPanel
} from "./agent-conversation-view.js";
import { mountComposerTemplate } from "./composer-shell.js";
import { createComposerMetrics } from "./composer-metrics.js";
import { fileToBase64 } from "./composer-encoding.js";
import { openImageViewer } from "./image-viewer.js";

// 主输入框与子代理输入框共用 index.html 里的唯一模板。必须在下面的 elements
// 登记前挂载，主会话才能继续按既有 id 读取同一批控件。
mountComposerTemplate(document.getElementById("composer"));

// composerMetrics 是输入框高度与 --composer-h 的唯一实现（composer-metrics.js）。
// resizePrompt 与 syncComposerMetrics 都只是它的薄包装：判据（何时重置、何时写）
// 只在一处，调用点保持原样。
const composerMetrics = createComposerMetrics({ prompt: document.getElementById("prompt"), composer: document.getElementById("composer") });

const state = {
  info: null,
  mainSubmissionInFlight: false,
  commandTrigger: "/",
  commandSuggestions: [],
  commandSelected: 0,
  inlineSuggestions: [],
  inlineSelected: 0,
  inlineRequest: 0,
  // inlineTrigger = 当前候选列表属于哪个触发字符（`/` `#` `$` 或 `@`）。它不能从
  // "输入首字符"现推：`@` 是**光标处**的标记，可以出现在一句话中间（见
  // updateInlineSuggestions），于是上下键重画与 Tab 接受都必须按这个记录走。
  inlineTrigger: "",
  // 文件引用选择器（`+` 加号）的候选与选中项：候选来自已加载的工作区树索引。
  filePickerItems: [],
  filePickerSelected: 0,
  resumingSessionID: "",
  openSessionMenu: "",
  // 会话页模式：对话 / 轨迹是同一个会话页的页内分段，不是两个视图。
  conversationMode: "chat",
  trajectoryFilter: "all",
  // 账户是 provider → model 两级：这是"当前停在哪个供应商"的纯 UI 状态。
  // 插件页面**只看不切**：这是「停在哪一个插件上浏览它的 Skill」的纯视图状态，
  // 与 runtime.plugin（进程级激活态，只有 `#` 命令/定时任务会改）是两条独立事实。
  selectedPlugin: ""
};

// ── 面板 DOM 写入的唯一幂等出口（D1，2026-12-10 W3）──────────────────────────
// 背景：提交一条消息后 render() 无条件把侧栏 / 项目状态 / 插件 / 账户 / 右栏
// 概览 / 审批卡全部 innerHTML 重写一遍。内容没变也重写 = 重建所有行节点、丢焦点
// 与滚动位置、重播入场动画（用户口径："发一条消息整页闪一下"）。
//
// 判据（唯一实现）：每个面板先在 panel-signatures.js 里算出**输入签名**（它这一屏
// 实际显示的字段），签名与上一次相同 → 一格 DOM 都不动。签名不变时连 HTML 构造
// 都不需要（sessionsRenderSignature 一类函数只做字段拼串，比重建 DOM 便宜两个
// 数量级）。签名变了才构造 HTML，写入前再比一次现有 innerHTML（chat-view.js
// 既有惯例）：签名漏字段时宁可多写一次，也不漏画。
//
// `html` 省略时等于把签名串本身当内容（右栏概览这类"输入面 = 整份快照投影"
// 的组合子面，其纯渲染件输出串就是完整展示事实，见 panel-signatures.js）。
const panelRenderSignatures = new WeakMap();

function writePanelHTML(host, signature, html = signature) {
  if (!host) return false;
  const previous = panelRenderSignatures.get(host);
  if (previous === signature) return false;
  panelRenderSignatures.set(host, signature);
  if (host.innerHTML !== html) host.innerHTML = html;
  return true;
}

const elements = Object.fromEntries([
  "app-title", "app-version",
  // 顶栏即标题栏：窗口三键与它们的宿主（无 Wails 运行时时整块保持 hidden）。
  "window-controls", "window-min", "window-max", "window-close",
  "session-list", "session-count", "new-session", "add-project-button",
  "pinned-sessions-section", "pinned-sessions-toggle", "pinned-session-count", "pinned-session-list",
  "plugin-list", "plugin-count", "plugin-refresh", "role-list", "role-count", "new-role", "role-management-pane", "plugin-management-pane", "plugin-management", "plugin-management-title", "plugin-management-description", "plugin-management-state", "plugin-management-meta", "plugin-subtab-plugin-md", "plugin-subtab-readme", "plugin-subtab-skills", "plugin-doc-pane", "plugin-skill-section", "plugin-skill-note", "plugin-skill-doc-pane", "plugin-skill-count", "conversation", "conversation-tabs", "conversation-shell", "trajectory",
  "empty-state", "composer", "prompt", "composer-status", "composer-project-selector", "composer-project-chip", "composer-project-popover", "composer-project-list", "composer-project-add", "stop-button", "send-button", "branch-origin",
  "runtime-details", "reasoning-effort-control", "reasoning-effort-range", "reasoning-effort-value", "loop-limit-control", "loop-limit-range", "loop-limit-value", "loop-limit-infinite", "scheduled-task-section", "scheduled-task-view", "scheduled-task-count", "new-scheduled-task", "scheduled-editor", "scheduled-task-modal-title", "scheduled-task-close", "scheduled-task-cancel", "sched-name", "sched-workspace", "sched-permission", "sched-plugins", "sched-effort", "sched-loops", "sched-mode", "sched-period-value", "sched-period-unit", "sched-period-field", "sched-anchor-field", "sched-start-clock", "sched-start-weekday", "sched-anchor-now", "sched-anchor-now-field", "sched-datetime", "sched-datetime-field", "sched-prompt", "sched-prompt-field", "sched-enabled", "sched-enabled-field", "sched-enabled-label", "sched-submit", "skill-list", "history-bar",
  "left-nav", "task-list-eyebrow", "task-list-context", "left-page-tasks", "left-page-scheduled", "left-page-plugins", "left-page-contacts", "left-page-dots", "dot-section", "dot-view", "dot-count", "new-dot", "new-contact-group", "dot-workbench-picker", "dot-task-strip",
  // 代理树索引：点击节点直接重定向主对话区到对应会话（父/子切换，不套叠层）。
  "agent-tree-host", "agent-tree-breadcrumb", "agent-tree-body", "agent-tree-toggle", "agent-tree-back",
  "composer-compact-status",  "role-session-page", "role-session-close", "role-session-title", "role-session-view",
  "goal-detail-page", "goal-detail-title", "goal-detail-view",
  "file-preview-pane", "file-preview-view", "file-preview-tabs", "file-preview-hide-panes", "file-preview-close", "file-preview-divider", "file-preview-collapse", "file-preview-rail", "code-split",
  "file-save-modal", "file-save-title", "file-save-message", "file-save-keep", "file-save-discard", "file-save-cancel",
  "runtime-modal", "runtime-close", "settings-button", "settings-page", "settings-close", "settings-nav", "settings-search-input", "settings-account-overview", "settings-account-add-btn", "settings-diag-version", "terminal-scrollback", "release-window", "release-window-status", "role-default-plugin", "default-plugin-status", "account-add-modal", "account-add-modal-title", "account-add-note", "account-add-cancel", "account-add-cancel-footer", "account-add-role", "account-add-model", "account-add-api-key", "account-add-provider", "account-add-base-url", "account-add-effort", "account-add-submit", "account-add-status", "account-delete-modal", "account-delete-title", "account-delete-message", "account-delete-close", "account-delete-cancel", "account-delete-confirm", "account-delete-status",   "theme-picker", "mode-picker", "icon-set-picker", "icon-override-workbench", "icon-settings-status", "wallpaper-stage", "wallpaper-ambient", "wallpaper-image", "wallpaper-video", "wallpaper-workbench", "wallpaper-dropzone", "wallpaper-file-input", "wallpaper-upload-btn", "wallpaper-clear-btn", "wallpaper-status", "wallpaper-blur-range", "wallpaper-blur-value", "wallpaper-scrim-range", "wallpaper-scrim-value", "wallpaper-panel-range", "wallpaper-panel-value", "wallpaper-fit-group", "inline-suggestions",
  "tool-record-enabled-setting", "tool-record-setting-status",
  "live-diag-probe-setting-section", "live-diag-probe-enabled-setting",
  "interactive-mode-enabled-setting", "interactive-mode-status",
  "memory-consolidation-enabled-setting", "memory-consolidation-status",
  "command-modal", "command-close", "command-triggers", "command-search", "command-results",
  // 文件引用（J-1b）：草稿 chip 条 + `+` 加号的候选面板。
  "composer-file-refs", "file-button", "composer-file-picker", "composer-file-close", "composer-file-search", "composer-file-results",
  // 图片附件（拖拽 / 粘贴）：缩略图条（不打开的预览）。
  "composer-attachments",
  // 文档附件（xlsx / docx / pptx / pdf / csv / txt）：选择按钮 + 隐藏的文件输入
  // （拖拽 / 粘贴也走同一条文档链路；chip 与图片同宿主同族）。
  "composer-document-button", "composer-document-input",
  // 权限 v2 S4b：紧凑触发胶囊 + 弹出四模式单选 + 「允许操作电脑」收窄开关 + 计划模式静态提示。
  "perm-selector", "perm-selector-trigger", "perm-selector-label", "perm-selector-desktop-dot", "perm-selector-popover",
  "perm-profile-group", "allow-desktop", "perm-plan-hint",
  "load-history", "latest-history", "interaction-modal", "interaction-title",
  "new-session-modal", "new-session-close", "new-session-task", "new-session-workspace", "new-session-back", "new-session-workspace-list", "new-session-pick-folder", "new-session-step-1", "new-session-step-2", "new-project-drafts", "new-project-create", "new-project-path-form", "new-project-path-input", "new-project-path-add",
  "dot-workspace-picker-modal", "dot-ws-picker-close", "dot-ws-picker-folder", "dot-ws-picker-list", "dot-ws-picker-path-form", "dot-ws-picker-path-input", "dot-ws-picker-path-add",
  "interaction-diff", "interaction-options",
  // 改动弹层（H1）：review chip 与审批卡共用的 diff 落点之一（另一个是卡片内联的
  // #interaction-diff）。两个落点、**一个**渲染器（diff-view.js）。
  "diff-modal", "diff-modal-title", "diff-modal-body", "diff-modal-close",
  "interaction-options", "interaction-card",
  "node-detail-page", "node-detail-close", "node-detail-title", "node-detail-content", "toast", "ui-tooltip",
  "toggle-left-panel",
  "message-queue",
  "terminal-panel", "terminal-body", "terminal-tabs", "terminal-collapse",
  "terminal-new", "terminal-close", "terminal-hide", "terminal-button",
  // v30 M4：双形态落点——引用回复条（dots 专属）/ 提示词优化卡宿主 / K→Worker 面包屑。
  "composer-quote-bar", "prompt-optimizer-host", "worker-jump-host",
  // v30 Agent 工作台：微信双页（联系人通讯录 + Dots IM 会话）+ 中栏运维资料卡（可关闭页签 + 起始引导）+ 右栏 dot 看板。
  "dot-ops-stage", "dot-stage-bar", "dot-stage-tabs", "dot-stage-guide-btn", "dot-stage-guide", "dot-ops",
  "contacts-search", "contacts-groups-toggle", "contacts-groups-list", "contacts-groups-count",
  "contacts-roles-toggle", "contacts-dots-toggle", "contacts-context-menu",
  "dot-chat-search", "dot-chat-plus-btn", "dot-chat-plus-menu", "dot-chat-context-menu",
  "dot-windows-section", "dot-windows", "dot-windows-count",
  "dot-dock", "dot-dock-tabs", "dot-dock-guide-btn", "dot-dock-collapse-btn", "dot-dock-guide",
  "dot-group-todo", "dot-group-todo-count",
  "dot-dot-todo", "dot-todo-count", "dot-workers", "dot-workers-count",
  "dot-dock-topology", "dot-topology-host", "dot-topology-count", "dot-topology-detail"
].map(id => [id, document.getElementById(id)]));

// ── 左侧主导航 ───────────────────────────────────────────────
// 一级导航与任务列表是两个独立纵列：导航只决定第二列显示哪种列表；
// 页面切换与导航收缩只属于视图，不写快照。
const LEFT_PAGE_IDS = { tasks: "left-page-tasks", scheduled: "left-page-scheduled", plugins: "left-page-plugins", contacts: "left-page-contacts", dots: "left-page-dots" };
const LEFT_PAGE_LABELS = { tasks: "聊天", scheduled: "定时任务", plugins: "插件 Skill", contacts: "联系人", dots: "Agent 工作台" };
const LEFT_PAGE_EYEBROWS = { tasks: "任务列表", scheduled: "任务列表", plugins: "能力目录", contacts: "通讯录", dots: "Dot 工作台" };
const LEFT_PAGE_STORAGE_KEY = "seelex.left-page";

function normalizeLeftPage(page) {
  const value = String(page || "");
  if (value === "skills") return "plugins";
  return Object.hasOwn(LEFT_PAGE_IDS, value) ? value : "tasks";
}

function restoreRolePaneToPluginManagement() {
  const rolePane = elements["role-management-pane"];
  const pluginMgmt = elements["plugin-management"];
  const pluginPane = elements["plugin-management-pane"];
  if (rolePane && pluginMgmt && rolePane.parentElement !== pluginMgmt) {
    pluginMgmt.insertBefore(rolePane, pluginPane || null);
  }
}

function closePluginManagement() {
  document.querySelector(".workspace")?.classList.remove("is-plugin-manager");
  elements["plugin-management"]?.classList.add("hidden");
}

function openPluginManagement() {
  if (document.querySelector(".workspace")?.classList.contains("is-task-schedule")) closeScheduledTaskDialog();
  closeDotOpsStage();
  restoreRolePaneToPluginManagement();
  document.querySelector(".workspace")?.classList.add("is-plugin-manager");
  elements["plugin-management"]?.classList.remove("hidden");
}

const DOT_PINNED_CHATS_KEY = "seelex.dot-pinned-chats";
const DOT_HIDDEN_CHATS_KEY = "seelex.dot-hidden-chats";
function loadStoredIDSet(key) {
  try {
    const raw = storageGet(key);
    const parsed = raw ? JSON.parse(raw) : [];
    return new Set(Array.isArray(parsed) ? parsed.map(String).filter(Boolean) : []);
  } catch {
    return new Set();
  }
}
function saveStoredIDSet(key, set) {
  try { storageSet(key, JSON.stringify(Array.from(set))); } catch {}
}
const dotPinnedChatIDs = loadStoredIDSet(DOT_PINNED_CHATS_KEY);
const dotHiddenChatIDs = loadStoredIDSet(DOT_HIDDEN_CHATS_KEY);
let dotChatSearchQuery = "";
let contactsSearchQuery = "";
let dotUnifiedSessions = [];
let dotInstalledPlugins = [];
let dotInstalledWorkspaces = [];
const DOT_STAGE_GUIDE_ROLE_LIMIT = 6;
const dotStageState = {
  tabs: new Map(), // id -> { id, kind, title, icon, payload }
  activeId: "",
  guideQuery: "",
  rolesExpanded: false
};

function closeDotOpsStage() {
  document.querySelector(".workspace")?.classList.remove("is-dot-ops");
  elements["dot-ops-stage"]?.classList.add("hidden");
}

function openDotOpsStage() {
  if (document.querySelector(".workspace")?.classList.contains("is-task-schedule")) closeScheduledTaskDialog();
  if (document.querySelector(".workspace")?.classList.contains("is-plugin-manager")) closePluginManagement();
  document.querySelector(".workspace")?.classList.add("is-dot-ops");
  elements["dot-ops-stage"]?.classList.remove("hidden");
}

function setDotsSubpage(subpage) {
  showLeftPage(subpage === "contacts" ? "contacts" : "dots");
}

let lastAgentSessionID = "";
function currentActiveSessionID() {
  try {
    return String(client?.current?.()?.session?.id || "");
  } catch {
    return "";
  }
}
function isDotConversationSession(sessionID, sessionWorkspaces = null) {
  const id = String(sessionID || "");
  if (!id) return false;
  if (id.startsWith("s-dot-") || id.startsWith("cs-")) return true;
  const wsMap = sessionWorkspaces || client?.current?.()?.session_workspaces || {};
  const ws = String(wsMap?.[id] || "");
  return ws.startsWith("dot:") || ws.startsWith("chat:");
}

function showLeftPage(page, persist = true) {
  const active = normalizeLeftPage(page);
  let activeSessionID = "";
  try { activeSessionID = client?.current?.()?.session?.id || ""; } catch {}
  if (activeSessionID && !isDotConversationSession(activeSessionID)) {
    lastAgentSessionID = activeSessionID;
  }
  for (const [key, id] of Object.entries(LEFT_PAGE_IDS)) {
    const panel = elements[id];
    if (panel) setAnimatedViewVisibility(panel, key === active);
  }
  for (const button of elements["left-nav"]?.querySelectorAll?.("[data-left-page]") || []) {
    const selected = button.dataset.leftPage === active;
    button.classList.toggle("is-active", selected);
    if (selected) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  }
  document.documentElement.dataset.leftPage = active;
  const isDotsMode = active === "dots" || active === "contacts";
  // v30 M4/D13：形态外壳切分（唯一入口）——工程专属控件（终端/权限四档/桌面开关/
  // 思考强度/轨迹/右栏工程两页）按清单显隐，CSS 兜底与 JS 用同一份清单
  // （dot-chat-shell.js）。先写形态再切控件。
  applyModeShell(document.documentElement, isDotsMode ? MODE_DOTS : MODE_AGENT);
  // 概览「工作台与管辖」按页面切清单（聊天 / Agent 工作台 各一份，不共用）。
  applyOverviewScope(active);
  // 右栏形态：dots/contacts 用 #dot-dock，agent 用 #right-host。结构性隔离。
  applyDotDock(isDotsMode ? "dots" : "agent");
  if (!isDotsMode) {
    delete document.documentElement.dataset.dotEmpty;
    clearQuoteBar();
  }
  const modeBtn = document.getElementById("workspace-mode-switch");
  const modeLabel = document.getElementById("workspace-mode-label");
  if (modeBtn) {
    modeBtn.dataset.mode = isDotsMode ? "dots" : "agent";
    modeBtn.setAttribute("aria-pressed", String(isDotsMode));
  }
  if (modeLabel) modeLabel.textContent = isDotsMode ? "SeelexAgent" : "Dots";
  if (elements["task-list-eyebrow"]) elements["task-list-eyebrow"].textContent = LEFT_PAGE_EYEBROWS[active] || "任务列表";
  if (elements["task-list-context"]) elements["task-list-context"].textContent = LEFT_PAGE_LABELS[active];
  const workspace = document.querySelector(".workspace");
  if (active !== "plugins") closePluginManagement();
  if (active === "plugins") {
    try { roleMgmtState.tab = "plugins"; renderRoleManagement(); } catch {}
    openPluginManagement();
  }
  if (active === "contacts") {
    openDotOpsStage();
    try { renderRoleManagement(); } catch {}
    try { syncDotStageChrome(); } catch {}
  } else {
    closeDotOpsStage();
  }
  if (active === "tasks" && workspace?.classList.contains("is-task-schedule")) {
    closeScheduledTaskDialog();
  }
  if (persist) storageSet(LEFT_PAGE_STORAGE_KEY, active);
  // Dot 面板是 pull 式数据（数据根级实体，不走会话快照）：进入 Dots/联系人时主动刷新。
  if (active === "dots") {
    void refreshDotPanel({ ensureActiveSession: true });
  } else if (active === "contacts") {
    void refreshDotPanel({ ensureActiveSession: false });
  }
}

elements["left-nav"]?.addEventListener("click", event => {
  const button = event.target?.closest?.("[data-left-page]");
  if (button?.dataset.leftPage) showLeftPage(button.dataset.leftPage);
});

// 代理树：节点点击 → 中间主区打开该子代理会话并收起下拉；面包屑点击只切宿主类（不写快照）。
function setAgentTreeExpanded(expanded) {
  const host = elements["agent-tree-host"];
  if (!host) return;
  host.classList.toggle("is-collapsed", !expanded);
  elements["agent-tree-toggle"]?.setAttribute("aria-expanded", String(Boolean(expanded)));
}
elements["agent-tree-body"]?.addEventListener("click", event => {
  const row = event.target?.closest?.("[data-agent-key]");
  if (!row?.dataset.agentKey) return;
  openAgentConversation(row.dataset.agentKey);
  setAgentTreeExpanded(false);
});
elements["agent-tree-toggle"]?.addEventListener("click", event => {
  event.stopPropagation();
  const host = elements["agent-tree-host"];
  const expanded = Boolean(host?.classList.contains("is-collapsed"));
  setAgentTreeExpanded(expanded);
});
// 主区顶部「回到主会话」：与代理树主代理行同一路由（closeAgentConversation）。
elements["agent-tree-back"]?.addEventListener("click", event => {
  event.stopPropagation();
  const mainID = String(cachedParentSessionID || findMainSessionID(lastAgentTree) || "").trim();
  const activeSessionID = String(client?.current?.()?.session?.id || "").trim();
  if (!mainID || mainID === activeSessionID) return;
  closeAgentConversation(mainID);
});
document.addEventListener("click", event => {
  const host = elements["agent-tree-host"];
  if (!host || host.classList.contains("is-collapsed")) return;
  if (!host.contains(event.target)) setAgentTreeExpanded(false);
});
// 右栏「子代理」页点「查看会话」→ 直接重定向主对话区到该子会话（不套叠层）。
document.addEventListener(SUBAGENT_OPEN_SESSION_EVENT, event => {
  const detail = event?.detail || {};
  const sessionID = String(detail.sessionID || "").trim();
  const nodeID = String(detail.nodeID || "").trim();
  if (!sessionID && !nodeID) return;
  event.preventDefault();
  const matched = (nodeID && findAgentNode(lastAgentTree, `subagent:${nodeID}`))
    || (sessionID && findAgentNodeBySessionID(lastAgentTree, sessionID));
  if (matched) {
    openAgentConversation(matched.key);
    return;
  }
  if (sessionID) {
    cacheParentAgentTreeBeforeChildSwitch(sessionID);
    void resumeSessionFromList(sessionID);
  }
});
// 顶栏 SeelexAgent ↔ Dots 形态切换 + URL 重定向（#mode=dots / ?mode=dots）。
document.getElementById("workspace-mode-switch")?.addEventListener("click", () => {
  const next = document.documentElement.dataset.workspaceMode === "dots" ? "tasks" : "dots";
  showLeftPage(next);
  try {
    const hash = next === "dots" ? "#mode=dots" : "#mode=agent";
    if (window.location.hash !== hash) window.history.replaceState(null, "", hash);
  } catch {}
});
function resolveInitialLeftPage() {
  try {
    const params = new URLSearchParams(window.location.search || "");
    const hash = String(window.location.hash || "").toLowerCase();
    if (params.get("mode") === "dots" || hash === "#mode=dots" || hash === "#dots") return "dots";
    if (params.get("mode") === "agent" || hash === "#mode=agent") return "tasks";
  } catch {}
  return storageGet(LEFT_PAGE_STORAGE_KEY) || "tasks";
}
// ── M4 追加区的**状态**（必须声明在下面的初始化调用之前）───────────────────
// 为什么不在追加区块里就地声明：showLeftPage 在模块顶层被调用，它的分支会经
// clearQuoteBar / Esc 处理读到这几个状态；`let`/`const` 声明在调用点之后会落进
// 暂时性死区（TDZ），抛 ReferenceError 并中断整份 app.js（2026-11-30 事故：
// 图标不水合、右栏页签不建、权限组不填）。函数本身可以留在追加区——函数声明
// 会被提升，读到的一定是这里已初始化的绑定。
let composerQuote = null; // 引用回复锚 { sender, summary, messageID } | null
let optimizerCardState = null; // 提示词优化卡状态
let optimizerCardTarget = null; // { kind, sessionID, contextMeta, read(), apply(text) }
let optimizerStreamTimer = null; // 提示词优化流式 50ms 节流定时器
let optimizerStreamPendingText = ""; // 提示词优化流式待刷正文
let workerJumpOrigin = null; // K→Worker 跳转来路 { keySessionID, summary }

// ── 代理树与主区父/子会话重定向状态 ────────────────────────────
let lastAgentTree = null; // 当前展示的代理树（切入子会话时保留父树以展示完整面包屑）
let agentTreeDSL = null; // 与代理树同帧的 buildSubagentGraphDSL 结果
let cachedParentAgentTree = null; // 跳入子会话前缓存的根/父代理树
let cachedParentSessionID = ""; // cachedParentAgentTree 对应的父会话 ID
let cachedChildSessionID = ""; // 正在切入（或已停在）的子会话 ID：切换在途时保护父树缓存不被清掉
let agentMainConversationKey = ""; // 当前激活节点在代理树中的 key

showLeftPage(resolveInitialLeftPage(), false);

// 右栏概览快捷跳转（变更 / 文件 / 终端 / 工作台）由 right-pages.js 的页面
// 注册表收敛（data-right-jump → resolveRightPage）；旧工作台分页（全部 / 任务 /
// 指针）随旧面板在 R9 删除，新工作台页自带分区，不再有第二份分页状态。
// 右栏三态互斥（capsule 缩略胶囊 ↔ island 浮岛概览 ↔ docked 完全展开侧边栏）：
// 浮岛形态与完全展开的侧边栏严禁同框；状态唯一事实落在 <html data-right-mode>。
const RIGHT_MODE_KEY = "seelex.right-mode";
const RIGHT_MODES = ["capsule", "island", "docked", "max"];
let lastNonMaxRightMode = "docked";

function normalizeRightMode(mode) {
  if (mode === "mini") return "capsule";
  return RIGHT_MODES.includes(mode) ? mode : "island";
}

// 启动时把 SPRING_PRESETS 采样成 CSS linear() 变量（L0 单一物理源）。
if (typeof document !== "undefined" && document.documentElement?.style) {
  for (const [name, preset] of Object.entries(SPRING_PRESETS)) {
    document.documentElement.style.setProperty(`--spring-${name}`, springEasing(preset, 36));
  }
}

function animateReveal(el, keyframes) {
  if (!el) return;
  el.dataset.motionPurpose = "continuity";
  el.dataset.motionTrigger = "click";
  el._motionSpring?.cancel?.();
  el._motionSpring = null;
  if (prefersReducedMotion()) return;
  const anim = animateSpring(el, "enter", keyframes, { fill: "none" });
  el._motionSpring = anim;
  anim?.finished?.then(() => {
    if (el._motionSpring === anim) el._motionSpring = null;
  }).catch(() => {});
}

let rightOverviewStyleInjected = false;

function ensureRightOverviewStyles() {
  if (rightOverviewStyleInjected || typeof document === "undefined") return;
  const style = document.createElement("style");
  style.id = "right-overview-styles";
  style.textContent = RIGHT_OVERVIEW_CSS;
  document.head.appendChild(style);
  rightOverviewStyleInjected = true;
}

// 工作区变更读数的唯一消费者缓存：page-git.js 每次 WorkspaceChanges 成功后在
// document 上发 WORKSPACE_CHANGES_EVENT（detail = { repo, view }），这里只写这一处。
//   · lastWorkspaceChanges = 概览「变更」读数的输入（page-git.js 已归一化的
//     {entries,total,totalAdded,totalDeleted} 视图，本文件不二次归一化）；
//   · changedPaths = 文件详情 chip 的「看 diff」入口（diffPaths）判据。
// 没有值时概览按「无变更」渲染；本文件不另调 WorkspaceChanges、不二次归一化。
let lastWorkspaceChanges = null;
const changedPaths = new Set();
// workspaceChangesWorkspaceID 是「这份读数属于哪个工作区」的水位：工作区一换就清空
// （旧工作区的改动不能冒充新工作区的改动）。
let workspaceChangesWorkspaceID = "";

// 唯一监听：只接受工作区根仓库（"." / ""）。子仓库的「没有未提交改动」不代表整个
// 工作区干净，不能冒充全局读数；它的改动仍留在 Git 页自己的仓库标签下展示。
document.addEventListener(WORKSPACE_CHANGES_EVENT, event => {
  const detail = event?.detail || null;
  const repo = String(detail?.repo ?? "");
  if (repo !== "." && repo !== "") return;
  const view = detail?.view || null;
  if (!view) return;
  lastWorkspaceChanges = view;
  // clear + add 保持同一个 Set 身份（file-preview 的 diffPaths 拿到的是活集合）。
  changedPaths.clear();
  for (const entry of view.entries || []) {
    const path = String(entry?.path || "");
    if (path) changedPaths.add(path);
  }
  renderRightOverview();
});

function renderRightOverview(snapshot = client?.current?.() || null) {
  ensureRightOverviewStyles();
  // 改动读数来自 page-git.js 的 WorkspaceChanges 唯一通道（见上面的监听）；
  // 尚未收到时 changes 为 null，概览按「无变更」渲染，不自造其它读数。
  const overview = rightOverviewRender({ snapshot, changes: lastWorkspaceChanges, sessionTitle: id => sessionTitleFromMemory(id) });
  writePanelHTML(document.getElementById("right-capsule-summary"),
    overview.capsule.signature, overview.capsule.html);
  writePanelHTML(document.getElementById("right-overview-summary"),
    overview.island.signature, overview.island.html);
  const setMeta = (id, part) => {
    writePanelHTML(document.getElementById(id), part.signature, part.html);
  };
  setMeta("right-ov-changes-meta", overview.meta.changes);
  setMeta("right-ov-files-meta", overview.meta.files);
  setMeta("right-ov-todo-meta", overview.meta.todo);
  setMeta("right-ov-subagent-meta", overview.meta.subagent);
  setMeta("right-ov-jobs-meta", overview.meta.jobs);
}

function setRightMode(mode, persist = true) {
  const next = normalizeRightMode(mode);
  const root = document.documentElement;
  const prev = root.dataset.rightMode || "";
  if (next === "max" && prev && prev !== "max" && prev !== "island") {
    lastNonMaxRightMode = prev;
  }
  root.dataset.rightMode = next;
  const collapsed = next !== "docked" && next !== "max";
  root.dataset.rightCollapsed = collapsed ? "true" : "false";
  if (next === "max") {
    document.body.classList.remove("is-pane-wide");
  }
  const pop = document.getElementById("right-overview-popover");
  const cap = document.getElementById("right-overview-capsule");
  pop?.classList.toggle("hidden", next !== "island");
  cap?.classList.toggle("hidden", next !== "capsule");
  for (const btn of document.querySelectorAll("#right-mode-switch [data-right-mode-btn]")) {
    const active = btn.dataset.rightModeBtn === next;
    btn.classList.toggle("is-active", active);
    btn.setAttribute("aria-pressed", String(active));
  }
  if (persist && prev !== next) {
    if (next === "island") {
      animateReveal(pop, [
        { opacity: 0, transform: "translateY(-6px) scale(.98)" },
        { opacity: 1, transform: "translateY(0) scale(1)" }
      ]);
    } else if (next === "capsule") {
      animateReveal(cap, [
        { opacity: 0, transform: "translateY(-4px) scale(.98)" },
        { opacity: 1, transform: "translateY(0) scale(1)" }
      ]);
    } else if (next === "docked") {
      animateReveal(document.querySelector(".right-panel"), [
        { opacity: 0, transform: "translateX(8px)" },
        { opacity: 1, transform: "translateX(0)" }
      ]);
    } else if (next === "max") {
      animateReveal(document.querySelector(".right-panel"), [
        { opacity: 0, transform: "translateY(6px)" },
        { opacity: 1, transform: "translateY(0)" }
      ]);
    }
  }
  if (persist) {
    storageSet(RIGHT_MODE_KEY, next);
    storageSet("seelex.right-panel-collapsed", collapsed ? "1" : "0");
  }
  if (next === "capsule" || next === "island") renderRightOverview();
}

function toggleMaxPane() {
  const current = document.documentElement.dataset.rightMode || "island";
  if (current === "max") setRightMode(lastNonMaxRightMode || "docked");
  else setRightMode("max");
}

// applyOverviewScope 是右栏概览「工作台与管辖」的**唯一判据**：聊天页与
// Agent 工作台页各有一份清单（data-overview-scope），互不共用——
//   聊天页（tasks）：Todo / 子代理 / 后台任务（工程会话自己的活与管辖）；
//   Agent 工作台页（dots）：Dot 指针（workeragent 会话）+ 本 Dot 的 Todo。
// 刻意不共用：聊天页不出现 Dot 指针（那不是工程会话的管辖面），工作台页也不
// 出现子代理/后台任务（那是 workeragent 的活）。
function applyOverviewScope(leftPage) {
  const scope = leftPage === "dots" ? "dots" : "tasks";
  document.documentElement.dataset.overviewScope = scope;
  for (const row of document.querySelectorAll("[data-overview-scope]")) {
    row.classList.toggle("hidden", row.dataset.overviewScope !== scope);
  }
}

// handleRightOverviewJump 是浮岛「页面直达」的唯一入口：目标先经 right-pages.js
// 的 resolvePage 收敛到新页面 id（未知 id 回落 status），再交给页面体系打开。
// 旧的 workbench:subagent / code:changes / terminal 等子页形式不再被解析。
function handleRightOverviewJump(targetSpec) {
  setRightMode("docked");
  showRightPage(resolveRightPage(targetSpec));
}

// handleDotDockJump 只服务 Agent 工作台（dots 形态）的右栏：#dot-dock 与该 Dot
// 自己的看板，不在页面体系里，因此走 data-dot-jump 而不是 data-right-jump。
function handleDotDockJump(targetSpec) {
  setRightMode("docked");
  setDotDockPage(targetSpec === "dot-workers" ? "workers" : "dot-todo");
  void syncDotPanels((dotPanelDots || []).find(item => item.id === dotPanelSelectedID) || null);
}

document.getElementById("right-mode-switch")?.addEventListener("click", event => {
  event.stopPropagation();
  const modeBtn = event.target?.closest?.("[data-right-mode-btn]");
  if (modeBtn?.dataset.rightModeBtn) setRightMode(modeBtn.dataset.rightModeBtn);
});
document.getElementById("right-overview-popover")?.addEventListener("click", event => {
  const modeBtn = event.target?.closest?.("[data-right-mode-btn]");
  if (modeBtn) {
    setRightMode(modeBtn.dataset.rightModeBtn);
    return;
  }
  // 三张面各走各的判据，且都在这一处收敛：页面（data-right-jump）、Dot 看板
  // （data-dot-jump）、终端页（data-right-terminal）。终端是第七个内置页，
  // 入口与页面跳转同语义，只是保留自己的动作属性。
  const dotBtn = event.target?.closest?.("[data-dot-jump]");
  if (dotBtn) {
    handleDotDockJump(dotBtn.dataset.dotJump);
    return;
  }
  const terminalBtn = event.target?.closest?.("[data-right-terminal]");
  if (terminalBtn) {
    // 终端页与其它页面同一条出口：先切右栏三态，再交给唯一注册表。
    setRightMode("docked");
    showRightPage("terminal");
    return;
  }
  const btn = event.target?.closest?.("[data-right-jump]");
  if (btn) handleRightOverviewJump(btn.dataset.rightJump);
});
// ── 右栏页面体系接线（唯一注册表与路由判据在 right-pages.js）──────────────
// 页面宿主 #right-pages-host 接替旧 status / workbench / code 三个 tabpanel 的
// 容器角色：is-right-pages 时旧面板隐藏（旧内容本批不删，R9 统一删除）。
// 终端是第七个内置页（2026-12-11 从停靠子页迁来）：入口、回调与快捷键都落到
// showRightPage("terminal")，页面模块只搬 #terminal-panel 节点，不重写终端。
// settingsOpening 标记「本次开页由 openSettings 发起」：页面挂载完成后的 onChange
// 会装配设置控制器，openSettings 不再重复拉一遍读数。声明在 createRightPages 之前，
// 保证启动期的 onChange 也能安全读取。
let settingsOpening = false;
// 设置页布局是「分类导航 + 内容」两栏，默认窄栏下会被挤成竖排；打开设置页时经
// 让位（body.is-pane-wide）借宽度，离开时若宽度是这次自动让出来的再收回。
// prevActivePage 让这套判断只发生在「进入/离开设置页」这一刻，用户手动展开/收起
// 不会被反复纠正。
let settingsAutoWide = false;
let prevActivePage = "";
const browserProjectionListeners = new Set();
let lastBrowserProjectionFrame = null;
let lastAutoOpenedBrowserTabKey = "";

if (typeof globalThis !== "undefined") {
  globalThis.__seelexBrowserBridge = {
    getInitialFrame: () => lastBrowserProjectionFrame,
    onRefresh: () => invoke("BrowserProjection", state.snapshot?.session?.id || ""),
    onFocusWindow: tabID => invoke("BrowserFocusExternalWindow", tabID || ""),
    onResolveHandoff: (requestID, action, sessionID) => invoke("BrowserResolveHandoff", sessionID || state.snapshot?.session?.id || "", requestID, action),
    onUserInput: payload => invoke("BrowserUserInput", payload),
    subscribe: fn => {
      if (typeof fn !== "function") return () => {};
      browserProjectionListeners.add(fn);
      return () => browserProjectionListeners.delete(fn);
    },
  };
}

const rightPages = createRightPages({
  tabsHost: document.getElementById("right-pages-tabs"),
  stackHost: document.getElementById("right-page-stack"),
  body: document.body,
  onChange: ({ wide, activeId }) => {
    hydrateIcons(document.getElementById("right-pages-host"));
    document.getElementById("right-page-wide")?.setAttribute("aria-pressed", String(wide));
    // 设置页的就绪只有一份（ensureSettingsView）：任何开页路径（顶栏 / Ctrl+6 /
    // 起始引导 / 浮岛）都在页面挂载完成后经这里装配既有控制器。openSettings 自己
    // 也开页时由 settingsOpening 跳过这里，避免一次打开拉两遍读数。
    if (activeId === "settings" && !settingsOpening) void ensureSettingsView();
    const wasActivePage = prevActivePage;
    prevActivePage = activeId;
    if (activeId === "settings" && wasActivePage !== "settings" && !wide) {
      settingsAutoWide = true;
      rightPages.setWide(true);
    } else if (wasActivePage === "settings" && activeId !== "settings" && settingsAutoWide && wide) {
      settingsAutoWide = false;
      rightPages.setWide(false);
    }
    // 终端页挂载后创建 xterm：页面已可见（.right-page 未 hidden）再 open，
    // terminal-panel.js 才能量到真实尺寸。防重入——open() 会经 reveal() 回到
    // showRightPage("terminal") → 再进 onChange，此时 state.open 已为 true。
    // terminalPanel 在文件后段定义（const）：本回调只在事件期被调用，启动期
    // 打开 status 页不会触碰它（避免 TDZ）。
    if (activeId === "terminal" && !terminalPanel.state().open) void terminalPanel.open();
  }
});

// setRightPagesSurface 只切换「页面体系 / 旧停靠面」这一层容器角色，不碰页面状态
// 本身（打开哪一页由 rightPages 唯一持有）。终端迁成页面后只剩 true 一个方向：
// 启动即打开 status 页，右栏常驻页面体系。
function setRightPagesSurface(on) {
  document.getElementById("right-host")?.classList.toggle("is-right-pages", on);
  if (on) document.documentElement.dataset.rightPages = "true";
  else delete document.documentElement.dataset.rightPages;
}

// showRightPage 是「打开新页面」的唯一出口：先让容器角色就位，再交给注册表。
function showRightPage(pageID) {
  if (!pageID) return null;
  setRightPagesSurface(true);
  return rightPages.openPage(pageID);
}

// ── 技能页 / 内置浏览器页（M4 的唯一打开入口）────────────────────────────
// 技能页 id = skill:<plugin>/<skill>，只读 SKILL.md；网页页 id = web:<url>，只接受
// http(s)。两者都登记进同一份页面体系：重复打开同一 id 由 rightPages.openPage
// 收敛为「激活已有页」，本文件不维护第二份开关状态。
function openSkillPage(plugin, skill) {
  const pageID = skillPageId(plugin, skill);
  if (!pageID) return null;
  setRightPagesSurface(true);
  return rightPages.openPage(pageID, {
    title: skillPageTitle(plugin, skill),
    icon: "skill",
    mount: host => mountSkillPage(host, { plugin: String(plugin), skill: String(skill) })
  });
}

function openWebPage(url, title = "") {
  const pageID = webPageId(url);
  if (!pageID) return null;
  setRightPagesSurface(true);
  return rightPages.openPage(pageID, {
    title: webPageTitle(url, title),
    icon: "globe",
    mount: host => mountWebPage(host, {
      url,
      title,
      // 内置浏览器页回传的动作走同一条判据与落点；网页页没有源码折叠块，frame 传 null。
      onAction: decision => applyEmbedAction(decision, null)
    })
  });
}

// openDetailPage 是**详情子页**（目标 / 团队 / 角色会话 / 节点详情）的唯一打开路径。
//
// 四份详情内容仍是 index.html 里的源节点（`.right-detail-source` 常驻 hidden）：
// 页面挂载时把整个节点搬进 rightPages 的页面宿主，关页时归还给原父节点。于是
// 渲染函数（renderGoalDetail / renderTeamPage / renderRoleSessionDetail /
// renderNodeDetail）与它们的只读输入、端口调用、轮询全部原样复用——本函数只换
// 宿主，不复制任何内容逻辑。
//
// 同一时刻只保留一个详情页（新开先关旧的），与旧弹窗的互斥语义一致；"现在开着
// 哪一页"的唯一判据是 rightPages.isOpen(pageId)，这里不维护第二份可见性状态。
const detailPageParents = new Map(); // sourceId → 原父节点（关页归还用）
let activeDetailPageId = "";

function openDetailPage(pageId, sourceId, title) {
  const node = elements[sourceId];
  if (!node || !pageId) return null;
  if (activeDetailPageId && activeDetailPageId !== pageId) rightPages.closePage(activeDetailPageId);
  if (!detailPageParents.has(sourceId)) detailPageParents.set(sourceId, node.parentNode);
  activeDetailPageId = pageId;
  setRightPagesSurface(true);
  return rightPages.openPage(pageId, {
    title,
    mount: pageHost => {
      pageHost.appendChild(node);
      node.classList.remove("hidden");
      // 页面语义：region + 页名，不再是 dialog；aria-label 只由这一处写。
      node.setAttribute("role", "region");
      node.setAttribute("aria-label", title);
      return {
        destroy: () => {
          detailPageParents.get(sourceId)?.appendChild?.(node);
          node.classList.add("hidden");
          node.removeAttribute("role");
          node.removeAttribute("aria-label");
          if (activeDetailPageId === pageId) activeDetailPageId = "";
        }
      };
    }
  });
}

document.getElementById("right-page-new")?.addEventListener("click", () => {
  rightPages.showGuide();
});
document.getElementById("right-page-wide")?.addEventListener("click", () => {
  rightPages.toggleWide();
});
document.getElementById("right-page-dock")?.addEventListener("click", () => {
  rightPages.dock();
});

// Ctrl+1…5 直达页面：键位映射只从 right-pages.js 派生（pageIdForShortcut），
// app.js 不持有第二份页面清单。
document.addEventListener("keydown", event => {
  if (!(event.ctrlKey || event.metaKey) || event.altKey || event.shiftKey) return;
  const pageID = pageIdForShortcut(event.key);
  if (!pageID) return;
  event.preventDefault();
  setRightMode("docked");
  showRightPage(pageID);
});

// 启动时默认打开状态页：页面体系是右栏的默认容器（旧 status/workbench/code
// 面板转为不可见，内容由后续批次迁进 page-*.js）。形态不在这里改，仍尊重
// 用户记住的右栏三态。
showRightPage("status");

document.getElementById("right-overview-capsule")?.addEventListener("click", event => {
  const modeBtn = event.target?.closest?.("[data-right-mode-btn]");
  setRightMode(modeBtn?.dataset.rightModeBtn || "island");
});
// ── 会话页模式（对话 / 轨迹 页内分段）────────────────────────
// 对话与轨迹是**同一个会话页**的两种模式，不再是两个停靠视图，也不能各自被拖走：
// 模式只决定 #conversation-shell 与 #trajectory 谁可见。判据只在 state.conversationMode
// 一处（轨迹渲染 / 注入刷新都读它），持久化键 seelex.conversation.mode；
// 旧的停靠布局存储键不再读取，也不迁移（键保留不清理）。
const CONVERSATION_MODE_STORAGE_KEY = "seelex.conversation.mode";
const CONVERSATION_MODES = Object.freeze(["chat", "trajectory"]);

function normalizeConversationMode(mode) {
  return CONVERSATION_MODES.includes(mode) ? mode : "chat";
}

function readConversationMode() {
  return normalizeConversationMode(storageGet(CONVERSATION_MODE_STORAGE_KEY));
}

function isTrajectoryMode() {
  return state.conversationMode === "trajectory";
}

// applyConversationMode 是会话页模式的唯一落态入口：只切两个容器的 hidden 与
// 分段按钮的 aria-selected，直接落态（不做宽度动画，也不重建对话/轨迹内容）。
// activate=true 时补一次激活刷新：轨迹只在激活时才渲染 DOM（未激活只缓存数据面），
// 所以切到轨迹必须按 active=true 重渲一次并刷新前缀注入层。
function applyConversationMode({ persist = true, activate = true } = {}) {
  const mode = normalizeConversationMode(state.conversationMode);
  state.conversationMode = mode;
  const chatShown = mode === "chat";
  elements["conversation-shell"]?.classList.toggle("hidden", !chatShown);
  elements.trajectory?.classList.toggle("hidden", chatShown);
  for (const button of elements["conversation-tabs"]?.querySelectorAll?.("[data-conversation-mode]") || []) {
    const selected = button.dataset.conversationMode === mode;
    button.classList.toggle("is-active", selected);
    button.setAttribute("aria-selected", String(selected));
  }
  syncSessionChrome();
  if (persist) storageSet(CONVERSATION_MODE_STORAGE_KEY, mode);
  if (!activate) return;
  const snapshot = client.current();
  if (chatShown) {
    if (snapshot) {
      renderConversationSurface(snapshot, { mode: "preserve" });
      chatView.renderControls(snapshot, Boolean(state.resumingSessionID));
    }
    return;
  }
  if (snapshot) renderTrajectory(snapshot, true);
  refreshPromptInjection();
}

function setConversationMode(mode) {
  const next = normalizeConversationMode(mode);
  if (next === state.conversationMode) return;
  state.conversationMode = next;
  applyConversationMode();
}

// bindConversationModes 只绑定页内分段按钮（点击 / Enter / Space）；样式由
// .conversation-tab 的静止胶囊族承担，不再有拖拽与跨栏置换。
function bindConversationModes() {
  const bar = elements["conversation-tabs"];
  if (!bar) return;
  bar.addEventListener("click", event => {
    const tab = event.target.closest?.("[data-conversation-mode]");
    if (tab) setConversationMode(tab.dataset.conversationMode);
  });
  bar.addEventListener("keydown", event => {
    if (event.key !== "Enter" && event.key !== " ") return;
    const tab = event.target.closest?.("[data-conversation-mode]");
    if (!tab) return;
    event.preventDefault();
    setConversationMode(tab.dataset.conversationMode);
  });
}

bindConversationModes();

// 启动时的模式来自 localStorage；首次落态不激活（后续 refresh 自己会渲染）。
state.conversationMode = readConversationMode();

// setAnimatedViewVisibility 只管理视图容器本身：进入用轻微欠阻尼弹簧，
// 退出用过阻尼弹簧收敛后落 hidden。业务状态、焦点归属和 DTO 不变。
// 会话页的页内模式切换不走这里（见 applyConversationMode：直接落态）。
function setAnimatedViewVisibility(panel, visible) {
  if (!panel?.classList) return;
  const intent = viewVisibilityIntent({
    visible,
    hidden: panel.classList.contains("hidden"),
    exiting: panel.classList.contains("is-view-exiting")
  });
  // 同一区域的重复渲染只更新内容。入场/退场只属于可见性真正翻转的容器，
  // 因此左栏选会话、右栏刷新或另一栏换页都不会重播当前视图动效。
  if (intent === "settle") return;
  const timer = panel._motionExitTimer;
  if (timer) {
    window.clearTimeout(timer);
    panel._motionExitTimer = 0;
  }
  panel._motionSpring?.cancel?.();
  panel._motionSpring = null;
  panel.classList.remove("is-view-exiting");
  panel.dataset.motionPurpose = "continuity";
  panel.dataset.motionTrigger = "route-change";
  if (intent !== "enter") {
    if (intent !== "exit") return;
    panel.dataset.motionPhase = "exiting";
    panel.classList.add("is-view-exiting");
    let settled = false;
    let animation = null;
    const finish = () => {
      if (settled) return;
      settled = true;
      const current = panel._motionExitTimer;
      if (current) window.clearTimeout(current);
      panel._motionExitTimer = 0;
      animation?.cancel?.();
      if (panel._motionSpring === animation) panel._motionSpring = null;
      panel.classList.remove("is-view-exiting");
      panel.classList.add("hidden");
      panel.dataset.motionPhase = "idle";
    };
    animation = animateSpring(panel, "exit", [
      { opacity: 1, transform: "translateY(0)" },
      { opacity: 0, transform: "translateY(-6px)" }
    ]);
    panel._motionSpring = animation;
    animation?.finished?.then(finish).catch(() => {});
    panel._motionExitTimer = window.setTimeout(finish, MOTION_EXIT_MS);
    return;
  }
  panel.classList.remove("hidden");
  panel.dataset.motionPhase = "entering";
  if (!prefersReducedMotion()) {
    const animation = animateSpring(panel, "enter", [
      { opacity: 0, transform: "translateY(8px)" },
      { opacity: 1, transform: "translateY(0)" }
    ], { fill: "none" });
    panel._motionSpring = animation;
    animation?.finished?.then(() => {
      if (panel._motionSpring !== animation) return;
      animation.cancel?.();
      panel._motionSpring = null;
      panel.dataset.motionPhase = "idle";
    }).catch(() => {});
  } else {
    panel.dataset.motionPhase = "idle";
  }
}

// syncSessionChrome 强制“会话类页面不可见时不显示会话专属悬浮件”，
// 避免隐藏容器里的渲染把空态/加载更早/输入框带出来；对话页可见时
// 由 chatView 自行管理空态与历史按钮。会话页两种模式都在主区，
// composer 常驻，不再有按模式隐藏输入框的判据。
function syncSessionChrome() {
  if (!elements.composer) return;
  const conversationShown = state.conversationMode === "chat";
  // composer 的两条运行参数拉条是"下一回合"设置：本回合 running 时后端按
  // G0b/INV-G7 拒绝切换，因此把入口先锁上并说明原因，而不是让用户拖完再看失败提示。
  composerKnobs.setEnabled(!Boolean(client.current()?.chat?.running));
  if (!conversationShown) {
    elements["empty-state"].classList.add("hidden");
    elements["history-bar"].classList.add("hidden");
  }
}

const conversationView = createConversationView(elements.conversation, {
  copyText: value => navigator.clipboard.writeText(value),
  notify: showToast,
  editFork: async request => {
    const parentID = client.current()?.session?.id || "";
    if (!parentID) throw new Error("当前没有可编辑的会话");
    const result = await invoke("EditUserMessageAndFork", parentID, request);
    const childID = result?.child_session_id || result?.ChildSessionID || "";
    if (childID) await resumeSessionFromList(childID);
    else await refresh({ scroll: "bottom" });
    return result;
  },
  // 自动翻页（滚到顶的 sentinel）走**增量步长**，见 conversation-view.js 的
  // incrementalHistoryLimit：整窗翻页与旧窗口零重叠，用户读到的整页会消失。
  loadMore: options => loadOlderHistory(options),
  // 右侧全量用户输入索引：刻度数据面由 refreshInputIndex 推入，点击尚未加载
  // 的刻度时经本通道按页回读再定位（见 locateInputByReadBack；未装配时轮轴
  // 只提示，不静默空转）。
  locateInput: locateInputByReadBack,
  loadResultRef: async (ref, offset, limit) => {
    try {
      return await invoke("ToolResultContent", ref, offset, limit);
    } catch (error) {
      showToast(error);
      throw error;
    }
  },
  resultPageLimit: 12000
});
// editQueue 是**编辑队列**（queued 态）的前端本地 store：运行中按 Enter 进来的输入停
// 在这里——可排序、可退回编辑、可删除，全程不打后端；点发送键才整批 commit 进就绪
// 队列。它是队列区第一段的唯一事实源（见 edit-queue.js）。
const editQueue = createEditQueue();
const chatView = createChatView(elements, conversationView, { editQueue });
// 轨迹视图（对话区「轨迹」子页）：Network 风格响应日志。数据从权威
// Snapshot.conversation 派生（buildTrajectory，先分类响应类型再投影轨迹），
// 本地过滤/展开/滚动状态只存前端，不进入 Snapshot。
const trajectoryView = createTrajectoryView(elements.trajectory, {
  copyText: value => navigator.clipboard.writeText(value),
  notify: showToast,
  loadResultRef: async (ref, offset, limit) => {
    try {
      return await invoke("ToolResultContent", ref, offset, limit);
    } catch (error) {
      showToast(error);
      throw error;
    }
  },
  resultPageLimit: 12000,
  onFilterChange: kind => { state.trajectoryFilter = kind; },
  loadMore: () => loadOlderHistory()
});
// 性能追踪钩子：渲染进程可观测指标（DOM/JS heap/渲染耗时）与后端快照
// 载荷对照，10s 轮询。用户口径（2026-10-31）删掉了顶栏那一串读数，所以徽标
// 不再落 DOM——数据照采，改从 window.__seelexPerf 取（控制台里 :badge 仍在）。
const perfHooks = createPerfHooks({
  getStats: async () => {
    try { return await invoke("PerfStats"); }
    catch (error) {
      // D21：PerfStats 现在会 reject（装配缺席时它在锁里 panic 之前的样子是"卡住"）。
      // 轮询每 10s 一次，不弹 toast 刷屏；但控制台留一行原因——"徽标一直不动"从此有据可查。
      console.warn("性能读数不可用：", error?.message || error);
      return null;
    }
  },
  onError: showToast
});
perfHooks.start();
window.__seelexPerf = perfHooks;
// 会话新鲜度诊断角标：事件/增量/刷新/缺口/补取/缓冲计数（定位同视图内容
// 不及时；纯诊断，不参与业务状态）。同上，只在 window.__seelexLiveDiag 里取。
const liveDiag = createLiveDiag();
window.__seelexLiveDiag = liveDiag;

// 仅探针构建可见性角标（app-version 文本以 "probe-" 开头）：把 live-diag 挂进
// 标题栏拖拽区，供 Computer Use 不开 DevTools 就能读事件是否到达并投影。
// 用户可在「设置 → 应用 → 调试」关闭挂载；诊断对象本身仍留在 window.__seelexLiveDiag。
// 幂等：已挂不重插，关闭时只移除 DOM，不销毁计数器。
function mountLiveDiagProbe() {
  const version = elements["app-version"]?.textContent || "";
  const probeBuild = isLiveDiagProbeBuild(version);
  const section = elements["live-diag-probe-setting-section"];
  const checkbox = elements["live-diag-probe-enabled-setting"];
  let preference = null;
  try {
    preference = localStorage.getItem(LIVE_DIAG_PROBE_STORAGE_KEY);
  } catch {
    // WebView 禁用了存储时仍按默认显示，不能让设置读取反过来藏掉探针。
  }
  const visible = liveDiagProbeVisible(version, preference);
  section?.classList.toggle("hidden", !probeBuild);
  if (checkbox) {
    checkbox.checked = visible;
    checkbox.disabled = !probeBuild;
  }
  if (!visible) {
    liveDiag.badge.remove();
    return;
  }
  const host = document.querySelector(".titlebar-drag");
  if (!host || liveDiag.badge.parentElement === host) return;
  host.appendChild(liveDiag.badge);
}

elements["live-diag-probe-enabled-setting"]?.addEventListener("change", event => {
  const visible = Boolean(event.target.checked);
  try {
    localStorage.setItem(LIVE_DIAG_PROBE_STORAGE_KEY, visible ? "on" : "off");
  } catch {
    // 存储失败时仍立即应用本次显隐；下次启动回到默认显示。
  }
  mountLiveDiagProbe();
});

// 交互模式：控制是否激励 Agent 在对话中主动输出融入正文的 seelex-html 沙盒可视化内容。
// 本地存储保存用户偏好；宿主支持 SetInteractiveMode 时立即同步到后端提示词层。
function readStoredInteractiveMode() {
  try {
    return parseInteractiveMode(localStorage.getItem(INTERACTIVE_MODE_STORAGE_KEY));
  } catch {
    return false;
  }
}

async function applyInteractiveMode(enabled, { silent = false } = {}) {
  const on = Boolean(enabled);
  const checkbox = elements["interactive-mode-enabled-setting"];
  const status = elements["interactive-mode-status"];
  if (checkbox) checkbox.checked = on;
  try {
    const api = bridgeAPI();
    if (api && typeof api.SetInteractiveMode === "function") {
      await api.SetInteractiveMode(on);
      if (status) status.textContent = on ? "已开启：Agent 将更积极地输出沙盒可视化内容" : "";
    } else if (status && !silent) {
      status.textContent = on ? "已保存偏好（重启或连接后端后生效）" : "";
    }
  } catch (error) {
    if (status) status.textContent = `同步失败：${error?.message || String(error)}`;
  }
}

function mountInteractiveModeSetting() {
  const on = readStoredInteractiveMode();
  const checkbox = elements["interactive-mode-enabled-setting"];
  if (checkbox) checkbox.checked = on;
  if (on) void applyInteractiveMode(true, { silent: true });
}

elements["interactive-mode-enabled-setting"]?.addEventListener("change", event => {
  const on = Boolean(event.target.checked);
  try {
    localStorage.setItem(INTERACTIVE_MODE_STORAGE_KEY, on ? "on" : "off");
  } catch {
    // 存储失败时仍尽量同步本次运行态。
  }
  void applyInteractiveMode(on);
});

// 顶栏即标题栏（exe 走 Wails `Frameless`，系统标题栏已经整条不存在）：
// 最小化 / 最大化-还原 / 关闭三个键由 UI 自己提供，接线与"最大化↔还原"的
// 图形状态都在 window-controls.js 里。没有 Wails 窗口运行时（浏览器预览）时
// 三个键保持 hidden，不出现点了没反应的假按钮。
function bindWindowControls() {
  const controls = createWindowControls({
    controls: elements["window-controls"],
    min: elements["window-min"],
    max: elements["window-max"],
    close: elements["window-close"],
    desktop: window.runtime
  });
  controls.bind();
  // 系统标题栏的老习惯：双击标题栏空白处 / 品牌位 = 最大化 / 还原（排除右侧动作区与按钮）。
  bindTitlebarDoubleClick(
    document.querySelector(".topbar") || document.querySelector(".titlebar-drag"),
    controls.toggleMaximise,
    document.querySelector(".brand")
  );
  return controls;
}
const client = createGUIClient({
  loadSnapshot: () => invoke("Snapshot"),
  onSnapshot: (snapshot, options) => {
    // 权威快照已经包含全部正文；丢弃 cadence 中尚未提交的旧帧，避免基线之后
    // 又被一帧更旧的流式快照覆盖。
    streamCadence.reset();
    // 「工具名 → 权限组」目录随快照整份下发（进程级，与 permission_profiles 同层）：
    // 每次快照重设一次（幂等），工具图标的权限组判定全靠它（tool-permission-icon.js）。
    setToolPermissionGroups(snapshot?.runtime?.tool_permission_groups);
    if (Array.isArray(snapshot?.runtime?.agent_profiles)) {
      setAgentProfiles(snapshot.runtime.agent_profiles);
    }
    // 视图会话切换 = Bridge 重建订阅：宿主侧 ack 游标随新订阅从 0 重计，
    // 渲染层的待发回执水位也必须跟着复位，否则旧会话的高水位会把新订阅的
    // 回执吞掉（seq <= ackPendingSeq 直接 return），Bridge 误判渲染层落后并
    // 反复重推同一批事件。
    const sessionID = snapshot?.session?.id;
    const isRunning = Boolean(snapshot?.chat?.running);
    if (sessionID !== lastViewSessionID) {
      // 切走时把上一个视图会话的实时事实收回 idle：视图会话的增量不会投递给
      // 别的订阅，而 split 形态的目录行不带状态事实（driver_deps.go 只填
      // ID/Name/UpdatedAt）——不收回就会把上一会话的蓝点/黄点永久挂在后台行上。
      clearLiveSessionStatus(lastViewSessionID);
      if (lastViewSessionID) {
        uiViewLRU.onPushIdle(lastViewSessionID);
      }
      lastViewSessionID = sessionID;
      resetAckWatermark();
      if (sessionID) {
        uiViewLRU.attach(sessionID, { fromCursor: uiViewLRU.cursorOf(sessionID), active: isRunning });
      }
      // 门禁进度按会话路由投递：跟着视图走的那条进度条属于上一个会话的压缩，
      // 切过来还挂着就是把别的会话的压缩说成当前会话的。权威快照随后重绘徽标。
      dropCompactionProgress();
    } else if (options?.baseline) {
      // 同 id 重订阅：新订阅 delivery_seq 从 1 重计，待发回执水位也要复位；
      // 否则旧高水位会把新订阅的回执一直吞掉（seq <= ackPendingSeq）。
      resetAckWatermark();
      if (sessionID) {
        uiViewLRU.attach(sessionID, { fromCursor: uiViewLRU.cursorOf(sessionID), active: isRunning });
      }
    }
    if (sessionID) {
      if (isRunning) {
        uiViewLRU.onPushActivity(sessionID);
      } else {
        uiViewLRU.onPushIdle(sessionID);
      }
    }
    render(snapshot, options);
  },
  onIncremental: handleIncremental,
  // 缺口增量补取：宿主从重放窗口按 delivery_seq 补事件，补不齐才重拉快照。
  replay: sinceSeq => invoke("ReplayEvents", sinceSeq),
  // Durable recovery reads the sessiond message event source after the last
  // applied source_seq. This survives hub restart and replay-window eviction.
  sessionEvents: (sessionID, afterSeq, limit) => invoke("SessionEvents", sessionID, afterSeq, limit, null),
  // 应用回执：告诉宿主哪些序号已经落地，宿主因此不必用轮询猜自己漏没漏事件。
  onApplied: reportAppliedEvents,
  // 终态兜底的可见面（M4）：回合已收尾、主动对账后权威投影仍未收编本轮行时，
  // 把状态说给人听，不再无限 Loading。文案按 rowsVisible（overlay 此刻是否仍
  // 拿着本轮正文）分叉——内容正在界面上时说"未同步"是假话（QA 2026-11-13
  // 发现 3）；两个分支都承认"稍后会自动补齐"（本轮 QA 实测内容 30-50s 后迟到
  // 自行恢复，只叫用户重开会话同样与实际不符）。
  onTurnUnsettled: ({ turnID, rowsVisible }) => {
    const turn = turnID || "";
    const message = (rowsVisible
      ? `回合 ${turn} 已结束：这轮内容正在界面上（实时投影），权威投影还没收编——存储已落盘，稍后会自动落定；若没有，重开会话即可看到`
      : `回合 ${turn} 已结束，内容尚未同步到界面——存储已落盘，稍后会自动补齐；若没有，重开会话即可看到`).trim();
    if (!rowsVisible) showToast({ message });
  },
  onDiag: stats => liveDiag.update(stats),
  // 板级事实（@board）：别的会话被删除/淘汰时，本前端的会话条目与目录要收敛；
  // Worker 完工广播（dot.board.worker_settled）实时刷新当前 Dot 的右栏看板与未读红点。
  onBoardEvent: payload => {
    if (!payload || typeof payload !== "object") return;
    if (payload.kind === "deleted" && payload.session_id) {
      uiViewLRU.detach(payload.session_id, { reason: "deleted" });
      refresh({ scroll: false }).catch(showToast);
    }
    // hub 的状态事实账本变了（F4）：后台会话跑完/失败/开始跑，目录行的事实随之
    // 变化。广播只带"哪些会话变了"，权威事实仍在 session.list 行里——这里只重拉
    // 快照，不从广播载荷推状态（不新增第二份事实通道）。
    if (payload.kind === "sessions.changed") {
      refresh({ scroll: false }).catch(showToast);
      if (document.documentElement.dataset.workspaceMode === "dots") {
        const currentDot = (dotPanelDots || []).find(entry => entry?.id === dotPanelSelectedID);
        if (currentDot) syncDotPanels(currentDot).catch(() => {});
      }
      if (isDotConversationSession(currentActiveSessionID())) {
        syncDotTaskStrip(true).catch(() => {});
      }
    }
    if (payload.kind === "dot.board.worker_settled" ||
        payload.kind === "dot.board.dispatched" ||
        payload.kind === "dot.board.cancelled") {
      const currentDot = (dotPanelDots || []).find(entry => entry?.id === dotPanelSelectedID);
      if (currentDot) syncDotPanels(currentDot).catch(() => {});
      syncDotTaskStrip(true).catch(() => {});
      refresh({ scroll: false }).catch(showToast);
    }
    if (payload.kind === "prompt.optimize.delta") {
      handlePromptOptimizeStreamDelta(payload);
    }
  },
  onError: showToast
});
const bindRuntimeEvents = createRuntimeEventBinder({ client, onError: showToast });

// reportAppliedEvents 回报渲染层实际应用到的 delivery_seq（C4）。事件密集期按
// 150ms 尾随合并：每条事件一次跨进程往返太贵，而宿主判定"没收到回执"的延迟
// 更长（Bridge.eventResendDelay），正常投递不会被误判成丢失。宿主已关闭时回执
// 失败静默忽略——回执是尽力而为的确认，不是业务命令。
let ackTimer = null;
let ackPendingSeq = 0;
let lastViewSessionID = null;

function resetAckWatermark() {
  if (ackTimer !== null) {
    window.clearTimeout(ackTimer);
    ackTimer = null;
  }
  ackPendingSeq = 0;
}

const uiViewLRU = createUIViewLRU({
  onAttach: (nodeID, { fromCursor }) => {
    if (typeof bridge()?.ViewAttach === "function") {
      invoke("ViewAttach", nodeID, fromCursor).catch(() => {});
    }
  },
  onAck: (nodeID, { appliedSeq }) => {
    if (typeof bridge()?.CursorAck === "function") {
      invoke("CursorAck", nodeID, appliedSeq).catch(() => {});
    }
  },
  onDetach: (nodeID) => {
    if (typeof bridge()?.ViewDetach === "function") {
      invoke("ViewDetach", nodeID).catch(() => {});
    }
  }
});

function reportAppliedEvents(seq) {
  if (!seq || seq <= ackPendingSeq) return;
  ackPendingSeq = seq;
  if (lastViewSessionID) {
    uiViewLRU.onPushActivity(lastViewSessionID, { seq });
  }
  if (ackTimer !== null) return;
  ackTimer = window.setTimeout(() => {
    ackTimer = null;
    invoke("AckEvents", ackPendingSeq).catch(() => {});
  }, 150);
}
// 文件预览（资源页详情位的唯一编辑器）：树点击由 page-files.js 分发
// OPEN_FILE_PREVIEW_EVENT → 本文件的监听转调 openFilePreview → 后端读取受控字节
// （containment/敏感过滤/上限在 workspace 层保证）→ 按类型分派渲染。
// 容器是「多文件详情」：每个文件一枚上标 chip + 一个独立面板；最后一个 chip
// 关闭（容器为空）时回调 onEmpty → 抽屉收起。
//
// 编辑面（Ctrl+S 保存，见 file-preview.js）：writer 是落盘通道，confirmSave 是
// 「还有未保存内容」时的保存选择弹窗。落盘后的 git 状态读面归 Git 页；app.js
// 不再持有旧资源管理器三面板的刷新链（R9 删除）。
const filePreviewController = createFilePreviewController({
  view: elements["file-preview-view"],
  tabsHost: elements["file-preview-tabs"],
  loader: async (entry, kind, limit) => invoke("WorkspaceFileContent", entry.path, limit),
  writer: async (entry, text) => {
    // 工作区切换守卫：面板里的文件属于打开它的那个工作区。切换后若还拿着旧面板
    // 保存，同样的相对路径会落到新工作区里的另一个文件上——静默覆盖别人的文件是
    // 最不可接受的失败面，因此宁可显式拒绝（重新打开该文件即恢复可保存）。
    const currentRoot = client.current()?.current_workspace?.root_path || "";
    if (previewRoot && currentRoot && currentRoot !== previewRoot) {
      throw new Error("工作区已切换，请重新打开该文件后再保存");
    }
    return invoke("WorkspaceWriteFile", entry.path, text);
  },
  confirmSave: confirmPreviewSave,
  // 文件详情 chip 的「看 diff」入口（H1）：chip 只转交路径，补丁由下面唯一的
  // openDiffModal → loadDiffInto（Bridge.WorkspaceDiff + diff-view.js）负责。
  // diffPaths 就是 WORKSPACE_CHANGES_EVENT 维护的活集合：只有确有未提交改动的
  // 路径才出入口（没改动不出一个点了没反应的按钮）。
  diffPaths: () => changedPaths,
  onDiff: path => openDiffModal([{ path }], `改动：${path}`),
  onNotice: message => showToast(message),
  onError: showToast,
  // office 文档不在 Seelex 内预览：面板上的唯一动作是把**工作区相对路径**交给
  // 宿主，由 plugins/office 的打开脚本选套件并起可见窗口（与 $open 技能同一实现）。
  // 前端不发绝对路径、不自己探测套件。工作区切换守卫与保存面同一条口径：
  // 同一个相对路径在新工作区里是另一个文件，宁可显式拒绝。
  openOffice: path => {
    const currentRoot = client.current()?.current_workspace?.root_path || "";
    if (previewRoot && currentRoot && currentRoot !== previewRoot) {
      return Promise.reject(new Error("工作区已切换，请重新打开该文件后再用 Office 打开"));
    }
    return invoke("OpenWorkspaceFile", path);
  },
  onEmpty: () => closeFilePreview()
});
let previewPaneOpen = false;
let previewPanesHidden = false;
// previewCollapsed = 详情抽屉收成竖轨（资源页详情位里退成 28px 列）。
let previewCollapsed = false;
let previewRoot = "";
// reviewAppliedKey 是最近一次**已应用**的「请 GUI 打开这些待审阅文件」召唤（会话 ID +
// request_id，见 review-request.js）。同一个 key 再次到达 = 同一份快照的补放：不再开
// tab、不抢当前文件（契约 dto.ReviewRequest 的"补放"口径）。用户关掉抽屉后它保持不动，
// 因此"人可忽略、可撤销"这件事是**结构性**的——不靠额外状态，只靠这个水位不被回退。
let reviewAppliedKey = "";
elements["file-preview-close"].addEventListener("click", closeFilePreview);
elements["file-preview-hide-panes"].addEventListener("click", togglePanesHidden);
// 「收起详情，让出内容页」：抽屉收成竖轨（内容页独占），竖轨本身是展开入口。
elements["file-preview-collapse"].addEventListener("click", togglePreviewCollapsed);
elements["file-preview-rail"].addEventListener("click", togglePreviewCollapsed);
// promptLayersCache 是轨迹视图"前缀注入"的本地缓存（后端 PromptLayers
// 桥接数据，不进 Snapshot；打开轨迹子页时刷新）。
let promptLayersCache = null;
// 账户栏的最近一次 runtime：供应商切换是纯前端视图切换，不必为它再拉一份快照。
let lastAccountsRuntime = {};
let composerDirty = false;
// composerStash / composerSessionID：输入框正文按会话归属的本地留存表与"当前
// 归属的视图会话"（规则见 composer-input.js composerViewSwitch）。留存表只装
// 未发送正文（有上限），因此切走再切回来时属于该会话的字还在，而它绝不会跟着
// 视图跑到别的会话去被提交。
let composerStash = new Map();
let composerSessionID = "";
// composerComposing 跟踪输入法合成态（compositionstart/end）：合成中的 Enter
// 是确认候选词，不是发送。
let composerComposing = false;
// composer 的运行参数分两处：思考强度（"想多深"）贴发送键，循环次数（"跑多少轮"）
// 落在运行状态弹窗里（含「无限循环」勾选）。各自只改自己那一项，另一项一个字都不动。
// 原先还有一个 Effort 档位拉条（一次同时设置这两条读数的"预设"），已从 composer
// 下线：档位只经 `/effort` 命令切换，SwitchEffort 仍是 prompt 层 / plan 策略 /
// ReAct 预算的唯一入口，界面不再有一个能同时改两项的滑杆。
// 运行守卫与档位同一条（视图会话 running 时后端拒绝），所以两条一起上锁（含勾选）。
const composerKnobs = createComposerKnobs({
  reasoning: {
    root: elements["reasoning-effort-control"],
    input: elements["reasoning-effort-range"],
    output: elements["reasoning-effort-value"]
  },
  loop: {
    root: elements["loop-limit-control"],
    input: elements["loop-limit-range"],
    output: elements["loop-limit-value"]
  },
  infinite: {
    checkbox: elements["loop-limit-infinite"]
  },
  setReasoningEffort: async value => {
    const applied = await invoke("SetReasoningEffort", value);
    await refresh({ scroll: false });
    if (isTrajectoryMode()) refreshPromptInjection();
    return applied;
  },
  setLoopLimit: async limit => {
    const applied = await invoke("SetLoopLimit", limit);
    await refresh({ scroll: false });
    return applied;
  },
  onError: showToast
});

// bridge()/invoke() 只是 bridge-api.js 的转发壳：Bridge 取法与"方法不存在即失败"
// 的判据只有一份（页面模块从同一模块取同一实现），这里不写第二份。
function bridge() {
  return bridgeAPI();
}

async function invoke(method, ...args) {
  return invokeBridge(method, ...args);
}

function showToast(error) {
  elements.toast.textContent = error?.message || String(error);
  elements.toast.classList.remove("hidden");
  window.clearTimeout(showToast.timer);
  showToast.timer = window.setTimeout(() => elements.toast.classList.add("hidden"), 4200);
}

// ── 用户消息随行图片的缩略图读取口 ───────────────────────────────
// 消息里只留 ref（字节不进快照/transcript），缩略图由这里按 ref 读回：会话归属取
// **视图会话**——图片属于它被发送的那个会话，读到别的会话只会 404，所以宁可让
// 读失败也不要串会话。
//
// 注册一次即全局生效（message-images.js 持有这个口）；读取结果在那边按 ref 缓存，
// 重渲染不会重复打 RPC。
registerMessageImageLoader(async ref => {
  const sessionID = String(elements.conversation?.dataset?.sessionId || client.current()?.session?.id || "");
  if (sessionID === "" || !ref) throw new Error("会话未就绪");
  return invoke("ComposerImageData", sessionID, ref);
});

// 点缩略图 = **先在应用内看原图**（2026-12-04 修：之前唯一的路径是"交系统默认
// 查看器打开"，而它要求主机绝对路径——split 形态刻意不下发，于是剪贴板图点开
// 必然失败）。应用内查看只需要渲染层手里已有的可显示字节：这里的 <img> 已经由
// message-images.js 用 media.read 读回的 data URL 注水；还没有注水完成时退回
// 宿主动作（宿主不支持就如实报错）。
// 事件委托挂在对话区容器上：消息行会被 keyed 复用/重建，逐行绑事件会漏。
elements.conversation.addEventListener("click", async event => {
  const open = event.target?.closest?.("[data-message-image-open]");
  if (!open) return;
  event.preventDefault();
  const sessionID = String(elements.conversation?.dataset?.sessionId || client.current()?.session?.id || "");
  const ref = String(open.dataset.messageImageOpen || "");
  if (sessionID === "" || ref === "") return;
  const image = open.querySelector?.("[data-message-image]");
  const src = String(image?.src || "");
  if (src !== "") {
    openImageViewer({
      src,
      name: String(image?.alt || "消息图片"),
      alt: String(image?.alt || "消息图片"),
      onOpenExternal: () => invoke("OpenComposerImage", sessionID, ref),
      onExternalError: error => showToast(error)
    });
    return;
  }
  try { await invoke("OpenComposerImage", sessionID, ref); }
  catch (error) { showToast(error); }
});

function renderBranchOrigin(snapshot) {
  const host = elements["branch-origin"];
  if (!host) return;
  const origin = branchOriginModel(snapshot?.session?.forked_from, snapshot?.sessions || []);
  if (!origin) {
    host.classList.add("hidden");
    host.replaceChildren();
    return;
  }
  host.classList.remove("hidden");
  host.innerHTML = `<span class="branch-origin-mark" aria-hidden="true">${icon("branch", 14)}</span>
    <span>从 <strong>${escapeHtml(origin.parentName)}</strong> 分叉</span>
    <button type="button" class="branch-origin-return" data-return-parent="${escapeHtml(origin.parentID)}" aria-label="${escapeHtml(origin.returnLabel)}">返回父会话</button>`;
}

elements["branch-origin"]?.addEventListener("click", async event => {
  const button = event.target.closest?.("[data-return-parent]");
  if (!button || button.disabled) return;
  button.disabled = true;
  try {
    await resumeSessionFromList(button.dataset.returnParent || "");
  } finally {
    button.disabled = false;
  }
});

async function refresh(options = {}) {
  return client.refresh(options);
}

// markComposerEdited 记录一次本地编辑：置脏并按需防抖落盘。程序化写入
// （召回排队消息、接受建议）之后也要走它，否则这些内容会被当成"没编辑过"。
// 顺带重画草稿区的引用 chip 条（J-1b）：正文每次变化都从正文重新识别引用，
// 于是 `@文件` / `+` / 拖拽三个入口落进草稿后都自动长出一枚同样的 chip。
function markComposerEdited() {
  composerDirty = true;
  renderComposerFileRefs();
}

// syncComposerSession 在整份快照渲染时把「输入框正文 ↔ 视图会话」对齐：正文按
// 会话归属（规则集中在 composer-input.js `composerViewSwitch`）。
//
// 存在理由（用户报告）：一个会话运行中（A），用户在它的输入框里写了插话、或撤回
// 了一条排队消息，接着切到一个**没在运行**的会话（B）继续干活。此前输入框正文不
// 按会话归属，A 的字跟着视图留在框里，于是按 Enter 时它被当成 B 的内容提交出去
// （`composerSubmitPlan` 只认当前视图会话）——"运行中会话污染了空闲会话的输入框
// 内容提交"。同一处脏位还会挡住 B 自己的草稿回填（`shouldRestoreDraft` 要求非脏），
// 于是 B 的输入框显示的反而是 A 的字。
//
// 只在会话 ID 真的变了时动手（同一会话的整份渲染/事件密集期是 no-op），且必须
// 先于 restoreComposerDraft：归属清楚之后，草稿会话的正文回填才有正确的脏位前提。
function syncComposerSession(snapshot) {
  const sessionID = snapshot?.session?.id || "";
  const result = composerViewSwitch({
    fromSessionID: composerSessionID,
    toSessionID: sessionID,
    current: elements.prompt.value,
    dirty: composerDirty,
    stash: composerStash
  });
  composerStash = result.stash;
  if (!result.switched) {
    editQueue.setSession(sessionID);
    return;
  }
  composerSessionID = sessionID;
  composerDirty = result.dirty;
  // 编辑队列按会话分桶隔离：切走会话时保留原会话的待提交条目，不跨会话串台。
  editQueue.setSession(sessionID);
  chatView.renderQueue();
  if (elements.prompt.value !== result.text) {
    elements.prompt.value = result.text;
    resizePrompt();
    // 正文换了会话：草稿 chip 条跟着换（否则会留下上一个会话的引用 chip）。
    renderComposerFileRefs();
  }
  // 正文换了归属：上一个会话的内联建议（命令/插件/技能候选，以及文件引用候选）已不适用。
  hideInlineSuggestions();
  // 图片附件同理且**更强**：字节已经落在上一个会话的媒体分区、也已经在它的随图
  // 队列里（那是真事实，前端擦不掉）。把缩略图留在框里只会让用户以为它属于新会话，
  // 所以这里清掉 UI 列表；图仍会随上一个会话的下一次请求送到模型。
  clearComposerAttachments();
  // 文档同理：字节已经在该会话的文档分区里，chip 不能留在新会话的输入框上。
  clearComposerDocuments();
  // 解析中骨架同理：在飞上传的会话校验会挡住回填，这里先把占位撤掉。
  clearComposerPendingAttachments();
}

// restoreComposerDraft 在整份快照渲染时把后端恢复的草稿正文回填输入框：
// 仅在"没有本地未落盘输入"（未聚焦、非脏）时才回填，避免后端旧副本覆盖
// 用户刚敲的内容（判据集中在 composer-input.js）。
function restoreComposerDraft(snapshot) {
  if (!shouldRestoreDraft({
    draft: Boolean(snapshot?.session?.draft),
    snapshotComposer: snapshot?.session?.composer,
    current: elements.prompt.value,
    focused: document.activeElement === elements.prompt,
    dirty: composerDirty
  })) return;
  elements.prompt.value = snapshot.session.composer;
  resizePrompt();
  renderComposerFileRefs();
  elements.prompt.setSelectionRange(elements.prompt.value.length, elements.prompt.value.length);
}

// composerDraftPageText 已撤回：未发送输入不再作为页面 context 里的草稿行出现
// （draft 语义改由「未完成会话」承担）。保留该函数只为调用点稳定，恒返回空串。
function composerDraftPageText() {
  return "";
}

// renderConversationSurface 是对话区渲染 + 对话签名写回的**唯一出口**（D3）。
//
// 背景（2026-12-10 W3）：签名 memo（state.lastConversationSignature）此前只在整页
// render() 里写回；增量（renderIncremental）、流式（renderStreamPhase）、模式激活
// （applyConversationMode）三条路径渲染完不写 → 一次流式回合之后，下一次整份快照
// 签名必然"对不上"，整页对话模型重算一遍（"发一条消息整页闪一下"的第二个来源）。
//
// 判据（唯一实现）：四条路径都经过这里；渲染完成后在这里写回签名。
// skipWhenUnchanged=true（整页快照）时签名与上一帧一致就跳过整份对话重渲。
// 返回 null 表示"签名一致、没渲染"（调用方据此跳过索引/轨迹的重建）。
function renderConversationSurface(snapshot, { mode = "auto", page = false, skipWhenUnchanged = false, phase = "" } = {}) {
  const signature = conversationRenderSignature(snapshot);
  if (skipWhenUnchanged && signature === state.lastConversationSignature) {
    state.renderSkippedByIdempotent = (state.renderSkippedByIdempotent || 0) + 1;
    return null;
  }
  const resuming = Boolean(state.resumingSessionID);
  const streamPhase = phase || streamCadence.phase();
  const rendered = page
    ? chatView.render(snapshot, mode, resuming, composerDraftPageText(snapshot), streamPhase)
    : chatView.renderConversation(
      snapshot.conversation || [],
      snapshot.chat || {},
      mode,
      snapshot.has_more_history,
      snapshot.session?.status === "restoring",
      resuming,
      composerDraftPageText(snapshot),
      snapshot.task?.context_compactions || [],
      snapshot.conversation_revision || 0,
      streamPhase,
      { snapshot }
    );
  state.lastConversationSignature = signature;
  if (rendered) {
    publishConversationProbe(rendered);
    // 对话页指引：消息渲染后做一次幂等 pass，把能解析到插件的 `$skill` 包成
    // button.chat-skill-chip（解析依据与技能页相同，只读 runtime.plugins）。
    // 已包裹 / code / pre / a 内的节点由 decorateSkillChips 自己排除，重复调用不叠加。
    decorateSkillChips(elements.conversation, client.current()?.runtime);
  }
  return rendered;
}

function render(snapshot, options = {}) {
  const started = performance.now();
  // 输入框正文先按会话归属对齐，再谈回填（顺序见 syncComposerSession）。
  syncComposerSession(snapshot);
  restoreComposerDraft(snapshot);
  // 实时事实先落表：冷恢复/重拉时 chat.running 已在快照里，但视图会话不会收到
  // 目录刷新（后端 publishSessionStateChanged 对视图会话提前返回），不先写这一笔
  // 行首点就会停在 idle。目录行随后读取时拿到的是本次刷新的最新值。
  syncLiveSessionStatus(snapshot);
  renderSessions(snapshot.sessions || [], snapshot.session || {}, snapshot.capabilities || {}, snapshot.session_workspaces || {}, snapshot.workspaces || []);
  renderBranchOrigin(snapshot);
  renderProject(snapshot);
  renderRuntime(snapshot.runtime || {});
  renderPlugins(snapshot.runtime || {});
  renderAccounts(snapshot.runtime || {});
  // append-only 幂等校验（2026-11-14 用户裁决）：对话区签名与上一帧一致时
  // 跳过对话区/轨迹/索引的整份重渲——refresh 拉回的快照内容一致时重渲一遍
  // 纯属浪费（"插入一次就刷新一次组件"的实感来源）。其它面板各自按**输入签名**
  // 幂等（见 writePanelHTML），不再"宁可多跑不可漏画"地整份重写。对话面一变即恢复渲染。
  const conversationRender = renderConversationSurface(snapshot, {
    mode: options.scrollMode,
    page: true,
    skipWhenUnchanged: true
  });
  const conversationUnchanged = conversationRender === null;
  if (!conversationUnchanged) refreshInputIndex(snapshot);
  if (!conversationUnchanged) renderTrajectory(snapshot);
  refreshPlanDetailData(snapshot);
  // 代理树 / swarm 左页与右栏页面同源同帧：同一份 snapshot 投影，不自己订阅事件。
  syncAgentTree(snapshot);
  // 目标详情的只读输入（governance + 最近用户输入）必须每帧推进：它的旧写入口
  // renderGoal 随旧面板在 R9 删除，这里不推进，弹窗就会打开成空的。
  syncGoalProjection(snapshot);
  renderScheduledTaskPanel(snapshot.runtime || {});
  renderSelectedPluginSkills(snapshot.runtime || {});
  renderRightOverview(snapshot);
  renderInteraction(snapshot.interaction);
  // J-2：agent 请求打开的待审阅文件（会话作用域的可重放状态，随快照到达）。放在这里
  // 而不是增量分支——后端按整份快照事件发布（见 application/core/review_files.go），
  // 前端只需在快照渲染时按 request_id 幂等地补放一次（见 applyReviewRequest）。
  applyReviewRequest(snapshot);
  syncSessionChrome();
  // masteragent 工作台（2026-11-21）：当前会话是某个 master 会话时，主区顶部挂
  // 任务进程条（拉取在 syncDotTaskStrip 内部节流；非 master 会话收起）。
  void syncDotTaskStrip();
  // 限高滚动块刚被重绘：补一次边缘阴影（增量/滚动期间由委托监听维护）。
  refreshScrollShadows();
  // 右栏页面模块的唯一数据入口：页面不各自订阅事件流、不建第二份快照状态，
  // 只在 openPage 后由这里把同一份快照推给已挂载的页面（契约见 right-pages.js）。
  // mainSessionID 是主会话血缘（cachedParentSessionID 或当前树根）：子代理页在
  // 子会话上首次挂载（刷新/重开右栏）时靠它提供“回到主会话”入口（page-subagent.js）。
  rightPages.setModel({
    snapshot,
    mainSessionID: String(cachedParentSessionID || findMainSessionID(lastAgentTree) || "").trim()
  });
  perfHooks.markRender(performance.now() - started);
}

// CONVERSATION_INCREMENTAL_KINDS 是唯一一组会重绘对话尾、排队条和 composer
// 控制面的增量事件。chat.changed 必须在这里：它虽然只替换 ChatState，但
// running/queued_count 的每个方向都会改变用户当下能看到的运行反馈。
const CONVERSATION_INCREMENTAL_KINDS = new Set([
  "turn.started", "item.delta", "message.added", "message.delta",
  "tool.started", "tool.completed", "chat.changed", "submission.pending"
]);

function renderIncremental(snapshot, kind, payload, options = {}) {
  if (!snapshot) return;
  const started = performance.now();
  if (CONVERSATION_INCREMENTAL_KINDS.has(kind)) {
    renderConversationSurface(snapshot, {
      mode: "auto",
      phase: options.streamPhase || streamCadence.phase()
    });
    chatView.renderControls(snapshot, Boolean(state.resumingSessionID));
    renderTrajectory(snapshot);
    // 新用户输入会多出一条索引刻度（助手增量不动索引），按指纹去重后拉取。
    if (kind === "message.added") refreshInputIndex(snapshot);
    if (kind !== "message.delta" && kind !== "item.delta" && kind !== "chat.changed" && kind !== "submission.pending") {
      renderProject(snapshot);
    }
    // 会话类页面不可见时强制隐藏会话专属悬浮件（空态/加载更早/输入框）。
    syncSessionChrome();
    perfHooks.markRender(performance.now() - started);
    return;
  }
  if (kind === "runtime.changed") {
    renderRuntime(snapshot.runtime || {});
    renderPlugins(snapshot.runtime || {});
    renderAccounts(snapshot.runtime || {});
    refreshPlanDetailData(snapshot);
    syncAgentTree(snapshot);
    renderScheduledTaskPanel(snapshot.runtime || {});
    renderSelectedPluginSkills(snapshot.runtime || {});
    renderProject(snapshot);
    renderRightOverview(snapshot);
    // 轨迹子页激活时刷新前缀注入层（effort/skill/插件等可能已变化）。
    if (isTrajectoryMode()) refreshPromptInjection();
    return;
  }
  if (kind === "task.changed") {
    refreshPlanDetailData(snapshot);
    syncAgentTree(snapshot);
    renderRightOverview(snapshot);
    // 任务级变更可能带动激活 skill 变化；轨迹子页激活时刷新前缀注入层。
    if (isTrajectoryMode()) refreshPromptInjection();
    return;
  }
  if (kind === "board.changed") {
    refreshPlanDetailData(snapshot);
    syncAgentTree(snapshot);
    renderRightOverview(snapshot);
    return;
  }
  if (kind === "compaction.progress") {
    applyCompactionProgress(payload);
    repaintCompactionStatus();
    perfHooks.markRender(performance.now() - started);
    return;
  }
  if (["subagent.changed", "subagent.tool.started", "subagent.tool.completed"].includes(kind)) {
    refreshPlanDetailData(snapshot);
    syncAgentTree(snapshot);
    if (activeNodeDetailKey) refreshOpenNodeDetail();
    renderRightOverview(snapshot);
    return;
  }
  if (kind === "teammate.tool.started" || kind === "teammate.tool.completed") {
    // 员工在做工：这是**逐帧**的实时钩子（subagent.tool.* 的员工侧对称面）。载荷不进
    // 快照（员工的权威记录在角色会话里），所以这里不整份重绘、也不跑 RPC——把这一帧并进
    // 员工详情的实时区即可。开着的正是这一位时立刻重绘；否则只记忆（切过去带出来）。
    //
    // 修前事实：员工侧只有 team.changed（装配/母本 CRUD 才发）+ 手动刷新键，于是
    // "这一轮到底在干什么"要等它跑完才看得到（2026-10-03 现场）。
    applyTeammateToolActivity(payload);
    return;
  }
  if (kind === "browser.projection") {
    lastBrowserProjectionFrame = payload || null;
    const hasLiveBrowserFrame = Boolean(
      payload && (payload.url || payload.screenshot_base64 || payload.state === "running" || payload.state === "waiting_human")
    );
    if (hasLiveBrowserFrame) {
      const tabKey = `${String(payload?.session_id || "")}:${String(payload?.tab_id || "")}`;
      if (payload.state === "waiting_human" || (!rightPages.isOpen("browser") && tabKey !== lastAutoOpenedBrowserTabKey)) {
        lastAutoOpenedBrowserTabKey = tabKey;
        showRightPage("browser");
      }
    }
    for (const listener of browserProjectionListeners) {
      try { listener(payload); } catch {}
    }
    return;
  }
  if (kind === "interaction.opened" || kind === "interaction.closed") renderInteraction(snapshot.interaction);
  if (kind === "team.changed") {
    // 团队事实变了的**通告**：载荷不在快照里（按需 RPC 拉取），所以 reducer 只透传
    // kind。Agent Team 面板已退场（2026-10-12 J-1a），这条事件现在只服务**角色会话
    // 只读观察面**（团队看板「当前会话」入口）：视图开着时重取当前目标，关着时不做
    // 任何事（没有"最后心跳时间"这类推着走的东西）。发声方是后端装配面，前端不从
    // 自己的输入文本里猜"这次提交会不会改团队"。
    if (roleSessionDetail) refreshRoleSessionDetail();
  }
}

// ── 表格三轴事件的尾随合并（缓冲）────────────────────────────
// runtime.changed / board.changed / task.changed 三条事件都会影响工作台重绘。
// 重绘一遍（批次条重排、变更行 replaceWith、新行插入带动滚动位置跳变）。任务
// 突发时（子代理每状态迁移都打点）逐条重绘在视觉上就是"表格总在跳"。这里做
// ~120ms 尾随合并：窗口内只重绘一次，且始终用最新快照（latest-wins）——渲染是
// 快照的纯函数，丢掉中间态不会丢信息。
//
// 消息/工具/交互/团队/压缩门禁类事件不合并：流式增量必须逐帧落地，团队面板走自己的
// 失效重取路径，compaction.progress 的中间关一旦按 latest-wins 合并就再也看不见
// "走到哪一关"。合并只改变"什么时候重绘"，不改变快照应用与回执水位
// （reportAppliedEvents 仍在 client-state 里逐事件推进）。
const BUFFERED_INCREMENTAL_KINDS = new Set([
  "runtime.changed", "board.changed", "task.changed"
]);
let bufferedIncrementalSnapshot = null;
let bufferedIncrementalKinds = new Set();
let bufferedIncrementalTimer = null;

function renderIncrementalBuffered(snapshot, kind, payload, options = {}) {
  if (!BUFFERED_INCREMENTAL_KINDS.has(kind)) {
    renderIncremental(snapshot, kind, payload, options);
    return;
  }
  bufferedIncrementalSnapshot = snapshot;
  bufferedIncrementalKinds.add(kind);
  if (bufferedIncrementalTimer !== null) return;
  bufferedIncrementalTimer = window.setTimeout(flushBufferedIncrementals, 120);
}

function flushBufferedIncrementals() {
  bufferedIncrementalTimer = null;
  const snapshot = bufferedIncrementalSnapshot;
  const kinds = bufferedIncrementalKinds;
  bufferedIncrementalSnapshot = null;
  bufferedIncrementalKinds = new Set();
  if (!snapshot) return;
  // 单次重绘取并集里最强的一类：runtime.changed ⊇ task.changed ⊇ board.changed
  // （都含 plan 详情 + 工作表格；runtime 那一支还带账户/插件/技能/项目面）。
  const kind = kinds.has("runtime.changed")
    ? "runtime.changed"
    : kinds.has("task.changed") ? "task.changed" : "board.changed";
  renderIncremental(snapshot, kind);
}

// handleIncremental 在 reducer 的权威事件序列之后只负责“什么时候画”：
// - message.delta 进入 cadence 缓冲，50ms 合并、latest-wins；
// - chat.changed(running=false) 是显式 terminal，先 flush 尾包再落稳定态；
// - 其它边界先 flush 正文，再立即提交自己的结构变化，避免工具结果跨过尾字。
// Snapshot/Event 的应用、revision 与回执水位仍由 client-state 按原顺序处理。
function handleIncremental(snapshot, kind, payload) {
  // 当前视图会话的实时事实：chat.changed / interaction.* 的载荷就是权威事实，
  // 后端不会为视图会话补发目录刷新（见 publishSessionStateChanged 的提前返回）。
  // 这里先落表再走各自的绘制路径——行首状态点因此与对话区同一帧收敛。
  if (kind === "chat.changed" || kind === "interaction.opened" || kind === "interaction.closed") {
    syncLiveSessionStatus(snapshot);
  }
  // 本地乐观提交只改变已经应用过的视图投影，不打断正在到达的流式帧。
  if (kind === "submission.pending") {
    renderIncrementalBuffered(snapshot, kind, payload, { streamPhase: streamCadence.phase() });
    return;
  }
  if (kind === "message.delta" || kind === "item.delta") {
    streamCadence.push({ snapshot, kind, payload });
    return;
  }
  if (kind === "error") {
    // 终态失败的一次性提示（2026-11-13 QA 发现 4b）：provider 连不上时 UI 此前
    // 长时间无任何错误呈现（错误只在日志）。正文取载荷 message（宿主的可见失败
    // 原因）；持续呈现由对话尾部的失败带负责（renderChatActivity 按 chat.error
    // 渲染），这里不 return——默认路径继续 flush + 重渲染，失败带立即出现。
    const message = String(payload?.message || "").trim();
    showToast({ message: message !== "" ? message : "回合失败（原因见对话区与轨迹）" });
  }
  if (kind === "chat.changed" && !snapshot.chat?.running) {
    streamCadence.terminal({ snapshot, kind, payload });
    return;
  }
  streamCadence.flush();
  renderIncrementalBuffered(snapshot, kind, payload, { streamPhase: streamCadence.phase() });
}

function renderStreamPhase(phase, meta = {}) {
  if (meta.reason === "terminal" || meta.reason === "reset") return;
  const snapshot = client.current();
  if (!snapshot) return;
  // 流式相位变化（receiving ↔ idle）是对话区可见变化，必须渲染；渲染后同样由
  // 统一出口写回签名（D3），下一次整份快照才不会把对话区整页重算。
  renderConversationSurface(snapshot, { mode: "preserve", phase });
}

function publishConversationProbe(rendered) {
  const probe = rendered?.probe || null;
  perfHooks.setConversationProbe(probe);
  // 临时开发构建把探针同步到窗口标题，便于不打开 DevTools 也能判定前后端。
  // 正式版本（version 不以 frontend-fix 开头）不会改标题。
  if (probe && String(elements["app-version"]?.textContent || "").startsWith("frontend-fix")) {
    document.title = `Seelex · ${probe.verdict} ${probe.snapshotCount}/${probe.renderedCount}/${probe.visibleCount}`;
  }
}

const streamCadence = createStreamCadence({
  onRender: (frame, phase) => {
    renderIncrementalBuffered(frame.snapshot, frame.kind, frame.payload, { streamPhase: phase });
  },
  onPhaseChange: renderStreamPhase,
  onTerminal: frame => {
    renderIncrementalBuffered(frame.snapshot, frame.kind, frame.payload, { streamPhase: "idle" });
  }
});

// ── 会话页模式（对话 / 轨迹）────────────────────────────────
// 两种模式都在主区同一个会话页里：轨迹是否渲染 DOM 只由 conversationMode 决定；
// 过滤类型、展开与滚动仍是本地 UI 状态，不进入 Snapshot。

// renderTrajectory 从权威 conversation 派生轨迹记录并渲染；extras 携带轨迹
// 轴的元数据轨：前缀注入层（Bridge.PromptLayers 缓存）与压缩记录
// （Snapshot.Task.ContextCompactions，压缩发生的公开信号，随全量刷新到达）。
// active=false（轨迹子页未激活）时只缓存数据面，不碰轨迹 DOM。
function renderTrajectory(snapshot, active = isTrajectoryMode()) {
  if (!snapshot) return;
  const compactions = Array.isArray(snapshot.task?.context_compactions) ? snapshot.task.context_compactions : [];
  const win = computeMessageWindow(snapshot);
  // turnRunning 随快照进入轨迹派生：回合在跑时未配对调用保持"运行中"，
  // 回合结束仍未配对的收敛为已中断（判据与对话页同源，settledToolStatus）。
  trajectoryView.render(buildTrajectory(snapshot.conversation || [], { turnRunning: snapshot.chat?.running === true }), state.trajectoryFilter, active, {
    prefixLayers: promptLayersCache || [],
    compactions,
    // 轨迹基于"已加载的可见窗口"：与对话页同源（computeMessageWindow），
    // 长会话才不会让人以为轨迹丢了早期内容；hasMore 时提供"加载更早"入口。
    window: {
      messages: win.loaded,
      total: win.total,
      hasMore: win.hasMoreHistory
    }
  });
}

// refreshPromptInjection 拉取当前会话的 prompt 前缀层并重渲染轨迹视图。
async function refreshPromptInjection() {
  try {
    const layers = await invoke("PromptLayers");
    promptLayersCache = Array.isArray(layers) ? layers : [];
  } catch {
    promptLayersCache = [];
  }
  renderTrajectory(client.current());
}

// 队列区**编辑段**的动作（↑ / ↓ / 退回编辑 / 删除）：四颗图标键都只改**本地编辑
// 队列**，不打后端——编辑队列是前端本地事实（设计稿 §1.2、缺陷 D4）。就绪段是服务端
// 权威队列、append-only，条目上没有任何动作入口，因此这里也没有任何后端队列动作
// （旧口径的 ReorderQueuedInput / RecallQueuedInput 已随两段队列停用）。
//
// 委托宿主必须是 elements["message-queue"]（输入框正上方那一层），不能是
// elements.conversation：宿主 #message-queue 在 index.html 里是 #conversation /
// #conversation-shell 的兄弟节点，排队条压根不在对话滚动区内，按钮的 click 不会
// 冒泡到对话区——挂在对话区上时那几颗按钮全死（现场「队列的东西回退不了」）。
elements["message-queue"].addEventListener("click", event => {
  const button = event.target.closest?.("[data-queue-action]");
  if (!button || button.disabled) return;
  event.preventDefault();
  const action = button.dataset.queueAction;
  if (action === "commit") {
    void commitEditQueueToReadyQueue();
    return;
  }
  // 下标只在**编辑段**内有效（data-queue-edit-index）：就绪段没有下标、没有动作。
  const index = Number(button.dataset.queueEditIndex);
  if (!Number.isInteger(index) || index < 0) return;
  if (action === "up" || action === "down") {
    editQueue.step(action, index);
  } else if (action === "recall") {
    const recalled = editQueue.recall(index);
    if (!recalled.recalled) return;
    recallQueuedInput(recalled.recalled.content, recalled.recalled);
  } else if (action === "remove") {
    editQueue.remove(index);
  } else {
    return;
  }
  chatView.renderQueue();
});

// 编辑段拖拽换序：把手（data-queue-drag）是拖动源，同宿主里的另一条编辑段条目是
// 落点。落点只标一条缝（上半 = 插到它前面，下半 = 插到它后面），换算交给纯函数
// editQueueDropTarget。编辑队列是本地事实：换序**只改本地数组**，不打后端。
// 载荷只写自定义 mime：写 text/plain 会被 file-drop.js 的"跨窗口兜底"当成工作树
// 路径读走，一次排序就会变成一条"读文件"的排队消息。
const QUEUE_DRAG_MIME = "application/x-seelex-queue";
const queueRows = () => elements["message-queue"].querySelectorAll(".queued-message");
function clearQueueDropMarks() {
  for (const row of queueRows()) row.classList.remove("is-drop-before", "is-drop-after", "is-dragging");
}
function queueDropAnchor(row) {
  if (!row) return null;
  const index = Number(row.dataset.queueEditIndex);
  if (Number.isInteger(index)) return { row, hoverIndex: index };
  // 落点行不是编辑段的行（就绪段只读、append-only，不是落点）：折到最近的编辑段
  // 行上；没有前驱就折到后一条编辑段行之前。
  for (let prev = row.previousElementSibling; prev; prev = prev.previousElementSibling) {
    if (!prev.matches?.('[data-queue-segment="edit"]')) continue;
    const prevIndex = Number(prev.dataset.queueEditIndex);
    if (Number.isInteger(prevIndex)) return { row: prev, hoverIndex: prevIndex, after: true };
  }
  for (let next = row.nextElementSibling; next; next = next.nextElementSibling) {
    if (!next.matches?.('[data-queue-segment="edit"]')) continue;
    const nextIndex = Number(next.dataset.queueEditIndex);
    if (Number.isInteger(nextIndex)) return { row: next, hoverIndex: nextIndex, after: false };
  }
  return null;
}
function queueDropSeam(event, row) {
  const anchor = queueDropAnchor(row);
  if (!anchor) return null;
  const box = anchor.row.getBoundingClientRect();
  const after = anchor.after ?? event.clientY > box.top + box.height / 2;
  return { row: anchor.row, hoverIndex: anchor.hoverIndex, after };
}
elements["message-queue"].addEventListener("dragstart", event => {
  const handle = event.target.closest?.("[data-queue-drag]");
  if (!handle) return;
  event.dataTransfer?.setData(QUEUE_DRAG_MIME, String(handle.dataset.queueDrag ?? ""));
  if (event.dataTransfer) event.dataTransfer.effectAllowed = "move";
  handle.closest(".queued-message")?.classList.add("is-dragging");
});
elements["message-queue"].addEventListener("dragover", event => {
  if (!event.dataTransfer?.types?.includes(QUEUE_DRAG_MIME)) return;
  const row = event.target.closest?.(".queued-message");
  if (!row) return;
  const seam = queueDropSeam(event, row);
  if (!seam) return;
  event.preventDefault(); // 不拦住默认行为就不会有 drop
  event.dataTransfer.dropEffect = "move";
  for (const other of queueRows()) {
    if (other === seam.row) continue;
    other.classList.remove("is-drop-before", "is-drop-after");
  }
  seam.row.classList.toggle("is-drop-before", !seam.after);
  seam.row.classList.toggle("is-drop-after", seam.after);
});
elements["message-queue"].addEventListener("dragend", clearQueueDropMarks);
elements["message-queue"].addEventListener("drop", event => {
  const row = event.target.closest?.(".queued-message");
  if (!row || !event.dataTransfer?.types?.includes(QUEUE_DRAG_MIME)) return;
  event.preventDefault();
  const seam = queueDropSeam(event, row);
  clearQueueDropMarks();
  if (!seam) return; // 编辑段里没有条目：无处可落
  const from = Number(event.dataTransfer.getData(QUEUE_DRAG_MIME));
  const { hoverIndex, after } = seam;
  // 落点范围只看**编辑段**的条数：就绪段是 append-only 的权威队列，不是落点。
  const target = editQueueDropTarget(from, hoverIndex, editQueue.size(), after);
  if (!target) return; // 原地落下：不产生一次真实搬家
  editQueue.move(target.from, target.to);
  chatView.renderQueue();
});

// recallQueuedInput 把撤回的排队原文交还输入框重新编辑：输入框已有未发送
// 正文时把撤回内容追加在后（不覆盖用户草稿），随后聚焦并把光标放到末尾。
function recallQueuedInput(text, item = null) {
  const recalled = String(text ?? "");
  if (!recalled) return;
  const existing = elements.prompt.value;
  elements.prompt.value = existing.trim() ? `${existing.trimEnd()}\n${recalled}` : recalled;
  restoreComposerAttachments(item);
  hideInlineSuggestions();
  resizePrompt();
  markComposerEdited();
  elements.prompt.focus();
  elements.prompt.setSelectionRange(elements.prompt.value.length, elements.prompt.value.length);
}

// restoreComposerAttachments 把编辑队列条目上的附件 / 文档 chip 还原回输入框
// （退回编辑时附件不能凭空消失）。
function restoreComposerAttachments(item) {
  for (const attachment of (Array.isArray(item?.attachments) ? item.attachments : [])) {
    composerAttachments = attachmentAdd(composerAttachments, attachment);
  }
  for (const document of (Array.isArray(item?.documents) ? item.documents : [])) {
    composerDocuments = documentAdd(composerDocuments, document);
  }
  renderComposerAttachments();
}

// 工具抽屉里的显式入口 → 切到轨迹子页并定位对应记录。先处理这个按钮，
// 避免它冒泡成工具行自身的展开/收起动作。
elements.conversation.addEventListener("click", event => {
  const trajectoryAction = event.target.closest("[data-tool-trajectory]");
  if (trajectoryAction) {
    event.preventDefault();
    event.stopPropagation();
    const key = trajectoryAction.dataset.toolTrajectory;
    if (!key) return;
    setConversationMode("trajectory");
    trajectoryView.select(key);
    return;
  }
  const chip = event.target.closest(".chat-chip[data-trajectory-key]");
  const key = chip?.dataset.trajectoryKey;
  if (!key) return;
  setConversationMode("trajectory");
  trajectoryView.select(key);
});

// ── 对话链接路由与 $skill chip（M4 的唯一判据）──────────────────────────
// http(s) → 副页内置浏览器页；skill: → 副页技能页。**命中才** preventDefault；
// 其它链接（mailto / 相对路径等）保持现状。永远不把任意 URL 交给 WebView 导航。
elements.conversation.addEventListener("click", event => {
  const anchor = event.target?.closest?.("a[href]");
  if (anchor) {
    const href = String(anchor.getAttribute?.("href") ?? anchor.href ?? "").trim();
    if (href) {
      const webId = webPageId(href);
      if (webId) {
        event.preventDefault();
        openWebPage(href, anchor.textContent || anchor.title || "");
        return;
      }
      const skillRef = parseSkillRef(href);
      if (skillRef) {
        event.preventDefault();
        openSkillPage(skillRef.plugin, skillRef.skill);
        return;
      }
    }
  }
  // $skill chip：插件归属由 decorateSkillChips 在“能解析”时写进 chip，
  // 点击只用这份已解析结果，不在这里第二次猜插件。
  const skillChip = event.target?.closest?.(".chat-skill-chip[data-skill-ref]");
  if (!skillChip) return;
  event.preventDefault();
  event.stopPropagation();
  const skill = String(skillChip.dataset.skillRef || skillChip.getAttribute?.("data-skill-ref") || "");
  const plugin = String(skillChip.dataset.skillPlugin || skillChip.getAttribute?.("data-skill-plugin") || "");
  if (plugin && skill) openSkillPage(plugin, skill);
});

// ── 压缩门禁进度（一轮压缩的瞬态）────────────────────────────
// 后端每收一关发一条 compaction.progress，终局（done/failed）恰好一条，本轮
// 进度生命周期即结束。载荷不进快照（同 team.changed 口径），所以"现在走到哪
// 一关"只活在视图侧这份暂存里：终局后保留片刻让人读完结论（含逐关耗时清单），
// 再自动撤条。
//
// 2026-12：压缩栈组件与帧正文读取能力已从前端下线——前端不再读
// task.context_compactions，也不再有按 ref 取帧正文的弹框；压缩帧的检索由
// 后端按栈/ref 负责。这里只保留对话区底部状态栏的进度徽标。
let compactionProgress = null;
let compactionProgressTimer = null;
const COMPACTION_PROGRESS_HOLD_MS = 2500;
const COMPACTION_PROGRESS_FAILED_HOLD_MS = 6000;

// applyCompactionProgress 收一帧门禁进度（显式压缩还会有一条起手帧，见后端
// event.CompactionPhaseBegin）：按下回车立刻有反馈，不必等判据估算跑完。
function applyCompactionProgress(payload) {
  const next = mergeCompactionProgress(compactionProgress, payload);
  if (!next || next === compactionProgress) return;
  compactionProgress = next;
  if (compactionProgressTimer !== null) {
    window.clearTimeout(compactionProgressTimer);
    compactionProgressTimer = null;
  }
  if (next.state !== "running") {
    const hold = next.state === "failed" ? COMPACTION_PROGRESS_FAILED_HOLD_MS : COMPACTION_PROGRESS_HOLD_MS;
    compactionProgressTimer = window.setTimeout(() => {
      compactionProgressTimer = null;
      dropCompactionProgress();
      repaintCompactionStatus();
    }, hold);
  }
}

// dropCompactionProgress 只作废状态与定时器，不重绘：调用方随后会自己重绘
// （会话切换由权威快照的 render 负责，此处再画一次会读到切换中的旧记录）。
function dropCompactionProgress() {
  if (compactionProgressTimer !== null) {
    window.clearTimeout(compactionProgressTimer);
    compactionProgressTimer = null;
  }
  compactionProgress = null;
}

// repaintCompactionStatus 只更新对话区底部状态栏的 compacting / async 徽标
// （压缩栈表格与帧正文弹框已下线，前端不再读 task.context_compactions）。
function repaintCompactionStatus() {
  const badgeEl = document.getElementById("composer-compact-status");
  if (!badgeEl) return;
  const info = compactionStatusBadge(compactionProgress);
  badgeEl.classList.toggle("hidden", !info.visible);
  badgeEl.classList.toggle("is-async", info.mode === "async");
  badgeEl.textContent = info.label;
  badgeEl.title = info.title;
}


// renderComposerProjectChip 是输入框下方项目 chip 的**唯一**写入点：
// 文本只取 workspace.name（缺省「未选择项目」），**绝不**写入 root_path——
// 绝对地址不进界面。右栏顶部那行「项目名 + 地址」已随 R9 删除，项目标识只剩这一处。
function renderComposerProjectChip(workspace) {
  const chip = elements["composer-project-chip"];
  if (!chip) return;
  // chip 内含图标 + 标签两段：只写标签节点，避免把图标一起冲掉。
  const labelNode = chip.querySelector?.("[data-project-chip-label]") || chip;
  const label = workspace?.name || "未选择项目";
  // 同值不写：快照每帧推进，重复赋值会让 chip 的文本节点反复失效。
  if (labelNode.textContent !== label) labelNode.textContent = label;
  const title = workspace?.name ? `当前项目：${workspace.name}（点击切换）` : "未选择项目（点击选择项目）";
  if (chip.title !== title) chip.title = title;
  chip.classList?.toggle?.("has-project", Boolean(workspace?.name));
}

function renderProject(snapshot) {
  const workspace = snapshot.current_workspace || null;
  renderComposerProjectChip(workspace);
  if (elements["composer-project-popover"] && !elements["composer-project-popover"].classList.contains("hidden")) {
    renderComposerProjectPopover();
  }
  // 外挂监控的开关与脚本配置仍归设置页；读数卡随旧状态面板删除，这里只保证控件
  // 已绑定、开机配置已推给宿主（幂等）。
  bindTelemetrySettings();
  // 对话区底部状态栏的压缩门禁徽标；不读 task.context_compactions。
  repaintCompactionStatus();
  syncPreviewWorkspace(snapshot);
}

// 平台数据监控（外挂遥测）的配置仍由设置页拥有：开关 / 模式 / 间隔 / 脚本 / 指标
// 都落本地，变化即推给宿主。旧「状态」子页的实时读数卡已随 R9 删除——读面只在
// page-status.js，本文件不再持有样本状态，也不往已删节点写 DOM。
let telemetrySettingsBound = false;
let telemetryBootSynced = false;
let telemetryConfig = loadTelemetryConfig();

function pushTelemetryConfigToHost(cfg) {
  return syncTelemetryConfigToHost(invoke, cfg);
}

// bindTelemetrySettings 挂设置页控件并做一次开机同步。幂等：每次快照渲染都会走到，
// 控件只绑一次（telemetrySettingsBound）。
function bindTelemetrySettings() {
  if (!telemetryBootSynced) {
    telemetryBootSynced = true;
    if (telemetryConfig.enabled) void pushTelemetryConfigToHost(telemetryConfig);
  }
  if (telemetrySettingsBound || typeof document === "undefined") return;
  const enabledEl = document.getElementById("telemetry-enabled-setting");
  const modeEl = document.getElementById("telemetry-mode-setting");
  const intervalEl = document.getElementById("telemetry-interval-setting");
  const scriptEl = document.getElementById("telemetry-script-setting");
  const checklistEl = document.getElementById("telemetry-metrics-checklist");
  if (!enabledEl) return;
  telemetrySettingsBound = true;

  const syncControls = () => {
    enabledEl.checked = Boolean(telemetryConfig.enabled);
    if (modeEl) modeEl.value = telemetryConfig.mode;
    if (intervalEl) intervalEl.value = String(telemetryConfig.interval_ms);
    if (scriptEl) {
      scriptEl.value = telemetryConfig.script_cmd || "";
      scriptEl.disabled = telemetryConfig.mode !== "custom";
    }
    if (checklistEl) {
      const selected = new Set(telemetryConfig.metrics || []);
      checklistEl.querySelectorAll("input[data-telemetry-metric]").forEach((chk) => {
        chk.checked = selected.has(chk.dataset.telemetryMetric);
      });
    }
  };

  const commitConfig = () => {
    const metrics = checklistEl
      ? [...checklistEl.querySelectorAll("input[data-telemetry-metric]:checked")].map((c) => c.dataset.telemetryMetric)
      : telemetryConfig.metrics;
    telemetryConfig = saveTelemetryConfig({
      enabled: enabledEl.checked,
      mode: modeEl ? modeEl.value : telemetryConfig.mode,
      interval_ms: intervalEl ? Number(intervalEl.value) : telemetryConfig.interval_ms,
      script_cmd: scriptEl ? scriptEl.value : telemetryConfig.script_cmd,
      metrics,
    });
    syncControls();
    void pushTelemetryConfigToHost(telemetryConfig);
  };

  syncControls();
  enabledEl.addEventListener("change", commitConfig);
  modeEl?.addEventListener("change", commitConfig);
  intervalEl?.addEventListener("change", commitConfig);
  scriptEl?.addEventListener("change", commitConfig);
  checklistEl?.addEventListener("change", commitConfig);
}

// syncPreviewWorkspace 负责工作区切换的两件收尾：
//   1) 清空工作区改动读数（概览「变更」+ chip 的 Δ 入口），旧读数不得串到新工作区；
//   2) 根变了就收起详情抽屉——预览里的文件属于打开它的那个工作区，旧根的字节与
//      新根的相对路径混搭会让人在错误的文件上编辑/保存，所以宁可清空（重新打开即恢复）。
// 资源页与 Git 页的数据面各自在自己的 mount 里按工作区根刷新（explorer-refresh.js
// 的 single-flight + 代次语义），app.js 不再有第二份刷新链。
function syncPreviewWorkspace(snapshot) {
  // 会话切换在途：切完由 resumeSessionFromList 的 finally 补一次，这里直接返回。
  if (state.resumingSessionID) return;
  // 工作区切换：旧工作区的 WorkspaceChanges 读数（概览「变更」与 chip 的 Δ 入口）
  // 不得串到新工作区——同一相对路径在新工作区里是另一个文件。清空后立刻重画概览，
  // 不等下一次 WORKSPACE_CHANGES_EVENT（Git 页未必开着，读数可能很久才来）。
  const workspaceID = String(snapshot.current_workspace?.id || "");
  if (workspaceID !== workspaceChangesWorkspaceID) {
    workspaceChangesWorkspaceID = workspaceID;
    lastWorkspaceChanges = null;
    changedPaths.clear();
    renderRightOverview(snapshot);
  }
  const rootPath = snapshot.current_workspace?.root_path || "";
  if (previewPaneOpen && rootPath !== previewRoot) closeFilePreview();
}

function renderSessions(sessions, current, capabilities, sessionWorkspaces, workspaces) {
  // 过滤前的目录行留一份：下面「当前会话补行」要问"当前会话是不是刚被剔掉的下级
  // 会话"（判据见 session-list-filter.js 的 isChildSessionRow）。
  const catalogRows = Array.isArray(sessions) ? sessions : [];
  // 下级会话不进侧栏（B8-1/E11）：hub 的 session.list 保留它们，过滤在这里做，
  // 且整个前端只有这一处——判据见 session-list-filter.js。
  sessions = sessionListRows(sessions);
  // 分组依据（工作区目录 + 会话绑定表）整体未到的那一帧：先沿用上一次渲染已经到位
  // 的依据。这两个字段在后端都是 omitempty，"没赶上"与"真的没有"在线上同形，宁可
  // 沿用上一帧也不把整屏会话折进「未关联会话」（QA 首屏现场）。连上一帧都没有时
  // 沿用不出来，交给 renderSessionGroups 走中性占位（判据同一处）。
  if (!hasWorkspaceGroupingFacts(workspaces, sessionWorkspaces)
    && hasWorkspaceGroupingFacts(lastSessionsRender?.workspaces, lastSessionsRender?.sessionWorkspaces)) {
    sessionWorkspaces = lastSessionsRender.sessionWorkspaces;
    workspaces = lastSessionsRender.workspaces;
  }
  lastSessionsRender = { sessions, current, capabilities, sessionWorkspaces, workspaces };
  const currentID = current.id || "";
  // The durable title is committed with the application turn. Until that
  // boundary arrives, use the current conversation's first real user row so the
  // selected row never flashes a raw session ID.
  const currentName = current.name || sessionTitleFromMessages(client.current()?.conversation || []);
  // 标题记忆（数据通路，判据在 sidebar.sessionDisplayTitle）：hub 运行期索引行
  // 标题不回填，切走后目录行名可能仍是空——渲染前把本次拿到的全部已知标题
  // （目录行名 + 当前会话名/首条用户行）喂进记忆，行展示靠它兜住"切走回退"
  // （QA 2026-11-13 二轮发现 3）。
  rememberSessionFacts(sessions, currentID, currentName);
  const workspaceNames = new Map(workspaces.map(workspace => [workspace.id, workspace.name]));
  const workspaceNameCounts = new Map();
  for (const workspace of workspaces) {
    const name = workspace.name || "";
    if (name) workspaceNameCounts.set(name, (workspaceNameCounts.get(name) || 0) + 1);
  }
  const items = sessions.map(session => session.id === currentID && currentName
    ? { ...session, name: currentName }
    : session);
  // 当前会话的补行：目录可能慢一拍（例如刚物化、目录刷新还在路上），补一行
  // 免得视图会话在侧栏里"没有自己"。**草稿不补**：草稿行由后端的草稿槽下发
  // （status=draft，带工作区绑定），而一份还没发送输入的草稿不属于会话树——
  // 前端补出来的那行既没有工作区归属（只能落进「未关联会话」），也没有标题，
  // 正是"新建会话一开始跑到未关联里"的第二现场。
  //
  // **下级会话也不补**（E11/B8-1，判据 session-list-filter.js 的 isChildSessionRow）：
  // 查看子代理时当前会话就是一个下级会话，它那一行正是上面那行过滤刚剔掉的，再补
  // 回来等于把「下级会话不进侧栏」反过来执行一遍——侧栏会多出一条子代理行（带完整
  // ⋯ 菜单，里面有「置顶会话」），而这条行的事实来自活体快照（行名由实时对话派生、
  // 状态点来自实时事实），子代理每来一次事件整块侧栏就重写一次，于是那一行连同浮层
  // 菜单一起闪。Go 侧同口径：viewstate 的 WithLiveSessionRowsLocked 对子代理会话
  // 不补行（2026-10-30 用户口径）。
  //
  // 补行行名刻意留空：行名若用 currentName（由实时对话的首条真人输入派生），会话
  // 窗口翻页/流式期间它会在"有/无"之间来回翻转，sessionsRenderSignature 每帧都判定
  // 「变了」→ 整块侧栏重画。标题照旧展示：上面 rememberSessionFacts 已把 currentName
  // 记进标题记忆，sessionDisplayTitle 会取到同一个词。
  if (currentID && !current.draft && !isChildSessionRow(catalogRows, currentID) && !items.some(session => session.id === currentID)) {
    items.unshift({ id: currentID, name: "", current: true });
  }
  elements["session-count"].textContent = String(items.length);
  // 状态事实先落 L1 再串行落全局表：一次目录刷新只对齐一次，渲染期读到的是本次刷新的
  // 最新值（不必等下一轮）。prune 让表规模跟着可见会话走——删掉的会话不留行。
  sessionStatus.writeRows(items);
  sessionStatus.prune(items.map(session => session.id));
  sessionStatus.drain();

  // 目录没变就不重写列表（D1，2026-12-10 W3）：innerHTML 重写会重建全部行节点、
  // 丢掉焦点与滚动位置，并在每次提交/快照时整块闪一下。签名覆盖这一屏会显示的
  // 全部事实（行序 / 标题解析 / 状态点 / 置顶 / 分组 / 折叠 / ⋯ 菜单），连同本地
  // 视图态一起判——见 panel-signatures.js 的 sessionsRenderSignature。
  const listWritten = writePanelHTML(
    elements["session-list"],
    sessionsRenderSignature({
      items,
      currentID,
      displayOf: session => sessionDisplayTitle(session, sessionTitleFromMemory(session.id)),
      statusFactsOf: session => sessionStatus.read(session.id),
      sessionWorkspaces,
      workspaceNames,
      workspaceNameCounts,
      collapsedKeys: [...collapsedWorkspaceGroups],
      resumingSessionID: state.resumingSessionID,
      openSessionMenu: state.openSessionMenu
    }),
    items.length
      ? renderSessionGroups(items, currentID, sessionWorkspaces, workspaceNames, workspaceNameCounts)
      : '<span class="muted list-empty">暂无会话</span>'
  );

  // 「已固定」区块（置顶会话单独置顶于「项目」分组上方，空时整块隐藏，支持折叠持久化）。
  const pinnedSection = elements["pinned-sessions-section"];
  const pinnedList = elements["pinned-session-list"];
  let pinnedWritten = false;
  if (pinnedSection && pinnedList) {
    const pinnedItems = items.filter(session => Boolean(session?.meta?.pinned)).slice().sort(compareSessionRows);
    const pinnedCollapsed = collapsedWorkspaceGroups.has("__pinned__");
    pinnedSection.classList.toggle("hidden", pinnedItems.length === 0);
    pinnedSection.classList.toggle("is-collapsed", pinnedCollapsed);
    if (elements["pinned-session-count"]) {
      elements["pinned-session-count"].textContent = String(pinnedItems.length);
    }
    elements["pinned-sessions-toggle"]?.setAttribute("aria-expanded", String(!pinnedCollapsed));
    pinnedWritten = writePanelHTML(
      pinnedList,
      sessionsRenderSignature({
        items: pinnedItems,
        currentID,
        displayOf: session => sessionDisplayTitle(session, sessionTitleFromMemory(session.id)),
        statusFactsOf: session => sessionStatus.read(session.id),
        sessionWorkspaces,
        workspaceNames,
        workspaceNameCounts,
        collapsedKeys: pinnedCollapsed ? ["__pinned__"] : [],
        resumingSessionID: state.resumingSessionID,
        openSessionMenu: state.openSessionMenu
      }),
      pinnedItems.map(session => sessionRow(session, currentID, 1)).join("")
    );
  }

  // 会话行交互统一委托（见 bindSessionListActions）：逐行 addEventListener 在
  // 每次目录刷新时都会重建 N 个闭包与监听，条目越多越费内存，且旧监听随
  // innerHTML 一起变成孤儿。这里只登记一次。
  bindSessionListActions();
  // ⋯ 浮层菜单挂在 body 上，重绘后要按新的 ⋯ 按钮重新贴位（关了就清掉）。
  // 列表没重写时行节点与菜单位置都没变，重写浮层只是白白闪一下。
  if (listWritten || pinnedWritten) syncSessionMenu();
}

const UNBOUND_WORKSPACE = "__unbound__";

// WORKSPACE_GROUP_PENDING 只是"这一帧的分组依据还没到"的**中性占位**键：它用来把
// 行摊平，永不落进 `data-workspace-group`，组名也**不叫**「未关联会话」——"还不知道
// 属于哪个项目"和"真的没绑工作区"是两件事，折进同一个桶就是把未知渲染成事实。
const WORKSPACE_GROUP_PENDING = "__workspace_pending__";

// 折叠状态：key → 是否折叠（工作区消失后旧 key 自然失效）；持久化到
// localStorage，重渲染后仍然保持。
const collapsedWorkspaceGroups = new Set(
  (JSON.parse(storageGet("seelex.collapsed-workspace-groups") || "[]") || [])
    .filter(key => typeof key === "string")
);

let lastSessionsRender = null;

// sessionStatus 是会话状态的**全局表**（整个前端一份）。写入面：
//   目录行（后端权威 status / approval_count）→ L1（同 tick 可读）→ 串行落表；
//   当前视图会话的实时事实（chat.changed / interaction.*）走同一个 write 口。
// 读面：sessionRow 每行一次 `read`，判据只有一个（session-status.js 的 deriveSessionTone）。
const sessionStatus = createSessionStatusTable();

// syncLiveSessionStatus 是实时事实的**唯一写入入口**：把当前视图会话的
// chat/interaction 增量折成状态行事实，写进全局表并只重绘该行的状态点。
//
// 为什么必须单独有这一笔：后端 publishSessionStateChanged 对视图会话提前返回
// （application/assembly/session_scope.go），审批到达只发 interaction.opened，
// 不触发整份快照；目录行的 status/approval_count 因此一直是旧值，行首点会把
// 「等待你的决策 / 进行中」都报成「空闲」。
function syncLiveSessionStatus(snapshot) {
  const sessionID = String(snapshot?.session?.id || "").trim();
  if (sessionID === "") return false;
  sessionStatus.write(sessionID, liveStatusFacts({
    chat: snapshot.chat || null,
    interaction: snapshot.interaction ?? null
  }));
  sessionStatus.drain();
  // 读回合并后的事实（可能带着目录行的 unread / failureKind），不是只用本次增量。
  return patchSessionRowDot(sessionID, sessionStatus.read(sessionID));
}

// patchSessionRowDot 只替换这一行的状态点：行渲染仍只有 sessionRow 一条路径，
// 这里复用同一个派生器 renderSessionDot，不重建 #session-list（innerHTML 重写会
// 丢焦点与滚动位置、整块闪一下）。行不在这一屏（分组折叠等）时返回 false，
// 下一次目录渲染会按全局表的值画出正确色点。
function patchSessionRowDot(sessionID, facts) {
  if (!sessionID || !facts) return false;
  const selector = `[data-session-row="${CSS.escape(sessionID)}"] .session-status-dot`;
  const dots = [
    ...(elements["pinned-session-list"]?.querySelectorAll?.(selector) || []),
    ...(elements["session-list"]?.querySelectorAll?.(selector) || [])
  ];
  if (!dots.length) return false;
  const html = renderSessionDot(state.resumingSessionID === sessionID
    ? { ...facts, status: "restoring" }
    : facts);
  let patched = false;
  for (const dot of dots) {
    if (dot.outerHTML === html) continue;
    dot.outerHTML = html;
    patched = true;
  }
  return patched;
}

// clearLiveSessionStatus 在视图会话切走时收回实时事实：只有视图会话能收到
// chat.changed / interaction.*，离开视图后这些事实不再更新；而 split 形态的目录
// 行不带状态事实，留着它会让后台行永久停在上一会话的蓝点/黄点。合并保留目录侧
// 的 unread / failureKind（它们由目录刷新负责），只清运行态与待批数。
function clearLiveSessionStatus(sessionID) {
  const key = String(sessionID || "").trim();
  if (key === "") return false;
  // 走同一个写入入口（唯一）：空 chat + 无卡 ⇒ idle + 清待批。
  return syncLiveSessionStatus({
    session: { id: key },
    chat: { running: false, queued_count: 0 },
    interaction: null
  });
}

// renderSessionGroups 把会话按工作区（session_workspaces 投影）分组渲染；
// 未绑定工作区或工作区已消失的会话收进「未关联会话」组，置底展示。
//
// 例外（判据见 session-list-filter.js 的 hasWorkspaceGroupingFacts）：分组依据
// （工作区目录 + 绑定表）**整体未到**的那一帧，所有会话按中性平铺渲染——没有组头、
// 没有 `data-workspace-group`、更没有「未关联会话」。「未绑定」和「工作区已消失」
// 的口径一个字都没放宽：它们只在依据到位之后才判定。
function renderSessionGroups(items, currentID, sessionWorkspaces, workspaceNames, workspaceNameCounts) {
  const DOT_CONVERSATION_GROUP = "__dots__";
  const groupingFacts = hasWorkspaceGroupingFacts(workspaceNames, sessionWorkspaces);
  const groups = new Map();
  for (const session of items) {
    const workspaceID = sessionWorkspaces[session.id];
    const isDot = isDotConversationSession(session?.id, sessionWorkspaces);
    const key = isDot
      ? DOT_CONVERSATION_GROUP
      : (!groupingFacts
          ? WORKSPACE_GROUP_PENDING
          : (workspaceID && workspaceNames.has(workspaceID) ? workspaceID : UNBOUND_WORKSPACE));
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(session);
  }
  const keys = [...groups.keys()].sort((a, b) => {
    if (a === DOT_CONVERSATION_GROUP) return -1;
    if (b === DOT_CONVERSATION_GROUP) return 1;
    if (a === UNBOUND_WORKSPACE) return 1;
    if (b === UNBOUND_WORKSPACE) return -1;
    return String(workspaceNames.get(a)).localeCompare(String(workspaceNames.get(b)), "zh-Hans-CN");
  });
  // 重名会话按渲染顺序编号（首条不编号，重复的从 2 起续号），尾号存档
  // 为键值对「名字 → 尾号」（编到第几号）。
  const sessionNameSeen = new Map();
  const sessionNameTail = new Map();
  const workspaceNameSeen = new Map();
  const groupHtml = keys.map(key => {
    const sessions = groups.get(key).slice().sort(compareSessionRows);
    const rows = sessions.map(session => {
      let nameIndex = 1;
      const name = session.name || "";
      if (name) {
        nameIndex = (sessionNameSeen.get(name) || 0) + 1;
        sessionNameSeen.set(name, nameIndex);
        sessionNameTail.set(name, Math.max(sessionNameTail.get(name) || 0, nameIndex));
      }
      return sessionRow(session, currentID, nameIndex);
    }).join("");
    // 分组依据未到的中性占位：这一屏**不画组头**（不知道该叫什么就不起名字），
    // 也不存在可折叠的桶；行本身与常态渲染完全同源。
    if (key === WORKSPACE_GROUP_PENDING) return rows;
    let label = key === DOT_CONVERSATION_GROUP
      ? "Dot 对话"
      : (key === UNBOUND_WORKSPACE ? "未关联会话" : workspaceNames.get(key) || key);
    if (key !== UNBOUND_WORKSPACE && key !== DOT_CONVERSATION_GROUP) {
      const name = label;
      const total = workspaceNameCounts?.get(name) || 0;
      if (total > 1) {
        const index = (workspaceNameSeen.get(name) || 0) + 1;
        workspaceNameSeen.set(name, index);
        label = name + duplicateSuffix(index, total);
      }
    }
    const collapsed = collapsedWorkspaceGroups.has(key);
    const openFolderSvg = '<svg class="ui-icon" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v1H3z"/><path d="M2.5 10h19l-1.8 8.2a2 2 0 0 1-1.95 1.8H6.25a2 2 0 0 1-1.95-1.8z"/></svg>';
    const groupIcon = key === DOT_CONVERSATION_GROUP
      ? icon("team", 13)
      : (key === UNBOUND_WORKSPACE ? icon("message", 13) : (collapsed ? icon("folder", 13) : openFolderSvg));
    const addButton = key === DOT_CONVERSATION_GROUP
      ? ""
      : (key === UNBOUND_WORKSPACE
          ? `<button type="button" class="session-group-add session-group-add-project" data-add-project="1" title="添加本地项目" aria-label="添加本地项目">${icon("plus", 12)}</button>`
          : `<button type="button" class="session-group-add" data-workspace-new-session="${escapeHtml(key)}" data-project-new-session="${escapeHtml(key)}" title="在该项目新建会话" aria-label="在该项目新建会话">${icon("plus", 12)}</button>`);
    return `<div class="session-group${collapsed ? " is-collapsed" : ""}" data-workspace-group="${escapeHtml(key)}">
      <div class="session-group-head-row">
        <button type="button" class="session-group-head" data-collapse-group="${escapeHtml(key)}" aria-expanded="${!collapsed}" title="${escapeHtml(label)}">
          <span class="session-group-icon${collapsed ? "" : " is-open"}" aria-hidden="true">${groupIcon}</span>
          <span class="session-group-name">${escapeHtml(label)}</span>
          <span class="badge session-group-count">${groups.get(key).length}</span>
        </button>
        ${addButton}
      </div>
      <div class="session-group-body">${rows}</div>
    </div>`;
  }).join("");
  // 尾号存档（名字 → 尾号），跨重启可查"编到第几号"。
  if (sessionNameTail.size > 0) {
    const tails = readTitleTails();
    for (const [name, tail] of sessionNameTail) {
      tails[name] = Math.max(Number(tails[name]) || 0, tail);
    }
    writeTitleTails(tails);
  }
  return groupHtml;
}

function toggleWorkspaceGroup(key) {
  if (collapsedWorkspaceGroups.has(key)) collapsedWorkspaceGroups.delete(key);
  else collapsedWorkspaceGroups.add(key);
  storageSet("seelex.collapsed-workspace-groups", JSON.stringify([...collapsedWorkspaceGroups]));
  rerenderSessions();
}

function rerenderSessions() {
  if (!lastSessionsRender) return;
  renderSessions(
    lastSessionsRender.sessions, lastSessionsRender.current, lastSessionsRender.capabilities,
    lastSessionsRender.sessionWorkspaces, lastSessionsRender.workspaces
  );
}

// sessionMetaByID 从最近一次目录渲染数据里取会话展示元数据（写元数据时要保留
// 其它字段，不能整份覆盖）。
function sessionMetaByID(sessionID) {
  const found = (lastSessionsRender?.sessions || []).find(item => item.id === sessionID);
  return found?.meta || {};
}

// ── 会话列表交互（一条委托监听 + ⋯ 段动作）───────────────────
// 会话行是列表里最常重绘的区域：逐行 addEventListener 会在每次目录刷新时重建
// N 个闭包与监听，条目越多越费内存，旧监听还会随 innerHTML 变成孤儿。动作统一
// 委托到 #session-list 一条监听，按 data-* 键分派。
let sessionListBound = false;

function bindSessionListActions() {
  if (sessionListBound || !elements["session-list"]) return;
  sessionListBound = true;
  elements["session-list"].addEventListener("click", onSessionListClick);
  elements["pinned-session-list"]?.addEventListener("click", onSessionListClick);
  elements["pinned-sessions-toggle"]?.addEventListener("click", () => toggleWorkspaceGroup("__pinned__"));
}

function sessionListSnapshot() {
  return lastSessionsRender || {
    sessions: [], current: { id: "" }, capabilities: {}, sessionWorkspaces: [], workspaces: []
  };
}

async function onSessionListClick(event) {
  const button = event.target?.closest?.("button");
  if (!button || button.disabled) return;
  await dispatchSessionListAction(button.dataset || {});
}

// dispatchSessionListAction 按 data-* 键分派会话列表动作：列表本体与 ⋯ 浮层菜单
// （挂在 body 上）共用这一份分派，两个入口不会各自漂移。
async function dispatchSessionListAction(data) {
  if (data.sessionMore !== undefined) {
    toggleSessionMenu(data.sessionMore);
    return;
  }
  if (data.sessionDraft !== undefined) {
    if (!client.current()?.session?.draft) await beginNewSession(); // 已在草稿则幂等
    return;
  }
  if (data.collapseGroup !== undefined) {
    toggleWorkspaceGroup(data.collapseGroup);
    return;
  }
  if (data.workspaceNewSession || data.projectNewSession) {
    await beginNewSessionInWorkspace(data.workspaceNewSession || data.projectNewSession);
    return;
  }
  if (data.addProject !== undefined) {
    openAddProjectModal();
    return;
  }
  if (data.pinSession) {
    await toggleSessionPin(data.pinSession);
    return;
  }
  if (data.renameSession) {
    beginSessionRename(data.renameSession);
    return;
  }
  if (data.fork) {
    await forkSessionFromList(data.fork);
    return;
  }
  if (data.sessionDel) {
    await deleteSessionFromList(data.sessionDel);
    return;
  }
  if (data.session !== undefined) await resumeSessionFromList(data.session);
}

// toggleSessionMenu 开合条目的 ⋯ 段：同一时刻只开一条（省 DOM，也省视觉噪音）。
function toggleSessionMenu(sessionID) {
  state.openSessionMenu = state.openSessionMenu === sessionID ? "" : sessionID;
  rerenderSessions();
}

function closeSessionMenu() {
  if (state.openSessionMenu === "") return;
  state.openSessionMenu = "";
  rerenderSessions();
}

async function resumeSessionFromList(sessionID, options = {}) {
  const { sessions, current, capabilities, sessionWorkspaces, workspaces } = sessionListSnapshot();
  const currentID = current?.id || "";
  if (!options.keepLeftPage && document.documentElement.dataset.workspaceMode !== "dots") {
    showLeftPage("tasks");
  }
  if (!sessionID || sessionID === currentID) return;
  closeSessionMenu();
  if (!capabilities.session_resume) {
    showToast(capabilities.session_resume_reason || "当前版本暂不支持恢复历史会话");
    return;
  }
  state.resumingSessionID = sessionID;
  // 输入区锁（切换在途）：后端视图指针已随 ResumeSession 移动，而渲染层要等
  // 权威快照才渲染到 restoring 空壳——这个窗口里提交会落到看不见/没装载完的
  // 会话。显式重渲一次 composer，让锁在置位那一刻生效（不是等下一次快照）。
  if (elements.conversation) elements.conversation.dataset.targetSessionId = sessionID;
  publishConversationProbe(chatView.renderSessionLoading("switching"));
  chatView.renderControls(client.current(), true);
  rerenderSessions();
  let failureMessage = "";
  try {
    await invoke("ResumeSession", sessionID);
    await refresh({ scroll: "bottom" });
  } catch (error) {
    failureMessage = `恢复会话失败：${error?.message || String(error)}`;
    showToast(error);
    // 后端若已部分切换（迟到的失败），视图指针可能与用户所见不一致：立即拉一次
    // 权威快照收敛，否则后续输入会路由进用户看不到的会话。
    try { await refresh({ scroll: "preserve" }); } catch { /* 快照重拉失败按 toast 为准 */ }
  } finally {
    state.resumingSessionID = "";
    const latest = client.current();
    if (latest) {
      renderSessions(
        latest.sessions || sessions, latest.session || current,
        latest.capabilities || capabilities, latest.session_workspaces || sessionWorkspaces,
        latest.workspaces || workspaces
      );
      // 清位后必须按最终快照重绘一次正文：切换期间渲染的是骨架，若这里只
      // 重算 composer，目标会话的 conversation 会一直停在骨架/空白，直到下一次
      // 无关事件碰巧触发刷新。经统一出口渲染，签名一并写回（D3）。
      renderConversationSurface(latest, { mode: "bottom", page: true });
      // 解锁输入区：以最新快照重算（若后端仍在 restoring，renderControls 会
      // 继续锁着——锁是「切换在途 ∨ 目标 restoring」的单调 OR）。
      chatView.renderControls(latest);
      // 失败文案写在解锁之后：renderControls 会重写 composer-status。
      if (failureMessage) elements["composer-status"].textContent = failureMessage;
      // 切换期间详情抽屉的工作区守卫被跳过：清位后按最终快照补一次
      // （旧根的文件详情绝不留到新根上）。
      syncPreviewWorkspace(latest);
      // 切进 Dot 对话或派发出的 Worker 会话后立即对齐顶部任务进程条。
      void syncDotTaskStrip(true);
    } else {
      rerenderSessions();
    }
    if (elements.conversation) elements.conversation.dataset.targetSessionId = "";
  }
}

async function deleteSessionFromList(sessionID) {
  const currentID = sessionListSnapshot().current?.id || "";
  closeSessionMenu();
  if (!sessionID || sessionID === currentID) {
    showToast("不能删除当前会话");
    return;
  }
  // 确认文案用人话标题（QA 2026-11-13 M3）：标题 = 侧栏行同源判据（别名/行名/
  // 标题记忆），裸 session id 不进确认框。
  const row = sessionListSnapshot().sessions.find(session => session?.id === sessionID) || {};
  if (!confirm(`确认删除会话「${sessionDisplayTitle(row, sessionTitleFromMemory(sessionID))}」？`)) return;
  try {
    await invoke("DeleteSession", sessionID);
    await refresh({ scroll: false });
  } catch (error) {
    showToast(error);
  }
}

async function forkSessionFromList(sessionID) {
  const { sessions, current, capabilities, sessionWorkspaces, workspaces } = sessionListSnapshot();
  closeSessionMenu();
  if (!sessionID) return;
  if (!confirm(`从会话 ${shortSessionID(sessionID)} 分支出新会话？`)) return;
  elements["composer-status"].textContent = "正在分支出新会话…";
  try {
    const childID = await invoke("ForkSessionLatest", sessionID);
    elements["composer-status"].textContent = `已分支出新会话 ${shortSessionID(childID)}`;
    await refresh({ scroll: "bottom" });
  } catch (error) {
    elements["composer-status"].textContent = `分支失败：${error?.message || String(error)}`;
    showToast(error);
    // 同 ResumeSession：分支可能已部分切换视图，失败后拉权威快照收敛，
    // 避免后续输入路由到用户看不到的会话。
    try { await refresh({ scroll: "preserve" }); } catch { /* 快照重拉失败按 toast 为准 */ }
  } finally {
    elements["composer-status"].textContent = "";
    const latest = client.current();
    if (latest) {
      renderSessions(
        latest.sessions || sessions, latest.session || current,
        latest.capabilities || capabilities, latest.session_workspaces || sessionWorkspaces,
        latest.workspaces || workspaces
      );
    } else {
      rerenderSessions();
    }
  }
}

async function toggleSessionPin(sessionID) {
  closeSessionMenu();
  const meta = sessionMetaByID(sessionID);
  try {
    // 展示元数据是后端状态（随目录下发）：写入后刷新快照即可，浏览器不再自行
    // 记忆置顶，避免换窗口/换设备就丢失。
    await invoke("SetSessionMeta", sessionID, !meta.pinned, meta.alias || "", meta.sort_order || 0);
    await refresh({ scroll: false });
  } catch (error) {
    showToast(error);
  }
}

// beginSessionRename 让会话行就地改名（Enter 提交 / Esc 或失焦取消）。
//
// 为什么改名走 SetSessionMeta 的 alias 而不是另开一个"改名"接口：展示名本来就是
// 会话元数据的一部分（置顶 / 别名 / 排序同一条记录），别名一旦写进去，目录刷新后
// 所有窗口看到的都是同一个名字——浏览器不自己记一份"我改过名"。
// 留空 = 清掉别名（展示回落到自动生成的标题），这也是"改错了怎么退回去"的答案。
function beginSessionRename(sessionID) {
  closeSessionMenu();
  const row = document.querySelector(`[data-session-row="${CSS.escape(sessionID)}"]`);
  const title = row?.querySelector(".session-title");
  if (!row || !title || row.querySelector(".session-rename-input")) return;
  const meta = sessionMetaByID(sessionID);
  const input = document.createElement("input");
  input.type = "text";
  input.className = "session-rename-input";
  input.value = meta.alias || "";
  input.placeholder = "会话名（留空 = 用默认标题）";
  input.maxLength = 120;
  title.classList.add("hidden");
  row.insertBefore(input, title);
  input.focus();
  input.select();

  let settled = false;
  const finish = async commit => {
    if (settled) return;
    settled = true;
    input.remove();
    title.classList.remove("hidden");
    if (!commit) return;
    const alias = String(input.value || "").trim();
    try {
      await invoke("SetSessionMeta", sessionID, Boolean(meta.pinned), alias, meta.sort_order || 0);
      await refresh({ scroll: false });
    } catch (error) {
      showToast(error);
    }
  };
  input.addEventListener("keydown", event => {
    if (event.key === "Enter") { event.preventDefault(); finish(true); }
    if (event.key === "Escape") { event.preventDefault(); finish(false); }
  });
  input.addEventListener("blur", () => finish(false));
}

// ── 共享提示气泡（一条 DOM，委托到 [data-tip]）────────────────
// 数据形态：data-tip 用 \n 分行——第一行通常是完整标题，第二行是时间 / token。
// 首次悬停停顿后显示（鼠标扫过不闪提示）；气泡已热态或刚收起 300ms 内滑向相邻控件
// 时立即无缝切换（不重播入场延迟），并在滚动、失焦、Esc、点击时收起。
const TIP_DELAY_MS = 320;
const TIP_WARM_WINDOW_MS = 300;
let tipTarget = null;
let tipTimer = 0;
let tipClosedAt = 0;

function hideTip() {
  if (tipTimer) {
    window.clearTimeout(tipTimer);
    tipTimer = 0;
  }
  tipTarget = null;
  const host = elements["ui-tooltip"];
  if (host && !host.classList.contains("hidden")) {
    tipClosedAt = Date.now();
  }
  host?._springAnimation?.cancel?.();
  if (host) host._springAnimation = null;
  host?.classList.add("hidden");
}

function queueTip(target) {
  const host = elements["ui-tooltip"];
  if (!host || !target) {
    hideTip();
    return;
  }
  if (tipTarget === target && !host.classList.contains("hidden")) return;
  const warm = !host.classList.contains("hidden") || (Date.now() - tipClosedAt) <= TIP_WARM_WINDOW_MS;
  hideTip();
  tipTarget = target;
  if (warm) {
    paintTip(target, { instant: true });
    return;
  }
  tipTimer = window.setTimeout(() => {
    tipTimer = 0;
    paintTip(target, { instant: false });
  }, TIP_DELAY_MS);
}

function paintTip(target, { instant = false } = {}) {
  const host = elements["ui-tooltip"];
  const text = String(target?.dataset?.tip || "");
  if (!host || !text) return;
  // 纯文本节点拼装：提示内容来自标题/时间，绝不进 innerHTML。
  host.replaceChildren();
  text.split("\n").forEach((line, index) => {
    if (index > 0) host.append(document.createElement("br"));
    host.append(document.createTextNode(line));
  });
  host.classList.remove("hidden");
  const anchor = target.getBoundingClientRect();
  const box = host.getBoundingClientRect();
  const margin = 8;
  let left = anchor.left;
  let top = anchor.bottom + 6;
  if (left + box.width > window.innerWidth - margin) left = Math.max(margin, window.innerWidth - box.width - margin);
  if (top + box.height > window.innerHeight - margin) top = Math.max(margin, anchor.top - box.height - 6);
  host.style.left = `${Math.round(left)}px`;
  host.style.top = `${Math.round(top)}px`;
  if (!instant && !prefersReducedMotion()) {
    host._springAnimation?.cancel?.();
    host._springAnimation = animateSpring(host, "state", [
      { opacity: 0, transform: "translateY(-2px)" },
      { opacity: 1, transform: "translateY(0)" }
    ]);
    host._springAnimation?.finished?.then(() => {
      host._springAnimation?.cancel?.();
      host._springAnimation = null;
    }).catch(() => {});
  }
}

document.addEventListener("pointerover", event => {
  const target = event.target?.closest?.("[data-tip]");
  if (target) queueTip(target);
});
document.addEventListener("pointerout", event => {
  const target = event.target?.closest?.("[data-tip]");
  if (!target) return;
  if (event.relatedTarget && target.contains(event.relatedTarget)) return; // 行内移动不算离开
  if (tipTarget === target) hideTip();
});
document.addEventListener("focusin", event => {
  const target = event.target?.closest?.("[data-tip]");
  if (target) queueTip(target); // 键盘聚焦也给同样的信息（可访问性）
});
document.addEventListener("focusout", hideTip);
document.addEventListener("scroll", hideTip, true);
document.addEventListener("keydown", event => {
  if (event.key !== "Escape") return;
  hideTip();
  closeSessionMenu();
});
document.addEventListener("click", event => {
  if (state.openSessionMenu === "") return;
  if (event.target?.closest?.(".session-more, #session-menu")) return; // ⋯ 段与浮层菜单内部自己处理
  closeSessionMenu();
});
// 浮层菜单挂在 body 上（不在 #session-list 里），点击要单独分派给同一套动作：
// 先把菜单收掉（免得 confirm 弹窗期间它还悬着），再执行动作。
document.addEventListener("click", event => {
  const item = event.target?.closest?.("#session-menu button");
  if (!item || item.disabled) return;
  const data = { ...item.dataset };
  closeSessionMenu();
  void dispatchSessionListAction(data);
});
// 菜单是"贴住 ⋯ 按钮"的浮层：滚动/缩放后位置会失效，直接关掉比跟错位置稳。
document.addEventListener("scroll", () => closeSessionMenu(), true);
window.addEventListener("resize", () => {
  closeSessionMenu();
  // 侧栏宽度上限按视口动态计算：窗口变小要把已存宽度收回到可用范围，避免
  // 超出容器把主视图挤成 0（内容详情宽度由 CSS 封顶，无需在这里收回）。
  applyPanelWidths();
  // 输入框会因换行/字体重排而变高（--composer-h 是队列叠与对话区留白的依据）。
  syncComposerMetrics();
});

// sessionRow 渲染一条会话条目。条目刻意分成两段（用户口径）：
//   标题段：状态点 + 完整标题（CSS 省略号截断），**不在条目里放时间/ token**；
//   ⋯ 段：省略号按钮常驻在行尾，点开是一个**浮层选项菜单**（见 syncSessionMenu），
//          不再向右撑出三个按钮。
// 时间与 token 只在鼠标常驻（或键盘聚焦）时随完整标题一起出现在共享提示气泡里
// ——data-tip 的第一行是完整标题，第二行是「时间 · tokens」。
function sessionRow(session, currentID, nameIndex = 1) {
  // 保留的"新建会话"草稿槽位已撤回：未发送输入不再在会话列表里占一行
  // （draft 语义改由「未完成会话」承担）；无 ID 的行直接不渲染。
  if (session.id === "") return "";
  const active = session.id === currentID;
  const resuming = session.id === state.resumingSessionID;
  const pinned = Boolean(session.meta?.pinned);
  const updated = session.updated_at
    ? new Date(session.updated_at).toLocaleString([], { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" })
    : "当前会话";
  const tokens = session.token_count ? `${session.token_count} tokens` : "";
  const tip = [updated, tokens].filter(Boolean).join(" · ");
  // 无标题回退走共享判据 sessionDisplayTitle（2026-11-12 口径 + QA 2026-11-13
  // M3 收敛）：别名 > 行名 > 本地标题记忆 > "未命名会话"。定时任务创建后没跑成、
  // GUI 启动的草稿槽位都可能没有标题，切走后索引行名也可能仍为空——裸 session
  // id 既读不懂也点不开，只属于 tooltip/调试面，不进条目正文。
  const display = resuming ? "恢复中…" : sessionDisplayTitle(session, sessionTitleFromMemory(session.id));
  const label = display + titleSuffix(nameIndex);
  // 行首状态点：事实来自全局状态表（本次刷新刚落好）。恢复中的行是本端临时事实
  // （切到未驻留会话时的后台冷加载），按 restoring 语气出蓝点——状态词仍归后端，
  // 这里只是把"我正在恢复"这一条客户端事实喂进同一个派生器。
  const facts = sessionStatus.read(session.id);
  const dot = renderSessionDot(resuming ? { ...facts, status: "restoring" } : facts);
  // 文字徽标只留状态点表达不了的词：同一个状态不许既有色点又有徽标（低装饰密度）。
  const statusChip = SESSION_CHIP_STATUSES.includes(String(session.status || ""))
    ? `<span class="session-status is-${escapeHtml(session.status)}">${sessionStatusLabel(session.status)}</span>`
    : "";
  const menuOpen = state.openSessionMenu !== "" && state.openSessionMenu === session.id;
  const pinLabel = pinned ? " · 已置顶" : "";
  const relTime = formatRelativeSessionTime(session.updated_at || session.created_at);
  return `<div class="session-row${active ? " is-active" : ""}${pinned ? " is-pinned" : ""}${menuOpen ? " is-menu-open" : ""}" data-session-row="${escapeHtml(session.id)}" data-session-pinned="${pinned ? "true" : "false"}"${active ? ' aria-current="true"' : ""}>
    <button class="stack-button session-button session-title ${active ? "active" : ""}" data-session="${escapeHtml(session.id)}" ${resuming ? "disabled" : ""} data-tip="${escapeHtml(`${label}\n${tip}`)}" aria-label="${escapeHtml(`${label}${pinLabel} · ${tip}`)}">
      <span class="entry-name">${pinned ? `<span class="session-pin-mark" aria-hidden="true">${icon("star", 13)}</span>` : ""}${dot} ${escapeHtml(label)}</span>${statusChip}
    </button>
    ${relTime ? `<span class="session-row-time" aria-hidden="true">${escapeHtml(relTime)}</span>` : ""}
    <span class="session-more session-row-actions">
      <button class="session-row-quick-btn${pinned ? " is-pinned" : ""}" type="button" data-pin-session="${escapeHtml(session.id)}" title="${pinned ? "取消置顶" : "置顶会话"}" aria-label="${pinned ? "取消置顶" : "置顶会话"}">${icon(pinned ? "star" : "star-outline", 12)}</button>
      <button class="session-row-quick-btn is-danger" type="button" data-session-del="${escapeHtml(session.id)}" title="删除会话" aria-label="删除会话">${icon("close", 12)}</button>
      <button class="session-more-toggle" type="button" data-session-more="${escapeHtml(session.id)}" aria-expanded="${menuOpen}" aria-haspopup="menu" title="更多操作" aria-label="更多操作">${icon("more", 13)}</button>
    </span>
  </div>`;
}

// ── ⋯ 浮层菜单（选项面板）────────────────────────────────────
// 菜单挂在 body 上（position: fixed）：左栏是可滚动容器，行内绝对定位会被裁掉。
// 菜单项与行内动作同源（同一批 data-* 键），点击复用 onSessionListClick 的分派。

function sessionMenuHTML(sessionID) {
  const pinned = Boolean(sessionMetaByID(sessionID)?.pinned);
  return `<button type="button" class="session-menu-item" role="menuitem" data-pin-session="${escapeHtml(sessionID)}">${icon(pinned ? "star-outline" : "star", 13)}${pinned ? "取消置顶" : "置顶会话"}</button>
    <button type="button" class="session-menu-item" role="menuitem" data-rename-session="${escapeHtml(sessionID)}">${icon("message", 13)}重命名会话</button>
    <button type="button" class="session-menu-item" role="menuitem" data-fork="${escapeHtml(sessionID)}">${icon("branch", 13)}分支出新会话</button>
    <div class="session-menu-sep" role="separator"></div>
    <button type="button" class="session-menu-item is-danger" role="menuitem" data-session-del="${escapeHtml(sessionID)}">${icon("close", 13)}删除会话</button>`;
}

// syncSessionMenu 让浮层菜单与 state.openSessionMenu 保持一致（开 / 关 / 跟随重绘）。
function syncSessionMenu() {
  const sessionID = state.openSessionMenu;
  const menus = document.querySelectorAll("#session-menu");
  if (!sessionID || !elements["session-list"]) {
    menus.forEach(node => node.remove());
    return;
  }
  const toggle = elements["session-list"].querySelector(`[data-session-more="${CSS.escape(sessionID)}"]`)
    || elements["pinned-session-list"]?.querySelector?.(`[data-session-more="${CSS.escape(sessionID)}"]`);
  if (!toggle) {
    menus.forEach(node => node.remove());
    return;
  }
  const menu = menus[0] || document.createElement("div");
  menu.id = "session-menu";
  menu.className = "session-menu";
  menu.setAttribute("role", "menu");
  menu.setAttribute("aria-label", "会话操作");
  menu.innerHTML = sessionMenuHTML(sessionID);
  if (!menus.length) document.body.appendChild(menu);
  positionSessionMenu(menu, toggle);
}

// positionSessionMenu 把菜单贴在 ⋯ 按钮旁：默认下方右对齐；下方放不下就翻到上方，
// 左右都夹在视口内。
function positionSessionMenu(menu, toggle) {
  const anchor = toggle.getBoundingClientRect();
  menu.style.visibility = "hidden";
  menu.style.top = "0px";
  menu.style.left = "0px";
  const box = menu.getBoundingClientRect();
  const gap = 4;
  let top = anchor.bottom + gap;
  if (top + box.height > window.innerHeight - 8) top = Math.max(8, anchor.top - box.height - gap);
  let left = anchor.right - box.width;
  if (left < 8) left = 8;
  if (left + box.width > window.innerWidth - 8) left = Math.max(8, window.innerWidth - box.width - 8);
  menu.style.top = `${Math.round(top)}px`;
  menu.style.left = `${Math.round(left)}px`;
  menu.style.visibility = "";
}

// sessionStatusLabel 只服务**文字徽标**：状态点能表达的词（running / queued /
// restoring / awaiting_approval）已经由 session-status.js 的语义色点 + 精确可访问词
// 承担，不在这里再认一遍（两份状态映射必然漂移，宪法 §7.3）。剩下的只是状态点
// 没有颜色、只能靠文字说的两个词。
function sessionStatusLabel(status) {
  if (status === "draft") return "草稿";
  if (status === "archived") return "已归档";
  return "";
}

function shortSessionID(id) {
  const value = String(id || "");
  return value.length > 18 ? `${value.slice(0, 8)}…${value.slice(-6)}` : value;
}

function renderRuntime(runtime) {
  // 顶栏不再显示 provider · model / 用量（用户口径 2026-10-31）：同样的事实仍在
  // 「运行时详情」弹窗的 #runtime-details 里，这里只负责那一块与两条拉条的读数。
  // 两处 innerHTML 都按输入签名幂等（D1）：运行细节与权限芯片组都在每份快照上
  // 重跑，内容没变就不重建节点（芯片重建会丢键盘焦点，它就在 composer 上方）。
  const runtimeSignature = runtimeRenderSignature(runtime);
  writePanelHTML(elements["runtime-details"], runtimeSignature, [
    ["Model", runtime.model || "—"],
    ["Provider", runtime.provider || "—"],
    ["Plugin", runtime.plugin || "—"],
    ["Tools", String(runtime.visible_tools?.length || 0)]
  ].map(([key, value]) => `<dt>${escapeHtml(key)}</dt><dd>${escapeHtml(value)}</dd>`).join(""));

  // composer 两条独立拉条的权威读数（缺字段的旧投影/冷加载空 runtime 由组件自己忽略）。
  composerKnobs.setReasoningEffort(runtime.reasoning_effort);
  composerKnobs.setLoopLimit(runtime.loop_limit);
  renderPermissionControls(runtime, runtimeSignature);
}

// 「允许联网」开关的 DOM 宿主：与「允许操作电脑」**并列**、**同一控件结构**
// （同一个 label.perm-desktop-toggle > input[type=checkbox] > 文本 结构，复用同一套
// CSS token），由 app.js 就地创建——gui/frontend/dist/index.html 是他人独占面，
// 本批不动它，因此也不注册进 elements 白名单（该白名单要求 id 必须出现在
// index.html 里，见 element-registry.test.mjs）。
//
// 图标用 icon-registry.js 已注册名（globe），可访问名称保留在 input 的 aria-label。
let allowNetToggle = null;

// ensureAllowNetToggle 在「允许操作电脑」之后**就地**插入「允许联网」开关（同一
// 分组内并列）；幂等：已建好就直接返回。
function ensureAllowNetToggle() {
  if (allowNetToggle) return allowNetToggle;
  const desktop = elements["allow-desktop"];
  const host = desktop?.closest?.(".perm-desktop-toggle");
  if (!host || !host.parentNode) return null;
  const label = document.createElement("label");
  label.id = "perm-net-toggle";
  label.className = "perm-desktop-toggle";
  label.setAttribute("data-agent-only", "");
  const input = document.createElement("input");
  input.id = "allow-net";
  input.type = "checkbox";
  input.setAttribute("aria-label", "允许联网");
  const glyph = document.createElement("span");
  glyph.setAttribute("data-icon", "globe");
  glyph.setAttribute("data-icon-size", "12");
  const caption = document.createElement("span");
  caption.textContent = "允许联网";
  label.append(input, glyph, caption);
  host.after(label);
  hydrateIcons(label);
  allowNetToggle = input;
  input.addEventListener("change", onAllowNetToggleChange);
  return input;
}

// 权限 v2 S4b（2026-11-22）：S3c 移走权限芯片后，这里换成**四模式单选** +
// 「允许操作电脑」收窄开关 + 「允许联网」开关（两者并列、同一结构）。四件事都从
// 快照投影取值，前端不维护第二份判据：
//   - 选中态 ← runtime.permission_profile（模块层 currentProfile 负责 fail-closed）；
//   - 选项标签/说明 ← runtime.permission_profiles（后端目录，前端不写死中文名）；
//   - 开关 checked ← runtime.allow_desktop（缺字段 = false）；
//   - 联网开关 checked ← runtime.allow_net（缺字段 = false；旧后端缺字段即降级为关）。
// 开关**始终可编辑**：只有 full 模式下桌面开关才真的影响桌面效果，联网开关只有
// 可写档位（确认 / 自主）才由它决定，但用户需要知道"这一档能不能联网"，所以不按
// 模式隐藏/禁用（只给一个 is-inactive 观感 + 如实说明）。
// 计划模式提示是静态文案（S4b.3），只按当前模式显隐，不新增后端调用。
function renderPermissionControls(runtime, runtimeSignature = runtimeRenderSignature(runtime)) {
  const options = profileOptions(runtime);
  const group = elements["perm-profile-group"];
  if (group) {
    writePanelHTML(group, runtimeSignature, options.map(option => {
      // title 用后端目录的 description（缺失时退回 label）；前端不补自造说明。
      const hint = profileHint(option.id, runtime) || option.label;
      return `<button type="button" class="perm-profile-chip${option.active ? " is-on" : ""}" role="radio" aria-checked="${String(option.active)}" data-permission-profile="${escapeHtml(option.id)}" title="${escapeHtml(hint)}">${escapeHtml(option.short)}</button>`;
    }).join(""));
  }
  const activeOption = options.find(option => option.active) || options[0];
  const profileID = currentProfile(runtime);
  const applies = desktopToggleAppliesTo(profileID);
  const desktopOn = Boolean(runtime?.allow_desktop);
  // 联网开关的两个值先算出来（触发胶囊的标题与开关本体的渲染都要用）。
  const netOn = Boolean(runtime?.allow_net);
  const netApplies = netToggleAppliesTo(profileID);
  if (elements["perm-selector-label"] && activeOption) {
    elements["perm-selector-label"].textContent = activeOption.short;
  }
  if (elements["perm-selector-trigger"] && activeOption) {
    const hint = profileHint(activeOption.id, runtime) || activeOption.label;
    const desktopNote = applies && desktopOn ? " · 已允许操作电脑" : "";
    const netNote = netApplies && netOn ? " · 已允许联网" : "";
    elements["perm-selector-trigger"].title = `权限模式：${activeOption.label}${desktopNote}${netNote}${hint && hint !== activeOption.label ? `（${hint}）` : ""}`;
    elements["perm-selector-trigger"].dataset.permissionProfile = activeOption.id;
  }
  if (elements["perm-selector-desktop-dot"]) {
    elements["perm-selector-desktop-dot"].classList.toggle("hidden", !(applies && desktopOn));
  }
  const toggle = elements["allow-desktop"];
  if (toggle) {
    toggle.checked = desktopOn;
    // 观感跟随"开关是否真的起作用"，但 disabled 从不设置：其余模式下仍可预先声明。
    const host = toggle.closest?.(".perm-desktop-toggle");
    host?.classList.toggle("is-applicable", applies);
    host?.classList.toggle("is-inactive", !applies);
  }
  // 「允许联网」：与桌面开关并列渲染，语义由 netToggleAppliesTo / netToggleHint 如实
  // 表达（plan 永不可联网、full 恒可联网、只有可写档位由它决定）。
  const netToggle = ensureAllowNetToggle();
  if (netToggle) {
    netToggle.checked = netOn;
    const host = netToggle.closest?.(".perm-desktop-toggle");
    host?.classList.toggle("is-applicable", netApplies);
    host?.classList.toggle("is-inactive", !netApplies);
    if (host) host.title = netToggleHint(profileID);
  }
  // 计划模式入口（S4b.3）：静态提示，只按当前模式显隐，不新增后端调用。
  elements["perm-plan-hint"]?.classList.toggle("hidden", profileID !== "plan");
}

// setPermissionChipsDisabled 在切模式请求在途时锁住单选，避免连点产生交错回执；
// 请求结束后由随后的快照重绘恢复可点。
function setPermissionChipsDisabled(disabled) {
  for (const chip of elements["perm-profile-group"]?.querySelectorAll?.("button") || []) {
    chip.disabled = Boolean(disabled);
  }
}

// permissionProfilePending 是"切模式请求在途"的本地闸门（纯 UI，不进快照）。
let permissionProfilePending = false;

// renderPlugins 渲染左栏「插件 Skill」页的插件列表 + 该插件的 Skill 目录。
//
// **这一页只看不切（2026 用户定调）**：点插件只是把本页停到它上面、列出它随包携带的
// Skill，**不调用 SwitchPlugin** —— 改进程级激活态只走 `#` 命令（input_router 的
// pluginRoute）与定时任务的装配面。因此：
//   - `runtime.plugin` 是**只读现状**：列表里用一枚「当前」点标记，页面状态也照它显示；
//   - `state.selectedPlugin` 是本页自己的停留位（纯视图，切走再回来还在）。
//
// 每个插件除名字 / 描述，还要回答"这个插件从哪来"——用户当面问过「这些前端显示出来的
// plugin 我没在我的 plugins/ 下见过」。来源读数（source_kind/source_url/source_root）
// 由后端下发，判定与文案全在 plugin-source.js 的纯函数里，这里只做**摆位 + 转义**。
// Skill 目录随插件一起下发（PluginInfo.skills）：插件页不能只靠 runtime.skills，
// 那是当前激活插件的合并视图，切走就看不到别的插件带什么。
let lastPluginsRuntime = null;

function renderPlugins(runtime) {
  lastPluginsRuntime = runtime;
  const plugins = runtime.plugins || [];
  const currentName = runtime.plugin || "";
  elements["plugin-count"].textContent = String(plugins.length);
  // 停留位回落顺序：仍存在的旧选择 > 当前激活插件 > 第一个插件。
  if (!plugins.some(plugin => plugin.name === state.selectedPlugin)) {
    state.selectedPlugin = plugins.some(plugin => plugin.name === currentName)
      ? currentName
      : (plugins[0]?.name || "");
  }
  const selected = plugins.find(plugin => plugin.name === state.selectedPlugin) || null;
  // 插件清单 / 管理头按输入签名幂等（D1）：清单没变就不重写列表（重写会丢
  // 焦点与滚动位置），停留位或来源标签变化才重画。签名见 pluginsRenderSignature。
  const pluginSignature = pluginsRenderSignature(runtime, state.selectedPlugin);
  writePanelHTML(elements["plugin-list"], pluginSignature, plugins.map(plugin => {
    const source = pluginSourceBadge(plugin);
    // 来源标签**可见**（不能只靠 tooltip）：local 必须一眼看出是"本机自建"；类型未登记
    // 时这枚标签是"来源未登记"（判据①：那是"不知道谁给的"，不是"随发行包"）。
    const badge = source.label
      ? `<span class="chip" title="${escapePluginSourceText(source.note)}">${escapePluginSourceText(source.label)}</span>`
      : "";
    const title = source.note ? ` title="${escapePluginSourceText(source.note)}"` : "";
    const isSelected = plugin.name === state.selectedPlugin;
    const isCurrent = plugin.name === currentName;
    const skillCount = Array.isArray(plugin.skills) ? plugin.skills.length : 0;
    const currentBadge = isCurrent ? `<span class="chip plugin-entry-status">当前</span>` : "";
    return `
    <button class="stack-button plugin-entry${isSelected ? " selected" : ""}${isCurrent ? " is-current" : ""}" data-plugin="${escapeHtml(plugin.name)}" aria-pressed="${isSelected}"${title}>
      <span class="plugin-entry-name">${icon("plugin", 14)}<span>${escapeHtml(plugin.name)}</span></span>
      <span class="plugin-entry-meta">
        ${currentBadge}
        <span class="chip plugin-entry-count">${skillCount} 个 Skill</span>
        ${badge}
      </span>
    </button>`;
  }).join(""));
  if (elements["plugin-management-title"]) {
    elements["plugin-management-title"].textContent = selected?.name || "插件管理";
  }
  if (elements["plugin-management-description"]) {
    elements["plugin-management-description"].textContent =
      selected?.description || "浏览各插件随包携带的 Skill；这一页只做查看与管理，不切换当前插件。";
  }
  if (elements["plugin-management-state"]) {
    const isCurrent = selected && selected.name === currentName;
    elements["plugin-management-state"].textContent = selected ? (isCurrent ? "当前使用" : "仅查看") : "未选择";
    elements["plugin-management-state"].classList.toggle("is-on", Boolean(isCurrent));
  }
  if (elements["plugin-management-meta"]) {
    if (!selected) {
      writePanelHTML(elements["plugin-management-meta"], pluginSignature, '<span class="chip">暂无插件</span>');
    } else {
      const source = pluginSourceBadge(selected);
      const skillCount = Array.isArray(selected.skills) ? selected.skills.length : 0;
      writePanelHTML(elements["plugin-management-meta"], pluginSignature, [
        `<span class="chip">插件 ${escapeHtml(selected.name)}</span>`,
        `<span class="chip">随包 ${skillCount} 个 Skill</span>`,
        source.label ? `<span class="chip" title="${escapePluginSourceText(source.note)}">来源：${escapePluginSourceText(source.label)}</span>` : "",
        source.hint ? `<span class="chip" title="${escapePluginSourceText(source.note)}">${escapePluginSourceText(source.hint)}</span>` : ""
      ].filter(Boolean).join(""));
    }
  }
  renderSelectedPluginSkills(runtime);
  syncPluginDetailView();
  renderRoleManagement(runtime);
  // 「角色设置 → 默认 plugin」下拉同源：插件清单随快照来，刷一次就重画一次。
  renderRoleSettingsOptions();
}

let roleMgmtState = {
  selectedID: "",
  category: "all",
  isCreating: false,
  tab: "roles"
};
let lastRoleCatalog = [];
let roleCatalogFetching = false;

function setManagementTab(tab) {
  const active = tab === "plugins" ? "plugins" : "roles";
  roleMgmtState.tab = active;
  elements["role-management-pane"]?.classList.toggle("hidden", active !== "roles");
  elements["plugin-management-pane"]?.classList.toggle("hidden", active !== "plugins");
}

function applyRoleCatalog(profiles, runtime = lastPluginsRuntime || {}) {
  const roles = mergeRoleCatalog(profiles);
  lastRoleCatalog = roles;
  setAgentProfiles(roles);
  if (!roleMgmtState.isCreating && !roles.some(r => r.id === roleMgmtState.selectedID)) {
    roleMgmtState.selectedID = roles[0]?.id || "";
  }
  if (elements["role-count"]) {
    elements["role-count"].textContent = String(roles.length);
  }
  if (elements["role-list"]) {
    elements["role-list"].innerHTML = renderRoleList(roles, roleMgmtState.isCreating ? "" : roleMgmtState.selectedID, roleMgmtState.category);
    elements["role-list"].querySelector(".role-category-bar")?.classList.add("scroll-edges-x");
  }
  if (elements["role-management-pane"]) {
    const selected = roles.find(r => r.id === roleMgmtState.selectedID) || roles[0] || null;
    elements["role-management-pane"].innerHTML = renderRoleManagementPane(selected, {
      plugins: runtime?.plugins || [],
      presets: roles,
      isCreating: roleMgmtState.isCreating
    });
    hydrateIcons(elements["role-management-pane"]);
  }
  setManagementTab(roleMgmtState.tab);
  try { renderDotStageGuide(); } catch {}
}

async function reloadRoleCatalogFromBackend() {
  if (roleCatalogFetching || typeof bridge()?.AgentProfileList !== "function") return;
  roleCatalogFetching = true;
  try {
    const listed = await invoke("AgentProfileList");
    if (Array.isArray(listed)) {
      applyRoleCatalog(listed, lastPluginsRuntime || {});
    }
  } catch {
    // 快照已提供时静默忽略按需刷新失败
  } finally {
    roleCatalogFetching = false;
  }
}

function renderRoleManagement(runtime = lastPluginsRuntime || {}) {
  const backendProfiles = Array.isArray(runtime?.agent_profiles) ? runtime.agent_profiles : null;
  if (backendProfiles && backendProfiles.length > 0) {
    applyRoleCatalog(backendProfiles, runtime);
    return;
  }
  applyRoleCatalog(lastRoleCatalog.length > 0 ? lastRoleCatalog : (backendProfiles || []), runtime);
  if (lastRoleCatalog.length === 0) {
    void reloadRoleCatalogFromBackend();
  }
}

elements["new-role"]?.addEventListener("click", () => {
  openRoleInDotStage(null, { isCreating: true });
});
elements["role-list"]?.addEventListener("click", event => {
  const catBtn = event.target?.closest?.("[data-role-category]");
  if (catBtn) {
    roleMgmtState.category = catBtn.dataset.roleCategory || "all";
    renderRoleManagement();
    return;
  }
  const roleBtn = event.target?.closest?.("[data-role-id]");
  if (!roleBtn) return;
  const roleID = roleBtn.dataset.roleId || "";
  openRoleInDotStage(roleID, { isCreating: false });
});
elements["role-management-pane"]?.addEventListener("click", async event => {
  if (event.target?.closest?.("#role-apply-preset")) {
    const presetID = document.getElementById("role-preset-select")?.value || "";
    const preset = lastRoleCatalog.find(p => p.id === presetID);
    if (!preset) return;
    if (roleMgmtState.isCreating) {
      const idInput = document.getElementById("role-edit-id");
      if (idInput && !idInput.value.trim()) idInput.value = `${preset.id}-custom`;
    }
    const nameInput = document.getElementById("role-edit-name");
    const catSelect = document.getElementById("role-edit-category");
    const policySelect = document.getElementById("role-edit-policy");
    const pluginSelect = document.getElementById("role-edit-plugin");
    const skillsInput = document.getElementById("role-edit-skills");
    const descInput = document.getElementById("role-edit-desc");
    const promptInput = document.getElementById("role-edit-prompt");
    if (nameInput) nameInput.value = preset.name;
    if (catSelect) catSelect.value = preset.domain || preset.category;
    if (policySelect) policySelect.value = preset.tools_policy;
    if (pluginSelect) pluginSelect.value = preset.plugins?.[0] || "";
    if (skillsInput) skillsInput.value = (preset.skills || []).join(", ");
    if (descInput) descInput.value = preset.description || "";
    if (promptInput) promptInput.value = preset.system_prompt || "";
    return;
  }
  if (event.target?.closest?.("#role-delete-btn")) {
    const targetID = roleMgmtState.selectedID;
    if (!targetID) return;
    try {
      await invoke("AgentProfileDelete", targetID);
      roleMgmtState.selectedID = "";
      closeDotStageTab(`role:${targetID}`);
      await reloadRoleCatalogFromBackend();
      await refresh({ scroll: false }).catch(() => {});
      showToast({ message: `已删除 Role：${targetID}` });
    } catch (error) {
      showToast(error);
    }
  }
});
elements["role-management-pane"]?.addEventListener("submit", async event => {
  const form = event.target?.closest?.("#role-editor-form");
  if (!form) return;
  event.preventDefault();
  const id = String(document.getElementById("role-edit-id")?.value || "").trim();
  const name = String(document.getElementById("role-edit-name")?.value || "").trim() || id;
  if (!id) {
    showToast({ message: "Role 标识（ID）不能为空" });
    return;
  }
  const pluginVal = String(document.getElementById("role-edit-plugin")?.value || "").trim();
  const skillsVal = String(document.getElementById("role-edit-skills")?.value || "")
    .split(/[,，]/)
    .map(s => s.trim())
    .filter(Boolean);
  const existing = lastRoleCatalog.find(r => r.id === id);
  const entry = {
    id,
    name,
    domain: String(document.getElementById("role-edit-category")?.value || "general"),
    kind: existing?.kind || "subagent",
    tools_policy: String(document.getElementById("role-edit-policy")?.value || "readwrite"),
    plugins: pluginVal ? [pluginVal] : [],
    skills: skillsVal,
    description: String(document.getElementById("role-edit-desc")?.value || "").trim(),
    system_prompt: String(document.getElementById("role-edit-prompt")?.value || "").trim()
  };
  try {
    await invoke("AgentProfileSave", entry);
    roleMgmtState.isCreating = false;
    roleMgmtState.selectedID = id;
    await reloadRoleCatalogFromBackend();
    await refresh({ scroll: false }).catch(() => {});
    showToast({ message: `已保存 Role：${name}` });
  } catch (error) {
    showToast(error);
  }
});

// 插件页的 Skill 目录：跟着**停留位**走（不是 runtime.plugin）。旧后端不带宽 skills
// 字段时回落到 runtime.skills（当前激活插件的合并视图），页面不至于空成一张白纸。
function renderSelectedPluginSkills(runtime) {
  const plugins = runtime.plugins || [];
  const selected = plugins.find(plugin => plugin.name === state.selectedPlugin) || null;
  const skills = selected && Array.isArray(selected.skills) ? selected.skills : null;
  if (skills) {
    renderSkillList(skills, `插件 ${selected.name} 没有随包携带 Skill。`);
    return;
  }
  renderSkillList(runtime.skills || [], "当前没有可召回的 Skill。");
}

// 插件页详情子页签（plugin.md / README / Skill 管理）与 Skill SKILL.md 阅读态。
const pluginDetailState = {
  subtab: "skills",
  selectedSkill: "",
  rawMode: false,
  lastPlugin: "",
  cache: new Map(),
  requestSeq: 0
};

function pluginDocCacheKey(pluginName, kind, skillName = "") {
  return `${pluginName}::${kind}::${skillName}`;
}

function setPluginSubtab(subtab) {
  const next = (subtab === "plugin_md" || subtab === "readme") ? subtab : "skills";
  const wasSkillsWithDoc = next === "skills" && pluginDetailState.subtab === "skills" && Boolean(pluginDetailState.selectedSkill);
  pluginDetailState.subtab = next;
  pluginDetailState.rawMode = false;
  if (wasSkillsWithDoc || next !== "skills") {
    pluginDetailState.selectedSkill = "";
  }
  syncPluginDetailView();
}

function syncPluginDetailView() {
  const pluginName = state.selectedPlugin || "";
  if (pluginDetailState.lastPlugin !== pluginName) {
    pluginDetailState.lastPlugin = pluginName;
    pluginDetailState.selectedSkill = "";
    pluginDetailState.rawMode = false;
  }

  const active = pluginDetailState.subtab;
  const tabMap = [
    ["plugin-subtab-plugin-md", "plugin_md"],
    ["plugin-subtab-readme", "readme"],
    ["plugin-subtab-skills", "skills"]
  ];
  for (const [id, key] of tabMap) {
    const el = elements[id];
    if (!el) continue;
    const isActive = active === key;
    el.classList.toggle("is-active", isActive);
    el.setAttribute("aria-selected", String(isActive));
  }

  const docPane = elements["plugin-doc-pane"];
  const skillSection = elements["plugin-skill-section"];
  const skillNote = elements["plugin-skill-note"];
  const skillList = elements["skill-list"];
  const skillDocPane = elements["plugin-skill-doc-pane"];

  if (active === "skills") {
    setAnimatedViewVisibility(docPane, false);
    setAnimatedViewVisibility(skillSection, true);
    const viewingSkill = Boolean(pluginName && pluginDetailState.selectedSkill);
    skillNote?.classList.toggle("hidden", viewingSkill);
    setAnimatedViewVisibility(skillList, !viewingSkill);
    setAnimatedViewVisibility(skillDocPane, viewingSkill);
    if (viewingSkill) {
      void loadAndRenderPluginDoc(skillDocPane, pluginName, "skill_md", pluginDetailState.selectedSkill, { showBack: true });
    }
    return;
  }

  setAnimatedViewVisibility(skillSection, false);
  setAnimatedViewVisibility(docPane, true);
  if (!pluginName) {
    if (docPane) docPane.innerHTML = renderPluginDocView({ kind: active });
    return;
  }
  void loadAndRenderPluginDoc(docPane, pluginName, active, "", { showBack: false });
}

async function loadAndRenderPluginDoc(host, pluginName, kind, skillName, { showBack = false } = {}) {
  if (!host) return;
  const cacheKey = pluginDocCacheKey(pluginName, kind, skillName);
  const cached = pluginDetailState.cache.get(cacheKey);
  if (cached) {
    host.innerHTML = renderPluginDocView({
      kind,
      plugin: pluginName,
      skill: skillName,
      doc: cached,
      rawMode: pluginDetailState.rawMode,
      showBack
    });
    return;
  }

  const seq = ++pluginDetailState.requestSeq;
  // 按前端宪法 A12：MOTION_FEEDBACK_MS（100ms）延迟后再显示读取中状态文字，避免本地瞬时返回造成闪烁。
  const loadingTimer = setTimeout(() => {
    if (pluginDetailState.requestSeq !== seq) return;
    host.innerHTML = renderPluginDocView({
      kind,
      plugin: pluginName,
      skill: skillName,
      loading: true,
      showBack
    });
  }, MOTION_FEEDBACK_MS);

  try {
    const doc = await invoke("ReadPluginDocument", pluginName, kind, skillName);
    clearTimeout(loadingTimer);
    if (pluginDetailState.requestSeq !== seq) return;
    pluginDetailState.cache.set(cacheKey, doc);
    host.innerHTML = renderPluginDocView({
      kind,
      plugin: pluginName,
      skill: skillName,
      doc,
      rawMode: pluginDetailState.rawMode,
      showBack
    });
  } catch (error) {
    clearTimeout(loadingTimer);
    if (pluginDetailState.requestSeq !== seq) return;
    host.innerHTML = renderPluginDocView({
      kind,
      plugin: pluginName,
      skill: skillName,
      error: error?.message || String(error || "读取文档失败"),
      showBack
    });
  }
}

for (const id of ["plugin-subtab-plugin-md", "plugin-subtab-readme", "plugin-subtab-skills"]) {
  elements[id]?.addEventListener("click", () => {
    setPluginSubtab(elements[id]?.dataset?.pluginSubtab || "skills");
  });
}

elements["skill-list"]?.addEventListener("click", event => {
  const row = event.target?.closest?.("button[data-skill]");
  if (!row) return;
  const skillName = row.dataset.skill || "";
  if (!skillName || !state.selectedPlugin) return;
  pluginDetailState.subtab = "skills";
  pluginDetailState.selectedSkill = skillName;
  pluginDetailState.rawMode = false;
  syncPluginDetailView();
});

for (const paneId of ["plugin-doc-pane", "plugin-skill-doc-pane"]) {
  elements[paneId]?.addEventListener("click", event => {
    if (event.target?.closest?.("[data-plugin-doc-back]")) {
      const previousSkill = pluginDetailState.selectedSkill;
      pluginDetailState.selectedSkill = "";
      pluginDetailState.rawMode = false;
      syncPluginDetailView();
      if (previousSkill) {
        const trigger = Array.from(elements["skill-list"]?.querySelectorAll?.("button[data-skill]") || [])
          .find(btn => btn.dataset.skill === previousSkill);
        trigger?.focus?.();
      }
      return;
    }
    if (event.target?.closest?.("[data-plugin-doc-toggle-raw]")) {
      pluginDetailState.rawMode = !pluginDetailState.rawMode;
      syncPluginDetailView();
    }
  });
}

// 插件页选插件：**纯视图**，只改停留位并重画本页（绝不 invoke SwitchPlugin）。
// 容器上一条委托（列表每次重绘不再逐行绑监听）。
elements["plugin-list"]?.addEventListener("click", event => {
  const button = event.target?.closest?.("button[data-plugin]");
  if (!button) return;
  const name = button.dataset.plugin || "";
  if (!name) return;
  roleMgmtState.tab = "plugins";
  if (name === state.selectedPlugin) {
    setManagementTab("plugins");
    return;
  }
  state.selectedPlugin = name;
  pluginDetailState.selectedSkill = "";
  pluginDetailState.rawMode = false;
  if (lastPluginsRuntime) renderPlugins(lastPluginsRuntime);
});

// 插件页刷新键：**重扫磁盘**（不是只重拉快照）。落点是 sessiond 的
// plugins_reload——与 agent 工具同一实现：新增插件立即出现、被删的消失、
// 被改的（含当前激活插件）先停用再按新定义重激活；不改激活态本身。
// 刷新期间列表沿用既有 is-switching 皮（降不透明度 + 禁点），成功后再拉
// 一次权威快照；失败把后端错误原样提示，不画"刷新成功"。
elements["plugin-refresh"]?.addEventListener("click", async () => {
  const button = elements["plugin-refresh"];
  if (!button || button.disabled) return;
  button.disabled = true;
  button.setAttribute("aria-busy", "true");
  elements["plugin-list"]?.classList.add("is-switching");
  try {
    await invoke("ReloadPlugins");
    pluginDetailState.cache.clear();
    await refresh({ scroll: false });
    syncPluginDetailView();
  } catch (error) {
    showToast(error);
  } finally {
    elements["plugin-list"]?.classList.remove("is-switching");
    button.removeAttribute("aria-busy");
    button.disabled = false;
  }
});

// 角色展示文案：角色词表本体由后端 AccountRoles() / RoleAccounts() 下发，
// 这里只补中文展示名与说明，不决定"有哪些角色"。
const ACCOUNT_ROLE_META = Object.freeze({
  agent: { title: "主会话", desc: "默认交互式工程助手" },
  subagent: { title: "子代理", desc: "独立任务执行（默认低思考强度）" },
  goalplan: { title: "目标规划", desc: "深度推理与里程碑拆解" },
  teammate: { title: "团队成员", desc: "多代理协作与工作项执行（未配回退 agent）" },
  dot: { title: "常驻管家", desc: "Dot 管家与 IM 会话（未配回退 agent）" },
});

let cachedAccountRoles = [];
let cachedRolePreferredAccounts = {};

async function syncRoleAccounts() {
  try {
    const [rolesRes, roleAccountsRes] = await Promise.all([
      invoke("AccountRoles").catch(() => null),
      invoke("RoleAccounts").catch(() => null),
    ]);
    if (Array.isArray(rolesRes) && rolesRes.length) {
      cachedAccountRoles = rolesRes.filter(Boolean);
    }
    if (Array.isArray(roleAccountsRes)) {
      const nextPreferred = {};
      const discovered = [];
      for (const item of roleAccountsRes) {
        const role = String(item?.role || "").trim();
        if (!role) continue;
        discovered.push(role);
        if (item?.account) nextPreferred[role] = String(item.account).trim();
      }
      cachedRolePreferredAccounts = nextPreferred;
      if (!cachedAccountRoles.length && discovered.length) {
        cachedAccountRoles = discovered;
      }
    }
  } catch {
    // 宿主暂不可用时保留已有缓存，不阻断设置页展示。
  }
  renderSettingsAccountOverview(lastAccountsRuntime);
}

// renderSettingsAccountOverview 是设置页「模型与账户」的唯一落点：
// 按角色分组展示账户，提供按角色「+ 添加」、逐账号「编辑（含模型/API Key/思考强度）」
// 「删除」与角色优先账户切换（SetRoleAccount / SelectAccount）。
function renderSettingsAccountOverview(runtime = lastAccountsRuntime) {
  const host = elements["settings-account-overview"];
  if (!host) return;
  const accounts = Array.isArray(runtime?.accounts) ? runtime.accounts : [];
  const activeName = runtime?.account || "";
  const roleOrder = [];
  const seenRoles = new Set();
  const pushRole = role => {
    const key = String(role || "").trim();
    if (!key || seenRoles.has(key)) return;
    seenRoles.add(key);
    roleOrder.push(key);
  };
  for (const role of cachedAccountRoles) pushRole(role);
  for (const role of Object.keys(cachedRolePreferredAccounts)) pushRole(role);
  for (const account of accounts) pushRole(account?.role || "agent");
  if (!roleOrder.length) {
    for (const role of Object.keys(ACCOUNT_ROLE_META)) pushRole(role);
  }

  const groups = new Map(roleOrder.map(role => [role, []]));
  for (const account of accounts) {
    const role = String(account?.role || "agent").trim() || "agent";
    if (!groups.has(role)) {
      groups.set(role, []);
      roleOrder.push(role);
    }
    groups.get(role).push(account);
  }

  const prefSig = roleOrder.map(r => `${r}=${cachedRolePreferredAccounts[r] || ""}`).join("|");
  const signature = `${accountsRenderSignature(runtime, "")}::roles=${roleOrder.join(",")}::pref=${prefSig}`;

  const html = roleOrder.map(role => {
    const meta = ACCOUNT_ROLE_META[role] || { title: role, desc: "自定义角色账户组" };
    const list = groups.get(role) || [];
    const preferred = cachedRolePreferredAccounts[role] || (role === "agent" ? activeName : "");
    const selectorHtml = list.length
      ? `<select class="settings-role-account-select" data-role-account-select="${escapeHtml(role)}" aria-label="${escapeHtml(role)} 角色优先账户">
          ${list.map(acc => {
            const name = acc.name || "";
            const selected = name && name === preferred ? " selected" : "";
            const label = `${name}${acc.model ? ` · ${acc.model}` : ""}`;
            return `<option value="${escapeHtml(name)}"${selected}>${escapeHtml(label)}</option>`;
          }).join("")}
        </select>`
      : "";
    const cardsHtml = list.length
      ? list.map(account => {
          const name = account.name || "—";
          const provider = account.provider || "继承 defaults";
          const model = account.model || "—";
          const winText = Number(account.context_window) > 0
            ? ` · 窗口 ${Math.round(Number(account.context_window) / 1000)}k`
            : "";
          const isSelected = name === preferred || (role === "agent" && name === activeName);
          const statusText = account.disabled
            ? "不可用"
            : (account.fallback ? "内置兜底" : (isSelected ? "当前使用" : "可用"));
          const keyBadge = account.api_key_set
            ? '<span class="badge is-subtle">已设密钥</span>'
            : '<span class="badge is-warn">未设密钥</span>';
          return `<div class="settings-account-card" data-account-name="${escapeHtml(name)}" data-account-role="${escapeHtml(role)}">
            <div class="settings-account-card-main">
              <div class="settings-account-card-head">
                <strong>${escapeHtml(name)}</strong>
                <span class="badge${isSelected && !account.disabled ? " is-active" : ""}">${escapeHtml(statusText)}</span>
                ${keyBadge}
              </div>
              <div class="muted">${escapeHtml(`${provider} · ${model}${winText}`)}</div>
            </div>
            <div class="settings-account-card-actions">
              <button type="button" class="secondary settings-account-btn" data-account-edit="${escapeHtml(name)}">编辑</button>
              <button type="button" class="secondary danger settings-account-btn" data-account-delete="${escapeHtml(name)}" data-account-role="${escapeHtml(role)}">删除</button>
            </div>
          </div>`;
        }).join("")
      : `<div class="settings-account-empty muted">${role === "agent"
          ? "尚未配置主会话账户，点击右侧「+ 添加」配置模型、API Key 与思考强度。"
          : "尚未配置该角色账户（未配置时默认回退 agent 档）。"}</div>`;

    return `<section class="settings-role-account-group" data-role-group="${escapeHtml(role)}">
      <div class="settings-role-account-head">
        <div class="settings-role-account-title">
          <strong>${escapeHtml(meta.title)}</strong>
          <code class="settings-role-code">${escapeHtml(role)}</code>
          <span class="badge">${list.length}</span>
          <span class="muted settings-role-desc">${escapeHtml(meta.desc)}</span>
        </div>
        <div class="settings-role-account-controls">
          ${selectorHtml}
          <button type="button" class="secondary settings-account-btn" data-role-account-add="${escapeHtml(role)}">+ 添加</button>
        </div>
      </div>
      <div class="settings-role-account-list">${cardsHtml}</div>
    </section>`;
  }).join("");

  writePanelHTML(host, signature, html);
}

// renderAccounts 快照账户事实的唯一入口：只更新设置页概览与同源下拉，
// 不再维护右栏账户栏（已随旧状态面板删除）。
function renderAccounts(runtime) {
  lastAccountsRuntime = runtime;
  // 设置里的「默认 plugin」下拉同源：快照一刷新就跟着重画（弹窗开着也不落队）。
  renderRoleSettingsOptions();
  renderSettingsAccountOverview(runtime);
}

function renderSkillList(skills, emptyText = "当前插件没有可召回的 Skill。") {
  // Skill 的召回前缀是 `$`（`#` 是切换 Plugin、`/` 是命令）：与
  // application/core/input_router/router.go 的 skillRoute/pluginRoute 一字对应。
  // 这里曾写死成 `#`，于是用户用 `$goal` 召回的 Skill 在列表里显示成 `#goal`。
  if (elements["plugin-skill-count"]) rollNumber(elements["plugin-skill-count"], String(skills.length));
  // Skill 目录同样按输入签名幂等（D1）：插件没换、Skill 清单没变就不重写行。
  writePanelHTML(elements["skill-list"], pluginSkillsRenderSignature(skills, emptyText),
    renderPluginSkillRows(skills, emptyText));
}

// ── 代理树与主区父/子会话重定向 ──────────────────────────
// 代理树投影只有一份：subagent-graph.js 的 buildSubagentGraphDSL。
// 点击子代理节点或右栏「查看会话」时，直接复用主会话的 resumeSessionFromList
// 重定向刷新主对话区（不套第二层 overlay）；切换前缓存父树血缘，使面包屑在
// 子会话中仍展示「项目 / 父会话 / (里程碑) / 当前子会话」，点父节点即可切回。
// 子代理拓扑只归右栏「子代理」页，不在左栏出现，也不自动抢切左右侧栏标签。

function agentProjection(snapshot) {
  return {
    workspace: snapshot?.current_workspace || null,
    session: snapshot?.session || null,
    sessions: Array.isArray(snapshot?.sessions) ? snapshot.sessions : [],
    // 代理树数据源唯一入口：hub execution.subagent_list 回执 + 权威会话目录。
    agentTree: agentTreeSourceOf(snapshot)
  };
}

function findAgentNodeBySessionID(tree, sessionID) {
  const target = String(sessionID || "").trim();
  if (!tree || !target) return null;
  for (const row of flattenAgentTree(tree)) {
    if (row.node.sessionID === target) return row.node;
  }
  return null;
}

function findMainSessionID(tree) {
  if (!tree) return "";
  for (const row of flattenAgentTree(tree)) {
    if (row.node.kind === "mainagent" && row.node.sessionID) return row.node.sessionID;
  }
  return "";
}

function cacheParentAgentTreeBeforeChildSwitch(targetChildID = "") {
  const activeSessionID = String(client?.current?.()?.session?.id || "").trim();
  if (!lastAgentTree) return;
  if (!cachedParentAgentTree || activeSessionID === cachedParentSessionID) {
    cachedParentAgentTree = lastAgentTree;
    cachedParentSessionID = findMainSessionID(lastAgentTree) || activeSessionID;
  }
  cachedChildSessionID = String(targetChildID || "").trim();
}

// syncAgentTree 是一次快照推进的唯一代理树入口：投影 → 保留父子血缘 → 幂等写树行。
function syncAgentTree(snapshot) {
  const input = agentProjection(snapshot);
  agentTreeDSL = buildSubagentGraphDSL({
    agentTree: input.agentTree
  });
  const freshTree = buildAgentTree({ ...input, dsl: agentTreeDSL });
  const activeSessionID = String(snapshot?.session?.id || "").trim();
  const cachedChild = cachedParentAgentTree && activeSessionID && activeSessionID !== cachedParentSessionID
    ? findAgentNodeBySessionID(cachedParentAgentTree, activeSessionID)
    : null;
  // 切换在途保护：父快照可能仍带 activeSessionID===cachedParentSessionID（ResumeSession
  // 在飞），或刚到的子会话快照 activeSessionID===cachedChildSessionID。此时缓存必须留着，
  // 否则一次中间帧就会把父树清掉，子会话再也溯源不回主会话。
  const switchingInFlight = Boolean(cachedParentAgentTree && activeSessionID && (
    activeSessionID === cachedParentSessionID
    || (cachedChildSessionID && activeSessionID === cachedChildSessionID)
  ));
  if (cachedChild && cachedChild.kind === "subagent") {
    lastAgentTree = cachedParentAgentTree;
    agentMainConversationKey = cachedChild.key;
    cachedChildSessionID = activeSessionID;
  } else {
    if (!activeSessionID || !switchingInFlight) {
      cachedParentAgentTree = null;
      cachedParentSessionID = "";
      cachedChildSessionID = "";
    }
    if (switchingInFlight && activeSessionID === cachedChildSessionID && cachedParentAgentTree) {
      // 子会话已在视图里但节点暂时没在父树命中（回执慢一拍）：仍展示父树血缘，
      // 让主代理行/回主入口可点；高亮留给下一次命中。
      lastAgentTree = cachedParentAgentTree;
      agentMainConversationKey = "";
    } else {
      lastAgentTree = freshTree;
      const activeNode = findAgentNodeBySessionID(freshTree, activeSessionID);
      agentMainConversationKey = activeNode?.key || freshTree?.children?.[0]?.key || "";
    }
  }
  const host = elements["agent-tree-host"];
  const breadcrumb = elements["agent-tree-breadcrumb"];
  const body = elements["agent-tree-body"];
  const backButton = elements["agent-tree-back"];
  if (host) host.classList.toggle("hidden", !lastAgentTree);
  // 回到主会话：视图会话是代理树里的子代理节点时显示；点击走 closeAgentConversation
  // （既有唯一回退路由），不再复制一套父会话解析。
  const activeTreeRow = activeSessionID ? findAgentNodeBySessionID(lastAgentTree, activeSessionID) : null;
  const canBackToMain = Boolean(findMainSessionID(lastAgentTree)
    && ((activeTreeRow && activeTreeRow.kind === "subagent")
      || (cachedParentSessionID && cachedParentSessionID !== activeSessionID)));
  if (backButton) {
    backButton.classList.toggle("hidden", !canBackToMain);
    backButton.disabled = !canBackToMain;
  }
  const signature = `${agentTreeSignature(lastAgentTree)}|${agentMainConversationKey}`;
  if (breadcrumb) {
    const crumbHTML = renderAgentBreadcrumbHTML(lastAgentTree, { activeKey: agentMainConversationKey });
    writePanelHTML(breadcrumb, signature, crumbHTML);
  }
  if (body) {
    const html = renderAgentTreeHTML(lastAgentTree, { activeKey: agentMainConversationKey });
    if (writePanelHTML(body, signature, html)) hydrateIcons(body);
  }
}

// openAgentConversation 是「代理树节点 → 主对话区会话重定向」的唯一路由口。
// 直接通过 resumeSessionFromList 切换主会话视图（#conversation / #composer / 轨迹 / 状态栏），
// 无会话号的节点（没启动的 work item / 纯里程碑）走既有 node 详情页，不报错。
function openAgentConversation(key) {
  const node = findAgentNode(lastAgentTree, key);
  if (!node) return false;
  if (node.kind === "project" || node.kind === "mainagent") {
    return closeAgentConversation(node.sessionID || "");
  }
  if (node.kind !== "subagent") {
    if (node.nodeID) void openNodeDetail(node.nodeID);
    return false;
  }
  if (!node.sessionID) {
    if (node.nodeID) void openNodeDetail(node.nodeID);
    return false;
  }
  const activeSessionID = String(client?.current?.()?.session?.id || "").trim();
  if (node.sessionID === activeSessionID) {
    agentMainConversationKey = node.key;
    syncAgentTree(client?.current?.() || null);
    return true;
  }
  cacheParentAgentTreeBeforeChildSwitch(node.sessionID);
  agentMainConversationKey = node.key;
  void resumeSessionFromList(node.sessionID);
  return true;
}

// 「返回父/主会话」：直接重定向主对话区回父会话。
function closeAgentConversation(targetSessionID = "") {
  const parentID = String(targetSessionID || cachedParentSessionID || findMainSessionID(lastAgentTree) || "").trim();
  const activeSessionID = String(client?.current?.()?.session?.id || "").trim();
  if (parentID && parentID !== activeSessionID) {
    void resumeSessionFromList(parentID);
    return true;
  }
  cachedParentAgentTree = null;
  cachedParentSessionID = "";
  cachedChildSessionID = "";
  agentMainConversationKey = "";
  syncAgentTree(client?.current?.() || null);
  return false;
}

const agentConversationStates = new Map();
const AGENT_CONVERSATION_LIMIT = 200;
const AGENT_CONVERSATION_CACHE_LIMIT = 32;
// 子代理/teammate 输入的提交预算：只等这么久拿回执，超时就转轮询（下面
// startAgentConversationPoll）。取 1.5s 的理由是"反馈"而不是"等待"——一条回合可能跑
// 几分钟，把发送键钉在一次 RPC 上，用户只会看到按钮不动、以为没发出去。
const AGENT_CHAT_WAIT_MS = 1500;
// 轮询窗口：超过它就不再自动刷（用户仍可手动刷新），避免一个已经死掉的会话被无限轮询。
const AGENT_POLL_WINDOW_MS = 60000;

function agentConversationState(ref) {
  const normalized = normalizeAgentConversationRef(ref);
  const key = agentConversationKey(normalized);
  let state = agentConversationStates.get(key);
  if (state) {
    agentConversationStates.delete(key);
    agentConversationStates.set(key, state);
    return state;
  }
  state = {
    key, ref: normalized, page: null, loading: false, error: "", promise: null,
    sending: false, sendError: "", draft: "", pollTimer: 0,
    // pending = 乐观回显的正文（按下发送就画进流里，不等 RPC 回来）；
    // awaiting = 已经发出、正在等这条回合的第一条新记录（驱动状态行文案）。
    pending: "", awaiting: false
  };
  agentConversationStates.set(key, state);
  while (agentConversationStates.size > AGENT_CONVERSATION_CACHE_LIMIT) {
    const [oldestKey, oldest] = agentConversationStates.entries().next().value;
    if (oldest?.pollTimer) window.clearInterval(oldest.pollTimer);
    agentConversationStates.delete(oldestKey);
  }
  return state;
}

// invokeWithTimeout 给读面 RPC 加兜底超时：sessiond 被长流/板/文件锁拖住时，
// 面板不能永远停在「加载会话记录…」。超时是一条可展示的错误事实，不是静默。
function invokeWithTimeout(name, timeoutMs, ...args) {
  return Promise.race([
    invoke(name, ...args),
    new Promise((_, reject) => {
      window.setTimeout(() => reject(new Error(`${name} 接口 ${Math.round(timeoutMs / 1000)}s 未返回`)), timeoutMs);
    })
  ]);
}

// loadAgentConversation 读统一 ConversationView。先取一页拿 total，再从尾部
// 取最近记录：子代理会话需要看到“此刻在说什么”，不能把尾页挤到用户还得手动翻。
async function loadAgentConversation(ref, options = {}) {
  const state = agentConversationState(ref);
  if (state.promise) {
    if (options.force !== true) return state.promise;
    await state.promise;
    return loadAgentConversation(ref, { force: true });
  }
  const hadPage = Boolean(state.page);
  state.loading = !hadPage;
  state.error = "";
  if (!hadPage) paintAgentConversationSurfaces();
  state.promise = (async () => {
    try {
      const first = await invokeWithTimeout("ConversationView", 10000, state.ref, 0, AGENT_CONVERSATION_LIMIT);
      let page = first;
      const total = Number(first?.total) || 0;
      const shown = Array.isArray(first?.records) ? first.records.length : 0;
      if (total > shown) {
        page = await invokeWithTimeout(
          "ConversationView",
          10000,
          state.ref,
          Math.max(0, total - AGENT_CONVERSATION_LIMIT),
          AGENT_CONVERSATION_LIMIT
        );
      }
      state.page = page;
      return page;
    } catch (error) {
      if (!hadPage) {
        state.error = error?.message || String(error);
        state.page = null;
      }
      return null;
    } finally {
      state.loading = false;
      state.promise = null;
      paintAgentConversationSurfaces();
    }
  })();
  return state.promise;
}

function mountAgentConversationComposers(root = document) {
  for (const form of root?.querySelectorAll?.("[data-agent-chat-form]:not([data-agent-composer-mounted])") || []) {
    const ref = agentConversationTargetFromForm(form);
    const state = ref ? agentConversationState(ref) : null;
    mountAgentConversationPanel(form.closest?.(".agent-conversation-panel") || root, {
      ref,
      page: state?.page || null,
      loading: state?.loading === true,
      error: state?.error || "",
      sending: state?.sending === true,
      pending: state?.pending || "",
      notify: showToast
    });
    syncAgentComposerState(form);
  }
}

function refreshAgentConversationViews(root = document) {
  for (const panel of root?.querySelectorAll?.(".agent-conversation-panel") || []) {
    const form = panel.querySelector("[data-agent-chat-form]");
    const ref = agentConversationTargetFromForm(form);
    if (!ref) continue;
    const state = agentConversationState(ref);
    refreshAgentConversationPanel(panel, {
      ref,
      page: state.page,
      loading: state.loading,
      error: state.error,
      sending: state.sending,
      pending: state.pending || "",
      notify: showToast
    });
    syncAgentComposerState(form);
  }
}

function syncAgentComposerState(form) {
  const ref = agentConversationTargetFromForm(form);
  if (!ref) return;
  const state = agentConversationState(ref);
  const prompt = form.querySelector("textarea");
  const send = form.querySelector('button[type="submit"]');
  const status = form.querySelector(".composer-actions > span");
  if (prompt) {
    if (!prompt.matches(":focus") && prompt.value !== state.draft) prompt.value = state.draft;
    prompt.disabled = state.sending;
    prompt.placeholder = state.sending
      ? `正在发送到 ${ref.session_id}…`
      : ref.kind === "teammate"
        ? `继续对 ${ref.role || "teammate"} 说（${ref.work_item_id || "WorkItem"}）`
        : `继续对 ${ref.session_id} 说`;
  }
  if (send) send.disabled = state.sending;
  if (status) {
    // 状态行是这个输入框唯一"我说了话"的回执：发送中 → 已发出等回复 → 失败原因。
    // 三项都不成立时才是「该会话专属」这句静态说明。
    status.textContent = state.sendError
      ? state.sendError
      : state.sending ? "发送中…"
      : state.awaiting ? "已发出，等待回复…"
      : "该会话专属";
  }
  form.classList.toggle("is-running", state.sending || state.awaiting);
}

// submitAgentConversation 是子代理/teammate 输入框的**唯一**提交路径。
//
// 2026-10-29 用户实测「给他发消息他不收、没有及时反馈」的根因：这个函数当时**没有任何
// 调用点**（全仓只此一处定义）。模板的发送键是 `type="submit"`，没有 submit 监听就只剩
// 浏览器原生提交——按下发送什么都不会发生，Enter 也只会在 textarea 里换行。绑定见下方
// 的两条 document 委托。
//
// 三条反馈纪律：
//   1. 乐观回显：按下发送立刻把正文画进流里（state.pending），不等 RPC；
//   2. 不阻塞：只等 AGENT_CHAT_WAIT_MS 拿回执，超时转轮询（发送键不该被长回合钉住）；
//   3. 失败归还草稿：错误写状态行，正文回到输入框，用户不用重打。
async function submitAgentConversation(form) {
  const ref = agentConversationTargetFromForm(form);
  const prompt = form.querySelector("textarea");
  const text = String(prompt?.value || "");
  if (!ref?.session_id || !text.trim()) return;
  const state = agentConversationState(ref);
  if (state.sending) return;
  state.pending = text;
  state.draft = "";
  state.sendError = "";
  state.sending = true;
  paintAgentConversationSurfaces();
  try {
    const receipt = await invoke("ConversationChat", ref, text, AGENT_CHAT_WAIT_MS);
    if (receipt?.accepted !== true) throw new Error("子代理会话未接受这条输入");
    state.sending = false;
    state.awaiting = true;
    await loadAgentConversation(ref, { force: true });
    dropPendingIfEchoed(state, text);
    // timed_out = 回合还在跑（回执先到）：立刻进轮询，状态行显示"等待回复"，
    // 用户能看出消息被收下了，而不是盯着一个没动静的输入框。
    if (receipt.timed_out === true) startAgentConversationPoll(state);
    else state.awaiting = false;
  } catch (error) {
    state.sending = false;
    state.awaiting = false;
    state.pending = "";
    state.sendError = error?.message || String(error);
    state.draft = text;
  }
  paintAgentConversationSurfaces();
}

// dropPendingIfEchoed：后端已经把这句话写进记录时撤掉乐观回显，避免同一句话画两遍。
function dropPendingIfEchoed(state, text) {
  const records = state.page?.records;
  if (!state.pending || !Array.isArray(records)) return;
  const needle = text.trim();
  for (let index = records.length - 1; index >= 0; index -= 1) {
    const record = records[index];
    if (!record || typeof record !== "object") continue;
    const isUser = record.kind === "user" || record.role === "user";
    if (isUser && String(record.content ?? "").trim() === needle) {
      state.pending = "";
      return;
    }
  }
}

// 子代理/teammate 的输入框活在三个**动态重建**的宿主里（团队详情页、角色会话弹层、
// 节点详情弹层），逐次 addEventListener 会在重建后丢掉；所以在 document 上各挂一条
// 委托就够了。capture 阶段先跑：避免任何后续处理器再把这棵子树当成主 composer。
document.addEventListener("submit", event => {
  const form = event.target?.closest?.("[data-agent-chat-form]");
  if (!form) return;
  event.preventDefault();
  void submitAgentConversation(form);
}, true);

document.addEventListener("keydown", event => {
  if (event.key !== "Enter" || event.shiftKey || event.defaultPrevented) return;
  const area = event.target;
  if (!area?.matches?.("textarea") || !area.closest?.("[data-agent-chat-form]")) return;
  // 输入法组字中的 Enter 是"确认候选词"，不是发送（与主 composer 同一判据）。
  if (isComposingEnter(event, composerComposing)) return;
  event.preventDefault();
  area.closest("[data-agent-chat-form]").requestSubmit();
});

// startAgentConversationPoll 在回执超时后跟住这条回合。
//
// 口径：**跟着变化走**，不是"变一次就收工"。回合会连续写多条记录（思考、工具调用、
// 工具结果、正文），首次变化就停等于只看到第一帧，用户还是会觉得"没有反馈"。
// 停止条件只有两个：窗口用完（AGENT_POLL_WINDOW_MS），或连续 AGENT_POLL_IDLE_STREAK
// 次没有任何新记录（判定回合告一段落）。
const AGENT_POLL_IDLE_STREAK = 4;

function startAgentConversationPoll(state) {
  if (!state || state.pollTimer) return;
  const startedAt = Date.now();
  let lastSignature = JSON.stringify(state.page?.records?.at?.(-1) || null);
  let idle = 0;
  state.pollTimer = window.setInterval(async () => {
    const current = agentConversationStates.get(state.key) || state;
    const stop = () => {
      window.clearInterval(current.pollTimer);
      current.pollTimer = 0;
      current.awaiting = false;
      current.pending = "";
      paintAgentConversationSurfaces();
    };
    if (Date.now() - startedAt > AGENT_POLL_WINDOW_MS) {
      stop();
      return;
    }
    await loadAgentConversation(current.ref, { force: true });
    dropPendingIfEchoed(current, current.pending);
    const next = JSON.stringify(current.page?.records?.at?.(-1) || null);
    if (next !== lastSignature) {
      lastSignature = next;
      idle = 0;
      paintAgentConversationSurfaces();
      return;
    }
    idle += 1;
    if (idle >= AGENT_POLL_IDLE_STREAK) stop();
  }, 1500);
}

function paintAgentConversationSurfaces() {
  if (roleSessionDetail?.agentRef && rightPages.isOpen(roleDetailPageId(roleSessionDetail.roleName))) {
    renderRoleSessionView(roleSessionDetail.snapshot || null);
  }
  paintActiveNodeAgentConversation();
}

// 旧看板 `#team-board-view` 与团队详情页已随 B10d 退场：
// 本文件只保留主区工作台详情通道（goal / role）。

// ── 「目标」读面数据新鲜度（旧工作台子页已随 R9 删除）──────────────────
// 目标分区（看板 + 治理只读块 + goal 域 skill chips + GOAL 徽标）现在只由
// page-workbench.js 的 goalHtml 承载（复用 goal-board-view.js 的 renderGoalPanel），
// 暂停 / 继续也在那一页接线。app.js 不再持有目标面板的 DOM、标签判据或
// in-flight 快照轮询（页面拿的是主循环推进的同一份快照）。
//
// 保留面：goal-detail 详情子页（目标详情）与它的只读输入 lastGoalView /
// refreshGoalDetail —— 页面壳（源节点）在 index.html，开合归 openDetailPage。
// 详情数据源仍须每帧推进：旧的写入口 renderGoal 已随面板删除，只删不接就是
// 「打开详情是空的」。

// lastGoalView 是「目标」详情的只读输入（治理视图 + 最近用户输入）：
// 每帧由 syncGoalProjection 唯一写入（下面那处），打开时读它。
let lastGoalView = { governance: null, goalText: "" };

// latestUserInput 返回会话最近一条非空用户消息（目标文本数据源）。
// 应用自动提交的作业完成通知不是人说的话，不当「最近用户输入」（判据唯一在
// async-notice.js）：否则目标详情里那行小字会被通知正文顶掉。
function latestUserInput(snapshot) {
  const conversation = snapshot?.conversation || [];
  for (let index = conversation.length - 1; index >= 0; index -= 1) {
    const message = conversation[index];
    if (message?.role === "user" && message.content && String(message.content).trim()
      && !isAsyncCompletionNotice(message)) {
      return String(message.content).trim();
    }
  }
  return "";
}

// syncGoalProjection 是 lastGoalView 的**唯一**写入口（render() 每帧调用）。
//
// 只同步数据、不写任何旧面板 DOM（旧目标面板已删）；active 判据沿用
// `goal_governance.active`，与 page-workbench.js 的 goalHtml 是同一份后端投影，
// 这里不再造第二份"目标在不在跑"的判断。详情页开着就跟着这一帧重绘，关着不写
// （没有第二份可见状态要维护）。
function syncGoalProjection(snapshot) {
  const governance = snapshot?.runtime?.goal_governance?.active ? snapshot.runtime.goal_governance : null;
  const goalText = latestUserInput(snapshot);
  lastGoalView = { governance, goalText };
  if (rightPages.isOpen("goal-detail")) refreshGoalDetail();
}

// openGoalDetail 打开目标详情子页（保留的读视图入口）：只读，内容来自 lastGoalView。
function openGoalDetail() {
  openDetailPage("goal-detail", "goal-detail-page", "目标详情");
  refreshGoalDetail();
}

let goalDetailActiveTab = "overview";

// refreshGoalDetail 用最近一份只读输入重绘详情页。页面没开时**什么都不做**：
// 没有 active goal（或没有帧）时也不留旧内容，避免下次打开看到上一轮的残留。
function refreshGoalDetail() {
  const view = elements["goal-detail-view"];
  const title = elements["goal-detail-title"];
  if (!view || !rightPages.isOpen("goal-detail")) return;
  const governance = lastGoalView.governance;
  const body = governance ? renderGoalDetail(governance, lastGoalView.goalText, goalDetailActiveTab) : "";
  if (!body) {
    view.className = "goal-detail-view muted";
    view.innerHTML = "当前无可查看的目标";
    if (title) title.innerHTML = "<h2>目标详情</h2>";
    return;
  }
  const active = governance.stack && governance.stack.length ? governance.stack[governance.stack.length - 1] : null;
  if (title) {
    // 页头只留标题：右栏页签已经写着「目标详情」，再写一行 eyebrow 小字是冗余说明。
    title.innerHTML = `<h2>${escapeHtml(String(active?.title || governance.title || "目标"))}</h2>`;
  }
  view.className = "goal-detail-view";
  view.innerHTML = body;
}

// 目标详情页**不再有第二个关闭入口**（2026-12-18）：面板内的 ✕ 已删除，
// 关页只走右栏页签上的 ×（right-pages.js 为每个页面生成的
// .right-page-tab-close → rightPages.closePage）。两份关闭入口会让用户犹豫按哪个。
// 弹窗时代的遮罩点关闭 / Esc 语义随弹窗一起删除：页面有页签 ×，不抢全局 Esc。
elements["goal-detail-view"]?.addEventListener("click", event => {
  const tab = event.target.closest?.("[data-goal-tab]");
  if (!tab) return;
  const next = String(tab.dataset.goalTab || "");
  if (!next) return;
  goalDetailActiveTab = next;
  const frame = tab.closest(".goal-detail-frame");
  if (!frame) return;
  frame.querySelectorAll("[data-goal-tab]").forEach(btn => {
    const active = btn.dataset.goalTab === next;
    btn.classList.toggle("is-active", active);
    btn.setAttribute("aria-selected", active ? "true" : "false");
  });
  frame.querySelectorAll("[data-goal-panel]").forEach(panel => {
    panel.classList.toggle("is-active", panel.dataset.goalPanel === next);
  });
});

// lastPlanDsl 保存最近一次渲染的 Plan DSL（节点详情弹窗的数据源；
// 权威 JSON 来自 snapshot.runtime.plan，弹窗只读展示）。
// lastAgentTreeSource 保存代理树投影（agent-tree-source.js；节点不在 Plan
// 快照里时详情弹窗的兜底数据源）。
let lastPlanDsl = null;
let lastAgentTreeSource = null;

// refreshPlanDetailData 只刷新详情弹窗的数据面（Plan DSL + 代理树投影），
// 不做任何面板 DOM 渲染：工作台读面由页面模块（page-workbench.js /
// page-subagent.js）消费同一份快照；详情弹窗数据源保持 Plan/代理树
// 权威投影（planToDSL 只算不改 DOM）。
function refreshPlanDetailData(snapshot) {
  lastPlanDsl = planToDSL(snapshot?.runtime?.plan);
  lastAgentTreeSource = agentTreeSourceOf(snapshot);
}

// 工作表格 →面板 DOM 的渲染链已随旧工作台面板删除：任务分区只在
// page-workbench.js 里由 renderWorkbenchSummary 渲染，后台子代理在
// page-subagent.js 里由拓扑 + 信息卡承载。app.js 不再有第二份摘要视图。


// findSubagentTreeNode 在代理树投影里按 id 找节点（遍历只有数据源一份）。
function findSubagentTreeNode(nodeID) {
  return findAgentTreeSourceNode(lastAgentTreeSource, nodeID);
}

// renderScheduledTaskPanel 渲染定时周期任务面板：数据来自 snapshot.runtime
// （权威投影，调度器状态变化经 runtime.changed 增量带到）；任务只读展示，
// 新建按钮常驻（命令白名单来自 runtime.scheduled_commands）。
function renderScheduledTaskPanel(runtime) {
  const tasks = Array.isArray(runtime.scheduled_tasks) ? runtime.scheduled_tasks : [];
  elements["scheduled-task-count"].textContent = String(tasks.length);
  elements["scheduled-task-view"].innerHTML = renderScheduledTasks(tasks);
}

// roleSessionDetail 记录当前打开的员工会话视图目标（身份 + 视图内可切换的员工名单）：
// 刷新键、切员工、以及 team.changed 事件都要靠它原样重放/换人，而不是从 DOM 里猜。
// 名册来源是团队看板的在编名单（roleSessionTargets，见下）。
let roleSessionDetail = null;

function roleSessionTargets() {
  return [];
}

function roleDetailPageId(roleName) {
  return `role:${String(roleName || "").trim()}`;
}

async function openRoleSessionDetail(roleName, roleSessionID, workItemID) {
  const name = String(roleName || "").trim();
  if (!name) return;
  const workItem = String(workItemID || "").trim();
  const sessionID = String(roleSessionID || "").trim();
  try {
    if (workItem) {
      const ref = normalizeAgentConversationRef({
        kind: "teammate",
        session_id: sessionID,
        main_session_id: String(client.current()?.session?.id || ""),
        team_id: "",
        role: name,
        work_item_id: workItem
      });
      roleSessionDetail = {
        roleName: name, roleSessionID: sessionID, workItem,
        live: true, agentRef: ref, members: roleSessionTargets(), snapshot: null
      };
      renderRoleSessionView(null);
      openDetailPage(roleDetailPageId(name), "role-session-page", roleDisplayName(name));
      await loadAgentConversation(ref);
      return;
    }
    const snapshot = await invoke("AgentTeamRoleSnapshot", "", name, sessionID);
    roleSessionDetail = {
      roleName: name, roleSessionID: sessionID, workItem: "",
      live: false, members: roleSessionTargets(), snapshot
    };
    renderRoleSessionView(snapshot);
    openDetailPage(roleDetailPageId(name), "role-session-page", roleDisplayName(name));
  } catch (error) {
    showToast(error);
  }
}

// roleSessionLiveTools 是按**角色会话**缓存的有界实时工具活动（teammate.tool.* 载荷）。
//
// 它刻意不进快照：那是"此刻在做什么"的瞬态，权威记录在角色会话投影里（AgentTeamRoleSnapshot）。
// 缓存按角色会话分组 → 打开的是哪一位就只画哪一位；没打开的在缓存里等着（切回来立刻有）。
// 有界（只留最近 ROLE_LIVE_TOOL_LIMIT 条）：一轮 ReAct 可以跑很多步，无界积累会把详情
// 面板撑成流水账。
const ROLE_LIVE_TOOL_LIMIT = 40;
const roleSessionLiveTools = new Map();

// applyTeammateToolActivity 收下一条 teammate 工具活动（started/completed 同 ID → upsert）。
//
// 这是**逐帧**的热更新路径（subagent.tool.* 的员工侧对称面）：不改快照、不跑 RPC——
// 载荷本身就是这一步的读数，直接并进缓存后重绘开着的详情。视图没开、或开的不是这位，
// 就只记忆不重绘（切过去时自然带出来）。
function applyTeammateToolActivity(payload) {
  const roleSessionID = String(payload?.role_session_id || "");
  const id = String(payload?.id || "");
  if (!roleSessionID || !id) return;
  const steps = roleSessionLiveTools.get(roleSessionID) || [];
  const index = steps.findIndex(step => step.id === id);
  if (index >= 0) steps[index] = payload;
  else steps.push(payload);
  if (steps.length > ROLE_LIVE_TOOL_LIMIT) steps.splice(0, steps.length - ROLE_LIVE_TOOL_LIMIT);
  roleSessionLiveTools.set(roleSessionID, steps);

  const detail = roleSessionDetail;
  if (!detail || detail.roleSessionID !== roleSessionID) return;
  if (!rightPages.isOpen(roleDetailPageId(detail.roleName))) return;
  if (!detail.snapshot) return;
  renderRoleSessionView(detail.snapshot);
}

// renderRoleSessionView 只重绘视图内容（标题 + 正文），不动页面开合：刷新键、切员工
// 与实时工具活动都复用它，避免"刷新一下详情页闪一下"。
function renderRoleSessionView(snapshot) {
  const detail = roleSessionDetail || { roleName: "", roleSessionID: "", members: [] };
  if (detail.agentRef) {
    const state = agentConversationState(detail.agentRef);
    elements["role-session-title"].innerHTML =
      `<span class="eyebrow">teammate · 这件事的会话</span><h2>${escapeHtml(roleDisplayName(detail.roleName))} · ${escapeHtml(detail.workItem || "—")}</h2>`;
    const existing = elements["role-session-view"].querySelector?.(".agent-conversation-panel");
    if (existing?.dataset.agentConversation === agentConversationKey(detail.agentRef)) {
      elements["role-session-view"].className = "role-session-view is-agent-conversation";
      refreshAgentConversationViews(elements["role-session-view"]);
      return;
    }
    elements["role-session-view"].className = "role-session-view is-agent-conversation";
    elements["role-session-view"].innerHTML = renderAgentConversationPanel(state.page, {
      ref: detail.agentRef,
      loading: state.loading,
      error: state.error,
      sending: state.sending,
      pending: state.pending || ""
    });
    mountAgentConversationComposers(elements["role-session-view"]);
    return;
  }
  elements["role-session-title"].innerHTML = `<span class="eyebrow">角色会话 · 只读观察面</span><h2>${escapeHtml(roleDisplayName(detail.roleName))}</h2>`;
  elements["role-session-view"].className = "role-session-view";
  // 实时工具活动按角色会话取（没有就是空数组：渲染件据此不画空壳）。
  const liveTools = roleSessionLiveTools.get(detail.roleSessionID) || [];
  elements["role-session-view"].innerHTML = renderRoleSessionDetail(snapshot, { ...detail, liveTools });
}

// refreshRoleSessionDetail 重取当前视图目标的快照（刷新键 / team.changed 事件）：
// 权威读数走这条**拉取**路；"此刻在做什么"走 teammate.tool.* 的**推送**路（不进快照）。
// 页面的可见性判据只有 rightPages.isOpen：关着就不拉，也不回写。
async function refreshRoleSessionDetail() {
  const detail = roleSessionDetail;
  if (!detail || !detail.roleName) return;
  if (!rightPages.isOpen(roleDetailPageId(detail.roleName))) return;
  try {
    if (detail.agentRef) {
      await loadAgentConversation(detail.agentRef, { force: true });
      return;
    }
    const snapshot = await invoke("AgentTeamRoleSnapshot", "", detail.roleName, detail.roleSessionID);
    // 取数期间用户可能已切到别人/关掉视图：只有目标还是同一份时才回写。
    if (roleSessionDetail === detail) {
      detail.snapshot = snapshot;
      renderRoleSessionView(snapshot);
    }
  } catch (error) {
    showToast(error);
  }
}

function closeRoleSessionDetail() {
  const detail = roleSessionDetail;
  roleSessionDetail = null;
  if (detail?.roleName) rightPages.closePage(roleDetailPageId(detail.roleName));
}

// 工作台页的下钻（目标卡 / 里程碑 / Work Item / 成员 / 「当前会话」chip）→ 既有
// 详情子页。页面只在自己的根节点上委托并发 WORKBENCH_DETAIL_EVENT（不 import 本文件、
// 不调详情页函数），这里是**唯一**转调点：事件名与 detail 形状都来自 page-workbench.js，
// 两边没有第二份字符串判据。转调失败不外抛——一次点击没打开不该把渲染循环带崩。
//
// 页内翻页（data-team-queue-goto）不走这条通道：那是页面自己的 DOM 操作。
document.addEventListener(WORKBENCH_DETAIL_EVENT, event => {
  const detail = event?.detail || {};
  try {
    if (detail.kind === "goal") {
      openGoalDetail();
      return;
    }
    if (detail.kind === "role") {
      if (detail.role) {
        void Promise.resolve(
          openRoleSessionDetail(detail.role, detail.session, detail.item || "")
        ).catch(error => showToast(error));
      }
      return;
    }
    if (detail.kind === "node") {
      if (detail.id) {
        void Promise.resolve(openNodeDetail(detail.id)).catch(error => showToast(error));
      }
      return;
    }
  } catch (error) {
    showToast(error);
  }
});

elements["role-session-close"]?.addEventListener("click", closeRoleSessionDetail);
// 角色会话页的委托：刷新键 / 切员工。遮罩点关闭随弹窗语义一起删除——页面靠页签 ×
// 与 ✕ 关，不再有一条"点页面空白处就关掉"的路径。
elements["role-session-page"]?.addEventListener("click", event => {
  if (event.target.closest?.("[data-role-session-refresh]")) {
    refreshRoleSessionDetail();
    return;
  }
  const swap = event.target.closest?.("[data-role-session-switch]");
  if (swap?.dataset.roleSessionSwitch) {
    openRoleSessionDetail(swap.dataset.roleSessionSwitch, swap.dataset.roleSessionSwitchSid);
  }
});

// ── 档案夹 → 会话：把工作树文件"抽出来"发出去（拖拽） ────────────────────────
// 纯映射在 file-drop.js（可脱 DOM 单测），这里只做 DOM/Bridge 接线：
//   1) 工作树文件行 draggable（worktree-view.js 输出 data-file-drag）；
//   2) dragstart 把**相对路径**写进 dataTransfer（自定义 mime + text/plain 兜底）；
//   3) 聊天框与消息队列是 drop 目标（队列每次重渲染都换 DOM，所以用 document 委托）：
//      草稿非空 → 只把引用追加到草稿（不打断用户正在写的话，更不替他发出去）；
//      草稿为空 → 整条交出去发送：会话在跑时后端排进消息队列，就渲染成聊天框上沿
//      的那叠排队卡片；空闲时就是一条普通消息。复用 composer 的提交路径（语义、
//      清除草稿、刷新都与手打发送完全一致），不另开一条发送通道。
const FILE_DROP_TARGETS = "#composer, .message-queue";
let fileDropTarget = null;

function fileDropZone(node) {
  return node?.closest?.(FILE_DROP_TARGETS) || null;
}

function setFileDropZone(zone) {
  if (fileDropTarget === zone) return;
  fileDropTarget?.classList?.remove("is-drop-target");
  fileDropTarget = zone;
  fileDropTarget?.classList?.add("is-drop-target");
}

function dropPayload(transfer) {
  if (!transfer) return {};
  let mime = "";
  let text = "";
  try { mime = transfer.getData(FILE_DRAG_MIME) || ""; } catch { mime = ""; }
  try { text = transfer.getData("text/plain") || ""; } catch { text = ""; }
  return { mime, text, files: Array.from(transfer.files || []) };
}

// transferFiles 取一次 drop / 粘贴载荷里的 File。
//
// 为什么 items 与 files 都要看：微信 / 剪贴板给的是 DataTransferItem（getAsFile 更
// 可靠），资源管理器给的主要是 files；两者可能只出现一边。按 documentFileKey
// （名字 + 字节数 + lastModified）去重，避免同一次投放被算成两份。
// **必须在事件回调里同步调用**：DataTransferItem 在事件结束后不再可用。
function transferFiles(transfer) {
  if (!transfer) return [];
  const files = [];
  const seen = new Set();
  const push = file => {
    if (!file) return;
    const key = documentFileKey(file);
    if (seen.has(key)) return;
    seen.add(key);
    files.push(file);
  };
  for (const item of Array.from(transfer.items || [])) {
    if (item?.kind !== "file") continue;
    try { push(item.getAsFile?.()); } catch { /* 目录项等拿不到 File */ }
  }
  for (const file of Array.from(transfer.files || [])) push(file);
  return files;
}

// transferHasUriList 判这次拖拽是不是"网页链接 / 图片地址"（没有文件字节）。
// 判据只在 composerDropDiagnostic 里一份（types 列表），这里不另写一套。
function transferHasUriList(transfer) {
  return composerDropDiagnostic(transfer).uriList;
}

// reportComposerDropDiagnostic 把一次投放的原始形状打到诊断日志。
//
// 微信虚拟文件的现场：没有 File、没有路径，只有一个奇怪的 types 列表。三者
// （types / files.length / items.length）不记下来，用户只会得到"拖了没反应"。
function reportComposerDropDiagnostic(stage, diagnostic) {
  try {
    console.warn("[composer-drop]", stage, {
      types: diagnostic.types,
      files: diagnostic.fileCount,
      items: diagnostic.itemCount,
      uriList: diagnostic.uriList
    });
  } catch { /* 诊断不许影响投放本身 */ }
}

// ── Wails 原生文件投放（路径通道）─────────────────────────────────────────
// 两条通道并存：HTML5 drop 给 File（有字节、能做缩略图），Wails OnFileDrop 给
// 绝对路径（微信 / 临时文件拿不到字节时由宿主当场读盘）。两者可能同时看到同一份
// 文件，因此上传前都要过同一个 200ms 账本——先 claim 的那条才继续。
const composerDropLedger = createComposerDropLedger();

// installWailsDropTarget 把 composer（及其子元素）声明成原生投放目标。
//
// Wails runtime 只对 `--wails-drop-target: drop` 的元素触发 OnFileDrop；自定义属性
// 会继承，所以挂在 form 上就能覆盖输入框、chip 条与按钮区。
function installWailsDropTarget() {
  for (const node of [elements.composer, elements.prompt]) {
    if (!node?.style?.setProperty) continue;
    try { node.style.setProperty("--wails-drop-target", "drop"); } catch { /* 无样式宿主 */ }
  }
}

// installWailsFileDrop 注册 window.runtime.OnFileDrop。
//
// 非 Wails 预览（直接在浏览器里打开 dist）没有 window.runtime，就退化为只有
// HTML5 通道；不伪造一个"原生路径"回调。
function installWailsFileDrop() {
  installWailsDropTarget();
  const runtime = window.runtime;
  if (typeof runtime?.OnFileDrop !== "function") return;
  try {
    runtime.OnFileDrop((_x, _y, paths) => {
      // 原生回调没有 dataTransfer：只记路径条数，不把用户目录写进日志。
      reportComposerDropDiagnostic("wails-native", {
        types: ["Files"],
        fileCount: Array.from(paths || []).length,
        itemCount: 0,
        uriList: false
      });
      void attachComposerPaths(paths);
    }, true);
  } catch (error) {
    console.warn("[composer-drop] 原生投放注册失败，退回 HTML5 通道：", error?.message || error);
  }
}

// attachComposerPaths 处理 Wails 原生 drop 的一组绝对路径。
//
// 顺序固定：Inspect（拿 name/size/mtime 去重）→ claim（与 HTML5 抢同一份文件）→
// AttachComposerPath（Go 当场读字节并落进会话媒体分区）。任何一步失败都要说话。
async function attachComposerPaths(paths) {
  const list = Array.from(paths || []).filter(value => typeof value === "string" && value.trim() !== "");
  if (list.length === 0) return;
  const sessionID = client.current()?.session?.id;
  if (!sessionID) {
    showToast("当前没有可用会话，附件无法附上");
    return;
  }
  let images = 0;
  let documents = 0;
  for (const path of list) {
    let info;
    try {
      info = await invoke("InspectComposerPath", path);
    } catch (error) {
      showToast(composerPathFailureMessage(fileNameOfPath(path), error));
      continue;
    }
    const claim = {
      name: String(info?.name || fileNameOfPath(path)),
      size: Number(info?.bytes) || 0,
      lastModified: Number(info?.modified_ms) || 0
    };
    if (!composerDropLedger.claim(claim)) continue;
    // 回给 Attach 的仍是 OnFileDrop 给的源路径；Inspect 刻意不下发绝对路径。
    const kind = await attachComposerPath(sessionID, path, info);
    if (kind === "image") images += 1;
    if (kind === "document") documents += 1;
  }
  if (images > 0) showToast(`已附 ${images} 张图片，随下一条消息一起发给模型`);
  if (documents > 0) showToast(`已附 ${documents} 份文档`);
}

// attachComposerPath 把一条已通过 Inspect 的原生路径挂进当前会话；返回种类或空串。
async function attachComposerPath(sessionID, path, info) {
  const kind = info?.kind === "document" ? "document" : (info?.kind === "image" ? "image" : "");
  const name = String(info?.name || fileNameOfPath(path));
  if (kind === "") {
    showToast(`不支持「${name}」：${SUPPORTED_ATTACHMENT_SUMMARY}`);
    return "";
  }
  const file = {
    name,
    type: String(info?.mime_type || ""),
    size: Number(info?.bytes) || 0,
    lastModified: Number(info?.modified_ms) || 0
  };
  // 闸门：图片与 HTML5 通道共用前端闸门（类型 / 大小 / 数量 / 重复）；文档的
  // 大小已由桥面 InspectComposerPath 按 dto 的两条线判过（软线只提示、硬线才拒），
  // 这里只查重复——同一份文件不得在桥面接受后被 UI 再拒一次。
  if (kind === "image") {
    const reject = attachmentReject(file, [
      ...composerAttachments,
      ...composerPendingAttachments.filter(item => item.kind === "image")
    ]);
    if (reject) { showToast(reject); return ""; }
  } else {
    if (documentIsDuplicate(file, composerDocuments)) {
      showToast(`文档「${name}」已经附上了`);
      return "";
    }
    // 软线提示由桥面算好（SizeNotice 与 dto 同一份文案），这里只负责说出口。
    const softNotice = String(info?.size_notice || "") || documentSizeNotice(file);
    if (softNotice) showToast(softNotice);
  }
  composerPendingSequence += 1;
  const pending = {
    key: `pending-${composerPendingSequence}`,
    kind,
    name,
    status: "pending",
    fileKey: kind === "document" ? documentFileKey(file) : "",
    thumbUrl: ""
  };
  composerPendingAttachments.push(pending);
  insertComposerPendingChip(pending);
  try {
    const attachment = await invoke("AttachComposerPath", sessionID, path);
    if (client.current()?.session?.id !== sessionID) {
      failComposerPending(pending);
      return "";
    }
    const ref = String(attachment?.ref || "");
    if (ref === "") {
      failComposerPending(pending, `${kind === "document" ? "文档" : "图片"}「${name}」上传失败：后端未返回附件凭据`);
      return "";
    }
    if (kind === "image") {
      const item = { ref, name: String(attachment?.name || name), thumbUrl: "" };
      const next = attachmentAdd(composerAttachments, item);
      if (next.length === composerAttachments.length) {
        failComposerPending(pending, "这张图片已经附上了");
        return "";
      }
      composerAttachments = next;
      settleComposerPending(pending, attachmentChipHTML(item));
      return "image";
    }
    const item = {
      ref,
      name: String(attachment?.name || name),
      mime_type: String(attachment?.mime_type || info?.mime_type || ""),
      bytes: Number(attachment?.bytes) || Number(info?.bytes) || 0,
      fileKey: documentFileKey(file)
    };
    const next = documentAdd(composerDocuments, item);
    if (next.length === composerDocuments.length) {
      failComposerPending(pending, "这份文档已经附上了");
      return "";
    }
    composerDocuments = next;
    settleComposerPending(pending, documentChipHTML(item));
    return "document";
  } catch (error) {
    failComposerPending(pending, `${kind === "document" ? "文档" : "图片"}「${name}」上传失败：${error?.message || String(error)}`);
    return "";
  }
}

// fileNameOfPath 从宿主给的路径里取展示名（路径分隔符两种都认）。
function fileNameOfPath(path) {
  const normalized = String(path || "").replace(/\\/g, "/");
  const name = normalized.split("/").pop() || "";
  return name.trim() || "文件";
}

function initFileDrop() {
  document.addEventListener("dragstart", event => {
    const source = event.target?.closest?.("[data-file-drag]");
    if (!source) return;
    const payload = fileDragPayload(source.dataset.fileDrag);
    if (!payload) return;
    event.dataTransfer?.setData(payload.mime, payload.path);
    event.dataTransfer?.setData("text/plain", payload.path);
    if (event.dataTransfer) event.dataTransfer.effectAllowed = "copy";
    source.classList.add("is-dragging");
  });
  document.addEventListener("dragend", event => {
    event.target?.closest?.("[data-file-drag]")?.classList.remove("is-dragging");
    // 取消拖拽（Esc / 窗口失焦）时 dragleave 可能不到：这里兜底撤掉高亮。
    setFileDropZone(null);
  });
  document.addEventListener("dragover", event => {
    // 队列条自己的拖拽换序（QUEUE_DRAG_MIME）不是文件投放：不点亮文件投放区，
    // 免得一次排序被读成"往队列里丢文件"（高亮会把整叠与输入框描上强调边）。
    if (event.dataTransfer?.types?.includes(QUEUE_DRAG_MIME)) return;
    const zone = fileDropZone(event.target);
    if (!zone) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = "copy";
    setFileDropZone(zone);
  });
  document.addEventListener("dragleave", event => {
    if (!fileDropTarget) return;
    // 只有真的离开高亮区才撤（进入子元素也会触发 dragleave）。
    if (!fileDropTarget.contains(event.relatedTarget)) setFileDropZone(null);
  });
  document.addEventListener("drop", event => {
    const zone = fileDropZone(event.target);
    setFileDropZone(null);
    if (!zone) return;
    // 队列条换序的落点（QUEUE_DRAG_MIME）由队列宿主自己的 drop 处理器接走：
    // 载荷里没有工作树路径，这里不该再按"投放文件"处理一次。
    if (event.dataTransfer?.types?.includes(QUEUE_DRAG_MIME)) return;
    const transfer = event.dataTransfer;
    // 先取 File 并**立刻**读快照（items 与 files 都认）：附件链认领整批文件，
    // 图片 / 文档 / 不支持由 attachComposerFiles 内部判定并提示。快照在 drop 事件
    // 里同步发起 —— 微信 / 部分宿主的临时文件在事件结束后可能就失效了。
    const droppedFiles = transferFiles(transfer);
    // 诊断先记：虚拟文件的现场常常只有 types 列表，files/items 都是 0。
    const diagnostic = composerDropDiagnostic(transfer, droppedFiles);
    reportComposerDropDiagnostic("html5-drop", diagnostic);
    if (droppedFiles.length > 0) {
      event.preventDefault();
      if (transfer) transfer.dropEffect = "copy";
      // 双通道去重：Wails 原生 OnFileDrop 可能同时看到同一份文件。先 claim 的
      // 那条通道才上传；这里 claim 失败说明原生回调已经认领，不再重复上传。
      const claimedFiles = droppedFiles.filter(file => composerDropLedger.claim(file));
      if (claimedFiles.length > 0) void attachComposerFiles(claimedFiles);
      return;
    }
    // text/uri-list 是"从浏览器拖一条链接 / 图片地址"：没有字节，也不是工作区路径。
    // 明确拒绝并提示，绝不能把它喂给 dropPlan（那会变成一条注定失败的 read_file）。
    if (transferHasUriList(transfer)) {
      event.preventDefault();
      showToast(DROP_URI_LIST_SUMMARY);
      return;
    }
    const plan = dropPlan({ paths: dropPaths(dropPayload(transfer)), draftText: elements.prompt.value });
    if (!plan) {
      // 降级链的最后一条：没有原生路径、没有 File、也没有工作区路径载荷
      // （微信虚拟文件最常见）——必须明确说"请先另存为"，不许静默。
      event.preventDefault();
      const fallback = composerDropFallback({ diagnostic });
      if (fallback !== "") showToast(fallback);
      return;
    }
    event.preventDefault();
    if (transfer) transfer.dropEffect = "copy";
    if (plan.mode === "insert") {
      // 草稿非空：只追加引用，让用户接着写完再自己发。
      elements.prompt.value = plan.draft;
      markComposerEdited();
      resizePrompt();
      elements.prompt.focus();
      showToast(`已引用 ${plan.paths.length} 个工作树文件`);
      return;
    }
    // 草稿为空：走与手打发送完全相同的提交路径（后端在会话运行中会把它排进队列）。
    elements.prompt.value = plan.text;
    resizePrompt();
    elements.composer.requestSubmit();
  });
}
initFileDrop();
// Wails 原生投放与 HTML5 并存：注册放在 HTML5 监听器之后，事件顺序仍是
// document（HTML5）先于 window（Wails runtime），所以账本通常由 HTML5 先认领。
installWailsFileDrop();

// ── 输入框附件（图片 + 文档）：两条链路共用一个 chip 条 ──────────────────────
// 纯判据（认不认 / 收不收 / 叫什么 / 去重 / chip 长什么样）在
// composer-attachments.js，这里只做 DOM 与 Bridge 接线。链路刻意分开：
//   - 工作区文件（file-drop.js）：传**相对路径文本**，agent 自己 read_file；
//   - 图片（attachment 链）：传**字节**，后端落进会话媒体分区并挂进下一次请求随图，
//     模型直接看见这张图；
//   - 文档（document 链）：传**字节**，后端落进会话文档分区，交给文档解析工具
//     （xlsx / docx / pptx / pdf / csv / txt）。
// 附件属于**会话**而不是视图：ref 一旦落盘就在该会话里，因此切换会话要清掉这一条
// UI 列表（字节已经在该去的会话上了）。图片与文档的 ref 都会随消息提交（见 submit
// 处理器：有文档时走 SubmitToSessionWithAttachments），提交成功后清空。
let composerAttachments = [];
let composerDocuments = [];
// composerPendingAttachments 是"已经收下字节、还没上传完成"的骨架条：
// { key, kind, name, fileKey, blob, thumbUrl }。它只服务 UI（先占位、完成原地替换），
// 不参与提交（提交只收 ref）。
let composerPendingAttachments = [];
let composerPendingSequence = 0;
// ATTACH_UPLOAD_CONCURRENCY 是一次投放最多同时上传几张（有界并发：
// 连粘八张不该开八条 RPC 把桥面挤满，也不该一张一张串着等）。
const ATTACH_UPLOAD_CONCURRENCY = 3;

// renderComposerAttachments 重画 chip 条：图片缩略图在前、文档 chip 次之、解析中
// 骨架最后；空列表写成空串，宿主靠 CSS `:empty` 整块收起（不吃高度、不吃指针）。
function renderComposerAttachments() {
  const host = elements["composer-attachments"];
  if (!host) return;
  host.innerHTML = attachmentStripHTML(composerAttachments)
    + documentStripHTML(composerDocuments)
    + composerPendingStripHTML(composerPendingAttachments);
}

// clearComposerAttachments 清空列表并释放缩略图的 objectURL（不释放就是内存泄漏：
// 每张图的 blob 会一直挂在渲染进程里）。
function clearComposerAttachments() {
  for (const item of composerAttachments) releaseAttachmentThumb(item);
  composerAttachments = [];
  renderComposerAttachments();
}

function releaseAttachmentThumb(item) {
  if (!item?.thumbUrl) return;
  try { URL.revokeObjectURL(item.thumbUrl); } catch { /* 已释放过 */ }
}

function removeComposerAttachment(ref) {
  const target = composerAttachments.find(item => item.ref === ref);
  releaseAttachmentThumb(target);
  composerAttachments = attachmentRemove(composerAttachments, ref);
  renderComposerAttachments();
}

// clearComposerDocuments 清掉文档 chip（字节已经落到该会话的文档分区，UI 只是
// 该会话的挂载视图；切换会话时它必须在离开前清掉）。
function clearComposerDocuments() {
  composerDocuments = [];
  renderComposerAttachments();
}

function removeComposerDocument(ref) {
  composerDocuments = documentRemove(composerDocuments, ref);
  renderComposerAttachments();
}

// insertComposerPendingChip 在 chip 条末尾插一枚解析中骨架（**不**重画整条：
// 已经显示出来的缩略图与它们的解码结果都该原地不动）。
function insertComposerPendingChip(pending) {
  const host = elements["composer-attachments"];
  if (!host) return;
  const html = composerPendingChipHTML(pending);
  if (html === "") return;
  host.insertAdjacentHTML("beforeend", html);
}

// settleComposerPending 把一枚骨架 chip **原地**换成真 chip（readyHTML 为空时撤掉）。
//
// 原地替换（而不是"先删再在末尾追加"）是这条链的关键：用户拖进三份文件时，替换
// 发生在各自原本的位置，chip 条不闪、不重排；布局与真 chip 同族，也不跳高度。
function settleComposerPending(pending, readyHTML = "") {
  const host = elements["composer-attachments"];
  const node = host?.querySelector?.(`[data-pending="${pending.key}"]`);
  if (node) {
    if (readyHTML) node.outerHTML = readyHTML;
    else node.remove();
  } else if (readyHTML && host) {
    host.insertAdjacentHTML("beforeend", readyHTML);
  }
  composerPendingAttachments = composerPendingAttachments.filter(item => item.key !== pending.key);
}

// failComposerPending 撤掉骨架、释放缩略图并给出原因（失败必须说话，不许静默）。
function failComposerPending(pending, message = "") {
  settleComposerPending(pending, "");
  releaseAttachmentThumb({ thumbUrl: pending.thumbUrl });
  pending.thumbUrl = "";
  if (message) showToast(message);
}

// clearComposerPendingAttachments 清掉解析中骨架（切换会话 / 附件归属变化时用）。
// 在飞的上传完成后会发现会话已变，不再回填到新会话的输入框（见 uploadComposerImage /
// uploadComposerDocument 的会话校验）。
function clearComposerPendingAttachments() {
  for (const pending of composerPendingAttachments) releaseAttachmentThumb({ thumbUrl: pending.thumbUrl });
  composerPendingAttachments = [];
  renderComposerAttachments();
}

// fileBase64 把 File 读成裸 base64（wire 编码只在渲染层与桥面这一段存在；
// 桥面解码后才进领域）。
//
// 实现在 composer-encoding.js（Worker 转换 + 分片让步回退）：这段是纯数据搬运，
// 8 MB 图在主线程上要 300–400 ms，粘完图输入框会一直卡到转完为止。
async function fileBase64(file) {
  return fileToBase64(file);
}

// imagePixelSize 量一张图的像素尺寸（只作为媒体元数据，量不到就给 0/0——
// 尺寸未知不阻塞附图）。
async function imagePixelSize(file) {
  try {
    if (typeof createImageBitmap === "function") {
      const bitmap = await createImageBitmap(file);
      const size = { width: bitmap.width, height: bitmap.height };
      bitmap.close?.();
      return size;
    }
  } catch { /* 解码失败按未知尺寸处理 */ }
  return { width: 0, height: 0 };
}

// snapshotComposerFile 立刻把 File 读成 ArrayBuffer 快照。
//
// **为什么必须立刻读**：微信 / 部分宿主拖出来的文件是临时路径，drop 事件结束后
// 原 File 可能很快失效；等上传队列轮到它再 file.arrayBuffer() 会读到空或直接报错。
// 快照保留 name/type/size/lastModified（命名、去重、展示要用）与字节本身。
async function snapshotComposerFile(file) {
  const meta = {
    name: String(file?.name || ""),
    type: String(file?.type || ""),
    size: Number(file?.size) || 0,
    lastModified: Number(file?.lastModified) || 0
  };
  try {
    const buffer = await file.arrayBuffer();
    return { ...meta, size: meta.size || buffer.byteLength, bytes: new Uint8Array(buffer) };
  } catch (error) {
    return { ...meta, bytes: null, error };
  }
}

// snapshotComposerFiles 同步发起每一份文件的读取（map 里每个 async 函数都在第一个
// await 之前调用 arrayBuffer()），因此调用方在 drop / paste 回调里调用它时，所有
// File 都已经在事件生命周期内被取走。
async function snapshotComposerFiles(files) {
  return Promise.all(Array.from(files || []).map(snapshotComposerFile));
}

// composerFileOf 把"快照 + 归一后的 MIME"还原成 File 形状的普通对象：
// 收不收 / 叫什么 / 去重那几份判据都吃这个形状，不必知道字节快照的存在。
function composerFileOf(entry) {
  const snapshot = entry?.snapshot || entry || {};
  return {
    name: String(snapshot.name || ""),
    type: String(entry?.mime || snapshot.type || ""),
    size: Number(snapshot.size) || 0,
    lastModified: Number(snapshot.lastModified) || 0
  };
}

// classifyComposerSnapshot 判一条快照走哪条链（图片 / 文档 / 不支持）。
// 判据（MIME → 扩展名 → 魔数）只有 composer-attachments.js 那一份。
function classifyComposerSnapshot(snapshot) {
  const resolved = attachmentResolve(composerFileOf(snapshot), snapshot?.bytes);
  return { snapshot, kind: resolved.kind, mime: resolved.mime };
}

// createComposerPending 收下一条已通过闸门的快照：分配 key、建本地 Blob（缩略图与
// 编码都从快照字节来，不再碰那个可能已经失效的 File）、插入骨架 chip。
function createComposerPending(entry) {
  composerPendingSequence += 1;
  const pending = {
    key: `pending-${composerPendingSequence}`,
    kind: entry.kind,
    name: entry.snapshot.name || (entry.kind === "document" ? "文档" : "图片"),
    status: "pending",
    fileKey: entry.kind === "document" ? documentFileKey(composerFileOf(entry)) : "",
    // Blob 在这里就把字节拷出来：后续 base64 编码会把 ArrayBuffer 转移给 Worker，
    // 缩略图 URL 必须在那之前生成，且不能依赖快照本身还活着。
    blob: new Blob([entry.snapshot.bytes], { type: entry.mime }),
    thumbUrl: ""
  };
  if (pending.kind === "image") pending.thumbUrl = attachmentThumbUrl(pending.blob);
  composerPendingAttachments.push(pending);
  insertComposerPendingChip(pending);
  return pending;
}

// uploadComposerImage 上传一张图片并在完成时把骨架原地换成缩略图 chip。
async function uploadComposerImage(entry, pending, sessionID) {
  const file = composerFileOf(entry);
  try {
    const [base64, size] = await Promise.all([fileBase64(pending.blob), imagePixelSize(pending.blob)]);
    // 会话在编码期间被切换：字节已落到旧会话，不能把 chip 画到新会话的框上。
    if (client.current()?.session?.id !== sessionID) {
      failComposerPending(pending);
      return false;
    }
    // MIME 用归一后的值（扩展名 / 魔数认出的类型也在这里落地）；后端白名单仍是
    // 最终判据。
    const image = await invoke("AttachComposerImage", sessionID, attachmentName(file), file.type, size.width, size.height, base64);
    const item = {
      ref: String(image?.ref || ""),
      name: String(image?.name || attachmentName(file)),
      thumbUrl: pending.thumbUrl
    };
    if (item.ref === "") {
      failComposerPending(pending, `图片「${pending.name}」上传失败：后端未返回附件凭据`);
      return false;
    }
    // 缩略图所有权交给 ready chip（失败分支才释放）。
    pending.thumbUrl = "";
    const next = attachmentAdd(composerAttachments, item);
    if (next.length === composerAttachments.length) {
      releaseAttachmentThumb(item);
      failComposerPending(pending, "这张图片已经附上了");
      return false;
    }
    composerAttachments = next;
    settleComposerPending(pending, attachmentChipHTML(item));
    return true;
  } catch (error) {
    failComposerPending(pending, `图片「${pending.name}」上传失败：${error?.message || String(error)}`);
    return false;
  }
}

// uploadComposerDocument 上传一份文档并在完成时把骨架原地换成真 chip。
async function uploadComposerDocument(entry, pending, sessionID) {
  const file = composerFileOf(entry);
  try {
    const base64 = await fileBase64(pending.blob);
    if (client.current()?.session?.id !== sessionID) {
      failComposerPending(pending);
      return false;
    }
    // 固定桥面签名（S0 冻结）：sessionID, name, mimeType, base64。
    const doc = await invoke("AttachComposerDocument", sessionID, documentName(file), documentMime(file), base64);
    const item = {
      ref: String(doc?.ref || ""),
      name: String(doc?.name || documentName(file)),
      mime_type: String(doc?.mime_type || documentMime(file)),
      bytes: Number(doc?.bytes) || Number(file?.size) || 0,
      fileKey: documentFileKey(file)
    };
    if (item.ref === "") {
      failComposerPending(pending, `文档「${pending.name}」上传失败：后端未返回附件凭据`);
      return false;
    }
    const next = documentAdd(composerDocuments, item);
    if (next.length === composerDocuments.length) {
      failComposerPending(pending, "这份文档已经附上了");
      return false;
    }
    composerDocuments = next;
    settleComposerPending(pending, documentChipHTML(item));
    return true;
  } catch (error) {
    failComposerPending(pending, `文档「${pending.name}」上传失败：${error?.message || String(error)}`);
    return false;
  }
}

// attachComposerSnapshots 是附件链的**唯一**编排点：闸门 → 骨架 chip → 上传 →
// 原地替换。混合投放（图片 + 文档 + 不支持）各走各的，不互相吞掉。
async function attachComposerSnapshots(snapshots) {
  const entries = snapshots.map(classifyComposerSnapshot);
  const unsupported = entries.filter(entry => entry.kind === "");
  const unreadable = entries.filter(entry => entry.kind !== "" && !entry.snapshot.bytes);
  const accepted = entries.filter(entry => entry.kind !== "" && entry.snapshot.bytes);
  const ownsPayload = entries.some(entry => entry.kind !== "");

  // 读不出字节（临时文件已消失）与不认识的文件都必须说话，不静默吞。
  for (const entry of unreadable) {
    showToast(`「${entry.snapshot.name || "文件"}」读取失败：文件可能已被移走，请重新拖入`);
  }
  if (unsupported.length > 0) {
    const names = unsupported.map(entry => entry.snapshot.name || "未命名文件").join("、");
    showToast(`${SUPPORTED_ATTACHMENT_SUMMARY}（不支持：${names}）`);
  }
  if (accepted.length === 0) return ownsPayload;

  const sessionID = client.current()?.session?.id;
  if (!sessionID) {
    showToast("当前没有可用会话，附件无法附上");
    return true;
  }

  // 闸门：类型 / 大小 / 数量 / 重复。通过一条就插一枚骨架 chip（先占位后上传）。
  const imageWork = [];
  const documentWork = [];
  const pendingDocKeys = new Set();
  const sizeNotices = [];
  for (const entry of accepted) {
    const file = composerFileOf(entry);
    if (entry.kind === "image") {
      const existing = [
        ...composerAttachments,
        ...composerPendingAttachments.filter(item => item.kind === "image")
      ];
      const reject = attachmentReject(file, existing);
      if (reject) {
        showToast(reject);
        continue;
      }
      const pending = createComposerPending(entry);
      imageWork.push({ entry, pending });
      continue;
    }
    const reject = documentReject(file);
    if (reject) {
      showToast(reject);
      continue;
    }
    // 软线（32 MiB）：只提示、不拦。收集起来在循环外一次性说，避免一份份弹窗
    // 把输入框淹掉；文件照常进入上传队列。
    const softNotice = documentSizeNotice(file);
    if (softNotice) sizeNotices.push(softNotice);
    const fileKey = documentFileKey(file);
    if (documentIsDuplicate(file, composerDocuments) || pendingDocKeys.has(fileKey)) {
      showToast(`文档「${documentName(file)}」已经附上了`);
      continue;
    }
    pendingDocKeys.add(fileKey);
    const pending = createComposerPending(entry);
    documentWork.push({ entry, pending });
  }

  let acceptedImages = 0;
  const imageQueue = imageWork.slice();
  const workers = Array.from({ length: Math.min(ATTACH_UPLOAD_CONCURRENCY, imageQueue.length) }, async () => {
    while (imageQueue.length > 0) {
      const work = imageQueue.shift();
      if (work && await uploadComposerImage(work.entry, work.pending, sessionID)) acceptedImages += 1;
    }
  });
  await Promise.all(workers);

  let acceptedDocuments = 0;
  for (const work of documentWork) {
    if (await uploadComposerDocument(work.entry, work.pending, sessionID)) acceptedDocuments += 1;
  }

  if (acceptedImages > 0) showToast(`已附 ${acceptedImages} 张图片，随下一条消息一起发给模型`);
  if (acceptedDocuments > 0) showToast(`已附 ${acceptedDocuments} 份文件`);
  // 软线提示放在"已附"之后：先告诉用户文件收下了，再说"它偏大、模型侧可能截断"。
  if (sizeNotices.length > 0) showToast(sizeNotices.join("；"));
  return ownsPayload;
}

// attachComposerFiles 是所有输入口（拖拽 / 粘贴 / 文件选择）的唯一入口：
//   1) **先读快照**（见 snapshotComposerFile：微信临时文件不能等）；
//   2) 再按 MIME → 扩展名 → 魔数分给图片或文档链；
//   3) 骨架 chip 先占位，上传完成后原地换成真 chip。
// 返回 true = 至少有一条被附件面认领（调用方据此不再按工作区路径处理）。
async function attachComposerFiles(files) {
  const list = Array.from(files || []);
  if (list.length === 0) return false;
  const snapshots = await snapshotComposerFiles(list);
  return attachComposerSnapshots(snapshots);
}

// 粘贴：剪贴板里有文件字节（截图工具 / 复制图片 / 文档）时由附件面接管；
// 纯文本照旧走浏览器的默认粘贴（不 preventDefault）。
//
// 取 File 必须在 paste 回调里同步做完（clipboardData 在事件结束后失效）；
// 随后的快照读取也在 attachComposerFiles 的第一段同步发起。
elements.prompt.addEventListener("paste", event => {
  const files = transferFiles(event.clipboardData);
  if (files.length === 0) return;
  event.preventDefault();
  void attachComposerFiles(files);
});

// 选择文件：桌面端与拖拽走**同一条路径链路**（原生对话框给绝对路径，宿主当场
// 读字节 → Inspect → claim → AttachComposerPath）；非 Wails 预览没有原生对话框，
// 退回 <input type=file> 的字节通道。两边的接受面都是**所有文件**（accept="*"），
// 拒绝面只有一条硬线（100 MiB），判据仍各自只有一处（documentReject / Go 的 dto）。
if (elements["composer-document-input"]) {
  elements["composer-document-input"].accept = ATTACHMENT_ACCEPT;
}
elements["composer-document-button"]?.addEventListener("click", () => {
  closeFilePicker();
  void pickComposerFiles();
});
elements["composer-document-input"]?.addEventListener("change", event => {
  const files = Array.from(event.target.files || []);
  // 清空 value：同一份文件改完再选一次也要触发 change（否则第二次选择静默无响应）。
  event.target.value = "";
  if (files.length === 0) return;
  // 不支持的类型 / 超大文件 / 空文件由 attachComposerFiles 统一提示（判据只有一份）。
  void attachComposerFiles(files);
});

// pickComposerFiles 是文件按钮的唯一入口：优先原生路径链路，拿不到再退回字节输入。
//
// 为什么不用 File 选择器走全程：桌面壳里 `<input type=file>` 只给 File，微信/临时
// 文件可能读不到字节；原生对话框给的是路径，和拖拽完全同一条链（同一份去重账本、
// 同一份 Go 侧判据）。浏览器预览没有 runtime，静默退回字节通道。
async function pickComposerFiles() {
  const runtime = window.runtime;
  if (typeof invoke !== "function" || !runtime) {
    elements["composer-document-input"]?.click();
    return;
  }
  try {
    const paths = await invoke("PickComposerFiles");
    if (!Array.isArray(paths) || paths.length === 0) return; // 用户取消
    await attachComposerPaths(paths);
  } catch (error) {
    console.warn("[composer-drop] 原生文件选择失败，退回输入框通道：", error?.message || error);
    elements["composer-document-input"]?.click();
  }
}

// 缩略图上的两个动作：点开原图（系统默认查看器）/ 移除。
// 「不打开的预览」就是这条分工：看图只发生在用户点了之后，附件面自己不弹任何窗口。
elements["composer-attachments"]?.addEventListener("click", async event => {
  const removeDocument = event.target?.closest?.("[data-document-remove]");
  if (removeDocument) {
    event.preventDefault();
    removeComposerDocument(removeDocument.dataset.documentRemove);
    elements.prompt.focus();
    return;
  }
  const remove = event.target?.closest?.("[data-attachment-remove]");
  if (remove) {
    event.preventDefault();
    removeComposerAttachment(remove.dataset.attachmentRemove);
    elements.prompt.focus();
    return;
  }
  const open = event.target?.closest?.("[data-attachment-open]");
  if (!open) return;
  event.preventDefault();
  const sessionID = client.current()?.session?.id;
  const ref = open.dataset.attachmentOpen;
  if (!sessionID || !ref) return;
  // 优先**应用内查看**：附件 chip 手里就有粘贴那一刻创建的 blob URL（字节还在本
  // 进程内存里），因此看图不需要主机路径、也不需要等后端。（2026-12-04 修：
  // 之前只走 OpenComposerImage，split 形态下必然报"媒体原图路径未接线"。）
  const item = composerAttachments.find(candidate => candidate.ref === ref);
  const name = String(item?.name || "图片");
  if (item?.thumbUrl) {
    openImageViewer({
      src: item.thumbUrl,
      name,
      alt: name,
      onOpenExternal: () => invoke("OpenComposerImage", sessionID, ref),
      onExternalError: error => showToast(error)
    });
    elements.prompt.focus();
    return;
  }
  try { await invoke("OpenComposerImage", sessionID, ref); }
  catch (error) { showToast(error); }
});

// initModalResize 通用弹窗拉伸：右下角手柄 pointer 拖动调整宽高
// （覆盖工作表格/定时任务表格等 data-resizable 弹窗，仅尺寸调整）。
function initModalResize() {
  document.querySelectorAll(".modal-card[data-resizable]").forEach(card => {
    const handle = card.querySelector(".modal-resize-handle");
    if (!handle || handle.dataset.resizableBound) return;
    handle.dataset.resizableBound = "1";
    let tracking = false;
    let startX = 0;
    let startY = 0;
    let startW = 0;
    let startH = 0;
    handle.addEventListener("pointerdown", event => {
      event.preventDefault();
      tracking = true;
      const rect = card.getBoundingClientRect();
      startX = event.clientX;
      startY = event.clientY;
      startW = rect.width;
      startH = rect.height;
      handle.setPointerCapture?.(event.pointerId);
    });
    handle.addEventListener("pointermove", event => {
      if (!tracking) return;
      const width = Math.max(360, startW + (event.clientX - startX));
      const height = Math.max(240, startH + (event.clientY - startY));
      card.style.width = `${Math.min(width, window.innerWidth - 40)}px`;
      card.style.height = `${Math.min(height, window.innerHeight - 40)}px`;
    });
    const stop = () => { tracking = false; };
    handle.addEventListener("pointerup", stop);
    handle.addEventListener("pointercancel", stop);
  });
}
initModalResize();

// openNodeDetail 渲染并打开节点详情**页面**（子代理详情）：三块数据面
// （会话记录 / 上下文 / 功能打点）全部经 invoke("SubagentSessionDetail")
// 拉取；页面内不再有任何实时查看通道与流式生命周期。宿主是右栏页面体系，
// 数据逻辑（Plan DSL / 子代理树 / 标签 / 轮询）与弹窗时代完全一致。
let activeNodeDetailKey = "";
let activeNodeDetailID = "";
let activeNodeDetail = null;
let activeNodeAgentRef = null;
let nodeDetailGeneration = 0;
let nodeDetailRefreshTimer = 0;
let nodeDetailLastSignature = "";

// resolveNodeForDetail 解析详情弹窗的节点数据：优先 Plan DSL（活跃 Plan 的
// 权威投影）；fork 子代理节点在 Plan 已清除时回退到子代理树投影；树同样
// 没到（工作表格行先到：同批次还有子代理在跑，行经 board.changed/
// task.changed 到达，而树只由整份快照与 runtime.changed 携带）时用行自身
// 兜底，最后退回"仅身份"的节点——详情入口不再静默失败（2026-09-13 回归）。
// 会话记录/上下文/功能打点始终由 SubagentSessionDetail 数据面承载。
function resolveNodeForDetail(nodeKey) {
  if (!nodeKey) return null;
  const node = lastPlanDsl?.nodes?.find(candidate => candidate.key === nodeKey);
  if (node) return node;
  const treeNode = findSubagentTreeNode(nodeKey);
  if (treeNode) return subagentTreeNodeToDSL(treeNode);
  // 行兜底与工作台页同一份行投影（work-table.js 的 workTableView）：不在这里
  // 另写一份过滤，也不依赖已删除的面板视图实例。
  const rows = workTableView(client.current()?.runtime?.work_table || []);
  const row = rows.find(item => item.source_id === nodeKey || item.id === nodeKey);
  return workItemToDetailNode(row || { id: nodeKey, source_id: nodeKey });
}

// nodeDetailPageId 由节点 key 稳定生成详情页 id；同一 surface 单实例互斥只由
// openDetailPage 保证（新开先关旧的），这里不维护第二份可见性状态。
function nodeDetailPageId(nodeKey = activeNodeDetailKey) {
  return nodeKey ? `node:${nodeKey}` : "";
}

// nodeDetailPageOpen 是节点详情可见性的**唯一判据**：轮询、帧内重绘与异步回填
// 共用它，等价于「该详情页仍在 rightPages 里打开着」。
function nodeDetailPageOpen() {
  const pageId = nodeDetailPageId();
  return Boolean(pageId) && rightPages.isOpen(pageId);
}

async function openNodeDetail(nodeKey) {
  const node = resolveNodeForDetail(nodeKey);
  if (!node) return;
  const fromTree = Boolean(findSubagentTreeNode(nodeKey));
  activeNodeDetailKey = nodeKey;
  activeNodeDetailID = node.id;
  activeNodeDetail = null;
  activeNodeAgentRef = (fromTree || String(node.kind || "") === "subagent")
    ? subagentConversationRef(node.id)
    : null;
  const generation = nodeDetailGeneration += 1;
  const isAsyncJob = String(node.id || nodeKey || "").startsWith("async:");
  const detailTitle = isAsyncJob ? "后台任务详情" : "子代理详情";
  // 页面宿主与其他详情页同一条路径：openDetailPage 搬源节点、单实例互斥；
  // 内容渲染、标签绑定与端口调用保持弹窗时代原样。
  openDetailPage(nodeDetailPageId(nodeKey), "node-detail-page", detailTitle);
  // Plan DSL 节点带 plan/tasklist 模式徽标；子代理树投影节点固定 plan 模式。
  const rendered = renderNodeDetail({ ...node, mode: node.mode || lastPlanDsl?.mode || "plan" });
  elements["node-detail-content"].innerHTML = rendered;
  elements["node-detail-title"].innerHTML = `<span class="eyebrow">${detailTitle}</span>`;
  bindNodeDetailTabs(elements["node-detail-content"]);
  // 子代理树节点（fork 不在 Plan 快照里）默认打开「上下文」标签：运行时
  // 上下文查看是它的主诉求。
  if (fromTree) {
    elements["node-detail-content"].querySelector('[data-node-tab="context"]')?.click();
  }
  if (activeNodeAgentRef) void loadAgentConversation(activeNodeAgentRef);
  await refreshNodeDetail(node.id, generation);
  if (nodeDetailRefreshTimer) window.clearInterval(nodeDetailRefreshTimer);
  // 页面打开期间低频权威刷新：三块数据面（会话记录/上下文/功能打点）按内容
  // 签名变化重建，覆盖打开瞬间之后才产生的内容。页面被关掉时自行退场。
  nodeDetailRefreshTimer = window.setInterval(() => {
    if (!nodeDetailPageOpen()) {
      window.clearInterval(nodeDetailRefreshTimer);
      nodeDetailRefreshTimer = 0;
      return;
    }
    refreshNodeDetail(activeNodeDetailID, nodeDetailGeneration);
  }, 1500);
}

function refreshOpenNodeDetail() {
  if (!nodeDetailPageOpen()) return;
  const node = resolveNodeForDetail(activeNodeDetailKey);
  if (!node) return;
  const selectedTab = elements["node-detail-content"].querySelector("[data-node-tab].is-active")?.dataset.nodeTab || "conversation";
  elements["node-detail-content"].innerHTML = renderNodeDetail({ ...node, mode: node.mode || lastPlanDsl?.mode || "plan" });
  bindNodeDetailTabs(elements["node-detail-content"]);
  const selected = elements["node-detail-content"].querySelector(`[data-node-tab="${selectedTab}"]`);
  selected?.click();
  // 快照驱动的弹窗重建会清掉详情面板占位，重建后立即按签名补一次权威
  // 详情（会话/上下文/功能打点）。
  nodeDetailLastSignature = "";
  scheduleNodeDetailRefresh();
}

function subagentConversationRef(nodeID, node = null) {
  const mainSessionID = String(client.current()?.session?.id || "").trim();
  const id = String(nodeID || "").trim();
  if (!mainSessionID || !id) return null;
  if (node && node.kind && node.kind !== "subagent") return null;
  return normalizeAgentConversationRef({
    kind: "subagent",
    session_id: id,
    main_session_id: mainSessionID
  });
}

// nodeDetailSessionID 返回详情读的路由键（v25：板按 session_id 把请求转发到归属
// sessiond——详情数据只在宿主进程里，会话记录/打点/async 输出尾板上都没有）。
// 路由键 = 当前视图会话：工作台行已按视图会话过滤，plan/子代理节点也归属它。
function nodeDetailSessionID() {
  return String(client.current()?.session?.id || "");
}

// refreshNodeDetail 拉取一次子代理详情（三块数据面）并渲染。
async function refreshNodeDetail(nodeID, generation = nodeDetailGeneration) {
  let detail = null;
  let loadError = "";
  try {
    // 兜底超时：详情接口异常/挂起时不再让“加载会话记录…”永久占位。
    const timeout = new Promise((_, reject) => {
      window.setTimeout(() => reject(new Error("子代理详情接口 10s 未返回")), 10000);
    });
    const agentConversation = activeNodeAgentRef
      ? loadAgentConversation(activeNodeAgentRef, { force: true })
      : Promise.resolve(null);
    [detail] = await Promise.all([
      Promise.race([invoke("SubagentSessionDetail", nodeID, nodeDetailSessionID()), timeout]),
      agentConversation
    ]);
  } catch (error) {
    // 取不到详情 ≠ 还在加载：把原因画出来。从前这里只留一句注释（面板保持
    // 占位），于是后台作业行（`async:<句柄>`）的「加载会话记录…」一辈子转下去
    // ——界面在撒谎，用户看到的是空文而不是"这次读不到，因为 X"。
    loadError = error?.message || String(error || "未知错误");
  }
  if (generation !== nodeDetailGeneration || nodeID !== activeNodeDetailID || !nodeDetailPageOpen()) return;
  activeNodeDetail = detail || null;
  const agentState = activeNodeAgentRef ? agentConversationState(activeNodeAgentRef) : null;
  const signature = nodeDetailSignature(detail, agentState, loadError);
  if (signature === nodeDetailLastSignature) return;
  nodeDetailLastSignature = signature;
  setNodeDetailConversation(
    detail || null,
    agentState?.page || null,
    activeNodeAgentRef,
    { loading: agentState?.loading === true, error: agentState?.error || "", sending: agentState?.sending === true, pending: agentState?.pending || "", loadError }
  );
  mountActiveNodeAgentConversationPanel();
}

function closeNodeDetail() {
  const pageId = nodeDetailPageId();
  nodeDetailGeneration += 1;
  activeNodeDetailKey = "";
  activeNodeDetailID = "";
  activeNodeDetail = null;
  activeNodeAgentRef = null;
  nodeDetailLastSignature = "";
  if (nodeDetailRefreshTimer) {
    window.clearInterval(nodeDetailRefreshTimer);
    nodeDetailRefreshTimer = 0;
  }
  // 页面关闭走 rightPages（页签 × / 本按钮 / 打开别的详情页都归它）；
  // 页面本来就没开时 closePage 是空操作。
  if (pageId) rightPages.closePage(pageId);
}

// scheduleNodeDetailRefresh 打开详情后的节流权威刷新（快照驱动弹窗重建后
// 补一次三块数据面；签名不变时跳过 DOM 重建，避免打断阅读）。
function scheduleNodeDetailRefresh() {
  if (!nodeDetailPageOpen()) return;
  const generation = nodeDetailGeneration;
  window.setTimeout(() => {
    if (generation !== nodeDetailGeneration || !nodeDetailPageOpen()) return;
    refreshNodeDetail(activeNodeDetailID, generation);
  }, 700);
}

// nodeDetailSignature 详情内容签名：仅在这三块数据面有实质变化时重建。
function nodeDetailSignature(detail, agentState = null, loadError = "") {
  if (!detail && !agentState?.page) return loadError ? `load-error:${loadError}` : "";
  const conversation = detail?.conversation || [];
  const last = conversation[conversation.length - 1];
  // 后台作业行（async）的"内容"是输出：窗口长度/字节数/状态任一变化都要重绘，
  // 否则在跑的作业会停在打开那一刻的画面。
  const job = detail?.async || null;
  return JSON.stringify([
    detail.status || "",
    Boolean(detail.running),
    detail.elapsed || "",
    conversation.length,
    last?.content?.length || 0,
    detail.context?.message_count || 0,
    (detail.tool_events || []).length,
    (detail.trace || []).length,
    job ? [job.handle || "", job.state || "", job.found === true, job.log_bytes || 0, job.lines || 0, (job.output || "").length] : null,
    loadError,
    agentState?.page?.status || "",
    agentState?.page?.recovery || "",
    agentState?.page?.records?.length || 0,
    agentState?.page?.records?.at?.(-1)?.content?.length || 0,
    agentState?.sending === true,
    agentState?.error || ""
  ]);
}

function paintActiveNodeAgentConversation() {
  if (!activeNodeAgentRef || !activeNodeDetailID || !nodeDetailPageOpen()) return;
  mountActiveNodeAgentConversationPanel();
}

function mountActiveNodeAgentConversationPanel() {
  if (!activeNodeAgentRef) return;
  const host = document.querySelector("[data-node-detail] [data-agent-conversation-embed]");
  if (!host) return;
  const state = agentConversationState(activeNodeAgentRef);
  const existing = host.querySelector(".agent-conversation-panel");
  if (existing?.dataset.agentConversation === agentConversationKey(activeNodeAgentRef)) {
    refreshAgentConversationViews(host);
    return;
  }
  host.innerHTML = renderAgentConversationPanel(state.page, {
    ref: activeNodeAgentRef,
    loading: state.loading,
    error: state.error,
    sending: state.sending,
    pending: state.pending || ""
  });
  mountAgentConversationPanel(host, {
    ref: activeNodeAgentRef,
    page: state.page,
    loading: state.loading,
    error: state.error,
    sending: state.sending,
    pending: state.pending || "",
    notify: showToast
  });
}

// ── 只读 diff 通道（H1 证据面）─────────────────────────────────
// 两个落点、**一个**渲染器：审批卡内联（#interaction-diff）与改动弹层（#diff-modal），
// 都走 Bridge.WorkspaceDiff → diff-view.js 的 renderDiffHTML。数据面规则也同一套：
// 只拿路径、按需拉补丁、可见性边界与预算在后端统一裁决（被拦下的条目后端计入
// filtered，渲染器显式写「另有 N 条未展示」；超预算的条目逐条标「已截断」）。

// DIFF_APPROVAL_LINES 是审批卡内联 diff 的行数预算：卡片是"一眼扫过"的位置，看得
// 出改动形状即可（要看全量在弹层里看）。后端另有自己的硬上限与默认值。
const DIFF_APPROVAL_LINES = 400;

// interactionDiffToken 是"卡片已换人"的判据：审批卡里的 diff 是异步拉回来的，回来
// 时用户可能已经处理完上一张、开了下一张——旧补丁不能写进新卡。
let interactionDiffToken = "";

// renderInteractionDiff 把这张审批卡的**改动证据**放进卡片：判据是"不用先同意再去看
// 文件"。卡片只拿到路径（interaction.diff_paths，来源见 boot/approval_diffpaths.go）。
function renderInteractionDiff(interaction) {
  const host = elements["interaction-diff"];
  const targets = diffTargetsFromInteraction(interaction);
  interactionDiffToken = `${interaction?.id || ""}:${targets.map(item => item.path).join(",")}`;
  if (!host) return;
  if (!targets.length) {
    // 这次调用不指向具体文件（例如命令类工具）：不显示空白的 diff 区。
    host.classList.add("hidden");
    host.innerHTML = "";
    return;
  }
  host.classList.remove("hidden");
  host.innerHTML = '<div class="diff-note">正在读取这次调用的改动…</div>';
  void loadDiffInto(host, targets, { limitLines: DIFF_APPROVAL_LINES, token: interactionDiffToken });
}

// clearInteractionDiff 收掉卡片上的 diff（审批结案/关闭时）：避免把上一张卡的证据
// 留在下一张卡的位置上。
function clearInteractionDiff() {
  interactionDiffToken = "";
  const host = elements["interaction-diff"];
  if (!host) return;
  host.classList.add("hidden");
  host.innerHTML = "";
}

// loadDiffInto 是**唯一**的拉取 + 渲染入口：两个落点共用它，渲染只有 renderDiffHTML
// 一条路（不出现第二套 diff 渲染）。
async function loadDiffInto(host, targets, { limitLines = 0, token = "" } = {}) {
  try {
    const query = { targets };
    if (limitLines > 0) query.limit_lines = limitLines;
    // 仓库选择器随旧 code 面板页签在 R9 删除；审批卡 / 改动弹层按工作区根查询
    // （空串与旧单仓库查询逐字等价，后端把空串按根处理）。Git 页自己的仓库标签
    // 只作用于该页的提交与改动读面。
    const result = await invoke("WorkspaceDiff", "", query);
    if (token && token !== interactionDiffToken) return;
    const view = normalizeDiffResult(result);
    // 多条目标时先说清"这次一共动了什么"，再逐段看正文（一行读数由 diff-view 产出，
    // 与 chip 的悬停提示同一个口径）。
    const summary = targets.length > 1
      ? `<div class="diff-summary">${escapeHtml(diffSummaryText(view))}</div>`
      : "";
    host.innerHTML = summary + renderDiffHTML(view);
  } catch (error) {
    if (token && token !== interactionDiffToken) return;
    host.innerHTML = `<div class="diff-error">${escapeHtml(error?.message || String(error))}</div>`;
  }
}

// openDiffModal 打开改动弹层（review chip 的落点）：与审批卡同一通道、同一渲染器。
function openDiffModal(targets, title = "改动详情") {
  const body = elements["diff-modal-body"];
  const list = (Array.isArray(targets) ? targets : []).filter(item => item && item.path);
  if (!body || !list.length) return;
  if (elements["diff-modal-title"]) elements["diff-modal-title"].textContent = title;
  body.innerHTML = '<div class="diff-note">正在读取改动…</div>';
  setModal("diff-modal", true);
  void loadDiffInto(body, list, { limitLines: 0 });
}

function closeDiffModal() {
  setModal("diff-modal", false);
}

// 上一张渲染过的审批卡签名（interactionRenderSignature）：整页快照每帧都会
// 调 renderInteraction，卡没变时不能重写卡片、重拉 diff、重绑选项监听（D1）。
let lastInteractionSignature = "";
// renderedInteractionID 是当前 DOM 里这张审批卡的 id；委托点击据此核对发卡对象。
let renderedInteractionID = "";
// interactionResolvingID 是已提交、等待卡片结案/换人的 interaction id 锁：
// 同一 id 只准提交一次（在飞期间与成功后卡尚未被新快照收走时都挡住第二次点击）。
// 锁随 renderInteraction 收到不同 id / null 释放，换卡后旧请求不会锁住新卡。
let interactionResolvingID = "";
let interactionOptionsClickBound = false;
// renderedInteraction 是当前 DOM 里那张卡的**完整投影**（不是 id）：提示条要按它
// 重绘卡片正文，而快照里那张卡可能已经没了（结案竞态）。
let renderedInteraction = null;
// interactionNotice 是这张卡**此刻的状态说明**（提交被拒 / 已失效 / 已提交未结案）：
// 就地写在卡面上，不再只有一条 4.2 秒就消失的 toast。按 id 记，卡换人即清。
let interactionNotice = { id: "", message: "", tone: "warning", dismiss: false };
// dismissedInteractionID 是用户本地关掉的失效卡：卡还在快照里时不得每一帧重新弹出
// （否则"关闭"点完下一帧它又回来）。换卡（不同 id）即清空。
let dismissedInteractionID = "";
// interactionCardClickBound：卡片正文容器的关闭按钮委托只绑一次（与选项条同一纪律）。
let interactionCardClickBound = false;
// interactionResolveTimer 是"提交已被受理、等这张卡结案"的兜底时钟：到点卡还在就
// 重新放开按钮并如实写"已提交，尚未结案"。它只决定能不能重试，不改写提交事实。
let interactionResolveTimer = 0;
// focusedInteractionID：只对**首次出现**的这张卡抢一次焦点。整页重绘每帧都可能让
// 卡签名变化（薄投影/厚投影交替、提案补到），每帧 firstOption.focus() 会把用户正在
// 输入框里打的字一次次抢走——那是"窗口像卡死、打字没反应"的来源之一。
let focusedInteractionID = "";

// INTERACTION_RESOLVE_SETTLE_MS 是上面那条兜底时钟的窗口：一次裁决在板子上结案
// 通常几十毫秒（同一帧的快照就带回来了），8 秒还没结案只可能是卡已经死了/归属
// 会话已经没了——那时按钮必须重新可点，不能让一张永不结案的卡把入口锁死。
const INTERACTION_RESOLVE_SETTLE_MS = 8000;

// INTERACTION_GONE_PATTERNS 是"这张卡已经不能在板子上提交"的判据：命中就按**已失效**
// 处置（写红字 + 给「关闭这张卡」），未命中只是**这一次提交被拒**（黄字 + 可重试）。
// 判据只做归一化后的子串匹配，不猜原因；板子的原文原样带上卡面。
const INTERACTION_GONE_PATTERNS = [
  "没有待决项", "interaction not found", "session_not_found",
  "已在别处处理", "已经结案", "已结案", "已结束", "已失效", "no pending"
];

function interactionErrorIsGone(message) {
  const text = String(message || "").toLowerCase();
  if (text === "") return false;
  return INTERACTION_GONE_PATTERNS.some(pattern => text.includes(pattern.toLowerCase()));
}

// 审批选项点击只用容器委托绑定一次：不能每次 renderInteraction 都逐按钮
// addEventListener——签名变化但按钮 HTML 不变时 writePanelHTML 不替换节点，
// 重复绑定会让一次真实点击发出两条 ResolveInteraction（pass5 重复 answer）。
function bindInteractionOptionsClick() {
  const host = elements["interaction-options"];
  if (!host || interactionOptionsClickBound) return;
  interactionOptionsClickBound = true;
  host.addEventListener("click", onInteractionOptionClick);
}

async function onInteractionOptionClick(event) {
  const host = elements["interaction-options"];
  const button = event.target?.closest?.("button[data-option]");
  if (!host || !button || !host.contains(button) || button.disabled) return;
  // 残卡卫兵（2026-11-14 QA run3 SESSION_NOT_FOUND）：点击前先对**当前
  // 客户端快照**核对这张卡还是不是待决项——审批可能已超时结案（broker
  // 超时不等下一帧快照），残卡上的按钮不能再把一笔已结案的裁决发给板子
  // （那会弹"没有待决项（可能已经结案）"的报错 toast）。卡已不在待决
  // 位 → 关卡 + 一句状态说明，不发起调用。
  const interaction = { id: renderedInteractionID };
  const currentInteraction = client.current()?.interaction;
  if (!currentInteraction || currentInteraction.id !== interaction.id) {
    markInteractionGone("该审批已结束（可能已超时、已在别处处理，或它所属的会话已经退出），这张卡不能再提交。");
    return;
  }
  if (interactionResolvingID === interaction.id) return;
  interactionResolvingID = interaction.id;
  clearInteractionResolveTimer();
  clearInteractionNotice(interaction.id);
  // 立刻重画一次：把上一次的提示条收掉、按钮进在飞态（renderInteraction 按锁设
  // disabled）——不重画的话上一句"提交没成功"会挂在新一次提交的窗口里。
  renderInteraction(renderedInteraction);
  setInteractionOptionsDisabled(true);
  try {
    await invoke("ResolveInteraction", interaction.id, button.dataset.option);
    await refresh({ scroll: false });
    // 成功不在这里解锁：快照尚未收走同一张卡时再点会重复提交；锁随
    // renderInteraction 收到不同 id / null 释放。但"卡永远不结案"不能变成永久
    // 死锁——兜底时钟到点仍在同一张卡上，就解锁并如实写"已提交，尚未结案"。
    armInteractionResolveTimer(interaction.id);
  } catch (error) {
    if (interactionResolvingID === interaction.id) interactionResolvingID = "";
    if (renderedInteractionID === interaction.id) setInteractionOptionsDisabled(false);
    const message = String(error?.message || error || "").trim();
    // 板子明确说"没有待决项 / 找不到这条待决项"（结案竞态、归属会话已终止、
    // 归属会话不是当前视图会话）——这是**状态说明**不是故障：卡面上写「已失效」
    // 并给一个能收掉它的入口（过去只有一条 4.2s 的 toast，卡留在原地一字不写，
    // 用户只能反复点同一颗必然失败的按钮，结论就是"这个窗口卡死了"）。
    if (interactionErrorIsGone(message)) {
      markInteractionGone(`这张审批已失效：${message}。它所属的会话可能已结束或已切换，这张卡不能再提交。`);
      return;
    }
    // 其余失败（网络、桥未就绪、板子显式拒绝）保留报错语义，同时写到卡面上——
    // toast 会消失，卡面不会，用户不用重试才发现还是同一句错。
    setInteractionNotice(interaction.id, {
      message: `提交没成功：${message === "" ? "桥面没有给出原因" : message}`,
      tone: "warning",
      dismiss: true
    });
    showToast(error);
  }
}

// onInteractionCardClick 是卡片正文里的「关闭这张卡」入口（一次性委托）。
// 它是**失效卡的清理路径**：卡还挂在界面上、点了必然失败时，用户要能把它收掉。
function onInteractionCardClick(event) {
  if (event.target?.closest?.("[data-interaction-dismiss]")) dismissInteractionCard();
}

function bindInteractionCardClick() {
  const host = elements["interaction-card"];
  if (!host || interactionCardClickBound) return;
  interactionCardClickBound = true;
  host.addEventListener("click", onInteractionCardClick);
}

function dismissInteractionCard() {
  const id = renderedInteractionID;
  if (id === "") return;
  // 记住这张 id：卡还在快照里时不每帧重新弹出（否则点完立刻又回来，等于没关）。
  dismissedInteractionID = id;
  clearInteractionResolveTimer();
  interactionResolvingID = "";
  interactionNotice = { id: "", message: "", tone: "warning", dismiss: false };
  renderInteraction(null);
}

// markInteractionGone 把这张卡标成「已失效」：就地写红字 + 给关闭入口，不关卡
// （卡由用户自己收——直接关掉会让人以为自己点错了什么东西凭空消失）。
function markInteractionGone(message) {
  const id = renderedInteractionID;
  if (id === "") return;
  if (interactionResolvingID === id) interactionResolvingID = "";
  clearInteractionResolveTimer();
  setInteractionOptionsDisabled(false);
  setInteractionNotice(id, { message, tone: "invalid", dismiss: true });
  showToast(message);
}

function setInteractionNotice(id, { message, tone = "warning", dismiss = false }) {
  interactionNotice = { id: String(id || ""), message: String(message || ""), tone, dismiss };
  // 提示条写进签名，所以"无 → 有"必须能触发一次重绘：清掉上一帧的签名即可
  // （下一拍会用**当前 DOM 里这张卡**重建正文并带上提示条——不能改用快照里的卡，
  // 卡已经不在快照里时那样会把界面直接关掉，用户就看不到这句说明）。
  lastInteractionSignature = "";
  renderInteraction(renderedInteraction);
}

function clearInteractionNotice(id) {
  if (interactionNotice.id !== String(id || "")) return;
  interactionNotice = { id: "", message: "", tone: "warning", dismiss: false };
  lastInteractionSignature = "";
}

// armInteractionResolveTimer 是"提交已受理、等卡结案"的兜底：到点仍在同一张卡上，
// 就解锁按钮并写明状态。绝不改写提交事实（不假装失败、也不重复提交）。
function armInteractionResolveTimer(id) {
  clearInteractionResolveTimer();
  interactionResolveTimer = window.setTimeout(() => {
    interactionResolveTimer = 0;
    if (renderedInteractionID !== id) return;
    if (interactionResolvingID === id) interactionResolvingID = "";
    setInteractionOptionsDisabled(false);
    setInteractionNotice(id, {
      message: "这次提交已被受理，但这张审批至今没有结案：可以重试，或先关闭这张卡。",
      tone: "warning",
      dismiss: true
    });
  }, INTERACTION_RESOLVE_SETTLE_MS);
}

function clearInteractionResolveTimer() {
  if (!interactionResolveTimer) return;
  window.clearTimeout(interactionResolveTimer);
  interactionResolveTimer = 0;
}

function setInteractionOptionsDisabled(disabled) {
  elements["interaction-options"]?.querySelectorAll("button[data-option]").forEach(button => {
    button.disabled = disabled;
  });
}

// ── 门禁卡宽度：对话区实测口径（2026-12-18）─────────────────────────────
// 门禁卡的交互区**不得宽过对话区**：门禁卡是浮在整窗上的弹层，而对话列有自己的
// 宽度上限（对话列 max-width 860px，窄窗口 / 右栏展开时更窄）。写死像素必然在窄
// 窗口里撑破对话区——所以宽度由**实测对话列内容宽**写进 --gate-card-max-width，
// CSS 只消费这一个变量（styles.css 的门禁卡区块）。
// 实测只发生在"列宽变了"的时候（ResizeObserver 观察对话列），不在每帧渲染里读
// 布局——renderInteraction 每帧都跑，每帧读一次布局就是一次强制同步布局。
let gateCardWidthObserver = null;

// syncGateCardWidth 把对话列的可用宽度写进门禁卡宿主（--gate-card-max-width）。
function syncGateCardWidth() {
  const column = elements["conversation"];
  const host = elements["interaction-modal"];
  if (!column || !host) return;
  const style = window.getComputedStyle(column);
  const padding = (parseFloat(style.paddingLeft) || 0) + (parseFloat(style.paddingRight) || 0);
  const width = Math.max(0, Math.round(column.clientWidth - padding));
  host.style.setProperty("--gate-card-max-width", width > 0 ? width + "px" : "");
}

// ensureGateCardWidthSync 装一次 ResizeObserver：对话列宽度一变（拖栏 / 收栏 /
// 改窗口）就重算门禁卡的宽度上限——门禁卡开着的时候也不许宽过对话区。
function ensureGateCardWidthSync() {
  const column = elements["conversation"];
  if (!column || gateCardWidthObserver) return;
  if (typeof ResizeObserver !== "function") return;
  gateCardWidthObserver = new ResizeObserver(() => syncGateCardWidth());
  gateCardWidthObserver.observe(column);
  syncGateCardWidth();
}

function renderInteraction(interaction) {
  // 用户本地关掉的失效卡：卡还在快照里时不得每帧重新弹出（否则点完"关闭"下一帧
  // 它就回来，等于没关）。换卡（不同 id）立刻清掉这条记忆——它只服务这一张。
  const incomingID = interaction?.id || "";
  if (dismissedInteractionID !== "" && dismissedInteractionID !== incomingID) dismissedInteractionID = "";
  if (incomingID !== "" && dismissedInteractionID === incomingID) interaction = null;
  const nextID = interaction?.id || "";
  if (nextID !== renderedInteractionID) {
    renderedInteractionID = nextID;
    if (interactionResolvingID !== nextID) interactionResolvingID = "";
    // 卡换人：上一张卡的提示条与兜底时钟都不属于新卡。
    if (interactionNotice.id !== nextID) interactionNotice = { id: "", message: "", tone: "warning", dismiss: false };
    if (nextID === "") clearInteractionResolveTimer();
    // 新卡开出来：实测对话列宽度，门禁卡不许宽过对话区。
    if (nextID !== "") {
      ensureGateCardWidthSync();
      syncGateCardWidth();
    }
  }
  renderedInteraction = interaction || null;
  elements["interaction-modal"].classList.toggle("hidden", !interaction);
  if (!interaction) {
    lastInteractionSignature = "";
    clearInteractionDiff();
    return;
  }
  // 提示条（提交被拒 / 已失效 / 已提交未结案）属于这张卡时才画，且**进签名**——
  // 不进签名的话"无 → 有"这一帧会被签名判等吃掉，用户永远看不到那句说明。
  const notice = interactionNotice.id === interaction.id ? interactionNotice : null;
  // diff 目标由 diff-view.js 的唯一判据掰好再进签名（哪些路径算合法目标只在
  // 那一处判——H1 接线纪律），签名本身不复制这条判据。
  const interactionSignature = interactionRenderSignature(interaction, {
    diffPaths: diffTargetsFromInteraction(interaction).map(target => target.path),
    notice
  });
  if (interactionSignature === lastInteractionSignature) return;
  lastInteractionSignature = interactionSignature;
  // 诊断日志（权限弹窗排查用；正常运行时无副作用）。
  console.info("[interaction] opened:", interaction.id, interaction.tool_name || interaction.kind);
  // 门禁卡极简（2026-12-18）：弹窗头部那几行 chrome 不再与卡正文各写一份——
  // 风险档进卡面标题行的徽标，问题与预览进卡面（询问卡的关键信息 / 折叠详情）。
  // #interaction-title 仍写：它是 role=dialog 的 aria-labelledby，可访问名称不能
  // 跟着小字一起删掉；视觉上走 .sr-only（标题由卡面那一行承担）。
  elements["interaction-title"].classList.add("sr-only");
  elements["interaction-title"].textContent = gateCardTitle(interaction);
  // H1：审批卡上的改动可以直接看到 diff（不用先同意再去看文件）。证据是**异步**
  // 拉回来的一段只读补丁，卡片本身不等待它——等不及也不是阻塞审批的理由。
  renderInteractionDiff(interaction);
  // 门禁卡正文（interaction-card.js 的唯一渲染入口）：标题行 + 关键信息行 +
  // 折叠证据面（十字段 / 依据 / 档位 / 执行面都收在折叠区，一个字段都没删）。
  // 提示条就地写在最上面（宪法 §0.2 反馈就地发生）。
  if (elements["interaction-card"]) {
    writePanelHTML(elements["interaction-card"], interactionSignature,
      interactionNoticeHtml(notice) + gateCardHtml(interaction));
  }
  writePanelHTML(elements["interaction-options"], interactionSignature,
    (interaction.options || []).map(option =>
      `<button data-option="${escapeHtml(option.id)}" class="${escapeHtml(option.style || "")}">${escapeHtml(option.label)}</button>`
    ).join(""));
  bindInteractionOptionsClick();
  bindInteractionCardClick();
  const isResolving = interactionResolvingID === interaction.id;
  elements["interaction-options"].querySelectorAll("button").forEach(button => {
    button.disabled = isResolving;
  });
  // 弹窗打开时聚焦首个选项按钮（审批等待中强制可见交互入口）。只对**首次出现**的
  // 这张卡抢一次焦点：整页重绘每帧都可能让签名变化（薄/厚投影交替、提案补到），
  // 每帧 focus 会把用户正在输入框里打的字一次次抢走（宪法 §2.5：加载/刷新不抢走
  // 用户正在编辑的焦点）。
  const firstOption = elements["interaction-options"].querySelector("button");
  if (firstOption && !isResolving && focusedInteractionID !== interaction.id) {
    focusedInteractionID = interaction.id;
    setTimeout(() => firstOption.focus(), 0);
  }
}

// setModal 统一弹窗开合：打开时摘掉收起态、移除 .hidden；关闭时先挂 .is-closing
// 播反向"收回"动效，动画结束（或兜底超时 / 减少动效偏好）再落到 .hidden。
// 所有弹窗都走这一条路径，所以详情、表格、设置、命令面板的开合手感一致。
// 减少动效偏好的判据只有一处：motion.js 的 prefersReducedMotion（见 import）。
function setModal(id, open) {
  const el = elements[id];
  if (!el) return;
  const card = el.querySelector?.(".modal-card");
  el._motionAnimations?.forEach?.(animation => animation.cancel?.());
  el._motionAnimations = [];
  if (open) {
    if (el._closeTimer) { window.clearTimeout(el._closeTimer); el._closeTimer = 0; }
    el.classList.remove("is-closing");
    el.classList.remove("hidden");
    if (!prefersReducedMotion()) {
      const overlay = animateSpring(el, "state", [
        { opacity: 0 },
        { opacity: 1 }
      ]);
      const panel = card && animateSpring(card, "enter", [
        { opacity: 0, transform: "translateY(8px) scale(.98)" },
        { opacity: 1, transform: "translateY(0) scale(1)" }
      ]);
      el._motionAnimations = [overlay, panel].filter(Boolean);
      Promise.allSettled(el._motionAnimations.map(animation => animation.finished)).then(() => {
        el._motionAnimations?.forEach?.(animation => animation.cancel?.());
        el._motionAnimations = [];
      });
    }
    // 弹窗里的限高滚动块刚从 display:none 变可见：下一拍补一次边缘阴影
    // （几何此刻才可测）。setTimeout 同时避开模块求值期的 TDZ。
    window.setTimeout(refreshScrollShadows, 0);
    return;
  }
  if (el.classList.contains("hidden") || el.classList.contains("is-closing")) return;
  const finish = () => {
    if (!el.classList.contains("is-closing")) return;
    if (el._closeTimer) { window.clearTimeout(el._closeTimer); el._closeTimer = 0; }
    el.classList.remove("is-closing");
    el.classList.add("hidden");
  };
  if (prefersReducedMotion()) {
    el.classList.add("hidden");
    return;
  }
  el.classList.add("is-closing");
  const overlay = animateSpring(el, "exit", [
    { opacity: 1 },
    { opacity: 0 }
  ]);
  const panel = card && animateSpring(card, "exit", [
    { opacity: 1, transform: "translateY(0) scale(1)" },
    { opacity: 0, transform: "translateY(6px) scale(.99)" }
  ]);
  el._motionAnimations = [overlay, panel].filter(Boolean);
  Promise.allSettled(el._motionAnimations.map(animation => animation.finished)).then(() => {
    el._motionAnimations?.forEach?.(animation => animation.cancel?.());
    el._motionAnimations = [];
    finish();
  });
  // 兜底：动画被吞掉（元素不可见 / 事件丢失）时也要收起，不能让弹窗卡在半开态。
  el._closeTimer = window.setTimeout(finish, SPRING_PRESETS.exit.durationMs + 40);
}

function openRuntime() {
  setModal("runtime-modal", true);
}

function closeRuntime() {
  setModal("runtime-modal", false);
}

let settingsViewController = null;

function syncSettingsPanelHiddenClasses() {
  const page = elements["settings-page"];
  if (!page) return;
  for (const panel of page.querySelectorAll("[data-settings-page-panel]")) {
    panel.classList.toggle("hidden", Boolean(panel.hidden));
  }
}

function ensureSettingsViewController() {
  if (settingsViewController) return settingsViewController;
  const page = elements["settings-page"];
  if (!page) return null;
  const topClear = page.querySelector(".settings-search-clear");
  settingsViewController = createSettingsViewController({
    root: page,
    navContainer: elements["settings-nav"],
    pageElements: page.querySelectorAll("[data-settings-page-panel]"),
    scrollContainer: page.querySelector(".settings-pages"),
    searchInput: elements["settings-search-input"],
    emptyState: page.querySelector(".settings-search-empty"),
    clearButton: page.querySelector(".settings-empty-clear"),
    initialPage: SETTINGS_PAGES[0].id,
    onPageChange: () => {
      syncSettingsPanelHiddenClasses();
    },
    onSearchChange: ({ isSearching }) => {
      syncSettingsPanelHiddenClasses();
      if (topClear) topClear.hidden = !isSearching;
    },
    onClose: () => {
      closeSettings();
    }
  });
  topClear?.addEventListener("click", () => {
    settingsViewController?.clearSearch();
    elements["settings-search-input"]?.focus();
  });
  return settingsViewController;
}

// setSettingsPage 只切换设置弹窗内部的页面，不触碰快照或业务状态。页面归属是
// 结构契约：账户新增在二级弹窗，项目连接在项目设置。
function setSettingsPage(page) {
  ensureSettingsViewController()?.selectPage(page);
  syncSettingsPanelHiddenClasses();
}

// ensureSettingsView 是设置页**唯一**的就绪入口：装配既有 settings-view 控制器、
// 复位搜索与分类、再拉一次进程级读数。它只由两处调用——openSettings（顶栏入口）
// 与 rightPages 的 onChange（Ctrl+6 / 起始引导 / 其它开页路径），因此每条路径
// 都只有这一份初始化；page-settings.js 只搬节点，不持有第二份控制器。
async function ensureSettingsView() {
  const controller = ensureSettingsViewController();
  controller?.clearSearch();
  controller?.selectPage(SETTINGS_PAGES[0].id);
  syncSettingsPanelHiddenClasses();
  mountLiveDiagProbe();
  renderThemePicker();
  iconSettingsController?.render();
  renderSettingsAccountOverview(lastAccountsRuntime);
  if (elements["settings-diag-version"]) {
    elements["settings-diag-version"].textContent = elements["app-version"]?.textContent || "dev";
  }
  // 会话驻留窗口：**进程级**读数，另拉一次（不进快照）；读不到只说明一句，不拖累
  // 别的分段。
  await syncReleaseWindowReading();
  // 工具记录开关：**进程级**设置（落数据根 runtime-limits.json），与上面那条同一条读法。
  await syncToolRecordSetting();
  await syncToolCapabilitiesSetting();
  // 异步记忆收敛（Memory v2）开关：**进程级**设置（落数据根 runtime-limits.json）。
  await syncMemoryConsolidationSetting();
  // 账户：角色词表与各角色优先账户绑定（宿主下发）。读数不进快照，点一次查一次。
  await syncAccountAdminForm();
  await syncRoleAccounts();
}

// openSettings 是顶栏设置键的唯一行为：打开/激活设置页，不重复创建页面或控制器。
// showRightPage 同步挂载页面并触发 onChange；settingsOpening 让 onChange 跳过，
// 随后在这里统一调用一次 ensureSettingsView，避免一次打开拉两遍读数。
function openSettings() {
  const currentLeftPage = document.documentElement.dataset.leftPage;
  if (currentLeftPage && currentLeftPage !== "tasks") {
    showLeftPage("tasks");
  }
  if (document.documentElement.dataset.rightCollapsed === "true") {
    setRightMode("docked");
  }
  settingsOpening = true;
  try {
    showRightPage("settings");
  } finally {
    settingsOpening = false;
  }
  return ensureSettingsView();
}

function closeSettings() { rightPages.closePage("settings"); }

let editingAccountName = "";

function configureAccountForm(mode, details = {}) {
  const editing = mode === "edit";
  if (elements["account-add-modal-title"]) {
    elements["account-add-modal-title"].textContent = editing ? `编辑账户 ${details.name || ""}` : "添加账户";
  }
  if (elements["account-add-note"]) {
    elements["account-add-note"].textContent = editing
      ? "只改这条账户；API Key 留空表示保留原密钥。角色与账户名是身份，不从编辑窗口迁移。"
      : "完整表单写入 config/accounts.yaml 并热注册；API Key 只在宿主侧读取，不进入快照或界面回读。";
  }
  if (elements["account-add-submit"]) elements["account-add-submit"].textContent = editing ? "保存修改" : "添加账户";
  if (elements["account-add-role"]) elements["account-add-role"].disabled = editing;
  if (elements["account-add-model"]) elements["account-add-model"].value = details.model || "";
  if (elements["account-add-provider"]) elements["account-add-provider"].value = details.provider || "";
  if (elements["account-add-base-url"]) elements["account-add-base-url"].value = details.base_url || "";
  if (elements["account-add-effort"]) elements["account-add-effort"].value = details.reasoning_effort || "";
  if (elements["account-add-api-key"]) {
    elements["account-add-api-key"].value = "";
    elements["account-add-api-key"].placeholder = editing && details.api_key_set ? "留空保留现有密钥" : "sk-…";
  }
}

async function openAccountAdd(role = "") {
  editingAccountName = "";
  setAccountAddStatus("");
  await syncAccountAdminForm();
  configureAccountForm("add");
  if (role && elements["account-add-role"]) {
    elements["account-add-role"].value = role;
  }
  setModal("account-add-modal", true);
}

function closeAccountAdd() {
  if (elements["account-add-api-key"]) elements["account-add-api-key"].value = "";
  editingAccountName = "";
  setModal("account-add-modal", false);
  configureAccountForm("add");
}

let deletingAccountName = "";

async function openAccountEdit(name) {
  if (!name) return;
  try {
    const details = await invoke("AccountDetails", name);
    editingAccountName = name;
    setAccountAddStatus("");
    await syncAccountAdminForm();
    configureAccountForm("edit", details || {});
    if (elements["account-add-role"]) elements["account-add-role"].value = details?.role || "";
    setModal("account-add-modal", true);
  } catch (error) {
    showToast(error);
  }
}

function openAccountDelete(name, role = "") {
  deletingAccountName = name || "";
  if (elements["account-delete-message"]) {
    elements["account-delete-message"].textContent =
      `确定删除 ${name || "这条账户"}${role ? `（${role}）` : ""}？删除会改写 config/accounts.yaml；正在承流时需重启后彻底释放。`;
  }
  if (elements["account-delete-status"]) elements["account-delete-status"].textContent = "";
  setModal("account-delete-modal", true);
}

function closeAccountDelete() {
  deletingAccountName = "";
  setModal("account-delete-modal", false);
}

// ── 皮肤（组件库 token 层）────────────────────────────────
// 三层分工见 themes/README.md：组件库给元素基线，styles.css 给 Seelex 外观，
// 皮肤包只覆盖语义 token。颜色事实在皮肤 CSS 里，这里只负责选哪一套。
let themeController = null;
let wallpaperController = null;
// lastWindowAppearanceKey 是"已经交给 Go 的窗口外观"（`皮肤:材质`）：换肤回流会被
// 调用两次（<link> 换上是异步的，控制器先立即回流一次、onload 再回流一次），深浅
// 切换也会重跑同一条 onApplied——没有这个钥匙，一次换肤会白发几次跨进程写盘。
let lastWindowAppearanceKey = "";

// 四套皮肤的微缩工作台预览色板（浅 / 深两轴实时联动，与 themes/*.css 保持同源）。
const SKIN_PREVIEW_TOKENS = {
  glass: {
    light: {
      panel: "rgba(244, 248, 252, .72)",
      surface: "rgba(255, 255, 255, .82)",
      surface2: "rgba(247, 250, 253, .92)",
      accent: "#33404f",
      text: "#1d2733",
      border: "rgba(51, 64, 79, .18)",
      gradient: "linear-gradient(180deg, rgba(244, 248, 252, .84) 0%, rgba(208, 224, 238, .64) 100%)",
      texture: "none"
    },
    dark: {
      panel: "rgba(18, 25, 34, .76)",
      surface: "rgba(24, 32, 42, .84)",
      surface2: "rgba(31, 40, 52, .92)",
      accent: "#dbe6f2",
      text: "#eef4fb",
      border: "rgba(219, 230, 242, .18)",
      gradient: "linear-gradient(180deg, rgba(28, 35, 44, .88) 0%, rgba(12, 16, 22, .82) 100%)",
      texture: "none"
    }
  },
  "matcha-tiramisu": {
    light: {
      panel: "rgba(237, 244, 234, .72)",
      surface: "#fbf9f2",
      surface2: "#e1ecdd",
      accent: "#245736",
      text: "#163b23",
      border: "rgba(36, 87, 54, .18)",
      gradient: "linear-gradient(90deg, #e4f4e2 0%, #92c595 50%, #347043 100%)",
      texture: "radial-gradient(circle at 1px 1px, rgba(36, 87, 54, 0.14) 0.7px, transparent 0.7px), radial-gradient(circle at 5px 5px, rgba(111, 78, 55, 0.12) 0.7px, transparent 0.7px)"
    },
    dark: {
      panel: "rgba(19, 30, 22, .72)",
      surface: "#17241a",
      surface2: "#1f3023",
      accent: "#92d8a6",
      text: "#e6f2e9",
      border: "rgba(146, 216, 166, .20)",
      gradient: "linear-gradient(90deg, #2b4e36 0%, #173120 52%, #0a170f 100%)",
      texture: "radial-gradient(circle at 1px 1px, rgba(146, 216, 166, 0.16) 0.7px, transparent 0.7px), radial-gradient(circle at 5px 5px, rgba(217, 179, 140, 0.14) 0.7px, transparent 0.7px)"
    }
  },
  vscode: {
    light: {
      panel: "#f8f8f8",
      surface: "#ffffff",
      surface2: "#f0f4f9",
      accent: "#005fb8",
      text: "#1f1f1f",
      border: "#e4e4e7",
      gradient: "linear-gradient(180deg, #f8f8f8 0%, #eef2f7 100%)",
      texture: "none"
    },
    dark: {
      panel: "#181818",
      surface: "#1f1f1f",
      surface2: "#252526",
      accent: "#0078d4",
      text: "#cccccc",
      border: "#2f2f33",
      gradient: "linear-gradient(180deg, #1f1f1f 0%, #181818 100%)",
      texture: "none"
    }
  },
  "github-copilot": {
    light: {
      panel: "#f6f8fa",
      surface: "#ffffff",
      surface2: "#eef2f7",
      accent: "#6e40c9",
      text: "#1f2328",
      border: "#d0d7de",
      gradient: "linear-gradient(180deg, #f6f8fa 0%, #eef1f8 100%)",
      texture: "none"
    },
    dark: {
      panel: "#0d1117",
      surface: "#161b22",
      surface2: "#21262d",
      accent: "#8957e5",
      text: "#e6edf3",
      border: "#30363d",
      gradient: "linear-gradient(180deg, rgba(137, 87, 229, 0.22) 0%, rgba(56, 139, 253, 0.1) 30%, #0d1117 70%)",
      texture: "none"
    }
  }
};

function skinPreviewStyle(skinId, mode) {
  const entry = SKIN_PREVIEW_TOKENS[skinId]?.[mode === "dark" ? "dark" : "light"];
  if (!entry) return "";
  return [
    `--preview-panel:${entry.panel}`,
    `--preview-surface:${entry.surface}`,
    `--preview-surface-2:${entry.surface2}`,
    `--preview-accent:${entry.accent}`,
    `--preview-text:${entry.text}`,
    `--preview-border:${entry.border}`,
    `--preview-gradient:${entry.gradient}`,
    `--preview-texture:${entry.texture}`
  ].join(";");
}

// syncWindowAppearance 把"当前皮肤 + 自定义背景状态 → 窗口材质"经责任链确认后交给 Go 落盘。
// 窗口透明/亚克力只能在建窗时设（Wails 无运行时开关），所以这一步只写设置；
// 当启用自定义背景图/动图时，窗口回退 opaque 以确保正文清晰可读，清除背景后再恢复皮肤材质。
let inFlightWindowAppearanceKey = "";

async function syncWindowAppearance() {
  const skinId = themeController?.current()?.skin?.id || "";
  const hasWallpaper = Boolean(wallpaperController?.getState?.().hasWallpaper);
  const treatment = hasWallpaper ? WINDOW_TREATMENT_OPAQUE : resolveWindowTreatment(skinId);
  const key = `${skinId}:${treatment}`;
  if (key === lastWindowAppearanceKey || key === inFlightWindowAppearanceKey) return;
  inFlightWindowAppearanceKey = key;
  try {
    await invoke("SetWindowAppearance", skinId, treatment);
    lastWindowAppearanceKey = key;
  } catch {
    // 桥未就绪（浏览器预览 / headless）或宿主不落盘：换肤本身不受影响，下次回流再试。
  } finally {
    if (inFlightWindowAppearanceKey === key) inFlightWindowAppearanceKey = "";
  }
}

function themeStorage() {
  try {
    return window.localStorage;
  } catch {
    return null; // 隐私模式等：皮肤仍可切换，只是记不住
  }
}

function renderThemePicker() {
  const skinHost = elements["theme-picker"];
  const modeHost = elements["mode-picker"];
  if (!themeController) {
    if (skinHost) skinHost.innerHTML = '<span class="muted">皮肤清单未就绪</span>';
    if (modeHost) modeHost.innerHTML = '<span class="muted">深浅清单未就绪</span>';
    return;
  }
  const current = themeController.current();
  const currentSkin = current?.skin?.id || "";
  const currentMode = current?.mode || "light";
  if (skinHost) {
    skinHost.innerHTML = themeController.skins.map(skin => {
      const active = skin.id === currentSkin;
      const swatches = skin.swatches.map(color => `<i style="background:${escapeHtml(color)}"></i>`).join("");
      const previewStyle = skinPreviewStyle(skin.id, currentMode);
      return `<button type="button" class="theme-card${active ? " is-active" : ""}" data-skin-id="${escapeHtml(skin.id)}" role="radio" aria-checked="${active ? "true" : "false"}" title="${escapeHtml(skin.description)}">
      <div class="theme-preview" style="${escapeHtml(previewStyle)}" aria-hidden="true">
        <span class="theme-preview-texture"></span>
        <span class="theme-preview-sidebar">
          <span class="theme-preview-line is-accent"></span>
          <span class="theme-preview-line"></span>
          <span class="theme-preview-line"></span>
        </span>
        <span class="theme-preview-main">
          <span class="theme-preview-capsule"></span>
          <span class="theme-preview-composer"></span>
        </span>
      </div>
      <span class="theme-swatches" aria-hidden="true">${swatches}</span>
      <span class="theme-name">${escapeHtml(skin.name)}${active ? '<span class="theme-current">当前</span>' : ""}</span>
      <span class="theme-desc">${escapeHtml(skin.description)}</span>
    </button>`;
    }).join("");
  }
  if (modeHost) {
    modeHost.innerHTML = themeController.modes.map(mode => {
      const active = mode.id === currentMode;
      return `<button type="button" class="theme-card${active ? " is-active" : ""}" data-mode-id="${escapeHtml(mode.id)}" role="radio" aria-checked="${active ? "true" : "false"}" title="${escapeHtml(mode.description)}">
      <span class="theme-name">${escapeHtml(mode.name)}${active ? '<span class="theme-current">当前</span>' : ""}</span>
      <span class="theme-desc">${escapeHtml(mode.description)}</span>
    </button>`;
    }).join("");
  }
}

function isWallpaperVideo(config) {
  const mime = String(config?.mimeType || "").toLowerCase();
  const path = String(config?.assetPath || "").toLowerCase();
  return mime.startsWith("video/") || /\.(webm|mp4)$/i.test(path);
}

function syncWallpaperStage(wpState) {
  const stage = elements["wallpaper-stage"];
  const ambient = elements["wallpaper-ambient"];
  const img = elements["wallpaper-image"];
  const video = elements["wallpaper-video"];
  if (!stage || !img || !video || !wallpaperController) return;

  if (wpState?.hasWallpaper) {
    stage.hidden = false;
    if (ambient) ambient.hidden = true;
    wallpaperController.attachAmbientCanvas?.(null);
    if (isWallpaperVideo(wpState.config)) {
      img.hidden = true;
      img.removeAttribute("src");
      video.hidden = false;
      wallpaperController.attachMediaElement(video);
    } else {
      video.hidden = true;
      video.pause?.();
      video.removeAttribute("src");
      img.hidden = false;
      wallpaperController.attachMediaElement(img);
    }
    return;
  }

  if (wpState?.ambientPreset && ambient) {
    stage.hidden = false;
    img.hidden = true;
    img.removeAttribute("src");
    video.hidden = true;
    video.pause?.();
    video.removeAttribute("src");
    wallpaperController.attachMediaElement(null);
    ambient.hidden = false;
    wallpaperController.attachAmbientCanvas?.(ambient);
    return;
  }

  stage.hidden = true;
  if (ambient) ambient.hidden = true;
  img.hidden = true;
  video.hidden = true;
  wallpaperController.attachMediaElement(null);
  wallpaperController.attachAmbientCanvas?.(null);
}

function renderWallpaperWorkbench(wpState) {
  const stateData = wpState || wallpaperController?.getState?.();
  if (!stateData) return;
  const cfg = stateData.config;
  const clearBtn = elements["wallpaper-clear-btn"];
  if (clearBtn) clearBtn.hidden = !stateData.hasWallpaper;

  const statusEl = elements["wallpaper-status"];
  if (statusEl) {
    if (stateData.error) {
      statusEl.textContent = stateData.error;
    } else if (stateData.hasWallpaper) {
      const label = cfg.name || "已启用自定义背景";
      const suffix = stateData.reducedMotionFrozen
        ? "（已按减少动态效果偏好冻结首帧）"
        : (stateData.paused ? "（已暂停播放）" : (cfg.animated ? "（动态播放中）" : ""));
      statusEl.textContent = `当前背景：${label}${suffix}`;
    } else if (stateData.ambientPreset === "matcha-tiramisu") {
      const suffix = stateData.reducedMotionFrozen ? "（减少动态效果已定格静帧）" : "（动态水波光晕流淌中）";
      statusEl.textContent = `当前启用抹茶提拉米苏自带奶油流光与水面波纹背景${suffix}；上传本地图片或动图可覆盖。`;
    } else {
      statusEl.textContent = "未启用自定义背景；启用后将按下方参数自动融合前景面板。";
    }
  }

  const blurRange = elements["wallpaper-blur-range"];
  const blurValue = elements["wallpaper-blur-value"];
  if (blurRange) blurRange.value = String(cfg.blurPx);
  if (blurValue) blurValue.textContent = `${Math.round(cfg.blurPx)}px`;

  const scrimRange = elements["wallpaper-scrim-range"];
  const scrimValue = elements["wallpaper-scrim-value"];
  if (scrimRange) scrimRange.value = String(cfg.scrimAlpha);
  if (scrimValue) scrimValue.textContent = `${Math.round(cfg.scrimAlpha * 100)}%`;

  const panelRange = elements["wallpaper-panel-range"];
  const panelValue = elements["wallpaper-panel-value"];
  if (panelRange) panelRange.value = String(cfg.panelAlpha);
  if (panelValue) panelValue.textContent = `${Math.round(cfg.panelAlpha * 100)}%`;

  const fitGroup = elements["wallpaper-fit-group"];
  if (fitGroup) {
    for (const btn of fitGroup.querySelectorAll("[data-wallpaper-fit]")) {
      const active = btn.dataset.wallpaperFit === cfg.fit;
      btn.classList.toggle("is-active", active);
      btn.setAttribute("aria-checked", active ? "true" : "false");
    }
  }
}

// 沙箱渲染块的换肤通道（embed-theme.js）。两处接线：
//   · start()：在 document 上挂捕获阶段的 load 监听 —— 每枚 `.html-embed-frame`
//     加载完就补发一次当前主题（新块第一眼就是对的，不会先按缺省深色画一帧）；
//   · onApplied 里的 broadcast()：换皮肤/切深浅后把新 token 推给所有在屏的块。
// 帧不会因此重载，块内的交互状态（滚动、选中、播放中的动画）都留着。
const embedThemeRelay = createEmbedThemeRelay({ document, window });
embedThemeRelay.start();

async function initialiseTheme() {
  const manifest = await loadThemeManifest(window.fetch.bind(window));
  if (!wallpaperController) {
    wallpaperController = createWallpaperController({
      document,
      storage: themeStorage(),
      onChange: nextState => {
        syncWallpaperStage(nextState);
        renderWallpaperWorkbench(nextState);
        void syncWindowAppearance();
      }
    });
  }
  themeController = createThemeController({
    document,
    storage: themeStorage(),
    manifest,
    // 换肤要回流到 token 的 JS 消费方：xterm 的配色只在创建时取一次 token，
    // 不跟 CSS 变量走，必须由这里显式通知终端面板重取（否则换浅色皮肤后
    // 终端仍是深色底）。
    onApplied: ({ skin, mode } = {}) => {
      wallpaperController?.setAmbientSkin?.(skin?.id || "", mode || "light");
      terminalPanel.refreshTheme();
      // 沙箱渲染块（seelex-html）的帧是 opaque origin：它们读不到宿主的 CSS 变量，
      // 换肤后必须由宿主把新 token 主动推进去（见 embed-theme.js）。
      embedThemeRelay.broadcast();
      // 同时把"这套皮肤要哪种窗口"交出去（毛玻璃要做到真透，见 window-treatment.js）。
      void syncWindowAppearance();
    }
  });
  // 启动时套回上次的皮肤与深浅：皮肤 <link> 与 <html data-theme> 都由控制器决定。
  themeController.apply();
  renderThemePicker();
  const wpState = await wallpaperController.restore();
  syncWallpaperStage(wpState);
  renderWallpaperWorkbench(wpState);
}

elements["theme-picker"]?.addEventListener("click", event => {
  const card = event.target.closest("[data-skin-id]");
  if (!card || !themeController) return;
  themeController.applySkin(card.dataset.skinId);
  renderThemePicker();
});

elements["mode-picker"]?.addEventListener("click", event => {
  const card = event.target.closest("[data-mode-id]");
  if (!card || !themeController) return;
  themeController.applyMode(card.dataset.modeId);
  renderThemePicker();
});

async function handleWallpaperFile(file) {
  if (!file || !wallpaperController) return;
  const result = await wallpaperController.setBlobWallpaper(file, { name: file.name });
  if (!result.ok && result.error) showToast(result.error);
}

elements["wallpaper-workbench"]?.addEventListener("click", event => {
  const actionBtn = event.target.closest("[data-wallpaper-action]");
  if (actionBtn) {
    const action = actionBtn.dataset.wallpaperAction;
    if (action === "upload") {
      elements["wallpaper-file-input"]?.click();
    } else if (action === "clear" && wallpaperController) {
      void wallpaperController.clearWallpaper();
    }
    return;
  }
  const fitBtn = event.target.closest("[data-wallpaper-fit]");
  if (fitBtn && wallpaperController) {
    wallpaperController.updateConfig({ fit: fitBtn.dataset.wallpaperFit });
  }
});

elements["wallpaper-workbench"]?.addEventListener("input", event => {
  const slider = event.target.closest("[data-wallpaper-slider]");
  if (!slider || !wallpaperController) return;
  const key = slider.dataset.wallpaperSlider;
  if (!key) return;
  wallpaperController.updateConfig({ [key]: Number(slider.value) });
});

elements["wallpaper-workbench"]?.addEventListener("change", event => {
  if (event.target !== elements["wallpaper-file-input"]) return;
  const input = event.target;
  const file = input.files?.[0];
  input.value = "";
  if (file) void handleWallpaperFile(file);
});

elements["wallpaper-workbench"]?.addEventListener("dragover", event => {
  const dropzone = event.target.closest(".wallpaper-dropzone");
  if (!dropzone) return;
  event.preventDefault();
  dropzone.classList.add("is-drag-over");
});

elements["wallpaper-workbench"]?.addEventListener("dragleave", event => {
  const dropzone = event.target.closest(".wallpaper-dropzone");
  if (!dropzone || dropzone.contains(event.relatedTarget)) return;
  dropzone.classList.remove("is-drag-over");
});

elements["wallpaper-workbench"]?.addEventListener("drop", event => {
  const dropzone = event.target.closest(".wallpaper-dropzone");
  if (!dropzone) return;
  event.preventDefault();
  dropzone.classList.remove("is-drag-over");
  const file = event.dataTransfer?.files?.[0];
  if (file) void handleWallpaperFile(file);
});

window.addEventListener("pagehide", () => {
  uiViewLRU.dispose();
  wallpaperController?.destroy();
}, { once: true });

// 输入前缀（sigil）契约：与后端 application/core/completion.go 同一条表，前端
// 只消费不发明。权威说明见 docs/gui/modules/shell-and-interactions.md。
//   /  命令与工具   #  切换 Plugin   $  召回 Skill
// `@` **不是前缀**：J-1a 把"手动召唤团队"整条删掉后，用户拍板把这个字符让给**文件
// 指代**；J-1b 的定案是"`@` / `+` / 拖拽 = 同一条工作区相对路径引用"，而引用就是
// **正文文本**的一部分，因此它既不进后端路由器、也没有 sigil 语义（提交走与普通对话
// 同一条 SubmitToSession，见 composer-input.js）。前端只多做两件事：给候选（来自已
// 加载的工作区树）与渲染 chip（file-reference.js）。所以 SIGILS 与后端一一对应，
// `@` 另立一条：INLINE_TRIGGERS = 面板触发字符（含前端专属的 `@`）。
// INLINE_SUGGEST_DEBOUNCE_MS 是签名建议（sigil 前缀）RPC 的尾沿防抖窗口：
// 输入期间每键都问后端是纯浪费（候选只在停顿后才有意义），120ms 既让候选在停顿后
// 立刻出现，也不会把"连打"变成一串并发请求。
const INLINE_SUGGEST_DEBOUNCE_MS = 120;
let inlineSuggestTimer = null;

const SIGIL_COMMAND = "/";
const SIGIL_PLUGIN = "#";
const SIGIL_SKILL = "$";
const SIGILS = [SIGIL_COMMAND, SIGIL_PLUGIN, SIGIL_SKILL];
const INLINE_TRIGGERS = [...SIGILS, FILE_REF_TRIGGER];

// SIGIL_PATTERN 判定"内联建议该不该弹"：触发字符开头且还没进入参数区（无空白）。
const SIGIL_PATTERN = new RegExp(`^[${INLINE_TRIGGERS.map(sigil => `\\${sigil}`).join("")}][^\\s]*$`);

async function openCommandPalette(trigger = "/") {
  state.commandTrigger = SIGILS.includes(trigger) ? trigger : "/";
  state.commandSelected = 0;
  elements["command-search"].value = state.commandTrigger;
  syncCommandTriggers();
  setModal("command-modal", true);
  await updateCommandResults();
  elements["command-search"].focus();
  elements["command-search"].setSelectionRange(1, 1);
}

function closeCommandPalette() {
  setModal("command-modal", false);
}

function syncCommandTriggers() {
  elements["command-triggers"].querySelectorAll("button").forEach(button => {
    button.classList.toggle("active", button.dataset.trigger === state.commandTrigger);
  });
}

async function updateCommandResults() {
  let input = elements["command-search"].value.trimStart();
  if (!SIGILS.includes(input[0])) {
    input = state.commandTrigger + input;
    elements["command-search"].value = input;
  } else {
    state.commandTrigger = input[0];
    syncCommandTriggers();
  }
  try {
    state.commandSuggestions = await invoke("Suggestions", input) || [];
    state.commandSelected = Math.min(state.commandSelected, Math.max(state.commandSuggestions.length - 1, 0));
    renderSuggestionList(elements["command-results"], state.commandSuggestions, state.commandSelected, state.commandTrigger);
  } catch (error) {
    // D21：Suggestions 现在会 reject（补全目录没装配）。不只弹后端原文——先说人话
    // 结论，再把原因附上，并把候选清空（画一份过期的候选比画空更糟）。
    state.commandSuggestions = [];
    showToast(`补全不可用：${error?.message || error}`);
  }
}

// 建议列表（命令面板 / 内联提示共用一个渲染器）：点击走容器委托，
// 候选数组放 WeakMap（每容器一份，随 DOM 回收，不给闭包留悬挂引用）。
const suggestionLists = new WeakMap();

function renderSuggestionList(container, suggestions, selected, trigger, limit = suggestions.length, emptyText = "没有匹配的指令") {
  const visible = suggestions.slice(0, limit);
  suggestionLists.set(container, { visible, trigger });
  bindSuggestionList(container);
  container.innerHTML = visible.length
    ? visible.map((suggestion, index) => `<button class="command-result ${index === selected ? "selected" : ""}" type="button" data-index="${index}">
      <span class="command-result-icon">${icon(suggestionIcon(suggestion.kind), 14)}</span>
      <span class="command-prefix">${escapeHtml(trigger)}${escapeHtml(suggestion.text)}</span>
      <span class="command-description">${escapeHtml(suggestion.description || "")}</span>
      <span class="command-kind">${escapeHtml(suggestion.kind || "command")}</span>
    </button>`).join("")
    : `<span class="muted list-empty">${escapeHtml(emptyText)}</span>`;
}

function bindSuggestionList(container) {
  if (!container || container.dataset.suggestionBound === "1") return;
  container.dataset.suggestionBound = "1";
  container.addEventListener("click", event => {
    const button = event.target?.closest?.("button[data-index]");
    if (!button) return;
    const current = suggestionLists.get(container);
    acceptSuggestion(current?.visible?.[Number(button.dataset.index)], current?.trigger || "");
  });
}

function suggestionIcon(kind) {
  return ({ skill: "skill", plugin: "plugin", command: "command", team: "team", file: "file", folder: "folder" })[kind] || "command";
}

function acceptSuggestion(suggestion, trigger) {
  if (!suggestion) return;
  // `@` 是引用标记：走**同一套插入代码**（file-reference.js 的 applyFileReference），
  // 草稿不会被整段替换（`/` `#` `$` 那三个前缀的候选本来就是"整条输入 = 这个候选"，
  // 引用不是：它插在用户正在写的那句话里）。
  if (trigger === FILE_REF_TRIGGER) {
    // v30 M4/D13/S20：dots 页的 `@` 是 Dot/成员点名（suggestion.kind === "mention"），
    // 插入 `@名字` 而不是文件路径。
    if (suggestion.kind === "mention") {
      acceptMentionReference(suggestion.text);
      return;
    }
    acceptFileReference(suggestion.text);
    return;
  }
  elements.prompt.value = `${trigger}${suggestion.text} `;
  resizePrompt();
  markComposerEdited();
  closeCommandPalette();
  hideInlineSuggestions();
  elements.prompt.focus();
  elements.prompt.setSelectionRange(elements.prompt.value.length, elements.prompt.value.length);
}

// ── 文件引用（J-1b）──────────────────────────────────────────────────────────
// 三入口同一载体：`@文件`（内联面板）/ `+` 加号（选择器）/ 右栏工作树拖拽（原有接线）
// 都只产出**工作区相对路径**，共用 file-reference.js 的归一化与 chip。这里只管接线
// （DOM / Bridge），规则全在那个纯模块里。
//
// 候选索引：**已加载的工作区树**。为了让"按键路径只走已加载的树"成立，索引按工作区
// root 缓存（fileRefIndexRoot），只在首次需要时用一次 WorkspaceTree 列举拉取（depth 4），
// 之后按键只做内存筛选；换工作区即失效重取。**不逐键读盘**。
const FILE_REF_TREE_DEPTH = 4;
let fileRefIndex = [];
// fileRefIndexRoot = 索引属于哪个工作区 root（`null` = 还没拉过；空串也算"拉过了"，
// 免得不支持工作区的会话每次按键都重拉一遍）。
let fileRefIndexRoot = null;
let fileRefIndexLoading = null;

// fileRefIndexStale 判定索引要不要（重新）拉取：换工作区即失效。
function fileRefIndexStale() {
  return fileRefIndexRoot === null || fileRefIndexRoot !== (client.current()?.current_workspace?.root_path || "");
}

async function ensureFileRefIndex() {
  const root = client.current()?.current_workspace?.root_path || "";
  if (!root) {
    fileRefIndex = [];
    fileRefIndexRoot = "";
    return fileRefIndex;
  }
  if (!fileRefIndexStale()) return fileRefIndex;
  if (fileRefIndexLoading) return fileRefIndexLoading;
  fileRefIndexLoading = invoke("WorkspaceTree", "", FILE_REF_TREE_DEPTH)
    .then(listing => {
      fileRefIndex = fileReferenceIndex(listing?.entries);
      fileRefIndexRoot = root;
      return fileRefIndex;
    })
    .catch(error => {
      // 索引是增强面：未绑定工作区等情况静默返回空索引，不弹底层 RPC 报错打断输入。
      const msg = String(error?.message || error || "");
      if (!/no workspace bound/i.test(msg)) showToast(error);
      return fileRefIndex;
    })
    .finally(() => { fileRefIndexLoading = null; });
  return fileRefIndexLoading;
}

// 候选行的形状与命令面板同一套（renderSuggestionList 的 kind → 图标）：目录用 folder、
// 文件用 file，描述里给出完整路径（长路径被截断时仍可读全）。
function fileReferenceRows(items) {
  return items.map(item => ({
    text: item.path,
    description: item.dir ? "目录（agent 会自己列目录读）" : "文件（agent 用 read_file 读）",
    kind: item.dir ? "folder" : "file"
  }));
}

// acceptFileReference 是三个入口的**唯一插入点**：把路径写进草稿（`@路径 `，就是正文
// 里的文本），然后重画草稿 chip 条。非法路径不插（统一由一个判据拒绝）。
function acceptFileReference(rawPath) {
  const applied = applyFileReference(elements.prompt.value, elements.prompt.selectionStart ?? elements.prompt.value.length, rawPath);
  closeFilePicker();
  hideInlineSuggestions();
  if (!applied.ok) {
    showToast("只能引用工作区内的相对路径（不能是绝对路径、不能含 ..、不能超长）");
    return;
  }
  elements.prompt.value = applied.text;
  markComposerEdited();
  resizePrompt();
  renderComposerFileRefs();
  elements.prompt.focus();
  elements.prompt.setSelectionRange(applied.cursor, applied.cursor);
}

// renderComposerFileRefs 重画草稿区的引用 chip 条（与对话正文**同一枚 chip**）。
//
// 每次击键都会走到这里，所以两件事必须省：① 没有 @///. 的草稿连扫都不扫
// （判据在 file-reference.js 的 fileReferenceTokens，那里是唯一实现）；
// ② 产出的 chip 条与上一次逐字相同时不写 innerHTML（正文变了但引用没变是常态）。
let lastFileRefsHTML = "";
function renderComposerFileRefs() {
  const host = elements["composer-file-refs"];
  if (!host) return;
  const html = fileReferenceStripHTML(elements.prompt.value, { host: "composer" });
  if (html === lastFileRefsHTML) return;
  lastFileRefsHTML = html;
  host.innerHTML = html;
}

function closeFilePicker() {
  const picker = elements["composer-file-picker"];
  if (!picker) return;
  picker.classList.add("hidden");
  elements["file-button"]?.setAttribute("aria-expanded", "false");
}

async function openFilePicker() {
  const picker = elements["composer-file-picker"];
  if (!picker) return;
  picker.classList.remove("hidden");
  elements["file-button"]?.setAttribute("aria-expanded", "true");
  elements["composer-file-search"].value = "";
  state.filePickerSelected = 0;
  renderFilePickerResults();
  elements["composer-file-search"].focus();
  // 首次打开（或换了工作区）补一次索引：此后按键只筛内存，不读盘。
  if (fileRefIndexStale()) {
    await ensureFileRefIndex();
    if (!picker.classList.contains("hidden")) renderFilePickerResults();
  }
}

function renderFilePickerResults() {
  const query = elements["composer-file-search"]?.value || "";
  const items = fileReferenceCandidates(fileRefIndex, query, FILE_REF_CANDIDATE_LIMIT);
  state.filePickerItems = items;
  state.filePickerSelected = Math.min(state.filePickerSelected, Math.max(items.length - 1, 0));
  renderSuggestionList(elements["composer-file-results"], fileReferenceRows(items), state.filePickerSelected, FILE_REF_TRIGGER, FILE_REF_CANDIDATE_LIMIT, "没有匹配的工作区路径");
}

// 内联面板的 `@` 分支：候选只来自已加载索引（首次为空时补一次），**不调 Bridge**
// （后端的 Suggestions 表里没有 `@`——它不是前缀）。
function renderFileReferenceSuggestions(request, query) {
  if (request !== state.inlineRequest) return;
  const hasWorkspace = Boolean(client.current()?.current_workspace?.root_path);
  if (!hasWorkspace) {
    state.inlineSuggestions = [];
    state.inlineSelected = 0;
    elements["inline-suggestions"].classList.remove("hidden");
    renderSuggestionList(elements["inline-suggestions"], [], 0, FILE_REF_TRIGGER, FILE_REF_CANDIDATE_LIMIT, "当前会话未绑定项目工作区，绑定项目后可用 @ 引用文件");
    return;
  }
  const items = fileReferenceCandidates(fileRefIndex, query, FILE_REF_CANDIDATE_LIMIT);
  state.inlineSuggestions = fileReferenceRows(items);
  state.inlineSelected = Math.min(state.inlineSelected, Math.max(state.inlineSuggestions.length - 1, 0));
  elements["inline-suggestions"].classList.toggle("hidden", state.inlineSuggestions.length === 0);
  renderSuggestionList(elements["inline-suggestions"], state.inlineSuggestions, state.inlineSelected, FILE_REF_TRIGGER, FILE_REF_CANDIDATE_LIMIT, "没有匹配的工作区路径");
}

function wireFileReferenceEntry() {
  elements["file-button"]?.addEventListener("click", () => {
    if (elements["composer-file-picker"]?.classList.contains("hidden")) openFilePicker();
    else closeFilePicker();
  });
  elements["composer-file-close"]?.addEventListener("click", () => { closeFilePicker(); elements.prompt.focus(); });
  elements["composer-file-search"]?.addEventListener("input", () => {
    state.filePickerSelected = 0;
    renderFilePickerResults();
  });
  elements["composer-file-search"]?.addEventListener("keydown", event => {
    const items = state.filePickerItems || [];
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (items.length === 0) return;
      const direction = event.key === "ArrowDown" ? 1 : -1;
      state.filePickerSelected = (state.filePickerSelected + direction + items.length) % items.length;
      renderFilePickerResults();
      return;
    }
    if (event.key === "Enter" || event.key === "Tab") {
      event.preventDefault();
      acceptFileReference(items[state.filePickerSelected]?.path || "");
      return;
    }
    if (event.key === "Escape") {
      event.preventDefault();
      closeFilePicker();
      elements.prompt.focus();
    }
  });
  // 一条容器委托管两处 chip：草稿条的 × 删除、正文 chip 的"点开右栏详情"。
  // （草稿 chip 的正文点击不做事：它是引用标记，不是入口——入口是 × 与面板。）
  document.addEventListener("click", event => {
    // 点在选择器/加号之外 → 收起面板（不吞这次点击）。
    const picker = elements["composer-file-picker"];
    if (picker && !picker.classList.contains("hidden")
      && !event.target?.closest?.("#composer-file-picker")
      && !event.target?.closest?.("#file-button")) {
      closeFilePicker();
    }
    const remove = event.target?.closest?.("[data-file-ref-remove]");
    if (remove) {
      const chip = remove.closest("[data-file-ref]");
      if (chip) {
        elements.prompt.value = removeFileReference(elements.prompt.value, chip.dataset.fileRef);
        markComposerEdited();
        resizePrompt();
        renderComposerFileRefs();
        elements.prompt.focus();
      }
      return;
    }
    const chip = event.target?.closest?.(".message-body [data-file-ref]");
    if (!chip) {
      // 草稿区的 chip 只是引用标记（入口是 × 与面板）：点它把焦点还给输入框。
      if (event.target?.closest?.("[data-file-ref-host=\"composer\"]")) elements.prompt.focus();
      return;
    }
    const path = chip.dataset.fileRef || "";
    if (path === "") return;
    // 目录引用不是可预览的"文件"：说清它归 agent 自己列，别打开一个读不了的面板。
    if (chip.dataset.fileRefDir === "1") {
      showToast(`目录引用：${path}/（内容由 agent 自行列目录读取）`);
      return;
    }
    openFilePreview({ path, name: path.split("/").pop() || path });
  });
}
wireFileReferenceEntry();

async function updateInlineSuggestions() {
  // `@` 是**光标处的引用标记**，不是"整条输入必须以 @ 开头"：用户常在一句话中间引文件
  // （"看看 @src/app"）。判据因此落在**光标所在的那个词**上（file-reference.js 的
  // fileReferenceQuery：`@` 必须开启这个词，`user@example.com` 这类粘连词不误认）——
  // 光标在 `@词` 里就给候选，在别处就不给。命中时**不调 Bridge**：后端的 Suggestions
  // 表里没有 `@`（J-1a 起它不是前缀），候选只来自已加载的工作区树。
  const cursor = elements.prompt.selectionStart ?? elements.prompt.value.length;
  const reference = fileReferenceQuery(elements.prompt.value, cursor);
  if (reference) {
    // v30 M4/D13/S20：`@` 触发器按形态分流。dots 页只弹群成员/Dot 点名
    // （MentionRef 语义），**绝不弹代码文件路径**（Dot 物理无代码权限）；
    // 工程页才走工作区路径补全。
    if (mentionTriggerFor(currentWorkspaceMode()) === "mentions") {
      state.inlineRequest += 1;
      state.inlineTrigger = FILE_REF_TRIGGER;
      renderMentionSuggestions(reference.query);
      return;
    }
    const request = ++state.inlineRequest;
    state.inlineTrigger = FILE_REF_TRIGGER;
    renderFileReferenceSuggestions(request, reference.query);
    if (fileRefIndexStale()) {
      // 首次（或换工作区后）补一次索引，此后按键只筛内存（见 ensureFileRefIndex）。
      ensureFileRefIndex().then(() => renderFileReferenceSuggestions(request, reference.query));
    }
    return;
  }
  const input = elements.prompt.value.trimStart();
  if (!SIGIL_PATTERN.test(input)) {
    hideInlineSuggestions();
    return;
  }
  const request = ++state.inlineRequest;
  state.inlineTrigger = input[0];
  // 防抖 + 取消（2026-12-04）：前缀输入期间每个按键都会走到这里，而 `Suggestions`
  // 是一次 RPC。没有防抖时连打五个字符就发五个请求、全部在飞，每次回执都要再走一遍
  // 候选重画——用户看到的就是候选列表在闪。
  // 这里做**尾沿防抖**（安静 INLINE_SUGGEST_DEBOUNCE_MS 后才发一次），并用已有的
  // 请求序号做取消：等待期间有更新的输入（或 hideInlineSuggestions）推进了序号，
  // 这次就直接丢掉，不再发请求。
  await new Promise(resolve => {
    window.clearTimeout(inlineSuggestTimer);
    inlineSuggestTimer = window.setTimeout(resolve, INLINE_SUGGEST_DEBOUNCE_MS);
  });
  if (request !== state.inlineRequest) return;
  try {
    const suggestions = await invoke("Suggestions", input) || [];
    if (request !== state.inlineRequest) return;
    state.inlineSuggestions = suggestions.slice(0, 8);
    state.inlineSelected = Math.min(state.inlineSelected, Math.max(state.inlineSuggestions.length - 1, 0));
    elements["inline-suggestions"].classList.toggle("hidden", state.inlineSuggestions.length === 0);
    renderSuggestionList(elements["inline-suggestions"], state.inlineSuggestions, state.inlineSelected, state.inlineTrigger, 8);
  } catch (error) {
    // D21：同上——补全取不到就不画候选（hideInlineSuggestions 会把请求序号推进，
    // 迟到的响应也不会再画），并把结论说成人话。
    hideInlineSuggestions();
    showToast(`补全不可用：${error?.message || error}`);
  }
}

function hideInlineSuggestions() {
  state.inlineRequest++;
  state.inlineSuggestions = [];
  state.inlineSelected = 0;
  elements["inline-suggestions"].classList.add("hidden");
}

function nextClientSubmissionID() {
  const random = globalThis.crypto?.randomUUID?.();
  if (random) return `submit-${random}`;
  return `submit-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;
}

function renderMainSubmissionPending(active) {
  const snapshot = client.current();
  if (!snapshot) return;
  const activating = Boolean(active) || Boolean(snapshot.chat?.activation_pending);
  const chat = { ...(snapshot.chat || {}), activation_pending: activating };
  renderIncremental(
    { ...snapshot, chat },
    "submission.pending",
    { activating },
    { streamPhase: streamCadence.phase() }
  );
}

// 急停的**两级队列状态**（按键面，按会话记）：
//
// 后端判据只有一个（QueueApplication.StopQueueLocked）：第一次停止把队列置 hold
// ——在飞回合停下、pending 原样保留、不再提升成下一轮；第二次停止才丢弃待发输入。
// 这条表只管"提示词说第几级"：用户再发一条消息（显式提交）时清掉，下一次按停止
// 重新从第一级开始。它不参与任何后端判定。
const stopQueueHold = new Map();

function stopQueueHeldFor(sessionID) {
  return stopQueueHold.get(String(sessionID || "")) === true;
}

function markStopQueueHeld(sessionID, held) {
  const key = String(sessionID || "");
  if (!key) return;
  if (held) stopQueueHold.set(key, true);
  else stopQueueHold.delete(key);
}

function clearStopQueueHold(sessionID) {
  markStopQueueHeld(sessionID, false);
}

// enqueueComposerToEditQueue 把输入框里的正文（连同附件 ref）放进**编辑队列**：
// 前端本地事实，可排序 / 退回编辑 / 删除，全程不打后端（设计稿 §1.2、缺陷 D4）。
// 附件随这一条进了队列：输入框里的 chip 条撤掉（缩略图的所有权跟着条目走，退回
// 编辑时再还原）。
function enqueueComposerToEditQueue({ text = "", imageRefs = [], documentRefs = [] } = {}) {
  const content = String(text || "");
  if (!content.trim() && imageRefs.length === 0 && documentRefs.length === 0) return false;
  const item = createEditQueueItem({
    clientMsgID: nextClientSubmissionID(),
    content,
    imageRefs,
    documentRefs,
    attachments: composerAttachments,
    documents: composerDocuments
  });
  const result = editQueue.append(item);
  if (!result.added) {
    showToast("编辑队列已满，先发一批再继续");
    return false;
  }
  composerAttachments = [];
  composerDocuments = [];
  renderComposerAttachments();
  elements.prompt.value = "";
  composerDirty = false;
  renderComposerFileRefs();
  resizePrompt();
  chatView.renderQueue();
  return true;
}

// commitEditQueueToReadyQueue 把**编辑队列整批**提交进就绪队列（服务端权威、
// append-only）。输入框里还没提交的正文先并入这一批：用户点发送键的语义就是
// "把手上攒着的这些一起发出去"。
//
// 乐观窗口：请求发出、回执未到期间，这批输入以**乐观队列条**留在就绪段；
// 回执确认后改由对话区 pending 用户行承接（client-state 经 queue-lifecycle 判定），
// 直到权威用户行按 client_msg_ids 认领；全程不整份 refresh（避免整页重绘闪屏）。
async function commitEditQueueToReadyQueue() {
  const pending = {
    text: elements.prompt.value.trim(),
    imageRefs: composerAttachments.map(item => String(item?.ref || "")).filter(Boolean),
    documentRefs: composerDocuments.map(item => String(item?.ref || "")).filter(Boolean)
  };
  if (pending.text || pending.imageRefs.length > 0 || pending.documentRefs.length > 0) {
    enqueueComposerToEditQueue(pending);
  }
  const items = editQueue.items;
  if (!items.length) return false;
  const sessionID = String(client.current()?.session?.id || "");
  if (!sessionID) {
    showToast("当前会话不可用，这批输入没有发出");
    return false;
  }
  if (state.mainSubmissionInFlight) return false;
  state.mainSubmissionInFlight = true;
  // 编辑队列清空：这批输入离开本地编辑段（下面的乐观队列条接管它们的可见性）。
  editQueue.takeAll();
  const batch = editQueueCommitItems(items);
  // 请求先发出去，乐观窗口随后打开：窗口的起点正是"commit 已发出"。
  const pendingCommit = invoke("QueueCommit", sessionID, batch);
  for (const item of items) client.beginQueueCommit(item.clientMsgID, item.content);
  try {
    const receipt = await pendingCommit;
    if (receipt?.accepted !== true) throw new Error("会话未接受这批队列输入");
    for (const item of items) client.confirmQueueCommit(item.clientMsgID);
    // 不整份 refresh：confirmQueueCommit 的 submission.pending 增量已把 pending 行
    // 画进对话区；权威队列/合并用户行走后端 chat.changed / message.added 事件投影。
  } catch (error) {
    for (const item of items) client.cancelQueueCommit(item.clientMsgID);
    // 提交失败：正文放回编辑队列，用户改完可以重发（不静默丢输入）。
    for (const item of items) editQueue.append(item);
    showToast(error);
  } finally {
    state.mainSubmissionInFlight = false;
    chatView.renderQueue();
  }
  return true;
}

// submitComposerInput 是「一条输入进入当前视图会话」的**唯一提交链**：composer 的回车 /
// 发送键，以及图形视图与内置浏览器页的 ask-agent 都走它（ask-agent 此前自己拼
// composerSubmitPlan + invoke，绕过了在途锁、乐观行、回执对账与运行中的编辑队列）。
// 入参：text 是已 trim 的正文；imageRefs / documentRefs 是随这次提交走的附件 ref；
// commitQueue 是运行中时发送键的语义（把编辑队列整批 commit 进就绪队列）。
// 返回 true 只表示"这次输入已交给后端"：输入框的事后书架——移除已发送的那段正文——
// 留给 composer 的 submit 接线，ask-agent 不动输入框，不该覆盖或清掉用户手边的草稿。
// 运行中的两条路（进编辑队列 / commit 编辑队列）自己管输入框：入队成功才清空、队列
// 满则原样留下，所以一律返回 false，不让接线再清一遍。
async function submitComposerInput({ text, imageRefs, documentRefs, commitQueue = false }) {
  const hasContent = Boolean(text) || imageRefs.length > 0 || documentRefs.length > 0;
  // 只要编辑队列里还有待提交条目，点击发送键就整批提交到后端就绪队列（不锁死在
  // running === true 分支：回合恰好在点击前结束时仍必须能把编辑队列发出去）。
  if (commitQueue && editQueue.size() > 0) {
    await commitEditQueueToReadyQueue();
    return false;
  }
  // 运行中：输入**不进后端队列**，而是先进**编辑队列**（前端本地事实，可排序 / 退回
  // 编辑 / 删除，全程不打后端——设计稿 §1.2、缺陷 D4）。
  //   - 回车 / ask-agent（commitQueue=false）→ 进编辑队列，不打后端；
  //   - 发送键（commitQueue=true）→ 编辑队列整批 commit 进就绪队列。
  if (client.current()?.chat?.running === true) {
    if (commitQueue) {
      await commitEditQueueToReadyQueue();
      return false;
    }
    if (!hasContent) return false;
    enqueueComposerToEditQueue({ text, imageRefs, documentRefs });
    return false;
  }
  if (!hasContent) return false;
  if (state.mainSubmissionInFlight) return false;
  state.mainSubmissionInFlight = true;
  // 提交瞬间先关闭浮层，别让候选面板跨过 RPC 往返继续撑着布局。
  hideInlineSuggestions();
  closeFilePicker();
  let optimisticClientMsgID = "";
  renderMainSubmissionPending(true);
  try {
    // 提交路由：普通对话显式钉给**当前视图会话**（SubmitToSession），sigil
    // 输入交回后端路由器（规则见 composer-input.js composerSubmitPlan）。这样
    // "一个会话在跑、想发给另一个空闲会话"时，运行中会话不会因为后端视图指针
    // 的切换窗口把输入吸进自己的队列。视图会话 ID 在 await 之前取：这是本次
    // 提交要发往的会话，不是 RPC 回来时的会话。
    //
    // 图片 / 文档 ref 一并交给后端：它把这些 ref 解析成展示元数据写进这条用户
    // 消息，对话区因此能在消息下面画出缩略图与文档卡（否则字节只进了会话分区，
    // 用户自己再也看不到自己发了什么）。
    //
    // 有文档时走 SubmitToSessionWithAttachments（桥面签名见 gui/bridge_session.go：
    // sessionID, text, imageRefs, documentRefs, clientMsgID）；没有文档仍走旧的
    // SubmitToSessionWithReceipt，保持向后兼容。
    const plan = composerSubmitPlan({ text, viewedSessionID: client.current()?.session?.id, imageRefs });
    if (plan.rpc === "SubmitToSession") {
      optimisticClientMsgID = nextClientSubmissionID();
      client.beginSubmission(optimisticClientMsgID, text, { documents: composerDocuments.slice() });
    }
    const withDocuments = plan.rpc === "SubmitToSession" && documentRefs.length > 0;
    const receipt = withDocuments
      ? await invoke(
        "SubmitToSessionWithAttachments",
        plan.args[0], plan.args[1], plan.args[2], documentRefs, optimisticClientMsgID
      )
      : plan.rpc === "SubmitToSession"
        ? await invoke("SubmitToSessionWithReceipt", ...plan.args, optimisticClientMsgID)
        : await invoke(plan.rpc, ...plan.args);
    if (plan.rpc === "SubmitToSession" && receipt?.accepted !== true) {
      throw new Error("会话未接受这条输入");
    }
    // 把宿主回执里的 queued 交还给 client-state：它才是"排队还是直接开回合"的
    // 唯一权威。不这么做，前端只能拿本地快照的 running 猜——回合刚起/刚收尾
    // 的滞后窗口会把排队输入先画进对话，再等下一条事件才搬到队列（用户看到
    // 的"进度要等下一条消息发出去才出现"，以及中间态像被吞了）。
    if (optimisticClientMsgID) {
      client.confirmSubmission(optimisticClientMsgID, { queued: receipt?.queued === true });
    }
    // 附件**确实**随这次提交送出去了才清 chip 条：sigil 输入走的是后端路由器
    // （命令/插件/技能），那条路不吃附件，chip 必须留在框里（下方给提示），
    // 不能一边说"没发出去"一边把附件清掉。
    const carried = plan.rpc === "SubmitToSession";
    if (carried) {
      clearComposerAttachments();
      clearComposerDocuments();
    } else if (imageRefs.length > 0 || documentRefs.length > 0) {
      showToast("命令 / 插件 / 技能输入不随附件，附件仍挂在输入框上");
    }
    const submittedSessionID = plan.rpc === "SubmitToSession" ? String(plan.args[0] || "") : "";
    // 用户再发一条消息 = 恢复：急停留下的"队列已暂停"两级状态在这里结束，
    // 下一次按停止重新从第一级（暂停队列）开始。
    clearStopQueueHold(submittedSessionID || client.current()?.session?.id);
    // 提交结果（D1，2026-12-10 W3）：常规对话**不再**整份 refresh。结果已经由
    // 回执 + 增量事件完整表达——乐观行由 beginSubmission 当场画出，直达/排队由
    // confirmSubmission 按回执（queued 的唯一权威）落定，running/正文/持久行由
    // turn.started / message.added / message.delta / chat.changed 增量到达；
    // 后端在受理时还会发 snapshot.changed（application/conversation/turn_start.go
    // 的 publishStart），刷新路径本来就会自己跑。这里再刷一次 = 一次发送触发
    // 两次整份快照 + 一轮全面板重写（"发一条消息整页闪一下"的直接来源）。
    // sigil 路由（命令 / 插件 / 技能）没有可消费的回执面，仍要对齐一次快照。
    if (plan.rpc !== "SubmitToSession") await refresh({ scroll: false });
    return true;
  } catch (error) {
    if (optimisticClientMsgID) client.cancelSubmission(optimisticClientMsgID);
    showToast(error);
    return false;
  } finally {
    state.mainSubmissionInFlight = false;
    renderMainSubmissionPending(false);
  }
}

elements.composer.addEventListener("submit", async event => {
  event.preventDefault();
  const sent = elements.prompt.value;
  const text = sent.trim();
  // 只有附件没有字也是一次真实输入（"看这张截图" / "读这份表"）：附件存在时允许
  // 空正文提交，否则用户把截图拖进来按 Enter 会得到"什么都没发生"。
  const imageRefs = composerAttachments.map(item => String(item?.ref || "")).filter(Boolean);
  // 文档 ref 与图片同一条提交：后端解析成展示元数据后随消息行落盘（对话区据此
  // 画出文档卡）。解析中（pending）的条目没有 ref，不参与提交。
  const documentRefs = composerDocuments.map(item => String(item?.ref || "")).filter(Boolean);
  // 发送键在运行中 = commit 编辑队列；回车只是再排一条。规则与落点都在提交链里。
  const commitQueue = event.submitter === elements["send-button"];
  const accepted = await submitComposerInput({ text, imageRefs, documentRefs, commitQueue });
  if (accepted) {
    // 提交是异步 RPC：往返期间用户可能已继续输入，只移除已发送的那段（规则见
    // composer-input.js），不整框清空——整框清空会把这段新输入一起吞掉。
    elements.prompt.value = clearSubmittedText(elements.prompt.value, sent);
    composerDirty = false;
    // 已发出的引用进了正文（消息行进对话区后 chip 由增量渲染带出）；草稿里剩下的
    // 那部分（提交往返期间追加的新输入）重新算一次 chip 条。
    renderComposerFileRefs();
    resizePrompt();
  }
  elements.prompt.focus();
});

elements.prompt.addEventListener("keydown", event => {
  if (!elements["inline-suggestions"].classList.contains("hidden") && state.inlineSuggestions.length) {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const direction = event.key === "ArrowDown" ? 1 : -1;
      state.inlineSelected = (state.inlineSelected + direction + state.inlineSuggestions.length) % state.inlineSuggestions.length;
      renderSuggestionList(elements["inline-suggestions"], state.inlineSuggestions, state.inlineSelected, state.inlineTrigger, state.inlineTrigger === FILE_REF_TRIGGER ? FILE_REF_CANDIDATE_LIMIT : 8);
      return;
    }
    if (event.key === "Tab") {
      event.preventDefault();
      acceptSuggestion(state.inlineSuggestions[state.inlineSelected], state.inlineTrigger);
      return;
    }
    if (event.key === "Escape") {
      event.preventDefault();
      hideInlineSuggestions();
      return;
    }
  }
  // 中文输入法确认候选词时也会触发 Enter（isComposing / composition 跟踪 /
  // keyCode 229 三重判据，见 composer-input.js），此时不能发送。
  if (event.key === "Enter" && !event.shiftKey && !isComposingEnter(event, composerComposing)) {
    event.preventDefault();
    elements.composer.requestSubmit();
  }
});
elements.prompt.addEventListener("compositionstart", () => { composerComposing = true; });
elements.prompt.addEventListener("compositionend", () => { composerComposing = false; });
elements.prompt.addEventListener("input", () => {
  resizePrompt();
  markComposerEdited();
  state.inlineSelected = 0;
  // 草稿里的引用 chip 条跟着正文重画（同一枚 chip 的草稿宿主）。
  renderComposerFileRefs();
  updateInlineSuggestions();
});

const composerActivityReporter = createComposerActivityReporter({
  getContext: () => ({
    sessionID: String(client.current()?.session?.id || "").trim(),
    projectID: String(client.current()?.project?.id || "").trim(),
  }),
  onReport: payload => {
    if (!payload?.session_id) return;
    return invoke("NotifyComposerActivity", payload.session_id).catch(() => {});
  },
});
composerActivityReporter.bind(elements.prompt);

elements["stop-button"].addEventListener("click", async () => {
  elements["stop-button"].disabled = true;
  // 急停的“即时反馈”：先让状态变成“正在急停…”，再去请求后端。
  // 后端受理到 turn.interrupted 之间可能还在收尾当前工具/子进程，这段窗口里
  // 界面必须说“正在停”，而不是继续“执行中”（否则就像按钮没反应）。
  chatView.markStopping(true);
  chatView.renderControls(client.current());
  // 两阶段提示的输入在 await 之前取：刷新之后队列可能已经被后端清掉。
  const stopSessionID = String(client.current()?.session?.id || "");
  const queuedBeforeStop = Number(client.current()?.chat?.queued_count || 0);
  const alreadyHeld = stopQueueHeldFor(stopSessionID);
  try {
    // The backend owns the active request ID. Passing an empty ID avoids a
    // stale renderer snapshot preventing cancellation after a queued turn
    // has rotated the request ID.
    const cancelled = await invoke("CancelChat", "");
    if (!cancelled) {
      chatView.markStopping(false);
      showToast("当前没有正在运行的回合可以停止");
    } else if (queuedBeforeStop > 0 && !alreadyHeld) {
      // 第一级：在飞回合已停，队列被暂停（用户再按一次才丢弃）。
      markStopQueueHeld(stopSessionID, true);
      showToast("已暂停队列（再按一次停止丢弃队列）");
    } else if (queuedBeforeStop > 0 && alreadyHeld) {
      // 第二级：队列已丢弃。
      markStopQueueHeld(stopSessionID, false);
      showToast("队列已丢弃");
    }
    await refresh({ scroll: false });
  }
  catch (error) {
    // D21：CancelChat 现在会把失败 reject 回来（没有可停的回合 / 后端不可达）。
    // 先说人话结论，再把后端原文附在括号里——不许静默当成"停掉了"。
    chatView.markStopping(false);
    showToast(`停止回合失败：${error?.message || String(error)}`);
    await refresh({ scroll: false });
  }
  finally { elements["stop-button"].disabled = false; }
});

// ── 右侧索引（会话内全量用户输入）数据面与回读通道 ─────────────────────
// 刻度来自后端全量索引（Bridge.SessionInputIndex）：只索引用户输入、覆盖整
// 会话（含尚未加载到窗口的早期轮次），且只带摘要不带正文。索引不进 Snapshot，
// 所以按「视图会话 + 已加载窗口形状」做指纹去重：指纹没变不重复拉取，会话已
// 切走的迟到响应直接丢弃（避免旧会话刻度盖到新会话上）。
let inputIndexSignature = "";
let inputIndexInFlight = false;

async function refreshInputIndex(snapshot) {
  const sessionID = snapshot?.session?.id || "";
  if (!sessionID) {
    inputIndexSignature = "";
    conversationView.inputIndex(null);
    return;
  }
  // 指纹的判据只有一份：conversation-wheel.js 的 inputIndexSignature。
  // 它不含 conversation 总行数——tool 行增长不改变用户输入刻度，旧指纹会让
  // 每个工具行都重拉一次全量索引；现在只在用户输入/翻页/回合开始收尾时变。
  const signature = inputIndexSignatureOf(snapshot);
  if (signature === inputIndexSignature || inputIndexInFlight) return;
  inputIndexInFlight = true;
  try {
    const payload = await invoke("SessionInputIndex", sessionID);
    if ((client.current()?.session?.id || "") !== sessionID) return;
    inputIndexSignature = signature;
    conversationView.inputIndex(payload);
  } catch (error) {
    // 索引是增强面：拉取失败退回「窗口内用户行」临时刻度，不打断会话；不记
    // 指纹，下一次整份渲染会重试。
    console.warn("[input-index]", error);
  } finally {
    inputIndexInFlight = false;
  }
}

// locateInputByReadBack 是轮轴的「回读那一页」通道：点击尚未加载的刻度时按
// 窗口步长把更早历史读进前端，并回答「是否真的多读出一页」——返回 false 让
// 轮轴停止空翻（已到最早一页 / 回读失败）。几何与刻度表由 loadOlderHistory
// 内的 refresh 与轮轴自身刷新接手。
async function locateInputByReadBack() {
  const before = (client.current()?.conversation || []).length;
  await loadOlderHistory();
  const after = (client.current()?.conversation || []).length;
  return after > before;
}

// loadOlderHistory 取更早一页（sentinel 自动触发与「加载更早」按钮共用）。
//
// limit 语义（后端 application/history.LoadMoreHistory）：
//   - 0 = 一整窗：窗口整体后退一页，与旧窗口**零重叠**。显式「加载更早」按钮与
//     轮轴按页回读走这条（回读页数按整窗估算，见 planInputLocate）；
//   - 0<limit<window = 增量步长：窗口只后退 limit 行，重叠 window-limit 行。滚到顶
//     的自动翻页走这条——重叠让 captureScrollAnchor 记下的锚点行还留在 DOM 里，
//     视口位置能精确还原；否则锚点行整批消失，只能靠高度增量猜，而整窗后退时
//     新旧高度几乎相等、增量≈0，用户会被甩到新窗口顶部（整整一页之前）。
async function loadOlderHistory({ incremental = false } = {}) {
  try {
    const snapshot = client.current();
    const limit = incremental
      ? incrementalHistoryLimit({
        windowSize: Number(snapshot?.conversation_window || 0),
        visible: (snapshot?.conversation || []).length
      })
      : 0;
    await invoke("LoadMoreHistory", limit);
    await refresh({ scroll: "anchor" });
  } catch (error) { showToast(error); }
}

// returnToLatest 从历史浏览回到最新一页（窗口重新贴尾，回看期间的新消息
// 由这次基线一并带回）。
async function returnToLatest() {
  try { await invoke("LoadLatestHistory"); await refresh({ scroll: "bottom" }); }
  catch (error) { showToast(error); }
}

elements["load-history"].addEventListener("click", () => loadOlderHistory());
elements["latest-history"].addEventListener("click", returnToLatest);

async function startNewTaskSession() {
  // 与工作区路径同一套切换呈现：骨架与输入锁在点击瞬间生效，等待
  // BeginNewSession 的窗口里旧会话正文已换成骨架，流式增量不再逐帧
  // 全量重绘长会话（复用 renderIncremental 的 switching 分支）。
  enterSessionSwitchLoading();
  try {
    closeNewSessionModal();
    await beginNewSession();
  } catch (error) {
    showToast(error);
  } finally {
    exitSessionSwitchLoading();
  }
}

elements["new-session"].addEventListener("click", () => { void startNewTaskSession(); });
elements["add-project-button"].addEventListener("click", openAddProjectModal);

// ── 新建会话弹窗（两步：任务会话 / 工作区会话）──────────────────────────
let newProjectDrafts = [];

function openNewSessionModal() {
  showNewSessionStep(1);
  renderNewProjectDrafts();
  setModal("new-session-modal", true);
}

// openAddProjectModal 直达「添加项目」步骤：用户点击左栏「+ 添加项目」或
// 未关联分组右侧的「+」时，不再先经过混合弹窗第一步，直接进入项目文件夹登记与选择。
function openAddProjectModal() {
  showNewSessionStep(2);
  renderNewProjectDrafts();
  renderNewSessionWorkspaces();
  setModal("new-session-modal", true);
  elements["new-project-path-input"]?.focus?.();
}

function closeNewSessionModal() {
  setModal("new-session-modal", false);
  showNewSessionStep(1);
}

function showNewSessionStep(step) {
  elements["new-session-step-1"].classList.toggle("hidden", step !== 1);
  elements["new-session-step-2"].classList.toggle("hidden", step !== 2);
}

async function beginNewSession(workspaceID = "") {
  try {
    showLeftPage("tasks");
    // BeginNewSession 在返回前已等过一轮会话目录刷新，因此这次重拉的快照
    // 携带权威左侧栏列表（前端不再回填旧列表掩盖异步竞态）。
    if (workspaceID) {
      await invoke("BeginNewSessionInWorkspace", workspaceID);
    } else {
      await invoke("BeginNewSession");
    }
    await refresh({ scroll: "bottom" });
  }
  catch (error) { showToast(error); }
}

// ── 切换在途的呈现开关（新建任务会话 / 绑工作区共用同一对）──────────────
// enter：点击瞬间就拆掉旧会话正文换 switching 骨架并锁输入——切换的第一帧
// 就给出反馈，长会话的整树拆除发生在等待窗口的最前面；守卫（resumingSessionID）
// 置位后，等待窗口里旧会话的流式增量经 renderIncremental 的 switching 分支也
// 全部落到骨架行上，不再按 50ms cadence 逐帧全量重绘长会话。
// exit：清守卫并按最终权威快照恢复正文、输入区与侧栏（失败时同样恢复）。
function enterSessionSwitchLoading() {
  state.resumingSessionID = "__switching__";
  publishConversationProbe(chatView.renderSessionLoading("switching"));
  chatView.renderControls(client.current(), true);
}

function exitSessionSwitchLoading() {
  state.resumingSessionID = "";
  const latest = client.current();
  if (latest) {
    renderConversationSurface(latest, { mode: "bottom", page: true });
    chatView.renderControls(latest);
    rerenderSessions();
  }
}

async function beginNewSessionInWorkspace(workspaceID) {
  enterSessionSwitchLoading();
  try {
    closeNewSessionModal();
    // 一步成型（I3）：新建工作区会话直接经 BeginNewSessionInWorkspace 在
    // session.create 当场写入归属，不再走 BeginNewSession → BindWorkspace 两步序列。
    await beginNewSession(workspaceID);
  } catch (error) {
    showToast(error);
  } finally {
    exitSessionSwitchLoading();
  }
}

function normalizePath(value) {
  return String(value || "").replace(/\\/g, "/").replace(/\/+$/, "").toLowerCase();
}

function newProjectNameFromPath(path) {
  return String(path || "").replace(/[\\/]+$/, "").split(/[\\/]/).pop() || "project";
}

// addProjectPathFromInput 是「手动输入本地路径」两个入口（新建项目 / Dot 项目管理）共用的
// 读值与空值判据；路径合法性与重复判据分别由 addNewProjectDraft / appendDotRouteToDOM
// 持有，这里不复制第二套路径校验。
function readProjectPathInput(input) {
  const value = String(input?.value || "").trim();
  if (!value) {
    showToast({ message: "请输入本地目录的绝对路径" });
    input?.focus?.();
    return "";
  }
  return value;
}

function clearProjectPathInput(input) {
  if (input) input.value = "";
  input?.focus?.();
}

function addNewProjectDraft(rootPath) {
  const path = String(rootPath || "").trim();
  if (!path) return false;
  const key = normalizePath(path);
  if (newProjectDrafts.some(draft => normalizePath(draft.rootPath) === key)) return false;
  newProjectDrafts.push({ name: newProjectNameFromPath(path), rootPath: path });
  renderNewProjectDrafts();
  return true;
}

function renderNewProjectDrafts() {
  const host = elements["new-project-drafts"];
  const create = elements["new-project-create"];
  if (!host) return;
  host.innerHTML = newProjectDrafts.length
    ? newProjectDrafts.map((draft, index) => `
      <div class="new-project-draft-row" data-new-project-draft="${index}">
        <span class="new-project-draft-index">${String(index + 1).padStart(2, "0")}</span>
        <span class="new-project-draft-main">
          <input class="new-project-draft-name" data-new-project-name="${index}" value="${escapeHtml(draft.name)}" aria-label="项目名称" spellcheck="false">
          <span class="new-project-draft-path" title="${escapeHtml(draft.rootPath)}">${escapeHtml(draft.rootPath)}</span>
        </span>
        <button class="icon-button subtle new-project-draft-remove" type="button" data-new-project-remove="${index}" title="移出待创建列表" aria-label="移出待创建列表" data-icon="close"></button>
      </div>`).join("")
    : '<div class="new-project-empty">尚未加入项目文件夹</div>';
  hydrateIcons(host);
  if (create) {
    create.disabled = newProjectDrafts.length === 0;
    create.textContent = newProjectDrafts.length ? `创建 ${newProjectDrafts.length} 个项目` : "创建项目";
  }
}

function renderNewSessionWorkspaces() {
  const snapshot = client.current() || {};
  const workspaces = Array.isArray(snapshot.workspaces) ? snapshot.workspaces : [];
  const current = snapshot.current_workspace || null;
  const rows = workspaces.map(workspace => `
    <button type="button" class="stack-button new-session-ws${current && current.id === workspace.id ? " active" : ""}" data-new-session-ws="${escapeHtml(workspace.id)}">
      <span class="entry-name">${icon("folder", 13)} ${escapeHtml(workspace.name)}</span>
      <small>${escapeHtml(workspace.root_path || "")}</small>
    </button>`).join("");
  const unbind = current
    ? `<button type="button" class="text-button new-session-unbind" data-new-session-unbind="1">解除当前绑定：${escapeHtml(current.name)}</button>`
    : "";
  elements["new-session-workspace-list"].innerHTML =
    (rows || '<span class="muted list-empty">暂无工作区</span>') + unbind;
}

elements["new-session-task"].addEventListener("click", () => { void startNewTaskSession(); });

elements["new-session-workspace"].addEventListener("click", () => {
  showNewSessionStep(2);
  renderNewSessionWorkspaces();
});

elements["new-session-back"].addEventListener("click", () => showNewSessionStep(1));

elements["new-session-close"].addEventListener("click", closeNewSessionModal);

elements["new-project-drafts"].addEventListener("input", event => {
  const input = event.target.closest?.("[data-new-project-name]");
  if (!input) return;
  const index = Number(input.dataset.newProjectName);
  if (Number.isInteger(index) && newProjectDrafts[index]) newProjectDrafts[index].name = input.value;
});

elements["new-project-drafts"].addEventListener("click", event => {
  const button = event.target.closest?.("[data-new-project-remove]");
  if (!button) return;
  const index = Number(button.dataset.newProjectRemove);
  if (!Number.isInteger(index)) return;
  newProjectDrafts.splice(index, 1);
  renderNewProjectDrafts();
});

elements["new-project-create"].addEventListener("click", async () => {
  if (newProjectDrafts.length === 0) return;
  const requests = newProjectDrafts.map(draft => ({
    name: String(draft.name || "").trim(),
    root_path: draft.rootPath,
    git_remote: ""
  }));
  if (requests.some(request => !request.name)) {
    showToast("项目名称不能为空");
    return;
  }
  const button = elements["new-project-create"];
  button.disabled = true;
  try {
    // split 形态的 workspace 写面由 sessiond 受理；空实例还没有视图会话时，
    // 先进入草稿建立可路由的会话，再登记项目。已有会话时保持当前任务不变。
    if (!client.current()?.session?.id) {
      await beginNewSession();
      if (!client.current()?.session?.id) {
        throw new Error("无法建立项目创建所需的草稿会话");
      }
    }
    const result = await invoke("CreateWorkspaces", requests);
    const created = Array.isArray(result?.workspaces) ? result.workspaces : [];
    newProjectDrafts = [];
    renderNewProjectDrafts();
    await refresh({ scroll: false });
    renderNewSessionWorkspaces();
    showToast(created.length ? `已创建 ${created.length} 个项目` : "项目已创建");
  } catch (error) {
    // 批量创建可能已写入前几项后才遇到 I/O 错误：先刷新权威项目表，再从待建清单里
    // 移除**已经在后端**的根路径——否则用户点重试会拿同一目录再创建一次（后端会拒，
    // 但用户看到的是"我明明建过的项目报错"）。刷新本身失败就不动清单，让用户看得见
    // 尚未处理的输入。
    showToast(error);
    try {
      await refresh({ scroll: false });
      const existingRoots = new Set(
        (client.current()?.workspaces || []).map(workspace => normalizePath(workspace.root_path))
      );
      newProjectDrafts = newProjectDrafts.filter(draft => !existingRoots.has(normalizePath(draft.rootPath)));
      renderNewSessionWorkspaces();
    } catch {
      /* 刷新失败时保留 temp list，让用户看得到尚未处理的输入。 */
    }
  } finally {
    renderNewProjectDrafts();
  }
});

elements["new-session-workspace-list"].addEventListener("click", async event => {
  const workspaceButton = event.target.closest?.("[data-new-session-ws]");
  if (workspaceButton) {
    await beginNewSessionInWorkspace(workspaceButton.dataset.newSessionWs);
    return;
  }
  if (event.target.closest?.("[data-new-session-unbind]")) {
    if (!confirm("确认解除当前项目绑定？")) return;
    try {
      await invoke("UnbindWorkspace");
    } catch (error) {
      // D21：解绑要写视图投影，失败会 reject。既不假装成功，也不假装失败了一半：
      // 直接说结论 + 后端原文，并重取一次快照让界面回到"实际生效的样子"。
      showToast(`解除项目绑定失败：${error?.message || String(error)}`);
      await refresh({ scroll: false });
      return;
    }
    await refresh({ scroll: false });
    renderNewSessionWorkspaces();
  }
});

elements["new-session-pick-folder"].addEventListener("click", async () => {
  try {
    const dir = await invoke("PickDirectory");
    if (!dir) return;
    if (!addNewProjectDraft(dir)) showToast("这个文件夹已在待创建列表中");
  } catch (error) { showToast(error); }
});

// 非桌面（gui-web）构建没有原生目录对话框：允许直接输入本地绝对路径进入同一个
// temp list，仍由最后的「创建项目」批量提交，不在这里触发任何写入。
elements["new-project-path-form"]?.addEventListener("submit", event => {
  event.preventDefault();
  const input = elements["new-project-path-input"];
  const path = readProjectPathInput(input);
  if (!path) return;
  if (!addNewProjectDraft(path)) {
    showToast({ message: "这个文件夹已在待创建列表中" });
    input?.focus?.();
    return;
  }
  clearProjectPathInput(input);
});

elements["runtime-close"].addEventListener("click", closeRuntime);
function closePermissionPopover({ restoreFocus = false } = {}) {
  const popover = elements["perm-selector-popover"];
  const trigger = elements["perm-selector-trigger"];
  if (!popover || popover.classList.contains("hidden")) return;
  popover.classList.add("hidden");
  trigger?.setAttribute("aria-expanded", "false");
  if (restoreFocus) trigger?.focus();
}

function togglePermissionPopover() {
  const popover = elements["perm-selector-popover"];
  const trigger = elements["perm-selector-trigger"];
  if (!popover) return;
  const opening = popover.classList.contains("hidden");
  if (opening) {
    closeFilePicker();
    closeComposerProjectPopover();
    hideInlineSuggestions();
    popover.classList.remove("hidden");
    trigger?.setAttribute("aria-expanded", "true");
    const activeChip = elements["perm-profile-group"]?.querySelector?.('[aria-checked="true"]')
      || elements["perm-profile-group"]?.querySelector?.("[data-permission-profile]");
    activeChip?.focus();
  } else {
    closePermissionPopover();
  }
}

// ── 输入框底部项目选择器（初始化前 / 草稿 / 已初始化会话均支持切换项目）──────
function renderComposerProjectPopover() {
  const host = elements["composer-project-list"];
  if (!host) return;
  const snapshot = client.current() || {};
  const workspaces = Array.isArray(snapshot.workspaces) ? snapshot.workspaces : [];
  const current = snapshot.current_workspace || null;
  const rows = workspaces.map(workspace => {
    const active = Boolean(current && current.id === workspace.id);
    return `<button type="button" class="composer-project-option${active ? " is-active" : ""}" role="option" aria-selected="${active ? "true" : "false"}" data-composer-project-id="${escapeHtml(workspace.id)}">
      <span class="composer-project-option-icon" aria-hidden="true">${icon("folder", 12)}</span>
      <span class="composer-project-option-name">${escapeHtml(workspace.name)}</span>
      ${active ? `<span class="composer-project-option-check" aria-hidden="true">${icon("check", 12)}</span>` : ""}
    </button>`;
  }).join("");
  const unbind = current
    ? `<button type="button" class="composer-project-option is-unbind" role="option" aria-selected="false" data-composer-project-unbind="1">
        <span class="composer-project-option-icon" aria-hidden="true">${icon("close", 12)}</span>
        <span class="composer-project-option-name">解除当前项目绑定</span>
      </button>`
    : "";
  host.innerHTML = (rows || '<div class="composer-project-empty">暂无已登记项目</div>') + unbind;
}

function closeComposerProjectPopover({ restoreFocus = false } = {}) {
  const popover = elements["composer-project-popover"];
  const trigger = elements["composer-project-chip"];
  if (!popover || popover.classList.contains("hidden")) return;
  popover.classList.add("hidden");
  trigger?.setAttribute("aria-expanded", "false");
  if (restoreFocus) trigger?.focus?.();
}

function toggleComposerProjectPopover() {
  const popover = elements["composer-project-popover"];
  const trigger = elements["composer-project-chip"];
  if (!popover) return;
  const opening = popover.classList.contains("hidden");
  if (opening) {
    closeFilePicker();
    closePermissionPopover();
    hideInlineSuggestions();
    renderComposerProjectPopover();
    popover.classList.remove("hidden");
    trigger?.setAttribute("aria-expanded", "true");
    const activeItem = elements["composer-project-list"]?.querySelector?.('[aria-selected="true"]')
      || elements["composer-project-list"]?.querySelector?.("button");
    activeItem?.focus?.();
  } else {
    closeComposerProjectPopover();
  }
}

// selectComposerProject 在输入框底部选择/切换项目：
//   - 会话尚未初始化（无 session.id）：走 BeginNewSessionInWorkspace 一步创建绑定该项目的草稿会话；
//   - 已有草稿或已初始化会话（有 session.id）：原地 BindWorkspace，保留用户尚未发送的输入。
async function selectComposerProject(workspaceID) {
  const targetID = String(workspaceID || "").trim();
  if (!targetID) return;
  const snapshot = client.current() || {};
  const currentWorkspaceID = snapshot.current_workspace?.id || "";
  closeComposerProjectPopover({ restoreFocus: true });
  if (currentWorkspaceID === targetID) return;
  const sessionID = String(snapshot.session?.id || "").trim();
  try {
    if (!sessionID) {
      await invoke("BeginNewSessionInWorkspace", targetID);
    } else {
      await invoke("BindWorkspace", targetID);
    }
    await refresh({ scroll: false });
  } catch (error) {
    showToast(`选择项目失败：${error?.message || String(error)}`);
    await refresh({ scroll: false }).catch(() => {});
  }
}

async function unbindComposerProject() {
  closeComposerProjectPopover({ restoreFocus: true });
  try {
    await invoke("UnbindWorkspace");
    await refresh({ scroll: false });
  } catch (error) {
    showToast(`解除项目绑定失败：${error?.message || String(error)}`);
    await refresh({ scroll: false }).catch(() => {});
  }
}

elements["composer-project-chip"]?.addEventListener("click", event => {
  event.preventDefault();
  event.stopPropagation();
  toggleComposerProjectPopover();
});

elements["composer-project-popover"]?.addEventListener("keydown", event => {
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    closeComposerProjectPopover({ restoreFocus: true });
  }
});

elements["composer-project-list"]?.addEventListener("click", async event => {
  const option = event.target?.closest?.("[data-composer-project-id]");
  if (option) {
    await selectComposerProject(option.dataset.composerProjectId);
    return;
  }
  if (event.target?.closest?.("[data-composer-project-unbind]")) {
    await unbindComposerProject();
  }
});

elements["composer-project-add"]?.addEventListener("click", () => {
  closeComposerProjectPopover();
  openAddProjectModal();
});

document.addEventListener("click", event => {
  const popover = elements["composer-project-popover"];
  if (!popover || popover.classList.contains("hidden")) return;
  if (elements["composer-project-selector"]?.contains?.(event.target)) return;
  closeComposerProjectPopover();
});

elements["perm-selector-trigger"]?.addEventListener("click", event => {
  event.preventDefault();
  event.stopPropagation();
  togglePermissionPopover();
});
elements["perm-selector-popover"]?.addEventListener("keydown", event => {
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    closePermissionPopover({ restoreFocus: true });
  }
});
document.addEventListener("click", event => {
  const popover = elements["perm-selector-popover"];
  if (!popover || popover.classList.contains("hidden")) return;
  if (elements["perm-selector"]?.contains?.(event.target)) return;
  closePermissionPopover();
});

// 权限 v2 S4b：四模式单选（互斥）。点选走 Bridge.SetPermissionProfile，回执是
// **真正生效**的模式：先按回执重绘（用户立刻看到结果），随后拉快照对齐服务端事实
// （唯一事实源仍是快照投影）。切模式请求在途时锁住单选，避免连点交错。
elements["perm-profile-group"]?.addEventListener("click", async event => {
  const chip = event.target?.closest?.("[data-permission-profile]");
  if (!chip || permissionProfilePending || chip.disabled) return;
  const runtime = client.current()?.runtime || {};
  const target = String(chip.dataset.permissionProfile || "");
  if (!isValidProfile(target) || target === currentProfile(runtime)) {
    closePermissionPopover();
    return;
  }
  permissionProfilePending = true;
  setPermissionChipsDisabled(true);
  try {
    const effective = await invoke("SetPermissionProfile", target);
    renderPermissionControls(Object.assign({}, runtime, {
      permission_profile: isValidProfile(effective) ? effective : target
    }));
    closePermissionPopover();
    await refresh({ scroll: false });
  } catch (error) {
    showToast(error);
  } finally {
    permissionProfilePending = false;
    setPermissionChipsDisabled(false);
  }
});
// 单选组的键盘导航：←/→/↑/↓ 在四模式间循环移动焦点（radiogroup 的常规操作）。
// 顺序取 permission-profile.js 的 profileOrder()（与视觉顺序同一份词表），不读
// DOM 顺序，避免"DOM 顺序 / 契约顺序"两套判据。移动焦点不提交：回车/空格才切。
elements["perm-profile-group"]?.addEventListener("keydown", event => {
  if (!["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"].includes(event.key)) return;
  const chips = [...(elements["perm-profile-group"]?.querySelectorAll?.("[data-permission-profile]") || [])];
  if (chips.length === 0) return;
  const index = chips.indexOf(document.activeElement);
  if (index < 0) return;
  event.preventDefault();
  const step = event.key === "ArrowRight" || event.key === "ArrowDown" ? 1 : -1;
  const order = profileOrder();
  const at = order.indexOf(chips[index].dataset.permissionProfile || "");
  const nextID = order[(at + step + order.length) % order.length];
  chips.find(chip => chip.dataset.permissionProfile === nextID)?.focus();
});
// 「允许操作电脑」是作用在模式之上的收窄开关（不是第五个模式）：切换走
// Bridge.SetAllowDesktop，回执是真正生效值。失败时把开关拨回快照里的值，界面
// 不会停在"看起来已开启"。
elements["allow-desktop"]?.addEventListener("change", async event => {
  const toggle = event.currentTarget;
  const wanted = Boolean(toggle.checked);
  toggle.disabled = true;
  try {
    const enabled = await invoke("SetAllowDesktop", wanted);
    renderPermissionControls(Object.assign({}, client.current()?.runtime || {}, {
      allow_desktop: Boolean(enabled)
    }));
    await refresh({ scroll: false });
  } catch (error) {
    showToast(error);
    renderPermissionControls(client.current()?.runtime || {});
  } finally {
    toggle.disabled = false;
  }
});
// 「允许联网」与「允许操作电脑」同构：切换走 Bridge.SetAllowNet，回执是真正生效值。
// 失败时把开关拨回快照里的值，界面不会停在"看起来已开启"。
async function onAllowNetToggleChange(event) {
  const toggle = event.currentTarget;
  const wanted = Boolean(toggle.checked);
  toggle.disabled = true;
  try {
    const enabled = await invoke("SetAllowNet", wanted);
    renderPermissionControls(Object.assign({}, client.current()?.runtime || {}, {
      allow_net: Boolean(enabled)
    }));
    await refresh({ scroll: false });
  } catch (error) {
    showToast(error);
    renderPermissionControls(client.current()?.runtime || {});
  } finally {
    toggle.disabled = false;
  }
}
// 改动弹层（H1）：与审批卡共用同一个渲染器，只是落点不同。
elements["diff-modal-close"]?.addEventListener("click", closeDiffModal);
elements["settings-button"].addEventListener("click", openSettings);
elements["settings-close"].addEventListener("click", closeSettings);
elements["settings-account-add-btn"]?.addEventListener("click", () => {
  void openAccountAdd();
});
elements["settings-account-overview"]?.addEventListener("click", event => {
  const addBtn = event.target.closest("[data-role-account-add]");
  if (addBtn) {
    void openAccountAdd(addBtn.dataset.roleAccountAdd || "");
    return;
  }
  const editBtn = event.target.closest("[data-account-edit]");
  if (editBtn) {
    void openAccountEdit(editBtn.dataset.accountEdit || "");
    return;
  }
  const deleteBtn = event.target.closest("[data-account-delete]");
  if (deleteBtn) {
    openAccountDelete(deleteBtn.dataset.accountDelete || "", deleteBtn.dataset.accountRole || "");
  }
});
elements["settings-account-overview"]?.addEventListener("change", async event => {
  const select = event.target.closest("[data-role-account-select]");
  if (!select) return;
  const role = select.dataset.roleAccountSelect || "";
  const account = select.value || "";
  if (!role || !account) return;
  select.disabled = true;
  try {
    await invoke("SetRoleAccount", role, account);
    if (role === "agent") {
      await invoke("SelectAccount", account).catch(() => {});
    }
    cachedRolePreferredAccounts = { ...cachedRolePreferredAccounts, [role]: account };
    await refresh({ scroll: false });
    await syncRoleAccounts();
    showToast(`${role} 角色已切换为 ${account}`);
  } catch (error) {
    showToast(error);
    await syncRoleAccounts();
  } finally {
    select.disabled = false;
  }
});
elements["account-add-cancel"]?.addEventListener("click", closeAccountAdd);
elements["account-add-cancel-footer"]?.addEventListener("click", closeAccountAdd);
elements["command-close"].addEventListener("click", closeCommandPalette);

elements["command-triggers"].querySelectorAll("button").forEach(button => {
  button.addEventListener("click", () => openCommandPalette(button.dataset.trigger));
});

elements["command-search"].addEventListener("input", () => {
  state.commandSelected = 0;
  updateCommandResults();
});

elements["command-search"].addEventListener("keydown", event => {
  if (event.key === "Escape") {
    event.preventDefault();
    closeCommandPalette();
    elements.prompt.focus();
    return;
  }
  if ((event.key === "ArrowDown" || event.key === "ArrowUp") && state.commandSuggestions.length) {
    event.preventDefault();
    const direction = event.key === "ArrowDown" ? 1 : -1;
    state.commandSelected = (state.commandSelected + direction + state.commandSuggestions.length) % state.commandSuggestions.length;
    renderSuggestionList(elements["command-results"], state.commandSuggestions, state.commandSelected, state.commandTrigger);
    elements["command-results"].querySelector(".selected")?.scrollIntoView({ block: "nearest" });
    return;
  }
  if ((event.key === "Enter" || event.key === "Tab") && state.commandSuggestions.length) {
    event.preventDefault();
    acceptSuggestion(state.commandSuggestions[state.commandSelected], state.commandTrigger);
  }
});

// ── 定时周期任务 ───────────────────────────────────────────

// 周期锚点只在"日及以上"的单位上出现：子日周期（分钟/小时）没有"几点开始"
// 可言，它的起点就是创建时刻。与后端 validatePeriod 同一份口径（那边拒绝，
// 这边不显示，免得用户点了才被拒）。
const SCHED_ANCHOR_UNITS = new Set(["day", "week", "month"]);

// editingScheduledTaskID 非空 = 弹窗处于编辑态（提交走 UpdateScheduledTask）。
// 与"草稿"同一条纪律：弹窗是**同一套控件**的两个模式，不另建一份表单。
let editingScheduledTaskID = "";

// openScheduledTaskDialog 打开中栏编辑器：新建（无参）= 回到默认（周期重复 / 每天 /
// 开始时间空 → 需要用户在"开始时间"与"每个周期按当前时间"里选一个）；编辑
// (= 任务快照) = 用 scheduledTaskFormFields 把这条任务填回同一套控件。
function openScheduledTaskDialog(task) {
  const editing = Boolean(task?.id);
  editingScheduledTaskID = editing ? String(task.id) : "";
  const fields = editing
    ? scheduledTaskFormFields(task)
    : { name: "", prompt: "", mode: "period", periodValue: "1", periodUnit: "day", startClock: "", startWeekday: "1", anchorNow: false, runAtValue: "", enabled: true, workspaceId: "", reasoningEffort: "", loopLimit: "" };
  elements["sched-name"].value = fields.name;
  elements["sched-prompt"].value = fields.prompt;
  renderScheduledWorkspaceOptions(fields.workspaceId);
  renderScheduledAssemblyOptions(fields);
  elements["sched-mode"].value = fields.mode;
  elements["sched-period-value"].value = fields.periodValue;
  elements["sched-period-unit"].value = fields.periodUnit;
  elements["sched-start-clock"].value = fields.startClock;
  elements["sched-start-weekday"].value = fields.startWeekday;
  elements["sched-anchor-now"].checked = fields.anchorNow;
  elements["sched-datetime"].value = fields.runAtValue;
  elements["sched-enabled"].checked = fields.enabled;
  // 同一个中栏编辑器的两个模式：标题、提交按钮、启用勾的文案都跟着走。
  elements["scheduled-task-modal-title"].textContent = editing ? "编辑定时任务" : "新建定时任务";
  elements["sched-enabled-label"].textContent = editing ? "启用" : "创建后立即启用";
  elements["sched-submit"].textContent = editing ? "保存修改" : "创建任务";
  syncScheduledTaskFields();
  showLeftPage("scheduled");
  document.querySelector(".workspace")?.classList.add("is-task-schedule");
  elements["scheduled-editor"]?.classList.remove("hidden");
  elements["sched-name"].focus();
}

// renderScheduledWorkspaceOptions 用快照里的工作区列表填新建弹窗的下拉：
// 空值 = 无工作区（新会话不绑项目）。任务存的是工作区 ID，名称只做展示。
// preferredID = 要选中的工作区（新建时是当前会话的工作区；编辑时是这条任务
// 自己绑的工作区——编辑不该把工作区悄悄改成"当前会话那个"）。
function renderScheduledWorkspaceOptions(preferredID) {
  const select = elements["sched-workspace"];
  if (!select) return;
  const snapshot = client.current() || {};
  const workspaces = Array.isArray(snapshot.workspaces) ? snapshot.workspaces : [];
  const current = snapshot.current_workspace || null;
  select.innerHTML = [`<option value="">（无工作区）</option>`]
    .concat(workspaces.map(workspace =>
      `<option value="${escapeHtml(workspace.id)}">${escapeHtml(workspace.name)}${workspace.root_path ? ` — ${escapeHtml(workspace.root_path)}` : ""}</option>`))
    .join("");
  // 新建默认跟随当前会话的工作区：用户多半就是想让任务在这个项目里跑。
  const preferred = preferredID || current?.id || "";
  select.value = workspaces.some(workspace => workspace.id === preferred) ? preferred : "";
}

// renderScheduledAssemblyOptions 填两格装配选项：
//   - 权限模式：选项来自快照的 runtime.permission_profiles（后端下发，前端不自造
//     模式名——两处各写一套就会漂移）。目录为空（裸宿主/测试桩）时不加选项，
//     提交的模式是空串 = 后端按默认 confirm 处理（后台没人能点审批）。
//   - 插件装配：选项来自快照的 runtime.plugins；多选，空选 = 继承宿主当前激活
//     插件。默认选中 preferred.plugins（编辑态 = 这条任务自己声明的那几个）。
function renderScheduledAssemblyOptions(preferred) {
  const runtime = (client.current() || {}).runtime || {};
  const profileSelect = elements["sched-permission"];
  if (profileSelect) {
    const profiles = Array.isArray(runtime.permission_profiles) ? runtime.permission_profiles : [];
    profileSelect.innerHTML = [`<option value="">（默认：变更前确认）</option>`]
      .concat(profiles.map(profile => `<option value="${escapeHtml(profile.id)}">${escapeHtml(profile.label || profile.short || profile.id)}</option>`))
      .join("");
    const profile = String(preferred?.permissionProfile || "");
    profileSelect.value = profiles.some(item => item.id === profile) ? profile : "";
  }
  const pluginSelect = elements["sched-plugins"];
  if (pluginSelect) {
    const plugins = Array.isArray(runtime.plugins) ? runtime.plugins : [];
    pluginSelect.innerHTML = plugins
      .filter(plugin => plugin?.name)
      .map(plugin => `<option value="${escapeHtml(plugin.name)}" title="${escapeHtml(plugin.description || plugin.name)}">${escapeHtml(plugin.name)}</option>`)
      .join("");
    const selected = new Set(Array.isArray(preferred?.plugins) ? preferred.plugins : []);
    for (const option of pluginSelect.options) {
      option.selected = selected.has(option.value);
    }
  }
  // 思考强度：停位与文案复用 composer 那条拉条的**同一份**清单——拉条与任务声明停的
  // 是同一组 wire 值（low/medium/high/max），界面不该有第二套词；空选项 = 不声明，
  // 后端按默认档位落默认值。
  const effortSelect = elements["sched-effort"];
  if (effortSelect) {
    effortSelect.innerHTML = [`<option value="">（默认：与默认档位一致）</option>`]
      .concat(REASONING_EFFORT_LEVELS.map(level =>
        `<option value="${escapeHtml(level)}">${escapeHtml(REASONING_EFFORT_LABELS[level] || level)}</option>`))
      .join("");
    const effort = String(preferred?.reasoningEffort || "");
    effortSelect.value = REASONING_EFFORT_LEVELS.includes(effort) ? effort : "";
  }
  // 循环次数：数字控件，空 = 不声明（后端落默认档位的那条读数）。区间（1..input_loop_limit）
  // 由后端判，前端只给最小步进，不替它猜上界。
  const loopsInput = elements["sched-loops"];
  if (loopsInput) loopsInput.value = String(preferred?.loopLimit ?? "");
}

function closeScheduledTaskDialog() {
  editingScheduledTaskID = "";
  document.querySelector(".workspace")?.classList.remove("is-task-schedule");
  elements["scheduled-editor"]?.classList.add("hidden");
  syncSessionChrome();
}

// syncScheduledTaskFields 联动字段可见性：一次性模式只要执行时间；周期模式
// 按单位给锚点（周多一个"星期几"），子日单位不给锚点。
function syncScheduledTaskFields() {
  const atMode = elements["sched-mode"].value === "at";
  const anchorUnit = SCHED_ANCHOR_UNITS.has(elements["sched-period-unit"].value);
  elements["sched-period-field"].classList.toggle("hidden", atMode);
  elements["sched-datetime-field"].classList.toggle("hidden", !atMode);
  elements["sched-enabled-field"].classList.toggle("hidden", atMode);
  elements["sched-anchor-field"].classList.toggle("hidden", atMode || !anchorUnit);
  elements["sched-anchor-now-field"].classList.toggle("hidden", atMode || !anchorUnit);
  elements["sched-start-weekday"].classList.toggle("hidden", atMode || elements["sched-period-unit"].value !== "week");
  // 两个锚点口径互斥：勾了"当前时间"就不必再填墙钟（填了也不生效，置灰更诚实）。
  const anchorNow = elements["sched-anchor-now"].checked;
  elements["sched-start-clock"].disabled = anchorNow;
  if (anchorNow) elements["sched-start-clock"].value = "";
}

// submitScheduledTask 组装任务入参并提交 Bridge：新建走 ScheduleTask，编辑走
// UpdateScheduledTask（ID 是操作键）。字段口径全在 scheduled-tasks-view.js 的
// buildScheduledTaskSpec（纯函数，node 用例钉住载荷形状——Wails 绑定层用
// encoding/json 反序列化，time.Time 字段收到空串会当场报
// "error parsing arguments: parsing time ..."，Go 侧根本进不去）。
async function submitScheduledTask() {
  const editingTaskID = editingScheduledTaskID;
  const built = buildScheduledTaskSpec({
    name: elements["sched-name"].value,
    prompt: elements["sched-prompt"].value,
    workspaceId: elements["sched-workspace"]?.value || "",
    // 编辑态把原任务的会话绑定原样带回（面板不编辑它，也不该在保存时清掉）。
    sessionId: editingTaskID ? scheduledTaskByID(editingTaskID)?.session_id || "" : "",
    // 装配：档位空 = 后端默认 full access；插件空 = 继承宿主当前激活插件。
    permissionProfile: elements["sched-permission"]?.value || "",
    plugins: [...(elements["sched-plugins"]?.selectedOptions || [])].map(option => option.value),
    // 执行参数：留空 = 不声明（后端按默认档位落默认参数）；取值合法性由后端判。
    reasoningEffort: elements["sched-effort"]?.value || "",
    loopLimit: elements["sched-loops"]?.value ?? "",
    mode: elements["sched-mode"].value,
    periodValue: elements["sched-period-value"].value,
    periodUnit: elements["sched-period-unit"].value,
    startClock: elements["sched-start-clock"].value,
    startWeekday: elements["sched-start-weekday"].value,
    anchorNow: elements["sched-anchor-now"].checked,
    runAtValue: elements["sched-datetime"].value,
    now: Date.now(),
    enabled: elements["sched-enabled"].checked
  });
  if (built.error) {
    showToast(built.error);
    return;
  }
  try {
    if (editingTaskID) {
      await invoke("UpdateScheduledTask", editingTaskID, built.spec);
    } else {
      await invoke("ScheduleTask", built.spec);
    }
    closeScheduledTaskDialog();
    await refresh({ scroll: false });
  } catch (error) {
    showToast(error);
  }
}

// scheduledTaskByID 从当前快照里按 ID 找任务（ID 是操作键；找不到返回 null）。
function scheduledTaskByID(id) {
  const runtime = (client.current() || {}).runtime || {};
  const tasks = Array.isArray(runtime.scheduled_tasks) ? runtime.scheduled_tasks : [];
  return tasks.find(task => task?.id === id) || null;
}

// openScheduledTaskEditor 打开中栏编辑视图：按 ID 取当前快照里的那条任务填表
// （取不到就按"任务已经没了"提示，不打开一个空表单）。
function openScheduledTaskEditor(id) {
  const task = scheduledTaskByID(id);
  if (!task) {
    showToast("任务不存在（可能已被取消），请刷新后重试");
    return;
  }
  openScheduledTaskDialog(task);
}

elements["new-scheduled-task"].addEventListener("click", () => openScheduledTaskDialog());
elements["scheduled-task-close"].addEventListener("click", closeScheduledTaskDialog);
elements["scheduled-task-cancel"]?.addEventListener("click", closeScheduledTaskDialog);
elements["sched-mode"].addEventListener("change", syncScheduledTaskFields);
elements["sched-period-unit"].addEventListener("change", syncScheduledTaskFields);
elements["sched-anchor-now"].addEventListener("change", syncScheduledTaskFields);
elements["sched-start-clock"].addEventListener("change", () => {
  // 填了墙钟就把"当前时间"这把勾松开——两者互斥，留着会让提交口径含糊。
  if (elements["sched-start-clock"].value) elements["sched-anchor-now"].checked = false;
  syncScheduledTaskFields();
});
elements["sched-submit"].addEventListener("click", submitScheduledTask);

// 编辑/取消按钮事件委托（任务列表渲染全量刷新，事件挂容器层；ID 是操作键）。
elements["scheduled-task-view"].addEventListener("click", async event => {
  const editButton = event.target.closest?.("[data-sched-edit]");
  if (editButton?.dataset.schedEdit) {
    openScheduledTaskEditor(editButton.dataset.schedEdit);
    return;
  }
  const button = event.target.closest?.("[data-sched-cancel]");
  if (!button?.dataset.schedCancel) return;
  if (!confirm("确认取消该定时任务？")) return;
  try {
    await invoke("CancelScheduledTask", button.dataset.schedCancel);
    await refresh({ scroll: false });
  } catch (error) {
    showToast(error);
  }
});

for (const [modalID, close] of [["runtime-modal", closeRuntime], ["command-modal", closeCommandPalette], ["new-session-modal", closeNewSessionModal], ["dot-workspace-picker-modal", closeDotWorkspacePickerModal]]) {
  elements[modalID]?.addEventListener("click", event => {
    if (event.target === elements[modalID]) close();
  });
}

// 全局 Esc 关闭命令面板（即使焦点移出弹窗内部也能一键关闭）。
document.addEventListener("keydown", event => {
  if (event.key !== "Escape") return;
  if (elements["command-modal"] && !elements["command-modal"].classList.contains("hidden")) {
    event.preventDefault();
    closeCommandPalette();
    elements.prompt?.focus();
  }
});

elements["node-detail-close"].addEventListener("click", closeNodeDetail);

// Plan 面板节点详情入口：整卡、详情按钮均可打开；运行中子代理也可查看。
document.addEventListener("click", event => {
  const node = event.target.closest?.("[data-plan-node-open]");
  if (node) openNodeDetail(node.dataset.planNodeOpen);
});

document.addEventListener("keydown", event => {
  if (event.key !== "Enter" && event.key !== " ") return;
  const node = event.target.closest?.("[data-plan-node-open]");
  if (!node) return;
  event.preventDefault();
  openNodeDetail(node.dataset.planNodeOpen);
});

// ── 会话内 HTML 渲染块的动作通道（iframe → 宿主 · postMessage）────────────
// 块被关在无 `allow-same-origin` 的沙箱 iframe 里，块内脚本够不到应用；反方向只有
// postMessage 一条路。身份**按 `event.source` 与本页既有渲染块的 contentWindow 比对**，
// 不按 origin：opaque origin 恒为 `"null"`，按它判等于不判（判据与白名单在
// embed-bridge.js，这里只做接线与落点）。
const embedActionGate = createEmbedActionGate();

function embedFrameFor(source) {
  if (!source) return null;
  for (const frame of document.querySelectorAll("iframe.html-embed-frame")) {
    if (frame.contentWindow === source) return frame;
  }
  return null;
}

window.addEventListener("message", event => {
  const frame = embedFrameFor(event.source);
  // 来源不是本页的渲染块（别的窗口、扩展、父页面）：静默忽略。块内本来就没有回执
  // 通道，报错刷屏只会把"没收到"误读成故障。
  if (!frame) return;
  const decision = resolveEmbedAction({
    data: event.data,
    interactive: frame.closest(".html-embed")?.dataset.embedInteractive === "1",
    allow: seed => embedActionGate.allow(seed)
  });
  if (!decision.ok) return;
  void applyEmbedAction(decision, frame);
});

// applyEmbedAction 把一次通过判据的动作落到宿主动作上。落点只有四个，且都复用既有
// 通道：复制同对话区的复制、发消息**就是** composer 的提交链（`submitComposerInput`，
// 与回车同一个函数入口），所以队列、在途锁、乐观行、草稿处理与 sigil 路由和用户自己
// 按 Enter 完全一致。
// `frame` 是动作来源的渲染块 iframe；内置浏览器页（web:*）没有源码折叠块，传 null，
// 除 open-source 外落点都不依赖它。
async function applyEmbedAction(decision, frame) {
  if (decision.action === "copy-text") {
    try {
      await navigator.clipboard.writeText(decision.payload.text);
      showToast("已复制图形视图的文本");
    } catch (error) { showToast(error); }
    return;
  }
  if (decision.action === "open-source") {
    // 网页页没有源码可展开：无 frame 时该动作静默返回，不报错、不造第二套 UI。
    if (!frame) return;
    const source = frame.closest(".html-embed")?.querySelector("details.html-embed-source");
    if (source) source.open = !source.open;
    return;
  }
  if (decision.action === "fill-composer") {
    // 追加而不是覆盖：用户手边的半句草稿不是这一块可以拿去的东西（同召回排队
    // 消息的语义）。块的动作只负责把话放进去，发不发由用户按 Enter 决定。
    const existing = elements.prompt.value;
    elements.prompt.value = existing.trim() ? `${existing.trimEnd()}\n${decision.payload.text}` : decision.payload.text;
    markComposerEdited();
    resizePrompt();
    elements.prompt.focus();
    showToast("图形视图已写入输入框（未发送）");
    return;
  }
  if (decision.action === "ask-agent") {
    // 与输入框回车同一条提交链（submitComposerInput）：会话归属、运行中进编辑队列、
    // 在途锁、乐观行与回执对账、sigil 路由全部一致。不动输入框：这是来源自己那条
    // 请求，不该覆盖或清掉用户手边的草稿（输入框书架只在 composer 的 submit 接线里）。
    const accepted = await submitComposerInput({
      text: decision.payload.text,
      imageRefs: [],
      documentRefs: []
    });
    if (accepted) showToast("图形视图已向本会话发送一条请求");
  }
}

document.addEventListener("keydown", event => {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k") {
    event.preventDefault();
    // v30 M4/D13/S20：双形态分家——dots 页是 IM 快速跳转（落 Dot 面板），
    // 工程页才是命令面板。
    if (routeShortcut(event, currentWorkspaceMode())?.action === KEYMAP_ACTIONS.chatJump) {
      openChatJump();
      return;
    }
    openCommandPalette("/");
  }
  if (event.key === "Escape") {
    if (event.defaultPrevented) return;
    // 保存选择弹窗优先：Esc = 取消这次决定（不动作、不丢内容），不顺势往下关抽屉。
    if (pendingSaveChoice) {
      resolveSaveChoice("cancel");
      return;
    }
    if (!elements["account-add-modal"]?.classList.contains("hidden")) {
      closeAccountAdd();
      return;
    }
    // 设置页是页面不是弹窗：Esc 只清掉搜索，不关页（关闭走页签 × / 页面按钮）。
    if (rightPages.isOpen("settings") && settingsViewController?.getState?.().isSearching) {
      settingsViewController.clearSearch();
      return;
    }
    closeRuntime();
    closeCommandPalette();
    closeScheduledTaskDialog();
    closeNewSessionModal();
    closeDotWorkspacePickerModal();
    closeFilePreview();
  }
});
elements["account-add-modal"]?.addEventListener("click", event => {
  if (event.target === elements["account-add-modal"]) closeAccountAdd();
});

// 权限 v2 S4b：S3c 退场的权限向量芯片 / 角色权限面板不再回来；同一位置现在由
// renderPermissionControls 画四模式单选 + 「允许操作电脑」开关（见 renderRuntime）。

// ── 左右栏宽度拖拽 ─────────────────────────────────────────
// ── 左右栏收起（用户需要让会话区占满屏） ────────────────────────────────────
// 状态只写 <html> 的 data-* 与 localStorage：CSS 负责布局，JS 不碰宽度变量，
// 因此和解拖拽调宽（--left-w/--right-w）互不覆盖——收起时记住的原宽度仍在，
// 展开即回到原样。
const LEFT_COLLAPSED_KEY = "seelex.left-panel-collapsed";
const RIGHT_COLLAPSED_KEY = "seelex.right-panel-collapsed";

function applyPanelCollapsed() {
  const root = document.documentElement;
  const left = storageGet(LEFT_COLLAPSED_KEY) === "1";
  root.dataset.leftCollapsed = left ? "true" : "false";
  elements["toggle-left-panel"]?.setAttribute("aria-pressed", left ? "true" : "false");
  const savedMode = storageGet(RIGHT_MODE_KEY);
  const initialRightMode = RIGHT_MODES.includes(savedMode)
    ? savedMode
    : (storageGet(RIGHT_COLLAPSED_KEY) === "1" ? "capsule" : "island");
  setRightMode(initialRightMode, false);
}

function togglePanel(side) {
  if (side === "left") {
    const current = storageGet(LEFT_COLLAPSED_KEY) === "1";
    storageSet(LEFT_COLLAPSED_KEY, current ? "0" : "1");
    applyPanelCollapsed();
    if (current) {
      animateReveal(document.querySelector(".left-panel"), [
        { opacity: 0, transform: "translateX(-6px)" },
        { opacity: 1, transform: "translateX(0)" }
      ]);
    }
    return;
  }
  const currentMode = document.documentElement.dataset.rightMode || "island";
  if (currentMode === "docked") setRightMode("capsule");
  else setRightMode("docked");
}

elements["toggle-left-panel"]?.addEventListener("click", () => togglePanel("left"));
document.addEventListener("keydown", event => {
  if (!(event.ctrlKey || event.metaKey) || event.altKey) return;
  const key = event.key.toLowerCase();
  if (key === "b" && !event.shiftKey) { event.preventDefault(); togglePanel("left"); }
  if (key === "j" && !event.shiftKey) { event.preventDefault(); togglePanel("right"); }
  if (key === "f" && event.shiftKey) { event.preventDefault(); toggleMaxPane(); }
});
applyPanelCollapsed();

const LEFT_WIDTH_KEY = "seelex.left-panel-width";
const RIGHT_WIDTH_KEY = "seelex.right-panel-width";
// 侧栏无上限拉伸：下界保留可用最小宽，上界按视口动态计算（sidePaneMaxWidth）
// ——窗口越大能拉开越宽，不再有固定 420/480 的硬顶。
const LEFT_WIDTH_MIN = 200;
const RIGHT_WIDTH_MIN = 220;
const PREVIEW_WIDTH_KEY = "seelex.preview-pane-width";
const PREVIEW_MIN_WIDTH = 200;

function storageGet(key) {
  try { return window.localStorage.getItem(key); } catch { return null; }
}
function storageSet(key, value) {
  try { window.localStorage.setItem(key, value); } catch { /* 无存储环境忽略 */ }
}
// storageRemove 用于一次性迁移后清理旧键（旧值不该留在存储里当第二种事实）。
function storageRemove(key) {
  try { window.localStorage.removeItem(key); } catch { /* 无存储环境忽略 */ }
}
function clampPanelWidth(value, min, max) {
  return Math.min(max, Math.max(min, Math.round(value)));
}
// ── 两栏宽度预算 ──────────────────────────────────────────────────────────
// .app-shell 的列是 `nav + 任务列表 + minmax(0,1fr) + 右栏`：任务列表与右栏
// 宽度之和 + 一级导航 + 主视图必须 ≤ 视口，否则网格整体溢出容器，最右那一栏
// （右栏）被挤出视口——现场（2026-10-01）「调整边框大小时右栏消失」就是这么来的：
// 旧口径只按 `viewport-280` **逐栏**钳制，两栏之和可以远超视口，而左栏锚在视口
// 左边、看起来没事。用户口径：右栏要「跟左栏一样保持大小，最好保持比例」。
const MAIN_VIEW_MIN = 280; // 中间主视图至少保留的宽度
const PANEL_DIVIDERS = 0; // 分隔条覆盖在边界上，不占列宽
const PANEL_WIDTH_FLOOR = 200; // 单栏下限（预算极小时的最后兜底）

function viewportWidth() {
  return window.innerWidth || 1280;
}
function navPanelWidth() {
  const value = parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--nav-w"));
  if (Number.isFinite(value) && value > 0) return value;
  return 52;
}
// sidePaneWidthBudget 两栏**共用**的可用宽度预算。
function sidePaneWidthBudget() {
  return Math.max(0, viewportWidth() - navPanelWidth() - MAIN_VIEW_MIN - PANEL_DIVIDERS);
}
// sidePaneMaxWidth 单栏宽度上限。拖拽时传入另一栏当前宽度：一栏拉宽不该把另一栏
// 挤出视口（旧口径只留 320 的绝对下限，等同于放任溢出）。
function sidePaneMaxWidth(otherWidth = 0) {
  const budget = sidePaneWidthBudget() - Math.max(0, Number(otherWidth) || 0);
  return Math.max(PANEL_WIDTH_FLOOR, budget);
}
// applyPanelWidths 把两栏宽度落到 CSS 变量：先各自钳制，两栏之和超预算时**按
// 比例收敛**（用户口径「最好保持比例」）。写回的是 CSS 变量而不是 localStorage
// ——收起再展开、或窗口重新变大，用户原来拖出来的宽度仍原样恢复（与
// previewPaneWidth 同一条口径：存的是用户意图，钳制只影响当前这一次渲染）。
function applyPanelWidths() {
  const budget = sidePaneWidthBudget();
  const cap = Math.max(PANEL_WIDTH_FLOOR, budget);
  let left = clampPanelWidth(Number(storageGet(LEFT_WIDTH_KEY)) || 268, LEFT_WIDTH_MIN, cap);
  let right = clampPanelWidth(Number(storageGet(RIGHT_WIDTH_KEY)) || 300, RIGHT_WIDTH_MIN, cap);
  if (budget > 0 && left + right > budget) {
    const scale = budget / (left + right);
    left = Math.max(LEFT_WIDTH_MIN, Math.round(left * scale));
    right = Math.max(RIGHT_WIDTH_MIN, Math.round(right * scale));
  }
  // 收敛到两栏下限后仍装不下（预算小于两栏下限之和）：把余量差让给右栏，宁可
  // 它窄到下界也不让它整条被顶出视口。主视图由 minmax(0,1fr) 自行收窄。
  if (budget > 0 && left + right > budget) {
    right = Math.max(RIGHT_WIDTH_MIN, budget - left);
  }
  document.documentElement.style.setProperty("--left-w", `${left}px`);
  document.documentElement.style.setProperty("--right-w", `${right}px`);
}
// ── 拖拽尺寸读条（拟物标尺）────────────────────────────────────────────
// 拖动分区/终端时，在指针旁贴一枚小药丸显示当前像素尺寸；实现与终端面板
// 共用一份（见 resize-pill.js），不在这里再造一套 DOM 与计时器。
function setupPanelDividers() {
  applyPanelWidths();
  const shell = document.querySelector(".app-shell");
  const leftDivider = document.getElementById("left-divider");
  const rightDivider = document.getElementById("right-divider");
  if (!shell || !leftDivider || !rightDivider) return;

  // setWidth：把拖出来的宽度落到 CSS 变量并落盘。otherWidth 是**另一栏**当前
  // 宽度——上限从两栏共用预算里再扣掉它，一栏拉宽因此不会把另一栏挤出视口。
  function setWidth(variable, key, min, width, otherWidth = 0) {
    const clamped = clampPanelWidth(width, min, sidePaneMaxWidth(otherWidth));
    document.documentElement.style.setProperty(variable, `${clamped}px`);
    storageSet(key, String(clamped));
    return clamped;
  }
  // currentPanelWidth 读当前 CSS 变量里的栏宽（拖拽钳制时要扣掉的那一栏）。
  function currentPanelWidth(variable, fallback) {
    const raw = parseFloat(document.documentElement.style.getPropertyValue(variable));
    return Number.isFinite(raw) && raw > 0 ? raw : fallback;
  }
  // beginDrag：统一拖拽骨架——挂 is-dragging（分隔条点亮）+ body 上的
  // is-resizing-col（全局禁选/统一光标），onMove 返回新宽度用于读条。
  function beginDrag(divider, onMove) {
    return event => {
      if (event.button !== 0) return;
      event.preventDefault();
      divider.classList.add("is-dragging");
      document.body.classList.add("is-resizing-col");
      document.body.style.cursor = "col-resize";
      document.body.style.userSelect = "none";
      const move = moveEvent => {
        const width = onMove(moveEvent);
        if (Number.isFinite(width)) showResizePill(`${width} px`, moveEvent.clientX, moveEvent.clientY);
      };
      const up = () => {
        divider.classList.remove("is-dragging");
        document.body.classList.remove("is-resizing-col");
        document.body.style.cursor = "";
        document.body.style.userSelect = "";
        hideResizePill();
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
      };
      window.addEventListener("pointermove", move);
      window.addEventListener("pointerup", up);
    };
  }
  leftDivider.addEventListener("pointerdown", beginDrag(leftDivider, event => {
    return setWidth("--left-w", LEFT_WIDTH_KEY, LEFT_WIDTH_MIN, event.clientX - shell.getBoundingClientRect().left - navPanelWidth(), currentPanelWidth("--right-w", 300));
  }));
  rightDivider.addEventListener("pointerdown", beginDrag(rightDivider, event => {
    return setWidth("--right-w", RIGHT_WIDTH_KEY, RIGHT_WIDTH_MIN, shell.getBoundingClientRect().right - event.clientX, currentPanelWidth("--left-w", 268));
  }));
  // 双击分隔条 = 复位到默认宽度（左 268 / 右 300），拖歪了不用来回找。
  leftDivider.addEventListener("dblclick", () => setWidth("--left-w", LEFT_WIDTH_KEY, LEFT_WIDTH_MIN, 268, currentPanelWidth("--right-w", 300)));
  rightDivider.addEventListener("dblclick", () => setWidth("--right-w", RIGHT_WIDTH_KEY, RIGHT_WIDTH_MIN, 300, currentPanelWidth("--left-w", 268)));

  function keyboardAdjust(divider, isRight) {
    divider.addEventListener("keydown", event => {
      if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
      event.preventDefault();
      const step = event.key === "ArrowLeft" ? -16 : 16;
      let width;
      if (isRight) {
        const current = parseFloat(document.documentElement.style.getPropertyValue("--right-w")) || 300;
        width = setWidth("--right-w", RIGHT_WIDTH_KEY, RIGHT_WIDTH_MIN, current - step, currentPanelWidth("--left-w", 268));
      } else {
        const current = parseFloat(document.documentElement.style.getPropertyValue("--left-w")) || 268;
        width = setWidth("--left-w", LEFT_WIDTH_KEY, LEFT_WIDTH_MIN, current + step, currentPanelWidth("--right-w", 300));
      }
      const rect = divider.getBoundingClientRect();
      flashResizePill(`${width} px`, rect.left + rect.width / 2, rect.top + rect.height / 2);
    });
  }
  keyboardAdjust(leftDivider, false);
  keyboardAdjust(rightDivider, true);
}
setupPanelDividers();

// ── 滚动/滑动的拟物手感 ────────────────────────────────────
// 三件事，各只写一份、都挂在同一个根容器上（委托，不逐元素绑）：
//  1) 纵向滚动边缘阴影：容器滚到中间时，上/下沿浮出内阴影（"还有内容"），
//     到边即隐——滚动位置自己说话，不用工具栏提示；
//  2) 纵向滚轮 → 横向滚动：`.scroll-edges-x` 的横条（页签栏 / 工作表格 sheet
//     栏）在鼠标滚轮下也能左右翻；到边放行给外层容器继续纵滚；
//  3) 按住拖动 → 横向拨动：把横条当成一根可拨的滚轴（拖动过阈值才算，
//     随后的那次 click 被吞掉，不会误切页签）。
// 判据/几何都在 motion.js（纯函数、node --test 覆盖），这里只负责挂根监听
// 与命中哪些容器。
const SCROLL_SHADOW_TARGETS = [
  ".work-table-scroll",
  ".scheduled-editor-body",
  ".session-group-body",
  "#plugin-list",
  "#scheduled-task-view",
  "#git-log-view"
].join(", ");

function scrollAffordanceRoot() {
  return document.querySelector(".app-shell") || document.body || document.documentElement;
}

// refreshScrollShadows 给当前所有限高滚动块补一次边缘阴影状态：整份快照重绘
// 后、以及弹窗打开后（容器刚从 display:none 变成可见，几何才可测）调用。
function refreshScrollShadows() {
  return syncAllScrollShadows(document, SCROLL_SHADOW_TARGETS);
}

function setupScrollAffordances() {
  // 边缘阴影是静态提示（不是动画）：任何偏好下都挂——长度/位置自己说话。
  bindScrollShadows(document, SCROLL_SHADOW_TARGETS);
  refreshScrollShadows();
  const root = scrollAffordanceRoot();
  if (!root) return;
  // 滚轮翻译与按住拖动是"手势替代"：减少动效偏好下不接管，交还原生滚动。
  if (prefersReducedMotion()) return;
  bindHorizontalWheelDelegate(root);
  bindHorizontalDragDelegate(root);
}
setupScrollAffordances();

// ── 「资源管理器」文件预览抽屉（代码子页左分栏）──────────────
// 预览抽屉是代码子页内部结构：left 内容详情 / divider / right（工作树+提交记录）。
// 抽屉宽度以 CSS 变量 + localStorage 记忆（默认 380px，无上限：拖分隔条可把
// 任一侧拉到几乎占满子页）。内容详情是「多文件详情」容器：每个文件一枚上标
// chip + 一个独立面板；chip 全部关闭（容器为空）时容器生命周期结束，抽屉自动
// 收起、子页恢复原来大小。另可一键「隐藏工作树与提交记录」，让内容详情独占
// 整个子页（`.is-panes-hidden`，见 styles.css「子页3」）。布局两态由
// `.code-split` 上的 `.is-preview-open` 切换，抽屉内容不因收起而销毁。
const FILE_PREVIEW_PANES_KEY = "seelex.preview-panes-hidden";

// previewMaxWidth 预览列上限：子页可视宽减去分隔条（只留 6px），因此内容详情
// 可以拉伸到几乎占满子页（「没有限制的拉伸」），不预设固定上限。
function previewMaxWidth() {
  const split = elements["code-split"];
  const width = split?.getBoundingClientRect?.().width || 0;
  return Math.max(PREVIEW_MIN_WIDTH, Math.round(width - 6));
}

// syncPreviewLayout 同步代码子页布局：展开=多列（preview/divider/panes），
// 收起=单列（panes 占满，防止预览抽屉收起后内容被裁成空白）；展开且勾选
// 「隐藏工作树/提交记录」时 = 仅 preview；详情被「收起让出内容页」时 =
// 28px 竖轨 + panes（详情内容不销毁，点竖轨即还原）。
function syncPreviewLayout() {
  const split = elements["code-split"];
  if (!split) return;
  const collapsed = previewPaneOpen && previewCollapsed;
  split.classList.toggle("is-preview-open", previewPaneOpen);
  split.classList.toggle("is-preview-collapsed", collapsed);
  split.classList.toggle("is-panes-hidden", previewPaneOpen && previewPanesHidden && !collapsed);
  syncPanesHiddenButton();
  syncPreviewCollapseButton();
}

// syncPreviewCollapseButton 维护「收起详情，让出内容页」按钮的开关态与文案。
function syncPreviewCollapseButton() {
  const button = elements["file-preview-collapse"];
  if (!button) return;
  const collapsed = previewPaneOpen && previewCollapsed;
  const label = collapsed ? "展开文件详情" : "收起详情，让出内容页";
  button.setAttribute("aria-pressed", collapsed ? "true" : "false");
  button.setAttribute("title", label);
  button.setAttribute("aria-label", label);
  button.classList.toggle("is-on", collapsed);
}

// togglePreviewCollapsed 只在详情抽屉展开时有意义：把详情收成一条竖轨，让
// 工作树 / 提交记录独占子页（「躲开内容页」）；再次点击（或点竖轨）还原。
// 这个收起态刻意**不落盘**：它只在"当前抽屉里正开着文件详情"的语境下成立
// （打开新文件会解除它），记忆一个瞬时姿态只会让下次打开文件时莫名什么都不出。
function togglePreviewCollapsed() {
  if (!previewPaneOpen) return;
  previewCollapsed = !previewCollapsed;
  // 详情收起时「隐藏工作树/提交记录」没有意义（内容页正是被让出的那一侧），
  // 一并复位，避免还原后出现两侧都隐蔽的空子页。
  if (previewCollapsed) previewPanesHidden = false;
  storageSet(FILE_PREVIEW_PANES_KEY, previewPanesHidden ? "1" : "0");
  syncPreviewLayout();
}

// syncPanesHiddenButton 维护「隐藏工作树/提交记录」按钮的开关态与文案。
function syncPanesHiddenButton() {
  const button = elements["file-preview-hide-panes"];
  if (!button) return;
  const hidden = previewPaneOpen && previewPanesHidden && !previewCollapsed;
  const label = hidden ? "显示工作树与提交记录" : "隐藏工作树与提交记录";
  button.setAttribute("aria-pressed", hidden ? "true" : "false");
  button.setAttribute("title", label);
  button.setAttribute("aria-label", label);
  button.classList.toggle("is-on", hidden);
}

// togglePanesHidden 只在内容详情展开（且未被收起成竖轨）时有意义：隐蔽右栏
// （工作树 + 提交记录），让内容详情独占整个子页；再次点击恢复。
function togglePanesHidden() {
  if (!previewPaneOpen || previewCollapsed) return;
  previewPanesHidden = !previewPanesHidden;
  storageSet(FILE_PREVIEW_PANES_KEY, previewPanesHidden ? "1" : "0");
  syncPreviewLayout();
}

// applyReviewRequest 消费快照里的 review_request（J-2 契约见 dto.ReviewRequest /
// review-request.js）：agent 请求「在侧边资源管理器打开这些待审阅文件」→ 展开内容详情
// 抽屉 → 逐个开 chip（**只有第一枚成为当前显示的详情**，其余只出 chip）。
//
// 抢视线取舍（§7.2，本轮保守默认）——**不强制切换用户当前正在看的页面 / 文件**：
//   1) 不调 showRightPage("files")：用户停在别的页面时，chip 与详情就绪但界面**不跳页**；
//   2) 抽屉里已有正在看的文件就保留它（不把视线拽到请求的第一份）；只有抽屉为空
//      （用户没在看任何详情）时才让第一枚成为当前显示；
//   3) 用户正在编辑（预览编辑器开着）时**整轮不抢**：不展开、不切文件，等下一次快照
//      再补放（decideReviewApply 不推进已应用水位，所以不会漏）。
// 这与契约一致：请求是**人可忽略、可撤销**的详情抽屉请求，不是模态框、不是置顶窗。
// 返回值是取舍原因（absent/replay/editing/new），便于诊断与测试。
function applyReviewRequest(snapshot) {
  const decision = decideReviewApply(snapshot, {
    appliedKey: reviewAppliedKey,
    editing: filePreviewController.editing()
  });
  if (!decision.apply) return decision.reason;
  reviewAppliedKey = decision.key;
  openReviewRequest(decision.request);
  return decision.reason;
}

// openReviewRequest 执行一次「打开这些待审阅文件」：展开内容详情抽屉，逐个开 chip。
// 与 openFilePreview 共用同一套抽屉展开逻辑，但**刻意不切子页、不播抽出示意动效**——
// 打开抽屉是"就绪"，不是"把用户的视线拉过来"（§7.2）。
function openReviewRequest(request) {
  previewRoot = client.current()?.current_workspace?.root_path || previewRoot;
  previewPaneOpen = true;
  previewCollapsed = false; // 展开 = 解除"收起让出内容页"
  const pane = elements["file-preview-pane"];
  if (pane) {
    pane.classList.remove("is-closed");
    document.documentElement.style.setProperty("--preview-w", previewPaneWidth());
  }
  syncPreviewLayout();
  filePreviewController.openDeferred(reviewRequestEntries(request), {
    activePath: filePreviewController.active()
  });
}

function openFilePreview(entry) {
  if (!entry || !entry.path) return;
  // 详情位属于「资源」页：先让页面就位。既有 #code-split 节点随页面移动，抽屉
  // 状态必须落在一个可见容器里（chat 点文件、审批/审阅入口都走这一条）。
  setRightMode("docked");
  showRightPage("files");
  const snapshot = client.current();
  previewRoot = snapshot?.current_workspace?.root_path || previewRoot;
  previewPaneOpen = true; // open must flip the state flag, otherwise closeFilePreview guard always returns and the X button never closes
  // 打开文件 = 要看详情：把「收起让出内容页」解除（否则点了文件树却什么都不显示）。
  previewCollapsed = false;
  const pane = elements["file-preview-pane"];
  if (pane) {
    // 抽屉从"收起"到"展开"的这一次：播一遍"把文件从文件夹里抽出来摊开"的动效
    // （打开已有抽屉里的另一个文件不重播，避免切换文件时反复抽动）。
    const wasClosed = pane.classList.contains("is-closed");
    pane.classList.remove("is-closed");
    document.documentElement.style.setProperty("--preview-w", previewPaneWidth());
    syncPreviewLayout();
    if (wasClosed && !prefersReducedMotion()) {
      pane._springAnimation?.cancel?.();
      pane._springAnimation = animateSpring(pane, "enter", [
        { opacity: 0, transform: "translateX(-8px) scale(.99)" },
        { opacity: 1, transform: "translateX(0) scale(1)" }
      ]);
      pane._springAnimation?.finished?.then(() => {
        pane._springAnimation?.cancel?.();
        pane._springAnimation = null;
      }).catch(() => {});
    }
  }
  filePreviewController.open(entry);
}

// 资源页文件导航 → 既有文件详情抽屉的**唯一**通道：页面只分发事件（不读取、
// 不渲染、不保存），这里转调同一个 openFilePreview。事件名来自 page-files.js，
// 两处没有第二份字符串判据。
document.addEventListener(OPEN_FILE_PREVIEW_EVENT, event => {
  const detail = event?.detail;
  if (!detail || !detail.path) return;
  openFilePreview({ path: String(detail.path), name: String(detail.name || detail.path) });
});

async function closeFilePreview() {
  const pane = elements["file-preview-pane"];
  if (!previewPaneOpen && (!pane || pane.classList.contains("is-closed"))) return;
  // 关之前先过未保存守卫：还有编辑没落盘时弹窗问保存/不保存/取消；用户取消
  // （或保存失败）就原样留着抽屉，不静默丢内容。
  if (!(await filePreviewController.requestCloseAll())) return;
  previewPaneOpen = false;
  // 容器生命周期结束（主动收起 / 最后一个 chip 关闭）→ 恢复原来大小：
  // 工作树与提交记录重新占满子页。
  previewPanesHidden = false;
  previewCollapsed = false;
  storageSet(FILE_PREVIEW_PANES_KEY, "0");
  if (pane) pane.classList.add("is-closed");
  syncPreviewLayout();
  filePreviewController.clear();
}

// ── 文件详情的「保存选择」弹窗 ──────────────────────────────
// 「编辑参考 VS Code」的另一半：只有 Ctrl+S 才落盘，因此**退出编辑 / 关闭 chip /
// 收起抽屉**这三条路上若还有未保存内容，必须先问一次——保存 / 不保存 / 取消。
// 三个选项都是显式选择：没有默认动作，直接丢掉用户刚写的字是最不可接受的失败面。
// 返回 "save" | "discard" | "cancel"（未决弹窗只允许一枚：再次调用把上一枚按取消收口）。
let pendingSaveChoice = null;

function confirmPreviewSave({ paths = [] } = {}) {
  const list = Array.isArray(paths) ? paths.filter(Boolean) : [];
  if (!list.length) return Promise.resolve("discard");
  elements["file-save-message"].textContent = list.length === 1
    ? `${list[0]} 有未保存的修改。`
    : `${list.length} 个文件有未保存的修改：${list.join("、")}`;
  // 上一枚仍未决：按"取消"收口（绝不让两枚弹窗叠着，也绝不替用户选"不保存"）。
  if (pendingSaveChoice) pendingSaveChoice("cancel");
  setModal("file-save-modal", true);
  return new Promise(resolve => {
    pendingSaveChoice = choice => {
      pendingSaveChoice = null;
      setModal("file-save-modal", false);
      resolve(choice);
    };
  });
}

function resolveSaveChoice(choice) {
  const resolve = pendingSaveChoice;
  pendingSaveChoice = null;
  setModal("file-save-modal", false);
  if (resolve) resolve(choice);
}

elements["file-save-keep"].addEventListener("click", () => resolveSaveChoice("save"));
elements["file-save-discard"].addEventListener("click", () => resolveSaveChoice("discard"));
elements["file-save-cancel"].addEventListener("click", () => resolveSaveChoice("cancel"));
elements["file-save-modal"].addEventListener("click", event => {
  // 点遮罩 = 放弃这次决定（不动作，不丢内容）。
  if (event.target === elements["file-save-modal"]) resolveSaveChoice("cancel");
});

// previewPaneWidth 预览列宽度：只保留下界，**不设固定上限**——容器封顶交给
// CSS 的 min(var(--preview-w), calc(100% - 6px))。因此窗口/子页变窄时不会把已存
// 宽度改小（拉大后原样记住），拖拽时的即时钳制才用 previewMaxWidth()。
function previewPaneWidth() {
  const stored = Number(storageGet(PREVIEW_WIDTH_KEY));
  const width = Number.isFinite(stored) && stored > 0 ? Math.max(PREVIEW_MIN_WIDTH, Math.round(stored)) : 380;
  return `${width}px`;
}

function setupFilePreviewResize() {
  applyPreviewWidth();
  const divider = elements["file-preview-divider"];
  if (!divider) return;
  const pane = elements["file-preview-pane"];
  const split = elements["code-split"];
  if (!pane || !split) return;

  divider.addEventListener("pointerdown", event => {
    if (event.button !== 0) return;
    event.preventDefault();
    divider.classList.add("is-dragging");
    document.body.classList.add("is-resizing-col");
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
    const move = moveEvent => {
      const rect = split.getBoundingClientRect();
      // 无上限：只受容器宽封顶（留 6px 给分隔条），内容详情与工作树谁宽谁窄
      // 完全由拖动决定。
      const width = clampPanelWidth(moveEvent.clientX - rect.left, PREVIEW_MIN_WIDTH, Math.max(PREVIEW_MIN_WIDTH, rect.width - 6));
      document.documentElement.style.setProperty("--preview-w", `${width}px`);
      showResizePill(`${width} px`, moveEvent.clientX, moveEvent.clientY);
    };
    const up = () => {
      divider.classList.remove("is-dragging");
      document.body.classList.remove("is-resizing-col");
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
      hideResizePill();
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      storageSet(PREVIEW_WIDTH_KEY, String(parseFloat(document.documentElement.style.getPropertyValue("--preview-w")) || 380));
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
  });
  divider.addEventListener("keydown", event => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    event.preventDefault();
    const current = parseFloat(document.documentElement.style.getPropertyValue("--preview-w")) || 380;
    const step = event.key === "ArrowLeft" ? -24 : 24;
    const width = clampPanelWidth(current + step, PREVIEW_MIN_WIDTH, previewMaxWidth());
    document.documentElement.style.setProperty("--preview-w", `${width}px`);
    storageSet(PREVIEW_WIDTH_KEY, String(width));
    const rect = divider.getBoundingClientRect();
    flashResizePill(`${width} px`, rect.left + rect.width / 2, rect.top + rect.height / 2);
  });
}

function applyPreviewWidth() {
  document.documentElement.style.setProperty("--preview-w", previewPaneWidth());
}

// 初始化：内容详情容器默认空 → 抽屉收起（生命周期以「有文件详情」为前提，
// 因此不记忆展开态，只记忆宽度与「隐藏工作树/提交记录」偏好）。
(function initFilePreviewPane() {
  applyPreviewWidth();
  previewPanesHidden = storageGet(FILE_PREVIEW_PANES_KEY) === "1";
  previewCollapsed = false;
  previewPaneOpen = false;
  elements["file-preview-pane"]?.classList.add("is-closed");
  syncPreviewLayout();
})();
setupFilePreviewResize();

// ── 右栏终端（VS Code 式第七个内置页）────────────────────────
// 后端权威在 gui/terminal（PTY 会话管理：多开、读写、resize、退出码），前端
// 只画布局：终端当前标签与收起态是本页状态（localStorage 记忆），
// 会话与输出全部来自 Bridge 与 seelex:terminal 事件。快捷键与 VS Code 对齐：
// Ctrl+` 切换右栏终端页，Ctrl+Shift+` 新建终端。
const terminalPanel = createTerminalPanel({
  host: elements["terminal-panel"],
  body: elements["terminal-body"],
  tabsHost: elements["terminal-tabs"],
  collapseButton: elements["terminal-collapse"],
  newButton: elements["terminal-new"],
  closeButton: elements["terminal-close"],
  hideButton: elements["terminal-hide"],
  toggleButton: elements["terminal-button"],
  dockControlled: true,
  // 页面语义：reveal / dismiss / isActive 都问页面注册表，终端不再有自己的停靠面。
  reveal: () => showRightPage("terminal"),
  dismiss: () => showRightPage("status"),
  isActive: () => rightPages.activeId() === "terminal",
  invoke,
  onError: showToast
});

// 终端回滚行数（设置面板 → 终端）：启动时把当前值填进下拉框，change 时落盘并立刻
// 作用到已打开的标签。放在面板构造之后——这里要用到 terminalPanel（避免 TDZ）。
function syncTerminalScrollbackSelect() {
  const select = elements["terminal-scrollback"];
  if (!select) return;
  const current = String(terminalPanel.scrollback());
  if (!select.querySelector(`option[value="${current}"]`)) {
    // 落盘值不在预置选项里（手改过 localStorage）：补一条，别让下拉框显示成别的值。
    const option = document.createElement("option");
    option.value = current;
    option.textContent = `${current} 行`;
    select.appendChild(option);
  }
  select.value = current;
}

elements["terminal-scrollback"]?.addEventListener("change", event => {
  terminalPanel.setScrollback(event.target.value);
  syncTerminalScrollbackSelect();
});

syncTerminalScrollbackSelect();

// ── 会话驻留窗口（设置面板 → 会话驻留）─────────────────────────────
// 权威在**后端进程级** limits（seelexctx 的 session_release_window）：设置弹窗是
// "打开时读一次"的面（invoke("SessionReleaseWindow")），提交走
// invoke("SetSessionReleaseWindow", n) 并**采纳后端返回的生效值**——与 composer 两条
// 拉条同一口径（后端可能拒绝或归一化，界面显示的必须是真正生效的那个）。
//
// 为什么不像拉条那样从快照读数：窗口是进程级设置，而快照的 runtime 是**按会话**组
// 装的投影，把它塞进去会让"切会话时它跟着动"变成一个假事实（见 model.SessionRuntime
// 的字段归属）。同一姿势：进程级设置都在弹窗打开时拉一次、不进快照。
//
// releaseWindowCommitted 是"最后一份权威读数"：提交失败时把控件回滚到它（后端在写盘
// 失败时**整步不改内存**，所以回滚是诚实的——不会回滚一个其实已经生效的值）。
let releaseWindowCommitted = null;

function renderReleaseWindowOptions() {
  const select = elements["release-window"];
  if (!select) return;
  select.innerHTML = releaseWindowOptions()
    .map(option => `<option value="${option.value}">${escapeHtml(option.label)}</option>`)
    .join("");
}

function setReleaseWindowStatus(text) {
  const status = elements["release-window-status"];
  if (status) status.textContent = text || "";
}

// syncReleaseWindowSelect 把控件对齐到一份权威值。null（没有可用读数）时保持原样并
// 说明原因，而不是把它兜成一个"看起来像默认"的值。
function syncReleaseWindowSelect(value) {
  const select = elements["release-window"];
  const normalized = normalizeReleaseWindow(value);
  if (!select) return;
  if (normalized === null) {
    setReleaseWindowStatus("读不到当前窗口（桥未就绪）；取值见 config/seelex.yaml 的 limits.session_release_window");
    return;
  }
  releaseWindowCommitted = normalized;
  select.value = String(normalized);
  setReleaseWindowStatus("");
}

// syncReleaseWindowReading 读一次后端权威（弹窗打开时调）。
// ── 工具记录开关（设置弹窗里那一格）────────────────────────
//
// 口径：它是**进程级设置**（落数据根 runtime-limits.json），开关的权威值在后端——
// 打开设置弹窗时读一次（`ToolRecordBoard().enabled`），拨动时走
// `SetToolRecordEnabled`（后端先落盘再改内存，失败整步不改），再把生效值写回控件。
// 关掉**不删**已记的读数：那是已经发生的事实，看板仍会显示它。
function setToolRecordSettingStatus(text) {
  const status = elements["tool-record-setting-status"];
  if (status) status.textContent = text || "";
}

function applyToolRecordSetting(enabled) {
  const checkbox = elements["tool-record-enabled-setting"];
  if (checkbox) checkbox.checked = Boolean(enabled);
}

async function syncToolRecordSetting() {
  try {
    const board = await invoke("ToolRecordBoard");
    applyToolRecordSetting(Boolean(board?.enabled));
    setToolRecordSettingStatus(
      Number(board?.total || 0) > 0 ? `已记录 ${board.total} 次调用（成功 ${board.success} / 失败 ${board.failure}）` : "",
    );
  } catch {
    setToolRecordSettingStatus("读不到当前开关状态（后端未装配工具记录）");
  }
}

elements["tool-record-enabled-setting"]?.addEventListener("change", async event => {
  const checkbox = event.target;
  const wanted = Boolean(checkbox.checked);
  checkbox.disabled = true;
  setToolRecordSettingStatus("正在应用…");
  try {
    const applied = await invoke("SetToolRecordEnabled", wanted);
    const enabled = typeof applied === "object" ? Boolean(applied?.enabled) : Boolean(applied);
    applyToolRecordSetting(enabled);
    setToolRecordSettingStatus(enabled ? "已开启：成功与失败都会被记录" : "已关闭：不再记录新调用（已记的读数保留）");
  } catch (error) {
    // 失败整步不改：把控件回滚到后端当前值，并把原因说出来。
    applyToolRecordSetting(!wanted);
    setToolRecordSettingStatus("没生效：" + (error?.message || error));
  } finally {
    checkbox.disabled = false;
  }
});

async function syncToolCapabilitiesSetting() {
  const applyCapabilityRow = (id, item) => {
    const checkboxId = id === "browser_use" ? "browser-use-enabled-setting" : "computer-use-enabled-setting";
    const statusId = id === "browser_use" ? "browser-use-setting-status" : "computer-use-setting-status";
    const checkbox = document.getElementById(checkboxId);
    const status = document.getElementById(statusId);
    if (checkbox) {
      checkbox.checked = Boolean(item?.effective ?? item?.enabled);
      checkbox.disabled = Boolean(item?.locked_by_env);
    }
    if (status) {
      if (item?.locked_by_env && item?.lock_reason) {
        status.textContent = `已由环境变量锁定（${item.lock_reason}）`;
      } else if (item?.running_info) {
        status.textContent = item.effective ? `已启用 · ${item.running_info}` : "已关闭";
      } else {
        status.textContent = item?.effective ? "已启用" : "已关闭";
      }
    }
  };
  try {
    const snap = await invoke("ToolCapabilities");
    for (const item of snap?.capabilities || []) {
      applyCapabilityRow(item.id, item);
    }
  } catch {
    // 后端未装配时保持静默
  }
}

function bindToolCapabilitySwitch(checkboxId, capabilityId) {
  const checkbox = document.getElementById(checkboxId);
  checkbox?.addEventListener("change", async event => {
    const el = event.target;
    const wanted = Boolean(el.checked);
    el.disabled = true;
    try {
      const updated = await invoke("SetToolCapabilityEnabled", capabilityId, wanted);
      el.checked = Boolean(updated?.effective ?? updated?.enabled);
      await syncToolCapabilitiesSetting();
    } catch {
      el.checked = !wanted;
    } finally {
      el.disabled = false;
    }
  });
}

bindToolCapabilitySwitch("browser-use-enabled-setting", "browser_use");
bindToolCapabilitySwitch("computer-use-enabled-setting", "computer_use");

function setMemoryConsolidationStatus(text) {
  const node = elements["memory-consolidation-status"];
  if (node) node.textContent = text || "";
}

function applyMemoryConsolidationSetting(cfg) {
  const enabled = typeof cfg === "object" && cfg !== null ? Boolean(cfg.enabled) : Boolean(cfg);
  let cooldown = 180;
  if (typeof cfg === "object" && cfg !== null) {
    if (Number(cfg.idle_cooldown_seconds) > 0) {
      cooldown = Math.round(Number(cfg.idle_cooldown_seconds));
    } else if (Number(cfg.idle_cooldown) > 0) {
      cooldown = Math.max(1, Math.round(Number(cfg.idle_cooldown) / 1e9));
    }
  }
  const checkbox = elements["memory-consolidation-enabled-setting"];
  if (checkbox) checkbox.checked = enabled;
  setMemoryConsolidationStatus(
    enabled
      ? `已开启：回合空闲 ${cooldown}s 后热缓存异步收敛（L1 → L2 ∥ Dot）`
      : "已关闭：暂停后台自动记忆收敛（已有记忆只读保留）"
  );
}

async function syncMemoryConsolidationSetting() {
  try {
    const cfg = await invoke("MemoryConsolidationSettings");
    applyMemoryConsolidationSetting(cfg);
  } catch (error) {
    setMemoryConsolidationStatus("读数暂不可用：" + (error?.message || error));
  }
}

elements["memory-consolidation-enabled-setting"]?.addEventListener("change", async event => {
  const checkbox = event.target;
  const wanted = Boolean(checkbox.checked);
  checkbox.disabled = true;
  setMemoryConsolidationStatus("正在应用…");
  try {
    const applied = await invoke("SetMemoryConsolidationEnabled", wanted);
    applyMemoryConsolidationSetting(applied);
  } catch (error) {
    checkbox.checked = !wanted;
    setMemoryConsolidationStatus("没生效：" + (error?.message || error));
  } finally {
    checkbox.disabled = false;
  }
});

async function syncReleaseWindowReading() {
  try {
    syncReleaseWindowSelect(await invoke("SessionReleaseWindow"));
  } catch (error) {
    syncReleaseWindowSelect(null);
  }
}

elements["release-window"]?.addEventListener("change", async event => {
  const select = event.target;
  const requested = normalizeReleaseWindow(select.value);
  if (requested === null) {
    syncReleaseWindowSelect(releaseWindowCommitted);
    return;
  }
  select.disabled = true;
  setReleaseWindowStatus("正在应用…");
  try {
    const applied = normalizeReleaseWindow(await invoke("SetSessionReleaseWindow", requested));
    syncReleaseWindowSelect(applied);
    setReleaseWindowStatus(`已生效：${releaseWindowLabel(applied) || requested}`);
  } catch (error) {
    syncReleaseWindowSelect(releaseWindowCommitted);
    showToast(error);
  } finally {
    select.disabled = false;
  }
});

renderReleaseWindowOptions();

// ── 默认 plugin（设置 → 应用）────────────────────────────────────────
//
// 权限 v2 S3c（2026-11-22）：角色权限面板 / 角色默认权限 / 本会话覆盖 / 继承 /
// 主代理权限向量芯片全部退场（判定收敛到声明 + 两旋钮）。这里只保留与权限无关的
// 「默认 plugin」下拉；账户新增/删除的二级弹窗仍可被其他入口复用，但它们原先挂在
// 角色卡账户行上的入口随面板退场，S4 重建前端时恢复。
let defaultPluginCommitted = "";

function setDefaultPluginStatus(text) {
  const node = elements["default-plugin-status"];
  if (node) node.textContent = text || "";
}

// rolePluginOptionsHTML 是「默认 plugin」下拉的选项串：名字 +（当前）标记。
//
// 随 role-settings.js 退场搬入本文件：那个模块的权限向量取值面已删除，只剩这一条
// 与权限无关的选择器文案。
function rolePluginOptionsHTML(plugins, current) {
  const list = Array.isArray(plugins) ? plugins.filter(plugin => plugin && plugin.name) : [];
  if (!list.length) return '<option value="">（读不到插件列表）</option>';
  return list.map(plugin => {
    const suffix = plugin.name === current ? "（当前）" : "";
    return `<option value="${escapeHtml(plugin.name)}"${plugin.name === current ? " selected" : ""}>${escapeHtml(`${plugin.name}${suffix}`)}</option>`;
  }).join("");
}

// renderRoleSettingsOptions 画默认 plugin 下拉。
function renderRoleSettingsOptions() {
  const pluginHost = elements["role-default-plugin"];
  if (pluginHost) {
    const plugins = lastPluginsRuntime?.plugins || [];
    pluginHost.innerHTML = rolePluginOptionsHTML(plugins, defaultPluginCommitted || lastPluginsRuntime?.plugin || "");
    pluginHost.disabled = !plugins.length;
  }
}

elements["role-default-plugin"]?.addEventListener("change", async event => {
  const name = String(event.target.value || "").trim();
  if (!name) return;
  try {
    await invoke("SetDefaultPlugin", name);
    defaultPluginCommitted = name;
    setDefaultPluginStatus(`默认 plugin 已设为 ${name}`);
  } catch (error) {
    defaultPluginCommitted = "";
    renderRoleSettingsOptions();
    setDefaultPluginStatus(`未生效：桥面还没有 SetDefaultPlugin（待后端补方法），当前仍是 ${lastPluginsRuntime?.plugin || "未定"}。`);
  }
});

document.addEventListener("keydown", event => {
  if (!(event.ctrlKey || event.metaKey) || event.altKey) return;
  if (event.key !== "`" && event.key !== "~") return;
  event.preventDefault();
  // v30 M4/D13/S20：形态路由的唯一判据在 mode-keymap.js——dots 页物理拦截
  // （见过域即返回，绝不拉起终端；这是"不弹工程终端"的结构性保证，不是 if 补丁）。
  if (routeShortcut(event, currentWorkspaceMode())?.action === KEYMAP_ACTIONS.blocked) return;
  if (event.shiftKey) terminalPanel.newTerminal();
  else terminalPanel.toggle();
});

// ── 角色卡下账户：增删改查 ──────────────────────────────────────────────
// 判据都在后端，这里只做三件事：把表单整理成草稿、把草稿递过去、把回执显示出来。
// 添加/更新回的是**生效的账号名**（`agent-2` 由账号档里的位置推导）——后续选中、
// 改窗口都按这个名字打，界面不自己猜序号。
// 逐账号查余额的读数面（装配端口 · 请求额度）是旧状态子页的，已随 R9 删除；
// 账户余额仍可由 TUI / 账号管理看到，这里不再建第二份读数缓存。

function setAccountAddStatus(text) {
  const status = elements["account-add-status"];
  if (status) status.textContent = text || "";
}

// syncAccountAdminForm 打开弹窗时补两件事：角色词表（宿主下发）与余额行。
async function syncAccountAdminForm() {
  await syncAccountRoles();
}

// syncAccountRoles 拉角色词表并填下拉；顺带把思考强度下拉填好（词表来自
// composer-knobs 的 provider 词表 + 账号特有的 session）。
async function syncAccountRoles() {
  renderAccountEffortOptions();
  const host = elements["account-add-role"];
  if (!host) return;
  let roles = [];
  try {
    const result = await invoke("AccountRoles");
    roles = Array.isArray(result) ? result : [];
  } catch {
    roles = [];
  }
  if (!roles.length) {
    // 读不到就说读不到：不拿一份写死的词表顶上（那会在后端加角色时悄悄失配）。
    host.innerHTML = '<option value="">读不到角色词表</option>';
    host.disabled = true;
    return;
  }
  const previous = host.value;
  host.disabled = false;
  host.innerHTML = roles.map(role => `<option value="${escapeHtml(role)}">${escapeHtml(role)}</option>`).join("");
  if (roles.includes(previous)) host.value = previous;
}

// renderAccountEffortOptions 填思考强度下拉：空 = 继承 defaults（账号档里通常就是它），
// session = 跟随会话档位，其余是 provider 词表。
function renderAccountEffortOptions() {
  const select = elements["account-add-effort"];
  if (!select) return;
  const previous = select.value;
  const options = ['<option value="">继承 defaults</option>', '<option value="session">session（跟随会话档位）</option>'];
  for (const level of REASONING_EFFORT_LEVELS) {
    options.push(`<option value="${escapeHtml(level)}">${escapeHtml(REASONING_EFFORT_LABELS[level] || level)}</option>`);
  }
  select.innerHTML = options.join("");
  select.value = options.some(option => option.includes(`value="${previous}"`)) ? previous : "";
}

// submitAccountAdd 提交新账号。
//
// 成功后必须**拉一份新快照**：热注册让账号池立刻多了一条，快照是界面看见它的唯一
// 通道（顺带把「角色设置 → 账号」下拉一起刷新）。失败按后端给的原话显示——其中
// "已写入账号档，重启后生效"这一句要原样透出来，否则用户会以为没加上而重复添加。
async function submitAccountAdd() {
  if (editingAccountName) {
    const model = String(elements["account-add-model"]?.value || "").trim();
    if (!model) {
      setAccountAddStatus("模型是必填项。");
      return;
    }
    setAccountAddStatus("正在更新账号档…");
    try {
      const result = await invoke("UpdateAccount", {
        name: editingAccountName,
        provider: String(elements["account-add-provider"]?.value || "").trim(),
        model,
        base_url: String(elements["account-add-base-url"]?.value || "").trim(),
        api_key: String(elements["account-add-api-key"]?.value || ""),
        reasoning_effort: String(elements["account-add-effort"]?.value || "").trim(),
      });
      if (elements["account-add-api-key"]) elements["account-add-api-key"].value = "";
      await refresh({ scroll: false });
      await syncRoleAccounts();
      setAccountAddStatus(`已更新 ${result?.name || editingAccountName}。`);
      showToast(`账户 ${result?.name || editingAccountName} 已更新`);
    } catch (error) {
      setAccountAddStatus(`更新失败：${error?.message || error}`);
      showToast(error);
    }
    return;
  }
  const parsed = accountDraftFromForm({
    role: elements["account-add-role"]?.value,
    model: elements["account-add-model"]?.value,
    apiKey: elements["account-add-api-key"]?.value,
    provider: elements["account-add-provider"]?.value,
    baseUrl: elements["account-add-base-url"]?.value,
    reasoningEffort: elements["account-add-effort"]?.value,
  });
  if (parsed.error) {
    setAccountAddStatus(parsed.error);
    return;
  }
  setAccountAddStatus("正在写入账号档…");
  try {
    const result = await invoke("AddAccount", parsed.draft);
    // 密钥不留在输入框里；模型也是"这次要加的那条"，清掉免得重复提交同一条。
    if (elements["account-add-api-key"]) elements["account-add-api-key"].value = "";
    if (elements["account-add-model"]) elements["account-add-model"].value = "";
    await refresh({ scroll: false });
    await syncRoleAccounts();
    const summary = [result?.provider, result?.model].filter(Boolean).join(" / ");
    setAccountAddStatus(`已添加 ${result?.name || ""}${summary ? `（${summary}）` : ""}，已生效。`);
    showToast(`账户 ${result?.name || ""} 已添加并生效`);
  } catch (error) {
    setAccountAddStatus(`添加失败：${error?.message || error}`);
    showToast(error);
  }
}

elements["account-add-submit"]?.addEventListener("click", () => { void submitAccountAdd(); });
elements["account-delete-close"]?.addEventListener("click", closeAccountDelete);
elements["account-delete-cancel"]?.addEventListener("click", closeAccountDelete);
elements["account-delete-confirm"]?.addEventListener("click", async () => {
  if (!deletingAccountName) return;
  const name = deletingAccountName;
  if (elements["account-delete-confirm"]) elements["account-delete-confirm"].disabled = true;
  if (elements["account-delete-status"]) elements["account-delete-status"].textContent = `正在删除 ${name}…`;
  try {
    await invoke("DeleteAccount", name);
    await refresh({ scroll: false });
    await syncRoleAccounts();
    closeAccountDelete();
    showToast(`账户 ${name} 已删除`);
  } catch (error) {
    if (elements["account-delete-status"]) elements["account-delete-status"].textContent = `删除失败：${error?.message || error}`;
    showToast(error);
  } finally {
    if (elements["account-delete-confirm"]) elements["account-delete-confirm"].disabled = false;
  }
});
function resizePrompt() {
  composerMetrics.sync();
}

// syncComposerMetrics 把输入框的实测高度交给 CSS（--composer-h）：输入框与贴它
// 上沿的消息队列叠都是绝对定位的浮层，对话区底部留白与队列叠的 `bottom` 都要知道
// 它到底多高——多行草稿会把输入框撑高，写死一个数就会在长草稿里露缝或被压住。
//
// 判据与写入都在 composer-metrics.js（唯一实现）：值没变就不写，避免每敲一个字
// 都让 documentElement 的继承样式失效一次。
function syncComposerMetrics() {
  if (!elements.composer) return;
  composerMetrics.sync();
}

let iconSettingsController = null;
subscribeIconPreferences(() => {
  hydrateIcons();
});

async function initialiseIconPreferences() {
  if (!iconSettingsController) {
    iconSettingsController = createIconSettingsController({
      setPicker: elements["icon-set-picker"],
      overrideWorkbench: elements["icon-override-workbench"],
      statusElement: elements["icon-settings-status"],
      invoke,
      onHydrate: () => hydrateIcons()
    });
  }
  await iconSettingsController.load();
}

async function initialise() {
  try {
    hydrateIcons();
    applyConversationMode({ persist: false, activate: false });
    // 输入框 / 队列叠 / 对话区留白三者的高度关系要先立起来（--composer-h），
    // 否则首帧的底部留白按 CSS 缺省值算，队列一出现就会压住对话尾部。
    syncComposerMetrics();
    await initialiseTheme();
    await initialiseIconPreferences();
    if (!bindRuntimeEvents(window.runtime)) {
      throw new Error("GUI event runtime 尚未就绪");
    }
    // 终端输出走独立事件名（seelex:terminal），与 seelex:event 的 delivery_seq
    // 水位无关，因此单独绑定。
    terminalPanel.bindRuntime(window.runtime);
    bindWindowControls();
    const info = await invoke("Info");
    state.info = info;
    elements["app-title"].textContent = info.title || "Seelex";
    elements["app-version"].textContent = info.version || "dev";
    mountLiveDiagProbe();
    mountInteractiveModeSetting();
    await refresh({ scroll: "bottom" });
    // 面板上次是展开的就恢复展开（VS Code 同口径）：恢复时按需要新建一个终端。
    if (terminalPanel.state().open) terminalPanel.open();
  } catch (error) {
    showToast(error);
    window.setTimeout(initialise, 600);
  }
}
initialise();

// ── masteragent 工作台（v26.1，原 Dot 管理面板）──────────────────────
// 用户拍板的布局（2026-11-21）：左列 = 按用户语义（项目）分组的 masteragent 列表；
// 主区 = masteragent 会话区域 + 上方的任务会话进程运行状态条（hover 看上下文、
// 点击跳进会话）。数据两格都是 pull 式（Dot 是数据根级实体，不走会话快照）：
//   - 列表：Bridge.DotList()，打开面板 / 每次变更后刷新；
//   - 进程条：Bridge.DotBoard(dotID)，当前会话是某个 masteragent 的 master 会话时
//     挂在对话区上方；按会话切换 + 3s 节流重拉。
// 写面六件事都是显式命令（create/start/stop/delete/bind/unbind），失败 toast 出原文。

let dotPanelCreateOpen = false;
// dotPanelDots 是最近一次 DotList 的缓存（进程条用它判断"当前会话是不是 master"）。
let dotPanelDots = null;
// 选中的 masteragent（localStorage 持久：重开应用回到上一个工作台）。
const DOT_SELECTED_STORAGE_KEY = "seelex.dot-selected";
let dotPanelSelectedID = storageGet(DOT_SELECTED_STORAGE_KEY) || "";
// 进程条的节流读数（会话切换即重拉；同一会话 3s 内不重复拉）。
let dotStripSessionID = "";
let dotStripPulledAt = 0;
const DOT_STRIP_PULL_INTERVAL_MS = 3000;
// dotID → 最近一次成功拉的 board（归属判断用：跳进任务会话后，进程条要跟着留住
// ——它归属哪个 masteragent 由"会话 id ∈ 该 master 看板的 work_items/members"判）。
const dotStripBoards = new Map();
// Dot 放射拓扑：句柄/签名/宿主宽度/最近一次数据（页签切回可见时按新宽度重排）。
let dotTopologyHandle = null;
let dotTopologyKey = "";
let dotTopologyWidth = 0;
let dotTopologyLastData = null;
let dotTopologyLastDSL = null;

// ── Dot / Contacts 中栏页签体系与起始引导（复用 WorkerAgent right-pages 设计语言）──
// 每个打开的 Dot 资料卡、子代理 Role 编辑器、新建 Dot 或发起群聊都以可关闭页签（×）呈现；
// 全部关闭或点击页签条右侧「+」时显示 Dot 起始引导（支持搜索过滤与一键重新打开）。

function renderDotWorkbenchPicker(dots = [], selectedID = "") {
  const host = elements["dot-workbench-picker"];
  if (!host) return;
  const list = Array.isArray(dots) ? dots : [];
  if (!list.length) {
    host.innerHTML = `<button type="button" class="dot-workbench-empty-btn" data-dot-picker-new>${icon("plus", 13)}<span>新建 Dot 开始工作台对话</span></button>`;
    return;
  }
  const pills = list.map(dot => {
    const id = String(dot?.id || "");
    const name = String(dot?.name || id);
    const active = id && id === selectedID;
    const stateCode = String(dot?.master_state?.state || "");
    const tone = stateCode === "crashed"
      ? "is-error"
      : (dot?.status === "bound" && !dot?.master_state?.missing ? "is-online" : "");
    return `<button type="button" class="dot-workbench-pill${active ? " is-active" : ""}" data-dot-picker-id="${escapeHtmlText(id)}" aria-pressed="${active}" title="${escapeHtmlText(name)}">
      <span class="dot-workbench-pill-dot ${tone}" aria-hidden="true"></span>
      <span class="dot-workbench-pill-name">${escapeHtmlText(name)}</span>
    </button>`;
  });
  pills.push(`<button type="button" class="dot-workbench-pill" data-dot-picker-new title="新建 Dot" aria-label="新建 Dot">${icon("plus", 12)}</button>`);
  host.innerHTML = pills.join("");
}

function renderDotStageBar() {
  const tabsHost = elements["dot-stage-tabs"];
  if (!tabsHost) return;
  if (!dotStageState.tabs.size) {
    tabsHost.innerHTML = "";
    return;
  }
  const html = [];
  for (const [id, tab] of dotStageState.tabs) {
    const active = id === dotStageState.activeId;
    html.push(`<div class="right-page-tab${active ? " is-active" : ""}" role="tab" tabindex="0" aria-selected="${active}" data-dot-stage-tab="${escapeHtmlText(id)}" title="${escapeHtmlText(tab.title)}">
      ${tab.icon ? `<span class="right-page-tab-icon">${icon(tab.icon, 14)}</span>` : ""}
      <span class="right-page-tab-label">${escapeHtmlText(tab.title)}</span>
      <button type="button" class="right-page-tab-close" data-dot-stage-close="${escapeHtmlText(id)}" aria-label="关闭 ${escapeHtmlText(tab.title)}">×</button>
    </div>`);
  }
  tabsHost.innerHTML = html.join("");
}

function applyDotStageGuideFilter() {
  const host = elements["dot-stage-guide"];
  if (!host) return;
  const q = String(dotStageState.guideQuery || "").trim().toLowerCase();
  const clearBtn = host.querySelector("[data-dot-guide-clear]");
  if (clearBtn) clearBtn.hidden = !dotStageState.guideQuery;

  let totalVisible = 0;
  for (const section of host.querySelectorAll(".right-pages-guide-section")) {
    const isRoles = section.dataset.guideGroup === "roles";
    const rows = Array.from(section.querySelectorAll(".right-pages-guide-row"));
    const moreBtn = section.querySelector("[data-dot-guide-expand]");
    let sectionVisible = 0;
    rows.forEach((row, index) => {
      if (!q) {
        const hiddenByLimit = isRoles && !dotStageState.rolesExpanded && index >= DOT_STAGE_GUIDE_ROLE_LIMIT;
        row.hidden = hiddenByLimit;
        if (!hiddenByLimit) sectionVisible += 1;
      } else {
        const match = String(row.dataset.searchText || "").includes(q);
        row.hidden = !match;
        if (match) sectionVisible += 1;
      }
    });
    if (moreBtn) moreBtn.hidden = Boolean(q) || dotStageState.rolesExpanded || rows.length <= DOT_STAGE_GUIDE_ROLE_LIMIT;
    section.hidden = sectionVisible === 0;
    totalVisible += sectionVisible;
  }
  const emptyNode = host.querySelector(".right-pages-guide-empty");
  if (emptyNode) {
    emptyNode.hidden = !q || totalVisible > 0;
    if (!emptyNode.hidden) emptyNode.textContent = `没有匹配「${dotStageState.guideQuery.trim()}」的页面`;
  }
}

function renderDotStageGuide() {
  const host = elements["dot-stage-guide"];
  if (!host) return;
  const dots = Array.isArray(dotPanelDots) ? dotPanelDots : [];
  const roles = Array.isArray(lastRoleCatalog) ? lastRoleCatalog : [];
  const groups = (Array.isArray(dotUnifiedSessions) ? dotUnifiedSessions : []).filter(s => String(s?.kind || "") === "group");
  const prevInput = host.querySelector("[data-dot-guide-search]");
  const hadFocus = typeof document !== "undefined" && document.activeElement === prevInput;

  const rowHtml = ({ attrs, iconName, title, meta = "", search = "" }) => {
    const hay = `${title} ${meta} ${search}`.toLowerCase();
    return `<button type="button" class="right-pages-guide-row" ${attrs} data-search-text="${escapeHtmlText(hay)}">
      <span class="right-pages-guide-icon">${icon(iconName, 16)}</span>
      <span class="right-pages-guide-name">${escapeHtmlText(title)}</span>
      ${meta ? `<span class="right-pages-guide-meta">${escapeHtmlText(meta)}</span>` : ""}
    </button>`;
  };

  const quickRows = [
    rowHtml({ attrs: 'data-dot-guide-action="create-dot"', iconName: "plus", title: "新建 Dot", meta: "通讯录" }),
    rowHtml({ attrs: 'data-dot-guide-action="create-role"', iconName: "subagents", title: "新建子代理 Role", meta: "角色目录" }),
    rowHtml({ attrs: 'data-dot-guide-action="create-group"', iconName: "team", title: "发起群聊", meta: "项目群聊" }),
    rowHtml({ attrs: 'data-dot-guide-action="workbench"', iconName: "message", title: "切换到 Dots 工作台", meta: "会话列表" })
  ].join("");

  const dotsGroup = dots.length
    ? `<div class="right-pages-guide-section is-group" data-guide-group="dots">
        <div class="right-pages-guide-group-head">
          <span class="right-pages-guide-group-title">联系人 · Dots</span>
          <span class="right-pages-guide-group-count">${dots.length}</span>
        </div>
        <div class="right-pages-guide-list">${dots.map(d => rowHtml({
          attrs: `data-dot-guide-dot="${escapeHtmlText(String(d.id || ""))}"`,
          iconName: "user",
          title: String(d.name || d.id || "Dot"),
          meta: String(d.plugin || (d.status === "bound" ? "就绪" : "待开启")),
          search: `${d.id || ""} ${d.project || ""}`
        })).join("")}</div>
      </div>`
    : "";

  const rolesGroup = roles.length
    ? `<div class="right-pages-guide-section is-group" data-guide-group="roles">
        <div class="right-pages-guide-group-head">
          <span class="right-pages-guide-group-title">子代理 Role 目录</span>
          <span class="right-pages-guide-group-count">${roles.length}</span>
        </div>
        <div class="right-pages-guide-list">${roles.map(r => rowHtml({
          attrs: `data-dot-guide-role="${escapeHtmlText(String(r.id || ""))}"`,
          iconName: "subagents",
          title: String(r.name || r.id || "Role"),
          meta: String(r.categoryLabel || r.domain || ""),
          search: `${r.id || ""} ${r.description || ""}`
        })).join("")}</div>
        ${roles.length > DOT_STAGE_GUIDE_ROLE_LIMIT ? `<button type="button" class="right-pages-guide-more" data-dot-guide-expand="roles">查看全部 (${roles.length})</button>` : ""}
      </div>`
    : "";

  const groupsBlock = groups.length
    ? `<div class="right-pages-guide-section is-group" data-guide-group="groups">
        <div class="right-pages-guide-group-head">
          <span class="right-pages-guide-group-title">群聊</span>
          <span class="right-pages-guide-group-count">${groups.length}</span>
        </div>
        <div class="right-pages-guide-list">${groups.map(g => rowHtml({
          attrs: `data-dot-guide-group="${escapeHtmlText(String(g.session_id || ""))}"`,
          iconName: "team",
          title: String(g.title || "未命名群聊"),
          meta: `${(g.members || []).length || 1} 人`,
          search: (g.members || []).join(" ")
        })).join("")}</div>
      </div>`
    : "";

  host.innerHTML = `<div class="dot-stage-guide-head">
      <h2>起始引导</h2>
      <p>打开 Dot 资料卡、子代理 Role 或群聊；关闭后的页面随时可从这里重新打开。</p>
    </div>
    <div class="right-pages-guide-search">
      <span class="right-pages-guide-search-icon">${icon("search", 15)}</span>
      <input type="text" class="right-pages-guide-input" data-dot-guide-search placeholder="搜索 Dot、子代理 Role、群聊或操作…" aria-label="搜索 Dot 起始引导" value="${escapeHtmlText(dotStageState.guideQuery)}" />
      <button type="button" class="right-pages-guide-clear" data-dot-guide-clear aria-label="清空搜索"${dotStageState.guideQuery ? "" : " hidden"}>×</button>
    </div>
    <div class="right-pages-guide-section is-basic" data-guide-group="basic">${quickRows}</div>
    ${dotsGroup}
    ${rolesGroup}
    ${groupsBlock}
    <div class="right-pages-guide-empty" hidden></div>`;

  applyDotStageGuideFilter();
  if (hadFocus) {
    const nextInput = host.querySelector("[data-dot-guide-search]");
    if (nextInput) {
      nextInput.focus();
      try { nextInput.setSelectionRange(nextInput.value.length, nextInput.value.length); } catch {}
    }
  }
}

function syncDotStageChrome() {
  const stage = elements["dot-ops-stage"];
  const guideHost = elements["dot-stage-guide"];
  const opsHost = elements["dot-ops"];
  const rolePane = elements["role-management-pane"];
  renderDotStageBar();
  const active = dotStageState.tabs.get(dotStageState.activeId) || null;
  if (!active) {
    renderDotStageGuide();
    guideHost?.classList.remove("hidden");
    opsHost?.classList.add("hidden");
    if (rolePane && stage && rolePane.parentElement === stage) rolePane.classList.add("hidden");
    return;
  }
  guideHost?.classList.add("hidden");
  if (active.kind === "role" || active.kind === "create-role") {
    opsHost?.classList.add("hidden");
    if (rolePane && stage) {
      if (rolePane.parentElement !== stage) stage.appendChild(rolePane);
      rolePane.classList.remove("hidden");
    }
    return;
  }
  if (rolePane && stage && rolePane.parentElement === stage) rolePane.classList.add("hidden");
  opsHost?.classList.remove("hidden");
}

function activateDotStageTab(id) {
  const tab = dotStageState.tabs.get(id);
  if (!tab) return false;
  dotStageState.activeId = id;
  if (tab.kind === "dot") {
    dotPanelCreateOpen = false;
    const dot = (dotPanelDots || []).find(d => String(d?.id || "") === String(tab.payload?.dotId || "")) || null;
    if (dot) {
      dotPanelSelectedID = dot.id;
      storageSet(DOT_SELECTED_STORAGE_KEY, dotPanelSelectedID);
      const opsHost = elements["dot-ops"];
      if (opsHost) opsHost.innerHTML = renderDotOpsPanel(dot, installedDotPluginNames(), availableDotWorkspaces());
      renderFilteredContactsList(dotPanelDots || [], "—");
    }
  } else if (tab.kind === "create-dot") {
    dotPanelCreateOpen = true;
    const opsHost = elements["dot-ops"];
    if (opsHost) opsHost.innerHTML = renderDotCreateStage(installedDotPluginNames(), availableDotWorkspaces());
  } else if (tab.kind === "create-group") {
    dotPanelCreateOpen = true;
    const opsHost = elements["dot-ops"];
    const ownerID = dotPanelSelectedID || (dotPanelDots?.[0]?.id || "");
    if (opsHost) opsHost.innerHTML = renderDotChatCreateForm(dotPanelDots || [], ownerID, tab.payload?.chatKind || "group");
  } else if (tab.kind === "role") {
    dotPanelCreateOpen = false;
    roleMgmtState.isCreating = false;
    roleMgmtState.selectedID = String(tab.payload?.roleId || "");
    roleMgmtState.tab = "roles";
    renderRoleManagement();
  } else if (tab.kind === "create-role") {
    dotPanelCreateOpen = false;
    roleMgmtState.isCreating = true;
    roleMgmtState.tab = "roles";
    renderRoleManagement();
  }
  syncDotStageChrome();
  return true;
}

function openDotStageTab(id, spec) {
  const key = String(id || "").trim();
  if (!key) return;
  dotStageState.tabs.set(key, { id: key, ...spec });
  activateDotStageTab(key);
}

function closeDotStageTab(id) {
  const key = String(id || "").trim();
  if (!dotStageState.tabs.has(key)) return false;
  dotStageState.tabs.delete(key);
  if (key === "create-dot" || key === "create-group") dotPanelCreateOpen = false;
  if (dotStageState.activeId === key) {
    const remaining = [...dotStageState.tabs.keys()];
    dotStageState.activeId = remaining.length ? remaining[remaining.length - 1] : "";
    if (dotStageState.activeId) {
      activateDotStageTab(dotStageState.activeId);
      return true;
    }
  }
  syncDotStageChrome();
  return true;
}

function showDotStageGuide() {
  dotStageState.activeId = "";
  syncDotStageChrome();
}

function openDotInStage(dot) {
  if (!dot?.id) return;
  dotPanelCreateOpen = false;
  dotPanelSelectedID = String(dot.id);
  storageSet(DOT_SELECTED_STORAGE_KEY, dotPanelSelectedID);
  openDotOpsStage();
  openDotStageTab(`dot:${dot.id}`, {
    kind: "dot",
    title: String(dot.name || dot.id),
    icon: "user",
    payload: { dotId: String(dot.id) }
  });
}

function openRoleInDotStage(roleID, { isCreating = false } = {}) {
  if (document.documentElement.dataset.leftPage !== "contacts") {
    showLeftPage("contacts");
  }
  openDotOpsStage();
  if (isCreating) {
    openDotStageTab("create-role", {
      kind: "create-role",
      title: "新建子代理 Role",
      icon: "subagents",
      payload: {}
    });
    document.getElementById("role-edit-id")?.focus();
    return;
  }
  const role = (lastRoleCatalog || []).find(r => r.id === roleID) || null;
  const id = String(role?.id || roleID || "").trim();
  if (!id) return;
  openDotStageTab(`role:${id}`, {
    kind: "role",
    title: String(role?.name || id),
    icon: "subagents",
    payload: { roleId: id }
  });
}

function renderFilteredContactsList(list, pinnedLimit) {
  const view = elements["dot-view"];
  if (!view) return;
  const query = String(contactsSearchQuery || "").trim().toLowerCase();
  const filtered = query
    ? (list || []).filter(d => `${d?.name || ""} ${d?.id || ""} ${d?.plugin || ""} ${d?.project || ""}`.toLowerCase().includes(query))
    : (list || []);
  view.innerHTML = renderDots(filtered, pinnedLimit, dotPanelSelectedID);
}

function renderUnifiedDotWindows(dot, activeSessionOverride = "") {
  const windowsHost = document.getElementById("dot-windows");
  const windowsCount = document.getElementById("dot-windows-count");
  const activeChatID = String(activeSessionOverride || currentActiveSessionID() || "");
  renderDotWorkbenchPicker(dotPanelDots || [], dot?.id || dotPanelSelectedID || "");
  if (windowsHost) {
    windowsHost.innerHTML = renderDotWindowList(dot, dotUnifiedSessions, {
      unified: true,
      activeSessionID: activeChatID,
      pinnedIDs: dotPinnedChatIDs,
      hiddenIDs: dotHiddenChatIDs,
      query: dotChatSearchQuery,
      dots: dotPanelDots || []
    });
  }
  if (windowsCount) windowsCount.textContent = String(dotUnifiedSessions.length);
  const groupsHost = elements["contacts-groups-list"];
  const groupsCount = elements["contacts-groups-count"];
  const groupSessions = dotUnifiedSessions.filter(s => String(s?.kind || "") === "group");
  const q = String(contactsSearchQuery || "").trim().toLowerCase();
  const filteredGroups = q
    ? groupSessions.filter(s => `${s?.title || ""} ${(s?.members || []).join(" ")}`.toLowerCase().includes(q))
    : groupSessions;
  if (groupsHost) groupsHost.innerHTML = renderContactsGroupList(filteredGroups);
  if (groupsCount) groupsCount.textContent = String(groupSessions.length);
  if (!dotStageState.activeId && document.documentElement.dataset.leftPage === "contacts") {
    renderDotStageGuide();
  }
}

async function refreshDotPanel({ ensureActiveSession = false } = {}) {
  const view = elements["dot-view"];
  if (!view) return;
  let list = [];
  let pinnedLimit = "—";
  try {
    // DotList 回执 = contracthub.DotListResult（{dots, pinned_limit}）——Wails 只
    // 序列化 ≤2 个返回值（bridge_wails_arity_test.go），多份读数必须收进回执 struct。
    const result = await invoke("DotList");
    list = Array.isArray(result?.dots) ? result.dots : [];
    pinnedLimit = result?.pinned_limit ?? "—";
    if (Array.isArray(result?.installed_plugins) && result.installed_plugins.length) {
      dotInstalledPlugins = result.installed_plugins.map(p => String(p || "")).filter(Boolean);
    }
    if (Array.isArray(result?.workspaces)) {
      dotInstalledWorkspaces = result.workspaces;
    }
    dotPanelDots = list;
    const selectedDot = list.find(d => d.id === dotPanelSelectedID) || list[0] || null;
    if (selectedDot && dotPanelSelectedID !== selectedDot.id) {
      dotPanelSelectedID = selectedDot.id;
      storageSet(DOT_SELECTED_STORAGE_KEY, dotPanelSelectedID);
    }
    if (elements["dot-count"]) elements["dot-count"].textContent = String(list.length);
    renderFilteredContactsList(list, pinnedLimit);
  } catch (error) {
    view.innerHTML = `<div class="dot-view muted">masteragent 列表读不到：${escapeHtmlText(error?.message || String(error))}</div>`;
    if (elements["dot-count"]) elements["dot-count"].textContent = "0";
  }
  const selectedDot = (dotPanelDots || []).find(d => d.id === dotPanelSelectedID) || (dotPanelDots || [])[0] || null;
  if (document.documentElement.dataset.workspaceMode === "dots") {
    document.documentElement.dataset.dotEmpty = selectedDot ? "false" : "true";
  }
  // 面板刷新后进程条与右栏 Dot 概览/指针同步。
  void syncDotTaskStrip(true);
  await syncDotPanels(selectedDot);
  if (ensureActiveSession && selectedDot && document.documentElement.dataset.leftPage === "dots") {
    if (isDotPluginMissing(selectedDot)) {
      redirectToFixMissingPlugin(selectedDot);
      return;
    }
    let curID = "";
    try { curID = client?.current?.()?.session?.id || ""; } catch {}
    const targetSessionID = String(selectedDot?.master_session_ref?.session_id || selectedDot?.conversation_ref?.session_id || "");
    if (!curID || (!isDotConversationSession(curID) && curID !== targetSessionID) || selectedDot.status !== "bound" || selectedDot.master_state?.missing) {
      await selectDotPanelDot(selectedDot, { autoStart: true });
    }
  }
}

// syncDotPanels 是 Agent 工作台（dots 形态）的数据同步**唯一入口**：
//   左栏 → 微信式统一 IM 会话列表（1:1 私聊保证 + m:n 群聊）+ 通讯录常驻群聊；
//   中栏 → Dot 运维资料卡（非新建表单态时）+ IM 群头栏；
//   右栏 → #dot-dock 五页（群聊 Todo / Dot Todo / Worker 指针 / 拓扑 / 专属记忆与 Dream）。
function installedDotPluginNames() {
  const names = new Set(Array.isArray(dotInstalledPlugins) ? dotInstalledPlugins : []);
  try {
    const list = client?.current?.()?.plugins;
    if (Array.isArray(list)) {
      for (const p of list) {
        const name = String(p?.name || "");
        if (name) names.add(name);
      }
    }
  } catch {}
  return Array.from(names).sort();
}

function isDotPluginMissing(dot) {
  const plugin = String(dot?.plugin || "").trim();
  if (!plugin) return false;
  const installed = installedDotPluginNames();
  return installed.length > 0 && !installed.includes(plugin);
}

function redirectToFixMissingPlugin(dot) {
  if (!dot?.id) return;
  dotPanelSelectedID = String(dot.id);
  storageSet(DOT_SELECTED_STORAGE_KEY, dotPanelSelectedID);
  showLeftPage("contacts");
  openDotInStage(dot);
  void syncDotPanels(dot);
  document.getElementById("dot-ops-plugin-select")?.focus?.();
  showToast({ message: `Dot「${dot.name || dot.id}」绑定的身份包「${dot.plugin}」未安装，请在下方重选后点「保存运维设定」` });
}

function availableDotWorkspaces() {
  const byID = new Map();
  for (const ws of Array.isArray(dotInstalledWorkspaces) ? dotInstalledWorkspaces : []) {
    if (ws?.id) byID.set(String(ws.id), { id: String(ws.id), name: String(ws.name || ws.id), root_path: String(ws.root_path || "") });
  }
  try {
    const snapList = client?.current?.()?.workspaces;
    if (Array.isArray(snapList)) {
      for (const ws of snapList) {
        if (ws?.id && !byID.has(String(ws.id))) {
          byID.set(String(ws.id), { id: String(ws.id), name: String(ws.name || ws.id), root_path: String(ws.root_path || "") });
        }
      }
    }
  } catch {}
  return Array.from(byID.values());
}

function collectDotRouteProjectsFromDOM() {
  const projects = [];
  for (const row of document.querySelectorAll("#dot-route-rows [data-dot-route-row]")) {
    const workspaceID = String(row.querySelector(".dot-route-workspace")?.value || "").trim();
    const rootPath = String(row.querySelector(".dot-route-root")?.value || "").trim();
    const projectName = String(row.querySelector(".dot-route-name")?.value || "").trim();
    const note = String(row.querySelector(".dot-route-note")?.value || "").trim();
    if (!workspaceID && !rootPath) continue;
    projects.push({ workspace_id: workspaceID, project_name: projectName, root_path: rootPath, responsibility_note: note });
  }
  return projects;
}

function appendDotRouteToDOM(route) {
  const rows = document.getElementById("dot-route-rows");
  if (!rows) return false;
  const targetWS = String(route?.workspace_id || "").trim();
  const targetRoot = normalizePath(route?.root_path || "");
  for (const existing of rows.querySelectorAll("[data-dot-route-row]")) {
    const existWS = String(existing.querySelector(".dot-route-workspace")?.value || "").trim();
    const existRoot = normalizePath(existing.querySelector(".dot-route-root")?.value || "");
    if ((targetWS && existWS === targetWS) || (targetRoot && existRoot === targetRoot)) {
      return false;
    }
  }
  rows.querySelector(".dot-route-empty")?.remove();
  const index = rows.querySelectorAll("[data-dot-route-row]").length;
  rows.insertAdjacentHTML("beforeend", renderDotRouteRow(route, index));
  return true;
}

async function syncDotPanels(dot, options = {}) {
  const opsHost = document.getElementById("dot-ops");
  const headerHost = document.getElementById("dot-chat-header");
  const memoryHost = document.getElementById("dot-memory-panel");
  const allDots = Array.isArray(dotPanelDots) ? dotPanelDots : (dot ? [dot] : []);
  const activeChatID = String(options?.activeSessionID || currentActiveSessionID() || "");
  if (!dot && !allDots.length) {
    dotUnifiedSessions = [];
    if (opsHost && !dotPanelCreateOpen) opsHost.innerHTML = renderDotOpsPanel(null);
    renderUnifiedDotWindows(null);
    if (headerHost) headerHost.innerHTML = "";
    if (memoryHost) memoryHost.innerHTML = renderDotMemoryPanel(null, null);
    renderDotDockPanels({ records: [], chats: [], pointers: [] });
    renderDotTopologyPanel({ dots: [], dispatches: [], sessions: [] });
    return;
  }
  if (opsHost && !dotPanelCreateOpen) {
    opsHost.innerHTML = renderDotOpsPanel(dot, installedDotPluginNames(), availableDotWorkspaces());
  }
  // 拉取所有 Dot 的会话并去重：保证「有 Dot 联系人就一定有 1:1 私聊会话」，
  // 同时汇总所有 m:n 项目群聊供「会话」页与「联系人 > 群聊」消费。
  const sessionMap = new Map();
  let selectedSessions = [];
  await Promise.all(allDots.map(async entry => {
    let listed = [];
    try {
      const res = await invoke("DotChatSessions", entry.id);
      listed = Array.isArray(res) ? res : [];
    } catch {
      listed = [];
    }
    if (dot && entry.id === dot.id) selectedSessions = listed;
    for (const session of listed) {
      if (session?.session_id) sessionMap.set(String(session.session_id), session);
    }
    // 1:1 私聊保障：若该 Dot 尚无 direct 会话行，以 s-<dot.id> 兜底展示（点击即自动启动建档）。
    const directID = String(entry?.master_session_ref?.session_id || entry?.conversation_ref?.session_id || `s-${entry.id}`);
    const hasDirect = listed.some(s => String(s?.kind || "") === "direct" && String(s?.owner_dot_id || "") === String(entry.id));
    if (!hasDirect && directID && !sessionMap.has(directID)) {
      sessionMap.set(directID, {
        session_id: directID,
        kind: "direct",
        title: String(entry.name || entry.id),
        owner_dot_id: String(entry.id),
        members: [String(entry.id)],
        unread_count: 0
      });
    }
  }));
  dotUnifiedSessions = Array.from(sessionMap.values());
  renderUnifiedDotWindows(dot, activeChatID);
  if (headerHost) {
    const headerHtml = renderDotChatHeader({ dot, sessions: dotUnifiedSessions, activeSessionID: activeChatID });
    headerHost.innerHTML = headerHtml;
    headerHost.classList.toggle("hidden", !headerHtml);
  }
  // 所有 Dot 的派工账本一次拉齐：右栏 Todo/Worker 指针消费选中 Dot；拓扑消费全量簇。
  const boardByDot = new Map();
  const allDispatches = [];
  await Promise.all(allDots.map(async entry => {
    const dotID = String(entry?.id || "");
    if (!dotID) return;
    try {
      const listed = await invoke("DotTaskBoard", dotID, false);
      const rows = Array.isArray(listed) ? listed : [];
      boardByDot.set(dotID, { records: rows, error: "" });
      for (const record of rows) {
        allDispatches.push({
          ...record,
          owner_dot_id: record?.owner_dot_id || dotID
        });
      }
    } catch (error) {
      boardByDot.set(dotID, { records: [], error: error?.message || String(error) });
    }
  }));
  const workspaceNames = {};
  for (const entry of allDots) {
    for (const route of Array.isArray(entry?.project_map) ? entry.project_map : []) {
      const id = String(route?.workspace_id || "").trim();
      if (id && !workspaceNames[id]) workspaceNames[id] = String(route?.project_name || "").trim();
    }
  }
  for (const ws of availableDotWorkspaces()) {
    if (ws?.id && !workspaceNames[ws.id]) workspaceNames[ws.id] = String(ws.name || "").trim();
  }
  const snapshotSessions = (() => {
    try {
      const snap = client?.current?.();
      return Array.isArray(snap?.sessions) ? snap.sessions : [];
    } catch {
      return [];
    }
  })();
  renderDotTopologyPanel({ dots: allDots, dispatches: allDispatches, sessions: snapshotSessions, workspaceNames });
  if (!dot) return;
  const selectedBoard = boardByDot.get(String(dot.id)) || { records: [], error: "" };
  const records = selectedBoard.records;
  const recordsError = selectedBoard.error;
  let pointers = [];
  try {
    const listed = await invoke("DotPointers", dot.id);
    pointers = Array.isArray(listed) ? listed : [];
  } catch {
    pointers = [];
  }
  renderDotDockPanels({ records, chats: selectedSessions, pointers, error: recordsError, workspaceNames });
  if (memoryHost) {
    try {
      const summary = await invoke("DotMemorySummary", dot.id);
      memoryHost.innerHTML = renderDotMemoryPanel(dot, summary);
    } catch {
      memoryHost.innerHTML = renderDotMemoryPanel(dot, null);
    }
  }
}

// handleDotTopologyNodeSelect 是拓扑点击/键盘选择的唯一落地：路由判据在
// dot-topology-graph.js 的 dotTopologyNodeAction，这里只接既有入口。
function handleDotTopologyNodeSelect(node) {
  const action = dotTopologyNodeAction(node);
  if (!action) return;
  if (action.type === "open-worker") {
    jumpToWorkerSession(action.sessionID, action.origin || null);
    return;
  }
  if (action.type === "open-dot") {
    const dot = (dotPanelDots || []).find(entry => String(entry?.id || "") === String(action.dotID || ""));
    if (dot) void selectDotPanelDot(dot, { autoStart: true });
    return;
  }
  if (action.type === "show-channel") {
    const detailHost = document.getElementById("dot-topology-detail");
    if (detailHost) detailHost.textContent = dotTopologyChannelDetailText(dotTopologyLastDSL, node);
  }
}

// renderDotTopologyPanel 用同一份 DSL/layout 投影刷新右栏「拓扑」页：
// 数据不变不重挂载；几何不变保留用户视口；空表显式空态（不保留旧 Canvas）。
function renderDotTopologyPanel({ dots = [], dispatches = [], sessions = [], workspaceNames = {} } = {}) {
  const host = document.getElementById("dot-topology-host");
  const countBadge = document.getElementById("dot-topology-count");
  const detailHost = document.getElementById("dot-topology-detail");
  if (!host) return;
  dotTopologyLastData = { dots, dispatches, sessions, workspaceNames };
  const dsl = buildDotTopologyGraph({
    dots,
    dispatches,
    sessions,
    scope: dots.length > 1 ? "board" : "dot",
    workspaceNames
  });
  dotTopologyLastDSL = dsl;
  if (countBadge) {
    countBadge.textContent = String(dsl.counts.workers);
    countBadge.setAttribute?.("title", `${dsl.counts.dots} 个 Dot · ${dsl.counts.workers} 个 Worker · ${dsl.counts.channels} 个渠道`);
  }
  if (detailHost) detailHost.textContent = "";
  if (dsl.roots.length === 0) {
    dotTopologyHandle?.destroy?.();
    dotTopologyHandle = null;
    dotTopologyKey = "";
    dotTopologyWidth = 0;
    host.innerHTML = `<div class="dot-topology-empty muted">还没有 Dot：新建 Dot 后这里显示以 Dot 为中心的放射拓扑。</div>`;
    return;
  }
  const hostWidth = Math.max(0, Math.floor(Number(host.clientWidth) || 0));
  const layout = layoutDotTopologyGraph(dsl, { width: hostWidth });
  const previous = dotTopologyHandle;
  const previousViewport = previous?.viewport?.() || null;
  const previousLayout = previous?.layout || null;
  const keepViewport = Boolean(previousViewport && previousLayout)
    && Math.round(hostWidth) === dotTopologyWidth
    && previousLayout.width === layout.width
    && previousLayout.height === layout.height;
  const zoom = hostWidth > 0 && layout.width > hostWidth
    ? Math.max(GRAPH_ZOOM_MIN, Math.min(1, hostWidth / layout.width))
    : 1;
  const signature = `${JSON.stringify(dsl)}|${hostWidth}|${zoom.toFixed(3)}`;
  if (signature === dotTopologyKey && dotTopologyHandle) return;
  dotTopologyKey = signature;
  dotTopologyWidth = Math.round(hostWidth);
  previous?.destroy?.();
  dotTopologyHandle = null;
  try {
    dotTopologyHandle = mountDotTopologyGraphCanvas(host, dsl, {
      layout,
      zoom,
      viewport: keepViewport ? previousViewport : null,
      reducedMotion: prefersReducedMotion(),
      onSelectNode: node => handleDotTopologyNodeSelect(node)
    });
  } catch (error) {
    dotTopologyHandle = null;
    host.innerHTML = `<div class="dot-topology-error muted">拓扑不可用：${escapeHtmlText(error?.message || error)}</div>`;
  }
}

// renderDotDockPanels 把三页看板一次画全（页签切换只切显隐，数据在同一次同步里
// 刷新——三块共用同一份账本与会话表，多拉一次没有意义）。
function renderDotDockPanels({ records = [], chats = [], pointers = [], error = "", workspaceNames = {} } = {}) {
  const { group, other } = groupDispatchesByChat(records, chats);
  const groupHost = document.getElementById("dot-group-todo");
  const groupCount = document.getElementById("dot-group-todo-count");
  const todoHost = document.getElementById("dot-dot-todo");
  const todoCount = document.getElementById("dot-todo-count");
  const workersHost = document.getElementById("dot-workers");
  const workersCount = document.getElementById("dot-workers-count");
  const failed = error ? `<div class="muted">看板读取失败：${escapeHtmlText(error)}</div>` : "";
  if (groupHost) {
    groupHost.innerHTML = failed || renderDotDispatchList(group, { emptyText: "这个 Dot 的群聊里还没有派发单", workspaceNames });
  }
  if (groupCount) groupCount.textContent = String(group.length);
  if (todoHost) {
    todoHost.innerHTML = failed || renderDotDispatchList(records, { emptyText: "还没有派发单：让 Dot 派活后按 K→Workers 列在这里", workspaceNames });
  }
  if (todoCount) todoCount.textContent = String(records.length);
  if (workersHost) {
    workersHost.innerHTML = failed || renderDotWorkerPointers(records, pointers, { workspaceNames });
  }
  if (workersCount) workersCount.textContent = String(
    records.reduce((sum, record) => sum + (record?.workers?.length || 0), 0) + pointers.length
  );
  void other; // 「Dot Todo」用全量记录；other 仅在需要区分私聊口径时使用
}

// applyDotDock 是右栏形态切换的唯一判据：dots 形态用 #dot-dock，agent 形态用
// #right-host（页面体系：状态/工作台/资源/Git/子代理/设置/终端）。两者结构性隔离，
// 不做 CSS 拼接；旧的右栏停靠页签条已随 dock 退役删除。
function applyDotDock(mode) {
  const host = document.getElementById("right-host");
  const dotDock = document.getElementById("dot-dock");
  if (!host || !dotDock) return;
  const dots = mode === "dots";
  host.classList.toggle("hidden", dots);
  dotDock.classList.toggle("hidden", !dots);
}

// DOT_DOCK_PAGES 是 #dot-dock 右栏五页的唯一清单（页签条与起始引导共用）。
const DOT_DOCK_PAGES = Object.freeze([
  { id: "group-todo", title: "群聊 Todo", icon: "team", description: "按群聊会话聚合的派工进度" },
  { id: "dot-todo", title: "Dot Todo", icon: "board", description: "当前 Dot 全部派工与待办" },
  { id: "workers", title: "Worker 指针", icon: "link", description: "受管辖的 WorkerAgent 运行态与快捷跳转" },
  { id: "topology", title: "拓扑", icon: "share", description: "Dot ↔ Worker 协作与管辖拓扑图" },
  { id: "memory", title: "Dot 记忆", icon: "layer", description: "Dot 专属记忆 Memory v2 与收敛状态" }
]);
const DOT_DOCK_PAGE_BY_ID = new Map(DOT_DOCK_PAGES.map(page => [page.id, page]));
const dotDockState = {
  openIds: DOT_DOCK_PAGES.map(page => page.id),
  activeId: "group-todo",
  guideQuery: ""
};

function renderDotDockTabs() {
  const tabsHost = elements["dot-dock-tabs"];
  if (!tabsHost) return;
  if (!dotDockState.openIds.length) {
    tabsHost.innerHTML = "";
    return;
  }
  const html = [];
  for (const id of dotDockState.openIds) {
    const page = DOT_DOCK_PAGE_BY_ID.get(id);
    if (!page) continue;
    const active = id === dotDockState.activeId;
    html.push(`<div class="right-page-tab${active ? " is-active" : ""}" role="tab" tabindex="0" aria-selected="${active}" data-dot-dock-page="${escapeHtmlText(page.id)}" title="${escapeHtmlText(page.title)}">
      <span class="right-page-tab-icon">${icon(page.icon, 14)}</span>
      <span class="right-page-tab-label">${escapeHtmlText(page.title)}</span>
      <button type="button" class="right-page-tab-close" data-dot-dock-close="${escapeHtmlText(page.id)}" aria-label="关闭 ${escapeHtmlText(page.title)}">×</button>
    </div>`);
  }
  tabsHost.innerHTML = html.join("");
  const activeTab = tabsHost.querySelector?.(".right-page-tab.is-active");
  activeTab?.scrollIntoView?.({ inline: "nearest", block: "nearest" });
}

function applyDotDockGuideFilter() {
  const host = elements["dot-dock-guide"];
  if (!host) return;
  const q = String(dotDockState.guideQuery || "").trim().toLowerCase();
  const clearBtn = host.querySelector("[data-dot-dock-guide-clear]");
  if (clearBtn) clearBtn.hidden = !dotDockState.guideQuery;
  let visibleCount = 0;
  for (const row of host.querySelectorAll(".right-pages-guide-row")) {
    const match = !q || String(row.dataset.searchText || "").includes(q);
    row.hidden = !match;
    if (match) visibleCount += 1;
  }
  const emptyNode = host.querySelector(".right-pages-guide-empty");
  if (emptyNode) {
    emptyNode.hidden = !q || visibleCount > 0;
    if (!emptyNode.hidden) emptyNode.textContent = `没有匹配「${dotDockState.guideQuery.trim()}」的页面`;
  }
}

function renderDotDockGuide() {
  const host = elements["dot-dock-guide"];
  if (!host) return;
  const prevInput = host.querySelector("[data-dot-dock-guide-search]");
  const hadFocus = typeof document !== "undefined" && document.activeElement === prevInput;
  const rows = DOT_DOCK_PAGES.map(page => {
    const search = `${page.title} ${page.description} ${page.id}`.toLowerCase();
    return `<button type="button" class="right-pages-guide-row" data-dot-dock-open="${escapeHtmlText(page.id)}" data-search-text="${escapeHtmlText(search)}" aria-label="${escapeHtmlText(page.title)} ${escapeHtmlText(page.description)}">
      <span class="right-pages-guide-icon">${icon(page.icon, 16)}</span>
      <span class="right-pages-guide-name">${escapeHtmlText(page.title)}</span>
      <span class="right-pages-guide-meta">${escapeHtmlText(page.description)}</span>
    </button>`;
  }).join("");
  host.innerHTML = `<div class="right-pages-guide-search">
      <span class="right-pages-guide-search-icon">${icon("search", 15)}</span>
      <input type="text" class="right-pages-guide-input" data-dot-dock-guide-search placeholder="搜索 Dot 右栏页面…" aria-label="搜索 Dot 右栏页面" value="${escapeHtmlText(dotDockState.guideQuery)}" />
      <button type="button" class="right-pages-guide-clear" data-dot-dock-guide-clear aria-label="清空搜索"${dotDockState.guideQuery ? "" : " hidden"}>×</button>
    </div>
    <div class="right-pages-guide-section is-basic">${rows}</div>
    <div class="right-pages-guide-empty" hidden></div>`;
  applyDotDockGuideFilter();
  if (hadFocus) {
    const nextInput = host.querySelector("[data-dot-dock-guide-search]");
    if (nextInput) {
      nextInput.focus();
      try { nextInput.setSelectionRange(nextInput.value.length, nextInput.value.length); } catch {}
    }
  }
}

function syncDotDockChrome() {
  renderDotDockTabs();
  const active = dotDockState.activeId && dotDockState.openIds.includes(dotDockState.activeId)
    ? dotDockState.activeId
    : "";
  document.documentElement.dataset.dotDockPage = active || "guide";
  for (const page of DOT_DOCK_PAGES) {
    document.getElementById(`dot-dock-${page.id}`)?.classList.toggle("hidden", page.id !== active);
  }
  const guideHost = elements["dot-dock-guide"];
  if (!active) {
    renderDotDockGuide();
    guideHost?.classList.remove("hidden");
    return;
  }
  guideHost?.classList.add("hidden");
  if (active === "topology") {
    if (dotTopologyLastData) renderDotTopologyPanel(dotTopologyLastData);
    else void syncDotPanels((dotPanelDots || []).find(item => item.id === dotPanelSelectedID) || null);
  }
}

function openDotDockPage(page) {
  const target = DOT_DOCK_PAGE_BY_ID.has(page) ? page : "group-todo";
  if (!dotDockState.openIds.includes(target)) {
    dotDockState.openIds.push(target);
  }
  dotDockState.activeId = target;
  syncDotDockChrome();
}

function closeDotDockPage(page) {
  const idx = dotDockState.openIds.indexOf(page);
  if (idx < 0) return;
  dotDockState.openIds.splice(idx, 1);
  if (dotDockState.activeId === page) {
    dotDockState.activeId = dotDockState.openIds.length
      ? dotDockState.openIds[dotDockState.openIds.length - 1]
      : "";
  }
  syncDotDockChrome();
}

function showDotDockGuide() {
  dotDockState.activeId = "";
  syncDotDockChrome();
}

// setDotDockPage 保持既有跳转调用兼容，统一落入 openDotDockPage。
function setDotDockPage(page) {
  openDotDockPage(page);
}

// selectDotPanelDot 记录选中态并打开该 Dot 的独立 dots_message 会话：
// 若该 Dot 尚未启动（status !== "bound"），autoStart=true 时自动调用 DotStart 唤醒并绑定，
// 随后通过 resumeSessionFromList(sessionID, { keepLeftPage: true }) 在 Dots 形态内切换主对话区。
async function selectDotPanelDot(dot, { autoStart = true } = {}) {
  if (!dot?.id) return false;
  if (isDotPluginMissing(dot)) {
    redirectToFixMissingPlugin(dot);
    return false;
  }
  dotPanelSelectedID = String(dot.id);
  storageSet(DOT_SELECTED_STORAGE_KEY, dotPanelSelectedID);
  let targetDot = dot;
  let masterSessionID = String(targetDot?.master_session_ref?.session_id || "");
  // 若未绑定、缺少会话或索引缺失（master_state.missing），自动调用 DotStart 幂等建档并修复 SESSION_NOT_FOUND。
  if ((targetDot?.status !== "bound" || targetDot?.master_state?.missing || !masterSessionID) && autoStart) {
    try {
      const started = await invoke("DotStart", targetDot.id);
      if (started?.id) targetDot = started;
      masterSessionID = String(targetDot?.master_session_ref?.session_id || targetDot?.conversation_ref?.session_id || `s-${targetDot.id}`);
    } catch (error) {
      if (!String(error?.message || error || "").includes("SESSION_BUSY")) {
        showToast(error);
        void syncDotPanels(targetDot);
        return false;
      }
    }
  }
  if (!masterSessionID) {
    masterSessionID = String(targetDot?.conversation_ref?.session_id || `s-${targetDot.id}`);
  }
  if (dotHiddenChatIDs.delete(masterSessionID)) {
    saveStoredIDSet(DOT_HIDDEN_CHATS_KEY, dotHiddenChatIDs);
  }
  void syncDotPanels(targetDot);
  if (masterSessionID) {
    await resumeSessionFromList(masterSessionID, { keepLeftPage: true });
    return true;
  }
  return false;
}

// syncDotTaskStrip 把主区顶部的任务进程条对齐到"当前会话是不是某个 masteragent 的
// master 会话"：不是 → 收起；是 → 拉 DotBoard 渲染进程行。force 跳过节流（面板
// 变更后 / 用户点刷新）。它只做只读拉取，失败静默收起——进程条是读数，不弹 toast。
async function syncDotTaskStrip(force = false) {
  const strip = elements["dot-task-strip"];
  if (!strip) return;
  // client 在模块后段才装配（const，TDZ）：初始化期存储页 = Agent 时 refreshDotPanel
  // 会提前走进来——此处取不到会话就按"无会话"收起，绝不让读数条把面板加载炸掉。
  let sessionID = "";
  try {
    sessionID = client.current()?.session?.id || "";
  } catch {
    sessionID = "";
  }
  if (!sessionID) {
    strip.classList.add("hidden");
    strip.innerHTML = "";
    dotStripSessionID = "";
    return;
  }
  const sessionChanged = sessionID !== dotStripSessionID;
  if (!force && !sessionChanged && Date.now() - dotStripPulledAt < DOT_STRIP_PULL_INTERVAL_MS) {
    return;
  }
  let dots = dotPanelDots;
  if (!Array.isArray(dots) || dots.length === 0) {
    try {
      const res = await invoke("DotList");
      dots = dotPanelDots = Array.isArray(res?.dots) ? res.dots : [];
    } catch {
      strip.classList.add("hidden");
      return;
    }
  }
  let matchedChat = (dotUnifiedSessions || []).find(s => String(s?.session_id || "") === sessionID) || null;
  if (!matchedChat && sessionID.startsWith("cs-") && dots.length > 0) {
    // 冷启动尚未进入过 dots 页签时，按需查一次群聊归属以定位群主 Dot。
    for (const entry of dots) {
      if (!entry?.id) continue;
      try {
        const chats = await invoke("DotChatSessions", entry.id);
        if (Array.isArray(chats)) {
          matchedChat = chats.find(s => String(s?.session_id || "") === sessionID) || null;
          if (matchedChat) break;
        }
      } catch {}
    }
  }
  const dot = dots.find(entry => entry?.master_session_ref?.session_id === sessionID
    || entry?.conversation_ref?.session_id === sessionID
    || (entry?.id && sessionID === `s-${entry.id}`))
    ?? (matchedChat?.owner_dot_id ? dots.find(entry => entry?.id === matchedChat.owner_dot_id) : null)
    // 不是 master 本体：看它是不是某个 master 看板里的任务/worker 会话（跳进任务
    // 会话后进程条留住，显示所属 masteragent 的整体进程，本行高亮）。
    ?? dots.find(entry => boardOwnsSession(dotStripBoards.get(entry?.id || ""), sessionID));
  if (!dot) {
    strip.classList.add("hidden");
    strip.innerHTML = "";
    dotStripSessionID = sessionID;
    return;
  }
  try {
    const board = await invoke("DotBoard", dot.id);
    strip.innerHTML = renderDotTaskStrip(board, sessionID);
    strip.classList.remove("hidden");
    if (board?.board) dotStripBoards.set(dot.id, board);
    dotStripSessionID = sessionID;
    dotStripPulledAt = Date.now();
  } catch {
    // master 在但看板读不到（宿主未起等）：收起条，不挡会话区。
    strip.classList.add("hidden");
    strip.innerHTML = "";
  }
}

// boardOwnsSession 回答"这份看板里有没有这个会话"（work item 行 / worker 的当前
// 会话）。入参是 DotBoard 的**回执**（{dot, master, board}），取 .board 的投影面。
// 只读缓存，不触发拉取——归属判断永远比进程条本身便宜。
function boardOwnsSession(result, sessionID) {
  const board = result?.board;
  if (!board || !sessionID) return false;
  const items = Array.isArray(board.work_items) ? board.work_items : [];
  const members = Array.isArray(board.members) ? board.members : [];
  return items.some(item => item?.session_id === sessionID)
    || members.some(member => member?.current_session_id === sessionID);
}

function escapeHtmlText(value) {
  return String(value ?? "").replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
}

// renderDotCreateForm 是"新建 Dot"的内联表单（不新开 modal 壳：字段只有三个）。
function renderDotCreateForm() {
  return `<div id="dot-create-form" class="dot-create-form">
    <input id="dot-create-name" type="text" placeholder="名字（如 atlas，小写字母/数字/-/_）" aria-label="Dot 名字" />
    <input id="dot-create-plugin" type="text" placeholder="身份包（可空）" aria-label="身份包" />
    <input id="dot-create-project" type="text" placeholder="分组/项目（可空）" aria-label="项目 ID" />
    <div class="dot-create-actions">
      <button id="dot-create-submit" class="icon-button" type="button" title="创建">${icon("check", 14)}</button>
      <button id="dot-create-cancel" class="icon-button" type="button" title="取消">${icon("close", 14)}</button>
    </div>
  </div>`;
}

function renderDotBindForm(dotID) {
  return `<div class="dot-bind-form" data-bind-for="${escapeHtmlText(dotID)}">
    <input class="dot-bind-platform" type="text" placeholder="平台（telegram）" aria-label="平台" value="telegram" />
    <input class="dot-bind-chat" type="text" placeholder="chat id" aria-label="chat id" />
    <input class="dot-bind-title" type="text" placeholder="备注（可空）" aria-label="备注" />
    <div class="dot-create-actions">
      <button class="icon-button dot-bind-submit" type="button" title="绑定">${icon("check", 14)}</button>
      <button class="icon-button dot-bind-cancel" type="button" title="取消">${icon("close", 14)}</button>
    </div>
  </div>`;
}

function openDotCreateInStage() {
  dotPanelCreateOpen = true;
  if (document.documentElement.dataset.leftPage !== "contacts") {
    showLeftPage("contacts");
  }
  openDotOpsStage();
  openDotStageTab("create-dot", {
    kind: "create-dot",
    title: "新建 Dot",
    icon: "plus",
    payload: {}
  });
  document.getElementById("dot-create-name")?.focus();
}

elements["new-dot"]?.addEventListener("click", () => {
  openDotCreateInStage();
});

elements["new-contact-group"]?.addEventListener("click", () => {
  openDotChatCreateForm("group");
});

elements["dot-workbench-picker"]?.addEventListener("click", async event => {
  if (event.target?.closest?.("[data-dot-picker-new]")) {
    openDotCreateInStage();
    return;
  }
  const pill = event.target?.closest?.("[data-dot-picker-id]");
  const dotID = pill?.dataset?.dotPickerId || "";
  if (!dotID) return;
  const dot = (dotPanelDots || []).find(entry => String(entry?.id || "") === dotID);
  if (!dot) return;
  dotPanelSelectedID = dot.id;
  storageSet(DOT_SELECTED_STORAGE_KEY, dotPanelSelectedID);
  renderDotWorkbenchPicker(dotPanelDots || [], dotPanelSelectedID);
  await selectDotPanelDot(dot, { autoStart: true });
});

elements["dot-stage-tabs"]?.addEventListener("click", event => {
  const closeBtn = event.target?.closest?.("[data-dot-stage-close]");
  if (closeBtn) {
    event.stopPropagation();
    closeDotStageTab(closeBtn.dataset.dotStageClose || "");
    return;
  }
  const tab = event.target?.closest?.("[data-dot-stage-tab]");
  if (tab) activateDotStageTab(tab.dataset.dotStageTab || "");
});

elements["dot-stage-tabs"]?.addEventListener("keydown", event => {
  if (event.key !== "Enter" && event.key !== " ") return;
  const tab = event.target?.closest?.("[data-dot-stage-tab]");
  if (!tab) return;
  event.preventDefault();
  activateDotStageTab(tab.dataset.dotStageTab || "");
});

elements["dot-stage-guide-btn"]?.addEventListener("click", () => {
  showDotStageGuide();
});

elements["dot-stage-guide"]?.addEventListener("input", event => {
  const input = event.target?.closest?.("[data-dot-guide-search]");
  if (!input) return;
  dotStageState.guideQuery = String(input.value || "");
  applyDotStageGuideFilter();
});

elements["dot-stage-guide"]?.addEventListener("click", async event => {
  if (event.target?.closest?.("[data-dot-guide-clear]")) {
    dotStageState.guideQuery = "";
    const input = elements["dot-stage-guide"]?.querySelector?.("[data-dot-guide-search]");
    if (input) input.value = "";
    applyDotStageGuideFilter();
    input?.focus();
    return;
  }
  if (event.target?.closest?.("[data-dot-guide-expand='roles']")) {
    dotStageState.rolesExpanded = true;
    applyDotStageGuideFilter();
    return;
  }
  const actionBtn = event.target?.closest?.("[data-dot-guide-action]");
  if (actionBtn) {
    const action = actionBtn.dataset.dotGuideAction;
    if (action === "create-dot") openDotCreateInStage();
    else if (action === "create-role") openRoleInDotStage(null, { isCreating: true });
    else if (action === "create-group") openDotChatCreateForm("group");
    else if (action === "workbench") showLeftPage("dots");
    return;
  }
  const dotBtn = event.target?.closest?.("[data-dot-guide-dot]");
  if (dotBtn) {
    const dot = (dotPanelDots || []).find(d => String(d?.id || "") === (dotBtn.dataset.dotGuideDot || ""));
    if (dot) openDotInStage(dot);
    return;
  }
  const roleBtn = event.target?.closest?.("[data-dot-guide-role]");
  if (roleBtn) {
    openRoleInDotStage(roleBtn.dataset.dotGuideRole || "", { isCreating: false });
    return;
  }
  const groupBtn = event.target?.closest?.("[data-dot-guide-group]");
  if (groupBtn) {
    const sid = groupBtn.dataset.dotGuideGroup || "";
    if (!sid) return;
    if (dotHiddenChatIDs.delete(sid)) saveStoredIDSet(DOT_HIDDEN_CHATS_KEY, dotHiddenChatIDs);
    showLeftPage("dots");
    await resumeSessionFromList(sid, { keepLeftPage: true });
  }
});

elements["dot-view"]?.addEventListener("click", async event => {
  if (event.target?.closest?.("#dot-create-form")) return;
  const ptrBtn = event.target?.closest?.("[data-pointer-action]");
  if (ptrBtn) {
    if (ptrBtn.disabled) return;
    try {
      const ptrAction = ptrBtn.dataset.pointerAction;
      const ptrDotID = ptrBtn.dataset.dotId;
      const ptrSessionID = ptrBtn.dataset.sessionId;
      if (ptrAction === "end") {
        await invoke("DotSessionEnd", ptrDotID, ptrSessionID);
      } else if (ptrAction === "delete") {
        await invoke("DotSessionDelete", ptrDotID, ptrSessionID);
      }
      await refreshDotPanel();
    } catch (error) {
      showToast(error);
    }
    return;
  }
  const target = event.target?.closest?.("[data-dot-action], .dot-bind-submit, .dot-bind-cancel");
  const row = event.target?.closest?.("[data-dot-id]");
  if (!target) {
    // 联系人行体点击（微信联系人逻辑）：选中 Dot 并在中栏以可关闭页签展示完整运维资料卡；
    // 点击「发消息」或切回「会话」页签才进入聊天窗口。
    if (row) {
      const dot = (dotPanelDots || []).find(entry => entry?.id === row.dataset.dotId);
      if (dot) {
        openDotInStage(dot);
        await refreshDotPanel();
      }
    }
    return;
  }
  const dotID = target?.dataset?.dotId || row?.dataset?.dotId || "";
  try {
    // 旧「次级设置抽屉」的保存/绑定分支已删除：抽屉渲染件一并拆了（它的输入框 ID 与
    // 运维面板重复，而且 5 参 DotUpdate 会把逐项目路由清空）。设定与渠道的唯一入口
    // 是中栏「Dot 运维资料卡」（data-dot-ops-save / data-dot-ops-bind）。
    const action = target.dataset.dotAction;
    if (action === "open") {
      const dot = (dotPanelDots || []).find(entry => entry?.id === dotID);
      if (dot) {
        setDotsSubpage("chats");
        await selectDotPanelDot(dot, { autoStart: true });
      }
    } else if (action === "start") {
      const started = await invoke("DotStart", dotID);
      await selectDotPanelDot(started || { id: dotID, status: "bound", master_session_ref: { session_id: `s-${dotID}` } }, { autoStart: false });
    } else if (action === "stop") {
      await invoke("DotStop", dotID);
      showToast({ message: "master 已停止" });
    } else if (action === "delete") {
      const existingDot = (dotPanelDots || []).find(entry => entry?.id === dotID);
      if (existingDot?.status === "bound" || existingDot?.master_session_ref?.session_id) {
        try { await invoke("DotStop", dotID); } catch {}
      }
      await invoke("DotDelete", dotID);
      closeDotStageTab(`dot:${dotID}`);
      if (dotPanelSelectedID === dotID) {
        dotPanelSelectedID = "";
        storageSet(DOT_SELECTED_STORAGE_KEY, "");
      }
      await refreshDotPanel({ ensureActiveSession: true });
      return;
    } else if (action === "settings" || action === "bind") {
      const selected = (dotPanelDots || []).find(entry => entry?.id === dotID);
      if (selected && selected.id !== dotPanelSelectedID) {
        dotPanelSelectedID = selected.id;
        storageSet(DOT_SELECTED_STORAGE_KEY, dotPanelSelectedID);
      }
      setDotsSubpage("contacts");
      openDotOpsStage();
      await syncDotPanels(selected || (dotPanelDots || []).find(entry => entry?.id === dotPanelSelectedID) || null);
      document.getElementById("dot-custom-prompt-input")?.focus?.();
      return;
    } else if (action === "board") {
      // 任务运行看板（v26）：展开前先收起同行已有的展开面（再次点击 = 收起）。
      const existing = target.closest(".dot-row")?.nextElementSibling;
      if (existing?.classList?.contains("dot-board")) {
        existing.remove();
        return;
      }
      const board = await invoke("DotBoard", dotID);
      const pointers = await invoke("DotPointers", dotID).catch(() => []);
      target.closest(".dot-row")?.insertAdjacentHTML("afterend", renderDotBoard(board) + renderDotPointers(pointers, dotID));
      return;
    }

    await refreshDotPanel();
  } catch (error) {
    showToast(error);
  }
});

document.getElementById("dot-right-pointers")?.addEventListener("click", async event => {
  const ptrBtn = event.target?.closest?.("[data-pointer-action]");
  if (!ptrBtn || ptrBtn.disabled) return;
  try {
    const ptrAction = ptrBtn.dataset.pointerAction;
    const ptrDotID = ptrBtn.dataset.dotId;
    const ptrSessionID = ptrBtn.dataset.sessionId;
    if (ptrAction === "end") {
      await invoke("DotSessionEnd", ptrDotID, ptrSessionID);
    } else if (ptrAction === "delete") {
      await invoke("DotSessionDelete", ptrDotID, ptrSessionID);
    }
    await refreshDotPanel();
  } catch (error) {
    showToast(error);
  }
});

// 任务进程条（主区顶部）的交互：点击行/「↗ 会话」跳进该任务会话（同一套切换
// 骨架），⟳ 强制重拉（跳过 3s 节流）。行会随每次重拉重建，必须事件委托。
elements["dot-task-strip"]?.addEventListener("click", async event => {
  if (event.target?.closest?.("[data-strip-refresh]")) {
    await syncDotTaskStrip(true);
    return;
  }
  const jump = event.target?.closest?.("[data-jump-session]");
  const sessionID = jump?.getAttribute("data-jump-session") || "";
  if (sessionID) await resumeSessionFromList(sessionID, { keepLeftPage: true });
});

// 新建表单的提交走委托（表单本体随刷新重建，监听挂在面板容器上，closest 兼容点击 SVG 子节点）。
async function submitDotCreateForm() {
  try {
    const projects = collectDotRouteProjectsFromDOM();
    const spec = buildDotCreateSpec({
      name: document.getElementById("dot-create-name")?.value,
      plugin: document.getElementById("dot-create-plugin")?.value,
      project: projects[0]?.project_name || document.getElementById("dot-create-project")?.value || ""
    });
    if (!spec.name) throw new Error("名字不能为空");
    let created = await invoke("DotCreate", spec.name, spec.plugin, spec.projectID);
    if (created?.id && projects.length > 0) {
      created = await invoke("DotUpdate", created.id, spec.name, spec.plugin, "", "", projects);
    }
    dotPanelCreateOpen = false;
    if (created?.id) {
      dotPanelSelectedID = created.id;
      storageSet(DOT_SELECTED_STORAGE_KEY, dotPanelSelectedID);
      await selectDotPanelDot(created, { autoStart: true });
    }
    await refreshDotPanel();
  } catch (error) {
    showToast(error);
  }
}
elements["dot-section"]?.addEventListener("click", async event => {
  if (event.target?.closest?.("#dot-create-submit")) {
    await submitDotCreateForm();
  } else if (event.target?.closest?.("#dot-create-cancel")) {
    dotPanelCreateOpen = false;
    await refreshDotPanel();
  }
});
elements["dot-section"]?.addEventListener("keydown", async event => {
  if (event.key === "Enter" && event.target?.closest?.("#dot-create-form")) {
    event.preventDefault();
    await submitDotCreateForm();
  } else if (event.key === "Escape" && event.target?.closest?.("#dot-create-form")) {
    dotPanelCreateOpen = false;
    await refreshDotPanel();
  }
});

// ── v30 M4/D13 + D11：双形态分发的落点（IM 快速跳转 / 引用条 / 提示词优化卡 / K→Worker）──
//
// 判据全部在纯模块里（mode-keymap.js / dot-chat-shell.js / prompt-optimizer-card.js），
// 这里只做接线与 DOM 落点——和仓库其它接线层同一取向：不在这里写第二份判定。

function currentWorkspaceMode() {
  return document.documentElement.dataset.workspaceMode === "dots" ? MODE_DOTS : MODE_AGENT;
}

// openChatJump 是 dots 页 Ctrl+K 的落点：IM 快速跳转 = 落到 Dot 面板并聚焦点名列，
// 搜窗口/群/Dot 发起传唤都从这里进（工程命令面板不在 dots 页出现）。
function openChatJump() {
  showLeftPage("dots");
  void refreshDotPanel({ ensureActiveSession: false });
  const host = elements["dot-view"];
  if (!host) return;
  const focusable = host.querySelector("button, [tabindex]");
  if (focusable && typeof focusable.focus === "function") focusable.focus();
}

// renderMentionSuggestions 是 dots 页 `@` 的点名候选（Dot 名 + 公共职责名录；
// 成员表随 chat session 面接入时在此扩展——绝不掺入代码文件路径）。
function renderMentionSuggestions(query) {
  const needle = String(query || "").trim().toLowerCase();
  const dots = Array.isArray(dotPanelDots) ? dotPanelDots : [];
  const suggestions = dots
    .filter(dot => {
      if (!needle) return true;
      const name = String(dot.name || dot.id || "").toLowerCase();
      const summary = String(dot.routing_summary || "").toLowerCase();
      return name.includes(needle) || summary.includes(needle);
    })
    .map(dot => ({
      kind: "mention",
      text: String(dot.name || dot.id || ""),
      description: String(dot.routing_summary || dot.id || "").slice(0, 80)
    }));
  state.inlineSuggestions = suggestions.slice(0, 8);
  state.inlineSelected = 0;
  elements["inline-suggestions"].classList.toggle("hidden", state.inlineSuggestions.length === 0);
  renderSuggestionList(elements["inline-suggestions"], state.inlineSuggestions, 0, FILE_REF_TRIGGER, 8, "没有匹配的 Dot（到 Dots 面板新建或刷新）");
}

// acceptMentionReference 把光标处的 @词 换成 @名字（与文件引用同一套"只改这个词"的口径）。
function acceptMentionReference(name) {
  const value = elements.prompt.value;
  const cursor = elements.prompt.selectionStart ?? value.length;
  let start = cursor;
  while (start > 0 && !/\s/.test(value[start - 1])) start -= 1;
  const head = value.slice(0, start);
  const tail = value.slice(cursor);
  const insert = "@" + name + " ";
  elements.prompt.value = head + insert + tail;
  hideInlineSuggestions();
  markComposerEdited();
  resizePrompt();
  elements.prompt.focus();
  const next = head.length + insert.length;
  elements.prompt.setSelectionRange(next, next);
}

// ── 引用回复条（S20：dots 页 Ctrl+Shift+R 挂载；Esc 按关闭链清掉）──────────────
// 引用是"这一句在回答哪条消息"的锚：只存在于 IM 形态（工程页无引用条）。
// 数据面走 chat session 分片的 Quote 字段（M2 契约），这里只负责把锚挂上/清掉。
// 状态声明在初始化调用之前（见上方的「M4 追加区状态」块）：clearQuoteBar 被
// 模块顶层的 showLeftPage 间接调用，晚声明的 let/const 会落进暂时性死区。

function mountQuoteBar() {
  const bar = elements["composer-quote-bar"];
  if (!bar) return;
  if (!composerQuote) {
    bar.classList.add("hidden");
    bar.innerHTML = "";
    return;
  }
  bar.classList.remove("hidden");
  bar.innerHTML = `<span class="quote-bar-label">正在引用回复</span>
    <span class="quote-bar-sender">${escapeHtml(composerQuote.sender || "")}</span>
    <span class="quote-bar-summary">${escapeHtml(composerQuote.summary || "")}</span>
    <button type="button" class="icon-button" id="composer-quote-clear" title="取消引用" aria-label="取消引用">×</button>`;
}

function clearQuoteBar() {
  composerQuote = null;
  mountQuoteBar();
}

// quoteLatestMessage 取当前会话最后一条可见发言作引用锚（S20：气泡点按 `R` 同源）。
function quoteLatestMessage() {
  if (currentWorkspaceMode() !== MODE_DOTS) return;
  let messages = [];
  try {
    const snapshot = client?.current?.();
    messages = Array.isArray(snapshot?.conversation) ? snapshot.conversation : [];
  } catch (error) {
    messages = [];
  }
  const last = messages[messages.length - 1];
  if (!last) {
    showToast("当前会话还没有可引用的消息");
    return;
  }
  const text = String(last.text || last.content || "").replace(/\s+/g, " ").trim();
  composerQuote = {
    sender: String(last.role_name || last.role || ""),
    summary: text.length > 60 ? text.slice(0, 60) + "…" : text,
    messageID: String(last.id || last.message_id || "")
  };
  mountQuoteBar();
  elements.prompt?.focus?.();
}

elements["composer-quote-bar"]?.addEventListener("click", event => {
  if (event.target?.closest?.("#composer-quote-clear")) clearQuoteBar();
});

// ── 提示词优化卡（S17：三处目标共用一张卡，双栏可编辑，确认回填 / 取消恢复）────
// 同 composerQuote：声明在初始化调用之前（见「M4 追加区状态」块）。

// openPromptOptimizerCard 是三点入口共用的开卡动作：
//   - dot_system：Dot 面板的设定抽屉（目标 = 该 Dot 的 master 会话）；
//   - subagent_role：Role 运维页的提示词框；
//   - user_composer：主输入框草稿（当前会话）。
function openPromptOptimizerCard(target) {
  const draft = String(target.read?.() ?? "").trim();
  if (!draft) {
    showToast("先写一点内容再优化（空草稿没有可优化的东西）");
    return;
  }
  optimizerCardTarget = target;
  optimizerCardState = createOptimizerCardState({ targetKind: target.kind, original: draft });
  renderOptimizerCard();
  void requestPromptOptimization(draft);
}

function flushPromptOptimizeStreamDelta() {
  optimizerStreamTimer = null;
  if (!optimizerCardState || !optimizerStreamPendingText) return;
  const host = elements["prompt-optimizer-host"];
  const field = host?.querySelector?.('textarea[data-optimizer-field="optimized"]');
  if (field && !optimizerCardState.dirtyCard) {
    field.value = optimizerStreamPendingText;
    field.scrollTop = field.scrollHeight;
  }
}

function handlePromptOptimizeStreamDelta(payload) {
  if (!optimizerCardState || !payload) return;
  const streamID = String(payload.stream_id || "");
  const text = String(payload.text || "");
  if (!applyOptimizerStreamDelta(optimizerCardState, text, streamID)) return;
  optimizerStreamPendingText = optimizerCardState.optimized;
  if (optimizerStreamTimer === null) {
    optimizerStreamTimer = window.setTimeout(flushPromptOptimizeStreamDelta, 50);
  }
}

async function requestPromptOptimization(draft) {
  const target = optimizerCardTarget;
  if (!target || !optimizerCardState) return;
  const streamID = `opt-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
  optimizerCardState.streaming = true;
  optimizerCardState.streamID = streamID;
  optimizerCardState.dirtyCard = false;
  optimizerCardState.optimized = "";
  optimizerCardState.rationale = "";
  optimizerStreamPendingText = "";
  renderOptimizerCard();
  let result = null;
  try {
    const meta = { ...(target.contextMeta || {}), _stream_id: streamID };
    result = await invoke("OptimizePrompt", target.sessionID || currentActiveSessionID(), target.kind, draft, meta);
  } catch (error) {
    if (optimizerCardState && optimizerCardState.streamID === streamID) {
      optimizerCardState.streaming = false;
      renderOptimizerCard();
    }
    showToast(`优化失败：${error?.message || error}`);
    return;
  } finally {
    if (optimizerStreamTimer !== null) {
      window.clearTimeout(optimizerStreamTimer);
      optimizerStreamTimer = null;
    }
    optimizerStreamPendingText = "";
  }
  if (!result || !optimizerCardState || optimizerCardState.streamID !== streamID) return;
  applyOptimizerResult(optimizerCardState, result);
  renderOptimizerCard();
}

function renderOptimizerCard() {
  const host = elements["prompt-optimizer-host"];
  if (!host) return;
  if (!optimizerCardState) {
    host.classList.add("hidden");
    host.innerHTML = "";
    return;
  }
  host.classList.remove("hidden");
  host.innerHTML = renderPromptOptimizerCard(optimizerCardState);
}

function closeOptimizerCard() {
  optimizerCardState = null;
  optimizerCardTarget = null;
  renderOptimizerCard();
}

function handleOptimizerAction(action) {
  if (!optimizerCardState || !optimizerCardTarget) return;
  if (action === "optimize") {
    const draft = optimizerCardState.optimized || optimizerCardState.original;
    void requestPromptOptimization(draft);
    return;
  }
  if (action === "confirm") {
    const applied = confirmOptimizerCard(optimizerCardState);
    if (!applied) return;
    optimizerCardTarget.apply?.(applied.text);
    closeOptimizerCard();
    return;
  }
  if (action === "cancel") {
    const restored = cancelOptimizerCard(optimizerCardState);
    optimizerCardTarget.apply?.(restored.text);
    closeOptimizerCard();
    return;
  }
  if (action === "close") closeOptimizerCard();
}

elements["prompt-optimizer-host"]?.addEventListener("click", event => {
  const button = event.target?.closest?.("[data-optimizer-action]");
  if (button && optimizerCardState) handleOptimizerAction(button.dataset.optimizerAction);
});

// 双栏可编辑：input 委托把两侧的当前值写回状态（双向联动的唯一落点）。
elements["prompt-optimizer-host"]?.addEventListener("input", event => {
  const field = event.target?.dataset?.optimizerField;
  if (!field || !optimizerCardState) return;
  optimizerCardState[field] = event.target.value;
  optimizerCardState[field === "original" ? "dirtyOriginal" : "dirtyCard"] = true;
  const host = elements["prompt-optimizer-host"];
  const confirmButton = host?.querySelector?.('[data-optimizer-action="confirm"]');
  if (confirmButton) confirmButton.disabled = !String(optimizerCardState.optimized || "").trim();
});

// 三处入口的触发器（[data-optimize-prompt] = 目标词表值）。
document.addEventListener("click", event => {
  const trigger = event.target?.closest?.("[data-optimize-prompt]");
  if (!trigger) return;
  const kind = trigger.dataset.optimizePrompt || "user_composer";
  if (kind === "user_composer") {
    openPromptOptimizerCard({
      kind,
      sessionID: currentActiveSessionID(),
      read: () => elements.prompt?.value || "",
      apply: text => {
        elements.prompt.value = text;
        markComposerEdited();
        resizePrompt();
        elements.prompt.focus();
      }
    });
    return;
  }
  if (kind === "subagent_role") {
    const field = document.querySelector("#role-edit-prompt") || document.querySelector("[data-role-prompt-editor]");
    openPromptOptimizerCard({
      kind,
      sessionID: currentActiveSessionID(),
      read: () => field?.value || "",
      apply: text => {
        if (!field) return;
        field.value = text;
        field.dispatchEvent?.(new Event("input", { bubbles: true }));
      }
    });
    return;
  }
  if (kind === "dot_system") {
    const field = document.querySelector("#dot-custom-prompt-input") || document.querySelector("[data-dot-custom-prompt]");
    const dot = (dotPanelDots || []).find(item => item.id === dotPanelSelectedID) || null;
    openPromptOptimizerCard({
      kind,
      sessionID: String(dot?.master_session_ref?.session_id || dot?.conversation_ref?.session_id || currentActiveSessionID()),
      contextMeta: dot ? { route: String(dot.merged_routing_summary || dot.routing_summary || ""), name: String(dot.name || "") } : {},
      read: () => field?.value || dot?.custom_prompt || "",
      apply: text => {
        if (!field) return;
        field.value = text;
        field.dispatchEvent?.(new Event("input", { bubbles: true }));
      }
    });
  }
});

// 形态级快捷键：优化卡（Ctrl+Shift+P）/ 形态切换（Ctrl+Shift+M）/ 引用回复（Ctrl+Shift+R）。
document.addEventListener("keydown", event => {
  const routed = routeShortcut(event, currentWorkspaceMode());
  if (!routed) return;
  if (routed.action === KEYMAP_ACTIONS.optimizerCard) {
    event.preventDefault();
    openPromptOptimizerCard({
      kind: "user_composer",
      sessionID: currentActiveSessionID(),
      read: () => elements.prompt?.value || "",
      apply: text => {
        elements.prompt.value = text;
        markComposerEdited();
        resizePrompt();
        elements.prompt.focus();
      }
    });
    return;
  }
  if (routed.action === KEYMAP_ACTIONS.modeToggle) {
    event.preventDefault();
    showLeftPage(currentWorkspaceMode() === MODE_DOTS ? "tasks" : "dots");
    return;
  }
  if (routed.action === KEYMAP_ACTIONS.quoteReply) {
    event.preventDefault();
    quoteLatestMessage();
  }
});

// Esc 的形态化关闭链（S20）：优化卡先于引用条；只在 dots 页接管引用条那一格
// （其它格的既有处理各自保留）。
document.addEventListener("keydown", event => {
  if (event.key !== "Escape" || currentWorkspaceMode() !== MODE_DOTS) return;
  if (event.defaultPrevented) return;
  if (optimizerCardState) {
    event.preventDefault();
    handleOptimizerAction("cancel");
    return;
  }
  if (composerQuote) {
    event.preventDefault();
    clearQuoteBar();
  }
});

// ── K→Worker 跨态跳转（S19）：从 Dot 任务 KV 看板点开 Worker 工程会话时，
// 顶栏渲染返回面包屑；点返回切回 dots 形态并恢复原指令会话。
// 同 composerQuote：声明在初始化调用之前（见「M4 追加区状态」块）。

function renderWorkerJump() {
  const host = elements["worker-jump-host"];
  if (!host) return;
  const html = renderWorkerJumpBreadcrumb(workerJumpOrigin);
  if (!html) {
    host.classList.add("hidden");
    host.innerHTML = "";
    return;
  }
  host.classList.remove("hidden");
  host.innerHTML = html;
}

function jumpToWorkerSession(workerSessionID, origin) {
  workerJumpOrigin = origin || null;
  renderWorkerJump();
  showLeftPage("tasks");
  if (workerSessionID) void resumeSessionFromList(workerSessionID, { keepLeftPage: true });
}

document.addEventListener("click", event => {
  const jumpWorker = event.target?.closest?.("[data-jump-worker]");
  if (jumpWorker) {
    const summaryText = jumpWorker.dataset.jumpSummary || "";
    const keySessionID = jumpWorker.dataset.jumpKeySession || "";
    jumpToWorkerSession(jumpWorker.dataset.jumpWorker, keySessionID ? { keySessionID, summary: summaryText } : null);
    return;
  }
  const back = event.target?.closest?.("[data-worker-jump-back]");
  if (back) {
    const keySessionID = back.dataset.workerJumpBack || "";
    workerJumpOrigin = null;
    renderWorkerJump();
    showLeftPage("dots");
    if (keySessionID) void resumeSessionFromList(keySessionID, { keepLeftPage: true });
  }
});

// ── v30：Agent 工作台（微信通讯录 + IM 会话列表 + 中栏运维/建群）+ 右栏 #dot-dock ──
// 判据都在 dot-view.js 的纯函数里；这里只做事件委托与 invoke，不写第二份判定。

// 通讯录折叠分组（群聊 / 子代理 Role 默认收起，联系人 · Dots 默认展开）。
function bindContactsAccordion(toggleID, bodyID) {
  const toggle = elements[toggleID] || document.getElementById(toggleID);
  const body = elements[bodyID] || document.getElementById(bodyID);
  if (!toggle || !body) return;
  toggle.addEventListener("click", () => {
    const expanded = body.classList.toggle("hidden") === false;
    toggle.setAttribute("aria-expanded", String(expanded));
    toggle.closest(".contacts-accordion")?.classList.toggle("is-open", expanded);
  });
}
bindContactsAccordion("contacts-groups-toggle", "contacts-groups-list");
bindContactsAccordion("contacts-roles-toggle", "role-list");
bindContactsAccordion("contacts-dots-toggle", "dot-view");

elements["contacts-groups-list"]?.addEventListener("click", async event => {
  const btn = event.target?.closest?.("[data-contact-group]");
  const sessionID = btn?.dataset?.contactGroup || "";
  if (!sessionID) return;
  if (dotHiddenChatIDs.delete(sessionID)) saveStoredIDSet(DOT_HIDDEN_CHATS_KEY, dotHiddenChatIDs);
  showLeftPage("dots");
  await resumeSessionFromList(sessionID, { keepLeftPage: true });
});

elements["contacts-search"]?.addEventListener("input", event => {
  contactsSearchQuery = String(event.target?.value || "");
  renderFilteredContactsList(dotPanelDots || [], "—");
  const selectedDot = (dotPanelDots || []).find(d => d.id === dotPanelSelectedID) || (dotPanelDots || [])[0] || null;
  renderUnifiedDotWindows(selectedDot);
});

elements["dot-chat-search"]?.addEventListener("input", event => {
  dotChatSearchQuery = String(event.target?.value || "");
  const selectedDot = (dotPanelDots || []).find(d => d.id === dotPanelSelectedID) || (dotPanelDots || [])[0] || null;
  renderUnifiedDotWindows(selectedDot);
});

// 微信式右上角「+」下拉菜单（发起群聊 / 添加 Dot / 新建子代理 Role）。
function closeDotPlusMenu() {
  elements["dot-chat-plus-menu"]?.classList.add("hidden");
  elements["dot-chat-plus-btn"]?.setAttribute("aria-expanded", "false");
}
function closeDotContextMenu() {
  elements["dot-chat-context-menu"]?.classList.add("hidden");
  elements["contacts-context-menu"]?.classList.add("hidden");
}

elements["dot-chat-plus-btn"]?.addEventListener("click", event => {
  event.stopPropagation();
  closeDotContextMenu();
  const menu = elements["dot-chat-plus-menu"];
  if (!menu) return;
  const open = menu.classList.toggle("hidden") === false;
  elements["dot-chat-plus-btn"]?.setAttribute("aria-expanded", String(open));
});

elements["dot-chat-plus-menu"]?.addEventListener("click", event => {
  const item = event.target?.closest?.("[data-dot-plus-action]");
  if (!item) return;
  closeDotPlusMenu();
  const action = item.dataset.dotPlusAction;
  if (action === "group") {
    openDotChatCreateForm("group");
  } else if (action === "new-dot") {
    openDotCreateInStage();
  } else if (action === "new-role") {
    openRoleInDotStage(null, { isCreating: true });
  }
});

document.addEventListener("click", event => {
  if (!event.target?.closest?.(".wechat-plus-wrap")) closeDotPlusMenu();
  if (!event.target?.closest?.("#dot-chat-context-menu") && !event.target?.closest?.("#contacts-context-menu")) closeDotContextMenu();
});

// 联系人右键弹窗（发消息 / 启停 / 任务看板 / 运维资料 / 删除）。
elements["dot-view"]?.addEventListener("contextmenu", event => {
  const row = event.target?.closest?.(".dot-row[data-dot-id]");
  const menu = elements["contacts-context-menu"];
  if (!row || !menu) return;
  event.preventDefault();
  closeDotPlusMenu();
  const dotID = row.dataset.dotId || "";
  const dot = (dotPanelDots || []).find(entry => String(entry?.id || "") === dotID);
  if (!dot) return;
  menu.innerHTML = renderDotContactContextMenu(dot);
  menu.classList.remove("hidden");
  const rect = elements["left-page-contacts"]?.getBoundingClientRect?.() || { left: 0, top: 0 };
  const x = Math.max(6, Math.min(event.clientX - rect.left, (rect.width || 260) - 168));
  const y = Math.max(6, Math.min(event.clientY - rect.top, (rect.height || 480) - 200));
  menu.style.left = `${x}px`;
  menu.style.top = `${y}px`;
});

elements["contacts-context-menu"]?.addEventListener("click", async event => {
  const btn = event.target?.closest?.("[data-dot-action]");
  if (!btn) return;
  const action = btn.dataset.dotAction;
  const dotID = btn.dataset.dotId || "";
  closeDotContextMenu();
  if (!dotID) return;
  try {
    if (action === "open") {
      const dot = (dotPanelDots || []).find(entry => entry?.id === dotID);
      if (dot) {
        showLeftPage("dots");
        await selectDotPanelDot(dot, { autoStart: true });
      }
    } else if (action === "start") {
      await invoke("DotStart", dotID);
      showToast({ message: "Dot 已启动" });
      await refreshDotPanel();
    } else if (action === "stop") {
      await invoke("DotStop", dotID);
      showToast({ message: "master 已停止" });
      await refreshDotPanel();
    } else if (action === "settings") {
      const selected = (dotPanelDots || []).find(entry => entry?.id === dotID);
      if (selected) {
        openDotInStage(selected);
        await syncDotPanels(selected);
        document.getElementById("dot-custom-prompt-input")?.focus?.();
      }
    } else if (action === "board") {
      const row = elements["dot-view"]?.querySelector?.(`.dot-row[data-dot-id="${dotID}"]`);
      const existing = row?.nextElementSibling;
      if (existing?.classList?.contains("dot-board")) {
        existing.remove();
        return;
      }
      const board = await invoke("DotBoard", dotID);
      const pointers = await invoke("DotPointers", dotID).catch(() => []);
      row?.insertAdjacentHTML("afterend", renderDotBoard(board) + renderDotPointers(pointers, dotID));
    } else if (action === "delete") {
      const existingDot = (dotPanelDots || []).find(entry => entry?.id === dotID);
      if (existingDot?.status === "bound" || existingDot?.master_session_ref?.session_id) {
        try { await invoke("DotStop", dotID); } catch {}
      }
      await invoke("DotDelete", dotID);
      closeDotStageTab(`dot:${dotID}`);
      if (dotPanelSelectedID === dotID) {
        dotPanelSelectedID = "";
        storageSet(DOT_SELECTED_STORAGE_KEY, "");
      }
      await refreshDotPanel();
    }
  } catch (error) {
    showToast(error);
  }
});
document.addEventListener("keydown", event => {
  if (event.key === "Escape") {
    closeDotPlusMenu();
    closeDotContextMenu();
  }
});

// 运维资料卡 + 中栏新建 Dot / 发起群聊表单：统一事件委托。
elements["dot-ops"]?.addEventListener("click", async event => {
  if (event.target?.closest?.("#dot-create-submit")) {
    await submitDotCreateForm();
    closeDotStageTab("create-dot");
    if (document.documentElement.dataset.leftPage === "contacts") {
      const selected = (dotPanelDots || []).find(entry => entry?.id === dotPanelSelectedID) || (dotPanelDots || [])[0] || null;
      if (selected) openDotInStage(selected);
      await syncDotPanels(selected);
    }
    return;
  }
  if (event.target?.closest?.("#dot-create-cancel, [data-dot-create-cancel]")) {
    dotPanelCreateOpen = false;
    closeDotStageTab("create-dot");
    if (document.documentElement.dataset.leftPage === "dots") closeDotOpsStage();
    return;
  }
  if (event.target?.closest?.("[data-dot-chat-create-cancel]")) {
    dotPanelCreateOpen = false;
    closeDotStageTab("create-group");
    if (document.documentElement.dataset.leftPage === "dots") closeDotOpsStage();
    return;
  }
  if (event.target?.closest?.("[data-dot-ops-close]")) {
    if (dotStageState.activeId) closeDotStageTab(dotStageState.activeId);
    else showDotStageGuide();
    return;
  }
  const heroAction = event.target?.closest?.("[data-dot-action]");
  if (heroAction) {
    const action = heroAction.dataset.dotAction;
    const dotID = heroAction.dataset.dotId || dotPanelSelectedID || "";
    try {
      if (action === "open") {
        const dot = (dotPanelDots || []).find(entry => entry?.id === dotID);
        if (dot) {
          showLeftPage("dots");
          await selectDotPanelDot(dot, { autoStart: true });
        }
      } else if (action === "start") {
        await invoke("DotStart", dotID);
        showToast({ message: "Dot 已启动" });
        await refreshDotPanel();
      } else if (action === "stop") {
        await invoke("DotStop", dotID);
        showToast({ message: "master 已停止" });
        await refreshDotPanel();
      } else if (action === "delete") {
        const existingDot = (dotPanelDots || []).find(entry => entry?.id === dotID);
        if (existingDot?.status === "bound" || existingDot?.master_session_ref?.session_id) {
          try { await invoke("DotStop", dotID); } catch {}
        }
        await invoke("DotDelete", dotID);
        closeDotStageTab(`dot:${dotID}`);
        if (dotPanelSelectedID === dotID) {
          dotPanelSelectedID = "";
          storageSet(DOT_SELECTED_STORAGE_KEY, "");
        }
        await refreshDotPanel();
      }
    } catch (error) {
      showToast(error);
    }
    return;
  }
  const saveBtn = event.target?.closest?.("[data-dot-ops-save]");
  if (saveBtn) {
    const dotID = saveBtn.dataset.dotOpsSave || "";
    const dot = (dotPanelDots || []).find(entry => entry?.id === dotID) || {};
    const pluginSelect = document.getElementById("dot-ops-plugin-select");
    const selectedPlugin = pluginSelect ? String(pluginSelect.value || "") : String(dot.plugin || "");
    const customPrompt = document.getElementById("dot-custom-prompt-input")?.value || "";
    const summary = document.getElementById("dot-routing-summary-input")?.value || "";
    const projects = collectDotRouteProjectsFromDOM();
    try {
      await invoke("DotUpdate", dotID, String(dot.name || dotID), selectedPlugin, customPrompt, summary, projects);
      showToast({ message: "Dot 运维设定已保存（下次唤醒生效）" });
      await refreshDotPanel();
    } catch (error) {
      showToast(error);
    }
    return;
  }
  const addBtn = event.target?.closest?.("[data-dot-route-add]");
  if (addBtn) {
    openDotWorkspacePickerModal();
    return;
  }
  const removeBtn = event.target?.closest?.("[data-dot-route-remove]");
  if (removeBtn) {
    removeBtn.closest("[data-dot-route-row]")?.remove();
    return;
  }
  const bindBtn = event.target?.closest?.("[data-dot-ops-bind]");
  if (bindBtn) {
    const dotID = bindBtn.dataset.dotOpsBind || "";
    const host = bindBtn.closest(".dot-ops-channel");
    try {
      await invoke("DotBindChannel", dotID,
        String(host?.querySelector(".dot-bind-platform")?.value || "telegram"),
        String(host?.querySelector(".dot-bind-chat")?.value || ""),
        String(host?.querySelector(".dot-bind-title")?.value || ""));
      showToast({ message: "渠道绑定已保存" });
      await refreshDotPanel();
    } catch (error) {
      showToast(error);
    }
  }
});

function openDotWorkspacePickerModal() {
  const listHost = elements["dot-ws-picker-list"];
  if (listHost) {
    listHost.innerHTML = renderDotWorkspacePickerList(availableDotWorkspaces(), collectDotRouteProjectsFromDOM());
  }
  setModal("dot-workspace-picker-modal", true);
}

function closeDotWorkspacePickerModal() {
  setModal("dot-workspace-picker-modal", false);
}

elements["dot-ws-picker-close"]?.addEventListener("click", closeDotWorkspacePickerModal);

elements["dot-ws-picker-folder"]?.addEventListener("click", async () => {
  try {
    const dir = await invoke("PickDirectory");
    if (!dir) return;
    const inserted = appendDotRouteToDOM({
      project_name: newProjectNameFromPath(dir),
      root_path: dir,
      responsibility_note: ""
    });
    if (!inserted) {
      showToast({ message: "该工作区文件夹已在管辖列表中" });
      return;
    }
    closeDotWorkspacePickerModal();
  } catch (error) {
    showToast(error);
  }
});

// 与原生「选择文件夹…」走同一个 appendDotRouteToDOM（路径规范化与去重只有一份），
// 让 gui-web 构建也能在 Dot 项目管理里登记本地目录。
elements["dot-ws-picker-path-form"]?.addEventListener("submit", event => {
  event.preventDefault();
  const input = elements["dot-ws-picker-path-input"];
  const path = readProjectPathInput(input);
  if (!path) return;
  const inserted = appendDotRouteToDOM({
    project_name: newProjectNameFromPath(path),
    root_path: path,
    responsibility_note: ""
  });
  if (!inserted) {
    showToast({ message: "该工作区文件夹已在管辖列表中" });
    input?.focus?.();
    return;
  }
  clearProjectPathInput(input);
  closeDotWorkspacePickerModal();
});

elements["dot-ws-picker-list"]?.addEventListener("click", event => {
  const item = event.target?.closest?.("[data-dot-ws-pick-id]");
  if (!item || item.disabled) return;
  const wsID = String(item.dataset.dotWsPickId || "").trim();
  if (!wsID) return;
  const inserted = appendDotRouteToDOM({
    workspace_id: wsID,
    project_name: item.dataset.dotWsPickName || wsID,
    root_path: item.dataset.dotWsPickRoot || "",
    responsibility_note: ""
  });
  if (!inserted) {
    showToast({ message: "该工作区已在管辖列表中" });
    return;
  }
  closeDotWorkspacePickerModal();
});

elements["dot-ops"]?.addEventListener("keydown", async event => {
  if (event.key === "Enter" && event.target?.closest?.("#dot-create-form") && event.target?.tagName === "INPUT") {
    event.preventDefault();
    await submitDotCreateForm();
  } else if (event.key === "Escape" && event.target?.closest?.("#dot-create-form")) {
    dotPanelCreateOpen = false;
    const selected = (dotPanelDots || []).find(entry => entry?.id === dotPanelSelectedID) || (dotPanelDots || [])[0] || null;
    await syncDotPanels(selected);
  }
});

// ── Dot 运维资料卡双栏拖拽调宽 ──────────────────────────────────────
// 委托挂在 #dot-ops（跨 innerHTML 重渲染生效），比例写入根 CSS 变量并持久化；
// 全部常量收在 IIFE 内，不往追加区顶层泄 let/const（守 TDZ 门禁）。
(() => {
  const DOT_OPS_SPLIT_KEY = "seelex.dotOpsSplitRatio";
  const DOT_OPS_SPLIT_DEFAULT = 1.12 / 2.12;
  const DOT_OPS_COL_MIN_PX = 260;

  function clampDotOpsSplitRatio(ratio, grid) {
    const numeric = Number.isFinite(ratio) ? ratio : DOT_OPS_SPLIT_DEFAULT;
    const usable = grid ? (grid.getBoundingClientRect().width - 10) : 0;
    const minRatio = usable > DOT_OPS_COL_MIN_PX * 2 ? Math.max(0.24, DOT_OPS_COL_MIN_PX / usable) : 0.25;
    const maxRatio = 1 - minRatio;
    return Math.min(maxRatio, Math.max(minRatio, numeric));
  }

  function applyDotOpsSplitRatio(ratio, persist = true) {
    const clamped = Math.min(0.76, Math.max(0.24, Number.isFinite(ratio) ? ratio : DOT_OPS_SPLIT_DEFAULT));
    document.documentElement.style.setProperty("--dot-ops-left-fr", `${clamped.toFixed(4)}fr`);
    document.documentElement.style.setProperty("--dot-ops-right-fr", `${(1 - clamped).toFixed(4)}fr`);
    if (persist) storageSet(DOT_OPS_SPLIT_KEY, clamped.toFixed(4));
    return clamped;
  }

  function resetDotOpsSplitRatio() {
    document.documentElement.style.removeProperty("--dot-ops-left-fr");
    document.documentElement.style.removeProperty("--dot-ops-right-fr");
    storageSet(DOT_OPS_SPLIT_KEY, "");
  }

  function currentDotOpsSplitRatio() {
    const raw = parseFloat(document.documentElement.style.getPropertyValue("--dot-ops-left-fr"));
    return Number.isFinite(raw) && raw > 0 && raw < 1 ? raw : DOT_OPS_SPLIT_DEFAULT;
  }

  const saved = parseFloat(storageGet(DOT_OPS_SPLIT_KEY) || "");
  if (Number.isFinite(saved) && saved >= 0.24 && saved <= 0.76) {
    applyDotOpsSplitRatio(saved, false);
  }
  const host = elements["dot-ops"];
  if (!host) return;
  host.addEventListener("pointerdown", event => {
    if (event.button !== 0) return;
    const splitter = event.target?.closest?.("[data-dot-ops-splitter]");
    if (!splitter) return;
    const grid = splitter.closest(".dot-ops-grid");
    if (!grid) return;
    event.preventDefault();
    splitter.classList.add("is-dragging");
    document.body.classList.add("is-resizing-col");
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
    const move = moveEvent => {
      const rect = grid.getBoundingClientRect();
      const splitterW = splitter.getBoundingClientRect().width || 10;
      const usable = Math.max(1, rect.width - splitterW);
      const rawRatio = (moveEvent.clientX - rect.left - splitterW / 2) / usable;
      const ratio = applyDotOpsSplitRatio(clampDotOpsSplitRatio(rawRatio, grid), true);
      showResizePill(`${Math.round(usable * ratio)} px`, moveEvent.clientX, moveEvent.clientY);
    };
    const up = () => {
      splitter.classList.remove("is-dragging");
      document.body.classList.remove("is-resizing-col");
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
      hideResizePill();
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", up);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", up);
  });
  host.addEventListener("dblclick", event => {
    const splitter = event.target?.closest?.("[data-dot-ops-splitter]");
    if (!splitter) return;
    resetDotOpsSplitRatio();
    const rect = splitter.getBoundingClientRect();
    flashResizePill("默认比例", rect.left + rect.width / 2, rect.top + rect.height / 2);
  });
  host.addEventListener("keydown", event => {
    const splitter = event.target?.closest?.("[data-dot-ops-splitter]");
    if (!splitter || (event.key !== "ArrowLeft" && event.key !== "ArrowRight")) return;
    event.preventDefault();
    const grid = splitter.closest(".dot-ops-grid");
    const step = event.key === "ArrowLeft" ? -0.03 : 0.03;
    const ratio = applyDotOpsSplitRatio(clampDotOpsSplitRatio(currentDotOpsSplitRatio() + step, grid), true);
    const rect = splitter.getBoundingClientRect();
    flashResizePill(`${Math.round(ratio * 100)}% / ${Math.round((1 - ratio) * 100)}%`, rect.left + rect.width / 2, rect.top + rect.height / 2);
  });
})();

// 发起群聊：在中栏宽敞页面以可关闭页签渲染表单，不挤在狭小左侧栏。
function openDotChatCreateForm(kind) {
  const opsHost = document.getElementById("dot-ops");
  if (!opsHost) return;
  dotPanelCreateOpen = true;
  openDotOpsStage();
  openDotStageTab("create-group", {
    kind: "create-group",
    title: kind === "direct" ? "新建私聊" : "发起群聊",
    icon: "team",
    payload: { chatKind: kind || "group" }
  });
  opsHost.querySelector('input[name="title"]')?.focus();
}

elements["dot-ops"]?.addEventListener("submit", async event => {
  const form = event.target?.closest?.(".dot-chat-create-form");
  if (!form) return;
  event.preventDefault();
  const kind = form.dataset.chatCreateKind || "group";
  const ownerDotID = form.querySelector('[name="owner_dot_id"]')?.value || "";
  const title = form.querySelector('[name="title"]')?.value?.trim() || "";
  const coordinatorDotID = form.querySelector('[name="coordinator_dot_id"]')?.value || "";
  const memberDotIDs = Array.from(form.querySelectorAll('input[name="member_dot_ids"]:checked')).map(el => el.value);
  if (kind === "group" && ownerDotID && !memberDotIDs.includes(ownerDotID)) memberDotIDs.unshift(ownerDotID);
  if (coordinatorDotID && !memberDotIDs.includes(coordinatorDotID)) memberDotIDs.push(coordinatorDotID);
  try {
    const created = await invoke("DotChatCreate", ownerDotID, kind, title, coordinatorDotID, memberDotIDs);
    dotPanelCreateOpen = false;
    closeDotStageTab("create-group");
    closeDotOpsStage();
    const currentDot = (dotPanelDots || []).find(entry => entry?.id === dotPanelSelectedID) || (dotPanelDots || []).find(entry => entry?.id === ownerDotID);
    if (currentDot) await syncDotPanels(currentDot);
    if (created?.session_id) await resumeSessionFromList(created.session_id, { keepLeftPage: true });
  } catch (error) {
    showToast(error);
  }
});

async function handleDotChatActionClick(event) {
  const actionBtn = event.target?.closest?.("[data-chat-action]");
  if (!actionBtn) return false;
  if (actionBtn.disabled) return true;
  const action = actionBtn.dataset.chatAction;
  const sessionID = actionBtn.dataset.chatSession || "";
  const sessionMeta = dotUnifiedSessions.find(s => String(s?.session_id || "") === sessionID);
  const actorDotID = dotPanelSelectedID || String(sessionMeta?.owner_dot_id || "");
  if (!sessionID || !actorDotID) return true;
  try {
    if (action === "invite") {
      const targetDotID = window.prompt("输入要拉入群的 Dot ID（或名字）：", "");
      if (!targetDotID || !targetDotID.trim()) return true;
      const trimmed = targetDotID.trim();
      const matched = (dotPanelDots || []).find(d => d.id === trimmed || d.name === trimmed);
      await invoke("DotChatInvite", sessionID, actorDotID, matched ? matched.id : trimmed, "member");
    } else if (action === "leave") {
      await invoke("DotChatLeave", sessionID, actorDotID);
    } else if (action === "delete") {
      await invoke("DotChatDelete", sessionID, actorDotID);
    }
    const currentDot = (dotPanelDots || []).find(entry => entry?.id === dotPanelSelectedID);
    if (currentDot) await syncDotPanels(currentDot);
  } catch (error) {
    showToast(error);
  }
  return true;
}

// 会话列表右键弹窗（置顶 / 取消置顶 / 群管理 / 不显示）。
elements["dot-windows"]?.addEventListener("contextmenu", event => {
  const item = event.target?.closest?.(".dot-window-item[data-chat-session]");
  const menu = elements["dot-chat-context-menu"];
  if (!item || !menu) return;
  event.preventDefault();
  closeDotPlusMenu();
  const sid = item.dataset.chatSession || "";
  const session = dotUnifiedSessions.find(s => String(s?.session_id || "") === sid) || {
    session_id: sid,
    kind: item.dataset.chatKind || "direct",
    owner_dot_id: item.dataset.chatOwner || ""
  };
  const isOwner = !dotPanelSelectedID || String(session.owner_dot_id || "") === String(dotPanelSelectedID);
  menu.innerHTML = renderDotChatContextMenu(session, { isPinned: dotPinnedChatIDs.has(sid), isOwner });
  menu.classList.remove("hidden");
  const rect = elements["left-page-dots"]?.getBoundingClientRect?.() || { left: 0, top: 0 };
  const x = Math.max(6, Math.min(event.clientX - rect.left, (rect.width || 260) - 168));
  const y = Math.max(6, Math.min(event.clientY - rect.top, (rect.height || 480) - 180));
  menu.style.left = `${x}px`;
  menu.style.top = `${y}px`;
});

elements["dot-chat-context-menu"]?.addEventListener("click", async event => {
  const ctxBtn = event.target?.closest?.("[data-ctx-action]");
  if (ctxBtn) {
    const action = ctxBtn.dataset.ctxAction;
    const sid = ctxBtn.dataset.chatSession || "";
    closeDotContextMenu();
    if (!sid) return;
    if (action === "pin") {
      if (dotPinnedChatIDs.has(sid)) dotPinnedChatIDs.delete(sid);
      else dotPinnedChatIDs.add(sid);
      saveStoredIDSet(DOT_PINNED_CHATS_KEY, dotPinnedChatIDs);
    } else if (action === "hide") {
      dotHiddenChatIDs.add(sid);
      saveStoredIDSet(DOT_HIDDEN_CHATS_KEY, dotHiddenChatIDs);
    }
    const selectedDot = (dotPanelDots || []).find(d => d.id === dotPanelSelectedID) || (dotPanelDots || [])[0] || null;
    renderUnifiedDotWindows(selectedDot);
    return;
  }
  if (await handleDotChatActionClick(event)) {
    closeDotContextMenu();
  }
});

// 会话列表：点一行切到该会话（若是 1:1 私聊且对应 Dot 未启动/索引缺失，自动唤醒补建）。
elements["dot-windows"]?.addEventListener("click", async event => {
  if (await handleDotChatActionClick(event)) return;
  const row = event.target?.closest?.("[data-dot-window]");
  const sessionID = row?.dataset?.dotWindow || "";
  if (sessionID) {
    closeDotOpsStage();
    for (const item of elements["dot-windows"].querySelectorAll(".dot-window-item.is-active")) {
      item.classList.remove("is-active");
    }
    row.closest(".dot-window-item")?.classList.add("is-active");
    const ownerID = row.dataset.dotOwnerId || "";
    const ownerDot = ownerID ? (dotPanelDots || []).find(d => String(d.id) === ownerID) : null;
    if (ownerDot && isDotPluginMissing(ownerDot)) {
      redirectToFixMissingPlugin(ownerDot);
      return;
    }
    if (ownerDot) {
      if (ownerDot.id !== dotPanelSelectedID) {
        dotPanelSelectedID = ownerDot.id;
        storageSet(DOT_SELECTED_STORAGE_KEY, dotPanelSelectedID);
      }
      const headerHost = document.getElementById("dot-chat-header");
      if (headerHost) {
        const headerHtml = renderDotChatHeader({ dot: ownerDot, sessions: dotUnifiedSessions, activeSessionID: sessionID });
        headerHost.innerHTML = headerHtml;
        headerHost.classList.toggle("hidden", !headerHtml);
      }
      void syncDotPanels(ownerDot, { activeSessionID: sessionID });
    }
    const kind = row.closest(".dot-window-item")?.dataset?.chatKind || "";
    if (kind === "direct" && ownerDot && (ownerDot.status !== "bound" || ownerDot.master_state?.missing)) {
      await selectDotPanelDot(ownerDot, { autoStart: true });
      return;
    }
    await resumeSessionFromList(sessionID, { keepLeftPage: true });
  }
});

document.getElementById("dot-chat-header")?.addEventListener("click", async event => {
  const opsBtn = event.target?.closest?.("[data-chat-header-ops]");
  if (opsBtn) {
    const targetDot = (dotPanelDots || []).find(entry => entry?.id === opsBtn.dataset.chatHeaderOps) || null;
    if (targetDot) {
      dotPanelSelectedID = targetDot.id;
      showLeftPage("contacts");
      openDotInStage(targetDot);
    }
    return;
  }
  const refreshBtn = event.target?.closest?.("[data-chat-header-refresh]");
  if (refreshBtn) {
    await refreshDotPanel({ quiet: false });
    return;
  }
  await handleDotChatActionClick(event);
});

// 右栏看板动作键（Batch 3：running 派发单刹停 + blocked_permission 引导去会话确认）
document.getElementById("dot-dock")?.addEventListener("click", async event => {
  const cancelBtn = event.target?.closest?.("[data-dispatch-cancel]");
  if (cancelBtn) {
    const dispatchID = cancelBtn.dataset.dispatchCancel || "";
    const ownerDotID = cancelBtn.dataset.dispatchOwner || dotPanelSelectedID || "";
    if (!dispatchID || !ownerDotID) return;
    try {
      await invoke("DotCancelDispatch", ownerDotID, dispatchID);
      const currentDot = (dotPanelDots || []).find(entry => entry?.id === dotPanelSelectedID);
      if (currentDot) await syncDotPanels(currentDot);
    } catch (error) {
      showToast(error);
    }
    return;
  }
  const resumeBtn = event.target?.closest?.("[data-worker-resume-guide]");
  if (resumeBtn) {
    const keySession = resumeBtn.dataset.jumpKeySession || "";
    if (keySession) {
      await resumeSessionFromList(keySession, { keepLeftPage: true });
      showToast("已切回派发会话：请发送明确同意消息后，由管家携带该消息锚点提权续跑 Worker。");
    }
  }
});

document.getElementById("dot-run-dream")?.addEventListener("click", async () => {
  try {
    const currentDot = (dotPanelDots || []).find(entry => entry?.id === dotPanelSelectedID);
    const sessionID = client?.current?.()?.session?.id || currentDot?.master_session_ref?.session_id || (dotPanelSelectedID ? `s-${dotPanelSelectedID}` : "");
    if (!sessionID) {
      showToast("请先选中一个 Dot 会话再运行 Dream 巩固");
      return;
    }
    await invoke("SubmitToSession", sessionID, "/dream --scope=dot", []);
    showToast("已提交 /dream --scope=dot 巩固请求");
  } catch (error) {
    showToast(error);
  }
});

// 右栏 dot 五页签（可关闭 × + 起始引导 + 右端收起）：对齐 WorkerAgent right-pages。
elements["dot-dock-tabs"]?.addEventListener("click", event => {
  const closeBtn = event.target?.closest?.("[data-dot-dock-close]");
  if (closeBtn) {
    event.stopPropagation();
    closeDotDockPage(closeBtn.dataset.dotDockClose);
    return;
  }
  const tab = event.target?.closest?.("[data-dot-dock-page]");
  if (tab) openDotDockPage(tab.dataset.dotDockPage);
});
elements["dot-dock-tabs"]?.addEventListener("keydown", event => {
  if (event.key !== "Enter" && event.key !== " ") return;
  if (event.target?.closest?.("[data-dot-dock-close]")) return;
  const tab = event.target?.closest?.("[data-dot-dock-page]");
  if (!tab) return;
  event.preventDefault();
  openDotDockPage(tab.dataset.dotDockPage);
});
elements["dot-dock-guide-btn"]?.addEventListener("click", () => {
  showDotDockGuide();
});
elements["dot-dock-collapse-btn"]?.addEventListener("click", () => {
  togglePanel("right");
});
elements["dot-dock-guide"]?.addEventListener("input", event => {
  const input = event.target?.closest?.("[data-dot-dock-guide-search]");
  if (!input) return;
  dotDockState.guideQuery = String(input.value ?? "");
  applyDotDockGuideFilter();
});
elements["dot-dock-guide"]?.addEventListener("click", event => {
  if (event.target?.closest?.("[data-dot-dock-guide-clear]")) {
    dotDockState.guideQuery = "";
    const input = elements["dot-dock-guide"]?.querySelector?.("[data-dot-dock-guide-search]");
    if (input) {
      input.value = "";
      input.focus();
    }
    applyDotDockGuideFilter();
    return;
  }
  const row = event.target?.closest?.("[data-dot-dock-open]");
  if (row) openDotDockPage(row.dataset.dotDockOpen);
});
setDotDockPage("group-todo");
