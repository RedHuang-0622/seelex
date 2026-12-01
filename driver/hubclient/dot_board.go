package hubclient

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// dot_board.go —— `dot.dispatch.list` 与 `dot.chat.list`（v30 M4/S19）的驱动侧实现：
// 形状只在 contract/hub 一份，本文件只做"发帧 → 解回执"。

var (
	_ port.DotTaskBoard    = (*Client)(nil)
	_ port.DotChatSessions = (*Client)(nil)
)

// ListDotDispatches 实现 port.DotTaskBoard。
func (c *Client) ListDotDispatches(ctx context.Context, dotID string, markRead bool) ([]dto.TaskDispatchKVView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotDispatchList, contracthub.DotDispatchListParams{
		DotID: dotID, MarkRead: markRead,
	})
	if err != nil {
		return nil, err
	}
	var listed contracthub.DotDispatchListResult
	if err := reply.DecodeResult(&listed); err != nil {
		return nil, fmt.Errorf("dot.dispatch.list 回执无法解析: %w", err)
	}
	if listed.Records == nil {
		listed.Records = []dto.TaskDispatchKVView{}
	}
	return listed.Records, nil
}

// ListDotChatSessions 实现 port.DotChatSessions。
func (c *Client) ListDotChatSessions(ctx context.Context, dotID string) ([]dto.ChatSessionView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotChatList, contracthub.DotChatListParams{DotID: dotID})
	if err != nil {
		return nil, err
	}
	var listed contracthub.DotChatListResult
	if err := reply.DecodeResult(&listed); err != nil {
		return nil, fmt.Errorf("dot.chat.list 回执无法解析: %w", err)
	}
	if listed.Sessions == nil {
		listed.Sessions = []dto.ChatSessionView{}
	}
	return listed.Sessions, nil
}

// CancelDotDispatch 实现 port.DotTaskBoard.CancelDotDispatch（dot.cancel.dispatch）。
func (c *Client) CancelDotDispatch(ctx context.Context, actorDotID, dispatchID string) (contracthub.DotCancelDispatchResult, error) {
	reply, err := c.call(ctx, contracthub.MethodDotCancelDispatch, contracthub.DotCancelDispatchParams{
		ActorDotID: actorDotID, DispatchID: dispatchID,
	})
	if err != nil {
		return contracthub.DotCancelDispatchResult{}, err
	}
	var res contracthub.DotCancelDispatchResult
	if err := reply.DecodeResult(&res); err != nil {
		return contracthub.DotCancelDispatchResult{}, fmt.Errorf("dot.cancel.dispatch 回执无法解析: %w", err)
	}
	return res, nil
}

// ResumeDotWorker 实现 port.DotTaskBoard.ResumeDotWorker（dot.resume.worker）。
func (c *Client) ResumeDotWorker(ctx context.Context, actorDotID, workerSessionID, consentMessageID, mandateUpgrade string) (contracthub.DotResumeWorkerResult, error) {
	reply, err := c.call(ctx, contracthub.MethodDotResumeWorker, contracthub.DotResumeWorkerParams{
		ActorDotID:       actorDotID,
		WorkerSessionID:  workerSessionID,
		ConsentMessageID: consentMessageID,
		MandateUpgrade:   mandateUpgrade,
	})
	if err != nil {
		return contracthub.DotResumeWorkerResult{}, err
	}
	var res contracthub.DotResumeWorkerResult
	if err := reply.DecodeResult(&res); err != nil {
		return contracthub.DotResumeWorkerResult{}, fmt.Errorf("dot.resume.worker 回执无法解析: %w", err)
	}
	return res, nil
}

// CreateDotChat 实现 port.DotChatSessions.CreateDotChat（dot.chat.create）。
func (c *Client) CreateDotChat(ctx context.Context, ownerDotID, kind, title, coordinatorDotID string, memberDotIDs []string) (dto.ChatSessionView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotChatCreate, contracthub.DotChatCreateParams{
		OwnerDotID:       ownerDotID,
		Kind:             dto.DotChatKind(kind),
		Title:            title,
		CoordinatorDotID: coordinatorDotID,
		MemberDotIDs:     memberDotIDs,
	})
	if err != nil {
		return dto.ChatSessionView{}, err
	}
	var res contracthub.DotChatCreateResult
	if err := reply.DecodeResult(&res); err != nil {
		return dto.ChatSessionView{}, fmt.Errorf("dot.chat.create 回执无法解析: %w", err)
	}
	return res.Session, nil
}

// InviteDotChat 实现 port.DotChatSessions.InviteDotChat（dot.chat.invite）。
func (c *Client) InviteDotChat(ctx context.Context, sessionID, actorDotID, dotID, role string) (dto.ChatSessionView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotChatInvite, contracthub.DotChatInviteParams{
		SessionID:  sessionID,
		ActorDotID: actorDotID,
		DotID:      dotID,
		Role:       role,
	})
	if err != nil {
		return dto.ChatSessionView{}, err
	}
	var res contracthub.DotChatSessionResult
	if err := reply.DecodeResult(&res); err != nil {
		return dto.ChatSessionView{}, fmt.Errorf("dot.chat.invite 回执无法解析: %w", err)
	}
	return res.Session, nil
}

// LeaveDotChat 实现 port.DotChatSessions.LeaveDotChat（dot.chat.leave）。
func (c *Client) LeaveDotChat(ctx context.Context, sessionID, dotID string) (dto.ChatSessionView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotChatLeave, contracthub.DotChatLeaveParams{
		SessionID: sessionID,
		DotID:     dotID,
	})
	if err != nil {
		return dto.ChatSessionView{}, err
	}
	var res contracthub.DotChatSessionResult
	if err := reply.DecodeResult(&res); err != nil {
		return dto.ChatSessionView{}, fmt.Errorf("dot.chat.leave 回执无法解析: %w", err)
	}
	return res.Session, nil
}

// DeleteDotChat 实现 port.DotChatSessions.DeleteDotChat（dot.chat.delete）。
func (c *Client) DeleteDotChat(ctx context.Context, sessionID, actorDotID string) error {
	_, err := c.call(ctx, contracthub.MethodDotChatDelete, contracthub.DotChatDeleteParams{
		SessionID:  sessionID,
		ActorDotID: actorDotID,
	})
	return err
}
