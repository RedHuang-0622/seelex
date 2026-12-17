package approval_test

// alwaysask_card_proposal_test.go —— full 档下的 AlwaysAsk 卡：**开得出来，也得有提案**。
//
// 现场（2026-12）：主会话权限档已切到 full，`im_send`（真正对外/不可逆的 AlwaysAsk）仍然
// 开卡（这是结构性判据，见 broker_test.go 的 TestAlwaysAskPermissionRequestNeverAutoApproved），
// 但 GUI 那张卡红字写着「本卡没有提案」。开卡侧其实填了提案——丢在驱动侧投影上
// （判据见 driver/hubclient 与 gui 的用例）。本用例钉住 broker 这一侧的事实：
// AlwaysAsk + full 自动放行同时在场的这条分支**不会顺手把提案抹掉**，
// 也不会因为提案在就改变"必须问一次"的结论。

import (
	"context"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestAlwaysAskCardUnderFullAccessKeepsProposal(t *testing.T) {
	broker := approval.NewApprovalBroker(nil)
	defer broker.Shutdown()
	broker.SetPermissionAutoApprovalFor("session-parent", true)

	proposal := completeProposal()
	request := contract.ApprovalRequest{
		ID:        "appr-im-send-1",
		SessionID: "session-parent",
		Question:  "允许执行 im_send 吗",
		Options:   []model.InteractionOption{{ID: "allow", Label: "允许执行"}, {ID: "deny", Label: "拒绝"}},
		Risk:      "high",
		ToolName:  "im_send",
		Preview:   "im_send(...)",
		Timeout:   time.Second,
		// 权限门填的三格（boot/sessiondapp/permission.go 的 NewPermissionBridge）。
		PermissionRequest: true,
		AlwaysAsk:         true,
		Proposal:          &proposal,
	}

	result := make(chan error, 1)
	go func() {
		decision, err := broker.Request(context.Background(), request)
		if err == nil && decision.OptionID != "allow" {
			err = context.Canceled
		}
		result <- err
	}()

	pending := waitForPending(t, broker, request.ID, time.Second)
	if pending.Interaction.Proposal == nil {
		t.Fatal("full 档下 AlwaysAsk 卡的提案没了：卡片上只剩问题，人只能凭语气点头")
	}
	if pending.Interaction.Proposal.Intent != proposal.Intent {
		t.Fatalf("待批卡片的 intent = %q，期望 %q",
			pending.Interaction.Proposal.Intent, proposal.Intent)
	}
	if pending.SessionID != "session-parent" {
		t.Fatalf("待批卡归属会话 = %q，期望 session-parent（裁决要按它定位）", pending.SessionID)
	}

	if err := broker.Resolve(request.ID, contract.ApprovalDecision{OptionID: "allow"}); err != nil {
		t.Fatalf("用户显式 allow 结案失败：%v", err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("显式 allow 后 Request 仍失败：%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("显式 allow 后 broker.Request 没有返回")
	}
}
