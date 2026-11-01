package hub_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是**孤儿审批判定**的契约侧判据（wi-p5-orphan）。
//
// 它钉的是三条红线，任何一条破了都不该只是"看起来有点怪"：
//  1. 判据只认事实（盘上未结案 + 开卡宿主不在活宿主表），不认"感觉很久了"；
//  2. 时间**不参与**判定：多久以前开的卡都还在清单里（无静默过期）；
//  3. 处置结论词表封闭：void / reattach 之外一律拒绝。

func orphanUpid(sessionID string, epoch uint64, pid int) hub.UPID {
	return hub.UPID{SessionID: sessionID, Epoch: epoch, PID: pid,
		StartedAt: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)}
}

func openApprovalWith(decisionID string, at time.Time, opener *hub.UPID, epoch uint64) hub.OpenApproval {
	return hub.OpenApproval{
		DecisionID: decisionID,
		OpenedAt:   at,
		OpenedSeq:  7,
		HostUPID:   opener,
		HostEpoch:  epoch,
		Interaction: &hub.InteractionView{
			ID: decisionID, Question: "允许删除 build/cache 吗？", Risk: "high",
			Options: []hub.InteractionOption{{ID: "approve"}, {ID: "deny"}},
		},
	}
}

// TestOrphanApprovalsNeedsBothFacts —— 开卡宿主还活着时**不是**孤儿。
func TestOrphanApprovalsNeedsBothFacts(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	opener := orphanUpid("sess-1", 1, 4242)
	sessions := []hub.SessionApprovals{{
		SessionID: "sess-1",
		Approvals: []hub.OpenApproval{openApprovalWith("dec-1", now.Add(-time.Hour), &opener, 1)},
	}}

	alive := hub.OrphanApprovals(sessions, []hub.UPID{opener}, now)
	if len(alive) != 0 {
		t.Fatalf("开卡宿主仍在活宿主表里，却被判成孤儿：%+v", alive)
	}

	// 同一会话换了新宿主（epoch+1）：旧决策点的 broker 随旧进程消失 ⇒ 孤儿。
	successor := orphanUpid("sess-1", 2, 5252)
	orphans := hub.OrphanApprovals(sessions, []hub.UPID{successor}, now)
	if len(orphans) != 1 {
		t.Fatalf("旧宿主已被接管，应当判成孤儿，实际 %+v", orphans)
	}
	basis := orphans[0].Basis
	if !basis.OnDiskUnclosed || !basis.OpenerHostDown {
		t.Fatalf("判定依据不完整：%+v", basis)
	}
	if basis.LiveHost == "" {
		t.Fatalf("依据里应写出当前活宿主（人才能核对“谁还活着”）：%+v", basis)
	}
	if basis.OpenerHost != opener.String() {
		t.Fatalf("依据里的开卡宿主 = %q，期望 %q", basis.OpenerHost, opener.String())
	}
	if orphans[0].Reason == "" {
		t.Fatal("孤儿行没有给人看的理由")
	}
}

// TestOrphanApprovalsNeverExpiresByAge —— 时间不参与判定（第五条的机械证明）。
func TestOrphanApprovalsNeverExpiresByAge(t *testing.T) {
	opened := time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC)
	opener := orphanUpid("sess-old", 1, 111)
	sessions := []hub.SessionApprovals{{
		SessionID: "sess-old",
		Approvals: []hub.OpenApproval{openApprovalWith("dec-old", opened, &opener, 1)},
	}}
	// 无论"现在"是几天后还是几年后，结果都不变——只换 ObservedAt 这个读数。
	for _, now := range []time.Time{
		opened.Add(24 * time.Hour),
		opened.Add(45 * 24 * time.Hour),
		opened.Add(10 * 365 * 24 * time.Hour),
	} {
		orphans := hub.OrphanApprovals(sessions, nil, now)
		if len(orphans) != 1 {
			t.Fatalf("now=%s 时孤儿卡消失了：这是静默过期（时间不该参与判定）", now.Format(time.RFC3339))
		}
		if !orphans[0].Basis.ObservedAt.Equal(now.UTC()) {
			t.Fatalf("ObservedAt=%s，期望 %s", orphans[0].Basis.ObservedAt, now.UTC())
		}
	}
}

