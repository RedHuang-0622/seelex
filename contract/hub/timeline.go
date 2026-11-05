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
	// Input 是这一轮的用户输入。GUI 在收到 turn.started 时先投影用户消息，
	// 不必等宿主落盘或模型产出；它是展示用副本，持久事实仍由 session 行承担。
	Input string `json:"input,omitempty"`
}

// ItemDeltaPayload is one streamed assistant fragment. It is a transport-level
// display event; the committed session row remains the durable fact.
type ItemDeltaPayload struct {
	TurnID string `json:"turn_id"`
	Delta  string `json:"delta"`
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

// BusyFacts 是一次时间线扫描得到的"**未结案**的 busy 事实"（wi-p4-busy-durable）。
//
// 它只装两类：等人拍板的决策点、还没收口的后台作业。为什么只有这两类：
//   - turn_active 不在这里：没有结局的回合由**崩溃接管**补 interrupted 结案
//     （见 OpenTurns），把它当 busy 重建会让"上一任留下的死回合"永远钉住会话；
//   - subsession_alive 不在这里：子会话是那一任宿主的进程，宿主没了它就没有
//     "在跑"这回事，重启后重建出一条 subsession_alive 是纯粹的谎话；
//   - user_pinned 属于人（写在索引行上），不是运行事实。
//
// 两个列表都按**首次出现**的顺序（open 的落盘 seq 升序），确定性：读面的输出
// 不该随 map 遍历顺序抖动。
type BusyFacts struct {
	// Approvals 是还在等答复的 decision_id。
	Approvals []string
	// Jobs 是还没报收口的作业句柄。
	Jobs []string
	// Prompts 是那些**载荷里带了可读投影**的未结案审批（v3 起 approval.opened
	// 会带 `interaction`）。与 Approvals 是同一次扫描的两面：Approvals 说"这笔在
	// 等人"（busy 判定用），Prompts 说"它在问什么、有哪些选项"（读面用）。
	//
	// 为什么不是一一对应：老数据只有 decision_id。那种审批重启后仍然可见
	// （Approvals 里还在），但重建不出选项表——这个差别必须留在类型里，
	// 不能让读面拿一个零值 `InteractionView` 假装投影还在。
	Prompts []BusyPrompt
	// OpenApprovals 是同一次扫描的**完整**读数（v4）：每一笔还开着的决策点带上
	// 它的开点时刻、落盘序号、开卡宿主身份，以及人是否已经认领过它。
	//
	// 为什么要有它而不是让读面再从事件流里捞一遍：孤儿判定要的正是这几格
	// （"谁开的、什么时候开的、盘面序号是多少"），让每个读面各捞一遍必然漂开。
	// Approvals / Prompts 保持原样不动（它们的语义是 busy 判定与投影重建）。
	OpenApprovals []OpenApproval
}

// OpenApproval 是"一笔还没结案的审批"的完整事实面（v4）。
//
// 它只放**从盘上读得出来**的东西：没有"现在几点"、没有"宿主死没死"——
// 后者是板侧的事实（活宿主表），判定在 `OrphanApprovals` 里做。
type OpenApproval struct {
	DecisionID string
	// OpenedAt / OpenedSeq 是 approval.opened 这条事实的时刻与落盘序号
	// （判据引用它，审计能直接定位到那一行）。
	OpenedAt  time.Time
	OpenedSeq uint64
	// HostUPID 是开卡的那一任宿主（老数据为空，此时只能看 HostEpoch）。
	HostUPID *UPID
	// HostEpoch 是上报 open 时的期号（0 = 老数据没记）。
	HostEpoch uint64
	// Interaction 是这笔决策点的可读投影（nil = 老数据只记了 decision_id）。
	Interaction *InteractionView
	// Reattached 表示有人已经对它做过"重新挂上"的处置（仍待拍板，但已归人管）。
	Reattached bool
}

// BusyPrompt 是一笔未结案审批的可读投影（重建 `session.snapshot.interaction` 用）。
type BusyPrompt struct {
	DecisionID  string
	Interaction InteractionView
}

// Empty 报告这次扫描是否没有留下任何未结案事实。
func (f BusyFacts) Empty() bool { return len(f.Approvals) == 0 && len(f.Jobs) == 0 }

// OpenBusyFacts 从会话时间线重建"未结案的 busy 事实"。
//
// 判据（与 OpenTurns 同一套口径：按 Seq 排序后再扫，顺序无关）：
//   - approval.opened ⇒ 记下这笔 decision_id（同一 ID 重复 opened 只留最早一条）；
//   - approval.closed ⇒ 该 decision_id 结案；
//   - approval.voided ⇒ 该 decision_id 也被结案：人已作废的卡**不再算数**
//     （但它不是"有人拍了板"，结论只记在账本的 orphan_dispose 行里）；
//   - approval.reattached ⇒ 这笔仍开着，只把"人已认领"标上（不结案）；
//   - job.started ⇒ 记下句柄；job.finished ⇒ 结案；
//   - 其它 kind（回合事件 / notice / 运行时执行事实）一律不影响结果：
//     解释它们不是本函数的职责。
func OpenBusyFacts(events []JournalEvent) BusyFacts {
	ordered := make([]JournalEvent, len(events))
	copy(ordered, events)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Seq < ordered[j].Seq })

	approvals := make(map[string]OpenApproval)
	var approvalOrder []string
	prompts := make(map[string]InteractionView)
	jobs := make(map[string]struct{})
	var jobOrder []string

	for _, event := range ordered {
		switch event.Kind {
		case HostEventApprovalOpened:
			payload := decodeApprovalPayload(event.Payload)
			id := payload.DecisionID
			if id == "" {
				continue
			}
			if _, seen := approvals[id]; seen {
				continue
			}
			opened := OpenApproval{
				DecisionID:  id,
				OpenedAt:    event.At,
				OpenedSeq:   event.Seq,
				HostUPID:    payload.HostUPID,
				HostEpoch:   payload.Epoch,
				Interaction: payload.Interaction,
			}
			approvals[id] = opened
			approvalOrder = append(approvalOrder, id)
			if payload.Interaction != nil {
				// 只留**首次** open 带来的投影：同一笔后来再开（重报）不改写它，
				// 与"重复 opened 只留最早一条"同一口径。
				prompts[id] = *payload.Interaction
			}
		case HostEventApprovalClosed:
			id := decodeDecisionID(event.Payload)
			delete(approvals, id)
			delete(prompts, id)
		case HostEventApprovalVoided:
			id := decodeDecisionID(event.Payload)
			delete(approvals, id)
			delete(prompts, id)
		case HostEventApprovalReattached:
			id := decodeDecisionID(event.Payload)
			if opened, ok := approvals[id]; ok {
				opened.Reattached = true
				approvals[id] = opened
			}
		case HostEventJobStarted:
			handle := decodeHandle(event.Payload)
			if handle == "" {
				continue
			}
			if _, seen := jobs[handle]; seen {
				continue
			}
			jobs[handle] = struct{}{}
			jobOrder = append(jobOrder, handle)
		case HostEventJobFinished:
			delete(jobs, decodeHandle(event.Payload))
		}
	}

	facts := BusyFacts{}
	for _, id := range approvalOrder {
		opened, open := approvals[id]
		if !open {
			continue
		}
		facts.Approvals = append(facts.Approvals, id)
		facts.OpenApprovals = append(facts.OpenApprovals, opened)
		if interaction, hasProjection := prompts[id]; hasProjection {
			facts.Prompts = append(facts.Prompts, BusyPrompt{DecisionID: id, Interaction: interaction})
		}
	}
	for _, handle := range jobOrder {
		if _, open := jobs[handle]; open {
			facts.Jobs = append(facts.Jobs, handle)
		}
	}
	return facts
}

// decodeApprovalPayload 解一条审批载荷（解不出来返回零值 = 这条事实没有身份，
// 不猜它属于哪一笔）。
func decodeApprovalPayload(payload json.RawMessage) ApprovalEventPayload {
	if len(payload) == 0 {
		return ApprovalEventPayload{}
	}
	var shape ApprovalEventPayload
	if err := json.Unmarshal(payload, &shape); err != nil {
		return ApprovalEventPayload{}
	}
	return shape
}

// decodeDecisionID 取审批载荷里的 decision_id（解不出来返回空串 = 这条事实没有身份，
// 不猜它属于哪一笔）。
func decodeDecisionID(payload json.RawMessage) string {
	return decodeApprovalPayload(payload).DecisionID
}

// decodeHandle 取作业载荷里的句柄。
func decodeHandle(payload json.RawMessage) string {
	if len(payload) == 0 {
		return ""
	}
	var shape JobEventPayload
	if err := json.Unmarshal(payload, &shape); err != nil {
		return ""
	}
	return shape.Handle
}
