package sessiondapp_test

// permission_bridge_always_option_test.go —— 权限 v2 不提供逐工具 always：
// 权限桥接器传给审批卡的选项必须剔除 key="always"（保留其余选项顺序/文案），
// 回执 Remember 恒 false、不设持久 Scope，旧 "always" 决议降级为单次 allow。
// 会话级可撤销全权由 full 模式（broker 自动放行）提供，不靠 always。

import (
	"context"
	"testing"
	"time"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/boot"
	contract "github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// captureApprovalBroker 捕获桥接器交给 broker 的 ApprovalRequest，并返回预置决议。
type captureApprovalBroker struct {
	decision application.ApprovalDecision
	requests []contract.ApprovalRequest
}

func (b *captureApprovalBroker) SetObserver(func(sessionID, requestID string, interaction *model.Interaction)) {
}
func (b *captureApprovalBroker) SetPermissionAutoApproval(bool)            {}
func (b *captureApprovalBroker) SetPermissionAutoApprovalFor(string, bool) {}
func (b *captureApprovalBroker) Resolve(string, contract.ApprovalDecision) error {
	return nil
}
func (b *captureApprovalBroker) ResolveAll(contract.ApprovalDecision) int            { return 0 }
func (b *captureApprovalBroker) ResolveAllFor(string, contract.ApprovalDecision) int { return 0 }
func (b *captureApprovalBroker) Pending() []contract.PendingApproval                 { return nil }
func (b *captureApprovalBroker) PendingBySession(string) []model.Interaction         { return nil }
func (b *captureApprovalBroker) Shutdown()                                           {}
func (b *captureApprovalBroker) Request(ctx context.Context, request application.ApprovalRequest) (application.ApprovalDecision, error) {
	b.requests = append(b.requests, request)
	return b.decision, nil
}

func TestPermissionBridgeDropsAlwaysOptionAndNeverRemembers(t *testing.T) {
	broker := &captureApprovalBroker{decision: application.ApprovalDecision{OptionID: "allow"}}
	handler := boot.NewPermissionBridge(broker)

	request := toolspermission.ApprovalRequest{
		ID:        "approval-no-always",
		ToolName:  "bash",
		Arguments: `{"command":"git status"}`,
		Preview:   "git status",
		Risk:      "high",
		SessionID: "sess-no-always",
		Timeout:   2 * time.Second,
		Options:   toolspermission.DefaultApproveOptions(),
	}
	response, err := handler(&toolspermission.ApprovalContext{
		Context: context.Background(),
		Request: request,
	})
	if err != nil {
		t.Fatalf("桥接器返回错误：%v", err)
	}
	if len(broker.requests) != 1 {
		t.Fatalf("broker 捕获请求数 = %d，期望 1", len(broker.requests))
	}
	captured := broker.requests[0]

	var gotKeys []string
	for _, opt := range captured.Options {
		gotKeys = append(gotKeys, opt.ID)
		if opt.ID == "always" {
			t.Fatalf("审批卡仍带 always 选项：%+v", captured.Options)
		}
	}
	wantKeys := []string{"allow", "deny"}
	if len(gotKeys) != len(wantKeys) || gotKeys[0] != wantKeys[0] || gotKeys[1] != wantKeys[1] {
		t.Fatalf("选项 ID = %v，期望 %v（保持原顺序）", gotKeys, wantKeys)
	}
	if captured.Options[0].Label != "允许执行" || captured.Options[1].Label != "拒绝" {
		t.Fatalf("选项文案被改写：%+v", captured.Options)
	}

	if response.Choice != "allow" {
		t.Fatalf("回执 Choice = %q，期望 allow", response.Choice)
	}
	if response.Remember {
		t.Fatal("回执 Remember = true：权限 v2 不应建立持久授权")
	}
	if response.Scope != "" {
		t.Fatalf("回执 Scope = %q，期望空（单次放行，不设持久 scope）", response.Scope)
	}
}

func TestPermissionBridgeNormalizesLegacyAlwaysDecisionToAllowOnce(t *testing.T) {
	broker := &captureApprovalBroker{decision: application.ApprovalDecision{OptionID: "always"}}
	handler := boot.NewPermissionBridge(broker)

	response, err := handler(&toolspermission.ApprovalContext{
		Context: context.Background(),
		Request: toolspermission.ApprovalRequest{
			ID:        "approval-legacy-always",
			ToolName:  "bash",
			Arguments: `{"command":"git status"}`,
			Preview:   "git status",
			Risk:      "high",
			SessionID: "sess-legacy-always",
			Timeout:   2 * time.Second,
			Options: []toolspermission.ApproveOption{
				{Key: "allow", Label: "同意"},
				{Key: "always", Label: "始终允许"},
				{Key: "deny", Label: "拒绝"},
			},
		},
	})
	if err != nil {
		t.Fatalf("桥接器返回错误：%v", err)
	}
	if response.Choice != "allow" {
		t.Fatalf("旧 always 决议应降级为 allow，实际 Choice = %q", response.Choice)
	}
	if response.Remember {
		t.Fatal("旧 always 决议仍被映射为 Remember=true")
	}
	if response.Scope != "" {
		t.Fatalf("旧 always 决议设置了持久 Scope = %q", response.Scope)
	}
}
