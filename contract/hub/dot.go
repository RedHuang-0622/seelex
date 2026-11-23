package hub

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// dot.go —— Dot 管理面（v26，`dot.list` / `dot.edit`）的线上形状。
//
// 设计事实源：docs/2026-11-20-seelex-dot-im/plan.md（C-2 / N4 / N5）。Dot 聚合的
// 持久化 owner 是 store/dot（数据根级注册表），板只通过注入的窄端口（hub server
// opts.Dots）读写；驱动（GUI 管理面板 / im 驱动路由）消费本文件的形状。
//
// 为什么是两个方法而不是 CRUD 五个：schedule.list/edit 的先例——按 op 分派的
// 单写面让方法表只加两行，词表变化全部收敛在 op 上（未知 op 显式拒绝）。

// DotEditOp 是 dot.edit 的操作词表（封闭；未知 op 显式拒绝）。
// 方法名常量（MethodDotList / MethodDotEdit）在 methods.go——方法表唯一事实源。
//
//   - create/delete：身份生命周期；
//   - bind/unbind：渠道换绑（显式命令，防串线——plan §1 不变式）；
//   - start/stop：master 会话生命周期（start = 生成 master 会话 + 绑定 + 唤醒；
//     stop = 收会话 + 解绑；幂等）。
const (
	DotOpCreate = "create"
	DotOpDelete = "delete"
	DotOpBind   = "bind"
	DotOpUnbind = "unbind"
	DotOpStart  = "start"
	DotOpStop   = "stop"
)

// DotListParams 是 dot.list 的参数。ProjectID 空 = 数据根全部 Dot。
type DotListParams struct {
	ProjectID string `json:"project_id,omitempty"`
}

// Validate 校验参数形状（ProjectID 可空）。
func (p DotListParams) Validate() error {
	return nil
}

// DotListResult 是 dot.list 的回执：投影行 + 数量（空表不是错误）。
type DotListResult struct {
	Dots []dto.DotView `json:"dots"`
	// PinnedLimit 是本板的 master 上限读数（N4：超限拒绝创建并告知；只作展示，
	// 判据在板侧 dot.edit create）。
	PinnedLimit int `json:"pinned_limit"`
}

// DotEditParams 是 dot.edit 的参数。
//
//   - create：Spec 必填（名字 + 身份包）；板生成 DotID；ProjectID 是 Dot 绑定的项目。
//   - delete：ID 必填；master 会话仍活跃时显式拒绝（先 stop 再删，防静默丢会话）。
//   - bind：ID + Channel 必填（换绑走显式命令，防串线——plan §1 不变式）。
//   - unbind：ID 必填（渠道解绑；master 会话与 Dot 身份保留）。
//   - start：ID 必填；板生成 master 会话 ID → 绑定 → 唤醒（launcher 按 master
//     会话反查身份包，所以**先绑后醒**）。
//   - stop：ID 必填；收 master 会话（既有 evict 语义）→ 解绑。
type DotEditParams struct {
	Op        string          `json:"op"`
	ID        string          `json:"id,omitempty"`
	ProjectID string          `json:"project_id,omitempty"`
	Spec      *dto.DotSpec    `json:"spec,omitempty"`
	Channel   *dto.DotChannel `json:"channel,omitempty"`
}

// Validate 校验逐 op 的必填格。
func (p DotEditParams) Validate() error {
	switch p.Op {
	case DotOpCreate:
		if p.Spec == nil {
			return fmt.Errorf("hub: dot.edit create 需要 spec")
		}
		return nil
	case DotOpDelete, DotOpUnbind, DotOpStart, DotOpStop:
		if strings.TrimSpace(p.ID) == "" {
			return fmt.Errorf("hub: dot.edit %s 需要 id", p.Op)
		}
		return nil
	case DotOpBind:
		if strings.TrimSpace(p.ID) == "" {
			return fmt.Errorf("hub: dot.edit bind 需要 id")
		}
		if p.Channel == nil {
			return fmt.Errorf("hub: dot.edit bind 需要 channel")
		}
		return p.Channel.Validate()
	default:
		return fmt.Errorf("hub: 未知 dot.edit op %q（词表：create/delete/bind/unbind/start/stop）", p.Op)
	}
}

// DotEditResult 是 dot.edit 的回执：操作后的那一行投影。
type DotEditResult struct {
	Dot dto.DotView `json:"dot"`
}

// Dot 管辖权结构性拒绝码（v29，与 store/dot 同词表；越权直接拒绝，零审批卡）。
const (
	DotRefusalNotInJurisdiction = "not_in_jurisdiction"
	DotRefusalGuestCannotDelete = "guest_cannot_delete"
	DotRefusalPointerNotActive  = "pointer_not_active"
)

// DotSessionListParams 是 dot.session.list 的参数（v29）。
type DotSessionListParams struct {
	DotID string `json:"dot_id"`
}

func (p DotSessionListParams) Validate() error {
	if strings.TrimSpace(p.DotID) == "" {
		return fmt.Errorf("hub: dot.session.list 需要 dot_id")
	}
	return nil
}

// DotSessionListResult 是 dot.session.list 的回执（v29）。
type DotSessionListResult struct {
	Pointers []dto.DotPointerView `json:"pointers"`
}

// DotSessionOpParams 是 dot.session.continue / end / delete 的公共参数（v29）。
type DotSessionOpParams struct {
	DotID     string `json:"dot_id"`
	SessionID string `json:"session_id"`
}

func (p DotSessionOpParams) Validate(method string) error {
	if strings.TrimSpace(p.DotID) == "" {
		return fmt.Errorf("hub: %s 需要 dot_id", method)
	}
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: %s 需要 session_id", method)
	}
	return nil
}

// DotSessionOpResult 是 dot.session.continue / end / delete 的回执（v29）。
type DotSessionOpResult struct {
	Pointer dto.DotPointerView `json:"pointer"`
	Deleted bool               `json:"deleted,omitempty"`
}

// DotShareParams 是 dot.share 的参数（v29）。
type DotShareParams struct {
	DotID      string   `json:"dot_id"`
	SessionID  string   `json:"session_id"`
	GuestDotID string   `json:"guest_dot_id"`
	Grants     []string `json:"grants"`
}

func (p DotShareParams) Validate() error {
	if strings.TrimSpace(p.DotID) == "" {
		return fmt.Errorf("hub: dot.share 需要 dot_id")
	}
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: dot.share 需要 session_id")
	}
	if strings.TrimSpace(p.GuestDotID) == "" {
		return fmt.Errorf("hub: dot.share 需要 guest_dot_id")
	}
	if len(p.Grants) == 0 {
		return fmt.Errorf("hub: dot.share 需要 grants（continue / end）")
	}
	return nil
}

// DotShareResult 是 dot.share / dot.revoke 的回执（v29）。
type DotShareResult struct {
	Pointer dto.DotPointerView `json:"pointer"`
}

// DotRevokeParams 是 dot.revoke 的参数（v29）。
type DotRevokeParams struct {
	DotID      string `json:"dot_id"`
	SessionID  string `json:"session_id"`
	GuestDotID string `json:"guest_dot_id"`
}

func (p DotRevokeParams) Validate() error {
	if strings.TrimSpace(p.DotID) == "" {
		return fmt.Errorf("hub: dot.revoke 需要 dot_id")
	}
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: dot.revoke 需要 session_id")
	}
	if strings.TrimSpace(p.GuestDotID) == "" {
		return fmt.Errorf("hub: dot.revoke 需要 guest_dot_id")
	}
	return nil
}
