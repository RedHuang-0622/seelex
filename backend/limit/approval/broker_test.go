package approval

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestResolveAllReleasesPendingApprovals(t *testing.T) {
	broker := NewApprovalBroker(nil)
	opened := make(chan string, 2)
	broker.SetObserver(func(sessionID, requestID string, interaction *Interaction) {
		if interaction != nil {
			opened <- interaction.ID
		}
	})
	results := make(chan ApprovalDecision, 2)
	for index := 0; index < 2; index++ {
		id := fmt.Sprintf("approval-%d", index)
		go func() {
			decision, err := broker.Request(context.Background(), ApprovalRequest{
				ID: id, Question: "continue?", Options: []model.InteractionOption{{ID: "allow", Label: "Allow"}},
			})
			if err == nil {
				results <- decision
			}
		}()
	}
	for index := 0; index < 2; index++ {
		select {
		case <-opened:
		case <-time.After(time.Second):
			t.Fatal("approval did not become pending")
		}
	}
	if count := broker.ResolveAll(ApprovalDecision{OptionID: "always"}); count != 2 {
		t.Fatalf("ResolveAll count = %d, want 2", count)
	}
	for index := 0; index < 2; index++ {
		select {
		case decision := <-results:
			if decision.OptionID != "always" {
				t.Fatalf("decision = %#v, want always", decision)
			}
		case <-time.After(time.Second):
			t.Fatal("pending approval was not released")
		}
	}
}

