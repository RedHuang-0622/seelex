// interaction-card.js —— 对话区**门禁卡**（权限卡 / 询问卡 / 阻塞卡）的**唯一渲染入口**。
//
// 这张卡的唯一职责：把一次待人拍板的交互摆成人能一句话拍板的样子。
//
// 2026-12-18 极简化（用户口径：「那个权限卡老鼻子长了又臭又长，啥都往上写」）：
// 默认视野只剩三行——
//   1. **标题行**：工具名 + 动作类型（既有图标）+ 风险徽标；
//   2. **关键信息行**：最多 1–2 条最关键的入参摘要（命令 / 路径 / 主机；询问卡是问题本身）；
//   3. **操作行**：允许 / 拒绝（在 #interaction-options，由 app.js 渲染，语义不变）。
//
// 口径（与后端同一把尺，改这里之前先读 §3.1 I1/I2）：
//  1. **证据下沉而不是被删**：HITL 十字段、四问、影响面档位、依据、代价、到期、
//     幂等键、执行面全部**保留**，默认收进折叠详情（<details>，一个字段都没少）。
//  2. **动作类型只看提案自己的触面词表**（commands / paths / hosts）：不按工具名猜、
//     不新造审批语义；没有触面的询问卡 = 人工确认。
//  3. **关键信息有预算**：最多两条，其余折叠成「另有 N 项」，不倾倒。
//  4. **unknown 必须显眼**：证据面里哪一格是 unknown 就标出来（不是留空）。
//  5. **提案缺席不许编**：没有 proposal 时显式写「本卡没有提案」，绝不拿
//     question/preview 凑出一张看起来完整的卡（那正是橡皮章审批的入口）。
//  6. **图标只走 icon-registry 已注册语义名**；风险标签走 interaction-risk.js
//     （不另造一套风险词表）。
//
// 设计说明：docs/2026-12-18-gate-card-minimal/plan.md

import { approvalRiskLabel } from "./interaction-risk.js";
import { renderIcon } from "./icon-registry.js";

const UNKNOWN = "unknown";

// GATE_ACTION_TYPES 是「这张卡要人批准哪种动作」的**唯一**展示表：键是提案自己的
// 触面分类（contract/protocol/proposal.go 的 touches：commands / paths / hosts），
// 值是这一类动作的中文名与图标语义名。icon 一列只许写 icon-registry.js 已注册的
// 名字（terminal / file / globe），不另造图标判据。
const GATE_ACTION_TYPES = [
  { key: "commands", label: "执行命令", icon: "terminal", argLabel: "命令" },
  { key: "paths", label: "文件操作", icon: "file", argLabel: "路径" },
  { key: "hosts", label: "连接主机", icon: "globe", argLabel: "主机" }
];

// GATE_FALLBACK_ACTION 是"没有触面可摊"的人工门（询问卡、阻塞卡）：动作类型一律
// 读作人工确认，关键信息取问题本身。
const GATE_FALLBACK_ACTION = { key: "", label: "人工确认", icon: "message", argLabel: "问题" };

// GATE_MAX_ARGS 是关键信息行的条目上限：卡片是"一眼拍板"的位置，摊满就等于没摊。
const GATE_MAX_ARGS = 2;

// GATE_ICON_SIZE 是标题行图标的边长（与其它内联图标同一档）。
const GATE_ICON_SIZE = 16;

// gateCardActionType 判定这张卡要人批准哪种动作：只读提案的触面词表。
// 没有提案 / 没有触面 → 人工确认（询问卡与阻塞卡走这一支）。
export function gateCardActionType(interaction) {
  const touches = interaction?.proposal?.touches;
  if (touches && typeof touches === "object") {
    for (const entry of GATE_ACTION_TYPES) {
      const values = touches[entry.key];
      if (Array.isArray(values) && values.length > 0) return entry;
    }
  }
  return GATE_FALLBACK_ACTION;
}

