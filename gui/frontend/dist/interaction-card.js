// interaction-card.js —— 审批卡片的**证据面**（HITL §5 H0 / wi-p5-proposal）
//
// 这张卡的唯一职责：把 `interaction.proposal`（十字段，见
// contract/protocol/proposal.go）摆成人能一句话拍板的样子。
//
// 口径（与后端同一把尺，改这里之前先读 §3.1 I1/I2）：
//  1. **一屏一卡**：默认视图直接回答四个问题——做什么 / 凭什么 / 最坏如何 /
//     怎么撤；细节（四格影响面、代价、幂等键、到期）排在下面，不折叠成"再看"。
//  2. **unknown 必须显眼**：哪一格是 `unknown` 就在哪一格标出来（不是留空）。
//     留空会被读成"没问题"，unknown 才是"这一格说不清，你自己掂量"。
//  3. **提案缺席不许编**：`proposal` 为空时渲染一句"本卡没有提案"，绝不拿
//     question/preview 凑出一张看起来完整的卡（那正是橡皮章审批的入口）。
//  4. **超时默认不执行**必须写在卡上：人要知道"不说话 = 不发生"。
//  5. **每个论断标档**（§3.4）：影响面四格直接显示 fog/fact/proof，依据与证据
//     行按各自前缀（`fact:`/`proof:`/`fog:`）汇总成一句可数的"依据档位"。
//     影响面标成 Fog 的卡在契约侧就会被拒绝；读面遇到老数据仍要把它标成违规，
//     不许装作读不到。

const UNKNOWN = "unknown";

// approvalCardHtml 把提案渲染成卡片正文（HTML 片段）。返回空串表示"没有提案"，
// 具体提示由 approvalCardMissingHtml 单独给——两件事分开，读面不会混淆。
export function approvalCardHtml(proposal) {
  if (!proposal || typeof proposal !== "object") return "";
  const rows = approvalCardRows(proposal);
  const body = rows.map(row => `
    <div class="approval-card-row" data-field="${escapeHtml(row.field)}"${row.grade ? ` data-grade="${escapeHtml(row.grade)}"` : ""}>
      <div class="approval-card-label" style="color:var(--muted);font-size:12px;white-space:nowrap;">${escapeHtml(row.label)}</div>
      <div class="approval-card-value${row.unknown ? " is-unknown" : ""}" style="font-size:13px;line-height:1.5;${row.unknown ? "opacity:.72;font-style:italic;" : ""}">${escapeHtml(row.value)}${
        row.grade ? ` <span class="approval-card-grade" data-grade="${escapeHtml(row.grade)}" style="font-size:12px;padding:1px 6px;border-radius:var(--r-sm);border:1px solid var(--border-strong);opacity:.85;">${escapeHtml(gradeLabel(row.grade))}</span>` : ""}${
        row.gradeViolation ? ` <span class="approval-card-grade-violation" style="font-size:12px;color:var(--status-running);">影响面标成 Fog（§3.4 要求 Fact 或 Proof）</span>` : ""}</div>
    </div>`).join("");
  return `
  <section class="approval-card" style="margin:12px 0 4px;">
    <div style="display:grid;grid-template-columns:auto 1fr;gap:6px 14px;align-items:start;">${body}
    </div>
    <div class="approval-card-footer" style="margin-top:10px;padding-top:8px;border-top:1px solid var(--border);font-size:12px;line-height:1.6;opacity:.85;">
      ${escapeHtml(approvalCardFooter(proposal))}
    </div>
  </section>`;
}

// executionSectionHtml 渲染审批卡的**执行面徽标**（2026-11-21 沙箱改造 M-D）：
// `interaction.execution`（计划执行面摘要，backend/limit/sandbox + registry 的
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
    ? `<div style="font-size:12px;color:var(--status-running);line-height:1.5;">⚠ 非完全隔离${reason !== "" ? "：" + reason : ""}</div>`
    : "";
  return `
  <section class="approval-execution" data-degraded="${degraded}" style="margin:10px 0 0;padding:8px 10px;border:1px solid var(--border);border-radius:var(--r-md);font-size:12px;line-height:1.6;">
    <div style="font-size:12px;color:var(--muted);margin-bottom:4px;">执行面（批准 = 批准命令 + 这套隔离组合）</div>
    <div style="display:flex;flex-wrap:wrap;gap:6px;">${chips.join("")}</div>
    ${warning}
  </section>`;
}

function chip(label, value, warn) {
  const warnStyle = warn ? "color:var(--status-running);" : "";
  return `<span class="approval-execution-chip" style="font-size:12px;padding:1px 8px;border-radius:var(--r-sm);border:1px solid var(--border);${warnStyle}">${escapeHtml(label)}：${escapeHtml(value)}</span>`;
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
  return `<section class="approval-card missing" style="margin:12px 0 4px;padding:8px 10px;border:1px dashed rgba(217,166,87,.5);border-radius:8px;font-size:12px;line-height:1.6;">
    本卡没有提案（intent / 依据 / 影响面 / 回滚方案都未上报）：只能凭问题本身拍板，信息不完整。
  </section>`;
}

// interactionNoticeHtml 把「这张卡现在为什么不能提交 / 为什么已经失效」写在卡面上。
//
// 现场（子代理失败场景）：卡挂在一个已失败/已退出的归属会话下，点「允许执行」必然
// 失败——但过去只有一条 4.2 秒就消失的 toast，卡本身一字不写、也没有出口，用户的
// 结论只能是"这个窗口卡死了"。这里把状态**就地**写在卡上（宪法 §0.2 反馈就地发生），
// 并且必须给一个能收掉这张卡的入口（`dismiss` → 「关闭这张卡」）。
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
  parts.push(`超时默认不执行：窗口内没人拍板，这次动作就不发生`);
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
