package decision_test

import (
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application/decision"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件钉的是**孤儿处置入账的映射口径**（wi-p5-orphan）：
//   - 提案行从盘上事实重建，缺什么就如实标缺（不编问题、不编选项）；
//   - 处置行是 orphan_dispose，且**不带** ProposalDigest（处置不是对信息面的裁决）；
//   - 整批组装：账本里已有提案行时只追加处置行（否则 ErrDuplicateID 会整批拒收）。

func orphanCard() *contracthub.InteractionView {
	return &contracthub.InteractionView{
		ID: "dec-orphan-1", Question: "允许删除 build/cache 吗？", Risk: "high",
		ToolName: "bash", Preview: "rm -rf build/cache",
		Options: []contracthub.InteractionOption{{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"}},
	}
}

func orphanFacts(card *contracthub.InteractionView) decision.OrphanApprovalFacts {
	return decision.OrphanApprovalFacts{
		SessionID: "sess-1", DecisionID: "dec-orphan-1",
		OpenedAt:  time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC),
		OpenedSeq: 41, HostUPID: "sess-1-e1-p4242-2026-11-01T12:00:00Z",
		Interaction: card,
	}
}

// TestFromOrphanApprovalFactsKeepsProjection —— 有投影时逐字保留（问题/选项/影响）。
func TestFromOrphanApprovalFactsKeepsProjection(t *testing.T) {
	entry, err := decision.FromOrphanApprovalFacts(orphanFacts(orphanCard()))
	if err != nil {
		t.Fatalf("重建提案行: %v", err)
	}
	if entry.Kind != dto.DecisionKindProposal {
		t.Fatalf("kind = %q，期望 proposal", entry.Kind)
	}
	if entry.ID != "approval-dec-orphan-1" {
		t.Fatalf("提案 ID = %q（必须与 ProposalID 口径一致）", entry.ID)
	}
	if entry.Question != "允许删除 build/cache 吗？" {
		t.Fatalf("问题被改写：%q", entry.Question)
	}
	if len(entry.Options) != 2 || entry.Options[0].ID != "approve" {
		t.Fatalf("选项表 = %+v", entry.Options)
	}
	if entry.Actor.Name != "bash" {
		t.Fatalf("发起方应为工具 bash，实际 %+v", entry.Actor)
	}
	if entry.Reversibility != dto.DecisionReversibilityUnknown {
		t.Fatalf("可逆性必须记 unknown（不猜），实际 %q", entry.Reversibility)
	}
	if entry.At != time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("开点时刻没沿用盘上事实：%d", entry.At)
	}
	assertEvidenceRef(t, entry, "hub:approval.opened#41")
}

// TestFromOrphanApprovalFactsMarksMissingProjection —— 投影缺失时留占位并标 fog。
func TestFromOrphanApprovalFactsMarksMissingProjection(t *testing.T) {
	entry, err := decision.FromOrphanApprovalFacts(orphanFacts(nil))
	if err != nil {
		t.Fatalf("重建提案行（无投影）: %v", err)
	}
	if entry.Question == "" || len(entry.Options) != 1 || entry.Options[0].ID != "unknown" {
		t.Fatalf("缺投影时应留占位（问题+unknown 选项），实际 %+v / %+v", entry.Question, entry.Options)
	}
	found := false
	for _, evidence := range entry.Evidence {
		if evidence.Ref == "approval-projection" && evidence.Grade == dto.DecisionEvidenceFog {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺投影必须在证据里标 fog（不许把缺信息画成事实）：%+v", entry.Evidence)
	}
}

// TestFromOrphanDisposeIsNotADecision —— 处置行不是结案行：没有 digest、结论在词表内。
func TestFromOrphanDisposeIsNotADecision(t *testing.T) {
	proposal, err := decision.FromOrphanApprovalFacts(orphanFacts(orphanCard()))
	if err != nil {
		t.Fatalf("重建提案行: %v", err)
	}
	dispose, err := decision.FromOrphanDispose(proposal, dto.DecisionDisposeVoid, "宿主已死",
		dto.DecisionActor{Kind: dto.DecisionActorUser, Surface: "tui"}, time.Now().UTC())
	if err != nil {
		t.Fatalf("生成处置行: %v", err)
	}
	if dispose.Kind != dto.DecisionKindOrphanDispose || dispose.Ref != proposal.ID {
		t.Fatalf("处置行形状不对：%+v", dispose)
	}
	if dispose.Chosen != dto.DecisionDisposeVoid {
		t.Fatalf("处置结论 = %q", dispose.Chosen)
	}
	if dispose.ProposalDigest != "" {
		t.Fatal("处置行不该带 ProposalDigest：它不是对信息面的裁决")
	}
	if dispose.Effect == "" {
		t.Fatal("处置行必须写 Effect（处置后的现场）")
	}
	if _, err := decision.FromOrphanDispose(proposal, "invalidate", "", dto.DecisionActor{}, time.Now()); err == nil {
		t.Fatal("词表外的处置结论应被拒")
	}
}

// TestOrphanDisposeBatchSkipsExistingProposal —— 账本已有提案行时只追加处置行。
func TestOrphanDisposeBatchSkipsExistingProposal(t *testing.T) {
	facts := orphanFacts(orphanCard())
	proposal, err := decision.FromOrphanApprovalFacts(facts)
	if err != nil {
		t.Fatalf("重建提案行: %v", err)
	}
	actor := dto.DecisionActor{Kind: dto.DecisionActorUser, Surface: "gui"}
	at := time.Now().UTC()

	batch, id, err := decision.OrphanDisposeBatch(nil, facts, dto.DecisionDisposeVoid, "", actor, at)
	if err != nil {
		t.Fatalf("组装整批: %v", err)
	}
	if len(batch) != 2 || batch[0].Kind != dto.DecisionKindProposal || batch[1].Kind != dto.DecisionKindOrphanDispose {
		t.Fatalf("空账本时应追加“提案 + 处置”两条，实际 %+v", batch)
	}
	if id != batch[1].ID {
		t.Fatalf("返回的 ID = %q，期望处置行 ID %q", id, batch[1].ID)
	}

	batch, _, err = decision.OrphanDisposeBatch([]dto.DecisionEntry{proposal}, facts,
		dto.DecisionDisposeReattach, "仍有效", actor, at)
	if err != nil {
		t.Fatalf("组装整批（已有提案）: %v", err)
	}
	if len(batch) != 1 || batch[0].Kind != dto.DecisionKindOrphanDispose {
		t.Fatalf("账本已有提案行时只该追加处置行，实际 %+v", batch)
	}
}

func assertEvidenceRef(t *testing.T, entry dto.DecisionEntry, ref string) {
	t.Helper()
	for _, evidence := range entry.Evidence {
		if evidence.Ref == ref {
			return
		}
	}
	t.Fatalf("证据里缺 %q：%+v", ref, entry.Evidence)
}
