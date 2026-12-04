package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type recordingEditFork struct {
	parent string
	child  string
	plan   protocol.ForkRequest
}

func (f *recordingEditFork) CreateFork(_ context.Context, parent, child string, plan protocol.ForkRequest) error {
	f.parent, f.child, f.plan = parent, child, plan
	return nil
}

func (f *recordingEditFork) DeleteFork(context.Context, string) error { return nil }

func TestP2RoutesReachRegisteredHost(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-p2-route"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	cases := []struct {
		method     string
		unitMethod string
		params     any
		result     any
	}{
		{
			method: contracthub.MethodQueueReorder, unitMethod: apphub.UnitMethodQueueReorder,
			params: contracthub.QueueReorderParams{SessionID: sessionID, From: 0, To: 1},
			result: contracthub.QueueReorderResult{},
		},
		{
			method: contracthub.MethodQueueRecall, unitMethod: apphub.UnitMethodQueueRecall,
			params: contracthub.QueueRecallParams{SessionID: sessionID, Index: 0},
			result: contracthub.QueueRecallResult{Text: "queued"},
		},
		{
			method: contracthub.MethodMessageEdit, unitMethod: apphub.UnitMethodMessageEdit,
			params: contracthub.MessageEditParams{
				SessionID: sessionID,
				Request: protocol.EditUserMessageForkRequest{
					TargetEventSeq: 7, NewText: "edit", OperationID: "op-1",
				},
			},
			result: protocol.EditUserMessageForkResult{ChildSessionID: "child-1", ForkPoint: 6},
		},
		{
			method: contracthub.MethodHistorySearch, unitMethod: apphub.UnitMethodHistorySearch,
			params: contracthub.HistorySearchParams{SessionID: sessionID, Query: "goal", Limit: 3},
			result: dto.SearchResult{Query: "goal"},
		},
		{
			method: contracthub.MethodConversationView, unitMethod: apphub.UnitMethodConversationView,
			params: contracthub.ConversationViewParams{
				Ref: dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: sessionID},
			},
			result: dto.SessionRecordPage{SessionID: sessionID, Records: []dto.ConversationRecord{}},
		},
		{
			method: contracthub.MethodConversationChat, unitMethod: apphub.UnitMethodConversationChat,
			params: contracthub.ConversationChatParams{
				Ref:     dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: sessionID},
				Request: dto.ConversationChatRequest{Message: "hello"},
			},
			result: dto.ChatReceipt{Accepted: true, SessionID: sessionID},
		},
		{
			method: contracthub.MethodConversationRecover, unitMethod: apphub.UnitMethodConversationRecover,
			params: contracthub.ConversationRecoverParams{
				Ref: dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: sessionID},
			},
			result: dto.SessionRecovery{SessionID: sessionID, State: dto.RecoveryLive},
		},
	}
	for _, tc := range cases {
		seen := make(chan string, 1)
		go func(tc struct {
			method     string
			unitMethod string
			params     any
			result     any
		}) {
			frame, err := host.next(5 * time.Second)
			if err != nil {
				seen <- "read:" + err.Error()
				return
			}
			var invoke contracthub.HostInvokeParams
			_ = frame.DecodeParams(&invoke)
			seen <- invoke.Method
			resultFrame, resultErr := contracthub.NewResultFrame(frame.ID, tc.result)
			if resultErr == nil {
				_ = host.writer.WriteFrame(resultFrame)
			}
		}(tc)
		reply := driver.request(tc.method, tc.params)
		if reply.Failed() {
			t.Fatalf("%s rejected: %+v", tc.method, reply.Error)
		}
		if got := <-seen; got != tc.unitMethod {
			t.Fatalf("%s host.invoke method = %q, want %q", tc.method, got, tc.unitMethod)
		}
	}
}

func TestP2WithoutHostIsExplicit(t *testing.T) {
	h := newHarness(t)
	// 会话先入索引：判据是"会话存在但没活宿主"（不存在走 SESSION_NOT_FOUND）。
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: "s-absent", State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	for _, request := range []struct {
		method string
		params any
	}{
		{
			contracthub.MethodQueueReorder,
			contracthub.QueueReorderParams{SessionID: "s-absent", From: 0, To: 1},
		},
		{
			contracthub.MethodHistorySearch,
			contracthub.HistorySearchParams{SessionID: "s-absent", Query: "q"},
		},
	} {
		reply := driver.request(request.method, request.params)
		expectCode(t, reply, contracthub.ErrCodeHostUnreachable)
	}
}

