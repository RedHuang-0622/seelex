package sessiondapp_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	"github.com/RedHuang-0622/seelex/boot"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 判据 2（生产侧，wi-p5-proposal）：权限门手里的真实审批请求能被翻成一张
// **完整**卡片，且卡片能回答四个问题：做什么 / 凭什么 / 最坏如何 / 怎么撤。
//
// 这里跑的是最危险的那类调用（写文件），所以「最坏如何」与「怎么撤」都只能是
// unknown + 建议先立可逆点——这正是要给人看的东西，不许被美化。
func TestBuildPermissionProposalFromPermissionGate(t *testing.T) {
	at := time.Date(2026, 11, 5, 9, 30, 0, 0, time.UTC)
	request := toolspermission.ApprovalRequest{
		ID:        "approval-42",
		ToolName:  "write_file",
		Arguments: `{"path":"docs/arch/hitl-control-plane.md","content":"…"}`,
		Preview:   `write_file {"path":"docs/arch/hitl-control-plane.md"}`,
		Risk:      "high",
		SessionID: "sess-7",
		Timeout:   2 * time.Minute,
	}

	proposal, err := boot.BuildPermissionProposal(request, at)
	if err != nil {
		t.Fatalf("权限门提案生成失败：%v", err)
	}
	if err := proposal.Validate(); err != nil {
		t.Fatalf("生成的提案自身不合法：%v", err)
	}

	// 做什么：意图必须带工具名与预览首行（不是"允许执行 X 吗"这种工具视角）。
	if !strings.Contains(proposal.Intent, "write_file") {
		t.Fatalf("intent 没带工具名：%q", proposal.Intent)
	}
	// 影响面：路径直接从调用参数里取（客观事实），主机/权限面如实 unknown。
	if len(proposal.Touches.Paths) != 1 || proposal.Touches.Paths[0] != "docs/arch/hitl-control-plane.md" {
		t.Fatalf("touches.paths = %v，期望从参数里取出那一个路径", proposal.Touches.Paths)
	}
	if !containsString(proposal.Touches.Unknown, model.TouchHosts) ||
		!containsString(proposal.Touches.Unknown, model.TouchPermissions) {
		t.Fatalf("主机面/权限面没被显式申报 unknown：%v", proposal.Touches.Unknown)
	}
	// 可逆性：write_file 不在只读白名单里 → 只能 unknown（不许猜 reversible）。
	if proposal.Reversibility != model.ReversibilityUnknown {
		t.Fatalf("写工具的 reversibility = %q，期望 unknown（取不到客观事实就不许下保证）", proposal.Reversibility)
	}
	// 到期时刻 = 开卡时间 + 超时窗口：过期默认不执行。
	if want := at.Add(2 * time.Minute).Format(time.RFC3339); proposal.ExpiresAt != want {
		t.Fatalf("expires_at = %q，期望 %q", proposal.ExpiresAt, want)
	}
	if proposal.ExpiredAt(at.Add(3*time.Minute)) != true {
		t.Fatal("超过窗口的提案没被判过期（过期 = 默认不执行）")
	}
	// 幂等口径：同一请求两次生成必须同键（否则"上次批的是不是同一件事"无从核对）。
	again, err := boot.BuildPermissionProposal(request, at.Add(time.Hour))
	if err != nil {
		t.Fatalf("第二次生成失败：%v", err)
	}
	if again.IdempotencyKey != proposal.IdempotencyKey {
		t.Fatalf("同一请求两次生成的幂等键不同：%q vs %q", proposal.IdempotencyKey, again.IdempotencyKey)
	}

	t.Logf("卡片正文（真读数，来自权限门的真请求）：\n%s", renderCard(proposal))
}

// 只读工具才允许写 reversible / "无需回滚"：白名单外的写工具一律 unknown。
func TestBuildPermissionProposalReadOnlyToolIsReversible(t *testing.T) {
	at := time.Date(2026, 11, 5, 9, 30, 0, 0, time.UTC)
	request := toolspermission.ApprovalRequest{
		ID:        "approval-43",
		ToolName:  "read_file",
		Arguments: `{"path":"go.mod"}`,
		Preview:   `read_file {"path":"go.mod"}`,
		Risk:      "low",
		Timeout:   time.Minute,
	}
	proposal, err := boot.BuildPermissionProposal(request, at)
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if proposal.Reversibility != model.ReversibilityReversible {
		t.Fatalf("只读工具 reversibility = %q，期望 reversible", proposal.Reversibility)
	}
	if !strings.Contains(proposal.RollbackPlan, "无需回滚") {
		t.Fatalf("只读工具的回滚方案 = %q", proposal.RollbackPlan)
	}
	t.Logf("卡片正文（只读工具）：\n%s", renderCard(proposal))
}

