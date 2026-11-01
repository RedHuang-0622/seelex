package hub

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 本文件是 **孤儿审批的人工处置口**（wi-p5-orphan）的线上形状与判定判据。
//
// 什么是孤儿审批：盘上有一笔 `approval.opened` 没有对应的 closed/voided，
// 而开它的那一任宿主进程已经不在了。后果有两层，而且都很实际：
//
//	1. 谁也答不了它：裁决要投给持有该决策点的宿主（`host.resolve`），宿主没了，
//	   `interaction.answer` 只能回 HOST_UNREACHABLE；
//	2. 它永远挡住会话：`awaiting_approval` 是五条"不可淘汰"理由之一，LRU 于是
//	   永远不敢碰这条会话，一个死掉的决策点能把板上名额一直占住。
//
// 两条红线（本文件处处体现它们）：
//
//   - **不替人拍板**：作废写的是 `approval.voided` + 账本 `orphan_dispose{void}`，
//     不是 `approval.closed{approve|deny}`。板子不许猜人同意还是拒绝。
//   - **不静默过期**：没有"开了 N 小时就作废"这种代码路径。`OrphanApprovals`
//     唯一用到"现在"的地方是给读数盖 `ObservedAt`，从不拿它筛条目。
//     （判据用例专门造了一张 45 天前的孤儿卡，它必须仍然列得出来。）
//
// 处置结论词表与账本共用一份：`dto.DecisionDispositions()`。

// 孤儿处置的失败判据（Go 层 sentinel，不属于线上 13 个协议错误码）。
var (
	ErrMissingDecisionID   = errors.New("hub: missing decision_id")
	ErrUnknownDisposition  = errors.New("hub: unknown orphan disposition")
	ErrOrphanReasonTooLong = errors.New("hub: orphan dispose reason too long")
)

// OrphanActionVoid / OrphanActionReattach 是处置结论在**线上**的字面量。
//
// 直接引用 dto 的常量而不是再写一份字符串：账本行与线上帧必须逐字相同，
// 两处各写一份字符串是这类漂移最常见的来源。
const (
	OrphanActionVoid     = dto.DecisionDisposeVoid
	OrphanActionReattach = dto.DecisionDisposeReattach

	// OrphanMaxReasonRunes 是处置理由的宽度上限（账本字段上限的一个子集：
	// 线上先拦住，别让一条超长理由到了账本才被拒——那时处置状态已经改了一半）。
	OrphanMaxReasonRunes = 512
)

// OrphanBasis 是**孤儿判定依据**：这张卡为什么被判成孤儿。
//
// 为什么要把依据上线、而不是只回一个 bool：人要在点"作废"之前看清楚
// "板子凭什么说这张卡没人管了"。依据必须是可核对的事实（盘面序号、宿主 UPID），
// 不是"感觉很久没人动过"。
type OrphanBasis struct {
	// OnDiskUnclosed：盘上有 approval.opened，之后没有 closed / voided。
	OnDiskUnclosed bool `json:"on_disk_unclosed"`
	// OpenerHostDown：开这张卡的那一任宿主**不在**板的活宿主表里。
	OpenerHostDown bool `json:"opener_host_down"`
	// OpenerHost 是开卡宿主的展示身份（UPID.String()）；老数据只记了期号时为空。
	OpenerHost string `json:"opener_host,omitempty"`
	// OpenerEpoch 是上报 open 时的期号（0 = 老数据没记）。
	OpenerEpoch uint64 `json:"opener_epoch,omitempty"`
	// LiveHost 是该会话当前绑定的活宿主（空 = 没有活宿主）。
	LiveHost string `json:"live_host,omitempty"`
	// ObservedAt 是这次判定的时刻（读数用；**不参与**是否算孤儿的判定）。
	ObservedAt time.Time `json:"observed_at"`
}

// Reason 把依据折成一句给人看的话（不是新事实，只是同一份事实的可读形式）。
func (b OrphanBasis) Reason() string {
	switch {
	case b.OnDiskUnclosed && b.OpenerHostDown && b.LiveHost == "":
		return "盘上未结案，且这条会话当前没有任何活宿主"
	case b.OnDiskUnclosed && b.OpenerHostDown:
		return fmt.Sprintf("盘上未结案，开卡宿主 %s 已不在活宿主表（当前活着的是 %s）",
			emptyAsUnknown(b.OpenerHost), b.LiveHost)
	case b.OnDiskUnclosed:
		return "盘上未结案"
	default:
		return "依据不足（盘上已经不剩未结案事实）"
	}
}

