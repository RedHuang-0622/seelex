package im

// approval_delegation_test.go —— 2026-11-22 用户裁决在 IM 通道的落点：
// **审批点只在委派面**。被委派执行面（worker / teammate / subagent 会话）不应
// 产生审批卡；即使上游误发了一条 approval.opened，驱动也只认已绑定的 master 会话，
// 不会把 worker 会话的卡渲染到人类聊天里（否则权限往返就污染了人类通道与上下文）。

import (
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// TestApprovalCardForWorkerSessionIsNotRendered：worker 会话的 approval.opened
// 不投递到任何 chat（它不是绑定了渠道的 master 会话）。
func TestApprovalCardForWorkerSessionIsNotRendered(t *testing.T) {
	_, adapter, observations, _ := startDriverWith(t, nil)

	observations.push(approvalOpenedPush("goal-a2a-worker", contracthub.InteractionView{
		ID:       "card-worker",
		Question: "worker 想执行 git push --force",
		Risk:     "覆盖远端历史",
		ToolName: "bash",
		Options:  []contracthub.InteractionOption{{ID: "allow", Label: "允许"}},
	}))
	time.Sleep(100 * time.Millisecond)

	if sent := adapter.outgoing(); len(sent) != 0 {
		t.Fatalf("worker 会话的审批卡不该出现在 IM 通道：%+v", sent)
	}
}
