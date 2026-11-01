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

const UNKNOWN = "unknown";

// approvalCardHtml 把提案渲染成卡片正文（HTML 片段）。返回空串表示"没有提案"，
// 具体提示由 approvalCardMissingHtml 单独给——两件事分开，读面不会混淆。
export function approvalCardHtml(proposal) {
  if (!proposal || typeof proposal !== "object") return "";
  const rows = approvalCardRows(proposal);
  const body = rows.map(row => `
    <div class="approval-card-row" data-field="${escapeHtml(row.field)}">
      <div class="approval-card-label" style="color:var(--text-muted,#8a8a8a);font-size:11.5px;white-space:nowrap;">${escapeHtml(row.label)}</div>
      <div class="approval-card-value${row.unknown ? " is-unknown" : ""}" style="font-size:13px;line-height:1.5;${row.unknown ? "opacity:.72;font-style:italic;" : ""}">${escapeHtml(row.value)}</div>
    </div>`).join("");
  return `
  <section class="approval-card" style="margin:12px 0 4px;">
    <div style="display:grid;grid-template-columns:auto 1fr;gap:6px 14px;align-items:start;">${body}
    </div>
    <div class="approval-card-footer" style="margin-top:10px;padding-top:8px;border-top:1px solid rgba(255,255,255,.08);font-size:11.5px;line-height:1.6;opacity:.8;">
      ${escapeHtml(approvalCardFooter(proposal))}
    </div>
  </section>`;
}

// approvalCardMissingHtml 是"这张卡没有提案"的显式提示（老宿主 / 老数据）。
export function approvalCardMissingHtml() {
  return `<section class="approval-card missing" style="margin:12px 0 4px;padding:8px 10px;border:1px dashed rgba(217,166,87,.5);border-radius:8px;font-size:12px;line-height:1.6;">
    本卡没有提案（intent / 依据 / 影响面 / 回滚方案都未上报）：只能凭问题本身拍板，信息不完整。
  </section>`;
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
    row("touches.commands", "会跑命令", joinList(touches.commands), emptyTouches(touches, "commands")),
    row("touches.paths", "会碰路径", joinList(touches.paths), emptyTouches(touches, "paths")),
    row("touches.hosts", "会连主机", joinList(touches.hosts), emptyTouches(touches, "hosts")),
    row("touches.permissions", "会用权限", joinList(touches.permissions), emptyTouches(touches, "permissions")),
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
  return parts.join("；") + "。";
}

// approvalCardLines 是给日志/测试用的纯文本版（同一批字段、同一个顺序）。
export function approvalCardLines(proposal) {
  if (!proposal || typeof proposal !== "object") return ["（本卡没有提案）"];
  const lines = approvalCardRows(proposal).map(item => `${item.label}：${item.value}${item.unknown ? "  ← unknown" : ""}`);
  lines.push(`来由：${approvalCardFooter(proposal)}`);
  return lines;
}

function row(field, label, value, unknownOverride) {
  const raw = text(value);
  const unknown = unknownOverride === undefined ? isUnknown(raw) : unknownOverride;
  return { field, label, value: raw === "" ? UNKNOWN : raw, unknown };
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
