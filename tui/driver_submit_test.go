package tui

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type submitConversationStub struct {
	ref     dto.ConversationSessionRef
	request dto.ConversationChatRequest
}

func (s *submitConversationStub) View(context.Context, dto.ConversationSessionRef, dto.ConversationViewRequest) (dto.SessionRecordPage, error) {
	return dto.SessionRecordPage{}, nil
}

func (s *submitConversationStub) Chat(_ context.Context, ref dto.ConversationSessionRef, request dto.ConversationChatRequest) (dto.ChatReceipt, error) {
	s.ref, s.request = ref, request
	return dto.ChatReceipt{Accepted: true, SessionID: ref.SessionID, State: dto.RecoveryLive}, nil
}

func (s *submitConversationStub) Recover(context.Context, dto.ConversationSessionRef) (dto.SessionRecovery, error) {
	return dto.SessionRecovery{}, nil
}

type submitTurnsStub struct {
	calls []port.TurnRequest
}

func (s *submitTurnsStub) StartTurn(_ context.Context, request port.TurnRequest) (port.TurnReceipt, error) {
	s.calls = append(s.calls, request)
	return port.TurnReceipt{Accepted: true}, nil
}

func (s *submitTurnsStub) StopTurn(context.Context, port.StopRequest) (port.StopReceipt, error) {
	return port.StopReceipt{Accepted: true}, nil
}

func TestDriverSubmitUsesApplicationConversationOwner(t *testing.T) {
	conversation := &submitConversationStub{}
	turns := &submitTurnsStub{}
	client := NewDriverClient(DriverPortSet{
		Conversation: conversation,
		Turns:        turns,
	}, DriverOptions{SessionID: "session-a"})

	if err := client.Submit(context.Background(), "second turn"); err != nil {
		t.Fatal(err)
	}
	if len(turns.calls) != 0 {
		t.Fatalf("submit bypassed Application owner via turn.on: %+v", turns.calls)
	}
	if conversation.ref.Kind != dto.ConversationMain ||
		conversation.ref.SessionID != "session-a" ||
		conversation.request.Message != "second turn" {
		t.Fatalf("conversation.chat = ref:%+v request:%+v", conversation.ref, conversation.request)
	}
}
