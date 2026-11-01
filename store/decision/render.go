package decision

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeboard "github.com/RedHuang-0622/seelex/store/board"
	"github.com/RedHuang-0622/seelex/store/internal/textsanitize"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// 本文件是账本的两份**派生件**（事实流在 ledger.jsonl，这里只读它）：
//
//	audit.md                 → 可读审计清单（导出给审计/复盘用；含逐条字段对账）
//	<board>/decisions-pending.md → 看板「待你拍板」列（按 最坏影响 × 不可逆 降序）
//
// 三条铁律：不含绝对路径、不含当前时间（同一份事实流两次渲染字节相同）、
// 不改事实。派生件随时可以删掉重建成字节一致。

const auditHeader = "# 决策账本（可读审计清单）\n\n"

const pendingHeader = "# 待你拍板（决策账本派生）\n\n"

// AuditMarkdown 渲染可读审计清单（纯函数：同一份事实流两次渲染字节相同）。
func AuditMarkdown(rows []dto.DecisionEntry) []byte {
	live := Fold(rows)
	pending := Pending(live)
	proposals := map[string]dto.DecisionEntry{}
	for _, item := range live {
		if item.Entry.Kind == dto.DecisionKindProposal {
			proposals[item.Entry.ID] = item.Entry
		}
	}

	var builder strings.Builder
	builder.WriteString(auditHeader)
	builder.WriteString(fmt.Sprintf(
		"> 事实流 `.seelex/%s/%s`：共 **%d** 条（append-only）。本文件是**派生视图**，"+
			"由账本重写，手改会被覆盖。\n", dto.DecisionDirName, FileName, len(rows)))
	builder.WriteString("> 「待你拍板」按 **最坏影响 × 不可逆** 降序；已结案按入账时间序。\n\n")

	builder.WriteString(fmt.Sprintf("## 待你拍板（%d 条）\n\n", len(pending)))
	if len(pending) == 0 {
		builder.WriteString("当前没有待你拍板的决策。\n\n")
	}
	for index, entry := range pending {
		builder.WriteString(fmt.Sprintf("### %d. `%s`｜分数 %d（%s × %s）\n\n",
			index+1, entry.ID, dto.DecisionScore(entry),
			orUnknown(entry.Worst.Level), orUnknown(entry.Reversibility)))
		builder.WriteString("- 问 题：" + text(entry.Question) + "\n")
		builder.WriteString(fmt.Sprintf("- 会话：`%s`｜开启：%s\n", orNone(entry.Session), formatAt(entry.At)))
		builder.WriteString("- 最坏影响：" + impactLine(entry.Worst) + "\n")
		builder.WriteString("- 可逆性：" + orUnknown(entry.Reversibility) + "\n")
		builder.WriteString("- 选项：" + optionsLine(entry.Options) + "\n")
		writeEvidence(&builder, entry.Evidence)
		builder.WriteString("- 当时信息摘要：" + digestTrace(entry) + "\n\n")
	}

	writeClosedSection(&builder, live, proposals)
	writePlainSection(&builder, "可逆点（checkpoint）", live, dto.DecisionKindCheckpoint)
	writePlainSection(&builder, "回滚（rollback）", live, dto.DecisionKindRollback)
	writePlainSection(&builder, "孤儿处置（orphan_dispose）", live, dto.DecisionKindOrphanDispose)
	writeCorrectionSection(&builder, live)
	return []byte(builder.String())
}

func writeClosedSection(builder *strings.Builder, live []Live, proposals map[string]dto.DecisionEntry) {
	closed := make([]Live, 0, len(live))
	for _, item := range live {
		if item.Entry.Kind == dto.DecisionKindDecision {
			closed = append(closed, item)
		}
	}
	builder.WriteString(fmt.Sprintf("## 已结案（%d 条）\n\n", len(closed)))
	if len(closed) == 0 {
		builder.WriteString("还没有结案记录。\n\n")
		return
	}
	for _, item := range closed {
		entry := item.Entry
		proposal, hasProposal := proposals[entry.Ref]
		builder.WriteString(fmt.Sprintf("### `%s`（%s）\n\n", entry.Ref, formatAt(entry.At)))
		builder.WriteString(fmt.Sprintf("- 谁拍的：%s\n", actorLine(entry.Actor)))
		if hasProposal {
			builder.WriteString("- 问 题：" + text(proposal.Question) + "\n")
			builder.WriteString("- 当时信息：" + digestReconciliation(entry, proposal) + "\n")
		} else {
			builder.WriteString("- 问 题：（提案 `" + entry.Ref + "` 不在账本里——账本被外力改过？）\n")
		}
		builder.WriteString(fmt.Sprintf("- 结 论：`%s`%s\n", entry.Chosen, reasonSuffix(entry.Reason)))
		builder.WriteString(fmt.Sprintf("- 最坏影响：%s × %s = %d\n",
			orUnknown(proposal.Worst.Level), orUnknown(proposal.Reversibility), dto.DecisionScore(proposal)))
		if hasProposal {
			writeEvidence(builder, proposal.Evidence)
		}
		if entry.Effect != "" {
			builder.WriteString("- 结果：" + text(entry.Effect) + "\n")
		}
		builder.WriteString("\n")
	}
}

