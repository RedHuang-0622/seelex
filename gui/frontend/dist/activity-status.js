// activity-status.js — 对话区底部运行时活动状态的单一派生器（纯函数、零 DOM 依赖）。
//
// 设计目标（对齐 Antigravity 精细化状态条）：
//   彻底取代原先写死的 "Loading…" / "Loading tool…" 二元文案，按优先级从权威
//   Snapshot + 流式阶段 + 压缩进度派生人类可读、可行动的实时状态：
//     1. 终态失败（chat.error，无活跃后台工作时）
//     2. 会话宿主确认（chat.activation_pending）
//     3. 等待用户审批（snapshot.interaction）
//     4. 上下文压缩（compactionProgress.state === "running"）
//     5. 正在执行工具（带工具动词与参数摘要，如 "正在执行 bash · go test ./..."）
//     6. 长任务 / 子代理 / 后台任务未完成（如 "4 个子代理运行中"、"2 个后台任务运行中 (bash)"）
//     7. 流式正文 / 思考 / 等待模型首字（"正在生成回复…" / "正在思考…" / "等待模型首字…"）
//
// 纯模块边界：不 import DOM、不持有全局状态；由 components.js / app.js 传入快照与
// 局部流式状态调用。

const RUNNING_TOOL_STATUSES = new Set(["running", "pending", "in_progress", "executing", "starting"]);
const ACTIVE_SUBAGENT_STATUSES = new Set(["running", "pending", "queued", "starting", "working", "doing", "in_progress", "retry"]);
const ACTIVE_BG_STATUSES = new Set(["running", "pending", "queued", "starting", "working", "doing", "in_progress", "retry"]);

const COMPACTION_GATE_LABELS = {
  judge: "判定是否需要压缩",
  assemble: "装配压缩上下文",
  replace: "替换 provider 历史",
  index: "推帧进压缩栈",
  frame: "渲染 checkpoint 帧",
  store: "帧正文落盘",
  record: "写压缩记录"
};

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

function basenameOf(filePath) {
  const clean = String(filePath ?? "").trim().replace(/[\\/]+$/, "");
  if (!clean) return "";
  const parts = clean.split(/[\\/]/);
  return parts[parts.length - 1] || clean;
}

function parseJSONObject(raw) {
  if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw;
  const text = String(raw ?? "").trim();
  if (!text || (!text.startsWith("{") && !text.startsWith("["))) return null;
  try {
    const parsed = JSON.parse(text);
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : null;
  } catch {
    return null;
  }
}

function firstStringField(obj, keys) {
  if (!obj || typeof obj !== "object") return "";
  for (const key of keys) {
    const value = obj[key];
    if (typeof value === "string" && value.trim() !== "") return value.trim();
  }
  return "";
}

// formatToolActivity 把一条运行中的 ToolCall 折成精简动词 + 摘要。
// 例如：
//   bash + {"command":"go test ./..."}  → "正在执行 bash · go test ./..."
//   read_file + {"path":"docs/README.md"} → "正在读取 README.md"
//   edit_file + {"file_path":"a/b.go"}  → "正在编辑 b.go"
export function formatToolActivity(tool = {}) {
  const rawName = String(tool?.name || tool?.tool || "").trim();
  const name = rawName || "tool";
  const lower = name.toLowerCase();
  const args = parseJSONObject(tool?.arguments ?? tool?.input ?? tool?.args);

  if (lower === "read_file" || lower === "read" || lower === "view_file" || lower === "read_tool_result") {
    const target = basenameOf(firstStringField(args, ["path", "file_path", "target_file", "filename", "result_ref"]));
    return target ? `正在读取 ${truncateText(target, 36)}` : `正在读取文件`;
  }
  if (lower === "write_file" || lower === "edit_file" || lower === "patch_file" || lower === "replace_file_content" || lower === "multi_replace_file_content" || lower === "write_to_file") {
    const target = basenameOf(firstStringField(args, ["path", "file_path", "target_file", "filename"]));
    return target ? `正在编辑 ${truncateText(target, 36)}` : `正在编辑文件`;
  }
  if (lower === "grep" || lower === "grep_search" || lower === "search_files" || lower === "find_by_name" || lower === "list_dir" || lower === "ripgrep") {
    const query = firstStringField(args, ["query", "pattern", "regex", "path", "search_path", "directory"]);
    return query ? `正在搜索 ${truncateText(query, 36)}` : `正在搜索代码`;
  }
  if (lower === "bash" || lower === "shell" || lower === "run_command" || lower === "exec" || lower === "terminal") {
    const cmd = firstStringField(args, ["command", "cmd", "command_line", "CommandLine", "script"]);
    return cmd ? `正在执行 ${name} · ${truncateText(cmd, 40)}` : `正在执行 ${name}`;
  }
  if (lower === "web_search" || lower === "search_web" || lower === "fetch_url" || lower === "read_url_content") {
    const target = firstStringField(args, ["query", "url"]);
    return target ? `正在检索 ${truncateText(target, 36)}` : `正在检索网络`;
  }

  const hint = firstStringField(args, ["command", "cmd", "path", "file_path", "query", "pattern", "goal", "task", "name", "url"]);
  if (hint) {
    return `正在执行 ${name} · ${truncateText(hint, 36)}`;
  }
  return `正在执行 ${name}`;
}

