package decision

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeboard "github.com/RedHuang-0622/seelex/store/board"
)

// fixtureRows 是一条"完整的决策生命周期"：开点 → 结案 → 更正 → checkpoint → 回滚，
// 外加一个仍待拍板的高危项。渲染类用例共用它。
func fixtureRows(t *testing.T) []dto.DecisionEntry {
	t.Helper()
	decided := proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许改 async_exec.go 拆包？")
	digest := dto.DecisionProposalDigest(decided)
	return []dto.DecisionEntry{
		decided,
		proposal("dec-2", baseAt+1000, dto.DecisionImpactCritical, dto.DecisionIrreversible, "允许在主工作区执行 git rebase？"),
		dto.DecisionEntry{
			Schema: dto.DecisionSchema,
			ID:     "cp-1",
			At:     baseAt + 2000,
			Kind:   dto.DecisionKindCheckpoint,
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorSystem},
			Effect: "worktree ref refs/seelex/cp-1 + 会话 revision 42",
		},
		decisionRow("dec-1-done", baseAt+3000, "dec-1", "accept", digest),
		dto.DecisionEntry{
			Schema: dto.DecisionSchema,
			ID:     "rb-1",
			At:     baseAt + 4000,
			Kind:   dto.DecisionKindRollback,
			Ref:    "cp-1",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser, Name: "主理人", Surface: "gui"},
			Effect: "工作树已回到 refs/seelex/cp-1，git status 干净",
		},
		dto.DecisionEntry{
			Schema: dto.DecisionSchema,
			ID:     "dec-1-fix",
			At:     baseAt + 5000,
			Kind:   dto.DecisionKindCorrection,
			Ref:    "dec-1-done",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser, Name: "主理人", Surface: "gui"},
			Reason: "结论记错了一个选项名，追加更正",
			Effect: "改为 accept（缩小范围后接受）",
		},
	}
}

