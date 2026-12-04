// 一次性脚本（不提交）：用真卡片渲染函数打一张卡片出来，作为证据读数。
import { approvalCardLines, approvalCardHtml } from "./gui/frontend/dist/interaction-card.js";

const proposal = {
  intent: "调用工具 write_file：write_file {\"path\":\"docs/arch/hitl-control-plane.md\"}",
  lineage: ["fact:tool:write_file", "fact:session:sess-7", "proof:args-sha256:9883fa5a5e3c945b"],
  touches: {
    paths: ["docs/arch/hitl-control-plane.md"],
    unknown: ["commands", "hosts", "permissions"],
  },
  blast_radius:
    "未申报具体影响面：write_file 可能改动工作区文件或外部状态；这里只有工具簇的风险档 Risk=high 作为上界近似（属推测，非事实）。",
  reversibility: "unknown",
  rollback_plan:
    "未申报回滚方案（可逆性 unknown）。放行前的正确做法是先立可逆点：wi-p5-checkpoint 的 worktree ref + 会话 revision 一建立，本动作就能一键回到批准前。",
  evidence_refs: [
    "fact:tool-preview:write_file {\"path\":\"docs/arch/hitl-control-plane.md\"}",
    "proof:args-sha256:9883fa5a5e3c945b",
    "fog:risk-label:high",
    "fact:permission-gate:write_file",
  ],
  cost: "1 次工具调用（write_file）；等人的窗口 2m0s，超时后默认不执行。",
  idempotency_key: "tool:write_file|session:sess-7|args:9883fa5a5e3c945b",
  expires_at: "2026-11-05T09:32:00Z",
};

console.log(approvalCardLines(proposal).join("\n"));
console.log("\n--- HTML 片段长度（渲染面自检）:", approvalCardHtml(proposal).length, "字节；NULL 提案 →", approvalCardLines(null).join(""));
