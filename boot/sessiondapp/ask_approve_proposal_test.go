package sessiondapp_test

// ask_approve_proposal_test.go —— `ask_approve` 这张卡**也必须带提案**。
//
// 现场（2026-12）：GUI 弹出一张红字写着「本卡没有提案（intent / 依据 / 影响面 /
// 回滚方案都未上报）：只能凭问题本身拍板，信息不完整」。`ask_approve` 是生产侧
// 第二个 `broker.Request` 入口，此前直接开一张 `Proposal=nil` 的卡、也不过
// `Validate()`——契约允许 `Proposal=nil`，读面于是照 I2 如实渲染成"没有提案"。
// 现在它走与权限门同一份提案口径（`BuildPermissionProposal`），填不齐就不开卡。

import (
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/contract"
)

func TestBuildAskApproveProposalIsCompleteAndPassesContract(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	question := "要重试那个额度耗尽的子代理吗？"
	proposal, err := boot.BuildAskApproveProposal(question, "sess-7", at)
	if err != nil {
		t.Fatalf("ask_approve 提案生成失败：%v", err)
	}
	if err := proposal.Validate(); err != nil {
		t.Fatalf("生成的提案自身不合法：%v", err)
	}

	// 契约侧的判据（contract/approval_test.go）：没有提案的审批请求不许开卡。
	// 这里钉住"ask_approve 开的那张卡不再落到 ErrProposalMissing 上"。
	request := contract.ApprovalRequest{
		ID: "ask-1", Question: question, SessionID: "sess-7",
		Risk: "low", ToolName: "ask_approve", Proposal: &proposal,
	}
	if err := request.Validate(); err != nil {
		t.Fatalf("带提案的 ask_approve 请求仍被契约拒绝：%v", err)
	}

	// 做什么：意图里必须能读到「问的是什么」——问题就是这次动作的全部内容。
	if !strings.Contains(proposal.Intent, "ask_approve") {
		t.Fatalf("intent 没带工具名：%q", proposal.Intent)
	}
	if !strings.Contains(proposal.Intent, "重试那个额度耗尽的子代理") {
		t.Fatalf("intent 没带上被问的问题：%q", proposal.Intent)
	}
	// 影响面：ask_approve 只问一句、不动任何东西（只读白名单那一格），
	// 卡片要如实说清这一点，而不是含糊地说"可能改动工作区文件"。
	if !strings.Contains(proposal.BlastRadius, "只读") {
		t.Fatalf("blast_radius 没如实说明它不改工作区：%q", proposal.BlastRadius)
	}
	if proposal.Reversibility != "reversible" {
		t.Fatalf("reversibility = %q，问一句话不产生可回滚不了的副作用", proposal.Reversibility)
	}
	// 会话标识不得以裸串进卡片正文（卡片是用户可见文本）。
	if strings.Contains(proposal.BlastRadius+proposal.Intent+proposal.RollbackPlan, "sess-7") {
		t.Fatal("卡片正文里出现了裸 session id")
	}
}

// TestBuildAskApproveProposalWithoutQuestionKeepsUnknown：没有问题时也不许编——
// 该格如实 unknown（"没填"与"显式 unknown"是两件事，但都不许变成假话）。
func TestBuildAskApproveProposalWithoutQuestionKeepsUnknown(t *testing.T) {
	proposal, err := boot.BuildAskApproveProposal("  ", "", time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("空问题仍然要能开出一张完整（全显式 unknown）的提案：%v", err)
	}
	if err := proposal.Validate(); err != nil {
		t.Fatalf("空问题的提案不合法：%v", err)
	}
	if proposal.ExpiresAt != "unknown" {
		t.Fatalf("没有超时窗口却写了到期时刻：%q", proposal.ExpiresAt)
	}
}