// digestTrace 打印待拍板卡片的「当时看到什么」：开点时刻的指纹（落盘时盖章）
// 与此刻现算的指纹。两者不同 = 这张卡片在开点后被更正过，人再拍板是按**当前**
// 信息算的，账本会在结案时重新比对（对不上就拒绝，逼着重新开卡片）。
func digestTrace(entry dto.DecisionEntry) string {
	current := dto.DecisionProposalDigest(entry)
	if entry.ProposalDigest == "" || entry.ProposalDigest == current {
		return codeOrDash(current)
	}
	return codeOrDash(entry.ProposalDigest) + "（⚠ 开点后被更正，当前 " + codeOrDash(current) +
		"——结案会按当前信息重新对账）"
}

// digestReconciliation 是「谁在什么信息下拍的板」的机械对账：拿结案条目里记录的
// 指纹，和账本**现在**折出来的提案现算一次。
func digestReconciliation(decisionRow, proposal dto.DecisionEntry) string {
	current := dto.DecisionProposalDigest(proposal)
	if decisionRow.ProposalDigest == current {
		return codeOrDash(decisionRow.ProposalDigest) + "（与账本当前提案一致）"
	}
	return codeOrDash(decisionRow.ProposalDigest) + "（⚠ 与账本当前提案 " + codeOrDash(current) +
		" 不一致：提案在拍板后被更正过，拍板时看到的是更正前版本）"
}

func writePlainSection(builder *strings.Builder, title string, live []Live, kind string) {
	matches := make([]Live, 0, 4)
	for _, item := range live {
		if item.Entry.Kind == kind {
			matches = append(matches, item)
		}
	}
	if len(matches) == 0 {
		return
	}
	builder.WriteString(fmt.Sprintf("## %s（%d 条）\n\n", title, len(matches)))
	for _, item := range matches {
		entry := item.Entry
		line := fmt.Sprintf("- %s `%s`", formatAt(entry.At), entry.ID)
		if entry.Ref != "" {
			line += " → `" + entry.Ref + "`"
		}
		line += "：" + actorLine(entry.Actor)
		if entry.Chosen != "" {
			line += "，结论 `" + entry.Chosen + "`"
		}
		if entry.Effect != "" {
			line += "，" + text(entry.Effect)
		}
		builder.WriteString(line + "\n")
	}
	builder.WriteString("\n")
}

func writeCorrectionSection(builder *strings.Builder, live []Live) {
	matches := make([]Live, 0, 4)
	for _, item := range live {
		if item.Entry.Kind == dto.DecisionKindCorrection {
			matches = append(matches, item)
		}
	}
	if len(matches) == 0 {
		return
	}
	builder.WriteString(fmt.Sprintf("## 更正（%d 条，改错只走这里）\n\n", len(matches)))
	for _, item := range matches {
		entry := item.Entry
		builder.WriteString(fmt.Sprintf("- %s `%s` 更正 `%s`：%s（%s）\n",
			formatAt(entry.At), entry.ID, entry.Ref, text(entry.Reason), actorLine(entry.Actor)))
	}
	builder.WriteString("\n")
}

// PendingMarkdown 渲染看板「待你拍板」列（一列 = 一张表，一行 = 一个决策点）。
func PendingMarkdown(rows []dto.DecisionEntry) []byte {
	pending := Pending(Fold(rows))
	var builder strings.Builder
	builder.WriteString(pendingHeader)
	builder.WriteString("> 排序 = 最坏影响权重（none 0 / low 1 / medium 2 / high 3 / critical 4）" +
		"× 不可逆系数（reversible 1 / unknown 2 / irreversible 3），降序；同分按开启时间早者，再同分按 ID。\n")
	builder.WriteString(fmt.Sprintf(
		"> 事实流：`.seelex/%s/%s`（append-only）；完整审计清单：`.seelex/%s/%s`。"+
			"本文件由账本重写，手改会被覆盖。\n\n",
		dto.DecisionDirName, FileName, dto.DecisionDirName, AuditFile))
	if len(pending) == 0 {
		builder.WriteString("当前没有待你拍板的决策。\n")
		return []byte(builder.String())
	}
	builder.WriteString("| # | 分数 | 最坏影响 | 可逆性 | 决策点 | 要人拍什么 | 会话 | 开启时间 |\n")
	builder.WriteString("|---|---|---|---|---|---|---|---|\n")
	for index, entry := range pending {
		builder.WriteString(fmt.Sprintf("| %d | **%d** | %s | %s | `%s` | %s | `%s` | %s |\n",
			index+1, dto.DecisionScore(entry), orUnknown(entry.Worst.Level),
			orUnknown(entry.Reversibility), entry.ID, cell(entry.Question),
			orNone(entry.Session), formatAt(entry.At)))
	}
	return []byte(builder.String())
}