// collectRunningTools 提取当前回合仍在执行中的工具列表。
// 仅扫描最后一条 user 消息之后的尾部回合消息（若没有 user 消息则扫描整段），
// 避免把历史旧消息中未收口的工具误报为当前执行中。
export function collectRunningTools(messages = []) {
  const list = Array.isArray(messages) ? messages : [];
  let start = 0;
  for (let index = list.length - 1; index >= 0; index -= 1) {
    if (normalizeStatus(list[index]?.role) === "user") {
      start = index + 1;
      break;
    }
  }
  const running = [];
  for (let index = start; index < list.length; index -= -1) {
    const message = list[index];
    if (!message || typeof message !== "object") continue;
    if (message.tool && RUNNING_TOOL_STATUSES.has(normalizeStatus(message.tool.status))) {
      running.push(message.tool);
    }
    if (Array.isArray(message.tools)) {
      for (const tool of message.tools) {
        if (tool && RUNNING_TOOL_STATUSES.has(normalizeStatus(tool.status))) {
          running.push(tool);
        }
      }
    }
  }
  return running;
}

// collectActiveSubagents 从 runtime.subagent_tree（递归）与 runtime.work_table
// 收集当前会话仍在运行中的子代理，按 ID 去重。
export function collectActiveSubagents(runtime = {}, sessionID = "") {
  const sid = String(sessionID || "").trim();
  const seen = new Set();
  const active = [];

  function matchesSession(itemSessionID) {
    const owner = String(itemSessionID || "").trim();
    return !sid || !owner || owner === sid;
  }

  function walkTree(nodes) {
    if (!Array.isArray(nodes)) return;
    for (const node of nodes) {
      if (!node || typeof node !== "object") continue;
      if (ACTIVE_SUBAGENT_STATUSES.has(normalizeStatus(node.status)) && matchesSession(node.main_session_id)) {
        const id = String(node.id || node.session_id || "").trim();
        const key = id || `tree:${active.length}`;
        if (!seen.has(key)) {
          seen.add(key);
          active.push({
            id,
            goal: truncateText(node.goal || node.context?.goal || node.summary || "", 40),
            status: normalizeStatus(node.status),
            source: "subagent_tree"
          });
        }
      }
      if (Array.isArray(node.children) && node.children.length > 0) {
        walkTree(node.children);
      }
    }
  }

  walkTree(runtime?.subagent_tree);

  const workTable = Array.isArray(runtime?.work_table) ? runtime.work_table : [];
  for (const row of workTable) {
    if (!row || typeof row !== "object") continue;
    if (normalizeStatus(row.kind) !== "subagent" && normalizeStatus(row.phase) !== "subagent") continue;
    if (!ACTIVE_SUBAGENT_STATUSES.has(normalizeStatus(row.status))) continue;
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
  const base = isAsync ? "后台异步压缩中" : "正在压缩上下文";
  const gateKey = String(compactionProgress.gate || "").trim();
  const gateText = gateKey ? (COMPACTION_GATE_LABELS[gateKey] || gateKey) : "";
  const index = Number(compactionProgress.index || 0);
  const total = Number(compactionProgress.total || 0);
  const badge = total > 0 && index > 0 ? `${index}/${total}` : "";
  const label = gateText ? `${base} · ${gateText}` : `${base}…`;
  return {
    active: true,
    kind: "compaction",
    phase: "waiting",
    label,
    detail: String(compactionProgress.detail || "").trim(),
    badge
  };
}

function formatLongRunningStatus(subagents, bgJobs) {
  if (subagents.length === 0 && bgJobs.length === 0) return null;

  if (subagents.length > 0 && bgJobs.length > 0) {
    return {
      active: true,
      kind: "subagent",
      phase: "waiting",
      label: `${subagents.length} 个子代理、${bgJobs.length} 个后台任务运行中`,
      detail: subagents.map(item => item.goal).filter(Boolean).slice(0, 2).join("；"),
      badge: `${subagents.length} subagents · ${bgJobs.length} bg`
    };
  }

  if (subagents.length > 1) {
    return {
      active: true,
      kind: "subagent",
      phase: "waiting",
      label: `${subagents.length} 个子代理运行中`,
      detail: subagents.map(item => item.goal).filter(Boolean).slice(0, 3).join("；"),
      badge: `${subagents.length} subagents`
    };
  }

  if (subagents.length === 1) {
    const goal = subagents[0].goal;
    return {
      active: true,
      kind: "subagent",
      phase: "waiting",
      label: goal ? `等待 1 个子代理完成 · ${goal}` : "1 个子代理运行中",
      detail: goal,
      badge: "1 subagent"
    };
  }

  const toolNames = Array.from(new Set(bgJobs.map(item => item.tool).filter(Boolean)));
  const toolSuffix = toolNames.length > 0 ? ` (${toolNames.slice(0, 2).join(", ")})` : "";
  if (bgJobs.length > 1) {
    return {
      active: true,
      kind: "bg_job",
      phase: "waiting",
      label: `${bgJobs.length} 个后台任务运行中${toolSuffix}`,
      detail: bgJobs.map(item => item.summary).filter(Boolean).slice(0, 2).join("；"),
      badge: `${bgJobs.length} bg`
    };
  }

  const summary = bgJobs[0].summary;
  return {
    active: true,
    kind: "bg_job",
    phase: "waiting",
    label: summary ? `1 个后台任务运行中${toolSuffix} · ${summary}` : `1 个后台任务运行中${toolSuffix}`,
    detail: summary,
    badge: "1 bg"
  };
}

function inspectTailAssistantTurn(messages = []) {
  const list = Array.isArray(messages) ? messages : [];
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
  const runningTools = collectRunningTools(effectiveMessages);
  const activeSubagents = collectActiveSubagents(effectiveRuntime, sessionID);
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
      label: "正在确认会话宿主…",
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
    const target = truncateText(effectiveInteraction.tool_name || effectiveInteraction.title || "", 32);
    return {
      active: true,
      kind: "approval",
      phase: "waiting",
      label: target ? `等待用户审批 · ${target}` : "等待用户审批…",
      detail: truncateText(effectiveInteraction.question || effectiveInteraction.preview || "", 60),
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
    let label = "";
    let detail = "";
    if (runningTools.length === 1) {
      label = formatToolActivity(runningTools[0]);
    } else {
      const names = runningTools.map(item => String(item?.name || "tool")).slice(0, 2).join(", ");
      const suffix = runningTools.length > 2 ? "…" : "";
      label = `正在并行执行 ${runningTools.length} 个工具 · ${names}${suffix}`;
    }
    if (activeSubagents.length > 0) {
      detail = `${activeSubagents.length} 个子代理运行中`;
    } else if (activeBgJobs.length > 0) {
      detail = `${activeBgJobs.length} 个后台任务运行中`;
    }
    return {
      active: true,
      kind: "tool",
      phase: "waiting",
      label,
      detail,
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
  const tail = inspectTailAssistantTurn(effectiveMessages);
  if (tail.hasContent) {
    return {
      active: true,
      kind: "streaming",
      phase: "receiving",
      label: "正在生成回复…",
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
      label: "正在思考…",
      detail: "",
      badge: "",
      counts
    };
  }
  return {
    active: true,
    kind: "waiting",
    phase: "waiting",
    label: "等待模型首字…",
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
