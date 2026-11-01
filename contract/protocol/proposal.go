package model

// 本文件是 HITL 控制面的**提案十字段**（`docs/arch/hitl-control-plane.md` §3.2
// Proposal 行 + §5 H0）：一次待批请求要变成「人一句话就能拍板的决策对象」，
// 必须自带这十项信息——
//
//	intent / lineage / touches{paths,commands,hosts,permissions} / blastRadius /
//	reversibility / rollbackPlan / evidenceRefs / cost / idempotencyKey / expiresAt
//
// 为什么形状在 `contract/protocol` 而不是 `contract/approval.go`：卡片的渲染面
// 是 `Interaction`（GUI 的 `snapshot.interaction`、宿主的 `InteractionView`
// 都从它投影而来），而 `Interaction` 在 `contract/protocol`。形状留在契约底座、
// 跟着 `Interaction` 一起上线，才不需要在实现包里再定义第二份。
//
// 两条不可放宽的口径：
//  1. **每项必填，或显式 `unknown`**。空字符串 = 漏填（拒绝）；`"unknown"` =
//     申报者承认"这一格我说不清"（通过，但读面必须把它显示成 unknown，不许
//     美化成一句猜测）。这就是 §3.1 I2「无证据不请求」的契约落点：
//     凑不齐信息就开不了审批。
//  2. **可逆性是一等属性**（§3.3）：`reversibility` 只认 reversible /
//     irreversible / unknown 三个字面量；取不到客观事实时才允许 unknown，
//     模型自评必须留痕，不许自造第四种说法。

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Unknown 是"申报者显式承认说不清"的唯一字面量。
//
// 为什么不用空字符串表示未知：空字符串与漏填在 JSON 里长得一样（`omitempty`
// 一省就是同一个东西），读面无法区分"没填"与"真的不知道"——前者是缺陷、
// 后者是事实。审批面必须能区分这两者。
const Unknown = "unknown"

// 可逆性词表（§3.3：不可逆是一等属性，不是风险评估的副产品）。
const (
	ReversibilityReversible   = "reversible"
	ReversibilityIrreversible = "irreversible"
	ReversibilityUnknown      = Unknown
)

// 信息三档（§3.4）：影响面上每一条论断都必须自带档位，人一眼能分出
// "这是模型猜的（Fog）"与"这是可重跑的读数（Proof）"。
//
// 为什么档位放契约而不是渲染层：档位不是显示样式，是**论断的置信度声明**。
// 只在卡面上染色而契约不认，那么"影响面是 Fog"仍能一路走到人眼前，
// 人只能凭语气判断哪句是猜的——§3.4 要求的正是把这一步变成机器可拒的。
const (
	GradeFog   = "fog"
	GradeFact  = "fact"
	GradeProof = "proof"
)

// 触面四类（touches 的分格）；顺序即报错与卡片渲染的顺序。
const (
	TouchPaths       = "paths"
	TouchCommands    = "commands"
	TouchHosts       = "hosts"
	TouchPermissions = "permissions"
)

var touchCategories = []string{TouchPaths, TouchCommands, TouchHosts, TouchPermissions}

// ErrProposalIncomplete 是提案不完整的哨兵（`errors.Is` 可判）。
var ErrProposalIncomplete = errors.New("contract/protocol: 提案十字段不完整")

