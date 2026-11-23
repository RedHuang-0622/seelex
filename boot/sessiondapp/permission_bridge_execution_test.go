package sessiondapp_test

// permission_bridge_execution_test.go —— 审批卡的**执行面**接线判据（2026-11-20
// 沙箱改造 M5）：权限中间件把计划执行面写进 ctx 后，真桥开的卡必须带
// execution 摘要 + Question 追加执行面行——人批准的是"命令 + 沙箱组合"。
//
// 反向对照：ctx 不带计划面（非进程类/老面）时卡上没有执行面——不编一张假卡。

import (
	"context"
	"testing"
	"time"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	"github.com/RedHuang-0622/seelex/backend/limit/approval"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/boot"
	contract "github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func openCardWithPlannedExecution(t *testing.T, planned *toolreg.PlannedExecution) contract.PendingApproval {
	t.Helper()
	broker := approval.NewApprovalBroker(nil)
	handler := boot.NewPermissionBridge(broker)

	request := toolspermission.ApprovalRequest{
		ID:        "approval-exec-1",
		ToolName:  "bash",
		Arguments: `{"command":"go test ./..."}`,
		Preview:   "go test ./...",
		Risk:      "medium",
		SessionID: "sess-exec",
		Timeout:   2 * time.Second,
		Options: []toolspermission.ApproveOption{
			{Key: "allow", Label: "同意"},
			{Key: "deny", Label: "拒绝"},
		},
	}

	done := make(chan error, 1)
	go func() {
		ctx := context.Background()
		if planned != nil {
			ctx = toolreg.WithPlannedExecution(ctx, *planned)
		}
		_, err := handler(&toolspermission.ApprovalContext{Context: ctx, Request: request})
		done <- err
	}()

	pending := waitForBrokerPending(t, broker, request.ID, 2*time.Second)
	// 收尾：结掉卡让桥的等待返回（不关心后续回执，只核对卡面）。
	_ = broker.Resolve(request.ID, contract.ApprovalDecision{OptionID: "deny"})
	if err := <-done; err != nil {
		t.Fatalf("桥接器返回错误：%v", err)
	}
	return pending
}

func TestPermissionBridgeCardCarriesExecutionSummary(t *testing.T) {
	planned := toolreg.PlannedExecution{
		Tool:  "bash",
		Class: dto.ExecutionClassProcess,
		Spec:  dto.SandboxSpec{Mode: dto.SandboxCWDGate, Network: dto.NetworkAll},
		Summary: dto.ExecutionSummary{
			Provider: "auto", Isolation: "cwd_gate", NetworkPolicy: dto.NetworkAll,
			EnvScrubbed: true, PolicyHash: "abc123def4567890",
		},
		Mode: dto.SandboxCWDGate,
	}
	pending := openCardWithPlannedExecution(t, &planned)

	card := pending.Interaction.Execution
	if card == nil {
		t.Fatal("进程类调用的审批卡没带执行面摘要：人看不到自己批准的沙箱组合")
	}
	if card.Isolation != string(dto.SandboxCWDGate) || card.PolicyHash == "" {
		t.Fatalf("执行面摘要缺柱子（isolation/policy_hash）：%+v", card)
	}
	if card.Isolation == string(dto.SandboxStrict) {
		t.Fatal("cwd_gate 计划面不许谎报 strict")
	}
	if !containsLine(pending.Interaction.Question, "沙箱档位 cwd_gate", "policy_hash=") {
		t.Fatalf("Question 必须追加执行面行（档位 + 哈希）：%q", pending.Interaction.Question)
	}
}

// TestPermissionBridgeCardWithoutPlannedExecution 阴性对照：ctx 没带计划面时，
// 卡上没有执行面（不渲染、也不编默认值）。
func TestPermissionBridgeCardWithoutPlannedExecution(t *testing.T) {
	pending := openCardWithPlannedExecution(t, nil)
	if pending.Interaction.Execution != nil {
		t.Fatalf("没有计划面却渲染了执行面：%+v", pending.Interaction.Execution)
	}
}

func containsLine(text string, needles ...string) bool {
	for _, needle := range needles {
		if !contains(text, needle) {
			return false
		}
	}
	return true
}

func contains(text, needle string) bool {
	for index := 0; index+len(needle) <= len(text); index++ {
		if text[index:index+len(needle)] == needle {
			return true
		}
	}
	return false
}
