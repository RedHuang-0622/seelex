// Package decision turns **real approval records** into decision-ledger entries.
//
// 分层口径（为什么这个映射不在 store 里）：`store/**` 的依赖闭包只许向下
// （`e2e/store_boundary_test.go` 的 I6），而审批形状在 `contract` 根包、它自己
// 带着 `kernel/event` 这条边——store 侧一旦 import 它，底座就反向依赖上层。
// 所以职责这样切：
//
//	store/decision      落盘（append-only 事实流）、折叠、派生件渲染——不认审批
//	application/decision 审批记录 → 账本条目的映射（本包）——不碰盘
//	装配侧（boot 的回调） 把两者串起来：卡片开出记 proposal，人拍板记 decision
//
// 本文件是**真实审批记录 → 账本条目**的映射（不是第二套审批）。
//
// 为什么要有它：账本要回答「谁在什么信息下拍了什么板」，而今天的
// `contract.ApprovalRequest` 只有工具视角的字段（Question / Options / Risk /
// ToolName / Preview，见 hitl-control-plane.md §2 缺口表）。缺的那些（意图、
// 影响面、可逆性、证据、拍板主体）由调用方经 `ApprovalMeta` 从**客观事实**里
// 填（是否写主工作区 / 是否对外 / 是否删数据）；填不到就留 unknown，
// 不许让模型替自己打分。
//
// 映射是纯函数：不读盘、不取当前时间、不改判定。落盘由 `store/decision.Append`
// 负责，签发时机由装配侧（`ApprovalBroker.SetObserver` 的回调）决定——
// 本轮只落映射与最小写入 API，不改变任何审批行为。
package decision

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ApprovalMeta 是契约里还没有、但账本必须有的那部分信息。
type ApprovalMeta struct {
	// Session / Project 是归属；Session 空表示进程级（legacy 面）审批。
	Session string
	Project string
	// At 是这一行事实的入账时间（零值会被拒绝：账本不许"现在"这种隐式时间）。
	At time.Time
	// Actor 是发起方（提案）或拍板方（结案）。
	Actor dto.DecisionActor
	// Intent 是"为什么做这件事"（§2 缺口表第一行）；非空时补在问题前面。
	Intent string
	// Worst 是影响面。空则退化成 Risk 档位近似（见 impactFromRisk）。
	Worst dto.DecisionImpact
	// Reversibility 为空按 unknown 记账（不可逆是一等属性，不许猜）。
	Reversibility string
	// Evidence 是证据引用（带信息档位）。
	Evidence []dto.DecisionEvidence
}

// ProposalID 把审批 ID 折成账本条目 ID（账本 ID 不许含路径分隔符与控制字符）。
//
// 约定：一个审批 = 一个决策点 = 一个条目 ID。卡片被更正后（指纹变了）必须用新的
// 审批重新问人，也就会拿到新的 ID——旧卡片不会被悄悄复用。
func ProposalID(approvalID string) string {
	cleaned := sanitizeID(approvalID)
	if strings.HasPrefix(cleaned, "approval-") {
		return cleaned
	}
	return "approval-" + cleaned
}

// DecisionID 是某个决策点的结案条目 ID。
func DecisionID(proposalID string) string {
	return sanitizeID(proposalID) + "-decision"
}

func sanitizeID(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "unknown"
	}
	replacer := strings.NewReplacer(
		"/", "-", "\\", "-", ":", "-", "<", "-", ">", "-",
		"\"", "-", "|", "-", "?", "-", "*", "-", " ", "-", "\t", "-", "\n", "-", "\r", "-",
	)
	cleaned := replacer.Replace(trimmed)
	if len(cleaned) > 96 {
		cleaned = cleaned[:96]
	}
	return cleaned
}

// FromApproval 把一次真实审批请求映射成**决策点**条目（proposal）。
func FromApproval(request contract.ApprovalRequest, meta ApprovalMeta) (dto.DecisionEntry, error) {
	if strings.TrimSpace(request.ID) == "" {
		return dto.DecisionEntry{}, fmt.Errorf("决策账本: 审批没有 ID，无法作为决策点入账")
	}
	if meta.At.IsZero() {
		return dto.DecisionEntry{}, fmt.Errorf("决策账本: 审批 %q 入账缺时间（必须显式给 At）", request.ID)
	}
	question := strings.TrimSpace(request.Question)
	if intent := strings.TrimSpace(meta.Intent); intent != "" {
		// 工具视角的问题是「允许执行 X 吗」，不是「为什么做这件事」；意图补在前面，
		// 卡片上才有"要做什么/依据什么"的第一句。
		question = intent + " —— " + question
	}
	entry := dto.DecisionEntry{
		Schema:        dto.DecisionSchema,
		ID:            ProposalID(request.ID),
		At:            meta.At.UnixMilli(),
		Kind:          dto.DecisionKindProposal,
		Session:       firstNonEmpty(meta.Session, request.SessionID),
		Project:       meta.Project,
		Actor:         proposalActor(request, meta),
		Question:      question,
		Options:       approvalOptions(request),
		Worst:         approvalImpact(request, meta),
		Reversibility: firstNonEmpty(meta.Reversibility, dto.DecisionReversibilityUnknown),
		Evidence:      approvalEvidence(request, meta),
	}
	if err := entry.Validate(); err != nil {
		return dto.DecisionEntry{}, err
	}
	return entry, nil
}

