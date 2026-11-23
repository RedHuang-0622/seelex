package sessiondapp

import (
	"encoding/json"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// 本文件是"待决项上线"的**唯一投影点**（wi-p4-store-reads 的一条约束：
// `InteractionView` 必须与审批 broker 的真实待决项一致，包括 options/risk，
// 不得另存一份）。
//
// 为什么必须只有一处：待决项在进程内有**两个**可读面——broker 的
// `Pending()/PendingBySession()`（谁在等、有哪些选项）与 Snapshot 的单格
// `Interaction`（界面显示的那一张卡）。如果宿主上报线上视图时自己攒一个结构
// （"question 用 preview 顶、options 写死允许/拒绝"），那张卡就会与 broker 手里
// 真正在等的东西漂开：人点了"同意"，宿主拿 option_id 去 broker 里找不到 → 静默不执行。
// 所以投影只做一次，事实源是 broker 的 `model.Interaction`（`contract/protocol`）。

// ApprovalInteractionView 把审批 broker 的真实待决项投影成线上视图
// （`contract/hub.InteractionView`）。
//
// 逐字段口径：
//   - `ID` = 待决项 ID（= `host.approval.open` 的 `decision_id` = `host.resolve` 的
//     `decision_id`，三处必须是同一字面量）；
//   - `Options` 保序（顺序就是界面上 1/2/3 的顺序），只带 ID/Label —— `Description`/
//     `Style` 是进程内渲染细节，不上线（判据：不造第二份真相）；
//   - `Risk` 原样 `low|medium|high`（线上不重新判定风险等级）；
//   - `TimeoutMS` = 超时后**默认不执行**的剩余毫秒；broker 的 `Timeout<=0` = 无超时。
//   - `Proposal` 是 HITL 十字段（intent/lineage/touches/blast_radius/reversibility/
//     rollback_plan/evidence_refs/cost/idempotency_key/expires_at）的**原样 JSON**：
//     事实源是 `model.Proposal`（`contract/protocol/proposal.go`），这里只 `json.Marshal`
//     一次就交出去，不挑字段、不改字段名、不补默认值。板子因此不需要认识十字段，
//     也照样不会造第二份真相。
//
// 十字段已于 `wi-p5-proposal` 扩进审批面，并按 `contract/hub/version.go` 的版本史
// 同步升了 ProtoVersion（旧板子读不懂 `proposal` 只会静默丢投影 → 卡片看起来"能拍板"
// 却没有证据，这正是 §3.1 I2 要禁止的半懂状态，所以必须显式拒绝而不是降级）。
func ApprovalInteractionView(interaction model.Interaction) contracthub.InteractionView {
	view := contracthub.InteractionView{
		ID:       interaction.ID,
		Question: interaction.Question,
		Risk:     interaction.Risk,
		ToolName: interaction.ToolName,
		Preview:  interaction.Preview,
	}
	if interaction.Timeout > 0 {
		view.TimeoutMS = interaction.Timeout.Milliseconds()
	}
	if len(interaction.Options) > 0 {
		options := make([]contracthub.InteractionOption, 0, len(interaction.Options))
		for _, option := range interaction.Options {
			options = append(options, contracthub.InteractionOption{ID: option.ID, Label: option.Label})
		}
		view.Options = options
	}
	// 提案透传：marshal 失败也不补一份空的十字段（空十字段 = 假证据），
	// 只让 `proposal` 缺席，读面如实显示"提案没带上来"。
	if interaction.Proposal != nil {
		if payload, err := json.Marshal(interaction.Proposal); err == nil {
			view.Proposal = payload
		}
	}
	// 执行面透传（2026-11-20 沙箱改造 M5）：与 Proposal 同款纪律——marshal 一次
	// 原样交出去，失败就让 execution 缺席，不补空摘要。
	if interaction.Execution != nil {
		if payload, err := json.Marshal(interaction.Execution); err == nil {
			view.Execution = payload
		}
	}
	return view
}
