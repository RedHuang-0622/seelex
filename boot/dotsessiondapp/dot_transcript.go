package dotsessiondapp

import (
	"fmt"

	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/backend/tool/dotchat"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

type dotChatSessionLoader interface {
	LoadWorkspace(projectID, sessionID string) ([]types.Message, error)
	Load(sessionID string) ([]types.Message, error)
}

type routerDotChatTranscriptReader struct {
	router dotChatSessionLoader
}

func newRouterDotChatTranscriptReader(router dotChatSessionLoader) dotchat.TranscriptReader {
	return routerDotChatTranscriptReader{router: router}
}

func (r routerDotChatTranscriptReader) Rows(sessionID string) ([]dotchat.TranscriptRow, error) {
	if r.router == nil {
		return nil, fmt.Errorf("dotchat: session router is nil")
	}
	projectID := storeroot.ChatSessionProject(sessionID)
	msgs, err := r.router.LoadWorkspace(projectID, sessionID)
	if err != nil {
		msgs, err = r.router.Load(sessionID)
		if err != nil {
			return nil, err
		}
	}
	rows := make([]dotchat.TranscriptRow, 0, len(msgs))
	for i, msg := range msgs {
		if msg.Role == "tool" {
			continue
		}
		rows = append(rows, dotchat.TranscriptRow{
			Seq:  uint64(i + 1),
			Role: msg.Role,
			Text: msg.Text(),
		})
	}
	return rows, nil
}
