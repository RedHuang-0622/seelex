package server

import (
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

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
