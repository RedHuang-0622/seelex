package gui

// driver_interaction_proposal_test.go —— split 形态 GUI 的审批卡两处判据：
//
//	1. **提案贯通**：板子（`contract/hub.InteractionView`，v4）带 proposal/execution，
//	   驱动折成 `protocol.Interaction` 时必须原样带着——否则前端落到
//	   `approvalCardMissingHtml`，人对着"本卡没有提案"拍板（§3.1 I2）。
//	2. **裁决按卡片归属会话送**：`interaction.answer` 的 session_id 是板子定位
//	   待决项的唯一键。此前一律填"当前视图会话"，人换到别的会话后点那张卡 →
//	   板子答 SESSION_NOT_FOUND → 卡永远结不掉、那一轮堵在 broker.Request 上。
//	   卡片自己写着归属，就按它送。

import (
	"context"
	"encoding/json"
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

func driverTestProposal(t *testing.T) json.RawMessage {
	t.Helper()
	return json.RawMessage(`{"intent":"调用工具 session_spawn：派子代理重试",` +
		`"lineage":["fact:tool:session_spawn"],"touches":{"paths":["a.go"]},` +
		`"blast_radius":"未申报具体影响面","reversibility":"unknown",` +
		`"rollback_plan":"未申报回滚方案","evidence_refs":["fact:permission-gate:session_spawn"],` +
		`"cost":"1 次工具调用","idempotency_key":"tool:session_spawn|args:abc","expires_at":"unknown"}`)
}

// TestDriverInteractionCardCarriesProposal：投影缺一格，卡片上就是"没有提案"。
func TestDriverInteractionCardCarriesProposal(t *testing.T) {
	proposal := driverTestProposal(t)
	execution := json.RawMessage(`{"provider":"local","isolation":"cwd_gate"}`)
	projected := projectDriverSnapshot(port.Snapshot{
		SessionID: "sess-parent",
		Interaction: &port.Interaction{
			ID:        "appr-1",
			Question:  "允许执行 session_spawn 吗",
			Risk:      "high",
			ToolName:  "session_spawn",
			Preview:   "session_spawn(...)",
			Options:   []port.InteractionOption{{ID: "allow", Label: "允许执行"}},
			Proposal:  proposal,
			Execution: execution,
		},
	}, nil)
	if projected.Interaction == nil {
		t.Fatal("待决项没进快照：卡片整张都不该消失")
	}
	if projected.Interaction.Proposal == nil {
		t.Fatal("proposal 在驱动投影里丢了：前端会渲染成「本卡没有提案」")
	}
	if projected.Interaction.Proposal.Intent == "" || projected.Interaction.Proposal.Reversibility == "" {
		t.Fatalf("proposal 字段没搬全：%+v", projected.Interaction.Proposal)
	}
	if projected.Interaction.Execution == nil || projected.Interaction.Execution.Provider != "local" {
		t.Fatalf("execution 没搬过来：%+v", projected.Interaction.Execution)
	}
	if projected.Interaction.SessionID != "sess-parent" {
		t.Fatalf("卡片归属会话 = %q，期望 sess-parent（裁决按它定位）", projected.Interaction.SessionID)
	}
}

// TestDriverInteractionCardKeepsMissingProposalMissing：板子没带提案时不许编一格。
func TestDriverInteractionCardKeepsMissingProposalMissing(t *testing.T) {
	projected := projectDriverSnapshot(port.Snapshot{
		SessionID:   "sess-1",
		Interaction: &port.Interaction{ID: "appr-2", Question: "老宿主只报了问题", Risk: "low"},
	}, nil)
	if projected.Interaction == nil || projected.Interaction.Proposal != nil {
		t.Fatalf("没有提案却被补了一张：%+v", projected.Interaction)
	}
}

// TestDriverInteractionResolveUsesCardOwnership：裁决按卡片归属会话送，不按视图会话。
func TestDriverInteractionResolveUsesCardOwnership(t *testing.T) {
	owner := &DriverView{}
	// 视图还停在父会话的另一张卡/另一个会话上也一样：卡片归属优先。
	owner.Select("sess-child")
	owner.noteInteractionOwnerLocked("sess-parent", &protocol.Interaction{ID: "appr-1"})
	answers := &stubAnswers{}
	interaction := &driverInteraction{view: owner, answers: answers}

	if err := interaction.Resolve(context.Background(), "appr-1", "allow"); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(answers.requests) != 1 {
		t.Fatalf("interaction.answer 没有被调用：%+v", answers.requests)
	}
	if answers.requests[0].SessionID != "sess-parent" {
		t.Fatalf("裁决送到了 %q，期望卡片归属会话 sess-parent（送错会话 = 卡永远结不掉）",
			answers.requests[0].SessionID)
	}
}

// TestDriverInteractionResolveFallsBackToViewSession：归属未知时回退视图会话
// （视图会话上那张卡的老行为不变）。
func TestDriverInteractionResolveFallsBackToViewSession(t *testing.T) {
	owner := &DriverView{}
	owner.Select("sess-view")
	answers := &stubAnswers{}
	interaction := &driverInteraction{view: owner, answers: answers}

	if err := interaction.Resolve(context.Background(), "appr-unknown", "allow"); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(answers.requests) != 1 || answers.requests[0].SessionID != "sess-view" {
		t.Fatalf("回退视图会话失败：%+v", answers.requests)
	}
}

// TestDriverInteractionResolveWithoutAnySessionRefuses：既无归属又无视图会话时
// 必须显式拒绝，不能拿空 session_id 去打板子。
func TestDriverInteractionResolveWithoutAnySessionRefuses(t *testing.T) {
	answers := &stubAnswers{}
	interaction := &driverInteraction{view: &DriverView{}, answers: answers}
	if err := interaction.Resolve(context.Background(), "appr-1", "allow"); err == nil {
		t.Fatal("没有任何会话归属却把裁决发出去了（空 session_id 只会换来一条 SESSION_NOT_FOUND）")
	}
	if len(answers.requests) != 0 {
		t.Fatalf("拒绝开单前不该有 RPC：%+v", answers.requests)
	}
}
