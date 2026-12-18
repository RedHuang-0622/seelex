// interaction-card.test.mjs —— 审批卡片（HITL §5 H0 + §3.4）的回归判据。
//
// 为什么要有这组用例：卡片是"一屏一拍板"的唯一界面，它的四条口径（四问齐、
// unknown 显眼、超时默认不执行、无提案不编卡）此前只有一次性脚本
// （docs/2026-11-05-approval-card-proposal/card-preview.mjs）看过一眼，没有自动化守卫。
// 谁把 approvalCardRows 改坏、把 unknown 渲染成空白、把"超时默认不执行"删掉，
// 都不会有东西响——这正是橡皮章审批的入口，所以钉成测试。
import test from "node:test";
import assert from "node:assert/strict";

import {
  gateCardHtml,
  approvalCardLines,
  approvalCardMissingHtml,
  approvalCardRows,
  approvalCardFooter,
  impactGradeSummary,
  evidenceGradeSummary,
  interactionNoticeHtml,
  interactionNoticeLines,
} from "./interaction-card.js";

// 真提案形状：来自 boot.BuildPermissionProposal 对 write_file 的填充结果。
function proposal() {
  return {
    intent: '调用工具 write_file：write_file {"path":"docs/arch/hitl-control-plane.md"}',
    lineage: ["fact:tool:write_file", "fact:session:sess-7", "proof:args-sha256:9883fa5a5e3c945b"],
    touches: {
      paths: ["docs/arch/hitl-control-plane.md"],
      unknown: ["commands", "hosts", "permissions"],
      grades: { paths: "fact", commands: "fog", hosts: "fog", permissions: "fog" },
    },
    blast_radius:
      "未申报具体影响面：write_file 可能改动工作区文件或外部状态；这里只有工具簇的风险档 Risk=high 作为上界近似（属推测，非事实）。",
    reversibility: "unknown",
    rollback_plan: "未申报回滚方案（可逆性 unknown）。放行前的正确做法是先立可逆点。",
    evidence_refs: [
      'fact:tool-preview:write_file {"path":"docs/arch/hitl-control-plane.md"}',
      "proof:args-sha256:9883fa5a5e3c945b",
      "fog:risk-label:high",
      "fact:permission-gate:write_file",
    ],
    cost: "1 次工具调用（write_file）；等人的窗口 2m0s，超时后默认不执行。",
    idempotency_key: "tool:write_file|session:sess-7|args:9883fa5a5e3c945b",
    expires_at: "2026-11-05T09:32:00Z",
  };
}

// interaction() 把一份提案包成一张待批交互（门禁卡的渲染入参是**交互**，
// 不是裸提案：标题行要工具名与动作类型，关键信息要取触面）。
function interaction(proposal, overrides = {}) {
  return {
    id: "int-1",
    kind: "approval",
    tool_name: "write_file",
    risk: "high",
    question: "允许执行 write_file 吗",
    preview: 'write_file {"path":"docs/arch/hitl-control-plane.md"}',
    options: [
      { id: "allow", label: "允许执行", style: "primary" },
      { id: "deny", label: "拒绝", style: "danger" }
    ],
    proposal,
    ...overrides
  };
}

// 判据 2（H0）：卡片必须能回答四个问题——做什么 / 凭什么 / 最坏如何 / 怎么撤。
// （2026-12-18 起这四问收在折叠详情里：默认视野是三行，证据一个字段都没删。）
test("卡片一屏回答四个问题", () => {
  const labels = approvalCardRows(proposal()).map(row => row.label);
  for (const want of ["做什么", "凭什么", "最坏如何", "怎么撤"]) {
    assert.ok(labels.includes(want), `卡片缺"${want}"这一行：${labels.join("/")}`);
  }
  // 影响面四格也必须直接摆出来（不折叠成"再看细节"）。
  for (const want of ["会跑命令", "会碰路径", "会连主机", "会用权限"]) {
    assert.ok(labels.includes(want), `卡片缺影响面格"${want}"`);
  }
});

// unknown 必须显眼：留空会被读成"没问题"。
test("unknown 格标成 unknown 且打上标记", () => {
  const rows = approvalCardRows(proposal());
  const commands = rows.find(row => row.field === "touches.commands");
  assert.equal(commands.value, "unknown");
  assert.equal(commands.unknown, true);
  assert.match(approvalCardLines(proposal()).join("\n"), /会跑命令：unknown {2}← unknown/);
});

// 判据 3（H0）：超时默认不执行——必须写在卡面上（底部来由）。
test("底部来由写明超时默认不执行", () => {
  const footer = approvalCardFooter(proposal());
  assert.match(footer, /超时默认不执行/);
  assert.match(footer, /本卡到期 2026-11-05T09:32:00Z/);
});

