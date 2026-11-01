package test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	appdecision "github.com/RedHuang-0622/seelex/application/decision"
	"github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	storedecision "github.com/RedHuang-0622/seelex/store/decision"
)

// decision_ledger_approval_test.go — 判据 2「能回答谁在什么信息下拍了什么板」的端到端版。
//
// 走的是**真审批**（`ApprovalBroker` 开出真实待批卡片、真决议结案）+ **真账本**
// （`store/decision` 落到临时项目目录的 append-only 文件），然后把落盘的每一行
// 与审批记录逐字段对账。不是注入假端口：卡片是 broker 自己开的，结案是
// `Resolve` 走的同一条路，读回来的账本是磁盘上的字节。

func TestDecisionLedgerReconcilesRealApproval(t *testing.T) {
	root := t.TempDir()
	broker := approval.NewApprovalBroker(nil)

	// 一次真实的权限审批：工具视角（Question/ToolName/Preview/Risk/Options）。
	request := contract.ApprovalRequest{
		ID:        "approval-77",
		SessionID: "sess-decision",
		Question:  "允许执行 bash：git rebase -i origin/main？",
		Options: []model.InteractionOption{
			{ID: "allow", Label: "允许"},
			{ID: "deny", Label: "拒绝"},
		},
		Risk:              "high",
		ToolName:          "bash",
		Preview:           "$ git rebase -i origin/main\n(12 个提交将被改写)",
		Timeout:           10 * time.Second,
		PermissionRequest: true,
	}

	opened := make(chan string, 1)
	broker.SetObserver(func(_, requestID string, interaction *model.Interaction) {
		if interaction != nil {
			opened <- requestID
		}
	})
	type resolution struct {
		decision approval.ApprovalDecision
		err      error
	}
	resolved := make(chan resolution, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() {
		decision, err := broker.Request(ctx, request)
		resolved <- resolution{decision: decision, err: err}
	}()

	var approvalID string
	select {
	case approvalID = <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("审批卡片没能开出来")
	}
	if approvalID != request.ID {
		t.Fatalf("开出来的审批 ID = %q，want %q", approvalID, request.ID)
	}

	// 契约里缺的信息由调用方从客观事实补（这里代表装配侧的取值）。
	openedAt := time.UnixMilli(1_762_000_000_000)
	meta := appdecision.ApprovalMeta{
		Session:       request.SessionID,
		Project:       "seelex",
		At:            openedAt,
		Intent:        "把 async_exec.go 拆包这件事落到主工作区",
		Worst:         dto.DecisionImpact{Level: dto.DecisionImpactHigh, Summary: "改写他人已推送提交，协作者引用全断", Paths: []string{"backend/tool/registry/async_exec.go"}},
		Reversibility: dto.DecisionIrreversible,
		Evidence: []dto.DecisionEvidence{
			{Grade: dto.DecisionEvidenceProof, Ref: "git log --oneline origin/main..HEAD", Note: "12 条待改写"},
		},
	}
	proposal, err := appdecision.FromApproval(request, meta)
	if err != nil {
		t.Fatalf("审批映射成决策点失败: %v", err)
	}
	if _, err := storedecision.Append(root, []dto.DecisionEntry{proposal}); err != nil {
		t.Fatalf("决策点入账失败: %v", err)
	}

	// 入账后，看板「待你拍板」列必须看得见这张卡（未结案 = 等人拍板）。
	pending, err := storedecision.PendingOf(root)
	if err != nil {
		t.Fatalf("读待拍板列: %v", err)
	}
	if len(pending) != 1 || pending[0].ID != proposal.ID {
		t.Fatalf("待拍板列应只有刚开的那张卡，实际 %+v", pending)
	}

	// 人拍了板：真走 broker.Resolve（与 GUI 点按钮同一条路）。
	if err := broker.Resolve(approvalID, approval.ApprovalDecision{OptionID: "deny"}); err != nil {
		t.Fatalf("结案失败: %v", err)
	}
	var outcome resolution
	select {
	case outcome = <-resolved:
	case <-time.After(5 * time.Second):
		t.Fatal("结案后 broker 没有返回决议")
	}
	if outcome.err != nil {
		t.Fatalf("审批返回错误: %v", outcome.err)
	}
	if outcome.decision.OptionID != "deny" {
		t.Fatalf("审批决议 = %q，want deny", outcome.decision.OptionID)
	}

	decidedAt := openedAt.Add(3 * time.Minute)
	decisionRow, err := appdecision.FromApprovalDecision(
		request,
		proposal,
		outcome.decision.OptionID,
		"别在主工作区动，改走 worktree",
		dto.DecisionActor{Kind: dto.DecisionActorUser, Name: "主理人", Session: request.SessionID, Surface: "gui"},
		decidedAt,
	)
	if err != nil {
		t.Fatalf("决议映射成结案条目失败: %v", err)
	}
	if _, err := storedecision.Append(root, []dto.DecisionEntry{decisionRow}); err != nil {
		t.Fatalf("结案入账失败: %v", err)
	}

	// ── 逐字段对账（从磁盘读回来的事实，不是内存里的那份） ────────────────────
	rows, err := storedecision.ReadAll(root)
	if err != nil {
		t.Fatalf("读账本: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("账本应有 2 行（决策点 + 结案），实际 %d", len(rows))
	}
	storedProposal, storedDecision := rows[0], rows[1]

	type column struct {
		field  string
		ledger string
		source string
	}
	report := []column{
		{"决策点 ID", storedProposal.ID, appdecision.ProposalID(request.ID)},
		{"Question", storedProposal.Question, meta.Intent + " —— " + request.Question},
		{"Options[0].ID", storedProposal.Options[0].ID, request.Options[0].ID},
		{"Options[1].ID", storedProposal.Options[1].ID, request.Options[1].ID},
		{"Session", storedProposal.Session, request.SessionID},
		{"Worst.Level", storedProposal.Worst.Level, meta.Worst.Level},
		{"Reversibility", storedProposal.Reversibility, meta.Reversibility},
		{"Evidence 条数", strconv.Itoa(len(storedProposal.Evidence)), strconv.Itoa(len(meta.Evidence) + 2)},
		{"Evidence[1].Ref", storedProposal.Evidence[1].Ref, "tool:" + request.ToolName},
		{"At(毫秒)", strconv.FormatInt(storedProposal.At, 10), strconv.FormatInt(openedAt.UnixMilli(), 10)},
		{"谁拍的", storedDecision.Actor.Kind + "/" + storedDecision.Actor.Name, "user/主理人"},
		{"结 论", storedDecision.Chosen, outcome.decision.OptionID},
		{"当时的指纹", storedDecision.ProposalDigest, dto.DecisionProposalDigest(storedProposal)},
		{"结案时间(毫秒)", strconv.FormatInt(storedDecision.At, 10), strconv.FormatInt(decidedAt.UnixMilli(), 10)},
	}
	for _, item := range report {
		if item.ledger != item.source {
			t.Errorf("对账不符：%s｜账本=%q，来源=%q", item.field, item.ledger, item.source)
			continue
		}
		t.Logf("✔ %-12s 账本=%-58q ← %s", item.field, item.ledger, "审批记录")
	}

	// 结案后「待你拍板」列必须空掉（这张卡不再是等人项），但事实还在。
	pending, err = storedecision.PendingOf(root)
	if err != nil {
		t.Fatalf("读待拍板列: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("结案后待拍板列应为空，实际 %+v", pending)
	}

	// 审计清单要能直接回答「谁在什么信息下拍了什么板」。
	audit := string(storedecision.AuditMarkdown(rows))
	for _, want := range []string{
		"- 谁拍的：user/主理人（面 gui，会话 `sess-decision`）",
		"- 结 论：`deny`",
		"（与账本当前提案一致）",
	} {
		if !strings.Contains(audit, want) {
			t.Fatalf("审计清单缺 %q：\n%s", want, audit)
		}
	}
	t.Logf("审计清单：\n%s", audit)
	t.Logf("待你拍板列（结案前）：\n%s", string(storedecision.PendingMarkdown([]dto.DecisionEntry{storedProposal})))
}
