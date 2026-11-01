package decision

import (
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是**孤儿审批的人工处置 → 账本条目**的映射（wi-p5-orphan）。
//
// 与 `approval.go` 的分工完全一样：这里只做纯映射（不读盘、不取时间、不改判定），
// 落盘由 `store/decision.Append` 负责，签发时机由装配侧（boot 的账本适配器）决定。
//
// 为什么要两张行：
//
//	proposal        这张卡**开点时的信息面**（问题 / 选项 / 影响 / 证据）。
//	                孤儿处置发生在"宿主已死、板子重启"之后，进程内什么都没了；
//	                账本要能回答"人当时看到的是哪张卡"，只能从盘上事实
//	                （approval.opened 的载荷）把提案行重建出来。
//	orphan_dispose  人拍的那一板（作废 / 重新挂上）+ 为什么。
//
// 两张行必须在**同一批**里追加（`store/decision` 的整批全进或全不进）：只进处置行
// 会得到一条悬空引用（ErrRefNotFound），只进提案行则人的裁决没有落账。

// OrphanApprovalFacts 是盘面上那笔审批的事实（孤儿处置时用来重建提案行）。
//
// 字段逐项对应 approval.opened 载荷：OpenedSeq 是落盘序号（证据引用它，审计能
// 一步定位到时间线上的那一行），Interaction 是老数据可能缺失的可读投影。
type OrphanApprovalFacts struct {
	SessionID   string
	Project     string
	DecisionID  string
	OpenedAt    time.Time
	OpenedSeq   uint64
	HostUPID    string
	Interaction *contracthub.InteractionView
}

// OrphanDisposeID 是处置条目的稳定 ID。
//
// 约定：一条提案 + 一种处置 = 一行。所以它由（提案 ID, 处置结论）拼出来，
// 重放同一件事会被 `ErrDuplicateID` 挡住——那正是我们要的（处置不许重写，
// 只能追加 correction / 另一条处置）。
func OrphanDisposeID(proposalID, action string) string {
	return sanitizeID(proposalID) + "-orphan-" + sanitizeID(action)
}

// FromOrphanApprovalFacts 把盘上那笔审批折成**提案行**（proposal）。
//
// 口径（缺什么就如实说缺什么，不许编）：
//   - 投影缺失（老数据只有 decision_id）⇒ 问题写成"盘上事实没有可读投影"，
//     选项表给一个 `unknown` 占位，并补一条 fog 级证据。**不猜**原来的问题是什么；
//   - 影响面取 Risk 档位近似（与 `FromApproval` 同一口径），并留一条 fog 证据说明
//     "这一格是推测，不是事实"。
func FromOrphanApprovalFacts(facts OrphanApprovalFacts) (dto.DecisionEntry, error) {
	if strings.TrimSpace(facts.DecisionID) == "" {
		return dto.DecisionEntry{}, fmt.Errorf("决策账本: 孤儿处置缺审批 ID，无法重建提案行")
	}
	if facts.OpenedAt.IsZero() {
		return dto.DecisionEntry{}, fmt.Errorf("决策账本: 审批 %q 缺开点时刻（必须显式给 OpenedAt）", facts.DecisionID)
	}
	entry := dto.DecisionEntry{
		Schema:        dto.DecisionSchema,
		ID:            ProposalID(facts.DecisionID),
		At:            facts.OpenedAt.UnixMilli(),
		Kind:          dto.DecisionKindProposal,
		Session:       facts.SessionID,
		Project:       facts.Project,
		Actor:         dto.DecisionActor{Kind: dto.DecisionActorAgent, Session: facts.SessionID},
		Question:      orphanQuestion(facts),
		Options:       orphanOptions(facts),
		Worst:         orphanImpact(facts),
		Reversibility: dto.DecisionReversibilityUnknown,
		Evidence:      orphanEvidence(facts),
	}
	if facts.Interaction != nil && strings.TrimSpace(facts.Interaction.ToolName) != "" {
		entry.Actor.Name = facts.Interaction.ToolName
	}
	if err := entry.Validate(); err != nil {
		return dto.DecisionEntry{}, err
	}
	return entry, nil
}

// FromOrphanDispose 把人这次的处置折成**处置行**（orphan_dispose）。
//
// 它带 Ref（指向提案行）、Chosen（处置结论）、Effect（处置后的现场）、
// Reason（为什么）。**不带** ProposalDigest：处置不是对提案信息面的裁决，
// 人说的是"这张卡我不等了 / 它仍有效"，不是"我看了这版信息所以同意"。
func FromOrphanDispose(
	proposal dto.DecisionEntry,
	action string,
	reason string,
	actor dto.DecisionActor,
	at time.Time,
) (dto.DecisionEntry, error) {
	action = strings.TrimSpace(action)
	if !dto.IsDecisionDisposition(action) {
		return dto.DecisionEntry{}, fmt.Errorf("决策账本: 未知处置结论 %q（只认 %s）",
			action, strings.Join(dto.DecisionDispositions(), "/"))
	}
	if at.IsZero() {
		return dto.DecisionEntry{}, fmt.Errorf("决策账本: 孤儿处置缺时间（必须显式给 At）")
	}
	if strings.TrimSpace(proposal.ID) == "" {
		return dto.DecisionEntry{}, fmt.Errorf("决策账本: 孤儿处置缺提案行（要拿它的 ID 做 Ref）")
	}
	if actor.Kind == "" {
		actor = dto.DecisionActor{Kind: dto.DecisionActorUser, Session: proposal.Session}
	}
	entry := dto.DecisionEntry{
		Schema:  dto.DecisionSchema,
		ID:      OrphanDisposeID(proposal.ID, action),
		At:      at.UnixMilli(),
		Kind:    dto.DecisionKindOrphanDispose,
		Ref:     proposal.ID,
		Session: proposal.Session,
		Project: proposal.Project,
		Actor:   actor,
		Chosen:  action,
		Reason:  strings.TrimSpace(reason),
		Effect:  orphanEffect(action),
	}
	if err := entry.Validate(); err != nil {
		return dto.DecisionEntry{}, err
	}
	return entry, nil
}

// OrphanDisposeBatch 组出这次处置要追加的整批条目，并返回处置行的 ID。
//
// 为什么要看 `existing`：提案行可能**已经**在账本里（GUI 记账那条链路会写）。
// 重复追加会得 ErrDuplicateID 而整批被拒——那时人的处置就白点了。所以先看
// 账本里有没有这张卡：有就只追加处置行。
func OrphanDisposeBatch(
	existing []dto.DecisionEntry,
	facts OrphanApprovalFacts,
	action, reason string,
	actor dto.DecisionActor,
	at time.Time,
) ([]dto.DecisionEntry, string, error) {
	proposalID := ProposalID(facts.DecisionID)
	var proposal *dto.DecisionEntry
	for index := range existing {
		if existing[index].ID == proposalID {
			proposal = &existing[index]
			break
		}
	}
	batch := make([]dto.DecisionEntry, 0, 2)
	if proposal == nil {
		fresh, err := FromOrphanApprovalFacts(facts)
		if err != nil {
			return nil, "", err
		}
		proposal = &fresh
		batch = append(batch, fresh)
	}
	dispose, err := FromOrphanDispose(*proposal, action, reason, actor, at)
	if err != nil {
		return nil, "", err
	}
	batch = append(batch, dispose)
	return batch, dispose.ID, nil
}

func orphanQuestion(facts OrphanApprovalFacts) string {
	if facts.Interaction != nil {
		if question := strings.TrimSpace(facts.Interaction.Question); question != "" {
			return question
		}
	}
	return fmt.Sprintf("审批 %s 在等答复（盘上事实没有可读投影）", facts.DecisionID)
}

func orphanOptions(facts OrphanApprovalFacts) []dto.DecisionOption {
	if facts.Interaction != nil && len(facts.Interaction.Options) > 0 {
		options := make([]dto.DecisionOption, 0, len(facts.Interaction.Options))
		for _, option := range facts.Interaction.Options {
			if strings.TrimSpace(option.ID) == "" {
				continue
			}
			options = append(options, dto.DecisionOption{ID: option.ID, Label: option.Label})
		}
		if len(options) > 0 {
			return options
		}
	}
	// 老数据没有选项表：给一个占位，并在证据里如实标注"选项缺失"——
	// 编一份 approve/deny 出来，就等于替当时的宿主编了选项。
	return []dto.DecisionOption{{ID: "unknown", Label: "（盘上事实没有选项表）"}}
}

func orphanImpact(facts OrphanApprovalFacts) dto.DecisionImpact {
	level := ""
	if facts.Interaction != nil {
		switch strings.ToLower(strings.TrimSpace(facts.Interaction.Risk)) {
		case dto.DecisionImpactHigh:
			level = dto.DecisionImpactHigh
		case dto.DecisionImpactMedium:
			level = dto.DecisionImpactMedium
		case dto.DecisionImpactLow:
			level = dto.DecisionImpactLow
		}
	}
	if level == "" {
		level = dto.DecisionImpactMedium
	}
	return dto.DecisionImpact{
		Level:   level,
		Summary: "由盘面 approval.opened 事实折回；Risk 档位只能当上界近似",
	}
}

func orphanEvidence(facts OrphanApprovalFacts) []dto.DecisionEvidence {
	evidence := []dto.DecisionEvidence{
		{
			Grade: dto.DecisionEvidenceFact,
			Ref:   fmt.Sprintf("hub:approval.opened#%d", facts.OpenedSeq),
			Note:  "盘上开点事实（会话事件库的落盘序号）",
		},
		{
			Grade: dto.DecisionEvidenceFact,
			Ref:   "hub:approval.opened.host",
			Note:  firstNonEmpty(facts.HostUPID, "老数据没有记开卡宿主"),
		},
	}
	if facts.Interaction == nil {
		evidence = append(evidence, dto.DecisionEvidence{
			Grade: dto.DecisionEvidenceFog,
			Ref:   "approval-projection",
			Note:  "盘上事实没有可读投影（老宿主只报了 decision_id）：问题与选项表缺失",
		})
	}
	evidence = append(evidence, dto.DecisionEvidence{
		Grade: dto.DecisionEvidenceFog,
		Ref:   "approval-risk",
		Note:  "契约里没有影响面字段；Risk 是操作风险档，只能当上界近似",
	})
	return evidence
}

func orphanEffect(action string) string {
	if action == dto.DecisionDisposeReattach {
		return "重新挂上：这张卡仍有效、继续等人拍板（未被裁决；会话仍按 awaiting_approval 记）"
	}
	return "作废：这张卡不再算数，板侧清掉 awaiting_approval 与待批投影（没有替人写同意/拒绝）"
}