// TestAuditExporterAnswersWhoDecidedWhatUnderWhichInformation 是判据 1/2 的机械版：
// 导出的审计清单必须逐字段回答「谁、在什么信息下、拍了什么板」，并给出指纹对账。
func TestAuditExporterAnswersWhoDecidedWhatUnderWhichInformation(t *testing.T) {
	rows := fixtureRows(t)
	audit := string(AuditMarkdown(rows))

	wants := []string{
		"# 决策账本（可读审计清单）",
		"共 **6** 条",
		"## 待你拍板（1 条）",
		"### 1. `dec-2`｜分数 12（critical × irreversible）", // 排序第一位
		"## 已结案（1 条）",
		"- 谁拍的：user/主理人（面 gui，会话 `sess-a`）",              // 谁
		"- 结 论：`accept` —— 先在 worktree 上试，别在主工作区动",       // 拍了什么板 + 理由
		"（与账本当前提案",                                       // 指纹对账：拍板时 == 现在
		"[proof] `docs/arch/hitl-control-plane.md#L120`", // 证据带档位
		"## 可逆点（checkpoint）（1 条）",
		"## 回滚（rollback）（1 条）",
		"## 更正（1 条，改错只走这里）",
		"`dec-1-fix` 更正 `dec-1-done`：结论记错了一个选项名，追加更正",
	}
	for _, want := range wants {
		if !strings.Contains(audit, want) {
			t.Fatalf("审计清单缺 %q：\n%s", want, audit)
		}
	}
	// 更正把结论改成了 accept（原结案条目是 accept；这里验证覆盖后仍读得到）
	if !strings.Contains(audit, "结果：改为 accept（缩小范围后接受）") {
		t.Fatalf("更正没被折进视图：\n%s", audit)
	}
	// 可提交件铁律：不许出现绝对路径。
	if strings.Contains(audit, t.TempDir()) || strings.Contains(audit, `:\`) || strings.Contains(audit, `C:/`) {
		t.Fatalf("审计清单里出现了绝对路径：\n%s", audit)
	}
}

// TestAuditFlagsDigestDrift：提案在拍板后被更正 → 审计必须说出「你看到的是更正前那版」。
func TestAuditFlagsDigestDrift(t *testing.T) {
	original := proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许写主工作区？")
	rows := []dto.DecisionEntry{
		original,
		decisionRow("dec-1-done", baseAt+1000, "dec-1", "accept", dto.DecisionProposalDigest(original)),
		{
			Schema: dto.DecisionSchema,
			ID:     "dec-1-fix",
			At:     baseAt + 2000,
			Kind:   dto.DecisionKindCorrection,
			Ref:    "dec-1",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser},
			Reason: "影响面补全",
			Worst: dto.DecisionImpact{
				Level:   dto.DecisionImpactCritical,
				Summary: "会覆盖 dist/bin 的四产物",
			},
		},
	}
	audit := string(AuditMarkdown(rows))
	if !strings.Contains(audit, "提案在拍板后被更正过，拍板时看到的是更正前版本") {
		t.Fatalf("审计没有对出指纹漂移：\n%s", audit)
	}
}

// TestPendingColumnIsSortedTable 是判据 3 的渲染侧：看板那一列必须按分数降序，
// 且第一行是最坏影响 × 不可逆最高的那件。
func TestPendingColumnIsSortedTable(t *testing.T) {
	rows := []dto.DecisionEntry{
		proposal("dec-a", baseAt, dto.DecisionImpactLow, dto.DecisionReversible, "改个注释"),
		proposal("dec-b", baseAt+1000, dto.DecisionImpactCritical, dto.DecisionIrreversible, "在主工作区 git rebase"),
		proposal("dec-c", baseAt+2000, dto.DecisionImpactMedium, dto.DecisionReversibilityUnknown, "重启会话宿主"),
	}
	column := string(PendingMarkdown(rows))
	lines := strings.Split(column, "\n")
	order := make([]string, 0, 3)
	for _, line := range lines {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| # ") || strings.HasPrefix(line, "|---") {
			continue
		}
		fields := strings.Split(line, "|")
		if len(fields) < 7 {
			t.Fatalf("表格行列数不对：%q", line)
		}
		order = append(order, strings.TrimSpace(fields[5]))
	}
	if strings.Join(order, ",") != "`dec-b`,`dec-c`,`dec-a`" {
		t.Fatalf("待你拍板列顺序 = %v，want dec-b,dec-c,dec-a（时间序是 dec-a,dec-b,dec-c）", order)
	}
	if !strings.Contains(column, "| 1 | **12** | critical | irreversible |") {
		t.Fatalf("首行应是 12 分的 critical×irreversible：\n%s", column)
	}
}

// TestWriteDerivedLandsWhereTheBoardReadsIt：派生物落点 = 账本目录（审计清单）
// 与看板目录（那一列），两次重建字节相同，事实为空时删掉。
func TestWriteDerivedLandsWhereTheBoardReadsIt(t *testing.T) {
	root := t.TempDir()
	mustAppend(t, root, fixtureRows(t)...)

	auditPath := AuditPath(root)
	if want := filepath.Join(root, ".seelex", "decisions", "audit.md"); auditPath != want {
		t.Fatalf("审计清单落点 = %s，want %s", auditPath, want)
	}
	pendingPath := PendingPath(root)
	if want := filepath.Join(storeboard.Dir(root), "decisions-pending.md"); pendingPath != want {
		t.Fatalf("待拍板列落点 = %s，want %s（看板目录只有一个事实源）", pendingPath, want)
	}

	firstAudit, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatalf("审计清单没落盘: %v", err)
	}
	firstPending, err := os.ReadFile(pendingPath)
	if err != nil {
		t.Fatalf("待拍板列没落盘: %v", err)
	}
	if err := WriteDerived(root); err != nil {
		t.Fatalf("重建派生件: %v", err)
	}
	secondAudit, _ := os.ReadFile(auditPath)
	secondPending, _ := os.ReadFile(pendingPath)
	if !bytes.Equal(firstAudit, secondAudit) || !bytes.Equal(firstPending, secondPending) {
		t.Fatal("派生件不稳定：同一份事实流两次重建字节不同（会让每次追加都产生无意义 diff）")
	}
	if !strings.Contains(string(firstPending), "当前没有") && !strings.Contains(string(firstPending), "| 1 |") {
		t.Fatalf("待拍板列既没有表格也没有空态：\n%s", firstPending)
	}
}

// TestDerivedFilesDisappearWhenLedgerIsEmpty：账本从没写过时不留空派生物。
func TestDerivedFilesDisappearWhenLedgerIsEmpty(t *testing.T) {
	root := t.TempDir()
	if err := WriteDerived(root); err != nil {
		t.Fatalf("空账本重建: %v", err)
	}
	for _, path := range []string{AuditPath(root), PendingPath(root)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("空账本不该留下派生件 %s（err=%v）", path, err)
		}
	}
}
