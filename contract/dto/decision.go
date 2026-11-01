package dto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// 本文件是 HITL 决策账本的形状与判据词表（设计见
// `docs/arch/hitl-control-plane.md` §3.2 Ledger、§5 H3）。
//
// 账本是**人的裁决**，不是 agent 自己写的记忆——两者最容易混的地方是「谁写的」。
// 形状放 contract/dto 的理由与看板投影同一套：读写两侧（store 落盘、前端渲染、
// 驱动侧读面）都只认这里的词表，别处不许再定义一份。
//
// 三条口径（改之前先读，改错了账本就不可用了）：
//
//  1. **append-only**：账本只追加。改错靠追加 `correction` 条目，撤销靠追加
//     裁决条目。所以形状里**没有** `updated_at` / `deleted` / `version` 这类
//     可变字段——一旦有，「哪一版算数」就得靠约定，账本立刻退化成可变表。
//  2. **谁在什么信息下拍了什么板**：`proposal` 在开决策点的那一刻把信息快照
//     （问题 / 选项 / 证据 / 最坏影响 / 可逆性）抄进账本；`decision` 必须带
//     `ProposalDigest`（用 `DecisionProposalDigest` 从 proposal 现算），落盘时
//     校验一致。这就是「当时看到什么」的机械证明，而不是事后追述。
//  3. **排序不按时间**：看板「待你拍板」列按 `DecisionScore` = 最坏影响权重 ×
//     不可逆系数降序。时间只在同分时当次序键（等得久的先处理），免得高分新项
//     无限插队。
//  4. **字段名以 §3.2 为准，不自创第二套**：文档给的行形状是
//     `{decisionID, at, actor, proposalDigest, option, reason, outcome, rollbackOf?}`。
//     本文件的 JSON 键与之逐字对齐（Go 字段 `ID` → `decisionID`、`Chosen` →
//     `option`、`Effect` → `outcome`、`Ref` → `ref`；回滚行额外写一份
//     `rollbackOf`，值恒等于 `ref`，因为 `ref` 是五种条目共用的链接列）。
//     `kind` 是文档之外**多加**的分类列——文档明确允许它与 `proposalDigest`
//     并存，不是替代关系（`proposalDigest` 才是"当时看到什么"的证明）。
const (
	// DecisionSchema 是账本行信封的版本号。
	DecisionSchema = 1

	// DecisionDirName / DecisionFileName 是事实流落点
	// （`<项目根>/.seelex/decisions/ledger.jsonl`）。
	//
	// 文件名就叫 `ledger.jsonl`：审计的人会直接在这个目录里 `Select-String`，
	// 名字里不该再嵌一层 `decisions/decisions`。
	DecisionDirName  = "decisions"
	DecisionFileName = "ledger.jsonl"

	// DecisionAuditFile 是**派生**的可读审计清单（整份原子重写，与事实流同目录）。
	DecisionAuditFile = "audit.md"

	// DecisionPendingFile 是**派生**的看板「待你拍板」列（落在 `.seelex/board/`）：
	// 它是看板的一列，故与 BOARD.md 同目录；事实仍在 decisions/，派生件可随时重建。
	DecisionPendingFile = "decisions-pending.md"

	// DecisionMaxBatch 是一次追加的行数上限（防止一次误写把账本撑成日志洪水）。
	DecisionMaxBatch = 256
	// DecisionMaxFieldRunes 是单条文本字段的宽度上限：账本是给人读的，不是转储。
	DecisionMaxFieldRunes = 4096
)

// 条目种类词表。
const (
	// DecisionKindProposal 开出一个决策点（= 一条「待你拍板」）。
	DecisionKindProposal = "proposal"
	// DecisionKindDecision 结案：人对某个 proposal 的裁决。
	DecisionKindDecision = "decision"
	// DecisionKindCorrection 追加更正：改错只能这么改。
	DecisionKindCorrection = "correction"
	// DecisionKindCheckpoint 可逆点入账（批准前立的点）。
	DecisionKindCheckpoint = "checkpoint"
	// DecisionKindRollback 回滚入账：Ref 指向被回滚的 checkpoint。
	DecisionKindRollback = "rollback"
	// DecisionKindOrphanDispose 孤儿审批的人工处置入账（作废 / 重新挂上）。
	DecisionKindOrphanDispose = "orphan_dispose"
)