func emptyAsUnknown(value string) string {
	if strings.TrimSpace(value) == "" {
		return "<未记录>"
	}
	return value
}

// OrphanApproval 是一笔孤儿审批（`orphan.list` 的一行）。
type OrphanApproval struct {
	SessionID  string `json:"session_id"`
	DecisionID string `json:"decision_id"`
	// OpenedAt / OpenedSeq 是盘上 approval.opened 的事实坐标（判据可回溯）。
	OpenedAt  time.Time `json:"opened_at"`
	OpenedSeq uint64    `json:"opened_seq"`
	// Interaction 是这笔决策点的可读投影；nil = 老数据只有 decision_id
	// （读面必须显示"投影缺失"，不许自己编一张卡）。
	Interaction *InteractionView `json:"interaction,omitempty"`
	Basis       OrphanBasis      `json:"basis"`
	// Reason 是 Basis 的可读形式（同一份事实，不是第二份判定）。
	Reason string `json:"reason"`
	// Reattached 表示人已经对它做过"重新挂上"的处置：仍待拍板，但已不是无主。
	Reattached bool `json:"reattached,omitempty"`
}

// OrphanListResult 是 `orphan.list` 的回执。
//
// Approvals 与 Claimed 分开：前者等人处置，后者是人已经说过"仍有效、重新挂上"
// 的卡（继续挂着等人拍板，但不再算无主）。混在一起会让人反复处置同一张卡。
type OrphanListResult struct {
	Approvals []OrphanApproval `json:"approvals"`
	Claimed   []OrphanApproval `json:"claimed,omitempty"`
	// Failures 是逐会话的读失败：一块"看起来没有孤儿"的板子与一块"读不出来"的
	// 板子差别很大，所以这一格必须存在（空 = 每条会话的时间线都读到了）。
	Failures    []string  `json:"failures,omitempty"`
	GeneratedAt time.Time `json:"generated_at"`
}

// OrphanDisposeParams 是 `orphan.dispose` 的参数。
type OrphanDisposeParams struct {
	SessionID  string `json:"session_id"`
	DecisionID string `json:"decision_id"`
	// Action 取 orphan 的两条路之一（void / reattach）。
	Action string `json:"action"`
	// Reason 是人的理由（可空：允许"我已知悉"式处置）。
	Reason string `json:"reason,omitempty"`
	// Actor 是处置人（名字/账号），缺省由板子填 surface。
	Actor string `json:"actor,omitempty"`
	// Surface 是处置发生的面（gui / tui / headless / cli）——审计要能区分。
	Surface string `json:"surface,omitempty"`
	// ClientMsgID 是幂等键（同一键重复投递，板子按"已处置"如实回执）。
	ClientMsgID string `json:"client_msg_id,omitempty"`
}

// Validate 校验参数：缺会话/决策点、未知处置结论一律显式拒绝。
func (p OrphanDisposeParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return ErrMissingSessionID
	}
	if strings.TrimSpace(p.DecisionID) == "" {
		return fmt.Errorf("hub: orphan.dispose: %w", ErrMissingDecisionID)
	}
	if !dto.IsDecisionDisposition(strings.TrimSpace(p.Action)) {
		return fmt.Errorf("hub: orphan.dispose action=%q: %w（%s）",
			p.Action, ErrUnknownDisposition, strings.Join(dto.DecisionDispositions(), "/"))
	}
	if len([]rune(p.Reason)) > OrphanMaxReasonRunes {
		return fmt.Errorf("hub: orphan.dispose reason=%d 字符: %w（上限 %d）",
			len([]rune(p.Reason)), ErrOrphanReasonTooLong, OrphanMaxReasonRunes)
	}
	return nil
}

// OrphanDisposeResult 是 `orphan.dispose` 的回执。
//
// 逐字段的含义（回执只报事实，不报"我觉得成功了"）：
//   - Accepted：处置已被受理并**已经落账 + 落盘**；
//   - LedgerID：决策账本里那条 orphan_dispose 行的 ID（空 = 没入账，等于没处置）；
//   - Durable：盘面事实（approval.voided / approval.reattached）是否写进去了。
//     false = 这次处置只在账本与内存里，**重启后这张卡会再出现**；
//   - Rewoken：板子是否顺手为它拉起了新宿主（只有 reattach 会尝试）。
type OrphanDisposeResult struct {
	Accepted   bool   `json:"accepted"`
	SessionID  string `json:"session_id"`
	DecisionID string `json:"decision_id"`
	Action     string `json:"action"`
	LedgerID   string `json:"ledger_id,omitempty"`
	Durable    bool   `json:"durable"`
	Rewoken    bool   `json:"rewoken,omitempty"`
	// Note 是给人看的补充（例如"本板没装配宿主启动器，卡片保持挂着等人"）。
	Note string `json:"note,omitempty"`
}

