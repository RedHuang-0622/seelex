// Tool presenters turn a completed tool result into a bounded, escaped view
// model for the conversation drawer. Presenters return data, never HTML; the
// trajectory inspector remains the only place that renders the raw IN/OUT JSON.

const presenters = new Map();

export function registerToolPresenter(name, presenter) {
  const key = normalizeToolName(name);
  if (!key || typeof presenter !== "function") return;
  presenters.set(key, presenter);
}

export function presentTool(tool = {}) {
  const presenter = presenters.get(normalizeToolName(tool?.name));
  return presenter ? presenter(tool) : null;
}

function normalizeToolName(name) {
  return String(name ?? "").trim().toLowerCase();
}

function parsed(value) {
  const text = String(value ?? "").trim();
  if (!text) return null;
  try {
    let value = JSON.parse(text);
    if (typeof value === "string" && /^[\[{]/.test(value.trim())) {
      try {
        value = JSON.parse(value);
      } catch {
        // A JSON-encoded plain string stays a string.
      }
    }
    return value;
  } catch {
    return text;
  }
}

function objectValue(value) {
  const parsedValue = parsed(value);
  return parsedValue && typeof parsedValue === "object" && !Array.isArray(parsedValue) ? parsedValue : null;
}

function scalarText(value) {
  if (value === undefined || value === null) return "";
  if (typeof value === "string") return value.trim();
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return "";
}

function inputObject(tool) {
  return objectValue(tool?.input) || {};
}

function resultText(tool) {
  const error = String(tool?.error || "").trim();
  if (error) return error;
  const value = parsed(tool?.output);
  if (typeof value === "string" || typeof value === "number" || typeof value === "boolean") {
    return String(value);
  }
  return String(tool?.output || "").trim();
}

function textPreview(text, maxChars = 720, maxLines = 8) {
  const source = String(text ?? "").trim();
  const lines = source ? source.split(/\r?\n/) : [];
  let preview = lines.slice(0, maxLines).join("\n");
  if (preview.length > maxChars) preview = preview.slice(0, maxChars);
  return {
    text: preview,
    lineCount: lines.length,
    charCount: source.length,
    truncated: preview.length < source.length || lines.length > maxLines,
  };
}

function simplePresenter({ title, summary, stats = [], details = [], preview = "" }) {
  return {
    title,
    summary: String(summary || "").trim(),
    stats: stats.filter(stat => scalarText(stat?.value)),
    details: details.filter(detail => scalarText(detail?.value)),
    preview: String(preview || "").trim(),
    checklist: [],
  };
}

registerToolPresenter("get_time", tool => {
  const value = resultText(tool);
  return simplePresenter({
    title: "时间",
    summary: value || "未返回时间",
  });
});

function todoPresenter(tool) {
  const result = objectValue(tool?.output);
  if (!result || !Array.isArray(result.items)) {
    return simplePresenter({
      title: "待办清单",
      summary: resultText(tool) || "暂无待办",
    });
  }
  const items = result.items.map(item => ({
    text: scalarText(item?.text),
    done: Boolean(item?.done),
  })).filter(item => item.text);
  const done = Number.isFinite(Number(result.done))
    ? Number(result.done)
    : items.filter(item => item.done).length;
  const total = Number.isFinite(Number(result.total)) ? Number(result.total) : items.length;
  return {
    title: "待办清单",
    summary: `${done}/${total} 已完成`,
    stats: [],
    details: [],
    checklist: items,
    preview: "",
  };
}

for (const name of ["todo_status", "todolist_status", "todo_init", "todolist_init", "todo_add", "todolist_add", "todo_done", "todolist_done"]) {
  registerToolPresenter(name, todoPresenter);
}

for (const name of ["task_add", "taskadd"]) {
  registerToolPresenter(name, tool => {
    const input = inputObject(tool);
    const result = objectValue(tool?.output) || {};
    const duplicate = result.duplicate === true;
    const taskID = scalarText(result.task_id);
    const status = scalarText(result.status);
    return simplePresenter({
      title: "任务登记",
      summary: scalarText(input.goal) || taskID || resultText(tool),
      stats: [
        { label: "任务 ID", value: taskID },
        { label: "状态", value: status },
        { label: "结果", value: duplicate ? "已存在" : result.created === true ? "已创建" : "" },
      ],
      details: [{ label: "说明", value: scalarText(result.hint) }],
    });
  });
}

registerToolPresenter("read_file", tool => {
  const input = inputObject(tool);
  const text = resultText(tool);
  const preview = textPreview(text);
  return simplePresenter({
    title: "读取文件",
    summary: scalarText(input.path || input.file_path) || text,
    stats: [
      { label: "行数", value: preview.lineCount ? `${preview.lineCount}` : "" },
      { label: "字符", value: preview.charCount ? `${preview.charCount}` : "" },
    ],
    preview: preview.text,
  });
});

registerToolPresenter("grep_search", tool => {
  const input = inputObject(tool);
  const text = resultText(tool);
  const preview = textPreview(text, 900, 10);
  return simplePresenter({
    title: "搜索",
    summary: scalarText(input.pattern || input.query) || preview.text,
    stats: [{ label: "匹配/输出行", value: preview.lineCount ? `${preview.lineCount}` : "" }],
    preview: preview.text,
  });
});

registerToolPresenter("glob", tool => {
  const input = inputObject(tool);
  const text = resultText(tool);
  const preview = textPreview(text, 900, 12);
  return simplePresenter({
    title: "查找文件",
    summary: scalarText(input.pattern || input.query) || preview.text,
    stats: [{ label: "结果行", value: preview.lineCount ? `${preview.lineCount}` : "" }],
    preview: preview.text,
  });
});

// A bash/bash_bg result may arrive as a structured envelope
// {env, execution_surface, exit_code, stdout, stderr}. The presenter renders the
// command, exit code and bounded stdout/stderr excerpts instead of letting the
// raw JSON object spill into the conversation preview.
const BASH_ENVELOPE_KEYS = ["env", "execution_surface", "exit_code", "stdout", "stderr"];

function bashEnvelope(tool) {
  const result = objectValue(tool?.output);
  if (result && BASH_ENVELOPE_KEYS.some(key => key in result)) return result;
  return null;
}

function streamPreview(label, text, maxChars = 480, maxLines = 5) {
  const value = scalarText(text);
  if (!value) return "";
  const preview = textPreview(value, maxChars, maxLines);
  return `${label}:\n${preview.text}`;
}

for (const name of ["bash", "bash_bg"]) {
  registerToolPresenter(name, tool => {
    const input = inputObject(tool);
    const title = name === "bash_bg" ? "后台命令" : "命令";
    const summary = scalarText(input.command || input.cmd);
    const envelope = bashEnvelope(tool);
    if (!envelope) {
      const text = resultText(tool);
      const preview = textPreview(text, 900, 10);
      return simplePresenter({
        title,
        summary,
        stats: [{ label: "输出行", value: preview.lineCount ? `${preview.lineCount}` : "" }],
        preview: preview.text,
      });
    }
    const exitRaw = envelope.exit_code;
    const failure = Number(exitRaw) !== 0;
    const failed = Boolean(tool?.error);
    const stdoutBlock = streamPreview("stdout", envelope.stdout);
    const stderrBlock = streamPreview("stderr", envelope.stderr);
    const errorBlock = streamPreview("调用错误", tool?.error);
    return simplePresenter({
      title: failure || failed ? `${title} · 失败` : title,
      summary,
      stats: [
        { label: "退出码", value: scalarText(exitRaw) || "未知" },
        { label: "执行面", value: scalarText(envelope.execution_surface || envelope.env) },
      ],
      details: [
        { label: "错误信息", value: String(tool?.error || "").trim().slice(0, 400) },
        { label: "标准错误", value: String(envelope.stderr || "").trim().slice(0, 400) },
      ],
      preview: [stderrBlock, stdoutBlock, errorBlock].filter(Boolean).join("\n"),
    });
  });
}

// read_batch / bg_manage / jobs_manage return a background job listing shaped
// {count, status, jobs: [{handle, kind, state, exit_code, summary, path}]}. The
// presenter renders a bounded job roster (handle · kind · state · summary) so
// the raw JSON envelope never lands in the conversation.
function jobLine(job) {
  const handle = scalarText(job?.handle);
  const kind = scalarText(job?.kind);
  const state = scalarText(job?.state);
  const exitPart = scalarText(job?.exit_code) ? `exit=${scalarText(job?.exit_code)}` : "";
  const tail = [scalarText(job?.path), scalarText(job?.summary)].filter(Boolean).join(" · ");
  const head = [handle || "匿名作业", kind, state, exitPart].filter(Boolean).join(" · ");
  return tail ? `${head} · ${tail}` : head;
}

function bgJobsPresenter(tool) {
  const input = inputObject(tool);
  const result = objectValue(tool?.output);
  const status = scalarText(result?.status);
  if (!result || !Array.isArray(result.jobs)) {
    return simplePresenter({
      title: "后台作业",
      summary: status ? `暂无作业列表 · ${status}` : "暂无作业列表",
      stats: result && scalarText(result.count) ? [{ label: "作业数", value: scalarText(result.count) }] : [],
    });
  }
  const lines = result.jobs.map(jobLine).filter(text => text.trim());
  const count = scalarText(result.count) || String(lines.length);
  const op = scalarText(input.op || input.action);
  return simplePresenter({
    title: "后台作业",
    summary: `作业 ${count} · ${status || "状态未知"}`,
    stats: [
      { label: "作业数", value: count },
      { label: "状态", value: status },
      { label: "操作", value: op },
    ],
    preview: textPreview(lines.join("\n"), 900, 10).text,
  });
}

for (const name of ["read_batch", "bg_manage", "fork_subagents", "jobs_manage"]) {
  registerToolPresenter(name, bgJobsPresenter);
}