// 最坏影响档位（排序权重来源）。
const (
	DecisionImpactNone     = "none"
	DecisionImpactLow      = "low"
	DecisionImpactMedium   = "medium"
	DecisionImpactHigh     = "high"
	DecisionImpactCritical = "critical"
)

// 可逆性档位（一等属性，不是风险评估的副产品：§3.3）。
const (
	DecisionReversible           = "reversible"
	DecisionReversibilityUnknown = "unknown"
	DecisionIrreversible         = "irreversible"
)

// 拍板主体：人、agent、驱动（driver 侧自动裁决）、系统。
const (
	DecisionActorUser   = "user"
	DecisionActorAgent  = "agent"
	DecisionActorDriver = "driver"
	DecisionActorSystem = "system"
)

// 信息三档（§3.4）：卡片上每个论断都要标档，前置审批的影响面必须是 fact/proof。
const (
	DecisionEvidenceFog   = "fog"
	DecisionEvidenceFact  = "fact"
	DecisionEvidenceProof = "proof"
)

// DecisionKinds 返回接受的条目种类（稳定序：报告与校验共用一份）。
func DecisionKinds() []string {
	return []string{
		DecisionKindProposal,
		DecisionKindDecision,
		DecisionKindCorrection,
		DecisionKindCheckpoint,
		DecisionKindRollback,
		DecisionKindOrphanDispose,
	}
}

// DecisionActor 是「谁拍的板」。
type DecisionActor struct {
	Kind    string `json:"kind"`
	Name    string `json:"name,omitempty"`
	Session string `json:"session,omitempty"`
	// Surface 是拍板发生的面（gui / tui / headless / tool），审计时要能区分。
	Surface string `json:"surface,omitempty"`
}

// DecisionOption 是提案给出的一个选项。
type DecisionOption struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

// DecisionEvidence 是一条证据引用（带信息档位，§3.4）。
type DecisionEvidence struct {
	Grade string `json:"grade"`
	Ref   string `json:"ref"`
	Note  string `json:"note,omitempty"`
}

// DecisionImpact 是最坏影响面（§3.2 的 touches + blastRadius 的最小合并形状）。
type DecisionImpact struct {
	Level    string   `json:"level"`
	Summary  string   `json:"summary,omitempty"`
	Paths    []string `json:"paths,omitempty"`
	Commands []string `json:"commands,omitempty"`
}

// DecisionEntry 是账本里的一行（append-only 事实）。At 是 Unix 毫秒。
//
// JSON 键逐字对照 `docs/arch/hitl-control-plane.md` §3.2：
//
//	decisionID  ← ID                谁的这一行（稳定锚点，重复 ID 拒绝入账）
//	at          ← At                入账时刻（Unix 毫秒；渲染时转 RFC3339）
//	actor       ← Actor             谁拍的板 / 谁立的事
//	proposalDigest ← ProposalDigest 「当时看到的信息面」指纹（结案行必填）
//	option      ← Chosen            选了哪个选项
//	reason      ← Reason            为什么这么拍
//	outcome     ← Effect            结果（回滚后现场 / 处置后现场 / 立点捕获了什么）
//	rollbackOf  ← RollbackOf        仅回滚行：被回滚的 checkpoint（恒等于 Ref）
//
// 文档之外**多加**的列（只加不删）：`schema` / `kind`（分类）/ `ref`（通用链接）/
// `session` / `project` / `question` / `options` / `evidence`（带三档信息档位）/
// `worst`（最坏影响面）/ `reversibility`（可逆性，一等属性）。
type DecisionEntry struct {
	Schema  int           `json:"schema"`
	ID      string        `json:"decisionID"`
	At      int64         `json:"at"`
	Kind    string        `json:"kind"`
	Ref     string        `json:"ref,omitempty"`
	Session string        `json:"session,omitempty"`
	Project string        `json:"project,omitempty"`
	Actor   DecisionActor `json:"actor"`

	Question      string             `json:"question,omitempty"`
	Options       []DecisionOption   `json:"options,omitempty"`
	Chosen        string             `json:"option,omitempty"`
	Reason        string             `json:"reason,omitempty"`
	Evidence      []DecisionEvidence `json:"evidence,omitempty"`
	Worst         DecisionImpact     `json:"worst,omitempty"`
	Reversibility string             `json:"reversibility,omitempty"`

	// ProposalDigest 是「当时看到的信息状态」的指纹（decision 条目必填）。
	ProposalDigest string `json:"proposalDigest,omitempty"`
	// RollbackOf 是回滚行的专用列（§3.2 的 `rollbackOf`）：被回滚的 checkpoint。
	// 落盘侧对 `kind=rollback` 的行自动填成 `Ref`，两者不一致直接拒收。
	RollbackOf string `json:"rollbackOf,omitempty"`
	// Effect 是结果（回滚结果 / 处置结果 / checkpoint 捕获了什么）。
	Effect string `json:"outcome,omitempty"`
}