// gateCardArgs 抽"最关键的一两条入参摘要"：按触面分类的顺序取（命令 → 路径 → 主机），
// 超出上限的折叠成 more 条数（界面写成「另有 N 项」）。没有触面时取问题，再取预览首行。
export function gateCardArgs(interaction) {
  const items = [];
  const touches = interaction?.proposal?.touches;
  if (touches && typeof touches === "object") {
    for (const entry of GATE_ACTION_TYPES) {
      const values = Array.isArray(touches[entry.key]) ? touches[entry.key] : [];
      for (const value of values) {
        const item = text(value);
        if (item !== "") items.push({ label: entry.argLabel, value: item });
      }
    }
  }
  if (items.length === 0) {
    const question = text(interaction?.question);
    if (question !== "") return { items: [{ label: "问题", value: question }], more: 0 };
    const preview = firstLine(text(interaction?.preview));
    if (preview !== "") return { items: [{ label: "预览", value: preview }], more: 0 };
    return { items: [], more: 0 };
  }
  return { items: items.slice(0, GATE_MAX_ARGS), more: items.length - GATE_MAX_ARGS };
}

// gateCardTitle 是门禁卡的标题文本（工具名 + 动作类型）：可见标题行与
// #interaction-title（role=dialog 的 aria-labelledby）读的是同一份。
export function gateCardTitle(interaction) {
  const tool = text(interaction?.tool_name) || "需要确认";
  return tool + " · " + gateCardActionType(interaction).label;
}

// gateCardHtml 把一张待批交互渲染成门禁卡正文（HTML 片段）。
// 返回空串表示"没有交互"——没有交互就没有卡，绝不编卡。
export function gateCardHtml(interaction) {
  if (!interaction || typeof interaction !== "object") return "";
  const proposal = interaction.proposal && typeof interaction.proposal === "object"
    ? interaction.proposal
    : null;
  const action = gateCardActionType(interaction);
  const args = gateCardArgs(interaction);
  const risk = text(interaction.risk);
  const title = text(interaction.tool_name) || "需要确认";
  const head = `
    <div class="gate-card-head">
      <span class="gate-card-icon" data-gate-icon="${escapeHtml(action.icon)}">${renderIcon(action.icon, GATE_ICON_SIZE)}</span>
      <span class="gate-card-title" title="${escapeHtml(title)}">${escapeHtml(title)}</span>
      <span class="gate-card-action">${escapeHtml(action.label)}</span>
      ${risk === "" ? "" : `<span class="risk-label gate-card-risk">${escapeHtml(approvalRiskLabel(risk))}</span>`}
    </div>`;
  const argLine = args.items.length === 0 ? "" : `
    <div class="gate-card-args">
      ${args.items.map(item => `
        <span class="gate-card-arg-item">
          <span class="gate-card-arg-label">${escapeHtml(item.label)}</span>
          <span class="gate-card-arg-value" title="${escapeHtml(item.value)}">${escapeHtml(item.value)}</span>
        </span>`).join("")}
      ${args.more > 0 ? `<span class="gate-card-arg-more">另有 ${args.more} 项</span>` : ""}
    </div>`;
  const missing = proposal ? "" : approvalCardMissingHtml();
  const detail = `
    <details class="gate-card-detail">
      <summary class="gate-card-detail-summary">展开详情</summary>
      <div class="gate-card-detail-body">
        ${gateCardDetailRows(interaction, proposal)}
      </div>
    </details>`;
  return `
  <section class="gate-card" data-gate-action="${escapeHtml(action.label)}">
    ${head}
    ${argLine}
    ${missing}
    ${detail}
  </section>`;
}

// gateCardDetailRows 是折叠详情里的证据面：问题 / 预览 + HITL 十字段投影 +
// 底部来由。提案缺席时只给显式提示（不编内容）。
function gateCardDetailRows(interaction, proposal) {
  const parts = [];
  const question = text(interaction?.question);
  if (question !== "") {
    parts.push(`<div class="gate-card-detail-row"><span class="gate-card-detail-label">问题</span><span class="gate-card-detail-value">${escapeHtml(question)}</span></div>`);
  }
  const preview = text(interaction?.preview);
  if (preview !== "") {
    parts.push(`<div class="gate-card-detail-row"><span class="gate-card-detail-label">预览</span><pre class="gate-card-detail-preview">${escapeHtml(preview)}</pre></div>`);
  }
  // 执行面徽标（2026-11-21 沙箱改造 M-D）：批准 = 命令 + 这套隔离组合。它属于
  // 证据面，收在折叠详情里；execution 缺席（非进程类 / 老数据）时不渲染。
  const execution = executionSectionHtml(interaction?.execution || null);
  if (execution !== "") parts.push(execution);
  if (!proposal) return parts.join("");
  parts.push(evidenceRowsHtml(proposal));
  parts.push(`<div class="approval-card-footer">${escapeHtml(approvalCardFooter(proposal))}</div>`);
  return parts.join("");
}