func TestResolveAllRacesSingleResolveWithoutDoubleCompletion(t *testing.T) {
	for iteration := 0; iteration < 100; iteration++ {
		broker := NewApprovalBroker(nil)
		opened := make(chan struct{}, 1)
		broker.SetObserver(func(sessionID, requestID string, interaction *Interaction) {
			if interaction != nil {
				opened <- struct{}{}
			}
		})
		result := make(chan ApprovalDecision, 1)
		go func() {
			decision, err := broker.Request(context.Background(), ApprovalRequest{ID: "approval-race", Question: "continue?"})
			if err == nil {
				result <- decision
			}
		}()
		select {
		case <-opened:
		case <-time.After(time.Second):
			t.Fatal("approval did not become pending")
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		var resolveErr error
		var resolveAllCount int
		go func() {
			defer wg.Done()
			<-start
			resolveErr = broker.Resolve("approval-race", ApprovalDecision{OptionID: "allow"})
		}()
		go func() {
			defer wg.Done()
			<-start
			resolveAllCount = broker.ResolveAll(ApprovalDecision{OptionID: "always"})
		}()
		close(start)
		wg.Wait()

		resolved := 0
		if resolveErr == nil {
			resolved++
		} else if !errors.Is(resolveErr, ErrInteractionNotFound) {
			t.Fatalf("Resolve error = %v", resolveErr)
		}
		resolved += resolveAllCount
		if resolved != 1 {
			t.Fatalf("completion winners = %d, want exactly 1", resolved)
		}
		select {
		case decision := <-result:
			if decision.OptionID != "allow" && decision.OptionID != "always" {
				t.Fatalf("unexpected decision %#v", decision)
			}
		case <-time.After(time.Second):
			t.Fatal("approval result was not delivered")
		}
	}
}

func TestPermissionAutoApprovalClosesFullAccessEnqueueRace(t *testing.T) {
	broker := NewApprovalBroker(nil)
	broker.SetPermissionAutoApproval(true)
	decision, err := broker.Request(context.Background(), ApprovalRequest{
		ID: "permission-auto", PermissionRequest: true,
	})
	// 自动放行只放行本笔（"allow"）：全权是会话级、可撤销的模式，不得顺手
	// 往共享 checker 写永久 allow 规则（关掉全权后仍在别的会话生效）。
	if err != nil || decision.OptionID != "allow" {
		t.Fatalf("automatic permission decision = %#v, err=%v", decision, err)
	}

	opened := make(chan struct{}, 1)
	broker.SetObserver(func(sessionID, requestID string, interaction *Interaction) {
		if interaction != nil {
			opened <- struct{}{}
		}
	})
	broker.SetPermissionAutoApproval(false)
	result := make(chan ApprovalDecision, 1)
	go func() {
		value, requestErr := broker.Request(context.Background(), ApprovalRequest{
			ID: "permission-manual", PermissionRequest: true,
		})
		if requestErr == nil {
			result <- value
		}
	}()
	select {
	case <-opened:
	case <-time.After(time.Second):
		t.Fatal("manual permission request was not enqueued after Full Access turned off")
	}
	if err := broker.Resolve("permission-manual", ApprovalDecision{OptionID: "allow"}); err != nil {
		t.Fatal(err)
	}
	select {
	case value := <-result:
		if value.OptionID != "allow" {
			t.Fatalf("manual permission decision = %#v", value)
		}
	case <-time.After(time.Second):
		t.Fatal("manual permission request did not wait for explicit resolution")
	}
}

// TestAlwaysAskPermissionRequestNeverAutoApproved：AlwaysAsk 权限请求在 full 档下仍必须开卡等用户决议。
// full 自动放行只覆盖 !AlwaysAsk 的权限请求；AlwaysAsk（im_send/memory_delete/dot_* 等对外/不可逆
// 动作）结构性必须开卡等用户决议，也不能被 ResolveAllFor 顺手结掉。
func TestAlwaysAskPermissionRequestNeverAutoApproved(t *testing.T) {
	broker := NewApprovalBroker(nil)
	defer broker.Shutdown()
	broker.SetPermissionAutoApprovalFor("session-a", true)

	result := make(chan ApprovalDecision, 1)
	go func() {
		decision, err := broker.Request(context.Background(), ApprovalRequest{
			ID: "perm-always-ask", SessionID: "session-a",
			PermissionRequest: true, AlwaysAsk: true,
		})
		if err == nil {
			result <- decision
		}
	}()

	waitApprovalPending(t, broker, "session-a", 1)
	select {
	case decision := <-result:
		t.Fatalf("AlwaysAsk 权限请求被 full 自动放行：%#v", decision)
	case <-time.After(30 * time.Millisecond):
	}
	if count := broker.ResolveAllFor("session-a", ApprovalDecision{OptionID: "allow"}); count != 0 {
		t.Fatalf("ResolveAllFor 结掉了 %d 笔 AlwaysAsk 待批，want 0", count)
	}
	select {
	case decision := <-result:
		t.Fatalf("AlwaysAsk 待批被 ResolveAllFor 放行：%#v", decision)
	default:
	}
	if err := broker.Resolve("perm-always-ask", ApprovalDecision{OptionID: "allow"}); err != nil {
		t.Fatalf("Resolve(AlwaysAsk): %v", err)
	}
	select {
	case decision := <-result:
		if decision.OptionID != "allow" {
			t.Fatalf("用户显式 allow 后的决议 = %#v", decision)
		}
	case <-time.After(time.Second):
		t.Fatal("AlwaysAsk 待批在用户显式 resolve 后未返回")
	}

	// 对照：非 AlwaysAsk 的权限请求在 full 下仍自动放行。
	decision, err := broker.Request(context.Background(), ApprovalRequest{
		ID: "perm-normal", SessionID: "session-a", PermissionRequest: true,
	})
	if err != nil || decision.OptionID != "allow" {
		t.Fatalf("普通权限请求 full 自动放行 = %#v, err=%v", decision, err)
	}
}

func TestApprovalSessionAttributionAndPendingQueries(t *testing.T) {
	broker := NewApprovalBroker(nil)
	events := make(chan string, 8)
	broker.SetObserver(func(sessionID, requestID string, interaction *Interaction) {
		if interaction != nil {
			events <- "open:" + sessionID + ":" + requestID
			return
		}
		events <- "close:" + sessionID + ":" + requestID
	})

	results := make(chan ApprovalDecision, 3)
	for index, spec := range []struct {
		id        string
		sessionID string
	}{
		{id: "approval-a", sessionID: "sess-a"},
		{id: "approval-b", sessionID: "sess-b"},
		{id: "approval-legacy", sessionID: ""},
	} {
		request := ApprovalRequest{ID: spec.id, SessionID: spec.sessionID, Question: "continue?"}
		go func() {
			decision, err := broker.Request(context.Background(), request)
			if err == nil {
				results <- decision
			}
		}()
		_ = index
	}
	expectOpen := map[string]bool{
		"open:sess-a:approval-a": false,
		"open:sess-b:approval-b": false,
		"open::approval-legacy":  false,
	}
	for len(expectOpen) > 0 {
		select {
		case event := <-events:
			if _, ok := expectOpen[event]; ok {
				delete(expectOpen, event)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing opens, remaining=%v", expectOpen)
		}
	}

	pendingA := broker.PendingBySession("sess-a")
	if len(pendingA) != 1 || pendingA[0].ID != "approval-a" || pendingA[0].SessionID != "sess-a" {
		t.Fatalf("PendingBySession(sess-a) = %#v", pendingA)
	}
	if got := broker.PendingBySession("sess-missing"); len(got) != 0 {
		t.Fatalf("PendingBySession(missing) = %#v", got)
	}
	all := broker.Pending()
	if len(all) != 3 {
		t.Fatalf("Pending() = %d entries, want 3", len(all))
	}

	if err := broker.Resolve("approval-b", ApprovalDecision{OptionID: "allow"}); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event != "close:sess-b:approval-b" {
			t.Fatalf("close event = %q, want close:sess-b:approval-b", event)
		}
	case <-time.After(time.Second):
		t.Fatal("close observer not called with session attribution")
	}
	if remaining := broker.PendingBySession("sess-b"); len(remaining) != 0 {
		t.Fatalf("sess-b still pending after resolve: %#v", remaining)
	}
	if remaining := broker.PendingBySession("sess-a"); len(remaining) != 1 {
		t.Fatalf("sess-a pending = %d, want 1", len(remaining))
	}

	if err := broker.Resolve("approval-legacy", ApprovalDecision{OptionID: "__CANCEL__"}); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event != "close::approval-legacy" {
			t.Fatalf("legacy close event = %q, want close::approval-legacy", event)
		}
	case <-time.After(time.Second):
		t.Fatal("legacy close observer not called")
	}
	// 收尾：释放剩余待批（会话级结案），避免 goroutine 泄漏。
	if count := broker.ResolveAllFor("sess-a", ApprovalDecision{OptionID: "always"}); count != 1 {
		t.Fatalf("ResolveAllFor(sess-a) count = %d, want 1", count)
	}
	for index := 0; index < 3; index++ {
		select {
		case <-results:
		case <-time.After(time.Second):
			t.Fatal("approval result not delivered")
		}
	}
}