// Validate 判定一行能不能进账本（缺字段直接拒绝，不许留空糊过去）。
func (entry DecisionEntry) Validate() error {
	if entry.Schema != 0 && entry.Schema != DecisionSchema {
		return fmt.Errorf("决策账本: 未知 schema %d（只认 %d）", entry.Schema, DecisionSchema)
	}
	if err := validateDecisionToken("ID", entry.ID); err != nil {
		return err
	}
	if entry.At <= 0 {
		return fmt.Errorf("决策账本: 条目 %q 缺 At（Unix 毫秒时间戳，入账时间）", entry.ID)
	}
	if !IsDecisionKind(entry.Kind) {
		return fmt.Errorf("决策账本: 条目 %q 的 kind %q 不在词表里（%s）",
			entry.ID, entry.Kind, strings.Join(DecisionKinds(), "/"))
	}
	if !isDecisionActorKind(entry.Actor.Kind) {
		return fmt.Errorf("决策账本: 条目 %q 的主体 kind %q 不在词表里（user/agent/driver/system）",
			entry.ID, entry.Actor.Kind)
	}
	if err := checkDecisionWidth(entry); err != nil {
		return err
	}
	for _, option := range entry.Options {
		if err := validateDecisionToken("选项 ID", option.ID); err != nil {
			return err
		}
	}
	for _, evidence := range entry.Evidence {
		if !isDecisionEvidenceGrade(evidence.Grade) {
			return fmt.Errorf("决策账本: 条目 %q 的证据档位 %q 不在词表里（fog/fact/proof）",
				entry.ID, evidence.Grade)
		}
		if strings.TrimSpace(evidence.Ref) == "" {
			return fmt.Errorf("决策账本: 条目 %q 有一条证据没有 Ref（证据必须指得动）", entry.ID)
		}
	}
	switch entry.Kind {
	case DecisionKindProposal:
		if err := checkProposalShape(entry); err != nil {
			return err
		}
	case DecisionKindDecision:
		if err := validateDecisionToken("Ref", entry.Ref); err != nil {
			return fmt.Errorf("决策账本: 结案条目 %q 必须用 Ref 指向它结的决策点: %w", entry.ID, err)
		}
		if err := validateDecisionToken("Chosen", entry.Chosen); err != nil {
			return fmt.Errorf("决策账本: 结案条目 %q 必须带结论选项: %w", entry.ID, err)
		}
		if strings.TrimSpace(entry.ProposalDigest) == "" {
			return fmt.Errorf("决策账本: 结案条目 %q 缺 ProposalDigest（否则回答不了「当时看到什么」）", entry.ID)
		}
	case DecisionKindCorrection:
		if err := validateDecisionToken("Ref", entry.Ref); err != nil {
			return fmt.Errorf("决策账本: 更正条目 %q 必须用 Ref 指向被更正的条目: %w", entry.ID, err)
		}
		if strings.TrimSpace(entry.Reason) == "" {
			return fmt.Errorf("决策账本: 更正条目 %q 必须写 Reason（为什么改）", entry.ID)
		}
	case DecisionKindCheckpoint:
		if strings.TrimSpace(entry.Effect) == "" && len(entry.Evidence) == 0 {
			return fmt.Errorf("决策账本: checkpoint 条目 %q 必须写 Effect（捕获了什么）或带证据", entry.ID)
		}
	case DecisionKindRollback:
		if err := validateDecisionToken("Ref", entry.Ref); err != nil {
			return fmt.Errorf("决策账本: 回滚条目 %q 必须用 Ref 指向被回滚的 checkpoint: %w", entry.ID, err)
		}
		if strings.TrimSpace(entry.Effect) == "" {
			return fmt.Errorf("决策账本: 回滚条目 %q 必须写 Effect（回滚后现场是什么样）", entry.ID)
		}
	case DecisionKindOrphanDispose:
		if err := validateDecisionToken("Ref", entry.Ref); err != nil {
			return fmt.Errorf("决策账本: 孤儿处置条目 %q 必须用 Ref 指向被处置的决策点: %w", entry.ID, err)
		}
		if err := validateDecisionToken("Chosen", entry.Chosen); err != nil {
			return fmt.Errorf("决策账本: 孤儿处置条目 %q 必须写处置结论: %w", entry.ID, err)
		}
		if !IsDecisionDisposition(entry.Chosen) {
			return fmt.Errorf("决策账本: 孤儿处置条目 %q 的处置结论 %q 不在词表里（%s）",
				entry.ID, entry.Chosen, strings.Join(DecisionDispositions(), "/"))
		}
		if strings.TrimSpace(entry.Effect) == "" {
			return fmt.Errorf("决策账本: 孤儿处置条目 %q 必须写 Effect（处置后的现场）", entry.ID)
		}
	}
	if strings.TrimSpace(entry.RollbackOf) != "" {
		// rollbackOf 是 §3.2 的专用列；它和通用链接 ref 必须指同一个目标，
		// 否则同一行里会有两个回退目标，审计无法判断退到了哪儿。
		if err := validateDecisionToken("rollbackOf", entry.RollbackOf); err != nil {
			return err
		}
		if target := strings.TrimSpace(entry.Ref); target != "" && target != strings.TrimSpace(entry.RollbackOf) {
			return fmt.Errorf("决策账本: 条目 %q 的 rollbackOf=%q 与 ref=%q 不一致（一行里回退目标只能有一个）",
				entry.ID, entry.RollbackOf, entry.Ref)
		}
	}
	if entry.Worst.Level != "" {
		if _, ok := DecisionImpactWeight(entry.Worst.Level); !ok {
			return fmt.Errorf("决策账本: 条目 %q 的影响档位 %q 不在词表里（none/low/medium/high/critical）",
				entry.ID, entry.Worst.Level)
		}
	}
	if entry.Reversibility != "" {
		if _, ok := DecisionReversibilityFactor(entry.Reversibility); !ok {
			return fmt.Errorf("决策账本: 条目 %q 的可逆性 %q 不在词表里（reversible/unknown/irreversible）",
				entry.ID, entry.Reversibility)
		}
	}
	return nil
}

