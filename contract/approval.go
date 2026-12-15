package contract

// 本文件是异步审批的**端口形状**：ApprovalBroker 端口的入参与返回形状、
// 以及它的两个哨兵错误。
//
// 为什么形状放这里而不是实现包：`contract` 是依赖倒置的边界，实现体
// （`backend/limit/approval.ApprovalBroker`）与消费方（`application/assembly`、
// `wiring/adapters`、前端）都只认这里的定义——实现包换落点/换实现时，
// 端口与形状不动。这也是把 `application/approval` 搬进 limit 板块时
// 必须先把形状留在底座的原因：契约层不得反过来依赖 backend 包。

import (
	"errors"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

var (
	// ErrInteractionNotFound 表示按 ID 找不到待批交互（可能已超时/已关闭）。
	ErrInteractionNotFound = errors.New("interaction not found")
	// ErrInteractionResolved 表示该待批交互已被解析过（幂等拒绝，不重复回执）。
	ErrInteractionResolved = errors.New("interaction already resolved")
)

// ApprovalRequest 是一次待批请求的正文（谁、哪个会话、问什么、有什么选项）。
type ApprovalRequest struct {
	ID string
	// SessionID 是审批的会话级归属（波 4：awaiting_approval/待批列表按
	// sid 分格；空 = 进程级/无会话路径——权限门与旧测试夹具的 legacy 面）。
	SessionID string
	Question  string
	Options   []model.InteractionOption
	Risk      string
	ToolName  string
	Preview   string
	// DiffPaths 是这张卡可以**直接看 diff** 的候选路径（工作区相对，来自待批调用
	// 参数里能识别出的文件路径；上限 dto.DiffMaxTargets，空 = 这次调用不指向具体
	// 文件）。它只是路径，**不含补丁**：正文由 GUI 按路径走只读 diff 通道
	// （Bridge.WorkspaceDiff）按需拉取，可见性边界与预算在那条通道统一裁决
	// （HITL 证据面 H1：「审批卡上的改动可以直接看到 diff，不需要先同意再去看文件」）。
	DiffPaths         []string
	Timeout           time.Duration
	PermissionRequest bool
	// AlwaysAsk 是工具声明的结构性「每次都必须问一次」标记（来源：
	// backend/limit/policy decls.go 的 Decl.AlwaysAsk，由权限门桥接器填充）。
	// 它覆盖 full 权限档的自动放行：full 只放行 !AlwaysAsk 的权限请求，
	// AlwaysAsk 必须照常开卡等用户决议——即使 Judge 在 ApprovalNever 下
	// 也会返回 ask（见 docs/arch/permission-model-v2.md）。
	AlwaysAsk bool
	// Execution 是本次调用的**计划执行面**摘要（2026-11-20 沙箱改造 M5）：
	// 进程类工具经沙箱网关执行，卡片显示"批准的是命令 + 沙箱组合"。
	// nil = 非进程类调用（或老调用方没带），读面不渲染执行面行。
	Execution *dto.ExecutionSummary
	// Proposal 是 HITL 十字段提案（见 contract/protocol/proposal.go 与
	// docs/arch/hitl-control-plane.md §3.2）。nil = 这笔请求来自老调用方
	// （TUI 夹具/进程内旧面），读面必须显式显示"提案缺失"，不许自己编一张卡；
	// 新路径（权限门）由 boot.BuildPermissionProposal 填满并通过 Validate。
	Proposal *Proposal
}

// ErrProposalMissing 是"这张卡没带提案"的显式拒绝（HITL §3.1 I2：无证据不请求）。
//
// 为什么是拒绝而不是补默认值：缺格的卡片正是"橡皮章审批"的入口——人看不到
// 影响面与可逆性，只能凭语气点头。契约在入口处拒绝，比让读面渲染一张裸卡更难绕过。
var ErrProposalMissing = errors.New("contract: 审批请求缺少十字段提案（intent/lineage/touches/blast_radius/reversibility/rollback_plan/evidence_refs/cost/idempotency_key/expires_at 必填或显式 unknown）")

// Validate 校验"这张审批卡能不能开"：提案必须存在，且十字段齐备或显式 unknown。
//
// 返回 *model.ProposalInvalidError 时可用 errors.Is(err, model.ErrProposalIncomplete)
// 判定，并逐项读出 Missing / Invalid 回报给人。
func (r ApprovalRequest) Validate() error {
	if r.Proposal == nil {
		return ErrProposalMissing
	}
	return r.Proposal.Validate()
}

// Proposal / Touches 的导出别名：形状事实源在 contract/protocol（`proposal.go`），
// 本包只做再导出，不复制第二份定义（判据：一处定义、两处可见）。
type (
	Proposal = model.Proposal
	Touches  = model.Touches
)

// ApprovalDecision 是用户对一次待批请求的决议（选项 ID）。
type ApprovalDecision struct {
	OptionID string `json:"option_id"`
}

// PendingApproval 是 broker 待批集合的会话归属视图（快照/目录待批列表用）。
type PendingApproval struct {
	SessionID   string
	Interaction model.Interaction
}
