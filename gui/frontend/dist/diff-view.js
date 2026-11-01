// diff-view.js ── 「只读 unified diff」的**唯一**渲染实现（HITL 证据面 H1）。
//
// 生态位：审批卡与 review chip 共用这一条通道与这一个渲染器。两处**只有落点不同**
// （卡片内联 / 改动弹层），不各写一套渲染——两套 diff 渲染的结果就是两种行高、
// 两种截断提示、两种"+/-"配色，人得学两遍。
//
// 数据源（唯一）：Bridge.WorkspaceDiff → contract/dto/gitdiff.go 的
// WorkspaceDiffResult（`diffs[] / filtered / truncated / error`）。
// 三条与后端同口径的展示纪律：
//   1. **不重写正文**：text 是 git 原样输出，这里只按行首字符分派 CSS 类，不改字节；
//   2. **过滤不静默**：filtered>0 时显式说「另有 N 条未展示（敏感路径或工作区之外）」；
//   3. **截断显式**：任一文件 truncated 时逐条标出，不让人把半截补丁当全貌。
//
// 纯函数（不碰 DOM / Bridge），便于 node --test 直接测。

import { escapeHtml } from "./components.js";

// DIFF_ORIGIN_LABELS：基准词表（后端 dto.DiffOrigin* → 人话）。基准必须说清——
// "看 diff 却不知道在跟谁比"等于没看。
const DIFF_ORIGIN_LABELS = {
  head: "相对上次提交",
  index: "仓库还没有提交（暂存区基准）",
  untracked: "未跟踪文件（与空文件比）"
};

// normalizeDiffResult 归一化一次拉取结果（防御畸形载荷：非对象 → 空视图；diffs
// 非数组 → []；缺 path 的条目丢弃；计数取有限非负整数）。
export function normalizeDiffResult(result) {
  if (!result || typeof result !== "object" || Array.isArray(result)) {
    return emptyView("");
  }
  const diffs = (Array.isArray(result.diffs) ? result.diffs : [])
    .map(normalizeDiffFile)
    .filter(Boolean);
  return {
    diffs,
    filtered: finiteCount(result.filtered),
    truncated: Boolean(result.truncated),
    limitLines: finiteCount(result.limit_lines),
    limitBytes: finiteCount(result.limit_bytes),
    error: textValue(result.error)
  };
}

function normalizeDiffFile(item) {
  if (!item || typeof item !== "object" || Array.isArray(item)) return null;
  const path = textValue(item.path);
  if (!path) return null;
  return {
    path,
    oldPath: textValue(item.old_path),
    origin: textValue(item.origin),
    text: textValue(item.text),
    lines: finiteCount(item.lines),
    bytes: finiteCount(item.bytes),
    truncated: Boolean(item.truncated),
    binary: Boolean(item.binary)
  };
}

// diffTargetsFromInteraction 把审批卡载荷里的 diff_paths 掰成拉取目标（{ path }）。
// 形状的唯一出处就是这一处：后端是 []string（contract/protocol/interaction.go 的
// json 标签 diff_paths，来源 boot/approval_diffpaths.go），前端把它掰成
// dto.WorkspaceDiffTarget 的形状（path）。两边各掰一次就会漂移成「卡片有 diff 区、
// 里面永远空白」，而漂移不产生任何编译期信号——所以这里把噪声一起挡住：非字符串、
// 空串、全空白都不变成目标（那种目标到了后端只会把整批变成一条错误）。
export function diffTargetsFromInteraction(interaction) {
  const paths = Array.isArray(interaction?.diff_paths) ? interaction.diff_paths : [];
  return paths
    .filter(path => typeof path === "string" && path.trim() !== "")
    .map(path => ({ path }));
}

// diffOriginLabel 把基准枚举翻成人话（未知值原样标注，不猜）。
export function diffOriginLabel(origin) {
  const value = textValue(origin);
  if (!value) return "";
  return DIFF_ORIGIN_LABELS[value] || `基准：${value}`;
}

