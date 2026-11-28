package assembly

import (
	"context"
	"strings"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// RunHostTurn executes a host-delivered turn through the existing Application transaction.
// The engine remains injected by the host; admission, projection and commit stay in Application.
// images 是目标会话媒体分区解析出的图片元数据，与正文进入同一个 Request、同一条 user 行。
// clientMsgIDs 是宿主透传的提交身份（板按 turn.on 幂等收下后原样送达）：
// 只透传进 Request（落在用户行 client_msg_ids），不改写、缺席不编。
func (service *Service) RunHostTurn(
	ctx context.Context,
	sessionID, turnID, input string,
	images []dto.ComposerImage,
	clientMsgIDs []string,
	stream func(context.Context, string, string, func(string)) (string, error),
) error {
	if service == nil || service.components.conversationTurn == nil {
		return applicationconversation.ErrHostTurnBusy
	}
	service.components.conversationTurn.projection.ResetBoundaryError(sessionID)
	request := applicationconversation.Request{DisplayInput: input, ModelInput: input, Images: append([]dto.ComposerImage(nil), images...), SpeakerRoleName: contracthub.TurnSpeakerFromContext(ctx)}.WithClientMsgIDs(clientMsgIDs...) // 人设主体随 ctx（v30 M2 尾巴）
	hostCtx, err := service.components.conversationTurn.start.StartHost(ctx, strings.TrimSpace(sessionID), strings.TrimSpace(turnID), request)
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
