package hubclient

// approval_proposal_projection_test.go —— 审批卡"提案不能丢"的投影判据。
//
// 现场（2026-12）：GUI 弹出的 session_spawn 审批卡红字写着「本卡没有提案
// （intent / 依据 / 影响面 / 回滚方案都未上报）」。开卡侧（权限门
// `NewPermissionBridge`）其实把十字段填齐并过了 `ApprovalRequest.Validate()`，
// 板子的 `InteractionView.proposal`（v4）也原样带着——丢在**驱动侧的投影**上：
// `port.Interaction` 没有这两格，`snapshotOf` 于是把它们扔了。
//
// 这两条判据钉住 `snapshotOf` 的搬运：提案/执行面逐字过去，缺席就保持缺席
// （不补一份空十字段——空十字段 = 假证据，读面必须能如实显示"没有提案"）。

import (
	"encoding/json"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestSnapshotProjectionKeepsApprovalProposalAndExecution(t *testing.T) {
	proposal := json.RawMessage(`{"intent":"调用工具 session_spawn：派子代理重试",` +
		`"lineage":["fact:tool:session_spawn"],"reversibility":"unknown"}`)
	execution := json.RawMessage(`{"provider":"local","isolation":"cwd_gate","policy_hash":"h1"}`)
	snapshot := snapshotOf(contracthub.SessionSnapshotResult{
		SessionID: "sess-1",
		Interaction: &contracthub.InteractionView{
			ID:        "appr-1",
			Question:  "允许执行 session_spawn 吗",
			Risk:      "high",
			ToolName:  "session_spawn",
			Options:   []contracthub.InteractionOption{{ID: "allow", Label: "允许执行"}},
			Proposal:  proposal,
			Execution: execution,
		},
	})
	if snapshot.Interaction == nil {
		t.Fatal("待决项没进投影：卡片整张都不该消失")
	}
	if string(snapshot.Interaction.Proposal) != string(proposal) {
		t.Fatalf("proposal 在快照投影里被改了：\n得 %s\n想 %s", snapshot.Interaction.Proposal, proposal)
	}
	if string(snapshot.Interaction.Execution) != string(execution) {
		t.Fatalf("execution 在快照投影里被改了：\n得 %s\n想 %s", snapshot.Interaction.Execution, execution)
	}
	// 归属会话是裁决的定位键（interaction.answer 按它送），必须一起带出来。
	if snapshot.SessionID != "sess-1" {
		t.Fatalf("快照会话归属 = %q", snapshot.SessionID)
	}
}

// TestSnapshotProjectionKeepsMissingProposalMissing：板子没带提案时投影也不许
// 自己造一格出来——"缺席"是要如实显示的事实（§3.4）。
func TestSnapshotProjectionKeepsMissingProposalMissing(t *testing.T) {
	snapshot := snapshotOf(contracthub.SessionSnapshotResult{
		SessionID:   "sess-1",
		Interaction: &contracthub.InteractionView{ID: "appr-2", Question: "老宿主只报了问题"},
	})
	if snapshot.Interaction == nil {
		t.Fatal("待决项没进投影")
	}
	if len(snapshot.Interaction.Proposal) != 0 || len(snapshot.Interaction.Execution) != 0 {
		t.Fatalf("没有提案却被补了一格：proposal=%q execution=%q",
			snapshot.Interaction.Proposal, snapshot.Interaction.Execution)
	}
}