// evidenceRowsHtml 把提案的"四问 + 影响面 + 依据/代价/到期/幂等键"逐行摊开
// （折叠详情里的读面）。行标签与档位标记沿用既有类名，样式在 styles.css。
function evidenceRowsHtml(proposal) {
  const body = approvalCardRows(proposal).map(row => `
    <div class="approval-card-row" data-field="${escapeHtml(row.field)}"${row.grade ? ` data-grade="${escapeHtml(row.grade)}"` : ""}>
      <div class="approval-card-label">${escapeHtml(row.label)}</div>
      <div class="approval-card-value${row.unknown ? " is-unknown" : ""}">${escapeHtml(row.value)}${
        row.grade ? ` <span class="approval-card-grade" data-grade="${escapeHtml(row.grade)}">${escapeHtml(gradeLabel(row.grade))}</span>` : ""}${
        row.gradeViolation ? ` <span class="approval-card-grade-violation">影响面标成 Fog（§3.4 要求 Fact 或 Proof）</span>` : ""}</div>
    </div>`).join("");
  return `
    <div class="approval-card">
      <div class="approval-card-grid">${body}
      </div>
    </div>`;
}

// executionSectionHtml 渲染审批卡的**执行面徽标**（2026-11-21 沙箱改造 M-D）：
// interaction.execution（计划执行面摘要，backend/limit/sandbox + registry 的
// PlannedExecution 经 wire 透传）。口径：
//  1. **批准的是组合**：人点同意的对象不只是命令正文，还有"它将以什么隔离落到
//     宿主"——徽标把档位/provider/网络策略/策略哈希摆进卡面。
//  2. **degraded 必须显眼**：cwd_gate（非 OS 级隔离）的卡要明确说"命令自身仍可
//     访问越界文件与网络"——把"UI 说已隔离"与"执行层真隔离"的对齐锚亮出来。
//  3. **缺席不编**：execution 为空（非进程类 / 老宿主 / 老数据）→ 返回空串，
//     不渲染一行假的执行面。
export function executionSectionHtml(execution) {
  if (!execution || typeof execution !== "object") return "";
  const provider = text(execution.provider);
  const isolation = text(execution.isolation);
  const network = text(execution.network_policy);
  const hash = text(execution.policy_hash);
  if (provider === "" && isolation === "") return "";
  const degraded = execution.degraded === true;
  const reason = text(execution.reason);
  const chips = [];
  if (isolation !== "") chips.push(chip("档位", isolation, degraded));
  if (provider !== "") chips.push(chip("provider", provider));
  if (network !== "") chips.push(chip("网络", network, degraded && network !== "none"));
  if (hash !== "") chips.push(chip("policy_hash", hash));
  const warning = degraded
    ? `<div class="approval-execution-warning">⚠ 非完全隔离${reason !== "" ? "：" + reason : ""}</div>`
    : "";
  return `
  <section class="approval-execution" data-degraded="${degraded}">
    <div class="approval-execution-title">执行面（批准 = 批准命令 + 这套隔离组合）</div>
    <div class="approval-execution-chips">${chips.join("")}</div>
    ${warning}
  </section>`;
}

function chip(label, value, warn) {
  const warnClass = warn ? " is-warn" : "";
  return `<span class="approval-execution-chip${warnClass}">${escapeHtml(label)}：${escapeHtml(value)}</span>`;
}

// executionCardLines 是徽标的纯文本版（日志与测试与 HTML 同一份字段读法）。
export function executionCardLines(execution) {
  if (!execution || typeof execution !== "object") return [];
  const provider = text(execution.provider);
  const isolation = text(execution.isolation);
  if (provider === "" && isolation === "") return [];
  const lines = [`执行面：档位=${isolation || "unknown"} · provider=${provider || "unknown"} · 网络=${text(execution.network_policy) || "unknown"}`];
  if (text(execution.policy_hash) !== "") lines.push(`policy_hash：${text(execution.policy_hash)}`);
  if (execution.degraded === true) lines.push(`⚠ 非完全隔离${text(execution.reason) !== "" ? "：" + text(execution.reason) : ""}`);
  return lines;
}