// §3.4：每个论断标档。影响面四格带档位，依据/证据按前缀汇总成可数的数字。
test("影响面与依据都带档位，且 fog 的数量可数", () => {
  const rows = approvalCardRows(proposal());
  const paths = rows.find(row => row.field === "touches.paths");
  assert.equal(paths.grade, "fact", "带值的 touches.paths 应显示 fact 档位");
  const emptyGrid = rows.find(row => row.field === "touches.commands");
  assert.equal(emptyGrid.grade, "fog", "申报 unknown 的格档位是 fog（承认说不清）");
  assert.equal(emptyGrid.gradeViolation, false, "空格的 fog 不算违规");

  assert.match(impactGradeSummary(proposal()), /影响面档位：命令=Fog · 路径=Fact/);
  assert.match(evidenceGradeSummary(proposal()), /依据档位：Fact 4 · Proof 2 · Fog 1/);
  assert.match(gateCardHtml(interaction(proposal())), /class="approval-card-grade" data-grade="fact"/);
});

// 带值的影响面标成 Fog 违反 §3.4：契约会拒绝，读面遇到老数据仍要标出违规。
test("带值影响面标成 Fog 时卡片标违规而不是装作没看见", () => {
  const bad = proposal();
  bad.touches.grades.paths = "fog";
  const paths = approvalCardRows(bad).find(row => row.field === "touches.paths");
  assert.equal(paths.gradeViolation, true);
  assert.match(gateCardHtml(interaction(bad)), /影响面标成 Fog（§3\.4 要求 Fact 或 Proof）/);
});

// 提案缺席不许编卡：没有 proposal 时返回空串 + 显式提示，绝不拿 question/preview
// 凑出一张看起来完整的卡。
test("没有提案时不编卡", () => {
  assert.equal(gateCardHtml(null), "");
  assert.equal(gateCardHtml(undefined), "");
  assert.equal(gateCardHtml("write_file"), "");
  assert.deepEqual(approvalCardLines(null), ["（本卡没有提案）"]);
  assert.match(approvalCardMissingHtml(), /本卡没有提案/);
  // 传一个空对象时不许编内容：所有格都显式 unknown（诚实的空卡），
  // 而不是拿 question/preview 凑出一张看着完整的卡。
  const empty = approvalCardRows({});
  assert.ok(empty.length >= 4);
  for (const row of empty) {
    assert.equal(row.value, "unknown", `空格 ${row.field} 应显示 unknown`);
  }
});

// ── 执行面徽标（2026-11-21 沙箱改造 M-D）──────────────────────────────

import { executionSectionHtml, executionCardLines } from "./interaction-card.js";

// execution 缺席/空对象 = 不渲染（不编一行假执行面）。
test("execution section absent for missing execution", () => {
  assert.equal(executionSectionHtml(null), "");
  assert.equal(executionSectionHtml(undefined), "");
  assert.deepEqual(executionCardLines(null), []);
});

// cwd_gate 档必须显眼地标 degraded + 原因——不许把"cwd 对了"读成"隔离了"。
test("execution section flags degraded with reason", () => {
  const execution = {
    provider: "native",
    isolation: "cwd_gate",
    network_policy: "all",
    degraded: true,
    reason: "cwd_gate 策略：项目 cwd 门禁 + 凭据清洗，非 OS 级隔离（文件/网络未限制）",
    policy_hash: "abc123",
  };
  const html = executionSectionHtml(execution);
  assert.match(html, /cwd_gate/);
  assert.match(html, /native/);
  assert.match(html, /abc123/);
  assert.match(html, /非完全隔离/);
  assert.match(html, /data-degraded="true"/);
  const lines = executionCardLines(execution);
  assert.equal(lines.length, 3);
  assert.match(lines[2], /非完全隔离/);
});

// strict 档不渲染 degraded 警告（provider 报了真实能力才允许 strict）。
test("execution section omits warning when not degraded", () => {
  const execution = {
    provider: "appcontainer",
    isolation: "strict",
    network_policy: "none",
    degraded: false,
    policy_hash: "def456",
  };
  const html = executionSectionHtml(execution);
  assert.match(html, /strict/);
  assert.doesNotMatch(html, /非完全隔离/);
  assert.match(html, /data-degraded="false"/);
});

// ── 卡面状态提示条（interactionNoticeHtml）：卡一旦还在界面上，就必须能看出
// 它此刻的状态（提交被拒 / 已失效）并有一条能收掉它的路。过去只有一条 4.2 秒
// 就消失的 toast，卡本身一字不写也没有出口。 ─────────────────────────────
test("状态提示条就地写原因，并在可关闭时给出关闭入口", () => {
  const html = interactionNoticeHtml({
    message: "这张审批已失效：没有待决项。它所属的会话可能已结束或已切换，这张卡不能再提交。",
    tone: "invalid",
    dismiss: true
  });
  assert.match(html, /data-tone="invalid"/);
  assert.match(html, /没有待决项/);
  // 反馈就地发生（宪法 §0.2）：关闭入口是卡面的一部分，不是另找一个地方。
  assert.match(html, /data-interaction-dismiss="1"/);
  assert.match(html, /role="status"/);
  assert.equal(interactionNoticeLines({ message: "提交没成功：桥面没有给出原因", tone: "warning", dismiss: true }).length, 2);
});

test("没有 message 时不渲染提示条（不在卡上留空白框）", () => {
  assert.equal(interactionNoticeHtml(null), "");
  assert.equal(interactionNoticeHtml({ message: "   ", tone: "invalid", dismiss: true }), "");
  assert.deepEqual(interactionNoticeLines({ message: "" }), []);
});