// FromApprovalDecision 把一次真实审批决议映射成**结案**条目（decision）。
//
// proposal 必须与 `Append` 时那一份逐字段相同：`ProposalDigest` 从它现算，
// 落盘时账本会拿同一份再算一次——对不上就拒绝（人是在另一份信息下拍的板）。
func FromApprovalDecision(
	request contract.ApprovalRequest,
	proposal dto.DecisionEntry,
	optionID string,
	reason string,
	actor dto.DecisionActor,
	at time.Time,
) (dto.DecisionEntry, error) {
	if at.IsZero() {
		return dto.DecisionEntry{}, fmt.Errorf("决策账本: 审批 %q 的决议缺时间（必须显式给 At）", request.ID)
	}
	if strings.TrimSpace(proposal.ID) == "" {
		return dto.DecisionEntry{}, fmt.Errorf("决策账本: 结案缺提案条目（要拿它算 ProposalDigest）")
	}
	entry := dto.DecisionEntry{
		Schema:         dto.DecisionSchema,
		ID:             DecisionID(proposal.ID),
		At:             at.UnixMilli(),
		Kind:           dto.DecisionKindDecision,
		Ref:            proposal.ID,
		Session:        firstNonEmpty(proposal.Session, request.SessionID),
		Project:        proposal.Project,
		Actor:          actor,
		Chosen:         strings.TrimSpace(optionID),
		Reason:         strings.TrimSpace(reason),
		ProposalDigest: dto.DecisionProposalDigest(proposal),
	}
	if entry.Actor.Kind == "" {
		// 人的裁决默认记成 user：审批只能由人结案（agent 结案要走 orphan_dispose）。
		entry.Actor = dto.DecisionActor{Kind: dto.DecisionActorUser, Session: entry.Session}
	}
	if err := entry.Validate(); err != nil {
		return dto.DecisionEntry{}, err
	}
	return entry, nil
}

func proposalActor(request contract.ApprovalRequest, meta ApprovalMeta) dto.DecisionActor {
	if meta.Actor.Kind != "" {
		return meta.Actor
	}
	actor := dto.DecisionActor{Kind: dto.DecisionActorAgent, Session: firstNonEmpty(meta.Session, request.SessionID)}
	if tool := strings.TrimSpace(request.ToolName); tool != "" {
		actor.Name = tool
	}
	return actor
}

func approvalOptions(request contract.ApprovalRequest) []dto.DecisionOption {
	options := make([]dto.DecisionOption, 0, len(request.Options))
	for _, option := range request.Options {
		if strings.TrimSpace(option.ID) == "" {
			continue
		}
		options = append(options, dto.DecisionOption{ID: option.ID, Label: option.Label})
	}
	return options
}

// approvalImpact 取影响面：显式给了就用显式的，否则退化成 Risk 档位近似。
//
// 为什么退化要留痕：`Risk` 是**操作风险档**（low/medium/high），不是「最坏会怎样」；
// 拿它当影响面只是今天唯一可得的上界，等 H0 契约扩字段后必须换掉。所以退化时
// 额外补一条 fog 级证据，让审计能看出"这一格是推测，不是事实"。
func approvalImpact(request contract.ApprovalRequest, meta ApprovalMeta) dto.DecisionImpact {
	if strings.TrimSpace(meta.Worst.Level) != "" {
		return meta.Worst
	}
	impact := dto.DecisionImpact{
		Level:   impactFromRisk(request.Risk),
		Summary: "影响面未申报；这里只有 Risk=" + labelledOrUnknown(strings.TrimSpace(request.Risk)) + " 的上界近似",
	}
	if impact.Level == "" {
		// 连风险档都没有：按 medium 记账（与 DecisionScore 对未知值的口径一致），
		// 不静默沉底。
		impact.Level = dto.DecisionImpactMedium
	}
	return impact
}

func impactFromRisk(risk string) string {
	switch strings.ToLower(strings.TrimSpace(risk)) {
	case dto.DecisionImpactHigh:
		return dto.DecisionImpactHigh
	case dto.DecisionImpactMedium:
		return dto.DecisionImpactMedium
	case dto.DecisionImpactLow:
		return dto.DecisionImpactLow
	default:
		return ""
	}
}

func approvalEvidence(request contract.ApprovalRequest, meta ApprovalMeta) []dto.DecisionEvidence {
	evidence := make([]dto.DecisionEvidence, 0, len(meta.Evidence)+3)
	evidence = append(evidence, meta.Evidence...)
	if tool := strings.TrimSpace(request.ToolName); tool != "" {
		evidence = append(evidence, dto.DecisionEvidence{
			Grade: dto.DecisionEvidenceFact,
			Ref:   "tool:" + sanitizeID(tool),
			Note:  "发起审批的工具",
		})
	}
	if preview := strings.TrimSpace(request.Preview); preview != "" {
		evidence = append(evidence, dto.DecisionEvidence{
			Grade: dto.DecisionEvidenceFact,
			Ref:   "approval-preview",
			Note:  truncateRunes(preview, 200),
		})
	}
	if len(meta.Evidence) == 0 {
		evidence = append(evidence, dto.DecisionEvidence{
			Grade: dto.DecisionEvidenceFog,
			Ref:   "approval-risk",
			Note:  "契约里还没有影响面字段；Risk 是操作风险档，只能当上界近似",
		})
	}
	return evidence
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…（截断 " + strconv.Itoa(len(runes)-limit) + " 字符）"
}

func labelledOrUnknown(value string) string {
	if strings.TrimSpace(value) == "" {
		return "unknown"
	}
	return value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
