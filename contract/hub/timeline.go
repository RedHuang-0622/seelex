package hub

import (
	"encoding/json"
	"sort"
	"time"
)

// 本文件是**回合时间线**的读法（wi-p2-recover）：已落盘事件的行形状 +
// 「从时间线判定哪些回合没有结局」的纯函数。
//
// 为什么判定放在 contract 而不是某一侧：崩溃接管方（板）与恢复方（运维/测试）
// 必须对"什么叫未完成回合"给出同一个答案。放在一侧实现，另一侧就只能看日志猜；
// 猜错的两个方向都很糟——把完整回合标成 interrupted（抹掉成果），
// 或把半截输出当成 completed（假装成功，正是本工作项明令禁止的那条）。

// JournalEvent 是一条**已落盘**的宿主事件（带落盘 seq）。
//
// Seq 是事件库分配的持久编号（同一会话内单调递增、重启续起），不是推送 seq。
// 恢复断言靠它：崩溃前后的事件必须能按 (session_id, seq) 排成一条无洞的线。
type JournalEvent struct {
	Seq     uint64          `json:"seq"`
	Kind    string          `json:"kind"`
	At      time.Time       `json:"at,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// TurnStartedPayload 是 turn.started 的载荷。
//
// Epoch 是**起这一轮时的租约期号**。它是崩溃接管唯一需要的归属信息：
//   - `epoch < 当前 epoch` ⇒ 上一任宿主留下的回合，崩溃后必须标 interrupted；
//   - `epoch == 当前 epoch` ⇒ 接管方自己刚起的回合，**不许碰**（碰了就是自己
//     中断自己的新回合）；
//   - `epoch == 0`（P2 之前的写法没有这一格）⇒ 无法归属，按"可能未完成"处理
//     （fail-closed：宁可多标一条 interrupted，也不假装它成功了）。
type TurnStartedPayload struct {
	TurnID string `json:"turn_id"`
	Epoch  uint64 `json:"epoch,omitempty"`
}

// 回合中断的理由词表（封闭：驱动面板按它分组，新理由必须在这里登记）。
const (
	// TurnInterruptedReasonHostCrashed：宿主进程消失、租约到期后被新宿主接管，
	// 这一轮没有人给它写结局——由**板**在接管的那一刻补一条，理由就是这个。
	TurnInterruptedReasonHostCrashed = "host_crashed"
	// TurnInterruptedReasonInterrupted：宿主还活着，收到 host.interrupt / 驱动 turn.off。
	TurnInterruptedReasonInterrupted = "interrupted"
	// TurnInterruptedReasonLeaseRevoked：宿主发现自己的写权被更高 epoch 拿走。
	TurnInterruptedReasonLeaseRevoked = "lease_revoked"
	// TurnInterruptedReasonDrainDeadline：优雅退出到点仍未跑完，被 drain 中断。
	TurnInterruptedReasonDrainDeadline = "drain_deadline"
)

// TurnInterruptedPayload 是 turn.interrupted 的载荷。
//
// 板补写的那一条与被中断方自己写的那一条形状相同，区别在 Reason 与
// RecoveredByEpoch：后者非 0 表示"这条是接管方代写的事实"（原宿主已无法上报）。
type TurnInterruptedPayload struct {
	TurnID string `json:"turn_id"`
	// Epoch 是这一轮**起跑时**的期号（0 = 老数据没记）。
	Epoch uint64 `json:"epoch,omitempty"`
	// Reason 取值见 TurnInterruptedReason* 词表。
	Reason string `json:"reason"`
	// PreviousEpoch / RecoveredByEpoch 只在"接管代写"时出现。
	PreviousEpoch    uint64    `json:"previous_epoch,omitempty"`
	RecoveredByEpoch uint64    `json:"recovered_by_epoch,omitempty"`
	RecoveredAt      time.Time `json:"recovered_at,omitempty"`
}

// OpenTurn 是一个在时间线上"已 started 但没有结局"的回合。
type OpenTurn struct {
	TurnID string
	// StartedSeq 是它的 turn.started 落盘序号（接管方的 interrupted 一定在它之后）。
	StartedSeq uint64
	// Epoch 是起跑时的期号（0 = 老数据没记）。
	Epoch uint64
}

// OpenTurns 从时间线里挑出没有结局的回合，按 started 的 seq 升序。
//
// 判据（顺序无关，按 Seq 排序后再扫）：
//   - 见到 turn.started ⇒ 记为未完成（同一 turn_id 重复 started 只留最早的那条）；
//   - 见到任何终止事件（completed / interrupted / failed）⇒ 该 turn_id 结案；
//   - 其它 kind（item.delta / notice）不改变结案状态；
//   - 词表外的 kind 一律忽略：同一份日志里也有运行时执行事实（不属于宿主事件），
//     它们不是"回合时间线"的成员，解释它们不是本函数的职责。
func OpenTurns(events []JournalEvent) []OpenTurn {
	ordered := make([]JournalEvent, len(events))
	copy(ordered, events)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Seq < ordered[j].Seq })

	open := make(map[string]OpenTurn)
	var order []string
	for _, event := range ordered {
		switch {
		case event.Kind == HostEventTurnStarted:
			payload := decodeTurnStarted(event.Payload)
			if _, seen := open[payload.TurnID]; seen {
				continue
			}
			open[payload.TurnID] = OpenTurn{
				TurnID: payload.TurnID, StartedSeq: event.Seq, Epoch: payload.Epoch,
			}
			order = append(order, payload.TurnID)
		case IsTerminalTurnEvent(event.Kind):
			turnID := decodeTurnID(event.Payload)
			delete(open, turnID)
		}
	}
	result := make([]OpenTurn, 0, len(open))
	for _, turnID := range order {
		if turn, ok := open[turnID]; ok {
			result = append(result, turn)
		}
	}
	return result
}

// decodeTurnStarted 解 turn.started 的载荷；坏 JSON 当"没有归属信息"，不静默丢弃这一轮。
func decodeTurnStarted(payload json.RawMessage) TurnStartedPayload {
	var started TurnStartedPayload
	if len(payload) > 0 {
		_ = json.Unmarshal(payload, &started) // 解不出来就保留零值（turn_id 空、epoch 0）
	}
	return started
}

// decodeTurnID 取一条终止事件的 turn_id（解不出来返回空串，与"没记 turn_id"同一处理）。
func decodeTurnID(payload json.RawMessage) string {
	if len(payload) == 0 {
		return ""
	}
	var shape struct {
		TurnID string `json:"turn_id"`
	}
	_ = json.Unmarshal(payload, &shape)
	return shape.TurnID
}
