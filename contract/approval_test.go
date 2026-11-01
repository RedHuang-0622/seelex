package contract_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 判据 1（契约入口，wi-p5-proposal）：**没有提案的审批请求不许开卡**。
// 这是 HITL §3.1 I2「无证据不请求」在契约层的那一闸：老调用方（TUI 夹具、
// 进程内旧面）如果照旧只填 Question/Options，会在这里被显式拒绝，而不是
// 让界面渲染一张"裸问一句"的卡。
func TestApprovalRequestWithoutProposalIsRejected(t *testing.T) {
	request := contract.ApprovalRequest{
		ID:        "approval-1",
		SessionID: "s1",
		Question:  "允许执行 bash 吗",
		Options:   []model.InteractionOption{{ID: "allow", Label: "同意"}},
		Risk:      "high",
		ToolName:  "bash",
	}
	err := request.Validate()
	if !errors.Is(err, contract.ErrProposalMissing) {
		t.Fatalf("无提案的请求没有被显式拒绝（err=%v）：缺证据的卡片正是橡皮章审批的入口", err)
	}
	t.Logf("拒绝读数：%v", err)
}

// 判据 1（另一档）：带了提案但缺格，同样拒绝——拒绝理由要能逐项回报。
func TestApprovalRequestWithIncompleteProposalIsRejected(t *testing.T) {
	request := contract.ApprovalRequest{
		ID:       "approval-2",
		Proposal: &contract.Proposal{Intent: "改一个文件"},
	}
	err := request.Validate()
	if !errors.Is(err, model.ErrProposalIncomplete) {
		t.Fatalf("缺格提案没有被拒绝（err=%v）", err)
	}
	for _, field := range []string{"lineage", "touches.paths", "blast_radius", "reversibility",
		"rollback_plan", "evidence_refs", "cost", "idempotency_key", "expires_at"} {
		if !strings.Contains(err.Error(), field) {
			t.Fatalf("拒绝理由里没点出 %q：%v", field, err)
		}
	}
	t.Logf("拒绝读数：%v", err)
}
