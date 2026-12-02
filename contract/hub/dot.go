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
//   - update：编辑身份包（v30 D10：自定义提示词 / 多项目路由说明，Spec 必填）；
//   - bind/unbind：渠道换绑（显式命令，防串线——plan §1 不变式）；
//   - start/stop：master 会话生命周期（start = 生成 master 会话 + 绑定 + 唤醒；
//     stop = 收会话 + 解绑；幂等）。
const (
	DotOpCreate = "create"
	DotOpUpdate = "update"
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
	// InstalledPlugins 是本板可见的已安装身份包名称列表，供前端在尚无活跃会话快照时
	// 直接填充新建 Dot / 运维资料卡的身份包下拉框，避免手打拼写错误。
	InstalledPlugins []string `json:"installed_plugins,omitempty"`
	// Workspaces 是本板数据根下已登记的工作区目录（供 Dot 运维卡直接选择/批量关联工作区，免手输 ID）。
	Workspaces []dto.WorkspaceCreateResult `json:"workspaces,omitempty"`
}

// DotEditParams 是 dot.edit 的参数。
//
//   - create：Spec 必填（名字 + 身份包）；板生成 DotID；ProjectID 是 Dot 绑定的项目。
//   - update：ID + Spec 必填（v30 D10：自定义提示词 / 多项目路由说明的编辑格；
//     编辑不动 DotID 与渠道绑定——那些走各自的显式命令）。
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
	case DotOpCreate, DotOpUpdate:
		if p.Spec == nil {
			return fmt.Errorf("hub: dot.edit %s 需要 spec", p.Op)
		}
		if p.Op == DotOpUpdate && strings.TrimSpace(p.ID) == "" {
			return fmt.Errorf("hub: dot.edit update 需要 id")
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
		return fmt.Errorf("hub: 未知 dot.edit op %q（词表：create/update/delete/bind/unbind/start/stop）", p.Op)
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

// ── v30：会话中心聊天面（docs/arch/dots-v2-session-centric-im.md §1.6）────────
//
// M0 只落契约形状；handler 随 M1（存储）/ M2（群聊仲裁与传唤）进入
// hello.implemented。管辖权结构性拒绝码沿用 DotRefusal* 词表（not_in_jurisdiction /
// guest_cannot_delete / pointer_not_active）并新增 must_ask（跨 Dot 任务直读，
// M3 接线时进入消费面）。

// DotChatRefusalCannotReadOtherDotTasks 是"任务看板知人必问"的拒绝码（裁决 8）。
const DotChatRefusalCannotReadOtherDotTasks = "cannot_read_other_dot_tasks"

// DotChatRefusalMissingHumanConsentAnchor 是"提权续跑必须携带真实人类确认锚点"
// 的拒绝码（裁决 14；锚点不存在或不是人类消息都归此码——校验合一，不给模型
// 第二套自批话术）。
const DotChatRefusalMissingHumanConsentAnchor = "missing_human_consent_anchor"

// DotDispatchListParams 是 dot.dispatch.list 的参数（v30 裁决 8）：
// 某 Dot 的任务 KV 看板（K=指令消息 → V=复数 Worker）。
type DotDispatchListParams struct {
	// DotID 是看板归属 Dot（同 Dot 跨窗口共享直读）。
	DotID string `json:"dot_id"`
	// TargetDotID 是想查的目标 Dot（空 = 查自己）；非空且 ≠ DotID 时结构性拒绝
	// cannot_read_other_dot_tasks 并引导 @ 或 dot_summon 询问。
	TargetDotID string `json:"target_dot_id,omitempty"`
	// MarkRead 为 true 时把 unread 条目流转 read（管家消费汇报 / 用户点阅）。
	MarkRead bool `json:"mark_read,omitempty"`
}

func (p DotDispatchListParams) Validate() error {
	if strings.TrimSpace(p.DotID) == "" {
		return fmt.Errorf("hub: dot.dispatch.list 需要 dot_id")
	}
	return nil
}

// DotDispatchListResult 是 dot.dispatch.list 的回执。
type DotDispatchListResult struct {
	Records []dto.TaskDispatchKVView `json:"records"`
}

// PromptOptimizeParams 是 prompt.optimize 的参数（v30 D11/M4）。
//
// SessionID 是承载优化调用的活宿主会话（引擎 QuickChat 在宿主侧）：板只做
// host.invoke 隧道翻译，优化判据在 application/promptopt（宿主进程执行）。
type PromptOptimizeParams struct {
	dto.PromptOptimizeRequest
	SessionID string `json:"session_id"`
}

func (p PromptOptimizeParams) Validate() error {
	if err := p.PromptOptimizeRequest.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: prompt.optimize 需要 session_id（承载 QuickChat 的活宿主）")
	}
	return nil
}

// PromptOptimizeResult 是 prompt.optimize 的回执。
type PromptOptimizeResult struct {
	Original  string `json:"original"`
	Optimized string `json:"optimized"`
	Rationale string `json:"rationale,omitempty"`
}