// Touches 是提案的**影响面四格**：会碰哪些路径、会跑哪些命令、会连哪些主机、
// 会用哪些权限。
//
// 四格各自独立判"必填或显式 unknown"：一格里空着不代表这一格没有影响面，
// 只代表申报者没说。所以空的那一格必须出现在 Unknown 里——`Unknown: ["hosts"]`
// 读作"hosts 这一格我说不清"，而 `Hosts: nil` 且不在 Unknown 里 = 漏填。
type Touches struct {
	Paths       []string `json:"paths,omitempty"`
	Commands    []string `json:"commands,omitempty"`
	Hosts       []string `json:"hosts,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	// Unknown 列出"显式说不清"的格名（paths/commands/hosts/permissions）。
	Unknown []string `json:"unknown,omitempty"`
	// Grades 给**带值**的影响面格标档（§3.4）：键是格名，值是 fog/fact/proof。
	//
	// 口径：带值的格必须标 `fact` 或 `proof`——把影响面标成 Fog 等于"拿推测
	// 当影响面"，而人正是靠影响面决定放不放行，所以契约在入口拒绝，不留给
	// 读面提示（提示会被忽略，拒绝不会）。空着的格可以标 fog：那一格申报的
	// 本来就是"我说不清"，如实标出来比留白诚实。
	Grades map[string]string `json:"grades,omitempty"`
}

// Proposal 是审批卡片的十字段正文。
//
// 字段语义（卡片上四个问题 ↔ 十字段的对应，§5 H0 判据）：
//   - 要做什么 → Intent（+ Touches：落到具体路径/命令/主机/权限）
//   - 依据什么 → Lineage（哪条输入/哪次读数/哪个决策点）+ EvidenceRefs（证据引用）
//   - 最坏怎样 → BlastRadius（影响面上界）+ Reversibility（能不能退）
//   - 怎么撤   → RollbackPlan
//
// 剩下的三格是决策治理用的：Cost（这次动作的代价/配额）、IdempotencyKey
// （同一件事重复请求要能认出来）、ExpiresAt（过期即不执行，见 §3.3 追认行）。
type Proposal struct {
	// Intent 是"为什么做这件事"（不是"允许执行 X 吗"——那是 Question 的口径）。
	Intent string `json:"intent"`
	// Lineage 是数据血缘：依据哪条输入 / 哪次读数 / 哪个决策点。
	Lineage []string `json:"lineage,omitempty"`
	// Touches 是影响面四格（见 Touches）。
	Touches Touches `json:"touches"`
	// BlastRadius 是最坏情况的影响面上界（人话一句，不是 risk 档位复述）。
	BlastRadius string `json:"blast_radius"`
	// Reversibility 只认 reversible / irreversible / unknown（见常量）。
	Reversibility string `json:"reversibility"`
	// RollbackPlan 是"怎么撤"：撤什么、撤到哪、撤完怎么核。
	RollbackPlan string `json:"rollback_plan"`
	// EvidenceRefs 是证据引用（可复现的读数、命令、diff 定位），不是结论。
	EvidenceRefs []string `json:"evidence_refs,omitempty"`
	// Cost 是这次动作的代价（时间/配额/外部副作用）。
	Cost string `json:"cost"`
	// IdempotencyKey 是这笔决策的幂等口径（同一件事重复问必须同键）。
	IdempotencyKey string `json:"idempotency_key"`
	// ExpiresAt 是 RFC3339 时间或 Unknown：过期后**默认不执行**。
	ExpiresAt string `json:"expires_at"`
}

// ProposalInvalidError 列出提案里"漏填"与"填错"的字段，供调用方逐项回报。
type ProposalInvalidError struct {
	// Missing 是空着（既没填、也没显式 unknown）的项。
	Missing []string
	// Invalid 是填了但不合法（词表外、格式错）的项，形如 `reversibility="sorta"`。
	Invalid []string
}

func (e *ProposalInvalidError) Error() string {
	parts := make([]string, 0, 2)
	if len(e.Missing) > 0 {
		parts = append(parts, fmt.Sprintf("缺 %s（十项必填或显式 %q，不许留空）",
			strings.Join(e.Missing, ", "), Unknown))
	}
	if len(e.Invalid) > 0 {
		parts = append(parts, fmt.Sprintf("不合法 %s", strings.Join(e.Invalid, "; ")))
	}
	if len(parts) == 0 {
		return ErrProposalIncomplete.Error()
	}
	return ErrProposalIncomplete.Error() + "：" + strings.Join(parts, "；")
}

// Is 让 `errors.Is(err, ErrProposalIncomplete)` 成立（调用方不必解指针）。
func (e *ProposalInvalidError) Is(target error) bool {
	return target == ErrProposalIncomplete
}

// Validate 逐项校验十字段；返回 *ProposalInvalidError（包着 ErrProposalIncomplete）。
//
// 校验是**纯函数**：不取当前时间、不读盘、不看宿主状态。过期与否是读面的事
// （`ExpiredAt`），这里只判"填的东西格式对不对"。
func (p Proposal) Validate() error {
	invalid := &ProposalInvalidError{}

	checkText := func(name, value string) {
		if strings.TrimSpace(value) == "" {
			invalid.Missing = append(invalid.Missing, name)
		}
	}
	checkList := func(name string, values []string) {
		if len(values) == 0 {
			invalid.Missing = append(invalid.Missing, name)
			return
		}
		for _, value := range values {
			if strings.TrimSpace(value) == "" {
				invalid.Invalid = append(invalid.Invalid, name+" 里有一项是空白")
				return
			}
		}
	}

	checkText("intent", p.Intent)
	checkList("lineage", p.Lineage)
	p.validateTouches(invalid)
	checkText("blast_radius", p.BlastRadius)
	checkText("reversibility", p.Reversibility)
	checkText("rollback_plan", p.RollbackPlan)
	checkList("evidence_refs", p.EvidenceRefs)
	checkText("cost", p.Cost)
	checkText("idempotency_key", p.IdempotencyKey)
	checkText("expires_at", p.ExpiresAt)

	if value := strings.TrimSpace(p.Reversibility); value != "" {
		switch strings.ToLower(value) {
		case ReversibilityReversible, ReversibilityIrreversible, ReversibilityUnknown:
		default:
			invalid.Invalid = append(invalid.Invalid, fmt.Sprintf("reversibility=%q（只认 %s/%s/%s）",
				p.Reversibility, ReversibilityReversible, ReversibilityIrreversible, ReversibilityUnknown))
		}
	}
	if value := strings.TrimSpace(p.ExpiresAt); value != "" && !strings.EqualFold(value, Unknown) {
		if _, err := time.Parse(time.RFC3339, value); err != nil {
			invalid.Invalid = append(invalid.Invalid, fmt.Sprintf("expires_at=%q（要 RFC3339 或 %q）", p.ExpiresAt, Unknown))
		}
	}

	if len(invalid.Missing) == 0 && len(invalid.Invalid) == 0 {
		return nil
	}
	return invalid
}

func (p Proposal) validateTouches(invalid *ProposalInvalidError) {
	unknown := make(map[string]bool, len(p.Touches.Unknown))
	for _, name := range p.Touches.Unknown {
		cleaned := strings.ToLower(strings.TrimSpace(name))
		if !isTouchCategory(cleaned) {
			invalid.Invalid = append(invalid.Invalid, fmt.Sprintf("touches.unknown 里 %q 不是四格之一（%s）",
				name, strings.Join(touchCategories, "/")))
			continue
		}
		unknown[cleaned] = true
	}
	grades := make(map[string]string, len(p.Touches.Grades))
	for name, grade := range p.Touches.Grades {
		cleaned := strings.ToLower(strings.TrimSpace(name))
		if !isTouchCategory(cleaned) {
			invalid.Invalid = append(invalid.Invalid, fmt.Sprintf("touches.grades 里 %q 不是四格之一（%s）",
				name, strings.Join(touchCategories, "/")))
			continue
		}
		level := strings.ToLower(strings.TrimSpace(grade))
		if !isGrade(level) {
			invalid.Invalid = append(invalid.Invalid, fmt.Sprintf("touches.grades.%s=%q（只认 %s/%s/%s）",
				cleaned, grade, GradeFog, GradeFact, GradeProof))
			continue
		}
		grades[cleaned] = level
	}
	for _, category := range touchCategories {
		values := p.Touches.category(category)
		if len(values) == 0 {
			// 空着可以，但必须显式申报"这一格说不清"。
			if !unknown[category] {
				invalid.Missing = append(invalid.Missing, "touches."+category)
			}
			continue
		}
		for _, value := range values {
			if strings.TrimSpace(value) == "" {
				invalid.Invalid = append(invalid.Invalid, "touches."+category+" 里有一项是空白")
				break
			}
		}
		// 带值的格是**论断**，论断必须标档（§3.4 每条都要标档）。
		level, graded := grades[category]
		if !graded {
			invalid.Missing = append(invalid.Missing, "touches."+category+".grade")
			continue
		}
		// 影响面不能是 Fog（§3.4 明文）：人靠这一格决定放不放行。
		if level == GradeFog {
			invalid.Invalid = append(invalid.Invalid, fmt.Sprintf(
				"touches.%s 标成了 %s（§3.4：影响面必须是 %s 或 %s，不能是推测）",
				category, GradeFog, GradeFact, GradeProof))
		}
	}
}

func isGrade(name string) bool {
	switch name {
	case GradeFog, GradeFact, GradeProof:
		return true
	default:
		return false
	}
}

func (t Touches) category(name string) []string {
	switch name {
	case TouchPaths:
		return t.Paths
	case TouchCommands:
		return t.Commands
	case TouchHosts:
		return t.Hosts
	case TouchPermissions:
		return t.Permissions
	default:
		return nil
	}
}

func isTouchCategory(name string) bool {
	for _, category := range touchCategories {
		if category == name {
			return true
		}
	}
	return false
}

// Complete 报告十字段是否齐备（`Validate() == nil`）。
//
// 读面用它区分"这张卡信息齐，可以拍板"与"这张卡缺格，必须显示缺了什么"。
func (p Proposal) Complete() bool {
	return p.Validate() == nil
}

// UnknownFields 列出被显式申报为 unknown 的项（卡片上要如实标出来）。
//
// 与 `ProposalInvalidError.Missing` 的区别：那是"漏填"（缺陷），这是"申报者
// 承认说不清"（事实）。读面要把后者显示成 unknown，而不是显成空白。
func (p Proposal) UnknownFields() []string {
	out := make([]string, 0, 4)
	note := func(name, value string) {
		if strings.EqualFold(strings.TrimSpace(value), Unknown) {
			out = append(out, name)
		}
	}
	note("intent", p.Intent)
	note("blast_radius", p.BlastRadius)
	note("reversibility", p.Reversibility)
	note("rollback_plan", p.RollbackPlan)
	note("cost", p.Cost)
	note("idempotency_key", p.IdempotencyKey)
	note("expires_at", p.ExpiresAt)
	for _, name := range []string{"lineage", "evidence_refs"} {
		values := p.Lineage
		if name == "evidence_refs" {
			values = p.EvidenceRefs
		}
		if len(values) == 1 && strings.EqualFold(strings.TrimSpace(values[0]), Unknown) {
			out = append(out, name)
		}
	}
	for _, category := range touchCategories {
		if len(p.Touches.category(category)) == 0 {
			out = append(out, "touches."+category)
		}
	}
	return out
}

// ExpiredAt 报告提案在给定时刻是否已过期（过期 = 默认不执行，§3.3 追认行）。
//
// 口径：`expires_at` 为 unknown 或无法解析 → 不算过期（不能拿解析失败当
// "默认不执行"的借口，那是静默改判定）；只有一个**解析成功且早于 at** 的
// 时间才算过期。
func (p Proposal) ExpiredAt(at time.Time) bool {
	value := strings.TrimSpace(p.ExpiresAt)
	if value == "" || strings.EqualFold(value, Unknown) {
		return false
	}
	deadline, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return false
	}
	return deadline.Before(at)
}