// approvalCardMissingHtml 是"这张卡没有提案"的显式提示（老宿主 / 老数据）。
export function approvalCardMissingHtml() {
  return `<div class="approval-card-missing">
    本卡没有提案（intent / 依据 / 影响面 / 回滚方案都未上报）：只能凭问题本身拍板，信息不完整。
  </div>`;
}

// interactionNoticeHtml 把「这张卡现在为什么不能提交 / 为什么已经失效」写在卡面上。
//
// 现场（子代理失败场景）：卡挂在一个已失败/已退出的归属会话下，点「允许执行」必然
// 失败——但过去只有一条 4.2 秒就消失的 toast，卡本身一字不写、也没有出口，用户的
// 结论只能是"这个窗口卡死了"。这里把状态**就地**写在卡上（宪法 §0.2 反馈就地发生），
// 并且必须给一个能收掉这张卡的入口（dismiss → 「关闭这张卡」）。
//
// 口径：
//  1. **不编原因**：tone/message 由调用方按真实事实给（板子报的错、结案竞态、
//     归属会话与当前视图会话不一致），这里只负责排版；
//  2. **颜色不透明**：用语义色（--status-failed / --status-running）而不是给文字降
//     opacity——"灰掉"会把状态读成装饰；
//  3. **缺席不渲染**：没有 message 就返回空串，不在卡上留一块空白框。
export function interactionNoticeHtml(notice) {
  if (!notice || typeof notice !== "object") return "";
  const message = text(notice.message);
  if (message === "") return "";
  const tone = text(notice.tone) === "invalid" ? "invalid" : "warning";
  const dismiss = notice.dismiss === true
    ? `<button type="button" class="approval-notice-dismiss" data-interaction-dismiss="1">关闭这张卡</button>`
    : "";
  return `
  <section class="approval-notice" data-tone="${escapeHtml(tone)}" role="status" aria-live="polite">
    <div class="approval-notice-text">${escapeHtml(message)}</div>
    ${dismiss}
  </section>`;
}

// interactionNoticeLines 是提示条的纯文本版（日志与测试与 HTML 同一份读法）。
export function interactionNoticeLines(notice) {
  if (!notice || typeof notice !== "object") return [];
  const message = text(notice.message);
  if (message === "") return [];
  const lines = [`${text(notice.tone) === "invalid" ? "已失效" : "提示"}：${message}`];
  if (notice.dismiss === true) lines.push("（可关闭这张卡）");
  return lines;
}

// approvalCardRows 是"四问 + 细节"的行式投影：一段数据、两种渲染
// （HTML 给界面，纯文本给日志与测试），避免界面与日志各说一套。
export function approvalCardRows(proposal) {
  const touches = proposal.touches || {};
  const rows = [
    row("intent", "做什么", proposal.intent),
    row("lineage", "凭什么", joinList(proposal.lineage)),
    row("blast_radius", "最坏如何", proposal.blast_radius),
    row("reversibility", "能不能退", proposal.reversibility),
    row("rollback_plan", "怎么撤", proposal.rollback_plan),
    row("touches.commands", "会跑命令", joinList(touches.commands), emptyTouches(touches, "commands"), touchGrade(touches, "commands")),
    row("touches.paths", "会碰路径", joinList(touches.paths), emptyTouches(touches, "paths"), touchGrade(touches, "paths")),
    row("touches.hosts", "会连主机", joinList(touches.hosts), emptyTouches(touches, "hosts"), touchGrade(touches, "hosts")),
    row("touches.permissions", "会用权限", joinList(touches.permissions), emptyTouches(touches, "permissions"), touchGrade(touches, "permissions")),
    row("evidence_refs", "证据", joinList(proposal.evidence_refs)),
    row("cost", "代价", proposal.cost),
    row("expires_at", "到期", proposal.expires_at),
    row("idempotency_key", "幂等键", proposal.idempotency_key),
  ];
  return rows;
}

// approvalCardFooter 是卡片底部的"来由"：谁发起、依据哪条策略、超时怎样。
export function approvalCardFooter(proposal) {
  const expires = text(proposal.expires_at);
  const parts = [];
  parts.push("超时默认不执行：窗口内没人拍板，这次动作就不发生");
  if (expires && !isUnknown(expires)) parts.push(`本卡到期 ${expires}`);
  else parts.push("本卡未申报到期时刻");
  if (isUnknown(text(proposal.reversibility))) parts.push("可逆性未申报——放行前建议先立可逆点");
  const grades = impactGradeSummary(proposal);
  if (grades) parts.push(grades);
  const evidence = evidenceGradeSummary(proposal);
  if (evidence) parts.push(evidence);
  return parts.join("；") + "。";
}

