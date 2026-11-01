package model_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// 判据 1（契约侧，wi-p5-proposal）：十字段缺任何一项，契约**显式拒绝**，
// 并且把人话错误说出来（缺哪几项）。这里逐项把十个字段单独挖空跑一遍：
// 少了哪一格，错误里就必须点出哪一格——否则读面只能显示"卡片不合法"，
// 人还是不知道缺什么。
func TestProposalRejectsEachMissingField(t *testing.T) {
	full := completeProposal()

	cases := []struct {
		name   string
		mutate func(*model.Proposal)
		field  string
	}{
		{"intent", func(p *model.Proposal) { p.Intent = "" }, "intent"},
		{"lineage", func(p *model.Proposal) { p.Lineage = nil }, "lineage"},
		{"touches.paths", func(p *model.Proposal) { p.Touches.Paths = nil }, "touches.paths"},
		{"touches.commands", func(p *model.Proposal) { p.Touches.Commands = nil }, "touches.commands"},
		{"touches.hosts", func(p *model.Proposal) { p.Touches.Hosts = nil }, "touches.hosts"},
		{"touches.permissions", func(p *model.Proposal) { p.Touches.Permissions = nil }, "touches.permissions"},
		{"blast_radius", func(p *model.Proposal) { p.BlastRadius = "" }, "blast_radius"},
		{"reversibility", func(p *model.Proposal) { p.Reversibility = "" }, "reversibility"},
		{"rollback_plan", func(p *model.Proposal) { p.RollbackPlan = "" }, "rollback_plan"},
		{"evidence_refs", func(p *model.Proposal) { p.EvidenceRefs = nil }, "evidence_refs"},
		{"cost", func(p *model.Proposal) { p.Cost = "" }, "cost"},
		{"idempotency_key", func(p *model.Proposal) { p.IdempotencyKey = "" }, "idempotency_key"},
		{"expires_at", func(p *model.Proposal) { p.ExpiresAt = "" }, "expires_at"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			proposal := full
			testCase.mutate(&proposal)
			err := proposal.Validate()
			if err == nil {
				t.Fatalf("挖空 %s 后仍通过校验：十字段的每一格都必须是必填或显式 unknown", testCase.field)
			}
			if !errors.Is(err, model.ErrProposalIncomplete) {
				t.Fatalf("错误未包住 ErrProposalIncomplete（调用方无法 errors.Is 判定）：%v", err)
			}
			if !strings.Contains(err.Error(), testCase.field) {
				t.Fatalf("错误里没点出 %q：%v", testCase.field, err)
			}
			t.Logf("拒绝读数：%v", err)
		})
	}
}

// 判据 1（另一半）：显式 `unknown` 是**合法**的——人必须能区分"没填"（拒绝）
// 与"申报者承认说不清"（通过但要在卡面上标出来）。
func TestProposalAcceptsExplicitUnknown(t *testing.T) {
	proposal := model.Proposal{
		Intent:         model.Unknown,
		Lineage:        []string{model.Unknown},
		Touches:        model.Touches{Unknown: []string{model.TouchPaths, model.TouchCommands, model.TouchHosts, model.TouchPermissions}},
		BlastRadius:    model.Unknown,
		Reversibility:  model.ReversibilityUnknown,
		RollbackPlan:   model.Unknown,
		EvidenceRefs:   []string{model.Unknown},
		Cost:           model.Unknown,
		IdempotencyKey: model.Unknown,
		ExpiresAt:      model.Unknown,
	}
	if err := proposal.Validate(); err != nil {
		t.Fatalf("全 explicitly-unknown 的提案被拒绝：%v", err)
	}
	// 十字段是十**项**，但 touches 一格展开成四格，所以格名一共 13 个。
	unknown := proposal.UnknownFields()
	if len(unknown) != 13 {
		t.Fatalf("UnknownFields 列出 %d 项，期望 13 个格名（%v）", len(unknown), unknown)
	}
	for _, want := range []string{"intent", "lineage", "touches.paths", "touches.permissions", "blast_radius",
		"reversibility", "rollback_plan", "evidence_refs", "cost", "idempotency_key", "expires_at"} {
		if !contains(unknown, want) {
			t.Fatalf("UnknownFields 少报了 %q：%v", want, unknown)
		}
	}
}

// 可逆性是一等属性（§3.3）：词表外的一律拒绝，不许自造第四种说法。
func TestProposalRejectsUnknownReversibilityWord(t *testing.T) {
	proposal := completeProposal()
	proposal.Reversibility = "大概能撤"
	err := proposal.Validate()
	if err == nil {
		t.Fatal("词表外的 reversibility 通过校验：可逆性只认 reversible/irreversible/unknown")
	}
	if !strings.Contains(err.Error(), "reversibility") {
		t.Fatalf("错误里没点出 reversibility：%v", err)
	}
	t.Logf("拒绝读数：%v", err)
}

// touches 的四格是"各自"必填或显式 unknown：一格空着又不能申报 unknown，
// 等于悄悄少了一层影响面（比如"这条命令会改哪些路径"根本没写）。
func TestProposalTouchesRequirePerCategoryDeclaration(t *testing.T) {
	proposal := completeProposal()
	proposal.Touches.Paths = nil
	proposal.Touches.Unknown = []string{model.TouchHosts}
	err := proposal.Validate()
	if err == nil || !strings.Contains(err.Error(), "touches.paths") {
		t.Fatalf("空的 touches.paths 没被拒绝：%v", err)
	}
	// 申报了 unknown 就放行（这一格说不清是事实，不是缺陷）。
	proposal.Touches.Unknown = append(proposal.Touches.Unknown, model.TouchPaths)
	if err := proposal.Validate(); err != nil {
		t.Fatalf("显式申报 touches.paths=unknown 后被拒绝：%v", err)
	}
	// 申报的格名必须在四格之内，拼错的格名不许当作"申报过了"。
	proposal.Touches.Unknown = append(proposal.Touches.Unknown, "path")
	err = proposal.Validate()
	if err == nil || !strings.Contains(err.Error(), "touches.unknown") {
		t.Fatalf("拼错的格名没被拒绝：%v", err)
	}
}

