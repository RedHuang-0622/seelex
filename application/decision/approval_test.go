package decision

import (
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

func request(id string) contract.ApprovalRequest {
	return contract.ApprovalRequest{
		ID:        id,
		SessionID: "sess-a",
		Question:  "允许执行 bash：rm -rf build/？",
		Options: []model.InteractionOption{
			{ID: "allow", Label: "允许"},
			{ID: "deny", Label: "拒绝"},
		},
		Risk:              "high",
		ToolName:          "bash",
		Preview:           "$ rm -rf build/",
		Timeout:           time.Second,
		PermissionRequest: true,
	}
}

var at = time.UnixMilli(1_762_000_000_000)

// TestFromApprovalFillsWhatTheContractLacks 钉住映射口径：能填的从审批记录搬，
// 填不到的留 unknown 且**留痕**（fog 级证据），不许静默当 low。
func TestFromApprovalFillsWhatTheContractLacks(t *testing.T) {
	entry, err := FromApproval(request("approval-1"), ApprovalMeta{At: at})
	if err != nil {
		t.Fatalf("映射失败: %v", err)
	}
	if entry.Kind != dto.DecisionKindProposal || entry.ID != "approval-1" {
		t.Fatalf("条目身份不对：%+v", entry)
	}
	if entry.Reversibility != dto.DecisionReversibilityUnknown {
		t.Fatalf("契约里没有可逆性时必须是 unknown，实际 %q", entry.Reversibility)
	}
	if entry.Worst.Level != dto.DecisionImpactHigh {
		t.Fatalf("没有显式影响面时应退化成 Risk 档位，实际 %q", entry.Worst.Level)
	}
	if entry.ProposalDigest != "" {
		t.Fatal("指纹该由落盘侧盖章（开点那一刻），映射阶段不该自己造")
	}
	var fogged bool
	for _, evidence := range entry.Evidence {
		if evidence.Grade == dto.DecisionEvidenceFog && strings.Contains(evidence.Note, "上界近似") {
			fogged = true
		}
	}
	if !fogged {
		t.Fatalf("退化算出的影响面必须留一条 fog 证据，实际 %+v", entry.Evidence)
	}
}

// TestFromApprovalRejectsImplicitTime：账本不许「现在」这种隐式时间。
func TestFromApprovalRejectsImplicitTime(t *testing.T) {
	if _, err := FromApproval(request("approval-2"), ApprovalMeta{}); err == nil {
		t.Fatal("缺 At 应被拒")
	}
}

// TestDecisionRowBindsProposalDigest：结案条目的指纹必须由提案现算，
// 且提案信息面一变，同一份结案就再也对不上（落盘时会 ErrDigestMismatch）。
func TestDecisionRowBindsProposalDigest(t *testing.T) {
	proposal, err := FromApproval(request("approval-3"), ApprovalMeta{At: at})
	if err != nil {
		t.Fatalf("映射提案失败: %v", err)
	}
	row, err := FromApprovalDecision(request("approval-3"), proposal, "deny", "别删", dto.DecisionActor{}, at.Add(time.Minute))
	if err != nil {
		t.Fatalf("映射结案失败: %v", err)
	}
	if row.ProposalDigest != dto.DecisionProposalDigest(proposal) {
		t.Fatal("结案条目的指纹没有绑定提案")
	}
	if row.Actor.Kind != dto.DecisionActorUser {
		t.Fatalf("没给主体时默认记成 user，实际 %q", row.Actor.Kind)
	}
	if row.Ref != proposal.ID || row.Chosen != "deny" {
		t.Fatalf("结案条目指向不对：%+v", row)
	}
	drifted := proposal
	drifted.Worst = dto.DecisionImpact{Level: dto.DecisionImpactCritical, Summary: "会删掉未提交产物"}
	if dto.DecisionProposalDigest(drifted) == row.ProposalDigest {
		t.Fatal("影响面变了指纹却没变：那「当时看到什么」就无从对账")
	}
}