// impactGradeSummary 把影响面四格的档位摆到底部来由里（§3.4：每个论断都要标档）。
// 没有档位就如实说"未标档"——留白会被读成"没问题"。
export function impactGradeSummary(proposal) {
  const touches = proposal.touches || {};
  const grades = touches.grades;
  if (!grades || typeof grades !== "object") return "";
  const labels = { commands: "命令", paths: "路径", hosts: "主机", permissions: "权限" };
  const parts = [];
  for (const [category, label] of Object.entries(labels)) {
    const level = text(grades[category]);
    if (level === "") continue;
    parts.push(`${label}=${gradeLabel(level)}`);
  }
  if (parts.length === 0) return "";
  return `影响面档位：${parts.join(" · ")}`;
}

// evidenceGradeSummary 统计依据/证据里自带的档位前缀（fact:/proof:/fog:），
// 让"这张卡上有几句是推测"变成一个可数的数字，而不是靠人逐条读。
export function evidenceGradeSummary(proposal) {
  const buckets = { fog: 0, fact: 0, proof: 0 };
  const collect = values => {
    if (!Array.isArray(values)) return;
    for (const value of values) {
      const grade = evidenceGradeOf(text(value));
      if (grade) buckets[grade] += 1;
    }
  };
  collect(proposal.lineage);
  collect(proposal.evidence_refs);
  const total = buckets.fog + buckets.fact + buckets.proof;
  if (total === 0) return "";
  return `依据档位：Fact ${buckets.fact} · Proof ${buckets.proof} · Fog ${buckets.fog}`;
}

function evidenceGradeOf(value) {
  const head = value.toLowerCase();
  for (const grade of ["fog", "fact", "proof"]) {
    if (head.startsWith(grade + ":")) return grade;
  }
  return "";
}

function gradeLabel(grade) {
  switch (text(grade).toLowerCase()) {
    case "fog": return "Fog";
    case "fact": return "Fact";
    case "proof": return "Proof";
    default: return text(grade);
  }
}

// approvalCardLines 是给日志/测试用的纯文本版（同一批字段、同一个顺序）。
export function approvalCardLines(proposal) {
  if (!proposal || typeof proposal !== "object") return ["（本卡没有提案）"];
  const lines = approvalCardRows(proposal).map(item => `${item.label}：${item.value}${item.unknown ? "  ← unknown" : ""}${item.grade ? `  ← 档位 ${gradeLabel(item.grade)}` : ""}`);
  lines.push(`来由：${approvalCardFooter(proposal)}`);
  return lines;
}

function row(field, label, value, unknownOverride, grade) {
  const raw = text(value);
  const unknown = unknownOverride === undefined ? isUnknown(raw) : unknownOverride;
  const level = text(grade).toLowerCase();
  return {
    field,
    label,
    value: raw === "" ? UNKNOWN : raw,
    unknown,
    grade: level,
    // 带值的影响面标成 Fog = 违反 §3.4；契约会拒绝，读面仍要如实标出来
    // （老宿主/盘上旧卡可能带着这种档位进来）。
    gradeViolation: level === "fog" && !unknown,
  };
}

function touchGrade(touches, category) {
  const grades = touches.grades;
  if (!grades || typeof grades !== "object") return "";
  return text(grades[category]);
}

function emptyTouches(touches, category) {
  const declared = Array.isArray(touches.unknown) ? touches.unknown.map(item => String(item).toLowerCase()) : [];
  return declared.includes(category) || !Array.isArray(touches[category]) || touches[category].length === 0;
}

function joinList(values) {
  if (!Array.isArray(values) || values.length === 0) return UNKNOWN;
  return values.map(item => text(item)).filter(item => item !== "").join(" · ");
}

function text(value) {
  if (value === null || value === undefined) return "";
  return String(value).trim();
}

// firstLine 取多行文本的首行（预览常常是整段命令，关键信息行只放首行）。
function firstLine(value) {
  if (value === "") return "";
  const line = value.split(/\r?\n/).find(item => item.trim() !== "");
  return line === undefined ? "" : line.trim();
}

function isUnknown(value) {
  return value.toLowerCase() === UNKNOWN;
}

function escapeHtml(value) {
  return String(value)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}
