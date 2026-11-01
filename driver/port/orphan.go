package port

import (
	"context"
	"time"
)

// 本文件是**孤儿审批处置**（`orphan.list` / `orphan.dispose`，契约 v4）的驱动端口。
//
// 为什么这属于驱动侧而不是板子内部：孤儿审批要**人**来处置，而人的眼睛在驱动上
// （GUI / TUI）。板子只提供事实与判定依据，驱动负责把它画成"看得见、点得动"的两
// 个按钮；驱动不许自己判断"这张卡是不是没人管了"——那是板子拿盘面事实与活宿主表
// 算出来的，第二份判定必然漂开。
//
// 本包只 import 标准库（判据在 `test/driver_imports_test.go`）：这里的类型是投影，
// 不是 `contract/hub` 的别名。

// OrphanBasis 是孤儿判定依据——驱动必须把它显示出来，人才能核对"凭什么作废它"。
type OrphanBasis struct {
	// OnDiskUnclosed：盘上有 approval.opened，之后没有 closed / voided。
	OnDiskUnclosed bool
	// OpenerHostDown：开卡那一任宿主不在板的活宿主表里。
	OpenerHostDown bool
	// OpenerHost 是开卡宿主的展示身份（空 = 老数据没记）。
	OpenerHost string
	// OpenerEpoch 是开卡时的期号（0 = 老数据没记）。
	OpenerEpoch uint64
	// LiveHost 是该会话当前活着的宿主（空 = 没有）。
	LiveHost string
	// ObservedAt 是判定时刻（读数；时间**不参与**是否算孤儿的判定）。
	ObservedAt time.Time
}

// OrphanApproval 是一笔孤儿审批。
type OrphanApproval struct {
	SessionID string
	// DecisionID 等于 `interaction.answer` 的 interaction_id（同一字面量）。
	DecisionID string
	// OpenedAt / OpenedSeq 是盘上开点事实的坐标。
	OpenedAt  time.Time
	OpenedSeq uint64
	// Interaction 是这张卡的可读投影（nil = 老数据只有 decision_id：
	// 驱动必须显示"投影缺失"，不许自己编一张卡）。
	Interaction *Interaction
	Basis       OrphanBasis
	// Reason 是 Basis 的可读形式（同一份事实，不是第二份判定）。
	Reason string
	// Reattached 表示人已经认领过（仍待拍板，不再算无主）。
	Reattached bool
}

// OrphanList 是孤儿清单：待处置的与人已认领的分开放。
//
// 混在一起会让人反复处置同一张卡——"我刚点过它怎么还在列表里"是最容易
// 诱发第二次误操作的那种界面。
type OrphanList struct {
	Approvals []OrphanApproval
	Claimed   []OrphanApproval
	// Failures 是逐会话的读失败（空 = 每条会话的时间线都读到了）。
	Failures    []string
	GeneratedAt time.Time
}

// 处置结论（与账本同一份字面量）。
const (
	OrphanActionVoid     = "void"
	OrphanActionReattach = "reattach"
)

// OrphanDisposeRequest 是一次处置（作废 / 重新挂上）。
type OrphanDisposeRequest struct {
	SessionID  string
	DecisionID string
	// Action 只能是 void 或 reattach。
	Action string
	// Reason 可空（允许"我已知悉"式处置）。
	Reason string
	// Actor / Surface 是处置人与处置面（gui / tui / cli），会进账本。
	Actor   string
	Surface string
	// ClientMsgID 是幂等键。
	ClientMsgID string
}

// OrphanDisposeReceipt 是处置回执。
//
// 逐字段含义（驱动不许把 Durable=false 画成"已保存"）：
//   - Accepted：已受理并落账 + 落盘；
//   - LedgerID：账本里那条 orphan_dispose 行（空 = 没入账，等于没处置）；
//   - Durable：盘面事实是否写进去了。false = 重启后这张卡会再出现；
//   - Note：给人看的补充说明。
type OrphanDisposeReceipt struct {
	Accepted   bool
	SessionID  string
	DecisionID string
	Action     string
	LedgerID   string
	Durable    bool
	Rewoken    bool
	Note       string
}

// OrphanDisposals 是孤儿审批的读/处置面（owner：板子的 orphan.* 方法）。
type OrphanDisposals interface {
	ListOrphans(ctx context.Context) (OrphanList, error)
	DisposeOrphan(ctx context.Context, request OrphanDisposeRequest) (OrphanDisposeReceipt, error)
}
