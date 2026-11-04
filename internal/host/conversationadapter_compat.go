package host

import (
	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	applicationreference "github.com/RedHuang-0622/seelex/application/reference"
	"github.com/RedHuang-0622/seelex/internal/host/conversationadapter"
)

// Compatibility constructors for callers not yet redirected to
// conversationadapter.
func NewConversationStreamPort() applicationconversation.StreamOutputPort {
	return conversationadapter.NewConversationStreamPort()
}

func NewSessionRecordsPort() applicationconversation.SessionRecordsPort {
	return conversationadapter.NewSessionRecordsPort()
}

func NewCompressedTurnStore(target any) applicationreference.CompressedTurnStore {
	return conversationadapter.NewCompressedTurnStore(target)
}
