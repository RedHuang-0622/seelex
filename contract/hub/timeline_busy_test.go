package hub

import (
	"encoding/json"
	"reflect"
	"testing"
)

// 本文件是"未结案 busy 事实"折叠的判据（wi-p4-busy-durable 的 contract 面）。
//
// 为什么这条纯函数值得单独测：它决定"重启后板子认为哪笔审批还在等人、哪个作业
// 还没收口"。折错的两个方向都很糟——多折一条会把一个早答完的决策点重新摆到人面前
// （还钉住会话不让淘汰），少折一条会让正在等答复的会话被当成空闲淘汰掉。

func busyEvent(seq uint64, kind string, payload any) JournalEvent {
	raw, _ := json.Marshal(payload)
	return JournalEvent{Seq: seq, Kind: kind, Payload: raw}
}

// TestOpenBusyFactsFoldsApprovalsAndJobs —— 开/关成对折叠，只留未结案的那些。
func TestOpenBusyFactsFoldsApprovalsAndJobs(t *testing.T) {
	events := []JournalEvent{
		busyEvent(1, HostEventTurnStarted, TurnStartedPayload{TurnID: "t1", Epoch: 1}),
		busyEvent(2, HostEventApprovalOpened, ApprovalEventPayload{DecisionID: "d-1"}),
		busyEvent(3, HostEventJobStarted, JobEventPayload{Handle: "bt-1"}),
		busyEvent(4, HostEventApprovalOpened, ApprovalEventPayload{DecisionID: "d-2"}),
		busyEvent(5, HostEventJobStarted, JobEventPayload{Handle: "bt-2"}),
		busyEvent(6, HostEventApprovalClosed, ApprovalEventPayload{DecisionID: "d-1", OptionID: "allow"}),
		busyEvent(7, HostEventJobFinished, JobEventPayload{Handle: "bt-1"}),
		busyEvent(8, HostEventNotice, map[string]any{"message": "与本函数无关"}),
	}
	facts := OpenBusyFacts(events)
	if !reflect.DeepEqual(facts.Approvals, []string{"d-2"}) {
		t.Fatalf("approvals=%v want [d-2]", facts.Approvals)
	}
	if !reflect.DeepEqual(facts.Jobs, []string{"bt-2"}) {
		t.Fatalf("jobs=%v want [bt-2]", facts.Jobs)
	}
	if facts.Empty() {
		t.Fatalf("还有未结案事实，不该报 Empty")
	}
}

// TestOpenBusyFactsIsOrderIndependentAndIdempotent —— 乱序（按 Seq 排序后扫）与重复
// open 都收敛到同一个答案；没有身份的事实（空 decision_id / 空 handle）不进结果。
func TestOpenBusyFactsIsOrderIndependentAndIdempotent(t *testing.T) {
	events := []JournalEvent{
		busyEvent(5, HostEventApprovalClosed, ApprovalEventPayload{DecisionID: "d-1"}),
		busyEvent(2, HostEventApprovalOpened, ApprovalEventPayload{DecisionID: "d-1"}),
		busyEvent(3, HostEventApprovalOpened, ApprovalEventPayload{DecisionID: "d-1"}),
		busyEvent(4, HostEventJobStarted, JobEventPayload{}),
		busyEvent(1, HostEventApprovalOpened, ApprovalEventPayload{}),
	}
	facts := OpenBusyFacts(events)
	if !facts.Empty() {
		t.Fatalf("这一组应当没有未结案事实，实得 %+v", facts)
	}
}

// TestOpenBusyFactsIgnoresNonBusyKinds —— 回合事件不产生 busy 事实：
// 没结局的回合由崩溃接管补 interrupted（OpenTurns），不是"一直忙"。
func TestOpenBusyFactsIgnoresNonBusyKinds(t *testing.T) {
	events := []JournalEvent{
		busyEvent(1, HostEventTurnStarted, TurnStartedPayload{TurnID: "t1", Epoch: 1}),
		busyEvent(2, HostEventItemDelta, map[string]any{"turn_id": "t1", "delta": "x"}),
	}
	if facts := OpenBusyFacts(events); !facts.Empty() {
		t.Fatalf("回合事件被当成了 busy 事实：%+v", facts)
	}
	if open := OpenTurns(events); len(open) != 1 || open[0].TurnID != "t1" {
		t.Fatalf("同一份时间线的 OpenTurns 判定被影响了：%+v", open)
	}
}

// TestHostEventKindsIncludesBusyFacts —— 词表是封闭的：busy 事实的 kind 必须在册，
// 否则事件库/校验会把它当"没人认识的种类"丢掉（那正是重启后丢待批的形态）。
func TestHostEventKindsIncludesBusyFacts(t *testing.T) {
	for _, kind := range []string{
		HostEventApprovalOpened, HostEventApprovalClosed, HostEventJobStarted, HostEventJobFinished,
	} {
		if !IsHostEventKind(kind) {
			t.Fatalf("busy 事实 kind %q 不在 HostEventKinds 里", kind)
		}
		if err := (HostEvent{Kind: kind, Payload: json.RawMessage(`{}`)}).Validate(); err != nil {
			t.Fatalf("HostEvent{%s}.Validate: %v", kind, err)
		}
	}
	// 回合词表的原有判据不能被改坏。
	if IsTerminalTurnEvent(HostEventJobFinished) {
		t.Fatalf("job.finished 不是回合终止事件")
	}
}
