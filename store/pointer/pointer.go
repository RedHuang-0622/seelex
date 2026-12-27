// Package pointer 是会话指针核（store 内部机制包）：指针记录、封闭的状态与操作
// 词表、结构性拒绝码与唯一管辖权判定链。
//
// 本包不认存储布局，也不认任何调用方领域：按 Dot 归属落盘的账本在 store/dot，
// 会话拓扑表在会话域。想判定「谁管辖哪条会话」，只许调用这里的一份。
package pointer

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// pointer.go —— 指针核：Pointer 记录、封闭词表、规整（Normalize/Fold）与
// 唯一管辖权判定链（docs/arch/dots-storage-jurisdiction.md §1.3 / §2.4；
// docs/2026-12-12-child-session-management/plan.md §4.4 B2-1 由 store/dot 下沉）。
//
// Pointer 不塞进任何持有方结构体：持有方管身份与渠道绑定，Pointer 管"谁拥有或
// 被分享了哪条会话"。两者独立聚合、独立演进。

// PointerState 封闭词表（§2.4）。
const (
	PointerStateActive      = "active"
	PointerStateEnd         = "end"
	PointerStateOrphan      = "orphan"
	PointerStateSessionGone = "session_gone"
)

// GrantOp 是分享给 guest Dot 的权限词表（封闭：只允许 continue / end，
// 结构性禁止 delete——不是默认值，而是词表校验直接拒绝）。
const (
	GrantContinue = "continue"
	GrantEnd      = "end"
)

// PointerOp 是管辖权判定链的操作词表（§1.3）。
const (
	PointerOpStart    = "start"
	PointerOpContinue = "continue"
	PointerOpEnd      = "end"
	PointerOpDelete   = "delete"
	PointerOpShare    = "share"
	PointerOpRevoke   = "revoke"
)

// 管辖权结构性拒绝码（唯一真相：不产生审批卡、不挂起，直接拒绝）。
const (
	RefusalNotInJurisdiction = "not_in_jurisdiction"
	RefusalGuestCannotDelete = "guest_cannot_delete"
	RefusalPointerNotActive  = "pointer_not_active"
)

// JurisdictionError 是管辖权拒绝的强类型错误（调用方按 Code 翻译到协议帧）。
type JurisdictionError struct {
	Code    string
	Message string
}