// TestOrphanApprovalsLegacyEpochOnly —— 老数据没有 host_upid 时按期号判，判据仍可核对。
func TestOrphanApprovalsLegacyEpochOnly(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	sessions := []hub.SessionApprovals{{
		SessionID: "sess-legacy",
		Approvals: []hub.OpenApproval{openApprovalWith("dec-legacy", now.Add(-time.Minute), nil, 3)},
	}}
	sameEpoch := orphanUpid("sess-legacy", 3, 9001)
	if got := hub.OrphanApprovals(sessions, []hub.UPID{sameEpoch}, now); len(got) != 0 {
		t.Fatalf("期号相同的活宿主还在，老数据的卡不该判成孤儿：%+v", got)
	}
	newerEpoch := orphanUpid("sess-legacy", 4, 9002)
	got := hub.OrphanApprovals(sessions, []hub.UPID{newerEpoch}, now)
	if len(got) != 1 {
		t.Fatalf("会话已被接管（epoch 4 > 3），老数据的卡应判成孤儿：%+v", got)
	}
	if got[0].Basis.OpenerHost != "" {
		t.Fatalf("老数据没有开卡宿主，依据里应如实留空（不编）：%+v", got[0].Basis)
	}
}

// TestOpenBusyFactsHonorsHumanDisposal —— 作废让卡消失、重新挂上只做认领标记。
func TestOpenBusyFactsHonorsHumanDisposal(t *testing.T) {
	openPayload := mustJSON(t, hub.ApprovalEventPayload{DecisionID: "dec-1", Epoch: 1})
	voidPayload := mustJSON(t, hub.ApprovalDispositionPayload{DecisionID: "dec-1", Action: hub.OrphanActionVoid})
	reattachPayload := mustJSON(t, hub.ApprovalDispositionPayload{DecisionID: "dec-1", Action: hub.OrphanActionReattach})
	opened := hub.JournalEvent{Seq: 1, Kind: hub.HostEventApprovalOpened, Payload: openPayload}
	reattached := hub.JournalEvent{Seq: 2, Kind: hub.HostEventApprovalReattached, Payload: reattachPayload}
	voided := hub.JournalEvent{Seq: 3, Kind: hub.HostEventApprovalVoided, Payload: voidPayload}

	facts := hub.OpenBusyFacts([]hub.JournalEvent{opened, reattached})
	if len(facts.Approvals) != 1 || len(facts.OpenApprovals) != 1 {
		t.Fatalf("重新挂上不该让卡消失：%+v", facts)
	}
	if !facts.OpenApprovals[0].Reattached {
		t.Fatalf("重新挂上之后应标上“人已认领”：%+v", facts.OpenApprovals[0])
	}

	facts = hub.OpenBusyFacts([]hub.JournalEvent{opened, reattached, voided})
	if len(facts.Approvals) != 0 || len(facts.OpenApprovals) != 0 || len(facts.Prompts) != 0 {
		t.Fatalf("作废之后这张卡必须彻底消失（不含投影）：%+v", facts)
	}

	// 作废不是"结案"：两者必须是不同的 kind（closed 才携带"人选了哪个选项"）。
	if hub.HostEventApprovalVoided == hub.HostEventApprovalClosed {
		t.Fatal("作废与结案必须是两个 kind：合成一个就等于替人写了同意/拒绝")
	}
	if !hub.IsHostEventKind(hub.HostEventApprovalVoided) || !hub.IsHostEventKind(hub.HostEventApprovalReattached) {
		t.Fatal("两条处置事实没进宿主事件词表")
	}
}

// TestOrphanDisposeParamsValidate —— 缺会话/缺决策点/未知处置结论一律显式拒绝。
func TestOrphanDisposeParamsValidate(t *testing.T) {
	cases := []struct {
		name   string
		params hub.OrphanDisposeParams
		want   error
	}{
		{"缺会话", hub.OrphanDisposeParams{DecisionID: "d", Action: hub.OrphanActionVoid}, hub.ErrMissingSessionID},
		{"缺决策点", hub.OrphanDisposeParams{SessionID: "s", Action: hub.OrphanActionVoid}, hub.ErrMissingDecisionID},
		{"未知处置", hub.OrphanDisposeParams{SessionID: "s", DecisionID: "d", Action: "invalidate"}, hub.ErrUnknownDisposition},
		{"理由过长", hub.OrphanDisposeParams{SessionID: "s", DecisionID: "d", Action: hub.OrphanActionVoid,
			Reason: string(make([]rune, hub.OrphanMaxReasonRunes+1))}, hub.ErrOrphanReasonTooLong},
	}
	for _, testCase := range cases {
		err := testCase.params.Validate()
		if err == nil {
			t.Fatalf("%s：应当被拒绝", testCase.name)
		}
		if !errors.Is(err, testCase.want) {
			t.Fatalf("%s：错误 = %v，期望包含 %v", testCase.name, err, testCase.want)
		}
	}
	for _, action := range []string{hub.OrphanActionVoid, hub.OrphanActionReattach} {
		params := hub.OrphanDisposeParams{SessionID: "s", DecisionID: "d", Action: action}
		if err := params.Validate(); err != nil {
			t.Fatalf("合法处置 %q 被拒：%v", action, err)
		}
	}
}

func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("编码载荷: %v", err)
	}
	return raw
}
