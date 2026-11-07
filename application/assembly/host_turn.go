package assembly

import (
	"context"
	"strings"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
)

// RunHostTurn executes a host-delivered turn through the existing Application
// turn transaction. The engine remains injected by the host; admission,
// projection, draft persistence, outcome and final commit stay in Application.
func (service *Service) RunHostTurn(
	ctx context.Context,
	sessionID, turnID, input string,
	stream func(context.Context, string, string, func(string)) (string, error),
) error {
	if service == nil || service.components.conversationTurn == nil {
		return applicationconversation.ErrHostTurnBusy
	}
	service.components.conversationTurn.projection.ResetBoundaryError(sessionID)
	request := applicationconversation.Request{
		DisplayInput: input,
		ModelInput:   input,
	}
	hostCtx, err := service.components.conversationTurn.start.StartHost(
		ctx, strings.TrimSpace(sessionID), strings.TrimSpace(turnID), request,
	)
	if err != nil {
		return err
	}
	checkedStream := func(
		streamCtx context.Context,
		streamSessionID, modelInput string,
		onChunk func(string),
	) (string, error) {
		reply, streamErr := stream(streamCtx, streamSessionID, modelInput, onChunk)
		if boundaryErr := service.draftSnapshotBoundaryError(streamSessionID); boundaryErr != nil && streamErr == nil {
			streamErr = boundaryErr
		}
		return reply, streamErr
	}
	return service.components.conversationTurn.runner.RunWithStream(
		hostCtx, sessionID, turnID, request, checkedStream,
	)
}
