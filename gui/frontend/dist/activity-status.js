// activity-status.js — 对话区底部运行时活动状态的单一派生器（纯函数、零 DOM 依赖）。
//
// 设计目标（对齐 Antigravity 简洁英文状态条）：
//   按优先级从权威 Snapshot + 流式阶段 + 压缩进度派生单行简洁英文状态，不附带命令串、
//   文件路径、目标长文或二级补充论证：
//     1. 会话宿主确认（chat.activation_pending）→ "Starting session…"
//     2. 等待用户审批（snapshot.interaction）→ "Awaiting approval…"
//     3. 上下文压缩（compactionProgress.state === "running"）→ "Compacting context…" / "Async compacting…"
//     4. 正在执行工具 → "Running bash…" / "Reading file…" / "Editing file…" / "Searching…" / "Running N tools…"
//     5. 长任务 / 子代理 / 后台任务未完成 → "1 subagent running" / "N subagents running" / "1 background job running"
//     6. 终态失败（chat.error，无活跃后台工作时）
//     7. 流式正文 / 思考 / 等待模型首字 → "Generating…" / "Thinking…" / "Waiting…"
//
// 纯模块边界：不 import DOM、不持有全局状态；由 components.js / app.js 传入快照与
// 局部流式状态调用。代理树读数统一走 agent-tree-source.js（不在这里另遍历一棵树）。

import { ACTIVE_AGENT_TREE_STATUSES, agentTreeSourceOf, collectActiveAgentTreeSessions } from "./agent-tree-source.js";

const RUNNING_TOOL_STATUSES = new Set(["running", "pending", "in_progress", "executing", "starting"]);
const ACTIVE_BG_STATUSES = new Set(["running", "pending", "queued", "starting", "working", "doing", "in_progress", "retry"]);

