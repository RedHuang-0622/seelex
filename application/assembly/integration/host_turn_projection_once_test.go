package integration

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/contract"
	kernelEvent "github.com/RedHuang-0622/seelex/kernel/event"
)

// liveEventRecorder 记录发布到实时通道的全部事件（前端看到的就是这条流）。
type liveEventRecorder struct {
	mu     sync.Mutex
	events []kernelEvent.Event
}

func (r *liveEventRecorder) PublishLive(ev kernelEvent.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
	return nil
}

func (r *liveEventRecorder) snapshot() []kernelEvent.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]kernelEvent.Event(nil), r.events...)
}

// withLiveRecorder 把录制器装进 Deps.LiveEvents。
func withLiveRecorder(recorder *liveEventRecorder) testServiceOption {
	return func(deps *contract.Dependencies) {
		deps.LiveEvents = recorder
	}
}

// TestHostTurnAssistantContentDeliveredOnce（B3c-4 收敛归因红测）：
// 一个流式回合对前端只能交付一次 assistant 正文——流式增量（累加）之后，
// 不得再以**第二个行身份**把整段正文重发一遍。判据分层：
//  1. 事件流：assistant 正文相关事件（message.delta/message.added）里，
//     最终整段内容不得出现在与流式行不同的第二个 id 下；
//  2. 终局快照：conversation 里 assistant 行只有一条（占位与持久行必须收敛）。
//
// 若本测红，按断言消息里转储的事件序列/快照行归属组件：
//   - 事件流双发 / 快照双行 ⇒ sessiond（application 投影）问题；
//   - 事件流干净而 GUI 出现双行 ⇒ GUI 合并问题；
//   - hub 只是扇出路由，不做内容级复制。
func TestHostTurnAssistantContentDeliveredOnce(t *testing.T) {
	recorder := &liveEventRecorder{}
	sessions := &draftSnapshotSessions{}
	service := newTestService(t, &fakeEngine{}, withTestSessions(sessions), withLiveRecorder(recorder))
	sessionID := viewSnapshot(t, componentsOf(service).Session.Snapshot).Session.ID

	err := service.RunHostTurn(
		context.Background(), sessionID, "host-dup-turn", "你好啊，你是谁", nil, nil,
		func(ctx context.Context, gotSessionID, input string, onChunk func(string)) (string, error) {
			onChunk("我是运行在这个 Seele 代理环境里的 AI 助手。")
			onChunk("具体说几点：")
			return "我是运行在这个 Seele 代理环境里的 AI 助手。具体说几点：", nil
		},
	)
	if err != nil {
		t.Fatalf("RunHostTurn: %v", err)
	}

	// 1) 事件流判据：按行身份聚合 assistant 正文相关事件。
	type rowState struct {
		delta     string
		addedFull string
	}
	rows := map[string]*rowState{}
	order := []string{}
	for _, ev := range recorder.snapshot() {
		var payload struct {
			MessageID string `json:"message_id"`
			ID        string `json:"id"`
			Role      string `json:"role"`
			Delta     string `json:"delta"`
			Content   string `json:"content"`
		}
		if len(ev.Payload) > 0 {
			if err := json.Unmarshal(ev.Payload, &payload); err != nil {
				continue
			}
		}
		switch ev.Kind {
		case kernelEvent.EventMessageDelta:
			id := payload.MessageID
			if id == "" {
				continue
			}
			state, ok := rows[id]
			if !ok {
				state = &rowState{}
				rows[id] = state
				order = append(order, id)
			}
			state.delta += payload.Delta
		case kernelEvent.EventMessageAdded:
			if payload.Role != "assistant" {
				continue
			}
			id := payload.ID
			if id == "" {
				continue
			}
			state, ok := rows[id]
			if !ok {
				state = &rowState{}
				rows[id] = state
				order = append(order, id)
			}
			state.addedFull = payload.Content
		}
	}
	var dump strings.Builder
	for _, id := range order {
		state := rows[id]
		dump.WriteString("\n  id=" + id + " delta.len=" +
			strings.TrimSpace(itoa(len(state.delta))) + " added=" + strconvQuote(state.addedFull))
	}
	t.Logf("前端收到的事件序列（kind/id/role/正文）:")
	for _, ev := range recorder.snapshot() {
		if ev.Kind != kernelEvent.EventMessageDelta && ev.Kind != kernelEvent.EventMessageAdded {
			continue
		}
		var p struct {
			MessageID string `json:"message_id"`
			ID        string `json:"id"`
			Role      string `json:"role"`
			Delta     string `json:"delta"`
			Content   string `json:"content"`
		}
		_ = json.Unmarshal(ev.Payload, &p)
		body := p.Delta
		if body == "" {
			body = p.Content
		}
		t.Logf("  %s id=%s role=%s len=%d body=%q", ev.Kind, p.MessageID+p.ID, p.Role, len([]rune(body)), body)
	}
	t.Logf("行身份聚合:%s", dump.String())
	if len(order) != 1 {
		t.Fatalf("assistant 正文以 %d 个行身份交付（期望 1 个）：%s", len(order), dump.String())
	}
	state := rows[order[0]]
	if state.addedFull != "" && state.delta != "" &&
		!strings.Contains(state.addedFull, state.delta) {
		t.Fatalf("整段正文与累加内容身份不同且未收敛：%s", dump.String())
	}

	// 2) 终局快照判据：assistant 行只有一条。
	snapshot := viewSnapshot(t, componentsOf(service).Session.Snapshot)
	var assistantRows []string
	for _, message := range snapshot.Conversation {
		if message.Role == "assistant" {
			assistantRows = append(assistantRows, message.ID+":"+message.Content)
		}
	}
	if len(assistantRows) != 1 {
		t.Fatalf("终局快照 assistant 行 = %d 条（期望 1）：%v", len(assistantRows), assistantRows)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

func strconvQuote(s string) string {
	return "\"" + s + "\""
}
