package im

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// driver_commands_test.go —— M2/M3 驱动侧判据：
//   - R-D5：approval.opened → IM 卡片 → 编号回复 → interaction.answer（对账）；
//   - 『取消』= __CANCEL__（与 TUI 同一字面量）；
//   - /activity：View 投影 → In progress/Scheduled/Completed 三段（既有投影，
//     不新造任务列表判据）。

// fakeAnswers 记录裁决提交。
type fakeAnswers struct {
	mu       sync.Mutex
	answered []port.AnswerRequest
}

func (f *fakeAnswers) AnswerInteraction(ctx context.Context, request port.AnswerRequest) (port.AnswerReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answered = append(f.answered, request)
	return port.AnswerReceipt{Accepted: true, InteractionID: request.InteractionID, OptionID: request.OptionID}, nil
}

func (f *fakeAnswers) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.answered)
}

func (f *fakeAnswers) all() []port.AnswerRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]port.AnswerRequest(nil), f.answered...)
}

// fakeReads 回一份带 View 投影的快照。
type fakeReads struct {
	view string
}

func (f *fakeReads) Snapshot(ctx context.Context, sessionID string, limit int) (port.Snapshot, error) {
	return port.Snapshot{SessionID: sessionID, View: json.RawMessage(f.view)}, nil
}

func (f *fakeReads) History(ctx context.Context, sessionID string, from uint64, limit int) (port.HistoryPage, error) {
	return port.HistoryPage{}, nil
}

func approvalOpenedPush(sessionID string, card contracthub.InteractionView) port.Push {
	payload, _ := json.Marshal(contracthub.ApprovalEventPayload{
		DecisionID: "d-1", Interaction: &card,
	})
	return eventPush(sessionID, contracthub.HostEvent{
		Kind: contracthub.HostEventApprovalOpened, Payload: payload,
	})
}

func approvalClosedPush(sessionID, decisionID string) port.Push {
	payload, _ := json.Marshal(contracthub.ApprovalEventPayload{DecisionID: decisionID})
	return eventPush(sessionID, contracthub.HostEvent{
		Kind: contracthub.HostEventApprovalClosed, Payload: payload,
	})
}

func startDriverWith(t *testing.T, mutate func(deps *Deps)) (*fakeTurns, *fakeAdapter, *fakeObservations, context.CancelFunc) {
	t.Helper()
	dots := &fakeDots{dots: []dto.DotView{dotFixture("s-master")}, limit: 8}
	turns := &fakeTurns{}
	observations := &fakeObservations{ch: make(chan port.Push, 16)}
	adapter := &fakeAdapter{updates: make(chan Incoming, 16)}
	ledger, err := NewCorrLedger(t.TempDir(), TelegramPlatform)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ledger.Close() })
	deps := Deps{Dots: dots, Turns: turns, Observations: observations}
	if mutate != nil {
		mutate(&deps)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = Run(ctx, deps, adapter, Options{DriverID: "seelex-im"}, ledger) }()
	t.Cleanup(cancel)
	return turns, adapter, observations, cancel
}

func TestApprovalCardNumberedAnswer(t *testing.T) {
	answers := &fakeAnswers{}
	turns, adapter, observations, _ := startDriverWith(t, func(deps *Deps) { deps.Answers = answers })

	// 卡片到达 → chat 收到编号卡。
	observations.push(approvalOpenedPush("s-master", contracthub.InteractionView{
		ID: "card-1", Question: "worker 想执行 git push --force",
		Risk:     "覆盖远端历史",
		ToolName: "bash",
		Options: []contracthub.InteractionOption{
			{ID: "allow", Label: "允许"},
			{ID: "deny", Label: "拒绝"},
		},
	}))
	card := waitOutgoing(t, adapter, "需要你拍板")
	if card.ChatID != "42" || !strings.Contains(card.Text, "1. 允许") || !strings.Contains(card.Text, "2. 拒绝") {
		t.Fatalf("卡片渲染不符：%+v", card)
	}
	time.Sleep(50 * time.Millisecond)

	// 编号回复 → interaction.answer（OptionID 逐字取 options[].id）。
	adapter.updates <- Incoming{ChatID: "42", MessageID: "4001", SenderID: "7", Text: "2"}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && answers.count() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if answers.count() != 1 {
		t.Fatalf("裁决提交数 = %d", answers.count())
	}
	answer := answers.all()[0]
	if answer.SessionID != "s-master" || answer.InteractionID != "card-1" || answer.OptionID != "deny" {
		t.Fatalf("裁决参数不符：%+v", answer)
	}
	waitOutgoing(t, adapter, "已提交")
	// closed 清卡：后续数字不再是审批回复（走回合流程）。
	observations.push(approvalClosedPush("s-master", "d-1"))
	time.Sleep(50 * time.Millisecond)
	adapter.updates <- Incoming{ChatID: "42", MessageID: "4002", SenderID: "7", Text: "2"}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && turns.count() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if turns.count() != 1 {
		t.Fatal("结案后的数字回复应走回合流程")
	}
}