func (e *JurisdictionError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// JurisdictionCode 返回结构性拒绝码（结构满足 apphub.DotJurisdictionRefusal）。
func (e *JurisdictionError) JurisdictionCode() string {
	if e == nil {
		return ""
	}
	return e.Code
}

// JurisdictionCodeOf 从错误链中提取管辖权拒绝码；不是管辖权拒绝则返回空串。
func JurisdictionCodeOf(err error) string {
	var je *JurisdictionError
	if errors.As(err, &je) && je != nil {
		return je.Code
	}
	return ""
}

// Pointer 描述一条任务会话与 Dot 之间的管辖关系（append-only 账本的一行）。
type Pointer struct {
	ID          string              `json:"id"`
	SessionID   string              `json:"session_id"`
	WorkspaceID string              `json:"workspace_id,omitempty"`
	Owner       string              `json:"owner"`
	Grants      map[string][]string `json:"grants,omitempty"`
	State       string              `json:"state"`
	CreatedAt   time.Time           `json:"created_at,omitempty"`
	UpdatedAt   time.Time           `json:"updated_at,omitempty"`
}

// NewPointerID 生成一条指针 ID（写侧盖章）。
func NewPointerID() string {
	return "ptr-" + storeroot.RandomID()
}

// IsKnownPointerState 判断状态是否在封闭词表内。
func IsKnownPointerState(state string) bool {
	switch state {
	case PointerStateActive, PointerStateEnd, PointerStateOrphan, PointerStateSessionGone:
		return true
	default:
		return false
	}
}

// IsKnownGrantOp 判断授权动作是否在封闭词表内（仅 continue / end，绝不含 delete）。
func IsKnownGrantOp(op string) bool {
	return op == GrantContinue || op == GrantEnd
}

// HasGrant 检查 guestDotID 是否被授予指定 op（仅认封闭词表内动作）。
func (p Pointer) HasGrant(guestDotID, op string) bool {
	if !IsKnownGrantOp(op) {
		return false
	}
	ops, ok := p.Grants[strings.TrimSpace(guestDotID)]
	if !ok {
		return false
	}
	for _, granted := range ops {
		if granted == op {
			return true
		}
	}
	return false
}

// Clone 深拷贝 Pointer（避免调用方修改 Grants map 污染内部状态）。
func (p Pointer) Clone() Pointer {
	out := p
	if len(p.Grants) > 0 {
		out.Grants = make(map[string][]string, len(p.Grants))
		for guest, ops := range p.Grants {
			copied := make([]string, len(ops))
			copy(copied, ops)
			out.Grants[guest] = copied
		}
	} else {
		out.Grants = nil
	}
	return out
}

// NormalizeGrantOps 校验并归一单个 guest 的授权列表（封闭词表，显式拒绝 delete）。
func NormalizeGrantOps(ops []string) ([]string, error) {
	if len(ops) == 0 {
		return nil, fmt.Errorf("store/dot: grant ops 不能为空（只允许 %s / %s）", GrantContinue, GrantEnd)
	}
	seen := make(map[string]struct{}, len(ops))
	normalized := make([]string, 0, len(ops))
	for _, raw := range ops {
		op := strings.TrimSpace(raw)
		if op == PointerOpDelete {
			return nil, fmt.Errorf("store/dot: grants 结构性禁止 %q（客场地不能删会话，只允许 %s / %s）",
				PointerOpDelete, GrantContinue, GrantEnd)
		}
		if !IsKnownGrantOp(op) {
			return nil, fmt.Errorf("store/dot: 未知 grant op %q（只允许 %s / %s）",
				op, GrantContinue, GrantEnd)
		}
		if _, dup := seen[op]; dup {
			continue
		}
		seen[op] = struct{}{}
		normalized = append(normalized, op)
	}
	sort.Strings(normalized)
	return normalized, nil
}

// NormalizeGrants 校验并规整整张授权表。
func NormalizeGrants(owner string, raw map[string][]string) (map[string][]string, error) {
	if len(raw) == 0 {
		return map[string][]string{}, nil
	}
	owner = strings.TrimSpace(owner)
	out := make(map[string][]string, len(raw))
	for rawGuest, ops := range raw {
		guest := strings.TrimSpace(rawGuest)
		if guest == "" {
			return nil, errors.New("store/dot: grant guest dot_id 不能为空")
		}
		if guest == owner {
			return nil, fmt.Errorf("store/dot: owner %q 无需出现在 grants 中", owner)
		}
		normalizedOps, err := NormalizeGrantOps(ops)
		if err != nil {
			return nil, err
		}
		out[guest] = normalizedOps
	}
	return out, nil
}

// NormalizePointer 校验并规整单条指针记录。
func NormalizePointer(p Pointer) (Pointer, error) {
	p.ID = strings.TrimSpace(p.ID)
	p.SessionID = strings.TrimSpace(p.SessionID)
	p.WorkspaceID = strings.TrimSpace(p.WorkspaceID)
	p.Owner = strings.TrimSpace(p.Owner)
	p.State = strings.TrimSpace(p.State)
	if p.ID == "" {
		return Pointer{}, errors.New("store/dot: pointer id 不能为空")
	}
	if p.SessionID == "" {
		return Pointer{}, fmt.Errorf("store/dot: pointer %q 缺少 session_id", p.ID)
	}
	if p.Owner == "" {
		return Pointer{}, fmt.Errorf("store/dot: pointer %q 缺少 owner", p.ID)
	}
	if !IsKnownPointerState(p.State) {
		return Pointer{}, fmt.Errorf("store/dot: pointer %q 未知状态 %q", p.ID, p.State)
	}
	grants, err := NormalizeGrants(p.Owner, p.Grants)
	if err != nil {
		return Pointer{}, err
	}
	p.Grants = grants
	return p, nil
}

// FoldPointers 将追加式账本行按顺序折叠为 ptr_id → 最新 Pointer 映射。
func FoldPointers(rows []Pointer) (map[string]Pointer, error) {
	folded := make(map[string]Pointer, len(rows))
	for _, row := range rows {
		norm, err := NormalizePointer(row)
		if err != nil {
			return nil, err
		}
		if prev, ok := folded[norm.ID]; ok && norm.CreatedAt.IsZero() {
			norm.CreatedAt = prev.CreatedAt
		}
		folded[norm.ID] = norm
	}
	return folded, nil
}

// AuthorizePointerOp 是全仓**唯一**的 Dot 会话管辖权判定链（§1.3）。
//
// 任何越权都直接返回 *JurisdictionError（结构性拒绝，绝不转审批卡）。
func AuthorizePointerOp(callerDotID string, ptr *Pointer, op string) error {
	caller := strings.TrimSpace(callerDotID)
	if ptr == nil || caller == "" {
		return &JurisdictionError{
			Code:    RefusalNotInJurisdiction,
			Message: "会话不在该 Dot 管辖范围内（无指针或调用方缺失）",
		}
	}
	switch op {
	case PointerOpDelete:
		if ptr.Owner != caller {
			return &JurisdictionError{
				Code:    RefusalGuestCannotDelete,
				Message: fmt.Sprintf("dot %q 不是会话 %q 的 owner（客场地不能删除会话）", caller, ptr.SessionID),
			}
		}
		if ptr.State == PointerStateOrphan || ptr.State == PointerStateSessionGone {
			return &JurisdictionError{
				Code:    RefusalPointerNotActive,
				Message: fmt.Sprintf("指针 %q 当前状态为 %s，不可删除", ptr.ID, ptr.State),
			}
		}
		if ptr.State != PointerStateActive && ptr.State != PointerStateEnd {
			return &JurisdictionError{
				Code:    RefusalPointerNotActive,
				Message: fmt.Sprintf("指针 %q 当前状态为 %s，不可删除", ptr.ID, ptr.State),
			}
		}
		return nil

	case PointerOpStart, PointerOpContinue, PointerOpEnd:
		if ptr.State == PointerStateOrphan || ptr.State == PointerStateSessionGone {
			return &JurisdictionError{
				Code:    RefusalPointerNotActive,
				Message: fmt.Sprintf("指针 %q 当前状态为 %s（只读/墓碑）", ptr.ID, ptr.State),
			}
		}
		if ptr.State != PointerStateActive && op != PointerOpEnd {
			return &JurisdictionError{
				Code:    RefusalPointerNotActive,
				Message: fmt.Sprintf("指针 %q 当前状态为 %s，不能执行 %s", ptr.ID, ptr.State, op),
			}
		}
		if ptr.Owner == caller {
			return nil
		}
		if ptr.HasGrant(caller, op) {
			return nil
		}
		return &JurisdictionError{
			Code:    RefusalNotInJurisdiction,
			Message: fmt.Sprintf("dot %q 对会话 %q 没有 %s 权限", caller, ptr.SessionID, op),
		}

	case PointerOpShare, PointerOpRevoke:
		if ptr.Owner != caller {
			return &JurisdictionError{
				Code:    RefusalNotInJurisdiction,
				Message: fmt.Sprintf("dot %q 不是会话 %q 的 owner，不能执行 %s", caller, ptr.SessionID, op),
			}
		}
		if ptr.State != PointerStateActive {
			return &JurisdictionError{
				Code:    RefusalPointerNotActive,
				Message: fmt.Sprintf("指针 %q 当前状态为 %s，不能执行 %s", ptr.ID, ptr.State, op),
			}
		}
		return nil

	default:
		return &JurisdictionError{
			Code:    RefusalNotInJurisdiction,
			Message: fmt.Sprintf("未知管辖权操作 %q", op),
		}
	}
}