// checkProposalShape 钉住 I2「无证据不请求」：开决策点必须自带影响面与证据。
func checkProposalShape(entry DecisionEntry) error {
	if strings.TrimSpace(entry.Question) == "" {
		return fmt.Errorf("决策账本: 决策点 %q 缺 Question（要人拍什么板）", entry.ID)
	}
	if len(entry.Options) < 1 {
		return fmt.Errorf("决策账本: 决策点 %q 至少给一个选项（没有选项就不是决策点，是通知）", entry.ID)
	}
	seen := make(map[string]bool, len(entry.Options))
	for _, option := range entry.Options {
		if seen[option.ID] {
			return fmt.Errorf("决策账本: 决策点 %q 的选项 ID %q 重复", entry.ID, option.ID)
		}
		seen[option.ID] = true
	}
	if entry.Chosen != "" {
		return fmt.Errorf("决策账本: 决策点 %q 刚开出来就带结论（结论只能由结案条目追加）", entry.ID)
	}
	if entry.Worst.Level == "" {
		return fmt.Errorf("决策账本: 决策点 %q 缺最坏影响面（Worst.Level）", entry.ID)
	}
	if entry.Reversibility == "" {
		return fmt.Errorf("决策账本: 决策点 %q 缺可逆性（Reversibility）", entry.ID)
	}
	if len(entry.Evidence) == 0 {
		return fmt.Errorf("决策账本: 决策点 %q 没有任何证据（I2：无证据不请求）", entry.ID)
	}
	return nil
}

func checkDecisionWidth(entry DecisionEntry) error {
	fields := []struct {
		name  string
		value string
	}{
		{name: "Question", value: entry.Question},
		{name: "Reason", value: entry.Reason},
		{name: "Effect", value: entry.Effect},
		{name: "Worst.Summary", value: entry.Worst.Summary},
	}
	for _, field := range fields {
		if len([]rune(field.value)) > DecisionMaxFieldRunes {
			return fmt.Errorf("决策账本: 条目 %q 的 %s 超宽（%d 字符 > %d）",
				entry.ID, field.name, len([]rune(field.value)), DecisionMaxFieldRunes)
		}
	}
	return nil
}