// diffLineClass 按行首字符分派展示类（+/-/@@ 头/meta/上下文）。只读判断，
// 不改变任何字节——渲染出来的每一行都与 git 给的完全一致。
export function diffLineClass(line) {
  const text = textValue(line);
  if (text.startsWith("+++") || text.startsWith("---")) return "is-meta";
  if (text.startsWith("@@")) return "is-hunk";
  if (text.startsWith("+")) return "is-add";
  if (text.startsWith("-")) return "is-del";
  if (text.startsWith("diff --git") || text.startsWith("index ") || text.startsWith("new file ")
    || text.startsWith("deleted file ") || text.startsWith("rename ") || text.startsWith("similarity ")) {
    return "is-meta";
  }
  return "is-context";
}

// diffSummaryText 给出一行"发生了什么"的读数（审批卡的标题行、chip 的悬停提示共用）。
export function diffSummaryText(view) {
  const files = view?.diffs || [];
  if (!files.length) return view?.filtered ? `另有 ${view.filtered} 条未展示` : "没有可显示的改动";
  const parts = files.map(file => {
    if (file.binary) return `${file.path}（二进制）`;
    return `${file.path}（${file.lines} 行）`;
  });
  if (view?.filtered) parts.push(`另有 ${view.filtered} 条未展示`);
  return parts.join(" · ");
}

// renderDiffHTML 渲染一次拉取的结果（**唯一**的 diff HTML 产出口）。
// 结构：每个文件一段（标题行 + 正文 pre）+ 一段显式说明（过滤/截断/空/错误）。
export function renderDiffHTML(view) {
  if (!view) return "";
  if (view.error) {
    return `<div class="diff-error">${escapeHtml(view.error)}</div>`;
  }
  const notes = [];
  if (view.filtered) {
    notes.push(`另有 ${view.filtered} 条未展示（敏感路径或工作区之外）`);
  }
  if (view.truncated) {
    notes.push("改动条数超过上限，已截断");
  }
  const sections = (view.diffs || []).map(renderDiffFile).join("");
  const body = sections || '<div class="diff-empty">这个文件没有未提交改动</div>';
  const notice = notes.length ? `<div class="diff-limit">${escapeHtml(notes.join("；"))}</div>` : "";
  return `${body}${notice}`;
}

// renderDiffFile 渲染一个文件的补丁段。截断与二进制各自显式标注。
function renderDiffFile(file) {
  const badges = [];
  if (file.origin) badges.push(`<span class="diff-badge" title="这条 diff 在跟什么比">${escapeHtml(diffOriginLabel(file.origin))}</span>`);
  if (file.binary) badges.push('<span class="diff-badge is-warn" title="git 只给了二进制说明，没有文本补丁">二进制</span>');
  if (file.truncated) badges.push('<span class="diff-badge is-warn" title="达到行数或字节上限">已截断</span>');
  const old = file.oldPath ? `<span class="diff-old" title="原路径">← ${escapeHtml(file.oldPath)}</span>` : "";
  const head = `<div class="diff-head">
    <span class="diff-path">${escapeHtml(file.path)}</span>${old}
    ${badges.join("")}
  </div>`;
  let body = "";
  if (file.binary) {
    body = `<pre class="diff-body is-binary">${escapeHtml(file.text || "二进制文件，无文本 diff")}</pre>`;
  } else if (!file.text) {
    body = '<div class="diff-empty">这个文件没有未提交改动</div>';
  } else {
    body = `<pre class="diff-body">${renderDiffLines(file.text)}</pre>`;
  }
  const truncatedNote = file.truncated
    ? `<div class="diff-limit">diff 已截断：仅显示前 ${file.lines} 行 / ${file.bytes} 字节（git 输出的其余部分未展示）</div>`
    : "";
  return `<section class="diff-file">${head}${body}${truncatedNote}</section>`;
}

// renderDiffLines 把正文按行包成带分类的 span（保留行尾换行，pre 里不出空行偏移）。
function renderDiffLines(text) {
  const lines = String(text).split("\n");
  if (lines.length && lines[lines.length - 1] === "") lines.pop();
  return lines
    .map(line => `<span class="diff-line ${diffLineClass(line)}">${escapeHtml(line) || " "}</span>`)
    .join("\n");
}

function emptyView(error) {
  return { diffs: [], filtered: 0, truncated: false, limitLines: 0, limitBytes: 0, error };
}

function textValue(value) {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return "";
}

function finiteCount(value) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? Math.floor(number) : 0;
}