func TestMessageEditPreparesOnParentAndSubmitsTheChildOnTheBoard(t *testing.T) {
	index := apphub.NewMemoryIndex()
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	editFork := &recordingEditFork{}
	h := newHarnessWithOptions(t, Options{
		Index: index, Leases: leases, Now: func() time.Time { return fixedNow },
		EditFork: editFork,
	})
	const (
		parentID = "s-parent-edit"
		opID     = "op-edit-1"
	)
	childID := newForkSessionID(parentID, opID)
	mustPut(t, index, contracthub.SessionEntry{
		SessionID: parentID, State: contracthub.SessionStateActive, Title: "parent",
	})
	mustPut(t, index, contracthub.SessionEntry{
		SessionID: childID, State: contracthub.SessionStateActive, Title: "parent",
	})
	driver := h.dialAndHello()
	parentHost := h.dialAndHello()
	childHost := h.dialAndHello()
	mustRegister(t, parentHost, hostRun(parentID, 0, fixedNow.Add(-time.Minute)))
	mustRegister(t, childHost, hostRun(childID, 0, fixedNow.Add(-time.Minute)))

	parentResult := protocol.EditUserMessageForkResult{
		ForkPoint: 4,
		ForkRequest: &protocol.ForkRequest{
			EventSeq: 4, SourceEventSeq: 2, SourceMessageID: "m-2",
		},
	}
	parentSeen := make(chan contracthub.HostInvokeParams, 1)
	go func() {
		frame, err := parentHost.next(5 * time.Second)
		if err != nil {
			parentSeen <- contracthub.HostInvokeParams{}
			return
		}
		var invoke contracthub.HostInvokeParams
		_ = frame.DecodeParams(&invoke)
		parentSeen <- invoke
		resultFrame, _ := contracthub.NewResultFrame(frame.ID, parentResult)
		_ = parentHost.writer.WriteFrame(resultFrame)
	}()
	childSeen := make(chan contracthub.HostInvokeParams, 1)
	go func() {
		frame, err := childHost.next(5 * time.Second)
		if err != nil {
			childSeen <- contracthub.HostInvokeParams{}
			return
		}
		var invoke contracthub.HostInvokeParams
		_ = frame.DecodeParams(&invoke)
		childSeen <- invoke
		resultFrame, _ := contracthub.NewResultFrame(frame.ID, dto.ChatReceipt{
			Accepted: true, SessionID: childID,
		})
		_ = childHost.writer.WriteFrame(resultFrame)
	}()

	reply := driver.request(contracthub.MethodMessageEdit, contracthub.MessageEditParams{
		SessionID: parentID,
		Request: protocol.EditUserMessageForkRequest{
			TargetEventSeq: 2, NewText: "edited text", OperationID: opID,
		},
	})
	if reply.Failed() {
		t.Fatalf("session.edit_and_fork rejected: %+v", reply.Error)
	}
	var result protocol.EditUserMessageForkResult
	if err := reply.DecodeResult(&result); err != nil {
		t.Fatal(err)
	}
	if result.ChildSessionID != childID || result.ForkPoint != 4 || result.ForkRequest != nil {
		t.Fatalf("driver result = %+v", result)
	}
	parentInvoke := <-parentSeen
	if parentInvoke.Method != apphub.UnitMethodMessageEdit {
		t.Fatalf("parent invoke = %q", parentInvoke.Method)
	}
	var prepare contracthub.MessageEditParams
	if err := json.Unmarshal(parentInvoke.Params, &prepare); err != nil {
		t.Fatal(err)
	}
	if !prepare.PrepareOnly || prepare.Request.NewText != "edited text" {
		t.Fatalf("parent prepare params = %+v", prepare)
	}
	childInvoke := <-childSeen
	if childInvoke.Method != apphub.UnitMethodConversationChat {
		t.Fatalf("child invoke = %q", childInvoke.Method)
	}
	var chat contracthub.ConversationChatParams
	if err := json.Unmarshal(childInvoke.Params, &chat); err != nil {
		t.Fatal(err)
	}
	if chat.Ref.SessionID != childID || chat.Request.Message != "edited text" {
		t.Fatalf("child chat = %+v", chat)
	}
	if editFork.parent != parentID || editFork.child != childID || editFork.plan.EventSeq != 4 {
		t.Fatalf("board edit/fork create = %+v", editFork)
	}
}
