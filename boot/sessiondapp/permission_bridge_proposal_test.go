package sessiondapp_test

import (
	"context"
	"errors"
	"testing"
	"time"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	"github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/boot"
	contract "github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 判据 1+2 的**接线判据**（wi-p5-proposal）：真正的权限门（NewPermissionBridge）
// 开的卡必须带完整提案——不是"填提案的代码写好了但没接上"。
//
// 走的是真 broker + 真桥接器：等窗口里从 broker 的待批集合里读那张卡，
// 逐格核对，然后由人（测试）点 allow 收尾。
func TestPermissionBridgeOpensCardWithCompleteProposal(t *testing.T) {
	broker := approval.NewApprovalBroker(nil)
	handler := boot.NewPermissionBridge(broker)

	request := toolspermission.ApprovalRequest{
		ID:        "approval-bridge-1",
		ToolName:  "bash",
		Arguments: `{"command":"git commit -m x"}`,
		Preview:   "git commit -m x",
		Risk:      "high",
		SessionID: "sess-bridge",
		Timeout:   2 * time.Second,
		Options: []toolspermission.ApproveOption{
			{Key: "allow", Label: "同意"},
			{Key: "deny", Label: "拒绝"},
		},
	}

	type outcome struct {
		response *toolspermission.ApprovalResponse
		err      error
	}
	done := make(chan outcome, 1)
	go func() {
		response, err := handler(&toolspermission.ApprovalContext{
			Context: context.Background(),
			Request: request,
		})
		done <- outcome{response: response, err: err}
	}()

	pending := waitForBrokerPending(t, broker, request.ID, 2*time.Second)
	proposal := pending.Interaction.Proposal
	if proposal == nil {
		t.Fatal("权限门开的卡没带提案：卡片上没有任何证据面（I2 无证据不请求）")
	}
	if err := proposal.Validate(); err != nil {
		t.Fatalf("权限门开的卡提案不完整：%v", err)
	}
	if len(proposal.Touches.Commands) == 0 || proposal.Touches.Commands[0] != "git commit -m x" {
		t.Fatalf("命令面 = %v，期望就是那条命令（人点同意前必须看到跑什么）", proposal.Touches.Commands)
	}
	if proposal.Reversibility != model.ReversibilityUnknown {
		t.Fatalf("bash 的可逆性 = %q，期望 unknown", proposal.Reversibility)
	}
	if proposal.ExpiresAt == model.Unknown || proposal.ExpiresAt == "" {
		t.Fatalf("有超时窗口却没写到期时刻：%q", proposal.ExpiresAt)
	}

	if err := broker.Resolve(request.ID, contract.ApprovalDecision{OptionID: "allow"}); err != nil {
		t.Fatalf("结案失败：%v", err)
	}
	result := <-done
	if result.err != nil {
		t.Fatalf("桥接器返回错误：%v", result.err)
	}
	if result.response.Choice != "allow" {
		t.Fatalf("桥接器回执 Choice = %q，期望 allow", result.response.Choice)
	}
	if result.response.RequestID != request.ID {
		t.Fatalf("回执 RequestID = %q，期望 %q", result.response.RequestID, request.ID)
	}
	t.Logf("接线读数：待批卡 ID=%s 提案 unknown 格=%v 到期=%s，结案回执=%q",
		pending.Interaction.ID, proposal.UnknownFields(), proposal.ExpiresAt, result.response.Choice)
}

// 缺证据就不开卡（I2）：桥接器手里的请求如果拼不出完整提案，**当次调用必须失败**，
// 而不是降级成一张裸卡。这里直接对一张裸卡调契约校验，验证闸门确实在契约层
// （bridge 只是调用它）。
func TestApprovalCardGateRejectsBareCard(t *testing.T) {
	bare := contract.ApprovalRequest{ID: "approval-bare", Question: "允许执行 bash 吗", ToolName: "bash"}
	err := bare.Validate()
	if err == nil {
		t.Fatal("裸卡（无提案）通过了校验：契约层的 I2 闸门失效")
	}
	if !errors.Is(err, contract.ErrProposalMissing) {
		t.Fatalf("拒绝理由不是 ErrProposalMissing：%v", err)
	}
}

func waitForBrokerPending(t *testing.T, broker *approval.ApprovalBroker, id string, budget time.Duration) contract.PendingApproval {
	t.Helper()
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		for _, entry := range broker.Pending() {
			if entry.Interaction.ID == id {
				return entry
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("等待权限门的待批 %q 超时", id)
	return contract.PendingApproval{}
}