// WriteDerived 从事实流重建两份派生件（原子整份重写；事实为空时删掉派生物）。
func WriteDerived(projectRoot string) error {
	return writeDerived(projectRoot, false)
}

func writeDerived(projectRoot string, migrating bool) error {
	rows, err := readAll(projectRoot, migrating)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		for _, path := range []string{AuditPath(projectRoot), PendingPath(projectRoot)} {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		return nil
	}
	targets := []struct {
		path string
		data []byte
	}{
		{path: AuditPath(projectRoot), data: AuditMarkdown(rows)},
		{path: PendingPath(projectRoot), data: PendingMarkdown(rows)},
	}
	for _, target := range targets {
		lock := storeboard.Mutex(target.path)
		lock.Lock()
		if err := os.MkdirAll(dirOf(target.path), 0o700); err != nil {
			lock.Unlock()
			return err
		}
		err := storeroot.WriteAtomic(target.path, target.data, 0o600)
		lock.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

func dirOf(path string) string {
	index := strings.LastIndexAny(path, `/\`)
	if index < 0 {
		return "."
	}
	return path[:index]
}

func writeEvidence(builder *strings.Builder, evidence []dto.DecisionEvidence) {
	if len(evidence) == 0 {
		builder.WriteString("- 证据：**无**（I2 只对决策点强制；结案条目可以没有新证据）\n")
		return
	}
	builder.WriteString("- 证据（" + strconv.Itoa(len(evidence)) + "）：\n")
	for _, item := range evidence {
		line := "  - [" + item.Grade + "] " + codeOrDash(text(item.Ref))
		if item.Note != "" {
			line += "（" + text(item.Note) + "）"
		}
		builder.WriteString(line + "\n")
	}
}

func impactLine(impact dto.DecisionImpact) string {
	line := orUnknown(impact.Level)
	if impact.Summary != "" {
		line += " —— " + text(impact.Summary)
	}
	if len(impact.Paths) > 0 {
		line += "｜路径：" + codeOrDash(strings.Join(sanitizeAll(impact.Paths), "、"))
	}
	if len(impact.Commands) > 0 {
		line += "｜命令：" + codeOrDash(strings.Join(sanitizeAll(impact.Commands), "、"))
	}
	return line
}

func optionsLine(options []dto.DecisionOption) string {
	if len(options) == 0 {
		return "（无）"
	}
	parts := make([]string, 0, len(options))
	for _, option := range options {
		label := "`" + option.ID + "`"
		if option.Label != "" {
			label += " " + text(option.Label)
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, " ｜ ")
}

func actorLine(actor dto.DecisionActor) string {
	line := orNone(actor.Kind)
	if actor.Name != "" {
		line += "/" + text(actor.Name)
	}
	extra := make([]string, 0, 2)
	if actor.Surface != "" {
		extra = append(extra, "面 "+text(actor.Surface))
	}
	if actor.Session != "" {
		extra = append(extra, "会话 `"+actor.Session+"`")
	}
	if len(extra) > 0 {
		line += "（" + strings.Join(extra, "，") + "）"
	}
	return line
}

func reasonSuffix(reason string) string {
	if reason == "" {
		return ""
	}
	return " —— " + text(reason)
}

func sanitizeAll(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if cleaned := text(value); cleaned != "" {
			result = append(result, cleaned)
		}
	}
	return result
}

func codeOrDash(value string) string {
	if value == "" {
		return "—"
	}
	return "`" + value + "`"
}

// text 清洗可提交件里的自由文本：去掉工作区 ID 与绝对路径，压掉换行（审计清单
// 是给人读的一行一条，不是转储）。
func text(value string) string {
	cleaned := textsanitize.KnownText(value)
	cleaned = strings.ReplaceAll(cleaned, "\r", " ")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	return cleaned
}

// cell 清洗表格单元格：竖线必须转义，否则一行决策点会把整张表撑坏。
func cell(value string) string {
	cleaned := text(value)
	if cleaned == "" {
		return "—"
	}
	return strings.ReplaceAll(cleaned, "|", "\\|")
}

func orUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

func orNone(value string) string {
	if value == "" {
		return "—"
	}
	return value
}

func formatAt(at int64) string {
	return time.UnixMilli(at).UTC().Format(time.RFC3339)
}
