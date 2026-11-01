package approval_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 判据 3（wi-p5-proposal）：**超时默认不执行**——等窗口过去后，
// 审批以错误结束（工具拿不到放行），broker 的待批集合清空，且没有任何
// "动作"发生。这不是新行为（broker 一直是 `Timeout<=0`/超时返回错误），
// 本用例把它钉成判据：扩提案字段时不许把这条语义改松。
//
// "动作"用计数器模拟工具的真实执行：只有拿到 `allow` 决议才 +1。
func TestApprovalTimeoutExecutesNothing(t *testing.T) {
	broker := approval.NewApprovalBroker(nil)
	executed := 0
	proposal := completeProposal()

	request := contract.ApprovalRequest{
		ID:        "approval-timeout-1",
		SessionID: "sess-timeout",
		Question:  "允许执行 bash 吗",
		Options:   []model.InteractionOption{{ID: "allow", Label: "同意"}, {ID: "deny", Label: "拒绝"}},
		Risk:      "high",
		ToolName:  "bash",
		Preview:   "rm -rf build/",
		Timeout:   80 * time.Millisecond,
		Proposal:  &proposal,
	}

	type outcome struct {
		decision contract.ApprovalDecision
		err      error
	}
	done := make(chan outcome, 1)
	go func() {
		decision, err := broker.Request(context.Background(), request)
		done <- outcome{decision: decision, err: err}
	}()

	// 等窗口里，卡片必须带着提案（人在这段时间才有机会看到证据）。
	pending := waitForPending(t, broker, request.ID, time.Second)
	if pending.Interaction.Proposal == nil {
		t.Fatal("待批交互没带提案：卡片上会没有任何证据面")
	}
	if pending.Interaction.Proposal.IdempotencyKey != proposal.IdempotencyKey {
		t.Fatalf("待批交互的幂等键 = %q，期望 %q",
			pending.Interaction.Proposal.IdempotencyKey, proposal.IdempotencyKey)
	}

	result := <-done
	if result.err == nil {
		t.Fatalf("超时后 Request 仍返回成功（decision=%+v）：超时必须默认不执行", result.decision)
	}
	if !errors.Is(result.err, context.DeadlineExceeded) {
		t.Fatalf("超时错误 = %v，期望包住 context.DeadlineExceeded", result.err)
	}
	if result.decision.OptionID != "" {
		t.Fatalf("超时后仍带回决议 OptionID=%q：等于替人做了放行", result.decision.OptionID)
	}
	// 工具侧口径：只有 allow 才真的执行。
	if result.err == nil && result.decision.OptionID == "allow" {
		executed++
	}
	if executed != 0 {
		t.Fatalf("超时后发生了 %d 次动作：默认不执行被破坏", executed)
	}
	if left := broker.Pending(); len(left) != 0 {
		t.Fatalf("超时后待批集合仍有 %d 笔：卡会一直挂着", len(left))
	}
	t.Logf("超时读数：err=%v option=%q 动作次数=%d 待批余量=%d",
		result.err, result.decision.OptionID, executed, len(broker.Pending()))
}

// 反面对照：同一套计数器在人真的点了 allow 之后必须 +1。
// 没有这一条，上面那个 `executed == 0` 可能只是计数器坏了。
func TestApprovalResolveExecutesOnce(t *testing.T) {
	broker := approval.NewApprovalBroker(nil)
	executed := 0
	proposal := completeProposal()

	request := contract.ApprovalRequest{
		ID:        "approval-resolve-1",
		SessionID: "sess-resolve",
		Question:  "允许执行 bash 吗",
		Options:   []model.InteractionOption{{ID: "allow", Label: "同意"}},
		ToolName:  "bash",
		Preview:   "go build ./...",
		Timeout:   time.Second,
		Proposal:  &proposal,
	}
	type outcome struct {
		decision contract.ApprovalDecision
		err      error
	}
	done := make(chan outcome, 1)
	go func() {
		decision, err := broker.Request(context.Background(), request)
		done <- outcome{decision: decision, err: err}
	}()

	waitForPending(t, broker, request.ID, time.Second)
	if err := broker.Resolve(request.ID, contract.ApprovalDecision{OptionID: "allow"}); err != nil {
		t.Fatalf("结案失败：%v", err)
	}
	result := <-done
	if result.err != nil {
		t.Fatalf("已结案的请求仍报错：%v", result.err)
	}
	if result.decision.OptionID == "allow" {
		executed++
	}
	if executed != 1 {
		t.Fatalf("人点了 allow 但动作次数 = %d，期望 1（计数器口径本身要可信）", executed)
	}
}

func waitForPending(t *testing.T, broker *approval.ApprovalBroker, id string, budget time.Duration) contract.PendingApproval {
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
	t.Fatalf("等待待批 %q 超时：broker 里看不到这笔审批", id)
	return contract.PendingApproval{}
}

func completeProposal() contract.Proposal {
	return contract.Proposal{
		Intent:  "调用工具 bash：go build ./...",
		Lineage: []string{"fact:tool:bash", "proof:args-sha256:1122334455667788"},
		Touches: contract.Touches{
			Commands: []string{"go build ./..."},
			Unknown:  []string{model.TouchPaths, model.TouchHosts},
			Grades:   map[string]string{model.TouchCommands: model.GradeFact},
		},
		BlastRadius:    "未申报具体影响面；Risk=high 只是工具簇上界近似（Fog）。",
		Reversibility:  model.ReversibilityUnknown,
		RollbackPlan:   "未申报：放行前先立 checkpoint（worktree ref + 会话 revision）。",
		EvidenceRefs:   []string{"fact:tool-preview:go build ./...", "fog:risk-label:high"},
		Cost:           "1 次工具调用；等人的窗口 80ms，超时后默认不执行。",
		IdempotencyKey: "tool:bash|session:sess-timeout|args:1122334455667788",
		ExpiresAt:      time.Now().Add(time.Minute).Format(time.RFC3339),
	}
}