function escapeHtml(text) {
  return String(text ?? "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function normalizeStatus(status) {
  return String(status ?? "").trim().toLowerCase();
}

function truncateText(text, maxChars = 44) {
  const clean = String(text ?? "").replace(/\s+/g, " ").trim();
  if (!clean) return "";
  if (clean.length <= maxChars) return clean;
  return `${clean.slice(0, Math.max(1, maxChars - 1))}…`;
}

// formatToolActivity 把一条运行中的 ToolCall 折成简洁英文动词短语，不拼接任何参数/文件名/命令串。
export function formatToolActivity(tool = {}) {
  const rawName = String(tool?.name || tool?.tool || "").trim();
  const name = rawName || "tool";
  const lower = name.toLowerCase();

  if (lower === "bash" || lower === "shell" || lower === "run_command" || lower === "exec" || lower === "terminal") {
    return "Running bash…";
  }
  if (lower === "read_file" || lower === "read" || lower === "view_file" || lower === "read_tool_result") {
    return "Reading file…";
  }
  if (lower === "write_file" || lower === "edit_file" || lower === "patch_file" || lower === "replace_file_content" || lower === "multi_replace_file_content" || lower === "write_to_file") {
    return "Editing file…";
  }
  if (lower === "grep" || lower === "grep_search" || lower === "search_files" || lower === "find_by_name" || lower === "list_dir" || lower === "ripgrep") {
    return "Searching…";
  }
  if (lower === "web_search" || lower === "search_web" || lower === "fetch_url" || lower === "read_url_content") {
    return "Searching web…";
  }
  return `Running ${name}…`;
}

// collectRunningTools 提取当前回合仍在执行中的工具列表。
// 仅扫描最后一条 user 消息之后的尾部回合消息（若没有 user 消息则扫描整段），
// 避免把历史旧消息中未收口的工具误报为当前执行中。
export function collectRunningTools(messages = [], options = {}) {
  if (options?.turnRunning === false) return [];
  const list = Array.isArray(messages) ? messages : [];
  let start = 0;
  for (let index = list.length - 1; index >= 0; index -= 1) {
    if (normalizeStatus(list[index]?.role) === "user") {
      start = index + 1;
      break;
    }
  }
  // 先收集已经配对 tool_result 或已进入终态的 tool.id，避免把已完成的
  // tool.started 原始行误判为仍在运行（与 components.buildConversationItems 同口径）。
  const settledIDs = new Set();
  for (let index = start; index < list.length; index += 1) {
    const message = list[index];
    if (!message || typeof message !== "object") continue;
    const isOutput = normalizeStatus(message.role) === "tool_result";
    const tools = [];
    if (message.tool) tools.push(message.tool);
    if (Array.isArray(message.tools)) tools.push(...message.tools);
    for (const tool of tools) {
      if (!tool || typeof tool !== "object") continue;
      const id = String(tool.id || "").trim();
      if (!id) continue;
      if (isOutput || !RUNNING_TOOL_STATUSES.has(normalizeStatus(tool.status))) {
        settledIDs.add(id);
      }
    }
  }
  const running = [];
  const seenIDs = new Set();
  for (let index = start; index < list.length; index += 1) {
    const message = list[index];
    if (!message || typeof message !== "object") continue;
    if (normalizeStatus(message.role) === "tool_result") continue;
    const tools = [];
    if (message.tool) tools.push(message.tool);
    if (Array.isArray(message.tools)) tools.push(...message.tools);
    for (const tool of tools) {
      if (!tool || typeof tool !== "object") continue;
      if (!RUNNING_TOOL_STATUSES.has(normalizeStatus(tool.status))) continue;
      const id = String(tool.id || "").trim();
      if (id) {
        if (settledIDs.has(id) || seenIDs.has(id)) continue;
        seenIDs.add(id);
      }
      running.push(tool);
    }
  }
  return running;
}

// collectActiveSubagents 从代理树数据源（agent-tree-source.js：hub
// `execution.subagent_list` 回执）与 runtime.work_table 收集当前会话仍在运行的
// 子代理，按 ID 去重。
export function collectActiveSubagents(snapshot = null, sessionID = "", runtime = null) {
  const sid = String(sessionID || "").trim();
  const effectiveRuntime = runtime || snapshot?.runtime || {};
  const seen = new Set();
  const active = [];

  function matchesSession(itemSessionID) {
    const owner = String(itemSessionID || "").trim();
    return !sid || !owner || owner === sid;
  }

  const tree = agentTreeSourceOf({
    session: snapshot?.session || { id: sid },
    sessions: Array.isArray(snapshot?.sessions) ? snapshot.sessions : [],
    runtime: effectiveRuntime
  });
  for (const node of collectActiveAgentTreeSessions(tree, { sessionID: sid })) {
    const id = String(node.sessionID || node.id || "").trim();
    const key = id || `tree:${active.length}`;
    if (!id || seen.has(key)) continue;
    seen.add(key);
    active.push({
      id,
      goal: truncateText(node.label || "", 40),
      status: normalizeStatus(node.status),
      source: "subagent_list"
    });
  }

  const workTable = Array.isArray(effectiveRuntime?.work_table) ? effectiveRuntime.work_table : [];
  for (const row of workTable) {
    if (!row || typeof row !== "object") continue;
    if (normalizeStatus(row.kind) !== "subagent" && normalizeStatus(row.phase) !== "subagent") continue;
    if (!ACTIVE_AGENT_TREE_STATUSES.has(normalizeStatus(row.status))) continue;
    if (!matchesSession(row.session_id)) continue;
    const id = String(row.source_id || row.id || "").replace(/^subagent:/, "").trim();
    const key = id || `wt:${active.length}`;
    if (seen.has(key)) continue;
    seen.add(key);
    active.push({
      id,
      goal: truncateText(row.task || row.description || "", 40),
      status: normalizeStatus(row.status),
      source: "work_table"
    });
  }

  return active;
}

// collectActiveBackgroundJobs 从 runtime.bg_jobs / background_jobs / async_runs
// 及 runtime.work_table（非 subagent 的活跃 task 行）收集仍在运行的后台任务。
export function collectActiveBackgroundJobs(runtime = {}, sessionID = "") {
  const sid = String(sessionID || "").trim();
  const seen = new Set();
  const active = [];

  function matchesSession(itemSessionID) {
    const owner = String(itemSessionID || "").trim();
    return !sid || !owner || owner === sid;
  }

  const directLists = [
    runtime?.bg_jobs,
    runtime?.background_jobs,
    runtime?.async_runs
  ];
  for (const list of directLists) {
    if (!Array.isArray(list)) continue;
    for (const job of list) {
      if (!job || typeof job !== "object") continue;
      const status = normalizeStatus(job.status || (job.running ? "running" : ""));
      if (!ACTIVE_BG_STATUSES.has(status)) continue;
      if (!matchesSession(job.session_id || job.main_session_id)) continue;
      const id = String(job.id || job.job_id || job.run_id || "").trim();
      const key = id || `bg:${active.length}`;
      if (seen.has(key)) continue;
      seen.add(key);
      active.push({
        id,
        tool: String(job.tool || job.kind || job.type || "").trim(),
        summary: truncateText(job.summary || job.command || job.task || job.label || "", 40),
        status
      });
    }
  }

  const workTable = Array.isArray(runtime?.work_table) ? runtime.work_table : [];
  for (const row of workTable) {
    if (!row || typeof row !== "object") continue;
    const kind = normalizeStatus(row.kind || row.phase);
    if (kind === "subagent" || kind === "todo") continue;
    if (!ACTIVE_BG_STATUSES.has(normalizeStatus(row.status))) continue;
    if (!matchesSession(row.session_id)) continue;
    const id = String(row.source_id || row.id || "").trim();
    const key = id || `wt-bg:${active.length}`;
    if (seen.has(key)) continue;
    seen.add(key);
    active.push({
      id,
      tool: kind === "task" ? "" : kind,
      summary: truncateText(row.task || row.description || "", 40),
      status: normalizeStatus(row.status)
    });
  }

  return active;
}

function formatCompactionStatus(compactionProgress) {
  if (!compactionProgress || compactionProgress.state !== "running") return null;
  const isAsync = Boolean(
    compactionProgress.async === true
    || compactionProgress.background === true
    || normalizeStatus(compactionProgress.origin) === "auto"
  );
  const index = Number(compactionProgress.index || 0);
  const total = Number(compactionProgress.total || 0);
  const badge = total > 0 && index > 0 ? `${index}/${total}` : "";
  return {
    active: true,
    kind: "compaction",
    phase: "waiting",
    label: isAsync ? "Async compacting…" : "Compacting context…",
    detail: "",
    badge
  };
}

function formatLongRunningStatus(subagents, bgJobs) {
  if (subagents.length === 0 && bgJobs.length === 0) return null;

  if (subagents.length > 0 && bgJobs.length > 0) {
    const subLabel = subagents.length === 1 ? "1 subagent" : `${subagents.length} subagents`;
    const bgLabel = bgJobs.length === 1 ? "1 background job" : `${bgJobs.length} background jobs`;
    return {
      active: true,
      kind: "subagent",
      phase: "waiting",
      label: `${subLabel}, ${bgLabel} running`,
      detail: "",
      badge: `${subagents.length} subagents · ${bgJobs.length} bg`
    };
  }

  if (subagents.length > 1) {
    return {
      active: true,
      kind: "subagent",
      phase: "waiting",
      label: `${subagents.length} subagents running`,
      detail: "",
      badge: `${subagents.length} subagents`
    };
  }

  if (subagents.length === 1) {
    return {
      active: true,
      kind: "subagent",
      phase: "waiting",
      label: "1 subagent running",
      detail: "",
      badge: "1 subagent"
    };
  }

  if (bgJobs.length > 1) {
    return {
      active: true,
      kind: "bg_job",
      phase: "waiting",
      label: `${bgJobs.length} background jobs running`,
      detail: "",
      badge: `${bgJobs.length} bg`
    };
  }

  return {
    active: true,
    kind: "bg_job",
    phase: "waiting",
    label: "1 background job running",
    detail: "",
    badge: "1 bg"
  };
}

function inspectTailAssistantTurn(messages = [], activeTurnID = "") {
  const list = Array.isArray(messages) ? messages : [];
  const turnID = String(activeTurnID || "").trim();
  let start = 0;
  for (let index = list.length - 1; index >= 0; index -= 1) {
    if (normalizeStatus(list[index]?.role) === "user") {
      start = index + 1;
      break;
    }
  }
  let hasContent = false;
  let hasReasoning = false;
  for (let index = list.length - 1; index >= start; index -= 1) {
    const message = list[index];
    if (!message || normalizeStatus(message.role) !== "assistant") continue;
    // 当前回合身份（chat.request_id）已知、且这条 assistant 消息明确属于另一回合时，
    // 它是上一轮的已完成回复，绝不能在新回合刚起跑时被误判为 "Generating…"。
    const msgTurnID = String(message.turn_id || "").trim();
    if (turnID !== "" && msgTurnID !== "" && msgTurnID !== turnID) continue;
    if (String(message.content || "").trim() !== "") {
      hasContent = true;
      break;
    }
    if (String(message.reasoning_content || message.thinking || "").trim() !== "") {
      hasReasoning = true;
    }
  }
  return { hasContent, hasReasoning };
}

// deriveActivityStatus 从权威快照与局部流式状态派生精细化运行时活动态。
export function deriveActivityStatus({
  snapshot = null,
  messages = null,
  chat = null,
  runtime = null,
  interaction = null,
  compactionProgress = null,
  streamPhase = "idle"
} = {}) {
  const effectiveChat = chat || snapshot?.chat || {};
  const effectiveRuntime = runtime || snapshot?.runtime || {};
  const effectiveMessages = Array.isArray(messages) ? messages : (snapshot?.conversation || []);
  const effectiveInteraction = interaction !== undefined && interaction !== null ? interaction : (snapshot?.interaction || null);
  const sessionID = String(snapshot?.session?.id || "").trim();

  const running = Boolean(effectiveChat.running);
  const activating = Boolean(effectiveChat.activation_pending);
  const submissionPending = Boolean(effectiveChat.submission_pending);
  const runningTools = collectRunningTools(effectiveMessages, { turnRunning: running });
  const activeSubagents = collectActiveSubagents(snapshot, sessionID, effectiveRuntime);
  const activeBgJobs = collectActiveBackgroundJobs(effectiveRuntime, sessionID);

  const counts = {
    subagents: activeSubagents.length,
    bgJobs: activeBgJobs.length,
    tools: runningTools.length,
    workItems: activeSubagents.length + activeBgJobs.length
  };

  // 1. 会话宿主确认优先于一切（冷启动握手阶段）
  if (activating) {
    return {
      active: true,
      kind: "activating",
      phase: "waiting",
      label: "Starting session…",
      detail: "",
      badge: "",
      counts
    };
  }

  // 2. 待处理用户审批 / 交互（阻塞推进，用户必须立即感知）
  const interactionMatchesSession = effectiveInteraction && (
    !sessionID || !effectiveInteraction.session_id || effectiveInteraction.session_id === sessionID
  );
  if (interactionMatchesSession) {
    return {
      active: true,
      kind: "approval",
      phase: "waiting",
      label: "Awaiting approval…",
      detail: "",
      badge: "approval",
      counts
    };
  }

  // 3. 活跃上下文压缩
  const compaction = formatCompactionStatus(compactionProgress);
  if (compaction) {
    return { ...compaction, counts };
  }

  // 4. 当前回合正在执行工具
  if (runningTools.length > 0) {
    const label = runningTools.length === 1
      ? formatToolActivity(runningTools[0])
      : `Running ${runningTools.length} tools…`;
    return {
      active: true,
      kind: "tool",
      phase: "waiting",
      label,
      detail: "",
      badge: runningTools.length > 1 ? `${runningTools.length} tools` : "",
      counts
    };
  }

  // 5. 长任务 / 子代理 / 后台任务未完成（即使主回合短暂空闲也清晰报出）
  const longRunning = formatLongRunningStatus(activeSubagents, activeBgJobs);
  if (longRunning) {
    return { ...longRunning, counts };
  }

  // 6. 终态错误（非运行、无活跃后台工作、chat.error 非空）
  const failure = !running ? String(effectiveChat.error || "").trim() : "";
  if (failure !== "") {
    return {
      active: true,
      kind: "error",
      phase: "error",
      label: failure,
      detail: "",
      badge: "",
      counts
    };
  }

  if (!running) {
    if (submissionPending) {
      return {
        active: true,
        kind: "waiting",
        phase: "waiting",
        label: "Waiting…",
        detail: "",
        badge: "",
        counts
      };
    }
    return {
      active: false,
      kind: "idle",
      phase: "idle",
      label: "",
      detail: "",
      badge: "",
      counts
    };
  }

  // 7. 主回合运行中：按尾部 assistant 消息区分「生成回复 / 思考 / 等待首字」
  const tail = inspectTailAssistantTurn(effectiveMessages, effectiveChat.request_id);
  if (tail.hasContent) {
    return {
      active: true,
      kind: "streaming",
      phase: "receiving",
      label: "Generating…",
      detail: "",
      badge: "",
      counts
    };
  }
  if (tail.hasReasoning || streamPhase === "receiving") {
    return {
      active: true,
      kind: "thinking",
      phase: "receiving",
      label: "Thinking…",
      detail: "",
      badge: "",
      counts
    };
  }
  return {
    active: true,
    kind: "waiting",
    phase: "waiting",
    label: "Waiting…",
    detail: "",
    badge: "",
    counts
  };
}

// renderActivityBanner 把 ActivityStatus 渲染为与 components.js 同结构的 HTML 片段。
export function renderActivityBanner(status) {
  if (!status || !status.active || !status.label) return "";
  if (status.kind === "error") {
    return `<section class="runtime-activity is-error" role="alert" data-motion-purpose="feedback" data-motion-trigger="state-change" data-activity-kind="error">
      <strong class="runtime-activity-copy runtime-activity-error">${escapeHtml(status.label)}</strong>
    </section>`;
  }
  const titleAttr = status.detail ? ` title="${escapeHtml(status.detail)}"` : "";
  const detailMarkup = status.detail
    ? `<span class="runtime-activity-detail">${escapeHtml(status.detail)}</span>`
    : "";
  return `<section class="runtime-activity" role="status" aria-live="polite" aria-busy="true" data-motion-purpose="feedback" data-motion-trigger="state-change" data-motion-phase="${escapeHtml(status.phase || "waiting")}" data-activity-kind="${escapeHtml(status.kind || "waiting")}"${titleAttr}>
    <strong class="runtime-activity-copy loading-shimmer" data-shimmer-text="${escapeHtml(status.label)}">${escapeHtml(status.label)}</strong>${detailMarkup}
  </section>`;
}