// 命令类工具：touches.commands 必须就是那条命令（人点同意前要看到跑什么）。
func TestBuildPermissionProposalCommandToolPutsCommandOnCard(t *testing.T) {
	at := time.Date(2026, 11, 5, 9, 30, 0, 0, time.UTC)
	request := toolspermission.ApprovalRequest{
		ID:        "approval-44",
		ToolName:  "bash",
		Arguments: `{"command":"git commit -m x"}`,
		Preview:   "git commit -m x",
		Risk:      "high",
		SessionID: "sess-8",
		Timeout:   30 * time.Second,
	}
	proposal, err := boot.BuildPermissionProposal(request, at)
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if len(proposal.Touches.Commands) != 1 || proposal.Touches.Commands[0] != "git commit -m x" {
		t.Fatalf("touches.commands = %v，期望就是那条命令", proposal.Touches.Commands)
	}
	if proposal.Reversibility == model.ReversibilityReversible {
		t.Fatal("bash 被判成 reversible：白名单外的工具不许给可逆保证")
	}
}

// 证据档位（§3.4）：卡片上的引用必须自带 fog/fact/proof 档位，
// 否则人分不出"这是模型猜的"与"这是可重跑的读数"。
func TestBuildPermissionProposalEvidenceGrades(t *testing.T) {
	at := time.Date(2026, 11, 5, 9, 30, 0, 0, time.UTC)
	request := toolspermission.ApprovalRequest{
		ID:        "approval-45",
		ToolName:  "bash",
		Arguments: `{"command":"ls"}`,
		Preview:   "ls",
		Risk:      "low",
		Timeout:   time.Minute,
	}
	proposal, err := boot.BuildPermissionProposal(request, at)
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	grades := map[string]bool{}
	for _, ref := range proposal.EvidenceRefs {
		prefix := ref
		if index := strings.Index(ref, ":"); index >= 0 {
			prefix = ref[:index]
		}
		grades[prefix] = true
	}
	for _, want := range []string{"fact", "proof", "fog"} {
		if !grades[want] {
			t.Fatalf("证据引用里缺 %s 档：%v", want, proposal.EvidenceRefs)
		}
	}
}

// 审批卡是给用户看的 UI 文本，不得出现裸 session id：lineage 与幂等键只能带
// 不可读的 sha256 短摘要（同一会话可跨卡核对，但读不出原始会话标识）。
func TestBuildPermissionProposalDoesNotExposeRawSessionID(t *testing.T) {
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	const rawSession = "s-bb3bb29383a4983e"
	const wantDigest = "75acf3ec7236e28b"
	request := toolspermission.ApprovalRequest{
		ID:        "approval-session-redaction",
		ToolName:  "bash",
		Arguments: `{"command":"ls"}`,
		Preview:   "ls",
		Risk:      "low",
		SessionID: rawSession,
		Timeout:   time.Minute,
	}
	proposal, err := boot.BuildPermissionProposal(request, at)
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	encoded, err := json.Marshal(proposal)
	if err != nil {
		t.Fatalf("提案序列化失败：%v", err)
	}
	card := renderCard(proposal)
	for name, text := range map[string]string{"proposal JSON": string(encoded), "卡片正文": card} {
		if strings.Contains(text, rawSession) {
			t.Fatalf("%s 泄漏了裸 session id：%s", name, text)
		}
	}
	wantRef := "fact:session-sha256:" + wantDigest
	if !containsString(proposal.Lineage, wantRef) {
		t.Fatalf("lineage 缺可核对的会话摘要 %q：%v", wantRef, proposal.Lineage)
	}
	if strings.Contains(proposal.IdempotencyKey, rawSession) {
		t.Fatalf("幂等键泄漏裸 session id：%q", proposal.IdempotencyKey)
	}
	if !strings.Contains(proposal.IdempotencyKey, "session-sha256:"+wantDigest) {
		t.Fatalf("幂等键未使用会话摘要：%q", proposal.IdempotencyKey)
	}
	// 同一会话稳定，不同会话摘要不同（唯一性）。
	again, err := boot.BuildPermissionProposal(request, at.Add(time.Minute))
	if err != nil {
		t.Fatalf("第二次生成失败：%v", err)
	}
	if again.IdempotencyKey != proposal.IdempotencyKey {
		t.Fatalf("同一请求幂等键不稳定：%q vs %q", proposal.IdempotencyKey, again.IdempotencyKey)
	}
	request.SessionID = "s-other-session"
	other, err := boot.BuildPermissionProposal(request, at)
	if err != nil {
		t.Fatalf("不同会话生成失败：%v", err)
	}
	if other.IdempotencyKey == proposal.IdempotencyKey {
		t.Fatalf("不同会话得到相同幂等键：%q", other.IdempotencyKey)
	}
	t.Logf("lineage=%v idempotency_key=%q", proposal.Lineage, proposal.IdempotencyKey)
}