// SessionApprovals 是"某条会话盘上还开着的审批"：会话归属由调用方带上。
//
// 为什么不把 SessionID 塞进 OpenApproval：那是**从一条会话的时间线**折出来的
// 东西，事件库里的事件本身不带会话号（库按会话分文件）。硬塞进去就得在折的
// 时候靠调用方补一格，补错了也没人发现。带上外层归属更直白。
type SessionApprovals struct {
	SessionID string
	Approvals []OpenApproval
}

// OrphanApprovals 是**纯函数**：从"盘上还开着的审批"与"板侧活宿主表"里挑出孤儿。
//
// 判据只有两条，都可核对：
//
//  1. 盘面上这笔 approval.opened 之后没有 closed / voided（调用方已用
//     `OpenBusyFacts` 折过）；
//  2. 开它的那一任宿主不在活宿主表里：
//     - 有 HostUPID（v4 之后的新数据）⇒ 与活宿主逐个 `Equal` 比；
//     - 只有 epoch（老数据）⇒ 该会话当期号没有活宿主，或活宿主期号比它新
//     （新宿主接管后，旧决策点的 broker 随旧进程一起没了）。
//
// **时间不参与判定**：`now` 只用来盖 `ObservedAt` 这个读数。这一条是刻意写进
// 函数签名之外的纪律——任何"太久了就作废"的实现都会让人的裁决变成默认值。
//
// live 是全部活宿主 UPID（同一个会话理论上可以有多条连接，全收）。
func OrphanApprovals(sessions []SessionApprovals, live []UPID, now time.Time) []OrphanApproval {
	bySession := make(map[string][]UPID, len(live))
	for _, upid := range live {
		normalized := upid.Normalize()
		bySession[normalized.SessionID] = append(bySession[normalized.SessionID], normalized)
	}

	orphans := make([]OrphanApproval, 0, len(sessions))
	for _, session := range sessions {
		hosts := bySession[session.SessionID]
		for _, approval := range session.Approvals {
			down, liveLabel := openerHostDown(approval, hosts)
			if !down {
				continue
			}
			basis := OrphanBasis{
				OnDiskUnclosed: true,
				OpenerHostDown: true,
				OpenerHost:     hostLabel(approval.HostUPID),
				OpenerEpoch:    approval.HostEpoch,
				LiveHost:       liveLabel,
				ObservedAt:     now.UTC(),
			}
			orphans = append(orphans, OrphanApproval{
				SessionID:   session.SessionID,
				DecisionID:  approval.DecisionID,
				OpenedAt:    approval.OpenedAt,
				OpenedSeq:   approval.OpenedSeq,
				Interaction: approval.Interaction,
				Basis:       basis,
				Reason:      basis.Reason(),
				Reattached:  approval.Reattached,
			})
		}
	}
	// 稳定序：开得早的排前面（等得久的先被人看见）。同刻按 decision_id，
	// 免得两次读的顺序不一样让人以为"列表在动"。
	sort.SliceStable(orphans, func(i, j int) bool {
		if !orphans[i].OpenedAt.Equal(orphans[j].OpenedAt) {
			return orphans[i].OpenedAt.Before(orphans[j].OpenedAt)
		}
		return orphans[i].DecisionID < orphans[j].DecisionID
	})
	return orphans
}

// openerHostDown 判定开卡宿主是否已经不在活宿主表里，同时给出活宿主的展示标签。
func openerHostDown(approval OpenApproval, hosts []UPID) (bool, string) {
	liveLabel := ""
	for _, host := range hosts {
		if liveLabel == "" || host.Key() < liveLabel {
			liveLabel = host.Key()
		}
	}
	if len(hosts) == 0 {
		return true, ""
	}
	if approval.HostUPID != nil {
		opener := approval.HostUPID.Normalize()
		for _, host := range hosts {
			if host.Equal(opener) {
				return false, liveLabel
			}
		}
		return true, liveLabel
	}
	// 老数据：只有期号。同期号还有活宿主 ⇒ 开卡的那一任就是它，不算孤儿；
	// 期号比它大 ⇒ 会话已被接管，旧决策点随旧进程消失，仍是孤儿。
	for _, host := range hosts {
		if approval.HostEpoch != 0 && host.Epoch == approval.HostEpoch {
			return false, liveLabel
		}
	}
	return true, liveLabel
}

func hostLabel(upid *UPID) string {
	if upid == nil {
		return ""
	}
	return upid.Normalize().String()
}
