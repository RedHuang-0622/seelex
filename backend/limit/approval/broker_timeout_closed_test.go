package approval

import (
	"context"
	"sync"
	"testing"
	"time"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

// capturingHub 记录 broker 发布的事件（测试桩，只实现 Hub）。
// broker 的 Request/Resolve 会在不同 goroutine 各自 Publish（生产 EventHub
// 自带 publishMu；测试桩必须等价并发安全，否则 -race 下测试自身先红）。
type capturingHub struct {
	mu   sync.Mutex
	kind []kernelevent.EventKind
	id   []string
}

func (hub *capturingHub) Publish(kind kernelevent.EventKind, _ uint64, requestID string, _ any) kernelevent.Event {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.kind = append(hub.kind, kind)
	hub.id = append(hub.id, requestID)
	return kernelevent.Event{}
}

// snapshot 返回已发布事件的并发安全只读副本（测试断言与轮询统一走这里）。
func (hub *capturingHub) snapshot() ([]kernelevent.EventKind, []string) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return append([]kernelevent.EventKind(nil), hub.kind...), append([]string(nil), hub.id...)
}

func (hub *capturingHub) Subscribe(_ int) kernelevent.Subscription {
	return kernelevent.Subscription{}
}

// TestTimeoutPublishesInteractionClosed 是 2026-11-14 QA run3
// SESSION_NOT_FOUND（"没有待决项（可能已经结案）"）根因的红测：
//
// ask_approve 超时走 broker.remove——与 Resolve/ResolveAllFor 不同，它**没有**
// events 兜底发布。观察面未接线（或只接了部分拓扑）时，超时结案的
// interaction.closed 从此丢失：hub 驻留与前端卡片对"结案"各说各话，
// 前端残留的可点卡片一点就是 SESSION_NOT_FOUND 报错 toast。
//
// 判据（与 Resolve 同一语义、同一发布保障）：观察面没接走时，超时结案必须
// 退回 events 广播 interaction.closed——审批"结案"这个事实只有一条出口纪律。
func TestTimeoutPublishesInteractionClosed(t *testing.T) {
	hub := &capturingHub{}
	broker := NewApprovalBroker(hub) // 不接任何观察面：fanout 无人接走

	done := make(chan error, 1)
	go func() {
		_, err := broker.Request(context.Background(), ApprovalRequest{
			ID:       "appr-timeout-1",
			Question: "continue?",
			Options:  []model.InteractionOption{{ID: "allow", Label: "Allow"}},
			Timeout:  80 * time.Millisecond,
		})
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("超时应返回错误（timeout），得到 nil")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("审批未按超时返回")
	}

	kinds, ids := hub.snapshot()
	closed := 0
	for index, kind := range kinds {
		if kind == kernelevent.EventInteractionClosed && ids[index] == "appr-timeout-1" {
			closed++
		}
	}
	if closed != 1 {
		t.Fatalf("超时结案必须发布一次 interaction.closed（观察面未接走时走 events 兜底），实际 %d 次；事件=%v",
			closed, kinds)
	}
}

// 对照组（既有语义不得回退）：显式 Resolve 在观察面未接走时已经走 events
// 兜底——本测试钉住这条不变式，防止"修超时顺手丢了显式结案"。
func TestResolvePublishesInteractionClosedWithoutObservers(t *testing.T) {
	hub := &capturingHub{}
	broker := NewApprovalBroker(hub)

	done := make(chan struct{}, 1)
	go func() {
		_, _ = broker.Request(context.Background(), ApprovalRequest{
			ID:       "appr-resolve-1",
			Question: "continue?",
			Options:  []model.InteractionOption{{ID: "allow", Label: "Allow"}},
		})
		done <- struct{}{}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		kinds, _ := hub.snapshot()
		if len(kinds) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("审批未进入 pending（无 opened 事件）")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := broker.Resolve("appr-resolve-1", ApprovalDecision{OptionID: "allow"}); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	<-done

	kinds, ids := hub.snapshot()
	closed := 0
	for index, kind := range kinds {
		if kind == kernelevent.EventInteractionClosed && ids[index] == "appr-resolve-1" {
			closed++
		}
	}
	if closed != 1 {
		t.Fatalf("显式结案必须发布一次 interaction.closed，实际 %d 次", closed)
	}
}