// validateDecisionToken 校验 ID/Ref/选项这类「键」：不许空、不许当路径用。
func validateDecisionToken(label, value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fmt.Errorf("决策账本: %s 不能为空", label)
	}
	if len(trimmed) > 128 {
		return fmt.Errorf("决策账本: %s 过长（%d 字节 > 128）", label, len(trimmed))
	}
	for _, r := range trimmed {
		switch {
		case r < 0x20 || r == 0x7f:
			return fmt.Errorf("决策账本: %s=%q 含控制字符", label, trimmed)
		case r == '/' || r == '\\' || r == ':' || r == '<' || r == '>' || r == '"' || r == '|' || r == '?' || r == '*':
			return fmt.Errorf("决策账本: %s=%q 含路径分隔符或非法字符", label, trimmed)
		}
	}
	return nil
}

// IsDecisionKind 判定一个 kind 是否在本词表里。
//
// 导出是为了让**读面**也能校验：账本落点只有一个文件，读的人必须先确认每一行
// 都是本词表的条目（外来形状的行不许悄悄折进「当前视图」）。
func IsDecisionKind(kind string) bool {
	for _, candidate := range DecisionKinds() {
		if kind == candidate {
			return true
		}
	}
	return false
}

func isDecisionActorKind(kind string) bool {
	switch kind {
	case DecisionActorUser, DecisionActorAgent, DecisionActorDriver, DecisionActorSystem:
		return true
	default:
		return false
	}
}

func isDecisionEvidenceGrade(grade string) bool {
	switch grade {
	case DecisionEvidenceFog, DecisionEvidenceFact, DecisionEvidenceProof:
		return true
	default:
		return false
	}
}

// DecisionImpactWeight 把影响档位折成权重（none=0 … critical=4）。
func DecisionImpactWeight(level string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case DecisionImpactNone:
		return 0, true
	case DecisionImpactLow:
		return 1, true
	case DecisionImpactMedium:
		return 2, true
	case DecisionImpactHigh:
		return 3, true
	case DecisionImpactCritical:
		return 4, true
	default:
		return 0, false
	}
}

// DecisionReversibilityFactor 把可逆性折成乘数：越撤不回越该排前面。
func DecisionReversibilityFactor(reversibility string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(reversibility)) {
	case DecisionReversible:
		return 1, true
	case DecisionReversibilityUnknown:
		return 2, true
	case DecisionIrreversible:
		return 3, true
	default:
		return 0, false
	}
}

// DecisionScore 是「待你拍板」列的排序键 = 最坏影响权重 × 不可逆系数。
//
// 未知值按 medium × unknown 计（2×2=4），理由：**不许静默沉底**——一个没标
// 影响面的决策点，比一个如实标了 low 的更值得人先看一眼。
func DecisionScore(entry DecisionEntry) int {
	weight, ok := DecisionImpactWeight(entry.Worst.Level)
	if !ok {
		weight = 2
	}
	factor, ok := DecisionReversibilityFactor(entry.Reversibility)
	if !ok {
		factor = 2
	}
	return weight * factor
}

// DecisionProposalDigest 算「当时看到的信息状态」的指纹（decision 条目用它绑定
// 决策点，落盘时比对；不一致 = 人是在另一份信息下拍的板，必须重新开卡片）。
//
// 只取**信息面**（问题 / 选项 / 证据 / 影响 / 可逆性 / 会话），不取时间与主体：
// 同一个人在晚 5 秒看到同样的信息，指纹必须一样，否则每条都要重新拍。
func DecisionProposalDigest(entry DecisionEntry) string {
	shape := struct {
		Kind          string             `json:"kind"`
		Session       string             `json:"session"`
		Question      string             `json:"question"`
		Options       []DecisionOption   `json:"options"`
		Evidence      []DecisionEvidence `json:"evidence"`
		Worst         DecisionImpact     `json:"worst"`
		Reversibility string             `json:"reversibility"`
	}{
		Kind:          entry.Kind,
		Session:       entry.Session,
		Question:      entry.Question,
		Options:       entry.Options,
		Evidence:      entry.Evidence,
		Worst:         entry.Worst,
		Reversibility: entry.Reversibility,
	}
	data, err := json.Marshal(shape)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