// expires_at 只认 RFC3339 或 unknown；填了但不合法要拒绝（不能当"不过期"）。
func TestProposalExpiresAtFormatAndExpiry(t *testing.T) {
	proposal := completeProposal()
	proposal.ExpiresAt = "2026-11-05 10:00"
	if err := proposal.Validate(); err == nil {
		t.Fatal("非 RFC3339 的 expires_at 通过校验")
	}

	deadline := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	proposal.ExpiresAt = deadline.Format(time.RFC3339)
	if err := proposal.Validate(); err != nil {
		t.Fatalf("合法的 RFC3339 expires_at 被拒绝：%v", err)
	}
	if proposal.ExpiredAt(deadline.Add(-time.Minute)) {
		t.Fatal("未到期的提案被判成过期")
	}
	if !proposal.ExpiredAt(deadline.Add(time.Second)) {
		t.Fatal("已过期的提案没被判成过期（过期 = 默认不执行）")
	}
	// unknown 不算过期：解析不出时间不等于"到期"，那是静默改判定。
	proposal.ExpiresAt = model.Unknown
	if proposal.ExpiredAt(time.Now()) {
		t.Fatal("expires_at=unknown 被判成过期：解析不出时间不许冒充到期")
	}
}

func completeProposal() model.Proposal {
	return model.Proposal{
		Intent:  "调用工具 bash：go test ./contract/...",
		Lineage: []string{"fact:tool:bash", "proof:args-sha256:9f2a"},
		Touches: model.Touches{
			Paths:       []string{"contract/protocol/proposal.go"},
			Commands:    []string{"go test ./contract/..."},
			Hosts:       []string{"proxy.golang.org"},
			Permissions: []string{"perm:process.exec"},
			Grades: map[string]string{
				model.TouchPaths:       model.GradeFact,
				model.TouchCommands:    model.GradeFact,
				model.TouchHosts:       model.GradeProof,
				model.TouchPermissions: model.GradeProof,
			},
		},
		BlastRadius:    "只读：不改工作区。",
		Reversibility:  model.ReversibilityReversible,
		RollbackPlan:   "无需回滚。",
		EvidenceRefs:   []string{"fact:tool-preview:go test ./contract/..."},
		Cost:           "1 次工具调用；等人的窗口 2m0s。",
		IdempotencyKey: "tool:bash|session:s1|args:9f2a",
		ExpiresAt:      "2026-11-05T10:00:00Z",
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// 判据（wi-p5b-proposal / §3.4）：影响面是**论断**，必须标档；带值的格标成
// Fog 就是"拿推测当影响面"，契约在入口拒绝——人靠这一格决定放不放行，
// 让它以"大概是……"的口气走到眼前，等于把黑盒搬进了审批卡。
func TestProposalRejectsFogOnDeclaredImpact(t *testing.T) {
	proposal := completeProposal()
	proposal.Touches.Grades[model.TouchCommands] = model.GradeFog
	err := proposal.Validate()
	if err == nil {
		t.Fatal("影响面带值却标成 Fog，仍通过校验：§3.4 要求影响面必须是 Fact 或 Proof")
	}
	if !errors.Is(err, model.ErrProposalIncomplete) {
		t.Fatalf("错误未包住 ErrProposalIncomplete：%v", err)
	}
	if !strings.Contains(err.Error(), "touches.commands") || !strings.Contains(err.Error(), "fog") {
		t.Fatalf("错误没点出哪一格影响面标了 fog：%v", err)
	}
	t.Logf("拒绝读数：%v", err)
}

// 带值的影响面格**没有档位**同样拒绝：不标档等于让人自己猜这句话靠不靠谱。
func TestProposalRequiresGradeOnDeclaredImpact(t *testing.T) {
	proposal := completeProposal()
	delete(proposal.Touches.Grades, model.TouchPaths)
	err := proposal.Validate()
	if err == nil || !strings.Contains(err.Error(), "touches.paths.grade") {
		t.Fatalf("带值的 touches.paths 缺档位没被拒绝：%v", err)
	}
	t.Logf("拒绝读数：%v", err)
}

// 档位只认三档；自造字面量（"大概"、"high"）一律拒绝，不许拿风险档冒充档位。
func TestProposalRejectsGradeOutsideVocabulary(t *testing.T) {
	proposal := completeProposal()
	proposal.Touches.Grades[model.TouchHosts] = "high"
	err := proposal.Validate()
	if err == nil || !strings.Contains(err.Error(), "touches.grades.hosts") {
		t.Fatalf("词表外的档位没被拒绝：%v", err)
	}
	t.Logf("拒绝读数：%v", err)
}

// 空着并申报 unknown 的格可以标 fog：那一格没有论断，"说不清"就是它的档位。
func TestProposalAllowsFogOnUnknownImpactGrid(t *testing.T) {
	proposal := completeProposal()
	proposal.Touches.Hosts = nil
	delete(proposal.Touches.Grades, model.TouchHosts)
	proposal.Touches.Unknown = append(proposal.Touches.Unknown, model.TouchHosts)
	proposal.Touches.Grades[model.TouchHosts] = model.GradeFog
	if err := proposal.Validate(); err != nil {
		t.Fatalf("显式 unknown 的格标 fog 被拒绝（承认说不清应当允许）：%v", err)
	}
}