func TestApprovalCardCancel(t *testing.T) {
	answers := &fakeAnswers{}
	_, adapter, observations, _ := startDriverWith(t, func(deps *Deps) { deps.Answers = answers })

	observations.push(approvalOpenedPush("s-master", contracthub.InteractionView{
		ID: "card-2", Question: "删除文件？",
		Options: []contracthub.InteractionOption{{ID: "yes", Label: "是"}},
	}))
	waitOutgoing(t, adapter, "需要你拍板")
	time.Sleep(50 * time.Millisecond)
	adapter.updates <- Incoming{ChatID: "42", MessageID: "4003", SenderID: "7", Text: "取消"}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && answers.count() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if answers.count() != 1 || answers.all()[0].OptionID != "__CANCEL__" {
		t.Fatalf("取消应提交 __CANCEL__：%+v", answers.all())
	}
	waitOutgoing(t, adapter, "已作废")
}

func TestActivityCommandGroups(t *testing.T) {
	reads := &fakeReads{view: `{"runtime":{"work_table":[
		{"id":"wi-1","task":"重构分片","status":"running","assignee":"impl"},
		{"id":"wi-2","task":"写文档","status":"pending","assignee":"docs"},
		{"id":"wi-3","task":"修 bug","status":"done","assignee":"fix"}
	]}}`}
	_, adapter, _, _ := startDriverWith(t, func(deps *Deps) { deps.Reads = reads })

	adapter.updates <- Incoming{ChatID: "42", MessageID: "5001", SenderID: "7", Text: "/activity"}
	text := waitOutgoing(t, adapter, "In progress")
	for _, want := range []string{"atlas 的活动", "In progress", "重构分片", "Scheduled", "写文档", "Completed", "修 bug"} {
		if !strings.Contains(text.Text, want) {
			t.Fatalf("活动列表缺 %q：\n%s", want, text.Text)
		}
	}
}

func TestParseOptionChoice(t *testing.T) {
	cases := []struct {
		text  string
		count int
		want  int
		ok    bool
	}{
		{"1", 2, 1, true}, {"2", 2, 2, true}, {"3", 2, 0, false},
		{"0", 2, 0, false}, {"12", 20, 12, true}, {"取消", 2, 0, false},
		{"", 2, 0, false}, {"1x", 2, 0, false},
	}
	for _, item := range cases {
		got, ok := parseOptionChoice(item.text, item.count)
		if ok != item.ok || got != item.want {
			t.Fatalf("parseOptionChoice(%q,%d) = %d,%v；期望 %d,%v", item.text, item.count, got, ok, item.want, item.ok)
		}
	}
}

// dotSendEventKindSanity —— dot.send 载荷形状与 protocol 侧钉死（同形状测试）。
func TestDotSendEventShape(t *testing.T) {
	send := protocol.DotSendEvent{DotID: "dot-1", Text: "hi", MediaRefs: []string{"media:a"}}
	data, err := json.Marshal(send)
	if err != nil {
		t.Fatal(err)
	}
	var back protocol.DotSendEvent
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.DotID != "dot-1" || len(back.MediaRefs) != 1 {
		t.Fatalf("往返不一致：%+v", back)
	}
}