// renderCard 是卡片正文的人读渲染（与前端 interaction-card.js 同一批字段、
// 同一个顺序），用来在测试日志里贴出"真卡片内容"。
func renderCard(proposal model.Proposal) string {
	var builder strings.Builder
	write := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			value = model.Unknown
		}
		builder.WriteString(fmt.Sprintf("  %s：%s\n", label, value))
	}
	writeList := func(label string, values []string) {
		if len(values) == 0 {
			values = []string{model.Unknown}
		}
		write(label, strings.Join(values, " / "))
	}
	write("做什么（intent）", proposal.Intent)
	writeList("凭什么（lineage）", proposal.Lineage)
	writeList("会碰路径（touches.paths）", proposal.Touches.Paths)
	writeList("会跑命令（touches.commands）", proposal.Touches.Commands)
	writeList("会连主机（touches.hosts）", proposal.Touches.Hosts)
	writeList("会用权限（touches.permissions）", proposal.Touches.Permissions)
	write("最坏如何（blast_radius）", proposal.BlastRadius)
	write("能不能退（reversibility）", proposal.Reversibility)
	write("怎么撤（rollback_plan）", proposal.RollbackPlan)
	writeList("证据（evidence_refs）", proposal.EvidenceRefs)
	write("代价（cost）", proposal.Cost)
	write("幂等键（idempotency_key）", proposal.IdempotencyKey)
	write("到期（expires_at，过期默认不执行）", proposal.ExpiresAt)
	if unknown := proposal.UnknownFields(); len(unknown) > 0 {
		builder.WriteString(fmt.Sprintf("  [unknown 格]：%s\n", strings.Join(unknown, " / ")))
	}
	if grades := proposal.Touches.Grades; len(grades) > 0 {
		builder.WriteString(fmt.Sprintf("  [影响面档位]：%s\n", formatGrades(grades)))
	}
	return builder.String()
}

// formatGrades 按四格固定顺序输出档位（与卡面顺序一致，不靠 map 迭代顺序）。
func formatGrades(grades map[string]string) string {
	parts := make([]string, 0, 4)
	for _, category := range []string{model.TouchCommands, model.TouchPaths, model.TouchHosts, model.TouchPermissions} {
		level := grades[category]
		if level == "" {
			level = "未标档"
		}
		parts = append(parts, category+"="+level)
	}
	return strings.Join(parts, " / ")
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// 影响面必须标档（§3.4）：权限门手里的**带值**格只能标 fact（值来自这次调用的
// 参数/预览），空格标 fog（承认这一格没有论断）。这条用例钉住的是
// "生产侧填的档位不违反契约"——否则 BuildPermissionProposal 会在门内直接报
// 自己是缺陷（它跑 Validate()），用户的权限门就再也开不出卡。
func TestBuildPermissionProposalGradesImpactSurface(t *testing.T) {
	at := time.Date(2026, 11, 5, 9, 30, 0, 0, time.UTC)
	request := toolspermission.ApprovalRequest{
		ID:        "approval-grades",
		ToolName:  "bash",
		Arguments: `{"command":"go build ./..."}`,
		Preview:   "go build ./...",
		Risk:      "high",
		Timeout:   time.Minute,
	}
	proposal, err := boot.BuildPermissionProposal(request, at)
	if err != nil {
		t.Fatalf("权限门生成的提案违反契约（档位填错）：%v", err)
	}
	if got := proposal.Touches.Grades[model.TouchCommands]; got != model.GradeFact {
		t.Fatalf("带值的 touches.commands 档位 = %q，期望 %q（值来自预览/参数，属事实）", got, model.GradeFact)
	}
	if got := proposal.Touches.Grades[model.TouchPaths]; got != model.GradeFog {
		t.Fatalf("空着的 touches.paths 档位 = %q，期望 %q（那一格申报的是说不清）", got, model.GradeFog)
	}
	if err := proposal.Validate(); err != nil {
		t.Fatalf("提案校验失败：%v", err)
	}
	t.Logf("影响面档位读数：%s", formatGrades(proposal.Touches.Grades))
}
